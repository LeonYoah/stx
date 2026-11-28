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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	urlpkg "net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	installerapp "github.com/LeonYoah/stx/internal/apps/installer"
	pluginapp "github.com/LeonYoah/stx/internal/apps/plugin"
	"github.com/LeonYoah/stx/internal/pkg/infra"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/LeonYoah/stx/internal/pkg/locale"
	"github.com/LeonYoah/stx/internal/seatunnel"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// ErrK8sHostInvalid 表示创建 K8s 集群时引用的主机不存在或类型不符。
// ErrK8sHostInvalid means the referenced host is missing or not a kubernetes host.
var ErrK8sHostInvalid = errors.New("cluster: k8s host invalid or not kubernetes type")

// ErrEventCallbackLoopback 事件通道回调地址为回环/未指定地址，引擎 Pod 内无法到达控制面。
// ErrEventCallbackLoopback rejects loopback/unspecified event callback addresses that
// engine pods can never reach the control plane through.
var ErrEventCallbackLoopback = errors.New("cluster: event channel callback URL host is loopback; inside engine pods it resolves to the container itself, not the STX control plane")

// SetK8sDependencies 注入 K8s 依赖；jarLoader 读取伴生 Proxy jar 字节，生产实现从 lib/ 加载。
// SetK8sDependencies injects K8s dependencies; jarLoader loads companion proxy jar bytes
// (production implementation reads from lib/).
func (s *Service) SetK8sDependencies(mgr *k8s.ClientManager, jarLoader k8s.ProxyJarLoader, hostTypeChecker K8sHostTypeChecker) {
	s.k8sManager = mgr
	s.k8sJarLoader = jarLoader
	s.k8sHostTypeChecker = hostTypeChecker
}

// K8sHostTypeChecker 解耦 host 域：只回答「该主机是否为 kubernetes 类型」。
// K8sHostTypeChecker decouples the host domain: it only answers whether a host is kubernetes-typed.
type K8sHostTypeChecker func(ctx context.Context, hostID uint) (isK8s bool, err error)

// K8sClusterCreateRequest 是 K8s 集群创建请求（纳管或一键部署共用）。
// K8sClusterCreateRequest is the K8s cluster creation request shared by adopt and deploy flows.
type K8sClusterCreateRequest struct {
	Name        string `json:"name" binding:"required"`
	ClusterCode string `json:"cluster_code"`
	Description string `json:"description"`
	Version     string `json:"version"`
	HostID      uint   `json:"host_id" binding:"required"`
	// management_source: adopted / stx_deployed
	ManagementSource   string `json:"management_source" binding:"required"`
	Namespace          string `json:"namespace" binding:"required"`
	AccessMode         string `json:"access_mode"`
	ExternalBaseURL    string `json:"external_base_url"`
	Image              string `json:"image"`
	ImagePullPolicy    string `json:"image_pull_policy"`
	ServiceAccount     string `json:"service_account"`
	MasterWorkloadKind string `json:"master_workload_kind"`
	MasterWorkloadName string `json:"master_workload_name"`
	MasterReplicas     int    `json:"master_replicas"`
	WorkerWorkloadKind string `json:"worker_workload_kind"`
	WorkerWorkloadName string `json:"worker_workload_name"`
	WorkerReplicas     int    `json:"worker_replicas"`
	MasterServiceName  string `json:"master_service_name"`
	ClusterServiceName string `json:"cluster_service_name"`
	MasterHTTPPort     int    `json:"master_http_port"`
	MasterNodePort     int    `json:"master_node_port"`
	HazelcastPort      int    `json:"hazelcast_port"`
	MetricsPort        int    `json:"metrics_port"`
	MetricsPath        string `json:"metrics_path"`
	ConfigMapName      string `json:"configmap_name"`
	LabelSelector      string `json:"label_selector"`
	// JavaProxy STX Java Proxy 配置；缺省自动托管部署。
	// JavaProxy holds STX Java Proxy settings; managed deployment is the default.
	JavaProxyMode        string `json:"java_proxy_mode"`
	JavaProxyJVMOpts     string `json:"java_proxy_jvm_opts"`
	JavaProxyExternalURL string `json:"java_proxy_external_url"`
	JavaProxyPort        int    `json:"java_proxy_port"`
	JavaProxyNodePort    int    `json:"java_proxy_node_port"`
	MasterCPU            string `json:"master_cpu"`
	MasterMemory         string `json:"master_memory"`
	WorkerCPU            string `json:"worker_cpu"`
	WorkerMemory         string `json:"worker_memory"`
	CheckpointPVC        string `json:"checkpoint_pvc"`
	DataStorageClass     string `json:"data_storage_class"`
	DataSize             string `json:"data_size"`
	// 统一创建向导扩展字段：均为可选，空值保持既有渲染行为。
	// Unified wizard extension fields: all optional, empty keeps existing rendering.
	ImagePullStrategy string `json:"image_pull_strategy"`
	ImagePullSecrets  string `json:"image_pull_secrets"`
	DeploymentMode   string `json:"deployment_mode"`
	HybridReplicas   int    `json:"hybrid_replicas"`
	HybridCPU        string `json:"hybrid_cpu"`
	HybridMemory     string `json:"hybrid_memory"`
	// JVM/Runtime/Checkpoint/IMAP 草稿直接复用 k8s 包类型，前后端同构。
	// JVM/Runtime/Checkpoint/IMAP drafts reuse the k8s package types so frontend and
	// backend share one shape.
	EnableEventChannel bool                      `json:"enable_event_channel"`
	STXCallbackURL     string                    `json:"stx_callback_url"`
	JVM                *k8s.SessionJVMConfig     `json:"jvm,omitempty"`
	Runtime            *k8s.SessionRuntimeConfig `json:"runtime,omitempty"`
	Checkpoint         *k8s.SessionStorageSpec   `json:"checkpoint,omitempty"`
	IMAP               *k8s.SessionStorageSpec   `json:"imap,omitempty"`
}

