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
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/util/retry"
)

const (
	AppLabelApplicationID    = "seatunnel.apache.org/application-id"
	AppLabelRole             = "seatunnel.apache.org/role"
	AppCanceledAnnotationKey = "stx.seatunnel.apache.org/canceled"
	AppRoleMaster            = "master"
	AppRoleWorker            = "worker"
	AppRoleConfiguration     = "configuration"

	AppFormatVersion        = "V1"
	AppContainerName        = "seatunnel"
	AppMainClass            = "org.apache.seatunnel.resource.kubernetes.cli.SeatunnelKubernetesApplicationCli"
	AppSpecEnvName          = "SEATUNNEL_APPLICATION_SPECIFICATION"
	AppMasterHostEnvName    = "SEATUNNEL_APPLICATION_MASTER_HOST"
	AppSeatunnelHomeEnvName = "SEATUNNEL_HOME"

	AppSeatunnelHomeDefault = "/opt/seatunnel"
	AppCheckpointDirDefault = "/opt/seatunnel/checkpoints"
	AppSecretDirDefault     = "/etc/seatunnel-secrets/application"

	AppJobConfigKey          = "job.conf"
	AppSeatunnelConfigFile   = "config/seatunnel.yaml"
	AppLog4jConfigFile       = "log4j2_client.properties"
	AppJVMOptionsFile        = "jvm_options"
	AppMasterJVMOptionsFile  = "jvm_master_options"
	AppWorkerJVMOptionsFile  = "jvm_worker_options"
	AppOptionDisabled        = "disabled"
	AppSecretVolumeName      = "application"
	AppConfigVolumePrefix    = "seatunnel-config"
	AppCheckpointVolumeName  = "checkpoints"
	AppHazelcastPortName     = "hazelcast"
	AppHTTPPortName          = "http"
	AppRestServiceSuffix     = "rest"
	AppSecretDefaultMode     = int32(0400)
	AppTerminationGraceSecs  = int64(120)
	AppMaxSpecEncodedLen     = 96 * 1024
	AppStartupProbePeriodSec = int32(5)
	AppProbePeriodSec        = int32(10)
	AppProbeTimeoutSec       = int32(2)
	AppProbeFailureThreshold = int32(3)

	AppLabelSTXTemplateID    = "stx.seatunnel.apache.org/template-id"
	AppLabelSTXJobInstanceID = "stx.seatunnel.apache.org/sync-job-id"

	AppTemplateRuntimeConfigMapPrefix = "stx-app-runtime-"
	AppComponentRuntimeConfig         = "application-runtime-config"
)

var AppMandatoryJVMModuleFlags = []string{
	"--add-opens=java.base/java.lang=ALL-UNNAMED",
	"--add-opens=java.base/java.net=ALL-UNNAMED",
	"--add-opens=java.base/java.nio=ALL-UNNAMED",
	"--add-opens=java.base/java.util=ALL-UNNAMED",
	"--add-opens=java.base/sun.nio.ch=ALL-UNNAMED",
	"--add-exports=java.security.jgss/sun.security.krb5=ALL-UNNAMED",
}

type ConfigSourceMode string

const (
	ConfigSourceImageDefault ConfigSourceMode = "image_default"
	ConfigSourceExternalRef  ConfigSourceMode = "external_ref"
	ConfigSourceSTXManaged   ConfigSourceMode = "stx_managed"
)

type ApplicationConfigSource struct {
	Mode          ConfigSourceMode  `json:"mode"`
	ConfigMapName string            `json:"configmap_name,omitempty"`
	Files         []string          `json:"files,omitempty"`
	MountPaths    map[string]string `json:"mount_paths,omitempty"`
}

type ApplicationConfigMapEntry struct {
	Entry      string            `json:"entry"`
	Ref        string            `json:"ref,omitempty"`
	Name       string            `json:"name,omitempty"`
	Data       map[string]string `json:"data,omitempty"`
	MountPaths map[string]string `json:"mount_paths,omitempty"`
}

func (e *ApplicationConfigMapEntry) UnmarshalJSON(data []byte) error {
	type alias ApplicationConfigMapEntry
	var aux struct {
		alias
		EntryName string `json:"entry_name,omitempty"`
	}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	*e = ApplicationConfigMapEntry(aux.alias)
	if strings.TrimSpace(e.Entry) == "" && strings.TrimSpace(aux.EntryName) != "" {
		e.Entry = strings.TrimSpace(aux.EntryName)
	}
	return nil
}

type ApplicationToleration struct {
	Key      string `json:"key"`
	Operator string `json:"operator,omitempty"`
	Value    string `json:"value,omitempty"`
	Effect   string `json:"effect,omitempty"`
}

type ApplicationEnvVar struct {
	Name         string `json:"name"`
	Value        string `json:"value,omitempty"`
	SecretRef    string `json:"secret_ref,omitempty"`
	ConfigMapRef string `json:"configmap_ref,omitempty"`
	Key          string `json:"key,omitempty"`
}

type ApplicationEnvFrom struct {
	Source string `json:"source"`
	Name   string `json:"name"`
}

type ApplicationTemplateConfig struct {
	HostID          uint       `json:"host_id"`
	Namespace       string     `json:"namespace"`
	AccessMode      AccessMode `json:"access_mode"`
	ExternalBaseURL string     `json:"external_base_url,omitempty"`
	STXCallbackURL  string     `json:"stx_callback_url,omitempty"`

	Version           string   `json:"version,omitempty"`
	Image             string   `json:"image"`
	ImagePullPolicy   string   `json:"image_pull_policy"`
	ImagePullStrategy string   `json:"image_pull_strategy,omitempty"`
	ImagePullSecrets  []string `json:"image_pull_secrets,omitempty"`

	ServiceAccount string `json:"service_account"`

	SeatunnelHome       string `json:"seatunnel_home,omitempty"`
	CheckpointDirectory string `json:"checkpoint_directory,omitempty"`
	SecretDirectory     string `json:"secret_directory,omitempty"`
	CheckpointPVC       string `json:"checkpoint_pvc,omitempty"`

	MasterMemoryMB        int   `json:"master_memory_mb"`
	MasterCPUCores        int   `json:"master_cpu_cores"`
	MasterPort            int   `json:"master_port"`
	MasterHTTPPort        *int  `json:"master_http_port,omitempty"`
	EnableHazelcastRestV1 *bool `json:"enable_hazelcast_rest_v1,omitempty"`
	ExposeMasterNodePort  *bool `json:"expose_master_node_port,omitempty"`

	WorkerCount    int `json:"worker_count"`
	WorkerMemoryMB int `json:"worker_memory_mb"`
	WorkerCPUCores int `json:"worker_cpu_cores"`
	WorkerSlots    int `json:"worker_slots"`

	StartupTimeoutMillis  int64  `json:"startup_timeout_millis"`
	RetentionSeconds      int    `json:"retention_seconds"`
	ActiveDeadlineSeconds *int64 `json:"active_deadline_seconds,omitempty"`

	ConfigSource          ApplicationConfigSource     `json:"config_source"`
	ExtraConfigMaps       []ApplicationConfigMapEntry `json:"extra_configmaps,omitempty"`
	SecretRef             string                      `json:"secret_ref,omitempty"`
	ExtraSecretData       map[string]string           `json:"extra_secret_data,omitempty"`
	SeatunnelConfigFile   string                      `json:"seatunnel_config_file,omitempty"`
	Log4jConfigFile       string                      `json:"log4j_config_file,omitempty"`
	MasterHazelcastConfig string                      `json:"master_hazelcast_config,omitempty"`
	WorkerHazelcastConfig string                      `json:"worker_hazelcast_config,omitempty"`
	JVMOptionsFile        string                      `json:"jvm_options_file,omitempty"`
	MasterJVMOptionsFile  string                      `json:"master_jvm_options_file,omitempty"`
	WorkerJVMOptionsFile  string                      `json:"worker_jvm_options_file,omitempty"`

	MasterLabels       map[string]string       `json:"master_labels,omitempty"`
	WorkerLabels       map[string]string       `json:"worker_labels,omitempty"`
	MasterAnnotations  map[string]string       `json:"master_annotations,omitempty"`
	WorkerAnnotations  map[string]string       `json:"worker_annotations,omitempty"`
	MasterNodeSelector map[string]string       `json:"master_node_selector,omitempty"`
	WorkerNodeSelector map[string]string       `json:"worker_node_selector,omitempty"`
	MasterTolerations  []ApplicationToleration `json:"master_tolerations,omitempty"`
	WorkerTolerations  []ApplicationToleration `json:"worker_tolerations,omitempty"`

	Env     []ApplicationEnvVar  `json:"env,omitempty"`
	EnvFrom []ApplicationEnvFrom `json:"env_from,omitempty"`

	JavaProxy JavaProxyConfig `json:"java_proxy"`

	EphemeralRetentionHours int `json:"ephemeral_retention_hours,omitempty"`
}

type ApplicationJobOverrides struct {
	WorkerCount           *int                    `json:"worker_count,omitempty"`
	WorkerMemoryMB        *int                    `json:"worker_memory_mb,omitempty"`
	WorkerCPUCores        *int                    `json:"worker_cpu_cores,omitempty"`
	WorkerSlots           *int                    `json:"worker_slots,omitempty"`
	MasterMemoryMB        *int                    `json:"master_memory_mb,omitempty"`
	MasterCPUCores        *int                    `json:"master_cpu_cores,omitempty"`
	MasterHTTPPort        *int                    `json:"master_http_port,omitempty"`
	StartupTimeoutMillis  *int64                  `json:"startup_timeout_millis,omitempty"`
	RetentionSeconds      *int                    `json:"retention_seconds,omitempty"`
	ActiveDeadlineSeconds *int64                  `json:"active_deadline_seconds,omitempty"`
	NodeSelector          map[string]string       `json:"node_selector,omitempty"`
	MasterNodeSelector    map[string]string       `json:"master_node_selector,omitempty"`
	WorkerNodeSelector    map[string]string       `json:"worker_node_selector,omitempty"`
	Tolerations           []ApplicationToleration `json:"tolerations,omitempty"`
	Env                   []ApplicationEnvVar     `json:"env,omitempty"`
}

func parseSemverCore(raw string) (major, minor, patch int, ok bool) {
	v := strings.TrimPrefix(strings.TrimSpace(raw), "v")
	if v == "" {
		return 0, 0, 0, false
	}
	if idx := strings.IndexAny(v, "-+"); idx >= 0 {
		v = v[:idx]
	}
	parts := strings.Split(v, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return 0, 0, 0, false
	}
	maj, err := strconv.Atoi(parts[0])
	if err != nil || maj < 0 {
		return 0, 0, 0, false
	}
	min, err := strconv.Atoi(parts[1])
	if err != nil || min < 0 {
		return 0, 0, 0, false
	}
	pat := 0
	if len(parts) == 3 {
		p, err := strconv.Atoi(parts[2])
		if err != nil || p < 0 {
			return 0, 0, 0, false
		}
		pat = p
	}
	return maj, min, pat, true
}

func SupportsAppMasterHTTPV2(version string) bool {
	maj, min, pat, ok := parseSemverCore(version)
	if !ok {
		return false
	}
	return maj > 3 || (maj == 3 && (min > 1 || (min == 1 && pat > 0)))
}

func DefaultAppMasterHTTPPort(version, image string) int {
	effective := strings.TrimSpace(version)
	if effective == "" {
		effective = imageTagVersionString(image)
	}
	if SupportsAppMasterHTTPV2(effective) {
		return 8080
	}
	return 0
}

func DefaultAppEnableHazelcastRestV1(version, image string) bool {
	effective := strings.TrimSpace(version)
	if effective == "" {
		effective = imageTagVersionString(image)
	}
	return !SupportsAppMasterHTTPV2(effective)
}

func DefaultAppExposeMasterNodePort(accessMode string) bool {
	return strings.EqualFold(strings.TrimSpace(accessMode), string(AccessModeExternal))
}

func EffectiveExposeMasterNodePort(c *ApplicationTemplateConfig) bool {
	if c == nil {
		return false
	}
	if c.ExposeMasterNodePort != nil {
		return *c.ExposeMasterNodePort
	}
	return DefaultAppExposeMasterNodePort(string(c.AccessMode))
}

func (c *ApplicationTemplateConfig) EffectiveExposeMasterNodePort() bool {
	return EffectiveExposeMasterNodePort(c)
}

func (c *ApplicationTemplateConfig) EffectiveVersion() string {
	if c == nil {
		return ""
	}
	if v := strings.TrimSpace(c.Version); v != "" {
		return v
	}
	return imageTagVersionString(c.Image)
}

func (c *ApplicationTemplateConfig) EffectiveEnableHazelcastRestV1(version string) bool {
	if c == nil {
		return false
	}
	if c.EnableHazelcastRestV1 != nil {
		return *c.EnableHazelcastRestV1
	}
	effective := strings.TrimSpace(version)
	if effective == "" {
		effective = strings.TrimSpace(c.Version)
	}
	return DefaultAppEnableHazelcastRestV1(effective, c.Image)
}

func ApplicationRestNodePortServiceName(appID string) string {
	trimmed := strings.TrimSpace(appID)
	if trimmed == "" {
		return ""
	}
	if len(trimmed)+1+len(AppRestServiceSuffix) <= 63 {
		return trimmed + "-" + AppRestServiceSuffix
	}
	return companionConfigMapName(trimmed, AppRestServiceSuffix)
}

func (c *ApplicationTemplateConfig) ResolveRestNodePortTarget() (targetPort int, portName string, apiMode string, enabled bool) {
	if c == nil || c.AccessMode != AccessModeExternal || !EffectiveExposeMasterNodePort(c) {
		return 0, "", "", false
	}
	version := c.EffectiveVersion()
	if SupportsAppMasterHTTPV2(version) {
		httpPort := 8080
		if c.MasterHTTPPort != nil {
			httpPort = *c.MasterHTTPPort
		}
		if httpPort > 0 {
			return httpPort, AppHTTPPortName, "v2", true
		}
	}
	if c.EffectiveEnableHazelcastRestV1(version) {
		masterPort := c.MasterPort
		if masterPort <= 0 {
			masterPort = 5801
		}
		return masterPort, AppHazelcastPortName, "v1", true
	}
	return 0, "", "", false
}

func ManagedAppConfigMapName(clusterCode string) string {
	code := strings.TrimSpace(clusterCode)
	if code == "" {
		code = "seatunnel"
	}
	return "stx-app-cfg-" + code
}

func TemplateRuntimeConfigMapName(clusterCode string) string {
	code := strings.ToLower(strings.TrimSpace(clusterCode))
	code = reNonDNSLabelChar.ReplaceAllString(code, "-")
	code = reEdgeHyphens.ReplaceAllString(code, "")
	if code == "" {
		code = "seatunnel"
	}
	maxCodeLen := 63 - len(AppTemplateRuntimeConfigMapPrefix)
	if len(code) > maxCodeLen {
		code = reTrailingHyphens.ReplaceAllString(code[:maxCodeLen], "")
		if code == "" {
			code = "seatunnel"
		}
	}
	return AppTemplateRuntimeConfigMapPrefix + code
}

