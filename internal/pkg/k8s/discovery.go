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
	"fmt"
	"sort"
	"strings"

	"github.com/LeonYoah/stx/internal/seatunnel/precheck"
	"gopkg.in/yaml.v3"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

type WorkloadSummary struct {
	ConfigChecks  []precheck.Check `json:"config_checks,omitempty"`
	Kind          string           `json:"kind"`
	Name          string           `json:"name"`
	Replicas      int32            `json:"replicas"`
	ReadyReplicas int32            `json:"ready_replicas"`
	Image         string           `json:"image"`
}

type DiscoveredCluster struct {
	BaseName           string           `json:"base_name"`
	Namespace          string           `json:"namespace"`
	DeploymentMode     string           `json:"deployment_mode,omitempty"`
	Version            string           `json:"version,omitempty"`
	Image              string           `json:"image,omitempty"`
	Master             *WorkloadSummary `json:"master,omitempty"`
	Worker             *WorkloadSummary `json:"worker,omitempty"`
	Hybrid             *WorkloadSummary `json:"hybrid,omitempty"`
	HybridWorkloadName string           `json:"hybrid_workload_name,omitempty"`
	HybridWorkloadKind string           `json:"hybrid_workload_kind,omitempty"`
	HybridReplicas     int32            `json:"hybrid_replicas,omitempty"`
	Services           []string         `json:"services"`
	MasterServiceName  string           `json:"master_service_name,omitempty"`
	MasterServiceType  string           `json:"master_service_type,omitempty"`
	MasterNodePort     int              `json:"master_node_port,omitempty"`
	ConfigMapName      string           `json:"configmap_name,omitempty"`
	LabelSelector      string           `json:"label_selector,omitempty"`
	MasterHTTPPort     int              `json:"master_http_port"`
	HazelcastPort      int              `json:"hazelcast_port"`
	MetricsPort        int              `json:"metrics_port,omitempty"`
	WorkerMetricsPort  int              `json:"worker_metrics_port,omitempty"`
	MetricsPath        string           `json:"metrics_path,omitempty"`

	AlreadyAdopted     bool   `json:"already_adopted"`
	AdoptedClusterID   uint   `json:"adopted_cluster_id,omitempty"`
	AdoptedClusterName string `json:"adopted_cluster_name,omitempty"`
}

type Discoverer struct {
	manager *ClientManager
}

func NewDiscoverer(manager *ClientManager) *Discoverer {
	return &Discoverer{manager: manager}
}

func isSeaTunnelImage(image string) bool {
	return strings.Contains(strings.ToLower(image), "seatunnel")
}

func isJavaProxyWorkload(name string, labelSets ...map[string]string) bool {
	for _, labels := range labelSets {
		if strings.EqualFold(strings.TrimSpace(labels[LabelComponentKey]), "stx-java-proxy") {
			return true
		}
	}
	lowerName := strings.ToLower(strings.TrimSpace(name))
	return lowerName == "stx-java-proxy" || strings.HasPrefix(lowerName, "stx-java-proxy-")
}

func seaTunnelContainerImage(spec *corev1.PodSpec) string {
	if spec == nil || len(spec.Containers) == 0 {
		return ""
	}
	for _, c := range spec.Containers {
		if isSeaTunnelImage(c.Image) {
			return c.Image
		}
	}
	return spec.Containers[0].Image
}

func hasSeaTunnelContainerPort(spec *corev1.PodSpec) bool {
	if spec == nil {
		return false
	}
	for _, c := range spec.Containers {
		for _, p := range c.Ports {
			lowerName := strings.ToLower(strings.TrimSpace(p.Name))
			if p.ContainerPort == 5801 || p.ContainerPort == 8080 || strings.Contains(lowerName, "hazelcast") {
				return true
			}
		}
	}
	return false
}

