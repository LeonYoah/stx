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
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	gosync "sync"
	"testing"
	"time"

	"github.com/LeonYoah/stx/internal/apps/auth"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/config"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func TestWaitJobForActorInstantWakeupCleanupAndNoWatch(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service := newTestSyncService(t)
	ctx := context.Background()

	job := createClusterJob(t, service, 1, "wait-job-1")
	broadcaster := service.jobStatusBroadcaster().(*InMemoryJobBroadcaster)

	handler := NewHandler(service)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		auth.SetUserToContext(c, &auth.User{ID: 1, Username: "admin", IsAdmin: true, IsActive: true})
		c.Next()
	})
	router.GET("/api/v1/sync/jobs/:id/wait", handler.WaitJob)

	t.Run("wakes immediately on status transition without marking watched", func(t *testing.T) {
		urlPath := "/api/v1/sync/jobs/" + strconv.FormatUint(uint64(job.ID), 10) + "/wait?timeout=10&since_status=running&since_updated_at=" + job.UpdatedAt.UTC().Format(time.RFC3339Nano)
		done := make(chan *httptest.ResponseRecorder, 1)
		started := time.Now()
		go func() {
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, urlPath, nil))
			done <- rec
		}()

		waitUntil(t, "subscriber registered", func() bool {
			return broadcaster.SubscriberCount(job.ID) == 1
		})

		if err := service.repo.UpdateJobStatus(ctx, job.ID, []JobStatus{JobStatusRunning}, map[string]any{
			"status": JobStatusSuccess,
		}); err != nil {
			t.Fatalf("update status: %v", err)
		}

		select {
		case rec := <-done:
			if time.Since(started) > 2*time.Second {
				t.Fatalf("expected millisecond wakeup, took %s", time.Since(started))
			}
			if rec.Code != http.StatusOK {
				t.Fatalf("expected 200, got %d body=%s", rec.Code, rec.Body.String())
			}
			var resp JobResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if resp.Data == nil || resp.Data.Status != JobStatusSuccess {
				t.Fatalf("expected status success, got %+v", resp.Data)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for long-poll wakeup")
		}

		if service.jobWatchedRecently(job.ID) {
			t.Fatal("GET /jobs/:id/wait must never call markJobWatched")
		}
		if count := broadcaster.SubscriberCount(job.ID); count != 0 {
			t.Fatalf("expected 0 subscribers after wakeup, got %d", count)
		}
	})

	t.Run("returns immediately for terminal job", func(t *testing.T) {
		urlPath := "/api/v1/sync/jobs/" + strconv.FormatUint(uint64(job.ID), 10) + "/wait?timeout=10"
		started := time.Now()
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, urlPath, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}
		if time.Since(started) > time.Second {
			t.Fatalf("terminal job should return immediately, took %s", time.Since(started))
		}
	})

	t.Run("cleans up subscriber on client cancel", func(t *testing.T) {
		active := createClusterJob(t, service, 1, "wait-job-cancel")
		reqCtx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			defer close(done)
			_, _ = service.WaitJobForActor(reqCtx, executionapp.Actor{UserID: 1, IsAdmin: true}, active.ID, JobWaitOptions{
				Timeout:     10 * time.Second,
				SinceStatus: string(JobStatusRunning),
			})
		}()

		waitUntil(t, "cancel test subscriber registered", func() bool {
			return broadcaster.SubscriberCount(active.ID) == 1
		})
		cancel()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("WaitJobForActor did not exit after ctx cancel")
		}
		if count := broadcaster.SubscriberCount(active.ID); count != 0 {
			t.Fatalf("subscriber leaked after disconnect: count=%d", count)
		}
	})
}

