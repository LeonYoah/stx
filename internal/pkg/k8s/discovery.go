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

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type WorkloadSummary struct {
	Kind          string `json:"kind"`
	Name          string `json:"name"`
	Replicas      int32  `json:"replicas"`
	ReadyReplicas int32  `json:"ready_replicas"`
	Image         string `json:"image"`
}

type DiscoveredCluster struct {
	BaseName          string           `json:"base_name"`
	Namespace         string           `json:"namespace"`
	Version           string           `json:"version,omitempty"`
	Master            *WorkloadSummary `json:"master,omitempty"`
	Worker            *WorkloadSummary `json:"worker,omitempty"`
	Services          []string         `json:"services"`
	MasterServiceType string           `json:"master_service_type,omitempty"`
	MasterNodePort    int              `json:"master_node_port,omitempty"`
	ConfigMapName     string           `json:"configmap_name,omitempty"`
	LabelSelector     string           `json:"label_selector,omitempty"`
	MasterHTTPPort    int              `json:"master_http_port"`
	HazelcastPort     int              `json:"hazelcast_port"`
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

func workloadRole(name string) string {
	lower := strings.ToLower(name)
	if strings.HasSuffix(lower, "-master") || strings.Contains(lower, "master") {
		return "master"
	}
	if strings.HasSuffix(lower, "-worker") || strings.Contains(lower, "worker") {
		return "worker"
	}
	return ""
}

func baseNameOf(name, role string) string {
	lower := strings.ToLower(name)
	switch role {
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

func deriveLabelSelector(labels, matchLabels map[string]string) string {
	if code := strings.TrimSpace(labels[LabelClusterCodeKey]); code != "" {
		return LabelClusterCodeKey + "=" + code
	}
	if code := strings.TrimSpace(matchLabels[LabelClusterCodeKey]); code != "" {
		return LabelClusterCodeKey + "=" + code
	}
	if instance := strings.TrimSpace(labels["app.kubernetes.io/instance"]); instance != "" {
		return "app.kubernetes.io/instance=" + instance
	}
	if instance := strings.TrimSpace(matchLabels["app.kubernetes.io/instance"]); instance != "" {
		return "app.kubernetes.io/instance=" + instance
	}
	return formatMatchLabelsSelector(matchLabels)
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

func serviceBelongsToGroup(svc *corev1.Service, base string, group *DiscoveredCluster, groupCode string) bool {
	if svc == nil || isJavaProxyService(svc) {
		return false
	}
	svcCode := strings.TrimSpace(svc.Labels[LabelClusterCodeKey])
	if svcCode != "" && groupCode != "" {
		return svcCode == groupCode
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
	return false
}

func masterServiceRank(svc *corev1.Service, base string, group *DiscoveredCluster) int {
	if svc == nil {
		return 0
	}
	component := strings.ToLower(strings.TrimSpace(svc.Labels[LabelComponentKey]))
	if component == "master-service" || component == "master" {
		return 4
	}
	if group.Master != nil && svc.Name == group.Master.Name {
		return 3
	}
	if svc.Name == base+"-master" {
		return 2
	}
	if strings.Contains(strings.ToLower(svc.Name), "master") {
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
	addWorkload := func(_ string, summary *WorkloadSummary, labels, matchLabels map[string]string) {
		role := workloadRole(summary.Name)
		if role == "" {
			return
		}
		base := baseNameOf(summary.Name, role)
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
		if role == "master" && group.Master == nil {
			group.Master = summary
		}
		if role == "worker" && group.Worker == nil {
			group.Worker = summary
		}
		if code := strings.TrimSpace(labels[LabelClusterCodeKey]); code != "" && groupCodes[base] == "" {
			groupCodes[base] = code
		} else if code := strings.TrimSpace(matchLabels[LabelClusterCodeKey]); code != "" && groupCodes[base] == "" {
			groupCodes[base] = code
		}
		if selector := deriveLabelSelector(labels, matchLabels); selector != "" {
			if group.LabelSelector == "" || strings.HasPrefix(selector, LabelClusterCodeKey+"=") {
				group.LabelSelector = selector
			}
		}
		if ver := ExtractSemverFromImage(summary.Image); ver != "" {
			if group.Version == "" || role == "master" {
				group.Version = ver
			}
		}
	}

	for i := range stsList.Items {
		sts := &stsList.Items[i]
		image := firstContainerImage(&sts.Spec.Template.Spec)
		if !isSeaTunnelImage(image) {
			continue
		}
		replicas := int32(1)
		if sts.Spec.Replicas != nil {
			replicas = *sts.Spec.Replicas
		}
		var matchLabels map[string]string
		if sts.Spec.Selector != nil {
			matchLabels = sts.Spec.Selector.MatchLabels
		}
		addWorkload("StatefulSet", &WorkloadSummary{
			Kind:          "StatefulSet",
			Name:          sts.Name,
			Replicas:      replicas,
			ReadyReplicas: sts.Status.ReadyReplicas,
			Image:         image,
		}, sts.Labels, matchLabels)
		if cm := configMapNameFromPodSpec(&sts.Spec.Template.Spec); cm != "" {
			base := baseNameOf(sts.Name, workloadRole(sts.Name))
			if group, ok := groups[base]; ok && group.ConfigMapName == "" {
				group.ConfigMapName = cm
			}
		}
	}
	for i := range deployList.Items {
		dep := &deployList.Items[i]
		image := firstContainerImage(&dep.Spec.Template.Spec)
		if !isSeaTunnelImage(image) {
			continue
		}
		replicas := int32(1)
		if dep.Spec.Replicas != nil {
			replicas = *dep.Spec.Replicas
		}
		var matchLabels map[string]string
		if dep.Spec.Selector != nil {
			matchLabels = dep.Spec.Selector.MatchLabels
		}
		addWorkload("Deployment", &WorkloadSummary{
			Kind:          "Deployment",
			Name:          dep.Name,
			Replicas:      replicas,
			ReadyReplicas: dep.Status.ReadyReplicas,
			Image:         image,
		}, dep.Labels, matchLabels)
		if cm := configMapNameFromPodSpec(&dep.Spec.Template.Spec); cm != "" {
			base := baseNameOf(dep.Name, workloadRole(dep.Name))
			if group, ok := groups[base]; ok && group.ConfigMapName == "" {
				group.ConfigMapName = cm
			}
		}
	}

	matchedServices := make(map[string][]*corev1.Service, len(groups))
	for i := range svcList.Items {
		svc := &svcList.Items[i]
		if isJavaProxyService(svc) {
			continue
		}
		for base, group := range groups {
			if serviceBelongsToGroup(svc, base, group, groupCodes[base]) {
				group.Services = appendUniqueString(group.Services, svc.Name)
				matchedServices[base] = append(matchedServices[base], svc)
			}
		}
	}

	result := make([]*DiscoveredCluster, 0, len(groups))
	for base, group := range groups {
		if group.Master == nil && group.Worker == nil {
			continue
		}
		svcs := matchedServices[base]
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
		if masterSvc != nil {
			httpPort, nodePort := extractMasterServicePorts(masterSvc)
			if httpPort > 0 {
				group.MasterHTTPPort = httpPort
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
		sort.Strings(group.Services)
		if group.Services == nil {
			group.Services = []string{}
		}
		result = append(result, group)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].BaseName < result[j].BaseName })
	return result, nil
}

func firstContainerImage(spec *corev1.PodSpec) string {
	if spec == nil || len(spec.Containers) == 0 {
		return ""
	}
	return spec.Containers[0].Image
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

var _ = appsv1.SchemeGroupVersion
