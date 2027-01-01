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
	"time"

	cliConfig "github.com/LeonYoah/stx/internal/cli/config"
	clioutput "github.com/LeonYoah/stx/internal/cli/output"
	"github.com/spf13/cobra"
)

func TestSyncTaskCreateRequiresConfirmBeforeNetworkRequest(t *testing.T) {
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls++ }))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	_, stderr, exitCode := runSyncCommand(t, store,
		"sync", "task", "create", "--name", "my-task", "--cluster-id", "1", "--mode", "STREAMING")
	if exitCode != int(clioutput.ExitConflict) || calls != 0 {
		t.Fatalf("缺少确认时仍发起请求: code=%d calls=%d stderr=%s", exitCode, calls, stderr)
	}
}

func TestSyncTaskCreateSendsBodyAndSafetyHeaders(t *testing.T) {
	var gotSink any
	wantKey := "sync-create-key"
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/api/v1/capabilities" {
			writeSyncCapabilities(t, writer, "sync.task.create", "R1")
			return
		}
		if request.Method != http.MethodPost || request.URL.Path != "/api/v1/sync/tasks" {
			t.Fatalf("创建同步任务请求错误: %s %s", request.Method, request.URL.Path)
		}
		if request.Header.Get("X-STX-Confirm") != "true" || request.Header.Get("Idempotency-Key") != wantKey {
			t.Fatalf("安全请求头错误: %#v", request.Header)
		}
		var body map[string]any
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Fatalf("读取请求体失败: %v", err)
		}
		if body["name"] != "cdc-task" || body["mode"] != "STREAMING" || body["cluster_id"] != float64(1) {
			t.Fatalf("创建任务请求体错误: %#v", body)
		}
		definition, _ := body["definition"].(map[string]any)
		gotSink = definition["preview_http_sink"]
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"id": 42, "name": "cdc-task"}})
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	stdout, stderr, exitCode := runSyncCommand(t, store,
		"sync", "task", "create",
		"--name", "cdc-task",
		"--cluster-id", "1",
		"--mode", "STREAMING",
		"--confirm",
		"--idempotency-key", "sync-create-key",
	)
	if exitCode != int(clioutput.ExitSuccess) {
		t.Fatalf("创建任务命令失败: code=%d stdout=%s stderr=%s", exitCode, stdout, stderr)
	}
	if gotSink != nil {
		t.Fatalf("unexpected default preview sink: %v", gotSink)
	}
	wantKey = "sync-custom-key"
	path := filepath.Join(t.TempDir(), "definition.json")
	if err := os.WriteFile(path, []byte(`{"preview_http_sink":{"url":"https://custom.example/collect","array_mode":true}}`), 0600); err != nil {
		t.Fatal(err)
	}
	_, stderr, exitCode = runSyncCommand(t, store,
		"sync", "task", "create", "--name", "cdc-task", "--cluster-id", "1", "--mode", "STREAMING",
		"--definition-file", path, "--confirm", "--idempotency-key", "sync-custom-key",
	)
	sink, _ := gotSink.(map[string]any)
	if exitCode != 0 || sink["url"] != "https://custom.example/collect" || sink["array_mode"] != true {
		t.Fatalf("custom preview sink: code=%d sink=%v stderr=%s", exitCode, sink, stderr)
	}
}

