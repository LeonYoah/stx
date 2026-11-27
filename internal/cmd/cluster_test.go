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

func TestClusterCreateSendsBodyAndSafetyHeaders(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/api/v1/capabilities" {
			writeClusterCapabilities(t, writer, "cluster.create", "R1")
			return
		}
		if request.Method != http.MethodPost || request.URL.Path != "/api/v1/clusters" {
			t.Fatalf("创建集群请求错误: %s %s", request.Method, request.URL.Path)
		}
		if request.Header.Get("X-STX-Confirm") != "true" || request.Header.Get("Idempotency-Key") != "cluster-create-key" {
			t.Fatalf("集群安全请求头错误: %#v", request.Header)
		}
		var body map[string]any
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Fatalf("读取创建集群请求失败: %v", err)
		}
		if body["name"] != "cli-cluster" || body["deployment_mode"] != "hybrid" || body["version"] != "2.3.13" {
			t.Fatalf("创建集群正文错误: %#v", body)
		}
		_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"id": 9, "name": "cli-cluster"}})
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	stdout, stderr, exitCode := runClusterCommand(t, store,
		"cluster", "create", "--name", "cli-cluster", "--deployment-mode", "hybrid", "--version", "2.3.13",
		"--confirm", "--idempotency-key", "cluster-create-key")
	if exitCode != int(clioutput.ExitSuccess) {
		t.Fatalf("创建集群命令失败: code=%d stdout=%s stderr=%s", exitCode, stdout, stderr)
	}
}

