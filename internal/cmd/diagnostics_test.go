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

package cmd

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	cliConfig "github.com/LeonYoah/stx/internal/cli/config"
	clioutput "github.com/LeonYoah/stx/internal/cli/output"
	"github.com/spf13/cobra"
)

func TestDiagnosticsInspectionRunBuildsSecureRequest(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/api/v1/capabilities" {
			writeDiagnosticsCapability(t, writer, "diagnostics.inspection.run", "normal")
			return
		}
		if request.Method != http.MethodPost || request.URL.Path != "/api/v1/diagnostics/inspections" {
			t.Fatalf("立即巡检请求错误 / inspection request is incorrect: %s %s", request.Method, request.URL.Path)
		}
		assertDiagnosticsSafetyHeaders(t, request, "inspection-run-key")
		var body map[string]any
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Fatalf("读取立即巡检正文失败 / decoding inspection body failed: %v", err)
		}
		if body["cluster_id"] != float64(6) || body["trigger_source"] != "manual" || body["lookback_minutes"] != float64(30) || body["error_threshold"] != float64(2) {
			t.Fatalf("立即巡检正文错误 / inspection body is incorrect: %#v", body)
		}
		writeDiagnosticsTaskResponse(t, writer, map[string]any{"report": map[string]any{"id": 31, "status": "completed"}})
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	stdout, stderr, exitCode := runDiagnosticsCommand(t, store, "diagnostics", "inspection", "run", "--cluster-id", "6", "--lookback-minutes", "30", "--error-threshold", "2", "--confirm", "--idempotency-key", "inspection-run-key")
	if exitCode != int(clioutput.ExitSuccess) || !strings.Contains(stdout, `"next_command":"stx diagnostics inspection get 31"`) {
		t.Fatalf("立即巡检命令失败 / inspection command failed: code=%d stdout=%s stderr=%s", exitCode, stdout, stderr)
	}
}

func TestDiagnosticsAutoPolicyCreateBuildsConditionsAndResources(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/api/v1/capabilities" {
			writeDiagnosticsCapability(t, writer, "diagnostics.auto-policy.create", "normal")
			return
		}
		if request.Method != http.MethodPost || request.URL.Path != "/api/v1/diagnostics/auto-policies" {
			t.Fatalf("自动巡检策略创建请求错误 / auto-policy create request is incorrect: %s %s", request.Method, request.URL.Path)
		}
		assertDiagnosticsSafetyHeaders(t, request, "auto-policy-create-key")
		var body map[string]any
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Fatalf("读取自动巡检策略正文失败 / decoding auto-policy body failed: %v", err)
		}
		conditions, ok := body["conditions"].([]any)
		if !ok || len(conditions) != 1 || conditions[0].(map[string]any)["template_code"] != "SCHEDULED" {
			t.Fatalf("自动巡检条件错误 / auto-policy conditions are incorrect: %#v", body["conditions"])
		}
		taskOptions, ok := body["task_options"].(map[string]any)
		if !ok || len(taskOptions["selected_resources"].([]any)) != 2 {
			t.Fatalf("自动巡检资源错误 / auto-policy resources are incorrect: %#v", body["task_options"])
		}
		resourceParams, ok := taskOptions["resource_params"].(map[string]any)
		if !ok || resourceParams["duration_seconds"] != 3.5 || resourceParams["top"] != float64(30) || resourceParams["with_thread_dump"] != true || resourceParams["sort_by"] != "cpu_time" || resourceParams["interval_ms"] != float64(2000) || resourceParams["count"] != float64(4) || resourceParams["include_system_properties"] != true {
			t.Fatalf("自动巡检高级资源参数错误 / auto-policy resource params are incorrect: %#v", taskOptions["resource_params"])
		}
		writeDiagnosticsTaskResponse(t, writer, map[string]any{"id": 18, "name": "scheduled-check"})
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	stdout, stderr, exitCode := runDiagnosticsCommand(t, store,
		"diagnostics", "auto-policy", "create", "--cluster-id", "6", "--name", "scheduled-check",
		"--condition", "SCHEDULED", "--resource", "cluster_status", "--resource", "config_files",
		"--duration-seconds", "3.5", "--top", "30", "--with-thread-dump", "--sort-by", "cpu_time", "--interval-ms", "2000", "--count", "4", "--include-system-properties",
		"--confirm", "--idempotency-key", "auto-policy-create-key")
	if exitCode != int(clioutput.ExitSuccess) || !strings.Contains(stdout, `"next_command":"stx diagnostics auto-policy get 18"`) {
		t.Fatalf("自动巡检策略创建失败 / auto-policy create failed: code=%d stdout=%s stderr=%s", exitCode, stdout, stderr)
	}
}

func TestDiagnosticsAutoPolicyUpdatePreservesExplicitFalse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/api/v1/capabilities" {
			writeDiagnosticsCapability(t, writer, "diagnostics.auto-policy.update", "normal")
			return
		}
		if request.Method != http.MethodPut || request.URL.Path != "/api/v1/diagnostics/auto-policies/18" {
			t.Fatalf("自动巡检策略修改请求错误 / auto-policy update request is incorrect: %s %s", request.Method, request.URL.Path)
		}
		assertDiagnosticsSafetyHeaders(t, request, "auto-policy-update-key")
		var body map[string]any
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Fatalf("读取自动巡检策略修改正文失败 / decoding auto-policy update failed: %v", err)
		}
		if enabled, exists := body["enabled"]; !exists || enabled != false {
			t.Fatalf("显式 false 未保留 / explicit false was not preserved: %#v", body)
		}
		writeDiagnosticsTaskResponse(t, writer, map[string]any{"id": 18, "enabled": false})
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	_, stderr, exitCode := runDiagnosticsCommand(t, store, "diagnostics", "auto-policy", "update", "18", "--enabled=false", "--confirm", "--idempotency-key", "auto-policy-update-key")
	if exitCode != int(clioutput.ExitSuccess) {
		t.Fatalf("自动巡检策略修改失败 / auto-policy update failed: code=%d stderr=%s", exitCode, stderr)
	}
}