func TestSyncTaskPermissionsGetReturnsPermissionFields(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/api/v1/capabilities" {
			writeSyncCapabilities(t, writer, "sync.task.permissions.get", "R0")
			return
		}
		if request.Method != http.MethodGet || request.URL.Path != "/api/v1/sync/tasks/42/permissions" {
			t.Fatalf("读取任务权限请求错误: %s %s", request.Method, request.URL.Path)
		}
		_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{
			"task_id":          42,
			"collaborator_ids": []int{2, 3},
			"can_edit":         true,
			"can_manage":       true,
			"is_owner":         true,
			"is_collaborator":  false,
			"is_public":        false,
		}})
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	stdout, stderr, exitCode := runSyncCommand(t, store, "sync", "task", "permissions", "get", "42")
	if exitCode != int(clioutput.ExitSuccess) {
		t.Fatalf("读取任务权限失败: code=%d stdout=%s stderr=%s", exitCode, stdout, stderr)
	}
	var result struct {
		Data struct {
			TaskID          float64 `json:"task_id"`
			IsPublic        bool    `json:"is_public"`
			CollaboratorIDs []any   `json:"collaborator_ids"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatalf("解析权限结果失败: %v; stdout=%s", err, stdout)
	}
	if result.Data.TaskID != 42 || result.Data.IsPublic || len(result.Data.CollaboratorIDs) != 2 {
		t.Fatalf("权限结果错误: %#v", result.Data)
	}
}

func TestSyncTaskPermissionsUpdateSendsOnlyPermissionChanges(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch {
		case request.URL.Path == "/api/v1/capabilities":
			writeSyncCapabilities(t, writer, "sync.task.permissions.update", "R1")
		case request.Method == http.MethodPut && request.URL.Path == "/api/v1/sync/tasks/42/permissions":
			if request.Header.Get("X-STX-Confirm") != "true" || request.Header.Get("Idempotency-Key") != "permissions-key" {
				t.Fatalf("权限更新安全请求头错误: %#v", request.Header)
			}
			var body map[string]any
			if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
				t.Fatalf("解析权限更新请求体失败: %v", err)
			}
			if body["is_public"] != false {
				t.Fatalf("公开状态未更新: %#v", body)
			}
			collaborators, ok := body["collaborator_ids"].([]any)
			if !ok || len(collaborators) != 2 || collaborators[0] != float64(8) || collaborators[1] != float64(9) {
				t.Fatalf("协作者未更新: %#v", body)
			}
			if len(body) != 2 {
				t.Fatalf("权限更新请求不应携带任务正文: %#v", body)
			}
			_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"id": 42, "is_public": false}})
		default:
			t.Fatalf("意外的请求: %s %s", request.Method, request.URL.Path)
		}
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	_, stderr, exitCode := runSyncCommand(t, store,
		"sync", "task", "permissions", "update", "42",
		"--private", "--collaborator-id", "8", "--collaborator-id", "9",
		"--confirm", "--idempotency-key", "permissions-key",
	)
	if exitCode != int(clioutput.ExitSuccess) {
		t.Fatalf("更新任务权限失败: code=%d stderr=%s", exitCode, stderr)
	}
}

func TestSyncTaskPermissionsUpdateSendsAccessLevel(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch {
		case request.URL.Path == "/api/v1/capabilities":
			writeSyncCapabilities(t, writer, "sync.task.permissions.update", "R1")
		case request.Method == http.MethodPut && request.URL.Path == "/api/v1/sync/tasks/42/permissions":
			var body map[string]any
			if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
				t.Fatalf("解析权限更新请求体失败: %v", err)
			}
			if body["access_level"] != "public_editable" {
				t.Fatalf("access_level 未按三态发送: %#v", body)
			}
			if _, ok := body["is_public"]; ok {
				t.Fatalf("--access-level 不应附带 is_public: %#v", body)
			}
			_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"id": 42, "access_level": "public_editable"}})
		default:
			t.Fatalf("意外的请求: %s %s", request.Method, request.URL.Path)
		}
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	_, stderr, exitCode := runSyncCommand(t, store,
		"sync", "task", "permissions", "update", "42",
		"--access-level", "PUBLIC_EDITABLE",
		"--confirm", "--idempotency-key", "permissions-key",
	)
	if exitCode != int(clioutput.ExitSuccess) {
		t.Fatalf("--access-level 更新任务权限失败: code=%d stderr=%s", exitCode, stderr)
	}
}

func TestSyncTaskPermissionsUpdateRejectsInvalidAccessLevelLocally(t *testing.T) {
	requestSeen := false
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		requestSeen = true
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{}})
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	for _, args := range [][]string{
		{"sync", "task", "permissions", "update", "42", "--access-level", "everyone", "--confirm"},
		{"sync", "task", "permissions", "update", "42", "--access-level", "private", "--public", "--confirm"},
		{"sync", "task", "permissions", "update", "42", "--confirm"},
	} {
		_, stderr, exitCode := runSyncCommand(t, store, args...)
		if exitCode != int(clioutput.ExitUsage) {
			t.Fatalf("参数 %v 应返回 ExitUsage, got code=%d stderr=%s", args, exitCode, stderr)
		}
	}
	if requestSeen {
		t.Fatalf("本地校验失败的权限更新不应发出任何请求")
	}
}

func TestSyncTaskSubmitSendsWaitAndPollsJob(t *testing.T) {
	jobPolls := 0
	var gotBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch {
		case request.URL.Path == "/api/v1/capabilities":
			writeSyncCapabilities(t, writer, "sync.task.submit", "R2")
		case request.URL.Path == "/api/v1/sync/tasks/42":
			if request.Method != http.MethodGet {
				t.Fatalf("读取任务模式方法错误: %s", request.Method)
			}
			_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"id": 42, "mode": "batch"}})
		case request.URL.Path == "/api/v1/sync/tasks/42/submit":
			if request.Method != http.MethodPost {
				t.Fatalf("提交方法错误: %s", request.Method)
			}
			if err := json.NewDecoder(request.Body).Decode(&gotBody); err != nil {
				t.Fatalf("解析提交正文失败: %v", err)
			}
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"data": map[string]any{
					"id":                99,
					"task_id":           42,
					"status":            "running",
					"attach_generation": 1,
					"sync_state":        "ok",
				},
			})
		case request.URL.Path == "/api/v1/sync/jobs/99/wait":
			http.NotFound(writer, request)
		case request.URL.Path == "/api/v1/sync/jobs/99":
			jobPolls++
			status := "running"
			if jobPolls >= 2 {
				status = "success"
			}
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"data": map[string]any{
					"id":         99,
					"status":     status,
					"sync_state": "ok",
				},
			})
		case request.URL.Path == "/api/v1/sync/jobs/99/logs":
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"data": map[string]any{
					"logs":        "line-1\n",
					"next_offset": "128",
				},
			})
		case strings.HasSuffix(request.URL.Path, "/cancel"):
			_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"id": 99, "status": "canceled"}})
		default:
			t.Fatalf("意外的请求路径: %s", request.URL.Path)
		}
	}))
	defer server.Close()

	oldPoll := jobWaitPollInterval
	oldLog := jobLogFollowInterval
	jobWaitPollInterval = 5 * time.Millisecond
	jobLogFollowInterval = 1 * time.Millisecond
	t.Cleanup(func() {
		jobWaitPollInterval = oldPoll
		jobLogFollowInterval = oldLog
	})

	store := newExecutionTestStore(t, server.URL, "test-token")
	stdout, stderr, exitCode := runSyncCommand(t, store,
		"sync", "task", "submit", "42",
		"--confirm",
		"--wait",
		"--close-job=false",
		"--schedule-time", "20260102150405",
		"--var", "dt=20260102",
	)
	if exitCode != int(clioutput.ExitSuccess) {
		t.Fatalf("提交并等待任务失败: code=%d stdout=%s stderr=%s", exitCode, stdout, stderr)
	}
	if jobPolls < 2 {
		t.Fatalf("应轮询作业状态至少两次: polls=%d", jobPolls)
	}
	if strings.Contains(stderr, `"event":`) {
		t.Fatalf("默认 --wait stderr 应为纯文本，不应含 NDJSON: %s", stderr)
	}
	if !strings.Contains(stderr, "line-1") {
		t.Fatalf("stderr 应包含可读日志行: %s", stderr)
	}
	if !strings.Contains(stderr, "[stx] job_status=success") {
		t.Fatalf("stderr 应包含可读 job_status: %s", stderr)
	}
	if gotBody["schedule_time"] != "20260102150405" {
		t.Fatalf("未发送 schedule_time: %#v", gotBody)
	}
	vars, _ := gotBody["variables"].(map[string]any)
	if vars["dt"] != "20260102" {
		t.Fatalf("未发送 variables: %#v", gotBody)
	}
}

func TestSyncTaskSubmitWaitFailsWhenObservationStale(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch {
		case request.URL.Path == "/api/v1/capabilities":
			writeSyncCapabilities(t, writer, "sync.task.submit", "R2")
		case request.URL.Path == "/api/v1/sync/tasks/42":
			_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"mode": "batch"}})
		case request.URL.Path == "/api/v1/sync/tasks/42/submit":
			_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"id": 99, "status": "running"}})
		case request.URL.Path == "/api/v1/sync/jobs/99/wait":
			http.NotFound(writer, request)
		case request.URL.Path == "/api/v1/sync/jobs/99":
			lag := int64(5 * 60 * 1000)
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"data": map[string]any{
					"id":          99,
					"status":      "running",
					"sync_state":  "stale",
					"sync_lag_ms": lag,
				},
			})
		case request.URL.Path == "/api/v1/sync/jobs/99/logs":
			_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{}})
		default:
			t.Fatalf("意外的请求路径: %s", request.URL.Path)
		}
	}))
	defer server.Close()

	oldPoll := jobWaitPollInterval
	jobWaitPollInterval = 2 * time.Millisecond
	t.Cleanup(func() { jobWaitPollInterval = oldPoll })

	store := newExecutionTestStore(t, server.URL, "test-token")
	_, stderr, exitCode := runSyncCommand(t, store,
		"sync", "task", "submit", "42",
		"--confirm",
		"--wait",
		"--close-job=false",
		"--observation-timeout", "3m",
	)
	if exitCode != int(clioutput.ExitTimeout) {
		t.Fatalf("stale 观察超时应返回 timeout 退出码: code=%d stderr=%s", exitCode, stderr)
	}
	if strings.Contains(stderr, `"event":`) {
		t.Fatalf("默认 --wait stderr 应为纯文本，不应含 NDJSON: %s", stderr)
	}
	if !strings.Contains(stderr, "engine observation stale") && !strings.Contains(stderr, "job_observation_lost") {
		t.Fatalf("stderr 应包含可读观察超时信息: %s", stderr)
	}
}

func TestSyncTaskSubmitRejectsUnreplacedVariable(t *testing.T) {
	store := newExecutionTestStore(t, "http://127.0.0.1:1", "test-token")
	_, stderr, exitCode := runSyncCommand(t, store,
		"sync", "task", "submit", "42",
		"--confirm",
		"--var", "dt=${system.datetime}",
	)
	if exitCode != int(clioutput.ExitUsage) {
		t.Fatalf("未替换变量应退出 2: code=%d stderr=%s", exitCode, stderr)
	}
}

func TestSyncJobCancelWithSavepointSendsFlag(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		if request.URL.Path == "/api/v1/capabilities" {
			writeSyncCapabilities(t, writer, "sync.job.cancel", "R2")
			return
		}
		if request.Method != http.MethodPost || request.URL.Path != "/api/v1/sync/jobs/99/cancel" {
			t.Fatalf("取消作业请求错误: %s %s", request.Method, request.URL.Path)
		}
		var body map[string]any
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Fatalf("解析取消请求体失败: %v", err)
		}
		if body["stop_with_savepoint"] != true {
			t.Fatalf("未携带 stop_with_savepoint=true 标记: %#v", body)
		}
		_ = json.NewEncoder(writer).Encode(map[string]any{
			"data": map[string]any{
				"job_id": 99,
				"status": "cancelling",
			},
		})
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	_, stderr, exitCode := runSyncCommand(t, store,
		"sync", "job", "cancel", "99",
		"--savepoint",
		"--confirm",
	)
	if exitCode != int(clioutput.ExitSuccess) {
		t.Fatalf("取消作业命令失败: code=%d stderr=%s", exitCode, stderr)
	}
}

func TestSyncJobRecoverSendsRequestAndNextCommand(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		if request.URL.Path == "/api/v1/capabilities" {
			writeSyncCapabilities(t, writer, "sync.job.recover", "R2")
			return
		}
		if request.Method != http.MethodPost || request.URL.Path != "/api/v1/sync/jobs/99/recover" {
			t.Fatalf("恢复作业请求错误: %s %s", request.Method, request.URL.Path)
		}
		_ = json.NewEncoder(writer).Encode(map[string]any{
			"data": map[string]any{
				"id":           100,
				"execution_id": "",
				"status":       "running",
			},
		})
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	_, stderr, exitCode := runSyncCommand(t, store,
		"sync", "job", "recover", "99",
		"--confirm",
	)
	if exitCode != int(clioutput.ExitSuccess) {
		t.Fatalf("恢复作业命令失败: code=%d stderr=%s", exitCode, stderr)
	}
}

func TestSyncJobRecoverRestoreModeFlag(t *testing.T) {
	for _, mode := range []string{"checkpoint", "savepoint"} {
		t.Run(mode, func(t *testing.T) {
			var captured map[string]any
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				writer.Header().Set("Content-Type", "application/json")
				if request.URL.Path == "/api/v1/capabilities" {
					writeSyncCapabilities(t, writer, "sync.job.recover", "R2")
					return
				}
				if request.Method != http.MethodPost || request.URL.Path != "/api/v1/sync/jobs/99/recover" {
					t.Fatalf("unexpected request: %s %s", request.Method, request.URL.Path)
				}
				if err := json.NewDecoder(request.Body).Decode(&captured); err != nil {
					t.Fatalf("decode body: %v", err)
				}
				_ = json.NewEncoder(writer).Encode(map[string]any{
					"data": map[string]any{
						"id":     101,
						"status": "running",
					},
				})
			}))
			defer server.Close()

			store := newExecutionTestStore(t, server.URL, "test-token")
			_, stderr, exitCode := runSyncCommand(t, store,
				"sync", "job", "recover", "99",
				"--restore-mode", mode,
				"--confirm",
			)
			if exitCode != int(clioutput.ExitSuccess) {
				t.Fatalf("recover --restore-mode %s failed: code=%d stderr=%s", mode, exitCode, stderr)
			}
			if captured["restore_mode"] != mode {
				t.Fatalf("restore_mode = %v, want %s", captured["restore_mode"], mode)
			}
		})
	}

	t.Run("invalid", func(t *testing.T) {
		store := newExecutionTestStore(t, "http://127.0.0.1:1", "test-token")
		_, stderr, exitCode := runSyncCommand(t, store,
			"sync", "job", "recover", "99",
			"--restore-mode", "invalid",
			"--confirm",
		)
		if exitCode != int(clioutput.ExitUsage) {
			t.Fatalf("expected usage exit code %d, got %d stderr=%s", clioutput.ExitUsage, exitCode, stderr)
		}
	})
}

func TestSyncCuratedListCommand(t *testing.T) {
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		calls++
		writer.Header().Set("Content-Type", "application/json")
		if request.Method != http.MethodPost || request.URL.Path != "/api/v1/sync/curated-templates/list" {
			t.Fatalf("list request mismatch: %s %s", request.Method, request.URL.Path)
		}
		_ = json.NewEncoder(writer).Encode(map[string]any{
			"data": map[string]any{
				"items": []map[string]any{
					{"name": "FakeSource 冒烟", "section": "source", "origin": "builtin"},
				},
				"total": 1,
			},
		})
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	stdout, stderr, exitCode := runSyncCommand(t, store, "sync", "curated", "list", "--section", "source")
	if exitCode != int(clioutput.ExitSuccess) {
		t.Fatalf("curated list failed: code=%d stderr=%s", exitCode, stderr)
	}
	if calls != 1 {
		t.Fatalf("expected 1 call, got %d", calls)
	}
	if !strings.Contains(stdout, "FakeSource") {
		t.Fatalf("unexpected stdout: %s", stdout)
	}
}

func TestSyncSchedulerConnectionCreateSendsDolphinVersion(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		if request.URL.Path == "/api/v1/capabilities" {
			writeSyncCapabilities(t, writer, "sync.scheduler.connection.create", "R1")
			return
		}
		if request.Method != http.MethodPost || request.URL.Path != "/api/v1/sync/scheduler-connections" {
			t.Fatalf("创建调度器连接请求错误: %s %s", request.Method, request.URL.Path)
		}
		var body map[string]any
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Fatalf("读取请求体失败: %v", err)
		}
		if body["name"] != "ds" || body["dolphin_version"] != "3.2.2" || body["api_style"] != "auto" {
			t.Fatalf("连接请求体错误: %#v", body)
		}
		_ = json.NewEncoder(writer).Encode(map[string]any{
			"data": map[string]any{"id": 1, "name": "ds", "dolphin_version": "3.2.2", "api_style": "process"},
		})
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	stdout, stderr, exitCode := runSyncCommand(t, store,
		"sync", "scheduler", "connection", "create",
		"--name", "ds",
		"--base-url", "http://dolphin:12345/dolphinscheduler",
		"--token", "ds-token",
		"--dolphin-version", "3.2.2",
		"--confirm",
	)
	if exitCode != int(clioutput.ExitSuccess) {
		t.Fatalf("创建调度器连接失败: code=%d stdout=%s stderr=%s", exitCode, stdout, stderr)
	}
	if !strings.Contains(stdout, "3.2.2") {
		t.Fatalf("stdout 未包含版本: %s", stdout)
	}
}

func TestSyncCuratedCopySources(t *testing.T) {
	var bodies []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/capabilities" {
			writeSyncCapabilities(t, w, "sync.curated.fork", "R1")
			return
		}
		if r.URL.Path != "/api/v1/sync/curated-templates/fork" || r.Method != http.MethodPost {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		bodies = append(bodies, body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"id":42,"origin":"user"}}`))
	}))
	defer server.Close()
	store := newExecutionTestStore(t, server.URL, "test-token")
	for _, command := range []string{"fork", "render"} {
		_, _, code := runSyncCommand(t, store, "sync", "curated", command, "--id", "12", "--builtin-id", "source-fake")
		if code != int(clioutput.ExitUsage) || len(bodies) != 0 {
			t.Fatalf("%s must reject ambiguous sources", command)
		}
	}
	_, _, code := runSyncCommand(t, store, "sync", "curated", "fork", "--id", "12")
	if code != int(clioutput.ExitConflict) || len(bodies) != 0 {
		t.Fatal("personal copy requires confirmation")
	}
	for _, args := range [][]string{{"--id", "12"}, {"--builtin-id", "source-fake"}} {
		_, stderr, code := runSyncCommand(t, store, append([]string{"sync", "curated", "fork", "--confirm"}, args...)...)
		if code != int(clioutput.ExitSuccess) {
			t.Fatalf("copy failed: %s", stderr)
		}
	}
	if len(bodies) != 2 || bodies[0]["id"] != float64(12) || bodies[0]["builtin_id"] != nil || bodies[1]["builtin_id"] != "source-fake" || bodies[1]["id"] != nil {
		t.Fatalf("unexpected copy sources: %v", bodies)
	}
}

