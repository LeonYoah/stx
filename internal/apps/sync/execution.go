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
	"strconv"
	"strings"

	"github.com/LeonYoah/stx/internal/apps/audit"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
)

const syncExecutionModule = "sync"

// ExecutionRequest 保存一次同步写操作的非敏感请求元数据。
// ExecutionRequest stores non-sensitive request metadata for one sync write operation.
type ExecutionRequest struct {
	RequestID      string
	IdempotencyKey string
	RequestHash    string
	ClientType     string
}

// ListJobsForActor 按当前用户归属列出作业，管理员或具备任务查看权限的用户可查看任务历史。
// ListJobsForActor lists jobs owned by the current user, while administrators or users with task view access may view task job history.
func (s *Service) ListJobsForActor(ctx context.Context, actor executionapp.Actor, filter *JobFilter) ([]*JobInstance, int64, error) {
	if filter == nil {
		filter = &JobFilter{}
	} else {
		clone := *filter
		filter = &clone
	}
	// 可见范围与 GetJob 一致：自己创建的作业 + 可查看任务下的作业（见 scopeJobFilterForActor）。
	// Visibility matches GetJob: own jobs plus jobs under viewable tasks (see scopeJobFilterForActor).
	if err := s.scopeJobFilterForActor(ctx, actor, filter); err != nil {
		return nil, 0, err
	}
	return s.ListJobs(ctx, filter)
}

func (s *Service) getJobInstanceForActor(ctx context.Context, actor executionapp.Actor, id uint) (*JobInstance, error) {
	instance, err := s.repo.GetJobInstanceByID(ctx, id)
	if err != nil {
		return nil, err
	}
	perms := s.loadJobPermissions(ctx, actor, instance)
	if !perms.CanView {
		return nil, ErrJobInstanceNotFound
	}
	applyJobPermissions(instance, perms)
	return instance, nil
}

func (s *Service) getJobInstanceForActorCached(ctx context.Context, actor executionapp.Actor, id uint) (*JobInstance, error) {
	if cached, ok := s.jobStatusCache.get(id); ok {
		perms := s.loadJobPermissions(ctx, actor, cached)
		if !perms.CanView {
			return nil, ErrJobInstanceNotFound
		}
		applyJobPermissions(cached, perms)
		return cached, nil
	}
	instance, err := s.repo.GetJobInstanceByID(ctx, id)
	if err != nil {
		return nil, err
	}
	s.jobStatusCache.set(instance)
	perms := s.loadJobPermissions(ctx, actor, instance)
	if !perms.CanView {
		return nil, ErrJobInstanceNotFound
	}
	applyJobPermissions(instance, perms)
	return instance, nil
}

func (s *Service) GetJobForActor(ctx context.Context, actor executionapp.Actor, id uint, fresh bool, watchOpts ...bool) (*JobInstance, error) {
	if err := s.enforceSchedulerScope(ctx, 0, id); err != nil {
		return nil, err
	}
	watch := true
	if len(watchOpts) > 0 {
		watch = watchOpts[0]
	}
	var (
		instance *JobInstance
		err      error
	)
	if !fresh && !watch {
		instance, err = s.getJobInstanceForActorCached(ctx, actor, id)
	} else {
		instance, err = s.getJobInstanceForActor(ctx, actor, id)
	}
	if err != nil {
		return nil, err
	}
	if watch {
		s.markJobWatched(instance.ID)
	}
	if fresh {
		refreshed, refreshErr := s.refreshJobInstance(ctx, instance)
		s.decorateJobRuntime(refreshed)
		return refreshed, refreshErr
	}
	s.decorateJobRuntime(instance)
	return instance, nil
}

// GetJobLogsForActor 在权限检查后读取作业日志。
// GetJobLogsForActor reads job logs after enforcing permission.
func (s *Service) GetJobLogsForActor(ctx context.Context, actor executionapp.Actor, id uint, offset string, limitBytes int, keyword, level string) (*JobLogsResult, error) {
	if _, err := s.getJobInstanceForActor(ctx, actor, id); err != nil {
		return nil, err
	}
	s.markJobWatched(id)
	return s.GetJobLogs(ctx, id, offset, limitBytes, keyword, level)
}

// GetPreviewSnapshotForActor 在权限检查后读取预览结果。
// GetPreviewSnapshotForActor reads a preview snapshot after enforcing permission.
func (s *Service) GetPreviewSnapshotForActor(ctx context.Context, actor executionapp.Actor, id uint, tablePath string) (*PreviewSnapshot, error) {
	if _, err := s.getJobInstanceForActor(ctx, actor, id); err != nil {
		return nil, err
	}
	return s.GetPreviewSnapshot(ctx, id, tablePath)
}

