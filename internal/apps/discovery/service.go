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

package discovery

import (
	"context"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/LeonYoah/stx/internal/pkg/environment"
	"github.com/LeonYoah/stx/internal/pkg/locale"
	"github.com/LeonYoah/stx/internal/seatunnel/precheck"
)

var (
	ErrAgentOffline      = errors.New("agent is offline")
	ErrAgentNotInstalled = errors.New("agent not installed")
	ErrDiscoveryFailed   = errors.New("cluster discovery failed")
	ErrClusterConflict   = errors.New("cluster already exists")
	ErrHostNotFound      = errors.New("host not found")
)

type DiscoveredProcess struct {
	ConfigChecks  []precheck.Check `json:"config_checks,omitempty"`
	PID           int              `json:"pid"`
	Role          string           `json:"role"`
	InstallDir    string           `json:"install_dir"`
	Version       string           `json:"version"`
	HazelcastPort int              `json:"hazelcast_port"`
	APIPort       int              `json:"api_port"`
	ClusterName   string           `json:"cluster_name,omitempty"`
	JavaHome      string           `json:"java_home,omitempty"`
}

type ProcessDiscoveryResult struct {
	Success   bool                 `json:"success"`
	Message   string               `json:"message"`
	Processes []*DiscoveredProcess `json:"processes"`
}

type DiscoveredCluster struct {
	Environment    string                 `json:"environment"`
	Name           string                 `json:"name"`
	InstallDir     string                 `json:"install_dir"`
	Version        string                 `json:"version"`
	DeploymentMode string                 `json:"deployment_mode"`
	Nodes          []*DiscoveredNode      `json:"nodes"`
	Config         map[string]interface{} `json:"config"`
	DiscoveredAt   time.Time              `json:"discovered_at"`
	IsNew          bool                   `json:"is_new"`
	ExistingID     uint                   `json:"existing_id"`
	JavaHome       string                 `json:"java_home,omitempty"`
}

type DiscoveredNode struct {
	ConfigChecks  []precheck.Check `json:"config_checks,omitempty"`
	PID           int              `json:"pid"`
	Role          string           `json:"role"`
	HazelcastPort int              `json:"hazelcast_port"`
	APIPort       int              `json:"api_port"`
	StartTime     time.Time        `json:"start_time"`
	JavaHome      string           `json:"java_home,omitempty"`
}

type DiscoveryResult struct {
	Success    bool                 `json:"success"`
	Message    string               `json:"message"`
	Clusters   []*DiscoveredCluster `json:"clusters"`
	NewCount   int                  `json:"new_count"`
	ExistCount int                  `json:"exist_count"`
}

type ConfirmDiscoveryRequest struct {
	Environment string            `json:"environment"`
	HostID      uint              `json:"host_id"`
	ClusterIDs  []string          `json:"cluster_ids"`
	InstallDirs []string          `json:"install_dirs"`
	JavaHomes   map[string]string `json:"java_homes,omitempty"`
}

type AgentDiscoverer interface {
	TriggerDiscovery(ctx context.Context, agentID string) ([]*DiscoveredCluster, error)
	DiscoverProcesses(ctx context.Context, agentID string) ([]*DiscoveredProcess, error)
}

type HostProvider interface {
	GetHostByID(ctx context.Context, hostID uint) (*HostInfo, error)
	GetHostByAgentID(ctx context.Context, agentID string) (*HostInfo, error)
}

type HostInfo struct {
	ID          uint
	Name        string
	IPAddress   string
	AgentID     string
	AgentStatus string
	Environment string
}

type ClusterMatcher interface {
	FindClusterByInstallDir(ctx context.Context, hostID uint, installDir string) (clusterID uint, nodeID uint, found bool, err error)
	CreateClusterFromDiscovery(ctx context.Context, hostID uint, cluster *DiscoveredCluster) (uint, error)
	UpdateNodeFromDiscovery(ctx context.Context, nodeID uint, node *DiscoveredNode) error
}

type Service struct {
	agentDiscoverer AgentDiscoverer
	hostProvider    HostProvider
	clusterMatcher  ClusterMatcher
}

func NewService() *Service {
	return &Service{}
}

func (s *Service) SetAgentDiscoverer(discoverer AgentDiscoverer) {
	s.agentDiscoverer = discoverer
}

func (s *Service) SetHostProvider(provider HostProvider) {
	s.hostProvider = provider
}

func (s *Service) SetClusterMatcher(matcher ClusterMatcher) {
	s.clusterMatcher = matcher
}

func (s *Service) DiscoverProcesses(ctx context.Context, hostID uint) (*ProcessDiscoveryResult, error) {
	if s.hostProvider == nil {
		return nil, errors.New(locale.Pick(ctx, "主机提供者未配置", "host provider not configured"))
	}
	if s.agentDiscoverer == nil {
		return nil, errors.New(locale.Pick(ctx, "Agent 发现器未配置", "agent discoverer not configured"))
	}

	host, err := s.hostProvider.GetHostByID(ctx, hostID)
	if err != nil {
		return nil, ErrHostNotFound
	}

	if host.AgentID == "" {
		return nil, ErrAgentNotInstalled
	}
	if host.AgentStatus != "installed" && host.AgentStatus != "online" {
		return nil, ErrAgentOffline
	}

	log.Printf("[Discovery] Discovering processes on host %d (%s)", hostID, host.Name)

	processes, err := s.agentDiscoverer.DiscoverProcesses(ctx, host.AgentID)
	if err != nil {
		log.Printf("[Discovery] Process discovery failed on host %d: %v", hostID, err)
		return nil, ErrDiscoveryFailed
	}

	result := &ProcessDiscoveryResult{
		Success:   true,
		Message:   locale.Pick(ctx, "进程发现完成", "process discovery completed"),
		Processes: processes,
	}

	log.Printf("[Discovery] Found %d processes on host %d", len(processes), hostID)

	return result, nil
}

