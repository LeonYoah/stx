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

package diagnostics

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/LeonYoah/stx/internal/apps/audit"
	"github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/pkg/timex"
)

type diagnosticNodeExecutionIndex struct {
	byClusterNodeID map[uint]*DiagnosticNodeExecution
	byHostName      map[string]*DiagnosticNodeExecution
	byHostRole      map[string]*DiagnosticNodeExecution
	ordered         []*DiagnosticNodeExecution
}

func newDiagnosticNodeExecutionIndex(items []DiagnosticNodeExecution) *diagnosticNodeExecutionIndex {
	idx := &diagnosticNodeExecutionIndex{
		byClusterNodeID: make(map[uint]*DiagnosticNodeExecution, len(items)),
		byHostName:      make(map[string]*DiagnosticNodeExecution, len(items)),
		byHostRole:      make(map[string]*DiagnosticNodeExecution, len(items)),
		ordered:         make([]*DiagnosticNodeExecution, 0, len(items)),
	}
	for _, item := range items {
		copyNode := item
		idx.ordered = append(idx.ordered, &copyNode)
		if copyNode.ClusterNodeID > 0 {
			idx.byClusterNodeID[copyNode.ClusterNodeID] = &copyNode
		}
		if hostName := strings.TrimSpace(copyNode.HostName); hostName != "" {
			idx.byHostName[hostName] = &copyNode
		}
		roleKey := fmt.Sprintf("%d:%s", copyNode.HostID, strings.TrimSpace(copyNode.Role))
		if _, exists := idx.byHostRole[roleKey]; !exists {
			idx.byHostRole[roleKey] = &copyNode
		}
	}
	return idx
}

func (idx *diagnosticNodeExecutionIndex) get(target DiagnosticTaskNodeTarget) *DiagnosticNodeExecution {
	if idx == nil {
		return nil
	}
	if target.ClusterNodeID > 0 {
		if node := idx.byClusterNodeID[target.ClusterNodeID]; node != nil {
			return node
		}
	}
	if podName := strings.TrimSpace(target.PodName); podName != "" {
		if node := idx.byHostName[podName]; node != nil {
			return node
		}
	}
	if hostName := strings.TrimSpace(target.HostName); hostName != "" {
		if node := idx.byHostName[hostName]; node != nil {
			return node
		}
	}
	roleKey := fmt.Sprintf("%d:%s", target.HostID, strings.TrimSpace(target.Role))
	return idx.byHostRole[roleKey]
}

func (idx *diagnosticNodeExecutionIndex) all() []*DiagnosticNodeExecution {
	if idx == nil {
		return nil
	}
	return idx.ordered
}

func diagnosticTaskRequiresNodeTargets(options DiagnosticTaskOptions) bool {
	normalized := options.Normalize()
	if len(normalized.SelectedResources) == 0 {
		return true
	}
	if normalized.IncludeThreadDump || normalized.IncludeJVMDump {
		return true
	}
	for _, code := range normalized.SelectedResources {
		def, err := GetDiagnosticResource(code)
		if err != nil || def == nil {
			continue
		}
		if def.ExecutionLocation != "control_plane" {
			return true
		}
	}
	return false
}

func diagnosticTaskAllowsEmptyK8sPods(options DiagnosticTaskOptions) bool {
	normalized := options.Normalize()
	if len(normalized.SelectedResources) == 0 {
		return false
	}
	for _, code := range normalized.SelectedResources {
		switch code {
		case DiagnosticResourceErrorContext,
			DiagnosticResourceProcessEvents,
			DiagnosticResourceAlertSnapshot,
			DiagnosticResourceConfig,
			DiagnosticResourceThreadDump,
			DiagnosticResourceJVMDump:
		default:
			return false
		}
	}
	return true
}

func normalizeK8sPodRole(role string) string {
	trimmed := strings.ToLower(strings.TrimSpace(role))
	switch trimmed {
	case "master", "worker", "hybrid":
		return trimmed
	default:
		return "pod"
	}
}

