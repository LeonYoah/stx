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
	"time"

	"github.com/LeonYoah/stx/internal/pkg/infra"
)

func TestEngineLocationUsesOnlineMasterHeartbeatTimezone(t *testing.T) {
	db, cleanup := setupServiceTestDB(t)
	defer cleanup()

	repo := NewRepository(db)
	hostProvider := NewMockHostProvider()
	service := NewService(repo, hostProvider, nil)
	lastHeartbeat := time.Now()
	hostProvider.AddHost(&HostInfo{
		ID:            1,
		Name:          "master-1",
		IPAddress:     "10.0.0.1",
		AgentID:       "agent-master-1",
		AgentStatus:   "installed",
		LastHeartbeat: &lastHeartbeat,
		Timezone:      "Asia/Shanghai",
	})
	hostProvider.AddHost(&HostInfo{
		ID:            2,
		Name:          "worker-1",
		IPAddress:     "10.0.0.2",
		AgentID:       "agent-worker-1",
		AgentStatus:   "installed",
		LastHeartbeat: &lastHeartbeat,
		Timezone:      "UTC",
	})

	clusterInfo, err := service.Create(context.Background(), &CreateClusterRequest{
		Name:           "tz-cluster",
		Version:        "2.3.13",
		InstallDir:     "/opt/seatunnel",
		DeploymentMode: DeploymentModeSeparated,
	})
	if err != nil {
		t.Fatalf("create cluster: %v", err)
	}
	if _, err := service.AddNode(context.Background(), clusterInfo.ID, &AddNodeRequest{
		HostID:     1,
		Role:       NodeRoleMaster,
		InstallDir: "/opt/seatunnel",
	}); err != nil {
		t.Fatalf("add master: %v", err)
	}
	if _, err := service.AddNode(context.Background(), clusterInfo.ID, &AddNodeRequest{
		HostID:     2,
		Role:       NodeRoleWorker,
		InstallDir: "/opt/seatunnel",
	}); err != nil {
		t.Fatalf("add worker: %v", err)
	}

	loc := service.EngineLocation(context.Background(), clusterInfo.ID)
	if loc == nil || loc.String() != "Asia/Shanghai" {
		t.Fatalf("expected Asia/Shanghai from master heartbeat, got %v", loc)
	}
}

func TestEngineLocationReturnsUTCForKubernetesWithoutEnvOverride(t *testing.T) {
	t.Setenv("STX_SEATUNNEL_TIMEZONE", "")
	db, cleanup := setupServiceTestDB(t)
	defer cleanup()

	repo := NewRepository(db)
	hostProvider := NewMockHostProvider()
	lastHeartbeat := time.Now()
	hostProvider.AddHost(&HostInfo{
		ID:            15,
		Name:          "k8s-host",
		HostType:      "kubernetes",
		LastHeartbeat: &lastHeartbeat,
		Timezone:      "Asia/Shanghai",
	})
	service := NewService(repo, hostProvider, nil)

	hostID := uint(15)
	k8sCluster := &Cluster{
		Name:           "k8s-tz-default",
		ClusterCode:    "k8stz",
		DeploymentMode: DeploymentModeSeparated,
		Version:        "3.1.0",
		Status:         ClusterStatusRunning,
		InfraType:      string(infra.TypeK8sSession),
		K8sHostID:      &hostID,
	}
	if err := repo.Create(context.Background(), k8sCluster); err != nil {
		t.Fatalf("create k8s cluster: %v", err)
	}

	loc := service.EngineLocation(context.Background(), k8sCluster.ID)
	if loc != time.UTC {
		t.Fatalf("expected time.UTC for k8s cluster, got %v", loc)
	}

	serviceWithoutHostProvider := NewService(repo, nil, nil)
	if loc2 := serviceWithoutHostProvider.EngineLocation(context.Background(), k8sCluster.ID); loc2 != time.UTC {
		t.Fatalf("expected time.UTC for k8s cluster without hostProvider, got %v", loc2)
	}
}

func TestEngineLocationHonorsEnvOverrideForKubernetes(t *testing.T) {
	t.Setenv("STX_SEATUNNEL_TIMEZONE", "Asia/Tokyo")
	db, cleanup := setupServiceTestDB(t)
	defer cleanup()

	repo := NewRepository(db)
	service := NewService(repo, nil, nil)
	k8sCluster := &Cluster{
		Name:           "k8s-tz-override",
		ClusterCode:    "k8stzov",
		DeploymentMode: DeploymentModeSeparated,
		Version:        "3.1.0",
		Status:         ClusterStatusRunning,
		InfraType:      string(infra.TypeK8sSession),
	}
	if err := repo.Create(context.Background(), k8sCluster); err != nil {
		t.Fatalf("create k8s cluster: %v", err)
	}

	loc := service.EngineLocation(context.Background(), k8sCluster.ID)
	if loc == nil || loc.String() != "Asia/Tokyo" {
		t.Fatalf("expected Asia/Tokyo from env override, got %v", loc)
	}
}
