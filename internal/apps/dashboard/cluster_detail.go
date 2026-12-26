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
	"github.com/LeonYoah/stx/internal/pkg/promquery"
)

type detailQueryKind int

const (
	detailGaugeAvg detailQueryKind = iota
	detailGaugeMax
	detailRate
	detailRaw
)

func adaptDetailExpr(kind detailQueryKind, expr string, step int) string {
	switch kind {
	case detailRate:
		return strings.ReplaceAll(expr, "[5m]", "["+promquery.RangeWindow(step, 5*time.Minute)+"]")
	case detailGaugeMax:
		return promquery.SampleGauge(step, "max", expr)
	case detailRaw:
		return expr
	default:
		return promquery.SampleGauge(step, "avg", expr)
	}
}

type detailQuery struct {
	dim      string
	dimLabel string
	kind     detailQueryKind
	expr     string
}

type detailPanel struct {
	key     string
	unit    string
	queries []detailQuery
}

var clusterDetailGroups = map[string][]detailPanel{
	"jvm": {
		{key: "heap_pools", unit: "bytes", queries: []detailQuery{
			{dimLabel: "pool", expr: `sum by (instance, pool) (jvm_memory_pool_bytes_used{%[1]s, pool=~".*(Eden|Survivor|Old|Tenured).*"})`},
		}},
		{key: "nonheap", unit: "bytes", queries: []detailQuery{
			{dimLabel: "pool", expr: `sum by (instance, pool) (jvm_memory_pool_bytes_used{%[1]s, pool=~"Metaspace|Code.*|Compressed Class Space"})`},
		}},
		{key: "buffer", unit: "bytes", queries: []detailQuery{
			{dimLabel: "pool", expr: `sum by (instance, pool) (jvm_buffer_pool_used_bytes{%[1]s})`},
		}},
		{key: "heap", unit: "bytes", queries: []detailQuery{
			{dim: "used", expr: `sum by (instance) (jvm_memory_bytes_used{%[1]s, area="heap"})`},
			{dim: "committed", expr: `sum by (instance) (jvm_memory_bytes_committed{%[1]s, area="heap"})`},
		}},
	},
	"gc": {
		{key: "gc_rate", unit: "per_second", queries: []detailQuery{
			{dimLabel: "gc", kind: detailRate, expr: `sum by (instance, gc) (rate(jvm_gc_collection_seconds_count{%[1]s}[5m]))`},
		}},
		{key: "gc_pause", unit: "percent", queries: []detailQuery{
			{dimLabel: "gc", kind: detailRate, expr: `100 * sum by (instance, gc) (rate(jvm_gc_collection_seconds_sum{%[1]s}[5m]))`},
		}},
		{key: "threads", unit: "count", queries: []detailQuery{
			{dim: "current", expr: `max by (instance) (jvm_threads_current{%[1]s})`},
			{dim: "daemon", expr: `max by (instance) (jvm_threads_daemon{%[1]s})`},
			{dim: "peak", expr: `max by (instance) (jvm_threads_peak{%[1]s})`},
		}},
		{key: "thread_states", unit: "count", queries: []detailQuery{
			{dimLabel: "state", expr: `sum by (instance, state) (jvm_threads_state{%[1]s, state=~"BLOCKED|WAITING|TIMED_WAITING"})`},
		}},
		{key: "deadlocked", unit: "count", queries: []detailQuery{
			{dim: "deadlocked", expr: `max by (instance) (jvm_threads_deadlocked{%[1]s})`},
			{dim: "monitor", expr: `max by (instance) (jvm_threads_deadlocked_monitor{%[1]s})`},
		}},
	},
	"sched": {
		{key: "pool", unit: "count", queries: []detailQuery{
			{dim: "size", expr: `max by (instance) (job_thread_pool_poolSize{%[1]s})`},
			{dim: "active", expr: `max by (instance) (job_thread_pool_activeCount{%[1]s})`},
			{dim: "queued", kind: detailGaugeMax, expr: `max by (instance) (job_thread_pool_queueTaskCount{%[1]s})`},
		}},
		{key: "reject", unit: "per_second", queries: []detailQuery{
			{dim: "reject", kind: detailRate, expr: `sum by (instance) (rate(job_thread_pool_rejection_total{%[1]s}[5m]))`},
		}},
		{key: "op_latency", unit: "ms", queries: []detailQuery{
			{dim: "request_slot", kind: detailGaugeMax, expr: `max by (instance) (request_slot_operation_last_invocation_latency_ms{%[1]s})`},
			{dim: "report_metrics", kind: detailGaugeMax, expr: `max by (instance) (report_metrics_operation_last_invocation_latency_ms{%[1]s})`},
		}},
		{key: "hz_queue", unit: "count", queries: []detailQuery{
			{dimLabel: "type", kind: detailGaugeMax, expr: `sum by (instance, type) (hazelcast_executor_queueSize{%[1]s})`},
		}},
		{key: "partitions", unit: "count", queries: []detailQuery{
			{dim: "total", expr: `max by (instance) (hazelcast_partition_partitionCount{%[1]s})`},
			{dim: "active", expr: `max by (instance) (hazelcast_partition_activePartition{%[1]s})`},
		}},
		{key: "members", unit: "count", queries: []detailQuery{
			{dim: "members", expr: `max by (cluster_id) (node_count{%[1]s})`},
		}},
	},
	"store": {
		{key: "store_owned", unit: "count", queries: []detailQuery{
			{dimLabel: "store", expr: `sum by (instance, store) (engine_state_store_local_owned_entries{%[1]s})`},
		}},
		{key: "store_backup", unit: "count", queries: []detailQuery{
			{dimLabel: "store", expr: `sum by (instance, store) (engine_state_store_local_backup_entries{%[1]s})`},
		}},
		{key: "store_heap", unit: "bytes", queries: []detailQuery{
			{dim: "total", expr: `sum by (instance) (engine_state_store_local_heap_cost_bytes{%[1]s})`},
		}},
	},
	"proc": {
		{key: "offheap", unit: "bytes", queries: []detailQuery{
			{dim: "rss", expr: `max by (instance) (process_resident_memory_bytes{%[1]s})`},
			{dim: "offheap", expr: `sum by (instance) (jvm_memory_bytes_used{%[1]s, area="nonheap"}) + on (instance) sum by (instance) (jvm_buffer_pool_used_bytes{%[1]s})`},
		}},
		{key: "fds", unit: "count", queries: []detailQuery{
			{dim: "open", expr: `max by (instance) (process_open_fds{%[1]s})`},
			{dim: "max", expr: `max by (instance) (process_max_fds{%[1]s})`},
		}},
		{key: "classes", unit: "count", queries: []detailQuery{
			{dim: "loaded", expr: `max by (instance) (jvm_classes_currently_loaded{%[1]s})`},
		}},
		{key: "class_load_rate", unit: "per_second", queries: []detailQuery{
			{dim: "loaded", kind: detailRate, expr: `sum by (instance) (rate(jvm_classes_loaded_total{%[1]s}[5m]))`},
			{dim: "unloaded", kind: detailRate, expr: `sum by (instance) (rate(jvm_classes_unloaded_total{%[1]s}[5m]))`},
		}},
	},
}

