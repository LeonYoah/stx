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

// Package installer provides SeaTunnel installation management for the Agent.
// installer 包提供 Agent 的 SeaTunnel 安装管理功能。
//
// This package provides:
// 此包提供：
// - Online/offline installation / 在线/离线安装
// - Package download and verification / 安装包下载和验证
// - Configuration generation / 配置生成
// - Upgrade and rollback / 升级和回滚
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
	"gopkg.in/yaml.v3"
)

// Common errors for installation management
// 安装管理的常见错误
var (
	// ErrPackageNotFound indicates the installation package was not found
	// ErrPackageNotFound 表示安装包未找到
	ErrPackageNotFound = errors.New("installation package not found")

	// ErrChecksumMismatch indicates the package checksum verification failed
	// ErrChecksumMismatch 表示安装包校验和验证失败
	ErrChecksumMismatch = errors.New("package checksum mismatch")

	// ErrDownloadFailed indicates the package download failed
	// ErrDownloadFailed 表示安装包下载失败
	ErrDownloadFailed = errors.New("package download failed")

	// ErrExtractionFailed indicates the package extraction failed
	// ErrExtractionFailed 表示安装包解压失败
	ErrExtractionFailed = errors.New("package extraction failed")

	// ErrConfigGenerationFailed indicates the configuration generation failed
	// ErrConfigGenerationFailed 表示配置生成失败
	ErrConfigGenerationFailed = errors.New("configuration generation failed")

	// ErrInstallDirNotWritable indicates the installation directory is not writable
	// ErrInstallDirNotWritable 表示安装目录不可写
	ErrInstallDirNotWritable = errors.New("installation directory is not writable")

	// ErrInvalidDeploymentMode indicates an invalid deployment mode
	// ErrInvalidDeploymentMode 表示无效的部署模式
	ErrInvalidDeploymentMode = errors.New("invalid deployment mode")

	// ErrInvalidNodeRole indicates an invalid node role
	// ErrInvalidNodeRole 表示无效的节点角色
	ErrInvalidNodeRole = errors.New("invalid node role")

	// ErrInvalidMirrorSource indicates an invalid mirror source
	// ErrInvalidMirrorSource 表示无效的镜像源
	ErrInvalidMirrorSource = errors.New("invalid mirror source")
)

// MirrorSource represents the download mirror source
// MirrorSource 表示下载镜像源
type MirrorSource string

const (
	// MirrorAliyun is the Aliyun mirror (default, fastest in China)
	// MirrorAliyun 是阿里云镜像（默认，国内最快）
	MirrorAliyun MirrorSource = "aliyun"

	// MirrorApache is the official Apache mirror
	// MirrorApache 是 Apache 官方镜像
	MirrorApache MirrorSource = "apache"

	// MirrorHuaweiCloud is the Huawei Cloud mirror
	// MirrorHuaweiCloud 是华为云镜像
	MirrorHuaweiCloud MirrorSource = "huaweicloud"
)

// MirrorURLs maps mirror sources to their base URLs
// MirrorURLs 将镜像源映射到其基础 URL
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

// GetDownloadURL generates the download URL for a specific version and mirror
// GetDownloadURL 为特定版本和镜像生成下载 URL
func GetDownloadURL(mirror MirrorSource, version string) string {
	baseURL, ok := MirrorURLs[mirror]
	if !ok {
		baseURL = MirrorURLs[MirrorAliyun] // Default to Aliyun / 默认使用阿里云
	}

	// Standard Apache mirror format / 标准 Apache 镜像格式
	// Example: https://mirrors.aliyun.com/apache/seatunnel/2.3.12/apache-seatunnel-2.3.12-bin.tar.gz
	return fmt.Sprintf("%s/%s/apache-seatunnel-%s-bin.tar.gz", baseURL, version, version)
}

// GetAllMirrorURLs returns download URLs from all mirrors for a version
// GetAllMirrorURLs 返回某版本所有镜像的下载 URL
func GetAllMirrorURLs(version string) map[MirrorSource]string {
	urls := make(map[MirrorSource]string)
	for mirror := range MirrorURLs {
		urls[mirror] = GetDownloadURL(mirror, version)
	}
	return urls
}

// ValidateMirrorSource validates if the mirror source is valid
// ValidateMirrorSource 验证镜像源是否有效
func ValidateMirrorSource(mirror MirrorSource) bool {
	_, ok := MirrorURLs[mirror]
	return ok
}

// InstallMode represents the installation mode
// InstallMode 表示安装模式
type InstallMode string

const (
	// InstallModeOnline indicates online installation (download from mirror)
	// InstallModeOnline 表示在线安装（从镜像源下载）
	InstallModeOnline InstallMode = "online"

	// InstallModeOffline indicates offline installation (use local package)
	// InstallModeOffline 表示离线安装（使用本地安装包）
	InstallModeOffline InstallMode = "offline"
)

// DeploymentMode represents the SeaTunnel deployment mode
// DeploymentMode 表示 SeaTunnel 部署模式
type DeploymentMode string

const (
	// DeploymentModeHybrid indicates hybrid mode (master and worker on same node)
	// DeploymentModeHybrid 表示混合模式（master 和 worker 在同一节点）
	DeploymentModeHybrid DeploymentMode = "hybrid"

	// DeploymentModeSeparated indicates separated mode (master and worker on different nodes)
	// DeploymentModeSeparated 表示分离模式（master 和 worker 在不同节点）
	DeploymentModeSeparated DeploymentMode = "separated"
)

// JobLogMode represents the SeaTunnel log output mode.
// JobLogMode 表示 SeaTunnel 日志输出模式。
type JobLogMode string

const (
	// JobLogModeMixed writes all jobs into the shared engine log.
	// JobLogModeMixed 将所有作业写入共享引擎日志。
	JobLogModeMixed JobLogMode = "mixed"
	// JobLogModePerJob writes each job into a dedicated log file.
	// JobLogModePerJob 将每个作业写入独立日志文件。
	JobLogModePerJob JobLogMode = "per_job"
)

// NodeRole represents the node role in a cluster
// NodeRole 表示集群中的节点角色
type NodeRole string

const (
	// NodeRoleMaster indicates a master node
	// NodeRoleMaster 表示 master 节点
	NodeRoleMaster NodeRole = "master"

	// NodeRoleWorker indicates a worker node
	// NodeRoleWorker 表示 worker 节点
	NodeRoleWorker NodeRole = "worker"

	// NodeRoleMasterWorker indicates a hybrid node (both master and worker)
	// NodeRoleMasterWorker 表示混合节点（同时是 master 和 worker）
	NodeRoleMasterWorker NodeRole = "master/worker"
)

// InstallStep represents a step in the installation process
// InstallStep 表示安装过程中的步骤
type InstallStep string

const (
	// InstallStepDownload is the download step
	// InstallStepDownload 是下载步骤
	InstallStepDownload InstallStep = "download"

	// InstallStepVerify is the verification step
	// InstallStepVerify 是验证步骤
	InstallStepVerify InstallStep = "verify"

	// InstallStepExtract is the extraction step
	// InstallStepExtract 是解压步骤
	InstallStepExtract InstallStep = "extract"

	// InstallStepConfigureCluster is the cluster configuration step
	// InstallStepConfigureCluster 是集群配置步骤
	InstallStepConfigureCluster InstallStep = "configure_cluster"

	// InstallStepConfigureCheckpoint is the checkpoint configuration step
	// InstallStepConfigureCheckpoint 是检查点配置步骤
	InstallStepConfigureCheckpoint InstallStep = "configure_checkpoint"

	// InstallStepConfigureIMAP is the IMAP persistence configuration step
	// InstallStepConfigureIMAP 是 IMAP 持久化配置步骤
	InstallStepConfigureIMAP InstallStep = "configure_imap"

	// InstallStepConfigureJVM is the JVM configuration step
	// InstallStepConfigureJVM 是 JVM 配置步骤
	InstallStepConfigureJVM InstallStep = "configure_jvm"

	// InstallStepInstallPlugins is the plugin installation step
	// InstallStepInstallPlugins 是插件安装步骤
	InstallStepInstallPlugins InstallStep = "install_plugins"

	// InstallStepRegisterCluster is the cluster registration step
	// InstallStepRegisterCluster 是集群注册步骤
	InstallStepRegisterCluster InstallStep = "register_cluster"

	// InstallStepComplete is the completion step
	// InstallStepComplete 是完成步骤
	InstallStepComplete InstallStep = "complete"
)

// CheckpointStorageType represents the checkpoint storage type
// CheckpointStorageType 表示检查点存储类型
type CheckpointStorageType string

const (
	// CheckpointStorageLocalFile is local file storage (not recommended for production)
	// CheckpointStorageLocalFile 是本地文件存储（不建议生产环境使用）
	CheckpointStorageLocalFile CheckpointStorageType = "LOCAL_FILE"

	// CheckpointStorageHDFS is HDFS storage
	// CheckpointStorageHDFS 是 HDFS 存储
	CheckpointStorageHDFS CheckpointStorageType = "HDFS"

	// CheckpointStorageOSS is Aliyun OSS storage
	// CheckpointStorageOSS 是阿里云 OSS 存储
	CheckpointStorageOSS CheckpointStorageType = "OSS"

	// CheckpointStorageS3 is AWS S3 or S3-compatible storage
	// CheckpointStorageS3 是 AWS S3 或 S3 兼容存储
	CheckpointStorageS3 CheckpointStorageType = "S3"
)

// IMAPStorageType represents the IMAP persistence storage type.
// IMAPStorageType 表示 IMAP 持久化存储类型
type IMAPStorageType string

const (
	IMAPStorageDisabled  IMAPStorageType = "DISABLED"
	IMAPStorageLocalFile IMAPStorageType = "LOCAL_FILE"
	IMAPStorageHDFS      IMAPStorageType = "HDFS"
	IMAPStorageOSS       IMAPStorageType = "OSS"
	IMAPStorageS3        IMAPStorageType = "S3"
)

