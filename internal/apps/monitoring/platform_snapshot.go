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

package monitoring

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/LeonYoah/stx/internal/apps/host"
	"github.com/LeonYoah/stx/internal/config"
	"github.com/LeonYoah/stx/internal/db"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/embedts"
	"github.com/LeonYoah/stx/internal/pkg/promquery"
	"github.com/LeonYoah/stx/internal/pkg/selfmetrics"
	"github.com/LeonYoah/stx/internal/version"
)

var ErrInvalidPlatformWindow = errors.New("invalid platform snapshot window")

type platformSnapshotCacheEntry struct {
	snapshot *PlatformSnapshot
	until    time.Time
}

type platformHostLister interface {
	List(ctx context.Context, filter *host.HostFilter) ([]*host.Host, int64, error)
	GetHeartbeatTimeout() time.Duration
	GetProcessStartedAt() time.Time
}

func (s *Service) SetPlatformHostLister(l platformHostLister) {
	s.platformHosts = l
}

type PlatformSnapshot struct {
	Available     bool                        `json:"available"`
	Reason        string                      `json:"reason,omitempty"`
	Server        *PlatformServerSnapshot     `json:"server,omitempty"`
	Agents        []PlatformAgentSnapshot     `json:"agents"`
	RecentSlowSQL []selfmetrics.SlowSQLRecord `json:"recent_slow_sql,omitempty"`
	SlowRoutes    []PlatformRouteStat         `json:"slow_routes,omitempty"`
	ErrorRoutes   []PlatformRouteStat         `json:"error_routes,omitempty"`
	Trends        *PlatformTrends             `json:"trends,omitempty"`
}

type PlatformTrends struct {
	StartMs        int64        `json:"start_ms,omitempty"`
	EndMs          int64        `json:"end_ms,omitempty"`
	StepSeconds    int          `json:"step_seconds,omitempty"`
	RSSBytes       [][2]float64 `json:"rss_bytes,omitempty"`
	HeapInuseBytes [][2]float64 `json:"heap_inuse_bytes,omitempty"`
	HTTPRPS        [][2]float64 `json:"http_rps,omitempty"`
	HTTP5xxRatio   [][2]float64 `json:"http_5xx_ratio,omitempty"`
}

type PlatformServerSnapshot struct {
	Version                string               `json:"version"`
	UptimeSeconds          float64              `json:"uptime_seconds"`
	RSSBytes               float64              `json:"rss_bytes"`
	HeapInuseBytes         float64              `json:"heap_inuse_bytes"`
	Goroutines             float64              `json:"goroutines"`
	HTTPRPS                float64              `json:"http_rps"`
	HTTP5xxRatio           float64              `json:"http_5xx_ratio"`
	HTTPP95Seconds         float64              `json:"http_p95_seconds"`
	DBOpen                 float64              `json:"db_open"`
	DBInUse                float64              `json:"db_in_use"`
	DBWaitCountRate        float64              `json:"db_wait_count_rate"`
	DBP95Seconds           float64              `json:"db_p95_seconds"`
	DBSlowQueries1h        float64              `json:"db_slow_queries_1h"`
	DBErrors1h             float64              `json:"db_errors_1h"`
	DBWaitDurationRate     float64              `json:"db_wait_duration_rate"`
	DBSlowThresholdMs      int                  `json:"db_slow_threshold_ms"`
	DBPools                []PlatformDBPool     `json:"db_pools,omitempty"`
	AgentsConnected        float64              `json:"agents_connected"`
	CPURatio               float64              `json:"cpu_ratio"`
	FDUsageRatio           float64              `json:"fd_usage_ratio"`
	GCPauseSecondsRate     float64              `json:"gc_pause_seconds_rate"`
	GRPCActiveStreams      float64              `json:"grpc_active_streams"`
	AlertDispatchDropped1h float64              `json:"alert_dispatch_dropped_1h"`
	ReconcilerErrors1h     float64              `json:"reconciler_errors_1h"`
	TSDB                   PlatformTSDBSnapshot `json:"tsdb"`
}

