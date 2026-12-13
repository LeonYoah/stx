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
	"strconv"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/util/retry"
)

type SessionRoleWorkloadSpec struct {
	WorkloadKind string `json:"workload_kind"`
	WorkloadName string `json:"workload_name"`
	Replicas     int    `json:"replicas"`
	CPU          string `json:"cpu"`
	Memory       string `json:"memory"`
	HeapMB       int    `json:"heap_mb,omitempty"`
}

type SessionWorkloadSpec struct {
	HostID              uint                     `json:"host_id"`
	Namespace           string                   `json:"namespace"`
	DeploymentMode      string                   `json:"deployment_mode"`
	ManagementSource    ManagementSource         `json:"management_source"`
	ServiceAccount      string                   `json:"service_account"`
	JVMEditable         bool                     `json:"jvm_editable"`
	Master              *SessionRoleWorkloadSpec `json:"master,omitempty"`
	Worker              *SessionRoleWorkloadSpec `json:"worker,omitempty"`
	Hybrid              *SessionRoleWorkloadSpec `json:"hybrid,omitempty"`
	SplitNodeScheduling bool                     `json:"split_node_scheduling"`
	NodeSelector        map[string]string        `json:"node_selector,omitempty"`
	MasterNodeSelector  map[string]string        `json:"master_node_selector,omitempty"`
	WorkerNodeSelector  map[string]string        `json:"worker_node_selector,omitempty"`
	Tolerations         []Toleration             `json:"tolerations,omitempty"`
	MasterTolerations   []Toleration             `json:"master_tolerations,omitempty"`
	WorkerTolerations   []Toleration             `json:"worker_tolerations,omitempty"`
}

type SessionRoleWorkloadUpdate struct {
	Replicas *int    `json:"replicas,omitempty"`
	CPU      *string `json:"cpu,omitempty"`
	Memory   *string `json:"memory,omitempty"`
	HeapMB   *int    `json:"heap_mb,omitempty"`
}

type SessionWorkloadSpecUpdate struct {
	ServiceAccount     *string                    `json:"service_account,omitempty"`
	Master             *SessionRoleWorkloadUpdate `json:"master,omitempty"`
	Worker             *SessionRoleWorkloadUpdate `json:"worker,omitempty"`
	Hybrid             *SessionRoleWorkloadUpdate `json:"hybrid,omitempty"`
	NodeSelector       *map[string]string         `json:"node_selector,omitempty"`
	MasterNodeSelector *map[string]string         `json:"master_node_selector,omitempty"`
	WorkerNodeSelector *map[string]string         `json:"worker_node_selector,omitempty"`
	Tolerations        *[]Toleration              `json:"tolerations,omitempty"`
	MasterTolerations  *[]Toleration              `json:"master_tolerations,omitempty"`
	WorkerTolerations  *[]Toleration              `json:"worker_tolerations,omitempty"`
	PreviewSinkAttach  *PreviewSinkAttachSpec     `json:"-"`
}

type workloadSnapshot struct {
	kind           string
	name           string
	replicas       int
	cpu            string
	memory         string
	serviceAccount string
	nodeSelector   map[string]string
	tolerations    []Toleration
}

func selectMainWorkloadContainerIndex(containers []corev1.Container, workloadName string) int {
	if len(containers) == 0 {
		return -1
	}
	for i, container := range containers {
		if isMainBusinessContainer(container, workloadName) {
			return i
		}
	}
	return 0
}

func formatCPUQuantity(q resource.Quantity) string {
	milli := q.MilliValue()
	if milli <= 0 {
		return ""
	}
	if milli%1000 == 0 {
		return strconv.FormatInt(milli/1000, 10)
	}
	if milli%10 == 0 {
		return strconv.FormatFloat(float64(milli)/1000.0, 'f', -1, 64)
	}
	return q.String()
}

func formatMemoryQuantity(q resource.Quantity) string {
	bytes := q.Value()
	if bytes <= 0 {
		return ""
	}
	const mib = int64(1024 * 1024)
	if bytes%mib == 0 {
		return fmt.Sprintf("%dMi", bytes/mib)
	}
	return q.String()
}

func fromCoreTolerations(in []corev1.Toleration) []Toleration {
	if len(in) == 0 {
		return nil
	}
	out := make([]Toleration, 0, len(in))
	for _, item := range in {
		if strings.TrimSpace(item.Key) == "" {
			continue
		}
		out = append(out, Toleration{
			Key:      item.Key,
			Operator: string(item.Operator),
			Value:    item.Value,
			Effect:   string(item.Effect),
		})
	}
	return NormalizeTolerations(out)
}

func equalStringMaps(a, b map[string]string) bool {
	na := NormalizeNodeSelector(a)
	nb := NormalizeNodeSelector(b)
	if len(na) != len(nb) {
		return false
	}
	for k, v := range na {
		if nb[k] != v {
			return false
		}
	}
	return true
}

func equalTolerationSlices(a, b []Toleration) bool {
	na := NormalizeTolerations(a)
	nb := NormalizeTolerations(b)
	if len(na) != len(nb) {
		return false
	}
	setA := make(map[string]struct{}, len(na))
	for _, item := range na {
		sig := item.Key + "\x00" + item.Operator + "\x00" + item.Value + "\x00" + item.Effect
		setA[sig] = struct{}{}
	}
	for _, item := range nb {
		sig := item.Key + "\x00" + item.Operator + "\x00" + item.Value + "\x00" + item.Effect
		if _, ok := setA[sig]; !ok {
			return false
		}
	}
	return true
}

