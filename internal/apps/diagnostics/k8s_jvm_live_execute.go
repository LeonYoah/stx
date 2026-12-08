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
	"strconv"
	"strings"
	"time"

	"github.com/LeonYoah/stx/internal/apps/audit"
	"github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/timex"
)

const k8sJDKToolMissingReason = "JDK_TOOL_MISSING"
const k8sExecForbiddenReason = "K8S_EXEC_FORBIDDEN"
const k8sJavaProcessMissingReason = "JAVA_PROCESS_NOT_FOUND"

const k8sFindJavaPIDScript = `
pid=""
self=$$
for p in /proc/[0-9]*; do
  [ "$p" = "/proc/$self" ] && continue
  exe=$(readlink "$p/exe" 2>/dev/null || true)
  case "$exe" in
    */java) pid=${p#/proc/}; break ;;
  esac
done
if [ -z "$pid" ]; then
  for p in /proc/[0-9]*; do
    [ "$p" = "/proc/$self" ] && continue
    cmd=$(tr '\000' ' ' < "$p/cmdline" 2>/dev/null || true)
    case "$cmd" in
      java\ *|/bin/java\ *|*/bin/java\ *) pid=${p#/proc/}; break ;;
    esac
  done
fi
if [ -z "$pid" ]; then
  echo "JAVA_PROCESS_NOT_FOUND" >&2
  exit 3
fi
printf '%s\n' "$pid"
`

const k8sThreadCPUScript = `
pid=""
self=$$
for p in /proc/[0-9]*; do
  [ "$p" = "/proc/$self" ] && continue
  exe=$(readlink "$p/exe" 2>/dev/null || true)
  case "$exe" in
    */java) pid=${p#/proc/}; break ;;
  esac
done
if [ -z "$pid" ]; then
  for p in /proc/[0-9]*; do
    [ "$p" = "/proc/$self" ] && continue
    cmd=$(tr '\000' ' ' < "$p/cmdline" 2>/dev/null || true)
    case "$cmd" in
      java\ *|/bin/java\ *|*/bin/java\ *) pid=${p#/proc/}; break ;;
    esac
  done
fi
if [ -z "$pid" ]; then
  echo "JAVA_PROCESS_NOT_FOUND" >&2
  exit 3
fi
hz=$(getconf CLK_TCK 2>/dev/null || echo 100)
printf 'PID %s\n' "$pid"
printf 'HZ %s\n' "$hz"
printf 'SNAPSHOT start\n'
for f in /proc/$pid/task/*/stat; do
  tid=${f%/stat}
  tid=${tid##*/}
  stat=$(cat "$f" 2>/dev/null || true)
  [ -n "$stat" ] && printf '%s|%s\n' "$tid" "$stat"
done
sleep "$1"
printf 'SNAPSHOT end\n'
for f in /proc/$pid/task/*/stat; do
  tid=${f%/stat}
  tid=${tid##*/}
  stat=$(cat "$f" 2>/dev/null || true)
  [ -n "$stat" ] && printf '%s|%s\n' "$tid" "$stat"
done
`

const k8sJCmdScript = `
pid=""
self=$$
for p in /proc/[0-9]*; do
  [ "$p" = "/proc/$self" ] && continue
  exe=$(readlink "$p/exe" 2>/dev/null || true)
  case "$exe" in
    */java) pid=${p#/proc/}; break ;;
  esac
done
if [ -z "$pid" ]; then
  for p in /proc/[0-9]*; do
    [ "$p" = "/proc/$self" ] && continue
    cmd=$(tr '\000' ' ' < "$p/cmdline" 2>/dev/null || true)
    case "$cmd" in
      java\ *|/bin/java\ *|*/bin/java\ *) pid=${p#/proc/}; break ;;
    esac
  done
fi
if [ -z "$pid" ]; then
  echo "JAVA_PROCESS_NOT_FOUND" >&2
  exit 3
fi
tool=$(command -v jcmd 2>/dev/null || true)
if [ -z "$tool" ] && [ -n "$JAVA_HOME" ] && [ -x "$JAVA_HOME/bin/jcmd" ]; then
  tool="$JAVA_HOME/bin/jcmd"
fi
if [ -z "$tool" ]; then
  echo "JDK_TOOL_MISSING jcmd" >&2
  exit 44
fi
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
  "$tool" "$pid" VM.system_properties || exit $?
fi
`

