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

package installer

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/LeonYoah/stx/agent/internal/logger"
	"github.com/LeonYoah/stx/internal/clustermembers"
	seatunnelmeta "github.com/LeonYoah/stx/internal/seatunnel"
	"go.uber.org/zap"
	"gopkg.in/yaml.v3"
)

var (
	ErrPackageNotFound = errors.New("installation package not found")

	ErrChecksumMismatch = errors.New("package checksum mismatch")

	ErrDownloadFailed = errors.New("package download failed")

	ErrExtractionFailed = errors.New("package extraction failed")

	ErrConfigGenerationFailed = errors.New("configuration generation failed")

	ErrInstallDirNotWritable = errors.New("installation directory is not writable")

	ErrInvalidDeploymentMode = errors.New("invalid deployment mode")

	ErrInvalidNodeRole = errors.New("invalid node role")

	ErrInvalidMirrorSource = errors.New("invalid mirror source")
)

type MirrorSource string

const (
	MirrorAliyun MirrorSource = "aliyun"

	MirrorApache MirrorSource = "apache"

	MirrorHuaweiCloud MirrorSource = "huaweicloud"
)

var MirrorURLs = map[MirrorSource]string{
	MirrorAliyun:      "https://mirrors.aliyun.com/apache/seatunnel",
	MirrorApache:      "https://archive.apache.org/dist/seatunnel",
	MirrorHuaweiCloud: "https://mirrors.huaweicloud.com/apache/seatunnel",
}

var mavenRepoBaseURLs = map[MirrorSource]string{
	MirrorAliyun:      "https://maven.aliyun.com/repository/central",
	MirrorApache:      "https://repo.maven.apache.org/maven2",
	MirrorHuaweiCloud: "https://repo.huaweicloud.com/repository/maven",
}

type runtimeDependencySpec struct {
	GroupPath  string
	ArtifactID string
	Version    string
}

func (d runtimeDependencySpec) FileName() string {
	return fmt.Sprintf("%s-%s.jar", d.ArtifactID, d.Version)
}

var ossRuntimeDependencySpecs = []runtimeDependencySpec{
	{GroupPath: "com/aliyun/oss", ArtifactID: "aliyun-sdk-oss", Version: "3.13.2"},
	{GroupPath: "org/apache/hadoop", ArtifactID: "hadoop-aliyun", Version: "3.3.6"},
	{GroupPath: "org/jdom", ArtifactID: "jdom2", Version: "2.0.6"},
	{GroupPath: "io/netty", ArtifactID: "netty-buffer", Version: "4.1.89.Final"},
	{GroupPath: "io/netty", ArtifactID: "netty-common", Version: "4.1.89.Final"},
}

func GetDownloadURL(mirror MirrorSource, version string) string {
	baseURL, ok := MirrorURLs[mirror]
	if !ok {
		baseURL = MirrorURLs[MirrorAliyun]
	}

	return fmt.Sprintf("%s/%s/apache-seatunnel-%s-bin.tar.gz", baseURL, version, version)
}

func GetAllMirrorURLs(version string) map[MirrorSource]string {
	urls := make(map[MirrorSource]string)
	for mirror := range MirrorURLs {
		urls[mirror] = GetDownloadURL(mirror, version)
	}
	return urls
}

func ValidateMirrorSource(mirror MirrorSource) bool {
	_, ok := MirrorURLs[mirror]
	return ok
}

type InstallMode string

const (
	InstallModeOnline InstallMode = "online"

	InstallModeOffline InstallMode = "offline"
)

type DeploymentMode string

const (
	DeploymentModeHybrid DeploymentMode = "hybrid"

	DeploymentModeSeparated DeploymentMode = "separated"
)

type JobLogMode string

const (
	JobLogModeMixed  JobLogMode = "mixed"
	JobLogModePerJob JobLogMode = "per_job"
)

type NodeRole string

const (
	NodeRoleMaster NodeRole = "master"

	NodeRoleWorker NodeRole = "worker"

	NodeRoleMasterWorker NodeRole = "master/worker"
)

type InstallStep string

const (
	InstallStepDownload InstallStep = "download"

	InstallStepVerify InstallStep = "verify"

	InstallStepExtract InstallStep = "extract"

	InstallStepConfigureCluster InstallStep = "configure_cluster"

	InstallStepConfigureCheckpoint InstallStep = "configure_checkpoint"

	InstallStepConfigureIMAP InstallStep = "configure_imap"

	InstallStepConfigureJVM InstallStep = "configure_jvm"

	InstallStepInstallPlugins InstallStep = "install_plugins"

	InstallStepRegisterCluster InstallStep = "register_cluster"

	InstallStepComplete InstallStep = "complete"
)

type CheckpointStorageType string

const (
	CheckpointStorageLocalFile CheckpointStorageType = "LOCAL_FILE"

	CheckpointStorageHDFS CheckpointStorageType = "HDFS"

	CheckpointStorageOSS CheckpointStorageType = "OSS"

	CheckpointStorageS3 CheckpointStorageType = "S3"
)

type IMAPStorageType string

const (
	IMAPStorageDisabled  IMAPStorageType = "DISABLED"
	IMAPStorageLocalFile IMAPStorageType = "LOCAL_FILE"
	IMAPStorageHDFS      IMAPStorageType = "HDFS"
	IMAPStorageOSS       IMAPStorageType = "OSS"
	IMAPStorageS3        IMAPStorageType = "S3"
)

type CheckpointConfig struct {
	StorageType CheckpointStorageType `json:"storage_type"`

	Namespace string `json:"namespace"`

	HDFSNameNodeHost string `json:"hdfs_namenode_host,omitempty"`
	HDFSNameNodePort int    `json:"hdfs_namenode_port,omitempty"`

	KerberosPrincipal      string `json:"kerberos_principal,omitempty"`
	KerberosKeytabFilePath string `json:"kerberos_keytab_file_path,omitempty"`

	HDFSHAEnabled             bool   `json:"hdfs_ha_enabled,omitempty"`
	HDFSNameServices          string `json:"hdfs_name_services,omitempty"`
	HDFSHANamenodes           string `json:"hdfs_ha_namenodes,omitempty"`
	HDFSNamenodeRPCAddress1   string `json:"hdfs_namenode_rpc_address_1,omitempty"`
	HDFSNamenodeRPCAddress2   string `json:"hdfs_namenode_rpc_address_2,omitempty"`
	HDFSFailoverProxyProvider string `json:"hdfs_failover_proxy_provider,omitempty"`
	HdfsSitePath              string `json:"hdfs_site_path,omitempty"`
	DisableCache              *bool  `json:"disable_cache,omitempty"`

	StorageEndpoint       string `json:"storage_endpoint,omitempty"`
	StorageAccessKey      string `json:"storage_access_key,omitempty"`
	StorageSecretKey      string `json:"storage_secret_key,omitempty"`
	StorageBucket         string `json:"storage_bucket,omitempty"`
	S3CredentialsProvider string `json:"s3_credentials_provider,omitempty"`
	S3PathStyleAccess     *bool  `json:"s3_path_style_access,omitempty"`
	S3SSLEnabled          *bool  `json:"s3_ssl_enabled,omitempty"`
}

type IMAPConfig struct {
	StorageType IMAPStorageType `json:"storage_type"`
	Namespace   string          `json:"namespace"`

	HDFSNameNodeHost string `json:"hdfs_namenode_host,omitempty"`
	HDFSNameNodePort int    `json:"hdfs_namenode_port,omitempty"`

	KerberosPrincipal      string `json:"kerberos_principal,omitempty"`
	KerberosKeytabFilePath string `json:"kerberos_keytab_file_path,omitempty"`

	HDFSHAEnabled             bool   `json:"hdfs_ha_enabled,omitempty"`
	HDFSNameServices          string `json:"hdfs_name_services,omitempty"`
	HDFSHANamenodes           string `json:"hdfs_ha_namenodes,omitempty"`
	HDFSNamenodeRPCAddress1   string `json:"hdfs_namenode_rpc_address_1,omitempty"`
	HDFSNamenodeRPCAddress2   string `json:"hdfs_namenode_rpc_address_2,omitempty"`
	HDFSFailoverProxyProvider string `json:"hdfs_failover_proxy_provider,omitempty"`
	HdfsSitePath              string `json:"hdfs_site_path,omitempty"`
	DisableCache              *bool  `json:"disable_cache,omitempty"`

	StorageEndpoint       string `json:"storage_endpoint,omitempty"`
	StorageAccessKey      string `json:"storage_access_key,omitempty"`
	StorageSecretKey      string `json:"storage_secret_key,omitempty"`
	StorageBucket         string `json:"storage_bucket,omitempty"`
	S3CredentialsProvider string `json:"s3_credentials_provider,omitempty"`
	S3PathStyleAccess     *bool  `json:"s3_path_style_access,omitempty"`
	S3SSLEnabled          *bool  `json:"s3_ssl_enabled,omitempty"`
}

type JVMConfig struct {
	HybridHeapSize int `json:"hybrid_heap_size"`

	MasterHeapSize int `json:"master_heap_size"`

	WorkerHeapSize int `json:"worker_heap_size"`
}

type ConnectorConfig struct {
	InstallConnectors bool `json:"install_connectors"`

	Connectors []string `json:"connectors,omitempty"`

	PluginRepo MirrorSource `json:"plugin_repo,omitempty"`
}

type StepStatus string

const (
	StepStatusPending StepStatus = "pending"

	StepStatusRunning StepStatus = "running"

	StepStatusSuccess StepStatus = "success"

	StepStatusFailed StepStatus = "failed"

	StepStatusSkipped StepStatus = "skipped"
)

type StepInfo struct {
	Step InstallStep `json:"step"`

	Name string `json:"name"`

	Description string `json:"description"`

	Status StepStatus `json:"status"`

	Progress int `json:"progress"`

	Message string `json:"message,omitempty"`

	Error string `json:"error,omitempty"`

	StartTime *time.Time `json:"start_time,omitempty"`

	EndTime *time.Time `json:"end_time,omitempty"`

	Retryable bool `json:"retryable"`
}

var InstallationSteps = []StepInfo{
	{Step: InstallStepDownload, Name: "download", Description: "Download package", Retryable: true},
	{Step: InstallStepVerify, Name: "verify", Description: "Verify checksum", Retryable: true},
	{Step: InstallStepExtract, Name: "extract", Description: "Extract package", Retryable: true},
	{Step: InstallStepConfigureCluster, Name: "configure_cluster", Description: "Configure cluster", Retryable: true},
	{Step: InstallStepConfigureCheckpoint, Name: "configure_checkpoint", Description: "Configure checkpoint", Retryable: true},
	{Step: InstallStepConfigureIMAP, Name: "configure_imap", Description: "Configure IMAP", Retryable: true},
	{Step: InstallStepConfigureJVM, Name: "configure_jvm", Description: "Configure JVM", Retryable: true},
	{Step: InstallStepInstallPlugins, Name: "install_plugins", Description: "Install plugins", Retryable: true},
	{Step: InstallStepRegisterCluster, Name: "register_cluster", Description: "Register to cluster", Retryable: true},
	{Step: InstallStepComplete, Name: "complete", Description: "Complete", Retryable: false},
}

type PackageInfo struct {
	Version string `json:"version"`

	FileName string `json:"file_name"`

	FileSize int64 `json:"file_size"`

	Checksum string `json:"checksum,omitempty"`

	DownloadURLs map[MirrorSource]string `json:"download_urls"`

	IsLocal bool `json:"is_local"`

	LocalPath string `json:"local_path,omitempty"`

	UploadedAt *time.Time `json:"uploaded_at,omitempty"`
}

type InstallationRequest struct {
	HostID string `json:"host_id"`

	ClusterID string `json:"cluster_id"`

	Version string `json:"version"`

	DeploymentMode DeploymentMode `json:"deployment_mode"`

	NodeRole NodeRole `json:"node_role"`

	MasterAddresses []string `json:"master_addresses,omitempty"`

	WorkerAddresses []string `json:"worker_addresses,omitempty"`

	ClusterPort int `json:"cluster_port,omitempty"`

	HTTPPort int `json:"http_port,omitempty"`

	JVM *JVMConfig `json:"jvm,omitempty"`

	Checkpoint *CheckpointConfig `json:"checkpoint,omitempty"`

	IMAP *IMAPConfig `json:"imap,omitempty"`

	Connector *ConnectorConfig `json:"connector,omitempty"`
}

