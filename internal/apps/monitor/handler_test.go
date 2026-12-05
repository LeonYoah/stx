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

package monitor

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func assertMonitorErrorMsgOnly(t *testing.T, recorder *httptest.ResponseRecorder, wantStatus int) string {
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

	database, cleanup := setupMonitorServiceTestDB(t)
	t.Cleanup(cleanup)

	repo := NewRepository(database)
	svc := NewService(repo)
	svc.SetKubernetesChecker(func(_ context.Context, clusterID uint) bool {
		return clusterID == 42
	})

	router := gin.New()
	h := NewHandler(svc)
	router.GET("/api/v1/clusters/:id/monitor-config", h.GetMonitorConfig)
	router.PUT("/api/v1/clusters/:id/monitor-config", h.UpdateMonitorConfig)
	router.GET("/api/v1/clusters/:id/events", h.ListProcessEvents)
	router.GET("/api/v1/clusters/:id/events/stats", h.GetEventStats)

	invalidIDCases := []struct {
		method string
		path   string
		body   string
	}{
		{method: http.MethodGet, path: "/api/v1/clusters/bad/monitor-config"},
		{method: http.MethodPut, path: "/api/v1/clusters/bad/monitor-config", body: `{}`},
		{method: http.MethodGet, path: "/api/v1/clusters/bad/events"},
		{method: http.MethodGet, path: "/api/v1/clusters/bad/events/stats"},
	}
	for _, tc := range invalidIDCases {
		t.Run("invalid_cluster_id/"+tc.method+"_"+tc.path, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, bytes.NewBufferString(tc.body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			assertMonitorErrorMsgOnly(t, rec, http.StatusBadRequest)
		})
	}

	t.Run("update_bind_error", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPut, "/api/v1/clusters/8/monitor-config", bytes.NewBufferString(`{`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		assertMonitorErrorMsgOnly(t, rec, http.StatusBadRequest)
	})

	t.Run("update_kubernetes_unsupported", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPut, "/api/v1/clusters/42/monitor-config", bytes.NewBufferString(`{"auto_restart":true}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		assertMonitorErrorMsgOnly(t, rec, http.StatusBadRequest)
	})

	t.Run("update_invalid_interval", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPut, "/api/v1/clusters/8/monitor-config", bytes.NewBufferString(`{"monitor_interval":999}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		assertMonitorErrorMsgOnly(t, rec, http.StatusBadRequest)
	})

	t.Run("internal_db_errors", func(t *testing.T) {
		sqlDB, err := database.DB()
		if err != nil {
			t.Fatalf("get sql DB: %v", err)
		}
		if err := sqlDB.Close(); err != nil {
			t.Fatalf("close sql DB: %v", err)
		}

		for _, tc := range []struct {
			method string
			path   string
			body   string
		}{
			{method: http.MethodGet, path: "/api/v1/clusters/8/monitor-config"},
			{method: http.MethodPut, path: "/api/v1/clusters/8/monitor-config", body: `{"auto_restart":true}`},
			{method: http.MethodGet, path: "/api/v1/clusters/8/events"},
			{method: http.MethodGet, path: "/api/v1/clusters/8/events/stats"},
		} {
			req := httptest.NewRequest(tc.method, tc.path, bytes.NewBufferString(tc.body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			assertMonitorErrorMsgOnly(t, rec, http.StatusInternalServerError)
		}
	})
}
