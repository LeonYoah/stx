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
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/LeonYoah/stx/internal/apps/audit"
	"github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/jvmlive"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/timex"
)

const k8sJDKToolMissingReason = "JDK_TOOL_MISSING"
const k8sExecForbiddenReason = "K8S_EXEC_FORBIDDEN"
const k8sJavaProcessMissingReason = "JAVA_PROCESS_NOT_FOUND"
const k8sShellUnavailableReason = "SHELL_UNAVAILABLE"

const k8sFindSeaTunnelPIDSnippet = `
pid=""
fallback_pid=""
java_count=0
self=$$
for p in /proc/[0-9]*; do
  [ "$p" = "/proc/$self" ] && continue
  cmd=$(tr '\000' ' ' < "$p/cmdline" 2>/dev/null || true)
  case "$cmd" in
    *org.apache.seatunnel.core.starter.seatunnel.SeaTunnelServer*|*SeaTunnelServer*)
      pid=${p#/proc/}
      break
      ;;
  esac
  exe=$(readlink "$p/exe" 2>/dev/null || true)
  is_java=0
  case "$exe" in
    */java) is_java=1 ;;
    *)
      case "$cmd" in
        java\ *|/bin/java\ *|*/bin/java\ *) is_java=1 ;;
      esac
      ;;
  esac
  if [ "$is_java" -eq 1 ]; then
    case "$cmd" in
      *jcmd*|*jstat*|*jstack*|*jmap*) ;;
      *)
        java_count=$((java_count + 1))
        if [ -z "$fallback_pid" ]; then
          fallback_pid=${p#/proc/}
        fi
        ;;
    esac
  fi
done
if [ -z "$pid" ] && [ "$java_count" -eq 1 ]; then
  pid="$fallback_pid"
fi
if [ -z "$pid" ]; then
  echo "JAVA_PROCESS_NOT_FOUND" >&2
  exit 3
fi
`

const k8sThreadCPUScript = k8sFindSeaTunnelPIDSnippet + `
hz=$(getconf CLK_TCK 2>/dev/null || echo 100)
case "$hz" in
  ""|*[!0-9]*|0) hz=100 ;;
esac
uptime_start=$(cut -d' ' -f1 /proc/uptime 2>/dev/null || true)
printf 'PID %s\n' "$pid"
printf 'HZ %s\n' "$hz"
[ -n "$uptime_start" ] && printf 'UPTIME start %s\n' "$uptime_start"
printf 'SNAPSHOT start\n'
for f in /proc/$pid/task/*/stat; do
  tid=${f%/stat}
  tid=${tid##*/}
  stat=$(cat "$f" 2>/dev/null || true)
  [ -n "$stat" ] && printf '%s|%s\n' "$tid" "$stat"
done
sleep "$1"
uptime_end=$(cut -d' ' -f1 /proc/uptime 2>/dev/null || true)
[ -n "$uptime_end" ] && printf 'UPTIME end %s\n' "$uptime_end"
printf 'SNAPSHOT end\n'
for f in /proc/$pid/task/*/stat; do
  tid=${f%/stat}
  tid=${tid##*/}
  stat=$(cat "$f" 2>/dev/null || true)
  [ -n "$stat" ] && printf '%s|%s\n' "$tid" "$stat"
done
`

const k8sJCmdScript = k8sFindSeaTunnelPIDSnippet + `
tool=$(command -v jcmd 2>/dev/null || true)
if [ -z "$tool" ] && [ -n "$JAVA_HOME" ] && [ -x "$JAVA_HOME/bin/jcmd" ]; then
  tool="$JAVA_HOME/bin/jcmd"
fi
if [ -z "$tool" ]; then
  echo "JDK_TOOL_MISSING jcmd" >&2
  exit 44
fi
export LC_ALL=C LANG=C
printf 'PID %s\n' "$pid"
printf 'SECTION version\n'
"$tool" "$pid" VM.version || exit $?
printf '\nSECTION flags\n'
"$tool" "$pid" VM.flags || exit $?
printf '\nSECTION uptime\n'
"$tool" "$pid" VM.uptime || exit $?
printf '\nSECTION command_line\n'
"$tool" "$pid" VM.command_line || exit $?
if [ "$1" = "with_system_properties" ]; then
  printf '\nSECTION system_properties\n'
  if ! "$tool" "$pid" VM.system_properties; then
    printf '\nSECTION system_properties_error\nVM.system_properties failed\n'
  fi
fi
`