func (c *ApplicationTemplateConfig) ApplyDefaults() {
	if strings.TrimSpace(c.Namespace) == "" {
		c.Namespace = "default"
	}
	if c.AccessMode == "" {
		c.AccessMode = AccessModeInCluster
	}
	if strings.TrimSpace(c.ImagePullPolicy) == "" {
		c.ImagePullPolicy = "IfNotPresent"
	}
	if strings.TrimSpace(c.SeatunnelHome) == "" {
		c.SeatunnelHome = AppSeatunnelHomeDefault
	}
	if strings.TrimSpace(c.CheckpointDirectory) == "" {
		c.CheckpointDirectory = AppCheckpointDirDefault
	}
	if strings.TrimSpace(c.SecretDirectory) == "" {
		c.SecretDirectory = AppSecretDirDefault
	}
	if c.MasterMemoryMB <= 0 {
		c.MasterMemoryMB = 1024
	}
	if c.MasterCPUCores <= 0 {
		c.MasterCPUCores = 1
	}
	if c.MasterPort <= 0 {
		c.MasterPort = 5801
	}
	if c.MasterHTTPPort == nil {
		defaultHTTP := DefaultAppMasterHTTPPort(c.Version, c.Image)
		c.MasterHTTPPort = &defaultHTTP
	}
	if c.EnableHazelcastRestV1 == nil {
		defaultRestV1 := DefaultAppEnableHazelcastRestV1(c.Version, c.Image)
		c.EnableHazelcastRestV1 = &defaultRestV1
	}
	if c.ExposeMasterNodePort == nil {
		defaultExpose := DefaultAppExposeMasterNodePort(string(c.AccessMode))
		c.ExposeMasterNodePort = &defaultExpose
	}
	if c.WorkerCount <= 0 {
		c.WorkerCount = 1
	}
	if c.WorkerMemoryMB <= 0 {
		c.WorkerMemoryMB = 1024
	}
	if c.WorkerCPUCores <= 0 {
		c.WorkerCPUCores = 1
	}
	if c.WorkerSlots <= 0 {
		c.WorkerSlots = 2
	}
	if c.StartupTimeoutMillis <= 0 {
		c.StartupTimeoutMillis = 120000
	}
	if c.RetentionSeconds <= 0 {
		c.RetentionSeconds = 86400
	}
	if c.ConfigSource.Mode == "" {
		c.ConfigSource.Mode = ConfigSourceImageDefault
	}
	if strings.TrimSpace(c.SeatunnelConfigFile) == "" {
		c.SeatunnelConfigFile = AppSeatunnelConfigFile
	}
	if strings.TrimSpace(c.Log4jConfigFile) == "" {
		c.Log4jConfigFile = AppLog4jConfigFile
	}
	if strings.TrimSpace(c.JVMOptionsFile) == "" {
		c.JVMOptionsFile = AppJVMOptionsFile
	}
	if strings.TrimSpace(c.MasterJVMOptionsFile) == "" {
		c.MasterJVMOptionsFile = AppMasterJVMOptionsFile
	}
	if strings.TrimSpace(c.WorkerJVMOptionsFile) == "" {
		c.WorkerJVMOptionsFile = AppWorkerJVMOptionsFile
	}
	if c.JavaProxy.Mode == "" {
		c.JavaProxy.Mode = JavaProxyModeManaged
	}
	if c.JavaProxy.Port <= 0 {
		c.JavaProxy.Port = 18080
	}
	if strings.TrimSpace(c.JavaProxy.JVMOpts) == "" {
		c.JavaProxy.JVMOpts = "-Xms64m -Xmx512m"
	}
	if c.EphemeralRetentionHours <= 0 {
		c.EphemeralRetentionHours = 24
	}
}

const appCompanionConfigMapEntry = "stx-runtime"

var (
	reNonDNSLabelChar = regexp.MustCompile(`[^a-z0-9-]`)
	reEdgeHyphens     = regexp.MustCompile(`^-+|-+$`)
	reTrailingHyphens = regexp.MustCompile(`-+$`)
	reEnvVarName      = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	reDataKey         = regexp.MustCompile(`^[-._a-zA-Z0-9]+$`)
	reConfigMapEntry  = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)
)

func (c *ApplicationTemplateConfig) Validate() error {
	if c.HostID == 0 {
		return fmt.Errorf("k8s: host_id is required")
	}
	if strings.TrimSpace(c.Namespace) == "" {
		return fmt.Errorf("k8s: namespace is required")
	}
	if strings.TrimSpace(c.Image) == "" {
		return fmt.Errorf("k8s: image is required")
	}
	if strings.TrimSpace(c.ServiceAccount) == "" {
		return fmt.Errorf("k8s: service_account is required for kubernetes application mode")
	}
	switch c.ImagePullPolicy {
	case "Always", "IfNotPresent", "Never":
	default:
		return fmt.Errorf("k8s: kubernetes.image-pull-policy must be Always, IfNotPresent or Never, got %q", c.ImagePullPolicy)
	}
	switch c.AccessMode {
	case AccessModeInCluster, AccessModeExternal:
	default:
		return fmt.Errorf("k8s: unsupported access_mode %q", c.AccessMode)
	}
	if c.MasterPort < 1 || c.MasterPort > 65535 {
		return fmt.Errorf("k8s: master_port must be in range 1-65535, got %d", c.MasterPort)
	}
	if c.MasterHTTPPort != nil && *c.MasterHTTPPort != 0 {
		if *c.MasterHTTPPort < 1 || *c.MasterHTTPPort > 65535 {
			return fmt.Errorf("k8s: master_http_port must be in range 1-65535, got %d", *c.MasterHTTPPort)
		}
		if *c.MasterHTTPPort == c.MasterPort {
			return fmt.Errorf("k8s: master_port and master_http_port must differ, both are %d", c.MasterPort)
		}
	}
	if c.MasterMemoryMB < 256 || c.WorkerMemoryMB < 256 {
		return fmt.Errorf("k8s: master_memory_mb and worker_memory_mb must be at least 256")
	}
	if c.MasterCPUCores < 1 || c.WorkerCPUCores < 1 {
		return fmt.Errorf("k8s: master_cpu_cores and worker_cpu_cores must be at least 1")
	}
	if c.WorkerCount < 1 || c.WorkerSlots < 1 {
		return fmt.Errorf("k8s: worker_count and worker_slots must be at least 1")
	}
	if c.RetentionSeconds < 1 {
		return fmt.Errorf("k8s: retention_seconds must be positive")
	}
	if c.ActiveDeadlineSeconds != nil && *c.ActiveDeadlineSeconds < 1 {
		return fmt.Errorf("k8s: active_deadline_seconds must be positive")
	}
	for _, pathField := range []struct{ name, val string }{
		{"seatunnel_home", c.SeatunnelHome},
		{"checkpoint_directory", c.CheckpointDirectory},
		{"secret_directory", c.SecretDirectory},
	} {
		if !strings.HasPrefix(pathField.val, "/") || strings.Contains(pathField.val, ":") {
			return fmt.Errorf("k8s: %s must be an absolute path without ':'", pathField.name)
		}
	}
	switch c.ConfigSource.Mode {
	case ConfigSourceImageDefault:
	case ConfigSourceExternalRef:
		if strings.TrimSpace(c.ConfigSource.ConfigMapName) == "" {
			return fmt.Errorf("k8s: config_source.configmap_name is required when mode is external_ref")
		}
	case ConfigSourceSTXManaged:
	default:
		return fmt.Errorf("k8s: unsupported config_source.mode %q", c.ConfigSource.Mode)
	}
	if err := validateOwnershipLabels(c.MasterLabels, "master_labels"); err != nil {
		return err
	}
	if err := validateOwnershipLabels(c.WorkerLabels, "worker_labels"); err != nil {
		return err
	}
	for _, tol := range append(append([]ApplicationToleration{}, c.MasterTolerations...), c.WorkerTolerations...) {
		if err := validateToleration(tol); err != nil {
			return err
		}
	}
	for _, env := range c.Env {
		if err := validateApplicationEnvVar(env); err != nil {
			return err
		}
	}
	if _, err := normalizeApplicationEnvFrom(c.EnvFrom); err != nil {
		return err
	}
	if err := validateApplicationSecretConfig(c.SecretRef, c.ExtraSecretData); err != nil {
		return err
	}
	if err := validateExtraConfigMaps(c); err != nil {
		return err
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
	return nil
}

func validateOwnershipLabels(labels map[string]string, field string) error {
	if _, bad := labels[AppLabelApplicationID]; bad {
		return fmt.Errorf("k8s: %s must not override %s", field, AppLabelApplicationID)
	}
	if _, bad := labels[AppLabelRole]; bad {
		return fmt.Errorf("k8s: %s must not override %s", field, AppLabelRole)
	}
	return nil
}

func cutCaseInsensitivePrefix(s, prefix string) (string, bool) {
	if len(s) < len(prefix) || !strings.EqualFold(s[:len(prefix)], prefix) {
		return s, false
	}
	return s[len(prefix):], true
}

func parseEnvRefPair(raw string, strictKey bool) (string, string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", "", false
	}
	sep := "/"
	if !strings.Contains(trimmed, "/") && strings.Contains(trimmed, ":") {
		sep = ":"
	}
	ref, key, found := strings.Cut(trimmed, sep)
	ref = strings.TrimSpace(ref)
	key = strings.TrimSpace(key)
	if !found || ref == "" || key == "" {
		return "", "", false
	}
	if strictKey && !reDataKey.MatchString(key) {
		return "", "", false
	}
	return ref, key, true
}

func normalizeApplicationEnvVar(env ApplicationEnvVar) ApplicationEnvVar {
	out := ApplicationEnvVar{
		Name:         strings.TrimSpace(env.Name),
		Value:        env.Value,
		SecretRef:    strings.TrimSpace(env.SecretRef),
		ConfigMapRef: strings.TrimSpace(env.ConfigMapRef),
		Key:          strings.TrimSpace(env.Key),
	}
	if out.SecretRef != "" {
		stripped, _ := cutCaseInsensitivePrefix(out.SecretRef, "secret:")
		if out.Key == "" {
			if ref, key, ok := parseEnvRefPair(stripped, false); ok {
				out.SecretRef = ref
				out.Key = key
			} else {
				out.SecretRef = strings.TrimSpace(stripped)
			}
		} else {
			out.SecretRef = strings.TrimSpace(stripped)
		}
		out.Value = ""
		return out
	}
	if out.ConfigMapRef != "" {
		stripped, _ := cutCaseInsensitivePrefix(out.ConfigMapRef, "configmap:")
		if out.Key == "" {
			if ref, key, ok := parseEnvRefPair(stripped, false); ok {
				out.ConfigMapRef = ref
				out.Key = key
			} else {
				out.ConfigMapRef = strings.TrimSpace(stripped)
			}
		} else {
			out.ConfigMapRef = strings.TrimSpace(stripped)
		}
		out.Value = ""
		return out
	}
	trimmedVal := strings.TrimSpace(out.Value)
	if rest, ok := cutCaseInsensitivePrefix(trimmedVal, "secret:"); ok {
		if ref, key, parsed := parseEnvRefPair(rest, true); parsed {
			out.SecretRef = ref
			out.Key = key
			out.Value = ""
			return out
		}
	}
	if rest, ok := cutCaseInsensitivePrefix(trimmedVal, "configmap:"); ok {
		if ref, key, parsed := parseEnvRefPair(rest, true); parsed {
			out.ConfigMapRef = ref
			out.Key = key
			out.Value = ""
			return out
		}
	}
	return out
}

func validateApplicationEnvVar(env ApplicationEnvVar) error {
	if strings.TrimSpace(env.SecretRef) != "" && strings.TrimSpace(env.ConfigMapRef) != "" {
		return fmt.Errorf("k8s: env %q cannot set both secret_ref and configmap_ref", strings.TrimSpace(env.Name))
	}
	norm := normalizeApplicationEnvVar(env)
	if !reEnvVarName.MatchString(norm.Name) {
		return fmt.Errorf("k8s: invalid env var name %q", env.Name)
	}
	if norm.Name == AppSpecEnvName {
		return fmt.Errorf("k8s: env must not override %s", AppSpecEnvName)
	}
	if norm.SecretRef != "" && norm.Key == "" {
		return fmt.Errorf("k8s: env %q secret_ref requires a non-empty key", norm.Name)
	}
	if norm.ConfigMapRef != "" && norm.Key == "" {
		return fmt.Errorf("k8s: env %q configmap_ref requires a non-empty key", norm.Name)
	}
	return nil
}

func normalizeApplicationEnvFrom(items []ApplicationEnvFrom) ([]ApplicationEnvFrom, error) {
	if len(items) == 0 {
		return nil, nil
	}
	var secretName, configMapName string
	out := make([]ApplicationEnvFrom, 0, 2)
	for _, item := range items {
		src := strings.ToLower(strings.TrimSpace(item.Source))
		name := strings.TrimSpace(item.Name)
		if name == "" {
			return nil, fmt.Errorf("k8s: env_from name is required")
		}
		switch src {
		case "secret":
			if secretName != "" {
				if secretName == name {
					continue
				}
				return nil, fmt.Errorf("k8s: env_from supports at most one secret source (got %q and %q)", secretName, name)
			}
			secretName = name
			out = append(out, ApplicationEnvFrom{Source: "secret", Name: name})
		case "configmap":
			if configMapName != "" {
				if configMapName == name {
					continue
				}
				return nil, fmt.Errorf("k8s: env_from supports at most one configmap source (got %q and %q)", configMapName, name)
			}
			configMapName = name
			out = append(out, ApplicationEnvFrom{Source: "configmap", Name: name})
		default:
			return nil, fmt.Errorf("k8s: env_from source must be secret or configmap, got %q", item.Source)
		}
	}
	return out, nil
}

func validateApplicationSecretConfig(secretRef string, extraSecretData map[string]string) error {
	if strings.TrimSpace(secretRef) != "" && len(extraSecretData) > 0 {
		return fmt.Errorf("k8s: secret_ref and extra_secret_data cannot be used together")
	}
	for k := range extraSecretData {
		if !reDataKey.MatchString(k) {
			return fmt.Errorf("k8s: invalid extra_secret_data key %q", k)
		}
		if k == AppJobConfigKey {
			return fmt.Errorf("k8s: extra_secret_data must not override %s", AppJobConfigKey)
		}
	}
	return nil
}

func resolveExtraConfigMapMounts(seatunnelHome string, entry ApplicationConfigMapEntry) (map[string]string, error) {
	mounts := make(map[string]string)
	if len(entry.MountPaths) > 0 {
		for rawKey, rawPath := range entry.MountPaths {
			k := strings.TrimSpace(rawKey)
			p := strings.TrimSpace(rawPath)
			if !reDataKey.MatchString(k) {
				return nil, fmt.Errorf("k8s: extra_configmaps[%q] has invalid mount key %q", entry.Entry, rawKey)
			}
			if !strings.HasPrefix(p, "/") || strings.Contains(p, ":") {
				return nil, fmt.Errorf("k8s: extra_configmaps[%q] mount path for %q must be an absolute path without ':'", entry.Entry, k)
			}
			if len(entry.Data) > 0 {
				if _, ok := entry.Data[k]; !ok {
					return nil, fmt.Errorf("k8s: extra_configmaps[%q] mount key %q is not present in data", entry.Entry, k)
				}
			}
			mounts[k] = p
		}
		return mounts, nil
	}
	if len(entry.Data) > 0 {
		for k := range entry.Data {
			mounts[k] = resolveConfigFilePath(seatunnelHome, k)
		}
		return mounts, nil
	}
	return nil, fmt.Errorf("k8s: extra_configmaps[%q] requires mount_paths when ref is set", entry.Entry)
}

func validateExtraConfigMaps(c *ApplicationTemplateConfig) error {
	if len(c.ExtraConfigMaps) == 0 {
		return nil
	}
	seenEntries := make(map[string]bool, len(c.ExtraConfigMaps))
	usedPaths := make(map[string]string)
	if _, baseMounts := resolveMountedConfigMapFiles(c); len(baseMounts) > 0 {
		for _, p := range baseMounts {
			usedPaths[p] = "config_source"
		}
	}
	for _, raw := range c.ExtraConfigMaps {
		entry := strings.TrimSpace(raw.Entry)
		if entry == "" || len(entry) > 63 || !reConfigMapEntry.MatchString(entry) {
			return fmt.Errorf("k8s: invalid extra_configmaps entry name %q", raw.Entry)
		}
		lowerEntry := strings.ToLower(entry)
		if lowerEntry == "runtime" || lowerEntry == appCompanionConfigMapEntry {
			return fmt.Errorf("k8s: extra_configmaps entry name %q is reserved", entry)
		}
		if seenEntries[lowerEntry] {
			return fmt.Errorf("k8s: duplicate extra_configmaps entry %q", entry)
		}
		seenEntries[lowerEntry] = true

		ref := strings.TrimSpace(raw.Ref)
		name := strings.TrimSpace(raw.Name)
		hasData := len(raw.Data) > 0
		if ref == "" && !hasData {
			return fmt.Errorf("k8s: extra_configmaps[%q] requires either ref or data", entry)
		}
		if ref != "" && hasData {
			return fmt.Errorf("k8s: extra_configmaps[%q] cannot set both ref and data", entry)
		}
		if ref != "" && name != "" {
			return fmt.Errorf("k8s: extra_configmaps[%q] cannot set both ref and name", entry)
		}
		for k := range raw.Data {
			if !reDataKey.MatchString(k) {
				return fmt.Errorf("k8s: extra_configmaps[%q] has invalid data key %q", entry, k)
			}
		}
		normalized := raw
		normalized.Entry = entry
		mounts, err := resolveExtraConfigMapMounts(c.SeatunnelHome, normalized)
		if err != nil {
			return err
		}
		for _, p := range mounts {
			if owner, conflict := usedPaths[p]; conflict {
				return fmt.Errorf("k8s: extra_configmaps[%q] mount path %q conflicts with %s", entry, p, owner)
			}
			usedPaths[p] = "extra_configmaps[" + entry + "]"
		}
	}
	return nil
}