func (s *Service) TriggerDiscovery(ctx context.Context, hostID uint) (*DiscoveryResult, error) {
	if s.hostProvider == nil {
		return nil, errors.New(locale.Pick(ctx, "主机提供者未配置", "host provider not configured"))
	}
	if s.agentDiscoverer == nil {
		return nil, errors.New(locale.Pick(ctx, "Agent 发现器未配置", "agent discoverer not configured"))
	}

	host, err := s.hostProvider.GetHostByID(ctx, hostID)
	if err != nil {
		return nil, ErrHostNotFound
	}

	if host.AgentID == "" {
		return nil, ErrAgentNotInstalled
	}
	if host.AgentStatus != "installed" && host.AgentStatus != "online" {
		return nil, ErrAgentOffline
	}

	log.Printf("[Discovery] Triggering discovery on host %d (%s)", hostID, host.Name)

	clusters, err := s.agentDiscoverer.TriggerDiscovery(ctx, host.AgentID)
	if err != nil {
		log.Printf("[Discovery] Discovery failed on host %d: %v", hostID, err)
		return nil, ErrDiscoveryFailed
	}

	result := &DiscoveryResult{
		Success:  true,
		Message:  locale.Pick(ctx, "发现完成", "discovery completed"),
		Clusters: clusters,
	}

	if s.clusterMatcher != nil {
		for _, cluster := range clusters {
			clusterID, _, found, err := s.clusterMatcher.FindClusterByInstallDir(ctx, hostID, cluster.InstallDir)
			if err != nil {
				log.Printf("[Discovery] Error matching cluster: %v", err)
				continue
			}
			if found {
				cluster.IsNew = false
				cluster.ExistingID = clusterID
				result.ExistCount++
			} else {
				cluster.IsNew = true
				result.NewCount++
			}
		}
	} else {
		for _, cluster := range clusters {
			cluster.IsNew = true
		}
		result.NewCount = len(clusters)
	}

	log.Printf("[Discovery] Found %d clusters on host %d: %d new, %d existing", len(clusters), hostID, result.NewCount, result.ExistCount)

	return result, nil
}

func (s *Service) ConfirmDiscovery(ctx context.Context, req *ConfirmDiscoveryRequest) ([]uint, error) {
	if s.hostProvider == nil || s.clusterMatcher == nil {
		return nil, errors.New(locale.Pick(ctx, "服务未完全配置", "service not fully configured"))
	}

	host, err := s.hostProvider.GetHostByID(ctx, req.HostID)
	if err != nil {
		return nil, ErrHostNotFound
	}

	result, err := s.TriggerDiscovery(ctx, req.HostID)
	if err != nil {
		return nil, err
	}

	var env string
	if strings.TrimSpace(req.Environment) != "" {
		env, err = environment.ParseResource(req.Environment)
		if err != nil {
			return nil, err
		}
	} else {
		hostEnv, hostErr := environment.Parse(host.Environment)
		if hostErr == nil && hostEnv != "" {
			env = hostEnv
		} else {
			env = environment.Default
		}
	}
	var createdIDs []uint
	for _, cluster := range result.Clusters {
		shouldImport := false
		for _, installDir := range req.InstallDirs {
			if cluster.InstallDir == installDir {
				shouldImport = true
				break
			}
		}
		if !shouldImport {
			continue
		}

		if !cluster.IsNew {
			log.Printf("[Discovery] Cluster at %s already exists (ID: %d)", cluster.InstallDir, cluster.ExistingID)
			continue
		}

		if req.JavaHomes != nil {
			if home, ok := req.JavaHomes[cluster.InstallDir]; ok {
				cluster.JavaHome = home
				for _, n := range cluster.Nodes {
					if n != nil {
						n.JavaHome = home
					}
				}
			}
		}
		cluster.Environment = env
		clusterID, err := s.clusterMatcher.CreateClusterFromDiscovery(ctx, host.ID, cluster)
		if err != nil {
			log.Printf("[Discovery] Failed to create cluster from %s: %v", cluster.InstallDir, err)
			continue
		}

		createdIDs = append(createdIDs, clusterID)
		log.Printf("[Discovery] Created cluster %d from %s", clusterID, cluster.InstallDir)
	}

	return createdIDs, nil
}

func (s *Service) ProcessDiscoveryResult(ctx context.Context, hostID uint, clusters []*DiscoveredCluster) error {
	if s.clusterMatcher == nil {
		return nil
	}

	for _, cluster := range clusters {
		_, nodeID, found, err := s.clusterMatcher.FindClusterByInstallDir(ctx, hostID, cluster.InstallDir)
		if err != nil {
			log.Printf("[Discovery] Error finding cluster: %v", err)
			continue
		}

		if !found {
			continue
		}

		for _, node := range cluster.Nodes {
			if err := s.clusterMatcher.UpdateNodeFromDiscovery(ctx, nodeID, node); err != nil {
				log.Printf("[Discovery] Error updating node %d: %v", nodeID, err)
			}
		}
	}

	return nil
}
