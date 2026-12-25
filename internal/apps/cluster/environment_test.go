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
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/LeonYoah/stx/internal/pkg/environment"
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
	for _, name := range []string{"production", "开发", "测试", ""} {
		want, err := environment.Parse(name)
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
