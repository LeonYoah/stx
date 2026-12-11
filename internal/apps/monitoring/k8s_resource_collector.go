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
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"golang.org/x/sync/errgroup"

	"github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/embedts"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
)

const (
	k8sResourceCollectInterval    = 30 * time.Second
	k8sResourceCollectConcurrency = 4
	k8sResourcePerClusterTimeout  = 15 * time.Second

	k8sResourceJobName = "seatunnel_k8s_container"

	metricK8sContainerMemoryWorkingSet = "stx_k8s_container_memory_working_set_bytes"
	metricK8sContainerMemoryLimit      = "stx_k8s_container_memory_limit_bytes"
	metricK8sContainerCPUUsage         = "stx_k8s_container_cpu_usage_cores"
	metricK8sContainerCPULimit         = "stx_k8s_container_cpu_limit_cores"
	metricK8sPVCUsed                   = "stx_k8s_pvc_used_bytes"
	metricK8sPVCCapacity               = "stx_k8s_pvc_capacity_bytes"
	metricK8sNodeCondition             = "stx_k8s_node_condition"
	metricK8sActivePods                = "stx_k8s_active_pods"
	metricK8sAppMaxPodMemoryRatio      = "stx_k8s_app_max_pod_memory_ratio"

	k8sWorkloadModeSession     = "session"
	k8sWorkloadModeApplication = "application"
)

type K8sResourceSnapshot struct {
	ClusterID   uint                          `json:"cluster_id"`
	CollectedAt time.Time                     `json:"collected_at"`
	Result      *k8s.ResourceCollectionResult `json:"result"`
	Error       string                        `json:"error,omitempty"`
}

type K8sAppJobResourceSample struct {
	TemplateClusterID uint                `json:"template_cluster_id"`
	Namespace         string              `json:"namespace"`
	ApplicationID     string              `json:"application_id"`
	JobInstanceID     uint                `json:"job_instance_id,omitempty"`
	ActivePods        int                 `json:"active_pods"`
	TotalCPUCores     float64             `json:"total_cpu_cores"`
	TotalMemoryBytes  float64             `json:"total_memory_bytes"`
	MaxPodMemoryRatio float64             `json:"max_pod_memory_ratio"`
	OOMKilled         bool                `json:"oom_killed"`
	SampledAt         time.Time           `json:"sampled_at"`
	Pods              []K8sAppJobPodUsage `json:"pods,omitempty"`
}

type K8sAppJobPodUsage struct {
	Key         string  `json:"key"`
	Role        string  `json:"role,omitempty"`
	CPUCores    float64 `json:"cpu_cores"`
	MemoryBytes float64 `json:"memory_bytes"`
}

var appJobWorkerPodSuffix = regexp.MustCompile(`-worker-(\d+)$`)

func appJobPodSeriesKey(podName, role string) string {
	if m := appJobWorkerPodSuffix.FindStringSubmatch(podName); m != nil {
		return "worker-" + m[1]
	}
	if r := strings.ToLower(strings.TrimSpace(role)); r != "" {
		return r
	}
	return podName
}

type AppJobResourceRecorder func(ctx context.Context, sample K8sAppJobResourceSample)

type K8sResourceCollector struct {
	service        *Service
	collector      *k8s.ResourceMetricsCollector
	appJobRecorder AppJobResourceRecorder

	mu        sync.RWMutex
	snapshots map[uint]*K8sResourceSnapshot

	trackers  sync.Map
	watermark embedts.WriteTsWatermark

	stopCh  chan struct{}
	stopped sync.WaitGroup
	stopMu  sync.Mutex
	running bool
}

func NewK8sResourceCollector(service *Service) *K8sResourceCollector {
	return &K8sResourceCollector{
		service:   service,
		snapshots: make(map[uint]*K8sResourceSnapshot),
	}
}

func (c *K8sResourceCollector) resourceCollector() *k8s.ResourceMetricsCollector {
	if c.collector != nil {
		return c.collector
	}
	if c.service == nil || c.service.k8sManager == nil {
		return nil
	}
	return k8s.NewResourceMetricsCollector(c.service.k8sManager)
}

func (c *K8sResourceCollector) SetResourceCollector(collector *k8s.ResourceMetricsCollector) {
	c.collector = collector
}