func snapshotFromPodSpec(kind, name string, replicas *int32, podSpec *corev1.PodSpec) *workloadSnapshot {
	snap := &workloadSnapshot{
		kind:     kind,
		name:     name,
		replicas: 1,
	}
	if replicas != nil {
		snap.replicas = int(*replicas)
	}
	if podSpec == nil {
		return snap
	}
	snap.serviceAccount = strings.TrimSpace(podSpec.ServiceAccountName)
	snap.nodeSelector = cloneStringMap(NormalizeNodeSelector(podSpec.NodeSelector))
	snap.tolerations = fromCoreTolerations(podSpec.Tolerations)
	if idx := selectMainWorkloadContainerIndex(podSpec.Containers, name); idx >= 0 {
		res := podSpec.Containers[idx].Resources
		if q, ok := res.Limits[corev1.ResourceCPU]; ok && !q.IsZero() {
			snap.cpu = formatCPUQuantity(q)
		} else if q, ok := res.Requests[corev1.ResourceCPU]; ok && !q.IsZero() {
			snap.cpu = formatCPUQuantity(q)
		}
		if q, ok := res.Limits[corev1.ResourceMemory]; ok && !q.IsZero() {
			snap.memory = formatMemoryQuantity(q)
		} else if q, ok := res.Requests[corev1.ResourceMemory]; ok && !q.IsZero() {
			snap.memory = formatMemoryQuantity(q)
		}
	}
	return snap
}

func readWorkloadSnapshot(ctx context.Context, clientset kubernetes.Interface, ns, kind, name string) (*workloadSnapshot, error) {
	trimmedName := strings.TrimSpace(name)
	if trimmedName == "" {
		return nil, nil
	}
	resolvedKind := strings.TrimSpace(kind)
	if resolvedKind == "" {
		resolvedKind = "StatefulSet"
	}
	switch resolvedKind {
	case "StatefulSet":
		sts, err := clientset.AppsV1().StatefulSets(ns).Get(ctx, trimmedName, metav1.GetOptions{})
		if err != nil {
			return nil, fmt.Errorf("k8s: get statefulset %q failed: %w", trimmedName, err)
		}
		return snapshotFromPodSpec("StatefulSet", trimmedName, sts.Spec.Replicas, &sts.Spec.Template.Spec), nil
	case "Deployment":
		dep, err := clientset.AppsV1().Deployments(ns).Get(ctx, trimmedName, metav1.GetOptions{})
		if err != nil {
			return nil, fmt.Errorf("k8s: get deployment %q failed: %w", trimmedName, err)
		}
		return snapshotFromPodSpec("Deployment", trimmedName, dep.Spec.Replicas, &dep.Spec.Template.Spec), nil
	default:
		return nil, fmt.Errorf("k8s: unsupported workload kind %q", resolvedKind)
	}
}

func resolveRoleHeapForRead(cfg *SessionConfig, cmData map[string]string, key string, configuredHeap int, containerMemory string) int {
	raw, ok := cmData[key]
	if !ok {
		return 0
	}
	liveHeap := JVMHeapMaxMi(raw)
	if liveHeap <= 0 {
		return 0
	}
	if cfg.ManagementSource == ManagementSourceSTXDeployed && configuredHeap <= 0 {
		if derived, _, derivedOK := deriveSessionJVMResources(containerMemory); derivedOK && liveHeap == derived {
			return 0
		}
	}
	return liveHeap
}