func TestDiagnosticsTaskStartReturnsExecutionWaitCommand(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/api/v1/capabilities" {
			writeDiagnosticsCapability(t, writer, "diagnostics.task.start", "normal")
			return
		}
		if request.Method != http.MethodPost || request.URL.Path != "/api/v1/diagnostics/tasks/42/start" {
			t.Fatalf("诊断任务启动请求错误 / diagnostics task start request is incorrect: %s %s", request.Method, request.URL.Path)
		}
		assertDiagnosticsSafetyHeaders(t, request, "diagnostic-start-key")
		writeDiagnosticsTaskResponse(t, writer, map[string]any{"id": 42, "status": "running", "execution_id": "exec-42"})
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	stdout, stderr, exitCode := runDiagnosticsCommand(t, store, "diagnostics", "task", "start", "42", "--confirm", "--idempotency-key", "diagnostic-start-key")
	if exitCode != int(clioutput.ExitSuccess) || !strings.Contains(stdout, `"next_command":"stx execution wait exec-42"`) {
		t.Fatalf("诊断任务启动失败 / diagnostics task start failed: code=%d stdout=%s stderr=%s", exitCode, stdout, stderr)
	}
}

func assertDiagnosticsSafetyHeaders(t *testing.T, request *http.Request, idempotencyKey string) {
	t.Helper()
	if request.Header.Get("Idempotency-Key") != idempotencyKey || request.Header.Get("X-STX-Confirm") != "true" {
		t.Fatalf("诊断写请求安全请求头错误 / diagnostics safety headers are incorrect: %#v", request.Header)
	}
}

func TestDiagnosticsTaskCreateDefaultsToReadyWithoutAutoStart(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/api/v1/capabilities" {
			writeDiagnosticsCapabilities(t, writer)
			return
		}
		if request.Method != http.MethodPost || request.URL.Path != "/api/v1/diagnostics/tasks" {
			t.Fatalf("诊断任务创建请求错误 / diagnostics task create request is incorrect: %s %s", request.Method, request.URL.Path)
		}
		if request.Header.Get("Idempotency-Key") != "diagnostic-create-key" || request.Header.Get("X-STX-Confirm") != "true" {
			t.Fatalf("诊断任务安全请求头错误 / diagnostics safety headers are incorrect: %#v", request.Header)
		}
		var body map[string]any
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Fatalf("读取诊断任务正文失败 / decoding diagnostics request failed: %v", err)
		}
		if body["cluster_id"] != float64(6) || body["auto_start"] != false || body["summary"] != "recent errors" {
			t.Fatalf("诊断任务正文错误 / diagnostics request body is incorrect: %#v", body)
		}
		options, ok := body["options"].(map[string]any)
		if !ok || options["include_thread_dump"] != true {
			t.Fatalf("诊断选项错误 / diagnostics options are incorrect: %#v", body["options"])
		}
		resourceParams, ok := options["resource_params"].(map[string]any)
		if !ok || resourceParams["duration_seconds"] != 2.5 || resourceParams["top"] != float64(10) || resourceParams["with_thread_dump"] != true || resourceParams["sort_by"] != "cpu_time" {
			t.Fatalf("诊断高级资源参数错误 / diagnostics resource params are incorrect: %#v", options["resource_params"])
		}
		writeDiagnosticsTaskResponse(t, writer, map[string]any{
			"id":           42,
			"status":       "ready",
			"execution_id": "exec-diagnostic-42",
		})
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	stdout, stderr, exitCode := runDiagnosticsCommand(t, store,
		"diagnostics", "task", "create", "--cluster-id", "6", "--summary", "recent errors",
		"--include-thread-dump", "--duration-seconds", "2.5", "--top", "10", "--with-thread-dump", "--sort-by", "cpu_time",
		"--confirm", "--idempotency-key", "diagnostic-create-key")
	if exitCode != int(clioutput.ExitSuccess) {
		t.Fatalf("创建诊断任务失败 / creating diagnostics task failed: code=%d stdout=%s stderr=%s", exitCode, stdout, stderr)
	}
	if !strings.Contains(stderr, `"event":"warning"`) {
		t.Fatalf("写操作应在 stderr 输出影响提示 / write operation must emit an impact event to stderr: %s", stderr)
	}
	var result map[string]any
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatalf("stdout 不是合法 JSON / stdout is not valid JSON: %v\n%s", err, stdout)
	}
	meta, ok := result["result_meta"].(map[string]any)
	if !ok || meta["next_command"] != "stx diagnostics task get 42" {
		t.Fatalf("缺少诊断任务后续命令 / diagnostics next command is missing: %#v", result["result_meta"])
	}
}