type PackageTransferSource string

const (
	PackageTransferFromControlPlane PackageTransferSource = "control_plane"

	PackageTransferFromURL PackageTransferSource = "url"

	PackageTransferLocal PackageTransferSource = "local"
)

type PackageTransferInfo struct {
	Source PackageTransferSource `json:"source"`

	Version string `json:"version"`

	FileName string `json:"file_name"`

	FileSize int64 `json:"file_size"`

	Checksum string `json:"checksum"`

	DownloadURL string `json:"download_url,omitempty"`

	LocalPath string `json:"local_path,omitempty"`
}

type InstallationStatus struct {
	ID string `json:"id"`

	HostID string `json:"host_id"`

	Status StepStatus `json:"status"`

	CurrentStep InstallStep `json:"current_step"`

	Steps []StepInfo `json:"steps"`

	Progress int `json:"progress"`

	Message string `json:"message,omitempty"`

	Error string `json:"error,omitempty"`

	StartTime time.Time `json:"start_time"`

	EndTime *time.Time `json:"end_time,omitempty"`
}

type PackageUploadRequest struct {
	Version string `json:"version"`

	FileName string `json:"file_name"`

	Checksum string `json:"checksum,omitempty"`
}

type AvailableVersions struct {
	Versions []string `json:"versions"`

	RecommendedVersion string `json:"recommended_version"`

	LocalPackages []PackageInfo `json:"local_packages"`
}

type ProgressReporter interface {
	Report(step InstallStep, progress int, message string) error

	ReportStepStart(step InstallStep) error

	ReportStepComplete(step InstallStep) error

	ReportStepFailed(step InstallStep, err error) error

	ReportStepSkipped(step InstallStep, reason string) error
}

type NoOpProgressReporter struct{}

func (r *NoOpProgressReporter) Report(step InstallStep, progress int, message string) error {
	return nil
}

func (r *NoOpProgressReporter) ReportStepStart(step InstallStep) error {
	return nil
}

func (r *NoOpProgressReporter) ReportStepComplete(step InstallStep) error {
	return nil
}

func (r *NoOpProgressReporter) ReportStepFailed(step InstallStep, err error) error {
	return nil
}

func (r *NoOpProgressReporter) ReportStepSkipped(step InstallStep, reason string) error {
	return nil
}

type ChannelProgressReporter struct {
	StepChan chan StepInfo
}

func NewChannelProgressReporter(bufferSize int) *ChannelProgressReporter {
	return &ChannelProgressReporter{
		StepChan: make(chan StepInfo, bufferSize),
	}
}

func (r *ChannelProgressReporter) Report(step InstallStep, progress int, message string) error {
	r.StepChan <- StepInfo{
		Step:     step,
		Status:   StepStatusRunning,
		Progress: progress,
		Message:  message,
	}
	return nil
}

func (r *ChannelProgressReporter) ReportStepStart(step InstallStep) error {
	now := time.Now()
	r.StepChan <- StepInfo{
		Step:      step,
		Status:    StepStatusRunning,
		Progress:  0,
		StartTime: &now,
	}
	return nil
}

func (r *ChannelProgressReporter) ReportStepComplete(step InstallStep) error {
	now := time.Now()
	r.StepChan <- StepInfo{
		Step:     step,
		Status:   StepStatusSuccess,
		Progress: 100,
		EndTime:  &now,
	}
	return nil
}

func (r *ChannelProgressReporter) ReportStepFailed(step InstallStep, err error) error {
	now := time.Now()
	r.StepChan <- StepInfo{
		Step:    step,
		Status:  StepStatusFailed,
		Error:   err.Error(),
		EndTime: &now,
	}
	return nil
}

func (r *ChannelProgressReporter) ReportStepSkipped(step InstallStep, reason string) error {
	now := time.Now()
	r.StepChan <- StepInfo{
		Step:    step,
		Status:  StepStatusSkipped,
		Message: reason,
		EndTime: &now,
	}
	return nil
}

func (r *ChannelProgressReporter) Close() {
	close(r.StepChan)
}

type InstallParams struct {
	Version string `json:"version"`

	InstallDir string `json:"install_dir"`

	Mode InstallMode `json:"mode"`

	Mirror MirrorSource `json:"mirror,omitempty"`

	DownloadURL string `json:"download_url,omitempty"`

	PackageTransfer *PackageTransferInfo `json:"package_transfer,omitempty"`

	PackagePath string `json:"package_path,omitempty"`

	PackageFileName string `json:"package_file_name,omitempty"`

	AgentLocalPackagePath string `json:"agent_package_path,omitempty"`

	ExpectedChecksum string `json:"expected_checksum,omitempty"`

	DeploymentMode DeploymentMode `json:"deployment_mode"`

	NodeRole NodeRole `json:"node_role"`

	ClusterName string `json:"cluster_name"`

	MasterAddresses []string `json:"master_addresses,omitempty"`

	WorkerAddresses []string `json:"worker_addresses,omitempty"`

	ClusterPort int `json:"cluster_port"`

	WorkerPort int `json:"worker_port,omitempty"`

	HTTPPort int `json:"http_port"`

	JavaProxyPort int `json:"java_proxy_port,omitempty"`

	EnableHTTP *bool `json:"enable_http,omitempty"`

	DynamicSlot *bool `json:"dynamic_slot,omitempty"`

	SlotNum *int `json:"slot_num,omitempty"`

	SlotAllocationStrategy string `json:"slot_allocation_strategy,omitempty"`

	JobScheduleStrategy string `json:"job_schedule_strategy,omitempty"`

	HistoryJobExpireMinutes *int `json:"history_job_expire_minutes,omitempty"`

	ScheduledDeletionEnable *bool `json:"scheduled_deletion_enable,omitempty"`

	JobLogMode JobLogMode `json:"job_log_mode,omitempty"`

	JVM *JVMConfig `json:"jvm,omitempty"`

	Checkpoint *CheckpointConfig `json:"checkpoint,omitempty"`

	IMAP *IMAPConfig `json:"imap,omitempty"`

	Connector *ConnectorConfig `json:"connector,omitempty"`

	ClusterID string `json:"cluster_id,omitempty"`
}

func DefaultInstallParams() *InstallParams {
	dynamicSlot := seatunnelmeta.DefaultInstallerDynamicSlot
	defaultVersion := seatunnelmeta.DefaultVersion()
	slotNum := seatunnelmeta.DefaultInstallerStaticSlotNum
	historyJobExpireMinutes := seatunnelmeta.DefaultInstallerHistoryJobExpireMinutes
	scheduledDeletionEnable := seatunnelmeta.DefaultInstallerScheduledDeletionEnable
	httpEnabled := true
	return &InstallParams{
		Version:                 defaultVersion,
		InstallDir:              seatunnelmeta.DefaultInstallDir(defaultVersion),
		DeploymentMode:          DeploymentModeHybrid,
		ClusterPort:             5801,
		WorkerPort:              5802,
		HTTPPort:                8080,
		EnableHTTP:              &httpEnabled,
		DynamicSlot:             &dynamicSlot,
		SlotNum:                 &slotNum,
		SlotAllocationStrategy:  seatunnelmeta.DefaultInstallerSlotAllocationStrategy,
		JobScheduleStrategy:     seatunnelmeta.DefaultInstallerJobScheduleStrategy,
		HistoryJobExpireMinutes: &historyJobExpireMinutes,
		ScheduledDeletionEnable: &scheduledDeletionEnable,
		JobLogMode:              JobLogModePerJob,
		JVM: &JVMConfig{
			HybridHeapSize: 3072,
			MasterHeapSize: 2048,
			WorkerHeapSize: 2048,
		},
		Checkpoint: &CheckpointConfig{
			StorageType: CheckpointStorageLocalFile,
			Namespace:   "/opt/seatunnel/checkpoint/",
		},
		IMAP: &IMAPConfig{
			StorageType: IMAPStorageDisabled,
			Namespace:   "/opt/seatunnel/imap/",
		},
		Connector: &ConnectorConfig{
			InstallConnectors: true,
			Connectors:        []string{"jdbc", "hive"},
			PluginRepo:        MirrorAliyun,
		},
	}
}

func DefaultJVMConfig() *JVMConfig {
	return &JVMConfig{
		HybridHeapSize: 3072,
		MasterHeapSize: 2048,
		WorkerHeapSize: 2048,
	}
}

func DefaultCheckpointConfig() *CheckpointConfig {
	return &CheckpointConfig{
		StorageType: CheckpointStorageLocalFile,
		Namespace:   "/opt/seatunnel/checkpoint/",
	}
}

func DefaultIMAPConfig() *IMAPConfig {
	return &IMAPConfig{
		StorageType: IMAPStorageDisabled,
		Namespace:   "/opt/seatunnel/imap/",
	}
}

func DefaultConnectorConfig() *ConnectorConfig {
	return &ConnectorConfig{
		InstallConnectors: true,
		Connectors:        []string{"jdbc", "hive"},
		PluginRepo:        MirrorAliyun,
	}
}

func (c *CheckpointConfig) Validate() error {
	switch c.StorageType {
	case CheckpointStorageLocalFile:
		if c.Namespace == "" {
			return errors.New("namespace is required for LOCAL_FILE storage")
		}
	case CheckpointStorageHDFS:
		if err := validateHDFSStorageConfig(
			c.Namespace,
			c.HDFSNameNodeHost,
			c.HDFSNameNodePort,
			c.HDFSHAEnabled,
			c.HDFSNameServices,
			c.HDFSHANamenodes,
			c.HDFSNamenodeRPCAddress1,
			c.HDFSNamenodeRPCAddress2,
			c.HdfsSitePath,
		); err != nil {
			return err
		}
	case CheckpointStorageOSS, CheckpointStorageS3:
		if c.Namespace == "" {
			return errors.New("namespace is required for OSS/S3 storage")
		}
		if c.StorageEndpoint == "" {
			return errors.New("storage_endpoint is required for OSS/S3 storage")
		}
		if c.StorageType == CheckpointStorageS3 {
			if _, _, err := seatunnelmeta.S3AEndpointParts(c.StorageEndpoint, c.S3SSLEnabled); err != nil {
				return fmt.Errorf("invalid s3 storage_endpoint: %w", err)
			}
		}
		if c.StorageAccessKey == "" {
			return errors.New("storage_access_key is required for OSS/S3 storage")
		}
		if c.StorageSecretKey == "" {
			return errors.New("storage_secret_key is required for OSS/S3 storage")
		}
		if c.StorageBucket == "" {
			return errors.New("storage_bucket is required for OSS/S3 storage")
		}
	default:
		return fmt.Errorf("unsupported checkpoint storage type: %s", c.StorageType)
	}
	return nil
}

func (c *IMAPConfig) Validate() error {
	switch c.StorageType {
	case IMAPStorageDisabled:
		return nil
	case IMAPStorageLocalFile:
		if c.Namespace == "" {
			return errors.New("namespace is required for LOCAL_FILE storage")
		}
	case IMAPStorageHDFS:
		if err := validateHDFSStorageConfig(
			c.Namespace,
			c.HDFSNameNodeHost,
			c.HDFSNameNodePort,
			c.HDFSHAEnabled,
			c.HDFSNameServices,
			c.HDFSHANamenodes,
			c.HDFSNamenodeRPCAddress1,
			c.HDFSNamenodeRPCAddress2,
			c.HdfsSitePath,
		); err != nil {
			return err
		}
	case IMAPStorageOSS, IMAPStorageS3:
		if c.Namespace == "" {
			return errors.New("namespace is required for OSS/S3 storage")
		}
		if c.StorageEndpoint == "" {
			return errors.New("storage_endpoint is required for OSS/S3 storage")
		}
		if c.StorageType == IMAPStorageS3 {
			if _, _, err := seatunnelmeta.S3AEndpointParts(c.StorageEndpoint, c.S3SSLEnabled); err != nil {
				return fmt.Errorf("invalid s3 storage_endpoint: %w", err)
			}
		}
		if c.StorageAccessKey == "" {
			return errors.New("storage_access_key is required for OSS/S3 storage")
		}
		if c.StorageSecretKey == "" {
			return errors.New("storage_secret_key is required for OSS/S3 storage")
		}
		if c.StorageBucket == "" {
			return errors.New("storage_bucket is required for OSS/S3 storage")
		}
	default:
		return fmt.Errorf("unsupported imap storage type: %s", c.StorageType)
	}
	return nil
}