const k8sJStatScript = k8sFindSeaTunnelPIDSnippet + `
tool=$(command -v jstat 2>/dev/null || true)
if [ -z "$tool" ] && [ -n "$JAVA_HOME" ] && [ -x "$JAVA_HOME/bin/jstat" ]; then
  tool="$JAVA_HOME/bin/jstat"
fi
if [ -z "$tool" ]; then
  echo "JDK_TOOL_MISSING jstat" >&2
  exit 44
fi
export LC_ALL=C LANG=C
printf 'PID %s\n' "$pid"
"$tool" -J-Duser.language=en -J-Duser.country=US -gccause "$pid" "$1" "$2"
`

const k8sThreadDumpScript = `
jcmd_tool=$(command -v jcmd 2>/dev/null || true)
if [ -z "$jcmd_tool" ] && [ -n "$JAVA_HOME" ] && [ -x "$JAVA_HOME/bin/jcmd" ]; then
  jcmd_tool="$JAVA_HOME/bin/jcmd"
fi
if [ -n "$jcmd_tool" ]; then
  if "$jcmd_tool" "$1" Thread.print -l; then
    exit 0
  fi
fi
jstack_tool=$(command -v jstack 2>/dev/null || true)
if [ -z "$jstack_tool" ] && [ -n "$JAVA_HOME" ] && [ -x "$JAVA_HOME/bin/jstack" ]; then
  jstack_tool="$JAVA_HOME/bin/jstack"
fi
if [ -n "$jstack_tool" ]; then
  "$jstack_tool" -l "$1"
  exit $?
fi
echo "JDK_TOOL_MISSING jcmd/jstack" >&2
exit 44
`

type k8sPodCommandExecutor interface {
	ExecuteK8sPodCommand(ctx context.Context, c *cluster.Cluster, namespace, podName string, command []string) (string, string, error)
}

func (s *Service) executeCollectK8sLiveJVMStep(ctx context.Context, task *DiagnosticTask, step *DiagnosticTaskStep, nodeExecs *diagnosticNodeExecutionIndex, state *diagnosticBundleExecutionState, bundleDir string) error {
	accessor := s.k8sRuntimeAccessor()
	executor, ok := accessor.(k8sPodCommandExecutor)
	if !ok || executor == nil {
		return fmt.Errorf("kubernetes pod exec diagnostics client is unavailable")
	}
	clusterInfo, err := s.resolveTaskCluster(ctx, task, state)
	if err != nil {
		return err
	}
	_, namespace, ok := accessor.ResolveK8sHostAndNamespace(clusterInfo)
	if !ok {
		return fmt.Errorf("kubernetes runtime configuration is unavailable")
	}
	outputDir := filepath.Join(bundleDir, "jvm-live")
	if err := os.MkdirAll(outputDir, 0o755); err != nil {
		return err
	}
	resourceCode, _ := diagnosticResourceForStep(step.Code)
	params := task.Options.ResourceParams.Normalize()
	var successCount int
	var errs []string
	for _, selected := range sortedDiagnosticTaskTargets(task.SelectedNodes) {
		if cancelled, cancelErr := s.cancelDiagnosticTaskAtBoundary(ctx, task.ID); cancelErr != nil || cancelled {
			return cancelErr
		}
		node := nodeExecs.get(selected)
		if node == nil {
			continue
		}
		podName := firstNonEmptyString(selected.PodName, selected.HostName)
		if strings.TrimSpace(podName) == "" {
			continue
		}
		targetNamespace := firstNonEmptyString(selected.Namespace, namespace)
		if err := s.beginDiagnosticNodeStep(ctx, step, node, liveJVMStartMessage(resourceCode)); err != nil {
			return err
		}
		raw, collectErr := s.collectK8sLiveJVMResource(ctx, executor, clusterInfo, targetNamespace, podName, resourceCode, params)
		if collectErr != nil {
			detail := collectErr.Error()
			errs = append(errs, fmt.Sprintf("pod=%s: %s", podName, detail))
			_ = s.AppendDiagnosticStepLog(ctx, &DiagnosticStepLog{
				TaskID:          task.ID,
				TaskStepID:      uintPtr(step.ID),
				NodeExecutionID: uintPtr(node.ID),
				StepCode:        step.Code,
				Level:           DiagnosticLogLevelError,
				EventType:       DiagnosticLogEventTypeFailed,
				Message:         detail,
				CommandSummary:  fmt.Sprintf("k8s://%s/pods/%s", targetNamespace, podName),
				CreatedAt:       timex.Now(),
			})
			if finishErr := s.finishDiagnosticNodeStep(ctx, step, node, DiagnosticTaskStatusFailed, detail); finishErr != nil {
				return finishErr
			}
			continue
		}
		artifact, meta, err := writeLiveJVMResultArtifact(outputDir, raw, step.Code, resourceCode, selected)
		if err != nil {
			return err
		}
		artifact.RemotePath = fmt.Sprintf("k8s://%s/pods/%s", targetNamespace, podName)
		artifact.HostName = podName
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
			CommandSummary:  artifact.RemotePath,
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
			fmt.Sprintf("全部 Pod %s采集失败", liveJVMResourceLabel(resourceCode, true)),
			fmt.Sprintf("%s collection failed on all pods", liveJVMResourceLabel(resourceCode, false)),
			errs,
		)
	}
	return nil
}

