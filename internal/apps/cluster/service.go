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
	"fmt"
	"io"
	"log"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/LeonYoah/stx/internal/apps/audit"
	appconfig "github.com/LeonYoah/stx/internal/apps/config"
	installerapp "github.com/LeonYoah/stx/internal/apps/installer"
	"github.com/LeonYoah/stx/internal/apps/javaruntime"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/environment"
	"github.com/LeonYoah/stx/internal/pkg/infra"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/LeonYoah/stx/internal/pkg/locale"
	"github.com/LeonYoah/stx/internal/processidentity"
	"github.com/LeonYoah/stx/internal/seatunnel"
)

type HealthStatus string

const (
	HealthStatusHealthy   HealthStatus = "healthy"
	HealthStatusUnhealthy HealthStatus = "unhealthy"
	HealthStatusUnknown   HealthStatus = "unknown"
)

type HostInfo struct {
	ID                       uint
	Name                     string
	HostType                 string
	Environment              string
	IPAddress                string
	AgentID                  string
	AgentStatus              string
	LastHeartbeat            *time.Time
	ProcessStartedAt         *time.Time
	DiskUsage                float64
	Timezone                 string
	K8sNamespace             string
	K8sDefaultServiceAccount string
	K8sAccessMode            string
}

func (h *HostInfo) IsOnline(timeout time.Duration) bool {
	if h.LastHeartbeat == nil {
		return false
	}
	if h.ProcessStartedAt != nil && !h.LastHeartbeat.After(*h.ProcessStartedAt) {
		return false
	}
	return time.Since(*h.LastHeartbeat) <= timeout
}

type HostProvider interface {
	GetHostByID(ctx context.Context, id uint) (*HostInfo, error)
}

type BatchHostProvider interface {
	GetHostsByIDs(ctx context.Context, ids []uint) (map[uint]*HostInfo, error)
}

type ClusterHealthReasonCode string

const (
	ClusterHealthReasonNodeOffline       ClusterHealthReasonCode = "node_offline"
	ClusterHealthReasonProcessNotRunning ClusterHealthReasonCode = "process_not_running"
	ClusterHealthReasonMemberSplitBrain  ClusterHealthReasonCode = "member_split_brain"
	ClusterHealthReasonEngineNotReady    ClusterHealthReasonCode = "engine_not_ready"
	ClusterHealthReasonProxyUnhealthy    ClusterHealthReasonCode = "proxy_unhealthy"
	ClusterHealthReasonK8sPodsStarting   ClusterHealthReasonCode = "k8s_pods_starting"
	ClusterHealthReasonK8sPodsNotReady   ClusterHealthReasonCode = "k8s_pods_not_ready"
	ClusterHealthReasonK8sBootFailed     ClusterHealthReasonCode = "k8s_boot_failed"
)

type ClusterHealthReason struct {
	Code            ClusterHealthReasonCode `json:"code"`
	Node            string                  `json:"node,omitempty"`
	Status          string                  `json:"status,omitempty"`
	ObservedMembers int                     `json:"observed_members,omitempty"`
	ExpectedMembers int                     `json:"expected_members,omitempty"`
	Detail          string                  `json:"detail,omitempty"`
	NodeID          uint                    `json:"node_id,omitempty"`
	MetricsPort     int                     `json:"metrics_port,omitempty"`
	MetricsPath     string                  `json:"metrics_path,omitempty"`
}

type ClusterStatusInfo struct {
	ClusterID           uint                  `json:"cluster_id"`
	ClusterName         string                `json:"cluster_name"`
	Status              ClusterStatus         `json:"status"`
	HealthStatus        HealthStatus          `json:"health_status"`
	TotalNodes          int                   `json:"total_nodes"`
	OnlineNodes         int                   `json:"online_nodes"`
	OfflineNodes        int                   `json:"offline_nodes"`
	RunningNodes        int                   `json:"running_nodes"`
	HealthReasons       []string              `json:"health_reasons,omitempty"`
	HealthReasonDetails []ClusterHealthReason `json:"health_reason_details,omitempty"`
	Nodes               []*NodeStatusInfo     `json:"nodes"`
}

type NodeStatusInfo struct {
	NodeID          uint       `json:"node_id"`
	HostID          uint       `json:"host_id"`
	HostName        string     `json:"host_name"`
	HostEnvironment string     `json:"host_environment"`
	HostIP          string     `json:"host_ip"`
	Role            NodeRole   `json:"role"`
	Status          NodeStatus `json:"status"`
	IsOnline        bool       `json:"is_online"`
	ProcessPID      int        `json:"process_pid"`
	MemberCount     *int       `json:"member_count,omitempty"`
	WaitingReason   string     `json:"waiting_reason,omitempty"`
	Restarts        int32      `json:"restarts,omitempty"`
}

type OperationType string

const (
	OperationStart   OperationType = "start"
	OperationStop    OperationType = "stop"
	OperationRestart OperationType = "restart"
)

type OperationResult struct {
	ClusterID   uint                   `json:"cluster_id"`
	Operation   OperationType          `json:"operation"`
	Success     bool                   `json:"success"`
	Message     string                 `json:"message"`
	NodeResults []*NodeOperationResult `json:"node_results"`
}

type NodeOperationResult struct {
	NodeID   uint   `json:"node_id"`
	HostID   uint   `json:"host_id"`
	HostName string `json:"host_name"`
	Success  bool   `json:"success"`
	Message  string `json:"message"`
}

type AgentCommandSender interface {
	SendCommand(ctx context.Context, agentID string, commandType string, params map[string]string) (bool, string, error)
}

type ConfigAgentClient interface {
	PullConfig(ctx context.Context, hostID uint, installDir string, configType appconfig.ConfigType) (string, error)
	PushConfig(ctx context.Context, hostID uint, installDir string, configType appconfig.ConfigType, content string) error
}

type Service struct {
	repo                     *Repository
	hostProvider             HostProvider
	heartbeatTimeout         time.Duration
	assetBaseURL             string
	assetBaseURLProvider     func(context.Context) string
	agentSender              AgentCommandSender
	configAgentClient        ConfigAgentClient
	runtimeConfigStore       runtimeConfigStore
	onBeforeClusterDelete    func(context.Context, uint)
	onClusterTopologyChanged func(context.Context, uint)
	onNodeRecordRemoved      func(context.Context, uint, *ClusterNode)
	monitorPusher            ClusterMonitorPusher
	memberListReconciler     MemberListReconciler
	memberProbes             memberProbeCache
	engineProbes             engineProbeCache
	memberGraceUntil         sync.Map
	k8sManager               *k8s.ClientManager
	k8sEventChannelEnabler   K8sEventChannelEnabler
	k8sJarLoader             k8s.ProxyJarLoader
	k8sPreviewSinkJarLoader  k8s.PreviewSinkJarLoader
	k8sHostTypeChecker       K8sHostTypeChecker
}

type ServiceConfig struct {
	HeartbeatTimeout     time.Duration
	AssetBaseURL         string
	AssetBaseURLProvider func(context.Context) string
}

type K8sEventChannelSettings struct {
	CallbackURL       string
	AuthToken         string
	ReportNonTerminal bool
}

type K8sEventChannelEnabler interface {
	EnableEventChannelForK8sDeploy(ctx context.Context, clusterID uint, version string, callbackURL string) error
}

type K8sEventChannelPreparer interface {
	PrepareEventChannelForK8sDeploy(ctx context.Context, clusterID uint, version string, callbackURL string) (*K8sEventChannelSettings, error)
}

func (s *Service) SetK8sEventChannelEnabler(enabler K8sEventChannelEnabler) {
	s.k8sEventChannelEnabler = enabler
}

func NewService(repo *Repository, hostProvider HostProvider, cfg *ServiceConfig) *Service {
	timeout := 30 * time.Second
	assetBase := ""
	var assetBaseProvider func(context.Context) string
	if cfg != nil {
		if cfg.HeartbeatTimeout > 0 {
			timeout = cfg.HeartbeatTimeout
		}
		assetBase = strings.TrimSpace(cfg.AssetBaseURL)
		assetBaseProvider = cfg.AssetBaseURLProvider
	}

	return &Service{
		repo:                 repo,
		hostProvider:         hostProvider,
		heartbeatTimeout:     timeout,
		assetBaseURL:         assetBase,
		assetBaseURLProvider: assetBaseProvider,
	}
}

func (s *Service) resolveAssetBaseURL(ctx context.Context) string {
	if s.assetBaseURLProvider != nil {
		if dynamic := strings.TrimRight(strings.TrimSpace(s.assetBaseURLProvider(ctx)), "/"); dynamic != "" {
			return dynamic
		}
	}
	return strings.TrimRight(strings.TrimSpace(s.assetBaseURL), "/")
}

func (s *Service) SetAgentCommandSender(sender AgentCommandSender) {
	s.agentSender = sender
}

func (s *Service) SetConfigAgentClient(client ConfigAgentClient) {
	s.configAgentClient = client
}

func (s *Service) SetOnBeforeClusterDelete(fn func(context.Context, uint)) {
	s.onBeforeClusterDelete = fn
}

func (s *Service) SetOnNodeRecordRemoved(fn func(context.Context, uint, *ClusterNode)) {
	s.onNodeRecordRemoved = fn
}

func (s *Service) SetOnClusterTopologyChanged(fn func(context.Context, uint)) {
	s.onClusterTopologyChanged = fn
}

func (s *Service) SetMonitorPusher(pusher ClusterMonitorPusher) {
	s.monitorPusher = pusher
}

func (s *Service) SetMemberListReconciler(reconciler MemberListReconciler) {
	s.memberListReconciler = reconciler
}

func (s *Service) reconcileMemberList(ctx context.Context, clusterID uint) {
	if s.memberListReconciler == nil || clusterID == 0 {
		return
	}
	reconcileCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 60*time.Second)
	defer cancel()
	if err := s.memberListReconciler.ReconcileClusterMemberList(reconcileCtx, clusterID); err != nil {
		logger.WarnF(ctx, "Member-list reconcile after node change failed: cluster=%d, error=%v", clusterID, err)
	}
}

func (s *Service) pushMonitorConfigToHost(ctx context.Context, clusterID uint, hostID uint) {
	if s.monitorPusher == nil || clusterID == 0 || hostID == 0 {
		return
	}
	go func() {
		pushCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		if err := s.monitorPusher.PushClusterMonitorConfigToHost(pushCtx, clusterID, hostID); err != nil {
			logger.WarnF(pushCtx, "Failed to push node monitor config: cluster=%d, host=%d, error=%v", clusterID, hostID, err)
		}
	}()
}

func (s *Service) notifyClusterTopologyChanged(ctx context.Context, clusterID uint) {
	if s.onClusterTopologyChanged == nil {
		return
	}
	go func(parent context.Context) {
		hookCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		defer func() {
			if r := recover(); r != nil {
				logger.WarnF(parent, "[Cluster] topology change hook panic recovered: cluster=%d, panic=%v", clusterID, r)
			}
		}()
		s.onClusterTopologyChanged(hookCtx, clusterID)
	}(ctx)
}

func (s *Service) Create(ctx context.Context, req *CreateClusterRequest) (*Cluster, error) {
	return s.create(ctx, req, false)
}

