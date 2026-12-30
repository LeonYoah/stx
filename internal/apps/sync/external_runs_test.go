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
	"errors"
	"fmt"
	stdsync "sync"
	"testing"
	"time"

	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/testutil/dbtest"
)

func runItem(id string, start time.Time, status, rows string) *EngineJobListItem {
	item := &EngineJobListItem{JobID: id, JobStatus: status, CreateTime: start.Format(time.RFC3339), Metrics: map[string]any{"SinkWriteCount": rows}}
	if isFinalEngineJobStatus(status) {
		item.FinishedTime = start.Add(time.Minute).Format(time.RFC3339)
	}
	return item
}

func runService(t *testing.T) (*Service, *discoveryEngineClient) {
	t.Helper()
	s, c := newDiscoveryTestService(t)
	if err := s.repo.db.AutoMigrate(&EngineEvent{}, &EngineEventChannel{}); err != nil {
		t.Fatal(err)
	}
	return s, c
}

func observeRuns(t *testing.T, s *Service, cluster uint, items ...*EngineJobListItem) {
	t.Helper()
	var active, ended []*EngineJobListItem
	for _, item := range items {
		if isFinalEngineJobStatus(item.JobStatus) {
			ended = append(ended, item)
		} else {
			active = append(active, item)
		}
	}
	if err := s.discoverExternalJobs(context.Background(), cluster, &EngineEndpoint{BaseURL: "http://cluster-a"}, active, ended); err != nil {
		t.Fatal(err)
	}
}

