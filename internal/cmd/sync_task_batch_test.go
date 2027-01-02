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

func TestSyncTaskBatchCLI(t *testing.T) {
	t.Run("dry-run calls batch endpoint without confirm", func(t *testing.T) {
		var got map[string]any
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/v1/sync/tasks/batch" || r.Method != http.MethodPost {
				t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
				return
			}
			require.NoError(t, json.NewDecoder(r.Body).Decode(&got))
			_, _ = w.Write([]byte(`{"data":{"action":"enable_schedule","dry_run":true,"eligible_count":2,"skipped_count":0}}`))
		}))
		defer server.Close()

		store := newExecutionTestStore(t, server.URL, "token")
		stdout, stderr, code := runSyncCommand(t, store, "sync", "task", "batch", "--action", "enable_schedule", "--ids", "1,2", "--dry-run")
		require.Zero(t, code, stderr)
		require.Equal(t, "enable_schedule", got["action"])
		require.Equal(t, true, got["dry_run"])
		require.Contains(t, stdout, `"eligible_count":2`)
	})

	t.Run("execute requires explicit --confirm-production for production confirmation", func(t *testing.T) {
		var got map[string]any
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/capabilities" {
				writeSyncCapabilities(t, w, "sync.task.batch", "R2")
				return
			}
			require.Equal(t, "/api/v1/sync/tasks/batch", r.URL.Path)
			got = nil
			require.NoError(t, json.NewDecoder(r.Body).Decode(&got))
			_, _ = w.Write([]byte(`{"data":{"action":"start","dry_run":false,"succeeded_count":2}}`))
		}))
		defer server.Close()

		store := newExecutionTestStore(t, server.URL, "token")
		_, _, code := runSyncCommand(t, store, "sync", "task", "batch", "--action", "start", "--ids", "1,2")
		require.NotZero(t, code)

		stdout, stderr, code := runSyncCommand(t, store, "sync", "task", "batch", "--action", "start", "--ids", "1,2", "--confirm")
		require.Zero(t, code, stderr)
		require.Equal(t, "start", got["action"])
		require.Equal(t, false, got["dry_run"])
		_, hasProdConfirm := got["confirm_production"]
		require.False(t, hasProdConfirm)
		require.Contains(t, stdout, `"succeeded_count":2`)

		stdout, stderr, code = runSyncCommand(t, store, "sync", "task", "batch", "--action", "start", "--ids", "1,2", "--confirm", "--confirm-production")
		require.Zero(t, code, stderr)
		require.Equal(t, true, got["confirm_production"])
		require.Contains(t, stdout, `"succeeded_count":2`)
	})
}