// GetJobCheckpointSnapshotForActor 在权限检查后读取 Checkpoint 信息。
// GetJobCheckpointSnapshotForActor reads checkpoint data after enforcing permission.
func (s *Service) GetJobCheckpointSnapshotForActor(ctx context.Context, actor executionapp.Actor, id uint, pipelineID *int, limit int, status string) (*CheckpointSnapshot, error) {
	if _, err := s.getJobInstanceForActor(ctx, actor, id); err != nil {
		return nil, err
	}
	return s.GetJobCheckpointSnapshot(ctx, id, pipelineID, limit, status)
}

// CancelJobForActor 在权限检查后请求取消作业，权限见 EvaluateJobPermissions。
// CancelJobForActor requests cancellation after the EvaluateJobPermissions check.
func (s *Service) CancelJobForActor(ctx context.Context, actor executionapp.Actor, id uint, stopWithSavepoint bool) (*JobInstance, error) {
	if err := s.enforceSchedulerScope(ctx, 0, id); err != nil {
		return nil, err
	}
	instance, err := s.getJobInstanceForActor(ctx, actor, id)
	if err != nil {
		return nil, err
	}
	if !instance.CanStop {
		return nil, ErrTaskPermissionDenied
	}
	return s.CancelJob(ctx, id, stopWithSavepoint)
}

// PreviewTaskForActor 检查运行权限后启动预览任务。
func (s *Service) PreviewTaskForActor(ctx context.Context, actor executionapp.Actor, id uint, opts *PreviewTaskRequest, request ExecutionRequest) (*JobInstance, error) {
	task, err := s.repo.GetTaskByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !task.CanUserRun(uint(actor.UserID), actor.IsAdmin) {
		return nil, ErrTaskReadOnly
	}
	return s.PreviewTaskWithExecution(ctx, id, uint(actor.UserID), opts, request)
}

// SubmitTaskForActor 检查运行权限后提交运行任务。
func (s *Service) SubmitTaskForActor(ctx context.Context, actor executionapp.Actor, id uint, draft *TaskDraftPayload, request ExecutionRequest) (*JobInstance, error) {
	return s.SubmitTaskForActorWithOptions(ctx, actor, id, &SubmitOptions{Draft: draft}, request)
}

// SubmitTaskForActorWithOptions 在权限和调度令牌校验后提交或接管作业。
// SubmitTaskForActorWithOptions submits or attaches after permission and scheduler-token checks.
func (s *Service) SubmitTaskForActorWithOptions(ctx context.Context, actor executionapp.Actor, id uint, opts *SubmitOptions, request ExecutionRequest) (*JobInstance, error) {
	task, err := s.repo.GetTaskByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !task.CanUserRun(uint(actor.UserID), actor.IsAdmin) {
		return nil, ErrTaskReadOnly
	}
	if opts == nil {
		opts = &SubmitOptions{}
	}
	return s.SubmitTaskWithExecutionOptions(ctx, id, uint(actor.UserID), opts, request)
}

// PreviewTaskWithExecution 创建公共执行记录后启动预览任务。
// PreviewTaskWithExecution starts a preview task after creating its shared execution record.
func (s *Service) PreviewTaskWithExecution(ctx context.Context, id, createdBy uint, opts *PreviewTaskRequest, request ExecutionRequest) (*JobInstance, error) {
	return s.runWithExecution(ctx, createdBy, "sync.task.preview", executionapp.RiskLevelR0, request, func(runCtx context.Context) (*JobInstance, error) {
		return s.PreviewTask(runCtx, id, createdBy, opts)
	})
}

// SubmitTaskWithExecution 创建公共执行记录后提交运行任务。
// SubmitTaskWithExecution submits a run task after creating its shared execution record.
func (s *Service) SubmitTaskWithExecution(ctx context.Context, id, createdBy uint, draft *TaskDraftPayload, request ExecutionRequest) (*JobInstance, error) {
	return s.SubmitTaskWithExecutionOptions(ctx, id, createdBy, &SubmitOptions{Draft: draft}, request)
}