const k8sJStatScript = `
pid=""
self=$$
for p in /proc/[0-9]*; do
  [ "$p" = "/proc/$self" ] && continue
  exe=$(readlink "$p/exe" 2>/dev/null || true)
  case "$exe" in
    */java) pid=${p#/proc/}; break ;;
  esac
done
if [ -z "$pid" ]; then
  for p in /proc/[0-9]*; do
    [ "$p" = "/proc/$self" ] && continue
    cmd=$(tr '\000' ' ' < "$p/cmdline" 2>/dev/null || true)
    case "$cmd" in
      java\ *|/bin/java\ *|*/bin/java\ *) pid=${p#/proc/}; break ;;
    esac
  done
fi
if [ -z "$pid" ]; then
  echo "JAVA_PROCESS_NOT_FOUND" >&2
  exit 3
fi
tool=$(command -v jstat 2>/dev/null || true)
if [ -z "$tool" ] && [ -n "$JAVA_HOME" ] && [ -x "$JAVA_HOME/bin/jstat" ]; then
  tool="$JAVA_HOME/bin/jstat"
fi
if [ -z "$tool" ]; then
  echo "JDK_TOOL_MISSING jstat" >&2
  exit 44
fi
printf 'PID %s\n' "$pid"
"$tool" -gccause "$pid" "$1" "$2"
`

const k8sThreadDumpScript = `
tool=$(command -v jcmd 2>/dev/null || true)
if [ -z "$tool" ] && [ -n "$JAVA_HOME" ] && [ -x "$JAVA_HOME/bin/jcmd" ]; then
  tool="$JAVA_HOME/bin/jcmd"
fi
if [ -z "$tool" ]; then
  echo "JDK_TOOL_MISSING jcmd" >&2
  exit 44
fi
"$tool" "$1" Thread.print -l
`

type k8sPodCommandExecutor interface {
	ExecuteK8sPodCommand(ctx context.Context, c *cluster.Cluster, namespace, podName string, command []string) (string, string, error)
}

type k8sLiveThreadCPUStat struct {
	tid          int
	name         string
	state        string
	totalJiffies int64
}

type k8sLiveGCStatSample struct {
	Index int     `json:"index"`
	S0    float64 `json:"s0"`
	S1    float64 `json:"s1"`
	E     float64 `json:"e"`
	O     float64 `json:"o"`
	M     float64 `json:"m"`
	CCS   float64 `json:"ccs"`
	YGC   int64   `json:"ygc"`
	YGCT  float64 `json:"ygct"`
	FGC   int64   `json:"fgc"`
	FGCT  float64 `json:"fgct"`
	LGCC  string  `json:"lgcc"`
	GCC   string  `json:"gcc"`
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
		return "", fmt.Errorf("unsupported kubernetes live JVM resource %q", resourceCode)
	}
}