func validateHDFSStorageConfig(
	namespace string,
	host string,
	port int,
	haEnabled bool,
	nameServices string,
	haNamenodes string,
	rpcAddress1 string,
	rpcAddress2 string,
	hdfsSitePath string,
) error {
	if strings.TrimSpace(namespace) == "" {
		return errors.New("namespace is required for HDFS storage")
	}
	if haEnabled {
		if strings.TrimSpace(nameServices) == "" {
			return errors.New("hdfs_name_services is required for HDFS HA storage")
		}
		_, err := seatunnelmeta.ResolveHDFSHARPCAddresses(
			haNamenodes,
			rpcAddress1,
			rpcAddress2,
		)
		return err
	}
	if strings.TrimSpace(hdfsSitePath) != "" && strings.TrimSpace(host) == "" && port == 0 {
		return nil
	}
	if strings.TrimSpace(host) == "" {
		return errors.New("hdfs_namenode_host is required for HDFS storage")
	}
	if port == 0 {
		return errors.New("hdfs_namenode_port is required for HDFS storage")
	}
	return nil
}

func (j *JVMConfig) Validate() error {
	if err := ValidateHeapSizeMB(NormalizeHeapSizeMB(j.HybridHeapSize)); err != nil {
		return fmt.Errorf("hybrid_heap_size: %w", err)
	}
	if err := ValidateHeapSizeMB(NormalizeHeapSizeMB(j.MasterHeapSize)); err != nil {
		return fmt.Errorf("master_heap_size: %w", err)
	}
	if err := ValidateHeapSizeMB(NormalizeHeapSizeMB(j.WorkerHeapSize)); err != nil {
		return fmt.Errorf("worker_heap_size: %w", err)
	}
	return nil
}

func BoolPtr(b bool) *bool {
	return &b
}

func (p *InstallParams) Validate() error {
	if p.DeploymentMode != DeploymentModeHybrid && p.DeploymentMode != DeploymentModeSeparated {
		return ErrInvalidDeploymentMode
	}

	if p.NodeRole != NodeRoleMaster && p.NodeRole != NodeRoleWorker && p.NodeRole != NodeRoleMasterWorker {
		return ErrInvalidNodeRole
	}

	if p.Version == "" {
		return errors.New("version is required")
	}

	if p.InstallDir == "" {
		return errors.New("install_dir is required")
	}

	if p.PackageTransfer != nil {
		if err := p.PackageTransfer.Validate(); err != nil {
			return fmt.Errorf("package transfer validation failed: %w", err)
		}
	}

	if p.JVM != nil {
		if err := p.JVM.Validate(); err != nil {
			return fmt.Errorf("JVM config validation failed: %w", err)
		}
	}

	if p.Checkpoint != nil {
		if err := p.Checkpoint.Validate(); err != nil {
			return fmt.Errorf("checkpoint config validation failed: %w", err)
		}
	}

	if p.IMAP != nil {
		if err := p.IMAP.Validate(); err != nil {
			return fmt.Errorf("imap config validation failed: %w", err)
		}
	}

	return nil
}

func (p *PackageTransferInfo) Validate() error {
	if p.Version == "" {
		return errors.New("version is required")
	}
	if p.FileName == "" {
		return errors.New("file_name is required")
	}
	if p.Checksum == "" {
		return errors.New("checksum is required for verification")
	}

	switch p.Source {
	case PackageTransferFromControlPlane:
	case PackageTransferFromURL:
		if p.DownloadURL == "" {
			return errors.New("download_url is required for URL source")
		}
	case PackageTransferLocal:
		if p.LocalPath == "" {
			return errors.New("local_path is required for local source")
		}
	default:
		return fmt.Errorf("invalid package transfer source: %s", p.Source)
	}

	return nil
}

func (p *InstallParams) GetDownloadURLWithMirror() string {
	if p.DownloadURL != "" {
		return p.DownloadURL
	}
	mirror := p.Mirror
	if mirror == "" {
		mirror = MirrorAliyun
	}
	return GetDownloadURL(mirror, p.Version)
}

type InstallResult struct {
	Success bool `json:"success"`

	Message string `json:"message"`

	InstallDir string `json:"install_dir"`

	Version string `json:"version"`

	ConfigPath string `json:"config_path"`

	FailedStep InstallStep `json:"failed_step,omitempty"`

	Error string `json:"error,omitempty"`
}

type InstallerManager struct {
	httpClient *http.Client

	tempDir string

	localPackageDir string
}

func (m *InstallerManager) SetLocalPackageDir(dir string) {
	m.localPackageDir = dir
}

func (m *InstallerManager) resolveAgentLocalPackage(params *InstallParams) (string, error) {
	fileName := params.PackageFileName
	if fileName == "" && params.Version != "" {
		fileName = fmt.Sprintf("apache-seatunnel-%s-bin.tar.gz", params.Version)
	}

	var candidates []string
	if p := strings.TrimSpace(params.AgentLocalPackagePath); p != "" {
		if info, err := os.Stat(p); err == nil && info.IsDir() {
			if fileName != "" {
				candidates = append(candidates, filepath.Join(p, fileName))
			}
		} else {
			candidates = append(candidates, p)
		}
	}
	if m.localPackageDir != "" && fileName != "" {
		candidates = append(candidates, filepath.Join(m.localPackageDir, fileName))
	}
	if params.PackagePath != "" {
		candidates = append([]string{params.PackagePath}, candidates...)
	}

	for _, c := range candidates {
		if info, err := os.Stat(c); err == nil && !info.IsDir() {
			return c, nil
		}
	}

	tried := strings.Join(candidates, ", ")
	if tried == "" {
		tried = "(none configured)"
	}
	return "", fmt.Errorf("%w: package was not transferred from Control Plane and no local package found on Agent, tried: %s; place %s there or set seatunnel.package_dir / agent_package_path / "+
		"安装包未能从 Control Plane 传输，且 Agent 本地未找到安装包，已尝试路径：%s；请将 %s 放到上述位置，或配置 seatunnel.package_dir / agent_package_path",
		ErrPackageNotFound, tried, fileName, tried, fileName)
}

func NewInstallerManager() *InstallerManager {
	return &InstallerManager{
		httpClient: &http.Client{
			Timeout: 30 * time.Minute,
		},
		tempDir: os.TempDir(),
	}
}

func NewInstallerManagerWithClient(client *http.Client) *InstallerManager {
	return &InstallerManager{
		httpClient: client,
		tempDir:    os.TempDir(),
	}
}

func (m *InstallerManager) InstallStepByStep(ctx context.Context, params *InstallParams, reporter ProgressReporter) (*InstallResult, error) {
	installStartedAt := time.Now()
	if reporter == nil {
		reporter = &NoOpProgressReporter{}
	}

	result := &InstallResult{
		InstallDir: params.InstallDir,
		Version:    params.Version,
	}

	if err := params.Validate(); err != nil {
		logger.Warn(ctx, "installation rejected due to invalid parameters", zap.Error(err))
		return &InstallResult{
			Success:    false,
			Message:    fmt.Sprintf("Invalid parameters: %v", err),
			FailedStep: InstallStepDownload,
			Error:      err.Error(),
		}, err
	}

	logger.Info(ctx, "starting step-by-step installation",
		zap.String("mode", string(params.Mode)),
		zap.String("deployment_mode", string(params.DeploymentMode)),
		zap.Int("cluster_port", params.ClusterPort),
		zap.Int("worker_port", params.WorkerPort),
		zap.Int("http_port", params.HTTPPort),
	)

	steps := []struct {
		step    InstallStep
		execute func() error
	}{
		{InstallStepDownload, func() error { return m.executeStepDownload(ctx, params, reporter) }},
		{InstallStepVerify, func() error { return m.executeStepVerify(params, reporter) }},
		{InstallStepExtract, func() error { return m.executeStepExtract(ctx, params, reporter) }},
		{InstallStepConfigureCluster, func() error { return m.executeStepConfigureCluster(params, reporter) }},
		{InstallStepConfigureCheckpoint, func() error { return m.executeStepConfigureCheckpoint(ctx, params, reporter) }},
		{InstallStepConfigureIMAP, func() error { return m.executeStepConfigureIMAP(ctx, params, reporter) }},
		{InstallStepConfigureJVM, func() error { return m.executeStepConfigureJVM(ctx, params, reporter) }},
		{InstallStepInstallPlugins, func() error { return m.executeStepInstallPlugins(ctx, params, reporter) }},
		{InstallStepRegisterCluster, func() error { return m.executeStepRegisterCluster(params, reporter) }},
	}

	for _, s := range steps {
		select {
		case <-ctx.Done():
			result.Success = false
			result.FailedStep = s.step
			result.Error = ctx.Err().Error()
			logger.Warn(ctx, "installation cancelled before step",
				zap.String("step", string(s.step)),
				zap.Duration("elapsed", time.Since(installStartedAt)),
				zap.Error(ctx.Err()),
			)
			return result, ctx.Err()
		default:
		}

		stepStartedAt := time.Now()
		logger.Info(ctx, "install step started", zap.String("step", string(s.step)))
		reporter.ReportStepStart(s.step)
		if err := s.execute(); err != nil {
			logger.Error(ctx, "install step failed",
				zap.String("step", string(s.step)),
				zap.Duration("step_elapsed", time.Since(stepStartedAt)),
				zap.Duration("total_elapsed", time.Since(installStartedAt)),
				zap.Error(err),
			)
			reporter.ReportStepFailed(s.step, err)
			result.Success = false
			result.FailedStep = s.step
			result.Error = err.Error()
			result.Message = fmt.Sprintf("Step %s failed: %v", s.step, err)
			return result, err
		}
		logger.Info(ctx, "install step completed",
			zap.String("step", string(s.step)),
			zap.Duration("step_elapsed", time.Since(stepStartedAt)),
		)
		reporter.ReportStepComplete(s.step)
	}

	reporter.ReportStepStart(InstallStepComplete)
	reporter.ReportStepComplete(InstallStepComplete)

	logger.Info(ctx, "installation completed on agent",
		zap.Duration("total_elapsed", time.Since(installStartedAt)),
	)

	result.Success = true
	result.Message = "Installation completed successfully"
	result.ConfigPath = filepath.Join(params.InstallDir, "config", "seatunnel.yaml")
	return result, nil
}

func (m *InstallerManager) ExecuteStep(ctx context.Context, step InstallStep, params *InstallParams, reporter ProgressReporter) error {
	if reporter == nil {
		reporter = &NoOpProgressReporter{}
	}

	reporter.ReportStepStart(step)

	var err error
	switch step {
	case InstallStepDownload:
		err = m.executeStepDownload(ctx, params, reporter)
	case InstallStepVerify:
		err = m.executeStepVerify(params, reporter)
	case InstallStepExtract:
		err = m.executeStepExtract(ctx, params, reporter)
	case InstallStepConfigureCluster:
		err = m.executeStepConfigureCluster(params, reporter)
	case InstallStepConfigureCheckpoint:
		err = m.executeStepConfigureCheckpoint(ctx, params, reporter)
	case InstallStepConfigureIMAP:
		err = m.executeStepConfigureIMAP(ctx, params, reporter)
	case InstallStepConfigureJVM:
		err = m.executeStepConfigureJVM(ctx, params, reporter)
	case InstallStepInstallPlugins:
		err = m.executeStepInstallPlugins(ctx, params, reporter)
	case InstallStepRegisterCluster:
		err = m.executeStepRegisterCluster(params, reporter)
	default:
		err = fmt.Errorf("unknown step: %s", step)
	}

	if err != nil {
		reporter.ReportStepFailed(step, err)
		return err
	}

	reporter.ReportStepComplete(step)
	return nil
}

func GetInstallationSteps() []StepInfo {
	steps := make([]StepInfo, len(InstallationSteps))
	copy(steps, InstallationSteps)
	return steps
}

