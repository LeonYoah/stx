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

package dashboard

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/LeonYoah/stx/internal/apps/audit"
	"github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/apps/host"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/LeonYoah/stx/internal/pkg/timex"
)

type OverviewClusterStatusProvider interface {
	GetStatus(ctx context.Context, clusterID uint) (*cluster.ClusterStatusInfo, error)
}

type OverviewService struct {
	hostRepo         *host.Repository
	clusterRepo      *cluster.Repository
	auditRepo        *audit.Repository
	clusterStatus    OverviewClusterStatusProvider
	heartbeatTimeout time.Duration
	processStartedAt time.Time
}

func NewOverviewService(hostRepo *host.Repository, clusterRepo *cluster.Repository, auditRepo *audit.Repository, heartbeatTimeout time.Duration, processStartedAt time.Time) *OverviewService {
	return &OverviewService{
		hostRepo:         hostRepo,
		clusterRepo:      clusterRepo,
		auditRepo:        auditRepo,
		heartbeatTimeout: heartbeatTimeout,
		processStartedAt: processStartedAt,
	}
}

func (s *OverviewService) SetClusterStatusProvider(provider OverviewClusterStatusProvider) {
	s.clusterStatus = provider
}

type k8sClusterOverviewSnapshot struct {
	status       cluster.ClusterStatus
	healthStatus cluster.HealthStatus
	totalNodes   int
	onlineNodes  int
	runningNodes int
	stoppedNodes int
	errorNodes   int
	masterNodes  int
	workerNodes  int
}

func isRuntimeDashboardCluster(c *cluster.Cluster) bool {
	if c == nil {
		return false
	}
	caps := c.Capabilities()
	return caps.CountsAsRuntimeCluster && caps.HasPersistentNodes
}

func k8sClusterHostID(c *cluster.Cluster) uint {
	hostID, _, _ := cluster.ResolveK8sHostAndNamespace(c)
	return hostID
}

func k8sSessionExpectedCounts(cfg *k8s.SessionConfig) (total, master, worker int) {
	if cfg == nil {
		return 0, 0, 0
	}
	if cfg.IsHybrid() {
		n := cfg.HybridReplicas
		if n < 0 {
			n = 0
		}
		return n, n, n
	}
	m := cfg.MasterReplicas
	if m < 0 {
		m = 0
	}
	w := cfg.WorkerReplicas
	if w < 0 {
		w = 0
	}
	return m + w, m, w
}

func (s *OverviewService) resolveK8sClusterOverview(ctx context.Context, c *cluster.Cluster) k8sClusterOverviewSnapshot {
	snap := k8sClusterOverviewSnapshot{
		status:       c.Status,
		healthStatus: cluster.HealthStatusUnknown,
	}
	if !c.Capabilities().HasPersistentNodes {
		return snap
	}
	cfg := c.K8sSessionConfig()
	if s.clusterStatus != nil {
		if status, err := s.clusterStatus.GetStatus(ctx, c.ID); err == nil && status != nil {
			if status.Status != "" {
				snap.status = status.Status
			}
			snap.healthStatus = status.HealthStatus
			snap.totalNodes = status.TotalNodes
			snap.onlineNodes = status.OnlineNodes
			snap.runningNodes = status.RunningNodes
			if len(status.Nodes) > 0 {
				tmp := &ClusterSummary{}
				for _, node := range status.Nodes {
					if node == nil {
						continue
					}
					countNodeRole(tmp, node.Role)
					switch node.Status {
					case cluster.NodeStatusStopped:
						snap.stoppedNodes++
					case cluster.NodeStatusError:
						snap.errorNodes++
					}
				}
				snap.masterNodes = tmp.MasterNodes
				snap.workerNodes = tmp.WorkerNodes
			} else {
				_, snap.masterNodes, snap.workerNodes = k8sSessionExpectedCounts(cfg)
				if status.OfflineNodes > 0 {
					if snap.status == cluster.ClusterStatusStopped {
						snap.stoppedNodes = status.OfflineNodes
					} else if snap.healthStatus == cluster.HealthStatusUnhealthy {
						snap.errorNodes = status.OfflineNodes
					}
				}
			}
			return snap
		}
	}

	total, master, worker := k8sSessionExpectedCounts(cfg)
	snap.totalNodes = total
	snap.masterNodes = master
	snap.workerNodes = worker

	hostOnline := false
	if hid := k8sClusterHostID(c); hid > 0 && s.hostRepo != nil {
		if h, err := s.hostRepo.GetByID(ctx, hid); err == nil && h != nil {
			hostOnline = h.IsOnlineWithSince(s.heartbeatTimeout, s.processStartedAt)
		}
	}

	switch c.Status {
	case cluster.ClusterStatusRunning:
		if hostOnline {
			snap.healthStatus = cluster.HealthStatusUnknown
		} else {
			snap.healthStatus = cluster.HealthStatusUnhealthy
		}
	case cluster.ClusterStatusStopped:
		snap.stoppedNodes = total
	case cluster.ClusterStatusError:
		snap.errorNodes = total
		snap.healthStatus = cluster.HealthStatusUnhealthy
	}
	return snap
}

