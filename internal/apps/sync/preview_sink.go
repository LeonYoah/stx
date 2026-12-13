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
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/LeonYoah/stx/internal/pkg/locale"
	"github.com/LeonYoah/stx/internal/seatunnel"
)

const (
	previewSinkModeDedicated = "stx_preview"
	previewSinkModeFallback  = "http_fallback"
)

type resolvedPreviewSinkSpec struct {
	Mode       string
	SinkConfig map[string]interface{}
	Warnings   []string
}

func (s *Service) resolvePreviewSinkSpec(
	ctx context.Context,
	task *Task,
	httpSink map[string]interface{},
	rowLimit int,
) resolvedPreviewSinkSpec {
	if len(httpSink) == 0 {
		return resolvedPreviewSinkSpec{Mode: previewSinkModeFallback}
	}
	var clusterID uint
	var explicitJar string
	isLocal := false
	if task != nil {
		clusterID = task.ClusterID
		explicitJar = strings.TrimSpace(stringValue(task.Definition, "preview_sink_jar"))
		isLocal = taskExecutionMode(task) == "local"
	}

	clusterVersion := s.resolveClusterVersionForPreview(ctx, clusterID)
	manifest := readLocalPreviewSinkManifest(clusterVersion, explicitJar)
	compat := seatunnel.EvaluatePreviewSinkCompatibility(clusterVersion, manifest)
	if !compat.Supported {
		return resolvedPreviewSinkSpec{
			Mode: previewSinkModeFallback,
			Warnings: []string{
				locale.Pick(
					ctx,
					fmt.Sprintf("集群 SeaTunnel 版本 %s 低于 %s，stx-preview-sink 不支持该版本，已自动回退到 HTTP 预览模式（不含 DDL 事件）", compat.ClusterVersion, compat.MinVersion),
					fmt.Sprintf("Cluster SeaTunnel version %s is below minimum supported %s; falling back to HTTP preview mode (DDL events omitted)", compat.ClusterVersion, compat.MinVersion),
				),
			},
		}
	}

	var warnings []string
	if compat.UntestedWarning {
		warnings = append(warnings, locale.Pick(
			ctx,
			fmt.Sprintf("集群 SeaTunnel 版本 %s 高于 stx-preview-sink 已验证上限 %s，若执行报错请升级或拆分 stx-preview-sink", compat.ClusterVersion, compat.MaxTestedVersion),
			fmt.Sprintf("Cluster SeaTunnel version %s exceeds stx-preview-sink max tested version %s; if execution fails, upgrade or split stx-preview-sink", compat.ClusterVersion, compat.MaxTestedVersion),
		))
	}

	jarPath := explicitJar
	if jarPath == "" {
		if s.clusterIsKubernetes(ctx, clusterID) {
			k8sJarPath, mountState, isSTXDeployed := s.resolveK8sPreviewSinkJarPath(ctx, clusterID)
			if k8sJarPath != "" {
				jarPath = k8sJarPath
			} else {
				switch {
				case mountState == k8s.PreviewSinkMountRollingOut:
					warnings = append(warnings, locale.Pick(
						ctx,
						"K8s 集群正在同步挂载 stx-preview-sink.jar，本次已自动回退到 HTTP 预览模式（不含 DDL 事件）",
						"K8s cluster is rolling out the stx-preview-sink.jar mount; falling back to HTTP preview mode (DDL events omitted)",
					))
				case isSTXDeployed:
					warnings = append(warnings, locale.Pick(
						ctx,
						"存量 K8s 集群尚未挂载 stx-preview-sink.jar，已自动回退到 HTTP 预览模式（不含 DDL 事件）；可在维护窗口执行滚动重启或升级后自动补挂",
						"Existing K8s cluster has not mounted stx-preview-sink.jar yet; falling back to HTTP preview mode (DDL events omitted). Rollout-restart or upgrade the cluster in a maintenance window to attach it automatically.",
					))
				default:
					warnings = append(warnings, locale.Pick(
						ctx,
						"K8s 集群未挂载或未配置 preview_sink_jar，已自动回退到 HTTP 预览模式（不含 DDL 事件）",
						"K8s cluster has no stx-preview-sink.jar mounted or preview_sink_jar configured; falling back to HTTP preview mode (DDL events omitted)",
					))
				}
				return resolvedPreviewSinkSpec{
					Mode:     previewSinkModeFallback,
					Warnings: warnings,
				}
			}
		} else {
			var partialMissing bool
			jarPath, partialMissing = s.resolvePreviewSinkJarPathForTarget(ctx, task, clusterID, clusterVersion, isLocal)
			if jarPath == "" && partialMissing {
				warnings = append(warnings, locale.Pick(
					ctx,
					"集群部分节点缺少 stx-preview-sink.jar（例如纯 Worker 节点尚未同步），已自动回退到 HTTP 预览模式（不含 DDL 事件）",
					"Some cluster nodes are missing stx-preview-sink.jar (for example worker-only nodes); falling back to HTTP preview mode (DDL events omitted)",
				))
				return resolvedPreviewSinkSpec{
					Mode:     previewSinkModeFallback,
					Warnings: warnings,
				}
			}
		}
	}
	if jarPath == "" {
		warnings = append(warnings, locale.Pick(
			ctx,
			"目标节点未检测到 stx-preview-sink.jar，已回退到 HTTP 预览模式（不含 DDL 事件）",
			"stx-preview-sink.jar was not found on the target node; falling back to HTTP preview mode (DDL events omitted)",
		))
		return resolvedPreviewSinkSpec{
			Mode:     previewSinkModeFallback,
			Warnings: warnings,
		}
	}

	sinkConfig := map[string]interface{}{
		"url":               strings.TrimSpace(stringValue(JSONMap(httpSink), "url")),
		"jarPath":           jarPath,
		"row_limit":         normalizePreviewRowLimit(rowLimit),
		"batch_size":        20,
		"flush_interval_ms": 500,
	}
	if headers := mapValue(JSONMap(httpSink), "headers"); len(headers) > 0 {
		sinkConfig["headers"] = cloneAnyMap(headers)
	}
	return resolvedPreviewSinkSpec{
		Mode:       previewSinkModeDedicated,
		SinkConfig: sinkConfig,
		Warnings:   warnings,
	}
}

