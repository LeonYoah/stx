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
package sync

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/LeonYoah/stx/internal/apps/audit"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/pkg/promquery"
	"github.com/LeonYoah/stx/internal/pkg/syncalert"
)

const (
	homeSummaryRunningJobLimit = 2000
	homeSummaryFailedLimit     = 5
	homeBackpressureThreshold  = 0.7
	homeTrendStepSeconds       = 60
)

type HomeAttentionItem struct {
	Kind      string    `json:"kind"`
	Severity  string    `json:"severity"`
	Title     string    `json:"title"`
	Detail    string    `json:"detail,omitempty"`
	Value     *float64  `json:"value,omitempty"`
	JobID     uint      `json:"job_id,omitempty"`
	TaskID    uint      `json:"task_id,omitempty"`
	ClusterID string    `json:"cluster_id,omitempty"`
	AlertID   string    `json:"alert_id,omitempty"`
	At        time.Time `json:"at"`
	Viewable  bool      `json:"viewable"`
}

type HomeJobSummary struct {
	Running          int64 `json:"running"`
	RunningStreaming int64 `json:"running_streaming"`
	RunningBatch     int64 `json:"running_batch"`
	Failed24h        int64 `json:"failed_24h"`
	FailedPrev24h    int64 `json:"failed_prev_24h"`

	WriteQPS float64 `json:"write_qps"`
	ReadQPS  float64 `json:"read_qps"`

	MaxCDCDelaySeconds *float64 `json:"max_cdc_delay_seconds,omitempty"`
	MaxCDCJobID        uint     `json:"max_cdc_job_id,omitempty"`
	MaxCDCTaskID       uint     `json:"max_cdc_task_id,omitempty"`
	MaxCDCJobName      string   `json:"max_cdc_job_name,omitempty"`
	CDCThresholdSecond int      `json:"cdc_threshold_seconds"`

	TrendSource string              `json:"trend_source"`
	TrendReason string              `json:"trend_reason,omitempty"`
	WriteTrend  [][2]float64        `json:"write_trend"`
	CDCTrend    [][2]float64        `json:"cdc_trend"`
	Attention   []HomeAttentionItem `json:"attention"`
}

func (s *Service) GetHomeJobSummary(ctx context.Context, actor executionapp.Actor, clusterID uint, now time.Time) (*HomeJobSummary, error) {
	out := &HomeJobSummary{
		CDCThresholdSecond: syncalert.DefaultCDCDelayThresholdSeconds,
		WriteTrend:         [][2]float64{},
		CDCTrend:           [][2]float64{},
		Attention:          []HomeAttentionItem{},
	}
	base := JobFilter{IncludeAll: true, ClusterID: clusterID, ExcludeRunTypes: []RunType{RunTypePreview}}

	runningStatuses, _ := ResolveJobStatusGroups(JobStatusGroupRunning)
	running := base
	running.Statuses, running.Size, running.Sort = runningStatuses, homeSummaryRunningJobLimit, jobListSortStartedAt
	runningJobs, total, err := s.ListJobs(ctx, &running)
	if err != nil {
		return nil, err
	}
	out.Running = total
	var cdcJob *JobInstance
	for _, job := range runningJobs {
		switch effectiveJobMode(job) {
		case string(TaskModeBatch):
			out.RunningBatch++
		case string(TaskModeStreaming):
			out.RunningStreaming++
		}
		metrics := jobMetrics(job)
		if v := resolveSinkRate(metrics); v != nil {
			out.WriteQPS += *v
		}
		if v := resolveSourceRate(metrics); v != nil {
			out.ReadQPS += *v
		}
		if job.CDCDelay != nil && job.CDCDelay.Fresh && (cdcJob == nil || job.CDCDelay.LatestMs > cdcJob.CDCDelay.LatestMs) {
			cdcJob = job
		}
	}

	failedStatuses, _ := ResolveJobStatusGroups(JobStatusGroupFailed)
	countFailed := func(from, to time.Time) (int64, error) {
		f := base
		f.Statuses, f.FinishedAfter, f.FinishedBefore = failedStatuses, &from, &to
		return s.repo.CountJobInstances(ctx, &f)
	}
	if out.Failed24h, err = countFailed(now.Add(-24*time.Hour), now.Add(time.Minute)); err != nil {
		return nil, err
	}
	if out.FailedPrev24h, err = countFailed(now.Add(-48*time.Hour), now.Add(-24*time.Hour)); err != nil {
		return nil, err
	}
	recentFailed := base
	from := now.Add(-24 * time.Hour)
	recentFailed.Statuses, recentFailed.FinishedAfter = failedStatuses, &from
	recentFailed.Size, recentFailed.Sort = homeSummaryFailedLimit, jobListSortStartedAt
	failedJobs, _, err := s.ListJobs(ctx, &recentFailed)
	if err != nil {
		return nil, err
	}

	scope := &JobFilter{}
	if err := s.scopeJobFilterForActor(ctx, actor, scope); err != nil {
		return nil, err
	}
	viewable := jobViewableFunc(actor, scope)

	nameJobs := append([]*JobInstance{}, failedJobs...)
	if cdcJob != nil {
		nameJobs = append(nameJobs, cdcJob)
	}
	if err := s.decorateJobsForList(ctx, nameJobs); err != nil {
		return nil, err
	}
	for _, job := range failedJobs {
		at := job.UpdatedAt
		if job.FinishedAt != nil {
			at = *job.FinishedAt
		}
		canView := viewable(job)
		title := restrictedJobName(ctx)
		detail := ""
		if canView {
			title = jobDisplayName(job)
			detail = firstLine(job.ErrorMessage)
		}
		out.Attention = append(out.Attention, HomeAttentionItem{
			Kind: "job_failed", Severity: "critical", Title: title, Detail: detail,
			JobID: job.ID, TaskID: job.TaskID, At: at, Viewable: canView,
		})
	}
	if cdcJob != nil {
		seconds := float64(cdcJob.CDCDelay.LatestMs) / 1000
		out.MaxCDCDelaySeconds = &seconds
		canView := viewable(cdcJob)
		title := restrictedJobName(ctx)
		if canView {
			title = jobDisplayName(cdcJob)
			out.MaxCDCJobID, out.MaxCDCTaskID = cdcJob.ID, cdcJob.TaskID
		}
		out.MaxCDCJobName = title
		if seconds >= float64(out.CDCThresholdSecond) {
			value := seconds
			out.Attention = append(out.Attention, HomeAttentionItem{
				Kind: "cdc_delay", Severity: "warning", Title: title, Value: &value,
				JobID: cdcJob.ID, TaskID: cdcJob.TaskID, At: cdcJob.CDCDelay.At, Viewable: canView,
			})
		}
	}

	s.fillHomeTrends(ctx, out, clusterID, now, runningJobs, viewable)
	sort.SliceStable(out.Attention, func(i, j int) bool {
		if out.Attention[i].Severity != out.Attention[j].Severity {
			return out.Attention[i].Severity == "critical"
		}
		return out.Attention[i].At.After(out.Attention[j].At)
	})
	return out, nil
}