type PlatformDBPool struct {
	Name             string  `json:"name"`
	Open             float64 `json:"open"`
	InUse            float64 `json:"in_use"`
	WaitCountRate    float64 `json:"wait_count_rate"`
	WaitDurationRate float64 `json:"wait_duration_rate"`
}

type PlatformRouteStat struct {
	Method     string  `json:"method"`
	Route      string  `json:"route"`
	P95Seconds float64 `json:"p95_seconds,omitempty"`
	ErrorRate  float64 `json:"error_rate,omitempty"`
}

type PlatformTSDBSnapshot struct {
	HeadSeries        uint64  `json:"head_series"`
	BlocksBytes       int64   `json:"blocks_bytes"`
	CompactionsFailed float64 `json:"compactions_failed"`
	HeadBytes         int64   `json:"head_bytes"`
	SizeRetentions    float64 `json:"size_retentions"`
	OldestSampleMs    int64   `json:"oldest_sample_ms,omitempty"`
}

type PlatformAgentSnapshot struct {
	HostID              uint       `json:"host_id"`
	HostName            string     `json:"host_name"`
	Version             string     `json:"version"`
	RSSBytes            *float64   `json:"rss_bytes"`
	CPURatio            *float64   `json:"cpu_ratio"`
	Goroutines          *float64   `json:"goroutines"`
	UptimeSeconds       *float64   `json:"uptime_seconds"`
	CommandFailures1h   *float64   `json:"command_failures_1h"`
	HeapInuseBytes      *float64   `json:"heap_inuse_bytes"`
	HeartbeatFailures1h *float64   `json:"heartbeat_failures_1h"`
	LastReportAt        *time.Time `json:"last_report_at"`
	Online              bool       `json:"online"`
}

const (
	platformQueryBuildInfo       = `stx_server_build_info{job="stx_embedded"}`
	platformQueryUptime          = `time() - process_start_time_seconds{job="stx_embedded"}`
	platformQueryRSS             = `process_resident_memory_bytes{job="stx_embedded"}`
	platformQueryHeap            = `go_memstats_heap_inuse_bytes{job="stx_embedded"}`
	platformQueryGoroutines      = `go_goroutines{job="stx_embedded"}`
	platformQueryHTTPRPS         = `sum(rate(stx_server_http_requests_total[5m]))`
	platformQueryHTTP5xxRatio    = `sum(rate(stx_server_http_requests_total{code="5xx"}[5m])) / sum(rate(stx_server_http_requests_total[5m]))`
	platformQueryHTTPP95         = `histogram_quantile(0.95, sum by (le) (rate(stx_server_http_request_duration_seconds_bucket[5m])))`
	platformQueryDBOpen          = `sum(go_sql_open_connections{db_name=~"stx|stx_write|stx_read"})`
	platformQueryDBInUse         = `sum(go_sql_in_use_connections{db_name=~"stx|stx_write|stx_read"})`
	platformQueryDBWaitRate      = `sum(rate(go_sql_wait_count_total{db_name=~"stx|stx_write|stx_read"}[5m]))`
	platformQueryDBP95           = `histogram_quantile(0.95, sum by (le) (rate(stx_server_db_query_duration_seconds_bucket[5m])))`
	platformQueryDBSlow1h        = `sum(increase(stx_server_db_slow_queries_total[1h]))`
	platformQueryDBErrors1h      = `sum(increase(stx_server_db_errors_total[1h]))`
	platformQueryDBWaitDurRate   = `sum(rate(go_sql_wait_duration_seconds_total{db_name=~"stx|stx_write|stx_read"}[5m]))`
	platformQueryDBPoolOpen      = `go_sql_open_connections{db_name=~"stx|stx_write|stx_read"}`
	platformQueryDBPoolInUse     = `go_sql_in_use_connections{db_name=~"stx|stx_write|stx_read"}`
	platformQueryDBPoolWaitCount = `sum by (db_name) (rate(go_sql_wait_count_total{db_name=~"stx|stx_write|stx_read"}[5m]))`
	platformQueryDBPoolWaitDur   = `sum by (db_name) (rate(go_sql_wait_duration_seconds_total{db_name=~"stx|stx_write|stx_read"}[5m]))`
	platformQuerySlowRoutes      = `topk(5, histogram_quantile(0.95, sum by (le, method, route) (rate(stx_server_http_request_duration_seconds_bucket[5m]))))`
	platformQueryErrorRoutes     = `topk(5, sum by (method, route) (rate(stx_server_http_requests_total{code="5xx"}[5m])) > 0)`
	platformQueryAgentsConn      = `stx_server_agents_connected`
	platformQueryServerCPURate   = `rate(process_cpu_seconds_total{job="stx_embedded"}[5m])`
	platformQueryFDRatio         = `process_open_fds{job="stx_embedded"} / process_max_fds{job="stx_embedded"}`
	platformQueryGCPauseRate     = `rate(go_gc_duration_seconds_sum{job="stx_embedded"}[5m])`
	platformQueryGRPCStreams     = `sum(stx_server_grpc_streams_active)`
	platformQueryDispatchDropped = `sum(increase(stx_server_alert_dispatch_dropped_total[1h]))`
	platformQueryReconcilerErrs  = `sum(increase(stx_server_reconciler_errors_total[1h]))`
	platformQueryAgentHeap       = `stx_agent_heap_inuse_bytes`
	platformQueryAgentHeartbeat  = `sum by (host_id) (increase(stx_agent_heartbeat_failures_total[1h]))`
	platformQueryAgentRSS        = `stx_agent_process_resident_memory_bytes`
	platformQueryAgentCPURate    = `rate(stx_agent_process_cpu_seconds_total[5m])`
	platformQueryAgentGorout     = `stx_agent_goroutines`
	platformQueryAgentUptime     = `stx_agent_uptime_seconds`
	platformQueryAgentCmdFail    = `sum by (host_id) (increase(stx_agent_commands_total{result="failed"}[1h]))`
	platformQueryAgentReportAt   = `stx_agent_uptime_seconds or stx_host_load{kind="1m"}`
	platformQueryAgentBuild      = `stx_agent_build_info`
)

