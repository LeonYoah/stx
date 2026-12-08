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

package k8s

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/rest"
	metricsv "k8s.io/metrics/pkg/client/clientset/versioned"
)

const (
	ResourceCapabilityL1 = "metrics_server"
	ResourceCapabilityL2 = "node_stats"

	resourceCapabilityTTL = 5 * time.Minute

	ResourceReasonNotInstalled = "metrics_server_not_installed"
	ResourceReasonForbidden    = "forbidden"
	ResourceReasonUnreachable  = "unreachable"
)

type ResourceCapabilityStatus struct {
	Available bool      `json:"available"`
	Reason    string    `json:"reason,omitempty"`
	CheckedAt time.Time `json:"checked_at,omitempty"`
}

type ContainerResourceUsage struct {
	PodName              string  `json:"pod_name"`
	Namespace            string  `json:"namespace"`
	Container            string  `json:"container"`
	NodeName             string  `json:"node_name"`
	Role                 string  `json:"role,omitempty"`
	ApplicationID        string  `json:"application_id,omitempty"`
	JobInstanceID        uint    `json:"job_instance_id,omitempty"`
	OOMKilled            bool    `json:"oom_killed,omitempty"`
	CPUUsageCores        float64 `json:"cpu_usage_cores"`
	MemoryWorkingSetByte float64 `json:"memory_working_set_bytes"`
	CPULimitCores        float64 `json:"cpu_limit_cores"`
	MemoryLimitBytes     float64 `json:"memory_limit_bytes"`
}

type AppJobPodSummary struct {
	ApplicationID string `json:"application_id,omitempty"`
	JobInstanceID uint   `json:"job_instance_id,omitempty"`
	ActivePods    int    `json:"active_pods"`
	OOMKilled     bool   `json:"oom_killed"`
}

type NodeConditionInfo struct {
	NodeName  string `json:"node_name"`
	Condition string `json:"condition"`
	Active    bool   `json:"active"`
}

type PVCUsage struct {
	PodName       string  `json:"pod_name"`
	PVCName       string  `json:"pvc_name"`
	UsedBytes     float64 `json:"used_bytes"`
	CapacityBytes float64 `json:"capacity_bytes"`
}

type PodEphemeralUsage struct {
	PodName   string  `json:"pod_name"`
	UsedBytes float64 `json:"used_bytes"`
}

type ResourceCollectionResult struct {
	L1             ResourceCapabilityStatus  `json:"l1"`
	L2             ResourceCapabilityStatus  `json:"l2"`
	ActivePodCount int                       `json:"active_pod_count"`
	Containers     []ContainerResourceUsage  `json:"containers,omitempty"`
	AppJobPods     []AppJobPodSummary        `json:"app_job_pods,omitempty"`
	Conditions     []NodeConditionInfo       `json:"conditions,omitempty"`
	PVCs           []PVCUsage                `json:"pvcs,omitempty"`
	Ephemeral      []PodEphemeralUsage       `json:"ephemeral,omitempty"`
}

type capabilityCacheEntry struct {
	status    ResourceCapabilityStatus
	expiresAt time.Time
}

type StatsSummaryFetcher func(ctx context.Context, hostID uint, node string) ([]byte, error)

type ResourceMetricsCollector struct {
	manager                *ClientManager
	metricsClientForConfig func(cfg *rest.Config) (metricsv.Interface, error)
	fetchStatsSummary      StatsSummaryFetcher
	now                    func() time.Time

	mu   sync.Mutex
	caps map[uint]map[string]*capabilityCacheEntry
}

func NewResourceMetricsCollector(manager *ClientManager) *ResourceMetricsCollector {
	c := &ResourceMetricsCollector{
		manager: manager,
		now:     time.Now,
		caps:    make(map[uint]map[string]*capabilityCacheEntry),
	}
	c.metricsClientForConfig = func(cfg *rest.Config) (metricsv.Interface, error) {
		return metricsv.NewForConfig(cfg)
	}
	c.fetchStatsSummary = c.defaultFetchStatsSummary
	return c
}