func (s *Service) resolveClusterVersionForPreview(ctx context.Context, clusterID uint) string {
	if s == nil || clusterID == 0 {
		return ""
	}
	if s.clusterVersionProvider != nil {
		if ver, err := s.clusterVersionProvider.GetClusterVersion(ctx, clusterID); err == nil && strings.TrimSpace(ver) != "" {
			return strings.TrimSpace(ver)
		}
	}
	if c := s.getClusterByID(ctx, clusterID); c != nil && strings.TrimSpace(c.Version) != "" {
		return strings.TrimSpace(c.Version)
	}
	return ""
}

func (s *Service) resolveK8sPreviewSinkJarPath(ctx context.Context, clusterID uint) (string, k8s.SessionPreviewSinkMountState, bool) {
	if s == nil || clusterID == 0 {
		return "", k8s.PreviewSinkMountAbsent, false
	}
	clusterObj := s.getClusterByID(ctx, clusterID)
	if clusterObj == nil {
		return "", k8s.PreviewSinkMountAbsent, false
	}
	cfg := clusterObj.K8sSessionConfig()
	if cfg == nil {
		return "", k8s.PreviewSinkMountAbsent, false
	}
	isSTXDeployed := cfg.ManagementSource == k8s.ManagementSourceSTXDeployed
	k8sMgr := s.resolveK8sManager()
	if k8sMgr == nil {
		return "", k8s.PreviewSinkMountAbsent, isSTXDeployed
	}
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	state, err := k8s.NewSessionManager(k8sMgr).CheckSessionPreviewSinkMount(probeCtx, cfg, clusterObj.EffectiveClusterCode())
	if err != nil {
		return "", k8s.PreviewSinkMountAbsent, isSTXDeployed
	}
	if state == k8s.PreviewSinkMountReady {
		return k8s.PreviewSinkJarMountPath, state, isSTXDeployed
	}
	return "", state, isSTXDeployed
}

func (s *Service) resolvePreviewSinkJarPathForTarget(
	ctx context.Context,
	task *Task,
	clusterID uint,
	clusterVersion string,
	isLocal bool,
) (string, bool) {
	fileNames := seatunnel.PreviewSinkJarCandidates(clusterVersion)
	if s != nil && s.agentSender != nil && s.executionTargetResolver != nil && clusterID > 0 {
		var def JSONMap
		if task != nil {
			def = task.Definition
		}
		if targets, err := s.executionTargetResolver.ResolveExecutionTargets(ctx, clusterID, def); err == nil {
			seenAgents := make(map[string]struct{}, len(targets))
			uniqueTargets := make([]*ExecutionTarget, 0, len(targets))
			for _, target := range targets {
				if target == nil {
					continue
				}
				agentID := strings.TrimSpace(target.AgentID)
				if agentID == "" {
					continue
				}
				if _, dup := seenAgents[agentID]; dup {
					continue
				}
				seenAgents[agentID] = struct{}{}
				uniqueTargets = append(uniqueTargets, target)
			}
			if len(uniqueTargets) == 0 {
				return "", false
			}
			primary := uniqueTargets[0]
			foundOnPrimary := false
			for _, fileName := range fileNames {
				for _, candidate := range previewSinkRemotePathCandidates(primary.InstallDir, fileName) {
					resolved, ok := s.statRemoteFile(ctx, primary.AgentID, candidate)
					if !ok {
						continue
					}
					foundOnPrimary = true
					allMatch := true
					for _, peer := range uniqueTargets[1:] {
						if _, peerOK := s.statRemoteFile(ctx, peer.AgentID, resolved); !peerOK {
							allMatch = false
							break
						}
					}
					if allMatch {
						return resolved, false
					}
				}
			}
			return "", foundOnPrimary
		}
		return "", false
	}
	if isLocal {
		for _, fileName := range fileNames {
			for _, dir := range localPreviewSinkLibDirs() {
				candidate := filepath.Join(dir, fileName)
				if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
					if absPath, absErr := filepath.Abs(candidate); absErr == nil {
						return absPath, false
					}
					return candidate, false
				}
			}
		}
	}
	return "", false
}

