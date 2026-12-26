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
package dashboard

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	gosync "sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/LeonYoah/stx/internal/apps/auth"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	syncapp "github.com/LeonYoah/stx/internal/apps/sync"
	"github.com/LeonYoah/stx/internal/config"
	"github.com/LeonYoah/stx/internal/pkg/embedts"
	"github.com/LeonYoah/stx/internal/pkg/locale"
	"github.com/LeonYoah/stx/internal/pkg/promquery"
)

const (
	jobRankLimit      = 8
	checkpointLimit   = 10
	hotspotLimit      = 5
	unknownPluginName = "?"
)

var ErrInvalidJobDashboardQuery = errors.New("dashboard: invalid job dashboard query")

type JobDashboardSource interface {
	DescribeJobsForDashboard(ctx context.Context, actor executionapp.Actor, ids []uint) (map[uint]syncapp.JobBrief, error)
	JobRunCalendar(ctx context.Context, clusterID uint, weeks int, now time.Time) (*syncapp.JobCalendar, error)
	JobAnnotationsBetween(ctx context.Context, actor executionapp.Actor, clusterID uint, start, end time.Time) ([]syncapp.JobAnnotation, error)
}

type JobRank struct {
	JobID              uint     `json:"job_id"`
	TaskID             uint     `json:"task_id,omitempty"`
	ClusterID          uint     `json:"cluster_id,omitempty"`
	ClusterEnvironment string   `json:"cluster_environment,omitempty"`
	Name               string   `json:"name"`
	Value      float64  `json:"value"`
	Viewable   bool     `json:"viewable"`
	MaxSeconds *float64 `json:"max_seconds,omitempty"`
	Failures   *float64 `json:"failures,omitempty"`
	Kind       string   `json:"kind,omitempty"`
	Vertex     string   `json:"vertex,omitempty"`
}

type FlowLink struct {
	Source string  `json:"source"`
	Sink   string  `json:"sink"`
	Value  float64 `json:"value"`
}

type ThroughputSeries struct {
	Key    string       `json:"key"`
	Points [][2]float64 `json:"points"`
}

type JobDashboard struct {
	Source        string                  `json:"source"`
	Reason        string                  `json:"reason,omitempty"`
	Environment   string                  `json:"environment,omitempty"`
	Range         string                  `json:"range"`
	StartMs       int64                   `json:"start_ms"`
	EndMs         int64                   `json:"end_ms"`
	StepSeconds   int                     `json:"step_seconds"`
	WindowSeconds int                     `json:"window_seconds"`
	Throughput    []ThroughputSeries      `json:"throughput"`
	Annotations   []syncapp.JobAnnotation `json:"annotations"`
	TopWrite      []JobRank               `json:"top_write"`
	TopCDC        []JobRank               `json:"top_cdc"`
	Flow          []FlowLink              `json:"flow"`
	Checkpoints   []JobRank               `json:"checkpoints"`
	Hotspots      []JobRank               `json:"hotspots"`
	Calendar      *syncapp.JobCalendar    `json:"calendar"`
	PartialErrors []string                `json:"partial_errors,omitempty"`
}

const jobDashboardAnnotationLimit = 50

type JobDashboardService struct {
	jobs             JobDashboardSource
	clusters         dashboardClusterLister
	now              func() time.Time
	rangeQuery       rangeQueryFunc
	instantQuery     instantQueryFunc
	instantLongQuery instantQueryFunc
}

func NewJobDashboardService(jobs JobDashboardSource) *JobDashboardService {
	return &JobDashboardService{jobs: jobs, now: time.Now, rangeQuery: dashboardPromCache.wrapRange(promquery.Range), instantQuery: dashboardPromCache.wrapInstant(promquery.Instant), instantLongQuery: dashboardPromCache.wrapInstant(promquery.InstantLong)}
}

func (s *JobDashboardService) SetClusterSource(clusters dashboardClusterLister) {
	s.clusters = clusters
}

func (s *JobDashboardService) GetJobDashboard(ctx context.Context, actor executionapp.Actor, clusterID uint, rangeKey string, custom *promquery.Window, weeks int) (*JobDashboard, error) {
	return s.GetJobDashboardForEnvironment(ctx, actor, clusterID, rangeKey, custom, weeks, "")
}

