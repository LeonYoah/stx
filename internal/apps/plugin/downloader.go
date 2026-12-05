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

package plugin

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/LeonYoah/stx/internal/pkg/locale"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/LeonYoah/stx/internal/logger"
	"go.uber.org/zap"
)

var (
	ErrDownloadFailed     = errors.New("download failed")
	ErrChecksumMismatch   = errors.New("checksum mismatch")
	ErrFileNotFound       = errors.New("file not found on server")
	ErrDownloadCancelled  = errors.New("download cancelled")
	ErrDownloadInProgress = errors.New("download already in progress")

	errTransportFailed = errors.New("transport failure")
)

type httpStatusError struct {
	code int
}

func (e httpStatusError) Error() string {
	return fmt.Sprintf("%s: HTTP %d", ErrDownloadFailed, e.code)
}

func (e httpStatusError) Unwrap() error { return ErrDownloadFailed }

type transportError struct{ err error }

func (e transportError) Error() string { return fmt.Sprintf("failed to download: %s", e.err) }
func (e transportError) Unwrap() []error {
	return []error{errTransportFailed, e.err}
}

func shouldTryNextMirror(err error) bool {
	if errors.Is(err, ErrFileNotFound) {
		return true
	}
	var hs httpStatusError
	if errors.As(err, &hs) {
		return hs.code == http.StatusForbidden || hs.code == http.StatusTooManyRequests || hs.code >= http.StatusInternalServerError
	}
	return errors.Is(err, errTransportFailed)
}

type DownloadProgress struct {
	PluginName          string                    `json:"plugin_name"`
	Version             string                    `json:"version"`
	Status              string                    `json:"status"`
	Progress            int                       `json:"progress"`
	CurrentStep         string                    `json:"current_step"`
	CurrentArtifact     string                    `json:"current_artifact,omitempty"`
	CurrentArtifactKind string                    `json:"current_artifact_kind,omitempty"`
	DownloadedBytes     int64                     `json:"downloaded_bytes"`
	TotalBytes          int64                     `json:"total_bytes"`
	Speed               int64                     `json:"speed"`
	Message             string                    `json:"message,omitempty"`
	Error               string                    `json:"error,omitempty"`
	StartTime           time.Time                 `json:"start_time"`
	EndTime             *time.Time                `json:"end_time,omitempty"`
	ConnectorCount      int                       `json:"connector_count,omitempty"`
	ConnectorCompleted  int                       `json:"connector_completed,omitempty"`
	DependencyCount     int                       `json:"dependency_count,omitempty"`
	DependencyCompleted int                       `json:"dependency_completed,omitempty"`
	DependencyFailures  []PluginDependencyFailure `json:"dependency_failures,omitempty"`
	SelectedProfileKeys []string                  `json:"selected_profile_keys,omitempty"`
}

type ProgressCallback func(progress *DownloadProgress)

type Downloader struct {
	pluginsDir string

	httpClient *http.Client

	activeDownloads map[string]*DownloadProgress
	downloadsMu     sync.RWMutex

	cancelFuncs map[string]context.CancelFunc
	cancelMu    sync.Mutex
}

type localPluginMetadata struct {
	Name                string                    `json:"name"`
	Version             string                    `json:"version"`
	ArtifactID          string                    `json:"artifact_id"`
	SelectedProfileKeys []string                  `json:"selected_profile_keys,omitempty"`
	AttachedConnectors  []string                  `json:"attached_connectors,omitempty"`
	Dependencies        []PluginDependency        `json:"dependencies,omitempty"`
	DependencyFailures  []PluginDependencyFailure `json:"dependency_failures,omitempty"`
	UpdatedAt           time.Time                 `json:"updated_at"`
}

var connectorFilenamePattern = regexp.MustCompile(`^(connector-.+)-(\d+\.\d+\.\d+(?:[-A-Za-z0-9._]+)?)\.jar$`)

func NewDownloader(pluginsDir string) *Downloader {
	return &Downloader{
		pluginsDir: pluginsDir,
		httpClient: &http.Client{
			Timeout: 30 * time.Minute,
		},
		activeDownloads: make(map[string]*DownloadProgress),
		cancelFuncs:     make(map[string]context.CancelFunc),
	}
}

func (d *Downloader) GetPluginsDir() string {
	return d.pluginsDir
}

func (d *Downloader) GetConnectorPath(artifactID, version string) string {
	return filepath.Join(d.pluginsDir, version, "connectors", fmt.Sprintf("%s-%s.jar", artifactID, version))
}

func (d *Downloader) GetConnectorPathByName(name, version string) string {
	artifactID := getArtifactIDForPath(name)
	return d.GetConnectorPath(artifactID, version)
}