func TestDiagnosticsTaskCreateAcceptsRequestFileAndJVMOptions(t *testing.T) {
	requestFile := filepath.Join(t.TempDir(), "diagnostics-task.json")
	requestBody := `{"cluster_id":6,"trigger_source":"error_group","source_ref":{"error_group_id":12},"node_scope":"related","options":{"include_jvm_dump":true,"jvm_dump_min_free_mb":4096},"auto_start":true}`
	if err := os.WriteFile(requestFile, []byte(requestBody), 0o600); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/api/v1/capabilities" {
			writeDiagnosticsCapabilities(t, writer)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Fatalf("读取 request-file 正文失败 / decoding request-file body failed: %v", err)
		}
		if body["trigger_source"] != "error_group" || body["auto_start"] != true {
			t.Fatalf("request-file 顶层字段错误 / request-file top-level fields are incorrect: %#v", body)
		}
		options, ok := body["options"].(map[string]any)
		if !ok || options["include_jvm_dump"] != true || options["jvm_dump_min_free_mb"] != float64(4096) {
			t.Fatalf("request-file JVM 选项错误 / request-file JVM options are incorrect: %#v", body["options"])
		}
		writeDiagnosticsTaskResponse(t, writer, map[string]any{"id": 43, "status": "running"})
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	_, _, exitCode := runDiagnosticsCommand(t, store, "diagnostics", "task", "create", "--request-file", requestFile, "--confirm")
	if exitCode != int(clioutput.ExitSuccess) {
		t.Fatalf("request-file 创建诊断任务失败 / request-file diagnostics create failed: code=%d", exitCode)
	}
}

func TestDiagnosticsResourceRunSendsSingleResourceRequest(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/api/v1/capabilities" {
			writeDiagnosticsCapability(t, writer, "diagnostics.resource.run", "normal")
			return
		}
		if request.Method != http.MethodPost || request.URL.Path != "/api/v1/diagnostics/resources/thread_dump/run" {
			t.Fatalf("单项诊断资源请求错误 / single-resource request is incorrect: %s %s", request.Method, request.URL.Path)
		}
		if request.Header.Get("Idempotency-Key") != "resource-run-key" || request.Header.Get("X-STX-Confirm") != "true" {
			t.Fatalf("单项诊断资源安全请求头错误 / single-resource safety headers are incorrect: %#v", request.Header)
		}
		var body map[string]any
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Fatalf("读取单项诊断资源正文失败 / decoding single-resource request failed: %v", err)
		}
		if body["cluster_id"] != float64(6) || body["lookback_minutes"] != float64(30) || body["sort_by"] != "cpu_time" {
			t.Fatalf("单项诊断资源正文错误 / single-resource request body is incorrect: %#v", body)
		}
		nodes, ok := body["selected_node_ids"].([]any)
		if !ok || len(nodes) != 1 || nodes[0] != float64(9) {
			t.Fatalf("单项诊断资源节点错误 / single-resource node selection is incorrect: %#v", body["selected_node_ids"])
		}
		writeDiagnosticsTaskResponse(t, writer, map[string]any{
			"id":           43,
			"status":       "running",
			"execution_id": "exec-resource-43",
		})
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	stdout, stderr, exitCode := runDiagnosticsCommand(t, store,
		"diagnostics", "resource", "run", "thread_dump", "--cluster-id", "6", "--node-id", "9",
		"--lookback-minutes", "30", "--sort-by", "cpu_time", "--confirm", "--idempotency-key", "resource-run-key")
	if exitCode != int(clioutput.ExitSuccess) {
		t.Fatalf("执行单项诊断资源失败 / running single diagnostics resource failed: code=%d stdout=%s stderr=%s", exitCode, stdout, stderr)
	}
	var result map[string]any
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatalf("单项诊断资源 stdout 不是合法 JSON / single-resource stdout is not valid JSON: %v", err)
	}
	meta, ok := result["result_meta"].(map[string]any)
	if !ok || meta["next_command"] != "stx execution wait exec-resource-43" {
		t.Fatalf("单项诊断资源后续命令错误 / single-resource next command is incorrect: %#v", result["result_meta"])
	}
}

func TestDiagnosticsResourceRunR0DoesNotRequireConfirmation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/api/v1/capabilities" {
			writeDiagnosticsCapability(t, writer, "diagnostics.resource.run", "normal")
			return
		}
		if request.Header.Get("X-STX-Confirm") != "" {
			t.Fatalf("R0 诊断资源不应发送确认头 / R0 diagnostics resource must not send confirm header: %#v", request.Header)
		}
		if request.Header.Get("Idempotency-Key") == "" {
			t.Fatalf("R0 诊断资源缺少幂等键 / R0 diagnostics resource misses idempotency key: %#v", request.Header)
		}
		if request.Method != http.MethodPost || request.URL.Path != "/api/v1/diagnostics/resources/gc_stat/run" {
			t.Fatalf("R0 诊断资源请求错误 / R0 diagnostics resource request is incorrect: %s %s", request.Method, request.URL.Path)
		}
		var body map[string]any
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Fatalf("R0 请求正文解析失败 / decoding R0 request failed: %v", err)
		}
		pods, ok := body["pod_names"].([]any)
		if !ok || len(pods) != 1 || pods[0] != "seatunnel-worker-0" {
			t.Fatalf("R0 Pod 选择错误 / R0 pod selection is incorrect: %#v", body)
		}
		writeDiagnosticsTaskResponse(t, writer, map[string]any{"id": 43, "status": "running", "execution_id": "exec-resource-43"})
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	_, stderr, exitCode := runDiagnosticsCommand(t, store, "diagnostics", "resource", "run", "gc_stat", "--cluster-id", "6", "--pod", "seatunnel-worker-0")
	if exitCode != int(clioutput.ExitSuccess) {
		t.Fatalf("R0 诊断资源不应要求确认 / R0 diagnostics resource must not require confirmation: code=%d stderr=%s", exitCode, stderr)
	}
}

