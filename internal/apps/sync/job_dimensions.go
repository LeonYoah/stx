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
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/timex"
	"gorm.io/gorm"
)

const (
	jobDimensionBackfillBatch = 500
	jobNameColumnMaxRunes     = 255
)

type JobListColumns struct {
	JobName       string
	LongJobName   *string
	SortStartedAt time.Time
	ReadTotal     *float64
	WriteTotal    *float64
	ReadRate      *float64
	WriteRate     *float64
}

func normalizeJobMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case string(TaskModeBatch):
		return string(TaskModeBatch)
	case string(TaskModeStreaming):
		return string(TaskModeStreaming)
	default:
		return ""
	}
}

func resolveJobSortStartedAt(job *JobInstance) time.Time {
	if job != nil {
		if job.StartedAt != nil && !job.StartedAt.IsZero() {
			return job.StartedAt.UTC()
		}
		if !job.CreatedAt.IsZero() {
			return job.CreatedAt.UTC()
		}
		if !job.UpdatedAt.IsZero() {
			return job.UpdatedAt.UTC()
		}
	}
	return timex.Now()
}

func jobDisplayName(job *JobInstance) string {
	if job == nil {
		return ""
	}
	for _, value := range []string{
		stringValue(job.SubmitSpec, "job_name"),
		stringValue(job.ResultPreview, "job_name"),
		job.TaskName,
		job.EngineJobID,
	} {
		if name := strings.TrimSpace(value); name != "" {
			return name
		}
	}
	if job.ID > 0 {
		return "#" + strconv.FormatUint(uint64(job.ID), 10)
	}
	return ""
}

func ComputeJobListColumns(job *JobInstance, metrics map[string]interface{}, submitJobName, previewJobName string) JobListColumns {
	name := strings.TrimSpace(submitJobName)
	if name == "" {
		name = strings.TrimSpace(previewJobName)
	}
	if name == "" && job != nil {
		name = jobDisplayName(job)
	}
	cols := JobListColumns{SortStartedAt: resolveJobSortStartedAt(job)}
	if utf8.RuneCountInString(name) > jobNameColumnMaxRunes {
		cols.LongJobName = &name
	} else {
		cols.JobName = name
	}
	if job == nil {
		return cols
	}
	cols.ReadTotal = jobSortValue(job, metrics, jobListSortReadTotal)
	cols.WriteTotal = jobSortValue(job, metrics, jobListSortWriteTotal)
	cols.ReadRate = jobSortValue(job, metrics, jobListSortReadRate)
	cols.WriteRate = jobSortValue(job, metrics, jobListSortWriteRate)
	return cols
}

func fillJobListColumns(job *JobInstance) {
	if job == nil {
		return
	}
	cols := ComputeJobListColumns(
		job,
		jobMetrics(job),
		stringValue(job.SubmitSpec, "job_name"),
		stringValue(job.ResultPreview, "job_name"),
	)
	sortStartedAt := cols.SortStartedAt
	job.JobName = cols.JobName
	job.LongJobName = cols.LongJobName
	job.SortStartedAt = &sortStartedAt
	job.ReadTotal = cols.ReadTotal
	job.WriteTotal = cols.WriteTotal
	job.ReadRate = cols.ReadRate
	job.WriteRate = cols.WriteRate
}

func nullableFloatArg(value *float64) any {
	if value == nil {
		return nil
	}
	return *value
}

func coerceJobUpdateJSONMap(raw any) JSONMap {
	switch typed := raw.(type) {
	case nil:
		return nil
	case JSONMap:
		return typed
	case map[string]interface{}:
		return JSONMap(typed)
	default:
		return nil
	}
}

func coerceJobUpdateTimePtr(raw any) *time.Time {
	switch typed := raw.(type) {
	case nil:
		return nil
	case *time.Time:
		if typed == nil {
			return nil
		}
		u := typed.UTC()
		return &u
	case time.Time:
		if typed.IsZero() {
			return nil
		}
		u := typed.UTC()
		return &u
	default:
		return nil
	}
}

