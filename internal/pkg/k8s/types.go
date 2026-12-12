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
	"encoding/json"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
)

type Toleration = ApplicationToleration

type ManagementSource string

const (
	ManagementSourceAdopted     ManagementSource = "adopted"
	ManagementSourceSTXDeployed ManagementSource = "stx_deployed"
)

type AccessMode string

const (
	AccessModeInCluster AccessMode = "in_cluster"
	AccessModeExternal  AccessMode = "external"
)

type JavaProxyMode string

const (
	JavaProxyModeManaged      JavaProxyMode = "managed"
	JavaProxyModeReuseCluster JavaProxyMode = "reuse_cluster"
	JavaProxyModeExternal     JavaProxyMode = "external"
	JavaProxyModeDisabled     JavaProxyMode = "disabled"
)

type JavaProxyConfig struct {
	Mode           JavaProxyMode `json:"mode"`
	ReuseClusterID uint          `json:"reuse_cluster_id"`
	DeploymentName string        `json:"deployment_name"`
	ServiceName    string        `json:"service_name"`
	Port           int           `json:"port"`
	NodePort       int           `json:"node_port,omitempty"`
	JVMOpts        string        `json:"jvm_opts"`
	ExternalURL    string        `json:"external_url"`
}

type ResourceRequirement struct {
	CPU    string `json:"cpu"`
	Memory string `json:"memory"`
}

type SessionResources struct {
	Master ResourceRequirement  `json:"master"`
	Worker ResourceRequirement  `json:"worker"`
	Hybrid *ResourceRequirement `json:"hybrid,omitempty"`
}

type SessionStorage struct {
	CheckpointPVC    string `json:"checkpoint_pvc"`
	DataStorageClass string `json:"data_storage_class"`
	DataSize         string `json:"data_size"`
}

const (
	ImagePullStrategyAuto          = "auto"
	ImagePullStrategyClusterGlobal = "cluster_global"
	ImagePullStrategyManual        = "manual"
)

func NormalizeImagePullStrategy(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case ImagePullStrategyClusterGlobal:
		return ImagePullStrategyClusterGlobal
	case ImagePullStrategyManual:
		return ImagePullStrategyManual
	default:
		return ImagePullStrategyAuto
	}
}

func ExtractSemverFromTag(tag string) string {
	trimmed := strings.TrimSpace(tag)
	if trimmed == "" {
		return ""
	}
	if trimmed[0] == 'v' || trimmed[0] == 'V' {
		trimmed = trimmed[1:]
	}
	core := trimmed
	if idx := strings.IndexAny(trimmed, "-+"); idx >= 0 {
		if idx == len(trimmed)-1 {
			return ""
		}
		core = trimmed[:idx]
	}
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return ""
	}
	for _, part := range parts {
		if part == "" {
			return ""
		}
		for _, r := range part {
			if r < '0' || r > '9' {
				return ""
			}
		}
	}
	return core
}

func ExtractSemverFromImage(image string) string {
	trimmed := strings.TrimSpace(image)
	if trimmed == "" || strings.Contains(trimmed, "@sha256:") {
		return ""
	}
	idx := strings.LastIndex(trimmed, ":")
	if idx < 0 || strings.Contains(trimmed[idx+1:], "/") {
		return ""
	}
	tag := strings.TrimSpace(trimmed[idx+1:])
	if tag == "" || strings.EqualFold(tag, "latest") {
		return ""
	}
	return ExtractSemverFromTag(tag)
}