func TestDiagnosticsResourceRunThreadCPUWithDumpStillRequiresConfirmation(t *testing.T) {
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) { calls++ }))
	defer server.Close()
	store := newExecutionTestStore(t, server.URL, "test-token")
	_, stderr, exitCode := runDiagnosticsCommand(t, store, "diagnostics", "resource", "run", "thread_cpu", "--cluster-id", "6", "--with-thread-dump")
	if exitCode != int(clioutput.ExitConflict) || calls != 0 {
		t.Fatalf("thread_cpu 关联线程栈必须要求确认 / correlated thread dump must require confirmation: code=%d calls=%d stderr=%s", exitCode, calls, stderr)
	}
}

func TestDiagnosticsResourceRunWaitDownloadsAndRendersArtifact(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch request.URL.Path {
		case "/api/v1/capabilities":
			writeDiagnosticsCapability(t, writer, "diagnostics.resource.run", "normal")
		case "/api/v1/diagnostics/resources/thread_cpu/run":
			writeDiagnosticsTaskResponse(t, writer, map[string]any{"id": 43, "status": "running", "execution_id": "exec-resource-43"})
		case "/api/v1/executions/exec-resource-43/wait":
			_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"execution": map[string]any{
				"execution_id": "exec-resource-43", "operation_id": "diagnostics.resource.run", "module_ref": "43", "status": "succeeded", "progress": 100,
			}, "wait_timed_out": false}})
		case "/api/v1/diagnostics/tasks/43/artifacts":
			_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"items": []map[string]any{{"path": "jvm-live/thread-cpu-host-1-worker.json", "name": "thread-cpu-host-1-worker.json"}}}})
		case "/api/v1/diagnostics/tasks/43/files/jvm-live/thread-cpu-host-1-worker.json":
			_, _ = writer.Write([]byte(`{"status":"success","pid":12,"host_name":"worker-a","sort_by":"cpu_time","rows":[{"tid":1,"nid":"0x1","name":"main","cpu_percent":61.4,"total_cpu_seconds":18.25,"state":"RUNNABLE","stack":"at example.Main.run(Main.java:1)"}]}`))
		default:
			t.Fatalf("意外请求 / unexpected request: %s %s", request.Method, request.URL.Path)
		}
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	stdout, stderr, exitCode := runDiagnosticsCommand(t, store, "diagnostics", "resource", "run", "thread_cpu", "--cluster-id", "6", "--wait")
	if exitCode != int(clioutput.ExitSuccess) {
		t.Fatalf("等待并渲染诊断产物失败 / waiting and rendering artifact failed: code=%d stdout=%s stderr=%s", exitCode, stdout, stderr)
	}
	if !strings.Contains(stdout, "0x1") || !strings.Contains(stdout, "61.40%") || !strings.Contains(stdout, "18.25") || !strings.Contains(stdout, "Matched Stack") || !strings.Contains(stdout, "sort_by=cpu_time") {
		t.Fatalf("thread_cpu raw 输出错误 / thread_cpu raw output is incorrect: %s", stdout)
	}
}

func TestDiagnosticsResourceRunRejectsInvalidSortByBeforeNetwork(t *testing.T) {
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) { calls++ }))
	defer server.Close()
	store := newExecutionTestStore(t, server.URL, "test-token")
	_, stderr, exitCode := runDiagnosticsCommand(t, store, "diagnostics", "resource", "run", "thread_cpu", "--cluster-id", "6", "--sort-by", "name")
	if exitCode != int(clioutput.ExitUsage) || calls != 0 {
		t.Fatalf("非法排序口径应在本地拒绝 / invalid sort order must be rejected locally: code=%d calls=%d stderr=%s", exitCode, calls, stderr)
	}
}

func TestDiagnosticsTaskCreateRequiresConfirmationBeforeNetwork(t *testing.T) {
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) { calls++ }))
	defer server.Close()
	store := newExecutionTestStore(t, server.URL, "test-token")
	_, stderr, exitCode := runDiagnosticsCommand(t, store, "diagnostics", "task", "create", "--cluster-id", "6")
	if exitCode != int(clioutput.ExitConflict) || calls != 0 {
		t.Fatalf("缺少确认时不应访问服务 / service must not be called without confirmation: code=%d calls=%d stderr=%s", exitCode, calls, stderr)
	}
}

