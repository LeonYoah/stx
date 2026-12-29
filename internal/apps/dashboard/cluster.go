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
	"errors"
	"fmt"
	"hash/fnv"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	gosync "sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/apps/monitoring"
	"github.com/LeonYoah/stx/internal/pkg/infra"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/LeonYoah/stx/internal/pkg/promquery"
)

const availabilityCells = 48

var ErrInvalidClusterDashboardQuery = errors.New("dashboard: invalid cluster dashboard query")

type ClusterHealthSource interface {
	GetClustersHealthFor(ctx context.Context, clusterID uint) (*monitoring.ClusterHealthData, error)
}

type ClusterNodeSource interface {
	List(ctx context.Context, filter *cluster.ClusterFilter) ([]*cluster.Cluster, int64, error)
	GetNodes(ctx context.Context, clusterID uint) ([]*cluster.NodeInfo, error)
}

type clusterGetter interface {
	Get(ctx context.Context, id uint) (*cluster.Cluster, error)
}

type clusterStatusGetter interface {
	GetStatus(ctx context.Context, clusterID uint) (*cluster.ClusterStatusInfo, error)
}

type clusterK8sRuntimePodsLister interface {
	ListK8sRuntimePods(ctx context.Context, c *cluster.Cluster) ([]*k8s.PodInfo, error)
}

type clusterK8sPodsGetter interface {
	GetK8sPods(ctx context.Context, c *cluster.Cluster) ([]*k8s.PodInfo, error)
}

type RunningJobCounter interface {
	RunningJobCountsByCluster(ctx context.Context) (map[uint]int64, error)
}

type ClusterCard struct {
	ID             uint     `json:"id"`
	Name           string   `json:"name"`
	Environment    string   `json:"environment,omitempty"`
	Version        string   `json:"version"`
	InfraType      string   `json:"infra_type"`
	HealthStatus   string   `json:"health_status"`
	NodesOnline    int      `json:"nodes_online"`
	NodesTotal     int      `json:"nodes_total"`
	RunningJobs    int64    `json:"running_jobs"`
	ActiveAlerts   int64    `json:"active_alerts"`
	CriticalAlerts int64    `json:"critical_alerts"`
	MaxHeapPercent *float64 `json:"max_heap_percent,omitempty"`
	EndpointsDown  *int     `json:"endpoints_down,omitempty"`
}

type ClusterNodeRow struct {
	LatestScrape *monitoring.ScrapeStatus `json:"latest_scrape,omitempty"`

	ClusterID              uint     `json:"cluster_id"`
	ClusterName            string   `json:"cluster_name"`
	NodeID                 uint     `json:"node_id"`
	Instance               string   `json:"instance"`
	Role                   string   `json:"role"`
	Status                 string   `json:"status"`
	AgentOnline            bool     `json:"agent_online"`
	Master                 *bool    `json:"master,omitempty"`
	ScrapeUp               *bool    `json:"scrape_up,omitempty"`
	NodeActive             *bool    `json:"node_active,omitempty"`
	HeapPercent            *float64 `json:"heap_percent,omitempty"`
	HeapUsedBytes          *float64 `json:"heap_used_bytes,omitempty"`
	HeapMaxBytes           *float64 `json:"heap_max_bytes,omitempty"`
	ContainerMemBytes      *float64 `json:"container_mem_bytes,omitempty"`
	ContainerMemLimitBytes *float64 `json:"container_mem_limit_bytes,omitempty"`
	CPUCores               *float64 `json:"cpu_cores,omitempty"`
	Threads                *float64 `json:"threads,omitempty"`
	FDPercent              *float64 `json:"fd_percent,omitempty"`
	UptimeSeconds          *float64 `json:"uptime_seconds,omitempty"`
}

type ClusterSignals struct {
	ClustersSafe      int      `json:"clusters_safe"`
	ClustersTotal     int      `json:"clusters_total"`
	DeadlockedThreads *float64 `json:"deadlocked_threads,omitempty"`
	FDPercentMax      *float64 `json:"fd_percent_max,omitempty"`
	PoolRejectRate    *float64 `json:"pool_reject_rate,omitempty"`
	HZQueueUtilMax    *float64 `json:"hz_queue_util_max,omitempty"`
	EndpointsDown     int      `json:"endpoints_down"`
}

type DashboardSeries struct {
	Key       string       `json:"key"`
	Label     string       `json:"label"`
	ClusterID uint         `json:"cluster_id,omitempty"`
	Points    [][2]float64 `json:"points"`
}

type ClusterDashboard struct {
	Source        string            `json:"source"`
	Reason        string            `json:"reason,omitempty"`
	Environment   string            `json:"environment,omitempty"`
	Range         string            `json:"range"`
	StartMs       int64             `json:"start_ms"`
	EndMs         int64             `json:"end_ms"`
	StepSeconds   int               `json:"step_seconds"`
	CellSeconds   int               `json:"cell_seconds"`
	Clusters      []ClusterCard     `json:"clusters"`
	Nodes         []ClusterNodeRow  `json:"nodes"`
	Signals       *ClusterSignals   `json:"signals"`
	Series        []DashboardSeries `json:"series"`
	PartialErrors []string          `json:"partial_errors,omitempty"`
}

