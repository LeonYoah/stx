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
	"testing"
	"time"

	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
)

func TestAttachExternalRefIncrementsGeneration(t *testing.T) {
	service := newTestSyncService(t)
	ctx := context.Background()
	externalRefCancelWait = 50 * time.Millisecond
	t.Cleanup(func() { externalRefCancelWait = 2 * time.Minute })

	if err := service.repo.CreateJobInstance(ctx, &JobInstance{
		TaskID:           1,
		TaskVersion:      1,
		RunType:          RunTypeRun,
		Status:           JobStatusRunning,
		ExternalRef:      "ds:11:22",
		AttachGeneration: 1,
	}); err != nil {
		t.Fatalf("create job: %v", err)
	}

	attached, err := service.attachExternalRef(ctx, 1, &SubmitOptions{ExternalRef: "ds:11:22"})
	if err != nil {
		t.Fatalf("attach: %v", err)
	}
	if attached == nil || attached.AttachGeneration != 2 {
		t.Fatalf("expected generation 2, got %+v", attached)
	}

	if _, err := service.CancelJobByRef(ctx, executionapp.Actor{UserID: 1, IsAdmin: true}, "ds:11:22", 1); !errors.Is(err, ErrAttachGenerationMismatch) {
		t.Fatalf("stale generation should return mismatch, got %v", err)
	}
}

func TestAttachExternalRefResubmitsAfterTerminal(t *testing.T) {
	service := newTestSyncService(t)
	ctx := context.Background()
	if err := service.repo.CreateJobInstance(ctx, &JobInstance{
		TaskID:      1,
		TaskVersion: 1,
		RunType:     RunTypeRun,
		Status:      JobStatusFailed,
		ExternalRef: "ds:11:22",
	}); err != nil {
		t.Fatalf("create job: %v", err)
	}
	attached, err := service.attachExternalRef(ctx, 1, &SubmitOptions{ExternalRef: "ds:11:22"})
	if err != nil {
		t.Fatalf("attach: %v", err)
	}
	if attached != nil {
		t.Fatalf("terminal job should not attach: %+v", attached)
	}
}

func TestCancelJobByRefMissingIsDone(t *testing.T) {
	service := newTestSyncService(t)
	job, err := service.CancelJobByRef(context.Background(), executionapp.Actor{UserID: 1, IsAdmin: true}, "ds:missing:1", 0)
	if err != nil {
		t.Fatalf("cancel missing ref: %v", err)
	}
	if job != nil {
		t.Fatalf("expected nil job for missing ref, got %+v", job)
	}
}

func TestJobGuardScopeAndPolicy(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		mode                  TaskMode
		batchOnly, wantCancel bool
	}{
		{"batch", TaskModeBatch, true, true},
		{"streaming", TaskModeStreaming, true, false},
		{"unknown", "", true, false},
		{"explicit_streaming", TaskModeStreaming, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			service := newTestSyncService(t)
			engine := &stubEngineClient{}
			service.engineClient = engine
			guard := "2821f126-7014-4b9f-8e7b-a19b030d539b"
			opts, err := parseSubmitOptions(TaskActionRequest{GuardID: guard})
			if err != nil {
				t.Fatal(err)
			}
			job := &JobInstance{TaskID: 1, CreatedBy: 1, Status: JobStatusRunning, TaskVersion: 1, RunType: RunTypeRun, EngineJobID: "test-engine", SubmitSpec: JSONMap{"mode": tc.mode, "engine_base_url": "http://127.0.0.1:8080"}}
			applySubmitOptionsToInstance(job, opts)
			if err := service.repo.CreateJobInstance(ctx, job); err != nil {
				t.Fatal(err)
			}
			actor := executionapp.Actor{UserID: 1}
			req := CancelByRefRequest{GuardID: guard, TaskID: 2, BatchOnly: tc.batchOnly}
			if _, err := service.cancelJobByRef(ctx, actor, req); !errors.Is(err, ErrJobInstanceNotFound) {
				t.Fatalf("wrong task: %v", err)
			}
			req.TaskID = job.TaskID
			if tc.wantCancel {
				if _, err := service.cancelJobByRef(ctx, executionapp.Actor{UserID: 2}, req); err == nil {
					t.Fatal("other user could stop this job")
				}
			}
			if engine.stopCalls != 0 {
				t.Fatal("stopped without matching task or permission")
			}
			for range 2 {
				if _, err := service.cancelJobByRef(ctx, actor, req); err != nil {
					t.Fatal(err)
				}
			}
			if tc.wantCancel && engine.stopCalls != 1 || !tc.wantCancel && engine.stopCalls != 0 {
				t.Fatalf("unexpected stop calls: %d", engine.stopCalls)
			}
		})
	}
}

func TestJobGuardTakeoverRejectsStaleCancel(t *testing.T) {
	ctx := context.Background()
	service := newTestSyncService(t)
	engine := &stubEngineClient{}
	service.engineClient = engine
	actor := executionapp.Actor{UserID: 1}
	job := &JobInstance{TaskID: 1, TaskVersion: 1, RunType: RunTypeRun, CreatedBy: 1, Status: JobStatusRunning, ExternalRef: "scheduler:run:42", AttachGeneration: 1, GuardID: "first", EngineJobID: "test-engine", SubmitSpec: JSONMap{"mode": TaskModeBatch, "engine_base_url": "http://127.0.0.1:8080"}}
	if err := service.repo.CreateJobInstance(ctx, job); err != nil {
		t.Fatal(err)
	}
	opts := &SubmitOptions{ExternalRef: job.ExternalRef, GuardID: "second"}
	if _, err := service.attachExternalRef(ctx, 2, opts); !errors.Is(err, ErrAttachGenerationMismatch) {
		t.Fatalf("cross-task takeover: %v", err)
	}
	attached, err := service.attachExternalRef(ctx, 1, opts)
	if err != nil || attached.AttachGeneration != 2 {
		t.Fatalf("attach: %+v %v", attached, err)
	}
	if _, err := service.repo.attachJobGuard(ctx, job, "third"); !errors.Is(err, ErrAttachGenerationMismatch) {
		t.Fatalf("stale attachment: %v", err)
	}
	if err := service.repo.UpdateJobInstance(ctx, job); err != nil {
		t.Fatal(err)
	}
	if err := service.repo.updateObservedJob(ctx, job, []JobStatus{JobStatusRunning}, map[string]any{"status": JobStatusCancelRequested}); !errors.Is(err, ErrJobStatusChanged) {
		t.Fatalf("stale cancel write: %v", err)
	}
	if _, err := service.cancelJobForActor(ctx, actor, job.ID, false, job); !errors.Is(err, ErrAttachGenerationMismatch) {
		t.Fatalf("late cancel: %v", err)
	}
	req := CancelByRefRequest{GuardID: job.GuardID, TaskID: 1, ExternalRef: job.ExternalRef, BatchOnly: true}
	if _, err := service.cancelJobByRef(ctx, actor, req); !errors.Is(err, ErrJobInstanceNotFound) {
		t.Fatalf("stale cancel: %v", err)
	}
	if engine.stopCalls != 0 {
		t.Fatal("previous owner canceled new run")
	}
	req.GuardID = opts.GuardID
	if _, err := service.cancelJobByRef(ctx, actor, req); err != nil || engine.stopCalls != 1 {
		t.Fatalf("current guard: %d calls, err=%v", engine.stopCalls, err)
	}
}
