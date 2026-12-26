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

package host

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/LeonYoah/stx/internal/apps/audit"
	"github.com/LeonYoah/stx/internal/apps/auth"
	"github.com/LeonYoah/stx/internal/apps/cluster"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/pkg/environment"
	"github.com/LeonYoah/stx/internal/utils/secretbox"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestHostEnvironmentLifecycle(t *testing.T) {
	db, cleanup := setupServiceTestDB(t)
	defer cleanup()
	stubLocalRuntime(t, inPodRuntime())
	svc := NewService(NewRepository(db), cluster.NewRepository(db), nil)
	ctx := context.Background()
	for _, req := range []CreateHostRequest{
		{Name: "physical", IPAddress: "192.0.2.4"},
		{Name: "docker", HostType: HostTypeDocker, DockerAPIURL: "tcp://192.0.2.5:2375"},
		{Name: "local", HostType: HostTypeKubernetes, K8sAuthMode: "in_cluster"},
	} {
		req.Environment = "staging"
		_, err := svc.Create(ctx, &req)
		require.ErrorIs(t, err, environment.ErrInvalid)
		req.Environment = " PrD "
		item, err := svc.Create(ctx, &req)
		require.NoError(t, err)
		require.Equal(t, "prod", item.Environment)
		for _, v := range []string{"测试", "development", "production"} {
			want, err := environment.ParseRequired(v)
			require.NoError(t, err)
			_, err = svc.Update(ctx, item.ID, &UpdateHostRequest{Environment: &v})
			require.NoError(t, err)
			_, err = svc.Update(ctx, item.ID, &UpdateHostRequest{})
			require.NoError(t, err)
			empty := ""
			_, err = svc.Update(ctx, item.ID, &UpdateHostRequest{Environment: &empty})
			require.ErrorIs(t, err, environment.ErrRequired)
			bad := "staging"
			_, err = svc.Update(ctx, item.ID, &UpdateHostRequest{Environment: &bad})
			require.ErrorIs(t, err, environment.ErrInvalid)
			got, err := svc.Get(ctx, item.ID)
			require.NoError(t, err)
			require.Equal(t, want, got.Environment)
			info, err := svc.GetHostByID(ctx, item.ID)
			require.NoError(t, err)
			require.Equal(t, want, info.Environment)
			require.Equal(t, want, hostWriteAuditDetails("host.update", got.Environment)["environment"])
		}
	}
	defaulted, err := svc.Create(ctx, &CreateHostRequest{Name: "default-env-host", IPAddress: "192.0.2.6"})
	require.NoError(t, err)
	require.Equal(t, environment.Default, defaulted.Environment)
	handler := NewHandler(svc, nil)
	for query, count := range map[string]int{"": 4, "?environment=": 0, "?environment=prd": 3, "?environment=dev": 1, "?environment=staging": -1} {
		writer := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(writer)
		c.Request = httptest.NewRequest("GET", "/api/v1/hosts"+query, nil)
		handler.ListHosts(c)
		if count < 0 {
			require.Equal(t, 400, writer.Code)
			continue
		}
		require.Equal(t, 200, writer.Code)
		var out ListHostsResponse
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), &out))
		require.EqualValues(t, count, out.Data.Total)
		require.Len(t, out.Data.Hosts, count)
		for _, item := range out.Data.Hosts {
			if item.Name == "default-env-host" {
				require.Equal(t, environment.Default, item.Environment)
			} else {
				require.Equal(t, "prod", item.Environment)
			}
		}
	}
}

