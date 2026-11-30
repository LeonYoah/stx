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
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/LeonYoah/stx/internal/pkg/infra"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func setupScopeTestClusters(t *testing.T) (*Repository, *Service, *Handler) {
	t.Helper()
	database, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "cluster-scope.db")), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	t.Cleanup(func() {
		sqlDB, _ := database.DB()
		if sqlDB != nil {
			_ = sqlDB.Close()
		}
	})
	if err := database.AutoMigrate(&Cluster{}, &ClusterNode{}); err != nil {
		t.Fatalf("auto migrate: %v", err)
	}

	repo := NewRepository(database)
	ctx := context.Background()
	seed := []*Cluster{
		{
			Name:           "bm-default",
			DeploymentMode: DeploymentModeHybrid,
			Status:         ClusterStatusRunning,
			InfraType:      string(infra.TypeBareMetal),
			AutoRegistered: false,
		},
		{
			Name:           "k8s-legacy",
			DeploymentMode: DeploymentModeSeparated,
			Status:         ClusterStatusRunning,
			InfraType:      "kubernetes",
			AutoRegistered: false,
		},
		{
			Name:           "k8s-session",
			DeploymentMode: DeploymentModeSeparated,
			Status:         ClusterStatusRunning,
			InfraType:      string(infra.TypeK8sSession),
			AutoRegistered: false,
		},
		{
			Name:           "yarn-session",
			DeploymentMode: DeploymentModeSeparated,
			Status:         ClusterStatusCreated,
			InfraType:      string(infra.TypeYarnSession),
			AutoRegistered: false,
		},
		{
			Name:           "app-template-1",
			DeploymentMode: DeploymentModeSeparated,
			Status:         ClusterStatusRunning,
			InfraType:      string(infra.TypeK8sAppTemplate),
			AutoRegistered: false,
		},
		{
			Name:           "app-instance-1",
			DeploymentMode: DeploymentModeSeparated,
			Status:         ClusterStatusRunning,
			InfraType:      string(infra.TypeK8sAppInstance),
			AutoRegistered: true,
		},
	}
	for _, item := range seed {
		if err := repo.Create(ctx, item); err != nil {
			t.Fatalf("seed cluster %s: %v", item.Name, err)
		}
	}

	if err := database.Exec(
		`INSERT INTO clusters (name, cluster_code, deployment_mode, status, infra_type, auto_registered) VALUES (?, ?, ?, ?, NULL, ?)`,
		"bm-null-infra",
		"bmnullinfra",
		DeploymentModeHybrid,
		ClusterStatusCreated,
		false,
	).Error; err != nil {
		t.Fatalf("seed null infra cluster: %v", err)
	}

	svc := NewService(repo, nil, &ServiceConfig{HeartbeatTimeout: 30 * time.Second})
	handler := NewHandler(svc, nil)
	return repo, svc, handler
}

func clusterNames(items []*Cluster) []string {
	names := make([]string, 0, len(items))
	for _, item := range items {
		names = append(names, item.Name)
	}
	sort.Strings(names)
	return names
}

func clusterInfoNames(items []*ClusterInfo) []string {
	names := make([]string, 0, len(items))
	for _, item := range items {
		names = append(names, item.Name)
	}
	sort.Strings(names)
	return names
}

func assertEqualNames(t *testing.T, scope string, got, want []string) {
	t.Helper()
	sort.Strings(got)
	sort.Strings(want)
	if len(got) != len(want) {
		t.Fatalf("scope=%q len mismatch: got=%v want=%v", scope, got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("scope=%q mismatch: got=%v want=%v", scope, got, want)
		}
	}
}

