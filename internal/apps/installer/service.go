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
	"go.uber.org/zap"
)

const (
	defaultInstallationMaxDuration   = 45 * time.Minute
	maxConsecutiveStatusLookupErrors = 30
)

type activeInstallExecution struct {
	installID string
	cancel    context.CancelFunc
	agentID   string
	commandID string
}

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

type AgentManager interface {
	GetAgentByHostID(hostID uint) (agentID string, connected bool)

	SendInstallCommand(ctx context.Context, agentID string, params map[string]string) (commandID string, err error)

	GetCommandStatus(commandID string) (status string, progress int, message string, err error)

	SendCommand(ctx context.Context, agentID string, commandType string, params map[string]string) (success bool, output string, err error)

	TransferPackageFile(ctx context.Context, agentID string, version string, localPath string, checksum string, cachedRemotePath string, onProgress func(sent, total int64)) (remotePath string, reused bool, err error)
}

type PluginTransferer interface {
	TransferPluginToAgent(ctx context.Context, agentID, pluginName, version, installDir string, profileKeys []string) error

	GetPluginArtifactID(pluginName string) string

	IsPluginDownloaded(name, version string) bool

	DownloadPluginSync(ctx context.Context, pluginName, version, mirror string, profileKeys []string) error

	GetPluginPreparationFingerprint(ctx context.Context, pluginName, version string, profileKeys []string) (string, error)

	RecordInstalledPlugin(ctx context.Context, clusterID uint, pluginName, version string, profileKeys []string) error
}

type HostProvider interface {
	GetHostByID(ctx context.Context, hostID uint) (*HostInfo, error)
}

type NodeStatusUpdater interface {
	UpdateNodeStatusByClusterAndHost(ctx context.Context, clusterID uint, hostID uint, status string) error
}

type NodeStarter interface {
	EnsureNodeForInstallation(ctx context.Context, clusterID uint, hostID uint, role string, installDir string, hazelcastPort int, apiPort int, workerPort int, javaHome string) error
	StartNodeByClusterAndHost(ctx context.Context, clusterID uint, hostID uint) (bool, string, error)
	StartNodeByClusterAndHostAndRole(ctx context.Context, clusterID uint, hostID uint, role string) (bool, string, error)
}

type NodeJVMResolver interface {
	ResolveNodeJVMByClusterAndHostAndRole(ctx context.Context, clusterID uint, hostID uint, role string) (*JVMConfig, error)
}

type ClusterNodeAddress struct {
	HostIP        string
	Role          string
	HazelcastPort int
	WorkerPort    int
}

type ClusterNodeAddressesResolver interface {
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

type EventChannelEnabler interface {
	EnableEventChannelForInstall(ctx context.Context, clusterID uint, version string) error
}

type ConfigInitializer interface {
	EnsureClusterConfigsForHost(ctx context.Context, clusterID uint, hostID uint, installDir string, userID uint) error
}

type MonitorConfigPusher interface {
	PushClusterMonitorConfigToHost(ctx context.Context, clusterID uint, hostID uint) error
}

type HostInfo struct {
	ID          uint       `json:"id"`
	Name        string     `json:"name,omitempty"`
	AgentID     string     `json:"agent_id"`
	AgentStatus string     `json:"agent_status"`
	IPAddress   string     `json:"ip_address,omitempty"`
	LastSeen    *time.Time `json:"last_seen"`
}

func (h *HostInfo) IsOnline(timeout time.Duration) bool {
	if h.LastSeen == nil {
		return false
	}
	return time.Since(*h.LastSeen) < timeout
}

var MirrorURLs = map[MirrorSource]string{
	MirrorAliyun:      "https://mirrors.aliyun.com/apache/seatunnel",
	MirrorApache:      "https://archive.apache.org/dist/seatunnel",
	MirrorHuaweiCloud: "https://mirrors.huaweicloud.com/apache/seatunnel",
}

const ApacheArchiveURL = seatunnel.ArchiveVersionsURL

const VersionCacheDuration = 1 * time.Hour

type Service struct {
	db *gorm.DB

	packageDir string

	tempDir string

	renameFunc func(oldPath, newPath string) error

	installations map[string]*InstallationStatus
	installExecs  map[string]*activeInstallExecution
	installMu     sync.RWMutex

	downloads   map[string]*DownloadTask
	downloadsMu sync.RWMutex

	cachedVersions    []string
	versionsCacheTime time.Time
	versionsMu        sync.RWMutex

	agentManager AgentManager

	hostProvider HostProvider

	pluginTransferer PluginTransferer

	nodeStatusUpdater NodeStatusUpdater

	nodeStarter NodeStarter

	nodeJVMResolver NodeJVMResolver

	nodeAddressesResolver ClusterNodeAddressesResolver
	memberListReconciler  ClusterMemberListReconciler
	ownedPortsResolver    ClusterHostOwnedPortsResolver

	configInitializer ConfigInitializer

	eventChannelEnabler EventChannelEnabler

	monitorPusher MonitorConfigPusher

	heartbeatTimeout time.Duration

	chunkUploadMu sync.Mutex

	preparedAssetMu  sync.Mutex
	preparedPackages map[string]preparedPackageCacheEntry

	packageChecksums map[string]fileChecksumEntry
	preparedPlugins  map[string]time.Time

	extractedBinMu    sync.Mutex
	extractedBinState map[string]extractedBinState

	executionService *executionapp.Service
}

type preparedPackageCacheEntry struct {
	RemotePath string
	Checksum   string
	Size       int64
	UpdatedAt  time.Time
}

type extractedBinState struct {
	Size            int64
	ModTimeUnixNano int64
}

type fileChecksumEntry struct {
	Size    int64
	ModTime time.Time
	Sum     string
}

const preparedAssetCacheTTL = 30 * time.Minute

type PackageChunkUploadRequest struct {
	Version     string
	UploadID    string
	ChunkIndex  int
	TotalChunks int
	TotalSize   int64
	FileName    string
}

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

func NewService(packageDir string, agentManager AgentManager) *Service {
	if packageDir == "" {
		packageDir = config.GetPackagesDir()
	}

	if err := os.MkdirAll(packageDir, 0755); err != nil {
	}

	if err := os.MkdirAll(config.GetTempDir(), 0755); err != nil {
	}

	return &Service{
		packageDir:        packageDir,
		tempDir:           config.GetTempDir(),
		installations:     make(map[string]*InstallationStatus),
		installExecs:      make(map[string]*activeInstallExecution),
		downloads:         make(map[string]*DownloadTask),
		agentManager:      agentManager,
		heartbeatTimeout:  2 * time.Minute,
		preparedPackages:  make(map[string]preparedPackageCacheEntry),
		packageChecksums:  make(map[string]fileChecksumEntry),
		preparedPlugins:   make(map[string]time.Time),
		extractedBinState: make(map[string]extractedBinState),
	}
}

func (s *Service) SetDB(database *gorm.DB) {
	s.db = database
}

func NewServiceWithDefaults() *Service {
	return NewService("", nil)
}

func (s *Service) SetHostProvider(provider HostProvider) {
	s.hostProvider = provider
}

func (s *Service) SetAgentManager(manager AgentManager) {
	s.agentManager = manager
}

func (s *Service) SetPluginTransferer(transferer PluginTransferer) {
	s.pluginTransferer = transferer
}

func (s *Service) SetNodeStatusUpdater(updater NodeStatusUpdater) {
	s.nodeStatusUpdater = updater
}

func (s *Service) SetNodeStarter(starter NodeStarter) {
	s.nodeStarter = starter
}

func (s *Service) SetNodeJVMResolver(resolver NodeJVMResolver) {
	s.nodeJVMResolver = resolver
}

func (s *Service) SetClusterNodeAddressesResolver(resolver ClusterNodeAddressesResolver) {
	s.nodeAddressesResolver = resolver
}

func (s *Service) SetClusterMemberListReconciler(reconciler ClusterMemberListReconciler) {
	s.memberListReconciler = reconciler
}

func (s *Service) SetClusterHostOwnedPortsResolver(resolver ClusterHostOwnedPortsResolver) {
	s.ownedPortsResolver = resolver
}

func (s *Service) SetConfigInitializer(initializer ConfigInitializer) {
	s.configInitializer = initializer
}

func (s *Service) SetEventChannelEnabler(enabler EventChannelEnabler) {
	s.eventChannelEnabler = enabler
}

func (s *Service) SetMonitorPusher(pusher MonitorConfigPusher) {
	s.monitorPusher = pusher
}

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

func (s *Service) SetExecutionService(service *executionapp.Service) {
	if s == nil {
		return
	}
	s.executionService = service
}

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

func (s *Service) getVersions(ctx context.Context) []string {
	s.versionsMu.RLock()
	if len(s.cachedVersions) > 0 && time.Since(s.versionsCacheTime) < VersionCacheDuration {
		versions := s.cachedVersions
		s.versionsMu.RUnlock()
		return versions
	}
	s.versionsMu.RUnlock()

	versions, err := s.fetchVersionsFromApache(ctx)
	if err != nil {
		return seatunnel.FallbackVersions()
	}

	s.versionsMu.Lock()
	s.cachedVersions = versions
	s.versionsCacheTime = time.Now()
	s.versionsMu.Unlock()

	return versions
}

func (s *Service) fetchVersionsFromApache(ctx context.Context) ([]string, error) {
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

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}

	versionRegex := regexp.MustCompile(`<a href="(\d+\.\d+\.\d+(?:-[a-zA-Z0-9]+)?)/?">\d+\.\d+\.\d+(?:-[a-zA-Z0-9]+)?/?</a>`)
	matches := versionRegex.FindAllStringSubmatch(string(body), -1)

	if len(matches) == 0 {
		return nil, fmt.Errorf("no versions found in response")
	}

	versions := make([]string, 0, len(matches))
	for _, match := range matches {
		if len(match) >= 2 {
			version := strings.TrimSuffix(match[1], "/")
			versions = append(versions, version)
		}
	}

	sort.Slice(versions, func(i, j int) bool {
		return compareVersions(versions[i], versions[j]) > 0
	})

	return versions, nil
}

