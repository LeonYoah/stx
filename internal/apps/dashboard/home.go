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
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/LeonYoah/stx/internal/apps/auth"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/apps/monitoring"
	syncapp "github.com/LeonYoah/stx/internal/apps/sync"
	"github.com/LeonYoah/stx/internal/pkg/promquery"
	"github.com/LeonYoah/stx/internal/pkg/syncalert"
)

// homeAlertLimit 是「需要处理」里最多带入的告警条数。
// homeAlertLimit caps how many alerts enter the "needs attention" strip.
const homeAlertLimit = 5

// HomeJobSummaryProvider 提供首页作业汇总（由 sync 服务实现）。
// HomeJobSummaryProvider supplies the home job summary (implemented by the sync service).
type HomeJobSummaryProvider interface {
	GetHomeJobSummary(ctx context.Context, actor executionapp.Actor, clusterID uint, now time.Time) (*syncapp.HomeJobSummary, error)
}

// HomeMonitoringProvider 提供集群健康与告警（由 monitoring 服务实现）。
// HomeMonitoringProvider supplies cluster health and alerts (implemented by the monitoring service).
type HomeMonitoringProvider interface {
	GetClustersHealthFor(ctx context.Context, clusterID uint) (*monitoring.ClusterHealthData, error)
	ListAlertInstances(ctx context.Context, filter *monitoring.AlertInstanceFilter) (*monitoring.AlertInstanceListData, error)
}

type closedJobAlertTimesProvider interface {
	GetLatestClosedJobAlertTimesByTaskIDs(ctx context.Context, clusterID uint, ruleKey string, taskIDs []uint) (map[uint]time.Time, error)
}

// HomeClusterStats 是首页「集群健康」卡的数据。
// HomeClusterStats feeds the home "cluster health" card.
type HomeClusterStats struct {
	Total       int `json:"total"`
	Healthy     int `json:"healthy"`
	Degraded    int `json:"degraded"`
	Unhealthy   int `json:"unhealthy"`
	NodesOnline int `json:"nodes_online"`
	NodesTotal  int `json:"nodes_total"`
}

// HomeAlertStats 是首页「活跃告警」卡的数据。
// HomeAlertStats feeds the home "active alerts" card.
type HomeAlertStats struct {
	Active   int64 `json:"active"`
	Critical int64 `json:"critical"`
}

type jobBriefDescriber interface {
	DescribeJobsForDashboard(ctx context.Context, actor executionapp.Actor, ids []uint) (map[uint]syncapp.JobBrief, error)
}

type HomeAttentionItem struct {
	syncapp.HomeAttentionItem
	ClusterEnvironment string `json:"cluster_environment,omitempty"`
}

// HomeSummary 是 GET /api/v1/dashboard/home/summary 的返回。
// HomeSummary is the payload of GET /api/v1/dashboard/home/summary.
type HomeSummary struct {
	GeneratedAt time.Time               `json:"generated_at"`
	ClusterID   uint                    `json:"cluster_id,omitempty"`
	Environment string                  `json:"environment,omitempty"`
	Jobs        *syncapp.HomeJobSummary `json:"jobs"`
	Clusters    HomeClusterStats        `json:"clusters"`
	Alerts      HomeAlertStats          `json:"alerts"`
	Attention   []HomeAttentionItem     `json:"attention"`
	// PartialErrors 记录取数失败的区块（jobs / clusters / alerts），其余区块照常返回。
	// PartialErrors lists blocks that failed to load (jobs / clusters / alerts); the rest still return.
	PartialErrors []string `json:"partial_errors,omitempty"`
}

// HomeService 组合作业、集群与告警数据生成首页汇总。
// HomeService combines job, cluster and alert data into the home summary.
type HomeService struct {
	jobs       HomeJobSummaryProvider
	monitoring HomeMonitoringProvider
	clusters   dashboardClusterLister
	now        func() time.Time
}

// NewHomeService 创建首页汇总服务。
// NewHomeService creates the home summary service.
func NewHomeService(jobs HomeJobSummaryProvider, monitoringProvider HomeMonitoringProvider) *HomeService {
	return &HomeService{jobs: jobs, monitoring: monitoringProvider, now: time.Now}
}

func (s *HomeService) SetClusterSource(clusters dashboardClusterLister) {
	s.clusters = clusters
}

func emptyHomeJobSummary() *syncapp.HomeJobSummary {
	return &syncapp.HomeJobSummary{
		CDCThresholdSecond: syncalert.DefaultCDCDelayThresholdSeconds,
		WriteTrend:         [][2]float64{},
		CDCTrend:           [][2]float64{},
		Attention:          []syncapp.HomeAttentionItem{},
	}
}