type SessionConfig struct {
	HostID           uint             `json:"host_id"`
	Namespace        string           `json:"namespace"`
	ManagementSource ManagementSource `json:"management_source"`
	AccessMode       AccessMode       `json:"access_mode"`
	ExternalBaseURL  string           `json:"external_base_url"`
	STXCallbackURL   string           `json:"stx_callback_url"`

	Version           string   `json:"version,omitempty"`
	Image             string   `json:"image"`
	ImagePullPolicy   string   `json:"image_pull_policy"`
	ImagePullStrategy string   `json:"image_pull_strategy,omitempty"`
	ImagePullSecrets  []string `json:"image_pull_secrets"`
	ServiceAccount    string   `json:"service_account"`

	MasterWorkloadKind string `json:"master_workload_kind"`
	MasterWorkloadName string `json:"master_workload_name"`
	MasterReplicas     int    `json:"master_replicas"`
	WorkerWorkloadKind string `json:"worker_workload_kind"`
	WorkerWorkloadName string `json:"worker_workload_name"`
	WorkerReplicas     int    `json:"worker_replicas"`

	MasterServiceName  string `json:"master_service_name"`
	ClusterServiceName string `json:"cluster_service_name"`
	MasterHTTPPort     int    `json:"master_http_port"`
	MasterNodePort     int    `json:"master_node_port,omitempty"`
	HazelcastPort      int    `json:"hazelcast_port"`
	MetricsPort        int    `json:"metrics_port"`
	WorkerMetricsPort  int    `json:"worker_metrics_port,omitempty"`
	MetricsPath        string `json:"metrics_path"`
	ConfigMapName      string `json:"configmap_name"`
	LabelSelector      string `json:"label_selector"`

	Resources SessionResources `json:"resources"`
	Storage   SessionStorage   `json:"storage"`
	JavaProxy JavaProxyConfig  `json:"java_proxy"`

	DeploymentMode     string `json:"deployment_mode,omitempty"`
	HybridReplicas     int    `json:"hybrid_replicas,omitempty"`
	HybridWorkloadName string `json:"hybrid_workload_name,omitempty"`

	JVM        *SessionJVMConfig     `json:"jvm,omitempty"`
	Runtime    *SessionRuntimeConfig `json:"runtime,omitempty"`
	Checkpoint *SessionStorageSpec   `json:"checkpoint,omitempty"`
	IMAP       *SessionStorageSpec   `json:"imap,omitempty"`

	NodeSelector       map[string]string `json:"node_selector,omitempty"`
	MasterNodeSelector map[string]string `json:"master_node_selector,omitempty"`
	WorkerNodeSelector map[string]string `json:"worker_node_selector,omitempty"`
	Tolerations        []Toleration      `json:"tolerations,omitempty"`
	MasterTolerations  []Toleration      `json:"master_tolerations,omitempty"`
	WorkerTolerations  []Toleration      `json:"worker_tolerations,omitempty"`

	ExtraMounts []ExtraMount `json:"extra_mounts,omitempty"`
}

type SessionJVMConfig struct {
	Xms          string   `json:"xms,omitempty"`
	Xmx          string   `json:"xmx,omitempty"`
	MasterHeapMB int      `json:"master_heap_mb,omitempty"`
	WorkerHeapMB int      `json:"worker_heap_mb,omitempty"`
	HybridHeapMB int      `json:"hybrid_heap_mb,omitempty"`
	ExtraOptions []string `json:"extra_options,omitempty"`
}

type SessionRuntimeConfig struct {
	DynamicSlot             *bool  `json:"dynamic_slot,omitempty"`
	SlotNum                 *int   `json:"slot_num,omitempty"`
	SlotAllocationStrategy  string `json:"slot_allocation_strategy,omitempty"`
	JobScheduleStrategy     string `json:"job_schedule_strategy,omitempty"`
	HistoryJobExpireMinutes *int   `json:"history_job_expire_minutes,omitempty"`
	ScheduledDeletionEnable *bool  `json:"scheduled_deletion_enable,omitempty"`
	JobLogMode              string `json:"job_log_mode,omitempty"`
}

type SessionStorageSpec struct {
	Enabled     bool              `json:"enabled"`
	StorageType string            `json:"storage_type"`
	Namespace   string            `json:"namespace,omitempty"`
	Endpoint    string            `json:"endpoint,omitempty"`
	Bucket      string            `json:"bucket,omitempty"`
	AccessKey   string            `json:"access_key,omitempty"`
	SecretKey   string            `json:"secret_key,omitempty"`
	Extra       map[string]string `json:"extra,omitempty"`
}

func (c *SessionConfig) IsHybrid() bool {
	return c.DeploymentMode == "hybrid"
}

