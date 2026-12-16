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
	"regexp"
	"strings"
	"time"

	"github.com/LeonYoah/stx/internal/pkg/locale"
	"github.com/LeonYoah/stx/internal/seatunnel"
)

type RestoreMode string

const (
	RestoreModeAuto       RestoreMode = "AUTO"
	RestoreModeCheckpoint RestoreMode = "CHECKPOINT"
	RestoreModeSavepoint  RestoreMode = "SAVEPOINT"

	submitSpecRestoreModeKey        = "restore_mode"
	submitSpecRestoreSourceJobIDKey = "restore_source_job_id"

	ErrorCodeRestoreCheckpointNotFound = "restore_checkpoint_not_found"

	restoreOverviewProbeTimeout = 3 * time.Second
)

type RecoverJobOptions struct {
	Draft       *TaskDraftPayload
	RestoreMode string
}

type RestoreCheckpointNotFoundError struct {
	RestoreMode  RestoreMode
	SourceStatus JobStatus
	Message      string
	RawMessage   string
}

func (e *RestoreCheckpointNotFoundError) Error() string {
	if e == nil {
		return ErrRestoreCheckpointNotFound.Error()
	}
	if e.Message != "" && e.RawMessage != "" {
		return e.Message + ": " + e.RawMessage
	}
	if e.Message != "" {
		return e.Message
	}
	if e.RawMessage != "" {
		return e.RawMessage
	}
	return ErrRestoreCheckpointNotFound.Error()
}

func (e *RestoreCheckpointNotFoundError) Is(target error) bool {
	return target == ErrRestoreCheckpointNotFound
}

func (e *RestoreCheckpointNotFoundError) Unwrap() error {
	return ErrRestoreCheckpointNotFound
}

type restorePlan struct {
	PlatformJobID           string
	EngineRestoreMode       string
	RestoreSourceJobID      string
	ApplicationRestoreJobID string
	StartWithSavepoint      bool
}

var restoreSnapshotMissingPattern = regexp.MustCompile(`(?i)(?:no (?:checkpoint|savepoint) found|(?:checkpoint|savepoint)[^\n]*not found)`)

func parseRestoreMode(raw string) (RestoreMode, error) {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "", string(RestoreModeAuto):
		return RestoreModeAuto, nil
	case string(RestoreModeCheckpoint):
		return RestoreModeCheckpoint, nil
	case string(RestoreModeSavepoint):
		return RestoreModeSavepoint, nil
	default:
		return "", ErrInvalidRestoreMode
	}
}