func TestReconcileClusterLeaseMutualExclusionAndExpiryTakeover(t *testing.T) {
	replicaA, engineA := newSchedulerTestService(t)
	ctx := context.Background()

	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	replicaA.reconcileOwnerID = "replica-a"
	replicaA.reconcileLeaseNow = func() time.Time { return now }

	replicaB := NewService(NewRepository(replicaA.repo.db))
	engineB := newClusterEngineClient()
	replicaB.engineClient = engineB
	replicaB.runtimeResolver = replicaA.runtimeResolver
	replicaB.reconcileOwnerID = "replica-b"
	replicaB.reconcileLeaseNow = func() time.Time { return now }

	engineA.running["http://cluster-a"] = []*EngineJobListItem{{JobID: "lease-a1", JobStatus: "RUNNING"}}
	engineB.running["http://cluster-a"] = []*EngineJobListItem{{JobID: "lease-a1", JobStatus: "RUNNING"}}
	createClusterJob(t, replicaA, 1, "lease-a1")

	if err := replicaA.reconcileActiveJobsAndWait(ctx); err != nil {
		t.Fatalf("replicaA reconcile 1: %v", err)
	}
	if err := replicaB.reconcileActiveJobsAndWait(ctx); err != nil {
		t.Fatalf("replicaB reconcile 1: %v", err)
	}
	if got := engineA.callsFor("http://cluster-a", "running"); got != 1 {
		t.Fatalf("replicaA should own cluster 1 lease: calls=%d", got)
	}
	if got := engineB.callsFor("http://cluster-a", "running"); got != 0 {
		t.Fatalf("replicaB must skip cluster 1 while replicaA holds lease: calls=%d", got)
	}

	now = now.Add(20 * time.Second)
	if err := replicaA.reconcileActiveJobsAndWait(ctx); err != nil {
		t.Fatalf("replicaA renew reconcile: %v", err)
	}
	if err := replicaB.reconcileActiveJobsAndWait(ctx); err != nil {
		t.Fatalf("replicaB while renewed: %v", err)
	}
	if got := engineA.callsFor("http://cluster-a", "running"); got != 2 {
		t.Fatalf("replicaA should renew and reconcile: calls=%d", got)
	}
	if got := engineB.callsFor("http://cluster-a", "running"); got != 0 {
		t.Fatalf("replicaB must stay skipped after renewal: calls=%d", got)
	}

	now = now.Add(31 * time.Second)
	if err := replicaB.reconcileActiveJobsAndWait(ctx); err != nil {
		t.Fatalf("replicaB takeover reconcile: %v", err)
	}
	if got := engineB.callsFor("http://cluster-a", "running"); got != 1 {
		t.Fatalf("replicaB must take over cluster 1 after 30s TTL expiry: calls=%d", got)
	}

	if err := replicaA.reconcileActiveJobsAndWait(ctx); err != nil {
		t.Fatalf("replicaA after losing lease: %v", err)
	}
	if got := engineA.callsFor("http://cluster-a", "running"); got != 2 {
		t.Fatalf("replicaA must skip after replicaB owns lease: calls=%d", got)
	}
}

func TestAcquireClusterReconcileLeaseConcurrentContention(t *testing.T) {
	service := newTestSyncService(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)

	const contenders = 8
	var (
		wg      gosync.WaitGroup
		winners = make(chan string, contenders)
	)
	wg.Add(contenders)
	for i := 0; i < contenders; i++ {
		owner := "replica-" + strconv.Itoa(i)
		go func(ownerID string) {
			defer wg.Done()
			ok, err := service.repo.AcquireClusterReconcileLease(ctx, 77, ownerID, 30*time.Second, now)
			if err != nil {
				t.Errorf("AcquireClusterReconcileLease(%s): %v", ownerID, err)
				return
			}
			if ok {
				winners <- ownerID
			}
		}(owner)
	}
	wg.Wait()
	close(winners)

	winnerCount := 0
	for range winners {
		winnerCount++
	}
	if winnerCount != 1 {
		t.Fatalf("expected exactly 1 lease winner under contention, got %d", winnerCount)
	}
}

type recordingGormLogger struct {
	mu       gosync.Mutex
	errCount int
}

func (l *recordingGormLogger) LogMode(gormlogger.LogLevel) gormlogger.Interface { return l }
func (l *recordingGormLogger) Info(context.Context, string, ...any)             {}
func (l *recordingGormLogger) Warn(context.Context, string, ...any)             {}
func (l *recordingGormLogger) Error(context.Context, string, ...any) {
	l.mu.Lock()
	l.errCount++
	l.mu.Unlock()
}
func (l *recordingGormLogger) Trace(_ context.Context, _ time.Time, _ func() (string, int64), err error) {
	if err != nil {
		l.mu.Lock()
		l.errCount++
		l.mu.Unlock()
	}
}

func TestAcquireClusterReconcileLeaseConflictLogsNoGormError(t *testing.T) {
	service := newTestSyncService(t)
	recLogger := &recordingGormLogger{}
	repo := NewRepository(service.repo.db.Session(&gorm.Session{Logger: recLogger}))

	ctx := context.Background()
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)

	okA, err := repo.AcquireClusterReconcileLease(ctx, 88, "owner-a", 30*time.Second, now)
	if err != nil || !okA {
		t.Fatalf("owner-a acquire = (%v, %v), want (true, nil)", okA, err)
	}

	okB, err := repo.AcquireClusterReconcileLease(ctx, 88, "owner-b", 30*time.Second, now.Add(2*time.Second))
	if err != nil || okB {
		t.Fatalf("owner-b acquire while held = (%v, %v), want (false, nil)", okB, err)
	}

	recLogger.mu.Lock()
	errCount := recLogger.errCount
	recLogger.mu.Unlock()
	if errCount != 0 {
		t.Fatalf("expected 0 GORM error logs on expected lease conflict, got %d", errCount)
	}
}

