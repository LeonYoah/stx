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

package selfupgrade

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/locale"
	stxversion "github.com/LeonYoah/stx/internal/version"
	"go.uber.org/zap"
)

var restartHandoverDelay = 1200 * time.Millisecond

var restartResultGrace = 30 * time.Second

func (s *Service) activeTaskPath() string  { return filepath.Join(s.stagingDir, activeTaskFile) }
func (s *Service) restartPlanPath() string { return filepath.Join(s.stagingDir, restartPlanFile) }

func (s *Service) planRestartDryRun(taskID string) string {
	info := s.RestartPlanPreview()
	restarts := []ProcessRestart{{Component: "control_plane", Strategy: info.ControlPlaneStrategy, Status: RestartWouldDoThis,
		Message: "dry-run: would restart via " + info.ControlPlaneStrategy + " / 演练：将通过 " + info.ControlPlaneStrategy + " 重启"}}
	if info.FrontendDetected {
		restarts = append(restarts, ProcessRestart{Component: "frontend", Strategy: info.FrontendStrategy, Status: RestartWouldDoThis,
			Message: "dry-run: would restart the bundled frontend"})
	}
	s.mu.Lock()
	if s.task != nil && s.task.ID == taskID {
		s.task.Restarts = restarts
	}
	s.mu.Unlock()
	msg := fmt.Sprintf("dry-run: nothing restarted; an apply would restart the control plane (%s)", info.ControlPlaneStrategy)
	if info.FrontendDetected {
		msg += " and the bundled frontend"
	}
	return msg + ", Agents and running stx-java-proxy; SeaTunnel is not touched / 演练模式：未重启任何进程；真实应用会重启控制面、前端、Agent 与运行中的 stx-java-proxy，SeaTunnel 不受影响"
}

func (s *Service) beginControlPlaneRestart(taskID, target string) error {
	ctx := context.Background()
	from := stxversion.Current().Version
	plan, err := s.buildRestartPlan(taskID, target, from)
	if err != nil {
		return err
	}
	_ = os.Remove(plan.ReadyPath)
	_ = os.Remove(plan.ResultPath)

	now := time.Now().UTC()
	restarts := []ProcessRestart{{Component: "control_plane", Strategy: plan.Strategy.Kind, Status: RestartRunning, OldPID: plan.OldPID, At: &now,
		Message: "restarting onto " + target + " via " + plan.Strategy.Kind + " / 正在通过 " + plan.Strategy.Kind + " 重启到 " + target}}
	if plan.Frontend != nil {
		restarts = append(restarts, ProcessRestart{Component: "frontend", Strategy: frontendStrategyFor(plan.Strategy), Status: RestartPending, OldPID: plan.Frontend.PID, At: &now})
	} else if plan.FrontendSwap != nil {
		restarts = append(restarts, ProcessRestart{Component: "frontend", Strategy: "files", Status: RestartPending, At: &now,
			Message: locale.Pick(context.Background(), "未检测到运行中的前端进程，仅替换前端文件", "no running frontend detected; replacing frontend files only")})
	}

	s.mu.Lock()
	if s.task == nil || s.task.ID != taskID {
		s.mu.Unlock()
		return fmt.Errorf("task %s is no longer active", taskID)
	}
	s.task.Restarts = restarts
	s.setStepLocked(StepRestart, StepRunning, "restarting STX processes; SeaTunnel is not touched")
	snapshot := s.snapshotTaskLocked()
	s.mu.Unlock()

	if err := writeJSONFile(s.activeTaskPath(), snapshot); err != nil {
		return fmt.Errorf("persist task: %w", err)
	}
	if fp := plan.Frontend; fp != nil && fp.ManagedBy != "" && fp.NewDir != "" && fp.AppDir != "" {
		fp.Swapped = swapFrontendDir(fp.AppDir, fp.NewDir)
	}
	if fs := plan.FrontendSwap; fs != nil {
		fs.Swapped = swapFrontendDir(fs.AppDir, fs.NewDir)
		if !fs.Swapped {
			logger.Warn(ctx, "self-upgrade staged frontend swap failed",
				zap.String("task_id", taskID),
				zap.String("app_dir", fs.AppDir),
			)
		}
	}
	absolutizeRestartPlan(plan)
	planPath := absPath(s.restartPlanPath())
	if err := writeJSONFile(planPath, plan); err != nil {
		undoFrontendSwaps(plan)
		_ = os.Remove(s.activeTaskPath())
		return fmt.Errorf("persist restart plan: %w", err)
	}
	if err := spawnWatchdogFn(planPath, plan); err != nil {
		undoFrontendSwaps(plan)
		_ = os.Remove(s.activeTaskPath())
		_ = os.Remove(planPath)
		return fmt.Errorf("start restart watchdog: %w", err)
	}
	logger.Info(ctx, "self-upgrade control plane restart initiated",
		zap.String("task_id", taskID),
		zap.String("from_version", from),
		zap.String("target_version", target),
		zap.String("strategy", plan.Strategy.Kind),
		zap.Int("old_pid", plan.OldPID),
		zap.Bool("has_frontend", plan.Frontend != nil || plan.FrontendSwap != nil),
	)

	if plan.Strategy.Kind == RestartStrategyStandalone {
		go func() {
			time.Sleep(restartHandoverDelay)
			restartExit()
		}()
		return nil
	}
	s.taskWg.Go(func() { s.awaitRestartOutcome(taskID, plan, true) })
	s.taskWg.Go(func() {
		time.Sleep(restartHandoverDelay)
		if err := runManagerCommandFn(plan.Strategy.Command, plan.Env, plan.Dir); err != nil {
			logger.Error(context.Background(), "self-upgrade manager restart command failed",
				zap.String("task_id", taskID),
				zap.Strings("command", plan.Strategy.Command),
				zap.Error(err),
			)
		}
	})
	return nil
}