func (m *InstallerManager) executeStepDownload(ctx context.Context, params *InstallParams, reporter ProgressReporter) error {
	if params.PackagePath != "" {
		reporter.Report(InstallStepDownload, 0, "Checking local package...")
		if _, err := os.Stat(params.PackagePath); err == nil {
			reporter.Report(InstallStepDownload, 100, "Local package found")
			return nil
		}
	}

	if params.PackageTransfer == nil {
		reporter.Report(InstallStepDownload, 0, "Looking for Agent-local package...")
		localPath, err := m.resolveAgentLocalPackage(params)
		if err != nil {
			return err
		}
		if localPath != params.PackagePath {
			params.ExpectedChecksum = ""
		}
		params.PackagePath = localPath
		reporter.Report(InstallStepDownload, 100, fmt.Sprintf("Using Agent-local package: %s", localPath))
		return nil
	}

	transfer := params.PackageTransfer
	switch transfer.Source {
	case PackageTransferFromControlPlane:
		reporter.Report(InstallStepDownload, 0, "Receiving package from Control Plane...")
		params.PackagePath = filepath.Join(m.tempDir, transfer.FileName)
		params.ExpectedChecksum = transfer.Checksum
		reporter.Report(InstallStepDownload, 100, "Package transfer prepared")

	case PackageTransferFromURL:
		reporter.Report(InstallStepDownload, 0, "Downloading package from URL...")
		packagePath, err := m.downloadPackage(ctx, transfer.DownloadURL, reporter)
		if err != nil {
			return err
		}
		params.PackagePath = packagePath
		params.ExpectedChecksum = transfer.Checksum
		reporter.Report(InstallStepDownload, 100, "Download completed")

	case PackageTransferLocal:
		reporter.Report(InstallStepDownload, 0, "Checking local package...")
		if _, err := os.Stat(transfer.LocalPath); os.IsNotExist(err) {
			return fmt.Errorf("%w: %s", ErrPackageNotFound, transfer.LocalPath)
		}
		params.PackagePath = transfer.LocalPath
		params.ExpectedChecksum = transfer.Checksum
		reporter.Report(InstallStepDownload, 100, "Local package found")

	default:
		return fmt.Errorf("unsupported package transfer source: %s", transfer.Source)
	}

	return nil
}

func (m *InstallerManager) ReceivePackage(ctx context.Context, transfer *PackageTransferInfo, dataReader io.Reader, reporter ProgressReporter) (string, error) {
	if transfer == nil {
		return "", errors.New("transfer info is required")
	}

	reporter.Report(InstallStepDownload, 0, "Receiving package from Control Plane...")

	packagePath := filepath.Join(m.tempDir, transfer.FileName)
	file, err := os.Create(packagePath)
	if err != nil {
		return "", fmt.Errorf("failed to create package file: %w", err)
	}
	defer file.Close()

	var received int64
	buf := make([]byte, 32*1024)
	for {
		select {
		case <-ctx.Done():
			os.Remove(packagePath)
			return "", ctx.Err()
		default:
		}

		n, err := dataReader.Read(buf)
		if n > 0 {
			if _, writeErr := file.Write(buf[:n]); writeErr != nil {
				os.Remove(packagePath)
				return "", fmt.Errorf("failed to write package data: %w", writeErr)
			}
			received += int64(n)

			if transfer.FileSize > 0 {
				progress := int(float64(received) / float64(transfer.FileSize) * 100)
				reporter.Report(InstallStepDownload, progress,
					fmt.Sprintf("Received %d/%d bytes", received, transfer.FileSize))
			}
		}

		if err == io.EOF {
			break
		}
		if err != nil {
			os.Remove(packagePath)
			return "", fmt.Errorf("failed to read package data: %w", err)
		}
	}

	reporter.Report(InstallStepDownload, 100, "Package received")
	return packagePath, nil
}

func (m *InstallerManager) executeStepVerify(params *InstallParams, reporter ProgressReporter) error {
	if params.ExpectedChecksum == "" {
		reporter.Report(InstallStepVerify, 100, "Checksum verification skipped (no checksum provided)")
		return nil
	}

	reporter.Report(InstallStepVerify, 0, "Verifying checksum...")
	if err := m.VerifyChecksum(params.PackagePath, params.ExpectedChecksum); err != nil {
		return err
	}
	reporter.Report(InstallStepVerify, 100, "Checksum verified")
	return nil
}

func (m *InstallerManager) executeStepExtract(ctx context.Context, params *InstallParams, reporter ProgressReporter) error {
	reporter.Report(InstallStepExtract, 0, "Extracting package...")
	savedChecksum := readManagedInstallMarkerChecksum(params.InstallDir)
	if savedChecksum != "" && hasExtractedInstallLayout(params.InstallDir) {
		checksum := strings.ToLower(strings.TrimSpace(params.ExpectedChecksum))
		if checksum == "" {
			var err error
			checksum, err = CalculateChecksum(params.PackagePath)
			if err != nil {
				return fmt.Errorf("%w: failed to calculate package checksum: %v", ErrExtractionFailed, err)
			}
		}
		if checksum == savedChecksum {
			reporter.Report(InstallStepExtract, 100, "Package already extracted")
			return nil
		}
	}
	if err := m.extractPackage(ctx, params.PackagePath, params.InstallDir, reporter); err != nil {
		return err
	}
	reporter.Report(InstallStepExtract, 100, "Extraction completed")
	return nil
}

func (m *InstallerManager) executeStepConfigureCluster(params *InstallParams, reporter ProgressReporter) error {
	reporter.Report(InstallStepConfigureCluster, 0, "Configuring cluster...")
	if _, err := m.ConfigureCluster(params); err != nil {
		return err
	}
	reporter.Report(InstallStepConfigureCluster, 100, "Cluster configured")
	return nil
}

func (m *InstallerManager) executeStepConfigureCheckpoint(ctx context.Context, params *InstallParams, reporter ProgressReporter) error {
	if params.Checkpoint == nil {
		reporter.Report(InstallStepConfigureCheckpoint, 100, "Checkpoint configuration skipped (using defaults)")
		return nil
	}

	reporter.Report(InstallStepConfigureCheckpoint, 0, "Configuring checkpoint storage...")
	warningMessage := m.maybeProbeCheckpointRuntimeStorage(ctx, params)
	if err := m.configureCheckpointStorage(params); err != nil {
		return err
	}
	if warningMessage != "" {
		reporter.Report(
			InstallStepConfigureCheckpoint,
			100,
			fmt.Sprintf("Warning: checkpoint runtime probe issue: %s; configuration applied", warningMessage),
		)
		return nil
	}
	reporter.Report(InstallStepConfigureCheckpoint, 100, "Checkpoint storage configured")
	return nil
}

func (m *InstallerManager) executeStepConfigureIMAP(ctx context.Context, params *InstallParams, reporter ProgressReporter) error {
	if params.IMAP == nil {
		reporter.Report(InstallStepConfigureIMAP, 100, "IMAP configuration skipped (using defaults)")
		return nil
	}

	reporter.Report(InstallStepConfigureIMAP, 0, "Configuring IMAP persistence...")
	warningMessage := m.maybeProbeIMAPRuntimeStorage(ctx, params)
	if err := m.configureIMAPStorage(params); err != nil {
		return err
	}
	workaroundApplied := params.IMAP.StorageType != IMAPStorageDisabled &&
		seatunnelmeta.NeedsIMAPCheckpointMonitorWorkaround(params.Version)
	if warningMessage != "" {
		msg := fmt.Sprintf("Warning: IMAP runtime probe issue: %s; configuration applied", warningMessage)
		if workaroundApplied {
			msg = fmt.Sprintf("%s (%s)", msg, seatunnelmeta.IMAPCheckpointMonitorWorkaroundWarning)
		}
		reporter.Report(InstallStepConfigureIMAP, 100, msg)
		return nil
	}
	if workaroundApplied {
		reporter.Report(
			InstallStepConfigureIMAP,
			100,
			fmt.Sprintf("IMAP persistence configured (%s)", seatunnelmeta.IMAPCheckpointMonitorWorkaroundWarning),
		)
		return nil
	}
	reporter.Report(InstallStepConfigureIMAP, 100, "IMAP persistence configured")
	return nil
}

func (m *InstallerManager) executeStepConfigureJVM(ctx context.Context, params *InstallParams, reporter ProgressReporter) error {
	if params.JVM == nil {
		logger.Debug(ctx, "JVM config is nil, skipping configuration")
		reporter.Report(InstallStepConfigureJVM, 100, "JVM configuration skipped (using defaults)")
		return nil
	}

	reporter.Report(InstallStepConfigureJVM, 0, "Configuring JVM...")
	if err := m.configureJVM(ctx, params); err != nil {
		logger.Error(ctx, "JVM configuration failed",
			zap.String("deployment_mode", string(params.DeploymentMode)),
			zap.Int("hybrid_heap_gb", params.JVM.HybridHeapSize),
			zap.Int("master_heap_gb", params.JVM.MasterHeapSize),
			zap.Int("worker_heap_gb", params.JVM.WorkerHeapSize),
			zap.Error(err),
		)
		return err
	}
	logger.Info(ctx, "JVM configured",
		zap.String("deployment_mode", string(params.DeploymentMode)),
		zap.Int("hybrid_heap_gb", params.JVM.HybridHeapSize),
		zap.Int("master_heap_gb", params.JVM.MasterHeapSize),
		zap.Int("worker_heap_gb", params.JVM.WorkerHeapSize),
	)
	reporter.Report(InstallStepConfigureJVM, 100, "JVM configured")
	return nil
}

func (m *InstallerManager) executeStepInstallPlugins(ctx context.Context, params *InstallParams, reporter ProgressReporter) error {
	if params.Connector == nil || !params.Connector.InstallConnectors {
		reporter.Report(InstallStepInstallPlugins, 100, "Plugin installation skipped")
		return nil
	}

	reporter.Report(InstallStepInstallPlugins, 0, "Verifying installed plugins...")

	connectorsDir := filepath.Join(params.InstallDir, "connectors")

	if _, err := os.Stat(connectorsDir); os.IsNotExist(err) {
		if len(params.Connector.Connectors) == 0 {
			reporter.Report(InstallStepInstallPlugins, 100, "No plugins to verify")
			return nil
		}
		reporter.Report(InstallStepInstallPlugins, 100, "Connectors directory not found, plugins may not be installed")
		return nil
	}

	entries, err := os.ReadDir(connectorsDir)
	if err != nil {
		reporter.Report(InstallStepInstallPlugins, 100, fmt.Sprintf("Warning: failed to read connectors directory: %v", err))
		return nil
	}

	installedFiles := make(map[string]bool)
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".jar") {
			installedFiles[entry.Name()] = true
		}
	}

	selectedPlugins := params.Connector.Connectors
	if len(selectedPlugins) == 0 {
		reporter.Report(InstallStepInstallPlugins, 100, fmt.Sprintf("Found %d connector files", len(installedFiles)))
		return nil
	}

	var installedCount int
	var missingPlugins []string

	for i, pluginName := range selectedPlugins {
		progress := (i + 1) * 100 / len(selectedPlugins)
		reporter.Report(InstallStepInstallPlugins, progress, fmt.Sprintf("Checking plugin %s...", pluginName))

		found := false
		for fileName := range installedFiles {
			if strings.Contains(fileName, pluginName) || strings.Contains(fileName, strings.ReplaceAll(pluginName, "-", "")) {
				found = true
				break
			}
		}

		if found {
			installedCount++
		} else {
			missingPlugins = append(missingPlugins, pluginName)
		}
	}

	if len(missingPlugins) > 0 {
		reporter.Report(InstallStepInstallPlugins, 100, fmt.Sprintf("Plugins verified: %d/%d installed, missing: %v", installedCount, len(selectedPlugins), missingPlugins))
	} else {
		reporter.Report(InstallStepInstallPlugins, 100, fmt.Sprintf("All %d plugins verified", installedCount))
	}

	return nil
}