func (s *JobDashboardService) GetJobDashboardForEnvironment(ctx context.Context, actor executionapp.Actor, clusterID uint, rangeKey string, custom *promquery.Window, weeks int, envFilter string) (*JobDashboard, error) {
	now := s.now().UTC()
	rangeName, start, end, err := promquery.ResolveWindow(rangeKey, custom, alignPresetNow(now, custom))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidJobDashboardQuery, err)
	}
	step := promquery.RangeSteps[rangeName]
	if step == 0 {
		step = promquery.AutoStep(end.Sub(start))
	}
	span := int(end.Sub(start).Seconds())
	out := &JobDashboard{
		Environment: envFilter, Range: rangeName, StartMs: start.UnixMilli(), EndMs: end.UnixMilli(), StepSeconds: step, WindowSeconds: span,
		Throughput: []ThroughputSeries{}, Annotations: []syncapp.JobAnnotation{}, TopWrite: []JobRank{}, TopCDC: []JobRank{},
		Flow: []FlowLink{}, Checkpoints: []JobRank{}, Hotspots: []JobRank{},
	}

	clusterEnvByID, _, envErr := loadClusterEnvMap(ctx, s.clusters)
	if envErr != nil && envFilter != "" {
		out.PartialErrors = append(out.PartialErrors, "clusters")
		if reason := promquery.UnavailableReason(); reason != "" {
			out.Source, out.Reason = promquery.SourceNone, reason
		} else {
			out.Source = promquery.SourcePrometheus
		}
		return out, nil
	}

	var matchedIDs []uint
	if envFilter != "" {
		if clusterID > 0 {
			env, ok := clusterEnvByID[clusterID]
			if !ok || !matchesEnvironment(env, envFilter) {
				if reason := promquery.UnavailableReason(); reason != "" {
					out.Source, out.Reason = promquery.SourceNone, reason
				} else {
					out.Source = promquery.SourcePrometheus
				}
				return out, nil
			}
			matchedIDs = []uint{clusterID}
		} else {
			matchedIDs = matchingClusterIDs(clusterEnvByID, envFilter)
			if len(matchedIDs) == 0 {
				if reason := promquery.UnavailableReason(); reason != "" {
					out.Source, out.Reason = promquery.SourceNone, reason
				} else {
					out.Source = promquery.SourcePrometheus
				}
				return out, nil
			}
		}
	}

	if s.jobs != nil {
		if envFilter == "" || clusterID > 0 || len(matchedIDs) == 1 {
			targetID := clusterID
			if targetID == 0 && len(matchedIDs) == 1 {
				targetID = matchedIDs[0]
			}
			if cal, err := s.jobs.JobRunCalendar(ctx, targetID, weeks, now); err != nil {
				out.PartialErrors = append(out.PartialErrors, "calendar")
			} else {
				out.Calendar = cal
			}
			if items, err := s.jobs.JobAnnotationsBetween(ctx, actor, targetID, start, end); err != nil {
				out.PartialErrors = append(out.PartialErrors, "annotations")
			} else {
				out.Annotations = items
			}
		} else {
			cals := make([]*syncapp.JobCalendar, 0, len(matchedIDs))
			calFailed := false
			annotations := make([]syncapp.JobAnnotation, 0)
			annFailed := false
			for _, cid := range matchedIDs {
				if cal, err := s.jobs.JobRunCalendar(ctx, cid, weeks, now); err != nil {
					calFailed = true
				} else if cal != nil {
					cals = append(cals, cal)
				}
				if items, err := s.jobs.JobAnnotationsBetween(ctx, actor, cid, start, end); err != nil {
					annFailed = true
				} else {
					annotations = append(annotations, items...)
				}
			}
			if calFailed {
				out.PartialErrors = append(out.PartialErrors, "calendar")
			}
			if len(cals) > 0 {
				out.Calendar = mergeJobCalendars(cals)
			}
			if annFailed {
				out.PartialErrors = append(out.PartialErrors, "annotations")
			}
			sort.Slice(annotations, func(i, j int) bool { return annotations[i].TsMs > annotations[j].TsMs })
			if len(annotations) > jobDashboardAnnotationLimit {
				annotations = annotations[:jobDashboardAnnotationLimit]
			}
			out.Annotations = annotations
		}
	}

	if reason := promquery.UnavailableReason(); reason != "" {
		out.Source, out.Reason = promquery.SourceNone, reason
		return out, nil
	}
	out.Source = promquery.SourcePrometheus
	sel := ""
	if clusterID > 0 {
		sel = clusterSelectorForIDs([]uint{clusterID})
	} else if envFilter != "" {
		sel = clusterSelectorForIDs(matchedIDs)
	}
	s.fillMetrics(ctx, out, actor, sel, clusterEnvByID, start, end, step, span)
	return out, nil
}

