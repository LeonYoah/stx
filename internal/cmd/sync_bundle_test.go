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

func TestSyncVariableEnvironmentCLI(t *testing.T) {
	for _, tc := range []struct {
		op, method, path, env string
		args                  []string
	}{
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
