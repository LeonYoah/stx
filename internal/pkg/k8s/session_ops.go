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
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/util/retry"
)

type PodTerminationInfo struct {
	Reason     string    `json:"reason,omitempty"`
	ExitCode   int32     `json:"exit_code"`
	FinishedAt time.Time `json:"finished_at,omitempty"`
}

type PodContainerResources struct {
	CPURequest    string `json:"cpu_request,omitempty"`
	CPULimit      string `json:"cpu_limit,omitempty"`
	MemoryRequest string `json:"memory_request,omitempty"`
	MemoryLimit   string `json:"memory_limit,omitempty"`
}

type PodContainerInfo struct {
	Name      string                `json:"name"`
	Image     string                `json:"image,omitempty"`
	Resources PodContainerResources `json:"resources,omitempty"`
}

type PodContainerStatusInfo struct {
	Name           string              `json:"name"`
	Ready          bool                `json:"ready"`
	RestartCount   int32               `json:"restart_count"`
	WaitingReason  string              `json:"waiting_reason,omitempty"`
	Terminated     *PodTerminationInfo `json:"terminated,omitempty"`
	LastTerminated *PodTerminationInfo `json:"last_terminated,omitempty"`
}

type PodInfo struct {
	Name                  string                   `json:"name"`
	Role                  string                   `json:"role"`
	Ready                 bool                     `json:"ready"`
	Phase                 string                   `json:"phase"`
	PodIP                 string                   `json:"pod_ip"`
	NodeName              string                   `json:"node_name"`
	StartedAt             time.Time                `json:"started_at,omitempty"`
	Restarts              int32                    `json:"restarts"`
	WaitingReason         string                   `json:"waiting_reason,omitempty"`
	WorkloadKind          string                   `json:"workload_kind"`
	WorkloadName          string                   `json:"workload_name"`
	PodReason             string                   `json:"pod_reason,omitempty"`
	DeletionTimestamp     *time.Time               `json:"deletion_timestamp,omitempty"`
	MainContainerName     string                   `json:"main_container_name,omitempty"`
	Containers            []PodContainerInfo       `json:"containers,omitempty"`
	ContainerStatuses     []PodContainerStatusInfo `json:"container_statuses,omitempty"`
	InitContainerStatuses []PodContainerStatusInfo `json:"init_container_statuses,omitempty"`
	Terminated            *PodTerminationInfo      `json:"terminated,omitempty"`
	LastTerminated        *PodTerminationInfo      `json:"last_terminated,omitempty"`
}

func (s *SessionManager) ListPodsByLabel(ctx context.Context, cfg *SessionConfig, labelSelector string) ([]*PodInfo, error) {
	clientset, err := s.manager.Clientset(ctx, cfg.HostID)
	if err != nil {
		return nil, err
	}
	list, err := clientset.CoreV1().Pods(cfg.Namespace).List(ctx, metav1.ListOptions{LabelSelector: labelSelector})
	if err != nil {
		return nil, fmt.Errorf("k8s: list pods failed: %w", err)
	}
	infos := make([]*PodInfo, 0, len(list.Items))
	for i := range list.Items {
		infos = append(infos, podToInfo(&list.Items[i]))
	}
	return infos, nil
}

func hybridWorkloadKindFor(cfg *SessionConfig) string {
	if cfg != nil && strings.EqualFold(strings.TrimSpace(cfg.MasterWorkloadKind), "Deployment") {
		return "Deployment"
	}
	return "StatefulSet"
}

func workloadTargetForRole(cfg *SessionConfig, role string) (string, string) {
	if cfg.IsHybrid() {
		return hybridWorkloadKindFor(cfg), cfg.HybridWorkloadName
	}
	if role == "master" {
		return cfg.MasterWorkloadKind, cfg.MasterWorkloadName
	}
	return cfg.WorkerWorkloadKind, cfg.WorkerWorkloadName
}

func podTerminationInfo(state *corev1.ContainerStateTerminated) *PodTerminationInfo {
	if state == nil {
		return nil
	}
	out := &PodTerminationInfo{
		Reason:   strings.TrimSpace(state.Reason),
		ExitCode: state.ExitCode,
	}
	if !state.FinishedAt.IsZero() {
		out.FinishedAt = state.FinishedAt.Time.UTC()
	}
	return out
}

func podContainerStatusInfo(status corev1.ContainerStatus) PodContainerStatusInfo {
	out := PodContainerStatusInfo{
		Name:         status.Name,
		Ready:        status.Ready,
		RestartCount: status.RestartCount,
	}
	if status.State.Waiting != nil {
		out.WaitingReason = strings.TrimSpace(status.State.Waiting.Reason)
	}
	out.Terminated = podTerminationInfo(status.State.Terminated)
	out.LastTerminated = podTerminationInfo(status.LastTerminationState.Terminated)
	return out
}

