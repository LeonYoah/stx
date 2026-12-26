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
	"path/filepath"

	"github.com/LeonYoah/stx/internal/pkg/infra"
	seatunnelmeta "github.com/LeonYoah/stx/internal/seatunnel"
	"github.com/LeonYoah/stx/internal/seatunnel/precheck"
)

type configRepairAgent interface {
	RepairConfig(context.Context, uint, string, string, int, string, string) (bool, error)
}

func (s *Service) RepairNodeConfig(ctx context.Context, clusterID, nodeID uint, file string) (bool, error) {
	client, ok := s.configAgentClient.(configRepairAgent)
	if !ok || clusterID == 0 || nodeID == 0 || (file != precheck.Hazelcast && file != precheck.Engine) {
		return false, precheck.ErrUnsafe
	}
	cluster, err := s.repo.GetByID(ctx, clusterID, true)
	if err != nil || !infra.IsBareMetal(cluster.InfraType) || cluster.K8sHostID != nil {
		return false, precheck.ErrUnsafe
	}
	if !seatunnelmeta.IsParseableVersion(cluster.Version) {
		return false, precheck.ErrInvalidVersion
	}
	for _, node := range cluster.Nodes {
		if node.ID != nodeID || node.ClusterID != clusterID || node.HostID == 0 {
			continue
		}
		role := string(node.Role)
		if node.Role == NodeRoleMasterWorker {
			role = "hybrid"
		} else if node.Role != NodeRoleMaster && node.Role != NodeRoleWorker {
			return false, precheck.ErrUnsafe
		}
		dir := node.InstallDir
		if dir == "" {
			dir = cluster.InstallDir
		}
		port := node.HazelcastPort
		if node.Role == NodeRoleWorker && port == 0 {
			port = node.WorkerPort
		}
		if !filepath.IsAbs(dir) || dir != filepath.Clean(dir) || port <= 0 || port > 65535 {
			return false, precheck.ErrUnsafe
		}
		return client.RepairConfig(ctx, node.HostID, dir, role, port, cluster.Version, file)
	}
	return false, precheck.ErrUnsafe
}