func TestSyncCuratedCreateRequiresConfirm(t *testing.T) {
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls++ }))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	_, stderr, exitCode := runSyncCommand(t, store,
		"sync", "curated", "create",
		"--name", "my-env",
		"--section", "env",
		"--content", `env { job.mode = "BATCH" }`,
	)
	if exitCode != int(clioutput.ExitConflict) || calls != 0 {
		t.Fatalf("expected confirm gate before network: code=%d calls=%d stderr=%s", exitCode, calls, stderr)
	}
}

func runSyncCommand(t *testing.T, store *cliConfig.Store, args ...string) (string, string, int) {
	t.Helper()
	storeProvider := func() (*cliConfig.Store, error) { return store, nil }
	root := &cobra.Command{Use: "stx", SilenceUsage: true, SilenceErrors: true}
	clioutput.AddGlobalFlags(root)
	root.AddCommand(newGeneratedCommands(storeProvider)...)
	addSyncWriteCommands(root, storeProvider)
	var stdout, stderr bytes.Buffer
	exitCode := executeCommand(root, args, &stdout, &stderr)
	return stdout.String(), stderr.String(), exitCode
}

func writeSyncCapabilities(t *testing.T, writer http.ResponseWriter, operationID, risk string) {
	t.Helper()
	writer.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{
		"operations": []map[string]any{
			{"operation_id": operationID, "revision": 1, "allowed": true, "mode": "normal", "risk": risk},
			{"operation_id": "execution.get", "revision": 1, "allowed": true, "mode": "normal", "risk": "R0"},
		},
	}}); err != nil {
		t.Fatalf("写入能力响应失败: %v", err)
	}
}

