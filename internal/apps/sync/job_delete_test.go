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

func newJobDeleteTestService(t *testing.T) *Service {
	t.Helper()
	service := newTestSyncService(t)
	if err := service.repo.db.AutoMigrate(&EngineEvent{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return service
}

func TestDeleteJobsForActorDeletesTerminalAndSkipsOthers(t *testing.T) {
	service := newJobDeleteTestService(t)
	ctx := context.Background()
	db := service.repo.db
	task := &Task{NodeType: TaskNodeTypeFile, Name: "orders", ClusterID: 1, CreatedBy: 1}
	if err := db.Create(task).Error; err != nil {
		t.Fatalf("create task: %v", err)
	}
	done := &JobInstance{TaskID: task.ID, RunType: RunTypeRun, Status: JobStatusSuccess, CreatedBy: 1, ClusterID: 1, EngineJobID: "9001"}
	running := &JobInstance{TaskID: task.ID, RunType: RunTypeRun, Status: JobStatusRunning, CreatedBy: 1, ClusterID: 1}
	other := &JobInstance{TaskID: task.ID, RunType: RunTypeRun, Status: JobStatusFailed, CreatedBy: 3, ClusterID: 1,
		Source: JobSourceExternal, EngineJobID: "9002"}
	for _, job := range []*JobInstance{done, running, other} {
		if err := db.Create(job).Error; err != nil {
			t.Fatalf("create job: %v", err)
		}
	}
	session := &PreviewSession{TaskID: task.ID, JobInstanceID: done.ID}
	if err := db.Create(session).Error; err != nil {
		t.Fatalf("create preview session: %v", err)
	}
	if err := db.Create(&PreviewTable{SessionID: session.ID, TablePath: "t"}).Error; err != nil {
		t.Fatalf("create preview table: %v", err)
	}
	if err := db.Create(&EngineEvent{ClusterID: 1, JobInstanceID: &done.ID, EventType: "JOB_STATUS", DedupeKey: "k1", EventTimeMs: 1, ReceivedAt: time.Now()}).Error; err != nil {
		t.Fatalf("create event: %v", err)
	}

	actor := executionapp.Actor{UserID: 1}
	result, err := service.DeleteJobsForActor(ctx, actor, []uint{done.ID, running.ID, other.ID, 999, done.ID})
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	if len(result.Deleted) != 1 || result.Deleted[0] != done.ID {
		t.Fatalf("deleted = %v", result.Deleted)
	}
	reasons := map[uint]string{}
	for _, skip := range result.Skipped {
		reasons[skip.ID] = skip.Reason
	}
	if reasons[running.ID] != JobDeleteSkipNotTerminal || reasons[other.ID] != JobDeleteSkipForbidden || reasons[999] != JobDeleteSkipNotFound {
		t.Fatalf("skipped = %+v", result.Skipped)
	}
	for _, model := range []any{&PreviewSession{}, &PreviewTable{}, &EngineEvent{}} {
		var count int64
		db.Model(model).Count(&count)
		if count != 0 {
			t.Fatalf("%T left %d rows", model, count)
		}
	}
	existing, err := service.repo.ExistingEngineJobIDs(ctx, 1, []string{"9001", "9002", "9003"})
	if err != nil {
		t.Fatalf("existing: %v", err)
	}
	if _, ok := existing["9001"]; !ok {
		t.Fatalf("tombstoned engine job should be treated as known: %v", existing)
	}
	var tombstone JobTombstone
	if err := db.Where("job_instance_id = ?", done.ID).Take(&tombstone).Error; err != nil {
		t.Fatalf("tombstone: %v", err)
	}
	if tombstone.JobName == "" || tombstone.JobInstanceID != done.ID {
		t.Fatalf("tombstone fields = %+v", tombstone)
	}
	if _, ok := existing["9003"]; ok {
		t.Fatalf("unknown engine job reported as existing")
	}

	admin := executionapp.Actor{UserID: 9, IsAdmin: true}
	result, err = service.DeleteJobsForActor(ctx, admin, []uint{other.ID})
	if err != nil || len(result.Deleted) != 1 {
		t.Fatalf("admin delete external: %+v err=%v", result, err)
	}

	if removed, err := service.repo.PurgeJobTombstonesBefore(ctx, time.Now().Add(time.Hour)); err != nil || removed != 2 {
		t.Fatalf("purge tombstones: removed=%d err=%v", removed, err)
	}
}

func TestDeleteJobsForActorRejectsEmptyRequest(t *testing.T) {
	service := newJobDeleteTestService(t)
	if _, err := service.DeleteJobsForActor(context.Background(), executionapp.Actor{UserID: 1}, nil); err != ErrInvalidJobDeleteRequest {
		t.Fatalf("err = %v", err)
	}
}

func TestDeleteJobsCascadeDedupesSharedEngineJobTombstone(t *testing.T) {
	service := newJobDeleteTestService(t)
	ctx := context.Background()
	first := &JobInstance{RunType: RunTypeRun, Status: JobStatusFailed, CreatedBy: 1, ClusterID: 1, EngineJobID: "7001"}
	second := &JobInstance{RunType: RunTypeRecover, Status: JobStatusSuccess, CreatedBy: 1, ClusterID: 1, EngineJobID: "7001"}
	for _, job := range []*JobInstance{first, second} {
		if err := service.repo.db.Create(job).Error; err != nil {
			t.Fatalf("create job: %v", err)
		}
	}
	if err := service.repo.DeleteJobInstancesCascade(ctx, []*JobInstance{first, second}, time.Now()); err != nil {
		t.Fatalf("cascade: %v", err)
	}
	var count int64
	service.repo.db.Model(&JobTombstone{}).Count(&count)
	if count != 1 {
		t.Fatalf("tombstones = %d, want 1", count)
	}
	if err := service.repo.UpdateJobInstance(ctx, first); !errors.Is(err, ErrJobInstanceNotFound) {
		t.Fatalf("update deleted job err = %v, want ErrJobInstanceNotFound", err)
	}
	service.repo.db.Model(&JobInstance{}).Count(&count)
	if count != 0 {
		t.Fatalf("update must not re-insert a deleted job, rows = %d", count)
	}
}

func TestDeleteJobsTombstoneRespectsTaskVisibility(t *testing.T) {
	service := newJobDeleteTestService(t)
	ctx := context.Background()
	db := service.repo.db
	publicTask := &Task{NodeType: TaskNodeTypeFile, Name: "public-orders", ClusterID: 1, CreatedBy: 1}
	privateTask := &Task{
		NodeType:   TaskNodeTypeFile,
		Name:       "secret-payroll",
		ClusterID:  1,
		CreatedBy:  1,
		Definition: JSONMap{"is_public": false},
	}
	for _, task := range []*Task{publicTask, privateTask} {
		if err := db.Create(task).Error; err != nil {
			t.Fatalf("create task: %v", err)
		}
	}
	publicJob := &JobInstance{TaskID: publicTask.ID, RunType: RunTypeRun, Status: JobStatusSuccess, CreatedBy: 1, ClusterID: 1, EngineJobID: "8001"}
	privateJob := &JobInstance{
		TaskID:      privateTask.ID,
		RunType:     RunTypeRun,
		Status:      JobStatusFailed,
		CreatedBy:   1,
		ClusterID:   1,
		EngineJobID: "8002",
		SubmitSpec:  JSONMap{"job_name": "secret-payroll-run"},
	}
	externalJob := &JobInstance{
		Source:        JobSourceExternal,
		RunType:       RunTypeRun,
		Status:        JobStatusSuccess,
		ClusterID:     1,
		EngineJobID:   "8003",
		ResultPreview: JSONMap{"job_name": "ext-finance-sync"},
	}
	for _, job := range []*JobInstance{publicJob, privateJob, externalJob} {
		if err := db.Create(job).Error; err != nil {
			t.Fatalf("create job: %v", err)
		}
	}
	admin := executionapp.Actor{UserID: 1, IsAdmin: true}
	result, err := service.DeleteJobsForActor(ctx, admin, []uint{publicJob.ID, privateJob.ID, externalJob.ID})
	if err != nil || len(result.Deleted) != 3 {
		t.Fatalf("delete = %+v err=%v", result, err)
	}
	tombstones, err := service.repo.ListJobTombstonesByInstanceIDs(ctx, []uint{publicJob.ID, privateJob.ID, externalJob.ID})
	if err != nil {
		t.Fatalf("list tombstones: %v", err)
	}
	if tombstones[publicJob.ID].JobName != "public-orders" {
		t.Fatalf("public tombstone name = %q, want public-orders", tombstones[publicJob.ID].JobName)
	}
	if tombstones[privateJob.ID].JobName != "" {
		t.Fatalf("private tombstone must not retain job name, got %q", tombstones[privateJob.ID].JobName)
	}
	if tombstones[externalJob.ID].JobName != "ext-finance-sync" {
		t.Fatalf("external tombstone name = %q, want ext-finance-sync", tombstones[externalJob.ID].JobName)
	}
}
