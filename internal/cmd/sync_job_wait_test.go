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
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	cliClient "github.com/LeonYoah/stx/internal/cli/client"
	cliConfig "github.com/LeonYoah/stx/internal/cli/config"
	clioutput "github.com/LeonYoah/stx/internal/cli/output"
)

func TestParseCLIWaitTimeout(t *testing.T) {
	got, err := parseCLIWaitTimeout("")
	if err != nil || got != 0 {
		t.Fatalf("empty timeout should wait forever: duration=%s err=%v", got, err)
	}
	got, err = parseCLIWaitTimeout("   ")
	if err != nil || got != 0 {
		t.Fatalf("blank timeout should wait forever: duration=%s err=%v", got, err)
	}
	got, err = parseCLIWaitTimeout("6h")
	if err != nil || got != 6*time.Hour {
		t.Fatalf("6h = %s err=%v", got, err)
	}
	if _, err := parseCLIWaitTimeout("0"); err == nil {
		t.Fatal("zero duration must be rejected")
	}
	if _, err := parseCLIWaitTimeout("nope"); err == nil {
		t.Fatal("invalid duration must be rejected")
	}
}

func TestStaleObservationExceededUsesSyncLagMs(t *testing.T) {
	lag := int64(4 * 60 * 1000)
	job := syncJobWaitResult{SyncState: "stale", SyncLagMs: &lag}
	if !staleObservationExceeded(job, 3*time.Minute, nil) {
		t.Fatal("expected stale observation to exceed 3m when sync_lag_ms is 4m")
	}
}

func TestStaleObservationExceededResetsWhenHealthy(t *testing.T) {
	since := time.Now().Add(-10 * time.Minute)
	job := syncJobWaitResult{SyncState: "ok"}
	if staleObservationExceeded(job, 3*time.Minute, &since) {
		t.Fatal("ok sync_state should not trigger observation timeout")
	}
	if !since.IsZero() {
		t.Fatal("staleSince should reset when sync_state is not stale")
	}
}

func TestNormalizeCLILogNewlines(t *testing.T) {
	got := normalizeCLILogNewlines(`a\nb`)
	if got != "a\nb" {
		t.Fatalf("got %q", got)
	}
	lines := splitCLILogLines("a\nb\n")
	if len(lines) != 2 || lines[0] != "a" || lines[1] != "b" {
		t.Fatalf("lines=%v", lines)
	}
}

func TestFormatCLIJobMetricsBlock(t *testing.T) {
	block := formatCLIJobMetricsBlock(map[string]interface{}{
		"metrics": map[string]interface{}{
			"SourceReceivedCount": float64(9),
			"SinkWriteCount":      float64(9),
		},
	}, time.Unix(0, 0).UTC(), true)
	if !strings.Contains(block, "STX metrics final") {
		t.Fatalf("missing final title: %s", block)
	}
	if !strings.Contains(block, "\n") {
		t.Fatal("metrics block must include real newlines")
	}
}

func TestMaybeEmitJobMetricsLogSkipsDuplicateBlock(t *testing.T) {
	var buf bytes.Buffer
	events := clioutput.NewEventWriter(&buf)
	job := syncJobWaitResult{
		ID:     1,
		Status: "success",
		ResultPreview: map[string]interface{}{
			"metrics": map[string]interface{}{
				"SourceReceivedCount": float64(9),
				"SinkWriteCount":      float64(9),
			},
		},
	}
	first, block := maybeEmitJobMetricsLog(events, "op", "req", job, time.Time{}, "", true)
	if first.IsZero() || strings.TrimSpace(block) == "" {
		t.Fatal("expected the first metrics block to emit")
	}
	_, _ = maybeEmitJobMetricsLog(events, "op", "req", job, first, block, true)
	if strings.Count(buf.String(), `"event":"job_metrics"`) != 1 {
		t.Fatalf("duplicate metrics emitted: %s", buf.String())
	}
}