func TestTroubleshootingMemoryCreateSendsBodyAndSafetyHeaders(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/api/v1/capabilities" {
			writeDiagnosticsCapability(t, writer, "diagnostics.troubleshooting-memory.create", "normal")
			return
		}
		if request.Method != http.MethodPost || request.URL.Path != "/api/v1/diagnostics/troubleshooting-memories" {
			t.Fatalf("排障经验创建请求错误 / troubleshooting memory create request is incorrect: %s %s", request.Method, request.URL.Path)
		}
		if request.Header.Get("Idempotency-Key") != "memory-create-key" || request.Header.Get("X-STX-Confirm") != "true" {
			t.Fatalf("排障经验创建安全请求头错误 / troubleshooting memory create safety headers are incorrect: %#v", request.Header)
		}
		var body map[string]any
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Fatalf("读取排障经验创建正文失败 / decoding troubleshooting memory create body failed: %v", err)
		}
		if body["target_type"] != "error" || body["fingerprint"] != "network-timeout" || body["title"] != "Network timeout" || body["solution"] != "Check connectivity" {
			t.Fatalf("排障经验创建正文错误 / troubleshooting memory create body is incorrect: %#v", body)
		}
		writeDiagnosticsTaskResponse(t, writer, map[string]any{"id": "91", "title": "Network timeout"})
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	stdout, stderr, exitCode := runDiagnosticsCommand(t, store,
		"diagnostics", "troubleshooting-memory", "create",
		"--target-type", "error", "--fingerprint", "network-timeout", "--title", "Network timeout",
		"--solution", "Check connectivity", "--confirm", "--idempotency-key", "memory-create-key")
	if exitCode != int(clioutput.ExitSuccess) {
		t.Fatalf("创建排障经验失败 / creating troubleshooting memory failed: code=%d stdout=%s stderr=%s", exitCode, stdout, stderr)
	}
	var result map[string]any
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatalf("排障经验创建输出不是合法 JSON / troubleshooting memory create output is not valid JSON: %v", err)
	}
	meta := result["result_meta"].(map[string]any)
	if meta["next_command"] != "stx diagnostics troubleshooting-memory get 91" {
		t.Fatalf("排障经验创建后续命令错误 / troubleshooting memory create next command is incorrect: %#v", meta)
	}
}