// CheckpointConfig contains checkpoint storage configuration
// CheckpointConfig 包含检查点存储配置
type CheckpointConfig struct {
	// StorageType is the checkpoint storage type
	// StorageType 是检查点存储类型
	StorageType CheckpointStorageType `json:"storage_type"`

	// Namespace is the checkpoint storage path/namespace
	// Namespace 是检查点存储路径/命名空间
	Namespace string `json:"namespace"`

	// HDFS configuration / HDFS 配置
	HDFSNameNodeHost string `json:"hdfs_namenode_host,omitempty"`
	HDFSNameNodePort int    `json:"hdfs_namenode_port,omitempty"`

	// HDFS Kerberos authentication / HDFS Kerberos 认证
	KerberosPrincipal      string `json:"kerberos_principal,omitempty"`
	KerberosKeytabFilePath string `json:"kerberos_keytab_file_path,omitempty"`

	// HDFS HA mode configuration / HDFS HA 模式配置
	HDFSHAEnabled             bool   `json:"hdfs_ha_enabled,omitempty"`
	HDFSNameServices          string `json:"hdfs_name_services,omitempty"`           // e.g., "usdp-bing"
	HDFSHANamenodes           string `json:"hdfs_ha_namenodes,omitempty"`            // e.g., "nn1,nn2"
	HDFSNamenodeRPCAddress1   string `json:"hdfs_namenode_rpc_address_1,omitempty"`  // e.g., "usdp-bing-nn1:8020"
	HDFSNamenodeRPCAddress2   string `json:"hdfs_namenode_rpc_address_2,omitempty"`  // e.g., "usdp-bing-nn2:8020"
	HDFSFailoverProxyProvider string `json:"hdfs_failover_proxy_provider,omitempty"` // default: org.apache.hadoop.hdfs.server.namenode.ha.ConfiguredFailoverProxyProvider
	// HdfsSitePath 对应 SeaTunnel hdfs_site_path。
	// HdfsSitePath maps to SeaTunnel hdfs_site_path.
	HdfsSitePath string `json:"hdfs_site_path,omitempty"`
	// DisableCache 对应 disable.cache；nil 表示不写入该键。
	// DisableCache maps to disable.cache; nil omits the key.
	DisableCache *bool `json:"disable_cache,omitempty"`

	// OSS/S3 configuration / OSS/S3 配置
	StorageEndpoint  string `json:"storage_endpoint,omitempty"`
	StorageAccessKey string `json:"storage_access_key,omitempty"`
	StorageSecretKey string `json:"storage_secret_key,omitempty"`
	StorageBucket    string `json:"storage_bucket,omitempty"`
	// S3CredentialsProvider 对应 fs.s3a.aws.credentials.provider。
	// S3CredentialsProvider maps to fs.s3a.aws.credentials.provider.
	S3CredentialsProvider string `json:"s3_credentials_provider,omitempty"`
}

// IMAPConfig contains IMAP persistence storage configuration.
// IMAPConfig 包含 IMAP 持久化存储配置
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
}

// JVMConfig contains JVM memory configuration
// JVMConfig 包含 JVM 内存配置
type JVMConfig struct {
	// HybridHeapSize 是混合模式堆大小（MB）；历史 1–128 按 GB 兼容换算。
	// HybridHeapSize is the hybrid-mode heap size in MB; legacy values 1–128 mean GB and are converted.
	HybridHeapSize int `json:"hybrid_heap_size"`

	// MasterHeapSize 是 master 节点堆大小（MB）；历史 1–128 按 GB 兼容换算。
	// MasterHeapSize is the master heap size in MB; legacy values 1–128 mean GB and are converted.
	MasterHeapSize int `json:"master_heap_size"`

	// WorkerHeapSize 是 worker 节点堆大小（MB）；历史 1–128 按 GB 兼容换算。
	// WorkerHeapSize is the worker heap size in MB; legacy values 1–128 mean GB and are converted.
	WorkerHeapSize int `json:"worker_heap_size"`
}

// ConnectorConfig contains connector installation configuration
// ConnectorConfig 包含连接器安装配置
type ConnectorConfig struct {
	// InstallConnectors indicates whether to install connectors
	// InstallConnectors 表示是否安装连接器
	InstallConnectors bool `json:"install_connectors"`

	// Connectors is the list of connectors to install
	// Connectors 是要安装的连接器列表
	Connectors []string `json:"connectors,omitempty"`

	// PluginRepo is the plugin repository source
	// PluginRepo 是插件仓库源
	PluginRepo MirrorSource `json:"plugin_repo,omitempty"`
}

// StepStatus represents the status of an installation step
// StepStatus 表示安装步骤的状态
type StepStatus string

const (
	// StepStatusPending indicates the step is pending
	// StepStatusPending 表示步骤待执行
	StepStatusPending StepStatus = "pending"

	// StepStatusRunning indicates the step is running
	// StepStatusRunning 表示步骤正在执行
	StepStatusRunning StepStatus = "running"

	// StepStatusSuccess indicates the step completed successfully
	// StepStatusSuccess 表示步骤执行成功
	StepStatusSuccess StepStatus = "success"

	// StepStatusFailed indicates the step failed
	// StepStatusFailed 表示步骤执行失败
	StepStatusFailed StepStatus = "failed"

	// StepStatusSkipped indicates the step was skipped
	// StepStatusSkipped 表示步骤被跳过
	StepStatusSkipped StepStatus = "skipped"
)

// StepInfo contains information about an installation step
// StepInfo 包含安装步骤的信息
type StepInfo struct {
	// Step is the step identifier
	// Step 是步骤标识符
	Step InstallStep `json:"step"`

	// Name is the step name
	// Name 是步骤名称
	Name string `json:"name"`

	// Description is the step description
	// Description 是步骤描述
	Description string `json:"description"`

	// Status is the current status
	// Status 是当前状态
	Status StepStatus `json:"status"`

	// Progress is the progress percentage (0-100)
	// Progress 是进度百分比（0-100）
	Progress int `json:"progress"`

	// Message is the current status message
	// Message 是当前状态消息
	Message string `json:"message,omitempty"`

	// Error is the error message if failed
	// Error 是失败时的错误消息
	Error string `json:"error,omitempty"`

	// StartTime is when the step started
	// StartTime 是步骤开始时间
	StartTime *time.Time `json:"start_time,omitempty"`

	// EndTime is when the step ended
	// EndTime 是步骤结束时间
	EndTime *time.Time `json:"end_time,omitempty"`

	// Retryable indicates if the step can be retried
	// Retryable 表示步骤是否可重试
	Retryable bool `json:"retryable"`
}

// InstallationSteps defines all installation steps in order
// InstallationSteps 定义所有安装步骤的顺序
// Note: Agent manages SeaTunnel process lifecycle, no systemd auto-start needed
// 注意：Agent 管理 SeaTunnel 进程生命周期，不需要 systemd 开机自启动
// Note: Precheck is done separately via Prechecker, not part of installation steps
// 注意：预检通过 Prechecker 单独完成，不是安装步骤的一部分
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

// ============================================================================
// One-Click Installation API Types (for frontend integration)
// 一键安装 API 类型（用于前端集成）
// ============================================================================

// PackageInfo contains information about a SeaTunnel package
// PackageInfo 包含 SeaTunnel 安装包信息
type PackageInfo struct {
	// Version is the SeaTunnel version
	// Version 是 SeaTunnel 版本
	Version string `json:"version"`

	// FileName is the package file name
	// FileName 是安装包文件名
	FileName string `json:"file_name"`

	// FileSize is the package file size in bytes
	// FileSize 是安装包文件大小（字节）
	FileSize int64 `json:"file_size"`

	// Checksum is the SHA256 checksum
	// Checksum 是 SHA256 校验和
	Checksum string `json:"checksum,omitempty"`

	// DownloadURLs contains download URLs from different mirrors
	// DownloadURLs 包含不同镜像的下载 URL
	DownloadURLs map[MirrorSource]string `json:"download_urls"`

	// IsLocal indicates if the package is available locally
	// IsLocal 表示安装包是否在本地可用
	IsLocal bool `json:"is_local"`

	// LocalPath is the local file path if available
	// LocalPath 是本地文件路径（如果可用）
	LocalPath string `json:"local_path,omitempty"`

	// UploadedAt is when the package was uploaded (for local packages)
	// UploadedAt 是安装包上传时间（本地安装包）
	UploadedAt *time.Time `json:"uploaded_at,omitempty"`
}

// InstallationRequest is the request for one-click installation (from Control Plane to Agent)
// InstallationRequest 是一键安装的请求（从 Control Plane 到 Agent）
// Note: Package is transferred from Control Plane, not downloaded by Agent
// 注意：安装包从 Control Plane 传输，而不是由 Agent 下载
type InstallationRequest struct {
	// HostID is the target host ID
	// HostID 是目标主机 ID
	HostID string `json:"host_id"`

	// ClusterID is the cluster to join after installation
	// ClusterID 是安装后要加入的集群
	ClusterID string `json:"cluster_id"`

	// Version is the SeaTunnel version to install
	// Version 是要安装的 SeaTunnel 版本
	Version string `json:"version"`

	// DeploymentMode is hybrid or separated
	// DeploymentMode 是混合或分离模式
	DeploymentMode DeploymentMode `json:"deployment_mode"`

	// NodeRole is master or worker
	// NodeRole 是 master 或 worker
	NodeRole NodeRole `json:"node_role"`

	// MasterAddresses is the list of master node addresses
	// MasterAddresses 是 master 节点地址列表
	MasterAddresses []string `json:"master_addresses,omitempty"`

	// WorkerAddresses is the list of worker node addresses
	// WorkerAddresses 是 worker 节点地址列表
	WorkerAddresses []string `json:"worker_addresses,omitempty"`

	// ClusterPort is the cluster communication port
	// ClusterPort 是集群通信端口
	ClusterPort int `json:"cluster_port,omitempty"`

	// HTTPPort is the HTTP API port
	// HTTPPort 是 HTTP API 端口
	HTTPPort int `json:"http_port,omitempty"`

	// JVM is the JVM configuration
	// JVM 是 JVM 配置
	JVM *JVMConfig `json:"jvm,omitempty"`

	// Checkpoint is the checkpoint configuration
	// Checkpoint 是检查点配置
	Checkpoint *CheckpointConfig `json:"checkpoint,omitempty"`

	// IMAP is the IMAP persistence configuration
	// IMAP 是 IMAP 持久化配置
	IMAP *IMAPConfig `json:"imap,omitempty"`

	// Connector is the connector configuration
	// Connector 是连接器配置
	Connector *ConnectorConfig `json:"connector,omitempty"`
}

// PackageTransferSource defines how Agent receives the package
// PackageTransferSource 定义 Agent 如何接收安装包
type PackageTransferSource string

const (
	// PackageTransferFromControlPlane means package is transferred from Control Plane via gRPC stream
	// PackageTransferFromControlPlane 表示安装包通过 gRPC 流从 Control Plane 传输
	PackageTransferFromControlPlane PackageTransferSource = "control_plane"

	// PackageTransferFromURL means package is downloaded from a URL (fallback)
	// PackageTransferFromURL 表示安装包从 URL 下载（备用）
	PackageTransferFromURL PackageTransferSource = "url"

	// PackageTransferLocal means package is already on the Agent node
	// PackageTransferLocal 表示安装包已在 Agent 节点上
	PackageTransferLocal PackageTransferSource = "local"
)

// PackageTransferInfo contains information for package transfer
// PackageTransferInfo 包含安装包传输信息
type PackageTransferInfo struct {
	// Source is how the package will be transferred
	// Source 是安装包的传输方式
	Source PackageTransferSource `json:"source"`

	// Version is the SeaTunnel version
	// Version 是 SeaTunnel 版本
	Version string `json:"version"`

	// FileName is the package file name
	// FileName 是安装包文件名
	FileName string `json:"file_name"`

	// FileSize is the package file size in bytes
	// FileSize 是安装包文件大小（字节）
	FileSize int64 `json:"file_size"`

	// Checksum is the SHA256 checksum for verification
	// Checksum 是用于验证的 SHA256 校验和
	Checksum string `json:"checksum"`

	// DownloadURL is the URL to download from (for URL source)
	// DownloadURL 是下载 URL（用于 URL 源）
	DownloadURL string `json:"download_url,omitempty"`

	// LocalPath is the local file path (for local source)
	// LocalPath 是本地文件路径（用于本地源）
	LocalPath string `json:"local_path,omitempty"`
}