func uniqueDiagnosticNodeExecutionRole(seen map[string]int, hostID uint, role string) string {
	base := strings.TrimSpace(role)
	if base == "" {
		base = "pod"
	}
	key := fmt.Sprintf("%d:%s", hostID, base)
	seen[key]++
	if seen[key] == 1 {
		return truncateString(base, 32)
	}
	suffix := fmt.Sprintf("#%d", seen[key])
	maxBaseLen := 32 - len(suffix)
	if maxBaseLen < 1 {
		return truncateString(suffix, 32)
	}
	return truncateString(base, maxBaseLen) + suffix
}

func (s *Service) buildK8sDiagnosticTaskTargets(ctx context.Context, clusterInfo *cluster.Cluster, options DiagnosticTaskOptions) (DiagnosticTaskNodeTargets, error) {
	requiresTargets := diagnosticTaskRequiresNodeTargets(options)
	allowsEmptyPods := !requiresTargets || diagnosticTaskAllowsEmptyK8sPods(options)

	cfg := clusterInfo.K8sSessionConfig()
	if cfg == nil {
		if !requiresTargets {
			return DiagnosticTaskNodeTargets{}, nil
		}
		return nil, fmt.Errorf("%w: kubernetes session config is unavailable for cluster %d", ErrInvalidDiagnosticTaskRequest, clusterInfo.ID)
	}
	if s.k8sClient == nil {
		if allowsEmptyPods {
			return DiagnosticTaskNodeTargets{}, nil
		}
		return nil, fmt.Errorf("%w: kubernetes diagnostics client is unavailable", ErrInvalidDiagnosticTaskRequest)
	}

	pods, err := s.k8sClient.SessionPods(ctx, cfg, clusterInfo.EffectiveClusterCode())
	if err != nil {
		if allowsEmptyPods {
			return DiagnosticTaskNodeTargets{}, nil
		}
		return nil, fmt.Errorf("%w: failed to discover kubernetes pods: %v", ErrInvalidDiagnosticTaskRequest, err)
	}

	hostID := resolveK8sClusterHostID(clusterInfo, cfg)
	targets := make(DiagnosticTaskNodeTargets, 0, len(pods))
	for _, pod := range pods {
		if pod == nil || strings.TrimSpace(pod.Name) == "" {
			continue
		}
		podName := strings.TrimSpace(pod.Name)
		targets = append(targets, DiagnosticTaskNodeTarget{
			HostID:    hostID,
			HostName:  podName,
			HostIP:    strings.TrimSpace(pod.PodIP),
			Role:      normalizeK8sPodRole(pod.Role),
			PodName:   podName,
			Namespace: strings.TrimSpace(cfg.Namespace),
		})
	}
	if len(targets) == 0 && !allowsEmptyPods {
		return nil, fmt.Errorf("%w: kubernetes cluster has no pods available for diagnostics", ErrInvalidDiagnosticTaskRequest)
	}
	return targets, nil
}

func (s *Service) resolveTaskCluster(ctx context.Context, task *DiagnosticTask, state *diagnosticBundleExecutionState) (*cluster.Cluster, error) {
	if state != nil && state.ClusterSnapshot != nil {
		return state.ClusterSnapshot, nil
	}
	if s.clusterService == nil {
		return nil, fmt.Errorf("cluster service is unavailable")
	}
	clusterInfo, err := s.clusterService.Get(ctx, task.ClusterID)
	if err != nil {
		return nil, err
	}
	if state != nil {
		state.ClusterSnapshot = clusterInfo
	}
	return clusterInfo, nil
}

func (s *Service) skipDiagnosticTaskStep(ctx context.Context, task *DiagnosticTask, step *DiagnosticTaskStep, message string) error {
	now := timex.Now()
	step.Status = DiagnosticTaskStatusSkipped
	step.Message = message
	step.Error = ""
	step.CompletedAt = &now
	for i := range task.Steps {
		if task.Steps[i].Code == step.Code {
			task.Steps[i] = *step
			break
		}
	}
	return s.UpdateDiagnosticTaskStep(ctx, step)
}