func (c *ResourceMetricsCollector) SetMetricsClientFactory(factory func(cfg *rest.Config) (metricsv.Interface, error)) {
	c.metricsClientForConfig = factory
}

func (c *ResourceMetricsCollector) SetStatsSummaryFetcher(fetcher StatsSummaryFetcher) {
	c.fetchStatsSummary = fetcher
}

func (c *ResourceMetricsCollector) SetClock(now func() time.Time) {
	c.now = now
}

func (c *ResourceMetricsCollector) defaultFetchStatsSummary(ctx context.Context, hostID uint, node string) ([]byte, error) {
	clientset, err := c.manager.Clientset(ctx, hostID)
	if err != nil {
		return nil, err
	}
	return clientset.CoreV1().RESTClient().Get().
		Resource("nodes").
		Name(node).
		SubResource("proxy").
		Suffix("stats", "summary").
		DoRaw(ctx)
}

func (c *ResourceMetricsCollector) cachedCapability(hostID uint, capability string) (ResourceCapabilityStatus, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	byCap, ok := c.caps[hostID]
	if !ok {
		return ResourceCapabilityStatus{}, false
	}
	entry, ok := byCap[capability]
	if !ok || c.now().After(entry.expiresAt) {
		return ResourceCapabilityStatus{}, false
	}
	return entry.status, true
}

func (c *ResourceMetricsCollector) storeCapability(hostID uint, capability string, status ResourceCapabilityStatus) {
	c.mu.Lock()
	defer c.mu.Unlock()
	byCap, ok := c.caps[hostID]
	if !ok {
		byCap = make(map[string]*capabilityCacheEntry)
		c.caps[hostID] = byCap
	}
	byCap[capability] = &capabilityCacheEntry{status: status, expiresAt: c.now().Add(resourceCapabilityTTL)}
}

func (c *ResourceMetricsCollector) Invalidate(hostID uint) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.caps, hostID)
}

func classifyResourceAPIError(err error) (string, bool) {
	switch {
	case err == nil:
		return "", false
	case apierrors.IsNotFound(err):
		return ResourceReasonNotInstalled, true
	case apierrors.IsForbidden(err):
		return ResourceReasonForbidden, true
	}
	return ResourceReasonUnreachable, false
}

func (c *ResourceMetricsCollector) probeL1(ctx context.Context, hostID uint, namespace string) (metricsv.Interface, ResourceCapabilityStatus) {
	cached, cachedHit := c.cachedCapability(hostID, ResourceCapabilityL1)
	if cachedHit && !cached.Available {
		return nil, cached
	}
	restCfg, err := c.manager.RESTConfig(ctx, hostID)
	if err != nil {
		return nil, ResourceCapabilityStatus{Available: false, Reason: ResourceReasonUnreachable, CheckedAt: c.now()}
	}
	client, err := c.metricsClientForConfig(restCfg)
	if err != nil {
		return nil, ResourceCapabilityStatus{Available: false, Reason: ResourceReasonUnreachable, CheckedAt: c.now()}
	}
	if cachedHit {
		return client, cached
	}
	_, listErr := client.MetricsV1beta1().PodMetricses(namespace).List(ctx, metav1.ListOptions{Limit: 1})
	if listErr == nil {
		status := ResourceCapabilityStatus{Available: true, CheckedAt: c.now()}
		c.storeCapability(hostID, ResourceCapabilityL1, status)
		return client, status
	}
	reason, cacheable := classifyResourceAPIError(listErr)
	status := ResourceCapabilityStatus{Available: false, Reason: reason, CheckedAt: c.now()}
	if cacheable {
		c.storeCapability(hostID, ResourceCapabilityL1, status)
	}
	return client, status
}