func validateToleration(tol ApplicationToleration) error {
	if strings.TrimSpace(tol.Key) == "" {
		return fmt.Errorf("k8s: toleration key must not be empty")
	}
	if tol.Effect != "" {
		switch tol.Effect {
		case "NoSchedule", "PreferNoSchedule", "NoExecute":
		default:
			return fmt.Errorf("k8s: invalid toleration effect %q", tol.Effect)
		}
	}
	return nil
}

func ParseApplicationTemplateConfig(raw interface{}) (*ApplicationTemplateConfig, error) {
	cfg := &ApplicationTemplateConfig{}
	if raw == nil {
		cfg.ApplyDefaults()
		return cfg, nil
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return nil, fmt.Errorf("k8s: invalid kubernetes_application config: %w", err)
	}
	if err := json.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("k8s: invalid kubernetes_application config: %w", err)
	}
	cfg.ApplyDefaults()
	return cfg, nil
}

func (c *ApplicationTemplateConfig) CloneWithOverrides(ov *ApplicationJobOverrides) *ApplicationTemplateConfig {
	data, _ := json.Marshal(c)
	out := &ApplicationTemplateConfig{}
	_ = json.Unmarshal(data, out)
	if ov == nil {
		out.ApplyDefaults()
		return out
	}
	if ov.WorkerCount != nil && *ov.WorkerCount > 0 {
		out.WorkerCount = *ov.WorkerCount
	}
	if ov.WorkerMemoryMB != nil && *ov.WorkerMemoryMB >= 256 {
		out.WorkerMemoryMB = *ov.WorkerMemoryMB
	}
	if ov.WorkerCPUCores != nil && *ov.WorkerCPUCores >= 1 {
		out.WorkerCPUCores = *ov.WorkerCPUCores
	}
	if ov.WorkerSlots != nil && *ov.WorkerSlots >= 1 {
		out.WorkerSlots = *ov.WorkerSlots
	}
	if ov.MasterMemoryMB != nil && *ov.MasterMemoryMB >= 256 {
		out.MasterMemoryMB = *ov.MasterMemoryMB
	}
	if ov.MasterCPUCores != nil && *ov.MasterCPUCores >= 1 {
		out.MasterCPUCores = *ov.MasterCPUCores
	}
	if ov.MasterHTTPPort != nil {
		port := *ov.MasterHTTPPort
		out.MasterHTTPPort = &port
	}
	if ov.StartupTimeoutMillis != nil && *ov.StartupTimeoutMillis > 0 {
		out.StartupTimeoutMillis = *ov.StartupTimeoutMillis
	}
	if ov.RetentionSeconds != nil && *ov.RetentionSeconds > 0 {
		out.RetentionSeconds = *ov.RetentionSeconds
	}
	if ov.ActiveDeadlineSeconds != nil && *ov.ActiveDeadlineSeconds > 0 {
		val := *ov.ActiveDeadlineSeconds
		out.ActiveDeadlineSeconds = &val
	}
	if len(ov.NodeSelector) > 0 {
		out.MasterNodeSelector = mergeStringMap(out.MasterNodeSelector, ov.NodeSelector)
		out.WorkerNodeSelector = mergeStringMap(out.WorkerNodeSelector, ov.NodeSelector)
	}
	if len(ov.MasterNodeSelector) > 0 {
		out.MasterNodeSelector = mergeStringMap(out.MasterNodeSelector, ov.MasterNodeSelector)
	}
	if len(ov.WorkerNodeSelector) > 0 {
		out.WorkerNodeSelector = mergeStringMap(out.WorkerNodeSelector, ov.WorkerNodeSelector)
	}
	if len(ov.Tolerations) > 0 {
		out.MasterTolerations = append(out.MasterTolerations, ov.Tolerations...)
		out.WorkerTolerations = append(out.WorkerTolerations, ov.Tolerations...)
	}
	if len(ov.Env) > 0 {
		byName := make(map[string]int, len(out.Env))
		for i, e := range out.Env {
			byName[e.Name] = i
		}
		for _, e := range ov.Env {
			if idx, exists := byName[e.Name]; exists {
				out.Env[idx] = e
			} else {
				byName[e.Name] = len(out.Env)
				out.Env = append(out.Env, e)
			}
		}
	}
	out.ApplyDefaults()
	return out
}

