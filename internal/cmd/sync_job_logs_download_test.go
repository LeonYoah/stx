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

func TestSyncJobLogsDownloadCommand(t *testing.T) {
	const logPayload = "2026-11-29 10:00:01 INFO line-1\n2026-11-29 10:00:02 INFO line-2\n"
	var downloadCalls int
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/api/v1/capabilities" {
			writer.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"error_msg": "",
				"data": map[string]any{
					"operations": []map[string]any{
						{
							"operation_id": "sync.job.logs.download",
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
		downloadCalls++
		if request.Method != http.MethodGet || request.URL.Path != "/api/v1/sync/jobs/42/logs/download" {
			t.Fatalf("unexpected download request: %s %s", request.Method, request.URL.Path)
		}
		if request.URL.Query().Get("role") != "master" || request.URL.Query().Get("pod") != "app-42-master" {
			t.Fatalf("unexpected download query: %s", request.URL.RawQuery)
		}
		writer.Header().Set("Content-Type", "text/plain; charset=utf-8")
		writer.Header().Set("Content-Disposition", `attachment; filename="stx-job-42-master.log"`)
		_, _ = writer.Write([]byte(logPayload))
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	outputFile := filepath.Join(t.TempDir(), "job-42-master.log")
	stdout, stderr, exitCode := runSyncJobLogsDownloadCommand(t, store, "sync", "job", "logs-download", "42", "--role", "master", "--pod", "app-42-master", "--file", outputFile)
	if exitCode != int(clioutput.ExitSuccess) || strings.TrimSpace(stderr) != "" {
		t.Fatalf("logs-download failed: code=%d stdout=%s stderr=%s", exitCode, stdout, stderr)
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
	if data["file"] != outputFile || data["size"] != float64(len(logPayload)) {
		t.Fatalf("unexpected JSON result data: %#v", data)
	}

	_, _, conflictCode := runSyncJobLogsDownloadCommand(t, store, "sync", "job", "logs-download", "42", "--file", outputFile)
	if conflictCode != int(clioutput.ExitConflict) {
		t.Fatalf("expected conflict exit code for existing target file, got %d", conflictCode)
	}
	if downloadCalls != 1 {
		t.Fatalf("expected no download request when target exists, got calls=%d", downloadCalls)
	}
}

func TestDefaultJobLogsDownloadFilenameSanitizesRole(t *testing.T) {
	if got := defaultJobLogsDownloadFilename(7, "master"); got != "stx-job-7-master.log" {
		t.Fatalf("got %q, want stx-job-7-master.log", got)
	}
	if got := defaultJobLogsDownloadFilename(7, "../../etc"); got != "stx-job-7-etc.log" {
		t.Fatalf("got %q, want sanitized filename", got)
	}
	if got := defaultJobLogsDownloadFilename(7, ""); got != "stx-job-7-all.log" {
		t.Fatalf("got %q, want stx-job-7-all.log", got)
	}
}

func TestIncrementalLogDeltaDeduplicatesOverlapOnCursorReset(t *testing.T) {
	state := newJobLogFollowState()
	first := incrementalLogDelta(state, "", "100:20:abc", "line-1\nline-2\nline-3\n", false)
	if first != "line-1\nline-2\nline-3\n" {
		t.Fatalf("unexpected first delta: %q", first)
	}
	state.recordEmittedTail(first)

	resetDelta := incrementalLogDelta(state, "100:20:abc", "90:20:def", "line-2\nline-3\nline-4\nline-5\n", true)
	if resetDelta != "line-4\nline-5" {
		t.Fatalf("expected overlapping prefix trimmed on cursor_reset, got %q", resetDelta)
	}
	state.recordEmittedTail(resetDelta)

	dupReset := incrementalLogDelta(state, "90:20:def", "80:20:ghi", "line-4\nline-5\n", true)
	if dupReset != "" {
		t.Fatalf("expected empty delta when entire reset chunk already emitted, got %q", dupReset)
	}
}

func TestRootCommandRegistersSyncJobLogsDownload(t *testing.T) {
	root := newRootCommand(func() error { return nil })
	cmd, remaining, err := root.Find([]string{"sync", "job", "logs-download"})
	if err != nil || len(remaining) != 0 || cmd.Name() != "logs-download" {
		t.Fatalf("missing sync job logs-download command: cmd=%v remaining=%v err=%v", cmd, remaining, err)
	}
	for _, flag := range []string{"namespace", "role", "pod", "file"} {
		if cmd.Flags().Lookup(flag) == nil {
			t.Fatalf("sync job logs-download missing flag --%s", flag)
		}
	}
}

func runSyncJobLogsDownloadCommand(t *testing.T, store *cliConfig.Store, args ...string) (string, string, int) {
	t.Helper()
	root := &cobra.Command{Use: "stx", SilenceUsage: true, SilenceErrors: true}
	clioutput.AddGlobalFlags(root)
	syncCmd := &cobra.Command{Use: "sync"}
	jobCmd := &cobra.Command{Use: "job"}
	jobCmd.AddCommand(newSyncJobLogsDownloadCommand(func() (*cliConfig.Store, error) { return store, nil }))
	syncCmd.AddCommand(jobCmd)
	root.AddCommand(syncCmd)

	var stdout, stderr bytes.Buffer
	exitCode := executeCommand(root, args, &stdout, &stderr)
	return stdout.String(), stderr.String(), exitCode
}
