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
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/LeonYoah/stx/internal/config"
	"github.com/LeonYoah/stx/internal/pkg/embedts"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/LeonYoah/stx/internal/pkg/locale"
	seatunnelmeta "github.com/LeonYoah/stx/internal/seatunnel"
)

const memberProbeTTL = 10 * time.Second

const memberGracePeriod = 3 * time.Minute

type memberProbeResult struct {
	at    time.Time
	known bool
	count int
}

type memberProbeCache struct {
	mu      sync.Mutex
	entries map[uint]memberProbeResult
}

func (c *memberProbeCache) get(nodeID uint, now time.Time) (memberProbeResult, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[nodeID]
	if !ok || now.Sub(entry.at) > memberProbeTTL {
		return memberProbeResult{}, false
	}
	return entry, true
}

func (c *memberProbeCache) put(nodeID uint, result memberProbeResult) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[uint]memberProbeResult)
	}
	c.entries[nodeID] = result
}

type engineProbeResult struct {
	at      time.Time
	known   bool
	healthy bool
	reason  string
}

type engineProbeCache struct {
	mu      sync.Mutex
	entries map[uint]engineProbeResult
}

func (c *engineProbeCache) get(nodeID uint, now time.Time) (engineProbeResult, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[nodeID]
	if !ok || now.Sub(entry.at) > memberProbeTTL {
		return engineProbeResult{}, false
	}
	return entry, true
}

func (c *engineProbeCache) put(nodeID uint, result engineProbeResult) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[uint]engineProbeResult)
	}
	c.entries[nodeID] = result
}

func clusterExpectsRunning(status ClusterStatus) bool {
	switch status {
	case ClusterStatusRunning, ClusterStatusDeploying, ClusterStatusError:
		return true
	default:
		return false
	}
}

func (s *Service) evaluateClusterHealth(ctx context.Context, cluster *Cluster, statusInfo *ClusterStatusInfo) {
	statusInfo.HealthReasons = nil
	statusInfo.HealthReasonDetails = nil
	if cluster != nil && cluster.IsKubernetes() {
		s.evaluateK8sClusterHealth(ctx, cluster, statusInfo)
		return
	}
	if statusInfo.TotalNodes == 0 {
		statusInfo.HealthStatus = HealthStatusUnknown
		return
	}

	reasons := make([]string, 0)
	details := make([]ClusterHealthReason, 0)
	for _, node := range statusInfo.Nodes {
		if node == nil {
			continue
		}
		if !node.IsOnline {
			reasons = append(reasons, locale.Pick(ctx, fmt.Sprintf("节点 %s 离线", nodeLabel(node)), fmt.Sprintf("node %s is offline", nodeLabel(node))))
			details = append(details, ClusterHealthReason{Code: ClusterHealthReasonNodeOffline, Node: nodeLabel(node)})
		}
	}

	expectRunning := cluster != nil && clusterExpectsRunning(cluster.Status)
	runningNodes := make([]*NodeStatusInfo, 0, len(statusInfo.Nodes))
	for _, node := range statusInfo.Nodes {
		if node == nil || !node.IsOnline {
			continue
		}
		if node.Status == NodeStatusRunning {
			runningNodes = append(runningNodes, node)
			continue
		}
		if expectRunning {
			reasons = append(reasons, locale.Pick(ctx, fmt.Sprintf("节点 %s 的 SeaTunnel 进程未运行（状态：%s）", nodeLabel(node), node.Status), fmt.Sprintf("SeaTunnel process on node %s is not running (status: %s)", nodeLabel(node), node.Status)))
			details = append(details, ClusterHealthReason{Code: ClusterHealthReasonProcessNotRunning, Node: nodeLabel(node), Status: string(node.Status)})
		}
	}
	statusInfo.RunningNodes = len(runningNodes)

	if expectRunning && len(runningNodes) >= 2 && !s.inMemberGrace(cluster.ID) {
		memberReasons, memberDetails := s.checkMemberAgreement(ctx, cluster, runningNodes)
		reasons = append(reasons, memberReasons...)
		details = append(details, memberDetails...)
	}

	if expectRunning && len(runningNodes) >= 1 {
		engineReasons, engineDetails := s.checkEngineReadiness(ctx, cluster, runningNodes)
		reasons = append(reasons, engineReasons...)
		details = append(details, engineDetails...)
	}

	statusInfo.HealthReasons = reasons
	statusInfo.HealthReasonDetails = details
	if len(reasons) > 0 {
		statusInfo.HealthStatus = HealthStatusUnhealthy
		return
	}
	if cluster.Status == ClusterStatusDeploying {
		cluster.Status = ClusterStatusRunning
		if err := s.repo.UpdateStatus(ctx, cluster.ID, ClusterStatusRunning); err != nil {
			statusInfo.HealthReasons = append(statusInfo.HealthReasons, locale.Pick(ctx, "状态收敛写入失败: "+err.Error(), "status convergence write failed: "+err.Error()))
		}
	}
	statusInfo.HealthStatus = HealthStatusHealthy
}