func (c *ResourceMetricsCollector) probeL2(ctx context.Context, hostID uint, node string) ResourceCapabilityStatus {
	if cached, ok := c.cachedCapability(hostID, ResourceCapabilityL2); ok {
		return cached
	}
	clientset, err := c.manager.Clientset(ctx, hostID)
	if err != nil {
		return ResourceCapabilityStatus{Available: false, Reason: ResourceReasonUnreachable, CheckedAt: c.now()}
	}
	_, nodesErr := clientset.CoreV1().Nodes().List(ctx, metav1.ListOptions{Limit: 1})
	if nodesErr != nil {
		reason, cacheable := classifyResourceAPIError(nodesErr)
		status := ResourceCapabilityStatus{Available: false, Reason: reason, CheckedAt: c.now()}
		if cacheable {
			c.storeCapability(hostID, ResourceCapabilityL2, status)
		}
		return status
	}
	if strings.TrimSpace(node) != "" {
		if _, statsErr := c.fetchStatsSummary(ctx, hostID, node); statsErr != nil {
			reason, cacheable := classifyResourceAPIError(statsErr)
			status := ResourceCapabilityStatus{Available: false, Reason: reason, CheckedAt: c.now()}
			if cacheable {
				c.storeCapability(hostID, ResourceCapabilityL2, status)
			}
			return status
		}
	}
	status := ResourceCapabilityStatus{Available: true, CheckedAt: c.now()}
	c.storeCapability(hostID, ResourceCapabilityL2, status)
	return status
}

type kubeletStatsSummary struct {
	Pods []struct {
		PodRef struct {
			Name      string `json:"name"`
			Namespace string `json:"namespace"`
		} `json:"podRef"`
		EphemeralStorage *struct {
			UsedBytes *uint64 `json:"usedBytes"`
		} `json:"ephemeral-storage"`
		Volumes []struct {
			Name   string `json:"name"`
			PVCRef *struct {
				Name string `json:"name"`
			} `json:"pvcRef"`
			UsedBytes     *uint64 `json:"usedBytes"`
			CapacityBytes *uint64 `json:"capacityBytes"`
		} `json:"volume"`
	} `json:"pods"`
}

var pressureConditions = map[string]struct{}{
	"MemoryPressure": {},
	"DiskPressure":   {},
	"PIDPressure":    {},
}

func (c *ResourceMetricsCollector) Collect(ctx context.Context, hostID uint, namespace, labelSelector string) (*ResourceCollectionResult, error) {
	if c == nil || c.manager == nil {
		return nil, fmt.Errorf("k8s: resource metrics collector is not initialized")
	}
	namespace = strings.TrimSpace(namespace)
	if namespace == "" {
		namespace = "default"
	}
	result := &ResourceCollectionResult{}

	clientset, err := c.manager.Clientset(ctx, hostID)
	if err != nil {
		return nil, err
	}
	listOpts := metav1.ListOptions{}
	if strings.TrimSpace(labelSelector) != "" {
		listOpts.LabelSelector = labelSelector
	}
	podList, err := clientset.CoreV1().Pods(namespace).List(ctx, listOpts)
	if err != nil {
		return nil, fmt.Errorf("k8s: list pods for resource metrics failed: %w", err)
	}
	podsByName := make(map[string]*corev1.Pod, len(podList.Items))
	nodeSet := make(map[string]struct{})
	appJobSummaryByKey := make(map[string]*AppJobPodSummary)
	for i := range podList.Items {
		pod := &podList.Items[i]
		podsByName[pod.Name] = pod
		isRunning := pod.Status.Phase == corev1.PodRunning && pod.DeletionTimestamp == nil
		if isRunning {
			result.ActivePodCount++
		}
		appID := podApplicationID(pod)
		jobID := podJobInstanceID(pod)
		if appID != "" || jobID > 0 {
			key := appID
			if key == "" {
				key = "job:" + strconv.FormatUint(uint64(jobID), 10)
			}
			entry, ok := appJobSummaryByKey[key]
			if !ok {
				entry = &AppJobPodSummary{ApplicationID: appID, JobInstanceID: jobID}
				appJobSummaryByKey[key] = entry
			}
			if entry.JobInstanceID == 0 && jobID > 0 {
				entry.JobInstanceID = jobID
			}
			if isRunning {
				entry.ActivePods++
			}
			if podHasOOMKilled(pod) {
				entry.OOMKilled = true
			}
		}
		if node := strings.TrimSpace(pod.Spec.NodeName); node != "" {
			nodeSet[node] = struct{}{}
		}
	}
	if len(appJobSummaryByKey) > 0 {
		result.AppJobPods = make([]AppJobPodSummary, 0, len(appJobSummaryByKey))
		for _, entry := range appJobSummaryByKey {
			result.AppJobPods = append(result.AppJobPods, *entry)
		}
	}

	metricsClient, l1Status := c.probeL1(ctx, hostID, namespace)
	result.L1 = l1Status
	if l1Status.Available && metricsClient != nil {
		c.collectL1(ctx, hostID, metricsClient, namespace, podsByName, result)
	}

	probeNode := ""
	for node := range nodeSet {
		probeNode = node
		break
	}
	l2Status := c.probeL2(ctx, hostID, probeNode)
	result.L2 = l2Status
	if l2Status.Available {
		c.collectL2(ctx, hostID, nodeSet, podsByName, result)
	}
	return result, nil
}

