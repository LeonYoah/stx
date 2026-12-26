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

	cliConfig "github.com/LeonYoah/stx/internal/cli/config"
	clioutput "github.com/LeonYoah/stx/internal/cli/output"
	"github.com/spf13/cobra"
)

func TestEnvironmentFilterAndTableColumnAcrossListCommands(t *testing.T) {
	cases := []struct {
		name        string
		operationID string
		route       string
		args        []string
		envValue    string
		response    map[string]any
		expectCell  string
	}{
		{
			name:        "monitoring alert instances",
			operationID: "monitoring.alert-instance.list",
			route:       "/api/v1/monitoring/alert-instances",
			args:        []string{"monitoring", "alert-instance", "list"},
			envValue:    "prod",
			response: map[string]any{
				"total": 2,
				"alerts": []map[string]any{
					{"alert_id": "a-1", "environment": "prod", "severity": "critical", "status": "firing", "cluster_name": "c-prod", "alert_name": "cpu high"},
					{"alert_id": "a-2", "severity": "warning", "status": "resolved", "cluster_id": "2", "alert_name": "mem"},
				},
			},
			expectCell: "prod",
		},
		{
			name:        "monitoring notification deliveries",
			operationID: "monitoring.notification-delivery.list",
			route:       "/api/v1/monitoring/notification-deliveries",
			args:        []string{"monitoring", "notification-delivery", "list"},
			envValue:    "test",
			response: map[string]any{
				"total": 1,
				"deliveries": []map[string]any{
					{"id": 9, "environment": "test", "status": "sent", "event_type": "firing", "cluster_name": "c-test", "channel_name": "feishu"},
				},
			},
			expectCell: "test",
		},
		{
			name:        "diagnostics error groups",
			operationID: "diagnostics.error.group.list",
			route:       "/api/v1/diagnostics/errors/groups",
			args:        []string{"diagnostics", "error", "group", "list"},
			envValue:    "dev",
			response: map[string]any{
				"total": 1,
				"items": []map[string]any{
					{"id": 3, "cluster_environment": "dev", "last_cluster_id": 5, "occurrence_count": 12, "title": "OOM"},
				},
			},
			expectCell: "dev",
		},
		{
			name:        "diagnostics inspections",
			operationID: "diagnostics.inspection.list",
			route:       "/api/v1/diagnostics/inspections",
			args:        []string{"diagnostics", "inspection", "list"},
			envValue:    "prod",
			response: map[string]any{
				"total": 1,
				"items": []map[string]any{
					{"id": 4, "cluster_environment": "prod", "cluster_name": "c-prod", "status": "completed", "trigger_source": "manual", "summary": "ok"},
				},
			},
			expectCell: "prod",
		},
		{
			name:        "diagnostics tasks",
			operationID: "diagnostics.task.list",
			route:       "/api/v1/diagnostics/tasks",
			args:        []string{"diagnostics", "task", "list"},
			envValue:    "unset",
			response: map[string]any{
				"total": 1,
				"items": []map[string]any{
					{"id": 7, "cluster_id": 8, "status": "ready", "trigger_source": "manual", "summary": "collect"},
				},
			},
			expectCell: "-",
		},
		{
			name:        "diagnostics auto policies",
			operationID: "diagnostics.auto-policy.list",
			route:       "/api/v1/diagnostics/auto-policies",
			args:        []string{"diagnostics", "auto-policy", "list"},
			envValue:    "test",
			response: map[string]any{
				"total": 2,
				"items": []map[string]any{
					{"id": 11, "cluster_id": 0, "environment": "test", "enabled": true, "name": "env-policy"},
					{"id": 12, "cluster_id": 6, "cluster_environment": "prod", "enabled": false, "name": "cluster-policy"},
				},
			},
			expectCell: "test",
		},
		{
			name:        "audit logs",
			operationID: "audit.log.list",
			route:       "/api/v1/audit-logs",
			args:        []string{"audit", "list"},
			envValue:    "prod",
			response: map[string]any{
				"total": 1,
				"logs": []map[string]any{
					{"id": 21, "environment": "prod", "action": "restart", "resource_type": "cluster", "resource_id": "6", "username": "admin", "result_status": "success"},
				},
			},
			expectCell: "prod",
		},
		{
			name:        "audit commands",
			operationID: "audit.command.list",
			route:       "/api/v1/commands",
			args:        []string{"audit", "command", "list"},
			envValue:    "dev",
			response: map[string]any{
				"total": 1,
				"commands": []map[string]any{
					{"id": 31, "host_environment": "dev", "host_id": 2, "command_type": "health_check", "status": "success", "command_id": "cmd-31"},
				},
			},
			expectCell: "dev",
		},
		{
			name:        "sync jobs",
			operationID: "sync.job.list",
			route:       "/api/v1/sync/jobs",
			args:        []string{"sync", "job", "list"},
			envValue:    "prod",
			response: map[string]any{
				"total": 1,
				"items": []map[string]any{
					{"id": 41, "cluster_environment": "prod", "cluster_id": 53, "status": "success", "mode": "batch", "source": "stx", "started_at": "2026-12-26T10:00:00Z"},
				},
			},
			expectCell: "prod",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotEnv string
			var hasEnv bool
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				writer.Header().Set("Content-Type", "application/json")
				if request.URL.Path == "/api/v1/capabilities" {
					writeAuditCapabilities(t, writer, tc.operationID)
					return
				}
				if request.URL.Path != tc.route {
					t.Errorf("unexpected path: %s", request.URL.Path)
				}
				hasEnv = request.URL.Query().Has("environment")
				gotEnv = request.URL.Query().Get("environment")
				_ = json.NewEncoder(writer).Encode(map[string]any{"data": tc.response})
			}))
			defer server.Close()

			store := newExecutionTestStore(t, server.URL, "test-token")

			tableArgs := append(append([]string{}, tc.args...), "--environment", tc.envValue, "--output", "table")
			stdout, stderr, code := runEnvListCommand(t, store, tableArgs...)
			if code != int(clioutput.ExitSuccess) || strings.TrimSpace(stderr) != "" {
				t.Fatalf("table run failed: code=%d stdout=%s stderr=%s", code, stdout, stderr)
			}
			if !hasEnv || gotEnv != tc.envValue {
				t.Fatalf("expected environment query %q, got has=%t val=%q", tc.envValue, hasEnv, gotEnv)
			}
			if !strings.Contains(stdout, "ENV") || !strings.Contains(stdout, tc.expectCell) || !strings.Contains(stdout, "OPERATION_ID") {
				t.Fatalf("expected table with ENV header and %q, got:\n%s", tc.expectCell, stdout)
			}

			formatArgs := append(append([]string{}, tc.args...), "--environment", tc.envValue, "--format", "table")
			fmtOut, fmtErr, fmtCode := runEnvListCommand(t, store, formatArgs...)
			if fmtCode != int(clioutput.ExitSuccess) || strings.TrimSpace(fmtErr) != "" || !strings.Contains(fmtOut, "ENV") {
				t.Fatalf("format=table run failed: code=%d stdout=%s stderr=%s", fmtCode, fmtOut, fmtErr)
			}

			jsonArgs := append(append([]string{}, tc.args...), "--environment", tc.envValue)
			jsonOut, jsonErr, jsonCode := runEnvListCommand(t, store, jsonArgs...)
			if jsonCode != int(clioutput.ExitSuccess) || strings.TrimSpace(jsonErr) != "" {
				t.Fatalf("json run failed: code=%d stdout=%s stderr=%s", jsonCode, jsonOut, jsonErr)
			}
			var decoded map[string]any
			if err := json.Unmarshal([]byte(jsonOut), &decoded); err != nil {
				t.Fatalf("json output invalid: %v\n%s", err, jsonOut)
			}
			if decoded["operation_id"] != tc.operationID {
				t.Fatalf("unexpected operation_id: %#v", decoded["operation_id"])
			}

			hasEnv = false
			gotEnv = ""
			plainOut, plainErr, plainCode := runEnvListCommand(t, store, tc.args...)
			if plainCode != int(clioutput.ExitSuccess) || strings.TrimSpace(plainErr) != "" {
				t.Fatalf("plain run failed: code=%d stdout=%s stderr=%s", plainCode, plainOut, plainErr)
			}
			if hasEnv {
				t.Fatalf("expected environment query to be omitted when flag not set, got %q", gotEnv)
			}
		})
	}
}

