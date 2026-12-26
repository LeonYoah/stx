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
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/LeonYoah/stx/internal/apps/audit"
	appconfig "github.com/LeonYoah/stx/internal/apps/config"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/controlplaneurl"
	"github.com/LeonYoah/stx/internal/pkg/environment"
	"github.com/LeonYoah/stx/internal/pkg/httpx"
	"github.com/LeonYoah/stx/internal/pkg/infra"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/LeonYoah/stx/internal/pkg/locale"
)

type K8sAppTemplateRequest struct {
	Environment     *string `json:"environment"`
	Name            string  `json:"name" binding:"required"`
	ClusterCode     string  `json:"cluster_code"`
	Description     string  `json:"description"`
	Version         string  `json:"version"`
	HostID          uint    `json:"host_id" binding:"required"`
	Namespace       string  `json:"namespace" binding:"required"`
	AccessMode      string  `json:"access_mode"`
	ExternalBaseURL string  `json:"external_base_url"`
	STXCallbackURL  string  `json:"stx_callback_url"`

	Image             string   `json:"image" binding:"required"`
	ImagePullPolicy   string   `json:"image_pull_policy"`
	ImagePullStrategy string   `json:"image_pull_strategy"`
	ImagePullSecrets  []string `json:"image_pull_secrets"`
	ServiceAccount    string   `json:"service_account" binding:"required"`

	SeatunnelHome       string `json:"seatunnel_home"`
	CheckpointDirectory string `json:"checkpoint_directory"`
	SecretDirectory     string `json:"secret_directory"`
	CheckpointPVC       string `json:"checkpoint_pvc"`

	MasterMemoryMB        int   `json:"master_memory_mb"`
	MasterCPUCores        int   `json:"master_cpu_cores"`
	MasterPort            int   `json:"master_port"`
	MasterHTTPPort        *int  `json:"master_http_port"`
	EnableHazelcastRestV1 *bool `json:"enable_hazelcast_rest_v1"`
	ExposeMasterNodePort  *bool `json:"expose_master_node_port,omitempty"`

	WorkerCount    int `json:"worker_count"`
	WorkerMemoryMB int `json:"worker_memory_mb"`
	WorkerCPUCores int `json:"worker_cpu_cores"`
	WorkerSlots    int `json:"worker_slots"`

	StartupTimeoutMillis  int64  `json:"startup_timeout_millis"`
	RetentionSeconds      int    `json:"retention_seconds"`
	ActiveDeadlineSeconds *int64 `json:"active_deadline_seconds"`

	ConfigSource          k8s.ApplicationConfigSource     `json:"config_source"`
	ExtraConfigMaps       []k8s.ApplicationConfigMapEntry `json:"extra_configmaps,omitempty"`
	SecretRef             string                          `json:"secret_ref,omitempty"`
	ExtraSecretData       map[string]string               `json:"extra_secret_data,omitempty"`
	ManagedFiles          map[string]string               `json:"managed_files,omitempty"`
	SeatunnelConfigFile   string                          `json:"seatunnel_config_file"`
	Log4jConfigFile       string                          `json:"log4j_config_file"`
	MasterHazelcastConfig string                          `json:"master_hazelcast_config"`
	WorkerHazelcastConfig string                          `json:"worker_hazelcast_config"`
	JVMOptionsFile        string                          `json:"jvm_options_file"`
	MasterJVMOptionsFile  string                          `json:"master_jvm_options_file"`
	WorkerJVMOptionsFile  string                          `json:"worker_jvm_options_file"`

	MasterLabels       map[string]string           `json:"master_labels"`
	WorkerLabels       map[string]string           `json:"worker_labels"`
	MasterAnnotations  map[string]string           `json:"master_annotations"`
	WorkerAnnotations  map[string]string           `json:"worker_annotations"`
	MasterNodeSelector map[string]string           `json:"master_node_selector"`
	WorkerNodeSelector map[string]string           `json:"worker_node_selector"`
	MasterTolerations  []k8s.ApplicationToleration `json:"master_tolerations"`
	WorkerTolerations  []k8s.ApplicationToleration `json:"worker_tolerations"`

	Env     []k8s.ApplicationEnvVar  `json:"env"`
	EnvFrom []k8s.ApplicationEnvFrom `json:"env_from"`

	EnableEventChannel bool `json:"enable_event_channel"`

	JavaProxyMode           string `json:"java_proxy_mode"`
	JavaProxyReuseClusterID uint   `json:"java_proxy_reuse_cluster_id"`
	JavaProxyJVMOpts        string `json:"java_proxy_jvm_opts"`
	JavaProxyExternalURL    string `json:"java_proxy_external_url"`
	JavaProxyPort           int    `json:"java_proxy_port"`
	JavaProxyNodePort       int    `json:"java_proxy_node_port"`

	EphemeralRetentionHours int `json:"ephemeral_retention_hours"`
}

type K8sAppPrecheckRequest struct {
	HostID               uint                            `json:"host_id" binding:"required"`
	Name                 string                          `json:"name"`
	Namespace            string                          `json:"namespace"`
	Image                string                          `json:"image"`
	ImagePullStrategy    string                          `json:"image_pull_strategy"`
	ImagePullSecrets     []string                        `json:"image_pull_secrets"`
	ServiceAccount       string                          `json:"service_account"`
	CheckpointPVC        string                          `json:"checkpoint_pvc"`
	ConfigSource         k8s.ApplicationConfigSource     `json:"config_source"`
	ExtraConfigMaps      []k8s.ApplicationConfigMapEntry `json:"extra_configmaps,omitempty"`
	SecretRef            string                          `json:"secret_ref,omitempty"`
	ExposeMasterNodePort *bool                           `json:"expose_master_node_port,omitempty"`
	TemplateClusterID    uint                            `json:"template_cluster_id,omitempty"`
}

type K8sAppTemplateResult struct {
	Cluster             *Cluster        `json:"cluster"`
	ProxyStatus         *K8sProxyStatus `json:"proxy_status,omitempty"`
	Warnings            []string        `json:"warnings,omitempty"`
	EventChannelWarning string          `json:"event_channel_warning,omitempty"`
}

type K8sAppInstanceMeta struct {
	ApplicationID           string `json:"application_id"`
	Namespace               string `json:"namespace"`
	HostID                  uint   `json:"host_id"`
	AccessMode              string `json:"access_mode"`
	MasterHTTPPort          int    `json:"master_http_port,omitempty"`
	MasterPodName           string `json:"master_pod_name,omitempty"`
	MasterPodIP             string `json:"master_pod_ip,omitempty"`
	JobMode                 string `json:"job_mode,omitempty"`
	TemplateID              uint   `json:"template_id"`
	SyncJobInstanceID       uint   `json:"sync_job_instance_id"`
	FinishedAt              string `json:"finished_at,omitempty"`
	EphemeralRetentionHours int    `json:"ephemeral_retention_hours,omitempty"`
	WorkerCount             int    `json:"worker_count,omitempty"`
}