type ClusterDashboardService struct {
	health       ClusterHealthSource
	clusters     ClusterNodeSource
	jobs         RunningJobCounter
	now          func() time.Time
	rangeQuery   rangeQueryFunc
	instantQuery instantQueryFunc
}

func NewClusterDashboardService(health ClusterHealthSource, clusters ClusterNodeSource, jobs RunningJobCounter) *ClusterDashboardService {
	return &ClusterDashboardService{
		health: health, clusters: clusters, jobs: jobs, now: time.Now,
		rangeQuery: dashboardPromCache.wrapRange(promquery.Range), instantQuery: dashboardPromCache.wrapInstant(promquery.Instant),
	}
}

func (s *ClusterDashboardService) GetClusterDashboard(ctx context.Context, clusterID uint, rangeKey string, custom *promquery.Window) (*ClusterDashboard, error) {
	return s.GetClusterDashboardForEnvironment(ctx, clusterID, rangeKey, custom, "")
}

func (s *ClusterDashboardService) GetClusterDashboardForEnvironment(ctx context.Context, clusterID uint, rangeKey string, custom *promquery.Window, envFilter string) (*ClusterDashboard, error) {
	now := s.now().UTC()
	rangeName, start, end, err := promquery.ResolveWindow(rangeKey, custom, alignPresetNow(now, custom))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidClusterDashboardQuery, err)
	}
	step := promquery.RangeSteps[rangeName]
	if step == 0 {
		step = promquery.AutoStep(end.Sub(start))
	}
	cell := int(end.Sub(start).Seconds()) / availabilityCells
	if cell < step {
		cell = step
	}
	out := &ClusterDashboard{
		Environment: envFilter, Range: rangeName, StartMs: start.UnixMilli(), EndMs: end.UnixMilli(), StepSeconds: step, CellSeconds: cell,
		Clusters: []ClusterCard{}, Nodes: []ClusterNodeRow{}, Series: []DashboardSeries{},
	}
	meta := s.fillInventory(ctx, out, clusterID, envFilter)

	if reason := promquery.UnavailableReason(); reason != "" {
		out.Source, out.Reason = promquery.SourceNone, reason
		return out, nil
	}
	out.Source = promquery.SourcePrometheus
	if envFilter != "" && (len(meta.matchedClusterIDs) == 0 || (clusterID > 0 && !meta.targetMatched)) {
		out.Signals = &ClusterSignals{}
		return out, nil
	}
	s.fillMetrics(ctx, out, clusterID, start, end, step, cell, meta)
	return out, nil
}

type clusterInventoryMeta struct {
	k8sExternalInstanceByCluster map[uint]string
	podHazelcastAddrByRow        map[uint]map[string]string
	matchedClusterIDs            []uint
	targetMatched                bool
	hasEnvFilter                 bool
}

func newClusterInventoryMeta() *clusterInventoryMeta {
	return &clusterInventoryMeta{
		k8sExternalInstanceByCluster: map[uint]string{},
		podHazelcastAddrByRow:        map[uint]map[string]string{},
	}
}

func syntheticK8sNodeID(clusterID uint, instance string, index int) uint {
	h := fnv.New32a()
	_, _ = h.Write([]byte(strconv.FormatUint(uint64(clusterID), 10)))
	_, _ = h.Write([]byte("|"))
	_, _ = h.Write([]byte(instance))
	_, _ = h.Write([]byte("|"))
	_, _ = h.Write([]byte(strconv.Itoa(index)))
	v := uint(h.Sum32())
	if v == 0 {
		return clusterID*1000 + uint(index+1)
	}
	return v
}

func normalizeK8sDashboardRole(raw string, cfg *k8s.SessionConfig) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "hybrid", "master/worker", "master_and_worker":
		return string(cluster.NodeRoleMasterWorker)
	case "master":
		return string(cluster.NodeRoleMaster)
	case "worker":
		return string(cluster.NodeRoleWorker)
	}
	if cfg != nil && cfg.IsHybrid() {
		return string(cluster.NodeRoleMasterWorker)
	}
	return string(cluster.NodeRoleWorker)
}

func k8sPodDashboardStatus(pod *k8s.PodInfo) string {
	if pod == nil {
		return string(cluster.NodeStatusOffline)
	}
	if pod.Ready {
		return string(cluster.NodeStatusRunning)
	}
	if strings.TrimSpace(pod.WaitingReason) != "" ||
		strings.EqualFold(strings.TrimSpace(pod.Phase), "Failed") ||
		strings.EqualFold(strings.TrimSpace(pod.Phase), "Unknown") {
		return string(cluster.NodeStatusError)
	}
	if strings.EqualFold(strings.TrimSpace(pod.Phase), "Pending") {
		return string(cluster.NodeStatusPending)
	}
	return string(cluster.NodeStatusStopped)
}