type ExtraMount struct {
	Name      string            `json:"name"`
	Kind      string            `json:"kind"`
	Source    string            `json:"source"`
	MountPath string            `json:"mount_path"`
	ReadOnly  bool              `json:"read_only"`
	Env       map[string]string `json:"env,omitempty"`
}

func (c *SessionConfig) ApplyDefaults() {
	if c.Namespace == "" {
		c.Namespace = "default"
	}
	if c.ManagementSource == "" {
		c.ManagementSource = ManagementSourceAdopted
	}
	if c.AccessMode == "" {
		c.AccessMode = AccessModeInCluster
	}
	if c.ImagePullPolicy == "" {
		c.ImagePullPolicy = "IfNotPresent"
	}
	if c.MasterWorkloadKind == "" {
		c.MasterWorkloadKind = "StatefulSet"
	}
	if c.WorkerWorkloadKind == "" {
		c.WorkerWorkloadKind = "StatefulSet"
	}
	if c.MasterReplicas <= 0 {
		c.MasterReplicas = 1
	}
	if c.WorkerReplicas <= 0 {
		c.WorkerReplicas = 2
	}
	if c.MasterHTTPPort <= 0 {
		c.MasterHTTPPort = 8080
	}
	if c.HazelcastPort <= 0 {
		c.HazelcastPort = 5801
	}
	if c.MetricsPort <= 0 {
		c.MetricsPort = c.MasterHTTPPort
	}
	if c.MetricsPath == "" {
		c.MetricsPath = "/metrics"
	}
	if c.JavaProxy.Mode == "" {
		c.JavaProxy.Mode = JavaProxyModeManaged
	}
	if c.JavaProxy.Port <= 0 {
		c.JavaProxy.Port = 18080
	}
	if c.JavaProxy.JVMOpts == "" {
		c.JavaProxy.JVMOpts = "-Xms64m -Xmx512m"
	}
}

func (c *SessionConfig) EffectiveMetricsPort() int {
	if c == nil {
		return 8080
	}
	httpPort := c.MasterHTTPPort
	if httpPort <= 0 {
		httpPort = 8080
	}
	if c.MetricsPort <= 0 {
		return httpPort
	}
	if c.ManagementSource == ManagementSourceSTXDeployed && httpPort != 8080 && c.MetricsPort == 8080 {
		return httpPort
	}
	return c.MetricsPort
}

func (c *SessionConfig) EffectiveMetricsPortForRole(role string) int {
	if c != nil && strings.EqualFold(strings.TrimSpace(role), "worker") && c.WorkerMetricsPort > 0 {
		return c.WorkerMetricsPort
	}
	return c.EffectiveMetricsPort()
}

func (c *SessionConfig) EffectiveNodeSelectorForRole(role string) map[string]string {
	if c == nil {
		return nil
	}
	merged := map[string]string{}
	for k, v := range NormalizeNodeSelector(c.NodeSelector) {
		merged[k] = v
	}
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "master":
		for k, v := range NormalizeNodeSelector(c.MasterNodeSelector) {
			merged[k] = v
		}
	case "worker":
		for k, v := range NormalizeNodeSelector(c.WorkerNodeSelector) {
			merged[k] = v
		}
	}
	if len(merged) == 0 {
		return nil
	}
	return merged
}

func (c *SessionConfig) EffectiveTolerationSpecsForRole(role string) []Toleration {
	if c == nil {
		return nil
	}
	combined := make([]Toleration, 0, len(c.Tolerations)+len(c.MasterTolerations)+len(c.WorkerTolerations))
	combined = append(combined, c.Tolerations...)
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "master":
		combined = append(combined, c.MasterTolerations...)
	case "worker":
		combined = append(combined, c.WorkerTolerations...)
	}
	return NormalizeTolerations(combined)
}

func (c *SessionConfig) EffectiveTolerationsForRole(role string) []corev1.Toleration {
	return ToCoreTolerations(c.EffectiveTolerationSpecsForRole(role))
}

