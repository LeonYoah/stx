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
	"reflect"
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
		if body["environment"] != "prod" || body["name"] != "cli-cluster" || body["deployment_mode"] != "hybrid" || body["version"] != "2.3.13" {
			t.Fatalf("创建集群正文错误: %#v", body)
		}
		_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"id": 9, "name": "cli-cluster"}})
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	stdout, stderr, exitCode := runClusterCommand(t, store,
		"cluster", "create", "--environment", "prod", "--name", "cli-cluster", "--deployment-mode", "hybrid", "--version", "2.3.13",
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
		"cluster", "create", "--environment", "prod", "--name", "cli-cluster", "--deployment-mode", "hybrid", "--version", "2.3.13")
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

func TestClusterKubernetesCreateUsesK8sNamespaceAndAccessModeFlag(t *testing.T) {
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
		"--management-source", "stx_deployed",
		"--access-mode", "external",
		"--image", "apache/seatunnel:3.1.0",
		"--version", "3.1.0",
		"--host-id", "2",
		"--confirm")
	if exitCode != int(clioutput.ExitSuccess) {
		t.Fatalf("K8s 创建集群命令失败: code=%d stdout=%s stderr=%s", exitCode, stdout, stderr)
	}
	if calls != 1 || gotBody["namespace"] != "seatunnel" || gotBody["name"] != "k8s-prod" ||
		gotBody["management_source"] != "stx_deployed" || gotBody["host_id"] != float64(2) ||
		gotBody["access_mode"] != "external" || gotBody["image"] != "apache/seatunnel:3.1.0" ||
		gotBody["version"] != "3.1.0" {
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

	gotBody = nil
	_, stderr, exitCode = runClusterCommand(t, store,
		"cluster", "kubernetes-create",
		"--name", "legacy-hybrid",
		"--k8s-namespace", "e2e-adopt-mix",
		"--management-source", "adopted",
		"--deployment-mode", "hybrid",
		"--hybrid-workload-name", "legacy-st-hybrid",
		"--hybrid-replicas", "2",
		"--master-service-name", "legacy-st-svc",
		"--label-selector", "app=legacy-st",
		"--external-base-url", "http://127.0.0.1:18089",
		"--host-id", "16",
		"--confirm")
	if exitCode != int(clioutput.ExitSuccess) {
		t.Fatalf("Hybrid 纳管命令失败: code=%d stderr=%s", exitCode, stderr)
	}
	if gotBody["deployment_mode"] != "hybrid" ||
		gotBody["hybrid_workload_name"] != "legacy-st-hybrid" ||
		gotBody["hybrid_replicas"] != float64(2) ||
		gotBody["master_service_name"] != "legacy-st-svc" ||
		gotBody["label_selector"] != "app=legacy-st" ||
		gotBody["external_base_url"] != "http://127.0.0.1:18089" {
		t.Fatalf("Hybrid 纳管正文错误: body=%#v", gotBody)
	}
}