func TestRepositoryAndServiceListScopes(t *testing.T) {
	repo, svc, _ := setupScopeTestClusters(t)
	ctx := context.Background()

	managedNames := []string{"app-template-1", "bm-default", "bm-null-infra", "k8s-legacy", "k8s-session", "yarn-session"}
	persistentNames := []string{"bm-default", "bm-null-infra", "k8s-legacy", "k8s-session", "yarn-session"}
	templateNames := []string{"app-template-1"}
	instanceNames := []string{"app-instance-1"}
	allNames := []string{"app-instance-1", "app-template-1", "bm-default", "bm-null-infra", "k8s-legacy", "k8s-session", "yarn-session"}

	cases := []struct {
		name  string
		scope string
		want  []string
	}{
		{name: "default empty", scope: "", want: managedNames},
		{name: "managed alias", scope: "managed", want: managedNames},
		{name: "persistent", scope: "persistent", want: persistentNames},
		{name: "persistent trimmed mixed case", scope: " Persistent ", want: persistentNames},
		{name: "session compat alias", scope: "session", want: persistentNames},
		{name: "app_templates", scope: "app_templates", want: templateNames},
		{name: "app_instances", scope: "app_instances", want: instanceNames},
		{name: "all", scope: "all", want: allNames},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repoItems, repoTotal, err := repo.List(ctx, &ClusterFilter{Scope: tc.scope, Page: 1, PageSize: 20})
			if err != nil {
				t.Fatalf("repo.List(%q) unexpected error: %v", tc.scope, err)
			}
			if int(repoTotal) != len(tc.want) {
				t.Fatalf("repo.List(%q) total=%d want=%d", tc.scope, repoTotal, len(tc.want))
			}
			assertEqualNames(t, tc.scope, clusterNames(repoItems), tc.want)

			svcItems, svcTotal, err := svc.List(ctx, &ClusterFilter{Scope: tc.scope, Page: 1, PageSize: 20})
			if err != nil {
				t.Fatalf("svc.List(%q) unexpected error: %v", tc.scope, err)
			}
			if int(svcTotal) != len(tc.want) {
				t.Fatalf("svc.List(%q) total=%d want=%d", tc.scope, svcTotal, len(tc.want))
			}
			assertEqualNames(t, tc.scope, clusterNames(svcItems), tc.want)

			infoItems, infoTotal, err := svc.ListWithInfo(ctx, &ClusterFilter{Scope: tc.scope, Page: 1, PageSize: 20})
			if err != nil {
				t.Fatalf("svc.ListWithInfo(%q) unexpected error: %v", tc.scope, err)
			}
			if int(infoTotal) != len(tc.want) {
				t.Fatalf("svc.ListWithInfo(%q) total=%d want=%d", tc.scope, infoTotal, len(tc.want))
			}
			assertEqualNames(t, tc.scope, clusterInfoNames(infoItems), tc.want)
		})
	}

	nilItems, nilTotal, err := repo.List(ctx, nil)
	if err != nil || int(nilTotal) != len(allNames) {
		t.Fatalf("repo.List(nil) got total=%d err=%v", nilTotal, err)
	}
	assertEqualNames(t, "<nil>", clusterNames(nilItems), allNames)

	for _, invalid := range []string{"invalid", "templates", "instances"} {
		if _, _, err := repo.List(ctx, &ClusterFilter{Scope: invalid}); !errors.Is(err, ErrInvalidClusterScope) {
			t.Fatalf("repo.List(%q) expected ErrInvalidClusterScope, got %v", invalid, err)
		}
		if _, _, err := svc.List(ctx, &ClusterFilter{Scope: invalid}); !errors.Is(err, ErrInvalidClusterScope) {
			t.Fatalf("svc.List(%q) expected ErrInvalidClusterScope, got %v", invalid, err)
		}
		if _, _, _, err := svc.ListWithInfoAndWarnings(ctx, &ClusterFilter{Scope: invalid}); !errors.Is(err, ErrInvalidClusterScope) {
			t.Fatalf("svc.ListWithInfoAndWarnings(%q) expected ErrInvalidClusterScope, got %v", invalid, err)
		}
	}
}

func TestListClustersHandlerScopesAndValidation(t *testing.T) {
	_, _, handler := setupScopeTestClusters(t)
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/api/v1/clusters", handler.ListClusters)

	validCases := []struct {
		query string
		want  []string
	}{
		{query: "", want: []string{"app-template-1", "bm-default", "bm-null-infra", "k8s-legacy", "k8s-session", "yarn-session"}},
		{query: "?scope=managed", want: []string{"app-template-1", "bm-default", "bm-null-infra", "k8s-legacy", "k8s-session", "yarn-session"}},
		{query: "?scope=persistent", want: []string{"bm-default", "bm-null-infra", "k8s-legacy", "k8s-session", "yarn-session"}},
		{query: "?scope=session", want: []string{"bm-default", "bm-null-infra", "k8s-legacy", "k8s-session", "yarn-session"}},
		{query: "?scope=app_templates", want: []string{"app-template-1"}},
		{query: "?scope=app_instances", want: []string{"app-instance-1"}},
		{query: "?scope=all", want: []string{"app-instance-1", "app-template-1", "bm-default", "bm-null-infra", "k8s-legacy", "k8s-session", "yarn-session"}},
	}

	for _, tc := range validCases {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/clusters"+tc.query, nil)
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/v1/clusters%s returned %d: %s", tc.query, rec.Code, rec.Body.String())
		}
		var resp ListClustersResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode response for %s: %v", tc.query, err)
		}
		if resp.Data == nil || int(resp.Data.Total) != len(tc.want) {
			t.Fatalf("GET /api/v1/clusters%s unexpected total/data: %+v", tc.query, resp.Data)
		}
		assertEqualNames(t, tc.query, clusterInfoNames(resp.Data.Clusters), tc.want)
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/clusters?scope=unknown_scope", nil)
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid scope expected 400, got %d body=%s", rec.Code, rec.Body.String())
	}
	var errResp ListClustersResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &errResp); err != nil {
		t.Fatalf("decode error response: %v", err)
	}
	if errResp.ErrorMsg == "" {
		t.Fatalf("expected non-empty error_msg for invalid scope")
	}
}
