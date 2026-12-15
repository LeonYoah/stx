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
	"strings"
	"time"

	clusterapp "github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/logger"
)

const (
	forceStoppedAtKey      = "force_stopped_at"
	forceStopEngineTimeout = 10 * time.Second
)

var forceStopActiveStatuses = []JobStatus{
	JobStatusPending, JobStatusRunning, JobStatusCancelRequested, JobStatusCancelling,
	JobStatusDoingSavepoint, JobStatusFailing,
}

// ForceStopJob 尽力向引擎再发一次普通停止，无论结果如何都把作业记为已取消，用于引擎无响应、作业卡在停止中等场景。
// 引擎侧作业可能仍在运行，需要用户到集群确认。
// ForceStopJob makes a best-effort plain stop on the engine, then marks the job canceled whatever the outcome; it is
// for an unresponsive engine or a job stuck stopping. The engine-side job may still run, so users must check the cluster.
func (s *Service) ForceStopJob(ctx context.Context, id uint) (*JobInstance, error) {
	ctx = context.WithoutCancel(ctx)
	instance, err := s.repo.GetJobInstanceByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if isFinalNormalizedJobStatus(instance.Status) {
		return nil, ErrJobAlreadyFinished
	}
	s.bestEffortEngineStop(ctx, instance)
	previousStatus := instance.Status

	now := time.Now().UTC()
	instance.Status = JobStatusCanceled
	instance.FinishedAt = &now
	instance.ErrorMessage = ""
	instance.ResultPreview = mergeJobRuntimeInfo(instance.ResultPreview, &EngineJobInfo{
		JobID:        instance.EngineJobID,
		JobName:      strings.TrimSpace(stringValue(instance.SubmitSpec, "job_name")),
		JobStatus:    "CANCELED",
		FinishedTime: now.Format(time.RFC3339),
	})
	instance.ResultPreview[forceStoppedAtKey] = now.Format(time.RFC3339)
	// 快照要在写库前采集，才能随 result_preview 一起落库。
	// Snapshots must be captured before the write so they persist with result_preview.
	s.archiveApplicationTerminalSnapshots(ctx, instance, "")
	if err := s.repo.UpdateJobStatus(ctx, instance.ID, forceStopActiveStatuses, applyJobDerivedUpdates(instance, map[string]any{
		"status":         instance.Status,
		"finished_at":    instance.FinishedAt,
		"result_preview": instance.ResultPreview,
		"error_message":  "",
	})); err != nil {
		if errors.Is(err, ErrJobStatusChanged) {
			return s.repo.GetJobInstanceByID(ctx, id)
		}
		return nil, err
	}
	if isApplicationJob(instance) {
		s.untrackFastReconcileAppJob(instance.ID)
		if ephID := uintValue(instance.SubmitSpec, submitSpecEphemeralClusterID); ephID > 0 && s.appClusterProvider != nil {
			_ = s.appClusterProvider.UpdateEphemeralAppClusterStatus(ctx, ephID, clusterapp.ClusterStatusStopped, "", "", &now)
		}
	}
	s.forgetCDCDelayJob(instance.ID)
	s.reportJobTransition(ctx, instance, previousStatus)
	if err := s.syncPreviewSessionTerminalState(ctx, instance); err != nil {
		logger.WarnF(ctx, "[Sync] force stop: sync preview session failed: job=%d err=%v", instance.ID, err)
	}
	logger.WarnF(ctx, "[Sync] job force stopped: job=%d task=%d engine_job_id=%s", instance.ID, instance.TaskID, instance.EngineJobID)
	// 作业已落为终态，执行记录同步失败不能让请求报错，否则用户会以为没停掉。
	// The job is already terminal; failing the request on an execution sync error would suggest it was not stopped.
	if err := s.syncExecutionFromJob(ctx, instance); err != nil {
		logger.WarnF(ctx, "[Sync] force stop: sync execution failed: job=%d err=%v", instance.ID, err)
	}
	return instance, nil
}

// bestEffortEngineStop 在限定时间内发送普通停止并忽略错误；强制停止不依赖它的结果。
// bestEffortEngineStop sends a plain stop within a time limit and ignores errors; force stop never depends on it.
func (s *Service) bestEffortEngineStop(ctx context.Context, instance *JobInstance) {
	stopCtx, cancel := context.WithTimeout(ctx, forceStopEngineTimeout)
	defer cancel()
	var err error
	switch {
	case submitSpecExecutionMode(instance.SubmitSpec) == "local":
		err = s.stopLocalJob(stopCtx, instance)
	case isApplicationJob(instance):
		if backend, template := s.applicationBackendForJob(stopCtx, instance); backend != nil && template != nil {
			_, err = backend.Cancel(stopCtx, template, instance, false)
		}
	case s.engineClient != nil && strings.TrimSpace(instance.EngineJobID) != "":
		if endpoint := s.resolveJobEngineEndpoint(stopCtx, instance); endpoint != nil {
			err = s.engineClient.StopJob(stopCtx, endpoint, instance.EngineJobID, false)
		}
	}
	if err != nil {
		logger.WarnF(ctx, "[Sync] force stop: engine stop failed, marking canceled anyway: job=%d err=%v", instance.ID, err)
	}
}