var pluginArtifactMappingsForPath = map[string]string{

	"mysql-cdc":     "connector-cdc-mysql",
	"postgres-cdc":  "connector-cdc-postgres",
	"sqlserver-cdc": "connector-cdc-sqlserver",
	"oracle-cdc":    "connector-cdc-oracle",
	"mongodb-cdc":   "connector-cdc-mongodb",
	"tidb-cdc":      "connector-cdc-tidb",
	"db2-cdc":       "connector-cdc-db2",
	"opengauss-cdc": "connector-cdc-opengauss",

	"oceanbase-cdc": "connector-cdc-oceanbase",

	"localfile": "connector-file-local",
	"hdfsfile":  "connector-file-hadoop",
	"s3file":    "connector-file-s3",
	"ossfile":   "connector-file-oss",
	"ftpfile":   "connector-file-ftp",
	"sftpfile":  "connector-file-sftp",
	"cosfile":   "connector-file-cos",
	"obsfile":   "connector-file-obs",

	"smbfile": "connector-file-smb",

	"http":      "connector-http-base",
	"feishu":    "connector-http-feishu",
	"github":    "connector-http-github",
	"gitlab":    "connector-http-gitlab",
	"jira":      "connector-http-jira",
	"klaviyo":   "connector-http-klaviyo",
	"lemlist":   "connector-http-lemlist",
	"myhours":   "connector-http-myhours",
	"notion":    "connector-http-notion",
	"onesignal": "connector-http-onesignal",
	"persistiq": "connector-http-persistiq",
	"wechat":    "connector-http-wechat",

	"asana":    "connector-http-asana",
	"intercom": "connector-http-intercom",
	"paypal":   "connector-http-paypal",
	"splunk":   "connector-http-splunk",
	"typeform": "connector-http-typeform",

	"jdbc":       "connector-jdbc",
	"mysql":      "connector-jdbc",
	"postgresql": "connector-jdbc",
	"dm":         "connector-jdbc",
	"phoenix":    "connector-jdbc",
	"sqlserver":  "connector-jdbc",
	"oracle":     "connector-jdbc",
	"sqlite":     "connector-jdbc",
	"gbase8a":    "connector-jdbc",
	"db2":        "connector-jdbc",
	"tablestore": "connector-tablestore",
	"saphana":    "connector-jdbc",
	"teradata":   "connector-jdbc",
	"snowflake":  "connector-jdbc",
	"redshift":   "connector-jdbc",
	"vertica":    "connector-jdbc",
	"kingbase":   "connector-jdbc",
	"oceanbase":  "connector-jdbc",
	"xugu":       "connector-jdbc",
	"iris":       "connector-jdbc",
	"opengauss":  "connector-jdbc",
	"highgo":     "connector-jdbc",
	"presto":     "connector-jdbc",
	"trino":      "connector-jdbc",

	"azureeventhubs":   "connector-azure-event-hubs",
	"googleanalytics4": "connector-google-analytics4",
}

func getArtifactIDForPath(name string) string {

	if artifactID, ok := pluginArtifactMappingsForPath[name]; ok {
		return artifactID
	}

	return fmt.Sprintf("connector-%s", name)
}

func pluginNameForArtifact(artifactID string) string {
	artifactID = strings.TrimSpace(artifactID)
	if artifactID == "" {
		return ""
	}
	matches := make([]string, 0, 1)
	for name, mapped := range pluginArtifactMappingsForPath {
		if mapped == artifactID {
			matches = append(matches, name)
		}
	}
	if len(matches) == 1 {
		return matches[0]
	}
	canonical := strings.TrimPrefix(artifactID, "connector-")
	for _, name := range matches {
		if name == canonical {
			return name
		}
	}
	if len(matches) > 0 {
		sort.Strings(matches)
		return matches[0]
	}
	return canonical
}

func pluginNameFromConnectorList(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	if _, ok := pluginArtifactMappingsForPath[name]; ok {
		return name
	}
	return pluginNameForArtifact("connector-" + name)
}

func (d *Downloader) GetDependencyPath(artifactID, version, pluginVersion, targetDir string) string {
	normalized, err := normalizePluginTargetDir(targetDir)
	if err != nil {
		normalized = "lib"
	}
	return filepath.Join(d.pluginsDir, pluginVersion, filepath.FromSlash(normalized), fmt.Sprintf("%s-%s.jar", artifactID, version))
}

func (d *Downloader) GetLibPath(artifactID, version, pluginVersion string) string {
	return d.GetDependencyPath(artifactID, version, pluginVersion, "lib")
}

func (d *Downloader) getMetadataPath(pluginName, version string) string {
	return filepath.Join(d.pluginsDir, version, "metadata", fmt.Sprintf("%s.json", pluginName))
}

func (d *Downloader) writePluginMetadata(plugin *Plugin, selectedProfileKeys []string, dependencyFailures ...PluginDependencyFailure) error {
	if plugin == nil {
		return nil
	}
	metadataPath := d.getMetadataPath(plugin.Name, plugin.Version)
	if err := os.MkdirAll(filepath.Dir(metadataPath), 0755); err != nil {
		return err
	}
	attachedConnectors := make([]string, 0)
	dependencies := make([]PluginDependency, 0)
	for _, dep := range plugin.Dependencies {
		if strings.TrimSpace(dep.TargetDir) == "connectors" {
			attachedConnectors = append(attachedConnectors, dep.ArtifactID)
			continue
		}
		dependencies = append(dependencies, dep)
	}
	payload := localPluginMetadata{
		Name:                plugin.Name,
		Version:             plugin.Version,
		ArtifactID:          plugin.ArtifactID,
		SelectedProfileKeys: append([]string(nil), selectedProfileKeys...),
		AttachedConnectors:  attachedConnectors,
		Dependencies:        dependencies,
		DependencyFailures:  append([]PluginDependencyFailure(nil), dependencyFailures...),
		UpdatedAt:           time.Now(),
	}
	content, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(metadataPath, content, 0644)
}

func (d *Downloader) readPluginMetadata(pluginName, version string) (*localPluginMetadata, error) {
	content, err := os.ReadFile(d.getMetadataPath(pluginName, version))
	if err != nil {
		return nil, err
	}
	var payload localPluginMetadata
	if err := json.Unmarshal(content, &payload); err != nil {
		return nil, err
	}
	return &payload, nil
}