func TestSyncTaskSubmitWarnsWhenOutcomeUnknown(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch request.URL.Path {
		case "/api/v1/capabilities":
			writeSyncCapabilities(t, writer, "sync.task.submit", "R2")
		case "/api/v1/sync/tasks/42":
			_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"mode": "streaming"}})
		case "/api/v1/sync/tasks/42/submit":
			_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{
				"id":     99,
				"status": "pending",
				"submit_spec": map[string]any{
					"submit_outcome":  "unknown",
					"submit_deadline": "2026-10-27T08:05:00Z",
				},
			}})
		default:
			t.Fatalf("unexpected path: %s", request.URL.Path)
		}
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	stdout, stderr, exitCode := runSyncCommand(t, store, "sync", "task", "submit", "42", "--confirm")
	if exitCode != 0 {
		t.Fatalf("unknown outcome is not a failure: code=%d stderr=%s", exitCode, stderr)
	}
	if !strings.Contains(stderr, "outcome_unknown") || !strings.Contains(stderr, "do not resubmit") || !strings.Contains(stderr, "2026-10-27T08:05:00Z") {
		t.Fatalf("stderr must warn about the unknown outcome: %s", stderr)
	}
	if !strings.Contains(stdout, `"status": "pending"`) && !strings.Contains(stdout, `"status":"pending"`) {
		t.Fatalf("stdout must still carry the job: %s", stdout)
	}
}

