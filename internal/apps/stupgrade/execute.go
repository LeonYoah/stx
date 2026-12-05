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

package stupgrade

import (
	"context"
	"fmt"
	"github.com/LeonYoah/stx/internal/pkg/locale"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/LeonYoah/stx/internal/apps/audit"
	clusterapp "github.com/LeonYoah/stx/internal/apps/cluster"
	appconfig "github.com/LeonYoah/stx/internal/apps/config"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	installerapp "github.com/LeonYoah/stx/internal/apps/installer"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/seatunnel"
	"go.uber.org/zap"
)

type ClusterOperator interface {
	Start(ctx context.Context, clusterID uint) (*clusterapp.OperationResult, error)
	Stop(ctx context.Context, clusterID uint) (*clusterapp.OperationResult, error)
	Update(ctx context.Context, id uint, req *clusterapp.UpdateClusterRequest) (*clusterapp.Cluster, error)
	UpdateNode(ctx context.Context, clusterID uint, nodeID uint, req *clusterapp.UpdateNodeRequest) (*clusterapp.ClusterNode, error)

	StopSTXJavaProxy(ctx context.Context, clusterID uint) (*clusterapp.STXJavaProxyStatus, error)

	RestartSTXJavaProxy(ctx context.Context, clusterID uint) (*clusterapp.STXJavaProxyStatus, error)
}

type PackageTransferer interface {
	TransferPackageToAgent(ctx context.Context, agentID string, version string, status *installerapp.InstallationStatus) (remotePath string, err error)
}

type AgentCommandSender interface {
	GetAgentByHostID(hostID uint) (agentID string, connected bool)
	SendCommand(ctx context.Context, agentID string, commandType string, params map[string]string) (success bool, output string, err error)
}

func (s *Service) ExecutePlan(ctx context.Context, planID uint, createdBy uint) (*UpgradeTask, error) {
	task, err := s.prepareExecutionTask(ctx, planID, createdBy)
	if err != nil {
		return nil, err
	}
	return s.executeTask(ctx, task.ID)
}

func (s *Service) StartPlanExecution(ctx context.Context, planID uint, createdBy uint) (*UpgradeTask, error) {
	task, err := s.prepareExecutionTask(ctx, planID, createdBy)
	if err != nil {
		return nil, err
	}

	go func(taskID uint) {
		bgCtx := locale.WithLocale(context.Background(), locale.FromContext(ctx))
		if _, err := s.executeTask(bgCtx, taskID); err != nil {
			logger.Error(bgCtx, "async upgrade execution terminated with error",
				zap.Uint("task_id", taskID),
				zap.Uint("plan_id", planID),
				zap.Error(err),
			)
		}
	}(task.ID)

	return s.GetTaskDetail(ctx, task.ID)
}

func (s *Service) prepareExecutionTask(ctx context.Context, planID uint, createdBy uint) (*UpgradeTask, error) {
	if err := s.ensureExecutionDependencies(); err != nil {
		return nil, err
	}

	plan, err := s.GetPlan(ctx, planID)
	if err != nil {
		return nil, err
	}
	if plan.Status == PlanStatusBlocked || plan.BlockingIssueCount > 0 {
		return nil, ErrUpgradePlanNotReady
	}

	return s.CreateTaskFromPlan(ctx, planID, createdBy)
}

func (s *Service) executeTask(ctx context.Context, taskID uint) (*UpgradeTask, error) {
	task, err := s.GetTaskDetail(ctx, taskID)
	if err != nil {
		return nil, err
	}
	ctx = audit.WithCommandMetadata(ctx, audit.CommandMetadata{
		ExecutionID: task.ExecutionID,
		OwnerUserID: task.CreatedBy,
	})
	ctx = logger.WithFields(ctx,
		zap.Uint("task_id", task.ID),
		zap.Uint("plan_id", task.PlanID),
		zap.Uint("cluster_id", task.ClusterID),
		zap.String("execution_id", task.ExecutionID),
		zap.String("source_version", task.SourceVersion),
		zap.String("target_version", task.TargetVersion),
	)
	plan := normalizePlanSnapshot(task.Plan.Snapshot)
	startedAt := time.Now()
	updated, err := s.repo.UpdateTaskFields(ctx, task.ID, []ExecutionStatus{ExecutionStatusPending, ExecutionStatusReady}, map[string]any{
		"status":       ExecutionStatusRunning,
		"current_step": plan.Steps[0].Code,
		"started_at":   startedAt,
		"updated_at":   startedAt,
	})
	if err != nil {
		return nil, err
	}
	if !updated {
		latest, loadErr := s.GetTaskDetail(ctx, task.ID)
		if loadErr != nil {
			return nil, loadErr
		}
		if latest.Status == ExecutionStatusCancelled {
			_ = s.syncExecutionFromTask(ctx, latest)
			return latest, nil
		}
		return latest, executionapp.ErrConcurrentUpdate
	}
	task.Status = ExecutionStatusRunning
	task.CurrentStep = plan.Steps[0].Code
	task.StartedAt = &startedAt
	task.UpdatedAt = startedAt
	s.publishTaskEvent(newTaskUpdatedEvent(task))
	if err := s.syncExecutionFromTask(ctx, task); err != nil {
		return nil, err
	}
	logger.Info(ctx, "upgrade execution started",
		zap.Int("node_count", len(task.NodeExecutions)),
		zap.Int("step_count", len(task.Steps)),
	)

	nodesByKey, nodesByClusterNodeID := buildNodeExecutionIndexes(task.NodeExecutions)
	backupPaths := make(map[string]string)
	if err := s.executePlanSteps(ctx, task, plan, backupPaths, nodesByKey, nodesByClusterNodeID); err != nil {
		rollbackEligible := canRollbackTask(task.Steps)
		task.Status = ExecutionStatusFailed
		task.FailureReason = normalizeUserVisibleText(err.Error())
		logger.Error(ctx, "upgrade execution failed",
			zap.String("failure_step", string(task.FailureStep)),
			zap.Bool("rollback_eligible", rollbackEligible),
			zap.Int64("elapsed_ms", time.Since(startedAt).Milliseconds()),
			zap.Error(err),
		)
		if rollbackEligible {
			task.RollbackStatus = ExecutionStatusRollbackRunning
			if updateErr := s.UpdateTask(ctx, task); updateErr != nil {
				return nil, updateErr
			}
			rollbackErr := s.rollbackTask(ctx, task, plan, backupPaths, nodesByKey, nodesByClusterNodeID)
			if rollbackErr != nil {
				task.RollbackStatus = ExecutionStatusRollbackFailed
				task.RollbackReason = normalizeUserVisibleText(rollbackErr.Error())
				_ = s.finalizeNodeExecutionsRollbackFailed(ctx, task, rollbackErr.Error())
				_ = s.recordFailureClosureStep(ctx, task, locale.Pick(ctx, fmt.Sprintf("升级在 %s 失败：%s；回滚失败：%s", task.FailureStep, task.FailureReason, rollbackErr.Error()), fmt.Sprintf("upgrade failed at %s: %s; rollback failed: %s", task.FailureStep, task.FailureReason, rollbackErr.Error())))
				logger.Error(ctx, "upgrade rollback failed", zap.Error(rollbackErr))
			} else {
				task.RollbackStatus = ExecutionStatusRollbackSucceeded
				_ = s.recordFailureClosureStep(ctx, task, locale.Pick(ctx, fmt.Sprintf("升级在 %s 失败：%s；回滚成功", task.FailureStep, task.FailureReason), fmt.Sprintf("upgrade failed at %s: %s; rollback succeeded", task.FailureStep, task.FailureReason)))
				logger.Warn(ctx, "upgrade rollback succeeded")
			}
		} else {
			task.RollbackStatus = ExecutionStatusSkipped
			_ = s.finalizeNodeExecutionsFailed(ctx, task, normalizeUserVisibleText(err.Error()))
			_ = s.recordFailureClosureStep(ctx, task, locale.Pick(ctx, fmt.Sprintf("升级在回滚点之前失败：%s", err.Error()), fmt.Sprintf("upgrade failed before rollback point: %s", err.Error())))
		}
		completedAt := time.Now()
		task.CompletedAt = &completedAt
		_ = s.UpdateTask(ctx, task)
		_ = s.syncExecutionFromTask(ctx, task)
		return s.GetTaskDetail(ctx, task.ID)
	}

	if err := s.finalizeNodeExecutionsSuccess(ctx, task); err != nil {
		return nil, err
	}
	completedAt := time.Now()
	task.Status = ExecutionStatusSucceeded
	task.RollbackStatus = ExecutionStatusPending
	task.CurrentStep = StepCodeComplete
	task.CompletedAt = &completedAt
	if err := s.UpdateTask(ctx, task); err != nil {
		return nil, err
	}
	if err := s.syncExecutionFromTask(ctx, task); err != nil {
		return nil, err
	}
	logger.Info(ctx, "upgrade execution succeeded",
		zap.Int64("elapsed_ms", time.Since(startedAt).Milliseconds()),
	)
	return s.GetTaskDetail(ctx, task.ID)
}

