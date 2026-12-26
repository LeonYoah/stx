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
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/prometheus/model/labels"

	"github.com/LeonYoah/stx/internal/apps/auth"
	clusterapp "github.com/LeonYoah/stx/internal/apps/cluster"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/config"
	"github.com/LeonYoah/stx/internal/pkg/embedts"
)

func seedJobListFixture(t *testing.T, service *Service) (publicTask, privateTask *Task) {
	t.Helper()
	ctx := context.Background()
	db := service.repo.db
	publicTask = &Task{NodeType: TaskNodeTypeFile, Name: "orders-cdc", ClusterID: 1, Mode: TaskModeStreaming, CreatedBy: 1}
	privateTask = &Task{NodeType: TaskNodeTypeFile, Name: "secret-batch", ClusterID: 2, Mode: TaskModeBatch, CreatedBy: 1,
		Definition: JSONMap{"is_public": false}}
	for _, task := range []*Task{publicTask, privateTask} {
		if err := db.WithContext(ctx).Create(task).Error; err != nil {
			t.Fatalf("create task: %v", err)
		}
	}
	base := time.Date(2026, 11, 14, 8, 0, 0, 0, time.UTC)
	at := func(minutes int) *time.Time { v := base.Add(time.Duration(minutes) * time.Minute); return &v }
	jobs := []*JobInstance{
		{TaskID: publicTask.ID, RunType: RunTypeRun, Status: JobStatusSuccess, CreatedBy: 1, StartedAt: at(1),
			SubmitSpec: JSONMap{"cluster_id": 1, "mode": "streaming"}},
		{TaskID: publicTask.ID, RunType: RunTypeRun, Status: JobStatusRunning, CreatedBy: 1, StartedAt: at(2),
			SubmitSpec:    JSONMap{"cluster_id": 1, "mode": "streaming"},
			ResultPreview: JSONMap{"metrics": map[string]interface{}{"SinkWriteQPS": "120", "SourceReceivedQPS": "130", "SinkWriteCount": "900"}}},
		{TaskID: publicTask.ID, RunType: RunTypeRun, Status: JobStatusRunning, CreatedBy: 2, StartedAt: at(3), EngineJobID: "888",
			SubmitSpec:    JSONMap{"cluster_id": 1, "mode": "streaming"},
			ResultPreview: JSONMap{"metrics": map[string]interface{}{"SinkWriteQPS": "500"}}},
		{TaskID: publicTask.ID, RunType: RunTypeRun, Status: JobStatusFailed, CreatedBy: 1, StartedAt: at(0),
			SubmitSpec: JSONMap{"cluster_id": 1, "mode": "streaming"}},
		{TaskID: privateTask.ID, RunType: RunTypeRun, Status: JobStatusFailing, CreatedBy: 1, StartedAt: at(4),
			SubmitSpec: JSONMap{"cluster_id": 2, "mode": "batch"}},
		{TaskID: publicTask.ID, RunType: RunTypePreview, Status: JobStatusSuccess, CreatedBy: 1, StartedAt: at(5),
			SubmitSpec: JSONMap{"mode": "streaming", "preview": true}},
	}
	for _, job := range jobs {
		if err := db.WithContext(ctx).Create(job).Error; err != nil {
			t.Fatalf("create job: %v", err)
		}
	}
	return publicTask, privateTask
}

func TestJobInstanceBeforeCreateFillsDimensions(t *testing.T) {
	service := newTestSyncService(t)
	job := &JobInstance{TaskID: 1, RunType: RunTypeRun, SubmitSpec: JSONMap{
		"cluster_id": uint(3), "mode": TaskModeStreaming, "submitted_content": "env {\n  job.mode = \"BATCH\"\n}"}}
	if err := service.repo.db.Create(job).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	if job.ClusterID != 3 || job.JobMode != "batch" {
		t.Fatalf("dimensions = (%d, %q), want (3, batch): submitted content wins over metadata", job.ClusterID, job.JobMode)
	}
}