func podContainerResources(resources corev1.ResourceRequirements) PodContainerResources {
	out := PodContainerResources{}
	if quantity, ok := resources.Requests[corev1.ResourceCPU]; ok {
		out.CPURequest = quantity.String()
	}
	if quantity, ok := resources.Limits[corev1.ResourceCPU]; ok {
		out.CPULimit = quantity.String()
	}
	if quantity, ok := resources.Requests[corev1.ResourceMemory]; ok {
		out.MemoryRequest = quantity.String()
	}
	if quantity, ok := resources.Limits[corev1.ResourceMemory]; ok {
		out.MemoryLimit = quantity.String()
	}
	return out
}

func isMainBusinessContainer(container corev1.Container, workloadName string) bool {
	name := strings.TrimSpace(container.Name)
	if name == strings.TrimSpace(workloadName) || name == AppContainerName || name == "stx-java-proxy" {
		return true
	}
	command := strings.ToLower(strings.Join(append(append([]string{}, container.Command...), container.Args...), " "))
	return strings.Contains(command, "seatunnel-cluster.sh") || strings.Contains(command, "seatunnel")
}

func selectMainPodContainerName(pod *corev1.Pod, workloadName string) string {
	if pod == nil || len(pod.Spec.Containers) == 0 {
		return ""
	}
	for _, container := range pod.Spec.Containers {
		if isMainBusinessContainer(container, workloadName) {
			return container.Name
		}
	}
	return pod.Spec.Containers[0].Name
}

func podToInfo(pod *corev1.Pod) *PodInfo {
	info := &PodInfo{
		Name:      pod.Name,
		Phase:     string(pod.Status.Phase),
		PodIP:     pod.Status.PodIP,
		NodeName:  pod.Spec.NodeName,
		PodReason: strings.TrimSpace(pod.Status.Reason),
	}
	if pod.DeletionTimestamp != nil {
		deletedAt := pod.DeletionTimestamp.Time.UTC()
		info.DeletionTimestamp = &deletedAt
	}
	for _, cond := range pod.Status.Conditions {
		if cond.Type == corev1.PodReady && cond.Status == corev1.ConditionTrue {
			info.Ready = true
		}
	}
	if pod.Status.StartTime != nil {
		info.StartedAt = pod.Status.StartTime.Time
	}
	for _, container := range pod.Spec.Containers {
		info.Containers = append(info.Containers, PodContainerInfo{
			Name:      container.Name,
			Image:     container.Image,
			Resources: podContainerResources(container.Resources),
		})
	}
	for _, cs := range pod.Status.ContainerStatuses {
		status := podContainerStatusInfo(cs)
		info.ContainerStatuses = append(info.ContainerStatuses, status)
		info.Restarts += cs.RestartCount

		if status.WaitingReason != "" {
			if info.WaitingReason == "" {
				info.WaitingReason = status.WaitingReason
			} else if !strings.Contains(info.WaitingReason, status.WaitingReason) {
				info.WaitingReason += ";" + status.WaitingReason
			}
		}
		if info.Terminated == nil && status.Terminated != nil {
			info.Terminated = status.Terminated
		}
		if info.LastTerminated == nil && status.LastTerminated != nil {
			info.LastTerminated = status.LastTerminated
		}
	}
	for _, cs := range pod.Status.InitContainerStatuses {
		status := podContainerStatusInfo(cs)
		info.InitContainerStatuses = append(info.InitContainerStatuses, status)
		if info.Terminated == nil && status.Terminated != nil {
			info.Terminated = status.Terminated
		}
		if info.LastTerminated == nil && status.LastTerminated != nil {
			info.LastTerminated = status.LastTerminated
		}
	}
	for _, ref := range pod.OwnerReferences {
		info.WorkloadKind = ref.Kind
		info.WorkloadName = ref.Name
		if ref.Kind == "StatefulSet" || ref.Kind == "ReplicaSet" {
			break
		}
	}
	info.MainContainerName = selectMainPodContainerName(pod, info.WorkloadName)

	if strings.Contains(info.WorkloadName, "-hybrid") || pod.Labels[LabelComponentKey] == "hybrid" {
		info.Role = "hybrid"
	} else if strings.Contains(info.WorkloadName, "-master") {
		info.Role = "master"
	} else if strings.Contains(info.WorkloadName, "-worker") {
		info.Role = "worker"
	}
	return info
}

