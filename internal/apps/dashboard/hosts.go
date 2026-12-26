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
	"net/http"
	"sort"
	"strconv"
	"strings"
	gosync "sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/apps/host"
	"github.com/LeonYoah/stx/internal/pkg/promquery"
)

var hostPanels = []detailPanel{
	{key: "cpu", unit: "percent", queries: []detailQuery{
		{dimLabel: "mode", kind: detailRate, expr: `100 * sum by (host_id, mode) (rate(stx_host_cpu_seconds_total{%[1]s, mode!="idle"}[5m])) / on(host_id) group_left() max by (host_id) (stx_host_cpu_cores{%[1]s})`},
	}},
	{key: "memory", unit: "bytes", queries: []detailQuery{
		{dim: "used", expr: `max by (host_id) (stx_host_memory_bytes{%[1]s, kind="total"}) - on(host_id) max by (host_id) (stx_host_memory_bytes{%[1]s, kind="available"})`},
		{dim: "cached", expr: `max by (host_id) (stx_host_memory_bytes{%[1]s, kind="cached"})`},
		{dim: "available", expr: `max by (host_id) (stx_host_memory_bytes{%[1]s, kind="available"})`},
	}},
	{key: "load", unit: "count", queries: []detailQuery{
		{dimLabel: "kind", expr: `max by (host_id, kind) (stx_host_load{%[1]s})`},
	}},
	{key: "net", unit: "bytes_per_second", queries: []detailQuery{
		{dim: "rx", dimLabel: "iface", kind: detailRate, expr: `sum by (host_id, iface) (rate(stx_host_net_receive_bytes_total{%[1]s}[5m]))`},
		{dim: "tx", dimLabel: "iface", kind: detailRate, expr: `sum by (host_id, iface) (rate(stx_host_net_transmit_bytes_total{%[1]s}[5m]))`},
	}},
	{key: "disk_io", unit: "bytes_per_second", queries: []detailQuery{
		{dim: "read", dimLabel: "device", kind: detailRate, expr: `sum by (host_id, device) (rate(stx_host_disk_read_bytes_total{%[1]s}[5m]))`},
		{dim: "write", dimLabel: "device", kind: detailRate, expr: `sum by (host_id, device) (rate(stx_host_disk_write_bytes_total{%[1]s}[5m]))`},
	}},
	{key: "disk_util", unit: "percent", queries: []detailQuery{
		{dimLabel: "device", kind: detailRate, expr: `100 * sum by (host_id, device) (rate(stx_host_disk_io_time_seconds_total{%[1]s}[5m]))`},
	}},
	{key: "fs_used", unit: "percent", queries: []detailQuery{
		{dimLabel: "mountpoint", expr: `100 * (1 - stx_host_fs_avail_bytes{%[1]s} / clamp_min(stx_host_fs_size_bytes{%[1]s}, 1))`},
	}},
	{key: "fs_inodes", unit: "percent", queries: []detailQuery{
		{dimLabel: "mountpoint", expr: `100 * (1 - stx_host_fs_files_free{%[1]s} / clamp_min(stx_host_fs_files{%[1]s}, 1))`},
	}},
	{key: "tcp", unit: "count", queries: []detailQuery{
		{dim: "established", expr: `max by (host_id) (stx_host_tcp_established{%[1]s})`},
	}},
	{key: "fds", unit: "count", queries: []detailQuery{
		{dim: "allocated", expr: `max by (host_id) (stx_host_fds_allocated{%[1]s})`},
	}},
}

var k8sHostPanels = []detailPanel{
	{key: "cpu", unit: "cores", queries: []detailQuery{
		{dimLabel: "cluster_name", expr: `sum by (host_id, cluster_name) (stx_k8s_container_cpu_usage_cores{%[1]s})`},
	}},
	{key: "memory", unit: "bytes", queries: []detailQuery{
		{dimLabel: "cluster_name", expr: `sum by (host_id, cluster_name) (stx_k8s_container_memory_working_set_bytes{%[1]s})`},
		{dim: "limit", dimLabel: "cluster_name", expr: `sum by (host_id, cluster_name) (stx_k8s_container_memory_limit_bytes{%[1]s})`},
	}},
	{key: "active_pods", unit: "count", queries: []detailQuery{
		{dimLabel: "cluster_name", expr: `sum by (host_id, cluster_name) (stx_k8s_active_pods{%[1]s})`},
	}},
	{key: "app_peak_mem", unit: "percent", queries: []detailQuery{
		{dimLabel: "cluster_name", expr: `max by (host_id, cluster_name) (stx_k8s_app_max_pod_memory_ratio{%[1]s})`},
	}},
	{key: "fs_used", unit: "percent", queries: []detailQuery{
		{dimLabel: "pvc", expr: `100 * max by (host_id, namespace, pvc) (stx_k8s_pvc_used_bytes{%[1]s}) / clamp_min(max by (host_id, namespace, pvc) (stx_k8s_pvc_capacity_bytes{%[1]s}), 1)`},
	}},
	{key: "node_pressure", unit: "count", queries: []detailQuery{
		{dimLabel: "condition", expr: `max by (host_id, condition) (stx_k8s_node_condition{%[1]s, condition=~"MemoryPressure|DiskPressure|PIDPressure"})`},
	}},
}