func (s *Service) runK8sDiagnosticShell(ctx context.Context, executor k8sPodCommandExecutor, clusterInfo *cluster.Cluster, namespace, podName, script string, timeout time.Duration, args ...string) (string, string, error) {
	execCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	command := []string{"sh", "-c", script, "stx-diagnostics"}
	command = append(command, args...)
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
		details["error"] = truncateDiagnosticAuditText(audit.RedactText(execErr.Error()), 300)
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
	return value[:limit] + "..."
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
		message = "no Java process was found in the selected pod"
		tool = "procfs"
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
	duration := strconv.FormatFloat(params.DurationSeconds, 'f', -1, 64)
	stdout, stderr, err := s.runK8sDiagnosticShell(ctx, executor, clusterInfo, namespace, podName, k8sThreadCPUScript, time.Duration(params.DurationSeconds*float64(time.Second))+20*time.Second, duration)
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
			if !isK8sJDKToolMissing(dumpStderr, dumpErr) {
				return "", fmt.Errorf("thread dump collection failed: %s", strings.TrimSpace(firstNonEmptyString(dumpStderr, dumpErr.Error())))
			}
			result["status"] = "limited"
			result["reason_code"] = k8sJDKToolMissingReason
			result["message"] = k8sJDKMissingMessage("jcmd", dumpStderr, dumpErr)
		} else {
			result["thread_dump_included"] = true
			result["tool"] = "procfs+jcmd"
			rows := decodeThreadCPURows(result["rows"])
			nids := map[string]bool{}
			for _, row := range rows {
				nids[row["nid"].(string)] = true
			}
			stacks := extractK8sThreadStacksByNID(dumpStdout, nids)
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
	samples := parseK8sGCStatSamples(rawOutput)
	result := map[string]any{
		"status":       "created",
		"pid":          pid,
		"tool":         "jstat",
		"interval_ms":  params.IntervalMS,
		"count":        params.Count,
		"raw_output":   rawOutput,
		"samples":      samples,
		"summary":      summarizeK8sGCStatSamples(samples, params.IntervalMS),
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
	section := ""
	before := map[int]k8sLiveThreadCPUStat{}
	after := map[int]k8sLiveThreadCPUStat{}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimRight(line, "\r")
		switch {
		case strings.HasPrefix(line, "PID "):
			pid, _ = strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "PID ")))
		case strings.HasPrefix(line, "HZ "):
			hz, _ = strconv.ParseInt(strings.TrimSpace(strings.TrimPrefix(line, "HZ ")), 10, 64)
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
			stat, err := parseK8sLiveProcStat(tid, parts[1])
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
	rows := make([]map[string]any, 0, len(after))
	for tid, endStat := range after {
		startStat, ok := before[tid]
		if !ok {
			continue
		}
		delta := endStat.totalJiffies - startStat.totalJiffies
		if delta < 0 {
			delta = 0
		}
		cpuPercent := float64(delta) * 100 / (params.DurationSeconds * float64(hz))
		rows = append(rows, map[string]any{
			"tid":               tid,
			"nid":               fmt.Sprintf("0x%x", tid),
			"name":              endStat.name,
			"cpu_percent":       roundK8sFloat(cpuPercent, 2),
			"total_cpu_seconds": roundK8sFloat(float64(endStat.totalJiffies)/float64(hz), 3),
			"state":             endStat.state,
		})
	}
	sortK8sThreadCPURows(rows, params.SortBy)
	if len(rows) > params.Top {
		rows = rows[:params.Top]
	}
	return map[string]any{
		"status":               "created",
		"pid":                  pid,
		"tool":                 "procfs",
		"duration_seconds":     params.DurationSeconds,
		"top":                  params.Top,
		"thread_dump_included": false,
		"sort_by":              firstNonEmptyString(params.SortBy, "cpu_percent"),
		"rows":                 rows,
		"collected_at":         time.Now().UTC(),
	}, nil
}

func sortK8sThreadCPURows(rows []map[string]any, sortBy string) {
	sort.SliceStable(rows, func(i, j int) bool {
		cpuPercentI := rows[i]["cpu_percent"].(float64)
		cpuPercentJ := rows[j]["cpu_percent"].(float64)
		totalI := rows[i]["total_cpu_seconds"].(float64)
		totalJ := rows[j]["total_cpu_seconds"].(float64)
		if sortBy == "cpu_time" {
			if totalI != totalJ {
				return totalI > totalJ
			}
			if cpuPercentI != cpuPercentJ {
				return cpuPercentI > cpuPercentJ
			}
			return rows[i]["tid"].(int) < rows[j]["tid"].(int)
		}
		if cpuPercentI != cpuPercentJ {
			return cpuPercentI > cpuPercentJ
		}
		if totalI != totalJ {
			return totalI > totalJ
		}
		return rows[i]["tid"].(int) < rows[j]["tid"].(int)
	})
}

func parseK8sLiveProcStat(tid int, content string) (k8sLiveThreadCPUStat, error) {
	open := strings.IndexByte(content, '(')
	closeIdx := strings.LastIndexByte(content, ')')
	if open < 0 || closeIdx <= open {
		return k8sLiveThreadCPUStat{}, fmt.Errorf("invalid proc stat format")
	}
	name := content[open+1 : closeIdx]
	fields := strings.Fields(strings.TrimSpace(content[closeIdx+1:]))
	if len(fields) < 13 {
		return k8sLiveThreadCPUStat{}, fmt.Errorf("invalid proc stat field count")
	}
	utime, err := strconv.ParseInt(fields[11], 10, 64)
	if err != nil {
		return k8sLiveThreadCPUStat{}, err
	}
	stime, err := strconv.ParseInt(fields[12], 10, 64)
	if err != nil {
		return k8sLiveThreadCPUStat{}, err
	}
	return k8sLiveThreadCPUStat{tid: tid, name: name, state: fields[0], totalJiffies: utime + stime}, nil
}

func decodeThreadCPURows(value any) []map[string]any {
	rows := []map[string]any{}
	items, ok := value.([]map[string]any)
	if ok {
		return items
	}
	generic, ok := value.([]any)
	if !ok {
		if typed, typedOK := value.([]map[string]any); typedOK {
			return typed
		}
		return rows
	}
	for _, item := range generic {
		if row, ok := item.(map[string]any); ok {
			rows = append(rows, row)
		}
	}
	return rows
}