func (s *SessionManager) SessionPods(ctx context.Context, cfg *SessionConfig, clusterCode string) ([]*PodInfo, error) {
	selector := cfg.LabelSelector
	if strings.TrimSpace(selector) == "" {
		selector = LabelClusterCodeKey + "=" + clusterCode
	}
	pods, err := s.ListPodsByLabel(ctx, cfg, selector)
	if err != nil {
		return nil, err
	}
	engineOnly := pods[:0]
	for _, pod := range pods {
		if pod.WorkloadKind == "Deployment" && strings.HasPrefix(pod.WorkloadName, "stx-java-proxy-") {
			continue
		}
		if strings.HasPrefix(pod.Name, "stx-java-proxy-") {
			continue
		}
		engineOnly = append(engineOnly, pod)
	}
	pods = engineOnly

	type expectedWorkload struct {
		kind string
		name string
	}

	usesDeployment := strings.EqualFold(cfg.MasterWorkloadKind, "Deployment") || (!cfg.IsHybrid() && strings.EqualFold(cfg.WorkerWorkloadKind, "Deployment"))
	resolveReplicaSetOwners := func(clientset kubernetes.Interface) error {
		if !usesDeployment {
			return nil
		}
		replicaSetNames := map[string]struct{}{}
		for _, pod := range pods {
			if pod.WorkloadKind == "ReplicaSet" && pod.WorkloadName != "" {
				replicaSetNames[pod.WorkloadName] = struct{}{}
			}
		}
		deploymentByReplicaSet := map[string]string{}
		for name := range replicaSetNames {
			rs, rsErr := clientset.AppsV1().ReplicaSets(cfg.Namespace).Get(ctx, name, metav1.GetOptions{})
			if apierrors.IsNotFound(rsErr) {
				continue
			}
			if rsErr != nil {
				return fmt.Errorf("k8s: get replicaset %q failed: %w", name, rsErr)
			}
			for _, ref := range rs.OwnerReferences {
				if ref.Kind == "Deployment" {
					deploymentByReplicaSet[name] = ref.Name
					break
				}
			}
		}
		for _, pod := range pods {
			if pod.WorkloadKind == "ReplicaSet" {
				if deployName, ok := deploymentByReplicaSet[pod.WorkloadName]; ok {
					pod.WorkloadKind = "Deployment"
					pod.WorkloadName = deployName
				}
			}
		}
		return nil
	}

	expectedWorkloads := make([]expectedWorkload, 0, 2)
	if cfg.IsHybrid() {
		if cfg.HybridWorkloadName != "" {
			expectedWorkloads = append(expectedWorkloads, expectedWorkload{kind: hybridWorkloadKindFor(cfg), name: cfg.HybridWorkloadName})
		}
	} else {
		if cfg.MasterWorkloadName != "" {
			expectedWorkloads = append(expectedWorkloads, expectedWorkload{kind: cfg.MasterWorkloadKind, name: cfg.MasterWorkloadName})
		}
		if cfg.WorkerWorkloadName != "" {
			expectedWorkloads = append(expectedWorkloads, expectedWorkload{kind: cfg.WorkerWorkloadKind, name: cfg.WorkerWorkloadName})
		}
	}
	coveredWorkloads := make(map[string]bool, len(pods))
	for _, pod := range pods {
		if pod.WorkloadName != "" {
			coveredWorkloads[pod.WorkloadName] = true
		}
	}
	missingExpectedWorkload := false
	for _, wl := range expectedWorkloads {
		if !coveredWorkloads[wl.name] {
			missingExpectedWorkload = true
			break
		}
	}

	if usesDeployment || missingExpectedWorkload {
		clientset, clientErr := s.manager.Clientset(ctx, cfg.HostID)
		if clientErr != nil {
			return nil, clientErr
		}
		if err := resolveReplicaSetOwners(clientset); err != nil {
			return nil, err
		}
	}

	if cfg.ManagementSource == ManagementSourceAdopted && len(expectedWorkloads) > 0 && missingExpectedWorkload {
		clientset, err := s.manager.Clientset(ctx, cfg.HostID)
		if err != nil {
			return nil, err
		}
		seen := map[string]bool{}
		for _, pod := range pods {
			seen[pod.Name] = true
		}
		for _, workload := range expectedWorkloads {
			if coveredWorkloads[workload.name] {
				continue
			}
			var selector *metav1.LabelSelector
			switch workload.kind {
			case "Deployment":
				deployment, getErr := clientset.AppsV1().Deployments(cfg.Namespace).Get(ctx, workload.name, metav1.GetOptions{})
				if apierrors.IsNotFound(getErr) {
					continue
				}
				if getErr != nil {
					return nil, fmt.Errorf("k8s: get deployment %q failed: %w", workload.name, getErr)
				}
				selector = deployment.Spec.Selector
			case "StatefulSet", "":
				statefulSet, getErr := clientset.AppsV1().StatefulSets(cfg.Namespace).Get(ctx, workload.name, metav1.GetOptions{})
				if apierrors.IsNotFound(getErr) {
					continue
				}
				if getErr != nil {
					return nil, fmt.Errorf("k8s: get statefulset %q failed: %w", workload.name, getErr)
				}
				selector = statefulSet.Spec.Selector
			default:
				continue
			}
			if selector == nil {
				continue
			}
			list, listErr := clientset.CoreV1().Pods(cfg.Namespace).List(ctx, metav1.ListOptions{LabelSelector: metav1.FormatLabelSelector(selector)})
			if listErr != nil {
				return nil, fmt.Errorf("k8s: list pods for workload %q failed: %w", workload.name, listErr)
			}
			for i := range list.Items {
				info := podToInfo(&list.Items[i])
				if info.WorkloadKind == "ReplicaSet" {
					rs, rsErr := clientset.AppsV1().ReplicaSets(cfg.Namespace).Get(ctx, info.WorkloadName, metav1.GetOptions{})
					if rsErr == nil {
						for _, ref := range rs.OwnerReferences {
							if ref.Kind == "Deployment" {
								info.WorkloadKind = "Deployment"
								info.WorkloadName = ref.Name
								break
							}
						}
					}
				}
				if info.WorkloadName == workload.name && !seen[info.Name] {
					pods = append(pods, info)
					seen[info.Name] = true
				}
			}
		}
	}
	for _, pod := range pods {
		if cfg.HybridWorkloadName != "" && pod.WorkloadName == cfg.HybridWorkloadName {
			pod.Role = "hybrid"
		}
		if pod.WorkloadName == cfg.MasterWorkloadName {
			pod.Role = "master"
		}
		if pod.WorkloadName == cfg.WorkerWorkloadName {
			pod.Role = "worker"
		}
	}
	sort.Slice(pods, func(i, j int) bool { return pods[i].Name < pods[j].Name })
	return pods, nil
}