func (s *OverviewService) buildOverviewStats(ctx context.Context, hosts []*host.Host, clusters []*cluster.Cluster) *OverviewStats {
	stats := &OverviewStats{
		TotalHosts: len(hosts),
	}
	hostOnline := make(map[uint]bool, len(hosts))
	for _, h := range hosts {
		if h == nil {
			continue
		}
		online := h.IsOnlineWithSince(s.heartbeatTimeout, s.processStartedAt)
		hostOnline[h.ID] = online
		if online {
			stats.OnlineHosts++
		}
		if h.AgentStatus == host.AgentStatusInstalled {
			stats.TotalAgents++
			if online {
				stats.OnlineAgents++
			}
		}
	}

	for _, c := range clusters {
		if !isRuntimeDashboardCluster(c) {
			continue
		}
		stats.TotalClusters++
		if c.Capabilities().IsKubernetes {
			snap := s.resolveK8sClusterOverview(ctx, c)
			stats.TotalNodes += snap.totalNodes
			stats.RunningNodes += snap.runningNodes
			stats.StoppedNodes += snap.stoppedNodes
			stats.ErrorNodes += snap.errorNodes
			switch snap.status {
			case cluster.ClusterStatusRunning:
				if snap.healthStatus == cluster.HealthStatusHealthy || (snap.healthStatus != cluster.HealthStatusUnhealthy && snap.onlineNodes > 0) {
					stats.RunningClusters++
				} else if snap.healthStatus == cluster.HealthStatusUnhealthy {
					stats.ErrorClusters++
				}
			case cluster.ClusterStatusStopped:
				stats.StoppedClusters++
			case cluster.ClusterStatusError:
				stats.ErrorClusters++
			}
			continue
		}

		stats.TotalNodes += len(c.Nodes)
		clusterHasOnlineNode := false
		for _, n := range c.Nodes {
			online := hostOnline[n.HostID]
			if online {
				clusterHasOnlineNode = true
			}
			switch n.Status {
			case cluster.NodeStatusRunning:
				if online {
					stats.RunningNodes++
				}
			case cluster.NodeStatusStopped:
				stats.StoppedNodes++
			case cluster.NodeStatusError:
				stats.ErrorNodes++
			}
		}
		switch c.Status {
		case cluster.ClusterStatusRunning:
			if clusterHasOnlineNode {
				stats.RunningClusters++
			}
		case cluster.ClusterStatusStopped:
			stats.StoppedClusters++
		case cluster.ClusterStatusError:
			stats.ErrorClusters++
		}
	}

	return stats
}

func (s *OverviewService) GetOverviewStats(ctx context.Context) (*OverviewStats, error) {
	hosts, _, err := s.hostRepo.List(ctx, &host.HostFilter{PageSize: 1000}, s.heartbeatTimeout, s.processStartedAt)
	if err != nil {
		return nil, err
	}
	clusters, _, err := s.clusterRepo.List(ctx, &cluster.ClusterFilter{PageSize: 1000})
	if err != nil {
		return nil, err
	}
	return s.buildOverviewStats(ctx, hosts, clusters), nil
}

