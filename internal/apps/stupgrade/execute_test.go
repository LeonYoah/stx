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
	"reflect"
	"strings"
	"testing"
	"time"

	clusterapp "github.com/LeonYoah/stx/internal/apps/cluster"
	appconfig "github.com/LeonYoah/stx/internal/apps/config"
	installerapp "github.com/LeonYoah/stx/internal/apps/installer"
	pluginapp "github.com/LeonYoah/stx/internal/apps/plugin"
	"gorm.io/gorm"
)

type stubClusterOperator struct {
	stopCalls         int
	startCalls        int
	proxyStopCalls    int
	proxyRestartCalls int
	proxyStopErr      error
	proxyRestartErr   error
	clusterVersions   []string
	clusterInstallDir []string
	nodeInstallDirs   map[uint][]string
	nodeJavaHomes     map[uint][]string
	// stopErrOnCall 让第 N 次 Stop 返回错误（1 起计）。stopErrOnCall makes the Nth Stop call fail (1-based).
	stopErrOnCall            int
	stopUnreportedFailOnCall int
}

func (s *stubClusterOperator) Start(ctx context.Context, clusterID uint) (*clusterapp.OperationResult, error) {
	s.startCalls++
	return &clusterapp.OperationResult{
		ClusterID: clusterID,
		Operation: clusterapp.OperationStart,
		Success:   true,
		Message:   "cluster started",
		NodeResults: []*clusterapp.NodeOperationResult{{
			NodeID:   11,
			HostID:   101,
			HostName: "node-a",
			Success:  true,
			Message:  "started",
		}},
	}, nil
}

func (s *stubClusterOperator) Stop(ctx context.Context, clusterID uint) (*clusterapp.OperationResult, error) {
	s.stopCalls++
	if s.stopErrOnCall > 0 && s.stopCalls == s.stopErrOnCall {
		return nil, fmt.Errorf("stop cluster failed: agent unreachable")
	}
	if s.stopUnreportedFailOnCall > 0 && s.stopCalls == s.stopUnreportedFailOnCall {
		// 多节点集群常见形态：整体失败且部分节点未回报结果。
		// Typical multi-node shape: overall failure with some nodes never reporting.
		return &clusterapp.OperationResult{
			ClusterID: clusterID,
			Operation: clusterapp.OperationStop,
			Success:   false,
			Message:   "stop aborted: first node failed",
		}, nil
	}
	return &clusterapp.OperationResult{
		ClusterID: clusterID,
		Operation: clusterapp.OperationStop,
		Success:   true,
		Message:   "cluster stopped",
		NodeResults: []*clusterapp.NodeOperationResult{{
			NodeID:   11,
			HostID:   101,
			HostName: "node-a",
			Success:  true,
			Message:  "stopped",
		}},
	}, nil
}

func (s *stubClusterOperator) StopSTXJavaProxy(ctx context.Context, clusterID uint) (*clusterapp.STXJavaProxyStatus, error) {
	s.proxyStopCalls++
	if s.proxyStopErr != nil {
		return &clusterapp.STXJavaProxyStatus{
			ClusterID: clusterID,
			Service:   "stx_java_proxy",
			Message:   s.proxyStopErr.Error(),
		}, s.proxyStopErr
	}
	return &clusterapp.STXJavaProxyStatus{
		ClusterID: clusterID,
		Service:   "stx_java_proxy",
		Managed:   true,
		Running:   false,
		Healthy:   false,
		Message:   "stopped",
	}, nil
}

func (s *stubClusterOperator) RestartSTXJavaProxy(ctx context.Context, clusterID uint) (*clusterapp.STXJavaProxyStatus, error) {
	s.proxyRestartCalls++
	if s.proxyRestartErr != nil {
		return &clusterapp.STXJavaProxyStatus{
			ClusterID: clusterID,
			Service:   "stx_java_proxy",
			Message:   s.proxyRestartErr.Error(),
		}, s.proxyRestartErr
	}
	return &clusterapp.STXJavaProxyStatus{
		ClusterID: clusterID,
		Service:   "stx_java_proxy",
		Managed:   true,
		Running:   true,
		Healthy:   true,
		Endpoint:  "http://127.0.0.1:18080",
		Message:   "restarted",
	}, nil
}

func (s *stubClusterOperator) Update(ctx context.Context, id uint, req *clusterapp.UpdateClusterRequest) (*clusterapp.Cluster, error) {
	if req.Version != nil {
		s.clusterVersions = append(s.clusterVersions, *req.Version)
	}
	if req.InstallDir != nil {
		s.clusterInstallDir = append(s.clusterInstallDir, *req.InstallDir)
	}
	return &clusterapp.Cluster{ID: id, Version: derefString(req.Version), InstallDir: derefString(req.InstallDir)}, nil
}

func (s *stubClusterOperator) UpdateNode(ctx context.Context, clusterID uint, nodeID uint, req *clusterapp.UpdateNodeRequest) (*clusterapp.ClusterNode, error) {
	if s.nodeInstallDirs == nil {
		s.nodeInstallDirs = make(map[uint][]string)
	}
	if s.nodeJavaHomes == nil {
		s.nodeJavaHomes = make(map[uint][]string)
	}
	if req.InstallDir != nil {
		s.nodeInstallDirs[nodeID] = append(s.nodeInstallDirs[nodeID], *req.InstallDir)
	}
	if req.JavaHome != nil {
		s.nodeJavaHomes[nodeID] = append(s.nodeJavaHomes[nodeID], *req.JavaHome)
	}
	return &clusterapp.ClusterNode{
		ID:         nodeID,
		ClusterID:  clusterID,
		InstallDir: derefString(req.InstallDir),
		JavaHome:   derefString(req.JavaHome),
	}, nil
}

type stubPackageTransferer struct {
	remotePath string
	calls      []string
}

func (s *stubPackageTransferer) TransferPackageToAgent(ctx context.Context, agentID string, version string, status *installerapp.InstallationStatus) (string, error) {
	s.calls = append(s.calls, fmt.Sprintf("%s:%s", agentID, version))
	if s.remotePath != "" {
		return s.remotePath, nil
	}
	return fmt.Sprintf("/tmp/%s/apache-seatunnel-%s-bin.tar.gz", agentID, version), nil
}

type agentCommandRecord struct {
	agentID     string
	commandType string
	params      map[string]string
}

type stubAgentCommandSender struct {
	agents               map[uint]string
	commands             []agentCommandRecord
	failTargetHealthOnce bool
	failedInstallDir     string
	failSmokeTestOnce    bool
	smokeTestFailures    []string
	smokeFailureHostID   uint
	// unwritableDirs 中的目录在 check_path_ready 中返回不可写。
	// Directories in unwritableDirs report not writable from check_path_ready.
	unwritableDirs map[string]bool
	// processDownChecks 记录各安装目录 check_process 先返回“未运行”的次数。
	// processDownChecks is how many check_process probes per install dir report "not running" first.
	processDownChecks map[string]int
	// failSubCommand 指定的子命令总是失败。failSubCommand always fails.
	failSubCommand string
	// javaVersion 是 check_java 上报的 JDK 主版本号；0 时按 11 应答。
	// javaVersion is the JDK major reported by check_java; 0 answers as 11.
	javaVersion int
	// javaVersionByHome 按 java_home 覆盖上报版本，用于验证目标 JDK 覆盖当前节点路径。
	// javaVersionByHome overrides the reported version by java_home, to verify a target JDK override.
	javaVersionByHome map[string]int
}

func (s *stubAgentCommandSender) GetAgentByHostID(hostID uint) (string, bool) {
	agentID, ok := s.agents[hostID]
	return agentID, ok
}

