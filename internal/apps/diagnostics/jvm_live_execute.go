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
	"strconv"
	"strings"

	"github.com/LeonYoah/stx/internal/apps/audit"
	"github.com/LeonYoah/stx/internal/pkg/timex"
)

type liveJVMResultMeta struct {
	Status     string `json:"status"`
	ReasonCode string `json:"reason_code"`
	Message    string `json:"message"`
	Tool       string `json:"tool"`
	PID        int    `json:"pid"`
}

func (s *Service) executeCollectLiveJVMStep(ctx context.Context, task *DiagnosticTask, step *DiagnosticTaskStep, nodeExecs *diagnosticNodeExecutionIndex, state *diagnosticBundleExecutionState, bundleDir string) error {
	if s.clusterService != nil {
		if clusterInfo, err := s.resolveTaskCluster(ctx, task, state); err == nil && clusterInfo != nil && clusterInfo.IsKubernetes() {
			return s.executeCollectK8sLiveJVMStep(ctx, task, step, nodeExecs, state, bundleDir)
		}
	}
	if s.agentSender == nil {
		return fmt.Errorf("agent sender is unavailable")
	}
	outputDir := filepath.Join(bundleDir, "jvm-live")
	if err := os.MkdirAll(outputDir, 0o755); err != nil {
		return err
	}
	resourceCode, _ := diagnosticResourceForStep(step.Code)
	command := string(resourceCode)
	params := task.Options.ResourceParams.Normalize()
	var successCount int
	var errs []string
	for _, selected := range sortedDiagnosticTaskTargets(task.SelectedNodes) {
		node := nodeExecs.get(selected)
		if node == nil {
			continue
		}
		if err := s.beginDiagnosticNodeStep(ctx, step, node, liveJVMStartMessage(resourceCode)); err != nil {
			return err
		}
		agentParams := map[string]string{
			"install_dir": selected.InstallDir,
			"role":        selected.Role,
		}
		if strings.TrimSpace(selected.JavaHome) != "" {
			agentParams["java_home"] = strings.TrimSpace(selected.JavaHome)
		}
		switch resourceCode {
		case DiagnosticResourceThreadCPU:
			agentParams["duration_seconds"] = strconv.FormatFloat(params.DurationSeconds, 'f', -1, 64)
			agentParams["top"] = strconv.Itoa(params.Top)
			agentParams["with_thread_dump"] = strconv.FormatBool(params.WithThreadDump)
			agentParams["sort_by"] = params.SortBy
		case DiagnosticResourceGCStat:
			agentParams["interval_ms"] = strconv.Itoa(params.IntervalMS)
			agentParams["count"] = strconv.Itoa(params.Count)
		case DiagnosticResourceVMInfo:
			agentParams["include_system_properties"] = strconv.FormatBool(params.IncludeSystemProperties)
		}
		success, output, err := s.sendDiagnosticAgentCommandWithRetry(ctx, selected.AgentID, command, agentParams)
		if err != nil || !success {
			detail := resolveDiagnosticCommandFailure(output, err, liveJVMFailureMessage(resourceCode, true), liveJVMFailureMessage(resourceCode, false))
			errs = append(errs, fmt.Sprintf("host=%d: %s", selected.HostID, detail))
			_ = s.AppendDiagnosticStepLog(ctx, &DiagnosticStepLog{
				TaskID:          task.ID,
				TaskStepID:      uintPtr(step.ID),
				NodeExecutionID: uintPtr(node.ID),
				StepCode:        step.Code,
				Level:           DiagnosticLogLevelError,
				EventType:       DiagnosticLogEventTypeFailed,
				Message:         detail,
				CommandSummary:  selected.Role,
				CreatedAt:       timex.Now(),
			})
			if finishErr := s.finishDiagnosticNodeStep(ctx, step, node, DiagnosticTaskStatusFailed, detail); finishErr != nil {
				return finishErr
			}
			continue
		}
		artifact, meta, err := writeLiveJVMResultArtifact(outputDir, output, step.Code, resourceCode, selected)
		if err != nil {
			return err
		}
		state.Artifacts = append(state.Artifacts, artifact)
		message := liveJVMSuccessMessage(resourceCode, meta)
		if meta.Status == "limited" {
			message = bilingualText(
				fmt.Sprintf("%s 受限：%s", liveJVMResourceLabel(resourceCode, true), firstNonEmptyString(meta.Message, meta.ReasonCode)),
				fmt.Sprintf("%s is limited: %s", liveJVMResourceLabel(resourceCode, false), firstNonEmptyString(meta.Message, meta.ReasonCode)),
			)
		}
		if err := s.AppendDiagnosticStepLog(ctx, &DiagnosticStepLog{
			TaskID:          task.ID,
			TaskStepID:      uintPtr(step.ID),
			NodeExecutionID: uintPtr(node.ID),
			StepCode:        step.Code,
			Level:           DiagnosticLogLevelInfo,
			EventType:       DiagnosticLogEventTypeSuccess,
			Message:         message,
			CommandSummary:  firstNonEmptyString(meta.Tool, command),
			CreatedAt:       timex.Now(),
			Metadata: DiagnosticLogMetadata{
				"local_path":  artifact.Path,
				"pid":         meta.PID,
				"reason_code": meta.ReasonCode,
			},
		}); err != nil {
			return err
		}
		if err := s.finishDiagnosticNodeStep(ctx, step, node, DiagnosticTaskStatusSucceeded, message); err != nil {
			return err
		}
		successCount++
	}
	if successCount == 0 {
		return formatDiagnosticAllNodesFailed(
			fmt.Sprintf("全部节点%s采集失败", liveJVMResourceLabel(resourceCode, true)),
			fmt.Sprintf("%s collection failed on all nodes", liveJVMResourceLabel(resourceCode, false)),
			errs,
		)
	}
	return nil
}