func (s *SessionManager) SessionProxyPods(ctx context.Context, cfg *SessionConfig, clusterCode string) ([]*PodInfo, error) {
	if cfg == nil {
		return nil, fmt.Errorf("k8s: session config is required")
	}
	selector := LabelClusterCodeKey + "=" + clusterCode + "," + LabelComponentKey + "=stx-java-proxy"
	pods, err := s.ListPodsByLabel(ctx, cfg, selector)
	if err != nil {
		return nil, err
	}
	for _, pod := range pods {
		if pod != nil {
			pod.Role = "stx-java-proxy"
		}
	}
	return pods, nil
}

func (s *SessionManager) Scale(ctx context.Context, cfg *SessionConfig, role string, replicas int) error {
	if replicas < 0 {
		return fmt.Errorf("k8s: replicas must be >= 0, got %d", replicas)
	}
	clientset, err := s.manager.Clientset(ctx, cfg.HostID)
	if err != nil {
		return err
	}
	kind, name := workloadTargetForRole(cfg, role)
	if name == "" {
		return fmt.Errorf("k8s: %s workload name is empty", role)
	}
	patch := []byte(fmt.Sprintf(`{"spec":{"replicas":%d}}`, replicas))
	switch kind {
	case "StatefulSet", "":
		if _, err := clientset.AppsV1().StatefulSets(cfg.Namespace).Patch(ctx, name, types.MergePatchType, patch, metav1.PatchOptions{}); err != nil {
			return fmt.Errorf("k8s: scale statefulset %q failed: %w", name, err)
		}
	case "Deployment":
		if _, err := clientset.AppsV1().Deployments(cfg.Namespace).Patch(ctx, name, types.MergePatchType, patch, metav1.PatchOptions{}); err != nil {
			return fmt.Errorf("k8s: scale deployment %q failed: %w", name, err)
		}
	default:
		return fmt.Errorf("k8s: unsupported workload kind %q for scale", kind)
	}
	return nil
}

func (s *SessionManager) GetReplicas(ctx context.Context, cfg *SessionConfig, role string) (int, error) {
	clientset, err := s.manager.Clientset(ctx, cfg.HostID)
	if err != nil {
		return 0, err
	}
	kind, name := workloadTargetForRole(cfg, role)
	if strings.TrimSpace(name) == "" {
		return 0, fmt.Errorf("k8s: %s workload name is empty", role)
	}
	switch kind {
	case "StatefulSet", "":
		sts, err := clientset.AppsV1().StatefulSets(cfg.Namespace).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return 0, err
		}
		if sts.Spec.Replicas == nil {
			return 1, nil
		}
		return int(*sts.Spec.Replicas), nil
	case "Deployment":
		dep, err := clientset.AppsV1().Deployments(cfg.Namespace).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return 0, err
		}
		if dep.Spec.Replicas == nil {
			return 1, nil
		}
		return int(*dep.Spec.Replicas), nil
	default:
		return 0, fmt.Errorf("k8s: unsupported workload kind %q", kind)
	}
}