func (s *stubAgentCommandSender) SendCommand(ctx context.Context, agentID string, commandType string, params map[string]string) (bool, string, error) {
	copied := make(map[string]string, len(params))
	for key, value := range params {
		copied[key] = value
	}
	s.commands = append(s.commands, agentCommandRecord{agentID: agentID, commandType: commandType, params: copied})

	// 升级流程会在双目录场景下直接下发 stx_java_proxy stop。
	// Dual-dir upgrade may send stx_java_proxy stop commands directly.
	if commandType == "stop" && (copied["service"] == "stx_java_proxy" || copied["target"] == "stx_java_proxy") {
		return true, `{"service":"stx_java_proxy","managed":true,"running":false,"healthy":false,"message":"stopped"}`, nil
	}

	subCommand := copied["sub_command"]
	if s.failSubCommand != "" && subCommand == s.failSubCommand {
		return false, fmt.Sprintf("%s failed", subCommand), nil
	}
	switch subCommand {
	case "check_path_ready":
		if s.unwritableDirs[copied["path"]] {
			return false, `{"success":false,"message":"parent directory is not writable"}`, nil
		}
		return true, `{"success":true,"message":"path ready"}`, nil
	case "check_java":
		version := s.javaVersion
		if version == 0 {
			version = 11
		}
		source := "detected"
		home := "/opt/java"
		if configured := strings.TrimSpace(copied["java_home"]); configured != "" {
			source = "custom"
			home = configured
		}
		if s.javaVersionByHome != nil {
			if override, ok := s.javaVersionByHome[home]; ok {
				version = override
			}
		}
		return true, fmt.Sprintf(`{"success":true,"message":"ok","details":{"installed_version":"%d","java_home":"%s","java_bin":"%s/bin/java","java_home_source":"%s","version_string":"%d.0.1"}}`, version, home, home, source, version), nil
	case "check_process":
		if remaining := s.processDownChecks[copied["install_dir"]]; remaining != 0 {
			if remaining > 0 {
				s.processDownChecks[copied["install_dir"]] = remaining - 1
			}
			return false, `{"success":false,"message":"SeaTunnel process not found"}`, nil
		}
		return true, `{"success":true,"message":"SeaTunnel process found: PID=4242"}`, nil
	case "backup_install_dir":
		return true, fmt.Sprintf("backup_path=%s", copied["backup_dir"]), nil
	case "extract_package_to_dir":
		return true, fmt.Sprintf("target_dir=%s", copied["target_dir"]), nil
	case "sync_connectors_manifest":
		return true, fmt.Sprintf("connectors_dir=%s/connectors", copied["install_dir"]), nil
	case "sync_lib_manifest":
		return true, fmt.Sprintf("lib_dir=%s/lib", copied["install_dir"]), nil
	case "sync_plugins_manifest":
		return true, fmt.Sprintf("plugins_dir=%s/plugins", copied["install_dir"]), nil
	case "apply_merged_config":
		return true, `{"success":true}`, nil
	case "switch_install_dir":
		return true, fmt.Sprintf("switched_path=%s", copied["target_dir"]), nil
	case "restore_snapshot":
		return true, fmt.Sprintf("restore_dir=%s", copied["restore_dir"]), nil
	case "verify_cluster_health":
		if s.failTargetHealthOnce && strings.Contains(copied["install_dir"], s.failedInstallDir) {
			s.failTargetHealthOnce = false
			return false, "health check failed", nil
		}
		return true, "health_ok", nil
	case "run_smoke_test_template":
		if len(s.smokeTestFailures) > 0 {
			failure := s.smokeTestFailures[0]
			s.smokeTestFailures = s.smokeTestFailures[1:]
			return false, failure, nil
		}
		if s.failSmokeTestOnce && (s.smokeFailureHostID == 0 || s.smokeFailureHostID == copiedHostID(agentID, s.agents)) {
			s.failSmokeTestOnce = false
			return false, "template smoke test failed", nil
		}
		return true, "smoke_ok", nil
	default:
		return false, fmt.Sprintf("unsupported sub_command: %s", subCommand), nil
	}
}

func TestService_ExecutePlan_success(t *testing.T) {
	database := openTestDB(t)
	repo := NewRepository(database)
	clusterOperator := &stubClusterOperator{}
	agentSender := &stubAgentCommandSender{agents: map[uint]string{101: "agent-node-a"}}
	service := newExecutionService(t, repo, clusterOperator, agentSender)
	pluginProvider := &stubPluginProvider{
		installed: []pluginapp.InstalledPlugin{{
			ClusterID:  1,
			PluginName: "jdbc",
			Version:    "2.3.11",
		}},
		local: []pluginapp.LocalPlugin{{
			Name:       "jdbc",
			ArtifactID: "connector-jdbc",
			Version:    "2.3.12",
		}},
	}
	service.SetPluginProvider(pluginProvider)

	planID := mustCreateReadyPlan(t, service)
	task, err := service.ExecutePlan(context.Background(), planID, 7)
	if err != nil {
		t.Fatalf("ExecutePlan returned error: %v", err)
	}
	if task.Status != ExecutionStatusSucceeded {
		t.Fatalf("expected task status succeeded, got %s", task.Status)
	}
	if task.RollbackStatus != ExecutionStatusPending {
		t.Fatalf("expected rollback status pending, got %s", task.RollbackStatus)
	}
	if task.CurrentStep != StepCodeComplete {
		t.Fatalf("expected current step COMPLETE, got %s", task.CurrentStep)
	}
	if len(task.Steps) != len(DefaultExecutionSteps())+len(DefaultRollbackSteps(len(DefaultExecutionSteps())+1)) {
		t.Fatalf("expected task steps to include rollback branch, got %d", len(task.Steps))
	}
	if len(task.NodeExecutions) != 1 {
		t.Fatalf("expected 1 node execution, got %d", len(task.NodeExecutions))
	}
	node := task.NodeExecutions[0]
	if node.Status != ExecutionStatusSucceeded {
		t.Fatalf("expected node status succeeded, got %s", node.Status)
	}
	if node.CurrentStep != StepCodeComplete {
		t.Fatalf("expected node current step COMPLETE, got %s", node.CurrentStep)
	}
	if clusterOperator.stopCalls != 1 || clusterOperator.startCalls != 1 {
		t.Fatalf("expected stop/start to each run once, got stop=%d start=%d", clusterOperator.stopCalls, clusterOperator.startCalls)
	}
	if clusterOperator.proxyStopCalls < 1 {
		t.Fatalf("expected stx-java-proxy stop during STOP_CLUSTER, got proxyStopCalls=%d", clusterOperator.proxyStopCalls)
	}
	if clusterOperator.proxyRestartCalls < 1 {
		t.Fatalf("expected stx-java-proxy restart during RESTART_JAVA_PROXY, got proxyRestartCalls=%d", clusterOperator.proxyRestartCalls)
	}
	if len(clusterOperator.clusterVersions) == 0 || clusterOperator.clusterVersions[len(clusterOperator.clusterVersions)-1] != "2.3.12" {
		t.Fatalf("expected cluster version updated to 2.3.12, got %+v", clusterOperator.clusterVersions)
	}
	if pluginProvider.recorded["jdbc"] != "2.3.12" {
		t.Fatalf("expected installed plugin version reconciled to 2.3.12, got %+v", pluginProvider.recorded)
	}
	if got := lastString(clusterOperator.nodeInstallDirs[11]); got != "/opt/seatunnel-2.3.12" {
		t.Fatalf("expected node install dir switched to target version, got %q", got)
	}
	for _, command := range agentSender.commands {
		if command.commandType == "stop" &&
			(command.params["service"] == "stx_java_proxy" || command.params["target"] == "stx_java_proxy") {
			continue
		}
		if command.commandType == "check_process" || command.commandType == "check_path_ready" || command.commandType == "check_java" {
			// 运行时进程、目标目录可写与节点 JDK 预检都走 PRECHECK。
			// Runtime process, target-dir writability and node JDK probes all use PRECHECK.
			continue
		}
		if command.commandType != "upgrade" {
			t.Fatalf("expected managed upgrade command type, got %s", command.commandType)
		}
		if strings.TrimSpace(command.params["sub_command"]) == "" {
			t.Fatalf("expected all commands to use managed sub_command, got %+v", command.params)
		}
	}
	if hasSubCommand(agentSender.commands, "backup_install_dir") {
		t.Fatalf("expected double-directory upgrade to skip backup_install_dir command, got %+v", agentSender.commands)
	}
	if !hasSubCommand(agentSender.commands, "run_smoke_test_template") {
		t.Fatalf("expected managed smoke test command, got %+v", agentSender.commands)
	}
	logs, total, err := service.ListStepLogs(context.Background(), &StepLogFilter{TaskID: task.ID, Page: 1, PageSize: 200})
	if err != nil {
		t.Fatalf("ListStepLogs returned error: %v", err)
	}
	if total == 0 || len(logs) == 0 {
		t.Fatalf("expected persisted logs, got total=%d len=%d", total, len(logs))
	}
	foundNodeCommandLog := false
	for _, logEntry := range logs {
		if logEntry.NodeExecutionID != nil && strings.TrimSpace(logEntry.CommandSummary) != "" {
			foundNodeCommandLog = true
			break
		}
	}
	if !foundNodeCommandLog {
		t.Fatalf("expected node-level command summary logs, got %+v", logs)
	}
}

func TestService_ExecutePlan_sameInstallDirTriggersBackup(t *testing.T) {
	database := openTestDB(t)
	repo := NewRepository(database)
	clusterOperator := &stubClusterOperator{}
	agentSender := &stubAgentCommandSender{agents: map[uint]string{101: "agent-node-a"}}
	service := newExecutionService(t, repo, clusterOperator, agentSender)

	planID := mustCreateReadyPlan(t, service)
	plan, err := service.GetPlan(context.Background(), planID)
	if err != nil {
		t.Fatalf("GetPlan returned error: %v", err)
	}
	plan.Snapshot.NodeTargets[0].TargetInstallDir = plan.Snapshot.NodeTargets[0].SourceInstallDir
	if err := service.UpdatePlan(context.Background(), plan); err != nil {
		t.Fatalf("UpdatePlan returned error: %v", err)
	}

	task, err := service.ExecutePlan(context.Background(), planID, 7)
	if err != nil {
		t.Fatalf("ExecutePlan returned error: %v", err)
	}
	if task.Status != ExecutionStatusSucceeded {
		t.Fatalf("expected task status succeeded, got %s", task.Status)
	}
	if !hasSubCommand(agentSender.commands, "backup_install_dir") {
		t.Fatalf("expected same-directory upgrade to trigger backup_install_dir, got %+v", agentSender.commands)
	}
	for _, command := range agentSender.commands {
		if command.params["sub_command"] != "backup_install_dir" {
			continue
		}
		if strings.TrimSpace(command.params["backup_dir"]) == "" {
			t.Fatalf("expected backup_dir to be set for same-directory backup, got %+v", command.params)
		}
	}
}