func TestMaybeEmitJobMetricsLogIgnoresChangingTimeLine(t *testing.T) {
	var buf bytes.Buffer
	events := clioutput.NewEventWriter(&buf)
	job := syncJobWaitResult{
		ID:     1,
		Status: "running",
		ResultPreview: map[string]interface{}{
			"metrics": map[string]interface{}{
				"SourceReceivedCount": float64(9),
				"SinkWriteCount":      float64(9),
			},
		},
	}
	first, block := maybeEmitJobMetricsLog(events, "op", "req", job, time.Time{}, "", true)
	laterBlock := formatCLIJobMetricsBlock(job.ResultPreview, first.Add(time.Minute), true)
	if jobMetricsFingerprint(block) != jobMetricsFingerprint(laterBlock) {
		t.Fatalf("fingerprints should ignore time: %q vs %q", block, laterBlock)
	}
	_, _ = maybeEmitJobMetricsLog(events, "op", "req", job, first, block, true)
	if strings.Count(buf.String(), `"event":"job_metrics"`) != 1 {
		t.Fatalf("time-only change should not re-emit metrics: %s", buf.String())
	}
}

func TestWaitSyncJobAdvancesLogOffsetAndAvoidsDuplicates(t *testing.T) {
	var mu sync.Mutex
	var requestedOffsets []string
	var jobPolls int
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch request.URL.Path {
		case "/api/v1/capabilities":
			writeSyncCapabilities(t, writer, "sync.task.submit", "R2")
		case "/api/v1/sync/tasks/42":
			_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"id": 42, "mode": "batch"}})
		case "/api/v1/sync/tasks/42/submit":
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"data": map[string]any{"id": 99, "task_id": 42, "status": "running", "sync_state": "ok"},
			})
		case "/api/v1/sync/jobs/99/wait":
			http.NotFound(writer, request)
		case "/api/v1/sync/jobs/99":
			mu.Lock()
			jobPolls++
			n := jobPolls
			mu.Unlock()
			status := "running"
			if n >= 3 {
				status = "success"
			}
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"data": map[string]any{"id": 99, "status": status, "sync_state": "ok"},
			})
		case "/api/v1/sync/jobs/99/logs":
			offset := request.URL.Query().Get("offset")
			mu.Lock()
			requestedOffsets = append(requestedOffsets, offset)
			mu.Unlock()
			metrics := "========== STX metrics snapshot ==========\ntime: 2026-11-28T00:00:00Z\nread_count: 10\n==============================================\n"
			switch offset {
			case "":
				_ = json.NewEncoder(writer).Encode(map[string]any{
					"data": map[string]any{"logs": "line-1\n", "next_offset": "7", "metrics_log": metrics},
				})
			case "7":
				_ = json.NewEncoder(writer).Encode(map[string]any{
					"data": map[string]any{"logs": "line-2\n", "next_offset": "14", "metrics_log": metrics},
				})
			default:
				_ = json.NewEncoder(writer).Encode(map[string]any{
					"data": map[string]any{"logs": "", "next_offset": "14", "metrics_log": metrics},
				})
			}
		default:
			t.Fatalf("unexpected path: %s", request.URL.Path)
		}
	}))
	defer server.Close()

	shortenWaitIntervals(t)
	store := newExecutionTestStore(t, server.URL, "test-token")
	_, stderr, code := runSyncCommand(t, store, "sync", "task", "submit", "42", "--confirm", "--wait", "--close-job=false")
	if code != int(clioutput.ExitSuccess) {
		t.Fatalf("wait failed: code=%d stderr=%s", code, stderr)
	}
	wantOffsets := []string{"", "7", "14"}
	if !reflect.DeepEqual(requestedOffsets[:3], wantOffsets) {
		t.Fatalf("log offsets=%v, want prefix %v", requestedOffsets, wantOffsets)
	}
	if strings.Count(stderr, "line-1") != 1 || strings.Count(stderr, "line-2") != 1 {
		t.Fatalf("expected each log line once, stderr=%s", stderr)
	}
	if strings.Count(stderr, "STX metrics snapshot") != 1 {
		t.Fatalf("expected identical metrics snapshot deduplicated, stderr=%s", stderr)
	}
}