func (s *SessionManager) GetWorkloadSpec(ctx context.Context, cfg *SessionConfig) (*SessionWorkloadSpec, error) {
	if cfg == nil {
		return nil, fmt.Errorf("k8s: session config is nil")
	}
	clientset, err := s.manager.Clientset(ctx, cfg.HostID)
	if err != nil {
		return nil, err
	}

	var cmData map[string]string
	cmFound := false
	if name := strings.TrimSpace(cfg.ConfigMapName); name != "" {
		cm, cmErr := clientset.CoreV1().ConfigMaps(cfg.Namespace).Get(ctx, name, metav1.GetOptions{})
		if cmErr == nil && cm != nil {
			cmFound = true
			cmData = cm.Data
		}
	}

	spec := &SessionWorkloadSpec{
		HostID:           cfg.HostID,
		Namespace:        cfg.Namespace,
		DeploymentMode:   "separated",
		ManagementSource: cfg.ManagementSource,
		ServiceAccount:   strings.TrimSpace(cfg.ServiceAccount),
	}
	if cfg.IsHybrid() {
		spec.DeploymentMode = "hybrid"
		snap, snapErr := readWorkloadSnapshot(ctx, clientset, cfg.Namespace, hybridWorkloadKindFor(cfg), cfg.HybridWorkloadName)
		if snapErr != nil {
			return nil, snapErr
		}
		if snap == nil {
			return nil, fmt.Errorf("k8s: hybrid workload name is empty")
		}
		if snap.serviceAccount != "" {
			spec.ServiceAccount = snap.serviceAccount
		}
		if cmFound {
			if _, ok := cmData["jvm_options"]; ok || cfg.ManagementSource == ManagementSourceSTXDeployed {
				spec.JVMEditable = true
			}
		}
		configuredHeap := 0
		if cfg.JVM != nil {
			configuredHeap = cfg.JVM.HybridHeapMB
		}
		spec.Hybrid = &SessionRoleWorkloadSpec{
			WorkloadKind: snap.kind,
			WorkloadName: snap.name,
			Replicas:     snap.replicas,
			CPU:          snap.cpu,
			Memory:       snap.memory,
			HeapMB:       resolveRoleHeapForRead(cfg, cmData, "jvm_options", configuredHeap, snap.memory),
		}
		spec.NodeSelector = snap.nodeSelector
		spec.Tolerations = snap.tolerations
		return spec, nil
	}

	masterSnap, err := readWorkloadSnapshot(ctx, clientset, cfg.Namespace, cfg.MasterWorkloadKind, cfg.MasterWorkloadName)
	if err != nil {
		return nil, err
	}
	workerSnap, err := readWorkloadSnapshot(ctx, clientset, cfg.Namespace, cfg.WorkerWorkloadKind, cfg.WorkerWorkloadName)
	if err != nil {
		return nil, err
	}
	if masterSnap == nil && workerSnap == nil {
		return nil, fmt.Errorf("k8s: no master or worker workload configured")
	}

	if cmFound {
		_, hasMasterJVM := cmData["jvm_master_options"]
		_, hasWorkerJVM := cmData["jvm_worker_options"]
		if hasMasterJVM || hasWorkerJVM || cfg.ManagementSource == ManagementSourceSTXDeployed {
			spec.JVMEditable = true
		}
	}

	masterConfiguredHeap := 0
	workerConfiguredHeap := 0
	if cfg.JVM != nil {
		masterConfiguredHeap = cfg.JVM.MasterHeapMB
		workerConfiguredHeap = cfg.JVM.WorkerHeapMB
	}

	if masterSnap != nil {
		if masterSnap.serviceAccount != "" {
			spec.ServiceAccount = masterSnap.serviceAccount
		}
		spec.Master = &SessionRoleWorkloadSpec{
			WorkloadKind: masterSnap.kind,
			WorkloadName: masterSnap.name,
			Replicas:     masterSnap.replicas,
			CPU:          masterSnap.cpu,
			Memory:       masterSnap.memory,
			HeapMB:       resolveRoleHeapForRead(cfg, cmData, "jvm_master_options", masterConfiguredHeap, masterSnap.memory),
		}
	}
	if workerSnap != nil {
		if spec.ServiceAccount == "" && workerSnap.serviceAccount != "" {
			spec.ServiceAccount = workerSnap.serviceAccount
		}
		spec.Worker = &SessionRoleWorkloadSpec{
			WorkloadKind: workerSnap.kind,
			WorkloadName: workerSnap.name,
			Replicas:     workerSnap.replicas,
			CPU:          workerSnap.cpu,
			Memory:       workerSnap.memory,
			HeapMB:       resolveRoleHeapForRead(cfg, cmData, "jvm_worker_options", workerConfiguredHeap, workerSnap.memory),
		}
	}

	if masterSnap != nil && workerSnap != nil {
		sameSelector := equalStringMaps(masterSnap.nodeSelector, workerSnap.nodeSelector)
		sameTolerations := equalTolerationSlices(masterSnap.tolerations, workerSnap.tolerations)
		if sameSelector && sameTolerations {
			spec.SplitNodeScheduling = false
			spec.NodeSelector = masterSnap.nodeSelector
			spec.Tolerations = masterSnap.tolerations
		} else {
			spec.SplitNodeScheduling = true
			spec.MasterNodeSelector = masterSnap.nodeSelector
			spec.WorkerNodeSelector = workerSnap.nodeSelector
			spec.MasterTolerations = masterSnap.tolerations
			spec.WorkerTolerations = workerSnap.tolerations
		}
	} else if masterSnap != nil {
		spec.NodeSelector = masterSnap.nodeSelector
		spec.Tolerations = masterSnap.tolerations
	} else if workerSnap != nil {
		spec.NodeSelector = workerSnap.nodeSelector
		spec.Tolerations = workerSnap.tolerations
	}

	return spec, nil
}