var k8sOptionalHostPanelKeys = map[string]bool{
	"app_peak_mem":  true,
	"fs_used":       true,
	"node_pressure": true,
}

type HomeHostEntry struct {
	ID               uint          `json:"id"`
	Name             string        `json:"name"`
	Environment      string        `json:"environment,omitempty"`
	IP               string        `json:"ip"`
	HostType         string        `json:"host_type"`
	Status           string        `json:"status,omitempty"`
	IsOnline         bool          `json:"is_online"`
	K8sAPIURL        string        `json:"k8s_api_url,omitempty"`
	AgentStatus      string        `json:"agent_status"`
	MetricsSupported bool          `json:"metrics_supported"`
	CPUCores         int           `json:"cpu_cores,omitempty"`
	TotalMemoryBytes int64         `json:"total_memory_bytes,omitempty"`
	LastHeartbeatMs  *int64        `json:"last_heartbeat_ms,omitempty"`
	BootTimeMs       *int64        `json:"boot_time_ms,omitempty"`
	Panels           []DetailPanel `json:"panels"`
}

type HostDashboard struct {
	Source        string          `json:"source"`
	Reason        string          `json:"reason,omitempty"`
	Environment   string          `json:"environment,omitempty"`
	Range         string          `json:"range"`
	StartMs       int64           `json:"start_ms"`
	EndMs         int64           `json:"end_ms"`
	StepSeconds   int             `json:"step_seconds"`
	Hosts         []HomeHostEntry `json:"hosts"`
	PartialErrors []string        `json:"partial_errors,omitempty"`
}

type HostInventory interface {
	List(ctx context.Context, filter *host.HostFilter) ([]*host.Host, int64, error)
}

type hostLivenessConfig interface {
	GetHeartbeatTimeout() time.Duration
	GetProcessStartedAt() time.Time
}

type HostClusterNodes interface {
	GetNodes(ctx context.Context, clusterID uint) ([]*cluster.NodeInfo, error)
}

type hostClusterGetter interface {
	Get(ctx context.Context, id uint) (*cluster.Cluster, error)
}

type HostDashboardService struct {
	rangeQuery   func(ctx context.Context, query string, start, end time.Time, step int) ([]promquery.Series, error)
	instantQuery func(ctx context.Context, query string, at time.Time) ([]promquery.Sample, error)
	hosts        HostInventory
	clusters     HostClusterNodes
	now          func() time.Time
}

func NewHostDashboardService(hosts HostInventory, clusters HostClusterNodes) *HostDashboardService {
	return &HostDashboardService{
		rangeQuery:   dashboardPromCache.wrapRange(promquery.Range),
		instantQuery: dashboardPromCache.wrapInstant(promquery.Instant),
		hosts:        hosts,
		clusters:     clusters,
		now:          time.Now,
	}
}

type hostTask struct {
	panel int
	dim   string
	dimL  string
	query string
	out   []promquery.Series
	err   error
}

func (s *HostDashboardService) hostLivenessBounds() (time.Duration, time.Time) {
	timeout := 30 * time.Second
	var since time.Time
	if cfg, ok := s.hosts.(hostLivenessConfig); ok {
		if t := cfg.GetHeartbeatTimeout(); t > 0 {
			timeout = t
		}
		since = cfg.GetProcessStartedAt()
	}
	return timeout, since
}

func (s *HostDashboardService) GetHostDashboard(ctx context.Context, clusterID uint, rangeKey string, custom *promquery.Window) (*HostDashboard, error) {
	return s.GetHostDashboardForEnvironment(ctx, clusterID, rangeKey, custom, "")
}

