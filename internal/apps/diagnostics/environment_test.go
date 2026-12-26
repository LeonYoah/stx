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

package diagnostics

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/LeonYoah/stx/internal/apps/audit"
	"github.com/LeonYoah/stx/internal/apps/auth"
	"github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/pkg/locale"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func newDiagnosticsEnvTestFixture(t *testing.T, clusters []*cluster.Cluster) (*Service, *Handler, *audit.Repository, *gorm.DB) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())
	database, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: gormlogger.Default.LogMode(gormlogger.Silent)})
	require.NoError(t, err)
	require.NoError(t, database.AutoMigrate(
		&SeatunnelErrorGroup{},
		&SeatunnelErrorEvent{},
		&SeatunnelLogCursor{},
		&ClusterInspectionReport{},
		&ClusterInspectionFinding{},
		&InspectionAutoPolicy{},
		&DiagnosticTask{},
		&DiagnosticTaskStep{},
		&DiagnosticNodeExecution{},
		&DiagnosticStepLog{},
		&audit.AuditLog{},
	))
	repo := NewRepository(database)
	auditRepo := audit.NewRepository(database)
	reader := &fakeMultiClusterReader{clusters: clusters}
	service := NewServiceWithRepository(repo, reader, nil, nil)
	service.SetAuditRepository(auditRepo)
	handler := NewHandler(service)
	handler.SetAuditRepository(auditRepo)
	return service, handler, auditRepo, database
}

func newDiagnosticsEnvRouter(handler *Handler, user *auth.User, lang string) *gin.Engine {
	router := gin.New()
	router.Use(func(c *gin.Context) {
		if user != nil {
			auth.SetUserToContext(c, user)
		}
		if lang != "" {
			ctx := locale.WithLocale(c.Request.Context(), locale.Locale(lang))
			c.Request = c.Request.WithContext(ctx)
		}
		c.Next()
	})
	router.GET("/api/v1/diagnostics/bootstrap", handler.GetWorkspaceBootstrap)
	router.GET("/api/v1/diagnostics/errors/groups", handler.ListSeatunnelErrorGroups)
	router.GET("/api/v1/diagnostics/errors/events", handler.ListSeatunnelErrorEvents)
	router.GET("/api/v1/diagnostics/inspections", handler.ListInspectionReports)
	router.POST("/api/v1/diagnostics/inspections", handler.StartInspection)
	router.GET("/api/v1/diagnostics/tasks", handler.ListDiagnosticTasks)
	router.POST("/api/v1/diagnostics/tasks", handler.CreateDiagnosticTask)
	router.POST("/api/v1/diagnostics/tasks/:id/start", handler.StartDiagnosticTask)
	router.POST("/api/v1/diagnostics/resources/:code/run", handler.RunDiagnosticResource)
	router.GET("/api/v1/diagnostics/auto-policies", handler.ListAutoPolicies)
	router.POST("/api/v1/diagnostics/auto-policies", handler.CreateAutoPolicy)
	router.PUT("/api/v1/diagnostics/auto-policies/:id", handler.UpdateAutoPolicy)
	router.DELETE("/api/v1/diagnostics/auto-policies/:id", handler.DeleteAutoPolicy)
	return router
}

func envTestClusters() []*cluster.Cluster {
	return []*cluster.Cluster{
		{ID: 1, Name: "c-prod", Environment: "prod"},
		{ID: 2, Name: "c-test", Environment: "test"},
		{ID: 3, Name: "c-dev", Environment: "dev"},
		{ID: 4, Name: "c-unset", Environment: ""},
	}
}