func validateRoleUpdate(role string, current *SessionRoleWorkloadSpec, patch *SessionRoleWorkloadUpdate, jvmEditable bool) (replicas int, cpu, memory string, heapMB int, err error) {
	if current != nil {
		replicas = current.Replicas
		cpu = current.CPU
		memory = current.Memory
		heapMB = current.HeapMB
	}
	if patch == nil {
		return replicas, cpu, memory, heapMB, nil
	}
	if patch.Replicas != nil {
		if *patch.Replicas < 0 || *patch.Replicas > 50 {
			return 0, "", "", 0, fmt.Errorf("k8s: %s replicas %d out of range [0, 50]", role, *patch.Replicas)
		}
		replicas = *patch.Replicas
	}
	if patch.CPU != nil {
		trimmed := strings.TrimSpace(*patch.CPU)
		if trimmed != "" {
			q, parseErr := resource.ParseQuantity(trimmed)
			if parseErr != nil || q.MilliValue() <= 0 {
				return 0, "", "", 0, fmt.Errorf("k8s: invalid %s cpu quantity %q", role, trimmed)
			}
			cpu = trimmed
		} else {
			cpu = ""
		}
	}
	if patch.Memory != nil {
		trimmed := strings.TrimSpace(*patch.Memory)
		if trimmed != "" {
			q, parseErr := resource.ParseQuantity(trimmed)
			if parseErr != nil || q.Value() <= 0 {
				return 0, "", "", 0, fmt.Errorf("k8s: invalid %s memory quantity %q", role, trimmed)
			}
			memMi := int(q.Value() / (1024 * 1024))
			if memMi < MinSessionContainerMemoryMi {
				return 0, "", "", 0, fmt.Errorf("k8s: %s memory %dMi is below minimum %dMi", role, memMi, MinSessionContainerMemoryMi)
			}
			memory = trimmed
		} else {
			memory = ""
		}
	}
	if patch.HeapMB != nil {
		if *patch.HeapMB < 0 {
			return 0, "", "", 0, fmt.Errorf("k8s: invalid %s heap_mb %d", role, *patch.HeapMB)
		}
		if *patch.HeapMB > 0 && !jvmEditable {
			return 0, "", "", 0, fmt.Errorf("k8s: jvm heap editing is not supported when cluster ConfigMap does not manage jvm options")
		}
		heapMB = *patch.HeapMB
	}
	if heapMB > 0 && strings.TrimSpace(memory) != "" {
		memMi := parseContainerMemoryMi(memory)
		if memMi > 0 && heapMB*5 > memMi*4 {
			return 0, "", "", 0, fmt.Errorf("k8s: %s heap %dMi exceeds 80%% of container memory %dMi (%dMi)", role, heapMB, memMi, memMi*4/5)
		}
	}
	return replicas, cpu, memory, heapMB, nil
}

func resolveUpdatedRoleSelector(current map[string]string, shared *map[string]string, roleSpecific *map[string]string, otherRoleSpecific *map[string]string) (map[string]string, bool) {
	if shared == nil && roleSpecific == nil && otherRoleSpecific == nil {
		return cloneStringMap(current), false
	}
	if shared != nil && roleSpecific == nil && otherRoleSpecific == nil {
		return cloneStringMap(NormalizeNodeSelector(*shared)), true
	}
	if shared == nil && roleSpecific == nil {
		return cloneStringMap(current), false
	}
	merged := map[string]string{}
	if shared != nil {
		for k, v := range NormalizeNodeSelector(*shared) {
			merged[k] = v
		}
	}
	if roleSpecific != nil {
		for k, v := range NormalizeNodeSelector(*roleSpecific) {
			merged[k] = v
		}
	}
	if len(merged) == 0 {
		return nil, true
	}
	return merged, true
}

func resolveUpdatedRoleTolerations(current []Toleration, shared *[]Toleration, roleSpecific *[]Toleration, otherRoleSpecific *[]Toleration) ([]Toleration, bool) {
	if shared == nil && roleSpecific == nil && otherRoleSpecific == nil {
		return cloneTolerationSlice(current), false
	}
	if shared != nil && roleSpecific == nil && otherRoleSpecific == nil {
		return NormalizeTolerations(*shared), true
	}
	if shared == nil && roleSpecific == nil {
		return cloneTolerationSlice(current), false
	}
	combined := []Toleration{}
	if shared != nil {
		combined = append(combined, *shared...)
	}
	if roleSpecific != nil {
		combined = append(combined, *roleSpecific...)
	}
	return NormalizeTolerations(combined), true
}

func rewriteJVMOptionsContent(existing string, heapMB int, containerMemory string, isSTXDeployed bool) string {
	effectiveHeap := heapMB
	if effectiveHeap <= 0 {
		if derived, _, ok := deriveSessionJVMResources(containerMemory); ok {
			effectiveHeap = derived
		}
	}
	if effectiveHeap <= 0 {
		return existing
	}

	maxMetaspaceMB := 0
	if isSTXDeployed {
		if containerMi := parseContainerMemoryMi(containerMemory); containerMi > effectiveHeap {
			maxMetaspaceMB = deriveMaxMetaspaceMB(containerMi - effectiveHeap)
		}
	}

	trimmedExisting := strings.TrimSpace(existing)
	if trimmedExisting == "" {
		return renderJVMOptionsWithResources(&SessionJVMConfig{
			Xms: fmt.Sprintf("%dm", effectiveHeap),
			Xmx: fmt.Sprintf("%dm", effectiveHeap),
		}, maxMetaspaceMB)
	}

	lines := strings.Split(existing, "\n")
	out := make([]string, 0, len(lines)+1)
	replacedXms := false
	replacedXmx := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			out = append(out, line)
			continue
		}
		fields := strings.Fields(line)
		modified := false
		for i, f := range fields {
			lower := strings.ToLower(f)
			switch {
			case strings.HasPrefix(lower, "-xms"):
				fields[i] = fmt.Sprintf("-Xms%dm", effectiveHeap)
				replacedXms = true
				modified = true
			case strings.HasPrefix(lower, "-xmx"):
				fields[i] = fmt.Sprintf("-Xmx%dm", effectiveHeap)
				replacedXmx = true
				modified = true
			case isSTXDeployed && maxMetaspaceMB > 0 && strings.HasPrefix(lower, "-xx:maxmetaspacesize="):
				fields[i] = fmt.Sprintf("-XX:MaxMetaspaceSize=%dm", maxMetaspaceMB)
				modified = true
			}
		}
		if modified {
			out = append(out, strings.Join(fields, " "))
		} else {
			out = append(out, line)
		}
	}

	var prefix []string
	if !replacedXms && !replacedXmx {
		prefix = append(prefix, fmt.Sprintf("-Xms%dm -Xmx%dm", effectiveHeap, effectiveHeap))
	} else if !replacedXmx {
		prefix = append(prefix, fmt.Sprintf("-Xmx%dm", effectiveHeap))
	}
	if len(prefix) > 0 {
		out = append(prefix, out...)
	}
	return strings.Join(out, "\n")
}