func mergeStringMap(base, extra map[string]string) map[string]string {
	out := make(map[string]string, len(base)+len(extra))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

func NewApplicationID(name string) string {
	prefix := strings.ToLower(strings.TrimSpace(name))
	prefix = reNonDNSLabelChar.ReplaceAllString(prefix, "-")
	prefix = reEdgeHyphens.ReplaceAllString(prefix, "")
	if prefix == "" {
		prefix = "seatunnel"
	}
	if len(prefix) > 35 {
		prefix = prefix[:35]
	}
	prefix = reTrailingHyphens.ReplaceAllString(prefix, "")
	if prefix == "" {
		prefix = "seatunnel"
	}
	buf := make([]byte, 6)
	_, _ = rand.Read(buf)
	return prefix + "-" + hex.EncodeToString(buf)
}

type ApplicationSubmitRequest struct {
	Template                *ApplicationTemplateConfig
	Overrides               *ApplicationJobOverrides
	ApplicationID           string
	ApplicationName         string
	JobID                   int64
	RestoreJobID            *int64
	JobConfig               string
	TemplateClusterID       uint
	TemplateClusterCode     string
	SyncJobInstanceID       uint
	EventReport             *ApplicationEventReportConfig
	BaseSeatunnelYAML       string
	BaseHazelcastMasterYAML string
}

type AssembledApplication struct {
	ApplicationID            string
	Namespace                string
	Job                      *batchv1.Job
	Secret                   *corev1.Secret
	Service                  *corev1.Service
	RestNodePortService      *corev1.Service
	RestNodePortAPIMode      string
	RestNodePortTargetPort   int
	ConfigMaps               []*corev1.ConfigMap
	TemplateRuntimeConfigMap *corev1.ConfigMap
	ReferencedConfigMaps     map[string][]string
	ReferencedSecrets        map[string][]string
}

func EncodeJavaProperties(kv map[string]string) string {
	keys := make([]string, 0, len(kv))
	for k := range kv {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString("#SeaTunnel Kubernetes application\n")
	for _, k := range keys {
		b.WriteString(escapeJavaProp(k, true))
		b.WriteByte('=')
		b.WriteString(escapeJavaProp(kv[k], false))
		b.WriteByte('\n')
	}
	return b.String()
}

func escapeJavaProp(s string, isKey bool) string {
	var b strings.Builder
	b.Grow(len(s) + 8)
	for i, r := range s {
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case '\t':
			b.WriteString(`\t`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\f':
			b.WriteString(`\f`)
		case ' ':
			if i == 0 || isKey {
				b.WriteString(`\ `)
			} else {
				b.WriteByte(' ')
			}
		case '=', ':', '#', '!':
			b.WriteByte('\\')
			b.WriteRune(r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func mergeAppOwnershipLabels(base map[string]string, templateClusterID, syncJobInstanceID uint) map[string]string {
	if len(base) == 0 && templateClusterID == 0 && syncJobInstanceID == 0 {
		return nil
	}
	merged := make(map[string]string, len(base)+2)
	for k, v := range base {
		merged[k] = v
	}
	if templateClusterID > 0 {
		merged[AppLabelSTXTemplateID] = strconv.FormatUint(uint64(templateClusterID), 10)
	}
	if syncJobInstanceID > 0 {
		merged[AppLabelSTXJobInstanceID] = strconv.FormatUint(uint64(syncJobInstanceID), 10)
	}
	return merged
}

func serializeK8sPairs(pairs map[string]string) string {
	if len(pairs) == 0 {
		return ""
	}
	keys := make([]string, 0, len(pairs))
	for k := range pairs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+":"+strings.ReplaceAll(pairs[k], ",", `\,`))
	}
	return strings.Join(parts, ",")
}

func serializeTolerations(tols []ApplicationToleration) string {
	if len(tols) == 0 {
		return ""
	}
	parts := make([]string, 0, len(tols))
	for _, tol := range tols {
		var sb strings.Builder
		sb.WriteString(strings.TrimSpace(tol.Key))
		if v := strings.TrimSpace(tol.Value); v != "" {
			sb.WriteByte('=')
			sb.WriteString(v)
		}
		if eff := strings.TrimSpace(tol.Effect); eff != "" {
			sb.WriteByte(':')
			sb.WriteString(eff)
		}
		parts = append(parts, sb.String())
	}
	return strings.Join(parts, ";")
}

func resolveConfigFilePath(seatunnelHome, val string) string {
	val = strings.TrimSpace(val)
	if val == "" {
		return ""
	}
	if strings.HasPrefix(val, "/") {
		return val
	}
	base := strings.TrimRight(seatunnelHome, "/")
	return base + "/config/" + val
}

func resolveSeatunnelConfigPath(seatunnelHome, val string) string {
	val = strings.TrimSpace(val)
	if val == "" {
		val = AppSeatunnelConfigFile
	}
	if strings.HasPrefix(val, "/") {
		return val
	}
	base := strings.TrimRight(seatunnelHome, "/")
	return base + "/" + strings.TrimLeft(val, "/")
}

func resolveJVMOptionsPath(seatunnelHome, val string) string {
	val = strings.TrimSpace(val)
	if val == "" || strings.EqualFold(val, AppOptionDisabled) {
		return ""
	}
	return resolveConfigFilePath(seatunnelHome, val)
}

func pathBaseName(raw string) string {
	p := strings.TrimRight(strings.TrimSpace(raw), "/")
	if idx := strings.LastIndexByte(p, '/'); idx >= 0 {
		return p[idx+1:]
	}
	return p
}

func mountsCoverMasterHazelcast(mounts map[string]string, targetPath, defaultPath string) bool {
	if len(mounts) == 0 {
		return false
	}
	targetBase := pathBaseName(targetPath)
	for k, p := range mounts {
		cleanPath := strings.TrimSpace(p)
		if cleanPath == targetPath || cleanPath == defaultPath {
			return true
		}
		if k == "hazelcast-master.yaml" || (targetBase != "" && k == targetBase) {
			return true
		}
	}
	return false
}

func resolveMountedConfigMapFiles(cfg *ApplicationTemplateConfig) (cmName string, mounts map[string]string) {
	if cfg == nil || cfg.ConfigSource.Mode == ConfigSourceImageDefault {
		return "", nil
	}
	cmName = strings.TrimSpace(cfg.ConfigSource.ConfigMapName)
	if cmName == "" {
		return "", nil
	}
	mounts = make(map[string]string)
	for k, p := range cfg.ConfigSource.MountPaths {
		k = strings.TrimSpace(k)
		p = strings.TrimSpace(p)
		if k != "" && p != "" {
			mounts[k] = p
		}
	}
	for _, f := range cfg.ConfigSource.Files {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		if _, ok := mounts[f]; !ok {
			mounts[f] = resolveConfigFilePath(cfg.SeatunnelHome, f)
		}
	}
	if len(mounts) == 0 {
		return "", nil
	}
	return cmName, mounts
}

type mountedConfigMapSpec struct {
	Entry         string
	ConfigMapName string
	Mounts        map[string]string
	WorkerMounts  map[string]string
	UserManaged   bool
}

type resolvedApplicationPlan struct {
	EffectiveCfg             *ApplicationTemplateConfig
	AppID                    string
	NormalizedEnv            []ApplicationEnvVar
	NormalizedEnvFrom        []ApplicationEnvFrom
	JobConfigPath            string
	JobSecretMountDir        string
	SecretRef                string
	MountedConfigMaps        []mountedConfigMapSpec
	CreatedConfigMaps        []*corev1.ConfigMap
	TemplateRuntimeConfigMap *corev1.ConfigMap
	ReferencedConfigMaps     map[string][]string
	ReferencedSecrets        map[string][]string
}

func sanitizeDNSLabelFragment(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = reNonDNSLabelChar.ReplaceAllString(s, "-")
	s = reEdgeHyphens.ReplaceAllString(s, "")
	if s == "" {
		return "cfg"
	}
	return s
}

func companionConfigMapName(appID, suffix string) string {
	base := sanitizeDNSLabelFragment(appID)
	suf := sanitizeDNSLabelFragment(suffix)
	maxBase := 63 - len(suf) - 1
	if maxBase < 1 {
		if len(suf) > 63 {
			return strings.TrimRight(suf[:63], "-")
		}
		return suf
	}
	if len(base) > maxBase {
		base = strings.TrimRight(base[:maxBase], "-")
		if base == "" {
			base = "app"
		}
	}
	return base + "-" + suf
}

func CompanionRuntimeConfigMapName(appID string) string {
	return companionConfigMapName(appID, "runtime")
}

func resolveTemplateRuntimeClusterCode(req *ApplicationSubmitRequest, cfg *ApplicationTemplateConfig) (string, bool) {
	if req == nil {
		return "", false
	}
	if code := strings.TrimSpace(req.TemplateClusterCode); code != "" {
		return code, true
	}
	if req.TemplateClusterID == 0 {
		return "", false
	}
	if cfg != nil && cfg.ConfigSource.Mode == ConfigSourceSTXManaged {
		cmName := strings.TrimSpace(cfg.ConfigSource.ConfigMapName)
		if strings.HasPrefix(cmName, "stx-app-cfg-") {
			if code := strings.TrimSpace(strings.TrimPrefix(cmName, "stx-app-cfg-")); code != "" {
				return code, true
			}
		}
	}
	return fmt.Sprintf("tpl-%d", req.TemplateClusterID), true
}

func resolveApplicationPlan(req *ApplicationSubmitRequest, cfg *ApplicationTemplateConfig, appID string) (*resolvedApplicationPlan, error) {
	if req == nil || cfg == nil {
		return nil, fmt.Errorf("k8s: submit request and template config are required")
	}
	if req.JobID <= 0 {
		return nil, fmt.Errorf("k8s: positive application.job-id is required")
	}
	if strings.TrimSpace(req.JobConfig) == "" {
		return nil, fmt.Errorf("k8s: job configuration content is required")
	}
	effectiveCfg := cfg.CloneWithOverrides(nil)
	if err := validateApplicationSecretConfig(effectiveCfg.SecretRef, effectiveCfg.ExtraSecretData); err != nil {
		return nil, err
	}
	if err := validateExtraConfigMaps(effectiveCfg); err != nil {
		return nil, err
	}
	normEnv := make([]ApplicationEnvVar, 0, len(effectiveCfg.Env))
	for _, ev := range effectiveCfg.Env {
		if err := validateApplicationEnvVar(ev); err != nil {
			return nil, err
		}
		normEnv = append(normEnv, normalizeApplicationEnvVar(ev))
	}
	normEnvFrom, err := normalizeApplicationEnvFrom(effectiveCfg.EnvFrom)
	if err != nil {
		return nil, err
	}

	effectiveAppID := strings.TrimSpace(appID)
	if effectiveAppID == "" {
		effectiveAppID = "seatunnel"
	}
	plan := &resolvedApplicationPlan{
		EffectiveCfg:         effectiveCfg,
		AppID:                effectiveAppID,
		NormalizedEnv:        normEnv,
		NormalizedEnvFrom:    normEnvFrom,
		ReferencedConfigMaps: map[string][]string{},
		ReferencedSecrets:    map[string][]string{},
	}

	secretDir := strings.TrimRight(effectiveCfg.SecretDirectory, "/")
	plan.SecretRef = strings.TrimSpace(effectiveCfg.SecretRef)
	if plan.SecretRef != "" {
		plan.JobSecretMountDir = secretDir + "-job"
		plan.JobConfigPath = plan.JobSecretMountDir + "/" + AppJobConfigKey
		if _, exists := plan.ReferencedSecrets[plan.SecretRef]; !exists {
			plan.ReferencedSecrets[plan.SecretRef] = nil
		}
	} else {
		plan.JobSecretMountDir = secretDir
		plan.JobConfigPath = secretDir + "/" + AppJobConfigKey
	}

	cmLabels := map[string]string{
		AppLabelApplicationID: effectiveAppID,
		AppLabelRole:          AppRoleConfiguration,
	}
	if req.TemplateClusterID > 0 {
		cmLabels[AppLabelSTXTemplateID] = strconv.FormatUint(uint64(req.TemplateClusterID), 10)
	}
	if req.SyncJobInstanceID > 0 {
		cmLabels[AppLabelSTXJobInstanceID] = strconv.FormatUint(uint64(req.SyncJobInstanceID), 10)
	}

	companionData := map[string]string{}
	companionMasterMounts := map[string]string{}
	companionWorkerMounts := map[string]string{}
	overriddenMasterPaths := map[string]bool{}
	overriddenWorkerPaths := map[string]bool{}

	if req.EventReport != nil && strings.TrimSpace(req.EventReport.CallbackURL) != "" {
		baseSeatunnel := req.BaseSeatunnelYAML
		if strings.TrimSpace(baseSeatunnel) == "" {
			baseSeatunnel = DefaultApplicationSeatunnelYAML()
		}
		patchedSeatunnel, patchErr := patchSeatunnelYAMLEventReportConfig(baseSeatunnel, req.EventReport)
		if patchErr != nil {
			return nil, fmt.Errorf("k8s: inject event-report-http into seatunnel.yaml failed: %w", patchErr)
		}
		seatunnelCfgPath := resolveSeatunnelConfigPath(effectiveCfg.SeatunnelHome, effectiveCfg.SeatunnelConfigFile)
		companionData["seatunnel.yaml"] = patchedSeatunnel
		companionMasterMounts["seatunnel.yaml"] = seatunnelCfgPath
		companionWorkerMounts["seatunnel.yaml"] = seatunnelCfgPath
		overriddenMasterPaths[seatunnelCfgPath] = true
		overriddenWorkerPaths[seatunnelCfgPath] = true
	}

	type extraConfigMapPlan struct {
		entry  ApplicationConfigMapEntry
		mounts map[string]string
	}
	extraPlans := make([]extraConfigMapPlan, 0, len(effectiveCfg.ExtraConfigMaps))
	for _, rawEntry := range effectiveCfg.ExtraConfigMaps {
		entry := rawEntry
		entry.Entry = strings.TrimSpace(rawEntry.Entry)
		entryMounts, mErr := resolveExtraConfigMapMounts(effectiveCfg.SeatunnelHome, entry)
		if mErr != nil {
			return nil, mErr
		}
		extraPlans = append(extraPlans, extraConfigMapPlan{entry: entry, mounts: entryMounts})
	}

	baseCMName, baseMounts := resolveMountedConfigMapFiles(effectiveCfg)
	configuredMasterHzFile := strings.TrimSpace(effectiveCfg.MasterHazelcastConfig)
	masterHzFile := configuredMasterHzFile
	if masterHzFile == "" {
		masterHzFile = "hazelcast-master.yaml"
	}
	targetMasterHzPath := resolveConfigFilePath(effectiveCfg.SeatunnelHome, masterHzFile)
	defaultMasterHzPath := resolveConfigFilePath(effectiveCfg.SeatunnelHome, "hazelcast-master.yaml")
	userCustomMasterHz := (configuredMasterHzFile != "" && targetMasterHzPath != defaultMasterHzPath) ||
		(effectiveCfg.ConfigSource.Mode == ConfigSourceExternalRef &&
			(mountsCoverMasterHazelcast(baseMounts, targetMasterHzPath, defaultMasterHzPath) || strings.TrimSpace(req.BaseHazelcastMasterYAML) != ""))
	if !userCustomMasterHz {
		for _, ep := range extraPlans {
			if mountsCoverMasterHazelcast(ep.mounts, targetMasterHzPath, defaultMasterHzPath) {
				userCustomMasterHz = true
				break
			}
		}
	}

	if effectiveCfg.EffectiveEnableHazelcastRestV1("") && !userCustomMasterHz {
		if configuredMasterHzFile == "" {
			effectiveCfg.MasterHazelcastConfig = masterHzFile
		}
		baseHz := req.BaseHazelcastMasterYAML
		if strings.TrimSpace(baseHz) == "" {
			baseHz = DefaultApplicationHazelcastMasterYAML(effectiveCfg.MasterPort)
		}
		patchedHz, patchErr := PatchHazelcastMasterRestV1(baseHz, true)
		if patchErr != nil {
			return nil, fmt.Errorf("k8s: enable hazelcast rest-api v1 failed: %w", patchErr)
		}
		companionData["hazelcast-master.yaml"] = patchedHz
		companionMasterMounts["hazelcast-master.yaml"] = targetMasterHzPath
		overriddenMasterPaths[targetMasterHzPath] = true
	}

	filterMounts := func(src map[string]string, overridden map[string]bool) map[string]string {
		if len(src) == 0 {
			return nil
		}
		out := make(map[string]string, len(src))
		for k, p := range src {
			if overridden[p] {
				continue
			}
			out[k] = p
		}
		if len(out) == 0 {
			return nil
		}
		return out
	}

	if baseCMName != "" && len(baseMounts) > 0 {
		masterM := filterMounts(baseMounts, overriddenMasterPaths)
		workerM := filterMounts(baseMounts, overriddenWorkerPaths)
		if len(masterM) > 0 || len(workerM) > 0 {
			plan.MountedConfigMaps = append(plan.MountedConfigMaps, mountedConfigMapSpec{
				Entry:         "runtime",
				ConfigMapName: baseCMName,
				Mounts:        masterM,
				WorkerMounts:  workerM,
				UserManaged:   true,
			})
		}
	}

	for _, ep := range extraPlans {
		entry := ep.entry
		entryMounts := ep.mounts
		if ref := strings.TrimSpace(entry.Ref); ref != "" {
			masterM := filterMounts(entryMounts, overriddenMasterPaths)
			workerM := filterMounts(entryMounts, overriddenWorkerPaths)
			if len(masterM) > 0 || len(workerM) > 0 {
				plan.MountedConfigMaps = append(plan.MountedConfigMaps, mountedConfigMapSpec{
					Entry:         entry.Entry,
					ConfigMapName: ref,
					Mounts:        masterM,
					WorkerMounts:  workerM,
					UserManaged:   true,
				})
			}
			continue
		}
		cmName := strings.TrimSpace(entry.Name)
		if cmName == "" {
			cmName = companionConfigMapName(effectiveAppID, "cfg-"+entry.Entry)
		}
		dataCopy := make(map[string]string, len(entry.Data))
		for k, v := range entry.Data {
			dataCopy[k] = v
		}
		labelsCopy := make(map[string]string, len(cmLabels))
		for k, v := range cmLabels {
			labelsCopy[k] = v
		}
		plan.CreatedConfigMaps = append(plan.CreatedConfigMaps, &corev1.ConfigMap{
			TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "ConfigMap"},
			ObjectMeta: metav1.ObjectMeta{
				Name:      cmName,
				Namespace: effectiveCfg.Namespace,
				Labels:    labelsCopy,
			},
			Data: dataCopy,
		})
		masterM := filterMounts(entryMounts, overriddenMasterPaths)
		workerM := filterMounts(entryMounts, overriddenWorkerPaths)
		if len(masterM) > 0 || len(workerM) > 0 {
			plan.MountedConfigMaps = append(plan.MountedConfigMaps, mountedConfigMapSpec{
				Entry:         entry.Entry,
				ConfigMapName: cmName,
				Mounts:        masterM,
				WorkerMounts:  workerM,
				UserManaged:   false,
			})
		}
	}

	if len(companionData) > 0 {
		var companionName string
		if templateCode, templateScoped := resolveTemplateRuntimeClusterCode(req, effectiveCfg); templateScoped {
			companionName = TemplateRuntimeConfigMapName(templateCode)
			runtimeLabels := map[string]string{
				LabelManagedByKey:   LabelManagedByValue,
				LabelComponentKey:   AppComponentRuntimeConfig,
				LabelClusterCodeKey: templateCode,
			}
			if req.TemplateClusterID > 0 {
				runtimeLabels[AppLabelSTXTemplateID] = strconv.FormatUint(uint64(req.TemplateClusterID), 10)
			}
			plan.TemplateRuntimeConfigMap = &corev1.ConfigMap{
				TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "ConfigMap"},
				ObjectMeta: metav1.ObjectMeta{
					Name:      companionName,
					Namespace: effectiveCfg.Namespace,
					Labels:    runtimeLabels,
				},
				Data: companionData,
			}
		} else {
			companionName = CompanionRuntimeConfigMapName(effectiveAppID)
			labelsCopy := make(map[string]string, len(cmLabels))
			for k, v := range cmLabels {
				labelsCopy[k] = v
			}
			plan.CreatedConfigMaps = append(plan.CreatedConfigMaps, &corev1.ConfigMap{
				TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "ConfigMap"},
				ObjectMeta: metav1.ObjectMeta{
					Name:      companionName,
					Namespace: effectiveCfg.Namespace,
					Labels:    labelsCopy,
				},
				Data: companionData,
			})
		}
		plan.MountedConfigMaps = append(plan.MountedConfigMaps, mountedConfigMapSpec{
			Entry:         appCompanionConfigMapEntry,
			ConfigMapName: companionName,
			Mounts:        companionMasterMounts,
			WorkerMounts:  companionWorkerMounts,
			UserManaged:   false,
		})
	}

	return plan, nil
}

func buildApplicationSpecificationMapFromPlan(req *ApplicationSubmitRequest, plan *resolvedApplicationPlan) map[string]string {
	cfg := plan.EffectiveCfg
	appName := strings.TrimSpace(req.ApplicationName)
	if appName == "" {
		appName = "seatunnel"
	}

	seatunnelCfgPath := resolveSeatunnelConfigPath(cfg.SeatunnelHome, cfg.SeatunnelConfigFile)
	log4jCfgPath := resolveConfigFilePath(cfg.SeatunnelHome, cfg.Log4jConfigFile)
	jvmCommon := resolveJVMOptionsPath(cfg.SeatunnelHome, cfg.JVMOptionsFile)
	jvmMaster := resolveJVMOptionsPath(cfg.SeatunnelHome, cfg.MasterJVMOptionsFile)
	jvmWorker := resolveJVMOptionsPath(cfg.SeatunnelHome, cfg.WorkerJVMOptionsFile)
	masterHz := resolveConfigFilePath(cfg.SeatunnelHome, cfg.MasterHazelcastConfig)
	workerHz := resolveConfigFilePath(cfg.SeatunnelHome, cfg.WorkerHazelcastConfig)

	props := map[string]string{
		"format.version":                            AppFormatVersion,
		"application.name":                          appName,
		"application.job-id":                        strconv.FormatInt(req.JobID, 10),
		"application.worker-count":                  strconv.Itoa(cfg.WorkerCount),
		"application.worker.memory-mb":              strconv.Itoa(cfg.WorkerMemoryMB),
		"application.worker.cpu-cores":              strconv.Itoa(cfg.WorkerCPUCores),
		"application.worker.slots":                  strconv.Itoa(cfg.WorkerSlots),
		"application.master.memory-mb":              strconv.Itoa(cfg.MasterMemoryMB),
		"application.master.cpu-cores":              strconv.Itoa(cfg.MasterCPUCores),
		"application.master.port":                   strconv.Itoa(cfg.MasterPort),
		"application.startup-timeout-millis":        strconv.FormatInt(cfg.StartupTimeoutMillis, 10),
		"kubernetes.namespace":                      cfg.Namespace,
		"kubernetes.image":                          cfg.Image,
		"kubernetes.image-pull-policy":              cfg.ImagePullPolicy,
		"kubernetes.image-pull-secrets":             strings.Join(cfg.ImagePullSecrets, ","),
		"kubernetes.service-account":                cfg.ServiceAccount,
		"kubernetes.seatunnel-home":                 cfg.SeatunnelHome,
		"kubernetes.checkpoint-directory":           cfg.CheckpointDirectory,
		"kubernetes.secret-directory":               cfg.SecretDirectory,
		"kubernetes.job-config-file":                plan.JobConfigPath,
		"kubernetes.seatunnel-config-file":          seatunnelCfgPath,
		"kubernetes.log4j-config-file":              log4jCfgPath,
		"kubernetes.jvm-options-file":               defaultDisabled(jvmCommon),
		"kubernetes.master.jvm-options-file":        defaultDisabled(jvmMaster),
		"kubernetes.worker.jvm-options-file":        defaultDisabled(jvmWorker),
		"kubernetes.finished-job-retention-seconds": strconv.Itoa(cfg.RetentionSeconds),
		"kubernetes.master.labels":                  serializeK8sPairs(mergeAppOwnershipLabels(cfg.MasterLabels, req.TemplateClusterID, req.SyncJobInstanceID)),
		"kubernetes.worker.labels":                  serializeK8sPairs(mergeAppOwnershipLabels(cfg.WorkerLabels, req.TemplateClusterID, req.SyncJobInstanceID)),
		"kubernetes.master.annotations":             serializeK8sPairs(cfg.MasterAnnotations),
		"kubernetes.worker.annotations":             serializeK8sPairs(cfg.WorkerAnnotations),
		"kubernetes.master.node-selector":           serializeK8sPairs(cfg.MasterNodeSelector),
		"kubernetes.worker.node-selector":           serializeK8sPairs(cfg.WorkerNodeSelector),
		"kubernetes.master.tolerations":             serializeTolerations(cfg.MasterTolerations),
		"kubernetes.worker.tolerations":             serializeTolerations(cfg.WorkerTolerations),
	}
	if plan.SecretRef != "" {
		props["kubernetes.secret-ref"] = plan.SecretRef
	} else {
		props["kubernetes.secret.data."+AppJobConfigKey] = ""
		extraKeys := make([]string, 0, len(cfg.ExtraSecretData))
		for k := range cfg.ExtraSecretData {
			extraKeys = append(extraKeys, k)
		}
		sort.Strings(extraKeys)
		for _, k := range extraKeys {
			props["kubernetes.secret.data."+k] = ""
		}
	}
	if req.RestoreJobID != nil && *req.RestoreJobID > 0 {
		props["application.restore-job-id"] = strconv.FormatInt(*req.RestoreJobID, 10)
	}
	if cfg.MasterHTTPPort != nil && *cfg.MasterHTTPPort > 0 {
		props["application.master.http-port"] = strconv.Itoa(*cfg.MasterHTTPPort)
	}
	if cfg.ActiveDeadlineSeconds != nil && *cfg.ActiveDeadlineSeconds > 0 {
		props["kubernetes.active-deadline-seconds"] = strconv.FormatInt(*cfg.ActiveDeadlineSeconds, 10)
	}
	if masterHz != "" {
		props["kubernetes.master.hazelcast-config"] = masterHz
	}
	if workerHz != "" {
		props["kubernetes.worker.hazelcast-config"] = workerHz
	}
	if pvc := strings.TrimSpace(cfg.CheckpointPVC); pvc != "" {
		props["kubernetes.checkpoint-pvc"] = pvc
	}
	for _, env := range plan.NormalizedEnv {
		props["kubernetes.env."+env.Name] = serializeEnvVarValue(env)
	}
	for _, ef := range plan.NormalizedEnvFrom {
		switch ef.Source {
		case "secret":
			props["kubernetes.env-from.secret"] = ef.Name
		case "configmap":
			props["kubernetes.env-from.configmap"] = ef.Name
		}
	}
	for _, spec := range plan.MountedConfigMaps {
		if len(spec.WorkerMounts) == 0 {
			continue
		}
		prefix := "kubernetes.configmap." + spec.Entry + "."
		props[prefix+"ref"] = spec.ConfigMapName
		for key, path := range spec.WorkerMounts {
			props[prefix+"mount."+key] = path
		}
	}
	return props
}

func BuildApplicationSpecificationMap(req *ApplicationSubmitRequest, cfg *ApplicationTemplateConfig) (map[string]string, error) {
	if req == nil || cfg == nil {
		return nil, fmt.Errorf("k8s: submit request and template config are required")
	}
	plan, err := resolveApplicationPlan(req, cfg, req.ApplicationID)
	if err != nil {
		return nil, err
	}
	return buildApplicationSpecificationMapFromPlan(req, plan), nil
}

func defaultDisabled(path string) string {
	if strings.TrimSpace(path) == "" {
		return AppOptionDisabled
	}
	return path
}

func serializeEnvVarValue(env ApplicationEnvVar) string {
	norm := normalizeApplicationEnvVar(env)
	if norm.SecretRef != "" {
		return "secret:" + norm.SecretRef + "/" + norm.Key
	}
	if norm.ConfigMapRef != "" {
		return "configmap:" + norm.ConfigMapRef + "/" + norm.Key
	}
	return norm.Value
}

func encodeApplicationSpecificationProps(props map[string]string) (string, error) {
	encoded := base64.StdEncoding.EncodeToString([]byte(EncodeJavaProperties(props)))
	if len(encoded) > AppMaxSpecEncodedLen {
		return "", fmt.Errorf("k8s: localized application specification is too large (%d chars, limit %d)", len(encoded), AppMaxSpecEncodedLen)
	}
	return encoded, nil
}

func EncodeApplicationSpecification(req *ApplicationSubmitRequest, cfg *ApplicationTemplateConfig) (string, error) {
	props, err := BuildApplicationSpecificationMap(req, cfg)
	if err != nil {
		return "", err
	}
	return encodeApplicationSpecificationProps(props)
}

func AssembleApplicationResources(req *ApplicationSubmitRequest) (*AssembledApplication, error) {
	if req == nil || req.Template == nil {
		return nil, fmt.Errorf("k8s: template config is required")
	}
	cfg := req.Template.CloneWithOverrides(req.Overrides)
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	appID := strings.TrimSpace(req.ApplicationID)
	if appID == "" {
		appID = NewApplicationID(req.ApplicationName)
	}
	resolvedReq := *req
	resolvedReq.ApplicationID = appID
	plan, err := resolveApplicationPlan(&resolvedReq, cfg, appID)
	if err != nil {
		return nil, err
	}
	cfg = plan.EffectiveCfg
	specEncoded, err := encodeApplicationSpecificationProps(buildApplicationSpecificationMapFromPlan(&resolvedReq, plan))
	if err != nil {
		return nil, err
	}

	heapMB := (int64(cfg.MasterMemoryMB) * 3 / 4 / 64) * 64
	if heapMB < 64 {
		heapMB = int64(cfg.MasterMemoryMB) * 3 / 4
		if heapMB < 1 {
			heapMB = 1
		}
	}
	home := cfg.SeatunnelHome
	cmd := make([]string, 0, 26)
	cmd = append(cmd, "java", fmt.Sprintf("-Xms%dm", heapMB), fmt.Sprintf("-Xmx%dm", heapMB), "-XX:+ExitOnOutOfMemoryError")
	cmd = append(cmd, AppMandatoryJVMModuleFlags...)
	cmd = append(cmd,
		"-Dhazelcast.logging.type=log4j2",
		"-Dseatunnel.logs.path="+strings.TrimRight(home, "/")+"/logs",
		"-Dseatunnel.logs.file_name=seatunnel-application",
		"-Dseatunnel.home="+home,
		"-Dseatunnel.config="+resolveSeatunnelConfigPath(home, cfg.SeatunnelConfigFile),
		"-Dlog4j2.configurationFile="+resolveConfigFilePath(home, cfg.Log4jConfigFile),
	)
	if masterHz := resolveConfigFilePath(home, cfg.MasterHazelcastConfig); masterHz != "" {
		cmd = append(cmd, "-Dhazelcast.config="+masterHz)
	}
	if jvmCommon := resolveJVMOptionsPath(home, cfg.JVMOptionsFile); jvmCommon != "" {
		cmd = append(cmd, "@"+jvmCommon)
	}
	if jvmMaster := resolveJVMOptionsPath(home, cfg.MasterJVMOptionsFile); jvmMaster != "" {
		cmd = append(cmd, "@"+jvmMaster)
	}
	cp := fmt.Sprintf("%s/starter/seatunnel-starter.jar:%s/starter/logging/*:%s/lib/*:%s/resource-managers/kubernetes/*",
		strings.TrimRight(home, "/"), strings.TrimRight(home, "/"), strings.TrimRight(home, "/"), strings.TrimRight(home, "/"))
	cmd = append(cmd, "-cp", cp, AppMainClass, appID)

	resList := corev1.ResourceList{
		corev1.ResourceMemory: resource.MustParse(fmt.Sprintf("%dMi", cfg.MasterMemoryMB)),
		corev1.ResourceCPU:    resource.MustParse(strconv.Itoa(cfg.MasterCPUCores)),
	}

	envVars := []corev1.EnvVar{
		{Name: AppSeatunnelHomeEnvName, Value: home},
		{
			Name: AppMasterHostEnvName,
			ValueFrom: &corev1.EnvVarSource{
				FieldRef: &corev1.ObjectFieldSelector{FieldPath: "status.podIP"},
			},
		},
		{Name: AppSpecEnvName, Value: specEncoded},
	}
	refSecrets := plan.ReferencedSecrets
	refConfigMaps := plan.ReferencedConfigMaps
	for _, ev := range plan.NormalizedEnv {
		if ev.SecretRef != "" {
			optFalse := false
			envVars = append(envVars, corev1.EnvVar{
				Name: ev.Name,
				ValueFrom: &corev1.EnvVarSource{
					SecretKeyRef: &corev1.SecretKeySelector{
						LocalObjectReference: corev1.LocalObjectReference{Name: ev.SecretRef},
						Key:                  ev.Key,
						Optional:             &optFalse,
					},
				},
			})
			if ev.SecretRef != appID {
				refSecrets[ev.SecretRef] = append(refSecrets[ev.SecretRef], ev.Key)
			}
		} else if ev.ConfigMapRef != "" {
			optFalse := false
			envVars = append(envVars, corev1.EnvVar{
				Name: ev.Name,
				ValueFrom: &corev1.EnvVarSource{
					ConfigMapKeyRef: &corev1.ConfigMapKeySelector{
						LocalObjectReference: corev1.LocalObjectReference{Name: ev.ConfigMapRef},
						Key:                  ev.Key,
						Optional:             &optFalse,
					},
				},
			})
			refConfigMaps[ev.ConfigMapRef] = append(refConfigMaps[ev.ConfigMapRef], ev.Key)
		} else {
			envVars = append(envVars, corev1.EnvVar{Name: ev.Name, Value: ev.Value})
		}
	}
	envFrom := make([]corev1.EnvFromSource, 0, len(plan.NormalizedEnvFrom))
	for _, ef := range plan.NormalizedEnvFrom {
		optFalse := false
		switch ef.Source {
		case "secret":
			envFrom = append(envFrom, corev1.EnvFromSource{
				SecretRef: &corev1.SecretEnvSource{LocalObjectReference: corev1.LocalObjectReference{Name: ef.Name}, Optional: &optFalse},
			})
			if ef.Name != appID {
				if _, ok := refSecrets[ef.Name]; !ok {
					refSecrets[ef.Name] = nil
				}
			}
		case "configmap":
			envFrom = append(envFrom, corev1.EnvFromSource{
				ConfigMapRef: &corev1.ConfigMapEnvSource{LocalObjectReference: corev1.LocalObjectReference{Name: ef.Name}, Optional: &optFalse},
			})
			if _, ok := refConfigMaps[ef.Name]; !ok {
				refConfigMaps[ef.Name] = nil
			}
		}
	}

	startupThreshold := int32(math.Ceil(float64(cfg.StartupTimeoutMillis) / float64(AppStartupProbePeriodSec*1000)))
	if startupThreshold < 1 {
		startupThreshold = 1
	}
	tcpProbe := func(period, threshold int32) *corev1.Probe {
		return &corev1.Probe{
			ProbeHandler: corev1.ProbeHandler{
				TCPSocket: &corev1.TCPSocketAction{Port: intstr.FromInt32(int32(cfg.MasterPort))},
			},
			PeriodSeconds:    period,
			TimeoutSeconds:   AppProbeTimeoutSec,
			FailureThreshold: threshold,
		}
	}

	volumes := []corev1.Volume{}
	mounts := []corev1.VolumeMount{}

	if pvc := strings.TrimSpace(cfg.CheckpointPVC); pvc != "" {
		volumes = append(volumes, corev1.Volume{
			Name: AppCheckpointVolumeName,
			VolumeSource: corev1.VolumeSource{
				PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: pvc, ReadOnly: false},
			},
		})
		mounts = append(mounts, corev1.VolumeMount{
			Name:      AppCheckpointVolumeName,
			MountPath: cfg.CheckpointDirectory,
			ReadOnly:  false,
		})
	}

	secretMode := AppSecretDefaultMode
	if plan.SecretRef != "" {
		volumes = append(volumes, corev1.Volume{
			Name: AppSecretVolumeName,
			VolumeSource: corev1.VolumeSource{
				Secret: &corev1.SecretVolumeSource{SecretName: plan.SecretRef, DefaultMode: &secretMode},
			},
		})
		mounts = append(mounts, corev1.VolumeMount{
			Name:      AppSecretVolumeName,
			MountPath: cfg.SecretDirectory,
			ReadOnly:  true,
		})
		jobVolName := AppSecretVolumeName + "-job"
		volumes = append(volumes, corev1.Volume{
			Name: jobVolName,
			VolumeSource: corev1.VolumeSource{
				Secret: &corev1.SecretVolumeSource{SecretName: appID, DefaultMode: &secretMode},
			},
		})
		mounts = append(mounts, corev1.VolumeMount{
			Name:      jobVolName,
			MountPath: plan.JobSecretMountDir,
			ReadOnly:  true,
		})
	} else {
		volumes = append(volumes, corev1.Volume{
			Name: AppSecretVolumeName,
			VolumeSource: corev1.VolumeSource{
				Secret: &corev1.SecretVolumeSource{SecretName: appID, DefaultMode: &secretMode},
			},
		})
		mounts = append(mounts, corev1.VolumeMount{
			Name:      AppSecretVolumeName,
			MountPath: cfg.SecretDirectory,
			ReadOnly:  true,
		})
	}

	volIdx := 0
	for _, spec := range plan.MountedConfigMaps {
		if len(spec.Mounts) == 0 {
			continue
		}
		volName := fmt.Sprintf("%s-%d", AppConfigVolumePrefix, volIdx)
		volIdx++
		volumes = append(volumes, corev1.Volume{
			Name: volName,
			VolumeSource: corev1.VolumeSource{
				ConfigMap: &corev1.ConfigMapVolumeSource{
					LocalObjectReference: corev1.LocalObjectReference{Name: spec.ConfigMapName},
				},
			},
		})
		keys := make([]string, 0, len(spec.Mounts))
		for k := range spec.Mounts {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			mounts = append(mounts, corev1.VolumeMount{
				Name:      volName,
				MountPath: spec.Mounts[k],
				SubPath:   k,
				ReadOnly:  true,
			})
			if spec.UserManaged {
				refConfigMaps[spec.ConfigMapName] = append(refConfigMaps[spec.ConfigMapName], k)
			}
		}
	}

	container := corev1.Container{
		Name:            AppContainerName,
		Image:           cfg.Image,
		ImagePullPolicy: corev1.PullPolicy(cfg.ImagePullPolicy),
		WorkingDir:      home,
		Command:         cmd,
		Env:             envVars,
		EnvFrom:         envFrom,
		Resources:       corev1.ResourceRequirements{Requests: resList, Limits: resList.DeepCopy()},
		VolumeMounts:    mounts,
		StartupProbe:    tcpProbe(AppStartupProbePeriodSec, startupThreshold),
		ReadinessProbe:  tcpProbe(AppProbePeriodSec, AppProbeFailureThreshold),
		LivenessProbe:   tcpProbe(AppProbePeriodSec, AppProbeFailureThreshold),
	}

	automount := true
	grace := AppTerminationGraceSecs
	pullSecrets := make([]corev1.LocalObjectReference, 0, len(cfg.ImagePullSecrets))
	for _, s := range cfg.ImagePullSecrets {
		if trimmed := strings.TrimSpace(s); trimmed != "" {
			pullSecrets = append(pullSecrets, corev1.LocalObjectReference{Name: trimmed})
		}
	}
	tolerations := make([]corev1.Toleration, 0, len(cfg.MasterTolerations))
	for _, tol := range cfg.MasterTolerations {
		op := corev1.TolerationOpEqual
		if strings.TrimSpace(tol.Value) == "" {
			op = corev1.TolerationOpExists
		}
		tolerations = append(tolerations, corev1.Toleration{
			Key:      strings.TrimSpace(tol.Key),
			Operator: op,
			Value:    strings.TrimSpace(tol.Value),
			Effect:   corev1.TaintEffect(strings.TrimSpace(tol.Effect)),
		})
	}
	podSpec := corev1.PodSpec{
		RestartPolicy:                 corev1.RestartPolicyNever,
		TerminationGracePeriodSeconds: &grace,
		ServiceAccountName:            cfg.ServiceAccount,
		AutomountServiceAccountToken:  &automount,
		ImagePullSecrets:              pullSecrets,
		NodeSelector:                  cfg.MasterNodeSelector,
		Tolerations:                   tolerations,
		Containers:                    []corev1.Container{container},
		Volumes:                       volumes,
	}

	ownerLabels := map[string]string{
		AppLabelApplicationID: appID,
		AppLabelRole:          AppRoleMaster,
	}
	if req.TemplateClusterID > 0 {
		ownerLabels[AppLabelSTXTemplateID] = strconv.FormatUint(uint64(req.TemplateClusterID), 10)
	}
	if req.SyncJobInstanceID > 0 {
		ownerLabels[AppLabelSTXJobInstanceID] = strconv.FormatUint(uint64(req.SyncJobInstanceID), 10)
	}

	podLabels := map[string]string{
		AppLabelApplicationID: appID,
		AppLabelRole:          AppRoleMaster,
	}
	for k, v := range cfg.MasterLabels {
		podLabels[k] = v
	}
	if req.TemplateClusterID > 0 {
		podLabels[AppLabelSTXTemplateID] = strconv.FormatUint(uint64(req.TemplateClusterID), 10)
	}
	if req.SyncJobInstanceID > 0 {
		podLabels[AppLabelSTXJobInstanceID] = strconv.FormatUint(uint64(req.SyncJobInstanceID), 10)
	}

	suspend := true
	backoffLimit := int32(0)
	completions := int32(1)
	parallelism := int32(1)
	ttl := int32(cfg.RetentionSeconds)
	job := &batchv1.Job{
		TypeMeta: metav1.TypeMeta{APIVersion: "batch/v1", Kind: "Job"},
		ObjectMeta: metav1.ObjectMeta{
			Name:      appID,
			Namespace: cfg.Namespace,
			Labels:    ownerLabels,
		},
		Spec: batchv1.JobSpec{
			Suspend:                 &suspend,
			BackoffLimit:            &backoffLimit,
			Completions:             &completions,
			Parallelism:             &parallelism,
			TTLSecondsAfterFinished: &ttl,
			ActiveDeadlineSeconds:   cfg.ActiveDeadlineSeconds,
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels:      podLabels,
					Annotations: cfg.MasterAnnotations,
				},
				Spec: podSpec,
			},
		},
	}

	secretStringData := map[string]string{
		AppJobConfigKey: req.JobConfig,
	}
	if plan.SecretRef == "" {
		for k, v := range cfg.ExtraSecretData {
			secretStringData[k] = v
		}
	}
	secret := &corev1.Secret{
		TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Secret"},
		ObjectMeta: metav1.ObjectMeta{
			Name:      appID,
			Namespace: cfg.Namespace,
			Labels: map[string]string{
				AppLabelApplicationID: appID,
				AppLabelRole:          AppRoleConfiguration,
			},
		},
		Type:       corev1.SecretTypeOpaque,
		StringData: secretStringData,
	}

	svcPorts := []corev1.ServicePort{
		{
			Name:       AppHazelcastPortName,
			Port:       int32(cfg.MasterPort),
			TargetPort: intstr.FromInt32(int32(cfg.MasterPort)),
		},
	}
	if cfg.MasterHTTPPort != nil && *cfg.MasterHTTPPort > 0 {
		svcPorts = append(svcPorts, corev1.ServicePort{
			Name:       AppHTTPPortName,
			Port:       int32(*cfg.MasterHTTPPort),
			TargetPort: intstr.FromInt32(int32(*cfg.MasterHTTPPort)),
		})
	}
	service := &corev1.Service{
		TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Service"},
		ObjectMeta: metav1.ObjectMeta{
			Name:      appID,
			Namespace: cfg.Namespace,
			Labels: map[string]string{
				AppLabelApplicationID: appID,
				AppLabelRole:          AppRoleMaster,
			},
		},
		Spec: corev1.ServiceSpec{
			ClusterIP:                corev1.ClusterIPNone,
			PublishNotReadyAddresses: true,
			Selector: map[string]string{
				AppLabelApplicationID: appID,
				AppLabelRole:          AppRoleMaster,
			},
			Ports: svcPorts,
		},
	}

	var restNodePortService *corev1.Service
	var restNodePortAPIMode string
	var restNodePortTargetPort int
	if targetPort, portName, apiMode, ok := cfg.ResolveRestNodePortTarget(); ok {
		restSvcLabels := make(map[string]string, len(ownerLabels))
		for k, v := range ownerLabels {
			restSvcLabels[k] = v
		}
		restNodePortService = &corev1.Service{
			TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Service"},
			ObjectMeta: metav1.ObjectMeta{
				Name:      ApplicationRestNodePortServiceName(appID),
				Namespace: cfg.Namespace,
				Labels:    restSvcLabels,
			},
			Spec: corev1.ServiceSpec{
				Type: corev1.ServiceTypeNodePort,
				Selector: map[string]string{
					AppLabelApplicationID: appID,
					AppLabelRole:          AppRoleMaster,
				},
				Ports: []corev1.ServicePort{
					{
						Name:       portName,
						Protocol:   corev1.ProtocolTCP,
						Port:       int32(targetPort),
						TargetPort: intstr.FromInt32(int32(targetPort)),
					},
				},
			},
		}
		restNodePortAPIMode = apiMode
		restNodePortTargetPort = targetPort
	}

	return &AssembledApplication{
		ApplicationID:            appID,
		Namespace:                cfg.Namespace,
		Job:                      job,
		Secret:                   secret,
		Service:                  service,
		RestNodePortService:      restNodePortService,
		RestNodePortAPIMode:      restNodePortAPIMode,
		RestNodePortTargetPort:   restNodePortTargetPort,
		ConfigMaps:               plan.CreatedConfigMaps,
		TemplateRuntimeConfigMap: plan.TemplateRuntimeConfigMap,
		ReferencedConfigMaps:     refConfigMaps,
		ReferencedSecrets:        refSecrets,
	}, nil
}

