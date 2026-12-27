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
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSyncBundleCLI(t *testing.T) {
	writes := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if r.Method == http.MethodPost {
			_ = json.NewDecoder(r.Body).Decode(&body)
		}
		switch r.URL.Path {
		case "/api/v1/capabilities":
			writeSyncCapabilities(t, w, "sync.bundle.import", "R1")
		case bundleRoute + "export":
			_, _ = w.Write([]byte(`{"data":{"schema_version":1}}`))
		case bundleRoute + "preflight":
			_, _ = w.Write([]byte(`{"data":{"preflight":"abc"}}`))
		case bundleRoute + "import":
			if body["preflight"] != "abc" || body["conflict"] != "rename" || body["cluster_id"] != float64(2) || body["confirm"] != true || r.Header.Get("X-STX-Confirm") != "true" {
				t.Errorf("invalid import request")
			}
			writes++
			_, _ = w.Write([]byte(`{"data":{"created":1}}`))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer server.Close()
	store := newExecutionTestStore(t, server.URL, "token")
	file := filepath.Join(t.TempDir(), "bundle.json")
	for _, args := range [][]string{{"export", "--ids", "2,3", "-o", file}, {"preflight", "-f", file, "--cluster", "2", "--json"}, {"import", "-f", file, "--cluster", "2", "--dry-run"}, {"import", "-f", file, "--cluster", "2", "--conflict", "rename", "--confirm"}} {
		_, stderr, code := runSyncCommand(t, store, append([]string{"sync", "bundle"}, args...)...)
		require.Zero(t, code, stderr)
	}
	_, _, code := runSyncCommand(t, store, "sync", "bundle", "import", "-f", file, "--cluster", "2", "--conflict", "overwrite")
	require.NotZero(t, code)
	require.Equal(t, 1, writes)
}

func TestSyncBundleCLIProdOverwriteSummary(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/capabilities":
			writeSyncCapabilities(t, w, "sync.bundle.import", "R1")
		case bundleRoute + "preflight":
			_, _ = w.Write([]byte(`{"data":{"preflight":"tok-prod","environment":"prod","target_environment":"prod","prod_overwrite_warning":true,"overwritten":1}}`))
		case bundleRoute + "import":
			_, _ = w.Write([]byte(`{"data":{"overwritten":1,"target_environment":"prod","prod_overwrite_warning":true}}`))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer server.Close()
	store := newExecutionTestStore(t, server.URL, "token")
	file := filepath.Join(t.TempDir(), "bundle.json")
	require.NoError(t, os.WriteFile(file, []byte(`{"schema_version":1}`), 0600))

	stdout, stderr, code := runSyncCommand(t, store, "sync", "bundle", "preflight", "-f", file, "--cluster", "2", "--conflict", "overwrite", "--json")
	require.Zero(t, code, stderr)
	require.Contains(t, stdout, `"target_environment":"prod"`)
	require.Contains(t, stdout, `"prod_overwrite_warning":true`)

	stdout, stderr, code = runSyncCommand(t, store, "sync", "bundle", "import", "-f", file, "--cluster", "2", "--conflict", "overwrite", "--confirm", "--json")
	require.Zero(t, code, stderr)
	require.Contains(t, stdout, `"overwritten":1`)
}

func TestSyncBundleCLIV2FlagsAndUnboundImport(t *testing.T) {
	var exportBody, preflightBody, importBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if r.Method == http.MethodPost {
			_ = json.NewDecoder(r.Body).Decode(&body)
		}
		switch r.URL.Path {
		case "/api/v1/capabilities":
			writeSyncCapabilities(t, w, "sync.bundle.import", "R1")
		case bundleRoute + "export":
			exportBody = body
			_, _ = w.Write([]byte(`{"data":{"schema_version":1,"variable_values_omitted":false,"redacted_content_tasks":["orders/legacy"]}}`))
		case bundleRoute + "preflight":
			preflightBody = body
			_, _ = w.Write([]byte(`{"data":{"preflight":"tok-v2","can_fill_prod_secrets":true,"shared_variable_readiness":[{"key":"DB_HOST","type":"string","available_envs":[],"bundled_envs":["dev","test","prod"],"missing_envs":[]}],"planned_variables":[{"key":"DB_HOST","env":"dev"}],"missing_local_secret_items":[{"task_path":"orders/legacy","key":"API_TOKEN"}],"redacted_content_tasks":["orders/legacy"]}}`))
		case bundleRoute + "import":
			importBody = body
			_, _ = w.Write([]byte(`{"data":{"created":1,"created_variables":[{"key":"DB_HOST","env":"dev"}]}}`))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer server.Close()
	store := newExecutionTestStore(t, server.URL, "token")
	file := filepath.Join(t.TempDir(), "bundle-v2.json")

	stdout, stderr, code := runSyncCommand(t, store, "sync", "bundle", "export", "--all", "--include-variable-values", "-o", file, "--json")
	require.Zero(t, code, stderr)
	require.Equal(t, true, exportBody["include_variable_values"])
	require.Contains(t, stdout, `"variable_values_omitted":false`)
	require.Contains(t, stdout, `"orders/legacy"`)

	stdout, stderr, code = runSyncCommand(t, store, "sync", "bundle", "preflight", "-f", file, "--import-variable-values", "--json")
	require.Zero(t, code, stderr)
	require.Equal(t, float64(0), preflightBody["cluster_id"])
	require.Equal(t, true, preflightBody["import_variable_values"])
	require.Contains(t, stdout, `"shared_variable_readiness"`)
	require.Contains(t, stdout, `"missing_local_secret_items"`)
	require.Contains(t, stdout, `"can_fill_prod_secrets":true`)
	require.Contains(t, stdout, `"redacted_content_tasks"`)

	stdout, stderr, code = runSyncCommand(t, store, "sync", "bundle", "import", "-f", file, "--import-variable-values", "--confirm", "--json")
	require.Zero(t, code, stderr)
	require.Equal(t, float64(0), importBody["cluster_id"])
	require.Equal(t, true, importBody["import_variable_values"])
	require.Contains(t, stdout, `"created_variables"`)

	_, _, secretFlagCode := runSyncCommand(t, store, "sync", "bundle", "import", "-f", file, "--secret", "DB_PASS=abc", "--confirm")
	require.NotZero(t, secretFlagCode)

	oversizedFile := filepath.Join(t.TempDir(), "oversized-33mib.json")
	f, err := os.Create(oversizedFile)
	require.NoError(t, err)
	require.NoError(t, f.Truncate((32<<20)+1))
	require.NoError(t, f.Close())
	_, oversizedStderr, oversizedCode := runSyncCommand(t, store, "sync", "bundle", "preflight", "-f", oversizedFile)
	require.NotZero(t, oversizedCode)
	require.Contains(t, oversizedStderr, "32 MiB")
}

func TestSyncVariableEnvironmentCLI(t *testing.T) {
	for _, tc := range []struct {
		op, method, path, env string
		args                  []string
	}{
		{"list", http.MethodGet, "", "common", []string{"--env", "common"}},
		{"list", http.MethodGet, "", "prod", []string{"--env", "prod"}},
		{"create", http.MethodPost, "", "test", []string{"--key", "HOST", "--value", "example", "--env", "test", "--confirm"}},
		{"update", http.MethodPut, "/3", "", []string{"3", "--env=", "--confirm"}},
	} {
		t.Run(tc.op, func(t *testing.T) {
			var called bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/v1/capabilities" {
					risk := "R1"
					if tc.op == "list" {
						risk = "R0"
					}
					writeSyncCapabilities(t, w, "sync.variable."+tc.op, risk)
					return
				}
				if r.URL.Path != "/api/v1/sync/global-variables"+tc.path || r.Method != tc.method {
					t.Errorf("unexpected route %s %s", r.Method, r.URL.Path)
					return
				}
				var env any = r.URL.Query().Get("env")
				if tc.op != "list" {
					var body map[string]any
					_ = json.NewDecoder(r.Body).Decode(&body)
					env = body["env"]
				}
				if env != tc.env {
					t.Error("incorrect target environment")
				}
				called = true
				if tc.op == "list" {
					_, _ = w.Write([]byte(`{"data":{"items":[{"key":"HOST","created_by":101,"created_by_name":"alice","value":"******"}]}}`))
				} else {
					_, _ = w.Write([]byte(`{"data":{"items":[]}}`))
				}
			}))
			defer server.Close()
			store := newExecutionTestStore(t, server.URL, "token")
			stdout, stderr, code := runSyncCommand(t, store, append([]string{"sync", "variable", tc.op}, tc.args...)...)
			require.Zero(t, code, stderr)
			require.True(t, called)
			if tc.op == "list" {
				require.Contains(t, stdout, "alice")
			}
		})
	}
}