func TestEnvListTableEmptyAndPickBypass(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		if request.URL.Path == "/api/v1/capabilities" {
			writeAuditCapabilities(t, writer, "audit.command.list")
			return
		}
		_ = json.NewEncoder(writer).Encode(map[string]any{"data": map[string]any{"total": 0, "commands": []any{}}})
	}))
	defer server.Close()

	store := newExecutionTestStore(t, server.URL, "test-token")
	stdout, stderr, code := runEnvListCommand(t, store, "audit", "command", "list", "--output", "table")
	if code != int(clioutput.ExitSuccess) || strings.TrimSpace(stderr) != "" {
		t.Fatalf("empty table run failed: code=%d stdout=%s stderr=%s", code, stdout, stderr)
	}
	if !strings.Contains(stdout, "NO RESULTS") || !strings.Contains(stdout, "TOTAL") {
		t.Fatalf("expected NO RESULTS and TOTAL in empty table, got:\n%s", stdout)
	}

	pickOut, pickErr, pickCode := runEnvListCommand(t, store, "audit", "command", "list", "--output", "table", "--pick", "total")
	if pickCode != int(clioutput.ExitSuccess) || strings.TrimSpace(pickErr) != "" {
		t.Fatalf("pick table run failed: code=%d stdout=%s stderr=%s", pickCode, pickOut, pickErr)
	}
	if !strings.Contains(pickOut, "FIELD") || !strings.Contains(pickOut, "total") {
		t.Fatalf("expected default renderer for --pick table, got:\n%s", pickOut)
	}
}

func runEnvListCommand(t *testing.T, store *cliConfig.Store, args ...string) (string, string, int) {
	t.Helper()
	storeProvider := func() (*cliConfig.Store, error) { return store, nil }
	root := &cobra.Command{Use: "stx", SilenceUsage: true, SilenceErrors: true}
	clioutput.AddGlobalFlags(root)
	root.AddCommand(newGeneratedCommands(storeProvider)...)
	var stdout, stderr strings.Builder
	exitCode := executeCommand(root, args, &stdout, &stderr)
	return stdout.String(), stderr.String(), exitCode
}
