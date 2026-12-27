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

package sync

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/LeonYoah/stx/internal/apps/audit"
	"github.com/LeonYoah/stx/internal/apps/auth"
	clusterapp "github.com/LeonYoah/stx/internal/apps/cluster"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func strPtr(v string) *string { return &v }

func newSchedulerHandlerRouter(h *Handler, actor *auth.User) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		if actor != nil {
			c.Set(auth.ContextKeyUser, actor)
			c.Set("user_id", actor.ID)
			c.Set("username", actor.Username)
		}
		c.Next()
	})
	g := r.Group("/api/v1/sync/scheduler-connections")
	g.GET("", h.ListSchedulerConnections)
	g.POST("", h.CreateSchedulerConnection)
	g.POST("/test", h.TestSchedulerConnection)
	g.PUT("/:id", h.UpdateSchedulerConnection)
	g.DELETE("/:id", h.DeleteSchedulerConnection)
	g.GET("/:id/tenants", h.ListDolphinTenants)
	r.POST("/api/v1/sync/tasks/:id/dolphin/push", h.PushDolphin)
	return r
}

func doReq(r *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func TestSchedulerConnectionEnvironmentFilterRBACAndAudit(t *testing.T) {
	fixture := newAuditAttributionFixture(t)
	db := fixture.db
	h := fixture.handler

	adminUser := &auth.User{ID: 1, Username: "admin", IsAdmin: true}
	normalUser := &auth.User{ID: 2, Username: "alice", IsAdmin: false}
	adminRouter := newSchedulerHandlerRouter(h, adminUser)
	userRouter := newSchedulerHandlerRouter(h, normalUser)

	rec := doReq(adminRouter, http.MethodPost, "/api/v1/sync/scheduler-connections",
		`{"name":"ds-staging","base_url":"http://ds.local","token":"secret-tok-1","environment":"staging"}`)
	require.Equal(t, http.StatusBadRequest, rec.Code)

	for _, env := range []string{"dev", "test"} {
		rec = doReq(userRouter, http.MethodPost, "/api/v1/sync/scheduler-connections",
			fmt.Sprintf(`{"name":"ds-user-%s","base_url":"http://ds-%s.local","token":"secret-tok","environment":"%s"}`, env, env, env))
		require.Equal(t, http.StatusOK, rec.Code, "env=%s body=%s", env, rec.Body.String())
		var created SchedulerConnectionResponse
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &created))
		require.Equal(t, env, created.Data.Environment)
		rec = doReq(userRouter, http.MethodDelete, fmt.Sprintf("/api/v1/sync/scheduler-connections/%d", created.Data.ID), "")
		require.Equal(t, http.StatusOK, rec.Code, "env=%s", env)
	}
	rec = doReq(userRouter, http.MethodPost, "/api/v1/sync/scheduler-connections",
		`{"name":"ds-prod-blocked","base_url":"http://ds.local","token":"secret-tok","environment":"prod"}`)
	require.Equal(t, http.StatusForbidden, rec.Code)

	rec = doReq(userRouter, http.MethodPost, "/api/v1/sync/scheduler-connections",
		`{"name":"ds-unset","base_url":"http://ds-unset.local","token":"unset-raw-secret"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var unsetResp SchedulerConnectionResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &unsetResp))
	require.NotNil(t, unsetResp.Data)
	require.Equal(t, "dev", unsetResp.Data.Environment)
	require.True(t, unsetResp.Data.TokenSet)

	rec = doReq(adminRouter, http.MethodPost, "/api/v1/sync/scheduler-connections",
		`{"name":"ds-dev","base_url":"http://ds-dev.local","token":"dev-raw-secret","environment":"development"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var devResp SchedulerConnectionResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &devResp))
	require.Equal(t, "dev", devResp.Data.Environment)

	rec = doReq(adminRouter, http.MethodPost, "/api/v1/sync/scheduler-connections",
		`{"name":"ds-prod","base_url":"http://ds-prod.local","token":"prod-raw-secret","environment":"production"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var prodResp SchedulerConnectionResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &prodResp))
	require.Equal(t, "prod", prodResp.Data.Environment)

	listByQuery := func(q string) (int, []*SchedulerConnection) {
		r := doReq(userRouter, http.MethodGet, "/api/v1/sync/scheduler-connections"+q, "")
		if r.Code != http.StatusOK {
			return r.Code, nil
		}
		var resp SchedulerConnectionListResponse
		require.NoError(t, json.Unmarshal(r.Body.Bytes(), &resp))
		return r.Code, resp.Data.Items
	}
	code, all := listByQuery("")
	require.Equal(t, http.StatusOK, code)
	require.Len(t, all, 3)

	code, unsetOnly := listByQuery("?environment=")
	require.Equal(t, http.StatusOK, code)
	require.Empty(t, unsetOnly)

	code, devOnly := listByQuery("?environment=dev")
	require.Equal(t, http.StatusOK, code)
	require.Len(t, devOnly, 2)

	code, prodOnly := listByQuery("?environment=prod")
	require.Equal(t, http.StatusOK, code)
	require.Len(t, prodOnly, 1)
	require.Equal(t, "ds-prod", prodOnly[0].Name)

	code, _ = listByQuery("?environment=staging")
	require.Equal(t, http.StatusBadRequest, code)

	rec = doReq(userRouter, http.MethodPut, fmt.Sprintf("/api/v1/sync/scheduler-connections/%d", devResp.Data.ID),
		`{"name":"ds-dev-renamed","base_url":"http://ds-dev2.local"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var devUpdated SchedulerConnectionResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &devUpdated))
	require.Equal(t, "dev", devUpdated.Data.Environment)

	rec = doReq(userRouter, http.MethodPut, fmt.Sprintf("/api/v1/sync/scheduler-connections/%d", devResp.Data.ID),
		`{"name":"ds-dev-renamed","base_url":"http://ds-dev2.local","environment":"test"}`)
	require.Equal(t, http.StatusForbidden, rec.Code)

	rec = doReq(userRouter, http.MethodPut, fmt.Sprintf("/api/v1/sync/scheduler-connections/%d", devResp.Data.ID),
		`{"name":"ds-dev-renamed","base_url":"http://ds-dev2.local","environment":""}`)
	require.Equal(t, http.StatusForbidden, rec.Code)

	rec = doReq(adminRouter, http.MethodPut, fmt.Sprintf("/api/v1/sync/scheduler-connections/%d", devResp.Data.ID),
		`{"name":"ds-dev-renamed","base_url":"http://ds-dev2.local","token":"updated-raw-secret","environment":"prod"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	rec = doReq(adminRouter, http.MethodPut, fmt.Sprintf("/api/v1/sync/scheduler-connections/%d", devResp.Data.ID),
		`{"name":"ds-dev-renamed","base_url":"http://ds-dev2.local","environment":""}`)
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())

	rec = doReq(userRouter, http.MethodDelete, fmt.Sprintf("/api/v1/sync/scheduler-connections/%d", prodResp.Data.ID), "")
	require.Equal(t, http.StatusForbidden, rec.Code)

	rec = doReq(userRouter, http.MethodPut, fmt.Sprintf("/api/v1/sync/scheduler-connections/%d", prodResp.Data.ID),
		`{"name":"ds-prod-hijack"}`)
	require.Equal(t, http.StatusForbidden, rec.Code)

	rec = doReq(adminRouter, http.MethodPut, fmt.Sprintf("/api/v1/sync/scheduler-connections/%d", prodResp.Data.ID),
		`{"name":"ds-prod-admin-ok"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	rec = doReq(adminRouter, http.MethodDelete, fmt.Sprintf("/api/v1/sync/scheduler-connections/%d", prodResp.Data.ID), "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	rec = doReq(userRouter, http.MethodDelete, fmt.Sprintf("/api/v1/sync/scheduler-connections/%d", unsetResp.Data.ID), "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var logs []audit.AuditLog
	require.NoError(t, db.Where("resource_type = ?", "sync_scheduler_connection").Order("id ASC").Find(&logs).Error)
	require.Len(t, logs, 12)
	rawLogs, err := json.Marshal(logs)
	require.NoError(t, err)
	for _, secret := range []string{"unset-raw-secret", "dev-raw-secret", "prod-raw-secret", "updated-raw-secret"} {
		require.NotContains(t, string(rawLogs), secret)
	}
	expected := []struct {
		action string
		opID   string
		risk   string
		env    string
	}{
		{"create", "sync.scheduler_connection.create", "R1", "dev"},
		{"delete", "sync.scheduler_connection.delete", "R1", "dev"},
		{"create", "sync.scheduler_connection.create", "R1", "test"},
		{"delete", "sync.scheduler_connection.delete", "R1", "test"},
		{"create", "sync.scheduler_connection.create", "R1", "dev"},
		{"create", "sync.scheduler_connection.create", "R1", "dev"},
		{"create", "sync.scheduler_connection.create", "R2", "prod"},
		{"update", "sync.scheduler_connection.update", "R1", "dev"},
		{"update", "sync.scheduler_connection.update", "R2", "prod"},
		{"update", "sync.scheduler_connection.update", "R2", "prod"},
		{"delete", "sync.scheduler_connection.delete", "R2", "prod"},
		{"delete", "sync.scheduler_connection.delete", "R1", "dev"},
	}
	for i, want := range expected {
		require.Equal(t, want.action, logs[i].Action, "log[%d]", i)
		require.Equal(t, want.opID, logs[i].Details["operation_id"], "log[%d]", i)
		require.Equal(t, want.risk, logs[i].Details["risk_level"], "log[%d]", i)
		require.Equal(t, want.env, logs[i].Details["environment"], "log[%d]", i)
	}
}

func TestPushDolphinProductionPublishGuardAndEnvironmentMismatch(t *testing.T) {
	ctx := context.Background()
	server, _ := newDolphinFakeServer(t, dolphinFakeProcess)
	service := newTestSyncService(t)
	service.SetDolphinHTTPClient(server.Client())
	service.SetApplicationClusterProvider(&multiClusterProvider{
		clusters: map[uint]*clusterapp.Cluster{
			1: {ID: 1, Name: "prod-cluster", Environment: "prod"},
			2: {ID: 2, Name: "test-cluster", Environment: "test"},
		},
	})

	admin := executionapp.Actor{UserID: 1, IsAdmin: true}
	prodConn, err := service.CreateSchedulerConnectionForActor(ctx, admin, &SchedulerConnectionRequest{
		Name: "ds-prod", BaseURL: server.URL, Token: "tok-prod", APIStyle: SchedulerAPIStyleProcess, Environment: strPtr("prod"),
	})
	require.NoError(t, err)
	testConn, err := service.CreateSchedulerConnectionForActor(ctx, admin, &SchedulerConnectionRequest{
		Name: "ds-test", BaseURL: server.URL, Token: "tok-test", APIStyle: SchedulerAPIStyleProcess, Environment: strPtr("test"),
	})
	require.NoError(t, err)
	unsetConn, err := service.CreateSchedulerConnectionForActor(ctx, admin, &SchedulerConnectionRequest{
		Name: "ds-unset", BaseURL: server.URL, Token: "tok-unset", APIStyle: SchedulerAPIStyleProcess,
	})
	require.NoError(t, err)

	folder, err := service.CreateTask(ctx, &CreateTaskRequest{NodeType: string(TaskNodeTypeFolder), Name: "root", ContentFormat: string(ContentFormatHOCON)}, 1)
	require.NoError(t, err)
	task, err := service.CreateTask(ctx, &CreateTaskRequest{
		ParentID: uintPtr(folder.ID), NodeType: string(TaskNodeTypeFile), Name: "prod_orders", ClusterID: 1, Mode: string(TaskModeBatch), ContentFormat: string(ContentFormatHOCON), Content: "env { parallelism = 1 }",
	}, 1)
	require.NoError(t, err)
	task, _, err = service.PublishTask(ctx, task.ID, "v1", 1)
	require.NoError(t, err)

	task.Content = "env { parallelism = 4 }"
	require.NoError(t, service.repo.UpdateTask(ctx, task))
	_, err = service.PushDolphin(ctx, admin, task.ID, &DolphinPushRequest{
		Mode: "new", ConnectionID: prodConn.ID, ProjectCode: 7, WorkflowName: "orders", DryRun: true,
	})
	require.ErrorIs(t, err, ErrProductionPublishRequired)

	h := NewHandler(service)
	router := newSchedulerHandlerRouter(h, &auth.User{ID: 1, Username: "admin", IsAdmin: true})
	rec := doReq(router, http.MethodPost, fmt.Sprintf("/api/v1/sync/tasks/%d/dolphin/push", task.ID),
		fmt.Sprintf(`{"mode":"new","connection_id":%d,"project_code":7,"workflow_name":"orders","dry_run":true}`, prodConn.ID))
	require.Equal(t, http.StatusConflict, rec.Code)
	var errResp DolphinPushResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &errResp))
	require.Equal(t, "PRODUCTION_PUBLISH_REQUIRED", errResp.ErrorCode)

	task, _, err = service.PublishTask(ctx, task.ID, "v2", 1)
	require.NoError(t, err)
	task.Status = TaskStatusDraft
	require.NoError(t, service.repo.UpdateTask(ctx, task))
	_, err = service.PushDolphin(ctx, admin, task.ID, &DolphinPushRequest{
		Mode: "new", ConnectionID: prodConn.ID, ProjectCode: 7, WorkflowName: "orders", DryRun: true,
	})
	require.ErrorIs(t, err, ErrProductionPublishRequired)

	task.Status = TaskStatusPublished
	require.NoError(t, service.repo.UpdateTask(ctx, task))

	mismatchRes, err := service.PushDolphin(ctx, admin, task.ID, &DolphinPushRequest{
		Mode: "new", ConnectionID: testConn.ID, ProjectCode: 7, WorkflowName: "orders", DryRun: true,
	})
	require.NoError(t, err)
	require.True(t, mismatchRes.EnvironmentMismatch)
	require.Equal(t, "prod", mismatchRes.TaskEnvironment)
	require.Equal(t, "test", mismatchRes.ConnectionEnvironment)
	require.NotEmpty(t, mismatchRes.Warning)

	matchRes, err := service.PushDolphin(ctx, admin, task.ID, &DolphinPushRequest{
		Mode: "new", ConnectionID: prodConn.ID, ProjectCode: 7, WorkflowName: "orders", DryRun: true,
	})
	require.NoError(t, err)
	require.False(t, matchRes.EnvironmentMismatch)
	require.Equal(t, "prod", matchRes.TaskEnvironment)
	require.Equal(t, "prod", matchRes.ConnectionEnvironment)
	require.Empty(t, matchRes.Warning)

	unsetRes, err := service.PushDolphin(ctx, admin, task.ID, &DolphinPushRequest{
		Mode: "new", ConnectionID: unsetConn.ID, ProjectCode: 7, WorkflowName: "orders", DryRun: true,
	})
	require.NoError(t, err)
	require.True(t, unsetRes.EnvironmentMismatch)
	require.Equal(t, "prod", unsetRes.TaskEnvironment)
	require.Equal(t, "dev", unsetRes.ConnectionEnvironment)
	require.NotEmpty(t, unsetRes.Warning)
}