func (s *Service) RefreshVersions(ctx context.Context) ([]string, error) {
	versions, err := s.fetchVersionsFromApache(ctx)
	if err != nil {
		return seatunnel.FallbackVersions(), err
	}

	s.versionsMu.Lock()
	s.cachedVersions = versions
	s.versionsCacheTime = time.Now()
	s.versionsMu.Unlock()

	return versions, nil
}

func (s *Service) ensureBundledConnectors(ctx context.Context, version, localPath string, info os.FileInfo) {
	state := extractedBinState{Size: info.Size(), ModTimeUnixNano: info.ModTime().UnixNano()}
	s.extractedBinMu.Lock()
	previous, seen := s.extractedBinState[localPath]
	if seen && previous == state {
		s.extractedBinMu.Unlock()
		return
	}
	s.extractedBinState[localPath] = state
	s.extractedBinMu.Unlock()
	if _, err := s.extractBundledConnectors(version, localPath); err != nil {
		logger.WarnF(ctx, "[Installer] bundled connectors extraction skipped: version=%s path=%s error=%v", version, localPath, err)
	}
}

func compareVersions(v1, v2 string) int {
	return seatunnel.CompareVersions(v1, v2)
}

func (s *Service) ListAvailableVersions(ctx context.Context) (*AvailableVersions, error) {
	versions := s.getVersions(ctx)

	recommended := seatunnel.RecommendedVersion()
	if len(versions) > 0 && versions[0] != "" {
		recommended = versions[0]
	}

	result := &AvailableVersions{
		Versions:            versions,
		RecommendedVersion:  recommended,
		LocalPackages:       make([]PackageInfo, 0),
		VersionCapabilities: make(map[string]seatunnel.VersionCapabilities),
		StoragePaths:        &StoragePathsInfo{PackagesDir: s.packageDir, PluginsDir: s.pluginsDir(), OfflineBundlesDir: s.offlineBundlesDir()},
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

	entries, err := os.ReadDir(s.packageDir)
	if err != nil {
		return result, nil
	}

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}

		name := entry.Name()
		if !isSeaTunnelPackage(name) {
			continue
		}

		info, err := entry.Info()
		if err != nil {
			continue
		}

		version := extractVersionFromFileName(name)
		if strings.HasSuffix(name, "-bin.tar.gz") && version != "" {
			s.ensureBundledConnectors(ctx, version, filepath.Join(s.packageDir, name), info)
		}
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

	sort.Slice(result.LocalPackages, func(i, j int) bool {
		if cmp := compareVersions(result.LocalPackages[i].Version, result.LocalPackages[j].Version); cmp != 0 {
			return cmp > 0
		}
		return result.LocalPackages[i].FileName < result.LocalPackages[j].FileName
	})
	if len(result.LocalPackages) > 0 && result.LocalPackages[0].Version != "" {
		result.RecommendedVersion = result.LocalPackages[0].Version
	}

	return result, nil
}

func (s *Service) GetPackageInfo(ctx context.Context, version string) (*PackageInfo, error) {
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

		checksum, err := calculateChecksum(localPath)
		if err == nil {
			info.Checksum = checksum
		}
	}
	s.populateSourceInfo(info)

	return info, nil
}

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
	maxBundledConnectorJarBytes    int64 = 512 << 20
	maxBundledConnectorsTotalBytes int64 = 4 << 30
)