func isMasterCapableRole(role string) bool {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "master", "master/worker", "hybrid":
		return true
	default:
		return false
	}
}

func (s *ClusterDashboardService) recordK8sPodAddr(meta *clusterInventoryMeta, clusterID uint, instance, podIP string, hazelcastPort int) {
	if meta == nil || instance == "" || strings.TrimSpace(podIP) == "" {
		return
	}
	if hazelcastPort <= 0 {
		hazelcastPort = 5801
	}
	if meta.podHazelcastAddrByRow[clusterID] == nil {
		meta.podHazelcastAddrByRow[clusterID] = map[string]string{}
	}
	meta.podHazelcastAddrByRow[clusterID][instance] = net.JoinHostPort(strings.TrimSpace(podIP), strconv.Itoa(hazelcastPort))
}

func (s *ClusterDashboardService) lookupCluster(ctx context.Context, clusterID uint) *cluster.Cluster {
	if s.clusters == nil || clusterID == 0 {
		return nil
	}
	if getter, ok := s.clusters.(clusterGetter); ok {
		if c, err := getter.Get(ctx, clusterID); err == nil && c != nil {
			return c
		}
	}
	if items, _, err := s.clusters.List(ctx, &cluster.ClusterFilter{Page: 1, PageSize: 1000}); err == nil {
		for _, item := range items {
			if item != nil && item.ID == clusterID {
				return item
			}
		}
	}
	return nil
}

func (s *ClusterDashboardService) listK8sRuntimePods(ctx context.Context, c *cluster.Cluster) ([]*k8s.PodInfo, bool, error) {
	if accessor, ok := s.clusters.(cluster.K8sRuntimeAccessor); ok {
		pods, err := accessor.ListK8sRuntimePods(ctx, c)
		return pods, true, err
	}
	if lister, ok := s.clusters.(clusterK8sRuntimePodsLister); ok {
		pods, err := lister.ListK8sRuntimePods(ctx, c)
		return pods, true, err
	}
	if podsGetter, ok := s.clusters.(clusterK8sPodsGetter); ok {
		pods, err := podsGetter.GetK8sPods(ctx, c)
		return pods, true, err
	}
	return nil, false, nil
}

func (s *ClusterDashboardService) appendK8sStatusNodes(ctx context.Context, out *ClusterDashboard, c *cluster.Cluster, cfg *k8s.SessionConfig, hazelcastPort int, meta *clusterInventoryMeta) bool {
	getter, ok := s.clusters.(clusterStatusGetter)
	if !ok {
		return false
	}
	statusInfo, err := getter.GetStatus(ctx, c.ID)
	if err != nil || statusInfo == nil || len(statusInfo.Nodes) == 0 {
		return false
	}
	for i, node := range statusInfo.Nodes {
		if node == nil {
			continue
		}
		instance := strings.TrimSpace(node.HostName)
		if instance == "" {
			instance = strings.TrimSpace(node.HostIP)
		}
		nodeID := node.NodeID
		if nodeID == 0 {
			nodeID = syntheticK8sNodeID(c.ID, instance, i)
		}
		role := normalizeK8sDashboardRole(string(node.Role), cfg)
		status := strings.TrimSpace(string(node.Status))
		if status == "" {
			if node.IsOnline {
				status = string(cluster.NodeStatusRunning)
			} else {
				status = string(cluster.NodeStatusOffline)
			}
		}
		out.Nodes = append(out.Nodes, ClusterNodeRow{
			ClusterID:   c.ID,
			ClusterName: c.Name,
			NodeID:      nodeID,
			Instance:    instance,
			Role:        role,
			Status:      status,
			AgentOnline: node.IsOnline,
		})
		s.recordK8sPodAddr(meta, c.ID, instance, node.HostIP, hazelcastPort)
	}
	return true
}

func (s *ClusterDashboardService) appendK8sPodNodes(ctx context.Context, out *ClusterDashboard, c *cluster.Cluster, cfg *k8s.SessionConfig, hazelcastPort int, meta *clusterInventoryMeta) bool {
	pods, ok, err := s.listK8sRuntimePods(ctx, c)
	if !ok {
		return false
	}
	if err != nil {
		out.PartialErrors = append(out.PartialErrors, "nodes")
		return true
	}
	for i, pod := range pods {
		if pod == nil {
			continue
		}
		instance := strings.TrimSpace(pod.Name)
		if instance == "" {
			instance = strings.TrimSpace(pod.PodIP)
		}
		out.Nodes = append(out.Nodes, ClusterNodeRow{
			ClusterID:   c.ID,
			ClusterName: c.Name,
			NodeID:      syntheticK8sNodeID(c.ID, instance, i),
			Instance:    instance,
			Role:        normalizeK8sDashboardRole(pod.Role, cfg),
			Status:      k8sPodDashboardStatus(pod),
			AgentOnline: pod.Ready,
		})
		s.recordK8sPodAddr(meta, c.ID, instance, pod.PodIP, hazelcastPort)
	}
	return true
}