func TestService_ListTasks_filtersAndPaginates(t *testing.T) {
	database := openTestDB(t)
	repo := NewRepository(database)
	service := NewService(repo)

	buildPlan := func(clusterID uint, targetVersion string) *UpgradePlanRecord {
		t.Helper()
		plan, err := service.CreatePlan(context.Background(), UpgradePlanSnapshot{
			ClusterID:     clusterID,
			SourceVersion: "2.3.11",
			TargetVersion: targetVersion,
			PackageManifest: PackageManifest{
				Version: targetVersion,
			},
			ConnectorManifest: ConnectorManifest{
				Version:    targetVersion,
				Connectors: []ConnectorArtifact{},
				Libraries:  []LibraryArtifact{},
			},
			ConfigMergePlan: ConfigMergePlan{
				Ready:       true,
				Files:       []ConfigMergeFile{},
				GeneratedAt: time.Now(),
			},
			NodeTargets: []NodeTarget{},
			GeneratedAt: time.Now(),
		}, 8, PlanStatusReady, 0)
		if err != nil {
			t.Fatalf("CreatePlan returned error: %v", err)
		}
		return plan
	}

	firstPlan := buildPlan(201, "2.3.12")
	firstTask, err := service.CreateTaskFromPlan(context.Background(), firstPlan.ID, 7)
	if err != nil {
		t.Fatalf("CreateTaskFromPlan returned error: %v", err)
	}

	time.Sleep(10 * time.Millisecond)

	secondPlan := buildPlan(201, "2.3.13")
	secondTask, err := service.CreateTaskFromPlan(context.Background(), secondPlan.ID, 8)
	if err != nil {
		t.Fatalf("CreateTaskFromPlan for second task returned error: %v", err)
	}
	thirdPlan := buildPlan(202, "2.3.14")
	if _, err := service.CreateTaskFromPlan(context.Background(), thirdPlan.ID, 9); err != nil {
		t.Fatalf("CreateTaskFromPlan for third task returned error: %v", err)
	}

	filtered, total, err := service.ListTasks(context.Background(), &TaskListFilter{
		ClusterID: 201,
		Page:      1,
		PageSize:  10,
	})
	if err != nil {
		t.Fatalf("ListTasks returned error: %v", err)
	}
	if total != 2 {
		t.Fatalf("expected total=2 after cluster filter, got %d", total)
	}
	if len(filtered) != 2 {
		t.Fatalf("expected filtered list length=2, got %d", len(filtered))
	}
	if filtered[0].ID != secondTask.ID || filtered[1].ID != firstTask.ID {
		t.Fatalf("expected filtered list to contain only cluster 201 tasks in desc order, got %+v", filtered)
	}

	paged, total, err := service.ListTasks(context.Background(), &TaskListFilter{
		ClusterID: 201,
		Page:      1,
		PageSize:  1,
	})
	if err != nil {
		t.Fatalf("ListTasks with pagination returned error: %v", err)
	}
	if total != 2 {
		t.Fatalf("expected total=2 for all tasks, got %d", total)
	}
	if len(paged) != 1 {
		t.Fatalf("expected paged result length=1, got %d", len(paged))
	}
	if paged[0].ID != secondTask.ID {
		t.Fatalf("expected latest task to be returned first, got %+v", paged[0])
	}
}

func TestService_ExecutePlan_failureTriggersRollback(t *testing.T) {
	database := openTestDB(t)
	repo := NewRepository(database)
	clusterOperator := &stubClusterOperator{}
	agentSender := &stubAgentCommandSender{
		agents:               map[uint]string{101: "agent-node-a"},
		failTargetHealthOnce: true,
		failedInstallDir:     "/opt/seatunnel-2.3.12",
	}
	service := newExecutionService(t, repo, clusterOperator, agentSender)

	planID := mustCreateReadyPlan(t, service)
	task, err := service.ExecutePlan(context.Background(), planID, 7)
	if err != nil {
		t.Fatalf("ExecutePlan returned error: %v", err)
	}
	if task.Status != ExecutionStatusFailed {
		t.Fatalf("expected task status failed, got %s", task.Status)
	}
	if task.RollbackStatus != ExecutionStatusRollbackSucceeded {
		t.Fatalf("expected rollback status rollback_succeeded, got %s", task.RollbackStatus)
	}
	if task.FailureStep != StepCodeHealthCheck {
		t.Fatalf("expected failure step HEALTH_CHECK, got %s", task.FailureStep)
	}
	if !strings.Contains(task.FailureReason, "health check failed") {
		t.Fatalf("expected failure reason to contain health check failed, got %q", task.FailureReason)
	}
	if clusterOperator.stopCalls != 2 || clusterOperator.startCalls != 2 {
		t.Fatalf("expected upgrade + rollback to call stop/start twice, got stop=%d start=%d", clusterOperator.stopCalls, clusterOperator.startCalls)
	}
	if clusterOperator.proxyStopCalls < 2 {
		t.Fatalf("expected proxy stop during upgrade STOP_CLUSTER and rollback prepare, got proxyStopCalls=%d", clusterOperator.proxyStopCalls)
	}
	if clusterOperator.proxyRestartCalls < 2 {
		t.Fatalf("expected proxy restart during upgrade and rollback restart, got proxyRestartCalls=%d", clusterOperator.proxyRestartCalls)
	}
	if got := lastString(clusterOperator.clusterVersions); got != "2.3.11" {
		t.Fatalf("expected cluster version restored to source version, got %q", got)
	}
	if got := lastString(clusterOperator.nodeInstallDirs[11]); got != "/opt/seatunnel-2.3.11" {
		t.Fatalf("expected node install dir restored to source version, got %q", got)
	}
}

func TestNodeJavaHomePointer(t *testing.T) {
	t.Parallel()
	if got := nodeJavaHomePointer(NodeTarget{}, false); got != nil {
		t.Fatalf("legacy empty snapshot should not clear java_home, got %q", *got)
	}
	if got := nodeJavaHomePointer(NodeTarget{}, true); got != nil {
		t.Fatalf("legacy empty snapshot rollback should not clear java_home, got %q", *got)
	}
	target := NodeTarget{JavaHome: "/opt/jdk21", SourceJavaHome: stringPtr("/opt/jdk8")}
	if got := nodeJavaHomePointer(target, false); got == nil || *got != "/opt/jdk21" {
		t.Fatalf("switch pointer = %#v, want /opt/jdk21", got)
	}
	if got := nodeJavaHomePointer(target, true); got == nil || *got != "/opt/jdk8" {
		t.Fatalf("restore pointer = %#v, want /opt/jdk8", got)
	}
	auto := NodeTarget{SourceJavaHome: stringPtr("/opt/jdk8")}
	if got := nodeJavaHomePointer(auto, false); got == nil || *got != "" {
		t.Fatalf("explicit auto should write empty java_home, got %#v", got)
	}
	if got := nodeJavaHomePointer(auto, true); got == nil || *got != "/opt/jdk8" {
		t.Fatalf("auto rollback should restore source, got %#v", got)
	}
	legacy := NodeTarget{JavaHome: "/opt/jdk8"}
	if got := nodeJavaHomePointer(legacy, false); got == nil || *got != "/opt/jdk8" {
		t.Fatalf("legacy switch should keep java_home, got %#v", got)
	}
	if got := nodeJavaHomePointer(legacy, true); got == nil || *got != "/opt/jdk8" {
		t.Fatalf("legacy rollback must not clear source JDK, got %#v", got)
	}
	emptySource := NodeTarget{JavaHome: "/opt/jdk21", SourceJavaHome: stringPtr("")}
	if got := nodeJavaHomePointer(emptySource, false); got == nil || *got != "/opt/jdk21" {
		t.Fatalf("switch with empty source should persist target, got %#v", got)
	}
	if got := nodeJavaHomePointer(emptySource, true); got == nil || *got != "" {
		t.Fatalf("empty source must restore auto, not the target JDK, got %#v", got)
	}
}