func (d *Downloader) resolveConnectorPath(artifactID, version string) string {
	exactPath := d.GetConnectorPath(artifactID, version)
	if _, err := os.Stat(exactPath); err == nil {
		return exactPath
	}
	if base := connectorBaseVersion(version); base != "" && base != version {
		basePath := filepath.Join(d.pluginsDir, version, "connectors", fmt.Sprintf("%s-%s.jar", artifactID, base))
		if _, err := os.Stat(basePath); err == nil {
			return basePath
		}
	}
	return exactPath
}

func (d *Downloader) resolveConnectorPathByName(name, version string) string {
	return d.resolveConnectorPath(getArtifactIDForPath(name), version)
}

func (d *Downloader) filterPendingDependencyFailures(version string, failures []PluginDependencyFailure) []PluginDependencyFailure {
	if len(failures) == 0 {
		return nil
	}
	pending := make([]PluginDependencyFailure, 0, len(failures))
	for _, failure := range failures {
		if d.IsDependencyDownloaded(failure.ArtifactID, failure.Version, version, failure.TargetDir) {
			continue
		}
		pending = append(pending, failure)
	}
	if len(pending) == 0 {
		return nil
	}
	return pending
}

func (d *Downloader) IsConnectorDownloaded(name, version string) bool {
	path := d.resolveConnectorPathByName(name, version)
	_, err := os.Stat(path)
	return err == nil
}

func (d *Downloader) IsConnectorDownloadedByArtifactID(artifactID, version string) bool {
	path := d.resolveConnectorPath(artifactID, version)
	_, err := os.Stat(path)
	return err == nil
}

func (d *Downloader) ReadPluginFile(name, version string) ([]byte, error) {
	path := d.resolveConnectorPathByName(name, version)
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read plugin file %s: %w", path, err)
	}
	return data, nil
}

func (d *Downloader) ReadPluginFileByArtifactID(artifactID, version string) ([]byte, error) {
	path := d.resolveConnectorPath(artifactID, version)
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read plugin file %s: %w", path, err)
	}
	return data, nil
}

func (d *Downloader) IsDependencyDownloaded(artifactID, depVersion, pluginVersion, targetDir string) bool {
	path := d.GetDependencyPath(artifactID, depVersion, pluginVersion, targetDir)
	_, err := os.Stat(path)
	return err == nil
}

func (d *Downloader) GetDownloadProgress(name, version string) *DownloadProgress {
	key := fmt.Sprintf("%s:%s", name, version)
	d.downloadsMu.RLock()
	defer d.downloadsMu.RUnlock()
	return d.activeDownloads[key]
}

func (d *Downloader) ListActiveDownloads() []*DownloadProgress {
	d.downloadsMu.RLock()
	defer d.downloadsMu.RUnlock()

	result := make([]*DownloadProgress, 0, len(d.activeDownloads))
	for _, p := range d.activeDownloads {
		result = append(result, p)
	}
	return result
}

func (d *Downloader) UpsertActiveDownload(progress *DownloadProgress) {
	if progress == nil {
		return
	}
	key := fmt.Sprintf("%s:%s", progress.PluginName, progress.Version)
	d.downloadsMu.Lock()
	d.activeDownloads[key] = progress
	d.downloadsMu.Unlock()
}

func (d *Downloader) ClearActiveDownload(name, version string) {
	key := fmt.Sprintf("%s:%s", name, version)
	d.downloadsMu.Lock()
	delete(d.activeDownloads, key)
	d.downloadsMu.Unlock()
}

func (d *Downloader) CancelDownload(name, version string) error {
	key := fmt.Sprintf("%s:%s", name, version)

	d.cancelMu.Lock()
	cancel, exists := d.cancelFuncs[key]
	d.cancelMu.Unlock()

	if !exists {
		return fmt.Errorf("no active download for %s:%s", name, version)
	}

	cancel()
	return nil
}

