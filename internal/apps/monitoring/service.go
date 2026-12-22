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

package monitoring

import (
	"context"
	"fmt"
	"log"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/prometheus/common/model"
	"golang.org/x/sync/singleflight"
	authorizationv1 "k8s.io/api/authorization/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/apps/monitor"
	"github.com/LeonYoah/stx/internal/config"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/embedts"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/LeonYoah/stx/internal/pkg/selfmetrics"
	"github.com/LeonYoah/stx/internal/pkg/timex"
)

const (
	defaultNodeHealthEvaluationInterval = 5 * time.Second
	minNodeRuntimeOfflineGraceWindow    = 20 * time.Second

	metricsTargetScopeNode          = "node"
	metricsTargetScopePod           = "pod"
	metricsTargetScopeMasterService = "master_service"
)

type Service struct {
	k8sManager     *k8s.ClientManager
	clusterService *cluster.Service
	monitorService *monitor.Service
	repo           *Repository
	channelHealth  notificationChannelHealth

	nodeHealthEvaluatorStartedAt time.Time
	nodeHealthStartupSuppression time.Duration

	availabilityEvaluator *availabilityEvaluator

	syncTaskNames SyncTaskNameResolver

	syncAlertEpisodeMu     sync.Mutex
	syncAlertPolicyVersion uint64

	metricEvaluator atomic.Pointer[MetricEvaluator]

	clustersHealthMu    sync.Mutex
	clustersHealthCache map[uint]*ClusterHealthData
	clustersHealthUntil map[uint]time.Time

	clusterRuleCacheMu         sync.Mutex
	clusterRuleCache           map[string]*clusterRuleCacheEntry
	clusterRuleLayersCache     *clusterRuleLayers
	clusterRuleLayersExpiresAt time.Time

	platformHosts platformHostLister

	selfMetrics atomic.Pointer[selfmetrics.Metrics]

	platformSnapshotCacheMu    sync.Mutex
	platformSnapshotCache      *PlatformSnapshot
	platformSnapshotCacheUntil time.Time
	platformSnapshotGroup      singleflight.Group
}

func (s *Service) SetSelfMetrics(m *selfmetrics.Metrics) {
	if s == nil {
		return
	}
	if m == nil {
		s.selfMetrics.Store(nil)
		return
	}
	s.selfMetrics.Store(m)
}

func (s *Service) selfMetricsOrNil() *selfmetrics.Metrics {
	if s == nil {
		return nil
	}
	return s.selfMetrics.Load()
}

func (s *Service) observeAlertDispatchQueueLen(n int) {
	if m := s.selfMetricsOrNil(); m != nil {
		m.SetAlertDispatchQueueLen(n)
	}
}

func (s *Service) observeAlertDispatchDropped() {
	if m := s.selfMetricsOrNil(); m != nil {
		m.RecordAlertDispatchDropped()
	}
}

func (s *Service) observeAlertDelivery(channelType, result string) {
	if m := s.selfMetricsOrNil(); m != nil {
		m.RecordAlertDelivery(channelType, result)
	}
}

func (s *Service) GetLatestClosedJobAlertTimesByTaskIDs(ctx context.Context, clusterID uint, ruleKey string, taskIDs []uint) (map[uint]time.Time, error) {
	if s == nil || s.repo == nil {
		return map[uint]time.Time{}, nil
	}
	return s.repo.GetLatestClosedJobAlertTimesByTaskIDs(ctx, clusterID, ruleKey, taskIDs)
}

func NewService(clusterService *cluster.Service, monitorService *monitor.Service, repo *Repository) *Service {
	service := &Service{
		clusterService:               clusterService,
		monitorService:               monitorService,
		repo:                         repo,
		nodeHealthStartupSuppression: defaultNodeHealthStartupSuppressionWindow(),
		availabilityEvaluator:        newAvailabilityEvaluator(),
		clustersHealthCache:          make(map[uint]*ClusterHealthData),
		clustersHealthUntil:          make(map[uint]time.Time),
	}
	service.ensureClusterRuleCache()
	return service
}

func mergeClusterHealthWithAlerts(baseHealth string, activeAlerts, criticalAlerts int64) string {
	healthStatus := strings.ToLower(strings.TrimSpace(baseHealth))
	switch {
	case criticalAlerts > 0:
		return "unhealthy"
	case activeAlerts > 0 && healthStatus != "unhealthy":
		return "degraded"
	case healthStatus == "":
		return "unknown"
	default:
		return healthStatus
	}
}

func overviewHealthPriority(healthStatus string) int {
	switch strings.ToLower(strings.TrimSpace(healthStatus)) {
	case "unhealthy":
		return 0
	case "degraded":
		return 1
	case "unknown":
		return 2
	default:
		return 3
	}
}