func TestPullAndEmitJobLogsDeduplicatesUnpaginatedAndStaticCursor(t *testing.T) {
	var callCount int
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		callCount++
		switch callCount {
		case 1:
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"data": map[string]any{"logs": "alpha\nbeta\n", "next_offset": ""},
			})
		case 2:
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"data": map[string]any{"logs": "alpha\nbeta\n", "next_offset": ""},
			})
		case 3:
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"data": map[string]any{"logs": "alpha\nbeta\ngamma\n", "next_offset": ""},
			})
		case 4:
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"data": map[string]any{"logs": "delta\n", "next_offset": "20"},
			})
		default:
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"data": map[string]any{"logs": "delta\n", "next_offset": "20"},
			})
		}
	}))
	defer server.Close()

	client, err := cliClient.New(cliConfig.Resolved{Server: server.URL, Token: "tok", Timeout: 5 * time.Second}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	events := clioutput.NewTextEventWriter(&buf)
	state := newJobLogFollowState()
	ctx := context.Background()
	for i := 0; i < 5; i++ {
		if err := pullAndEmitJobLogs(ctx, client, events, "sync.job.logs", 9, state); err != nil {
			t.Fatalf("poll %d failed: %v", i+1, err)
		}
	}
	out := buf.String()
	for _, token := range []string{"alpha", "beta", "gamma", "delta"} {
		if strings.Count(out, token) != 1 {
			t.Fatalf("expected %q once, got output:\n%s", token, out)
		}
	}
}

func TestIsPreviewTruncatedSuccess(t *testing.T) {
	if !isPreviewTruncatedSuccess("sync.task.preview", "canceled", syncJobWaitResult{
		ResultPreview: map[string]interface{}{"preview_truncated": true},
	}) {
		t.Fatal("expected canceled preview with preview_truncated=true to succeed")
	}
	if isPreviewTruncatedSuccess("sync.task.preview", "canceled", syncJobWaitResult{
		ResultPreview: map[string]interface{}{"preview_truncated": false},
	}) {
		t.Fatal("expected canceled preview without truncation to remain failure")
	}
	if isPreviewTruncatedSuccess("sync.task.submit", "canceled", syncJobWaitResult{
		RunType:       "run",
		ResultPreview: map[string]interface{}{"preview_truncated": true},
	}) {
		t.Fatal("expected non-preview submit operation not to treat truncated as success")
	}
}

func TestSyncTaskPreviewWaitTreatsTruncatedCancelAsSuccess(t *testing.T) {
	runCase := func(t *testing.T, truncated bool, wantExit int) {
		t.Helper()
		server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			writer.Header().Set("Content-Type", "application/json")
			switch request.URL.Path {
			case "/api/v1/capabilities":
				writeSyncCapabilities(t, writer, "sync.task.preview", "R2")
			case "/api/v1/sync/tasks/7/preview":
				_ = json.NewEncoder(writer).Encode(map[string]any{
					"data": map[string]any{"id": 61, "task_id": 7, "run_type": "preview", "status": "running"},
				})
			case "/api/v1/sync/jobs/61/wait":
				http.NotFound(writer, request)
			case "/api/v1/sync/jobs/61":
				_ = json.NewEncoder(writer).Encode(map[string]any{
					"data": map[string]any{
						"id":       61,
						"task_id":  7,
						"run_type": "preview",
						"status":   "canceled",
						"result_preview": map[string]any{
							"preview_truncated": truncated,
						},
					},
				})
			case "/api/v1/sync/jobs/61/logs":
				_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"logs": "", "next_offset": ""}})
			default:
				t.Fatalf("unexpected path: %s", request.URL.Path)
			}
		}))
		defer server.Close()

		store := newExecutionTestStore(t, server.URL, "test-token")
		_, stderr, exitCode := runSyncCommand(t, store, "sync", "task", "preview", "7", "--mode", "unified", "--row-limit", "20", "--wait", "--no-follow-logs", "--confirm")
		if exitCode != wantExit {
			t.Fatalf("truncated=%v exitCode=%d want=%d stderr=%s", truncated, exitCode, wantExit, stderr)
		}
	}

	t.Run("truncated cancel succeeds", func(t *testing.T) {
		runCase(t, true, 0)
	})
	t.Run("non-truncated cancel fails", func(t *testing.T) {
		runCase(t, false, 10)
	})
}