func (d *Downloader) DownloadConnector(ctx context.Context, plugin *Plugin, mirror MirrorSource, callback ProgressCallback) error {
	key := fmt.Sprintf("%s:%s", plugin.Name, plugin.Version)

	d.downloadsMu.RLock()
	if p, exists := d.activeDownloads[key]; exists && p.Status == "downloading" {
		d.downloadsMu.RUnlock()
		return ErrDownloadInProgress
	}
	d.downloadsMu.RUnlock()

	downloadCtx, cancel := context.WithCancel(ctx)

	d.cancelMu.Lock()
	d.cancelFuncs[key] = cancel
	d.cancelMu.Unlock()

	defer func() {
		d.cancelMu.Lock()
		delete(d.cancelFuncs, key)
		d.cancelMu.Unlock()
	}()

	artifactID := plugin.ArtifactID
	if artifactID == "" {

		artifactID = getArtifactIDForPath(plugin.Name)
		logger.Warn(ctx, "plugin artifact id missing, fallback applied", zap.String("plugin", plugin.Name), zap.String("artifact_id", artifactID))
	}

	progress := &DownloadProgress{
		PluginName:          plugin.Name,
		Version:             plugin.Version,
		Status:              "downloading",
		Progress:            0,
		CurrentStep:         locale.Pick(ctx, "下载连接器", "Downloading connector"),
		CurrentArtifact:     artifactID,
		CurrentArtifactKind: "connector",
		StartTime:           time.Now(),
		ConnectorCount:      1,
		ConnectorCompleted:  0,
		DependencyCount:     len(plugin.Dependencies),
		DependencyCompleted: 0,
	}

	d.downloadsMu.Lock()
	d.activeDownloads[key] = progress
	d.downloadsMu.Unlock()

	defer func() {
		d.downloadsMu.Lock()

		if progress.Status != "failed" {
			delete(d.activeDownloads, key)
		}
		d.downloadsMu.Unlock()
	}()

	baseURL := MirrorURLs[mirror]
	if baseURL == "" {
		baseURL = MirrorURLs[MirrorSourceApache]
	}

	groupPath := strings.ReplaceAll(plugin.GroupID, ".", "/")

	jarName := fmt.Sprintf("%s-%s.jar", artifactID, plugin.Version)
	urls := d.buildArtifactURLs(baseURL, groupPath, artifactID, plugin.Version, jarName, mirror)
	logger.Debug(ctx, "plugin connector download candidates resolved", zap.String("plugin", plugin.Name), zap.String("version", plugin.Version), zap.Strings("urls", urls))

	targetPath := d.GetConnectorPath(artifactID, plugin.Version)
	targetDir := filepath.Dir(targetPath)
	if err := os.MkdirAll(targetDir, 0755); err != nil {
		progress.Status = "failed"
		progress.Error = err.Error()
		if callback != nil {
			callback(progress)
		}
		return fmt.Errorf("failed to create directory: %w", err)
	}

	_, sha1URL, err := d.downloadArtifactWithFallback(downloadCtx, urls, targetPath, progress, callback)
	if err != nil {
		progress.Status = "failed"
		progress.Error = err.Error()
		now := time.Now()
		progress.EndTime = &now
		if callback != nil {
			callback(progress)
		}
		return err
	}

	progress.CurrentStep = locale.Pick(ctx, "验证校验和", "Verifying checksum")
	progress.CurrentArtifact = artifactID
	progress.CurrentArtifactKind = "connector"
	if callback != nil {
		callback(progress)
	}

	if err := d.verifyChecksum(downloadCtx, targetPath, sha1URL); err != nil {

		os.Remove(targetPath)
		progress.Status = "failed"
		progress.Error = err.Error()
		now := time.Now()
		progress.EndTime = &now
		if callback != nil {
			callback(progress)
		}
		return err
	}

	progress.Status = "completed"
	progress.Progress = 100
	progress.CurrentStep = locale.Pick(ctx, "完成", "Completed")
	progress.CurrentArtifact = artifactID
	progress.CurrentArtifactKind = "connector"
	progress.ConnectorCompleted = 1
	now := time.Now()
	progress.EndTime = &now
	if callback != nil {
		callback(progress)
	}

	return nil
}

func (d *Downloader) DownloadDependencies(ctx context.Context, plugin *Plugin, mirror MirrorSource, callback ProgressCallback) ([]PluginDependencyFailure, error) {
	if len(plugin.Dependencies) == 0 {
		return nil, nil
	}
	dependencyFailures := make([]PluginDependencyFailure, 0)
	archiveCacheDir, err := os.MkdirTemp("", "stx-plugin-dep-archive-*")
	if err != nil {
		return nil, fmt.Errorf("failed to create dependency archive cache: %w", err)
	}
	defer os.RemoveAll(archiveCacheDir)
	archiveCache := make(map[string]string)

	baseURL := MirrorURLs[mirror]
	if baseURL == "" {
		baseURL = MirrorURLs[MirrorSourceApache]
	}

	for i, dep := range plugin.Dependencies {
		select {
		case <-ctx.Done():
			return dependencyFailures, ErrDownloadCancelled
		default:
		}

		targetDir, err := normalizePluginTargetDir(dep.TargetDir)
		if err != nil {
			return dependencyFailures, fmt.Errorf("invalid dependency target dir for %s: %w", dep.ArtifactID, err)
		}
		if err := os.MkdirAll(filepath.Join(d.pluginsDir, plugin.Version, filepath.FromSlash(targetDir)), 0755); err != nil {
			return dependencyFailures, fmt.Errorf("failed to create dependency directory: %w", err)
		}

		if d.IsDependencyDownloaded(dep.ArtifactID, dep.Version, plugin.Version, targetDir) {
			continue
		}

		targetPath := d.GetDependencyPath(dep.ArtifactID, dep.Version, plugin.Version, targetDir)

		progress := &DownloadProgress{
			PluginName:          plugin.Name,
			Version:             plugin.Version,
			Status:              "downloading",
			Progress:            (i * 100) / len(plugin.Dependencies),
			CurrentStep:         locale.Pick(ctx, fmt.Sprintf("下载依赖 %d/%d: %s", i+1, len(plugin.Dependencies), dep.ArtifactID), fmt.Sprintf("Downloading dependency %d/%d: %s", i+1, len(plugin.Dependencies), dep.ArtifactID)),
			StartTime:           time.Now(),
			ConnectorCount:      1,
			ConnectorCompleted:  1,
			DependencyCount:     len(plugin.Dependencies),
			DependencyCompleted: i,
			CurrentArtifact:     dep.ArtifactID,
			CurrentArtifactKind: "dependency",
		}

		if callback != nil {
			callback(progress)
		}

		switch dep.SourceType {
		case PluginDependencySourceUpload:
			if err := d.copyUploadedDependency(targetPath, dep.StoredPath); err != nil {
				progress.Message = fmt.Sprintf("Warning: failed to copy uploaded dependency %s: %v", dep.ArtifactID, err)
				dependencyFailures = append(dependencyFailures, PluginDependencyFailure{GroupID: dep.GroupID, ArtifactID: dep.ArtifactID, Version: dep.Version, TargetDir: targetDir, Error: err.Error()})
				progress.DependencyFailures = append([]PluginDependencyFailure(nil), dependencyFailures...)
				if callback != nil {
					callback(progress)
				}
				continue
			}
		default:
			jarName := fmt.Sprintf("%s-%s.jar", dep.ArtifactID, dep.Version)
			sha1URL := ""
			if isDirectDependencySourceURL(dep.SourceURL) {
				err = d.downloadDependencyFromSourceURL(ctx, dep.SourceURL, jarName, targetPath, archiveCacheDir, archiveCache, progress, callback)
			} else {
				groupPath := strings.ReplaceAll(dep.GroupID, ".", "/")
				urls := d.buildArtifactURLs(baseURL, groupPath, dep.ArtifactID, dep.Version, jarName, mirror)
				_, sha1URL, err = d.downloadArtifactWithFallback(ctx, urls, targetPath, progress, callback)
			}
			if err != nil {
				progress.Message = fmt.Sprintf("Warning: failed to download %s: %v", dep.ArtifactID, err)
				dependencyFailures = append(dependencyFailures, PluginDependencyFailure{GroupID: dep.GroupID, ArtifactID: dep.ArtifactID, Version: dep.Version, TargetDir: targetDir, Error: err.Error()})
				progress.DependencyFailures = append([]PluginDependencyFailure(nil), dependencyFailures...)
				if callback != nil {
					callback(progress)
				}
				continue
			}

			if sha1URL != "" {
				if err := d.verifyChecksum(ctx, targetPath, sha1URL); err != nil {
					progress.Message = fmt.Sprintf("Warning: checksum verification failed for %s", dep.ArtifactID)
					if callback != nil {
						callback(progress)
					}
				}
			}
		}

		progress.DependencyCompleted = i + 1
		progress.Progress = ((i + 1) * 100) / len(plugin.Dependencies)
		progress.CurrentStep = locale.Pick(ctx, fmt.Sprintf("依赖 %d/%d 已完成: %s", i+1, len(plugin.Dependencies), dep.ArtifactID), fmt.Sprintf("Dependency %d/%d completed: %s", i+1, len(plugin.Dependencies), dep.ArtifactID))
		progress.CurrentArtifact = dep.ArtifactID
		progress.CurrentArtifactKind = "dependency"
		if callback != nil {
			callback(progress)
		}
	}

	return dependencyFailures, nil
}