func TestBackfillJobDimensionsUsesSnapshotThenTask(t *testing.T) {
	service := newTestSyncService(t)
	ctx := context.Background()
	db := service.repo.db
	task := &Task{NodeType: TaskNodeTypeFile, Name: "t", ClusterID: 7, Mode: TaskModeBatch}
	if err := db.Create(task).Error; err != nil {
		t.Fatal(err)
	}
	snapshot := &JobInstance{TaskID: task.ID, RunType: RunTypeRun, SubmitSpec: JSONMap{"cluster_id": 5, "mode": "streaming"}}
	bare := &JobInstance{TaskID: task.ID, RunType: RunTypeRun, SubmitSpec: JSONMap{}}
	orphan := &JobInstance{TaskID: 9999, RunType: RunTypeRun, SubmitSpec: JSONMap{}}
	for _, job := range []*JobInstance{snapshot, bare, orphan} {
		if err := db.Create(job).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Model(&JobInstance{}).Where("1 = 1").UpdateColumns(map[string]interface{}{"cluster_id": 0, "job_mode": ""}).Error; err != nil {
		t.Fatal(err)
	}
	updated, err := service.repo.BackfillJobDimensions(ctx, 2)
	if err != nil {
		t.Fatalf("backfill: %v", err)
	}
	if updated != 2 {
		t.Fatalf("updated = %d, want 2 (orphan stays unresolved)", updated)
	}
	check := func(id uint, cluster uint, mode string) {
		t.Helper()
		var got JobInstance
		if err := db.First(&got, id).Error; err != nil {
			t.Fatal(err)
		}
		if got.ClusterID != cluster || got.JobMode != mode {
			t.Fatalf("job %d = (%d, %q), want (%d, %q)", id, got.ClusterID, got.JobMode, cluster, mode)
		}
	}
	check(snapshot.ID, 5, "streaming")
	check(bare.ID, 7, "batch")
	check(orphan.ID, 0, "")
	again, err := service.repo.BackfillJobDimensions(ctx, 2)
	if err != nil || again != 0 {
		t.Fatalf("second backfill = (%d, %v), want idempotent (0, nil)", again, err)
	}
}

func TestListJobsWithOptionsFiltersAndAttentionOrder(t *testing.T) {
	service := newTestSyncService(t)
	seedJobListFixture(t, service)
	ctx := context.Background()
	admin := executionapp.Actor{UserID: 1, IsAdmin: true}

	data, err := service.ListJobsWithOptions(ctx, admin, &JobFilter{Sort: jobListSortAttention,
		ExcludeRunTypes: []RunType{RunTypePreview}}, JobListOptions{WithCounts: true, WithLive: true})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	var order []JobStatus
	for _, job := range data.Items {
		order = append(order, job.Status)
	}
	want := []JobStatus{JobStatusFailing, JobStatusFailed, JobStatusRunning, JobStatusRunning, JobStatusSuccess}
	if len(order) != len(want) {
		t.Fatalf("order = %v, want %v", order, want)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("order = %v, want %v (failed first, newest start first within a group)", order, want)
		}
	}
	if data.StatusCounts[JobStatusGroupFailed] != 2 || data.StatusCounts[JobStatusGroupRunning] != 2 || data.StatusCounts[JobStatusGroupFinished] != 1 {
		t.Fatalf("status counts = %v", data.StatusCounts)
	}
	var running *JobInstance
	for _, job := range data.Items {
		if job.Status == JobStatusRunning && job.CreatedBy == 1 {
			running = job
		}
	}
	if running == nil || running.TaskName != "orders-cdc" || running.Live == nil || running.Live.WriteQPS == nil || *running.Live.WriteQPS != 120 {
		t.Fatalf("live decoration missing: %+v", running)
	}

	cases := []struct {
		name   string
		filter JobFilter
		want   int
	}{
		{"mode batch", JobFilter{Mode: "batch"}, 1},
		{"cluster 1 without previews", JobFilter{ClusterID: 1, ExcludeRunTypes: []RunType{RunTypePreview}}, 4},
		{"keyword task name, case-insensitive", JobFilter{Keyword: "ORDERS"}, 5},
		{"keyword engine job id", JobFilter{Keyword: "888"}, 1},
		{"failed group", JobFilter{Statuses: []JobStatus{JobStatusFailed, JobStatusFailing}}, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			filter := tc.filter
			got, err := service.ListJobsWithOptions(ctx, admin, &filter, JobListOptions{})
			if err != nil {
				t.Fatalf("list: %v", err)
			}
			if int(got.Total) != tc.want {
				t.Fatalf("total = %d, want %d", got.Total, tc.want)
			}
		})
	}
}