// InstallationStatus represents the current installation status
// InstallationStatus 表示当前安装状态
type InstallationStatus struct {
	// ID is the installation task ID
	// ID 是安装任务 ID
	ID string `json:"id"`

	// HostID is the target host ID
	// HostID 是目标主机 ID
	HostID string `json:"host_id"`

	// Status is the overall status
	// Status 是总体状态
	Status StepStatus `json:"status"`

	// CurrentStep is the current step being executed
	// CurrentStep 是当前正在执行的步骤
	CurrentStep InstallStep `json:"current_step"`

	// Steps contains status of all steps
	// Steps 包含所有步骤的状态
	Steps []StepInfo `json:"steps"`

	// Progress is the overall progress percentage (0-100)
	// Progress 是总体进度百分比（0-100）
	Progress int `json:"progress"`

	// Message is the current status message
	// Message 是当前状态消息
	Message string `json:"message,omitempty"`

	// Error is the error message if failed
	// Error 是失败时的错误消息
	Error string `json:"error,omitempty"`

	// StartTime is when the installation started
	// StartTime 是安装开始时间
	StartTime time.Time `json:"start_time"`

	// EndTime is when the installation ended
	// EndTime 是安装结束时间
	EndTime *time.Time `json:"end_time,omitempty"`
}

// PackageUploadRequest is the request for uploading a package
// PackageUploadRequest 是上传安装包的请求
type PackageUploadRequest struct {
	// Version is the SeaTunnel version
	// Version 是 SeaTunnel 版本
	Version string `json:"version"`

	// FileName is the package file name
	// FileName 是安装包文件名
	FileName string `json:"file_name"`

	// Checksum is the expected SHA256 checksum (optional)
	// Checksum 是预期的 SHA256 校验和（可选）
	Checksum string `json:"checksum,omitempty"`
}

// AvailableVersions contains available SeaTunnel versions
// AvailableVersions 包含可用的 SeaTunnel 版本
type AvailableVersions struct {
	// Versions is the list of available versions
	// Versions 是可用版本列表
	Versions []string `json:"versions"`

	// RecommendedVersion is the recommended version
	// RecommendedVersion 是推荐版本
	RecommendedVersion string `json:"recommended_version"`

	// LocalPackages contains locally available packages
	// LocalPackages 包含本地可用的安装包
	LocalPackages []PackageInfo `json:"local_packages"`
}

// ProgressReporter is an interface for reporting installation progress
// ProgressReporter 是用于上报安装进度的接口
type ProgressReporter interface {
	// Report sends a progress update with the current step, progress percentage, and message
	// Report 发送进度更新，包含当前步骤、进度百分比和消息
	Report(step InstallStep, progress int, message string) error

	// ReportStepStart reports that a step has started
	// ReportStepStart 报告步骤已开始
	ReportStepStart(step InstallStep) error

	// ReportStepComplete reports that a step has completed successfully
	// ReportStepComplete 报告步骤已成功完成
	ReportStepComplete(step InstallStep) error

	// ReportStepFailed reports that a step has failed
	// ReportStepFailed 报告步骤已失败
	ReportStepFailed(step InstallStep, err error) error

	// ReportStepSkipped reports that a step was skipped
	// ReportStepSkipped 报告步骤被跳过
	ReportStepSkipped(step InstallStep, reason string) error
}

// NoOpProgressReporter is a ProgressReporter that does nothing
// NoOpProgressReporter 是一个不执行任何操作的 ProgressReporter
type NoOpProgressReporter struct{}

// Report implements ProgressReporter interface but does nothing
// Report 实现 ProgressReporter 接口但不执行任何操作
func (r *NoOpProgressReporter) Report(step InstallStep, progress int, message string) error {
	return nil
}

// ReportStepStart implements ProgressReporter interface but does nothing
// ReportStepStart 实现 ProgressReporter 接口但不执行任何操作
func (r *NoOpProgressReporter) ReportStepStart(step InstallStep) error {
	return nil
}

// ReportStepComplete implements ProgressReporter interface but does nothing
// ReportStepComplete 实现 ProgressReporter 接口但不执行任何操作
func (r *NoOpProgressReporter) ReportStepComplete(step InstallStep) error {
	return nil
}

// ReportStepFailed implements ProgressReporter interface but does nothing
// ReportStepFailed 实现 ProgressReporter 接口但不执行任何操作
func (r *NoOpProgressReporter) ReportStepFailed(step InstallStep, err error) error {
	return nil
}

// ReportStepSkipped implements ProgressReporter interface but does nothing
// ReportStepSkipped 实现 ProgressReporter 接口但不执行任何操作
func (r *NoOpProgressReporter) ReportStepSkipped(step InstallStep, reason string) error {
	return nil
}

// ChannelProgressReporter reports progress through a channel for frontend interaction
// ChannelProgressReporter 通过通道报告进度，用于前端交互
type ChannelProgressReporter struct {
	StepChan chan StepInfo
}

// NewChannelProgressReporter creates a new ChannelProgressReporter
// NewChannelProgressReporter 创建新的 ChannelProgressReporter
func NewChannelProgressReporter(bufferSize int) *ChannelProgressReporter {
	return &ChannelProgressReporter{
		StepChan: make(chan StepInfo, bufferSize),
	}
}

// Report implements ProgressReporter interface
// Report 实现 ProgressReporter 接口
func (r *ChannelProgressReporter) Report(step InstallStep, progress int, message string) error {
	r.StepChan <- StepInfo{
		Step:     step,
		Status:   StepStatusRunning,
		Progress: progress,
		Message:  message,
	}
	return nil
}

// ReportStepStart implements ProgressReporter interface
// ReportStepStart 实现 ProgressReporter 接口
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

// ReportStepComplete implements ProgressReporter interface
// ReportStepComplete 实现 ProgressReporter 接口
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

// ReportStepFailed implements ProgressReporter interface
// ReportStepFailed 实现 ProgressReporter 接口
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

// ReportStepSkipped implements ProgressReporter interface
// ReportStepSkipped 实现 ProgressReporter 接口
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

// Close closes the channel
// Close 关闭通道
func (r *ChannelProgressReporter) Close() {
	close(r.StepChan)
}

// InstallParams contains parameters for installation
// InstallParams 包含安装参数
// Note: Package is transferred from Control Plane, not downloaded by Agent directly
// 注意：安装包从 Control Plane 传输，而不是由 Agent 直接下载
type InstallParams struct {
	// Version is the SeaTunnel version to install
	// Version 是要安装的 SeaTunnel 版本
	Version string `json:"version"`

	// InstallDir is the installation directory
	// InstallDir 是安装目录
	InstallDir string `json:"install_dir"`

	// Mode is the installation mode (online/offline)
	// Mode 是安装模式（在线/离线）
	Mode InstallMode `json:"mode"`

	// Mirror is the mirror source for online installation
	// Mirror 是在线安装的镜像源
	Mirror MirrorSource `json:"mirror,omitempty"`

	// DownloadURL is the custom download URL (overrides mirror)
	// DownloadURL 是自定义下载 URL（覆盖镜像源）
	DownloadURL string `json:"download_url,omitempty"`

	// PackageTransfer contains package transfer information from Control Plane
	// PackageTransfer 包含从 Control Plane 传输安装包的信息
	PackageTransfer *PackageTransferInfo `json:"package_transfer,omitempty"`

	// PackagePath is the local package path (set after transfer or for local source)
	// PackagePath 是本地安装包路径（传输后设置或用于本地源）
	PackagePath string `json:"package_path,omitempty"`

	// PackageFileName is the expected package file name, used to locate an Agent-local package.
	// PackageFileName 是预期的安装包文件名，用于定位 Agent 本地安装包。
	PackageFileName string `json:"package_file_name,omitempty"`

	// AgentLocalPackagePath is an Agent-side file or directory used as fallback when the
	// Control Plane transfer is unavailable. No internet download is attempted.
	// AgentLocalPackagePath 是 Agent 侧的文件或目录，在 Control Plane 传输不可用时作为兜底；
	// 不会尝试从互联网下载。
	AgentLocalPackagePath string `json:"agent_package_path,omitempty"`

	// ExpectedChecksum is the expected SHA256 checksum of the package
	// ExpectedChecksum 是安装包的预期 SHA256 校验和
	ExpectedChecksum string `json:"expected_checksum,omitempty"`

	// DeploymentMode is the deployment mode (hybrid/separated)
	// DeploymentMode 是部署模式（混合/分离）
	DeploymentMode DeploymentMode `json:"deployment_mode"`

	// NodeRole is the node role (master/worker)
	// NodeRole 是节点角色（master/worker）
	NodeRole NodeRole `json:"node_role"`

	// ClusterName is the cluster name
	// ClusterName 是集群名称
	ClusterName string `json:"cluster_name"`

	// MasterAddresses is the list of master node addresses
	// MasterAddresses 是 master 节点地址列表
	MasterAddresses []string `json:"master_addresses,omitempty"`

	// WorkerAddresses is the list of worker node addresses (for separated mode)
	// WorkerAddresses 是 worker 节点地址列表（分离模式）
	WorkerAddresses []string `json:"worker_addresses,omitempty"`

	// ClusterPort is the cluster communication port (hybrid mode or master port)
	// ClusterPort 是集群通信端口（混合模式或 master 端口）
	ClusterPort int `json:"cluster_port"`

	// WorkerPort is the worker node port (separated mode only)
	// WorkerPort 是 worker 节点端口（仅分离模式）
	WorkerPort int `json:"worker_port,omitempty"`

	// HTTPPort is the HTTP API port
	// HTTPPort 是 HTTP API 端口
	HTTPPort int `json:"http_port"`

	// JavaProxyPort is the managed stx-java-proxy listen port. 0 means the default.
	// JavaProxyPort 是托管 stx-java-proxy 监听端口。0 表示使用默认端口。
	JavaProxyPort int `json:"java_proxy_port,omitempty"`

	// EnableHTTP controls whether the built-in HTTP API / Web UI is enabled.
	// EnableHTTP 控制是否启用内置 HTTP API / Web UI。
	EnableHTTP *bool `json:"enable_http,omitempty"`

	// DynamicSlot enables dynamic slot allocation (default: true)
	// DynamicSlot 启用动态槽位分配（默认：true）
	DynamicSlot *bool `json:"dynamic_slot,omitempty"`

	// SlotNum is the explicit static slot count written when dynamic slot is disabled.
	// SlotNum 是关闭动态 slot 时写入的显式静态 slot 数量。
	SlotNum *int `json:"slot_num,omitempty"`

	// SlotAllocationStrategy controls how slot-service picks workers when supported.
	// SlotAllocationStrategy 控制在版本支持时 slot-service 如何选择 worker。
	SlotAllocationStrategy string `json:"slot_allocation_strategy,omitempty"`

	// JobScheduleStrategy controls WAIT/REJECT behavior for static slot mode.
	// JobScheduleStrategy 控制静态 slot 模式下的 WAIT/REJECT 调度行为。
	JobScheduleStrategy string `json:"job_schedule_strategy,omitempty"`

	// HistoryJobExpireMinutes configures finished job metadata retention.
	// HistoryJobExpireMinutes 配置历史作业元数据保留时长。
	HistoryJobExpireMinutes *int `json:"history_job_expire_minutes,omitempty"`

	// ScheduledDeletionEnable controls whether expired history also deletes log files.
	// ScheduledDeletionEnable 控制历史过期时是否连带删除日志文件。
	ScheduledDeletionEnable *bool `json:"scheduled_deletion_enable,omitempty"`

	// JobLogMode controls mixed vs per-job file output.
	// JobLogMode 控制混合日志或单 Job 独立日志文件模式。
	JobLogMode JobLogMode `json:"job_log_mode,omitempty"`

	// JVM is the JVM memory configuration
	// JVM 是 JVM 内存配置
	JVM *JVMConfig `json:"jvm,omitempty"`

	// Checkpoint is the checkpoint storage configuration
	// Checkpoint 是检查点存储配置
	Checkpoint *CheckpointConfig `json:"checkpoint,omitempty"`

	// IMAP is the IMAP persistence configuration
	// IMAP 是 IMAP 持久化配置
	IMAP *IMAPConfig `json:"imap,omitempty"`

	// Connector is the connector installation configuration
	// Connector 是连接器安装配置
	Connector *ConnectorConfig `json:"connector,omitempty"`

	// ClusterID is the cluster ID to register after installation (for cluster registration)
	// ClusterID 是安装后要注册的集群 ID（用于集群注册）
	ClusterID string `json:"cluster_id,omitempty"`
}