type rateLimitSubmitEngineClient struct {
	stubEngineClient
}

func (c *rateLimitSubmitEngineClient) Submit(_ context.Context, req *EngineSubmitRequest) (*EngineSubmitResponse, error) {
	baseURL := ""
	if req != nil && req.Endpoint != nil {
		baseURL = req.Endpoint.BaseURL
	}
	jobID := "engine-job"
	if req != nil && req.JobID != "" {
		jobID = req.JobID
	}
	return &EngineSubmitResponse{
		JobID:           jobID,
		APIMode:         "v2",
		EndpointBaseURL: baseURL,
	}, nil
}

func TestSubmitRateLimitPerCluster429RetryAfterAndIdempotency(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service := newTestSyncService(t)
	ctx := context.Background()

	if err := service.repo.db.AutoMigrate(&executionapp.Execution{}, &executionapp.Confirmation{}); err != nil {
		t.Fatalf("migrate executions: %v", err)
	}
	execSvc := executionapp.NewService(executionapp.NewRepository(service.repo.db), nil)
	service.SetExecutionService(execSvc)
	service.SetEngineClient(&rateLimitSubmitEngineClient{})
	service.SetRuntimeResolver(&clusterResolver{byCluster: map[uint]*EngineEndpoint{
		1: {BaseURL: "http://cluster-1"},
		2: {BaseURL: "http://cluster-2"},
	}})

	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	service.submitLimiter.now = func() time.Time { return now }

	prevRate := config.Config.Sync.SubmitRateLimitPerCluster
	prevBurst := config.Config.Sync.SubmitBurstPerCluster
	config.Config.Sync.SubmitRateLimitPerCluster = 2
	config.Config.Sync.SubmitBurstPerCluster = 2
	t.Cleanup(func() {
		config.Config.Sync.SubmitRateLimitPerCluster = prevRate
		config.Config.Sync.SubmitBurstPerCluster = prevBurst
	})

	folder, err := service.CreateTask(ctx, &CreateTaskRequest{NodeType: string(TaskNodeTypeFolder), Name: "rl-folder"}, 1)
	if err != nil {
		t.Fatalf("create folder: %v", err)
	}
	makePublishedTask := func(name string, clusterID uint) *Task {
		task, err := service.CreateTask(ctx, &CreateTaskRequest{
			ParentID:      &folder.ID,
			NodeType:      string(TaskNodeTypeFile),
			Name:          name,
			ClusterID:     clusterID,
			Mode:          string(TaskModeBatch),
			ContentFormat: string(ContentFormatHOCON),
			Content:       "env { job.mode = BATCH } source { FakeSource {} } sink { Console {} }",
		}, 1)
		if err != nil {
			t.Fatalf("create task %s: %v", name, err)
		}
		if _, _, err := service.PublishTask(ctx, task.ID, "init", 1); err != nil {
			t.Fatalf("publish task %s: %v", name, err)
		}
		return task
	}

	taskA1 := makePublishedTask("rl-c1-a", 1)
	taskA2 := makePublishedTask("rl-c1-b", 1)
	taskA3 := makePublishedTask("rl-c1-c", 1)
	taskB1 := makePublishedTask("rl-c2-a", 2)

	handler := NewHandler(service)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		auth.SetUserToContext(c, &auth.User{ID: 1, Username: "admin", IsAdmin: true, IsActive: true})
		c.Next()
	})
	router.POST("/api/v1/sync/tasks/:id/submit", handler.SubmitTask)

	postSubmit := func(taskID uint, idempotencyKey string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/sync/tasks/"+strconv.FormatUint(uint64(taskID), 10)+"/submit", bytes.NewBufferString(`{}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", idempotencyKey)
		req.Header.Set("X-STX-Confirm", "true")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	if rec := postSubmit(taskA1.ID, "key-a1"); rec.Code != http.StatusOK {
		t.Fatalf("submit 1 expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	if rec := postSubmit(taskA2.ID, "key-a2"); rec.Code != http.StatusOK {
		t.Fatalf("submit 2 expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}

	limited := postSubmit(taskA3.ID, "key-a3-stable")
	if limited.Code != http.StatusTooManyRequests {
		t.Fatalf("submit 3 expected 429, got %d body=%s", limited.Code, limited.Body.String())
	}
	if limited.Header().Get("Retry-After") == "" {
		t.Fatal("429 response must include Retry-After header")
	}
	var errResp JobResponse
	if err := json.Unmarshal(limited.Body.Bytes(), &errResp); err != nil {
		t.Fatalf("decode 429 body: %v", err)
	}
	if errResp.ErrorCode != ErrorCodeSubmitRateLimited {
		t.Fatalf("expected error_code=%s, got %q", ErrorCodeSubmitRateLimited, errResp.ErrorCode)
	}

	if rec := postSubmit(taskB1.ID, "key-b1"); rec.Code != http.StatusOK {
		t.Fatalf("cluster 2 should have independent bucket, got %d body=%s", rec.Code, rec.Body.String())
	}

	now = now.Add(time.Second)
	retried := postSubmit(taskA3.ID, "key-a3-stable")
	if retried.Code != http.StatusOK {
		t.Fatalf("retry with same Idempotency-Key after refill expected 200, got %d body=%s", retried.Code, retried.Body.String())
	}

	config.Config.Sync.SubmitRateLimitPerCluster = 0
	for i := 0; i < 5; i++ {
		if err := service.checkClusterSubmitRateLimit(ctx, taskA1.ID, nil); err != nil {
			t.Fatalf("rate limit 0 must disable limiting, got %v", err)
		}
	}
}

func TestWaitJobBroadcastBurstAndUnsubscribe(t *testing.T) {
	bus := NewInMemoryJobBroadcaster()
	const count = 256
	var ready, finished gosync.WaitGroup
	ready.Add(count)
	for i := range count {
		finished.Go(func() {
			id := uint(i%4 + 1)
			ch, unsubscribe := bus.Subscribe(id)
			defer unsubscribe()
			ready.Done()
			select {
			case <-ch:
				unsubscribe()
			case <-time.After(5 * time.Second):
				t.Errorf("no broadcast for job %d", id)
			}
		})
	}
	ready.Wait()
	for range 10 {
		for id := uint(1); id <= 4; id++ {
			bus.Publish(id)
		}
	}
	finished.Wait()
	for id := uint(1); id <= 4; id++ {
		if n := bus.SubscriberCount(id); n != 0 {
			t.Errorf("job %d leaked %d subscribers", id, n)
		}
	}
}

func TestReconcileSlowEngineDoesNotEndMissingJobs(t *testing.T) {
	service, engine := runService(t)
	ctx := context.Background()
	item := runItem("external-slow", time.Now().Add(-time.Hour).UTC().Truncate(time.Second), "RUNNING", "1")
	observeRuns(t, service, 1, item)
	external := externalJobsOf(t, service)[0]
	managed := createClusterJob(t, service, 1, "managed-slow")
	engine.infoErr["http://cluster-a"] = engineTimeoutErr("/job-info")
	for _, job := range []*JobInstance{external, managed} {
		for range 4 {
			row := loadJob(t, service, job.ID)
			row.UpdatedAt = time.Now().Add(-time.Minute)
			err := service.reconcileClusterPass(ctx, 1, []*JobInstance{row}, true)
			if !isEngineTransportError(err) {
				t.Fatalf("expected engine timeout, got %v", err)
			}
		}
		got := loadJob(t, service, job.ID)
		if got.Status != JobStatusRunning || got.FinishedAt != nil || got.SyncState != JobSyncStateStale {
			t.Fatalf("job %d status=%s finished=%v sync=%s", job.ID, got.Status, got.FinishedAt, got.SyncState)
		}
	}
	engine.infoErr["http://cluster-a"] = nil
	engine.runningItems = []*EngineJobListItem{item, {JobID: managed.EngineJobID, JobStatus: "RUNNING"}}
	if err := service.reconcileClusterPass(ctx, 1, []*JobInstance{loadJob(t, service, external.ID), loadJob(t, service, managed.ID)}, true); err != nil {
		t.Fatal(err)
	}
	for _, job := range []*JobInstance{external, managed} {
		got := loadJob(t, service, job.ID)
		if got.Status != JobStatusRunning || got.SyncState != JobSyncStateOK || got.SyncFailCount != 0 {
			t.Fatalf("job %d did not recover: %s %s failures=%d", job.ID, got.Status, got.SyncState, got.SyncFailCount)
		}
	}
}