func seedEnvTestData(t *testing.T, db *gorm.DB) {
	t.Helper()
	now := time.Now().UTC()
	for _, cid := range []uint{1, 2, 3, 4} {
		group := &SeatunnelErrorGroup{
			Fingerprint:        fmt.Sprintf("fp-%d", cid),
			FingerprintVersion: "v1",
			Title:              fmt.Sprintf("err-%d", cid),
			ExceptionClass:     "java.lang.RuntimeException",
			SampleMessage:      fmt.Sprintf("msg-%d", cid),
			OccurrenceCount:    1,
			FirstSeenAt:        now,
			LastSeenAt:         now,
			LastClusterID:      cid,
		}
		require.NoError(t, db.Create(group).Error)
		event := &SeatunnelErrorEvent{
			ErrorGroupID:   group.ID,
			Fingerprint:    group.Fingerprint,
			ClusterID:      cid,
			AgentID:        fmt.Sprintf("agent-%d", cid),
			Role:           "worker",
			InstallDir:     "/opt/st",
			SourceFile:     "worker.log",
			OccurredAt:     now,
			Message:        group.SampleMessage,
			ExceptionClass: group.ExceptionClass,
		}
		require.NoError(t, db.Create(event).Error)
		report := &ClusterInspectionReport{
			ClusterID:     cid,
			Status:        InspectionReportStatusCompleted,
			TriggerSource: InspectionTriggerSourceManual,
			Summary:       fmt.Sprintf("report-%d", cid),
		}
		require.NoError(t, db.Create(report).Error)
		task := &DiagnosticTask{
			ClusterID:     cid,
			TriggerSource: DiagnosticTaskSourceManual,
			Status:        DiagnosticTaskStatusSucceeded,
			Summary:       fmt.Sprintf("task-%d", cid),
			CreatedBy:     1,
			CreatedByName: "admin",
		}
		require.NoError(t, db.Create(task).Error)
		policy := &InspectionAutoPolicy{
			ClusterID:  cid,
			Name:       fmt.Sprintf("cluster-policy-%d", cid),
			Enabled:    true,
			Conditions: InspectionConditionItems{{TemplateCode: ConditionCodeScheduled, Enabled: true}},
		}
		require.NoError(t, db.Create(policy).Error)
	}
	for _, item := range []struct {
		name string
		env  string
	}{
		{name: "env-prod", env: "prod"},
		{name: "env-test", env: "test"},
		{name: "env-dev", env: "dev"},
		{name: "env-global", env: ""},
	} {
		require.NoError(t, db.Create(&InspectionAutoPolicy{
			ClusterID:   0,
			Environment: item.env,
			Name:        item.name,
			Enabled:     true,
			Conditions:  InspectionConditionItems{{TemplateCode: ConditionCodeScheduled, Enabled: true}},
		}).Error)
	}
}