func undoFrontendSwaps(plan *restartPlan) {
	if fp := plan.Frontend; fp != nil && fp.Swapped {
		restoreSwappedFrontendDir(fp.AppDir)
		fp.Swapped = false
	}
	if fs := plan.FrontendSwap; fs != nil && fs.Swapped {
		restoreSwappedFrontendDir(fs.AppDir)
		fs.Swapped = false
	}
}

func (s *Service) setStepLocked(code, status, msg string) {
	if s.task == nil {
		return
	}
	now := time.Now().UTC()
	s.task.CurrentStep = code
	for i := range s.task.Steps {
		if s.task.Steps[i].Code != code {
			continue
		}
		s.task.Steps[i].Status = status
		s.task.Steps[i].Message = msg
		if status == StepRunning && s.task.Steps[i].StartedAt == nil {
			s.task.Steps[i].StartedAt = &now
		}
		if status != StepRunning && status != StepPending {
			s.task.Steps[i].EndedAt = &now
		}
	}
}

func (s *Service) snapshotTaskLocked() *TaskState {
	if s.task == nil {
		return nil
	}
	cp := *s.task
	cp.Steps = append([]StepState(nil), s.task.Steps...)
	cp.Restarts = append([]ProcessRestart(nil), s.task.Restarts...)
	cp.AgentNodes = append([]AgentNodeUpgrade(nil), s.task.AgentNodes...)
	return &cp
}

func (s *Service) resumeAfterRestart() {
	var task TaskState
	if err := readJSONFile(s.activeTaskPath(), &task); err != nil || task.ID == "" {
		return
	}
	var plan restartPlan
	if err := readJSONFile(s.restartPlanPath(), &plan); err != nil || plan.TaskID != task.ID {
		logger.Warn(context.Background(), "self-upgrade active task found without restart plan, marking failed",
			zap.String("task_id", task.ID),
			zap.String("target_version", task.TargetVersion),
		)
		s.mu.Lock()
		s.task = &task
		s.mu.Unlock()
		s.finishRestart(task.ID, &restartPlan{TaskID: task.ID, TargetVersion: task.TargetVersion}, &restartResult{
			Status: restartOutcomeFailed, Reason: "the control plane stopped during the upgrade before the restart handover",
		})
		return
	}
	s.mu.Lock()
	s.task = &task
	s.mu.Unlock()
	_ = writeJSONFile(plan.ReadyPath, readyMarker{PID: os.Getpid(), Version: stxversion.Current().Version, TaskID: task.ID})
	logger.Info(context.Background(), "self-upgrade resumed task after restart",
		zap.String("task_id", task.ID),
		zap.String("current_version", stxversion.Current().Version),
		zap.String("target_version", plan.TargetVersion),
	)
	go s.awaitRestartOutcome(task.ID, &plan, false)
}

