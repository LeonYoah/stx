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
	"encoding/json"
	"errors"
	"fmt"
	"github.com/LeonYoah/stx/internal/pkg/locale"
	"gorm.io/gorm"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/apps/javaruntime"
	"github.com/LeonYoah/stx/internal/clustermembers"
	"github.com/LeonYoah/stx/internal/config"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/seatunnel"
	"github.com/google/uuid"
)

// Common errors / 常见错误
var (
	ErrPackageNotFound          = errors.New("package not found")
	ErrPackageAlreadyExists     = errors.New("package already exists")
	ErrInvalidPackageVersion    = errors.New("invalid package version")
	ErrInvalidPackageFile       = errors.New("invalid package file")
	ErrInvalidPackagePath       = errors.New("invalid package path")
	ErrPackageTooLarge          = errors.New("package too large")
	ErrSourcePackageNotFound    = errors.New("source package not found")
	ErrInvalidSourcePackage     = errors.New("invalid source package")
	ErrInvalidUploadID          = errors.New("invalid upload id")
	ErrInvalidChunkIndex        = errors.New("invalid chunk index")
	ErrChunkOutOfOrder          = errors.New("chunk out of order")
	ErrInstallationNotFound     = errors.New("installation not found")
	ErrInstallationInProgress   = errors.New("installation already in progress")
	ErrRuntimeStorageNotReady   = errors.New("runtime storage path or endpoint is not ready")
	ErrInstallationPathNotReady = errors.New("installation path is not ready")
	ErrHostNotConnected         = errors.New("host agent not connected")
	ErrAgentNotFound            = errors.New("agent not found")
)

var packageVersionRegexp = regexp.MustCompile(`^[0-9A-Za-z._+-]{1,64}$`)
var uploadIDRegexp = regexp.MustCompile(`^[0-9A-Za-z_-]{8,128}$`)

// AgentManager is the interface for communicating with agents
// AgentManager 是与 Agent 通信的接口
type AgentManager interface {
	// GetAgentByHostID returns the agent connection for a host
	// GetAgentByHostID 返回主机的 Agent 连接
	GetAgentByHostID(hostID uint) (agentID string, connected bool)

	// SendInstallCommand sends an installation command to an agent
	// SendInstallCommand 向 Agent 发送安装命令
	SendInstallCommand(ctx context.Context, agentID string, params map[string]string) (commandID string, err error)

	// GetCommandStatus returns the status of a command
	// GetCommandStatus 返回命令的状态
	GetCommandStatus(commandID string) (status string, progress int, message string, err error)

	// SendCommand sends a command to an agent and returns the result
	// SendCommand 向 Agent 发送命令并返回结果
	SendCommand(ctx context.Context, agentID string, commandType string, params map[string]string) (success bool, output string, err error)

	// TransferPackageFile lets the Agent pull localPath over the dedicated DownloadPackage gRPC stream
	// and returns the package path on the Agent. onProgress reports bytes streamed so far.
	// TransferPackageFile 让 Agent 通过专用 DownloadPackage gRPC 流拉取 localPath，
	// 返回安装包在 Agent 上的路径；onProgress 上报已传输字节数。
	// cachedRemotePath is a reuse hint; the Agent reuses it (or its package_dir copy) only when size+SHA256 match.
	// cachedRemotePath 为复用提示；仅当大小与 SHA256 一致时 Agent 才复用该文件（或其 package_dir 中的副本）。
	TransferPackageFile(ctx context.Context, agentID string, version string, localPath string, checksum string, cachedRemotePath string, onProgress func(sent, total int64)) (remotePath string, reused bool, err error)
}

// PluginTransferer is the interface for transferring plugins to agents
// PluginTransferer 是向 Agent 传输插件的接口
type PluginTransferer interface {
	// TransferPluginToAgent transfers a plugin to an agent
	// TransferPluginToAgent 将插件传输到 Agent
	TransferPluginToAgent(ctx context.Context, agentID, pluginName, version, installDir string, profileKeys []string) error

	// GetPluginArtifactID returns the Maven artifact ID for a plugin name
	// GetPluginArtifactID 返回插件名称对应的 Maven artifact ID
	GetPluginArtifactID(pluginName string) string

	// IsPluginDownloaded checks if a plugin is downloaded locally
	// IsPluginDownloaded 检查插件是否已下载到本地
	IsPluginDownloaded(name, version string) bool

	// DownloadPluginSync downloads a plugin synchronously (blocking)
	// DownloadPluginSync 同步下载插件（阻塞）
	DownloadPluginSync(ctx context.Context, pluginName, version, mirror string, profileKeys []string) error

	// GetPluginPreparationFingerprint returns a stable fingerprint for the plugin's effective dependency set.
	// GetPluginPreparationFingerprint 返回插件当前生效依赖集合的稳定指纹。
	GetPluginPreparationFingerprint(ctx context.Context, pluginName, version string, profileKeys []string) (string, error)

	// RecordInstalledPlugin records a plugin as installed for a cluster
	// RecordInstalledPlugin 记录插件已安装到集群
	RecordInstalledPlugin(ctx context.Context, clusterID uint, pluginName, version string, profileKeys []string) error
}

// HostProvider is the interface for getting host information
// HostProvider 是获取主机信息的接口
type HostProvider interface {
	// GetHostByID returns host information by ID
	// GetHostByID 根据 ID 返回主机信息
	GetHostByID(ctx context.Context, hostID uint) (*HostInfo, error)
}

// NodeStatusUpdater is the interface for updating cluster node status
// NodeStatusUpdater 是更新集群节点状态的接口
type NodeStatusUpdater interface {
	// UpdateNodeStatusByClusterAndHost updates the node status by cluster ID and host ID
	// UpdateNodeStatusByClusterAndHost 根据集群 ID 和主机 ID 更新节点状态
	UpdateNodeStatusByClusterAndHost(ctx context.Context, clusterID uint, hostID uint, status string) error
}

// NodeStarter is the interface for starting cluster nodes
// NodeStarter 是启动集群节点的接口
type NodeStarter interface {
	// EnsureNodeForInstallation ensures the installed node exists in cluster metadata before startup.
	// EnsureNodeForInstallation 在启动前确保已安装节点存在于集群元数据中。
	// javaHome 是节点指定的 JDK（为空表示自动探测），写入 cluster_nodes.java_home 作为唯一来源。
	// javaHome is the node JDK (empty means auto detection), stored in cluster_nodes.java_home as the single source.
	EnsureNodeForInstallation(ctx context.Context, clusterID uint, hostID uint, role string, installDir string, hazelcastPort int, apiPort int, workerPort int, javaHome string) error
	// StartNodeByClusterAndHost starts a node by cluster ID and host ID
	// StartNodeByClusterAndHost 根据集群 ID 和主机 ID 启动节点
	StartNodeByClusterAndHost(ctx context.Context, clusterID uint, hostID uint) (bool, string, error)
	// StartNodeByClusterAndHostAndRole starts a node by cluster ID, host ID and role (for separated mode: same host can have master + worker)
	// StartNodeByClusterAndHostAndRole 根据集群 ID、主机 ID 和角色启动节点（分离模式下同一主机可有 master+worker）
	StartNodeByClusterAndHostAndRole(ctx context.Context, clusterID uint, hostID uint, role string) (bool, string, error)
}

// NodeJVMResolver resolves cluster/node scoped JVM config for installation.
// NodeJVMResolver 解析安装时需要的集群/节点级 JVM 配置。
type NodeJVMResolver interface {
	// ResolveNodeJVMByClusterAndHostAndRole resolves effective JVM config for one logical node.
	// ResolveNodeJVMByClusterAndHostAndRole 解析一个逻辑节点的生效 JVM 配置。
	ResolveNodeJVMByClusterAndHostAndRole(ctx context.Context, clusterID uint, hostID uint, role string) (*JVMConfig, error)
}

// ClusterNodeAddress carries one cluster node's host IP for member-list assembly.
// ClusterNodeAddress 携带一个集群节点的主机 IP，用于组装 member-list。
type ClusterNodeAddress struct {
	HostIP        string
	Role          string
	HazelcastPort int
	WorkerPort    int
}

// ClusterNodeAddressesResolver lists a cluster's node addresses for install-time fallback.
// ClusterNodeAddressesResolver 查询集群节点地址，用于安装时的 member-list 兜底。
type ClusterNodeAddressesResolver interface {
	// ResolveClusterNodeAddresses returns host IPs of every node registered on the cluster.
	// ResolveClusterNodeAddresses 返回集群上已登记节点的主机 IP。
	ResolveClusterNodeAddresses(ctx context.Context, clusterID uint) ([]ClusterNodeAddress, error)
}

type ClusterMemberListReconciler interface {
	ReconcileClusterMemberList(ctx context.Context, clusterID uint) error
}

const (
	OwnedPortKindSeaTunnel = "seatunnel"
	OwnedPortKindJavaProxy = "java_proxy"
)

type ClusterOwnedPort struct {
	Port       int
	Kind       string
	Role       string
	InstallDir string
}

type ClusterHostOwnedPortsResolver interface {
	ResolveClusterHostOwnedPorts(ctx context.Context, clusterID uint, hostID uint, installDir string) ([]ClusterOwnedPort, error)
}

// EventChannelEnabler 在一键安装登记 seatunnel.yaml 之后、节点启动之前写入事件通道。
// EventChannelEnabler writes the event channel after one-click install registers seatunnel.yaml and before the node starts.
type EventChannelEnabler interface {
	EnableEventChannelForInstall(ctx context.Context, clusterID uint, version string) error
}

// ConfigInitializer is the interface for initializing cluster configs after installation
// ConfigInitializer 是安装完成后初始化集群配置的接口
type ConfigInitializer interface {
	// EnsureClusterConfigsForHost 登记安装节点的配置：模板不存在才由节点文件创建，已存在时只建/刷该主机配置，不覆盖模板。
	// EnsureClusterConfigsForHost registers the installed node's configs: a template is created from the node
	// file only when missing; otherwise only this host's configs are created/refreshed and the template is kept.
	EnsureClusterConfigsForHost(ctx context.Context, clusterID uint, hostID uint, installDir string, userID uint) error
}

// MonitorConfigPusher 按集群向主机 Agent 下发监控跟踪配置（由 gRPC Server 实现）。
// MonitorConfigPusher pushes a cluster-scoped monitor tracking config to a host Agent (implemented by the gRPC server).
type MonitorConfigPusher interface {
	PushClusterMonitorConfigToHost(ctx context.Context, clusterID uint, hostID uint) error
}

// HostInfo contains host information for precheck
// HostInfo 包含预检查所需的主机信息
type HostInfo struct {
	ID          uint       `json:"id"`
	Name        string     `json:"name,omitempty"`
	AgentID     string     `json:"agent_id"`
	AgentStatus string     `json:"agent_status"`
	IPAddress   string     `json:"ip_address,omitempty"`
	LastSeen    *time.Time `json:"last_seen"`
}

// IsOnline checks if the host agent is online within the timeout
// IsOnline 检查主机 Agent 是否在超时时间内在线
func (h *HostInfo) IsOnline(timeout time.Duration) bool {
	if h.LastSeen == nil {
		return false
	}
	return time.Since(*h.LastSeen) < timeout
}

// MirrorURLs maps mirror sources to their base URLs
// MirrorURLs 将镜像源映射到其基础 URL
var MirrorURLs = map[MirrorSource]string{
	MirrorAliyun:      "https://mirrors.aliyun.com/apache/seatunnel",
	MirrorApache:      "https://archive.apache.org/dist/seatunnel",
	MirrorHuaweiCloud: "https://mirrors.huaweicloud.com/apache/seatunnel",
}

// ApacheArchiveURL is the URL to fetch version list from Apache Archive
// ApacheArchiveURL 是从 Apache Archive 获取版本列表的 URL
const ApacheArchiveURL = seatunnel.ArchiveVersionsURL

// VersionCacheDuration is how long to cache the version list
// VersionCacheDuration 是版本列表的缓存时间
const VersionCacheDuration = 1 * time.Hour

// Service provides installation management functionality.
// Service 提供安装管理功能。
type Service struct {
	// db 容器镜像等安装包管理元数据持久化（路由层注入）。
	// db persists package-management metadata such as container images (injected by the router).
	db *gorm.DB

	// packageDir is the directory for storing local packages
	// packageDir 是存储本地安装包的目录
	packageDir string

	// tempDir is the directory for temporary files (downloads in progress)
	// tempDir 是临时文件目录（下载中的文件）
	tempDir string

	// renameFunc 允许单测在不修改包级全局状态的情况下注入跨卷重命名行为。
	// renameFunc lets unit tests inject rename behavior (e.g. EXDEV) without mutating package-level globals.
	renameFunc func(oldPath, newPath string) error

	// installations tracks ongoing installations by host ID
	// installations 按主机 ID 跟踪正在进行的安装
	installations map[string]*InstallationStatus
	installMu     sync.RWMutex

	// downloads tracks ongoing download tasks by version
	// downloads 按版本跟踪正在进行的下载任务
	downloads   map[string]*DownloadTask
	downloadsMu sync.RWMutex

	// cachedVersions stores the cached version list from Apache Archive
	// cachedVersions 存储从 Apache Archive 获取的缓存版本列表
	cachedVersions []string
	// versionsCacheTime is when the version cache was last updated
	// versionsCacheTime 是版本缓存最后更新的时间
	versionsCacheTime time.Time
	// versionsMu protects version cache access
	// versionsMu 保护版本缓存访问
	versionsMu sync.RWMutex

	// agentManager is used to communicate with agents
	// agentManager 用于与 Agent 通信
	agentManager AgentManager

	// hostProvider is used to get host information
	// hostProvider 用于获取主机信息
	hostProvider HostProvider

	// pluginTransferer is used to transfer plugins to agents
	// pluginTransferer 用于向 Agent 传输插件
	pluginTransferer PluginTransferer

	// nodeStatusUpdater is used to update cluster node status
	// nodeStatusUpdater 用于更新集群节点状态
	nodeStatusUpdater NodeStatusUpdater

	// nodeStarter is used to start cluster nodes
	// nodeStarter 用于启动集群节点
	nodeStarter NodeStarter

	// nodeJVMResolver is used to resolve node-level JVM overrides during installation
	// nodeJVMResolver 用于在安装时解析节点级 JVM 覆盖
	nodeJVMResolver NodeJVMResolver

	// nodeAddressesResolver is used to fill member-list addresses when callers omit them
	// nodeAddressesResolver 用于在调用方未传 member-list 地址时按集群兜底组装
	nodeAddressesResolver ClusterNodeAddressesResolver
	memberListReconciler  ClusterMemberListReconciler
	ownedPortsResolver    ClusterHostOwnedPortsResolver

	// configInitializer is used to initialize cluster configs after installation
	// configInitializer 用于安装完成后初始化集群配置
	configInitializer ConfigInitializer

	// eventChannelEnabler 在 3.0+ 一键安装时写入事件通道。
	// eventChannelEnabler writes the event channel during a 3.0+ one-click install.
	eventChannelEnabler EventChannelEnabler

	// monitorPusher 在安装节点登记后下发该集群的监控跟踪配置；可选，未注入时跳过。
	// monitorPusher pushes the cluster's monitor tracking config after an installed node registers; optional and skipped when unset.
	monitorPusher MonitorConfigPusher

	// heartbeatTimeout is the timeout for agent heartbeat
	// heartbeatTimeout 是 Agent 心跳超时时间
	heartbeatTimeout time.Duration

	// chunkUploadMu protects chunk upload state files
	// chunkUploadMu 保护分片上传状态文件
	chunkUploadMu sync.Mutex

	// preparedAssetMu protects prepared package/plugin caches for Agent reuse.
	// preparedAssetMu 保护用于复用 Agent 已准备安装包/插件的缓存。
	preparedAssetMu sync.Mutex
	// preparedPackages stores remote package paths already transferred to an Agent.
	// preparedPackages 保存已传输到 Agent 的安装包远程路径。
	preparedPackages map[string]preparedPackageCacheEntry

	// packageChecksums caches CP package SHA256 by path (validated by size+mtime).
	// packageChecksums 按路径缓存 CP 安装包 SHA256（以大小+修改时间校验）。
	packageChecksums map[string]fileChecksumEntry
	// preparedPlugins stores plugin bundles already transferred and installed on an Agent.
	// preparedPlugins 保存已传输并安装到 Agent 的插件包标记。
	preparedPlugins map[string]time.Time

	// executionService stores shared execution state for package operations.
	// executionService 保存安装包操作的公共执行状态。
	executionService *executionapp.Service
}

type preparedPackageCacheEntry struct {
	RemotePath string
	Checksum   string // SHA256 of the CP package that was transferred / 传输时 CP 安装包的 SHA256
	Size       int64
	UpdatedAt  time.Time
}

// fileChecksumEntry caches a file SHA256 keyed by size+mtime to avoid rehashing.
// fileChecksumEntry 以大小+修改时间为键缓存文件 SHA256，避免重复计算。
type fileChecksumEntry struct {
	Size    int64
	ModTime time.Time
	Sum     string
}

const preparedAssetCacheTTL = 30 * time.Minute

// PackageChunkUploadRequest is the request for uploading a package chunk.
// PackageChunkUploadRequest 表示安装包分片上传请求。
type PackageChunkUploadRequest struct {
	Version     string
	UploadID    string
	ChunkIndex  int
	TotalChunks int
	TotalSize   int64
	FileName    string
}

// PackageChunkUploadResult is the result of package chunk upload.
// PackageChunkUploadResult 表示安装包分片上传结果。
type PackageChunkUploadResult struct {
	UploadID       string       `json:"upload_id"`
	Completed      bool         `json:"completed"`
	ReceivedChunks int          `json:"received_chunks"`
	TotalChunks    int          `json:"total_chunks"`
	Package        *PackageInfo `json:"package,omitempty"`
}