func TestDiagnosticsEnvironmentFilteringAndInvalid400(t *testing.T) {
	_, handler, _, db := newDiagnosticsEnvTestFixture(t, envTestClusters())
	seedEnvTestData(t, db)
	admin := &auth.User{ID: 1, Username: "admin", IsActive: true, IsAdmin: true}
	router := newDiagnosticsEnvRouter(handler, admin, "en")

	endpoints := []string{
		"/api/v1/diagnostics/bootstrap",
		"/api/v1/diagnostics/errors/groups",
		"/api/v1/diagnostics/errors/events",
		"/api/v1/diagnostics/inspections",
		"/api/v1/diagnostics/tasks",
		"/api/v1/diagnostics/auto-policies",
	}
	for _, endpoint := range endpoints {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, endpoint+"?environment=staging", nil)
		router.ServeHTTP(rec, req)
		require.Equal(t, http.StatusBadRequest, rec.Code, "endpoint=%s body=%s", endpoint, rec.Body.String())
		assert.Contains(t, rec.Body.String(), "Invalid environment filter")

		zhRouter := newDiagnosticsEnvRouter(handler, admin, "zh")
		zhRec := httptest.NewRecorder()
		zhRouter.ServeHTTP(zhRec, httptest.NewRequest(http.MethodGet, endpoint+"?environment=staging", nil))
		require.Equal(t, http.StatusBadRequest, zhRec.Code)
		assert.Contains(t, zhRec.Body.String(), "无效的环境筛选参数")
	}

	envCases := []struct {
		queryEnv  string
		clusterID uint
		wantEnv   string
	}{
		{queryEnv: "prod", clusterID: 1, wantEnv: "prod"},
		{queryEnv: "test", clusterID: 2, wantEnv: "test"},
		{queryEnv: "dev", clusterID: 3, wantEnv: "dev"},
		{queryEnv: "unset", clusterID: 4, wantEnv: ""},
	}
	for _, tc := range envCases {
		t.Run("filter_"+tc.queryEnv, func(t *testing.T) {
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/diagnostics/bootstrap?environment="+tc.queryEnv, nil))
			require.Equal(t, http.StatusOK, rec.Code)
			var bootResp struct {
				Data WorkspaceBootstrapData `json:"data"`
			}
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &bootResp))
			require.Len(t, bootResp.Data.ClusterOptions, 1)
			assert.Equal(t, tc.clusterID, bootResp.Data.ClusterOptions[0].ClusterID)
			assert.Equal(t, tc.wantEnv, bootResp.Data.ClusterOptions[0].Environment)

			rec = httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/diagnostics/errors/groups?environment="+tc.queryEnv, nil))
			require.Equal(t, http.StatusOK, rec.Code)
			var groupResp struct {
				Data SeatunnelErrorGroupsData `json:"data"`
			}
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &groupResp))
			require.Equal(t, int64(1), groupResp.Data.Total)
			require.Len(t, groupResp.Data.Items, 1)
			assert.Equal(t, tc.clusterID, groupResp.Data.Items[0].LastClusterID)
			assert.Equal(t, tc.wantEnv, groupResp.Data.Items[0].ClusterEnvironment)

			rec = httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/diagnostics/errors/events?environment="+tc.queryEnv, nil))
			require.Equal(t, http.StatusOK, rec.Code)
			var eventResp struct {
				Data SeatunnelErrorEventsData `json:"data"`
			}
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &eventResp))
			require.Equal(t, int64(1), eventResp.Data.Total)
			require.Len(t, eventResp.Data.Items, 1)
			assert.Equal(t, tc.clusterID, eventResp.Data.Items[0].ClusterID)
			assert.Equal(t, tc.wantEnv, eventResp.Data.Items[0].ClusterEnvironment)

			rec = httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/diagnostics/inspections?environment="+tc.queryEnv, nil))
			require.Equal(t, http.StatusOK, rec.Code)
			var inspResp struct {
				Data ClusterInspectionReportsData `json:"data"`
			}
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &inspResp))
			require.Equal(t, int64(1), inspResp.Data.Total)
			require.Len(t, inspResp.Data.Items, 1)
			assert.Equal(t, tc.clusterID, inspResp.Data.Items[0].ClusterID)
			assert.Equal(t, tc.wantEnv, inspResp.Data.Items[0].ClusterEnvironment)

			rec = httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/diagnostics/tasks?environment="+tc.queryEnv, nil))
			require.Equal(t, http.StatusOK, rec.Code)
			var taskResp struct {
				Data DiagnosticTaskListData `json:"data"`
			}
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &taskResp))
			require.Equal(t, int64(1), taskResp.Data.Total)
			require.Len(t, taskResp.Data.Items, 1)
			assert.Equal(t, tc.clusterID, taskResp.Data.Items[0].ClusterID)
			assert.Equal(t, tc.wantEnv, taskResp.Data.Items[0].ClusterEnvironment)

			rec = httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/diagnostics/auto-policies?environment="+tc.queryEnv, nil))
			require.Equal(t, http.StatusOK, rec.Code)
			var polResp struct {
				Data InspectionAutoPolicyListData `json:"data"`
			}
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &polResp))
			require.Equal(t, int64(2), polResp.Data.Total)
			for _, item := range polResp.Data.Items {
				if item.ClusterID > 0 {
					assert.Equal(t, tc.clusterID, item.ClusterID)
					assert.Equal(t, tc.wantEnv, item.ClusterEnvironment)
				} else {
					assert.Equal(t, tc.wantEnv, item.Environment)
				}
			}
		})
	}

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/diagnostics/bootstrap?environment=prod&cluster_id=3", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	var conflictBoot struct {
		Data WorkspaceBootstrapData `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &conflictBoot))
	require.Len(t, conflictBoot.Data.ClusterOptions, 1)
	assert.Equal(t, uint(1), conflictBoot.Data.ClusterOptions[0].ClusterID)
	assert.Equal(t, "prod", conflictBoot.Data.ClusterOptions[0].Environment)
}

func TestDiagnosticsEnvironmentFilterEmptyClusterSetReturnsEmpty(t *testing.T) {
	_, handler, _, db := newDiagnosticsEnvTestFixture(t, []*cluster.Cluster{{ID: 1, Name: "c-prod", Environment: "prod"}})
	seedEnvTestData(t, db)
	admin := &auth.User{ID: 1, Username: "admin", IsActive: true, IsAdmin: true}
	router := newDiagnosticsEnvRouter(handler, admin, "en")

	for _, endpoint := range []string{
		"/api/v1/diagnostics/bootstrap?environment=dev",
		"/api/v1/diagnostics/errors/groups?environment=dev",
		"/api/v1/diagnostics/errors/events?environment=dev",
		"/api/v1/diagnostics/inspections?environment=dev",
		"/api/v1/diagnostics/tasks?environment=dev",
		"/api/v1/diagnostics/auto-policies?environment=dev",
	} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, endpoint, nil))
		require.Equal(t, http.StatusOK, rec.Code, "endpoint=%s body=%s", endpoint, rec.Body.String())
		if endpoint == "/api/v1/diagnostics/bootstrap?environment=dev" {
			var bootResp struct {
				Data WorkspaceBootstrapData `json:"data"`
			}
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &bootResp))
			assert.Empty(t, bootResp.Data.ClusterOptions)
			continue
		}
		var listResp struct {
			Data struct {
				Items []json.RawMessage `json:"items"`
				Total int64             `json:"total"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &listResp))
		if endpoint == "/api/v1/diagnostics/auto-policies?environment=dev" {
			assert.Equal(t, int64(1), listResp.Data.Total)
			continue
		}
		assert.Equal(t, int64(0), listResp.Data.Total, "endpoint=%s", endpoint)
		assert.Empty(t, listResp.Data.Items, "endpoint=%s", endpoint)
	}
}