func (s *Service) awaitRestartOutcome(taskID string, plan *restartPlan, handover bool) {
	deadline := time.Now().Add(time.Duration(plan.TimeoutSeconds)*time.Second*2 + oldProcessExitTimeout + restartResultGrace)
	for time.Now().Before(deadline) {
		var res restartResult
		if err := readJSONFile(plan.ResultPath, &res); err == nil && res.Status != "" {
			if res.Status == restartOutcomeSucceeded && (handover || !sameVersion(stxversion.Current().Version, plan.TargetVersion)) {
				return
			}
			s.finishRestart(taskID, plan, &res)
			return
		}
		time.Sleep(watchdogPoll)
	}
	s.finishRestart(taskID, plan, nil)
}

func (s *Service) finishRestart(taskID string, plan *restartPlan, res *restartResult) {
	s.mu.Lock()
	if s.task == nil || s.task.ID != taskID || s.task.Status != StatusUpgrading {
		s.mu.Unlock()
		return
	}
	if _, err := os.Stat(s.activeTaskPath()); err != nil {
		s.mu.Unlock()
		return
	}
	cur := stxversion.Current().Version
	onTarget := sameVersion(cur, plan.TargetVersion)
	if res != nil {
		merged := []ProcessRestart{res.ControlPlane}
		if res.ControlPlane.Component == "" {
			merged = merged[:0]
		}
		if res.Frontend != nil {
			merged = append(merged, *res.Frontend)
		}
		if len(merged) > 0 {
			s.task.Restarts = merged
		}
	}
	succeeded := onTarget && (res == nil || res.Status == restartOutcomeSucceeded)
	if onTarget && res != nil && res.Status != restartOutcomeSucceeded {
		succeeded = true
	}
	_ = os.Remove(s.activeTaskPath())
	_ = os.Remove(s.restartPlanPath())
	_ = os.Remove(plan.ReadyPath)
	_ = os.Remove(plan.ResultPath)

	if succeeded {
		msg := fmt.Sprintf("control plane restarted on %s", cur)
		if res == nil {
			msg += " (watchdog did not report; verified by the running version / watchdog 未上报，按实际运行版本确认)"
		}
		stepStatus := StepSucceeded
		for _, r := range s.task.Restarts {
			if r.Component == "frontend" && r.Status != RestartSucceeded {
				stepStatus = StepPartial
				msg += "; frontend: " + r.Message
			}
		}
		s.setStepLocked(StepRestart, stepStatus, msg)
		s.setStepLocked(StepVerify, StepSucceeded, "control plane is running "+cur+" / 控制面正在运行 "+cur)
		now := time.Now().UTC()
		s.task.Status = StatusSucceeded
		s.task.CurrentStep = ""
		s.task.Cancellable = false
		s.task.CompletedAt = &now
		s.updateAvailable = false
		s.latestVersion = plan.TargetVersion
		s.stage.Message = "upgrade completed successfully"
		s.recordHistoryLocked(s.historyRecordLocked(plan.FromVersion, StatusSucceeded, "", "", ""))
		syncedJars := s.syncStagedPreviewSinkJars(plan.TargetVersion)
		if len(syncedJars) > 0 {
			s.taskWg.Add(1)
		}
		s.mu.Unlock()
		logger.Info(context.Background(), "self-upgrade control plane restart succeeded",
			zap.String("task_id", taskID),
			zap.String("from_version", plan.FromVersion),
			zap.String("current_version", cur),
			zap.String("step_status", stepStatus),
		)
		if len(syncedJars) > 0 {
			logger.Info(context.Background(), "self-upgrade synced missing preview sink jars after restart",
				zap.String("task_id", taskID),
				zap.String("target_version", plan.TargetVersion),
				zap.Strings("synced_preview_sink_jars", syncedJars),
			)
			go s.postRestartBackfillPreviewSink(taskID, plan.TargetVersion, syncedJars)
		}
		return
	}

	reason := "control plane did not come back on " + plan.TargetVersion
	status := StatusFailed
	if res != nil {
		if res.Reason != "" {
			reason = res.Reason
		}
		if res.Status == restartOutcomeRolledBack {
			status = "rolled_back"
		}
	}
	if binaryAlreadyRestored(restartExecutable()) {
		status = "rolled_back"
	} else if s.rollbackLocked(plan.TargetVersion, StepRestart) {
		status = "rolled_back"
	}
	now := time.Now().UTC()
	s.setStepLocked(StepRestart, StepFailed, reason)
	for i := range s.task.Steps {
		if s.task.Steps[i].Code == StepRestart {
			s.task.Steps[i].Error = reason
		}
	}
	s.task.Status = StatusFailed
	s.task.FailureStep = StepRestart
	s.task.FailureReason = reason
	s.task.ErrorCode = CodeVerifyFail
	s.task.Cancellable = false
	s.task.CompletedAt = &now
	s.stage.Message = "upgrade failed and was rolled back"
	s.recordHistoryLocked(s.historyRecordLocked(plan.FromVersion, status, StepRestart, reason, CodeVerifyFail))
	target := plan.TargetVersion
	s.agentRollbackRunning = true
	s.taskWg.Add(1)
	s.mu.Unlock()

	logger.Error(context.Background(), "self-upgrade control plane restart failed",
		zap.String("task_id", taskID),
		zap.String("current_version", cur),
		zap.String("target_version", target),
		zap.String("status", status),
		zap.String("reason", reason),
	)

	go func() {
		defer s.taskWg.Done()
		ctx := context.Background()
		deadline := time.Now().Add(time.Minute)
		for {
			if f, _ := s.fleetAndOptions(); f != nil || time.Now().After(deadline) {
				break
			}
			time.Sleep(watchdogPoll)
		}
		s.rollbackUpgradedAgents(ctx, taskID, target)
		s.mu.Lock()
		if s.task != nil && s.task.ID == taskID {
			list := s.loadHistoryLocked()
			for i := range list {
				if list[i].ID == taskID {
					list[i].AgentNodes = append([]AgentNodeUpgrade(nil), s.task.AgentNodes...)
				}
			}
			s.saveHistoryLocked(list)
		}
		s.agentRollbackRunning = false
		s.mu.Unlock()
	}()
}