type roleWorkloadPatch struct {
	kind                 string
	name                 string
	updateReplicas       bool
	replicas             int
	updateCPU            bool
	cpu                  string
	updateMemory         bool
	memory               string
	updateServiceAccount bool
	serviceAccount       string
	isSTXDeployed        bool
	updateNodeSelector   bool
	nodeSelector         map[string]string
	updateTolerations    bool
	tolerations          []Toleration
	forceRollout         bool
	configHash           string
	previewSink          *PreviewSinkAttachSpec
}

func applyWorkloadPatchToPodSpec(workloadName string, podTemplate *corev1.PodTemplateSpec, patch roleWorkloadPatch) (bool, error) {
	changed := false
	podSpec := &podTemplate.Spec

	if patch.updateCPU || patch.updateMemory {
		idx := selectMainWorkloadContainerIndex(podSpec.Containers, workloadName)
		if idx < 0 {
			return false, fmt.Errorf("k8s: workload %q has no containers", workloadName)
		}
		container := &podSpec.Containers[idx]
		if container.Resources.Requests == nil {
			container.Resources.Requests = corev1.ResourceList{}
		}
		if container.Resources.Limits == nil {
			container.Resources.Limits = corev1.ResourceList{}
		}
		if patch.updateCPU {
			if patch.cpu == "" {
				delete(container.Resources.Requests, corev1.ResourceCPU)
				delete(container.Resources.Limits, corev1.ResourceCPU)
			} else {
				q, err := resource.ParseQuantity(patch.cpu)
				if err != nil {
					return false, fmt.Errorf("k8s: invalid cpu quantity %q: %w", patch.cpu, err)
				}
				container.Resources.Requests[corev1.ResourceCPU] = q
				container.Resources.Limits[corev1.ResourceCPU] = q
			}
			changed = true
		}
		if patch.updateMemory {
			if patch.memory == "" {
				delete(container.Resources.Requests, corev1.ResourceMemory)
				delete(container.Resources.Limits, corev1.ResourceMemory)
			} else {
				q, err := resource.ParseQuantity(patch.memory)
				if err != nil {
					return false, fmt.Errorf("k8s: invalid memory quantity %q: %w", patch.memory, err)
				}
				container.Resources.Requests[corev1.ResourceMemory] = q
				container.Resources.Limits[corev1.ResourceMemory] = q
			}
			changed = true
		}
	}

	if patch.updateServiceAccount {
		sa := strings.TrimSpace(patch.serviceAccount)
		if podSpec.ServiceAccountName != sa {
			podSpec.ServiceAccountName = sa
			if patch.isSTXDeployed {
				if sa == "" || sa == "default" {
					disabled := false
					podSpec.AutomountServiceAccountToken = &disabled
				} else {
					podSpec.AutomountServiceAccountToken = nil
				}
			}
			changed = true
		}
	}

	if patch.updateNodeSelector {
		nextSelector := cloneStringMap(NormalizeNodeSelector(patch.nodeSelector))
		if !equalStringMaps(podSpec.NodeSelector, nextSelector) {
			podSpec.NodeSelector = nextSelector
			changed = true
		}
	}

	if patch.updateTolerations {
		nextTols := NormalizeTolerations(patch.tolerations)
		if !equalTolerationSlices(fromCoreTolerations(podSpec.Tolerations), nextTols) {
			podSpec.Tolerations = ToCoreTolerations(nextTols)
			changed = true
		}
	}

	if patch.configHash != "" {
		if podTemplate.Annotations == nil {
			podTemplate.Annotations = map[string]string{}
		}
		if podTemplate.Annotations["stx.seatunnel.apache.org/config-sha256"] != patch.configHash {
			podTemplate.Annotations["stx.seatunnel.apache.org/config-sha256"] = patch.configHash
			changed = true
		}
	}

	if patch.forceRollout && !changed {
		if podTemplate.Annotations == nil {
			podTemplate.Annotations = map[string]string{}
		}
		podTemplate.Annotations["kubectl.kubernetes.io/restartedAt"] = time.Now().UTC().Format(time.RFC3339)
		changed = true
	}

	return changed, nil
}

