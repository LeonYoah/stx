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
	"strings"
	"time"

	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/logger"
)

func engineListItemToInfo(item *EngineJobListItem) *EngineJobInfo {
	if item == nil {
		return nil
	}
	return &EngineJobInfo{
		JobID:        item.JobID,
		JobName:      item.JobName,
		JobStatus:    item.JobStatus,
		CreateTime:   item.CreateTime,
		FinishedTime: item.FinishedTime,
		ErrorMsg:     item.ErrorMsg,
		JobDag:       item.JobDag,
		Metrics:      item.Metrics,
	}
}

func (s *Service) recordJobSyncFailure(ctx context.Context, instance *JobInstance) {
	if s == nil || s.repo == nil || instance == nil {
		return
	}
	instance.SyncFailCount++
	state := JobSyncStateDegraded
	if instance.SyncFailCount >= 3 {
		state = JobSyncStateStale
	}
	instance.SyncState = state
	if instance.Source == JobSourceExternal {
		if !instance.ExternalRunPending && instance.ExternalNextID == nil {
			_ = s.repo.updateObservedJob(ctx, instance, []JobStatus{instance.Status}, map[string]any{"sync_state": state, "sync_fail_count": instance.SyncFailCount})
		}
		return
	}
	_ = s.repo.UpdateJobSyncMetadata(ctx, instance.ID, map[string]any{
		"sync_state":      state,
		"sync_fail_count": instance.SyncFailCount,
	})
}

func (s *Service) applyEngineJobInfoUpdate(ctx context.Context, instance *JobInstance, info *EngineJobInfo) (*JobInstance, error) {
	return s.applyObservedInfo(ctx, instance, info, false)
}

func (s *Service) applyConfirmedExternalRun(ctx context.Context, instance *JobInstance, info *EngineJobInfo) (*JobInstance, error) {
	instance.ExternalRunPending = false
	return s.applyObservedInfo(ctx, instance, info, true)
}

func (s *Service) applyObservedInfo(ctx context.Context, instance *JobInstance, info *EngineJobInfo, confirmed bool) (*JobInstance, error) {
	if instance == nil {
		return nil, nil
	}
	if info == nil {
		return instance, nil
	}
	if !s.acceptEngineRun(ctx, instance, info) {
		return instance, nil
	}
	submitConfirmed := false
	if submitOutcomeIsUnknown(instance) {
		status := strings.TrimSpace(info.JobStatus)
		if status == "" {
			return instance, nil
		}
		if isRecoverRun(instance) && isFinalEngineJobStatus(status) && submitOutcomePending(instance, time.Now()) {
			return instance, nil
		}
		markSubmitOutcome(instance, submitOutcomeConfirmed, time.Now())
		submitConfirmed = true
	}
	previousStatus := instance.Status
	updates := prepareEngineUpdate(ctx, instance, info, submitConfirmed)
	if confirmed {
		updates["external_run_pending"] = false
		updates["started_at"] = instance.StartedAt
	}
	if err := s.repo.updateObservedJob(ctx, instance, []JobStatus{previousStatus}, updates); err != nil {
		if errors.Is(err, ErrJobStatusChanged) {
			return s.repo.GetJobInstanceByID(ctx, instance.ID)
		}
		return nil, err
	}
	if instance.Source == JobSourceExternal {
		if err := s.assignExternalEvents(ctx, instance, confirmed); err != nil {
			logger.WarnF(ctx, "[Sync] external event assignment failed: job=%d err=%v", instance.ID, err)
		}
	}
	s.reportJobTransition(ctx, instance, previousStatus)
	if isFinalNormalizedJobStatus(instance.Status) {
		var finalMetrics map[string]interface{}
		if info != nil {
			finalMetrics = info.Metrics
		}
		getJobPrometheusExporter().observeJobMetrics(instance, finalMetrics)
	} else {
		if info != nil && info.Metrics != nil {
			getJobPrometheusExporter().observeJobMetrics(instance, info.Metrics)
		}
		if delay := s.jobCDCDelay(instance.ID); delay != nil {
			getJobPrometheusExporter().observeCDCDelay(instance, float64(delay.LatestMs)/1000.0)
		}
	}
	if err := s.syncPreviewSessionTerminalState(ctx, instance); err != nil {
		return nil, err
	}
	reconcileCtx := executionapp.WithTriggerSource(ctx, executionapp.TriggerSourceReconciler)
	if err := s.syncExecutionFromJob(reconcileCtx, instance); err != nil {
		return nil, err
	}
	return instance, nil
}