type packageChunkUploadState struct {
	Version       string    `json:"version"`
	FileName      string    `json:"file_name"`
	TotalChunks   int       `json:"total_chunks"`
	TotalSize     int64     `json:"total_size"`
	NextChunk     int       `json:"next_chunk"`
	ReceivedBytes int64     `json:"received_bytes"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// NewService creates a new Service instance.
// NewService 创建一个新的 Service 实例。
// If packageDir is empty, it uses the configured packages directory.
// 如果 packageDir 为空，则使用配置的安装包目录。
func NewService(packageDir string, agentManager AgentManager) *Service {
	// Use configured directory if not specified / 如果未指定则使用配置的目录
	if packageDir == "" {
		packageDir = config.GetPackagesDir()
	}

	// Create package directory if not exists / 如果不存在则创建安装包目录
	if err := os.MkdirAll(packageDir, 0755); err != nil {
		// Log error but continue / 记录错误但继续
	}

	// Also create temp directory / 同时创建临时目录
	if err := os.MkdirAll(config.GetTempDir(), 0755); err != nil {
		// Log error but continue / 记录错误但继续
	}

	return &Service{
		packageDir:       packageDir,
		tempDir:          config.GetTempDir(),
		installations:    make(map[string]*InstallationStatus),
		downloads:        make(map[string]*DownloadTask),
		agentManager:     agentManager,
		heartbeatTimeout: 2 * time.Minute, // Default 2 minutes / 默认 2 分钟
		preparedPackages: make(map[string]preparedPackageCacheEntry),
		packageChecksums: make(map[string]fileChecksumEntry),
		preparedPlugins:  make(map[string]time.Time),
	}
}

// NewServiceWithDefaults creates a new Service instance with default configuration.
// NewServiceWithDefaults 使用默认配置创建新的 Service 实例。
// SetDB 注入 gorm 数据库句柄（容器镜像管理需要）。
// SetDB injects the gorm handle required by container image management.
func (s *Service) SetDB(database *gorm.DB) {
	s.db = database
}

func NewServiceWithDefaults() *Service {
	return NewService("", nil)
}

// SetHostProvider sets the host provider for precheck operations.
// SetHostProvider 设置用于预检查操作的主机提供者。
func (s *Service) SetHostProvider(provider HostProvider) {
	s.hostProvider = provider
}

// SetAgentManager sets the agent manager for sending commands to agents.
// SetAgentManager 设置用于向 Agent 发送命令的 Agent 管理器。
func (s *Service) SetAgentManager(manager AgentManager) {
	s.agentManager = manager
}

// SetPluginTransferer sets the plugin transferer for transferring plugins to agents.
// SetPluginTransferer 设置用于向 Agent 传输插件的插件传输器。
func (s *Service) SetPluginTransferer(transferer PluginTransferer) {
	s.pluginTransferer = transferer
}

// SetNodeStatusUpdater sets the node status updater for updating cluster node status.
// SetNodeStatusUpdater 设置用于更新集群节点状态的节点状态更新器。
func (s *Service) SetNodeStatusUpdater(updater NodeStatusUpdater) {
	s.nodeStatusUpdater = updater
}

// SetNodeStarter sets the node starter for starting cluster nodes.
// SetNodeStarter 设置用于启动集群节点的节点启动器。
func (s *Service) SetNodeStarter(starter NodeStarter) {
	s.nodeStarter = starter
}

// SetNodeJVMResolver sets the resolver for node-level JVM config.
// SetNodeJVMResolver 设置节点级 JVM 配置解析器。
func (s *Service) SetNodeJVMResolver(resolver NodeJVMResolver) {
	s.nodeJVMResolver = resolver
}

// SetClusterNodeAddressesResolver sets the resolver for member-list fallback.
// SetClusterNodeAddressesResolver 设置 member-list 兜底用的集群节点地址解析器。
func (s *Service) SetClusterNodeAddressesResolver(resolver ClusterNodeAddressesResolver) {
	s.nodeAddressesResolver = resolver
}

func (s *Service) SetClusterMemberListReconciler(reconciler ClusterMemberListReconciler) {
	s.memberListReconciler = reconciler
}

func (s *Service) SetClusterHostOwnedPortsResolver(resolver ClusterHostOwnedPortsResolver) {
	s.ownedPortsResolver = resolver
}

// SetConfigInitializer sets the config initializer for initializing cluster configs.
// SetConfigInitializer 设置用于初始化集群配置的配置初始化器。
func (s *Service) SetConfigInitializer(initializer ConfigInitializer) {
	s.configInitializer = initializer
}

// SetEventChannelEnabler 注入一键安装使用的事件通道写入器。
// SetEventChannelEnabler injects the event-channel writer used by one-click install.
func (s *Service) SetEventChannelEnabler(enabler EventChannelEnabler) {
	s.eventChannelEnabler = enabler
}

// SetMonitorPusher 注入按集群下发监控配置的能力（可选，尽力而为）。
// SetMonitorPusher injects the optional cluster-scoped monitor config pusher (best effort).
func (s *Service) SetMonitorPusher(pusher MonitorConfigPusher) {
	s.monitorPusher = pusher
}

// pushMonitorConfigToHost 尽力而为地向主机 Agent 推送该集群最新的监控跟踪配置，
// 使安装登记的节点立即进入进程监控与错误诊断；异步执行不阻塞安装流程，失败只记 Warn。
// pushMonitorConfigToHost best-effort pushes the cluster's latest monitor tracking config to the host Agent
// so a freshly registered install node enters process monitoring and error diagnostics immediately.
// It runs asynchronously and only warns on failure.
func (s *Service) pushMonitorConfigToHost(ctx context.Context, clusterID uint, hostID uint) {
	if s.monitorPusher == nil || clusterID == 0 || hostID == 0 {
		return
	}
	go func() {
		pushCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		if err := s.monitorPusher.PushClusterMonitorConfigToHost(pushCtx, clusterID, hostID); err != nil {
			logger.WarnF(pushCtx, "Failed to push node monitor config: cluster=%d, host=%d, error=%v", clusterID, hostID, err)
		}
	}()
}

// SetExecutionService sets the shared execution service used by package operations.
// SetExecutionService 设置安装包操作使用的公共执行服务。
func (s *Service) SetExecutionService(service *executionapp.Service) {
	if s == nil {
		return
	}
	s.executionService = service
}

// RequestCancel stops a package download through the real downloader signal.
// RequestCancel 通过真实下载停止信号取消安装包下载。
func (s *Service) RequestCancel(ctx context.Context, item *executionapp.Execution, actor executionapp.Actor) (executionapp.CancelResult, error) {
	if item == nil || strings.TrimSpace(item.ModuleRef) == "" {
		return executionapp.CancelResult{}, ErrDownloadNotFound
	}
	task, err := s.GetDownloadStatus(ctx, item.ModuleRef)
	if err != nil {
		return executionapp.CancelResult{}, err
	}
	if task.OwnerUserID != 0 && task.OwnerUserID != actor.UserID && !actor.IsAdmin {
		return executionapp.CancelResult{}, executionapp.ErrPermissionDenied
	}
	updated, err := s.CancelDownload(ctx, task.Version)
	if err != nil {
		return executionapp.CancelResult{}, err
	}
	switch updated.Status {
	case DownloadStatusCancelled:
		return executionapp.CancelResult{Status: executionapp.StatusCancelled, Cancellable: false, CancellableReason: "package download stopped"}, nil
	case DownloadStatusCancelling:
		return executionapp.CancelResult{Status: executionapp.StatusCancelling, Cancellable: true, CancellableReason: "package download is still stopping"}, nil
	case DownloadStatusCompleted:
		return executionapp.CancelResult{Status: executionapp.StatusSucceeded, Cancellable: false, CancellableReason: "package download already completed"}, nil
	default:
		return executionapp.CancelResult{Status: executionapp.StatusFailed, Cancellable: false, CancellableReason: "package download is no longer cancellable"}, nil
	}
}

// ==================== Version Management 版本管理 ====================

// getVersions returns the version list, using cache if valid, otherwise fetching from Apache Archive.
// getVersions 返回版本列表，如果缓存有效则使用缓存，否则从 Apache Archive 获取。
func (s *Service) getVersions(ctx context.Context) []string {
	s.versionsMu.RLock()
	// Check if cache is valid / 检查缓存是否有效
	if len(s.cachedVersions) > 0 && time.Since(s.versionsCacheTime) < VersionCacheDuration {
		versions := s.cachedVersions
		s.versionsMu.RUnlock()
		return versions
	}
	s.versionsMu.RUnlock()

	// Try to fetch from Apache Archive / 尝试从 Apache Archive 获取
	versions, err := s.fetchVersionsFromApache(ctx)
	if err != nil {
		// Use fallback versions on error / 出错时使用备用版本
		return seatunnel.FallbackVersions()
	}

	// Update cache / 更新缓存
	s.versionsMu.Lock()
	s.cachedVersions = versions
	s.versionsCacheTime = time.Now()
	s.versionsMu.Unlock()

	return versions
}

// fetchVersionsFromApache fetches the version list from Apache Archive.
// fetchVersionsFromApache 从 Apache Archive 获取版本列表。
func (s *Service) fetchVersionsFromApache(ctx context.Context) ([]string, error) {
	// Create HTTP request with timeout / 创建带超时的 HTTP 请求
	client := &http.Client{Timeout: 10 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ApacheArchiveURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch versions: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected status code: %d", resp.StatusCode)
	}

	// Read response body / 读取响应体
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}

	// Parse HTML to extract version directories / 解析 HTML 提取版本目录
	// Apache Archive HTML format: <a href="2.3.12/">2.3.12/</a>
	// Apache Archive HTML 格式: <a href="2.3.12/">2.3.12/</a>
	versionRegex := regexp.MustCompile(`<a href="(\d+\.\d+\.\d+(?:-[a-zA-Z0-9]+)?)/?">\d+\.\d+\.\d+(?:-[a-zA-Z0-9]+)?/?</a>`)
	matches := versionRegex.FindAllStringSubmatch(string(body), -1)

	if len(matches) == 0 {
		return nil, fmt.Errorf("no versions found in response")
	}

	// Extract versions and sort in descending order / 提取版本并按降序排序
	versions := make([]string, 0, len(matches))
	for _, match := range matches {
		if len(match) >= 2 {
			version := strings.TrimSuffix(match[1], "/")
			versions = append(versions, version)
		}
	}

	// Sort versions in descending order (newest first) / 按降序排序（最新版本在前）
	sort.Slice(versions, func(i, j int) bool {
		return compareVersions(versions[i], versions[j]) > 0
	})

	return versions, nil
}

// RefreshVersions forces a refresh of the version list from Apache Archive.
// RefreshVersions 强制从 Apache Archive 刷新版本列表。
func (s *Service) RefreshVersions(ctx context.Context) ([]string, error) {
	versions, err := s.fetchVersionsFromApache(ctx)
	if err != nil {
		return seatunnel.FallbackVersions(), err
	}

	// Update cache / 更新缓存
	s.versionsMu.Lock()
	s.cachedVersions = versions
	s.versionsCacheTime = time.Now()
	s.versionsMu.Unlock()

	return versions, nil
}

// compareVersions compares two version strings.
// compareVersions 比较两个版本字符串。
// Returns: >0 if v1 > v2, <0 if v1 < v2, 0 if equal
// 返回: >0 如果 v1 > v2, <0 如果 v1 < v2, 0 如果相等
func compareVersions(v1, v2 string) int {
	return seatunnel.CompareVersions(v1, v2)
}

// ==================== Package Management 安装包管理 ====================

// ListAvailableVersions returns available SeaTunnel versions.
// ListAvailableVersions 返回可用的 SeaTunnel 版本。
func (s *Service) ListAvailableVersions(ctx context.Context) (*AvailableVersions, error) {
	// Get versions (from cache, online, or fallback)
	// 获取版本（从缓存、在线或备用列表）
	versions := s.getVersions(ctx)

	recommended := seatunnel.RecommendedVersion()
	if len(versions) > 0 && versions[0] != "" {
		// 默认按抓取到的最新版本作为推荐版本（versions 已按降序排序）
		// By default, use the newest fetched version as the recommended version.
		recommended = versions[0]
	}

	result := &AvailableVersions{
		Versions:            versions,
		RecommendedVersion:  recommended,
		LocalPackages:       make([]PackageInfo, 0),
		VersionCapabilities: make(map[string]seatunnel.VersionCapabilities),
	}

	if recommended != "" {
		result.VersionCapabilities[recommended] = seatunnel.CapabilitiesForVersion(recommended)
	}
	for _, version := range versions {
		if version == "" {
			continue
		}
		result.VersionCapabilities[version] = seatunnel.CapabilitiesForVersion(version)
	}

	// Scan local packages / 扫描本地安装包
	entries, err := os.ReadDir(s.packageDir)
	if err != nil {
		// Directory might not exist, return empty list / 目录可能不存在，返回空列表
		return result, nil
	}

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}

		// Check if it's a SeaTunnel package / 检查是否是 SeaTunnel 安装包
		name := entry.Name()
		if !isSeaTunnelPackage(name) {
			continue
		}

		info, err := entry.Info()
		if err != nil {
			continue
		}

		version := extractVersionFromFileName(name)
		uploadedAt := info.ModTime()

		packageInfo := PackageInfo{
			Version:            version,
			FileName:           name,
			FileSize:           info.Size(),
			IsLocal:            true,
			LocalPath:          filepath.Join(s.packageDir, name),
			UploadedAt:         &uploadedAt,
			DownloadURLs:       getDownloadURLs(version),
			SourceDownloadURLs: getSourceDownloadURLs(version),
		}
		s.populateSourceInfo(&packageInfo)
		result.LocalPackages = append(result.LocalPackages, packageInfo)
		if version != "" {
			result.VersionCapabilities[version] = seatunnel.CapabilitiesForVersion(version)
		}
	}

	// 按版本号降序排列本地安装包，避免 ReadDir 字典序把 2.3.9 排在 2.3.12 之前。
	// Sort local packages by descending version so ReadDir lexicographical order cannot place 2.3.9 ahead of 2.3.12.
	sort.Slice(result.LocalPackages, func(i, j int) bool {
		if cmp := compareVersions(result.LocalPackages[i].Version, result.LocalPackages[j].Version); cmp != 0 {
			return cmp > 0
		}
		return result.LocalPackages[i].FileName < result.LocalPackages[j].FileName
	})
	if len(result.LocalPackages) > 0 && result.LocalPackages[0].Version != "" {
		// 兼容仍读取 recommended_version 的旧调用方：存在本地包时优先返回最新本地包版本。
		// Compatibility for callers still reading recommended_version: prefer the newest local package when present.
		result.RecommendedVersion = result.LocalPackages[0].Version
	}

	return result, nil
}

// GetPackageInfo returns information about a specific package version.
// GetPackageInfo 返回特定版本安装包的信息。
func (s *Service) GetPackageInfo(ctx context.Context, version string) (*PackageInfo, error) {
	// Check if local package exists / 检查本地安装包是否存在
	fileName := packageFileName(version)
	localPath := filepath.Join(s.packageDir, fileName)

	info := &PackageInfo{
		Version:            version,
		FileName:           fileName,
		DownloadURLs:       getDownloadURLs(version),
		SourceDownloadURLs: getSourceDownloadURLs(version),
	}

	if fileInfo, err := os.Stat(localPath); err == nil {
		info.IsLocal = true
		info.LocalPath = localPath
		info.FileSize = fileInfo.Size()
		uploadedAt := fileInfo.ModTime()
		info.UploadedAt = &uploadedAt

		// Calculate checksum / 计算校验和
		checksum, err := calculateChecksum(localPath)
		if err == nil {
			info.Checksum = checksum
		}
	}
	s.populateSourceInfo(info)

	return info, nil
}

// populateSourceInfo adds source archive metadata without making the runtime package unavailable.
// populateSourceInfo 补充源码包元数据，源码缺失或失败不会影响运行包可用性。
func (s *Service) populateSourceInfo(info *PackageInfo) {
	if info == nil || strings.TrimSpace(info.Version) == "" {
		return
	}
	path := filepath.Join(s.packageDir, sourcePackageFileName(info.Version))
	fileInfo, err := os.Stat(path)
	if err == nil && fileInfo.Mode().IsRegular() {
		uploadedAt := fileInfo.ModTime()
		info.HasSource = true
		info.SourceStatus = DownloadStatusCompleted
		info.SourceFileName = fileInfo.Name()
		info.SourceFileSize = fileInfo.Size()
		info.SourceUploadedAt = &uploadedAt
		info.SourceChecksum, _ = calculateChecksum(path)
		return
	}
	info.SourceStatus = DownloadStatusPending
	s.downloadsMu.RLock()
	if task := s.downloads[info.Version]; task != nil {
		info.SourceStatus = task.SourceStatus
		info.SourceError = task.SourceError
	}
	s.downloadsMu.RUnlock()
}

// UploadPackage handles package file upload.
// UploadPackage 处理安装包文件上传。
func (s *Service) UploadPackage(ctx context.Context, version string, file *multipart.FileHeader) (*PackageInfo, error) {
	if file == nil {
		return nil, ErrInvalidPackageFile
	}

	src, err := file.Open()
	if err != nil {
		return nil, fmt.Errorf("failed to open uploaded file: %w", err)
	}
	defer src.Close()

	return s.savePackageFromReader(ctx, version, file.Filename, file.Size, src)
}

// UploadPackageBundle stores the required runtime package and an optional matching source archive.
// UploadPackageBundle 保存必需的运行包以及可选的同版本源码包。
func (s *Service) UploadPackageBundle(ctx context.Context, version string, file, sourceFile *multipart.FileHeader) (*PackageInfo, error) {
	info, err := s.UploadPackage(ctx, version, file)
	if err != nil || sourceFile == nil {
		return info, err
	}
	if _, sourceErr := s.UploadSourcePackage(ctx, version, sourceFile); sourceErr != nil {
		info.SourceStatus = DownloadStatusFailed
		info.SourceError = sourceErr.Error()
		return info, nil
	}
	return s.GetPackageInfo(ctx, version)
}

// UploadSourcePackage validates and atomically stores a source archive for an existing runtime package.
// UploadSourcePackage 校验源码包，并为已有运行包原子保存源码包。
func (s *Service) UploadSourcePackage(ctx context.Context, version string, file *multipart.FileHeader) (*PackageInfo, error) {
	version = strings.TrimSpace(version)
	if file == nil || !packageVersionRegexp.MatchString(version) {
		return nil, ErrInvalidSourcePackage
	}
	if _, err := os.Stat(filepath.Join(s.packageDir, packageFileName(version))); err != nil {
		return nil, ErrPackageNotFound
	}
	if file.Size <= 0 {
		return nil, ErrInvalidSourcePackage
	}
	src, err := file.Open()
	if err != nil {
		return nil, fmt.Errorf("%w: cannot open upload", ErrInvalidSourcePackage)
	}
	defer src.Close()
	if err := s.saveSourceFromReader(ctx, version, file.Size, src); err != nil {
		return nil, err
	}
	return s.GetPackageInfo(ctx, version)
}

// UploadPackageChunk handles package chunk upload.
// UploadPackageChunk 处理安装包分片上传。
func (s *Service) UploadPackageChunk(ctx context.Context, req *PackageChunkUploadRequest, file *multipart.FileHeader) (*PackageChunkUploadResult, error) {
	if req == nil || file == nil {
		return nil, ErrInvalidPackageFile
	}

	req.Version = strings.TrimSpace(req.Version)
	req.UploadID = strings.TrimSpace(req.UploadID)
	req.FileName = strings.TrimSpace(req.FileName)
	if req.FileName == "" {
		req.FileName = file.Filename
	}

	if !uploadIDRegexp.MatchString(req.UploadID) {
		return nil, ErrInvalidUploadID
	}
	if req.ChunkIndex < 0 || req.TotalChunks <= 0 || req.ChunkIndex >= req.TotalChunks {
		return nil, ErrInvalidChunkIndex
	}
	if err := validatePackageUploadInput(req.Version, req.FileName, req.TotalSize); err != nil {
		return nil, err
	}

	s.chunkUploadMu.Lock()
	defer s.chunkUploadMu.Unlock()

	uploadDir, err := s.getChunkUploadDir(req.UploadID)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(uploadDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create chunk upload dir: %w", err)
	}

	statePath := filepath.Join(uploadDir, "state.json")
	chunkFilePath := filepath.Join(uploadDir, "chunk.tmp")

	state, stateExists, err := loadChunkUploadState(statePath)
	if err != nil {
		return nil, fmt.Errorf("failed to load chunk upload state: %w", err)
	}

	if !stateExists {
		if req.ChunkIndex != 0 {
			return nil, ErrChunkOutOfOrder
		}
		state = &packageChunkUploadState{
			Version:       req.Version,
			FileName:      req.FileName,
			TotalChunks:   req.TotalChunks,
			TotalSize:     req.TotalSize,
			NextChunk:     0,
			ReceivedBytes: 0,
			UpdatedAt:     time.Now(),
		}
	} else {
		if state.Version != req.Version || state.FileName != req.FileName ||
			state.TotalChunks != req.TotalChunks || state.TotalSize != req.TotalSize {
			return nil, fmt.Errorf("%w: metadata mismatch", ErrInvalidChunkIndex)
		}
		if req.ChunkIndex < state.NextChunk {
			return &PackageChunkUploadResult{
				UploadID:       req.UploadID,
				Completed:      false,
				ReceivedChunks: state.NextChunk,
				TotalChunks:    state.TotalChunks,
			}, nil
		}
		if req.ChunkIndex > state.NextChunk {
			return nil, ErrChunkOutOfOrder
		}
	}

	src, err := file.Open()
	if err != nil {
		return nil, fmt.Errorf("failed to open uploaded chunk: %w", err)
	}
	defer src.Close()

	dst, err := os.OpenFile(chunkFilePath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return nil, fmt.Errorf("failed to open chunk temp file: %w", err)
	}
	written, copyErr := io.Copy(dst, src)
	closeErr := dst.Close()
	if copyErr != nil {
		return nil, fmt.Errorf("failed to append chunk: %w", copyErr)
	}
	if closeErr != nil {
		return nil, fmt.Errorf("failed to close chunk temp file: %w", closeErr)
	}

	state.NextChunk++
	state.ReceivedBytes += written
	state.UpdatedAt = time.Now()

	result := &PackageChunkUploadResult{
		UploadID:       req.UploadID,
		Completed:      false,
		ReceivedChunks: state.NextChunk,
		TotalChunks:    state.TotalChunks,
	}

	if state.NextChunk < state.TotalChunks {
		if err := saveChunkUploadState(statePath, state); err != nil {
			return nil, fmt.Errorf("failed to persist chunk upload state: %w", err)
		}
		return result, nil
	}

	// Last chunk: finalize package
	// 最后一个分片：合并并落盘
	if state.ReceivedBytes != state.TotalSize {
		_ = os.RemoveAll(uploadDir)
		return nil, fmt.Errorf("%w: size mismatch", ErrInvalidPackageFile)
	}

	merged, err := os.Open(chunkFilePath)
	if err != nil {
		return nil, fmt.Errorf("failed to open merged chunk file: %w", err)
	}
	defer merged.Close()

	info, err := s.savePackageFromReader(ctx, state.Version, state.FileName, state.TotalSize, merged)
	if err != nil {
		return nil, err
	}

	result.Completed = true
	result.Package = info
	_ = os.RemoveAll(uploadDir)
	return result, nil
}

func validatePackageUploadInput(version, fileName string, fileSize int64) error {
	version = strings.TrimSpace(version)
	if !packageVersionRegexp.MatchString(version) {
		return ErrInvalidPackageVersion
	}
	if fileSize <= 0 {
		return ErrInvalidPackageFile
	}
	maxPackageSize := config.GetMaxPackageSize()
	if maxPackageSize > 0 && fileSize > maxPackageSize {
		return ErrPackageTooLarge
	}
	if !strings.HasSuffix(strings.ToLower(strings.TrimSpace(fileName)), ".tar.gz") {
		return ErrInvalidPackageFile
	}
	return nil
}

func (s *Service) savePackageFromReader(ctx context.Context, version, fileName string, fileSize int64, src io.Reader) (*PackageInfo, error) {
	version = strings.TrimSpace(version)
	fileName = strings.TrimSpace(fileName)
	if err := validatePackageUploadInput(version, fileName, fileSize); err != nil {
		return nil, err
	}

	finalFileName := packageFileName(version)
	destPath, err := normalizePathInDir(s.packageDir, filepath.Join(s.packageDir, finalFileName))
	if err != nil {
		return nil, ErrInvalidPackagePath
	}
	if _, err := os.Stat(destPath); err == nil {
		return nil, ErrPackageAlreadyExists
	}

	if err := os.MkdirAll(s.packageDir, 0o755); err != nil {
		return nil, fmt.Errorf("failed to create package directory: %w", err)
	}
	// 临时文件建在目标安装包同目录下，避免 Docker / 分盘挂载下跨设备 rename 报 EXDEV 且省去二次大文件拷贝。
	// Create the staging temp file inside packageDir to avoid cross-device EXDEV on Docker bind mounts and avoid copying large archives twice.
	tempFile, err := os.CreateTemp(s.packageDir, ".package-upload-*.tmp")
	if err != nil {
		return nil, fmt.Errorf("failed to create temp package file: %w", err)
	}
	tempPath := tempFile.Name()
	defer func() {
		_ = tempFile.Close()
		_ = os.Remove(tempPath)
	}()

	written, err := io.Copy(tempFile, src)
	if err != nil {
		return nil, fmt.Errorf("failed to write package file: %w", err)
	}
	if written != fileSize {
		return nil, fmt.Errorf("%w: expected=%d actual=%d", ErrInvalidPackageFile, fileSize, written)
	}
	if err := tempFile.Close(); err != nil {
		return nil, fmt.Errorf("failed to close package file: %w", err)
	}

	if err := s.moveFileAtomic(tempPath, destPath); err != nil {
		return nil, fmt.Errorf("failed to move package file: %w", err)
	}

	if connectorCount, extractErr := s.extractBundledConnectors(version, destPath); extractErr != nil {
		logger.WarnF(ctx, "[Installer] package saved but bundled connectors were not imported: version=%s error=%v", version, extractErr)
	} else if connectorCount > 0 {
		logger.InfoF(ctx, "[Installer] imported %d bundled connectors from package version=%s", connectorCount, version)
	}

	fileInfo, err := os.Stat(destPath)
	if err != nil {
		return nil, fmt.Errorf("failed to get package file info: %w", err)
	}

	checksum, _ := calculateChecksum(destPath)
	uploadedAt := fileInfo.ModTime()
	logger.InfoF(ctx, "[Installer] package saved: version=%s size=%d path=%s", version, fileInfo.Size(), destPath)
	return &PackageInfo{
		Version:            version,
		FileName:           finalFileName,
		FileSize:           fileInfo.Size(),
		Checksum:           checksum,
		IsLocal:            true,
		LocalPath:          destPath,
		UploadedAt:         &uploadedAt,
		DownloadURLs:       getDownloadURLs(version),
		SourceDownloadURLs: getSourceDownloadURLs(version),
	}, nil
}

const (
	// 单连接器 jar 与单次安装包解压的字节上限，防止恶意构造的 tar.gz 解压炸弹耗尽磁盘。
	// Per-jar and per-archive byte caps when extracting bundled connectors to prevent decompression bombs.
	maxBundledConnectorJarBytes    int64 = 512 << 20
	maxBundledConnectorsTotalBytes int64 = 4 << 30
)

func directConnectorJarInArchive(name string) (string, bool) {
	clean := path.Clean(strings.TrimPrefix(strings.ReplaceAll(name, "\\", "/"), "./"))
	parts := strings.Split(strings.Trim(clean, "/"), "/")
	var base string
	// 仅允许顶层 connectors/<jar> 或单层发布根目录 <root>/connectors/<jar>，拒绝任意深度的嵌套目录。
	// Only accept top-level connectors/<jar> or single-root <root>/connectors/<jar>; reject arbitrary nesting.
	switch {
	case len(parts) == 2 && parts[0] == "connectors":
		base = parts[1]
	case len(parts) == 3 && parts[1] == "connectors":
		base = parts[2]
	default:
		return "", false
	}
	if strings.HasPrefix(base, "connector-") && strings.HasSuffix(base, ".jar") {
		return base, true
	}
	return "", false
}

func (s *Service) extractBundledConnectors(version, packagePath string) (int, error) {
	return s.extractBundledConnectorsWithLimits(version, packagePath, maxBundledConnectorJarBytes, maxBundledConnectorsTotalBytes)
}

func (s *Service) extractBundledConnectorsWithLimits(version, packagePath string, maxPerJar, maxTotal int64) (int, error) {
	if !packageVersionRegexp.MatchString(strings.TrimSpace(version)) {
		return 0, ErrInvalidPackageVersion
	}
	file, err := os.Open(packagePath)
	if err != nil {
		return 0, err
	}
	defer file.Close()
	gzipReader, err := gzip.NewReader(file)
	if err != nil {
		return 0, err
	}
	defer gzipReader.Close()

	targetDir := filepath.Join(s.pluginsDir(), version, "connectors")
	reader := tar.NewReader(gzipReader)
	count := 0
	var totalBytes int64
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return count, nil
		}
		if err != nil {
			return count, err
		}
		if header.Typeflag != tar.TypeReg {
			continue
		}
		base, ok := directConnectorJarInArchive(header.Name)
		if !ok {
			continue
		}
		if err := os.MkdirAll(targetDir, 0o755); err != nil {
			return count, err
		}
		targetPath := filepath.Join(targetDir, base)
		if _, err := os.Stat(targetPath); err == nil {
			continue
		}
		tempFile, err := os.CreateTemp(targetDir, ".connector-import-*")
		if err != nil {
			return count, err
		}
		tempPath := tempFile.Name()
		var written int64
		var copyErr error
		if maxPerJar > 0 {
			written, copyErr = io.Copy(tempFile, io.LimitReader(reader, maxPerJar+1))
			if copyErr == nil && written > maxPerJar {
				copyErr = fmt.Errorf("bundled connector %s exceeds maximum allowed size (%d bytes)", base, maxPerJar)
			}
		} else {
			written, copyErr = io.Copy(tempFile, reader)
		}
		if copyErr == nil && maxTotal > 0 && totalBytes+written > maxTotal {
			copyErr = fmt.Errorf("bundled connectors exceed total allowed size (%d bytes)", maxTotal)
		}
		closeErr := tempFile.Close()
		if copyErr != nil || closeErr != nil {
			_ = os.Remove(tempPath)
			if copyErr != nil {
				return count, copyErr
			}
			return count, closeErr
		}
		if err := os.Chmod(tempPath, 0o644); err != nil {
			_ = os.Remove(tempPath)
			return count, err
		}
		if err := os.Rename(tempPath, targetPath); err != nil {
			_ = os.Remove(tempPath)
			return count, err
		}
		totalBytes += written
		count++
	}
}

// saveSourceFromReader validates a gzip/tar source archive before replacing the stored source atomically.
// saveSourceFromReader 在原子替换源码包前校验 gzip/tar 内容。
func (s *Service) saveSourceFromReader(ctx context.Context, version string, fileSize int64, src io.Reader) error {
	if !packageVersionRegexp.MatchString(version) || fileSize <= 0 {
		return ErrInvalidSourcePackage
	}
	maxPackageSize := config.GetMaxPackageSize()
	if maxPackageSize > 0 && fileSize > maxPackageSize {
		return ErrPackageTooLarge
	}
	if err := os.MkdirAll(s.packageDir, 0o755); err != nil {
		return fmt.Errorf("create package dir: %w", err)
	}
	tempFile, err := os.CreateTemp(s.packageDir, ".source-upload-*.tmp")
	if err != nil {
		return fmt.Errorf("create source temp file: %w", err)
	}
	tempPath := tempFile.Name()
	defer func() {
		_ = tempFile.Close()
		_ = os.Remove(tempPath)
	}()
	written, err := io.Copy(tempFile, src)
	if err != nil || written != fileSize {
		return fmt.Errorf("%w: source size mismatch", ErrInvalidSourcePackage)
	}
	if err := tempFile.Close(); err != nil {
		return fmt.Errorf("close source temp file: %w", err)
	}
	if err := validateSourceArchive(tempPath, version); err != nil {
		return err
	}
	destPath, err := normalizePathInDir(s.packageDir, filepath.Join(s.packageDir, sourcePackageFileName(version)))
	if err != nil {
		return ErrInvalidPackagePath
	}
	if err := moveFileAtomic(tempPath, destPath); err != nil {
		return fmt.Errorf("store source package: %w", err)
	}
	logger.InfoF(ctx, "[Installer] source package saved: version=%s path=%s", version, destPath)
	return nil
}

// validateSourceArchive checks that the archive is readable and contains the matching release root.
// validateSourceArchive 检查源码压缩包可读，且包含对应版本的发布根目录。
func validateSourceArchive(path, version string) error {
	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("%w: cannot open archive", ErrInvalidSourcePackage)
	}
	defer file.Close()
	gzipReader, err := gzip.NewReader(file)
	if err != nil {
		return fmt.Errorf("%w: invalid gzip stream", ErrInvalidSourcePackage)
	}
	defer gzipReader.Close()
	tarReader := tar.NewReader(gzipReader)
	prefixes := []string{
		"apache-seatunnel-" + version + "-src/",
		"apache-seatunnel-" + version + "/",
	}
	foundMatchingRoot := false
	for {
		header, readErr := tarReader.Next()
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return fmt.Errorf("%w: invalid tar stream", ErrInvalidSourcePackage)
		}
		name := strings.TrimPrefix(filepath.ToSlash(header.Name), "./")
		for _, prefix := range prefixes {
			if strings.HasPrefix(name, prefix) {
				foundMatchingRoot = true
				break
			}
		}
	}
	if foundMatchingRoot {
		return nil
	}
	return fmt.Errorf("%w: archive version does not match %s", ErrInvalidSourcePackage, version)
}

func (s *Service) getChunkUploadDir(uploadID string) (string, error) {
	baseDir := filepath.Join(s.tempDir, "package-uploads")
	if err := os.MkdirAll(baseDir, 0755); err != nil {
		return "", err
	}
	return normalizePathInDir(baseDir, filepath.Join(baseDir, uploadID))
}

func loadChunkUploadState(path string) (*packageChunkUploadState, bool, error) {
	content, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var state packageChunkUploadState
	if err := json.Unmarshal(content, &state); err != nil {
		return nil, false, err
	}
	return &state, true, nil
}

func saveChunkUploadState(path string, state *packageChunkUploadState) error {
	if state == nil {
		return ErrInvalidPackageFile
	}
	content, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return os.WriteFile(path, content, 0644)
}

// DeletePackage deletes a local package.
// DeletePackage 删除本地安装包。
func (s *Service) DeletePackage(ctx context.Context, version string) error {
	fileName := packageFileName(version)
	localPath := filepath.Join(s.packageDir, fileName)

	if _, err := os.Stat(localPath); os.IsNotExist(err) {
		return ErrPackageNotFound
	}

	if err := os.Remove(localPath); err != nil {
		return err
	}
	// 服务端和网页删除运行包时一并清理关联源码；CLI 不暴露删除入口。
	// Server and web deletion removes the associated source; the CLI exposes no delete entry.
	_ = os.Remove(filepath.Join(s.packageDir, sourcePackageFileName(version)))
	return nil
}

// FetchSourcePackage downloads and validates source for an existing runtime package.
// FetchSourcePackage 为已有运行包下载并校验同版本源码。
func (s *Service) FetchSourcePackage(ctx context.Context, version string, mirror MirrorSource) (*PackageInfo, error) {
	version = strings.TrimSpace(version)
	if !packageVersionRegexp.MatchString(version) {
		return nil, ErrInvalidPackageVersion
	}
	if _, err := os.Stat(filepath.Join(s.packageDir, packageFileName(version))); err != nil {
		return nil, ErrPackageNotFound
	}
	if mirror == "" {
		mirror = MirrorApache
	}
	baseURL, exists := MirrorURLs[mirror]
	if !exists {
		return nil, ErrInvalidPackageFile
	}
	_, err := s.downloadSourceArchive(ctx, version, fmt.Sprintf("%s/%s/%s", baseURL, version, sourcePackageFileName(version)), nil)
	if err != nil {
		return nil, err
	}
	return s.GetPackageInfo(ctx, version)
}

// SourcePackagePath returns a validated source archive path for authenticated download handlers.
// SourcePackagePath 返回已校验的源码包路径，供鉴权后的下载接口使用。
func (s *Service) SourcePackagePath(version string) (string, error) {
	version = strings.TrimSpace(version)
	if !packageVersionRegexp.MatchString(version) {
		return "", ErrInvalidPackageVersion
	}
	path, err := normalizePathInDir(s.packageDir, filepath.Join(s.packageDir, sourcePackageFileName(version)))
	if err != nil {
		return "", ErrInvalidPackagePath
	}
	if info, statErr := os.Stat(path); statErr != nil || !info.Mode().IsRegular() {
		return "", ErrSourcePackageNotFound
	}
	return path, nil
}

// ==================== Package Download 安装包下载 ====================

// ErrDownloadInProgress indicates a download is already in progress for this version
// ErrDownloadInProgress 表示该版本的下载已在进行中
var ErrDownloadInProgress = errors.New("download already in progress")

// ErrDownloadNotFound indicates the download task was not found
// ErrDownloadNotFound 表示下载任务未找到
var ErrDownloadNotFound = errors.New("download task not found")

// StartDownload starts downloading a package from mirror to local storage.
// StartDownload 开始从镜像源下载安装包到本地存储。
func (s *Service) StartDownload(ctx context.Context, req *DownloadRequest) (*DownloadTask, error) {
	return s.startDownload(ctx, req, "", 0)
}

// startDownload creates a download task with optional shared execution ownership before the worker starts.
// startDownload 在工作协程启动前创建带有可选公共执行归属的下载任务。
func (s *Service) startDownload(ctx context.Context, req *DownloadRequest, executionID string, ownerUserID uint64) (*DownloadTask, error) {
	version := strings.TrimSpace(req.Version)
	if !packageVersionRegexp.MatchString(version) {
		return nil, ErrInvalidPackageVersion
	}
	req.Version = version

	s.downloadsMu.Lock()

	// Check if download is already in progress / 检查是否已有下载正在进行
	if existing, ok := s.downloads[req.Version]; ok {
		if existing.Status == DownloadStatusDownloading || existing.Status == DownloadStatusPending {
			result := cloneDownloadTask(existing)
			s.downloadsMu.Unlock()
			return result, ErrDownloadInProgress
		}
	}

	// Use default mirror if not specified / 如果未指定则使用默认镜像源
	mirror := req.Mirror
	if mirror == "" {
		mirror = MirrorAliyun
	}

	baseURL, exists := MirrorURLs[mirror]
	if !exists {
		s.downloadsMu.Unlock()
		return nil, ErrInvalidPackageFile
	}
	// Get download URLs / 获取运行包和源码包下载地址
	downloadURL := fmt.Sprintf("%s/%s/%s", baseURL, req.Version, packageFileName(req.Version))
	sourceURL := fmt.Sprintf("%s/%s/%s", baseURL, req.Version, sourcePackageFileName(req.Version))

	// Create download task / 创建下载任务
	task := &DownloadTask{
		ID:              uuid.New().String(),
		Version:         req.Version,
		Mirror:          mirror,
		DownloadURL:     downloadURL,
		Status:          DownloadStatusPending,
		Progress:        0,
		Message:         locale.Pick(ctx, "准备下载", "Preparing download"),
		StartTime:       time.Now(),
		ExecutionID:     strings.TrimSpace(executionID),
		OwnerUserID:     ownerUserID,
		SourceRequested: req.IncludeSource(),
		SourceURL:       sourceURL,
	}
	if task.SourceRequested {
		task.SourceStatus = DownloadStatusPending
	}
	// Keep cancellation tied to the HTTP request so cancelling a task closes the network body.
	// 将取消信号绑定到 HTTP 请求，确保取消任务时同时关闭网络请求。
	downloadCtx, cancel := context.WithCancel(locale.WithLocale(context.Background(), locale.FromContext(ctx)))
	task.cancel = cancel
	task.done = make(chan struct{})

	s.downloads[req.Version] = task
	result := cloneDownloadTask(task)
	s.downloadsMu.Unlock()

	// Start download in background / 在后台开始下载
	go s.runDownload(downloadCtx, task)

	return result, nil
}

// GetDownloadStatus returns the current download status for a version.
// GetDownloadStatus 返回某版本的当前下载状态。
func (s *Service) GetDownloadStatus(ctx context.Context, version string) (*DownloadTask, error) {
	s.downloadsMu.RLock()
	defer s.downloadsMu.RUnlock()

	task, ok := s.downloads[version]
	if !ok {
		return nil, ErrDownloadNotFound
	}

	return cloneDownloadTask(task), nil
}

// CancelDownload cancels an ongoing download.
// CancelDownload 取消正在进行的下载。
func (s *Service) CancelDownload(ctx context.Context, version string) (*DownloadTask, error) {
	version = strings.TrimSpace(version)
	if !packageVersionRegexp.MatchString(version) {
		return nil, ErrInvalidPackageVersion
	}

	s.downloadsMu.Lock()

	task, ok := s.downloads[version]
	if !ok {
		s.downloadsMu.Unlock()
		return nil, ErrDownloadNotFound
	}

	if task.Status != DownloadStatusDownloading && task.Status != DownloadStatusPending && task.Status != DownloadStatusCancelling {
		result := cloneDownloadTask(task)
		s.downloadsMu.Unlock()
		return result, nil // Already completed or failed / 已完成或失败
	}

	// Mark cancellation as in progress; only the downloader may publish cancelled after it stops.
	// 先标记为取消中，只有后台下载确认停止后才能对外报告 cancelled。
	task.Status = DownloadStatusCancelling
	task.Message = locale.Pick(ctx, "正在停止下载", "Stopping download")
	if task.cancel != nil {
		task.cancel()
	}
	done := task.done
	s.downloadsMu.Unlock()
	if done != nil {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			// Return cancelling instead of claiming the download has stopped.
			// 超时后仍返回 cancelling，不能假报已经停止。
		}
	}
	s.downloadsMu.RLock()
	defer s.downloadsMu.RUnlock()
	return cloneDownloadTask(task), nil
}

// ListDownloads returns all download tasks.
// ListDownloads 返回所有下载任务。
func (s *Service) ListDownloads(ctx context.Context) []*DownloadTask {
	s.downloadsMu.RLock()
	defer s.downloadsMu.RUnlock()

	tasks := make([]*DownloadTask, 0, len(s.downloads))
	for _, task := range s.downloads {
		tasks = append(tasks, cloneDownloadTask(task))
	}
	return tasks
}

// cloneDownloadTask returns a response-safe copy without internal cancellation handles.
// cloneDownloadTask 返回不包含内部取消句柄的响应副本。
func cloneDownloadTask(task *DownloadTask) *DownloadTask {
	if task == nil {
		return nil
	}
	result := *task
	result.cancel = nil
	result.done = nil
	return &result
}

// runDownload executes the download process.
// runDownload 执行下载过程。
func (s *Service) runDownload(ctx context.Context, task *DownloadTask) {
	defer func() {
		close(task.done)
		s.finishDownloadExecution(task)
	}()
	logger.InfoF(ctx, "Start downloading package: version=%s, mirror=%s", task.Version, task.Mirror)

	s.downloadsMu.Lock()
	if task.Status == DownloadStatusCancelling {
		now := time.Now()
		task.Status = DownloadStatusCancelled
		task.Message = locale.Pick(ctx, "下载已取消", "Download cancelled")
		task.EndTime = &now
		s.downloadsMu.Unlock()
		return
	}
	task.Status = DownloadStatusDownloading
	task.Message = locale.Pick(ctx, "正在下载", "Downloading")
	s.downloadsMu.Unlock()

	fileName := packageFileName(task.Version)
	if err := os.MkdirAll(s.packageDir, 0o755); err != nil {
		logger.ErrorF(ctx, "Failed to create package directory: version=%s, error=%v", task.Version, err)
		s.downloadsMu.Lock()
		now := time.Now()
		task.Status = DownloadStatusFailed
		task.Error = locale.Pick(ctx, fmt.Sprintf("创建安装包目录失败: %v", err), fmt.Sprintf("Failed to create package directory: %v", err))
		task.EndTime = &now
		s.downloadsMu.Unlock()
		return
	}
	// 下载临时文件放在 packageDir 下（隐藏 .tmp），与最终文件同挂载卷，避免 Docker 下跨设备 rename 失败。
	// Stage the download temp file in packageDir (hidden .tmp) on the same mount as finalPath to avoid Docker EXDEV on rename.
	tempPath, err := normalizePathInDir(s.packageDir, filepath.Join(s.packageDir, "."+fileName+".tmp"))
	if err != nil {
		logger.ErrorF(ctx, "Invalid temp download path: version=%s, error=%v", task.Version, err)
		s.downloadsMu.Lock()
		now := time.Now()
		task.Status = DownloadStatusFailed
		task.Error = ErrInvalidPackagePath.Error()
		task.EndTime = &now
		s.downloadsMu.Unlock()
		return
	}
	finalPath, err := normalizePathInDir(s.packageDir, filepath.Join(s.packageDir, fileName))
	if err != nil {
		logger.ErrorF(ctx, "Invalid download destination path: version=%s, error=%v", task.Version, err)
		s.downloadsMu.Lock()
		now := time.Now()
		task.Status = DownloadStatusFailed
		task.Error = ErrInvalidPackagePath.Error()
		task.EndTime = &now
		s.downloadsMu.Unlock()
		return
	}

	// Create a cancellable HTTP request so cancellation closes the active network operation.
	// 创建可取消的 HTTP 请求，确保取消时能停止当前网络操作。
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, task.DownloadURL, nil)
	if err != nil {
		s.markDownloadFailed(task, locale.Pick(ctx, fmt.Sprintf("创建请求失败: %v", err), fmt.Sprintf("Failed to create request: %v", err)), tempPath)
		return
	}
	resp, err := http.DefaultClient.Do(request)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			s.markDownloadCancelled(task, tempPath)
			return
		}
		logger.ErrorF(ctx, "Download request failed: version=%s, error=%v", task.Version, err)
		s.markDownloadFailed(task, fmt.Sprintf("Request failed: %v", err), tempPath)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		logger.ErrorF(ctx, "Download HTTP error: version=%s, status=%d", task.Version, resp.StatusCode)
		s.downloadsMu.Lock()
		now := time.Now()
		task.Status = DownloadStatusFailed
		task.Error = fmt.Sprintf("HTTP error: %d", resp.StatusCode)
		task.EndTime = &now
		s.downloadsMu.Unlock()
		return
	}

	// Get total size / 获取总大小
	s.downloadsMu.Lock()
	task.TotalBytes = resp.ContentLength
	s.downloadsMu.Unlock()

	// Create temp file / 创建临时文件
	out, err := os.Create(tempPath)
	if err != nil {
		s.downloadsMu.Lock()
		now := time.Now()
		task.Status = DownloadStatusFailed
		task.Error = locale.Pick(ctx, fmt.Sprintf("创建文件失败: %v", err), fmt.Sprintf("Failed to create file: %v", err))
		task.EndTime = &now
		s.downloadsMu.Unlock()
		return
	}
	defer out.Close()

	// Download with progress tracking / 带进度跟踪的下载
	buf := make([]byte, 32*1024) // 32KB buffer
	var downloaded int64
	lastUpdate := time.Now()
	var lastDownloaded int64

	for {
		select {
		case <-ctx.Done():
			s.markDownloadCancelled(task, tempPath)
			return
		default:
		}
		// Check if cancelled / 检查是否已取消
		s.downloadsMu.RLock()
		if task.Status == DownloadStatusCancelling || task.Status == DownloadStatusCancelled {
			s.downloadsMu.RUnlock()
			_ = out.Close()
			s.markDownloadCancelled(task, tempPath)
			return
		}
		s.downloadsMu.RUnlock()

		n, err := resp.Body.Read(buf)
		if n > 0 {
			if _, writeErr := out.Write(buf[:n]); writeErr != nil {
				s.downloadsMu.Lock()
				now := time.Now()
				task.Status = DownloadStatusFailed
				task.Error = locale.Pick(ctx, fmt.Sprintf("写入文件失败: %v", writeErr), fmt.Sprintf("Failed to write file: %v", writeErr))
				task.EndTime = &now
				s.downloadsMu.Unlock()
				os.Remove(tempPath)
				return
			}
			downloaded += int64(n)

			// Update progress every 500ms / 每 500ms 更新一次进度
			if time.Since(lastUpdate) > 500*time.Millisecond {
				s.downloadsMu.Lock()
				task.DownloadedBytes = downloaded
				if task.TotalBytes > 0 {
					task.Progress = int(downloaded * 100 / task.TotalBytes)
				}
				// Calculate speed / 计算速度
				elapsed := time.Since(lastUpdate).Seconds()
				if elapsed > 0 {
					task.Speed = int64(float64(downloaded-lastDownloaded) / elapsed)
				}
				task.Message = locale.Pick(ctx, "正在下载", fmt.Sprintf("Downloading: %d%%", task.Progress))
				s.downloadsMu.Unlock()

				lastUpdate = time.Now()
				lastDownloaded = downloaded
			}
		}

		if err == io.EOF {
			break
		}
		if err != nil {
			if errors.Is(err, context.Canceled) {
				s.markDownloadCancelled(task, tempPath)
				return
			}
			s.markDownloadFailed(task, locale.Pick(ctx, fmt.Sprintf("下载失败: %v", err), fmt.Sprintf("Download failed: %v", err)), tempPath)
			return
		}
	}

	// Close file before moving / 移动前关闭文件
	out.Close()

	// Move temp file to final location / 将临时文件移动到最终位置
	s.downloadsMu.RLock()
	cancelling := task.Status == DownloadStatusCancelling || ctx.Err() != nil
	s.downloadsMu.RUnlock()
	if cancelling {
		s.markDownloadCancelled(task, tempPath)
		return
	}
	if err := s.moveFileAtomic(tempPath, finalPath); err != nil {
		s.markDownloadFailed(task, locale.Pick(ctx, fmt.Sprintf("移动文件失败: %v", err), fmt.Sprintf("Failed to move file: %v", err)), tempPath)
		return
	}

	if connectorCount, extractErr := s.extractBundledConnectors(task.Version, finalPath); extractErr != nil {
		logger.WarnF(ctx, "[Installer] package downloaded but bundled connectors were not extracted: version=%s error=%v", task.Version, extractErr)
	} else if connectorCount > 0 {
		logger.InfoF(ctx, "[Installer] extracted %d bundled connectors from downloaded package version=%s", connectorCount, task.Version)
	}

	if task.SourceRequested {
		s.downloadsMu.Lock()
		task.SourceStatus = DownloadStatusDownloading
		task.Message = locale.Pick(ctx, "运行包下载完成，正在下载源码", "Runtime package downloaded; downloading source")
		s.downloadsMu.Unlock()
		checksum, sourceErr := s.downloadSourceArchive(ctx, task.Version, task.SourceURL, task)
		s.downloadsMu.Lock()
		if sourceErr != nil {
			task.SourceStatus = DownloadStatusFailed
			task.SourceError = sourceErr.Error()
			task.Message = locale.Pick(ctx, "运行包下载完成，源码下载失败", "Runtime package downloaded; source download failed")
		} else {
			task.SourceStatus = DownloadStatusCompleted
			task.SourceProgress = 100
			task.SourceChecksum = checksum
			task.Message = locale.Pick(ctx, "运行包和源码下载完成", "Runtime and source packages downloaded")
		}
		s.downloadsMu.Unlock()
	}

	// Mark the runtime package operation completed even when the optional source download failed.
	// 即使可选源码下载失败，运行包下载任务仍按成功完成。
	s.downloadsMu.Lock()
	if task.Status == DownloadStatusCancelling || ctx.Err() != nil {
		s.downloadsMu.Unlock()
		_ = os.Remove(finalPath)
		s.markDownloadCancelled(task, tempPath)
		return
	}
	now := time.Now()
	task.Status = DownloadStatusCompleted
	task.Progress = 100
	task.DownloadedBytes = downloaded
	if !task.SourceRequested {
		task.Message = locale.Pick(ctx, "下载完成", "Download completed")
	}
	task.EndTime = &now
	s.downloadsMu.Unlock()

	logger.InfoF(ctx, "Download completed: version=%s, size=%d bytes", task.Version, downloaded)
}

// downloadSourceArchive streams, validates, and atomically stores one source archive.
// downloadSourceArchive 流式下载、校验并原子保存一个源码包。
func (s *Service) downloadSourceArchive(ctx context.Context, version, sourceURL string, task *DownloadTask) (string, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, sourceURL, nil)
	if err != nil {
		return "", fmt.Errorf("create source request: %w", err)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return "", fmt.Errorf("download source package: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download source package: HTTP %d", response.StatusCode)
	}
	maxPackageSize := config.GetMaxPackageSize()
	if maxPackageSize > 0 && response.ContentLength > maxPackageSize {
		return "", ErrPackageTooLarge
	}
	if err := os.MkdirAll(s.packageDir, 0o755); err != nil {
		return "", fmt.Errorf("create package dir: %w", err)
	}
	tempFile, err := os.CreateTemp(s.packageDir, ".source-download-*.tmp")
	if err != nil {
		return "", fmt.Errorf("create source temp file: %w", err)
	}
	tempPath := tempFile.Name()
	defer func() {
		_ = tempFile.Close()
		_ = os.Remove(tempPath)
	}()
	if task != nil {
		s.downloadsMu.Lock()
		task.SourceTotal = response.ContentLength
		s.downloadsMu.Unlock()
	}
	buffer := make([]byte, 32*1024)
	var downloaded int64
	for {
		n, readErr := response.Body.Read(buffer)
		if n > 0 {
			if _, writeErr := tempFile.Write(buffer[:n]); writeErr != nil {
				return "", fmt.Errorf("write source package: %w", writeErr)
			}
			downloaded += int64(n)
			if maxPackageSize > 0 && downloaded > maxPackageSize {
				return "", ErrPackageTooLarge
			}
			if task != nil {
				s.downloadsMu.Lock()
				task.SourceBytes = downloaded
				if task.SourceTotal > 0 {
					task.SourceProgress = int(downloaded * 100 / task.SourceTotal)
				}
				s.downloadsMu.Unlock()
			}
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return "", fmt.Errorf("read source package: %w", readErr)
		}
	}
	if err := tempFile.Close(); err != nil {
		return "", fmt.Errorf("close source package: %w", err)
	}
	if err := validateSourceArchive(tempPath, version); err != nil {
		return "", err
	}
	checksum, err := calculateChecksum(tempPath)
	if err != nil {
		return "", err
	}
	destPath, err := normalizePathInDir(s.packageDir, filepath.Join(s.packageDir, sourcePackageFileName(version)))
	if err != nil {
		return "", ErrInvalidPackagePath
	}
	if err := moveFileAtomic(tempPath, destPath); err != nil {
		return "", fmt.Errorf("store source package: %w", err)
	}
	return checksum, nil
}

// finishDownloadExecution mirrors the actual downloader result to the shared execution record.
// finishDownloadExecution 将真实下载结果同步到公共执行记录。
func (s *Service) finishDownloadExecution(task *DownloadTask) {
	if s.executionService == nil || task == nil || strings.TrimSpace(task.ExecutionID) == "" {
		return
	}
	s.downloadsMu.RLock()
	status := task.Status
	progress := task.Progress
	errorMessage := task.Error
	s.downloadsMu.RUnlock()
	var target executionapp.Status
	switch status {
	case DownloadStatusCompleted:
		target = executionapp.StatusSucceeded
	case DownloadStatusCancelled:
		target = executionapp.StatusCancelled
	case DownloadStatusFailed:
		target = executionapp.StatusFailed
	default:
		return
	}
	item, err := s.executionService.Get(context.Background(), executionapp.Actor{UserID: task.OwnerUserID}, task.ExecutionID)
	if err != nil || item == nil || executionapp.IsTerminal(item.Status) {
		return
	}
	_ = s.executionService.Transition(context.Background(), task.ExecutionID, item.Status, target, map[string]any{
		"progress":      progress,
		"result_ref":    task.Version,
		"error_message": errorMessage,
		"cancellable":   false,
	})
}

// markDownloadCancelled publishes cancelled only after the worker has stopped and removes partial output.
// markDownloadCancelled 仅在工作协程停止后发布 cancelled，并清理未完成文件。
func (s *Service) markDownloadCancelled(task *DownloadTask, tempPath string) {
	_ = os.Remove(tempPath)
	s.downloadsMu.Lock()
	defer s.downloadsMu.Unlock()
	now := time.Now()
	task.Status = DownloadStatusCancelled
	task.Message = "Download cancelled"
	task.EndTime = &now
}

// markDownloadFailed records a failure and removes any partial output.
// markDownloadFailed 记录失败并清理未完成文件。
func (s *Service) markDownloadFailed(task *DownloadTask, message, tempPath string) {
	_ = os.Remove(tempPath)
	s.downloadsMu.Lock()
	defer s.downloadsMu.Unlock()
	if task.Status == DownloadStatusCancelled {
		return
	}
	now := time.Now()
	task.Status = DownloadStatusFailed
	task.Error = message
	task.EndTime = &now
}

// ==================== Precheck 预检查 ====================

// DefaultPrecheckPorts is the default list of ports to check for SeaTunnel installation
// DefaultPrecheckPorts 是 SeaTunnel 安装时默认检查的端口列表
var DefaultPrecheckPorts = []int{5801, 5802, 8080, 18080}

// precheckAgentMessage 从 Agent 预检 JSON 里取出 message；不是 JSON 时原样返回。
// precheckAgentMessage reads message from an Agent precheck JSON payload, or returns the raw text.
func precheckAgentMessage(output string) string {
	trimmed := strings.TrimSpace(output)
	if trimmed == "" {
		return ""
	}
	var payload struct {
		Message string `json:"message"`
		Error   string `json:"error"`
	}
	if err := json.Unmarshal([]byte(trimmed), &payload); err != nil {
		return trimmed
	}
	if strings.TrimSpace(payload.Message) != "" {
		return strings.TrimSpace(payload.Message)
	}
	return strings.TrimSpace(payload.Error)
}

func precheckPortOwnedByInstallDir(output string) bool {
	trimmed := strings.TrimSpace(output)
	if trimmed == "" {
		return false
	}
	var payload struct {
		Details map[string]string `json:"details"`
	}
	if err := json.Unmarshal([]byte(trimmed), &payload); err != nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(payload.Details["owned_by_install_dir"]), "true")
}

func (s *Service) checkPrecheckPort(ctx context.Context, agentID string, port int, ownedCandidates []ClusterOwnedPort) (available bool, owned bool) {
	if len(ownedCandidates) == 0 {
		success, _, err := s.agentManager.SendCommand(ctx, agentID, "check_port", map[string]string{
			"port": fmt.Sprintf("%d", port),
		})
		if err != nil || success {
			return false, false
		}
		return true, false
	}

	for _, candidate := range ownedCandidates {
		params := map[string]string{
			"port":        fmt.Sprintf("%d", port),
			"owned_kind":  candidate.Kind,
			"install_dir": candidate.InstallDir,
		}
		if candidate.Role != "" {
			params["role"] = candidate.Role
		}
		success, output, err := s.agentManager.SendCommand(ctx, agentID, "check_port", params)
		if err != nil {
			return false, false
		}
		if !success {
			return true, false
		}
		if precheckPortOwnedByInstallDir(output) {
			return false, true
		}
	}
	return false, false
}

func (s *Service) RunPrecheck(ctx context.Context, hostID uint, req *PrecheckRequest) (*PrecheckResult, error) {
	logger.InfoF(ctx, "Start precheck: host=%d", hostID)

	// Initialize result
	// 初始化结果
	result := &PrecheckResult{
		Items:         make([]PrecheckItem, 0),
		OverallStatus: CheckStatusPassed,
	}

	// Check 1: Agent is available
	// 检查 1：Agent 可用
	agentItem := PrecheckItem{
		Name:    "agent",
		Details: make(map[string]interface{}),
	}

	// Get host information
	// 获取主机信息
	if s.hostProvider == nil {
		agentItem.Status = CheckStatusFailed
		agentItem.Message = locale.Pick(ctx, "主机提供者未配置", "Host provider not configured")
		result.Items = append(result.Items, agentItem)
		result.OverallStatus = CheckStatusFailed
		result.Summary = locale.Pick(ctx, "预检查失败：主机提供者未配置", "Precheck failed: host provider not configured")
		return result, nil
	}

	hostInfo, err := s.hostProvider.GetHostByID(ctx, hostID)
	if err != nil {
		agentItem.Status = CheckStatusFailed
		agentItem.Message = locale.Pick(ctx, fmt.Sprintf("获取主机信息失败: %v", err), fmt.Sprintf("Failed to get host info: %v", err))
		result.Items = append(result.Items, agentItem)
		result.OverallStatus = CheckStatusFailed
		result.Summary = locale.Pick(ctx, "预检查失败：无法获取主机信息", "Precheck failed: cannot get host info")
		return result, nil
	}

	// Check agent status
	// 检查 Agent 状态
	if hostInfo.AgentStatus != "installed" {
		agentItem.Status = CheckStatusFailed
		agentItem.Message = locale.Pick(ctx, "Agent 未安装", "Agent is not installed")
		result.Items = append(result.Items, agentItem)
		result.OverallStatus = CheckStatusFailed
		result.Summary = locale.Pick(ctx, "预检查失败：Agent 未安装", "Precheck failed: Agent not installed")
		return result, nil
	}

	if !hostInfo.IsOnline(s.heartbeatTimeout) {
		agentItem.Status = CheckStatusFailed
		agentItem.Message = locale.Pick(ctx, "Agent 离线", "Agent is offline")
		result.Items = append(result.Items, agentItem)
		result.OverallStatus = CheckStatusFailed
		result.Summary = locale.Pick(ctx, "预检查失败：Agent 离线", "Precheck failed: Agent offline")
		return result, nil
	}

	agentItem.Status = CheckStatusPassed
	agentItem.Message = locale.Pick(ctx, "Agent 已安装且在线", "Agent is installed and online")
	result.Items = append(result.Items, agentItem)

	// Check if agentManager is available for sending commands
	// 检查 agentManager 是否可用于发送命令
	if s.agentManager == nil || hostInfo.AgentID == "" {
		// Cannot perform detailed checks, return with agent check only
		// 无法执行详细检查，仅返回 Agent 检查结果
		result.Summary = locale.Pick(ctx, "Agent 可用，但无法执行详细检查", "Agent is available, but cannot perform detailed checks")
		return result, nil
	}

	installDir := ""
	if req != nil {
		installDir = strings.TrimSpace(req.InstallDir)
	}
	if installDir == "" {
		installDir = "/opt/seatunnel"
	}

	var ports []int
	if req != nil {
		ports = req.Ports
	}
	if len(ports) == 0 {
		ports = DefaultPrecheckPorts
	}

	ownedCandidatesByPort := make(map[int][]ClusterOwnedPort)
	if req != nil && req.ClusterID > 0 && s.ownedPortsResolver != nil {
		candidates, resolveErr := s.ownedPortsResolver.ResolveClusterHostOwnedPorts(ctx, req.ClusterID, hostID, installDir)
		if resolveErr != nil {
			logger.WarnF(ctx, "Failed to resolve cluster owned ports for precheck: cluster=%d, host=%d, err=%v", req.ClusterID, hostID, resolveErr)
		} else {
			for _, candidate := range candidates {
				if candidate.Port > 0 {
					ownedCandidatesByPort[candidate.Port] = append(ownedCandidatesByPort[candidate.Port], candidate)
				}
			}
		}
	}

	portsItem := PrecheckItem{
		Name:    "ports",
		Details: make(map[string]interface{}),
	}
	portsItem.Details["ports_to_check"] = ports

	unavailablePorts := make([]int, 0)
	availablePorts := make([]int, 0)
	ownedPorts := make([]int, 0)

	for _, port := range ports {
		available, owned := s.checkPrecheckPort(ctx, hostInfo.AgentID, port, ownedCandidatesByPort[port])
		switch {
		case available:
			availablePorts = append(availablePorts, port)
		case owned:
			ownedPorts = append(ownedPorts, port)
		default:
			unavailablePorts = append(unavailablePorts, port)
		}
	}

	portsItem.Details["available_ports"] = availablePorts
	portsItem.Details["unavailable_ports"] = unavailablePorts
	if len(ownedPorts) > 0 {
		portsItem.Details["owned_ports"] = ownedPorts
	}

	if len(unavailablePorts) == 0 {
		portsItem.Status = CheckStatusPassed
		if len(ownedPorts) > 0 {
			portsItem.Message = locale.Pick(ctx, fmt.Sprintf("端口检查通过，本集群已占用端口: %v", ownedPorts), fmt.Sprintf("Port check passed; ports in use by this cluster: %v", ownedPorts))
		} else {
			portsItem.Message = locale.Pick(ctx, fmt.Sprintf("所有端口可用: %v", ports), fmt.Sprintf("All ports are available: %v", ports))
		}
	} else {
		portsItem.Status = CheckStatusFailed
		portsItem.Message = locale.Pick(ctx, fmt.Sprintf("端口被占用: %v", unavailablePorts), fmt.Sprintf("Ports in use: %v", unavailablePorts))
		result.OverallStatus = CheckStatusFailed
	}
	result.Items = append(result.Items, portsItem)

	dirItem := PrecheckItem{
		Name:    "disk",
		Details: make(map[string]interface{}),
	}
	dirItem.Details["install_dir"] = installDir

	params := map[string]string{
		"path": installDir,
	}
	// 目录不存在时不能直接判通过。解压会 MkdirAll，父目录没写权限会到这一步才爆
	// “mkdir /opt/seatunnel-3.0.0: permission denied”。预检要用 check_path_ready 提前拦住。
	// A missing directory is not automatically OK. Extraction calls MkdirAll, and a parent without write
	// permission only fails later as "mkdir /opt/seatunnel-3.0.0: permission denied". Precheck must use
	// check_path_ready and block first.
	success, output, err := s.agentManager.SendCommand(ctx, hostInfo.AgentID, "check_path_ready", params)
	if err != nil {
		dirItem.Status = CheckStatusFailed
		dirItem.Message = locale.Pick(ctx, fmt.Sprintf("检查目录失败: %v", err), fmt.Sprintf("Failed to check directory: %v", err))
		result.OverallStatus = CheckStatusFailed
	} else if success {
		dirItem.Status = CheckStatusPassed
		agentMessage := precheckAgentMessage(output)
		if strings.Contains(agentMessage, "can be created") {
			dirItem.Message = locale.Pick(ctx, fmt.Sprintf("目录 %s 将被创建", installDir), fmt.Sprintf("Directory %s will be created", installDir))
		} else {
			dirItem.Message = locale.Pick(ctx, fmt.Sprintf("目录 %s 可写", installDir), fmt.Sprintf("Directory %s is writable", installDir))
		}
	} else {
		reason := precheckAgentMessage(output)
		if reason == "" {
			reason = "parent directory is not writable"
		}
		dirItem.Status = CheckStatusFailed
		dirItem.Message = locale.Pick(ctx, fmt.Sprintf("目录 %s 无法创建: %s", installDir, reason), fmt.Sprintf("Directory %s cannot be created: %s", installDir, reason))
		dirItem.Details["agent_message"] = reason
		result.OverallStatus = CheckStatusFailed
	}
	result.Items = append(result.Items, dirItem)

	// Check 4: Java environment
	// 检查 4：Java 环境
	// Supported: Java 8, 11 for targets <3.1.0; Java 11+ for targets ≥3.1.0 (passed)
	// Below the required major: failed (blocking); other versions: warning
	// Not installed: failed
	// 支持：目标 <3.1.0 时 Java 8、11；目标 ≥3.1.0 时 Java 11+（通过）
	// 低于要求主版本：失败（阻断）；其他版本：警告（不阻塞）
	// 未安装：失败
	javaItem := PrecheckItem{
		Name:    "java",
		Details: make(map[string]interface{}),
	}
	targetVersion := ""
	if req != nil {
		targetVersion = req.TargetVersion
	}
	javaRequirement := seatunnel.JavaRequirementForVersion(targetVersion)
	minJavaMajor := javaRequirement.MinSupported
	javaItem.Details["supported_versions"] = javaRequirement.Recommended
	javaItem.Details["required_java"] = fmt.Sprintf("%d+", minJavaMajor)

	// 指定了节点 JDK 时只检查 <java_home>/bin/java（AC2），失败直接阻断并带上节点、路径与原因；
	// 未指定时下面的原有逻辑保持不变（AC6）。
	// With a node JDK specified only <java_home>/bin/java is checked (AC2) and failures block with the node, path
	// and reason; without one the original logic below is unchanged (AC6).
	javaHome := ""
	if req != nil {
		javaHome = req.JavaHome
	}
	if strings.TrimSpace(javaHome) != "" {
		s.runCustomJavaPrecheck(ctx, hostInfo, javaHome, targetVersion, &javaItem)
		if javaItem.Status == CheckStatusFailed {
			result.OverallStatus = CheckStatusFailed
		}
		result.Items = append(result.Items, javaItem)
		return s.finishPrecheckSummary(ctx, hostID, result), nil
	}

	// Check Java version via Agent command
	// 通过 Agent 命令检查 Java 版本
	javaParams := map[string]string{
		"sub_command": "check_java",
		// 显式为空：表示自动探测，中心化注入不会按节点记录覆盖。
		// Explicitly empty: auto detection; the central injection does not override it from node records.
		javaruntime.ParamJavaHome: "",
	}
	success, output, err = s.agentManager.SendCommand(ctx, hostInfo.AgentID, "check_java", javaParams)
	if err != nil {
		// Cannot check Java, treat as warning
		// 无法检查 Java，视为警告
		javaItem.Status = CheckStatusWarning
		javaItem.Message = locale.Pick(ctx, fmt.Sprintf("检查 Java 失败: %v", err), fmt.Sprintf("Failed to check Java: %v", err))
	} else if !success {
		javaItem.Status = CheckStatusFailed
		javaItem.Message = locale.Pick(ctx, fmt.Sprintf("Java 未安装。请安装 Java %d+。", minJavaMajor), fmt.Sprintf("Java is not installed. Please install Java %d+.", minJavaMajor))
		// Agent 检出具体版本但判失败（过低或 JDK 24+ 超上限）时采用其原始原因，
		// 避免把"版本不可用"误报成"未安装"。
		// When the Agent detected a concrete version but still failed (too old, or JDK 24+
		// above the ceiling), surface its reason instead of misreporting "not installed".
		if rt := javaruntime.Interpret("", success, output); rt != nil && rt.Version > 0 && rt.Message != "" {
			javaItem.Message = rt.Message
			javaItem.Details["detected_version"] = rt.Version
		}
		if output != "" {
			javaItem.Details["output"] = output
		}
		result.OverallStatus = CheckStatusFailed
	} else {
		// Java is installed, check version from output
		// Java 已安装，从输出检查版本
		// Output format expected: "java_version=8" or "java_version=11" etc.
		// 预期输出格式："java_version=8" 或 "java_version=11" 等
		javaItem.Details["output"] = output

		// Parse Java version from output
		// 从输出解析 Java 版本
		javaVersion := parseJavaVersionFromOutput(output)
		javaItem.Details["detected_version"] = javaVersion
		// 只补充探测到的路径供前端预填（AC1b / AC3），不影响原有判定（AC6）。
		// Only add the detected path for frontend prefill (AC1b / AC3); the original verdict is unchanged (AC6).
		if rt := javaruntime.Interpret("", success, output); rt.JavaHome != "" || rt.JavaBin != "" {
			javaItem.Details["java_home"] = rt.JavaHome
			javaItem.Details["java_bin"] = rt.JavaBin
			javaItem.Details["java_home_source"] = javaruntime.SourceDetected
		}

		switch javaruntime.StatusForTarget(javaVersion, targetVersion) {
		case javaruntime.StatusPassed:
			// 推荐集合内（legacy {8,11} / ≥3.1.0 {11,17}）判通过。
			// Inside the recommended set (legacy {8,11}, ≥3.1.0 {11,17}) passes.
			javaItem.Status = CheckStatusPassed
			javaItem.Message = locale.Pick(ctx, fmt.Sprintf("Java %d 已安装（支持）", javaVersion), fmt.Sprintf("Java %d is installed (supported)", javaVersion))
		case javaruntime.StatusFailed:
			javaItem.Status = CheckStatusFailed
			if javaVersion > javaRequirement.MaxSupported {
				// JDK 24+ 移除 Subject.getSubject（JEP 486），SeaTunnel 内嵌 Hadoop 启动必崩，必须阻断。
				// JDK 24+ removed Subject.getSubject (JEP 486), so SeaTunnel's embedded Hadoop always
				// crashes at startup and this must block.
				javaItem.Message = fmt.Sprintf("Java %d is installed but exceeds the maximum supported Java %d (JDK 24+ removed Subject.getSubject / JEP 486). Please use JDK 8, 11, 17 or 21. / Java %d 已安装，但超过最高支持版本 Java %d（JDK 24+ 移除 Subject.getSubject / JEP 486）。请改用 JDK 8 / 11 / 17 / 21。", javaVersion, javaRequirement.MaxSupported, javaVersion, javaRequirement.MaxSupported)
			} else {
				// 目标版本要求更高 JDK（如 ≥3.1.0 要求 11+），低于下限必失败。
				// The target requires a newer JDK (≥3.1.0 needs 11+); anything below must block.
				javaItem.Message = locale.Pick(ctx, fmt.Sprintf("Java %d 已安装，但 SeaTunnel %s 要求 Java %d+。", javaVersion, targetVersion, minJavaMajor), fmt.Sprintf("Java %d is installed but SeaTunnel %s requires Java %d+.", javaVersion, targetVersion, minJavaMajor))
			}
			result.OverallStatus = CheckStatusFailed
		case javaruntime.StatusWarning:
			javaItem.Status = CheckStatusWarning
			if javaVersion <= 0 {
				// Cannot determine version
				// 无法确定版本
				javaItem.Message = locale.Pick(ctx, "Java 已安装但无法确定版本", "Java is installed but version cannot be determined")
			} else {
				// 高于推荐上限或非推荐版本 - 警告但不阻塞
				// Above the recommended max or otherwise unrecommended - warning but not blocking
				javaItem.Message = locale.Pick(ctx, fmt.Sprintf("Java %d 已安装。推荐：Java %s。", javaVersion, javaRequirement.RecommendedText(" 或 ")), fmt.Sprintf("Java %d is installed. Recommended: Java %s.", javaVersion, javaRequirement.RecommendedText(" or ")))
			}
		}
	}
	result.Items = append(result.Items, javaItem)
	return s.finishPrecheckSummary(ctx, hostID, result), nil
}

// finishPrecheckSummary 汇总各检查项得到整体状态与摘要。
// finishPrecheckSummary aggregates the check items into the overall status and summary.
func (s *Service) finishPrecheckSummary(ctx context.Context, hostID uint, result *PrecheckResult) *PrecheckResult {
	// Set summary
	// 设置摘要
	passedCount := 0
	failedCount := 0
	warningCount := 0
	for _, item := range result.Items {
		switch item.Status {
		case CheckStatusPassed:
			passedCount++
		case CheckStatusFailed:
			failedCount++
		case CheckStatusWarning:
			warningCount++
		}
	}

	// 有失败优先 failed；无失败但有警告则整体为 warning，避免“全部就绪”掩盖 Java 版本告警。
	// Prefer failed when any item failed; otherwise elevate overall to warning so UI does not show "all ready".
	if failedCount > 0 {
		result.OverallStatus = CheckStatusFailed
	} else if warningCount > 0 {
		result.OverallStatus = CheckStatusWarning
	} else {
		result.OverallStatus = CheckStatusPassed
	}

	switch result.OverallStatus {
	case CheckStatusPassed:
		result.Summary = locale.Pick(ctx, fmt.Sprintf("所有检查通过（%d 通过）", passedCount), fmt.Sprintf("All checks passed (%d passed)", passedCount))
	case CheckStatusWarning:
		result.Summary = locale.Pick(ctx, fmt.Sprintf("预检查可继续但有警告：%d 通过，%d 警告", passedCount, warningCount), fmt.Sprintf("Checks ready with warnings: %d passed, %d warnings", passedCount, warningCount))
	default:
		result.Summary = locale.Pick(ctx, fmt.Sprintf("预检查失败：%d 通过，%d 失败，%d 警告", passedCount, failedCount, warningCount), fmt.Sprintf("Precheck failed: %d passed, %d failed, %d warnings", passedCount, failedCount, warningCount))
	}

	logger.InfoF(ctx, "Precheck completed: host=%d, status=%s", hostID, result.OverallStatus)
	return result
}

// runCustomJavaPrecheck 检查节点指定的 JDK：路径格式不合法、路径缺失、bin/java 不可执行或 Agent 不支持时失败；
// 8、11 通过，其他版本警告。details 记录实际检查的 java_home、java_bin、来源与版本（AC3）。
// runCustomJavaPrecheck checks the node's specified JDK: a malformed path, a missing path, a non-executable
// bin/java or an unsupported Agent fails; 8 and 11 pass, other versions warn. Details record the checked
// java_home, java_bin, source and version (AC3).
func (s *Service) runCustomJavaPrecheck(ctx context.Context, hostInfo *HostInfo, javaHome string, targetVersion string, item *PrecheckItem) {
	nodeName := strings.TrimSpace(hostInfo.Name)
	if nodeName == "" {
		nodeName = fmt.Sprintf("#%d", hostInfo.ID)
	}
	item.Details["java_home_source"] = javaruntime.SourceCustom
	item.Details["java_home"] = javaruntime.Normalize(javaHome)

	normalized, err := javaruntime.Validate(javaHome)
	if err != nil {
		item.Status = CheckStatusFailed
		item.Message = locale.Pick(ctx, fmt.Sprintf("节点 %s 的 JDK 路径不合法：%v", nodeName, err), fmt.Sprintf("Invalid JDK path on node %s: %v", nodeName, err))
		item.Details["error_reason"] = "invalid_path"
		return
	}

	success, output, sendErr := s.agentManager.SendCommand(ctx, hostInfo.AgentID, "check_java", javaruntime.CheckParams(normalized))
	if sendErr != nil {
		// 指定了路径却无法验证时必须阻断，避免装上后才发现 JDK 不可用。
		// A specified path that cannot be verified must block, so a broken JDK is not found only after install.
		item.Status = CheckStatusFailed
		item.Message = locale.Pick(ctx, fmt.Sprintf("节点 %s 无法检查 JDK %s：%v", nodeName, normalized, sendErr), fmt.Sprintf("Cannot check JDK %s on node %s: %v", normalized, nodeName, sendErr))
		item.Details["error_reason"] = "agent_unreachable"
		return
	}
	rt := javaruntime.Interpret(normalized, success, output)
	item.Details["java_home"] = rt.JavaHome
	item.Details["java_bin"] = rt.JavaBin
	item.Details["java_home_source"] = rt.Source
	item.Details["detected_version"] = rt.Version
	if rt.VersionString != "" {
		item.Details["version_string"] = rt.VersionString
	}
	if rt.Reason != "" {
		item.Details["error_reason"] = rt.Reason
	}
	// 目标版本感知的判定优先于通用矩阵：≥3.1.0 时低于 11 的 JDK 必须阻断，
	// 同时让 17+ 判通过而非"推荐 8 或 11"的方向性误导。
	// The target-aware verdict takes precedence over the generic matrix: on ≥3.1.0
	// a JDK below 11 must block, while 17+ passes instead of misleading "prefer 8 or 11".
	switch javaruntime.StatusForTarget(rt.Version, targetVersion) {
	case javaruntime.StatusPassed:
		item.Status = CheckStatusPassed
		item.Message = fmt.Sprintf("节点 %s 使用 JDK %s，Java %d（支持）/ Node %s uses JDK %s, Java %d (supported)", nodeName, rt.JavaBin, rt.Version, nodeName, rt.JavaBin, rt.Version)
	case javaruntime.StatusFailed:
		item.Status = CheckStatusFailed
		if rt.Version > javaruntime.MaxSupportedMajor(targetVersion) {
			// 高于支持上限（JDK 24+）与低于下限一样必须阻断，但文案方向不同。
			// Exceeding the supported ceiling (JDK 24+) blocks just like being below the floor,
			// but the wording differs.
			item.Message = fmt.Sprintf("节点 %s 的 Java %d 超过最高支持版本 %d（JDK 24+ 移除 Subject.getSubject / JEP 486，SeaTunnel 无法启动），请改用 JDK 8 / 11 / 17 / 21 / Node %s runs Java %d, above the maximum supported Java %d (JDK 24+ removed Subject.getSubject / JEP 486; SeaTunnel cannot start). Use JDK 8, 11, 17 or 21", nodeName, rt.Version, javaruntime.MaxSupportedMajor(targetVersion), nodeName, rt.Version, javaruntime.MaxSupportedMajor(targetVersion))
		} else {
			item.Message = locale.Pick(ctx, fmt.Sprintf("节点 %s 的 Java %d 低于 SeaTunnel %s 要求的 Java %d+", nodeName, rt.Version, targetVersion, javaruntime.MinSupportedMajor(targetVersion)), fmt.Sprintf("Node %s runs Java %d but SeaTunnel %s requires Java %d+", nodeName, rt.Version, targetVersion, javaruntime.MinSupportedMajor(targetVersion)))
		}
	default:
		recommended := seatunnel.JavaRequirementForVersion(targetVersion)
		item.Status = CheckStatusWarning
		item.Message = locale.Pick(ctx, fmt.Sprintf("节点 %s 使用 JDK %s，Java %d，推荐 %s", nodeName, rt.JavaBin, rt.Version, recommended.RecommendedText(" 或 ")), fmt.Sprintf("Node %s uses JDK %s, Java %d; Java %s is recommended", nodeName, rt.JavaBin, rt.Version, recommended.RecommendedText(" or ")))
	}
	// JDK 完全不可用（路径错误、执行失败、Agent 过旧）时保持阻断，不进入版本矩阵。
	// A JDK that is unusable at all (bad path, exec failure, old Agent) stays blocking
	// regardless of the version matrix.
	if rt.Status == javaruntime.StatusFailed {
		item.Status = CheckStatusFailed
		item.Message = rt.FailureMessage(nodeName)
	}
}

// ValidateRuntimeStorage validates checkpoint or IMAP storage reachability from selected hosts.
// ValidateRuntimeStorage 校验所选主机到 checkpoint 或 IMAP 存储的可达性。
func (s *Service) ValidateRuntimeStorage(ctx context.Context, req *RuntimeStorageValidationRequest) (*RuntimeStorageValidationResult, error) {
	if req == nil || len(req.HostIDs) == 0 {
		return nil, fmt.Errorf("host_ids is required")
	}
	if s.hostProvider == nil || s.agentManager == nil {
		return nil, fmt.Errorf("runtime storage validation is not configured")
	}

	result := &RuntimeStorageValidationResult{
		Success: true,
		Kind:    req.Kind,
		Warning: locale.Pick(ctx, "当前校验仅检查本地路径可用性或远程端点可达性，凭证与写入权限仍需运行时验证。", "Validation checks local path readiness or remote endpoint reachability only. Credentials and write permissions still need runtime verification."),
		Hosts:   make([]*RuntimeStorageValidationHostResult, 0, len(req.HostIDs)),
	}

	for _, hostID := range req.HostIDs {
		hostInfo, err := s.hostProvider.GetHostByID(ctx, hostID)
		hostName := fmt.Sprintf("host-%d", hostID)
		if hostInfo != nil && strings.TrimSpace(hostInfo.Name) != "" {
			hostName = strings.TrimSpace(hostInfo.Name)
		}
		if err != nil {
			result.Success = false
			result.Hosts = append(result.Hosts, &RuntimeStorageValidationHostResult{
				HostID:   hostID,
				HostName: hostName,
				Success:  false,
				Message:  fmt.Sprintf("failed to load host info: %v", err),
			})
			continue
		}
		if !hostInfo.IsOnline(2*time.Minute) || strings.TrimSpace(hostInfo.AgentID) == "" {
			result.Success = false
			result.Hosts = append(result.Hosts, &RuntimeStorageValidationHostResult{
				HostID:   hostID,
				HostName: hostName,
				Success:  false,
				Message:  "host agent is offline",
			})
			continue
		}

		var hostResult *RuntimeStorageValidationHostResult
		switch req.Kind {
		case RuntimeStorageValidationCheckpoint:
			hostResult = s.validateCheckpointStorageOnHost(ctx, hostInfo, req.Checkpoint)
		case RuntimeStorageValidationIMAP:
			hostResult = s.validateIMAPStorageOnHost(ctx, hostInfo, req.IMAP)
		default:
			return nil, fmt.Errorf("unsupported runtime storage validation kind: %s", req.Kind)
		}
		hostResult.HostID = hostID
		hostResult.HostName = hostName
		if !hostResult.Success {
			result.Success = false
		}
		result.Hosts = append(result.Hosts, hostResult)
	}

	return result, nil
}

func (s *Service) validateCheckpointStorageOnHost(ctx context.Context, host *HostInfo, cfg *CheckpointConfig) *RuntimeStorageValidationHostResult {
	if cfg == nil {
		return &RuntimeStorageValidationHostResult{Success: false, Message: "checkpoint config is required"}
	}
	switch cfg.StorageType {
	case CheckpointStorageLocalFile:
		return s.runPathReadyCheck(ctx, host.AgentID, strings.TrimSpace(cfg.Namespace))
	case CheckpointStorageHDFS:
		if result := s.validateRuntimeStorageLocalFiles(ctx, host.AgentID, map[string]string{
			"kerberos_keytab_file_path": cfg.KerberosKeytabFilePath,
			"hdfs_site_path":            cfg.HdfsSitePath,
		}); result != nil {
			return result
		}
		if cfg.HDFSHAEnabled {
			if strings.TrimSpace(cfg.HDFSNameServices) == "" {
				return &RuntimeStorageValidationHostResult{Success: false, Message: "hdfs_name_services is required for HDFS HA storage"}
			}
			return s.validateHDFSHAOnHost(ctx, host.AgentID, cfg.HDFSHANamenodes, cfg.HDFSNamenodeRPCAddress1, cfg.HDFSNamenodeRPCAddress2)
		}
		return s.runTCPCheck(ctx, host.AgentID, strings.TrimSpace(cfg.HDFSNameNodeHost), cfg.HDFSNameNodePort)
	case CheckpointStorageOSS, CheckpointStorageS3:
		return s.validateObjectStoreEndpoint(ctx, host.AgentID, cfg.StorageEndpoint, cfg.StorageBucket)
	default:
		return &RuntimeStorageValidationHostResult{Success: false, Message: fmt.Sprintf("unsupported checkpoint storage type: %s", cfg.StorageType)}
	}
}

func (s *Service) validateIMAPStorageOnHost(ctx context.Context, host *HostInfo, cfg *IMAPConfig) *RuntimeStorageValidationHostResult {
	if cfg == nil {
		return &RuntimeStorageValidationHostResult{Success: false, Message: "imap config is required"}
	}
	switch cfg.StorageType {
	case IMAPStorageDisabled:
		return &RuntimeStorageValidationHostResult{
			Success: true,
			Message: "IMAP uses in-memory mode; no external storage validation required",
			Details: map[string]string{"mode": "disabled"},
		}
	case IMAPStorageLocalFile:
		return s.runPathReadyCheck(ctx, host.AgentID, strings.TrimSpace(cfg.Namespace))
	case IMAPStorageHDFS:
		if result := s.validateRuntimeStorageLocalFiles(ctx, host.AgentID, map[string]string{
			"kerberos_keytab_file_path": cfg.KerberosKeytabFilePath,
			"hdfs_site_path":            cfg.HdfsSitePath,
		}); result != nil {
			return result
		}
		if cfg.HDFSHAEnabled {
			if strings.TrimSpace(cfg.HDFSNameServices) == "" {
				return &RuntimeStorageValidationHostResult{Success: false, Message: "hdfs_name_services is required for HDFS HA storage"}
			}
			return s.validateHDFSHAOnHost(ctx, host.AgentID, cfg.HDFSHANamenodes, cfg.HDFSNamenodeRPCAddress1, cfg.HDFSNamenodeRPCAddress2)
		}
		return s.runTCPCheck(ctx, host.AgentID, strings.TrimSpace(cfg.HDFSNameNodeHost), cfg.HDFSNameNodePort)
	case IMAPStorageOSS, IMAPStorageS3:
		return s.validateObjectStoreEndpoint(ctx, host.AgentID, cfg.StorageEndpoint, cfg.StorageBucket)
	default:
		return &RuntimeStorageValidationHostResult{Success: false, Message: fmt.Sprintf("unsupported imap storage type: %s", cfg.StorageType)}
	}
}

func (s *Service) validateRuntimeStorageLocalFiles(ctx context.Context, agentID string, paths map[string]string) *RuntimeStorageValidationHostResult {
	keys := make([]string, 0, len(paths))
	for key := range paths {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		path := strings.TrimSpace(paths[key])
		if path == "" {
			continue
		}
		success, output, err := s.agentManager.SendCommand(ctx, agentID, "stat_path", map[string]string{"path": path})
		if err != nil || !success {
			message := strings.TrimSpace(output)
			if err != nil {
				message = err.Error()
			}
			return &RuntimeStorageValidationHostResult{Success: false, Message: fmt.Sprintf("%s check failed for %s: %s", key, path, message)}
		}
		var parsed struct {
			Details map[string]string `json:"details"`
		}
		if json.Unmarshal([]byte(strings.TrimSpace(output)), &parsed) != nil || parsed.Details["exists"] != "true" || parsed.Details["is_dir"] == "true" {
			return &RuntimeStorageValidationHostResult{Success: false, Message: fmt.Sprintf("%s does not exist or is not a readable file: %s", key, path)}
		}
	}
	return nil
}

func (s *Service) validateHDFSHAOnHost(ctx context.Context, agentID string, rawNamenodes string, addr1, addr2 string) *RuntimeStorageValidationHostResult {
	endpoints, err := seatunnel.ResolveHDFSHARPCAddresses(rawNamenodes, addr1, addr2)
	if err != nil {
		return &RuntimeStorageValidationHostResult{Success: false, Message: err.Error()}
	}
	details := map[string]string{}
	allSuccess := true
	messages := make([]string, 0, len(endpoints))
	for idx, endpoint := range endpoints {
		host, port := splitHostPortWithDefault(endpoint.Address, 8020)
		result := s.runTCPCheck(ctx, agentID, host, port)
		key := fmt.Sprintf("namenode_%d", idx+1)
		details[key] = endpoint.Address
		details[fmt.Sprintf("%s_alias", key)] = endpoint.Name
		if !result.Success {
			allSuccess = false
		}
		messages = append(messages, result.Message)
		for k, v := range result.Details {
			details[fmt.Sprintf("%s_%s", key, k)] = v
		}
	}
	return &RuntimeStorageValidationHostResult{
		Success: allSuccess,
		Message: strings.Join(messages, "; "),
		Details: details,
	}
}

func (s *Service) validateObjectStoreEndpoint(ctx context.Context, agentID, endpoint, bucket string) *RuntimeStorageValidationHostResult {
	host, port := parseEndpointHostPort(endpoint, 443)
	result := s.runTCPCheck(ctx, agentID, host, port)
	if result.Details == nil {
		result.Details = map[string]string{}
	}
	if strings.TrimSpace(bucket) != "" {
		result.Details["bucket"] = strings.TrimSpace(bucket)
	}
	return result
}

func (s *Service) runPathReadyCheck(ctx context.Context, agentID, path string) *RuntimeStorageValidationHostResult {
	if strings.TrimSpace(path) == "" {
		return &RuntimeStorageValidationHostResult{Success: false, Message: "path is required"}
	}
	success, output, err := s.agentManager.SendCommand(ctx, agentID, "check_path_ready", map[string]string{"path": path})
	if err != nil {
		return &RuntimeStorageValidationHostResult{Success: false, Message: err.Error()}
	}
	return runtimeStorageHostResultFromCommandOutput(success, output)
}

func (s *Service) runTCPCheck(ctx context.Context, agentID, host string, port int) *RuntimeStorageValidationHostResult {
	if strings.TrimSpace(host) == "" || port <= 0 {
		return &RuntimeStorageValidationHostResult{Success: false, Message: "host and port are required"}
	}
	success, output, err := s.agentManager.SendCommand(ctx, agentID, "check_tcp", map[string]string{
		"host": host,
		"port": strconv.Itoa(port),
	})
	if err != nil {
		return &RuntimeStorageValidationHostResult{Success: false, Message: err.Error()}
	}
	return runtimeStorageHostResultFromCommandOutput(success, output)
}

func runtimeStorageHostResultFromCommandOutput(success bool, output string) *RuntimeStorageValidationHostResult {
	trimmed := strings.TrimSpace(output)
	if trimmed == "" {
		return &RuntimeStorageValidationHostResult{Success: success, Message: ""}
	}
	var parsed struct {
		Success bool              `json:"success"`
		Message string            `json:"message"`
		Details map[string]string `json:"details"`
	}
	if err := json.Unmarshal([]byte(trimmed), &parsed); err == nil && parsed.Message != "" {
		return &RuntimeStorageValidationHostResult{
			Success: parsed.Success,
			Message: parsed.Message,
			Details: parsed.Details,
		}
	}
	return &RuntimeStorageValidationHostResult{
		Success: success,
		Message: trimmed,
	}
}

func parseEndpointHostPort(raw string, defaultPort int) (string, int) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", 0
	}
	if strings.Contains(trimmed, "://") {
		if u, err := url.Parse(trimmed); err == nil {
			host := u.Hostname()
			port := defaultPort
			if parsed := u.Port(); parsed != "" {
				if p, convErr := strconv.Atoi(parsed); convErr == nil {
					port = p
				}
			} else if strings.EqualFold(u.Scheme, "http") {
				port = 80
			}
			return host, port
		}
	}
	return splitHostPortWithDefault(trimmed, defaultPort)
}

func splitHostPortWithDefault(raw string, defaultPort int) (string, int) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", 0
	}
	if strings.Count(trimmed, ":") == 1 && !strings.Contains(trimmed, "]") {
		host, portStr, err := net.SplitHostPort(trimmed)
		if err == nil {
			if port, convErr := strconv.Atoi(portStr); convErr == nil {
				return host, port
			}
		}
	}
	if strings.HasPrefix(trimmed, "[") {
		if host, portStr, err := net.SplitHostPort(trimmed); err == nil {
			if port, convErr := strconv.Atoi(portStr); convErr == nil {
				return strings.Trim(host, "[]"), port
			}
		}
	}
	return trimmed, defaultPort
}

// javaCheckResponse represents the JSON response from Agent's check_java command
// javaCheckResponse 表示 Agent check_java 命令的 JSON 响应
type javaCheckResponse struct {
	Success bool              `json:"success"`
	Message string            `json:"message"`
	Details map[string]string `json:"details"`
}

// parseJavaVersionFromOutput parses Java major version from command output.
// parseJavaVersionFromOutput 从命令输出解析 Java 主版本号。
// Expected formats: JSON from Agent, "java_version=8", "8", "1.8.0_xxx", "11.0.x", etc.
// 预期格式：Agent 返回的 JSON、"java_version=8"、"8"、"1.8.0_xxx"、"11.0.x" 等
func parseJavaVersionFromOutput(output string) int {
	output = strings.TrimSpace(output)

	// Try to parse JSON response from Agent
	// 尝试解析 Agent 返回的 JSON 响应
	if strings.HasPrefix(output, "{") {
		var resp javaCheckResponse
		if err := json.Unmarshal([]byte(output), &resp); err == nil {
			// Try to get version from details.installed_version
			// 尝试从 details.installed_version 获取版本
			if versionStr, ok := resp.Details["installed_version"]; ok {
				var version int
				fmt.Sscanf(versionStr, "%d", &version)
				if version > 0 {
					return version
				}
			}
		}
	}

	// Try to parse "java_version=X" format
	// 尝试解析 "java_version=X" 格式
	if strings.Contains(output, "java_version=") {
		parts := strings.Split(output, "java_version=")
		if len(parts) >= 2 {
			versionStr := strings.TrimSpace(parts[1])
			// Take first number
			// 取第一个数字
			versionStr = strings.Split(versionStr, "\n")[0]
			versionStr = strings.Split(versionStr, " ")[0]
			var version int
			fmt.Sscanf(versionStr, "%d", &version)
			if version > 0 {
				return version
			}
		}
	}

	// Try to parse "1.8.0_xxx" format (Java 8)
	// 尝试解析 "1.8.0_xxx" 格式（Java 8）
	if strings.HasPrefix(output, "1.") {
		parts := strings.Split(output, ".")
		if len(parts) >= 2 {
			var version int
			fmt.Sscanf(parts[1], "%d", &version)
			if version > 0 {
				return version
			}
		}
	}

	// Try to parse "11.0.x" or just "11" format (Java 9+)
	// 尝试解析 "11.0.x" 或 "11" 格式（Java 9+）
	parts := strings.Split(output, ".")
	if len(parts) >= 1 {
		var version int
		fmt.Sscanf(parts[0], "%d", &version)
		if version > 0 {
			return version
		}
	}

	return 0
}

// ==================== Installation 安装 ====================

// StartInstallation starts a new installation.
// StartInstallation 开始新的安装。
func (s *Service) StartInstallation(ctx context.Context, req *InstallationRequest) (*InstallationStatus, error) {
	if req.InstallMode == "" {
		req.InstallMode = InstallModeOnline
	}
	javaHome, err := javaruntime.Validate(req.JavaHome)
	if err != nil {
		return nil, err
	}
	req.JavaHome = javaHome

	s.resolveInstallationJVM(ctx, req)
	s.resolveMemberAddresses(ctx, req)

	if err := s.preflightInstallationRuntimeStorage(ctx, req); err != nil {
		return nil, err
	}

	s.installMu.Lock()
	defer s.installMu.Unlock()

	// Check if installation is already in progress / 检查是否已有安装正在进行
	if existing, ok := s.installations[req.HostID]; ok {
		if existing.Status == StepStatusRunning {
			return nil, ErrInstallationInProgress
		}
	}

	// Create new installation status / 创建新的安装状态
	status := &InstallationStatus{
		ID:          uuid.New().String(),
		HostID:      req.HostID,
		ClusterID:   strings.TrimSpace(req.ClusterID),
		Status:      StepStatusRunning,
		CurrentStep: InstallStepDownload,
		Steps:       createInitialSteps(),
		Progress:    0,
		Message:     locale.Pick(ctx, "安装已开始", "Installation started"),
		StartTime:   time.Now(),
	}

	s.installations[req.HostID] = status

	// Start installation in background / 在后台开始安装
	go s.runInstallation(locale.WithLocale(context.Background(), locale.FromContext(ctx)), req, status)

	return status, nil
}

func (s *Service) preflightInstallationRuntimeStorage(ctx context.Context, req *InstallationRequest) error {
	if s.hostProvider == nil || s.agentManager == nil || req == nil {
		return nil
	}
	hostID64, err := strconv.ParseUint(strings.TrimSpace(req.HostID), 10, 64)
	if err != nil || hostID64 == 0 {
		return nil
	}
	hostID := uint(hostID64)
	failures := make([]string, 0, 2)
	if strings.TrimSpace(req.InstallDir) != "" {
		if hostInfo, err := s.hostProvider.GetHostByID(ctx, hostID); err == nil && hostInfo != nil && strings.TrimSpace(hostInfo.AgentID) != "" {
			if result := s.runPathReadyCheck(ctx, hostInfo.AgentID, strings.TrimSpace(req.InstallDir)); result != nil && !result.Success {
				return fmt.Errorf("%w: %s", ErrInstallationPathNotReady, result.Message)
			}
		}
	}
	if path := strings.TrimSpace(req.AgentPackagePath); path != "" {
		hostInfo, err := s.hostProvider.GetHostByID(ctx, hostID)
		if err != nil || hostInfo == nil || strings.TrimSpace(hostInfo.AgentID) == "" {
			return fmt.Errorf("%w: %s", ErrInvalidPackagePath, locale.Pick(ctx, "无法确认 Agent 在线状态", "unable to confirm agent online status"))
		}
		success, output, err := s.agentManager.SendCommand(ctx, hostInfo.AgentID, "stat_path", map[string]string{"path": path})
		exists := false
		var parsed struct {
			Details map[string]string `json:"details"`
		}
		if json.Unmarshal([]byte(strings.TrimSpace(output)), &parsed) == nil {
			exists = parsed.Details["exists"] == "true"
		}
		if err != nil || !success || !exists {
			return fmt.Errorf("%w: %s", ErrInvalidPackagePath, locale.Pick(ctx, "Agent 侧安装包路径不存在或不可读", "agent-side package path does not exist or is not readable")+": "+path)
		}
	}
	if req.Checkpoint != nil {
		result, err := s.ValidateRuntimeStorage(ctx, &RuntimeStorageValidationRequest{
			HostIDs: []uint{hostID}, Kind: RuntimeStorageValidationCheckpoint, Checkpoint: req.Checkpoint,
		})
		if err != nil {
			failures = append(failures, err.Error())
		} else if result != nil && !result.Success {
			for _, host := range result.Hosts {
				failures = append(failures, locale.Pick(ctx, "Checkpoint 存储不可用", "Checkpoint storage is not ready")+": "+host.Message)
			}
		}
	}
	if req.IMAP != nil {
		result, err := s.ValidateRuntimeStorage(ctx, &RuntimeStorageValidationRequest{
			HostIDs: []uint{hostID}, Kind: RuntimeStorageValidationIMAP, IMAP: req.IMAP,
		})
		if err != nil {
			failures = append(failures, err.Error())
		} else if result != nil && !result.Success {
			for _, host := range result.Hosts {
				failures = append(failures, locale.Pick(ctx, "IMAP 存储不可用", "IMAP storage is not ready")+": "+host.Message)
			}
		}
	}
	if len(failures) > 0 {
		return fmt.Errorf("%w: %s", ErrRuntimeStorageNotReady, strings.Join(failures, "; "))
	}
	return nil
}

func (s *Service) resolveInstallationJVM(ctx context.Context, req *InstallationRequest) {
	if s == nil || req == nil || req.JVM != nil || s.nodeJVMResolver == nil {
		return
	}
	if strings.TrimSpace(req.ClusterID) == "" || strings.TrimSpace(req.HostID) == "" || strings.TrimSpace(string(req.NodeRole)) == "" {
		return
	}

	clusterID, err := strconv.ParseUint(strings.TrimSpace(req.ClusterID), 10, 64)
	if err != nil {
		return
	}
	hostID, err := strconv.ParseUint(strings.TrimSpace(req.HostID), 10, 64)
	if err != nil {
		return
	}

	resolved, err := s.nodeJVMResolver.ResolveNodeJVMByClusterAndHostAndRole(ctx, uint(clusterID), uint(hostID), string(req.NodeRole))
	if err != nil {
		logger.WarnF(ctx, "[Installer] failed to resolve node JVM config: cluster=%d, host=%d, role=%s, err=%v", clusterID, hostID, req.NodeRole, err)
		return
	}
	if resolved == nil {
		return
	}

	req.JVM = resolved
	logger.InfoF(ctx, "[Installer] resolved node JVM config for installation: cluster=%d, host=%d, role=%s", clusterID, hostID, req.NodeRole)
}

// resolveMemberAddresses fills master/worker addresses the caller left empty from the
// cluster's registered nodes (plus the target host). Without this, the agent falls back to
// 127.0.0.1 in hazelcast member-list and every node forms a single-node cluster (split brain).
// resolveMemberAddresses 在调用方未传 master/worker 地址时，按集群已登记节点（含目标主机）
// 兜底组装；否则 agent 端 member-list 回退为 127.0.0.1，多节点各自成单点集群（脑裂）。
func (s *Service) resolveMemberAddresses(ctx context.Context, req *InstallationRequest) {
	if s == nil || req == nil || s.nodeAddressesResolver == nil {
		return
	}
	if len(req.MasterAddresses) > 0 && len(req.WorkerAddresses) > 0 {
		return
	}
	clusterID, err := strconv.ParseUint(strings.TrimSpace(req.ClusterID), 10, 64)
	if err != nil || clusterID == 0 {
		return
	}
	nodes, err := s.nodeAddressesResolver.ResolveClusterNodeAddresses(ctx, uint(clusterID))
	if err != nil {
		logger.WarnF(ctx, "[Installer] failed to resolve cluster node addresses: cluster=%d, err=%v", clusterID, err)
		return
	}

	separated := req.DeploymentMode == DeploymentModeSeparated
	mode := string(req.DeploymentMode)
	masters, workers := []string{}, []string{}
	seenMasters, seenWorkers := map[string]struct{}{}, map[string]struct{}{}
	add := func(role string, ip string, port int) {
		ip = strings.TrimSpace(ip)
		if ip == "" {
			return
		}
		if port <= 0 {
			port = clustermembers.DefaultPort(mode, role)
		}
		address := clustermembers.FormatAddress(ip, port)
		if separated && role == string(NodeRoleWorker) {
			if _, ok := seenWorkers[address]; !ok {
				seenWorkers[address] = struct{}{}
				workers = append(workers, address)
			}
			return
		}
		if _, ok := seenMasters[address]; !ok {
			seenMasters[address] = struct{}{}
			masters = append(masters, address)
		}
	}

	// 目标节点可能尚未登记为集群节点，先取主机表 IP 补入。
	// The target node may not be registered as a cluster node yet; seed its host IP first.
	if hostID, err := strconv.ParseUint(strings.TrimSpace(req.HostID), 10, 64); err == nil && s.hostProvider != nil {
		if host, herr := s.hostProvider.GetHostByID(ctx, uint(hostID)); herr == nil && host != nil {
			port := req.ClusterPort
			if separated && string(req.NodeRole) == string(NodeRoleWorker) {
				port = req.WorkerPort
			}
			add(string(req.NodeRole), host.IPAddress, port)
		}
	}
	for _, node := range nodes {
		add(node.Role, node.HostIP, node.HazelcastPort)
	}
	if len(req.MasterAddresses) == 0 {
		clustermembers.SortAddresses(masters)
		req.MasterAddresses = masters
	}
	if len(req.WorkerAddresses) == 0 {
		clustermembers.SortAddresses(workers)
		req.WorkerAddresses = workers
	}
}

// GetInstallationStatus returns the current installation status.
// GetInstallationStatus 返回当前安装状态。
func (s *Service) GetInstallationStatus(ctx context.Context, hostID uint) (*InstallationStatus, error) {
	s.installMu.RLock()
	defer s.installMu.RUnlock()

	hostIDStr := fmt.Sprintf("%d", hostID)
	status, ok := s.installations[hostIDStr]
	if !ok {
		return nil, ErrInstallationNotFound
	}

	return status, nil
}

// GetInstallationStatusSnapshot 在锁内深拷贝主机的安装状态，供后台编排器轮询时读取，避免与安装协程并发读写同一对象。
// GetInstallationStatusSnapshot deep-copies a host's installation status under the lock so background
// orchestrators can poll it without racing the installation goroutine on the shared object.
func (s *Service) GetInstallationStatusSnapshot(ctx context.Context, hostID uint) (*InstallationStatus, error) {
	s.installMu.RLock()
	defer s.installMu.RUnlock()

	status, ok := s.installations[fmt.Sprintf("%d", hostID)]
	if !ok || status == nil {
		return nil, ErrInstallationNotFound
	}
	snapshot := *status
	snapshot.Steps = append([]StepInfo(nil), status.Steps...)
	snapshot.Warnings = append([]string(nil), status.Warnings...)
	if status.EndTime != nil {
		endTime := *status.EndTime
		snapshot.EndTime = &endTime
	}
	return &snapshot, nil
}

// RetryStep retries a failed installation step.
// RetryStep 重试失败的安装步骤。
func (s *Service) RetryStep(ctx context.Context, hostID uint, step string) (*InstallationStatus, error) {
	s.installMu.Lock()
	defer s.installMu.Unlock()

	hostIDStr := fmt.Sprintf("%d", hostID)
	status, ok := s.installations[hostIDStr]
	if !ok {
		return nil, ErrInstallationNotFound
	}

	// Find and reset the step / 找到并重置步骤
	for i := range status.Steps {
		if status.Steps[i].Name == step {
			status.Steps[i].Status = StepStatusPending
			status.Steps[i].Error = ""
			break
		}
	}

	status.Status = StepStatusRunning
	status.Error = ""

	// TODO: Resume installation from the failed step
	// TODO: 从失败的步骤恢复安装

	return status, nil
}

// CancelInstallation cancels an ongoing installation.
// CancelInstallation 取消正在进行的安装。
func (s *Service) CancelInstallation(ctx context.Context, hostID uint) (*InstallationStatus, error) {
	s.installMu.Lock()
	defer s.installMu.Unlock()

	hostIDStr := fmt.Sprintf("%d", hostID)
	status, ok := s.installations[hostIDStr]
	if !ok {
		return nil, ErrInstallationNotFound
	}

	// TODO: Send cancel command to Agent
	// TODO: 向 Agent 发送取消命令

	now := time.Now()
	status.Status = StepStatusFailed
	status.Message = locale.Pick(ctx, "安装已取消", "Installation cancelled")
	status.EndTime = &now

	return status, nil
}

// runInstallation runs the installation process via Agent gRPC.
// runInstallation 通过 Agent gRPC 运行安装过程。
func (s *Service) runInstallation(ctx context.Context, req *InstallationRequest, status *InstallationStatus) {
	logger.InfoF(ctx, "Start installation: host=%s, version=%s, mode=%s", req.HostID, req.Version, req.InstallMode)

	// Check if agent manager is available
	// 检查 Agent 管理器是否可用
	if s.agentManager == nil {
		logger.ErrorF(ctx, "Agent manager not available")
		s.installMu.Lock()
		now := time.Now()
		status.Status = StepStatusFailed
		status.Error = "Agent manager not available"
		status.EndTime = &now
		s.installMu.Unlock()
		return
	}

	// Get agent connection for the host
	// 获取主机的 Agent 连接
	hostID, err := parseHostID(req.HostID)
	if err != nil {
		logger.ErrorF(ctx, "Invalid host ID: %s", req.HostID)
		s.installMu.Lock()
		now := time.Now()
		status.Status = StepStatusFailed
		status.Error = fmt.Sprintf("Invalid host ID: %v", err)
		status.EndTime = &now
		s.installMu.Unlock()
		return
	}

	agentID, connected := s.agentManager.GetAgentByHostID(hostID)
	if !connected || agentID == "" {
		// Agent not connected, return error
		// Agent 未连接，返回错误
		logger.ErrorF(ctx, "Agent not connected: host=%d", hostID)
		s.installMu.Lock()
		now := time.Now()
		status.Status = StepStatusFailed
		status.Error = "Host agent not connected"
		status.EndTime = &now
		s.installMu.Unlock()
		return
	}

	logger.DebugF(ctx, "Connected to Agent: host=%d, agent=%s", hostID, agentID)

	// For online/offline mode, resolve package on Control Plane and transfer to Agent
	// 对于在线/离线模式，先在 Control Plane 上确定安装包并传输到 Agent
	var localPackagePath string

	if req.InstallMode == InstallModeOnline {
		localPackagePath = filepath.Join(s.packageDir, packageFileName(req.Version))

		if _, err := os.Stat(localPackagePath); os.IsNotExist(err) {
			// Package not found locally, need to download first
			// 本地未找到安装包，需要先下载
			logger.InfoF(ctx, "Package not found locally, starting download: version=%s", req.Version)

			s.installMu.Lock()
			status.Message = "Downloading package to Control Plane..."
			s.installMu.Unlock()

			// Start download task
			// 启动下载任务
			mirror := req.Mirror
			if mirror == "" {
				mirror = MirrorAliyun
			}
			task, err := s.StartDownload(ctx, &DownloadRequest{
				Version: req.Version,
				Mirror:  mirror,
			})
			if err != nil && err != ErrDownloadInProgress {
				logger.ErrorF(ctx, "Failed to start download: %v", err)
				s.installMu.Lock()
				now := time.Now()
				status.Status = StepStatusFailed
				status.Error = fmt.Sprintf("Failed to download package: %v", err)
				status.EndTime = &now
				s.installMu.Unlock()
				return
			}

			// Wait for download to complete
			// 等待下载完成（GetDownloadStatus 按 version 查 map，勿用 task.ID）
			for {
				task, err = s.GetDownloadStatus(ctx, task.Version)
				if err != nil {
					logger.ErrorF(ctx, "Failed to get download status: %v", err)
					s.installMu.Lock()
					now := time.Now()
					status.Status = StepStatusFailed
					status.Error = fmt.Sprintf("Failed to get download status: %v", err)
					status.EndTime = &now
					s.installMu.Unlock()
					return
				}

				if task.Status == DownloadStatusCompleted {
					logger.InfoF(ctx, "Package download completed: version=%s", req.Version)
					break
				}

				if task.Status == DownloadStatusFailed {
					logger.ErrorF(ctx, "Package download failed: %s", task.Error)
					s.installMu.Lock()
					now := time.Now()
					status.Status = StepStatusFailed
					status.Error = fmt.Sprintf("Package download failed: %s", task.Error)
					status.EndTime = &now
					s.installMu.Unlock()
					return
				}

				s.installMu.Lock()
				status.Message = locale.Pick(ctx, fmt.Sprintf("正在下载安装包... %d%%", task.Progress), fmt.Sprintf("Downloading package... %d%%", task.Progress))
				s.installMu.Unlock()

				time.Sleep(1 * time.Second)
			}
		} else {
			logger.InfoF(ctx, "Using existing local package: %s", localPackagePath)
		}
	}

	if req.InstallMode == InstallModeOffline {
		localPackagePath, err = s.resolveOfflinePackagePath(req)
		if err != nil {
			s.installMu.Lock()
			now := time.Now()
			status.Status = StepStatusFailed
			status.Error = err.Error()
			status.EndTime = &now
			s.installMu.Unlock()
			return
		}

		if _, err := os.Stat(localPackagePath); err != nil {
			logger.ErrorF(ctx, "Offline package not found: %s", localPackagePath)
			s.installMu.Lock()
			now := time.Now()
			status.Status = StepStatusFailed
			status.Error = fmt.Sprintf("Offline package not found: %s", localPackagePath)
			status.EndTime = &now
			s.installMu.Unlock()
			return
		}

		logger.InfoF(ctx, "Offline mode using local package: %s", localPackagePath)
	}

	if localPackagePath != "" {
		{
			// Always go through the pull handshake: the Agent reuses its copy only when size+SHA256
			// match the current CP package, otherwise it (re)downloads and overwrites.
			// 始终走拉取握手：仅当 Agent 上文件的大小+SHA256 与当前 CP 安装包一致时才复用，否则重新下载并覆盖。
			s.installMu.Lock()
			status.Message = locale.Pick(ctx, "正在传输安装包到 Agent...", "Transferring package to Agent...")
			s.installMu.Unlock()

			remotePath, checksum, err := s.transferPackageFileToAgent(ctx, agentID, req.Version, localPackagePath, status)
			if err != nil {
				s.forgetPreparedPackage(agentID, req.Version, localPackagePath)
				if req.InstallMode == InstallModeOnline {
					// Transfer failed: fall back to a package already on the Agent host (agent_package_path
					// or the Agent's seatunnel.package_dir). Never download from the internet here;
					// the Agent fails with a clear error naming the paths it tried.
					// 传输失败：回退到 Agent 主机上已有的安装包（agent_package_path 或 Agent 的 seatunnel.package_dir）。
					// 此处绝不从互联网下载；若未找到，Agent 会返回包含已尝试路径的明确错误。
					logger.WarnF(ctx, "Package transfer failed, falling back to Agent-local package: %v", err)
					s.installMu.Lock()
					status.Message = fmt.Sprintf("Package transfer failed (%v), using Agent-local package...", err)
					s.installMu.Unlock()
					req.PackagePath = ""
				} else {
					s.installMu.Lock()
					now := time.Now()
					status.Status = StepStatusFailed
					status.Error = locale.Pick(ctx, fmt.Sprintf("传输离线安装包失败: %v", err), fmt.Sprintf("Failed to transfer offline package: %v", err))
					status.EndTime = &now
					s.installMu.Unlock()
					return
				}
			} else {
				// Transfer succeeded, update params to use package on Agent
				// 传输成功，更新参数使用 Agent 本地安装包
				logger.InfoF(ctx, "Package transfer succeeded: remote_path=%s", remotePath)
				req.PackagePath = remotePath
				req.PackageChecksum = checksum
			}
		}
	}

	// Transfer selected plugins to Agent before installation
	// 在安装之前将选中的插件传输到 Agent
	if req.Connector != nil && len(req.Connector.SelectedPlugins) > 0 && s.pluginTransferer != nil {
		s.installMu.Lock()
		status.Message = locale.Pick(ctx, "正在传输插件到 Agent...", "Transferring plugins to Agent...")
		s.installMu.Unlock()

		// Use install dir from request, default to /opt/seatunnel-{version}
		// 使用请求中的安装目录，默认为 /opt/seatunnel-{version}
		installDir := req.InstallDir
		if installDir == "" {
			installDir = seatunnel.DefaultInstallDir(req.Version)
		}
		pluginMirror := string(req.Mirror)
		if req.Connector.PluginRepo != "" {
			pluginMirror = string(req.Connector.PluginRepo)
		}
		for i, pluginName := range req.Connector.SelectedPlugins {
			selectedProfileKeys := normalizeProfileKeys(req.Connector.SelectedPluginProfiles[pluginName])
			logger.InfoF(ctx, "Transferring plugin: %s (%d/%d)", pluginName, i+1, len(req.Connector.SelectedPlugins))

			preparedPluginFingerprint, fingerprintErr := s.resolvePreparedPluginFingerprint(ctx, pluginName, req.Version, selectedProfileKeys)
			if fingerprintErr != nil {
				logger.WarnF(
					ctx, "Failed to compute plugin dependency fingerprint, cache reuse disabled: plugin=%s, profiles=%v, error=%v", pluginName, selectedProfileKeys, fingerprintErr)
			}

			if s.hasPreparedPlugin(agentID, pluginName, req.Version, installDir, selectedProfileKeys, preparedPluginFingerprint) {
				logger.InfoF(
					ctx, "Reusing prepared plugin: %s, profiles=%v, agent=%s, fingerprint=%s", pluginName, selectedProfileKeys, agentID, preparedPluginFingerprint)
				s.installMu.Lock()
				status.Message = locale.Pick(ctx, fmt.Sprintf("正在复用已准备插件 %s (%d/%d)...", pluginName, i+1, len(req.Connector.SelectedPlugins)), fmt.Sprintf("Reusing prepared plugin %s (%d/%d)...", pluginName, i+1, len(req.Connector.SelectedPlugins)))
				s.installMu.Unlock()
				continue
			}

			s.installMu.Lock()
			status.Message = locale.Pick(ctx, fmt.Sprintf("正在传输插件 %s (%d/%d)...", pluginName, i+1, len(req.Connector.SelectedPlugins)), fmt.Sprintf("Transferring plugin %s (%d/%d)...", pluginName, i+1, len(req.Connector.SelectedPlugins)))
			s.installMu.Unlock()

			// Always prepare the effective plugin package before transfer.
			// 在传输前始终准备插件的生效安装包。
			logger.InfoF(
				ctx, "Preparing plugin package: %s, profiles=%v, mirror=%s", pluginName, selectedProfileKeys, pluginMirror)
			if err := s.pluginTransferer.DownloadPluginSync(ctx, pluginName, req.Version, pluginMirror, selectedProfileKeys); err != nil {
				logger.WarnF(ctx, "Failed to prepare plugin, skipping: %s, error=%v", pluginName, err)
				continue
			}

			// Transfer plugin to Agent
			// 传输插件到 Agent
			if err := s.pluginTransferer.TransferPluginToAgent(ctx, agentID, pluginName, req.Version, installDir, selectedProfileKeys); err != nil {
				logger.WarnF(ctx, "Failed to transfer plugin, skipping: %s, error=%v", pluginName, err)
				continue
			}

			logger.InfoF(ctx, "Plugin transferred successfully: %s", pluginName)
			if preparedPluginFingerprint == "" {
				preparedPluginFingerprint, fingerprintErr = s.resolvePreparedPluginFingerprint(ctx, pluginName, req.Version, selectedProfileKeys)
				if fingerprintErr != nil {
					logger.WarnF(
						ctx, "Failed to recompute plugin dependency fingerprint after transfer, skip cache record: plugin=%s, profiles=%v, error=%v", pluginName, selectedProfileKeys, fingerprintErr)
				}
			}
			s.rememberPreparedPlugin(agentID, pluginName, req.Version, installDir, selectedProfileKeys, preparedPluginFingerprint)
		}
	}

	// Build installation parameters for Agent
	// 构建 Agent 的安装参数
	params := buildInstallParams(req)

	// Send install command to Agent
	// 向 Agent 发送安装命令
	commandID, err := s.agentManager.SendInstallCommand(ctx, agentID, params)
	if err != nil {
		logger.ErrorF(ctx, "Failed to send install command: host=%d, error=%v", hostID, err)
		s.installMu.Lock()
		now := time.Now()
		status.Status = StepStatusFailed
		status.Error = fmt.Sprintf("Failed to send install command: %v", err)
		status.EndTime = &now
		s.installMu.Unlock()
		return
	}

	logger.InfoF(ctx, "Install command sent: host=%d, command=%s", hostID, commandID)

	// Poll for command status updates
	// 轮询命令状态更新
	s.pollInstallationStatus(ctx, commandID, status, agentID, req)
}

// runInstallationSimulated runs a simulated installation (for testing or when Agent is not available).
// runInstallationSimulated 运行模拟安装（用于测试或 Agent 不可用时）。
// pollInstallationStatus polls the Agent for installation status updates.
// pollInstallationStatus 轮询 Agent 获取安装状态更新。
func (s *Service) pollInstallationStatus(ctx context.Context, commandID string, status *InstallationStatus, agentID string, req *InstallationRequest) {
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			s.installMu.Lock()
			now := time.Now()
			status.Status = StepStatusFailed
			status.Error = locale.Pick(ctx, "安装已取消", "Installation cancelled")
			status.EndTime = &now
			s.installMu.Unlock()
			return

		case <-ticker.C:
			cmdStatus, progress, message, err := s.agentManager.GetCommandStatus(commandID)
			if err != nil {
				// Command not found or error, continue polling
				// 命令未找到或出错，继续轮询
				continue
			}

			s.installMu.Lock()
			status.Progress = progress
			status.Message = message
			if warningMessage := extractInstallationWarning(message); warningMessage != "" {
				appendInstallationWarning(status, warningMessage)
			}

			// Parse step from message format: [step] message
			// 从消息格式解析步骤: [step] message
			currentStep := parseStepFromMessage(message)
			if currentStep != "" {
				status.CurrentStep = InstallStep(currentStep)
				// Update step status based on current step
				// 根据当前步骤更新步骤状态
				updateStepStatus(status, currentStep, progress, message)
			}

			// Map command status to installation status
			// 将命令状态映射到安装状态
			switch cmdStatus {
			case "success":
				now := time.Now()
				status.Progress = 100
				if len(status.Warnings) > 0 {
					status.Message = locale.Pick(ctx, "安装完成，但存在警告，正在启动集群...", "Installation completed with warnings, starting cluster...")
				} else {
					status.Message = locale.Pick(ctx, "安装完成，正在启动集群...", "Installation completed, starting cluster...")
				}
				// 节点登记和启动完成前保持 running，避免客户端提前看到成功终态。
				// Keep the task running until node registration and startup finish so clients never observe a premature success state.
				// Mark all steps as complete
				// 将所有步骤标记为完成
				for j := range status.Steps {
					status.Steps[j].Status = StepStatusSuccess
					status.Steps[j].Progress = 100
					status.Steps[j].EndTime = &now
				}
				s.installMu.Unlock()
				logger.InfoF(ctx, "Installation succeeded: command=%s", commandID)

				// Start SeaTunnel cluster after installation
				// 安装完成后启动 SeaTunnel 集群
				s.startClusterAfterInstall(ctx, agentID, req, status)
				return

			case "failed":
				now := time.Now()
				status.Status = StepStatusFailed
				status.Error = message
				status.EndTime = &now
				s.installMu.Unlock()
				logger.ErrorF(ctx, "Installation failed: command=%s, error=%s", commandID, message)
				return

			case "cancelled":
				now := time.Now()
				status.Status = StepStatusFailed
				status.Error = locale.Pick(ctx, "安装已取消", "Installation cancelled")
				status.EndTime = &now
				s.installMu.Unlock()
				logger.InfoF(ctx, "Installation cancelled: command=%s", commandID)
				return

			case "running":
				// Status already updated above
				// 状态已在上面更新
			}
			s.installMu.Unlock()
		}
	}
}

// startClusterAfterInstall starts the SeaTunnel cluster after installation completes.
// startClusterAfterInstall 在安装完成后启动 SeaTunnel 集群。
func (s *Service) startClusterAfterInstall(ctx context.Context, agentID string, req *InstallationRequest, status *InstallationStatus) {
	// 未指定集群时只完成安装，不应把独立安装误判为启动失败。
	// When no cluster is specified, finish the standalone installation without reporting a startup failure.
	if strings.TrimSpace(req.ClusterID) == "" {
		s.installMu.Lock()
		now := time.Now()
		status.Status = StepStatusSuccess
		status.CurrentStep = InstallStepComplete
		status.EndTime = &now
		if len(status.Warnings) > 0 {
			status.Message = locale.Pick(ctx, "安装完成但存在警告；未提供集群 ID，已跳过集群启动", "Installation completed with warnings; cluster startup skipped because no cluster ID was provided")
		} else {
			status.Message = locale.Pick(ctx, "安装完成；未提供集群 ID，已跳过集群启动", "Installation completed; cluster startup skipped because no cluster ID was provided")
		}
		s.installMu.Unlock()
		logger.InfoF(ctx, "Cluster ID not provided; skipping post-install startup: host=%s", req.HostID)
		return
	}

	// Build node info for logging / 构建节点信息用于日志
	nodeRole := string(req.NodeRole)
	if nodeRole == "" {
		nodeRole = "unknown"
	}

	logger.InfoF(ctx, "Starting node: cluster=%s, host=%s, role=%s, agent=%s", req.ClusterID, req.HostID, nodeRole, agentID)

	// Update status
	// 更新状态
	s.installMu.Lock()
	status.Message = locale.Pick(ctx, fmt.Sprintf("正在启动 SeaTunnel 节点 (%s)...", nodeRole), fmt.Sprintf("Starting SeaTunnel node (%s)...", nodeRole))
	s.installMu.Unlock()

	// Parse cluster ID and host ID
	// 解析集群 ID 和主机 ID
	clusterID, clusterErr := parseClusterID(req.ClusterID)
	hostID, hostErr := parseHostID(req.HostID)
	if clusterErr != nil || hostErr != nil {
		logger.ErrorF(ctx, "Failed to parse IDs: cluster=%s, host=%s, role=%s, clusterErr=%v, hostErr=%v", req.ClusterID, req.HostID, nodeRole, clusterErr, hostErr)
		s.markPostInstallFailure(status, fmt.Sprintf("Installation completed but failed to start node (%s): invalid cluster or host ID", nodeRole))
		return
	}

	// Use nodeStarter to start the node (reuses cluster service logic)
	// 使用 nodeStarter 启动节点（复用集群服务逻辑）
	if s.nodeStarter == nil {
		logger.ErrorF(ctx, "nodeStarter not configured: cluster=%d, host=%d, role=%s", clusterID, hostID, nodeRole)
		s.markPostInstallFailure(status, fmt.Sprintf("Installation completed but failed to start node (%s): nodeStarter not configured", nodeRole))
		return
	}

	// Agent 安装完成后，先登记或刷新控制面的节点元数据，再使用统一的集群启动逻辑。
	// After the Agent installation completes, register or refresh control-plane node metadata before using the shared startup logic.
	nodeHazelcastPort := req.ClusterPort
	if req.DeploymentMode == DeploymentModeSeparated && nodeRole == string(NodeRoleWorker) {
		nodeHazelcastPort = req.WorkerPort
	}
	if err := s.nodeStarter.EnsureNodeForInstallation(ctx, clusterID, hostID, nodeRole, req.InstallDir, nodeHazelcastPort, req.HTTPPort, req.WorkerPort, req.JavaHome); err != nil {
		logger.ErrorF(ctx, "Failed to register installed node: cluster=%d, host=%d, role=%s, error=%v", clusterID, hostID, nodeRole, err)
		s.markPostInstallFailure(status, fmt.Sprintf("Installation completed but failed to register node (%s): %v", nodeRole, err))
		return
	}

	// 扩容编排器接管后续步骤：节点已登记，但不启动、不登记配置，由编排器先下发模板配置与插件再启动。
	// The scale-out orchestrator owns the remaining steps: the node is registered but neither started nor
	// config-registered, so the orchestrator can apply template configs and plugins before starting it.
	if req.DeferNodeStart {
		s.markDeferredStartComplete(status, nodeRole)
		logger.InfoF(ctx, "Node registered; startup deferred to caller: cluster=%d, host=%d, role=%s", clusterID, hostID, nodeRole)
		return
	}

	// 先把节点上的 seatunnel.yaml 登记进 STX，再按安装选项写入事件通道，最后才启动。
	// 这样第一次启动读到的就是带 event-report-http 的配置，不用装完再重启一次。
	// Register the node's seatunnel.yaml into STX, then write the event channel from the install option, and only then
	// start. The first start reads the config that already contains event-report-http, so install does not need a second restart.
	if s.registerInstalledConfigs(ctx, clusterID, hostID, req, status) {
		s.enableInstalledEventChannel(ctx, clusterID, req, status)
	}

	// Use role to start the specific node; same host may have both master and worker (separated mode)
	// 按角色启动对应节点；同一主机可能同时有 master 与 worker（分离模式）
	success, message, err := s.nodeStarter.StartNodeByClusterAndHostAndRole(ctx, clusterID, hostID, nodeRole)
	if err != nil {
		logger.ErrorF(ctx, "Failed to start node: cluster=%d, host=%d, role=%s, error=%v", clusterID, hostID, nodeRole, err)
		s.markPostInstallFailure(status, fmt.Sprintf("Installation completed but failed to start node (%s): %v", nodeRole, err))
		return
	}

	if !success {
		logger.WarnF(ctx, "Start node returned failure: cluster=%d, host=%d, role=%s, message=%s", clusterID, hostID, nodeRole, message)
		s.markPostInstallFailure(status, fmt.Sprintf("Installation completed but node (%s) start failed: %s", nodeRole, message))
		return
	}

	logger.InfoF(ctx, "Node started successfully: cluster=%d, host=%d, role=%s", clusterID, hostID, nodeRole)

	// 节点启动成功后再推送集群监控配置，确保 AutoRestarter 不会与首次启动竞态，并让 Agent 拿到集群监控策略与真实 PID；
	// 延迟启动的扩容路径由 scale_executor 在启动节点后负责推送。
	// Push cluster monitor config only after startup succeeds so AutoRestarter never races with first-time launch
	// and the Agent receives the cluster's monitor policy with the real PID; deferred-start scale-out pushes in scale_executor after starting the node.
	s.pushMonitorConfigToHost(ctx, clusterID, hostID)

	if s.memberListReconciler != nil {
		if err := s.memberListReconciler.ReconcileClusterMemberList(ctx, clusterID); err != nil {
			logger.WarnF(ctx, "Member-list reconcile failed: cluster=%d, err=%v", clusterID, err)
			appendInstallationWarning(status, fmt.Sprintf(locale.Pick(ctx, "警告：member-list 对账失败（%v），可用配置同步刷新节点成员列表", "Warning: member-list reconcile failed (%v); run config sync to refresh node member lists"), err))
		}
	}

	// Note: Plugin recording is handled at cluster level, not per-node
	// 注意：插件记录在集群级别处理，不是每个节点
	// The first node installation will record plugins for the cluster
	// 第一个节点安装时会为集群记录插件
	// Check if plugins already recorded for this cluster to avoid duplicates
	// 检查是否已为此集群记录插件，避免重复
	if s.pluginTransferer != nil && req.Connector != nil && len(req.Connector.SelectedPlugins) > 0 {
		for _, pluginName := range req.Connector.SelectedPlugins {
			var selectedProfiles []string
			if req.Connector.SelectedPluginProfiles != nil {
				selectedProfiles = normalizeProfileKeys(req.Connector.SelectedPluginProfiles[pluginName])
			}
			// RecordInstalledPlugin should handle duplicates internally (upsert or skip)
			// RecordInstalledPlugin 应该在内部处理重复（更新或跳过）
			if err := s.pluginTransferer.RecordInstalledPlugin(ctx, clusterID, pluginName, req.Version, selectedProfiles); err != nil {
				// Only log warning, don't fail the installation
				// 只记录警告，不要让安装失败
				logger.DebugF(ctx, "[Installer] 记录插件时出现问题（可能已存在）/ Issue recording plugin (may already exist): cluster=%d, plugin=%s, error=%v",
					clusterID, pluginName, err)
			}
		}
	}

	// Final status update
	// 最终状态更新
	s.installMu.Lock()
	now := time.Now()
	status.Status = StepStatusSuccess
	status.CurrentStep = InstallStepComplete
	status.EndTime = &now
	if len(status.Warnings) > 0 {
		status.Message = locale.Pick(ctx, fmt.Sprintf("安装和节点 (%s) 启动完成，但存在警告", nodeRole), fmt.Sprintf("Installation and node (%s) startup completed with warnings", nodeRole))
	} else {
		status.Message = locale.Pick(ctx, fmt.Sprintf("安装和节点 (%s) 启动完成", nodeRole), fmt.Sprintf("Installation and node (%s) startup completed", nodeRole))
	}
	s.installMu.Unlock()
}

// shouldEnableEventChannel 判断这次一键安装要不要写事件通道。
// 版本低于 3.0.0 一律不写；请求没带开关时，3.0.0 及以上默认开启。
// shouldEnableEventChannel reports whether this one-click install should write the event channel.
// Versions below 3.0.0 never write it; when the request omits the switch, 3.0.0 and newer default to on.
func shouldEnableEventChannel(req *InstallationRequest) bool {
	if req == nil || !seatunnel.SupportsNonTerminalJobStateEvents(req.Version) {
		return false
	}
	if req.EnableEventChannel == nil {
		return true
	}
	return *req.EnableEventChannel
}

// registerInstalledConfigs 把刚装好的节点配置登记进 STX。失败只记警告，安装继续。
// 返回 true 表示 seatunnel.yaml 已经在 STX 里，可以接着写事件通道。
// registerInstalledConfigs registers the freshly installed node configs into STX. Failure is a warning and install continues.
// True means seatunnel.yaml is now in STX, so the event channel can be written next.
func (s *Service) registerInstalledConfigs(ctx context.Context, clusterID uint, hostID uint, req *InstallationRequest, status *InstallationStatus) bool {
	if s.configInitializer == nil {
		if shouldEnableEventChannel(req) {
			logger.WarnF(ctx, "Config initializer is not set; skipping event channel: cluster=%d", clusterID)
			appendInstallationWarning(status, "Warning: event channel was not enabled because cluster config registration is unavailable")
		}
		return false
	}
	logger.InfoF(ctx, "Initializing cluster configs: cluster=%d, host=%d", clusterID, hostID)
	if err := s.configInitializer.EnsureClusterConfigsForHost(ctx, clusterID, hostID, req.InstallDir, 0); err != nil {
		logger.WarnF(ctx, "[Installer] 初始化集群配置失败（不影响安装）/ Failed to initialize cluster configs (non-fatal): cluster=%d, host=%d, error=%v",
			clusterID, hostID, err)
		appendInstallationWarning(status, fmt.Sprintf("Warning: cluster config registration failed: %v", err))
		return false
	}
	logger.InfoF(ctx, "Cluster configs initialized successfully: cluster=%d, host=%d", clusterID, hostID)
	return true
}

// enableInstalledEventChannel 按安装选项把 event-report-http 写入 seatunnel.yaml。失败只记警告，不挡住启动。
// enableInstalledEventChannel writes event-report-http into seatunnel.yaml from the install option. Failure is a warning and does not block startup.
func (s *Service) enableInstalledEventChannel(ctx context.Context, clusterID uint, req *InstallationRequest, status *InstallationStatus) {
	if !shouldEnableEventChannel(req) {
		return
	}
	if s.eventChannelEnabler == nil {
		logger.WarnF(ctx, "Event channel enabler is not set; skipping: cluster=%d version=%s", clusterID, req.Version)
		appendInstallationWarning(status, "Warning: event channel was not enabled because the writer is not configured")
		return
	}
	if err := s.eventChannelEnabler.EnableEventChannelForInstall(ctx, clusterID, req.Version); err != nil {
		logger.WarnF(ctx, "[Installer] 开启事件通道失败（不影响安装）/ Failed to enable event channel (non-fatal): cluster=%d version=%s error=%v",
			clusterID, req.Version, err)
		appendInstallationWarning(status, fmt.Sprintf("Warning: event channel was not enabled: %v", err))
		return
	}
	logger.InfoF(ctx, "Event channel enabled: cluster=%d version=%s", clusterID, req.Version)
}

// markDeferredStartComplete 将“安装并登记完成、启动交由调用方”的任务标记为成功终态。
// markDeferredStartComplete marks an "installed and registered, startup deferred to caller" task as succeeded.
func (s *Service) markDeferredStartComplete(status *InstallationStatus, nodeRole string) {
	if status == nil {
		return
	}
	now := time.Now()
	s.installMu.Lock()
	defer s.installMu.Unlock()
	status.Status = StepStatusSuccess
	status.CurrentStep = InstallStepComplete
	status.EndTime = &now
	if len(status.Warnings) > 0 {
		status.Message = fmt.Sprintf("Installation completed with warnings and node (%s) registered; startup deferred to the caller", nodeRole)
	} else {
		status.Message = fmt.Sprintf("Installation completed and node (%s) registered; startup deferred to the caller", nodeRole)
	}
}

// markPostInstallFailure 将登记或启动失败反映到安装任务终态，避免成功状态掩盖真实失败。
// markPostInstallFailure reflects registration or startup failures in the installation terminal state.
func (s *Service) markPostInstallFailure(status *InstallationStatus, message string) {
	if status == nil {
		return
	}
	now := time.Now()
	s.installMu.Lock()
	status.Status = StepStatusFailed
	status.Message = message
	status.Error = message
	status.EndTime = &now
	s.installMu.Unlock()
}

// parseStepFromMessage extracts the step name from message format: [step] message
// parseStepFromMessage 从消息格式中提取步骤名称: [step] message
func parseStepFromMessage(message string) string {
	if len(message) < 3 || message[0] != '[' {
		return ""
	}
	endIdx := strings.Index(message, "]")
	if endIdx == -1 {
		return ""
	}
	return message[1:endIdx]
}

// updateStepStatus updates the step status based on current step and progress
// updateStepStatus 根据当前步骤和进度更新步骤状态
func updateStepStatus(status *InstallationStatus, currentStep string, progress int, message string) {
	// Find the index of current step
	// 找到当前步骤的索引
	currentIdx := -1
	for i, step := range status.Steps {
		if string(step.Step) == currentStep {
			currentIdx = i
			break
		}
	}

	if currentIdx == -1 {
		return
	}

	now := time.Now()

	// Mark previous steps as complete
	// 将之前的步骤标记为完成
	for j := 0; j < currentIdx; j++ {
		if status.Steps[j].Status != StepStatusSuccess {
			status.Steps[j].Status = StepStatusSuccess
			status.Steps[j].Progress = 100
			status.Steps[j].EndTime = &now
		}
	}

	// Mark current step as running
	// 将当前步骤标记为运行中
	if status.Steps[currentIdx].Status != StepStatusRunning {
		status.Steps[currentIdx].Status = StepStatusRunning
		status.Steps[currentIdx].StartTime = &now
	}
	// Extract message without step prefix
	// 提取不带步骤前缀的消息
	msgWithoutPrefix := message
	if idx := strings.Index(message, "] "); idx != -1 {
		msgWithoutPrefix = message[idx+2:]
	}
	status.Steps[currentIdx].Message = msgWithoutPrefix
	status.Steps[currentIdx].Progress = progress
}

func extractInstallationWarning(message string) string {
	trimmed := strings.TrimSpace(message)
	if trimmed == "" {
		return ""
	}
	if idx := strings.Index(trimmed, "] "); idx != -1 {
		trimmed = strings.TrimSpace(trimmed[idx+2:])
	}
	if strings.HasPrefix(trimmed, "Warning:") {
		return trimmed
	}
	return ""
}

func appendInstallationWarning(status *InstallationStatus, warning string) {
	if status == nil {
		return
	}
	trimmed := strings.TrimSpace(warning)
	if trimmed == "" {
		return
	}
	for _, existing := range status.Warnings {
		if existing == trimmed {
			return
		}
	}
	status.Warnings = append(status.Warnings, trimmed)
}

// buildInstallParams builds installation parameters for Agent command.
// buildInstallParams 构建 Agent 命令的安装参数。
func buildInstallParams(req *InstallationRequest) map[string]string {
	// Use install_dir from request, default to /opt/seatunnel-{version}
	// 使用请求中的 install_dir，默认为 /opt/seatunnel-{version}
	installDir := req.InstallDir
	if installDir == "" {
		installDir = seatunnel.DefaultInstallDir(req.Version)
	}

	params := map[string]string{
		"version":         req.Version,
		"install_dir":     installDir,
		"host_id":         req.HostID,
		"cluster_id":      req.ClusterID,
		"install_mode":    string(req.InstallMode),
		"deployment_mode": string(req.DeploymentMode),
		"node_role":       string(req.NodeRole),
	}

	if req.ClusterName != "" {
		params["cluster_name"] = req.ClusterName
	}

	if req.Mirror != "" {
		params["mirror"] = string(req.Mirror)
	}

	if req.PackagePath != "" {
		params["package_path"] = req.PackagePath
		if req.PackageChecksum != "" {
			params["package_checksum"] = req.PackageChecksum
		}
	}
	if req.Version != "" {
		params["package_file_name"] = packageFileName(req.Version)
	}
	if strings.TrimSpace(req.AgentPackagePath) != "" {
		params["agent_package_path"] = strings.TrimSpace(req.AgentPackagePath)
	}

	// Add cluster configuration / 添加集群配置
	if len(req.MasterAddresses) > 0 {
		params["master_addresses"] = strings.Join(req.MasterAddresses, ",")
	}
	if len(req.WorkerAddresses) > 0 {
		params["worker_addresses"] = strings.Join(req.WorkerAddresses, ",")
	}
	if req.ClusterPort > 0 {
		params["cluster_port"] = fmt.Sprintf("%d", req.ClusterPort)
	}
	if req.WorkerPort > 0 {
		params["worker_port"] = fmt.Sprintf("%d", req.WorkerPort)
	}
	if req.HTTPPort > 0 {
		params["http_port"] = fmt.Sprintf("%d", req.HTTPPort)
	}
	if req.JavaProxyPort > 0 {
		params["java_proxy_port"] = fmt.Sprintf("%d", req.JavaProxyPort)
	}
	// 始终显式下发节点 JDK（可能为空=自动探测），安装期间按需启动的 Java 子进程与 SeaTunnel 使用同一个 JDK。
	// Always send the node JDK explicitly (possibly empty = auto detection) so Java children started during
	// installation use the same JDK as SeaTunnel.
	params[javaruntime.ParamJavaHome] = javaruntime.Normalize(req.JavaHome)
	if req.EnableHTTP != nil {
		params["enable_http"] = strconv.FormatBool(*req.EnableHTTP)
	}
	if req.DynamicSlot != nil {
		params["dynamic_slot"] = strconv.FormatBool(*req.DynamicSlot)
	}
	if req.SlotNum != nil && *req.SlotNum > 0 {
		params["slot_num"] = fmt.Sprintf("%d", *req.SlotNum)
	}
	if req.SlotAllocationStrategy != "" {
		params["slot_allocation_strategy"] = string(req.SlotAllocationStrategy)
	}
	if req.JobScheduleStrategy != "" {
		params["job_schedule_strategy"] = string(req.JobScheduleStrategy)
	}
	if req.HistoryJobExpireMinutes != nil && *req.HistoryJobExpireMinutes > 0 {
		params["history_job_expire_minutes"] = fmt.Sprintf("%d", *req.HistoryJobExpireMinutes)
	}
	if req.ScheduledDeletionEnable != nil {
		params["scheduled_deletion_enable"] = strconv.FormatBool(*req.ScheduledDeletionEnable)
	}
	if req.JobLogMode != "" {
		params["job_log_mode"] = string(req.JobLogMode)
	}

	// Add JVM config / 添加 JVM 配置
	if req.JVM != nil {
		logger.InfoF(context.Background(), "[Installer] JVM config received: hybrid=%d, master=%d, worker=%d",
			req.JVM.HybridHeapSize, req.JVM.MasterHeapSize, req.JVM.WorkerHeapSize)
		params["jvm_hybrid_heap"] = fmt.Sprintf("%d", req.JVM.HybridHeapSize)
		params["jvm_master_heap"] = fmt.Sprintf("%d", req.JVM.MasterHeapSize)
		params["jvm_worker_heap"] = fmt.Sprintf("%d", req.JVM.WorkerHeapSize)
	} else {
		logger.InfoF(context.Background(), "[Installer] JVM config is nil, using defaults")
	}

	// Add checkpoint config / 添加检查点配置
	if req.Checkpoint != nil {
		params["checkpoint_storage_type"] = string(req.Checkpoint.StorageType)
		params["checkpoint_namespace"] = req.Checkpoint.Namespace
		if req.Checkpoint.HDFSNameNodeHost != "" {
			params["checkpoint_hdfs_host"] = req.Checkpoint.HDFSNameNodeHost
			params["checkpoint_hdfs_port"] = fmt.Sprintf("%d", req.Checkpoint.HDFSNameNodePort)
		}
		if req.Checkpoint.StorageBucket != "" || req.Checkpoint.StorageEndpoint != "" || req.Checkpoint.StorageAccessKey != "" {
			params["checkpoint_storage_endpoint"] = req.Checkpoint.StorageEndpoint
			params["checkpoint_storage_bucket"] = req.Checkpoint.StorageBucket
			params["checkpoint_storage_access_key"] = req.Checkpoint.StorageAccessKey
			params["checkpoint_storage_secret_key"] = req.Checkpoint.StorageSecretKey
		}
		// HDFS Kerberos config / HDFS Kerberos 配置
		if req.Checkpoint.KerberosPrincipal != "" {
			params["checkpoint_kerberos_principal"] = req.Checkpoint.KerberosPrincipal
		}
		if req.Checkpoint.KerberosKeytabFilePath != "" {
			params["checkpoint_kerberos_keytab_path"] = req.Checkpoint.KerberosKeytabFilePath
		}
		// HDFS HA config / HDFS HA 配置
		if req.Checkpoint.HDFSHAEnabled {
			params["checkpoint_hdfs_ha_enabled"] = "true"
			if req.Checkpoint.HDFSNameServices != "" {
				params["checkpoint_hdfs_name_services"] = req.Checkpoint.HDFSNameServices
			}
			if req.Checkpoint.HDFSHANamenodes != "" {
				params["checkpoint_hdfs_ha_namenodes"] = req.Checkpoint.HDFSHANamenodes
			}
			if req.Checkpoint.HDFSNamenodeRPCAddress1 != "" {
				params["checkpoint_hdfs_namenode_rpc_address_1"] = req.Checkpoint.HDFSNamenodeRPCAddress1
			}
			if req.Checkpoint.HDFSNamenodeRPCAddress2 != "" {
				params["checkpoint_hdfs_namenode_rpc_address_2"] = req.Checkpoint.HDFSNamenodeRPCAddress2
			}
			if req.Checkpoint.HDFSFailoverProxyProvider != "" {
				params["checkpoint_hdfs_failover_proxy_provider"] = req.Checkpoint.HDFSFailoverProxyProvider
			}
		}
		if req.Checkpoint.HdfsSitePath != "" {
			params["checkpoint_hdfs_site_path"] = req.Checkpoint.HdfsSitePath
		}
		if req.Checkpoint.S3CredentialsProvider != "" {
			params["checkpoint_s3_credentials_provider"] = req.Checkpoint.S3CredentialsProvider
		}
	}

	// Add IMAP config / 添加 IMAP 配置
	if req.IMAP != nil {
		params["imap_storage_type"] = string(req.IMAP.StorageType)
		params["imap_namespace"] = req.IMAP.Namespace
		if req.IMAP.HDFSNameNodeHost != "" {
			params["imap_hdfs_host"] = req.IMAP.HDFSNameNodeHost
			params["imap_hdfs_port"] = fmt.Sprintf("%d", req.IMAP.HDFSNameNodePort)
		}
		if req.IMAP.StorageBucket != "" || req.IMAP.StorageEndpoint != "" || req.IMAP.StorageAccessKey != "" {
			params["imap_storage_endpoint"] = req.IMAP.StorageEndpoint
			params["imap_storage_bucket"] = req.IMAP.StorageBucket
			params["imap_storage_access_key"] = req.IMAP.StorageAccessKey
			params["imap_storage_secret_key"] = req.IMAP.StorageSecretKey
		}
		if req.IMAP.KerberosPrincipal != "" {
			params["imap_kerberos_principal"] = req.IMAP.KerberosPrincipal
		}
		if req.IMAP.KerberosKeytabFilePath != "" {
			params["imap_kerberos_keytab_path"] = req.IMAP.KerberosKeytabFilePath
		}
		if req.IMAP.HDFSHAEnabled {
			params["imap_hdfs_ha_enabled"] = "true"
			if req.IMAP.HDFSNameServices != "" {
				params["imap_hdfs_name_services"] = req.IMAP.HDFSNameServices
			}
			if req.IMAP.HDFSHANamenodes != "" {
				params["imap_hdfs_ha_namenodes"] = req.IMAP.HDFSHANamenodes
			}
			if req.IMAP.HDFSNamenodeRPCAddress1 != "" {
				params["imap_hdfs_namenode_rpc_address_1"] = req.IMAP.HDFSNamenodeRPCAddress1
			}
			if req.IMAP.HDFSNamenodeRPCAddress2 != "" {
				params["imap_hdfs_namenode_rpc_address_2"] = req.IMAP.HDFSNamenodeRPCAddress2
			}
			if req.IMAP.HDFSFailoverProxyProvider != "" {
				params["imap_hdfs_failover_proxy_provider"] = req.IMAP.HDFSFailoverProxyProvider
			}
		}
		if req.IMAP.HdfsSitePath != "" {
			params["imap_hdfs_site_path"] = req.IMAP.HdfsSitePath
		}
		if req.IMAP.S3CredentialsProvider != "" {
			params["imap_s3_credentials_provider"] = req.IMAP.S3CredentialsProvider
		}
	}

	// Add connector config / 添加连接器配置
	if req.Connector != nil && req.Connector.InstallConnectors {
		params["install_connectors"] = "true"
		if len(req.Connector.SelectedPlugins) > 0 {
			params["selected_plugins"] = strings.Join(req.Connector.SelectedPlugins, ",")
		}
	}

	return params
}

// parseHostID parses host ID from string to uint.
// parseHostID 将主机 ID 从字符串解析为 uint。
func parseHostID(hostIDStr string) (uint, error) {
	if hostIDStr == "" {
		return 0, fmt.Errorf("host ID is empty")
	}
	var hostID uint
	_, err := fmt.Sscanf(hostIDStr, "%d", &hostID)
	if err != nil {
		return 0, fmt.Errorf("invalid host ID format: %s", hostIDStr)
	}
	return hostID, nil
}

// parseClusterID parses cluster ID from string to uint.
// parseClusterID 将集群 ID 从字符串解析为 uint。
func parseClusterID(clusterIDStr string) (uint, error) {
	if clusterIDStr == "" {
		return 0, fmt.Errorf("cluster ID is empty")
	}
	var clusterID uint
	_, err := fmt.Sscanf(clusterIDStr, "%d", &clusterID)
	if err != nil {
		return 0, fmt.Errorf("invalid cluster ID format: %s", clusterIDStr)
	}
	return clusterID, nil
}

// ==================== Helper Functions 辅助函数 ====================

// createInitialSteps creates the initial step list.
// createInitialSteps 创建初始步骤列表。
func createInitialSteps() []StepInfo {
	return []StepInfo{
		{Step: InstallStepDownload, Name: "download", Description: "Download package", Status: StepStatusPending, Retryable: true},
		{Step: InstallStepVerify, Name: "verify", Description: "Verify checksum", Status: StepStatusPending, Retryable: true},
		{Step: InstallStepExtract, Name: "extract", Description: "Extract package", Status: StepStatusPending, Retryable: true},
		{Step: InstallStepConfigureCluster, Name: "configure_cluster", Description: "Configure cluster", Status: StepStatusPending, Retryable: true},
		{Step: InstallStepConfigureCheckpoint, Name: "configure_checkpoint", Description: "Configure checkpoint", Status: StepStatusPending, Retryable: true},
		{Step: InstallStepConfigureIMAP, Name: "configure_imap", Description: "Configure IMAP", Status: StepStatusPending, Retryable: true},
		{Step: InstallStepConfigureJVM, Name: "configure_jvm", Description: "Configure JVM", Status: StepStatusPending, Retryable: true},
		{Step: InstallStepInstallPlugins, Name: "install_plugins", Description: "Install plugins", Status: StepStatusPending, Retryable: true},
		{Step: InstallStepRegisterCluster, Name: "register_cluster", Description: "Register to cluster", Status: StepStatusPending, Retryable: true},
		{Step: InstallStepComplete, Name: "complete", Description: "Complete", Status: StepStatusPending, Retryable: false},
	}
}

// getDownloadURLs returns download URLs for a version.
// getDownloadURLs 返回某版本的下载 URL。
func getDownloadURLs(version string) map[MirrorSource]string {
	urls := make(map[MirrorSource]string)
	for mirror, baseURL := range MirrorURLs {
		urls[mirror] = fmt.Sprintf("%s/%s/%s", baseURL, version, packageFileName(version))
	}
	return urls
}

// getSourceDownloadURLs returns source archive URLs for one version.
// getSourceDownloadURLs 返回某版本源码包的下载地址。
func getSourceDownloadURLs(version string) map[MirrorSource]string {
	urls := make(map[MirrorSource]string)
	for mirror, baseURL := range MirrorURLs {
		urls[mirror] = fmt.Sprintf("%s/%s/%s", baseURL, version, sourcePackageFileName(version))
	}
	return urls
}

func packageFileName(version string) string {
	return fmt.Sprintf("apache-seatunnel-%s-bin.tar.gz", version)
}

func sourcePackageFileName(version string) string {
	return fmt.Sprintf("apache-seatunnel-%s-src.tar.gz", version)
}

func preparedPackageCacheKey(agentID, version, localPath string) string {
	return fmt.Sprintf("%s|%s|%s", agentID, version, filepath.Base(localPath))
}

func preparedPluginCacheKey(agentID, pluginName, version, installDir string, profileKeys []string, dependencyFingerprint string) string {
	return fmt.Sprintf(
		"%s|%s|%s|%s|%s|%s",
		agentID,
		pluginName,
		version,
		filepath.Clean(installDir),
		strings.Join(normalizeProfileKeys(profileKeys), ","),
		strings.TrimSpace(dependencyFingerprint),
	)
}

func (s *Service) prunePreparedAssetCacheLocked(now time.Time) {
	for key, entry := range s.preparedPackages {
		if now.Sub(entry.UpdatedAt) > preparedAssetCacheTTL {
			delete(s.preparedPackages, key)
		}
	}
	for key, updatedAt := range s.preparedPlugins {
		if now.Sub(updatedAt) > preparedAssetCacheTTL {
			delete(s.preparedPlugins, key)
		}
	}
}

// getPreparedPackageRemotePath returns the cached Agent path only if it was recorded for the same
// CP package content (checksum+size). A stale entry is dropped.
// getPreparedPackageRemotePath 仅当缓存记录对应相同的 CP 安装包内容（校验和+大小）时返回 Agent 路径，过期条目会被删除。
func (s *Service) getPreparedPackageRemotePath(agentID, version, localPath, checksum string, size int64) (string, bool) {
	s.preparedAssetMu.Lock()
	defer s.preparedAssetMu.Unlock()

	now := time.Now()
	s.prunePreparedAssetCacheLocked(now)

	key := preparedPackageCacheKey(agentID, version, localPath)
	entry, ok := s.preparedPackages[key]
	if !ok {
		return "", false
	}
	if entry.Checksum == "" || entry.Checksum != checksum || entry.Size != size {
		delete(s.preparedPackages, key)
		return "", false
	}
	return entry.RemotePath, true
}

func (s *Service) rememberPreparedPackage(agentID, version, localPath, remotePath, checksum string, size int64) {
	s.preparedAssetMu.Lock()
	defer s.preparedAssetMu.Unlock()

	now := time.Now()
	s.prunePreparedAssetCacheLocked(now)
	s.preparedPackages[preparedPackageCacheKey(agentID, version, localPath)] = preparedPackageCacheEntry{
		RemotePath: remotePath,
		Checksum:   checksum,
		Size:       size,
		UpdatedAt:  now,
	}
}

func (s *Service) forgetPreparedPackage(agentID, version, localPath string) {
	s.preparedAssetMu.Lock()
	defer s.preparedAssetMu.Unlock()
	delete(s.preparedPackages, preparedPackageCacheKey(agentID, version, localPath))
}

// cachedPackageChecksum returns the SHA256 and size of path, rehashing only when size or mtime changed.
// cachedPackageChecksum 返回文件的 SHA256 与大小，仅在大小或修改时间变化时重新计算。
func (s *Service) cachedPackageChecksum(path string) (string, int64, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", 0, err
	}
	s.preparedAssetMu.Lock()
	if s.packageChecksums == nil {
		s.packageChecksums = make(map[string]fileChecksumEntry)
	}
	if e, ok := s.packageChecksums[path]; ok && e.Size == info.Size() && e.ModTime.Equal(info.ModTime()) {
		s.preparedAssetMu.Unlock()
		return e.Sum, e.Size, nil
	}
	s.preparedAssetMu.Unlock()

	sum, err := calculateChecksum(path)
	if err != nil {
		return "", 0, err
	}
	s.preparedAssetMu.Lock()
	s.packageChecksums[path] = fileChecksumEntry{Size: info.Size(), ModTime: info.ModTime(), Sum: sum}
	s.preparedAssetMu.Unlock()
	return sum, info.Size(), nil
}

func (s *Service) hasPreparedPlugin(agentID, pluginName, version, installDir string, profileKeys []string, dependencyFingerprint string) bool {
	if strings.TrimSpace(dependencyFingerprint) == "" {
		return false
	}

	s.preparedAssetMu.Lock()
	defer s.preparedAssetMu.Unlock()

	now := time.Now()
	s.prunePreparedAssetCacheLocked(now)

	_, ok := s.preparedPlugins[preparedPluginCacheKey(agentID, pluginName, version, installDir, profileKeys, dependencyFingerprint)]
	return ok
}

func (s *Service) rememberPreparedPlugin(agentID, pluginName, version, installDir string, profileKeys []string, dependencyFingerprint string) {
	if strings.TrimSpace(dependencyFingerprint) == "" {
		return
	}

	s.preparedAssetMu.Lock()
	defer s.preparedAssetMu.Unlock()

	now := time.Now()
	s.prunePreparedAssetCacheLocked(now)
	s.preparedPlugins[preparedPluginCacheKey(agentID, pluginName, version, installDir, profileKeys, dependencyFingerprint)] = now
}

func (s *Service) resolvePreparedPluginFingerprint(ctx context.Context, pluginName, version string, profileKeys []string) (string, error) {
	if s.pluginTransferer == nil {
		return "", nil
	}
	return s.pluginTransferer.GetPluginPreparationFingerprint(ctx, pluginName, version, profileKeys)
}

func normalizeProfileKeys(keys []string) []string {
	if len(keys) == 0 {
		return nil
	}
	set := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		trimmed := strings.TrimSpace(key)
		if trimmed == "" {
			continue
		}
		set[trimmed] = struct{}{}
	}
	if len(set) == 0 {
		return nil
	}
	result := make([]string, 0, len(set))
	for key := range set {
		result = append(result, key)
	}
	sort.Strings(result)
	return result
}

func (s *Service) moveFileAtomic(src, dst string) error {
	return moveFileAtomicWith(src, dst, s.renameFunc)
}

// moveFileAtomic 先尝试直接原子重命名；遇到跨挂载卷（EXDEV）时拷贝到目标同目录临时文件后再原子替换并删除源文件。
// moveFileAtomic tries an atomic rename first; on cross-device link (EXDEV) it copies into a sibling temp file in dst's directory, renames atomically into place, and removes src.
func moveFileAtomic(src, dst string) error {
	return moveFileAtomicWith(src, dst, os.Rename)
}

func moveFileAtomicWith(src, dst string, renameFn func(oldPath, newPath string) error) error {
	if renameFn == nil {
		renameFn = os.Rename
	}
	if err := renameFn(src, dst); err == nil {
		return nil
	} else if !errors.Is(err, syscall.EXDEV) {
		return err
	}

	dstDir := filepath.Dir(dst)
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	tmp, err := os.CreateTemp(dstDir, "."+filepath.Base(dst)+".*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanupTmp := true
	defer func() {
		_ = tmp.Close()
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := io.Copy(tmp, in); err != nil {
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	_ = in.Close()

	if err := os.Rename(tmpPath, dst); err != nil {
		return err
	}
	cleanupTmp = false
	// 目标文件已原子落盘，源文件清理失败不回滚主流程（调用方 defer 也会兜底清理）。
	// Destination is already committed atomically; best-effort removal of src (caller defer also cleans up).
	_ = os.Remove(src)
	return nil
}

func normalizePathInDir(baseDir, candidatePath string) (string, error) {
	base := filepath.Clean(baseDir)
	target := filepath.Clean(candidatePath)

	rel, err := filepath.Rel(base, target)
	if err != nil {
		return "", err
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", ErrInvalidPackagePath
	}
	return target, nil
}

func (s *Service) resolveOfflinePackagePath(req *InstallationRequest) (string, error) {
	expectedFileName := packageFileName(req.Version)
	defaultPath := filepath.Join(s.packageDir, expectedFileName)

	if strings.TrimSpace(req.PackagePath) == "" {
		return defaultPath, nil
	}

	normalized, err := normalizePathInDir(s.packageDir, req.PackagePath)
	if err != nil {
		return "", ErrInvalidPackagePath
	}
	if !isSeaTunnelPackage(filepath.Base(normalized)) {
		return "", ErrInvalidPackageFile
	}
	if filepath.Base(normalized) != expectedFileName {
		return "", fmt.Errorf("%w: version mismatch", ErrInvalidPackagePath)
	}

	return normalized, nil
}

// isSeaTunnelPackage checks if a file name is a SeaTunnel package.
// isSeaTunnelPackage 检查文件名是否是 SeaTunnel 安装包。
func isSeaTunnelPackage(name string) bool {
	return len(name) > 20 && name[:17] == "apache-seatunnel-" && name[len(name)-11:] == "-bin.tar.gz"
}

// extractVersionFromFileName extracts version from package file name.
// extractVersionFromFileName 从安装包文件名中提取版本。
func extractVersionFromFileName(name string) string {
	// Format: apache-seatunnel-{version}-bin.tar.gz
	if len(name) < 29 {
		return ""
	}
	return name[17 : len(name)-11]
}

// calculateChecksum calculates SHA256 checksum of a file.
// calculateChecksum 计算文件的 SHA256 校验和。
func calculateChecksum(filePath string) (string, error) {
	file, err := os.Open(filePath)
	if err != nil {
		return "", err
	}
	defer file.Close()

	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}

	return hex.EncodeToString(hash.Sum(nil)), nil
}

// ==================== Package Transfer 安装包传输 ====================

// TransferPackageToAgent transfers a package to an Agent via gRPC
// TransferPackageToAgent 通过 gRPC 将安装包传输到 Agent
func (s *Service) TransferPackageToAgent(ctx context.Context, agentID string, version string, status *InstallationStatus) (remotePath string, err error) {
	localPath := filepath.Join(s.packageDir, packageFileName(version))
	remotePath, _, err = s.transferPackageFileToAgent(ctx, agentID, version, localPath, status)
	return remotePath, err
}

// transferPackageFileToAgent streams localPath to the Agent over the dedicated DownloadPackage RPC
// (raw bytes, gRPC flow control, Agent-side resume/retry and streaming SHA256 verification).
// Reuse is checksum-based: a cached Agent path is offered as a hint only when it was recorded for
// the same CP content, and the Agent skips the download only if its file matches size+SHA256.
// transferPackageFileToAgent 通过专用 DownloadPackage RPC 将 localPath 传给 Agent。
// 复用基于校验和：仅当缓存记录对应相同 CP 内容时才提供 Agent 路径提示，且仅当 Agent 文件大小+SHA256 一致时才跳过下载。
func (s *Service) transferPackageFileToAgent(ctx context.Context, agentID string, version string, localPath string, status *InstallationStatus) (remotePath string, checksum string, err error) {
	logger.InfoF(ctx, "Start transferring package to Agent: agent=%s, version=%s", agentID, version)

	if _, err := os.Stat(localPath); err != nil {
		return "", "", fmt.Errorf("package not found: %s", localPath)
	}

	checksum, size, err := s.cachedPackageChecksum(localPath)
	if err != nil {
		return "", "", fmt.Errorf("failed to calculate checksum: %w", err)
	}
	hint, _ := s.getPreparedPackageRemotePath(agentID, version, localPath, checksum, size)

	lastProgress := -1
	onProgress := func(sent, total int64) {
		if status == nil || total <= 0 {
			return
		}
		progress := int(float64(sent) / float64(total) * 100)
		if progress == lastProgress {
			return
		}
		lastProgress = progress
		s.installMu.Lock()
		status.Message = locale.Pick(ctx, fmt.Sprintf("正在传输安装包... %d%%", progress), fmt.Sprintf("Transferring package... %d%%", progress))
		s.installMu.Unlock()
	}

	remotePath, reused, err := s.agentManager.TransferPackageFile(ctx, agentID, version, localPath, checksum, hint, onProgress)
	if err != nil {
		s.forgetPreparedPackage(agentID, version, localPath)
		return "", "", err
	}
	s.rememberPreparedPackage(agentID, version, localPath, remotePath, checksum, size)

	if reused {
		logger.InfoF(ctx, "Agent already has a matching package, transfer skipped: agent=%s, version=%s, remote_path=%s", agentID, version, remotePath)
		if status != nil {
			s.installMu.Lock()
			status.Message = "Reusing package already on Agent (checksum verified)..."
			s.installMu.Unlock()
		}
	} else {
		logger.InfoF(ctx, "Package transfer completed: agent=%s, version=%s, remote_path=%s", agentID, version, remotePath)
	}

	return remotePath, checksum, nil
}

// ListJavaRuntimes 列出主机上可探测到的 JDK（路径+版本），供安装/扩容/纳管向导下拉选择（AC1b / AC1b2）。
// Agent 不可达或旧版本时返回空列表，不报错，前端进入自定义填写。
// ListJavaRuntimes lists detectable JDKs (path+version) on a host for the install/scale/register wizard dropdown
// (AC1b / AC1b2). An unreachable or old Agent yields an empty list without error so the UI falls back to custom entry.
func (s *Service) ListJavaRuntimes(ctx context.Context, hostID uint) ([]javaruntime.Candidate, error) {
	if s.hostProvider == nil {
		return nil, fmt.Errorf("host provider not configured")
	}
	hostInfo, err := s.hostProvider.GetHostByID(ctx, hostID)
	if err != nil {
		return nil, err
	}
	if s.agentManager == nil || hostInfo.AgentID == "" {
		return []javaruntime.Candidate{}, nil
	}
	success, output, err := s.agentManager.SendCommand(ctx, hostInfo.AgentID, "list_java_homes", javaruntime.ListParams())
	if err != nil {
		logger.WarnF(ctx, "[Installer] list_java_homes failed for host %d: %v", hostID, err)
		return []javaruntime.Candidate{}, nil
	}
	list := javaruntime.ParseList(success, output)
	if list == nil {
		list = []javaruntime.Candidate{}
	}
	return list, nil
}