func (m *InstallerManager) executeStepRegisterCluster(params *InstallParams, reporter ProgressReporter) error {
	if params.ClusterID == "" {
		reporter.Report(InstallStepRegisterCluster, 100, "Cluster registration skipped (no cluster ID provided)")
		return nil
	}

	reporter.Report(InstallStepRegisterCluster, 0, "Preparing for cluster registration...")

	if _, err := os.Stat(params.InstallDir); os.IsNotExist(err) {
		return fmt.Errorf("installation directory not found: %s", params.InstallDir)
	}

	startScript := filepath.Join(params.InstallDir, "bin", "seatunnel-cluster.sh")
	if _, err := os.Stat(startScript); os.IsNotExist(err) {
		reporter.Report(InstallStepRegisterCluster, 50, "Warning: start script not found, cluster may not start properly")
	}

	reporter.Report(InstallStepRegisterCluster, 80, "Installation verified, ready for cluster startup")

	reporter.Report(InstallStepRegisterCluster, 100, "Cluster registration completed, waiting for startup command")
	return nil
}

func (m *InstallerManager) configureCheckpointStorage(params *InstallParams) error {
	if params.Checkpoint == nil {
		return nil
	}
	if params.Checkpoint.StorageType == CheckpointStorageOSS {
		if err := m.ensureOSSLibraryDependencies(context.Background(), params.InstallDir, params.Mirror); err != nil {
			return fmt.Errorf("%w: failed to prepare OSS runtime dependencies: %v", ErrConfigGenerationFailed, err)
		}
	}

	seatunnelYaml := filepath.Join(params.InstallDir, "config", "seatunnel.yaml")

	if err := backupFile(seatunnelYaml); err != nil {
		return fmt.Errorf("%w: %v", ErrConfigGenerationFailed, err)
	}

	content, err := os.ReadFile(seatunnelYaml)
	if err != nil {
		return fmt.Errorf("%w: failed to read seatunnel.yaml: %v", ErrConfigGenerationFailed, err)
	}

	var root yaml.Node
	if err := yaml.Unmarshal(content, &root); err != nil {
		return fmt.Errorf("%w: failed to parse seatunnel.yaml: %v", ErrConfigGenerationFailed, err)
	}

	pluginConfig, err := buildCheckpointPluginConfig(params.Checkpoint)
	if err != nil {
		return fmt.Errorf("%w: failed to build checkpoint plugin config: %v", ErrConfigGenerationFailed, err)
	}

	if err := setYAMLMapValue(&root, []string{"seatunnel", "engine", "checkpoint", "storage", "plugin-config"}, pluginConfig); err != nil {
		return fmt.Errorf("%w: failed to set plugin-config: %v", ErrConfigGenerationFailed, err)
	}

	output, err := yaml.Marshal(&root)
	if err != nil {
		return fmt.Errorf("%w: failed to marshal seatunnel.yaml: %v", ErrConfigGenerationFailed, err)
	}

	if err := os.WriteFile(seatunnelYaml, output, 0644); err != nil {
		return fmt.Errorf("%w: failed to write seatunnel.yaml: %v", ErrConfigGenerationFailed, err)
	}

	return nil
}

func (m *InstallerManager) configureIMAPStorage(params *InstallParams) error {
	if params.IMAP == nil {
		return nil
	}
	if params.IMAP.StorageType == IMAPStorageOSS {
		if err := m.ensureOSSLibraryDependencies(context.Background(), params.InstallDir, params.Mirror); err != nil {
			return fmt.Errorf("%w: failed to prepare OSS runtime dependencies: %v", ErrConfigGenerationFailed, err)
		}
	}

	configFiles := []string{}
	configDir := filepath.Join(params.InstallDir, "config")
	if params.DeploymentMode == DeploymentModeSeparated {
		configFiles = []string{
			filepath.Join(configDir, "hazelcast-master.yaml"),
		}
	} else {
		configFiles = []string{
			filepath.Join(configDir, "hazelcast.yaml"),
		}
	}

	for _, configFile := range configFiles {
		if err := backupFile(configFile); err != nil {
			return fmt.Errorf("%w: %v", ErrConfigGenerationFailed, err)
		}

		content, err := os.ReadFile(configFile)
		if err != nil {
			return fmt.Errorf("%w: failed to read %s: %v", ErrConfigGenerationFailed, filepath.Base(configFile), err)
		}

		var root yaml.Node
		if err := yaml.Unmarshal(content, &root); err != nil {
			return fmt.Errorf("%w: failed to parse %s: %v", ErrConfigGenerationFailed, filepath.Base(configFile), err)
		}

		hazelcastNode, mapNode, mapStoreNode, err := ensureHazelcastMapStoreNode(&root)
		if err != nil {
			return fmt.Errorf("%w: failed to prepare hazelcast map-store: %v", ErrConfigGenerationFailed, err)
		}

		clusterName := strings.TrimSpace(params.ClusterName)
		if clusterName == "" {
			clusterName = getMappingString(hazelcastNode, "cluster-name")
		}
		if strings.TrimSpace(clusterName) == "" {
			clusterName = "seatunnel-cluster"
		}

		if params.IMAP.StorageType == IMAPStorageDisabled {
			setMappingScalarValue(mapStoreNode, "enabled", false)
			removeMappingKey(mapStoreNode, "initial-mode")
			removeMappingKey(mapStoreNode, "factory-class-name")
			removeMappingKey(mapStoreNode, "properties")
			clearCheckpointMonitorMapStoreOverride(mapNode)
		} else {
			namespace := strings.TrimSpace(params.IMAP.Namespace)
			if namespace != "" && !strings.HasSuffix(namespace, "/") {
				namespace += "/"
			}

			properties, buildErr := buildIMAPProperties(params.IMAP, namespace, clusterName)
			if buildErr != nil {
				return fmt.Errorf("%w: failed to build IMAP storage properties: %v", ErrConfigGenerationFailed, buildErr)
			}
			setMappingScalarValue(mapStoreNode, "enabled", true)
			setMappingScalarValue(mapStoreNode, "initial-mode", "EAGER")
			setMappingScalarValue(mapStoreNode, "factory-class-name", "org.apache.seatunnel.engine.server.persistence.FileMapStoreFactory")
			propertiesNode := ensureMappingChildNode(mapStoreNode, "properties")
			propertiesNode.Kind = yaml.MappingNode
			propertiesNode.Tag = "!!map"
			propertiesNode.Content = buildStringMapNodeContent(properties)
			if seatunnelmeta.NeedsIMAPCheckpointMonitorWorkaround(params.Version) {
				ensureCheckpointMonitorMapStoreDisabled(mapNode)
			} else {
				clearCheckpointMonitorMapStoreOverride(mapNode)
			}
		}

		output, err := yaml.Marshal(&root)
		if err != nil {
			return fmt.Errorf("%w: failed to marshal %s: %v", ErrConfigGenerationFailed, filepath.Base(configFile), err)
		}
		if err := os.WriteFile(configFile, output, 0644); err != nil {
			return fmt.Errorf("%w: failed to write %s: %v", ErrConfigGenerationFailed, filepath.Base(configFile), err)
		}
	}

	return nil
}

func ensureHazelcastMapStoreNode(root *yaml.Node) (*yaml.Node, *yaml.Node, *yaml.Node, error) {
	if root == nil {
		return nil, nil, nil, fmt.Errorf("root is nil")
	}

	documentRoot := ensureDocumentMappingNode(root)
	hazelcastNode := ensureMappingChildNode(documentRoot, "hazelcast")
	hazelcastNode.Kind = yaml.MappingNode
	hazelcastNode.Tag = "!!map"

	mapNode := ensureMappingChildNode(hazelcastNode, "map")
	mapNode.Kind = yaml.MappingNode
	mapNode.Tag = "!!map"

	for _, key := range []string{"cluster-name", "network", "properties"} {
		if moved := removeMappingKey(mapNode, key); moved != nil && findMappingChildNode(hazelcastNode, key) == nil {
			appendMappingChildNode(hazelcastNode, key, moved)
		}
	}

	engineNode := ensureMappingChildNode(mapNode, "engine*")
	engineNode.Kind = yaml.MappingNode
	engineNode.Tag = "!!map"

	mapStoreNode := ensureMappingChildNode(engineNode, "map-store")
	mapStoreNode.Kind = yaml.MappingNode
	mapStoreNode.Tag = "!!map"

	return hazelcastNode, mapNode, mapStoreNode, nil
}

func ensureCheckpointMonitorMapStoreDisabled(mapNode *yaml.Node) {
	monitorNode := ensureMappingChildNode(mapNode, "engine_checkpoint_monitor")
	monitorNode.Kind = yaml.MappingNode
	monitorNode.Tag = "!!map"

	monitorMapStore := ensureMappingChildNode(monitorNode, "map-store")
	monitorMapStore.Kind = yaml.MappingNode
	monitorMapStore.Tag = "!!map"
	setMappingScalarValue(monitorMapStore, "enabled", false)
}

func clearCheckpointMonitorMapStoreOverride(mapNode *yaml.Node) {
	monitorNode := findMappingChildNode(mapNode, "engine_checkpoint_monitor")
	if monitorNode == nil || monitorNode.Kind != yaml.MappingNode {
		return
	}
	removeMappingKey(monitorNode, "map-store")
	if len(monitorNode.Content) == 0 {
		removeMappingKey(mapNode, "engine_checkpoint_monitor")
	}
}

func buildIMAPProperties(cfg *IMAPConfig, namespace string, clusterName string) (map[string]string, error) {
	properties := map[string]string{
		"type":        "hdfs",
		"namespace":   namespace,
		"clusterName": clusterName,
	}

	switch cfg.StorageType {
	case IMAPStorageLocalFile:
		properties["storage.type"] = "hdfs"
		properties["fs.defaultFS"] = "file:///"
	case IMAPStorageHDFS:
		properties["storage.type"] = "hdfs"
		if cfg.HDFSHAEnabled {
			if strings.TrimSpace(cfg.HDFSNameServices) == "" {
				return nil, errors.New("hdfs_name_services is required for HDFS HA storage")
			}
			haEndpoints, err := seatunnelmeta.ResolveHDFSHARPCAddresses(
				cfg.HDFSHANamenodes,
				cfg.HDFSNamenodeRPCAddress1,
				cfg.HDFSNamenodeRPCAddress2,
			)
			if err != nil {
				return nil, err
			}
			properties["fs.defaultFS"] = fmt.Sprintf("hdfs://%s", cfg.HDFSNameServices)
			properties["seatunnel.hadoop.dfs.nameservices"] = cfg.HDFSNameServices
			properties[fmt.Sprintf("seatunnel.hadoop.dfs.ha.namenodes.%s", cfg.HDFSNameServices)] = cfg.HDFSHANamenodes
			for _, endpoint := range haEndpoints {
				properties[fmt.Sprintf("seatunnel.hadoop.dfs.namenode.rpc-address.%s.%s", cfg.HDFSNameServices, endpoint.Name)] = endpoint.Address
			}
			failoverProvider := cfg.HDFSFailoverProxyProvider
			if failoverProvider == "" {
				failoverProvider = "org.apache.hadoop.hdfs.server.namenode.ha.ConfiguredFailoverProxyProvider"
			}
			properties[fmt.Sprintf("seatunnel.hadoop.dfs.client.failover.proxy.provider.%s", cfg.HDFSNameServices)] = failoverProvider
		} else if cfg.HDFSNameNodeHost != "" && cfg.HDFSNameNodePort > 0 {
			properties["fs.defaultFS"] = fmt.Sprintf("hdfs://%s:%d", cfg.HDFSNameNodeHost, cfg.HDFSNameNodePort)
		} else if endpoint := strings.TrimSpace(cfg.StorageEndpoint); strings.HasPrefix(endpoint, "hdfs://") {
			properties["fs.defaultFS"] = endpoint
		}
		if cfg.KerberosPrincipal != "" {
			properties["kerberosPrincipal"] = cfg.KerberosPrincipal
		}
		if cfg.KerberosKeytabFilePath != "" {
			properties["kerberosKeytabFilePath"] = cfg.KerberosKeytabFilePath
		}
		if strings.TrimSpace(cfg.HdfsSitePath) != "" {
			properties["hdfs_site_path"] = strings.TrimSpace(cfg.HdfsSitePath)
		}
		if cfg.DisableCache != nil {
			properties["disable.cache"] = strconv.FormatBool(*cfg.DisableCache)
		}
	case IMAPStorageOSS:
		properties["storage.type"] = "oss"
		if cfg.StorageBucket != "" {
			properties["oss.bucket"] = cfg.StorageBucket
		}
		if cfg.StorageEndpoint != "" {
			properties["fs.oss.endpoint"] = cfg.StorageEndpoint
		}
		if cfg.StorageAccessKey != "" {
			properties["fs.oss.accessKeyId"] = cfg.StorageAccessKey
		}
		if cfg.StorageSecretKey != "" {
			properties["fs.oss.accessKeySecret"] = cfg.StorageSecretKey
		}
	case IMAPStorageS3:
		properties["storage.type"] = "s3"
		seatunnelmeta.ApplyS3AStorageConfig(properties, cfg.StorageEndpoint, cfg.StorageBucket, cfg.S3PathStyleAccess, cfg.S3SSLEnabled)
		if bucket := seatunnelmeta.NormalizeS3ABucket(cfg.StorageBucket); bucket != "" {
			properties["fs.defaultFS"] = bucket
		}
		if cfg.StorageAccessKey != "" {
			properties["fs.s3a.access.key"] = cfg.StorageAccessKey
		}
		if cfg.StorageSecretKey != "" {
			properties["fs.s3a.secret.key"] = cfg.StorageSecretKey
		}
		provider := strings.TrimSpace(cfg.S3CredentialsProvider)
		if provider == "" {
			provider = "org.apache.hadoop.fs.s3a.SimpleAWSCredentialsProvider"
		}
		properties["fs.s3a.aws.credentials.provider"] = provider
	}

	return properties, nil
}