func TestExternalRunHistoryAndScope(t *testing.T) {
	ctx := context.Background()
	s, c := runService(t)
	start := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	first := runItem("9001", start, "SAVEPOINT_DONE", "111")
	second := runItem("9001", start.Add(5*time.Minute), "RUNNING", "222")
	observeRuns(t, s, 1, first)
	old := externalJobsOf(t, s)[0]
	observeRuns(t, s, 1, first, second)
	if !loadJob(t, s, old.ID).ExternalRunPending || len(externalJobsOf(t, s)) != 1 {
		t.Fatal("must confirm before splitting")
	}
	var wg stdsync.WaitGroup
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.discoverExternalJobs(ctx, 1, nil, []*EngineJobListItem{second}, []*EngineJobListItem{first}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if n := c.callsFor("http://cluster-a", "info:"); n != 0 {
		t.Fatalf("unexpected detail calls: %d", n)
	}
	latest := externalJobsOf(t, s)[0]
	if latest.ID == old.ID || latest.Status != JobStatusRunning || latest.TaskID != 0 || latest.CreatedBy != 0 || latest.RecoveredFromInstanceID != nil {
		t.Fatalf("unexpected new run %+v", latest)
	}
	other := runItem("9001", start, "FINISHED", "4")
	ck := runItem("9002", start, "FINISHED", "3")
	observeRuns(t, s, 2, other)
	observeRuns(t, s, 1, first, second, ck)
	actor := executionapp.Actor{UserID: 9}
	detail, err := s.GetJobForActor(ctx, actor, old.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.ExternalRuns) != 2 || detail.ExternalRuns[0].ID != latest.ID || detail.ExternalRuns[1].ID != old.ID || detail.CanStop || detail.CanRecover || detail.Status != JobStatusSavepointDone || stringValue(mapValue(detail.ResultPreview, "metrics"), "SinkWriteCount") != "111" {
		t.Fatalf("history or permissions wrong: %+v", detail)
	}
	for _, sortKey := range []string{"started_at", "write_total"} {
		data, err := s.ListJobsWithOptions(ctx, actor, &JobFilter{Page: 2, Size: 1, Sort: sortKey}, JobListOptions{WithCounts: true})
		if err != nil {
			t.Fatal(err)
		}
		if data.Total != 3 || len(data.Items) != 1 || data.StatusCounts[JobStatusGroupFinished] != 2 || data.StatusCounts[JobStatusGroupRunning] != 1 {
			t.Fatalf("wrong page: %+v", data)
		}
	}
	if n, err := s.repo.CountJobInstances(ctx, &JobFilter{IncludeAll: true, Statuses: []JobStatus{JobStatusSavepointDone}}); err != nil || n != 0 {
		t.Fatalf("old status surfaced in filters %d %v", n, err)
	}
	if _, err := s.CancelJobForActor(ctx, actor, latest.ID, false); !errors.Is(err, ErrTaskPermissionDenied) {
		t.Fatalf("unprivileged stop: %v", err)
	}
	if _, err := s.CancelJob(ctx, old.ID, false); !errors.Is(err, ErrJobAlreadyFinished) {
		t.Fatalf("historical stop: %v", err)
	}
	if _, err := s.ForceStopJob(ctx, latest.ID); !errors.Is(err, ErrJobStatusChanged) {
		t.Fatalf("mismatched stop: %v", err)
	}
}

func TestExternalRunPollGap(t *testing.T) {
	for _, withEnd := range []bool{true, false} {
		t.Run(fmt.Sprint(withEnd), func(t *testing.T) {
			ctx := context.Background()
			s, c := runService(t)
			start := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
			first := runItem("id", start, "RUNNING", "1")
			second := runItem("id", start.Add(time.Minute*3), "RUNNING", "2")
			observeRuns(t, s, 1, first)
			old := externalJobsOf(t, s)[0]
			c.runningItems = []*EngineJobListItem{second}
			if withEnd {
				c.finishedItems = []*EngineJobListItem{runItem("id", start, "FAILED", "5")}
			}
			for range 2 {
				if err := s.reconcileClusterPass(ctx, 1, []*JobInstance{loadJob(t, s, old.ID)}, true); err != nil {
					t.Fatal(err)
				}
				c.finishedItems = nil
			}
			got := loadJob(t, s, old.ID)
			latest := externalJobsOf(t, s)[0]
			if latest.ID == old.ID || latest.Status != JobStatusRunning || got.ExternalNextID == nil || *got.ExternalNextID != latest.ID {
				t.Fatalf("missing split: %+v", got)
			}
			status, rows := JobStatusEndedUnknown, "1"
			if withEnd {
				status, rows = JobStatusFailed, "5"
			}
			if got.Status != status || stringValue(mapValue(got.ResultPreview, "metrics"), "SinkWriteCount") != rows || (!withEnd && got.FinishedAt != nil) {
				t.Fatalf("old history overwritten: %+v", got)
			}
			if _, err := s.applyEngineJobInfoUpdate(ctx, latest, engineListItemToInfo(runItem("id", start, "FAILED", "7"))); err != nil {
				t.Fatal(err)
			}
			if loadJob(t, s, latest.ID).Status != JobStatusRunning {
				t.Fatal("late terminal crossed runs")
			}
		})
	}
}

func TestExternalRunConflictsAndStop(t *testing.T) {
	ctx := context.Background()
	s, _ := runService(t)
	start := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	first := runItem("id", start, "FINISHED", "1")
	s.SetEngineClient(&stubEngineClient{info: engineListItemToInfo(runItem("id", start, "RUNNING", "2"))})
	observeRuns(t, s, 1, first)
	old := externalJobsOf(t, s)[0]
	for _, ts := range []string{first.CreateTime, ""} {
		active := runItem("id", start, "RUNNING", "2")
		active.CreateTime = ts
		for range 2 {
			observeRuns(t, s, 1, active, first)
		}
		got := loadJob(t, s, old.ID)
		if got.Status != JobStatusSuccess || !got.ExternalRunPending || got.ExternalNextID != nil || stringValue(mapValue(got.ResultPreview, "metrics"), "SinkWriteCount") != "1" {
			t.Fatalf("ambiguous restart changed history %+v", got)
		}
	}
	forced := runItem("force", start, "CANCELED", "10")
	observeRuns(t, s, 1, forced)
	var job JobInstance
	if err := s.repo.db.Where("engine_job_id = ?", "force").First(&job).Error; err != nil {
		t.Fatal(err)
	}
	job.ResultPreview[forceStoppedAtKey] = time.Now().Format(time.RFC3339)
	if err := s.repo.UpdateJobInstance(ctx, &job); err != nil {
		t.Fatal(err)
	}
	active := runItem("force", start, "RUNNING", "11")
	for range 2 {
		observeRuns(t, s, 1, active)
	}
	actual := loadJob(t, s, job.ID)
	if actual.Status != JobStatusRunning || actual.FinishedAt != nil || actual.ExternalNextID != nil {
		t.Fatalf("force-stop outcome wrong: %+v", actual)
	}
	if isFinalEngineJobStatus("FAILING") {
		t.Fatal("FAILING must be transitional")
	}
	if _, err := s.applyEngineJobInfoUpdate(ctx, actual, engineListItemToInfo(runItem("force", start, "FAILING", "11"))); err != nil || actual.Status != JobStatusFailing || actual.FinishedAt != nil {
		t.Fatalf("failing: %+v %v", actual, err)
	}
	for _, overdue := range []bool{false, true} {
		deadline := time.Now().Add(time.Minute)
		if overdue {
			deadline = time.Now().Add(-time.Minute)
		}
		actual.Status = JobStatusCancelling
		actual.ResultPreview[cancelDeadlineKey] = deadline.Format(time.RFC3339)
		prepareEngineUpdate(ctx, actual, engineListItemToInfo(active), false)
		if (actual.Status == JobStatusRunning) != overdue {
			t.Fatalf("deadline %t: %s", overdue, actual.Status)
		}
	}
}

func TestExternalRunEventBoundaries(t *testing.T) {
	withEventConfig(t, "secret-a", "http://stx")
	ctx := context.Background()
	s, _ := newEventTestService(t, "3.0.0")
	auth := enableChannel(t, s, 5)
	start := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	first := runItem("880", start, "SAVEPOINT_DONE", "1")
	second := runItem("880", start.Add(3*time.Minute), "RUNNING", "2")
	observeRuns(t, s, 5, first)
	old := externalJobsOf(t, s)[0]
	observeRuns(t, s, 6, first)
	ingest := func(at time.Time) {
		t.Helper()
		body := fmt.Sprintf(`[{"jobId":"880","eventType":"JOB_STATUS","createdTime":%d,"jobStatus":"RUNNING"}]`, at.UnixMilli())
		if _, err := s.IngestEngineEvents(ctx, 5, auth, []byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	ingest(start.Add(4 * time.Minute))
	ingest(start.Add(2 * time.Minute))
	for range 2 {
		observeRuns(t, s, 5, first, second)
	}
	ingest(start.Add(10 * time.Second))
	ingest(start.Add(10 * time.Second))
	ingest(start.Add(4 * time.Minute))
	old = loadJob(t, s, old.ID)
	if old.ExternalNextID == nil {
		t.Fatal("no new run")
	}
	var events []EngineEvent
	if err := s.repo.db.Order("event_time_ms").Find(&events).Error; err != nil {
		t.Fatal(err)
	}
	if len(events) != 3 || events[0].JobInstanceID == nil || *events[0].JobInstanceID != old.ID || events[1].JobInstanceID != nil || events[2].JobInstanceID == nil || *events[2].JobInstanceID != *old.ExternalNextID {
		t.Fatalf("unexpected event assignments: %+v", events)
	}
}

func TestExternalRunLegacyUpgradeAndPlatformRecovery(t *testing.T) {
	ctx := context.Background()
	database, _ := dbtest.Open(t, dbtest.WithPrefix("external_legacy"))
	type legacyJob struct {
		ID            uint    `gorm:"primaryKey;autoIncrement"`
		TaskID        uint    `gorm:"not null"`
		TaskVersion   int     `gorm:"not null"`
		RunType       RunType `gorm:"size:20;not null"`
		EngineJobID   string  `gorm:"size:255"`
		ClusterID     uint
		Source        JobSource `gorm:"size:20;not null;default:'stx'"`
		Status        JobStatus `gorm:"size:20;default:pending"`
		StartedAt     *time.Time
		ResultPreview JSONMap `gorm:"type:json"`
	}
	table := JobInstance{}.TableName()
	if err := database.Table(table).AutoMigrate(&legacyJob{}); err != nil {
		t.Fatal(err)
	}
	start := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	for _, id := range []string{"known", "missing"} {
		legacy := legacyJob{ClusterID: 1, EngineJobID: id, Source: JobSourceExternal, RunType: RunTypeExternal, Status: JobStatusSavepointDone, StartedAt: &start}
		if id == "known" {
			legacy.ResultPreview = JSONMap{"create_time": start.Format(time.RFC3339), "job_status": "SAVEPOINT_DONE"}
		}
		if err := database.Table(table).Create(&legacy).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := database.AutoMigrate(&JobInstance{}, &JobTombstone{}, &JobTable{}, &EngineEvent{}); err != nil {
		t.Fatal(err)
	}
	s := NewService(NewRepository(database))
	platform := createClusterJob(t, s, 1, "owned")
	platform.Status = JobStatusSavepointDone
	if err := s.repo.UpdateJobInstance(ctx, platform); err != nil {
		t.Fatal(err)
	}
	recovered := createClusterJob(t, s, 1, "owned")
	recovered.RecoveredFromInstanceID = &platform.ID
	if err := s.repo.UpdateJobInstance(ctx, recovered); err != nil {
		t.Fatal(err)
	}
	restart := start.Add(5 * time.Minute)
	for range 3 {
		observeRuns(t, s, 1, runItem("known", restart, "RUNNING", "2"), runItem("missing", restart, "RUNNING", "2"), runItem("owned", restart, "RUNNING", "4"))
	}
	var jobs []JobInstance
	if err := database.Order("id ASC").Find(&jobs).Error; err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 5 || jobs[0].ExternalNextID == nil || *jobs[0].ExternalNextID != jobs[4].ID || jobs[4].EngineJobID != "known" || jobs[1].ExternalNextID != nil || !jobs[1].ExternalRunPending {
		t.Fatalf("upgrade changed unexpected jobs: %+v", jobs)
	}
	if _, err := s.GetJobForActor(ctx, executionapp.Actor{UserID: 97}, recovered.ID, false); !errors.Is(err, ErrJobInstanceNotFound) {
		t.Fatalf("platform job visible to stranger: %v", err)
	}
}

func TestExternalRunEngineVerification(t *testing.T) {
	ctx := context.Background()
	s, _ := runService(t)
	start := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	first := runItem("control", start, "RUNNING", "10")
	observeRuns(t, s, 1, first)
	old := externalJobsOf(t, s)[0]
	client := &stubEngineClient{info: engineListItemToInfo(first)}
	s.SetEngineClient(client)
	if _, err := s.ForceStopJob(ctx, old.ID); err != nil || client.stopCalls != 1 {
		t.Fatalf("force stop failed: %v", err)
	}
	for range 2 {
		observeRuns(t, s, 1, first)
	}
	if actual := loadJob(t, s, old.ID); actual.Status != JobStatusRunning || actual.ExternalRunPending || actual.FinishedAt != nil || stringValue(actual.ResultPreview, "finished_time") != "" {
		t.Fatalf("stale force-stop outcome: %+v", actual)
	}
	second := runItem("control", start.Add(5*time.Minute), "RUNNING", "99")
	client.info = engineListItemToInfo(second)
	if _, err := s.CancelJob(ctx, old.ID, true); !errors.Is(err, ErrJobStatusChanged) || client.stopCalls != 1 {
		t.Fatalf("wrong engine run stopped: %v", err)
	}
	second.CreateTime = ""
	for range 2 {
		observeRuns(t, s, 1, second)
	}
	latest := externalJobsOf(t, s)[0]
	if latest.ID == old.ID || latest.Status != JobStatusRunning || latest.ExternalRunPending {
		t.Fatalf("detail confirmation failed: %+v", latest)
	}
	if _, err := s.RefreshJobByID(ctx, old.ID); err != nil {
		t.Fatal(err)
	}
	if stringValue(mapValue(loadJob(t, s, old.ID).ResultPreview, "metrics"), "SinkWriteCount") != "10" {
		t.Fatal("fresh read overwrote old metrics")
	}
}