// DefaultInstallParams returns default installation parameters
// DefaultInstallParams 返回默认安装参数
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
			HybridHeapSize: 3072, // 3GB hybrid default as MB / 混合模式默认 3GB（以 MB 计）
			MasterHeapSize: 2048, // 2GB master default as MB / master 默认 2GB（以 MB 计）
			WorkerHeapSize: 2048, // 2GB worker default as MB / worker 默认 2GB（以 MB 计）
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

// DefaultJVMConfig returns default JVM configuration
// DefaultJVMConfig 返回默认 JVM 配置
func DefaultJVMConfig() *JVMConfig {
	return &JVMConfig{
		HybridHeapSize: 3072,
		MasterHeapSize: 2048,
		WorkerHeapSize: 2048,
	}
}

// DefaultCheckpointConfig returns default checkpoint configuration
// DefaultCheckpointConfig 返回默认检查点配置
func DefaultCheckpointConfig() *CheckpointConfig {
	return &CheckpointConfig{
		StorageType: CheckpointStorageLocalFile,
		Namespace:   "/opt/seatunnel/checkpoint/",
	}
}

// DefaultIMAPConfig returns default IMAP configuration
// DefaultIMAPConfig 返回默认 IMAP 配置
func DefaultIMAPConfig() *IMAPConfig {
	return &IMAPConfig{
		StorageType: IMAPStorageDisabled,
		Namespace:   "/opt/seatunnel/imap/",
	}
}

// DefaultConnectorConfig returns default connector configuration
// DefaultConnectorConfig 返回默认连接器配置
func DefaultConnectorConfig() *ConnectorConfig {
	return &ConnectorConfig{
		InstallConnectors: true,
		Connectors:        []string{"jdbc", "hive"},
		PluginRepo:        MirrorAliyun,
	}
}

// Validate validates the checkpoint configuration
// Validate 验证检查点配置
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

// Validate validates the IMAP configuration
// Validate 验证 IMAP 配置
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
	// 仅配置 hdfs_site_path 时由 XML 提供 nameservice/NameNode 地址，无需强填单 NameNode 主机与端口。
	// When hdfs_site_path supplies cluster endpoints, single NameNode host/port are optional.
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

// Validate validates the JVM configuration
// Validate 验证 JVM 配置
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

// BoolPtr returns a pointer to a bool value (helper function)
// BoolPtr 返回布尔值的指针（辅助函数）
func BoolPtr(b bool) *bool {
	return &b
}

// Validate validates the installation parameters
// Validate 验证安装参数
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

	// Validate package transfer info / 验证安装包传输信息
	if p.PackageTransfer != nil {
		if err := p.PackageTransfer.Validate(); err != nil {
			return fmt.Errorf("package transfer validation failed: %w", err)
		}
	}

	// Validate JVM config if provided / 验证 JVM 配置（如果提供）
	if p.JVM != nil {
		if err := p.JVM.Validate(); err != nil {
			return fmt.Errorf("JVM config validation failed: %w", err)
		}
	}

	// Validate checkpoint config if provided / 验证检查点配置（如果提供）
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

// Validate validates the package transfer info
// Validate 验证安装包传输信息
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
		// No additional validation needed, package will be streamed
		// 无需额外验证，安装包将通过流传输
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

// GetDownloadURLWithMirror returns the download URL for the current params
// GetDownloadURLWithMirror 返回当前参数的下载 URL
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

// InstallResult contains the result of an installation
// InstallResult 包含安装结果
type InstallResult struct {
	// Success indicates whether the installation was successful
	// Success 表示安装是否成功
	Success bool `json:"success"`

	// Message is a human-readable message about the result
	// Message 是关于结果的人类可读消息
	Message string `json:"message"`

	// InstallDir is the actual installation directory
	// InstallDir 是实际安装目录
	InstallDir string `json:"install_dir"`

	// Version is the installed version
	// Version 是已安装的版本
	Version string `json:"version"`

	// ConfigPath is the path to the generated configuration file
	// ConfigPath 是生成的配置文件路径
	ConfigPath string `json:"config_path"`

	// FailedStep is the step where installation failed (if any)
	// FailedStep 是安装失败的步骤（如果有）
	FailedStep InstallStep `json:"failed_step,omitempty"`

	// Error is the error message if installation failed
	// Error 是安装失败时的错误消息
	Error string `json:"error,omitempty"`
}

// InstallerManager manages SeaTunnel installation
// InstallerManager 管理 SeaTunnel 安装
type InstallerManager struct {
	// httpClient is the HTTP client for downloading packages
	// httpClient 是用于下载安装包的 HTTP 客户端
	httpClient *http.Client

	// tempDir is the temporary directory for downloads
	// tempDir 是下载的临时目录
	tempDir string

	// localPackageDir is the Agent-side directory searched for fallback packages.
	// localPackageDir 是 Agent 侧兜底安装包的查找目录。
	localPackageDir string
}

// SetLocalPackageDir sets the Agent-side fallback package directory.
// SetLocalPackageDir 设置 Agent 侧兜底安装包目录。
func (m *InstallerManager) SetLocalPackageDir(dir string) {
	m.localPackageDir = dir
}

// resolveAgentLocalPackage locates a package on the Agent host without any network access.
// Order: params.AgentLocalPackagePath (file, or dir + file name), then localPackageDir + file name.
// resolveAgentLocalPackage 在不访问网络的前提下定位 Agent 主机上的安装包。
// 顺序：params.AgentLocalPackagePath（文件，或目录 + 文件名），然后 localPackageDir + 文件名。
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

// NewInstallerManager creates a new InstallerManager instance
// NewInstallerManager 创建一个新的 InstallerManager 实例
func NewInstallerManager() *InstallerManager {
	return &InstallerManager{
		httpClient: &http.Client{
			Timeout: 30 * time.Minute, // Long timeout for large downloads / 大文件下载的长超时
		},
		tempDir: os.TempDir(),
	}
}

// NewInstallerManagerWithClient creates a new InstallerManager with a custom HTTP client
// NewInstallerManagerWithClient 使用自定义 HTTP 客户端创建新的 InstallerManager
func NewInstallerManagerWithClient(client *http.Client) *InstallerManager {
	return &InstallerManager{
		httpClient: client,
		tempDir:    os.TempDir(),
	}
}

// InstallStepByStep performs installation step by step with frontend interaction support
// InstallStepByStep 逐步执行安装，支持前端交互
// This method allows the frontend to:
// 此方法允许前端：
// - Visualize each step's progress / 可视化每个步骤的进度
// - Retry failed steps / 重试失败的步骤
// - Skip optional steps / 跳过可选步骤
func (m *InstallerManager) InstallStepByStep(ctx context.Context, params *InstallParams, reporter ProgressReporter) (*InstallResult, error) {
	logger.InfoF(ctx, "[InstallStepByStep] Starting installation...")
	if reporter == nil {
		reporter = &NoOpProgressReporter{}
	}

	result := &InstallResult{
		InstallDir: params.InstallDir,
		Version:    params.Version,
	}

	// Validate parameters first (not a separate step, just validation)
	// 首先验证参数（不是单独的步骤，只是验证）
	if err := params.Validate(); err != nil {
		return &InstallResult{
			Success:    false,
			Message:    fmt.Sprintf("Invalid parameters: %v", err),
			FailedStep: InstallStepDownload,
			Error:      err.Error(),
		}, err
	}

	logger.InfoF(ctx, "[InstallStepByStep] JVM config: %+v", params.JVM)

	// Execute each step / 执行每个步骤
	// Note: Precheck should be done separately via Prechecker before calling this
	// 注意：预检应该在调用此方法之前通过 Prechecker 单独完成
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
		{InstallStepConfigureJVM, func() error { return m.executeStepConfigureJVM(params, reporter) }},
		{InstallStepInstallPlugins, func() error { return m.executeStepInstallPlugins(ctx, params, reporter) }},
		{InstallStepRegisterCluster, func() error { return m.executeStepRegisterCluster(params, reporter) }},
	}

	for _, s := range steps {
		select {
		case <-ctx.Done():
			result.Success = false
			result.FailedStep = s.step
			result.Error = ctx.Err().Error()
			return result, ctx.Err()
		default:
		}

		logger.InfoF(ctx, "[InstallStepByStep] Executing step: %s", s.step)
		reporter.ReportStepStart(s.step)
		if err := s.execute(); err != nil {
			logger.ErrorF(ctx, "[InstallStepByStep] Step %s failed: %v", s.step, err)
			reporter.ReportStepFailed(s.step, err)
			result.Success = false
			result.FailedStep = s.step
			result.Error = err.Error()
			result.Message = fmt.Sprintf("Step %s failed: %v", s.step, err)
			return result, err
		}
		logger.InfoF(ctx, "[InstallStepByStep] Step %s completed", s.step)
		reporter.ReportStepComplete(s.step)
	}

	// Complete / 完成
	reporter.ReportStepStart(InstallStepComplete)
	reporter.ReportStepComplete(InstallStepComplete)

	result.Success = true
	result.Message = "Installation completed successfully"
	result.ConfigPath = filepath.Join(params.InstallDir, "config", "seatunnel.yaml")
	return result, nil
}

// ExecuteStep executes a single installation step (for retry support)
// ExecuteStep 执行单个安装步骤（支持重试）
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
		err = m.executeStepConfigureJVM(params, reporter)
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