func TestSyncTaskSubmitWaitDynamicCloseJobByMode(t *testing.T) {
	cases := []struct {
		name         string
		mode         string
		extraArgs    []string
		wantCanceled bool
	}{
		{
			name:         "streaming omitted close-job does not cancel on timeout",
			mode:         "streaming",
			wantCanceled: false,
		},
		{
			name:         "batch omitted close-job cancels on timeout",
			mode:         "batch",
			wantCanceled: true,
		},
		{
			name:         "streaming explicit close-job true cancels on timeout",
			mode:         "streaming",
			extraArgs:    []string{"--close-job=true"},
			wantCanceled: true,
		},
		{
			name:         "batch explicit close-job false does not cancel on timeout",
			mode:         "batch",
			extraArgs:    []string{"--close-job=false"},
			wantCanceled: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			cancelCount := 0
			taskGetCount := 0
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				writer.Header().Set("Content-Type", "application/json")
				switch request.URL.Path {
				case "/api/v1/capabilities":
					writeSyncCapabilities(t, writer, "sync.task.submit", "R2")
				case "/api/v1/sync/tasks/42":
					mu.Lock()
					taskGetCount++
					mu.Unlock()
					_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"id": 42, "mode": tc.mode}})
				case "/api/v1/sync/tasks/42/submit":
					_ = json.NewEncoder(writer).Encode(map[string]any{
						"data": map[string]any{
							"id":         99,
							"task_id":    42,
							"mode":       tc.mode,
							"status":     "pending",
							"sync_state": "ok",
						},
					})
				case "/api/v1/sync/jobs/99/wait":
					http.NotFound(writer, request)
				case "/api/v1/sync/jobs/99":
					_ = json.NewEncoder(writer).Encode(map[string]any{
						"data": map[string]any{
							"id":         99,
							"task_id":    42,
							"mode":       tc.mode,
							"status":     "pending",
							"sync_state": "ok",
						},
					})
				case "/api/v1/sync/jobs/99/cancel":
					mu.Lock()
					cancelCount++
					mu.Unlock()
					_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"id": 99, "status": "canceled"}})
				default:
					t.Fatalf("unexpected path: %s", request.URL.Path)
				}
			}))
			defer server.Close()

			shortenWaitIntervals(t)
			store := newExecutionTestStore(t, server.URL, "test-token")
			args := []string{"sync", "task", "submit", "42", "--confirm", "--wait", "--log-mode", "on-failure", "--timeout", "120ms"}
			args = append(args, tc.extraArgs...)
			_, stderr, exitCode := runSyncCommand(t, store, args...)
			if exitCode != int(clioutput.ExitTimeout) {
				t.Fatalf("exitCode=%d want=%d stderr=%s", exitCode, clioutput.ExitTimeout, stderr)
			}
			mu.Lock()
			gotCancel := cancelCount
			gotTaskGets := taskGetCount
			mu.Unlock()
			if tc.wantCanceled && gotCancel == 0 {
				t.Fatalf("expected /cancel to be called for %s", tc.name)
			}
			if !tc.wantCanceled && gotCancel != 0 {
				t.Fatalf("expected /cancel NOT to be called for %s, got %d", tc.name, gotCancel)
			}
			if gotTaskGets != 0 {
				t.Fatalf("expected zero extra GET /api/v1/sync/tasks/42 when submit returns mode, got %d", gotTaskGets)
			}
		})
	}
}

func TestSyncTaskSubmitWaitStreamingExitsZeroOnRunningWithoutCloseJobFlag(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch request.URL.Path {
		case "/api/v1/capabilities":
			writeSyncCapabilities(t, writer, "sync.task.submit", "R2")
		case "/api/v1/sync/tasks/42/submit":
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"data": map[string]any{
					"id":         108,
					"task_id":    42,
					"mode":       "streaming",
					"status":     "pending",
					"sync_state": "ok",
				},
			})
		case "/api/v1/sync/jobs/108/wait":
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"data": map[string]any{
					"id":         108,
					"task_id":    42,
					"mode":       "streaming",
					"status":     "running",
					"sync_state": "ok",
				},
			})
		default:
			t.Fatalf("unexpected path: %s", request.URL.Path)
		}
	}))
	defer server.Close()

	shortenWaitIntervals(t)
	store := newExecutionTestStore(t, server.URL, "test-token")
	stdout, stderr, exitCode := runSyncCommand(t, store, "sync", "task", "submit", "42", "--confirm", "--wait", "--log-mode", "on-failure")
	if exitCode != int(clioutput.ExitSuccess) {
		t.Fatalf("streaming running exit=%d stdout=%s stderr=%s", exitCode, stdout, stderr)
	}
}

func TestExternalJobTerminalStatus(t *testing.T) {
	if isSyncJobTerminal("FAILING") || !isSyncJobTerminal("ended_unknown") {
		t.Fatal("job wait must distinguish a transition from an unknown final outcome")
	}
}