const (
	platformSnapshotCacheTTL        = 5 * time.Second
	platformSnapshotMaxCacheEntries = 32
	platformSnapshotQueryTimeout    = 10 * time.Second
	platformQueryParallelism        = 8
	platformDefaultStepSeconds      = 60
)

type resolvedPlatformWindow struct {
	cacheKey string
	start    time.Time
	end      time.Time
	step     int
}

func resolvePlatformWindow(rangeKey string, custom *promquery.Window, now time.Time) (resolvedPlatformWindow, error) {
	trimmed := strings.ToLower(strings.TrimSpace(rangeKey))
	if custom == nil && (trimmed == "" || trimmed == "1h") {
		end := now.UTC()
		return resolvedPlatformWindow{
			cacheKey: "preset:1h",
			start:    end.Add(-time.Hour),
			end:      end,
			step:     platformDefaultStepSeconds,
		}, nil
	}
	rangeName, start, end, err := promquery.ResolveWindow(trimmed, custom, now)
	if err != nil {
		return resolvedPlatformWindow{}, fmt.Errorf("%w: %w", ErrInvalidPlatformWindow, err)
	}
	if custom != nil {
		step := promquery.AutoStep(end.Sub(start))
		return resolvedPlatformWindow{
			cacheKey: fmt.Sprintf("custom:%d:%d:%d", start.UnixMilli(), end.UnixMilli(), step),
			start:    start,
			end:      end,
			step:     step,
		}, nil
	}
	step := promquery.RangeSteps[rangeName]
	if step <= 0 {
		step = promquery.AutoStep(end.Sub(start))
	}
	return resolvedPlatformWindow{
		cacheKey: "preset:" + rangeName,
		start:    start,
		end:      end,
		step:     step,
	}, nil
}

func (s *Service) GetPlatformSnapshot(ctx context.Context) (*PlatformSnapshot, error) {
	return s.GetPlatformSnapshotWithWindow(ctx, "", nil)
}