func (s *HostDashboardService) GetHostDashboardForEnvironment(ctx context.Context, clusterID uint, rangeKey string, custom *promquery.Window, envFilter string) (*HostDashboard, error) {
	now := s.now().UTC()
	rangeName, start, end, err := promquery.ResolveWindow(rangeKey, custom, alignPresetNow(now, custom))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidClusterDashboardQuery, err)
	}
	step := promquery.RangeSteps[rangeName]
	if step == 0 {
		step = promquery.AutoStep(end.Sub(start))
	}
	out := &HostDashboard{
		Environment: envFilter, Range: rangeName, StartMs: start.UnixMilli(), EndMs: end.UnixMilli(),
		StepSeconds: step, Hosts: []HomeHostEntry{},
	}

	hosts, _, err := s.hosts.List(ctx, &host.HostFilter{})
	if err != nil {
		return nil, fmt.Errorf("list hosts: %w", err)
	}
	allowed := map[uint]bool(nil)
	k8sClusterFilter := ""
	if clusterID > 0 && s.clusters != nil {
		var targetCluster *cluster.Cluster
		if getter, ok := s.clusters.(hostClusterGetter); ok {
			if c, getErr := getter.Get(ctx, clusterID); getErr == nil && c != nil {
				targetCluster = c
			}
		} else if lister, ok := s.clusters.(dashboardClusterLister); ok {
			if listed, _, listErr := lister.List(ctx, &cluster.ClusterFilter{Scope: cluster.ClusterScopeAll, Page: 1, PageSize: 1000}); listErr == nil {
				for _, item := range listed {
					if item != nil && item.ID == clusterID {
						targetCluster = item
						break
					}
				}
			}
		}
		if envFilter != "" && (targetCluster == nil || !matchesEnvironment(targetCluster.Environment, envFilter)) {
			if reason := promquery.UnavailableReason(); reason != "" {
				out.Source, out.Reason = promquery.SourceNone, reason
			} else {
				out.Source = promquery.SourcePrometheus
			}
			return out, nil
		}
		if targetCluster != nil {
			if targetCluster.Capabilities().IsKubernetes {
				allowed = map[uint]bool{}
				k8sHostID := resolveClusterK8sHostID(targetCluster)
				if k8sHostID > 0 {
					allowed[k8sHostID] = true
				}
				k8sClusterFilter = fmt.Sprintf(`,cluster_id="%d"`, clusterID)
			} else if !targetCluster.Capabilities().SupportsAgentMonitorConfig {
				allowed = map[uint]bool{}
			}
		}
		if allowed == nil {
			nodes, err := s.clusters.GetNodes(ctx, clusterID)
			if err != nil {
				return nil, fmt.Errorf("list cluster nodes: %w", err)
			}
			allowed = map[uint]bool{}
			for _, node := range nodes {
				if node != nil && node.HostID > 0 {
					allowed[node.HostID] = true
				}
			}
		}
	} else if clusterID > 0 && envFilter != "" {
		if reason := promquery.UnavailableReason(); reason != "" {
			out.Source, out.Reason = promquery.SourceNone, reason
		} else {
			out.Source = promquery.SourcePrometheus
		}
		return out, nil
	}
	entries := []*host.Host{}
	for _, item := range hosts {
		if item == nil {
			continue
		}
		if item.HostType != "" && item.HostType != host.HostTypeBareMetal && item.HostType != host.HostTypeKubernetes {
			continue
		}
		if allowed != nil {
			if !allowed[item.ID] {
				continue
			}
		} else if !matchesEnvironment(item.Environment, envFilter) {
			continue
		}
		entries = append(entries, item)
	}
	sort.Slice(entries, func(i, j int) bool {
		pi, pj := environmentPriority(entries[i].Environment), environmentPriority(entries[j].Environment)
		if pi != pj {
			return pi < pj
		}
		return entries[i].ID < entries[j].ID
	})

	if reason := promquery.UnavailableReason(); reason != "" {
		out.Source, out.Reason = promquery.SourceNone, reason
	} else {
		out.Source = promquery.SourcePrometheus
	}

	heartbeatTimeout, processStartedAt := s.hostLivenessBounds()
	for _, item := range entries {
		info := item.ToHostInfo(heartbeatTimeout, processStartedAt)
		hostType := item.HostType
		if hostType == "" {
			hostType = host.HostTypeBareMetal
		}
		metricsSupported := strings.TrimSpace(item.AgentID) != ""
		if hostType == host.HostTypeKubernetes {
			metricsSupported = true
		}
		entry := HomeHostEntry{
			ID:               item.ID,
			Name:             item.Name,
			Environment:      normalizeStoredEnvironment(item.Environment),
			IP:               item.IPAddress,
			HostType:         string(hostType),
			Status:           string(info.Status),
			IsOnline:         info.IsOnline,
			K8sAPIURL:        info.K8sAPIURL,
			AgentStatus:      string(item.AgentStatus),
			MetricsSupported: metricsSupported,
			CPUCores:         item.CPUCores,
			TotalMemoryBytes: item.TotalMemory,
			Panels:           []DetailPanel{},
		}
		if item.LastHeartbeat != nil {
			ms := item.LastHeartbeat.UnixMilli()
			entry.LastHeartbeatMs = &ms
		}
		out.Hosts = append(out.Hosts, entry)
	}
	if out.Source != promquery.SourcePrometheus {
		return out, nil
	}

	bmHostIndex := map[uint]int{}
	bmIDs := make([]string, 0, len(entries))
	k8sHostIndex := map[uint]int{}
	k8sIDs := make([]string, 0, len(entries))
	for h, item := range entries {
		if !out.Hosts[h].MetricsSupported {
			continue
		}
		if out.Hosts[h].HostType == string(host.HostTypeKubernetes) {
			k8sHostIndex[item.ID] = h
			k8sIDs = append(k8sIDs, strconv.FormatUint(uint64(item.ID), 10))
		} else {
			bmHostIndex[item.ID] = h
			bmIDs = append(bmIDs, strconv.FormatUint(uint64(item.ID), 10))
		}
	}
	if len(bmIDs) == 0 && len(k8sIDs) == 0 {
		return out, nil
	}

	bmTasks := []*hostTask{}
	if len(bmIDs) > 0 {
		sel := fmt.Sprintf(`job="stx_host",host_id=~"%s"`, strings.Join(bmIDs, "|"))
		for p, panel := range hostPanels {
			for _, q := range panel.queries {
				bmTasks = append(bmTasks, &hostTask{panel: p, dim: q.dim, dimL: q.dimLabel, query: fmt.Sprintf(adaptDetailExpr(q.kind, q.expr, step), sel)})
			}
		}
	}
	k8sTasks := []*hostTask{}
	if len(k8sIDs) > 0 {
		k8sSel := fmt.Sprintf(`job="seatunnel_k8s_container",host_id=~"%s"%s`, strings.Join(k8sIDs, "|"), k8sClusterFilter)
		for p, panel := range k8sHostPanels {
			for _, q := range panel.queries {
				k8sTasks = append(k8sTasks, &hostTask{panel: p, dim: q.dim, dimL: q.dimLabel, query: fmt.Sprintf(adaptDetailExpr(q.kind, q.expr, step), k8sSel)})
			}
		}
	}

	var wg gosync.WaitGroup
	for _, task := range bmTasks {
		wg.Add(1)
		go func(task *hostTask) {
			defer wg.Done()
			task.out, task.err = s.rangeQuery(ctx, task.query, start, end, step)
		}(task)
	}
	for _, task := range k8sTasks {
		wg.Add(1)
		go func(task *hostTask) {
			defer wg.Done()
			task.out, task.err = s.rangeQuery(ctx, task.query, start, end, step)
		}(task)
	}
	bootByHost := map[uint]float64{}
	if len(bmIDs) > 0 {
		bmSel := fmt.Sprintf(`job="stx_host",host_id=~"%s"`, strings.Join(bmIDs, "|"))
		wg.Add(1)
		go func() {
			defer wg.Done()
			samples, err := s.instantQuery(ctx,
				fmt.Sprintf(`max by (host_id) (stx_host_boot_time_seconds{%s})`, bmSel), end)
			if err != nil {
				return
			}
			for _, sm := range samples {
				if id, perr := strconv.ParseUint(sm.Metric["host_id"], 10, 64); perr == nil {
					bootByHost[uint(id)] = sm.Value
				}
			}
		}()
	}
	wg.Wait()

	seriesByHostPanel := map[int]map[int][]DetailSeries{}
	partialSeen := map[string]bool{}
	collectSeries := func(tasks []*hostTask, panels []detailPanel, index map[uint]int) {
		for _, task := range tasks {
			if task.err != nil {
				key := panels[task.panel].key
				if !partialSeen[key] {
					out.PartialErrors = append(out.PartialErrors, key)
					partialSeen[key] = true
				}
				continue
			}
			for _, serie := range task.out {
				hostID, err := strconv.ParseUint(serie.Metric["host_id"], 10, 64)
				if err != nil {
					continue
				}
				h, ok := index[uint(hostID)]
				if !ok {
					continue
				}
				byPanel := seriesByHostPanel[h]
				if byPanel == nil {
					byPanel = map[int][]DetailSeries{}
					seriesByHostPanel[h] = byPanel
				}
				byPanel[task.panel] = append(byPanel[task.panel], DetailSeries{
					Instance: out.Hosts[h].Name,
					Label:    detailSeriesLabel(task, serie),
					Points:   serie.Points,
				})
			}
		}
	}
	collectSeries(bmTasks, hostPanels, bmHostIndex)
	collectSeries(k8sTasks, k8sHostPanels, k8sHostIndex)

	for h := range entries {
		entry := &out.Hosts[h]
		if !entry.MetricsSupported {
			continue
		}
		if entry.HostType == string(host.HostTypeKubernetes) {
			for p, panel := range k8sHostPanels {
				series := seriesByHostPanel[h][p]
				if k8sOptionalHostPanelKeys[panel.key] && len(series) == 0 {
					continue
				}
				item := DetailPanel{Key: panel.key, Unit: panel.unit, Series: series}
				if item.Series == nil {
					item.Series = []DetailSeries{}
				}
				sort.Slice(item.Series, func(a, b int) bool { return item.Series[a].Label < item.Series[b].Label })
				entry.Panels = append(entry.Panels, item)
			}
			continue
		}
		for p, panel := range hostPanels {
			item := DetailPanel{Key: panel.key, Unit: panel.unit, Series: seriesByHostPanel[h][p]}
			if item.Series == nil {
				item.Series = []DetailSeries{}
			}
			sort.Slice(item.Series, func(a, b int) bool { return item.Series[a].Label < item.Series[b].Label })
			entry.Panels = append(entry.Panels, item)
		}
		if bt := bootByHost[entry.ID]; bt > 0 {
			ms := int64(bt * 1000)
			entry.BootTimeMs = &ms
		}
	}
	return out, nil
}