func (c *Cluster) K8sApplicationInstanceInfo() *K8sAppInstanceMeta {
	if c == nil || !c.IsK8sAppInstance() {
		return nil
	}
	raw, ok := c.Config["kubernetes_application_instance"]
	if !ok {
		return nil
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var out K8sAppInstanceMeta
	if err := json.Unmarshal(data, &out); err != nil {
		return nil
	}
	return &out
}

func validateAppEventCallbackURL(enableEventChannel bool, rawCallbackURL string) error {
	if enableEventChannel && strings.TrimSpace(rawCallbackURL) != "" && controlplaneurl.IsLoopbackURL(rawCallbackURL) {
		return ErrEventCallbackLoopback
	}
	return nil
}

func resolveAppTemplateVersion(reqVersion, image, fallback string) string {
	if v := strings.TrimSpace(reqVersion); v != "" {
		return v
	}
	if tag := imageTagVersion(strings.TrimSpace(image)); tag != "" && semverLikeTag(tag) {
		return tag
	}
	return strings.TrimSpace(fallback)
}

func preserveAppExtraSecretData(prev, next map[string]string, secretRef string) map[string]string {
	if strings.TrimSpace(secretRef) != "" {
		return nil
	}
	if next == nil {
		if len(prev) == 0 {
			return nil
		}
		out := make(map[string]string, len(prev))
		for k, v := range prev {
			out[k] = v
		}
		return out
	}
	out := make(map[string]string, len(next))
	for k, v := range next {
		if (v == "" || v == "******") && prev != nil {
			if oldVal, ok := prev[k]; ok {
				out[k] = oldVal
				continue
			}
		}
		out[k] = v
	}
	return out
}

func copyBoolPtr(v *bool) *bool {
	if v == nil {
		return nil
	}
	val := *v
	return &val
}

func applyManagedHazelcastRestV1(files map[string]string, cfg *k8s.ApplicationTemplateConfig, prevEnabled bool) (map[string]string, bool, error) {
	if cfg == nil || cfg.ConfigSource.Mode != k8s.ConfigSourceSTXManaged {
		return files, false, nil
	}
	enabled := cfg.EffectiveEnableHazelcastRestV1("")
	if !enabled && !prevEnabled {
		return files, false, nil
	}
	out := make(map[string]string, len(files)+1)
	for k, v := range files {
		out[k] = v
	}
	if enabled {
		baseHz := out["hazelcast-master.yaml"]
		if strings.TrimSpace(baseHz) == "" {
			baseHz = k8s.DefaultApplicationHazelcastMasterYAML(cfg.MasterPort)
		}
		patched, err := k8s.PatchHazelcastMasterRestV1(baseHz, true)
		if err != nil {
			return nil, false, err
		}
		out["hazelcast-master.yaml"] = patched
		if strings.TrimSpace(cfg.MasterHazelcastConfig) == "" {
			cfg.MasterHazelcastConfig = "hazelcast-master.yaml"
		}
		return out, true, nil
	}
	if existingHz, ok := out["hazelcast-master.yaml"]; ok && strings.TrimSpace(existingHz) != "" {
		patched, err := k8s.PatchHazelcastMasterRestV1(existingHz, false)
		if err != nil {
			return nil, false, err
		}
		out["hazelcast-master.yaml"] = patched
		return out, true, nil
	}
	return out, false, nil
}

func appTemplateConfigFromRequest(req *K8sAppTemplateRequest, fallbackVersion string, prevExtraSecrets map[string]string) (*k8s.ApplicationTemplateConfig, error) {
	pullStrategy := k8s.NormalizeImagePullStrategy(req.ImagePullStrategy)
	var pullSecrets []string
	if pullStrategy != k8s.ImagePullStrategyClusterGlobal {
		for _, s := range req.ImagePullSecrets {
			if trimmed := strings.TrimSpace(s); trimmed != "" {
				pullSecrets = append(pullSecrets, trimmed)
			}
		}
	}
	image := strings.TrimSpace(req.Image)
	version := resolveAppTemplateVersion(req.Version, image, fallbackVersion)
	secretRef := strings.TrimSpace(req.SecretRef)
	extraSecrets := preserveAppExtraSecretData(prevExtraSecrets, req.ExtraSecretData, secretRef)
	for key, value := range extraSecrets {
		if value == "******" && (prevExtraSecrets == nil || strings.TrimSpace(prevExtraSecrets[key]) == "") {
			return nil, fmt.Errorf("%w: kubernetes_application.extra_secret_data.%s", audit.ErrMaskedSecretCannotBeRestored, key)
		}
	}
	cfg := &k8s.ApplicationTemplateConfig{
		HostID:                  req.HostID,
		Namespace:               strings.TrimSpace(req.Namespace),
		AccessMode:              k8s.AccessMode(strings.TrimSpace(req.AccessMode)),
		ExternalBaseURL:         strings.TrimSpace(req.ExternalBaseURL),
		STXCallbackURL:          strings.TrimSpace(req.STXCallbackURL),
		Version:                 version,
		Image:                   image,
		ImagePullPolicy:         strings.TrimSpace(req.ImagePullPolicy),
		ImagePullStrategy:       pullStrategy,
		ImagePullSecrets:        pullSecrets,
		ServiceAccount:          strings.TrimSpace(req.ServiceAccount),
		SeatunnelHome:           strings.TrimSpace(req.SeatunnelHome),
		CheckpointDirectory:     strings.TrimSpace(req.CheckpointDirectory),
		SecretDirectory:         strings.TrimSpace(req.SecretDirectory),
		CheckpointPVC:           strings.TrimSpace(req.CheckpointPVC),
		MasterMemoryMB:          req.MasterMemoryMB,
		MasterCPUCores:          req.MasterCPUCores,
		MasterPort:              req.MasterPort,
		MasterHTTPPort:          req.MasterHTTPPort,
		EnableHazelcastRestV1:   copyBoolPtr(req.EnableHazelcastRestV1),
		ExposeMasterNodePort:    copyBoolPtr(req.ExposeMasterNodePort),
		WorkerCount:             req.WorkerCount,
		WorkerMemoryMB:          req.WorkerMemoryMB,
		WorkerCPUCores:          req.WorkerCPUCores,
		WorkerSlots:             req.WorkerSlots,
		StartupTimeoutMillis:    req.StartupTimeoutMillis,
		RetentionSeconds:        req.RetentionSeconds,
		ActiveDeadlineSeconds:   req.ActiveDeadlineSeconds,
		ConfigSource:            req.ConfigSource,
		ExtraConfigMaps:         req.ExtraConfigMaps,
		SecretRef:               secretRef,
		ExtraSecretData:         extraSecrets,
		SeatunnelConfigFile:     strings.TrimSpace(req.SeatunnelConfigFile),
		Log4jConfigFile:         strings.TrimSpace(req.Log4jConfigFile),
		MasterHazelcastConfig:   strings.TrimSpace(req.MasterHazelcastConfig),
		WorkerHazelcastConfig:   strings.TrimSpace(req.WorkerHazelcastConfig),
		JVMOptionsFile:          strings.TrimSpace(req.JVMOptionsFile),
		MasterJVMOptionsFile:    strings.TrimSpace(req.MasterJVMOptionsFile),
		WorkerJVMOptionsFile:    strings.TrimSpace(req.WorkerJVMOptionsFile),
		MasterLabels:            req.MasterLabels,
		WorkerLabels:            req.WorkerLabels,
		MasterAnnotations:       req.MasterAnnotations,
		WorkerAnnotations:       req.WorkerAnnotations,
		MasterNodeSelector:      req.MasterNodeSelector,
		WorkerNodeSelector:      req.WorkerNodeSelector,
		MasterTolerations:       req.MasterTolerations,
		WorkerTolerations:       req.WorkerTolerations,
		Env:                     req.Env,
		EnvFrom:                 req.EnvFrom,
		EphemeralRetentionHours: req.EphemeralRetentionHours,
		JavaProxy: k8s.JavaProxyConfig{
			Mode:           k8s.JavaProxyMode(strings.TrimSpace(req.JavaProxyMode)),
			ReuseClusterID: req.JavaProxyReuseClusterID,
			JVMOpts:        strings.TrimSpace(req.JavaProxyJVMOpts),
			ExternalURL:    strings.TrimSpace(req.JavaProxyExternalURL),
			Port:           req.JavaProxyPort,
			NodePort:       req.JavaProxyNodePort,
		},
	}
	cfg.ApplyDefaults()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func structToJSONMap(v interface{}) (map[string]interface{}, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var out map[string]interface{}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func companionProxySpecChanged(prev, next *k8s.ApplicationTemplateConfig) bool {
	if prev == nil || next == nil {
		return true
	}
	return prev.HostID != next.HostID ||
		prev.Namespace != next.Namespace ||
		prev.AccessMode != next.AccessMode ||
		prev.ExternalBaseURL != next.ExternalBaseURL ||
		prev.Image != next.Image ||
		prev.ImagePullPolicy != next.ImagePullPolicy ||
		prev.ImagePullStrategy != next.ImagePullStrategy ||
		prev.ServiceAccount != next.ServiceAccount ||
		prev.JavaProxy != next.JavaProxy ||
		!slices.Equal(prev.ImagePullSecrets, next.ImagePullSecrets)
}

func (s *Service) verifyK8sAppTemplateServiceAccount(ctx context.Context, appMgr *k8s.ApplicationManager, cfg *k8s.ApplicationTemplateConfig) ([]string, error) {
	warnings := make([]string, 0)
	saExists, saForbidden, saErr := appMgr.VerifyServiceAccountExists(ctx, cfg.HostID, cfg.Namespace, cfg.ServiceAccount)
	if saErr != nil {
		return nil, fmt.Errorf("cluster: verify application service_account failed: %w", saErr)
	}
	if saForbidden {
		warnings = append(warnings, locale.Pick(ctx,
			fmt.Sprintf("当前凭据无权读取 ServiceAccount %q，已跳过存在性校验", cfg.ServiceAccount),
			fmt.Sprintf("no permission to verify ServiceAccount %q; skipped existence check", cfg.ServiceAccount)))
		return warnings, nil
	}
	if !saExists {
		return nil, errors.New(locale.Pick(ctx,
			fmt.Sprintf("目标命名空间 %s 下未找到 Application 引擎运行账号 ServiceAccount %q，请先应用引擎 RBAC 模板", cfg.Namespace, cfg.ServiceAccount),
			fmt.Sprintf("Application engine ServiceAccount %q not found in namespace %s; apply the engine RBAC template first", cfg.ServiceAccount, cfg.Namespace)))
	}
	return warnings, nil
}

func (s *Service) CreateK8sApplicationTemplate(ctx context.Context, req *K8sAppTemplateRequest) (*K8sAppTemplateResult, error) {
	rawEnv := ""
	if req.Environment != nil {
		rawEnv = *req.Environment
	}
	env, envErr := environment.ParseResource(rawEnv)
	if envErr != nil {
		return nil, envErr
	}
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

	if err := validateAppEventCallbackURL(req.EnableEventChannel, req.STXCallbackURL); err != nil {
		return nil, err
	}
	cfg, err := appTemplateConfigFromRequest(req, "", nil)
	if err != nil {
		return nil, localizeMaskedSecretRestoreError(ctx, err)
	}
	code := strings.TrimSpace(req.ClusterCode)
	if code == "" {
		code = SanitizeClusterCode(req.Name, 0)
	}
	if cfg.ConfigSource.Mode == k8s.ConfigSourceSTXManaged {
		cfg.ConfigSource.ConfigMapName = k8s.ManagedAppConfigMapName(code)
		if len(req.ManagedFiles) > 0 {
			cfg.ConfigSource.Files = sortedMapKeys(req.ManagedFiles)
		}
	}

	appMgr := k8s.NewApplicationManager(s.k8sManager)
	warnings, err := s.verifyK8sAppTemplateServiceAccount(ctx, appMgr, cfg)
	if err != nil {
		return nil, err
	}

	if cfg.ConfigSource.Mode == k8s.ConfigSourceExternalRef {
		cmFiles, cmErr := appMgr.ReadConfigMapByName(ctx, cfg.HostID, cfg.Namespace, cfg.ConfigSource.ConfigMapName)
		if cmErr != nil {
			if apierrors.IsForbidden(cmErr) {
				warnings = append(warnings, locale.Pick(ctx,
					fmt.Sprintf("无权预检外部 ConfigMap %q，将在作业提交时校验", cfg.ConfigSource.ConfigMapName),
					fmt.Sprintf("no permission to verify ConfigMap %q; will validate on submit", cfg.ConfigSource.ConfigMapName)))
			} else {
				return nil, fmt.Errorf("cluster: external configmap %q unavailable: %w", cfg.ConfigSource.ConfigMapName, cmErr)
			}
		} else if len(cfg.ConfigSource.Files) == 0 && len(cfg.ConfigSource.MountPaths) == 0 && len(cmFiles) > 0 {
			cfg.ConfigSource.Files = sortedMapKeys(cmFiles)
		}
	}

	cluster := &Cluster{
		Name:           strings.TrimSpace(req.Name),
		Environment:    env,
		ClusterCode:    code,
		Description:    strings.TrimSpace(req.Description),
		Version:        cfg.Version,
		DeploymentMode: DeploymentModeSeparated,
		Status:         ClusterStatusRunning,
		InfraType:      string(infra.TypeK8sAppTemplate),
		K8sHostID:      &req.HostID,
		Config:         ClusterConfig{},
	}
	if err := s.repo.Create(ctx, cluster); err != nil {
		return nil, err
	}

	proxySpec := cfg.CompanionProxySpec()
	if err := s.ensureK8sRegistryCredentialForSpec(ctx, proxySpec, cluster); err != nil {
		_ = s.repo.Delete(ctx, cluster.ID)
		return nil, err
	}
	cfg.ImagePullSecrets = append([]string(nil), proxySpec.ImagePullSecrets...)

	if cfg.ConfigSource.Mode == k8s.ConfigSourceSTXManaged {
		files := make(map[string]string, len(req.ManagedFiles))
		for k, v := range req.ManagedFiles {
			files[k] = v
		}
		var hzErr error
		files, _, hzErr = applyManagedHazelcastRestV1(files, cfg, false)
		if hzErr != nil {
			_ = s.repo.Delete(ctx, cluster.ID)
			return nil, fmt.Errorf("cluster: enable hazelcast rest v1 failed: %w", hzErr)
		}
		if err := appMgr.EnsureManagedAppConfigMap(ctx, cfg.HostID, cfg.Namespace, cfg.ConfigSource.ConfigMapName, cluster.EffectiveClusterCode(), cluster.ID, files); err != nil {
			_ = s.repo.Delete(ctx, cluster.ID)
			return nil, fmt.Errorf("cluster: create managed app configmap failed: %w", err)
		}
		cfg.ConfigSource.Files = sortedMapKeys(files)
	}

	appMap, err := applicationConfigJSONForStorage(ctx, cfg)
	if err != nil {
		return nil, err
	}
	cluster.Config["kubernetes_application"] = appMap
	if err := s.repo.Update(ctx, cluster); err != nil {
		return nil, err
	}

	var eventChannelErr error
	if req.EnableEventChannel && s.k8sEventChannelEnabler != nil {
		eventChannelErr = s.k8sEventChannelEnabler.EnableEventChannelForK8sDeploy(ctx, cluster.ID, cluster.Version, cfg.STXCallbackURL)
		if fresh, getErr := s.repo.GetByID(ctx, cluster.ID, false); getErr == nil && fresh != nil {
			cluster = fresh
		}
	}

	proxyStatus := s.EnsureK8sJavaProxy(ctx, cluster)
	res := &K8sAppTemplateResult{
		Cluster:     cluster,
		ProxyStatus: proxyStatus,
		Warnings:    warnings,
	}
	if eventChannelErr != nil {
		res.EventChannelWarning = eventChannelErr.Error()
		res.Warnings = append(res.Warnings, eventChannelErr.Error())
	}
	return res, nil
}

func (s *Service) UpdateK8sApplicationTemplate(ctx context.Context, id uint, req *K8sAppTemplateRequest) (*K8sAppTemplateResult, error) {
	if s.k8sManager == nil {
		return nil, errors.New("cluster: k8s dependencies not configured")
	}
	existing, err := s.repo.GetByID(ctx, id, false)
	if err != nil {
		return nil, err
	}
	if !existing.IsK8sAppTemplate() {
		return nil, errors.New("cluster: target cluster is not a kubernetes application template")
	}
	if err := validateAppEventCallbackURL(req.EnableEventChannel, req.STXCallbackURL); err != nil {
		return nil, err
	}
	if req.Environment != nil {
		existing.Environment, err = environment.ParseRequired(*req.Environment)
		if err != nil {
			return nil, err
		}
	} else if strings.TrimSpace(existing.Environment) == "" {
		existing.Environment = environment.Default
	}
	if req.Name != "" && req.Name != existing.Name {
		if dup, dupErr := s.repo.GetByName(ctx, req.Name); dupErr == nil && dup != nil && dup.ID != existing.ID {
			return nil, ErrClusterNameDuplicate
		}
		existing.Name = strings.TrimSpace(req.Name)
	}
	if req.Description != "" {
		existing.Description = strings.TrimSpace(req.Description)
	}

	prevCfg := existing.K8sApplicationConfig()
	var prevExtraSecrets map[string]string
	prevRestV1 := false
	if prevCfg != nil {
		prevExtraSecrets = prevCfg.ExtraSecretData
		prevRestV1 = prevCfg.EffectiveEnableHazelcastRestV1("")
	}
	cfg, err := appTemplateConfigFromRequest(req, existing.Version, prevExtraSecrets)
	if err != nil {
		return nil, localizeMaskedSecretRestoreError(ctx, err)
	}
	if cfg.ConfigSource.Mode == k8s.ConfigSourceSTXManaged {
		cfg.ConfigSource.ConfigMapName = k8s.ManagedAppConfigMapName(existing.EffectiveClusterCode())
	}

	appMgr := k8s.NewApplicationManager(s.k8sManager)
	warnings, err := s.verifyK8sAppTemplateServiceAccount(ctx, appMgr, cfg)
	if err != nil {
		return nil, err
	}

	if cfg.ConfigSource.Mode == k8s.ConfigSourceExternalRef {
		cmFiles, cmErr := appMgr.ReadConfigMapByName(ctx, cfg.HostID, cfg.Namespace, cfg.ConfigSource.ConfigMapName)
		if cmErr != nil {
			if apierrors.IsForbidden(cmErr) {
				warnings = append(warnings, locale.Pick(ctx,
					fmt.Sprintf("无权预检外部 ConfigMap %q，将在作业提交时校验", cfg.ConfigSource.ConfigMapName),
					fmt.Sprintf("no permission to verify ConfigMap %q; will validate on submit", cfg.ConfigSource.ConfigMapName)))
			} else {
				return nil, fmt.Errorf("cluster: external configmap %q unavailable: %w", cfg.ConfigSource.ConfigMapName, cmErr)
			}
		} else if len(cfg.ConfigSource.Files) == 0 && len(cfg.ConfigSource.MountPaths) == 0 && len(cmFiles) > 0 {
			cfg.ConfigSource.Files = sortedMapKeys(cmFiles)
		}
	}

	if cfg.ConfigSource.Mode == k8s.ConfigSourceSTXManaged {
		if req.ManagedFiles != nil {
			files, _, hzErr := applyManagedHazelcastRestV1(req.ManagedFiles, cfg, prevRestV1)
			if hzErr != nil {
				return nil, fmt.Errorf("cluster: update hazelcast rest v1 failed: %w", hzErr)
			}
			if err := appMgr.EnsureManagedAppConfigMap(ctx, cfg.HostID, cfg.Namespace, cfg.ConfigSource.ConfigMapName, existing.EffectiveClusterCode(), existing.ID, files); err != nil {
				return nil, fmt.Errorf("cluster: update managed app configmap failed: %w", err)
			}
			cfg.ConfigSource.Files = sortedMapKeys(files)
		} else if cfg.EffectiveEnableHazelcastRestV1("") || prevRestV1 {
			files, readErr := appMgr.ReadConfigMapByName(ctx, cfg.HostID, cfg.Namespace, cfg.ConfigSource.ConfigMapName)
			if readErr != nil {
				if !apierrors.IsNotFound(readErr) {
					return nil, fmt.Errorf("cluster: read managed app configmap failed: %w", readErr)
				}
				files = map[string]string{}
			}
			patchedFiles, changed, hzErr := applyManagedHazelcastRestV1(files, cfg, prevRestV1)
			if hzErr != nil {
				return nil, fmt.Errorf("cluster: update hazelcast rest v1 failed: %w", hzErr)
			}
			if changed {
				if err := appMgr.EnsureManagedAppConfigMap(ctx, cfg.HostID, cfg.Namespace, cfg.ConfigSource.ConfigMapName, existing.EffectiveClusterCode(), existing.ID, patchedFiles); err != nil {
					return nil, fmt.Errorf("cluster: update managed app configmap failed: %w", err)
				}
				cfg.ConfigSource.Files = sortedMapKeys(patchedFiles)
			} else if prevCfg != nil && len(cfg.ConfigSource.Files) == 0 {
				cfg.ConfigSource.Files = prevCfg.ConfigSource.Files
			}
		} else if prevCfg != nil && len(cfg.ConfigSource.Files) == 0 {
			cfg.ConfigSource.Files = prevCfg.ConfigSource.Files
		}
	}

	proxySpec := cfg.CompanionProxySpec()
	if err := s.ensureK8sRegistryCredentialForSpec(ctx, proxySpec, existing); err != nil {
		return nil, err
	}
	cfg.ImagePullSecrets = append([]string(nil), proxySpec.ImagePullSecrets...)
	if cfg.Version != "" {
		existing.Version = cfg.Version
	}
	existing.K8sHostID = &cfg.HostID

	appMap, err := applicationConfigJSONForStorage(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if existing.Config == nil {
		existing.Config = ClusterConfig{}
	}
	existing.Config["kubernetes_application"] = appMap
	delete(existing.Config, "kubernetes")
	if err := s.repo.Update(ctx, existing); err != nil {
		return nil, err
	}

	var eventChannelErr error
	if req.EnableEventChannel && s.k8sEventChannelEnabler != nil {
		eventChannelErr = s.k8sEventChannelEnabler.EnableEventChannelForK8sDeploy(ctx, existing.ID, existing.Version, cfg.STXCallbackURL)
		if fresh, getErr := s.repo.GetByID(ctx, existing.ID, false); getErr == nil && fresh != nil {
			existing = fresh
		}
	}

	var proxyStatus *K8sProxyStatus
	if companionProxySpecChanged(prevCfg, cfg) {
		proxyStatus = s.EnsureK8sJavaProxy(ctx, existing)
	}
	res := &K8sAppTemplateResult{
		Cluster:     existing,
		ProxyStatus: proxyStatus,
		Warnings:    warnings,
	}
	if eventChannelErr != nil {
		res.EventChannelWarning = eventChannelErr.Error()
		res.Warnings = append(res.Warnings, eventChannelErr.Error())
	}
	return res, nil
}

func (s *Service) K8sApplicationPrecheck(ctx context.Context, req *K8sAppPrecheckRequest) (*K8sPrecheckResult, error) {
	if s.k8sManager == nil {
		return nil, errors.New("cluster: k8s dependencies not configured")
	}
	ns := strings.TrimSpace(req.Namespace)
	if ns == "" {
		ns = "default"
	}
	result := &K8sPrecheckResult{Passed: true, Items: []*K8sPrecheckItem{}}
	add := func(name, level string, passed bool, msg string) {
		result.Items = append(result.Items, &K8sPrecheckItem{Name: name, Level: level, Passed: passed, Message: msg})
		if !passed && level == "error" {
			result.Passed = false
		}
		if !passed {
			logger.WarnF(ctx, "k8s application precheck issue: host_id=%d namespace=%s check=%s level=%s message=%s", req.HostID, ns, name, level, msg)
		}
	}

	if trimmedName := strings.TrimSpace(req.Name); trimmedName != "" {
		if dup, err := s.repo.GetByName(ctx, trimmedName); err == nil && dup != nil && (req.TemplateClusterID == 0 || dup.ID != req.TemplateClusterID) {
			add("cluster_name", "error", false, locale.Pick(ctx, "模板名称已存在，请更换名称", "template name already exists"))
		} else {
			add("cluster_name", "info", true, locale.Pick(ctx, "模板名称可用", "template name is available"))
		}
	}

	clientset, err := s.k8sManager.Clientset(ctx, req.HostID)
	if err != nil {
		if isK8sHostNotFoundError(err) {
			logger.WarnF(ctx, "k8s application precheck host missing: host_id=%d namespace=%s check=host_not_found err=%v", req.HostID, ns, err)
			add("host_not_found", "error", false, locale.Pick(ctx, "目标 K8s 主机不存在或已被删除，请刷新后重新选择", "Target Kubernetes host does not exist or was deleted; refresh and re-select a host"))
			return result, nil
		}
		logger.WarnF(ctx, "k8s application precheck connectivity failed: host_id=%d namespace=%s check=api_connectivity err=%v", req.HostID, ns, err)
		add("api_connectivity", "error", false, fmt.Sprintf(locale.Pick(ctx, "Kubernetes API 不可达: %v", "Kubernetes API unreachable: %v"), err))
		return result, nil
	}
	cpNS, cpSA := s.k8sManager.WhoAmIServiceAccountRef(ctx, req.HostID)
	result.ControlPlaneNS = cpNS
	result.ControlPlaneSA = cpSA
	if _, err := clientset.CoreV1().ConfigMaps(ns).List(ctx, metav1.ListOptions{Limit: 1}); err != nil {
		logger.WarnF(ctx, "k8s application precheck namespace inaccessible: host_id=%d namespace=%s check=api_connectivity err=%v", req.HostID, ns, err)
		add("api_connectivity", "error", false, fmt.Sprintf(locale.Pick(ctx, "无法访问命名空间 %q: %v", "cannot access namespace %q: %v"), ns, err))
		return result, nil
	}
	add("api_connectivity", "info", true, fmt.Sprintf(locale.Pick(ctx, "API 可达，目标命名空间 %q 可访问", "API reachable; namespace %q accessible"), ns))

	exposeMasterNodePort := false
	if req.ExposeMasterNodePort != nil {
		exposeMasterNodePort = *req.ExposeMasterNodePort
	} else if req.TemplateClusterID > 0 && s.repo != nil {
		if tpl, tplErr := s.repo.GetByID(ctx, req.TemplateClusterID, false); tplErr == nil && tpl != nil && tpl.IsK8sAppTemplate() {
			if tplCfg := tpl.K8sApplicationConfig(); tplCfg != nil && tplCfg.AccessMode == k8s.AccessModeExternal && k8s.EffectiveExposeMasterNodePort(tplCfg) {
				exposeMasterNodePort = true
			}
		}
	}

	var rbacItems []k8s.RBACCheckItem
	if items, rbacErr := s.k8sManager.PrecheckRBAC(ctx, req.HostID, ns); rbacErr == nil {
		rbacItems = items
		missing := k8s.MissingApplicationSubmitRules(rbacItems)
		if len(missing) == 0 {
			if k8s.CanDeleteApplications(rbacItems) {
				add("rbac_app_submit", "info", true, locale.Pick(ctx,
					"主机控制面凭据具备提交与取消 Kubernetes Application 作业的全部权限",
					"Host control-plane credential has full permissions to submit and cancel Kubernetes Application jobs"))
			} else {
				add("rbac_app_submit", "info", true, locale.Pick(ctx,
					"主机控制面凭据具备零删除权限提交 Application 作业（取消作业时自动挂起终止，完成后由 K8s TTL 回收）",
					"Host control-plane credential can submit Application jobs with zero-delete RBAC (cancel suspends the Job; K8s TTL handles cleanup)"))
			}
		} else {
			missingText := strings.Join(missing, "、")
			missingTextEN := strings.Join(missing, ", ")
			add("rbac_app_submit", "warning", false, locale.Pick(ctx,
				fmt.Sprintf("STX 控制面凭据（非下方引擎 SA）缺少 Application 提交权限：%s。请按下方控制面修复指引更新权限后重新预检", missingText),
				fmt.Sprintf("STX control-plane credential (not the engine SA below) lacks Application submit permissions: %s. Update permissions using the control-plane remediation below and re-run precheck", missingTextEN)))
		}
		if exposeMasterNodePort {
			if k8s.CanDeleteServices(rbacItems) {
				add("rbac_rest_nodeport_cleanup", "info", true, locale.Pick(ctx,
					fmt.Sprintf("STX 控制面凭据在命名空间 %s 具备 services (delete) 权限，可在作业进入终态时自动回收临时 <appID>-rest NodePort Service", ns),
					fmt.Sprintf("STX control-plane credential has services (delete) permission in namespace %s to reclaim temporary <appID>-rest NodePort Services when jobs finish", ns)))
			} else {
				add("rbac_rest_nodeport_cleanup", "error", false, locale.Pick(ctx,
					fmt.Sprintf("已开启「临时暴露 Master NodePort」，但 STX 控制面凭据在命名空间 %s 缺少 services (delete) 权限，作业结束后临时 <appID>-rest NodePort Service 将无法自动回收并持续泄漏端口；请按下方控制面修复指引更新权限后重新预检", ns),
					fmt.Sprintf("Temporary Master NodePort exposure is enabled, but the STX control-plane credential lacks services (delete) permission in namespace %s, which will leak <appID>-rest NodePort Services after jobs finish; update permissions using the control-plane remediation below and re-run precheck", ns)))
			}
		}
	} else if exposeMasterNodePort {
		add("rbac_rest_nodeport_cleanup", "warning", true, locale.Pick(ctx,
			fmt.Sprintf("无法校验命名空间 %s 的 services (delete) 权限（%v）；开启临时暴露 Master NodePort 时请确认最小 RBAC Role 已授予 services delete 权限以回收 <appID>-rest Service", ns, rbacErr),
			fmt.Sprintf("Could not verify services (delete) permission in namespace %s (%v); ensure the minimal RBAC Role grants services delete when temporary Master NodePort exposure is enabled", ns, rbacErr)))
	}

	sa := strings.TrimSpace(req.ServiceAccount)
	if sa == "" {
		add("service_account", "error", false, locale.Pick(ctx, "Application 模式必须填写 Master 引擎运行账号 ServiceAccount", "ServiceAccount is required for Kubernetes Application mode"))
	} else {
		appMgr := k8s.NewApplicationManager(s.k8sManager)
		exists, forbidden, saErr := appMgr.VerifyServiceAccountExists(ctx, req.HostID, ns, sa)
		saCheckable := false
		switch {
		case saErr != nil:
			add("service_account", "error", false, fmt.Sprintf(locale.Pick(ctx, "检查 ServiceAccount 失败: %v", "failed to verify ServiceAccount: %v"), saErr))
		case forbidden:
			add("service_account", "warning", true, fmt.Sprintf(locale.Pick(ctx, "无权读取 ServiceAccount %q，请确认已在命名空间 %s 中创建", "no permission to inspect ServiceAccount %q; ensure it exists in namespace %s"), sa, ns))
			saCheckable = true
		case !exists:
			add("service_account", "error", false, locale.Pick(ctx,
				fmt.Sprintf("命名空间 %s 中未找到 ServiceAccount %q，请先应用下方的引擎账号 RBAC YAML", ns, sa),
				fmt.Sprintf("ServiceAccount %q not found in namespace %s; apply the engine RBAC YAML below first", sa, ns)))
		default:
			add("service_account", "info", true, fmt.Sprintf(locale.Pick(ctx, "已检测到 ServiceAccount %q", "verified ServiceAccount %q exists"), sa))
			saCheckable = true
		}

		if saCheckable {
			rbacRes, verifyErr := s.k8sManager.VerifyApplicationEngineServiceAccountRBAC(ctx, req.HostID, ns, sa)
			if verifyErr != nil {
				add("service_account_rbac", "warning", true, fmt.Sprintf(locale.Pick(ctx,
					"校验引擎 ServiceAccount %q RBAC 权限时发生异常（%v），请确认已授予 pods(get/list/watch/create/delete) 与 batch/jobs(get)",
					"failed to verify RBAC for engine ServiceAccount %q (%v); ensure pods(get/list/watch/create/delete) and batch/jobs(get) are granted"), sa, verifyErr))
			} else if rbacRes != nil {
				switch rbacRes.Status {
				case k8s.EngineSARBACAllowed:
					add("service_account_rbac", "info", true, fmt.Sprintf(locale.Pick(ctx,
						"已验证引擎 ServiceAccount %q 具备动态管理 Worker Pod 所需权限（pods: get/list/watch/create/delete, batch/jobs: get）",
						"verified engine ServiceAccount %q has required RBAC permissions (pods: get/list/watch/create/delete, batch/jobs: get)"), sa))
				case k8s.EngineSARBACDenied:
					missingZH := strings.Join(rbacRes.MissingRules, "、")
					missingEN := strings.Join(rbacRes.MissingRules, ", ")
					if rbacRes.IsControlPlaneSelf {
						add("service_account_rbac", "error", false, locale.Pick(ctx,
							fmt.Sprintf("引擎 ServiceAccount %q 为控制面账号且缺少必要权限：%s；请勿复用控制面账号，改用独立的 seatunnel-application 引擎账号并应用引擎 RBAC YAML", sa, missingZH),
							fmt.Sprintf("engine ServiceAccount %q is the control-plane account and lacks required permissions: %s; do not reuse the control-plane SA, apply the dedicated seatunnel-application engine RBAC YAML instead", sa, missingEN)))
					} else {
						add("service_account_rbac", "error", false, locale.Pick(ctx,
							fmt.Sprintf("引擎 ServiceAccount %q 缺少运行时必要权限：%s；Master Pod 将无法创建 Worker Pod，请应用引擎账号 RBAC YAML", sa, missingZH),
							fmt.Sprintf("engine ServiceAccount %q lacks required runtime permissions: %s; Master Pods cannot create Worker Pods until the engine RBAC YAML is applied", sa, missingEN)))
					}
				default:
					add("service_account_rbac", "warning", true, locale.Pick(ctx,
						fmt.Sprintf("当前凭据无权校验目标 ServiceAccount %q 的 RBAC 绑定（需 SubjectAccessReview 或读取 RoleBinding 权限），请确认已在命名空间 %s 应用引擎账号 RBAC YAML（pods: get/list/watch/create/delete, batch/jobs: get）", sa, ns),
						fmt.Sprintf("current credential cannot verify RBAC bindings for ServiceAccount %q (requires SubjectAccessReview or RoleBinding read permission); ensure the engine RBAC YAML (pods: get/list/watch/create/delete, batch/jobs: get) is applied in namespace %s", sa, ns)))
				}
			}
		}
	}

	if req.ConfigSource.Mode == k8s.ConfigSourceExternalRef {
		cmName := strings.TrimSpace(req.ConfigSource.ConfigMapName)
		if cmName == "" {
			add("config_source", "error", false, locale.Pick(ctx, "请选择或填写外部 ConfigMap 名称", "external ConfigMap name is required"))
		} else if _, err := clientset.CoreV1().ConfigMaps(ns).Get(ctx, cmName, metav1.GetOptions{}); err != nil {
			if apierrors.IsForbidden(err) {
				add("config_source", "warning", true, fmt.Sprintf(locale.Pick(ctx, "无权验证外部 ConfigMap %q", "no permission to verify ConfigMap %q"), cmName))
			} else {
				add("config_source", "error", false, fmt.Sprintf(locale.Pick(ctx, "外部 ConfigMap %q 不存在或不可读: %v", "external ConfigMap %q missing or unreadable: %v"), cmName, err))
			}
		} else {
			add("config_source", "info", true, fmt.Sprintf(locale.Pick(ctx, "已验证外部 ConfigMap %q 存在", "verified external ConfigMap %q exists"), cmName))
		}
	}

	manualSecrets := make([]string, 0, len(req.ImagePullSecrets))
	for _, secret := range req.ImagePullSecrets {
		if trimmed := strings.TrimSpace(secret); trimmed != "" {
			manualSecrets = append(manualSecrets, trimmed)
		}
	}
	if len(manualSecrets) > 0 && k8s.NormalizeImagePullStrategy(req.ImagePullStrategy) != k8s.ImagePullStrategyClusterGlobal {
		missingSecrets := []string{}
		unverifiedSecrets := []string{}
		for _, secret := range manualSecrets {
			if _, err := clientset.CoreV1().Secrets(ns).Get(ctx, secret, metav1.GetOptions{}); err != nil {
				if apierrors.IsForbidden(err) {
					unverifiedSecrets = append(unverifiedSecrets, secret)
				} else {
					missingSecrets = append(missingSecrets, secret)
				}
			}
		}
		if len(missingSecrets) > 0 {
			add("image_pull_secrets", "error", false, fmt.Sprintf(locale.Pick(ctx, "拉取 Secret 不存在: %s", "imagePullSecrets not found: %s"), strings.Join(missingSecrets, ", ")))
		} else if len(unverifiedSecrets) > 0 {
			add("image_pull_secrets", "warning", true, fmt.Sprintf(locale.Pick(ctx, "无权验证拉取 Secret %s，请确认已在命名空间 %s 中预建", "no permission to verify imagePullSecrets %s; ensure they exist in namespace %s"), strings.Join(unverifiedSecrets, ", "), ns))
		}
	}
	if strings.TrimSpace(req.Image) != "" {
		s.precheckK8sImagePull(ctx, clientset, rbacItems, ns, req.Image, sa, req.ImagePullStrategy, manualSecrets, add)
	}

	if pvc := strings.TrimSpace(req.CheckpointPVC); pvc != "" {
		if _, err := clientset.CoreV1().PersistentVolumeClaims(ns).Get(ctx, pvc, metav1.GetOptions{}); err != nil {
			if apierrors.IsForbidden(err) {
				add("checkpoint_pvc", "warning", true, fmt.Sprintf(locale.Pick(ctx, "无权验证 Checkpoint PVC %q", "no permission to verify Checkpoint PVC %q"), pvc))
			} else {
				add("checkpoint_pvc", "error", false, fmt.Sprintf(locale.Pick(ctx, "Checkpoint PVC %q 不存在: %v", "Checkpoint PVC %q not found: %v"), pvc, err))
			}
		} else {
			add("checkpoint_pvc", "info", true, fmt.Sprintf(locale.Pick(ctx, "已验证 Checkpoint PVC %q 存在", "verified Checkpoint PVC %q exists"), pvc))
		}
	}
	if secretRef := strings.TrimSpace(req.SecretRef); secretRef != "" {
		if _, err := clientset.CoreV1().Secrets(ns).Get(ctx, secretRef, metav1.GetOptions{}); err != nil {
			if apierrors.IsForbidden(err) {
				add("secret_ref", "warning", true, fmt.Sprintf(locale.Pick(ctx, "无权验证外部 Secret %q", "no permission to verify external Secret %q"), secretRef))
			} else {
				add("secret_ref", "error", false, fmt.Sprintf(locale.Pick(ctx, "外部 Secret %q 不存在或不可读: %v", "external Secret %q missing or unreadable: %v"), secretRef, err))
			}
		} else {
			add("secret_ref", "info", true, fmt.Sprintf(locale.Pick(ctx, "已验证外部 Secret %q 存在", "verified external Secret %q exists"), secretRef))
		}
	}
	for _, entry := range req.ExtraConfigMaps {
		cmRef := strings.TrimSpace(entry.Ref)
		if cmRef == "" {
			continue
		}
		if _, err := clientset.CoreV1().ConfigMaps(ns).Get(ctx, cmRef, metav1.GetOptions{}); err != nil {
			if apierrors.IsForbidden(err) {
				add("extra_configmap_"+cmRef, "warning", true, fmt.Sprintf(locale.Pick(ctx, "无权验证附加 ConfigMap %q", "no permission to verify extra ConfigMap %q"), cmRef))
			} else {
				add("extra_configmap_"+cmRef, "error", false, fmt.Sprintf(locale.Pick(ctx, "附加 ConfigMap %q 不存在或不可读: %v", "extra ConfigMap %q missing or unreadable: %v"), cmRef, err))
			}
		} else {
			add("extra_configmap_"+cmRef, "info", true, fmt.Sprintf(locale.Pick(ctx, "已验证附加 ConfigMap %q 存在", "verified extra ConfigMap %q exists"), cmRef))
		}
	}
	return result, nil
}

func (s *Service) GetK8sConfigDefaults(ctx context.Context, clusterID uint) (map[string]string, error) {
	c, err := s.repo.GetByID(ctx, clusterID, false)
	if err != nil {
		return nil, err
	}
	if c == nil || !c.IsKubernetes() {
		return nil, errors.New("cluster: not a kubernetes cluster")
	}
	base, client, err := s.resolveK8sJavaProxyHTTPClient(ctx, c, 15*time.Second)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/v1/config/defaults", nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("cluster: request proxy default configs failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("cluster: proxy default configs returned status %d", resp.StatusCode)
	}
	var payload struct {
		OK    bool              `json:"ok"`
		Files map[string]string `json:"files"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, fmt.Errorf("cluster: parse proxy default configs failed: %w", err)
	}
	if payload.Files == nil {
		return map[string]string{}, nil
	}
	return payload.Files, nil
}

func (s *Service) resolveK8sJavaProxyHTTPClient(ctx context.Context, c *Cluster, timeout time.Duration) (string, *http.Client, error) {
	if s.k8sManager == nil {
		return "", nil, errors.New("cluster: k8s dependencies missing")
	}
	targetSpec, targetCode, err := s.ResolveK8sCompanionProxyTarget(ctx, c)
	if err != nil {
		return "", nil, err
	}
	baseURL, err := k8s.ResolveCompanionProxyBaseURL(ctx, s.k8sManager, targetSpec, targetCode)
	if err != nil {
		return "", nil, err
	}
	if targetSpec.JavaProxy.Mode == k8s.JavaProxyModeExternal {
		return baseURL, &http.Client{Timeout: timeout}, nil
	}
	transport := k8s.NewTransport(s.k8sManager, targetSpec.HostID, targetSpec.Namespace, targetSpec.AccessMode, targetSpec.ExternalBaseURL)
	client, err := transport.HTTPClient(ctx, timeout)
	if err != nil {
		return "", nil, err
	}
	return baseURL, client, nil
}

var k8sAppConfigMapFileKeyPattern = regexp.MustCompile(`^[-._a-zA-Z0-9]+$`)

func validateK8sAppConfigMapFileName(fileName string) (string, error) {
	trimmed := strings.TrimSpace(fileName)
	if trimmed == "" {
		return "", fmt.Errorf("%w: file name is required", ErrInvalidK8sConfigMapFileName)
	}
	if strings.Contains(trimmed, "/") || strings.Contains(trimmed, "\\") || strings.Contains(trimmed, "..") || trimmed == "." {
		return "", fmt.Errorf("%w: %q must not contain path separators or '..'", ErrInvalidK8sConfigMapFileName, trimmed)
	}
	if len(trimmed) > 253 || !k8sAppConfigMapFileKeyPattern.MatchString(trimmed) {
		return "", fmt.Errorf("%w: %q must match [-._a-zA-Z0-9]+ and be at most 253 characters", ErrInvalidK8sConfigMapFileName, trimmed)
	}
	return trimmed, nil
}

func (s *Service) writeK8sAppTemplateConfigMapFile(ctx context.Context, c *Cluster, fileName, content string) error {
	if s.k8sManager == nil {
		return errors.New("cluster: k8s dependencies not configured")
	}
	cfg := c.K8sApplicationConfig()
	if cfg == nil {
		return ErrNotK8sAppTemplate
	}
	if cfg.ConfigSource.Mode == k8s.ConfigSourceExternalRef {
		return ErrK8sConfigMapReadOnly
	}
	trimmed, err := validateK8sAppConfigMapFileName(fileName)
	if err != nil {
		return err
	}
	if err := appconfig.ValidateConfigFileContent(trimmed, content); err != nil {
		return fmt.Errorf("%w: %s", ErrInvalidK8sConfigMapContent, err.Error())
	}
	cfg.ConfigSource.Mode = k8s.ConfigSourceSTXManaged
	cmName := strings.TrimSpace(cfg.ConfigSource.ConfigMapName)
	if cmName == "" {
		cmName = k8s.ManagedAppConfigMapName(c.EffectiveClusterCode())
		cfg.ConfigSource.ConfigMapName = cmName
	}
	appMgr := k8s.NewApplicationManager(s.k8sManager)
	files, err := appMgr.ReadConfigMapByName(ctx, cfg.HostID, cfg.Namespace, cmName)
	if err != nil {
		if !apierrors.IsNotFound(err) {
			return err
		}
		files = map[string]string{}
	}
	if strings.Contains(content, "******") {
		restored, restoreErr := audit.RestoreMaskedYAML(files[trimmed], content)
		if restoreErr != nil {
			return localizeMaskedSecretRestoreError(ctx, restoreErr)
		}
		content = restored
		if err := appconfig.ValidateConfigFileContent(trimmed, content); err != nil {
			return fmt.Errorf("%w: %s", ErrInvalidK8sConfigMapContent, err.Error())
		}
	}
	files[trimmed] = content
	if err := appMgr.EnsureManagedAppConfigMap(ctx, cfg.HostID, cfg.Namespace, cmName, c.EffectiveClusterCode(), c.ID, files); err != nil {
		return err
	}
	cfg.ConfigSource.Files = sortedMapKeys(files)
	appMap, err := applicationConfigJSONForStorage(ctx, cfg)
	if err != nil {
		return err
	}
	if c.Config == nil {
		c.Config = ClusterConfig{}
	}
	c.Config["kubernetes_application"] = appMap
	delete(c.Config, "kubernetes")
	return s.repo.Update(ctx, c)
}

type K8sAppConfigMapResetRequest struct {
	FileName string `json:"file_name" binding:"required"`
}

type K8sAppConfigMapResetResult struct {
	ClusterID     uint     `json:"cluster_id"`
	FileName      string   `json:"file_name"`
	Mode          string   `json:"mode"`
	ConfigMapName string   `json:"configmap_name"`
	Files         []string `json:"files"`
}

func (s *Service) ResetK8sAppTemplateConfigMapFile(ctx context.Context, c *Cluster, fileName string) (*K8sAppConfigMapResetResult, error) {
	if s.k8sManager == nil {
		return nil, errors.New("cluster: k8s dependencies not configured")
	}
	if c == nil || !c.IsK8sAppTemplate() {
		return nil, ErrNotK8sAppTemplate
	}
	cfg := c.K8sApplicationConfig()
	if cfg == nil {
		return nil, ErrNotK8sAppTemplate
	}
	if cfg.ConfigSource.Mode == k8s.ConfigSourceExternalRef {
		return nil, ErrK8sConfigMapReadOnly
	}
	trimmed, err := validateK8sAppConfigMapFileName(fileName)
	if err != nil {
		return nil, err
	}
	if cfg.ConfigSource.Mode == "" || cfg.ConfigSource.Mode == k8s.ConfigSourceImageDefault {
		return &K8sAppConfigMapResetResult{
			ClusterID:     c.ID,
			FileName:      trimmed,
			Mode:          string(k8s.ConfigSourceImageDefault),
			ConfigMapName: "",
			Files:         []string{},
		}, nil
	}
	cmName := strings.TrimSpace(cfg.ConfigSource.ConfigMapName)
	if cmName == "" {
		cmName = k8s.ManagedAppConfigMapName(c.EffectiveClusterCode())
	}
	appMgr := k8s.NewApplicationManager(s.k8sManager)
	files, err := appMgr.ReadConfigMapByName(ctx, cfg.HostID, cfg.Namespace, cmName)
	if err != nil {
		if !apierrors.IsNotFound(err) {
			return nil, err
		}
		files = map[string]string{}
	}
	delete(files, trimmed)
	if cfg.ConfigSource.MountPaths != nil {
		delete(cfg.ConfigSource.MountPaths, trimmed)
	}
	if len(files) == 0 {
		if delErr := appMgr.DeleteManagedAppConfigMap(ctx, cfg.HostID, cfg.Namespace, cmName, c.EffectiveClusterCode()); delErr != nil {
			if apierrors.IsForbidden(delErr) {
				if clearErr := appMgr.EnsureManagedAppConfigMap(ctx, cfg.HostID, cfg.Namespace, cmName, c.EffectiveClusterCode(), c.ID, map[string]string{}); clearErr != nil {
					return nil, clearErr
				}
			} else {
				return nil, delErr
			}
		}
		cfg.ConfigSource.Mode = k8s.ConfigSourceImageDefault
		cfg.ConfigSource.ConfigMapName = ""
		cfg.ConfigSource.Files = nil
		cfg.ConfigSource.MountPaths = nil
	} else {
		if err := appMgr.EnsureManagedAppConfigMap(ctx, cfg.HostID, cfg.Namespace, cmName, c.EffectiveClusterCode(), c.ID, files); err != nil {
			return nil, err
		}
		cfg.ConfigSource.Mode = k8s.ConfigSourceSTXManaged
		cfg.ConfigSource.ConfigMapName = cmName
		cfg.ConfigSource.Files = sortedMapKeys(files)
	}
	appMap, err := applicationConfigJSONForStorage(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if c.Config == nil {
		c.Config = ClusterConfig{}
	}
	c.Config["kubernetes_application"] = appMap
	delete(c.Config, "kubernetes")
	if err := s.repo.Update(ctx, c); err != nil {
		return nil, err
	}
	remaining := make([]string, 0, len(cfg.ConfigSource.Files))
	remaining = append(remaining, cfg.ConfigSource.Files...)
	return &K8sAppConfigMapResetResult{
		ClusterID:     c.ID,
		FileName:      trimmed,
		Mode:          string(cfg.ConfigSource.Mode),
		ConfigMapName: cfg.ConfigSource.ConfigMapName,
		Files:         remaining,
	}, nil
}

func (s *Service) DeleteManagedAppTemplateConfigMap(ctx context.Context, c *Cluster) error {
	if s.k8sManager == nil || c == nil || !c.IsK8sAppTemplate() {
		return nil
	}
	cfg := c.K8sApplicationConfig()
	if cfg == nil {
		return nil
	}
	appMgr := k8s.NewApplicationManager(s.k8sManager)
	code := c.EffectiveClusterCode()
	var errs []error
	if cfg.ConfigSource.Mode == k8s.ConfigSourceSTXManaged && strings.TrimSpace(cfg.ConfigSource.ConfigMapName) != "" {
		if err := appMgr.DeleteManagedAppConfigMap(ctx, cfg.HostID, cfg.Namespace, cfg.ConfigSource.ConfigMapName, code); err != nil {
			errs = append(errs, err)
		}
	}
	runtimeCMName := k8s.TemplateRuntimeConfigMapName(code)
	if err := appMgr.DeleteManagedAppConfigMap(ctx, cfg.HostID, cfg.Namespace, runtimeCMName, code); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

type RegisterEphemeralAppClusterRequest struct {
	Environment             string
	TemplateClusterID       uint
	SyncJobInstanceID       uint
	ApplicationID           string
	HostID                  uint
	Namespace               string
	AccessMode              k8s.AccessMode
	Version                 string
	Image                   string
	MasterHTTPPort          int
	JobMode                 string
	EphemeralRetentionHours int
	WorkerCount             int
}

func (s *Service) RegisterEphemeralAppCluster(ctx context.Context, req *RegisterEphemeralAppClusterRequest) (*Cluster, error) {
	if req == nil || strings.TrimSpace(req.ApplicationID) == "" {
		return nil, errors.New("cluster: application_id is required")
	}
	retention := req.EphemeralRetentionHours
	if retention <= 0 {
		retention = 24
	}
	meta := K8sAppInstanceMeta{
		ApplicationID:           strings.TrimSpace(req.ApplicationID),
		Namespace:               req.Namespace,
		HostID:                  req.HostID,
		AccessMode:              string(req.AccessMode),
		MasterHTTPPort:          req.MasterHTTPPort,
		JobMode:                 req.JobMode,
		TemplateID:              req.TemplateClusterID,
		SyncJobInstanceID:       req.SyncJobInstanceID,
		EphemeralRetentionHours: retention,
		WorkerCount:             req.WorkerCount,
	}
	metaMap, err := structToJSONMap(meta)
	if err != nil {
		return nil, err
	}
	parentID := req.TemplateClusterID
	jobID := req.SyncJobInstanceID
	hostID := req.HostID
	row := &Cluster{
		Environment:         req.Environment,
		Name:                meta.ApplicationID,
		ClusterCode:         SanitizeClusterCode(meta.ApplicationID, 0),
		Description:         fmt.Sprintf("Kubernetes Application instance for job #%d", req.SyncJobInstanceID),
		DeploymentMode:      DeploymentModeSeparated,
		Version:             req.Version,
		Status:              ClusterStatusDeploying,
		InfraType:           string(infra.TypeK8sAppInstance),
		K8sHostID:           &hostID,
		AutoRegistered:      true,
		ParentClusterID:     &parentID,
		SourceJobInstanceID: &jobID,
		Config: ClusterConfig{
			"kubernetes_application_instance": metaMap,
		},
	}
	if err := s.repo.Create(ctx, row); err != nil {
		return nil, err
	}
	return row, nil
}

func (s *Service) UpdateEphemeralAppClusterStatus(ctx context.Context, clusterID uint, status ClusterStatus, masterPodName, masterPodIP string, finishedAt *time.Time) error {
	if clusterID == 0 {
		return nil
	}
	row, err := s.repo.GetByID(ctx, clusterID, false)
	if err != nil {
		return err
	}
	if !row.IsK8sAppInstance() {
		return nil
	}
	changed := row.Status != status
	row.Status = status
	meta := row.K8sApplicationInstanceInfo()
	if meta != nil {
		if masterPodName != "" && meta.MasterPodName != masterPodName {
			meta.MasterPodName = masterPodName
			changed = true
		}
		if masterPodIP != "" && meta.MasterPodIP != masterPodIP {
			meta.MasterPodIP = masterPodIP
			changed = true
		}
		if finishedAt != nil && meta.FinishedAt == "" {
			meta.FinishedAt = finishedAt.UTC().Format(time.RFC3339)
			changed = true
		}
		if changed {
			if m, err := structToJSONMap(meta); err == nil {
				if row.Config == nil {
					row.Config = ClusterConfig{}
				}
				row.Config["kubernetes_application_instance"] = m
			}
		}
	}
	if !changed {
		return nil
	}
	return s.repo.Update(ctx, row)
}

func (s *Service) CancelEphemeralK8sApplication(ctx context.Context, c *Cluster) error {
	if s.k8sManager == nil || c == nil || !c.IsK8sAppInstance() {
		return nil
	}
	meta := c.K8sApplicationInstanceInfo()
	if meta == nil || meta.ApplicationID == "" {
		return nil
	}
	return k8s.NewApplicationManager(s.k8sManager).CancelApplication(ctx, meta.HostID, meta.Namespace, meta.ApplicationID)
}

type K8sApplicationRunSummary struct {
	ClusterID           uint                        `json:"cluster_id,omitempty"`
	ApplicationID       string                      `json:"application_id"`
	Namespace           string                      `json:"namespace"`
	ParentClusterID     uint                        `json:"parent_cluster_id"`
	SourceJobInstanceID *uint                       `json:"source_job_instance_id,omitempty"`
	Status              ClusterStatus               `json:"status"`
	K8sState            k8s.ApplicationRuntimeState `json:"k8s_state"`
	MasterPodName       string                      `json:"master_pod_name,omitempty"`
	MasterPodIP         string                      `json:"master_pod_ip,omitempty"`
	RunningWorkers      int                         `json:"running_workers"`
	TotalWorkers        int                         `json:"total_workers"`
	ConfiguredWorkers   int                         `json:"configured_workers,omitempty"`
	FailureReason       string                      `json:"failure_reason,omitempty"`
	CreatedAt           time.Time                   `json:"created_at"`
	FinishedAt          string                      `json:"finished_at,omitempty"`
}

func (s *Service) ListK8sApplications(ctx context.Context, templateID uint) ([]*K8sApplicationRunSummary, error) {
	tpl, err := s.repo.GetByID(ctx, templateID, false)
	if err != nil {
		return nil, err
	}
	if !tpl.IsK8sAppTemplate() {
		return nil, errors.New("cluster: target cluster is not a kubernetes application template")
	}
	children, err := s.repo.ListByParentClusterID(ctx, templateID, 200)
	if err != nil {
		return nil, err
	}
	liveByAppID := map[string]*k8s.ApplicationRuntimeStatus{}
	if cfg := tpl.K8sApplicationConfig(); cfg != nil && s.k8sManager != nil {
		selector := fmt.Sprintf("%s=%d", k8s.AppLabelSTXTemplateID, templateID)
		if listed, listErr := k8s.NewApplicationManager(s.k8sManager).ListApplications(ctx, cfg.HostID, cfg.Namespace, selector); listErr == nil {
			liveByAppID = listed
		}
	}
	items := make([]*K8sApplicationRunSummary, 0, len(children))
	for _, ch := range children {
		if ch == nil {
			continue
		}
		meta := ch.K8sApplicationInstanceInfo()
		appID := ch.Name
		ns := ""
		finishedAt := ""
		if meta != nil {
			if meta.ApplicationID != "" {
				appID = meta.ApplicationID
			}
			ns = meta.Namespace
			finishedAt = meta.FinishedAt
		}
		row := &K8sApplicationRunSummary{
			ClusterID:           ch.ID,
			ApplicationID:       appID,
			Namespace:           ns,
			ParentClusterID:     templateID,
			SourceJobInstanceID: ch.SourceJobInstanceID,
			Status:              ch.Status,
			K8sState:            k8s.AppStateUnknown,
			CreatedAt:           ch.CreatedAt,
			FinishedAt:          finishedAt,
		}
		if meta != nil {
			row.MasterPodName = meta.MasterPodName
			row.MasterPodIP = meta.MasterPodIP
			row.ConfiguredWorkers = meta.WorkerCount
		}
		if live, ok := liveByAppID[appID]; ok && live != nil {
			row.K8sState = live.State
			row.MasterPodName = live.MasterPodName
			row.MasterPodIP = live.MasterPodIP
			row.RunningWorkers = live.RunningWorkers
			row.TotalWorkers = live.TotalWorkers
			row.FailureReason = live.FailureReason
			if live.State == k8s.AppStateCanceled {
				row.Status = ClusterStatusStopped
				row.FailureReason = ""
			} else if live.State == k8s.AppStateSucceeded {
				row.Status = ClusterStatusStopped
			}
		}
		items = append(items, row)
	}
	return items, nil
}

type CleanupEphemeralRequest struct {
	ParentClusterID uint `json:"parent_cluster_id,omitempty"`
	ClusterID       uint `json:"cluster_id,omitempty"`
	OlderThanHours  *int `json:"older_than_hours,omitempty"`
	OnlyExpired     bool `json:"only_expired,omitempty"`
	All             bool `json:"all,omitempty"`
	DeleteK8sJobs   bool `json:"delete_k8s_jobs,omitempty"`

	onlyExpiredExplicit bool
}

func (r *CleanupEphemeralRequest) UnmarshalJSON(data []byte) error {
	type alias CleanupEphemeralRequest
	var aux alias
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	*r = CleanupEphemeralRequest(aux)
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err == nil {
		if _, ok := raw["only_expired"]; ok {
			r.onlyExpiredExplicit = true
		}
	}
	return nil
}

type CleanupEphemeralResult struct {
	DeletedCount int      `json:"deleted_count"`
	SkippedCount int      `json:"skipped_count"`
	DeletedIDs   []uint   `json:"deleted_ids"`
	Warnings     []string `json:"warnings,omitempty"`
}

func (s *Service) CleanupEphemeralAppClusters(ctx context.Context, req *CleanupEphemeralRequest) (*CleanupEphemeralResult, error) {
	if req == nil {
		req = &CleanupEphemeralRequest{}
	}
	parentID := req.ParentClusterID
	if parentID == 0 {
		parentID = req.ClusterID
	}
	rows, err := s.repo.ListEphemeralInstances(ctx, 500)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	res := &CleanupEphemeralResult{DeletedIDs: []uint{}, Warnings: []string{}}
	type parentRetentionLookup struct {
		hours int
		err   error
	}
	parentRetentionCache := make(map[uint]parentRetentionLookup)
	deleteAllTerminal := req.OlderThanHours == nil && (req.All || (req.onlyExpiredExplicit && !req.OnlyExpired))
	for _, row := range rows {
		if row == nil || !row.AutoRegistered {
			continue
		}
		if parentID > 0 && (row.ParentClusterID == nil || *row.ParentClusterID != parentID) {
			continue
		}
		if row.Status == ClusterStatusRunning || row.Status == ClusterStatusDeploying {
			res.SkippedCount++
			continue
		}
		refTime := row.UpdatedAt.UTC()
		if refTime.IsZero() {
			refTime = row.CreatedAt.UTC()
		}
		retentionHours := 24
		if meta := row.K8sApplicationInstanceInfo(); meta != nil {
			if meta.EphemeralRetentionHours > 0 {
				retentionHours = meta.EphemeralRetentionHours
			}
			if meta.FinishedAt != "" {
				if parsed, parseErr := time.Parse(time.RFC3339, meta.FinishedAt); parseErr == nil {
					refTime = parsed.UTC()
				}
			}
		}
		if req.OlderThanHours == nil && !deleteAllTerminal && row.ParentClusterID != nil && *row.ParentClusterID > 0 {
			pid := *row.ParentClusterID
			lookup, cached := parentRetentionCache[pid]
			if !cached {
				parentRow, getErr := s.repo.GetByID(ctx, pid, false)
				if getErr != nil {
					if !errors.Is(getErr, ErrClusterNotFound) {
						lookup.err = getErr
					}
				} else if parentRow != nil {
					if parentCfg := parentRow.K8sApplicationConfig(); parentCfg != nil && parentCfg.EphemeralRetentionHours > 0 {
						lookup.hours = parentCfg.EphemeralRetentionHours
					}
				}
				parentRetentionCache[pid] = lookup
			}
			if lookup.err != nil {
				res.Warnings = append(res.Warnings, fmt.Sprintf("skip cluster %d: load parent template %d retention: %v", row.ID, pid, lookup.err))
				res.SkippedCount++
				continue
			}
			if lookup.hours > 0 {
				retentionHours = lookup.hours
			}
		}
		if req.OlderThanHours != nil {
			if *req.OlderThanHours > 0 && now.Sub(refTime) < time.Duration(*req.OlderThanHours)*time.Hour {
				res.SkippedCount++
				continue
			}
		} else if !deleteAllTerminal {
			if now.Sub(refTime) < time.Duration(retentionHours)*time.Hour {
				res.SkippedCount++
				continue
			}
		}
		if req.DeleteK8sJobs {
			if err := s.CancelEphemeralK8sApplication(ctx, row); err != nil {
				res.Warnings = append(res.Warnings, fmt.Sprintf("cancel k8s job for cluster %d: %v", row.ID, err))
			}
		}
		if err := s.repo.Delete(ctx, row.ID); err != nil {
			res.Warnings = append(res.Warnings, fmt.Sprintf("delete cluster %d: %v", row.ID, err))
			continue
		}
		res.DeletedCount++
		res.DeletedIDs = append(res.DeletedIDs, row.ID)
	}
	return res, nil
}

func (s *Service) StartEphemeralClusterCleaner(ctx context.Context) {
	if s == nil || s.repo == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(15 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				res, err := s.CleanupEphemeralAppClusters(ctx, &CleanupEphemeralRequest{OnlyExpired: true})
				if err != nil {
					log.Printf("[cluster] ephemeral app cluster GC failed: %v\n", err)
				} else if res != nil && res.DeletedCount > 0 {
					log.Printf("[cluster] ephemeral app cluster GC deleted %d expired instance(s)\n", res.DeletedCount)
				}
			}
		}
	}()
}

func (s *Service) evaluateK8sAppTemplateHealth(ctx context.Context, c *Cluster, statusInfo *ClusterStatusInfo) {
	cfg := c.K8sApplicationConfig()
	if cfg == nil {
		statusInfo.HealthStatus = HealthStatusUnknown
		return
	}
	statusInfo.TotalNodes = 0
	statusInfo.OnlineNodes = 0
	statusInfo.RunningNodes = 0
	statusInfo.OfflineNodes = 0
	if _, err := s.k8sManager.ServerVersion(ctx, cfg.HostID); err != nil {
		statusInfo.HealthStatus = HealthStatusUnhealthy
		reason := locale.Pick(ctx, "Kubernetes 主机不可达: "+err.Error(), "Kubernetes host unreachable: "+err.Error())
		statusInfo.HealthReasons = append(statusInfo.HealthReasons, reason)
		statusInfo.HealthReasonDetails = append(statusInfo.HealthReasonDetails, ClusterHealthReason{
			Code:   ClusterHealthReasonEngineNotReady,
			Detail: err.Error(),
		})
		return
	}
	if proxyReason := s.checkK8sCompanionProxyHealth(ctx, c); proxyReason != "" {
		statusInfo.HealthStatus = HealthStatusUnhealthy
		statusInfo.HealthReasons = append(statusInfo.HealthReasons, proxyReason)
		statusInfo.HealthReasonDetails = append(statusInfo.HealthReasonDetails, ClusterHealthReason{
			Code:   ClusterHealthReasonProxyUnhealthy,
			Detail: proxyReason,
		})
		return
	}
	statusInfo.Status = ClusterStatusRunning
	statusInfo.HealthStatus = HealthStatusHealthy
}

func (s *Service) checkK8sCompanionProxyHealth(ctx context.Context, c *Cluster) string {
	spec := c.K8sCompanionProxyConfig()
	if spec == nil {
		return ""
	}
	mode := spec.JavaProxy.Mode
	if mode == "" {
		mode = k8s.JavaProxyModeManaged
	}
	if mode == k8s.JavaProxyModeDisabled {
		return ""
	}
	targetSpec := spec
	targetCode := c.EffectiveClusterCode()
	if mode == k8s.JavaProxyModeReuseCluster {
		resolved, code, err := s.ResolveK8sCompanionProxyTarget(ctx, c)
		if err != nil {
			return locale.Pick(ctx, "复用的 STX Java Proxy 不可用: "+err.Error(), "reused STX Java Proxy unavailable: "+err.Error())
		}
		targetSpec = resolved
		targetCode = code
		mode = targetSpec.JavaProxy.Mode
		if mode == "" {
			mode = k8s.JavaProxyModeManaged
		}
		if mode == k8s.JavaProxyModeDisabled {
			return locale.Pick(ctx, "复用的 STX Java Proxy 已禁用", "reused STX Java Proxy is disabled")
		}
	}
	if mode == k8s.JavaProxyModeExternal {
		ext := strings.TrimRight(strings.TrimSpace(targetSpec.JavaProxy.ExternalURL), "/")
		if ext == "" {
			return locale.Pick(ctx, "STX Java Proxy 外部地址未配置", "STX Java Proxy external URL is not configured")
		}
		if !probeK8sProxyHealthzDirect(ext) {
			return locale.Pick(ctx, "STX Java Proxy 外部探活失败", "STX Java Proxy external health check failed")
		}
		return ""
	}
	proxyMgr := k8s.NewJavaProxyManager(s.k8sManager, s.k8sJarLoader)
	ps, err := proxyMgr.GetProxyStatusWithSpec(ctx, targetSpec, targetCode)
	if err != nil {
		return locale.Pick(ctx, "STX Java Proxy 状态查询失败: "+err.Error(), "STX Java Proxy status check failed: "+err.Error())
	}
	if ps == nil || !ps.Exists {
		return locale.Pick(ctx, "STX Java Proxy 未部署", "STX Java Proxy deployment is missing")
	}
	if clientset, cerr := s.k8sManager.Clientset(ctx, targetSpec.HostID); cerr == nil {
		if dep, derr := clientset.AppsV1().Deployments(targetSpec.Namespace).Get(ctx, ps.DeploymentName, metav1.GetOptions{}); derr == nil && dep != nil && dep.Spec.Replicas != nil && *dep.Spec.Replicas == 0 {
			return locale.Pick(ctx, "STX Java Proxy 已停止", "STX Java Proxy is stopped")
		}
	}
	if !ps.Ready {
		if len(ps.PodEvents) > 0 {
			return locale.Pick(ctx,
				"STX Java Proxy 未就绪: "+strings.Join(ps.PodEvents, "；"),
				"STX Java Proxy is not ready: "+strings.Join(ps.PodEvents, "; "))
		}
		return locale.Pick(ctx, "STX Java Proxy 未就绪", "STX Java Proxy is not ready")
	}
	if targetSpec.AccessMode == k8s.AccessModeExternal {
		if _, err := k8s.ResolveCompanionProxyBaseURL(ctx, s.k8sManager, targetSpec, targetCode); err != nil {
			return locale.Pick(ctx, "STX Java Proxy 外部入口不可达: "+err.Error(), "STX Java Proxy external endpoint unavailable: "+err.Error())
		}
	}
	return ""
}

func applicationPodSummaryToPodInfo(p k8s.ApplicationPodSummary) *k8s.PodInfo {
	info := &k8s.PodInfo{
		Name:          p.Name,
		Role:          p.Role,
		Ready:         p.Ready,
		Phase:         p.Phase,
		PodIP:         p.PodIP,
		NodeName:      p.NodeName,
		Restarts:      p.RestartCount,
		WaitingReason: p.WaitingReason,
	}
	if p.StartedAt != "" {
		if parsed, err := time.Parse(time.RFC3339, p.StartedAt); err == nil {
			info.StartedAt = parsed.UTC()
		}
	} else if p.CreatedAt != "" {
		if parsed, err := time.Parse(time.RFC3339, p.CreatedAt); err == nil {
			info.StartedAt = parsed.UTC()
		}
	}
	return info
}

func (s *Service) evaluateK8sAppInstanceHealth(ctx context.Context, c *Cluster, statusInfo *ClusterStatusInfo) {
	meta := c.K8sApplicationInstanceInfo()
	if meta == nil || meta.ApplicationID == "" {
		statusInfo.HealthStatus = HealthStatusUnknown
		return
	}
	st, err := k8s.NewApplicationManager(s.k8sManager).GetApplicationStatus(ctx, meta.HostID, meta.Namespace, meta.ApplicationID)
	if err != nil {
		statusInfo.HealthStatus = HealthStatusUnknown
		statusInfo.HealthReasons = append(statusInfo.HealthReasons, err.Error())
		return
	}
	nodes := make([]*NodeStatusInfo, 0, len(st.Pods))
	online := 0
	running := 0
	offline := 0
	for _, p := range st.Pods {
		podInfo := applicationPodSummaryToPodInfo(p)
		nodeStatus := k8sPodNodeStatus(podInfo)
		isCompleted := strings.EqualFold(strings.TrimSpace(p.Phase), string(corev1.PodSucceeded)) || st.State == k8s.AppStateSucceeded || st.State == k8s.AppStateCanceled
		if p.Ready {
			online++
			running++
		} else if !isCompleted {
			offline++
		}
		nodes = append(nodes, &NodeStatusInfo{
			HostID:        meta.HostID,
			HostName:      p.Name,
			HostIP:        p.PodIP,
			Role:          k8sPodNodeRole(p.Role),
			Status:        nodeStatus,
			IsOnline:      p.Ready,
			WaitingReason: p.WaitingReason,
			Restarts:      p.RestartCount,
		})
	}
	statusInfo.Nodes = nodes
	statusInfo.TotalNodes = len(nodes)
	statusInfo.OnlineNodes = online
	statusInfo.RunningNodes = running
	statusInfo.OfflineNodes = offline
	switch st.State {
	case k8s.AppStateRunning:
		statusInfo.Status = ClusterStatusRunning
		statusInfo.HealthStatus = HealthStatusHealthy
	case k8s.AppStateSucceeded, k8s.AppStateCanceled:
		statusInfo.Status = ClusterStatusStopped
		statusInfo.HealthStatus = HealthStatusHealthy
	case k8s.AppStateFailed:
		statusInfo.Status = ClusterStatusError
		statusInfo.HealthStatus = HealthStatusUnhealthy
		if st.FailureReason != "" {
			statusInfo.HealthReasons = append(statusInfo.HealthReasons, st.FailureReason)
		}
	default:
		statusInfo.HealthStatus = HealthStatusUnknown
	}
}

func sortedMapKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// @Summary 创建 Kubernetes Application 模板 / Create a Kubernetes Application template
// @Tags clusters
// @Produce json
// @Param body body K8sAppTemplateRequest true "模板配置 / Template config"
// @Success 200 {object} map[string]interface{}
// @Router /api/v1/clusters/kubernetes/application-templates [post]
func (h *Handler) CreateK8sApplicationTemplateHandler(c *gin.Context) {
	var req K8sAppTemplateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error_msg": httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	if req.Environment != nil && !h.checkCreateEnvironmentAdmin(c, *req.Environment) {
		return
	}
	result, err := h.service.CreateK8sApplicationTemplate(c.Request.Context(), &req)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), gin.H{"error_msg": err.Error()})
		return
	}
	if result != nil {
		h.recordClusterEnvironment(c, "create", result.Cluster)
		result.Cluster = maskClusterEntityConfigForResponse(result.Cluster)
	}
	c.JSON(http.StatusOK, gin.H{"error_msg": "", "data": result})
}

// @Summary 更新 Kubernetes Application 模板 / Update a Kubernetes Application template
// @Tags clusters
// @Produce json
// @Param id path int true "模板集群 ID / Template Cluster ID"
// @Param body body K8sAppTemplateRequest true "模板配置 / Template config"
// @Success 200 {object} map[string]interface{}
// @Router /api/v1/clusters/{id}/k8s/application-template [put]
func (h *Handler) UpdateK8sApplicationTemplateHandler(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error_msg": "invalid cluster id"})
		return
	}
	var req K8sAppTemplateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error_msg": httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	if !h.checkUpdateEnvironmentAdmin(c, uint(id), req.Environment) {
		return
	}
	result, err := h.service.UpdateK8sApplicationTemplate(c.Request.Context(), uint(id), &req)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), gin.H{"error_msg": err.Error()})
		return
	}
	if result != nil {
		h.recordClusterEnvironment(c, "update", result.Cluster)
		result.Cluster = maskClusterEntityConfigForResponse(result.Cluster)
	}
	c.JSON(http.StatusOK, gin.H{"error_msg": "", "data": result})
}

// @Summary Kubernetes Application 模板预检 / Precheck a Kubernetes Application template
// @Tags clusters
// @Produce json
// @Param body body K8sAppPrecheckRequest true "预检请求 / Precheck request"
// @Success 200 {object} map[string]interface{}
// @Router /api/v1/clusters/k8s/application-precheck [post]
func (h *Handler) K8sApplicationPrecheckHandler(c *gin.Context) {
	var req K8sAppPrecheckRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error_msg": httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	res, err := h.service.K8sApplicationPrecheck(c.Request.Context(), &req)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), gin.H{"error_msg": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"error_msg": "", "data": res})
}

// @Summary 拉取镜像默认配置文件 / Fetch image default configuration files via STX Java Proxy
// @Tags clusters
// @Produce json
// @Param id path int true "集群/模板 ID / Cluster or Template ID"
// @Success 200 {object} map[string]interface{}
// @Router /api/v1/clusters/{id}/k8s/config-defaults [get]
func (h *Handler) GetK8sConfigDefaultsHandler(c *gin.Context) {
	cluster, ok := h.loadK8sCluster(c)
	if !ok {
		return
	}
	files, err := h.service.GetK8sConfigDefaults(c.Request.Context(), cluster.ID)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), gin.H{"error_msg": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"error_msg": "", "data": gin.H{"files": files}})
}

// @Summary 列出模板下的 Application 运行实例 / List Application runs under a template
// @Tags clusters
// @Produce json
// @Param id path int true "模板 ID / Template ID"
// @Success 200 {object} map[string]interface{}
// @Router /api/v1/clusters/{id}/k8s/applications [get]
func (h *Handler) ListK8sApplicationsHandler(c *gin.Context) {
	cluster, ok := h.loadK8sCluster(c)
	if !ok {
		return
	}
	items, err := h.service.ListK8sApplications(c.Request.Context(), cluster.ID)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), gin.H{"error_msg": err.Error()})
		return
	}
	if items == nil {
		items = []*K8sApplicationRunSummary{}
	}
	c.JSON(http.StatusOK, gin.H{"error_msg": "", "data": gin.H{"items": items}})
}

// @Summary 批量清理终态自动注册临时实例 / Clean up terminal auto-registered ephemeral instances
// @Tags clusters
// @Produce json
// @Param body body CleanupEphemeralRequest false "清理选项 / Cleanup options"
// @Success 200 {object} map[string]interface{}
// @Router /api/v1/clusters/k8s/ephemeral/cleanup [post]
func (h *Handler) CleanupEphemeralAppClustersHandler(c *gin.Context) {
	var req CleanupEphemeralRequest
	if c.Request.ContentLength > 0 {
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error_msg": httpx.FormatBindError(c.Request.Context(), err)})
			return
		}
	}
	res, err := h.service.CleanupEphemeralAppClusters(c.Request.Context(), &req)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), gin.H{"error_msg": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"error_msg": "", "data": res})
}

// @Summary 恢复模板单个 ConfigMap 文件为镜像默认 / Reset one K8s Application template ConfigMap file to image default
// @Tags clusters
// @Produce json
// @Param id path int true "模板集群 ID / Template Cluster ID"
// @Param body body K8sAppConfigMapResetRequest true "重置请求 / Reset request"
// @Success 200 {object} map[string]interface{}
// @Router /api/v1/clusters/{id}/k8s/configmap/reset [post]
func (h *Handler) ResetK8sAppConfigMapFileHandler(c *gin.Context) {
	cluster, ok := h.loadK8sCluster(c)
	if !ok {
		return
	}
	var req K8sAppConfigMapResetRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error_msg": httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	res, err := h.service.ResetK8sAppTemplateConfigMapFile(c.Request.Context(), cluster, req.FileName)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), gin.H{"error_msg": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"error_msg": "", "data": res})
}
