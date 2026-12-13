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
	"io"
	"net"
	"net/http"
	urlpkg "net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/LeonYoah/stx/internal/apps/audit"
	installerapp "github.com/LeonYoah/stx/internal/apps/installer"
	pluginapp "github.com/LeonYoah/stx/internal/apps/plugin"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/httpx"
	"github.com/LeonYoah/stx/internal/pkg/infra"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/LeonYoah/stx/internal/pkg/locale"
	"github.com/LeonYoah/stx/internal/seatunnel"
	appsv1 "k8s.io/api/apps/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

var ErrK8sHostInvalid = errors.New("cluster: k8s host invalid or not kubernetes type")

var ErrEventCallbackLoopback = errors.New("cluster: event channel callback URL host is loopback; inside engine pods it resolves to the container itself, not the STX control plane")

func (s *Service) SetK8sDependencies(mgr *k8s.ClientManager, jarLoader k8s.ProxyJarLoader, hostTypeChecker K8sHostTypeChecker) {
	s.k8sManager = mgr
	s.k8sJarLoader = jarLoader
	s.k8sHostTypeChecker = hostTypeChecker
}

func (s *Service) SetK8sPreviewSinkJarLoader(loader k8s.PreviewSinkJarLoader) {
	s.k8sPreviewSinkJarLoader = loader
}

type K8sHostTypeChecker func(ctx context.Context, hostID uint) (isK8s bool, err error)

type K8sClusterCreateRequest struct {
	Name        string `json:"name" binding:"required"`
	ClusterCode string `json:"cluster_code"`
	Description string `json:"description"`
	Version     string `json:"version"`
	HostID      uint   `json:"host_id" binding:"required"`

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
	WorkerMetricsPort  int    `json:"worker_metrics_port"`
	MetricsPath        string `json:"metrics_path"`
	ConfigMapName      string `json:"configmap_name"`
	LabelSelector      string `json:"label_selector"`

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

	ImagePullStrategy  string `json:"image_pull_strategy"`
	ImagePullSecrets   string `json:"image_pull_secrets"`
	DeploymentMode     string `json:"deployment_mode"`
	HybridWorkloadName string `json:"hybrid_workload_name,omitempty"`
	HybridReplicas     int    `json:"hybrid_replicas"`
	HybridCPU          string `json:"hybrid_cpu"`
	HybridMemory       string `json:"hybrid_memory"`

	EnableEventChannel bool                      `json:"enable_event_channel"`
	STXCallbackURL     string                    `json:"stx_callback_url"`
	JVM                *k8s.SessionJVMConfig     `json:"jvm,omitempty"`
	Runtime            *k8s.SessionRuntimeConfig `json:"runtime,omitempty"`
	Checkpoint         *k8s.SessionStorageSpec   `json:"checkpoint,omitempty"`
	IMAP               *k8s.SessionStorageSpec   `json:"imap,omitempty"`
	NodeSelector       map[string]string         `json:"node_selector,omitempty"`
	MasterNodeSelector map[string]string         `json:"master_node_selector,omitempty"`
	WorkerNodeSelector map[string]string         `json:"worker_node_selector,omitempty"`
	Tolerations        []k8s.Toleration          `json:"tolerations,omitempty"`
	MasterTolerations  []k8s.Toleration          `json:"master_tolerations,omitempty"`
	WorkerTolerations  []k8s.Toleration          `json:"worker_tolerations,omitempty"`
}