func extractK8sThreadStacksByNID(dump string, wanted map[string]bool) map[string]string {
	result := map[string]string{}
	if strings.TrimSpace(dump) == "" || len(wanted) == 0 {
		return result
	}
	lines := strings.Split(dump, "\n")
	currentNID := ""
	var current []string
	flush := func() {
		if currentNID != "" && wanted[strings.ToLower(currentNID)] && len(current) > 0 {
			result[currentNID] = strings.TrimSpace(strings.Join(current, "\n"))
		}
		currentNID = ""
		current = nil
	}
	for _, line := range lines {
		if strings.HasPrefix(line, "\"") {
			flush()
			if idx := strings.Index(line, "nid="); idx >= 0 {
				nid := line[idx+4:]
				if end := strings.IndexAny(nid, " \t"); end >= 0 {
					nid = nid[:end]
				}
				currentNID = strings.ToLower(strings.TrimSpace(nid))
				current = append(current, line)
			}
			continue
		}
		if currentNID != "" {
			current = append(current, line)
		}
	}
	flush()
	return result
}

func splitK8sPIDPrefix(raw string) (int, string) {
	lines := strings.Split(raw, "\n")
	if len(lines) == 0 || !strings.HasPrefix(lines[0], "PID ") {
		return 0, raw
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(lines[0], "PID ")))
	return pid, strings.Join(lines[1:], "\n")
}

func parseK8sGCStatSamples(raw string) []k8sLiveGCStatSample {
	lines := strings.Split(raw, "\n")
	samples := make([]k8sLiveGCStatSample, 0, len(lines))
	lgccStart := -1
	gccStart := -1
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "S0") && strings.Contains(line, "LGCC") {
			lgccStart = strings.Index(line, "LGCC")
			gccStart = strings.LastIndex(line, "GCC")
			continue
		}
		if lgccStart < 0 || gccStart <= lgccStart || len(line) <= lgccStart {
			continue
		}
		numericFields := strings.Fields(line[:lgccStart])
		if len(numericFields) < 10 {
			continue
		}
		lgccEnd := gccStart
		if len(line) < lgccEnd {
			lgccEnd = len(line)
		}
		gccText := ""
		if len(line) > gccStart {
			gccText = strings.TrimSpace(line[gccStart:])
		}
		samples = append(samples, k8sLiveGCStatSample{
			Index: len(samples) + 1,
			S0:    parseK8sFloat(numericFields[0]),
			S1:    parseK8sFloat(numericFields[1]),
			E:     parseK8sFloat(numericFields[2]),
			O:     parseK8sFloat(numericFields[3]),
			M:     parseK8sFloat(numericFields[4]),
			CCS:   parseK8sFloat(numericFields[5]),
			YGC:   parseK8sInt(numericFields[6]),
			YGCT:  parseK8sFloat(numericFields[7]),
			FGC:   parseK8sInt(numericFields[8]),
			FGCT:  parseK8sFloat(numericFields[9]),
			LGCC:  strings.TrimSpace(line[lgccStart:lgccEnd]),
			GCC:   gccText,
		})
	}
	return samples
}