func TestAutoPolicyEnvironmentMatching(t *testing.T) {
	service, _, _, db := newDiagnosticsEnvTestFixture(t, envTestClusters())
	ctx := context.Background()
	entries := []*InspectionAutoPolicy{
		{ClusterID: 1, Environment: "", Name: "p-cluster-1", Enabled: true, Conditions: InspectionConditionItems{{TemplateCode: ConditionCodeScheduled, Enabled: true}}},
		{ClusterID: 2, Environment: "", Name: "p-cluster-2", Enabled: true, Conditions: InspectionConditionItems{{TemplateCode: ConditionCodeScheduled, Enabled: true}}},
		{ClusterID: 0, Environment: "", Name: "p-global", Enabled: true, Conditions: InspectionConditionItems{{TemplateCode: ConditionCodeScheduled, Enabled: true}}},
		{ClusterID: 0, Environment: "prod", Name: "p-prod", Enabled: true, Conditions: InspectionConditionItems{{TemplateCode: ConditionCodeScheduled, Enabled: true}}},
		{ClusterID: 0, Environment: "dev", Name: "p-dev", Enabled: true, Conditions: InspectionConditionItems{{TemplateCode: ConditionCodeScheduled, Enabled: true}}},
		{ClusterID: 0, Environment: "prod", Name: "p-prod-disabled", Enabled: false, Conditions: InspectionConditionItems{{TemplateCode: ConditionCodeScheduled, Enabled: true}}},
	}
	for _, entry := range entries {
		require.NoError(t, db.Create(entry).Error)
	}

	checker := NewAutoPolicyChecker(service.repo, service)
	policyNames := func(clusterID uint) []string {
		policies, err := checker.listEnabledPoliciesForCluster(ctx, clusterID)
		require.NoError(t, err)
		names := make([]string, 0, len(policies))
		for _, p := range policies {
			names = append(names, p.Name)
		}
		return names
	}

	assert.ElementsMatch(t, []string{"p-cluster-1", "p-global", "p-prod"}, policyNames(1))
	assert.ElementsMatch(t, []string{"p-cluster-2", "p-global"}, policyNames(2))
	assert.ElementsMatch(t, []string{"p-global", "p-dev"}, policyNames(3))
	assert.ElementsMatch(t, []string{"p-global"}, policyNames(4))
}