func (s *ClusterDashboardService) fillK8sInventoryNodes(ctx context.Context, out *ClusterDashboard, c *cluster.Cluster, meta *clusterInventoryMeta) {
	if c == nil {
		return
	}
	caps := c.Capabilities()
	if !caps.IsKubernetes || !caps.HasRuntimePods {
		return
	}
	cfg := c.K8sSessionConfig()
	hazelcastPort := 5801
	if cfg != nil {
		if cfg.HazelcastPort > 0 {
			hazelcastPort = cfg.HazelcastPort
		}
		if cfg.AccessMode == k8s.AccessModeExternal {
			meta.k8sExternalInstanceByCluster[c.ID] = c.EffectiveClusterCode()
		}
	}

	if caps.IsApplication {
		if s.appendK8sPodNodes(ctx, out, c, cfg, hazelcastPort, meta) {
			return
		}
		s.appendK8sStatusNodes(ctx, out, c, cfg, hazelcastPort, meta)
		return
	}

	if s.appendK8sStatusNodes(ctx, out, c, cfg, hazelcastPort, meta) {
		return
	}
	s.appendK8sPodNodes(ctx, out, c, cfg, hazelcastPort, meta)
}

func (s *ClusterDashboardService) fillBareMetalInventoryNodes(ctx context.Context, out *ClusterDashboard, c *cluster.Cluster) {
	nodes, err := s.clusters.GetNodes(ctx, c.ID)
	if err != nil {
		out.PartialErrors = append(out.PartialErrors, "nodes")
		return
	}
	for _, node := range nodes {
		if node == nil {
			continue
		}
		row := ClusterNodeRow{
			ClusterID: c.ID, ClusterName: c.Name, NodeID: node.ID, Role: string(node.Role),
			Status: string(node.Status), AgentOnline: node.IsOnline,
		}
		row.Instance = node.MetricsInstance()
		if node.IsOnline && row.Instance != "" {
			row.LatestScrape = monitoring.LatestScrape(c.StandaloneMetricsRoute(node).Target())
		}
		out.Nodes = append(out.Nodes, row)
	}
}

func (s *ClusterDashboardService) fillInventory(ctx context.Context, out *ClusterDashboard, clusterID uint, envFilter string) *clusterInventoryMeta {
	meta := newClusterInventoryMeta()
	meta.hasEnvFilter = envFilter != ""
	if s.clusters == nil {
		return meta
	}
	clusters, _, err := s.clusters.List(ctx, &cluster.ClusterFilter{Page: 1, PageSize: 1000})
	if err != nil {
		out.PartialErrors = append(out.PartialErrors, "clusters")
		return meta
	}
	health := map[uint]*monitoring.ClusterHealthItem{}
	if s.health != nil {
		if data, err := s.health.GetClustersHealthFor(ctx, 0); err != nil {
			out.PartialErrors = append(out.PartialErrors, "health")
		} else {
			for _, item := range data.Clusters {
				if item != nil {
					health[item.ClusterID] = item
				}
			}
		}
	}
	running := map[uint]int64{}
	if s.jobs != nil {
		if counts, err := s.jobs.RunningJobCountsByCluster(ctx); err != nil {
			out.PartialErrors = append(out.PartialErrors, "jobs")
		} else {
			running = counts
		}
	}
	sort.Slice(clusters, func(i, j int) bool {
		pi, pj := environmentPriority(clusters[i].Environment), environmentPriority(clusters[j].Environment)
		if pi != pj {
			return pi < pj
		}
		return clusters[i].ID < clusters[j].ID
	})
	matchedCluster := false
	for _, c := range clusters {
		if !isRuntimeDashboardCluster(c) {
			continue
		}
		if !matchesEnvironment(c.Environment, envFilter) {
			continue
		}
		meta.matchedClusterIDs = append(meta.matchedClusterIDs, c.ID)
		card := ClusterCard{
			ID:           c.ID,
			Name:         c.Name,
			Environment:  normalizeStoredEnvironment(c.Environment),
			Version:      c.Version,
			InfraType:    infra.Effective(c.InfraType),
			HealthStatus: "unknown",
			RunningJobs:  running[c.ID],
		}
		if item := health[c.ID]; item != nil {
			card.HealthStatus = item.HealthStatus
			card.NodesOnline, card.NodesTotal = item.OnlineNodes, item.TotalNodes
			card.ActiveAlerts, card.CriticalAlerts = item.ActiveAlerts, item.CriticalAlerts
		}
		out.Clusters = append(out.Clusters, card)
		if clusterID > 0 && c.ID != clusterID {
			continue
		}
		if clusterID > 0 && c.ID == clusterID {
			matchedCluster = true
			meta.targetMatched = true
		}
		if c.Capabilities().IsKubernetes {
			s.fillK8sInventoryNodes(ctx, out, c, meta)
			continue
		}
		s.fillBareMetalInventoryNodes(ctx, out, c)
	}
	if clusterID > 0 && !matchedCluster {
		if target := s.lookupCluster(ctx, clusterID); target != nil && matchesEnvironment(target.Environment, envFilter) {
			meta.targetMatched = true
			meta.matchedClusterIDs = append(meta.matchedClusterIDs, target.ID)
			caps := target.Capabilities()
			if caps.IsKubernetes && caps.HasRuntimePods {
				s.fillK8sInventoryNodes(ctx, out, target, meta)
			} else if !caps.IsKubernetes && caps.HasPersistentNodes {
				s.fillBareMetalInventoryNodes(ctx, out, target)
			}
		}
	}
	return meta
}