func (s *OverviewService) buildClusterSummaries(ctx context.Context, clusters []*cluster.Cluster, hostOnline map[uint]bool, limit int) []*ClusterSummary {
	if limit <= 0 {
		limit = 5
	}
	ordered := make([]*cluster.Cluster, 0, len(clusters))
	for _, c := range clusters {
		if isRuntimeDashboardCluster(c) {
			ordered = append(ordered, c)
		}
	}
	sort.SliceStable(ordered, func(i, j int) bool {
		return environmentPriority(ordered[i].Environment) < environmentPriority(ordered[j].Environment)
	})
	summaries := make([]*ClusterSummary, 0, limit)
	for _, c := range ordered {
		if len(summaries) >= limit {
			break
		}
		if c.Capabilities().IsKubernetes {
			snap := s.resolveK8sClusterOverview(ctx, c)
			status := string(snap.status)
			if snap.healthStatus == cluster.HealthStatusUnhealthy {
				status = "unhealthy"
			} else if snap.healthStatus == cluster.HealthStatusUnknown {
				status = "unknown"
			}
			summaries = append(summaries, &ClusterSummary{
				ID:             c.ID,
				Name:           c.Name,
				Environment:    normalizeStoredEnvironment(c.Environment),
				Status:         status,
				DeploymentMode: string(c.DeploymentMode),
				TotalNodes:     snap.totalNodes,
				MasterNodes:    snap.masterNodes,
				WorkerNodes:    snap.workerNodes,
				RunningNodes:   snap.runningNodes,
				OnlineNodes:    snap.onlineNodes,
			})
			continue
		}

		summary := &ClusterSummary{
			ID:             c.ID,
			Name:           c.Name,
			Environment:    normalizeStoredEnvironment(c.Environment),
			Status:         string(c.Status),
			DeploymentMode: string(c.DeploymentMode),
			TotalNodes:     len(c.Nodes),
		}

		for _, n := range c.Nodes {
			countNodeRole(summary, n.Role)
			online := hostOnline[n.HostID]
			if online {
				summary.OnlineNodes++
			}
			if n.Status == cluster.NodeStatusRunning && online {
				summary.RunningNodes++
			}
		}
		if c.Status == cluster.ClusterStatusRunning && summary.OnlineNodes == 0 {
			summary.Status = "unhealthy"
		}

		summaries = append(summaries, summary)
	}
	return summaries
}

func (s *OverviewService) GetClusterSummaries(ctx context.Context, limit int) ([]*ClusterSummary, error) {
	if limit <= 0 {
		limit = 5
	}

	clusters, _, err := s.clusterRepo.List(ctx, &cluster.ClusterFilter{PageSize: 1000})
	if err != nil {
		return nil, err
	}

	hostIDs := make([]uint, 0)
	for _, c := range clusters {
		if !isRuntimeDashboardCluster(c) || c.Capabilities().IsKubernetes {
			continue
		}
		for _, n := range c.Nodes {
			hostIDs = append(hostIDs, n.HostID)
		}
	}
	hostOnline := make(map[uint]bool, len(hostIDs))
	if len(hostIDs) > 0 {
		if hosts, err := s.hostRepo.GetByIDs(ctx, hostIDs); err == nil {
			for _, h := range hosts {
				if h != nil {
					hostOnline[h.ID] = h.IsOnlineWithSince(s.heartbeatTimeout, s.processStartedAt)
				}
			}
		}
	}

	return s.buildClusterSummaries(ctx, clusters, hostOnline, limit), nil
}

func (s *OverviewService) buildHostSummaries(ctx context.Context, hosts []*host.Host, clusters []*cluster.Cluster, limit int) []*HostSummary {
	if limit <= 0 {
		limit = 5
	}
	if len(hosts) > limit {
		hosts = hosts[:limit]
	}

	hostNodeCount := make(map[uint]int)
	for _, c := range clusters {
		if !isRuntimeDashboardCluster(c) {
			continue
		}
		if c.Capabilities().IsKubernetes {
			if hid := k8sClusterHostID(c); hid > 0 {
				snap := s.resolveK8sClusterOverview(ctx, c)
				hostNodeCount[hid] += snap.totalNodes
			}
			continue
		}
		for _, n := range c.Nodes {
			hostNodeCount[n.HostID]++
		}
	}

	summaries := make([]*HostSummary, 0, len(hosts))
	for _, h := range hosts {
		summaries = append(summaries, &HostSummary{
			ID:          h.ID,
			Name:        h.Name,
			Environment: normalizeStoredEnvironment(h.Environment),
			IPAddress:   h.IPAddress,
			IsOnline:    h.IsOnlineWithSince(s.heartbeatTimeout, s.processStartedAt),
			AgentStatus: string(h.AgentStatus),
			NodeCount:   hostNodeCount[h.ID],
		})
	}
	return summaries
}