func (s *Service) collectOverviewActiveAlertStats(ctx context.Context, clusters []*cluster.Cluster, now time.Time) map[string]*RemoteAlertClusterStat {
	if s.repo == nil {
		return nil
	}
	clusterIDs := make([]string, 0, len(clusters))
	for _, c := range clusters {
		if c == nil {
			continue
		}
		clusterIDs = append(clusterIDs, strconv.FormatUint(uint64(c.ID), 10))
	}
	statsMap := make(map[string]*RemoteAlertClusterStat)
	remoteStats, statsErr := s.activeRemoteAlertStats(ctx, clusterIDs, now)
	if statsErr != nil {
		logger.WarnF(ctx, "monitoring overview remote alert stats failed, still merging local/sync alerts: %v", statsErr)
	} else {
		statsMap = remoteStats
	}
	if err := s.mergeFiringAlertInstanceStats(ctx, statsMap, now, 0); err != nil {
		logger.WarnF(ctx, "monitoring overview merge of local/sync alerts failed, keeping remote counts: %v", err)
	}
	return statsMap
}

func isRuntimeMonitoringCluster(c *cluster.Cluster) bool {
	if c == nil {
		return false
	}
	caps := c.Capabilities()
	return caps.CountsAsRuntimeCluster && caps.HasPersistentNodes
}

func filterRuntimeMonitoringClusters(clusters []*cluster.Cluster) []*cluster.Cluster {
	filtered := make([]*cluster.Cluster, 0, len(clusters))
	for _, c := range clusters {
		if isRuntimeMonitoringCluster(c) {
			filtered = append(filtered, c)
		}
	}
	return filtered
}

func (s *Service) GetOverview(ctx context.Context) (*OverviewData, error) {
	now := timex.Now()
	since24h := now.Add(-24 * time.Hour)
	since1h := now.Add(-1 * time.Hour)

	rawClusters, _, err := s.clusterService.List(ctx, &cluster.ClusterFilter{Page: 1, PageSize: 1000})
	if err != nil {
		return nil, err
	}
	clusters := filterRuntimeMonitoringClusters(rawClusters)

	alertStatsMap := s.collectOverviewActiveAlertStats(ctx, clusters, now)

	result := &OverviewData{
		GeneratedAt: now,
		Stats: &OverviewStats{
			TotalClusters: len(clusters),
		},
		EventStats24h: &EventStats{},
		Clusters:      make([]*ClusterMonitoringSummary, 0, len(clusters)),
	}

	for _, c := range clusters {
		if c == nil {
			continue
		}
		status, err := s.clusterService.GetStatus(ctx, c.ID)
		if err != nil {
			continue
		}

		eventStats24h, err := s.monitorService.GetEventStats(ctx, c.ID, &since24h)
		if err != nil {
			eventStats24h = map[monitor.ProcessEventType]int64{}
		}
		eventStats1h, err := s.monitorService.GetEventStats(ctx, c.ID, &since1h)
		if err != nil {
			eventStats1h = map[monitor.ProcessEventType]int64{}
		}

		e24 := toEventStats(eventStats24h)
		e1 := toEventStats(eventStats1h)

		var lastEventAt *time.Time
		recentEvents, err := s.monitorService.ListClusterEvents(ctx, c.ID, 1)
		if err == nil && len(recentEvents) > 0 {
			t := recentEvents[0].CreatedAt
			lastEventAt = &t
		}

		activeAlerts := e1.CriticalCount()
		var criticalAlerts int64
		if alertStatsMap != nil {
			idKey := strconv.FormatUint(uint64(c.ID), 10)
			if stat := alertStatsMap[idKey]; stat != nil {
				activeAlerts = stat.ActiveCount
				criticalAlerts = stat.CriticalCount
			} else {
				activeAlerts = 0
			}
		}
		healthStatus := mergeClusterHealthWithAlerts(string(status.HealthStatus), activeAlerts, criticalAlerts)

		summary := &ClusterMonitoringSummary{
			ClusterID:              c.ID,
			ClusterName:            c.Name,
			Status:                 string(status.Status),
			HealthStatus:           healthStatus,
			TotalNodes:             status.TotalNodes,
			OnlineNodes:            status.OnlineNodes,
			OfflineNodes:           status.OfflineNodes,
			CrashedEvents24h:       e24.Crashed,
			RestartFailedEvents24h: e24.RestartFailed + e24.RestartLimitReached,
			ActiveAlerts1h:         activeAlerts,
			LastEventAt:            lastEventAt,
		}
		result.Clusters = append(result.Clusters, summary)

		result.Stats.TotalNodes += status.TotalNodes
		result.Stats.OnlineNodes += status.OnlineNodes
		result.Stats.OfflineNodes += status.OfflineNodes

		switch healthStatus {
		case "healthy":
			result.Stats.HealthyClusters++
		case "degraded":
			result.Stats.DegradedClusters++
		case "unhealthy":
			result.Stats.UnhealthyClusters++
		default:
			result.Stats.UnknownClusters++
		}

		result.Stats.CrashedEvents24h += e24.Crashed
		result.Stats.RestartFailed24h += e24.RestartFailed + e24.RestartLimitReached
		result.Stats.ActiveAlerts1h += activeAlerts

		mergeEventStats(result.EventStats24h, e24)
	}

	sort.Slice(result.Clusters, func(i, j int) bool {
		left := result.Clusters[i]
		right := result.Clusters[j]

		leftPrio := overviewHealthPriority(left.HealthStatus)
		rightPrio := overviewHealthPriority(right.HealthStatus)
		if leftPrio != rightPrio {
			return leftPrio < rightPrio
		}
		if left.ActiveAlerts1h != right.ActiveAlerts1h {
			return left.ActiveAlerts1h > right.ActiveAlerts1h
		}
		if left.LastEventAt == nil {
			return false
		}
		if right.LastEventAt == nil {
			return true
		}
		return left.LastEventAt.After(*right.LastEventAt)
	})

	return result, nil
}

