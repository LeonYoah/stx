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
	"fmt"
	"path/filepath"
	"strings"

	"github.com/LeonYoah/stx/internal/apps/discovery"
	"github.com/LeonYoah/stx/internal/apps/javaruntime"
	"github.com/LeonYoah/stx/internal/logger"
)

func (s *Service) FindClusterByInstallDir(ctx context.Context, hostID uint, installDir string) (clusterID uint, nodeID uint, found bool, err error) {
	if s == nil || s.repo == nil {
		return 0, 0, false, fmt.Errorf("cluster service not configured")
	}
	installDir = strings.TrimSpace(installDir)
	if hostID == 0 || installDir == "" {
		return 0, 0, false, nil
	}
	return s.repo.GetNodeByHostAndInstallDir(ctx, hostID, installDir)
}

func (s *Service) CreateClusterFromDiscovery(ctx context.Context, hostID uint, dc *discovery.DiscoveredCluster) (uint, error) {
	if s == nil {
		return 0, fmt.Errorf("cluster service not configured")
	}
	if dc == nil {
		return 0, fmt.Errorf("discovered cluster is nil")
	}
	if hostID == 0 {
		return 0, fmt.Errorf("host id is required")
	}
	installDir := strings.TrimSpace(dc.InstallDir)
	if installDir == "" {
		return 0, fmt.Errorf("install directory is required")
	}

	mode := inferDeploymentModeFromDiscovery(dc)
	clusterJavaHome, err := javaruntime.Validate(dc.JavaHome)
	if err != nil {
		return 0, err
	}

	nodes := make([]CreateNodeFromDiscovery, 0, len(dc.Nodes))
	for _, n := range dc.Nodes {
		if n == nil {
			continue
		}
		role := strings.ToLower(strings.TrimSpace(n.Role))
		if role == "" {
			role = "hybrid"
		}
		nodeJava := clusterJavaHome
		if nodeJava == "" {
			nodeJava, err = javaruntime.Validate(n.JavaHome)
			if err != nil {
				return 0, err
			}
		}
		nodes = append(nodes, CreateNodeFromDiscovery{
			HostID:        hostID,
			InstallDir:    installDir,
			Role:          role,
			PID:           n.PID,
			HazelcastPort: n.HazelcastPort,
			APIPort:       n.APIPort,
			JavaHome:      nodeJava,
		})
	}
	if len(nodes) == 0 {
		nodes = append(nodes, CreateNodeFromDiscovery{
			HostID:     hostID,
			InstallDir: installDir,
			Role:       discoveryRoleForMode(mode),
			JavaHome:   clusterJavaHome,
		})
	}

	name := strings.TrimSpace(dc.Name)
	if name == "" {
		name = filepath.Base(strings.TrimRight(installDir, "/"))
	}
	if name == "" || name == "." || name == "/" {
		name = fmt.Sprintf("discovered-%d", hostID)
	}

	var cfg ClusterConfig
	if len(dc.Config) > 0 {
		cfg = ClusterConfig(dc.Config)
	}

	created, err := s.create(ctx, &CreateClusterRequest{
		Environment:    dc.Environment,
		Name:           name,
		DeploymentMode: mode,
		Version:        strings.TrimSpace(dc.Version),
		InstallDir:     installDir,
		Config:         cfg,
		Nodes:          nodes,
	}, true)
	if err != nil {
		return 0, err
	}
	logger.InfoF(ctx, "[Cluster] Created cluster %d from discovery at %s (java_home=%q)", created.ID, installDir, clusterJavaHome)
	return created.ID, nil
}

func (s *Service) UpdateNodeFromDiscovery(ctx context.Context, nodeID uint, node *discovery.DiscoveredNode) error {
	if s == nil || s.repo == nil {
		return fmt.Errorf("cluster service not configured")
	}
	if node == nil || nodeID == 0 {
		return nil
	}
	if node.PID > 0 {
		if err := s.repo.UpdateNodeProcess(ctx, nodeID, node.PID, "running"); err != nil {
			return err
		}
		_ = s.repo.UpdateNodeStatus(ctx, nodeID, NodeStatusRunning)
	}
	if strings.TrimSpace(node.JavaHome) != "" {
		existing, err := s.repo.GetNodeByID(ctx, nodeID)
		if err != nil || existing == nil {
			return err
		}
		if strings.TrimSpace(existing.JavaHome) == "" {
			home, vErr := javaruntime.Validate(node.JavaHome)
			if vErr != nil {
				return vErr
			}
			if home != "" {
				existing.JavaHome = home
				return s.repo.UpdateNode(ctx, existing)
			}
		}
	}
	return nil
}

func inferDeploymentModeFromDiscovery(dc *discovery.DiscoveredCluster) DeploymentMode {
	if dc == nil {
		return DeploymentModeHybrid
	}
	switch strings.ToLower(strings.TrimSpace(dc.DeploymentMode)) {
	case "separated":
		return DeploymentModeSeparated
	case "hybrid":
		return DeploymentModeHybrid
	}
	return DeploymentMode(discovery.DeploymentModeFromNodes(dc.Nodes))
}

func discoveryRoleForMode(mode DeploymentMode) string {
	if mode == DeploymentModeSeparated {
		return "master"
	}
	return "hybrid"
}
