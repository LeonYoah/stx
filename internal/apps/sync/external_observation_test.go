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
	"testing"
	"time"

	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/config"
)

func TestExternalSameSecondEventHistory(t *testing.T) {
	withEventConfig(t, "secret-a", "http://stx")
	ctx := context.Background()
	for _, tc := range []struct {
		name                            string
		start                           int64
		close, done, pending, scheduled int64
		unknown                         bool
	}{
		{"20-21", 1798601580000, 444, 451, 521, 522, false},
		{"12-13", 1798601116000, 167, 178, 386, 389, false},
		{"18-19", 1798601504000, 137, 146, 257, 260, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := newEventTestService(t, "3.1.0")
			auth := enableChannel(t, s, 5)
			start := time.UnixMilli(tc.start).UTC()
			first := runItem("880", start.Add(-10*time.Second), "SAVEPOINT_DONE", "10")
			first.FinishedTime = start.Format(time.RFC3339)
			if tc.unknown {
				first = runItem("880", start.Add(-16*time.Second), "RUNNING", "10")
			}
			second := runItem("880", start, "CANCELED", "20")
			if tc.unknown {
				second.FinishedTime = start.Format(time.RFC3339)
			}
			for range 2 {
				observeRuns(t, s, 5, first)
			}
			old := externalJobsOf(t, s)[0]
			send := func(ms int64, kind, status string) {
				t.Helper()
				body := fmt.Sprintf(`[{"jobId":"880","eventType":%q,"createdTime":%d,"jobStatus":%q}]`, kind, tc.start+ms, status)
				if _, err := s.IngestEngineEvents(ctx, 5, auth, []byte(body)); err != nil {
					t.Fatal(err)
				}
			}
			send(tc.close, "LIFECYCLE_READER_CLOSE", "")
			send(tc.scheduled, "JOB_STATUS", "SCHEDULED")
			for range 2 {
				observeRuns(t, s, 5, second)
			}
			old = loadJob(t, s, old.ID)
			if old.ExternalNextID == nil {
				t.Fatal("missing next run")
			}
			next := *old.ExternalNextID
			check := func(ids ...uint) {
				t.Helper()
				var rows []EngineEvent
				if err := s.repo.db.Order("event_time_ms").Find(&rows).Error; err != nil {
					t.Fatal(err)
				}
				if len(rows) != len(ids) {
					t.Fatalf("got %d events, want %d", len(rows), len(ids))
				}
				for i, row := range rows {
					var got uint
					if row.JobInstanceID != nil {
						got = *row.JobInstanceID
					}
					if got != ids[i] {
						t.Fatalf("%s %s at %d belongs to %d, want %d", row.EventType, row.JobStatus, row.EventTimeMs, got, ids[i])
					}
				}
			}
			check(0, 0)
			send(tc.pending, "JOB_STATUS", "PENDING")
			check(0, next, next)
			send(tc.done, "JOB_STATUS", "SAVEPOINT_DONE")
			send(tc.close, "LIFECYCLE_READER_CLOSE", "")
			send(tc.done, "JOB_STATUS", "SAVEPOINT_DONE")
			send(tc.pending, "JOB_STATUS", "PENDING")
			expected := []uint{old.ID, old.ID, next, next}
			if tc.unknown {
				send(467, "JOB_STATUS", "CANCELED")
				send(460, "LIFECYCLE_READER_CLOSE", "")
				expected = append(expected, next, next)
				if old.Status != JobStatusEndedUnknown || old.FinishedAt != nil {
					t.Fatal("inferred a status for missing history")
				}
			}
			check(expected...)
			if err := s.repo.db.Model(&EngineEvent{}).Where("cluster_id = ?", 5).UpdateColumn("job_instance_id", next).Error; err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err := s.repairExternalEventHistory(ctx); err != nil {
					t.Fatal(err)
				}
				check(expected...)
			}
			send(tc.pending+1, "JOB_STATUS", "PENDING")
			check(make([]uint, len(expected)+1)...)
		})
	}
}

