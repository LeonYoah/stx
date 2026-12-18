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
	"math"
	"regexp"
	"sort"
	"strings"

	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
)

const (
	jobListSortAttention  = "attention"
	jobListSortStartedAt  = "started_at"
	jobListSortCreatedAt  = "created_at"
	jobListSortFinishedAt = "finished_at"
	jobListSortDuration   = "duration"
	jobListSortRate       = "rate"
	jobListSortReadRate   = "read_rate"
	jobListSortWriteRate  = "write_rate"
	jobListSortReadTotal  = "read_total"
	jobListSortWriteTotal = "write_total"
	jobListSortCDCDelay   = "cdc_delay"
)

const jobListInMemorySortLimit = 2000

const (
	JobStatusGroupRunning  = "running"
	JobStatusGroupFailed   = "failed"
	JobStatusGroupPending  = "pending"
	JobStatusGroupStopping = "stopping"
	JobStatusGroupFinished = "finished"
	JobStatusGroupCanceled = "canceled"
)

var jobStatusGroups = []struct {
	Name     string
	Statuses []JobStatus
}{
	{JobStatusGroupFailed, []JobStatus{JobStatusFailed, JobStatusFailing}},
	{JobStatusGroupRunning, []JobStatus{JobStatusRunning, JobStatusDoingSavepoint}},
	{JobStatusGroupPending, []JobStatus{JobStatusPending}},
	{JobStatusGroupStopping, []JobStatus{JobStatusCancelRequested, JobStatusCancelling}},
	{JobStatusGroupCanceled, []JobStatus{JobStatusCanceled}},
	{JobStatusGroupFinished, []JobStatus{JobStatusSuccess, JobStatusSavepointDone}},
}

type JobLiveMetrics struct {
	ReadQPS         *float64 `json:"read_qps,omitempty"`
	WriteQPS        *float64 `json:"write_qps,omitempty"`
	ReadTotal       *float64 `json:"read_total,omitempty"`
	WriteTotal      *float64 `json:"write_total,omitempty"`
	CDCDelaySeconds *float64 `json:"cdc_delay_seconds,omitempty"`

	TableCount *int `json:"table_count,omitempty"`
}

type JobListOptions struct {
	WithCounts bool
	WithLive   bool
}