// SubmitTaskWithExecutionOptions 先尝试按 external_ref 接管，未命中再创建公共执行记录并提交。
// SubmitTaskWithExecutionOptions attaches by external_ref when possible, otherwise creates a shared execution and submits.
func (s *Service) SubmitTaskWithExecutionOptions(ctx context.Context, id, createdBy uint, opts *SubmitOptions, request ExecutionRequest) (*JobInstance, error) {
	if err := s.enforceSchedulerScope(ctx, id, 0); err != nil {
		return nil, err
	}
	if attached, err := s.attachExternalRef(ctx, opts.externalRef()); err != nil {
		return nil, err
	} else if attached != nil {
		return attached, nil
	}
	// 接管等待（上面）仍可被调用方取消；进入提交后与请求解绑，保证引擎收到的提交一定落库并绑定执行记录。
	// The attach wait above stays cancellable; once submitting, detach from the request so a submit the engine may
	// have received is always persisted and bound to its execution record.
	ctx = context.WithoutCancel(ctx)
	return s.runWithExecution(ctx, createdBy, "sync.task.submit", executionapp.RiskLevelR1, request, func(runCtx context.Context) (*JobInstance, error) {
		return s.submitNewTask(runCtx, id, createdBy, opts)
	})
}

func (s *Service) RecoverJobWithExecution(ctx context.Context, sourceJobID, createdBy uint, draft *TaskDraftPayload, request ExecutionRequest) (*JobInstance, error) {
	return s.RecoverJobWithExecutionOptions(ctx, sourceJobID, createdBy, &RecoverJobOptions{Draft: draft}, request)
}

func (s *Service) RecoverJobWithExecutionOptions(ctx context.Context, sourceJobID, createdBy uint, opts *RecoverJobOptions, request ExecutionRequest) (*JobInstance, error) {
	ctx = context.WithoutCancel(ctx)
	return s.runWithExecution(ctx, createdBy, "sync.job.recover", executionapp.RiskLevelR1, request, func(runCtx context.Context) (*JobInstance, error) {
		return s.RecoverJobWithOptions(runCtx, sourceJobID, createdBy, opts)
	})
}

func (s *Service) runWithExecution(ctx context.Context, ownerUserID uint, operationID string, risk executionapp.RiskLevel, request ExecutionRequest, run func(context.Context) (*JobInstance, error)) (*JobInstance, error) {
	if s.executionService == nil {
		return run(ctx)
	}
	item, created, err := s.executionService.Create(ctx, executionapp.CreateInput{
		OperationID:    operationID,
		OwnerUserID:    uint64(ownerUserID),
		ActorType:      executionActorType(ownerUserID),
		Module:         syncExecutionModule,
		RequestID:      strings.TrimSpace(request.RequestID),
		IdempotencyKey: strings.TrimSpace(request.IdempotencyKey),
		RequestHash:    strings.TrimSpace(request.RequestHash),
		RiskLevel:      risk,
		Status:         executionapp.StatusPending,
		Cancellable:    true,
		ClientType:     strings.TrimSpace(request.ClientType),
	})
	if err != nil {
		return nil, err
	}
	if !created {
		return s.jobForExistingExecution(ctx, item, ownerUserID)
	}

	runCtx := audit.WithCommandMetadata(ctx, audit.CommandMetadata{
		RequestID:   request.RequestID,
		ExecutionID: item.ExecutionID,
		OwnerUserID: ownerUserID,
		ClientType:  strings.TrimSpace(request.ClientType),
	})
	job, runErr := run(runCtx)
	if runErr != nil {
		errorCode, errorMessage := syncExecutionFailureFields(runErr)
		_ = s.executionService.Transition(ctx, item.ExecutionID, executionapp.StatusPending, executionapp.StatusFailed, map[string]any{
			"cancellable":   false,
			"error_code":    errorCode,
			"error_message": errorMessage,
		})
		return nil, runErr
	}
	if job == nil {
		return nil, ErrJobInstanceNotFound
	}
	job.ExecutionID = item.ExecutionID
	if err := s.repo.UpdateJobInstance(ctx, job); err != nil {
		return nil, err
	}
	if err := s.executionService.BindModuleRef(ctx, item.ExecutionID, strconv.FormatUint(uint64(job.ID), 10)); err != nil {
		return nil, err
	}
	auditUpdates := map[string]any{
		"job_id": job.ID,
	}
	if job.EngineJobID != "" {
		auditUpdates["engine_job_id"] = job.EngineJobID
	}
	if job.PlatformJobID != "" {
		auditUpdates["platform_job_id"] = job.PlatformJobID
	}
	if engineURL, ok := job.SubmitSpec["engine_url"].(string); ok && engineURL != "" {
		auditUpdates["engine_url"] = engineURL
	}
	if engineMethod, ok := job.SubmitSpec["engine_method"].(string); ok && engineMethod != "" {
		auditUpdates["engine_method"] = engineMethod
	}
	if engineBaseURL, ok := job.SubmitSpec["engine_base_url"].(string); ok && engineBaseURL != "" {
		auditUpdates["engine_base_url"] = engineBaseURL
	}
	if apiMode, ok := job.SubmitSpec["engine_api_mode"].(string); ok && apiMode != "" {
		auditUpdates["engine_api_mode"] = apiMode
	}
	_ = s.executionService.EnrichAuditDetails(ctx, item.ExecutionID, auditUpdates)
	if err := s.syncExecutionFromJob(ctx, job); err != nil {
		return nil, err
	}
	return job, nil
}