func (s *Service) GetClusterOverview(ctx context.Context, clusterID uint) (*ClusterOverviewData, error) {
	now := timex.Now()
	since24h := now.Add(-24 * time.Hour)
	since1h := now.Add(-1 * time.Hour)

	status, err := s.clusterService.GetStatus(ctx, clusterID)
	if err != nil {
		return nil, err
	}

	config, err := s.monitorService.GetOrCreateConfig(ctx, clusterID)
	if err != nil {
		return nil, err
	}

	eventStats24hRaw, err := s.monitorService.GetEventStats(ctx, clusterID, &since24h)
	if err != nil {
		return nil, err
	}
	eventStats1hRaw, err := s.monitorService.GetEventStats(ctx, clusterID, &since1h)
	if err != nil {
		return nil, err
	}

	e24 := toEventStats(eventStats24hRaw)
	e1 := toEventStats(eventStats1hRaw)
	activeAlertCount, criticalAlertCount, err := s.countFiringAlertBreakdownForCluster(ctx, clusterID)
	if err != nil {
		return nil, err
	}
	mergedHealth := mergeClusterHealthWithAlerts(string(status.HealthStatus), activeAlertCount, criticalAlertCount)

	events, _, err := s.monitorService.ListEvents(ctx, &monitor.ProcessEventFilter{
		ClusterID: clusterID,
		Page:      1,
		PageSize:  50,
	})
	if err != nil {
		return nil, err
	}

	nodes := make([]*NodeSnapshot, 0, len(status.Nodes))
	for _, node := range status.Nodes {
		nodes = append(nodes, &NodeSnapshot{
			NodeID:     node.NodeID,
			HostID:     node.HostID,
			HostName:   node.HostName,
			HostIP:     node.HostIP,
			Role:       string(node.Role),
			Status:     string(node.Status),
			IsOnline:   node.IsOnline,
			ProcessPID: node.ProcessPID,
		})
	}

	return &ClusterOverviewData{
		GeneratedAt: now,
		Cluster: &ClusterBaseInfo{
			ClusterID:    status.ClusterID,
			ClusterName:  status.ClusterName,
			Status:       string(status.Status),
			HealthStatus: mergedHealth,
		},
		Stats: &ClusterDetailStats{
			TotalNodes:             status.TotalNodes,
			OnlineNodes:            status.OnlineNodes,
			OfflineNodes:           status.OfflineNodes,
			CrashedEvents24h:       e24.Crashed,
			RestartFailedEvents24h: e24.RestartFailed + e24.RestartLimitReached,
			ActiveAlerts1h:         activeAlertCount,
		},
		EventStats24h: e24,
		EventStats1h:  e1,
		MonitorConfig: config,
		Nodes:         nodes,
		RecentEvents:  events,
	}, nil
}

func (s *Service) countFiringAlertsForCluster(ctx context.Context, clusterID uint) (int64, error) {
	active, _, err := s.countFiringAlertBreakdownForCluster(ctx, clusterID)
	return active, err
}

func (s *Service) countFiringAlertBreakdownForCluster(ctx context.Context, clusterID uint) (int64, int64, error) {
	alerts, err := s.ListAlertInstances(ctx, &AlertInstanceFilter{
		ClusterID: strconv.FormatUint(uint64(clusterID), 10),
		Status:    AlertDisplayStatusFiring,
		Unbounded: true,
	})
	if err != nil {
		return 0, 0, err
	}
	if alerts == nil {
		return 0, 0, nil
	}
	var active int64
	var critical int64
	if alerts.Stats != nil {
		active = alerts.Stats.Firing
	}
	for _, item := range alerts.Alerts {
		if item == nil || item.Status != AlertDisplayStatusFiring {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(string(item.Severity)), string(AlertSeverityCritical)) {
			critical++
		}
	}
	return active, critical, nil
}

func (s *Service) GetIntegrationStatus(ctx context.Context) (*IntegrationStatusData, error) {
	obsCfg := config.Config.Observability

	if !obsCfg.Enabled {
		return &IntegrationStatusData{
			GeneratedAt: timex.Now(),
			Components: []*IntegrationComponentStatus{
				disabledIntegrationComponent("embedded_tsdb"),
				disabledIntegrationComponent("seatunnel_metrics"),
			},
		}, nil
	}

	return &IntegrationStatusData{
		GeneratedAt: timex.Now(),
		Components: []*IntegrationComponentStatus{
			s.embeddedTSDBComponent(obsCfg),
			s.seatunnelMetricsComponent(ctx, obsCfg),
		},
	}, nil
}

func disabledIntegrationComponent(name string) *IntegrationComponentStatus {
	return &IntegrationComponentStatus{
		Name:    name,
		Healthy: false,
		Error:   "disabled by config: observability.enabled=false",
	}
}