func TestExternalCDCReplay(t *testing.T) {
	withEventConfig(t, "secret-a", "http://stx")
	ctx := context.Background()
	s, _ := newEventTestService(t, "3.1.0")
	auth := enableChannel(t, s, 5)
	now := time.Now().UTC().Truncate(time.Minute).Add(-10 * time.Second)
	item := runItem("9001", now.Add(-time.Hour), "RUNNING", "1")
	observeRuns(t, s, 5, item)
	job := externalJobsOf(t, s)[0]
	if err := s.repo.db.Model(&JobInstance{}).Where("id = ?", job.ID).UpdateColumn("last_synced_at", now.Add(-2*time.Minute)).Error; err != nil {
		t.Fatal(err)
	}
	send := func(want int, at time.Time, delay int) {
		t.Helper()
		body := fmt.Sprintf(`[{"jobId":"9001","eventType":"READER_MESSAGE_DELAYED","createdTime":%d,"delayTime":%d}]`, at.UnixMilli(), delay)
		result, err := s.IngestEngineEvents(ctx, 5, auth, []byte(body))
		if err != nil || result.Accepted != want {
			t.Fatalf("ingest: %+v %v", result, err)
		}
	}
	send(1, now, 481)
	send(1, now.Add(-time.Second), 700)
	send(0, now, 481)
	if s.jobCDCDelay(job.ID) != nil {
		t.Fatal("sample not confirmed yet")
	}
	for range 2 {
		if _, err := s.applyEngineJobInfoUpdate(ctx, loadJob(t, s, job.ID), engineListItemToInfo(item)); err != nil {
			t.Fatal(err)
		}
		send(0, now, 481)
	}
	if got := s.jobCDCDelay(job.ID); got == nil || got.LatestMs != 481 || got.MaxMs != 700 || len(s.cdcAlerts.samples[job.ID]) != 2 {
		t.Fatalf("replayed delay %+v samples %v", got, s.cdcAlerts.samples[job.ID])
	}
	var rows []EngineEvent
	if err := s.repo.db.Find(&rows).Error; err != nil || len(rows) != 1 || rows[0].JobInstanceID == nil || *rows[0].JobInstanceID != job.ID || int64Field(rows[0].Payload, "delay_ms") != 700 {
		t.Fatalf("cdc events: %+v %v", rows, err)
	}
}

func TestExternalDiscoverySchedulingRace(t *testing.T) {
	s, _ := runService(t)
	done := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case <-done:
				return
			default:
				s.externalDiscoveryDue(1, time.Now())
			}
		}
	}()
	defer func() { close(done); <-stopped }()
	for i := range 30 {
		observeRuns(t, s, 1, runItem(fmt.Sprint(i), time.Now(), "RUNNING", "1"))
	}
}