func (m *InstallerManager) ensureOSSLibraryDependencies(ctx context.Context, installDir string, preferredMirror MirrorSource) error {
	libDir := filepath.Join(installDir, "lib")
	if err := os.MkdirAll(libDir, 0o755); err != nil {
		return err
	}

	for _, dep := range ossRuntimeDependencySpecs {
		targetPath := filepath.Join(libDir, dep.FileName())
		if info, err := os.Stat(targetPath); err == nil && info.Size() > 0 {
			continue
		}

		if err := m.downloadRuntimeDependencyWithFallback(ctx, dep, targetPath, preferredMirror); err != nil {
			return err
		}
	}

	return nil
}

func (m *InstallerManager) downloadRuntimeDependencyWithFallback(ctx context.Context, dep runtimeDependencySpec, targetPath string, preferredMirror MirrorSource) error {
	var lastErr error
	for _, mirror := range runtimeDependencyMirrorOrder(preferredMirror) {
		url := runtimeDependencyURL(mirror, dep)
		if err := m.downloadFile(ctx, url, targetPath); err == nil {
			return nil
		} else {
			lastErr = err
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no download mirror available")
	}
	return fmt.Errorf("download %s failed: %w", dep.FileName(), lastErr)
}

func runtimeDependencyURL(mirror MirrorSource, dep runtimeDependencySpec) string {
	baseURL := strings.TrimSuffix(mavenRepoBaseURLs[mirror], "/")
	if baseURL == "" {
		baseURL = strings.TrimSuffix(mavenRepoBaseURLs[MirrorApache], "/")
	}
	return fmt.Sprintf(
		"%s/%s/%s/%s/%s",
		baseURL,
		strings.Trim(dep.GroupPath, "/"),
		dep.ArtifactID,
		dep.Version,
		dep.FileName(),
	)
}

func runtimeDependencyMirrorOrder(preferredMirror MirrorSource) []MirrorSource {
	ordered := []MirrorSource{}
	appendMirror := func(mirror MirrorSource) {
		if mirror == "" {
			return
		}
		for _, item := range ordered {
			if item == mirror {
				return
			}
		}
		ordered = append(ordered, mirror)
	}

	appendMirror(preferredMirror)
	appendMirror(MirrorAliyun)
	appendMirror(MirrorApache)
	appendMirror(MirrorHuaweiCloud)
	return ordered
}

func (m *InstallerManager) downloadFile(ctx context.Context, url string, targetPath string) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}

	response, err := m.httpClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected status code %d", response.StatusCode)
	}

	tempFile, err := os.CreateTemp(filepath.Dir(targetPath), ".runtime-dep-*")
	if err != nil {
		return err
	}
	tempPath := tempFile.Name()
	defer func() {
		_ = tempFile.Close()
		_ = os.Remove(tempPath)
	}()

	if _, err := io.Copy(tempFile, response.Body); err != nil {
		return err
	}
	if err := tempFile.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tempPath, 0o644); err != nil {
		return err
	}
	return os.Rename(tempPath, targetPath)
}

func (m *InstallerManager) configureJVM(ctx context.Context, params *InstallParams) error {
	if params.JVM == nil {
		logger.Debug(ctx, "JVM config is nil, skipping")
		return nil
	}

	configDir := filepath.Join(params.InstallDir, "config")
	logger.Debug(ctx, "configuring JVM options",
		zap.String("config_dir", configDir),
		zap.String("deployment_mode", string(params.DeploymentMode)),
	)

	if params.DeploymentMode == DeploymentModeHybrid {
		jvmOptionsPath := filepath.Join(configDir, "jvm_options")
		heapMB := NormalizeHeapSizeMB(params.JVM.HybridHeapSize)
		if err := m.modifyJVMOptionsWithContext(ctx, jvmOptionsPath, heapMB); err != nil {
			logger.Error(ctx, "failed to modify JVM options file",
				zap.String("file", jvmOptionsPath),
				zap.Int("heap_mb", heapMB),
				zap.Error(err),
			)
			return err
		}
	} else {
		masterOptionsPath := filepath.Join(configDir, "jvm_master_options")
		masterMB := NormalizeHeapSizeMB(params.JVM.MasterHeapSize)
		if err := m.modifyJVMOptionsWithContext(ctx, masterOptionsPath, masterMB); err != nil {
			logger.Error(ctx, "failed to modify master JVM options file",
				zap.String("file", masterOptionsPath),
				zap.Int("heap_mb", masterMB),
				zap.Error(err),
			)
			return err
		}

		workerOptionsPath := filepath.Join(configDir, "jvm_worker_options")
		workerMB := NormalizeHeapSizeMB(params.JVM.WorkerHeapSize)
		if err := m.modifyJVMOptionsWithContext(ctx, workerOptionsPath, workerMB); err != nil {
			logger.Error(ctx, "failed to modify worker JVM options file",
				zap.String("file", workerOptionsPath),
				zap.Int("heap_mb", workerMB),
				zap.Error(err),
			)
			return err
		}
	}

	return nil
}

func (m *InstallerManager) modifyJVMOptions(filePath string, heapSizeMB int) error {
	return m.modifyJVMOptionsWithContext(context.Background(), filePath, heapSizeMB)
}

func (m *InstallerManager) modifyJVMOptionsWithContext(ctx context.Context, filePath string, heapSizeMB int) error {
	if err := backupFile(filePath); err != nil {
		return fmt.Errorf("%w: %v", ErrConfigGenerationFailed, err)
	}

	content, err := os.ReadFile(filePath)
	if err != nil {
		return fmt.Errorf("%w: failed to read %s: %v", ErrConfigGenerationFailed, filePath, err)
	}

	lines := strings.Split(string(content), "\n")
	var result []string
	xmsModified := false
	xmxModified := false

	xmsPattern := regexp.MustCompile(`^#?\s*-Xms\d+[gGmM]\s*$`)
	xmxPattern := regexp.MustCompile(`^#?\s*-Xmx\d+[gGmM]\s*$`)
	xmsLine := FormatHeapXms(heapSizeMB)
	xmxLine := FormatHeapXmx(heapSizeMB)

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)

		if xmsPattern.MatchString(trimmed) {
			result = append(result, xmsLine)
			xmsModified = true
		} else if xmxPattern.MatchString(trimmed) {
			result = append(result, xmxLine)
			xmxModified = true
		} else {
			result = append(result, line)
		}
	}

	contentStr := strings.Join(result, "\n")

	if err := os.WriteFile(filePath, []byte(contentStr), 0644); err != nil {
		return fmt.Errorf("%w: failed to write %s: %v", ErrConfigGenerationFailed, filePath, err)
	}

	logger.Debug(ctx, "updated JVM options file",
		zap.String("file", filePath),
		zap.Int("heap_mb", heapSizeMB),
		zap.Bool("xms_modified", xmsModified),
		zap.Bool("xmx_modified", xmxModified),
		zap.Int("bytes", len(contentStr)),
	)
	return nil
}

func (m *InstallerManager) downloadPackage(ctx context.Context, url string, reporter ProgressReporter) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", fmt.Errorf("failed to create request: %w", err)
	}

	resp, err := m.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrDownloadFailed, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%w: HTTP status %d", ErrDownloadFailed, resp.StatusCode)
	}

	tempFile, err := os.CreateTemp(m.tempDir, "seatunnel-*.tar.gz")
	if err != nil {
		return "", fmt.Errorf("failed to create temp file: %w", err)
	}
	defer tempFile.Close()

	totalSize := resp.ContentLength
	var downloaded int64

	buf := make([]byte, 32*1024)
	for {
		select {
		case <-ctx.Done():
			os.Remove(tempFile.Name())
			return "", ctx.Err()
		default:
		}

		n, err := resp.Body.Read(buf)
		if n > 0 {
			if _, writeErr := tempFile.Write(buf[:n]); writeErr != nil {
				os.Remove(tempFile.Name())
				return "", fmt.Errorf("failed to write to temp file: %w", writeErr)
			}
			downloaded += int64(n)

			if totalSize > 0 {
				progress := int(float64(downloaded) / float64(totalSize) * 100)
				reporter.Report(InstallStepDownload, progress, fmt.Sprintf("Downloaded %d/%d bytes", downloaded, totalSize))
			}
		}

		if err == io.EOF {
			break
		}
		if err != nil {
			os.Remove(tempFile.Name())
			return "", fmt.Errorf("%w: %v", ErrDownloadFailed, err)
		}
	}

	return tempFile.Name(), nil
}

func (m *InstallerManager) VerifyChecksum(filePath, expectedChecksum string) error {
	actualChecksum, err := CalculateChecksum(filePath)
	if err != nil {
		return fmt.Errorf("failed to calculate checksum: %w", err)
	}

	expectedChecksum = strings.ToLower(strings.TrimSpace(expectedChecksum))
	actualChecksum = strings.ToLower(actualChecksum)

	if actualChecksum != expectedChecksum {
		return fmt.Errorf("%w: expected %s, got %s", ErrChecksumMismatch, expectedChecksum, actualChecksum)
	}

	return nil
}

func CalculateChecksum(filePath string) (string, error) {
	file, err := os.Open(filePath)
	if err != nil {
		return "", fmt.Errorf("failed to open file: %w", err)
	}
	defer file.Close()

	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", fmt.Errorf("failed to calculate hash: %w", err)
	}

	return hex.EncodeToString(hash.Sum(nil)), nil
}

func (m *InstallerManager) extractPackage(ctx context.Context, packagePath, destDir string, reporter ProgressReporter) error {
	file, err := os.Open(packagePath)
	if err != nil {
		return fmt.Errorf("%w: failed to open package: %v", ErrExtractionFailed, err)
	}
	defer file.Close()

	hash := sha256.New()
	teeReader := io.TeeReader(file, hash)

	gzReader, err := gzip.NewReader(teeReader)
	if err != nil {
		return fmt.Errorf("%w: failed to create gzip reader: %v", ErrExtractionFailed, err)
	}
	defer gzReader.Close()

	tarReader := tar.NewReader(gzReader)

	if err := os.MkdirAll(destDir, 0755); err != nil {
		return fmt.Errorf("%w: failed to create destination directory: %v", ErrExtractionFailed, err)
	}

	fileCount := 0
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		header, err := tarReader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("%w: failed to read tar header: %v", ErrExtractionFailed, err)
		}

		targetPath := filepath.Join(destDir, stripFirstComponent(header.Name))

		if !strings.HasPrefix(filepath.Clean(targetPath), filepath.Clean(destDir)) {
			return fmt.Errorf("%w: invalid file path in archive: %s", ErrExtractionFailed, header.Name)
		}

		switch header.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(targetPath, os.FileMode(header.Mode)); err != nil {
				return fmt.Errorf("%w: failed to create directory: %v", ErrExtractionFailed, err)
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(targetPath), 0755); err != nil {
				return fmt.Errorf("%w: failed to create parent directory: %v", ErrExtractionFailed, err)
			}

			outFile, err := os.OpenFile(targetPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, os.FileMode(header.Mode))
			if err != nil {
				return fmt.Errorf("%w: failed to create file: %v", ErrExtractionFailed, err)
			}

			if _, err := io.Copy(outFile, tarReader); err != nil {
				outFile.Close()
				return fmt.Errorf("%w: failed to write file: %v", ErrExtractionFailed, err)
			}
			outFile.Close()

			fileCount++
			if fileCount%100 == 0 {
				reporter.Report(InstallStepExtract, 50, fmt.Sprintf("Extracted %d files...", fileCount))
			}
		case tar.TypeSymlink:
			if err := os.Symlink(header.Linkname, targetPath); err != nil {
				if !os.IsExist(err) {
				}
			}
		}
	}

	if _, err := io.Copy(io.Discard, teeReader); err != nil {
		return fmt.Errorf("%w: failed to finish package checksum: %v", ErrExtractionFailed, err)
	}
	checksum := hex.EncodeToString(hash.Sum(nil))
	if err := writeManagedInstallMarkerWithChecksum(destDir, checksum); err != nil {
		return fmt.Errorf("%w: failed to write install marker: %v", ErrExtractionFailed, err)
	}

	return nil
}