func (s *Service) create(ctx context.Context, req *CreateClusterRequest, fromHostDiscovery bool) (*Cluster, error) {
	env, envErr := environment.ParseResource(req.Environment)
	if envErr != nil {
		return nil, envErr
	}
	if req.Name == "" {
		return nil, ErrClusterNameEmpty
	}

	if !isValidDeploymentMode(req.DeploymentMode) {
		return nil, ErrInvalidDeploymentMode
	}

	if !fromHostDiscovery && req.DeploymentMode == DeploymentModeSeparated && len(req.Nodes) > 0 {
		hasMaster := false
		hasWorker := false
		for _, nodeReq := range req.Nodes {
			role := strings.ToLower(strings.TrimSpace(nodeReq.Role))
			if role == "master" {
				hasMaster = true
			} else if role == "worker" {
				hasWorker = true
			}
		}
		if !hasMaster || !hasWorker {
			return nil, ErrSeparatedClusterRequiresMasterAndWorker
		}
	}

	installDir := req.InstallDir
	if installDir == "" && len(req.Nodes) > 0 {
		installDir = req.Nodes[0].InstallDir
	}

	clusterConfig := req.Config
	if clusterConfig == nil {
		clusterConfig = make(ClusterConfig)
	}
	if clusterConfig.GetPortConfig() == nil && len(req.Nodes) > 0 {
		portCfg := &ClusterPortConfig{}
		for _, n := range req.Nodes {
			role := strings.ToLower(strings.TrimSpace(n.Role))
			if role == "master" || role == "hybrid" {
				if n.HazelcastPort > 0 && portCfg.MasterHazelcastPort == 0 {
					portCfg.MasterHazelcastPort = n.HazelcastPort
				}
				if portCfg.MasterAPIPort == 0 && validateRequiredPort(n.APIPort, ErrInvalidAPIPort) == nil {
					portCfg.MasterAPIPort = n.APIPort
				}
			}
			if role == "worker" {
				if n.HazelcastPort > 0 && portCfg.WorkerPort == 0 {
					portCfg.WorkerPort = n.HazelcastPort
				}
			}
		}
		if portCfg.HasValues() {
			clusterConfig["ports"] = portCfg
		}
	}

	proxyCfg := clusterConfig.GetSTXJavaProxyConfig()
	portCfg := clusterConfig.GetPortConfig()
	if portCfg != nil && proxyCfg != nil && proxyCfg.Port > 0 && portCfg.JavaProxyPort == 0 {
		portCfg.JavaProxyPort = proxyCfg.Port
		clusterConfig["ports"] = portCfg
	} else if portCfg != nil && proxyCfg == nil && portCfg.JavaProxyPort > 0 {
		clusterConfig["stx_java_proxy"] = map[string]interface{}{
			"port": portCfg.JavaProxyPort,
		}
	} else if portCfg == nil && proxyCfg != nil && proxyCfg.Port > 0 {
		clusterConfig["ports"] = &ClusterPortConfig{
			JavaProxyPort: proxyCfg.Port,
		}
	}

	clusterCode := strings.TrimSpace(req.ClusterCode)
	if clusterCode == "" && len(req.Nodes) > 0 {
		for _, n := range req.Nodes {
			if strings.TrimSpace(n.ClusterName) != "" {
				clusterCode = SanitizeClusterCode(n.ClusterName, 0)
				break
			}
		}
	}
	if clusterCode == "" && installDir != "" {
		if localName := TryExtractClusterNameFromLocalInstallDir(installDir); localName != "" {
			clusterCode = SanitizeClusterCode(localName, 0)
		}
	}
	if clusterCode != "" {
		clusterCode = SanitizeClusterCode(clusterCode, 0)
	} else {
		clusterCode = SanitizeClusterCode(req.Name, 0)
	}

	cluster := &Cluster{
		Environment:    env,
		Name:           req.Name,
		ClusterCode:    clusterCode,
		Description:    req.Description,
		DeploymentMode: req.DeploymentMode,
		Version:        req.Version,
		Status:         ClusterStatusCreated,
		InstallDir:     installDir,
		Config:         clusterConfig,
	}

	if err := s.repo.Create(ctx, cluster); err != nil {
		return nil, err
	}

	if cluster.ClusterCode == "stxcluster" && cluster.ID > 0 {
		cluster.ClusterCode = fmt.Sprintf("stxcluster%d", cluster.ID)
		_ = s.repo.Update(ctx, cluster)
	}

	if len(req.Nodes) > 0 {
		logger.InfoF(ctx, "[Cluster] Auto-creating %d nodes from discovery for cluster %s", len(req.Nodes), cluster.Name)

		for _, nodeReq := range req.Nodes {
			var role NodeRole
			switch nodeReq.Role {
			case "master":
				role = NodeRoleMaster
			case "worker":
				role = NodeRoleWorker
			case "hybrid":
				role = NodeRoleMasterWorker
			default:
				role = NodeRoleMasterWorker
			}

			hazelcastPort, apiPort, workerPort := GetDefaultPorts(role, req.DeploymentMode)
			if nodeReq.HazelcastPort > 0 {
				hazelcastPort = nodeReq.HazelcastPort
			}
			if validateRequiredPort(nodeReq.APIPort, ErrInvalidAPIPort) == nil {
				apiPort = nodeReq.APIPort
			}

			addNodeReq := &AddNodeRequest{
				HostID:        nodeReq.HostID,
				Role:          role,
				InstallDir:    nodeReq.InstallDir,
				HazelcastPort: hazelcastPort,
				APIPort:       apiPort,
				WorkerPort:    workerPort,
				JavaHome:      nodeReq.JavaHome,
				SkipPrecheck:  true,
			}

			createdNode, err := s.AddNode(ctx, cluster.ID, addNodeReq)
			if err != nil {
				logger.ErrorF(ctx, "[Cluster] Failed to auto-create node for host %d: %v", nodeReq.HostID, err)
			} else {
				if nodeReq.PID > 0 && createdNode != nil {
					_ = s.repo.UpdateNodeProcess(ctx, createdNode.ID, nodeReq.PID, "running")
					_ = s.repo.UpdateNodeStatus(ctx, createdNode.ID, NodeStatusRunning)
					createdNode.ProcessPID = nodeReq.PID
					createdNode.Status = NodeStatusRunning
				}
				logger.InfoF(ctx, "[Cluster] Auto-created node: host_id=%d, role=%s, install_dir=%s, hazelcast_port=%d, api_port=%d, pid=%d / 自动创建节点: host_id=%d, role=%s, install_dir=%s, hazelcast_port=%d, api_port=%d, pid=%d",
					nodeReq.HostID, role, nodeReq.InstallDir, hazelcastPort, apiPort, nodeReq.PID, nodeReq.HostID, role, nodeReq.InstallDir, hazelcastPort, apiPort, nodeReq.PID)
			}
		}

		cluster, _ = s.repo.GetByID(ctx, cluster.ID, true)

		shouldAutoStartProxy := len(req.Nodes) > 0 && stxJavaProxyAutoStartEnabled(clusterConfig)
		if shouldAutoStartProxy && s.agentSender != nil && s.hostProvider != nil {
			go func(cid uint) {
				bgCtx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
				defer cancel()
				if _, err := s.StartSTXJavaProxy(bgCtx, cid); err != nil {
					logger.WarnF(bgCtx, "[Cluster] Auto-start stx-java-proxy on cluster %d registration failed: %v", cid, err)
				} else {
					logger.InfoF(bgCtx, "[Cluster] Auto-started stx-java-proxy for registered cluster %d", cid)
				}
			}(cluster.ID)
		}
	}

	s.notifyClusterTopologyChanged(ctx, cluster.ID)

	return cluster, nil
}

func (s *Service) Get(ctx context.Context, id uint) (*Cluster, error) {
	s.updateClusterStatusFromNodes(ctx, id)

	return s.repo.GetByID(ctx, id, true)
}

func (s *Service) GetClusterVersion(ctx context.Context, clusterID uint) (string, error) {
	cluster, err := s.repo.GetByID(ctx, clusterID, false)
	if err != nil {
		return "", err
	}
	return cluster.Version, nil
}

func (s *Service) GetClusterEnvironment(ctx context.Context, clusterID uint) (string, error) {
	cluster, err := s.repo.GetByID(ctx, clusterID, false)
	if err != nil {
		return "", err
	}
	return cluster.Environment, nil
}

func (s *Service) GetByName(ctx context.Context, name string) (*Cluster, error) {
	return s.repo.GetByName(ctx, name)
}

func (s *Service) resolveHostMap(ctx context.Context, hostIDs []uint) map[uint]*HostInfo {
	if s.hostProvider == nil || len(hostIDs) == 0 {
		return nil
	}
	if batchProvider, ok := s.hostProvider.(BatchHostProvider); ok {
		hosts, err := batchProvider.GetHostsByIDs(ctx, hostIDs)
		if err == nil {
			return hosts
		}
	}
	hosts := make(map[uint]*HostInfo, len(hostIDs))
	for _, id := range hostIDs {
		if id == 0 {
			continue
		}
		if _, seen := hosts[id]; seen {
			continue
		}
		if h, err := s.hostProvider.GetHostByID(ctx, id); err == nil && h != nil {
			hosts[id] = h
		}
	}
	return hosts
}

func deriveClusterStatusFromNodes(nodes []ClusterNode) (ClusterStatus, bool) {
	if len(nodes) == 0 {
		return "", false
	}
	runningCount := 0
	stoppedCount := 0
	errorCount := 0
	for _, node := range nodes {
		switch node.Status {
		case NodeStatusRunning:
			runningCount++
		case NodeStatusStopped:
			stoppedCount++
		case NodeStatusError:
			errorCount++
		}
	}
	switch {
	case errorCount > 0:
		return ClusterStatusError, true
	case runningCount == len(nodes):
		return ClusterStatusRunning, true
	case stoppedCount == len(nodes):
		return ClusterStatusStopped, true
	case runningCount > 0:
		return ClusterStatusRunning, true
	default:
		return ClusterStatusCreated, true
	}
}

func (s *Service) syncClusterStatusesFromLoadedNodes(ctx context.Context, clusters []*Cluster) bool {
	changed := false
	for _, c := range clusters {
		if c == nil || len(c.Nodes) == 0 {
			continue
		}
		newStatus, ok := deriveClusterStatusFromNodes(c.Nodes)
		if !ok || newStatus == c.Status {
			continue
		}
		if err := s.repo.UpdateStatusIfChanged(ctx, c.ID, newStatus); err == nil {
			c.Status = newStatus
			changed = true
		}
	}
	return changed
}

func (s *Service) List(ctx context.Context, filter *ClusterFilter) ([]*Cluster, int64, error) {
	clusters, total, err := s.repo.List(ctx, filter)
	if err != nil {
		return nil, 0, err
	}

	if s.syncClusterStatusesFromLoadedNodes(ctx, clusters) && filter != nil && filter.Status != "" {
		return s.repo.List(ctx, filter)
	}

	return clusters, total, nil
}

func (s *Service) ListWithInfo(ctx context.Context, filter *ClusterFilter) ([]*ClusterInfo, int64, error) {
	infos, total, _, err := s.ListWithInfoAndWarnings(ctx, filter)
	return infos, total, err
}

func (s *Service) ListWithInfoAndWarnings(ctx context.Context, filter *ClusterFilter) ([]*ClusterInfo, int64, []string, error) {
	clusters, total, warnings, err := s.repo.ListWithWarnings(ctx, filter)
	if err != nil {
		return nil, 0, nil, err
	}
	if s.syncClusterStatusesFromLoadedNodes(ctx, clusters) && filter != nil && filter.Status != "" {
		clusters, total, warnings, err = s.repo.ListWithWarnings(ctx, filter)
		if err != nil {
			return nil, 0, nil, err
		}
	}

	allHostIDs := make([]uint, 0)
	for _, c := range clusters {
		allHostIDs = append(allHostIDs, clusterHostIDs(c)...)
	}
	hostMap := s.resolveHostMap(ctx, allHostIDs)

	infos := make([]*ClusterInfo, len(clusters))
	for i, c := range clusters {
		infos[i] = s.clusterInfoWithLoadedCluster(ctx, c, hostMap)
	}

	return infos, total, warnings, nil
}

func (s *Service) GetByIDs(ctx context.Context, ids []uint) (map[uint]*Cluster, error) {
	clusters, err := s.repo.GetByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make(map[uint]*Cluster, len(clusters))
	for _, c := range clusters {
		if c != nil {
			out[c.ID] = c
		}
	}
	return out, nil
}

func (s *Service) GetWithInfo(ctx context.Context, id uint) (*ClusterInfo, error) {
	c, err := s.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	return s.clusterInfoWithStatus(ctx, c), nil
}

func clusterHostIDs(c *Cluster) []uint {
	hostIDs := make([]uint, 0, len(c.Nodes)+1)
	if c.K8sHostID != nil {
		hostIDs = append(hostIDs, *c.K8sHostID)
	}
	for _, node := range c.Nodes {
		hostIDs = append(hostIDs, node.HostID)
	}
	return hostIDs
}

func (s *Service) clusterInfoWithStatus(ctx context.Context, c *Cluster) *ClusterInfo {
	return s.clusterInfoWithLoadedCluster(ctx, c, s.resolveHostMap(ctx, clusterHostIDs(c)))
}

func (s *Service) clusterInfoWithLoadedCluster(ctx context.Context, c *Cluster, hostMap map[uint]*HostInfo) *ClusterInfo {
	if s.refreshNodeProcessesForStatus(ctx, c) {
		if refreshed, err := s.repo.GetByID(ctx, c.ID, true); err == nil {
			c = refreshed
		}
	}
	info := c.ToClusterInfo()
	seen := map[uint]bool{}
	for _, id := range clusterHostIDs(c) {
		if host := hostMap[id]; host != nil && host.Environment == "prod" && !seen[id] {
			info.ProductionHosts = append(info.ProductionHosts, ProductionHost{ID: id, Name: host.Name})
			seen[id] = true
		}
	}
	status := s.buildClusterStatus(ctx, c, hostMap)
	info.Status = status.Status
	if c.IsKubernetes() {
		info.NodeCount = status.TotalNodes
	}
	info.OnlineNodes = status.OnlineNodes
	info.HealthStatus = string(status.HealthStatus)
	return info
}

func (s *Service) Update(ctx context.Context, id uint, req *UpdateClusterRequest) (*Cluster, error) {
	cluster, err := s.repo.GetByID(ctx, id, false)
	if err != nil {
		return nil, err
	}

	if req.Name != nil {
		if *req.Name == "" {
			return nil, ErrClusterNameEmpty
		}
		cluster.Name = *req.Name
	}

	if req.Environment != nil {
		cluster.Environment, err = environment.ParseRequired(*req.Environment)
		if err != nil {
			return nil, err
		}
	} else if strings.TrimSpace(cluster.Environment) == "" {
		cluster.Environment = environment.Default
	}
	if req.Description != nil {
		cluster.Description = *req.Description
	}

	if req.Version != nil {
		cluster.Version = *req.Version
	}

	if req.InstallDir != nil {
		cluster.InstallDir = *req.InstallDir
	}

	if req.Config != nil {
		mergedConfig, err := mergeMaskedK8sConfigSecrets(ctx, cluster.Config, ClusterConfig(*req.Config))
		if err != nil {
			return nil, localizeMaskedSecretRestoreError(ctx, err)
		}
		cluster.Config = mergedConfig
	}

	if err := s.repo.Update(ctx, cluster); err != nil {
		return nil, err
	}

	s.notifyClusterTopologyChanged(ctx, cluster.ID)

	return cluster, nil
}

func (s *Service) Delete(ctx context.Context, id uint, forceRemoveInstallDir bool) error {
	cluster, err := s.repo.GetByID(ctx, id, false)
	if err != nil {
		return err
	}

	clusterWithNodes, err := s.repo.GetByID(ctx, id, true)
	if err != nil {
		return err
	}

	if !cluster.IsKubernetes() && len(clusterWithNodes.Nodes) > 0 {
		if forceRemoveInstallDir {
			s.stopProcessesForDeletion(ctx, clusterWithNodes)
			s.removeInstallDirOnAgents(ctx, clusterWithNodes)
		} else {
			s.stopSTXJavaProxyForDeletion(ctx, clusterWithNodes)
		}
	}

	if cluster.IsKubernetes() && !cluster.IsK8sAppInstance() && !cluster.IsK8sAppTemplate() && forceRemoveInstallDir {
		if err := s.UninstallK8sSession(ctx, cluster); err != nil {
			return err
		}
	}

	if s.onBeforeClusterDelete != nil {
		s.onBeforeClusterDelete(ctx, id)
	}

	if cluster.IsKubernetes() {
		if cluster.IsK8sAppInstance() {
			if forceRemoveInstallDir {
				if err := s.CancelEphemeralK8sApplication(ctx, cluster); err != nil {
					log.Printf("[cluster] cancel k8s application for ephemeral cluster %d failed: %v\n", id, err)
				}
			}
		} else if cluster.IsK8sAppTemplate() {
			if err := s.DeleteK8sJavaProxy(ctx, cluster); err != nil {
				log.Printf("[cluster] delete k8s java proxy for app template %d failed: %v\n", id, err)
			}
			if err := s.DeleteManagedAppTemplateConfigMap(ctx, cluster); err != nil {
				log.Printf("[cluster] delete managed app configmap for template %d failed: %v\n", id, err)
			}
		} else {
			if err := s.DeleteK8sJavaProxy(ctx, cluster); err != nil {
				log.Printf("[cluster] delete k8s java proxy for cluster %d failed: %v\n", id, err)
			}
		}
	}

	if err := s.repo.Delete(ctx, id); err != nil {
		return err
	}

	s.notifyClusterTopologyChanged(ctx, id)
	return nil
}