func (s *SessionManager) RolloutRestart(ctx context.Context, cfg *SessionConfig, role string) error {
	clientset, err := s.manager.Clientset(ctx, cfg.HostID)
	if err != nil {
		return err
	}
	targets := []struct{ kind, name string }{}
	if cfg.IsHybrid() {
		targets = append(targets, struct{ kind, name string }{hybridWorkloadKindFor(cfg), cfg.HybridWorkloadName})
	} else {
		if role == "" || role == "master" {
			targets = append(targets, struct{ kind, name string }{cfg.MasterWorkloadKind, cfg.MasterWorkloadName})
		}
		if role == "" || role == "worker" {
			targets = append(targets, struct{ kind, name string }{cfg.WorkerWorkloadKind, cfg.WorkerWorkloadName})
		}
	}
	restartedAt := time.Now().UTC().Format(time.RFC3339)
	patch := []byte(fmt.Sprintf(`{"spec":{"template":{"metadata":{"annotations":{"kubectl.kubernetes.io/restartedAt":%q}}}}}`, restartedAt))
	for _, target := range targets {
		if target.name == "" {
			continue
		}
		switch target.kind {
		case "StatefulSet", "":
			if _, err := clientset.AppsV1().StatefulSets(cfg.Namespace).Patch(ctx, target.name, types.MergePatchType, patch, metav1.PatchOptions{}); err != nil {
				return fmt.Errorf("k8s: rollout restart statefulset %q failed: %w", target.name, err)
			}
		case "Deployment":
			if _, err := clientset.AppsV1().Deployments(cfg.Namespace).Patch(ctx, target.name, types.MergePatchType, patch, metav1.PatchOptions{}); err != nil {
				return fmt.Errorf("k8s: rollout restart deployment %q failed: %w", target.name, err)
			}
		default:
			return fmt.Errorf("k8s: unsupported workload kind %q for rollout restart", target.kind)
		}
	}
	return nil
}

func (s *SessionManager) UpgradeImage(ctx context.Context, cfg *SessionConfig, image string) error {
	if strings.TrimSpace(image) == "" {
		return fmt.Errorf("k8s: image is required")
	}
	clientset, err := s.manager.Clientset(ctx, cfg.HostID)
	if err != nil {
		return err
	}
	upgradeTargets := []struct{ kind, name string }{
		{cfg.MasterWorkloadKind, cfg.MasterWorkloadName},
		{cfg.WorkerWorkloadKind, cfg.WorkerWorkloadName},
	}
	if cfg.IsHybrid() {
		upgradeTargets = []struct{ kind, name string }{{hybridWorkloadKindFor(cfg), cfg.HybridWorkloadName}}
	}
	for _, target := range upgradeTargets {
		if target.name == "" {
			continue
		}
		if err := patchWorkloadImage(ctx, clientset, cfg.Namespace, target.kind, target.name, image); err != nil {
			return err
		}

		if len(cfg.ImagePullSecrets) > 0 {
			if err := patchWorkloadImagePullSecrets(ctx, clientset, cfg.Namespace, target.kind, target.name, cfg.ImagePullSecrets); err != nil {
				return err
			}
		}
	}
	return nil
}

func patchWorkloadImagePullSecrets(ctx context.Context, clientset kubernetes.Interface, ns, kind, name string, secrets []string) error {
	if len(secrets) == 0 {
		return nil
	}
	items := make([]string, 0, len(secrets))
	for _, secret := range secrets {
		if strings.TrimSpace(secret) != "" {
			items = append(items, fmt.Sprintf(`{"name":%q}`, secret))
		}
	}
	if len(items) == 0 {
		return nil
	}
	patch := []byte(fmt.Sprintf(`{"spec":{"template":{"spec":{"imagePullSecrets":%s}}}}`, "["+strings.Join(items, ",")+"]"))
	switch strings.ToLower(kind) {
	case "statefulset", "":
		_, err := clientset.AppsV1().StatefulSets(ns).Patch(ctx, name, types.StrategicMergePatchType, patch, metav1.PatchOptions{})
		return err
	case "deployment":
		_, err := clientset.AppsV1().Deployments(ns).Patch(ctx, name, types.StrategicMergePatchType, patch, metav1.PatchOptions{})
		return err
	default:
		return fmt.Errorf("k8s: unsupported workload kind %q", kind)
	}
}

func (s *SessionManager) PatchProxyImage(ctx context.Context, cfg *SessionConfig, deploymentName, image string) error {
	if deploymentName == "" {
		return nil
	}
	clientset, err := s.manager.Clientset(ctx, cfg.HostID)
	if err != nil {
		return err
	}
	if _, err := clientset.AppsV1().Deployments(cfg.Namespace).Get(ctx, deploymentName, metav1.GetOptions{}); apierrors.IsNotFound(err) {
		return nil
	} else if err != nil {
		return err
	}
	if err := patchWorkloadImage(ctx, clientset, cfg.Namespace, "Deployment", deploymentName, image); err != nil {
		return err
	}

	if len(cfg.ImagePullSecrets) > 0 {
		if err := patchWorkloadImagePullSecrets(ctx, clientset, cfg.Namespace, "Deployment", deploymentName, cfg.ImagePullSecrets); err != nil {
			return err
		}
	}
	return nil
}

func workloadImagePatch(containerName, image string) []byte {
	return []byte(fmt.Sprintf(`{"spec":{"template":{"spec":{"containers":[{"name":%q,"image":%q}]}}}}`, containerName, image))
}