func (s *Service) GetPlatformSnapshotWithWindow(
	ctx context.Context,
	rangeKey string,
	custom *promquery.Window,
) (*PlatformSnapshot, error) {
	now := time.Now()
	win, err := resolvePlatformWindow(rangeKey, custom, now)
	if err != nil {
		return nil, err
	}
	if cached, ok := s.readPlatformSnapshotCache(win.cacheKey); ok {
		return cached, nil
	}
	v, err, _ := s.platformSnapshotGroup.Do(win.cacheKey, func() (interface{}, error) {
		if cached, ok := s.readPlatformSnapshotCache(win.cacheKey); ok {
			return cached, nil
		}
		queryCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), platformSnapshotQueryTimeout)
		defer cancel()
		snap := s.computePlatformSnapshot(queryCtx, now, win)
		s.storePlatformSnapshotCache(win.cacheKey, snap)
		return snap, nil
	})
	if err != nil {
		return nil, err
	}
	snap, _ := v.(*PlatformSnapshot)
	if snap == nil {
		snap = &PlatformSnapshot{Agents: []PlatformAgentSnapshot{}}
	}
	return snap, nil
}

func (s *Service) readPlatformSnapshotCache(cacheKey string) (*PlatformSnapshot, bool) {
	s.platformSnapshotCacheMu.Lock()
	defer s.platformSnapshotCacheMu.Unlock()
	if s.platformSnapshotCaches == nil {
		return nil, false
	}
	entry, ok := s.platformSnapshotCaches[cacheKey]
	if !ok || entry.snapshot == nil || time.Now().After(entry.until) {
		delete(s.platformSnapshotCaches, cacheKey)
		return nil, false
	}
	return entry.snapshot, true
}

func (s *Service) storePlatformSnapshotCache(cacheKey string, snap *PlatformSnapshot) {
	s.platformSnapshotCacheMu.Lock()
	defer s.platformSnapshotCacheMu.Unlock()
	if s.platformSnapshotCaches == nil {
		s.platformSnapshotCaches = make(map[string]platformSnapshotCacheEntry)
	}
	now := time.Now()
	for k, entry := range s.platformSnapshotCaches {
		if now.After(entry.until) {
			delete(s.platformSnapshotCaches, k)
		}
	}
	if len(s.platformSnapshotCaches) >= platformSnapshotMaxCacheEntries {
		if _, exists := s.platformSnapshotCaches[cacheKey]; !exists {
			var oldestKey string
			var oldestTime time.Time
			for k, entry := range s.platformSnapshotCaches {
				if oldestKey == "" || entry.until.Before(oldestTime) {
					oldestKey = k
					oldestTime = entry.until
				}
			}
			if oldestKey != "" {
				delete(s.platformSnapshotCaches, oldestKey)
			}
		}
	}
	s.platformSnapshotCaches[cacheKey] = platformSnapshotCacheEntry{
		snapshot: snap,
		until:    now.Add(platformSnapshotCacheTTL),
	}
}

func (s *Service) computePlatformSnapshot(
	ctx context.Context,
	now time.Time,
	win resolvedPlatformWindow,
) *PlatformSnapshot {
	snap := &PlatformSnapshot{Agents: []PlatformAgentSnapshot{}}
	if reason := promquery.UnavailableReason(); reason != "" {
		snap.Reason = reason
		return snap
	}
	snap.Available = true
	platformParallel(
		func() { snap.Server = s.platformServerSnapshot(ctx, now) },
		func() { snap.Agents = s.platformAgentSnapshots(ctx, now) },
		func() { snap.Trends = platformTrends(ctx, win.start, win.end, win.step) },
		func() { snap.SlowRoutes = platformRouteStats(ctx, platformQuerySlowRoutes, now, true) },
		func() { snap.ErrorRoutes = platformRouteStats(ctx, platformQueryErrorRoutes, now, false) },
	)
	snap.RecentSlowSQL = selfmetrics.RecentSlowSQL(platformRecentSlowSQLLimit)
	return snap
}