type promTask struct {
	key     string
	query   string
	instant bool
	step    int
	series  []promquery.Series
	samples []promquery.Sample
	err     error
}

func (s *ClusterDashboardService) fillMetrics(ctx context.Context, out *ClusterDashboard, clusterID uint, start, end time.Time, step, cell int, meta *clusterInventoryMeta) {
	all := `job="seatunnel_engine_http"`
	if meta != nil && meta.hasEnvFilter {
		if len(meta.matchedClusterIDs) == 0 {
			out.Signals = &ClusterSignals{}
			return
		}
		all = appendLabelSelector(all, clusterSelectorForIDs(meta.matchedClusterIDs))
	}
	sel := all
	if clusterID > 0 {
		sel = appendLabelSelector(`job="seatunnel_engine_http"`, clusterSelectorForIDs([]uint{clusterID}))
	}
	heapSel := fmt.Sprintf(`jvm_memory_bytes_used{%[1]s,area="heap"}`, sel)
	heapMaxSel := fmt.Sprintf(`jvm_memory_bytes_max{%[1]s,area="heap"}`, sel)
	heapExpr := fmt.Sprintf(`100 * max by (cluster_id, instance) (%s) / max by (cluster_id, instance) (clamp_min(%s, 1))`,
		promquery.SampleGauge(step, "avg", heapSel), promquery.SampleGauge(step, "avg", heapMaxSel))
	heapExprNow := fmt.Sprintf(`100 * max by (cluster_id, instance) (%s) / max by (cluster_id, instance) (clamp_min(%s, 1))`, heapSel, heapMaxSel)
	k8sSel := `job="seatunnel_k8s_container"`
	if clusterID > 0 {
		k8sSel = appendLabelSelector(k8sSel, clusterSelectorForIDs([]uint{clusterID}))
	} else if meta != nil && meta.hasEnvFilter {
		k8sSel = appendLabelSelector(k8sSel, clusterSelectorForIDs(meta.matchedClusterIDs))
	}
	containerMemWorkingSel := fmt.Sprintf(`stx_k8s_container_memory_working_set_bytes{%s}`, k8sSel)
	containerMemLimitSel := fmt.Sprintf(`stx_k8s_container_memory_limit_bytes{%s}`, k8sSel)
	containerMemExpr := fmt.Sprintf(`100 * max by (cluster_id, instance) (%s) / (max by (cluster_id, instance) (%s) > 0)`,
		promquery.SampleGauge(step, "avg", containerMemWorkingSel), promquery.SampleGauge(step, "avg", containerMemLimitSel))
	heapUsedExpr := fmt.Sprintf(`max by (cluster_id, instance) (%s)`, promquery.SampleGauge(step, "avg", heapSel))
	heapMaxExpr := fmt.Sprintf(`max by (cluster_id, instance) (%s)`, promquery.SampleGauge(step, "avg", heapMaxSel))
	containerMemWorkingExpr := fmt.Sprintf(`max by (cluster_id, instance) (%s)`, promquery.SampleGauge(step, "avg", containerMemWorkingSel))
	containerMemLimitExpr := fmt.Sprintf(`max by (cluster_id, instance) (%s)`, promquery.SampleGauge(step, "avg", containerMemLimitSel))
	cpuExpr := fmt.Sprintf(`sum by (cluster_id, instance) (rate(process_cpu_seconds_total{%s}[%s]))`, sel, promquery.RangeWindow(step, 5*time.Minute))
	cpuExprNow := fmt.Sprintf(`sum by (cluster_id, instance) (rate(process_cpu_seconds_total{%s}[5m]))`, sel)
	tasks := []*promTask{
		{key: "up_range", step: cell, query: fmt.Sprintf(`min by (cluster_id, instance) (min_over_time(up{%s}[%ds]))`, sel, cell)},
		{key: "state_range", step: cell, query: fmt.Sprintf(`min by (cluster_id, instance) (min_over_time(node_state{%s}[%ds]))`, sel, cell)},
		{key: "heap", step: step, query: heapExpr},
		{key: "heap_used_bytes", step: step, query: heapUsedExpr},
		{key: "heap_max_bytes", step: step, query: heapMaxExpr},
		{key: "container_mem", step: step, query: containerMemExpr},
		{key: "container_mem_bytes", step: step, query: containerMemWorkingExpr},
		{key: "container_mem_limit_bytes", step: step, query: containerMemLimitExpr},
		{key: "cpu", step: step, query: cpuExpr},
		{key: "gc", step: step, query: fmt.Sprintf(`100 * sum by (cluster_id, instance) (rate(jvm_gc_collection_seconds_sum{%s}[%s]))`, sel, promquery.RangeWindow(step, 5*time.Minute))},
		{key: "job_state", step: step, query: fmt.Sprintf(`sum by (type) (%s)`, promquery.SampleGauge(step, "avg", fmt.Sprintf(`job_count{%s}`, sel)))},
		{key: "heap_now", instant: true, query: heapExprNow},
		{key: "heap_used_now", instant: true, query: fmt.Sprintf(`max by (cluster_id, instance) (%s)`, heapSel)},
		{key: "heap_max_now", instant: true, query: fmt.Sprintf(`max by (cluster_id, instance) (%s)`, heapMaxSel)},
		{key: "container_mem_used_now", instant: true, query: fmt.Sprintf(`max by (cluster_id, instance) (%s)`, containerMemWorkingSel)},
		{key: "container_mem_limit_now", instant: true, query: fmt.Sprintf(`max by (cluster_id, instance) (%s)`, containerMemLimitSel)},
		{key: "cpu_now", instant: true, query: cpuExprNow},
		{key: "threads_now", instant: true, query: fmt.Sprintf(`max by (cluster_id, instance) (jvm_threads_current{%s})`, sel)},
		{key: "fd_now", instant: true, query: fmt.Sprintf(`100 * max by (cluster_id, instance) (process_open_fds{%[1]s}) / max by (cluster_id, instance) (clamp_min(process_max_fds{%[1]s}, 1))`, sel)},
		{key: "uptime_now", instant: true, query: fmt.Sprintf(`max by (cluster_id, instance) (time() - process_start_time_seconds{%s})`, sel)},
		{key: "up_now", instant: true, query: fmt.Sprintf(`max by (cluster_id, instance) (up{%s})`, all)},
		{key: "heap_all", instant: true, query: fmt.Sprintf(`100 * max by (cluster_id, instance) (jvm_memory_bytes_used{%[1]s,area="heap"}) / max by (cluster_id, instance) (clamp_min(jvm_memory_bytes_max{%[1]s,area="heap"}, 1))`, all)},
		{key: "state_now", instant: true, query: fmt.Sprintf(`min by (cluster_id, instance) (node_state{%s})`, sel)},
		{key: "cluster_info", instant: true, query: fmt.Sprintf(`max by (cluster_id, master) (cluster_info{%s})`, sel)},
		{key: "cluster_safe", instant: true, query: fmt.Sprintf(`min by (cluster_id) (hazelcast_partition_isClusterSafe{%s})`, sel)},
		{key: "deadlocked", instant: true, query: fmt.Sprintf(`max(jvm_threads_deadlocked{%s})`, sel)},
		{key: "reject", instant: true, query: fmt.Sprintf(`sum(rate(job_thread_pool_rejection_total{%s}[5m]))`, sel)},
		{key: "hz_util", instant: true, query: fmt.Sprintf(`max(100 * hazelcast_executor_queueSize{%[1]s} / clamp_min(hazelcast_executor_queueSize{%[1]s} + hazelcast_executor_queueRemainingCapacity{%[1]s}, 1))`, sel)},
	}
	var wg gosync.WaitGroup
	for _, task := range tasks {
		wg.Add(1)
		go func(task *promTask) {
			defer wg.Done()
			if task.instant {
				task.samples, task.err = s.instantQuery(ctx, task.query, end)
			} else {
				task.series, task.err = s.rangeQuery(ctx, task.query, start, end, task.step)
			}
		}(task)
	}
	wg.Wait()
	byKey := map[string]*promTask{}
	for _, task := range tasks {
		byKey[task.key] = task
		if task.err != nil {
			out.PartialErrors = append(out.PartialErrors, task.key)
		}
	}

	out.Series = append(out.Series, mergeAvailability(byKey["up_range"].series, byKey["state_range"].series)...)
	for _, key := range []string{"heap", "heap_used_bytes", "heap_max_bytes", "container_mem", "container_mem_bytes", "container_mem_limit_bytes", "cpu", "gc"} {
		for _, item := range byKey[key].series {
			id, _ := strconv.ParseUint(item.Metric["cluster_id"], 10, 64)
			out.Series = append(out.Series, DashboardSeries{Key: key, Label: item.Metric["instance"], ClusterID: uint(id), Points: item.Points})
		}
	}
	for _, item := range byKey["job_state"].series {
		out.Series = append(out.Series, DashboardSeries{Key: "job_state", Label: item.Metric["type"], Points: item.Points})
	}

	instant := func(key string) map[string]float64 {
		values := map[string]float64{}
		for _, sample := range byKey[key].samples {
			values[sample.Metric["instance"]] = sample.Value
		}
		return values
	}
	heap, cpu, threads, fd, uptime := instant("heap_now"), instant("cpu_now"), instant("threads_now"), instant("fd_now"), instant("uptime_now")
	heapUsed, heapMax := instant("heap_used_now"), instant("heap_max_now")
	containerMemUsed, containerMemLimit := instant("container_mem_used_now"), instant("container_mem_limit_now")
	up, state := instant("up_now"), instant("state_now")
	ptr := func(values map[string]float64, key string) *float64 {
		if v, ok := values[key]; ok {
			return &v
		}
		return nil
	}
	flag := func(v bool) *bool { return &v }
	maxHeap := map[uint]float64{}
	downByCluster := map[uint]int{}
	sampleCluster := func(sample promquery.Sample) uint {
		id, _ := strconv.ParseUint(sample.Metric["cluster_id"], 10, 64)
		return uint(id)
	}
	mastersByCluster := map[uint]map[string]bool{}
	for _, sample := range byKey["cluster_info"].samples {
		master := strings.TrimSpace(sample.Metric["master"])
		if master == "" {
			continue
		}
		id := sampleCluster(sample)
		if mastersByCluster[id] == nil {
			mastersByCluster[id] = map[string]bool{}
		}
		mastersByCluster[id][master] = true
	}
	for _, sample := range byKey["heap_all"].samples {
		if id := sampleCluster(sample); sample.Value > maxHeap[id] {
			maxHeap[id] = sample.Value
		}
	}
	signals := &ClusterSignals{}
	for _, sample := range byKey["up_now"].samples {
		if sample.Value < 1 {
			id := sampleCluster(sample)
			downByCluster[id]++
			if clusterID == 0 || id == clusterID {
				signals.EndpointsDown++
			}
		}
	}
	for _, sample := range byKey["fd_now"].samples {
		if signals.FDPercentMax == nil || sample.Value > *signals.FDPercentMax {
			v := sample.Value
			signals.FDPercentMax = &v
		}
	}
	portCountByCluster := map[uint]map[string]int{}
	for i := range out.Nodes {
		addr := out.Nodes[i].Instance
		if meta != nil {
			if podAddr := meta.podHazelcastAddrByRow[out.Nodes[i].ClusterID][out.Nodes[i].Instance]; podAddr != "" {
				addr = podAddr
			}
		}
		_, port, err := net.SplitHostPort(addr)
		if err == nil {
			id := out.Nodes[i].ClusterID
			if portCountByCluster[id] == nil {
				portCountByCluster[id] = map[string]int{}
			}
			portCountByCluster[id][port]++
		}
	}
	hasAnyMetric := func(key string) bool {
		if _, ok := up[key]; ok {
			return true
		}
		if _, ok := heap[key]; ok {
			return true
		}
		if _, ok := cpu[key]; ok {
			return true
		}
		if _, ok := threads[key]; ok {
			return true
		}
		if _, ok := fd[key]; ok {
			return true
		}
		_, ok := uptime[key]
		return ok
	}
	for i := range out.Nodes {
		row := &out.Nodes[i]
		if row.Instance == "" {
			continue
		}
		metricKey := row.Instance
		if !hasAnyMetric(metricKey) && meta != nil && isMasterCapableRole(row.Role) {
			if extInst := meta.k8sExternalInstanceByCluster[row.ClusterID]; extInst != "" && hasAnyMetric(extInst) {
				metricKey = extInst
			}
		}
		row.HeapPercent, row.CPUCores = ptr(heap, metricKey), ptr(cpu, metricKey)
		row.HeapUsedBytes, row.HeapMaxBytes = ptr(heapUsed, metricKey), ptr(heapMax, metricKey)
		row.ContainerMemBytes, row.ContainerMemLimitBytes = ptr(containerMemUsed, row.Instance), ptr(containerMemLimit, row.Instance)
		row.Threads, row.FDPercent, row.UptimeSeconds = ptr(threads, metricKey), ptr(fd, metricKey), ptr(uptime, metricKey)
		if masters := mastersByCluster[row.ClusterID]; len(masters) > 0 {
			matchCandidate := row.Instance
			if meta != nil {
				if podAddr := meta.podHazelcastAddrByRow[row.ClusterID][row.Instance]; podAddr != "" {
					matchCandidate = podAddr
				}
			}
			row.Master = flag(instanceMatchesMaster(matchCandidate, masters, portCountByCluster[row.ClusterID]))
		}
		if v, ok := up[metricKey]; ok {
			row.ScrapeUp = flag(v >= 1)
		}
		if v, ok := state[metricKey]; ok {
			row.NodeActive = flag(v == 1)
		}
	}
	for i := range out.Clusters {
		card := &out.Clusters[i]
		if v, ok := maxHeap[card.ID]; ok && v > 0 {
			card.MaxHeapPercent = &v
		}
		down := downByCluster[card.ID]
		card.EndpointsDown = &down
	}
	for _, sample := range byKey["cluster_safe"].samples {
		signals.ClustersTotal++
		if sample.Value >= 1 {
			signals.ClustersSafe++
		}
	}
	first := func(key string) *float64 {
		if samples := byKey[key].samples; len(samples) > 0 {
			v := samples[0].Value
			return &v
		}
		return nil
	}
	signals.DeadlockedThreads, signals.PoolRejectRate, signals.HZQueueUtilMax = first("deadlocked"), first("reject"), first("hz_util")
	out.Signals = signals
}

