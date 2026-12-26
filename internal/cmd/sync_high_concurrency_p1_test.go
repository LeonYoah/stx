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
	"sync/atomic"
	"testing"
	"time"

	clioutput "github.com/LeonYoah/stx/internal/cli/output"
)

func TestSteppedPollBackoffAndJitterBounds(t *testing.T) {
	if got := steppedPollBaseInterval(0); got != 3*time.Second {
		t.Fatalf("0s base = %s, want 3s", got)
	}
	if got := steppedPollBaseInterval(29 * time.Second); got != 3*time.Second {
		t.Fatalf("29s base = %s, want 3s", got)
	}
	if got := steppedPollBaseInterval(30 * time.Second); got != 10*time.Second {
		t.Fatalf("30s base = %s, want 10s", got)
	}
	if got := steppedPollBaseInterval(4*time.Minute + 59*time.Second); got != 10*time.Second {
		t.Fatalf("4m59s base = %s, want 10s", got)
	}
	if got := steppedPollBaseInterval(5 * time.Minute); got != 20*time.Second {
		t.Fatalf("5m base = %s, want 20s", got)
	}

	if got := applyJitter(10*time.Second, 0.20, 0.0); got != 8*time.Second {
		t.Fatalf("min jitter = %s, want 8s", got)
	}
	if got := applyJitter(10*time.Second, 0.20, 0.5); got != 10*time.Second {
		t.Fatalf("mid jitter = %s, want 10s", got)
	}
	if got := applyJitter(10*time.Second, 0.20, 1.0); got != 12*time.Second {
		t.Fatalf("max jitter = %s, want 12s", got)
	}
}

func TestWaitSyncJobLogModeOnFailureAndWatchZero(t *testing.T) {
	runCase := func(t *testing.T, terminalStatus string, wantExit int, wantLogCalls int32) string {
		t.Helper()
		var jobPolls atomic.Int32
		var logCalls atomic.Int32
		var sawWatchZero atomic.Bool

		server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			writer.Header().Set("Content-Type", "application/json")
			switch request.URL.Path {
			case "/api/v1/capabilities":
				writeSyncCapabilities(t, writer, "sync.task.submit", "R2")
			case "/api/v1/sync/tasks/42":
				_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"id": 42, "mode": "batch"}})
			case "/api/v1/sync/tasks/42/submit":
				_ = json.NewEncoder(writer).Encode(map[string]any{
					"data": map[string]any{"id": 501, "task_id": 42, "status": "running", "sync_state": "ok"},
				})
			case "/api/v1/sync/jobs/501/wait":
				http.NotFound(writer, request)
			case "/api/v1/sync/jobs/501":
				if request.URL.Query().Get("watch") == "0" {
					sawWatchZero.Store(true)
				}
				n := jobPolls.Add(1)
				status := "running"
				errMsg := ""
				if n >= 2 {
					status = terminalStatus
					if status == "failed" {
						errMsg = "boom"
					}
				}
				_ = json.NewEncoder(writer).Encode(map[string]any{
					"data": map[string]any{
						"id":            501,
						"task_id":       42,
						"status":        status,
						"sync_state":    "ok",
						"error_message": errMsg,
						"result_preview": map[string]any{
							"metrics": map[string]any{"SourceReceivedCount": float64(12), "SinkWriteCount": float64(12)},
						},
					},
				})
			case "/api/v1/sync/jobs/501/logs":
				logCalls.Add(1)
				_ = json.NewEncoder(writer).Encode(map[string]any{
					"data": map[string]any{"logs": "ERROR stacktrace line\n", "next_offset": "22"},
				})
			default:
				t.Fatalf("unexpected path: %s", request.URL.Path)
			}
		}))
		defer server.Close()

		shortenWaitIntervals(t)
		store := newExecutionTestStore(t, server.URL, "test-token")
		_, stderr, code := runSyncCommand(t, store,
			"sync", "task", "submit", "42",
			"--confirm", "--wait", "--close-job=false",
			"--log-mode", "on-failure",
		)
		if code != wantExit {
			t.Fatalf("status=%s code=%d want=%d stderr=%s", terminalStatus, code, wantExit, stderr)
		}
		if !sawWatchZero.Load() {
			t.Fatal("CLI --wait must pass watch=0 on GET /api/v1/sync/jobs/:id")
		}
		if got := logCalls.Load(); got != wantLogCalls {
			t.Fatalf("status=%s logCalls=%d want=%d", terminalStatus, got, wantLogCalls)
		}
		if !strings.Contains(stderr, "/sync?task=42&job=501") {
			t.Fatalf("expected STX job detail link in stderr: %s", stderr)
		}
		if !strings.Contains(stderr, "STX metrics") {
			t.Fatalf("expected metrics block in on-failure mode: %s", stderr)
		}
		return stderr
	}

	t.Run("success skips logs", func(t *testing.T) {
		stderr := runCase(t, "success", int(clioutput.ExitSuccess), 0)
		if strings.Contains(stderr, "ERROR stacktrace line") {
			t.Fatalf("unexpected error logs on success: %s", stderr)
		}
	})

	t.Run("failure pulls tail logs once", func(t *testing.T) {
		stderr := runCase(t, "failed", int(clioutput.ExitExecution), 1)
		if !strings.Contains(stderr, "ERROR stacktrace line") {
			t.Fatalf("expected failure tail log in stderr: %s", stderr)
		}
	})
}

func TestWaitSyncJobLogModeSummaryNeverCallsLogsEvenOnFailure(t *testing.T) {
	var logCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch request.URL.Path {
		case "/api/v1/capabilities":
			writeSyncCapabilities(t, writer, "sync.task.submit", "R2")
		case "/api/v1/sync/tasks/42":
			_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"id": 42, "mode": "batch"}})
		case "/api/v1/sync/tasks/42/submit":
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"data": map[string]any{"id": 502, "task_id": 42, "status": "running", "sync_state": "ok"},
			})
		case "/api/v1/sync/jobs/502/wait":
			http.NotFound(writer, request)
		case "/api/v1/sync/jobs/502":
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"data": map[string]any{"id": 502, "task_id": 42, "status": "failed", "sync_state": "ok", "error_message": "failed"},
			})
		case "/api/v1/sync/jobs/502/logs":
			logCalls.Add(1)
			_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"logs": "should not be read\n"}})
		default:
			t.Fatalf("unexpected path: %s", request.URL.Path)
		}
	}))
	defer server.Close()

	shortenWaitIntervals(t)
	store := newExecutionTestStore(t, server.URL, "test-token")
	_, stderr, code := runSyncCommand(t, store,
		"sync", "task", "submit", "42",
		"--confirm", "--wait", "--close-job=false",
		"--log-mode", "summary",
	)
	if code != int(clioutput.ExitExecution) {
		t.Fatalf("code=%d want=%d stderr=%s", code, clioutput.ExitExecution, stderr)
	}
	if logCalls.Load() != 0 {
		t.Fatalf("summary mode must never call /logs, got %d", logCalls.Load())
	}
}

func TestWaitSyncJobRejectsInvalidLogMode(t *testing.T) {
	store := newExecutionTestStore(t, "http://127.0.0.1:17800", "test-token")
	_, stderr, code := runSyncCommand(t, store,
		"sync", "task", "submit", "42",
		"--confirm", "--wait", "--log-mode", "invalid",
	)
	if code != int(clioutput.ExitUsage) {
		t.Fatalf("expected exit usage %d, got %d stderr=%s", clioutput.ExitUsage, code, stderr)
	}
}