func (s *OverviewService) GetHostSummaries(ctx context.Context, limit int) ([]*HostSummary, error) {
	if limit <= 0 {
		limit = 5
	}

	hosts, _, err := s.hostRepo.List(ctx, &host.HostFilter{PageSize: limit}, s.heartbeatTimeout, s.processStartedAt)
	if err != nil {
		return nil, err
	}

	clusters, _, _ := s.clusterRepo.List(ctx, &cluster.ClusterFilter{PageSize: 1000})
	return s.buildHostSummaries(ctx, hosts, clusters, limit), nil
}

func (s *OverviewService) GetRecentActivities(ctx context.Context, limit int) ([]*RecentActivity, error) {
	if limit <= 0 {
		limit = 10
	}

	if s.auditRepo == nil {
		return []*RecentActivity{}, nil
	}

	logs, _, err := s.auditRepo.ListAuditLogs(ctx, &audit.AuditLogFilter{PageSize: limit})
	if err != nil {
		return nil, err
	}

	activities := make([]*RecentActivity, 0, len(logs))
	for _, log := range logs {
		activityType := "info"
		if log.Action == "create" || log.Action == "start" {
			activityType = "success"
		} else if log.Action == "delete" || log.Action == "stop" {
			activityType = "warning"
		}

		operator := strings.TrimSpace(log.Username)
		if operator == "" {
			operator = "system"
		}
		source := strings.TrimSpace(log.ClientType)
		if source == "" {
			source = "system"
		}
		action := strings.TrimSpace(log.Action)
		if action == "" {
			action = "-"
		}

		activities = append(activities, &RecentActivity{
			ID:        log.ID,
			Type:      activityType,
			Operator:  operator,
			Source:    source,
			Action:    action,
			Message:   operator + " · " + source + " · " + action,
			Timestamp: timex.FormatAPI(log.CreatedAt),
		})
	}

	return activities, nil
}

func (s *OverviewService) GetOverviewData(ctx context.Context) (*OverviewData, error) {
	hosts, _, err := s.hostRepo.List(ctx, &host.HostFilter{PageSize: 1000}, s.heartbeatTimeout, s.processStartedAt)
	if err != nil {
		return nil, err
	}
	clusters, _, err := s.clusterRepo.List(ctx, &cluster.ClusterFilter{PageSize: 1000})
	if err != nil {
		return nil, err
	}

	hostOnline := make(map[uint]bool, len(hosts))
	for _, h := range hosts {
		if h != nil {
			hostOnline[h.ID] = h.IsOnlineWithSince(s.heartbeatTimeout, s.processStartedAt)
		}
	}

	stats := s.buildOverviewStats(ctx, hosts, clusters)
	clusterSummaries := s.buildClusterSummaries(ctx, clusters, hostOnline, 5)
	hostSummaries := s.buildHostSummaries(ctx, hosts, clusters, 5)

	recentActivities, err := s.GetRecentActivities(ctx, 10)
	if err != nil {
		return nil, err
	}

	return &OverviewData{
		Stats:            stats,
		ClusterSummaries: clusterSummaries,
		HostSummaries:    hostSummaries,
		RecentActivities: recentActivities,
	}, nil
}

func countNodeRole(summary *ClusterSummary, role cluster.NodeRole) {
	switch role {
	case cluster.NodeRoleMaster:
		summary.MasterNodes++
	case cluster.NodeRoleMasterWorker:
		summary.MasterNodes++
		summary.WorkerNodes++
	default:
		summary.WorkerNodes++
	}
}