func summarizeK8sGCStatSamples(samples []k8sLiveGCStatSample, intervalMS int) map[string]any {
	latestIndex := len(samples) - 1
	if latestIndex < 0 {
		return map[string]any{"sample_count": 0, "interval_ms": intervalMS}
	}
	latest := samples[latestIndex]
	first := samples[0]
	peakE, peakO, peakM := 0.0, 0.0, 0.0
	for _, sample := range samples {
		if sample.E > peakE {
			peakE = sample.E
		}
		if sample.O > peakO {
			peakO = sample.O
		}
		if sample.M > peakM {
			peakM = sample.M
		}
	}
	return map[string]any{
		"s0": latest.S0, "s1": latest.S1, "e": latest.E, "o": latest.O, "m": latest.M, "ccs": latest.CCS,
		"peak_e": peakE, "peak_o": peakO, "peak_m": peakM,
		"ygc_delta": latest.YGC - first.YGC, "ygct_delta": roundK8sFloat(latest.YGCT-first.YGCT, 3),
		"fgc_delta": latest.FGC - first.FGC, "fgct_delta": roundK8sFloat(latest.FGCT-first.FGCT, 3),
		"last_lgcc": latest.LGCC, "last_gcc": latest.GCC,
		"sample_count": len(samples), "interval_ms": intervalMS, "duration_ms": intervalMS * latestIndex,
	}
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
	systemProperties := sectionText("system_properties")
	summary := map[string]string{}
	for _, line := range strings.Split(systemProperties, "\n") {
		if strings.HasPrefix(line, "java.version=") {
			summary["java_version"] = strings.TrimPrefix(line, "java.version=")
		}
		if strings.HasPrefix(line, "java.home=") {
			summary["java_home"] = strings.TrimPrefix(line, "java.home=")
		}
		if strings.HasPrefix(line, "java.vm.name=") {
			summary["java_vm_name"] = strings.TrimPrefix(line, "java.vm.name=")
		}
	}
	version := stripK8sJCmdPIDHeader(sectionText("version"))
	if versionText := summarizeK8sJVMVersion(version); versionText != "" {
		summary["java_version"] = versionText
	}
	flags := stripK8sJCmdPIDHeader(sectionText("flags"))
	for _, token := range strings.Fields(flags) {
		switch {
		case strings.HasPrefix(token, "-Xmx"):
			summary["xmx"] = strings.TrimPrefix(token, "-Xmx")
		case strings.HasPrefix(token, "-Xms"):
			summary["xms"] = strings.TrimPrefix(token, "-Xms")
		case strings.HasPrefix(token, "-XX:MaxHeapSize="):
			if summary["xmx"] == "" {
				summary["xmx"] = formatK8sJVMHeapBytes(strings.TrimPrefix(token, "-XX:MaxHeapSize="))
			}
		case strings.HasPrefix(token, "-XX:InitialHeapSize="):
			if summary["xms"] == "" {
				summary["xms"] = formatK8sJVMHeapBytes(strings.TrimPrefix(token, "-XX:InitialHeapSize="))
			}
		case strings.HasPrefix(token, "-XX:+Use") && strings.HasSuffix(token, "GC"):
			summary["gc_algorithm"] = strings.TrimSuffix(strings.TrimPrefix(token, "-XX:+Use"), "GC")
		}
	}
	uptime := stripK8sJCmdPIDHeader(sectionText("uptime"))
	if uptime != "" {
		summary["uptime"] = uptime
	}
	return map[string]any{
		"status":                  "created",
		"pid":                     pid,
		"tool":                    "jcmd",
		"version":                 version,
		"flags":                   flags,
		"uptime":                  uptime,
		"command_line":            stripK8sJCmdPIDHeader(sectionText("command_line")),
		"system_properties":       systemProperties,
		"system_properties_note":  "",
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

func stripK8sJCmdPIDHeader(output string) string {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	if len(lines) > 0 {
		first := strings.TrimSpace(lines[0])
		if strings.HasSuffix(first, ":") {
			if _, err := strconv.Atoi(strings.TrimSuffix(first, ":")); err == nil {
				lines = lines[1:]
			}
		}
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

func summarizeK8sJVMVersion(output string) string {
	trimmed := strings.TrimSpace(output)
	if index := strings.Index(trimmed, " version "); index >= 0 {
		return strings.TrimSpace(trimmed[index+len(" version "):])
	}
	return trimmed
}

func marshalLimitedK8sLiveResult(code DiagnosticResourceCode, tool, stderr string) (string, error) {
	result := map[string]any{
		"status":       "limited",
		"reason_code":  k8sJDKToolMissingReason,
		"message":      fmt.Sprintf("%s is unavailable in the container image; use a full JDK image or install JDK tools", tool),
		"tool":         tool,
		"resource":     string(code),
		"stderr":       strings.TrimSpace(stderr),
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

func parseK8sFloat(value string) float64 {
	parsed, _ := strconv.ParseFloat(strings.TrimSpace(value), 64)
	return parsed
}

func parseK8sInt(value string) int64 {
	parsed, _ := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	return parsed
}

func roundK8sFloat(value float64, places int) float64 {
	factor := 1.0
	for i := 0; i < places; i++ {
		factor *= 10
	}
	return float64(int(value*factor+0.5)) / factor
}

func formatK8sJVMHeapBytes(raw string) string {
	trimmed := strings.TrimSpace(raw)
	bytes, err := strconv.ParseInt(trimmed, 10, 64)
	if err != nil || bytes <= 0 {
		return trimmed
	}
	const (
		kib = int64(1024)
		mib = 1024 * kib
		gib = 1024 * mib
	)
	switch {
	case bytes%gib == 0:
		return fmt.Sprintf("%dg", bytes/gib)
	case bytes%mib == 0:
		return fmt.Sprintf("%dm", bytes/mib)
	case bytes%kib == 0:
		return fmt.Sprintf("%dk", bytes/kib)
	default:
		return trimmed
	}
}