func patchWorkloadImage(ctx context.Context, clientset kubernetes.Interface, ns, kind, name, image string) error {
	containerName := name
	patch := workloadImagePatch(containerName, image)

	switch kind {
	case "StatefulSet", "":
		sts, err := clientset.AppsV1().StatefulSets(ns).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return fmt.Errorf("k8s: get statefulset %q failed: %w", name, err)
		}
		if len(sts.Spec.Template.Spec.Containers) > 0 {
			containerName = selectMainWorkloadContainerName(sts.Spec.Template.Spec.Containers, name)
			patch = workloadImagePatch(containerName, image)
		}
		if _, err := clientset.AppsV1().StatefulSets(ns).Patch(ctx, name, types.StrategicMergePatchType, patch, metav1.PatchOptions{}); err != nil {
			return fmt.Errorf("k8s: patch statefulset %q image failed: %w", name, err)
		}
	case "Deployment":
		dep, err := clientset.AppsV1().Deployments(ns).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return fmt.Errorf("k8s: get deployment %q failed: %w", name, err)
		}
		if len(dep.Spec.Template.Spec.Containers) > 0 {
			containerName = selectMainWorkloadContainerName(dep.Spec.Template.Spec.Containers, name)
			patch = workloadImagePatch(containerName, image)
		}
		if _, err := clientset.AppsV1().Deployments(ns).Patch(ctx, name, types.StrategicMergePatchType, patch, metav1.PatchOptions{}); err != nil {
			return fmt.Errorf("k8s: patch deployment %q image failed: %w", name, err)
		}
	default:
		return fmt.Errorf("k8s: unsupported workload kind %q for image upgrade", kind)
	}
	return nil
}

func selectMainWorkloadContainerName(containers []corev1.Container, workloadName string) string {
	if len(containers) == 0 {
		return workloadName
	}
	for _, container := range containers {
		if isMainBusinessContainer(container, workloadName) {
			return container.Name
		}
	}
	return containers[0].Name
}

func (s *SessionManager) ReadConfigMap(ctx context.Context, cfg *SessionConfig) (map[string]string, error) {
	clientset, err := s.manager.Clientset(ctx, cfg.HostID)
	if err != nil {
		return nil, err
	}
	name := cfg.ConfigMapName
	if name == "" {
		return nil, fmt.Errorf("k8s: configmap_name is empty")
	}
	cm, err := clientset.CoreV1().ConfigMaps(cfg.Namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("k8s: get configmap %q failed: %w", name, err)
	}
	data := map[string]string{}
	for k, v := range cm.Data {
		data[k] = v
	}
	return data, nil
}

func (s *SessionManager) WriteConfigMapFile(ctx context.Context, cfg *SessionConfig, key, content string, restart bool) error {
	if key == "" {
		return fmt.Errorf("k8s: config key is required")
	}
	clientset, err := s.manager.Clientset(ctx, cfg.HostID)
	if err != nil {
		return err
	}
	err = retry.RetryOnConflict(retry.DefaultRetry, func() error {
		cm, getErr := clientset.CoreV1().ConfigMaps(cfg.Namespace).Get(ctx, cfg.ConfigMapName, metav1.GetOptions{})
		if getErr != nil {
			return fmt.Errorf("k8s: get configmap %q failed: %w", cfg.ConfigMapName, getErr)
		}
		if cm.Data == nil {
			cm.Data = map[string]string{}
		}
		cm.Data[key] = content
		_, updateErr := clientset.CoreV1().ConfigMaps(cfg.Namespace).Update(ctx, cm, metav1.UpdateOptions{})
		return updateErr
	})
	if err != nil {
		if strings.HasPrefix(err.Error(), "k8s:") {
			return err
		}
		return fmt.Errorf("k8s: update configmap %q failed: %w", cfg.ConfigMapName, err)
	}
	if restart {
		return s.RolloutRestart(ctx, cfg, "")
	}
	return nil
}

const (
	DefaultPodLogTailLines int64 = 2000
	MaxPodLogTailLines     int64 = 10000
	DefaultPodLogMaxBytes  int64 = 2 * 1024 * 1024
	MaxPodLogLimitBytes    int64 = 8 * 1024 * 1024
	MaxPodLogDownloadBytes int64 = 50 * 1024 * 1024
)

func ClampPodLogTailLines(tailLines int64, defaultLines int64) int64 {
	if tailLines <= 0 {
		tailLines = defaultLines
	}
	if tailLines > MaxPodLogTailLines {
		return MaxPodLogTailLines
	}
	return tailLines
}

func PodLogLimitBytesForTailLines(tailLines int64) int64 {
	switch {
	case tailLines > 5000:
		return MaxPodLogLimitBytes
	case tailLines > 2000:
		return 4 * 1024 * 1024
	default:
		return DefaultPodLogMaxBytes
	}
}

func ClampPodLogDownloadBytes(maxBytes int64) int64 {
	if maxBytes <= 0 || maxBytes > MaxPodLogDownloadBytes {
		return MaxPodLogDownloadBytes
	}
	return maxBytes
}

