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
)

var ErrK8sHostInvalid = errors.New("cluster: k8s host invalid or not kubernetes type")

var ErrEventCallbackLoopback = errors.New("cluster: event channel callback URL host is loopback; inside engine pods it resolves to the container itself, not the STX control plane")

func (s *Service) SetK8sDependencies(mgr *k8s.ClientManager, jarLoader k8s.ProxyJarLoader, hostTypeChecker K8sHostTypeChecker) {
	s.k8sManager = mgr
	s.k8sJarLoader = jarLoader
	s.k8sHostTypeChecker = hostTypeChecker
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

	ImagePullStrategy string `json:"image_pull_strategy"`
	ImagePullSecrets  string `json:"image_pull_secrets"`
	DeploymentMode    string `json:"deployment_mode"`
	HybridReplicas    int    `json:"hybrid_replicas"`
	HybridCPU         string `json:"hybrid_cpu"`
	HybridMemory      string `json:"hybrid_memory"`

	EnableEventChannel bool                      `json:"enable_event_channel"`
	STXCallbackURL     string                    `json:"stx_callback_url"`
	JVM                *k8s.SessionJVMConfig     `json:"jvm,omitempty"`
	Runtime            *k8s.SessionRuntimeConfig `json:"runtime,omitempty"`
	Checkpoint         *k8s.SessionStorageSpec   `json:"checkpoint,omitempty"`
	IMAP               *k8s.SessionStorageSpec   `json:"imap,omitempty"`
}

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

func deploymentModeFromRequest(req *K8sClusterCreateRequest) DeploymentMode {
	if strings.EqualFold(strings.TrimSpace(req.DeploymentMode), "hybrid") {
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

	cfg, err := sessionConfigFromRequest(req)
	if err != nil {
		return nil, err
	}
	if req.EnableEventChannel && strings.TrimSpace(req.STXCallbackURL) != "" {

		override := strings.TrimSpace(req.STXCallbackURL)
		parsed, parseErr := urlpkg.Parse(override)
		if parseErr != nil || parsed == nil || IsLoopbackCallbackHost(parsed.Hostname()) {
			return nil, ErrEventCallbackLoopback
		}
	}

	initialStatus := ClusterStatusCreated
	if cfg.ManagementSource == k8s.ManagementSourceSTXDeployed {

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

		if missing := verifyAdoptedK8sObjectsExist(ctx, s.k8sManager, cfg); len(missing) > 0 {
			return nil, fmt.Errorf("%s: %s", locale.Pick(ctx, "纳管对象在 K8s 中不存在", "adoption targets missing in Kubernetes"), strings.Join(missing, "；"))
		}
	}

	if err := s.repo.Create(ctx, cluster); err != nil {
		return nil, err
	}

	if cfg.ManagementSource == k8s.ManagementSourceSTXDeployed {

		if err := s.ensureK8sRegistryCredential(ctx, cfg, cluster); err != nil {
			_ = s.repo.Delete(ctx, cluster.ID)
			return nil, err
		}
		resolvedSA, createRBAC := s.resolveK8sServiceAccountWithRBAC(ctx, req.HostID, cfg.Namespace, cfg.ServiceAccount, nil)
		cfg.ServiceAccount = resolvedSA
		deployer := k8s.NewSessionManager(s.k8sManager)
		if _, err := deployer.Deploy(ctx, &k8s.DeployOptions{Config: cfg, ClusterCode: cluster.EffectiveClusterCode(), ClusterID: cluster.ID, CreateRBAC: createRBAC}); err != nil {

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

	if cfg.ManagementSource != k8s.ManagementSourceSTXDeployed {
		cluster.Status = ClusterStatusRunning
	}
	if err := s.repo.Update(ctx, cluster); err != nil {
		return nil, err
	}

	var eventChannelErr error
	if req.EnableEventChannel && s.k8sEventChannelEnabler != nil {

		eventChannelErr = s.k8sEventChannelEnabler.EnableEventChannelForK8sDeploy(ctx, cluster.ID, req.Version, req.STXCallbackURL)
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
	cfg := cluster.K8sSessionConfig()
	if cfg == nil || s.k8sManager == nil {
		return nil
	}
	proxyMgr := k8s.NewJavaProxyManager(s.k8sManager, s.k8sJarLoader)
	return proxyMgr.DeleteProxy(ctx, cfg, cluster.EffectiveClusterCode())
}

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

func (s *Service) RolloutRestartK8s(ctx context.Context, cluster *Cluster, component string) error {
	cfg, err := s.requireK8sSession(cluster)
	if err != nil {
		return err
	}
	ops := k8s.NewSessionManager(s.k8sManager)
	return ops.RolloutRestart(ctx, cfg, component)
}

func (s *Service) UpgradeK8sImage(ctx context.Context, cluster *Cluster, image string, targetVersion ...string) error {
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
		_ = s.repo.Update(ctx, cluster)
		return step
	}

	originalImage := cfg.Image
	cfg.Image = image
	if err := s.ensureK8sRegistryCredential(ctx, cfg, cluster); err != nil {
		cfg.Image = originalImage
		return fail(err)
	}
	cfg.Image = originalImage

	ops := k8s.NewSessionManager(s.k8sManager)
	if err := ops.UpgradeImage(ctx, cfg, image); err != nil {
		return fail(err)
	}

	if mode := cfg.JavaProxy.Mode; mode == "" || mode == k8s.JavaProxyModeManaged {
		proxyDeployment, _, _ := k8s.ProxyResourceNames(cluster.EffectiveClusterCode())
		if cfg.JavaProxy.DeploymentName != "" {
			proxyDeployment = cfg.JavaProxy.DeploymentName
		}
		if err := ops.PatchProxyImage(ctx, cfg, proxyDeployment, image); err != nil {
			return fail(err)
		}
	}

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

func (s *Service) GetK8sPodLogs(ctx context.Context, cluster *Cluster, podName string, tailLines int) (string, error) {
	if cluster != nil && cluster.IsK8sAppInstance() {
		return s.getK8sAppInstancePodLogs(ctx, cluster, podName, tailLines)
	}
	cfg, err := s.requireK8sSession(cluster)
	if err != nil {
		return "", err
	}
	ops := k8s.NewSessionManager(s.k8sManager)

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
		c.JSON(http.StatusBadRequest, gin.H{"error_msg": err.Error()})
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
		c.JSON(http.StatusBadRequest, gin.H{"error_msg": err.Error()})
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
		c.JSON(http.StatusBadRequest, gin.H{"error_msg": err.Error()})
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