func (s *Service) historyRecordLocked(from, status, failureStep, reason, code string) UpgradeHistoryRecord {
	now := time.Now().UTC()
	started := now
	if s.task.StartedAt != nil {
		started = *s.task.StartedAt
	}
	depType := currentDeploymentType()
	mode := s.task.StageMode
	if mode == "" {
		mode = s.stage.Mode
	}
	if mode == "" {
		mode = ModeOnline
	}
	if from == "" {
		from = stxversion.Current().Version
	}
	return UpgradeHistoryRecord{
		ID:             s.task.ID,
		StartedAt:      started,
		CompletedAt:    now,
		DurationMs:     now.Sub(started).Milliseconds(),
		FromVersion:    from,
		TargetVersion:  s.task.TargetVersion,
		Mode:           mode,
		DeploymentType: depType,
		Status:         status,
		FailureStep:    failureStep,
		FailureReason:  reason,
		ErrorCode:      code,
		ExecutionMode:  s.task.ExecutionMode,
		DryRun:         s.task.DryRun,
		Restarts:       append([]ProcessRestart(nil), s.task.Restarts...),
		Steps:          append([]StepState(nil), s.task.Steps...),
		AgentNodes:     append([]AgentNodeUpgrade(nil), s.task.AgentNodes...),
	}
}

func binaryAlreadyRestored(exe string) bool {
	a, err := sha256File(exe)
	if err != nil {
		return false
	}
	b, err := sha256File(exe + ".bak")
	return err == nil && a == b
}