func TestDolphinTenantsHandlerAndDuplicateWorkflowConflict409(t *testing.T) {
	ctx := context.Background()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch {
		case strings.HasSuffix(request.URL.Path, "/tenants/list"):
			writeDolphinOK(writer, []map[string]any{
				{"id": 1, "tenantCode": "default", "description": "default tenant"},
				{"id": 2, "tenantCode": "biz_team", "description": "business tenant"},
			})
		case strings.Contains(request.URL.Path, "gen-task-codes"):
			writeDolphinOK(writer, []int64{88001})
		case request.Method == http.MethodPost && strings.HasSuffix(request.URL.Path, "/process-definition"):
			writer.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"code": 10114,
				"msg":  "process definition name dup-wf already exists",
				"data": nil,
			})
		default:
			writeDolphinOK(writer, map[string]any{})
		}
	}))
	defer server.Close()

	service := newTestSyncService(t)
	service.SetDolphinHTTPClient(server.Client())
	admin := executionapp.Actor{UserID: 1, IsAdmin: true}
	conn, err := service.CreateSchedulerConnectionForActor(ctx, admin, &SchedulerConnectionRequest{
		Name: "ds-319", BaseURL: server.URL, Token: "tok-319", APIStyle: SchedulerAPIStyleProcess,
	})
	require.NoError(t, err)

	folder, err := service.CreateTask(ctx, &CreateTaskRequest{NodeType: string(TaskNodeTypeFolder), Name: "root", ContentFormat: string(ContentFormatHOCON)}, 1)
	require.NoError(t, err)
	task, err := service.CreateTask(ctx, &CreateTaskRequest{
		ParentID: uintPtr(folder.ID), NodeType: string(TaskNodeTypeFile), Name: "dup-wf", Mode: string(TaskModeBatch), ContentFormat: string(ContentFormatHOCON), Content: "env {}",
	}, 1)
	require.NoError(t, err)
	task, _, err = service.PublishTask(ctx, task.ID, "v1", 1)
	require.NoError(t, err)

	h := NewHandler(service)
	router := newSchedulerHandlerRouter(h, &auth.User{ID: 1, Username: "admin", IsAdmin: true})

	tenantsRec := doReq(router, http.MethodGet, fmt.Sprintf("/api/v1/sync/scheduler-connections/%d/tenants", conn.ID), "")
	require.Equal(t, http.StatusOK, tenantsRec.Code, tenantsRec.Body.String())
	var tenantsResp DolphinTenantListResponse
	require.NoError(t, json.Unmarshal(tenantsRec.Body.Bytes(), &tenantsResp))
	require.Len(t, tenantsResp.Data, 2)
	require.Equal(t, "default", tenantsResp.Data[0].TenantCode)
	require.Equal(t, "biz_team", tenantsResp.Data[1].TenantCode)

	dupRec := doReq(router, http.MethodPost, fmt.Sprintf("/api/v1/sync/tasks/%d/dolphin/push", task.ID),
		fmt.Sprintf(`{"mode":"new","connection_id":%d,"project_code":7,"workflow_name":"dup-wf"}`, conn.ID))
	require.Equal(t, http.StatusConflict, dupRec.Code, dupRec.Body.String())
	var dupResp DolphinPushResponse
	require.NoError(t, json.Unmarshal(dupRec.Body.Bytes(), &dupResp))
	require.Contains(t, dupResp.ErrorMsg, "already exists")
}

