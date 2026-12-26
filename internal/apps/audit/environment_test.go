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

package audit

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/LeonYoah/stx/internal/apps/auth"
	"github.com/LeonYoah/stx/internal/pkg/locale"
	"github.com/gin-gonic/gin"
)

func TestAuditLogEnvironmentAutoPopulationAndFilter(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, cleanup := setupTestDB(t)
	defer cleanup()
	repo := NewRepository(db)
	handler := NewHandler(repo)
	ctx := context.Background()
	admin := &auth.User{ID: 1, Username: "admin", IsActive: true, IsAdmin: true}

	cRec, _ := gin.CreateTestContext(httptest.NewRecorder())
	cRec.Request = httptest.NewRequest(http.MethodPost, "/api/v1/clusters", nil)
	if err := RecordFromGin(cRec, repo, 1, "admin", "create", "cluster", "1", "c-prod", AuditDetails{"environment": "PROD"}); err != nil {
		t.Fatalf("RecordFromGin prod: %v", err)
	}
	if err := RecordFromGin(cRec, repo, 1, "admin", "update", "cluster", "2", "c-unknown", AuditDetails{"environment": "staging"}); err != nil {
		t.Fatalf("RecordFromGin unknown: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/clusters/3/restart", nil)
	if err := RecordFromGinNoUser(repo, req, 1, "admin", "restart", "cluster", "3", "c-test", AuditDetails{"environment": "testing"}); err != nil {
		t.Fatalf("RecordFromGinNoUser test: %v", err)
	}
	if err := RecordFromGinNoUser(repo, req, 1, "admin", "restart", "cluster", "4", "c-bad", AuditDetails{"environment": "invalid"}); err != nil {
		t.Fatalf("RecordFromGinNoUser invalid: %v", err)
	}

	if err := repo.CreateAuditLog(ctx, &AuditLog{
		Username:     "admin",
		Action:       "create",
		ResourceType: "cluster",
		ResourceID:   "5",
		Details:      AuditDetails{"environment": "开发环境"},
	}); err != nil {
		t.Fatalf("CreateAuditLog dev: %v", err)
	}
	if err := repo.CreateAuditLog(ctx, &AuditLog{
		Username:     "admin",
		Action:       "create",
		ResourceType: "cluster",
		ResourceID:   "6",
		Environment:  "production",
	}); err != nil {
		t.Fatalf("CreateAuditLog explicit env: %v", err)
	}

	type listResp struct {
		ErrorMsg string `json:"error_msg"`
		Data     struct {
			Total int64           `json:"total"`
			Logs  []*AuditLogInfo `json:"logs"`
		} `json:"data"`
	}

	tests := []struct {
		query     string
		wantTotal int64
		wantEnv   string
	}{
		{query: "/api/v1/audit-logs?current=1&size=20&environment=prod", wantTotal: 2, wantEnv: "prod"},
		{query: "/api/v1/audit-logs?current=1&size=20&environment=test", wantTotal: 1, wantEnv: "test"},
		{query: "/api/v1/audit-logs?current=1&size=20&environment=dev", wantTotal: 1, wantEnv: "dev"},
		{query: "/api/v1/audit-logs?current=1&size=20&environment=unset", wantTotal: 2, wantEnv: ""},
		{query: "/api/v1/audit-logs?current=1&size=20", wantTotal: 6},
	}

	for _, tc := range tests {
		rec := serveAuditHandler(t, admin, http.MethodGet, tc.query, "", handler.ListAuditLogs)
		var resp listResp
		decodeAuditResponse(t, rec, http.StatusOK, &resp)
		if resp.Data.Total != tc.wantTotal {
			t.Fatalf("query %s: want total %d, got %d", tc.query, tc.wantTotal, resp.Data.Total)
		}
		if tc.wantEnv != "" {
			for _, item := range resp.Data.Logs {
				if item.Environment != tc.wantEnv {
					t.Fatalf("query %s: want env %q, got %q", tc.query, tc.wantEnv, item.Environment)
				}
			}
		}
	}

	rec := serveAuditHandler(t, admin, http.MethodGet, "/api/v1/audit-logs?current=1&size=20&environment=unset", "", handler.ListAuditLogs)
	var unsetResp listResp
	decodeAuditResponse(t, rec, http.StatusOK, &unsetResp)
	for _, item := range unsetResp.Data.Logs {
		if item.Environment != "" {
			t.Fatalf("expected empty environment for unset row, got %q", item.Environment)
		}
	}

	for _, lc := range []struct {
		lang locale.Locale
		want string
	}{
		{lang: locale.ZH, want: "无效的环境筛选参数"},
		{lang: locale.EN, want: "Invalid environment filter"},
	} {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		r := httptest.NewRequest(http.MethodGet, "/api/v1/audit-logs?current=1&size=20&environment=staging", nil)
		c.Request = r.WithContext(locale.WithLocale(r.Context(), lc.lang))
		auth.SetUserToContext(c, admin)
		handler.ListAuditLogs(c)
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("lang %s: expected 400, got %d", lc.lang, recorder.Code)
		}
		if !strings.Contains(recorder.Body.String(), lc.want) {
			t.Fatalf("lang %s: expected %q in %s", lc.lang, lc.want, recorder.Body.String())
		}
	}
}