type ApplicationManager struct {
	manager *ClientManager
}

func NewApplicationManager(manager *ClientManager) *ApplicationManager {
	return &ApplicationManager{manager: manager}
}

type ApplicationSubmitResult struct {
	ApplicationID          string   `json:"application_id"`
	Namespace              string   `json:"namespace"`
	JobUID                 string   `json:"job_uid"`
	RestNodePortService    string   `json:"rest_node_port_service,omitempty"`
	RestNodePortAPIMode    string   `json:"rest_node_port_api_mode,omitempty"`
	RestNodePortTargetPort int      `json:"rest_node_port_target_port,omitempty"`
	Warnings               []string `json:"warnings,omitempty"`
}

type ApplicationRuntimeState string

const (
	AppStateDeploying ApplicationRuntimeState = "DEPLOYING"
	AppStateRunning   ApplicationRuntimeState = "RUNNING"
	AppStateSucceeded ApplicationRuntimeState = "SUCCEEDED"
	AppStateFailed    ApplicationRuntimeState = "FAILED"
	AppStateCanceled  ApplicationRuntimeState = "CANCELED"
	AppStateUnknown   ApplicationRuntimeState = "UNKNOWN"
)

type ApplicationPodSummary struct {
	Name          string `json:"name"`
	Role          string `json:"role"`
	Phase         string `json:"phase"`
	Ready         bool   `json:"ready"`
	PodIP         string `json:"pod_ip,omitempty"`
	NodeName      string `json:"node_name,omitempty"`
	RestartCount  int32  `json:"restart_count"`
	WaitingReason string `json:"waiting_reason,omitempty"`
	Message       string `json:"message,omitempty"`
	StartedAt     string `json:"started_at,omitempty"`
	CreatedAt     string `json:"created_at,omitempty"`
}

