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
	"testing"

	cliConfig "github.com/LeonYoah/stx/internal/cli/config"
	clioutput "github.com/LeonYoah/stx/internal/cli/output"
	"github.com/spf13/cobra"
)

func TestHostCreateSendsBodyAndSafetyHeaders(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/api/v1/capabilities" {
			writeHostCapabilities(t, writer, "host.create")
			return
		}
		if request.Method != http.MethodPost || request.URL.Path != "/api/v1/hosts" {
			t.Fatalf("创建主机请求错误: %s %s", request.Method, request.URL.Path)
		}
		if request.Header.Get("X-STX-Confirm") != "true" || request.Header.Get("Idempotency-Key") != "host-create-key" {
			t.Fatalf("主机安全请求头错误: %#v", request.Header)
		}
		var body map[string]any
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body["environment"] != "prod" || body["name"] != "cli-host" || body["host_type"] != "bare_metal" || body["ip_address"] != "192.0.2.20" || body["ssh_port"] != float64(2222) {
			t.Fatalf("创建主机正文错误: %#v", body)
		}
		_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"id": 11, "name": "cli-host"}})
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	stdout, stderr, exitCode := runHostWriteCommand(t, store, "host", "create", "--name", "cli-host", "--environment", "prod", "--host-type", "bare_metal", "--ip-address", "192.0.2.20", "--ssh-port", "2222", "--confirm", "--idempotency-key", "host-create-key")
	if exitCode != int(clioutput.ExitSuccess) || !bytes.Contains([]byte(stdout), []byte(`"operation_id":"host.create"`)) {
		t.Fatalf("创建主机命令失败: code=%d stdout=%s stderr=%s", exitCode, stdout, stderr)
	}
}

func TestHostCreateForwardsK8sDefaultServiceAccountFlag(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/api/v1/capabilities" {
			writeHostCapabilities(t, writer, "host.create")
			return
		}
		var body map[string]any
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body["k8s_default_service_account"] != "seatunnel-runner" {
			t.Fatalf("expected k8s_default_service_account=seatunnel-runner, got %#v", body)
		}
		_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"id": 12, "name": "k8s-cli"}})
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	_, stderr, exitCode := runHostWriteCommand(
		t, store,
		"host", "create",
		"--name", "k8s-cli",
		"--host-type", "kubernetes",
		"--k8s-auth-mode", "token",
		"--k8s-access-mode", "external",
		"--k8s-context", "prod-ctx",
		"--k8s-api-url", "https://127.0.0.1:6443",
		"--k8s-token", "tok",
		"--k8s-namespace", "seatunnel",
		"--k8s-default-service-account", "seatunnel-runner",
		"--confirm",
	)
	if exitCode != int(clioutput.ExitSuccess) {
		t.Fatalf("k8s create failed: code=%d stderr=%s", exitCode, stderr)
	}
}

func TestHostTestK8sAndInspectKubeconfigCommands(t *testing.T) {
	kcFile := filepath.Join(t.TempDir(), "kubeconfig.yaml")
	if err := os.WriteFile(kcFile, []byte("apiVersion: v1\nkind: Config\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var sawTest, sawInspect bool
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(request.Body).Decode(&body)
		switch request.URL.Path {
		case "/api/v1/hosts/k8s/test-connection":
			sawTest = true
			if body["k8s_auth_mode"] != "kubeconfig" || body["k8s_context"] != "prod" {
				t.Fatalf("unexpected test-k8s body: %#v", body)
			}
			_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"connected": true}})
		case "/api/v1/hosts/k8s/inspect-kubeconfig":
			sawInspect = true
			if body["context"] != "prod" {
				t.Fatalf("unexpected inspect-kubeconfig body: %#v", body)
			}
			_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"valid": true}})
		default:
			t.Fatalf("unexpected path: %s", request.URL.Path)
		}
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	if _, stderr, code := runHostWriteCommand(t, store, "host", "test-k8s", "--k8s-auth-mode", "kubeconfig", "--k8s-kubeconfig", "@"+kcFile, "--k8s-context", "prod"); code != int(clioutput.ExitSuccess) {
		t.Fatalf("test-k8s failed: code=%d stderr=%s", code, stderr)
	}
	if _, stderr, code := runHostWriteCommand(t, store, "host", "inspect-kubeconfig", "--kubeconfig", "@"+kcFile, "--context", "prod"); code != int(clioutput.ExitSuccess) {
		t.Fatalf("inspect-kubeconfig failed: code=%d stderr=%s", code, stderr)
	}
	if !sawTest || !sawInspect {
		t.Fatalf("expected both handlers called, sawTest=%v sawInspect=%v", sawTest, sawInspect)
	}
}