func (c *K8sResourceCollector) SetAppJobResourceRecorder(recorder AppJobResourceRecorder) {
	c.appJobRecorder = recorder
}

func (c *K8sResourceCollector) Start(ctx context.Context) {
	if c == nil {
		return
	}
	c.stopMu.Lock()
	if c.running {
		c.stopMu.Unlock()
		return
	}
	c.running = true
	c.stopCh = make(chan struct{})
	c.stopped.Add(1)
	c.stopMu.Unlock()
	go c.loop(ctx)
}

func (c *K8sResourceCollector) Stop() {
	if c == nil {
		return
	}
	c.stopMu.Lock()
	if !c.running {
		c.stopMu.Unlock()
		return
	}
	close(c.stopCh)
	c.running = false
	c.stopMu.Unlock()
	c.stopped.Wait()
}

func (c *K8sResourceCollector) loop(ctx context.Context) {
	defer c.stopped.Done()
	c.collectAll(ctx)
	ticker := time.NewTicker(k8sResourceCollectInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.stopCh:
			return
		case <-ticker.C:
			c.collectAll(ctx)
		}
	}
}

func (c *K8sResourceCollector) collectAll(ctx context.Context) {
	rc := c.resourceCollector()
	if rc == nil || c.service == nil || c.service.clusterService == nil {
		return
	}
	clusters, _, err := c.service.clusterService.List(ctx, &cluster.ClusterFilter{Page: 1, PageSize: 1000})
	if err != nil {
		logger.WarnF(ctx, "k8s resource collector failed to list clusters: %v", err)
		return
	}
	group, groupCtx := errgroup.WithContext(ctx)
	group.SetLimit(k8sResourceCollectConcurrency)
	for _, item := range clusters {
		if item == nil {
			continue
		}
		caps := item.Capabilities()
		if !caps.IsKubernetes {
			continue
		}
		if caps.SupportsRuntimeMetricsScrape {
			cfg := item.K8sSessionConfig()
			if cfg == nil {
				continue
			}
			clusterItem := item
			clusterCfg := cfg
			group.Go(func() error {
				clusterCtx, cancel := context.WithTimeout(groupCtx, k8sResourcePerClusterTimeout)
				defer cancel()
				c.collectOne(clusterCtx, rc, clusterItem, clusterCfg)
				return nil
			})
			continue
		}
		if item.IsApplication() {
			appCfg := item.K8sApplicationConfig()
			if appCfg == nil || appCfg.HostID == 0 {
				continue
			}
			clusterItem := item
			templateCfg := appCfg
			group.Go(func() error {
				clusterCtx, cancel := context.WithTimeout(groupCtx, k8sResourcePerClusterTimeout)
				defer cancel()
				c.collectOneApplication(clusterCtx, rc, clusterItem, templateCfg)
				return nil
			})
		}
	}
	_ = group.Wait()
}

func (c *K8sResourceCollector) collectOne(ctx context.Context, rc *k8s.ResourceMetricsCollector, item *cluster.Cluster, cfg *k8s.SessionConfig) {
	selector := strings.TrimSpace(cfg.LabelSelector)
	if selector == "" {
		selector = k8s.LabelClusterCodeKey + "=" + item.EffectiveClusterCode()
	}
	result, err := rc.Collect(ctx, cfg.HostID, cfg.Namespace, selector)
	snapshot := &K8sResourceSnapshot{ClusterID: item.ID, CollectedAt: time.Now().UTC()}
	if err != nil {
		snapshot.Error = err.Error()
		c.storeSnapshot(snapshot)
		logger.WarnF(ctx, "k8s resource collect failed for cluster %d: %v", item.ID, err)
		return
	}
	snapshot.Result = result
	c.storeSnapshot(snapshot)
	c.writeSamples(ctx, item, cfg, result)
}