// GetHomeSummary 生成首页汇总；单个区块失败只记入 PartialErrors，不让整页报错。
// GetHomeSummary builds the home summary; a failed block is only listed in PartialErrors so the page still loads.
func (s *HomeService) GetHomeSummary(ctx context.Context, actor executionapp.Actor, clusterID uint) *HomeSummary {
	return s.GetHomeSummaryForEnvironment(ctx, actor, clusterID, "")
}

func (s *HomeService) GetHomeSummaryForEnvironment(ctx context.Context, actor executionapp.Actor, clusterID uint, envFilter string) *HomeSummary {
	now := s.now().UTC()
	out := &HomeSummary{GeneratedAt: now, ClusterID: clusterID, Environment: envFilter, Attention: []HomeAttentionItem{}}

	clusterEnvByID, _, envErr := loadClusterEnvMap(ctx, s.clusters)
	if envErr != nil && envFilter != "" {
		out.PartialErrors = append(out.PartialErrors, "clusters")
		out.Jobs = emptyHomeJobSummary()
		return out
	}

	var matchedIDs []uint
	var matchedSet map[uint]bool
	if envFilter != "" {
		if clusterID > 0 {
			env, ok := clusterEnvByID[clusterID]
			if !ok || !matchesEnvironment(env, envFilter) {
				out.Jobs = emptyHomeJobSummary()
				return out
			}
			matchedIDs = []uint{clusterID}
			matchedSet = map[uint]bool{clusterID: true}
		} else {
			matchedIDs = matchingClusterIDs(clusterEnvByID, envFilter)
			if len(matchedIDs) == 0 {
				out.Jobs = emptyHomeJobSummary()
				return out
			}
			matchedSet = make(map[uint]bool, len(matchedIDs))
			for _, id := range matchedIDs {
				matchedSet[id] = true
			}
		}
	}

	if s.jobs != nil {
		if envFilter == "" || clusterID > 0 {
			jobs, err := s.jobs.GetHomeJobSummary(ctx, actor, clusterID, now)
			if err != nil {
				out.PartialErrors = append(out.PartialErrors, "jobs")
			} else if jobs != nil {
				out.Jobs = jobs
				cidStr := ""
				if clusterID > 0 {
					cidStr = strconv.FormatUint(uint64(clusterID), 10)
				}
				for _, item := range jobs.Attention {
					if item.ClusterID == "" && cidStr != "" {
						item.ClusterID = cidStr
					}
					out.Attention = append(out.Attention, HomeAttentionItem{HomeAttentionItem: item})
				}
			}
		} else {
			collected := make([]*syncapp.HomeJobSummary, 0, len(matchedIDs))
			jobFailed := false
			for _, cid := range matchedIDs {
				jobs, err := s.jobs.GetHomeJobSummary(ctx, actor, cid, now)
				if err != nil {
					jobFailed = true
					continue
				}
				if jobs == nil {
					continue
				}
				cidStr := strconv.FormatUint(uint64(cid), 10)
				for i := range jobs.Attention {
					if jobs.Attention[i].ClusterID == "" {
						jobs.Attention[i].ClusterID = cidStr
					}
				}
				collected = append(collected, jobs)
			}
			if jobFailed {
				out.PartialErrors = append(out.PartialErrors, "jobs")
			}
			if len(collected) > 0 {
				merged := mergeHomeJobSummaries(collected)
				out.Jobs = merged
				for _, item := range merged.Attention {
					out.Attention = append(out.Attention, HomeAttentionItem{HomeAttentionItem: item})
				}
			} else if !jobFailed {
				out.Jobs = emptyHomeJobSummary()
			}
		}
	}

	if s.monitoring != nil {
		if health, err := s.monitoring.GetClustersHealthFor(ctx, clusterID); err != nil {
			out.PartialErrors = append(out.PartialErrors, "clusters")
		} else if health != nil {
			for _, item := range health.Clusters {
				if item == nil {
					continue
				}
				if clusterID > 0 && item.ClusterID != clusterID {
					continue
				}
				if matchedSet != nil && !matchedSet[item.ClusterID] {
					continue
				}
				out.Clusters.Total++
				out.Clusters.NodesOnline += item.OnlineNodes
				out.Clusters.NodesTotal += item.TotalNodes
				out.Alerts.Active += item.ActiveAlerts
				out.Alerts.Critical += item.CriticalAlerts
				switch item.HealthStatus {
				case "healthy":
					out.Clusters.Healthy++
				case "degraded":
					out.Clusters.Degraded++
				case "unhealthy":
					out.Clusters.Unhealthy++
				}
			}
		}
		if envFilter == "" || clusterID > 0 || len(matchedIDs) == 1 {
			filter := &monitoring.AlertInstanceFilter{Status: monitoring.AlertDisplayStatusFiring, Page: 1, PageSize: homeAlertLimit}
			targetID := clusterID
			if targetID == 0 && len(matchedIDs) == 1 {
				targetID = matchedIDs[0]
			}
			if targetID > 0 {
				filter.ClusterID = strconv.FormatUint(uint64(targetID), 10)
			}
			if alerts, err := s.monitoring.ListAlertInstances(ctx, filter); err != nil {
				out.PartialErrors = append(out.PartialErrors, "alerts")
			} else if alerts != nil {
				out.Attention = appendAlertAttentionItems(out.Attention, alerts.Alerts)
			}
		} else {
			alertItems := make([]HomeAttentionItem, 0, len(matchedIDs)*homeAlertLimit)
			alertFailed := false
			for _, cid := range matchedIDs {
				filter := &monitoring.AlertInstanceFilter{
					Status:    monitoring.AlertDisplayStatusFiring,
					ClusterID: strconv.FormatUint(uint64(cid), 10),
					Page:      1,
					PageSize:  homeAlertLimit,
				}
				alerts, err := s.monitoring.ListAlertInstances(ctx, filter)
				if err != nil {
					alertFailed = true
					continue
				}
				if alerts != nil {
					alertItems = appendAlertAttentionItems(alertItems, alerts.Alerts)
				}
			}
			if alertFailed {
				out.PartialErrors = append(out.PartialErrors, "alerts")
			}
			s.attachAttentionEnvironments(ctx, actor, alertItems, clusterEnvByID)
			sortHomeAttention(alertItems)
			if len(alertItems) > homeAlertLimit {
				alertItems = alertItems[:homeAlertLimit]
			}
			out.Attention = append(out.Attention, alertItems...)
		}
	}
	s.attachAttentionEnvironments(ctx, actor, out.Attention, clusterEnvByID)
	if envFilter != "" {
		filtered := make([]HomeAttentionItem, 0, len(out.Attention))
		for _, item := range out.Attention {
			if matchesEnvironment(item.ClusterEnvironment, envFilter) {
				filtered = append(filtered, item)
			}
		}
		out.Attention = filtered
	}
	out.Attention = s.suppressHandledJobFailures(ctx, out.Attention, clusterID)
	sortHomeAttention(out.Attention)
	return out
}