func hasSeaTunnelMarker(name string, spec *corev1.PodSpec, labelSets ...map[string]string) bool {
	if strings.Contains(strings.ToLower(name), "seatunnel") {
		return true
	}
	for _, labels := range labelSets {
		for k, v := range labels {
			if strings.Contains(strings.ToLower(k), "seatunnel") || strings.Contains(strings.ToLower(v), "seatunnel") {
				return true
			}
		}
	}
	if spec == nil {
		return false
	}
	for _, c := range spec.Containers {
		if strings.Contains(strings.ToLower(c.Name), "seatunnel") {
			return true
		}
		for _, arg := range c.Command {
			if strings.Contains(strings.ToLower(arg), "seatunnel") {
				return true
			}
		}
		for _, arg := range c.Args {
			if strings.Contains(strings.ToLower(arg), "seatunnel") {
				return true
			}
		}
		for _, env := range c.Env {
			if strings.Contains(strings.ToLower(env.Name), "seatunnel") || strings.Contains(strings.ToLower(env.Value), "seatunnel") {
				return true
			}
		}
	}
	return false
}

func isSeaTunnelWorkload(name string, spec *corev1.PodSpec, labelSets ...map[string]string) bool {
	if isJavaProxyWorkload(name, labelSets...) {
		return false
	}
	if spec == nil || len(spec.Containers) == 0 {
		return false
	}
	for _, c := range spec.Containers {
		if isSeaTunnelImage(c.Image) {
			return true
		}
	}
	return hasSeaTunnelContainerPort(spec) && hasSeaTunnelMarker(name, spec, labelSets...)
}

func roleFromLabels(labelSets ...map[string]string) string {
	roleKeys := []string{LabelComponentKey, "component", "role", "seatunnel.apache.org/role"}
	for _, labels := range labelSets {
		for _, key := range roleKeys {
			switch strings.ToLower(strings.TrimSpace(labels[key])) {
			case "hybrid", "master/worker":
				return "hybrid"
			case "master":
				return "master"
			case "worker":
				return "worker"
			}
		}
	}
	return ""
}

func workloadRole(name string, labelSets ...map[string]string) string {
	if labeled := roleFromLabels(labelSets...); labeled != "" {
		return labeled
	}
	lower := strings.ToLower(name)
	if strings.HasSuffix(lower, "-hybrid") || strings.Contains(lower, "hybrid") {
		return "hybrid"
	}
	if strings.HasSuffix(lower, "-master") || strings.Contains(lower, "master") {
		return "master"
	}
	if strings.HasSuffix(lower, "-worker") || strings.Contains(lower, "worker") {
		return "worker"
	}
	return "hybrid"
}

func baseNameOf(name, role string) string {
	lower := strings.ToLower(name)
	switch role {
	case "hybrid":
		if idx := strings.LastIndex(lower, "-master-hybrid"); idx > 0 {
			return name[:idx]
		}
		if idx := strings.LastIndex(lower, "-hybrid"); idx > 0 {
			return name[:idx]
		}
		return name
	case "master":
		if idx := strings.LastIndex(lower, "-master"); idx > 0 {
			return name[:idx]
		}
		if idx := strings.LastIndex(lower, "master"); idx > 0 {
			return strings.TrimRight(name[:idx], "-")
		}
	case "worker":
		if idx := strings.LastIndex(lower, "-worker"); idx > 0 {
			return name[:idx]
		}
		if idx := strings.LastIndex(lower, "worker"); idx > 0 {
			return strings.TrimRight(name[:idx], "-")
		}
	}
	return name
}

func isRoleSpecificLabelKey(key string) bool {
	switch strings.ToLower(strings.TrimSpace(key)) {
	case LabelComponentKey, "component", "role", "seatunnel.apache.org/role":
		return true
	default:
		return false
	}
}

func formatMatchLabelsSelector(matchLabels map[string]string) string {
	if len(matchLabels) == 0 {
		return ""
	}
	shared := make([]string, 0, len(matchLabels))
	all := make([]string, 0, len(matchLabels))
	for k, v := range matchLabels {
		key := strings.TrimSpace(k)
		val := strings.TrimSpace(v)
		if key == "" || val == "" {
			continue
		}
		pair := key + "=" + val
		all = append(all, pair)
		if !isRoleSpecificLabelKey(key) {
			shared = append(shared, pair)
		}
	}
	if len(shared) > 0 {
		sort.Strings(shared)
		return strings.Join(shared, ",")
	}
	sort.Strings(all)
	return strings.Join(all, ",")
}