func TestSyncTaskSubmitConflictWhenOutcomePending(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch request.URL.Path {
		case "/api/v1/capabilities":
			writeSyncCapabilities(t, writer, "sync.task.submit", "R2")
		case "/api/v1/sync/tasks/42":
			_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"mode": "batch"}})
		case "/api/v1/sync/tasks/42/submit":
			writer.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(writer).Encode(map[string]any{"error_msg": "sync: previous submit outcome is still being confirmed: job #99 is still being confirmed until 2026-10-27T08:05:00Z; do not resubmit"})
		default:
			t.Fatalf("unexpected path: %s", request.URL.Path)
		}
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	_, stderr, exitCode := runSyncCommand(t, store, "sync", "task", "submit", "42", "--confirm")
	if exitCode != int(clioutput.ExitConflict) {
		t.Fatalf("pending outcome must exit with the conflict code: code=%d stderr=%s", exitCode, stderr)
	}
	if !strings.Contains(stderr, "job #99") {
		t.Fatalf("stderr must pass the server message through: %s", stderr)
	}
}

func TestSyncJobCancelWarnsWhenStopOutcomeUnknown(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch request.URL.Path {
		case "/api/v1/capabilities":
			writeSyncCapabilities(t, writer, "sync.job.cancel", "R2")
		case "/api/v1/sync/jobs/99/cancel":
			_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{
				"id":             99,
				"status":         "cancelling",
				"result_preview": map[string]any{"cancel_outcome": "unknown"},
			}})
		default:
			t.Fatalf("unexpected path: %s", request.URL.Path)
		}
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	_, stderr, exitCode := runSyncCommand(t, store, "sync", "job", "cancel", "99", "--confirm")
	if exitCode != 0 {
		t.Fatalf("unknown stop outcome is not a failure: code=%d stderr=%s", exitCode, stderr)
	}
	if !strings.Contains(stderr, "stop request timed out") {
		t.Fatalf("stderr must warn about the unknown stop outcome: %s", stderr)
	}
}