func mergeJobCalendars(cals []*syncapp.JobCalendar) *syncapp.JobCalendar {
	if len(cals) == 1 {
		return cals[0]
	}
	base := cals[0]
	out := &syncapp.JobCalendar{
		Weeks:   base.Weeks,
		EndDate: base.EndDate,
		Runs:    make([][]int, len(base.Runs)),
		Failed:  make([][]int, len(base.Failed)),
	}
	for w := range base.Runs {
		out.Runs[w] = make([]int, len(base.Runs[w]))
	}
	for w := range base.Failed {
		out.Failed[w] = make([]int, len(base.Failed[w]))
	}
	for _, cal := range cals {
		if cal == nil {
			continue
		}
		for w := range cal.Runs {
			if w >= len(out.Runs) {
				break
			}
			for d := range cal.Runs[w] {
				if d >= len(out.Runs[w]) {
					break
				}
				out.Runs[w][d] += cal.Runs[w][d]
			}
		}
		for w := range cal.Failed {
			if w >= len(out.Failed) {
				break
			}
			for d := range cal.Failed[w] {
				if d >= len(out.Failed[w]) {
					break
				}
				out.Failed[w][d] += cal.Failed[w][d]
			}
		}
	}
	return out
}

func (s *JobDashboardService) fillMetrics(ctx context.Context, out *JobDashboard, actor executionapp.Actor, sel string, clusterEnvByID map[uint]string, start, end time.Time, step, span int) {
	window := fmt.Sprintf("%ds", span)
	rateWindow := promquery.RangeWindow(step, time.Minute)
	tasks := []*promTask{
		{key: "read", step: step, query: fmt.Sprintf(`sum(rate(stx_job_source_received_rows_total{%s}[%s]))`, sel, rateWindow)},
		{key: "write", step: step, query: fmt.Sprintf(`sum(rate(stx_job_sink_write_rows_total{%s}[%s]))`, sel, rateWindow)},
		{key: "read_bytes", step: step, query: fmt.Sprintf(`sum(rate(stx_job_source_received_bytes_total{%s}[%s]))`, sel, rateWindow)},
		{key: "write_bytes", step: step, query: fmt.Sprintf(`sum(rate(stx_job_sink_write_bytes_total{%s}[%s]))`, sel, rateWindow)},
		{key: "written", instant: true, query: fmt.Sprintf(`sum by (job_id) (increase(stx_job_sink_write_rows_total{%s}[%s]))`, sel, window)},
		{key: "top_write", instant: true, query: topWriteQuery(sel, window, span, dashboardScrapeIntervalSeconds())},
		{key: "cdc", instant: true, query: fmt.Sprintf(`topk(%d, max by (job_id) (max_over_time(stx_job_cdc_delay_seconds{%s}[%s])))`, jobRankLimit, sel, window)},
		{key: "ckpt_duration", instant: true, query: fmt.Sprintf(`topk(%d, max by (job_id) (max_over_time(stx_job_checkpoint_duration_seconds{%s}[%s])))`, checkpointLimit, sel, window)},
		{key: "ckpt_failed", instant: true, query: fmt.Sprintf(`sum by (job_id) (increase(stx_job_checkpoint_failed_total{%s}[%s]))`, sel, window)},
		{key: "busy", instant: true, query: fmt.Sprintf(`topk(%d, max by (job_id, vertex) (max_over_time(stx_job_vertex_busy_ratio{%s}[%s])))`, hotspotLimit, sel, window)},
		{key: "backpressure", instant: true, query: fmt.Sprintf(`topk(%d, max by (job_id, edge) (max_over_time(stx_job_edge_backpressure_ratio{%s}[%s])))`, hotspotLimit, sel, window)},
	}
	instantFn := s.instantQuery
	if end.Sub(start) > promquery.LongWindowSpan {
		instantFn = s.instantLongQuery
	}
	var wg gosync.WaitGroup
	for _, task := range tasks {
		wg.Add(1)
		go func(task *promTask) {
			defer wg.Done()
			if task.instant {
				task.samples, task.err = instantFn(ctx, task.query, end)
			} else {
				task.series, task.err = s.rangeQuery(ctx, task.query, start, end, task.step)
			}
		}(task)
	}
	wg.Wait()
	byKey := map[string]*promTask{}
	for _, task := range tasks {
		byKey[task.key] = task
		if task.err != nil {
			out.PartialErrors = append(out.PartialErrors, task.key)
		}
	}
	for _, key := range []string{"read", "write", "read_bytes", "write_bytes"} {
		points := [][2]float64{}
		if series := byKey[key].series; len(series) > 0 {
			points = series[0].Points
		}
		out.Throughput = append(out.Throughput, ThroughputSeries{Key: key, Points: points})
	}

	idSet := map[uint]struct{}{}
	for _, key := range []string{"written", "top_write", "cdc", "ckpt_duration", "ckpt_failed", "busy", "backpressure"} {
		for _, sample := range byKey[key].samples {
			if id := sampleJobID(sample); id > 0 {
				idSet[id] = struct{}{}
			}
		}
	}
	ids := make([]uint, 0, len(idSet))
	for id := range idSet {
		ids = append(ids, id)
	}
	briefs := map[uint]syncapp.JobBrief{}
	if s.jobs != nil && len(ids) > 0 {
		if found, err := s.jobs.DescribeJobsForDashboard(ctx, actor, ids); err != nil {
			out.PartialErrors = append(out.PartialErrors, "jobs")
		} else {
			briefs = found
		}
	}
	rank := func(sample promquery.Sample, value float64) JobRank {
		id := sampleJobID(sample)
		item := JobRank{JobID: id, Value: value, Name: locale.Pick(ctx, "已清理作业", "Cleaned-up job")}
		if brief, ok := briefs[id]; ok {
			item.TaskID, item.ClusterID, item.Name, item.Viewable = brief.TaskID, brief.ClusterID, brief.Name, brief.Viewable
			item.ClusterEnvironment = normalizeStoredEnvironment(clusterEnvByID[brief.ClusterID])
		}
		return item
	}

	written := byKey["written"].samples
	topWrite := byKey["top_write"].samples
	sort.Slice(topWrite, func(i, j int) bool { return topWrite[i].Value > topWrite[j].Value })
	for _, sample := range topWrite {
		if sample.Value <= 0 || math.IsNaN(sample.Value) || math.IsInf(sample.Value, 0) || len(out.TopWrite) >= jobRankLimit {
			continue
		}
		out.TopWrite = append(out.TopWrite, rank(sample, sample.Value))
	}
	out.TopCDC = rankedSamples(byKey["cdc"].samples, rank, jobRankLimit)

	failures := map[uint]float64{}
	for _, sample := range byKey["ckpt_failed"].samples {
		failures[sampleJobID(sample)] = sample.Value
	}
	for _, item := range rankedSamples(byKey["ckpt_duration"].samples, rank, checkpointLimit) {
		maxSeconds, failed := item.Value, failures[item.JobID]
		item.MaxSeconds, item.Failures = &maxSeconds, &failed
		out.Checkpoints = append(out.Checkpoints, item)
	}
	for _, kind := range []struct{ key, label string }{{"busy", "vertex"}, {"backpressure", "edge"}} {
		samples := append([]promquery.Sample{}, byKey[kind.key].samples...)
		sort.Slice(samples, func(i, j int) bool { return samples[i].Value > samples[j].Value })
		for i, sample := range samples {
			if i >= hotspotLimit || sample.Value <= 0 {
				break
			}
			item := rank(sample, sample.Value)
			item.Kind, item.Vertex = kind.key, sample.Metric[kind.label]
			out.Hotspots = append(out.Hotspots, item)
		}
	}
	sort.SliceStable(out.Hotspots, func(i, j int) bool { return out.Hotspots[i].Value > out.Hotspots[j].Value })
	out.Flow = buildFlow(written, briefs)
}

