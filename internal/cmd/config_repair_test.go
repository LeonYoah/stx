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
	"testing"

	"github.com/stretchr/testify/require"
)

func TestConfigRepairAndDiscoveryCommands(t *testing.T) {
	calls := 0
	versionConflict := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/capabilities":
			_, _ = w.Write([]byte(`{"data":{"operations":[{"operation_id":"host.discovery.process.list","revision":1,"allowed":true,"mode":"normal","risk":"R0"},{"operation_id":"host.k8s-discover","revision":1,"allowed":true,"mode":"normal","risk":"R0"},{"operation_id":"config.cluster.repair","revision":1,"allowed":true,"mode":"normal","risk":"R2"}]}}`))
		case "/api/v1/hosts/1/discover-processes":
			_, _ = w.Write([]byte(`{"success":true,"processes":[{"role":"master"},{"role":"worker","config_checks":[{"status":"missing"},{"status":"ok"}]}]}`))
		case "/api/v1/hosts/1/k8s/discover":
			_, _ = w.Write([]byte(`{"data":[{"master":{"config_checks":[{"status":"ok"},{"status":"warning"}]}}]}`))
		case "/api/v1/clusters/6/configs/repair":
			calls++
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if r.Method != "POST" || r.Header.Get("X-STX-Confirm") != "true" || r.Header.Get("Idempotency-Key") == "" || body["node_id"] != float64(10) || body["file"] != "hazelcast" || len(body) != 2 {
				t.Error("invalid repair request")
			}
			if versionConflict {
				w.WriteHeader(http.StatusConflict)
				_, _ = w.Write([]byte(`{"error_msg":"Cannot determine the SeaTunnel cluster version. Verify the version and retry. No configuration was changed or backed up."}`))
				return
			}
			_, _ = w.Write([]byte(`{"data":{"rolling_restart_required":true}}`))
		default:
			t.Errorf("unexpected route %s", r.URL.Path)
		}
	}))
	defer server.Close()
	store := newExecutionTestStore(t, server.URL, "test-token")
	for _, args := range [][]string{{"host", "discovery", "process", "list", "1"}, {"host", "k8s-discover", "1"}} {
		out, stderr, code := runConfigCommand(t, store, args...)
		require.Zero(t, code, stderr)
		require.Contains(t, out, "config_summary")
		if args[1] == "discovery" {
			require.Contains(t, out, "unchecked")
		}
		out, stderr, code = runConfigCommand(t, store, append(args, "--json")...)
		require.Zero(t, code, stderr)
		require.True(t, json.Valid([]byte(out)))
		require.Contains(t, out, "config_checks")
	}
	args := []string{"config", "cluster", "repair", "6", "--node-id", "10", "--file", "hazelcast"}
	_, _, code := runConfigCommand(t, store, args...)
	require.NotZero(t, code)
	require.Zero(t, calls)
	out, stderr, code := runConfigCommand(t, store, append(args, "--confirm")...)
	require.Zero(t, code, stderr)
	require.Contains(t, out, "rolling_restart_required")
	require.Equal(t, 1, calls)
	versionConflict = true
	out, stderr, code = runConfigCommand(t, store, append(args, "--confirm", "--idempotency-key", "version-recheck", "--confirmation-id", "confirmed-version-recheck")...)
	require.NotZero(t, code)
	require.Empty(t, out)
	require.Contains(t, stderr, "SeaTunnel cluster version")
	require.Equal(t, 2, calls)
}