func (s *Service) executePlanSteps(ctx context.Context, task *UpgradeTask, plan UpgradePlanSnapshot, backupPaths map[string]string, nodesByKey map[string]*UpgradeNodeExecution, nodesByClusterNodeID map[uint]*UpgradeNodeExecution) error {
	connectorKeepFiles := collectConnectorFileNames(plan.ConnectorManifest.Connectors)
	libraryKeepFiles := collectLibraryFileNames(plan.ConnectorManifest.Libraries)
	pluginKeepFiles := collectPluginDependencyPaths(plan.ConnectorManifest.PluginDeps)

	for i := range task.Steps {
		step := &task.Steps[i]
		if IsRollbackStep(step.Code) {
			continue
		}
		if err := s.startStep(ctx, task, step); err != nil {
			return err
		}

		var (
			stepErr        error
			successMessage string
		)
		switch step.Code {
		case StepCodePrecheckPackage:
			stepErr = s.markPlanCheckStep(plan.PackageManifest.Checksum != "", locale.Pick(ctx, "安装包缺少 checksum", "package checksum is missing"))
			successMessage = locale.Pick(ctx, fmt.Sprintf("安装包 %s 通过 checksum 门禁", plan.TargetVersion), fmt.Sprintf("package %s passed checksum gate", plan.TargetVersion))
		case StepCodePrecheckConnector:
			stepErr = s.markPlanCheckStep(plan.ConnectorManifest.Version != "", locale.Pick(ctx, "connector 清单缺失", "connector manifest is missing"))
			successMessage = locale.Pick(ctx, fmt.Sprintf("插件清单已就绪，包含 %d 个 connector、%d 个 lib、%d 个隔离依赖", len(plan.ConnectorManifest.Connectors), len(plan.ConnectorManifest.Libraries), len(plan.ConnectorManifest.PluginDeps)), fmt.Sprintf("plugin manifest ready with %d connectors, %d libs and %d isolated dependencies", len(plan.ConnectorManifest.Connectors), len(plan.ConnectorManifest.Libraries), len(plan.ConnectorManifest.PluginDeps)))
		case StepCodeBackup:
			stepErr = s.executeBackupStep(ctx, task, step, plan.NodeTargets, backupPaths, nodesByKey)
			successMessage = locale.Pick(ctx, fmt.Sprintf("已完成 %d 个节点目标的备份", len(plan.NodeTargets)), fmt.Sprintf("backed up %d node targets", len(plan.NodeTargets)))
		case StepCodeDistributePackage:
			stepErr = s.executeDistributePackageStep(ctx, task, step, plan, nodesByKey)
			successMessage = locale.Pick(ctx, fmt.Sprintf("已将安装包 %s 分发到 %d 个节点目标", plan.PackageManifest.FileName, len(plan.NodeTargets)), fmt.Sprintf("distributed package %s to %d node targets", plan.PackageManifest.FileName, len(plan.NodeTargets)))
		case StepCodeSyncLib:
			stepErr = s.executeSyncLibStep(ctx, task, step, plan.NodeTargets, libraryKeepFiles, nodesByKey)
			successMessage = locale.Pick(ctx, fmt.Sprintf("已在 %d 个节点目标上同步 %d 个 lib 工件", len(plan.NodeTargets), len(libraryKeepFiles)), fmt.Sprintf("synchronized %d lib artifacts on %d node targets", len(libraryKeepFiles), len(plan.NodeTargets)))
		case StepCodeSyncConnectors:
			stepErr = s.executeSyncConnectorsStep(ctx, task, step, plan, connectorKeepFiles, nodesByKey)
			successMessage = locale.Pick(ctx, fmt.Sprintf("已在 %d 个节点目标上同步 %d 个 connector", len(plan.NodeTargets), len(plan.ConnectorManifest.Connectors)), fmt.Sprintf("synchronized %d connectors on %d node targets", len(plan.ConnectorManifest.Connectors), len(plan.NodeTargets)))
		case StepCodeSyncPlugins:
			stepErr = s.executeSyncPluginsStep(ctx, task, step, plan.NodeTargets, pluginKeepFiles, nodesByKey)
			successMessage = locale.Pick(ctx, fmt.Sprintf("已在 %d 个节点目标上同步 %d 个隔离依赖", len(plan.NodeTargets), len(pluginKeepFiles)), fmt.Sprintf("synchronized %d isolated dependencies on %d node targets", len(pluginKeepFiles), len(plan.NodeTargets)))
		case StepCodeMergeConfig:
			stepErr = s.executeMergeConfigStep(ctx, task, step, plan, nodesByKey)
			appliedConfigTypes := countUniqueMergeConfigTypes(plan.ConfigMergePlan.Files)
			successMessage = locale.Pick(ctx, fmt.Sprintf("已应用 %d 个合并后的配置文件", appliedConfigTypes), fmt.Sprintf("applied %d merged config files", appliedConfigTypes))
		case StepCodeStopCluster:

			stepErr = s.stopJavaProxyForUpgrade(ctx, task, step, plan)
			if stepErr == nil {
				stepErr = s.executeClusterLifecycleStep(ctx, task, step, clusterapp.OperationStop, nodesByClusterNodeID, ExecutionStatusRunning)
				successMessage = locale.Pick(ctx, "集群已停止，切换窗口已打开", "cluster stopped and upgrade window opened")
			}
		case StepCodeSwitchVersion:
			stepErr = s.executeSwitchVersionStep(ctx, task, step, plan, nodesByKey)
			successMessage = locale.Pick(ctx, fmt.Sprintf("已将集群元数据切换到目标版本 %s", plan.TargetVersion), fmt.Sprintf("switched cluster metadata to target version %s", plan.TargetVersion))
		case StepCodeStartCluster:
			stepErr = s.executeClusterLifecycleStep(ctx, task, step, clusterapp.OperationStart, nodesByClusterNodeID, ExecutionStatusRunning)
			successMessage = locale.Pick(ctx, "目标版本集群已启动", "cluster started on target version")
		case StepCodeRestartJavaProxy:
			successMessage, stepErr = s.executeRestartJavaProxyStep(ctx, task, step, plan)
		case StepCodeHealthCheck:
			stepErr = s.executeHealthCheckStep(ctx, task, step, plan.NodeTargets, nodesByKey)
			successMessage = locale.Pick(ctx, fmt.Sprintf("%d 个节点目标健康检查通过", len(plan.NodeTargets)), fmt.Sprintf("health checks passed on %d node targets", len(plan.NodeTargets)))
		case StepCodeSmokeTest:
			successMessage, stepErr = s.executeSmokeTestStep(ctx, task, step, plan.NodeTargets, nodesByKey)
		case StepCodeComplete:
			var syncWarning string
			syncWarning, stepErr = s.syncUpgradedConfigsToStore(ctx, task, step, plan)
			successMessage = locale.Pick(ctx, "升级工作流执行完成", "upgrade workflow completed")
			if stepErr == nil && syncWarning != "" {
				successMessage = locale.Pick(ctx, fmt.Sprintf("%s（%s）", successMessage, syncWarning), fmt.Sprintf("%s (%s)", successMessage, syncWarning))
			}
		default:
			stepErr = fmt.Errorf("unsupported upgrade step: %s", step.Code)
		}
		if stepErr != nil {
			if err := s.failStep(ctx, task, step, stepErr); err != nil {
				return err
			}
			return stepErr
		}
		if err := s.finishStep(ctx, task, step, successMessage); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) rollbackTask(ctx context.Context, task *UpgradeTask, plan UpgradePlanSnapshot, backupPaths map[string]string, nodesByKey map[string]*UpgradeNodeExecution, nodesByClusterNodeID map[uint]*UpgradeNodeExecution) error {
	rollbackSteps := make(map[StepCode]*UpgradeTaskStep)
	for i := range task.Steps {
		step := &task.Steps[i]
		if IsRollbackStep(step.Code) {
			rollbackSteps[step.Code] = step
		}
	}

	prepareStep := rollbackSteps[StepCodeRollbackPrepare]
	restoreStep := rollbackSteps[StepCodeRollbackRestore]
	restartStep := rollbackSteps[StepCodeRollbackRestart]
	verifyStep := rollbackSteps[StepCodeRollbackVerify]
	if prepareStep == nil || restoreStep == nil || restartStep == nil || verifyStep == nil {
		return fmt.Errorf("回滚步骤未完整初始化")
	}

	if !cutoverWindowEntered(task.Steps) && !sourceDirModified(backupPaths) {
		return s.rollbackBeforeCutover(ctx, task, plan, nodesByKey, prepareStep, restoreStep, restartStep, verifyStep)
	}

	if err := s.startStep(ctx, task, prepareStep); err != nil {
		return err
	}
	if err := s.appendTaskLog(ctx, task.ID, uintPtr(prepareStep.ID), nil, prepareStep.Code, LogLevelWarn, LogEventTypeRollback, locale.Pick(ctx, fmt.Sprintf("因 %s 失败触发回滚：%s", task.FailureStep, task.FailureReason), fmt.Sprintf("rollback triggered because %s failed: %s", task.FailureStep, task.FailureReason)), ""); err != nil {
		return err
	}

	if err := s.stopJavaProxyForUpgrade(ctx, task, prepareStep, plan); err != nil {
		return err
	}
	if err := s.executeClusterLifecycleStep(ctx, task, prepareStep, clusterapp.OperationStop, nodesByClusterNodeID, ExecutionStatusRollbackRunning); err != nil {
		if failErr := s.failStep(ctx, task, prepareStep, err); failErr != nil {
			return failErr
		}
		return err
	}
	if err := s.finishStep(ctx, task, prepareStep, locale.Pick(ctx, "回滚准备完成", "rollback preparation completed")); err != nil {
		return err
	}

	if err := s.startStep(ctx, task, restoreStep); err != nil {
		return err
	}
	for _, target := range plan.NodeTargets {
		node := nodesByKey[nodeExecutionKey(target.HostID, target.Role)]
		backupDir := backupPaths[nodeExecutionKey(target.HostID, target.Role)]
		commandSummary := fmt.Sprintf("upgrade restore source_install_dir=%s backup_dir=%s", target.SourceInstallDir, backupDir)
		restoreMessage := locale.Pick(ctx, fmt.Sprintf("正在从 %s 恢复快照", backupDir), fmt.Sprintf("restoring snapshot from %s", backupDir))
		if strings.TrimSpace(backupDir) == "" {
			restoreMessage = locale.Pick(ctx, fmt.Sprintf("源目录 %s 未被修改，本次仅恢复元数据", target.SourceInstallDir), fmt.Sprintf("source dir %s was preserved, restoring metadata only", target.SourceInstallDir))
		}
		if err := s.beginNodeStep(ctx, restoreStep, node, ExecutionStatusRollbackRunning, restoreMessage, commandSummary); err != nil {
			return err
		}
		if strings.TrimSpace(backupDir) == "" {
			if err := s.finishNodeStep(ctx, restoreStep, node, ExecutionStatusRollbackRunning, locale.Pick(ctx, fmt.Sprintf("源目录 %s 保持完好", target.SourceInstallDir), fmt.Sprintf("source dir %s already intact", target.SourceInstallDir)), commandSummary); err != nil {
				return err
			}
			continue
		}
		if _, err := s.runManagedCommand(ctx, target.HostID, map[string]string{
			"sub_command": "restore_snapshot",
			"backup_dir":  backupDir,
			"restore_dir": target.SourceInstallDir,
		}); err != nil {
			_ = s.failNodeStep(ctx, restoreStep, node, ExecutionStatusRollbackFailed, err, commandSummary)
			if failErr := s.failStep(ctx, task, restoreStep, err); failErr != nil {
				return failErr
			}
			return err
		}
		if err := s.finishNodeStep(ctx, restoreStep, node, ExecutionStatusRollbackRunning, locale.Pick(ctx, fmt.Sprintf("已恢复到 %s", target.SourceInstallDir), fmt.Sprintf("snapshot restored to %s", target.SourceInstallDir)), commandSummary); err != nil {
			return err
		}
	}
	if err := s.restoreClusterMetadata(ctx, task.ClusterID, plan.NodeTargets, plan.SourceVersion); err != nil {
		if failErr := s.failStep(ctx, task, restoreStep, err); failErr != nil {
			return failErr
		}
		return err
	}
	if err := s.finishStep(ctx, task, restoreStep, locale.Pick(ctx, "回滚恢复完成", "rollback restore completed")); err != nil {
		return err
	}

	if err := s.startStep(ctx, task, restartStep); err != nil {
		return err
	}
	if err := s.executeClusterLifecycleStep(ctx, task, restartStep, clusterapp.OperationStart, nodesByClusterNodeID, ExecutionStatusRollbackRunning); err != nil {
		if failErr := s.failStep(ctx, task, restartStep, err); failErr != nil {
			return failErr
		}
		return err
	}

	if _, restartErr := s.restartJavaProxyBestEffort(ctx, task, restartStep, plan.SourceVersion); restartErr != nil {
		return restartErr
	}
	if err := s.finishStep(ctx, task, restartStep, locale.Pick(ctx, "回滚重启完成", "rollback restart completed")); err != nil {
		return err
	}

	if err := s.startStep(ctx, task, verifyStep); err != nil {
		return err
	}
	for _, target := range plan.NodeTargets {
		node := nodesByKey[nodeExecutionKey(target.HostID, target.Role)]
		commandSummary := fmt.Sprintf("upgrade verify_cluster_health install_dir=%s", target.SourceInstallDir)
		if err := s.beginNodeStep(ctx, verifyStep, node, ExecutionStatusRollbackRunning, locale.Pick(ctx, fmt.Sprintf("正在校验恢复后的目录 %s", target.SourceInstallDir), fmt.Sprintf("verifying restored install dir %s", target.SourceInstallDir)), commandSummary); err != nil {
			return err
		}
		if _, err := s.runManagedCommand(ctx, target.HostID, map[string]string{
			"sub_command": "verify_cluster_health",
			"install_dir": target.SourceInstallDir,
		}); err != nil {
			_ = s.failNodeStep(ctx, verifyStep, node, ExecutionStatusRollbackFailed, err, commandSummary)
			if failErr := s.failStep(ctx, task, verifyStep, err); failErr != nil {
				return failErr
			}
			return err
		}
		if err := s.waitForNodeProcessRunning(ctx, target.HostID, target.SourceInstallDir, target.Role); err != nil {
			_ = s.failNodeStep(ctx, verifyStep, node, ExecutionStatusRollbackFailed, err, commandSummary)
			if failErr := s.failStep(ctx, task, verifyStep, err); failErr != nil {
				return failErr
			}
			return err
		}
		if err := s.finishNodeStep(ctx, verifyStep, node, ExecutionStatusRollbackSucceeded, locale.Pick(ctx, fmt.Sprintf("%s 回滚健康检查通过", target.SourceInstallDir), fmt.Sprintf("rollback health check passed for %s", target.SourceInstallDir)), commandSummary); err != nil {
			return err
		}
	}
	if err := s.waitForClusterHealthy(ctx, task.ClusterID); err != nil {
		if failErr := s.failStep(ctx, task, verifyStep, err); failErr != nil {
			return failErr
		}
		return err
	}
	if err := s.finishStep(ctx, task, verifyStep, locale.Pick(ctx, "回滚校验完成", "rollback verification completed")); err != nil {
		return err
	}

	return nil
}

func (s *Service) recordFailureClosureStep(ctx context.Context, task *UpgradeTask, message string) error {
	var failedStep *UpgradeTaskStep
	for i := range task.Steps {
		if task.Steps[i].Code == StepCodeFailed {
			failedStep = &task.Steps[i]
			break
		}
	}
	if failedStep == nil {
		return s.appendTaskLog(ctx, task.ID, nil, nil, StepCodeFailed, LogLevelError, LogEventTypeFailed, message, "")
	}
	if failedStep.Status == ExecutionStatusSucceeded {
		return nil
	}
	if err := s.startStep(ctx, task, failedStep); err != nil {
		return err
	}
	return s.finishStep(ctx, task, failedStep, message)
}

func (s *Service) ensureExecutionDependencies() error {
	if s.clusterOperator == nil || s.packageTransferer == nil || s.agentCommandSender == nil {
		return fmt.Errorf("st upgrade execution dependencies are not fully configured")
	}
	return nil
}

func (s *Service) markPlanCheckStep(ready bool, message string) error {
	if !ready {
		return fmt.Errorf("%s", message)
	}
	return nil
}

func (s *Service) executeBackupStep(ctx context.Context, task *UpgradeTask, step *UpgradeTaskStep, nodeTargets []NodeTarget, backupPaths map[string]string, nodesByKey map[string]*UpgradeNodeExecution) error {
	for _, target := range nodeTargets {
		node := nodesByKey[nodeExecutionKey(target.HostID, target.Role)]
		nodeKey := nodeExecutionKey(target.HostID, target.Role)
		if sameInstallDirForUpgrade(target.SourceInstallDir, target.TargetInstallDir) {
			backupDir := fmt.Sprintf("%s.stupgrade-%d-backup", strings.TrimSpace(target.SourceInstallDir), task.ID)
			commandSummary := fmt.Sprintf("upgrade backup_install_dir install_dir=%s backup_dir=%s", target.SourceInstallDir, backupDir)
			if err := s.beginNodeStep(ctx, step, node, ExecutionStatusRunning, locale.Pick(ctx, fmt.Sprintf("源目录与目标目录相同，正在备份 %s", target.SourceInstallDir), fmt.Sprintf("source and target install dir are the same, backing up %s", target.SourceInstallDir)), commandSummary); err != nil {
				return err
			}
			if _, err := s.runManagedCommand(ctx, target.HostID, map[string]string{
				"sub_command": "backup_install_dir",
				"install_dir": target.SourceInstallDir,
				"backup_dir":  backupDir,
			}); err != nil {
				_ = s.failNodeStep(ctx, step, node, ExecutionStatusFailed, err, commandSummary)
				return err
			}
			backupPaths[nodeKey] = backupDir
			if err := s.finishNodeStep(ctx, step, node, ExecutionStatusRunning, locale.Pick(ctx, fmt.Sprintf("备份已创建到 %s", backupDir), fmt.Sprintf("backup created at %s", backupDir)), commandSummary); err != nil {
				return err
			}
			continue
		}

		commandSummary := fmt.Sprintf("upgrade backup skipped source_install_dir=%s target_install_dir=%s", target.SourceInstallDir, target.TargetInstallDir)
		if err := s.beginNodeStep(ctx, step, node, ExecutionStatusRunning, locale.Pick(ctx, fmt.Sprintf("双目录升级会保留 %s 原目录，本次跳过额外快照", target.SourceInstallDir), fmt.Sprintf("double-directory upgrade keeps %s intact, skipping extra snapshot", target.SourceInstallDir)), commandSummary); err != nil {
			return err
		}
		backupPaths[nodeKey] = ""
		message := locale.Pick(ctx, fmt.Sprintf("源目录 %s 与目标目录 %s 不重合，无需额外物理备份", target.SourceInstallDir, target.TargetInstallDir), fmt.Sprintf("no physical backup required because source dir %s and target dir %s are different", target.SourceInstallDir, target.TargetInstallDir))
		if err := s.finishNodeStep(ctx, step, node, ExecutionStatusRunning, message, commandSummary); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) executeDistributePackageStep(ctx context.Context, task *UpgradeTask, step *UpgradeTaskStep, plan UpgradePlanSnapshot, nodesByKey map[string]*UpgradeNodeExecution) error {
	for _, target := range plan.NodeTargets {
		node := nodesByKey[nodeExecutionKey(target.HostID, target.Role)]
		agentID, connected := s.agentCommandSender.GetAgentByHostID(target.HostID)
		if !connected || agentID == "" {
			err := fmt.Errorf("主机 %d 的 Agent 未连接", target.HostID)
			_ = s.failNodeStep(ctx, step, node, ExecutionStatusFailed, err, "")
			return err
		}
		transferSummary := fmt.Sprintf("transfer package version=%s agent_id=%s", plan.TargetVersion, agentID)
		if err := s.beginNodeStep(ctx, step, node, ExecutionStatusRunning, locale.Pick(ctx, fmt.Sprintf("正在传输安装包 %s", plan.PackageManifest.FileName), fmt.Sprintf("transferring package %s", plan.PackageManifest.FileName)), transferSummary); err != nil {
			return err
		}
		remotePath, err := s.packageTransferer.TransferPackageToAgent(ctx, agentID, plan.TargetVersion, nil)
		if err != nil {
			_ = s.failNodeStep(ctx, step, node, ExecutionStatusFailed, err, transferSummary)
			return err
		}
		extractSummary := fmt.Sprintf("upgrade extract_package_to_dir package_path=%s target_dir=%s checksum=%s", remotePath, target.TargetInstallDir, plan.PackageManifest.Checksum)
		if err := s.appendNodeLog(ctx, step, node, LogLevelInfo, LogEventTypeProgress, locale.Pick(ctx, fmt.Sprintf("安装包已传输到 %s", remotePath), fmt.Sprintf("package transferred to %s", remotePath)), extractSummary); err != nil {
			return err
		}
		if _, err := s.runManagedCommand(ctx, target.HostID, map[string]string{
			"sub_command":       "extract_package_to_dir",
			"package_path":      remotePath,
			"target_dir":        target.TargetInstallDir,
			"expected_checksum": plan.PackageManifest.Checksum,
		}); err != nil {
			_ = s.failNodeStep(ctx, step, node, ExecutionStatusFailed, err, extractSummary)
			return err
		}
		if err := s.finishNodeStep(ctx, step, node, ExecutionStatusRunning, locale.Pick(ctx, fmt.Sprintf("安装包已解压到 %s", target.TargetInstallDir), fmt.Sprintf("package extracted to %s", target.TargetInstallDir)), extractSummary); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) executeSyncLibStep(ctx context.Context, task *UpgradeTask, step *UpgradeTaskStep, nodeTargets []NodeTarget, keepFiles []string, nodesByKey map[string]*UpgradeNodeExecution) error {
	for _, target := range nodeTargets {
		node := nodesByKey[nodeExecutionKey(target.HostID, target.Role)]
		commandSummary := fmt.Sprintf("upgrade sync_lib_manifest install_dir=%s keep_files=%s", target.TargetInstallDir, strings.Join(keepFiles, ","))
		if err := s.beginNodeStep(ctx, step, node, ExecutionStatusRunning, locale.Pick(ctx, fmt.Sprintf("正在同步 %s 的 lib 清单", target.TargetInstallDir), fmt.Sprintf("synchronizing lib manifest in %s", target.TargetInstallDir)), commandSummary); err != nil {
			return err
		}
		if _, err := s.runManagedCommand(ctx, target.HostID, map[string]string{
			"sub_command": "sync_lib_manifest",
			"install_dir": target.TargetInstallDir,
			"keep_files":  strings.Join(keepFiles, ","),
		}); err != nil {
			_ = s.failNodeStep(ctx, step, node, ExecutionStatusFailed, err, commandSummary)
			return err
		}
		if err := s.finishNodeStep(ctx, step, node, ExecutionStatusRunning, locale.Pick(ctx, fmt.Sprintf("%s 的 lib 清单已同步", target.TargetInstallDir), fmt.Sprintf("lib manifest synchronized for %s", target.TargetInstallDir)), commandSummary); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) executeSyncConnectorsStep(ctx context.Context, task *UpgradeTask, step *UpgradeTaskStep, plan UpgradePlanSnapshot, keepFiles []string, nodesByKey map[string]*UpgradeNodeExecution) error {
	for _, target := range plan.NodeTargets {
		node := nodesByKey[nodeExecutionKey(target.HostID, target.Role)]
		agentID, connected := s.agentCommandSender.GetAgentByHostID(target.HostID)
		if !connected || agentID == "" {
			err := fmt.Errorf("主机 %d 的 Agent 未连接", target.HostID)
			_ = s.failNodeStep(ctx, step, node, ExecutionStatusFailed, err, "")
			return err
		}
		manifestSummary := fmt.Sprintf("upgrade sync_connectors_manifest install_dir=%s keep_files=%s", target.TargetInstallDir, strings.Join(keepFiles, ","))
		if err := s.beginNodeStep(ctx, step, node, ExecutionStatusRunning, locale.Pick(ctx, fmt.Sprintf("正在同步 %s 的 connector", target.TargetInstallDir), fmt.Sprintf("synchronizing connectors in %s", target.TargetInstallDir)), manifestSummary); err != nil {
			return err
		}
		for _, connector := range plan.ConnectorManifest.Connectors {
			transferSummary := fmt.Sprintf("transfer plugin plugin=%s version=%s install_dir=%s", connector.PluginName, connector.Version, target.TargetInstallDir)
			if err := s.appendNodeLog(ctx, step, node, LogLevelInfo, LogEventTypeProgress, locale.Pick(ctx, fmt.Sprintf("正在传输 connector %s", connector.PluginName), fmt.Sprintf("transferring connector %s", connector.PluginName)), transferSummary); err != nil {
				return err
			}

			profileKeys := connector.ProfileKeys
			if len(profileKeys) == 0 && s.pluginProvider != nil {
				profileKeys = s.pluginProvider.ResolvePluginProfiles(ctx, connector.PluginName, connector.Version)
			}
			if err := s.pluginProvider.TransferPluginToAgent(ctx, agentID, connector.PluginName, connector.Version, target.TargetInstallDir, profileKeys); err != nil {
				_ = s.failNodeStep(ctx, step, node, ExecutionStatusFailed, err, transferSummary)
				return err
			}
		}
		if _, err := s.runManagedCommand(ctx, target.HostID, map[string]string{
			"sub_command": "sync_connectors_manifest",
			"install_dir": target.TargetInstallDir,
			"keep_files":  strings.Join(keepFiles, ","),
		}); err != nil {
			_ = s.failNodeStep(ctx, step, node, ExecutionStatusFailed, err, manifestSummary)
			return err
		}
		if err := s.finishNodeStep(ctx, step, node, ExecutionStatusRunning, locale.Pick(ctx, fmt.Sprintf("%s 的 connector 清单已同步", target.TargetInstallDir), fmt.Sprintf("connector manifest synchronized for %s", target.TargetInstallDir)), manifestSummary); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) executeSyncPluginsStep(ctx context.Context, task *UpgradeTask, step *UpgradeTaskStep, nodeTargets []NodeTarget, keepFiles []string, nodesByKey map[string]*UpgradeNodeExecution) error {
	for _, target := range nodeTargets {
		node := nodesByKey[nodeExecutionKey(target.HostID, target.Role)]
		commandSummary := fmt.Sprintf("upgrade sync_plugins_manifest install_dir=%s keep_files=%s", target.TargetInstallDir, strings.Join(keepFiles, ","))
		if err := s.beginNodeStep(ctx, step, node, ExecutionStatusRunning, locale.Pick(ctx, fmt.Sprintf("正在同步 %s 的隔离依赖", target.TargetInstallDir), fmt.Sprintf("synchronizing isolated dependencies in %s", target.TargetInstallDir)), commandSummary); err != nil {
			return err
		}
		if _, err := s.runManagedCommand(ctx, target.HostID, map[string]string{
			"sub_command": "sync_plugins_manifest",
			"install_dir": target.TargetInstallDir,
			"keep_files":  strings.Join(keepFiles, ","),
		}); err != nil {
			_ = s.failNodeStep(ctx, step, node, ExecutionStatusFailed, err, commandSummary)
			return err
		}
		if err := s.finishNodeStep(ctx, step, node, ExecutionStatusRunning, locale.Pick(ctx, fmt.Sprintf("%s 的隔离依赖清单已同步", target.TargetInstallDir), fmt.Sprintf("isolated dependency manifest synchronized for %s", target.TargetInstallDir)), commandSummary); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) executeMergeConfigStep(ctx context.Context, task *UpgradeTask, step *UpgradeTaskStep, plan UpgradePlanSnapshot, nodesByKey map[string]*UpgradeNodeExecution) error {
	for _, target := range plan.NodeTargets {
		node := nodesByKey[nodeExecutionKey(target.HostID, target.Role)]
		for _, file := range resolveMergedConfigFilesForHost(plan.ConfigMergePlan.Files, target.HostID) {
			content := file.MergedContent
			configType := appconfig.ConfigType(file.ConfigType)
			if appconfig.IsMemberListConfigType(configType) {
				derived, err := appconfig.ApplyHazelcastEndpoint(content, configType, plan.DeploymentMode, target.HostIP, nodePortInfosForHost(plan.NodeTargets, target))
				if err != nil {
					_ = s.failNodeStep(ctx, step, node, ExecutionStatusFailed, err, "upgrade derive node endpoint")
					return err
				}
				content = derived
			}
			commandSummary := fmt.Sprintf("upgrade apply_merged_config install_dir=%s config_type=%s", target.TargetInstallDir, file.ConfigType)
			if err := s.beginNodeStep(ctx, step, node, ExecutionStatusRunning, locale.Pick(ctx, fmt.Sprintf("正在应用合并配置 %s", file.ConfigType), fmt.Sprintf("applying merged config %s", file.ConfigType)), commandSummary); err != nil {
				return err
			}
			if _, err := s.runManagedCommand(ctx, target.HostID, map[string]string{
				"sub_command": "apply_merged_config",
				"install_dir": target.TargetInstallDir,
				"config_type": file.ConfigType,
				"content":     content,
				"backup":      "true",
			}); err != nil {
				_ = s.failNodeStep(ctx, step, node, ExecutionStatusFailed, err, commandSummary)
				return err
			}
			if err := s.finishNodeStep(ctx, step, node, ExecutionStatusRunning, locale.Pick(ctx, fmt.Sprintf("合并配置 %s 已应用", file.ConfigType), fmt.Sprintf("merged config %s applied", file.ConfigType)), commandSummary); err != nil {
				return err
			}
		}
	}
	return nil
}

func resolveMergedConfigFilesForHost(files []ConfigMergeFile, hostID uint) []ConfigMergeFile {
	filesByType := make(map[string][]ConfigMergeFile)
	configTypes := make([]string, 0)
	for _, file := range files {
		if _, ok := filesByType[file.ConfigType]; !ok {
			configTypes = append(configTypes, file.ConfigType)
		}
		filesByType[file.ConfigType] = append(filesByType[file.ConfigType], file)
	}
	sort.Strings(configTypes)

	resolved := make([]ConfigMergeFile, 0, len(configTypes))
	for _, configType := range configTypes {
		var clusterWide *ConfigMergeFile
		var hostVariant *ConfigMergeFile
		for i := range filesByType[configType] {
			file := &filesByType[configType][i]
			if len(file.HostIDs) == 0 {
				if clusterWide == nil {
					clusterWide = file
				}
				continue
			}
			if hostVariant != nil {
				continue
			}
			for _, fileHostID := range file.HostIDs {
				if fileHostID == hostID {
					hostVariant = file
					break
				}
			}
		}
		switch {
		case hostVariant != nil:
			resolved = append(resolved, *hostVariant)
		case clusterWide != nil:
			resolved = append(resolved, *clusterWide)
		}
	}
	return resolved
}

func nodePortInfosForHost(nodeTargets []NodeTarget, target NodeTarget) []appconfig.NodePortInfo {
	infos := make([]appconfig.NodePortInfo, 0, len(nodeTargets))
	for _, candidate := range nodeTargets {
		if candidate.HostID != target.HostID {
			continue
		}
		infos = append(infos, appconfig.NodePortInfo{
			Role:          candidate.Role,
			HazelcastPort: candidate.HazelcastPort,
			WorkerPort:    candidate.WorkerPort,
		})
	}
	if len(infos) == 0 {
		infos = append(infos, appconfig.NodePortInfo{
			Role:          target.Role,
			HazelcastPort: target.HazelcastPort,
			WorkerPort:    target.WorkerPort,
		})
	}
	return infos
}

func countUniqueMergeConfigTypes(files []ConfigMergeFile) int {
	types := make(map[string]struct{}, len(files))
	for _, file := range files {
		types[file.ConfigType] = struct{}{}
	}
	return len(types)
}

func (s *Service) syncUpgradedConfigsToStore(ctx context.Context, task *UpgradeTask, step *UpgradeTaskStep, plan UpgradePlanSnapshot) (string, error) {
	syncer := s.configStoreSyncer
	if syncer == nil {
		if providerSyncer, ok := s.configProvider.(ConfigStoreSyncer); ok {
			syncer = providerSyncer
		}
	}
	if syncer == nil {
		return "", nil
	}
	items, err := buildUpgradeConfigSyncItems(plan)
	if err != nil {
		return s.warnConfigStoreSync(ctx, task, step, err)
	}
	if len(items) == 0 {
		return "", nil
	}
	comment := locale.Pick(ctx, fmt.Sprintf("升级至 %s 自动回写配置（任务 #%d）", plan.TargetVersion, task.ID), fmt.Sprintf("Synced from upgrade to %s (task #%d)", plan.TargetVersion, task.ID))
	if err := syncer.SyncUpgradedClusterConfigs(ctx, task.ClusterID, items, comment, task.CreatedBy); err != nil {
		return s.warnConfigStoreSync(ctx, task, step, err)
	}
	message := locale.Pick(ctx, fmt.Sprintf("已将 %d 类升级配置回写到 STX 配置存储", len(items)), fmt.Sprintf("synced %d upgraded config types back to the STX config store", len(items)))
	if err := s.appendTaskLog(ctx, task.ID, uintPtr(step.ID), nil, step.Code, LogLevelInfo, LogEventTypeNote, message, ""); err != nil {
		return "", err
	}
	return "", nil
}

func (s *Service) warnConfigStoreSync(ctx context.Context, task *UpgradeTask, step *UpgradeTaskStep, cause error) (string, error) {
	warning := locale.Pick(ctx, fmt.Sprintf("升级后回写 STX 配置存储失败：%s", cause.Error()), fmt.Sprintf("failed to sync upgraded configs into the STX config store: %s", cause.Error()))
	if err := s.appendTaskLog(ctx, task.ID, uintPtr(step.ID), nil, step.Code, LogLevelWarn, LogEventTypeNote, warning, ""); err != nil {
		return "", err
	}
	return warning, nil
}

func buildUpgradeConfigSyncItems(plan UpgradePlanSnapshot) ([]appconfig.UpgradeConfigSyncItem, error) {
	filesByType := make(map[string][]ConfigMergeFile)
	configTypes := make([]string, 0)
	for _, file := range plan.ConfigMergePlan.Files {
		if _, ok := filesByType[file.ConfigType]; !ok {
			configTypes = append(configTypes, file.ConfigType)
		}
		filesByType[file.ConfigType] = append(filesByType[file.ConfigType], file)
	}
	sort.Strings(configTypes)

	hostIDs := make([]uint, 0, len(plan.NodeTargets))
	hostIPByID := make(map[uint]string, len(plan.NodeTargets))
	seenHost := make(map[uint]struct{}, len(plan.NodeTargets))
	for _, target := range plan.NodeTargets {
		if target.HostID == 0 {
			continue
		}
		if _, ok := hostIPByID[target.HostID]; !ok {
			hostIPByID[target.HostID] = target.HostIP
		}
		if _, ok := seenHost[target.HostID]; ok {
			continue
		}
		seenHost[target.HostID] = struct{}{}
		hostIDs = append(hostIDs, target.HostID)
	}
	sort.Slice(hostIDs, func(i, j int) bool { return hostIDs[i] < hostIDs[j] })

	items := make([]appconfig.UpgradeConfigSyncItem, 0, len(configTypes))
	for _, configTypeName := range configTypes {
		files := filesByType[configTypeName]
		configType := appconfig.ConfigType(configTypeName)
		item := appconfig.UpgradeConfigSyncItem{
			ConfigType:   configType,
			HasTemplate:  true,
			NodeContents: make(map[uint]string, len(hostIDs)),
		}
		item.TemplateContent = selectVariantTemplateContent(files)
		for _, hostID := range hostIDs {
			resolved := resolveMergedConfigFilesForHost(files, hostID)
			if len(resolved) == 0 {
				continue
			}
			content := resolved[0].MergedContent
			if appconfig.IsMemberListConfigType(configType) {
				derived, err := appconfig.ApplyHazelcastEndpoint(content, configType, plan.DeploymentMode, hostIPByID[hostID], nodePortInfosForHost(plan.NodeTargets, NodeTarget{HostID: hostID}))
				if err != nil {
					return nil, fmt.Errorf("derive hazelcast endpoint for host %d config %s: %w", hostID, configTypeName, err)
				}
				content = derived
			}
			item.NodeContents[hostID] = content
		}
		items = append(items, item)
	}
	return items, nil
}

func selectVariantTemplateContent(files []ConfigMergeFile) string {
	for _, file := range files {
		if len(file.HostIDs) == 0 {
			return file.MergedContent
		}
	}
	for _, file := range files {
		if file.IsDefault {
			return file.MergedContent
		}
	}
	if len(files) > 0 {
		return files[0].MergedContent
	}
	return ""
}

func (s *Service) executeSwitchVersionStep(ctx context.Context, task *UpgradeTask, step *UpgradeTaskStep, plan UpgradePlanSnapshot, nodesByKey map[string]*UpgradeNodeExecution) error {
	for _, target := range plan.NodeTargets {
		node := nodesByKey[nodeExecutionKey(target.HostID, target.Role)]
		commandSummary := fmt.Sprintf("upgrade switch_install_dir target_dir=%s", target.TargetInstallDir)
		if err := s.beginNodeStep(ctx, step, node, ExecutionStatusRunning, locale.Pick(ctx, fmt.Sprintf("正在切换安装目录到 %s", target.TargetInstallDir), fmt.Sprintf("switching install dir to %s", target.TargetInstallDir)), commandSummary); err != nil {
			return err
		}
		if _, err := s.runManagedCommand(ctx, target.HostID, map[string]string{
			"sub_command": "switch_install_dir",
			"target_dir":  target.TargetInstallDir,
		}); err != nil {
			_ = s.failNodeStep(ctx, step, node, ExecutionStatusFailed, err, commandSummary)
			return err
		}
		installDir := target.TargetInstallDir
		if _, err := s.clusterOperator.UpdateNode(ctx, task.ClusterID, target.ClusterNodeID, &clusterapp.UpdateNodeRequest{
			InstallDir: &installDir,
			JavaHome:   nodeJavaHomePointer(target, false),
		}); err != nil {
			_ = s.failNodeStep(ctx, step, node, ExecutionStatusFailed, err, commandSummary)
			return err
		}
		if err := s.finishNodeStep(ctx, step, node, ExecutionStatusRunning, locale.Pick(ctx, fmt.Sprintf("安装目录已切换到 %s", target.TargetInstallDir), fmt.Sprintf("install dir switched to %s", target.TargetInstallDir)), commandSummary); err != nil {
			return err
		}
	}
	clusterInstallDir := ""
	if len(plan.NodeTargets) > 0 {
		clusterInstallDir = plan.NodeTargets[0].TargetInstallDir
	}
	if _, err := s.clusterOperator.Update(ctx, task.ClusterID, &clusterapp.UpdateClusterRequest{Version: &plan.TargetVersion, InstallDir: &clusterInstallDir}); err != nil {
		return err
	}

	if s.pluginProvider == nil {
		return nil
	}

	installedPlugins, err := s.pluginProvider.ListInstalledPlugins(ctx, task.ClusterID)
	if err != nil {
		return err
	}
	profilesByPlugin := make(map[string][]string)
	for _, connector := range plan.ConnectorManifest.Connectors {
		if strings.TrimSpace(connector.PluginName) == "" {
			continue
		}
		if len(connector.ProfileKeys) > 0 {
			profilesByPlugin[connector.PluginName] = append([]string(nil), connector.ProfileKeys...)
		}
	}
	for _, plugin := range installedPlugins {
		if strings.TrimSpace(plugin.PluginName) == "" {
			continue
		}
		profileKeys := profilesByPlugin[plugin.PluginName]
		if len(profileKeys) == 0 {
			profileKeys = append([]string(nil), plugin.SelectedProfileKeys...)
		}
		if err := s.pluginProvider.RecordInstalledPlugin(ctx, task.ClusterID, plugin.PluginName, plan.TargetVersion, profileKeys); err != nil {
			return err
		}
	}

	return nil
}

func (s *Service) executeHealthCheckStep(ctx context.Context, task *UpgradeTask, step *UpgradeTaskStep, nodeTargets []NodeTarget, nodesByKey map[string]*UpgradeNodeExecution) error {
	for _, target := range nodeTargets {
		node := nodesByKey[nodeExecutionKey(target.HostID, target.Role)]
		commandSummary := fmt.Sprintf("upgrade verify_cluster_health install_dir=%s", target.TargetInstallDir)
		if err := s.beginNodeStep(ctx, step, node, ExecutionStatusRunning, locale.Pick(ctx, fmt.Sprintf("正在校验 %s 的健康状态", target.TargetInstallDir), fmt.Sprintf("verifying health of %s", target.TargetInstallDir)), commandSummary); err != nil {
			return err
		}
		if _, err := s.runManagedCommand(ctx, target.HostID, map[string]string{
			"sub_command": "verify_cluster_health",
			"install_dir": target.TargetInstallDir,
		}); err != nil {
			_ = s.failNodeStep(ctx, step, node, ExecutionStatusFailed, err, commandSummary)
			return err
		}

		if err := s.waitForNodeProcessRunning(ctx, target.HostID, target.TargetInstallDir, target.Role); err != nil {
			_ = s.failNodeStep(ctx, step, node, ExecutionStatusFailed, err, commandSummary)
			return err
		}
		if err := s.finishNodeStep(ctx, step, node, ExecutionStatusRunning, locale.Pick(ctx, fmt.Sprintf("%s 健康状态校验通过（进程运行中）", target.TargetInstallDir), fmt.Sprintf("health verified for %s (process running)", target.TargetInstallDir)), commandSummary); err != nil {
			return err
		}
	}

	if err := s.waitForClusterHealthy(ctx, task.ClusterID); err != nil {
		return err
	}
	return nil
}

func (s *Service) executeSmokeTestStep(ctx context.Context, task *UpgradeTask, step *UpgradeTaskStep, nodeTargets []NodeTarget, nodesByKey map[string]*UpgradeNodeExecution) (string, error) {
	target, ok := selectSmokeTestTarget(nodeTargets)
	if !ok {
		message := "未找到可执行升级后可用性验证的节点，已跳过该校验（不阻塞升级）"
		if err := s.appendTaskLog(ctx, task.ID, uintPtr(step.ID), nil, step.Code, LogLevelWarn, LogEventTypeNote, message, ""); err != nil {
			return "", err
		}
		return message, nil
	}

	node := nodesByKey[nodeExecutionKey(target.HostID, target.Role)]
	commandSummary := fmt.Sprintf("upgrade run_smoke_test_template install_dir=%s", target.TargetInstallDir)
	startMessage := locale.Pick(ctx, fmt.Sprintf("正在对 %s 执行升级后可用性验证", target.TargetInstallDir), fmt.Sprintf("running post-upgrade smoke test in %s", target.TargetInstallDir))
	if err := s.beginNodeStep(ctx, step, node, ExecutionStatusRunning, startMessage, commandSummary); err != nil {
		return "", err
	}

	maxAttempts := len(s.smokeRetryDelays) + 1
	attempt := 0
	var output string
	var err error
	for attempt = 1; attempt <= maxAttempts; attempt++ {
		output, err = s.runManagedCommand(ctx, target.HostID, map[string]string{
			"sub_command": "run_smoke_test_template",
			"install_dir": target.TargetInstallDir,

			"java_home": target.JavaHome,
		})
		if err == nil || !isRetryableSmokeTestError(err) || attempt == maxAttempts {
			break
		}

		delay := s.smokeRetryDelays[attempt-1]
		step.RetryCount = attempt
		if updateErr := s.UpdateTaskStep(ctx, step); updateErr != nil {
			return "", updateErr
		}
		retryMessage := locale.Pick(ctx, fmt.Sprintf("升级后可用性验证第 %d 次执行失败，判断为集群尚未就绪，%s 后重试", attempt, formatRetryDelayChinese(delay)), fmt.Sprintf("post-upgrade smoke test attempt %d failed because the cluster is not ready; retrying in %s", attempt, delay.String()))
		metadata := LogMetadata{
			"host_id":             target.HostID,
			"host_name":           target.HostName,
			"role":                target.Role,
			"attempt":             attempt,
			"max_attempts":        maxAttempts,
			"retryable":           true,
			"retry_delay_seconds": delay.Seconds(),
		}
		if logErr := s.appendStructuredLog(ctx, task.ID, uintPtr(step.ID), nodeExecutionID(node), step.Code, LogLevelWarn, LogEventTypeProgress, retryMessage, commandSummary, metadata); logErr != nil {
			return "", logErr
		}
		if waitErr := s.waitBeforeSmokeRetry(ctx, delay); waitErr != nil {
			return "", waitErr
		}
	}
	if err != nil {
		nodeMessage := locale.Pick(ctx, fmt.Sprintf("%s 的可用性验证出现告警", target.HostName), fmt.Sprintf("smoke test reported warning on %s", target.HostName))
		if finishErr := s.finishNodeStep(ctx, step, node, ExecutionStatusRunning, nodeMessage, commandSummary); finishErr != nil {
			return "", finishErr
		}
		warningDetail := locale.Pick(ctx, fmt.Sprintf("%s 的升级后可用性验证在执行 %d 次后仍有告警：%s", target.HostName, attempt, err.Error()), fmt.Sprintf("post-upgrade smoke test warned on %s after %d attempt(s): %s", target.HostName, attempt, err.Error()))
		if logErr := s.appendNodeLog(ctx, step, node, LogLevelWarn, LogEventTypeNote, warningDetail, commandSummary); logErr != nil {
			return "", logErr
		}
		if logErr := s.appendTaskLog(ctx, task.ID, uintPtr(step.ID), nil, step.Code, LogLevelWarn, LogEventTypeNote, warningDetail, commandSummary); logErr != nil {
			return "", logErr
		}
		return "已完成升级后可用性验证（有告警，不阻塞升级）", nil
	}

	successMessage := locale.Pick(ctx, fmt.Sprintf("%s 的可用性验证在第 %d 次尝试通过", target.HostName, attempt), fmt.Sprintf("smoke test passed on %s after %d attempt(s)", target.HostName, attempt))
	if err := s.finishNodeStep(ctx, step, node, ExecutionStatusRunning, successMessage, commandSummary); err != nil {
		return "", err
	}
	if strings.TrimSpace(output) != "" {
		outputMessage := locale.Pick(ctx, fmt.Sprintf("升级后可用性验证输出：%s", output), fmt.Sprintf("post-upgrade smoke test output: %s", output))
		if err := s.appendNodeLog(ctx, step, node, LogLevelInfo, LogEventTypeNote, outputMessage, commandSummary); err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("已完成升级后可用性验证，执行节点：%s，第 %d 次尝试通过", target.HostName, attempt), nil
}

func isRetryableSmokeTestError(err error) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())
	retryableFragments := []string{
		"unable to connect to any cluster",
		"connection refused",
		"cluster is not ready",
	}
	for _, fragment := range retryableFragments {
		if strings.Contains(message, fragment) {
			return true
		}
	}
	return false
}

func (s *Service) waitBeforeSmokeRetry(ctx context.Context, delay time.Duration) error {
	if s.waitForRetry == nil {
		return waitForRetryDelay(ctx, delay)
	}
	return s.waitForRetry(ctx, delay)
}

func formatRetryDelayChinese(delay time.Duration) string {
	if delay%time.Second == 0 {
		return fmt.Sprintf("%d 秒", int(delay/time.Second))
	}
	return delay.String()
}

func nodeExecutionID(node *UpgradeNodeExecution) *uint {
	if node == nil {
		return nil
	}
	return uintPtr(node.ID)
}

func (s *Service) executeRestartJavaProxyStep(
	ctx context.Context,
	task *UpgradeTask,
	step *UpgradeTaskStep,
	plan UpgradePlanSnapshot,
) (string, error) {
	epoch := seatunnel.ProxyEpochForVersion(plan.TargetVersion)
	status, err := s.restartJavaProxyBestEffort(ctx, task, step, plan.TargetVersion)
	if err != nil {
		return "", err
	}
	if status != nil && status.Healthy {
		return fmt.Sprintf(
			"stx-java-proxy restarted for target version %s (epoch %s), endpoint=%s / 已按目标版本 %s（代际 %s）重启 stx-java-proxy，endpoint=%s",
			plan.TargetVersion,
			epoch,
			status.Endpoint,
			plan.TargetVersion,
			epoch,
			status.Endpoint,
		), nil
	}
	if status != nil && status.Running {
		return locale.Pick(ctx, fmt.Sprintf("已按目标版本 %s（代际 %s）重启 stx-java-proxy，健康探测尚未就绪", plan.TargetVersion, epoch), fmt.Sprintf("stx-java-proxy restarted for target version %s (epoch %s) but health probe is not ready yet", plan.TargetVersion, epoch)), nil
	}
	return locale.Pick(ctx, fmt.Sprintf("目标版本 %s（代际 %s）的 stx-java-proxy 重启已完成（含告警）", plan.TargetVersion, epoch), fmt.Sprintf("stx-java-proxy restart finished with warnings for target version %s (epoch %s)", plan.TargetVersion, epoch)), nil
}

func (s *Service) stopJavaProxyForUpgrade(
	ctx context.Context,
	task *UpgradeTask,
	step *UpgradeTaskStep,
	plan UpgradePlanSnapshot,
) error {
	commandSummary := fmt.Sprintf("cluster.stop stx_java_proxy cluster_id=%d", task.ClusterID)
	if status, err := s.clusterOperator.StopSTXJavaProxy(ctx, task.ClusterID); err != nil {
		if !isBenignJavaProxyLifecycleError(err) {
			message := fmt.Sprintf(
				"best-effort stop of stx-java-proxy before cluster stop failed: %s / 停集群前 best-effort 停止 stx-java-proxy 失败：%s",
				err.Error(),
				err.Error(),
			)
			if logErr := s.appendTaskLog(ctx, task.ID, uintPtr(step.ID), nil, step.Code, LogLevelWarn, LogEventTypeNote, message, commandSummary); logErr != nil {
				return logErr
			}
		}
	} else if status != nil {
		message := fmt.Sprintf(
			"stx-java-proxy stopped before cluster stop (running=%v) / 停集群前已停止 stx-java-proxy（running=%v）",
			status.Running,
			status.Running,
		)
		if logErr := s.appendTaskLog(ctx, task.ID, uintPtr(step.ID), nil, step.Code, LogLevelInfo, LogEventTypeProgress, message, commandSummary); logErr != nil {
			return logErr
		}
	}

	for _, target := range plan.NodeTargets {
		if sameInstallDirForUpgrade(target.SourceInstallDir, target.TargetInstallDir) {
			continue
		}
		if target.Role != string(clusterapp.NodeRoleMaster) && target.Role != string(clusterapp.NodeRoleMasterWorker) {
			continue
		}
		agentID, connected := s.agentCommandSender.GetAgentByHostID(target.HostID)
		if !connected || strings.TrimSpace(agentID) == "" {
			continue
		}
		targetSummary := fmt.Sprintf(
			"agent.stop stx_java_proxy install_dir=%s version=%s",
			target.TargetInstallDir,
			plan.TargetVersion,
		)
		success, output, sendErr := s.agentCommandSender.SendCommand(ctx, agentID, "stop", map[string]string{
			"service":     "stx_java_proxy",
			"cluster_id":  fmt.Sprintf("%d", task.ClusterID),
			"install_dir": target.TargetInstallDir,
			"version":     plan.TargetVersion,
		})
		if sendErr != nil || !success {
			detail := firstNonEmptyUpgradeMessage(errorStringUpgrade(sendErr), output, "stop stx-java-proxy on target dir failed")
			if isBenignJavaProxyLifecycleError(fmt.Errorf("%s", detail)) {
				continue
			}
			message := fmt.Sprintf(
				"best-effort stop of stx-java-proxy on target dir %s failed: %s / 在目标目录 %s 上 best-effort 停止 stx-java-proxy 失败：%s",
				target.TargetInstallDir,
				detail,
				target.TargetInstallDir,
				detail,
			)
			if logErr := s.appendTaskLog(ctx, task.ID, uintPtr(step.ID), nil, step.Code, LogLevelWarn, LogEventTypeNote, message, targetSummary); logErr != nil {
				return logErr
			}
		}
	}
	return nil
}

func (s *Service) restartJavaProxyBestEffort(
	ctx context.Context,
	task *UpgradeTask,
	step *UpgradeTaskStep,
	seatunnelVersion string,
) (*clusterapp.STXJavaProxyStatus, error) {
	epoch := seatunnel.ProxyEpochForVersion(seatunnelVersion)
	commandSummary := fmt.Sprintf(
		"cluster.restart stx_java_proxy cluster_id=%d version=%s epoch=%s",
		task.ClusterID,
		seatunnelVersion,
		epoch,
	)
	status, err := s.clusterOperator.RestartSTXJavaProxy(ctx, task.ClusterID)
	if err != nil {
		message := fmt.Sprintf(
			"best-effort restart of stx-java-proxy for version %s (epoch %s) failed: %s / 按版本 %s（代际 %s）best-effort 重启 stx-java-proxy 失败：%s",
			seatunnelVersion,
			epoch,
			err.Error(),
			seatunnelVersion,
			epoch,
			err.Error(),
		)
		if logErr := s.appendTaskLog(ctx, task.ID, uintPtr(step.ID), nil, step.Code, LogLevelWarn, LogEventTypeNote, message, commandSummary); logErr != nil {
			return status, logErr
		}
		return status, nil
	}
	if status != nil && !status.Healthy {
		message := locale.Pick(ctx, fmt.Sprintf("已按版本 %s（代际 %s）重启 stx-java-proxy，但尚未健康：%s", seatunnelVersion, epoch, firstNonEmptyUpgradeMessage(status.Message, "health probe failed")), fmt.Sprintf("stx-java-proxy restarted for version %s (epoch %s) but is not healthy yet: %s", seatunnelVersion, epoch, firstNonEmptyUpgradeMessage(status.Message, "health probe failed")))
		if logErr := s.appendTaskLog(ctx, task.ID, uintPtr(step.ID), nil, step.Code, LogLevelWarn, LogEventTypeNote, message, commandSummary); logErr != nil {
			return status, logErr
		}
		return status, nil
	}
	message := locale.Pick(ctx, fmt.Sprintf("已按版本 %s（代际 %s）重启 stx-java-proxy", seatunnelVersion, epoch), fmt.Sprintf("stx-java-proxy restarted for version %s (epoch %s)", seatunnelVersion, epoch))
	if logErr := s.appendTaskLog(ctx, task.ID, uintPtr(step.ID), nil, step.Code, LogLevelInfo, LogEventTypeSuccess, message, commandSummary); logErr != nil {
		return status, logErr
	}
	return status, nil
}

func isBenignJavaProxyLifecycleError(err error) bool {
	if err == nil {
		return true
	}
	message := strings.ToLower(err.Error())
	benignFragments := []string{
		"already stopped",
		"not running",
		"no online master",
		"not found",
		"no such process",
	}
	for _, fragment := range benignFragments {
		if strings.Contains(message, fragment) {
			return true
		}
	}
	return false
}

func firstNonEmptyUpgradeMessage(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func errorStringUpgrade(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (s *Service) executeClusterLifecycleStep(ctx context.Context, task *UpgradeTask, step *UpgradeTaskStep, operation clusterapp.OperationType, nodesByClusterNodeID map[uint]*UpgradeNodeExecution, nodeSuccessStatus ExecutionStatus) error {
	commandSummary := fmt.Sprintf("cluster.%s cluster_id=%d", operation, task.ClusterID)
	for _, node := range task.NodeExecutions {
		trackedNode := nodesByClusterNodeID[node.ClusterNodeID]
		if trackedNode == nil {
			continue
		}
		message := locale.Pick(ctx, fmt.Sprintf("主机 %s 开始执行集群%s", trackedNode.HostName, operation), fmt.Sprintf("cluster %s started on host %s", operation, trackedNode.HostName))
		if err := s.beginNodeStep(ctx, step, trackedNode, nodeSuccessStatus, message, commandSummary); err != nil {
			return err
		}
	}

	var (
		result *clusterapp.OperationResult
		err    error
	)
	switch operation {
	case clusterapp.OperationStop:
		result, err = s.clusterOperator.Stop(ctx, task.ClusterID)
	case clusterapp.OperationStart:
		result, err = s.clusterOperator.Start(ctx, task.ClusterID)
	default:
		return fmt.Errorf("unsupported cluster operation: %s", operation)
	}
	if err != nil {
		for _, node := range nodesByClusterNodeID {
			_ = s.failNodeStep(ctx, step, node, deriveFailureStatus(nodeSuccessStatus), err, commandSummary)
		}
		return err
	}
	if result == nil {
		emptyErr := fmt.Errorf("cluster %s returned empty result", operation)
		for _, node := range nodesByClusterNodeID {
			_ = s.failNodeStep(ctx, step, node, deriveFailureStatus(nodeSuccessStatus), emptyErr, commandSummary)
		}
		return emptyErr
	}

	var firstErr error
	reported := make(map[uint]bool, len(result.NodeResults))
	for _, nodeResult := range result.NodeResults {
		node := nodesByClusterNodeID[nodeResult.NodeID]
		if node == nil {
			continue
		}
		reported[nodeResult.NodeID] = true
		if nodeResult.Success {
			if err := s.finishNodeStep(ctx, step, node, nodeSuccessStatus, nodeResult.Message, commandSummary); err != nil {
				return err
			}
			continue
		}
		err := fmt.Errorf("%s", nodeResult.Message)
		if firstErr == nil {
			firstErr = err
		}
		_ = s.failNodeStep(ctx, step, node, deriveFailureStatus(nodeSuccessStatus), err, commandSummary)
	}
	if !result.Success {
		stepErr := firstErr
		if stepErr == nil {
			stepErr = fmt.Errorf("%s", result.Message)
		}

		for clusterNodeID, node := range nodesByClusterNodeID {
			if reported[clusterNodeID] {
				continue
			}
			_ = s.failNodeStep(ctx, step, node, deriveFailureStatus(nodeSuccessStatus), stepErr, commandSummary)
		}
		return stepErr
	}
	return nil
}

func (s *Service) finalizeNodeExecutionsSuccess(ctx context.Context, task *UpgradeTask) error {
	for i := range task.NodeExecutions {
		node := &task.NodeExecutions[i]
		node.Status = ExecutionStatusSucceeded
		node.CurrentStep = StepCodeComplete
		node.Message = normalizeUserVisibleText(locale.Pick(ctx, fmt.Sprintf("已完成升级到 %s", task.TargetVersion), fmt.Sprintf("upgrade to %s completed", task.TargetVersion)))
		node.Error = ""
		now := time.Now()
		node.CompletedAt = &now
		if err := s.UpdateNodeExecution(ctx, node); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) finalizeNodeExecutionsFailed(ctx context.Context, task *UpgradeTask, reason string) error {
	for i := range task.NodeExecutions {
		node := &task.NodeExecutions[i]
		if node.Status == ExecutionStatusRollbackSucceeded || node.Status == ExecutionStatusRollbackFailed {
			continue
		}
		node.Status = ExecutionStatusFailed
		node.CurrentStep = task.FailureStep
		node.Message = normalizeUserVisibleText(locale.Pick(ctx, fmt.Sprintf("升级在 %s 失败", task.FailureStep), fmt.Sprintf("upgrade failed at %s", task.FailureStep)))
		node.Error = normalizeUserVisibleText(reason)
		now := time.Now()
		node.CompletedAt = &now
		if err := s.UpdateNodeExecution(ctx, node); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) finalizeNodeExecutionsRollbackFailed(ctx context.Context, task *UpgradeTask, reason string) error {
	for i := range task.NodeExecutions {
		node := &task.NodeExecutions[i]
		if node.Status == ExecutionStatusRollbackSucceeded {
			continue
		}
		if node.Status == ExecutionStatusRollbackFailed && node.CompletedAt != nil {

			continue
		}
		node.Status = ExecutionStatusRollbackFailed
		node.CurrentStep = task.CurrentStep
		node.Message = normalizeUserVisibleText(locale.Pick(ctx, "回滚失败", "rollback failed"))
		node.Error = normalizeUserVisibleText(reason)
		now := time.Now()
		node.CompletedAt = &now
		if err := s.UpdateNodeExecution(ctx, node); err != nil {
			return err
		}
	}
	return nil
}

func nodeJavaHomePointer(target NodeTarget, restore bool) *string {
	if restore {
		if target.SourceJavaHome != nil {
			value := *target.SourceJavaHome
			return &value
		}
		if target.JavaHome == "" {
			return nil
		}
		value := target.JavaHome
		return &value
	}
	if target.JavaHome == "" && target.SourceJavaHome == nil {
		return nil
	}
	value := target.JavaHome
	return &value
}

func stringPtr(value string) *string {
	return &value
}

func derefStringPtr(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func (s *Service) restoreClusterMetadata(ctx context.Context, clusterID uint, nodeTargets []NodeTarget, sourceVersion string) error {
	for _, target := range nodeTargets {
		installDir := target.SourceInstallDir
		if _, err := s.clusterOperator.UpdateNode(ctx, clusterID, target.ClusterNodeID, &clusterapp.UpdateNodeRequest{
			InstallDir: &installDir,
			JavaHome:   nodeJavaHomePointer(target, true),
		}); err != nil {
			return err
		}
	}
	clusterInstallDir := ""
	if len(nodeTargets) > 0 {
		clusterInstallDir = nodeTargets[0].SourceInstallDir
	}
	_, err := s.clusterOperator.Update(ctx, clusterID, &clusterapp.UpdateClusterRequest{Version: &sourceVersion, InstallDir: &clusterInstallDir})
	return err
}

func (s *Service) runManagedCommand(ctx context.Context, hostID uint, params map[string]string) (string, error) {
	agentID, connected := s.agentCommandSender.GetAgentByHostID(hostID)
	if !connected || agentID == "" {
		return "", fmt.Errorf("主机 %d 的 Agent 未连接", hostID)
	}
	success, output, err := s.agentCommandSender.SendCommand(ctx, agentID, "upgrade", params)
	if err != nil {
		return "", err
	}
	if !success {
		return "", fmt.Errorf("%s", output)
	}
	return output, nil
}

func sameInstallDirForUpgrade(sourceDir, targetDir string) bool {
	source := strings.TrimSpace(sourceDir)
	target := strings.TrimSpace(targetDir)
	if source == "" || target == "" {
		return false
	}
	return filepath.Clean(source) == filepath.Clean(target)
}

func (s *Service) startStep(ctx context.Context, task *UpgradeTask, step *UpgradeTaskStep) error {
	now := time.Now()
	step.Status = ExecutionStatusRunning
	step.StartedAt = &now
	step.CompletedAt = nil
	step.Error = ""
	step.Message = normalizeUserVisibleText(locale.Pick(ctx, fmt.Sprintf("%s 执行中", step.Code), fmt.Sprintf("%s is running", step.Code)))
	if err := s.UpdateTaskStep(ctx, step); err != nil {
		return err
	}
	task.CurrentStep = step.Code
	switch {
	case step.Code == StepCodeFailed:
		task.Status = ExecutionStatusFailed
	case IsRollbackStep(step.Code):
		task.RollbackStatus = ExecutionStatusRollbackRunning
	default:
		task.Status = ExecutionStatusRunning
	}
	if task.StartedAt == nil {
		task.StartedAt = &now
	}
	if err := s.UpdateTask(ctx, task); err != nil {
		return err
	}
	logger.Info(ctx, "upgrade step started",
		zap.String("step", string(step.Code)),
		zap.Int("sequence", step.Sequence),
		zap.Bool("rollback_step", IsRollbackStep(step.Code)),
	)
	return s.appendTaskLog(ctx, task.ID, uintPtr(step.ID), nil, step.Code, LogLevelInfo, LogEventTypeStarted, normalizeUserVisibleText(locale.Pick(ctx, fmt.Sprintf("%s 开始执行", step.Code), fmt.Sprintf("%s started", step.Code))), "")
}

func (s *Service) finishStep(ctx context.Context, task *UpgradeTask, step *UpgradeTaskStep, message string) error {
	now := time.Now()
	step.Status = ExecutionStatusSucceeded
	step.CompletedAt = &now
	step.Message = normalizeUserVisibleText(message)
	if err := s.UpdateTaskStep(ctx, step); err != nil {
		return err
	}
	fields := []zap.Field{zap.String("step", string(step.Code))}
	if step.StartedAt != nil {
		fields = append(fields, zap.Int64("step_elapsed_ms", time.Since(*step.StartedAt).Milliseconds()))
	}
	logger.Info(ctx, "upgrade step succeeded", fields...)
	return s.appendTaskLog(ctx, task.ID, uintPtr(step.ID), nil, step.Code, LogLevelInfo, LogEventTypeSuccess, normalizeUserVisibleText(message), "")
}

func (s *Service) failStep(ctx context.Context, task *UpgradeTask, step *UpgradeTaskStep, err error) error {
	now := time.Now()
	step.Status = ExecutionStatusFailed
	step.CompletedAt = &now
	step.Error = normalizeUserVisibleText(err.Error())
	step.Message = normalizeUserVisibleText(locale.Pick(ctx, fmt.Sprintf("%s 执行失败", step.Code), fmt.Sprintf("%s failed", step.Code)))
	task.CurrentStep = step.Code
	task.FailureStep = step.Code
	if IsRollbackStep(step.Code) {
		task.RollbackStatus = ExecutionStatusRollbackFailed
		task.RollbackReason = normalizeUserVisibleText(err.Error())

		if finalizeErr := s.finalizeNodeExecutionsRollbackFailed(ctx, task, err.Error()); finalizeErr != nil {
			return finalizeErr
		}
	} else {
		task.Status = ExecutionStatusFailed
		task.FailureReason = normalizeUserVisibleText(err.Error())
	}
	if updateErr := s.UpdateTaskStep(ctx, step); updateErr != nil {
		return updateErr
	}
	if updateErr := s.UpdateTask(ctx, task); updateErr != nil {
		return updateErr
	}
	fields := []zap.Field{
		zap.String("step", string(step.Code)),
		zap.Bool("rollback_step", IsRollbackStep(step.Code)),
		zap.Error(err),
	}
	if step.StartedAt != nil {
		fields = append(fields, zap.Int64("step_elapsed_ms", time.Since(*step.StartedAt).Milliseconds()))
	}
	logger.Error(ctx, "upgrade step failed", fields...)
	return s.appendTaskLog(ctx, task.ID, uintPtr(step.ID), nil, step.Code, LogLevelError, LogEventTypeFailed, normalizeUserVisibleText(err.Error()), "")
}

func (s *Service) beginNodeStep(ctx context.Context, step *UpgradeTaskStep, node *UpgradeNodeExecution, status ExecutionStatus, message, commandSummary string) error {
	if node == nil {
		return nil
	}
	now := time.Now()
	node.TaskStepID = uintPtr(step.ID)
	node.CurrentStep = step.Code
	node.Status = status
	node.Message = normalizeUserVisibleText(message)
	node.Error = ""
	if node.StartedAt == nil {
		node.StartedAt = &now
	}
	node.CompletedAt = nil
	if err := s.UpdateNodeExecution(ctx, node); err != nil {
		return err
	}
	return s.appendNodeLog(ctx, step, node, LogLevelInfo, LogEventTypeStarted, normalizeUserVisibleText(message), commandSummary)
}

func (s *Service) finishNodeStep(ctx context.Context, step *UpgradeTaskStep, node *UpgradeNodeExecution, status ExecutionStatus, message, commandSummary string) error {
	if node == nil {
		return nil
	}
	node.TaskStepID = uintPtr(step.ID)
	node.CurrentStep = step.Code
	node.Status = status
	node.Message = normalizeUserVisibleText(message)
	node.Error = ""
	if isTerminalNodeStatus(status) {
		now := time.Now()
		node.CompletedAt = &now
	} else {
		node.CompletedAt = nil
	}
	if err := s.UpdateNodeExecution(ctx, node); err != nil {
		return err
	}
	return s.appendNodeLog(ctx, step, node, LogLevelInfo, LogEventTypeSuccess, normalizeUserVisibleText(message), commandSummary)
}

func (s *Service) failNodeStep(ctx context.Context, step *UpgradeTaskStep, node *UpgradeNodeExecution, status ExecutionStatus, err error, commandSummary string) error {
	if node == nil {
		return nil
	}
	now := time.Now()
	node.TaskStepID = uintPtr(step.ID)
	node.CurrentStep = step.Code
	node.Status = status
	node.Message = normalizeUserVisibleText(locale.Pick(ctx, fmt.Sprintf("%s 在 %s 上失败", step.Code, node.HostName), fmt.Sprintf("%s failed on %s", step.Code, node.HostName)))
	node.Error = normalizeUserVisibleText(err.Error())
	node.CompletedAt = &now
	if updateErr := s.UpdateNodeExecution(ctx, node); updateErr != nil {
		return updateErr
	}
	logger.Error(ctx, "upgrade node step failed",
		zap.String("step", string(step.Code)),
		zap.Uint("host_id", node.HostID),
		zap.String("host_name", node.HostName),
		zap.String("role", node.Role),
		zap.Error(err),
	)
	return s.appendNodeLog(ctx, step, node, LogLevelError, LogEventTypeFailed, normalizeUserVisibleText(err.Error()), commandSummary)
}

func (s *Service) appendTaskLog(ctx context.Context, taskID uint, stepID *uint, nodeID *uint, stepCode StepCode, level LogLevel, eventType LogEventType, message, commandSummary string) error {
	return s.appendStructuredLog(ctx, taskID, stepID, nodeID, stepCode, level, eventType, message, commandSummary, nil)
}

func (s *Service) appendNodeLog(ctx context.Context, step *UpgradeTaskStep, node *UpgradeNodeExecution, level LogLevel, eventType LogEventType, message, commandSummary string) error {
	metadata := LogMetadata{
		"host_id":   node.HostID,
		"host_name": node.HostName,
		"host_ip":   node.HostIP,
		"role":      node.Role,
	}
	return s.appendStructuredLog(ctx, node.TaskID, uintPtr(step.ID), uintPtr(node.ID), step.Code, level, eventType, message, commandSummary, metadata)
}

func (s *Service) appendStructuredLog(ctx context.Context, taskID uint, stepID *uint, nodeID *uint, stepCode StepCode, level LogLevel, eventType LogEventType, message, commandSummary string, metadata LogMetadata) error {
	return s.AppendStepLog(ctx, &UpgradeStepLog{
		TaskID:          taskID,
		TaskStepID:      stepID,
		NodeExecutionID: nodeID,
		StepCode:        stepCode,
		Level:           level,
		EventType:       eventType,
		Message:         normalizeUserVisibleText(message),
		CommandSummary:  commandSummary,
		Metadata:        metadata,
	})
}

func buildNodeExecutionIndexes(nodes []UpgradeNodeExecution) (map[string]*UpgradeNodeExecution, map[uint]*UpgradeNodeExecution) {
	byKey := make(map[string]*UpgradeNodeExecution, len(nodes))
	byClusterNodeID := make(map[uint]*UpgradeNodeExecution, len(nodes))
	for i := range nodes {
		node := &nodes[i]
		byKey[nodeExecutionKey(node.HostID, node.Role)] = node
		byClusterNodeID[node.ClusterNodeID] = node
	}
	return byKey, byClusterNodeID
}

func selectSmokeTestTarget(nodeTargets []NodeTarget) (NodeTarget, bool) {
	if len(nodeTargets) == 0 {
		return NodeTarget{}, false
	}

	bestIndex := -1
	bestRank := 100
	for i, target := range nodeTargets {
		rank := smokeTestRoleRank(target.Role)
		if rank < bestRank {
			bestRank = rank
			bestIndex = i
		}
	}
	if bestIndex < 0 {
		return NodeTarget{}, false
	}
	return nodeTargets[bestIndex], true
}

func smokeTestRoleRank(role string) int {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "master", "master_worker", "master-worker", "hybrid":
		return 0
	case "worker":
		return 1
	default:
		return 2
	}
}

func isTerminalNodeStatus(status ExecutionStatus) bool {
	switch status {
	case ExecutionStatusSucceeded, ExecutionStatusFailed, ExecutionStatusRollbackSucceeded, ExecutionStatusRollbackFailed, ExecutionStatusCancelled:
		return true
	default:
		return false
	}
}

func deriveFailureStatus(successStatus ExecutionStatus) ExecutionStatus {
	switch successStatus {
	case ExecutionStatusRollbackRunning, ExecutionStatusRollbackSucceeded:
		return ExecutionStatusRollbackFailed
	default:
		return ExecutionStatusFailed
	}
}

func collectConnectorFileNames(connectors []ConnectorArtifact) []string {
	files := make([]string, 0, len(connectors))
	for _, connector := range connectors {
		if connector.FileName != "" {
			files = append(files, connector.FileName)
		}
	}
	return dedupeSortedStrings(files)
}

func collectLibraryFileNames(libraries []LibraryArtifact) []string {
	files := make([]string, 0, len(libraries))
	for _, library := range libraries {
		if library.FileName != "" {
			files = append(files, library.FileName)
		}
	}
	return dedupeSortedStrings(files)
}

func collectPluginDependencyPaths(dependencies []PluginDependencyArtifact) []string {
	files := make([]string, 0, len(dependencies))
	for _, dependency := range dependencies {
		if strings.TrimSpace(dependency.RelativePath) != "" {
			files = append(files, dependency.RelativePath)
		}
	}
	return dedupeSortedStrings(files)
}

func nodeExecutionKey(hostID uint, role string) string {
	return fmt.Sprintf("%d:%s", hostID, role)
}

func parseOutputValue(output, key, fallback string) string {
	parts := strings.SplitN(output, "=", 2)
	if len(parts) == 2 && parts[0] == key {
		return parts[1]
	}
	return fallback
}

func canRollbackTask(steps []UpgradeTaskStep) bool {
	for _, step := range steps {
		if step.Code == StepCodeBackup && step.Status == ExecutionStatusSucceeded {
			return true
		}
	}
	return false
}

func cutoverWindowEntered(steps []UpgradeTaskStep) bool {
	for _, step := range steps {
		if step.Code != StepCodeStopCluster {
			continue
		}
		return step.Status != ExecutionStatusPending && step.Status != ""
	}
	return false
}

func sourceDirModified(backupPaths map[string]string) bool {
	for _, backupDir := range backupPaths {
		if strings.TrimSpace(backupDir) != "" {
			return true
		}
	}
	return false
}

func (s *Service) rollbackBeforeCutover(ctx context.Context, task *UpgradeTask, plan UpgradePlanSnapshot, nodesByKey map[string]*UpgradeNodeExecution, prepareStep, restoreStep, restartStep, verifyStep *UpgradeTaskStep) error {
	if err := s.startStep(ctx, task, prepareStep); err != nil {
		return err
	}
	if err := s.appendTaskLog(ctx, task.ID, uintPtr(prepareStep.ID), nil, prepareStep.Code, LogLevelWarn, LogEventTypeRollback, locale.Pick(ctx, fmt.Sprintf("因 %s 在切换窗口前失败触发回滚：%s；运行中的集群未被停止", task.FailureStep, task.FailureReason), fmt.Sprintf("rollback triggered because %s failed before the cutover window: %s; the running cluster was not stopped", task.FailureStep, task.FailureReason)), ""); err != nil {
		return err
	}
	if err := s.finishStep(ctx, task, prepareStep, locale.Pick(ctx, "失败发生在切换窗口之前，集群保持运行，无需停止", "failure happened before cutover; cluster left running, no stop needed")); err != nil {
		return err
	}
	if err := s.skipStep(ctx, task, restoreStep, locale.Pick(ctx, "源安装目录未被修改，无需恢复", "source install dirs were never modified; nothing to restore")); err != nil {
		return err
	}
	if err := s.skipStep(ctx, task, restartStep, locale.Pick(ctx, "集群未被停止，跳过重启", "cluster was never stopped; restart skipped")); err != nil {
		return err
	}

	if err := s.startStep(ctx, task, verifyStep); err != nil {
		return err
	}
	for _, target := range plan.NodeTargets {
		node := nodesByKey[nodeExecutionKey(target.HostID, target.Role)]
		commandSummary := fmt.Sprintf("upgrade verify_cluster_health install_dir=%s", target.SourceInstallDir)
		if err := s.beginNodeStep(ctx, verifyStep, node, ExecutionStatusRollbackRunning, locale.Pick(ctx, fmt.Sprintf("正在确认源目录 %s 完好", target.SourceInstallDir), fmt.Sprintf("verifying source install dir %s is intact", target.SourceInstallDir)), commandSummary); err != nil {
			return err
		}
		if _, err := s.runManagedCommand(ctx, target.HostID, map[string]string{
			"sub_command": "verify_cluster_health",
			"install_dir": target.SourceInstallDir,
		}); err != nil {
			_ = s.failNodeStep(ctx, verifyStep, node, ExecutionStatusRollbackFailed, err, commandSummary)
			if failErr := s.failStep(ctx, task, verifyStep, err); failErr != nil {
				return failErr
			}
			return err
		}
		if err := s.finishNodeStep(ctx, verifyStep, node, ExecutionStatusRollbackSucceeded, locale.Pick(ctx, fmt.Sprintf("源目录 %s 完好，集群保持运行", target.SourceInstallDir), fmt.Sprintf("source dir %s intact, cluster kept running", target.SourceInstallDir)), commandSummary); err != nil {
			return err
		}
	}
	return s.finishStep(ctx, task, verifyStep, locale.Pick(ctx, "回滚校验完成，集群未被中断", "rollback verification completed; cluster was not interrupted"))
}

func (s *Service) skipStep(ctx context.Context, task *UpgradeTask, step *UpgradeTaskStep, message string) error {
	now := time.Now()
	step.Status = ExecutionStatusSkipped
	if step.StartedAt == nil {
		step.StartedAt = &now
	}
	step.CompletedAt = &now
	step.Error = ""
	step.Message = normalizeUserVisibleText(message)
	if err := s.UpdateTaskStep(ctx, step); err != nil {
		return err
	}
	return s.appendTaskLog(ctx, task.ID, uintPtr(step.ID), nil, step.Code, LogLevelInfo, LogEventTypeNote, normalizeUserVisibleText(message), "")
}