func patchLiveWorkload(ctx context.Context, clientset kubernetes.Interface, ns string, patch roleWorkloadPatch) error {
	if strings.TrimSpace(patch.name) == "" {
		return nil
	}
	kind := strings.TrimSpace(patch.kind)
	if kind == "" {
		kind = "StatefulSet"
	}

	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		switch kind {
		case "StatefulSet":
			sts, getErr := clientset.AppsV1().StatefulSets(ns).Get(ctx, patch.name, metav1.GetOptions{})
			if getErr != nil {
				return fmt.Errorf("k8s: get statefulset %q failed: %w", patch.name, getErr)
			}
			mutated := false
			if patch.updateReplicas {
				desired := int32(patch.replicas)
				if sts.Spec.Replicas == nil || *sts.Spec.Replicas != desired {
					sts.Spec.Replicas = &desired
					mutated = true
				}
			}
			podChanged, applyErr := applyWorkloadPatchToPodSpec(patch.name, &sts.Spec.Template, patch)
			if applyErr != nil {
				return applyErr
			}
			if podChanged && patch.previewSink != nil && isOwnedByCluster(sts.Labels, patch.previewSink.ClusterCode) {
				cmName := PreviewSinkConfigMapName(patch.previewSink.ClusterCode)
				if !podSpecHasPreviewSinkMount(&sts.Spec.Template.Spec, cmName, patch.name) {
					_, cmErr := ensurePreviewSinkJarConfigMap(
						ctx,
						clientset,
						ns,
						cmName,
						patch.previewSink.ClusterCode,
						patch.previewSink.ClusterID,
						patch.previewSink.JarBytes,
					)
					if cmErr == nil {
						ensurePreviewSinkVolumeOnPodSpec(&sts.Spec.Template.Spec, cmName, patch.name)
					}
				}
			}
			if !mutated && !podChanged {
				return nil
			}
			_, updateErr := clientset.AppsV1().StatefulSets(ns).Update(ctx, sts, metav1.UpdateOptions{})
			return updateErr
		case "Deployment":
			dep, getErr := clientset.AppsV1().Deployments(ns).Get(ctx, patch.name, metav1.GetOptions{})
			if getErr != nil {
				return fmt.Errorf("k8s: get deployment %q failed: %w", patch.name, getErr)
			}
			mutated := false
			if patch.updateReplicas {
				desired := int32(patch.replicas)
				if dep.Spec.Replicas == nil || *dep.Spec.Replicas != desired {
					dep.Spec.Replicas = &desired
					mutated = true
				}
			}
			podChanged, applyErr := applyWorkloadPatchToPodSpec(patch.name, &dep.Spec.Template, patch)
			if applyErr != nil {
				return applyErr
			}
			if !mutated && !podChanged {
				return nil
			}
			_, updateErr := clientset.AppsV1().Deployments(ns).Update(ctx, dep, metav1.UpdateOptions{})
			return updateErr
		default:
			return fmt.Errorf("k8s: unsupported workload kind %q", kind)
		}
	})
	if err != nil {
		if strings.HasPrefix(err.Error(), "k8s:") {
			return err
		}
		return fmt.Errorf("k8s: update %s %q failed: %w", strings.ToLower(kind), patch.name, err)
	}
	return nil
}

