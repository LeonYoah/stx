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

	if s.clusterIsKubernetes(ctx, clusterID) && explicitJar == "" {
		return resolvedPreviewSinkSpec{
			Mode: previewSinkModeFallback,
			Warnings: []string{
				locale.Pick(
					ctx,
					"K8s 集群未配置 preview_sink_jar，已自动回退到 HTTP 预览模式（不含 DDL 事件）",
					"K8s cluster has no preview_sink_jar configured; falling back to HTTP preview mode (DDL events omitted)",
				),
			},
		}
	}

	clusterVersion := s.resolveClusterVersionForPreview(ctx, clusterID)
	manifest := readLocalPreviewSinkManifest()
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
		jarPath = s.resolvePreviewSinkJarPathForTarget(ctx, task, clusterID, clusterVersion, isLocal)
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

func (s *Service) resolvePreviewSinkJarPathForTarget(
	ctx context.Context,
	task *Task,
	clusterID uint,
	clusterVersion string,
	isLocal bool,
) string {
	fileNames := seatunnel.PreviewSinkJarCandidates(clusterVersion)
	if s != nil && s.agentSender != nil && s.executionTargetResolver != nil && clusterID > 0 {
		var def JSONMap
		if task != nil {
			def = task.Definition
		}
		if targets, err := s.executionTargetResolver.ResolveExecutionTargets(ctx, clusterID, def); err == nil {
			for _, target := range targets {
				if target == nil || strings.TrimSpace(target.AgentID) == "" {
					continue
				}
				for _, fileName := range fileNames {
					for _, candidate := range previewSinkRemotePathCandidates(target.InstallDir, fileName) {
						if resolved, ok := s.statRemoteFile(ctx, target.AgentID, candidate); ok {
							return resolved
						}
					}
				}
			}
		}
		return ""
	}
	if isLocal {
		for _, fileName := range fileNames {
			for _, dir := range localPreviewSinkLibDirs() {
				candidate := filepath.Join(dir, fileName)
				if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
					return candidate
				}
			}
		}
	}
	return ""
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

func readLocalPreviewSinkManifest() *seatunnel.PreviewSinkManifest {
	for _, dir := range localPreviewSinkLibDirs() {
		candidate := filepath.Join(dir, seatunnel.PreviewSinkDefaultJarName)
		if info, err := os.Stat(candidate); err != nil || info.IsDir() {
			continue
		}
		if manifest, err := seatunnel.ReadPreviewSinkManifest(candidate); err == nil && manifest != nil {
			return manifest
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