func dashboardScrapeIntervalSeconds() float64 {
	if config.Config != nil {
		if opts, err := embedts.ScrapeOptionsFromObservability(config.Config.Observability); err == nil {
			return opts.Interval.Seconds()
		}
	}
	return embedts.DefaultScrapeInterval.Seconds()
}

func topWriteQuery(selector, window string, span int, scrapeIntervalSeconds float64) string {
	return fmt.Sprintf(`topk(%d, sum by (job_id) (increase(stx_job_sink_write_rows_total{%s}[%s])) / clamp_max(clamp_min((sum by (job_id) (count_over_time(stx_job_sink_write_rows_total{%s}[%s])) - 1) * %g, %g), %d))`, jobRankLimit, selector, window, selector, window, scrapeIntervalSeconds, scrapeIntervalSeconds, span)
}

func rankedSamples(samples []promquery.Sample, rank func(promquery.Sample, float64) JobRank, limit int) []JobRank {
	sorted := append([]promquery.Sample{}, samples...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Value > sorted[j].Value })
	out := []JobRank{}
	for _, sample := range sorted {
		if sample.Value <= 0 || len(out) >= limit {
			continue
		}
		out = append(out, rank(sample, sample.Value))
	}
	return out
}

func buildFlow(written []promquery.Sample, briefs map[uint]syncapp.JobBrief) []FlowLink {
	totals := map[[2]string]float64{}
	for _, sample := range written {
		if sample.Value <= 0 {
			continue
		}
		brief := briefs[sampleJobID(sample)]
		source := unknownPluginName
		if len(brief.Sources) > 0 {
			source = strings.Join(brief.Sources, " + ")
		}
		sinks := brief.Sinks
		if len(sinks) == 0 {
			sinks = []string{unknownPluginName}
		}
		share := sample.Value / float64(len(sinks))
		for _, sink := range sinks {
			totals[[2]string{source, sink}] += share
		}
	}
	out := make([]FlowLink, 0, len(totals))
	for pair, value := range totals {
		out = append(out, FlowLink{Source: pair[0], Sink: pair[1], Value: value})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Value != out[j].Value {
			return out[i].Value > out[j].Value
		}
		return out[i].Source+out[i].Sink < out[j].Source+out[j].Sink
	})
	return out
}

