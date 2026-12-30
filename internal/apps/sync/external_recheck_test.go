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
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/LeonYoah/stx/internal/config"
)

func TestExternalCheckpointSeaTunnel310(t *testing.T) {
	const history = `[
 {"pipelineId":1,"checkpoint":{"checkpointId":3,"checkpointType":"savepoint","status":"COMPLETED","triggerTimestamp":1798603362373,"completedTimestamp":1798603362374,"durationMillis":1,"stateSize":2}},
 {"pipelineId":1,"checkpoint":{"checkpointId":2,"checkpointType":"checkpoint","status":"COMPLETED","triggerTimestamp":1798603361497,"completedTimestamp":1798603361498,"durationMillis":1,"stateSize":3}},
 {"pipelineId":1,"checkpoint":{"checkpointId":1,"checkpointType":"checkpoint","status":"COMPLETED","triggerTimestamp":1798603356492,"completedTimestamp":1798603356493,"durationMillis":1,"stateSize":8}}]`
	const latest = `{"checkpointId":3,"checkpointType":"savepoint","status":"COMPLETED","triggerTimestamp":1798603362373,"completedTimestamp":1798603362374,"durationMillis":1,"stateSize":2}`
	const overview = `{"jobId":"1190504678581862401","generatedAt":1798603853598,"updatedAt":1798603362390,"pipelines":[{"pipelineId":1,"counts":{"triggered":3,"completed":3,"failed":0,"inProgress":0,"restored":0},"latestCompleted":` + latest + `,"latestFailed":%s,"latestSavepoint":` + latest + `,"inProgress":[],"history":` + history + `}]}`
	ctx := context.Background()
	was := config.Config.Observability.Enabled
	config.Config.Observability.Enabled = true
	t.Cleanup(func() { config.Config.Observability.Enabled = was })
	for _, status := range []string{"RUNNING", "SAVEPOINT_DONE"} {
		t.Run(status, func(t *testing.T) {
			s, _ := runService(t)
			c := &externalReadClient{}
			s.SetEngineClient(c)
			item := runItem("1190504678581862401", time.UnixMilli(1798603351000).UTC(), status, "1")
			if status == "SAVEPOINT_DONE" {
				item.FinishedTime = time.UnixMilli(1798603363000).UTC().Format(time.RFC3339)
				c.finished = []*EngineJobListItem{item}
			} else {
				c.running = []*EngineJobListItem{item}
			}
			c.info = engineListItemToInfo(item)
			for range 2 {
				observeRuns(t, s, 1, item)
			}
			jobs, total, err := s.ListJobs(ctx, &JobFilter{})
			if err != nil || total != 1 || len(jobs) != 1 || c.details != 0 || c.checkpoints != 0 {
				t.Fatalf("list %v %v calls %d/%d", total, err, c.details, c.checkpoints)
			}
			job := loadJob(t, s, jobs[0].ID)
			if err = json.Unmarshal([]byte(history), &c.history); err != nil {
				t.Fatal(err)
			}
			decode := func(raw string) {
				t.Helper()
				c.overview = nil
				if err := json.Unmarshal([]byte(raw), &c.overview); err != nil {
					t.Fatal(err)
				}
			}
			snapshot := func(ok bool) *CheckpointSnapshot {
				t.Helper()
				got, err := s.GetJobCheckpointSnapshot(ctx, job.ID, nil, 20, "")
				if err != nil || got.Available != ok || (!ok && (got.Overview != nil || len(got.History) != 0 || got.EmptyReason != "checkpoint_run_unavailable")) {
					t.Fatalf("snapshot %+v %v", got, err)
				}
				return got
			}
			decode(fmt.Sprintf(overview, "{}"))
			got := snapshot(true)
			pipe := got.Overview.Pipelines[0]
			if len(got.History) != 3 || len(pipe.History) != 3 || pipe.LatestFailed != nil || pipe.LatestSavepoint.CheckpointID != 3 || pipe.LatestCompleted.CheckpointID != 3 || pipe.Counts["completed"] != 3 {
				t.Fatalf("overview %+v history %+v", pipe, got.History)
			}
			checkMetrics := func(wantDuration bool) {
				t.Helper()
				exporter := newJobPrometheusExporter()
				obs := jobObservation{job: job, overview: got.Overview}
				if status == "RUNNING" {
					s.publishExternalMetrics(ctx, 1, []jobObservation{obs}, exporter)
				} else {
					obs.publish(exporter)
				}
				families, err := exporter.reg.Gather()
				if err != nil {
					t.Fatal(err)
				}
				var failed, duration bool
				for _, family := range families {
					switch family.GetName() {
					case "stx_job_checkpoint_duration_seconds":
						duration = true
						if family.Metric[0].Gauge.GetValue() != 0.001 {
							t.Fatalf("duration %v", family)
						}
					case "stx_job_checkpoint_failed_total":
						failed = true
						if family.Metric[0].Counter.GetValue() != 0 {
							t.Fatalf("failures %v", family)
						}
					}
				}
				if duration != wantDuration || !failed {
					t.Fatalf("duration=%v failures=%v", duration, failed)
				}
			}
			checkMetrics(true)
			c.lists, c.details, c.checkpoints = 0, 0, 0
			s.collectJobObservabilityMetrics(ctx)
			if c.details != 0 || (status == "RUNNING" && (c.checkpoints != 1 || c.lists != 1)) || (status != "RUNNING" && c.checkpoints != 0) {
				t.Fatalf("collector %d/%d/%d", c.lists, c.details, c.checkpoints)
			}
			decode(`{"pipelines":[{"pipelineId":1,"latestCompleted":{ },"latestFailed":{},"latestSavepoint":{}}]}`)
			got = snapshot(true)
			checkMetrics(false)
			for _, invalid := range []string{`{"checkpointId":1}`, `{"triggerTimestamp":0}`, `{"unknown":1}`, `{"triggerTimestamp":1798603350999}`, `{"completedTimestamp":1798603350999}`} {
				decode(fmt.Sprintf(overview, invalid))
				snapshot(false)
			}
			decode(fmt.Sprintf(overview, "{}"))
			c.history[0].Checkpoint.TriggerTimestamp = 1798603350999
			snapshot(false)
			if status == "SAVEPOINT_DONE" {
				c.history[0].Checkpoint.TriggerTimestamp = 1798603364000
				snapshot(false)
			}
		})
	}
}