func (s *Service) beginMemberGrace(clusterID uint) {
	s.memberGraceUntil.Store(clusterID, time.Now().Add(memberGracePeriod))
}

func (s *Service) inMemberGrace(clusterID uint) bool {
	v, ok := s.memberGraceUntil.Load(clusterID)
	if !ok {
		return false
	}
	deadline, ok := v.(time.Time)
	if !ok {
		return false
	}
	return time.Now().Before(deadline)
}

func (s *Service) checkMemberAgreement(ctx context.Context, cluster *Cluster, runningNodes []*NodeStatusInfo) ([]string, []ClusterHealthReason) {
	if s.agentSender == nil || s.hostProvider == nil || cluster == nil {
		return nil, nil
	}
	nodesByID := make(map[uint]*ClusterNode, len(cluster.Nodes))
	for i := range cluster.Nodes {
		nodesByID[cluster.Nodes[i].ID] = &cluster.Nodes[i]
	}
	expected := len(runningNodes)
	reasons := make([]string, 0)
	details := make([]ClusterHealthReason, 0)
	for _, info := range runningNodes {
		node := nodesByID[info.NodeID]
		if node == nil {
			continue
		}
		probe := s.probeNodeMembers(ctx, node, info.HostIP)
		if !probe.known {
			continue
		}
		count := probe.count
		info.MemberCount = &count
		if count < expected {
			reasons = append(reasons, locale.Pick(ctx, fmt.Sprintf("节点 %s 只看到 %d/%d 个集群成员（可能脑裂）", nodeLabel(info), count, expected), fmt.Sprintf("node %s sees only %d/%d cluster members (possible split brain)", nodeLabel(info), count, expected)))
			details = append(details, ClusterHealthReason{Code: ClusterHealthReasonMemberSplitBrain, Node: nodeLabel(info), ObservedMembers: count, ExpectedMembers: expected})
		}
	}
	return reasons, details
}

func (s *Service) probeNodeMembers(ctx context.Context, node *ClusterNode, hostIP string) memberProbeResult {
	now := time.Now()
	if cached, ok := s.memberProbes.get(node.ID, now); ok {
		return cached
	}
	result := memberProbeResult{at: now}
	port := node.HazelcastPort
	if port <= 0 {
		port = node.WorkerPort
	}
	if port <= 0 {
		s.memberProbes.put(node.ID, result)
		return result
	}
	hostInfo, err := s.hostProvider.GetHostByID(ctx, node.HostID)
	if err != nil || hostInfo == nil || hostInfo.AgentID == "" {
		s.memberProbes.put(node.ID, result)
		return result
	}
	params := map[string]string{
		"port": strconv.Itoa(port),
		"host": hostIP,
	}
	success, message, err := s.agentSender.SendCommand(ctx, hostInfo.AgentID, "check_cluster_members", params)
	if err == nil && success {
		if count, ok := parseMemberCount(message); ok {
			result.known = true
			result.count = count
		}
	}
	s.memberProbes.put(node.ID, result)
	return result
}

func (c ClusterConfig) httpEnabled() (bool, bool) {
	runtime, _ := c["runtime"].(map[string]interface{})
	enabled, ok := runtime["enable_http"].(bool)
	return enabled, ok
}

func (c ClusterConfig) httpDisabled() bool {
	enabled, ok := c.httpEnabled()
	return ok && !enabled
}

type MetricsEndpoint = embedts.MetricsEndpoint