func instanceMatchesMaster(instance string, masters map[string]bool, portCount map[string]int) bool {
	if masters[instance] {
		return true
	}
	for master := range masters {
		if scrapeInstanceMatchesMaster(instance, master, portCount) {
			return true
		}
	}
	return false
}

func scrapeInstanceMatchesMaster(instance, master string, portCount map[string]int) bool {
	if instance == master {
		return true
	}
	instanceHost, instancePort, err := net.SplitHostPort(instance)
	if err != nil {
		return false
	}
	masterHost, masterPort, err := net.SplitHostPort(master)
	if err != nil {
		return false
	}
	if instancePort != masterPort {
		return false
	}
	if sameDashboardHost(instanceHost, masterHost) {
		return true
	}
	if isLoopbackHost(masterHost) {
		return portCount[instancePort] <= 1
	}
	return false
}

func sameDashboardHost(left, right string) bool {
	left, right = strings.TrimSpace(left), strings.TrimSpace(right)
	if strings.EqualFold(left, right) {
		return true
	}
	leftIP, rightIP := net.ParseIP(left), net.ParseIP(right)
	return leftIP != nil && rightIP != nil && leftIP.Equal(rightIP)
}

func isLoopbackHost(host string) bool {
	host = strings.TrimSpace(host)
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func mergeAvailability(upSeries, stateSeries []promquery.Series) []DashboardSeries {
	keyOf := func(item promquery.Series) string {
		return item.Metric["cluster_id"] + "|" + item.Metric["instance"]
	}
	states := map[string]map[float64]float64{}
	for _, item := range stateSeries {
		byTs := map[float64]float64{}
		for _, point := range item.Points {
			byTs[point[0]] = point[1]
		}
		states[keyOf(item)] = byTs
	}
	out := make([]DashboardSeries, 0, len(upSeries))
	for _, item := range upSeries {
		instance := item.Metric["instance"]
		points := make([][2]float64, 0, len(item.Points))
		for _, point := range item.Points {
			value := 0.0
			if point[1] >= 1 {
				value = 1
				if ns, ok := states[keyOf(item)][point[0]]; ok && ns != 1 {
					value = 0
				}
			}
			points = append(points, [2]float64{point[0], value})
		}
		id, _ := strconv.ParseUint(item.Metric["cluster_id"], 10, 64)
		out = append(out, DashboardSeries{Key: "availability", Label: instance, ClusterID: uint(id), Points: points})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ClusterID != out[j].ClusterID {
			return out[i].ClusterID < out[j].ClusterID
		}
		return out[i].Label < out[j].Label
	})
	return out
}

