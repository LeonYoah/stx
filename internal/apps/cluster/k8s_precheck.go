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

package cluster

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	installerapp "github.com/LeonYoah/stx/internal/apps/installer"
	"github.com/LeonYoah/stx/internal/config"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/controlplaneurl"
	"github.com/LeonYoah/stx/internal/pkg/httpx"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/LeonYoah/stx/internal/pkg/locale"
	"github.com/gin-gonic/gin"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

type K8sPrecheckRequest struct {
	HostID             uint              `json:"host_id" binding:"required,min=1"`
	Namespace          string            `json:"namespace"`
	AccessMode         string            `json:"access_mode"`
	ClusterName        string            `json:"cluster_name"`
	ClusterCode        string            `json:"cluster_code"`
	DeploymentMode     string            `json:"deployment_mode"`
	Image              string            `json:"image"`
	Version            string            `json:"version"`
	ImagePullStrategy  string            `json:"image_pull_strategy"`
	ImagePullSecrets   string            `json:"image_pull_secrets"`
	ServiceAccount     string            `json:"service_account"`
	CheckpointPVC      string            `json:"checkpoint_pvc"`
	MasterReplicas     int               `json:"master_replicas"`
	HybridReplicas     int               `json:"hybrid_replicas"`
	MasterMemory       string            `json:"master_memory"`
	WorkerMemory       string            `json:"worker_memory"`
	HybridMemory       string            `json:"hybrid_memory"`
	JvmXmx             string            `json:"jvm_xmx"`
	MasterHeapMB       int               `json:"master_heap_mb"`
	WorkerHeapMB       int               `json:"worker_heap_mb"`
	HybridHeapMB       int               `json:"hybrid_heap_mb"`
	EnableEventChannel bool              `json:"enable_event_channel"`
	STXCallbackURL     string            `json:"stx_callback_url"`
	NodeSelector       map[string]string `json:"node_selector,omitempty"`
	MasterNodeSelector map[string]string `json:"master_node_selector,omitempty"`
	WorkerNodeSelector map[string]string `json:"worker_node_selector,omitempty"`
	Tolerations        []k8s.Toleration  `json:"tolerations,omitempty"`
	MasterTolerations  []k8s.Toleration  `json:"master_tolerations,omitempty"`
	WorkerTolerations  []k8s.Toleration  `json:"worker_tolerations,omitempty"`
}

type K8sPrecheckItem struct {
	Name    string `json:"name"`
	Passed  bool   `json:"passed"`
	Level   string `json:"level"`
	Message string `json:"message"`
}

type K8sPrecheckResult struct {
	Passed         bool               `json:"passed"`
	Items          []*K8sPrecheckItem `json:"items"`
	ControlPlaneNS string             `json:"control_plane_ns,omitempty"`
	ControlPlaneSA string             `json:"control_plane_sa,omitempty"`
}

func isK8sHostNotFoundError(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, k8s.ErrHostNotFound) || strings.Contains(strings.ToLower(err.Error()), "host not found")
}