type ApplicationRuntimeStatus struct {
	ApplicationID  string                  `json:"application_id"`
	Namespace      string                  `json:"namespace"`
	State          ApplicationRuntimeState `json:"state"`
	MasterPodName  string                  `json:"master_pod_name,omitempty"`
	MasterPodIP    string                  `json:"master_pod_ip,omitempty"`
	MasterReady    bool                    `json:"master_ready"`
	RunningWorkers int                     `json:"running_workers"`
	TotalWorkers   int                     `json:"total_workers"`
	FailureReason  string                  `json:"failure_reason,omitempty"`
	StartTime      *time.Time              `json:"start_time,omitempty"`
	CompletionTime *time.Time              `json:"completion_time,omitempty"`
	Pods           []ApplicationPodSummary `json:"pods"`
}

type ApplicationEvent struct {
	Type           string `json:"type"`
	Reason         string `json:"reason"`
	Message        string `json:"message"`
	InvolvedKind   string `json:"involved_kind"`
	InvolvedName   string `json:"involved_name"`
	Count          int32  `json:"count"`
	FirstTimestamp string `json:"first_timestamp,omitempty"`
	LastTimestamp  string `json:"last_timestamp,omitempty"`
}

type ApplicationLogResult struct {
	ApplicationID string                  `json:"application_id"`
	PodName       string                  `json:"pod_name,omitempty"`
	Role          string                  `json:"role"`
	Logs          string                  `json:"logs"`
	Pods          []ApplicationPodSummary `json:"pods"`
}

func (a *ApplicationManager) SubmitApplication(ctx context.Context, req *ApplicationSubmitRequest) (*ApplicationSubmitResult, error) {
	if req == nil || req.Template == nil {
		return nil, fmt.Errorf("k8s: template config is required")
	}
	cfg := req.Template.CloneWithOverrides(req.Overrides)
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	clientset, err := a.manager.Clientset(ctx, cfg.HostID)
	if err != nil {
		return nil, err
	}
	submitReq := *req
	needBaseSeatunnel := submitReq.EventReport != nil && strings.TrimSpace(submitReq.EventReport.CallbackURL) != "" && strings.TrimSpace(submitReq.BaseSeatunnelYAML) == ""
	needBaseMasterHz := cfg.EffectiveEnableHazelcastRestV1("") && strings.TrimSpace(submitReq.BaseHazelcastMasterYAML) == ""
	if (needBaseSeatunnel || needBaseMasterHz) && cfg.ConfigSource.Mode != ConfigSourceImageDefault {
		if cmName := strings.TrimSpace(cfg.ConfigSource.ConfigMapName); cmName != "" {
			if cm, getErr := clientset.CoreV1().ConfigMaps(cfg.Namespace).Get(ctx, cmName, metav1.GetOptions{}); getErr == nil && cm != nil {
				if needBaseSeatunnel {
					if raw, ok := cm.Data["seatunnel.yaml"]; ok && strings.TrimSpace(raw) != "" {
						submitReq.BaseSeatunnelYAML = raw
					}
				}
				if needBaseMasterHz {
					if raw, ok := cm.Data["hazelcast-master.yaml"]; ok && strings.TrimSpace(raw) != "" {
						submitReq.BaseHazelcastMasterYAML = raw
					}
				}
			}
		}
	}
	assembled, err := AssembleApplicationResources(&submitReq)
	if err != nil {
		return nil, err
	}
	ns := assembled.Namespace
	warnings, err := a.validateUserManagedResources(ctx, clientset, ns, cfg.ServiceAccount, assembled)
	if err != nil {
		return nil, err
	}
	if assembled.TemplateRuntimeConfigMap != nil {
		if err := a.ensureTemplateRuntimeConfigMap(ctx, clientset, assembled.TemplateRuntimeConfigMap); err != nil {
			return nil, err
		}
	}

	var createdJob *batchv1.Job
	createdJob, err = clientset.BatchV1().Jobs(ns).Create(ctx, assembled.Job, metav1.CreateOptions{})
	if err != nil {
		if isAmbiguousK8sWriteError(err) {
			_ = a.deleteApplicationWithClient(ctx, clientset, ns, assembled.ApplicationID)
		}
		return nil, fmt.Errorf("k8s: create application owner job %q failed: %w", assembled.ApplicationID, err)
	}

	ownerRef := buildJobOwnerReference(createdJob)
	compensate := func(cause error) error {
		if cleanErr := a.deleteApplicationWithClient(ctx, clientset, ns, assembled.ApplicationID); cleanErr != nil {
			return fmt.Errorf("%w (cleanup also failed: %v)", cause, cleanErr)
		}
		return cause
	}

	if assembled.Secret != nil {
		assembled.Secret.OwnerReferences = []metav1.OwnerReference{ownerRef}
		if _, err := clientset.CoreV1().Secrets(ns).Create(ctx, assembled.Secret, metav1.CreateOptions{}); err != nil {
			return nil, compensate(fmt.Errorf("k8s: create application secret %q failed: %w", assembled.Secret.Name, err))
		}
	}
	if assembled.Service != nil {
		assembled.Service.OwnerReferences = []metav1.OwnerReference{ownerRef}
		if _, err := clientset.CoreV1().Services(ns).Create(ctx, assembled.Service, metav1.CreateOptions{}); err != nil {
			return nil, compensate(fmt.Errorf("k8s: create application headless service %q failed: %w", assembled.Service.Name, err))
		}
	}
	restNodePortServiceName := ""
	if assembled.RestNodePortService != nil {
		assembled.RestNodePortService.OwnerReferences = []metav1.OwnerReference{ownerRef}
		if _, err := clientset.CoreV1().Services(ns).Create(ctx, assembled.RestNodePortService, metav1.CreateOptions{}); err != nil {
			return nil, compensate(fmt.Errorf("k8s: create application rest nodeport service %q failed: %w", assembled.RestNodePortService.Name, err))
		}
		restNodePortServiceName = assembled.RestNodePortService.Name
	}
	for _, cm := range assembled.ConfigMaps {
		cm.OwnerReferences = []metav1.OwnerReference{ownerRef}
		if _, err := clientset.CoreV1().ConfigMaps(ns).Create(ctx, cm, metav1.CreateOptions{}); err != nil {
			return nil, compensate(fmt.Errorf("k8s: create application configmap %q failed: %w", cm.Name, err))
		}
	}

	patchPayload := []byte(`[{"op":"replace","path":"/spec/suspend","value":false}]`)
	if _, err := clientset.BatchV1().Jobs(ns).Patch(ctx, createdJob.Name, types.JSONPatchType, patchPayload, metav1.PatchOptions{}); err != nil {
		return nil, compensate(fmt.Errorf("k8s: start application job %q failed: %w", createdJob.Name, err))
	}

	return &ApplicationSubmitResult{
		ApplicationID:          assembled.ApplicationID,
		Namespace:              ns,
		JobUID:                 string(createdJob.UID),
		RestNodePortService:    restNodePortServiceName,
		RestNodePortAPIMode:    assembled.RestNodePortAPIMode,
		RestNodePortTargetPort: assembled.RestNodePortTargetPort,
		Warnings:               warnings,
	}, nil
}

func buildJobOwnerReference(job *batchv1.Job) metav1.OwnerReference {
	f := false
	return metav1.OwnerReference{
		APIVersion:         "batch/v1",
		Kind:               "Job",
		Name:               job.Name,
		UID:                job.UID,
		Controller:         &f,
		BlockOwnerDeletion: &f,
	}
}

func isAmbiguousK8sWriteError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return true
	}
	var statusErr *apierrors.StatusError
	if errors.As(err, &statusErr) {
		code := statusErr.ErrStatus.Code
		return code == 0 || code >= 500
	}
	return false
}

func (a *ApplicationManager) validateUserManagedResources(ctx context.Context, clientset kubernetes.Interface, ns, serviceAccount string, assembled *AssembledApplication) ([]string, error) {
	warnings := make([]string, 0)
	if sa := strings.TrimSpace(serviceAccount); sa != "" {
		if _, err := clientset.CoreV1().ServiceAccounts(ns).Get(ctx, sa, metav1.GetOptions{}); err != nil {
			if apierrors.IsForbidden(err) {
				warnings = append(warnings, fmt.Sprintf("no permission to verify serviceaccount %q in namespace %q", sa, ns))
			} else if apierrors.IsNotFound(err) {
				return nil, fmt.Errorf("k8s: serviceaccount %q not found in namespace %q", sa, ns)
			} else {
				return nil, fmt.Errorf("k8s: verify serviceaccount %q failed: %w", sa, err)
			}
		}
	}
	for cmName, keys := range assembled.ReferencedConfigMaps {
		cm, err := clientset.CoreV1().ConfigMaps(ns).Get(ctx, cmName, metav1.GetOptions{})
		if err != nil {
			if apierrors.IsForbidden(err) {
				warnings = append(warnings, fmt.Sprintf("no permission to verify configmap %q in namespace %q", cmName, ns))
				continue
			}
			return nil, fmt.Errorf("k8s: referenced configmap %q unavailable in namespace %q: %w", cmName, ns, err)
		}
		for _, key := range keys {
			_, inData := cm.Data[key]
			_, inBin := cm.BinaryData[key]
			if !inData && !inBin {
				return nil, fmt.Errorf("k8s: configmap %q is missing key %q", cmName, key)
			}
		}
	}
	for secretName, keys := range assembled.ReferencedSecrets {
		sec, err := clientset.CoreV1().Secrets(ns).Get(ctx, secretName, metav1.GetOptions{})
		if err != nil {
			if apierrors.IsForbidden(err) {
				warnings = append(warnings, fmt.Sprintf("no permission to verify secret %q in namespace %q", secretName, ns))
				continue
			}
			return nil, fmt.Errorf("k8s: referenced secret %q unavailable in namespace %q: %w", secretName, ns, err)
		}
		for _, key := range keys {
			_, inData := sec.Data[key]
			_, inStr := sec.StringData[key]
			if !inData && !inStr {
				return nil, fmt.Errorf("k8s: secret %q is missing key %q", secretName, key)
			}
		}
	}
	return warnings, nil
}

func (a *ApplicationManager) CancelApplication(ctx context.Context, hostID uint, namespace, appID string) error {
	clientset, err := a.manager.Clientset(ctx, hostID)
	if err != nil {
		return err
	}
	return a.deleteApplicationWithClient(ctx, clientset, namespace, appID)
}