func stripFirstComponent(path string) string {
	path = filepath.ToSlash(path)
	parts := strings.SplitN(path, "/", 2)
	if len(parts) > 1 {
		return parts[1]
	}
	return path
}

func (m *InstallerManager) ConfigureCluster(params *InstallParams) (string, error) {
	configDir := filepath.Join(params.InstallDir, "config")

	if _, err := os.Stat(configDir); os.IsNotExist(err) {
		return "", fmt.Errorf("%w: config directory not found at %s", ErrConfigGenerationFailed, configDir)
	}

	if params.DeploymentMode == DeploymentModeHybrid {
		hazelcastPath := filepath.Join(configDir, "hazelcast.yaml")
		if err := m.modifyHazelcastConfig(hazelcastPath, params); err != nil {
			return "", err
		}
	} else {
		masterPath := filepath.Join(configDir, "hazelcast-master.yaml")
		if err := m.modifyHazelcastConfig(masterPath, params); err != nil {
			return "", err
		}
		workerPath := filepath.Join(configDir, "hazelcast-worker.yaml")
		if err := m.modifyHazelcastConfig(workerPath, params); err != nil {
			return "", err
		}
	}

	clientPath := filepath.Join(configDir, "hazelcast-client.yaml")
	if err := m.modifyHazelcastClientConfig(clientPath, params); err != nil {
		return "", err
	}

	seatunnelPath := filepath.Join(configDir, "seatunnel.yaml")
	if err := m.modifySeaTunnelConfig(seatunnelPath, params); err != nil {
		return "", err
	}

	log4j2Path := filepath.Join(configDir, "log4j2.properties")
	if err := m.modifyLog4j2Config(log4j2Path, params); err != nil {
		return "", err
	}

	return seatunnelPath, nil
}

func backupFile(filePath string) error {
	if _, err := os.Stat(filePath); os.IsNotExist(err) {
		return nil
	}

	backupPath := filePath + ".bak"
	input, err := os.ReadFile(filePath)
	if err != nil {
		return fmt.Errorf("failed to read file for backup: %w", err)
	}

	if err := os.WriteFile(backupPath, input, 0644); err != nil {
		return fmt.Errorf("failed to write backup file: %w", err)
	}

	return nil
}

func (m *InstallerManager) modifyHazelcastConfig(filePath string, params *InstallParams) error {
	if err := backupFile(filePath); err != nil {
		return fmt.Errorf("%w: %v", ErrConfigGenerationFailed, err)
	}

	content, err := os.ReadFile(filePath)
	if err != nil {
		return fmt.Errorf("%w: failed to read %s: %v", ErrConfigGenerationFailed, filePath, err)
	}

	var root yaml.Node
	if err := yaml.Unmarshal(content, &root); err != nil {
		return fmt.Errorf("%w: failed to parse %s: %v", ErrConfigGenerationFailed, filePath, err)
	}

	memberList, port := hazelcastMemberListAndPort(params, filepath.Base(filePath))

	if err := setYAMLValue(&root, []string{"hazelcast", "network", "join", "tcp-ip", "member-list"}, memberList); err != nil {
		return fmt.Errorf("%w: failed to set member-list: %v", ErrConfigGenerationFailed, err)
	}
	if err := setYAMLValue(&root, []string{"hazelcast", "network", "port", "port"}, port); err != nil {
		return fmt.Errorf("%w: failed to set port: %v", ErrConfigGenerationFailed, err)
	}

	if strings.TrimSpace(params.ClusterName) != "" {
		if err := setYAMLValue(&root, []string{"hazelcast", "cluster-name"}, strings.TrimSpace(params.ClusterName)); err != nil {
			return fmt.Errorf("%w: failed to set cluster-name: %v", ErrConfigGenerationFailed, err)
		}
	}

	_ = setYAMLValueCreate(&root, []string{"hazelcast", "network", "rest-api", "enabled"}, true)
	_ = setYAMLValueCreate(&root, []string{"hazelcast", "network", "rest-api", "endpoint-groups", "CLUSTER_WRITE", "enabled"}, true)
	_ = setYAMLValueCreate(&root, []string{"hazelcast", "network", "rest-api", "endpoint-groups", "DATA", "enabled"}, true)

	output, err := yaml.Marshal(&root)
	if err != nil {
		return fmt.Errorf("%w: failed to marshal YAML: %v", ErrConfigGenerationFailed, err)
	}

	if err := os.WriteFile(filePath, output, 0644); err != nil {
		return fmt.Errorf("%w: failed to write %s: %v", ErrConfigGenerationFailed, filePath, err)
	}

	return nil
}

func hazelcastMemberListAndPort(params *InstallParams, fileName string) ([]string, int) {
	masterPort := params.ClusterPort
	if masterPort == 0 {
		masterPort = clustermembers.DefaultMasterPort
	}
	workerPort := params.WorkerPort
	if workerPort == 0 {
		workerPort = clustermembers.DefaultWorkerPort
	}

	var memberList []string
	port := masterPort
	if params.DeploymentMode == DeploymentModeHybrid {
		memberList = clustermembers.InstallerMemberList(clustermembers.ModeHybrid, params.MasterAddresses, nil, masterPort, 0)
	} else {
		memberList = clustermembers.InstallerMemberList(clustermembers.ModeSeparated, params.MasterAddresses, params.WorkerAddresses, masterPort, workerPort)
		if strings.Contains(fileName, "worker") && !strings.Contains(fileName, "master") {
			port = workerPort
		}
	}

	if len(memberList) == 0 {
		memberList = []string{clustermembers.FormatAddress("127.0.0.1", port)}
	}
	return memberList, port
}

func hazelcastClientMembers(params *InstallParams) []string {
	port := params.ClusterPort
	if port == 0 {
		port = clustermembers.DefaultMasterPort
	}
	memberList := clustermembers.FormatAddresses(params.MasterAddresses, port)
	if len(memberList) == 0 {
		memberList = []string{clustermembers.FormatAddress("127.0.0.1", port)}
	}
	return memberList
}

func (m *InstallerManager) modifyHazelcastClientConfig(filePath string, params *InstallParams) error {
	if err := backupFile(filePath); err != nil {
		return fmt.Errorf("%w: %v", ErrConfigGenerationFailed, err)
	}

	content, err := os.ReadFile(filePath)
	if err != nil {
		return fmt.Errorf("%w: failed to read %s: %v", ErrConfigGenerationFailed, filePath, err)
	}

	var root yaml.Node
	if err := yaml.Unmarshal(content, &root); err != nil {
		return fmt.Errorf("%w: failed to parse %s: %v", ErrConfigGenerationFailed, filePath, err)
	}

	memberList := hazelcastClientMembers(params)

	if err := setYAMLValue(&root, []string{"hazelcast-client", "network", "cluster-members"}, memberList); err != nil {
		return fmt.Errorf("%w: failed to set cluster-members: %v", ErrConfigGenerationFailed, err)
	}

	if strings.TrimSpace(params.ClusterName) != "" {
		if err := setYAMLValue(&root, []string{"hazelcast-client", "cluster-name"}, strings.TrimSpace(params.ClusterName)); err != nil {
			return fmt.Errorf("%w: failed to set client cluster-name: %v", ErrConfigGenerationFailed, err)
		}
	}

	output, err := yaml.Marshal(&root)
	if err != nil {
		return fmt.Errorf("%w: failed to marshal YAML: %v", ErrConfigGenerationFailed, err)
	}

	if err := os.WriteFile(filePath, output, 0644); err != nil {
		return fmt.Errorf("%w: failed to write %s: %v", ErrConfigGenerationFailed, filePath, err)
	}

	return nil
}

func (m *InstallerManager) modifySeaTunnelConfig(filePath string, params *InstallParams) error {
	if err := backupFile(filePath); err != nil {
		return fmt.Errorf("%w: %v", ErrConfigGenerationFailed, err)
	}

	content, err := os.ReadFile(filePath)
	if err != nil {
		return fmt.Errorf("%w: failed to read %s: %v", ErrConfigGenerationFailed, filePath, err)
	}

	var root yaml.Node
	if err := yaml.Unmarshal(content, &root); err != nil {
		return fmt.Errorf("%w: failed to parse %s: %v", ErrConfigGenerationFailed, filePath, err)
	}

	capabilities := seatunnelmeta.CapabilitiesForVersion(params.Version)

	if capabilities.SupportsHTTPService {
		enableHTTP := capabilities.DefaultHTTPEnabled
		if params.EnableHTTP != nil {
			enableHTTP = *params.EnableHTTP
		}
		_ = setYAMLValueCreate(&root, []string{"seatunnel", "engine", "http", "enable-http"}, enableHTTP)
		if params.HTTPPort > 0 {
			_ = setYAMLValueCreate(&root, []string{"seatunnel", "engine", "http", "port"}, params.HTTPPort)
			_ = setYAMLValueCreate(&root, []string{"seatunnel", "engine", "http", "enable-dynamic-port"}, false)
		}
	}

	if capabilities.SupportsDynamicSlot {
		dynamicSlotValue := capabilities.DefaultDynamicSlot
		if params.DynamicSlot != nil {
			dynamicSlotValue = *params.DynamicSlot
		}
		_ = setYAMLValueCreate(&root, []string{"seatunnel", "engine", "slot-service", "dynamic-slot"}, dynamicSlotValue)
		if capabilities.SupportsSlotAllocationStrategy {
			slotAllocationStrategy := capabilities.DefaultSlotAllocationStrategy
			if strings.TrimSpace(params.SlotAllocationStrategy) != "" {
				slotAllocationStrategy = strings.ToUpper(strings.TrimSpace(params.SlotAllocationStrategy))
			}
			_ = deleteYAMLKey(&root, []string{"seatunnel", "engine", "slot-service", "slot-allocation-strategy"})
			_ = setYAMLValueCreate(&root, []string{"seatunnel", "engine", "slot-service", "slot-allocate-strategy"}, slotAllocationStrategy)
		}
		if !dynamicSlotValue && capabilities.SupportsSlotNum {
			slotNumValue := capabilities.DefaultStaticSlotNum
			if params.SlotNum != nil && *params.SlotNum > 0 {
				slotNumValue = *params.SlotNum
			}
			_ = setYAMLValueCreate(&root, []string{"seatunnel", "engine", "slot-service", "slot-num"}, slotNumValue)
			if capabilities.SupportsJobScheduleStrategy {
				jobScheduleStrategy := capabilities.DefaultJobScheduleStrategy
				if strings.TrimSpace(params.JobScheduleStrategy) != "" {
					jobScheduleStrategy = strings.ToUpper(strings.TrimSpace(params.JobScheduleStrategy))
				}
				_ = setYAMLValueCreate(&root, []string{"seatunnel", "engine", "job-schedule-strategy"}, jobScheduleStrategy)
			}
		}
	}

	if capabilities.SupportsHistoryJobExpireMinutes {
		historyJobExpireMinutes := capabilities.DefaultHistoryJobExpireMinutes
		if params.HistoryJobExpireMinutes != nil && *params.HistoryJobExpireMinutes > 0 {
			historyJobExpireMinutes = *params.HistoryJobExpireMinutes
		}
		_ = setYAMLValueCreate(&root, []string{"seatunnel", "engine", "history-job-expire-minutes"}, historyJobExpireMinutes)
	}

	_ = setYAMLValueCreate(&root, []string{"seatunnel", "engine", "telemetry", "metric", "enabled"}, true)
	if capabilities.SupportsScheduledDeletionEnable {
		scheduledDeletionEnable := capabilities.DefaultScheduledDeletionEnable
		if params.ScheduledDeletionEnable != nil {
			scheduledDeletionEnable = *params.ScheduledDeletionEnable
		}
		_ = setYAMLValueCreate(&root, []string{"seatunnel", "engine", "telemetry", "logs", "scheduled-deletion-enable"}, scheduledDeletionEnable)
	}

	output, err := yaml.Marshal(&root)
	if err != nil {
		return fmt.Errorf("%w: failed to marshal YAML: %v", ErrConfigGenerationFailed, err)
	}

	if err := os.WriteFile(filePath, output, 0644); err != nil {
		return fmt.Errorf("%w: failed to write %s: %v", ErrConfigGenerationFailed, filePath, err)
	}

	return nil
}