func TestService_ExecutePlan_writesTargetJavaHomeAndRestoresOnRollback(t *testing.T) {
	database := openTestDB(t)
	repo := NewRepository(database)
	clusterOperator := &stubClusterOperator{}
	agentSender := &stubAgentCommandSender{
		agents:               map[uint]string{101: "agent-node-a"},
		javaVersion:          8,
		javaVersionByHome:    map[string]int{"/opt/jdk8": 8, "/opt/jdk21": 21},
		failTargetHealthOnce: true,
		failedInstallDir:     "/opt/seatunnel-2.3.12",
	}
	service := newExecutionService(t, repo, clusterOperator, agentSender)
	setNodeJavaHome(t, service, "/opt/jdk8")

	result, err := service.CreatePlanFromRequest(context.Background(), &CreatePlanRequest{
		PrecheckRequest: PrecheckRequest{
			ClusterID:     1,
			TargetVersion: "2.3.12",
			JavaHome:      "/opt/jdk21",
		},
	}, 7)
	if err != nil {
		t.Fatalf("CreatePlanFromRequest returned error: %v", err)
	}
	if result == nil || result.Plan == nil {
		t.Fatal("expected a ready plan")
	}
	target := result.Plan.Snapshot.NodeTargets[0]
	if target.JavaHome != "/opt/jdk21" {
		t.Fatalf("plan target java_home = %q, want /opt/jdk21", target.JavaHome)
	}
	if derefStringPtr(target.SourceJavaHome) != "/opt/jdk8" {
		t.Fatalf("plan source java_home = %q, want /opt/jdk8", derefStringPtr(target.SourceJavaHome))
	}

	task, err := service.ExecutePlan(context.Background(), result.Plan.ID, 7)
	if err != nil {
		t.Fatalf("ExecutePlan returned error: %v", err)
	}
	if task.Status != ExecutionStatusFailed {
		t.Fatalf("expected task status failed, got %s", task.Status)
	}
	if task.RollbackStatus != ExecutionStatusRollbackSucceeded {
		t.Fatalf("expected rollback status rollback_succeeded, got %s", task.RollbackStatus)
	}
	homes := clusterOperator.nodeJavaHomes[11]
	if len(homes) < 2 {
		t.Fatalf("expected switch then restore java_home writes, got %+v", homes)
	}
	if homes[0] != "/opt/jdk21" {
		t.Fatalf("switch should persist target JDK, got %+v", homes)
	}
	if lastString(homes) != "/opt/jdk8" {
		t.Fatalf("rollback should restore source JDK, got %+v", homes)
	}
	if len(task.NodeExecutions) != 1 || task.NodeExecutions[0].Status != ExecutionStatusRollbackSucceeded {
		t.Fatalf("expected node execution rollback_succeeded, got %+v", task.NodeExecutions)
	}
	if hasSubCommand(agentSender.commands, "restore_snapshot") {
		t.Fatalf("expected rollback to skip restore_snapshot when source dir stays intact, got %+v", agentSender.commands)
	}
	var rollbackVerifyStep *UpgradeTaskStep
	var failedClosureStep *UpgradeTaskStep
	for i := range task.Steps {
		step := &task.Steps[i]
		switch step.Code {
		case StepCodeRollbackVerify:
			rollbackVerifyStep = step
		case StepCodeFailed:
			failedClosureStep = step
		}
	}
	if rollbackVerifyStep == nil || rollbackVerifyStep.Status != ExecutionStatusSucceeded {
		t.Fatalf("expected rollback verify step succeeded, got %+v", rollbackVerifyStep)
	}
	if failedClosureStep == nil || failedClosureStep.Status != ExecutionStatusSucceeded {
		t.Fatalf("expected FAILED closure step succeeded, got %+v", failedClosureStep)
	}
	logs, total, err := service.ListStepLogs(context.Background(), &StepLogFilter{TaskID: task.ID, Page: 1, PageSize: 200})
	if err != nil {
		t.Fatalf("ListStepLogs returned error: %v", err)
	}
	if total == 0 {
		t.Fatalf("expected rollback logs to be persisted")
	}
	foundRollbackLog := false
	for _, logEntry := range logs {
		if logEntry.StepCode == StepCodeRollbackPrepare || logEntry.StepCode == StepCodeRollbackVerify {
			foundRollbackLog = true
			break
		}
	}
	if !foundRollbackLog {
		t.Fatalf("expected rollback logs to be present, got %+v", logs)
	}
}

func TestService_ExecutePlan_restoresEmptySourceJavaHomeOnRollback(t *testing.T) {
	database := openTestDB(t)
	repo := NewRepository(database)
	clusterOperator := &stubClusterOperator{}
	agentSender := &stubAgentCommandSender{
		agents:               map[uint]string{101: "agent-node-a"},
		javaVersion:          21,
		javaVersionByHome:    map[string]int{"/opt/jdk21": 21},
		failTargetHealthOnce: true,
		failedInstallDir:     "/opt/seatunnel-2.3.12",
	}
	service := newExecutionService(t, repo, clusterOperator, agentSender)
	setNodeJavaHome(t, service, "")

	result, err := service.CreatePlanFromRequest(context.Background(), &CreatePlanRequest{
		PrecheckRequest: PrecheckRequest{
			ClusterID:     1,
			TargetVersion: "2.3.12",
			NodeJavaHomes: map[uint]string{11: "/opt/jdk21"},
		},
	}, 7)
	if err != nil {
		t.Fatalf("CreatePlanFromRequest returned error: %v", err)
	}
	if result == nil || result.Plan == nil {
		t.Fatal("expected a ready plan")
	}
	target := result.Plan.Snapshot.NodeTargets[0]
	if target.SourceJavaHome == nil || *target.SourceJavaHome != "" {
		t.Fatalf("source java_home pointer = %#v, want non-nil empty", target.SourceJavaHome)
	}

	task, err := service.ExecutePlan(context.Background(), result.Plan.ID, 7)
	if err != nil {
		t.Fatalf("ExecutePlan returned error: %v", err)
	}
	if task.RollbackStatus != ExecutionStatusRollbackSucceeded {
		t.Fatalf("expected rollback status rollback_succeeded, got %s", task.RollbackStatus)
	}
	homes := clusterOperator.nodeJavaHomes[11]
	if len(homes) < 2 {
		t.Fatalf("expected switch then restore java_home writes, got %+v", homes)
	}
	if homes[0] != "/opt/jdk21" {
		t.Fatalf("switch should persist target JDK, got %+v", homes)
	}
	if lastString(homes) != "" {
		t.Fatalf("rollback must restore empty source JDK, got %+v", homes)
	}
}

func TestService_ExecutePlan_syncsPluginsManifestWhenPresent(t *testing.T) {
	database := openTestDB(t)
	repo := NewRepository(database)
	clusterOperator := &stubClusterOperator{}
	agentSender := &stubAgentCommandSender{agents: map[uint]string{101: "agent-node-a"}}
	service := newExecutionService(t, repo, clusterOperator, agentSender)

	plan, err := service.CreatePlan(context.Background(), UpgradePlanSnapshot{
		ClusterID:     1,
		SourceVersion: "2.3.11",
		TargetVersion: "2.3.12",
		GeneratedAt:   time.Now(),
		PackageManifest: PackageManifest{
			Version:   "2.3.12",
			FileName:  "apache-seatunnel-2.3.12-bin.tar.gz",
			LocalPath: "/tmp/apache-seatunnel-2.3.12-bin.tar.gz",
			Checksum:  "abc123",
			Source:    AssetSourceLocalPackage,
		},
		ConnectorManifest: ConnectorManifest{
			Version:         "2.3.12",
			ReplacementMode: "package_overlay",
			Connectors:      []ConnectorArtifact{},
			Libraries:       []LibraryArtifact{},
			PluginDeps: []PluginDependencyArtifact{{
				GroupID:      "org.example",
				ArtifactID:   "oracle-extra",
				Version:      "2.0.0",
				FileName:     "oracle-extra-2.0.0.jar",
				Source:       AssetSourceLocalPlugin,
				TargetDir:    "plugins/connector-jdbc",
				RelativePath: "connector-jdbc/oracle-extra-2.0.0.jar",
			}},
		},
		ConfigMergePlan: ConfigMergePlan{
			Ready:       true,
			Files:       []ConfigMergeFile{},
			GeneratedAt: time.Now(),
		},
		NodeTargets: []NodeTarget{{
			ClusterNodeID:    11,
			HostID:           101,
			HostName:         "node-a",
			HostIP:           "10.0.0.1",
			Role:             string(clusterapp.NodeRoleMasterWorker),
			Arch:             "amd64",
			SourceVersion:    "2.3.11",
			TargetVersion:    "2.3.12",
			SourceInstallDir: "/opt/seatunnel-2.3.11",
			TargetInstallDir: "/opt/seatunnel-2.3.12",
		}},
		Steps: DefaultExecutionSteps(),
	}, 7, PlanStatusReady, 0)
	if err != nil {
		t.Fatalf("CreatePlan returned error: %v", err)
	}

	task, err := service.ExecutePlan(context.Background(), plan.ID, 7)
	if err != nil {
		t.Fatalf("ExecutePlan returned error: %v", err)
	}
	if task.Status != ExecutionStatusSucceeded {
		t.Fatalf("expected task status succeeded, got %s", task.Status)
	}
	if !hasSubCommand(agentSender.commands, "sync_plugins_manifest") {
		t.Fatalf("expected sync_plugins_manifest command, got %+v", agentSender.commands)
	}
}