// GetInstallationSteps returns all installation steps with their info
// GetInstallationSteps 返回所有安装步骤及其信息
func GetInstallationSteps() []StepInfo {
	steps := make([]StepInfo, len(InstallationSteps))
	copy(steps, InstallationSteps)
	return steps
}

// executeStepDownload downloads or locates the installation package
// executeStepDownload receives or locates the installation package
// executeStepDownload 接收或定位安装包
// Package transfer modes:
// 安装包传输模式：
//   - control_plane: Receive package via gRPC stream from Control Plane (recommended)
//     control_plane: 通过 gRPC 流从 Control Plane 接收安装包（推荐）
//   - url: Download from URL (fallback)
//     url: 从 URL 下载（备用）
//   - local: Use local package file
//     local: 使用本地安装包文件
func (m *InstallerManager) executeStepDownload(ctx context.Context, params *InstallParams, reporter ProgressReporter) error {
	// If package path is already set, check if it exists
	// 如果安装包路径已设置，检查是否存在
	if params.PackagePath != "" {
		reporter.Report(InstallStepDownload, 0, "Checking local package...")
		if _, err := os.Stat(params.PackagePath); err == nil {
			reporter.Report(InstallStepDownload, 100, "Local package found")
			return nil
		}
	}

	// Handle package transfer based on source; without transfer info, fall back to an
	// Agent-local package (never download from the internet here).
	// 根据来源处理安装包传输；没有传输信息时回退到 Agent 本地安装包（此处绝不从互联网下载）。
	if params.PackageTransfer == nil {
		reporter.Report(InstallStepDownload, 0, "Looking for Agent-local package...")
		localPath, err := m.resolveAgentLocalPackage(params)
		if err != nil {
			return err
		}
		if localPath != params.PackagePath {
			// A different Agent-local file is not the CP-transferred one; skip its CP checksum.
			// 改用的 Agent 本地文件并非 CP 传输的文件，不再套用 CP 校验和。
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
		// Package will be received via gRPC stream, set the expected path
		// 安装包将通过 gRPC 流接收，设置预期路径
		params.PackagePath = filepath.Join(m.tempDir, transfer.FileName)
		params.ExpectedChecksum = transfer.Checksum
		// Note: Actual transfer is handled by gRPC client, this step just prepares
		// 注意：实际传输由 gRPC 客户端处理，此步骤只是准备
		// The gRPC client should call ReceivePackage method
		// gRPC 客户端应调用 ReceivePackage 方法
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

// ReceivePackage receives a package from Control Plane via gRPC stream
// ReceivePackage 通过 gRPC 流从 Control Plane 接收安装包
// This method should be called by the gRPC client when receiving package data
// 此方法应由 gRPC 客户端在接收安装包数据时调用
func (m *InstallerManager) ReceivePackage(ctx context.Context, transfer *PackageTransferInfo, dataReader io.Reader, reporter ProgressReporter) (string, error) {
	if transfer == nil {
		return "", errors.New("transfer info is required")
	}

	reporter.Report(InstallStepDownload, 0, "Receiving package from Control Plane...")

	// Create temp file for the package
	// 为安装包创建临时文件
	packagePath := filepath.Join(m.tempDir, transfer.FileName)
	file, err := os.Create(packagePath)
	if err != nil {
		return "", fmt.Errorf("failed to create package file: %w", err)
	}
	defer file.Close()

	// Copy data with progress reporting
	// 带进度报告的数据复制
	var received int64
	buf := make([]byte, 32*1024) // 32KB buffer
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

			// Report progress
			// 报告进度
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

// executeStepVerify verifies the package checksum
// executeStepVerify 验证安装包校验和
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

// executeStepExtract extracts the installation package
// executeStepExtract 解压安装包
func (m *InstallerManager) executeStepExtract(ctx context.Context, params *InstallParams, reporter ProgressReporter) error {
	reporter.Report(InstallStepExtract, 0, "Extracting package...")
	checksum, err := CalculateChecksum(params.PackagePath)
	if err != nil {
		return fmt.Errorf("%w: failed to calculate package checksum: %v", ErrExtractionFailed, err)
	}
	if checksum != "" && readManagedInstallMarkerChecksum(params.InstallDir) == checksum {
		reporter.Report(InstallStepExtract, 100, "Package already extracted")
		return nil
	}
	if err := m.extractPackageWithChecksum(ctx, params.PackagePath, params.InstallDir, reporter, checksum); err != nil {
		return err
	}
	reporter.Report(InstallStepExtract, 100, "Extraction completed")
	return nil
}

// executeStepConfigureCluster configures cluster settings
// executeStepConfigureCluster 配置集群设置
func (m *InstallerManager) executeStepConfigureCluster(params *InstallParams, reporter ProgressReporter) error {
	reporter.Report(InstallStepConfigureCluster, 0, "Configuring cluster...")
	if _, err := m.ConfigureCluster(params); err != nil {
		return err
	}
	reporter.Report(InstallStepConfigureCluster, 100, "Cluster configured")
	return nil
}

// executeStepConfigureCheckpoint configures checkpoint storage
// executeStepConfigureCheckpoint 配置检查点存储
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

// executeStepConfigureIMAP configures IMAP persistence storage
// executeStepConfigureIMAP 配置 IMAP 持久化存储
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

// executeStepConfigureJVM configures JVM settings
// executeStepConfigureJVM 配置 JVM 设置
func (m *InstallerManager) executeStepConfigureJVM(params *InstallParams, reporter ProgressReporter) error {
	ctx := context.Background()
	if params.JVM == nil {
		logger.InfoF(ctx, "[JVM] JVM config is nil, skipping configuration")
		reporter.Report(InstallStepConfigureJVM, 100, "JVM configuration skipped (using defaults)")
		return nil
	}

	logger.InfoF(ctx, "[JVM] Configuring JVM with: hybrid=%d, master=%d, worker=%d, mode=%s",
		params.JVM.HybridHeapSize, params.JVM.MasterHeapSize, params.JVM.WorkerHeapSize, params.DeploymentMode)
	reporter.Report(InstallStepConfigureJVM, 0, "Configuring JVM...")
	if err := m.configureJVM(params); err != nil {
		logger.ErrorF(ctx, "[JVM] Configuration failed: %v", err)
		return err
	}
	logger.InfoF(ctx, "[JVM] Configuration completed successfully")
	reporter.Report(InstallStepConfigureJVM, 100, "JVM configured")
	return nil
}

// executeStepInstallPlugins verifies that selected plugins are installed
// executeStepInstallPlugins 验证选中的插件是否已安装
func (m *InstallerManager) executeStepInstallPlugins(ctx context.Context, params *InstallParams, reporter ProgressReporter) error {
	if params.Connector == nil || !params.Connector.InstallConnectors {
		reporter.Report(InstallStepInstallPlugins, 100, "Plugin installation skipped")
		return nil
	}

	reporter.Report(InstallStepInstallPlugins, 0, "Verifying installed plugins...")

	// Get connectors directory / 获取连接器目录
	connectorsDir := filepath.Join(params.InstallDir, "connectors")

	// Check if connectors directory exists / 检查连接器目录是否存在
	if _, err := os.Stat(connectorsDir); os.IsNotExist(err) {
		// No connectors directory, but that's OK if no plugins were selected
		// 没有连接器目录，但如果没有选择插件则没问题
		if len(params.Connector.Connectors) == 0 {
			reporter.Report(InstallStepInstallPlugins, 100, "No plugins to verify")
			return nil
		}
		reporter.Report(InstallStepInstallPlugins, 100, "Connectors directory not found, plugins may not be installed")
		return nil
	}

	// List installed plugins / 列出已安装的插件
	entries, err := os.ReadDir(connectorsDir)
	if err != nil {
		reporter.Report(InstallStepInstallPlugins, 100, fmt.Sprintf("Warning: failed to read connectors directory: %v", err))
		return nil
	}

	// Build a set of installed connector files / 构建已安装连接器文件的集合
	installedFiles := make(map[string]bool)
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".jar") {
			installedFiles[entry.Name()] = true
		}
	}

	// Verify selected plugins are installed / 验证选中的插件是否已安装
	selectedPlugins := params.Connector.Connectors
	if len(selectedPlugins) == 0 {
		reporter.Report(InstallStepInstallPlugins, 100, fmt.Sprintf("Found %d connector files", len(installedFiles)))
		return nil
	}

	// Check each selected plugin / 检查每个选中的插件
	var installedCount int
	var missingPlugins []string

	for i, pluginName := range selectedPlugins {
		progress := (i + 1) * 100 / len(selectedPlugins)
		reporter.Report(InstallStepInstallPlugins, progress, fmt.Sprintf("Checking plugin %s...", pluginName))

		// Check if plugin file exists (try multiple naming patterns)
		// 检查插件文件是否存在（尝试多种命名模式）
		found := false
		for fileName := range installedFiles {
			// Match by plugin name in filename / 通过文件名中的插件名称匹配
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

	// Report result / 报告结果
	if len(missingPlugins) > 0 {
		reporter.Report(InstallStepInstallPlugins, 100, fmt.Sprintf("Plugins verified: %d/%d installed, missing: %v", installedCount, len(selectedPlugins), missingPlugins))
	} else {
		reporter.Report(InstallStepInstallPlugins, 100, fmt.Sprintf("All %d plugins verified", installedCount))
	}

	return nil
}

// executeStepRegisterCluster registers the node to the cluster
// executeStepRegisterCluster 将节点注册到集群
// Note: Agent manages SeaTunnel process lifecycle, Control Plane will send START command after installation
// 注意：Agent 管理 SeaTunnel 进程生命周期，Control Plane 会在安装后发送 START 命令
func (m *InstallerManager) executeStepRegisterCluster(params *InstallParams, reporter ProgressReporter) error {
	if params.ClusterID == "" {
		reporter.Report(InstallStepRegisterCluster, 100, "Cluster registration skipped (no cluster ID provided)")
		return nil
	}

	reporter.Report(InstallStepRegisterCluster, 0, "Preparing for cluster registration...")

	// Verify installation directory exists / 验证安装目录存在
	if _, err := os.Stat(params.InstallDir); os.IsNotExist(err) {
		return fmt.Errorf("installation directory not found: %s", params.InstallDir)
	}

	// Verify start script exists / 验证启动脚本存在
	startScript := filepath.Join(params.InstallDir, "bin", "seatunnel-cluster.sh")
	if _, err := os.Stat(startScript); os.IsNotExist(err) {
		reporter.Report(InstallStepRegisterCluster, 50, "Warning: start script not found, cluster may not start properly")
	}

	reporter.Report(InstallStepRegisterCluster, 80, "Installation verified, ready for cluster startup")

	// Note: Actual cluster startup is handled by Control Plane sending START command
	// 注意：实际的集群启动由 Control Plane 发送 START 命令处理
	reporter.Report(InstallStepRegisterCluster, 100, "Cluster registration completed, waiting for startup command")
	return nil
}

// configureCheckpointStorage configures checkpoint storage in seatunnel.yaml using yaml.Node
// configureCheckpointStorage 使用 yaml.Node 在 seatunnel.yaml 中配置检查点存储
// This preserves comments and original order in the YAML file
// 这会保留 YAML 文件中的注释和原始顺序
// SeaTunnel checkpoint storage format (from official docs):
// seatunnel:
//
//	engine:
//	  checkpoint:
//	    storage:
//	      type: hdfs  # Always "hdfs" for all storage types (hdfs/s3/oss/local)
//	      plugin-config:
//	        storage.type: s3  # Actual storage type
//	        namespace: /path  # Storage path
//	        ...other configs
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

	// Backup original file / 备份原始文件
	if err := backupFile(seatunnelYaml); err != nil {
		return fmt.Errorf("%w: %v", ErrConfigGenerationFailed, err)
	}

	// Read file content / 读取文件内容
	content, err := os.ReadFile(seatunnelYaml)
	if err != nil {
		return fmt.Errorf("%w: failed to read seatunnel.yaml: %v", ErrConfigGenerationFailed, err)
	}

	// Parse YAML using yaml.Node to preserve comments and order
	// 使用 yaml.Node 解析 YAML 以保留注释和顺序
	var root yaml.Node
	if err := yaml.Unmarshal(content, &root); err != nil {
		return fmt.Errorf("%w: failed to parse seatunnel.yaml: %v", ErrConfigGenerationFailed, err)
	}

	pluginConfig, err := buildCheckpointPluginConfig(params.Checkpoint)
	if err != nil {
		return fmt.Errorf("%w: failed to build checkpoint plugin config: %v", ErrConfigGenerationFailed, err)
	}

	// Update plugin-config in YAML tree using yaml.Node / 使用 yaml.Node 更新 YAML 树中的 plugin-config
	if err := setYAMLMapValue(&root, []string{"seatunnel", "engine", "checkpoint", "storage", "plugin-config"}, pluginConfig); err != nil {
		return fmt.Errorf("%w: failed to set plugin-config: %v", ErrConfigGenerationFailed, err)
	}

	// Write modified content / 写入修改后的内容
	output, err := yaml.Marshal(&root)
	if err != nil {
		return fmt.Errorf("%w: failed to marshal seatunnel.yaml: %v", ErrConfigGenerationFailed, err)
	}

	if err := os.WriteFile(seatunnelYaml, output, 0644); err != nil {
		return fmt.Errorf("%w: failed to write seatunnel.yaml: %v", ErrConfigGenerationFailed, err)
	}

	return nil
}

// configureIMAPStorage configures Hazelcast IMap persistence in hazelcast config files.
// configureIMAPStorage 在 hazelcast 配置文件中配置 Hazelcast IMap 持久化。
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
			// 仅对 SeaTunnel 2.3.13 启用临时规避（Apache SeaTunnel #10570）：排除 engine_checkpoint_monitor 的 EAGER MapStore，避免阻塞 Jetty REST v2 启动；其余版本清理该覆盖项。
			// Apply temporary workaround only on SeaTunnel 2.3.13 (Apache SeaTunnel #10570): exclude engine_checkpoint_monitor from EAGER MapStore so Jetty REST v2 starts; remove override on other versions.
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

	// Normalize previously malformed files by moving hazelcast keys back to the hazelcast root.
	// 规范化此前错误生成的文件，把误写到 map 下的 hazelcast 级字段挪回 hazelcast 根。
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
			// 通过 hdfs_site_path 提供 HA 拓扑时，保留原始 fs.defaultFS（如 hdfs://<nameservice>）。
			// Preserve raw fs.defaultFS (e.g. hdfs://<nameservice>) when HA topology is supplied via hdfs_site_path.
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
		if cfg.StorageBucket != "" {
			properties["s3.bucket"] = cfg.StorageBucket
			properties["fs.defaultFS"] = cfg.StorageBucket
		}
		if cfg.StorageEndpoint != "" {
			properties["fs.s3a.endpoint"] = cfg.StorageEndpoint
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

// configureJVM configures JVM options
// configureJVM 配置 JVM 选项
func (m *InstallerManager) configureJVM(params *InstallParams) error {
	ctx := context.Background()
	if params.JVM == nil {
		logger.InfoF(ctx, "[configureJVM] JVM config is nil, skipping")
		return nil
	}

	configDir := filepath.Join(params.InstallDir, "config")
	logger.InfoF(ctx, "[configureJVM] Config dir: %s, DeploymentMode: %s", configDir, params.DeploymentMode)

	// Configure based on deployment mode / 根据部署模式配置
	if params.DeploymentMode == DeploymentModeHybrid {
		// Hybrid mode: configure jvm_options / 混合模式：配置 jvm_options
		jvmOptionsPath := filepath.Join(configDir, "jvm_options")
		heapMB := NormalizeHeapSizeMB(params.JVM.HybridHeapSize)
		logger.InfoF(ctx, "[configureJVM] Hybrid mode: modifying %s with heap=%dMB", jvmOptionsPath, heapMB)
		if err := m.modifyJVMOptions(jvmOptionsPath, heapMB); err != nil {
			logger.ErrorF(ctx, "[configureJVM] Error modifying %s: %v", jvmOptionsPath, err)
			return err
		}
		logger.InfoF(ctx, "[configureJVM] Successfully modified %s", jvmOptionsPath)
	} else {
		// Separated mode: configure jvm_master_options and jvm_worker_options
		// 分离模式：配置 jvm_master_options 和 jvm_worker_options
		masterOptionsPath := filepath.Join(configDir, "jvm_master_options")
		masterMB := NormalizeHeapSizeMB(params.JVM.MasterHeapSize)
		logger.InfoF(ctx, "[configureJVM] Separated mode: modifying %s with heap=%dMB", masterOptionsPath, masterMB)
		if err := m.modifyJVMOptions(masterOptionsPath, masterMB); err != nil {
			logger.ErrorF(ctx, "[configureJVM] Error modifying %s: %v", masterOptionsPath, err)
			return err
		}

		workerOptionsPath := filepath.Join(configDir, "jvm_worker_options")
		workerMB := NormalizeHeapSizeMB(params.JVM.WorkerHeapSize)
		logger.InfoF(ctx, "[configureJVM] Separated mode: modifying %s with heap=%dMB", workerOptionsPath, workerMB)
		if err := m.modifyJVMOptions(workerOptionsPath, workerMB); err != nil {
			logger.ErrorF(ctx, "[configureJVM] Error modifying %s: %v", workerOptionsPath, err)
			return err
		}
	}

	return nil
}

// modifyJVMOptions modifies JVM options file to set heap size
// modifyJVMOptions 修改 JVM 选项文件以设置堆大小
// JVM options files are NOT YAML - they are plain text with JVM flags
// JVM 选项文件不是 YAML - 它们是带有 JVM 标志的纯文本
//
// SeaTunnel < 2.3.9 format (no comment):
//
//	# JVM Heap
//	-Xms2g
//	-Xmx2g
//
// SeaTunnel >= 2.3.9 format (commented):
//
//	## JVM Heap
//	# -Xms2g
//	# -Xmx2g
//
// This function handles both formats - uncomments if needed and sets the correct heap size
// 此函数处理两种格式 - 如果需要则取消注释并设置正确的堆大小
func (m *InstallerManager) modifyJVMOptions(filePath string, heapSizeMB int) error {
	ctx := context.Background()
	logger.InfoF(ctx, "[modifyJVMOptions] Starting: file=%s, heapSize=%dMB", filePath, heapSizeMB)

	// Backup original file / 备份原始文件
	if err := backupFile(filePath); err != nil {
		logger.ErrorF(ctx, "[modifyJVMOptions] Backup failed: %v", err)
		return fmt.Errorf("%w: %v", ErrConfigGenerationFailed, err)
	}

	// Read file content / 读取文件内容
	content, err := os.ReadFile(filePath)
	if err != nil {
		logger.ErrorF(ctx, "[modifyJVMOptions] Read failed: %v", err)
		return fmt.Errorf("%w: failed to read %s: %v", ErrConfigGenerationFailed, filePath, err)
	}

	logger.InfoF(ctx, "[modifyJVMOptions] File content length: %d bytes", len(content))
	lines := strings.Split(string(content), "\n")
	var result []string
	xmsModified := false
	xmxModified := false

	// 匹配注释或未注释的 -Xms/-Xmx（g 或 m），统一改写为 MB。
	// Match commented or plain -Xms/-Xmx (g or m) and rewrite them all as MB.
	// Matches: "# -Xms2g", "-Xms512m", "# -Xmx4g", etc.
	xmsPattern := regexp.MustCompile(`^#?\s*-Xms\d+[gGmM]\s*$`)
	xmxPattern := regexp.MustCompile(`^#?\s*-Xmx\d+[gGmM]\s*$`)
	xmsLine := FormatHeapXms(heapSizeMB)
	xmxLine := FormatHeapXmx(heapSizeMB)

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)

		if xmsPattern.MatchString(trimmed) {
			logger.InfoF(ctx, "[modifyJVMOptions] Found Xms line: '%s' -> '%s'", trimmed, xmsLine)
			result = append(result, xmsLine)
			xmsModified = true
		} else if xmxPattern.MatchString(trimmed) {
			logger.InfoF(ctx, "[modifyJVMOptions] Found Xmx line: '%s' -> '%s'", trimmed, xmxLine)
			result = append(result, xmxLine)
			xmxModified = true
		} else {
			// Keep other lines unchanged / 保持其他行不变
			result = append(result, line)
		}
	}

	logger.InfoF(ctx, "[modifyJVMOptions] Modifications: Xms=%v, Xmx=%v", xmsModified, xmxModified)
	contentStr := strings.Join(result, "\n")

	// Write modified content / 写入修改后的内容
	if err := os.WriteFile(filePath, []byte(contentStr), 0644); err != nil {
		logger.ErrorF(ctx, "[modifyJVMOptions] Write failed: %v", err)
		return fmt.Errorf("%w: failed to write %s: %v", ErrConfigGenerationFailed, filePath, err)
	}

	logger.InfoF(ctx, "[modifyJVMOptions] Successfully wrote %d bytes to %s", len(contentStr), filePath)
	return nil
}

// downloadPackage downloads the installation package from the given URL
// downloadPackage 从给定 URL 下载安装包
func (m *InstallerManager) downloadPackage(ctx context.Context, url string, reporter ProgressReporter) (string, error) {
	// Create request with context / 创建带上下文的请求
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", fmt.Errorf("failed to create request: %w", err)
	}

	// Execute request / 执行请求
	resp, err := m.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrDownloadFailed, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%w: HTTP status %d", ErrDownloadFailed, resp.StatusCode)
	}

	// Create temp file / 创建临时文件
	tempFile, err := os.CreateTemp(m.tempDir, "seatunnel-*.tar.gz")
	if err != nil {
		return "", fmt.Errorf("failed to create temp file: %w", err)
	}
	defer tempFile.Close()

	// Download with progress reporting / 带进度上报的下载
	totalSize := resp.ContentLength
	var downloaded int64

	buf := make([]byte, 32*1024) // 32KB buffer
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

			// Report progress / 上报进度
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

// VerifyChecksum verifies the SHA256 checksum of a file
// VerifyChecksum 验证文件的 SHA256 校验和
func (m *InstallerManager) VerifyChecksum(filePath, expectedChecksum string) error {
	actualChecksum, err := CalculateChecksum(filePath)
	if err != nil {
		return fmt.Errorf("failed to calculate checksum: %w", err)
	}

	// Normalize checksums for comparison (lowercase)
	// 规范化校验和以进行比较（小写）
	expectedChecksum = strings.ToLower(strings.TrimSpace(expectedChecksum))
	actualChecksum = strings.ToLower(actualChecksum)

	if actualChecksum != expectedChecksum {
		return fmt.Errorf("%w: expected %s, got %s", ErrChecksumMismatch, expectedChecksum, actualChecksum)
	}

	return nil
}

// CalculateChecksum calculates the SHA256 checksum of a file
// CalculateChecksum 计算文件的 SHA256 校验和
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

// extractPackage extracts a tar.gz package to the specified directory
// extractPackage 将 tar.gz 安装包解压到指定目录
func (m *InstallerManager) extractPackage(ctx context.Context, packagePath, destDir string, reporter ProgressReporter) error {
	return m.extractPackageWithChecksum(ctx, packagePath, destDir, reporter, "")
}

func (m *InstallerManager) extractPackageWithChecksum(ctx context.Context, packagePath, destDir string, reporter ProgressReporter, checksum string) error {
	// Open the package file / 打开安装包文件
	file, err := os.Open(packagePath)
	if err != nil {
		return fmt.Errorf("%w: failed to open package: %v", ErrExtractionFailed, err)
	}
	defer file.Close()

	// Create gzip reader / 创建 gzip 读取器
	gzReader, err := gzip.NewReader(file)
	if err != nil {
		return fmt.Errorf("%w: failed to create gzip reader: %v", ErrExtractionFailed, err)
	}
	defer gzReader.Close()

	// Create tar reader / 创建 tar 读取器
	tarReader := tar.NewReader(gzReader)

	// Create destination directory / 创建目标目录
	if err := os.MkdirAll(destDir, 0755); err != nil {
		return fmt.Errorf("%w: failed to create destination directory: %v", ErrExtractionFailed, err)
	}

	// Extract files / 解压文件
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

		// Construct target path / 构建目标路径
		// Strip the first directory component if it exists (e.g., apache-seatunnel-2.3.4/)
		// 如果存在，去除第一个目录组件（例如 apache-seatunnel-2.3.4/）
		targetPath := filepath.Join(destDir, stripFirstComponent(header.Name))

		// Security check: prevent path traversal / 安全检查：防止路径遍历
		if !strings.HasPrefix(filepath.Clean(targetPath), filepath.Clean(destDir)) {
			return fmt.Errorf("%w: invalid file path in archive: %s", ErrExtractionFailed, header.Name)
		}

		switch header.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(targetPath, os.FileMode(header.Mode)); err != nil {
				return fmt.Errorf("%w: failed to create directory: %v", ErrExtractionFailed, err)
			}
		case tar.TypeReg:
			// Create parent directory / 创建父目录
			if err := os.MkdirAll(filepath.Dir(targetPath), 0755); err != nil {
				return fmt.Errorf("%w: failed to create parent directory: %v", ErrExtractionFailed, err)
			}

			// Create file / 创建文件
			outFile, err := os.OpenFile(targetPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, os.FileMode(header.Mode))
			if err != nil {
				return fmt.Errorf("%w: failed to create file: %v", ErrExtractionFailed, err)
			}

			// Copy content / 复制内容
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
			// Create symlink / 创建符号链接
			if err := os.Symlink(header.Linkname, targetPath); err != nil {
				// Ignore symlink errors on Windows / 在 Windows 上忽略符号链接错误
				if !os.IsExist(err) {
					// Log but don't fail / 记录但不失败
				}
			}
		}
	}

	if checksum == "" {
		var err error
		checksum, err = CalculateChecksum(packagePath)
		if err != nil {
			return fmt.Errorf("%w: failed to calculate package checksum: %v", ErrExtractionFailed, err)
		}
	}
	if err := writeManagedInstallMarkerWithChecksum(destDir, checksum); err != nil {
		return fmt.Errorf("%w: failed to write install marker: %v", ErrExtractionFailed, err)
	}

	return nil
}