// sessionConfigFromRequest 将请求映射为 SessionConfig 并应用默认值与端口契约校验。
// sessionConfigFromRequest maps the request into a SessionConfig, applying defaults and
// port-contract validation.
func sessionConfigFromRequest(req *K8sClusterCreateRequest) (*k8s.SessionConfig, error) {
	cfg := &k8s.SessionConfig{
		HostID:             req.HostID,
		Version:            req.Version,
		Namespace:          req.Namespace,
		ManagementSource:   k8s.ManagementSource(req.ManagementSource),
		AccessMode:         k8s.AccessMode(req.AccessMode),
		ExternalBaseURL:    req.ExternalBaseURL,
		Image:              req.Image,
		ImagePullPolicy:    req.ImagePullPolicy,
		ServiceAccount:     req.ServiceAccount,
		MasterWorkloadKind: req.MasterWorkloadKind,
		MasterWorkloadName: req.MasterWorkloadName,
		MasterReplicas:     req.MasterReplicas,
		WorkerWorkloadKind: req.WorkerWorkloadKind,
		WorkerWorkloadName: req.WorkerWorkloadName,
		WorkerReplicas:     req.WorkerReplicas,
		MasterServiceName:  req.MasterServiceName,
		ClusterServiceName: req.ClusterServiceName,
		MasterHTTPPort:     req.MasterHTTPPort,
		MasterNodePort:     req.MasterNodePort,
		HazelcastPort:      req.HazelcastPort,
		MetricsPort:        req.MetricsPort,
		MetricsPath:        req.MetricsPath,
		ConfigMapName:      req.ConfigMapName,
		LabelSelector:      req.LabelSelector,
	}
	cfg.JavaProxy.Mode = k8s.JavaProxyMode(req.JavaProxyMode)
	cfg.JavaProxy.JVMOpts = req.JavaProxyJVMOpts
	cfg.JavaProxy.ExternalURL = req.JavaProxyExternalURL
	if req.JavaProxyPort > 0 {
		cfg.JavaProxy.Port = req.JavaProxyPort
	}
	if req.JavaProxyNodePort > 0 {
		cfg.JavaProxy.NodePort = req.JavaProxyNodePort
	}
	cfg.Resources.Master.CPU = req.MasterCPU
	cfg.Resources.Master.Memory = req.MasterMemory
	cfg.Resources.Worker.CPU = req.WorkerCPU
	cfg.Resources.Worker.Memory = req.WorkerMemory
	cfg.Storage.CheckpointPVC = req.CheckpointPVC
	cfg.Storage.DataStorageClass = req.DataStorageClass
	cfg.Storage.DataSize = req.DataSize
	cfg.DeploymentMode = strings.ToLower(strings.TrimSpace(req.DeploymentMode))
	cfg.HybridReplicas = req.HybridReplicas
	if req.HybridCPU != "" || req.HybridMemory != "" {
		cfg.Resources.Hybrid = &k8s.ResourceRequirement{CPU: req.HybridCPU, Memory: req.HybridMemory}
	}
	cfg.ImagePullStrategy = k8s.NormalizeImagePullStrategy(req.ImagePullStrategy)
	if cfg.ImagePullStrategy != k8s.ImagePullStrategyClusterGlobal {
		for _, secret := range strings.Split(req.ImagePullSecrets, ",") {
			if trimmed := strings.TrimSpace(secret); trimmed != "" {
				cfg.ImagePullSecrets = append(cfg.ImagePullSecrets, trimmed)
			}
		}
	}
	cfg.JVM = req.JVM
	cfg.Runtime = req.Runtime
	cfg.Checkpoint = req.Checkpoint
	cfg.IMAP = req.IMAP
	cfg.ApplyDefaults()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// deploymentModeFromRequest 按请求形态写集群实体，hybrid 误判会导致健康检查与生命周期
// 全部按分离双 workload 统计而永远红。
// deploymentModeFromRequest persists the requested topology onto the cluster entity;
// misclassifying hybrid makes health checks and lifecycle expect two separated workloads
// and stay red forever.
func deploymentModeFromRequest(req *K8sClusterCreateRequest) DeploymentMode {
	if strings.EqualFold(strings.TrimSpace(req.DeploymentMode), "hybrid") {
		return DeploymentModeHybrid
	}
	return DeploymentModeSeparated
}

// k8sConfigJSON 将 SessionConfig 序列化为 Config["kubernetes"] 的 JSON 对象。
// k8sConfigJSON serializes the SessionConfig into the Config["kubernetes"] JSON object.
func k8sConfigJSON(cfg *k8s.SessionConfig) (map[string]interface{}, error) {
	raw, err := json.Marshal(cfg)
	if err != nil {
		return nil, err
	}
	var out map[string]interface{}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// K8sProxyStatus 伴生 Proxy 健康视图，保存接口一并返回给前端展示。
// K8sProxyStatus is the companion proxy health view returned alongside save responses.
type K8sProxyStatus struct {
	Healthy    bool     `json:"healthy"`
	Message    string   `json:"message,omitempty"`
	PodPhase   string   `json:"pod_phase,omitempty"`
	PodEvents  []string `json:"pod_events,omitempty"`
	ServiceURL string   `json:"service_url,omitempty"`
}

// CreateKubernetesResult 创建结果：集群实体 + 伴生 Proxy 状态（失败不阻断保存）。
// CreateKubernetesResult pairs the cluster entity with companion proxy status
// (proxy failure does not block saving).
type CreateKubernetesResult struct {
	Cluster             *Cluster        `json:"cluster"`
	ProxyStatus         *K8sProxyStatus `json:"proxy_status,omitempty"`
	EventChannelWarning string          `json:"event_channel_warning,omitempty"`
}

// CreateKubernetes 创建 K8s 集群：stx_deployed 先落 K8s 资源，adopted 直接引用既有 Workload；
// 两者保存后都自动拉起伴生 Proxy 并经 K8sTransport 探活 /healthz。
// CreateKubernetes creates a K8s cluster: stx_deployed provisions K8s resources first while
// adopted references existing workloads; both auto-start the companion proxy after saving and
// probe /healthz through K8sTransport.
func (s *Service) CreateKubernetes(ctx context.Context, req *K8sClusterCreateRequest) (*CreateKubernetesResult, error) {
	if s.k8sManager == nil {
		return nil, errors.New("cluster: k8s dependencies not configured")
	}
	if s.k8sHostTypeChecker != nil {
		isK8s, err := s.k8sHostTypeChecker(ctx, req.HostID)
		if err != nil {
			return nil, err
		}
		if !isK8s {
			return nil, ErrK8sHostInvalid
		}
	}

	exists, err := s.repo.GetByName(ctx, req.Name)
	if err != nil && !errors.Is(err, ErrClusterNotFound) {
		return nil, err
	}
	if exists != nil {
		return nil, ErrClusterNameDuplicate
	}

	code := req.ClusterCode
	if code == "" {
		code = SanitizeClusterCode(req.Name, 0)
	}

	// 纯校验全部前置：在任何 DB 写入与 K8s 资源创建之前失败直接返回，
	// 不留半成品记录也无孤儿资源可清。
	// All pure validation happens first: failures return before any DB write or
	// K8s resource creation, leaving neither half-baked rows nor orphans to clean.
	cfg, err := sessionConfigFromRequest(req)
	if err != nil {
		return nil, err
	}
	if req.EnableEventChannel && strings.TrimSpace(req.STXCallbackURL) != "" {
		// 回环预检：用户显式覆写回环地址必然后报失败，在创建任何资源前 400。
		// Loopback pre-check: an explicit loopback override guarantees report failure,
		// so reject with 400 before creating any resource.
		override := strings.TrimSpace(req.STXCallbackURL)
		parsed, parseErr := urlpkg.Parse(override)
		if parseErr != nil || parsed == nil || IsLoopbackCallbackHost(parsed.Hostname()) {
			return nil, ErrEventCallbackLoopback
		}
	}

	initialStatus := ClusterStatusCreated
	if cfg.ManagementSource == k8s.ManagementSourceSTXDeployed {
		// stx_deployed 初始即 deploying：部署中的集群由健康检查在 Pod 全部 Ready
		// 且 master /overview 可达后自动收敛 running，绝不先谎报 running。
		// stx_deployed starts as deploying: health checks converge it to running only
		// after every pod is Ready and the master /overview answers — never lie
		// running up front.
		initialStatus = ClusterStatusDeploying
	}
	cluster := &Cluster{
		Name:           req.Name,
		ClusterCode:    code,
		Description:    req.Description,
		Version:        req.Version,
		DeploymentMode: deploymentModeFromRequest(req),
		Status:         initialStatus,
		InfraType:      string(infra.TypeK8sSession),
		K8sHostID:      &req.HostID,
		Config:         ClusterConfig{},
	}
	// stx_deployed 采用确定性命名回填工作负载/服务/ConfigMap，保证伴生 Proxy 克隆与
	// 后续运维（scale/rollout/logs）不依赖用户显式输入；adopted 必须保留用户输入的既有命名。
	// stx_deployed backfills workload/service/ConfigMap names with deterministic naming so
	// proxy cloning and later operations (scale/rollout/logs) don't depend on explicit input;
	// adopted clusters must keep the user-supplied existing names.
	if cfg.ManagementSource == k8s.ManagementSourceSTXDeployed {
		names := k8s.ResourceNamesFor(cluster.EffectiveClusterCode())
		if cfg.IsHybrid() {
			// hybrid 形态只有混合 StatefulSet：回填 HybridWorkloadName 且保持分离命名为空，
			// 避免运维操作误查不存在的 master/worker StatefulSet。
			// Hybrid topology has only the mixed StatefulSet: backfill HybridWorkloadName and
			// keep the separated names empty so operations never probe nonexistent
			// master/worker StatefulSets.
			if cfg.HybridWorkloadName == "" {
				cfg.HybridWorkloadName = names.MasterSTS + "-hybrid"
			}
		} else {
			if cfg.MasterWorkloadName == "" {
				cfg.MasterWorkloadName = names.MasterSTS
			}
			if cfg.WorkerWorkloadName == "" {
				cfg.WorkerWorkloadName = names.WorkerSTS
			}
		}
		if cfg.MasterServiceName == "" {
			cfg.MasterServiceName = names.MasterSvc
		}
		if cfg.ClusterServiceName == "" {
			cfg.ClusterServiceName = names.ClusterSvc
		}
		if cfg.ConfigMapName == "" {
			cfg.ConfigMapName = names.ConfigMap
		}
		if cfg.LabelSelector == "" {
			cfg.LabelSelector = k8s.LabelClusterCodeKey + "=" + cluster.EffectiveClusterCode()
		}
	}
	if cfg.ManagementSource != k8s.ManagementSourceSTXDeployed {
		// adopted 纳管先真查：namespace/workload/service/configmap 任一缺失即 400 列明，
		// 不创建任何 DB 记录，避免脏数据。
		// Adopted clusters are verified for real first: any missing
		// namespace/workload/service/configmap yields a 400 listing every absent object,
		// and no DB row is ever created.
		if missing := verifyAdoptedK8sObjectsExist(ctx, s.k8sManager, cfg); len(missing) > 0 {
			return nil, fmt.Errorf("%s: %s", locale.Pick(ctx, "纳管对象在 K8s 中不存在", "adoption targets missing in Kubernetes"), strings.Join(missing, "；"))
		}
	}

	if err := s.repo.Create(ctx, cluster); err != nil {
		return nil, err
	}

	if cfg.ManagementSource == k8s.ManagementSourceSTXDeployed {
		// 注册镜像携带私有仓库凭据时，先在目标 namespace 代建 dockerconfigjson Secret
		// 并并入 imagePullSecrets：用户零 kubectl 操作即可拉取私有镜像。
		// When the registered image carries private-registry credentials, materialize the
		// dockerconfigjson secret in the target namespace and merge it into imagePullSecrets
		// so private pulls need zero manual kubectl work.
		if err := s.ensureK8sRegistryCredential(ctx, cfg, cluster); err != nil {
			_ = s.repo.Delete(ctx, cluster.ID)
			return nil, err
		}
		resolvedSA, createRBAC := s.resolveK8sServiceAccountWithRBAC(ctx, req.HostID, cfg.Namespace, cfg.ServiceAccount, nil)
		cfg.ServiceAccount = resolvedSA
		deployer := k8s.NewSessionManager(s.k8sManager)
		if _, err := deployer.Deploy(ctx, &k8s.DeployOptions{Config: cfg, ClusterCode: cluster.EffectiveClusterCode(), ClusterID: cluster.ID, CreateRBAC: createRBAC}); err != nil {
			// 中途失败按归属标签逆序回收 stx 自建的资源（保留用户既有资源）：
			// 回收成功则删库返回原始错误；回收失败保留记录并标记 error 供人工重试。
			// A mid-deploy failure cleans up stx-created resources in reverse order by
			// ownership labels (user resources are never touched): successful cleanup
			// deletes the row and returns the original error; failed cleanup keeps the
			// row, marks it error with a summary so it can be retried manually.
			cleanupErr := cleanupFailedK8sDeploy(ctx, s.k8sManager, cfg, cluster.EffectiveClusterCode())
			if cleanupErr == nil {
				_ = s.repo.Delete(ctx, cluster.ID)
				return nil, fmt.Errorf("deploy kubernetes resources: %w", err)
			}
			cluster.Status = ClusterStatusError
			cluster.Config["deploy_error"] = fmt.Sprintf("%s: %v; cleanup: %v", locale.Pick(ctx, "部署失败且自动回收不完整", "deploy failed and automatic cleanup incomplete"), err, cleanupErr)
			_ = s.repo.Update(ctx, cluster)
			return nil, fmt.Errorf("deploy kubernetes resources: %w", err)
		}
	}

	k8sJSON, err := k8sConfigJSON(cfg)
	if err != nil {
		return nil, err
	}
	cluster.Config["kubernetes"] = k8sJSON
	// adopted 纳管成功即 running（对象已验证存在）；stx_deployed 保持 deploying，
	// 由健康检查在 Pod 全部 Ready 且 master /overview 200 后自动收敛 running。
	// Adopted clusters go running immediately (objects verified present); stx_deployed
	// stays deploying until health checks converge it to running once every pod is
	// Ready and master /overview answers 200.
	if cfg.ManagementSource != k8s.ManagementSourceSTXDeployed {
		cluster.Status = ClusterStatusRunning
	}
	if err := s.repo.Update(ctx, cluster); err != nil {
		return nil, err
	}

	var eventChannelErr error
	if req.EnableEventChannel && s.k8sEventChannelEnabler != nil {
		// 此时 Pod 仍在拉镜像/启动，ConfigMap 写入几乎总是先于引擎进程读取；
		// 失败不阻断集群创建，返回 warning 由前端提示稍后手工开启。
		// Pods are still pulling images/starting at this point, so the ConfigMap write
		// almost always lands before the engine process reads it; a failure does not
		// block cluster creation and is surfaced as a warning so the user can enable
		// the channel manually later.
		eventChannelErr = s.k8sEventChannelEnabler.EnableEventChannelForK8sDeploy(ctx, cluster.ID, req.Version, req.STXCallbackURL)
	}
	proxyStatus := s.EnsureK8sJavaProxy(ctx, cluster)
	result := &CreateKubernetesResult{Cluster: cluster, ProxyStatus: proxyStatus}
	if eventChannelErr != nil {
		result.EventChannelWarning = eventChannelErr.Error()
	}
	return result, nil
}

// resolveK8sServiceAccountWithRBAC 在无建 RBAC 权限的最小授权模式或主机配置了默认 SA 时，
// 依次按「显式指定 -> 主机默认 SA -> seatunnel-runner -> default」确定工作负载 ServiceAccount 与是否代建 RBAC。
// resolveK8sServiceAccountWithRBAC resolves the workload ServiceAccount and whether STX should
// provision per-cluster RBAC (explicit SA -> host default SA -> seatunnel-runner -> default).
func (s *Service) resolveK8sServiceAccountWithRBAC(ctx context.Context, hostID uint, namespace, explicitSA string, precomputedRBAC []k8s.RBACCheckItem) (string, bool) {
	if sa := strings.TrimSpace(explicitSA); sa != "" {
		return sa, false
	}
	if s.hostProvider != nil && hostID > 0 {
		if hostInfo, err := s.hostProvider.GetHostByID(ctx, hostID); err == nil && hostInfo != nil {
			if sa := strings.TrimSpace(hostInfo.K8sDefaultServiceAccount); sa != "" {
				return sa, false
			}
		}
	}
	if s.k8sManager == nil || hostID == 0 {
		return "", true
	}
	rbacItems := precomputedRBAC
	if len(rbacItems) == 0 {
		var err error
		rbacItems, err = s.k8sManager.PrecheckRBAC(ctx, hostID, namespace)
		if err != nil {
			return "", true
		}
	}
	if k8s.AllRequiredRBACAllowed(rbacItems) && !k8s.CanManageRBAC(rbacItems) {
		if clientset, err := s.k8sManager.Clientset(ctx, hostID); err == nil {
			if _, getErr := clientset.CoreV1().ServiceAccounts(namespace).Get(ctx, k8s.DefaultSeaTunnelRunnerServiceAccount, metav1.GetOptions{}); getErr == nil {
				return k8s.DefaultSeaTunnelRunnerServiceAccount, false
			}
		}
		return "default", false
	}
	return "", true
}

// resolveK8sJavaProxyTarget 解析 STX Java Proxy 实际目标配置与集群标识（含 reuse_cluster 跳转）。
// resolveK8sJavaProxyTarget resolves the effective STX Java Proxy config and cluster code (following reuse_cluster).
func (s *Service) resolveK8sJavaProxyTarget(ctx context.Context, cluster *Cluster) (*k8s.SessionConfig, string, error) {
	cfg := cluster.K8sSessionConfig()
	if cfg == nil {
		return nil, "", errors.New("cluster: k8s session config missing")
	}
	targetCfg := cfg
	targetCode := cluster.EffectiveClusterCode()
	if cfg.JavaProxy.Mode == k8s.JavaProxyModeReuseCluster && cfg.JavaProxy.ReuseClusterID > 0 {
		if reuse, err := s.repo.GetByID(ctx, cfg.JavaProxy.ReuseClusterID, false); err == nil && reuse != nil {
			if reuseCfg := reuse.K8sSessionConfig(); reuseCfg != nil {
				targetCfg = reuseCfg
				targetCode = reuse.EffectiveClusterCode()
			}
		}
	}
	return targetCfg, targetCode, nil
}

// EnsureK8sJavaProxy 拉起 STX Java Proxy 并探活 /healthz；失败返回状态不报错（不阻断保存）。
// EnsureK8sJavaProxy starts STX Java Proxy and probes /healthz; failures are reported
// in the returned status without erroring out (never blocking the save).
func (s *Service) EnsureK8sJavaProxy(ctx context.Context, cluster *Cluster) *K8sProxyStatus {
	status := &K8sProxyStatus{PodEvents: []string{}}
	cfg := cluster.K8sSessionConfig()
	if cfg == nil || s.k8sManager == nil || s.k8sJarLoader == nil {
		status.Message = "k8s session config or dependencies missing"
		return status
	}
	mode := cfg.JavaProxy.Mode
	if mode == "" {
		mode = k8s.JavaProxyModeManaged
	}
	if mode == k8s.JavaProxyModeDisabled {
		status.Message = "java proxy disabled"
		return status
	}

	code := cluster.EffectiveClusterCode()
	proxyMgr := k8s.NewJavaProxyManager(s.k8sManager, s.k8sJarLoader)
	if mode == k8s.JavaProxyModeManaged {
		epoch := seatunnel.ProxyEpochForVersion(cluster.Version)
		if _, err := proxyMgr.EnsureProxy(ctx, cfg, code, cluster.ID, epoch); err != nil {
			status.Message = err.Error()
			return status
		}
	}

	// external 模式直连用户自备 Proxy；managed/reuse 统一经 ResolveJavaProxyBaseURL（外部主机自动走 NodePort）。
	// External mode probes the user-provided proxy directly; managed/reuse resolve via ResolveJavaProxyBaseURL (auto NodePort for external hosts).
	if mode == k8s.JavaProxyModeExternal {
		if cfg.JavaProxy.ExternalURL == "" {
			status.Message = "java proxy external_url is empty"
			return status
		}
		status.ServiceURL = strings.TrimRight(cfg.JavaProxy.ExternalURL, "/")
		probeExternalProxy(status, status.ServiceURL)
		return status
	}
	targetCfg, targetCode, err := s.resolveK8sJavaProxyTarget(ctx, cluster)
	if err != nil {
		status.Message = err.Error()
		return status
	}
	baseURL, err := k8s.ResolveJavaProxyBaseURL(ctx, s.k8sManager, targetCfg, targetCode)
	if err != nil {
		status.Message = err.Error()
		return status
	}
	status.ServiceURL = baseURL

	transport := k8s.NewTransport(s.k8sManager, targetCfg.HostID, targetCfg.Namespace, targetCfg.AccessMode, targetCfg.ExternalBaseURL)
	client, err := transport.HTTPClient(ctx, 5*time.Second)
	if err != nil {
		status.Message = err.Error()
		return status
	}

	// 探活采用短等待（就绪即返回），超时不阻断保存：前端展示 proxy_status 与 PodEvents 并可一键重试。
	// The probe uses a short wait (returning as soon as ready); timeout never blocks saving —
	// the UI shows proxy_status with pod events and offers one-click retry.
	deadline := time.Now().Add(18 * time.Second)
	for {
		resp, err := client.Get(baseURL + "/healthz")
		if err == nil && resp.StatusCode == http.StatusOK {
			resp.Body.Close()
			status.Healthy = true
			break
		}
		if resp != nil {
			resp.Body.Close()
		}
		if time.Now().After(deadline) {
			status.Message = "proxy healthz probe timeout"
			if ps, psErr := proxyMgr.GetProxyStatus(ctx, cfg, code); psErr == nil && ps != nil {
				status.PodEvents = ps.PodEvents
			}
			break
		}
		select {
		case <-ctx.Done():
			status.Message = ctx.Err().Error()
			return status
		case <-time.After(3 * time.Second):
		}
	}
	return status
}

// probeExternalProxy 对外部 Proxy 做一次短探活；失败仅落状态不报错。
// probeExternalProxy runs one short health probe against an external proxy; failures only
// land in the status without erroring.
func probeExternalProxy(status *K8sProxyStatus, baseURL string) {
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(baseURL + "/healthz")
	if err != nil {
		status.Message = err.Error()
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		status.Healthy = true
		return
	}
	status.Message = fmt.Sprintf("external proxy healthz status %d", resp.StatusCode)
}

// DeleteK8sJavaProxy 仅清理伴生 Proxy（adopted 删除边界内唯一允许触碰的 K8s 资源）。
// DeleteK8sJavaProxy removes only the companion proxy — the single K8s resource the adopted
// deletion boundary is allowed to touch.
func (s *Service) DeleteK8sJavaProxy(ctx context.Context, cluster *Cluster) error {
	cfg := cluster.K8sSessionConfig()
	if cfg == nil || s.k8sManager == nil {
		return nil
	}
	proxyMgr := k8s.NewJavaProxyManager(s.k8sManager, s.k8sJarLoader)
	return proxyMgr.DeleteProxy(ctx, cfg, cluster.EffectiveClusterCode())
}

// UninstallK8sSession 卸载 stx_deployed 集群的 K8s 资源（显式勾选才调用；永不删外部 PVC）。
// UninstallK8sSession tears down stx_deployed K8s resources (only when explicitly confirmed;
// external PVCs are never deleted).
func (s *Service) UninstallK8sSession(ctx context.Context, cluster *Cluster) error {
	cfg := cluster.K8sSessionConfig()
	if cfg == nil || s.k8sManager == nil {
		return nil
	}
	if cfg.ManagementSource != k8s.ManagementSourceSTXDeployed {
		return errors.New("cluster: uninstall only applies to stx_deployed clusters")
	}
	deployer := k8s.NewSessionManager(s.k8sManager)
	return deployer.Uninstall(ctx, cfg, cluster.EffectiveClusterCode())
}

// ScaleK8sComponent 扩缩容 master/worker StatefulSet。
// ScaleK8sComponent scales the master/worker StatefulSet.
func (s *Service) ScaleK8sComponent(ctx context.Context, cluster *Cluster, component string, replicas int) error {
	cfg, err := s.requireK8sSession(cluster)
	if err != nil {
		return err
	}
	if replicas < 0 || replicas > 50 {
		return errors.New("cluster: replicas out of range")
	}
	ops := k8s.NewSessionManager(s.k8sManager)
	if err := ops.Scale(ctx, cfg, component, replicas); err != nil {
		return err
	}
	// 扩缩容成功后同步持久化期望副本数：健康检查与停止/启动恢复都读这份配置，
	// 不落库会在缩容后按旧副本数误报不健康。
	// Persist the desired replicas after scaling: health checks and stop/start restore
	// both read this config, and skipping the write would false-positive unhealthy
	// after a downscale.
	if component == "hybrid" {
		cfg.HybridReplicas = replicas
	} else if component == "master" {
		cfg.MasterReplicas = replicas
	} else if component == "worker" {
		cfg.WorkerReplicas = replicas
	} else {
		return nil
	}
	k8sJSON, err := k8sConfigJSON(cfg)
	if err != nil {
		return err
	}
	cluster.Config["kubernetes"] = k8sJSON
	return s.repo.Update(ctx, cluster)
}

// RolloutRestartK8s 滚动重启 master/worker。
// RolloutRestartK8s performs a rolling restart of master/worker.
func (s *Service) RolloutRestartK8s(ctx context.Context, cluster *Cluster, component string) error {
	cfg, err := s.requireK8sSession(cluster)
	if err != nil {
		return err
	}
	ops := k8s.NewSessionManager(s.k8sManager)
	return ops.RolloutRestart(ctx, cfg, component)
}

// UpgradeK8sImage 不可变镜像升级：滚动更新 master/worker 镜像 Tag，并同步滚动伴生 Proxy。
// UpgradeK8sImage performs immutable-image upgrade: rolls master/worker to the new tag and
// rolls the companion proxy in sync.
func (s *Service) UpgradeK8sImage(ctx context.Context, cluster *Cluster, image string, targetVersion ...string) error {
	cfg, err := s.requireK8sSession(cluster)
	if err != nil {
		return err
	}
	// 期望态先落库再对账：任何中途失败都留下 upgrade_target_image/status=failed
	// 漂移记录，详情页与 CLI 可据此重试；重试走同一幂等路径（每一步都已存在即跳过）。
	// The desired state is persisted before reconciliation: any mid-upgrade failure
	// leaves an upgrade_target_image/status=failed drift record that the detail page
	// and CLI can retry; retries follow the same idempotent path (each step skips
	// work already done).
	resolvedVersion := ""
	if len(targetVersion) > 0 {
		resolvedVersion = strings.TrimSpace(targetVersion[0])
	}
	cluster.Config["upgrade_target_image"] = image
	cluster.Config["upgrade_target_version"] = resolvedVersion
	cluster.Config["upgrade_status"] = "in_progress"
	delete(cluster.Config, "upgrade_error")
	if err := s.repo.Update(ctx, cluster); err != nil {
		return err
	}

	fail := func(step error) error {
		cluster.Config["upgrade_status"] = "failed"
		cluster.Config["upgrade_error"] = step.Error()
		_ = s.repo.Update(ctx, cluster)
		return step
	}

	// 对账步骤 1：私仓凭据 Secret 代建 + imagePullSecrets 并入（幂等）。
	// Reconciliation step 1: materialize the registry credential secret and merge
	// imagePullSecrets (idempotent).
	originalImage := cfg.Image
	cfg.Image = image
	if err := s.ensureK8sRegistryCredential(ctx, cfg, cluster); err != nil {
		cfg.Image = originalImage
		return fail(err)
	}
	cfg.Image = originalImage

	// 对账步骤 2：引擎工作负载镜像 + imagePullSecrets（幂等 patch，K8s 原生滚动）。
	// Reconciliation step 2: engine workload images + imagePullSecrets (idempotent
	// patches; K8s performs the rolling update natively).
	ops := k8s.NewSessionManager(s.k8sManager)
	if err := ops.UpgradeImage(ctx, cfg, image); err != nil {
		return fail(err)
	}

	// 对账步骤 3：managed 伴生 Proxy 同步滚动（含 imagePullSecrets）；reuse/external/
	// disabled 的 Proxy 生命周期不归本集群管。
	// Reconciliation step 3: managed companion proxy rolls in lockstep (imagePullSecrets
	// included); reuse/external/disabled proxies have lifecycles outside this cluster.
	if mode := cfg.JavaProxy.Mode; mode == "" || mode == k8s.JavaProxyModeManaged {
		proxyDeployment, _, _ := k8s.ProxyResourceNames(cluster.EffectiveClusterCode())
		if cfg.JavaProxy.DeploymentName != "" {
			proxyDeployment = cfg.JavaProxy.DeploymentName
		}
		if err := ops.PatchProxyImage(ctx, cfg, proxyDeployment, image); err != nil {
			return fail(err)
		}
	}

	// 对账步骤 4：单次写回 cfg.Image + cluster.Version 并清理临时期望态。
	// 版本优先级：显式 targetVersion > 语义化镜像 tag；非语义化 tag 绝不回写版本。
	// Reconciliation step 4: a single write-back of cfg.Image + cluster.Version with the
	// temporary desired state cleared. Version priority: explicit targetVersion wins over
	// a semantic tag; non-semver tags never overwrite the version.
	cfg.Image = image
	if resolvedVersion != "" {
		cluster.Version = resolvedVersion
	} else if tag := imageTagVersion(image); tag != "" && semverLikeTag(tag) {
		cluster.Version = tag
	}
	k8sJSON, err := k8sConfigJSON(cfg)
	if err != nil {
		return fail(err)
	}
	cluster.Config["kubernetes"] = k8sJSON
	delete(cluster.Config, "upgrade_target_image")
	delete(cluster.Config, "upgrade_target_version")
	delete(cluster.Config, "upgrade_status")
	delete(cluster.Config, "upgrade_error")
	return s.repo.Update(ctx, cluster)
}

// semverLikeTag 判定 tag 是否为语义化版本号（v?X.Y.Z）。
// semverLikeTag reports whether a tag is a semantic version (v?X.Y.Z).
func semverLikeTag(tag string) bool {
	trimmed := strings.TrimPrefix(strings.TrimSpace(tag), "v")
	parts := strings.Split(trimmed, ".")
	if len(parts) != 3 {
		return false
	}
	for _, part := range parts {
		if part == "" {
			return false
		}
		for _, r := range part {
			if r < '0' || r > '9' {
				return false
			}
		}
	}
	return true
}

// imageTagVersion 提取镜像 Tag 作为版本号；digest 引用与 latest 不视为具体版本。
// imageTagVersion extracts the image tag as a version; digest references and latest do
// not count as concrete versions.
func imageTagVersion(image string) string {
	if strings.Contains(image, "@sha256:") {
		return ""
	}
	idx := strings.LastIndex(image, ":")
	if idx < 0 || strings.Contains(image[idx+1:], "/") {
		return ""
	}
	tag := strings.TrimSpace(image[idx+1:])
	if tag == "" || tag == "latest" {
		return ""
	}
	return tag
}

// GetK8sPods 返回集群 Pod 投影（节点表数据源）。
// GetK8sPods returns the pod projection backing the node table.
func (s *Service) GetK8sPods(ctx context.Context, cluster *Cluster) ([]*k8s.PodInfo, error) {
	if cluster != nil && cluster.IsK8sAppTemplate() {
		return []*k8s.PodInfo{}, nil
	}
	if cluster != nil && cluster.IsK8sAppInstance() {
		return s.getK8sAppInstancePods(ctx, cluster)
	}
	cfg, err := s.requireK8sSession(cluster)
	if err != nil {
		return nil, err
	}
	ops := k8s.NewSessionManager(s.k8sManager)
	return ops.SessionPods(ctx, cfg, cluster.EffectiveClusterCode())
}

// GetK8sPodLogs 拉取 Pod 日志（替代 Agent 文件日志）。
// GetK8sPodLogs fetches pod logs (replacing Agent file logs).
func (s *Service) GetK8sPodLogs(ctx context.Context, cluster *Cluster, podName string, tailLines int) (string, error) {
	if cluster != nil && cluster.IsK8sAppInstance() {
		return s.getK8sAppInstancePodLogs(ctx, cluster, podName, tailLines)
	}
	cfg, err := s.requireK8sSession(cluster)
	if err != nil {
		return "", err
	}
	ops := k8s.NewSessionManager(s.k8sManager)
	// 越权防护：只允许读取本集群引擎 Pod 或本集群伴生 Proxy Pod 的日志，
	// 拒绝读取同 Namespace 其他 Pod。
	// Authorization guard: only engine pods of this cluster or its companion proxy pod
	// may be read; other pods in the same namespace are rejected.
	allowed := false
	if pods, err := ops.SessionPods(ctx, cfg, cluster.EffectiveClusterCode()); err == nil {
		for _, pod := range pods {
			if pod.Name == podName {
				allowed = true
				break
			}
		}
	}
	if !allowed {
		proxyDeployment, _, _ := k8s.ProxyResourceNames(cluster.EffectiveClusterCode())
		if strings.HasPrefix(podName, proxyDeployment+"-") {
			allowed = true
		}
	}
	if !allowed {
		return "", fmt.Errorf("cluster: pod %q does not belong to this cluster", podName)
	}
	return ops.PodLogs(ctx, cfg, podName, int64(tailLines), nil)
}

// DeleteK8sPod 删除集群内单个引擎 Pod，由工作负载控制器自动重建。
// 只允许删除本集群引擎 Pod（SessionPods 投影已排除 Proxy 等基础设施 Pod），
// 拒绝删除同命名空间内不属于本集群的 Pod。
// DeleteK8sPod deletes a single engine pod so its workload controller recreates it.
// Only engine pods of this cluster may be deleted (the SessionPods projection already
// excludes infrastructure pods such as the proxy); foreign pods in the namespace are rejected.
func (s *Service) DeleteK8sPod(ctx context.Context, cluster *Cluster, podName string) error {
	cfg, err := s.requireK8sSession(cluster)
	if err != nil {
		return err
	}
	ops := k8s.NewSessionManager(s.k8sManager)
	allowed := false
	pods, err := ops.SessionPods(ctx, cfg, cluster.EffectiveClusterCode())
	if err != nil {
		return err
	}
	for _, pod := range pods {
		if pod.Name == podName {
			allowed = true
			break
		}
	}
	if !allowed {
		return fmt.Errorf("cluster: pod %q does not belong to this cluster", podName)
	}
	return ops.DeletePod(ctx, cfg, podName)
}

// ReadK8sConfigMap 读取集群 ConfigMap 全部文件键值。
// ReadK8sConfigMap reads all file entries of the cluster ConfigMap.
func (s *Service) ReadK8sConfigMap(ctx context.Context, cluster *Cluster) (map[string]string, error) {
	if cluster != nil && cluster.IsK8sAppTemplate() {
		return s.readK8sAppTemplateConfigMap(ctx, cluster)
	}
	cfg, err := s.requireK8sSession(cluster)
	if err != nil {
		return nil, err
	}
	ops := k8s.NewSessionManager(s.k8sManager)
	return ops.ReadConfigMap(ctx, cfg)
}

// WriteK8sConfigMapFile 更新 ConfigMap 单文件，可选滚动生效。
// WriteK8sConfigMapFile updates a single ConfigMap file with optional rolling restart.
func (s *Service) WriteK8sConfigMapFile(ctx context.Context, cluster *Cluster, fileName, content string, restart bool) error {
	if cluster != nil && cluster.IsK8sAppTemplate() {
		return s.writeK8sAppTemplateConfigMapFile(ctx, cluster, fileName, content)
	}
	cfg, err := s.requireK8sSession(cluster)
	if err != nil {
		return err
	}
	ops := k8s.NewSessionManager(s.k8sManager)
	return ops.WriteConfigMapFile(ctx, cfg, fileName, content, restart)
}

// IsLoopbackCallbackHost 判定回调主机是否为回环/未指定地址：Pod 内的 127.0.0.1/localhost
// 指向容器自身而非 STX 控制面，写进引擎配置必然上报失败，必须拦截。
// 该判定是控制面唯一权威实现，sync 包事件通道校验复用此函数。
// IsLoopbackCallbackHost reports whether the callback host is loopback/unspecified:
// inside a pod 127.0.0.1/localhost resolves to the container itself rather than the STX
// control plane, so writing it into engine config guarantees report failure.
// This is the single authoritative control-plane implementation, reused by the sync
// package's event channel validation.
func IsLoopbackCallbackHost(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "" || host == "localhost" || host == "::1" || host == "[::1]" || host == "0.0.0.0" || host == "::" {
		return true
	}
	if strings.HasPrefix(host, "127.") {
		return true
	}
	return false
}

func (s *Service) requireK8sSession(cluster *Cluster) (*k8s.SessionConfig, error) {
	if s.k8sManager == nil {
		return nil, errors.New("cluster: k8s dependencies not configured")
	}
	cfg := cluster.K8sSessionConfig()
	if cfg == nil {
		return nil, errors.New("cluster: not a kubernetes cluster or session config invalid")
	}
	return cfg, nil
}

// ==================== HTTP Handlers HTTP 处理器 ====================

// CreateKubernetesCluster handles POST /api/v1/clusters/kubernetes.
// @Summary 创建 K8s 集群（纳管或部署） / Create a kubernetes cluster (adopt or deploy)
// @Tags clusters
// @Produce json
// @Param body body map[string]interface{} true "创建请求 / Create request"
// @Success 200 {object} map[string]interface{}
// @Router /api/v1/clusters/kubernetes [post]
func (h *Handler) CreateKubernetesCluster(c *gin.Context) {
	var req K8sClusterCreateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error_msg": err.Error()})
		return
	}
	result, err := h.service.CreateKubernetes(c.Request.Context(), &req)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), gin.H{"error_msg": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"error_msg": "", "data": result})
}

