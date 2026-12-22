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
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/LeonYoah/stx/internal/apps/audit"
	"github.com/LeonYoah/stx/internal/apps/auth"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestGetTaskTreeLiteOmitsEditorPayload(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service := newTestSyncService(t)
	ctx := context.Background()
	folder, err := service.CreateTask(ctx, &CreateTaskRequest{NodeType: string(TaskNodeTypeFolder), Name: "lite_folder"}, 1)
	if err != nil {
		t.Fatalf("create folder: %v", err)
	}
	if _, err := service.CreateTask(ctx, &CreateTaskRequest{
		ParentID:      &folder.ID,
		NodeType:      string(TaskNodeTypeFile),
		Name:          "lite_job.conf",
		ContentFormat: string(ContentFormatHOCON),
		Content:       "env { parallelism = 100 }",
		Definition:    JSONMap{"custom_variables": map[string]interface{}{"password": "secret"}},
	}, 1); err != nil {
		t.Fatalf("create file: %v", err)
	}

	handler := NewHandler(service)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		auth.SetUserToContext(c, &auth.User{ID: 1, Username: "admin", IsAdmin: true, IsActive: true})
		c.Next()
	})
	router.GET("/api/v1/sync/tree", handler.GetTaskTree)

	liteResp := httptest.NewRecorder()
	router.ServeHTTP(liteResp, httptest.NewRequest(http.MethodGet, "/api/v1/sync/tree?lite=1", nil))
	if liteResp.Code != http.StatusOK {
		t.Fatalf("lite tree returned %d: %s", liteResp.Code, liteResp.Body.String())
	}
	liteBody := liteResp.Body.String()
	if strings.Contains(liteBody, "parallelism = 100") || strings.Contains(liteBody, "custom_variables") {
		t.Fatalf("lite tree leaks editor payload: %s", liteBody)
	}
	if !strings.Contains(liteBody, "lite_job.conf") {
		t.Fatalf("lite tree must keep node metadata: %s", liteBody)
	}

	fullResp := httptest.NewRecorder()
	router.ServeHTTP(fullResp, httptest.NewRequest(http.MethodGet, "/api/v1/sync/tree", nil))
	if fullResp.Code != http.StatusOK {
		t.Fatalf("full tree returned %d: %s", fullResp.Code, fullResp.Body.String())
	}
	if !strings.Contains(fullResp.Body.String(), "parallelism = 100") {
		t.Fatalf("full tree must preserve content compatibility: %s", fullResp.Body.String())
	}
}

func TestGetJobLogsRejectsLegacyLinesQuery(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service := newTestSyncService(t)
	handler := NewHandler(service)
	router := gin.New()
	router.GET("/api/v1/sync/jobs/:id/logs", handler.GetJobLogs)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/sync/jobs/33/logs?lines=400", nil)
	resp := httptest.NewRecorder()
	router.ServeHTTP(resp, req)

	if resp.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", resp.Code)
	}
}

func TestGetJobLogsRejectsLegacyAllQuery(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service := newTestSyncService(t)
	handler := NewHandler(service)
	router := gin.New()
	router.GET("/api/v1/sync/jobs/:id/logs", handler.GetJobLogs)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/sync/jobs/33/logs?all=true", nil)
	resp := httptest.NewRecorder()
	router.ServeHTTP(resp, req)

	if resp.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", resp.Code)
	}
}