func (s *Service) executeCollectK8sConfigSnapshotStep(
	ctx context.Context,
	task *DiagnosticTask,
	step *DiagnosticTaskStep,
	clusterInfo *cluster.Cluster,
	nodeExecs *diagnosticNodeExecutionIndex,
	state *diagnosticBundleExecutionState,
	bundleDir string,
) error {
	cfg := clusterInfo.K8sSessionConfig()
	if cfg == nil {
		return fmt.Errorf("kubernetes session config is unavailable")
	}
	if s.k8sClient == nil {
		return fmt.Errorf("kubernetes diagnostics client is unavailable")
	}

	window := resolveDiagnosticCollectionWindow(task, state.InspectionDetail)
	state.WindowStart = timePtr(window.Start)
	state.WindowEnd = timePtr(window.End)
	state.LookbackMinutes = window.LookbackMinutes

	configDir := filepath.Join(bundleDir, "configs")
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		return err
	}

	for _, node := range nodeExecs.all() {
		if err := s.beginDiagnosticNodeStep(ctx, step, node, bilingualText("正在读取 Kubernetes ConfigMap 配置快照。", "Reading Kubernetes ConfigMap snapshot.")); err != nil {
			return err
		}
	}

	cmData, err := s.k8sClient.ReadConfigMap(ctx, cfg)
	if err != nil {
		detail := fmt.Sprintf("read kubernetes configmap %s/%s failed: %v", cfg.Namespace, cfg.ConfigMapName, err)
		for _, node := range nodeExecs.all() {
			_ = s.finishDiagnosticNodeStep(ctx, step, node, DiagnosticTaskStatusFailed, detail)
		}
		return fmt.Errorf("%s", detail)
	}

	cmSubDirName := sanitizeDiagnosticFileNameSegment(firstNonEmptyString("k8s-configmap-"+cfg.ConfigMapName, "k8s-configmap"))
	if cmSubDirName == "" {
		cmSubDirName = "k8s-configmap"
	}
	cmDir := filepath.Join(configDir, cmSubDirName)
	if err := os.MkdirAll(cmDir, 0o755); err != nil {
		return err
	}

	hostID := resolveK8sClusterHostID(clusterInfo, cfg)
	hostLabel := firstNonEmptyString(cfg.ConfigMapName, clusterInfo.Name)
	var firstNodeExecID *uint
	if allNodes := nodeExecs.all(); len(allNodes) > 0 && allNodes[0] != nil {
		firstNodeExecID = uintPtr(allNodes[0].ID)
	}

	summary := &diagnosticConfigSnapshotSummary{
		ClusterID:          task.ClusterID,
		ClusterName:        strings.TrimSpace(clusterInfo.Name),
		DeploymentMode:     strings.TrimSpace(string(clusterInfo.DeploymentMode)),
		CollectedAt:        timex.Now(),
		Files:              make([]diagnosticConfigSnapshotFile, 0, len(cmData)),
		KeyHighlights:      make([]diagnosticConfigKeyHighlight, 0, len(cmData)),
		FilePreviews:       make([]diagnosticConfigFilePreview, 0, len(cmData)),
		DirectoryManifests: make([]diagnosticDirectoryManifest, 0),
		ConfigChanges:      make([]diagnosticConfigChangeRecord, 0),
		CollectionNotes:    make([]diagnosticConfigSnapshotNote, 0),
	}

	keys := make([]string, 0, len(cmData))
	for key := range cmData {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	for _, key := range keys {
		safeContent := audit.RedactText(cmData[key])
		fileName := sanitizeK8sConfigFileName(key)
		localPath := filepath.Join(cmDir, fileName)
		if err := os.WriteFile(localPath, []byte(safeContent), 0o644); err != nil {
			return err
		}
		remotePath := fmt.Sprintf("k8s://%s/configmap/%s/%s", cfg.Namespace, cfg.ConfigMapName, key)
		hash := buildDiagnosticContentHash(safeContent)
		summary.Files = append(summary.Files, diagnosticConfigSnapshotFile{
			HostID:      hostID,
			HostName:    hostLabel,
			Role:        "configmap",
			ConfigType:  key,
			RemotePath:  remotePath,
			LocalPath:   localPath,
			SizeBytes:   int64(len(safeContent)),
			ContentHash: hash,
		})
		state.Artifacts = append(state.Artifacts, &diagnosticBundleArtifact{
			StepCode:   step.Code,
			Category:   "config_snapshot",
			Format:     detectDiagnosticConfigFormat(fileName),
			Status:     "created",
			Path:       localPath,
			RemotePath: remotePath,
			HostID:     hostID,
			HostName:   hostLabel,
			SizeBytes:  int64(len(safeContent)),
			Message:    key,
		})
		if preview := buildDiagnosticConfigPreview(safeContent); strings.TrimSpace(preview) != "" {
			summary.FilePreviews = append(summary.FilePreviews, diagnosticConfigFilePreview{
				HostID:     hostID,
				HostName:   hostLabel,
				Role:       "configmap",
				ConfigType: key,
				RemotePath: remotePath,
				Preview:    preview,
			})
		}
		if items := extractDiagnosticConfigHighlights(key, remotePath, safeContent); len(items) > 0 {
			summary.KeyHighlights = append(summary.KeyHighlights, diagnosticConfigKeyHighlight{
				HostID:     hostID,
				HostName:   hostLabel,
				Role:       "configmap",
				ConfigType: key,
				RemotePath: remotePath,
				Items:      items,
			})
		}
		if err := s.AppendDiagnosticStepLog(ctx, &DiagnosticStepLog{
			TaskID:          task.ID,
			TaskStepID:      uintPtr(step.ID),
			NodeExecutionID: firstNodeExecID,
			StepCode:        step.Code,
			Level:           DiagnosticLogLevelInfo,
			EventType:       DiagnosticLogEventTypeSuccess,
			Message:         bilingualText(fmt.Sprintf("已从 ConfigMap %s 采集 %s 到 %s", cfg.ConfigMapName, key, localPath), fmt.Sprintf("Collected %s from ConfigMap %s to %s", key, cfg.ConfigMapName, localPath)),
			CommandSummary:  remotePath,
			CreatedAt:       timex.Now(),
			Metadata: DiagnosticLogMetadata{
				"namespace":   cfg.Namespace,
				"configmap":   cfg.ConfigMapName,
				"remote_path": remotePath,
				"local_path":  localPath,
				"hash":        hash,
			},
		}); err != nil {
			return err
		}
	}

	if len(keys) == 0 {
		summary.CollectionNotes = append(summary.CollectionNotes, diagnosticConfigSnapshotNote{
			HostID:     hostID,
			Role:       "configmap",
			ConfigType: cfg.ConfigMapName,
			Message:    bilingualText("目标 ConfigMap 不包含配置条目。", "Target ConfigMap contains no configuration entries."),
		})
	}

	for _, node := range nodeExecs.all() {
		if err := s.finishDiagnosticNodeStep(ctx, step, node, DiagnosticTaskStatusSucceeded, bilingualText("Kubernetes ConfigMap 配置快照采集完成。", "Kubernetes ConfigMap snapshot collected.")); err != nil {
			return err
		}
	}

	if s.configRepo != nil {
		changes, changeErr := s.configRepo.ListUpdatedByClusterBetween(ctx, task.ClusterID, window.Start, window.End)
		if changeErr != nil {
			summary.CollectionNotes = append(summary.CollectionNotes, diagnosticConfigSnapshotNote{
				Message: fmt.Sprintf("load config change history failed: %v", changeErr),
			})
		} else {
			summary.ConfigChanges = buildDiagnosticConfigChangeRecords(changes)
		}
	}

	state.ConfigSnapshot = summary
	return s.writeDiagnosticJSONArtifact(ctx, task, step, state, bundleDir, "config-snapshot.json", summary, &diagnosticBundleArtifact{
		StepCode: step.Code,
		Category: "config_snapshot",
		Format:   "json",
		Status:   "created",
	})
}