func TestHostEnvironmentLocalRegistration(t *testing.T) {
	t.Setenv("STX_DATA_DIR", t.TempDir())
	stubLocalRuntime(t, inPodRuntime())
	stubLocalClusterProbe(t, nil)
	database, cleanup := setupServiceTestDB(t)
	defer cleanup()
	svc := NewService(NewRepository(database), cluster.NewRepository(database), nil)
	require.NoError(t, database.AutoMigrate(&audit.AuditLog{}))
	handler := NewHandler(svc, audit.NewRepository(database))
	register := func(user *auth.User, body string, code int) *HostInfo {
		writer := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(writer)
		c.Request = httptest.NewRequest("POST", "/api/v1/hosts/k8s/local", strings.NewReader(body))
		if user != nil {
			auth.SetUserToContext(c, user)
		}
		handler.RegisterLocalCluster(c)
		require.Equal(t, code, writer.Code)
		var response CreateHostResponse
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), &response))
		return response.Data
	}
	nonAdmin := &auth.User{ID: 1, Username: "tester", IsAdmin: false}
	admin := &auth.User{ID: 2, Username: "admin", IsAdmin: true}
	require.Nil(t, register(nonAdmin, `{"environment":"staging"}`, 400))
	require.Nil(t, register(nonAdmin, `{"environment":"生产"}`, 403))
	created := register(admin, `{"environment":"生产"}`, 200)
	require.Equal(t, "prod", created.Environment)
	var entry audit.AuditLog
	require.NoError(t, database.First(&entry).Error)
	require.Equal(t, "prod", entry.Details["environment"])
	require.Equal(t, "admin", entry.Username)
	again := register(nonAdmin, "", 200)
	require.Equal(t, created.ID, again.ID)
	require.Equal(t, "prod", again.Environment)
	local, err := svc.LocalClusterInfo(context.Background())
	require.NoError(t, err)
	require.Equal(t, "prod", local.Environment)
}