func (s *Service) stopProcessesForDeletion(ctx context.Context, cluster *Cluster) {
	if s.hostProvider == nil || s.agentSender == nil {
		logger.WarnF(ctx, "[Cluster] Delete: skip notifying agents (hostProvider or agentSender not set)")
		return
	}
	for _, node := range cluster.Nodes {
		hostInfo, err := s.hostProvider.GetHostByID(ctx, node.HostID)
		if err != nil || hostInfo.AgentID == "" {
			logger.WarnF(ctx, "[Cluster] Delete: skip node (no host or no agent) / 删除集群：跳过节点: node_id=%d, host_id=%d", node.ID, node.HostID)
			continue
		}
		installDir := node.InstallDir
		if installDir == "" {
			installDir = cluster.InstallDir
		}
		params := map[string]string{
			"cluster_id":   fmt.Sprintf("%d", cluster.ID),
			"node_id":      fmt.Sprintf("%d", node.ID),
			"role":         string(node.Role),
			"install_dir":  installDir,
			"process_name": processidentity.ManagedName(installDir, string(node.Role)),
		}
		logger.InfoF(ctx, "[Cluster] Delete: sending stop to agent / 删除集群：向 Agent 发送停止命令: agent_id=%s, node_id=%d", hostInfo.AgentID, node.ID)
		_, _, err = s.agentSender.SendCommand(ctx, hostInfo.AgentID, string(OperationStop), params)
		if err != nil {
			logger.WarnF(ctx, "[Cluster] Delete: stop process on agent failed / 删除集群时向 Agent 发送停止失败: host_id=%d, node_id=%d, err=%v", node.HostID, node.ID, err)
		}
	}
	s.stopSTXJavaProxyForDeletion(ctx, cluster)
}

func (s *Service) stopSTXJavaProxyForDeletion(ctx context.Context, cluster *Cluster) {
	if s.hostProvider == nil || s.agentSender == nil || cluster == nil {
		return
	}
	for _, node := range cluster.Nodes {
		if node.Role != NodeRoleMaster && node.Role != NodeRoleMasterWorker {
			continue
		}
		hostInfo, err := s.hostProvider.GetHostByID(ctx, node.HostID)
		if err != nil || hostInfo == nil || strings.TrimSpace(hostInfo.AgentID) == "" {
			logger.WarnF(ctx, "[Cluster] Delete: skip stx-java-proxy stop (no host or no agent) / 删除集群：跳过 stx-java-proxy 停止: node_id=%d, host_id=%d", node.ID, node.HostID)
			continue
		}
		installDir := strings.TrimSpace(node.InstallDir)
		if installDir == "" {
			installDir = strings.TrimSpace(cluster.InstallDir)
		}
		params := map[string]string{
			"service":     "stx_java_proxy",
			"cluster_id":  fmt.Sprintf("%d", cluster.ID),
			"node_id":     fmt.Sprintf("%d", node.ID),
			"install_dir": installDir,
			"version":     cluster.Version,
		}
		if proxyCfg := cluster.Config.GetSTXJavaProxyConfig(); proxyCfg != nil && proxyCfg.Port > 0 {
			params["port"] = fmt.Sprintf("%d", proxyCfg.Port)
		} else if ports := cluster.Config.GetPortConfig(); ports != nil && ports.JavaProxyPort > 0 {
			params["port"] = fmt.Sprintf("%d", ports.JavaProxyPort)
		}
		logger.InfoF(ctx, "[Cluster] Delete: sending stx-java-proxy stop to agent / 删除集群：向 Agent 发送 stx-java-proxy 停止: agent_id=%s, node_id=%d", hostInfo.AgentID, node.ID)
		_, _, err = s.agentSender.SendCommand(ctx, hostInfo.AgentID, string(OperationStop), params)
		if err != nil {
			logger.WarnF(ctx, "[Cluster] Delete: stop stx-java-proxy on agent failed / 删除集群时停止 stx-java-proxy 失败: host_id=%d, node_id=%d, err=%v", node.HostID, node.ID, err)
		}
	}
}

func (s *Service) removeInstallDirOnAgents(ctx context.Context, cluster *Cluster) {
	if s.hostProvider == nil || s.agentSender == nil {
		return
	}
	for _, node := range cluster.Nodes {
		hostInfo, err := s.hostProvider.GetHostByID(ctx, node.HostID)
		if err != nil || hostInfo.AgentID == "" {
			continue
		}
		installDir := node.InstallDir
		if installDir == "" {
			installDir = cluster.InstallDir
		}
		if installDir == "" {
			continue
		}
		params := map[string]string{"install_dir": installDir}
		logger.InfoF(ctx, "[Cluster] Delete: sending remove_install_dir to agent / 删除集群：向 Agent 发送删除安装目录: agent_id=%s, install_dir=%s", hostInfo.AgentID, installDir)
		_, _, err = s.agentSender.SendCommand(ctx, hostInfo.AgentID, "remove_install_dir", params)
		if err != nil {
			logger.WarnF(ctx, "[Cluster] Delete: remove_install_dir on agent failed / 删除集群时向 Agent 发送删除安装目录失败: host_id=%d, err=%v", node.HostID, err)
		}
	}
}

func (s *Service) UpdateStatus(ctx context.Context, id uint, status ClusterStatus) error {
	return s.repo.UpdateStatus(ctx, id, status)
}

func isValidDeploymentMode(mode DeploymentMode) bool {
	return mode == DeploymentModeHybrid || mode == DeploymentModeSeparated
}

func isValidNodeRole(role NodeRole) bool {
	return role == NodeRoleMaster || role == NodeRoleWorker || role == NodeRoleMasterWorker
}

func normalizeNodeRoleForDeployment(deploymentMode DeploymentMode, requestedRole NodeRole) (NodeRole, error) {
	if !isValidNodeRole(requestedRole) {
		return "", ErrInvalidNodeRole
	}
	if deploymentMode == DeploymentModeHybrid {
		return NodeRoleMasterWorker, nil
	}
	if requestedRole == NodeRoleMasterWorker {
		return "", ErrInvalidNodeRole
	}
	return requestedRole, nil
}

func resolveNodeInstallDir(requestedInstallDir string, clusterInstallDir string) string {
	if installDir := strings.TrimSpace(requestedInstallDir); installDir != "" {
		return installDir
	}
	if installDir := strings.TrimSpace(clusterInstallDir); installDir != "" {
		return installDir
	}
	return "/opt/seatunnel"
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func validateRequiredPort(port int, invalidErr error) error {
	if port <= 0 || port > 65535 {
		return invalidErr
	}
	return nil
}

func validateOptionalPort(port int, invalidErr error) error {
	if port == 0 {
		return nil
	}
	if port < 0 || port > 65535 {
		return invalidErr
	}
	return nil
}

func resolveNodePorts(role NodeRole, deploymentMode DeploymentMode, hazelcastPort, apiPort, workerPort int) (int, int, int, error) {
	switch role {
	case NodeRoleMaster:
		if hazelcastPort == 0 {
			hazelcastPort = DefaultPorts.MasterHazelcast
		}
		if apiPort == 0 {
			apiPort = DefaultPorts.MasterAPI
		}
		workerPort = 0
	case NodeRoleWorker:
		if hazelcastPort == 0 {
			hazelcastPort = DefaultPorts.WorkerHazelcast
		}
		apiPort = 0
		workerPort = 0
	case NodeRoleMasterWorker:
		if hazelcastPort == 0 {
			hazelcastPort = DefaultPorts.MasterHazelcast
		}
		if apiPort == 0 {
			apiPort = DefaultPorts.MasterAPI
		}
		if deploymentMode == DeploymentModeHybrid && workerPort == 0 {
			workerPort = DefaultPorts.WorkerHazelcast
		}
	}

	if err := validateRequiredPort(hazelcastPort, ErrInvalidHazelcastPort); err != nil {
		return 0, 0, 0, err
	}
	if err := validateOptionalPort(apiPort, ErrInvalidAPIPort); err != nil {
		return 0, 0, 0, err
	}
	if err := validateOptionalPort(workerPort, ErrInvalidWorkerPort); err != nil {
		return 0, 0, 0, err
	}
	return hazelcastPort, apiPort, workerPort, nil
}

func validateNodeOverrides(overrides NodeOverrides) error {
	normalized := overrides.Normalize()
	if normalized.JVM == nil {
		return nil
	}

	values := []*int{
		normalized.JVM.HybridHeapSize,
		normalized.JVM.MasterHeapSize,
		normalized.JVM.WorkerHeapSize,
	}
	for _, value := range values {
		if value != nil && *value <= 0 {
			return ErrInvalidNodeJVMOverride
		}
	}
	return nil
}

func (s *Service) ensureHostReady(ctx context.Context, hostID uint) error {
	if s.hostProvider == nil {
		return nil
	}

	hostInfo, err := s.hostProvider.GetHostByID(ctx, hostID)
	if err != nil {
		return err
	}

	if hostInfo.HostType == "bare_metal" || hostInfo.HostType == "" {
		if hostInfo.AgentStatus != "installed" {
			return ErrNodeAgentNotInstalled
		}
	}
	return nil
}

func buildNodeForCreate(clusterID uint, hostID uint, cluster *Cluster, requestedRole NodeRole, requestedInstallDir string, hazelcastPort, apiPort, workerPort int, overrides *NodeOverrides) (*ClusterNode, error) {
	role, err := normalizeNodeRoleForDeployment(cluster.DeploymentMode, requestedRole)
	if err != nil {
		return nil, err
	}

	if ports := cluster.Config.GetPortConfig(); ports != nil {
		switch role {
		case NodeRoleMaster:
			if hazelcastPort == 0 {
				hazelcastPort = ports.MasterHazelcastPort
			}
			if apiPort == 0 {
				apiPort = ports.MasterAPIPort
			}
		case NodeRoleWorker:
			if hazelcastPort == 0 {
				hazelcastPort = ports.WorkerPort
			}
		case NodeRoleMasterWorker:
			if hazelcastPort == 0 {
				hazelcastPort = ports.MasterHazelcastPort
			}
			if apiPort == 0 {
				apiPort = ports.MasterAPIPort
			}
			if workerPort == 0 {
				workerPort = ports.WorkerPort
			}
		}
	}

	resolvedHazelcastPort, resolvedAPIPort, resolvedWorkerPort, err := resolveNodePorts(role, cluster.DeploymentMode, hazelcastPort, apiPort, workerPort)
	if err != nil {
		return nil, err
	}

	resolvedOverrides := NodeOverrides{}
	if overrides != nil {
		resolvedOverrides = overrides.Normalize()
		if err := validateNodeOverrides(resolvedOverrides); err != nil {
			return nil, err
		}
	}

	return &ClusterNode{
		ClusterID:     clusterID,
		HostID:        hostID,
		Role:          role,
		InstallDir:    resolveNodeInstallDir(requestedInstallDir, cluster.InstallDir),
		HazelcastPort: resolvedHazelcastPort,
		APIPort:       resolvedAPIPort,
		WorkerPort:    resolvedWorkerPort,
		Overrides:     resolvedOverrides,
		Status:        NodeStatusPending,
	}, nil
}

func parseIntValue(value interface{}) (int, bool) {
	switch v := value.(type) {
	case int:
		return v, true
	case int32:
		return int(v), true
	case int64:
		return int(v), true
	case float32:
		return int(v), true
	case float64:
		return int(v), true
	case json.Number:
		i, err := v.Int64()
		if err != nil {
			return 0, false
		}
		return int(i), true
	case string:
		if strings.TrimSpace(v) == "" {
			return 0, false
		}
		i, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			return 0, false
		}
		return i, true
	default:
		return 0, false
	}
}

type ClusterPortConfig struct {
	MasterHazelcastPort int `json:"master_hazelcast_port,omitempty"`
	MasterAPIPort       int `json:"master_api_port,omitempty"`
	WorkerPort          int `json:"worker_port,omitempty"`
	JavaProxyPort       int `json:"java_proxy_port,omitempty"`
}

func (c *ClusterPortConfig) HasValues() bool {
	return c != nil && (c.MasterHazelcastPort > 0 || c.MasterAPIPort > 0 || c.WorkerPort > 0 || c.JavaProxyPort > 0)
}

func (c ClusterConfig) GetPortConfig() *ClusterPortConfig {
	if len(c) == 0 {
		return nil
	}

	raw, ok := c["ports"]
	if !ok || raw == nil {
		return nil
	}

	parseMap := func(values map[string]interface{}) *ClusterPortConfig {
		cfg := &ClusterPortConfig{}
		if value, ok := parseIntValue(values["master_hazelcast_port"]); ok {
			cfg.MasterHazelcastPort = value
		}
		if value, ok := parseIntValue(values["master_api_port"]); ok {
			cfg.MasterAPIPort = value
		}
		if value, ok := parseIntValue(values["worker_port"]); ok {
			cfg.WorkerPort = value
		}
		if value, ok := parseIntValue(values["java_proxy_port"]); ok {
			cfg.JavaProxyPort = value
		}
		if !cfg.HasValues() {
			return nil
		}
		return cfg
	}

	switch typed := raw.(type) {
	case ClusterPortConfig:
		cfg := typed
		if !cfg.HasValues() {
			return nil
		}
		return &cfg
	case *ClusterPortConfig:
		if !typed.HasValues() {
			return nil
		}
		cfg := *typed
		return &cfg
	case map[string]interface{}:
		return parseMap(typed)
	default:
		payload, err := json.Marshal(raw)
		if err != nil {
			return nil
		}
		var cfg ClusterPortConfig
		if err := json.Unmarshal(payload, &cfg); err != nil {
			return nil
		}
		if !cfg.HasValues() {
			return nil
		}
		return &cfg
	}
}

type STXJavaProxyConfig struct {
	Port    int    `json:"port,omitempty"`
	JvmOpts string `json:"jvm_opts,omitempty"`
}

func (c ClusterConfig) GetSTXJavaProxyConfig() *STXJavaProxyConfig {
	if len(c) == 0 {
		return nil
	}

	raw, ok := c["stx_java_proxy"]
	if !ok || raw == nil {
		return nil
	}

	parseMap := func(values map[string]interface{}) *STXJavaProxyConfig {
		cfg := &STXJavaProxyConfig{}
		if value, ok := parseIntValue(values["port"]); ok {
			cfg.Port = value
		}
		if value, ok := values["jvm_opts"].(string); ok {
			cfg.JvmOpts = strings.TrimSpace(value)
		}
		if cfg.Port <= 0 && cfg.JvmOpts == "" {
			return nil
		}
		return cfg
	}

	switch typed := raw.(type) {
	case STXJavaProxyConfig:
		return &typed
	case *STXJavaProxyConfig:
		return typed
	case map[string]interface{}:
		return parseMap(typed)
	default:
		payload, err := json.Marshal(raw)
		if err != nil {
			return nil
		}
		var cfg STXJavaProxyConfig
		if err := json.Unmarshal(payload, &cfg); err != nil {
			return nil
		}
		return &cfg
	}
}