func (node *NodeInfo) MetricsInstance() string {
	if node == nil {
		return ""
	}
	host := strings.TrimSpace(node.HostIP)
	port := node.HazelcastPort
	if port <= 0 && node.Role == NodeRoleWorker {
		port = node.WorkerPort
	}
	if host == "" || strings.ContainsAny(host, "/?#@") || port <= 0 || port > 65535 {
		return ""
	}
	return net.JoinHostPort(host, strconv.Itoa(port))
}

func (c *Cluster) StandaloneMetricsRoute(node *NodeInfo) embedts.NodeRoute {
	const legacyPath = "/hazelcast/rest/instance/metrics"
	path := strings.TrimSpace(config.Config.Observability.SeatunnelMetric.Path)
	if path == "" {
		path = legacyPath
	} else if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	hz := MetricsEndpoint{Kind: "hazelcast", Port: node.HazelcastPort, Path: path}
	if node.Role == NodeRoleWorker && hz.Port <= 0 {
		hz.Port = node.WorkerPort
	}
	route := embedts.NodeRoute{
		ClusterID: c.ID, NodeID: node.ID, Instance: node.MetricsInstance(), Host: strings.TrimSpace(node.HostIP),
		Version: c.Version, Primary: hz, VerifyEngine: node.Role == NodeRoleMaster || node.Role == NodeRoleMasterWorker,
	}
	if !route.VerifyEngine {
		return route
	}
	enabled, known := c.Config.httpEnabled()
	if (known && !enabled) || !seatunnelmeta.IsParseableVersion(c.Version) || !seatunnelmeta.CapabilitiesForVersion(c.Version).SupportsHTTPService {
		return route
	}
	port := node.APIPort
	if port == 0 {
		if ports := c.Config.GetPortConfig(); ports != nil {
			port = ports.MasterAPIPort
		}
	}
	if validateRequiredPort(port, ErrInvalidAPIPort) != nil {
		return route
	}
	api := MetricsEndpoint{Kind: "http", Port: port, Path: path}
	if path == legacyPath {
		api.Path = "/metrics"
	} else if api.RequiresSinglePort() {
		route.Primary = api
		return route
	}
	if enabled {
		route.Primary, route.Alternate = api, hz
	} else {
		route.Alternate = api
	}
	return route
}

func (c *Cluster) StandaloneMetricsEndpoint(node *NodeInfo) MetricsEndpoint {
	route := c.StandaloneMetricsRoute(node)
	if state, ok := route.Target().State(); ok && route.Alternate.Kind != "" && state.Kind == route.Alternate.Kind {
		return route.Alternate
	}
	return route.Primary
}

func (s *Service) checkEngineReadiness(ctx context.Context, cluster *Cluster, runningNodes []*NodeStatusInfo) ([]string, []ClusterHealthReason) {
	if s.agentSender == nil || s.hostProvider == nil || cluster == nil {
		return nil, nil
	}
	nodesByID := make(map[uint]*ClusterNode, len(cluster.Nodes))
	for i := range cluster.Nodes {
		nodesByID[cluster.Nodes[i].ID] = &cluster.Nodes[i]
	}
	reasons := make([]string, 0)
	details := make([]ClusterHealthReason, 0)
	for _, info := range runningNodes {
		node := nodesByID[info.NodeID]
		if node == nil {
			continue
		}
		if node.Role != NodeRoleMaster && node.Role != NodeRoleMasterWorker {
			continue
		}
		probe := s.probeNodeEngine(ctx, node, info.HostIP)
		if !probe.known || probe.healthy {
			continue
		}
		reasons = append(reasons, locale.Pick(ctx, fmt.Sprintf("节点 %s 的 SeaTunnel 引擎未就绪：%s", nodeLabel(info), probe.reason), fmt.Sprintf("SeaTunnel engine on node %s is not ready: %s", nodeLabel(info), probe.reason)))
		metricsNode := buildNodeInfo(node)
		metricsNode.HostIP = info.HostIP
		endpoint := cluster.StandaloneMetricsEndpoint(metricsNode)
		details = append(details, ClusterHealthReason{
			Code: ClusterHealthReasonEngineNotReady, Node: nodeLabel(info), Detail: probe.reason,
			NodeID: node.ID, MetricsPort: endpoint.Port, MetricsPath: endpoint.DiagnosticPath(),
		})
	}
	return reasons, details
}

