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
	"sync"
	"sync/atomic"
	"testing"
	"time"

	clioutput "github.com/LeonYoah/stx/internal/cli/output"
)

func TestWaitSyncJobPrefersLongPollAndWakesImmediately(t *testing.T) {
	var waitCalls atomic.Int32
	var pollCalls atomic.Int32
	var gotSinceStatus atomic.Value
	var gotTimeout atomic.Value

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch request.URL.Path {
		case "/api/v1/capabilities":
			writeSyncCapabilities(t, writer, "sync.task.submit", "R2")
		case "/api/v1/sync/tasks/42":
			_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"id": 42, "mode": "batch"}})
		case "/api/v1/sync/tasks/42/submit":
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"data": map[string]any{
					"id":         601,
					"task_id":    42,
					"status":     "running",
					"sync_state": "ok",
					"updated_at": "2026-12-26T10:00:00Z",
				},
			})
		case "/api/v1/sync/jobs/601/wait":
			waitCalls.Add(1)
			gotSinceStatus.Store(request.URL.Query().Get("since_status"))
			gotTimeout.Store(request.URL.Query().Get("timeout"))
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"data": map[string]any{
					"id":         601,
					"task_id":    42,
					"status":     "success",
					"sync_state": "ok",
					"updated_at": "2026-12-26T10:00:01Z",
				},
			})
		case "/api/v1/sync/jobs/601":
			pollCalls.Add(1)
			_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"id": 601, "status": "success"}})
		default:
			t.Fatalf("unexpected path: %s", request.URL.Path)
		}
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	_, stderr, code := runSyncCommand(t, store,
		"sync", "task", "submit", "42",
		"--confirm", "--wait", "--close-job=false",
		"--log-mode", "on-failure",
	)
	if code != int(clioutput.ExitSuccess) {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	if waitCalls.Load() != 1 {
		t.Fatalf("expected 1 /wait call, got %d", waitCalls.Load())
	}
	if pollCalls.Load() != 0 {
		t.Fatalf("expected 0 fallback /jobs/:id calls, got %d", pollCalls.Load())
	}
	if gotSinceStatus.Load() != "running" {
		t.Fatalf("expected since_status=running, got %v", gotSinceStatus.Load())
	}
	if gotTimeout.Load() != "25" {
		t.Fatalf("expected timeout=25 for on-failure mode, got %v", gotTimeout.Load())
	}
}

func TestWaitSyncJobFallsBackWhenLongPollReturnsUnsupportedStatus(t *testing.T) {
	for _, statusCode := range []int{http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusNotImplemented} {
		t.Run(http.StatusText(statusCode), func(t *testing.T) {
			var waitCalls atomic.Int32
			var pollCalls atomic.Int32

			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				writer.Header().Set("Content-Type", "application/json")
				switch request.URL.Path {
				case "/api/v1/capabilities":
					writeSyncCapabilities(t, writer, "sync.task.submit", "R2")
				case "/api/v1/sync/tasks/42":
					_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"id": 42, "mode": "batch"}})
				case "/api/v1/sync/tasks/42/submit":
					_ = json.NewEncoder(writer).Encode(map[string]any{
						"data": map[string]any{"id": 602, "task_id": 42, "status": "running", "sync_state": "ok"},
					})
				case "/api/v1/sync/jobs/602/wait":
					waitCalls.Add(1)
					writer.WriteHeader(statusCode)
					_ = json.NewEncoder(writer).Encode(map[string]any{"error_msg": "unsupported"})
				case "/api/v1/sync/jobs/602":
					n := pollCalls.Add(1)
					st := "running"
					if n >= 2 {
						st = "success"
					}
					_ = json.NewEncoder(writer).Encode(map[string]any{
						"data": map[string]any{"id": 602, "task_id": 42, "status": st, "sync_state": "ok"},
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
				"--log-mode", "summary",
			)
			if code != int(clioutput.ExitSuccess) {
				t.Fatalf("status=%d code=%d stderr=%s", statusCode, code, stderr)
			}
			if waitCalls.Load() != 1 {
				t.Fatalf("expected /wait attempted once before fallback, got %d", waitCalls.Load())
			}
			if pollCalls.Load() < 2 {
				t.Fatalf("expected fallback polling >=2, got %d", pollCalls.Load())
			}
		})
	}
}