func TestService_ExecutePlan_transfersPluginWithConnectorProfileKeys(t *testing.T) {
	database := openTestDB(t)
	repo := NewRepository(database)
	clusterOperator := &stubClusterOperator{}
	agentSender := &stubAgentCommandSender{
		agents: map[uint]string{101: "agent-node-a"},
	}
	service := newExecutionService(t, repo, clusterOperator, agentSender)
	pluginProvider := &stubPluginProvider{
		installed: []pluginapp.InstalledPlugin{{
			ClusterID:  1,
			PluginName: "jdbc",
			Version:    "2.3.11",
		}},
		local: []pluginapp.LocalPlugin{{
			Name:       "jdbc",
			ArtifactID: "connector-jdbc",
			Version:    "2.3.12",
		}},
	}
	service.SetPluginProvider(pluginProvider)

	plan, err := service.CreatePlan(context.Background(), UpgradePlanSnapshot{
		ClusterID:      1,
		DeploymentMode: string(clusterapp.DeploymentModeHybrid),
		SourceVersion:  "2.3.11",
		TargetVersion:  "2.3.12",
		PackageManifest: PackageManifest{
			Version:   "2.3.12",
			FileName:  "apache-seatunnel-2.3.12-bin.tar.gz",
			LocalPath: "/tmp/apache-seatunnel-2.3.12-bin.tar.gz",
			Checksum:  "abc123456",
			Arch:      "amd64",
			SizeBytes: 4096,
			Source:    AssetSourceLocalPackage,
		},
		ConnectorManifest: ConnectorManifest{
			Version:         "2.3.12",
			ReplacementMode: "package_overlay",
			Connectors: []ConnectorArtifact{{
				PluginName:  "jdbc",
				ArtifactID:  "connector-jdbc",
				Version:     "2.3.12",
				ProfileKeys: []string{"mysql", "postgresql"},
				Category:    "connector",
				FileName:    "connector-jdbc-2.3.12.jar",
				Source:      AssetSourceLocalPlugin,
				Required:    true,
			}},
			Libraries:  []LibraryArtifact{},
			PluginDeps: []PluginDependencyArtifact{},
		},
		ConfigMergePlan: ConfigMergePlan{
			Ready:       true,
			Files:       []ConfigMergeFile{},
			GeneratedAt: time.Now(),
		},
		NodeTargets: []NodeTarget{{
			ClusterNodeID:    11,
			HostID:           101,
			HostName:         "node-a",
			HostIP:           "10.0.0.1",
			Role:             string(clusterapp.NodeRoleMasterWorker),
			Arch:             "amd64",
			SourceVersion:    "2.3.11",
			TargetVersion:    "2.3.12",
			SourceInstallDir: "/opt/seatunnel-2.3.11",
			TargetInstallDir: "/opt/seatunnel-2.3.12",
		}},
		Steps: DefaultExecutionSteps(),
	}, 7, PlanStatusReady, 0)
	if err != nil {
		t.Fatalf("CreatePlan returned error: %v", err)
	}

	task, err := service.ExecutePlan(context.Background(), plan.ID, 7)
	if err != nil {
		t.Fatalf("ExecutePlan returned error: %v", err)
	}
	if task.Status != ExecutionStatusSucceeded {
		t.Fatalf("expected task status succeeded, got %s", task.Status)
	}
	if len(pluginProvider.transferred) != 1 {
		t.Fatalf("expected 1 transferred plugin call, got %d", len(pluginProvider.transferred))
	}
	call := pluginProvider.transferred[0]
	if call.PluginName != "jdbc" || call.Version != "2.3.12" {
		t.Fatalf("unexpected transferred call: %+v", call)
	}
	if !reflect.DeepEqual(call.ProfileKeys, []string{"mysql", "postgresql"}) {
		t.Fatalf("expected transferred profile keys [mysql postgresql], got %+v", call.ProfileKeys)
	}
}

func TestService_ExecutePlan_smokeTestWarningDoesNotBlock(t *testing.T) {
	database := openTestDB(t)
	repo := NewRepository(database)
	clusterOperator := &stubClusterOperator{}
	agentSender := &stubAgentCommandSender{
		agents:            map[uint]string{101: "agent-node-a"},
		failSmokeTestOnce: true,
	}
	service := newExecutionService(t, repo, clusterOperator, agentSender)

	planID := mustCreateReadyPlan(t, service)
	task, err := service.ExecutePlan(context.Background(), planID, 7)
	if err != nil {
		t.Fatalf("ExecutePlan returned error: %v", err)
	}
	if task.Status != ExecutionStatusSucceeded {
		t.Fatalf("expected task status succeeded, got %s", task.Status)
	}
	if task.RollbackStatus != ExecutionStatusPending {
		t.Fatalf("expected rollback status pending, got %s", task.RollbackStatus)
	}

	var smokeStep *UpgradeTaskStep
	for i := range task.Steps {
		if task.Steps[i].Code == StepCodeSmokeTest {
			smokeStep = &task.Steps[i]
			break
		}
	}
	if smokeStep == nil {
		t.Fatal("expected smoke test step to exist")
	}
	if smokeStep.Status != ExecutionStatusSucceeded {
		t.Fatalf("expected smoke step succeeded, got %s", smokeStep.Status)
	}
	if !strings.Contains(smokeStep.Message, "告警") {
		t.Fatalf("expected smoke step message to mention warning, got %q", smokeStep.Message)
	}
	if smokeStep.RetryCount != 0 {
		t.Fatalf("expected permanent failure not to retry, got retry count %d", smokeStep.RetryCount)
	}
	if got := countSubCommand(agentSender.commands, "run_smoke_test_template"); got != 1 {
		t.Fatalf("expected one smoke test attempt for permanent failure, got %d", got)
	}

	logs, total, err := service.ListStepLogs(context.Background(), &StepLogFilter{TaskID: task.ID, StepCode: StepCodeSmokeTest, Page: 1, PageSize: 200})
	if err != nil {
		t.Fatalf("ListStepLogs returned error: %v", err)
	}
	if total == 0 {
		t.Fatal("expected smoke test logs to be persisted")
	}
	foundWarn := false
	for _, logEntry := range logs {
		if logEntry.Level == LogLevelWarn && strings.Contains(logEntry.Message, "告警") {
			foundWarn = true
			break
		}
	}
	if !foundWarn {
		t.Fatalf("expected smoke test warning log, got %+v", logs)
	}
}

func TestService_ExecutePlan_smokeTestRetriesWhenClusterIsNotReady(t *testing.T) {
	database := openTestDB(t)
	repo := NewRepository(database)
	clusterOperator := &stubClusterOperator{}
	agentSender := &stubAgentCommandSender{
		agents:            map[uint]string{101: "agent-node-a"},
		smokeTestFailures: []string{"Unable to connect to any cluster"},
	}
	service := newExecutionService(t, repo, clusterOperator, agentSender)
	service.smokeRetryDelays = []time.Duration{0, 0}
	waitCalls := 0
	service.waitForRetry = func(ctx context.Context, delay time.Duration) error {
		waitCalls++
		return nil
	}

	planID := mustCreateReadyPlan(t, service)
	task, err := service.ExecutePlan(context.Background(), planID, 7)
	if err != nil {
		t.Fatalf("ExecutePlan returned error: %v", err)
	}
	if task.Status != ExecutionStatusSucceeded {
		t.Fatalf("expected task status succeeded, got %s", task.Status)
	}

	smokeStep := findTaskStep(task.Steps, StepCodeSmokeTest)
	if smokeStep == nil {
		t.Fatal("expected smoke test step to exist")
	}
	if smokeStep.RetryCount != 1 {
		t.Fatalf("expected one retry, got %d", smokeStep.RetryCount)
	}
	if !strings.Contains(smokeStep.Message, "第 2 次尝试通过") {
		t.Fatalf("expected second-attempt success message, got %q", smokeStep.Message)
	}
	if got := countSubCommand(agentSender.commands, "run_smoke_test_template"); got != 2 {
		t.Fatalf("expected two smoke test attempts, got %d", got)
	}
	if waitCalls != 1 {
		t.Fatalf("expected one retry wait, got %d", waitCalls)
	}

	logs, _, err := service.ListStepLogs(context.Background(), &StepLogFilter{TaskID: task.ID, StepCode: StepCodeSmokeTest, Page: 1, PageSize: 200})
	if err != nil {
		t.Fatalf("ListStepLogs returned error: %v", err)
	}
	foundRetry := false
	for _, logEntry := range logs {
		if logEntry.EventType == LogEventTypeProgress && strings.Contains(logEntry.Message, "集群尚未就绪") {
			foundRetry = true
			if logEntry.Metadata["retryable"] != true {
				t.Fatalf("expected retryable metadata, got %+v", logEntry.Metadata)
			}
			break
		}
	}
	if !foundRetry {
		t.Fatalf("expected retry progress log, got %+v", logs)
	}
}

func TestService_ExecutePlan_javaProxyRestartWarnDoesNotBlock(t *testing.T) {
	database := openTestDB(t)
	repo := NewRepository(database)
	clusterOperator := &stubClusterOperator{
		proxyRestartErr: fmt.Errorf("stx-java-proxy jar missing for epoch v2"),
	}
	agentSender := &stubAgentCommandSender{agents: map[uint]string{101: "agent-node-a"}}
	service := newExecutionService(t, repo, clusterOperator, agentSender)

	planID := mustCreateReadyPlan(t, service)
	task, err := service.ExecutePlan(context.Background(), planID, 7)
	if err != nil {
		t.Fatalf("ExecutePlan returned error: %v", err)
	}
	if task.Status != ExecutionStatusSucceeded {
		t.Fatalf("expected task status succeeded despite proxy restart warning, got %s", task.Status)
	}

	proxyStep := findTaskStep(task.Steps, StepCodeRestartJavaProxy)
	if proxyStep == nil {
		t.Fatal("expected RESTART_JAVA_PROXY step to exist")
	}
	if proxyStep.Status != ExecutionStatusSucceeded {
		t.Fatalf("expected RESTART_JAVA_PROXY to succeed with warning, got %s", proxyStep.Status)
	}
	if clusterOperator.proxyRestartCalls < 1 {
		t.Fatalf("expected proxy restart to be attempted, got %d", clusterOperator.proxyRestartCalls)
	}

	logs, _, err := service.ListStepLogs(context.Background(), &StepLogFilter{
		TaskID:   task.ID,
		StepCode: StepCodeRestartJavaProxy,
		Page:     1,
		PageSize: 50,
	})
	if err != nil {
		t.Fatalf("ListStepLogs returned error: %v", err)
	}
	foundWarn := false
	for _, logEntry := range logs {
		if logEntry.Level == LogLevelWarn && strings.Contains(logEntry.Message, "best-effort") {
			foundWarn = true
			break
		}
	}
	if !foundWarn {
		t.Fatalf("expected best-effort proxy restart warning log, got %+v", logs)
	}
}