func writeLiveJVMResultArtifact(outputDir, raw string, stepCode DiagnosticStepCode, resourceCode DiagnosticResourceCode, selected DiagnosticTaskNodeTarget) (*diagnosticBundleArtifact, *liveJVMResultMeta, error) {
	var decoded any
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
		return nil, nil, fmt.Errorf("decode %s result: %w", resourceCode, err)
	}
	if object, ok := decoded.(map[string]any); ok {
		object["node_id"] = selected.NodeID
		object["host_id"] = selected.HostID
		object["host_name"] = selected.HostName
		object["role"] = selected.Role
		if strings.TrimSpace(selected.PodName) != "" {
			object["pod_name"] = selected.PodName
			object["namespace"] = selected.Namespace
		}
		if resourceCode == DiagnosticResourceVMInfo {
			if rawProps, ok := object["system_properties"].(string); ok && strings.TrimSpace(rawProps) != "" {
				sanitized, redactedCount := sanitizeVMSystemProperties(rawProps)
				object["system_properties"] = sanitized
				if redactedCount > 0 {
					object["system_properties_note"] = fmt.Sprintf("Redacted %d non-allowlisted system property values", redactedCount)
				}
			}
		}
	}
	var meta liveJVMResultMeta
	_ = json.Unmarshal([]byte(raw), &meta)
	indented, err := json.MarshalIndent(decoded, "", "  ")
	if err != nil {
		return nil, nil, err
	}
	safe := []byte(audit.RedactText(string(indented)))
	fileName := fmt.Sprintf("%s-host-%d-%s.json", strings.ReplaceAll(string(resourceCode), "_", "-"), selected.HostID, normalizeDiagnosticFileRole(selected.Role))
	if strings.TrimSpace(selected.PodName) != "" {
		fileName = fmt.Sprintf("%s-%s.json", strings.ReplaceAll(string(resourceCode), "_", "-"), normalizeDiagnosticFileRole(strings.TrimSpace(selected.PodName)))
	}
	localPath := filepath.Join(outputDir, fileName)
	if err := os.WriteFile(localPath, safe, 0o644); err != nil {
		return nil, nil, err
	}
	return &diagnosticBundleArtifact{
		StepCode:  stepCode,
		Category:  string(resourceCode),
		Format:    "json",
		Status:    firstNonEmptyString(meta.Status, "created"),
		Path:      localPath,
		NodeID:    selected.NodeID,
		HostID:    selected.HostID,
		HostName:  selected.HostName,
		SizeBytes: int64(len(safe)),
		Message:   firstNonEmptyString(meta.Message, meta.ReasonCode, meta.Tool),
	}, &meta, nil
}