func (s *Service) embeddedTSDBComponent(obsCfg config.ObservabilityConfig) *IntegrationComponentStatus {
	retention := strings.TrimSpace(obsCfg.Storage.Retention)
	if retention == "" {
		retention = "unlimited"
	} else if d, err := model.ParseDuration(retention); err == nil && d <= 0 {
		retention = "unlimited"
	}
	maxSize := strconv.FormatInt(obsCfg.Storage.MaxSize, 10)
	maxSizeSource := embedts.MaxBytesSourceConfig
	if !obsCfg.Storage.MaxSizeSet {
		maxSizeSource = "auto"
	}
	if opts, ok := embedts.CurrentOptions(); ok {
		if opts.RetentionDuration > 0 {
			retention = model.Duration(opts.RetentionDuration).String()
		} else {
			retention = "unlimited"
		}
		maxSize = strconv.FormatInt(opts.MaxBytes, 10)
		if opts.MaxBytesSource != "" {
			maxSizeSource = opts.MaxBytesSource
		}
	}
	component := &IntegrationComponentStatus{
		Name:    "embedded_tsdb",
		URL:     strings.TrimSpace(obsCfg.Storage.Dir),
		Healthy: embedts.Ready(),
		Meta: map[string]string{
			"dir":             strings.TrimSpace(obsCfg.Storage.Dir),
			"retention":       retention,
			"max_size":        maxSize,
			"max_size_source": maxSizeSource,
		},
	}
	if !component.Healthy {
		if lastErr := strings.TrimSpace(embedts.LastError()); lastErr != "" {
			component.Error = lastErr
		} else {
			component.Error = "monitoring storage is not running (open failed or not started yet)"
		}
		return component
	}
	if status, ok := embedts.GetStorageStatus(); ok {
		component.Meta["head_series"] = strconv.FormatUint(status.HeadSeries, 10)
		component.Meta["head_stale_series"] = strconv.FormatUint(status.HeadStaleSeries, 10)
		component.Meta["head_bytes"] = strconv.FormatInt(status.HeadBytes, 10)
		component.Meta["blocks_bytes"] = strconv.FormatInt(status.BlocksBytes, 10)
		component.Meta["compactions_failed"] = strconv.FormatFloat(status.CompactionsFailed, 'f', -1, 64)
		component.Meta["size_retentions"] = strconv.FormatFloat(status.SizeRetentions, 'f', -1, 64)
		if status.HasOldest {
			component.Meta["oldest_sample_ms"] = strconv.FormatInt(status.OldestSampleMs, 10)
		}
	}
	component.Meta["max_samples"] = strconv.FormatInt(obsCfg.MaxSamples, 10)
	component.Meta["sample_limit"] = strconv.FormatInt(obsCfg.SampleLimit, 10)
	return component
}

func (s *Service) seatunnelMetricsComponent(ctx context.Context, obsCfg config.ObservabilityConfig) *IntegrationComponentStatus {
	component := &IntegrationComponentStatus{
		Name: "seatunnel_metrics",
		URL:  ensureLeadingSlash(obsCfg.SeatunnelMetric.Path),
	}

	statesByURL := make(map[string]embedts.TargetState)
	for _, state := range embedts.TargetStates() {
		statesByURL[state.URL] = state
	}

	targets, err := s.collectManagedMetricsTargets(ctx)
	if err != nil {
		component.Error = err.Error()
		return component
	}

	total := len(targets)
	up, down, pending := 0, 0, 0
	firstErr := ""
	targetStatuses := make([]*IntegrationTargetStatus, 0, len(targets))
	masterOnlyClusters := map[uint]struct{}{}
	for _, target := range targets {
		if target == nil {
			continue
		}
		redactedURL := redactEndpointURL(target.ProbeURL)
		item := &IntegrationTargetStatus{
			ClusterID:   target.ClusterID,
			ClusterName: target.ClusterName,
			Target:      target.Target,
			URL:         redactedURL,
			Scope:       target.Scope,
		}
		if target.Scope == metricsTargetScopeMasterService && target.ClusterID > 0 {
			masterOnlyClusters[target.ClusterID] = struct{}{}
		}
		state, seen := statesByURL[target.ProbeURL]
		switch {
		case seen && state.Healthy:
			up++
			item.State = "up"
			item.Healthy = true
			item.StatusCode = state.StatusCode
			if !state.LastScrapeAt.IsZero() {
				ts := state.LastScrapeAt.UTC()
				item.LastScrapeAt = &ts
			}
			if component.URL == "" || component.StatusCode == 0 {
				component.URL = redactedURL
				component.StatusCode = state.StatusCode
			}
		case seen:
			down++
			item.State = "down"
			item.Healthy = false
			item.StatusCode = state.StatusCode
			item.LastError = strings.TrimSpace(state.LastError)
			if !state.LastScrapeAt.IsZero() {
				ts := state.LastScrapeAt.UTC()
				item.LastScrapeAt = &ts
			}
			if firstErr == "" {
				firstErr = item.LastError
			}
		default:
			pending++
			item.State = "pending"
		}
		targetStatuses = append(targetStatuses, item)
	}
	component.Targets = targetStatuses
	component.Meta = map[string]string{
		"total":   strconv.Itoa(total),
		"up":      strconv.Itoa(up),
		"down":    strconv.Itoa(down),
		"pending": strconv.Itoa(pending),
	}
	if firstErr != "" {
		component.Meta["last_error"] = firstErr
	}
	if len(masterOnlyClusters) > 0 {
		ids := make([]int, 0, len(masterOnlyClusters))
		for id := range masterOnlyClusters {
			ids = append(ids, int(id))
		}
		sort.Ints(ids)
		parts := make([]string, 0, len(ids))
		for _, id := range ids {
			parts = append(parts, strconv.Itoa(id))
		}
		component.Meta["k8s_master_service_clusters"] = strings.Join(parts, ",")
	}

	switch {
	case total == 0:
		component.Error = "no managed cluster node exposes api_port for metrics probing"
	case up == 0 && pending > 0:
		component.Error = fmt.Sprintf("waiting for first scrape round on %d/%d targets", pending, total)
	case up == 0:
		component.Error = fmt.Sprintf("metrics endpoint unreachable or metrics disabled on %d/%d targets", total, total)
		if firstErr != "" {
			component.Error += ": " + firstErr
		}
	case up < total:
		component.Healthy = true
		component.Error = fmt.Sprintf("partial healthy: %d/%d targets expose metrics", up, total)
	default:
		component.Healthy = true
	}
	return component
}