type DetailSeries struct {
	Instance string       `json:"instance"`
	Label    string       `json:"label"`
	Points   [][2]float64 `json:"points"`
}

type DetailPanel struct {
	Key       string         `json:"key"`
	Unit      string         `json:"unit"`
	Reference *float64       `json:"reference,omitempty"`
	Series    []DetailSeries `json:"series"`
}

type DetailEvent struct {
	TsMs  int64  `json:"ts_ms"`
	Kind  string `json:"kind"`
	Label string `json:"label"`
}

type ClusterDetail struct {
	Source        string        `json:"source"`
	Reason        string        `json:"reason,omitempty"`
	Environment   string        `json:"environment,omitempty"`
	Range         string        `json:"range"`
	StartMs       int64         `json:"start_ms"`
	EndMs         int64         `json:"end_ms"`
	StepSeconds   int           `json:"step_seconds"`
	Group         string        `json:"group"`
	Panels        []DetailPanel `json:"panels"`
	Events        []DetailEvent `json:"events"`
	PartialErrors []string      `json:"partial_errors,omitempty"`
}

type detailTask struct {
	panel int
	dim   string
	dimL  string
	query string
	out   []promquery.Series
	err   error
}

func (s *ClusterDashboardService) resolveSchedMembersReference(ctx context.Context, clusterID uint) (float64, bool) {
	if s.clusters == nil || clusterID == 0 {
		return 0, false
	}
	c := s.lookupCluster(ctx, clusterID)
	if c != nil {
		caps := c.Capabilities()
		if !caps.HasPersistentNodes && !caps.HasRuntimePods {
			return 0, false
		}
	}
	if getter, ok := s.clusters.(clusterStatusGetter); ok {
		if status, err := getter.GetStatus(ctx, clusterID); err == nil && status != nil {
			return float64(status.TotalNodes), true
		}
	}
	if c != nil && c.Capabilities().IsKubernetes {
		if pods, ok, err := s.listK8sRuntimePods(ctx, c); ok && err == nil {
			return float64(len(pods)), true
		}
		return 0, false
	}
	if nodes, err := s.clusters.GetNodes(ctx, clusterID); err == nil {
		return float64(len(nodes)), true
	}
	return 0, false
}