func sessionConfigFromRequest(req *K8sClusterCreateRequest) (*k8s.SessionConfig, error) {
	cfg := &k8s.SessionConfig{
		HostID:             req.HostID,
		Version:            strings.TrimSpace(req.Version),
		Namespace:          req.Namespace,
		ManagementSource:   k8s.ManagementSource(req.ManagementSource),
		AccessMode:         k8s.AccessMode(req.AccessMode),
		ExternalBaseURL:    req.ExternalBaseURL,
		STXCallbackURL:     strings.TrimSpace(req.STXCallbackURL),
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
		WorkerMetricsPort:  req.WorkerMetricsPort,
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
	cfg.HybridWorkloadName = strings.TrimSpace(req.HybridWorkloadName)
	cfg.HybridReplicas = req.HybridReplicas
	if cfg.DeploymentMode == "" && cfg.HybridWorkloadName != "" && strings.TrimSpace(cfg.MasterWorkloadName) == "" && strings.TrimSpace(cfg.WorkerWorkloadName) == "" {
		cfg.DeploymentMode = "hybrid"
	}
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
	cfg.NodeSelector = req.NodeSelector
	cfg.MasterNodeSelector = req.MasterNodeSelector
	cfg.WorkerNodeSelector = req.WorkerNodeSelector
	cfg.Tolerations = req.Tolerations
	cfg.MasterTolerations = req.MasterTolerations
	cfg.WorkerTolerations = req.WorkerTolerations
	cfg.ApplyDefaults()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	cfg.NodeSelector = k8s.NormalizeNodeSelector(cfg.NodeSelector)
	cfg.MasterNodeSelector = k8s.NormalizeNodeSelector(cfg.MasterNodeSelector)
	cfg.WorkerNodeSelector = k8s.NormalizeNodeSelector(cfg.WorkerNodeSelector)
	cfg.Tolerations = k8s.NormalizeTolerations(cfg.Tolerations)
	cfg.MasterTolerations = k8s.NormalizeTolerations(cfg.MasterTolerations)
	cfg.WorkerTolerations = k8s.NormalizeTolerations(cfg.WorkerTolerations)
	for _, item := range []struct {
		spec *k8s.SessionStorageSpec
		path string
	}{
		{cfg.Checkpoint, "kubernetes.checkpoint.secret_key"},
		{cfg.IMAP, "kubernetes.imap.secret_key"},
	} {
		if item.spec != nil && strings.TrimSpace(item.spec.SecretKey) == "******" {
			return nil, fmt.Errorf("%w: %s", audit.ErrMaskedSecretCannotBeRestored, item.path)
		}
	}
	return cfg, nil
}

func deploymentModeFromRequest(req *K8sClusterCreateRequest) DeploymentMode {
	if strings.EqualFold(strings.TrimSpace(req.DeploymentMode), "hybrid") {
		return DeploymentModeHybrid
	}
	if strings.TrimSpace(req.DeploymentMode) == "" &&
		strings.TrimSpace(req.HybridWorkloadName) != "" &&
		strings.TrimSpace(req.MasterWorkloadName) == "" &&
		strings.TrimSpace(req.WorkerWorkloadName) == "" {
		return DeploymentModeHybrid
	}
	return DeploymentModeSeparated
}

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

type K8sProxyStatus struct {
	Healthy    bool     `json:"healthy"`
	Message    string   `json:"message,omitempty"`
	PodPhase   string   `json:"pod_phase,omitempty"`
	PodEvents  []string `json:"pod_events,omitempty"`
	ServiceURL string   `json:"service_url,omitempty"`
}

type CreateKubernetesResult struct {
	Cluster             *Cluster        `json:"cluster"`
	ProxyStatus         *K8sProxyStatus `json:"proxy_status,omitempty"`
	EventChannelWarning string          `json:"event_channel_warning,omitempty"`
}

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

	resolvedReq := *req
	if strings.TrimSpace(resolvedReq.AccessMode) == "" && s.hostProvider != nil && resolvedReq.HostID > 0 {
		if hostInfo, hostErr := s.hostProvider.GetHostByID(ctx, resolvedReq.HostID); hostErr == nil && hostInfo != nil {
			if inheritedMode := strings.TrimSpace(hostInfo.K8sAccessMode); inheritedMode != "" {
				resolvedReq.AccessMode = inheritedMode
			}
		}
	}

	cfg, err := sessionConfigFromRequest(&resolvedReq)
	if err != nil {
		return nil, localizeMaskedSecretRestoreError(ctx, err)
	}
	if resolvedReq.EnableEventChannel && strings.TrimSpace(resolvedReq.STXCallbackURL) != "" {
		override := strings.TrimSpace(resolvedReq.STXCallbackURL)
		parsed, parseErr := urlpkg.Parse(override)
		if parseErr != nil || parsed == nil || IsLoopbackCallbackHost(parsed.Hostname()) {
			return nil, ErrEventCallbackLoopback
		}
	}

	effectiveVersion := strings.TrimSpace(resolvedReq.Version)
	if effectiveVersion == "" {
		effectiveVersion = k8s.ExtractSemverFromImage(cfg.Image)
	}
	cfg.Version = effectiveVersion

	initialStatus := ClusterStatusCreated
	if cfg.ManagementSource == k8s.ManagementSourceSTXDeployed {
		initialStatus = ClusterStatusDeploying
	}
	cluster := &Cluster{
		Name:           resolvedReq.Name,
		ClusterCode:    code,
		Description:    resolvedReq.Description,
		Version:        effectiveVersion,
		DeploymentMode: deploymentModeFromRequest(&resolvedReq),
		Status:         initialStatus,
		InfraType:      string(infra.TypeK8sSession),
		K8sHostID:      &resolvedReq.HostID,
		Config:         ClusterConfig{},
	}

	if cfg.ManagementSource == k8s.ManagementSourceSTXDeployed {
		names := k8s.ResourceNamesFor(cluster.EffectiveClusterCode())
		if cfg.IsHybrid() {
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
		if dupErr := s.checkDuplicateAdoptedK8sWorkload(ctx, cfg); dupErr != nil {
			return nil, dupErr
		}
		missing, observed, accessErr := verifyAdoptedK8sObjects(ctx, s.k8sManager, cfg)
		if len(missing) > 0 {
			return nil, fmt.Errorf("%s: %s", locale.Pick(ctx, "纳管对象在 K8s 中不存在", "adoption targets missing in Kubernetes"), strings.Join(missing, "；"))
		}
		if accessErr != nil {
			return nil, accessErr
		}
		if observed != nil {
			if strings.TrimSpace(cfg.Image) == "" && observed.Image != "" {
				cfg.Image = observed.Image
			}
			if resolvedReq.MasterReplicas <= 0 && observed.MasterReplicas > 0 {
				cfg.MasterReplicas = observed.MasterReplicas
			}
			if resolvedReq.WorkerReplicas <= 0 && observed.WorkerReplicas > 0 {
				cfg.WorkerReplicas = observed.WorkerReplicas
			}
			if resolvedReq.HybridReplicas <= 0 && observed.HybridReplicas > 0 {
				cfg.HybridReplicas = observed.HybridReplicas
			}
			if cfg.IsHybrid() && resolvedReq.MasterReplicas <= 0 && observed.HybridReplicas > 0 {
				cfg.MasterReplicas = observed.HybridReplicas
			}
			if effectiveVersion == "" && cfg.Image != "" {
				effectiveVersion = k8s.ExtractSemverFromImage(cfg.Image)
				cfg.Version = effectiveVersion
				cluster.Version = effectiveVersion
			}
		}
	}

	if err := s.repo.Create(ctx, cluster); err != nil {
		return nil, err
	}

	var eventChannelErr error
	if cfg.ManagementSource == k8s.ManagementSourceSTXDeployed {
		if err := s.ensureK8sRegistryCredential(ctx, cfg, cluster); err != nil {
			_ = s.repo.Delete(ctx, cluster.ID)
			return nil, err
		}
		resolvedSA, createRBAC := s.resolveK8sServiceAccountWithRBAC(ctx, req.HostID, cfg.Namespace, cfg.ServiceAccount, nil)
		cfg.ServiceAccount = resolvedSA

		k8sJSON, err := sessionConfigJSONForStorage(ctx, cfg)
		if err != nil {
			_ = s.repo.Delete(ctx, cluster.ID)
			return nil, err
		}
		cluster.Config["kubernetes"] = k8sJSON
		if err := s.repo.Update(ctx, cluster); err != nil {
			_ = s.repo.Delete(ctx, cluster.ID)
			return nil, err
		}

		deployer := k8s.NewSessionManager(s.k8sManager)
		deployOpts := &k8s.DeployOptions{
			Config:      cfg,
			ClusterCode: cluster.EffectiveClusterCode(),
			ClusterID:   cluster.ID,
			CreateRBAC:  createRBAC,
		}
		if s.k8sPreviewSinkJarLoader != nil {
			jarBytes, loadErr := s.k8sPreviewSinkJarLoader(effectiveVersion)
			if loadErr != nil {
				logger.WarnF(ctx, "[k8s-deploy] load preview sink jar failed for cluster code=%s version=%s: %v",
					cluster.EffectiveClusterCode(), effectiveVersion, loadErr)
			} else if len(jarBytes) > 0 {
				deployOpts.PreviewSinkJarBytes = jarBytes
			}
		}
		failDeploy := func(deployErr error) (*CreateKubernetesResult, error) {
			cleanupErr := cleanupFailedK8sDeploy(ctx, s.k8sManager, cfg, cluster.EffectiveClusterCode())
			if cleanupErr == nil {
				_ = s.repo.Delete(ctx, cluster.ID)
				return nil, fmt.Errorf("deploy kubernetes resources: %w", deployErr)
			}
			cluster.Status = ClusterStatusError
			cluster.Config["deploy_error"] = fmt.Sprintf("%s: %v; cleanup: %v", locale.Pick(ctx, "部署失败且自动回收不完整", "deploy failed and automatic cleanup incomplete"), deployErr, cleanupErr)
			_ = s.repo.Update(ctx, cluster)
			return nil, fmt.Errorf("deploy kubernetes resources: %w", deployErr)
		}

		if req.EnableEventChannel && s.k8sEventChannelEnabler != nil {
			if preparer, ok := s.k8sEventChannelEnabler.(K8sEventChannelPreparer); ok {
				prepared, prepErr := preparer.PrepareEventChannelForK8sDeploy(ctx, cluster.ID, effectiveVersion, req.STXCallbackURL)
				if prepErr != nil {
					eventChannelErr = prepErr
				} else if prepared != nil && strings.TrimSpace(prepared.CallbackURL) != "" {
					deployOpts.EventReport = &k8s.ApplicationEventReportConfig{
						CallbackURL:       prepared.CallbackURL,
						AuthToken:         prepared.AuthToken,
						ReportNonTerminal: prepared.ReportNonTerminal,
					}
				}
				if _, err := deployer.Deploy(ctx, deployOpts); err != nil {
					return failDeploy(err)
				}
			} else {
				if _, err := deployer.DeployConfigMap(ctx, deployOpts); err != nil {
					return failDeploy(err)
				}
				eventChannelErr = s.k8sEventChannelEnabler.EnableEventChannelForK8sDeploy(ctx, cluster.ID, effectiveVersion, req.STXCallbackURL)
				if _, err := deployer.DeployWorkloads(ctx, deployOpts); err != nil {
					return failDeploy(err)
				}
			}
			if fresh, getErr := s.repo.GetByID(ctx, cluster.ID, false); getErr == nil && fresh != nil {
				cluster = fresh
			}
		} else {
			if _, err := deployer.Deploy(ctx, deployOpts); err != nil {
				return failDeploy(err)
			}
		}
	} else {
		k8sJSON, err := sessionConfigJSONForStorage(ctx, cfg)
		if err != nil {
			return nil, err
		}
		cluster.Config["kubernetes"] = k8sJSON
		cluster.Status = ClusterStatusRunning
		if err := s.repo.Update(ctx, cluster); err != nil {
			return nil, err
		}
		if req.EnableEventChannel && s.k8sEventChannelEnabler != nil {
			eventChannelErr = s.k8sEventChannelEnabler.EnableEventChannelForK8sDeploy(ctx, cluster.ID, "", req.STXCallbackURL)
			if fresh, getErr := s.repo.GetByID(ctx, cluster.ID, false); getErr == nil && fresh != nil {
				cluster = fresh
			}
		}
	}

	proxyStatus := s.EnsureK8sJavaProxy(ctx, cluster)
	result := &CreateKubernetesResult{Cluster: cluster, ProxyStatus: proxyStatus}
	if eventChannelErr != nil {
		result.EventChannelWarning = eventChannelErr.Error()
	}
	return result, nil
}

func (s *Service) resolveK8sServiceAccountWithRBAC(ctx context.Context, hostID uint, _ string, explicitSA string, _ []k8s.RBACCheckItem) (string, bool) {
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
	return "", false
}

func (s *Service) EnsureK8sJavaProxy(ctx context.Context, cluster *Cluster) *K8sProxyStatus {
	status := &K8sProxyStatus{PodEvents: []string{}}
	spec := cluster.K8sCompanionProxyConfig()
	if spec == nil || s.k8sManager == nil || s.k8sJarLoader == nil {
		status.Message = "k8s companion proxy config or dependencies missing"
		return status
	}
	mode := spec.JavaProxy.Mode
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
		deploySpec := spec.Clone()
		s.enrichStandaloneProxyPullSecrets(ctx, deploySpec)
		epoch := seatunnel.ProxyEpochForVersion(cluster.Version)
		if _, err := proxyMgr.EnsureProxyWithSpec(ctx, deploySpec, code, cluster.ID, epoch); err != nil {
			status.Message = err.Error()
			return status
		}
	}

	if mode == k8s.JavaProxyModeExternal {
		if spec.JavaProxy.ExternalURL == "" {
			status.Message = "java proxy external_url is empty"
			return status
		}
		status.ServiceURL = strings.TrimRight(spec.JavaProxy.ExternalURL, "/")
		probeExternalProxy(status, status.ServiceURL)
		return status
	}
	targetSpec, targetCode, err := s.ResolveK8sCompanionProxyTarget(ctx, cluster)
	if err != nil {
		status.Message = err.Error()
		return status
	}
	baseURL, err := k8s.ResolveCompanionProxyBaseURL(ctx, s.k8sManager, targetSpec, targetCode)
	if err != nil {
		status.Message = err.Error()
		return status
	}
	status.ServiceURL = baseURL

	transport := k8s.NewTransport(s.k8sManager, targetSpec.HostID, targetSpec.Namespace, targetSpec.AccessMode, targetSpec.ExternalBaseURL)
	client, err := transport.HTTPClient(ctx, 5*time.Second)
	if err != nil {
		status.Message = err.Error()
		return status
	}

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
			if ps, psErr := proxyMgr.GetProxyStatusWithSpec(ctx, targetSpec, targetCode); psErr == nil && ps != nil {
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

func (s *Service) DeleteK8sJavaProxy(ctx context.Context, cluster *Cluster) error {
	spec := cluster.K8sCompanionProxyConfig()
	if spec == nil || s.k8sManager == nil {
		return nil
	}
	if spec.JavaProxy.Mode == k8s.JavaProxyModeReuseCluster || spec.JavaProxy.Mode == k8s.JavaProxyModeExternal || spec.JavaProxy.Mode == k8s.JavaProxyModeDisabled {
		return nil
	}
	proxyMgr := k8s.NewJavaProxyManager(s.k8sManager, s.k8sJarLoader)
	return proxyMgr.DeleteProxyWithSpec(ctx, spec, cluster.EffectiveClusterCode())
}

func (s *Service) UninstallK8sSession(ctx context.Context, cluster *Cluster) error {
	cfg := cluster.K8sSessionConfig()
	if cfg == nil || s.k8sManager == nil {
		return nil
	}
	deployer := k8s.NewSessionManager(s.k8sManager)
	switch cfg.ManagementSource {
	case k8s.ManagementSourceSTXDeployed:
		return deployer.Uninstall(ctx, cfg, cluster.EffectiveClusterCode())
	case k8s.ManagementSourceAdopted:
		return deployer.UninstallAdoptedWorkloads(ctx, cfg)
	default:
		return errors.New("cluster: unsupported kubernetes management source for uninstall")
	}
}

func k8sScaleTarget(cfg *k8s.SessionConfig, component string) (string, string) {
	if cfg == nil {
		return "", ""
	}
	component = strings.ToLower(strings.TrimSpace(component))
	if cfg.IsHybrid() || component == "hybrid" {
		kind := cfg.MasterWorkloadKind
		if kind == "" {
			kind = "StatefulSet"
		}
		return kind, strings.TrimSpace(cfg.HybridWorkloadName)
	}
	switch component {
	case "master":
		kind := cfg.MasterWorkloadKind
		if kind == "" {
			kind = "StatefulSet"
		}
		return kind, strings.TrimSpace(cfg.MasterWorkloadName)
	case "worker":
		kind := cfg.WorkerWorkloadKind
		if kind == "" {
			kind = "StatefulSet"
		}
		return kind, strings.TrimSpace(cfg.WorkerWorkloadName)
	}
	return "", ""
}

func (s *Service) ensureNoHPAConflict(ctx context.Context, cfg *k8s.SessionConfig, component string) error {
	kind, name := k8sScaleTarget(cfg, component)
	if name == "" {
		return nil
	}
	clientset, err := s.k8sManager.Clientset(ctx, cfg.HostID)
	if err != nil {
		return err
	}
	hpas, err := clientset.AutoscalingV2().HorizontalPodAutoscalers(cfg.Namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			return nil
		}
		if apierrors.IsForbidden(err) {
			logger.WarnF(ctx, "cluster: skip HPA conflict check for %s/%s because horizontalpodautoscalers list is forbidden", kind, name)
			return nil
		}
		return fmt.Errorf("cluster: verify HPA conflicts for %s/%s failed: %w", kind, name, err)
	}
	for i := range hpas.Items {
		ref := hpas.Items[i].Spec.ScaleTargetRef
		if strings.EqualFold(ref.Kind, kind) && ref.Name == name {
			return fmt.Errorf("cluster: %s/%s is managed by HorizontalPodAutoscaler %q; remove or suspend the HPA before manual scaling", kind, name, hpas.Items[i].Name)
		}
	}
	return nil
}

var k8sUpgradeRolloutTimeout = 2 * time.Minute
var k8sUpgradePollInterval = 2 * time.Second

func desiredWorkloadReplicas(specReplicas *int32) int32 {
	if specReplicas == nil {
		return 1
	}
	return *specReplicas
}

func statefulSetRolloutReady(sts *appsv1.StatefulSet) (bool, string) {
	if sts == nil {
		return false, "missing"
	}
	desired := desiredWorkloadReplicas(sts.Spec.Replicas)
	if sts.Status.ObservedGeneration < sts.Generation {
		return false, fmt.Sprintf("observedGeneration=%d generation=%d", sts.Status.ObservedGeneration, sts.Generation)
	}
	if sts.Status.UpdatedReplicas < desired || sts.Status.ReadyReplicas < desired {
		return false, fmt.Sprintf("updatedReplicas=%d readyReplicas=%d desired=%d", sts.Status.UpdatedReplicas, sts.Status.ReadyReplicas, desired)
	}
	if sts.Status.CurrentRevision != sts.Status.UpdateRevision {
		return false, fmt.Sprintf("currentRevision=%s updateRevision=%s", sts.Status.CurrentRevision, sts.Status.UpdateRevision)
	}
	return true, ""
}

func deploymentRolloutReady(dep *appsv1.Deployment) (bool, string) {
	if dep == nil {
		return false, "missing"
	}
	desired := desiredWorkloadReplicas(dep.Spec.Replicas)
	if dep.Status.ObservedGeneration < dep.Generation {
		return false, fmt.Sprintf("observedGeneration=%d generation=%d", dep.Status.ObservedGeneration, dep.Generation)
	}
	if dep.Status.UpdatedReplicas < desired || dep.Status.ReadyReplicas < desired || dep.Status.AvailableReplicas < desired {
		return false, fmt.Sprintf("updatedReplicas=%d readyReplicas=%d availableReplicas=%d desired=%d", dep.Status.UpdatedReplicas, dep.Status.ReadyReplicas, dep.Status.AvailableReplicas, desired)
	}
	return true, ""
}

func (s *Service) waitK8sWorkloadRollout(ctx context.Context, cfg *k8s.SessionConfig, kind, name string) error {
	if strings.TrimSpace(name) == "" {
		return nil
	}
	clientset, err := s.k8sManager.Clientset(ctx, cfg.HostID)
	if err != nil {
		return err
	}
	deadline := time.Now().Add(k8sUpgradeRolloutTimeout)
	progress := "initializing"
	for {
		ready := false
		switch strings.ToLower(strings.TrimSpace(kind)) {
		case "statefulset", "":
			sts, getErr := clientset.AppsV1().StatefulSets(cfg.Namespace).Get(ctx, name, metav1.GetOptions{})
			if getErr != nil {
				return fmt.Errorf("cluster: get statefulset %q during rollout verification failed: %w", name, getErr)
			}
			ready, progress = statefulSetRolloutReady(sts)
		case "deployment":
			dep, getErr := clientset.AppsV1().Deployments(cfg.Namespace).Get(ctx, name, metav1.GetOptions{})
			if getErr != nil {
				return fmt.Errorf("cluster: get deployment %q during rollout verification failed: %w", name, getErr)
			}
			ready, progress = deploymentRolloutReady(dep)
		default:
			return fmt.Errorf("cluster: unsupported workload kind %q for rollout verification", kind)
		}
		if ready {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("cluster: workload %s/%s rollout did not finish within %s (%s)", strings.ToLower(kind), name, k8sUpgradeRolloutTimeout, progress)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("cluster: workload %s/%s rollout verification interrupted: %w", strings.ToLower(kind), name, ctx.Err())
		case <-time.After(k8sUpgradePollInterval):
		}
	}
}

func k8sUpgradeTargets(cfg *k8s.SessionConfig) []struct{ kind, name string } {
	if cfg == nil {
		return nil
	}
	if cfg.IsHybrid() {
		kind := cfg.MasterWorkloadKind
		if kind == "" {
			kind = "StatefulSet"
		}
		return []struct{ kind, name string }{{kind, cfg.HybridWorkloadName}}
	}
	masterKind := cfg.MasterWorkloadKind
	if masterKind == "" {
		masterKind = "StatefulSet"
	}
	workerKind := cfg.WorkerWorkloadKind
	if workerKind == "" {
		workerKind = "StatefulSet"
	}
	return []struct{ kind, name string }{{masterKind, cfg.MasterWorkloadName}, {workerKind, cfg.WorkerWorkloadName}}
}

func (s *Service) ScaleK8sComponent(ctx context.Context, cluster *Cluster, component string, replicas int) error {
	if cluster == nil || !cluster.Capabilities().SupportsScale {
		return errors.New("cluster: scaling is not supported for this deployment mode")
	}
	cfg, err := s.requireK8sSession(cluster)
	if err != nil {
		return err
	}
	if replicas < 0 || replicas > 50 {
		return errors.New("cluster: replicas out of range")
	}
	if err := s.ensureNoHPAConflict(ctx, cfg, component); err != nil {
		return err
	}
	ops := k8s.NewSessionManager(s.k8sManager)
	if err := ops.Scale(ctx, cfg, component, replicas); err != nil {
		return err
	}

	if component == "hybrid" {
		cfg.HybridReplicas = replicas
	} else if component == "master" {
		cfg.MasterReplicas = replicas
	} else if component == "worker" {
		cfg.WorkerReplicas = replicas
	} else {
		return nil
	}
	k8sJSON, err := sessionConfigJSONForStorage(ctx, cfg)
	if err != nil {
		return err
	}
	cluster.Config["kubernetes"] = k8sJSON
	return s.repo.Update(ctx, cluster)
}

func (s *Service) RolloutRestartK8s(ctx context.Context, cluster *Cluster, component string) error {
	if cluster == nil || !cluster.Capabilities().SupportsRolloutRestart {
		return errors.New("cluster: rollout restart is not supported for this deployment mode")
	}
	cfg, err := s.requireK8sSession(cluster)
	if err != nil {
		return err
	}
	s.attachK8sPreviewSinkOnMaintenance(ctx, cluster, cfg, "", component)
	ops := k8s.NewSessionManager(s.k8sManager)
	return ops.RolloutRestart(ctx, cfg, component)
}

func (s *Service) GetK8sWorkloadSpec(ctx context.Context, cluster *Cluster) (*k8s.SessionWorkloadSpec, error) {
	if cluster == nil || !infra.IsK8sSession(cluster.InfraType) {
		return nil, errors.New("cluster: workload spec is only supported for kubernetes session clusters")
	}
	cfg, err := s.requireK8sSession(cluster)
	if err != nil {
		return nil, err
	}
	ops := k8s.NewSessionManager(s.k8sManager)
	return ops.GetWorkloadSpec(ctx, cfg)
}

func (s *Service) UpdateK8sWorkloadSpec(ctx context.Context, cluster *Cluster, req *k8s.SessionWorkloadSpecUpdate) (*k8s.SessionWorkloadSpec, error) {
	if cluster == nil || !infra.IsK8sSession(cluster.InfraType) {
		return nil, errors.New("cluster: workload spec update is only supported for kubernetes session clusters")
	}
	if req == nil {
		return nil, errors.New("cluster: workload spec update payload is required")
	}
	cfg, err := s.requireK8sSession(cluster)
	if err != nil {
		return nil, err
	}
	if cfg.IsHybrid() {
		if req.Hybrid != nil && req.Hybrid.Replicas != nil {
			if err := s.ensureNoHPAConflict(ctx, cfg, "hybrid"); err != nil {
				return nil, err
			}
		}
	} else {
		if req.Master != nil && req.Master.Replicas != nil {
			if err := s.ensureNoHPAConflict(ctx, cfg, "master"); err != nil {
				return nil, err
			}
		}
		if req.Worker != nil && req.Worker.Replicas != nil {
			if err := s.ensureNoHPAConflict(ctx, cfg, "worker"); err != nil {
				return nil, err
			}
		}
	}

	effectiveReq := *req
	if cfg.ManagementSource == k8s.ManagementSourceSTXDeployed && s.k8sPreviewSinkJarLoader != nil {
		jarBytes, loadErr := s.k8sPreviewSinkJarLoader(strings.TrimSpace(cluster.Version))
		if loadErr != nil {
			logger.WarnF(ctx, "[k8s-maintenance] load preview sink jar failed for cluster id=%d code=%s version=%s: %v",
				cluster.ID, cluster.EffectiveClusterCode(), strings.TrimSpace(cluster.Version), loadErr)
		} else if len(jarBytes) > 0 {
			effectiveReq.PreviewSinkAttach = &k8s.PreviewSinkAttachSpec{
				ClusterCode: cluster.EffectiveClusterCode(),
				ClusterID:   cluster.ID,
				JarBytes:    jarBytes,
			}
		}
	}
	ops := k8s.NewSessionManager(s.k8sManager)
	updated, err := ops.UpdateWorkloadSpec(ctx, cfg, &effectiveReq)
	if err != nil {
		return nil, err
	}

	isSTXDeployed := cfg.ManagementSource == k8s.ManagementSourceSTXDeployed
	cfg.ServiceAccount = updated.ServiceAccount
	if cfg.IsHybrid() {
		if updated.Hybrid != nil {
			cfg.HybridReplicas = updated.Hybrid.Replicas
			cfg.Resources.Hybrid = &k8s.ResourceRequirement{
				CPU:    updated.Hybrid.CPU,
				Memory: updated.Hybrid.Memory,
			}
		}
		if req.Hybrid != nil && req.Hybrid.HeapMB != nil {
			if cfg.JVM == nil {
				cfg.JVM = &k8s.SessionJVMConfig{}
			}
			cfg.JVM.HybridHeapMB = *req.Hybrid.HeapMB
			if *req.Hybrid.HeapMB == 0 && isSTXDeployed && updated.Hybrid != nil {
				updated.Hybrid.HeapMB = 0
			}
		}
		cfg.NodeSelector = updated.NodeSelector
		cfg.Tolerations = updated.Tolerations
		cfg.MasterNodeSelector = nil
		cfg.WorkerNodeSelector = nil
		cfg.MasterTolerations = nil
		cfg.WorkerTolerations = nil
	} else {
		if updated.Master != nil {
			cfg.MasterReplicas = updated.Master.Replicas
			cfg.Resources.Master = k8s.ResourceRequirement{
				CPU:    updated.Master.CPU,
				Memory: updated.Master.Memory,
			}
		}
		if updated.Worker != nil {
			cfg.WorkerReplicas = updated.Worker.Replicas
			cfg.Resources.Worker = k8s.ResourceRequirement{
				CPU:    updated.Worker.CPU,
				Memory: updated.Worker.Memory,
			}
		}
		if req.Master != nil && req.Master.HeapMB != nil {
			if cfg.JVM == nil {
				cfg.JVM = &k8s.SessionJVMConfig{}
			}
			cfg.JVM.MasterHeapMB = *req.Master.HeapMB
			if *req.Master.HeapMB == 0 && isSTXDeployed && updated.Master != nil {
				updated.Master.HeapMB = 0
			}
		}
		if req.Worker != nil && req.Worker.HeapMB != nil {
			if cfg.JVM == nil {
				cfg.JVM = &k8s.SessionJVMConfig{}
			}
			cfg.JVM.WorkerHeapMB = *req.Worker.HeapMB
			if *req.Worker.HeapMB == 0 && isSTXDeployed && updated.Worker != nil {
				updated.Worker.HeapMB = 0
			}
		}
		if updated.SplitNodeScheduling {
			cfg.NodeSelector = nil
			cfg.Tolerations = nil
			cfg.MasterNodeSelector = updated.MasterNodeSelector
			cfg.WorkerNodeSelector = updated.WorkerNodeSelector
			cfg.MasterTolerations = updated.MasterTolerations
			cfg.WorkerTolerations = updated.WorkerTolerations
		} else {
			cfg.NodeSelector = updated.NodeSelector
			cfg.Tolerations = updated.Tolerations
			cfg.MasterNodeSelector = nil
			cfg.WorkerNodeSelector = nil
			cfg.MasterTolerations = nil
			cfg.WorkerTolerations = nil
		}
	}

	if mode := cfg.JavaProxy.Mode; mode == "" || mode == k8s.JavaProxyModeManaged {
		proxyDeployment, _, _ := k8s.ProxyResourceNames(cluster.EffectiveClusterCode())
		if cfg.JavaProxy.DeploymentName != "" {
			proxyDeployment = cfg.JavaProxy.DeploymentName
		}
		proxyRole := "master"
		if cfg.IsHybrid() {
			proxyRole = "hybrid"
		}
		if err := ops.PatchProxyScheduling(
			ctx,
			cfg,
			proxyDeployment,
			req.ServiceAccount,
			cfg.EffectiveNodeSelectorForRole(proxyRole),
			cfg.EffectiveTolerationSpecsForRole(proxyRole),
		); err != nil {
			return nil, err
		}
	}

	k8sJSON, err := k8sConfigJSON(cfg)
	if err != nil {
		return nil, err
	}
	cluster.Config["kubernetes"] = k8sJSON
	if err := s.repo.Update(ctx, cluster); err != nil {
		return nil, err
	}
	s.beginMemberGrace(cluster.ID)
	return updated, nil
}

func (s *Service) UpgradeK8sImage(ctx context.Context, cluster *Cluster, image string, targetVersion ...string) error {
	if cluster == nil || !cluster.Capabilities().SupportsImageUpgrade {
		return errors.New("cluster: immutable image upgrade is not supported for this deployment mode")
	}
	cfg, err := s.requireK8sSession(cluster)
	if err != nil {
		return err
	}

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
		updateCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		_ = s.repo.Update(updateCtx, cluster)
		return step
	}

	originalImage := cfg.Image
	cfg.Image = image
	if err := s.ensureK8sRegistryCredential(ctx, cfg, cluster); err != nil {
		cfg.Image = originalImage
		return fail(err)
	}
	cfg.Image = originalImage

	if strings.TrimSpace(image) != "" && strings.TrimSpace(image) != strings.TrimSpace(originalImage) {
		s.attachK8sPreviewSinkOnMaintenance(ctx, cluster, cfg, resolvedVersion, "")
	}
	ops := k8s.NewSessionManager(s.k8sManager)
	if err := ops.UpgradeImage(ctx, cfg, image); err != nil {
		return fail(err)
	}
	for _, target := range k8sUpgradeTargets(cfg) {
		if err := s.waitK8sWorkloadRollout(ctx, cfg, target.kind, target.name); err != nil {
			return fail(err)
		}
	}

	if mode := cfg.JavaProxy.Mode; mode == "" || mode == k8s.JavaProxyModeManaged {
		proxyDeployment, _, _ := k8s.ProxyResourceNames(cluster.EffectiveClusterCode())
		if cfg.JavaProxy.DeploymentName != "" {
			proxyDeployment = cfg.JavaProxy.DeploymentName
		}
		if err := ops.PatchProxyImage(ctx, cfg, proxyDeployment, image); err != nil {
			return fail(err)
		}
		if err := s.waitK8sWorkloadRollout(ctx, cfg, "Deployment", proxyDeployment); err != nil && !apierrors.IsNotFound(err) {
			return fail(err)
		}
	}

	cfg.Image = image
	if resolvedVersion != "" {
		cluster.Version = resolvedVersion
	} else if ver := k8s.ExtractSemverFromImage(image); ver != "" {
		cluster.Version = ver
	}
	k8sJSON, err := sessionConfigJSONForStorage(ctx, cfg)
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

func (s *Service) checkDuplicateAdoptedK8sWorkload(ctx context.Context, cfg *k8s.SessionConfig) error {
	if s.repo == nil || cfg == nil || cfg.HostID == 0 {
		return nil
	}
	targetNS := strings.TrimSpace(cfg.Namespace)
	if targetNS == "" {
		targetNS = "default"
	}
	targetWorkload := strings.TrimSpace(cfg.MasterWorkloadName)
	if cfg.IsHybrid() {
		targetWorkload = strings.TrimSpace(cfg.HybridWorkloadName)
	}
	if targetWorkload == "" {
		return nil
	}
	adopted, err := s.AdoptedK8sWorkloads(ctx, cfg.HostID, targetNS)
	if err != nil {
		return err
	}
	if existing, ok := adopted[strings.ToLower(targetWorkload)]; ok {
		return fmt.Errorf("%w: %s", ErrK8sClusterAlreadyAdopted, fmt.Sprintf(
			locale.Pick(ctx,
				"目标工作负载 %s/%s 已由集群「%s」（ID=%d）注册，请勿重复纳管",
				"target workload %s/%s is already registered by cluster %q (ID=%d); duplicate adoption is not allowed"),
			targetNS, targetWorkload, existing.Name, existing.ID,
		))
	}
	return nil
}

func (s *Service) AdoptedK8sWorkloads(ctx context.Context, hostID uint, namespace string) (map[string]*Cluster, error) {
	adopted := map[string]*Cluster{}
	if s.repo == nil || hostID == 0 {
		return adopted, nil
	}
	targetNS := strings.TrimSpace(namespace)
	if targetNS == "" {
		targetNS = "default"
	}
	existingClusters, _, err := s.repo.List(ctx, &ClusterFilter{Scope: ClusterScopePersistent})
	if err != nil {
		return nil, err
	}
	for _, existing := range existingClusters {
		if existing == nil || !infra.IsK8sSession(existing.InfraType) {
			continue
		}
		existingCfg := existing.K8sSessionConfig()
		if existingCfg == nil {
			continue
		}
		existingHostID := existingCfg.HostID
		if existingHostID == 0 && existing.K8sHostID != nil {
			existingHostID = *existing.K8sHostID
		}
		if existingHostID != hostID {
			continue
		}
		existingNS := strings.TrimSpace(existingCfg.Namespace)
		if existingNS == "" {
			existingNS = "default"
		}
		if existingNS != targetNS {
			continue
		}
		for _, name := range adoptedK8sWorkloadNames(existingCfg, existing.DeploymentMode) {
			adopted[strings.ToLower(name)] = existing
		}
	}
	return adopted, nil
}

func adoptedK8sWorkloadNames(cfg *k8s.SessionConfig, deploymentMode DeploymentMode) []string {
	if cfg == nil {
		return nil
	}
	names := make([]string, 0, 3)
	if cfg.IsHybrid() || deploymentMode == DeploymentModeHybrid {
		if hybrid := strings.TrimSpace(cfg.HybridWorkloadName); hybrid != "" {
			names = append(names, hybrid)
		}
	}
	if master := strings.TrimSpace(cfg.MasterWorkloadName); master != "" {
		names = append(names, master)
	}
	if worker := strings.TrimSpace(cfg.WorkerWorkloadName); worker != "" {
		names = append(names, worker)
	}
	return names
}

func semverLikeTag(tag string) bool {
	return k8s.ExtractSemverFromTag(tag) != ""
}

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

func (s *Service) GetK8sPods(ctx context.Context, cluster *Cluster) ([]*k8s.PodInfo, error) {
	return s.ListK8sRuntimePods(ctx, cluster)
}

func (s *Service) GetK8sPodLogs(ctx context.Context, cluster *Cluster, podName string, tailLines int) (string, error) {
	return s.ReadK8sPodLogs(ctx, cluster, podName, int64(tailLines), nil)
}

func (s *Service) GetK8sPodLogsWithMode(ctx context.Context, cluster *Cluster, podName string, lines int, mode string) (string, error) {
	return s.ReadK8sPodLogsWithMode(ctx, cluster, podName, int64(lines), mode, nil)
}

func (s *Service) OpenK8sPodLogsDownload(ctx context.Context, cluster *Cluster, podName string) (io.ReadCloser, string, string, error) {
	return s.OpenK8sPodLogsStream(ctx, cluster, podName, k8s.MaxPodLogDownloadBytes)
}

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

func (s *Service) ReadK8sConfigMap(ctx context.Context, cluster *Cluster) (map[string]string, error) {
	_, files, err := s.ReadK8sEffectiveConfigFiles(ctx, cluster)
	if err != nil {
		return nil, err
	}
	if files == nil {
		return map[string]string{}, nil
	}
	return files, nil
}

func (s *Service) WriteK8sConfigMapFile(ctx context.Context, cluster *Cluster, fileName, content string, restart bool) error {
	if cluster != nil && cluster.IsK8sAppTemplate() {
		return s.writeK8sAppTemplateConfigMapFile(ctx, cluster, fileName, content)
	}
	cfg, err := s.requireK8sSession(cluster)
	if err != nil {
		return err
	}
	if strings.Contains(content, "******") {
		files, readErr := s.ReadK8sConfigMap(ctx, cluster)
		if readErr != nil {
			return readErr
		}
		restored, restoreErr := audit.RestoreMaskedYAML(files[fileName], content)
		if restoreErr != nil {
			return localizeMaskedSecretRestoreError(ctx, restoreErr)
		}
		content = restored
	}
	ops := k8s.NewSessionManager(s.k8sManager)
	return ops.WriteConfigMapFile(ctx, cfg, fileName, content, restart)
}

func IsLoopbackCallbackHost(host string) bool {
	host = strings.ToLower(strings.Trim(strings.TrimSpace(host), "[]"))
	if host == "" || host == "localhost" || host == "::1" || host == "0.0.0.0" || host == "::" {
		return true
	}
	if strings.HasPrefix(host, "127.") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil && (ip.IsLoopback() || ip.IsUnspecified()) {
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

// @Summary 创建 K8s 集群（纳管或部署） / Create a kubernetes cluster (adopt or deploy)
// @Tags clusters
// @Produce json
// @Param body body map[string]interface{} true "创建请求 / Create request"
// @Success 200 {object} map[string]interface{}
// @Router /api/v1/clusters/kubernetes [post]
func (h *Handler) CreateKubernetesCluster(c *gin.Context) {
	var req K8sClusterCreateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error_msg": httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	result, err := h.service.CreateKubernetes(c.Request.Context(), &req)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), gin.H{"error_msg": err.Error()})
		return
	}
	if result != nil {
		result.Cluster = maskClusterEntityConfigForResponse(result.Cluster)
	}
	c.JSON(http.StatusOK, gin.H{"error_msg": "", "data": result})
}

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
		c.JSON(http.StatusBadRequest, gin.H{"error_msg": httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	if err := h.service.ScaleK8sComponent(c.Request.Context(), cluster, req.Component, req.Replicas); err != nil {
		c.JSON(h.getStatusCodeForError(err), gin.H{"error_msg": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"error_msg": "", "data": gin.H{"success": true}})
}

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
		c.JSON(http.StatusBadRequest, gin.H{"error_msg": httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	if err := h.service.RolloutRestartK8s(c.Request.Context(), cluster, req.Component); err != nil {
		c.JSON(h.getStatusCodeForError(err), gin.H{"error_msg": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"error_msg": "", "data": gin.H{"success": true}})
}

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
		c.JSON(http.StatusBadRequest, gin.H{"error_msg": httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	if err := h.service.UpgradeK8sImage(c.Request.Context(), cluster, req.Image, req.TargetVersion); err != nil {
		c.JSON(h.getStatusCodeForError(err), gin.H{"error_msg": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"error_msg": "", "data": gin.H{"success": true}})
}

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

// @Summary 读取 Pod 日志 / Read pod logs
// @Tags clusters
// @Produce json
// @Param id path int true "集群 ID / Cluster ID"
// @Param pod path string true "Pod 名 / Pod name"
// @Param tail_lines query int false "Log line count"
// @Param mode query string false "Read mode: tail or head"
// @Param previous query bool false "Read logs from the previous container instance"
// @Param since query string false "RFC3339 time or positive duration"
// @Param filter query string false "Log filter pattern; regular expressions are supported"
// @Param context query int false "Context lines around each match"
// @Success 200 {object} map[string]interface{}
// @Router /api/v1/clusters/{id}/k8s/pods/{pod}/logs [get]
func (h *Handler) GetK8sPodLogsHandler(c *gin.Context) {
	cluster, ok := h.loadK8sCluster(c)
	if !ok {
		return
	}
	podName := c.Param("pod")
	tail := 500
	rawLines := c.Query("tail_lines")
	if rawLines == "" {
		rawLines = c.Query("lines")
	}
	if rawLines != "" {
		n, parseErr := strconv.Atoi(strings.TrimSpace(rawLines))
		if parseErr != nil || n <= 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error_msg": "tail_lines must be a positive integer"})
			return
		}
		tail = n
	}
	mode := strings.ToLower(strings.TrimSpace(c.Query("mode")))
	switch mode {
	case "", "tail":
		mode = "tail"
	case "head":
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error_msg": "mode must be tail or head"})
		return
	}
	var since *time.Time
	if sinceRaw := strings.TrimSpace(c.Query("since")); sinceRaw != "" {
		parsed, parseErr := time.Parse(time.RFC3339, sinceRaw)
		if parseErr != nil {
			duration, durationErr := time.ParseDuration(sinceRaw)
			if durationErr != nil || duration <= 0 {
				c.JSON(http.StatusBadRequest, gin.H{"error_msg": "since must be RFC3339 or a positive duration"})
				return
			}
			parsed = time.Now().Add(-duration)
		}
		since = &parsed
	}
	filter := c.Query("filter")
	regex := false
	if regexRaw := strings.TrimSpace(c.Query("regex")); regexRaw != "" {
		switch strings.ToLower(regexRaw) {
		case "true", "1":
			regex = true
		case "false", "0":
			regex = false
		default:
			c.JSON(http.StatusBadRequest, gin.H{"error_msg": "regex must be true or false"})
			return
		}
	}
	contextLines := 0
	if contextRaw := strings.TrimSpace(c.Query("context")); contextRaw != "" {
		parsed, parseErr := strconv.Atoi(contextRaw)
		if parseErr != nil || parsed < 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error_msg": "context must be a non-negative integer"})
			return
		}
		contextLines = parsed
	}
	previous := strings.EqualFold(c.Query("previous"), "true")
	logs, err := h.service.ReadK8sPodLogsAdvanced(c.Request.Context(), cluster, podName, int64(tail), mode, since, previous, filter, contextLines, regex)
	resultStatus := "succeeded"
	if err != nil {
		resultStatus = "failed"
	}
	_ = audit.RecordFromGin(c, h.auditRepo, clusterAuditUserID(c), clusterAuditUsername(c),
		"cluster.k8s.pod.logs.read", "cluster_k8s_pod_logs", audit.UintID(cluster.ID)+"/"+podName, "", audit.AuditDetails{
			"risk_level":         "R0",
			"result_status":      resultStatus,
			"client_type":        clusterAuditClientType(c),
			"tail_lines":         tail,
			"mode":               mode,
			"previous":           previous,
			"since":              c.Query("since"),
			"regex":              regex,
			"has_filter":         filter != "",
			"context":            contextLines,
			"log_bytes_returned": len(logs),
		})
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), gin.H{"error_msg": audit.RedactText(err.Error())})
		return
	}
	c.JSON(http.StatusOK, gin.H{"error_msg": "", "data": gin.H{"logs": audit.RedactText(logs)}})
}

// @Summary 流式下载 Pod 完整日志 / Stream full logs of a Kubernetes pod
// @Tags clusters
// @Produce plain
// @Param id path int true "集群 ID / Cluster ID"
// @Param pod path string true "Pod 名 / Pod name"
// @Success 200 {string} string
// @Router /api/v1/clusters/{id}/k8s/pods/{pod}/logs/download [get]
func (h *Handler) DownloadK8sPodLogsHandler(c *gin.Context) {
	cluster, ok := h.loadK8sCluster(c)
	if !ok {
		return
	}
	podName := c.Param("pod")
	stream, filename, source, err := h.service.OpenK8sPodLogsDownload(c.Request.Context(), cluster, podName)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), gin.H{"error_msg": err.Error()})
		return
	}
	defer stream.Close()

	c.Header("Content-Type", "text/plain; charset=utf-8")
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	c.Header("Cache-Control", "no-store")
	if source != "" {
		c.Header("X-STX-Log-Source", source)
	}
	c.Status(http.StatusOK)
	_, _ = audit.StreamRedactedText(c.Writer, stream, k8s.MaxPodLogDownloadBytes)
}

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