func TestHostEnvironmentAdminGuard(t *testing.T) {
	secretbox.SetSecret("test-secret-host-env-admin-guard")
	t.Cleanup(func() { secretbox.SetSecret("") })
	database, cleanup := setupServiceTestDB(t)
	defer cleanup()
	svc := NewService(NewRepository(database), cluster.NewRepository(database), nil)
	handler := NewHandler(svc, nil)

	require.NoError(t, database.AutoMigrate(&executionapp.Execution{}, &executionapp.Confirmation{}, &audit.AuditLog{}))
	execSvc := executionapp.NewService(executionapp.NewRepository(database), executionapp.NewProviderRegistry())
	handler.SetExecutionService(execSvc)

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
	router.POST("/api/v1/hosts", func(c *gin.Context) { setRole(c); handler.CreateHost(c) })
	router.PUT("/api/v1/hosts/:id", func(c *gin.Context) { setRole(c); handler.UpdateHost(c) })
	router.DELETE("/api/v1/hosts/:id", func(c *gin.Context) { setRole(c); handler.DeleteHost(c) })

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

	require.Equal(t, 403, doReq("POST", "/api/v1/hosts", "member", `{"name":"p1","ip_address":"192.0.2.10","environment":"prod"}`).Code)
	require.Equal(t, 403, doReq("POST", "/api/v1/hosts", "member", `{"name":"p2","ip_address":"192.0.2.11","environment":"生产"}`).Code)
	require.Equal(t, 403, doReq("POST", "/api/v1/hosts", "", `{"name":"p3","ip_address":"192.0.2.12","environment":"prod"}`).Code)

	require.Equal(t, 400, doReq("POST", "/api/v1/hosts", "member", `{"name":"p4","ip_address":"192.0.2.13","environment":"staging"}`).Code)

	devResp := doReq("POST", "/api/v1/hosts", "member", `{"name":"d1","ip_address":"192.0.2.14","environment":"dev"}`)
	require.Equal(t, 200, devResp.Code)
	var devOut CreateHostResponse
	require.NoError(t, json.Unmarshal(devResp.Body.Bytes(), &devOut))

	emptyResp := doReq("POST", "/api/v1/hosts", "member", `{"name":"e1","ip_address":"192.0.2.15"}`)
	require.Equal(t, 200, emptyResp.Code)
	var emptyOut CreateHostResponse
	require.NoError(t, json.Unmarshal(emptyResp.Body.Bytes(), &emptyOut))
	require.Equal(t, "dev", emptyOut.Data.Environment)

	prodResp := doReq("POST", "/api/v1/hosts", "admin", `{"name":"p-ok","ip_address":"192.0.2.16","environment":"prod"}`)
	require.Equal(t, 200, prodResp.Code)
	var prodOut CreateHostResponse
	require.NoError(t, json.Unmarshal(prodResp.Body.Bytes(), &prodOut))

	prodPath := "/api/v1/hosts/" + jsonID(t, prodOut.Data.ID)
	devPath := "/api/v1/hosts/" + jsonID(t, devOut.Data.ID)
	emptyPath := "/api/v1/hosts/" + jsonID(t, emptyOut.Data.ID)

	require.Equal(t, 403, doReq("PUT", prodPath, "member", `{"environment":"dev"}`).Code)
	require.Equal(t, 403, doReq("PUT", devPath, "member", `{"environment":"prod"}`).Code)
	require.Equal(t, 403, doReq("PUT", emptyPath, "member", `{"environment":"test"}`).Code)
	require.Equal(t, 403, doReq("PUT", devPath, "member", `{"environment":""}`).Code)
	require.Equal(t, 400, doReq("PUT", devPath, "admin", `{"environment":""}`).Code)

	require.Equal(t, 403, doReq("PUT", prodPath, "member", `{"description":"blocked-omitted"}`).Code)
	require.Equal(t, 403, doReq("PUT", prodPath, "member", `{"environment":"PRD","description":"blocked-same"}`).Code)
	require.Equal(t, 403, doReq("PUT", prodPath, "", `{"description":"blocked-anon"}`).Code)
	require.Equal(t, 200, doReq("PUT", devPath, "member", `{"description":"dev-ok"}`).Code)

	got, err := svc.Get(context.Background(), prodOut.Data.ID)
	require.NoError(t, err)
	require.Equal(t, "prod", got.Environment)
	require.Equal(t, "", got.Description)

	require.Equal(t, 200, doReq("PUT", prodPath, "admin", `{"description":"admin-ok"}`).Code)
	got, err = svc.Get(context.Background(), prodOut.Data.ID)
	require.NoError(t, err)
	require.Equal(t, "prod", got.Environment)
	require.Equal(t, "admin-ok", got.Description)

	k8sProdResp := doReq("POST", "/api/v1/hosts", "admin",
		`{"name":"k8s-prod-skip","host_type":"kubernetes","k8s_api_url":"https://10.0.0.99:6443","k8s_auth_mode":"token","k8s_token":"tok-prod","k8s_insecure_skip_tls":false,"environment":"prod"}`)
	require.Equal(t, 200, k8sProdResp.Code, k8sProdResp.Body.String())
	var k8sProdOut CreateHostResponse
	require.NoError(t, json.Unmarshal(k8sProdResp.Body.Bytes(), &k8sProdOut))
	k8sProdPath := "/api/v1/hosts/" + jsonID(t, k8sProdOut.Data.ID)
	require.Equal(t, 403, doReq("PUT", k8sProdPath, "member", `{"k8s_insecure_skip_tls":true}`).Code)
	adminSkipResp := doReq("PUT", k8sProdPath, "admin", `{"k8s_insecure_skip_tls":true}`)
	require.Equal(t, 200, adminSkipResp.Code, adminSkipResp.Body.String())
	gotK8s, err := svc.Get(context.Background(), k8sProdOut.Data.ID)
	require.NoError(t, err)
	require.True(t, gotK8s.K8sInsecureSkipTLS)

	require.Equal(t, 403, doReq("DELETE", prodPath, "member", "").Code)
	require.Equal(t, 403, doReq("DELETE", prodPath, "", "").Code)
	adminDelFirst := httptest.NewRecorder()
	delReq := httptest.NewRequest("DELETE", prodPath, nil)
	delReq.Header.Set("X-Test-Role", "admin")
	delReq.Header.Set("X-STX-Client", "web")
	delReq.Header.Set("Idempotency-Key", "env-guard-del-prod-1")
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
	delReq2.Header.Set("Idempotency-Key", "env-guard-del-prod-1")
	delReq2.Header.Set("X-STX-Confirm", "true")
	delReq2.Header.Set("X-STX-Confirmation-ID", confirmPayload.Data.ConfirmationID)
	router.ServeHTTP(adminDelSecond, delReq2)
	require.Equal(t, 200, adminDelSecond.Code, adminDelSecond.Body.String())

	devProdResp := doReq("POST", "/api/v1/hosts", "admin", `{"name":"p-demote","ip_address":"192.0.2.17","environment":"prod"}`)
	require.Equal(t, 200, devProdResp.Code)
	var devProdOut CreateHostResponse
	require.NoError(t, json.Unmarshal(devProdResp.Body.Bytes(), &devProdOut))
	devProdPath := "/api/v1/hosts/" + jsonID(t, devProdOut.Data.ID)
	require.Equal(t, 200, doReq("PUT", devProdPath, "admin", `{"environment":"dev"}`).Code)
	got, err = svc.Get(context.Background(), devProdOut.Data.ID)
	require.NoError(t, err)
	require.Equal(t, "dev", got.Environment)
}

func jsonID(t *testing.T, id uint) string {
	t.Helper()
	b, err := json.Marshal(id)
	require.NoError(t, err)
	return string(b)
}