type managedMetricsTarget struct {
	ClusterID   uint
	ClusterName string
	Env         string
	Target      string
	ProbeURL    string
	Scope       string
	Transport   http.RoundTripper
}

func (s *Service) collectManagedMetricsTargets(ctx context.Context) ([]*managedMetricsTarget, error) {
	clusters, _, err := s.clusterService.List(ctx, &cluster.ClusterFilter{Page: 1, PageSize: 1000})
	if err != nil {
		return nil, err
	}

	metricsPath := ensureLeadingSlash(config.Config.Observability.SeatunnelMetric.Path)
	results := make([]*managedMetricsTarget, 0, 16)
	seen := make(map[string]struct{})

	for _, c := range clusters {
		if c == nil {
			continue
		}
		caps := c.Capabilities()
		if !caps.SupportsRuntimeMetricsScrape {
			continue
		}
		if caps.IsKubernetes {
			results = append(results, s.collectK8sMetricsTargets(ctx, c, metricsPath)...)
			continue
		}
		nodes, err := s.clusterService.GetNodes(ctx, c.ID)
		if err != nil {
			continue
		}
		for _, node := range nodes {
			if node == nil || !node.IsOnline {
				continue
			}
			endpoint := c.StandaloneMetricsEndpoint(node)
			if endpoint.Port <= 0 || endpoint.Port > 65535 {
				continue
			}
			instance := availabilityNodeInstance(node)
			if instance == "" {
				continue
			}
			if _, ok := seen[instance]; ok {
				continue
			}
			seen[instance] = struct{}{}
			address := net.JoinHostPort(strings.TrimSpace(node.HostIP), strconv.Itoa(endpoint.Port))

			results = append(results, &managedMetricsTarget{
				ClusterID:   c.ID,
				ClusterName: strings.TrimSpace(c.Name),
				Env:         resolveClusterEnvLabel(c),
				Target:      instance,
				ProbeURL:    "http://" + address + endpoint.Path,
				Scope:       metricsTargetScopeNode,
			})
		}
	}

	sort.Slice(results, func(i, j int) bool {
		if results[i].ClusterID != results[j].ClusterID {
			return results[i].ClusterID < results[j].ClusterID
		}
		return results[i].Target < results[j].Target
	})
	return results, nil
}

func (s *Service) StartMetricEvaluator(ctx context.Context) error {
	if s == nil || s.repo == nil {
		return nil
	}
	if s.metricEvaluator.Load() != nil {
		return nil
	}
	if !config.Config.Observability.Enabled || !embedts.Ready() {
		return nil
	}
	evaluator, err := NewMetricEvaluator(s, MetricEvaluatorOptions{Interval: metricEvalIntervalFromConfig()})
	if err != nil {
		return err
	}
	if err := evaluator.Start(ctx); err != nil {
		return err
	}
	if !s.metricEvaluator.CompareAndSwap(nil, evaluator) {
		evaluator.Stop()
		return nil
	}
	logger.InfoF(ctx, "embedded alert evaluator started: eval_interval=%s", evaluator.opts.Interval)
	return nil
}

func (s *Service) StopMetricEvaluator() {
	if s == nil {
		return
	}
	if evaluator := s.metricEvaluator.Swap(nil); evaluator != nil {
		evaluator.Stop()
	}
}

func (s *Service) requestMetricEvalReload() {
	if s == nil {
		return
	}
	if evaluator := s.metricEvaluator.Load(); evaluator != nil {
		evaluator.RequestReload()
	}
}

func ensureLeadingSlash(path string) string {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return "/metrics"
	}
	if strings.HasPrefix(trimmed, "/") {
		return trimmed
	}
	return "/" + trimmed
}