func (s *Service) executeCollectK8sLogSampleStep(
	ctx context.Context,
	task *DiagnosticTask,
	step *DiagnosticTaskStep,
	clusterInfo *cluster.Cluster,
	nodeExecs *diagnosticNodeExecutionIndex,
	state *diagnosticBundleExecutionState,
	bundleDir string,
) error {
	cfg := clusterInfo.K8sSessionConfig()
	if cfg == nil {
		return fmt.Errorf("kubernetes session config is unavailable")
	}
	if s.k8sClient == nil {
		return fmt.Errorf("kubernetes diagnostics client is unavailable")
	}

	window := resolveDiagnosticCollectionWindow(task, state.InspectionDetail)
	state.WindowStart = timePtr(window.Start)
	state.WindowEnd = timePtr(window.End)
	state.LookbackMinutes = window.LookbackMinutes

	logDir := filepath.Join(bundleDir, "logs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return err
	}

	targets := sortedDiagnosticTaskTargets(task.SelectedNodes)
	if len(targets) == 0 {
		discovered, err := s.buildK8sDiagnosticTaskTargets(ctx, clusterInfo, DiagnosticTaskOptions{
			SelectedResources: []DiagnosticResourceCode{DiagnosticResourceLogSample},
		})
		if err != nil {
			return err
		}
		targets = sortedDiagnosticTaskTargets(discovered)
	}
	if len(targets) == 0 {
		return fmt.Errorf("kubernetes cluster has no pods available for log sampling")
	}

	const k8sLogSampleWindowTailLines int64 = 2000
	const k8sLogSampleFallbackTailLines int64 = 500

	var successCount int
	var emptyCount int
	var errs []string
	since := window.Start.UTC()

	for _, selected := range targets {
		podName := firstNonEmptyString(selected.PodName, selected.HostName)
		if podName == "" {
			continue
		}
		node := nodeExecs.get(selected)
		if node != nil {
			if err := s.beginDiagnosticNodeStep(ctx, step, node, bilingualText("正在采集 Pod 日志样本。", "Collecting pod log sample.")); err != nil {
				return err
			}
		}

		raw, err := s.k8sClient.PodLogs(ctx, cfg, podName, k8sLogSampleWindowTailLines, &since)
		if err == nil && strings.TrimSpace(raw) == "" {
			raw, err = s.k8sClient.PodLogs(ctx, cfg, podName, k8sLogSampleFallbackTailLines, nil)
		}
		sourceRef := fmt.Sprintf("k8s://%s/pods/%s", cfg.Namespace, podName)

		if err != nil {
			detail := err.Error()
			errs = append(errs, fmt.Sprintf("pod=%s: %s", podName, detail))
			var nodeExecID *uint
			if node != nil {
				nodeExecID = uintPtr(node.ID)
			}
			_ = s.AppendDiagnosticStepLog(ctx, &DiagnosticStepLog{
				TaskID:          task.ID,
				TaskStepID:      uintPtr(step.ID),
				NodeExecutionID: nodeExecID,
				StepCode:        step.Code,
				Level:           DiagnosticLogLevelWarn,
				EventType:       DiagnosticLogEventTypeNote,
				Message:         bilingualText(fmt.Sprintf("采集 Pod %s 日志样本失败：%s", podName, detail), fmt.Sprintf("Failed to collect log sample from pod %s: %s", podName, detail)),
				CommandSummary:  sourceRef,
				CreatedAt:       timex.Now(),
			})
			if node != nil {
				if finishErr := s.finishDiagnosticNodeStep(ctx, step, node, DiagnosticTaskStatusFailed, detail); finishErr != nil {
					return finishErr
				}
			}
			continue
		}

		if strings.TrimSpace(raw) == "" {
			emptyCount++
			note := bilingualText(fmt.Sprintf("Pod %s 当前无日志输出。", podName), fmt.Sprintf("Pod %s has no log output.", podName))
			var nodeExecID *uint
			if node != nil {
				nodeExecID = uintPtr(node.ID)
			}
			_ = s.AppendDiagnosticStepLog(ctx, &DiagnosticStepLog{
				TaskID:          task.ID,
				TaskStepID:      uintPtr(step.ID),
				NodeExecutionID: nodeExecID,
				StepCode:        step.Code,
				Level:           DiagnosticLogLevelWarn,
				EventType:       DiagnosticLogEventTypeNote,
				Message:         note,
				CommandSummary:  sourceRef,
				CreatedAt:       timex.Now(),
			})
			if node != nil {
				if finishErr := s.finishDiagnosticNodeStep(ctx, step, node, DiagnosticTaskStatusSkipped, note); finishErr != nil {
					return finishErr
				}
			}
			continue
		}

		safeSnippet := audit.RedactText(raw)
		fileName := buildDiagnosticLogSampleFileName(selected.HostID, podName, "pod.log")
		localPath := filepath.Join(logDir, fileName)
		if err := os.WriteFile(localPath, []byte(safeSnippet), 0o644); err != nil {
			return err
		}

		state.Artifacts = append(state.Artifacts, &diagnosticBundleArtifact{
			StepCode:   step.Code,
			Category:   "log_sample",
			Format:     "log",
			Status:     "created",
			Path:       localPath,
			RemotePath: sourceRef,
			NodeID:     selected.NodeID,
			HostID:     selected.HostID,
			HostName:   podName,
			SizeBytes:  int64(len(safeSnippet)),
			Message:    sourceRef,
		})
		state.LogSamples = append(state.LogSamples, diagnosticCollectedLogSample{
			HostID:      selected.HostID,
			HostName:    podName,
			HostIP:      selected.HostIP,
			NodeID:      selected.NodeID,
			Role:        selected.Role,
			SourceFile:  sourceRef,
			LocalPath:   localPath,
			WindowStart: window.Start,
			WindowEnd:   window.End,
			Content:     safeSnippet,
		})

		var nodeExecID *uint
		if node != nil {
			nodeExecID = uintPtr(node.ID)
		}
		_ = s.AppendDiagnosticStepLog(ctx, &DiagnosticStepLog{
			TaskID:          task.ID,
			TaskStepID:      uintPtr(step.ID),
			NodeExecutionID: nodeExecID,
			StepCode:        step.Code,
			Level:           DiagnosticLogLevelInfo,
			EventType:       DiagnosticLogEventTypeSuccess,
			Message:         bilingualText(fmt.Sprintf("已从 Pod %s 采集日志样本", podName), fmt.Sprintf("Collected log sample from pod %s", podName)),
			CommandSummary:  sourceRef,
			CreatedAt:       timex.Now(),
		})
		if node != nil {
			if err := s.finishDiagnosticNodeStep(ctx, step, node, DiagnosticTaskStatusSucceeded, bilingualText("Pod 日志样本采集完成。", "Pod log sample collected.")); err != nil {
				return err
			}
		}
		successCount++
	}

	if successCount == 0 && emptyCount == 0 {
		return formatDiagnosticAllNodesFailed("全部 Pod 日志样本采集失败", "Log sample collection failed on all pods", errs)
	}
	sort.SliceStable(state.LogSamples, func(i, j int) bool {
		if state.LogSamples[i].HostName != state.LogSamples[j].HostName {
			return state.LogSamples[i].HostName < state.LogSamples[j].HostName
		}
		return state.LogSamples[i].SourceFile < state.LogSamples[j].SourceFile
	})
	return nil
}