func TestExternalRecheckWithoutDiscovery(t *testing.T) {
	ctx := context.Background()
	s, _ := runService(t)
	s.SetClusterDiscoveryProvider(staticDiscoveryProvider{})
	start := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	first := runItem("existing", start, "RUNNING", "1")
	observeRuns(t, s, 1, first)
	id := externalJobsOf(t, s)[0].ID
	c := &externalReadClient{}
	s.SetEngineClient(c)
	poll := func(item *EngineJobListItem) {
		t.Helper()
		jobs, err := s.listAllActiveJobInstances(ctx, 1)
		if err != nil || len(jobs) != 1 {
			t.Fatalf("recheck jobs=%v %v", jobs, err)
		}
		c.running = []*EngineJobListItem{item, runItem("not-enabled", start, "RUNNING", "1")}
		c.finished = []*EngineJobListItem{runItem("not-enabled-either", start, "FAILED", "1")}
		if err = s.reconcileClusterPass(ctx, 1, jobs, false); err != nil {
			t.Fatal(err)
		}
		if got := externalJobsOf(t, s); len(got) != 1 || got[0].EngineJobID != "existing" {
			t.Fatalf("unexpected discovery: %+v", got)
		}
	}
	poll(&EngineJobListItem{JobID: first.JobID, JobStatus: "RUNNING"})
	if !loadJob(t, s, id).ExternalRunPending {
		t.Fatal("missing time was not held")
	}
	c.info = engineListItemToInfo(first)
	poll(first)
	if loadJob(t, s, id).ExternalRunPending {
		t.Fatal("known job still pending")
	}
	for _, active := range []*EngineJobListItem{first, {JobID: first.JobID, JobStatus: "RUNNING"}} {
		if _, err := s.ForceStopJob(ctx, id); err != nil {
			t.Fatal(err)
		}
		poll(active)
		if !loadJob(t, s, id).ExternalRunPending {
			t.Fatal("force stop reverted before two confirmations")
		}
		poll(active)
		if job := loadJob(t, s, id); job.ExternalRunPending || job.Status != JobStatusRunning {
			t.Fatalf("unverified force stop %+v", job)
		}
	}
	second := runItem(first.JobID, start.Add(time.Minute), "RUNNING", "2")
	for range 2 {
		poll(second)
	}
	if job := loadJob(t, s, id); job.ExternalNextID == nil || job.Status != JobStatusEndedUnknown {
		t.Fatalf("same ID restart %+v", job)
	}
}