func TestService_ExecutePlan_smokeTestStopsAfterMaximumRetries(t *testing.T) {
	database := openTestDB(t)
	repo := NewRepository(database)
	clusterOperator := &stubClusterOperator{}
	agentSender := &stubAgentCommandSender{
		agents: map[uint]string{101: "agent-node-a"},
		smokeTestFailures: []string{
			"Unable to connect to any cluster",
			"connection refused",
			"cluster is not ready",
		},
	}
	service := newExecutionService(t, repo, clusterOperator, agentSender)
	service.smokeRetryDelays = []time.Duration{0, 0}
	waitCalls := 0
	service.waitForRetry = func(ctx context.Context, delay time.Duration) error {
		waitCalls++
		return nil
	}

	planID := mustCreateReadyPlan(t, service)
	task, err := service.ExecutePlan(context.Background(), planID, 7)
	if err != nil {
		t.Fatalf("ExecutePlan returned error: %v", err)
	}
	if task.Status != ExecutionStatusSucceeded {
		t.Fatalf("expected task status succeeded despite smoke warning, got %s", task.Status)
	}

	smokeStep := findTaskStep(task.Steps, StepCodeSmokeTest)
	if smokeStep == nil {
		t.Fatal("expected smoke test step to exist")
	}
	if smokeStep.RetryCount != 2 {
		t.Fatalf("expected two retries, got %d", smokeStep.RetryCount)
	}
	if !strings.Contains(smokeStep.Message, "告警") {
		t.Fatalf("expected warning message after retries, got %q", smokeStep.Message)
	}
	if got := countSubCommand(agentSender.commands, "run_smoke_test_template"); got != 3 {
		t.Fatalf("expected three smoke test attempts, got %d", got)
	}
	if waitCalls != 2 {
		t.Fatalf("expected two retry waits, got %d", waitCalls)
	}
}

func TestService_SubscribeTaskEvents_receivesExecutionUpdates(t *testing.T) {
	database := openTestDB(t)
	repo := NewRepository(database)
	clusterOperator := &stubClusterOperator{}
	agentSender := &stubAgentCommandSender{agents: map[uint]string{101: "agent-node-a"}}
	service := newExecutionService(t, repo, clusterOperator, agentSender)

	planID := mustCreateReadyPlan(t, service)
	task, err := service.prepareExecutionTask(context.Background(), planID, 9)
	if err != nil {
		t.Fatalf("prepareExecutionTask returned error: %v", err)
	}

	events, cancel := service.SubscribeTaskEvents(task.ID)
	defer cancel()

	done := make(chan error, 1)
	go func() {
		_, runErr := service.executeTask(context.Background(), task.ID)
		done <- runErr
	}()

	seenTaskUpdate := false
	seenStepUpdate := false
	seenNodeUpdate := false
	seenLogUpdate := false
	deadline := time.After(3 * time.Second)
	for !(seenTaskUpdate && seenStepUpdate && seenNodeUpdate && seenLogUpdate) {
		select {
		case event := <-events:
			switch event.EventType {
			case TaskEventTypeTaskUpdated:
				seenTaskUpdate = true
			case TaskEventTypeStepUpdated:
				seenStepUpdate = true
			case TaskEventTypeNodeUpdated:
				seenNodeUpdate = true
			case TaskEventTypeLogAppended:
				seenLogUpdate = true
			}
		case err := <-done:
			if err != nil {
				t.Fatalf("executeTask returned error: %v", err)
			}
		case <-deadline:
			t.Fatalf("timed out waiting for task events: task=%t step=%t node=%t log=%t", seenTaskUpdate, seenStepUpdate, seenNodeUpdate, seenLogUpdate)
		}
	}
}

type stubConfigStoreSyncer struct {
	calls     int
	clusterID uint
	items     []appconfig.UpgradeConfigSyncItem
	comment   string
	userID    uint
	err       error
}

func (s *stubConfigStoreSyncer) SyncUpgradedClusterConfigs(ctx context.Context, clusterID uint, items []appconfig.UpgradeConfigSyncItem, comment string, userID uint) error {
	s.calls++
	s.clusterID = clusterID
	s.items = items
	s.comment = comment
	s.userID = userID
	return s.err
}

func newExecutionService(t *testing.T, repo *Repository, clusterOperator *stubClusterOperator, agentSender *stubAgentCommandSender) *Service {
	t.Helper()
	service := newPlanningService(t, repo)
	packagePath := createTestPackage(t, map[string]string{
		"config/seatunnel.yaml": "seatunnel: default",
	})
	service.SetPackageProvider(&stubPackageProvider{info: &installerapp.PackageInfo{
		Version:   "2.3.12",
		FileName:  "apache-seatunnel-2.3.12-bin.tar.gz",
		IsLocal:   true,
		LocalPath: packagePath,
		FileSize:  4096,
		Checksum:  "abc123",
	}})
	service.SetClusterOperator(clusterOperator)
	service.SetPackageTransferer(&stubPackageTransferer{})
	service.SetAgentCommandSender(agentSender)
	service.SetRuntimeHealthWait(20*time.Millisecond, time.Millisecond)
	return service
}

func mustCreateReadyPlan(t *testing.T, service *Service) uint {
	t.Helper()
	result, err := service.CreatePlanFromRequest(context.Background(), &CreatePlanRequest{
		PrecheckRequest: PrecheckRequest{
			ClusterID:     1,
			TargetVersion: "2.3.12",
		},
	}, 7)
	if err != nil {
		t.Fatalf("CreatePlanFromRequest returned error: %v", err)
	}
	if result == nil || result.Plan == nil {
		t.Fatalf("expected ready plan to be created")
	}
	return result.Plan.ID
}