func (s *Service) ListNotificationChannels(ctx context.Context) (*NotificationChannelListData, error) {
	if s.repo == nil {
		return nil, fmt.Errorf("monitoring repository is not configured")
	}
	channels, err := s.repo.ListNotificationChannels(ctx)
	if err != nil {
		return nil, err
	}

	items := make([]*NotificationChannelDTO, 0, len(channels))
	for _, channel := range channels {
		items = append(items, toNotificationChannelDTO(channel))
	}

	return &NotificationChannelListData{
		GeneratedAt: timex.Now(),
		Total:       len(items),
		Channels:    items,
	}, nil
}

func (s *Service) CreateNotificationChannel(ctx context.Context, req *UpsertNotificationChannelRequest) (*NotificationChannelDTO, error) {
	if s.repo == nil {
		return nil, fmt.Errorf("monitoring repository is not configured")
	}
	restoredReq, err := restoreMaskedNotificationChannelFields(req, nil)
	if err != nil {
		return nil, err
	}
	channel, err := buildNotificationChannelFromUpsertRequest(restoredReq)
	if err != nil {
		return nil, newInvalidNotificationChannelError("%s", err.Error())
	}

	if err := encryptNotificationChannelForStorage(channel); err != nil {
		return nil, err
	}
	if err := s.repo.CreateNotificationChannel(ctx, channel); err != nil {
		return nil, err
	}
	return toNotificationChannelDTO(channel), nil
}

func (s *Service) UpdateNotificationChannel(ctx context.Context, id uint, req *UpsertNotificationChannelRequest) (*NotificationChannelDTO, error) {
	if s.repo == nil {
		return nil, fmt.Errorf("monitoring repository is not configured")
	}
	if id == 0 {
		return nil, fmt.Errorf("invalid channel id")
	}

	channel, err := s.repo.GetNotificationChannelByID(ctx, id)
	if err != nil {
		return nil, err
	}

	restoredReq, err := restoreMaskedNotificationChannelFields(req, channel)
	if err != nil {
		return nil, err
	}
	nextChannel, err := buildNotificationChannelFromUpsertRequest(restoredReq)
	if err != nil {
		return nil, newInvalidNotificationChannelError("%s", err.Error())
	}
	channel.Name = nextChannel.Name
	channel.Type = nextChannel.Type
	channel.Enabled = nextChannel.Enabled
	channel.Description = nextChannel.Description
	channel.ConfigJSON = nextChannel.ConfigJSON
	channel.Endpoint = nextChannel.Endpoint
	channel.Secret = nextChannel.Secret

	if err := encryptNotificationChannelForStorage(channel); err != nil {
		return nil, err
	}
	if err := s.repo.SaveNotificationChannel(ctx, channel); err != nil {
		return nil, err
	}
	s.channelHealth.recordChanged(channel.ID)
	return toNotificationChannelDTO(channel), nil
}

func (s *Service) DeleteNotificationChannel(ctx context.Context, id uint) error {
	if s.repo == nil {
		return fmt.Errorf("monitoring repository is not configured")
	}
	if id == 0 {
		return fmt.Errorf("invalid channel id")
	}
	return s.repo.DeleteNotificationChannel(ctx, id)
}