func applyJobDerivedUpdates(base *JobInstance, updates map[string]any) map[string]any {
	if base == nil || updates == nil {
		return updates
	}
	projected := *base
	if raw, ok := updates["status"]; ok {
		switch typed := raw.(type) {
		case JobStatus:
			projected.Status = typed
		case string:
			projected.Status = JobStatus(typed)
		}
	}
	if ts := coerceJobUpdateTimePtr(updates["created_at"]); ts != nil {
		projected.CreatedAt = *ts
	}
	if raw, ok := updates["started_at"]; ok {
		projected.StartedAt = coerceJobUpdateTimePtr(raw)
	}
	if raw, ok := updates["finished_at"]; ok {
		projected.FinishedAt = coerceJobUpdateTimePtr(raw)
	}
	if raw, ok := updates["result_preview"]; ok {
		projected.ResultPreview = coerceJobUpdateJSONMap(raw)
	}
	if raw, ok := updates["submit_spec"]; ok {
		projected.SubmitSpec = coerceJobUpdateJSONMap(raw)
	}
	if raw, ok := updates["updated_at"]; ok {
		if ts := coerceJobUpdateTimePtr(raw); ts != nil {
			projected.UpdatedAt = *ts
		}
	} else {
		projected.UpdatedAt = timex.Now()
	}

	cols := ComputeJobListColumns(
		&projected,
		jobMetrics(&projected),
		stringValue(projected.SubmitSpec, "job_name"),
		stringValue(projected.ResultPreview, "job_name"),
	)
	sortStartedAt := cols.SortStartedAt
	_, specChanged := updates["submit_spec"]
	_, previewChanged := updates["result_preview"]
	if specChanged || previewChanged {
		updates["job_name"] = cols.JobName
		updates["long_job_name"] = cols.LongJobName
	}
	updates["sort_started_at"] = &sortStartedAt
	updates["read_total"] = nullableFloatArg(cols.ReadTotal)
	updates["write_total"] = nullableFloatArg(cols.WriteTotal)
	updates["read_rate"] = nullableFloatArg(cols.ReadRate)
	updates["write_rate"] = nullableFloatArg(cols.WriteRate)
	return updates
}

func fillJobDimensions(job *JobInstance) {
	if job == nil {
		return
	}
	if job.Source == "" {
		job.Source = JobSourceSTX
	}
	if job.ClusterID == 0 {
		job.ClusterID = uintValue(job.SubmitSpec, "cluster_id")
	}
	if job.JobMode == "" {
		job.JobMode = normalizeJobMode(jobRunMode(job))
	}
}

func (j *JobInstance) BeforeCreate(tx *gorm.DB) error {
	now := timex.Now()
	if tx != nil && tx.Config != nil && tx.Config.NowFunc != nil {
		now = tx.Config.NowFunc().UTC()
	}
	if j.CreatedAt.IsZero() {
		j.CreatedAt = now
	} else {
		j.CreatedAt = j.CreatedAt.UTC()
	}
	if j.UpdatedAt.IsZero() {
		j.UpdatedAt = j.CreatedAt
	} else {
		j.UpdatedAt = j.UpdatedAt.UTC()
	}
	fillJobDimensions(j)
	fillJobListColumns(j)
	return nil
}

func (j *JobInstance) AfterCreate(tx *gorm.DB) error {
	if j == nil || j.ID == 0 || len(j.ResultPreview) == 0 {
		return nil
	}
	extracted := ExtractJobTables(j)
	if len(extracted) == 0 {
		return nil
	}
	return SyncJobTablesWithDB(tx, j.ID, extracted)
}

func effectiveJobMode(job *JobInstance) string {
	if job == nil {
		return ""
	}
	if job.JobMode != "" {
		return job.JobMode
	}
	return normalizeJobMode(jobRunMode(job))
}

func (s *Service) BackfillJobDimensions(ctx context.Context) {
	if s == nil || s.repo == nil {
		return
	}
	updated, err := s.repo.BackfillJobDimensions(ctx, jobDimensionBackfillBatch)
	if err != nil {
		logger.WarnF(ctx, "[Sync] job dimension backfill failed: updated=%d err=%v", updated, err)
		return
	}
	if updated > 0 {
		logger.InfoF(ctx, "[Sync] job dimension backfill done: updated=%d", updated)
	}
}
