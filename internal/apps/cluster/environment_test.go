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

package cluster

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/LeonYoah/stx/internal/apps/audit"
	"github.com/LeonYoah/stx/internal/apps/auth"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/pkg/environment"
	"github.com/LeonYoah/stx/internal/pkg/infra"
)

func TestClusterEnvironmentLifecycle(t *testing.T) {
	db, cleanup := setupServiceTestDB(t)
	defer cleanup()
	svc := NewService(NewRepository(db), NewMockHostProvider(), nil)
	ctx := context.Background()
	req := &CreateClusterRequest{Name: "env-lifecycle", DeploymentMode: DeploymentModeHybrid, Version: "2.3.13", Environment: "staging", Config: ClusterConfig{"env": "prod"}}
	_, err := svc.Create(ctx, req)
	require.ErrorIs(t, err, environment.ErrInvalid)
	req.Environment = " PrD "
	target, err := svc.Create(ctx, req)
	require.NoError(t, err)
	require.Equal(t, "prod", target.Environment)
	for _, name := range []string{"production", "开发", "测试"} {
		want, err := environment.ParseRequired(name)
		require.NoError(t, err)
		_, err = svc.Update(ctx, target.ID, &UpdateClusterRequest{Environment: &name})
		require.NoError(t, err)
		_, err = svc.Update(ctx, target.ID, &UpdateClusterRequest{})
		require.NoError(t, err)
		detail, err := svc.GetWithInfo(ctx, target.ID)
		require.NoError(t, err)
		require.Equal(t, want, detail.Environment)
		list, _, err := svc.ListWithInfo(ctx, &ClusterFilter{})
		require.NoError(t, err)
		require.Len(t, list, 1)
		require.Equal(t, want, list[0].Environment)
	}
	empty := ""
	_, err = svc.Update(ctx, target.ID, &UpdateClusterRequest{Environment: &empty})
	require.ErrorIs(t, err, environment.ErrRequired)
	defaulted, err := svc.Create(ctx, &CreateClusterRequest{Name: "env-default", DeploymentMode: DeploymentModeHybrid, Version: "2.3.13"})
	require.NoError(t, err)
	require.Equal(t, environment.Default, defaulted.Environment)
	bad := "preproduction"
	_, err = svc.Update(ctx, target.ID, &UpdateClusterRequest{Environment: &bad})
	require.ErrorIs(t, err, environment.ErrInvalid)
}

func TestClusterEnvironmentIndependentOfHost(t *testing.T) {
	database, cleanup := setupServiceTestDB(t)
	defer cleanup()
	provider := NewMockHostProvider()
	provider.AddHost(&HostInfo{ID: 12, Name: "production-machine", Environment: "prod"})
	service := NewService(NewRepository(database), provider, nil)
	id := uint(12)
	c := &Cluster{Name: "dev-cluster", Environment: "dev", DeploymentMode: DeploymentModeHybrid, Version: "2.3.13", K8sHostID: &id}
	require.NoError(t, database.Create(c).Error)
	ctx := context.Background()
	detail, err := service.GetWithInfo(ctx, c.ID)
	require.NoError(t, err)
	require.Equal(t, "dev", detail.Environment)
	require.Equal(t, []ProductionHost{{ID: 12, Name: "production-machine"}}, detail.ProductionHosts)
	list, _, err := service.ListWithInfo(ctx, &ClusterFilter{})
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Equal(t, detail.ProductionHosts, list[0].ProductionHosts)
	provider.AddHost(&HostInfo{ID: 12, Environment: "test"})
	detail, err = service.GetWithInfo(ctx, c.ID)
	require.NoError(t, err)
	require.Empty(t, detail.ProductionHosts)
	require.Equal(t, "dev", detail.Environment)
}