func (s *Service) StartNodeHealthEvaluator(ctx context.Context) {
	if s == nil || s.clusterService == nil || s.monitorService == nil {
		return
	}
	s.nodeHealthEvaluatorStartedAt = timeNowUTC()
	if s.nodeHealthStartupSuppression <= 0 {
		s.nodeHealthStartupSuppression = defaultNodeHealthStartupSuppressionWindow()
	}

	go func() {
		ticker := time.NewTicker(metricEvalIntervalFromConfig())
		defer ticker.Stop()

		for {
			if err := s.EvaluateAvailabilityAlerts(ctx); err != nil {
				log.Printf("[Monitoring] evaluate availability alerts failed: %v", err)
			}

			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

func defaultNodeHealthStartupSuppressionWindow() time.Duration {
	window := time.Duration(config.Config.GRPC.HeartbeatTimeout) * time.Second
	if window <= 0 {
		window = 30 * time.Second
	}
	return window
}

func shouldSkipNodeOfflineEvaluation(node *cluster.NodeInfo) bool {
	if node == nil {
		return true
	}
	switch node.Status {
	case cluster.NodeStatusPending, cluster.NodeStatusInstalling:
		return true
	default:
		return false
	}
}

func monitoringProcessNameForRole(role string) string {
	processName := "seatunnel"
	switch strings.TrimSpace(role) {
	case "", "hybrid", "master/worker":
		return processName
	default:
		return processName + "-" + strings.TrimSpace(role)
	}
}

func toEventStats(m map[monitor.ProcessEventType]int64) *EventStats {
	if m == nil {
		m = map[monitor.ProcessEventType]int64{}
	}
	return &EventStats{
		Started:             m[monitor.EventTypeStarted],
		Stopped:             m[monitor.EventTypeStopped],
		Crashed:             m[monitor.EventTypeCrashed],
		Restarted:           m[monitor.EventTypeRestarted],
		RestartFailed:       m[monitor.EventTypeRestartFailed],
		RestartLimitReached: m[monitor.EventTypeRestartLimitReached],
		NodeOffline:         m[monitor.EventTypeNodeOffline],
		NodeRecovered:       m[monitor.EventTypeNodeRecovered],
	}
}

func mergeEventStats(dst, src *EventStats) {
	if dst == nil || src == nil {
		return
	}
	dst.Started += src.Started
	dst.Stopped += src.Stopped
	dst.Crashed += src.Crashed
	dst.Restarted += src.Restarted
	dst.RestartFailed += src.RestartFailed
	dst.RestartLimitReached += src.RestartLimitReached
	dst.NodeOffline += src.NodeOffline
	dst.NodeRecovered += src.NodeRecovered
}

func alertableProcessEventTypes() []monitor.ProcessEventType {
	return []monitor.ProcessEventType{
		monitor.EventTypeCrashed,
		monitor.EventTypeRestartFailed,
		monitor.EventTypeRestartLimitReached,
		monitor.EventTypeClusterRestartRequested,
		monitor.EventTypeNodeRestartRequested,
		monitor.EventTypeNodeStopRequested,
		monitor.EventTypeNodeOffline,
		monitor.EventTypeAgentOffline,
		monitor.EventTypeMasterUnavailable,
		monitor.EventTypeWorkerInsufficient,
	}
}

func isAlertableEventType(eventType monitor.ProcessEventType) bool {
	for _, candidate := range alertableProcessEventTypes() {
		if candidate == eventType {
			return true
		}
	}
	return false
}

func eventTypeToRuleKey(eventType monitor.ProcessEventType) string {
	switch eventType {
	case monitor.EventTypeCrashed:
		return AlertRuleKeyProcessCrashed
	case monitor.EventTypeRestartFailed:
		return AlertRuleKeyProcessRestartFailed
	case monitor.EventTypeRestartLimitReached:
		return AlertRuleKeyProcessRestartLimitReached
	case monitor.EventTypeClusterRestartRequested:
		return AlertRuleKeyClusterRestartRequested
	case monitor.EventTypeNodeRestartRequested:
		return AlertRuleKeyClusterRestartRequested
	case monitor.EventTypeNodeStopRequested:
		return AlertRuleKeyNodeStopRequested
	case monitor.EventTypeNodeOffline:
		return AlertRuleKeyNodeOffline
	case monitor.EventTypeAgentOffline:
		return clusterRuleKeyAgentOffline
	case monitor.EventTypeMasterUnavailable:
		return clusterRuleKeyMasterUnavailable
	case monitor.EventTypeWorkerInsufficient:
		return clusterRuleKeyWorkerInsufficient
	default:
		return ""
	}
}

func toNotificationChannelDTO(channel *NotificationChannel) *NotificationChannelDTO {
	if channel == nil {
		return nil
	}
	config := unmarshalNotificationChannelConfig(channel.Type, channel.ConfigJSON)
	endpoint := deriveNotificationChannelEndpoint(channel.Type, channel.Endpoint, config)
	if channel.Type != NotificationChannelTypeEmail {
		endpoint = redactEndpointURL(endpoint)
	}
	if config != nil && config.Email != nil {
		email := *config.Email
		email.Password = maskNotificationSecret(email.Password)
		config.Email = &email
	}
	return &NotificationChannelDTO{
		ID:          channel.ID,
		Name:        channel.Name,
		Type:        channel.Type,
		Enabled:     channel.Enabled,
		Endpoint:    endpoint,
		Secret:      maskNotificationSecret(channel.Secret),
		Config:      config,
		Description: channel.Description,
		CreatedAt:   channel.CreatedAt,
		UpdatedAt:   channel.UpdatedAt,
	}
}

func resolveClusterEnvLabel(c *cluster.Cluster) string {
	if c == nil || c.Config == nil {
		return "unknown"
	}
	for _, key := range []string{"env", "environment"} {
		if raw, ok := c.Config[key]; ok && raw != nil {
			value := strings.TrimSpace(fmt.Sprintf("%v", raw))
			if value != "" {
				return value
			}
		}
	}
	return "unknown"
}

func isDuplicateKeyError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "duplicate") || strings.Contains(msg, "unique constraint")
}

func (s *Service) SetK8sClientManager(mgr *k8s.ClientManager) {
	s.k8sManager = mgr
}

func (s *Service) collectK8sMetricsTargets(ctx context.Context, c *cluster.Cluster, metricsPath string) []*managedMetricsTarget {
	out := []*managedMetricsTarget{}
	if s.k8sManager == nil || c == nil {
		return out
	}
	caps := c.Capabilities()
	if !caps.IsKubernetes || !caps.SupportsRuntimeMetricsScrape {
		return out
	}
	cfg := c.K8sSessionConfig()
	if cfg == nil {
		return out
	}
	transport := k8s.NewTransport(s.k8sManager, cfg.HostID, cfg.Namespace, cfg.AccessMode, cfg.ExternalBaseURL)
	rt, err := transport.RoundTripper(ctx)
	if err != nil {
		return out
	}
	path := strings.TrimSpace(cfg.MetricsPath)
	if path == "" {
		path = metricsPath
	}
	externalMode := cfg.AccessMode == k8s.AccessModeExternal
	masterServiceFallback := func() {
		base, baseErr := k8s.ResolveMasterBaseURL(ctx, s.k8sManager, cfg, c.EffectiveClusterCode())
		if baseErr != nil {
			logger.WarnF(ctx, "k8s metrics targets: master service fallback resolution failed for cluster %d: %v", c.ID, baseErr)
			return
		}
		out = append(out, &managedMetricsTarget{
			ClusterID:   c.ID,
			ClusterName: strings.TrimSpace(c.Name),
			Env:         resolveClusterEnvLabel(c),
			Target:      c.EffectiveClusterCode(),
			ProbeURL:    strings.TrimRight(base, "/") + ensureLeadingSlash(path),
			Scope:       metricsTargetScopeMasterService,
			Transport:   rt,
		})
	}
	if externalMode {
		allowed, permErr := canProxyK8sPods(ctx, s.k8sManager, cfg.HostID, cfg.Namespace)
		if permErr != nil {
			logger.WarnF(ctx, "k8s metrics targets: pod proxy permission check failed for cluster %d, skipping scrape cycle: %v", c.ID, permErr)
			return out
		}
		if !allowed {
			masterServiceFallback()
			return out
		}
	}
	ops := k8s.NewSessionManager(s.k8sManager)
	pods, err := ops.SessionPods(ctx, cfg, c.EffectiveClusterCode())
	if err != nil {
		logger.WarnF(ctx, "k8s metrics targets: list pods failed for cluster %d: %v", c.ID, err)
		if externalMode && apierrors.IsForbidden(err) {
			masterServiceFallback()
		}
		return out
	}
	seenPod := make(map[string]struct{}, len(pods))
	for _, pod := range pods {
		if pod == nil {
			continue
		}
		podName := strings.TrimSpace(pod.Name)
		podIP := strings.TrimSpace(pod.PodIP)
		if podName == "" {
			continue
		}
		if !externalMode && podIP == "" {
			continue
		}
		if _, dup := seenPod[podName]; dup {
			continue
		}
		podRole := normalizeK8sPodRole(pod, cfg)
		podPort := cfg.EffectiveMetricsPortForRole(podRole)
		base, podRT, err := transport.PodEndpoint(ctx, podName, podIP, podPort)
		if err != nil {
			logger.WarnF(ctx, "k8s metrics targets: pod endpoint resolution failed for %s in cluster %d: %v", podName, c.ID, err)
			continue
		}
		if podRT == nil {
			podRT = rt
		}
		seenPod[podName] = struct{}{}
		out = append(out, &managedMetricsTarget{
			ClusterID:   c.ID,
			ClusterName: strings.TrimSpace(c.Name),
			Env:         resolveClusterEnvLabel(c),
			Target:      podName,
			ProbeURL:    strings.TrimRight(base, "/") + ensureLeadingSlash(path),
			Scope:       metricsTargetScopePod,
			Transport:   podRT,
		})
	}
	return out
}

type k8sPodProxyPermEntry struct {
	allowed   bool
	expiresAt time.Time
}

var (
	k8sPodProxyPermMu    sync.Mutex
	k8sPodProxyPermCache = map[string]k8sPodProxyPermEntry{}
)

func canProxyK8sPods(ctx context.Context, mgr *k8s.ClientManager, hostID uint, namespace string) (bool, error) {
	if mgr == nil || hostID == 0 {
		return false, nil
	}
	ns := strings.TrimSpace(namespace)
	if ns == "" {
		ns = "default"
	}
	key := fmt.Sprintf("%d:%s", hostID, ns)
	now := time.Now()
	k8sPodProxyPermMu.Lock()
	if entry, ok := k8sPodProxyPermCache[key]; ok && now.Before(entry.expiresAt) {
		k8sPodProxyPermMu.Unlock()
		return entry.allowed, nil
	}
	k8sPodProxyPermMu.Unlock()

	clientset, err := mgr.Clientset(ctx, hostID)
	if err != nil {
		return false, err
	}
	ssarCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	resp, err := clientset.AuthorizationV1().SelfSubjectAccessReviews().Create(ssarCtx, &authorizationv1.SelfSubjectAccessReview{
		Spec: authorizationv1.SelfSubjectAccessReviewSpec{
			ResourceAttributes: &authorizationv1.ResourceAttributes{
				Namespace:   ns,
				Verb:        "get",
				Resource:    "pods",
				Subresource: "proxy",
			},
		},
	}, metav1.CreateOptions{})
	if err != nil {
		if apierrors.IsForbidden(err) || apierrors.IsMethodNotSupported(err) || apierrors.IsNotFound(err) {
			k8sPodProxyPermMu.Lock()
			k8sPodProxyPermCache[key] = k8sPodProxyPermEntry{
				allowed:   false,
				expiresAt: time.Now().Add(5 * time.Minute),
			}
			k8sPodProxyPermMu.Unlock()
			return false, nil
		}
		return false, err
	}
	if resp == nil {
		return false, fmt.Errorf("k8s: empty self subject access review response")
	}
	allowed := resp.Status.Allowed
	k8sPodProxyPermMu.Lock()
	k8sPodProxyPermCache[key] = k8sPodProxyPermEntry{
		allowed:   allowed,
		expiresAt: time.Now().Add(5 * time.Minute),
	}
	k8sPodProxyPermMu.Unlock()
	return allowed, nil
}