type ClusterDashboardHandler struct {
	service *ClusterDashboardService
}

func NewClusterDashboardHandler(service *ClusterDashboardService) *ClusterDashboardHandler {
	return &ClusterDashboardHandler{service: service}
}

// @Summary 首页集群大盘（集群卡片 / 节点 / 趋势 / 异常信号）
// @Tags Dashboard
// @Produce json
// @Param cluster_id query int false "集群 ID，空表示全部集群"
// @Param range query string false "时间范围：15m|1h|6h|24h|7d|30d|90d|1y" default(1h)
// @Param start query string false "自定义起点：RFC3339 或秒 / 毫秒时间戳，优先于 range"
// @Param end query string false "自定义终点，缺省为当前时间；跨度不超过 366 天"
// @Success 200 {object} DashboardDataResponse{data=ClusterDashboard}
// @Failure 400 {object} DashboardDataResponse
// @Router /api/v1/dashboard/home/clusters [get]
func (h *ClusterDashboardHandler) GetClusterDashboard(c *gin.Context) {
	var clusterID uint
	if raw := strings.TrimSpace(c.Query("cluster_id")); raw != "" {
		parsed, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			c.JSON(http.StatusBadRequest, DashboardDataResponse{ErrorMsg: "invalid cluster_id"})
			return
		}
		clusterID = uint(parsed)
	}
	envFilter, err := parseEnvironmentQuery(c.Query("environment"))
	if err != nil {
		c.JSON(http.StatusBadRequest, DashboardDataResponse{ErrorMsg: invalidEnvironmentMessage(c.Request.Context())})
		return
	}
	window, err := promquery.ParseWindow(c.Query("start"), c.Query("end"), time.Now())
	if err != nil {
		c.JSON(http.StatusBadRequest, DashboardDataResponse{ErrorMsg: err.Error()})
		return
	}
	data, err := h.service.GetClusterDashboardForEnvironment(c.Request.Context(), clusterID, c.Query("range"), window, envFilter)
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, ErrInvalidClusterDashboardQuery) {
			status = http.StatusBadRequest
		}
		c.JSON(status, DashboardDataResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, DashboardDataResponse{Data: data})
}