func (s *Service) jobForExistingExecution(ctx context.Context, item *executionapp.Execution, ownerUserID uint) (*JobInstance, error) {
	if item == nil || strings.TrimSpace(item.ModuleRef) == "" {
		return nil, ErrJobStatusChanged
	}
	id, err := strconv.ParseUint(item.ModuleRef, 10, 64)
	if err != nil {
		return nil, ErrJobInstanceNotFound
	}
	return s.repo.GetJobInstanceByIDForOwner(ctx, uint(id), ownerUserID, false)
}

func executionActorType(ownerUserID uint) executionapp.ActorType {
	if ownerUserID == 0 {
		return executionapp.ActorTypeSystem
	}
	return executionapp.ActorTypeUser
}

func (s *Service) syncExecutionFromJob(ctx context.Context, job *JobInstance) error {
	if s.executionService == nil || job == nil || strings.TrimSpace(job.ExecutionID) == "" {
		return nil
	}
	ctx = withSyncTransitionSource(ctx, job)
	actor := executionapp.Actor{UserID: uint64(job.CreatedBy), IsAdmin: job.CreatedBy == 0}
	item, err := s.executionService.Get(ctx, actor, job.ExecutionID)
	if err != nil {
		return err
	}
	target := executionStatusFromJob(job.Status)
	if (item.Status == executionapp.StatusCancelling || item.Status == executionapp.StatusCancelRequested) && target == executionapp.StatusSucceeded {
		target = executionapp.StatusCancelled
	}
	if item.Status == target {
		return nil
	}
	// 公共执行终态不可逆；忽略作业刷新过程中迟到的非终态结果。
	// Shared execution terminal states are immutable; ignore stale non-terminal job refreshes.
	if executionapp.IsTerminal(item.Status) {
		return nil
	}
	// 忽略运行时查询返回的已过期早期状态，避免只读接口触发反向迁移错误。
	// Ignore stale earlier runtime states so read-only requests do not trigger reverse-transition errors.
	if staleExecutionRefresh(item.Status, target) {
		return nil
	}
	updates := map[string]any{
		"progress":           executionProgressFromJob(job.Status),
		"cancellable":        !isFinalNormalizedJobStatus(job.Status),
		"cancellable_reason": "",
		"result_ref":         fmt.Sprintf("sync/jobs/%d", job.ID),
	}
	if job.Status == JobStatusFailed {
		updates["error_code"] = "sync_job_failed"
		updates["error_message"] = "sync job failed"
	}
	for item.Status != target {
		next, ok := nextExecutionStatus(item.Status, target)
		if !ok {
			return executionapp.ErrInvalidTransition
		}
		if err := s.executionService.Transition(ctx, item.ExecutionID, item.Status, next, updates); err != nil {
			return err
		}
		item.Status = next
	}
	return nil
}

func staleExecutionRefresh(current, target executionapp.Status) bool {
	switch current {
	case executionapp.StatusRunning:
		return target == executionapp.StatusPending
	case executionapp.StatusCancelRequested:
		return target == executionapp.StatusPending
	case executionapp.StatusCancelling:
		return target == executionapp.StatusPending || target == executionapp.StatusRunning || target == executionapp.StatusCancelRequested
	default:
		return false
	}
}

func nextExecutionStatus(current, target executionapp.Status) (executionapp.Status, bool) {
	if executionapp.CanTransition(current, target) {
		return target, true
	}
	switch current {
	case executionapp.StatusPending:
		if target == executionapp.StatusCancelling || target == executionapp.StatusCancelled {
			return executionapp.StatusCancelRequested, true
		}
		if target == executionapp.StatusSucceeded || target == executionapp.StatusTimedOut {
			return executionapp.StatusRunning, true
		}
	case executionapp.StatusRunning:
		if target == executionapp.StatusCancelling || target == executionapp.StatusCancelled {
			return executionapp.StatusCancelRequested, true
		}
	case executionapp.StatusCancelRequested:
		if target == executionapp.StatusCancelled {
			return executionapp.StatusCancelling, true
		}
	case executionapp.StatusCancelling:
		if target == executionapp.StatusSucceeded || target == executionapp.StatusCancelled {
			return executionapp.StatusCancelled, true
		}
	}
	return "", false
}