func sampleJobID(sample promquery.Sample) uint {
	id, err := strconv.ParseUint(strings.TrimSpace(sample.Metric["job_id"]), 10, 64)
	if err != nil {
		return 0
	}
	return uint(id)
}

type JobDashboardHandler struct {
	service *JobDashboardService
}

func NewJobDashboardHandler(service *JobDashboardService) *JobDashboardHandler {
	return &JobDashboardHandler{service: service}
}

// @Summary 首页作业大盘（吞吐 / Top N / 流向 / Checkpoint / 热点 / 运行日历）
// @Tags Dashboard
// @Produce json
// @Param cluster_id query int false "集群 ID，空表示全部集群"
// @Param range query string false "时间范围：15m|1h|6h|24h|7d|30d|90d|1y" default(1h)
// @Param start query string false "自定义起点：RFC3339 或秒 / 毫秒时间戳，优先于 range"
// @Param end query string false "自定义终点，缺省为当前时间；跨度不超过 366 天"
// @Param weeks query int false "运行日历周数（1~52）" default(16)
// @Success 200 {object} DashboardDataResponse{data=JobDashboard}
// @Failure 400 {object} DashboardDataResponse
// @Router /api/v1/dashboard/home/jobs [get]
func (h *JobDashboardHandler) GetJobDashboard(c *gin.Context) {
	var clusterID uint
	if raw := strings.TrimSpace(c.Query("cluster_id")); raw != "" {
		parsed, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			c.JSON(http.StatusBadRequest, DashboardDataResponse{ErrorMsg: "invalid cluster_id"})
			return
		}
		clusterID = uint(parsed)
	}
	weeks := 16
	if raw := strings.TrimSpace(c.Query("weeks")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 52 {
			c.JSON(http.StatusBadRequest, DashboardDataResponse{ErrorMsg: "weeks must be 1-52"})
			return
		}
		weeks = parsed
	}
	envFilter, err := parseEnvironmentQuery(c.Query("environment"))
	if err != nil {
		c.JSON(http.StatusBadRequest, DashboardDataResponse{ErrorMsg: invalidEnvironmentMessage(c.Request.Context())})
		return
	}
	window, err := promquery.ParseWindow(c.Query("start"), c.Query("end"), time.Now())
	if err != nil {
		c.JSON(http.StatusBadRequest, DashboardDataResponse{ErrorMsg: err.Error()})
		return
	}
	actor := executionapp.Actor{}
	if user := auth.GetUserFromContext(c); user != nil {
		actor = executionapp.Actor{UserID: uint64(user.ID), IsAdmin: user.IsAdmin}
	}
	data, err := h.service.GetJobDashboardForEnvironment(c.Request.Context(), actor, clusterID, c.Query("range"), window, weeks, envFilter)
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, ErrInvalidJobDashboardQuery) {
			status = http.StatusBadRequest
		}
		c.JSON(status, DashboardDataResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, DashboardDataResponse{Data: data})
}