func (c ClusterConfig) GetJVMConfig() *JVMConfig {
	if len(c) == 0 {
		return nil
	}

	raw, ok := c["jvm"]
	if !ok || raw == nil {
		return nil
	}

	switch typed := raw.(type) {
	case JVMConfig:
		cfg := typed
		return &cfg
	case *JVMConfig:
		if typed == nil {
			return nil
		}
		cfg := *typed
		return &cfg
	case map[string]interface{}:
		cfg := &JVMConfig{}
		if value, ok := parseIntValue(typed["hybrid_heap_size"]); ok {
			cfg.HybridHeapSize = value
		}
		if value, ok := parseIntValue(typed["master_heap_size"]); ok {
			cfg.MasterHeapSize = value
		}
		if value, ok := parseIntValue(typed["worker_heap_size"]); ok {
			cfg.WorkerHeapSize = value
		}
		if cfg.HybridHeapSize == 0 && cfg.MasterHeapSize == 0 && cfg.WorkerHeapSize == 0 {
			return nil
		}
		return cfg
	default:
		payload, err := json.Marshal(raw)
		if err != nil {
			return nil
		}
		var cfg JVMConfig
		if err := json.Unmarshal(payload, &cfg); err != nil {
			return nil
		}
		if cfg.HybridHeapSize == 0 && cfg.MasterHeapSize == 0 && cfg.WorkerHeapSize == 0 {
			return nil
		}
		return &cfg
	}
}

func (n *ClusterNode) ResolveJVM(clusterConfig ClusterConfig) *JVMConfig {
	var resolved JVMConfig
	if defaults := clusterConfig.GetJVMConfig(); defaults != nil {
		resolved = *defaults
	}

	if n.Overrides.JVM != nil {
		if n.Overrides.JVM.HybridHeapSize != nil {
			resolved.HybridHeapSize = *n.Overrides.JVM.HybridHeapSize
		}
		if n.Overrides.JVM.MasterHeapSize != nil {
			resolved.MasterHeapSize = *n.Overrides.JVM.MasterHeapSize
		}
		if n.Overrides.JVM.WorkerHeapSize != nil {
			resolved.WorkerHeapSize = *n.Overrides.JVM.WorkerHeapSize
		}
	}

	if resolved.HybridHeapSize == 0 && resolved.MasterHeapSize == 0 && resolved.WorkerHeapSize == 0 {
		return nil
	}
	return &resolved
}

func (s *Service) AddNode(ctx context.Context, clusterID uint, req *AddNodeRequest) (*ClusterNode, error) {
	cluster, err := s.repo.GetByID(ctx, clusterID, false)
	if err != nil {
		return nil, err
	}

	if err := s.ensureHostReady(ctx, req.HostID); err != nil {
		return nil, err
	}

	node, err := buildNodeForCreate(
		clusterID,
		req.HostID,
		cluster,
		req.Role,
		req.InstallDir,
		req.HazelcastPort,
		req.APIPort,
		req.WorkerPort,
		req.Overrides,
	)
	if err != nil {
		return nil, err
	}
	if node.JavaHome, err = javaruntime.Validate(req.JavaHome); err != nil {
		return nil, err
	}

	if err := s.repo.AddNode(ctx, node); err != nil {
		return nil, err
	}

	s.detectAndUpdateNodeProcess(ctx, node, req.HostID)

	s.updateClusterStatusFromNodes(ctx, clusterID)

	s.reconcileMemberList(ctx, clusterID)
	s.pushMonitorConfigToHost(ctx, clusterID, req.HostID)
	s.notifyClusterTopologyChanged(ctx, clusterID)

	return node, nil
}

