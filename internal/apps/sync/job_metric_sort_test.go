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
	"math"
	"strings"
	"testing"
	"time"

	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestJobListMetricSort(t *testing.T) {
	s := newTestSyncService(t)
	ctx := context.Background()
	actor := executionapp.Actor{UserID: 1, IsAdmin: true}
	add := func(status JobStatus, metrics JSONMap) uint {
		t.Helper()
		job := &JobInstance{TaskID: 1, CreatedBy: 1, RunType: RunTypeRun, Status: status, ResultPreview: JSONMap{"metrics": metrics}}
		if err := s.repo.db.Create(job).Error; err != nil {
			t.Fatal(err)
		}
		return job.ID
	}
	a := add(JobStatusRunning, JSONMap{"SourceReceivedCount": "100", "SinkWriteCount": 0, "SinkCommittedCount": 300, "SourceReceivedQPS": "90", "SinkWriteQPS": 1})
	b := add(JobStatusRunning, JSONMap{"TableSourceReceivedCount": JSONMap{"x": 5, "y": 8}, "TableSinkCommittedCount": JSONMap{"x": 10, "y": 7}, "TableSourceReceivedQPS": JSONMap{"x": 4}, "SinkCommittedQPS": 80})
	c := add(JobStatusSuccess, JSONMap{"SourceReceivedCount": 40, "SinkCommittedCount": 17})
	d := add(JobStatusRunning, nil)
	running, _ := ResolveJobStatusGroups(JobStatusGroupRunning)
	for _, tc := range []struct {
		key, order string
		statuses   []JobStatus
		want       []uint
	}{
		{"read_total", "desc", nil, []uint{a, c, b, d}},
		{"write_total", "asc", nil, []uint{a, c, b, d}},
		{"write_total", "desc", nil, []uint{c, b, a, d}},
		{"read_total", "asc", running, []uint{b, a, d}},
		{"read_rate", "desc", running, []uint{a, b, d}},
		{"write_rate", "desc", running, []uint{b, a, d}},
		{"rate", "asc", running, []uint{a, b, d}},
	} {
		for i, want := range tc.want {
			data, err := s.ListJobsWithOptions(ctx, actor, &JobFilter{Statuses: tc.statuses, Sort: tc.key, Order: tc.order, Page: i + 1, Size: 1}, JobListOptions{WithLive: true})
			if err != nil || data.Total != int64(len(tc.want)) || len(data.Items) != 1 || data.Items[0].ID != want {
				t.Fatalf("%s %s page %d: want id %d, got %+v, err %v", tc.key, tc.order, i+1, want, data, err)
			}
		}
	}
}

func TestJobNameSearchAndAverageRateSort(t *testing.T) {
	s := newTestSyncService(t)
	ctx := context.Background()
	actor := executionapp.Actor{UserID: 1, IsAdmin: true}
	start := time.Date(2026, 11, 14, 8, 0, 0, 0, time.UTC)
	end := start.Add(10 * time.Second)
	jobs := []*JobInstance{
		{TaskID: 1, CreatedBy: 1, RunType: RunTypeRun, Status: JobStatusSuccess, StartedAt: &start, FinishedAt: &end, SubmitSpec: JSONMap{"job_name": "Bank_7022"}, ResultPreview: JSONMap{"metrics": JSONMap{"SourceReceivedCount": 100, "SinkWriteCount": 15, "SinkWriteQPS": 999}}},
		{TaskID: 1, CreatedBy: 1, RunType: RunTypeRun, Status: JobStatusRunning, SubmitSpec: JSONMap{"job_name": "bankX7022"}, ResultPreview: JSONMap{"metrics": JSONMap{"SourceReceivedQPS": 5, "SinkWriteQPS": 8}}},
		{TaskID: 0, Source: JobSourceExternal, RunType: RunTypeExternal, Status: JobStatusFailed, SubmitSpec: JSONMap{"job_name": "My%Import"}},
	}
	if err := s.repo.db.Create(&jobs).Error; err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		key, query string
		want       []uint
	}{
		{"read_rate", "", []uint{jobs[0].ID, jobs[1].ID, jobs[2].ID}},
		{"write_rate", "", []uint{jobs[1].ID, jobs[0].ID, jobs[2].ID}},
		{"write_rate", "bank_70", []uint{jobs[0].ID}},
		{"read_total", "%im", []uint{jobs[2].ID}},
		{"started_at", "not-found", nil},
	} {
		data, err := s.ListJobsWithOptions(ctx, actor, &JobFilter{Sort: tc.key, Keyword: tc.query, Size: 50}, JobListOptions{WithLive: true, WithCounts: true})
		if err != nil {
			t.Fatal(err)
		}
		var ids []uint
		for _, job := range data.Items {
			ids = append(ids, job.ID)
		}
		var count int64
		for _, n := range data.StatusCounts {
			count += n
		}
		if count != int64(len(tc.want)) || data.Total != count || !equalUints(ids, tc.want) {
			t.Fatalf("%s %q: got ids %v, count %d, want %v", tc.key, tc.query, ids, count, tc.want)
		}
	}
	for _, source := range []JobSource{"", JobSourceExternal, JobSourceSTX} {
		data, err := s.ListJobsWithOptions(ctx, executionapp.Actor{UserID: 9}, &JobFilter{Source: source, Keyword: "IMPORT"}, JobListOptions{WithCounts: true})
		if err != nil {
			t.Fatal(err)
		}
		if source == JobSourceSTX {
			if data.Total != 0 {
				t.Fatalf("STX search included external job: %+v", data)
			}
		} else if data.Total != 1 || len(data.Items) != 1 || data.Items[0].ID != jobs[2].ID || data.StatusCounts[JobStatusGroupFailed] != 1 {
			t.Fatalf("external job missing for source %q: %+v", source, data)
		}
	}
}