func (a *ApplicationManager) deleteApplicationWithClient(ctx context.Context, clientset kubernetes.Interface, namespace, appID string) error {
	if strings.TrimSpace(appID) == "" {
		return fmt.Errorf("k8s: application id is required")
	}
	var errs []string
	fg := metav1.DeletePropagationForeground
	if err := clientset.BatchV1().Jobs(namespace).Delete(ctx, appID, metav1.DeleteOptions{PropagationPolicy: &fg}); err != nil && !apierrors.IsNotFound(err) {
		if apierrors.IsForbidden(err) {
			deadlinePatch := []byte(fmt.Sprintf(`{"metadata":{"annotations":{"%s":"true"}},"spec":{"activeDeadlineSeconds":1,"suspend":false}}`, AppCanceledAnnotationKey))
			if _, patchErr := clientset.BatchV1().Jobs(namespace).Patch(ctx, appID, types.MergePatchType, deadlinePatch, metav1.PatchOptions{}); patchErr != nil && !apierrors.IsNotFound(patchErr) {
				errs = append(errs, fmt.Sprintf("terminate job via activeDeadlineSeconds after forbidden delete: %v", patchErr))
			}
		} else {
			errs = append(errs, fmt.Sprintf("delete job: %v", err))
		}
	}
	zero := int64(0)
	bg := metav1.DeletePropagationBackground
	workerSelector := fmt.Sprintf("%s=%s,%s=%s", AppLabelApplicationID, appID, AppLabelRole, AppRoleWorker)
	if err := clientset.CoreV1().Pods(namespace).DeleteCollection(ctx, metav1.DeleteOptions{GracePeriodSeconds: &zero, PropagationPolicy: &bg}, metav1.ListOptions{LabelSelector: workerSelector}); err != nil && !apierrors.IsNotFound(err) && !apierrors.IsForbidden(err) {
		errs = append(errs, fmt.Sprintf("delete worker pods: %v", err))
	}
	appSelector := fmt.Sprintf("%s=%s", AppLabelApplicationID, appID)
	if err := clientset.CoreV1().Pods(namespace).DeleteCollection(ctx, metav1.DeleteOptions{PropagationPolicy: &bg}, metav1.ListOptions{LabelSelector: appSelector}); err != nil && !apierrors.IsNotFound(err) && !apierrors.IsForbidden(err) {
		errs = append(errs, fmt.Sprintf("delete app pods: %v", err))
	}
	if err := clientset.CoreV1().Services(namespace).Delete(ctx, appID, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) && !apierrors.IsForbidden(err) {
		errs = append(errs, fmt.Sprintf("delete headless service: %v", err))
	}
	if restSvcName := ApplicationRestNodePortServiceName(appID); restSvcName != "" {
		if err := clientset.CoreV1().Services(namespace).Delete(ctx, restSvcName, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) && !apierrors.IsForbidden(err) {
			errs = append(errs, fmt.Sprintf("delete rest nodeport service: %v", err))
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("k8s: delete application %q failed: %s", appID, strings.Join(errs, "; "))
	}
	return nil
}

func (a *ApplicationManager) DeleteApplicationService(ctx context.Context, hostID uint, namespace, serviceName string) error {
	svcName := strings.TrimSpace(serviceName)
	if svcName == "" || hostID == 0 || a == nil || a.manager == nil {
		return nil
	}
	ns := strings.TrimSpace(namespace)
	if ns == "" {
		ns = "default"
	}
	clientset, err := a.manager.Clientset(ctx, hostID)
	if err != nil {
		return err
	}
	if err := clientset.CoreV1().Services(ns).Delete(ctx, svcName, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) && !apierrors.IsForbidden(err) {
		return err
	}
	return nil
}

func (a *ApplicationManager) DeleteRestNodePortService(ctx context.Context, hostID uint, namespace, serviceName string) error {
	svcName := strings.TrimSpace(serviceName)
	if svcName == "" || hostID == 0 || a == nil || a.manager == nil {
		return nil
	}
	ns := strings.TrimSpace(namespace)
	if ns == "" {
		ns = "default"
	}
	clientset, err := a.manager.Clientset(ctx, hostID)
	if err != nil {
		return err
	}
	if err := clientset.CoreV1().Services(ns).Delete(ctx, svcName, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	return nil
}

func extractExternalHost(externalBaseURL string) string {
	raw := strings.TrimSpace(externalBaseURL)
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(parsed.Hostname())
}

func (a *ApplicationManager) ResolveRestNodePortEndpoint(ctx context.Context, hostID uint, namespace, serviceName, externalBaseURL string) (baseURL string, targetPort int, portName string, err error) {
	if a == nil || a.manager == nil {
		return "", 0, "", fmt.Errorf("k8s: client manager is required to resolve rest nodeport endpoint")
	}
	svcName := strings.TrimSpace(serviceName)
	if hostID == 0 || svcName == "" {
		return "", 0, "", fmt.Errorf("k8s: host_id and service_name are required")
	}
	ns := strings.TrimSpace(namespace)
	if ns == "" {
		ns = "default"
	}
	clientset, err := a.manager.Clientset(ctx, hostID)
	if err != nil {
		return "", 0, "", err
	}
	svc, err := clientset.CoreV1().Services(ns).Get(ctx, svcName, metav1.GetOptions{})
	if err != nil {
		return "", 0, "", fmt.Errorf("k8s: get rest nodeport service %q failed: %w", svcName, err)
	}
	nodePort := 0
	for _, p := range svc.Spec.Ports {
		if p.NodePort > 0 {
			nodePort = int(p.NodePort)
			targetPort = int(p.Port)
			portName = strings.TrimSpace(p.Name)
			break
		}
	}
	if nodePort <= 0 {
		return "", 0, "", fmt.Errorf("k8s: rest service %q has no allocated nodePort", svcName)
	}
	host := extractExternalHost(externalBaseURL)
	if host == "" {
		apiHost, hostErr := a.manager.APIHost(ctx, hostID)
		if hostErr != nil {
			return "", 0, "", hostErr
		}
		host = apiHost
	}
	return "http://" + net.JoinHostPort(host, strconv.Itoa(nodePort)), targetPort, portName, nil
}

func (a *ApplicationManager) GetApplicationStatus(ctx context.Context, hostID uint, namespace, appID string) (*ApplicationRuntimeStatus, error) {
	clientset, err := a.manager.Clientset(ctx, hostID)
	if err != nil {
		return nil, err
	}
	job, err := clientset.BatchV1().Jobs(namespace).Get(ctx, appID, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			return &ApplicationRuntimeStatus{
				ApplicationID: appID,
				Namespace:     namespace,
				State:         AppStateUnknown,
				Pods:          []ApplicationPodSummary{},
			}, nil
		}
		return nil, fmt.Errorf("k8s: get application job %q failed: %w", appID, err)
	}
	selector := fmt.Sprintf("%s=%s", AppLabelApplicationID, appID)
	podList, err := clientset.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: selector})
	var pods []corev1.Pod
	if err == nil && podList != nil {
		pods = podList.Items
	}
	return buildApplicationRuntimeStatus(namespace, job, pods), nil
}

func (a *ApplicationManager) ListApplications(ctx context.Context, hostID uint, namespace, extraLabelSelector string) (map[string]*ApplicationRuntimeStatus, error) {
	clientset, err := a.manager.Clientset(ctx, hostID)
	if err != nil {
		return nil, err
	}
	selector := AppLabelApplicationID
	if trimmed := strings.TrimSpace(extraLabelSelector); trimmed != "" {
		selector = selector + "," + trimmed
	}
	jobs, err := clientset.BatchV1().Jobs(namespace).List(ctx, metav1.ListOptions{LabelSelector: selector})
	if err != nil {
		return nil, fmt.Errorf("k8s: list application jobs failed: %w", err)
	}
	podsList, err := clientset.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: AppLabelApplicationID})
	podsByApp := map[string][]corev1.Pod{}
	if err == nil && podsList != nil {
		for _, p := range podsList.Items {
			if id := p.Labels[AppLabelApplicationID]; id != "" {
				podsByApp[id] = append(podsByApp[id], p)
			}
		}
	}
	out := make(map[string]*ApplicationRuntimeStatus, len(jobs.Items))
	for i := range jobs.Items {
		j := &jobs.Items[i]
		appID := j.Labels[AppLabelApplicationID]
		if appID == "" {
			appID = j.Name
		}
		out[appID] = buildApplicationRuntimeStatus(namespace, j, podsByApp[appID])
	}
	return out, nil
}

func buildApplicationRuntimeStatus(namespace string, job *batchv1.Job, pods []corev1.Pod) *ApplicationRuntimeStatus {
	appID := job.Labels[AppLabelApplicationID]
	if appID == "" {
		appID = job.Name
	}
	res := &ApplicationRuntimeStatus{
		ApplicationID: appID,
		Namespace:     namespace,
		State:         AppStateDeploying,
		Pods:          make([]ApplicationPodSummary, 0, len(pods)),
	}
	if job.Status.StartTime != nil {
		t := job.Status.StartTime.Time.UTC()
		res.StartTime = &t
	}
	if job.Status.CompletionTime != nil {
		t := job.Status.CompletionTime.Time.UTC()
		res.CompletionTime = &t
	}
	var podFailureHints []string
	for i := range pods {
		p := &pods[i]
		summary := summarizeApplicationPod(p)
		res.Pods = append(res.Pods, summary)
		switch summary.Role {
		case AppRoleMaster:
			res.MasterPodName = summary.Name
			if summary.PodIP != "" {
				res.MasterPodIP = summary.PodIP
			}
			if summary.Ready {
				res.MasterReady = true
			}
		case AppRoleWorker:
			res.TotalWorkers++
			if p.Status.Phase == corev1.PodRunning {
				res.RunningWorkers++
			}
		}
		if summary.WaitingReason != "" && !IsStartupWaitingReason(summary.WaitingReason) {
			podFailureHints = append(podFailureHints, fmt.Sprintf("%s: %s %s", summary.Name, summary.WaitingReason, summary.Message))
		}
	}
	sort.Slice(res.Pods, func(i, j int) bool {
		if res.Pods[i].Role != res.Pods[j].Role {
			return res.Pods[i].Role == AppRoleMaster
		}
		return res.Pods[i].Name < res.Pods[j].Name
	})

	canceled := isJobMarkedCanceled(job)
	for _, cond := range job.Status.Conditions {
		if cond.Type == batchv1.JobFailed && cond.Status == corev1.ConditionTrue {
			if canceled && isDeadlineExceededCondition(cond) {
				res.State = AppStateCanceled
				res.FailureReason = ""
				return res
			}
			res.State = AppStateFailed
			res.FailureReason = strings.TrimSpace(cond.Reason + ": " + cond.Message)
			if res.FailureReason == ":" {
				res.FailureReason = "Kubernetes Job failed"
			}
			return res
		}
		if cond.Type == batchv1.JobComplete && cond.Status == corev1.ConditionTrue {
			res.State = AppStateSucceeded
			return res
		}
	}
	if canceled && job.Status.Active == 0 && job.Status.Succeeded == 0 && (job.DeletionTimestamp != nil || (job.Spec.ActiveDeadlineSeconds != nil && *job.Spec.ActiveDeadlineSeconds == 1)) {
		res.State = AppStateCanceled
		res.FailureReason = ""
		return res
	}
	if job.Status.Failed > 0 {
		res.State = AppStateFailed
		if len(podFailureHints) > 0 {
			res.FailureReason = strings.Join(podFailureHints, "; ")
		} else {
			res.FailureReason = "Kubernetes Job pod failed"
		}
		return res
	}
	if job.Status.Succeeded > 0 {
		res.State = AppStateSucceeded
		return res
	}
	if job.Status.Active > 0 && (res.RunningWorkers > 0 || res.MasterReady) {
		res.State = AppStateRunning
	} else {
		res.State = AppStateDeploying
	}
	if len(podFailureHints) > 0 && res.FailureReason == "" {
		res.FailureReason = strings.Join(podFailureHints, "; ")
	}
	return res
}

func IsStartupWaitingReason(reason string) bool {
	switch strings.TrimSpace(reason) {
	case "ContainerCreating", "PodInitializing":
		return true
	default:
		return false
	}
}

func isJobMarkedCanceled(job *batchv1.Job) bool {
	if job == nil || len(job.Annotations) == 0 {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(job.Annotations[AppCanceledAnnotationKey]), "true")
}

func isDeadlineExceededCondition(cond batchv1.JobCondition) bool {
	if strings.EqualFold(strings.TrimSpace(cond.Reason), "DeadlineExceeded") {
		return true
	}
	return strings.Contains(strings.ToLower(strings.TrimSpace(cond.Message)), "active longer than specified deadline")
}

func resolveApplicationPodRole(p *corev1.Pod) string {
	if p == nil {
		return ""
	}
	if role := strings.ToLower(strings.TrimSpace(p.Labels[AppLabelRole])); role != "" {
		return role
	}
	lowerName := strings.ToLower(strings.TrimSpace(p.Name))
	switch {
	case strings.Contains(lowerName, "-worker"):
		return AppRoleWorker
	case strings.Contains(lowerName, "-master"):
		return AppRoleMaster
	default:
		return ""
	}
}

func resolveApplicationPodStartTime(p *corev1.Pod) time.Time {
	if p == nil {
		return time.Time{}
	}
	if p.Status.StartTime != nil && !p.Status.StartTime.IsZero() {
		return p.Status.StartTime.Time.UTC()
	}
	if !p.CreationTimestamp.IsZero() {
		return p.CreationTimestamp.Time.UTC()
	}
	return time.Time{}
}

func summarizeApplicationPod(p *corev1.Pod) ApplicationPodSummary {
	summary := ApplicationPodSummary{
		Name:     p.Name,
		Role:     resolveApplicationPodRole(p),
		Phase:    string(p.Status.Phase),
		PodIP:    p.Status.PodIP,
		NodeName: p.Spec.NodeName,
	}
	if !p.CreationTimestamp.IsZero() {
		summary.CreatedAt = p.CreationTimestamp.UTC().Format(time.RFC3339)
	}
	if started := resolveApplicationPodStartTime(p); !started.IsZero() {
		summary.StartedAt = started.Format(time.RFC3339)
	}
	for _, cond := range p.Status.Conditions {
		if cond.Type == corev1.PodReady && cond.Status == corev1.ConditionTrue {
			summary.Ready = true
		}
		if cond.Type == corev1.PodScheduled && cond.Status == corev1.ConditionFalse && cond.Reason != "" {
			summary.WaitingReason = cond.Reason
			summary.Message = cond.Message
		}
	}
	for _, cs := range p.Status.ContainerStatuses {
		summary.RestartCount += cs.RestartCount
		if cs.State.Waiting != nil && cs.State.Waiting.Reason != "" {
			summary.WaitingReason = cs.State.Waiting.Reason
			summary.Message = cs.State.Waiting.Message
		}
		if cs.State.Terminated != nil && cs.State.Terminated.ExitCode != 0 {
			summary.WaitingReason = cs.State.Terminated.Reason
			if summary.WaitingReason == "" {
				summary.WaitingReason = fmt.Sprintf("ExitCode(%d)", cs.State.Terminated.ExitCode)
			}
			summary.Message = cs.State.Terminated.Message
		}
	}
	return summary
}

func (a *ApplicationManager) GetApplicationPods(ctx context.Context, hostID uint, namespace, appID string) ([]*PodInfo, error) {
	if strings.TrimSpace(appID) == "" {
		return []*PodInfo{}, nil
	}
	clientset, err := a.manager.Clientset(ctx, hostID)
	if err != nil {
		return nil, err
	}
	selector := fmt.Sprintf("%s=%s", AppLabelApplicationID, strings.TrimSpace(appID))
	podList, err := clientset.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: selector})
	if err != nil {
		return nil, fmt.Errorf("k8s: list application pods failed: %w", err)
	}
	infos := make([]*PodInfo, 0, len(podList.Items))
	for i := range podList.Items {
		pod := &podList.Items[i]
		info := podToInfo(pod)
		if role := resolveApplicationPodRole(pod); role != "" {
			info.Role = role
		}
		if info.StartedAt.IsZero() {
			info.StartedAt = resolveApplicationPodStartTime(pod)
		}
		if info.WaitingReason == "" {
			summary := summarizeApplicationPod(pod)
			info.WaitingReason = summary.WaitingReason
		}
		infos = append(infos, info)
	}
	sort.Slice(infos, func(i, j int) bool {
		if infos[i].Role != infos[j].Role {
			return infos[i].Role == AppRoleMaster
		}
		return infos[i].Name < infos[j].Name
	})
	return infos, nil
}

func (a *ApplicationManager) GetApplicationPodLogs(ctx context.Context, hostID uint, namespace, appID, podName string, tailLines int64, since *time.Time) (string, error) {
	return a.GetApplicationPodLogsWithOptions(ctx, hostID, namespace, appID, podName, tailLines, &PodLogReadOptions{SinceTime: since})
}

func (a *ApplicationManager) GetApplicationPodLogsWithOptions(ctx context.Context, hostID uint, namespace, appID, podName string, tailLines int64, options *PodLogReadOptions) (string, error) {
	trimmedPod := strings.TrimSpace(podName)
	if trimmedPod == "" {
		return "", fmt.Errorf("k8s: pod name is required")
	}
	clientset, err := a.manager.Clientset(ctx, hostID)
	if err != nil {
		return "", err
	}
	selector := fmt.Sprintf("%s=%s", AppLabelApplicationID, strings.TrimSpace(appID))
	podList, err := clientset.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: selector})
	if err != nil {
		return "", fmt.Errorf("k8s: list application pods failed: %w", err)
	}
	var matchedPod *corev1.Pod
	for i := range podList.Items {
		if podList.Items[i].Name == trimmedPod {
			matchedPod = &podList.Items[i]
			break
		}
	}
	if matchedPod == nil {
		return "", fmt.Errorf("k8s: pod %q does not belong to application %q", trimmedPod, appID)
	}
	tailLines = ClampPodLogTailLines(tailLines, 500)
	limitBytes := PodLogLimitBytesForTailLines(tailLines)
	opts := &corev1.PodLogOptions{
		TailLines:  &tailLines,
		LimitBytes: &limitBytes,
	}
	if options != nil && options.SinceTime != nil {
		t := metav1.NewTime(*options.SinceTime)
		opts.SinceTime = &t
	}
	if options != nil {
		opts.Previous = options.Previous
	}
	for _, c := range matchedPod.Spec.Containers {
		if c.Name == AppContainerName {
			opts.Container = AppContainerName
			break
		}
	}
	stream, err := clientset.CoreV1().Pods(namespace).GetLogs(trimmedPod, opts).Stream(ctx)
	if err != nil {
		return "", fmt.Errorf("k8s: read logs for pod %q failed: %w", trimmedPod, err)
	}
	defer stream.Close()
	raw, err := io.ReadAll(io.LimitReader(stream, limitBytes))
	if err != nil {
		return "", fmt.Errorf("k8s: read logs stream for pod %q failed: %w", trimmedPod, err)
	}
	return string(raw), nil
}