func (c *ResourceMetricsCollector) collectL1(ctx context.Context, hostID uint, client metricsv.Interface, namespace string, podsByName map[string]*corev1.Pod, result *ResourceCollectionResult) {
	metrics, err := client.MetricsV1beta1().PodMetricses(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		reason, cacheable := classifyResourceAPIError(err)
		result.L1 = ResourceCapabilityStatus{Available: false, Reason: reason, CheckedAt: c.now()}
		if cacheable {
			c.storeCapability(hostID, ResourceCapabilityL1, result.L1)
		}
		return
	}
	for i := range metrics.Items {
		item := &metrics.Items[i]
		pod, ok := podsByName[item.Name]
		if !ok {
			continue
		}
		limitsByContainer := containerLimits(pod)
		nodeName := strings.TrimSpace(pod.Spec.NodeName)
		role := podRoleLabel(pod)
		appID := podApplicationID(pod)
		jobInstanceID := podJobInstanceID(pod)
		oomByContainer := containerOOMKilledMap(pod)
		for _, usage := range item.Containers {
			limits := limitsByContainer[usage.Name]
			result.Containers = append(result.Containers, ContainerResourceUsage{
				PodName:              item.Name,
				Namespace:            namespace,
				Container:            usage.Name,
				NodeName:             nodeName,
				Role:                 role,
				ApplicationID:        appID,
				JobInstanceID:        jobInstanceID,
				OOMKilled:            oomByContainer[usage.Name],
				CPUUsageCores:        quantityToCores(usage.Usage.Cpu()),
				MemoryWorkingSetByte: quantityToBytes(usage.Usage.Memory()),
				CPULimitCores:        limits.cpuCores,
				MemoryLimitBytes:     limits.memoryBytes,
			})
		}
	}
}

type containerResourceLimits struct {
	cpuCores    float64
	memoryBytes float64
}

func podRoleLabel(pod *corev1.Pod) string {
	if pod == nil || len(pod.Labels) == 0 {
		return ""
	}
	if role := strings.TrimSpace(pod.Labels[AppLabelRole]); role != "" {
		return role
	}
	return strings.TrimSpace(pod.Labels[LabelComponentKey])
}

func podApplicationID(pod *corev1.Pod) string {
	if pod == nil || len(pod.Labels) == 0 {
		return ""
	}
	return strings.TrimSpace(pod.Labels[AppLabelApplicationID])
}

func podJobInstanceID(pod *corev1.Pod) uint {
	if pod == nil || len(pod.Labels) == 0 {
		return 0
	}
	raw := strings.TrimSpace(pod.Labels[AppLabelSTXJobInstanceID])
	if raw == "" {
		return 0
	}
	parsed, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		return 0
	}
	return uint(parsed)
}