func (s *Service) collectK8sLiveJVMResource(ctx context.Context, executor k8sPodCommandExecutor, clusterInfo *cluster.Cluster, namespace, podName string, resourceCode DiagnosticResourceCode, params DiagnosticResourceParams) (string, error) {
	switch resourceCode {
	case DiagnosticResourceThreadCPU:
		return s.collectK8sThreadCPU(ctx, executor, clusterInfo, namespace, podName, params)
	case DiagnosticResourceGCStat:
		return s.collectK8sGCStat(ctx, executor, clusterInfo, namespace, podName, params)
	case DiagnosticResourceVMInfo:
		return s.collectK8sVMInfo(ctx, executor, clusterInfo, namespace, podName, params)
	default:
		return "", fmt.Errorf("unsupported live JVM resource %q", resourceCode)
	}
}

func (s *Service) runK8sDiagnosticShell(ctx context.Context, executor k8sPodCommandExecutor, clusterInfo *cluster.Cluster, namespace, podName, script string, timeout time.Duration, args ...string) (string, string, error) {
	execCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	command := append([]string{"sh", "-c", script, "stx-diag"}, args...)
	stdout, stderr, err := executor.ExecuteK8sPodCommand(execCtx, clusterInfo, namespace, podName, command)
	s.recordK8sPodExecAudit(ctx, clusterInfo, namespace, podName, script, timeout, len(args), stdout, stderr, err)
	return stdout, stderr, err
}

func (s *Service) recordK8sPodExecAudit(ctx context.Context, clusterInfo *cluster.Cluster, namespace, podName, script string, timeout time.Duration, argumentCount int, stdout, stderr string, execErr error) {
	if s == nil || s.auditRepo == nil || clusterInfo == nil {
		return
	}
	metadata := audit.CommandMetadataFromContext(ctx)
	resultStatus := "succeeded"
	if execErr != nil {
		resultStatus = "failed"
	}
	riskLevel := "R0"
	if script == k8sThreadDumpScript {
		riskLevel = "R1"
	}
	var userID *uint
	if metadata.OwnerUserID != 0 {
		owner := uint(metadata.OwnerUserID)
		userID = &owner
	}
	details := audit.AuditDetails{
		"risk_level":        riskLevel,
		"result_status":     resultStatus,
		"client_type":       metadata.ClientType,
		"environment":       normalizeClusterEnvironment(clusterInfo.Environment),
		"namespace":         namespace,
		"pod_name":          podName,
		"timeout_seconds":   int(timeout / time.Second),
		"argument_count":    argumentCount,
		"stdout_bytes":      len(stdout),
		"stderr_bytes":      len(stderr),
		"uses_fixed_script": true,
		"execution_id":      metadata.ExecutionID,
		"request_id":        metadata.RequestID,
	}
	if execErr != nil {
		details["error"] = truncateDiagnosticAuditText(audit.RedactText(firstNonEmptyString(strings.TrimSpace(stderr), execErr.Error())), 300)
	}
	clusterResourceID := fmt.Sprintf("%d/%s/%s", clusterInfo.ID, namespace, podName)
	if err := s.auditRepo.CreateAuditLog(ctx, &audit.AuditLog{
		UserID:       userID,
		Username:     metadata.OwnerUsername,
		Action:       "diagnostics.k8s.pod.exec",
		ResourceType: "kubernetes_pod",
		ResourceID:   clusterResourceID,
		ResourceName: podName,
		RequestID:    metadata.RequestID,
		ExecutionID:  metadata.ExecutionID,
		ClientType:   metadata.ClientType,
		RiskLevel:    riskLevel,
		ResultStatus: resultStatus,
		Details:      details,
	}); err != nil {
		logger.WarnF(ctx, "[Diagnostics] 记录 K8s Pod 执行审计失败: %v", err)
	}
}