func (s *Service) executeSkipK8sUnsupportedDumpStep(
	ctx context.Context,
	task *DiagnosticTask,
	step *DiagnosticTaskStep,
	nodeExecs *diagnosticNodeExecutionIndex,
	resourceLabelZH string,
	resourceLabelEN string,
) error {
	reason := bilingualText(
		fmt.Sprintf("Kubernetes 集群未部署 STX Agent，当前不支持%s采集，已跳过。", resourceLabelZH),
		fmt.Sprintf("Kubernetes clusters do not run the STX Agent; %s collection is not supported and has been skipped.", resourceLabelEN),
	)
	for _, node := range nodeExecs.all() {
		if err := s.finishDiagnosticNodeStep(ctx, step, node, DiagnosticTaskStatusSkipped, reason); err != nil {
			return err
		}
	}
	if err := s.AppendDiagnosticStepLog(ctx, &DiagnosticStepLog{
		TaskID:         task.ID,
		TaskStepID:     uintPtr(step.ID),
		StepCode:       step.Code,
		Level:          DiagnosticLogLevelWarn,
		EventType:      DiagnosticLogEventTypeNote,
		Message:        reason,
		CommandSummary: "k8s-agent-unavailable",
		CreatedAt:      timex.Now(),
	}); err != nil {
		return err
	}
	return s.skipDiagnosticTaskStep(ctx, task, step, reason)
}

func sanitizeK8sConfigFileName(key string) string {
	trimmed := strings.TrimSpace(key)
	base := filepath.Base(trimmed)
	if base == "" || base == "." || base == string(filepath.Separator) {
		return "config.txt"
	}
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	safeStem := sanitizeDiagnosticFileNameSegment(stem)
	if safeStem == "" {
		safeStem = "config"
	}
	safeExt := strings.TrimSpace(ext)
	if safeExt != "" && diagnosticFileNameUnsafeChars.MatchString(safeExt) {
		safeExt = ""
	}
	return safeStem + safeExt
}