func directConnectorJarInArchive(name string) (string, bool) {
	clean := path.Clean(strings.TrimPrefix(strings.ReplaceAll(name, "\\", "/"), "./"))
	parts := strings.Split(strings.Trim(clean, "/"), "/")
	var base string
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

func (s *Service) DeletePackage(ctx context.Context, version string) error {
	fileName := packageFileName(version)
	localPath := filepath.Join(s.packageDir, fileName)

	if _, err := os.Stat(localPath); os.IsNotExist(err) {
		return ErrPackageNotFound
	}

	if err := os.Remove(localPath); err != nil {
		return err
	}
	_ = os.Remove(filepath.Join(s.packageDir, sourcePackageFileName(version)))
	return nil
}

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

var ErrDownloadInProgress = errors.New("download already in progress")

var ErrDownloadNotFound = errors.New("download task not found")

func (s *Service) StartDownload(ctx context.Context, req *DownloadRequest) (*DownloadTask, error) {
	return s.startDownload(ctx, req, "", 0)
}

func (s *Service) startDownload(ctx context.Context, req *DownloadRequest, executionID string, ownerUserID uint64) (*DownloadTask, error) {
	version := strings.TrimSpace(req.Version)
	if !packageVersionRegexp.MatchString(version) {
		return nil, ErrInvalidPackageVersion
	}
	req.Version = version

	s.downloadsMu.Lock()

	if existing, ok := s.downloads[req.Version]; ok {
		if existing.Status == DownloadStatusDownloading || existing.Status == DownloadStatusPending {
			result := cloneDownloadTask(existing)
			s.downloadsMu.Unlock()
			return result, ErrDownloadInProgress
		}
	}

	mirror := req.Mirror
	if mirror == "" {
		mirror = MirrorAliyun
	}

	baseURL, exists := MirrorURLs[mirror]
	if !exists {
		s.downloadsMu.Unlock()
		return nil, ErrInvalidPackageFile
	}
	downloadURL := fmt.Sprintf("%s/%s/%s", baseURL, req.Version, packageFileName(req.Version))
	sourceURL := fmt.Sprintf("%s/%s/%s", baseURL, req.Version, sourcePackageFileName(req.Version))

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
	downloadCtx, cancel := context.WithCancel(locale.WithLocale(context.Background(), locale.FromContext(ctx)))
	task.cancel = cancel
	task.done = make(chan struct{})

	s.downloads[req.Version] = task
	result := cloneDownloadTask(task)
	s.downloadsMu.Unlock()

	go s.runDownload(downloadCtx, task)

	return result, nil
}

func (s *Service) GetDownloadStatus(ctx context.Context, version string) (*DownloadTask, error) {
	s.downloadsMu.RLock()
	defer s.downloadsMu.RUnlock()

	task, ok := s.downloads[version]
	if !ok {
		return nil, ErrDownloadNotFound
	}

	return cloneDownloadTask(task), nil
}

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
		return result, nil
	}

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
		}
	}
	s.downloadsMu.RLock()
	defer s.downloadsMu.RUnlock()
	return cloneDownloadTask(task), nil
}

func (s *Service) ListDownloads(ctx context.Context) []*DownloadTask {
	s.downloadsMu.RLock()
	defer s.downloadsMu.RUnlock()

	tasks := make([]*DownloadTask, 0, len(s.downloads))
	for _, task := range s.downloads {
		tasks = append(tasks, cloneDownloadTask(task))
	}
	return tasks
}