func (s *Service) probeNodeEngine(ctx context.Context, node *ClusterNode, hostIP string) engineProbeResult {
	now := time.Now()
	if cached, ok := s.engineProbes.get(node.ID, now); ok {
		return cached
	}
	result := engineProbeResult{at: now}
	port := node.HazelcastPort
	if port <= 0 {
		port = node.WorkerPort
	}
	if port <= 0 {
		s.engineProbes.put(node.ID, result)
		return result
	}
	hostInfo, err := s.hostProvider.GetHostByID(ctx, node.HostID)
	if err != nil || hostInfo == nil || hostInfo.AgentID == "" {
		s.engineProbes.put(node.ID, result)
		return result
	}
	_, message, err := s.agentSender.SendCommand(ctx, hostInfo.AgentID, "check_engine_health", map[string]string{
		"port": strconv.Itoa(port),
		"host": hostIP,
	})
	if err == nil {
		result = parseEngineProbe(message, now)
	}
	s.engineProbes.put(node.ID, result)
	return result
}

func parseEngineProbe(message string, now time.Time) engineProbeResult {
	result := engineProbeResult{at: now}
	var payload struct {
		Details map[string]string `json:"details"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(message)), &payload); err != nil {
		return result
	}
	result.known = payload.Details["known"] == "true"
	result.healthy = payload.Details["healthy"] == "true"
	result.reason = strings.TrimSpace(payload.Details["reason"])
	return result
}

func parseMemberCount(message string) (int, bool) {
	var payload struct {
		Details map[string]string `json:"details"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(message)), &payload); err != nil {
		return 0, false
	}
	raw, ok := payload.Details["member_count"]
	if !ok {
		return 0, false
	}
	count, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || count <= 0 {
		return 0, false
	}
	return count, true
}

func nodeLabel(node *NodeStatusInfo) string {
	if node == nil {
		return ""
	}
	if strings.TrimSpace(node.HostName) != "" {
		return node.HostName
	}
	if strings.TrimSpace(node.HostIP) != "" {
		return node.HostIP
	}
	return fmt.Sprintf("#%d", node.NodeID)
}

func k8sPodNodeRole(role string) NodeRole {
	switch strings.TrimSpace(role) {
	case "hybrid":
		return NodeRoleMasterWorker
	case "master":
		return NodeRoleMaster
	case "worker":
		return NodeRoleWorker
	default:
		return NodeRole(strings.TrimSpace(role))
	}
}

func k8sPodNodeStatus(pod *k8s.PodInfo) NodeStatus {
	if pod == nil {
		return NodeStatusOffline
	}
	if pod.Ready {
		return NodeStatusRunning
	}
	reason := strings.TrimSpace(pod.WaitingReason)
	if reason == "ContainerCreating" || reason == "PodInitializing" {
		return NodeStatusPending
	}
	if reason != "" {
		return NodeStatusError
	}
	switch strings.TrimSpace(pod.Phase) {
	case "Pending":
		return NodeStatusPending
	case "Failed":
		return NodeStatusError
	case "Succeeded":
		return NodeStatusStopped
	default:
		return NodeStatusOffline
	}
}