func TestSubmitRetriesOn429PreservingIdempotencyKeyAndExternalRef(t *testing.T) {
	var (
		mu             sync.Mutex
		submitAttempts int
		keys           []string
		refs           []string
	)

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch request.URL.Path {
		case "/api/v1/capabilities":
			writeSyncCapabilities(t, writer, "sync.task.submit", "R2")
		case "/api/v1/sync/tasks/42":
			_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"id": 42, "mode": "batch"}})
		case "/api/v1/sync/tasks/42/submit":
			var body map[string]any
			_ = json.NewDecoder(request.Body).Decode(&body)
			ref, _ := body["external_ref"].(string)
			key := request.Header.Get("Idempotency-Key")
			mu.Lock()
			submitAttempts++
			attempt := submitAttempts
			keys = append(keys, key)
			refs = append(refs, ref)
			mu.Unlock()
			if attempt <= 3 {
				writer.Header().Set("Retry-After", "2")
				writer.WriteHeader(http.StatusTooManyRequests)
				_ = json.NewEncoder(writer).Encode(map[string]any{
					"error_code": "SYNC_SUBMIT_RATE_LIMITED",
					"error_msg":  "rate limited",
				})
				return
			}
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"data": map[string]any{"id": 701, "task_id": 42, "status": "running", "external_ref": ref},
			})
		default:
			t.Fatalf("unexpected path: %s", request.URL.Path)
		}
	}))
	defer server.Close()

	prevDelay := submitRateLimitDelayFn
	var observedBases []time.Duration
	submitRateLimitDelayFn = func(base time.Duration, _ int) time.Duration {
		observedBases = append(observedBases, base)
		return time.Millisecond
	}
	t.Cleanup(func() { submitRateLimitDelayFn = prevDelay })

	store := newExecutionTestStore(t, server.URL, "test-token")
	_, stderr, code := runSyncCommand(t, store,
		"sync", "task", "submit", "42",
		"--confirm",
		"--external-ref", "ds:100:200",
	)
	if code != int(clioutput.ExitSuccess) {
		t.Fatalf("expected success after 429 retries, got code=%d stderr=%s", code, stderr)
	}
	if submitAttempts != 4 {
		t.Fatalf("expected 4 attempts (3x429 + 1x200), got %d", submitAttempts)
	}
	if len(observedBases) != 3 || observedBases[0] != 2*time.Second {
		t.Fatalf("expected Retry-After=2s parsed, got %v", observedBases)
	}
	for i := 1; i < len(keys); i++ {
		if keys[i] == "" || keys[i] != keys[0] {
			t.Fatalf("Idempotency-Key drifted across retries: %v", keys)
		}
		if refs[i] != "ds:100:200" {
			t.Fatalf("external_ref drifted across retries: %v", refs)
		}
	}
	if !strings.Contains(stderr, "rate_limited") {
		t.Fatalf("expected rate_limited warning in stderr: %s", stderr)
	}
}