// loadK8sCluster 读取并校验 K8s 集群实体。
// loadK8sCluster loads and validates the K8s cluster entity.
func (h *Handler) loadK8sCluster(c *gin.Context) (*Cluster, bool) {
	var idReq struct {
		ID uint `uri:"id" binding:"required"`
	}
	if err := c.ShouldBindUri(&idReq); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error_msg": "invalid cluster id"})
		return nil, false
	}
	cluster, err := h.service.Get(c.Request.Context(), idReq.ID)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), gin.H{"error_msg": err.Error()})
		return nil, false
	}
	if !cluster.IsKubernetes() {
		c.JSON(http.StatusBadRequest, gin.H{"error_msg": "cluster is not kubernetes infra"})
		return nil, false
	}
	return cluster, true
}

// ScaleK8s handles POST /api/v1/clusters/:id/k8s/scale.
// @Summary 扩缩容 K8s 组件 / Scale a kubernetes component
// @Tags clusters
// @Produce json
// @Param id path int true "集群 ID / Cluster ID"
// @Param body body map[string]interface{} true "component+replicas"
// @Success 200 {object} map[string]interface{}
// @Router /api/v1/clusters/{id}/k8s/scale [post]
func (h *Handler) ScaleK8s(c *gin.Context) {
	cluster, ok := h.loadK8sCluster(c)
	if !ok {
		return
	}
	var req struct {
		Component string `json:"component" binding:"required"`
		Replicas  int    `json:"replicas"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error_msg": err.Error()})
		return
	}
	if err := h.service.ScaleK8sComponent(c.Request.Context(), cluster, req.Component, req.Replicas); err != nil {
		c.JSON(h.getStatusCodeForError(err), gin.H{"error_msg": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"error_msg": "", "data": gin.H{"success": true}})
}

// RolloutRestartK8s handles POST /api/v1/clusters/:id/k8s/rollout-restart.
// @Summary 滚动重启 K8s 组件 / Rolling-restart a kubernetes component
// @Tags clusters
// @Produce json
// @Param id path int true "集群 ID / Cluster ID"
// @Param body body map[string]interface{} true "component"
// @Success 200 {object} map[string]interface{}
// @Router /api/v1/clusters/{id}/k8s/rollout-restart [post]
func (h *Handler) RolloutRestartK8s(c *gin.Context) {
	cluster, ok := h.loadK8sCluster(c)
	if !ok {
		return
	}
	var req struct {
		Component string `json:"component" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error_msg": err.Error()})
		return
	}
	if err := h.service.RolloutRestartK8s(c.Request.Context(), cluster, req.Component); err != nil {
		c.JSON(h.getStatusCodeForError(err), gin.H{"error_msg": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"error_msg": "", "data": gin.H{"success": true}})
}

// UpgradeK8sImage handles POST /api/v1/clusters/:id/k8s/upgrade-image.
// @Summary 不可变镜像升级 / Immutable-image upgrade
// @Tags clusters
// @Produce json
// @Param id path int true "集群 ID / Cluster ID"
// @Param body body map[string]interface{} true "image+target_version"
// @Success 200 {object} map[string]interface{}
// @Router /api/v1/clusters/{id}/k8s/upgrade-image [post]
func (h *Handler) UpgradeK8sImage(c *gin.Context) {
	cluster, ok := h.loadK8sCluster(c)
	if !ok {
		return
	}
	var req struct {
		Image         string `json:"image" binding:"required"`
		TargetVersion string `json:"target_version"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error_msg": err.Error()})
		return
	}
	if err := h.service.UpgradeK8sImage(c.Request.Context(), cluster, req.Image, req.TargetVersion); err != nil {
		c.JSON(h.getStatusCodeForError(err), gin.H{"error_msg": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"error_msg": "", "data": gin.H{"success": true}})
}

// GetK8sPods handles GET /api/v1/clusters/:id/k8s/pods.
// @Summary 列出集群 Pod / List cluster pods
// @Tags clusters
// @Produce json
// @Param id path int true "集群 ID / Cluster ID"
// @Success 200 {object} map[string]interface{}
// @Router /api/v1/clusters/{id}/k8s/pods [get]
func (h *Handler) GetK8sPodsHandler(c *gin.Context) {
	cluster, ok := h.loadK8sCluster(c)
	if !ok {
		return
	}
	pods, err := h.service.GetK8sPods(c.Request.Context(), cluster)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), gin.H{"error_msg": err.Error()})
		return
	}
	if pods == nil {
		pods = []*k8s.PodInfo{}
	}
	c.JSON(http.StatusOK, gin.H{"error_msg": "", "data": pods})
}

// GetK8sPodLogsHandler handles GET /api/v1/clusters/:id/k8s/pods/:pod/logs.
// @Summary 读取 Pod 日志 / Read pod logs
// @Tags clusters
// @Produce json
// @Param id path int true "集群 ID / Cluster ID"
// @Param pod path string true "Pod 名 / Pod name"
// @Success 200 {object} map[string]interface{}
// @Router /api/v1/clusters/{id}/k8s/pods/{pod}/logs [get]
func (h *Handler) GetK8sPodLogsHandler(c *gin.Context) {
	cluster, ok := h.loadK8sCluster(c)
	if !ok {
		return
	}
	podName := c.Param("pod")
	tail := 500
	if v := c.Query("tail_lines"); v != "" {
		var n int
		if _, err := fmt.Sscanf(v, "%d", &n); err == nil && n > 0 {
			tail = n
		}
	}
	logs, err := h.service.GetK8sPodLogs(c.Request.Context(), cluster, podName, tail)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), gin.H{"error_msg": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"error_msg": "", "data": gin.H{"logs": logs}})
}

// DeleteK8sPodHandler handles DELETE /api/v1/clusters/:id/k8s/pods/:pod.
// @Summary 删除 Pod（重建自愈） / Delete a pod for recreation
// @Tags clusters
// @Produce json
// @Param id path int true "集群 ID / Cluster ID"
// @Param pod path string true "Pod 名 / Pod name"
// @Success 200 {object} map[string]interface{}
// @Router /api/v1/clusters/{id}/k8s/pods/{pod} [delete]
func (h *Handler) DeleteK8sPodHandler(c *gin.Context) {
	cluster, ok := h.loadK8sCluster(c)
	if !ok {
		return
	}
	if err := h.service.DeleteK8sPod(c.Request.Context(), cluster, c.Param("pod")); err != nil {
		c.JSON(h.getStatusCodeForError(err), gin.H{"error_msg": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"error_msg": "", "data": gin.H{"success": true}})
}

// RetryK8sJavaProxy handles POST /api/v1/clusters/:id/k8s/java-proxy/retry — 一键重试拉起伴生 Proxy。
// RetryK8sJavaProxy re-triggers companion proxy provisioning after a failed auto-start.
// @Summary 重试伴生 Proxy 拉起 / Retry companion proxy bootstrap
// @Tags clusters
// @Produce json
// @Param id path int true "集群 ID / Cluster ID"
// @Success 200 {object} map[string]interface{}
// @Router /api/v1/clusters/{id}/k8s/java-proxy/retry [post]
func (h *Handler) RetryK8sJavaProxy(c *gin.Context) {
	cluster, ok := h.loadK8sCluster(c)
	if !ok {
		return
	}
	status := h.service.EnsureK8sJavaProxy(c.Request.Context(), cluster)
	if status != nil && status.Healthy && cluster.Status == ClusterStatusCreated {
		cluster.Status = ClusterStatusRunning
		_ = h.service.repo.Update(c.Request.Context(), cluster)
	}
	c.JSON(http.StatusOK, gin.H{"error_msg": "", "data": status})
}

// GetK8sConfigMap handles GET /api/v1/clusters/:id/k8s/configmap.
// @Summary 读取集群 ConfigMap / Read the cluster ConfigMap
// @Tags clusters
// @Produce json
// @Param id path int true "集群 ID / Cluster ID"
// @Success 200 {object} map[string]interface{}
// @Router /api/v1/clusters/{id}/k8s/configmap [get]
func (h *Handler) GetK8sConfigMap(c *gin.Context) {
	cluster, ok := h.loadK8sCluster(c)
	if !ok {
		return
	}
	data, err := h.service.ReadK8sConfigMap(c.Request.Context(), cluster)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), gin.H{"error_msg": err.Error()})
		return
	}
	if data == nil {
		data = map[string]string{}
	}
	c.JSON(http.StatusOK, gin.H{"error_msg": "", "data": data})
}

// UpdateK8sConfigMapFile handles PUT /api/v1/clusters/:id/k8s/configmap/:file.
// @Summary 回写 ConfigMap 文件 / Write back a ConfigMap file
// @Tags clusters
// @Produce json
// @Param id path int true "集群 ID / Cluster ID"
// @Param file path string true "文件名 / File name"
// @Param body body map[string]interface{} true "content+restart"
// @Success 200 {object} map[string]interface{}
// @Router /api/v1/clusters/{id}/k8s/configmap/{file} [put]
func (h *Handler) UpdateK8sConfigMapFile(c *gin.Context) {
	cluster, ok := h.loadK8sCluster(c)
	if !ok {
		return
	}
	fileName := c.Param("file")
	var req struct {
		Content string `json:"content"`
		Restart bool   `json:"restart"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error_msg": err.Error()})
		return
	}
	if err := h.service.WriteK8sConfigMapFile(c.Request.Context(), cluster, fileName, req.Content, req.Restart); err != nil {
		c.JSON(h.getStatusCodeForError(err), gin.H{"error_msg": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"error_msg": "", "data": gin.H{"success": true}})
}

// ListK8sImageConnectors 经伴生 Proxy 读取镜像内置连接器清单（source/sink/transform 三类合并去重）。
// 插件页只读边界的数据源；Proxy 不可达时返回错误由调用方降级为空。
// ListK8sImageConnectors reads image-bundled connectors through the companion proxy (merging
// source/sink/transform with dedupe). It backs the read-only plugin page; proxy-unreachable
// errors are returned so callers can degrade to empty.
func (s *Service) ListK8sImageConnectors(ctx context.Context, clusterID uint) ([]*pluginapp.ImageConnector, error) {
	cluster, err := s.repo.GetByID(ctx, clusterID, false)
	if err != nil {
		return nil, err
	}
	if cluster == nil || !cluster.IsKubernetes() {
		return nil, errors.New("cluster: not a kubernetes cluster")
	}
	base, client, err := s.resolveK8sJavaProxyHTTPClient(ctx, cluster, 15*time.Second)
	if err != nil {
		return nil, err
	}

	type pluginListResponse struct {
		OK      bool `json:"ok"`
		Plugins []struct {
			FactoryIdentifier string `json:"factoryIdentifier"`
		} `json:"plugins"`
	}
	seen := map[string]struct{}{}
	out := []*pluginapp.ImageConnector{}
	for _, pluginType := range []string{"source", "sink", "transform"} {
		body := []byte(fmt.Sprintf(`{"pluginType":%q}`, pluginType))
		resp, err := client.Post(base+"/api/v1/plugin/list", "application/json", bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			resp.Body.Close()
			return nil, fmt.Errorf("cluster: proxy plugin list returned status %d", resp.StatusCode)
		}
		var parsed pluginListResponse
		decodeErr := json.NewDecoder(resp.Body).Decode(&parsed)
		resp.Body.Close()
		if decodeErr != nil {
			return nil, decodeErr
		}
		for _, item := range parsed.Plugins {
			name := strings.TrimSpace(item.FactoryIdentifier)
			if name == "" {
				continue
			}
			if _, dup := seen[strings.ToLower(name)]; dup {
				continue
			}
			seen[strings.ToLower(name)] = struct{}{}
			out = append(out, &pluginapp.ImageConnector{Name: name, Category: pluginType})
		}
	}
	return out, nil
}

// executeK8sLifecycleOperation 实现 K8s 集群统一的 Start/Stop/Restart：
// Stop 先快照实时副本数再缩 0，Start 恢复快照副本（至少 1），Restart 全量滚动重启。
// executeK8sLifecycleOperation implements the unified K8s Start/Stop/Restart lifecycle:
// Stop snapshots live replicas before scaling to zero, Start restores the snapshot (at
// least one), Restart rolls every configured workload.
func (s *Service) executeK8sLifecycleOperation(ctx context.Context, cluster *Cluster, operation OperationType) (*OperationResult, error) {
	if cluster != nil && cluster.IsApplication() {
		return nil, errors.New("cluster: start/stop/restart is not supported for kubernetes application templates or ephemeral instances")
	}
	cfg, err := s.requireK8sSession(cluster)
	if err != nil {
		return nil, err
	}
	ops := k8s.NewSessionManager(s.k8sManager)
	result := &OperationResult{ClusterID: cluster.ID, Operation: operation, Success: true, NodeResults: []*NodeOperationResult{}}

	persist := func() error {
		k8sJSON, err := k8sConfigJSON(cfg)
		if err != nil {
			return err
		}
		cluster.Config["kubernetes"] = k8sJSON
		return s.repo.Update(ctx, cluster)
	}

	switch operation {
	case OperationRestart:
		if err := ops.RolloutRestart(ctx, cfg, ""); err != nil {
			return nil, err
		}
		cluster.Status = ClusterStatusRunning
		if err := persist(); err != nil {
			return nil, err
		}
		s.beginMemberGrace(cluster.ID)
		result.Message = "kubernetes workloads rolled"
		return result, nil

	case OperationStop:
		// 快照实时副本：外部 kubectl scale 修改过的也要以真实值为准，否则 Start 恢复错误副本数。
		// Snapshot live replicas: even externally kubectl-scaled values must win, or Start
		// would restore the wrong replica count.
		if cfg.IsHybrid() {
			if cfg.HybridWorkloadName != "" {
				if n, err := ops.GetReplicas(ctx, cfg, "hybrid"); err == nil && n > 0 {
					cfg.HybridReplicas = n
				}
				if err := ops.Scale(ctx, cfg, "hybrid", 0); err != nil {
					return nil, err
				}
			}
		} else {
			if cfg.MasterWorkloadName != "" {
				if n, err := ops.GetReplicas(ctx, cfg, "master"); err == nil && n > 0 {
					cfg.MasterReplicas = n
				}
			}
			if cfg.WorkerWorkloadName != "" {
				if n, err := ops.GetReplicas(ctx, cfg, "worker"); err == nil && n > 0 {
					cfg.WorkerReplicas = n
				}
			}
			if cfg.WorkerWorkloadName != "" {
				if err := ops.Scale(ctx, cfg, "worker", 0); err != nil {
					return nil, err
				}
			}
			if cfg.MasterWorkloadName != "" {
				if err := ops.Scale(ctx, cfg, "master", 0); err != nil {
					return nil, err
				}
			}
		}
		cluster.Status = ClusterStatusStopped
		if err := persist(); err != nil {
			return nil, err
		}
		result.Message = "kubernetes workloads scaled to zero"
		return result, nil

	case OperationStart:
		if cfg.IsHybrid() {
			hybridTarget := cfg.HybridReplicas
			if hybridTarget < 1 {
				hybridTarget = 1
			}
			if cfg.HybridWorkloadName != "" {
				if err := ops.Scale(ctx, cfg, "hybrid", hybridTarget); err != nil {
					return nil, err
				}
			}
		} else {
			masterTarget := cfg.MasterReplicas
			if masterTarget < 1 {
				masterTarget = 1
			}
			workerTarget := cfg.WorkerReplicas
			if workerTarget < 1 {
				workerTarget = 1
			}
			if cfg.MasterWorkloadName != "" {
				if err := ops.Scale(ctx, cfg, "master", masterTarget); err != nil {
					return nil, err
				}
			}
			if cfg.WorkerWorkloadName != "" {
				if err := ops.Scale(ctx, cfg, "worker", workerTarget); err != nil {
					return nil, err
				}
			}
		}
		cluster.Status = ClusterStatusRunning
		if err := persist(); err != nil {
			return nil, err
		}
		s.beginMemberGrace(cluster.ID)
		result.Message = "kubernetes workloads scaled back"
		return result, nil
	}
	return nil, fmt.Errorf("cluster: unsupported operation %q for kubernetes cluster", operation)
}

// ensureK8sRegistryCredential 解析镜像所在仓库凭据并按优先级决定是否代建拉取 Secret：
// 1) strategy=cluster_global 时直接跳过（由命名空间 SA / Webhook / 节点免密拉取，不注入不代建）；
// 2) strategy=manual 或用户已显式指定非 STX 代建的 Secret 时尊重用户配置，不代建、不覆盖；
// 3) 目标 ServiceAccount 在 K8s 已由管理员绑定 imagePullSecrets 时直接复用，跳过代建（不报 403）；
// 4) 未命中上述条件时按镜像 host 匹配已登记凭据仓库并代建 Secret；遇 403 返回三选一指引。
// ensureK8sRegistryCredential resolves image-pull credentials by precedence:
// cluster_global skips injection, manual/explicit secrets win, SA-bound pullSecrets skip auto-creation,
// and credentialed registries materialize a Secret (returning actionable guidance on 403).
func (s *Service) ensureK8sRegistryCredential(ctx context.Context, cfg *k8s.SessionConfig, cluster *Cluster) error {
	if s.k8sManager == nil {
		return nil
	}
	strategy := k8s.NormalizeImagePullStrategy(cfg.ImagePullStrategy)
	if strategy == k8s.ImagePullStrategyClusterGlobal {
		cfg.ImagePullSecrets = nil
		return nil
	}
	imageRef := strings.TrimSpace(cfg.Image)
	if imageRef == "" {
		return nil
	}
	names := k8s.ResourceNamesFor(cluster.EffectiveClusterCode())
	for _, secretName := range cfg.ImagePullSecrets {
		trimmed := strings.TrimSpace(secretName)
		if trimmed != "" && trimmed != names.RegistryCredentialSecret {
			// 用户已显式指定集群既有拉取 Secret，优先尊重，不再多此一举代建。
			// User-supplied imagePullSecret wins; skip auto-provisioning.
			return nil
		}
	}
	if strategy == k8s.ImagePullStrategyManual {
		return nil
	}
	if s.repo == nil || s.repo.db == nil {
		return nil
	}
	host := installerapp.RegistryImageHost(imageRef)
	if host == "" {
		return nil
	}
	row, err := s.findContainerRegistryByHost(ctx, host)
	if err != nil || row == nil || !row.HasCredentials() {
		return nil
	}
	clientset, err := s.k8sManager.Clientset(ctx, cfg.HostID)
	if err != nil {
		return err
	}
	// 先检测目标 ServiceAccount 是否已由管理员预绑定 imagePullSecrets，避免与命名空间全局配置冲突或误报 403。
	// Check whether the target ServiceAccount already carries admin-bound imagePullSecrets before auto-creating.
	if saSecrets, saErr := k8s.ServiceAccountPullSecrets(ctx, clientset, cfg.Namespace, cfg.ServiceAccount); saErr == nil && len(saSecrets) > 0 {
		return nil
	}
	password, err := row.DecryptPassword()
	if err != nil {
		return fmt.Errorf("cluster: decrypt registry credential: %w", err)
	}
	if err := k8s.EnsureNamespace(ctx, clientset, cfg.Namespace); err != nil {
		return err
	}
	secretName, err := k8s.EnsureRegistryCredentialSecret(ctx, clientset, cfg.Namespace, cluster.EffectiveClusterCode(), row.Host, row.Username, password)
	if err != nil {
		if apierrors.IsForbidden(err) {
			return fmt.Errorf("%w: %s", ErrRegistrySecretForbidden, fmt.Sprintf(locale.Pick(ctx, "缺少命名空间 secrets 写权限，无法为仓库 %s 自动代建拉取 Secret；请授予 secrets 权限、切换为「集群已全局配置」，或指定已有 imagePullSecrets", "missing namespace secrets write permission to auto-create pull secret for registry %s; grant secrets permissions, select cluster-global pull, or specify an existing imagePullSecret"), row.Host))
		}
		return err
	}
	for _, existing := range cfg.ImagePullSecrets {
		if existing == secretName {
			return nil
		}
	}
	cfg.ImagePullSecrets = append(cfg.ImagePullSecrets, secretName)
	return nil
}

// syncCompanionProxySAPullSecrets 为独立运行的 Application 伴生 Proxy 补齐引擎 SA 已绑定的拉取 Secret：
// 伴生 Proxy 刻意跑在 default SA 上以保持零 K8s API 权限，若管理员仅给引擎 SA 绑了 imagePullSecrets，
// 这里将其名称透传给伴生 Proxy 的 PodSpec，确保伴生 Proxy 与引擎 Pod 使用同一私仓镜像时均可拉通。
// syncCompanionProxySAPullSecrets copies engine SA imagePullSecrets to the standalone companion Proxy
// (which intentionally runs under the default SA with zero K8s API privileges) when default SA lacks them.
func (s *Service) syncCompanionProxySAPullSecrets(ctx context.Context, cfg *k8s.ApplicationTemplateConfig, companionCfg *k8s.SessionConfig) {
	if s.k8sManager == nil || cfg == nil || companionCfg == nil {
		return
	}
	if len(companionCfg.ImagePullSecrets) > 0 || k8s.NormalizeImagePullStrategy(cfg.ImagePullStrategy) == k8s.ImagePullStrategyClusterGlobal {
		return
	}
	engineSA := strings.TrimSpace(cfg.ServiceAccount)
	if engineSA == "" || engineSA == "default" {
		return
	}
	clientset, err := s.k8sManager.Clientset(ctx, cfg.HostID)
	if err != nil {
		return
	}
	engineSecrets, err := k8s.ServiceAccountPullSecrets(ctx, clientset, cfg.Namespace, engineSA)
	if err != nil || len(engineSecrets) == 0 {
		return
	}
	defaultSecrets, _ := k8s.ServiceAccountPullSecrets(ctx, clientset, cfg.Namespace, "default")
	defaultSet := make(map[string]struct{}, len(defaultSecrets))
	for _, name := range defaultSecrets {
		defaultSet[name] = struct{}{}
	}
	for _, name := range engineSecrets {
		if _, ok := defaultSet[name]; !ok {
			companionCfg.ImagePullSecrets = append(companionCfg.ImagePullSecrets, name)
		}
	}
}

// findContainerRegistryByHost 按 host 精确查登记仓库；未登记返回 (nil, nil)。
// findContainerRegistryByHost looks up the registered registry by exact host;
// an unregistered host yields (nil, nil).
func (s *Service) findContainerRegistryByHost(ctx context.Context, host string) (*installerapp.ContainerRegistry, error) {
	if s.repo == nil || s.repo.db == nil {
		return nil, nil
	}
	var row installerapp.ContainerRegistry
	if err := s.repo.db.WithContext(ctx).Where("host = ?", installerapp.NormalizeRegistryHost(host)).First(&row).Error; err != nil {
		return nil, nil
	}
	return &row, nil
}