func truncateDiagnosticAuditText(value string, limit int) string {
	if limit <= 0 || len(value) <= limit {
		return value
	}
	lastValid := 0
	for idx := range value {
		if idx > limit {
			break
		}
		lastValid = idx
	}
	return value[:lastValid] + "..."
}

func marshalK8sExecutionLimitedResult(code DiagnosticResourceCode, stderr string, execErr error) (string, bool, error) {
	combined := strings.ToLower(strings.TrimSpace(stderr + " " + fmt.Sprint(execErr)))
	reason := ""
	message := ""
	tool := "pods/exec"
	switch {
	case strings.Contains(combined, "forbidden"):
		reason = k8sExecForbiddenReason
		message = "kubernetes pods/exec permission is missing; grant create pods/exec to the STX service account"
	case strings.Contains(combined, "java_process_not_found"):
		reason = k8sJavaProcessMissingReason
		message = "no SeaTunnel Java process was found in the selected pod"
		tool = "procfs"
	case strings.Contains(combined, "executable file not found") || strings.Contains(combined, "\"sh\":"):
		reason = k8sShellUnavailableReason
		message = "POSIX shell sh is unavailable in the container image"
	default:
		return "", false, nil
	}
	payload, err := json.Marshal(map[string]any{
		"status":       "limited",
		"reason_code":  reason,
		"message":      message,
		"tool":         tool,
		"resource":     string(code),
		"stderr":       strings.TrimSpace(audit.RedactText(stderr)),
		"collected_at": time.Now().UTC(),
	})
	if err != nil {
		return "", true, err
	}
	return string(payload), true, nil
}

func (s *Service) collectK8sThreadCPU(ctx context.Context, executor k8sPodCommandExecutor, clusterInfo *cluster.Cluster, namespace, podName string, params DiagnosticResourceParams) (string, error) {
	sleepSec := int(math.Ceil(params.DurationSeconds))
	if sleepSec < 1 {
		sleepSec = 1
	}
	timeout := time.Duration(sleepSec)*time.Second + 20*time.Second
	stdout, stderr, err := s.runK8sDiagnosticShell(ctx, executor, clusterInfo, namespace, podName, k8sThreadCPUScript, timeout, strconv.Itoa(sleepSec))
	if err != nil {
		if payload, limited, marshalErr := marshalK8sExecutionLimitedResult(DiagnosticResourceThreadCPU, stderr, err); limited {
			return payload, marshalErr
		}
		return "", fmt.Errorf("thread cpu sampling failed: %s", strings.TrimSpace(firstNonEmptyString(stderr, err.Error())))
	}
	result, err := parseK8sThreadCPUResult(stdout, params)
	if err != nil {
		return "", err
	}
	if params.WithThreadDump {
		pid := result["pid"].(int)
		dumpStdout, dumpStderr, dumpErr := s.runK8sDiagnosticShell(ctx, executor, clusterInfo, namespace, podName, k8sThreadDumpScript, 2*time.Minute, strconv.Itoa(pid))
		if dumpErr != nil {
			result["status"] = "limited"
			result["thread_dump_included"] = false
			if isK8sJDKToolMissing(dumpStderr, dumpErr) {
				result["reason_code"] = k8sJDKToolMissingReason
				result["message"] = k8sJDKMissingMessage("jcmd", dumpStderr, dumpErr)
			} else {
				result["reason_code"] = "THREAD_DUMP_FAILED"
				result["message"] = k8sJDKMissingMessage("jcmd", dumpStderr, dumpErr)
			}
		} else {
			result["thread_dump_included"] = true
			result["tool"] = "procfs+jcmd"
			rows := decodeThreadCPURows(result["rows"])
			nids := map[string]bool{}
			for _, row := range rows {
				nids[row["nid"].(string)] = true
			}
			stacks := jvmlive.ExtractThreadStacksByNID(dumpStdout, nids)
			for _, row := range rows {
				row["stack"] = stacks[row["nid"].(string)]
			}
			result["rows"] = rows
		}
	}
	payload, err := json.Marshal(result)
	if err != nil {
		return "", err
	}
	return string(payload), nil
}