func TestJobMetricSortIncludesJobsBeyondFirstTwoThousand(t *testing.T) {
	service := newTestSyncService(t)
	jobs := make([]JobInstance, 2001)
	for i := range jobs {
		jobs[i] = JobInstance{TaskID: 1, RunType: RunTypeRun, Status: JobStatusRunning, CreatedBy: 1}
	}
	jobs[0].ResultPreview = JSONMap{"metrics": JSONMap{"SourceReceivedQPS": 90, "SinkWriteCount": 100}}
	if err := service.repo.db.CreateInBatches(&jobs, 25).Error; err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"read_rate", "write_total"} {
		data, err := service.ListJobsWithOptions(context.Background(), executionapp.Actor{IsAdmin: true}, &JobFilter{Sort: key, Size: 2, Statuses: []JobStatus{JobStatusRunning}}, JobListOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if data.Total != int64(len(jobs)) || len(data.Items) != 2 || data.Items[0].ID != jobs[0].ID || data.Items[1].ID != jobs[len(jobs)-1].ID {
			t.Fatalf("%s did not rank the oldest job first: %+v", key, data)
		}
	}
}

func TestJobListMetricPaginationBoundariesAndZeroValues(t *testing.T) {
	service := newTestSyncService(t)
	ctx := context.Background()
	actor := executionapp.Actor{UserID: 1, IsAdmin: true}

	add := func(status JobStatus, metrics JSONMap) uint {
		t.Helper()
		job := &JobInstance{TaskID: 1, CreatedBy: 1, RunType: RunTypeRun, Status: status, ResultPreview: JSONMap{"metrics": metrics}}
		if err := service.repo.db.Create(job).Error; err != nil {
			t.Fatal(err)
		}
		return job.ID
	}

	z := add(JobStatusRunning, JSONMap{"SinkWriteCount": 0, "SinkWriteQPS": 0})
	low := add(JobStatusRunning, JSONMap{"SinkWriteCount": 10, "SinkWriteQPS": "NaN"})
	high := add(JobStatusRunning, JSONMap{"SinkWriteCount": 50, "SinkWriteQPS": "Inf"})
	n1 := add(JobStatusRunning, nil)
	n2 := add(JobStatusRunning, JSONMap{})

	wantDesc := []uint{high, low, z, n2, n1}
	wantAsc := []uint{z, low, high, n2, n1}

	for _, tc := range []struct {
		order string
		want  []uint
	}{
		{"desc", wantDesc},
		{"asc", wantAsc},
	} {
		for _, pageSize := range []int{2, 3, 4} {
			var collected []uint
			for page := 1; page <= 4; page++ {
				data, err := service.ListJobsWithOptions(ctx, actor, &JobFilter{
					Sort:  jobListSortWriteTotal,
					Order: tc.order,
					Page:  page,
					Size:  pageSize,
				}, JobListOptions{})
				if err != nil {
					t.Fatalf("order=%s size=%d page=%d err=%v", tc.order, pageSize, page, err)
				}
				if data.Total != int64(len(tc.want)) {
					t.Fatalf("order=%s size=%d page=%d total=%d want=%d", tc.order, pageSize, page, data.Total, len(tc.want))
				}
				for _, item := range data.Items {
					collected = append(collected, item.ID)
				}
			}
			if !equalUints(collected, tc.want) {
				t.Fatalf("order=%s size=%d collected=%v want=%v", tc.order, pageSize, collected, tc.want)
			}
		}
	}

	rateData, err := service.ListJobsWithOptions(ctx, actor, &JobFilter{Sort: jobListSortRate, Order: "desc", Size: 10}, JobListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var rateIDs []uint
	for _, item := range rateData.Items {
		rateIDs = append(rateIDs, item.ID)
	}
	if want := []uint{z, n2, n1, high, low}; !equalUints(rateIDs, want) {
		t.Fatalf("non-finite rates must be treated as missing: got %v want %v", rateIDs, want)
	}
}

func TestJobListDefaultStartedAtFallbackAndStablePagination(t *testing.T) {
	service := newTestSyncService(t)
	ctx := context.Background()
	actor := executionapp.Actor{UserID: 1, IsAdmin: true}

	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	t1 := base.Add(1 * time.Minute)
	t2 := base.Add(2 * time.Minute)
	t3 := base.Add(3 * time.Minute)

	j1 := &JobInstance{TaskID: 1, CreatedBy: 1, RunType: RunTypeRun, Status: JobStatusSuccess, CreatedAt: t2}
	j2 := &JobInstance{TaskID: 1, CreatedBy: 1, RunType: RunTypeRun, Status: JobStatusSuccess, StartedAt: &t2, CreatedAt: t1}
	j3 := &JobInstance{TaskID: 1, CreatedBy: 1, RunType: RunTypeRun, Status: JobStatusSuccess, StartedAt: &t3, CreatedAt: t1}
	j4 := &JobInstance{TaskID: 1, CreatedBy: 1, RunType: RunTypeRun, Status: JobStatusSuccess, CreatedAt: t1}
	for _, job := range []*JobInstance{j1, j2, j3, j4} {
		if err := service.repo.db.Create(job).Error; err != nil {
			t.Fatal(err)
		}
	}

	wantDesc := []uint{j3.ID, j2.ID, j1.ID, j4.ID}
	var descPages []uint
	for page := 1; page <= 2; page++ {
		data, err := service.ListJobsWithOptions(ctx, actor, &JobFilter{Sort: jobListSortStartedAt, Order: "desc", Page: page, Size: 2}, JobListOptions{})
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range data.Items {
			descPages = append(descPages, item.ID)
		}
	}
	if !equalUints(descPages, wantDesc) {
		t.Fatalf("started_at desc = %v, want %v", descPages, wantDesc)
	}

	wantAsc := []uint{j4.ID, j1.ID, j2.ID, j3.ID}
	ascData, err := service.ListJobsWithOptions(ctx, actor, &JobFilter{Sort: jobListSortStartedAt, Order: "asc", Page: 1, Size: 10}, JobListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var ascIDs []uint
	for _, item := range ascData.Items {
		ascIDs = append(ascIDs, item.ID)
	}
	if !equalUints(ascIDs, wantAsc) {
		t.Fatalf("started_at asc = %v, want %v", ascIDs, wantAsc)
	}
}

func TestJobDerivedColumnsFollowWritePaths(t *testing.T) {
	service := newTestSyncService(t)
	ctx := context.Background()

	start := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	job := &JobInstance{
		TaskID:      1,
		CreatedBy:   1,
		RunType:     RunTypeRun,
		Status:      JobStatusRunning,
		EngineJobID: "eng-write-path-1",
		StartedAt:   &start,
		SubmitSpec:  JSONMap{"cluster_id": uint(1)},
	}
	if err := service.repo.CreateJobInstance(ctx, job); err != nil {
		t.Fatal(err)
	}

	updated, err := service.applyEngineJobInfoUpdate(ctx, job, &EngineJobInfo{
		JobID:     "eng-write-path-1",
		JobName:   "Preview_Name!100%",
		JobStatus: "RUNNING",
		Metrics: map[string]interface{}{
			"SourceReceivedCount": "200",
			"SinkWriteCount":      "120",
			"SourceReceivedQPS":   "40",
			"SinkWriteQPS":        "25",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	reloaded, err := service.repo.GetJobInstanceByID(ctx, updated.ID)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.JobName != "Preview_Name!100%" || reloaded.ReadRate == nil || *reloaded.ReadRate != 40 || reloaded.WriteRate == nil || *reloaded.WriteRate != 25 || reloaded.ReadTotal == nil || *reloaded.ReadTotal != 200 || reloaded.WriteTotal == nil || *reloaded.WriteTotal != 120 {
		t.Fatalf("running derived columns mismatch: %+v", reloaded)
	}

	if err := service.repo.UpdateJobStatus(ctx, reloaded.ID, []JobStatus{JobStatusRunning}, map[string]any{
		"status":        JobStatusCancelRequested,
		"error_message": "",
	}); err != nil {
		t.Fatal(err)
	}
	cancelling, err := service.repo.GetJobInstanceByID(ctx, reloaded.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cancelling.ReadRate != nil || cancelling.WriteRate != nil || cancelling.WriteTotal == nil || *cancelling.WriteTotal != 120 {
		t.Fatalf("cancel_requested must clear rate while keeping totals: %+v", cancelling)
	}

	service.restoreJobAfterCancelFailure(ctx, cancelling, JobStatusRunning)
	restored, err := service.repo.GetJobInstanceByID(ctx, reloaded.ID)
	if err != nil {
		t.Fatal(err)
	}
	if restored.ReadRate == nil || *restored.ReadRate != 40 || restored.WriteRate == nil || *restored.WriteRate != 25 {
		t.Fatalf("restore after cancel failure must restore live rates: %+v", restored)
	}

	finishedAt := start.Add(20 * time.Second)
	finished, err := service.applyEngineJobInfoUpdate(ctx, restored, &EngineJobInfo{
		JobID:        "eng-write-path-1",
		JobStatus:    "FINISHED",
		FinishedTime: finishedAt.Format(time.RFC3339),
		Metrics: map[string]interface{}{
			"SourceReceivedCount": "200",
			"SinkWriteCount":      "120",
			"SourceReceivedQPS":   "999",
			"SinkWriteQPS":        "888",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	finalRow, err := service.repo.GetJobInstanceByID(ctx, finished.ID)
	if err != nil {
		t.Fatal(err)
	}
	if finalRow.ReadRate == nil || math.Abs(*finalRow.ReadRate-10) > 1e-6 || finalRow.WriteRate == nil || math.Abs(*finalRow.WriteRate-6) > 1e-6 {
		t.Fatalf("terminal job must use average rate, got read=%v write=%v", finalRow.ReadRate, finalRow.WriteRate)
	}

	forceJob := &JobInstance{
		TaskID:        1,
		CreatedBy:     1,
		RunType:       RunTypeRun,
		Status:        JobStatusRunning,
		StartedAt:     &start,
		SubmitSpec:    JSONMap{"job_name": strings.Repeat("a", 300) + "尾部_test"},
		ResultPreview: JSONMap{"metrics": JSONMap{"SourceReceivedCount": 100, "SinkWriteCount": 50, "SinkWriteQPS": 77}},
	}
	if err := service.repo.CreateJobInstance(ctx, forceJob); err != nil {
		t.Fatal(err)
	}
	for _, taskID := range []uint{0, 1} {
		data, err := service.ListJobsWithOptions(ctx, executionapp.Actor{IsAdmin: true}, &JobFilter{Keyword: "尾部_test", TaskID: taskID}, JobListOptions{})
		if err != nil || data.Total != 1 || data.Items[0].ID != forceJob.ID {
			t.Fatalf("long name search task %d: %+v %v", taskID, data, err)
		}
	}
	if _, err := service.ForceStopJob(ctx, forceJob.ID); err != nil {
		t.Fatal(err)
	}
	stoppedRow, err := service.repo.GetJobInstanceByID(ctx, forceJob.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stoppedRow.WriteRate == nil || *stoppedRow.WriteRate >= 77 {
		t.Fatalf("force-stopped job must switch from live QPS to average rate, got %v", stoppedRow.WriteRate)
	}

	forceJob.SubmitSpec["job_name"] = "Updated_By_UpdateJobInstance"
	if err := service.repo.UpdateJobInstance(ctx, forceJob); err != nil {
		t.Fatal(err)
	}
	updatedRow, err := service.repo.GetJobInstanceByID(ctx, forceJob.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updatedRow.JobName != "Updated_By_UpdateJobInstance" {
		t.Fatalf("UpdateJobInstance did not refresh job_name: %q", updatedRow.JobName)
	}
}

func TestJobKeywordSearchTaskScopedAndIDsAndBangWildcard(t *testing.T) {
	service := newTestSyncService(t)
	ctx := context.Background()
	actor := executionapp.Actor{UserID: 1, IsAdmin: true}

	taskA := &Task{NodeType: TaskNodeTypeFile, Name: "Billing_Daily", ClusterID: 1, Mode: TaskModeBatch, CreatedBy: 1}
	taskB := &Task{NodeType: TaskNodeTypeFile, Name: "Orders_Stream", ClusterID: 1, Mode: TaskModeStreaming, CreatedBy: 1}
	for _, task := range []*Task{taskA, taskB} {
		if err := service.repo.db.Create(task).Error; err != nil {
			t.Fatal(err)
		}
	}

	jTaskA := &JobInstance{TaskID: taskA.ID, CreatedBy: 1, RunType: RunTypeRun, Status: JobStatusSuccess, EngineJobID: "eng-1001", PlatformJobID: "plat-1001", SubmitSpec: JSONMap{"job_name": "run!alpha"}}
	jTaskB := &JobInstance{TaskID: taskB.ID, CreatedBy: 1, RunType: RunTypeRun, Status: JobStatusRunning, EngineJobID: "eng-2002", PlatformJobID: "plat-2002", SubmitSpec: JSONMap{"job_name": "run_beta"}}
	jExt := &JobInstance{TaskID: 0, Source: JobSourceExternal, RunType: RunTypeExternal, Status: JobStatusRunning, EngineJobID: "ext-3003", SubmitSpec: JSONMap{"job_name": "ext!50%_sync"}}
	for _, job := range []*JobInstance{jTaskA, jTaskB, jExt} {
		if err := service.repo.db.Create(job).Error; err != nil {
			t.Fatal(err)
		}
	}

	for _, tc := range []struct {
		name   string
		filter JobFilter
		want   []uint
	}{
		{"global literal bang+percent on external", JobFilter{Keyword: "!50%"}, []uint{jExt.ID}},
		{"global task name substring", JobFilter{Keyword: "LLING_DA"}, []uint{jTaskA.ID}},
		{"global exact engine id", JobFilter{Keyword: "ext-3003"}, []uint{jExt.ID}},
		{"global exact platform id", JobFilter{Keyword: "plat-2002"}, []uint{jTaskB.ID}},
		{"external source skips task matches", JobFilter{Source: JobSourceExternal, Keyword: "billing"}, nil},
		{"external source finds external job_name", JobFilter{Source: JobSourceExternal, Keyword: "SYNC"}, []uint{jExt.ID}},
		{"task scoped matches job_name", JobFilter{TaskID: taskA.ID, Keyword: "!ALP"}, []uint{jTaskA.ID}},
		{"task scoped matches task name", JobFilter{TaskID: taskA.ID, Keyword: "daily"}, []uint{jTaskA.ID}},
		{"task scoped misses other task", JobFilter{TaskID: taskA.ID, Keyword: "orders"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := tc.filter
			f.Size = 50
			data, err := service.ListJobsWithOptions(ctx, actor, &f, JobListOptions{WithCounts: true})
			if err != nil {
				t.Fatal(err)
			}
			var got []uint
			for _, item := range data.Items {
				got = append(got, item.ID)
			}
			if !equalUints(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func explainSQLiteQueryPlan(t *testing.T, db *gorm.DB, query string, args ...interface{}) string {
	t.Helper()
	var rows []struct {
		Detail string
	}
	if err := db.Raw("EXPLAIN QUERY PLAN "+query, args...).Scan(&rows).Error; err != nil {
		t.Fatalf("EXPLAIN QUERY PLAN failed: %v", err)
	}
	parts := make([]string, 0, len(rows))
	for _, row := range rows {
		parts = append(parts, row.Detail)
	}
	return strings.Join(parts, "\n")
}

func TestJobListSQLiteIndexQueryPlans(t *testing.T) {
	service := newTestSyncService(t)
	ctx := context.Background()
	db := service.repo.db
	if db.Dialector.Name() != "sqlite" {
		t.Skip("SQLite EXPLAIN QUERY PLAN only")
	}

	for i := 0; i < 30; i++ {
		job := &JobInstance{
			TaskID:        uint(i%3 + 1),
			ClusterID:     uint(i%2 + 1),
			RunType:       RunTypeRun,
			Status:        JobStatusRunning,
			CreatedBy:     1,
			EngineJobID:   "eng-" + string(rune('a'+i%26)),
			PlatformJobID: "plat-" + string(rune('a'+i%26)),
			SubmitSpec:    JSONMap{"job_name": "job_plan_test"},
			ResultPreview: JSONMap{"metrics": JSONMap{"SourceReceivedCount": i * 10, "SinkWriteCount": i * 5, "SourceReceivedQPS": i, "SinkWriteQPS": i}},
		}
		if err := db.Create(job).Error; err != nil {
			t.Fatal(err)
		}
	}

	planDefault := explainSQLiteQueryPlan(t, db, "SELECT id FROM sync_job_instances ORDER BY sort_started_at DESC, id DESC LIMIT 20")
	if !strings.Contains(planDefault, "idx_sync_jobs_sort_started_id") || strings.Contains(planDefault, "TEMP B-TREE") {
		t.Fatalf("default started_at plan did not use index without temp sort:\n%s", planDefault)
	}

	planTask := explainSQLiteQueryPlan(t, db, "SELECT id FROM sync_job_instances WHERE task_id = ? AND task_deleted_at IS NULL ORDER BY sort_started_at DESC, id DESC LIMIT 20", 1)
	if !strings.Contains(planTask, "idx_sync_jobs_task_sort_started_id") || strings.Contains(planTask, "TEMP B-TREE") {
		t.Fatalf("task started_at plan did not use composite index without temp sort:\n%s", planTask)
	}

	planMetric := explainSQLiteQueryPlan(t, db, "SELECT id FROM sync_job_instances WHERE write_rate IS NOT NULL ORDER BY write_rate DESC, id DESC LIMIT 20")
	if !strings.Contains(planMetric, "idx_sync_jobs_write_rate_id") || strings.Contains(planMetric, "TEMP B-TREE") {
		t.Fatalf("metric sort plan did not use index without temp sort:\n%s", planMetric)
	}

	planNullTail := explainSQLiteQueryPlan(t, db, "SELECT id FROM sync_job_instances WHERE write_rate IS NULL ORDER BY id DESC LIMIT 20")
	if !strings.Contains(planNullTail, "idx_sync_jobs_write_rate_id") || strings.Contains(planNullTail, "TEMP B-TREE") {
		t.Fatalf("metric null tail plan did not use index without temp sort:\n%s", planNullTail)
	}

	dry := service.repo.applyJobFilter(ctx, db.Session(&gorm.Session{DryRun: true}).Model(&JobInstance{}), &JobFilter{
		IncludeAll: true,
		Source:     JobSourceExternal,
		Keyword:    "plan",
	}, true).Select("id").Find(&[]JobInstance{})
	planKeyword := explainSQLiteQueryPlan(t, db, dry.Statement.SQL.String(), dry.Statement.Vars...)
	if strings.Contains(strings.ToLower(dry.Statement.SQL.String()), "json_extract") {
		t.Fatalf("keyword SQL still calls json_extract: %s", dry.Statement.SQL.String())
	}
	if !strings.Contains(planKeyword, "idx_sync_jobs_source_job_name_id") {
		t.Fatalf("external keyword plan did not use idx_sync_jobs_source_job_name_id:\n%s\nSQL: %s", planKeyword, dry.Statement.SQL.String())
	}
}

func TestRecoverJobsStartedBetweenSQLiteQueryPlans(t *testing.T) {
	repo := newTestSyncService(t).repo
	db := repo.db
	ctx := t.Context()
	const runTypeIndex = "idx_sync_job_instances_run_type"
	require.True(t, db.Migrator().HasIndex(&JobInstance{}, runTypeIndex))
	require.False(t, db.Migrator().HasIndex(&JobInstance{}, "idx_sync_job_instances_started_at"))
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	middle, end := start.Add(time.Hour), start.Add(2*time.Hour)
	before := start.Add(-time.Second)
	jobs := []JobInstance{
		{ID: 1, RunType: RunTypeRecover, ClusterID: 1, StartedAt: &start},
		{ID: 2, RunType: RunTypeRecover, ClusterID: 1, StartedAt: &middle},
		{ID: 3, RunType: RunTypeRecover, ClusterID: 1, StartedAt: &middle},
		{ID: 4, RunType: RunTypeRecover, ClusterID: 2, StartedAt: &middle},
		{ID: 5, RunType: RunTypeRecover, ClusterID: 1, StartedAt: &end},
		{ID: 6, RunType: RunTypeRecover, ClusterID: 1, StartedAt: &before},
		{ID: 7, RunType: RunTypeRecover, ClusterID: 1, CreatedAt: middle},
		{ID: 8, RunType: RunTypeRun, ClusterID: 1, StartedAt: &middle},
	}
	require.NoError(t, db.Create(&jobs).Error)
	require.NotNil(t, jobs[6].SortStartedAt)
	var query string
	var args []any
	require.NoError(t, db.Callback().Query().After("gorm:query").Register("test:recover_sql", func(tx *gorm.DB) {
		if tx.DryRun {
			query = tx.Statement.SQL.String()
			args = append([]any(nil), tx.Statement.Vars...)
		}
	}))
	dry := NewRepository(db.Session(&gorm.Session{DryRun: true}))
	for _, tc := range []struct {
		name      string
		clusterID uint
		timeIndex string
		want      []uint
	}{
		{"global", 0, "idx_sync_jobs_sort_started_id", []uint{4, 3, 2, 1}},
		{"cluster", 1, "idx_sync_jobs_cluster_sort_started_id", []uint{3, 2, 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			query = ""
			_, err := dry.ListRecoverJobsStartedBetween(ctx, start, end, tc.clusterID, dashboardAnnotationLimit)
			require.NoError(t, err)
			if db.Dialector.Name() == "sqlite" {
				require.Contains(t, query, "run_type = ?")
				require.Equal(t, tc.clusterID > 0, strings.Contains(query, "cluster_id = ?"))
				require.Contains(t, query, "started_at IS NOT NULL")
				require.Contains(t, query, "sort_started_at >= ? AND sort_started_at < ?")
				require.Contains(t, query, "ORDER BY sort_started_at DESC, id DESC")
				plan := explainSQLiteQueryPlan(t, db, query, args...)
				t.Log(plan)
				require.Contains(t, plan, "SEARCH sync_job_instances USING INDEX")
				if !strings.Contains(plan, runTypeIndex) {
					require.Contains(t, plan, tc.timeIndex)
					require.NotContains(t, plan, "TEMP B-TREE")
				}
			}
			got, err := repo.ListRecoverJobsStartedBetween(ctx, start, end, tc.clusterID, dashboardAnnotationLimit)
			require.NoError(t, err)
			var ids []uint
			for _, job := range got {
				ids = append(ids, job.ID)
			}
			require.Equal(t, tc.want, ids)
		})
	}
}

func TestJobPartialUpdatesRefreshSearchAndSort(t *testing.T) {
	s := newTestSyncService(t)
	ctx := context.Background()
	job := &JobInstance{Source: JobSourceExternal, RunType: RunTypeExternal, Status: JobStatusRunning, SubmitSpec: JSONMap{"job_name": "original"}}
	if err := s.repo.CreateJobInstance(ctx, job); err != nil {
		t.Fatal(err)
	}
	if err := s.repo.UpdateJobSyncMetadata(ctx, job.ID, map[string]any{"submit_spec": JSONMap{"job_name": "renamed_42"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.repo.UpdateJobStatus(ctx, job.ID, []JobStatus{JobStatusRunning}, map[string]any{"result_preview": JSONMap{"metrics": JSONMap{"SourceReceivedQPS": 7, "SinkWriteCount": 0}}}); err != nil {
		t.Fatal(err)
	}
	for keyword, want := range map[string]int64{"original": 0, "named_42": 1} {
		data, err := s.ListJobsWithOptions(ctx, executionapp.Actor{UserID: 9}, &JobFilter{Source: JobSourceExternal, Keyword: keyword, Sort: jobListSortReadRate}, JobListOptions{})
		if err != nil || data.Total != want {
			t.Fatalf("search %q after rename: %+v %v", keyword, data, err)
		}
	}
	row, err := s.repo.GetJobInstanceByID(ctx, job.ID)
	if err != nil || row.ReadRate == nil || *row.ReadRate != 7 || row.WriteTotal == nil || *row.WriteTotal != 0 {
		t.Fatalf("metrics after snapshot: %+v %v", row, err)
	}
}