func isDirectDependencySourceURL(rawURL string) bool {
	lower := strings.ToLower(strings.Split(strings.TrimSpace(rawURL), "?")[0])
	return strings.HasSuffix(lower, ".jar") || strings.HasSuffix(lower, ".zip") || strings.HasSuffix(lower, ".tar.gz") || strings.HasSuffix(lower, ".tgz")
}

func (d *Downloader) downloadDependencyFromSourceURL(ctx context.Context, sourceURL, jarName, targetPath, archiveCacheDir string, archiveCache map[string]string, progress *DownloadProgress, callback ProgressCallback) error {
	sourceURL = strings.TrimSpace(sourceURL)
	lower := strings.ToLower(strings.Split(sourceURL, "?")[0])
	if strings.HasSuffix(lower, ".jar") {
		return d.downloadDirectFileWithRetry(ctx, sourceURL, targetPath, progress, callback)
	}
	archivePath, cached := archiveCache[sourceURL]
	if !cached {
		sum := sha1.Sum([]byte(sourceURL))
		archivePath = filepath.Join(archiveCacheDir, hex.EncodeToString(sum[:])+".archive")
		if err := d.downloadDirectFileWithRetry(ctx, sourceURL, archivePath, progress, callback); err != nil {
			return err
		}
		archiveCache[sourceURL] = archivePath
	}
	return extractDependencyJar(archivePath, lower, jarName, targetPath)
}

func shouldRetryDirectDownload(err error) bool {
	if errors.Is(err, ErrFileNotFound) {
		return false
	}
	return shouldTryNextMirror(err)
}

func (d *Downloader) downloadDirectFileWithRetry(ctx context.Context, sourceURL, targetPath string, progress *DownloadProgress, callback ProgressCallback) error {
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 {
			progress.DownloadedBytes = 0
			progress.Progress = 0
		}
		lastErr = d.downloadFile(ctx, sourceURL, targetPath, progress, callback)
		if lastErr == nil || !shouldRetryDirectDownload(lastErr) || progress.DownloadedBytes > 0 {
			return lastErr
		}
		select {
		case <-ctx.Done():
			return ErrDownloadCancelled
		case <-time.After(time.Second):
		}
	}
	return lastErr
}

func extractDependencyJar(archivePath, sourceURL, jarName, targetPath string) error {
	lower := strings.ToLower(sourceURL)
	switch {
	case strings.HasSuffix(lower, ".zip"):
		reader, err := zip.OpenReader(archivePath)
		if err != nil {
			return err
		}
		defer reader.Close()
		for _, entry := range reader.File {
			if entry.FileInfo().IsDir() || path.Base(entry.Name) != jarName {
				continue
			}
			source, err := entry.Open()
			if err != nil {
				return err
			}
			defer source.Close()
			return writeDependencyJar(targetPath, source)
		}
	case strings.HasSuffix(lower, ".tar.gz") || strings.HasSuffix(lower, ".tgz"):
		file, err := os.Open(archivePath)
		if err != nil {
			return err
		}
		defer file.Close()
		gzipReader, err := gzip.NewReader(file)
		if err != nil {
			return err
		}
		defer gzipReader.Close()
		tarReader := tar.NewReader(gzipReader)
		for {
			header, err := tarReader.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return err
			}
			if header.Typeflag != tar.TypeReg || path.Base(header.Name) != jarName {
				continue
			}
			return writeDependencyJar(targetPath, tarReader)
		}
	default:
		return fmt.Errorf("unsupported dependency source archive: %s", sourceURL)
	}
	return fmt.Errorf("%s not found in downloaded archive", jarName)
}