func (s *Service) collectK8sGCStat(ctx context.Context, executor k8sPodCommandExecutor, clusterInfo *cluster.Cluster, namespace, podName string, params DiagnosticResourceParams) (string, error) {
	timeout := time.Duration(params.IntervalMS*params.Count)*time.Millisecond + 20*time.Second
	stdout, stderr, err := s.runK8sDiagnosticShell(ctx, executor, clusterInfo, namespace, podName, k8sJStatScript, timeout, strconv.Itoa(params.IntervalMS), strconv.Itoa(params.Count))
	if err != nil {
		if payload, limited, marshalErr := marshalK8sExecutionLimitedResult(DiagnosticResourceGCStat, stderr, err); limited {
			return payload, marshalErr
		}
		if isK8sJDKToolMissing(stderr, err) {
			return marshalLimitedK8sLiveResult(DiagnosticResourceGCStat, "jstat", stderr)
		}
		return "", fmt.Errorf("gc statistics sampling failed: %s", strings.TrimSpace(firstNonEmptyString(stderr, err.Error())))
	}
	pid, rawOutput := splitK8sPIDPrefix(stdout)
	samples, sampleErr := jvmlive.ParseGCStatSamples(rawOutput)
	if sampleErr != nil || len(samples) == 0 {
		return "", fmt.Errorf("gc statistics sampling produced no parseable samples")
	}
	result := map[string]any{
		"status":       "created",
		"pid":          pid,
		"tool":         "jstat",
		"interval_ms":  params.IntervalMS,
		"count":        params.Count,
		"raw_output":   rawOutput,
		"samples":      samples,
		"summary":      jvmlive.SummarizeGCStatSamples(samples, params.IntervalMS),
		"collected_at": time.Now().UTC(),
	}
	payload, err := json.Marshal(result)
	if err != nil {
		return "", err
	}
	return string(payload), nil
}

func (s *Service) collectK8sVMInfo(ctx context.Context, executor k8sPodCommandExecutor, clusterInfo *cluster.Cluster, namespace, podName string, params DiagnosticResourceParams) (string, error) {
	mode := "without_system_properties"
	if params.IncludeSystemProperties {
		mode = "with_system_properties"
	}
	stdout, stderr, err := s.runK8sDiagnosticShell(ctx, executor, clusterInfo, namespace, podName, k8sJCmdScript, 45*time.Second, mode)
	if err != nil {
		if payload, limited, marshalErr := marshalK8sExecutionLimitedResult(DiagnosticResourceVMInfo, stderr, err); limited {
			return payload, marshalErr
		}
		if isK8sJDKToolMissing(stderr, err) {
			return marshalLimitedK8sLiveResult(DiagnosticResourceVMInfo, "jcmd", stderr)
		}
		return "", fmt.Errorf("jvm runtime information collection failed: %s", strings.TrimSpace(firstNonEmptyString(stderr, err.Error())))
	}
	result := parseK8sVMInfoResult(stdout)
	payload, err := json.Marshal(result)
	if err != nil {
		return "", err
	}
	return string(payload), nil
}

