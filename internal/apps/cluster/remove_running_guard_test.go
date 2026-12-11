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
	"errors"
	"testing"
)

func TestRemoveNodeRejectsRunningProcess(t *testing.T) {
	db, cleanup := setupServiceTestDB(t)
	defer cleanup()

	repo := NewRepository(db)
	svc := NewService(repo, NewMockHostProvider(), nil)
	ctx := context.Background()

	cluster, err := svc.Create(ctx, &CreateClusterRequest{
		Name:           "remove-running-guard",
		DeploymentMode: DeploymentModeHybrid,
	})
	if err != nil {
		t.Fatalf("create cluster: %v", err)
	}
	node := &ClusterNode{
		ClusterID:     cluster.ID,
		HostID:        1,
		Role:          NodeRoleMasterWorker,
		InstallDir:    "/opt/seatunnel",
		HazelcastPort: 5801,
		APIPort:       8080,
		Status:        NodeStatusRunning,
		ProcessPID:    4242,
	}
	if err := repo.AddNode(ctx, node); err != nil {
		t.Fatalf("add node: %v", err)
	}

	if err := svc.RemoveNode(ctx, cluster.ID, node.ID); !errors.Is(err, ErrNodeStillRunning) {
		t.Fatalf("expected ErrNodeStillRunning, got %v", err)
	}
	still, err := repo.GetNodeByID(ctx, node.ID)
	if err != nil || still == nil {
		t.Fatalf("running node must remain after rejected remove: %v", err)
	}
}

func TestDeleteClusterAllowsBothUnbindAndForceDeleteOnRunningNode(t *testing.T) {
	db, cleanup := setupServiceTestDB(t)
	defer cleanup()

	repo := NewRepository(db)
	svc := NewService(repo, NewMockHostProvider(), nil)
	ctx := context.Background()

	cluster1, err := svc.Create(ctx, &CreateClusterRequest{
		Name:           "delete-running-node-unbind",
		DeploymentMode: DeploymentModeHybrid,
	})
	if err != nil {
		t.Fatalf("create cluster1: %v", err)
	}
	if err := repo.AddNode(ctx, &ClusterNode{
		ClusterID:     cluster1.ID,
		HostID:        1,
		Role:          NodeRoleMasterWorker,
		InstallDir:    "/opt/seatunnel-1",
		HazelcastPort: 5801,
		Status:        NodeStatusRunning,
		ProcessPID:    777,
	}); err != nil {
		t.Fatalf("add node1: %v", err)
	}
	if err := svc.Delete(ctx, cluster1.ID, false); err != nil {
		t.Fatalf("expected unbind (force=false) to succeed when node is running, got %v", err)
	}
	if _, err := svc.Get(ctx, cluster1.ID); !errors.Is(err, ErrClusterNotFound) {
		t.Fatalf("expected cluster1 removed after unbind, got %v", err)
	}

	cluster2, err := svc.Create(ctx, &CreateClusterRequest{
		Name:           "delete-running-node-force",
		DeploymentMode: DeploymentModeHybrid,
	})
	if err != nil {
		t.Fatalf("create cluster2: %v", err)
	}
	if err := repo.AddNode(ctx, &ClusterNode{
		ClusterID:     cluster2.ID,
		HostID:        1,
		Role:          NodeRoleMasterWorker,
		InstallDir:    "/opt/seatunnel-2",
		HazelcastPort: 5802,
		Status:        NodeStatusRunning,
		ProcessPID:    888,
	}); err != nil {
		t.Fatalf("add node2: %v", err)
	}
	if err := svc.Delete(ctx, cluster2.ID, true); err != nil {
		t.Fatalf("expected force delete (force=true) to stop and remove running cluster, got %v", err)
	}
	if _, err := svc.Get(ctx, cluster2.ID); !errors.Is(err, ErrClusterNotFound) {
		t.Fatalf("expected cluster2 removed after force delete, got %v", err)
	}
}

func TestRemoveNodeAllowsStoppedNode(t *testing.T) {
	db, cleanup := setupServiceTestDB(t)
	defer cleanup()

	repo := NewRepository(db)
	svc := NewService(repo, NewMockHostProvider(), nil)
	ctx := context.Background()

	cluster, err := svc.Create(ctx, &CreateClusterRequest{
		Name:           "remove-stopped-ok",
		DeploymentMode: DeploymentModeHybrid,
	})
	if err != nil {
		t.Fatalf("create cluster: %v", err)
	}
	node := &ClusterNode{
		ClusterID:     cluster.ID,
		HostID:        1,
		Role:          NodeRoleMasterWorker,
		InstallDir:    "/opt/seatunnel",
		HazelcastPort: 5801,
		Status:        NodeStatusStopped,
		ProcessPID:    0,
	}
	if err := repo.AddNode(ctx, node); err != nil {
		t.Fatalf("add node: %v", err)
	}
	if err := svc.RemoveNode(ctx, cluster.ID, node.ID); err != nil {
		t.Fatalf("stopped node must be removable: %v", err)
	}
}