func TestAutoPolicyValidationAndSchemeARBAC(t *testing.T) {
	_, handler, auditRepo, _ := newDiagnosticsEnvTestFixture(t, envTestClusters())
	admin := &auth.User{ID: 1, Username: "admin", IsActive: true, IsAdmin: true}
	member := &auth.User{ID: 2, Username: "member", IsActive: true, IsAdmin: false}
	adminRouter := newDiagnosticsEnvRouter(handler, admin, "en")
	memberRouter := newDiagnosticsEnvRouter(handler, member, "en")

	sendJSON := func(router *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(rec, req)
		return rec
	}

	badEnv := sendJSON(adminRouter, http.MethodPost, "/api/v1/diagnostics/auto-policies",
		`{"cluster_id":0,"environment":"staging","name":"bad","conditions":[{"template_code":"SCHEDULED","enabled":true}]}`)
	assert.Equal(t, http.StatusBadRequest, badEnv.Code)
	assert.Contains(t, badEnv.Body.String(), "Invalid environment")

	conflict := sendJSON(adminRouter, http.MethodPost, "/api/v1/diagnostics/auto-policies",
		`{"cluster_id":3,"environment":"dev","name":"conflict","conditions":[{"template_code":"SCHEDULED","enabled":true}]}`)
	assert.Equal(t, http.StatusBadRequest, conflict.Code)
	assert.Contains(t, conflict.Body.String(), "Cannot specify both cluster_id and environment")

	for _, tc := range []struct {
		name string
		body string
	}{
		{name: "prod_env", body: `{"cluster_id":0,"environment":"prod","name":"p1","conditions":[{"template_code":"SCHEDULED","enabled":true}]}`},
		{name: "global", body: `{"cluster_id":0,"environment":"","name":"p2","conditions":[{"template_code":"SCHEDULED","enabled":true}]}`},
		{name: "prod_cluster", body: `{"cluster_id":1,"name":"p3","conditions":[{"template_code":"SCHEDULED","enabled":true}]}`},
		{name: "unknown_cluster_fail_closed", body: `{"cluster_id":999,"name":"p4","conditions":[{"template_code":"SCHEDULED","enabled":true}]}`},
	} {
		t.Run("member_forbidden_"+tc.name, func(t *testing.T) {
			rec := sendJSON(memberRouter, http.MethodPost, "/api/v1/diagnostics/auto-policies", tc.body)
			assert.Equal(t, http.StatusForbidden, rec.Code, "body=%s", rec.Body.String())
			assert.Contains(t, rec.Body.String(), "Only administrators")
		})
	}

	createDev := sendJSON(memberRouter, http.MethodPost, "/api/v1/diagnostics/auto-policies",
		`{"cluster_id":0,"environment":"dev","name":"dev-policy","conditions":[{"template_code":"SCHEDULED","enabled":true}]}`)
	require.Equal(t, http.StatusCreated, createDev.Code, "body=%s", createDev.Body.String())
	var devResp struct {
		Data InspectionAutoPolicyInfo `json:"data"`
	}
	require.NoError(t, json.Unmarshal(createDev.Body.Bytes(), &devResp))
	assert.Equal(t, "dev", devResp.Data.Environment)

	promoteToProd := sendJSON(memberRouter, http.MethodPut, fmt.Sprintf("/api/v1/diagnostics/auto-policies/%d", devResp.Data.ID),
		`{"environment":"prod"}`)
	assert.Equal(t, http.StatusForbidden, promoteToProd.Code)

	promoteToGlobal := sendJSON(memberRouter, http.MethodPut, fmt.Sprintf("/api/v1/diagnostics/auto-policies/%d", devResp.Data.ID),
		`{"environment":""}`)
	assert.Equal(t, http.StatusForbidden, promoteToGlobal.Code)

	moveToTest := sendJSON(memberRouter, http.MethodPut, fmt.Sprintf("/api/v1/diagnostics/auto-policies/%d", devResp.Data.ID),
		`{"environment":"test"}`)
	require.Equal(t, http.StatusOK, moveToTest.Code, "body=%s", moveToTest.Body.String())

	deleteTest := sendJSON(memberRouter, http.MethodDelete, fmt.Sprintf("/api/v1/diagnostics/auto-policies/%d", devResp.Data.ID), "")
	require.Equal(t, http.StatusOK, deleteTest.Code)

	createProd := sendJSON(adminRouter, http.MethodPost, "/api/v1/diagnostics/auto-policies",
		`{"cluster_id":0,"environment":"prod","name":"admin-prod-policy","conditions":[{"template_code":"SCHEDULED","enabled":true}]}`)
	require.Equal(t, http.StatusCreated, createProd.Code, "body=%s", createProd.Body.String())
	var prodResp struct {
		Data InspectionAutoPolicyInfo `json:"data"`
	}
	require.NoError(t, json.Unmarshal(createProd.Body.Bytes(), &prodResp))

	memberEditProd := sendJSON(memberRouter, http.MethodPut, fmt.Sprintf("/api/v1/diagnostics/auto-policies/%d", prodResp.Data.ID),
		`{"name":"hacked"}`)
	assert.Equal(t, http.StatusForbidden, memberEditProd.Code)

	memberDeleteProd := sendJSON(memberRouter, http.MethodDelete, fmt.Sprintf("/api/v1/diagnostics/auto-policies/%d", prodResp.Data.ID), "")
	assert.Equal(t, http.StatusForbidden, memberDeleteProd.Code)

	createDevCluster := sendJSON(adminRouter, http.MethodPost, "/api/v1/diagnostics/auto-policies",
		`{"cluster_id":3,"name":"dev-cluster-policy","conditions":[{"template_code":"SCHEDULED","enabled":true}]}`)
	require.Equal(t, http.StatusCreated, createDevCluster.Code)
	var devClusterResp struct {
		Data InspectionAutoPolicyInfo `json:"data"`
	}
	require.NoError(t, json.Unmarshal(createDevCluster.Body.Bytes(), &devClusterResp))
	conflictUpdate := sendJSON(adminRouter, http.MethodPut, fmt.Sprintf("/api/v1/diagnostics/auto-policies/%d", devClusterResp.Data.ID),
		`{"environment":"dev"}`)
	assert.Equal(t, http.StatusBadRequest, conflictUpdate.Code)

	adminDeleteProd := sendJSON(adminRouter, http.MethodDelete, fmt.Sprintf("/api/v1/diagnostics/auto-policies/%d", prodResp.Data.ID), "")
	require.Equal(t, http.StatusOK, adminDeleteProd.Code)

	ctx := context.Background()
	for _, action := range []string{
		"diagnostics.auto-policy.create",
		"diagnostics.auto-policy.update",
		"diagnostics.auto-policy.delete",
	} {
		logs, total, err := auditRepo.ListAuditLogs(ctx, &audit.AuditLogFilter{Action: action, IncludeAll: true})
		require.NoError(t, err)
		require.Greater(t, total, int64(0), "action=%s", action)
		_, hasEnv := logs[0].Details["environment"]
		assert.True(t, hasEnv, "action=%s details=%#v", action, logs[0].Details)
	}
}