func (s *Service) resolveJobClusterVersion(ctx context.Context, clusterID uint, fallbackVersions ...string) string {
	if s != nil && s.clusterVersionProvider != nil && clusterID > 0 {
		if version, err := s.clusterVersionProvider.GetClusterVersion(ctx, clusterID); err == nil {
			if trimmed := strings.TrimSpace(version); trimmed != "" {
				return trimmed
			}
		}
	}
	for _, candidate := range fallbackVersions {
		if trimmed := strings.TrimSpace(candidate); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func isSavepointCheckpointType(raw string) bool {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "SAVEPOINT_TYPE", "SAVEPOINT":
		return true
	default:
		return false
	}
}

func overviewLatestIsSavepoint(overview *EngineCheckpointOverview) bool {
	if overview == nil || len(overview.Pipelines) == 0 {
		return false
	}
	for _, p := range overview.Pipelines {
		if p == nil || p.LatestSavepoint == nil {
			return false
		}
		if p.LatestCompleted != nil &&
			!isSavepointCheckpointType(p.LatestCompleted.CheckpointType) &&
			p.LatestCompleted.CheckpointID > p.LatestSavepoint.CheckpointID {
			return false
		}
	}
	return true
}

func (s *Service) nextDistinctJobID(avoid string) string {
	trimmedAvoid := strings.TrimSpace(avoid)
	for i := 0; i < 3; i++ {
		candidate := s.nextJobID()
		if trimmedAvoid == "" || candidate != trimmedAvoid {
			return candidate
		}
	}
	return s.nextJobID()
}

func (s *Service) resolveRestorePlan(
	ctx context.Context,
	source *JobInstance,
	task *Task,
	requestedMode RestoreMode,
	isApplicationBackend bool,
) (*restorePlan, error) {
	sourceEngineJobID := defaultString(strings.TrimSpace(source.EngineJobID), strings.TrimSpace(source.PlatformJobID))
	if isApplicationBackend {
		if requestedMode == RestoreModeSavepoint {
			return nil, ErrApplicationSavepointRestoreUnsupported
		}
		return &restorePlan{
			PlatformJobID:           s.nextDistinctJobID(sourceEngineJobID),
			EngineRestoreMode:       string(RestoreModeCheckpoint),
			RestoreSourceJobID:      sourceEngineJobID,
			ApplicationRestoreJobID: sourceEngineJobID,
			StartWithSavepoint:      false,
		}, nil
	}

	version := s.resolveJobClusterVersion(ctx, task.ClusterID, task.EngineVersion, stringValue(source.SubmitSpec, "engine_version"))
	if !seatunnel.SupportsCheckpointRestoreMode(version) {
		return &restorePlan{
			PlatformJobID:      sourceEngineJobID,
			StartWithSavepoint: true,
		}, nil
	}

	effectiveMode := requestedMode
	if effectiveMode == RestoreModeAuto {
		if source.Status == JobStatusSavepointDone {
			effectiveMode = RestoreModeSavepoint
		} else {
			effectiveMode = RestoreModeCheckpoint
			if source.RecoveredFromInstanceID != nil && reusesPreviousEngineJobID(source) && s.engineClient != nil && s.runtimeResolver != nil {
				if endpoint, err := s.runtimeResolver.ResolveEngineEndpoint(ctx, task.ClusterID, task.Definition); err == nil && endpoint != nil {
					probeCtx, cancel := context.WithTimeout(ctx, restoreOverviewProbeTimeout)
					overview, ovErr := s.engineClient.GetJobCheckpointOverview(probeCtx, endpoint, sourceEngineJobID)
					cancel()
					if ovErr == nil && overviewLatestIsSavepoint(overview) {
						effectiveMode = RestoreModeSavepoint
					}
				}
			}
		}
	}

	if effectiveMode == RestoreModeSavepoint {
		return &restorePlan{
			PlatformJobID:      sourceEngineJobID,
			EngineRestoreMode:  string(RestoreModeSavepoint),
			RestoreSourceJobID: sourceEngineJobID,
			StartWithSavepoint: true,
		}, nil
	}

	return &restorePlan{
		PlatformJobID:      s.nextDistinctJobID(sourceEngineJobID),
		EngineRestoreMode:  string(RestoreModeCheckpoint),
		RestoreSourceJobID: sourceEngineJobID,
		StartWithSavepoint: false,
	}, nil
}

func classifyRestoreSubmitError(ctx context.Context, runType RunType, restoreMode string, sourceStatus JobStatus, err error) error {
	if err == nil || runType != RunTypeRecover {
		return err
	}
	var unknownErr *EngineCallUnknownError
	if errors.As(err, &unknownErr) ||
		errors.Is(err, ErrConnectorMissing) ||
		errors.Is(err, ErrConnectorInitFailed) ||
		errors.Is(err, ErrPreviewSinkIncompatible) ||
		errors.Is(err, ErrRestoreCheckpointNotFound) {
		return err
	}
	if !restoreSnapshotMissingPattern.MatchString(err.Error()) {
		return err
	}

	mode := RestoreModeSavepoint
	if strings.EqualFold(strings.TrimSpace(restoreMode), string(RestoreModeCheckpoint)) {
		mode = RestoreModeCheckpoint
	}

	var msg string
	switch {
	case mode == RestoreModeCheckpoint && sourceStatus == JobStatusCanceled:
		msg = locale.Pick(
			ctx,
			"未找到可恢复的 Checkpoint：非 Savepoint 停止默认会清理 Checkpoint，如需取消后恢复请在停止前开启 checkpoint.retain-after-job-cancelled=true",
			"No restorable checkpoint found: non-savepoint cancellation deletes checkpoints by default; enable checkpoint.retain-after-job-cancelled=true before stopping to retain them",
		)
	case mode == RestoreModeCheckpoint:
		msg = locale.Pick(
			ctx,
			"未找到可恢复的 Checkpoint：请确认作业已开启 Checkpoint 且在终止前至少完成过一次 Checkpoint",
			"No restorable checkpoint found: ensure checkpointing is enabled and at least one checkpoint completed before the job terminated",
		)
	default:
		msg = locale.Pick(
			ctx,
			"未找到可恢复的 Savepoint：请确认该作业已完成 Savepoint 停止且存储目录未被清理",
			"No restorable savepoint found: ensure the job completed a savepoint stop and its storage directory was not removed",
		)
	}

	return &RestoreCheckpointNotFoundError{
		RestoreMode:  mode,
		SourceStatus: sourceStatus,
		Message:      msg,
		RawMessage:   strings.TrimSpace(err.Error()),
	}
}