// stripFirstComponent removes the first path component from a path
// stripFirstComponent 从路径中移除第一个路径组件
func stripFirstComponent(path string) string {
	// Normalize path separators / 规范化路径分隔符
	path = filepath.ToSlash(path)
	parts := strings.SplitN(path, "/", 2)
	if len(parts) > 1 {
		return parts[1]
	}
	return path
}

// ConfigureCluster modifies existing SeaTunnel configuration files
// ConfigureCluster 修改现有的 SeaTunnel 配置文件
// This follows the backup-then-modify pattern instead of generating new files
// 采用备份后修改的模式，而不是生成新文件
func (m *InstallerManager) ConfigureCluster(params *InstallParams) (string, error) {
	configDir := filepath.Join(params.InstallDir, "config")

	// Check if config directory exists / 检查配置目录是否存在
	if _, err := os.Stat(configDir); os.IsNotExist(err) {
		return "", fmt.Errorf("%w: config directory not found at %s", ErrConfigGenerationFailed, configDir)
	}

	// Modify hazelcast configuration based on deployment mode
	// 根据部署模式修改 hazelcast 配置
	if params.DeploymentMode == DeploymentModeHybrid {
		// Hybrid mode: modify hazelcast.yaml
		// 混合模式：修改 hazelcast.yaml
		hazelcastPath := filepath.Join(configDir, "hazelcast.yaml")
		if err := m.modifyHazelcastConfig(hazelcastPath, params); err != nil {
			return "", err
		}
	} else {
		// Separated mode: modify hazelcast-master.yaml and hazelcast-worker.yaml
		// 分离模式：修改 hazelcast-master.yaml 和 hazelcast-worker.yaml
		masterPath := filepath.Join(configDir, "hazelcast-master.yaml")
		if err := m.modifyHazelcastConfig(masterPath, params); err != nil {
			return "", err
		}
		workerPath := filepath.Join(configDir, "hazelcast-worker.yaml")
		if err := m.modifyHazelcastConfig(workerPath, params); err != nil {
			return "", err
		}
	}

	// Modify hazelcast-client.yaml
	// 修改 hazelcast-client.yaml
	clientPath := filepath.Join(configDir, "hazelcast-client.yaml")
	if err := m.modifyHazelcastClientConfig(clientPath, params); err != nil {
		return "", err
	}

	// Modify seatunnel.yaml for HTTP port and other settings
	// 修改 seatunnel.yaml 的 HTTP 端口和其他设置
	seatunnelPath := filepath.Join(configDir, "seatunnel.yaml")
	if err := m.modifySeaTunnelConfig(seatunnelPath, params); err != nil {
		return "", err
	}

	// Modify log4j2.properties for mixed/per-job job log output
	// 修改 log4j2.properties 以支持混合模式或单 Job 独立日志输出
	log4j2Path := filepath.Join(configDir, "log4j2.properties")
	if err := m.modifyLog4j2Config(log4j2Path, params); err != nil {
		return "", err
	}

	return seatunnelPath, nil
}