func (s *Service) evaluateK8sClusterHealth(ctx context.Context, cluster *Cluster, statusInfo *ClusterStatusInfo) {
	if statusInfo.Nodes == nil {
		statusInfo.Nodes = []*NodeStatusInfo{}
	}
	if s.k8sManager == nil {
		statusInfo.HealthStatus = HealthStatusUnknown
		return
	}
	if cluster.IsK8sAppTemplate() {
		s.evaluateK8sAppTemplateHealth(ctx, cluster, statusInfo)
		return
	}
	if cluster.IsK8sAppInstance() {
		s.evaluateK8sAppInstanceHealth(ctx, cluster, statusInfo)
		return
	}
	cfg := cluster.K8sSessionConfig()
	if cfg == nil {
		statusInfo.HealthStatus = HealthStatusUnknown
		return
	}
	reasons := make([]string, 0)
	details := make([]ClusterHealthReason, 0)
	expectRunning := clusterExpectsRunning(cluster.Status)

	ops := k8s.NewSessionManager(s.k8sManager)
	pods, err := ops.SessionPods(ctx, cfg, cluster.EffectiveClusterCode())
	if err != nil {
		statusInfo.HealthStatus = HealthStatusUnknown
		statusInfo.HealthReasons = append(statusInfo.HealthReasons, err.Error())
		return
	}
	nodes := make([]*NodeStatusInfo, 0, len(pods))
	ready := 0
	bootFailures := make([]string, 0)
	for _, pod := range pods {
		if pod == nil {
			continue
		}
		if pod.Ready {
			ready++
		}
		if reason := strings.TrimSpace(pod.WaitingReason); reason != "" && !k8s.IsStartupWaitingReason(reason) {
			bootFailures = append(bootFailures, fmt.Sprintf("%s: %s", pod.Name, reason))
		} else if strings.EqualFold(strings.TrimSpace(pod.Phase), "Failed") {
			bootFailures = append(bootFailures, fmt.Sprintf("%s: %s", pod.Name, pod.Phase))
		}
		nodes = append(nodes, &NodeStatusInfo{
			HostID:        cfg.HostID,
			HostName:      pod.Name,
			HostIP:        pod.PodIP,
			Role:          k8sPodNodeRole(pod.Role),
			Status:        k8sPodNodeStatus(pod),
			IsOnline:      pod.Ready,
			WaitingReason: pod.WaitingReason,
			Restarts:      pod.Restarts,
		})
	}
	statusInfo.Nodes = nodes
	want := 0
	liveQueried := false
	liveOK := true
	liveTotal := 0
	if cfg.IsHybrid() {
		if strings.TrimSpace(cfg.HybridWorkloadName) != "" {
			liveQueried = true
			if n, err := ops.GetReplicas(ctx, cfg, "hybrid"); err == nil {
				liveTotal += n
			} else {
				liveOK = false
			}
		}
	} else {
		if strings.TrimSpace(cfg.MasterWorkloadName) != "" {
			liveQueried = true
			if n, err := ops.GetReplicas(ctx, cfg, "master"); err == nil {
				liveTotal += n
			} else {
				liveOK = false
			}
		}
		if strings.TrimSpace(cfg.WorkerWorkloadName) != "" {
			liveQueried = true
			if n, err := ops.GetReplicas(ctx, cfg, "worker"); err == nil {
				liveTotal += n
			} else {
				liveOK = false
			}
		}
	}
	if liveQueried && liveOK {
		want = liveTotal
	} else if cfg.IsHybrid() {
		want = cfg.HybridReplicas
	} else {
		want = cfg.MasterReplicas + cfg.WorkerReplicas
	}
	if want <= 0 {
		want = len(pods)
	}
	statusInfo.RunningNodes = ready
	statusInfo.OnlineNodes = ready
	total := want
	if len(pods) > total {
		total = len(pods)
	}
	statusInfo.TotalNodes = total
	offline := total - ready
	if offline < 0 {
		offline = 0
	}
	statusInfo.OfflineNodes = offline
	if !expectRunning {
		statusInfo.HealthStatus = HealthStatusUnknown
		return
	}

	if cluster.Status == ClusterStatusDeploying {
		if len(bootFailures) > 0 {
			joined := strings.Join(bootFailures, "；")
			reasons = append(reasons, locale.Pick(ctx, "引擎启动失败: "+joined, "engine boot failure: "+strings.Join(bootFailures, "; ")))
			details = append(details, ClusterHealthReason{Code: ClusterHealthReasonK8sBootFailed, Detail: strings.Join(bootFailures, "; ")})
			statusInfo.HealthReasons = append(statusInfo.HealthReasons, reasons...)
			statusInfo.HealthReasonDetails = append(statusInfo.HealthReasonDetails, details...)
			statusInfo.HealthStatus = HealthStatusUnhealthy
			return
		}
		if want == 0 || ready < want {
			ratio := fmt.Sprintf("%d/%d", ready, want)
			statusInfo.HealthReasons = append(statusInfo.HealthReasons, locale.Pick(ctx, fmt.Sprintf("集群正在启动（Pod 就绪 %s）", ratio), fmt.Sprintf("cluster is starting (pods ready %s)", ratio)))
			statusInfo.HealthReasonDetails = append(statusInfo.HealthReasonDetails, ClusterHealthReason{Code: ClusterHealthReasonK8sPodsStarting, Status: ratio})
			statusInfo.HealthStatus = HealthStatusUnknown
			return
		}
	} else {
		if want == 0 {
			reasons = append(reasons, locale.Pick(ctx, "未发现运行中的引擎 Pod", "no engine pods found"))
			details = append(details, ClusterHealthReason{Code: ClusterHealthReasonK8sPodsNotReady, Status: "0/0"})
		} else if ready < want {
			ratio := fmt.Sprintf("%d/%d", ready, want)
			reasons = append(reasons, locale.Pick(ctx, fmt.Sprintf("Pod 就绪 %s", ratio), fmt.Sprintf("pods ready %s", ratio)))
			details = append(details, ClusterHealthReason{Code: ClusterHealthReasonK8sPodsNotReady, Status: ratio})
		}
		if len(bootFailures) > 0 {
			reasons = append(reasons, locale.Pick(ctx, "引擎启动失败: "+strings.Join(bootFailures, "；"), "engine boot failure: "+strings.Join(bootFailures, "; ")))
			details = append(details, ClusterHealthReason{Code: ClusterHealthReasonK8sBootFailed, Detail: strings.Join(bootFailures, "; ")})
		}
	}

	if ready > 0 {
		transport := k8s.NewTransport(s.k8sManager, cfg.HostID, cfg.Namespace, cfg.AccessMode, cfg.ExternalBaseURL)
		if base, err := k8s.ResolveMasterBaseURL(ctx, s.k8sManager, cfg, cluster.EffectiveClusterCode()); err == nil {
			if client, err := transport.HTTPClient(ctx, 8*time.Second); err == nil {
				resp, err := client.Get(strings.TrimRight(base, "/") + "/overview")
				if err != nil {
					if cluster.Status == ClusterStatusDeploying {
						ratio := fmt.Sprintf("%d/%d", ready, want)
						statusInfo.HealthReasons = append(statusInfo.HealthReasons, locale.Pick(ctx, fmt.Sprintf("集群正在启动，等待引擎就绪（Pod 就绪 %s）", ratio), fmt.Sprintf("cluster is starting, waiting for engine readiness (pods ready %s)", ratio)))
						statusInfo.HealthReasonDetails = append(statusInfo.HealthReasonDetails, ClusterHealthReason{Code: ClusterHealthReasonK8sPodsStarting, Status: ratio})
						statusInfo.HealthStatus = HealthStatusUnknown
						return
					}
					reasons = append(reasons, locale.Pick(ctx, "引擎 /overview 探活失败", "engine /overview probe failed"))
					details = append(details, ClusterHealthReason{Code: ClusterHealthReasonEngineNotReady})
				} else {
					resp.Body.Close()
					if resp.StatusCode != http.StatusOK {
						if cluster.Status == ClusterStatusDeploying {
							ratio := fmt.Sprintf("%d/%d", ready, want)
							statusInfo.HealthReasons = append(statusInfo.HealthReasons, locale.Pick(ctx, fmt.Sprintf("集群正在启动，等待引擎就绪（Pod 就绪 %s）", ratio), fmt.Sprintf("cluster is starting, waiting for engine readiness (pods ready %s)", ratio)))
							statusInfo.HealthReasonDetails = append(statusInfo.HealthReasonDetails, ClusterHealthReason{Code: ClusterHealthReasonK8sPodsStarting, Status: ratio})
							statusInfo.HealthStatus = HealthStatusUnknown
							return
						}
						reasons = append(reasons, locale.Pick(ctx, fmt.Sprintf("引擎 /overview 返回 %d", resp.StatusCode), fmt.Sprintf("engine /overview returned %d", resp.StatusCode)))
						details = append(details, ClusterHealthReason{Code: ClusterHealthReasonEngineNotReady, Status: fmt.Sprintf("%d", resp.StatusCode)})
					}
				}
			}
		}
	}

	statusInfo.HealthReasons = append(statusInfo.HealthReasons, reasons...)
	statusInfo.HealthReasonDetails = append(statusInfo.HealthReasonDetails, details...)
	if len(reasons) > 0 {
		statusInfo.HealthStatus = HealthStatusUnhealthy
		return
	}
	if cluster.Status == ClusterStatusDeploying {
		cluster.Status = ClusterStatusRunning
		statusInfo.Status = ClusterStatusRunning
		if s.repo != nil {
			if err := s.repo.UpdateStatus(ctx, cluster.ID, ClusterStatusRunning); err != nil {
				statusInfo.HealthReasons = append(statusInfo.HealthReasons, locale.Pick(ctx, "状态收敛写入失败: "+err.Error(), "status convergence write failed: "+err.Error()))
			}
		}
	}
	statusInfo.HealthStatus = HealthStatusHealthy
}