func (s *Service) K8sPrecheck(ctx context.Context, req *K8sPrecheckRequest) (*K8sPrecheckResult, error) {
	if s.k8sManager == nil {
		return nil, fmt.Errorf("cluster: k8s dependencies not configured")
	}
	namespace := strings.TrimSpace(req.Namespace)
	if namespace == "" {
		namespace = "default"
	}
	result := &K8sPrecheckResult{Passed: true, Items: []*K8sPrecheckItem{}}
	add := func(name, level string, passed bool, message string) {
		result.Items = append(result.Items, &K8sPrecheckItem{Name: name, Level: level, Passed: passed, Message: message})
		if !passed && level == "error" {
			result.Passed = false
			logger.WarnF(ctx, "k8s session precheck failed: host_id=%d namespace=%s check=%s message=%s", req.HostID, namespace, name, message)
		}
	}

	clientset, err := s.k8sManager.Clientset(ctx, req.HostID)
	if err != nil {
		if isK8sHostNotFoundError(err) {
			logger.WarnF(ctx, "k8s session precheck host missing: host_id=%d namespace=%s check=host_not_found err=%v", req.HostID, namespace, err)
			add("host_not_found", "error", false, locale.Pick(ctx, "目标 K8s 主机不存在或已被删除，请刷新后重新选择", "Target Kubernetes host does not exist or was deleted; refresh and re-select a host"))
			return result, nil
		}
		logger.WarnF(ctx, "k8s session precheck connectivity failed: host_id=%d namespace=%s check=api_connectivity err=%v", req.HostID, namespace, err)
		add("api_connectivity", "error", false, fmt.Sprintf(locale.Pick(ctx, "Kubernetes API 不可达: %v", "Kubernetes API unreachable: %v"), err))
		return result, nil
	}
	cpNS, cpSA := s.k8sManager.WhoAmIServiceAccountRef(ctx, req.HostID)
	result.ControlPlaneNS = cpNS
	result.ControlPlaneSA = cpSA

	if _, err := clientset.CoreV1().Namespaces().Get(ctx, namespace, metav1.GetOptions{}); err != nil {
		if apierrors.IsForbidden(err) {
			if _, nsErr := clientset.CoreV1().ConfigMaps(namespace).List(ctx, metav1.ListOptions{Limit: 1}); nsErr != nil {
				add("api_connectivity", "error", false, fmt.Sprintf(locale.Pick(ctx, "无法访问命名空间 %q: %v", "cannot access namespace %q: %v"), namespace, nsErr))
			} else {
				add("api_connectivity", "info", true, fmt.Sprintf(locale.Pick(ctx, "API 可达（单命名空间授权模式，已验证目标命名空间 %q 可访问）", "API reachable (single-namespace mode, verified access to namespace %q)"), namespace))
			}
		} else if apierrors.IsNotFound(err) {
			add("api_connectivity", "warning", true, fmt.Sprintf(locale.Pick(ctx, "API 可达，但 namespace %q 不存在，部署时将自动创建", "API reachable, but namespace %q does not exist and will be created at deploy time"), namespace))
		} else {
			add("api_connectivity", "error", false, fmt.Sprintf(locale.Pick(ctx, "读取 namespace 失败: %v", "failed to read namespace: %v"), err))
		}
	} else {
		add("api_connectivity", "info", true, fmt.Sprintf(locale.Pick(ctx, "API 可达，namespace %q 存在", "API reachable, namespace %q exists"), namespace))
	}

	rbacItems, err := s.k8sManager.PrecheckRBAC(ctx, req.HostID, namespace)
	if err != nil {
		add("rbac", "error", false, fmt.Sprintf(locale.Pick(ctx, "RBAC 预检失败: %v", "RBAC precheck failed: %v"), err))
	} else {
		deniedRequired := []string{}
		for _, item := range rbacItems {
			if item.Scope != "" && item.Scope != k8s.RBACScopeRequired {
				continue
			}
			if !item.Allowed {
				deniedRequired = append(deniedRequired, fmt.Sprintf("%s(%s)", item.Resource, item.Verb))
			}
		}
		if len(deniedRequired) > 0 {
			add("rbac", "error", false, fmt.Sprintf(locale.Pick(ctx, "缺少必需权限: %s", "missing required permissions: %s"), strings.Join(deniedRequired, ", ")))
		} else {
			permMode := k8s.EvaluatePermissionMode(rbacItems)
			canManageRBAC := k8s.CanManageRBAC(rbacItems)
			switch {
			case permMode == k8s.PermissionModeFull:
				add("rbac", "info", true, locale.Pick(ctx, "RBAC 权限齐备（全面模式：支持跨命名空间与自动创建集群专属 RBAC）", "RBAC permissions complete (full mode: multi-namespace and auto per-cluster RBAC)"))
			case canManageRBAC:
				add("rbac", "info", true, locale.Pick(ctx, "RBAC 核心权限齐备（单命名空间模式，可自动创建集群专属 RBAC）", "Core RBAC permissions complete (single-namespace mode, auto per-cluster RBAC available)"))
			default:
				effectiveSA, _ := s.resolveK8sServiceAccountWithRBAC(ctx, req.HostID, namespace, req.ServiceAccount, rbacItems)
				if effectiveSA != "" && effectiveSA != "default" {
					add("rbac", "info", true, fmt.Sprintf(locale.Pick(ctx, "RBAC 核心权限齐备（最小权限模式，将使用预建 ServiceAccount %q）", "Core RBAC permissions complete (minimal mode, using pre-created ServiceAccount %q)"), effectiveSA))
				} else {
					add("rbac", "info", true, locale.Pick(ctx, "RBAC 核心权限齐备（最小权限模式，常驻集群使用默认 ServiceAccount 且关闭 Token 挂载）", "Core RBAC permissions complete (minimal mode; session pods use default ServiceAccount with token automount disabled)"))
				}
			}
		}

		metricsAllowed := false
		nodesAllowed := false
		nodesProxyAllowed := false
		for _, item := range rbacItems {
			switch {
			case item.Group == "metrics.k8s.io" && item.Resource == "pods" && item.Verb == "list":
				metricsAllowed = item.Allowed
			case item.Group == "" && item.Resource == "nodes" && item.Verb == "list":
				nodesAllowed = item.Allowed
			case item.Group == "" && item.Resource == "nodes/proxy" && item.Verb == "get":
				nodesProxyAllowed = item.Allowed
			}
		}
		if metricsAllowed {
			add("metrics_api", "info", true, locale.Pick(ctx, "可读取 metrics.k8s.io/pods，容器 CPU/内存监控可用", "metrics.k8s.io/pods is readable; container CPU and memory monitoring is available"))
		} else {
			add("metrics_api", "warning", true, locale.Pick(ctx, "缺少 metrics.k8s.io/pods 读取权限，容器 CPU/内存监控将不可用；不影响基础集群创建", "metrics.k8s.io/pods read permission is missing, so container CPU and memory monitoring will be unavailable; basic cluster creation is not blocked"))
		}
		if nodesAllowed && nodesProxyAllowed {
			add("node_metrics", "info", true, locale.Pick(ctx, "可读取 nodes 与 nodes/proxy，PVC 与节点压力监控可用", "nodes and nodes/proxy are readable; PVC and node pressure monitoring is available"))
		} else {
			add("node_metrics", "warning", true, locale.Pick(ctx, "缺少 nodes 或 nodes/proxy 读取权限，PVC 与节点压力监控将降级；不影响基础集群创建", "nodes or nodes/proxy read permission is missing, so PVC and node pressure monitoring will be degraded; basic cluster creation is not blocked"))
		}

		accessMode := strings.TrimSpace(req.AccessMode)
		if accessMode == "" {
			accessMode = string(k8s.AccessModeInCluster)
		}
		if accessMode != string(k8s.AccessModeInCluster) && accessMode != string(k8s.AccessModeExternal) {
			add("access_mode", "error", false, locale.Pick(ctx, "不支持的连接方式，仅支持集群内直连（in_cluster）或集群外入口（external）", "unsupported access_mode; only in_cluster or external are supported"))
		}
	}

	conflicts := []string{}

	code := strings.TrimSpace(req.ClusterCode)
	if code == "" {
		code = SanitizeClusterCode(req.ClusterName, 0)
	}
	if code != "" {
		names := k8s.ResourceNamesFor(code)
		for _, name := range []string{names.MasterSTS, names.WorkerSTS, names.MasterSTS + "-hybrid"} {
			if _, err := clientset.AppsV1().StatefulSets(namespace).Get(ctx, name, metav1.GetOptions{}); err == nil {
				conflicts = append(conflicts, "StatefulSet/"+name)
			}
		}
		for _, name := range []string{names.ClusterSvc, names.MasterSvc} {
			if _, err := clientset.CoreV1().Services(namespace).Get(ctx, name, metav1.GetOptions{}); err == nil {
				conflicts = append(conflicts, "Service/"+name)
			}
		}
		if _, err := clientset.CoreV1().ConfigMaps(namespace).Get(ctx, names.ConfigMap, metav1.GetOptions{}); err == nil {
			conflicts = append(conflicts, "ConfigMap/"+names.ConfigMap)
		}
	}
	if len(conflicts) > 0 {
		add("resource_conflict", "error", false, fmt.Sprintf(locale.Pick(ctx, "已存在同名资源: %s", "conflicting resources already exist: %s"), strings.Join(conflicts, ", ")))
	} else {
		add("resource_conflict", "info", true, locale.Pick(ctx, "无同名资源冲突", "no conflicting resources"))
	}

	missing := []string{}
	unverifiedObjects := []string{}
	manualSecrets := []string{}
	pvcProblems := []string{}
	if pvc := strings.TrimSpace(req.CheckpointPVC); pvc != "" {
		if claim, err := clientset.CoreV1().PersistentVolumeClaims(namespace).Get(ctx, pvc, metav1.GetOptions{}); err != nil {
			if apierrors.IsForbidden(err) {
				unverifiedObjects = append(unverifiedObjects, "PersistentVolumeClaim/"+pvc)
			} else {
				missing = append(missing, "PersistentVolumeClaim/"+pvc)
			}
		} else if claim != nil {
			if claim.Status.Phase != corev1.ClaimBound {
				pvcProblems = append(pvcProblems, fmt.Sprintf(locale.Pick(ctx, "PVC %q 当前状态为 %q，必须为 Bound", "PVC %q is %q and must be Bound"), pvc, claim.Status.Phase))
			}
			sharedReplicas := req.MasterReplicas
			if req.DeploymentMode == "hybrid" {
				sharedReplicas = req.HybridReplicas
				if sharedReplicas <= 0 {
					sharedReplicas = 2
				}
			} else if sharedReplicas <= 0 {
				sharedReplicas = 1
			}
			if sharedReplicas > 1 {
				rwx := false
				accessModes := claim.Spec.AccessModes
				if len(claim.Status.AccessModes) > 0 {
					accessModes = claim.Status.AccessModes
				}
				for _, mode := range accessModes {
					if mode == corev1.ReadWriteMany {
						rwx = true
						break
					}
				}
				if !rwx {
					pvcProblems = append(pvcProblems, fmt.Sprintf(locale.Pick(ctx, "PVC %q 将被 %d 个 Master/Hybrid 副本共享，但 AccessModes 不包含 ReadWriteMany，可能造成 Multi-Attach 卡死", "PVC %q is shared by %d master/hybrid replicas but AccessModes does not include ReadWriteMany, which can deadlock pods with Multi-Attach errors"), pvc, sharedReplicas))
				}
			}
		}
	}
	if len(pvcProblems) > 0 {
		add("checkpoint_pvc", "error", false, strings.Join(pvcProblems, "；"))
	} else if strings.TrimSpace(req.CheckpointPVC) != "" && len(missing) == 0 && len(unverifiedObjects) == 0 {
		add("checkpoint_pvc", "info", true, locale.Pick(ctx, "Checkpoint PVC 已绑定且访问模式满足副本共享要求", "checkpoint PVC is Bound and its access modes satisfy replica sharing"))
	}
	for _, secret := range strings.Split(req.ImagePullSecrets, ",") {
		secret = strings.TrimSpace(secret)
		if secret == "" {
			continue
		}
		manualSecrets = append(manualSecrets, secret)
		if _, err := clientset.CoreV1().Secrets(namespace).Get(ctx, secret, metav1.GetOptions{}); err != nil {
			if apierrors.IsForbidden(err) {
				unverifiedObjects = append(unverifiedObjects, "Secret/"+secret)
			} else {
				missing = append(missing, "Secret/"+secret)
			}
		}
	}
	saToCheck := strings.TrimSpace(req.ServiceAccount)
	if saToCheck == "" && s.hostProvider != nil {
		if hostInfo, hostErr := s.hostProvider.GetHostByID(ctx, req.HostID); hostErr == nil && hostInfo != nil {
			saToCheck = strings.TrimSpace(hostInfo.K8sDefaultServiceAccount)
		}
	}
	if saToCheck != "" {
		if _, err := clientset.CoreV1().ServiceAccounts(namespace).Get(ctx, saToCheck, metav1.GetOptions{}); err != nil {
			missing = append(missing, "ServiceAccount/"+saToCheck)
		}
	}
	if len(missing) > 0 {
		add("referenced_objects", "error", false, fmt.Sprintf(locale.Pick(ctx, "引用对象不存在: %s", "referenced objects do not exist: %s"), strings.Join(missing, ", ")))
	} else if len(unverifiedObjects) > 0 {
		add("referenced_objects", "warning", true, fmt.Sprintf(locale.Pick(ctx, "缺少对应读取权限，无法校验 %s 是否存在，请确认运维已在命名空间预建", "read permission absent, cannot verify %s; confirm it is pre-created in the namespace"), strings.Join(unverifiedObjects, ", ")))
	} else {
		add("referenced_objects", "info", true, locale.Pick(ctx, "引用的对象均存在或未引用", "referenced objects exist or are unused"))
	}

	s.precheckK8sImagePull(ctx, clientset, rbacItems, namespace, req.Image, saToCheck, req.ImagePullStrategy, manualSecrets, add)
	if !semverLikeTag(strings.TrimSpace(req.Version)) {
		add("version", "warning", true, fmt.Sprintf(locale.Pick(ctx, "版本 %q 不是确定性语义版本（如 3.1.0），配置渲染将按保守默认生成", "version %q is not a deterministic semver (e.g. 3.1.0); config rendering will fall back to conservative defaults"), req.Version))
	} else {
		add("version", "info", true, fmt.Sprintf(locale.Pick(ctx, "引擎版本 %s", "engine version %s"), req.Version))
	}

	sizingProblems := []string{}

	roleHeaps := []struct {
		role   string
		heapMi int
		memory string
	}{}
	if req.DeploymentMode == "hybrid" {
		roleHeaps = append(roleHeaps, struct {
			role   string
			heapMi int
			memory string
		}{"hybrid", req.HybridHeapMB, req.HybridMemory})
	} else {
		roleHeaps = append(roleHeaps,
			struct {
				role   string
				heapMi int
				memory string
			}{"master", req.MasterHeapMB, req.MasterMemory},
			struct {
				role   string
				heapMi int
				memory string
			}{"worker", req.WorkerHeapMB, req.WorkerMemory})
	}
	for _, rh := range roleHeaps {
		if rh.heapMi <= 0 {
			continue
		}
		raw := strings.TrimSpace(rh.memory)
		if raw == "" {
			continue
		}
		quantity, parseErr := resource.ParseQuantity(raw)
		if parseErr != nil {
			continue
		}
		containerMi := int(quantity.Value() / (1024 * 1024))
		if containerMi > 0 && rh.heapMi*5 > containerMi*4 {
			sizingProblems = append(sizingProblems, fmt.Sprintf(locale.Pick(ctx, "%s 堆 %dMi 超过容器内存 %dMi 的 80%%（%dMi）", "%s heap %dMi exceeds 80%% of container memory %dMi (%dMi)"), rh.role, rh.heapMi, containerMi, containerMi*4/5))
		}
	}

	sizingWarnings := []string{}
	noExplicitHeap := req.MasterHeapMB <= 0 && req.WorkerHeapMB <= 0 && req.HybridHeapMB <= 0 && strings.TrimSpace(req.JvmXmx) == ""
	if noExplicitHeap {
		memCheck := []struct {
			role string
			raw  string
		}{}
		if req.DeploymentMode == "hybrid" {
			memCheck = append(memCheck, struct {
				role string
				raw  string
			}{"hybrid", req.HybridMemory})
		} else {
			memCheck = append(memCheck,
				struct {
					role string
					raw  string
				}{"master", req.MasterMemory},
				struct {
					role string
					raw  string
				}{"worker", req.WorkerMemory})
		}
		for _, mem := range memCheck {
			if problem := validateContainerMemoryFloor(ctx, mem.role, mem.raw); problem != "" {
				sizingProblems = append(sizingProblems, problem)
				continue
			}
			if q, err := resource.ParseQuantity(strings.TrimSpace(mem.raw)); err == nil {
				containerMi := int(q.Value() / (1024 * 1024))
				derivedHeap := ((containerMi * 3 / 4) / 64) * 64
				offHeap := containerMi - derivedHeap
				if derivedHeap < 512 || offHeap < 512 {
					sizingWarnings = append(sizingWarnings, fmt.Sprintf(locale.Pick(ctx,
						"%s 堆 %d MB / 堆外 %d MB，大任务不建议低于 512 MB",
						"%s heap %d MB / off-heap %d MB; values below 512 MB are not recommended for large jobs"),
						mem.role, derivedHeap, offHeap))
				}
			}
		}
	} else {
		for _, rh := range roleHeaps {
			if rh.heapMi <= 0 {
				continue
			}
			if q, err := resource.ParseQuantity(strings.TrimSpace(rh.memory)); err == nil {
				containerMi := int(q.Value() / (1024 * 1024))
				offHeap := containerMi - rh.heapMi
				if containerMi > 0 && (rh.heapMi < 512 || offHeap < 512) {
					sizingWarnings = append(sizingWarnings, fmt.Sprintf(locale.Pick(ctx,
						"%s 堆 %d MB / 堆外 %d MB，大任务不建议低于 512 MB",
						"%s heap %d MB / off-heap %d MB; values below 512 MB are not recommended for large jobs"),
						rh.role, rh.heapMi, offHeap))
				}
			}
		}
	}
	if xmxMi := k8s.JVMHeapMaxMi("-Xmx" + strings.TrimSpace(req.JvmXmx)); xmxMi > 0 && req.MasterHeapMB <= 0 && req.WorkerHeapMB <= 0 && req.HybridHeapMB <= 0 {
		memories := []struct {
			role string
			raw  string
		}{}
		if req.DeploymentMode == "hybrid" {
			memories = append(memories, struct {
				role string
				raw  string
			}{"hybrid", req.HybridMemory})
		} else {
			memories = append(memories,
				struct {
					role string
					raw  string
				}{"master", req.MasterMemory},
				struct {
					role string
					raw  string
				}{"worker", req.WorkerMemory})
		}
		for _, mem := range memories {
			raw := strings.TrimSpace(mem.raw)
			if raw == "" {
				continue
			}
			quantity, parseErr := resource.ParseQuantity(raw)
			if parseErr != nil {
				sizingProblems = append(sizingProblems, fmt.Sprintf(locale.Pick(ctx, "%s 内存 %q 无法解析", "%s memory %q is unparseable"), mem.role, raw))
				continue
			}
			containerMi := int(quantity.Value() / (1024 * 1024))
			if containerMi > 0 && xmxMi*5 > containerMi*4 {
				sizingProblems = append(sizingProblems, fmt.Sprintf(locale.Pick(ctx, "JVM 堆 %dMi 超过 %s 容器内存 %dMi 的 80%%（%dMi）", "JVM heap %dMi exceeds 80%% of %s container memory %dMi (%dMi)"), xmxMi, mem.role, containerMi, containerMi*4/5))
			}
		}
	}
	eventChannelWarning := ""
	if req.EnableEventChannel {

		effective := strings.TrimSpace(req.STXCallbackURL)
		if effective == "" {
			effective = strings.TrimSpace(config.GetExternalURL())
		}
		if effective == "" {
			eventChannelWarning = locale.Pick(ctx, "事件通道已开启但控制面 app.external_url 未配置，引擎事件将无法回传；部署后可在集群详情的事件通道卡片覆写回调地址", "event channel is on but control-plane app.external_url is unset, so engine events cannot report back; override the callback in the cluster detail event channel card after deploy")
		} else if controlplaneurl.IsLoopbackURL(effective) {
			if strings.TrimSpace(req.STXCallbackURL) != "" {
				sizingProblems = append(sizingProblems, locale.Pick(ctx, "事件通道回调地址为回环地址，引擎 Pod 内无法到达控制面", "event channel callback address is loopback; engine pods cannot reach the control plane"))
			} else {
				eventChannelWarning = locale.Pick(ctx, "事件通道回调将继承控制面 app.external_url（回环地址），引擎 Pod 内无法到达；部署后可在集群详情的事件通道卡片覆写为 Pod 可达地址", "event channel callback inherits control-plane app.external_url (loopback), unreachable inside engine pods; override it with a pod-reachable address in the cluster detail event channel card after deploy")
			}
		}
	}
	if len(sizingProblems) > 0 {
		add("sizing", "error", false, strings.Join(sizingProblems, "；"))
	} else {
		warnings := append([]string{}, sizingWarnings...)
		if eventChannelWarning != "" {
			warnings = append(warnings, eventChannelWarning)
		}
		if len(warnings) > 0 {
			add("sizing", "warning", true, locale.Pick(ctx, "容器内存与堆配比合规；", "container memory and heap sizing compliant; ")+strings.Join(warnings, "；"))
		} else {
			add("sizing", "info", true, locale.Pick(ctx, "容器内存与堆配比合规（默认按容器内存 75% 推导，Xms = Xmx）", "container memory and heap sizing compliant (defaults to 75% of container memory with Xms = Xmx)"))
		}
	}

	s.appendK8sSchedulingPrecheck(ctx, req, add)
	return result, nil
}