func TestWaitSyncJobRecoversFrom503AndDisconnectWithoutCancelling(t *testing.T) {
	var waitAttempt atomic.Int32
	var cancelCalls atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/api/v1/capabilities":
			writer.Header().Set("Content-Type", "application/json")
			writeSyncCapabilities(t, writer, "sync.task.submit", "R2")
		case "/api/v1/sync/tasks/42":
			writer.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"id": 42, "mode": "batch"}})
		case "/api/v1/sync/tasks/42/submit":
			writer.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"data": map[string]any{"id": 801, "task_id": 42, "status": "running", "sync_state": "ok"},
			})
		case "/api/v1/sync/jobs/801/wait":
			n := waitAttempt.Add(1)
			switch n {
			case 1:
				writer.WriteHeader(http.StatusServiceUnavailable)
				_, _ = writer.Write([]byte(`{"error_msg":"restarting"}`))
			case 2:
				writer.WriteHeader(http.StatusBadGateway)
				_, _ = writer.Write([]byte(`{"error_msg":"bad gateway"}`))
			case 3:
				if hj, ok := writer.(http.Hijacker); ok {
					conn, _, err := hj.Hijack()
					if err == nil {
						_ = conn.Close()
						return
					}
				}
				writer.WriteHeader(http.StatusGatewayTimeout)
			default:
				writer.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(writer).Encode(map[string]any{
					"data": map[string]any{"id": 801, "task_id": 42, "status": "success", "sync_state": "ok"},
				})
			}
		case "/api/v1/sync/jobs/801/cancel":
			cancelCalls.Add(1)
			writer.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"id": 801, "status": "canceled"}})
		default:
			t.Fatalf("unexpected path: %s", request.URL.Path)
		}
	}))
	defer server.Close()

	prevReconnect := jobWaitReconnectDelayFn
	jobWaitReconnectDelayFn = func(_ int) time.Duration { return 2 * time.Millisecond }
	t.Cleanup(func() { jobWaitReconnectDelayFn = prevReconnect })

	store := newExecutionTestStore(t, server.URL, "test-token")
	_, stderr, code := runSyncCommand(t, store,
		"sync", "task", "submit", "42",
		"--confirm", "--wait", "--close-job=true",
		"--log-mode", "summary",
	)
	if code != int(clioutput.ExitSuccess) {
		t.Fatalf("expected recovery to succeed, got code=%d stderr=%s", code, stderr)
	}
	if cancelCalls.Load() != 0 {
		t.Fatalf("transient control plane errors must never cancel engine job, got %d cancels", cancelCalls.Load())
	}
	if waitAttempt.Load() != 4 {
		t.Fatalf("expected 4 wait attempts, got %d", waitAttempt.Load())
	}
	if !strings.Contains(stderr, "reconnecting") {
		t.Fatalf("expected reconnect warning in stderr: %s", stderr)
	}
}

func TestWaitSyncJobUnreachableTimeoutExitsWithoutCancellingEngineJob(t *testing.T) {
	var cancelCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch request.URL.Path {
		case "/api/v1/capabilities":
			writeSyncCapabilities(t, writer, "sync.task.submit", "R2")
		case "/api/v1/sync/tasks/42":
			_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"id": 42, "mode": "batch"}})
		case "/api/v1/sync/tasks/42/submit":
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"data": map[string]any{"id": 802, "task_id": 42, "status": "running", "sync_state": "ok"},
			})
		case "/api/v1/sync/jobs/802/wait":
			writer.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(writer).Encode(map[string]any{"error_msg": "control plane down"})
		case "/api/v1/sync/jobs/802/cancel":
			cancelCalls.Add(1)
			_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"id": 802, "status": "canceled"}})
		default:
			t.Fatalf("unexpected path: %s", request.URL.Path)
		}
	}))
	defer server.Close()

	prevReconnect := jobWaitReconnectDelayFn
	prevWindow := jobWaitUnreachableWindow
	jobWaitReconnectDelayFn = func(_ int) time.Duration { return 5 * time.Millisecond }
	jobWaitUnreachableWindow = 40 * time.Millisecond
	t.Cleanup(func() {
		jobWaitReconnectDelayFn = prevReconnect
		jobWaitUnreachableWindow = prevWindow
	})

	store := newExecutionTestStore(t, server.URL, "test-token")
	_, stderr, code := runSyncCommand(t, store,
		"sync", "task", "submit", "42",
		"--confirm", "--wait", "--close-job=true",
		"--log-mode", "summary",
	)
	if code != int(clioutput.ExitNetwork) {
		t.Fatalf("expected ExitNetwork (%d) after unreachable window, got %d stderr=%s", clioutput.ExitNetwork, code, stderr)
	}
	if cancelCalls.Load() != 0 {
		t.Fatalf("exiting on control plane unreachable must NEVER cancel running engine job, got %d cancels", cancelCalls.Load())
	}
}

func TestControlPlaneReconnectBackoffCurve(t *testing.T) {
	want := []time.Duration{2 * time.Second, 5 * time.Second, 10 * time.Second, 20 * time.Second, 20 * time.Second}
	for i, expected := range want {
		if got := controlPlaneReconnectBaseDelay(i + 1); got != expected {
			t.Fatalf("attempt %d: got %s want %s", i+1, got, expected)
		}
	}
}
