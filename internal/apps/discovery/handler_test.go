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

package discovery

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

type failingAgentDiscoverer struct {
	err error
}

func (f *failingAgentDiscoverer) TriggerDiscovery(_ context.Context, _ string) ([]*DiscoveredCluster, error) {
	return nil, f.err
}

func (f *failingAgentDiscoverer) DiscoverProcesses(_ context.Context, _ string) ([]*DiscoveredProcess, error) {
	return nil, f.err
}

func assertErrorMsgOnly(t *testing.T, recorder *httptest.ResponseRecorder, wantStatus int) string {
	t.Helper()
	if recorder.Code != wantStatus {
		t.Fatalf("status = %d, want %d, body=%s", recorder.Code, wantStatus, recorder.Body.String())
	}
	var payload map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal response: %v, body=%s", err, recorder.Body.String())
	}
	if _, hasLegacy := payload["error"]; hasLegacy {
		t.Fatalf("unexpected legacy error key in response: %#v", payload)
	}
	msg, ok := payload["error_msg"].(string)
	if !ok || msg == "" {
		t.Fatalf("expected non-empty error_msg, got %#v", payload)
	}
	return msg
}

func TestHandlerErrorResponsesUseErrorMsg(t *testing.T) {
	gin.SetMode(gin.TestMode)

	buildRouter := func(svc *Service) *gin.Engine {
		router := gin.New()
		h := NewHandler(svc)
		router.POST("/api/v1/hosts/:id/discover-processes", h.DiscoverProcesses)
		router.POST("/api/v1/hosts/:id/discover", h.TriggerDiscovery)
		router.POST("/api/v1/hosts/:id/discover/confirm", h.ConfirmDiscovery)
		return router
	}

	endpoints := []struct {
		name string
		path string
		body string
	}{
		{name: "discover-processes", path: "/api/v1/hosts/abc/discover-processes"},
		{name: "discover", path: "/api/v1/hosts/abc/discover"},
		{name: "confirm", path: "/api/v1/hosts/abc/discover/confirm", body: `{}`},
	}
	for _, ep := range endpoints {
		t.Run("invalid_host_id/"+ep.name, func(t *testing.T) {
			router := buildRouter(NewService())
			req := httptest.NewRequest(http.MethodPost, ep.path, bytes.NewBufferString(ep.body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			assertErrorMsgOnly(t, rec, http.StatusBadRequest)
		})
	}

	t.Run("confirm_bind_error", func(t *testing.T) {
		router := buildRouter(NewService())
		req := httptest.NewRequest(http.MethodPost, "/api/v1/hosts/1/discover/confirm", bytes.NewBufferString(`{`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		assertErrorMsgOnly(t, rec, http.StatusBadRequest)
	})

	cases := []struct {
		name       string
		host       *HostInfo
		discoverer AgentDiscoverer
		wantStatus int
	}{
		{
			name:       "host_not_found",
			host:       nil,
			discoverer: &fakeAgentDiscoverer{},
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "agent_not_installed",
			host:       &HostInfo{ID: 1, Name: "h1", AgentID: ""},
			discoverer: &fakeAgentDiscoverer{},
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "agent_offline",
			host:       &HostInfo{ID: 1, Name: "h1", AgentID: "a1", AgentStatus: "offline"},
			discoverer: &fakeAgentDiscoverer{},
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "discovery_internal_error",
			host:       &HostInfo{ID: 1, Name: "h1", AgentID: "a1", AgentStatus: "online"},
			discoverer: &failingAgentDiscoverer{err: errors.New("agent rpc failed")},
			wantStatus: http.StatusInternalServerError,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := NewService()
			svc.SetHostProvider(&fakeHostProvider{host: tc.host})
			svc.SetAgentDiscoverer(tc.discoverer)
			svc.SetClusterMatcher(&recordingMatcher{})
			router := buildRouter(svc)

			for _, route := range []struct {
				path string
				body string
			}{
				{path: "/api/v1/hosts/1/discover-processes"},
				{path: "/api/v1/hosts/1/discover"},
				{path: "/api/v1/hosts/1/discover/confirm", body: `{"host_id":1,"install_dirs":["/opt/st"]}`},
			} {
				req := httptest.NewRequest(http.MethodPost, route.path, bytes.NewBufferString(route.body))
				req.Header.Set("Content-Type", "application/json")
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, req)
				assertErrorMsgOnly(t, rec, tc.wantStatus)
			}
		})
	}
}