func derefString(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func lastString(values []string) string {
	if len(values) == 0 {
		return ""
	}
	return values[len(values)-1]
}

func hasSubCommand(commands []agentCommandRecord, subCommand string) bool {
	for _, command := range commands {
		if command.params["sub_command"] == subCommand {
			return true
		}
	}
	return false
}

func countSubCommand(commands []agentCommandRecord, subCommand string) int {
	count := 0
	for _, command := range commands {
		if command.params["sub_command"] == subCommand {
			count++
		}
	}
	return count
}

func findTaskStep(steps []UpgradeTaskStep, code StepCode) *UpgradeTaskStep {
	for i := range steps {
		if steps[i].Code == code {
			return &steps[i]
		}
	}
	return nil
}

func copiedHostID(agentID string, agents map[uint]string) uint {
	for hostID, currentAgentID := range agents {
		if currentAgentID == agentID {
			return hostID
		}
	}
	return 0
}

// TestService_ExecutePlan_rollbackFailingAtFirstStepFinalizesNodes 回滚在第一步（停集群）失败时，
// 节点不能停留在 rollback_running，必须收敛为 rollback_failed。
// TestService_ExecutePlan_rollbackFailingAtFirstStepFinalizesNodes: when rollback fails at its first step
// (stopping the cluster) nodes must not stay rollback_running and must end as rollback_failed.
func TestService_ExecutePlan_rollbackFailingAtFirstStepFinalizesNodes(t *testing.T) {
	database := openTestDB(t)
	repo := NewRepository(database)
	clusterOperator := &stubClusterOperator{stopErrOnCall: 2}
	agentSender := &stubAgentCommandSender{
		agents:               map[uint]string{101: "agent-node-a"},
		failTargetHealthOnce: true,
		failedInstallDir:     "/opt/seatunnel-2.3.12",
	}
	service := newExecutionService(t, repo, clusterOperator, agentSender)

	planID := mustCreateReadyPlan(t, service)
	task, err := service.ExecutePlan(context.Background(), planID, 7)
	if err != nil {
		t.Fatalf("ExecutePlan returned error: %v", err)
	}
	if task.Status != ExecutionStatusFailed || task.RollbackStatus != ExecutionStatusRollbackFailed {
		t.Fatalf("expected failed/rollback_failed, got %s/%s", task.Status, task.RollbackStatus)
	}
	if len(task.NodeExecutions) == 0 {
		t.Fatal("expected node executions")
	}
	for _, node := range task.NodeExecutions {
		if node.Status != ExecutionStatusRollbackFailed {
			t.Fatalf("node %d stuck at %s, want rollback_failed (%+v)", node.ID, node.Status, node)
		}
		if node.CompletedAt == nil || node.Error == "" {
			t.Fatalf("node %d must carry completion time and error, got %+v", node.ID, node)
		}
	}
	// 重新从库中读取，确认持久化状态也已收敛 / reload from the DB to confirm the persisted state converged too
	reloaded, err := service.GetTaskDetail(context.Background(), task.ID)
	if err != nil {
		t.Fatalf("GetTaskDetail: %v", err)
	}
	for _, node := range reloaded.NodeExecutions {
		if node.Status != ExecutionStatusRollbackFailed {
			t.Fatalf("persisted node %d stuck at %s", node.ID, node.Status)
		}
	}
	prepare := findTaskStep(reloaded.Steps, StepCodeRollbackPrepare)
	if prepare == nil || prepare.Status != ExecutionStatusFailed {
		t.Fatalf("expected rollback prepare step failed, got %+v", prepare)
	}
	for _, code := range []StepCode{StepCodeRollbackRestore, StepCodeRollbackRestart, StepCodeRollbackVerify} {
		step := findTaskStep(reloaded.Steps, code)
		if step != nil && step.Status == ExecutionStatusRunning {
			t.Fatalf("rollback step %s left running", code)
		}
	}
}

// TestService_ExecutePlan_rollbackFailedNeverPersistedBeforeNodesSettle 回滚首步失败且部分节点未回报时，
// 任务以 rollback_failed 落库的那一刻，节点必须已经是终态（不能是 rollback_running）。
// TestService_ExecutePlan_rollbackFailedNeverPersistedBeforeNodesSettle: when the first rollback step fails and
// some nodes never report, by the time the task is persisted as rollback_failed every node must already be terminal.
func TestService_ExecutePlan_rollbackFailedNeverPersistedBeforeNodesSettle(t *testing.T) {
	database := openTestDB(t)
	repo := NewRepository(database)
	clusterOperator := &stubClusterOperator{stopUnreportedFailOnCall: 2}
	agentSender := &stubAgentCommandSender{
		agents:               map[uint]string{101: "agent-node-a"},
		failTargetHealthOnce: true,
		failedInstallDir:     "/opt/seatunnel-2.3.12",
	}
	service := newExecutionService(t, repo, clusterOperator, agentSender)
	planID := mustCreateReadyPlan(t, service)

	var violations []string
	callbackName := "test:rollback_failed_node_snapshot"
	if err := database.Callback().Update().Before("gorm:update").Register(callbackName, func(tx *gorm.DB) {
		task, ok := tx.Statement.Dest.(*UpgradeTask)
		if !ok || task.RollbackStatus != ExecutionStatusRollbackFailed {
			return
		}
		var nodes []UpgradeNodeExecution
		if err := tx.Session(&gorm.Session{NewDB: true}).Where("task_id = ?", task.ID).Find(&nodes).Error; err != nil {
			violations = append(violations, "query nodes: "+err.Error())
			return
		}
		for _, node := range nodes {
			if node.Status == ExecutionStatusRollbackRunning || node.Status == ExecutionStatusRunning {
				violations = append(violations, fmt.Sprintf("node %d persisted as %s while task is rollback_failed", node.ID, node.Status))
			}
		}
	}); err != nil {
		t.Fatalf("register callback: %v", err)
	}
	t.Cleanup(func() { _ = database.Callback().Update().Remove(callbackName) })

	task, err := service.ExecutePlan(context.Background(), planID, 7)
	if err != nil {
		t.Fatalf("ExecutePlan returned error: %v", err)
	}
	if task.Status != ExecutionStatusFailed || task.RollbackStatus != ExecutionStatusRollbackFailed {
		t.Fatalf("expected failed/rollback_failed, got %s/%s", task.Status, task.RollbackStatus)
	}
	if len(violations) > 0 {
		t.Fatalf("task reached rollback_failed before nodes settled: %v", violations)
	}
	for _, node := range task.NodeExecutions {
		if node.Status != ExecutionStatusRollbackFailed || node.CompletedAt == nil {
			t.Fatalf("node %d not finalized: %+v", node.ID, node)
		}
		if !strings.Contains(node.Error, "stop aborted") {
			t.Fatalf("node %d should keep the specific stop error, got %q", node.ID, node.Error)
		}
	}
}

func TestService_ExecuteMergeConfigStep_routesVariantContentPerHost(t *testing.T) {
	database := openTestDB(t)
	repo := NewRepository(database)
	agentSender := &stubAgentCommandSender{agents: map[uint]string{
		101: "agent-node-a",
		102: "agent-node-b",
	}}
	service := NewService(repo)
	service.SetAgentCommandSender(agentSender)

	plan := UpgradePlanSnapshot{
		DeploymentMode: string(clusterapp.DeploymentModeHybrid),
		NodeTargets: []NodeTarget{
			{
				ClusterNodeID:    11,
				HostID:           101,
				HostName:         "node-a",
				HostIP:           "10.0.0.1",
				Role:             string(clusterapp.NodeRoleMasterWorker),
				TargetInstallDir: "/opt/seatunnel-2.3.12",
			},
			{
				ClusterNodeID:    12,
				HostID:           102,
				HostName:         "node-b",
				HostIP:           "10.0.0.2",
				Role:             string(clusterapp.NodeRoleMasterWorker),
				TargetInstallDir: "/opt/seatunnel-2.3.12",
			},
		},
		ConfigMergePlan: ConfigMergePlan{
			Ready: true,
			Files: []ConfigMergeFile{
				{
					ConfigType:    string(appconfig.ConfigTypeJVMOptions),
					TargetPath:    "config/jvm_options",
					VariantKey:    "default",
					HostIDs:       []uint{101},
					HostNames:     []string{"node-a"},
					IsDefault:     true,
					MergedContent: "-Xmx16g",
					Resolved:      true,
					Conflicts:     []ConfigConflict{},
				},
				{
					ConfigType:    string(appconfig.ConfigTypeJVMOptions),
					TargetPath:    "config/jvm_options",
					VariantKey:    "variant-2",
					HostIDs:       []uint{102},
					HostNames:     []string{"node-b"},
					MergedContent: "-Xmx32g",
					Resolved:      true,
					Conflicts:     []ConfigConflict{},
				},
			},
		},
	}
	step := &UpgradeTaskStep{Code: StepCodeMergeConfig}
	if err := service.executeMergeConfigStep(context.Background(), &UpgradeTask{ID: 1}, step, plan, map[string]*UpgradeNodeExecution{}); err != nil {
		t.Fatalf("executeMergeConfigStep returned error: %v", err)
	}

	applied := make(map[string]string)
	for _, command := range agentSender.commands {
		if command.params["sub_command"] != "apply_merged_config" {
			continue
		}
		if command.params["config_type"] != string(appconfig.ConfigTypeJVMOptions) {
			continue
		}
		applied[command.agentID] = command.params["content"]
	}
	if applied["agent-node-a"] != "-Xmx16g" {
		t.Fatalf("expected host 101 to receive its variant content, got %q", applied["agent-node-a"])
	}
	if applied["agent-node-b"] != "-Xmx32g" {
		t.Fatalf("expected host 102 to receive its variant content, got %q", applied["agent-node-b"])
	}
}

func mustCreateExecutablePlanWithConfigFiles(t *testing.T, service *Service, files []ConfigMergeFile, nodeTargets []NodeTarget) uint {
	t.Helper()
	plan, err := service.CreatePlan(context.Background(), UpgradePlanSnapshot{
		ClusterID:      1,
		DeploymentMode: string(clusterapp.DeploymentModeHybrid),
		SourceVersion:  "2.3.11",
		TargetVersion:  "2.3.12",
		GeneratedAt:    time.Now(),
		PackageManifest: PackageManifest{
			Version:   "2.3.12",
			FileName:  "apache-seatunnel-2.3.12-bin.tar.gz",
			LocalPath: "/tmp/apache-seatunnel-2.3.12-bin.tar.gz",
			Checksum:  "abc123",
			Source:    AssetSourceLocalPackage,
		},
		ConnectorManifest: ConnectorManifest{
			Version:    "2.3.12",
			Connectors: []ConnectorArtifact{},
			Libraries:  []LibraryArtifact{},
		},
		ConfigMergePlan: ConfigMergePlan{
			Ready:       true,
			Files:       files,
			GeneratedAt: time.Now(),
		},
		NodeTargets: nodeTargets,
		Steps:       DefaultExecutionSteps(),
	}, 7, PlanStatusReady, 0)
	if err != nil {
		t.Fatalf("CreatePlan returned error: %v", err)
	}
	return plan.ID
}

func singleNodeTargetFixture() []NodeTarget {
	return []NodeTarget{{
		ClusterNodeID:    11,
		HostID:           101,
		HostName:         "node-a",
		HostIP:           "10.0.0.1",
		Role:             string(clusterapp.NodeRoleMasterWorker),
		Arch:             "amd64",
		HazelcastPort:    5801,
		WorkerPort:       5802,
		SourceVersion:    "2.3.11",
		TargetVersion:    "2.3.12",
		SourceInstallDir: "/opt/seatunnel-2.3.11",
		TargetInstallDir: "/opt/seatunnel-2.3.12",
	}}
}

func findSyncItem(items []appconfig.UpgradeConfigSyncItem, configType appconfig.ConfigType) *appconfig.UpgradeConfigSyncItem {
	for i := range items {
		if items[i].ConfigType == configType {
			return &items[i]
		}
	}
	return nil
}

func TestService_ExecutePlan_syncsMergedConfigsToStore(t *testing.T) {
	database := openTestDB(t)
	repo := NewRepository(database)
	clusterOperator := &stubClusterOperator{}
	agentSender := &stubAgentCommandSender{agents: map[uint]string{101: "agent-node-a"}}
	service := newExecutionService(t, repo, clusterOperator, agentSender)
	syncer := &stubConfigStoreSyncer{}
	service.SetConfigStoreSyncer(syncer)

	hazelcastMerged := "hazelcast:\n  cluster-name: stx\n"
	planID := mustCreateExecutablePlanWithConfigFiles(t, service, []ConfigMergeFile{
		{
			ConfigType:    string(appconfig.ConfigTypeSeatunnel),
			TargetPath:    "config/seatunnel.yaml",
			MergedContent: "seatunnel: upgraded",
			Resolved:      true,
			Conflicts:     []ConfigConflict{},
		},
		{
			ConfigType:    string(appconfig.ConfigTypeHazelcast),
			TargetPath:    "config/hazelcast.yaml",
			MergedContent: hazelcastMerged,
			Resolved:      true,
			Conflicts:     []ConfigConflict{},
		},
		{
			ConfigType:    string(appconfig.ConfigTypeJVMOptions),
			TargetPath:    "config/jvm_options",
			VariantKey:    "default",
			HostIDs:       []uint{101},
			HostNames:     []string{"node-a"},
			IsDefault:     true,
			MergedContent: "-Xmx16g",
			Resolved:      true,
			Conflicts:     []ConfigConflict{},
		},
	}, singleNodeTargetFixture())

	task, err := service.ExecutePlan(context.Background(), planID, 7)
	if err != nil {
		t.Fatalf("ExecutePlan returned error: %v", err)
	}
	if task.Status != ExecutionStatusSucceeded {
		t.Fatalf("expected task status succeeded, got %s", task.Status)
	}
	if syncer.calls != 1 {
		t.Fatalf("expected SyncUpgradedClusterConfigs to be called once, got %d", syncer.calls)
	}
	if syncer.clusterID != 1 {
		t.Fatalf("expected sync for cluster 1, got %d", syncer.clusterID)
	}
	if syncer.userID != 7 {
		t.Fatalf("expected sync user id 7, got %d", syncer.userID)
	}
	if strings.TrimSpace(syncer.comment) == "" {
		t.Fatal("expected a non-empty sync comment")
	}
	if len(syncer.items) != 3 {
		t.Fatalf("expected 3 sync items, got %+v", syncer.items)
	}

	seatunnelItem := findSyncItem(syncer.items, appconfig.ConfigTypeSeatunnel)
	if seatunnelItem == nil || !seatunnelItem.HasTemplate || seatunnelItem.TemplateContent != "seatunnel: upgraded" {
		t.Fatalf("unexpected seatunnel sync item: %+v", seatunnelItem)
	}
	if seatunnelItem.NodeContents[101] != "seatunnel: upgraded" {
		t.Fatalf("expected seatunnel node content for host 101, got %+v", seatunnelItem.NodeContents)
	}

	jvmItem := findSyncItem(syncer.items, appconfig.ConfigTypeJVMOptions)
	if jvmItem == nil || jvmItem.TemplateContent != "-Xmx16g" {
		t.Fatalf("expected default variant content to become the template, got %+v", jvmItem)
	}
	if jvmItem.NodeContents[101] != "-Xmx16g" {
		t.Fatalf("expected variant content for host 101, got %+v", jvmItem.NodeContents)
	}

	hazelcastItem := findSyncItem(syncer.items, appconfig.ConfigTypeHazelcast)
	if hazelcastItem == nil || hazelcastItem.TemplateContent != hazelcastMerged {
		t.Fatalf("expected hazelcast template to keep merged content, got %+v", hazelcastItem)
	}
	nodeContent := hazelcastItem.NodeContents[101]
	if !strings.Contains(nodeContent, "10.0.0.1:5801") {
		t.Fatalf("expected hazelcast node content to carry derived endpoint, got %q", nodeContent)
	}
	if !strings.Contains(nodeContent, "port: 5801") {
		t.Fatalf("expected hazelcast node content to carry derived port, got %q", nodeContent)
	}

	logs, _, err := service.ListStepLogs(context.Background(), &StepLogFilter{
		TaskID:   task.ID,
		StepCode: StepCodeComplete,
		Page:     1,
		PageSize: 50,
	})
	if err != nil {
		t.Fatalf("ListStepLogs returned error: %v", err)
	}
	foundInfo := false
	for _, logEntry := range logs {
		if logEntry.Level == LogLevelInfo && strings.Contains(logEntry.Message, "回写") {
			foundInfo = true
			break
		}
	}
	if !foundInfo {
		t.Fatalf("expected config store sync info log at COMPLETE, got %+v", logs)
	}
}

func TestService_ExecutePlan_rollbackDoesNotSyncConfigStore(t *testing.T) {
	database := openTestDB(t)
	repo := NewRepository(database)
	clusterOperator := &stubClusterOperator{}
	agentSender := &stubAgentCommandSender{
		agents:               map[uint]string{101: "agent-node-a"},
		failTargetHealthOnce: true,
		failedInstallDir:     "/opt/seatunnel-2.3.12",
	}
	service := newExecutionService(t, repo, clusterOperator, agentSender)
	syncer := &stubConfigStoreSyncer{}
	service.SetConfigStoreSyncer(syncer)

	planID := mustCreateExecutablePlanWithConfigFiles(t, service, []ConfigMergeFile{
		{
			ConfigType:    string(appconfig.ConfigTypeSeatunnel),
			TargetPath:    "config/seatunnel.yaml",
			MergedContent: "seatunnel: upgraded",
			Resolved:      true,
			Conflicts:     []ConfigConflict{},
		},
	}, singleNodeTargetFixture())

	task, err := service.ExecutePlan(context.Background(), planID, 7)
	if err != nil {
		t.Fatalf("ExecutePlan returned error: %v", err)
	}
	if task.Status != ExecutionStatusFailed {
		t.Fatalf("expected task status failed, got %s", task.Status)
	}
	if task.RollbackStatus != ExecutionStatusRollbackSucceeded {
		t.Fatalf("expected rollback status rollback_succeeded, got %s", task.RollbackStatus)
	}
	if syncer.calls != 0 {
		t.Fatalf("expected no config store sync on rollback, got %d calls", syncer.calls)
	}
}

func TestService_ExecutePlan_configStoreSyncFailureWarnsButSucceeds(t *testing.T) {
	database := openTestDB(t)
	repo := NewRepository(database)
	clusterOperator := &stubClusterOperator{}
	agentSender := &stubAgentCommandSender{agents: map[uint]string{101: "agent-node-a"}}
	service := newExecutionService(t, repo, clusterOperator, agentSender)
	syncer := &stubConfigStoreSyncer{err: fmt.Errorf("config store is unavailable")}
	service.SetConfigStoreSyncer(syncer)

	planID := mustCreateExecutablePlanWithConfigFiles(t, service, []ConfigMergeFile{
		{
			ConfigType:    string(appconfig.ConfigTypeSeatunnel),
			TargetPath:    "config/seatunnel.yaml",
			MergedContent: "seatunnel: upgraded",
			Resolved:      true,
			Conflicts:     []ConfigConflict{},
		},
	}, singleNodeTargetFixture())

	task, err := service.ExecutePlan(context.Background(), planID, 7)
	if err != nil {
		t.Fatalf("ExecutePlan returned error: %v", err)
	}
	if task.Status != ExecutionStatusSucceeded {
		t.Fatalf("expected task status succeeded despite sync failure, got %s", task.Status)
	}
	if task.RollbackStatus != ExecutionStatusPending {
		t.Fatalf("expected no rollback on sync failure, got %s", task.RollbackStatus)
	}
	if syncer.calls != 1 {
		t.Fatalf("expected SyncUpgradedClusterConfigs to be attempted once, got %d", syncer.calls)
	}
	completeStep := findTaskStep(task.Steps, StepCodeComplete)
	if completeStep == nil || completeStep.Status != ExecutionStatusSucceeded {
		t.Fatalf("expected COMPLETE step succeeded, got %+v", completeStep)
	}
	if !strings.Contains(completeStep.Message, "回写") {
		t.Fatalf("expected COMPLETE step message to mention writeback warning, got %q", completeStep.Message)
	}

	logs, _, err := service.ListStepLogs(context.Background(), &StepLogFilter{
		TaskID:   task.ID,
		StepCode: StepCodeComplete,
		Page:     1,
		PageSize: 50,
	})
	if err != nil {
		t.Fatalf("ListStepLogs returned error: %v", err)
	}
	foundWarn := false
	for _, logEntry := range logs {
		if logEntry.Level == LogLevelWarn && strings.Contains(logEntry.Message, "config store is unavailable") {
			foundWarn = true
			break
		}
	}
	if !foundWarn {
		t.Fatalf("expected config store sync warning log at COMPLETE, got %+v", logs)
	}
}