func (c *K8sResourceCollector) collectOneApplication(ctx context.Context, rc *k8s.ResourceMetricsCollector, item *cluster.Cluster, appCfg *k8s.ApplicationTemplateConfig) {
	selector := k8s.AppLabelSTXTemplateID + "=" + strconv.FormatUint(uint64(item.ID), 10)
	result, err := rc.Collect(ctx, appCfg.HostID, appCfg.Namespace, selector)
	snapshot := &K8sResourceSnapshot{ClusterID: item.ID, CollectedAt: time.Now().UTC()}
	if err != nil {
		snapshot.Error = err.Error()
		c.storeSnapshot(snapshot)
		logger.WarnF(ctx, "k8s application resource collect failed for cluster %d: %v", item.ID, err)
		return
	}
	snapshot.Result = result
	c.storeSnapshot(snapshot)
	c.writeAppAggregatedSamples(ctx, item, appCfg.HostID, appCfg.Namespace, result)
	c.recordAppJobSamples(ctx, item.ID, appCfg.Namespace, result)
}

func (c *K8sResourceCollector) SnapshotOrCollectLive(ctx context.Context, clusterID uint) *K8sResourceSnapshot {
	if snapshot := c.Snapshot(clusterID); snapshot != nil {
		return snapshot
	}
	if c == nil || c.service == nil || c.service.clusterService == nil {
		return nil
	}
	rc := c.resourceCollector()
	if rc == nil {
		return nil
	}
	item, err := c.service.clusterService.Get(ctx, clusterID)
	if err != nil || item == nil || !item.IsK8sAppInstance() {
		return nil
	}
	meta := item.K8sApplicationInstanceInfo()
	if meta == nil || strings.TrimSpace(meta.ApplicationID) == "" {
		return nil
	}
	hostID := resolveK8sClusterHostID(item, meta.HostID)
	if hostID == 0 {
		return nil
	}
	selector := k8s.AppLabelApplicationID + "=" + strings.TrimSpace(meta.ApplicationID)
	liveCtx, cancel := context.WithTimeout(ctx, k8sResourcePerClusterTimeout)
	defer cancel()
	result, collectErr := rc.Collect(liveCtx, hostID, meta.Namespace, selector)
	snapshot := &K8sResourceSnapshot{ClusterID: clusterID, CollectedAt: time.Now().UTC()}
	if collectErr != nil {
		snapshot.Error = collectErr.Error()
		return snapshot
	}
	snapshot.Result = result
	c.recordAppJobSamples(ctx, meta.TemplateID, meta.Namespace, result)
	return snapshot
}

