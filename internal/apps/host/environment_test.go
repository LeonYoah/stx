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
	"github.com/LeonYoah/stx/internal/pkg/environment"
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
		for _, v := range []string{"测试", "development", "", "production"} {
			want, err := environment.Parse(v)
			require.NoError(t, err)
			_, err = svc.Update(ctx, item.ID, &UpdateHostRequest{Environment: &v})
			require.NoError(t, err)
			_, err = svc.Update(ctx, item.ID, &UpdateHostRequest{})
			require.NoError(t, err)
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
	_, err := svc.Create(ctx, &CreateHostRequest{Name: "prod-untagged", IPAddress: "192.0.2.6"})
	require.NoError(t, err)
	handler := NewHandler(svc, nil)
	for query, count := range map[string]int{"": 4, "?environment=": 1, "?environment=prd": 3, "?environment=dev": 0, "?environment=staging": -1} {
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
			if item.Name == "prod-untagged" {
				require.Empty(t, item.Environment)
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
	register := func(body string, code int) *HostInfo {
		writer := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(writer)
		c.Request = httptest.NewRequest("POST", "/api/v1/hosts/k8s/local", strings.NewReader(body))
		auth.SetUserToContext(c, &auth.User{ID: 1, Username: "tester"})
		handler.RegisterLocalCluster(c)
		require.Equal(t, code, writer.Code)
		var response CreateHostResponse
		require.NoError(t, json.Unmarshal(writer.Body.Bytes(), &response))
		return response.Data
	}
	require.Nil(t, register(`{"environment":"staging"}`, 400))
	created := register(`{"environment":"生产"}`, 200)
	require.Equal(t, "prod", created.Environment)
	var entry audit.AuditLog
	require.NoError(t, database.First(&entry).Error)
	require.Equal(t, "prod", entry.Details["environment"])
	require.Equal(t, "tester", entry.Username)
	again := register("", 200)
	require.Equal(t, created.ID, again.ID)
	require.Equal(t, "prod", again.Environment)
	local, err := svc.LocalClusterInfo(context.Background())
	require.NoError(t, err)
	require.Equal(t, "prod", local.Environment)
}