func platformParallel(fns ...func()) {
	var wg sync.WaitGroup
	sem := make(chan struct{}, platformQueryParallelism)
	for _, fn := range fns {
		if fn == nil {
			continue
		}
		wg.Add(1)
		go func(f func()) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			f()
		}(fn)
	}
	wg.Wait()
}

func platformTrends(ctx context.Context, start, end time.Time, step int) *PlatformTrends {
	rateWin := promquery.RangeWindow(step, 5*time.Minute)
	rssExpr := promquery.SampleGauge(step, "avg", platformQueryRSS)
	heapExpr := promquery.SampleGauge(step, "avg", platformQueryHeap)
	rpsExpr := fmt.Sprintf(`sum(rate(stx_server_http_requests_total[%s]))`, rateWin)
	ratioExpr := fmt.Sprintf(
		`sum(rate(stx_server_http_requests_total{code="5xx"}[%s])) / sum(rate(stx_server_http_requests_total[%s]))`,
		rateWin,
		rateWin,
	)
	firstPoints := func(promQL string) [][2]float64 {
		series, err := promquery.Range(ctx, promQL, start, end, step)
		if err != nil || len(series) == 0 {
			if err != nil {
				logger.WarnF(ctx, "platform trend query failed expr=%q: %v", promQL, err)
			}
			return nil
		}
		return series[0].Points
	}
	out := &PlatformTrends{
		StartMs:     start.UnixMilli(),
		EndMs:       end.UnixMilli(),
		StepSeconds: step,
	}
	platformParallel(
		func() { out.RSSBytes = firstPoints(rssExpr) },
		func() { out.HeapInuseBytes = firstPoints(heapExpr) },
		func() { out.HTTPRPS = firstPoints(rpsExpr) },
		func() { out.HTTP5xxRatio = firstPoints(ratioExpr) },
	)
	return out
}

func (s *Service) platformServerSnapshot(ctx context.Context, now time.Time) *PlatformServerSnapshot {
	out := &PlatformServerSnapshot{Version: version.Version}
	for _, sample := range platformInstant(ctx, platformQueryBuildInfo, now) {
		if v := sample.Metric["version"]; v != "" {
			out.Version = v
		}
	}
	out.DBSlowThresholdMs = platformSlowThresholdMs()
	platformParallel(
		func() { out.UptimeSeconds = platformScalar(ctx, platformQueryUptime, now) },
		func() { out.RSSBytes = platformScalar(ctx, platformQueryRSS, now) },
		func() { out.HeapInuseBytes = platformScalar(ctx, platformQueryHeap, now) },
		func() { out.Goroutines = platformScalar(ctx, platformQueryGoroutines, now) },
		func() { out.HTTPRPS = platformScalar(ctx, platformQueryHTTPRPS, now) },
		func() { out.HTTP5xxRatio = platformScalar(ctx, platformQueryHTTP5xxRatio, now) },
		func() { out.HTTPP95Seconds = platformScalar(ctx, platformQueryHTTPP95, now) },
		func() { out.DBOpen = platformScalar(ctx, platformQueryDBOpen, now) },
		func() { out.DBInUse = platformScalar(ctx, platformQueryDBInUse, now) },
		func() { out.DBWaitCountRate = platformScalar(ctx, platformQueryDBWaitRate, now) },
		func() { out.DBP95Seconds = platformScalar(ctx, platformQueryDBP95, now) },
		func() { out.DBSlowQueries1h = platformScalar(ctx, platformQueryDBSlow1h, now) },
		func() { out.DBErrors1h = platformScalar(ctx, platformQueryDBErrors1h, now) },
		func() { out.DBWaitDurationRate = platformScalar(ctx, platformQueryDBWaitDurRate, now) },
		func() { out.DBPools = platformDBPools(ctx, now) },
		func() { out.AgentsConnected = platformScalar(ctx, platformQueryAgentsConn, now) },
		func() { out.CPURatio = platformScalar(ctx, platformQueryServerCPURate, now) },
		func() { out.FDUsageRatio = platformScalar(ctx, platformQueryFDRatio, now) },
		func() { out.GCPauseSecondsRate = platformScalar(ctx, platformQueryGCPauseRate, now) },
		func() { out.GRPCActiveStreams = platformScalar(ctx, platformQueryGRPCStreams, now) },
		func() { out.AlertDispatchDropped1h = platformScalar(ctx, platformQueryDispatchDropped, now) },
		func() { out.ReconcilerErrors1h = platformScalar(ctx, platformQueryReconcilerErrs, now) },
	)
	if status, ok := embedts.GetStorageStatus(); ok {
		out.TSDB = PlatformTSDBSnapshot{
			HeadSeries:        status.HeadSeries,
			BlocksBytes:       status.BlocksBytes,
			CompactionsFailed: status.CompactionsFailed,
			HeadBytes:         status.HeadBytes,
			SizeRetentions:    status.SizeRetentions,
		}
		if status.HasOldest {
			out.TSDB.OldestSampleMs = status.OldestSampleMs
		}
	}
	return out
}

