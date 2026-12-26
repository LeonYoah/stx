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
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	gosync "sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/LeonYoah/stx/internal/apps/auth"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/gin-gonic/gin"
)

func TestReconcileActiveJobsPaginatesBeyond500(t *testing.T) {
	service, engine := newSchedulerTestService(t)
	ctx := context.Background()

	const totalJobs = 560
	runningItems := make([]*EngineJobListItem, 0, totalJobs)
	jobs := make([]*JobInstance, 0, totalJobs)
	for i := 0; i < totalJobs; i++ {
		engineJobID := fmt.Sprintf("bulk-%04d", i+1)
		runningItems = append(runningItems, &EngineJobListItem{
			JobID:     engineJobID,
			JobStatus: "RUNNING",
		})
		jobs = append(jobs, &JobInstance{
			TaskID:        1,
			TaskVersion:   1,
			RunType:       RunTypeRun,
			Status:        JobStatusRunning,
			PlatformJobID: fmt.Sprintf("p-%04d", i+1),
			EngineJobID:   engineJobID,
			ClusterID:     1,
			SubmitSpec:    JSONMap{"cluster_id": uint(1)},
			CreatedBy:     1,
		})
	}
	if err := service.repo.db.WithContext(ctx).CreateInBatches(jobs, 100).Error; err != nil {
		t.Fatalf("seed active jobs: %v", err)
	}
	engine.running["http://cluster-a"] = runningItems

	if err := service.reconcileActiveJobsAndWait(ctx); err != nil {
		t.Fatalf("reconcile active jobs: %v", err)
	}

	var syncedCount int64
	if err := service.repo.db.WithContext(ctx).Model(&JobInstance{}).
		Where("last_synced_at IS NOT NULL AND sync_state = ?", JobSyncStateOK).
		Count(&syncedCount).Error; err != nil {
		t.Fatalf("count synced jobs: %v", err)
	}
	if syncedCount != totalJobs {
		t.Fatalf("expected all %d active jobs synced via cursor pagination, got %d", totalJobs, syncedCount)
	}
	if calls := engine.callsFor("http://cluster-a", "info:"); calls != 0 {
		t.Fatalf("unwatched running jobs must skip GetJobInfo, got %d calls", calls)
	}
}

type boundedConcurrencyEngineClient struct {
	stubEngineClient
	running       []*EngineJobListItem
	infoDelay     time.Duration
	inFlight      atomic.Int32
	maxInFlight   atomic.Int32
	infoCallCount atomic.Int32
	mu            gosync.Mutex
	infoJobIDs    []string
}

func (c *boundedConcurrencyEngineClient) ListRunningJobs(_ context.Context, _ *EngineEndpoint) ([]*EngineJobListItem, error) {
	return c.running, nil
}

func (c *boundedConcurrencyEngineClient) ListFinishedJobs(_ context.Context, _ *EngineEndpoint, _ string) ([]*EngineJobListItem, error) {
	return nil, nil
}

func (c *boundedConcurrencyEngineClient) GetJobInfo(_ context.Context, _ *EngineEndpoint, jobID string) (*EngineJobInfo, error) {
	cur := c.inFlight.Add(1)
	for {
		prev := c.maxInFlight.Load()
		if cur <= prev || c.maxInFlight.CompareAndSwap(prev, cur) {
			break
		}
	}
	defer c.inFlight.Add(-1)
	c.infoCallCount.Add(1)
	c.mu.Lock()
	c.infoJobIDs = append(c.infoJobIDs, jobID)
	c.mu.Unlock()
	if c.infoDelay > 0 {
		time.Sleep(c.infoDelay)
	}
	return &EngineJobInfo{
		JobID:     jobID,
		JobStatus: "RUNNING",
		Metrics:   map[string]interface{}{"SourceReceivedCount": float64(10)},
	}, nil
}

func TestReconcileClusterPassSkipsUnwatchedAndBoundsWatchedGetJobInfo(t *testing.T) {
	service := newTestSyncService(t)
	ctx := context.Background()

	const watchedCount = 16
	const unwatchedCount = 10
	var jobs []*JobInstance
	var running []*EngineJobListItem
	for i := 0; i < watchedCount+unwatchedCount; i++ {
		engineID := fmt.Sprintf("eng-%02d", i+1)
		job := createClusterJob(t, service, 1, engineID)
		jobs = append(jobs, job)
		running = append(running, &EngineJobListItem{JobID: engineID, JobStatus: "RUNNING"})
		if i < watchedCount {
			service.markJobWatched(job.ID)
		}
	}

	engine := &boundedConcurrencyEngineClient{
		running:   running,
		infoDelay: 20 * time.Millisecond,
	}
	service.engineClient = engine
	service.runtimeResolver = &clusterResolver{byCluster: map[uint]*EngineEndpoint{
		1: {BaseURL: "http://cluster-a"},
	}}

	if err := service.reconcileClusterJobs(ctx, 1, jobs); err != nil {
		t.Fatalf("reconcileClusterJobs: %v", err)
	}
	if got := engine.infoCallCount.Load(); got != watchedCount {
		t.Fatalf("expected GetJobInfo only for %d watched jobs, got %d", watchedCount, got)
	}
	if maxCur := engine.maxInFlight.Load(); maxCur > reconcileDetailWorkerLimit {
		t.Fatalf("GetJobInfo concurrency exceeded limit %d: max=%d", reconcileDetailWorkerLimit, maxCur)
	} else if maxCur < 2 {
		t.Fatalf("expected concurrent GetJobInfo worker pool, got max=%d", maxCur)
	}
}