func sanitizeVMSystemProperties(raw string) (string, int) {
	lines := strings.Split(raw, "\n")
	sanitized := make([]string, 0, len(lines))
	redactedCount := 0
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			sanitized = append(sanitized, line)
			continue
		}
		separator := strings.IndexByte(line, '=')
		if separator < 0 {
			sanitized = append(sanitized, "[REDACTED]")
			redactedCount++
			continue
		}
		key := strings.TrimSpace(line[:separator])
		if isSafeVMSystemPropertyKey(key) {
			sanitized = append(sanitized, line)
			continue
		}
		sanitized = append(sanitized, key+"=[REDACTED]")
		redactedCount++
	}
	return strings.Join(sanitized, "\n"), redactedCount
}

func isSafeVMSystemPropertyKey(key string) bool {
	allowedExact := map[string]struct{}{
		"java.version":         {},
		"java.version.date":    {},
		"java.vendor":          {},
		"java.vendor.url":      {},
		"java.vendor.version":  {},
		"java.home":            {},
		"java.io.tmpdir":       {},
		"file.encoding":        {},
		"file.separator":       {},
		"line.separator":       {},
		"path.separator":       {},
		"user.timezone":        {},
		"user.language":        {},
		"user.country":         {},
		"user.region":          {},
	}
	if _, ok := allowedExact[key]; ok {
		return true
	}
	for _, prefix := range []string{
		"java.vm.",
		"java.runtime.",
		"java.specification.",
		"jdk.",
		"os.",
		"sun.arch.",
		"sun.os.",
		"sun.jnu.",
	} {
		if strings.HasPrefix(key, prefix) {
			return true
		}
	}
	return false
}

func liveJVMResourceLabel(code DiagnosticResourceCode, zh bool) string {
	switch code {
	case DiagnosticResourceThreadCPU:
		if zh {
			return "线程 CPU"
		}
		return "thread CPU"
	case DiagnosticResourceGCStat:
		if zh {
			return "GC 采样"
		}
		return "GC statistics"
	case DiagnosticResourceVMInfo:
		if zh {
			return "JVM 运行参数"
		}
		return "JVM runtime information"
	default:
		if zh {
			return "JVM 诊断"
		}
		return "JVM diagnostics"
	}
}

func liveJVMStartMessage(code DiagnosticResourceCode) string {
	labelZH := liveJVMResourceLabel(code, true)
	labelEN := liveJVMResourceLabel(code, false)
	return bilingualText(fmt.Sprintf("正在采集%s。", labelZH), fmt.Sprintf("Collecting %s.", labelEN))
}

func liveJVMFailureMessage(code DiagnosticResourceCode, zh bool) string {
	label := liveJVMResourceLabel(code, zh)
	if zh {
		return label + "采集失败。"
	}
	return "Failed to collect " + label + "."
}

func liveJVMSuccessMessage(code DiagnosticResourceCode, meta *liveJVMResultMeta) string {
	labelZH := liveJVMResourceLabel(code, true)
	labelEN := liveJVMResourceLabel(code, false)
	if meta != nil && meta.PID > 0 {
		return bilingualText(fmt.Sprintf("%s采集完成，PID %d。", labelZH, meta.PID), fmt.Sprintf("Collected %s for PID %d.", labelEN, meta.PID))
	}
	return bilingualText(labelZH+"采集完成。", "Collected "+labelEN+".")
}