func (c *SessionConfig) Validate() error {
	for _, port := range []struct {
		name  string
		value int
	}{
		{"hazelcast_port", c.HazelcastPort},
		{"master_http_port", c.MasterHTTPPort},
	} {
		if port.value < 1 || port.value > 65535 {
			return fmt.Errorf("k8s: %s must be in range 1-65535, got %d", port.name, port.value)
		}
	}
	if c.WorkerMetricsPort < 0 || c.WorkerMetricsPort > 65535 {
		return fmt.Errorf("k8s: worker_metrics_port must be in range 1-65535, got %d", c.WorkerMetricsPort)
	}
	if c.HazelcastPort == c.MasterHTTPPort {
		return fmt.Errorf("k8s: hazelcast_port and master_http_port must differ, both are %d", c.HazelcastPort)
	}
	if c.HostID == 0 {
		return fmt.Errorf("k8s: host_id is required")
	}
	switch c.ManagementSource {
	case ManagementSourceAdopted, ManagementSourceSTXDeployed:
	default:
		return fmt.Errorf("k8s: unsupported management_source %q", c.ManagementSource)
	}
	if c.ManagementSource == ManagementSourceSTXDeployed && strings.TrimSpace(c.Image) == "" {
		return fmt.Errorf("k8s: image is required")
	}
	switch c.AccessMode {
	case AccessModeInCluster, AccessModeExternal:
	default:
		return fmt.Errorf("k8s: unsupported access_mode %q", c.AccessMode)
	}
	if c.AccessMode == AccessModeExternal &&
		c.ManagementSource == ManagementSourceAdopted &&
		strings.TrimSpace(c.ExternalBaseURL) == "" &&
		c.MasterNodePort == 0 &&
		strings.TrimSpace(c.MasterServiceName) == "" &&
		strings.TrimSpace(c.ClusterServiceName) == "" {
		return fmt.Errorf("k8s: external_base_url, master_node_port, or a NodePort master_service_name is required when access_mode is external for adopted clusters")
	}
	if c.MasterNodePort != 0 && (c.MasterNodePort < 30000 || c.MasterNodePort > 32767) {
		return fmt.Errorf("k8s: master_node_port must be 0 (auto) or in range 30000-32767, got %d", c.MasterNodePort)
	}
	switch c.JavaProxy.Mode {
	case JavaProxyModeManaged, JavaProxyModeReuseCluster, JavaProxyModeExternal, JavaProxyModeDisabled:
	default:
		return fmt.Errorf("k8s: unsupported java_proxy.mode %q", c.JavaProxy.Mode)
	}
	if c.JavaProxy.Port < 1 || c.JavaProxy.Port > 65535 {
		return fmt.Errorf("k8s: java_proxy.port must be in range 1-65535, got %d", c.JavaProxy.Port)
	}
	if c.JavaProxy.NodePort != 0 && (c.JavaProxy.NodePort < 30000 || c.JavaProxy.NodePort > 32767) {
		return fmt.Errorf("k8s: java_proxy.node_port must be 0 (auto) or in range 30000-32767, got %d", c.JavaProxy.NodePort)
	}
	if err := ValidateNodeSelectorMap(c.NodeSelector, "node_selector"); err != nil {
		return err
	}
	if err := ValidateNodeSelectorMap(c.MasterNodeSelector, "master_node_selector"); err != nil {
		return err
	}
	if err := ValidateNodeSelectorMap(c.WorkerNodeSelector, "worker_node_selector"); err != nil {
		return err
	}
	for _, tol := range c.Tolerations {
		if err := ValidateTolerationSpec(tol, "tolerations"); err != nil {
			return err
		}
	}
	for _, tol := range c.MasterTolerations {
		if err := ValidateTolerationSpec(tol, "master_tolerations"); err != nil {
			return err
		}
	}
	for _, tol := range c.WorkerTolerations {
		if err := ValidateTolerationSpec(tol, "worker_tolerations"); err != nil {
			return err
		}
	}
	return nil
}

func ParseSessionConfig(raw interface{}) (*SessionConfig, error) {
	cfg := &SessionConfig{}
	if raw == nil {
		cfg.ApplyDefaults()
		return cfg, nil
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return nil, fmt.Errorf("k8s: invalid kubernetes config: %w", err)
	}
	if err := json.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("k8s: invalid kubernetes config: %w", err)
	}
	cfg.ApplyDefaults()
	return cfg, nil
}