func (c *K8sResourceCollector) recordAppJobSamples(ctx context.Context, templateClusterID uint, namespace string, result *k8s.ResourceCollectionResult) {
	if c == nil || c.appJobRecorder == nil || result == nil {
		return
	}
	now := time.Now().UTC()
	ns := strings.TrimSpace(namespace)
	byApp := make(map[string]*K8sAppJobResourceSample)
	ensure := func(appID string, jobID uint) *K8sAppJobResourceSample {
		entry, ok := byApp[appID]
		if !ok {
			entry = &K8sAppJobResourceSample{
				TemplateClusterID: templateClusterID,
				Namespace:         ns,
				ApplicationID:     appID,
				JobInstanceID:     jobID,
				SampledAt:         now,
			}
			byApp[appID] = entry
		}
		if entry.JobInstanceID == 0 && jobID > 0 {
			entry.JobInstanceID = jobID
		}
		return entry
	}
	for _, podSummary := range result.AppJobPods {
		appID := strings.TrimSpace(podSummary.ApplicationID)
		if appID == "" {
			continue
		}
		entry := ensure(appID, podSummary.JobInstanceID)
		if podSummary.ActivePods > entry.ActivePods {
			entry.ActivePods = podSummary.ActivePods
		}
		if podSummary.OOMKilled {
			entry.OOMKilled = true
		}
	}
	type podMemAgg struct {
		appID   string
		role    string
		cpu     float64
		working float64
		limit   float64
	}
	podMem := make(map[string]*podMemAgg)
	podsByApp := make(map[string]map[string]struct{})
	for _, container := range result.Containers {
		appID := strings.TrimSpace(container.ApplicationID)
		if appID == "" {
			continue
		}
		entry := ensure(appID, container.JobInstanceID)
		entry.TotalCPUCores += container.CPUUsageCores
		entry.TotalMemoryBytes += container.MemoryWorkingSetByte
		if container.OOMKilled {
			entry.OOMKilled = true
		}
		if podName := strings.TrimSpace(container.PodName); podName != "" {
			if podsByApp[appID] == nil {
				podsByApp[appID] = make(map[string]struct{})
			}
			podsByApp[appID][podName] = struct{}{}
			pm, ok := podMem[podName]
			if !ok {
				pm = &podMemAgg{appID: appID}
				podMem[podName] = pm
			}
			if pm.role == "" {
				pm.role = strings.TrimSpace(container.Role)
			}
			pm.cpu += container.CPUUsageCores
			pm.working += container.MemoryWorkingSetByte
			pm.limit += container.MemoryLimitBytes
		}
	}
	for appID, podSet := range podsByApp {
		if entry := byApp[appID]; entry != nil && entry.ActivePods < len(podSet) {
			entry.ActivePods = len(podSet)
		}
	}
	for _, pm := range podMem {
		if pm.limit <= 0 {
			continue
		}
		ratio := (pm.working / pm.limit) * 100
		if entry := byApp[pm.appID]; entry != nil && ratio > entry.MaxPodMemoryRatio {
			entry.MaxPodMemoryRatio = ratio
		}
	}
	podNames := make([]string, 0, len(podMem))
	for name := range podMem {
		podNames = append(podNames, name)
	}
	sort.Strings(podNames)
	usedKeys := make(map[string]map[string]struct{})
	for _, name := range podNames {
		pm := podMem[name]
		entry := byApp[pm.appID]
		if entry == nil {
			continue
		}
		if usedKeys[pm.appID] == nil {
			usedKeys[pm.appID] = make(map[string]struct{})
		}
		key := appJobPodSeriesKey(name, pm.role)
		if _, dup := usedKeys[pm.appID][key]; dup {
			key = name
		}
		usedKeys[pm.appID][key] = struct{}{}
		entry.Pods = append(entry.Pods, K8sAppJobPodUsage{
			Key:         key,
			Role:        pm.role,
			CPUCores:    pm.cpu,
			MemoryBytes: pm.working,
		})
	}
	for _, entry := range byApp {
		sort.Slice(entry.Pods, func(i, j int) bool { return entry.Pods[i].Key < entry.Pods[j].Key })
	}
	for _, sample := range byApp {
		c.appJobRecorder(ctx, *sample)
	}
}

func (c *K8sResourceCollector) storeSnapshot(snapshot *K8sResourceSnapshot) {
	c.mu.Lock()
	c.snapshots[snapshot.ClusterID] = snapshot
	c.mu.Unlock()
}