func deriveLabelSelector(labels, matchLabels, podLabels map[string]string) string {
	for _, set := range []map[string]string{labels, matchLabels, podLabels} {
		if code := strings.TrimSpace(set[LabelClusterCodeKey]); code != "" {
			return LabelClusterCodeKey + "=" + code
		}
	}
	for _, set := range []map[string]string{labels, matchLabels, podLabels} {
		if instance := strings.TrimSpace(set["app.kubernetes.io/instance"]); instance != "" {
			return "app.kubernetes.io/instance=" + instance
		}
	}
	if sel := formatMatchLabelsSelector(matchLabels); sel != "" {
		return sel
	}
	return formatMatchLabelsSelector(podLabels)
}

func mergeLabelMaps(base, override map[string]string) map[string]string {
	if len(base) == 0 && len(override) == 0 {
		return nil
	}
	merged := make(map[string]string, len(base)+len(override))
	for k, v := range base {
		merged[k] = v
	}
	for k, v := range override {
		merged[k] = v
	}
	return merged
}

func serviceSelectorMatchesPodLabels(selector map[string]string, podLabelsList []map[string]string) bool {
	if len(selector) == 0 {
		return false
	}
	for _, podLabels := range podLabelsList {
		if len(podLabels) == 0 {
			continue
		}
		matched := true
		for k, v := range selector {
			if podLabels[k] != v {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}

func isJavaProxyService(svc *corev1.Service) bool {
	if svc == nil {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(svc.Labels[LabelComponentKey]), "stx-java-proxy") {
		return true
	}
	lowerName := strings.ToLower(strings.TrimSpace(svc.Name))
	return lowerName == "stx-java-proxy" || strings.HasPrefix(lowerName, "stx-java-proxy-")
}

func serviceBelongsToGroup(svc *corev1.Service, base string, group *DiscoveredCluster, groupCode string, podLabelsList []map[string]string) bool {
	if svc == nil || isJavaProxyService(svc) {
		return false
	}
	svcCode := strings.TrimSpace(svc.Labels[LabelClusterCodeKey])
	if svcCode != "" && groupCode != "" {
		return svcCode == groupCode
	}
	if serviceSelectorMatchesPodLabels(svc.Spec.Selector, podLabelsList) {
		return true
	}
	if svcCode != "" && groupCode == "" {
		return svc.Name == base || strings.HasPrefix(svc.Name, base+"-")
	}
	if svc.Name == base || strings.HasPrefix(svc.Name, base+"-") || strings.HasSuffix(svc.Name, "-"+base) {
		return true
	}
	if group.Master != nil && svc.Name == group.Master.Name {
		return true
	}
	if group.Worker != nil && svc.Name == group.Worker.Name {
		return true
	}
	if group.HybridWorkloadName != "" && svc.Name == group.HybridWorkloadName {
		return true
	}
	return false
}

func masterServiceRank(svc *corev1.Service, base string, group *DiscoveredCluster) int {
	if svc == nil {
		return 0
	}
	component := strings.ToLower(strings.TrimSpace(svc.Labels[LabelComponentKey]))
	if component == "master-service" || component == "master" {
		return 6
	}
	if group.Master != nil && svc.Name == group.Master.Name {
		return 5
	}
	if svc.Name == base+"-master" {
		return 4
	}
	if strings.Contains(strings.ToLower(svc.Name), "master") {
		return 3
	}
	httpPort, nodePort := extractMasterServicePorts(svc)
	if httpPort > 0 || nodePort > 0 {
		if nodePort > 0 {
			return 3
		}
		if svc.Spec.ClusterIP != corev1.ClusterIPNone {
			return 2
		}
		return 1
	}
	return 0
}

func extractMasterServicePorts(svc *corev1.Service) (httpPort int, nodePort int) {
	if svc == nil {
		return 0, 0
	}
	for _, p := range svc.Spec.Ports {
		lowerName := strings.ToLower(strings.TrimSpace(p.Name))
		if strings.Contains(lowerName, "http") || lowerName == "rest" || lowerName == "api" || p.Port == 8080 || p.TargetPort.IntVal == 8080 {
			if p.Port > 0 {
				httpPort = int(p.Port)
			}
			if p.NodePort > 0 {
				nodePort = int(p.NodePort)
			}
			break
		}
	}
	if httpPort == 0 {
		for _, p := range svc.Spec.Ports {
			lowerName := strings.ToLower(strings.TrimSpace(p.Name))
			if p.Port > 0 && p.Port != 5801 && !strings.Contains(lowerName, "hazelcast") {
				httpPort = int(p.Port)
				if nodePort == 0 && p.NodePort > 0 {
					nodePort = int(p.NodePort)
				}
				break
			}
		}
	}
	if nodePort == 0 {
		for _, p := range svc.Spec.Ports {
			if p.NodePort > 0 {
				nodePort = int(p.NodePort)
				break
			}
		}
	}
	return httpPort, nodePort
}

func extractHazelcastPort(services []*corev1.Service) int {
	for _, svc := range services {
		for _, p := range svc.Spec.Ports {
			lowerName := strings.ToLower(strings.TrimSpace(p.Name))
			if strings.Contains(lowerName, "hazelcast") || p.Port == 5801 {
				if p.Port > 0 {
					return int(p.Port)
				}
			}
		}
	}
	return 0
}

func (d *Discoverer) Discover(ctx context.Context, hostID uint, namespace string) ([]*DiscoveredCluster, error) {
	clientset, err := d.manager.Clientset(ctx, hostID)
	if err != nil {
		return nil, err
	}
	if namespace == "" {
		namespace = "default"
	}

	stsList, err := clientset.AppsV1().StatefulSets(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("k8s: list statefulsets failed: %w", err)
	}
	deployList, err := clientset.AppsV1().Deployments(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("k8s: list deployments failed: %w", err)
	}
	svcList, err := clientset.CoreV1().Services(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("k8s: list services failed: %w", err)
	}

	groups := map[string]*DiscoveredCluster{}
	groupCodes := map[string]string{}
	groupPodLabels := map[string][]map[string]string{}
	groupPorts := map[string]*discoveredContainerPorts{}
	addWorkload := func(summary *WorkloadSummary, labels, matchLabels, podLabels map[string]string, spec *corev1.PodSpec) {
		role := workloadRole(summary.Name, labels, matchLabels, podLabels)
		if role == "" {
			return
		}
		summary.ConfigChecks = workloadChecks(ctx, clientset, namespace, summary, role, spec)
		configMapName, ports := configMapNameFromPodSpec(spec), seaTunnelContainerPorts(spec)
		base := baseNameOf(summary.Name, role)
		if role == "hybrid" {
			if existing, ok := groups[base]; ok && (existing.Master != nil || existing.Worker != nil) {
				base = summary.Name
			}
		} else {
			if existing, ok := groups[base]; ok && existing.Hybrid != nil && existing.Master == nil && existing.Worker == nil {
				oldKey := existing.HybridWorkloadName
				if oldKey == "" {
					oldKey = base + "-hybrid"
				}
				if oldKey != base {
					groups[oldKey] = existing
					groupCodes[oldKey] = groupCodes[base]
					groupPodLabels[oldKey] = groupPodLabels[base]
					groupPorts[oldKey] = groupPorts[base]
					delete(groups, base)
					delete(groupCodes, base)
					delete(groupPodLabels, base)
					delete(groupPorts, base)
				}
			}
		}
		group, ok := groups[base]
		if !ok {
			group = &DiscoveredCluster{
				BaseName:       base,
				Namespace:      namespace,
				MasterHTTPPort: 8080,
				HazelcastPort:  5801,
			}
			groups[base] = group
		}
		portBucket := groupPorts[base]
		if portBucket == nil {
			portBucket = &discoveredContainerPorts{}
			groupPorts[base] = portBucket
		}
		switch role {
		case "master":
			if group.Master == nil {
				group.Master = summary
				portBucket.master = ports
			}
		case "worker":
			if group.Worker == nil {
				group.Worker = summary
				portBucket.worker = ports
			}
		case "hybrid":
			if group.Hybrid == nil {
				group.Hybrid = summary
				group.HybridWorkloadName = summary.Name
				group.HybridWorkloadKind = summary.Kind
				group.HybridReplicas = summary.Replicas
				portBucket.hybrid = ports
			}
		}
		if merged := mergeLabelMaps(matchLabels, podLabels); len(merged) > 0 {
			groupPodLabels[base] = append(groupPodLabels[base], merged)
		}
		for _, set := range []map[string]string{labels, matchLabels, podLabels} {
			if code := strings.TrimSpace(set[LabelClusterCodeKey]); code != "" && groupCodes[base] == "" {
				groupCodes[base] = code
				break
			}
		}
		if selector := deriveLabelSelector(labels, matchLabels, podLabels); selector != "" {
			if group.LabelSelector == "" || strings.HasPrefix(selector, LabelClusterCodeKey+"=") {
				group.LabelSelector = selector
			}
		}
		if summary.Image != "" && (group.Image == "" || role == "master" || role == "hybrid") {
			group.Image = summary.Image
		}
		if ver := ExtractSemverFromImage(summary.Image); ver != "" {
			if group.Version == "" || role == "master" || role == "hybrid" {
				group.Version = ver
			}
		}
		if configMapName != "" && group.ConfigMapName == "" {
			group.ConfigMapName = configMapName
		}
	}

	for i := range stsList.Items {
		sts := &stsList.Items[i]
		var matchLabels map[string]string
		if sts.Spec.Selector != nil {
			matchLabels = sts.Spec.Selector.MatchLabels
		}
		if !isSeaTunnelWorkload(sts.Name, &sts.Spec.Template.Spec, sts.Labels, matchLabels, sts.Spec.Template.Labels) {
			continue
		}
		image := seaTunnelContainerImage(&sts.Spec.Template.Spec)
		replicas := int32(1)
		if sts.Spec.Replicas != nil {
			replicas = *sts.Spec.Replicas
		}
		addWorkload(&WorkloadSummary{
			Kind:          "StatefulSet",
			Name:          sts.Name,
			Replicas:      replicas,
			ReadyReplicas: sts.Status.ReadyReplicas,
			Image:         image,
		}, sts.Labels, matchLabels, sts.Spec.Template.Labels, &sts.Spec.Template.Spec)
	}
	for i := range deployList.Items {
		dep := &deployList.Items[i]
		var matchLabels map[string]string
		if dep.Spec.Selector != nil {
			matchLabels = dep.Spec.Selector.MatchLabels
		}
		if !isSeaTunnelWorkload(dep.Name, &dep.Spec.Template.Spec, dep.Labels, matchLabels, dep.Spec.Template.Labels) {
			continue
		}
		image := seaTunnelContainerImage(&dep.Spec.Template.Spec)
		replicas := int32(1)
		if dep.Spec.Replicas != nil {
			replicas = *dep.Spec.Replicas
		}
		addWorkload(&WorkloadSummary{
			Kind:          "Deployment",
			Name:          dep.Name,
			Replicas:      replicas,
			ReadyReplicas: dep.Status.ReadyReplicas,
			Image:         image,
		}, dep.Labels, matchLabels, dep.Spec.Template.Labels, &dep.Spec.Template.Spec)
	}

	matchedServices := make(map[string][]*corev1.Service, len(groups))
	for i := range svcList.Items {
		svc := &svcList.Items[i]
		if isJavaProxyService(svc) {
			continue
		}
		for base, group := range groups {
			if serviceBelongsToGroup(svc, base, group, groupCodes[base], groupPodLabels[base]) {
				group.Services = appendUniqueString(group.Services, svc.Name)
				matchedServices[base] = append(matchedServices[base], svc)
			}
		}
	}

	result := make([]*DiscoveredCluster, 0, len(groups))
	for base, group := range groups {
		if group.Master == nil && group.Worker == nil && group.Hybrid == nil {
			continue
		}
		if group.Master != nil || group.Worker != nil {
			group.DeploymentMode = "separated"
		} else {
			group.DeploymentMode = "hybrid"
		}
		svcs := matchedServices[base]
		sort.Slice(svcs, func(i, j int) bool { return svcs[i].Name < svcs[j].Name })
		if hzPort := extractHazelcastPort(svcs); hzPort > 0 {
			group.HazelcastPort = hzPort
		}
		var masterSvc *corev1.Service
		bestRank := 0
		for _, svc := range svcs {
			rank := masterServiceRank(svc, base, group)
			if rank > bestRank {
				bestRank = rank
				masterSvc = svc
			}
		}
		if masterSvc == nil && len(svcs) == 1 {
			if httpPort, nodePort := extractMasterServicePorts(svcs[0]); httpPort > 0 || nodePort > 0 {
				masterSvc = svcs[0]
			}
		}
		hasServiceHTTPPort := false
		if masterSvc != nil {
			group.MasterServiceName = masterSvc.Name
			httpPort, nodePort := extractMasterServicePorts(masterSvc)
			if httpPort > 0 {
				group.MasterHTTPPort = httpPort
				hasServiceHTTPPort = true
			}
			if nodePort > 0 {
				group.MasterNodePort = nodePort
			}
			svcType := string(masterSvc.Spec.Type)
			if svcType == "" {
				if nodePort > 0 {
					svcType = string(corev1.ServiceTypeNodePort)
				} else {
					svcType = string(corev1.ServiceTypeClusterIP)
				}
			}
			group.MasterServiceType = svcType
		}
		inferDiscoveredMetricsConfig(ctx, clientset, namespace, group, groupPorts[base], hasServiceHTTPPort)
		sort.Strings(group.Services)
		if group.Services == nil {
			group.Services = []string{}
		}
		result = append(result, group)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].BaseName < result[j].BaseName })
	return result, nil
}

func configMapNameFromPodSpec(spec *corev1.PodSpec) string {
	if spec == nil {
		return ""
	}
	for _, vol := range spec.Volumes {
		if vol.ConfigMap != nil && strings.Contains(vol.ConfigMap.Name, "config") {
			return vol.ConfigMap.Name
		}
	}
	for _, vol := range spec.Volumes {
		if vol.ConfigMap != nil {
			return vol.ConfigMap.Name
		}
	}
	return ""
}

func appendUniqueString(list []string, value string) []string {
	for _, item := range list {
		if item == value {
			return list
		}
	}
	return append(list, value)
}

type discoveredContainerPorts struct {
	master []corev1.ContainerPort
	worker []corev1.ContainerPort
	hybrid []corev1.ContainerPort
}

func seaTunnelContainerPorts(spec *corev1.PodSpec) []corev1.ContainerPort {
	if spec == nil || len(spec.Containers) == 0 {
		return nil
	}
	for _, c := range spec.Containers {
		if isSeaTunnelImage(c.Image) {
			return c.Ports
		}
	}
	return spec.Containers[0].Ports
}

func extractContainerHTTPPort(ports []corev1.ContainerPort) int {
	for _, p := range ports {
		lowerName := strings.ToLower(strings.TrimSpace(p.Name))
		if strings.Contains(lowerName, "http") || lowerName == "rest" || lowerName == "api" || lowerName == "metrics" {
			if p.ContainerPort > 0 {
				return int(p.ContainerPort)
			}
		}
	}
	for _, p := range ports {
		if p.ContainerPort == 8080 {
			return 8080
		}
	}
	return 0
}

func extractContainerHazelcastPort(ports []corev1.ContainerPort, fallback int) int {
	for _, p := range ports {
		lowerName := strings.ToLower(strings.TrimSpace(p.Name))
		if strings.Contains(lowerName, "hazelcast") || p.ContainerPort == 5801 || p.ContainerPort == 5802 {
			if p.ContainerPort > 0 {
				return int(p.ContainerPort)
			}
		}
	}
	return fallback
}

func parseSeatunnelHTTPConfig(raw string) (enabledSet bool, enabled bool, port int) {
	if strings.TrimSpace(raw) == "" {
		return false, false, 0
	}
	var doc struct {
		Seatunnel struct {
			Engine struct {
				HTTP struct {
					EnableHTTP *bool `yaml:"enable-http"`
					Port       int   `yaml:"port"`
				} `yaml:"http"`
			} `yaml:"engine"`
		} `yaml:"seatunnel"`
	}
	if err := yaml.Unmarshal([]byte(raw), &doc); err != nil {
		return false, false, 0
	}
	if doc.Seatunnel.Engine.HTTP.EnableHTTP != nil {
		enabledSet = true
		enabled = *doc.Seatunnel.Engine.HTTP.EnableHTTP
	}
	if doc.Seatunnel.Engine.HTTP.Port > 0 {
		port = doc.Seatunnel.Engine.HTTP.Port
	}
	return enabledSet, enabled, port
}

func parseHazelcastMetricsConfig(raw string) (restEnabled bool, port int) {
	if strings.TrimSpace(raw) == "" {
		return false, 0
	}
	var doc struct {
		Hazelcast struct {
			Network struct {
				RestAPI struct {
					Enabled *bool `yaml:"enabled"`
				} `yaml:"rest-api"`
				Port struct {
					Port int `yaml:"port"`
				} `yaml:"port"`
			} `yaml:"network"`
		} `yaml:"hazelcast"`
	}
	if err := yaml.Unmarshal([]byte(raw), &doc); err != nil {
		return false, 0
	}
	if doc.Hazelcast.Network.RestAPI.Enabled != nil {
		restEnabled = *doc.Hazelcast.Network.RestAPI.Enabled
	}
	if doc.Hazelcast.Network.Port.Port > 0 {
		port = doc.Hazelcast.Network.Port.Port
	}
	return restEnabled, port
}

func inferDiscoveredMetricsConfig(
	ctx context.Context,
	clientset kubernetes.Interface,
	namespace string,
	group *DiscoveredCluster,
	ports *discoveredContainerPorts,
	hasServiceHTTPPort bool,
) {
	if group == nil {
		return
	}
	var masterOrHybridPorts, workerPorts []corev1.ContainerPort
	if ports != nil {
		if group.DeploymentMode == "hybrid" && len(ports.hybrid) > 0 {
			masterOrHybridPorts = ports.hybrid
		} else {
			masterOrHybridPorts = ports.master
		}
		workerPorts = ports.worker
	}

	var cmData map[string]string
	if clientset != nil && strings.TrimSpace(group.ConfigMapName) != "" {
		if cm, err := clientset.CoreV1().ConfigMaps(namespace).Get(ctx, group.ConfigMapName, metav1.GetOptions{}); err == nil && cm != nil {
			cmData = cm.Data
		}
	}

	if len(cmData) > 0 {
		httpSet, httpEnabled, stHTTPPort := parseSeatunnelHTTPConfig(cmData["seatunnel.yaml"])
		masterRaw := cmData["hazelcast-master.yaml"]
		if strings.TrimSpace(masterRaw) == "" {
			masterRaw = cmData["hazelcast.yaml"]
		}
		masterRestEnabled, masterHzPort := parseHazelcastMetricsConfig(masterRaw)
		workerRaw := cmData["hazelcast-worker.yaml"]
		workerRestEnabled, workerHzPort := parseHazelcastMetricsConfig(workerRaw)

		if httpSet && httpEnabled {
			httpPort := stHTTPPort
			if httpPort <= 0 {
				httpPort = group.MasterHTTPPort
			}
			if httpPort <= 0 {
				httpPort = 8080
			}
			if stHTTPPort > 0 && (!hasServiceHTTPPort || group.MasterHTTPPort == 8080) {
				group.MasterHTTPPort = stHTTPPort
			}
			group.MetricsPath = "/metrics"
			group.MetricsPort = httpPort
			group.WorkerMetricsPort = httpPort
			return
		}
		if masterRestEnabled || workerRestEnabled {
			if masterHzPort <= 0 {
				masterHzPort = extractContainerHazelcastPort(masterOrHybridPorts, group.HazelcastPort)
			}
			if masterHzPort <= 0 {
				masterHzPort = 5801
			}
			group.HazelcastPort = masterHzPort
			group.MetricsPath = "/hazelcast/rest/instance/metrics"
			group.MetricsPort = masterHzPort
			if group.DeploymentMode == "separated" {
				if workerHzPort <= 0 {
					workerHzPort = extractContainerHazelcastPort(workerPorts, 0)
				}
				if workerHzPort <= 0 {
					if strings.TrimSpace(workerRaw) != "" {
						workerHzPort = 5802
					} else {
						workerHzPort = masterHzPort
					}
				}
				group.WorkerMetricsPort = workerHzPort
			} else {
				group.WorkerMetricsPort = masterHzPort
			}
			return
		}
	}

	masterHTTP := extractContainerHTTPPort(masterOrHybridPorts)
	masterHz := extractContainerHazelcastPort(masterOrHybridPorts, 0)
	workerHz := extractContainerHazelcastPort(workerPorts, 0)
	if !hasServiceHTTPPort && masterHTTP == 0 && masterHz > 0 && workerHz > 0 && workerHz != masterHz {
		group.HazelcastPort = masterHz
		group.MetricsPath = "/hazelcast/rest/instance/metrics"
		group.MetricsPort = masterHz
		group.WorkerMetricsPort = workerHz
		return
	}

	port := group.MasterHTTPPort
	if port <= 0 {
		port = masterHTTP
	}
	if port <= 0 {
		port = 8080
	}
	group.MetricsPath = "/metrics"
	group.MetricsPort = port
	group.WorkerMetricsPort = port
}

var _ = appsv1.SchemeGroupVersion