func TestTroubleshootingMemoryUpdateAcceptsRequestFile(t *testing.T) {
	requestFile := filepath.Join(t.TempDir(), "memory-update.json")
	if err := os.WriteFile(requestFile, []byte(`{"solution":"Updated steps","tags":["network","timeout"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/api/v1/capabilities" {
			writeDiagnosticsCapability(t, writer, "diagnostics.troubleshooting-memory.update", "normal")
			return
		}
		if request.Method != http.MethodPut || request.URL.Path != "/api/v1/diagnostics/troubleshooting-memories/91" {
			t.Fatalf("排障经验修改请求错误 / troubleshooting memory update request is incorrect: %s %s", request.Method, request.URL.Path)
		}
		var body map[string]any
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Fatalf("读取排障经验修改正文失败 / decoding troubleshooting memory update body failed: %v", err)
		}
		if body["solution"] != "Updated steps" {
			t.Fatalf("排障经验修改正文错误 / troubleshooting memory update body is incorrect: %#v", body)
		}
		writeDiagnosticsTaskResponse(t, writer, map[string]any{"id": "91", "solution": "Updated steps"})
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	_, stderr, exitCode := runDiagnosticsCommand(t, store,
		"diagnostics", "troubleshooting-memory", "update", "91", "--request-file", requestFile, "--confirm", "--idempotency-key", "memory-update-key")
	if exitCode != int(clioutput.ExitSuccess) {
		t.Fatalf("修改排障经验失败 / updating troubleshooting memory failed: code=%d stderr=%s", exitCode, stderr)
	}
}

func TestTroubleshootingMemoryWriteRequiresConfirmationBeforeNetwork(t *testing.T) {
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls++ }))
	defer server.Close()
	store := newExecutionTestStore(t, server.URL, "test-token")
	_, stderr, exitCode := runDiagnosticsCommand(t, store,
		"diagnostics", "troubleshooting-memory", "create",
		"--target-type", "error", "--fingerprint", "test", "--title", "test", "--solution", "test")
	if exitCode != int(clioutput.ExitConflict) || calls != 0 {
		t.Fatalf("缺少确认时不应访问服务 / service must not be called without confirmation: code=%d calls=%d stderr=%s", exitCode, calls, stderr)
	}
}

func TestDiagnosticsTaskDownloadsBundleAndReturnsChecksum(t *testing.T) {
	const content = "diagnostic zip content"
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/api/v1/capabilities" {
			writeDiagnosticsCapability(t, writer, "diagnostics.task.bundle.download", "download")
			return
		}
		if request.URL.Path != "/api/v1/diagnostics/tasks/4/bundle" {
			t.Fatalf("诊断包下载路径错误 / diagnostics bundle download path is incorrect: %s", request.URL.Path)
		}
		_, _ = writer.Write([]byte(content))
	}))
	defer server.Close()

	outputFile := filepath.Join(t.TempDir(), "diagnostics-4.zip")
	store := newExecutionTestStore(t, server.URL, "test-token")
	stdout, stderr, exitCode := runDiagnosticsCommand(t, store, "diagnostics", "task", "bundle", "4", "--file", outputFile)
	if exitCode != int(clioutput.ExitSuccess) || strings.TrimSpace(stderr) != "" {
		t.Fatalf("下载诊断包失败 / downloading diagnostics bundle failed: code=%d stdout=%s stderr=%s", exitCode, stdout, stderr)
	}
	if contentBytes, err := os.ReadFile(outputFile); err != nil || string(contentBytes) != content {
		t.Fatalf("诊断包内容错误 / diagnostics bundle content is incorrect: content=%q err=%v", contentBytes, err)
	}
	var result map[string]any
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatalf("诊断下载结果不是合法 JSON / diagnostics download result is not valid JSON: %v", err)
	}
	data, ok := result["data"].(map[string]any)
	if !ok || data["file"] != outputFile || data["size"] != float64(len(content)) || strings.TrimSpace(data["sha256"].(string)) == "" {
		t.Fatalf("诊断下载结果错误 / diagnostics download result is incorrect: %#v", result["data"])
	}
}

func TestDiagnosticsTaskFilePreservesArtifactPath(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/api/v1/capabilities" {
			writeDiagnosticsCapability(t, writer, "diagnostics.task.file.download", "download")
			return
		}
		if request.URL.EscapedPath() != "/api/v1/diagnostics/tasks/4/files/logs/node%201.log" {
			t.Fatalf("诊断文件路径错误 / diagnostics file path is incorrect: path=%s escaped=%s", request.URL.Path, request.URL.EscapedPath())
		}
		_, _ = writer.Write([]byte("node log"))
	}))
	defer server.Close()

	outputFile := filepath.Join(t.TempDir(), "node.log")
	store := newExecutionTestStore(t, server.URL, "test-token")
	_, stderr, exitCode := runDiagnosticsCommand(t, store, "diagnostics", "task", "file", "4", "logs/node 1.log", "--file", outputFile)
	if exitCode != int(clioutput.ExitSuccess) {
		t.Fatalf("下载诊断文件失败 / downloading diagnostics file failed: code=%d stderr=%s", exitCode, stderr)
	}
}

func TestDiagnosticsTaskDownloadRejectsExistingTargetBeforeDownload(t *testing.T) {
	var downloadCalls int
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/api/v1/capabilities" {
			writeDiagnosticsCapability(t, writer, "diagnostics.task.html.download", "download")
			return
		}
		downloadCalls++
	}))
	defer server.Close()

	outputFile := filepath.Join(t.TempDir(), "diagnostics.html")
	if err := os.WriteFile(outputFile, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	store := newExecutionTestStore(t, server.URL, "test-token")
	_, stderr, exitCode := runDiagnosticsCommand(t, store, "diagnostics", "task", "html", "4", "--file", outputFile)
	if exitCode != int(clioutput.ExitConflict) || downloadCalls != 0 {
		t.Fatalf("已存在文件不应被覆盖 / existing file must not be overwritten: code=%d calls=%d stderr=%s", exitCode, downloadCalls, stderr)
	}
}

func TestDiagnosticsTaskFileRejectsParentDirectoryPathBeforeNetwork(t *testing.T) {
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) { calls++ }))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	_, stderr, exitCode := runDiagnosticsCommand(t, store, "diagnostics", "task", "file", "4", "../secret.txt")
	if exitCode != int(clioutput.ExitUsage) || calls != 0 {
		t.Fatalf("目录回退路径不应访问服务 / parent-directory path must not call the service: code=%d calls=%d stderr=%s", exitCode, calls, stderr)
	}
}

func runDiagnosticsCommand(t *testing.T, store *cliConfig.Store, args ...string) (string, string, int) {
	t.Helper()
	storeProvider := func() (*cliConfig.Store, error) { return store, nil }
	root := &cobra.Command{Use: "stx", SilenceUsage: true, SilenceErrors: true}
	clioutput.AddGlobalFlags(root)
	root.AddCommand(newGeneratedCommands(storeProvider)...)
	addDiagnosticsWriteCommands(root, storeProvider)
	var stdout, stderr bytes.Buffer
	exitCode := executeCommand(root, args, &stdout, &stderr)
	return stdout.String(), stderr.String(), exitCode
}

func writeDiagnosticsCapabilities(t *testing.T, writer http.ResponseWriter) {
	writeDiagnosticsCapability(t, writer, "diagnostics.task.create", "normal")
}

func writeDiagnosticsCapability(t *testing.T, writer http.ResponseWriter, operationID, mode string) {
	t.Helper()
	writer.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{
		"operations": []map[string]any{{"operation_id": operationID, "revision": 1, "allowed": true, "mode": mode, "risk": "R0"}},
	}}); err != nil {
		t.Fatalf("写入诊断能力响应失败 / writing diagnostics capabilities failed: %v", err)
	}
}

func writeDiagnosticsTaskResponse(t *testing.T, writer http.ResponseWriter, data map[string]any) {
	t.Helper()
	writer.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(writer).Encode(map[string]any{"data": data}); err != nil {
		t.Fatalf("写入诊断任务响应失败 / writing diagnostics task response failed: %v", err)
	}
}

func TestDiagnosticsTriagePrintsCompactSections(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodGet || request.URL.Path != "/api/v1/diagnostics/triage/6" {
			t.Fatalf("unexpected triage request: %s %s", request.Method, request.URL.Path)
		}
		writeDiagnosticsTaskResponse(t, writer, map[string]any{
			"cluster":      map[string]any{"name": "prod", "status": "running", "deployment_mode": "hybrid", "total_nodes": 2, "online_nodes": 2},
			"nodes":        []map[string]any{{"host_name": "h1", "role": "master", "status": "running", "is_online": true}},
			"alerts":       map[string]any{"firing": 0, "items": []map[string]any{}},
			"events":       []map[string]any{},
			"error_groups": []map[string]any{{"id": 3, "exception_class": "OOM", "occurrence_count": 4}},
			"jobs":         map[string]any{"running": 2, "failed": 1},
			"resources":    map[string]any{"prometheus_available": false, "degraded_reason": "not configured", "signals": []map[string]any{}},
			"degraded":     true, "notes": []string{"prometheus unavailable: not configured"},
		})
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	stdout, stderr, exitCode := runDiagnosticsCommand(t, store, "diagnostics", "triage", "6")
	if exitCode != int(clioutput.ExitSuccess) {
		t.Fatalf("triage failed: code=%d stdout=%s stderr=%s", exitCode, stdout, stderr)
	}
	for _, expected := range []string{"CLUSTER  prod", "ALERTS   none firing", "ERRORS   #3 OOM (4x)", "JOBS     2 running · 1 failed", "METRICS  degraded: not configured"} {
		if !strings.Contains(stdout, expected) {
			t.Fatalf("triage output missing %q: %s", expected, stdout)
		}
	}
}

func TestWriteDiagnosticResourceRawPreservesPlainTextArtifacts(t *testing.T) {
	var buf bytes.Buffer
	stack := "\"main\" #1 prio=5 nid=0x1 runnable\r\n\tjava.lang.Thread.State: RUNNABLE\n\x1b[31mspoof\rhidden\r\n"
	err := writeDiagnosticResourceRaw(&buf, "thread_dump", []diagnosticResourceCollectedResult{
		{Path: "thread-dumps/host-1-worker.txt", Result: stack},
	})
	if err != nil {
		t.Fatalf("writeDiagnosticResourceRaw: %v", err)
	}
	output := buf.String()
	if !strings.Contains(output, "\tjava.lang.Thread.State: RUNNABLE") {
		t.Fatalf("expected thread dump stack text, got: %q", output)
	}
	if strings.Contains(output, "\x1b") || strings.Contains(output, "\r") {
		t.Fatalf("raw terminal control characters must be escaped, got: %q", output)
	}
	if !strings.Contains(output, `\x1b[31mspoof\x0dhidden`) || strings.HasSuffix(strings.TrimRight(output, "\n"), `\x0d`) {
		t.Fatalf("expected escaped control characters without trailing CRLF artifact, got: %q", output)
	}
}

func TestDiagnosticHeapSummaryParsesHotSpotHeapFlags(t *testing.T) {
	got := diagnosticHeapSummary("-XX:InitialHeapSize=268435456 -XX:MaxHeapSize=4294967296 -XX:+UseG1GC")
	if got != "xms=256m xmx=4g (G1)" {
		t.Fatalf("unexpected heap summary: %q", got)
	}
}

func TestDiagnosticsAutoPolicyUpdatePreservesExistingTaskOptions(t *testing.T) {
	var putBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch {
		case request.URL.Path == "/api/v1/capabilities":
			writeDiagnosticsCapability(t, writer, "diagnostics.auto-policy.update", "normal")
		case request.Method == http.MethodGet && request.URL.Path == "/api/v1/diagnostics/auto-policies/18":
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"data": map[string]any{
					"id": 18,
					"task_options": map[string]any{
						"selected_resources": []string{"thread_cpu", "gc_stat"},
						"jvm_dump_min_free_mb": 4096,
						"resource_params": map[string]any{
							"duration_seconds": 5,
							"top":              30,
							"with_thread_dump": true,
						},
					},
				},
			})
		case request.Method == http.MethodPut && request.URL.Path == "/api/v1/diagnostics/auto-policies/18":
			if err := json.NewDecoder(request.Body).Decode(&putBody); err != nil {
				t.Fatalf("decode put body: %v", err)
			}
			_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"id": 18}})
		default:
			t.Fatalf("unexpected request: %s %s", request.Method, request.URL.Path)
		}
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	_, stderr, exitCode := runDiagnosticsCommand(t, store, "diagnostics", "auto-policy", "update", "18", "--sort-by", "cpu_time", "--with-thread-dump=false", "--confirm")
	if exitCode != int(clioutput.ExitSuccess) {
		t.Fatalf("auto-policy update failed: code=%d stderr=%s", exitCode, stderr)
	}
	taskOptions, ok := putBody["task_options"].(map[string]any)
	if !ok {
		t.Fatalf("expected task_options in PUT body, got %#v", putBody)
	}
	selected, ok := taskOptions["selected_resources"].([]any)
	if !ok || len(selected) != 2 || selected[0] != "thread_cpu" || selected[1] != "gc_stat" {
		t.Fatalf("expected existing selected_resources to be preserved, got %#v", taskOptions["selected_resources"])
	}
	params, ok := taskOptions["resource_params"].(map[string]any)
	if !ok || params["sort_by"] != "cpu_time" || params["duration_seconds"] != float64(5) || params["with_thread_dump"] != false {
		t.Fatalf("expected merged resource_params with explicit false override, got %#v", taskOptions["resource_params"])
	}
}

func TestDiagnosticsAutoPolicyUpdateWithResourceDoesNotInheritOldDumpFlags(t *testing.T) {
	var putBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch {
		case request.URL.Path == "/api/v1/capabilities":
			writeDiagnosticsCapability(t, writer, "diagnostics.auto-policy.update", "normal")
		case request.Method == http.MethodPut && request.URL.Path == "/api/v1/diagnostics/auto-policies/18":
			if err := json.NewDecoder(request.Body).Decode(&putBody); err != nil {
				t.Fatalf("decode put body: %v", err)
			}
			_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"id": 18}})
		default:
			t.Fatalf("unexpected request: %s %s", request.Method, request.URL.Path)
		}
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	_, stderr, exitCode := runDiagnosticsCommand(t, store, "diagnostics", "auto-policy", "update", "18", "--resource", "gc_stat", "--count", "5", "--confirm")
	if exitCode != int(clioutput.ExitSuccess) {
		t.Fatalf("auto-policy update failed: code=%d stderr=%s", exitCode, stderr)
	}
	taskOptions, ok := putBody["task_options"].(map[string]any)
	if !ok {
		t.Fatalf("expected task_options in PUT body, got %#v", putBody)
	}
	if _, hasDump := taskOptions["include_jvm_dump"]; hasDump {
		t.Fatalf("explicit --resource update must not inherit include_jvm_dump: %#v", taskOptions)
	}
	if _, hasThread := taskOptions["include_thread_dump"]; hasThread {
		t.Fatalf("explicit --resource update must not inherit include_thread_dump: %#v", taskOptions)
	}
}

func TestDiagnosticResourceConfirmationRequiredFailClosedAllowlist(t *testing.T) {
	if diagnosticResourceConfirmationRequired("vm_info", nil) {
		t.Fatal("vm_info should be safe without explicit confirmation")
	}
	if !diagnosticResourceConfirmationRequired("unknown_future_probe", nil) {
		t.Fatal("unknown resource must fail closed and require confirmation")
	}
	if !diagnosticResourceConfirmationRequired("thread_cpu", map[string]any{"with_thread_dump": true}) {
		t.Fatal("thread_cpu with thread dump must require confirmation")
	}
}

func TestValidatePreviewableDiagnosticArtifactBlocksBinaryAndLargeFiles(t *testing.T) {
	if err := validatePreviewableDiagnosticArtifact("9", diagnosticArtifactListItem{Path: "jvm-dumps/heap.hprof", Size: 128}); err == nil {
		t.Fatal("expected .hprof artifact to be blocked from stdout")
	}
	if err := validatePreviewableDiagnosticArtifact("9", diagnosticArtifactListItem{Path: "logs/huge.log", MediaType: "text/plain", Size: maxDiagnosticCLIArtifactBytes + 1}); err == nil {
		t.Fatal("expected >1MiB artifact to be blocked from stdout")
	}
	if err := validatePreviewableDiagnosticArtifact("9", diagnosticArtifactListItem{Path: "jvm-live/vm-info-node-1-host-2-worker.json", MediaType: "application/json", Size: 512}); err != nil {
		t.Fatalf("expected small json artifact to be allowed, got: %v", err)
	}
}

func TestWriteDiagnosticVMInfoRawAndMultiTargetThreadCPU(t *testing.T) {
	var vmBuf bytes.Buffer
	err := writeDiagnosticVMInfoRaw(&vmBuf, map[string]any{
		"summary":                map[string]any{"java_version": "17.0.13", "java_home": "/opt/jdk"},
		"system_properties_note": "Redacted 1 property",
		"system_properties":      "java.version=17.0.13\x1b[31m",
	})
	if err != nil {
		t.Fatalf("writeDiagnosticVMInfoRaw: %v", err)
	}
	vmOut := vmBuf.String()
	if !strings.Contains(vmOut, "PROPS    Redacted 1 property") || !strings.Contains(vmOut, "java.version=17.0.13\\x1b[31m") {
		t.Fatalf("unexpected vm_info raw output: %q", vmOut)
	}

	var cpuBuf bytes.Buffer
	err = writeDiagnosticThreadCPUTable(&cpuBuf, []diagnosticResourceCollectedResult{
		{Path: "jvm-live/a.json", Result: map[string]any{"host_name": "node-a", "rows": []any{map[string]any{"tid": 1, "nid": "0x1", "cpu_percent": 90.0, "total_cpu_seconds": 1.2, "state": "RUNNABLE", "name": "worker", "stack": "at Foo.bar()"}}}},
		{Path: "jvm-live/b.json", Result: map[string]any{"host_name": "node-b", "rows": []any{map[string]any{"tid": 2, "nid": "0x2", "cpu_percent": 10.0, "total_cpu_seconds": 0.2, "state": "WAITING", "name": "idle"}}}},
	}, true)
	if err != nil {
		t.Fatalf("writeDiagnosticThreadCPUTable: %v", err)
	}
	cpuOut := cpuBuf.String()
	if !strings.Contains(cpuOut, "TARGET") || !strings.Contains(cpuOut, "node-a") || !strings.Contains(cpuOut, "Matched Stack for Top #1 (node-a") {
		t.Fatalf("expected multi-target TARGET column and stack label, got: %q", cpuOut)
	}
}

func TestClusterK8sPodLogsRejectsNegativeFlagsAndInvalidTriageID(t *testing.T) {
	store := newExecutionTestStore(t, "http://127.0.0.1:1", "test-token")
	_, _, exitCode := runClusterCommand(t, store, "cluster", "k8s-pod-logs", "9", "pod-0", "--tail-lines", "-1")
	if exitCode == int(clioutput.ExitSuccess) {
		t.Fatal("expected negative --tail-lines to fail")
	}
	_, _, triageCode := runDiagnosticsCommand(t, store, "diagnostics", "triage", "0")
	if triageCode == int(clioutput.ExitSuccess) {
		t.Fatal("expected invalid cluster id 0 to fail in diagnostics triage")
	}
}