func prepareEngineUpdate(ctx context.Context, instance *JobInstance, info *EngineJobInfo, submitConfirmed bool) map[string]any {
	previousStatus := instance.Status
	rawEngineStatus := strings.TrimSpace(info.JobStatus)
	var observedStatus JobStatus
	if rawEngineStatus == "" {
		if previousStatus == JobStatusCancelRequested || previousStatus == JobStatusCancelling {
			observedStatus = JobStatusCanceled
		} else {
			observedStatus = previousStatus
		}
	} else {
		observedStatus = normalizeJobStatus(rawEngineStatus)
		if previousStatus == JobStatusCancelRequested || previousStatus == JobStatusCancelling || previousStatus == JobStatusDoingSavepoint {
			if observedStatus == JobStatusPending || observedStatus == JobStatusRunning || observedStatus == JobStatusFailing {
				if isCancelOverdue(instance, time.Now()) {
					if instance.ResultPreview == nil {
						instance.ResultPreview = JSONMap{}
					}
					instance.ResultPreview[cancelOutcomeKey] = cancelOutcomeReverted
				} else {
					observedStatus = previousStatus
				}
			} else if observedStatus == JobStatusSuccess && instance.Source != JobSourceExternal {
				observedStatus = JobStatusCanceled
			}
		}
	}
	if previousStatus == JobStatusRunning && observedStatus == JobStatusPending {
		observedStatus = previousStatus
	}
	if isFinalNormalizedJobStatus(previousStatus) && !externalForceStopUnconfirmed(instance) {
		observedStatus = previousStatus
	}
	forceVerified := externalForceStopUnconfirmed(instance)
	if forceVerified {
		instance.ResultPreview["force_stop_verified"] = true
		delete(instance.ResultPreview, "finished_time")
		instance.ExternalRunPending = false
	}
	instance.Status = observedStatus
	instance.ResultPreview = mergeJobRuntimeInfo(instance.ResultPreview, info)
	submitSpecChanged := false
	if instance.Source == JobSourceExternal && strings.TrimSpace(instance.JobMode) == "" {
		if mode := externalJobMode(info.JobDag); mode != "" {
			instance.JobMode = mode
			if instance.SubmitSpec == nil {
				instance.SubmitSpec = JSONMap{}
			}
			instance.SubmitSpec["mode"] = mode
			submitSpecChanged = true
		}
	}
	terminal := isFinalNormalizedJobStatus(observedStatus)
	nowUTC := time.Now().UTC()
	if info.Metrics != nil {
		instance.ResultPreview = maybeRecordMetricsLog(
			instance.ResultPreview,
			info.Metrics,
			nowUTC,
			terminal,
		)
	} else if terminal && !hasFinalMetricsLog(instance.ResultPreview) {
		if existing := mapValue(instance.ResultPreview, "metrics"); len(existing) > 0 {
			instance.ResultPreview = maybeRecordMetricsLog(instance.ResultPreview, existing, nowUTC, true)
		}
	}
	if isFinalNormalizedJobStatus(instance.Status) {
		if parsedFinishedAt := parseEngineJobTime(ctx, info.FinishedTime, instance.ClusterID); parsedFinishedAt != nil {
			instance.FinishedAt = parsedFinishedAt
		} else if instance.FinishedAt == nil {
			now := time.Now().UTC()
			instance.FinishedAt = &now
		}
		if info.ErrorMsg != nil {
			instance.ErrorMessage = strings.TrimSpace(fmt.Sprintf("%v", info.ErrorMsg))
		}
	} else {
		instance.FinishedAt = nil
	}
	if terminal && strings.TrimSpace(stringValue(instance.ResultPreview, cancelOutcomeKey)) == cancelOutcomeUnknown {
		instance.ResultPreview[cancelOutcomeKey] = cancelOutcomeConfirmed
	}
	now := time.Now().UTC()
	updates := map[string]any{
		"status":          instance.Status,
		"result_preview":  instance.ResultPreview,
		"error_message":   instance.ErrorMessage,
		"finished_at":     instance.FinishedAt,
		"last_synced_at":  now,
		"sync_state":      JobSyncStateOK,
		"sync_fail_count": 0,
	}
	if forceVerified {
		updates["external_run_pending"] = instance.ExternalRunPending
	}
	if submitConfirmed || submitSpecChanged {
		updates["submit_spec"] = instance.SubmitSpec
	}
	applyJobDerivedUpdates(instance, updates)
	instance.LastSyncedAt = &now
	instance.SyncState = JobSyncStateOK
	instance.SyncFailCount = 0
	return updates
}