func writeDependencyJar(targetPath string, source io.Reader) error {
	if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
		return err
	}
	tmpPath := targetPath + ".extract-tmp"
	target, err := os.Create(tmpPath)
	if err != nil {
		return err
	}
	removeTemp := true
	defer func() {
		target.Close()
		if removeTemp {
			os.Remove(tmpPath)
		}
	}()
	if _, err := io.Copy(target, source); err != nil {
		return err
	}
	if err := target.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		return err
	}
	removeTemp = false
	return nil
}

func (d *Downloader) copyUploadedDependency(targetPath, storedPath string) error {
	storedPath = strings.TrimSpace(storedPath)
	if storedPath == "" {
		return fmt.Errorf("stored path is empty")
	}
	src, err := os.Open(storedPath)
	if err != nil {
		return err
	}
	defer src.Close()

	if err := os.MkdirAll(filepath.Dir(targetPath), 0755); err != nil {
		return err
	}
	dst, err := os.Create(targetPath)
	if err != nil {
		return err
	}
	defer dst.Close()

	if _, err := io.Copy(dst, src); err != nil {
		_ = os.Remove(targetPath)
		return err
	}
	return nil
}

func (d *Downloader) buildArtifactURLs(baseURL, groupPath, artifactID, version, jarName string, mirror MirrorSource) []string {
	primary := fmt.Sprintf("%s/%s/%s/%s/%s", baseURL, groupPath, artifactID, version, jarName)
	urls := []string{primary}

	for _, m := range []MirrorSource{MirrorSourceApache, MirrorSourceAliyun, MirrorSourceHuaweiCloud} {
		if m == mirror {
			continue
		}
		base := MirrorURLs[m]
		if base == "" {
			continue
		}
		u := fmt.Sprintf("%s/%s/%s/%s/%s", base, groupPath, artifactID, version, jarName)
		if u != primary {
			urls = append(urls, u)
		}
	}
	return urls
}

func (d *Downloader) downloadArtifactWithFallback(ctx context.Context, urls []string, targetPath string, progress *DownloadProgress, callback ProgressCallback) (string, string, error) {
	var lastErr error
	for _, jarURL := range urls {
		if err := d.downloadFile(ctx, jarURL, targetPath, progress, callback); err != nil {
			lastErr = err
			if !shouldTryNextMirror(err) {
				return "", "", err
			}
			continue
		}
		return jarURL, jarURL + ".sha1", nil
	}
	if lastErr == nil {
		lastErr = ErrFileNotFound
	}
	return "", "", lastErr
}

func (d *Downloader) DownloadPlugin(ctx context.Context, plugin *Plugin, mirror MirrorSource, selectedProfileKeys []string, connectorReady, dependenciesReady bool, callback ProgressCallback) error {
	if plugin == nil {
		return fmt.Errorf("plugin is nil")
	}

	if !connectorReady {
		if err := d.DownloadConnector(ctx, plugin, mirror, callback); err != nil {
			return fmt.Errorf("failed to download connector: %w", err)
		}
	}

	dependencyFailures := make([]PluginDependencyFailure, 0)
	if !dependenciesReady {
		progress := &DownloadProgress{
			PluginName:          plugin.Name,
			Version:             plugin.Version,
			Status:              "downloading",
			Progress:            50,
			CurrentStep:         locale.Pick(ctx, "准备下载依赖", "Preparing dependency download"),
			CurrentArtifactKind: "dependency",
			StartTime:           time.Now(),
			ConnectorCount:      1,
			ConnectorCompleted:  1,
			DependencyCount:     len(plugin.Dependencies),
			DependencyCompleted: 0,
			SelectedProfileKeys: append([]string(nil), selectedProfileKeys...),
		}
		d.UpsertActiveDownload(progress)
		defer func() {

			if progress.Status != "failed" {
				d.ClearActiveDownload(plugin.Name, plugin.Version)
			}
		}()
		dependencyCallback := func(depProgress *DownloadProgress) {
			if depProgress == nil {
				return
			}
			progress.Status = depProgress.Status
			progress.DownloadedBytes = depProgress.DownloadedBytes
			progress.TotalBytes = depProgress.TotalBytes
			progress.Speed = depProgress.Speed
			progress.Message = depProgress.Message
			progress.Error = depProgress.Error
			progress.DependencyCount = depProgress.DependencyCount
			progress.DependencyCompleted = depProgress.DependencyCompleted
			progress.DependencyFailures = append([]PluginDependencyFailure(nil), depProgress.DependencyFailures...)
			progress.CurrentStep = depProgress.CurrentStep
			progress.CurrentArtifact = depProgress.CurrentArtifact
			progress.CurrentArtifactKind = depProgress.CurrentArtifactKind
			progress.Progress = 50 + depProgress.Progress/2
			if depProgress.EndTime != nil {
				progress.EndTime = depProgress.EndTime
			}
			d.UpsertActiveDownload(progress)
			if callback != nil {
				callback(progress)
			}
		}
		var err error
		dependencyFailures, err = d.DownloadDependencies(ctx, plugin, mirror, dependencyCallback)
		progress.DependencyFailures = append([]PluginDependencyFailure(nil), dependencyFailures...)
		if err != nil {
			progress.Status = "failed"
			progress.Error = err.Error()
			now := time.Now()
			progress.EndTime = &now
			d.UpsertActiveDownload(progress)
			return fmt.Errorf("failed to download dependencies: %w", err)
		}
		if len(dependencyFailures) > 0 {
			progress.Status = "completed"
			progress.Progress = 100
			progress.Message = fmt.Sprintf("Warning: %d dependencies failed to download", len(dependencyFailures))
			now := time.Now()
			progress.EndTime = &now
			d.UpsertActiveDownload(progress)
			if callback != nil {
				callback(progress)
			}
		}
	}

	if err := d.writePluginMetadata(plugin, selectedProfileKeys, dependencyFailures...); err != nil {
		return fmt.Errorf("failed to write plugin metadata: %w", err)
	}
	return nil
}

