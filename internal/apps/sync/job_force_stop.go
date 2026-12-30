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
	"slices"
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

func (s *Service) saveStopResult(ctx context.Context, instance *JobInstance, expected []JobStatus, apply func(*JobInstance) map[string]any) error {
	requestTime := stringValue(instance.ResultPreview, cancelRequestedAtKey)
	for attempt := 0; ; attempt++ {
		updates := apply(instance)
		err := s.repo.updateObservedJob(ctx, instance, expected, applyJobDerivedUpdates(instance, updates))
		if instance.Source != JobSourceExternal || !errors.Is(err, ErrJobStatusChanged) || attempt >= 3 {
			return err
		}
		current, err := s.repo.GetJobInstanceByID(ctx, instance.ID)
		if err != nil {
			return err
		}
		if current.Source != JobSourceExternal || current.TaskID != 0 || current.ClusterID != instance.ClusterID || current.EngineJobID != instance.EngineJobID ||
			current.ExternalNextID != nil || current.ExternalRunPending || !trustedRunStart(ctx, current) || runStart(current) != runStart(instance) ||
			!slices.Contains(expected, current.Status) || stringValue(current.ResultPreview, cancelRequestedAtKey) != requestTime {
			return ErrJobStatusChanged
		}
		*instance = *current
	}
}

func (s *Service) ForceStopJob(ctx context.Context, id uint) (*JobInstance, error) {
	ctx = context.WithoutCancel(ctx)
	instance, err := s.repo.GetJobInstanceByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if isFinalNormalizedJobStatus(instance.Status) {
		return nil, ErrJobAlreadyFinished
	}
	if err := s.verifyExternalRun(ctx, instance); err != nil {
		return nil, err
	}
	s.bestEffortEngineStop(ctx, instance)
	var previousStatus JobStatus
	now := time.Now().UTC()
	err = s.saveStopResult(ctx, instance, forceStopActiveStatuses, func(instance *JobInstance) map[string]any {
		previousStatus = instance.Status
		instance.Status = JobStatusCanceled
		instance.FinishedAt = &now
		instance.ErrorMessage = ""
		instance.ResultPreview = mergeJobRuntimeInfo(instance.ResultPreview, &EngineJobInfo{
			JobID:        instance.EngineJobID,
			JobName:      strings.TrimSpace(stringValue(instance.SubmitSpec, "job_name")),
			JobStatus:    "CANCELED",
			FinishedTime: now.Format(time.RFC3339),
		})
		if instance.Source == JobSourceExternal {
			instance.ExternalRunPending = true
			delete(instance.ResultPreview, "force_stop_verified")
		}
		instance.ResultPreview[forceStoppedAtKey] = now.Format(time.RFC3339)
		s.archiveApplicationTerminalSnapshots(ctx, instance, "")
		return map[string]any{
			"external_run_pending": instance.ExternalRunPending,
			"status":               instance.Status,
			"finished_at":          instance.FinishedAt,
			"result_preview":       instance.ResultPreview,
			"error_message":        "",
		}
	})
	if err != nil {
		if instance.Source != JobSourceExternal && errors.Is(err, ErrJobStatusChanged) {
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
	if err := s.syncExecutionFromJob(ctx, instance); err != nil {
		logger.WarnF(ctx, "[Sync] force stop: sync execution failed: job=%d err=%v", instance.ID, err)
	}
	return instance, nil
}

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