func TestListJobsSlimsRowsWithoutWithLive(t *testing.T) {
	service := newTestSyncService(t)
	ctx := context.Background()
	db := service.repo.db
	admin := executionapp.Actor{UserID: 1, IsAdmin: true}
	job := &JobInstance{
		RunType: RunTypeRun, Status: JobStatusRunning, CreatedBy: 1,
		SubmitSpec: JSONMap{"cluster_id": 1, "mode": "streaming", "submitted_content": "env {}"},
		ResultPreview: JSONMap{
			"job_name":         "runtime-name",
			"job_status":       "RUNNING",
			"metrics":          map[string]interface{}{"SinkWriteQPS": "42"},
			"preview_content":  "source {...}",
			"cancel_outcome":   "unknown",
			"unrelated_detail": "x",
		},
	}
	if err := db.Create(job).Error; err != nil {
		t.Fatalf("create: %v", err)
	}

	data, err := service.ListJobsWithOptions(ctx, admin, &JobFilter{Page: 1, Size: 50}, JobListOptions{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(data.Items) != 1 {
		t.Fatalf("items = %d, want 1", len(data.Items))
	}
	row := data.Items[0]
	if _, ok := row.SubmitSpec["submitted_content"]; ok {
		t.Fatalf("submitted_content must be stripped from list rows")
	}
	if row.SubmitSpec["cluster_id"] == nil {
		t.Fatalf("submit_spec metadata keys must be kept, got %+v", row.SubmitSpec)
	}
	wantKeys := map[string]bool{"job_name": true, "job_status": true, "cancel_outcome": true, "cancel_timeout_seconds": true}
	for key := range row.ResultPreview {
		if !wantKeys[key] {
			t.Fatalf("result_preview key %q must be pruned from list rows, got %+v", key, row.ResultPreview)
		}
	}
	if row.ResultPreview["job_name"] != "runtime-name" || row.ResultPreview["job_status"] != "RUNNING" || row.ResultPreview["cancel_outcome"] != "unknown" {
		t.Fatalf("kept keys mangled: %+v", row.ResultPreview)
	}
	if row.Live != nil || row.TaskName != "" {
		t.Fatalf("bare list must not add live/task_name decorations")
	}

	service.recordCDCDelay(job.ID, 12500, time.Now().UnixMilli())
	live, err := service.ListJobsWithOptions(ctx, admin, &JobFilter{Page: 1, Size: 50}, JobListOptions{WithLive: true})
	if err != nil {
		t.Fatalf("list with_live: %v", err)
	}
	liveRow := live.Items[0]
	if liveRow.Live == nil || liveRow.Live.WriteQPS == nil || *liveRow.Live.WriteQPS != 42 {
		t.Fatalf("live decoration lost metrics: %+v", liveRow.Live)
	}
	if delay := liveRow.CDCDelay; delay == nil || !delay.Fresh || delay.LatestMs != 12500 || delay.MaxMs != 12500 {
		t.Fatalf("unexpected CDC delay details: %+v", delay)
	}
	if seconds := liveRow.Live.CDCDelaySeconds; seconds == nil || *seconds != 12.5 {
		t.Fatalf("expected live CDC delay of 12.5s, got %v", seconds)
	}
	if _, ok := liveRow.ResultPreview["metrics"]; ok {
		t.Fatalf("metrics must stay pruned even with with_live")
	}
}

func TestListJobsWithOptionsRateAlias(t *testing.T) {
	service := newTestSyncService(t)
	seedJobListFixture(t, service)
	ctx := context.Background()
	admin := executionapp.Actor{UserID: 1, IsAdmin: true}
	running, _ := ResolveJobStatusGroups(JobStatusGroupRunning)

	data, err := service.ListJobsWithOptions(ctx, admin, &JobFilter{Statuses: running, Sort: jobListSortRate, Page: 1, Size: 1}, JobListOptions{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if data.Total != 2 || len(data.Items) != 1 || data.Items[0].EngineJobID != "888" {
		t.Fatalf("rate sort page 1 = total %d items %+v, want the 500 rows/s job first", data.Total, data.Items)
	}
}

func TestJobListRejectsCDCDelaySort(t *testing.T) {
	for _, statuses := range [][]JobStatus{nil, {JobStatusRunning, JobStatusDoingSavepoint}} {
		err := normalizeJobListFilter(&JobFilter{Sort: "cdc_delay", Statuses: statuses})
		if !errors.Is(err, ErrInvalidJobListQuery) || !strings.Contains(err.Error(), `unsupported sort "cdc_delay"`) {
			t.Fatalf("statuses %v: expected unsupported CDC delay sort, got %v", statuses, err)
		}
	}
}

func TestResolveJobStatusGroupsRejectsUnknownGroup(t *testing.T) {
	if _, err := ResolveJobStatusGroups("running,bogus"); !errors.Is(err, ErrInvalidJobListQuery) {
		t.Fatalf("unknown group err = %v", err)
	}
}

func TestListJobsFinishedAtAndDurationSort(t *testing.T) {
	service := newTestSyncService(t)
	ctx := context.Background()
	db := service.repo.db
	admin := executionapp.Actor{UserID: 1, IsAdmin: true}
	base := time.Date(2026, 11, 14, 8, 0, 0, 0, time.UTC)
	at := func(minutes int) *time.Time { v := base.Add(time.Duration(minutes) * time.Minute); return &v }
	runningStart := time.Now().Add(-30 * time.Minute)
	jobs := []*JobInstance{
		{RunType: RunTypeRun, Status: JobStatusSuccess, CreatedBy: 1, StartedAt: at(0), FinishedAt: at(120)},
		{RunType: RunTypeRun, Status: JobStatusSuccess, CreatedBy: 1, StartedAt: at(10), FinishedAt: at(20)},
		{RunType: RunTypeRun, Status: JobStatusFailed, CreatedBy: 1, StartedAt: at(30), FinishedAt: at(90)},
		{RunType: RunTypeRun, Status: JobStatusRunning, CreatedBy: 1, StartedAt: &runningStart},
	}
	for _, job := range jobs {
		if err := db.WithContext(ctx).Create(job).Error; err != nil {
			t.Fatalf("create job: %v", err)
		}
	}
	ids := func(data *JobListData) []uint {
		out := make([]uint, 0, len(data.Items))
		for _, job := range data.Items {
			out = append(out, job.ID)
		}
		return out
	}
	list := func(sort, order string) []uint {
		data, err := service.ListJobsWithOptions(ctx, admin, &JobFilter{Sort: sort, Order: order}, JobListOptions{})
		if err != nil {
			t.Fatalf("list sort=%s order=%s: %v", sort, order, err)
		}
		return ids(data)
	}
	if got, want := list(jobListSortFinishedAt, "desc"), []uint{jobs[0].ID, jobs[2].ID, jobs[1].ID, jobs[3].ID}; !equalUints(got, want) {
		t.Fatalf("finished_at desc = %v, want %v", got, want)
	}
	if got, want := list(jobListSortFinishedAt, "asc"), []uint{jobs[1].ID, jobs[2].ID, jobs[0].ID, jobs[3].ID}; !equalUints(got, want) {
		t.Fatalf("finished_at asc = %v, want %v", got, want)
	}
	if got, want := list(jobListSortDuration, "desc"), []uint{jobs[0].ID, jobs[2].ID, jobs[3].ID, jobs[1].ID}; !equalUints(got, want) {
		t.Fatalf("duration desc = %v, want %v", got, want)
	}
	if got, want := list(jobListSortDuration, "asc"), []uint{jobs[1].ID, jobs[3].ID, jobs[2].ID, jobs[0].ID}; !equalUints(got, want) {
		t.Fatalf("duration asc = %v, want %v", got, want)
	}
	if _, err := service.ListJobsWithOptions(ctx, admin, &JobFilter{Sort: "bogus"}, JobListOptions{}); !errors.Is(err, ErrInvalidJobListQuery) {
		t.Fatalf("unsupported sort err = %v, want ErrInvalidJobListQuery", err)
	}
}

func equalUints(a, b []uint) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestListJobsVisibilityMatchesGetJob(t *testing.T) {
	service := newTestSyncService(t)
	_, privateTask := seedJobListFixture(t, service)
	ctx := context.Background()
	other := executionapp.Actor{UserID: 2}

	data, err := service.ListJobsWithOptions(ctx, other, &JobFilter{}, JobListOptions{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	for _, job := range data.Items {
		if job.TaskID == privateTask.ID {
			t.Fatalf("user 2 sees a job of a private task: %+v", job)
		}
	}
	if data.Total != 5 {
		t.Fatalf("total = %d, want 5 (all jobs under the public task, including other users')", data.Total)
	}
	legacy, total, err := service.ListJobsForActor(ctx, other, &JobFilter{})
	if err != nil || total != data.Total || len(legacy) != len(data.Items) {
		t.Fatalf("ListJobsForActor = (%d, %v), want the same scope as ListJobsWithOptions", total, err)
	}
}

func withEmbeddedObservability(t *testing.T) {
	t.Helper()
	enabled := config.Config.Observability.Enabled
	dir := t.TempDir()
	t.Cleanup(func() {
		config.Config.Observability.Enabled = enabled
		_ = embedts.Close()
	})
	config.Config.Observability.Enabled = true
	_ = embedts.Close()
	if err := embedts.Start(context.Background(), embedts.Options{Dir: dir}); err != nil {
		t.Fatalf("start embedded tsdb: %v", err)
	}
}

func TestGetJobSparklinesDropsInvisibleIDs(t *testing.T) {
	service := newTestSyncService(t)
	seedJobListFixture(t, service)
	ctx := context.Background()
	withEmbeddedObservability(t)

	app := embedts.Appender(ctx)
	if app == nil {
		t.Fatal("embedded tsdb appender is nil")
	}
	now := time.Now().UTC().Truncate(time.Second)
	for i := 0; i < 6; i++ {
		tsMs := now.Add(time.Duration(i-5) * 15 * time.Second).UnixMilli()
		for jobID, v := range map[string]float64{"2": float64(i) * 10, "5": float64(i) * 100} {
			if _, err := app.Append(0, labels.FromStrings(labels.MetricName, "stx_job_sink_write_rows_total", "job_id", jobID), tsMs, v); err != nil {
				t.Fatalf("append: %v", err)
			}
		}
	}
	if err := app.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}

	data, err := service.GetJobSparklinesForActor(ctx, executionapp.Actor{UserID: 2}, []uint{2, 5, 999}, "1h", "")
	if err != nil {
		t.Fatalf("sparklines: %v", err)
	}
	if data.Source != "prometheus" {
		t.Fatalf("source = %s, want prometheus", data.Source)
	}
	points := data.Items["2"]
	if len(points) == 0 || points[0][0] < 1e12 {
		t.Fatalf("items = %+v, want job 2 series with ms timestamps", data.Items)
	}
	if _, ok := data.Items["5"]; ok {
		t.Fatalf("items leaked invisible job 5: %+v", data.Items)
	}
	if _, ok := data.Items["999"]; ok {
		t.Fatalf("items leaked missing job 999: %+v", data.Items)
	}
	if _, err := ParseJobIDList("1,abc"); !errors.Is(err, ErrInvalidJobListQuery) {
		t.Fatalf("bad id err = %v", err)
	}
}

func TestGetJobSparklinesWithoutPrometheus(t *testing.T) {
	service := newTestSyncService(t)
	enabled := config.Config.Observability.Enabled
	t.Cleanup(func() { config.Config.Observability.Enabled = enabled })
	config.Config.Observability.Enabled = false
	data, err := service.GetJobSparklinesForActor(context.Background(), executionapp.Actor{UserID: 1, IsAdmin: true}, []uint{1}, "", "read")
	if err != nil {
		t.Fatalf("sparklines: %v", err)
	}
	if data.Source != "none" || data.Reason != "observability_disabled" || len(data.Items) != 0 || data.Metric != "read" {
		t.Fatalf("result = %+v", data)
	}
}

func TestGetHomeJobSummaryCountsAndAttention(t *testing.T) {
	service := newTestSyncService(t)
	_, privateTask := seedJobListFixture(t, service)
	ctx := context.Background()
	enabled := config.Config.Observability.Enabled
	t.Cleanup(func() { config.Config.Observability.Enabled = enabled })
	config.Config.Observability.Enabled = false
	now := time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)
	finished := now.Add(-time.Hour)
	if err := service.repo.db.Model(&JobInstance{}).Where("status IN ?", []JobStatus{JobStatusFailed, JobStatusFailing}).
		Updates(map[string]any{"finished_at": finished, "error_message": "sensitive db error"}).Error; err != nil {
		t.Fatal(err)
	}

	summary, err := service.GetHomeJobSummary(ctx, executionapp.Actor{UserID: 2}, 0, now)
	if err != nil {
		t.Fatalf("summary: %v", err)
	}
	if summary.Running != 2 || summary.RunningStreaming != 2 || summary.WriteQPS != 620 || summary.ReadQPS != 130 {
		t.Fatalf("running = %+v", summary)
	}
	if summary.Failed24h != 2 || summary.FailedPrev24h != 0 {
		t.Fatalf("failed = %d / %d, want 2 / 0 (global, regardless of viewer)", summary.Failed24h, summary.FailedPrev24h)
	}
	if summary.TrendSource != "none" || len(summary.WriteTrend) != 0 {
		t.Fatalf("trend = %s %v", summary.TrendSource, summary.WriteTrend)
	}
	var privateItem, publicItem *HomeAttentionItem
	for i := range summary.Attention {
		if summary.Attention[i].TaskID == privateTask.ID {
			privateItem = &summary.Attention[i]
		} else {
			publicItem = &summary.Attention[i]
		}
	}
	if len(summary.Attention) != 2 || privateItem == nil || privateItem.Viewable || privateItem.Kind != "job_failed" {
		t.Fatalf("attention = %+v, want 2 failed items with the private one not viewable", summary.Attention)
	}
	if privateItem.Title != "无权查看的作业" || privateItem.Detail != "" {
		t.Fatalf("private attention leaked title/detail = %+v", privateItem)
	}
	if publicItem == nil || !publicItem.Viewable || publicItem.Title != "orders-cdc" || publicItem.Detail != "sensitive db error" {
		t.Fatalf("public attention = %+v", publicItem)
	}

	scoped, err := service.GetHomeJobSummary(ctx, executionapp.Actor{UserID: 1, IsAdmin: true}, 2, now)
	if err != nil {
		t.Fatalf("summary cluster 2: %v", err)
	}
	if scoped.Running != 0 || scoped.Failed24h != 1 {
		t.Fatalf("cluster 2 summary = running %d failed %d, want 0 / 1", scoped.Running, scoped.Failed24h)
	}
}

func TestGetHomeJobSummaryRateFallback(t *testing.T) {
	service := newTestSyncService(t)
	ctx := context.Background()
	for _, metrics := range []JSONMap{
		{"SourceReceivedQPS": 0, "SinkWriteQPS": 0, "SinkCommittedQPS": 70, "TableSourceReceivedQPS": JSONMap{"orders": 60}},
		{"SourceReceivedQPS": "NaN", "SinkWriteQPS": "Inf", "SinkCommittedQPS": 7, "TableSourceReceivedQPS": JSONMap{"orders": 5}},
		{"SourceReceivedQPS": "invalid", "TableSourceReceivedQPS": JSONMap{"orders": 8}, "TableSinkWriteQPS": JSONMap{"orders": 2}},
	} {
		job := &JobInstance{TaskID: 1, RunType: RunTypeRun, Status: JobStatusRunning, ResultPreview: JSONMap{"metrics": metrics}}
		if err := service.repo.db.Create(job).Error; err != nil {
			t.Fatal(err)
		}
	}
	summary, err := service.GetHomeJobSummary(ctx, executionapp.Actor{IsAdmin: true}, 0, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if summary.ReadQPS != 13 || summary.WriteQPS != 9 {
		t.Fatalf("read=%v write=%v", summary.ReadQPS, summary.WriteQPS)
	}
}

func TestRunningJobCountsByClusterExcludesPreviews(t *testing.T) {
	service := newTestSyncService(t)
	seedJobListFixture(t, service)
	if err := service.repo.db.Create(&JobInstance{TaskID: 1, RunType: RunTypePreview, Status: JobStatusRunning,
		SubmitSpec: JSONMap{"cluster_id": uint(1)}}).Error; err != nil {
		t.Fatal(err)
	}
	counts, err := service.RunningJobCountsByCluster(context.Background())
	if err != nil {
		t.Fatalf("counts: %v", err)
	}
	if counts[1] != 2 || counts[2] != 0 {
		t.Fatalf("counts = %v, want cluster 1 = 2 (preview excluded), cluster 2 = 0", counts)
	}
}

func intPtr(v int) *int { return &v }

func TestBuildJobLiveMetricsParity(t *testing.T) {
	f64 := func(v float64) *float64 { return &v }
	cases := []struct {
		name    string
		status  JobStatus
		metrics map[string]interface{}
		want    *JobLiveMetrics
	}{
		{
			name:   "仅全局指标 running",
			status: JobStatusRunning,
			metrics: map[string]interface{}{
				"SourceReceivedCount": float64(100),
				"SinkWriteCount":      float64(90),
				"SourceReceivedQPS":   float64(10),
				"SinkWriteQPS":        float64(9),
			},
			want: &JobLiveMetrics{ReadTotal: f64(100), WriteTotal: f64(90), ReadQPS: f64(10), WriteQPS: f64(9)},
		},
		{
			name:   "仅 SinkCommitted 写侧回退",
			status: JobStatusRunning,
			metrics: map[string]interface{}{
				"SourceReceivedCount": float64(50),
				"SinkCommittedCount":  float64(40),
				"SourceReceivedQPS":   float64(5),
				"SinkCommittedQPS":    float64(4),
			},
			want: &JobLiveMetrics{ReadTotal: f64(50), WriteTotal: f64(40), ReadQPS: f64(5), WriteQPS: f64(4)},
		},
		{
			name:   "SinkWrite 优先于 SinkCommitted",
			status: JobStatusRunning,
			metrics: map[string]interface{}{
				"SinkWriteCount":     float64(10),
				"SinkCommittedCount": float64(99),
				"SinkWriteQPS":       float64(1),
				"SinkCommittedQPS":   float64(9),
			},
			want: &JobLiveMetrics{WriteTotal: f64(10), WriteQPS: f64(1)},
		},
		{
			name:   "仅表级指标求和且逻辑表去重",
			status: JobStatusRunning,
			metrics: map[string]interface{}{
				"TableSourceReceivedCount": map[string]interface{}{
					"Source[0].db.orders":    float64(300),
					"Source[0].db.customers": float64(200),
				},
				"TableSinkWriteCount": map[string]interface{}{
					"Sink[0].db.orders":    float64(280),
					"Sink[0].db.customers": float64(190),
				},
				"TableSourceReceivedQPS": map[string]interface{}{
					"Source[0].db.orders":    float64(30),
					"Source[0].db.customers": float64(20),
				},
				"TableSinkWriteQPS": map[string]interface{}{
					"Sink[0].db.orders":    float64(28),
					"Sink[0].db.customers": float64(19),
				},
			},
			want: &JobLiveMetrics{ReadTotal: f64(500), WriteTotal: f64(470), ReadQPS: f64(50), WriteQPS: f64(47), TableCount: intPtr(2)},
		},
		{
			name:   "表级 SourceCommitted 与 SinkCommitted 回退",
			status: JobStatusRunning,
			metrics: map[string]interface{}{
				"TableSourceCommittedCount": map[string]interface{}{
					"Source[0].db.orders": float64(12),
				},
				"TableSinkCommittedCount": map[string]interface{}{
					"Sink[0].db.orders": float64(9),
				},
			},
			want: &JobLiveMetrics{ReadTotal: f64(12), WriteTotal: f64(9), TableCount: intPtr(1)},
		},
		{
			name:   "表级零值优先于提交量",
			status: JobStatusRunning,
			metrics: map[string]interface{}{
				"TableSourceReceivedCount": map[string]interface{}{
					"Source[0].db.orders": float64(0),
				},
				"TableSourceCommittedCount": map[string]interface{}{
					"Source[0].db.orders": float64(12),
				},
				"TableSinkWriteCount": map[string]interface{}{
					"Sink[0].db.orders": float64(0),
				},
				"TableSinkCommittedCount": map[string]interface{}{
					"Sink[0].db.orders": float64(9),
				},
			},
			want: &JobLiveMetrics{ReadTotal: f64(0), WriteTotal: f64(0), TableCount: intPtr(1)},
		},
		{
			name:   "表级写侧先 TableSinkWriteCount 再 TableSinkCommittedCount",
			status: JobStatusRunning,
			metrics: map[string]interface{}{
				"TableSinkWriteCount": map[string]interface{}{
					"Sink[0].db.t": float64(7),
				},
				"TableSinkCommittedCount": map[string]interface{}{
					"Sink[0].db.t": float64(77),
				},
			},
			want: &JobLiveMetrics{WriteTotal: f64(7), TableCount: intPtr(1)},
		},
		{
			name:   "Source 与 Sink 同表去重 archive_ 前缀忽略",
			status: JobStatusRunning,
			metrics: map[string]interface{}{
				"TableSourceReceivedCount": map[string]interface{}{
					"Source[0].db.archive_orders": float64(1),
				},
				"TableSinkCommittedCount": map[string]interface{}{
					"Sink[0].db.Orders": float64(1),
				},
			},
			want: &JobLiveMetrics{ReadTotal: f64(1), WriteTotal: f64(1), TableCount: intPtr(1)},
		},
		{
			name:   "非运行中不返回 qps 但保留累计",
			status: JobStatusSuccess,
			metrics: map[string]interface{}{
				"SourceReceivedCount": float64(10),
				"SinkWriteCount":      float64(8),
				"SourceReceivedQPS":   float64(3),
				"SinkWriteQPS":        float64(2),
			},
			want: &JobLiveMetrics{ReadTotal: f64(10), WriteTotal: f64(8)},
		},
		{
			name:    "空指标返回 nil",
			status:  JobStatusRunning,
			metrics: map[string]interface{}{},
			want:    nil,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			job := &JobInstance{
				Status: tc.status,
				ResultPreview: map[string]interface{}{
					"metrics": tc.metrics,
				},
			}
			got := buildJobLiveMetrics(job)
			if tc.want == nil {
				if got != nil {
					t.Fatalf("live = %+v, want nil", got)
				}
				return
			}
			if got == nil {
				t.Fatal("live = nil, want non-nil")
			}
			check := func(name string, got, want *float64) {
				t.Helper()
				if want == nil {
					if got != nil {
						t.Fatalf("%s = %v, want nil", name, *got)
					}
					return
				}
				if got == nil || *got != *want {
					t.Fatalf("%s = %v, want %v", name, got, *want)
				}
			}
			check("read_total", got.ReadTotal, tc.want.ReadTotal)
			check("write_total", got.WriteTotal, tc.want.WriteTotal)
			check("read_qps", got.ReadQPS, tc.want.ReadQPS)
			check("write_qps", got.WriteQPS, tc.want.WriteQPS)
			if tc.want.TableCount == nil {
				if got.TableCount != nil {
					t.Fatalf("table_count = %d, want nil", *got.TableCount)
				}
			} else if got.TableCount == nil || *got.TableCount != *tc.want.TableCount {
				t.Fatalf("table_count = %v, want %d", got.TableCount, *tc.want.TableCount)
			}
		})
	}

	t.Run("单链路别名与兜底 key 在列表摘要中收敛为 1 张表", func(t *testing.T) {
		job := &JobInstance{
			Status: JobStatusRunning,
			ResultPreview: map[string]interface{}{
				"job_dag": map[string]interface{}{
					"vertexInfoMap": []interface{}{
						map[string]interface{}{"vertexId": 1, "type": "source", "tablePaths": []interface{}{"wcan-common-tbox1-r1p24"}},
						map[string]interface{}{"vertexId": 2, "type": "sink", "tablePaths": []interface{}{"ah1110.ods_wcan_common_tbox1_json"}},
					},
				},
				"metrics": map[string]interface{}{
					"SourceReceivedCount": float64(233132),
					"SinkWriteCount":      float64(233132),
					"TableSourceReceivedCount": map[string]interface{}{
						"Source[0].wcan-common-tbox1-r1p24": float64(0),
						"Optional[wcan-common-tbox1-r1p24]": float64(233132),
					},
					"TableSinkWriteCount": map[string]interface{}{
						"Sink[0].ah1110.ods_wcan_common_tbox1_json": float64(0),
						"default.default.default":                   float64(233132),
					},
				},
			},
		}
		got := buildJobLiveMetrics(job)
		if got == nil || got.TableCount == nil || *got.TableCount != 1 {
			t.Fatalf("single-link aliased job should report TableCount=1, got %+v", got)
		}
	})

	t.Run("动态多表作业即使静态 DAG 仅列 1 张表仍按实际多表计数", func(t *testing.T) {
		job := &JobInstance{
			Status: JobStatusRunning,
			ResultPreview: map[string]interface{}{
				"job_dag": map[string]interface{}{
					"vertexInfoMap": []interface{}{
						map[string]interface{}{"vertexId": 1, "type": "source", "tablePaths": []interface{}{"db.orders_1"}},
						map[string]interface{}{"vertexId": 2, "type": "sink", "tablePaths": []interface{}{"ods.orders_1"}},
					},
				},
				"metrics": map[string]interface{}{
					"TableSourceReceivedCount": map[string]interface{}{
						"Source[0].db.orders_1": float64(100),
						"Source[0].db.orders_2": float64(200),
					},
					"TableSinkWriteCount": map[string]interface{}{
						"Sink[0].ods.orders_1": float64(100),
						"Sink[0].ods.orders_2": float64(200),
					},
				},
			},
		}
		got := buildJobLiveMetrics(job)
		if got == nil || got.TableCount == nil || *got.TableCount != 2 {
			t.Fatalf("dynamic multi-table job should report TableCount=2, got %+v", got)
		}
	})
}

func TestListJobsActiveWindowFilter(t *testing.T) {
	service := newTestSyncService(t)
	ctx := context.Background()
	db := service.repo.db
	task := &Task{NodeType: TaskNodeTypeFile, Name: "windowed", ClusterID: 1, Mode: TaskModeStreaming, CreatedBy: 1}
	if err := db.Create(task).Error; err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 11, 17, 10, 0, 0, 0, time.UTC)
	at := func(h int) *time.Time { v := base.Add(time.Duration(h) * time.Hour); return &v }
	jobs := map[string]*JobInstance{
		"span": {TaskID: task.ID, RunType: RunTypeRun, Status: JobStatusSuccess, CreatedBy: 1,
			StartedAt: at(-1), FinishedAt: at(1)},
		"early": {TaskID: task.ID, RunType: RunTypeRun, Status: JobStatusSuccess, CreatedBy: 1,
			StartedAt: at(-5), FinishedAt: at(-4)},
		"late": {TaskID: task.ID, RunType: RunTypeRun, Status: JobStatusPending, CreatedBy: 1,
			StartedAt: at(5)},
		"running": {TaskID: task.ID, RunType: RunTypeRun, Status: JobStatusRunning, CreatedBy: 1,
			StartedAt: at(-48)},
		"pending": {TaskID: task.ID, RunType: RunTypeRun, Status: JobStatusPending, CreatedBy: 1},
	}
	for name, job := range jobs {
		if err := db.Create(job).Error; err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
	}
	idsOf := func(items []*JobInstance) map[uint]bool {
		out := make(map[uint]bool, len(items))
		for _, item := range items {
			out[item.ID] = true
		}
		return out
	}
	window := func(hFrom, hTo int) (*time.Time, *time.Time) {
		var from, to *time.Time
		if hFrom != math.MinInt {
			from = at(hFrom)
		}
		if hTo != math.MinInt {
			to = at(hTo)
		}
		return from, to
	}
	cases := []struct {
		name       string
		hFrom, hTo int
		want       []string
	}{
		{"window 10:00-14:00", 0, 4, []string{"span", "running", "pending"}},
		{"window before all runs", -100, -60, []string{"pending"}},
		{"window around running start", -49, -47, []string{"running", "pending"}},
		{"window after all runs", 50, 60, []string{"late", "running", "pending"}},
		{"only from bound", 0, math.MinInt, []string{"span", "late", "running", "pending"}},
		{"only to bound", math.MinInt, 0, []string{"span", "early", "running", "pending"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			from, to := window(tc.hFrom, tc.hTo)
			items, total, err := service.repo.ListJobInstances(ctx, &JobFilter{
				IncludeAll: true, TaskID: task.ID, ActiveFrom: from, ActiveTo: to, Size: 50,
			})
			if err != nil {
				t.Fatal(err)
			}
			if int(total) != len(tc.want) {
				t.Fatalf("total = %d, want %d (%v)", total, len(tc.want), idsOf(items))
			}
			got := idsOf(items)
			for _, name := range tc.want {
				if !got[jobs[name].ID] {
					t.Fatalf("missing %s in %v", name, got)
				}
			}
		})
	}
}

func TestListJobsEnvironmentFilterAndStatusCounts(t *testing.T) {
	service := newTestSyncService(t)
	ctx := context.Background()
	db := service.repo.db
	if err := db.AutoMigrate(&clusterapp.Cluster{}); err != nil {
		t.Fatalf("migrate clusters: %v", err)
	}
	clusters := []*clusterapp.Cluster{
		{Name: "c-prod", DeploymentMode: clusterapp.DeploymentModeHybrid, Environment: "prod"},
		{Name: "c-prod-alias", DeploymentMode: clusterapp.DeploymentModeHybrid, Environment: "Production"},
		{Name: "c-test", DeploymentMode: clusterapp.DeploymentModeHybrid, Environment: "test"},
		{Name: "c-dev", DeploymentMode: clusterapp.DeploymentModeHybrid, Environment: "dev"},
		{Name: "c-empty", DeploymentMode: clusterapp.DeploymentModeHybrid, Environment: ""},
		{Name: "c-empty-2", DeploymentMode: clusterapp.DeploymentModeHybrid, Environment: ""},
		{Name: "c-unknown", DeploymentMode: clusterapp.DeploymentModeHybrid, Environment: "staging"},
	}
	for _, c := range clusters {
		origEnv := c.Environment
		if err := db.WithContext(ctx).Create(c).Error; err != nil {
			t.Fatalf("create cluster %s: %v", c.Name, err)
		}
		if origEnv == "" {
			if err := db.WithContext(ctx).Model(c).UpdateColumn("environment", "").Error; err != nil {
				t.Fatalf("clear legacy cluster %s env: %v", c.Name, err)
			}
		}
	}
	task := &Task{NodeType: TaskNodeTypeFile, Name: "env-task", ClusterID: clusters[0].ID, Mode: TaskModeStreaming, CreatedBy: 1}
	if err := db.WithContext(ctx).Create(task).Error; err != nil {
		t.Fatalf("create task: %v", err)
	}
	jobs := []*JobInstance{
		{TaskID: task.ID, RunType: RunTypeRun, Status: JobStatusRunning, CreatedBy: 1, SubmitSpec: JSONMap{"cluster_id": clusters[0].ID, "mode": "streaming"}},
		{TaskID: task.ID, RunType: RunTypeRun, Status: JobStatusFailed, CreatedBy: 1, SubmitSpec: JSONMap{"cluster_id": clusters[1].ID, "mode": "streaming"}},
		{TaskID: task.ID, RunType: RunTypeRun, Status: JobStatusSuccess, CreatedBy: 1, SubmitSpec: JSONMap{"cluster_id": clusters[2].ID, "mode": "streaming"}},
		{TaskID: task.ID, RunType: RunTypeRun, Status: JobStatusFailed, CreatedBy: 1, SubmitSpec: JSONMap{"cluster_id": clusters[3].ID, "mode": "streaming"}},
		{TaskID: task.ID, RunType: RunTypeRun, Status: JobStatusRunning, CreatedBy: 1, SubmitSpec: JSONMap{"cluster_id": clusters[4].ID, "mode": "streaming"}},
		{TaskID: task.ID, RunType: RunTypeRun, Status: JobStatusCanceled, CreatedBy: 1, SubmitSpec: JSONMap{"cluster_id": clusters[5].ID, "mode": "streaming"}},
		{TaskID: task.ID, RunType: RunTypeRun, Status: JobStatusSuccess, CreatedBy: 1, SubmitSpec: JSONMap{"cluster_id": clusters[6].ID, "mode": "streaming"}},
	}
	for _, job := range jobs {
		if err := db.WithContext(ctx).Create(job).Error; err != nil {
			t.Fatalf("create job: %v", err)
		}
	}

	admin := executionapp.Actor{UserID: 1, IsAdmin: true}
	cases := []struct {
		name       string
		filter     JobFilter
		wantTotal  int64
		wantCounts map[string]int64
	}{
		{
			name:       "prod includes alias",
			filter:     JobFilter{Environment: "prod"},
			wantTotal:  2,
			wantCounts: map[string]int64{JobStatusGroupRunning: 1, JobStatusGroupFailed: 1, JobStatusGroupFinished: 0, JobStatusGroupCanceled: 0},
		},
		{
			name:       "test",
			filter:     JobFilter{Environment: "test"},
			wantTotal:  1,
			wantCounts: map[string]int64{JobStatusGroupFinished: 1, JobStatusGroupRunning: 0, JobStatusGroupFailed: 0},
		},
		{
			name:       "dev",
			filter:     JobFilter{Environment: "dev"},
			wantTotal:  1,
			wantCounts: map[string]int64{JobStatusGroupFailed: 1, JobStatusGroupRunning: 0},
		},
		{
			name:       "unset matches empty and null only",
			filter:     JobFilter{Environment: "unset"},
			wantTotal:  2,
			wantCounts: map[string]int64{JobStatusGroupRunning: 1, JobStatusGroupCanceled: 1, JobStatusGroupFinished: 0},
		},
		{
			name:       "cluster_id matching env",
			filter:     JobFilter{Environment: "prod", ClusterID: clusters[0].ID},
			wantTotal:  1,
			wantCounts: map[string]int64{JobStatusGroupRunning: 1, JobStatusGroupFailed: 0},
		},
		{
			name:       "cluster_id mismatching env returns empty and zero counts",
			filter:     JobFilter{Environment: "prod", ClusterID: clusters[2].ID},
			wantTotal:  0,
			wantCounts: map[string]int64{JobStatusGroupRunning: 0, JobStatusGroupFailed: 0, JobStatusGroupPending: 0, JobStatusGroupStopping: 0, JobStatusGroupCanceled: 0, JobStatusGroupFinished: 0},
		},
		{
			name:       "status filter keeps status counts scoped to env",
			filter:     JobFilter{Environment: "prod", Statuses: []JobStatus{JobStatusRunning}},
			wantTotal:  1,
			wantCounts: map[string]int64{JobStatusGroupRunning: 1, JobStatusGroupFailed: 1},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			filter := tc.filter
			data, err := service.ListJobsWithOptions(ctx, admin, &filter, JobListOptions{WithCounts: true})
			if err != nil {
				t.Fatalf("ListJobsWithOptions: %v", err)
			}
			if data.Total != tc.wantTotal {
				t.Fatalf("total = %d, want %d", data.Total, tc.wantTotal)
			}
			for group, want := range tc.wantCounts {
				if data.StatusCounts[group] != want {
					t.Fatalf("status_counts[%s] = %d, want %d (%+v)", group, data.StatusCounts[group], want, data.StatusCounts)
				}
			}
			if tc.filter.Environment != "" {
				wantEnv := tc.filter.Environment
				if wantEnv == "unset" {
					wantEnv = ""
				}
				for _, item := range data.Items {
					if item.ClusterEnvironment != wantEnv {
						t.Fatalf("job %d cluster_environment = %q, want %q", item.ID, item.ClusterEnvironment, wantEnv)
					}
				}
			}
		})
	}

	direct, directTotal, err := service.ListJobs(ctx, &JobFilter{IncludeAll: true, Environment: "prod", Size: 20})
	if err != nil || directTotal != 2 || len(direct) != 2 {
		t.Fatalf("direct ListJobs(env=prod) = (len=%d, total=%d, err=%v), want 2", len(direct), directTotal, err)
	}
	directEmpty, directEmptyTotal, err := service.ListJobs(ctx, &JobFilter{IncludeAll: true, Environment: "prod", ClusterID: clusters[2].ID, Size: 20})
	if err != nil || directEmptyTotal != 0 || len(directEmpty) != 0 {
		t.Fatalf("direct ListJobs mismatch = (len=%d, total=%d, err=%v), want 0", len(directEmpty), directEmptyTotal, err)
	}

	gin.SetMode(gin.TestMode)
	handler := NewHandler(service)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		auth.SetUserToContext(c, &auth.User{ID: 1, Username: "admin", IsActive: true, IsAdmin: true})
		c.Next()
	})
	router.GET("/api/v1/sync/jobs", handler.ListJobs)

	for _, bad := range []string{"staging", "all", "invalid"} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/sync/jobs?environment="+bad, nil)
		resp := httptest.NewRecorder()
		router.ServeHTTP(resp, req)
		if resp.Code != http.StatusBadRequest {
			t.Fatalf("environment=%s status = %d, want 400: %s", bad, resp.Code, resp.Body.String())
		}
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/sync/jobs?environment=unset&with_counts=1", nil)
	resp := httptest.NewRecorder()
	router.ServeHTTP(resp, req)
	if resp.Code != http.StatusOK {
		t.Fatalf("environment=unset status = %d: %s", resp.Code, resp.Body.String())
	}
	var apiResp struct {
		Data JobListData `json:"data"`
	}
	if err := json.Unmarshal(resp.Body.Bytes(), &apiResp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if apiResp.Data.Total != 2 || apiResp.Data.StatusCounts[JobStatusGroupRunning] != 1 || apiResp.Data.StatusCounts[JobStatusGroupCanceled] != 1 {
		t.Fatalf("unexpected unset API response: %+v", apiResp.Data)
	}

	t.Run("unset matches SQL NULL in legacy nullable clusters table", func(t *testing.T) {
		legacySvc := newTestSyncService(t)
		legacyDB := legacySvc.repo.db
		if err := legacyDB.WithContext(ctx).Exec("CREATE TABLE clusters (id INTEGER PRIMARY KEY, name VARCHAR(100), environment VARCHAR(32))").Error; err != nil {
			t.Fatalf("create legacy clusters table: %v", err)
		}
		if err := legacyDB.WithContext(ctx).Exec("INSERT INTO clusters (id, name, environment) VALUES (1, 'c-null', NULL), (2, 'c-empty', ''), (3, 'c-prod', 'prod')").Error; err != nil {
			t.Fatalf("insert legacy clusters: %v", err)
		}
		var rows []struct {
			ID uint
		}
		if err := legacyDB.WithContext(ctx).Raw("SELECT id FROM clusters ORDER BY id").Scan(&rows).Error; err != nil || len(rows) != 3 {
			t.Fatalf("query legacy clusters: %v len=%d", err, len(rows))
		}
		for _, r := range []struct {
			cid    uint
			status JobStatus
		}{
			{rows[0].ID, JobStatusRunning},
			{rows[1].ID, JobStatusCanceled},
			{rows[2].ID, JobStatusFailed},
		} {
			if err := legacyDB.WithContext(ctx).Create(&JobInstance{
				RunType: RunTypeRun, Status: r.status, CreatedBy: 1,
				SubmitSpec: JSONMap{"cluster_id": r.cid, "mode": "streaming"},
			}).Error; err != nil {
				t.Fatalf("create legacy job: %v", err)
			}
		}
		got, err := legacySvc.ListJobsWithOptions(ctx, admin, &JobFilter{Environment: "unset"}, JobListOptions{WithCounts: true})
		if err != nil {
			t.Fatalf("legacy unset list: %v", err)
		}
		if got.Total != 2 || got.StatusCounts[JobStatusGroupRunning] != 1 || got.StatusCounts[JobStatusGroupCanceled] != 1 || got.StatusCounts[JobStatusGroupFailed] != 0 {
			t.Fatalf("unexpected legacy unset result: total=%d counts=%+v", got.Total, got.StatusCounts)
		}
	})
}