func TestClusterEnvironmentAdminGuard(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, cleanup := setupServiceTestDB(t)
	defer cleanup()
	svc := NewService(NewRepository(db), NewMockHostProvider(), nil)
	require.NoError(t, db.AutoMigrate(&executionapp.Execution{}, &executionapp.Confirmation{}, &audit.AuditLog{}))
	execSvc := executionapp.NewService(executionapp.NewRepository(db), executionapp.NewProviderRegistry())
	handler := NewHandler(svc, nil)
	handler.SetExecutionService(execSvc)

	k8sSvc := setupK8sAppTestService(t, fake.NewSimpleClientset())
	k8sHandler := NewHandler(k8sSvc, nil)

	nonAdmin := &auth.User{ID: 1, Username: "member", IsAdmin: false}
	admin := &auth.User{ID: 2, Username: "admin", IsAdmin: true}

	setRole := func(c *gin.Context) {
		switch c.GetHeader("X-Test-Role") {
		case "admin":
			auth.SetUserToContext(c, admin)
		case "member":
			auth.SetUserToContext(c, nonAdmin)
		}
	}

	router := gin.New()
	router.POST("/api/v1/clusters", func(c *gin.Context) { setRole(c); handler.CreateCluster(c) })
	router.PUT("/api/v1/clusters/:id", func(c *gin.Context) { setRole(c); handler.UpdateCluster(c) })
	router.DELETE("/api/v1/clusters/:id", func(c *gin.Context) { setRole(c); handler.DeleteCluster(c) })
	router.POST("/api/v1/clusters/kubernetes", func(c *gin.Context) { setRole(c); handler.CreateKubernetesCluster(c) })
	router.POST("/api/v1/clusters/kubernetes/application-templates", func(c *gin.Context) { setRole(c); k8sHandler.CreateK8sApplicationTemplateHandler(c) })
	router.PUT("/api/v1/clusters/:id/k8s/application-template", func(c *gin.Context) { setRole(c); k8sHandler.UpdateK8sApplicationTemplateHandler(c) })

	doReq := func(method, path, role, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if role != "" {
			req.Header.Set("X-Test-Role", role)
		}
		router.ServeHTTP(w, req)
		return w
	}

	require.Equal(t, 403, doReq("POST", "/api/v1/clusters", "member", `{"name":"c-p1","deployment_mode":"hybrid","version":"2.3.13","environment":"prod"}`).Code)
	require.Equal(t, 403, doReq("POST", "/api/v1/clusters", "member", `{"name":"c-p2","deployment_mode":"hybrid","version":"2.3.13","environment":"生产"}`).Code)
	require.Equal(t, 403, doReq("POST", "/api/v1/clusters", "", `{"name":"c-p3","deployment_mode":"hybrid","version":"2.3.13","environment":"prod"}`).Code)
	require.Equal(t, 400, doReq("POST", "/api/v1/clusters", "member", `{"name":"c-bad","deployment_mode":"hybrid","version":"2.3.13","environment":"staging"}`).Code)

	devResp := doReq("POST", "/api/v1/clusters", "member", `{"name":"c-dev","deployment_mode":"hybrid","version":"2.3.13","environment":"dev"}`)
	require.Equal(t, 200, devResp.Code)
	var devOut CreateClusterResponse
	require.NoError(t, json.Unmarshal(devResp.Body.Bytes(), &devOut))

	emptyResp := doReq("POST", "/api/v1/clusters", "member", `{"name":"c-empty","deployment_mode":"hybrid","version":"2.3.13"}`)
	require.Equal(t, 200, emptyResp.Code)
	var emptyOut CreateClusterResponse
	require.NoError(t, json.Unmarshal(emptyResp.Body.Bytes(), &emptyOut))
	require.Equal(t, "dev", emptyOut.Data.Environment)

	prodResp := doReq("POST", "/api/v1/clusters", "admin", `{"name":"c-prod","deployment_mode":"hybrid","version":"2.3.13","environment":"prod"}`)
	require.Equal(t, 200, prodResp.Code)
	var prodOut CreateClusterResponse
	require.NoError(t, json.Unmarshal(prodResp.Body.Bytes(), &prodOut))

	prodPath := fmt.Sprintf("/api/v1/clusters/%d", prodOut.Data.ID)
	devPath := fmt.Sprintf("/api/v1/clusters/%d", devOut.Data.ID)
	emptyPath := fmt.Sprintf("/api/v1/clusters/%d", emptyOut.Data.ID)

	require.Equal(t, 403, doReq("PUT", prodPath, "member", `{"environment":"dev"}`).Code)
	require.Equal(t, 403, doReq("PUT", devPath, "member", `{"environment":"prod"}`).Code)
	require.Equal(t, 403, doReq("PUT", emptyPath, "member", `{"environment":"test"}`).Code)
	require.Equal(t, 403, doReq("PUT", devPath, "member", `{"environment":""}`).Code)
	require.Equal(t, 400, doReq("PUT", devPath, "admin", `{"environment":""}`).Code)

	require.Equal(t, 403, doReq("PUT", prodPath, "member", `{"description":"non-env-edit"}`).Code)
	require.Equal(t, 403, doReq("PUT", prodPath, "member", `{"environment":"production","description":"same-env-edit"}`).Code)
	require.Equal(t, 403, doReq("PUT", prodPath, "", `{"description":"anon-edit"}`).Code)
	require.Equal(t, 200, doReq("PUT", devPath, "member", `{"description":"dev-edit-ok"}`).Code)

	got, err := svc.repo.GetByID(context.Background(), prodOut.Data.ID, false)
	require.NoError(t, err)
	require.Equal(t, "prod", got.Environment)
	require.Equal(t, "", got.Description)

	require.Equal(t, 200, doReq("PUT", prodPath, "admin", `{"description":"admin-edit-ok"}`).Code)
	got, err = svc.repo.GetByID(context.Background(), prodOut.Data.ID, false)
	require.NoError(t, err)
	require.Equal(t, "prod", got.Environment)
	require.Equal(t, "admin-edit-ok", got.Description)

	require.Equal(t, 403, doReq("DELETE", prodPath, "member", "").Code)
	require.Equal(t, 403, doReq("DELETE", prodPath, "", "").Code)
	adminDelFirst := httptest.NewRecorder()
	delReq := httptest.NewRequest("DELETE", prodPath, nil)
	delReq.Header.Set("X-Test-Role", "admin")
	delReq.Header.Set("X-STX-Client", "web")
	delReq.Header.Set("Idempotency-Key", "env-guard-del-cluster-1")
	delReq.Header.Set("X-STX-Confirm", "true")
	router.ServeHTTP(adminDelFirst, delReq)
	require.Equal(t, 428, adminDelFirst.Code, adminDelFirst.Body.String())
	var confirmPayload struct {
		Data struct {
			ConfirmationID string `json:"confirmation_id"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(adminDelFirst.Body.Bytes(), &confirmPayload))
	require.NotEmpty(t, confirmPayload.Data.ConfirmationID)
	adminDelSecond := httptest.NewRecorder()
	delReq2 := httptest.NewRequest("DELETE", prodPath, nil)
	delReq2.Header.Set("X-Test-Role", "admin")
	delReq2.Header.Set("X-STX-Client", "web")
	delReq2.Header.Set("Idempotency-Key", "env-guard-del-cluster-1")
	delReq2.Header.Set("X-STX-Confirm", "true")
	delReq2.Header.Set("X-STX-Confirmation-ID", confirmPayload.Data.ConfirmationID)
	router.ServeHTTP(adminDelSecond, delReq2)
	require.Equal(t, 200, adminDelSecond.Code, adminDelSecond.Body.String())

	demoteResp := doReq("POST", "/api/v1/clusters", "admin", `{"name":"c-prod-demote","deployment_mode":"hybrid","version":"2.3.13","environment":"prod"}`)
	require.Equal(t, 200, demoteResp.Code)
	var demoteOut CreateClusterResponse
	require.NoError(t, json.Unmarshal(demoteResp.Body.Bytes(), &demoteOut))
	demotePath := fmt.Sprintf("/api/v1/clusters/%d", demoteOut.Data.ID)
	require.Equal(t, 200, doReq("PUT", demotePath, "admin", `{"environment":"dev"}`).Code)
	got, err = svc.repo.GetByID(context.Background(), demoteOut.Data.ID, false)
	require.NoError(t, err)
	require.Equal(t, "dev", got.Environment)

	require.Equal(t, 403, doReq("POST", "/api/v1/clusters/kubernetes", "member",
		`{"name":"k-prod","host_id":1,"management_source":"adopt","namespace":"ns","environment":"prod"}`).Code)

	require.Equal(t, 403, doReq("POST", "/api/v1/clusters/kubernetes/application-templates", "member",
		`{"name":"tpl-prod","host_id":1,"namespace":"ns","image":"apache/seatunnel:3.1.1","service_account":"sa","environment":"prod"}`).Code)

	tpl := &Cluster{
		Name:           "tpl-existing-prod",
		Environment:    "prod",
		DeploymentMode: DeploymentModeSeparated,
		InfraType:      string(infra.TypeK8sAppTemplate),
	}
	require.NoError(t, k8sSvc.repo.Create(context.Background(), tpl))
	tplPath := fmt.Sprintf("/api/v1/clusters/%d/k8s/application-template", tpl.ID)
	require.Equal(t, 403, doReq("PUT", tplPath, "member",
		`{"name":"tpl-existing-prod","host_id":1,"namespace":"ns","image":"apache/seatunnel:3.1.1","service_account":"sa","environment":"dev"}`).Code)
	require.Equal(t, 403, doReq("PUT", tplPath, "member",
		`{"name":"tpl-existing-prod-renamed","host_id":1,"namespace":"ns","image":"apache/seatunnel:3.1.1","service_account":"sa"}`).Code)
	require.Equal(t, 400, doReq("PUT", tplPath, "admin",
		`{"name":"tpl-existing-prod","host_id":1,"namespace":"ns","image":"apache/seatunnel:3.1.1","service_account":"sa","environment":""}`).Code)
}