func parseK8sThreadCPUResult(raw string, params DiagnosticResourceParams) (map[string]any, error) {
	pid := 0
	hz := int64(100)
	uptimeStart := 0.0
	uptimeEnd := 0.0
	hasUptimeStart := false
	hasUptimeEnd := false
	section := ""
	before := map[int]jvmlive.ProcThreadStat{}
	after := map[int]jvmlive.ProcThreadStat{}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimRight(line, "\r")
		switch {
		case strings.HasPrefix(line, "PID "):
			pid, _ = strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "PID ")))
		case strings.HasPrefix(line, "HZ "):
			if parsedHZ, err := strconv.ParseInt(strings.TrimSpace(strings.TrimPrefix(line, "HZ ")), 10, 64); err == nil && parsedHZ > 0 {
				hz = parsedHZ
			}
		case strings.HasPrefix(line, "UPTIME start "):
			if v, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimPrefix(line, "UPTIME start ")), 64); err == nil {
				uptimeStart = v
				hasUptimeStart = true
			}
		case strings.HasPrefix(line, "UPTIME end "):
			if v, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimPrefix(line, "UPTIME end ")), 64); err == nil {
				uptimeEnd = v
				hasUptimeEnd = true
			}
		case line == "SNAPSHOT start":
			section = "start"
		case line == "SNAPSHOT end":
			section = "end"
		case strings.Contains(line, "|") && section != "":
			parts := strings.SplitN(line, "|", 2)
			tid, err := strconv.Atoi(strings.TrimSpace(parts[0]))
			if err != nil {
				continue
			}
			stat, err := jvmlive.ParseProcThreadStat(tid, parts[1])
			if err != nil {
				continue
			}
			if section == "start" {
				before[tid] = stat
			} else {
				after[tid] = stat
			}
		}
	}
	if pid <= 0 || len(before) == 0 || len(after) == 0 {
		return nil, fmt.Errorf("thread cpu sampling produced no proc snapshots")
	}
	elapsedSeconds := params.DurationSeconds
	if hasUptimeStart && hasUptimeEnd && uptimeEnd > uptimeStart {
		elapsedSeconds = uptimeEnd - uptimeStart
	}
	if elapsedSeconds <= 0 {
		elapsedSeconds = 1
	}
	parsedRows := make([]jvmlive.ThreadCPURow, 0, len(after))
	for tid, endStat := range after {
		startStat, ok := before[tid]
		if !ok {
			continue
		}
		if startStat.StartTime != 0 && endStat.StartTime != 0 && startStat.StartTime != endStat.StartTime {
			continue
		}
		delta := endStat.TotalJiffies - startStat.TotalJiffies
		if delta < 0 {
			delta = 0
		}
		cpuPercent := float64(delta) * 100 / (elapsedSeconds * float64(hz))
		parsedRows = append(parsedRows, jvmlive.ThreadCPURow{
			TID:             tid,
			NID:             fmt.Sprintf("0x%x", tid),
			Name:            endStat.Name,
			CPUPercent:      jvmlive.RoundFloat(cpuPercent, 2),
			TotalCPUSeconds: jvmlive.RoundFloat(float64(endStat.TotalJiffies)/float64(hz), 3),
			State:           endStat.State,
		})
	}
	jvmlive.SortThreadCPURows(parsedRows, params.SortBy)
	if len(parsedRows) > params.Top {
		parsedRows = parsedRows[:params.Top]
	}
	rows := make([]map[string]any, 0, len(parsedRows))
	for _, row := range parsedRows {
		rows = append(rows, map[string]any{
			"tid":               row.TID,
			"nid":               row.NID,
			"name":              row.Name,
			"cpu_percent":       row.CPUPercent,
			"total_cpu_seconds": row.TotalCPUSeconds,
			"state":             row.State,
		})
	}
	return map[string]any{
		"status":               "created",
		"pid":                  pid,
		"tool":                 "procfs",
		"sampling_mode":        "proc_stat_delta",
		"duration_seconds":     params.DurationSeconds,
		"elapsed_seconds":      jvmlive.RoundFloat(elapsedSeconds, 3),
		"sort_by":              params.SortBy,
		"top":                  params.Top,
		"total_threads":        len(after),
		"thread_dump_included": false,
		"rows":                 rows,
		"collected_at":         time.Now().UTC(),
	}, nil
}