func TestCreateAndListTasksDecoratePermissions(t *testing.T) {
	gin.SetMode(gin.TestMode)
	database, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite failed: %v", err)
	}
	if err := database.AutoMigrate(&Task{}, &TaskVersion{}, &JobInstance{}, &JobTable{}, &GlobalVariable{}, &PreviewSession{}, &PreviewTable{}, &PreviewRow{}, &PreviewSchemaEvent{}, &SchedulerConnection{}, &TaskSchedulerBinding{}, &audit.AuditLog{}); err != nil {
		t.Fatalf("migrate test models failed: %v", err)
	}
	service := NewService(NewRepository(database))
	handler := NewHandler(service)
	owner := &auth.User{ID: 1, Username: "owner", IsActive: true}
	router := gin.New()
	router.Use(func(c *gin.Context) {
		auth.SetUserToContext(c, owner)
		c.Next()
	})
	router.POST("/api/v1/sync/tasks", handler.CreateTask)
	router.GET("/api/v1/sync/tasks", handler.ListTasks)

	createResp := httptest.NewRecorder()
	createReq := httptest.NewRequest(http.MethodPost, "/api/v1/sync/tasks", bytes.NewBufferString(`{"name":"perm-folder","node_type":"folder","content_format":"hocon"}`))
	createReq.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(createResp, createReq)
	if createResp.Code != http.StatusOK {
		t.Fatalf("create returned %d: %s", createResp.Code, createResp.Body.String())
	}
	var created TaskResponse
	if err := json.Unmarshal(createResp.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode create: %v", err)
	}
	if created.Data == nil || !created.Data.CanEdit || !created.Data.IsOwner {
		t.Fatalf("create must decorate owner permissions, got %+v", created.Data)
	}

	listResp := httptest.NewRecorder()
	router.ServeHTTP(listResp, httptest.NewRequest(http.MethodGet, "/api/v1/sync/tasks", nil))
	if listResp.Code != http.StatusOK {
		t.Fatalf("list returned %d: %s", listResp.Code, listResp.Body.String())
	}
	var listed TaskListResponse
	if err := json.Unmarshal(listResp.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if listed.Data == nil || len(listed.Data.Items) == 0 || !listed.Data.Items[0].CanEdit {
		t.Fatalf("list must decorate can_edit, got %+v", listed.Data)
	}
}

