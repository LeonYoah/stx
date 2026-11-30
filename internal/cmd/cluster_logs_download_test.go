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

func TestClusterK8sPodLogsDownloadCommand(t *testing.T) {
	const logPayload = "2026-11-29 10:00:01 INFO pod-line-1\n2026-11-29 10:00:02 INFO pod-line-2\n"
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/api/v1/capabilities" {
			writer.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"error_msg": "",
				"data": map[string]any{
					"operations": []map[string]any{
						{
							"operation_id": "cluster.k8s-pod-logs-download",
							"revision":     1,
							"allowed":      true,
							"mode":         "download",
							"risk":         "R0",
						},
					},
				},
			})
			return
		}
		if request.Method != http.MethodGet || request.URL.Path != "/api/v1/clusters/18/k8s/pods/seatunnel-master-0/logs/download" {
			t.Fatalf("unexpected download request: %s %s", request.Method, request.URL.Path)
		}
		writer.Header().Set("Content-Type", "text/plain; charset=utf-8")
		writer.Header().Set("Content-Disposition", `attachment; filename="stx-cluster-18-seatunnel-master-0.log"`)
		_, _ = writer.Write([]byte(logPayload))
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	outputFile := filepath.Join(t.TempDir(), "pod.log")
	stdout, stderr, exitCode := runClusterLogsDownloadCommand(t, store, "cluster", "k8s-pod-logs-download", "18", "seatunnel-master-0", "--file", outputFile)
	if exitCode != int(clioutput.ExitSuccess) || strings.TrimSpace(stderr) != "" {
		t.Fatalf("k8s-pod-logs-download failed: code=%d stdout=%s stderr=%s", exitCode, stdout, stderr)
	}
	content, err := os.ReadFile(outputFile)
	if err != nil || string(content) != logPayload {
		t.Fatalf("downloaded file content=%q err=%v", content, err)
	}
	var envelope map[string]any
	if err := json.Unmarshal([]byte(stdout), &envelope); err != nil {
		t.Fatalf("stdout is not JSON: %v", err)
	}
	data, _ := envelope["data"].(map[string]any)
	if data["file"] != outputFile || data["pod"] != "seatunnel-master-0" || data["size"] != float64(len(logPayload)) {
		t.Fatalf("unexpected JSON result data: %#v", data)
	}

	_, _, conflictCode := runClusterLogsDownloadCommand(t, store, "cluster", "k8s-pod-logs-download", "18", "seatunnel-master-0", "--file", outputFile)
	if conflictCode != int(clioutput.ExitConflict) {
		t.Fatalf("expected conflict exit code %d, got %d", clioutput.ExitConflict, conflictCode)
	}
}

func TestClusterNodeLogsDownloadCommand(t *testing.T) {
	const logPayload = "2026-11-29 10:00:01 INFO node-line-1\n"
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/api/v1/capabilities" {
			writer.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"error_msg": "",
				"data": map[string]any{
					"operations": []map[string]any{
						{
							"operation_id": "cluster.node.logs-download",
							"revision":     1,
							"allowed":      true,
							"mode":         "download",
							"risk":         "R0",
						},
					},
				},
			})
			return
		}
		if request.Method != http.MethodGet || request.URL.Path != "/api/v1/clusters/6/nodes/2/logs/download" {
			t.Fatalf("unexpected download request: %s %s", request.Method, request.URL.Path)
		}
		if request.URL.Query().Get("mode") != "tail" || request.URL.Query().Get("lines") != "1000" || request.URL.Query().Get("filter") != "ERROR" {
			t.Fatalf("unexpected query: %s", request.URL.RawQuery)
		}
		writer.Header().Set("Content-Type", "text/plain; charset=utf-8")
		writer.Header().Set("Content-Disposition", `attachment; filename="stx-cluster-6-node-2.log"`)
		_, _ = writer.Write([]byte(logPayload))
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	outputFile := filepath.Join(t.TempDir(), "node.log")
	stdout, stderr, exitCode := runClusterLogsDownloadCommand(t, store, "cluster", "node", "logs-download", "6", "2", "--mode", "tail", "--lines", "1000", "--filter", "ERROR", "--file", outputFile)
	if exitCode != int(clioutput.ExitSuccess) || strings.TrimSpace(stderr) != "" {
		t.Fatalf("node logs-download failed: code=%d stdout=%s stderr=%s", exitCode, stdout, stderr)
	}
	content, err := os.ReadFile(outputFile)
	if err != nil || string(content) != logPayload {
		t.Fatalf("downloaded file content=%q err=%v", content, err)
	}
	var envelope map[string]any
	if err := json.Unmarshal([]byte(stdout), &envelope); err != nil {
		t.Fatalf("stdout is not JSON: %v", err)
	}
	data, _ := envelope["data"].(map[string]any)
	if data["file"] != outputFile || data["cluster_id"] != float64(6) || data["node_id"] != float64(2) {
		t.Fatalf("unexpected JSON result data: %#v", data)
	}
}

func runClusterLogsDownloadCommand(t *testing.T, store *cliConfig.Store, args ...string) (string, string, int) {
	t.Helper()
	root := &cobra.Command{Use: "stx", SilenceUsage: true, SilenceErrors: true}
	clioutput.AddGlobalFlags(root)
	clusterCmd := &cobra.Command{Use: "cluster"}
	nodeCmd := &cobra.Command{Use: "node"}
	provider := func() (*cliConfig.Store, error) { return store, nil }
	clusterCmd.AddCommand(newClusterK8sPodLogsDownloadCommand(provider), nodeCmd)
	nodeCmd.AddCommand(newClusterNodeLogsDownloadCommand(provider))
	root.AddCommand(clusterCmd)

	var stdout, stderr bytes.Buffer
	exitCode := executeCommand(root, args, &stdout, &stderr)
	return stdout.String(), stderr.String(), exitCode
}