func decodeThreadCPURows(value any) []map[string]any {
	if rows, ok := value.([]map[string]any); ok {
		return rows
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return nil
	}
	var decoded []map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return nil
	}
	return decoded
}

func splitK8sPIDPrefix(raw string) (int, string) {
	lines := strings.Split(strings.TrimSpace(raw), "\n")
	if len(lines) > 0 && strings.HasPrefix(lines[0], "PID ") {
		pid, _ := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(lines[0], "PID ")))
		return pid, strings.Join(lines[1:], "\n")
	}
	return 0, strings.TrimSpace(raw)
}

func parseK8sGCStatSamples(raw string) []jvmlive.GCStatSample {
	samples, _ := jvmlive.ParseGCStatSamples(raw)
	return samples
}

func parseK8sVMInfoResult(raw string) map[string]any {
	pid := 0
	sections := map[string][]string{}
	current := ""
	for _, line := range strings.Split(raw, "\n") {
		if strings.HasPrefix(line, "PID ") {
			pid, _ = strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "PID ")))
			continue
		}
		if strings.HasPrefix(line, "SECTION ") {
			current = strings.TrimSpace(strings.TrimPrefix(line, "SECTION "))
			continue
		}
		if current != "" {
			sections[current] = append(sections[current], line)
		}
	}
	sectionText := func(name string) string {
		return strings.TrimSpace(strings.Join(sections[name], "\n"))
	}
	version := jvmlive.StripJCmdPIDHeader(sectionText("version"))
	flags := jvmlive.RedactJVMText(jvmlive.StripJCmdPIDHeader(sectionText("flags")))
	uptime := jvmlive.StripJCmdPIDHeader(sectionText("uptime"))
	commandLine := jvmlive.RedactJVMText(jvmlive.StripJCmdPIDHeader(sectionText("command_line")))
	systemProperties := sectionText("system_properties")
	systemPropertiesNote := sectionText("system_properties_error")
	summary := jvmlive.SummarizeVMInfo(version, flags, uptime, systemProperties)
	return map[string]any{
		"status":                  "created",
		"pid":                     pid,
		"tool":                    "jcmd",
		"version":                 version,
		"flags":                   flags,
		"uptime":                  uptime,
		"command_line":            commandLine,
		"system_properties":       systemProperties,
		"system_properties_note":  systemPropertiesNote,
		"summary":                 summary,
		"collected_at":            time.Now().UTC(),
		"system_properties_count": countNonEmptyLines(systemProperties),
	}
}

func countNonEmptyLines(value string) int {
	if strings.TrimSpace(value) == "" {
		return 0
	}
	count := 0
	for _, line := range strings.Split(value, "\n") {
		if strings.TrimSpace(line) != "" {
			count++
		}
	}
	return count
}

func marshalLimitedK8sLiveResult(code DiagnosticResourceCode, tool, stderr string) (string, error) {
	result := map[string]any{
		"status":       "limited",
		"reason_code":  k8sJDKToolMissingReason,
		"message":      fmt.Sprintf("%s is unavailable in the container image; use a full JDK image or install JDK tools", tool),
		"tool":         tool,
		"resource":     string(code),
		"stderr":       strings.TrimSpace(audit.RedactText(stderr)),
		"collected_at": time.Now().UTC(),
	}
	payload, err := json.Marshal(result)
	if err != nil {
		return "", err
	}
	return string(payload), nil
}

func isK8sJDKToolMissing(stderr string, err error) bool {
	combined := stderr + " " + fmt.Sprint(err)
	return strings.Contains(combined, k8sJDKToolMissingReason)
}

func k8sJDKMissingMessage(tool, stderr string, err error) string {
	if isK8sJDKToolMissing(stderr, err) {
		return fmt.Sprintf("%s is unavailable in the container image; use a full JDK image or install JDK tools", tool)
	}
	return strings.TrimSpace(firstNonEmptyString(stderr, fmt.Sprint(err)))
}
