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
)

func TestForceStopJobMarksCanceledWhateverEngineSays(t *testing.T) {
	service, engine, task := newOutcomeTestService(t, nil)
	engine.stopErr = errors.New("sync: stop job failed: status=500")

	running := createRunningJob(t, service, task.ID, nil)
	if _, err := service.ForceStopJob(context.Background(), running.ID); err != nil {
		t.Fatalf("force stop must ignore engine errors: %v", err)
	}
	stored := reloadJob(t, service, running.ID)
	if stored.Status != JobStatusCanceled || stored.FinishedAt == nil || stringValue(stored.ResultPreview, forceStoppedAtKey) == "" {
		t.Fatalf("expected canceled with force_stopped_at, got %s %+v", stored.Status, stored.ResultPreview)
	}

	stuck := createRunningJob(t, service, task.ID, nil)
	if err := service.repo.UpdateJobSyncMetadata(context.Background(), stuck.ID, map[string]any{"status": JobStatusCancelling}); err != nil {
		t.Fatalf("mark cancelling: %v", err)
	}
	if _, err := service.ForceStopJob(context.Background(), stuck.ID); err != nil {
		t.Fatalf("force stop cancelling job: %v", err)
	}
	if got := reloadJob(t, service, stuck.ID).Status; got != JobStatusCanceled {
		t.Fatalf("stuck cancelling job must end canceled, got %s", got)
	}

	if _, err := service.ForceStopJob(context.Background(), running.ID); !errors.Is(err, ErrJobAlreadyFinished) {
		t.Fatalf("finished job must be rejected, got %v", err)
	}
}

func TestForceStopJobClosesCollectingPreviewSession(t *testing.T) {
	service, _, task := newOutcomeTestService(t, nil)
	ctx := context.Background()
	job := createRunningJob(t, service, task.ID, nil)
	if err := service.repo.UpdateJobSyncMetadata(ctx, job.ID, map[string]any{"run_type": RunTypePreview}); err != nil {
		t.Fatalf("mark preview: %v", err)
	}
	if err := service.repo.CreatePreviewSession(ctx, &PreviewSession{JobInstanceID: job.ID, TaskID: task.ID, RowLimit: 1, Status: "collecting"}); err != nil {
		t.Fatalf("create preview session: %v", err)
	}
	if _, err := service.ForceStopJob(ctx, job.ID); err != nil {
		t.Fatalf("force stop: %v", err)
	}
	session, err := service.repo.GetPreviewSessionByJobInstanceID(ctx, job.ID)
	if err != nil {
		t.Fatalf("get preview session: %v", err)
	}
	if session.Status != string(JobStatusCanceled) || session.FinishedAt == nil {
		t.Fatalf("preview session must end with the job, got %s %v", session.Status, session.FinishedAt)
	}
}
