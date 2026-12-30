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

package installer

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCheckpointMetadataDeadlineAndErrors(t *testing.T) {
	calls := make(chan map[string]any, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		if r.URL.Path != "/api/v1/storage/checkpoint/inspect-source-state" || json.NewDecoder(r.Body).Decode(&payload) != nil {
			t.Error("invalid request")
			w.WriteHeader(400)
			return
		}
		calls <- payload
		if payload["path"] == "bad" {
			http.Error(w, "private-detail ambiguous_file", 409)
			return
		}
		fmt.Fprint(w, `{"ok":true,"pipelineState":{"jobId":"9007199254740993"},"sources":[{"sourceMetadata":{"knownCount":2}}]}`)
	}))
	defer server.Close()
	t.Setenv(stxJavaProxyEndpointEnvVar, server.URL)
	request := func(path string, delay time.Duration) (*RuntimeStorageCheckpointSourceStateInspectResult, error) {
		return ExecuteCheckpointInspectSourceStateFromBase64(context.Background(), "", "2.3.13", path, "YQ==", map[string]any{"contentFormat": "hocon", "metadataTarget": map[string]any{"engineJobId": "9007199254740993", "deadline": float64(time.Now().Add(delay).UnixMilli())}})
	}
	if _, err := request("expired", -time.Second); err == nil || err.Error() != "timeout" || len(calls) != 0 {
		t.Fatal("expired metadata read reached the proxy")
	}
	data, err := request("ok", 3*time.Second)
	if err != nil || data == nil || data.PipelineState["jobId"] != "9007199254740993" || data.Sources[0]["sourceMetadata"] == nil {
		t.Fatalf("metadata round trip: %v", err)
	}
	payload := <-calls
	if ms := payload["probeTimeoutMs"].(float64); ms > 3000 || ms < 500 || payload["metadataTarget"] == nil || payload["jobConfig"].(map[string]any)["metadataTarget"] != nil {
		t.Fatal("metadata target or deadline was not forwarded")
	}
	if _, err := request("bad", 3*time.Second); err == nil || err.Error() != "ambiguous_file" || strings.Contains(err.Error(), "private-detail") {
		t.Fatal("proxy failure detail was not redacted")
	}
}