func resolveClusterK8sHostID(c *cluster.Cluster) uint {
	if c == nil {
		return 0
	}
	if c.K8sHostID != nil && *c.K8sHostID > 0 {
		return *c.K8sHostID
	}
	if cfg := c.K8sSessionConfig(); cfg != nil && cfg.HostID > 0 {
		return cfg.HostID
	}
	if appCfg := c.K8sApplicationConfig(); appCfg != nil && appCfg.HostID > 0 {
		return appCfg.HostID
	}
	return 0
}

func detailSeriesLabel(task *hostTask, serie promquery.Series) string {
	label := strings.TrimSpace(serie.Metric[task.dimL])
	if task.dimL == "pvc" && label != "" {
		if ns := strings.TrimSpace(serie.Metric["namespace"]); ns != "" {
			label = ns + "/" + label
		}
	}
	if label == "" {
		label = task.dimL
	}
	switch {
	case task.dim != "" && label != "":
		return task.dim + " " + label
	case label != "":
		return label
	default:
		return task.dim
	}
}

type HostDashboardHandler struct {
	service *HostDashboardService
}

func NewHostDashboardHandler(service *HostDashboardService) *HostDashboardHandler {
	return &HostDashboardHandler{service: service}
}

// @Summary 首页主机视图（CPU / 内存 / 负载 / 网络 / 磁盘 / 文件系统，按主机分组）
// @Tags Dashboard
// @Produce json
// @Param cluster_id query int false "只看跑该集群节点的主机"
// @Param range query string false "时间范围：15m|1h|6h|24h|7d|30d|90d|1y" default(1h)
// @Param start query string false "自定义起点：RFC3339 或秒 / 毫秒时间戳，优先于 range"
// @Param end query string false "自定义终点，缺省为当前时间；跨度不超过 366 天"
// @Success 200 {object} DashboardDataResponse{data=HostDashboard}
// @Failure 400 {object} DashboardDataResponse
// @Router /api/v1/dashboard/home/hosts [get]
func (h *HostDashboardHandler) GetHostDashboard(c *gin.Context) {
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
	data, err := h.service.GetHostDashboardForEnvironment(c.Request.Context(), clusterID, c.Query("range"), window, envFilter)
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