func TestTaskPermissionHandlersKeepContentAndPermissionChangesSeparate(t *testing.T) {
	gin.SetMode(gin.TestMode)
	database, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite failed: %v", err)
	}
	if err := database.AutoMigrate(&Task{}, &TaskVersion{}, &JobInstance{}, &JobTable{}, &GlobalVariable{}, &PreviewSession{}, &PreviewTable{}, &PreviewRow{}, &PreviewSchemaEvent{}, &SchedulerConnection{}, &TaskSchedulerBinding{}, &audit.AuditLog{}); err != nil {
		t.Fatalf("migrate test models failed: %v", err)
	}

	service := NewService(NewRepository(database))
	auditRepo := audit.NewRepository(database)
	handler := NewHandler(service)
	handler.SetAuditRepository(auditRepo)

	folder, err := service.CreateTask(context.Background(), &CreateTaskRequest{
		NodeType: string(TaskNodeTypeFolder),
		Name:     "handler_permissions",
	}, 1)
	if err != nil {
		t.Fatalf("create folder failed: %v", err)
	}
	task, err := service.CreateTask(context.Background(), &CreateTaskRequest{
		ParentID:      &folder.ID,
		NodeType:      string(TaskNodeTypeFile),
		Name:          "handler_permissions.env",
		Mode:          string(TaskModeBatch),
		ContentFormat: string(ContentFormatHOCON),
		Content:       "env { parallelism = 1 }",
		Definition:    JSONMap{"is_public": true},
	}, 1)
	if err != nil {
		t.Fatalf("create task failed: %v", err)
	}

	owner := &auth.User{ID: 1, Username: "owner", IsActive: true}
	regular := &auth.User{ID: 4, Username: "regular", IsActive: true}
	currentUser := owner
	router := gin.New()
	router.Use(func(c *gin.Context) {
		auth.SetUserToContext(c, currentUser)
		c.Next()
	})
	router.GET("/api/v1/sync/tasks/:id/permissions", handler.GetTaskPermissions)
	router.PUT("/api/v1/sync/tasks/:id/permissions", handler.UpdateTaskPermissions)

	getResponse := httptest.NewRecorder()
	router.ServeHTTP(getResponse, httptest.NewRequest(http.MethodGet, "/api/v1/sync/tasks/"+strconv.Itoa(int(task.ID))+"/permissions", nil))
	if getResponse.Code != http.StatusOK {
		t.Fatalf("get permissions returned %d: %s", getResponse.Code, getResponse.Body.String())
	}
	var permissionsResponse TaskPermissionsResponse
	if err := json.Unmarshal(getResponse.Body.Bytes(), &permissionsResponse); err != nil {
		t.Fatalf("decode permissions response failed: %v", err)
	}
	if permissionsResponse.Data == nil || !permissionsResponse.Data.IsOwner || !permissionsResponse.Data.CanManage || !permissionsResponse.Data.IsPublic {
		t.Fatalf("unexpected owner permissions: %+v", permissionsResponse.Data)
	}

	currentUser = regular
	deniedResponse := httptest.NewRecorder()
	deniedRequest := httptest.NewRequest(http.MethodPut, "/api/v1/sync/tasks/"+strconv.Itoa(int(task.ID))+"/permissions", bytes.NewBufferString(`{"is_public":false}`))
	deniedRequest.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(deniedResponse, deniedRequest)
	if deniedResponse.Code != http.StatusForbidden {
		t.Fatalf("regular user update returned %d: %s", deniedResponse.Code, deniedResponse.Body.String())
	}

	currentUser = owner
	updateResponse := httptest.NewRecorder()
	updateRequest := httptest.NewRequest(http.MethodPut, "/api/v1/sync/tasks/"+strconv.Itoa(int(task.ID))+"/permissions", bytes.NewBufferString(`{"is_public":false,"collaborator_ids":[4]}`))
	updateRequest.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(updateResponse, updateRequest)
	if updateResponse.Code != http.StatusOK {
		t.Fatalf("owner update returned %d: %s", updateResponse.Code, updateResponse.Body.String())
	}

	storedTask, err := service.GetTask(context.Background(), task.ID)
	if err != nil {
		t.Fatalf("reload task failed: %v", err)
	}
	if storedTask.Content != "env { parallelism = 1 }" {
		t.Fatalf("permission update changed task content: %q", storedTask.Content)
	}

	logs, total, err := auditRepo.ListAuditLogs(context.Background(), &audit.AuditLogFilter{
		ResourceType: "sync_task_permissions",
		ResourceID:   strconv.Itoa(int(task.ID)),
		IncludeAll:   true,
		Page:         1,
		PageSize:     10,
	})
	if err != nil {
		t.Fatalf("list permission audit logs failed: %v", err)
	}
	if total != 1 || len(logs) != 1 || logs[0].Details["operation_id"] != "sync.task.permissions.update" {
		t.Fatalf("permission audit record is incomplete: total=%d logs=%+v", total, logs)
	}
	if _, ok := logs[0].Details["before"]; !ok {
		t.Fatalf("permission audit record is missing before state: %+v", logs[0].Details)
	}
	if _, ok := logs[0].Details["after"]; !ok {
		t.Fatalf("permission audit record is missing after state: %+v", logs[0].Details)
	}
}

// TestUpdateTaskPermissionsRejectsInvalidAccessLevel 验证权限接口对非法 access_level 返回 400。
// TestUpdateTaskPermissionsRejectsInvalidAccessLevel verifies the permissions endpoint maps invalid
// access_level values to HTTP 400.
func TestUpdateTaskPermissionsRejectsInvalidAccessLevel(t *testing.T) {
	gin.SetMode(gin.TestMode)
	database, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite failed: %v", err)
	}
	if err := database.AutoMigrate(&Task{}, &TaskVersion{}, &JobInstance{}, &JobTable{}, &GlobalVariable{}, &PreviewSession{}, &PreviewTable{}, &PreviewRow{}, &PreviewSchemaEvent{}, &SchedulerConnection{}, &TaskSchedulerBinding{}, &audit.AuditLog{}); err != nil {
		t.Fatalf("migrate test models failed: %v", err)
	}
	service := NewService(NewRepository(database))
	handler := NewHandler(service)

	folder, err := service.CreateTask(context.Background(), &CreateTaskRequest{
		NodeType: string(TaskNodeTypeFolder),
		Name:     "access_level_root",
	}, 1)
	if err != nil {
		t.Fatalf("create folder failed: %v", err)
	}
	task, err := service.CreateTask(context.Background(), &CreateTaskRequest{
		ParentID:      &folder.ID,
		NodeType:      string(TaskNodeTypeFile),
		Name:          "access_level_bad.env",
		Mode:          string(TaskModeBatch),
		ContentFormat: string(ContentFormatHOCON),
		Content:       "env { parallelism = 1 }",
		Definition:    JSONMap{"is_public": true},
	}, 1)
	if err != nil {
		t.Fatalf("create task failed: %v", err)
	}

	owner := &auth.User{ID: 1, Username: "owner", IsActive: true}
	router := gin.New()
	router.Use(func(c *gin.Context) {
		auth.SetUserToContext(c, owner)
		c.Next()
	})
	router.PUT("/api/v1/sync/tasks/:id/permissions", handler.UpdateTaskPermissions)

	for _, body := range []string{
		`{"access_level":"open"}`,
		`{"access_level":"private","is_public":true}`,
	} {
		resp := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPut, "/api/v1/sync/tasks/"+strconv.Itoa(int(task.ID))+"/permissions", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(resp, req)
		if resp.Code != http.StatusBadRequest {
			t.Fatalf("body %s expected 400, got %d: %s", body, resp.Code, resp.Body.String())
		}
	}
}

