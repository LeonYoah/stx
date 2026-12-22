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
)

type repairAgent struct {
	mockConfigAgentClient
	calls int
}

func (a *repairAgent) RepairConfig(_ context.Context, host uint, dir, role string, port int, version, file string) (bool, error) {
	a.calls++
	return host == 4 && dir == "/opt/st" && role == "worker" && port == 5912 && file == "hazelcast" && version == "2.3.13", nil
}

func TestRepairOnlyRegisteredStandaloneNode(t *testing.T) {
	db, cleanup := setupServiceTestDB(t)
	defer cleanup()
	a := &repairAgent{}
	s := &Service{repo: NewRepository(db), configAgentClient: a}
	ctx := context.Background()
	c := &Cluster{Name: "physical", Version: "2.3.13", Nodes: []ClusterNode{{HostID: 4, InstallDir: "/opt/st", Role: NodeRoleWorker, HazelcastPort: 5912}}}
	require.NoError(t, db.Create(c).Error)
	node := c.Nodes[0].ID
	other := &Cluster{Name: "external", InfraType: "kubernetes", Nodes: []ClusterNode{{HostID: 4, InstallDir: "/opt/st", Role: NodeRoleWorker, HazelcastPort: 5912}}}
	require.NoError(t, db.Create(other).Error)
	_, err := s.RepairNodeConfig(ctx, c.ID, node, "../seatunnel.yaml")
	require.Error(t, err)
	_, err = s.RepairNodeConfig(ctx, c.ID, other.Nodes[0].ID, "hazelcast")
	require.Error(t, err)
	_, err = s.RepairNodeConfig(ctx, other.ID, other.Nodes[0].ID, "hazelcast")
	require.Error(t, err)
	require.Zero(t, a.calls)
	changed, err := s.RepairNodeConfig(ctx, c.ID, node, "hazelcast")
	require.NoError(t, err)
	require.True(t, changed)
	require.Equal(t, 1, a.calls)
	require.Zero(t, a.pushCalls)
}