func TestSharedAndClusterEnvironmentCLI(t *testing.T) {
	file := filepath.Join(t.TempDir(), "values.json")
	require.NoError(t, os.WriteFile(file, []byte(`{"key":"HOST","value_type":"string","values":[{"env":"prod","value":"endpoint"}]}`), 0600))
	for _, tc := range []struct {
		op, path, key string
		value         any
		args          []string
	}{
		{"sync.variable.replace", "/api/v1/sync/global-variables/replace", "key", "HOST", []string{"sync", "variable", "replace", "--request-file", file, "--confirm"}},
		{"host.register-clusters", "/api/v1/hosts/8/discover/confirm", "environment", "test", []string{"host", "register-clusters", "8", "--environment", "test", "--install-dir", "/opt/seatunnel", "--confirm"}},
		{"cluster.update", "/api/v1/clusters/9", "environment", "", []string{"cluster", "update", "9", "--environment=", "--confirm"}},
	} {
		t.Run(tc.op, func(t *testing.T) {
			called := false
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/v1/capabilities" {
					writeSyncCapabilities(t, w, tc.op, "R1")
					return
				}
				var body map[string]any
				if r.URL.Path != tc.path || json.NewDecoder(r.Body).Decode(&body) != nil || body[tc.key] != tc.value {
					t.Error("unexpected path or request body")
					return
				}
				called = true
				_, _ = w.Write([]byte(`{"data":{"id":1}}`))
			}))
			defer server.Close()
			store := newExecutionTestStore(t, server.URL, "token")
			run := runSyncCommand
			switch tc.args[0] {
			case "cluster":
				run = runClusterCommand
			case "host":
				run = runHostWriteCommand
			}
			_, stderr, code := run(t, store, tc.args...)
			require.Zero(t, code, stderr)
			require.True(t, called)
		})
	}
}