func previewSinkRemotePathCandidates(installDir, fileName string) []string {
	candidates := []string{
		"~/.stx/agent/lib/" + fileName,
		"/usr/local/lib/stx-agent/lib/" + fileName,
		"/opt/stx/lib/" + fileName,
	}
	if trimmed := strings.TrimSpace(installDir); trimmed != "" {
		candidates = append(candidates, filepath.Join(trimmed, "lib", fileName))
	}
	return candidates
}

func (s *Service) statRemoteFile(ctx context.Context, agentID, path string) (string, bool) {
	success, message, err := s.agentSender.SendCommand(ctx, agentID, "stat_path", map[string]string{
		"path": path,
	})
	if err != nil || !success {
		return "", false
	}
	var payload struct {
		Success bool              `json:"success"`
		Message string            `json:"message"`
		Details map[string]string `json:"details"`
	}
	trimmedMessage := strings.TrimSpace(message)
	if jsonErr := json.Unmarshal([]byte(trimmedMessage), &payload); jsonErr != nil {
		return "", false
	}
	if len(payload.Details) == 0 && strings.HasPrefix(strings.TrimSpace(payload.Message), "{") {
		if jsonErr := json.Unmarshal([]byte(strings.TrimSpace(payload.Message)), &payload); jsonErr != nil {
			return "", false
		}
	}
	if !strings.EqualFold(strings.TrimSpace(payload.Details["exists"]), "true") {
		return "", false
	}
	if strings.EqualFold(strings.TrimSpace(payload.Details["is_dir"]), "true") {
		return "", false
	}
	resolved := strings.TrimSpace(payload.Details["path"])
	if resolved == "" {
		resolved = path
	}
	if resolved == "~" || strings.HasPrefix(resolved, "~/") {
		return "", false
	}
	return resolved, true
}

func readLocalPreviewSinkManifest(clusterVersion, explicitJar string) *seatunnel.PreviewSinkManifest {
	if trimmed := strings.TrimSpace(explicitJar); trimmed != "" {
		if info, err := os.Stat(trimmed); err == nil && !info.IsDir() {
			if manifest, readErr := seatunnel.ReadPreviewSinkManifest(trimmed); readErr == nil && manifest != nil {
				return manifest
			}
		}
	}
	for _, fileName := range seatunnel.PreviewSinkJarCandidates(clusterVersion) {
		for _, dir := range localPreviewSinkLibDirs() {
			candidate := filepath.Join(dir, fileName)
			if info, err := os.Stat(candidate); err != nil || info.IsDir() {
				continue
			}
			if manifest, err := seatunnel.ReadPreviewSinkManifest(candidate); err == nil && manifest != nil {
				return manifest
			}
		}
	}
	return nil
}

func localPreviewSinkLibDirs() []string {
	dirs := make([]string, 0, 10)
	if exePath, err := os.Executable(); err == nil {
		dirs = append(dirs, filepath.Join(filepath.Dir(exePath), "lib"))
	}
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		dirs = append(dirs, filepath.Join(home, ".stx", "agent", "lib"))
	}
	dirs = append(dirs,
		"/opt/stx/lib",
		"/opt/stx/default-lib",
		"/usr/local/lib/stx-agent/lib",
		"./lib",
		"./default-lib",
		"../lib",
		"../../lib",
		"../../../lib",
	)
	return dirs
}

func mergePreviewWarnings(existing []string, extra []string) []string {
	if len(existing) == 0 && len(extra) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(existing)+len(extra))
	merged := make([]string, 0, len(existing)+len(extra))
	for _, list := range [][]string{existing, extra} {
		for _, item := range list {
			trimmed := strings.TrimSpace(item)
			if trimmed == "" {
				continue
			}
			if _, ok := seen[trimmed]; ok {
				continue
			}
			seen[trimmed] = struct{}{}
			merged = append(merged, trimmed)
		}
	}
	return merged
}