type externalProbeClient struct {
	externalReadClient
	byID map[string]*EngineJobInfo
}

func (c *externalProbeClient) GetJobInfo(_ context.Context, _ *EngineEndpoint, id string) (*EngineJobInfo, error) {
	c.details++
	return c.byID[id], nil
}

func TestExternalRoundRobinRestartConfirmation(t *testing.T) {
	s, _ := runService(t)
	c := &externalProbeClient{byID: map[string]*EngineJobInfo{}}
	s.SetEngineClient(c)
	start := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	var first, missing []*EngineJobListItem
	for i := range 2 * reconcileDetailWorkerLimit {
		id := fmt.Sprint(2000 + i)
		first = append(first, runItem(id, start, "RUNNING", "1"))
		missing = append(missing, &EngineJobListItem{JobID: id, JobStatus: "RUNNING"})
		c.byID[id] = engineListItemToInfo(runItem(id, start.Add(time.Minute), "RUNNING", "2"))
	}
	observeRuns(t, s, 1, first...)
	for round := range 4 {
		c.details = 0
		observeRuns(t, s, 1, missing...)
		if c.details != reconcileDetailWorkerLimit {
			t.Fatalf("round %d probes=%d", round, c.details)
		}
		var completed int64
		if err := s.repo.db.Model(&JobInstance{}).Where("external_next_id IS NOT NULL").Count(&completed).Error; err != nil || int(completed) != max(0, round-1)*reconcileDetailWorkerLimit {
			t.Fatalf("round %d confirmed %d %v", round, completed, err)
		}
	}
	for _, job := range externalJobsOf(t, s) {
		if job.ExternalRunPending || runStart(job) != start.Unix()+60 {
			t.Fatalf("starved %+v", job)
		}
	}
}

type externalStoppingClient struct {
	stubEngineClient
	entered chan struct{}
	resume  chan struct{}
}

func (c *externalStoppingClient) StopJob(ctx context.Context, _ *EngineEndpoint, _ string, _ bool) error {
	c.stopCalls++
	if c.stopCalls == 1 {
		close(c.entered)
		<-c.resume
	}
	return c.stopErr
}