func TestDiagnosticsAuditRecordsEnvironmentMetadata(t *testing.T) {
	_, handler, auditRepo, _ := newDiagnosticsEnvTestFixture(t, envTestClusters())
	admin := &auth.User{ID: 1, Username: "admin", IsActive: true, IsAdmin: true}
	router := newDiagnosticsEnvRouter(handler, admin, "en")

	sendJSON := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(rec, req)
		return rec
	}

	_ = sendJSON(http.MethodPost, "/api/v1/diagnostics/inspections", `{"cluster_id":1}`)
	_ = sendJSON(http.MethodPost, "/api/v1/diagnostics/tasks", `{"cluster_id":2,"trigger_source":"manual"}`)
	_ = sendJSON(http.MethodPost, "/api/v1/diagnostics/resources/error_context/run", `{"cluster_id":3}`)

	ctx := context.Background()
	expected := map[string]string{
		"diagnostics.inspection.run": "prod",
		"diagnostics.task.create":    "test",
		"diagnostics.resource.run":   "dev",
	}
	for action, wantEnv := range expected {
		logs, total, err := auditRepo.ListAuditLogs(ctx, &audit.AuditLogFilter{Action: action, IncludeAll: true})
		require.NoError(t, err)
		require.Equal(t, int64(1), total, "action=%s", action)
		assert.Equal(t, wantEnv, logs[0].Details["environment"], "action=%s details=%#v", action, logs[0].Details)
	}
}