func (s *ClusterDashboardService) GetClusterDetail(ctx context.Context, clusterID uint, rangeKey string, custom *promquery.Window, group string) (*ClusterDetail, error) {
	return s.GetClusterDetailForEnvironment(ctx, clusterID, rangeKey, custom, group, "")
}

func (s *ClusterDashboardService) GetClusterDetailForEnvironment(ctx context.Context, clusterID uint, rangeKey string, custom *promquery.Window, group, envFilter string) (*ClusterDetail, error) {
	now := s.now().UTC()
	rangeName, start, end, err := promquery.ResolveWindow(rangeKey, custom, alignPresetNow(now, custom))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidClusterDashboardQuery, err)
	}
	step := promquery.RangeSteps[rangeName]
	if step == 0 {
		step = promquery.AutoStep(end.Sub(start))
	}
	out := &ClusterDetail{
		Range: rangeName, StartMs: start.UnixMilli(), EndMs: end.UnixMilli(),
		StepSeconds: step, Group: group, Panels: []DetailPanel{}, Events: []DetailEvent{},
	}

	var matchedIDs []uint
	clusterNames := map[string]string{}
	if s.clusters != nil {
		if items, _, err := s.clusters.List(ctx, &cluster.ClusterFilter{Scope: cluster.ClusterScopeAll, Page: 1, PageSize: 1000}); err == nil {
			for _, item := range items {
				if item == nil {
					continue
				}
				clusterNames[strconv.FormatUint(uint64(item.ID), 10)] = item.Name
				if envFilter != "" && matchesEnvironment(item.Environment, envFilter) {
					matchedIDs = append(matchedIDs, item.ID)
				}
			}
		}
	}
	if clusterID > 0 {
		target := s.lookupCluster(ctx, clusterID)
		if target != nil {
			clusterNames[strconv.FormatUint(uint64(clusterID), 10)] = target.Name
		}
		if envFilter != "" {
			if target == nil || !matchesEnvironment(target.Environment, envFilter) {
				if reason := promquery.UnavailableReason(); reason != "" {
					out.Source, out.Reason = promquery.SourceNone, reason
				} else {
					out.Source, out.Reason = promquery.SourcePrometheus, "environment_mismatch"
				}
				return out, nil
			}
		}
		if target != nil {
			out.Environment = normalizeStoredEnvironment(target.Environment)
		}
	} else if envFilter != "" {
		out.Environment = envFilter
		if len(matchedIDs) == 0 {
			if reason := promquery.UnavailableReason(); reason != "" {
				out.Source, out.Reason = promquery.SourceNone, reason
			} else {
				out.Source = promquery.SourcePrometheus
			}
			return out, nil
		}
	}

	if reason := promquery.UnavailableReason(); reason != "" {
		out.Source, out.Reason = promquery.SourceNone, reason
		return out, nil
	}
	out.Source = promquery.SourcePrometheus

	sel := `job="seatunnel_engine_http"`
	if clusterID > 0 {
		sel = appendLabelSelector(sel, clusterSelectorForIDs([]uint{clusterID}))
	} else if envFilter != "" {
		sel = appendLabelSelector(sel, clusterSelectorForIDs(matchedIDs))
	}
	panels := clusterDetailGroups[group]
	tasks := []*detailTask{}
	for p, panel := range panels {
		for _, q := range panel.queries {
			tasks = append(tasks, &detailTask{panel: p, dim: q.dim, dimL: q.dimLabel, query: fmt.Sprintf(adaptDetailExpr(q.kind, q.expr, step), sel)})
		}
	}
	restartTask := &detailTask{panel: -1, query: fmt.Sprintf(`max by (instance) (process_start_time_seconds{%s})`, sel)}
	memberTask := &detailTask{panel: -2, query: fmt.Sprintf(`max by (cluster_id) (node_count{%s})`, sel)}
	tasks = append(tasks, restartTask, memberTask)

	var wg gosync.WaitGroup
	for _, task := range tasks {
		wg.Add(1)
		go func(task *detailTask) {
			defer wg.Done()
			task.out, task.err = s.rangeQuery(ctx, task.query, start, end, step)
		}(task)
	}
	wg.Wait()

	clusterName := func(cid string) string {
		if name := strings.TrimSpace(clusterNames[cid]); name != "" {
			return name
		}
		return "#" + cid
	}

	for i, panel := range panels {
		item := DetailPanel{Key: panel.key, Unit: panel.unit, Series: []DetailSeries{}}
		for _, task := range tasks {
			if task.panel != i {
				continue
			}
			if task.err != nil {
				out.PartialErrors = append(out.PartialErrors, panel.key)
				break
			}
			for _, serie := range task.out {
				label := task.dim
				if task.dimL != "" {
					label = strings.TrimSpace(serie.Metric[task.dimL])
					if label == "" {
						label = task.dimL
					}
				}
				instance := strings.TrimSpace(serie.Metric["instance"])
				if instance == "" {
					if cid := strings.TrimSpace(serie.Metric["cluster_id"]); cid != "" {
						instance = clusterName(cid)
					}
				}
				item.Series = append(item.Series, DetailSeries{
					Instance: instance,
					Label:    label,
					Points:   serie.Points,
				})
			}
		}
		sort.Slice(item.Series, func(a, b int) bool {
			if item.Series[a].Instance != item.Series[b].Instance {
				return item.Series[a].Instance < item.Series[b].Instance
			}
			return item.Series[a].Label < item.Series[b].Label
		})
		out.Panels = append(out.Panels, item)
	}
	if restartTask.err != nil {
		out.PartialErrors = append(out.PartialErrors, "event_restart")
	}
	if memberTask.err != nil {
		out.PartialErrors = append(out.PartialErrors, "event_members")
	}
	out.Events = detailEvents(restartTask.out, memberTask.out, clusterName)
	if group == "sched" && clusterID > 0 {
		if total, ok := s.resolveSchedMembersReference(ctx, clusterID); ok {
			for i := range out.Panels {
				if out.Panels[i].Key == "members" {
					v := total
					out.Panels[i].Reference = &v
				}
			}
		}
	}
	return out, nil
}