func (s *Service) appendK8sSchedulingPrecheck(
	ctx context.Context,
	req *K8sPrecheckRequest,
	add func(name, level string, passed bool, message string),
) {
	hasScheduling := len(req.NodeSelector) > 0 ||
		len(req.MasterNodeSelector) > 0 ||
		len(req.WorkerNodeSelector) > 0 ||
		len(req.Tolerations) > 0 ||
		len(req.MasterTolerations) > 0 ||
		len(req.WorkerTolerations) > 0
	if !hasScheduling {
		return
	}

	var syntaxErrors []string
	for _, check := range []struct {
		field string
		m     map[string]string
	}{
		{"node_selector", req.NodeSelector},
		{"master_node_selector", req.MasterNodeSelector},
		{"worker_node_selector", req.WorkerNodeSelector},
	} {
		if err := k8s.ValidateNodeSelectorMap(check.m, check.field); err != nil {
			syntaxErrors = append(syntaxErrors, err.Error())
		}
	}
	for _, check := range []struct {
		field string
		tols  []k8s.Toleration
	}{
		{"tolerations", req.Tolerations},
		{"master_tolerations", req.MasterTolerations},
		{"worker_tolerations", req.WorkerTolerations},
	} {
		for _, tol := range check.tols {
			if err := k8s.ValidateTolerationSpec(tol, check.field); err != nil {
				syntaxErrors = append(syntaxErrors, err.Error())
			}
		}
	}
	if len(syntaxErrors) > 0 {
		add("node_scheduling", "error", false, strings.Join(syntaxErrors, "；"))
		return
	}

	catalog, err := s.k8sManager.InspectNodeScheduling(ctx, req.HostID)
	if err != nil || catalog == nil || !catalog.Available {
		add("node_scheduling", "info", true, locale.Pick(
			ctx,
			"节点标签与污点容忍格式校验通过（当前凭证无读取节点权限，已跳过节点匹配检查）",
			"Node labels and tolerations syntax is valid (node match check skipped without cluster node list permission)",
		))
		return
	}

	probeCfg := &k8s.SessionConfig{
		DeploymentMode:     strings.ToLower(strings.TrimSpace(req.DeploymentMode)),
		NodeSelector:       req.NodeSelector,
		MasterNodeSelector: req.MasterNodeSelector,
		WorkerNodeSelector: req.WorkerNodeSelector,
		Tolerations:        req.Tolerations,
		MasterTolerations:  req.MasterTolerations,
		WorkerTolerations:  req.WorkerTolerations,
	}
	roles := []string{"master", "worker"}
	if probeCfg.IsHybrid() {
		roles = []string{"hybrid"}
	}

	var warnings []string
	var summaries []string
	for _, role := range roles {
		sel := probeCfg.EffectiveNodeSelectorForRole(role)
		tols := probeCfg.EffectiveTolerationSpecsForRole(role)
		report := k8s.MatchNodesForScheduling(catalog.Nodes, sel, tols)
		if report.MatchedSchedulable == 0 {
			if report.MatchedBlockedByTaint > 0 {
				warnings = append(warnings, fmt.Sprintf(
					locale.Pick(ctx, "%s 匹配到 %d 个节点但全部存在未容忍污点，Pod 可能卡在 Pending", "%s matches %d node(s) but all have untolerated taints; pods may stay Pending"),
					role, report.MatchedBlockedByTaint,
				))
			} else {
				warnings = append(warnings, fmt.Sprintf(
					locale.Pick(ctx, "%s 当前未匹配到任何可调度节点，Pod 可能卡在 Pending", "%s matches 0 schedulable nodes; pods may stay Pending"),
					role,
				))
			}
		} else {
			summaries = append(summaries, fmt.Sprintf(
				locale.Pick(ctx, "%s 命中 %d 个可调度节点", "%s matches %d schedulable node(s)"),
				role, report.MatchedSchedulable,
			))
		}
	}
	if len(warnings) > 0 {
		add("node_scheduling", "warning", true, strings.Join(warnings, "；"))
		return
	}
	add("node_scheduling", "info", true, strings.Join(summaries, "；"))
}