func (s *Service) AddNodes(ctx context.Context, clusterID uint, req *AddNodesRequest) ([]*ClusterNode, error) {
	cluster, err := s.repo.GetByID(ctx, clusterID, false)
	if err != nil {
		return nil, err
	}

	if len(req.Entries) == 0 {
		return nil, ErrNodeBatchEntriesRequired
	}

	if err := s.ensureHostReady(ctx, req.HostID); err != nil {
		return nil, err
	}
	javaHome, err := javaruntime.Validate(req.JavaHome)
	if err != nil {
		return nil, err
	}

	createdNodes := make([]*ClusterNode, 0, len(req.Entries))
	seenRoles := make(map[NodeRole]struct{}, len(req.Entries))

	err = s.repo.Transaction(ctx, func(tx *Repository) error {
		for _, entry := range req.Entries {
			node, err := buildNodeForCreate(
				clusterID,
				req.HostID,
				cluster,
				entry.Role,
				firstNonEmpty(entry.InstallDir, req.InstallDir),
				entry.HazelcastPort,
				entry.APIPort,
				entry.WorkerPort,
				entry.Overrides,
			)
			if err != nil {
				return err
			}

			node.JavaHome = javaHome
			if _, exists := seenRoles[node.Role]; exists {
				return ErrNodeAlreadyExists
			}
			seenRoles[node.Role] = struct{}{}

			if err := tx.AddNode(ctx, node); err != nil {
				return err
			}
			createdNodes = append(createdNodes, node)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	for _, node := range createdNodes {
		s.detectAndUpdateNodeProcess(ctx, node, req.HostID)
	}
	s.updateClusterStatusFromNodes(ctx, clusterID)
	s.reconcileMemberList(ctx, clusterID)
	s.pushMonitorConfigToHost(ctx, clusterID, req.HostID)
	s.notifyClusterTopologyChanged(ctx, clusterID)

	return createdNodes, nil
}

func NodeHasActiveProcess(node *ClusterNode) bool {
	if node == nil {
		return false
	}
	switch node.Status {
	case NodeStatusRunning, NodeStatusInstalling:
		return true
	}
	return node.ProcessPID > 0
}

func (s *Service) RemoveNode(ctx context.Context, clusterID uint, nodeID uint) error {
	node, err := s.repo.GetNodeByID(ctx, nodeID)
	if err != nil {
		return err
	}

	if node.ClusterID != clusterID {
		return ErrNodeNotFound
	}
	if NodeHasActiveProcess(node) {
		return ErrNodeStillRunning
	}

	if err := s.repo.RemoveNode(ctx, nodeID); err != nil {
		return err
	}

	if s.onNodeRecordRemoved != nil {
		s.onNodeRecordRemoved(ctx, clusterID, node)
	}
	s.notifyClusterTopologyChanged(ctx, clusterID)
	return nil
}

func (s *Service) RemoveNodeByHostID(ctx context.Context, clusterID uint, hostID uint) error {
	node, err := s.repo.GetNodeByClusterAndHost(ctx, clusterID, hostID)
	if err != nil {
		return err
	}
	if node == nil {
		return ErrNodeNotFound
	}
	if NodeHasActiveProcess(node) {
		return ErrNodeStillRunning
	}
	if err := s.repo.RemoveNodeByClusterAndHost(ctx, clusterID, hostID); err != nil {
		return err
	}
	s.notifyClusterTopologyChanged(ctx, clusterID)
	return nil
}

func buildNodeInfo(node *ClusterNode) *NodeInfo {
	if node == nil {
		return nil
	}
	return &NodeInfo{
		ID:            node.ID,
		ClusterID:     node.ClusterID,
		HostID:        node.HostID,
		Role:          node.Role,
		InstallDir:    node.InstallDir,
		HazelcastPort: node.HazelcastPort,
		APIPort:       node.APIPort,
		WorkerPort:    node.WorkerPort,
		Overrides:     node.Overrides.Normalize(),
		Status:        node.Status,
		ProcessPID:    node.ProcessPID,
		JavaHome:      node.JavaHome,
		CreatedAt:     node.CreatedAt,
		UpdatedAt:     node.UpdatedAt,
	}
}

func (s *Service) GetNodes(ctx context.Context, clusterID uint) ([]*NodeInfo, error) {
	nodes, err := s.repo.GetNodesByClusterID(ctx, clusterID)
	if err != nil {
		return nil, err
	}

	hostIDs := make([]uint, 0, len(nodes))
	for _, node := range nodes {
		hostIDs = append(hostIDs, node.HostID)
	}
	hostMap := s.resolveHostMap(ctx, hostIDs)

	nodeInfos := make([]*NodeInfo, len(nodes))
	for i, node := range nodes {
		nodeInfo := buildNodeInfo(node)

		if s.hostProvider != nil {
			if hostInfo, ok := hostMap[node.HostID]; ok && hostInfo != nil {
				nodeInfo.HostName = hostInfo.Name
				nodeInfo.HostEnvironment = hostInfo.Environment
				nodeInfo.HostIP = hostInfo.IPAddress
				nodeInfo.IsOnline = hostInfo.IsOnline(s.heartbeatTimeout)
				if !nodeInfo.IsOnline {
					nodeInfo.Status = NodeStatusOffline
				}
			} else {
				nodeInfo.IsOnline = false
				nodeInfo.Status = NodeStatusOffline
			}
		}

		nodeInfos[i] = nodeInfo
	}

	return nodeInfos, nil
}

func (s *Service) ResolveClusterNodeAddresses(ctx context.Context, clusterID uint) ([]installerapp.ClusterNodeAddress, error) {
	nodes, err := s.GetNodes(ctx, clusterID)
	if err != nil {
		return nil, err
	}
	addresses := make([]installerapp.ClusterNodeAddress, 0, len(nodes))
	for _, node := range nodes {
		if node == nil {
			continue
		}
		addresses = append(addresses, installerapp.ClusterNodeAddress{
			HostIP:        node.HostIP,
			Role:          string(node.Role),
			HazelcastPort: node.HazelcastPort,
			WorkerPort:    node.WorkerPort,
		})
	}
	return addresses, nil
}

func (s *Service) ResolveClusterHostOwnedPorts(ctx context.Context, clusterID uint, hostID uint, installDir string) ([]installerapp.ClusterOwnedPort, error) {
	if clusterID == 0 || hostID == 0 {
		return nil, nil
	}
	targetDir := filepath.Clean(strings.TrimSpace(installDir))
	if targetDir == "" || targetDir == "." {
		targetDir = "/opt/seatunnel"
	}
	cluster, err := s.repo.GetByID(ctx, clusterID, true)
	if err != nil || cluster == nil {
		return nil, err
	}

	owned := make([]installerapp.ClusterOwnedPort, 0)
	hasNodeAtDir := false
	for i := range cluster.Nodes {
		node := &cluster.Nodes[i]
		if node.HostID != hostID {
			continue
		}
		nodeDir := filepath.Clean(resolveNodeInstallDir(node.InstallDir, cluster.InstallDir))
		if nodeDir != targetDir {
			continue
		}
		hasNodeAtDir = true
		if !NodeHasActiveProcess(node) {
			continue
		}
		role := string(node.Role)
		if node.HazelcastPort > 0 {
			owned = append(owned, installerapp.ClusterOwnedPort{
				Port:       node.HazelcastPort,
				Kind:       installerapp.OwnedPortKindSeaTunnel,
				Role:       role,
				InstallDir: targetDir,
			})
		}
		if node.Role != NodeRoleWorker && node.APIPort > 0 {
			owned = append(owned, installerapp.ClusterOwnedPort{
				Port:       node.APIPort,
				Kind:       installerapp.OwnedPortKindSeaTunnel,
				Role:       role,
				InstallDir: targetDir,
			})
		}
	}

	if hasNodeAtDir {
		javaProxyPort := 18080
		if proxyCfg := cluster.Config.GetSTXJavaProxyConfig(); proxyCfg != nil && proxyCfg.Port > 0 {
			javaProxyPort = proxyCfg.Port
		} else if ports := cluster.Config.GetPortConfig(); ports != nil && ports.JavaProxyPort > 0 {
			javaProxyPort = ports.JavaProxyPort
		}
		owned = append(owned, installerapp.ClusterOwnedPort{
			Port:       javaProxyPort,
			Kind:       installerapp.OwnedPortKindJavaProxy,
			InstallDir: targetDir,
		})
	}

	return owned, nil
}

func (s *Service) GetNode(ctx context.Context, nodeID uint) (*ClusterNode, error) {
	return s.repo.GetNodeByID(ctx, nodeID)
}

func (s *Service) GetClusterNodeDisplayInfo(ctx context.Context, clusterID uint, nodeID uint) (clusterName, nodeDisplay string) {
	cluster, err := s.repo.GetByID(ctx, clusterID, false)
	if err != nil || cluster == nil {
		return "", ""
	}
	node, err := s.repo.GetNodeByID(ctx, nodeID)
	if err != nil || node == nil {
		return cluster.Name, ""
	}
	host, err := s.hostProvider.GetHostByID(ctx, node.HostID)
	if err != nil || host == nil {
		return cluster.Name, ""
	}
	roleDisplay := string(node.Role)
	switch node.Role {
	case NodeRoleMaster:
		roleDisplay = "Master"
	case NodeRoleWorker:
		roleDisplay = "Worker"
	case NodeRoleMasterWorker:
		roleDisplay = "Master/Worker"
	}
	hostName := host.Name
	if hostName == "" {
		hostName = host.IPAddress
	}
	if hostName == "" {
		hostName = "node"
	}
	return cluster.Name, hostName + " - " + roleDisplay
}

func (s *Service) GetNodeInstallDir(ctx context.Context, clusterID uint, hostID uint) (string, error) {
	node, err := s.repo.GetNodeByClusterAndHost(ctx, clusterID, hostID)
	if err != nil {
		return "", err
	}
	if node == nil {
		return "", fmt.Errorf("node not found for cluster %d and host %d", clusterID, hostID)
	}
	return node.InstallDir, nil
}

func (s *Service) GetNodeInstallDirs(ctx context.Context, clusterID uint, hostID uint) ([]string, error) {
	nodes, err := s.repo.GetNodesByClusterID(ctx, clusterID)
	if err != nil {
		return nil, err
	}
	dirs := make([]string, 0, len(nodes))
	seen := make(map[string]struct{}, len(nodes))
	for _, node := range nodes {
		if node == nil || node.HostID != hostID {
			continue
		}
		dir := strings.TrimSpace(node.InstallDir)
		if dir == "" {
			continue
		}
		if _, ok := seen[dir]; ok {
			continue
		}
		seen[dir] = struct{}{}
		dirs = append(dirs, dir)
	}
	if len(dirs) == 0 {
		return nil, fmt.Errorf(locale.Pick(ctx, "未找到集群 %d 主机 %d 对应的节点", "node not found for cluster %d and host %d"), clusterID, hostID)
	}
	return dirs, nil
}

func (s *Service) GetNodePorts(ctx context.Context, clusterID uint, hostID uint) ([]appconfig.NodePortInfo, error) {
	nodes, err := s.repo.GetNodesByClusterID(ctx, clusterID)
	if err != nil {
		return nil, err
	}
	ports := make([]appconfig.NodePortInfo, 0, len(nodes))
	for _, node := range nodes {
		if node == nil || node.HostID != hostID {
			continue
		}
		ports = append(ports, appconfig.NodePortInfo{
			Role:          string(node.Role),
			HazelcastPort: node.HazelcastPort,
			WorkerPort:    node.WorkerPort,
		})
	}
	return ports, nil
}

func (s *Service) GetDeploymentMode(ctx context.Context, clusterID uint) (string, error) {
	cluster, err := s.repo.GetByID(ctx, clusterID, false)
	if err != nil {
		return "", err
	}
	return string(cluster.DeploymentMode), nil
}

func (s *Service) ResolveNodeJVMByClusterAndHostAndRole(ctx context.Context, clusterID uint, hostID uint, role string) (*installerapp.JVMConfig, error) {
	cluster, err := s.repo.GetByID(ctx, clusterID, false)
	if err != nil {
		return nil, err
	}

	normalizedRole, err := normalizeNodeRoleForDeployment(cluster.DeploymentMode, NodeRole(role))
	if err != nil {
		return nil, err
	}

	node, err := s.repo.GetNodeByClusterAndHostAndRole(ctx, clusterID, hostID, string(normalizedRole))
	if err != nil {
		return nil, err
	}
	if node == nil {
		return nil, ErrNodeNotFound
	}

	resolved := node.ResolveJVM(cluster.Config)
	if resolved == nil {
		return nil, nil
	}

	return &installerapp.JVMConfig{
		HybridHeapSize: resolved.HybridHeapSize,
		MasterHeapSize: resolved.MasterHeapSize,
		WorkerHeapSize: resolved.WorkerHeapSize,
	}, nil
}

func (s *Service) UpdateNodeStatus(ctx context.Context, nodeID uint, status NodeStatus) error {
	return s.repo.UpdateNodeStatus(ctx, nodeID, status)
}

func (s *Service) UpdateNodeStatusByClusterAndHost(ctx context.Context, clusterID uint, hostID uint, status string) error {
	node, err := s.repo.GetNodeByClusterAndHost(ctx, clusterID, hostID)
	if err != nil {
		return fmt.Errorf("failed to find node by cluster %d and host %d: %w", clusterID, hostID, err)
	}
	if node == nil {
		return fmt.Errorf("node not found for cluster %d and host %d", clusterID, hostID)
	}

	logger.InfoF(ctx, "[Cluster] UpdateNodeStatusByClusterAndHost: clusterID=%d, hostID=%d, nodeID=%d, oldStatus=%s, newStatus=%s",
		clusterID, hostID, node.ID, node.Status, status)

	err = s.repo.UpdateNodeStatus(ctx, node.ID, NodeStatus(status))
	if err != nil {
		logger.ErrorF(ctx, "[Cluster] UpdateNodeStatusByClusterAndHost failed: nodeID=%d, error=%v", node.ID, err)
		return err
	}

	logger.InfoF(ctx, "[Cluster] UpdateNodeStatusByClusterAndHost success: nodeID=%d, newStatus=%s", node.ID, status)
	return nil
}

func (s *Service) UpdateNodeProcess(ctx context.Context, nodeID uint, pid int, processStatus string) error {
	return s.repo.UpdateNodeProcess(ctx, nodeID, pid, processStatus)
}

func (s *Service) UpdateNode(ctx context.Context, clusterID uint, nodeID uint, req *UpdateNodeRequest) (*ClusterNode, error) {
	node, err := s.repo.GetNodeByID(ctx, nodeID)
	if err != nil {
		return nil, err
	}

	if node.ClusterID != clusterID {
		return nil, ErrNodeNotFound
	}

	cluster, err := s.repo.GetByID(ctx, clusterID, false)
	if err != nil {
		return nil, err
	}
	originalNodeAPIPort := node.APIPort

	if req.InstallDir != nil {
		node.InstallDir = resolveNodeInstallDir(*req.InstallDir, cluster.InstallDir)
	}

	hazelcastPort := node.HazelcastPort
	apiPort := node.APIPort
	workerPort := node.WorkerPort
	if req.HazelcastPort != nil {
		hazelcastPort = *req.HazelcastPort
	}
	if req.APIPort != nil {
		apiPort = *req.APIPort
	}
	if req.WorkerPort != nil {
		workerPort = *req.WorkerPort
	}

	resolvedHazelcastPort, resolvedAPIPort, resolvedWorkerPort, err := resolveNodePorts(node.Role, cluster.DeploymentMode, hazelcastPort, apiPort, workerPort)
	if err != nil {
		return nil, err
	}
	node.HazelcastPort = resolvedHazelcastPort
	node.APIPort = resolvedAPIPort
	node.WorkerPort = resolvedWorkerPort

	if req.Overrides != nil {
		normalizedOverrides := req.Overrides.Normalize()
		if err := validateNodeOverrides(normalizedOverrides); err != nil {
			return nil, err
		}
		node.Overrides = normalizedOverrides
	}

	if req.JavaHome != nil {
		javaHome, err := javaruntime.Validate(*req.JavaHome)
		if err != nil {
			return nil, err
		}
		if javaHome != "" {
			if err := s.verifyNodeJavaRuntime(ctx, node.HostID, javaHome); err != nil {
				return nil, err
			}
		}
		node.JavaHome = javaHome
	}

	if req.APIPort != nil && node.Role != NodeRoleWorker && node.APIPort != originalNodeAPIPort {
		if err := s.syncNodeRuntimeAPIPort(ctx, clusterID, node, originalNodeAPIPort); err != nil {
			return nil, err
		}
	}

	if err := s.repo.UpdateNode(ctx, node); err != nil {
		return nil, err
	}

	s.detectAndUpdateNodeProcess(ctx, node, node.HostID)

	refreshedNode, err := s.repo.GetNodeByID(ctx, node.ID)
	if err != nil {
		return nil, err
	}
	if refreshedNode != nil {
		node = refreshedNode
	}

	s.updateClusterStatusFromNodes(ctx, clusterID)

	s.pushMonitorConfigToHost(ctx, clusterID, node.HostID)
	s.notifyClusterTopologyChanged(ctx, clusterID)

	return node, nil
}

func (s *Service) verifyNodeJavaRuntime(ctx context.Context, hostID uint, javaHome string) error {
	if s.hostProvider == nil || s.agentSender == nil {
		return fmt.Errorf("host provider or agent sender not configured")
	}
	hostInfo, err := s.hostProvider.GetHostByID(ctx, hostID)
	if err != nil {
		return err
	}
	if hostInfo == nil || !hostInfo.IsOnline(s.heartbeatTimeout) {
		return fmt.Errorf("host %d is offline, cannot verify JDK", hostID)
	}
	if hostInfo.AgentID == "" {
		return fmt.Errorf("host %d has no agent, cannot verify JDK", hostID)
	}
	success, output, err := s.agentSender.SendCommand(ctx, hostInfo.AgentID, "check_java", javaruntime.CheckParams(javaHome))
	if err != nil {
		return fmt.Errorf("check node JDK: %w", err)
	}
	rt := javaruntime.Interpret(javaHome, success, output)
	if rt.Status == javaruntime.StatusFailed {
		return errors.New(rt.FailureMessage(hostInfo.Name))
	}
	return nil
}

func (s *Service) syncNodeRuntimeAPIPort(ctx context.Context, clusterID uint, node *ClusterNode, previousAPIPort int) error {
	if node == nil {
		return fmt.Errorf("node is required")
	}
	if s.configAgentClient == nil {
		return fmt.Errorf("config agent client not configured")
	}
	if node.HostID == 0 {
		return fmt.Errorf("node host id is required")
	}

	installDir := strings.TrimSpace(node.InstallDir)
	if installDir == "" {
		return fmt.Errorf("node install_dir is required")
	}

	content, err := s.configAgentClient.PullConfig(ctx, node.HostID, installDir, appconfig.ConfigTypeSeatunnel)
	if err != nil {
		if !NodeHasActiveProcess(node) && strings.Contains(err.Error(), "config file not found") {
			logger.InfoF(ctx, "[Cluster] skip api_port runtime sync for inactive node=%d: seatunnel.yaml not found", node.ID)
			return nil
		}
		return fmt.Errorf("pull seatunnel.yaml failed: %w", err)
	}
	updatedContent, err := updateSeatunnelHTTPPort(content, node.APIPort)
	if err != nil {
		return err
	}
	if err := s.configAgentClient.PushConfig(ctx, node.HostID, installDir, appconfig.ConfigTypeSeatunnel, updatedContent); err != nil {
		return fmt.Errorf("push seatunnel.yaml failed: %w", err)
	}

	logger.InfoF(ctx, "[Cluster] synced seatunnel.yaml http.port for node=%d: %d -> %d", node.ID, previousAPIPort, node.APIPort)

	if !NodeHasActiveProcess(node) {
		return nil
	}
	if _, err := s.restartNodeWithResolvedSpec(ctx, clusterID, node); err != nil {
		return fmt.Errorf("restart node after api_port change failed: %w", err)
	}
	return nil
}

func updateSeatunnelHTTPPort(content string, port int) (string, error) {
	if strings.TrimSpace(content) == "" {
		return "", fmt.Errorf("seatunnel.yaml content is empty")
	}
	var root yaml.Node
	if err := yaml.Unmarshal([]byte(content), &root); err != nil {
		return "", fmt.Errorf("invalid seatunnel.yaml: %w", err)
	}
	if len(root.Content) == 0 {
		return "", fmt.Errorf("invalid seatunnel.yaml root")
	}

	top := root.Content[0]
	seatunnelNode := ensureYAMLMapChild(top, "seatunnel")
	engineNode := ensureYAMLMapChild(seatunnelNode, "engine")
	httpNode := ensureYAMLMapChild(engineNode, "http")
	setYAMLMapValue(httpNode, "enable-http", "true")
	setYAMLMapValue(httpNode, "enable-dynamic-port", "false")
	setYAMLMapValue(httpNode, "port", strconv.Itoa(port))

	normalized, err := yaml.Marshal(&root)
	if err != nil {
		return "", fmt.Errorf("marshal seatunnel.yaml failed: %w", err)
	}
	return string(normalized), nil
}

func ensureYAMLMapChild(parent *yaml.Node, key string) *yaml.Node {
	if parent.Kind != yaml.MappingNode {
		parent.Kind = yaml.MappingNode
		parent.Tag = "!!map"
		parent.Content = []*yaml.Node{}
	}
	for i := 0; i < len(parent.Content)-1; i += 2 {
		if parent.Content[i].Value == key {
			return parent.Content[i+1]
		}
	}
	keyNode := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}
	valueNode := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	parent.Content = append(parent.Content, keyNode, valueNode)
	return valueNode
}

func setYAMLMapValue(parent *yaml.Node, key, value string) {
	if parent.Kind != yaml.MappingNode {
		parent.Kind = yaml.MappingNode
		parent.Tag = "!!map"
		parent.Content = []*yaml.Node{}
	}
	for i := 0; i < len(parent.Content)-1; i += 2 {
		if parent.Content[i].Value == key {
			parent.Content[i+1].Kind = yaml.ScalarNode
			parent.Content[i+1].Tag = inferYAMLScalarTag(value)
			parent.Content[i+1].Value = value
			return
		}
	}
	parent.Content = append(parent.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
		&yaml.Node{Kind: yaml.ScalarNode, Tag: inferYAMLScalarTag(value), Value: value},
	)
}

func inferYAMLScalarTag(value string) string {
	switch value {
	case "true", "false":
		return "!!bool"
	default:
		if _, err := strconv.Atoi(value); err == nil {
			return "!!int"
		}
		return "!!str"
	}
}

func (s *Service) GetStatus(ctx context.Context, clusterID uint) (*ClusterStatusInfo, error) {
	cluster, err := s.repo.GetByID(ctx, clusterID, true)
	if err != nil {
		return nil, err
	}

	if s.refreshNodeProcessesForStatus(ctx, cluster) {
		cluster, err = s.repo.GetByID(ctx, clusterID, true)
		if err != nil {
			return nil, err
		}
	}

	hostIDs := make([]uint, 0, len(cluster.Nodes))
	for _, node := range cluster.Nodes {
		hostIDs = append(hostIDs, node.HostID)
	}
	return s.buildClusterStatus(ctx, cluster, s.resolveHostMap(ctx, hostIDs)), nil
}

func (s *Service) buildClusterStatus(ctx context.Context, cluster *Cluster, hostMap map[uint]*HostInfo) *ClusterStatusInfo {
	statusInfo := &ClusterStatusInfo{
		ClusterID:   cluster.ID,
		ClusterName: cluster.Name,
		Status:      cluster.Status,
		TotalNodes:  len(cluster.Nodes),
		Nodes:       make([]*NodeStatusInfo, len(cluster.Nodes)),
	}

	onlineCount := 0
	offlineCount := 0

	for i, node := range cluster.Nodes {
		nodeStatus := &NodeStatusInfo{
			NodeID:     node.ID,
			HostID:     node.HostID,
			Role:       node.Role,
			Status:     node.Status,
			ProcessPID: node.ProcessPID,
		}

		if s.hostProvider != nil {
			if hostInfo, ok := hostMap[node.HostID]; ok && hostInfo != nil {
				nodeStatus.HostName = hostInfo.Name
				nodeStatus.HostEnvironment = hostInfo.Environment
				nodeStatus.HostIP = hostInfo.IPAddress
				nodeStatus.IsOnline = hostInfo.IsOnline(s.heartbeatTimeout)
				if !nodeStatus.IsOnline {
					nodeStatus.Status = NodeStatusOffline
				}
				if nodeStatus.IsOnline {
					onlineCount++
				} else {
					offlineCount++
				}
			} else {
				nodeStatus.IsOnline = false
				nodeStatus.Status = NodeStatusOffline
				offlineCount++
			}
		}

		statusInfo.Nodes[i] = nodeStatus
	}

	statusInfo.OnlineNodes = onlineCount
	statusInfo.OfflineNodes = offlineCount

	s.evaluateClusterHealth(ctx, cluster, statusInfo)

	return statusInfo
}

func (s *Service) refreshNodeProcessesForStatus(ctx context.Context, cluster *Cluster) bool {
	if cluster == nil || s.hostProvider == nil || s.agentSender == nil {
		return false
	}

	shouldRefresh := cluster.Status == ClusterStatusRunning || cluster.Status == ClusterStatusDeploying
	if !shouldRefresh {
		for _, node := range cluster.Nodes {
			if node.Status == NodeStatusRunning || node.ProcessPID > 0 {
				shouldRefresh = true
				break
			}
		}
	}

	if !shouldRefresh {
		return false
	}

	refreshedAny := false
	for i := range cluster.Nodes {
		node := &cluster.Nodes[i]
		if node.Status != NodeStatusRunning && node.ProcessPID <= 0 && node.Status != NodeStatusPending {
			continue
		}
		s.detectAndUpdateNodeProcess(ctx, node, node.HostID)
		refreshedAny = true
	}

	if refreshedAny {
		s.updateClusterStatusFromNodes(ctx, cluster.ID)
	}
	return refreshedAny
}

func (s *Service) IsClusterHealthy(ctx context.Context, clusterID uint) (bool, error) {
	status, err := s.GetStatus(ctx, clusterID)
	if err != nil {
		return false, err
	}
	return status.HealthStatus == HealthStatusHealthy, nil
}

func (s *Service) Start(ctx context.Context, clusterID uint) (*OperationResult, error) {
	return s.executeOperation(ctx, clusterID, OperationStart)
}

func (s *Service) Stop(ctx context.Context, clusterID uint) (*OperationResult, error) {
	return s.executeOperation(ctx, clusterID, OperationStop)
}

func (s *Service) Restart(ctx context.Context, clusterID uint) (*OperationResult, error) {
	return s.executeOperation(ctx, clusterID, OperationRestart)
}

func (s *Service) executeOperation(ctx context.Context, clusterID uint, operation OperationType) (*OperationResult, error) {
	cluster, err := s.repo.GetByID(ctx, clusterID, true)
	if err != nil {
		return nil, err
	}

	if cluster.IsKubernetes() {
		return s.executeK8sLifecycleOperation(ctx, cluster, operation)
	}

	result := &OperationResult{
		ClusterID:   clusterID,
		Operation:   operation,
		Success:     true,
		NodeResults: make([]*NodeOperationResult, 0, len(cluster.Nodes)),
	}

	switch operation {
	case OperationStart, OperationRestart:
		if err := s.repo.UpdateStatus(ctx, clusterID, ClusterStatusDeploying); err != nil {
			return nil, err
		}
		s.beginMemberGrace(clusterID)
	}

	for _, node := range cluster.Nodes {
		nodeResult := &NodeOperationResult{
			NodeID: node.ID,
			HostID: node.HostID,
		}

		if s.hostProvider != nil {
			hostInfo, err := s.hostProvider.GetHostByID(ctx, node.HostID)
			if err != nil {
				nodeResult.Success = false
				nodeResult.Message = "Failed to get host information: " + err.Error()
				result.NodeResults = append(result.NodeResults, nodeResult)
				result.Success = false
				continue
			}

			nodeResult.HostName = hostInfo.Name

			if hostInfo.HostType == "bare_metal" || hostInfo.HostType == "" {
				if !hostInfo.IsOnline(s.heartbeatTimeout) {
					nodeResult.Success = false
					nodeResult.Message = "Host is offline"
					result.NodeResults = append(result.NodeResults, nodeResult)
					result.Success = false
					continue
				}

				if s.agentSender != nil && hostInfo.AgentID != "" {
					installDir := node.InstallDir
					if installDir == "" {
						installDir = cluster.InstallDir
					}
					params := map[string]string{
						"cluster_id":   fmt.Sprintf("%d", clusterID),
						"node_id":      fmt.Sprintf("%d", node.ID),
						"role":         string(node.Role),
						"install_dir":  installDir,
						"process_name": processidentity.ManagedName(installDir, string(node.Role)),
					}

					success, message, err := s.agentSender.SendCommand(ctx, hostInfo.AgentID, string(operation), params)
					if err != nil {
						if operation == OperationRestart && isAgentCommandTimeout(err) {
							nodeResult.Success = true
							nodeResult.Message = locale.Pick(ctx, "已受理，Agent 响应超时", "restart accepted; agent response timed out")
						} else {
							nodeResult.Success = false
							nodeResult.Message = "Failed to send command: " + err.Error()
						}
					} else {
						nodeResult.Success = success
						nodeResult.Message = message
						if !success && isIdempotentLifecycleOutcome(operation, message) {
							nodeResult.Success = true
						}
					}
				} else {
					nodeResult.Success = true
					nodeResult.Message = "Operation queued (Agent sender not configured)"
				}
			} else {
				nodeResult.Success = true
				nodeResult.Message = "Operation queued for " + hostInfo.HostType + " host"
			}
		} else {
			nodeResult.Success = true
			nodeResult.Message = "Operation queued (host provider not configured)"
		}

		applyNodeLifecycleStatus(ctx, s, &node, operation, nodeResult.Success)

		result.NodeResults = append(result.NodeResults, nodeResult)
	}

	finalizeLifecycleOperationResult(result)
	s.updateClusterStatusFromNodes(ctx, clusterID)

	return result, nil
}

func (s *Service) GetClustersByHostID(ctx context.Context, hostID uint) ([]*Cluster, error) {
	return s.repo.GetClustersWithHostID(ctx, hostID)
}

func (s *Service) PrecheckNode(ctx context.Context, clusterID uint, req *PrecheckRequest) (*PrecheckResult, error) {
	_, err := s.repo.GetByID(ctx, clusterID, false)
	if err != nil {
		return nil, err
	}

	if req.HazelcastPort <= 0 || req.HazelcastPort > 65535 {
		return nil, ErrInvalidHazelcastPort
	}

	if s.hostProvider == nil {
		return &PrecheckResult{
			Success: false,
			Message: locale.Pick(ctx, "主机提供者未配置", "Host provider not configured"),
			Checks:  []*PrecheckCheckItem{},
		}, nil
	}

	hostInfo, err := s.hostProvider.GetHostByID(ctx, req.HostID)
	if err != nil {
		return nil, err
	}

	result := &PrecheckResult{
		Success: true,
		Checks:  make([]*PrecheckCheckItem, 0),
	}

	agentCheck := &PrecheckCheckItem{
		Name: "agent_status",
	}
	if hostInfo.AgentStatus != "installed" {
		agentCheck.Status = PrecheckStatusFailed
		agentCheck.Message = locale.Pick(ctx, "Agent 未安装", "Agent is not installed")
		result.Success = false
	} else if !hostInfo.IsOnline(s.heartbeatTimeout) {
		agentCheck.Status = PrecheckStatusFailed
		agentCheck.Message = locale.Pick(ctx, "Agent 离线", "Agent is offline")
		result.Success = false
	} else {
		agentCheck.Status = PrecheckStatusPassed
		agentCheck.Message = locale.Pick(ctx, "Agent 已安装且在线", "Agent is installed and online")
	}
	result.Checks = append(result.Checks, agentCheck)

	if agentCheck.Status == PrecheckStatusFailed {
		result.Message = locale.Pick(ctx, "Agent 不可用，无法执行预检查", "Agent is not available, cannot perform precheck")
		return result, nil
	}

	portCheck := &PrecheckCheckItem{
		Name: "port_listening",
	}
	if s.agentSender != nil && hostInfo.AgentID != "" {
		params := map[string]string{
			"port": fmt.Sprintf("%d", req.HazelcastPort),
		}
		success, _, err := s.agentSender.SendCommand(ctx, hostInfo.AgentID, "check_port", params)
		if err != nil {
			portCheck.Status = PrecheckStatusFailed
			portCheck.Message = locale.Pick(ctx, fmt.Sprintf("检查端口失败: %v", err), fmt.Sprintf("Failed to check port: %v", err))
			result.Success = false
		} else if success {
			portCheck.Status = PrecheckStatusPassed
			portCheck.Message = locale.Pick(ctx, fmt.Sprintf("端口 %d 正在监听（SeaTunnel 正在运行）", req.HazelcastPort), fmt.Sprintf("Port %d is listening (SeaTunnel is running)", req.HazelcastPort))
		} else {
			portCheck.Status = PrecheckStatusFailed
			portCheck.Message = locale.Pick(ctx, fmt.Sprintf("端口 %d 未监听（SeaTunnel 未运行）", req.HazelcastPort), fmt.Sprintf("Port %d is not listening (SeaTunnel is not running)", req.HazelcastPort))
			result.Success = false
		}
	} else {
		portCheck.Status = PrecheckStatusSkipped
		portCheck.Message = locale.Pick(ctx, "Agent 命令发送器未配置", "Agent command sender not configured")
	}
	result.Checks = append(result.Checks, portCheck)

	installDir := req.InstallDir
	if installDir == "" {
		installDir = "/opt/seatunnel"
	}
	dirCheck := &PrecheckCheckItem{
		Name: "directory_check",
	}
	if s.agentSender != nil && hostInfo.AgentID != "" {
		params := map[string]string{
			"path": installDir,
		}
		success, _, err := s.agentSender.SendCommand(ctx, hostInfo.AgentID, "check_directory", params)
		if err != nil {
			dirCheck.Status = PrecheckStatusFailed
			dirCheck.Message = locale.Pick(ctx, fmt.Sprintf("检查目录失败: %v", err), fmt.Sprintf("Failed to check directory: %v", err))
			result.Success = false
		} else if success {
			dirCheck.Status = PrecheckStatusPassed
			dirCheck.Message = locale.Pick(ctx, fmt.Sprintf("目录 %s 存在且可写", installDir), fmt.Sprintf("Directory %s exists and is writable", installDir))
		} else {
			dirCheck.Status = PrecheckStatusFailed
			dirCheck.Message = locale.Pick(ctx, fmt.Sprintf("目录 %s 不存在或不可写", installDir), fmt.Sprintf("Directory %s does not exist or is not writable", installDir))
			result.Success = false
		}
	} else {
		dirCheck.Status = PrecheckStatusSkipped
		dirCheck.Message = locale.Pick(ctx, "Agent 命令发送器未配置", "Agent command sender not configured")
	}
	result.Checks = append(result.Checks, dirCheck)

	apiV1Check := &PrecheckCheckItem{
		Name: "seatunnel_api_v1",
	}
	if s.agentSender != nil && hostInfo.AgentID != "" {
		params := map[string]string{
			"url": fmt.Sprintf("http://127.0.0.1:%d/hazelcast/rest/maps/overview", req.HazelcastPort),
		}
		success, _, err := s.agentSender.SendCommand(ctx, hostInfo.AgentID, "check_http", params)
		if err != nil {
			apiV1Check.Status = PrecheckStatusFailed
			apiV1Check.Message = locale.Pick(ctx, fmt.Sprintf("检查 SeaTunnel API V1 失败: %v", err), fmt.Sprintf("Failed to check SeaTunnel API V1: %v", err))
			result.Success = false
		} else if success {
			apiV1Check.Status = PrecheckStatusPassed
			apiV1Check.Message = locale.Pick(ctx, "SeaTunnel REST API V1 可访问", "SeaTunnel REST API V1 is accessible")
		} else {
			apiV1Check.Status = PrecheckStatusFailed
			apiV1Check.Message = locale.Pick(ctx, "SeaTunnel REST API V1 不可访问", "SeaTunnel REST API V1 is not accessible")
			result.Success = false
		}
	} else {
		apiV1Check.Status = PrecheckStatusSkipped
		apiV1Check.Message = locale.Pick(ctx, "Agent 命令发送器未配置", "Agent command sender not configured")
	}
	result.Checks = append(result.Checks, apiV1Check)

	if req.APIPort > 0 {
		apiV2Check := &PrecheckCheckItem{
			Name: "seatunnel_api_v2",
		}
		if s.agentSender != nil && hostInfo.AgentID != "" {
			params := map[string]string{
				"url": fmt.Sprintf("http://127.0.0.1:%d/overview", req.APIPort),
			}
			success, _, err := s.agentSender.SendCommand(ctx, hostInfo.AgentID, "check_http", params)
			if err != nil {
				apiV2Check.Status = PrecheckStatusFailed
				apiV2Check.Message = locale.Pick(ctx, fmt.Sprintf("检查 SeaTunnel API V2 失败: %v", err), fmt.Sprintf("Failed to check SeaTunnel API V2: %v", err))
				result.Success = false
			} else if success {
				apiV2Check.Status = PrecheckStatusPassed
				apiV2Check.Message = locale.Pick(ctx, "SeaTunnel REST API V2 可访问", "SeaTunnel REST API V2 is accessible")
			} else {
				apiV2Check.Status = PrecheckStatusFailed
				apiV2Check.Message = locale.Pick(ctx, "SeaTunnel REST API V2 不可访问", "SeaTunnel REST API V2 is not accessible")
				result.Success = false
			}
		} else {
			apiV2Check.Status = PrecheckStatusSkipped
			apiV2Check.Message = locale.Pick(ctx, "Agent 命令发送器未配置", "Agent command sender not configured")
		}
		result.Checks = append(result.Checks, apiV2Check)
	}

	if result.Success {
		result.Message = locale.Pick(ctx, "所有预检查通过", "All precheck passed")
	} else {
		result.Message = locale.Pick(ctx, "部分预检查失败", "Some precheck failed")
	}

	return result, nil
}

func isAgentCommandTimeout(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "command execution timeout") ||
		strings.Contains(msg, "context deadline exceeded")
}

func (s *Service) ClearNodeProcessForRestart(ctx context.Context, nodeID uint) error {
	if err := s.repo.UpdateNodeProcess(ctx, nodeID, 0, "stopped"); err != nil {
		return err
	}
	return s.repo.UpdateNodeStatus(ctx, nodeID, NodeStatusStopped)
}

func (s *Service) ClearClusterProcessesForRestart(ctx context.Context, clusterID uint) error {
	nodes, err := s.repo.GetNodesByClusterID(ctx, clusterID)
	if err != nil {
		return err
	}
	for _, node := range nodes {
		_ = s.repo.UpdateNodeProcess(ctx, node.ID, 0, "stopped")
		_ = s.repo.UpdateNodeStatus(ctx, node.ID, NodeStatusStopped)
	}
	return nil
}

func (s *Service) detectAndUpdateNodeProcess(ctx context.Context, node *ClusterNode, hostID uint) {
	if s.hostProvider == nil || s.agentSender == nil {
		return
	}

	hostInfo, err := s.hostProvider.GetHostByID(ctx, hostID)
	if err != nil || hostInfo.AgentID == "" {
		return
	}

	if !hostInfo.IsOnline(s.heartbeatTimeout) {
		return
	}

	role := "hybrid"
	if node.Role == NodeRoleMaster {
		role = "master"
	} else if node.Role == NodeRoleWorker {
		role = "worker"
	}

	params := map[string]string{
		"role":        role,
		"install_dir": node.InstallDir,
	}

	success, message, err := s.agentSender.SendCommand(ctx, hostInfo.AgentID, "check_process", params)
	if err != nil {
		return
	}

	if success {
		pid := extractPIDFromMessage(message)
		if pid > 0 {
			_ = s.repo.UpdateNodeProcess(ctx, node.ID, pid, "running")
			_ = s.repo.UpdateNodeStatus(ctx, node.ID, NodeStatusRunning)
		} else {
			_ = s.repo.UpdateNodeStatus(ctx, node.ID, NodeStatusRunning)
		}
		return
	}
	_ = s.repo.UpdateNodeProcess(ctx, node.ID, 0, "stopped")
}

func extractPIDFromMessage(message string) int {
	type ProcessResult struct {
		Success bool              `json:"success"`
		Message string            `json:"message"`
		Details map[string]string `json:"details"`
	}

	var result ProcessResult
	if err := json.Unmarshal([]byte(message), &result); err == nil {
		if pidStr, ok := result.Details["pid"]; ok {
			if pid, err := strconv.Atoi(pidStr); err == nil {
				return pid
			}
		}
	}

	if idx := strings.Index(message, "PID="); idx >= 0 {
		pidStr := message[idx+4:]
		if endIdx := strings.IndexAny(pidStr, ", \t\n"); endIdx > 0 {
			pidStr = pidStr[:endIdx]
		}
		if pid, err := strconv.Atoi(pidStr); err == nil {
			return pid
		}
	}

	return 0
}

func (s *Service) StartNode(ctx context.Context, clusterID uint, nodeID uint) (*OperationResult, error) {
	return s.executeNodeOperation(ctx, clusterID, nodeID, OperationStart)
}

func (s *Service) EnsureNodeForInstallation(ctx context.Context, clusterID uint, hostID uint, role string, installDir string, hazelcastPort int, apiPort int, workerPort int, javaHome string) error {
	normalizedJavaHome, err := javaruntime.Validate(javaHome)
	if err != nil {
		return err
	}
	cluster, err := s.repo.GetByID(ctx, clusterID, false)
	if err != nil {
		return err
	}
	if err := s.ensureHostReady(ctx, hostID); err != nil {
		return err
	}

	desired, err := buildNodeForCreate(clusterID, hostID, cluster, NodeRole(role), installDir, hazelcastPort, apiPort, workerPort, nil)
	if err != nil {
		return err
	}
	desired.JavaHome = normalizedJavaHome
	existing, err := s.repo.GetNodeByClusterAndHostAndRole(ctx, clusterID, hostID, string(desired.Role))
	if err != nil {
		return err
	}
	if existing == nil {
		if err := s.repo.AddNode(ctx, desired); err != nil {
			return err
		}
		s.updateClusterStatusFromNodes(ctx, clusterID)
		s.notifyClusterTopologyChanged(ctx, clusterID)
		return nil
	}

	existing.InstallDir = desired.InstallDir
	existing.HazelcastPort = desired.HazelcastPort
	existing.APIPort = desired.APIPort
	existing.WorkerPort = desired.WorkerPort
	existing.JavaHome = desired.JavaHome
	if err := s.repo.UpdateNode(ctx, existing); err != nil {
		return err
	}
	if existing.Status == NodeStatusRunning || existing.ProcessPID > 0 {
		s.pushMonitorConfigToHost(ctx, clusterID, hostID)
	}
	s.notifyClusterTopologyChanged(ctx, clusterID)
	return nil
}

func (s *Service) StartNodeByClusterAndHost(ctx context.Context, clusterID uint, hostID uint) (bool, string, error) {
	node, err := s.repo.GetNodeByClusterAndHost(ctx, clusterID, hostID)
	if err != nil {
		return false, "", fmt.Errorf("failed to find node: %w", err)
	}
	if node == nil {
		return false, "", fmt.Errorf("node not found for cluster %d and host %d", clusterID, hostID)
	}
	result, err := s.executeNodeOperation(ctx, clusterID, node.ID, OperationStart)
	if err != nil {
		return false, "", err
	}
	if len(result.NodeResults) > 0 {
		return result.NodeResults[0].Success, result.NodeResults[0].Message, nil
	}
	return result.Success, result.Message, nil
}

func (s *Service) StartNodeByClusterAndHostAndRole(ctx context.Context, clusterID uint, hostID uint, role string) (bool, string, error) {
	cluster, err := s.repo.GetByID(ctx, clusterID, false)
	if err != nil {
		return false, "", err
	}

	normalizedRole, err := normalizeNodeRoleForDeployment(cluster.DeploymentMode, NodeRole(role))
	if err != nil {
		return false, "", err
	}

	node, err := s.repo.GetNodeByClusterAndHostAndRole(ctx, clusterID, hostID, string(normalizedRole))
	if err != nil {
		return false, "", fmt.Errorf("failed to find node: %w", err)
	}
	if node == nil {
		return false, "", fmt.Errorf("node not found for cluster %d, host %d, role %s", clusterID, hostID, normalizedRole)
	}
	result, err := s.executeNodeOperation(ctx, clusterID, node.ID, OperationStart)
	if err != nil {
		return false, "", err
	}
	if len(result.NodeResults) > 0 {
		return result.NodeResults[0].Success, result.NodeResults[0].Message, nil
	}
	return result.Success, result.Message, nil
}

func (s *Service) StopNode(ctx context.Context, clusterID uint, nodeID uint) (*OperationResult, error) {
	return s.executeNodeOperation(ctx, clusterID, nodeID, OperationStop)
}

func (s *Service) RestartNode(ctx context.Context, clusterID uint, nodeID uint) (*OperationResult, error) {
	return s.executeNodeOperation(ctx, clusterID, nodeID, OperationRestart)
}

func (s *Service) restartNodeWithResolvedSpec(ctx context.Context, clusterID uint, node *ClusterNode) (*OperationResult, error) {
	if node == nil {
		return nil, fmt.Errorf("node is required")
	}
	cluster, err := s.repo.GetByID(ctx, clusterID, false)
	if err != nil {
		return nil, err
	}
	return s.executeNodeOperationWithResolvedNode(ctx, cluster, node, OperationRestart)
}

func (s *Service) executeNodeOperation(ctx context.Context, clusterID uint, nodeID uint, operation OperationType) (*OperationResult, error) {
	node, err := s.repo.GetNodeByID(ctx, nodeID)
	if err != nil {
		return nil, err
	}

	if node.ClusterID != clusterID {
		return nil, ErrNodeNotFound
	}

	cluster, err := s.repo.GetByID(ctx, clusterID, false)
	if err != nil {
		return nil, err
	}
	return s.executeNodeOperationWithResolvedNode(ctx, cluster, node, operation)
}

func (s *Service) executeNodeOperationWithResolvedNode(ctx context.Context, cluster *Cluster, node *ClusterNode, operation OperationType) (*OperationResult, error) {
	result := &OperationResult{
		ClusterID:   cluster.ID,
		Operation:   operation,
		Success:     true,
		NodeResults: make([]*NodeOperationResult, 0, 1),
	}

	nodeResult := &NodeOperationResult{
		NodeID: node.ID,
		HostID: node.HostID,
	}

	if s.hostProvider != nil {
		hostInfo, err := s.hostProvider.GetHostByID(ctx, node.HostID)
		if err != nil {
			return nil, fmt.Errorf("failed to get host information: %w", err)
		}

		nodeResult.HostName = hostInfo.Name

		if !hostInfo.IsOnline(s.heartbeatTimeout) {
			return nil, fmt.Errorf("host '%s' is offline, cannot execute %s operation", hostInfo.Name, operation)
		}

		if hostInfo.AgentID == "" {
			return nil, fmt.Errorf("agent not installed on host '%s'", hostInfo.Name)
		}

		if s.agentSender == nil {
			return nil, fmt.Errorf("agent sender not configured")
		}

		installDir := node.InstallDir
		if installDir == "" {
			installDir = cluster.InstallDir
		}

		params := map[string]string{
			"cluster_id":   fmt.Sprintf("%d", cluster.ID),
			"node_id":      fmt.Sprintf("%d", node.ID),
			"role":         string(node.Role),
			"install_dir":  installDir,
			"process_name": processidentity.ManagedName(installDir, string(node.Role)),
		}

		success, message, err := s.agentSender.SendCommand(ctx, hostInfo.AgentID, string(operation), params)
		if err != nil {
			if operation == OperationRestart && isAgentCommandTimeout(err) {
				nodeResult.Success = true
				nodeResult.Message = locale.Pick(ctx, "已受理，Agent 响应超时", "restart accepted; agent response timed out")
			} else {
				return nil, fmt.Errorf("failed to send command to agent: %w", err)
			}
		} else {
			nodeResult.Success = success
			nodeResult.Message = message
			if !success && isIdempotentLifecycleOutcome(operation, message) {
				nodeResult.Success = true
			}
			if !nodeResult.Success {
				result.Success = false
			}
		}
	} else {
		return nil, fmt.Errorf("host provider not configured")
	}

	if nodeResult.Success && (operation == OperationStart || operation == OperationRestart) {
		s.beginMemberGrace(cluster.ID)
		time.Sleep(2 * time.Second)
	}
	applyNodeLifecycleStatus(ctx, s, node, operation, nodeResult.Success)

	result.NodeResults = append(result.NodeResults, nodeResult)
	finalizeLifecycleOperationResult(result)

	s.updateClusterStatusFromNodes(ctx, cluster.ID)

	return result, nil
}

func isIdempotentLifecycleOutcome(operation OperationType, message string) bool {
	msg := strings.ToLower(message)
	switch operation {
	case OperationStart:
		return strings.Contains(msg, "already running")
	case OperationStop:
		return strings.Contains(msg, "already stopped") || strings.Contains(msg, "process not found")
	default:
		return false
	}
}

func applyNodeLifecycleStatus(ctx context.Context, s *Service, node *ClusterNode, operation OperationType, success bool) {
	if node == nil || s == nil {
		return
	}
	if !success {
		_ = s.repo.UpdateNodeStatus(ctx, node.ID, NodeStatusError)
		return
	}
	switch operation {
	case OperationStart:
		_ = s.repo.UpdateNodeStatus(ctx, node.ID, NodeStatusRunning)
		s.detectAndUpdateNodeProcess(ctx, node, node.HostID)
	case OperationRestart:
		_ = s.repo.UpdateNodeProcess(ctx, node.ID, 0, "stopped")
		_ = s.repo.UpdateNodeStatus(ctx, node.ID, NodeStatusStopped)
		s.detectAndUpdateNodeProcess(ctx, node, node.HostID)
	case OperationStop:
		_ = s.repo.UpdateNodeStatus(ctx, node.ID, NodeStatusStopped)
		_ = s.repo.UpdateNodeProcess(ctx, node.ID, 0, "stopped")
	}
}

func finalizeLifecycleOperationResult(result *OperationResult) {
	if result == nil {
		return
	}
	total := len(result.NodeResults)
	succeeded := 0
	for _, nodeResult := range result.NodeResults {
		if nodeResult != nil && nodeResult.Success {
			succeeded++
		}
	}
	result.Success = total > 0 && succeeded == total
	switch {
	case total == 0:
		result.Message = "No nodes to operate"
	case succeeded == total:
		result.Message = "Operation completed successfully"
	case succeeded == 0:
		result.Message = fmt.Sprintf("Operation failed on all %d nodes", total)
	default:
		result.Message = fmt.Sprintf("Partial failure: %d/%d nodes succeeded", succeeded, total)
	}
}

func (s *Service) updateClusterStatusFromNodes(ctx context.Context, clusterID uint) {
	nodes, err := s.repo.GetNodesByClusterID(ctx, clusterID)
	if err != nil || len(nodes) == 0 {
		return
	}

	valueNodes := make([]ClusterNode, len(nodes))
	for i, n := range nodes {
		if n != nil {
			valueNodes[i] = *n
		}
	}
	newStatus, ok := deriveClusterStatusFromNodes(valueNodes)
	if !ok {
		return
	}

	logger.DebugF(ctx, "[Cluster] updateClusterStatusFromNodes: cluster_id=%d, node_count=%d, newStatus=%s",
		clusterID, len(nodes), newStatus)

	_ = s.repo.UpdateStatusIfChanged(ctx, clusterID, newStatus)
}

type GetNodeLogsRequest struct {
	Lines     int    `json:"lines" form:"lines"`
	Mode      string `json:"mode" form:"mode"`
	Filter    string `json:"filter" form:"filter"`
	Date      string `json:"date" form:"date"`
	StartTime string `json:"start_time" form:"start_time"`
	EndTime   string `json:"end_time" form:"end_time"`
	Level     string `json:"level" form:"level"`
	Regex     bool   `json:"regex" form:"regex"`
	Context   int    `json:"context" form:"context"`
	File      string `json:"file" form:"file"`
}

func (s *Service) resolveNodeLogTarget(ctx context.Context, clusterID uint, nodeID uint, req *GetNodeLogsRequest) (string, string, error) {
	node, err := s.repo.GetNodeByID(ctx, nodeID)
	if err != nil {
		return "", "", err
	}

	if node.ClusterID != clusterID {
		return "", "", ErrNodeNotFound
	}

	cluster, err := s.repo.GetByID(ctx, clusterID, false)
	if err != nil {
		return "", "", err
	}

	if s.hostProvider == nil {
		return "", "", fmt.Errorf("host provider not configured")
	}

	hostInfo, err := s.hostProvider.GetHostByID(ctx, node.HostID)
	if err != nil {
		return "", "", err
	}

	if !hostInfo.IsOnline(s.heartbeatTimeout) {
		return "", "", fmt.Errorf("host is offline")
	}

	if s.agentSender == nil || hostInfo.AgentID == "" {
		return "", "", fmt.Errorf("agent sender not configured")
	}

	installDir := strings.TrimSpace(node.InstallDir)
	if installDir == "" {
		installDir = strings.TrimSpace(cluster.InstallDir)
	}
	if installDir == "" {
		installDir = seatunnel.DefaultInstallDir(cluster.Version)
	}

	var logFile string
	if cluster.DeploymentMode == DeploymentModeHybrid {
		logFile = fmt.Sprintf("%s/logs/seatunnel-engine-server.log", installDir)
	} else {
		switch node.Role {
		case NodeRoleMaster:
			logFile = fmt.Sprintf("%s/logs/seatunnel-engine-master.log", installDir)
		case NodeRoleWorker:
			logFile = fmt.Sprintf("%s/logs/seatunnel-engine-worker.log", installDir)
		default:
			logFile = fmt.Sprintf("%s/logs/seatunnel-engine-server.log", installDir)
		}
	}

	if req != nil {
		if err := validateNodeLogRequest(req); err != nil {
			return "", "", err
		}
		if strings.TrimSpace(req.File) != "" {
			name := strings.TrimSpace(req.File)
			logFile = path.Join(path.Dir(logFile), name)
		}
	}

	return hostInfo.AgentID, logFile, nil
}

func invalidClusterLogSiblingName(name string) bool {
	return name == "." || name == ".." || strings.ContainsAny(name, `/\?*[]`+"\x00")
}

func validateClusterLogDateSuffix(date string) error {
	trimmed := strings.TrimSpace(date)
	if invalidClusterLogSiblingName(trimmed) {
		return fmt.Errorf("%w: log date must be a file suffix without path separators or wildcards", ErrInvalidNodeLogRequest)
	}
	return nil
}

func validateNodeLogRequest(req *GetNodeLogsRequest) error {
	if req == nil {
		return nil
	}
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	switch mode {
	case "", "tail", "head", "all":
	default:
		return fmt.Errorf("%w: unsupported log mode %q", ErrInvalidNodeLogRequest, req.Mode)
	}
	if err := validateClusterLogDateSuffix(req.Date); err != nil {
		return err
	}
	if file := strings.TrimSpace(req.File); file != "" && invalidClusterLogSiblingName(file) {
		return fmt.Errorf("%w: log file must be a sibling file name inside the node log directory", ErrInvalidNodeLogRequest)
	}
	if startRaw := strings.TrimSpace(req.StartTime); startRaw != "" {
		if _, err := time.Parse(time.RFC3339, startRaw); err != nil {
			return fmt.Errorf("%w: start_time must be RFC3339", ErrInvalidNodeLogRequest)
		}
	}
	if endRaw := strings.TrimSpace(req.EndTime); endRaw != "" {
		if _, err := time.Parse(time.RFC3339, endRaw); err != nil {
			return fmt.Errorf("%w: end_time must be RFC3339", ErrInvalidNodeLogRequest)
		}
	}
	if req.Regex && strings.TrimSpace(req.Filter) != "" {
		if len(req.Filter) > 512 {
			return fmt.Errorf("%w: filter regex exceeds 512 characters", ErrInvalidNodeLogRequest)
		}
		if _, err := regexp.Compile(req.Filter); err != nil {
			return fmt.Errorf("%w: invalid filter regex: %v", ErrInvalidNodeLogRequest, err)
		}
	}
	return nil
}

func (s *Service) GetNodeLogs(ctx context.Context, clusterID uint, nodeID uint, req *GetNodeLogsRequest) (string, error) {
	if req == nil {
		req = &GetNodeLogsRequest{}
	}
	agentID, logFile, err := s.resolveNodeLogTarget(ctx, clusterID, nodeID, req)
	if err != nil {
		return "", err
	}

	lines := req.Lines
	if lines <= 0 {
		lines = 100
	}
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode == "" {
		mode = "tail"
	}

	installDir := path.Dir(path.Dir(logFile))
	params := map[string]string{
		"log_file":    logFile,
		"install_dir": installDir,
		"lines":       fmt.Sprintf("%d", lines),
		"mode":        mode,
	}
	if req.Filter != "" {
		params["filter"] = req.Filter
	}
	if req.Date != "" {
		params["date"] = req.Date
	}
	if req.StartTime != "" {
		params["start_time"] = req.StartTime
	}
	if req.EndTime != "" {
		params["end_time"] = req.EndTime
	}
	if req.Level != "" {
		params["level"] = req.Level
	}
	if req.Regex {
		params["regex"] = "true"
	}
	if req.Context > 0 {
		params["context"] = fmt.Sprintf("%d", req.Context)
	}

	success, message, err := s.agentSender.SendCommand(ctx, agentID, "get_logs", params)
	if err != nil {
		return "", fmt.Errorf("failed to get logs: %v", err)
	}

	if !success {
		return "", fmt.Errorf("failed to get logs: %s", message)
	}

	return audit.RedactText(message), nil
}

type nodeLogChunkPayload struct {
	Logs       string `json:"logs"`
	Offset     int64  `json:"offset"`
	NextOffset int64  `json:"next_offset"`
	FileSize   int64  `json:"file_size"`
	EOF        bool   `json:"eof"`
}

func parseNodeLogChunkPayload(raw string) (*nodeLogChunkPayload, bool) {
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "{") {
		return nil, false
	}
	var payload nodeLogChunkPayload
	if err := json.Unmarshal([]byte(trimmed), &payload); err != nil {
		return nil, false
	}
	if !payload.EOF && payload.NextOffset <= 0 && payload.FileSize <= 0 && payload.Logs == "" {
		return nil, false
	}
	return &payload, true
}