type limitedReadCloser struct {
	io.Reader
	closer io.Closer
}

func (l *limitedReadCloser) Close() error {
	if l == nil || l.closer == nil {
		return nil
	}
	return l.closer.Close()
}

type PodLogOptions struct {
	Container string
	Previous  bool
	SinceTime *time.Time
}

type PodLogReadOptions = PodLogOptions

func firstPodLogOptions(options []PodLogOptions) PodLogOptions {
	if len(options) == 0 {
		return PodLogOptions{}
	}
	return options[0]
}

func podLogOptionsSlice(options *PodLogReadOptions) []PodLogOptions {
	if options == nil {
		return nil
	}
	return []PodLogOptions{*options}
}

func resolvePodLogContainer(ctx context.Context, clientset kubernetes.Interface, namespace, podName, requested string) (string, error) {
	if strings.TrimSpace(requested) != "" {
		return strings.TrimSpace(requested), nil
	}
	pod, err := clientset.CoreV1().Pods(namespace).Get(ctx, podName, metav1.GetOptions{})
	if err != nil {
		return "", fmt.Errorf("k8s: get pod %q for log container selection failed: %w", podName, err)
	}
	if len(pod.Spec.Containers) <= 1 {
		return "", nil
	}
	ownerName := ""
	for _, ref := range pod.OwnerReferences {
		ownerName = ref.Name
		if ref.Kind == "StatefulSet" || ref.Kind == "ReplicaSet" {
			break
		}
	}
	return selectMainPodContainerName(pod, ownerName), nil
}

func applyPodLogOptions(ctx context.Context, clientset kubernetes.Interface, namespace, podName string, opts *corev1.PodLogOptions, options []PodLogOptions, sinceTime *time.Time) error {
	logOptions := firstPodLogOptions(options)
	if logOptions.SinceTime == nil {
		logOptions.SinceTime = sinceTime
	}
	if logOptions.SinceTime != nil {
		since := metav1.NewTime(*logOptions.SinceTime)
		opts.SinceTime = &since
	}
	container, err := resolvePodLogContainer(ctx, clientset, namespace, podName, logOptions.Container)
	if err != nil {
		return err
	}
	if container != "" {
		opts.Container = container
	}
	opts.Previous = logOptions.Previous
	return nil
}

func (s *SessionManager) PodLogs(ctx context.Context, cfg *SessionConfig, podName string, tailLines int64, sinceTime *time.Time, options ...PodLogOptions) (string, error) {
	clientset, err := s.manager.Clientset(ctx, cfg.HostID)
	if err != nil {
		return "", err
	}
	tailLines = ClampPodLogTailLines(tailLines, 500)
	limitBytes := PodLogLimitBytesForTailLines(tailLines)
	opts := &corev1.PodLogOptions{TailLines: &tailLines, LimitBytes: &limitBytes}
	if err := applyPodLogOptions(ctx, clientset, cfg.Namespace, podName, opts, options, sinceTime); err != nil {
		return "", err
	}
	stream, err := clientset.CoreV1().Pods(cfg.Namespace).GetLogs(podName, opts).Stream(ctx)
	if err != nil {
		return "", fmt.Errorf("k8s: read pod %q logs failed: %w", podName, err)
	}
	defer stream.Close()
	data, err := io.ReadAll(io.LimitReader(stream, limitBytes))
	if err != nil {
		return "", fmt.Errorf("k8s: read pod %q logs stream failed: %w", podName, err)
	}
	return string(data), nil
}

func (s *SessionManager) PodLogsWithOptions(ctx context.Context, cfg *SessionConfig, podName string, tailLines int64, options *PodLogReadOptions) (string, error) {
	return s.PodLogs(ctx, cfg, podName, tailLines, nil, podLogOptionsSlice(options)...)
}

func readFirstNLogLines(r io.Reader, maxLines int64, maxBytes int64) (string, error) {
	if maxLines <= 0 {
		maxLines = 500
	}
	if maxBytes > 0 {
		r = io.LimitReader(r, maxBytes)
	}
	br := bufio.NewReaderSize(r, 32*1024)
	var b strings.Builder
	var lines int64
	for lines < maxLines {
		line, err := br.ReadString('\n')
		if len(line) > 0 {
			b.WriteString(line)
			lines++
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return b.String(), err
		}
	}
	return b.String(), nil
}

func (s *SessionManager) PodHeadLogs(ctx context.Context, cfg *SessionConfig, podName string, lines int64) (string, error) {
	return s.PodHeadLogsWithOptions(ctx, cfg, podName, lines, nil)
}

func (s *SessionManager) PodHeadLogsWithOptions(ctx context.Context, cfg *SessionConfig, podName string, lines int64, options *PodLogReadOptions) (string, error) {
	clamped := ClampPodLogTailLines(lines, 500)
	limitBytes := PodLogLimitBytesForTailLines(clamped)
	stream, err := s.StreamPodLogsWithOptions(ctx, cfg, podName, limitBytes, options)
	if err != nil {
		return "", err
	}
	defer stream.Close()
	data, err := readFirstNLogLines(stream, clamped, limitBytes)
	if err != nil {
		return "", fmt.Errorf("k8s: read pod %q head logs failed: %w", podName, err)
	}
	return data, nil
}