// @Summary K8s 创建预检 / Kubernetes creation precheck
// @Tags clusters
// @Produce json
// @Param body body map[string]interface{} true "预检请求 / Precheck request"
// @Success 200 {object} map[string]interface{}
// @Router /api/v1/clusters/k8s/precheck [post]
func (h *Handler) K8sPrecheckHandler(c *gin.Context) {
	var req K8sPrecheckRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error_msg": httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	result, err := h.service.K8sPrecheck(c.Request.Context(), &req)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), gin.H{"error_msg": err.Error()})
		return
	}
	c.JSON(http.StatusOK, result)
}

func (s *Service) precheckK8sImagePull(
	ctx context.Context,
	clientset kubernetes.Interface,
	rbacItems []k8s.RBACCheckItem,
	namespace string,
	image string,
	serviceAccount string,
	rawStrategy string,
	manualSecrets []string,
	add func(name, level string, passed bool, msg string),
) {
	strategy := k8s.NormalizeImagePullStrategy(rawStrategy)
	imageHost := installerapp.RegistryImageHost(image)
	if strategy == k8s.ImagePullStrategyClusterGlobal {
		add("registry", "info", true, locale.Pick(ctx,
			"已选择由集群或命名空间全局拉取镜像（复用 SA、Webhook 或节点免密），不代建或注入 Secret",
			"Using cluster/namespace global image pull (SA, Webhook, or node credentials); no pull Secret will be created or injected"))
		return
	}
	if len(manualSecrets) > 0 {
		add("registry", "info", true, fmt.Sprintf(locale.Pick(ctx,
			"将使用指定的 imagePullSecrets（%s），不自动代建 Secret",
			"using specified imagePullSecrets (%s); skipping auto pull-secret creation"), strings.Join(manualSecrets, ", ")))
		return
	}
	if strategy == k8s.ImagePullStrategyManual {
		add("registry", "error", false, locale.Pick(ctx,
			"已选择「指定已有 Secret」，请填写或选择至少一个命名空间拉取 Secret",
			"Manual pull-secret strategy selected; specify at least one existing imagePullSecret"))
		return
	}
	if imageHost == "" {
		add("registry", "info", true, locale.Pick(ctx, "镜像仓库校验已跳过（镜像尚未填写）", "registry check skipped (image not specified)"))
		return
	}
	if saSecrets, saErr := k8s.ServiceAccountPullSecrets(ctx, clientset, namespace, serviceAccount); saErr == nil && len(saSecrets) > 0 {
		effectiveSA := strings.TrimSpace(serviceAccount)
		if effectiveSA == "" {
			effectiveSA = "default"
		}
		add("registry", "info", true, fmt.Sprintf(locale.Pick(ctx,
			"已检测到 ServiceAccount %q 绑定了拉取凭据（%s），将直接复用且不代建 Secret",
			"ServiceAccount %q already binds imagePullSecrets (%s); reusing without creating a Secret"),
			effectiveSA, strings.Join(saSecrets, ", ")))
		return
	}
	row, _ := s.findContainerRegistryByHost(ctx, imageHost)
	switch {
	case row != nil && row.HasCredentials():
		if len(rbacItems) > 0 && !k8s.CanManageSecrets(rbacItems) {
			add("registry", "error", false, fmt.Sprintf(locale.Pick(ctx,
				"仓库 %s 已登记凭据，但当前 K8s 凭据缺少命名空间 secrets(get/create/update) 权限，无法自动代建拉取 Secret；请授予 secrets 权限、切换为「集群已全局配置」，或指定已有 imagePullSecrets",
				"registry %s has credentials, but the K8s token lacks namespace secrets(get/create/update) permission to auto-create the pull secret; grant secrets permissions, switch to cluster-global pull, or specify an existing imagePullSecret"), imageHost))
		} else {
			add("registry", "info", true, fmt.Sprintf(locale.Pick(ctx,
				"仓库 %s 已登记（含凭据），拉取 Secret 将自动代建",
				"registry %s is registered with credentials; the pull secret will be materialized automatically"), imageHost))
		}
	case row != nil:
		if row.IsSystem {
			add("registry", "info", true, locale.Pick(ctx, "docker.io 官方仓库（匿名），无需拉取凭据", "docker.io official registry (anonymous), no pull credentials needed"))
		} else {
			add("registry", "info", true, fmt.Sprintf(locale.Pick(ctx, "仓库 %s 已登记（匿名）", "registry %s is registered (anonymous)"), imageHost))
		}
	case imageHost == installerapp.DockerHubRegistryHost:
		add("registry", "info", true, locale.Pick(ctx, "docker.io 公共镜像，无需凭据", "docker.io public image, no credentials needed"))
	default:
		add("registry", "warning", true, fmt.Sprintf(locale.Pick(ctx,
			"镜像仓库 %s 未在 STX 登记且未指定 imagePullSecrets；若集群未配置节点免密或 ServiceAccount 拉取凭据，拉取可能失败",
			"registry %s is unregistered and no imagePullSecrets were provided; ensure nodes have pull access or ServiceAccount credentials"), imageHost))
	}
}

func validateContainerMemoryFloor(ctx context.Context, role string, raw string) string {
	trimmed := strings.TrimSpace(raw)
	quantity, parseErr := resource.ParseQuantity(trimmed)
	if parseErr != nil {
		return fmt.Sprintf(locale.Pick(ctx, "%s 容器内存 %q 无法解析", "%s container memory %q is unparseable"), role, trimmed)
	}
	containerMi := int(quantity.Value() / (1024 * 1024))
	if containerMi < k8s.MinSessionContainerMemoryMi {
		return fmt.Sprintf(locale.Pick(ctx, "%s 容器内存 %d MB 低于下限 %d MB", "%s container memory %d MB is below the %d MB minimum"), role, containerMi, k8s.MinSessionContainerMemoryMi)
	}
	return ""
}