func TestClusterUpdateAcceptsCompleteRequestFile(t *testing.T) {
	requestFile := filepath.Join(t.TempDir(), "cluster-update.json")
	if err := os.WriteFile(requestFile, []byte(`{"description":"from-file","config":{"env":"test"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/api/v1/capabilities" {
			writeClusterCapabilities(t, writer, "cluster.update", "R1")
			return
		}
		var body map[string]any
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if request.Method != http.MethodPut || request.URL.Path != "/api/v1/clusters/6" || body["description"] != "from-file" {
			t.Fatalf("更新集群请求错误: method=%s path=%s body=%#v", request.Method, request.URL.Path, body)
		}
		_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"id": 6, "description": "from-file"}})
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	_, stderr, exitCode := runClusterCommand(t, store, "cluster", "update", "6", "--request-file", requestFile, "--confirm")
	if exitCode != int(clioutput.ExitSuccess) {
		t.Fatalf("更新集群命令失败: code=%d stderr=%s", exitCode, stderr)
	}
}

func TestClusterNodeAddPreservesPortsAndSkipPrecheck(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/api/v1/capabilities" {
			writeClusterCapabilities(t, writer, "cluster.node.add", "R1")
			return
		}
		var body map[string]any
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if request.URL.Path != "/api/v1/clusters/6/nodes" || body["host_id"] != float64(10) || body["hazelcast_port"] != float64(5901) || body["skip_precheck"] != true {
			t.Fatalf("新增节点请求错误: path=%s body=%#v", request.URL.Path, body)
		}
		_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"id": 11, "cluster_id": 6}})
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	_, stderr, exitCode := runClusterCommand(t, store,
		"cluster", "node", "add", "6", "--host-id", "10", "--role", "master/worker", "--hazelcast-port", "5901",
		"--skip-precheck", "--confirm")
	if exitCode != int(clioutput.ExitSuccess) {
		t.Fatalf("新增节点命令失败: code=%d stderr=%s", exitCode, stderr)
	}
}

func TestClusterWriteRequiresConfirmBeforeNetworkRequest(t *testing.T) {
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls++ }))
	defer server.Close()
	store := newExecutionTestStore(t, server.URL, "test-token")
	_, stderr, exitCode := runClusterCommand(t, store,
		"cluster", "create", "--name", "cli-cluster", "--deployment-mode", "hybrid", "--version", "2.3.13")
	if exitCode != int(clioutput.ExitConflict) || calls != 0 {
		t.Fatalf("缺少确认时仍发起请求: code=%d calls=%d stderr=%s", exitCode, calls, stderr)
	}
}

func TestClusterLogModeUpdateSendsBodyAndRestartHint(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/api/v1/capabilities" {
			writeClusterCapabilities(t, writer, "cluster.log-mode.update", "R1")
			return
		}
		if request.Method != http.MethodPost || request.URL.Path != "/api/v1/clusters/6/log-mode" {
			t.Fatalf("切换日志模式请求错误: method=%s path=%s", request.Method, request.URL.Path)
		}
		if request.Header.Get("X-STX-Confirm") != "true" || request.Header.Get("Idempotency-Key") != "log-mode-key" {
			t.Fatalf("切换日志模式安全请求头错误: %#v", request.Header)
		}
		var body map[string]any
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Fatalf("读取切换日志模式请求失败: %v", err)
		}
		if body["mode"] != "per_job" {
			t.Fatalf("切换日志模式正文错误: %#v", body)
		}
		_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"saved": true, "restart_required": true, "mode": "per_job"}})
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	stdout, stderr, exitCode := runClusterCommand(t, store,
		"cluster", "log-mode", "update", "6", "--mode", "per_job", "--confirm", "--idempotency-key", "log-mode-key")
	if exitCode != int(clioutput.ExitSuccess) {
		t.Fatalf("切换日志模式命令失败: code=%d stdout=%s stderr=%s", exitCode, stdout, stderr)
	}
	if !strings.Contains(stdout, `"next_command":"stx cluster restart 6 --confirm"`) {
		t.Fatalf("切换日志模式结果缺少重启提示: %s", stdout)
	}
}

// TestClusterKubernetesCreateUsesK8sNamespaceFlag 验证 --k8s-namespace 独立传递目标 K8s Namespace，
// 不与 CLI 凭据库 --namespace 冲突，且缺省时报错。
// TestClusterKubernetesCreateUsesK8sNamespaceFlag verifies --k8s-namespace sends the target K8s
// namespace without colliding with the CLI auth store's --namespace flag and fails when omitted.
func TestClusterKubernetesCreateUsesK8sNamespaceFlag(t *testing.T) {
	var gotBody map[string]any
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/api/v1/capabilities" {
			writeClusterCapabilities(t, writer, "cluster.kubernetes-create", "R1")
			return
		}
		calls++
		if request.Method != http.MethodPost || request.URL.Path != "/api/v1/clusters/kubernetes" {
			t.Fatalf("K8s 创建集群请求错误: method=%s path=%s", request.Method, request.URL.Path)
		}
		if err := json.NewDecoder(request.Body).Decode(&gotBody); err != nil {
			t.Fatalf("读取 K8s 创建集群请求失败: %v", err)
		}
		_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"cluster": map[string]any{"id": 12, "name": gotBody["name"]}}})
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	stdout, stderr, exitCode := runClusterCommand(t, store,
		"cluster", "kubernetes-create",
		"--namespace", "default",
		"--name", "k8s-prod",
		"--k8s-namespace", "seatunnel",
		"--management-source", "adopted",
		"--host-id", "2",
		"--confirm")
	if exitCode != int(clioutput.ExitSuccess) {
		t.Fatalf("K8s 创建集群命令失败: code=%d stdout=%s stderr=%s", exitCode, stdout, stderr)
	}
	if calls != 1 || gotBody["namespace"] != "seatunnel" || gotBody["name"] != "k8s-prod" || gotBody["management_source"] != "adopted" || gotBody["host_id"] != float64(2) {
		t.Fatalf("K8s 创建集群正文错误: calls=%d body=%#v", calls, gotBody)
	}

	_, stderr, exitCode = runClusterCommand(t, store,
		"cluster", "kubernetes-create",
		"--name", "k8s-missing-ns",
		"--management-source", "adopted",
		"--host-id", "2",
		"--confirm")
	if exitCode != int(clioutput.ExitUsage) || !strings.Contains(stderr, "--k8s-namespace") || calls != 1 {
		t.Fatalf("缺少 --k8s-namespace 时未按预期报错: code=%d calls=%d stderr=%s", exitCode, calls, stderr)
	}
}

// TestClusterK8sAppCommandsContract 验证 K8s Application 模板创建/更新、预检及临时实例清理 CLI 命令契约。
// TestClusterK8sAppCommandsContract verifies CLI command contracts for K8s Application template
// create/update, precheck, and ephemeral cleanup.
func TestClusterK8sAppCommandsContract(t *testing.T) {
	var seen []string
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		if request.URL.Path == "/api/v1/capabilities" {
			_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{
				"operations": []map[string]any{
					{"operation_id": "cluster.k8s-app-template-create", "revision": 1, "allowed": true, "mode": "normal", "risk": "R1"},
					{"operation_id": "cluster.k8s-app-template-update", "revision": 1, "allowed": true, "mode": "normal", "risk": "R1"},
					{"operation_id": "cluster.k8s-ephemeral-cleanup", "revision": 1, "allowed": true, "mode": "normal", "risk": "R1"},
				},
			}})
			return
		}
		seen = append(seen, request.Method+" "+request.URL.Path)
		_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"ok": true}})
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")

	// 1. Precheck (R0, no confirm required)
	_, stderr, code := runClusterCommand(t, store,
		"cluster", "k8s-app-precheck", "--host-id", "2", "--k8s-namespace", "app-ns", "--service-account", "seatunnel-application")
	if code != int(clioutput.ExitSuccess) {
		t.Fatalf("k8s-app-precheck failed: code=%d stderr=%s", code, stderr)
	}

	// 2. Create template (R1, requires --service-account & --confirm)
	_, stderr, code = runClusterCommand(t, store,
		"cluster", "k8s-app-template-create",
		"--name", "app-tpl-cli", "--host-id", "2", "--k8s-namespace", "app-ns",
		"--image", "apache/seatunnel:3.0.0", "--service-account", "seatunnel-application", "--confirm")
	if code != int(clioutput.ExitSuccess) {
		t.Fatalf("k8s-app-template-create failed: code=%d stderr=%s", code, stderr)
	}

	// 3. Update template via request-file
	reqFile := filepath.Join(t.TempDir(), "tpl.json")
	if err := os.WriteFile(reqFile, []byte(`{"name":"app-tpl-cli","host_id":2,"namespace":"app-ns","image":"apache/seatunnel:3.0.0","service_account":"seatunnel-application"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, stderr, code = runClusterCommand(t, store,
		"cluster", "k8s-app-template-update", "15", "--request-file", reqFile, "--confirm")
	if code != int(clioutput.ExitSuccess) {
		t.Fatalf("k8s-app-template-update failed: code=%d stderr=%s", code, stderr)
	}

	// 4. Cleanup ephemeral instances
	_, stderr, code = runClusterCommand(t, store,
		"cluster", "k8s-ephemeral-cleanup", "--older-than-hours", "12", "--confirm")
	if code != int(clioutput.ExitSuccess) {
		t.Fatalf("k8s-ephemeral-cleanup failed: code=%d stderr=%s", code, stderr)
	}

	want := []string{
		"POST /api/v1/clusters/k8s/application-precheck",
		"POST /api/v1/clusters/kubernetes/application-templates",
		"PUT /api/v1/clusters/15/k8s/application-template",
		"POST /api/v1/clusters/k8s/ephemeral/cleanup",
	}
	if strings.Join(seen, ",") != strings.Join(want, ",") {
		t.Fatalf("unexpected calls: got=%v want=%v", seen, want)
	}
}

func runClusterCommand(t *testing.T, store *cliConfig.Store, args ...string) (string, string, int) {
	t.Helper()
	storeProvider := func() (*cliConfig.Store, error) { return store, nil }
	root := &cobra.Command{Use: "stx", SilenceUsage: true, SilenceErrors: true}
	clioutput.AddGlobalFlags(root)
	root.AddCommand(newGeneratedCommands(storeProvider)...)
	addClusterWriteCommands(root, storeProvider)
	var stdout, stderr bytes.Buffer
	exitCode := executeCommand(root, args, &stdout, &stderr)
	return stdout.String(), stderr.String(), exitCode
}

func writeClusterCapabilities(t *testing.T, writer http.ResponseWriter, operationID, risk string) {
	t.Helper()
	writer.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{
		"operations": []map[string]any{{"operation_id": operationID, "revision": 1, "allowed": true, "mode": "normal", "risk": risk}},
	}}); err != nil {
		t.Fatalf("写入能力响应失败: %v", err)
	}
}