func TestExternalStopDuringRefresh(t *testing.T) {
	ctx := context.Background()
	refused := errors.New("engine rejected stop")
	for _, tc := range []struct {
		name         string
		force, split bool
		stopErr      error
		want         JobStatus
	}{
		{"force", true, false, refused, JobStatusCanceled},
		{"cancel failure", false, false, refused, JobStatusRunning},
		{"cancel success", false, false, nil, JobStatusCancelling},
		{"cancel unknown", false, false, ErrEngineCallOutcomeUnknown, JobStatusCancelling},
		{"force across runs", true, true, refused, JobStatusEndedUnknown},
		{"cancel across runs", false, true, nil, JobStatusEndedUnknown},
		{"cancel failure across runs", false, true, refused, JobStatusEndedUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := runService(t)
			start := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
			first := runItem("external-stop", start, "RUNNING", "1")
			observeRuns(t, s, 1, first)
			id := externalJobsOf(t, s)[0].ID
			c := &externalStoppingClient{entered: make(chan struct{}), resume: make(chan struct{})}
			c.info = engineListItemToInfo(first)
			c.stopErr = tc.stopErr
			s.SetEngineClient(c)
			done := make(chan error, 1)
			go func() {
				if tc.force {
					_, err := s.ForceStopJob(ctx, id)
					done <- err
				} else {
					_, err := s.CancelJob(ctx, id, false)
					done <- err
				}
			}()
			select {
			case <-c.entered:
			case err := <-done:
				t.Fatalf("early stop %v", err)
			case <-time.After(10 * time.Second):
				t.Fatal("stop timeout")
			}
			if tc.split {
				for range 2 {
					observeRuns(t, s, 1, runItem(first.JobID, start.Add(time.Minute), "RUNNING", "4"))
				}
			} else {
				if _, err := s.applyEngineJobInfoUpdate(ctx, loadJob(t, s, id), engineListItemToInfo(runItem(first.JobID, start, "RUNNING", "3"))); err != nil {
					t.Fatal(err)
				}
			}
			close(c.resume)
			err := <-done
			got := loadJob(t, s, id)
			if got.Status != tc.want || c.stopCalls != 1 {
				t.Fatalf("stop=%+v calls=%d err=%v", got, c.stopCalls, err)
			}
			if tc.split {
				if !errors.Is(err, ErrJobStatusChanged) || got.ExternalNextID == nil || loadJob(t, s, *got.ExternalNextID).Status != JobStatusRunning {
					t.Fatalf("unprotected split: %+v %v", got, err)
				}
				return
			}
			if stringValue(mapValue(got.ResultPreview, "metrics"), "SinkWriteCount") != "3" {
				t.Fatalf("lost refreshed metrics %+v", got.ResultPreview)
			}
			if tc.force {
				if err != nil || !got.ExternalRunPending || !externalForceStopUnconfirmed(got) {
					t.Fatalf("force was not recorded: %+v %v", got, err)
				}
			} else if (tc.stopErr == refused) != errors.Is(err, refused) || (tc.stopErr != refused && err != nil) || (tc.stopErr == ErrEngineCallOutcomeUnknown && stringValue(got.ResultPreview, cancelOutcomeKey) != cancelOutcomeUnknown) {
				t.Fatalf("wrong cancel result %+v %v", got, err)
			}
		})
	}
}