func TestClusterK8sAppCommandsContract(t *testing.T) {
	var seen []string
	var precheckBody map[string]any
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
		if request.URL.Path == "/api/v1/clusters/k8s/application-precheck" {
			_ = json.NewDecoder(request.Body).Decode(&precheckBody)
		}
		seen = append(seen, request.Method+" "+request.URL.Path)
		_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"ok": true}})
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")

	_, stderr, code := runClusterCommand(t, store,
		"cluster", "k8s-app-precheck", "--host-id", "2", "--k8s-namespace", "app-ns", "--service-account", "seatunnel-application", "--expose-master-node-port")
	if code != int(clioutput.ExitSuccess) {
		t.Fatalf("k8s-app-precheck failed: code=%d stderr=%s", code, stderr)
	}
	if precheckBody["expose_master_node_port"] != true {
		t.Fatalf("expected expose_master_node_port=true in precheck body, got %#v", precheckBody)
	}

	_, stderr, code = runClusterCommand(t, store,
		"cluster", "k8s-app-template-create",
		"--name", "app-tpl-cli", "--host-id", "2", "--k8s-namespace", "app-ns",
		"--image", "apache/seatunnel:3.0.0", "--service-account", "seatunnel-application", "--confirm")
	if code != int(clioutput.ExitSuccess) {
		t.Fatalf("k8s-app-template-create failed: code=%d stderr=%s", code, stderr)
	}

	reqFile := filepath.Join(t.TempDir(), "tpl.json")
	if err := os.WriteFile(reqFile, []byte(`{"name":"app-tpl-cli","host_id":2,"namespace":"app-ns","image":"apache/seatunnel:3.0.0","service_account":"seatunnel-application"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, stderr, code = runClusterCommand(t, store,
		"cluster", "k8s-app-template-update", "15", "--request-file", reqFile, "--confirm")
	if code != int(clioutput.ExitSuccess) {
		t.Fatalf("k8s-app-template-update failed: code=%d stderr=%s", code, stderr)
	}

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

func TestClusterK8sAppTemplateCreateForwardsAccessModeAndAllFlags(t *testing.T) {
	var gotBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		if request.URL.Path == "/api/v1/capabilities" {
			writeClusterCapabilities(t, writer, "cluster.k8s-app-template-create", "R1")
			return
		}
		if request.Method != http.MethodPost || request.URL.Path != "/api/v1/clusters/kubernetes/application-templates" {
			t.Fatalf("unexpected request: %s %s", request.Method, request.URL.Path)
		}
		if err := json.NewDecoder(request.Body).Decode(&gotBody); err != nil {
			t.Fatalf("decode create body: %v", err)
		}
		_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"cluster": map[string]any{"id": 18}}})
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	_, stderr, code := runClusterCommand(t, store,
		"cluster", "k8s-app-template-create",
		"--name", "cli-e2e-app",
		"--description", "app template desc",
		"--cluster-code", "clie2eapp",
		"--host-id", "15",
		"--k8s-namespace", "seatunnel-e2e-session",
		"--image", "apache/seatunnel:3.1.0",
		"--version", "3.1.0",
		"--service-account", "seatunnel-application",
		"--access-mode", "external",
		"--stx-callback-url", "http://stx.internal:17800",
		"--enable-event-channel",
		"--enable-hazelcast-rest-v1",
		"--expose-master-node-port",
		"--image-pull-policy", "Always",
		"--image-pull-strategy", "manual",
		"--image-pull-secrets", "reg-a, reg-b",
		"--checkpoint-pvc", "stx-ckpt-pvc",
		"--secret-ref", "my-app-secret",
		"--startup-timeout-millis", "180000",
		"--master-cpu", "2",
		"--master-memory", "2048",
		"--worker-count", "3",
		"--worker-cpu", "4",
		"--worker-memory", "4096",
		"--worker-slots", "4",
		"--ephemeral-retention-hours", "48",
		"--java-proxy-mode", "managed",
		"--java-proxy-port", "18080",
		"--java-proxy-node-port", "31308",
		"--confirm",
	)
	if code != int(clioutput.ExitSuccess) {
		t.Fatalf("k8s-app-template-create failed: code=%d stderr=%s", code, stderr)
	}
	checks := map[string]any{
		"name":                      "cli-e2e-app",
		"description":               "app template desc",
		"cluster_code":              "clie2eapp",
		"host_id":                   float64(15),
		"namespace":                 "seatunnel-e2e-session",
		"image":                     "apache/seatunnel:3.1.0",
		"version":                   "3.1.0",
		"service_account":           "seatunnel-application",
		"access_mode":               "external",
		"stx_callback_url":          "http://stx.internal:17800",
		"enable_event_channel":      true,
		"enable_hazelcast_rest_v1":  true,
		"expose_master_node_port":   true,
		"image_pull_policy":         "Always",
		"image_pull_strategy":       "manual",
		"checkpoint_pvc":            "stx-ckpt-pvc",
		"secret_ref":                "my-app-secret",
		"startup_timeout_millis":    float64(180000),
		"master_cpu_cores":          float64(2),
		"master_memory_mb":          float64(2048),
		"worker_count":              float64(3),
		"worker_cpu_cores":          float64(4),
		"worker_memory_mb":          float64(4096),
		"worker_slots":              float64(4),
		"ephemeral_retention_hours": float64(48),
		"java_proxy_mode":           "managed",
		"java_proxy_port":           float64(18080),
		"java_proxy_node_port":      float64(31308),
	}
	for key, want := range checks {
		if gotBody[key] != want {
			t.Fatalf("create body[%q]=%#v, want %#v (full=%#v)", key, gotBody[key], want, gotBody)
		}
	}
	wantSecrets := []any{"reg-a", "reg-b"}
	if !reflect.DeepEqual(gotBody["image_pull_secrets"], wantSecrets) {
		t.Fatalf("image_pull_secrets=%#v, want %#v", gotBody["image_pull_secrets"], wantSecrets)
	}

	gotBody = nil
	_, stderr, code = runClusterCommand(t, store,
		"cluster", "k8s-app-template-create",
		"--name", "cli-e2e-app-default-restv1",
		"--host-id", "15",
		"--k8s-namespace", "seatunnel-e2e-session",
		"--image", "apache/seatunnel:3.1.0",
		"--service-account", "seatunnel-application",
		"--confirm",
	)
	if code != int(clioutput.ExitSuccess) {
		t.Fatalf("k8s-app-template-create without rest-v1 flag failed: code=%d stderr=%s", code, stderr)
	}
	if _, exists := gotBody["enable_hazelcast_rest_v1"]; exists {
		t.Fatalf("expected omitted --enable-hazelcast-rest-v1 not sent so backend defaults by version, got %#v", gotBody)
	}
	if _, exists := gotBody["expose_master_node_port"]; exists {
		t.Fatalf("expected omitted --expose-master-node-port not sent so backend defaults by access_mode, got %#v", gotBody)
	}

	gotBody = nil
	_, stderr, code = runClusterCommand(t, store,
		"cluster", "k8s-app-template-create",
		"--name", "cli-e2e-app-ext-default-np",
		"--host-id", "15",
		"--k8s-namespace", "seatunnel-e2e-session",
		"--access-mode", "external",
		"--image", "apache/seatunnel:3.1.0",
		"--service-account", "seatunnel-application",
		"--confirm",
	)
	if code != int(clioutput.ExitSuccess) {
		t.Fatalf("k8s-app-template-create external default failed: code=%d stderr=%s", code, stderr)
	}
	if _, exists := gotBody["expose_master_node_port"]; exists {
		t.Fatalf("expected omitted --expose-master-node-port in external mode to defer to backend default true, got %#v", gotBody)
	}

	gotBody = nil
	_, stderr, code = runClusterCommand(t, store,
		"cluster", "k8s-app-template-create",
		"--name", "cli-e2e-app-disabled-restv1",
		"--host-id", "15",
		"--k8s-namespace", "seatunnel-e2e-session",
		"--access-mode", "external",
		"--image", "apache/seatunnel:3.1.0",
		"--service-account", "seatunnel-application",
		"--enable-hazelcast-rest-v1=false",
		"--expose-master-node-port=false",
		"--confirm",
	)
	if code != int(clioutput.ExitSuccess) {
		t.Fatalf("k8s-app-template-create --enable-hazelcast-rest-v1=false --expose-master-node-port=false failed: code=%d stderr=%s", code, stderr)
	}
	if val, exists := gotBody["enable_hazelcast_rest_v1"]; !exists || val != false {
		t.Fatalf("expected explicit --enable-hazelcast-rest-v1=false sent as false, got exists=%v val=%#v", exists, val)
	}
	if val, exists := gotBody["expose_master_node_port"]; !exists || val != false {
		t.Fatalf("expected explicit --expose-master-node-port=false sent as false, got exists=%v val=%#v", exists, val)
	}
}

func TestClusterK8sAppTemplateUpdateMergesExistingAndFlagOverrides(t *testing.T) {
	var gotBody map[string]any
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch {
		case request.URL.Path == "/api/v1/capabilities":
			writeClusterCapabilities(t, writer, "cluster.k8s-app-template-update", "R1")
		case request.Method == http.MethodGet && request.URL.Path == "/api/v1/clusters/18":
			calls++
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"data": map[string]any{
					"id":           18,
					"name":         "cli-e2e-app-h14",
					"cluster_code": "clie2eapph14",
					"description":  "old desc",
					"version":      "3.1.0",
					"k8s_host_id":  14,
					"config": map[string]any{
						"kubernetes_application": map[string]any{
							"host_id":             14,
							"namespace":           "seatunnel-app",
							"access_mode":         "in_cluster",
							"image":               "apache/seatunnel:3.1.0",
							"image_pull_strategy": "auto",
							"service_account":     "seatunnel-application",
							"master_cpu_cores":    1,
							"master_memory_mb":    1024,
							"worker_count":        1,
							"worker_cpu_cores":    1,
							"worker_memory_mb":    1024,
							"config_source": map[string]any{
								"mode":           "stx_managed",
								"configmap_name": "stx-app-cfg-clie2eapph14",
							},
							"java_proxy": map[string]any{
								"mode":      "managed",
								"port":      18080,
								"node_port": 31308,
							},
						},
					},
				},
			})
		case request.Method == http.MethodPut && request.URL.Path == "/api/v1/clusters/18/k8s/application-template":
			calls++
			if err := json.NewDecoder(request.Body).Decode(&gotBody); err != nil {
				t.Fatalf("decode update body: %v", err)
			}
			_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"cluster": map[string]any{"id": 18}}})
		default:
			t.Fatalf("unexpected request: %s %s", request.Method, request.URL.Path)
		}
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")

	_, stderr, code := runClusterCommand(t, store, "cluster", "k8s-app-template-update", "18", "--confirm")
	if code != int(clioutput.ExitUsage) || calls != 0 {
		t.Fatalf("expected ExitUsage with 0 calls when no flags provided, got code=%d calls=%d stderr=%s", code, calls, stderr)
	}

	_, stderr, code = runClusterCommand(t, store,
		"cluster", "k8s-app-template-update", "18",
		"--description", "new desc",
		"--access-mode", "external",
		"--stx-callback-url", "http://stx.updated:17800",
		"--enable-event-channel=true",
		"--enable-hazelcast-rest-v1=false",
		"--expose-master-node-port=true",
		"--image-pull-policy", "IfNotPresent",
		"--image-pull-strategy", "cluster_global",
		"--checkpoint-pvc", "ckpt-pvc-v2",
		"--secret-ref", "updated-secret",
		"--startup-timeout-millis", "240000",
		"--worker-count", "3",
		"--master-cpu", "2",
		"--master-memory", "2048",
		"--worker-cpu", "4",
		"--worker-memory", "4096",
		"--confirm",
	)
	if code != int(clioutput.ExitSuccess) {
		t.Fatalf("k8s-app-template-update failed: code=%d stderr=%s", code, stderr)
	}
	if calls != 2 {
		t.Fatalf("expected GET + PUT calls, got %d", calls)
	}
	checks := map[string]any{
		"name":                     "cli-e2e-app-h14",
		"cluster_code":             "clie2eapph14",
		"description":              "new desc",
		"host_id":                  float64(14),
		"namespace":                "seatunnel-app",
		"image":                    "apache/seatunnel:3.1.0",
		"service_account":          "seatunnel-application",
		"access_mode":              "external",
		"stx_callback_url":         "http://stx.updated:17800",
		"enable_event_channel":     true,
		"enable_hazelcast_rest_v1": false,
		"expose_master_node_port":  true,
		"image_pull_policy":        "IfNotPresent",
		"image_pull_strategy":      "cluster_global",
		"checkpoint_pvc":           "ckpt-pvc-v2",
		"secret_ref":               "updated-secret",
		"startup_timeout_millis":   float64(240000),
		"worker_count":             float64(3),
		"master_cpu_cores":         float64(2),
		"master_memory_mb":         float64(2048),
		"worker_cpu_cores":         float64(4),
		"worker_memory_mb":         float64(4096),
		"java_proxy_mode":          "managed",
		"java_proxy_port":          float64(18080),
		"java_proxy_node_port":     float64(31308),
	}
	for key, want := range checks {
		if gotBody[key] != want {
			t.Fatalf("update body[%q]=%#v, want %#v (full=%#v)", key, gotBody[key], want, gotBody)
		}
	}
	cfgSrc, _ := gotBody["config_source"].(map[string]any)
	if cfgSrc["mode"] != "stx_managed" || cfgSrc["configmap_name"] != "stx-app-cfg-clie2eapph14" {
		t.Fatalf("expected config_source preserved, got %#v", gotBody["config_source"])
	}

	gotBody = nil
	_, stderr, code = runClusterCommand(t, store,
		"cluster", "k8s-app-template-update", "18",
		"--worker-count", "4",
		"--confirm",
	)
	if code != int(clioutput.ExitSuccess) {
		t.Fatalf("k8s-app-template-update without rest-v1 flag failed: code=%d stderr=%s", code, stderr)
	}
	if _, exists := gotBody["enable_hazelcast_rest_v1"]; exists {
		t.Fatalf("expected update without --enable-hazelcast-rest-v1 not to inject override when existing omits it, got %#v", gotBody)
	}
	if _, exists := gotBody["expose_master_node_port"]; exists {
		t.Fatalf("expected update without --expose-master-node-port not to inject override when existing omits it, got %#v", gotBody)
	}

	gotBody = nil
	_, stderr, code = runClusterCommand(t, store,
		"cluster", "k8s-app-template-update", "18",
		"--expose-master-node-port=false",
		"--confirm",
	)
	if code != int(clioutput.ExitSuccess) {
		t.Fatalf("k8s-app-template-update --expose-master-node-port=false failed: code=%d stderr=%s", code, stderr)
	}
	if val, exists := gotBody["expose_master_node_port"]; !exists || val != false {
		t.Fatalf("expected update with --expose-master-node-port=false to send explicit false, got exists=%v val=%#v", exists, val)
	}
}

func TestClusterK8sEphemeralCleanupContract(t *testing.T) {
	var gotBodies []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		if request.URL.Path == "/api/v1/capabilities" {
			writeClusterCapabilities(t, writer, "cluster.k8s-ephemeral-cleanup", "R1")
			return
		}
		if request.Method != http.MethodPost || request.URL.Path != "/api/v1/clusters/k8s/ephemeral/cleanup" {
			t.Fatalf("unexpected cleanup call: %s %s", request.Method, request.URL.Path)
		}
		var body map[string]any
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Fatalf("decode cleanup body: %v", err)
		}
		gotBodies = append(gotBodies, body)
		_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"deleted_count": 0}})
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")

	cases := []struct {
		name string
		args []string
		want map[string]any
	}{
		{
			name: "default_safe_only_expired",
			args: []string{"cluster", "k8s-ephemeral-cleanup", "--confirm"},
			want: map[string]any{"only_expired": true},
		},
		{
			name: "parent_cluster_id_with_default_only_expired",
			args: []string{"cluster", "k8s-ephemeral-cleanup", "--parent-cluster-id", "18", "--confirm"},
			want: map[string]any{"parent_cluster_id": float64(18), "only_expired": true},
		},
		{
			name: "legacy_cluster_id_maps_to_parent_cluster_id",
			args: []string{"cluster", "k8s-ephemeral-cleanup", "--cluster-id", "18", "--confirm"},
			want: map[string]any{"parent_cluster_id": float64(18), "only_expired": true},
		},
		{
			name: "older_than_hours_omits_default_only_expired",
			args: []string{"cluster", "k8s-ephemeral-cleanup", "--parent-cluster-id", "18", "--older-than-hours", "24", "--confirm"},
			want: map[string]any{"parent_cluster_id": float64(18), "older_than_hours": float64(24)},
		},
		{
			name: "explicit_all_sets_only_expired_false",
			args: []string{"cluster", "k8s-ephemeral-cleanup", "--all", "--confirm"},
			want: map[string]any{"only_expired": false},
		},
		{
			name: "delete_k8s_jobs_with_default_only_expired",
			args: []string{"cluster", "k8s-ephemeral-cleanup", "--delete-k8s-jobs", "--confirm"},
			want: map[string]any{"only_expired": true, "delete_k8s_jobs": true},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := len(gotBodies)
			_, stderr, code := runClusterCommand(t, store, tc.args...)
			if code != int(clioutput.ExitSuccess) {
				t.Fatalf("cleanup %v failed: code=%d stderr=%s", tc.args, code, stderr)
			}
			if len(gotBodies) != before+1 {
				t.Fatalf("expected 1 cleanup request, got %d", len(gotBodies)-before)
			}
			if !reflect.DeepEqual(gotBodies[before], tc.want) {
				t.Fatalf("body=%#v, want %#v", gotBodies[before], tc.want)
			}
		})
	}

	callsBeforeInvalid := len(gotBodies)
	invalidCases := [][]string{
		{"cluster", "k8s-ephemeral-cleanup", "--all", "--older-than-hours", "24", "--confirm"},
		{"cluster", "k8s-ephemeral-cleanup", "--all", "--only-expired=true", "--confirm"},
		{"cluster", "k8s-ephemeral-cleanup", "--older-than-hours", "0", "--confirm"},
		{"cluster", "k8s-ephemeral-cleanup", "--parent-cluster-id", "1", "--cluster-id", "2", "--confirm"},
		{"cluster", "k8s-ephemeral-cleanup", "--parent-cluster-id", "0", "--confirm"},
	}
	for _, args := range invalidCases {
		_, stderr, code := runClusterCommand(t, store, args...)
		if code != int(clioutput.ExitUsage) {
			t.Fatalf("expected ExitUsage for %v, got code=%d stderr=%s", args, code, stderr)
		}
	}
	if len(gotBodies) != callsBeforeInvalid {
		t.Fatalf("invalid cleanup args must not send requests: sent %d", len(gotBodies)-callsBeforeInvalid)
	}
}

func TestK8sCLIFlagsAndQueriesEndToEnd(t *testing.T) {
	type capturedRequest struct {
		method string
		path   string
		query  string
		body   map[string]any
	}
	var captured []capturedRequest
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		if request.URL.Path == "/api/v1/capabilities" {
			_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{
				"operations": []map[string]any{
					{"operation_id": "cluster.k8s-scale", "revision": 1, "allowed": true, "mode": "normal", "risk": "R1"},
					{"operation_id": "cluster.k8s-rollout-restart", "revision": 1, "allowed": true, "mode": "normal", "risk": "R1"},
					{"operation_id": "cluster.k8s-upgrade-image", "revision": 1, "allowed": true, "mode": "normal", "risk": "R1"},
					{"operation_id": "cluster.k8s-pod-logs", "revision": 1, "allowed": true, "mode": "normal", "risk": "R0"},
					{"operation_id": "host.k8s-discover", "revision": 1, "allowed": true, "mode": "normal", "risk": "R0"},
					{"operation_id": "host.k8s-namespace-objects", "revision": 1, "allowed": true, "mode": "normal", "risk": "R0"},
					{"operation_id": "sync.job.logs", "revision": 1, "allowed": true, "mode": "normal", "risk": "R0"},
				},
			}})
			return
		}
		var body map[string]any
		if request.Body != nil {
			_ = json.NewDecoder(request.Body).Decode(&body)
		}
		captured = append(captured, capturedRequest{
			method: request.Method,
			path:   request.URL.Path,
			query:  request.URL.RawQuery,
			body:   body,
		})
		_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"ok": true}})
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")

	run := func(args ...string) {
		t.Helper()
		_, stderr, code := runClusterCommand(t, store, args...)
		if code != int(clioutput.ExitSuccess) {
			t.Fatalf("command %v failed: code=%d stderr=%s", args, code, stderr)
		}
	}

	run("cluster", "k8s-scale", "14", "--component", "worker", "--replicas", "2", "--confirm")
	run("cluster", "k8s-rollout-restart", "14", "--component", "worker", "--confirm")
	run("cluster", "k8s-upgrade-image", "14", "--image", "apache/seatunnel:3.1.1", "--target-version", "3.1.1", "--confirm")
	run("cluster", "k8s-pod-logs", "14", "e2esess-master-0", "--tail-lines", "20")
	run("cluster", "k8s-pod-logs", "14", "e2esess-master-0", "--tail_lines", "25")
	run("host", "k8s-discover", "15", "--namespace", "default", "--k8s-namespace", "seatunnel-e2e-session")
	run("host", "k8s-namespace-objects", "15", "seatunnel-e2e-session", "--kind", "sa_pull_secrets", "--sa", "default")
	run("sync", "job", "logs", "12", "--offset", "0", "--limit-bytes", "65536")

	_, stderr, code := runClusterCommand(t, store, "sync", "job", "logs", "12", "--lines", "100")
	if code != int(clioutput.ExitUsage) || !strings.Contains(stderr, "unknown flag") {
		t.Fatalf("expected unknown flag usage error for deprecated --lines, got code=%d stderr=%s", code, stderr)
	}

	if len(captured) != 8 {
		t.Fatalf("expected 8 requests, got %d: %#v", len(captured), captured)
	}
	if captured[0].path != "/api/v1/clusters/14/k8s/scale" || captured[0].body["component"] != "worker" || captured[0].body["replicas"] != float64(2) {
		t.Fatalf("unexpected k8s-scale request: %#v", captured[0])
	}
	if captured[1].path != "/api/v1/clusters/14/k8s/rollout-restart" || captured[1].body["component"] != "worker" {
		t.Fatalf("unexpected k8s-rollout-restart request: %#v", captured[1])
	}
	if captured[2].path != "/api/v1/clusters/14/k8s/upgrade-image" || captured[2].body["image"] != "apache/seatunnel:3.1.1" || captured[2].body["target_version"] != "3.1.1" {
		t.Fatalf("unexpected k8s-upgrade-image request: %#v", captured[2])
	}
	if captured[3].path != "/api/v1/clusters/14/k8s/pods/e2esess-master-0/logs" || captured[3].query != "tail_lines=20" {
		t.Fatalf("unexpected k8s-pod-logs --tail-lines request: %#v", captured[3])
	}
	if captured[4].query != "tail_lines=25" {
		t.Fatalf("unexpected k8s-pod-logs --tail_lines compat request: %#v", captured[4])
	}
	if captured[5].path != "/api/v1/hosts/15/k8s/discover" || captured[5].query != "namespace=seatunnel-e2e-session" {
		t.Fatalf("unexpected k8s-discover request: %#v", captured[5])
	}
	if captured[6].path != "/api/v1/hosts/15/k8s/namespaces/seatunnel-e2e-session/objects" || captured[6].query != "kind=sa_pull_secrets&sa=default" {
		t.Fatalf("unexpected k8s-namespace-objects request: %#v", captured[6])
	}
	if captured[7].path != "/api/v1/sync/jobs/12/logs" || captured[7].query != "limit_bytes=65536&offset=0" {
		t.Fatalf("unexpected sync job logs request: %#v", captured[7])
	}
}

func runClusterCommand(t *testing.T, store *cliConfig.Store, args ...string) (string, string, int) {
	t.Helper()
	storeProvider := func() (*cliConfig.Store, error) { return store, nil }
	root := &cobra.Command{Use: "stx", SilenceUsage: true, SilenceErrors: true}
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return clioutput.WrapError(err, clioutput.CodeUsage, err.Error(), clioutput.ExitUsage, false)
	})
	clioutput.AddGlobalFlags(root)
	root.AddCommand(newGeneratedCommands(storeProvider)...)
	addClusterWriteCommands(root, storeProvider)
	var stdout, stderr bytes.Buffer
	exitCode := executeCommand(root, args, &stdout, &stderr)
	return stdout.String(), stderr.String(), exitCode
}

func TestClusterListScopeFlagAndHelp(t *testing.T) {
	store := newExecutionTestStore(t, "http://127.0.0.1:17800", "test-token")
	helpOut, helpErr, helpCode := runClusterCommand(t, store, "cluster", "list", "--help")
	if helpCode != int(clioutput.ExitSuccess) {
		t.Fatalf("cluster list --help failed: code=%d stderr=%s", helpCode, helpErr)
	}
	for _, expected := range []string{"--scope", "managed", "persistent", "session", "app_templates", "app_instances", "all"} {
		if !strings.Contains(helpOut, expected) {
			t.Fatalf("cluster list --help missing %q:\n%s", expected, helpOut)
		}
	}

	var capturedQueries []string
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		if request.URL.Path == "/api/v1/capabilities" {
			writeClusterCapabilities(t, writer, "cluster.list", "R0")
			return
		}
		if request.Method != http.MethodGet || request.URL.Path != "/api/v1/clusters" {
			t.Fatalf("unexpected request: %s %s", request.Method, request.URL.Path)
		}
		if request.URL.Query().Get("scope") == "bogus" {
			writer.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(writer).Encode(map[string]any{"error_msg": "cluster: invalid scope"})
			return
		}
		capturedQueries = append(capturedQueries, request.URL.RawQuery)
		_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"total": 0, "clusters": []any{}}})
	}))
	defer server.Close()

	store = newExecutionTestStore(t, server.URL, "test-token")
	for _, args := range [][]string{
		{"cluster", "list"},
		{"cluster", "list", "--scope", "persistent"},
		{"cluster", "list", "--scope", "app_templates"},
		{"cluster", "list", "--scope", "app_instances"},
		{"cluster", "list", "--scope", "all"},
	} {
		_, stderr, code := runClusterCommand(t, store, args...)
		if code != int(clioutput.ExitSuccess) {
			t.Fatalf("command %v failed: code=%d stderr=%s", args, code, stderr)
		}
	}
	wantQueries := []string{
		"",
		"scope=persistent",
		"scope=app_templates",
		"scope=app_instances",
		"scope=all",
	}
	if !reflect.DeepEqual(capturedQueries, wantQueries) {
		t.Fatalf("captured queries = %v, want %v", capturedQueries, wantQueries)
	}

	_, errOut, errCode := runClusterCommand(t, store, "cluster", "list", "--scope", "bogus")
	if errCode == int(clioutput.ExitSuccess) || !strings.Contains(errOut, "invalid scope") {
		t.Fatalf("expected non-zero exit with invalid scope error, got code=%d stderr=%s", errCode, errOut)
	}
}

func TestClusterK8sAppConfigResetCommand(t *testing.T) {
	var seen []map[string]any
	var seenPaths []string
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		if request.URL.Path == "/api/v1/capabilities" {
			writeClusterCapabilities(t, writer, "cluster.k8s-app-config-reset", "R1")
			return
		}
		if request.Method != http.MethodPost {
			t.Fatalf("unexpected method: %s %s", request.Method, request.URL.Path)
		}
		var body map[string]any
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Fatalf("decode reset body: %v", err)
		}
		seenPaths = append(seenPaths, request.URL.Path)
		seen = append(seen, body)
		_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{
			"cluster_id":     18,
			"file_name":      body["file_name"],
			"mode":           "image_default",
			"configmap_name": "",
			"files":          []string{},
		}})
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")

	if _, _, code := runClusterCommand(t, store, "cluster", "k8s-app-config-reset", "18", "--confirm"); code != int(clioutput.ExitUsage) {
		t.Fatalf("expected usage exit when file_name missing, got %d", code)
	}
	if _, _, code := runClusterCommand(t, store, "cluster", "k8s-app-config-reset", "18", "a.yaml", "--file-name", "b.yaml", "--confirm"); code != int(clioutput.ExitUsage) {
		t.Fatalf("expected usage exit on conflicting file arguments, got %d", code)
	}
	if _, _, code := runClusterCommand(t, store, "cluster", "k8s-app-config-reset", "18", "--file-name", "hazelcast-worker.yaml"); code == int(clioutput.ExitSuccess) {
		t.Fatalf("expected non-zero exit when --confirm omitted")
	}
	if len(seen) != 0 {
		t.Fatalf("expected 0 requests on local validation failures, got %d", len(seen))
	}

	_, stderr, code := runClusterCommand(t, store, "cluster", "k8s-app-config-reset", "18", "--file-name", "hazelcast-worker.yaml", "--confirm")
	if code != int(clioutput.ExitSuccess) {
		t.Fatalf("k8s-app-config-reset with --file-name failed: code=%d stderr=%s", code, stderr)
	}
	_, stderr, code = runClusterCommand(t, store, "cluster", "k8s-app-config-reset", "18", "seatunnel.yaml", "--confirm")
	if code != int(clioutput.ExitSuccess) {
		t.Fatalf("k8s-app-config-reset with positional arg failed: code=%d stderr=%s", code, stderr)
	}

	if len(seen) != 2 || seenPaths[0] != "/api/v1/clusters/18/k8s/configmap/reset" || seen[0]["file_name"] != "hazelcast-worker.yaml" || seen[1]["file_name"] != "seatunnel.yaml" {
		t.Fatalf("unexpected reset calls: paths=%v bodies=%v", seenPaths, seen)
	}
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

func TestClusterTriageShortcutUsesDiagnosticsTriageEndpoint(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodGet || request.URL.Path != "/api/v1/diagnostics/triage/6" {
			t.Fatalf("unexpected cluster triage request: %s %s", request.Method, request.URL.Path)
		}
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{
			"cluster": map[string]any{"name": "prod", "status": "running", "deployment_mode": "hybrid"},
			"nodes":   []map[string]any{}, "alerts": map[string]any{"firing": 0, "items": []map[string]any{}},
			"events": []map[string]any{}, "error_groups": []map[string]any{},
			"jobs":      map[string]any{"running": 0, "failed": 0},
			"resources": map[string]any{"prometheus_available": false, "degraded_reason": "not configured", "signals": []map[string]any{}},
		}})
	}))
	defer server.Close()
	store := newExecutionTestStore(t, server.URL, "test-token")
	stdout, stderr, exitCode := runClusterCommand(t, store, "cluster", "triage", "6", "--output", "table")
	if exitCode != int(clioutput.ExitSuccess) || !strings.Contains(stdout, "CLUSTER  prod") {
		t.Fatalf("cluster triage shortcut failed: code=%d stdout=%s stderr=%s", exitCode, stdout, stderr)
	}
}

func TestClusterK8sPodLogsPrintsRawLogsAndSendsPreciseFilters(t *testing.T) {
	var rawQuery string
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		if request.URL.Path == "/api/v1/capabilities" {
			_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"operations": []map[string]any{{"operation_id": "cluster.k8s-pod-logs", "revision": 1, "allowed": true, "mode": "normal", "risk": "R0"}}}})
			return
		}
		if request.URL.Path != "/api/v1/clusters/9/k8s/pods/seatunnel-worker-0/logs" {
			t.Fatalf("unexpected pod logs request: %s", request.URL.Path)
		}
		rawQuery = request.URL.RawQuery
		_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"logs": "ERROR OutOfDirectMemoryError\nTerminated: Reason=OOMKilled\n"}})
	}))
	defer server.Close()
	store := newExecutionTestStore(t, server.URL, "test-token")
	stdout, stderr, exitCode := runClusterCommand(t, store, "cluster", "k8s-pod-logs", "9", "seatunnel-worker-0", "--previous", "--filter", "OutOfDirectMemoryError|OOM", "--context", "2", "--tail-lines", "200")
	if exitCode != int(clioutput.ExitSuccess) {
		t.Fatalf("k8s pod logs failed: code=%d stdout=%s stderr=%s", exitCode, stdout, stderr)
	}
	for _, expected := range []string{"previous=true", "filter=OutOfDirectMemoryError%7COOM", "context=2", "tail_lines=200"} {
		if !strings.Contains(rawQuery, expected) {
			t.Fatalf("query %q missing %s", rawQuery, expected)
		}
	}
	if !strings.Contains(stdout, "OutOfDirectMemoryError") || strings.Contains(stdout, "\"logs\"") {
		t.Fatalf("pod logs must print raw log lines: %s", stdout)
	}
	structured, stderr, exitCode := runClusterCommand(t, store, "cluster", "k8s-pod-logs", "9", "seatunnel-worker-0", "--output", "json")
	if exitCode != int(clioutput.ExitSuccess) || !strings.Contains(structured, "\"logs\"") {
		t.Fatalf("explicit JSON output must stay structured: code=%d stdout=%s stderr=%s", exitCode, structured, stderr)
	}
}

func TestClusterK8sPrecheckSendsReplicaContext(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/api/v1/capabilities" {
			writeClusterCapabilities(t, writer, "cluster.k8s-precheck", "R0")
			return
		}
		var body map[string]any
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if request.Method != http.MethodPost || request.URL.Path != "/api/v1/clusters/k8s/precheck" ||
			body["checkpoint_pvc"] != "checkpoint" || body["master_replicas"] != float64(2) || body["hybrid_replicas"] != float64(3) {
			t.Fatalf("k8s precheck request mismatch: method=%s path=%s body=%#v", request.Method, request.URL.Path, body)
		}
		_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"passed": true, "items": []any{}}})
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	_, stderr, exitCode := runClusterCommand(t, store,
		"cluster", "k8s-precheck", "--host-id", "1", "--namespace", "seatunnel", "--checkpoint-pvc", "checkpoint",
		"--master-replicas", "2", "--hybrid-replicas", "3")
	if exitCode != int(clioutput.ExitSuccess) {
		t.Fatalf("k8s precheck command failed: code=%d stderr=%s", exitCode, stderr)
	}
}