func cloneDownloadTask(task *DownloadTask) *DownloadTask {
	if task == nil {
		return nil
	}
	result := *task
	result.cancel = nil
	result.done = nil
	return &result
}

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

	s.downloadsMu.Lock()
	task.TotalBytes = resp.ContentLength
	s.downloadsMu.Unlock()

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

	buf := make([]byte, 32*1024)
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

			if time.Since(lastUpdate) > 500*time.Millisecond {
				s.downloadsMu.Lock()
				task.DownloadedBytes = downloaded
				if task.TotalBytes > 0 {
					task.Progress = int(downloaded * 100 / task.TotalBytes)
				}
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

	out.Close()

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

func (s *Service) markDownloadCancelled(task *DownloadTask, tempPath string) {
	_ = os.Remove(tempPath)
	s.downloadsMu.Lock()
	defer s.downloadsMu.Unlock()
	now := time.Now()
	task.Status = DownloadStatusCancelled
	task.Message = "Download cancelled"
	task.EndTime = &now
}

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

var DefaultPrecheckPorts = []int{5801, 5802, 8080, 18080}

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
	startedAt := time.Now()
	reqInstallDir := ""
	reqTargetVersion := ""
	var reqPorts []int
	if req != nil {
		reqInstallDir = req.InstallDir
		reqTargetVersion = req.TargetVersion
		reqPorts = req.Ports
	}
	logger.Info(ctx, "host precheck started",
		zap.Uint("host_id", hostID),
		zap.String("install_dir", reqInstallDir),
		zap.Ints("ports", reqPorts),
		zap.String("target_version", reqTargetVersion),
	)

	result := &PrecheckResult{
		Items:         make([]PrecheckItem, 0),
		OverallStatus: CheckStatusPassed,
	}

	agentItem := PrecheckItem{
		Name:    "agent",
		Details: make(map[string]interface{}),
	}

	if s.hostProvider == nil {
		agentItem.Status = CheckStatusFailed
		agentItem.Message = locale.Pick(ctx, "主机提供者未配置", "Host provider not configured")
		result.Items = append(result.Items, agentItem)
		result.OverallStatus = CheckStatusFailed
		result.Summary = locale.Pick(ctx, "预检查失败：主机提供者未配置", "Precheck failed: host provider not configured")
		logger.Warn(ctx, "host precheck failed early",
			zap.Uint("host_id", hostID),
			zap.String("reason", "host_provider_not_configured"),
			zap.Int64("elapsed_ms", time.Since(startedAt).Milliseconds()),
		)
		return result, nil
	}

	hostInfo, err := s.hostProvider.GetHostByID(ctx, hostID)
	if err != nil {
		agentItem.Status = CheckStatusFailed
		agentItem.Message = locale.Pick(ctx, fmt.Sprintf("获取主机信息失败: %v", err), fmt.Sprintf("Failed to get host info: %v", err))
		result.Items = append(result.Items, agentItem)
		result.OverallStatus = CheckStatusFailed
		result.Summary = locale.Pick(ctx, "预检查失败：无法获取主机信息", "Precheck failed: cannot get host info")
		logger.Warn(ctx, "host precheck failed early",
			zap.Uint("host_id", hostID),
			zap.String("reason", "host_not_found"),
			zap.Int64("elapsed_ms", time.Since(startedAt).Milliseconds()),
			zap.Error(err),
		)
		return result, nil
	}

	if hostInfo.AgentStatus != "installed" {
		agentItem.Status = CheckStatusFailed
		agentItem.Message = locale.Pick(ctx, "Agent 未安装", "Agent is not installed")
		result.Items = append(result.Items, agentItem)
		result.OverallStatus = CheckStatusFailed
		result.Summary = locale.Pick(ctx, "预检查失败：Agent 未安装", "Precheck failed: Agent not installed")
		logger.Warn(ctx, "host precheck failed early",
			zap.Uint("host_id", hostID),
			zap.String("host_name", hostInfo.Name),
			zap.String("agent_status", hostInfo.AgentStatus),
			zap.String("reason", "agent_not_installed"),
			zap.Int64("elapsed_ms", time.Since(startedAt).Milliseconds()),
		)
		return result, nil
	}

	if !hostInfo.IsOnline(s.heartbeatTimeout) {
		agentItem.Status = CheckStatusFailed
		agentItem.Message = locale.Pick(ctx, "Agent 离线", "Agent is offline")
		result.Items = append(result.Items, agentItem)
		result.OverallStatus = CheckStatusFailed
		result.Summary = locale.Pick(ctx, "预检查失败：Agent 离线", "Precheck failed: Agent offline")
		logger.Warn(ctx, "host precheck failed early",
			zap.Uint("host_id", hostID),
			zap.String("host_name", hostInfo.Name),
			zap.String("agent_id", hostInfo.AgentID),
			zap.String("reason", "agent_offline"),
			zap.Int64("elapsed_ms", time.Since(startedAt).Milliseconds()),
		)
		return result, nil
	}

	agentItem.Status = CheckStatusPassed
	agentItem.Message = locale.Pick(ctx, "Agent 已安装且在线", "Agent is installed and online")
	result.Items = append(result.Items, agentItem)

	if s.agentManager == nil || hostInfo.AgentID == "" {
		result.Summary = locale.Pick(ctx, "Agent 可用，但无法执行详细检查", "Agent is available, but cannot perform detailed checks")
		logger.Warn(ctx, "host precheck skipped detailed checks",
			zap.Uint("host_id", hostID),
			zap.String("host_name", hostInfo.Name),
			zap.String("reason", "agent_manager_or_id_unavailable"),
			zap.Int64("elapsed_ms", time.Since(startedAt).Milliseconds()),
		)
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
			logger.Warn(ctx, "failed to resolve cluster owned ports for precheck",
				zap.Uint("cluster_id", req.ClusterID),
				zap.Uint("host_id", hostID),
				zap.Error(resolveErr),
			)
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
		return s.finishPrecheckSummary(ctx, hostID, installDir, startedAt, result), nil
	}

	javaParams := map[string]string{
		"sub_command":             "check_java",
		javaruntime.ParamJavaHome: "",
	}
	success, output, err = s.agentManager.SendCommand(ctx, hostInfo.AgentID, "check_java", javaParams)
	if err != nil {
		javaItem.Status = CheckStatusWarning
		javaItem.Message = locale.Pick(ctx, fmt.Sprintf("检查 Java 失败: %v", err), fmt.Sprintf("Failed to check Java: %v", err))
	} else if !success {
		javaItem.Status = CheckStatusFailed
		javaItem.Message = locale.Pick(ctx, fmt.Sprintf("Java 未安装。请安装 Java %d+。", minJavaMajor), fmt.Sprintf("Java is not installed. Please install Java %d+.", minJavaMajor))
		if rt := javaruntime.Interpret("", success, output); rt != nil && rt.Version > 0 && rt.Message != "" {
			javaItem.Message = rt.Message
			javaItem.Details["detected_version"] = rt.Version
		}
		if output != "" {
			javaItem.Details["output"] = output
		}
		result.OverallStatus = CheckStatusFailed
	} else {
		javaItem.Details["output"] = output

		javaVersion := parseJavaVersionFromOutput(output)
		javaItem.Details["detected_version"] = javaVersion
		if rt := javaruntime.Interpret("", success, output); rt.JavaHome != "" || rt.JavaBin != "" {
			javaItem.Details["java_home"] = rt.JavaHome
			javaItem.Details["java_bin"] = rt.JavaBin
			javaItem.Details["java_home_source"] = javaruntime.SourceDetected
		}

		switch javaruntime.StatusForTarget(javaVersion, targetVersion) {
		case javaruntime.StatusPassed:
			javaItem.Status = CheckStatusPassed
			javaItem.Message = locale.Pick(ctx, fmt.Sprintf("Java %d 已安装（支持）", javaVersion), fmt.Sprintf("Java %d is installed (supported)", javaVersion))
		case javaruntime.StatusFailed:
			javaItem.Status = CheckStatusFailed
			if javaVersion > javaRequirement.MaxSupported {
				javaItem.Message = fmt.Sprintf("Java %d is installed but exceeds the maximum supported Java %d (JDK 24+ removed Subject.getSubject / JEP 486). Please use JDK 8, 11, 17 or 21. / Java %d 已安装，但超过最高支持版本 Java %d（JDK 24+ 移除 Subject.getSubject / JEP 486）。请改用 JDK 8 / 11 / 17 / 21。", javaVersion, javaRequirement.MaxSupported, javaVersion, javaRequirement.MaxSupported)
			} else {
				javaItem.Message = locale.Pick(ctx, fmt.Sprintf("Java %d 已安装，但 SeaTunnel %s 要求 Java %d+。", javaVersion, targetVersion, minJavaMajor), fmt.Sprintf("Java %d is installed but SeaTunnel %s requires Java %d+.", javaVersion, targetVersion, minJavaMajor))
			}
			result.OverallStatus = CheckStatusFailed
		case javaruntime.StatusWarning:
			javaItem.Status = CheckStatusWarning
			if javaVersion <= 0 {
				javaItem.Message = locale.Pick(ctx, "Java 已安装但无法确定版本", "Java is installed but version cannot be determined")
			} else {
				javaItem.Message = locale.Pick(ctx, fmt.Sprintf("Java %d 已安装。推荐：Java %s。", javaVersion, javaRequirement.RecommendedText(" 或 ")), fmt.Sprintf("Java %d is installed. Recommended: Java %s.", javaVersion, javaRequirement.RecommendedText(" or ")))
			}
		}
	}
	result.Items = append(result.Items, javaItem)
	return s.finishPrecheckSummary(ctx, hostID, installDir, startedAt, result), nil
}

