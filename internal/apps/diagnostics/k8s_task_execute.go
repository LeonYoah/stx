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
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/LeonYoah/stx/internal/apps/audit"
	"github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/pkg/infra"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/LeonYoah/stx/internal/pkg/locale"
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

func diagnosticTaskRequiresK8sRuntimePods(options DiagnosticTaskOptions) bool {
	normalized := options.Normalize()
	if len(normalized.SelectedResources) == 0 {
		return true
	}
	if normalized.IncludeThreadDump || normalized.IncludeJVMDump {
		return true
	}
	for _, code := range normalized.SelectedResources {
		switch code {
		case DiagnosticResourceLogSample,
			DiagnosticResourceThreadCPU,
			DiagnosticResourceGCStat,
			DiagnosticResourceVMInfo,
			DiagnosticResourceThreadDump,
			DiagnosticResourceJVMDump:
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

func (s *Service) buildK8sDiagnosticTaskTargets(ctx context.Context, clusterInfo *cluster.Cluster, selectedNodeIDs []uint, selectedPodNames []string, options DiagnosticTaskOptions) (DiagnosticTaskNodeTargets, error) {
	caps := clusterInfo.Capabilities()
	if !caps.HasRuntimePods {
		if diagnosticTaskRequiresK8sRuntimePods(options) {
			return nil, fmt.Errorf(
				"%w: %s",
				ErrInvalidDiagnosticTaskRequest,
				locale.Pick(
					ctx,
					"Kubernetes Application 模板无常驻运行 Pod，不支持采集日志样本、线程快照、JVM Dump 或整包诊断，请针对具体的 App 运行实例/作业发起诊断",
					"Kubernetes Application template has no persistent runtime pods; log_sample, thread_dump, jvm_dump, and full bundle diagnostics are unsupported—target a specific Application instance or job instead",
				),
			)
		}
		return DiagnosticTaskNodeTargets{}, nil
	}

	requiresTargets := diagnosticTaskRequiresNodeTargets(options)
	allowsEmptyPods := !requiresTargets || diagnosticTaskAllowsEmptyK8sPods(options)

	accessor := s.k8sRuntimeAccessor()
	var hostID uint
	var namespace string
	var ok bool
	if accessor != nil {
		hostID, namespace, ok = accessor.ResolveK8sHostAndNamespace(clusterInfo)
	} else {
		hostID, namespace, ok = cluster.ResolveK8sHostAndNamespace(clusterInfo)
	}
	if !ok {
		if !requiresTargets {
			return DiagnosticTaskNodeTargets{}, nil
		}
		return nil, fmt.Errorf("%w: kubernetes runtime configuration is unavailable for cluster %d", ErrInvalidDiagnosticTaskRequest, clusterInfo.ID)
	}
	if accessor == nil {
		if allowsEmptyPods {
			return DiagnosticTaskNodeTargets{}, nil
		}
		return nil, fmt.Errorf("%w: kubernetes diagnostics client is unavailable", ErrInvalidDiagnosticTaskRequest)
	}

	pods, err := accessor.ListK8sRuntimePods(ctx, clusterInfo)
	if err != nil {
		if allowsEmptyPods {
			return DiagnosticTaskNodeTargets{}, nil
		}
		return nil, fmt.Errorf("%w: failed to discover kubernetes pods: %v", ErrInvalidDiagnosticTaskRequest, err)
	}

	validPods := make([]*k8s.PodInfo, 0, len(pods))
	for _, pod := range pods {
		if pod != nil && strings.TrimSpace(pod.Name) != "" {
			validPods = append(validPods, pod)
		}
	}
	pods = validPods
	sort.SliceStable(pods, func(i, j int) bool {
		return pods[i].Name < pods[j].Name
	})
	selectedPods := make(map[string]struct{}, len(selectedPodNames)+len(selectedNodeIDs))
	for _, name := range normalizeDiagnosticPodNames(selectedPodNames) {
		selectedPods[name] = struct{}{}
	}
	for _, nodeID := range selectedNodeIDs {
		if nodeID == 0 || int(nodeID) > len(pods) {
			return nil, fmt.Errorf("%w: kubernetes pod selector %d is outside the runtime pod range 1-%d", ErrInvalidDiagnosticTaskRequest, nodeID, len(pods))
		}
		selectedPods[strings.TrimSpace(pods[nodeID-1].Name)] = struct{}{}
	}
	targets := make(DiagnosticTaskNodeTargets, 0, len(pods))
	for _, pod := range pods {
		if pod == nil || strings.TrimSpace(pod.Name) == "" {
			continue
		}
		podName := strings.TrimSpace(pod.Name)
		if len(selectedPods) > 0 {
			if _, ok := selectedPods[podName]; !ok {
				continue
			}
		}
		targets = append(targets, DiagnosticTaskNodeTarget{
			HostID:    hostID,
			HostName:  podName,
			HostIP:    strings.TrimSpace(pod.PodIP),
			Role:      normalizeK8sPodRole(pod.Role),
			PodName:   podName,
			Namespace: namespace,
		})
	}
	if len(targets) == 0 && len(selectedPods) > 0 {
		return nil, fmt.Errorf("%w: selected pods are not part of the kubernetes runtime", ErrInvalidDiagnosticTaskRequest)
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

func (s *Service) resolveK8sConfigMapName(ctx context.Context, clusterInfo *cluster.Cluster) (string, *cluster.Cluster) {
	if clusterInfo == nil {
		return "", nil
	}
	if cfg := clusterInfo.K8sSessionConfig(); cfg != nil {
		return strings.TrimSpace(cfg.ConfigMapName), nil
	}
	if appCfg := clusterInfo.K8sApplicationConfig(); appCfg != nil {
		return strings.TrimSpace(appCfg.ConfigSource.ConfigMapName), nil
	}
	if clusterInfo.IsK8sAppInstance() && s.clusterService != nil {
		if parentID := resolveK8sAppParentClusterID(clusterInfo); parentID > 0 {
			if parent, err := s.clusterService.Get(ctx, parentID); err == nil && parent != nil {
				if appCfg := parent.K8sApplicationConfig(); appCfg != nil {
					return strings.TrimSpace(appCfg.ConfigSource.ConfigMapName), parent
				}
				return "", parent
			}
		}
	}
	return "", nil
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
	accessor := s.k8sRuntimeAccessor()
	if accessor == nil {
		return fmt.Errorf("kubernetes diagnostics client is unavailable")
	}
	hostID, namespace, ok := accessor.ResolveK8sHostAndNamespace(clusterInfo)
	if !ok {
		return fmt.Errorf("kubernetes runtime configuration is unavailable")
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
		if err := s.beginDiagnosticNodeStep(ctx, step, node, bilingualText("正在读取 Kubernetes 配置快照。", "Reading Kubernetes configuration snapshot.")); err != nil {
			return err
		}
	}

	configSource, cmData, err := accessor.ReadK8sEffectiveConfigFiles(ctx, clusterInfo)
	if err != nil {
		detail := fmt.Sprintf("read kubernetes config (%s/%s) failed: %v", namespace, configSource, err)
		for _, node := range nodeExecs.all() {
			_ = s.finishDiagnosticNodeStep(ctx, step, node, DiagnosticTaskStatusFailed, detail)
		}
		return fmt.Errorf("%s", detail)
	}

	configMapName, parentTemplate := s.resolveK8sConfigMapName(ctx, clusterInfo)
	cmSubDirRaw := "k8s-config"
	if configMapName != "" {
		cmSubDirRaw = "k8s-configmap-" + configMapName
	} else if configSource != "" {
		cmSubDirRaw = "k8s-" + configSource
	}
	cmSubDirName := sanitizeDiagnosticFileNameSegment(cmSubDirRaw)
	if cmSubDirName == "" {
		cmSubDirName = "k8s-configmap"
	}
	cmDir := filepath.Join(configDir, cmSubDirName)
	if err := os.MkdirAll(cmDir, 0o755); err != nil {
		return err
	}

	hostLabel := firstNonEmptyString(configMapName, clusterInfo.Name, configSource)
	var firstNodeExecID *uint
	if allNodes := nodeExecs.all(); len(allNodes) > 0 && allNodes[0] != nil {
		firstNodeExecID = uintPtr(allNodes[0].ID)
	}

	summary := &diagnosticConfigSnapshotSummary{
		ClusterID:          task.ClusterID,
		ClusterName:        strings.TrimSpace(clusterInfo.Name),
		DeploymentMode:     strings.TrimSpace(string(clusterInfo.DeploymentMode)),
		CollectedAt:        timex.Now(),
		Files:              make([]diagnosticConfigSnapshotFile, 0, len(cmData)+1),
		KeyHighlights:      make([]diagnosticConfigKeyHighlight, 0, len(cmData)),
		FilePreviews:       make([]diagnosticConfigFilePreview, 0, len(cmData)+1),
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
		remotePath := fmt.Sprintf("k8s://%s/configmap/%s/%s", namespace, firstNonEmptyString(configMapName, configSource), key)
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
			Message:         bilingualText(fmt.Sprintf("已从 ConfigMap %s 采集 %s 到 %s", firstNonEmptyString(configMapName, configSource), key, localPath), fmt.Sprintf("Collected %s from ConfigMap %s to %s", key, firstNonEmptyString(configMapName, configSource), localPath)),
			CommandSummary:  remotePath,
			CreatedAt:       timex.Now(),
			Metadata: DiagnosticLogMetadata{
				"namespace":     namespace,
				"config_source": configSource,
				"configmap":     configMapName,
				"remote_path":   remotePath,
				"local_path":    localPath,
				"hash":          hash,
			},
		}); err != nil {
			return err
		}
	}

	if configSource == cluster.K8sConfigSourceImageDefault {
		noteMsg := bilingualText(
			"当前使用镜像内置默认配置（image_default），未挂载外部 ConfigMap。",
			"Using built-in image default configuration (image_default); no external ConfigMap is mounted.",
		)
		summary.CollectionNotes = append(summary.CollectionNotes, diagnosticConfigSnapshotNote{
			HostID:     hostID,
			Role:       "configmap",
			ConfigType: cluster.K8sConfigSourceImageDefault,
			Message:    noteMsg,
		})
		if err := s.AppendDiagnosticStepLog(ctx, &DiagnosticStepLog{
			TaskID:          task.ID,
			TaskStepID:      uintPtr(step.ID),
			NodeExecutionID: firstNodeExecID,
			StepCode:        step.Code,
			Level:           DiagnosticLogLevelInfo,
			EventType:       DiagnosticLogEventTypeNote,
			Message:         noteMsg,
			CommandSummary:  fmt.Sprintf("k8s://%s/config/%s", namespace, cluster.K8sConfigSourceImageDefault),
			CreatedAt:       timex.Now(),
			Metadata: DiagnosticLogMetadata{
				"namespace":     namespace,
				"config_source": cluster.K8sConfigSourceImageDefault,
			},
		}); err != nil {
			return err
		}
	} else if len(keys) == 0 {
		summary.CollectionNotes = append(summary.CollectionNotes, diagnosticConfigSnapshotNote{
			HostID:     hostID,
			Role:       "configmap",
			ConfigType: firstNonEmptyString(configMapName, configSource),
			Message:    bilingualText("目标 ConfigMap 不包含配置条目。", "Target ConfigMap contains no configuration entries."),
		})
	}

	if clusterInfo.IsK8sAppInstance() || clusterInfo.IsK8sAppTemplate() {
		if metaErr := s.writeK8sApplicationConfigMetadataArtifact(
			ctx,
			task,
			step,
			clusterInfo,
			parentTemplate,
			hostID,
			namespace,
			configSource,
			configMapName,
			hostLabel,
			firstNodeExecID,
			cmDir,
			summary,
			state,
		); metaErr != nil {
			return metaErr
		}
	}

	for _, node := range nodeExecs.all() {
		if err := s.finishDiagnosticNodeStep(ctx, step, node, DiagnosticTaskStatusSucceeded, bilingualText("Kubernetes 配置快照采集完成。", "Kubernetes configuration snapshot collected.")); err != nil {
			return err
		}
	}

	if s.configRepo != nil {
		changeClusterID := task.ClusterID
		if clusterInfo.IsK8sAppInstance() {
			if parentID := resolveK8sAppParentClusterID(clusterInfo); parentID > 0 {
				changeClusterID = parentID
			}
		}
		changes, changeErr := s.configRepo.ListUpdatedByClusterBetween(ctx, changeClusterID, window.Start, window.End)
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

func (s *Service) writeK8sApplicationConfigMetadataArtifact(
	ctx context.Context,
	task *DiagnosticTask,
	step *DiagnosticTaskStep,
	clusterInfo *cluster.Cluster,
	parentTemplate *cluster.Cluster,
	hostID uint,
	namespace string,
	configSource string,
	configMapName string,
	hostLabel string,
	firstNodeExecID *uint,
	cmDir string,
	summary *diagnosticConfigSnapshotSummary,
	state *diagnosticBundleExecutionState,
) error {
	payload := map[string]interface{}{
		"cluster_id":     clusterInfo.ID,
		"cluster_name":   strings.TrimSpace(clusterInfo.Name),
		"infra_type":     infra.Effective(clusterInfo.InfraType),
		"status":         string(clusterInfo.Status),
		"host_id":        hostID,
		"namespace":      namespace,
		"config_source":  configSource,
		"configmap_name": configMapName,
	}
	fileName := "app-template-meta.json"
	remotePath := fmt.Sprintf("k8s://%s/application-template/%s", namespace, clusterInfo.EffectiveClusterCode())
	if clusterInfo.IsK8sAppInstance() {
		fileName = "app-instance-meta.json"
		if clusterInfo.ParentClusterID != nil {
			payload["parent_cluster_id"] = *clusterInfo.ParentClusterID
		}
		if clusterInfo.SourceJobInstanceID != nil {
			payload["source_job_instance_id"] = *clusterInfo.SourceJobInstanceID
		}
		if meta := clusterInfo.K8sApplicationInstanceInfo(); meta != nil {
			payload["application_id"] = strings.TrimSpace(meta.ApplicationID)
			payload["access_mode"] = strings.TrimSpace(meta.AccessMode)
			payload["master_http_port"] = meta.MasterHTTPPort
			payload["master_pod_name"] = strings.TrimSpace(meta.MasterPodName)
			payload["master_pod_ip"] = strings.TrimSpace(meta.MasterPodIP)
			payload["job_mode"] = strings.TrimSpace(meta.JobMode)
			payload["template_id"] = meta.TemplateID
			payload["sync_job_instance_id"] = meta.SyncJobInstanceID
			payload["finished_at"] = strings.TrimSpace(meta.FinishedAt)
			remotePath = fmt.Sprintf("k8s://%s/application/%s", namespace, firstNonEmptyString(meta.ApplicationID, clusterInfo.Name))
		}
		if parentTemplate != nil {
			payload["parent_cluster_name"] = strings.TrimSpace(parentTemplate.Name)
			if tplCfg := parentTemplate.K8sApplicationConfig(); tplCfg != nil {
				payload["template_image"] = strings.TrimSpace(tplCfg.Image)
				payload["template_service_account"] = strings.TrimSpace(tplCfg.ServiceAccount)
				payload["template_version"] = strings.TrimSpace(tplCfg.Version)
			}
		}
	} else if tplCfg := clusterInfo.K8sApplicationConfig(); tplCfg != nil {
		payload["image"] = strings.TrimSpace(tplCfg.Image)
		payload["service_account"] = strings.TrimSpace(tplCfg.ServiceAccount)
		payload["access_mode"] = strings.TrimSpace(string(tplCfg.AccessMode))
		payload["version"] = firstNonEmptyString(tplCfg.Version, clusterInfo.Version)
		payload["seatunnel_home"] = strings.TrimSpace(tplCfg.SeatunnelHome)
		payload["checkpoint_directory"] = strings.TrimSpace(tplCfg.CheckpointDirectory)
		envNames := make([]string, 0, len(tplCfg.Env))
		for _, env := range tplCfg.Env {
			if name := strings.TrimSpace(env.Name); name != "" {
				envNames = append(envNames, name)
			}
		}
		sort.Strings(envNames)
		payload["env_names"] = envNames
	}

	rawBytes, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err
	}
	safeContent := audit.RedactText(string(rawBytes))
	localPath := filepath.Join(cmDir, fileName)
	if err := os.WriteFile(localPath, []byte(safeContent), 0o644); err != nil {
		return err
	}
	hash := buildDiagnosticContentHash(safeContent)
	summary.Files = append(summary.Files, diagnosticConfigSnapshotFile{
		HostID:      hostID,
		HostName:    hostLabel,
		Role:        "application",
		ConfigType:  fileName,
		RemotePath:  remotePath,
		LocalPath:   localPath,
		SizeBytes:   int64(len(safeContent)),
		ContentHash: hash,
	})
	state.Artifacts = append(state.Artifacts, &diagnosticBundleArtifact{
		StepCode:   step.Code,
		Category:   "config_snapshot",
		Format:     "json",
		Status:     "created",
		Path:       localPath,
		RemotePath: remotePath,
		HostID:     hostID,
		HostName:   hostLabel,
		SizeBytes:  int64(len(safeContent)),
		Message:    fileName,
	})
	if preview := buildDiagnosticConfigPreview(safeContent); strings.TrimSpace(preview) != "" {
		summary.FilePreviews = append(summary.FilePreviews, diagnosticConfigFilePreview{
			HostID:     hostID,
			HostName:   hostLabel,
			Role:       "application",
			ConfigType: fileName,
			RemotePath: remotePath,
			Preview:    preview,
		})
	}
	return s.AppendDiagnosticStepLog(ctx, &DiagnosticStepLog{
		TaskID:          task.ID,
		TaskStepID:      uintPtr(step.ID),
		NodeExecutionID: firstNodeExecID,
		StepCode:        step.Code,
		Level:           DiagnosticLogLevelInfo,
		EventType:       DiagnosticLogEventTypeSuccess,
		Message:         bilingualText(fmt.Sprintf("已写入脱敏后的 Application 配置元信息 %s", fileName), fmt.Sprintf("Wrote sanitized Application configuration metadata %s", fileName)),
		CommandSummary:  remotePath,
		CreatedAt:       timex.Now(),
		Metadata: DiagnosticLogMetadata{
			"namespace":     namespace,
			"config_source": configSource,
			"local_path":    localPath,
			"hash":          hash,
		},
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
	if !clusterInfo.Capabilities().HasRuntimePods {
		return fmt.Errorf("%s", locale.Pick(
			ctx,
			"Kubernetes Application 模板无常驻运行 Pod，不支持日志样本采集",
			"Kubernetes Application template has no persistent runtime pods for log sampling",
		))
	}
	accessor := s.k8sRuntimeAccessor()
	if accessor == nil {
		return fmt.Errorf("kubernetes diagnostics client is unavailable")
	}
	_, namespace, ok := accessor.ResolveK8sHostAndNamespace(clusterInfo)
	if !ok {
		return fmt.Errorf("kubernetes runtime configuration is unavailable")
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
		discovered, err := s.buildK8sDiagnosticTaskTargets(ctx, clusterInfo, nil, nil, DiagnosticTaskOptions{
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

		raw, err := accessor.ReadK8sPodLogs(ctx, clusterInfo, podName, k8sLogSampleWindowTailLines, &since)
		if err == nil && strings.TrimSpace(raw) == "" {
			raw, err = accessor.ReadK8sPodLogs(ctx, clusterInfo, podName, k8sLogSampleFallbackTailLines, nil)
		}
		targetNS := firstNonEmptyString(selected.Namespace, namespace)
		sourceRef := fmt.Sprintf("k8s://%s/pods/%s", targetNS, podName)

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