func (d *Downloader) downloadFile(ctx context.Context, url, targetPath string, progress *DownloadProgress, callback ProgressCallback) error {

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}
	applyMavenRequestHeaders(req)

	resp, err := d.httpClient.Do(req)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return ErrDownloadCancelled
		}
		return transportError{err: err}
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return ErrFileNotFound
	}

	if resp.StatusCode != http.StatusOK {
		return httpStatusError{code: resp.StatusCode}
	}

	progress.TotalBytes = resp.ContentLength

	tmpPath := targetPath + ".tmp"
	file, err := os.Create(tmpPath)
	if err != nil {
		return fmt.Errorf("failed to create file: %w", err)
	}
	defer func() {
		file.Close()

		if progress.Status != "completed" {
			os.Remove(tmpPath)
		}
	}()

	buf := make([]byte, 32*1024)
	startTime := time.Now()
	lastReportTime := startTime

	for {
		select {
		case <-ctx.Done():
			return ErrDownloadCancelled
		default:
		}

		n, err := resp.Body.Read(buf)
		if n > 0 {
			if _, writeErr := file.Write(buf[:n]); writeErr != nil {
				return fmt.Errorf("failed to write file: %w", writeErr)
			}

			progress.DownloadedBytes += int64(n)

			if progress.TotalBytes > 0 {
				progress.Progress = int((progress.DownloadedBytes * 100) / progress.TotalBytes)
			}

			elapsed := time.Since(startTime).Seconds()
			if elapsed > 0 {
				progress.Speed = int64(float64(progress.DownloadedBytes) / elapsed)
			}

			if time.Since(lastReportTime) > 500*time.Millisecond && callback != nil {
				callback(progress)
				lastReportTime = time.Now()
			}
		}

		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("failed to read response: %w", err)
		}
	}

	file.Close()

	if err := os.Rename(tmpPath, targetPath); err != nil {
		return fmt.Errorf("failed to rename file: %w", err)
	}

	return nil
}

func (d *Downloader) verifyChecksum(ctx context.Context, filePath, sha1URL string) error {

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, sha1URL, nil)
	if err != nil {
		return fmt.Errorf("failed to create checksum request: %w", err)
	}
	applyMavenRequestHeaders(req)

	resp, err := d.httpClient.Do(req)
	if err != nil {

		return nil
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {

		return nil
	}

	checksumBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil
	}

	expectedChecksum := strings.TrimSpace(string(checksumBytes))

	if idx := strings.Index(expectedChecksum, " "); idx > 0 {
		expectedChecksum = expectedChecksum[:idx]
	}

	file, err := os.Open(filePath)
	if err != nil {
		return fmt.Errorf("failed to open file for checksum: %w", err)
	}
	defer file.Close()

	hasher := sha1.New()
	if _, err := io.Copy(hasher, file); err != nil {
		return fmt.Errorf("failed to calculate checksum: %w", err)
	}

	actualChecksum := hex.EncodeToString(hasher.Sum(nil))

	if !strings.EqualFold(actualChecksum, expectedChecksum) {
		return fmt.Errorf("%w: expected %s, got %s", ErrChecksumMismatch, expectedChecksum, actualChecksum)
	}

	return nil
}