// @Summary 重试 STX Java Proxy 拉起 / Retry STX Java Proxy bootstrap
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
	redacted := make(map[string]string, len(data))
	for name, content := range data {
		redacted[name] = audit.RedactYAML(content)
	}
	c.JSON(http.StatusOK, gin.H{"error_msg": "", "data": redacted})
}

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
		c.JSON(http.StatusBadRequest, gin.H{"error_msg": httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	if err := h.service.WriteK8sConfigMapFile(c.Request.Context(), cluster, fileName, req.Content, req.Restart); err != nil {
		c.JSON(h.getStatusCodeForError(err), gin.H{"error_msg": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"error_msg": "", "data": gin.H{"success": true}})
}

// @Summary 读取 K8s Session 集群工作负载规格与调度配置 / Read live Kubernetes session workload spec and scheduling
// @Tags clusters
// @Produce json
// @Param id path int true "集群 ID / Cluster ID"
// @Success 200 {object} map[string]interface{}
// @Router /api/v1/clusters/{id}/k8s/workload-spec [get]
func (h *Handler) GetK8sWorkloadSpecHandler(c *gin.Context) {
	cluster, ok := h.loadK8sCluster(c)
	if !ok {
		return
	}
	spec, err := h.service.GetK8sWorkloadSpec(c.Request.Context(), cluster)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), gin.H{"error_msg": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"error_msg": "", "data": spec})
}