func detailEvents(startSeries, memberSeries []promquery.Series, clusterName func(string) string) []DetailEvent {
	if clusterName == nil {
		clusterName = func(cid string) string { return "cluster " + cid }
	}
	events := []DetailEvent{}
	for _, serie := range startSeries {
		for i := 1; i < len(serie.Points); i++ {
			if serie.Points[i][1] > serie.Points[i-1][1] {
				events = append(events, DetailEvent{
					TsMs: int64(serie.Points[i][0]), Kind: "node_restart",
					Label: strings.TrimSpace(serie.Metric["instance"]),
				})
			}
		}
	}
	for _, serie := range memberSeries {
		for i := 1; i < len(serie.Points); i++ {
			if serie.Points[i][1] != serie.Points[i-1][1] {
				cid := strings.TrimSpace(serie.Metric["cluster_id"])
				events = append(events, DetailEvent{
					TsMs: int64(serie.Points[i][0]), Kind: "members_change",
					Label: fmt.Sprintf("%s: %v → %v", clusterName(cid), serie.Points[i-1][1], serie.Points[i][1]),
				})
			}
		}
	}
	sort.Slice(events, func(i, j int) bool { return events[i].TsMs < events[j].TsMs })
	return events
}

type ClusterDetailHandler struct {
	service *ClusterDashboardService
}

func NewClusterDetailHandler(service *ClusterDashboardService) *ClusterDetailHandler {
	return &ClusterDetailHandler{service: service}
}

// @Summary 首页集群细节分组（JVM / GC 线程 / 调度 Hazelcast / 状态存储 / 进程网络）
// @Tags Dashboard
// @Produce json
// @Param cluster_id query int true "集群 ID"
// @Param group query string true "细节分组：jvm|gc|sched|store|proc"
// @Param range query string false "时间范围：15m|1h|6h|24h|7d|30d|90d|1y" default(1h)
// @Param start query string false "自定义起点：RFC3339 或秒 / 毫秒时间戳，优先于 range"
// @Param end query string false "自定义终点，缺省为当前时间；跨度不超过 366 天"
// @Success 200 {object} DashboardDataResponse{data=ClusterDetail}
// @Failure 400 {object} DashboardDataResponse
// @Router /api/v1/dashboard/home/clusters/detail [get]
func (h *ClusterDetailHandler) GetClusterDetail(c *gin.Context) {
	var clusterID uint
	if raw := strings.TrimSpace(c.Query("cluster_id")); raw != "" {
		parsed, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			c.JSON(http.StatusBadRequest, DashboardDataResponse{ErrorMsg: "invalid cluster_id"})
			return
		}
		clusterID = uint(parsed)
	}
	group := strings.ToLower(strings.TrimSpace(c.Query("group")))
	if _, ok := clusterDetailGroups[group]; !ok {
		c.JSON(http.StatusBadRequest, DashboardDataResponse{ErrorMsg: "group must be jvm|gc|sched|store|proc"})
		return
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
	data, err := h.service.GetClusterDetailForEnvironment(c.Request.Context(), clusterID, c.Query("range"), window, group, envFilter)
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