func (d *Downloader) ListLocalPlugins() ([]LocalPlugin, error) {
	var plugins []LocalPlugin
	metadataByVersion := make(map[string]map[string]*localPluginMetadata)
	attachedArtifactsByVersion := make(map[string]map[string]struct{})
	hiddenPluginsByVersion := make(map[string]map[string]struct{})

	entries, err := os.ReadDir(d.pluginsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return plugins, nil
		}
		return nil, err
	}

	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}

		version := entry.Name()
		hiddenPluginsByVersion[version] = loadHiddenPluginNamesForVersion(version)
		metadataDir := filepath.Join(d.pluginsDir, version, "metadata")
		if metadataEntries, metaErr := os.ReadDir(metadataDir); metaErr == nil {
			metadataByVersion[version] = make(map[string]*localPluginMetadata)
			attachedArtifactsByVersion[version] = make(map[string]struct{})
			for _, metaEntry := range metadataEntries {
				if metaEntry.IsDir() || !strings.HasSuffix(metaEntry.Name(), ".json") {
					continue
				}
				content, readErr := os.ReadFile(filepath.Join(metadataDir, metaEntry.Name()))
				if readErr != nil {
					continue
				}
				var payload localPluginMetadata
				if json.Unmarshal(content, &payload) != nil {
					continue
				}
				metadataByVersion[version][payload.Name] = &payload
				for _, artifactID := range payload.AttachedConnectors {
					if strings.TrimSpace(artifactID) != "" {
						attachedArtifactsByVersion[version][artifactID] = struct{}{}
					}
				}
			}
		}
		connectorsDir := filepath.Join(d.pluginsDir, version, "connectors")

		connectorEntries, err := os.ReadDir(connectorsDir)
		if err != nil {
			continue
		}

		for _, connEntry := range connectorEntries {
			if connEntry.IsDir() || !strings.HasSuffix(connEntry.Name(), ".jar") {
				continue
			}

			name, artifactID, embeddedVersion := parseConnectorFilename(connEntry.Name(), version)
			if embeddedVersion != "" && !connectorEmbeddedVersionMatches(embeddedVersion, version) {
				continue
			}

			info, _ := connEntry.Info()
			var size int64
			var modTime time.Time
			if info != nil {
				size = info.Size()
				modTime = info.ModTime()
			}

			category := determinePluginCategory(name)

			plugins = append(plugins, LocalPlugin{
				Name:          name,
				ArtifactID:    artifactID,
				Version:       version,
				Category:      category,
				ConnectorPath: filepath.Join(connectorsDir, connEntry.Name()),
				Size:          size,
				DownloadedAt:  modTime,
			})
		}
	}

	filtered := make([]LocalPlugin, 0, len(plugins))
	for i := range plugins {
		var metadata *localPluginMetadata
		if items := metadataByVersion[plugins[i].Version]; items != nil {
			metadata = items[plugins[i].Name]
		}
		if metadata == nil {
			if attached := attachedArtifactsByVersion[plugins[i].Version]; attached != nil {
				if _, ok := attached[plugins[i].ArtifactID]; ok && shouldHideAutoAttachedLocalPlugin(plugins[i], hiddenPluginsByVersion[plugins[i].Version]) {
					continue
				}
			}
			filtered = append(filtered, plugins[i])
			continue
		}
		if strings.TrimSpace(metadata.ArtifactID) != "" {
			plugins[i].ArtifactID = metadata.ArtifactID
		}
		plugins[i].SelectedProfileKeys = append([]string(nil), metadata.SelectedProfileKeys...)
		plugins[i].AttachedConnectors = append([]string(nil), metadata.AttachedConnectors...)
		plugins[i].Dependencies = append([]PluginDependency(nil), metadata.Dependencies...)
		plugins[i].DependencyFailures = d.filterPendingDependencyFailures(plugins[i].Version, metadata.DependencyFailures)
		filtered = append(filtered, plugins[i])
	}

	return filtered, nil
}

func loadHiddenPluginNamesForVersion(version string) map[string]struct{} {
	hidden := make(map[string]struct{})
	seed, err := loadOfficialDependencySeed(version)
	if err != nil || seed == nil {
		return hidden
	}
	for _, name := range seed.HiddenPlugins {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		hidden[name] = struct{}{}
	}
	return hidden
}

func shouldHideAutoAttachedLocalPlugin(plugin LocalPlugin, hiddenPlugins map[string]struct{}) bool {
	if len(hiddenPlugins) == 0 {
		return false
	}
	_, ok := hiddenPlugins[strings.TrimSpace(plugin.Name)]
	return ok
}

func connectorBaseVersion(version string) string {
	if idx := strings.IndexAny(version, "-+"); idx >= 0 {
		return version[:idx]
	}
	return version
}

func connectorEmbeddedVersionMatches(embeddedVersion, version string) bool {
	if embeddedVersion == version {
		return true
	}
	base := connectorBaseVersion(version)
	return base != version && embeddedVersion == base
}

func parseConnectorFilename(filename, fallbackVersion string) (string, string, string) {
	if matches := connectorFilenamePattern.FindStringSubmatch(filename); len(matches) == 3 {
		artifactID := matches[1]
		return strings.TrimPrefix(artifactID, "connector-"), artifactID, matches[2]
	}

	artifactID := strings.TrimSuffix(filename, fmt.Sprintf("-%s.jar", fallbackVersion))
	if strings.HasSuffix(artifactID, ".jar") {
		artifactID = strings.TrimSuffix(artifactID, ".jar")
	}
	name := artifactID
	if strings.HasPrefix(name, "connector-") {
		name = strings.TrimPrefix(name, "connector-")
	}
	return name, artifactID, ""
}

func determinePluginCategory(name string) PluginCategory {

	return PluginCategoryConnector
}

func (d *Downloader) DeleteLocalPlugin(name, version string) error {
	connectorPath := d.resolveConnectorPathByName(name, version)

	if _, err := os.Stat(connectorPath); os.IsNotExist(err) {
		return ErrFileNotFound
	}

	if err := os.Remove(connectorPath); err != nil {
		return fmt.Errorf("failed to delete connector: %w", err)
	}

	_ = os.Remove(d.getMetadataPath(name, version))

	return nil
}

type LocalPlugin struct {
	Name                     string                    `json:"name"`
	ArtifactID               string                    `json:"artifact_id"`
	Version                  string                    `json:"version"`
	Category                 PluginCategory            `json:"category"`
	ConnectorPath            string                    `json:"connector_path"`
	Size                     int64                     `json:"size"`
	DownloadedAt             time.Time                 `json:"downloaded_at"`
	SelectedProfileKeys      []string                  `json:"selected_profile_keys,omitempty"`
	AttachedConnectors       []string                  `json:"attached_connectors,omitempty"`
	Dependencies             []PluginDependency        `json:"dependencies,omitempty"`
	DependencyFailures       []PluginDependencyFailure `json:"dependency_failures,omitempty"`
	RequiresProfileSelection bool                      `json:"requires_profile_selection,omitempty"`
}