func TestCommandLogsHostEnvironmentFilterAndPopulation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, cleanup := setupTestDB(t)
	defer cleanup()
	repo := NewRepository(db)
	handler := NewHandler(repo)
	ctx := context.Background()
	admin := &auth.User{ID: 1, Username: "admin", IsActive: true, IsAdmin: true}

	hProd := uint(11)
	hTest := uint(22)
	hUnset := uint(33)
	for _, cmd := range []*CommandLog{
		{CommandID: "cmd-prod", AgentID: "agent-1", HostID: &hProd, CommandType: "start", Status: CommandStatusSuccess},
		{CommandID: "cmd-test", AgentID: "agent-2", HostID: &hTest, CommandType: "stop", Status: CommandStatusSuccess},
		{CommandID: "cmd-unset-host", AgentID: "agent-3", HostID: &hUnset, CommandType: "probe", Status: CommandStatusSuccess},
		{CommandID: "cmd-no-host", AgentID: "agent-4", HostID: nil, CommandType: "probe", Status: CommandStatusSuccess},
	} {
		if err := repo.CreateCommandLog(ctx, cmd); err != nil {
			t.Fatalf("create command log %s: %v", cmd.CommandID, err)
		}
	}

	type cmdResp struct {
		ErrorMsg string `json:"error_msg"`
		Data     struct {
			Total    int64             `json:"total"`
			Commands []*CommandLogInfo `json:"commands"`
		} `json:"data"`
	}

	nilFilteredRec := serveAuditHandler(t, admin, http.MethodGet, "/api/v1/commands?current=1&size=20&environment=prod", "", handler.ListCommandLogs)
	var nilFiltered cmdResp
	decodeAuditResponse(t, nilFilteredRec, http.StatusOK, &nilFiltered)
	if nilFiltered.Data.Total != 0 || len(nilFiltered.Data.Commands) != 0 {
		t.Fatalf("nil resolver with env filter should return empty, got %+v", nilFiltered.Data)
	}

	nilAllRec := serveAuditHandler(t, admin, http.MethodGet, "/api/v1/commands?current=1&size=20", "", handler.ListCommandLogs)
	var nilAll cmdResp
	decodeAuditResponse(t, nilAllRec, http.StatusOK, &nilAll)
	if nilAll.Data.Total != 4 {
		t.Fatalf("nil resolver without env filter should return 4, got %d", nilAll.Data.Total)
	}

	handler.SetHostEnvironmentResolver(func(ctx context.Context) (map[uint]string, error) {
		return map[uint]string{
			hProd:  "production",
			hTest:  "test",
			hUnset: "",
		}, nil
	})

	allRec := serveAuditHandler(t, admin, http.MethodGet, "/api/v1/commands?current=1&size=20", "", handler.ListCommandLogs)
	var allResp cmdResp
	decodeAuditResponse(t, allRec, http.StatusOK, &allResp)
	envByID := make(map[string]string, len(allResp.Data.Commands))
	for _, cmd := range allResp.Data.Commands {
		envByID[cmd.CommandID] = cmd.HostEnvironment
	}
	if envByID["cmd-prod"] != "prod" || envByID["cmd-test"] != "test" || envByID["cmd-unset-host"] != "" || envByID["cmd-no-host"] != "" {
		t.Fatalf("unexpected populated host environments: %+v", envByID)
	}

	for _, tc := range []struct {
		query     string
		wantTotal int64
		wantEnv   string
	}{
		{query: "/api/v1/commands?current=1&size=20&environment=prod", wantTotal: 1, wantEnv: "prod"},
		{query: "/api/v1/commands?current=1&size=20&environment=test", wantTotal: 1, wantEnv: "test"},
		{query: "/api/v1/commands?current=1&size=20&environment=dev", wantTotal: 0},
		{query: "/api/v1/commands?current=1&size=20&environment=unset", wantTotal: 2},
	} {
		rec := serveAuditHandler(t, admin, http.MethodGet, tc.query, "", handler.ListCommandLogs)
		var resp cmdResp
		decodeAuditResponse(t, rec, http.StatusOK, &resp)
		if resp.Data.Total != tc.wantTotal {
			t.Fatalf("query %s: want total %d, got %d", tc.query, tc.wantTotal, resp.Data.Total)
		}
		if tc.wantEnv != "" {
			for _, cmd := range resp.Data.Commands {
				if cmd.HostEnvironment != tc.wantEnv {
					t.Fatalf("query %s: want host_environment %q, got %q", tc.query, tc.wantEnv, cmd.HostEnvironment)
				}
			}
		}
	}

	badRec := serveAuditHandler(t, admin, http.MethodGet, "/api/v1/commands?current=1&size=20&environment=staging", "", handler.ListCommandLogs)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid environment filter, got %d: %s", badRec.Code, badRec.Body.String())
	}
}