func TestPreviewTaskUsesGatewayWhenDefinitionOmitsSink(t *testing.T) {
	withEventConfig(t, "preview-secret", "")
	t.Setenv("STX_EXTERNAL_URL", "")
	service := newTestSyncService(t)
	tool := &capturePreviewConfigToolClient{stubConfigToolClient: &stubConfigToolClient{}}
	service.SetConfigToolClient(tool)
	service.SetConfigToolResolver(&stubConfigToolResolver{endpoint: "http://127.0.0.1:18080"})
	service.SetRuntimeResolver(&staticRuntimeResolver{endpoint: &EngineEndpoint{BaseURL: "http://127.0.0.1:31398"}})
	service.SetEngineClient(&capturePreviewEngineClient{})
	folder, err := service.CreateTask(t.Context(), &CreateTaskRequest{NodeType: "folder", Name: "preview"}, 1)
	if err != nil {
		t.Fatal(err)
	}
	handler := NewHandler(service)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		auth.SetUserToContext(c, &auth.User{ID: 1, Username: "admin", IsAdmin: true, IsActive: true})
		c.Next()
	})
	router.POST("/api/v1/sync/tasks", handler.CreateTask)
	router.POST("/api/v1/sync/tasks/:id/preview", handler.PreviewTask)
	body := fmt.Sprintf(`{"parent_id":%d,"node_type":"file","name":"sample","cluster_id":4,"content":"env {} source { FakeSource {} } sink { Console {} }"}`, folder.ID)
	created := httptest.NewRecorder()
	router.ServeHTTP(created, httptest.NewRequest(http.MethodPost, "/api/v1/sync/tasks", strings.NewReader(body)))
	var result TaskResponse
	if err := json.Unmarshal(created.Body.Bytes(), &result); err != nil || created.Code != http.StatusOK || result.Data == nil {
		t.Fatalf("create task: %d %s", created.Code, created.Body.String())
	}
	req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/v1/sync/tasks/%d/preview", result.Data.ID), strings.NewReader(`{"requestBaseURL":"https://ignored.example","row_limit":12}`))
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("X-Forwarded-Host", "gateway.example:8443")
	req.Header.Set("X-Forwarded-Prefix", "/platform/stx/")
	res := httptest.NewRecorder()
	router.ServeHTTP(res, req)
	if res.Code != http.StatusOK || tool.lastPreviewReq == nil {
		t.Fatalf("preview: %d %s", res.Code, res.Body.String())
	}
	sink := tool.lastPreviewReq.HttpSink
	url, _ := sink["url"].(string)
	if !strings.HasPrefix(url, "https://gateway.example:8443/platform/stx/api/v1/sync/preview/collect?") || !strings.Contains(url, "row_limit=12") || sink["array_mode"] != false {
		t.Fatalf("unexpected sink URL or array_mode: %q %v", url, sink["array_mode"])
	}
	saved, err := service.GetTask(t.Context(), result.Data.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := saved.Definition["preview_http_sink"]; ok {
		t.Fatal("runtime sink persisted to task")
	}
}