const nodeLogDownloadChunkSize = 512 * 1024

type chunkedNodeLogsReader struct {
	ctx        context.Context
	sender     AgentCommandSender
	agentID    string
	logFile    string
	filter     string
	date       string
	nextOffset int64
	remaining  int64
	eof        bool
	buf        string
	pos        int
}

func (r *chunkedNodeLogsReader) Read(p []byte) (int, error) {
	for {
		if r.pos < len(r.buf) {
			n := copy(p, r.buf[r.pos:])
			r.pos += n
			return n, nil
		}
		if r.eof || r.remaining <= 0 {
			return 0, io.EOF
		}
		limit := int64(nodeLogDownloadChunkSize)
		if limit > r.remaining {
			limit = r.remaining
		}
		params := map[string]string{
			"log_file":    r.logFile,
			"mode":        "chunk",
			"offset":      strconv.FormatInt(r.nextOffset, 10),
			"limit_bytes": strconv.FormatInt(limit, 10),
		}
		if r.filter != "" {
			params["filter"] = r.filter
		}
		if r.date != "" {
			params["date"] = r.date
		}
		success, message, err := r.sender.SendCommand(r.ctx, r.agentID, "get_logs", params)
		if err != nil {
			return 0, fmt.Errorf("failed to get logs: %w", err)
		}
		if !success {
			return 0, fmt.Errorf("failed to get logs: %s", message)
		}
		payload, ok := parseNodeLogChunkPayload(message)
		if !ok {
			return 0, io.EOF
		}
		if payload.NextOffset <= r.nextOffset && !payload.EOF {
			r.eof = true
		} else {
			r.nextOffset = payload.NextOffset
			r.eof = payload.EOF || (payload.FileSize > 0 && payload.NextOffset >= payload.FileSize)
		}
		chunk := payload.Logs
		if int64(len(chunk)) > r.remaining {
			chunk = chunk[:r.remaining]
			r.eof = true
		}
		r.remaining -= int64(len(chunk))
		r.buf = chunk
		r.pos = 0
	}
}