func (s *Service) finishPrecheckSummary(ctx context.Context, hostID uint, installDir string, startedAt time.Time, result *PrecheckResult) *PrecheckResult {
	passedCount := 0
	failedCount := 0
	warningCount := 0
	failedItems := make([]string, 0)
	warningItems := make([]string, 0)
	for _, item := range result.Items {
		switch item.Status {
		case CheckStatusPassed:
			passedCount++
		case CheckStatusFailed:
			failedCount++
			failedItems = append(failedItems, item.Name)
		case CheckStatusWarning:
			warningCount++
			warningItems = append(warningItems, item.Name)
		}
	}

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

	fields := []zap.Field{
		zap.Uint("host_id", hostID),
		zap.String("install_dir", installDir),
		zap.String("status", string(result.OverallStatus)),
		zap.Int("passed", passedCount),
		zap.Int("failed", failedCount),
		zap.Int("warnings", warningCount),
		zap.Int64("elapsed_ms", time.Since(startedAt).Milliseconds()),
	}
	if len(failedItems) > 0 {
		fields = append(fields, zap.Strings("failed_items", failedItems))
		for _, item := range result.Items {
			if item.Status == CheckStatusFailed {
				if reason, ok := item.Details["agent_message"].(string); ok && reason != "" {
					fields = append(fields, zap.String(item.Name+"_reason", reason))
				}
				if ports, ok := item.Details["unavailable_ports"].([]int); ok && len(ports) > 0 {
					fields = append(fields, zap.Ints("unavailable_ports", ports))
				}
			}
		}
	}
	if len(warningItems) > 0 {
		fields = append(fields, zap.Strings("warning_items", warningItems))
	}
	if result.OverallStatus == CheckStatusPassed {
		logger.Info(ctx, "host precheck completed", fields...)
	} else {
		logger.Warn(ctx, "host precheck completed with issues", fields...)
	}
	return result
}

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
	switch javaruntime.StatusForTarget(rt.Version, targetVersion) {
	case javaruntime.StatusPassed:
		item.Status = CheckStatusPassed
		item.Message = fmt.Sprintf("节点 %s 使用 JDK %s，Java %d（支持）/ Node %s uses JDK %s, Java %d (supported)", nodeName, rt.JavaBin, rt.Version, nodeName, rt.JavaBin, rt.Version)
	case javaruntime.StatusFailed:
		item.Status = CheckStatusFailed
		if rt.Version > javaruntime.MaxSupportedMajor(targetVersion) {
			item.Message = fmt.Sprintf("节点 %s 的 Java %d 超过最高支持版本 %d（JDK 24+ 移除 Subject.getSubject / JEP 486，SeaTunnel 无法启动），请改用 JDK 8 / 11 / 17 / 21 / Node %s runs Java %d, above the maximum supported Java %d (JDK 24+ removed Subject.getSubject / JEP 486; SeaTunnel cannot start). Use JDK 8, 11, 17 or 21", nodeName, rt.Version, javaruntime.MaxSupportedMajor(targetVersion), nodeName, rt.Version, javaruntime.MaxSupportedMajor(targetVersion))
		} else {
			item.Message = locale.Pick(ctx, fmt.Sprintf("节点 %s 的 Java %d 低于 SeaTunnel %s 要求的 Java %d+", nodeName, rt.Version, targetVersion, javaruntime.MinSupportedMajor(targetVersion)), fmt.Sprintf("Node %s runs Java %d but SeaTunnel %s requires Java %d+", nodeName, rt.Version, targetVersion, javaruntime.MinSupportedMajor(targetVersion)))
		}
	default:
		recommended := seatunnel.JavaRequirementForVersion(targetVersion)
		item.Status = CheckStatusWarning
		item.Message = locale.Pick(ctx, fmt.Sprintf("节点 %s 使用 JDK %s，Java %d，推荐 %s", nodeName, rt.JavaBin, rt.Version, recommended.RecommendedText(" 或 ")), fmt.Sprintf("Node %s uses JDK %s, Java %d; Java %s is recommended", nodeName, rt.JavaBin, rt.Version, recommended.RecommendedText(" or ")))
	}
	if rt.Status == javaruntime.StatusFailed {
		item.Status = CheckStatusFailed
		item.Message = rt.FailureMessage(nodeName)
	}
}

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

type javaCheckResponse struct {
	Success bool              `json:"success"`
	Message string            `json:"message"`
	Details map[string]string `json:"details"`
}