func containerOOMKilledMap(pod *corev1.Pod) map[string]bool {
	out := make(map[string]bool)
	if pod == nil {
		return out
	}
	for _, st := range pod.Status.ContainerStatuses {
		if (st.State.Terminated != nil && st.State.Terminated.Reason == "OOMKilled") ||
			(st.LastTerminationState.Terminated != nil && st.LastTerminationState.Terminated.Reason == "OOMKilled") {
			out[st.Name] = true
		}
	}
	return out
}

func podHasOOMKilled(pod *corev1.Pod) bool {
	return len(containerOOMKilledMap(pod)) > 0
}

func containerLimits(pod *corev1.Pod) map[string]containerResourceLimits {
	out := make(map[string]containerResourceLimits, len(pod.Spec.Containers))
	for _, container := range pod.Spec.Containers {
		limits := containerResourceLimits{}
		if cpu, ok := container.Resources.Limits[corev1.ResourceCPU]; ok {
			limits.cpuCores = quantityToCores(&cpu)
		}
		if mem, ok := container.Resources.Limits[corev1.ResourceMemory]; ok {
			limits.memoryBytes = quantityToBytes(&mem)
		}
		out[container.Name] = limits
	}
	return out
}

func quantityToCores(q interface{ MilliValue() int64 }) float64 {
	if q == nil {
		return 0
	}
	return float64(q.MilliValue()) / 1000
}

func quantityToBytes(q interface{ Value() int64 }) float64 {
	if q == nil {
		return 0
	}
	return float64(q.Value())
}

func (c *ResourceMetricsCollector) collectL2(ctx context.Context, hostID uint, nodeSet map[string]struct{}, podsByName map[string]*corev1.Pod, result *ResourceCollectionResult) {
	clientset, err := c.manager.Clientset(ctx, hostID)
	if err != nil {
		return
	}
	managedNamespaces := make(map[string]struct{})
	for _, pod := range podsByName {
		managedNamespaces[pod.Namespace] = struct{}{}
	}
	for node := range nodeSet {
		nodeObj, nodeErr := clientset.CoreV1().Nodes().Get(ctx, node, metav1.GetOptions{})
		if nodeErr == nil {
			for _, condition := range nodeObj.Status.Conditions {
				if _, tracked := pressureConditions[string(condition.Type)]; !tracked {
					continue
				}
				result.Conditions = append(result.Conditions, NodeConditionInfo{
					NodeName:  node,
					Condition: string(condition.Type),
					Active:    condition.Status == corev1.ConditionTrue,
				})
			}
		}
		raw, statsErr := c.fetchStatsSummary(ctx, hostID, node)
		if statsErr != nil {
			continue
		}
		var summary kubeletStatsSummary
		if jsonErr := json.Unmarshal(raw, &summary); jsonErr != nil {
			continue
		}
		for _, podStats := range summary.Pods {
			if _, managed := podsByName[podStats.PodRef.Name]; !managed {
				continue
			}
			if _, managedNs := managedNamespaces[podStats.PodRef.Namespace]; !managedNs {
				continue
			}
			if podStats.EphemeralStorage != nil && podStats.EphemeralStorage.UsedBytes != nil {
				result.Ephemeral = append(result.Ephemeral, PodEphemeralUsage{
					PodName:   podStats.PodRef.Name,
					UsedBytes: float64(*podStats.EphemeralStorage.UsedBytes),
				})
			}
			for _, volume := range podStats.Volumes {
				if volume.PVCRef == nil || volume.UsedBytes == nil || volume.CapacityBytes == nil {
					continue
				}
				result.PVCs = append(result.PVCs, PVCUsage{
					PodName:       podStats.PodRef.Name,
					PVCName:       volume.PVCRef.Name,
					UsedBytes:     float64(*volume.UsedBytes),
					CapacityBytes: float64(*volume.CapacityBytes),
				})
			}
		}
	}
}