func (c *K8sResourceCollector) Snapshot(clusterID uint) *K8sResourceSnapshot {
	if c == nil {
		return nil
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.snapshots[clusterID]
}

func baseK8sResourceLabels(builder *labels.Builder, item *cluster.Cluster, hostID uint, workloadMode string) {
	clusterName := strings.TrimSpace(item.Name)
	if clusterName == "" {
		clusterName = "unknown"
	}
	builder.Set("job", k8sResourceJobName)
	builder.Set("cluster_id", strconv.FormatUint(uint64(item.ID), 10))
	builder.Set("cluster_name", clusterName)
	builder.Set("cluster", clusterName)
	if hostID > 0 {
		builder.Set("host_id", strconv.FormatUint(uint64(hostID), 10))
	}
	if workloadMode != "" {
		builder.Set("workload_mode", workloadMode)
	}
}

func resolveK8sClusterHostID(item *cluster.Cluster, cfgHostID uint) uint {
	if cfgHostID > 0 {
		return cfgHostID
	}
	if item != nil && item.K8sHostID != nil && *item.K8sHostID > 0 {
		return *item.K8sHostID
	}
	return 0
}

func (c *K8sResourceCollector) writeSamples(ctx context.Context, item *cluster.Cluster, cfg *k8s.SessionConfig, result *k8s.ResourceCollectionResult) {
	if result == nil {
		return
	}
	app := embedts.Appender(ctx)
	if app == nil {
		return
	}
	hostID := resolveK8sClusterHostID(item, cfg.HostID)
	flat := make([]embedts.FlatSample, 0, len(result.Containers)*4+len(result.PVCs)*2+len(result.Conditions)+1)
	lsets := make([]labels.Labels, 0, cap(flat))
	namespace := strings.TrimSpace(cfg.Namespace)

	appendSample := func(metric string, dims map[string]string, value float64) {
		builder := labels.NewBuilder(labels.EmptyLabels())
		builder.Set(labels.MetricName, metric)
		baseK8sResourceLabels(builder, item, hostID, k8sWorkloadModeSession)
		for key, val := range dims {
			builder.Set(key, val)
		}
		lset := builder.Labels()
		flat = append(flat, embedts.FlatSample{Labels: lset, Value: value})
		lsets = append(lsets, lset)
	}

	activePods := make(map[string]struct{}, len(result.Containers))
	for _, container := range result.Containers {
		if strings.TrimSpace(container.PodName) != "" {
			activePods[container.PodName] = struct{}{}
		}
		dims := map[string]string{
			"instance":  container.PodName,
			"namespace": container.Namespace,
			"container": container.Container,
			"node":      container.NodeName,
		}
		if dims["namespace"] == "" {
			dims["namespace"] = namespace
		}
		appendSample(metricK8sContainerMemoryWorkingSet, dims, container.MemoryWorkingSetByte)
		appendSample(metricK8sContainerCPUUsage, dims, container.CPUUsageCores)
		if container.MemoryLimitBytes > 0 {
			appendSample(metricK8sContainerMemoryLimit, dims, container.MemoryLimitBytes)
		}
		if container.CPULimitCores > 0 {
			appendSample(metricK8sContainerCPULimit, dims, container.CPULimitCores)
		}
	}
	activePodCount := result.ActivePodCount
	if activePodCount == 0 && len(activePods) > 0 {
		activePodCount = len(activePods)
	}
	if activePodCount > 0 {
		appendSample(metricK8sActivePods, map[string]string{
			"instance":  item.EffectiveClusterCode(),
			"namespace": namespace,
		}, float64(activePodCount))
	}
	for _, pvc := range result.PVCs {
		dims := map[string]string{
			"instance":  pvc.PodName,
			"namespace": namespace,
			"pvc":       pvc.PVCName,
		}
		appendSample(metricK8sPVCUsed, dims, pvc.UsedBytes)
		appendSample(metricK8sPVCCapacity, dims, pvc.CapacityBytes)
	}
	for _, condition := range result.Conditions {
		value := 0.0
		if condition.Active {
			value = 1
		}
		appendSample(metricK8sNodeCondition, map[string]string{
			"instance":  condition.NodeName,
			"node":      condition.NodeName,
			"condition": condition.Condition,
		}, value)
	}
	if len(flat) == 0 {
		c.markStaleIfEmpty(ctx, item.ID, lsets)
		return
	}
	tsMs := c.watermark.Next(time.Now().UnixMilli())
	if err := embedts.AppendFlatSamples(app, flat, tsMs); err != nil {
		logger.WarnF(ctx, "k8s resource samples append failed for cluster %d: %v", item.ID, err)
		return
	}
	if err := app.Commit(); err != nil {
		logger.WarnF(ctx, "k8s resource samples commit failed for cluster %d: %v", item.ID, err)
		return
	}
	tracker := c.trackerFor(item.ID)
	if stales := tracker.Diff(lsets); len(stales) > 0 {
		_ = embedts.AppendStaleMarkers(ctx, stales, c.watermark.Next(time.Now().UnixMilli()))
	}
}

func (c *K8sResourceCollector) writeAppAggregatedSamples(ctx context.Context, item *cluster.Cluster, cfgHostID uint, rawNamespace string, result *k8s.ResourceCollectionResult) {
	if result == nil {
		return
	}
	app := embedts.Appender(ctx)
	if app == nil {
		return
	}
	hostID := resolveK8sClusterHostID(item, cfgHostID)
	namespace := strings.TrimSpace(rawNamespace)
	clusterCode := item.EffectiveClusterCode()
	flat := make([]embedts.FlatSample, 0, 8+len(result.PVCs)*2+len(result.Conditions))
	lsets := make([]labels.Labels, 0, cap(flat))

	appendSample := func(metric string, dims map[string]string, value float64) {
		builder := labels.NewBuilder(labels.EmptyLabels())
		builder.Set(labels.MetricName, metric)
		baseK8sResourceLabels(builder, item, hostID, k8sWorkloadModeApplication)
		for key, val := range dims {
			builder.Set(key, val)
		}
		lset := builder.Labels()
		flat = append(flat, embedts.FlatSample{Labels: lset, Value: value})
		lsets = append(lsets, lset)
	}

	activePods := make(map[string]struct{}, len(result.Containers))
	var sumCPU, sumCPULimit, sumMemWorkingSet, sumMemLimit, maxPodMemRatio float64
	for _, container := range result.Containers {
		if strings.TrimSpace(container.PodName) != "" {
			activePods[container.PodName] = struct{}{}
		}
		sumCPU += container.CPUUsageCores
		sumCPULimit += container.CPULimitCores
		sumMemWorkingSet += container.MemoryWorkingSetByte
		sumMemLimit += container.MemoryLimitBytes
		if container.MemoryLimitBytes > 0 {
			ratio := 100 * container.MemoryWorkingSetByte / container.MemoryLimitBytes
			if ratio > maxPodMemRatio {
				maxPodMemRatio = ratio
			}
		}
	}
	aggDims := map[string]string{
		"instance":  clusterCode,
		"namespace": namespace,
	}
	activePodCount := result.ActivePodCount
	if activePodCount == 0 && len(activePods) > 0 {
		activePodCount = len(activePods)
	}
	appendSample(metricK8sActivePods, aggDims, float64(activePodCount))
	if len(result.Containers) > 0 {
		appendSample(metricK8sContainerCPUUsage, aggDims, sumCPU)
		appendSample(metricK8sContainerMemoryWorkingSet, aggDims, sumMemWorkingSet)
		if sumCPULimit > 0 {
			appendSample(metricK8sContainerCPULimit, aggDims, sumCPULimit)
		}
		if sumMemLimit > 0 {
			appendSample(metricK8sContainerMemoryLimit, aggDims, sumMemLimit)
		}
		if maxPodMemRatio > 0 {
			appendSample(metricK8sAppMaxPodMemoryRatio, aggDims, maxPodMemRatio)
		}
	}
	for _, pvc := range result.PVCs {
		dims := map[string]string{
			"instance":  clusterCode,
			"namespace": namespace,
			"pvc":       pvc.PVCName,
		}
		appendSample(metricK8sPVCUsed, dims, pvc.UsedBytes)
		appendSample(metricK8sPVCCapacity, dims, pvc.CapacityBytes)
	}
	for _, condition := range result.Conditions {
		value := 0.0
		if condition.Active {
			value = 1
		}
		appendSample(metricK8sNodeCondition, map[string]string{
			"instance":  condition.NodeName,
			"node":      condition.NodeName,
			"condition": condition.Condition,
		}, value)
	}
	tsMs := c.watermark.Next(time.Now().UnixMilli())
	if err := embedts.AppendFlatSamples(app, flat, tsMs); err != nil {
		logger.WarnF(ctx, "k8s app resource samples append failed for cluster %d: %v", item.ID, err)
		return
	}
	if err := app.Commit(); err != nil {
		logger.WarnF(ctx, "k8s app resource samples commit failed for cluster %d: %v", item.ID, err)
		return
	}
	tracker := c.trackerFor(item.ID)
	if stales := tracker.Diff(lsets); len(stales) > 0 {
		_ = embedts.AppendStaleMarkers(ctx, stales, c.watermark.Next(time.Now().UnixMilli()))
	}
}

func (c *K8sResourceCollector) markStaleIfEmpty(ctx context.Context, clusterID uint, current []labels.Labels) {
	tracker := c.trackerFor(clusterID)
	if stales := tracker.Diff(current); len(stales) > 0 {
		_ = embedts.AppendStaleMarkers(ctx, stales, c.watermark.Next(time.Now().UnixMilli()))
	}
}

func (c *K8sResourceCollector) trackerFor(clusterID uint) *embedts.SeriesTracker {
	value, _ := c.trackers.LoadOrStore(clusterID, embedts.NewSeriesTracker())
	tracker, _ := value.(*embedts.SeriesTracker)
	return tracker
}