func executionStatusFromJob(status JobStatus) executionapp.Status {
	switch status {
	case JobStatusPending:
		return executionapp.StatusPending
	case JobStatusCancelRequested:
		return executionapp.StatusCancelRequested
	case JobStatusCancelling, JobStatusDoingSavepoint:
		return executionapp.StatusCancelling
	case JobStatusCanceled:
		return executionapp.StatusCancelled
	case JobStatusSuccess:
		return executionapp.StatusSucceeded
	case JobStatusFailed:
		return executionapp.StatusFailed
	default:
		return executionapp.StatusRunning
	}
}

func executionProgressFromJob(status JobStatus) int {
	switch status {
	case JobStatusPending:
		return 0
	case JobStatusSuccess, JobStatusFailed, JobStatusCanceled:
		return 100
	case JobStatusCancelRequested:
		return 50
	case JobStatusCancelling, JobStatusDoingSavepoint:
		return 75
	default:
		return 10
	}
}

// RequestCancel 实现公共执行协议的同步任务真实取消入口。
// RequestCancel implements the real cancellation entry for sync jobs under the shared execution contract.
func (s *Service) RequestCancel(ctx context.Context, item *executionapp.Execution, _ executionapp.Actor) (executionapp.CancelResult, error) {
	if item == nil || strings.TrimSpace(item.ModuleRef) == "" {
		return executionapp.CancelResult{}, ErrJobInstanceNotFound
	}
	id, err := strconv.ParseUint(item.ModuleRef, 10, 64)
	if err != nil {
		return executionapp.CancelResult{}, ErrJobInstanceNotFound
	}
	job, err := s.CancelJob(ctx, uint(id), false)
	if err != nil {
		return executionapp.CancelResult{}, err
	}
	return executionapp.CancelResult{
		Status:            executionStatusFromJob(job.Status),
		Cancellable:       !isFinalNormalizedJobStatus(job.Status),
		CancellableReason: "",
	}, nil
}

func withSyncTransitionSource(ctx context.Context, job *JobInstance) context.Context {
	source := executionapp.TriggerSourceFromContext(ctx)
	if source == "" {
		source = executionapp.TriggerSourceRequest
	}
	// 仅在对账写入时把 ds: 作业标成 Dolphin Worker；用户请求路径保持 request。
	// Only mark ds: jobs as Dolphin Worker on reconciler writes; user request paths stay request.
	if source == executionapp.TriggerSourceReconciler && job != nil {
		if _, _, ok := parseDolphinExternalRef(job.ExternalRef); ok {
			source = executionapp.TriggerSourceDolphinWorker
		}
	}
	return executionapp.WithTriggerSource(ctx, source)
}

func syncExecutionFailureFields(err error) (code, message string) {
	if err == nil {
		return "sync_operation_failed", "sync operation failed"
	}
	message = strings.TrimSpace(err.Error())
	if message == "" {
		message = "sync operation failed"
	}
	switch {
	case errors.Is(err, ErrTaskNotPublished):
		return "task_not_published", message
	case errors.Is(err, ErrTaskNotFound):
		return "task_not_found", message
	case errors.Is(err, ErrTaskArchived):
		return "task_archived", message
	case errors.Is(err, ErrTaskPermissionDenied), errors.Is(err, ErrTaskReadOnly):
		return "task_permission_denied", message
	default:
		return "sync_operation_failed", message
	}
}

// ForceStopJobForActor 在权限检查后强制结束作业，权限见 EvaluateJobPermissions 的 CanForceStop。
// ForceStopJobForActor force-ends a job after the CanForceStop check in EvaluateJobPermissions.
func (s *Service) ForceStopJobForActor(ctx context.Context, actor executionapp.Actor, id uint) (*JobInstance, error) {
	if err := s.enforceSchedulerScope(ctx, 0, id); err != nil {
		return nil, err
	}
	instance, err := s.getJobInstanceForActor(ctx, actor, id)
	if err != nil {
		return nil, err
	}
	if !instance.CanForceStop {
		return nil, ErrTaskPermissionDenied
	}
	return s.ForceStopJob(ctx, id)
}