func (s *SessionManager) UpdateWorkloadSpec(ctx context.Context, cfg *SessionConfig, req *SessionWorkloadSpecUpdate) (*SessionWorkloadSpec, error) {
	if cfg == nil {
		return nil, fmt.Errorf("k8s: session config is nil")
	}
	if req == nil {
		return nil, fmt.Errorf("k8s: workload spec update payload is required")
	}
	if req.NodeSelector != nil {
		if err := ValidateNodeSelectorMap(*req.NodeSelector, "node_selector"); err != nil {
			return nil, err
		}
	}
	if req.MasterNodeSelector != nil {
		if err := ValidateNodeSelectorMap(*req.MasterNodeSelector, "master_node_selector"); err != nil {
			return nil, err
		}
	}
	if req.WorkerNodeSelector != nil {
		if err := ValidateNodeSelectorMap(*req.WorkerNodeSelector, "worker_node_selector"); err != nil {
			return nil, err
		}
	}
	for _, item := range []struct {
		field string
		tols  *[]Toleration
	}{
		{"tolerations", req.Tolerations},
		{"master_tolerations", req.MasterTolerations},
		{"worker_tolerations", req.WorkerTolerations},
	} {
		if item.tols == nil {
			continue
		}
		for _, tol := range *item.tols {
			if err := ValidateTolerationSpec(tol, item.field); err != nil {
				return nil, err
			}
		}
	}

	current, err := s.GetWorkloadSpec(ctx, cfg)
	if err != nil {
		return nil, err
	}
	clientset, err := s.manager.Clientset(ctx, cfg.HostID)
	if err != nil {
		return nil, err
	}

	isSTXDeployed := cfg.ManagementSource == ManagementSourceSTXDeployed
	updateSA := req.ServiceAccount != nil
	targetSA := current.ServiceAccount
	if req.ServiceAccount != nil {
		targetSA = strings.TrimSpace(*req.ServiceAccount)
	}

	type jvmUpdate struct {
		key             string
		heapMB          int
		containerMemory string
		role            string
	}
	var jvmUpdates []jvmUpdate
	var workloadPatches []roleWorkloadPatch

	if cfg.IsHybrid() {
		replicas, cpu, memory, heapMB, vErr := validateRoleUpdate("hybrid", current.Hybrid, req.Hybrid, current.JVMEditable)
		if vErr != nil {
			return nil, vErr
		}
		sel, selChanged := resolveUpdatedRoleSelector(current.NodeSelector, req.NodeSelector, nil, nil)
		tols, tolChanged := resolveUpdatedRoleTolerations(current.Tolerations, req.Tolerations, nil, nil)

		memChanged := req.Hybrid != nil && req.Hybrid.Memory != nil && strings.TrimSpace(memory) != strings.TrimSpace(current.Hybrid.Memory)
		heapChanged := req.Hybrid != nil && req.Hybrid.HeapMB != nil && heapMB != current.Hybrid.HeapMB
		needsJVMRewrite := current.JVMEditable && (heapChanged || (memChanged && heapMB == 0 && isSTXDeployed))
		if needsJVMRewrite {
			jvmUpdates = append(jvmUpdates, jvmUpdate{
				key:             "jvm_options",
				heapMB:          heapMB,
				containerMemory: memory,
				role:            "hybrid",
			})
		}
		workloadPatches = append(workloadPatches, roleWorkloadPatch{
			kind:                 current.Hybrid.WorkloadKind,
			name:                 current.Hybrid.WorkloadName,
			updateReplicas:       req.Hybrid != nil && req.Hybrid.Replicas != nil,
			replicas:             replicas,
			updateCPU:            req.Hybrid != nil && req.Hybrid.CPU != nil && strings.TrimSpace(cpu) != strings.TrimSpace(current.Hybrid.CPU),
			cpu:                  cpu,
			updateMemory:         memChanged,
			memory:               memory,
			updateServiceAccount: updateSA,
			serviceAccount:       targetSA,
			isSTXDeployed:        isSTXDeployed,
			updateNodeSelector:   selChanged,
			nodeSelector:         sel,
			updateTolerations:    tolChanged,
			tolerations:          tols,
			forceRollout:         needsJVMRewrite,
		})
	} else {
		curMasterSel := current.NodeSelector
		curWorkerSel := current.NodeSelector
		curMasterTols := current.Tolerations
		curWorkerTols := current.Tolerations
		if current.SplitNodeScheduling {
			curMasterSel = current.MasterNodeSelector
			curWorkerSel = current.WorkerNodeSelector
			curMasterTols = current.MasterTolerations
			curWorkerTols = current.WorkerTolerations
		}

		if current.Master != nil {
			replicas, cpu, memory, heapMB, vErr := validateRoleUpdate("master", current.Master, req.Master, current.JVMEditable)
			if vErr != nil {
				return nil, vErr
			}
			sel, selChanged := resolveUpdatedRoleSelector(curMasterSel, req.NodeSelector, req.MasterNodeSelector, req.WorkerNodeSelector)
			tols, tolChanged := resolveUpdatedRoleTolerations(curMasterTols, req.Tolerations, req.MasterTolerations, req.WorkerTolerations)

			memChanged := req.Master != nil && req.Master.Memory != nil && strings.TrimSpace(memory) != strings.TrimSpace(current.Master.Memory)
			heapChanged := req.Master != nil && req.Master.HeapMB != nil && heapMB != current.Master.HeapMB
			needsJVMRewrite := current.JVMEditable && (heapChanged || (memChanged && heapMB == 0 && isSTXDeployed))
			if needsJVMRewrite {
				jvmUpdates = append(jvmUpdates, jvmUpdate{
					key:             "jvm_master_options",
					heapMB:          heapMB,
					containerMemory: memory,
					role:            "master",
				})
			}
			workloadPatches = append(workloadPatches, roleWorkloadPatch{
				kind:                 current.Master.WorkloadKind,
				name:                 current.Master.WorkloadName,
				updateReplicas:       req.Master != nil && req.Master.Replicas != nil,
				replicas:             replicas,
				updateCPU:            req.Master != nil && req.Master.CPU != nil && strings.TrimSpace(cpu) != strings.TrimSpace(current.Master.CPU),
				cpu:                  cpu,
				updateMemory:         memChanged,
				memory:               memory,
				updateServiceAccount: updateSA,
				serviceAccount:       targetSA,
				isSTXDeployed:        isSTXDeployed,
				updateNodeSelector:   selChanged,
				nodeSelector:         sel,
				updateTolerations:    tolChanged,
				tolerations:          tols,
				forceRollout:         needsJVMRewrite,
			})
		}

		if current.Worker != nil {
			replicas, cpu, memory, heapMB, vErr := validateRoleUpdate("worker", current.Worker, req.Worker, current.JVMEditable)
			if vErr != nil {
				return nil, vErr
			}
			sel, selChanged := resolveUpdatedRoleSelector(curWorkerSel, req.NodeSelector, req.WorkerNodeSelector, req.MasterNodeSelector)
			tols, tolChanged := resolveUpdatedRoleTolerations(curWorkerTols, req.Tolerations, req.WorkerTolerations, req.MasterTolerations)

			memChanged := req.Worker != nil && req.Worker.Memory != nil && strings.TrimSpace(memory) != strings.TrimSpace(current.Worker.Memory)
			heapChanged := req.Worker != nil && req.Worker.HeapMB != nil && heapMB != current.Worker.HeapMB
			needsJVMRewrite := current.JVMEditable && (heapChanged || (memChanged && heapMB == 0 && isSTXDeployed))
			if needsJVMRewrite {
				jvmUpdates = append(jvmUpdates, jvmUpdate{
					key:             "jvm_worker_options",
					heapMB:          heapMB,
					containerMemory: memory,
					role:            "worker",
				})
			}
			workloadPatches = append(workloadPatches, roleWorkloadPatch{
				kind:                 current.Worker.WorkloadKind,
				name:                 current.Worker.WorkloadName,
				updateReplicas:       req.Worker != nil && req.Worker.Replicas != nil,
				replicas:             replicas,
				updateCPU:            req.Worker != nil && req.Worker.CPU != nil && strings.TrimSpace(cpu) != strings.TrimSpace(current.Worker.CPU),
				cpu:                  cpu,
				updateMemory:         memChanged,
				memory:               memory,
				updateServiceAccount: updateSA,
				serviceAccount:       targetSA,
				isSTXDeployed:        isSTXDeployed,
				updateNodeSelector:   selChanged,
				nodeSelector:         sel,
				updateTolerations:    tolChanged,
				tolerations:          tols,
				forceRollout:         needsJVMRewrite,
			})
		}
	}

	configHash := ""
	if len(jvmUpdates) > 0 && strings.TrimSpace(cfg.ConfigMapName) != "" {
		err = retry.RetryOnConflict(retry.DefaultRetry, func() error {
			cm, getErr := clientset.CoreV1().ConfigMaps(cfg.Namespace).Get(ctx, cfg.ConfigMapName, metav1.GetOptions{})
			if getErr != nil {
				return fmt.Errorf("k8s: get configmap %q failed: %w", cfg.ConfigMapName, getErr)
			}
			if cm.Data == nil {
				cm.Data = map[string]string{}
			}
			changed := false
			for _, u := range jvmUpdates {
				if !isSTXDeployed {
					if _, exists := cm.Data[u.key]; !exists {
						continue
					}
				}
				nextContent := rewriteJVMOptionsContent(cm.Data[u.key], u.heapMB, u.containerMemory, isSTXDeployed)
				if nextContent != cm.Data[u.key] {
					cm.Data[u.key] = nextContent
					changed = true
				}
			}
			if !changed {
				configHash = contentMapHash(cm.Data)
				return nil
			}
			if _, updateErr := clientset.CoreV1().ConfigMaps(cfg.Namespace).Update(ctx, cm, metav1.UpdateOptions{}); updateErr != nil {
				return updateErr
			}
			configHash = contentMapHash(cm.Data)
			return nil
		})
		if err != nil {
			if strings.HasPrefix(err.Error(), "k8s:") {
				return nil, err
			}
			return nil, fmt.Errorf("k8s: update configmap %q failed: %w", cfg.ConfigMapName, err)
		}
	}

	attachPreviewSink := isSTXDeployed &&
		req.PreviewSinkAttach != nil &&
		len(req.PreviewSinkAttach.JarBytes) > 0 &&
		strings.TrimSpace(req.PreviewSinkAttach.ClusterCode) != ""
	for i := range workloadPatches {
		if configHash != "" && workloadPatches[i].forceRollout && isSTXDeployed {
			workloadPatches[i].configHash = configHash
		}
		if attachPreviewSink {
			workloadPatches[i].previewSink = req.PreviewSinkAttach
		}
		if err := patchLiveWorkload(ctx, clientset, cfg.Namespace, workloadPatches[i]); err != nil {
			return nil, err
		}
	}

	return s.GetWorkloadSpec(ctx, cfg)
}

