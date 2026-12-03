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

func newJobCleanupTestService(t *testing.T) *Service {
	t.Helper()
	service := newJobDeleteTestService(t)
	if err := service.repo.db.AutoMigrate(&JobCleanupSettings{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return service
}

func boolPtr(v bool) *bool { return &v }

func createCleanupJob(t *testing.T, service *Service, taskID uint, runType RunType, status JobStatus, finishedAgo time.Duration) *JobInstance {
	t.Helper()
	finished := time.Now().Add(-finishedAgo)
	job := &JobInstance{TaskID: taskID, RunType: runType, Status: status, CreatedBy: 1, ClusterID: 1, FinishedAt: &finished}
	if err := service.repo.db.Create(job).Error; err != nil {
		t.Fatalf("create job: %v", err)
	}
	return job
}

func remainingJobIDs(t *testing.T, service *Service) map[uint]bool {
	t.Helper()
	var ids []uint
	if err := service.repo.db.Model(&JobInstance{}).Pluck("id", &ids).Error; err != nil {
		t.Fatalf("pluck: %v", err)
	}
	out := map[uint]bool{}
	for _, id := range ids {
		out[id] = true
	}
	return out
}

func TestJobCleanupDefaultsDisabled(t *testing.T) {
	service := newJobCleanupTestService(t)
	ctx := context.Background()
	settings, err := service.GetJobCleanupSettings(ctx)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if settings.Enabled || settings.RetentionDays != 30 || settings.SuccessRetentionDays != nil ||
		settings.FailedRetentionDays != nil || settings.MaxInstancesPerTask != 0 || settings.MinKeepPerTask != 10 {
		t.Fatalf("unexpected defaults: %+v", settings)
	}
	task := &Task{NodeType: TaskNodeTypeFile, Name: "a", ClusterID: 1, CreatedBy: 1}
	if err := service.repo.db.Create(task).Error; err != nil {
		t.Fatalf("create task: %v", err)
	}
	createCleanupJob(t, service, task.ID, RunTypeRun, JobStatusSuccess, 400*24*time.Hour)
	result, err := service.runJobCleanup(ctx, false, 100)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if result.Deleted != 0 || len(remainingJobIDs(t, service)) != 1 {
		t.Fatalf("disabled cleanup must not delete: %+v", result)
	}
}

func TestJobCleanupAppliesGlobalAndTaskOverrides(t *testing.T) {
	service := newJobCleanupTestService(t)
	ctx := context.Background()
	admin := executionapp.Actor{UserID: 1, IsAdmin: true}
	if _, _, err := service.SaveJobCleanupSettingsForActor(ctx, executionapp.Actor{UserID: 2}, &UpdateJobCleanupSettingsRequest{}); !errors.Is(err, ErrJobCleanupPermissionDenied) {
		t.Fatalf("non-admin save err = %v", err)
	}
	if _, _, err := service.SaveJobCleanupSettingsForActor(ctx, admin, &UpdateJobCleanupSettingsRequest{Enabled: boolPtr(true)}); !errors.Is(err, ErrInvalidJobCleanupRequest) {
		t.Fatalf("partial save err = %v", err)
	}
	_, saved, err := service.SaveJobCleanupSettingsForActor(ctx, admin, &UpdateJobCleanupSettingsRequest{
		Enabled: boolPtr(true), RetentionDays: intPtr(30), SuccessRetentionDays: intPtr(7), CanceledRetentionDays: intPtr(7),
		PreviewRetentionDays: intPtr(1), MaxInstancesPerTask: intPtr(2), MinKeepPerTask: intPtr(0),
	})
	if err != nil || !saved.Enabled {
		t.Fatalf("save: %+v %v", saved, err)
	}

	db := service.repo.db
	inherit := &Task{NodeType: TaskNodeTypeFile, Name: "inherit", ClusterID: 1, CreatedBy: 1}
	never := &Task{NodeType: TaskNodeTypeFile, Name: "never", ClusterID: 1, CreatedBy: 1,
		Definition: JSONMap{"job_cleanup": map[string]interface{}{"mode": "never"}}}
	custom := &Task{NodeType: TaskNodeTypeFile, Name: "custom", ClusterID: 1, CreatedBy: 1,
		Definition: JSONMap{"job_cleanup": map[string]interface{}{"mode": "custom", "success_retention_days": float64(1), "min_keep_per_task": float64(0)}}}
	for _, task := range []*Task{inherit, never, custom} {
		if err := db.Create(task).Error; err != nil {
			t.Fatalf("create task: %v", err)
		}
	}
	day := 24 * time.Hour
	oldSuccess := createCleanupJob(t, service, inherit.ID, RunTypeRun, JobStatusSuccess, 10*day)
	freshFailed := createCleanupJob(t, service, inherit.ID, RunTypeRun, JobStatusFailed, 10*day)
	oldRunning := createCleanupJob(t, service, inherit.ID, RunTypeRun, JobStatusRunning, 10*day)
	oldPreview := createCleanupJob(t, service, inherit.ID, RunTypePreview, JobStatusSuccess, 2*day)
	neverOld := createCleanupJob(t, service, never.ID, RunTypeRun, JobStatusSuccess, 100*day)
	customOld := createCleanupJob(t, service, custom.ID, RunTypeRun, JobStatusSuccess, 2*day)
	customFailed := createCleanupJob(t, service, custom.ID, RunTypeRun, JobStatusFailed, 100*day)

	dry, err := service.RunJobCleanupForActor(ctx, admin, true)
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if dry.Matched != 3 || dry.Deleted != 0 || dry.ByReason[JobCleanupReasonSuccess] != 2 || dry.ByReason[JobCleanupReasonPreview] != 1 {
		t.Fatalf("dry run = %+v", dry)
	}
	if len(remainingJobIDs(t, service)) != 7 {
		t.Fatalf("dry run must not delete")
	}

	result, err := service.RunJobCleanupForActor(ctx, admin, false)
	if err != nil || result.Deleted != 3 {
		t.Fatalf("run = %+v %v", result, err)
	}
	left := remainingJobIDs(t, service)
	for _, id := range []uint{oldSuccess.ID, oldPreview.ID, customOld.ID} {
		if left[id] {
			t.Fatalf("job %d should be deleted", id)
		}
	}
	for _, id := range []uint{freshFailed.ID, oldRunning.ID, neverOld.ID, customFailed.ID} {
		if !left[id] {
			t.Fatalf("job %d should be kept", id)
		}
	}
	settings, _ := service.GetJobCleanupSettings(ctx)
	if settings.LastRunAt == nil || settings.LastRunDeleted != 3 {
		t.Fatalf("last run not recorded: %+v", settings)
	}
}

func TestJobCleanupMaxInstancesKeepsNewest(t *testing.T) {
	service := newJobCleanupTestService(t)
	ctx := context.Background()
	if err := service.repo.SaveJobCleanupSettings(ctx, &JobCleanupSettings{Enabled: true, MaxInstancesPerTask: 2}); err != nil {
		t.Fatalf("save: %v", err)
	}
	task := &Task{NodeType: TaskNodeTypeFile, Name: "a", ClusterID: 1, CreatedBy: 1}
	if err := service.repo.db.Create(task).Error; err != nil {
		t.Fatalf("create task: %v", err)
	}
	oldest := createCleanupJob(t, service, task.ID, RunTypeRun, JobStatusSuccess, time.Hour)
	oldRunning := createCleanupJob(t, service, task.ID, RunTypeRun, JobStatusRunning, time.Hour)
	createCleanupJob(t, service, task.ID, RunTypeRun, JobStatusFailed, time.Hour)
	createCleanupJob(t, service, task.ID, RunTypeRun, JobStatusSuccess, time.Hour)

	result, err := service.runJobCleanup(ctx, false, 100)
	if err != nil || result.Deleted != 1 || result.ByReason[JobCleanupReasonMaxInstances] != 1 {
		t.Fatalf("run = %+v %v", result, err)
	}
	left := remainingJobIDs(t, service)
	if left[oldest.ID] || !left[oldRunning.ID] || len(left) != 3 {
		t.Fatalf("left = %v", left)
	}
}

func TestGetJobCleanupSettingsRequiresAdmin(t *testing.T) {
	service := newJobCleanupTestService(t)
	ctx := context.Background()
	if _, err := service.GetJobCleanupSettingsForActor(ctx, executionapp.Actor{UserID: 2}); !errors.Is(err, ErrJobCleanupPermissionDenied) {
		t.Fatalf("expected permission denied, got %v", err)
	}
	if _, err := service.GetJobCleanupSettingsForActor(ctx, executionapp.Actor{UserID: 1, IsAdmin: true}); err != nil {
		t.Fatalf("admin get: %v", err)
	}
}

func TestJobCleanupGeneralDaysStatusOverrideAndMinKeep(t *testing.T) {
	service := newJobCleanupTestService(t)
	ctx := context.Background()
	admin := executionapp.Actor{UserID: 1, IsAdmin: true}
	if _, _, err := service.SaveJobCleanupSettingsForActor(ctx, admin, &UpdateJobCleanupSettingsRequest{
		Enabled: boolPtr(true), RetentionDays: intPtr(10), PreviewRetentionDays: intPtr(0),
		MaxInstancesPerTask: intPtr(2), MinKeepPerTask: intPtr(3),
	}); !errors.Is(err, ErrInvalidJobCleanupRequest) {
		t.Fatalf("min keep above max err = %v", err)
	}
	if _, _, err := service.SaveJobCleanupSettingsForActor(ctx, admin, &UpdateJobCleanupSettingsRequest{
		Enabled: boolPtr(true), RetentionDays: intPtr(10), FailedRetentionDays: intPtr(30), CanceledRetentionDays: intPtr(0),
		PreviewRetentionDays: intPtr(0), MaxInstancesPerTask: intPtr(0), MinKeepPerTask: intPtr(2),
	}); err != nil {
		t.Fatalf("save: %v", err)
	}
	db := service.repo.db
	inherit := &Task{NodeType: TaskNodeTypeFile, Name: "inherit", ClusterID: 1, CreatedBy: 1}
	custom := &Task{NodeType: TaskNodeTypeFile, Name: "custom", ClusterID: 1, CreatedBy: 1,
		Definition: JSONMap{"job_cleanup": map[string]interface{}{"mode": "custom", "retention_days": float64(5), "min_keep_per_task": float64(0)}}}
	for _, task := range []*Task{inherit, custom} {
		if err := db.Create(task).Error; err != nil {
			t.Fatalf("create task: %v", err)
		}
	}
	day := 24 * time.Hour
	oldSuccess := createCleanupJob(t, service, inherit.ID, RunTypeRun, JobStatusSuccess, 20*day)
	failedWithinOverride := createCleanupJob(t, service, inherit.ID, RunTypeRun, JobStatusFailed, 20*day)
	canceledNeverByTime := createCleanupJob(t, service, inherit.ID, RunTypeRun, JobStatusCanceled, 50*day)
	olderSuccess := createCleanupJob(t, service, inherit.ID, RunTypeRun, JobStatusSuccess, 15*day)
	protectedA := createCleanupJob(t, service, inherit.ID, RunTypeRun, JobStatusSuccess, 12*day)
	protectedB := createCleanupJob(t, service, inherit.ID, RunTypeRun, JobStatusSuccess, 11*day)
	customSuccess := createCleanupJob(t, service, custom.ID, RunTypeRun, JobStatusSuccess, 6*day)
	customFailed := createCleanupJob(t, service, custom.ID, RunTypeRun, JobStatusFailed, 6*day)
	customFresh := createCleanupJob(t, service, custom.ID, RunTypeRun, JobStatusFailed, 2*day)

	result, err := service.runJobCleanup(ctx, false, 100)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if result.Deleted != 4 || result.ByReason[JobCleanupReasonSuccess] != 3 || result.ByReason[JobCleanupReasonFailed] != 1 {
		t.Fatalf("run = %+v", result)
	}
	left := remainingJobIDs(t, service)
	for _, job := range []*JobInstance{oldSuccess, olderSuccess, customSuccess, customFailed} {
		if left[job.ID] {
			t.Fatalf("job %d should be deleted", job.ID)
		}
	}
	for _, job := range []*JobInstance{failedWithinOverride, canceledNeverByTime, protectedA, protectedB, customFresh} {
		if !left[job.ID] {
			t.Fatalf("job %d should be kept", job.ID)
		}
	}
}

func TestJobCleanupMinKeepWinsOverTaskCapAndSkipsExternalJobs(t *testing.T) {
	service := newJobCleanupTestService(t)
	ctx := context.Background()
	admin := executionapp.Actor{UserID: 1, IsAdmin: true}
	if _, _, err := service.SaveJobCleanupSettingsForActor(ctx, admin, &UpdateJobCleanupSettingsRequest{
		Enabled: boolPtr(true), RetentionDays: intPtr(10), PreviewRetentionDays: intPtr(0),
		MaxInstancesPerTask: intPtr(0), MinKeepPerTask: intPtr(10),
	}); err != nil {
		t.Fatalf("save: %v", err)
	}
	custom := &Task{NodeType: TaskNodeTypeFile, Name: "custom", ClusterID: 1, CreatedBy: 1,
		Definition: JSONMap{"job_cleanup": map[string]interface{}{"mode": "custom", "retention_days": float64(0),
			"max_instances_per_task": float64(2), "min_keep_per_task": float64(3)}}}
	if err := service.repo.db.Create(custom).Error; err != nil {
		t.Fatalf("create task: %v", err)
	}
	day := 24 * time.Hour
	for i := 0; i < 5; i++ {
		createCleanupJob(t, service, custom.ID, RunTypeRun, JobStatusSuccess, time.Duration(5-i)*day)
	}
	externalA := createCleanupJob(t, service, 0, RunTypeRun, JobStatusSuccess, 20*day)
	externalB := createCleanupJob(t, service, 0, RunTypeRun, JobStatusFailed, 15*day)

	result, err := service.runJobCleanup(ctx, false, 100)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if result.Deleted != 4 || result.ByReason[JobCleanupReasonMaxInstances] != 2 {
		t.Fatalf("run = %+v", result)
	}
	left := remainingJobIDs(t, service)
	if left[externalA.ID] || left[externalB.ID] {
		t.Fatalf("expired external jobs should be deleted: %v", left)
	}
	if len(left) != 3 {
		t.Fatalf("custom task should keep its minimum of 3, left = %v", left)
	}
}

func TestJobCleanupFollowsDefaultDays(t *testing.T) {
	service := newJobCleanupTestService(t)
	service.SetDefaultRetentionDaysProvider(func(context.Context) (int, error) { return 5, nil })
	ctx := context.Background()
	admin := executionapp.Actor{UserID: 1, IsAdmin: true}
	if _, _, err := service.SaveJobCleanupSettingsForActor(ctx, admin, &UpdateJobCleanupSettingsRequest{
		Enabled: boolPtr(true), RetentionDays: intPtr(30), PreviewRetentionDays: intPtr(0),
		MaxInstancesPerTask: intPtr(0), MinKeepPerTask: intPtr(0), FollowDefaultDays: boolPtr(true),
	}); err != nil {
		t.Fatalf("save: %v", err)
	}
	settings, err := service.GetJobCleanupSettingsForActor(ctx, admin)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if !settings.FollowDefaultDays || settings.RetentionDays != 5 || settings.DefaultDays != 5 {
		t.Fatalf("unexpected settings: %+v", settings)
	}
	createCleanupJob(t, service, 0, RunTypeRun, JobStatusSuccess, 6*24*time.Hour)
	createCleanupJob(t, service, 0, RunTypeRun, JobStatusSuccess, 4*24*time.Hour)
	result, err := service.RunJobCleanupForActor(ctx, admin, true)
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if result.Matched != 1 {
		t.Fatalf("want 1 job older than the default 5 days, got %d", result.Matched)
	}
}