func appendAlertAttentionItems(dst []HomeAttentionItem, alerts []*monitoring.AlertInstance) []HomeAttentionItem {
	for _, alert := range alerts {
		if alert == nil {
			continue
		}
		severity := "warning"
		if alert.Severity == monitoring.AlertSeverityCritical {
			severity = "critical"
		}
		dst = append(dst, HomeAttentionItem{
			HomeAttentionItem: syncapp.HomeAttentionItem{
				Kind: "alert", Severity: severity, Title: alert.AlertName, Detail: alert.ClusterName,
				ClusterID: alert.ClusterID, AlertID: alert.AlertID, At: alert.FiringAt, Viewable: true,
			},
		})
	}
	return dst
}

func (s *HomeService) attachAttentionEnvironments(ctx context.Context, actor executionapp.Actor, items []HomeAttentionItem, clusterEnvByID map[uint]string) {
	missingJobIDs := make([]uint, 0)
	seenJobs := make(map[uint]struct{})
	for i := range items {
		cid := strings.TrimSpace(items[i].ClusterID)
		if cid == "" && items[i].JobID > 0 {
			if _, ok := seenJobs[items[i].JobID]; !ok {
				seenJobs[items[i].JobID] = struct{}{}
				missingJobIDs = append(missingJobIDs, items[i].JobID)
			}
		}
	}
	if len(missingJobIDs) > 0 && s.jobs != nil {
		if describer, ok := s.jobs.(jobBriefDescriber); ok {
			if briefs, err := describer.DescribeJobsForDashboard(ctx, actor, missingJobIDs); err == nil {
				for i := range items {
					if strings.TrimSpace(items[i].ClusterID) != "" || items[i].JobID == 0 {
						continue
					}
					if brief, found := briefs[items[i].JobID]; found && brief.ClusterID > 0 {
						items[i].ClusterID = strconv.FormatUint(uint64(brief.ClusterID), 10)
					}
				}
			}
		}
	}
	for i := range items {
		if items[i].ClusterEnvironment != "" {
			continue
		}
		if id, err := strconv.ParseUint(strings.TrimSpace(items[i].ClusterID), 10, 64); err == nil && id > 0 {
			items[i].ClusterEnvironment = normalizeStoredEnvironment(clusterEnvByID[uint(id)])
		}
	}
}