func (r *chunkedNodeLogsReader) Close() error {
	r.eof = true
	r.buf = ""
	return nil
}

func (s *Service) OpenNodeLogsDownload(ctx context.Context, clusterID uint, nodeID uint, req *GetNodeLogsRequest) (io.ReadCloser, error) {
	if req == nil {
		req = &GetNodeLogsRequest{}
	}
	trimmedMode := strings.ToLower(strings.TrimSpace(req.Mode))
	if trimmedMode != "" && trimmedMode != "all" {
		logs, err := s.GetNodeLogs(ctx, clusterID, nodeID, req)
		if err != nil {
			return nil, err
		}
		return io.NopCloser(strings.NewReader(logs)), nil
	}
	if req.Lines > 0 {
		effective := *req
		if trimmedMode == "" {
			effective.Mode = "tail"
		}
		logs, err := s.GetNodeLogs(ctx, clusterID, nodeID, &effective)
		if err != nil {
			return nil, err
		}
		return io.NopCloser(strings.NewReader(logs)), nil
	}

	agentID, logFile, err := s.resolveNodeLogTarget(ctx, clusterID, nodeID, req)
	if err != nil {
		return nil, err
	}

	params := map[string]string{
		"log_file":    logFile,
		"mode":        "chunk",
		"offset":      "0",
		"limit_bytes": strconv.Itoa(nodeLogDownloadChunkSize),
	}
	if req.Filter != "" {
		params["filter"] = req.Filter
	}
	if req.Date != "" {
		params["date"] = req.Date
	}

	success, message, err := s.agentSender.SendCommand(ctx, agentID, "get_logs", params)
	if err != nil {
		return nil, fmt.Errorf("failed to get logs: %w", err)
	}
	if !success {
		return nil, fmt.Errorf("failed to get logs: %s", message)
	}

	firstChunk, ok := parseNodeLogChunkPayload(message)
	if !ok {
		fallbackReq := &GetNodeLogsRequest{
			Mode:   "all",
			Filter: req.Filter,
			Date:   req.Date,
		}
		logs, fallbackErr := s.GetNodeLogs(ctx, clusterID, nodeID, fallbackReq)
		if fallbackErr != nil {
			return nil, fallbackErr
		}
		return io.NopCloser(strings.NewReader(logs)), nil
	}

	maxBytes := k8s.MaxPodLogDownloadBytes
	initial := firstChunk.Logs
	eof := firstChunk.EOF || (firstChunk.FileSize > 0 && firstChunk.NextOffset >= firstChunk.FileSize)
	if int64(len(initial)) >= maxBytes {
		initial = initial[:maxBytes]
		eof = true
	}
	return &chunkedNodeLogsReader{
		ctx:        ctx,
		sender:     s.agentSender,
		agentID:    agentID,
		logFile:    logFile,
		filter:     req.Filter,
		date:       req.Date,
		nextOffset: firstChunk.NextOffset,
		remaining:  maxBytes - int64(len(initial)),
		eof:        eof,
		buf:        initial,
	}, nil
}