func ResolveJobStatusGroups(csv string) ([]JobStatus, error) {
	var out []JobStatus
	for _, raw := range strings.Split(csv, ",") {
		name := strings.ToLower(strings.TrimSpace(raw))
		if name == "" {
			continue
		}
		found := false
		for _, group := range jobStatusGroups {
			if group.Name == name {
				out = append(out, group.Statuses...)
				found = true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("%w: unknown status_group %q", ErrInvalidJobListQuery, name)
		}
	}
	return out, nil
}

func jobStatusGroupOf(status JobStatus) string {
	for _, group := range jobStatusGroups {
		for _, item := range group.Statuses {
			if item == status {
				return group.Name
			}
		}
	}
	return string(status)
}

func jobAttentionOrderExpr() string {
	var b strings.Builder
	b.WriteString("CASE status")
	for rank, group := range jobStatusGroups {
		for _, status := range group.Statuses {
			fmt.Fprintf(&b, " WHEN '%s' THEN %d", status, rank)
		}
	}
	fmt.Fprintf(&b, " ELSE %d END", len(jobStatusGroups))
	return b.String()
}

func normalizeJobListFilter(filter *JobFilter) error {
	filter.Sort = strings.ToLower(strings.TrimSpace(filter.Sort))
	filter.Order = strings.ToLower(strings.TrimSpace(filter.Order))
	if filter.Order != "" && filter.Order != "asc" && filter.Order != "desc" {
		return fmt.Errorf("%w: order must be asc or desc", ErrInvalidJobListQuery)
	}
	if filter.Mode != "" {
		mode := normalizeJobMode(filter.Mode)
		if mode == "" {
			return fmt.Errorf("%w: mode must be streaming or batch", ErrInvalidJobListQuery)
		}
		filter.Mode = mode
	}
	switch source := JobSource(strings.ToLower(strings.TrimSpace(string(filter.Source)))); source {
	case "", JobSourceSTX, JobSourceExternal:
		filter.Source = source
	default:
		return fmt.Errorf("%w: source must be stx or external", ErrInvalidJobListQuery)
	}
	if filter.Sort == jobListSortRate {
		filter.Sort = jobListSortWriteRate
	}
	switch filter.Sort {
	case "", jobListSortAttention, jobListSortStartedAt, jobListSortCreatedAt, jobListSortFinishedAt, jobListSortDuration, jobListSortReadTotal, jobListSortWriteTotal, jobListSortReadRate, jobListSortWriteRate:
		return nil
	case jobListSortCDCDelay:
		if !onlyRunningStatuses(filter.Statuses) {
			return fmt.Errorf("%w: sort %s requires status_group=running", ErrInvalidJobListQuery, filter.Sort)
		}
		return nil
	default:
		return fmt.Errorf("%w: unsupported sort %q", ErrInvalidJobListQuery, filter.Sort)
	}
}

func onlyRunningStatuses(statuses []JobStatus) bool {
	if len(statuses) == 0 {
		return false
	}
	for _, status := range statuses {
		if jobStatusGroupOf(status) != JobStatusGroupRunning {
			return false
		}
	}
	return true
}

func (s *Service) ListJobsWithOptions(ctx context.Context, actor executionapp.Actor, filter *JobFilter, opts JobListOptions) (*JobListData, error) {
	if filter == nil {
		filter = &JobFilter{}
	} else {
		clone := *filter
		filter = &clone
	}
	if err := normalizeJobListFilter(filter); err != nil {
		return nil, err
	}
	if err := s.scopeJobFilterForActor(ctx, actor, filter); err != nil {
		return nil, err
	}

	var (
		jobs  []*JobInstance
		total int64
		err   error
	)
	if filter.Sort == jobListSortCDCDelay {
		jobs, total, err = s.listJobsByCDCDelay(ctx, filter)
	} else {
		jobs, total, err = s.ListJobs(ctx, filter)
	}
	if err != nil {
		return nil, err
	}

	out := &JobListData{Total: total, Items: jobs}
	if opts.WithCounts {
		counts, err := s.repo.CountJobInstancesByStatus(ctx, filter)
		if err != nil {
			return nil, err
		}
		out.StatusCounts = map[string]int64{}
		for _, group := range jobStatusGroups {
			out.StatusCounts[group.Name] = 0
		}
		for status, count := range counts {
			out.StatusCounts[jobStatusGroupOf(status)] += count
		}
	}
	if opts.WithLive {
		if err := s.decorateJobsForList(ctx, jobs); err != nil {
			return nil, err
		}
	}

	for _, job := range jobs {
		slimJobListRow(job)
	}
	s.decorateJobPermissions(ctx, actor, jobs)
	return out, nil
}

func (s *Service) scopeJobFilterForActor(ctx context.Context, actor executionapp.Actor, filter *JobFilter) error {
	filter.OwnerUserID = uint(actor.UserID)
	filter.IncludeAll = actor.IsAdmin
	if actor.IsAdmin {
		return nil
	}
	if filter.TaskID > 0 {
		task, err := s.repo.GetTaskByID(ctx, filter.TaskID)
		if err == nil && task.CanUserView(uint(actor.UserID), false) {
			filter.IncludeAll = true
		}
		return nil
	}
	tasks, err := s.repo.ListAllTaskMetadata(ctx)
	if err != nil {
		return err
	}
	for _, task := range tasks {
		if task.NodeType == TaskNodeTypeFile && task.CanUserView(uint(actor.UserID), false) {
			filter.VisibleTaskIDs = append(filter.VisibleTaskIDs, task.ID)
		}
	}
	return nil
}

func (s *Service) listJobsByCDCDelay(ctx context.Context, filter *JobFilter) ([]*JobInstance, int64, error) {
	all := *filter
	all.Page, all.Size, all.Sort = 1, jobListInMemorySortLimit, jobListSortAttention
	jobs, total, err := s.ListJobs(ctx, &all)
	if err != nil {
		return nil, 0, err
	}
	asc := filter.Order == "asc"
	value := func(job *JobInstance) float64 {
		if job.CDCDelay != nil && job.CDCDelay.Fresh {
			return float64(job.CDCDelay.LatestMs)
		}
		return -1
	}
	sort.SliceStable(jobs, func(i, j int) bool {
		if asc {
			return value(jobs[i]) < value(jobs[j])
		}
		return value(jobs[i]) > value(jobs[j])
	})
	size := filter.Size
	if size <= 0 {
		return jobs, total, nil
	}
	start := 0
	if filter.Page > 1 {
		start = (filter.Page - 1) * size
	}
	if start >= len(jobs) {
		return []*JobInstance{}, total, nil
	}
	end := start + size
	if end > len(jobs) {
		end = len(jobs)
	}
	return jobs[start:end], total, nil
}

func (s *Service) decorateJobsForList(ctx context.Context, jobs []*JobInstance) error {
	ids := make([]uint, 0, len(jobs))
	seen := map[uint]struct{}{}
	for _, job := range jobs {
		if _, ok := seen[job.TaskID]; ok || job.TaskID == 0 {
			continue
		}
		seen[job.TaskID] = struct{}{}
		ids = append(ids, job.TaskID)
	}
	names, err := s.repo.GetTaskNamesByIDs(ctx, ids)
	if err != nil {
		return err
	}
	for _, job := range jobs {
		job.TaskName = names[job.TaskID]
		job.Live = buildJobLiveMetrics(job)
	}
	return nil
}

func slimJobListRow(job *JobInstance) {
	if job == nil {
		return
	}
	if job.ResultPreview != nil {
		job.ResultPreview = pruneResultPreviewForList(job.ResultPreview)
	}
	if job.SubmitSpec != nil {
		delete(job.SubmitSpec, "submitted_content")
	}
}

var jobListPreviewKeepKeys = []string{"job_name", "job_status", "cancel_outcome", "cancel_timeout_seconds"}

func pruneResultPreviewForList(preview JSONMap) JSONMap {
	keep := JSONMap{}
	for _, key := range jobListPreviewKeepKeys {
		if v, ok := preview[key]; ok {
			keep[key] = v
		}
	}
	return keep
}

func jobMetrics(job *JobInstance) map[string]interface{} {
	if job == nil || job.ResultPreview == nil {
		return nil
	}
	switch metrics := job.ResultPreview["metrics"].(type) {
	case map[string]interface{}:
		return metrics
	case JSONMap:
		return map[string]interface{}(metrics)
	default:
		return nil
	}
}

func jobListMetric(metrics map[string]interface{}, key string) *float64 {
	switch key {
	case jobListSortReadTotal:
		return resolveSourceTotal(metrics)
	case jobListSortWriteTotal:
		return resolveSinkTotal(metrics)
	case jobListSortReadRate:
		return resolveSourceRate(metrics)
	case jobListSortWriteRate:
		return resolveSinkRate(metrics)
	}
	return nil
}

func resolveSourceTotal(metrics map[string]interface{}) *float64 {
	if v := finiteFloatPtr(metricNumber(metrics, "SourceReceivedCount")); v != nil {
		return v
	}
	return tableMetricSum(metrics, "TableSourceReceivedCount", "TableSourceCommittedCount")
}

func resolveSinkTotal(metrics map[string]interface{}) *float64 {
	if v := firstMetricNumber(metrics, "SinkWriteCount", "SinkCommittedCount"); v != nil {
		return v
	}
	return tableMetricSum(metrics, "TableSinkWriteCount", "TableSinkCommittedCount")
}

func resolveSourceRate(metrics map[string]interface{}) *float64 {
	if v := finiteFloatPtr(metricNumber(metrics, "SourceReceivedQPS")); v != nil {
		return v
	}
	return tableMetricSum(metrics, "TableSourceReceivedQPS")
}

func resolveSinkRate(metrics map[string]interface{}) *float64 {
	if v := firstMetricNumber(metrics, "SinkWriteQPS", "SinkCommittedQPS"); v != nil {
		return v
	}
	return tableMetricSum(metrics, "TableSinkWriteQPS")
}

func finiteFloatPtr(v *float64) *float64 {
	if v == nil || math.IsNaN(*v) || math.IsInf(*v, 0) {
		return nil
	}
	val := *v
	if val == 0 {
		val = 0
	}
	return &val
}

func jobSortValue(job *JobInstance, metrics map[string]interface{}, key string) *float64 {
	if (key != jobListSortReadRate && key != jobListSortWriteRate) || jobStatusGroupOf(job.Status) == JobStatusGroupRunning {
		return finiteFloatPtr(jobListMetric(metrics, key))
	}
	if job.FinishedAt == nil {
		return nil
	}
	start := job.CreatedAt
	if job.StartedAt != nil && !job.StartedAt.IsZero() {
		start = *job.StartedAt
	}
	end := *job.FinishedAt
	if end.UnixMilli() < start.UnixMilli() {
		end = job.UpdatedAt
	}
	duration := end.UnixMilli() - start.UnixMilli()
	if duration <= 0 {
		return nil
	}
	totalKey := jobListSortReadTotal
	if key == jobListSortWriteRate {
		totalKey = jobListSortWriteTotal
	}
	total := finiteFloatPtr(jobListMetric(metrics, totalKey))
	if total == nil {
		return nil
	}
	rate := *total / (float64(duration) / 1000)
	return finiteFloatPtr(&rate)
}

func buildJobLiveMetrics(job *JobInstance) *JobLiveMetrics {
	metrics := jobMetrics(job)
	live := &JobLiveMetrics{
		ReadTotal:  jobSortValue(job, metrics, jobListSortReadTotal),
		WriteTotal: jobSortValue(job, metrics, jobListSortWriteTotal),
	}
	alignment := singleLinkMetricTablesForJob(job, metrics)
	if alignment.sourceTable != "" && alignment.sinkTable != "" {
		if len(collectTableMetricKeys(metrics)) > 0 {
			n := 1
			live.TableCount = &n
		}
	} else if n := logicalTableCount(metrics); n > 0 {
		live.TableCount = &n
	}
	if jobStatusGroupOf(job.Status) == JobStatusGroupRunning {
		live.ReadQPS = jobSortValue(job, metrics, jobListSortReadRate)
		live.WriteQPS = jobSortValue(job, metrics, jobListSortWriteRate)
		if job.CDCDelay != nil && job.CDCDelay.Fresh {
			seconds := float64(job.CDCDelay.LatestMs) / 1000
			live.CDCDelaySeconds = &seconds
		}
	}
	if live.ReadTotal == nil && live.WriteTotal == nil && live.ReadQPS == nil && live.WriteQPS == nil && live.CDCDelaySeconds == nil {
		return nil
	}
	return live
}

func firstMetricNumber(metrics map[string]interface{}, keys ...string) *float64 {
	for _, key := range keys {
		if v := finiteFloatPtr(metricNumber(metrics, key)); v != nil {
			return v
		}
	}
	return nil
}

func tableMetricSum(metrics map[string]interface{}, mapKeys ...string) *float64 {
	if metrics == nil {
		return nil
	}
	for _, mapKey := range mapKeys {
		raw, ok := metrics[mapKey]
		if !ok || raw == nil {
			continue
		}
		values := map[string]float64{}
		visit := func(tableKey string, rawValue interface{}) {
			logicalKey := normalizeLogicalTableKey(tableKey)
			if logicalKey == "" {
				logicalKey = strings.ToLower(strings.TrimSpace(tableKey))
			}
			if logicalKey == "" {
				return
			}
			n := finiteFloatPtr(coerceMetricNumber(rawValue))
			if n == nil {
				return
			}
			if previous, exists := values[logicalKey]; !exists || *n > previous {
				values[logicalKey] = *n
			}
		}
		switch typed := raw.(type) {
		case map[string]interface{}:
			for key, value := range typed {
				visit(key, value)
			}
		case JSONMap:
			for key, value := range typed {
				visit(key, value)
			}
		case map[string]float64:
			for key, value := range typed {
				visit(key, value)
			}
		}
		if len(values) > 0 {
			var sum float64
			for _, value := range values {
				sum += value
			}
			if total := finiteFloatPtr(&sum); total != nil {
				return total
			}
		}
	}
	return nil
}

func logicalTableCount(metrics map[string]interface{}) int {
	if metrics == nil {
		return 0
	}
	keys := map[string]struct{}{}
	for _, raw := range collectTableMetricKeys(metrics) {
		if logical := normalizeLogicalTableKey(raw); logical != "" {
			keys[logical] = struct{}{}
		}
	}
	return len(keys)
}

var metricTablePathRe = regexp.MustCompile(`(?i)^(Source|Sink)\[\d+\]\.`)

func normalizeLogicalTableKey(metricKey string) string {
	path := metricTablePathRe.ReplaceAllString(strings.TrimSpace(metricKey), "")
	leaf := path
	if idx := strings.LastIndex(path, "."); idx >= 0 {
		leaf = path[idx+1:]
	}
	leaf = strings.ToLower(strings.TrimSpace(leaf))
	return strings.TrimPrefix(leaf, "archive_")
}

func queryFlag(c interface{ Query(string) string }, name string) bool {
	switch strings.ToLower(strings.TrimSpace(c.Query(name))) {
	case "1", "true", "yes":
		return true
	default:
		return false
	}
}

func firstQuery(c interface{ Query(string) string }, names ...string) string {
	for _, name := range names {
		if value := strings.TrimSpace(c.Query(name)); value != "" {
			return value
		}
	}
	return ""
}