func (m *InstallerManager) modifyLog4j2Config(filePath string, params *InstallParams) error {
	if _, err := os.Stat(filePath); os.IsNotExist(err) {
		return nil
	}
	if err := backupFile(filePath); err != nil {
		return fmt.Errorf("%w: %v", ErrConfigGenerationFailed, err)
	}
	content, err := os.ReadFile(filePath)
	if err != nil {
		return fmt.Errorf("%w: failed to read %s: %v", ErrConfigGenerationFailed, filePath, err)
	}

	lines := strings.Split(string(content), "\n")
	appenderRef := "fileAppender"
	if strings.EqualFold(strings.TrimSpace(string(params.JobLogMode)), string(JobLogModePerJob)) {
		appenderRef = "routingAppender"
	}

	for index, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "rootLogger.appenderRef.file.ref") {
			lines[index] = fmt.Sprintf("rootLogger.appenderRef.file.ref = %s", appenderRef)
		}
	}

	if err := os.WriteFile(filePath, []byte(strings.Join(lines, "\n")), 0o644); err != nil {
		return fmt.Errorf("%w: failed to write %s: %v", ErrConfigGenerationFailed, filePath, err)
	}
	return nil
}

func setYAMLValue(root *yaml.Node, path []string, value interface{}) error {
	if root == nil || len(path) == 0 {
		return fmt.Errorf("invalid arguments")
	}

	node := root
	if node.Kind == yaml.DocumentNode && len(node.Content) > 0 {
		node = node.Content[0]
	}

	for i := 0; i < len(path)-1; i++ {
		key := path[i]
		found := false

		if node.Kind == yaml.MappingNode {
			for j := 0; j < len(node.Content); j += 2 {
				if node.Content[j].Value == key {
					node = node.Content[j+1]
					found = true
					break
				}
			}
		}

		if !found {
			return fmt.Errorf("path not found: %s", strings.Join(path[:i+1], "."))
		}
	}

	targetKey := path[len(path)-1]
	if node.Kind == yaml.MappingNode {
		for j := 0; j < len(node.Content); j += 2 {
			if node.Content[j].Value == targetKey {
				return setNodeValue(node.Content[j+1], value)
			}
		}
	}

	return fmt.Errorf("key not found: %s", targetKey)
}

func setNodeValue(node *yaml.Node, value interface{}) error {
	switch v := value.(type) {
	case string:
		node.Kind = yaml.ScalarNode
		node.Tag = "!!str"
		node.Value = v
	case int:
		node.Kind = yaml.ScalarNode
		node.Tag = "!!int"
		node.Value = fmt.Sprintf("%d", v)
	case bool:
		node.Kind = yaml.ScalarNode
		node.Tag = "!!bool"
		node.Value = fmt.Sprintf("%t", v)
	case []string:
		node.Kind = yaml.SequenceNode
		node.Tag = "!!seq"
		node.Content = make([]*yaml.Node, len(v))
		for i, s := range v {
			node.Content[i] = &yaml.Node{
				Kind:  yaml.ScalarNode,
				Tag:   "!!str",
				Value: s,
			}
		}
	default:
		return fmt.Errorf("unsupported value type: %T", value)
	}
	return nil
}

func setYAMLValueCreate(root *yaml.Node, path []string, value interface{}) error {
	if root == nil || len(path) == 0 {
		return fmt.Errorf("invalid arguments")
	}

	node := root
	if node.Kind == yaml.DocumentNode {
		if len(node.Content) == 0 {
			node.Content = []*yaml.Node{
				{
					Kind: yaml.MappingNode,
					Tag:  "!!map",
				},
			}
		}
		node = node.Content[0]
	}

	if node.Kind != yaml.MappingNode {
		node.Kind = yaml.MappingNode
		node.Tag = "!!map"
	}

	current := node
	for i, key := range path {
		isLast := i == len(path)-1

		var valueNode *yaml.Node
		if current.Kind == yaml.MappingNode {
			for j := 0; j < len(current.Content); j += 2 {
				if current.Content[j].Value == key {
					valueNode = current.Content[j+1]
					break
				}
			}
		}

		if valueNode == nil {
			keyNode := &yaml.Node{
				Kind:  yaml.ScalarNode,
				Tag:   "!!str",
				Value: key,
			}
			valueNode = &yaml.Node{}
			current.Content = append(current.Content, keyNode, valueNode)
		}

		if isLast {
			return setNodeValue(valueNode, value)
		}

		if valueNode.Kind != yaml.MappingNode {
			valueNode.Kind = yaml.MappingNode
			valueNode.Tag = "!!map"
			valueNode.Content = nil
		}
		current = valueNode
	}

	return nil
}

func deleteYAMLKey(root *yaml.Node, path []string) error {
	if root == nil || len(path) == 0 {
		return fmt.Errorf("invalid arguments")
	}
	node := root
	if node.Kind == yaml.DocumentNode {
		if len(node.Content) == 0 {
			return nil
		}
		node = node.Content[0]
	}
	current := node
	for i, key := range path {
		if current == nil || current.Kind != yaml.MappingNode {
			return nil
		}
		found := -1
		for j := 0; j < len(current.Content); j += 2 {
			if current.Content[j].Value == key {
				found = j
				break
			}
		}
		if found < 0 {
			return nil
		}
		if i == len(path)-1 {
			current.Content = append(current.Content[:found], current.Content[found+2:]...)
			return nil
		}
		current = current.Content[found+1]
	}
	return nil
}

func setYAMLMapValueCreate(root *yaml.Node, path []string, values map[string]string) error {
	if err := setYAMLValueCreate(root, path, ""); err != nil {
		return err
	}
	node := root
	if node.Kind == yaml.DocumentNode {
		node = node.Content[0]
	}
	for i := 0; i < len(path); i++ {
		key := path[i]
		found := false
		if node.Kind == yaml.MappingNode {
			for j := 0; j < len(node.Content); j += 2 {
				if node.Content[j].Value == key {
					node = node.Content[j+1]
					found = true
					break
				}
			}
		}
		if !found {
			return fmt.Errorf("path not found: %s", strings.Join(path[:i+1], "."))
		}
	}
	if node.Kind != yaml.MappingNode {
		node.Kind = yaml.MappingNode
		node.Tag = "!!map"
		node.Content = nil
	}
	return setYAMLMapValue(root, path, values)
}

func getYAMLString(root *yaml.Node, path []string) string {
	if root == nil || len(path) == 0 {
		return ""
	}
	node := root
	if node.Kind == yaml.DocumentNode && len(node.Content) > 0 {
		node = node.Content[0]
	}
	for _, key := range path {
		found := false
		if node.Kind == yaml.MappingNode {
			for i := 0; i < len(node.Content); i += 2 {
				if node.Content[i].Value == key {
					node = node.Content[i+1]
					found = true
					break
				}
			}
		}
		if !found {
			return ""
		}
	}
	return strings.TrimSpace(node.Value)
}

func setYAMLMapValue(root *yaml.Node, path []string, values map[string]string) error {
	if root == nil || len(path) == 0 {
		return fmt.Errorf("invalid arguments")
	}

	node := root
	if node.Kind == yaml.DocumentNode && len(node.Content) > 0 {
		node = node.Content[0]
	}

	for i := 0; i < len(path); i++ {
		key := path[i]
		found := false

		if node.Kind == yaml.MappingNode {
			for j := 0; j < len(node.Content); j += 2 {
				if node.Content[j].Value == key {
					node = node.Content[j+1]
					found = true
					break
				}
			}
		}

		if !found {
			return fmt.Errorf("path not found: %s", strings.Join(path[:i+1], "."))
		}
	}

	if node.Kind != yaml.MappingNode {
		node.Kind = yaml.MappingNode
		node.Tag = "!!map"
	}

	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	newContent := make([]*yaml.Node, 0, len(values)*2)
	for _, k := range keys {
		v := values[k]
		keyNode := &yaml.Node{
			Kind:  yaml.ScalarNode,
			Tag:   "!!str",
			Value: k,
		}
		valueNode := &yaml.Node{
			Kind:  yaml.ScalarNode,
			Tag:   "!!str",
			Value: v,
		}
		newContent = append(newContent, keyNode, valueNode)
	}

	node.Content = newContent
	return nil
}

func ensureDocumentMappingNode(root *yaml.Node) *yaml.Node {
	node := root
	if node.Kind == yaml.DocumentNode {
		if len(node.Content) == 0 {
			node.Content = []*yaml.Node{{
				Kind: yaml.MappingNode,
				Tag:  "!!map",
			}}
		}
		node = node.Content[0]
	}
	if node.Kind != yaml.MappingNode {
		node.Kind = yaml.MappingNode
		node.Tag = "!!map"
		node.Content = nil
	}
	return node
}

func findMappingChildNode(parent *yaml.Node, key string) *yaml.Node {
	if parent == nil || parent.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i < len(parent.Content); i += 2 {
		if parent.Content[i].Value == key {
			return parent.Content[i+1]
		}
	}
	return nil
}

func ensureMappingChildNode(parent *yaml.Node, key string) *yaml.Node {
	if existing := findMappingChildNode(parent, key); existing != nil {
		return existing
	}
	valueNode := &yaml.Node{
		Kind: yaml.MappingNode,
		Tag:  "!!map",
	}
	appendMappingChildNode(parent, key, valueNode)
	return valueNode
}

func appendMappingChildNode(parent *yaml.Node, key string, value *yaml.Node) {
	if parent.Kind != yaml.MappingNode {
		parent.Kind = yaml.MappingNode
		parent.Tag = "!!map"
		parent.Content = nil
	}
	keyNode := &yaml.Node{
		Kind:  yaml.ScalarNode,
		Tag:   "!!str",
		Value: key,
	}
	parent.Content = append(parent.Content, keyNode, value)
}

func removeMappingKey(parent *yaml.Node, key string) *yaml.Node {
	if parent == nil || parent.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i < len(parent.Content); i += 2 {
		if parent.Content[i].Value == key {
			value := parent.Content[i+1]
			parent.Content = append(parent.Content[:i], parent.Content[i+2:]...)
			return value
		}
	}
	return nil
}

func setMappingScalarValue(parent *yaml.Node, key string, value interface{}) {
	node := ensureMappingChildNode(parent, key)
	_ = setNodeValue(node, value)
}

func getMappingString(parent *yaml.Node, key string) string {
	node := findMappingChildNode(parent, key)
	if node == nil || node.Kind != yaml.ScalarNode {
		return ""
	}
	return node.Value
}

func buildStringMapNodeContent(values map[string]string) []*yaml.Node {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	content := make([]*yaml.Node, 0, len(values)*2)
	for _, key := range keys {
		content = append(content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: values[key]},
		)
	}
	return content
}

func (m *InstallerManager) Uninstall(ctx context.Context, installDir string) error {
	stopTrackedSTXJavaProxy(ctx, installDir)
	_, err := RemoveManagedInstallDir(installDir)
	return err
}