func TestHostUpdateAcceptsCompleteRequestFile(t *testing.T) {
	requestFile := filepath.Join(t.TempDir(), "host-update.json")
	if err := os.WriteFile(requestFile, []byte(`{"description":"from-file","ssh_port":2200,"environment":"prod"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/api/v1/capabilities" {
			writeHostCapabilities(t, writer, "host.update")
			return
		}
		var body map[string]any
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if request.Method != http.MethodPut || request.URL.Path != "/api/v1/hosts/10" || body["environment"] != "" || body["description"] != "from-file" || body["ssh_port"] != float64(2200) {
			t.Fatalf("更新主机请求错误: method=%s path=%s body=%#v", request.Method, request.URL.Path, body)
		}
		_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"id": 10, "description": "from-file"}})
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	_, stderr, exitCode := runHostWriteCommand(t, store, "host", "update", "10", "--request-file", requestFile, "--environment=", "--confirm")
	if exitCode != int(clioutput.ExitSuccess) {
		t.Fatalf("更新主机命令失败: code=%d stderr=%s", exitCode, stderr)
	}
}

func TestHostWriteRequiresConfirmationBeforeNetwork(t *testing.T) {
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls++ }))
	defer server.Close()
	store := newExecutionTestStore(t, server.URL, "test-token")
	_, stderr, exitCode := runHostWriteCommand(t, store, "host", "create", "--name", "cli-host", "--environment", "prod", "--ip-address", "192.0.2.20")
	if exitCode != int(clioutput.ExitConflict) || calls != 0 {
		t.Fatalf("缺少确认时仍发起请求: code=%d calls=%d stderr=%s", exitCode, calls, stderr)
	}
}

func TestHostK8sLocalCommands(t *testing.T) {
	var sawGet, sawPost bool
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		if request.URL.Path == "/api/v1/capabilities" {
			_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{
				"operations": []map[string]any{
					{"operation_id": "host.k8s-local", "revision": 1, "allowed": true, "mode": "normal", "risk": "R0"},
					{"operation_id": "host.k8s-local-register", "revision": 1, "allowed": true, "mode": "normal", "risk": "R1"},
				},
			}})
			return
		}
		if request.Method == http.MethodGet && request.URL.Path == "/api/v1/hosts/k8s/local" {
			sawGet = true
			_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"available": true, "target_namespaces": []string{"stx-system"}}})
			return
		}
		if request.Method == http.MethodPost && request.URL.Path == "/api/v1/hosts/k8s/local" {
			sawPost = true
			var input map[string]any
			if err := json.NewDecoder(request.Body).Decode(&input); err != nil || input["environment"] != "test" {
				t.Errorf("register environment %v %v", input, err)
			}
			if request.Header.Get("X-STX-Confirm") != "true" {
				t.Fatalf("register must carry X-STX-Confirm header: %#v", request.Header)
			}
			_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"id": 42, "name": "local"}})
			return
		}
		t.Fatalf("unexpected request: %s %s", request.Method, request.URL.Path)
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	if _, stderr, code := runHostWriteCommand(t, store, "host", "k8s", "local"); code != int(clioutput.ExitSuccess) {
		t.Fatalf("host k8s local failed: code=%d stderr=%s", code, stderr)
	}
	_, stderr, code := runHostWriteCommand(t, store, "host", "k8s", "local", "register")
	if code != int(clioutput.ExitConflict) {
		t.Fatalf("register without --confirm must require confirmation: code=%d stderr=%s", code, stderr)
	}
	if _, stderr, code = runHostWriteCommand(t, store, "host", "k8s", "local", "register", "--environment", "test", "--confirm"); code != int(clioutput.ExitSuccess) {
		t.Fatalf("host k8s local register failed: code=%d stderr=%s", code, stderr)
	}
	if !sawGet || !sawPost {
		t.Fatalf("expected GET and POST requests, sawGet=%v sawPost=%v", sawGet, sawPost)
	}
}

func runHostWriteCommand(t *testing.T, store *cliConfig.Store, args ...string) (string, string, int) {
	t.Helper()
	storeProvider := func() (*cliConfig.Store, error) { return store, nil }
	root := &cobra.Command{Use: "stx", SilenceUsage: true, SilenceErrors: true}
	clioutput.AddGlobalFlags(root)
	root.AddCommand(newGeneratedCommands(storeProvider)...)
	addHostWriteCommands(root, storeProvider)
	var stdout, stderr bytes.Buffer
	exitCode := executeCommand(root, args, &stdout, &stderr)
	return stdout.String(), stderr.String(), exitCode
}

func writeHostCapabilities(t *testing.T, writer http.ResponseWriter, operationID string) {
	t.Helper()
	writer.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{
		"operations": []map[string]any{{"operation_id": operationID, "revision": 1, "allowed": true, "mode": "normal", "risk": "R1"}},
	}}); err != nil {
		t.Fatalf("写入主机能力响应失败: %v", err)
	}
}

func TestHostEnvironmentFlags(t *testing.T) {
	for _, args := range [][]string{{"host", "list"}, {"host", "list", "--environment="}, {"host", "list", "--environment=dev"}, {"host", "update", "4", "--environment=", "--confirm"}, {"host", "update", "4", "--description=x", "--confirm"}} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/capabilities" {
				writeHostCapabilities(t, w, "host."+args[1])
				return
			}
			if args[1] == "list" {
				if r.URL.Query().Has("environment") != (len(args) > 2) || (len(args) > 2 && "--environment="+r.URL.Query().Get("environment") != args[2]) {
					t.Errorf("unexpected query %s for %v", r.URL, args)
				}
			} else {
				var input map[string]any
				if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
					t.Error(err)
				}
				val, ok := input["environment"]
				if ok != (args[3] == "--environment=") || (ok && val != "") {
					t.Errorf("unexpected body %v", input)
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"environment": "dev"}})
		}))
		store := newExecutionTestStore(t, server.URL, "test-token")
		stdout, stderr, code := runHostWriteCommand(t, store, args...)
		server.Close()
		if code != 0 || !bytes.Contains([]byte(stdout), []byte(`"environment":"dev"`)) {
			t.Fatalf("%v %d %s %s", args, code, stdout, stderr)
		}
	}
}