// @Summary 更新 K8s Session 集群工作负载规格与调度配置 / Update live Kubernetes session workload spec and scheduling
// @Tags clusters
// @Produce json
// @Param id path int true "集群 ID / Cluster ID"
// @Param body body k8s.SessionWorkloadSpecUpdate true "工作负载规格更新 / Workload spec update"
// @Success 200 {object} map[string]interface{}
// @Router /api/v1/clusters/{id}/k8s/workload-spec [put]
func (h *Handler) UpdateK8sWorkloadSpecHandler(c *gin.Context) {
	cluster, ok := h.loadK8sCluster(c)
	if !ok {
		return
	}
	var req k8s.SessionWorkloadSpecUpdate
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error_msg": httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	updated, err := h.service.UpdateK8sWorkloadSpec(c.Request.Context(), cluster, &req)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), gin.H{"error_msg": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"error_msg": "", "data": updated})
}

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

func (s *Service) executeK8sLifecycleOperation(ctx context.Context, cluster *Cluster, operation OperationType) (*OperationResult, error) {
	if cluster == nil || !cluster.Capabilities().HasPersistentNodes {
		return nil, errors.New("cluster: start/stop/restart is not supported for kubernetes application templates or ephemeral instances")
	}
	cfg, err := s.requireK8sSession(cluster)
	if err != nil {
		return nil, err
	}
	ops := k8s.NewSessionManager(s.k8sManager)
	result := &OperationResult{ClusterID: cluster.ID, Operation: operation, Success: true, NodeResults: []*NodeOperationResult{}}

	persist := func() error {
		k8sJSON, err := sessionConfigJSONForStorage(ctx, cfg)
		if err != nil {
			return err
		}
		cluster.Config["kubernetes"] = k8sJSON
		return s.repo.Update(ctx, cluster)
	}

	switch operation {
	case OperationRestart:
		s.attachK8sPreviewSinkOnMaintenance(ctx, cluster, cfg, "", "")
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
				if cur, curErr := ops.GetReplicas(ctx, cfg, "hybrid"); curErr == nil && cur == 0 {
					s.attachK8sPreviewSinkOnMaintenance(ctx, cluster, cfg, "", "hybrid")
				}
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
				if cur, curErr := ops.GetReplicas(ctx, cfg, "master"); curErr == nil && cur == 0 {
					s.attachK8sPreviewSinkOnMaintenance(ctx, cluster, cfg, "", "master")
				}
				if err := ops.Scale(ctx, cfg, "master", masterTarget); err != nil {
					return nil, err
				}
			}
			if cfg.WorkerWorkloadName != "" {
				if cur, curErr := ops.GetReplicas(ctx, cfg, "worker"); curErr == nil && cur == 0 {
					s.attachK8sPreviewSinkOnMaintenance(ctx, cluster, cfg, "", "worker")
				}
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

func (s *Service) attachK8sPreviewSinkOnMaintenance(ctx context.Context, cluster *Cluster, cfg *k8s.SessionConfig, versionOverride string, role string) {
	if s == nil || cluster == nil || cfg == nil || s.k8sManager == nil || s.k8sPreviewSinkJarLoader == nil {
		return
	}
	if cfg.ManagementSource != k8s.ManagementSourceSTXDeployed {
		return
	}
	effectiveVersion := strings.TrimSpace(versionOverride)
	if effectiveVersion == "" {
		effectiveVersion = strings.TrimSpace(cluster.Version)
	}
	jarBytes, loadErr := s.k8sPreviewSinkJarLoader(effectiveVersion)
	if loadErr != nil {
		logger.WarnF(ctx, "[k8s-maintenance] load preview sink jar failed for cluster id=%d code=%s version=%s: %v",
			cluster.ID, cluster.EffectiveClusterCode(), effectiveVersion, loadErr)
		return
	}
	if _, attachErr := k8s.NewSessionManager(s.k8sManager).AttachSessionPreviewSink(ctx, cfg, cluster.EffectiveClusterCode(), cluster.ID, jarBytes, role); attachErr != nil {
		logger.WarnF(ctx, "[k8s-maintenance] attach preview sink failed for cluster id=%d code=%s: %v",
			cluster.ID, cluster.EffectiveClusterCode(), attachErr)
	}
}

func (s *Service) ensureK8sRegistryCredential(ctx context.Context, cfg *k8s.SessionConfig, cluster *Cluster) error {
	if cfg == nil {
		return nil
	}
	spec := cfg.CompanionProxySpec()
	if err := s.ensureK8sRegistryCredentialForSpec(ctx, spec, cluster); err != nil {
		return err
	}
	cfg.ImagePullSecrets = append([]string(nil), spec.ImagePullSecrets...)
	return nil
}

func (s *Service) ensureK8sRegistryCredentialForSpec(ctx context.Context, spec *k8s.CompanionProxySpec, cluster *Cluster) error {
	if s.k8sManager == nil || spec == nil {
		return nil
	}
	strategy := k8s.NormalizeImagePullStrategy(spec.ImagePullStrategy)
	if strategy == k8s.ImagePullStrategyClusterGlobal {
		spec.ImagePullSecrets = nil
		return nil
	}
	imageRef := strings.TrimSpace(spec.Image)
	if imageRef == "" {
		return nil
	}
	names := k8s.ResourceNamesFor(cluster.EffectiveClusterCode())
	for _, secretName := range spec.ImagePullSecrets {
		trimmed := strings.TrimSpace(secretName)
		if trimmed != "" && trimmed != names.RegistryCredentialSecret {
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
	clientset, err := s.k8sManager.Clientset(ctx, spec.HostID)
	if err != nil {
		return err
	}
	if saSecrets, saErr := k8s.ServiceAccountPullSecrets(ctx, clientset, spec.Namespace, spec.ServiceAccount); saErr == nil && len(saSecrets) > 0 {
		return nil
	}
	password, err := row.DecryptPassword()
	if err != nil {
		return fmt.Errorf("cluster: decrypt registry credential: %w", err)
	}
	if err := k8s.EnsureNamespace(ctx, clientset, spec.Namespace); err != nil {
		return err
	}
	secretName, err := k8s.EnsureRegistryCredentialSecret(ctx, clientset, spec.Namespace, cluster.EffectiveClusterCode(), row.Host, row.Username, password)
	if err != nil {
		if apierrors.IsForbidden(err) {
			return fmt.Errorf("%w: %s", ErrRegistrySecretForbidden, fmt.Sprintf(locale.Pick(ctx, "缺少命名空间 secrets 写权限，无法为仓库 %s 自动代建拉取 Secret；请授予 secrets 权限、切换为「集群已全局配置」，或指定已有 imagePullSecrets", "missing namespace secrets write permission to auto-create pull secret for registry %s; grant secrets permissions, select cluster-global pull, or specify an existing imagePullSecret"), row.Host))
		}
		return err
	}
	for _, existing := range spec.ImagePullSecrets {
		if existing == secretName {
			return nil
		}
	}
	spec.ImagePullSecrets = append(spec.ImagePullSecrets, secretName)
	return nil
}

func (s *Service) enrichStandaloneProxyPullSecrets(ctx context.Context, spec *k8s.CompanionProxySpec) {
	if s.k8sManager == nil || spec == nil || !spec.Standalone {
		return
	}
	if len(spec.ImagePullSecrets) > 0 || k8s.NormalizeImagePullStrategy(spec.ImagePullStrategy) == k8s.ImagePullStrategyClusterGlobal {
		return
	}
	engineSA := strings.TrimSpace(spec.ServiceAccount)
	if engineSA == "" || engineSA == "default" {
		return
	}
	clientset, err := s.k8sManager.Clientset(ctx, spec.HostID)
	if err != nil {
		return
	}
	engineSecrets, err := k8s.ServiceAccountPullSecrets(ctx, clientset, spec.Namespace, engineSA)
	if err != nil || len(engineSecrets) == 0 {
		return
	}
	defaultSecrets, _ := k8s.ServiceAccountPullSecrets(ctx, clientset, spec.Namespace, "default")
	defaultSet := make(map[string]struct{}, len(defaultSecrets))
	for _, name := range defaultSecrets {
		defaultSet[name] = struct{}{}
	}
	for _, name := range engineSecrets {
		if _, ok := defaultSet[name]; !ok {
			spec.ImagePullSecrets = append(spec.ImagePullSecrets, name)
		}
	}
}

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