func mergeHomeJobSummaries(summaries []*syncapp.HomeJobSummary) *syncapp.HomeJobSummary {
	if len(summaries) == 1 {
		return summaries[0]
	}
	out := emptyHomeJobSummary()
	writePoints := map[float64]float64{}
	cdcPoints := map[float64]float64{}
	hasProm := false
	fallbackSource := ""
	fallbackReason := ""
	for _, item := range summaries {
		if item == nil {
			continue
		}
		out.Running += item.Running
		out.RunningStreaming += item.RunningStreaming
		out.RunningBatch += item.RunningBatch
		out.Failed24h += item.Failed24h
		out.FailedPrev24h += item.FailedPrev24h
		out.WriteQPS += item.WriteQPS
		out.ReadQPS += item.ReadQPS
		if item.CDCThresholdSecond > 0 {
			out.CDCThresholdSecond = item.CDCThresholdSecond
		}
		if item.MaxCDCDelaySeconds != nil && (out.MaxCDCDelaySeconds == nil || *item.MaxCDCDelaySeconds > *out.MaxCDCDelaySeconds) {
			v := *item.MaxCDCDelaySeconds
			out.MaxCDCDelaySeconds = &v
			out.MaxCDCJobID = item.MaxCDCJobID
			out.MaxCDCTaskID = item.MaxCDCTaskID
			out.MaxCDCJobName = item.MaxCDCJobName
		}
		if item.TrendSource == promquery.SourcePrometheus {
			hasProm = true
		} else if fallbackSource == "" && item.TrendSource != "" {
			fallbackSource = item.TrendSource
			fallbackReason = item.TrendReason
		}
		for _, pt := range item.WriteTrend {
			writePoints[pt[0]] += pt[1]
		}
		for _, pt := range item.CDCTrend {
			if cur, ok := cdcPoints[pt[0]]; !ok || pt[1] > cur {
				cdcPoints[pt[0]] = pt[1]
			}
		}
		out.Attention = append(out.Attention, item.Attention...)
	}
	if hasProm {
		out.TrendSource = promquery.SourcePrometheus
	} else {
		out.TrendSource = fallbackSource
		out.TrendReason = fallbackReason
	}
	out.WriteTrend = sortedTrendPoints(writePoints)
	out.CDCTrend = sortedTrendPoints(cdcPoints)
	return out
}

func sortedTrendPoints(points map[float64]float64) [][2]float64 {
	if len(points) == 0 {
		return [][2]float64{}
	}
	ts := make([]float64, 0, len(points))
	for k := range points {
		ts = append(ts, k)
	}
	sort.Float64s(ts)
	out := make([][2]float64, 0, len(ts))
	for _, k := range ts {
		out = append(out, [2]float64{k, points[k]})
	}
	return out
}

func (s *HomeService) suppressHandledJobFailures(ctx context.Context, items []HomeAttentionItem, clusterID uint) []HomeAttentionItem {
	if s.monitoring == nil {
		return items
	}
	taskIDsByCluster := make(map[uint][]uint)
	seenByCluster := make(map[uint]map[uint]struct{})
	for i := range items {
		if items[i].Kind != "job_failed" || items[i].TaskID == 0 {
			continue
		}
		scopeID := clusterID
		if scopeID == 0 {
			if parsed, err := strconv.ParseUint(strings.TrimSpace(items[i].ClusterID), 10, 64); err == nil {
				scopeID = uint(parsed)
			}
		}
		if seenByCluster[scopeID] == nil {
			seenByCluster[scopeID] = make(map[uint]struct{})
		}
		if _, ok := seenByCluster[scopeID][items[i].TaskID]; !ok {
			seenByCluster[scopeID][items[i].TaskID] = struct{}{}
			taskIDsByCluster[scopeID] = append(taskIDsByCluster[scopeID], items[i].TaskID)
		}
	}
	if len(taskIDsByCluster) == 0 {
		return items
	}
	handledByCluster := make(map[uint]map[uint]time.Time, len(taskIDsByCluster))
	for scopeID, taskIDs := range taskIDsByCluster {
		loaded := s.loadClosedJobAlertTimes(ctx, scopeID, taskIDs)
		if len(loaded) > 0 {
			handledByCluster[scopeID] = loaded
		}
	}
	if len(handledByCluster) == 0 {
		return items
	}
	kept := make([]HomeAttentionItem, 0, len(items))
	for _, item := range items {
		if item.Kind == "job_failed" {
			scopeID := clusterID
			if scopeID == 0 {
				if parsed, err := strconv.ParseUint(strings.TrimSpace(item.ClusterID), 10, 64); err == nil {
					scopeID = uint(parsed)
				}
			}
			if until, ok := handledByCluster[scopeID][item.TaskID]; ok && !item.At.After(until) {
				continue
			}
		}
		kept = append(kept, item)
	}
	return kept
}