func TestExternalCDCOutOfOrderAndBoundary(t *testing.T) {
	withEventConfig(t, "secret-a", "http://stx")
	ctx := context.Background()
	for _, tc := range []struct {
		name             string
		restart, overlap bool
		second           int
	}{
		{"ordinary", false, false, 0}, {"restart within minute", true, true, 15}, {"restart at minute", true, true, 0}, {"restart after gap", true, false, 15},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := newEventTestService(t, "3.1.0")
			auth := enableChannel(t, s, 5)
			base := time.Now().UTC().Truncate(time.Minute).Add(-time.Minute + time.Duration(tc.second)*time.Second)
			item := runItem("9001", base, "RUNNING", "9")
			var oldID uint
			if tc.restart {
				first := runItem("9001", base.Add(-time.Hour), "SAVEPOINT_DONE", "8")
				if tc.overlap {
					first.FinishedTime = base.Format(time.RFC3339)
				}
				observeRuns(t, s, 5, first)
				oldID = externalJobsOf(t, s)[0].ID
			}
			for range 2 {
				observeRuns(t, s, 5, item)
			}
			job := externalJobsOf(t, s)[0]
			send := func(at, delay int, status string) {
				t.Helper()
				kind := "READER_MESSAGE_DELAYED"
				if status != "" {
					kind = "JOB_STATUS"
				}
				body := fmt.Sprintf(`[{"jobId":"9001","eventType":%q,"createdTime":%d,"delayTime":%d,"jobStatus":%q}]`, kind, base.UnixMilli()+int64(at), delay, status)
				if _, err := s.IngestEngineEvents(ctx, 5, auth, []byte(body)); err != nil {
					t.Fatal(err)
				}
			}
			checkRows := func(id uint, want int64) {
				t.Helper()
				rows, total, err := s.repo.ListEngineEventsByJob(ctx, id, []string{EngineEventTypeMessageDelayed}, 1, 10)
				if err != nil || total != 1 || int64Field(rows[0].Payload, "delay_ms") != want || strings.HasPrefix(rows[0].DedupeKey, pendingDelayPrefix) {
					t.Fatalf("job %d delay rows %+v total=%d err=%v", id, rows, total, err)
				}
			}
			send(12000, 100, "")
			send(11000, 5000, "")
			send(11000, 5000, "")
			checkRows(job.ID, 5000)
			checkLive := func(want int, maximum int64) {
				t.Helper()
				v := s.jobCDCDelay(job.ID)
				if v == nil || v.LatestMs != 100 || v.MaxMs != maximum || len(s.cdcAlerts.samples[job.ID]) != want {
					t.Fatalf("delay %+v samples=%+v", v, s.cdcAlerts.samples[job.ID])
				}
			}
			checkLive(2, 5000)
			send(840, 6000, "")
			send(710, 8000, "")
			if tc.overlap {
				checkLive(2, 5000)
				send(444, 9900, "")
				send(451, 0, "SAVEPOINT_DONE")
				send(521, 0, "PENDING")
				checkRows(oldID, 9900)
			}
			checkLive(4, 8000)
			checkRows(job.ID, 8000)
			send(710, 8000, "")
			send(840, 6000, "")
			send(12000, 100, "")
			if err := s.repairExternalEventHistory(ctx); err != nil {
				t.Fatal(err)
			}
			checkLive(4, 8000)
			checkRows(job.ID, 8000)
			if tc.restart && !tc.overlap {
				staged := EngineEvent{
					ClusterID: 5, EngineJobID: item.JobID, JobInstanceID: &job.ID,
					EventType: EngineEventTypeMessageDelayed, EventTimeMs: base.UnixMilli() + 900,
					Payload: JSONMap{"delay_ms": 8800}, DedupeKey: pendingDelayPrefix + "before-upgrade", ReceivedAt: time.Now(),
				}
				if err := s.repo.db.Create(&staged).Error; err != nil {
					t.Fatal(err)
				}
				for range 2 {
					if err := s.repairExternalEventHistory(ctx); err != nil {
						t.Fatal(err)
					}
				}
				checkRows(job.ID, 8800)
				checkLive(5, 8800)
			}
			var pending int64
			if err := s.repo.db.Model(&EngineEvent{}).Where("event_type = ? AND job_instance_id IS NULL", EngineEventTypeMessageDelayed).Count(&pending).Error; err != nil || pending != 0 {
				t.Fatalf("unmerged %d %v", pending, err)
			}
		})
	}
}

func TestExternalMissingListTimeAcrossProbeRounds(t *testing.T) {
	s, _ := runService(t)
	c := &externalProbeClient{byID: map[string]*EngineJobInfo{}}
	s.SetEngineClient(c)
	start := time.Now().UTC().Add(-time.Minute).Truncate(time.Second)
	var missing []*EngineJobListItem
	for i := range 2 * reconcileDetailWorkerLimit {
		id := fmt.Sprint(3000 + i)
		missing = append(missing, &EngineJobListItem{JobID: id, JobStatus: "RUNNING"})
		if i != 0 {
			c.byID[id] = engineListItemToInfo(runItem(id, start, "RUNNING", "2"))
		}
	}
	for round := range 7 {
		if round == 3 {
			c.byID[missing[0].JobID] = engineListItemToInfo(runItem(missing[0].JobID, start, "RUNNING", "2"))
		}
		c.details = 0
		observeRuns(t, s, 1, missing...)
		if c.details > reconcileDetailWorkerLimit {
			t.Fatalf("round %d probes=%d", round, c.details)
		}
	}
	jobs := externalJobsOf(t, s)
	if len(jobs) != len(missing) {
		t.Fatalf("imported %d of %d", len(jobs), len(missing))
	}
	for _, job := range jobs {
		if job.ExternalRunPending || runStart(job) != start.Unix() {
			t.Fatalf("missing time not resolved %+v", job)
		}
	}
}