func (s *Service) fillHomeTrends(ctx context.Context, out *HomeJobSummary, clusterID uint, now time.Time, running []*JobInstance, viewable func(*JobInstance) bool) {
	if reason := promquery.UnavailableReason(); reason != "" {
		out.TrendSource, out.TrendReason = promquery.SourceNone, reason
		return
	}
	out.TrendSource = promquery.SourcePrometheus
	selector := ""
	if clusterID > 0 {
		selector = fmt.Sprintf(`cluster_id=%s`, strconv.Quote(strconv.FormatUint(uint64(clusterID), 10)))
	}
	start := now.Add(-time.Hour)
	if series, err := promquery.Range(ctx, fmt.Sprintf(`sum(rate(stx_job_sink_write_rows_total{%s}[1m]))`, selector), start, now, homeTrendStepSeconds); err == nil && len(series) > 0 {
		out.WriteTrend = series[0].Points
	} else if err != nil {
		out.TrendReason = "prometheus_error"
	}
	if series, err := promquery.Range(ctx, fmt.Sprintf(`max(stx_job_cdc_delay_seconds{%s})`, selector), start, now, homeTrendStepSeconds); err == nil && len(series) > 0 {
		out.CDCTrend = series[0].Points
	}
	samples, err := promquery.Instant(ctx, fmt.Sprintf(`topk(3, max by (job_id, edge) (stx_job_edge_backpressure_ratio{%s}) > %g)`, selector, homeBackpressureThreshold), now)
	if err != nil || len(samples) == 0 {
		return
	}
	byID := map[string]*JobInstance{}
	for _, job := range running {
		byID[strconv.FormatUint(uint64(job.ID), 10)] = job
	}
	_ = s.decorateJobsForList(ctx, running)
	for _, sample := range samples {
		job := byID[sample.Metric["job_id"]]
		if job == nil {
			continue
		}
		value := sample.Value
		canView := viewable(job)
		title := restrictedJobName(ctx)
		detail := ""
		if canView {
			title = jobDisplayName(job)
			detail = sample.Metric["edge"]
		}
		out.Attention = append(out.Attention, HomeAttentionItem{
			Kind: "backpressure", Severity: "warning", Title: title, Detail: detail, Value: &value,
			JobID: job.ID, TaskID: job.TaskID, At: time.UnixMilli(sample.TsMs).UTC(), Viewable: canView,
		})
	}
}

func jobViewableFunc(actor executionapp.Actor, scope *JobFilter) func(*JobInstance) bool {
	if actor.IsAdmin {
		return func(*JobInstance) bool { return true }
	}
	tasks := make(map[uint]struct{}, len(scope.VisibleTaskIDs))
	for _, id := range scope.VisibleTaskIDs {
		tasks[id] = struct{}{}
	}
	return func(job *JobInstance) bool {
		if job == nil {
			return false
		}
		if job.Source == JobSourceExternal || (job.CreatedBy != 0 && job.CreatedBy == uint(actor.UserID)) {
			return true
		}
		if job.TaskDeletedAt != nil {
			return false
		}
		_, ok := tasks[job.TaskID]
		return ok
	}
}

func jobDisplayName(job *JobInstance) string {
	if name := strings.TrimSpace(stringValue(job.SubmitSpec, "job_name")); name != "" {
		return name
	}
	if job.TaskName != "" {
		return job.TaskName
	}
	return "#" + strconv.FormatUint(uint64(job.ID), 10)
}

func firstLine(text string) string {
	text = strings.TrimSpace(text)
	if i := strings.IndexByte(text, '\n'); i >= 0 {
		text = text[:i]
	}
	if runes := []rune(text); len(runes) > 200 {
		text = string(runes[:200])
	}
	return audit.RedactText(text)
}

func (s *Service) RunningJobCountsByCluster(ctx context.Context) (map[uint]int64, error) {
	return s.repo.CountRunningJobsByCluster(ctx)
}