func (s *Service) platformAgentSnapshots(ctx context.Context, now time.Time) []PlatformAgentSnapshot {
	out := []PlatformAgentSnapshot{}
	if s.platformHosts == nil {
		return out
	}
	hosts, _, err := s.platformHosts.List(ctx, &host.HostFilter{
		HostType: host.HostTypeBareMetal,
		PageSize: 10000,
	})
	if err != nil {
		logger.WarnF(ctx, "failed to list hosts for platform snapshot, agent list left empty: %v", err)
		return out
	}

	var rss, cpuRate, goroutines, uptime, cmdFail, heapInuse, heartbeatFail map[uint]*float64
	var reportAt map[uint]int64
	buildVersions := map[uint]string{}
	platformParallel(
		func() { rss = platformByHost(ctx, platformQueryAgentRSS, now) },
		func() { cpuRate = platformByHost(ctx, platformQueryAgentCPURate, now) },
		func() { goroutines = platformByHost(ctx, platformQueryAgentGorout, now) },
		func() { uptime = platformByHost(ctx, platformQueryAgentUptime, now) },
		func() { cmdFail = platformByHost(ctx, platformQueryAgentCmdFail, now) },
		func() { heapInuse = platformByHost(ctx, platformQueryAgentHeap, now) },
		func() { heartbeatFail = platformByHost(ctx, platformQueryAgentHeartbeat, now) },
		func() { reportAt = platformLastReportAt(ctx, platformQueryAgentReportAt, now) },
		func() {
			for _, sample := range platformInstant(ctx, platformQueryAgentBuild, now) {
				if hid, ok := platformHostID(sample.Metric); ok {
					buildVersions[hid] = sample.Metric["version"]
				}
			}
		},
	)

	timeout := s.platformHosts.GetHeartbeatTimeout()
	since := s.platformHosts.GetProcessStartedAt()
	for _, h := range hosts {
		if h == nil {
			continue
		}
		agent := PlatformAgentSnapshot{
			HostID:   h.ID,
			HostName: h.Name,
			Version:  h.AgentVersion,
			Online:   h.IsOnlineWithSince(timeout, since),
		}
		if agent.Version == "" {
			agent.Version = buildVersions[h.ID]
		}
		if v, ok := rss[h.ID]; ok {
			agent.RSSBytes = v
		}
		if v, ok := cpuRate[h.ID]; ok {
			agent.CPURatio = v
		}
		if v, ok := goroutines[h.ID]; ok {
			agent.Goroutines = v
		}
		if v, ok := uptime[h.ID]; ok {
			agent.UptimeSeconds = v
		}
		if v, ok := cmdFail[h.ID]; ok {
			agent.CommandFailures1h = v
		}
		if v, ok := heapInuse[h.ID]; ok {
			agent.HeapInuseBytes = v
		}
		if v, ok := heartbeatFail[h.ID]; ok {
			agent.HeartbeatFailures1h = v
		}
		if v, ok := reportAt[h.ID]; ok {
			ts := time.UnixMilli(v)
			agent.LastReportAt = &ts
		}
		out = append(out, agent)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].HostID < out[j].HostID })
	return out
}