func (s *HomeService) loadClosedJobAlertTimes(ctx context.Context, clusterID uint, taskIDs []uint) map[uint]time.Time {
	if fast, ok := s.monitoring.(closedJobAlertTimesProvider); ok {
		loaded, err := fast.GetLatestClosedJobAlertTimesByTaskIDs(ctx, clusterID, syncalert.RuleJobFailed, taskIDs)
		if err != nil {
			return nil
		}
		return loaded
	}
	filter := &monitoring.AlertInstanceFilter{
		SourceType: monitoring.AlertSourceTypeJob,
		Status:     monitoring.AlertDisplayStatusClosed,
		Unbounded:  true,
	}
	if clusterID > 0 {
		filter.ClusterID = strconv.FormatUint(uint64(clusterID), 10)
	}
	closed, err := s.monitoring.ListAlertInstances(ctx, filter)
	if err != nil || closed == nil {
		return nil
	}
	handledUntil := make(map[uint]time.Time, len(closed.Alerts))
	for _, alert := range closed.Alerts {
		if alert == nil || alert.ClosedAt == nil || alert.SourceRef == nil ||
			alert.RuleKey != syncalert.RuleJobFailed || alert.SourceRef.TaskID == 0 {
			continue
		}
		taskID := alert.SourceRef.TaskID
		if until, ok := handledUntil[taskID]; !ok || alert.ClosedAt.After(until) {
			handledUntil[taskID] = *alert.ClosedAt
		}
	}
	return handledUntil
}

// sortHomeAttention 严重在前，同级按时间倒序。
// sortHomeAttention puts critical first, then newest first.
func sortHomeAttention(items []HomeAttentionItem) {
	for i := 1; i < len(items); i++ {
		for j := i; j > 0 && homeAttentionLess(items[j], items[j-1]); j-- {
			items[j], items[j-1] = items[j-1], items[j]
		}
	}
}

func homeAttentionLess(a, b HomeAttentionItem) bool {
	if a.Severity != b.Severity {
		return a.Severity == "critical"
	}
	pa, pb := environmentPriority(a.ClusterEnvironment), environmentPriority(b.ClusterEnvironment)
	if pa != pb {
		return pa < pb
	}
	return a.At.After(b.At)
}

// HomeHandler 处理首页汇总接口。
// HomeHandler serves the home summary endpoint.
type HomeHandler struct {
	service *HomeService
}

// NewHomeHandler 创建首页汇总处理器。
// NewHomeHandler creates the home summary handler.
func NewHomeHandler(service *HomeService) *HomeHandler {
	return &HomeHandler{service: service}
}

// GetHomeSummary 返回首页指标卡与「需要处理」条的数据。
// GetHomeSummary returns data for the home KPI cards and the "needs attention" strip.
// @Summary 首页汇总（作业 / 集群 / 告警 / 需要处理）
// @Tags Dashboard
// @Produce json
// @Param cluster_id query int false "集群 ID，空表示全部集群"
// @Success 200 {object} DashboardDataResponse{data=HomeSummary}
// @Failure 400 {object} DashboardDataResponse
// @Router /api/v1/dashboard/home/summary [get]
func (h *HomeHandler) GetHomeSummary(c *gin.Context) {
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
	actor := executionapp.Actor{}
	if user := auth.GetUserFromContext(c); user != nil {
		actor = executionapp.Actor{UserID: uint64(user.ID), IsAdmin: user.IsAdmin}
	}
	c.JSON(http.StatusOK, DashboardDataResponse{Data: h.service.GetHomeSummaryForEnvironment(c.Request.Context(), actor, clusterID, envFilter)})
}