func TestSyncTaskPreviewPassesModeFlag(t *testing.T) {
	var capturedBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch request.URL.Path {
		case "/api/v1/capabilities":
			writeSyncCapabilities(t, writer, "sync.task.preview", "R2")
		case "/api/v1/sync/tasks/7/preview":
			if err := json.NewDecoder(request.Body).Decode(&capturedBody); err != nil {
				t.Fatalf("decode preview request: %v", err)
			}
			_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"id": 15, "status": "running"}})
		default:
			t.Fatalf("unexpected path: %s", request.URL.Path)
		}
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	_, stderr, exitCode := runSyncCommand(t, store, "sync", "task", "preview", "7", "--mode", "source", "--row-limit", "25", "--confirm")
	if exitCode != 0 {
		t.Fatalf("preview failed: code=%d stderr=%s", exitCode, stderr)
	}
	if _, ok := capturedBody["preview_http_sink"]; ok {
		t.Fatalf("unexpected preview sink: %v", capturedBody)
	}
	if capturedBody["mode"] != "source" {
		t.Fatalf("expected mode=source, got %v", capturedBody["mode"])
	}
	if capturedBody["row_limit"] != float64(25) {
		t.Fatalf("expected row_limit=25, got %v", capturedBody["row_limit"])
	}
}

func TestSyncJobListPassesTableFilters(t *testing.T) {
	var gotQuery string
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch request.URL.Path {
		case "/api/v1/capabilities":
			writeSyncCapabilities(t, writer, "sync.job.list", "R0")
		case "/api/v1/sync/jobs":
			gotQuery = request.URL.RawQuery
			_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"total": 0, "items": []any{}}})
		default:
			t.Fatalf("unexpected path: %s", request.URL.Path)
		}
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	_, stderr, exitCode := runSyncCommand(t, store,
		"sync", "job", "list",
		"--keyword", "orders",
		"--sink-table", "ods_orders",
		"--source-table", "src_orders",
	)
	if exitCode != 0 {
		t.Fatalf("job list failed: code=%d stderr=%s", exitCode, stderr)
	}
	if !strings.Contains(gotQuery, "keyword=orders") ||
		!strings.Contains(gotQuery, "sink_table=ods_orders") ||
		!strings.Contains(gotQuery, "source_table=src_orders") {
		t.Fatalf("expected table filter query params, got %q", gotQuery)
	}
}