func platformInstant(ctx context.Context, promQL string, at time.Time) []promquery.Sample {
	samples, err := promquery.Instant(ctx, promQL, at)
	if err != nil {
		logger.WarnF(ctx, "platform snapshot query failed expr=%q: %v", promQL, err)
		return nil
	}
	return samples
}

func platformScalar(ctx context.Context, promQL string, at time.Time) float64 {
	samples := platformInstant(ctx, promQL, at)
	if len(samples) == 0 {
		return 0
	}
	v := samples[0].Value
	if v != v {
		return 0
	}
	return v
}

func platformHostID(metric map[string]string) (uint, bool) {
	raw, ok := metric["host_id"]
	if !ok || raw == "" {
		return 0, false
	}
	id, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		return 0, false
	}
	return uint(id), true
}

func platformLastReportAt(ctx context.Context, promQL string, at time.Time) map[uint]int64 {
	out := map[uint]int64{}
	for _, sample := range platformInstant(ctx, promQL, at) {
		hid, ok := platformHostID(sample.Metric)
		if !ok {
			continue
		}
		if sample.TsMs > out[hid] {
			out[hid] = sample.TsMs
		}
	}
	return out
}

func platformByHost(ctx context.Context, promQL string, at time.Time) map[uint]*float64 {
	out := map[uint]*float64{}
	for _, sample := range platformInstant(ctx, promQL, at) {
		hid, ok := platformHostID(sample.Metric)
		if !ok {
			continue
		}
		v := sample.Value
		out[hid] = &v
	}
	return out
}

const (
	platformRecentSlowSQLLimit = 20
)

func platformSlowThresholdMs() int {
	if v := config.Config.Database.SlowThresholdMs; v > 0 {
		return v
	}
	return int(db.DefaultSlowSQLThreshold / time.Millisecond)
}

func platformDBPools(ctx context.Context, now time.Time) []PlatformDBPool {
	open := platformByLabel(ctx, platformQueryDBPoolOpen, now, "db_name")
	inUse := platformByLabel(ctx, platformQueryDBPoolInUse, now, "db_name")
	waitCount := platformByLabel(ctx, platformQueryDBPoolWaitCount, now, "db_name")
	waitDur := platformByLabel(ctx, platformQueryDBPoolWaitDur, now, "db_name")
	names := map[string]struct{}{}
	for name := range open {
		names[name] = struct{}{}
	}
	for name := range inUse {
		names[name] = struct{}{}
	}
	if len(names) == 0 {
		return nil
	}
	ordered := make([]string, 0, len(names))
	for name := range names {
		ordered = append(ordered, name)
	}
	sort.Strings(ordered)
	out := make([]PlatformDBPool, 0, len(ordered))
	for _, name := range ordered {
		out = append(out, PlatformDBPool{
			Name:             platformDBPoolDisplayName(name),
			Open:             open[name],
			InUse:            inUse[name],
			WaitCountRate:    waitCount[name],
			WaitDurationRate: waitDur[name],
		})
	}
	return out
}

func platformDBPoolDisplayName(name string) string {
	switch name {
	case "stx_write":
		return "write"
	case "stx_read":
		return "read"
	default:
		return "default"
	}
}

func platformByLabel(ctx context.Context, promQL string, at time.Time, label string) map[string]float64 {
	out := map[string]float64{}
	for _, sample := range platformInstant(ctx, promQL, at) {
		key := sample.Metric[label]
		if key == "" {
			continue
		}
		out[key] = sample.Value
	}
	return out
}

func platformRouteStats(ctx context.Context, promQL string, at time.Time, slow bool) []PlatformRouteStat {
	samples := platformInstant(ctx, promQL, at)
	if len(samples) == 0 {
		return nil
	}
	out := make([]PlatformRouteStat, 0, len(samples))
	for _, sample := range samples {
		if sample.Value != sample.Value {
			continue
		}
		stat := PlatformRouteStat{
			Method: sample.Metric["method"],
			Route:  sample.Metric["route"],
		}
		if slow {
			stat.P95Seconds = sample.Value
		} else {
			stat.ErrorRate = sample.Value
		}
		out = append(out, stat)
	}
	return out
}