func (s *Service) GetNodeByHostAndInstallDirAndRole(ctx context.Context, hostID uint, installDir, role string) (clusterID, nodeID uint, found bool, err error) {
	return s.repo.GetNodeByHostAndInstallDirAndRole(ctx, hostID, installDir, role)
}

func (s *Service) GetClusterNodesWithAgentInfo(ctx context.Context, clusterID uint) ([]*NodeInfo, error) {
	nodes, err := s.repo.GetNodesByClusterID(ctx, clusterID)
	if err != nil {
		return nil, err
	}

	nodeInfos := make([]*NodeInfo, 0, len(nodes))
	for _, node := range nodes {
		nodeInfo := &NodeInfo{
			ID:            node.ID,
			ClusterID:     node.ClusterID,
			HostID:        node.HostID,
			Role:          node.Role,
			InstallDir:    node.InstallDir,
			HazelcastPort: node.HazelcastPort,
			APIPort:       node.APIPort,
			WorkerPort:    node.WorkerPort,
			Status:        node.Status,
			ProcessPID:    node.ProcessPID,
			JavaHome:      node.JavaHome,
			CreatedAt:     node.CreatedAt,
			UpdatedAt:     node.UpdatedAt,
		}

		if s.hostProvider != nil {
			hostInfo, err := s.hostProvider.GetHostByID(ctx, node.HostID)
			if err == nil {
				nodeInfo.HostName = hostInfo.Name
				nodeInfo.HostEnvironment = hostInfo.Environment
				nodeInfo.HostIP = hostInfo.IPAddress
				nodeInfo.IsOnline = hostInfo.IsOnline(s.heartbeatTimeout)
				if !nodeInfo.IsOnline {
					nodeInfo.Status = NodeStatusOffline
				}
			} else {
				nodeInfo.IsOnline = false
				nodeInfo.Status = NodeStatusOffline
			}
		}

		nodeInfos = append(nodeInfos, nodeInfo)
	}

	return nodeInfos, nil
}

func (s *Service) GetNodesByHostID(ctx context.Context, hostID uint) ([]*ClusterNode, error) {
	return s.repo.GetNodesByHostID(ctx, hostID)
}

func (s *Service) UpdateNodeProcessStatus(ctx context.Context, nodeID uint, pid int, status string) error {
	logger.DebugF(ctx, "[Cluster] UpdateNodeProcessStatus: nodeID=%d, pid=%d, status=%s", nodeID, pid, status)
	return s.repo.UpdateNodeProcessStatus(ctx, nodeID, pid, status)
}

func (s *Service) RefreshClusterStatusFromNodes(ctx context.Context, clusterID uint) {
	s.updateClusterStatusFromNodes(ctx, clusterID)
}

func (c ClusterConfig) ExternalJobDiscoveryOverride() *bool {
	if len(c) == 0 {
		return nil
	}
	switch value := c["external_job_discovery_enabled"].(type) {
	case bool:
		return &value
	case string:
		switch strings.ToLower(strings.TrimSpace(value)) {
		case "true", "1", "yes":
			enabled := true
			return &enabled
		case "false", "0", "no":
			disabled := false
			return &disabled
		}
	}
	return nil
}

func (s *Service) ListExternalDiscoveryClusterIDs(ctx context.Context) ([]uint, error) {
	clusters, _, err := s.repo.List(ctx, nil)
	if err != nil {
		return nil, err
	}
	ids := make([]uint, 0, len(clusters))
	for _, item := range clusters {
		if item == nil {
			continue
		}
		if !item.Capabilities().SupportsExternalJobDiscovery {
			continue
		}
		switch item.Status {
		case ClusterStatusCreated, ClusterStatusDeploying, ClusterStatusStopped:
			continue
		}
		if override := item.Config.ExternalJobDiscoveryOverride(); override != nil && !*override {
			continue
		}
		ids = append(ids, item.ID)
	}
	return ids, nil
}

func (s *Service) IsKubernetesCluster(ctx context.Context, clusterID uint) bool {
	c, err := s.repo.GetByID(ctx, clusterID, false)
	if err != nil || c == nil {
		return false
	}
	return c.IsKubernetes()
}

func (s *Service) IsKubernetesApplicationTemplate(ctx context.Context, clusterID uint) bool {
	c, err := s.repo.GetByID(ctx, clusterID, false)
	if err != nil || c == nil {
		return false
	}
	return c.IsK8sAppTemplate()
}

func (s *Service) WriteK8sConfigMapFileByID(ctx context.Context, clusterID uint, fileName, content string) error {
	c, err := s.repo.GetByID(ctx, clusterID, false)
	if err != nil {
		return err
	}
	if c == nil {
		return ErrClusterNotFound
	}
	return s.WriteK8sConfigMapFile(ctx, c, fileName, content, false)
}

func (s *Service) GetK8sSTXCallbackURL(ctx context.Context, clusterID uint) (string, error) {
	c, err := s.repo.GetByID(ctx, clusterID, false)
	if err != nil {
		return "", err
	}
	if c == nil {
		return "", ErrClusterNotFound
	}
	spec := c.K8sCompanionProxyConfig()
	if spec == nil {
		return "", nil
	}
	return strings.TrimSpace(spec.STXCallbackURL), nil
}

func (s *Service) SetK8sSTXCallbackURL(ctx context.Context, clusterID uint, callbackURL string) error {
	c, err := s.repo.GetByID(ctx, clusterID, true)
	if err != nil {
		return err
	}
	if c == nil {
		return ErrClusterNotFound
	}
	if !c.IsKubernetes() {
		return fmt.Errorf("cluster: stx_callback_url override only applies to kubernetes clusters")
	}
	trimmed := strings.TrimSpace(callbackURL)
	switch {
	case infra.IsK8sSession(c.InfraType):
		raw, ok := c.Config["kubernetes"].(map[string]interface{})
		if !ok {
			return fmt.Errorf("cluster: kubernetes session config missing")
		}
		raw["stx_callback_url"] = trimmed
		c.Config["kubernetes"] = raw
		return s.repo.Update(ctx, c)
	case c.IsK8sAppTemplate():
		raw, ok := c.Config["kubernetes_application"].(map[string]interface{})
		if !ok {
			return fmt.Errorf("cluster: kubernetes application config missing")
		}
		raw["stx_callback_url"] = trimmed
		c.Config["kubernetes_application"] = raw
		delete(c.Config, "kubernetes")
		return s.repo.Update(ctx, c)
	default:
		return fmt.Errorf("cluster: stx_callback_url override is not supported for this deployment mode")
	}
}

func (s *Service) ReadK8sConfigMapByID(ctx context.Context, clusterID uint) (map[string]string, error) {
	c, err := s.repo.GetByID(ctx, clusterID, false)
	if err != nil {
		return nil, err
	}
	if c == nil {
		return nil, ErrClusterNotFound
	}
	return s.ReadK8sConfigMap(ctx, c)
}