func TestExternalMissingStartAndPendingRefresh(t *testing.T) {
	ctx := context.Background()
	s, _ := runService(t)
	c := &stubEngineClient{}
	s.SetEngineClient(c)
	start := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	item := runItem("9001", start, "RUNNING", "1")
	missing := *item
	missing.CreateTime = ""
	for range 2 {
		observeRuns(t, s, 1, &missing)
	}
	id := externalJobsOf(t, s)[0].ID
	initial := loadJob(t, s, id)
	if initial.StartedAt != nil || !initial.ExternalRunPending {
		t.Fatal("missing initial start")
	}
	c.info = engineListItemToInfo(item)
	observeRuns(t, s, 1, item)
	stale := loadJob(t, s, id)
	if stale.ExternalRunPending || runStart(stale) != start.Unix() {
		t.Fatalf("start not restored: %+v", stale)
	}
	conflict := runItem("9001", start, "SAVEPOINT_DONE", "2")
	c.info = engineListItemToInfo(runItem("9001", start, "RUNNING", "99"))
	observeRuns(t, s, 1, item, conflict)
	s.markJobWatched(id)
	if _, err := s.RefreshJobByID(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := s.reconcileClusterJobsLight(ctx, 1, []*JobInstance{loadJob(t, s, id)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.applyEngineJobInfoUpdate(ctx, stale, c.info); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CancelJob(ctx, id, false); !errors.Is(err, ErrJobStatusChanged) || c.stopCalls != 0 {
		t.Fatalf("pending stop: %v", err)
	}
	got := loadJob(t, s, id)
	if !got.ExternalRunPending || stringValue(mapValue(got.ResultPreview, "metrics"), "SinkWriteCount") != "1" {
		t.Fatalf("conflict wrote stale metrics: %+v", got)
	}
	c.info = engineListItemToInfo(item)
	observeRuns(t, s, 1, item)
	if _, err := s.applyEngineJobInfoUpdate(ctx, stale, engineListItemToInfo(conflict)); err != nil {
		t.Fatal(err)
	}
	got = loadJob(t, s, id)
	if got.ExternalRunPending || got.Status != JobStatusRunning || runStart(got) != start.Unix() {
		t.Fatalf("stale update after confirmation: %+v", got)
	}
}

type externalReadClient struct {
	stubEngineClient
	running, finished           []*EngineJobListItem
	listErr, detailErr          error
	overview                    *EngineCheckpointOverview
	history                     []*EngineCheckpointRecord
	lists, details, checkpoints int
}

func (c *externalReadClient) ListRunningJobs(context.Context, *EngineEndpoint) ([]*EngineJobListItem, error) {
	c.lists++
	return c.running, c.listErr
}
func (c *externalReadClient) ListFinishedJobs(context.Context, *EngineEndpoint, string) ([]*EngineJobListItem, error) {
	return c.finished, nil
}
func (c *externalReadClient) GetJobInfo(context.Context, *EngineEndpoint, string) (*EngineJobInfo, error) {
	c.details++
	return c.info, c.detailErr
}
func (c *externalReadClient) GetJobCheckpointOverview(context.Context, *EngineEndpoint, string) (*EngineCheckpointOverview, error) {
	c.checkpoints++
	return c.overview, nil
}
func (c *externalReadClient) GetJobCheckpointHistory(context.Context, *EngineEndpoint, string, *int, int, string) ([]*EngineCheckpointRecord, error) {
	return c.history, nil
}

func TestExternalMissingEngineRun(t *testing.T) {
	ctx := context.Background()
	s, _ := runService(t)
	c := &externalReadClient{}
	s.SetEngineClient(c)
	start := time.Now().UTC().Add(-time.Hour)
	item := runItem("9001", start, "RUNNING", "42")
	observeRuns(t, s, 1, item)
	id := externalJobsOf(t, s)[0].ID
	poll := func(want JobStatus) {
		t.Helper()
		job := loadJob(t, s, id)
		job.UpdatedAt = start
		if err := s.reconcileClusterPass(ctx, 1, []*JobInstance{job}, true); err != nil && c.listErr == nil && c.detailErr == nil {
			t.Fatal(err)
		}
		if got := loadJob(t, s, id); got.Status != want || got.FinishedAt != nil || stringValue(mapValue(got.ResultPreview, "metrics"), "SinkWriteCount") != "42" {
			t.Fatalf("orphan observation %+v", got)
		}
	}
	c.info = &EngineJobInfo{JobID: item.JobID}
	poll(JobStatusRunning)
	c.listErr = errors.New("network unavailable")
	poll(JobStatusRunning)
	c.listErr = nil
	poll(JobStatusRunning)
	c.detailErr = errors.New("detail unavailable")
	poll(JobStatusRunning)
	c.detailErr = nil
	poll(JobStatusRunning)
	c.info = nil
	poll(JobStatusRunning)
	c.info = &EngineJobInfo{JobID: item.JobID}
	poll(JobStatusRunning)
	c.running = []*EngineJobListItem{item}
	poll(JobStatusRunning)
	c.running = nil
	poll(JobStatusRunning)
	poll(JobStatusEndedUnknown)
}

func TestExternalSavepointOverrideAndFailingStop(t *testing.T) {
	for _, tc := range []struct {
		status  string
		stopErr error
		want    JobStatus
	}{
		{"FAILING", nil, JobStatusCancelling}, {"DOING_SAVEPOINT", nil, JobStatusCancelling}, {"DOING_SAVEPOINT", ErrEngineCallOutcomeUnknown, JobStatusCancelling}, {"DOING_SAVEPOINT", errors.New("refused"), JobStatusDoingSavepoint},
	} {
		t.Run(fmt.Sprint(tc.status, tc.stopErr), func(t *testing.T) {
			s, _ := runService(t)
			item := runItem("9001", time.Now().UTC().Add(-time.Hour), tc.status, "1")
			observeRuns(t, s, 1, item)
			id := externalJobsOf(t, s)[0].ID
			c := &stubEngineClient{info: engineListItemToInfo(item), stopErr: tc.stopErr}
			s.SetEngineClient(c)
			_, err := s.CancelJob(context.Background(), id, false)
			got := loadJob(t, s, id)
			if c.stopCalls != 1 || got.Status != tc.want || (tc.want == JobStatusDoingSavepoint) != (err != nil) || got.FinishedAt != nil {
				t.Fatalf("calls=%d status=%s err=%v", c.stopCalls, got.Status, err)
			}
		})
	}
}

func TestExternalHistoricalFailureSummary(t *testing.T) {
	ctx := context.Background()
	s, _ := runService(t)
	now := time.Now().UTC()
	first := runItem("9001", now.Add(-20*time.Hour), "FAILED", "5")
	next := runItem("9001", now.Add(-time.Hour), "RUNNING", "1")
	observeRuns(t, s, 1, first)
	old := externalJobsOf(t, s)[0]
	for range 2 {
		observeRuns(t, s, 1, first, next)
	}
	actor := executionapp.Actor{UserID: 1, IsAdmin: true}
	summary, err := s.GetHomeJobSummary(ctx, actor, 1, now)
	if err != nil || summary.Failed24h != 1 || summary.Running != 1 {
		t.Fatalf("home summary: %+v %v", summary, err)
	}
	marks, err := s.JobAnnotationsBetween(ctx, actor, 1, now.Add(-24*time.Hour), now)
	if err != nil || len(marks) != 1 || marks[0].JobID != old.ID {
		t.Fatalf("annotations: %+v %v", marks, err)
	}
	count, err := s.repo.CountJobInstances(ctx, &JobFilter{IncludeAll: true, Statuses: []JobStatus{JobStatusFailed}})
	if err != nil || count != 0 {
		t.Fatalf("current failures=%d err=%v", count, err)
	}
}

func TestExternalCheckpointAndCollection(t *testing.T) {
	ctx := context.Background()
	s, _ := runService(t)
	start := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	cp := &EngineCheckpoint{TriggerTimestamp: start.Add(time.Second).UnixMilli(), CompletedTimestamp: start.Add(2 * time.Second).UnixMilli(), DurationMillis: 1000}
	c := &externalReadClient{overview: &EngineCheckpointOverview{Pipelines: []*EngineCheckpointPipeline{{Counts: map[string]int64{"FAILED": 3}, LatestSavepoint: cp, LatestCompleted: cp}}}, history: []*EngineCheckpointRecord{{Checkpoint: cp}}}
	s.SetEngineClient(c)
	first := runItem("9001", start, "SAVEPOINT_DONE", "42")
	observeRuns(t, s, 1, first)
	id := externalJobsOf(t, s)[0].ID
	c.info = engineListItemToInfo(first)
	check := func(id uint, want bool) {
		t.Helper()
		result, err := s.GetJobCheckpointSnapshot(ctx, id, nil, 20, "")
		if err != nil || result.Available != want || want != (len(result.History) > 0) || want != (result.Overview != nil) || (!want && result.EmptyReason != "checkpoint_run_unavailable") {
			t.Fatalf("checkpoint: %+v %v", result, err)
		}
	}
	check(id, true)
	cp.TriggerTimestamp = start.Add(-time.Minute).UnixMilli()
	check(id, false)
	cp.TriggerTimestamp = start.Add(time.Second).UnixMilli()
	next := runItem("9001", start.Add(5*time.Minute), "RUNNING", "1")
	c.info = engineListItemToInfo(next)
	check(id, false)
	for range 2 {
		observeRuns(t, s, 1, first, next)
	}
	check(id, false)
	check(*loadJob(t, s, id).ExternalNextID, false)
	was := config.Config.Observability.Enabled
	config.Config.Observability.Enabled = true
	t.Cleanup(func() { config.Config.Observability.Enabled = was })
	second := runItem("9002", start, "RUNNING", "1")
	third := runItem("9003", start, "RUNNING", "1")
	observeRuns(t, s, 1, second, third)
	c.running = []*EngineJobListItem{next, second, runItem("9003", start.Add(time.Minute), "RUNNING", "2")}
	c.lists, c.details, c.checkpoints = 0, 0, 0
	s.collectJobObservabilityMetrics(ctx)
	if c.lists != 1 || c.details != 0 || c.checkpoints != 2 {
		t.Fatalf("collector requests lists=%d details=%d checkpoints=%d", c.lists, c.details, c.checkpoints)
	}
	exp := newJobPrometheusExporter()
	var batch []jobObservation
	for _, job := range externalJobsOf(t, s) {
		if job.EngineJobID != "9001" {
			batch = append(batch, jobObservation{job: loadJob(t, s, job.ID), overview: c.overview})
		}
	}
	s.publishExternalMetrics(ctx, 1, batch, exp)
	if len(exp.lastVals) != 1 {
		t.Fatalf("checkpoint counters after restart: %v", exp.lastVals)
	}
}

func TestExternalConflictProbeLimit(t *testing.T) {
	s, _ := runService(t)
	c := &externalReadClient{}
	s.SetEngineClient(c)
	var items []*EngineJobListItem
	for i := range reconcileDetailWorkerLimit + 1 {
		items = append(items, &EngineJobListItem{JobID: fmt.Sprint(1000 + i), JobStatus: "RUNNING"})
	}
	for range 2 {
		observeRuns(t, s, 1, items...)
	}
	target := runItem(items[len(items)-1].JobID, time.Now().UTC().Add(-time.Hour), "RUNNING", "2")
	items[len(items)-1] = target
	c.info = engineListItemToInfo(target)
	for range 2 {
		c.details = 0
		observeRuns(t, s, 1, items...)
		if c.details > reconcileDetailWorkerLimit {
			t.Fatalf("unbounded probes: %d", c.details)
		}
	}
	var job JobInstance
	if err := s.repo.db.Where("engine_job_id = ?", target.JobID).Take(&job).Error; err != nil || job.ExternalRunPending || job.StartedAt == nil {
		t.Fatalf("blocked behind other unresolved jobs: %+v %v", job, err)
	}
}
