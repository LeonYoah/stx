/*
 * Licensed to the Apache Software Foundation (ASF) under one or more
 * contributor license agreements.  See the NOTICE file distributed with
 * this work for additional information regarding copyright ownership.
 * The ASF licenses this file to You under the Apache License, Version 2.0
 * (the "License"); you may not use this file except in compliance with
 * the License.  You may obtain a copy of the License at
 *
 *    http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package embedts

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	dto "github.com/prometheus/client_model/go"
	"github.com/prometheus/common/expfmt"
	"github.com/prometheus/common/model"
	"github.com/prometheus/prometheus/model/labels"
	"golang.org/x/sync/errgroup"

	"github.com/LeonYoah/stx/internal/config"
	"github.com/LeonYoah/stx/internal/logger"
)

const (
	DefaultScrapeInterval        = 15 * time.Second
	DefaultTargetRefreshInterval = 30 * time.Second
	maxScrapeTimeout             = 10 * time.Second
	maxExpositionBytes           = 64 << 20
)

var errScraperNotReady = errors.New("embedded tsdb is not ready")

const errSampleLimitMsg = "sample limit exceeded"

type ScrapeTarget struct {
	Route     NodeRoute
	URL       string
	Labels    map[string]string
	Transport http.RoundTripper
}

type MetricsTargetProvider interface {
	Targets(ctx context.Context) ([]ScrapeTarget, error)
}

type MetricsTargetProviderFunc func(ctx context.Context) ([]ScrapeTarget, error)

func (f MetricsTargetProviderFunc) Targets(ctx context.Context) ([]ScrapeTarget, error) {
	return f(ctx)
}

type ScrapeOptions struct {
	Interval        time.Duration
	RefreshInterval time.Duration
	HTTPClient      *http.Client
	SampleLimit     int
}

func (o ScrapeOptions) scrapeTimeout() time.Duration {
	if o.Interval > 0 && o.Interval < maxScrapeTimeout {
		return o.Interval
	}
	return maxScrapeTimeout
}

func (o ScrapeOptions) withDefaults() ScrapeOptions {
	if o.Interval <= 0 {
		o.Interval = DefaultScrapeInterval
	}
	if o.RefreshInterval <= 0 {
		o.RefreshInterval = DefaultTargetRefreshInterval
	}
	if o.HTTPClient == nil {
		o.HTTPClient = &http.Client{}
	}
	if o.SampleLimit <= 0 {
		o.SampleLimit = DefaultSampleLimit
	}
	return o
}

func ScrapeOptionsFromObservability(obs config.ObservabilityConfig) (ScrapeOptions, error) {
	opts := ScrapeOptions{}
	if trimmed := strings.TrimSpace(obs.ScrapeInterval); trimmed != "" {
		d, err := model.ParseDuration(trimmed)
		if err != nil {
			return ScrapeOptions{}, fmt.Errorf("observability.scrape_interval %q: %w", trimmed, err)
		}
		opts.Interval = time.Duration(d)
	}
	opts.SampleLimit = int(obs.SampleLimit)
	return opts.withDefaults(), nil
}

type TargetState struct {
	Kind            string
	LastSuccessAt   time.Time
	Failures        []ScrapeFailure
	SwitchedFrom    *ScrapeFailure
	lastSuccessKind string
	URL             string
	Labels          map[string]string
	Healthy         bool
	StatusCode      int
	LastError       string
	LastScrapeAt    time.Time
}

type scrapeResult struct {
	kind       string
	url        string
	code       string
	previous   *ScrapeFailure
	samples    []FlatSample
	statusCode int
	err        error
}

type scraper struct {
	provider MetricsTargetProvider
	opts     ScrapeOptions

	mu       sync.Mutex
	targets  map[string]ScrapeTarget
	states   map[string]*TargetState
	trackers map[string]*SeriesTracker
	ts       WriteTsWatermark

	cancel context.CancelFunc
	done   chan struct{}
}

func StartScraper(ctx context.Context, provider MetricsTargetProvider, opts ScrapeOptions) error {
	if provider == nil {
		return errors.New("metrics target provider is nil")
	}
	inst := snapshot()
	if inst == nil {
		return errScraperNotReady
	}

	scrapeCtx, cancel := context.WithCancel(ctx)
	s := &scraper{
		provider: provider,
		opts:     opts.withDefaults(),
		targets:  make(map[string]ScrapeTarget),
		states:   make(map[string]*TargetState),
		trackers: make(map[string]*SeriesTracker),
		cancel:   cancel,
		done:     make(chan struct{}),
	}

	instanceMu.Lock()
	if current == nil {
		instanceMu.Unlock()
		cancel()
		return errScraperNotReady
	}
	if current.scraper != nil {
		instanceMu.Unlock()
		cancel()
		return errors.New("embedded tsdb scraper already started")
	}
	current.scraper = s
	instanceMu.Unlock()

	go s.run(scrapeCtx)
	logger.InfoF(ctx, "embedded scrape loop started: interval=%s refresh=%s", s.opts.Interval, s.opts.RefreshInterval)
	return nil
}

func TargetStates() []TargetState {
	instanceMu.RLock()
	defer instanceMu.RUnlock()
	inst := current
	if inst == nil || inst.scraper == nil {
		return nil
	}
	return inst.scraper.targetStates()
}

func (i *instance) stopScraper() {
	if i == nil || i.scraper == nil {
		return
	}
	i.scraper.cancel()
	<-i.scraper.done
}

func (s *scraper) run(ctx context.Context) {
	defer close(s.done)

	s.refreshTargets(ctx)

	scrapeTicker := time.NewTicker(s.opts.Interval)
	refreshTicker := time.NewTicker(s.opts.RefreshInterval)
	defer scrapeTicker.Stop()
	defer refreshTicker.Stop()

	selfDone := make(chan struct{})
	go func() {
		defer close(selfDone)
		selfTicker := time.NewTicker(s.opts.Interval)
		defer selfTicker.Stop()
		if err := SelfScrapeOnce(ctx); err != nil {
			logSelfScrapeError(ctx, err)
		}
		for {
			select {
			case <-ctx.Done():
				return
			case <-selfTicker.C:
				if err := SelfScrapeOnce(ctx); err != nil {
					logSelfScrapeError(ctx, err)
				}
			}
		}
	}()
	defer func() { <-selfDone }()
	s.scrapeRound(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-refreshTicker.C:
			s.refreshTargets(ctx)
		case <-scrapeTicker.C:
			s.scrapeRound(ctx)
		}
	}
}

func (s *scraper) refreshTargets(ctx context.Context) {
	next, err := s.provider.Targets(ctx)
	if err != nil {
		logger.WarnF(ctx, "scrape target refresh failed, keeping previous set: %v", err)
		return
	}
	nextTargets := make(map[string]ScrapeTarget, len(next))
	for _, target := range next {
		target.URL = strings.TrimSpace(target.URL)
		if target.URL != "" {
			nextTargets[target.key()] = target
		}
	}
	s.mu.Lock()
	var staleLsets []labels.Labels
	for key, old := range s.targets {
		if target, ok := nextTargets[key]; ok {
			if target.Route != old.Route {
				delete(s.states, key)
			}
			continue
		}
		if tracker := s.trackers[key]; tracker != nil {
			staleLsets = append(staleLsets, tracker.snapshot()...)
		}
		delete(s.trackers, key)
		delete(s.states, key)
	}
	s.targets = nextTargets
	for key, target := range s.targets {
		if s.states[key] == nil {
			s.states[key] = &TargetState{}
		}
		s.states[key].Labels = cloneLabels(target.Labels)
	}
	s.mu.Unlock()

	if err := AppendStaleMarkers(ctx, staleLsets, s.ts.NextNow()); err != nil {
		logger.ErrorF(ctx, "writing stale markers for removed targets failed: %v", err)
	}
}

func (s *scraper) scrapeRound(ctx context.Context) {
	targets := s.currentTargets()
	if len(targets) > 0 {
		s.scrapeTargets(ctx, targets)
	}
}

func (s *scraper) scrapeTargets(ctx context.Context, targets []ScrapeTarget) {
	tsMs := s.ts.NextNow()

	results := make([]scrapeResult, len(targets))
	group, groupCtx := errgroup.WithContext(ctx)
	for i, target := range targets {
		i, target := i, target
		group.Go(func() error {
			results[i] = s.scrapeTarget(groupCtx, target)
			return nil
		})
	}
	_ = group.Wait()

	app := Appender(ctx)
	if app == nil {
		return
	}
	appendErr := false
	for i, target := range targets {
		result := results[i]
		upValue := 0.0
		if result.err == nil {
			upValue = 1.0
			if err := AppendFlatSamples(app, result.samples, tsMs); err != nil {
				appendErr = true
				result.err = err
				result.code = "write"
				result.samples = nil
				upValue = 0.0
			}
		}
		upLset := buildSeriesLabels("up", nil, nil, target.Labels)
		if _, err := app.Append(0, upLset, tsMs, upValue); err != nil {
			appendErr = true
			if result.err == nil {
				result.err = err
				result.code = "write"
			}
		}
		results[i] = result

		written := make([]labels.Labels, 0, len(result.samples)+1)
		for _, sample := range result.samples {
			written = append(written, sample.Labels)
		}
		written = append(written, upLset)
		tracker := s.trackerFor(target.key())
		stale := tracker.Diff(written)
		for _, lset := range stale {
			if _, err := app.Append(0, lset, tsMs, StaleNaNValue); err != nil {
				appendErr = true
			}
		}
	}
	if err := app.Commit(); err != nil {
		logger.ErrorF(ctx, "scrape round commit failed: %v", err)
		return
	}
	for i, target := range targets {
		s.recordState(target, results[i])
	}
	if appendErr {
		logger.WarnF(ctx, "[Observability] 抓取轮次部分样本写入失败（已提交其余样本）/ scrape round had partial append failures (remaining samples committed)")
	}
}

func (s *scraper) scrapeTarget(ctx context.Context, target ScrapeTarget) scrapeResult {
	round, cancel := context.WithTimeout(ctx, s.opts.scrapeTimeout())
	defer cancel()
	route := target.Route
	first, second := route.Primary, route.Alternate
	if second.Kind == "" || second.URL(route.Host) == target.URL {
		return s.fetchMetrics(round, target, target.URL, first.Kind)
	}
	s.mu.Lock()
	if state := s.states[target.key()]; state != nil && state.lastSuccessKind == second.Kind {
		first, second = second, first
	}
	s.mu.Unlock()
	deadline, _ := round.Deadline()
	attempt, stop := context.WithTimeout(round, time.Until(deadline)/2)
	result := s.fetchMetrics(attempt, target, first.URL(route.Host), first.Kind)
	stop()
	if !result.canRetry() || round.Err() != nil {
		return result
	}
	failure := result.failure()
	result = s.fetchMetrics(round, target, second.URL(route.Host), second.Kind)
	result.previous = &failure
	return result
}

func (s *scraper) fetchMetrics(ctx context.Context, target ScrapeTarget, address, kind string) scrapeResult {
	result := scrapeResult{kind: kind, url: address}
	fail := func(code string, err error) scrapeResult {
		result.code, result.err = code, err
		return result
	}
	connectionFailure := func(err error) scrapeResult {
		var networkErr net.Error
		switch {
		case errors.Is(err, context.Canceled):
			return fail("cancelled", err)
		case errors.Is(err, context.DeadlineExceeded) || errors.As(err, &networkErr) && networkErr.Timeout():
			return fail("timeout", err)
		default:
			return fail("connection", err)
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return fail("invalid_url", err)
	}
	httpClient := s.opts.HTTPClient
	if target.Transport != nil {
		httpClient = &http.Client{Transport: target.Transport, Timeout: s.opts.scrapeTimeout()}
	}
	if target.Route.VerifyEngine {
		bounded := *httpClient
		bounded.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		httpClient = &bounded
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return connectionFailure(err)
	}
	defer resp.Body.Close()
	result.statusCode = resp.StatusCode
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fail("http", fmt.Errorf("http status %d", resp.StatusCode))
	}
	parser := expfmt.NewTextParser(model.LegacyValidation)
	reader := &io.LimitedReader{R: resp.Body, N: maxExpositionBytes + 1}
	mfs, err := parser.TextToMetricFamilies(reader)
	if ctx.Err() != nil {
		return connectionFailure(ctx.Err())
	}
	if err != nil || reader.N == 0 {
		var networkErr net.Error
		if errors.As(err, &networkErr) || errors.Is(err, io.ErrUnexpectedEOF) {
			return connectionFailure(err)
		}
		return fail("invalid_metrics", errors.New("invalid exposition"))
	}
	if target.Route.VerifyEngine {
		delete(mfs, "up")
	}
	samples, err := FlattenMetricFamiliesLimited(metricFamiliesToSlice(mfs), target.Labels, s.opts.SampleLimit)
	if err != nil {
		return fail("sample_limit", err)
	}
	if target.Route.VerifyEngine && (len(samples) == 0 || !hasEngineMetric(mfs)) {
		return fail("invalid_metrics", errors.New("no engine metrics"))
	}
	result.samples = samples
	return result
}

func hasEngineMetric(families map[string]*dto.MetricFamily) bool {
	for name, family := range families {
		if len(family.Metric) > 0 && (name == "node_state" || strings.HasPrefix(name, "jvm_") || strings.HasPrefix(name, "hazelcast_") || strings.HasPrefix(name, "seatunnel_")) {
			return true
		}
	}
	return false
}

func metricFamiliesToSlice(mfs map[string]*dto.MetricFamily) []*dto.MetricFamily {
	out := make([]*dto.MetricFamily, 0, len(mfs))
	for _, mf := range mfs {
		out = append(out, mf)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].GetName() < out[j].GetName() })
	return out
}

func (s *scraper) currentTargets() []ScrapeTarget {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]ScrapeTarget, 0, len(s.targets))
	for _, target := range s.targets {
		out = append(out, target)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].URL < out[j].URL })
	return out
}

func (s *scraper) trackerFor(key string) *SeriesTracker {
	s.mu.Lock()
	defer s.mu.Unlock()
	tracker, ok := s.trackers[key]
	if !ok {
		tracker = NewSeriesTracker()
		s.trackers[key] = tracker
	}
	return tracker
}

func (s *scraper) recordState(target ScrapeTarget, result scrapeResult) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := target.key()
	state := s.states[key]
	if state == nil || s.targets[key].Route != target.Route {
		return
	}
	state.URL = ScrapeDisplayURL(result.url)
	state.Kind = result.kind
	state.Healthy = result.err == nil
	state.StatusCode = result.statusCode
	state.LastScrapeAt = time.Now().UTC()
	state.Failures = nil
	if result.err != nil {
		state.LastError = result.message()
		if result.previous != nil {
			state.Failures = append(state.Failures, *result.previous)
		}
		state.Failures = append(state.Failures, result.failure())
		return
	}
	state.LastError = ""
	state.LastSuccessAt = state.LastScrapeAt
	state.lastSuccessKind = result.kind
	if result.previous != nil {
		state.SwitchedFrom = result.previous
	}
}

func (s *scraper) targetStates() []TargetState {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]TargetState, 0, len(s.states))
	for _, state := range s.states {
		if state == nil {
			continue
		}
		out = append(out, state.clone())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].URL < out[j].URL })
	return out
}

func cloneLabels(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