func (s *SessionManager) PatchProxyScheduling(ctx context.Context, cfg *SessionConfig, deploymentName string, serviceAccount *string, nodeSelector map[string]string, tolerations []Toleration) error {
	if strings.TrimSpace(deploymentName) == "" {
		return nil
	}
	clientset, err := s.manager.Clientset(ctx, cfg.HostID)
	if err != nil {
		return err
	}
	err = retry.RetryOnConflict(retry.DefaultRetry, func() error {
		dep, getErr := clientset.AppsV1().Deployments(cfg.Namespace).Get(ctx, deploymentName, metav1.GetOptions{})
		if apierrors.IsNotFound(getErr) {
			return nil
		}
		if getErr != nil {
			return fmt.Errorf("k8s: get proxy deployment %q failed: %w", deploymentName, getErr)
		}
		podSpec := &dep.Spec.Template.Spec
		changed := false
		nextSelector := cloneStringMap(NormalizeNodeSelector(nodeSelector))
		if !equalStringMaps(podSpec.NodeSelector, nextSelector) {
			podSpec.NodeSelector = nextSelector
			changed = true
		}
		nextTols := NormalizeTolerations(tolerations)
		if !equalTolerationSlices(fromCoreTolerations(podSpec.Tolerations), nextTols) {
			podSpec.Tolerations = ToCoreTolerations(nextTols)
			changed = true
		}
		if serviceAccount != nil {
			sa := strings.TrimSpace(*serviceAccount)
			if podSpec.ServiceAccountName != sa {
				podSpec.ServiceAccountName = sa
				changed = true
			}
		}
		if !changed {
			return nil
		}
		_, updateErr := clientset.AppsV1().Deployments(cfg.Namespace).Update(ctx, dep, metav1.UpdateOptions{})
		return updateErr
	})
	if err != nil {
		if strings.HasPrefix(err.Error(), "k8s:") {
			return err
		}
		return fmt.Errorf("k8s: update proxy deployment %q scheduling failed: %w", deploymentName, err)
	}
	return nil
}
