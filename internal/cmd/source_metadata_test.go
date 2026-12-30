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
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSourceMetadataCLI(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/capabilities" {
			fmt.Fprint(w, `{"data":{"operations":[{"operation_id":"sync.job.source-metadata","revision":1,"allowed":true,"mode":"normal","risk":"R0"}]}}`)
			return
		}
		if r.URL.Path != "/api/v1/sync/jobs/7/source-metadata" || r.Method != "GET" || r.URL.Query().Get("source_index") != "0" || r.URL.Query().Get("pipeline_id") != "3" || r.URL.Query().Get("checkpoint_id") != "9007199254740993" {
			t.Errorf("unexpected source metadata query: %s", r.URL)
		}
		fmt.Fprint(w, `{"data":{"jobId":"7","pipelines":[{"pipelineId":3,"checkpointId":"9007199254740993"}]}}`)
	}))
	defer server.Close()
	stdout, stderr, code := runRuntimeStorageCommand(t, newExecutionTestStore(t, server.URL, "test-token"), "sync", "job", "source-metadata", "7", "--source-index", "0", "--pipeline-id", "3", "--checkpoint-id", "9007199254740993", "--output", "json")
	if code != 0 || !strings.Contains(stdout, "9007199254740993") {
		t.Fatalf("metadata command failed: %d %s %s", code, stdout, stderr)
	}
}
