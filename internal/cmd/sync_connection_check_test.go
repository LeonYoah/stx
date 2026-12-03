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
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	clioutput "github.com/LeonYoah/stx/internal/cli/output"
)

func TestSyncTaskTestConnectionsPollsBackgroundTest(t *testing.T) {
	previous := syncConnectionTestPollInterval
	syncConnectionTestPollInterval = time.Millisecond
	t.Cleanup(func() { syncConnectionTestPollInterval = previous })
	polls := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch {
		case request.URL.Path == "/api/v1/capabilities":
			writeSyncCapabilities(t, writer, "sync.task.connection-test.start", "R0")
		case request.Method == http.MethodPost && request.URL.Path == "/api/v1/sync/tasks/7/connection-tests":
			_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"analysis_id": "ct-1", "status": "running", "nodes": []any{}}})
		case request.Method == http.MethodGet && request.URL.Path == "/api/v1/sync/analyses/ct-1":
			polls++
			if polls == 1 {
				_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"analysis_id": "ct-1", "status": "running", "nodes": []any{
					map[string]any{"node_id": "source-0", "connector_type": "Source[0]-Jdbc", "status": "running", "table_total": 45, "table_checked": 20},
				}}})
				return
			}
			_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"analysis_id": "ct-1", "status": "succeeded", "nodes": []any{
				map[string]any{"node_id": "source-0", "connector_type": "Source[0]-Jdbc", "status": "success", "table_total": 45, "table_verified": 45, "duration_ms": 1500},
			}, "result": map[string]any{"valid": true, "summary": "ok"}}})
		default:
			t.Fatalf("unexpected request: %s %s", request.Method, request.URL.Path)
		}
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	stdout, stderr, exitCode := runSyncCommand(t, store, "sync", "task", "test-connections", "7", "--events-json")
	if exitCode != int(clioutput.ExitSuccess) {
		t.Fatalf("test-connections failed: code=%d stdout=%s stderr=%s", exitCode, stdout, stderr)
	}
	if !strings.Contains(stdout, `"valid":true`) {
		t.Fatalf("stdout should contain the final result: %s", stdout)
	}
	if !strings.Contains(stderr, "20/45 tables") || !strings.Contains(stderr, "45/45 tables 1.5s") {
		t.Fatalf("stderr should report table progress: %s", stderr)
	}
	for _, line := range strings.Split(strings.TrimSpace(stderr), "\n") {
		if !json.Valid([]byte(line)) {
			t.Fatalf("stderr line is not JSON: %q", line)
		}
	}
}

func TestSyncTaskTestConnectionsFallsBackToLegacyEndpoint(t *testing.T) {
	legacyCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch request.URL.Path {
		case "/api/v1/capabilities":
			writeSyncCapabilities(t, writer, "sync.task.get", "R0")
		case "/api/v1/sync/tasks/7/test-connections":
			legacyCalls++
			_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"valid": false, "summary": "failed"}})
		default:
			t.Fatalf("unexpected request: %s %s", request.Method, request.URL.Path)
		}
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	stdout, stderr, exitCode := runSyncCommand(t, store, "sync", "task", "test-connections", "7")
	if exitCode != int(clioutput.ExitSuccess) || legacyCalls != 1 {
		t.Fatalf("legacy fallback failed: code=%d calls=%d stdout=%s stderr=%s", exitCode, legacyCalls, stdout, stderr)
	}
}

func TestSyncTaskTestConnectionsReportsCancelledTest(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch request.URL.Path {
		case "/api/v1/capabilities":
			writeSyncCapabilities(t, writer, "sync.task.connection-test.start", "R0")
		case "/api/v1/sync/tasks/7/connection-tests":
			_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"analysis_id": "ct-2", "status": "cancelled"}})
		default:
			t.Fatalf("unexpected request: %s %s", request.Method, request.URL.Path)
		}
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	_, stderr, exitCode := runSyncCommand(t, store, "sync", "task", "test-connections", "7")
	if exitCode != int(clioutput.ExitConflict) || !strings.Contains(stderr, "cancelled") {
		t.Fatalf("cancelled test should exit with conflict: code=%d stderr=%s", exitCode, stderr)
	}
}

func TestSyncTaskDAGAndSaveModePollBackgroundAnalysis(t *testing.T) {
	previous := syncConnectionTestPollInterval
	syncConnectionTestPollInterval = time.Millisecond
	t.Cleanup(func() { syncConnectionTestPollInterval = previous })
	cases := []struct {
		args      []string
		operation string
		startPath string
		result    map[string]any
		want      string
	}{
		{[]string{"sync", "task", "dag", "7"}, "sync.task.dag-analysis.start", "/api/v1/sync/tasks/7/dag-analyses", map[string]any{"dag": map[string]any{"simple_graph": true}}, `"simple_graph":true`},
		{[]string{"sync", "task", "preview-savemode", "7"}, "sync.task.sink-savemode-analysis.start", "/api/v1/sync/tasks/7/sink-savemode-analyses", map[string]any{"save_mode_preview": map[string]any{"supported": true}}, `"supported":true`},
	}
	for _, tc := range cases {
		t.Run(tc.operation, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				writer.Header().Set("Content-Type", "application/json")
				switch {
				case request.URL.Path == "/api/v1/capabilities":
					writeSyncCapabilities(t, writer, tc.operation, "R0")
				case request.Method == http.MethodPost && request.URL.Path == tc.startPath:
					_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"analysis_id": "an-1", "status": "running", "nodes": []any{}}})
				case request.Method == http.MethodGet && request.URL.Path == "/api/v1/sync/analyses/an-1":
					data := map[string]any{"analysis_id": "an-1", "status": "succeeded", "nodes": []any{
						map[string]any{"node_id": "savemode-0", "kind": "savemode", "connector_type": "Sink[0]-Jdbc", "status": "success", "table_total": 45, "table_checked": 45},
					}}
					for key, value := range tc.result {
						data[key] = value
					}
					_ = json.NewEncoder(writer).Encode(map[string]any{"data": data})
				default:
					t.Fatalf("unexpected request: %s %s", request.Method, request.URL.Path)
				}
			}))
			defer server.Close()

			store := newExecutionTestStore(t, server.URL, "test-token")
			stdout, stderr, exitCode := runSyncCommand(t, store, tc.args...)
			if exitCode != int(clioutput.ExitSuccess) {
				t.Fatalf("command failed: code=%d stdout=%s stderr=%s", exitCode, stdout, stderr)
			}
			if !strings.Contains(stdout, tc.want) {
				t.Fatalf("stdout should contain result: %s", stdout)
			}
			if !strings.Contains(stderr, "Sink[0]-Jdbc SaveMode success 45/45 tables") {
				t.Fatalf("stderr should report SaveMode progress: %s", stderr)
			}
		})
	}
}