func (s *SessionManager) StreamPodLogs(ctx context.Context, cfg *SessionConfig, podName string, maxBytes int64, options ...PodLogOptions) (io.ReadCloser, error) {
	if cfg == nil {
		return nil, fmt.Errorf("k8s: session config is required")
	}
	trimmedPod := strings.TrimSpace(podName)
	if trimmedPod == "" {
		return nil, fmt.Errorf("k8s: pod name is required")
	}
	clientset, err := s.manager.Clientset(ctx, cfg.HostID)
	if err != nil {
		return nil, err
	}
	limitBytes := ClampPodLogDownloadBytes(maxBytes)
	opts := &corev1.PodLogOptions{LimitBytes: &limitBytes}
	if err := applyPodLogOptions(ctx, clientset, cfg.Namespace, trimmedPod, opts, options, nil); err != nil {
		return nil, err
	}
	stream, err := clientset.CoreV1().Pods(cfg.Namespace).GetLogs(trimmedPod, opts).Stream(ctx)
	if err != nil {
		return nil, fmt.Errorf("k8s: stream pod %q logs failed: %w", trimmedPod, err)
	}
	return &limitedReadCloser{
		Reader: io.LimitReader(stream, limitBytes),
		closer: stream,
	}, nil
}

func (s *SessionManager) StreamPodLogsWithOptions(ctx context.Context, cfg *SessionConfig, podName string, maxBytes int64, options *PodLogReadOptions) (io.ReadCloser, error) {
	return s.StreamPodLogs(ctx, cfg, podName, maxBytes, podLogOptionsSlice(options)...)
}

func (s *SessionManager) DeletePod(ctx context.Context, cfg *SessionConfig, podName string) error {
	clientset, err := s.manager.Clientset(ctx, cfg.HostID)
	if err != nil {
		return err
	}
	if err := clientset.CoreV1().Pods(cfg.Namespace).Delete(ctx, podName, metav1.DeleteOptions{}); err != nil {
		return fmt.Errorf("k8s: delete pod %q failed: %w", podName, err)
	}
	return nil
}

type WorkloadStatus struct {
	Role         string `json:"role"`
	WorkloadKind string `json:"workload_kind"`
	WorkloadName string `json:"workload_name"`
	Desired      int    `json:"desired"`
	Ready        int    `json:"ready"`
	Updated      int    `json:"updated"`
	CurrentImage string `json:"current_image"`
	Exists       bool   `json:"exists"`
}

func (s *SessionManager) GetWorkloadStatus(ctx context.Context, cfg *SessionConfig) ([]*WorkloadStatus, error) {
	clientset, err := s.manager.Clientset(ctx, cfg.HostID)
	if err != nil {
		return nil, err
	}
	result := []*WorkloadStatus{}
	collect := func(role, kind, name string) {
		status := &WorkloadStatus{Role: role, WorkloadKind: kind, WorkloadName: name}
		if name == "" {
			result = append(result, status)
			return
		}
		switch kind {
		case "StatefulSet", "":
			sts, err := clientset.AppsV1().StatefulSets(cfg.Namespace).Get(ctx, name, metav1.GetOptions{})
			if err != nil {
				result = append(result, status)
				return
			}
			status.Exists = true
			status.Ready = int(sts.Status.ReadyReplicas)
			status.Updated = int(sts.Status.UpdatedReplicas)
			if sts.Spec.Replicas != nil {
				status.Desired = int(*sts.Spec.Replicas)
			}
			if len(sts.Spec.Template.Spec.Containers) > 0 {
				status.CurrentImage = sts.Spec.Template.Spec.Containers[0].Image
			}
		case "Deployment":
			dep, err := clientset.AppsV1().Deployments(cfg.Namespace).Get(ctx, name, metav1.GetOptions{})
			if err != nil {
				result = append(result, status)
				return
			}
			status.Exists = true
			status.Ready = int(dep.Status.ReadyReplicas)
			status.Updated = int(dep.Status.UpdatedReplicas)
			if dep.Spec.Replicas != nil {
				status.Desired = int(*dep.Spec.Replicas)
			}
			if len(dep.Spec.Template.Spec.Containers) > 0 {
				status.CurrentImage = dep.Spec.Template.Spec.Containers[0].Image
			}
		}
		result = append(result, status)
	}
	if cfg.IsHybrid() {
		collect("hybrid", hybridWorkloadKindFor(cfg), cfg.HybridWorkloadName)
	} else {
		collect("master", cfg.MasterWorkloadKind, cfg.MasterWorkloadName)
		collect("worker", cfg.WorkerWorkloadKind, cfg.WorkerWorkloadName)
	}
	return result, nil
}