func parseJavaVersionFromOutput(output string) int {
	output = strings.TrimSpace(output)

	if strings.HasPrefix(output, "{") {
		var resp javaCheckResponse
		if err := json.Unmarshal([]byte(output), &resp); err == nil {
			if versionStr, ok := resp.Details["installed_version"]; ok {
				var version int
				fmt.Sscanf(versionStr, "%d", &version)
				if version > 0 {
					return version
				}
			}
		}
	}

	if strings.Contains(output, "java_version=") {
		parts := strings.Split(output, "java_version=")
		if len(parts) >= 2 {
			versionStr := strings.TrimSpace(parts[1])
			versionStr = strings.Split(versionStr, "\n")[0]
			versionStr = strings.Split(versionStr, " ")[0]
			var version int
			fmt.Sscanf(versionStr, "%d", &version)
			if version > 0 {
				return version
			}
		}
	}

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

	if existing, ok := s.installations[req.HostID]; ok && existing.Status == StepStatusRunning {
		if activeExec, active := s.installExecs[req.HostID]; active && activeExec != nil && activeExec.installID == existing.ID {
			logger.Warn(ctx, "installation rejected: host already has an active installation",
				zap.String("host_id", req.HostID),
				zap.String("requested_cluster_id", strings.TrimSpace(req.ClusterID)),
				zap.String("requested_role", string(req.NodeRole)),
				zap.String("existing_install_id", existing.ID),
				zap.String("existing_cluster_id", existing.ClusterID),
				zap.String("existing_step", string(existing.CurrentStep)),
				zap.Int("existing_progress", existing.Progress),
				zap.Duration("existing_elapsed", time.Since(existing.StartTime)),
			)
			return nil, ErrInstallationInProgress
		}
		now := time.Now()
		existing.Status = StepStatusFailed
		existing.Error = "orphaned installation superseded by new request"
		existing.EndTime = &now
		logger.Warn(ctx, "recovered orphaned running installation state before starting new request",
			zap.String("host_id", req.HostID),
			zap.String("orphaned_install_id", existing.ID),
			zap.String("orphaned_step", string(existing.CurrentStep)),
		)
	}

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

	baseCtx := locale.WithLocale(context.Background(), locale.FromContext(ctx))
	if reqID := logger.RequestIDFromContext(ctx); reqID != "" {
		baseCtx = logger.WithRequestID(baseCtx, reqID)
	}
	baseCtx = logger.WithFields(baseCtx,
		zap.String("install_id", status.ID),
		zap.String("host_id", req.HostID),
		zap.String("cluster_id", status.ClusterID),
		zap.String("role", string(req.NodeRole)),
		zap.String("version", req.Version),
	)
	runCtx, cancel := context.WithTimeout(baseCtx, defaultInstallationMaxDuration)

	s.installations[req.HostID] = status
	s.installExecs[req.HostID] = &activeInstallExecution{
		installID: status.ID,
		cancel:    cancel,
	}

	go s.runInstallation(runCtx, req, status)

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

func (s *Service) RetryStep(ctx context.Context, hostID uint, step string) (*InstallationStatus, error) {
	s.installMu.Lock()
	defer s.installMu.Unlock()

	hostIDStr := fmt.Sprintf("%d", hostID)
	status, ok := s.installations[hostIDStr]
	if !ok {
		return nil, ErrInstallationNotFound
	}

	for i := range status.Steps {
		if status.Steps[i].Name == step {
			status.Steps[i].Status = StepStatusPending
			status.Steps[i].Error = ""
			break
		}
	}

	status.Status = StepStatusRunning
	status.Error = ""

	return status, nil
}

func (s *Service) CancelInstallation(ctx context.Context, hostID uint) (*InstallationStatus, error) {
	hostIDStr := fmt.Sprintf("%d", hostID)

	s.installMu.Lock()
	status, ok := s.installations[hostIDStr]
	if !ok {
		s.installMu.Unlock()
		return nil, ErrInstallationNotFound
	}

	var cancelFn context.CancelFunc
	if execState, exists := s.installExecs[hostIDStr]; exists && execState != nil && execState.installID == status.ID {
		cancelFn = execState.cancel
		delete(s.installExecs, hostIDStr)
	}

	now := time.Now()
	cancelMsg := locale.Pick(ctx, "安装已取消", "Installation cancelled")
	if status.Status == StepStatusRunning {
		status.Status = StepStatusFailed
		status.Message = cancelMsg
		status.Error = cancelMsg
		status.EndTime = &now
	}
	s.installMu.Unlock()

	if cancelFn != nil {
		cancelFn()
	}

	logger.Info(ctx, "installation cancellation signalled",
		zap.Uint("host_id", hostID),
		zap.String("install_id", status.ID),
		zap.String("cluster_id", status.ClusterID),
		zap.String("step", string(status.CurrentStep)),
		zap.Duration("elapsed", time.Since(status.StartTime)),
	)

	return status, nil
}

func (s *Service) finishInstallationRuntime(hostID string, status *InstallationStatus) {
	if status == nil {
		return
	}
	s.installMu.Lock()
	defer s.installMu.Unlock()
	if execState, exists := s.installExecs[hostID]; exists && execState != nil && execState.installID == status.ID {
		if execState.cancel != nil {
			execState.cancel()
		}
		delete(s.installExecs, hostID)
	}
	if status.Status == StepStatusRunning {
		now := time.Now()
		status.Status = StepStatusFailed
		if status.Error == "" {
			status.Error = "installation terminated unexpectedly"
		}
		status.EndTime = &now
	}
}

func (s *Service) runInstallation(ctx context.Context, req *InstallationRequest, status *InstallationStatus) {
	defer s.finishInstallationRuntime(req.HostID, status)

	var selectedPlugins []string
	if req.Connector != nil {
		selectedPlugins = req.Connector.SelectedPlugins
	}
	logger.Info(ctx, "installation started",
		zap.String("mode", string(req.InstallMode)),
		zap.String("mirror", string(req.Mirror)),
		zap.String("deployment_mode", string(req.DeploymentMode)),
		zap.String("install_dir", req.InstallDir),
		zap.String("java_home", req.JavaHome),
		zap.Int("cluster_port", req.ClusterPort),
		zap.Int("worker_port", req.WorkerPort),
		zap.Int("http_port", req.HTTPPort),
		zap.Strings("master_addresses", req.MasterAddresses),
		zap.Strings("worker_addresses", req.WorkerAddresses),
		zap.Strings("plugins", selectedPlugins),
		zap.Bool("defer_node_start", req.DeferNodeStart),
	)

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

	var localPackagePath string

	if req.InstallMode == InstallModeOnline {
		localPackagePath = filepath.Join(s.packageDir, packageFileName(req.Version))

		if _, err := os.Stat(localPackagePath); os.IsNotExist(err) {
			logger.InfoF(ctx, "Package not found locally, starting download: version=%s", req.Version)

			s.installMu.Lock()
			status.Message = "Downloading package to Control Plane..."
			s.installMu.Unlock()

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

				select {
				case <-ctx.Done():
					s.installMu.Lock()
					if status.Status == StepStatusRunning {
						now := time.Now()
						status.Status = StepStatusFailed
						status.Error = locale.Pick(ctx, "安装已取消", "Installation cancelled")
						status.EndTime = &now
					}
					s.installMu.Unlock()
					logger.Info(ctx, "installation aborted while waiting for package download", zap.Error(ctx.Err()))
					return
				case <-time.After(time.Second):
				}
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
			s.installMu.Lock()
			status.Message = locale.Pick(ctx, "正在传输安装包到 Agent...", "Transferring package to Agent...")
			s.installMu.Unlock()

			remotePath, checksum, err := s.transferPackageFileToAgent(ctx, agentID, req.Version, localPackagePath, status)
			if err != nil {
				s.forgetPreparedPackage(agentID, req.Version, localPackagePath)
				if req.InstallMode == InstallModeOnline {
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
				logger.InfoF(ctx, "Package transfer succeeded: remote_path=%s", remotePath)
				req.PackagePath = remotePath
				req.PackageChecksum = checksum
			}
		}
	}

	if req.Connector != nil && len(req.Connector.SelectedPlugins) > 0 && s.pluginTransferer != nil {
		s.installMu.Lock()
		status.Message = locale.Pick(ctx, "正在传输插件到 Agent...", "Transferring plugins to Agent...")
		s.installMu.Unlock()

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

			logger.InfoF(
				ctx, "Preparing plugin package: %s, profiles=%v, mirror=%s", pluginName, selectedProfileKeys, pluginMirror)
			if err := s.pluginTransferer.DownloadPluginSync(ctx, pluginName, req.Version, pluginMirror, selectedProfileKeys); err != nil {
				logger.WarnF(ctx, "Failed to prepare plugin, skipping: %s, error=%v", pluginName, err)
				continue
			}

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

	params := buildInstallParams(req)

	commandID, err := s.agentManager.SendInstallCommand(ctx, agentID, params)
	if err != nil {
		logger.Error(ctx, "failed to dispatch install command to agent",
			zap.String("agent_id", agentID),
			zap.Error(err),
		)
		s.installMu.Lock()
		now := time.Now()
		status.Status = StepStatusFailed
		status.Error = fmt.Sprintf("Failed to send install command: %v", err)
		status.EndTime = &now
		s.installMu.Unlock()
		return
	}

	s.installMu.Lock()
	if execState, exists := s.installExecs[req.HostID]; exists && execState != nil && execState.installID == status.ID {
		execState.agentID = agentID
		execState.commandID = commandID
	}
	s.installMu.Unlock()

	ctx = logger.WithFields(ctx, zap.String("agent_id", agentID), zap.String("command_id", commandID))
	logger.Info(ctx, "install command dispatched to agent")

	s.pollInstallationStatus(ctx, hostID, commandID, status, agentID, req)
}

func (s *Service) pollInstallationStatus(ctx context.Context, hostID uint, commandID string, status *InstallationStatus, agentID string, req *InstallationRequest) {
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	lastLoggedStep := ""
	stepStartedAt := time.Now()
	consecutiveErrors := 0
	var disconnectedSince time.Time

	for {
		select {
		case <-ctx.Done():
			s.installMu.Lock()
			if status.Status == StepStatusRunning {
				now := time.Now()
				status.Status = StepStatusFailed
				if errors.Is(ctx.Err(), context.DeadlineExceeded) {
					status.Error = locale.Pick(ctx, "安装超时", "Installation timed out")
				} else {
					status.Error = locale.Pick(ctx, "安装已取消", "Installation cancelled")
				}
				status.EndTime = &now
			}
			s.installMu.Unlock()
			logger.Warn(ctx, "installation polling stopped",
				zap.String("last_step", lastLoggedStep),
				zap.Duration("elapsed", time.Since(status.StartTime)),
				zap.Error(ctx.Err()),
			)
			return

		case <-ticker.C:
			cmdStatus, progress, message, err := s.agentManager.GetCommandStatus(commandID)
			if err != nil {
				consecutiveErrors++
				if consecutiveErrors >= maxConsecutiveStatusLookupErrors {
					errMsg := locale.Pick(ctx, "控制面丢失安装命令状态，请重试安装", "Installation command state lost on control plane; please retry")
					s.installMu.Lock()
					now := time.Now()
					status.Status = StepStatusFailed
					status.Error = errMsg
					status.EndTime = &now
					s.installMu.Unlock()
					logger.Error(ctx, "installation aborted after repeated command status lookup failures",
						zap.Int("consecutive_errors", consecutiveErrors),
						zap.String("last_step", lastLoggedStep),
						zap.Duration("elapsed", time.Since(status.StartTime)),
						zap.Error(err),
					)
					return
				}
				continue
			}
			consecutiveErrors = 0

			if currentAgentID, connected := s.agentManager.GetAgentByHostID(hostID); !connected || currentAgentID == "" {
				if disconnectedSince.IsZero() {
					disconnectedSince = time.Now()
				} else if s.heartbeatTimeout > 0 && time.Since(disconnectedSince) >= s.heartbeatTimeout {
					errMsg := locale.Pick(ctx, "安装过程中主机 Agent 断开连接超时", "Host agent disconnected and timed out during installation")
					s.installMu.Lock()
					now := time.Now()
					status.Status = StepStatusFailed
					status.Error = errMsg
					status.EndTime = &now
					s.installMu.Unlock()
					logger.Error(ctx, "installation aborted because host agent remained disconnected",
						zap.String("last_step", lastLoggedStep),
						zap.Duration("disconnected_for", time.Since(disconnectedSince)),
						zap.Duration("elapsed", time.Since(status.StartTime)),
					)
					return
				}
			} else {
				disconnectedSince = time.Time{}
			}

			s.installMu.Lock()
			status.Progress = progress
			status.Message = message
			if warningMessage := extractInstallationWarning(message); warningMessage != "" {
				appendInstallationWarning(status, warningMessage)
			}

			currentStep := parseStepFromMessage(message)
			if currentStep != "" {
				status.CurrentStep = InstallStep(currentStep)
				updateStepStatus(status, currentStep, progress, message)
			}
			activeStep := string(status.CurrentStep)

			if currentStep != "" && currentStep != lastLoggedStep {
				prevStep := lastLoggedStep
				prevElapsed := time.Since(stepStartedAt)
				lastLoggedStep = currentStep
				stepStartedAt = time.Now()
				if prevStep == "" {
					logger.Info(ctx, "agent install step started",
						zap.String("step", currentStep),
						zap.Int("progress", progress),
					)
				} else {
					logger.Info(ctx, "agent install step transitioned",
						zap.String("prev_step", prevStep),
						zap.Duration("prev_step_elapsed", prevElapsed),
						zap.String("step", currentStep),
						zap.Int("progress", progress),
					)
				}
			}

			switch cmdStatus {
			case "success":
				now := time.Now()
				status.Progress = 100
				if len(status.Warnings) > 0 {
					status.Message = locale.Pick(ctx, "安装完成，但存在警告，正在启动集群...", "Installation completed with warnings, starting cluster...")
				} else {
					status.Message = locale.Pick(ctx, "安装完成，正在启动集群...", "Installation completed, starting cluster...")
				}
				for j := range status.Steps {
					status.Steps[j].Status = StepStatusSuccess
					status.Steps[j].Progress = 100
					status.Steps[j].EndTime = &now
				}
				warningCount := len(status.Warnings)
				s.installMu.Unlock()
				logger.Info(ctx, "agent installation steps succeeded",
					zap.Duration("elapsed", time.Since(status.StartTime)),
					zap.Int("warnings", warningCount),
				)

				s.startClusterAfterInstall(ctx, agentID, req, status)
				return

			case "failed":
				now := time.Now()
				status.Status = StepStatusFailed
				status.Error = message
				status.EndTime = &now
				s.installMu.Unlock()
				logger.Error(ctx, "agent installation failed",
					zap.String("failed_step", activeStep),
					zap.Duration("elapsed", time.Since(status.StartTime)),
					zap.String("error", message),
				)
				return

			case "cancelled":
				now := time.Now()
				status.Status = StepStatusFailed
				status.Error = locale.Pick(ctx, "安装已取消", "Installation cancelled")
				status.EndTime = &now
				s.installMu.Unlock()
				logger.Info(ctx, "agent installation cancelled",
					zap.String("step", activeStep),
					zap.Duration("elapsed", time.Since(status.StartTime)),
				)
				return

			case "running":
			}
			s.installMu.Unlock()
		}
	}
}

func (s *Service) startClusterAfterInstall(ctx context.Context, agentID string, req *InstallationRequest, status *InstallationStatus) {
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

	nodeRole := string(req.NodeRole)
	if nodeRole == "" {
		nodeRole = "unknown"
	}

	logger.InfoF(ctx, "Starting node: cluster=%s, host=%s, role=%s, agent=%s", req.ClusterID, req.HostID, nodeRole, agentID)

	s.installMu.Lock()
	status.Message = locale.Pick(ctx, fmt.Sprintf("正在启动 SeaTunnel 节点 (%s)...", nodeRole), fmt.Sprintf("Starting SeaTunnel node (%s)...", nodeRole))
	s.installMu.Unlock()

	clusterID, clusterErr := parseClusterID(req.ClusterID)
	hostID, hostErr := parseHostID(req.HostID)
	if clusterErr != nil || hostErr != nil {
		logger.ErrorF(ctx, "Failed to parse IDs: cluster=%s, host=%s, role=%s, clusterErr=%v, hostErr=%v", req.ClusterID, req.HostID, nodeRole, clusterErr, hostErr)
		s.markPostInstallFailure(status, fmt.Sprintf("Installation completed but failed to start node (%s): invalid cluster or host ID", nodeRole))
		return
	}

	if s.nodeStarter == nil {
		logger.ErrorF(ctx, "nodeStarter not configured: cluster=%d, host=%d, role=%s", clusterID, hostID, nodeRole)
		s.markPostInstallFailure(status, fmt.Sprintf("Installation completed but failed to start node (%s): nodeStarter not configured", nodeRole))
		return
	}

	nodeHazelcastPort := req.ClusterPort
	if req.DeploymentMode == DeploymentModeSeparated && nodeRole == string(NodeRoleWorker) {
		nodeHazelcastPort = req.WorkerPort
	}
	if err := s.nodeStarter.EnsureNodeForInstallation(ctx, clusterID, hostID, nodeRole, req.InstallDir, nodeHazelcastPort, req.HTTPPort, req.WorkerPort, req.JavaHome); err != nil {
		logger.ErrorF(ctx, "Failed to register installed node: cluster=%d, host=%d, role=%s, error=%v", clusterID, hostID, nodeRole, err)
		s.markPostInstallFailure(status, fmt.Sprintf("Installation completed but failed to register node (%s): %v", nodeRole, err))
		return
	}

	if req.DeferNodeStart {
		s.markDeferredStartComplete(status, nodeRole)
		logger.InfoF(ctx, "Node registered; startup deferred to caller: cluster=%d, host=%d, role=%s", clusterID, hostID, nodeRole)
		return
	}

	if s.registerInstalledConfigs(ctx, clusterID, hostID, req, status) {
		s.enableInstalledEventChannel(ctx, clusterID, req, status)
	}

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

	s.pushMonitorConfigToHost(ctx, clusterID, hostID)

	if s.memberListReconciler != nil {
		if err := s.memberListReconciler.ReconcileClusterMemberList(ctx, clusterID); err != nil {
			logger.WarnF(ctx, "Member-list reconcile failed: cluster=%d, err=%v", clusterID, err)
			appendInstallationWarning(status, fmt.Sprintf(locale.Pick(ctx, "警告：member-list 对账失败（%v），可用配置同步刷新节点成员列表", "Warning: member-list reconcile failed (%v); run config sync to refresh node member lists"), err))
		}
	}

	if s.pluginTransferer != nil && req.Connector != nil && len(req.Connector.SelectedPlugins) > 0 {
		for _, pluginName := range req.Connector.SelectedPlugins {
			var selectedProfiles []string
			if req.Connector.SelectedPluginProfiles != nil {
				selectedProfiles = normalizeProfileKeys(req.Connector.SelectedPluginProfiles[pluginName])
			}
			if err := s.pluginTransferer.RecordInstalledPlugin(ctx, clusterID, pluginName, req.Version, selectedProfiles); err != nil {
				logger.DebugF(ctx, "[Installer] 记录插件时出现问题（可能已存在）/ Issue recording plugin (may already exist): cluster=%d, plugin=%s, error=%v",
					clusterID, pluginName, err)
			}
		}
	}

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

func shouldEnableEventChannel(req *InstallationRequest) bool {
	if req == nil || !seatunnel.SupportsNonTerminalJobStateEvents(req.Version) {
		return false
	}
	if req.EnableEventChannel == nil {
		return true
	}
	return *req.EnableEventChannel
}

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

func updateStepStatus(status *InstallationStatus, currentStep string, progress int, message string) {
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

	for j := 0; j < currentIdx; j++ {
		if status.Steps[j].Status != StepStatusSuccess {
			status.Steps[j].Status = StepStatusSuccess
			status.Steps[j].Progress = 100
			status.Steps[j].EndTime = &now
		}
	}

	if status.Steps[currentIdx].Status != StepStatusRunning {
		status.Steps[currentIdx].Status = StepStatusRunning
		status.Steps[currentIdx].StartTime = &now
	}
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

func buildInstallParams(req *InstallationRequest) map[string]string {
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

	if req.JVM != nil {
		logger.InfoF(context.Background(), "[Installer] JVM config received: hybrid=%d, master=%d, worker=%d",
			req.JVM.HybridHeapSize, req.JVM.MasterHeapSize, req.JVM.WorkerHeapSize)
		params["jvm_hybrid_heap"] = fmt.Sprintf("%d", req.JVM.HybridHeapSize)
		params["jvm_master_heap"] = fmt.Sprintf("%d", req.JVM.MasterHeapSize)
		params["jvm_worker_heap"] = fmt.Sprintf("%d", req.JVM.WorkerHeapSize)
	} else {
		logger.InfoF(context.Background(), "[Installer] JVM config is nil, using defaults")
	}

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
		if req.Checkpoint.KerberosPrincipal != "" {
			params["checkpoint_kerberos_principal"] = req.Checkpoint.KerberosPrincipal
		}
		if req.Checkpoint.KerberosKeytabFilePath != "" {
			params["checkpoint_kerberos_keytab_path"] = req.Checkpoint.KerberosKeytabFilePath
		}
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
		if req.Checkpoint.S3PathStyleAccess != nil {
			params["checkpoint_s3_path_style_access"] = fmt.Sprintf("%t", *req.Checkpoint.S3PathStyleAccess)
		}
		if req.Checkpoint.S3SSLEnabled != nil {
			params["checkpoint_s3_ssl_enabled"] = fmt.Sprintf("%t", *req.Checkpoint.S3SSLEnabled)
		}
	}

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
		if req.IMAP.S3PathStyleAccess != nil {
			params["imap_s3_path_style_access"] = fmt.Sprintf("%t", *req.IMAP.S3PathStyleAccess)
		}
		if req.IMAP.S3SSLEnabled != nil {
			params["imap_s3_ssl_enabled"] = fmt.Sprintf("%t", *req.IMAP.S3SSLEnabled)
		}
	}

	if req.Connector != nil && req.Connector.InstallConnectors {
		params["install_connectors"] = "true"
		if len(req.Connector.SelectedPlugins) > 0 {
			params["selected_plugins"] = strings.Join(req.Connector.SelectedPlugins, ",")
		}
	}

	return params
}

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

func getDownloadURLs(version string) map[MirrorSource]string {
	urls := make(map[MirrorSource]string)
	for mirror, baseURL := range MirrorURLs {
		urls[mirror] = fmt.Sprintf("%s/%s/%s", baseURL, version, packageFileName(version))
	}
	return urls
}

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

func isSeaTunnelPackage(name string) bool {
	return len(name) > 20 && name[:17] == "apache-seatunnel-" && name[len(name)-11:] == "-bin.tar.gz"
}

func extractVersionFromFileName(name string) string {
	if len(name) < 29 {
		return ""
	}
	return name[17 : len(name)-11]
}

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

func (s *Service) TransferPackageToAgent(ctx context.Context, agentID string, version string, status *InstallationStatus) (remotePath string, err error) {
	localPath := filepath.Join(s.packageDir, packageFileName(version))
	remotePath, _, err = s.transferPackageFileToAgent(ctx, agentID, version, localPath, status)
	return remotePath, err
}

func (s *Service) transferPackageFileToAgent(ctx context.Context, agentID string, version string, localPath string, status *InstallationStatus) (remotePath string, checksum string, err error) {
	transferStart := time.Now()
	if _, err := os.Stat(localPath); err != nil {
		return "", "", fmt.Errorf("package not found: %s", localPath)
	}

	checksum, size, err := s.cachedPackageChecksum(localPath)
	if err != nil {
		return "", "", fmt.Errorf("failed to calculate checksum: %w", err)
	}
	hint, _ := s.getPreparedPackageRemotePath(agentID, version, localPath, checksum, size)

	logger.Info(ctx, "transferring package to agent",
		zap.String("agent_id", agentID),
		zap.String("local_path", localPath),
		zap.Int64("size_bytes", size),
		zap.String("sha256", checksum),
	)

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

	logger.Info(ctx, "package ready on agent",
		zap.String("agent_id", agentID),
		zap.String("remote_path", remotePath),
		zap.Bool("reused_cache", reused),
		zap.Int64("size_bytes", size),
		zap.Duration("elapsed", time.Since(transferStart)),
	)
	if reused && status != nil {
		s.installMu.Lock()
		status.Message = "Reusing package already on Agent (checksum verified)..."
		s.installMu.Unlock()
	}

	return remotePath, checksum, nil
}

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