func TestSchedulerConnectionTestEndpoint(t *testing.T) {
	ctx := context.Background()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Header.Get("token") != "valid-ds-token" {
			writer.WriteHeader(http.StatusUnauthorized)
			_, _ = writer.Write([]byte("unauthorized"))
			return
		}
		switch {
		case strings.HasSuffix(request.URL.Path, "/projects"):
			writeDolphinOK(writer, map[string]any{"totalList": []any{
				map[string]any{"code": 1001, "name": "proj-a"},
				map[string]any{"code": 1002, "name": "proj-b"},
			}})
		case strings.HasSuffix(request.URL.Path, "/tenants/list"):
			writeDolphinOK(writer, []map[string]any{
				{"id": 1, "tenantCode": "default", "description": "default"},
				{"id": 2, "tenantCode": "biz_team", "description": "biz"},
			})
		case strings.Contains(request.URL.Path, "workflow-definition"):
			writeDolphinHTMLFallback(writer)
		case strings.Contains(request.URL.Path, "process-definition"):
			writeDolphinOK(writer, map[string]any{"totalList": []any{}})
		default:
			writeDolphinOK(writer, map[string]any{})
		}
	}))
	defer server.Close()

	service := newTestSyncService(t)
	service.SetDolphinHTTPClient(server.Client())
	admin := executionapp.Actor{UserID: 1, IsAdmin: true}
	savedConn, err := service.CreateSchedulerConnectionForActor(ctx, admin, &SchedulerConnectionRequest{
		Name: "ds-dev", BaseURL: server.URL, Token: "valid-ds-token", Environment: strPtr("dev"),
	})
	require.NoError(t, err)
	prodConn, err := service.CreateSchedulerConnectionForActor(ctx, admin, &SchedulerConnectionRequest{
		Name: "ds-prod", BaseURL: server.URL, Token: "valid-ds-token", Environment: strPtr("prod"),
	})
	require.NoError(t, err)

	h := NewHandler(service)
	adminRouter := newSchedulerHandlerRouter(h, &auth.User{ID: 1, Username: "admin", IsAdmin: true})
	userRouter := newSchedulerHandlerRouter(h, &auth.User{ID: 2, Username: "alice", IsAdmin: false})

	okRec := doReq(adminRouter, http.MethodPost, "/api/v1/sync/scheduler-connections/test",
		fmt.Sprintf(`{"base_url":%q,"token":"valid-ds-token"}`, server.URL))
	require.Equal(t, http.StatusOK, okRec.Code, okRec.Body.String())
	var okResp TestSchedulerConnectionResponse
	require.NoError(t, json.Unmarshal(okRec.Body.Bytes(), &okResp))
	require.NotNil(t, okResp.Data)
	require.True(t, okResp.Data.OK)
	require.Equal(t, 2, okResp.Data.ProjectCount)
	require.Equal(t, 2, okResp.Data.TenantCount)
	require.Equal(t, SchedulerAPIStyleProcess, okResp.Data.APIStyle)
	require.GreaterOrEqual(t, okResp.Data.LatencyMS, int64(0))
	require.NotContains(t, okRec.Body.String(), "valid-ds-token")

	badTokenRec := doReq(adminRouter, http.MethodPost, "/api/v1/sync/scheduler-connections/test",
		fmt.Sprintf(`{"base_url":%q,"token":"wrong-token"}`, server.URL))
	require.Equal(t, http.StatusOK, badTokenRec.Code, badTokenRec.Body.String())
	var badTokenResp TestSchedulerConnectionResponse
	require.NoError(t, json.Unmarshal(badTokenRec.Body.Bytes(), &badTokenResp))
	require.NotNil(t, badTokenResp.Data)
	require.False(t, badTokenResp.Data.OK)
	require.Contains(t, badTokenResp.Data.Message, "401")

	reuseRec := doReq(userRouter, http.MethodPost, "/api/v1/sync/scheduler-connections/test",
		fmt.Sprintf(`{"connection_id":%d,"base_url":%q,"token":""}`, savedConn.ID, server.URL))
	require.Equal(t, http.StatusOK, reuseRec.Code, reuseRec.Body.String())
	var reuseResp TestSchedulerConnectionResponse
	require.NoError(t, json.Unmarshal(reuseRec.Body.Bytes(), &reuseResp))
	require.NotNil(t, reuseResp.Data)
	require.True(t, reuseResp.Data.OK)
	require.Equal(t, 2, reuseResp.Data.ProjectCount)
	require.Equal(t, 2, reuseResp.Data.TenantCount)

	prodDeniedRec := doReq(userRouter, http.MethodPost, "/api/v1/sync/scheduler-connections/test",
		fmt.Sprintf(`{"connection_id":%d,"base_url":%q,"token":""}`, prodConn.ID, server.URL))
	require.Equal(t, http.StatusForbidden, prodDeniedRec.Code, prodDeniedRec.Body.String())

	badURLRec := doReq(adminRouter, http.MethodPost, "/api/v1/sync/scheduler-connections/test",
		`{"base_url":"not-a-valid-url","token":"valid-ds-token"}`)
	require.Equal(t, http.StatusBadRequest, badURLRec.Code, badURLRec.Body.String())
}