// backupFile creates a backup of a file with .bak extension
// backupFile 创建文件的 .bak 备份
func backupFile(filePath string) error {
	if _, err := os.Stat(filePath); os.IsNotExist(err) {
		return nil // File doesn't exist, no need to backup / 文件不存在，无需备份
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

// modifyHazelcastConfig modifies hazelcast.yaml or hazelcast-master/worker.yaml
// modifyHazelcastConfig 修改 hazelcast.yaml 或 hazelcast-master/worker.yaml
func (m *InstallerManager) modifyHazelcastConfig(filePath string, params *InstallParams) error {
	// Backup original file / 备份原始文件
	if err := backupFile(filePath); err != nil {
		return fmt.Errorf("%w: %v", ErrConfigGenerationFailed, err)
	}

	// Read file content / 读取文件内容
	content, err := os.ReadFile(filePath)
	if err != nil {
		return fmt.Errorf("%w: failed to read %s: %v", ErrConfigGenerationFailed, filePath, err)
	}

	// Parse YAML / 解析 YAML
	var root yaml.Node
	if err := yaml.Unmarshal(content, &root); err != nil {
		return fmt.Errorf("%w: failed to parse %s: %v", ErrConfigGenerationFailed, filePath, err)
	}

	// Determine port and member list based on file type and deployment mode
	// 根据文件类型和部署模式确定端口和成员列表
	memberList, port := hazelcastMemberListAndPort(params, filepath.Base(filePath))

	// Modify YAML using yaml.v3 / 使用 yaml.v3 修改 YAML
	if err := setYAMLValue(&root, []string{"hazelcast", "network", "join", "tcp-ip", "member-list"}, memberList); err != nil {
		return fmt.Errorf("%w: failed to set member-list: %v", ErrConfigGenerationFailed, err)
	}
	if err := setYAMLValue(&root, []string{"hazelcast", "network", "port", "port"}, port); err != nil {
		return fmt.Errorf("%w: failed to set port: %v", ErrConfigGenerationFailed, err)
	}

	// 若指定了集群标识则设置 cluster-name / Set Hazelcast cluster-name if provided
	if strings.TrimSpace(params.ClusterName) != "" {
		if err := setYAMLValue(&root, []string{"hazelcast", "cluster-name"}, strings.TrimSpace(params.ClusterName)); err != nil {
			return fmt.Errorf("%w: failed to set cluster-name: %v", ErrConfigGenerationFailed, err)
		}
	}

	// Enable Hazelcast REST API with basic endpoints (best-effort). / 启用 Hazelcast REST API 以及基础端点（最佳努力）
	// If the path does not exist, it will be created. / 如果路径不存在，则创建
	_ = setYAMLValueCreate(&root, []string{"hazelcast", "network", "rest-api", "enabled"}, true)
	_ = setYAMLValueCreate(&root, []string{"hazelcast", "network", "rest-api", "endpoint-groups", "CLUSTER_WRITE", "enabled"}, true)
	_ = setYAMLValueCreate(&root, []string{"hazelcast", "network", "rest-api", "endpoint-groups", "DATA", "enabled"}, true)

	// Write modified content / 写入修改后的内容
	output, err := yaml.Marshal(&root)
	if err != nil {
		return fmt.Errorf("%w: failed to marshal YAML: %v", ErrConfigGenerationFailed, err)
	}

	if err := os.WriteFile(filePath, output, 0644); err != nil {
		return fmt.Errorf("%w: failed to write %s: %v", ErrConfigGenerationFailed, filePath, err)
	}

	return nil
}

// hazelcastMemberListAndPort 按部署模式与文件类型计算 member-list 与本文件监听端口；成员规则来自共享包
// clustermembers，与控制面一致。没有任何地址时回退为 127.0.0.1:<端口>（保留历史行为）。
// hazelcastMemberListAndPort computes the member-list and this file's listen port from the deployment mode
// and file type; the member rule comes from the shared clustermembers package so it matches the Control
// Plane. Without any address it falls back to 127.0.0.1:<port> (historical behavior).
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
		// 混合模式：所有节点使用同一端口（ClusterPort），忽略 worker 地址。
		// Hybrid mode: every node uses the same port (ClusterPort); worker addresses are ignored.
		memberList = clustermembers.InstallerMemberList(clustermembers.ModeHybrid, params.MasterAddresses, nil, masterPort, 0)
	} else {
		// 分离模式：成员列表包含 master（masterPort）与 worker（workerPort）；本文件端口按文件类型选择。
		// Separated mode: the list holds masters (masterPort) and workers (workerPort); this file's port
		// depends on the file type.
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

// hazelcastClientMembers 计算 hazelcast-client.yaml 的 cluster-members：所有 master 地址使用 ClusterPort，
// 无地址时回退为 127.0.0.1:<端口>（保留历史行为）。
// hazelcastClientMembers computes hazelcast-client.yaml cluster-members: every master address uses
// ClusterPort, falling back to 127.0.0.1:<port> when empty (historical behavior).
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

// modifyHazelcastClientConfig modifies hazelcast-client.yaml
// modifyHazelcastClientConfig 修改 hazelcast-client.yaml
func (m *InstallerManager) modifyHazelcastClientConfig(filePath string, params *InstallParams) error {
	// Backup original file / 备份原始文件
	if err := backupFile(filePath); err != nil {
		return fmt.Errorf("%w: %v", ErrConfigGenerationFailed, err)
	}

	// Read file content / 读取文件内容
	content, err := os.ReadFile(filePath)
	if err != nil {
		return fmt.Errorf("%w: failed to read %s: %v", ErrConfigGenerationFailed, filePath, err)
	}

	// Parse YAML / 解析 YAML
	var root yaml.Node
	if err := yaml.Unmarshal(content, &root); err != nil {
		return fmt.Errorf("%w: failed to parse %s: %v", ErrConfigGenerationFailed, filePath, err)
	}

	// Build cluster members list / 构建集群成员列表
	memberList := hazelcastClientMembers(params)

	// Modify YAML using yaml.v3 / 使用 yaml.v3 修改 YAML
	if err := setYAMLValue(&root, []string{"hazelcast-client", "network", "cluster-members"}, memberList); err != nil {
		return fmt.Errorf("%w: failed to set cluster-members: %v", ErrConfigGenerationFailed, err)
	}

	// 若指定了集群标识则设置客户端 cluster-name / Set Hazelcast client cluster-name if provided
	if strings.TrimSpace(params.ClusterName) != "" {
		if err := setYAMLValue(&root, []string{"hazelcast-client", "cluster-name"}, strings.TrimSpace(params.ClusterName)); err != nil {
			return fmt.Errorf("%w: failed to set client cluster-name: %v", ErrConfigGenerationFailed, err)
		}
	}

	// Write modified content / 写入修改后的内容
	output, err := yaml.Marshal(&root)
	if err != nil {
		return fmt.Errorf("%w: failed to marshal YAML: %v", ErrConfigGenerationFailed, err)
	}

	if err := os.WriteFile(filePath, output, 0644); err != nil {
		return fmt.Errorf("%w: failed to write %s: %v", ErrConfigGenerationFailed, filePath, err)
	}

	return nil
}

// modifySeaTunnelConfig modifies seatunnel.yaml
// modifySeaTunnelConfig 修改 seatunnel.yaml
func (m *InstallerManager) modifySeaTunnelConfig(filePath string, params *InstallParams) error {
	// Backup original file / 备份原始文件
	if err := backupFile(filePath); err != nil {
		return fmt.Errorf("%w: %v", ErrConfigGenerationFailed, err)
	}

	// Read file content / 读取文件内容
	content, err := os.ReadFile(filePath)
	if err != nil {
		return fmt.Errorf("%w: failed to read %s: %v", ErrConfigGenerationFailed, filePath, err)
	}

	// Parse YAML / 解析 YAML
	var root yaml.Node
	if err := yaml.Unmarshal(content, &root); err != nil {
		return fmt.Errorf("%w: failed to parse %s: %v", ErrConfigGenerationFailed, filePath, err)
	}

	capabilities := seatunnelmeta.CapabilitiesForVersion(params.Version)

	// Configure HTTP settings (SeaTunnel 2.3.9+)
	// 配置 HTTP 设置（SeaTunnel 2.3.9+）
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
			// SeaTunnel 配置键是 slot-allocate-strategy；旧版误写的 slot-allocation-strategy 引擎不认。
			// SeaTunnel's config key is slot-allocate-strategy; the misspelled slot-allocation-strategy is ignored.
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

	// Ensure telemetry metric and log settings are enabled by default (best-effort).
	// If the path does not exist, it will be created.
	_ = setYAMLValueCreate(&root, []string{"seatunnel", "engine", "telemetry", "metric", "enabled"}, true)
	if capabilities.SupportsScheduledDeletionEnable {
		scheduledDeletionEnable := capabilities.DefaultScheduledDeletionEnable
		if params.ScheduledDeletionEnable != nil {
			scheduledDeletionEnable = *params.ScheduledDeletionEnable
		}
		_ = setYAMLValueCreate(&root, []string{"seatunnel", "engine", "telemetry", "logs", "scheduled-deletion-enable"}, scheduledDeletionEnable)
	}

	// Write modified content / 写入修改后的内容
	output, err := yaml.Marshal(&root)
	if err != nil {
		return fmt.Errorf("%w: failed to marshal YAML: %v", ErrConfigGenerationFailed, err)
	}

	if err := os.WriteFile(filePath, output, 0644); err != nil {
		return fmt.Errorf("%w: failed to write %s: %v", ErrConfigGenerationFailed, filePath, err)
	}

	return nil
}

// modifyLog4j2Config modifies config/log4j2.properties to switch mixed/per-job log output.
// modifyLog4j2Config 修改 config/log4j2.properties 以切换混合日志或单 Job 日志输出。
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

// setYAMLValue sets a value at the specified path in a YAML node tree
// setYAMLValue 在 YAML 节点树中的指定路径设置值
func setYAMLValue(root *yaml.Node, path []string, value interface{}) error {
	if root == nil || len(path) == 0 {
		return fmt.Errorf("invalid arguments")
	}

	// Handle document node / 处理文档节点
	node := root
	if node.Kind == yaml.DocumentNode && len(node.Content) > 0 {
		node = node.Content[0]
	}

	// Navigate to the parent of the target key / 导航到目标键的父节点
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

	// Set the value at the final key / 在最终键处设置值
	targetKey := path[len(path)-1]
	if node.Kind == yaml.MappingNode {
		for j := 0; j < len(node.Content); j += 2 {
			if node.Content[j].Value == targetKey {
				// Found the key, update its value / 找到键，更新其值
				return setNodeValue(node.Content[j+1], value)
			}
		}
	}

	return fmt.Errorf("key not found: %s", targetKey)
}

// setNodeValue sets the value of a YAML node
// setNodeValue 设置 YAML 节点的值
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

// setYAMLValueCreate sets a value at the specified path in a YAML node tree,
// creating intermediate mapping nodes as needed.
// setYAMLValueCreate 在 YAML 节点树中的指定路径设置值，如有需要会自动创建中间映射节点。
func setYAMLValueCreate(root *yaml.Node, path []string, value interface{}) error {
	if root == nil || len(path) == 0 {
		return fmt.Errorf("invalid arguments")
	}

	// Handle document node / 处理文档节点
	node := root
	if node.Kind == yaml.DocumentNode {
		if len(node.Content) == 0 {
			// Initialize document root as a mapping node if empty
			// 如果文档为空，则初始化为 mapping 节点
			node.Content = []*yaml.Node{
				{
					Kind: yaml.MappingNode,
					Tag:  "!!map",
				},
			}
		}
		node = node.Content[0]
	}

	// Ensure we have a mapping at the top level/ 确保在顶层有一个映射节点
	if node.Kind != yaml.MappingNode {
		node.Kind = yaml.MappingNode
		node.Tag = "!!map"
	}

	// Traverse or create intermediate nodes / 遍历或创建必要的中间映射节点
	current := node
	for i, key := range path {
		isLast := i == len(path)-1

		// Find existing child / 查找存在的子节点
		var valueNode *yaml.Node
		if current.Kind == yaml.MappingNode {
			for j := 0; j < len(current.Content); j += 2 {
				if current.Content[j].Value == key {
					valueNode = current.Content[j+1]
					break
				}
			}
		}

		// Create if not found / 如果未找到，则创建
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
			// Set the final value / 设置最终值
			return setNodeValue(valueNode, value)
		}

		// For intermediate nodes, ensure mapping type / 中间节点确保为 mapping
		if valueNode.Kind != yaml.MappingNode {
			valueNode.Kind = yaml.MappingNode
			valueNode.Tag = "!!map"
			valueNode.Content = nil
		}
		current = valueNode
	}

	return nil
}

// deleteYAMLKey 删除路径上的键；路径不存在时忽略。
// deleteYAMLKey removes the key at path; missing paths are ignored.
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

// setYAMLMapValueCreate sets a map value at the specified path, creating nodes as needed.
// setYAMLMapValueCreate 在指定路径设置 map 值，如有需要则创建节点。
func setYAMLMapValueCreate(root *yaml.Node, path []string, values map[string]string) error {
	if err := setYAMLValueCreate(root, path, ""); err != nil {
		return err
	}
	// Reset the node again as mapping with supplied values.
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

// getYAMLString reads a string scalar from the YAML tree.
// getYAMLString 从 YAML 树读取字符串值。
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

// setYAMLMapValue sets a map value at the specified path in a YAML node tree
// setYAMLMapValue 在 YAML 节点树中的指定路径设置 map 值
// This replaces all children of the target node with the new map entries
// 这会用新的 map 条目替换目标节点的所有子节点
func setYAMLMapValue(root *yaml.Node, path []string, values map[string]string) error {
	if root == nil || len(path) == 0 {
		return fmt.Errorf("invalid arguments")
	}

	// Handle document node / 处理文档节点
	node := root
	if node.Kind == yaml.DocumentNode && len(node.Content) > 0 {
		node = node.Content[0]
	}

	// Navigate to the target key / 导航到目标键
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

	// Now node points to the target (e.g., plugin-config)
	// Replace its content with new map entries
	// 现在 node 指向目标（例如 plugin-config）
	// 用新的 map 条目替换其内容
	if node.Kind != yaml.MappingNode {
		node.Kind = yaml.MappingNode
		node.Tag = "!!map"
	}

	// Sort keys to ensure consistent order across all nodes
	// 对 key 排序以确保所有节点的顺序一致
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	// Build new content with sorted keys / 使用排序后的 key 构建新内容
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

// Uninstall removes the SeaTunnel installation.
// Uninstall 移除 SeaTunnel 安装。先停掉托管的 stx-java-proxy，避免卸载后端口仍被占用。
// Stop the managed stx-java-proxy first so the listen port is released after uninstall.
func (m *InstallerManager) Uninstall(ctx context.Context, installDir string) error {
	stopTrackedSTXJavaProxy(ctx, installDir)
	_, err := RemoveManagedInstallDir(installDir)
	return err
}