func (a *ApplicationManager) GetApplicationPodHeadLogs(ctx context.Context, hostID uint, namespace, appID, podName string, lines int64) (string, error) {
	return a.GetApplicationPodHeadLogsWithOptions(ctx, hostID, namespace, appID, podName, lines, nil)
}

func (a *ApplicationManager) GetApplicationPodHeadLogsWithOptions(ctx context.Context, hostID uint, namespace, appID, podName string, lines int64, options *PodLogReadOptions) (string, error) {
	clamped := ClampPodLogTailLines(lines, 500)
	limitBytes := PodLogLimitBytesForTailLines(clamped)
	stream, err := a.StreamApplicationPodLogsWithOptions(ctx, hostID, namespace, appID, podName, limitBytes, options)
	if err != nil {
		return "", err
	}
	defer stream.Close()
	data, err := readFirstNLogLines(stream, clamped, limitBytes)
	if err != nil {
		return "", fmt.Errorf("k8s: read head logs for pod %q failed: %w", podName, err)
	}
	return data, nil
}

func (a *ApplicationManager) StreamApplicationPodLogs(ctx context.Context, hostID uint, namespace, appID, podName string, maxBytes int64) (io.ReadCloser, error) {
	return a.StreamApplicationPodLogsWithOptions(ctx, hostID, namespace, appID, podName, maxBytes, nil)
}

func (a *ApplicationManager) StreamApplicationPodLogsWithOptions(ctx context.Context, hostID uint, namespace, appID, podName string, maxBytes int64, options *PodLogReadOptions) (io.ReadCloser, error) {
	trimmedPod := strings.TrimSpace(podName)
	if trimmedPod == "" {
		return nil, fmt.Errorf("k8s: pod name is required")
	}
	clientset, err := a.manager.Clientset(ctx, hostID)
	if err != nil {
		return nil, err
	}
	selector := fmt.Sprintf("%s=%s", AppLabelApplicationID, strings.TrimSpace(appID))
	podList, err := clientset.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: selector})
	if err != nil {
		return nil, fmt.Errorf("k8s: list application pods failed: %w", err)
	}
	var matchedPod *corev1.Pod
	for i := range podList.Items {
		if podList.Items[i].Name == trimmedPod {
			matchedPod = &podList.Items[i]
			break
		}
	}
	if matchedPod == nil {
		return nil, fmt.Errorf("k8s: pod %q does not belong to application %q", trimmedPod, appID)
	}
	limitBytes := ClampPodLogDownloadBytes(maxBytes)
	opts := &corev1.PodLogOptions{
		LimitBytes: &limitBytes,
	}
	if options != nil && options.SinceTime != nil {
		since := metav1.NewTime(*options.SinceTime)
		opts.SinceTime = &since
	}
	if options != nil {
		opts.Previous = options.Previous
	}
	for _, c := range matchedPod.Spec.Containers {
		if c.Name == AppContainerName {
			opts.Container = AppContainerName
			break
		}
	}
	stream, err := clientset.CoreV1().Pods(namespace).GetLogs(trimmedPod, opts).Stream(ctx)
	if err != nil {
		return nil, fmt.Errorf("k8s: stream logs for pod %q failed: %w", trimmedPod, err)
	}
	return &limitedReadCloser{
		Reader: io.LimitReader(stream, limitBytes),
		closer: stream,
	}, nil
}

func (a *ApplicationManager) GetApplicationEvents(ctx context.Context, hostID uint, namespace, appID string) ([]ApplicationEvent, error) {
	clientset, err := a.manager.Clientset(ctx, hostID)
	if err != nil {
		return nil, err
	}
	objectNames := map[string]bool{appID: true}
	selector := fmt.Sprintf("%s=%s", AppLabelApplicationID, appID)
	if pods, err := clientset.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: selector}); err == nil && pods != nil {
		for _, p := range pods.Items {
			objectNames[p.Name] = true
		}
	}

	const maxPerObjectEventQueries = 20
	const fallbackEventListLimit int64 = 500
	rawEvents := make([]corev1.Event, 0)
	seenEvents := map[string]bool{}
	appendFiltered := func(items []corev1.Event) {
		for _, ev := range items {
			if !objectNames[ev.InvolvedObject.Name] {
				continue
			}
			key := string(ev.UID)
			if key == "" {
				key = ev.Name + "|" + ev.InvolvedObject.Name + "|" + ev.Reason + "|" + ev.Message
			}
			if seenEvents[key] {
				continue
			}
			seenEvents[key] = true
			rawEvents = append(rawEvents, ev)
		}
	}

	if len(objectNames) <= maxPerObjectEventQueries {
		sortedNames := make([]string, 0, len(objectNames))
		for name := range objectNames {
			sortedNames = append(sortedNames, name)
		}
		sort.Strings(sortedNames)
		for _, name := range sortedNames {
			evList, listErr := clientset.CoreV1().Events(namespace).List(ctx, metav1.ListOptions{
				FieldSelector: fields.OneTermEqualSelector("involvedObject.name", name).String(),
			})
			if listErr != nil {
				if apierrors.IsForbidden(listErr) {
					return []ApplicationEvent{}, nil
				}
				return nil, fmt.Errorf("k8s: list events failed: %w", listErr)
			}
			appendFiltered(evList.Items)
		}
	} else {
		evList, listErr := clientset.CoreV1().Events(namespace).List(ctx, metav1.ListOptions{
			Limit: fallbackEventListLimit,
		})
		if listErr != nil {
			if apierrors.IsForbidden(listErr) {
				return []ApplicationEvent{}, nil
			}
			return nil, fmt.Errorf("k8s: list events failed: %w", listErr)
		}
		appendFiltered(evList.Items)
	}

	events := make([]ApplicationEvent, 0, len(rawEvents))
	for _, ev := range rawEvents {
		item := ApplicationEvent{
			Type:         ev.Type,
			Reason:       ev.Reason,
			Message:      ev.Message,
			InvolvedKind: ev.InvolvedObject.Kind,
			InvolvedName: ev.InvolvedObject.Name,
			Count:        ev.Count,
		}
		if !ev.FirstTimestamp.IsZero() {
			item.FirstTimestamp = ev.FirstTimestamp.UTC().Format(time.RFC3339)
		} else if !ev.EventTime.IsZero() {
			item.FirstTimestamp = ev.EventTime.UTC().Format(time.RFC3339)
		}
		if !ev.LastTimestamp.IsZero() {
			item.LastTimestamp = ev.LastTimestamp.UTC().Format(time.RFC3339)
		} else {
			item.LastTimestamp = item.FirstTimestamp
		}
		events = append(events, item)
	}
	sort.Slice(events, func(i, j int) bool {
		return events[i].LastTimestamp < events[j].LastTimestamp
	})
	return events, nil
}

func (a *ApplicationManager) GetApplicationLogs(ctx context.Context, hostID uint, namespace, appID, role, podName string, tailLines int64) (*ApplicationLogResult, error) {
	clientset, err := a.manager.Clientset(ctx, hostID)
	if err != nil {
		return nil, err
	}
	selector := fmt.Sprintf("%s=%s", AppLabelApplicationID, appID)
	podList, err := clientset.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: selector})
	if err != nil {
		return nil, fmt.Errorf("k8s: list application pods failed: %w", err)
	}
	summaries := make([]ApplicationPodSummary, 0, len(podList.Items))
	for i := range podList.Items {
		summaries = append(summaries, summarizeApplicationPod(&podList.Items[i]))
	}
	sort.Slice(summaries, func(i, j int) bool {
		if summaries[i].Role != summaries[j].Role {
			return summaries[i].Role == AppRoleMaster
		}
		return summaries[i].Name < summaries[j].Name
	})

	normRole := strings.ToLower(strings.TrimSpace(role))
	if normRole != AppRoleWorker {
		normRole = AppRoleMaster
	}
	selectedPod := ""
	if trimmed := strings.TrimSpace(podName); trimmed != "" {

		for _, p := range summaries {
			if p.Name == trimmed {
				selectedPod = p.Name
				if p.Role != "" {
					normRole = p.Role
				}
				break
			}
		}
		if selectedPod == "" {
			return nil, fmt.Errorf("k8s: pod %q does not belong to application %q", trimmed, appID)
		}
	} else {
		for _, p := range summaries {
			if p.Role == normRole {
				selectedPod = p.Name
				break
			}
		}
		if selectedPod == "" && len(summaries) > 0 {
			selectedPod = summaries[0].Name
		}
	}
	result := &ApplicationLogResult{
		ApplicationID: appID,
		PodName:       selectedPod,
		Role:          normRole,
		Pods:          summaries,
	}
	if selectedPod == "" {
		return result, nil
	}
	tailLines = ClampPodLogTailLines(tailLines, 500)
	limitBytes := PodLogLimitBytesForTailLines(tailLines)
	stream, err := clientset.CoreV1().Pods(namespace).GetLogs(selectedPod, &corev1.PodLogOptions{
		Container:  AppContainerName,
		TailLines:  &tailLines,
		LimitBytes: &limitBytes,
	}).Stream(ctx)
	if err != nil {
		return result, fmt.Errorf("k8s: read logs for pod %q failed: %w", selectedPod, err)
	}
	defer stream.Close()
	raw, err := io.ReadAll(io.LimitReader(stream, limitBytes))
	if err != nil {
		return result, fmt.Errorf("k8s: read logs stream for pod %q failed: %w", selectedPod, err)
	}
	result.Logs = string(raw)
	return result, nil
}

func (a *ApplicationManager) VerifyServiceAccountExists(ctx context.Context, hostID uint, namespace, saName string) (exists bool, forbidden bool, err error) {
	clientset, err := a.manager.Clientset(ctx, hostID)
	if err != nil {
		return false, false, err
	}
	_, getErr := clientset.CoreV1().ServiceAccounts(namespace).Get(ctx, strings.TrimSpace(saName), metav1.GetOptions{})
	if getErr == nil {
		return true, false, nil
	}
	if apierrors.IsNotFound(getErr) {
		return false, false, nil
	}
	if apierrors.IsForbidden(getErr) {
		return false, true, nil
	}
	return false, false, getErr
}

func (a *ApplicationManager) EnsureManagedAppConfigMap(ctx context.Context, hostID uint, namespace, cmName, clusterCode string, clusterID uint, files map[string]string) error {
	clientset, err := a.manager.Clientset(ctx, hostID)
	if err != nil {
		return err
	}
	for k := range files {
		if !reDataKey.MatchString(k) {
			return fmt.Errorf("k8s: invalid configmap file key %q", k)
		}
	}
	labels := sessionLabels(clusterCode, clusterID, "application-config")
	err = retry.RetryOnConflict(retry.DefaultRetry, func() error {
		existing, getErr := clientset.CoreV1().ConfigMaps(namespace).Get(ctx, cmName, metav1.GetOptions{})
		if apierrors.IsNotFound(getErr) {
			cm := &corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{Name: cmName, Namespace: namespace, Labels: labels},
				Data:       files,
			}
			if _, createErr := clientset.CoreV1().ConfigMaps(namespace).Create(ctx, cm, metav1.CreateOptions{}); createErr != nil {
				return fmt.Errorf("k8s: create managed app configmap %q failed: %w", cmName, createErr)
			}
			return nil
		}
		if getErr != nil {
			return fmt.Errorf("k8s: get managed app configmap %q failed: %w", cmName, getErr)
		}
		if !isOwnedByCluster(existing.Labels, clusterCode) {
			return errResourceConflict("configmap", cmName)
		}
		existing.Data = files
		if existing.Labels == nil {
			existing.Labels = map[string]string{}
		}
		for k, v := range labels {
			existing.Labels[k] = v
		}
		_, updateErr := clientset.CoreV1().ConfigMaps(namespace).Update(ctx, existing, metav1.UpdateOptions{})
		return updateErr
	})
	if err != nil {
		if strings.HasPrefix(err.Error(), "k8s:") {
			return err
		}
		return fmt.Errorf("k8s: update managed app configmap %q failed: %w", cmName, err)
	}
	return nil
}

func (a *ApplicationManager) ReadConfigMapByName(ctx context.Context, hostID uint, namespace, cmName string) (map[string]string, error) {
	clientset, err := a.manager.Clientset(ctx, hostID)
	if err != nil {
		return nil, err
	}
	cm, err := clientset.CoreV1().ConfigMaps(namespace).Get(ctx, cmName, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("k8s: read configmap %q failed: %w", cmName, err)
	}
	out := make(map[string]string, len(cm.Data))
	for k, v := range cm.Data {
		out[k] = v
	}
	return out, nil
}

func templateRuntimeLabelsMatch(existing, desired map[string]string) bool {
	if _, hasApp := existing[AppLabelApplicationID]; hasApp {
		return false
	}
	if _, hasJob := existing[AppLabelSTXJobInstanceID]; hasJob {
		return false
	}
	for k, v := range desired {
		if existing[k] != v {
			return false
		}
	}
	return true
}

func (a *ApplicationManager) ensureTemplateRuntimeConfigMap(ctx context.Context, clientset kubernetes.Interface, desired *corev1.ConfigMap) error {
	if desired == nil {
		return nil
	}
	clusterCode := strings.TrimSpace(desired.Labels[LabelClusterCodeKey])
	err := retry.OnError(retry.DefaultRetry, func(err error) bool {
		return apierrors.IsConflict(err) || apierrors.IsAlreadyExists(err)
	}, func() error {
		existing, getErr := clientset.CoreV1().ConfigMaps(desired.Namespace).Get(ctx, desired.Name, metav1.GetOptions{})
		if apierrors.IsNotFound(getErr) {
			cm := desired.DeepCopy()
			cm.OwnerReferences = nil
			_, createErr := clientset.CoreV1().ConfigMaps(desired.Namespace).Create(ctx, cm, metav1.CreateOptions{})
			return createErr
		}
		if getErr != nil {
			return getErr
		}
		if clusterCode != "" && !isOwnedByCluster(existing.Labels, clusterCode) {
			return errResourceConflict("configmap", desired.Name)
		}
		if maps.Equal(existing.Data, desired.Data) && templateRuntimeLabelsMatch(existing.Labels, desired.Labels) && len(existing.OwnerReferences) == 0 {
			return nil
		}
		updated := existing.DeepCopy()
		updated.Data = maps.Clone(desired.Data)
		if updated.Labels == nil {
			updated.Labels = map[string]string{}
		}
		delete(updated.Labels, AppLabelApplicationID)
		delete(updated.Labels, AppLabelSTXJobInstanceID)
		for k, v := range desired.Labels {
			updated.Labels[k] = v
		}
		updated.OwnerReferences = nil
		_, updateErr := clientset.CoreV1().ConfigMaps(desired.Namespace).Update(ctx, updated, metav1.UpdateOptions{})
		return updateErr
	})
	if err != nil {
		if strings.HasPrefix(err.Error(), "k8s:") {
			return err
		}
		return fmt.Errorf("k8s: ensure template runtime configmap %q failed: %w", desired.Name, err)
	}
	return nil
}

func (a *ApplicationManager) DeleteManagedAppConfigMap(ctx context.Context, hostID uint, namespace, cmName, clusterCode string) error {
	clientset, err := a.manager.Clientset(ctx, hostID)
	if err != nil {
		return err
	}
	cm, err := clientset.CoreV1().ConfigMaps(namespace).Get(ctx, cmName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !isOwnedByCluster(cm.Labels, clusterCode) {
		return nil
	}
	if err := clientset.CoreV1().ConfigMaps(namespace).Delete(ctx, cmName, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	return nil
}