func TestGetJobWatchZeroPreservesEventModeAndWatchOneMarksWatched(t *testing.T) {
	withEventModeInterval(t, 60)
	service, engine, jobs := setupEventModeReconcile(t, "3.0.0", healthyChannel())
	ctx := context.Background()
	service.markFullReconcile(5)

	actor := executionapp.Actor{UserID: 1, IsAdmin: true}
	if _, err := service.GetJobForActor(ctx, actor, jobs[0].ID, false, false); err != nil {
		t.Fatalf("GetJobForActor watch=false: %v", err)
	}
	if service.jobWatchedRecently(jobs[0].ID) {
		t.Fatal("watch=false must not mark job as watched")
	}
	if err := service.reconcileActiveJobsAndWait(ctx); err != nil {
		t.Fatalf("event mode reconcile: %v", err)
	}
	if engine.infoCalls.Load() != 0 {
		t.Fatalf("watch=false must not trigger event-mode per-job GetJobInfo, got %d", engine.infoCalls.Load())
	}

	if _, err := service.GetJobForActor(ctx, actor, jobs[0].ID, false, true); err != nil {
		t.Fatalf("GetJobForActor watch=true: %v", err)
	}
	if !service.jobWatchedRecently(jobs[0].ID) {
		t.Fatal("watch=true must mark job as watched")
	}
	if err := service.reconcileActiveJobsAndWait(ctx); err != nil {
		t.Fatalf("event mode reconcile watched: %v", err)
	}
	if engine.infoCalls.Load() != 1 {
		t.Fatalf("watched job must pull GetJobInfo once, got %d", engine.infoCalls.Load())
	}
}

func TestJobStatusCacheTTLInvalidationAndETag304(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service := newTestSyncService(t)
	ctx := context.Background()

	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	service.jobStatusCache.now = func() time.Time { return now }

	job := createClusterJob(t, service, 1, "etag-job-1")
	handler := NewHandler(service)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		auth.SetUserToContext(c, &auth.User{ID: 1, Username: "admin", IsAdmin: true, IsActive: true})
		c.Next()
	})
	router.GET("/api/v1/sync/jobs/:id", handler.GetJob)

	counter := attachSyncSQLCounter(t, service.repo.db)
	urlPath := "/api/v1/sync/jobs/" + strconv.FormatUint(uint64(job.ID), 10) + "?watch=0"

	counter.Store(0)
	firstResp := httptest.NewRecorder()
	router.ServeHTTP(firstResp, httptest.NewRequest(http.MethodGet, urlPath, nil))
	if firstResp.Code != http.StatusOK {
		t.Fatalf("first GET status=%d body=%s", firstResp.Code, firstResp.Body.String())
	}
	etag := firstResp.Header().Get("ETag")
	if etag == "" {
		t.Fatal("expected ETag header on GetJob response")
	}
	firstQueries := counter.Load()
	if firstQueries == 0 {
		t.Fatal("first read must query DB")
	}
	if service.jobWatchedRecently(job.ID) {
		t.Fatal("GET ?watch=0 must not mark job watched")
	}

	counter.Store(0)
	cachedResp := httptest.NewRecorder()
	router.ServeHTTP(cachedResp, httptest.NewRequest(http.MethodGet, urlPath, nil))
	if cachedResp.Code != http.StatusOK {
		t.Fatalf("cached GET status=%d", cachedResp.Code)
	}
	if cachedResp.Header().Get("ETag") != etag {
		t.Fatalf("cached ETag mismatch: got %q want %q", cachedResp.Header().Get("ETag"), etag)
	}
	if q := counter.Load(); q >= firstQueries {
		t.Fatalf("expected cache hit to skip job row DB read: first=%d second=%d", firstQueries, q)
	}

	notModReq := httptest.NewRequest(http.MethodGet, urlPath, nil)
	notModReq.Header.Set("If-None-Match", etag)
	notModResp := httptest.NewRecorder()
	router.ServeHTTP(notModResp, notModReq)
	if notModResp.Code != http.StatusNotModified {
		t.Fatalf("expected 304 Not Modified, got %d body=%s", notModResp.Code, notModResp.Body.String())
	}
	if notModResp.Body.Len() != 0 {
		t.Fatalf("expected empty 304 body, got %q", notModResp.Body.String())
	}

	if err := service.repo.UpdateJobStatus(ctx, job.ID, []JobStatus{JobStatusRunning}, map[string]any{
		"status": JobStatusSuccess,
	}); err != nil {
		t.Fatalf("update status: %v", err)
	}
	afterWriteReq := httptest.NewRequest(http.MethodGet, urlPath, nil)
	afterWriteReq.Header.Set("If-None-Match", etag)
	afterWriteResp := httptest.NewRecorder()
	router.ServeHTTP(afterWriteResp, afterWriteReq)
	if afterWriteResp.Code != http.StatusOK {
		t.Fatalf("status update must invalidate cache and change ETag, got %d", afterWriteResp.Code)
	}
	var decoded JobResponse
	if err := json.Unmarshal(afterWriteResp.Body.Bytes(), &decoded); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if decoded.Data == nil || decoded.Data.Status != JobStatusSuccess {
		t.Fatalf("expected terminal success immediately after write, got %+v", decoded.Data)
	}
	if afterWriteResp.Header().Get("ETag") == etag {
		t.Fatal("ETag must change after job status transition")
	}

	now = now.Add(2 * time.Second)
	if _, ok := service.jobStatusCache.get(job.ID); ok {
		t.Fatal("cache entry must expire after 1.5s TTL")
	}
}
