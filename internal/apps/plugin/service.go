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
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/LeonYoah/stx/internal/pkg/locale"
	"io"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/LeonYoah/stx/internal/config"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/seatunnel"
	"go.uber.org/zap"
)

var (
	ErrInvalidVersion      = errors.New("invalid version")
	ErrInvalidMirror       = errors.New("invalid mirror source")
	ErrPluginNotAvailable  = errors.New("plugin not available")
	ErrClusterNotFound     = errors.New("cluster not found")
	ErrPluginAlreadyExists = errors.New("plugin already installed")
	ErrVersionMismatch     = errors.New("plugin version does not match cluster version")
	ErrClusterVersionEmpty = errors.New("cluster version is not set")
	ErrInstallInProgress   = errors.New("plugin install already in progress")
)

const (
	ConnectorRepoGroupPath = "org/apache/seatunnel"

	SeaTunnelDocsBaseURL = "https://seatunnel.apache.org/zh-CN/docs"

	PluginFetchTimeout = 60 * time.Second
)

var skipModuleList = []string{
	"connector-common",
	"connector-cdc-base",
	"connector-cdc",
	"connector-file",
	"connector-http",
}

func connectorRepoBaseURL(mirror MirrorSource) string {
	baseURL := strings.TrimSuffix(MirrorURLs[mirror], "/")
	if baseURL == "" {
		baseURL = strings.TrimSuffix(MirrorURLs[MirrorSourceApache], "/")
	}
	return baseURL + "/" + ConnectorRepoGroupPath
}

func isSkippedModule(artifactID string) bool {
	for _, skip := range skipModuleList {
		if artifactID == skip {
			return true
		}
	}
	return false
}

type ClusterGetter interface {
	GetClusterVersion(ctx context.Context, clusterID uint) (string, error)
}

type ImageConnector struct {
	Name     string `json:"name"`
	Category string `json:"category"`
}

type k8sImageConnectorLister interface {
	ListK8sImageConnectors(ctx context.Context, clusterID uint) ([]*ImageConnector, error)
}

type clusterInfraChecker interface {
	IsKubernetesCluster(ctx context.Context, clusterID uint) bool
}

var ErrK8sPluginWriteForbidden = errors.New("plugin: kubernetes clusters use immutable images; plugin install/uninstall is forbidden, upgrade the image tag instead")

func (s *Service) guardK8sPluginWrite(ctx context.Context, clusterID uint) error {
	if checker, ok := s.clusterGetter.(clusterInfraChecker); ok && checker.IsKubernetesCluster(ctx, clusterID) {
		return ErrK8sPluginWriteForbidden
	}
	return nil
}

type ClusterNodeInfo struct {
	NodeID     uint
	HostID     uint
	InstallDir string
	Role       string
	IsOnline   bool
}

type nodeConnectorDetail struct {
	Name          string
	Version       string
	ConnectorPath string
}

type ClusterNodeGetter interface {
	GetClusterNodes(ctx context.Context, clusterID uint) ([]ClusterNodeInfo, error)
}

type HostInfoGetter interface {
	GetHostAgentID(ctx context.Context, hostID uint) (string, error)
}

type Service struct {
	repo               *Repository
	clusterGetter      ClusterGetter
	downloader         *Downloader
	pluginFetcher      func(ctx context.Context, version string, mirror MirrorSource) ([]Plugin, MirrorSource, error)
	officialDocFetcher func(ctx context.Context, version, docSlug string) (string, error)
	mavenVersionLookup func(ctx context.Context, groupID, artifactID string) (string, error)

	agentCommandSender AgentCommandSender

	clusterNodeGetter ClusterNodeGetter

	hostInfoGetter HostInfoGetter

	cachedPlugins            map[string][]Plugin
	pluginsCacheTime         map[string]time.Time
	catalogFetchFailureUntil map[string]time.Time
	pluginsMu                sync.RWMutex

	installProgress   map[string]*PluginInstallStatus
	installProgressMu sync.RWMutex

	seedLoadedVersions map[string]bool
	seedLoadedMu       sync.RWMutex

	localPluginsCache    []LocalPlugin
	localPluginsCacheAt  time.Time
	localPluginsCacheGen uint64
	localPluginsCacheMu  sync.RWMutex

	bundledConnectorsMu sync.RWMutex
	bundledConnectors   map[uint]bundledConnectorCacheEntry
}

var bundledConnectorCacheTTL = 30 * time.Second

type bundledConnectorCacheEntry struct {
	extras []InstalledPlugin
	until  time.Time
}

func NewService(repo *Repository) *Service {
	service := &Service{
		repo:                     repo,
		downloader:               NewDownloader(config.GetPluginsDir()),
		cachedPlugins:            make(map[string][]Plugin),
		pluginsCacheTime:         make(map[string]time.Time),
		catalogFetchFailureUntil: make(map[string]time.Time),
		installProgress:          make(map[string]*PluginInstallStatus),
		seedLoadedVersions:       make(map[string]bool),
		bundledConnectors:        make(map[uint]bundledConnectorCacheEntry),
	}
	service.pluginFetcher = service.fetchPluginsFromDocs
	service.officialDocFetcher = service.fetchOfficialDocMarkdown
	service.mavenVersionLookup = service.resolveLatestMavenVersion
	return service
}

func NewServiceWithDownloader(repo *Repository, pluginsDir string) *Service {
	service := &Service{
		repo:                     repo,
		downloader:               NewDownloader(pluginsDir),
		cachedPlugins:            make(map[string][]Plugin),
		pluginsCacheTime:         make(map[string]time.Time),
		catalogFetchFailureUntil: make(map[string]time.Time),
		installProgress:          make(map[string]*PluginInstallStatus),
		seedLoadedVersions:       make(map[string]bool),
		bundledConnectors:        make(map[uint]bundledConnectorCacheEntry),
	}
	service.pluginFetcher = service.fetchPluginsFromDocs
	service.officialDocFetcher = service.fetchOfficialDocMarkdown
	service.mavenVersionLookup = service.resolveLatestMavenVersion
	return service
}

func (s *Service) SetClusterGetter(getter ClusterGetter) {
	s.clusterGetter = getter
}

func (s *Service) SetPluginFetcher(fetcher func(ctx context.Context, version string, mirror MirrorSource) ([]Plugin, MirrorSource, error)) {
	if fetcher == nil {
		s.pluginFetcher = s.fetchPluginsFromDocs
		return
	}
	s.pluginFetcher = fetcher
}

func (s *Service) ListAvailablePlugins(ctx context.Context, version string, mirror MirrorSource) (*AvailablePluginsResponse, error) {
	if version == "" {
		version = seatunnel.DefaultVersion()
	}
	if mirror == "" {
		mirror = MirrorSourceApache
	}
	if _, ok := MirrorURLs[mirror]; !ok {
		return nil, ErrInvalidMirror
	}

	plugins, sourceMirror, refreshedAt, source, cacheHit := s.getPlugins(ctx, version, mirror)
	s.ensureBundledSeedLoaded(ctx, version)
	plugins = s.enrichPluginsWithDependencyState(ctx, version, plugins)

	return &AvailablePluginsResponse{
		Plugins:             plugins,
		Total:               len(plugins),
		Version:             version,
		Mirror:              string(mirror),
		Source:              source,
		CacheHit:            cacheHit,
		CatalogSourceMirror: string(sourceMirror),
		CatalogRefreshedAt:  refreshedAt,
		PluginsDir:          s.downloader.GetPluginsDir(),
	}, nil
}

func (s *Service) getPlugins(ctx context.Context, version string, mirror MirrorSource) ([]Plugin, MirrorSource, *time.Time, PluginListSource, bool) {
	if persisted, sourceMirror, refreshedAt := s.loadPluginsFromCatalog(ctx, version); len(persisted) > 0 {
		return persisted, sourceMirror, refreshedAt, PluginListSourceDatabase, false
	}

	seedPlugins := s.pluginsFromBundledSeed(version)
	if len(seedPlugins) > 0 && s.shouldSkipRemoteCatalogFetch(version, mirror) {
		return seedPlugins, mirror, nil, PluginListSourceSeed, true
	}

	fetcher := s.pluginFetcher
	if fetcher == nil {
		fetcher = s.fetchPluginsFromDocs
	}
	plugins, usedMirror, err := fetcher(ctx, version, mirror)
	if err != nil {
		logger.WarnF(ctx, "[Plugin] Failed to fetch plugins from Maven: %v", err)
		if len(seedPlugins) > 0 {
			s.markRemoteCatalogFetchFailed(version, mirror)
			logger.WarnF(ctx, "[Plugin] Falling back to bundled connector catalog for version %s", version)
			return seedPlugins, mirror, nil, PluginListSourceSeed, false
		}
		return []Plugin{}, mirror, nil, PluginListSourceRemote, false
	}
	plugins = s.filterHiddenPluginsForVersion(version, plugins)
	refreshedAt := time.Now()
	if err := s.persistPluginCatalog(ctx, version, plugins, PluginCatalogSourceRemote, usedMirror, refreshedAt); err != nil {
		logger.WarnF(ctx, "[Plugin] failed to persist plugin catalog: %v", err)
	}
	s.clearRemoteCatalogFetchFailure(version, mirror)
	return plugins, usedMirror, &refreshedAt, PluginListSourceRemote, false
}

func (s *Service) pluginsFromBundledSeed(version string) []Plugin {
	seed, err := loadOfficialDependencySeed(version)
	if err != nil || seed == nil || len(seed.Catalog) == 0 {
		return nil
	}

	plugins := make([]Plugin, 0, len(seed.Catalog))
	for _, item := range seed.Catalog {
		name := strings.TrimSpace(item.Name)
		artifactID := strings.TrimSpace(item.ArtifactID)
		if name == "" || artifactID == "" {
			continue
		}
		docURL := fmt.Sprintf("%s/%s/connector-v2", SeaTunnelDocsBaseURL, version)
		if strings.TrimSpace(item.DocURL) != "" {
			docURL = strings.TrimSpace(item.DocURL)
			if seed.TemplateVersion != "" && version != "" {
				docURL = strings.Replace(docURL, "/docs/"+seed.TemplateVersion+"/", "/docs/"+version+"/", 1)
			}
		}

		plugins = append(plugins, Plugin{
			Name:        name,
			DisplayName: firstNonEmpty(item.DisplayName, strings.Title(strings.ReplaceAll(name, "-", " "))),
			Category:    PluginCategoryConnector,
			Version:     version,
			Description: fmt.Sprintf("SeaTunnel %s connector", firstNonEmpty(item.DisplayName, name)),
			GroupID:     firstNonEmpty(item.GroupID, "org.apache.seatunnel"),
			ArtifactID:  artifactID,
			DocURL:      docURL,
		})
	}

	plugins = s.filterHiddenPluginsForVersion(version, plugins)
	sort.Slice(plugins, func(i, j int) bool {
		return plugins[i].Name < plugins[j].Name
	})
	return plugins
}

func catalogFetchFailureKey(version string, mirror MirrorSource) string {
	return strings.TrimSpace(version) + ":" + string(mirror)
}

func (s *Service) shouldSkipRemoteCatalogFetch(version string, mirror MirrorSource) bool {
	key := catalogFetchFailureKey(version, mirror)
	s.pluginsMu.RLock()
	until := s.catalogFetchFailureUntil[key]
	s.pluginsMu.RUnlock()
	return !until.IsZero() && time.Now().Before(until)
}

func (s *Service) markRemoteCatalogFetchFailed(version string, mirror MirrorSource) {
	key := catalogFetchFailureKey(version, mirror)
	s.pluginsMu.Lock()
	s.catalogFetchFailureUntil[key] = time.Now().Add(10 * time.Minute)
	s.pluginsMu.Unlock()
}

func (s *Service) clearRemoteCatalogFetchFailure(version string, mirror MirrorSource) {
	key := catalogFetchFailureKey(version, mirror)
	s.pluginsMu.Lock()
	delete(s.catalogFetchFailureUntil, key)
	s.pluginsMu.Unlock()
}

func (s *Service) fetchPluginsFromDocs(ctx context.Context, version string, mirror MirrorSource) ([]Plugin, MirrorSource, error) {

	connectors, usedMirror, err := s.fetchConnectorsFromMaven(ctx, version, mirror)
	if err != nil {
		return nil, mirror, fmt.Errorf("failed to fetch connectors from Maven: %w", err)
	}

	if len(connectors) == 0 {
		return nil, usedMirror, fmt.Errorf("no connectors found for version %s", version)
	}

	return connectors, usedMirror, nil
}

func (s *Service) fetchConnectorsFromMaven(ctx context.Context, version string, mirror MirrorSource) ([]Plugin, MirrorSource, error) {
	var lastErr error
	for _, candidate := range connectorMirrorFallbackOrder(mirror) {
		logger.InfoF(ctx, "[Plugin] Fetching connectors from Maven for version %s via mirror %s", version, candidate)
		connectors, err := s.fetchConnectorsFromMirror(ctx, version, candidate)
		if err == nil {
			return connectors, candidate, nil
		}
		lastErr = err
		logger.WarnF(ctx, "[Plugin] Mirror %s connector discovery failed: %v", candidate, err)
	}
	return nil, mirror, lastErr
}

func connectorMirrorFallbackOrder(preferred MirrorSource) []MirrorSource {
	ordered := []MirrorSource{}
	add := func(item MirrorSource) {
		if _, ok := MirrorURLs[item]; !ok {
			return
		}
		for _, existing := range ordered {
			if existing == item {
				return
			}
		}
		ordered = append(ordered, item)
	}
	add(preferred)
	add(MirrorSourceAliyun)
	add(MirrorSourceHuaweiCloud)
	add(MirrorSourceApache)
	return ordered
}

func (s *Service) fetchConnectorsFromMirror(ctx context.Context, version string, mirror MirrorSource) ([]Plugin, error) {

	client := &http.Client{Timeout: PluginFetchTimeout}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, connectorRepoBaseURL(mirror)+"/", nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	applyMavenRequestHeaders(req)

	resp, err := client.Do(req)
	if err != nil {
		logger.ErrorF(ctx, "[Plugin] Failed to fetch Maven repo: %v", err)
		return nil, fmt.Errorf("failed to fetch Maven repo: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		logger.ErrorF(ctx, "[Plugin] Maven repo returned status %d", resp.StatusCode)
		return nil, fmt.Errorf("unexpected status code: %d", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}

	pattern := `<a[^>]*href="(connector-[^/"]+)/"[^>]*>`
	re := regexp.MustCompile(pattern)
	matches := re.FindAllStringSubmatch(string(body), -1)

	var candidates []string
	seen := make(map[string]bool)
	for _, match := range matches {
		if len(match) < 2 {
			continue
		}
		artifactID := match[1]
		if strings.Contains(artifactID, "-e2e") || isSkippedModule(artifactID) || seen[artifactID] {
			continue
		}
		seen[artifactID] = true
		candidates = append(candidates, artifactID)
	}

	logger.InfoF(ctx, "[Plugin] Checking %d connector candidates concurrently", len(candidates))

	const maxConcurrency = 10
	sem := make(chan struct{}, maxConcurrency)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var plugins []Plugin

	for _, artifactID := range candidates {
		wg.Add(1)
		go func(aid string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			hasVersion, err := s.checkConnectorVersion(ctx, aid, version, mirror)
			if err != nil || !hasVersion {
				return
			}

			plugin := s.createPluginFromArtifactID(aid, version)
			mu.Lock()
			plugins = append(plugins, plugin)
			mu.Unlock()
		}(artifactID)
	}

	wg.Wait()
	logger.InfoF(ctx, "[Plugin] Found %d connectors with version %s", len(plugins), version)
	return plugins, nil
}

func (s *Service) checkConnectorVersion(ctx context.Context, artifactID, version string, mirror MirrorSource) (bool, error) {
	url := fmt.Sprintf("%s/%s/", connectorRepoBaseURL(mirror), artifactID)

	client := &http.Client{Timeout: 10 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return false, err
	}
	applyMavenRequestHeaders(req)

	resp, err := client.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		if mirror != MirrorSourceApache {
			return s.checkConnectorVersion(ctx, artifactID, version, MirrorSourceApache)
		}
		return false, nil
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return false, err
	}

	pattern := fmt.Sprintf(`<a[^>]*href="%s/"`, regexp.QuoteMeta(version))
	matched, _ := regexp.MatchString(pattern, string(body))
	return matched, nil
}

func (s *Service) createPluginFromArtifactID(artifactID, version string) Plugin {

	name := strings.TrimPrefix(artifactID, "connector-")

	displayName := strings.Title(strings.ReplaceAll(name, "-", " "))

	return Plugin{
		Name:        name,
		DisplayName: displayName,
		Category:    PluginCategoryConnector,
		Version:     version,
		Description: fmt.Sprintf("SeaTunnel %s connector", displayName),
		GroupID:     "org.apache.seatunnel",
		ArtifactID:  artifactID,
		DocURL:      fmt.Sprintf("%s/%s/connector-v2", SeaTunnelDocsBaseURL, version),
	}
}

func getArtifactID(name string) string {
	return getArtifactIDForPath(name)
}

func (s *Service) RefreshPlugins(ctx context.Context, version string, mirror MirrorSource) ([]Plugin, error) {
	if version == "" {
		version = seatunnel.DefaultVersion()
	}
	if mirror == "" {
		mirror = MirrorSourceApache
	}
	if _, ok := MirrorURLs[mirror]; !ok {
		return nil, ErrInvalidMirror
	}

	plugins, usedMirror, err := s.fetchPluginsFromDocs(ctx, version, mirror)
	if err != nil {
		return nil, err
	}

	refreshedAt := time.Now()
	if err := s.persistPluginCatalog(ctx, version, plugins, PluginCatalogSourceRemote, usedMirror, refreshedAt); err != nil {
		logger.WarnF(ctx, "[Plugin] failed to persist refreshed plugin catalog: %v", err)
	}

	s.pluginsMu.Lock()
	s.cachedPlugins[version] = plugins
	s.pluginsCacheTime[version] = time.Now()
	s.pluginsMu.Unlock()

	return plugins, nil
}

func (s *Service) GetPluginInfo(ctx context.Context, name string, version string) (*Plugin, error) {
	return s.getPluginInfoWithMirror(ctx, name, version, MirrorSourceApache)
}

func (s *Service) getPluginInfoWithMirror(ctx context.Context, name string, version string, mirror MirrorSource) (*Plugin, error) {
	if version == "" {
		version = seatunnel.DefaultVersion()
	}

	normalizedName := strings.ToLower(name)

	fetchedPlugins, _, _, _, _ := s.getPlugins(ctx, version, mirror)
	for _, p := range fetchedPlugins {
		if strings.ToLower(p.Name) == normalizedName {
			enriched := s.enrichPluginsWithDependencyState(ctx, version, []Plugin{p})
			if len(enriched) > 0 {
				return &enriched[0], nil
			}
			return &p, nil
		}
	}

	return nil, ErrPluginNotAvailable
}

func (s *Service) ListInstalledPluginNames(ctx context.Context, clusterID uint) ([]string, error) {
	plugins, err := s.repo.ListByCluster(ctx, clusterID)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(plugins))
	seen := make(map[string]struct{}, len(plugins))
	for _, p := range plugins {
		name := strings.TrimSpace(p.PluginName)
		if name == "" {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		names = append(names, name)
	}
	return names, nil
}

func (s *Service) ListInstalledPlugins(ctx context.Context, clusterID uint) ([]InstalledPlugin, error) {
	plugins, err := s.repo.ListByCluster(ctx, clusterID)
	if err != nil {
		return nil, err
	}
	plugins = s.reconcileInstalledPluginVersions(ctx, clusterID, plugins)
	plugins = s.dedupeInstalledPlugins(ctx, clusterID, plugins)

	localPlugins, err := s.downloader.ListLocalPlugins()
	if err != nil {
		logger.WarnF(ctx, "[Plugin] failed to load local plugin metadata: %v", err)
		return plugins, nil
	}

	type localPluginMetadataView struct {
		selectedProfileKeys []string
		attachedConnectors  []string
		dependencies        []PluginDependency
	}

	localByKey := make(map[string]localPluginMetadataView, len(localPlugins))
	for _, local := range localPlugins {
		key := fmt.Sprintf("%s:%s", local.Name, local.Version)
		localByKey[key] = localPluginMetadataView{
			selectedProfileKeys: append([]string(nil), local.SelectedProfileKeys...),
			attachedConnectors:  append([]string(nil), local.AttachedConnectors...),
			dependencies:        append([]PluginDependency(nil), local.Dependencies...),
		}
	}

	for index := range plugins {
		key := fmt.Sprintf("%s:%s", plugins[index].PluginName, plugins[index].Version)
		if metadata, ok := localByKey[key]; ok {

			if len(plugins[index].SelectedProfileKeys) == 0 {
				plugins[index].SelectedProfileKeys = metadata.selectedProfileKeys
			}
			plugins[index].AttachedConnectors = metadata.attachedConnectors
			plugins[index].Dependencies = metadata.dependencies
		}

		if len(plugins[index].SelectedProfileKeys) == 0 {
			for _, local := range localPlugins {
				if local.Name == plugins[index].PluginName && len(local.SelectedProfileKeys) > 0 {
					plugins[index].SelectedProfileKeys = append([]string(nil), local.SelectedProfileKeys...)
					break
				}
			}
		}
	}

	return plugins, nil
}

func (s *Service) ListVisibleInstalledPlugins(ctx context.Context, clusterID uint) ([]InstalledPlugin, error) {
	plugins, err := s.ListInstalledPlugins(ctx, clusterID)
	if err != nil {
		return nil, err
	}
	return s.mergeBundledConnectors(ctx, clusterID, plugins), nil
}

func (s *Service) dedupeInstalledPlugins(ctx context.Context, clusterID uint, plugins []InstalledPlugin) []InstalledPlugin {
	if len(plugins) <= 1 {
		return plugins
	}

	result := make([]InstalledPlugin, 0, len(plugins))
	seen := make(map[string]InstalledPlugin, len(plugins))
	for _, plugin := range plugins {
		key := strings.TrimSpace(plugin.PluginName)
		if key == "" {
			result = append(result, plugin)
			continue
		}

		existing, exists := seen[key]
		if !exists {
			seen[key] = plugin
			continue
		}

		keep := existing
		drop := plugin
		if plugin.UpdatedAt.After(existing.UpdatedAt) || plugin.InstalledAt.After(existing.InstalledAt) {
			keep = plugin
			drop = existing
			seen[key] = plugin
		}

		if drop.ID > 0 {
			if err := s.repo.Delete(ctx, drop.ID); err != nil {
				logger.WarnF(ctx, "[Plugin] failed to delete duplicate plugin record: cluster=%d plugin=%s id=%d err=%v", clusterID, drop.PluginName, drop.ID, err)
			} else {
				logger.InfoF(ctx, "[Plugin] duplicate plugin record cleaned: cluster=%d plugin=%s removed_id=%d kept_id=%d", clusterID, drop.PluginName, drop.ID, keep.ID)
			}
		}
	}

	for _, plugin := range plugins {
		key := strings.TrimSpace(plugin.PluginName)
		if key == "" {
			continue
		}
		if kept, ok := seen[key]; ok && kept.ID == plugin.ID {
			result = append(result, kept)
			delete(seen, key)
		}
	}

	return result
}

func (s *Service) mergeBundledConnectors(ctx context.Context, clusterID uint, plugins []InstalledPlugin) []InstalledPlugin {
	extras := s.cachedBundledConnectors(ctx, clusterID)
	if len(extras) == 0 {
		return plugins
	}
	seen := make(map[string]struct{}, len(plugins)*2)
	for _, plugin := range plugins {
		if name := strings.ToLower(strings.TrimSpace(plugin.PluginName)); name != "" {
			seen[name] = struct{}{}
		}
		if artifact := strings.ToLower(strings.TrimSpace(plugin.ArtifactID)); artifact != "" {
			seen[artifact] = struct{}{}
		}
	}
	now := time.Now()
	for _, extra := range extras {
		name := strings.ToLower(strings.TrimSpace(extra.PluginName))
		artifact := strings.ToLower(strings.TrimSpace(extra.ArtifactID))
		if name != "" {
			if _, ok := seen[name]; ok {
				continue
			}
		}
		if artifact != "" {
			if _, ok := seen[artifact]; ok {
				continue
			}
		}
		if name != "" {
			seen[name] = struct{}{}
		}
		if artifact != "" {
			seen[artifact] = struct{}{}
		}
		item := extra
		item.ClusterID = clusterID
		item.Bundled = true
		if item.InstalledAt.IsZero() {
			item.InstalledAt = now
		}
		plugins = append(plugins, item)
	}
	return plugins
}

func (s *Service) cachedBundledConnectors(ctx context.Context, clusterID uint) []InstalledPlugin {
	if bundledConnectorCacheTTL > 0 {
		s.bundledConnectorsMu.RLock()
		if entry, ok := s.bundledConnectors[clusterID]; ok && time.Now().Before(entry.until) {
			extras := append([]InstalledPlugin(nil), entry.extras...)
			s.bundledConnectorsMu.RUnlock()
			return extras
		}
		s.bundledConnectorsMu.RUnlock()
	}
	extras := s.fetchBundledConnectors(ctx, clusterID)
	if bundledConnectorCacheTTL > 0 {
		s.bundledConnectorsMu.Lock()
		if s.bundledConnectors == nil {
			s.bundledConnectors = make(map[uint]bundledConnectorCacheEntry)
		}
		s.bundledConnectors[clusterID] = bundledConnectorCacheEntry{
			extras: append([]InstalledPlugin(nil), extras...),
			until:  time.Now().Add(bundledConnectorCacheTTL),
		}
		s.bundledConnectorsMu.Unlock()
	}
	return extras
}

func (s *Service) fetchBundledConnectors(ctx context.Context, clusterID uint) []InstalledPlugin {

	if lister, ok := s.clusterGetter.(k8sImageConnectorLister); ok {
		if checker, is := s.clusterGetter.(clusterInfraChecker); is && checker.IsKubernetesCluster(ctx, clusterID) {
			items, err := lister.ListK8sImageConnectors(ctx, clusterID)
			if err != nil {
				logger.WarnF(ctx, "list k8s image connectors for cluster %d failed: %v", clusterID, err)
				return nil
			}
			now := time.Now()
			out := make([]InstalledPlugin, 0, len(items))
			for _, item := range items {
				out = append(out, InstalledPlugin{
					PluginName:  item.Name,
					ArtifactID:  getArtifactIDForPath(item.Name),
					Category:    PluginCategoryConnector,
					Status:      PluginStatusInstalled,
					InstalledAt: now,
					Bundled:     true,
				})
			}
			return out
		}
	}
	if s.agentCommandSender == nil || s.clusterNodeGetter == nil || s.hostInfoGetter == nil {
		return nil
	}
	nodes, err := s.clusterNodeGetter.GetClusterNodes(ctx, clusterID)
	if err != nil {
		logger.WarnF(ctx, "list cluster %d nodes failed, skip bundled connector merge: %v", clusterID, err)
		return nil
	}

	details := s.firstNodeConnectorDetails(ctx, nodes)
	if len(details) == 0 {
		return nil
	}
	now := time.Now()
	extras := make([]InstalledPlugin, 0, len(details))
	seen := make(map[string]struct{}, len(details)*2)
	for _, item := range details {
		pluginName := pluginNameFromConnectorList(item.Name)
		if pluginName == "" {
			continue
		}
		artifactID := getArtifactIDForPath(pluginName)
		if _, ok := seen[strings.ToLower(pluginName)]; ok {
			continue
		}
		if _, ok := seen[strings.ToLower(artifactID)]; ok {
			continue
		}
		seen[strings.ToLower(pluginName)] = struct{}{}
		seen[strings.ToLower(artifactID)] = struct{}{}
		extras = append(extras, InstalledPlugin{
			PluginName:  pluginName,
			ArtifactID:  artifactID,
			Category:    PluginCategoryConnector,
			Version:     strings.TrimSpace(item.Version),
			Status:      PluginStatusInstalled,
			InstallPath: strings.TrimSpace(item.ConnectorPath),
			InstalledAt: now,
			Bundled:     true,
		})
	}
	return extras
}

func connectorProbeRank(node ClusterNodeInfo) int {
	role := strings.ToLower(strings.TrimSpace(node.Role))
	master := role == "master" || role == "master/worker"
	switch {
	case node.IsOnline && master:
		return 0
	case node.IsOnline:
		return 1
	case master:
		return 2
	default:
		return 3
	}
}

func connectorProbeOrder(nodes []ClusterNodeInfo) []ClusterNodeInfo {
	ordered := append([]ClusterNodeInfo(nil), nodes...)
	sort.SliceStable(ordered, func(i, j int) bool {
		return connectorProbeRank(ordered[i]) < connectorProbeRank(ordered[j])
	})
	return ordered
}

func (s *Service) firstNodeConnectorDetails(ctx context.Context, nodes []ClusterNodeInfo) []nodeConnectorDetail {
	listCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	for _, node := range connectorProbeOrder(nodes) {
		if listCtx.Err() != nil {
			break
		}
		agentID, hostErr := s.hostInfoGetter.GetHostAgentID(listCtx, node.HostID)
		if hostErr != nil || strings.TrimSpace(agentID) == "" || strings.TrimSpace(node.InstallDir) == "" {
			continue
		}
		details, listErr := s.listNodeConnectorDetails(listCtx, agentID, node.InstallDir)
		if listErr != nil {
			logger.WarnF(ctx, "list connectors on node %d failed: %v", node.NodeID, listErr)
			continue
		}
		if len(details) > 0 {
			return details
		}
	}
	return nil
}

func (s *Service) reconcileInstalledPluginVersions(ctx context.Context, clusterID uint, plugins []InstalledPlugin) []InstalledPlugin {
	if len(plugins) == 0 || s.clusterGetter == nil {
		return plugins
	}

	clusterVersion, err := s.clusterGetter.GetClusterVersion(ctx, clusterID)
	if err != nil || strings.TrimSpace(clusterVersion) == "" {
		return plugins
	}
	clusterVersion = strings.TrimSpace(clusterVersion)
	now := time.Now()

	for index := range plugins {
		if strings.TrimSpace(plugins[index].Version) == clusterVersion {
			continue
		}

		plugins[index].Version = clusterVersion
		if strings.TrimSpace(plugins[index].ArtifactID) != "" {
			plugins[index].InstallPath = fmt.Sprintf("connectors/%s-%s.jar", plugins[index].ArtifactID, clusterVersion)
		}
		plugins[index].UpdatedAt = now

		if updateErr := s.repo.Update(ctx, &plugins[index]); updateErr != nil {
			logger.WarnF(
				ctx,
				"[Plugin] 对齐集群 %d 已安装插件 %s 版本到 %s 失败: %v",
				clusterID,
				plugins[index].PluginName,
				clusterVersion,
				updateErr,
			)
		}
	}

	return plugins
}

func (s *Service) GetInstalledPlugin(ctx context.Context, clusterID uint, pluginName string) (*InstalledPlugin, error) {
	return s.repo.GetByClusterAndName(ctx, clusterID, pluginName)
}

func (s *Service) InstallPlugin(ctx context.Context, clusterID uint, req *InstallPluginRequest) (*InstalledPlugin, error) {
	if err := s.guardK8sPluginWrite(ctx, clusterID); err != nil {
		return nil, err
	}

	return s.InstallPluginToCluster(ctx, clusterID, req)
}

func (s *Service) UninstallPlugin(ctx context.Context, clusterID uint, pluginName string) error {
	if err := s.guardK8sPluginWrite(ctx, clusterID); err != nil {
		return err
	}
	plugin, err := s.repo.GetByClusterAndName(ctx, clusterID, pluginName)
	if err != nil {
		return err
	}

	if s.agentCommandSender != nil && s.clusterNodeGetter != nil && s.hostInfoGetter != nil {
		nodes, err := s.clusterNodeGetter.GetClusterNodes(ctx, clusterID)
		if err != nil {
			logger.WarnF(ctx, "[Plugin] Uninstall: failed to get cluster nodes: %v", err)
		} else {
			for _, node := range nodes {
				agentID, err := s.hostInfoGetter.GetHostAgentID(ctx, node.HostID)
				if err != nil || agentID == "" {
					logger.WarnF(ctx, "[Plugin] Uninstall: skip node %d (host %d), no agent", node.NodeID, node.HostID)
					continue
				}

				agentPluginName := pluginName
				if artifact := strings.TrimSpace(plugin.ArtifactID); artifact != "" {
					agentPluginName = strings.TrimPrefix(artifact, "connector-")
				}
				params := map[string]string{
					"plugin_name":         agentPluginName,
					"version":             plugin.Version,
					"install_path":        node.InstallDir,
					"remove_dependencies": "true",
				}
				success, message, sendErr := s.agentCommandSender.SendCommand(ctx, agentID, "uninstall_plugin", params)
				if sendErr != nil {
					logger.WarnF(ctx, "[Plugin] Uninstall: send to agent %s failed: %v", agentID, sendErr)
					continue
				}
				if !success {
					logger.WarnF(ctx, "[Plugin] Uninstall: agent %s returned failure: %s", agentID, message)
				}
			}
		}
	}

	return s.repo.DeleteByClusterAndName(ctx, clusterID, pluginName)
}

func (s *Service) EnablePlugin(ctx context.Context, clusterID uint, pluginName string) (*InstalledPlugin, error) {
	if err := s.guardK8sPluginWrite(ctx, clusterID); err != nil {
		return nil, err
	}
	plugin, err := s.repo.GetByClusterAndName(ctx, clusterID, pluginName)
	if err != nil {
		return nil, err
	}

	plugin.Status = PluginStatusEnabled
	plugin.UpdatedAt = time.Now()

	if err := s.repo.Update(ctx, plugin); err != nil {
		return nil, err
	}

	return plugin, nil
}

func (s *Service) DisablePlugin(ctx context.Context, clusterID uint, pluginName string) (*InstalledPlugin, error) {
	if err := s.guardK8sPluginWrite(ctx, clusterID); err != nil {
		return nil, err
	}
	plugin, err := s.repo.GetByClusterAndName(ctx, clusterID, pluginName)
	if err != nil {
		return nil, err
	}

	plugin.Status = PluginStatusDisabled
	plugin.UpdatedAt = time.Now()

	if err := s.repo.Update(ctx, plugin); err != nil {
		return nil, err
	}

	return plugin, nil
}

func (s *Service) DownloadPlugin(ctx context.Context, name, version string, mirror MirrorSource, profileKeys []string) (*DownloadProgress, error) {
	if version == "" {
		version = seatunnel.DefaultVersion()
	}

	if mirror == "" {
		mirror = MirrorSourceApache
	}

	plugin, err := s.getPluginInfoWithMirror(ctx, name, version, mirror)
	if err != nil {
		return nil, err
	}

	if plugin.ArtifactID == "" {
		plugin.ArtifactID = getArtifactID(name)
		logger.Warn(ctx, "plugin artifact id missing, fallback applied", zap.String("plugin", name), zap.String("artifact_id", plugin.ArtifactID))
	}
	logger.Debug(ctx, "plugin download requested", zap.String("plugin", plugin.Name), zap.String("artifact_id", plugin.ArtifactID), zap.String("version", plugin.Version))

	selectedProfiles := normalizeProfileKeys(profileKeys)

	deps, err := s.GetPluginDependenciesForVersionAndProfiles(ctx, name, version, selectedProfiles)
	if err == nil && len(deps) > 0 {
		plugin.Dependencies = deps
		logger.Debug(ctx, "plugin dependencies loaded", zap.String("plugin", name), zap.Int("dependency_count", len(deps)))
	}

	connectorReady := s.isPluginConnectorDownloaded(plugin, version)
	dependenciesReady := s.arePluginDependenciesDownloaded(plugin)

	if connectorReady && dependenciesReady {
		return &DownloadProgress{
			PluginName:          name,
			Version:             version,
			Status:              "completed",
			Progress:            100,
			CurrentStep:         locale.Pick(ctx, "已下载", "Already downloaded"),
			SelectedProfileKeys: selectedProfiles,
			ConnectorCount:      1,
			ConnectorCompleted:  1,
			DependencyCount:     len(plugin.Dependencies),
			DependencyCompleted: len(plugin.Dependencies),
		}, nil
	}

	go func() {
		downloadCtx := context.WithoutCancel(ctx)
		downloadCtx = logger.WithFields(downloadCtx, zap.String("plugin", name), zap.String("version", version), zap.String("mirror", string(mirror)))
		if err := s.downloader.DownloadPlugin(downloadCtx, plugin, mirror, selectedProfiles, connectorReady, dependenciesReady, nil); err != nil {
			logger.Error(downloadCtx, "plugin download failed", zap.Error(err))
			return
		}
		s.InvalidateLocalPluginsCache()
		logger.Info(downloadCtx, "plugin download completed")
	}()

	return &DownloadProgress{
		PluginName:          name,
		Version:             version,
		Status:              "downloading",
		Progress:            0,
		CurrentStep:         locale.Pick(ctx, "开始下载", "Starting download"),
		StartTime:           time.Now(),
		SelectedProfileKeys: selectedProfiles,
		ConnectorCount:      1,
		ConnectorCompleted:  0,
		DependencyCount:     len(plugin.Dependencies),
		DependencyCompleted: 0,
	}, nil
}

func (s *Service) GetDownloadStatus(name, version string, profileKeys []string) *DownloadProgress {

	progress := s.downloader.GetDownloadProgress(name, version)
	if progress != nil {
		return progress
	}

	selectedProfiles := normalizeProfileKeys(profileKeys)
	plugin := &Plugin{Name: name, Version: version}
	if info, err := s.GetPluginInfo(context.Background(), name, version); err == nil && info != nil {
		plugin = info
		if deps, depErr := s.GetPluginDependenciesForVersionAndProfiles(context.Background(), name, version, selectedProfiles); depErr == nil {
			plugin.Dependencies = deps
		}
	}

	connectorDownloaded := s.isPluginConnectorDownloaded(plugin, version)

	if connectorDownloaded && (len(plugin.Dependencies) == 0 || s.arePluginDependenciesDownloaded(plugin)) {
		return &DownloadProgress{
			PluginName:          name,
			Version:             version,
			Status:              "completed",
			Progress:            100,
			CurrentStep:         "Downloaded",
			SelectedProfileKeys: selectedProfiles,
			ConnectorCount:      1,
			ConnectorCompleted:  1,
			DependencyCount:     len(plugin.Dependencies),
			DependencyCompleted: len(plugin.Dependencies),
		}
	}

	if connectorDownloaded {
		if metadata, metaErr := s.downloader.readPluginMetadata(name, version); metaErr == nil {
			pendingFailures := s.downloader.filterPendingDependencyFailures(version, metadata.DependencyFailures)
			completedDeps := s.countDownloadedDependencies(plugin)
			status := &DownloadProgress{
				PluginName:          name,
				Version:             version,
				Status:              "completed",
				Progress:            100,
				CurrentStep:         "Downloaded",
				SelectedProfileKeys: selectedProfiles,
				ConnectorCount:      1,
				ConnectorCompleted:  1,
				DependencyCount:     len(plugin.Dependencies),
				DependencyCompleted: completedDeps,
				DependencyFailures:  pendingFailures,
			}
			if len(pendingFailures) > 0 {
				status.Message = fmt.Sprintf("Warning: %d dependencies failed to download", len(pendingFailures))
			}
			return status
		}
	}

	return &DownloadProgress{
		PluginName:          name,
		Version:             version,
		Status:              "not_started",
		Progress:            0,
		CurrentStep:         "Not downloaded",
		SelectedProfileKeys: selectedProfiles,
		ConnectorCount:      1,
		ConnectorCompleted:  0,
		DependencyCount:     len(plugin.Dependencies),
		DependencyCompleted: 0,
	}
}

var localPluginsCacheTTL = 30 * time.Second

func (s *Service) InvalidateLocalPluginsCache() {
	if s == nil {
		return
	}
	s.localPluginsCacheMu.Lock()
	s.localPluginsCache = nil
	s.localPluginsCacheAt = time.Time{}
	s.localPluginsCacheGen++
	s.localPluginsCacheMu.Unlock()
}

func (s *Service) ListLocalPlugins() ([]LocalPlugin, error) {
	if s == nil {
		return nil, fmt.Errorf("plugin service unavailable")
	}
	s.localPluginsCacheMu.RLock()
	if s.localPluginsCache != nil && time.Since(s.localPluginsCacheAt) < localPluginsCacheTTL {
		cached := append([]LocalPlugin(nil), s.localPluginsCache...)
		s.localPluginsCacheMu.RUnlock()
		return cached, nil
	}
	gen := s.localPluginsCacheGen
	s.localPluginsCacheMu.RUnlock()

	plugins, err := s.listLocalPluginsUncached()
	if err != nil {
		return nil, err
	}
	s.localPluginsCacheMu.Lock()
	if gen == s.localPluginsCacheGen {
		s.localPluginsCache = append([]LocalPlugin(nil), plugins...)
		s.localPluginsCacheAt = time.Now()
	}
	s.localPluginsCacheMu.Unlock()
	return plugins, nil
}

func (s *Service) listLocalPluginsUncached() ([]LocalPlugin, error) {
	plugins, err := s.downloader.ListLocalPlugins()
	if err != nil {
		return nil, err
	}
	ctx := context.Background()
	seededVersions := make(map[string]struct{})
	for i := range plugins {
		ver := strings.TrimSpace(plugins[i].Version)
		if ver != "" {
			if _, ok := seededVersions[ver]; !ok {
				s.ensureBundledSeedLoaded(ctx, ver)
				seededVersions[ver] = struct{}{}
			}
		}
		profiles, _, _, _, _, _ := s.resolveStoredOfficialDependencies(ctx, plugins[i].Name, plugins[i].Version, nil)
		plugins[i].RequiresProfileSelection = profilesRequireExplicitSelection(profiles)

		if len(plugins[i].Dependencies) > 0 {
			continue
		}
		deps, depErr := s.GetPluginDependenciesForVersionAndProfiles(
			ctx,
			plugins[i].Name,
			plugins[i].Version,
			plugins[i].SelectedProfileKeys,
		)
		if depErr != nil || len(deps) == 0 {
			continue
		}
		plugins[i].Dependencies = deps
		attached := make([]string, 0)
		seenAttached := make(map[string]struct{})
		for _, dep := range deps {
			if strings.TrimSpace(dep.TargetDir) == "connectors" {
				if _, exists := seenAttached[dep.ArtifactID]; exists {
					continue
				}
				seenAttached[dep.ArtifactID] = struct{}{}
				attached = append(attached, dep.ArtifactID)
			}
		}
		plugins[i].AttachedConnectors = attached
	}
	return plugins, nil
}

type DownloadAllPluginsProgress struct {
	Total      int    `json:"total"`
	Downloaded int    `json:"downloaded"`
	Failed     int    `json:"failed"`
	Skipped    int    `json:"skipped"`
	Status     string `json:"status"`
	Message    string `json:"message"`
}

func (s *Service) DownloadAllPlugins(ctx context.Context, version string, mirror MirrorSource, selectedProfilesByPlugin map[string][]string) (*DownloadAllPluginsProgress, error) {
	if version == "" {
		version = seatunnel.DefaultVersion()
	}
	if mirror == "" {
		mirror = MirrorSourceApache
	}

	plugins, _, _, _, _ := s.getPlugins(ctx, version, mirror)
	s.ensureBundledSeedLoaded(ctx, version)
	plugins = s.enrichPluginsWithDependencyState(ctx, version, plugins)
	if len(plugins) == 0 {
		return nil, fmt.Errorf("no plugins found for version %s", version)
	}

	progress := &DownloadAllPluginsProgress{
		Total:   len(plugins),
		Status:  "downloading",
		Message: locale.Pick(ctx, fmt.Sprintf("开始下载 %d 个插件", len(plugins)), fmt.Sprintf("Starting download of %d plugins", len(plugins))),
	}

	go func() {
		downloadCtx := context.WithoutCancel(ctx)
		for i := range plugins {
			plugin := &plugins[i]
			selectedProfiles := normalizeProfileKeys(selectedProfilesByPlugin[plugin.Name])

			if s.isPluginConnectorDownloaded(plugin, version) {
				progress.Skipped++
				continue
			}

			if requiresExplicitProfileSelection(plugin) && len(selectedProfiles) == 0 {
				progress.Skipped++
				logger.Info(downloadCtx, "plugin download skipped because profile selection is required", zap.String("plugin", plugin.Name), zap.String("version", version))
				continue
			}

			deps, err := s.GetPluginDependenciesForVersionAndProfiles(downloadCtx, plugin.Name, version, selectedProfiles)
			if err == nil && len(deps) > 0 {
				plugin.Dependencies = deps
			}

			err = s.downloader.DownloadPlugin(downloadCtx, plugin, mirror, selectedProfiles, false, false, nil)
			if err != nil {
				progress.Failed++
				logger.Error(downloadCtx, "plugin batch download failed", zap.String("plugin", plugin.Name), zap.String("version", version), zap.Error(err))
			} else {
				progress.Downloaded++
				s.InvalidateLocalPluginsCache()
				logger.Info(downloadCtx, "plugin batch download completed", zap.String("plugin", plugin.Name), zap.String("version", version))
			}
		}
		progress.Status = "completed"
		progress.Message = locale.Pick(downloadCtx,
			fmt.Sprintf("下载完成：成功 %d 个，跳过 %d 个，失败 %d 个", progress.Downloaded, progress.Skipped, progress.Failed),
			fmt.Sprintf("Download completed: %d downloaded, %d skipped, %d failed", progress.Downloaded, progress.Skipped, progress.Failed),
		)
	}()

	return progress, nil
}

func requiresExplicitProfileSelection(plugin *Plugin) bool {
	if plugin == nil {
		return false
	}
	return plugin.RequiresProfileSelection
}

func (s *Service) isPluginConnectorDownloaded(plugin *Plugin, version string) bool {
	if plugin == nil {
		return false
	}
	if plugin.Version != "" {
		version = plugin.Version
	}
	if artifactID := strings.TrimSpace(plugin.ArtifactID); artifactID != "" {
		return s.downloader.IsConnectorDownloadedByArtifactID(artifactID, version)
	}
	return s.downloader.IsConnectorDownloaded(plugin.Name, version)
}

func (s *Service) DeleteLocalPlugin(name, version string) error {
	err := s.downloader.DeleteLocalPlugin(name, version)
	if err == nil {
		s.InvalidateLocalPluginsCache()
	}
	return err
}

func (s *Service) resolveLocalArtifactID(ctx context.Context, name, version string) string {
	normalizedName := strings.ToLower(strings.TrimSpace(name))
	if normalizedName == "" {
		return ""
	}
	if strings.TrimSpace(version) == "" {
		version = seatunnel.DefaultVersion()
	}
	if persisted, _, _ := s.loadPluginsFromCatalog(ctx, version); len(persisted) > 0 {
		for _, p := range persisted {
			if strings.ToLower(p.Name) == normalizedName && strings.TrimSpace(p.ArtifactID) != "" {
				return strings.TrimSpace(p.ArtifactID)
			}
		}
	}
	for _, p := range s.pluginsFromBundledSeed(version) {
		if strings.ToLower(p.Name) == normalizedName && strings.TrimSpace(p.ArtifactID) != "" {
			return strings.TrimSpace(p.ArtifactID)
		}
	}
	return getArtifactID(name)
}

func (s *Service) IsPluginDownloaded(name, version string) bool {
	if artifactID := s.resolveLocalArtifactID(context.Background(), name, version); artifactID != "" {
		if s.downloader.IsConnectorDownloadedByArtifactID(artifactID, version) {
			return true
		}
	}
	return s.downloader.IsConnectorDownloaded(name, version)
}

func (s *Service) ListActiveDownloads() []*DownloadProgress {
	return s.downloader.ListActiveDownloads()
}

func cloneInstallProgress(src *PluginInstallStatus) *PluginInstallStatus {
	if src == nil {
		return nil
	}
	cp := *src
	if src.StartedAt != nil {
		t := *src.StartedAt
		cp.StartedAt = &t
	}
	if src.NodeResults != nil {
		cp.NodeResults = append([]PluginNodeInstallResult(nil), src.NodeResults...)
	}
	return &cp
}

func (s *Service) GetInstallProgress(clusterID uint, pluginName string) *PluginInstallStatus {
	key := fmt.Sprintf("%d:%s", clusterID, pluginName)

	s.installProgressMu.RLock()
	defer s.installProgressMu.RUnlock()

	if progress, exists := s.installProgress[key]; exists {
		return cloneInstallProgress(progress)
	}

	return nil
}

func (s *Service) setInstallProgress(clusterID uint, pluginName string, status *PluginInstallStatus) {
	key := fmt.Sprintf("%d:%s", clusterID, pluginName)

	s.installProgressMu.Lock()
	defer s.installProgressMu.Unlock()

	s.installProgress[key] = cloneInstallProgress(status)
}

func (s *Service) clearInstallProgress(clusterID uint, pluginName string) {
	key := fmt.Sprintf("%d:%s", clusterID, pluginName)

	s.installProgressMu.Lock()
	defer s.installProgressMu.Unlock()

	delete(s.installProgress, key)
}

type AgentCommandSender interface {
	SendCommand(ctx context.Context, agentID string, commandType string, params map[string]string) (bool, string, error)
}

func (s *Service) SetAgentCommandSender(sender AgentCommandSender) {
	s.agentCommandSender = sender
}

func (s *Service) SetClusterNodeGetter(getter ClusterNodeGetter) {
	s.clusterNodeGetter = getter
}

func (s *Service) SetHostInfoGetter(getter HostInfoGetter) {
	s.hostInfoGetter = getter
}

func (s *Service) StartInstallPluginAsync(ctx context.Context, clusterID uint, req *InstallPluginRequest) (*PluginInstallStatus, error) {
	if err := s.guardK8sPluginWrite(ctx, clusterID); err != nil {
		return nil, err
	}
	if req == nil {
		return nil, fmt.Errorf("install request is required")
	}

	if s.clusterGetter != nil {
		clusterVersion, err := s.clusterGetter.GetClusterVersion(ctx, clusterID)
		if err != nil {
			return nil, err
		}
		if clusterVersion == "" {
			return nil, ErrClusterVersionEmpty
		}
		if req.Version != clusterVersion {
			return nil, fmt.Errorf("%w: plugin version %s, cluster version %s", ErrVersionMismatch, req.Version, clusterVersion)
		}
	}

	if _, err := s.existingRecordForInstall(ctx, clusterID, req.PluginName); err != nil {
		return nil, err
	}

	if existing := s.GetInstallProgress(clusterID, req.PluginName); existing != nil {
		switch existing.Status {
		case "pending", "downloading", "installing":
			return existing, nil
		}
	}

	startedAt := time.Now()
	taskID := fmt.Sprintf("install-%d-%s-%d", clusterID, req.PluginName, startedAt.UnixNano())
	progress := &PluginInstallStatus{
		TaskID:     taskID,
		ClusterID:  clusterID,
		PluginName: req.PluginName,
		Version:    req.Version,
		Status:     "pending",
		Progress:   0,
		Message:    locale.Pick(ctx, "安装任务已受理", "Install task accepted"),
		StartedAt:  &startedAt,
	}
	s.setInstallProgress(clusterID, req.PluginName, progress)

	reqCopy := *req
	if req.ProfileKeys != nil {
		reqCopy.ProfileKeys = append([]string(nil), req.ProfileKeys...)
	}

	go func(clusterID uint, req *InstallPluginRequest, taskID string, startedAt time.Time) {

		workerCtx := context.WithoutCancel(ctx)
		workerCtx = logger.WithFields(workerCtx, zap.Uint("cluster_id", clusterID), zap.String("plugin", req.PluginName), zap.String("version", req.Version), zap.String("task_id", taskID))
		_, installErr := s.InstallPluginToCluster(workerCtx, clusterID, req)
		if installErr != nil {

			if cur := s.GetInstallProgress(clusterID, req.PluginName); cur == nil || (cur.Status != "failed" && cur.Status != "completed") {
				s.setInstallProgress(clusterID, req.PluginName, &PluginInstallStatus{
					TaskID:     taskID,
					ClusterID:  clusterID,
					PluginName: req.PluginName,
					Version:    req.Version,
					Status:     "failed",
					Progress:   0,
					Message:    locale.Pick(ctx, "安装失败", "Install failed"),
					Error:      installErr.Error(),
					StartedAt:  &startedAt,
				})
			}
			logger.Error(workerCtx, "plugin async install failed",
				zap.Int64("elapsed_ms", time.Since(startedAt).Milliseconds()),
				zap.Error(installErr),
			)
			return
		}
		logger.Info(workerCtx, "plugin async install completed",
			zap.Int64("elapsed_ms", time.Since(startedAt).Milliseconds()),
		)
	}(clusterID, &reqCopy, taskID, startedAt)

	return progress, nil
}

func (s *Service) InstallPluginToCluster(ctx context.Context, clusterID uint, req *InstallPluginRequest) (*InstalledPlugin, error) {

	if s.clusterGetter != nil {
		clusterVersion, err := s.clusterGetter.GetClusterVersion(ctx, clusterID)
		if err != nil {
			return nil, err
		}
		if clusterVersion == "" {
			return nil, ErrClusterVersionEmpty
		}
		if req.Version != clusterVersion {
			return nil, fmt.Errorf("%w: plugin version %s, cluster version %s", ErrVersionMismatch, req.Version, clusterVersion)
		}
	}

	existingRecord, err := s.existingRecordForInstall(ctx, clusterID, req.PluginName)
	if err != nil {
		return nil, err
	}

	pluginInfo, err := s.GetPluginInfo(ctx, req.PluginName, req.Version)
	if err != nil {
		return nil, err
	}

	progress := &PluginInstallStatus{
		PluginName: req.PluginName,
		ClusterID:  clusterID,
		Version:    req.Version,
		Status:     "downloading",
		Progress:   0,
		Message:    locale.Pick(ctx, "检查本地插件文件", "Checking local plugin files"),
	}
	if existing := s.GetInstallProgress(clusterID, req.PluginName); existing != nil {
		progress.TaskID = existing.TaskID
		progress.StartedAt = existing.StartedAt
	}
	s.setInstallProgress(clusterID, req.PluginName, progress)

	effectiveDeps, err := s.GetPluginDependenciesForVersionAndProfiles(ctx, req.PluginName, req.Version, req.ProfileKeys)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve plugin dependencies: %w", err)
	}
	pluginInfo.Dependencies = effectiveDeps

	connectorReady := s.isPluginConnectorDownloaded(pluginInfo, req.Version)
	dependenciesReady := s.arePluginDependenciesDownloaded(pluginInfo)
	if !connectorReady || !dependenciesReady {
		progress.Message = locale.Pick(ctx, "下载插件", "Downloading plugin")
		s.setInstallProgress(clusterID, req.PluginName, progress)

		mirror := req.Mirror
		if mirror == "" {
			mirror = MirrorSourceApache
		}

		progressCallback := func(p *DownloadProgress) {
			progress.Progress = p.Progress / 2
			progress.Message = p.CurrentStep
			s.setInstallProgress(clusterID, req.PluginName, progress)
		}
		if !connectorReady {
			if err := s.downloader.DownloadConnector(ctx, pluginInfo, mirror, progressCallback); err != nil {
				progress.Status = "failed"
				progress.Error = locale.Pick(ctx,
					fmt.Sprintf("下载连接器失败，请检查镜像源、版本号和服务网络连通性后重试: %v", err),
					fmt.Sprintf("failed to download the connector; check the mirror source, version and service network connectivity, then retry: %v", err),
				)
				s.setInstallProgress(clusterID, req.PluginName, progress)
				return nil, fmt.Errorf("failed to download plugin connector: %w", err)
			}
		}
		if !dependenciesReady {
			depFailures, err := s.downloader.DownloadDependencies(ctx, pluginInfo, mirror, progressCallback)
			if err != nil {
				progress.Status = "failed"
				progress.Error = locale.Pick(ctx,
					fmt.Sprintf("下载插件依赖失败，请检查镜像源、依赖配置和服务网络连通性后重试: %v", err),
					fmt.Sprintf("failed to download plugin dependencies; check the mirror source, dependency configuration and service network connectivity, then retry: %v", err),
				)
				s.setInstallProgress(clusterID, req.PluginName, progress)
				return nil, fmt.Errorf("failed to download plugin dependencies: %w", err)
			}
			if len(depFailures) > 0 {

				_ = s.downloader.writePluginMetadata(pluginInfo, normalizeProfileKeys(req.ProfileKeys), depFailures...)
				summary := formatDependencyFailureSummary(depFailures)
				progress.Status = "failed"
				progress.Error = summary
				s.setInstallProgress(clusterID, req.PluginName, progress)
				return nil, fmt.Errorf("failed to download plugin dependencies: %s", summary)
			}
		}
	}

	progress.Progress = 50
	progress.Status = "installing"
	progress.Message = locale.Pick(ctx, "插件已下载，准备安装", "Plugin downloaded, preparing installation")
	s.setInstallProgress(clusterID, req.PluginName, progress)

	logger.Info(ctx, "plugin install started",
		zap.Uint("cluster_id", clusterID),
		zap.String("plugin", req.PluginName),
		zap.String("version", req.Version),
		zap.Bool("cluster_node_getter_configured", s.clusterNodeGetter != nil),
		zap.Bool("agent_command_sender_configured", s.agentCommandSender != nil),
		zap.Bool("host_info_getter_configured", s.hostInfoGetter != nil),
	)

	artifactID := pluginInfo.ArtifactID
	if artifactID == "" {
		artifactID = getArtifactID(req.PluginName)
	}
	logger.Debug(ctx, "plugin install artifact resolved", zap.Uint("cluster_id", clusterID), zap.String("plugin", req.PluginName), zap.String("artifact_id", artifactID))

	if s.clusterNodeGetter != nil && s.agentCommandSender != nil && s.hostInfoGetter != nil {
		nodes, err := s.clusterNodeGetter.GetClusterNodes(ctx, clusterID)
		if err != nil {
			progress.Status = "failed"
			progress.Error = locale.Pick(ctx, fmt.Sprintf("获取集群节点失败: %v", err), fmt.Sprintf("failed to get cluster nodes: %v", err))
			s.setInstallProgress(clusterID, req.PluginName, progress)
			return nil, fmt.Errorf("failed to get cluster nodes: %w", err)
		}

		logger.Info(ctx, "plugin install nodes resolved", zap.Uint("cluster_id", clusterID), zap.String("plugin", req.PluginName), zap.Int("node_count", len(nodes)))

		if len(nodes) == 0 {
			progress.Status = "failed"
			progress.Error = locale.Pick(ctx, "集群中没有可安装插件的节点，请先完成节点安装或加入可用节点", "No installable nodes found in the cluster; finish node installation or add an available node first")
			s.setInstallProgress(clusterID, req.PluginName, progress)
			return nil, fmt.Errorf("no nodes found in cluster")
		}

		results, installErr := s.installPluginOnNodes(ctx, clusterID, req, artifactID, effectiveDeps, nodes, progress)
		progress.NodeResults = results
		if installErr != nil {
			return nil, s.finishFailedInstall(ctx, clusterID, req, pluginInfo, artifactID, existingRecord, results, installErr, progress)
		}
	}

	now := time.Now()
	installed := &InstalledPlugin{
		ClusterID:   clusterID,
		PluginName:  req.PluginName,
		ArtifactID:  artifactID,
		Category:    pluginInfo.Category,
		Version:     req.Version,
		Status:      PluginStatusInstalled,
		InstallPath: fmt.Sprintf("connectors/%s-%s.jar", artifactID, req.Version),
		InstalledAt: now,
		UpdatedAt:   now,
	}
	var saveErr error
	if existingRecord != nil {
		installed.ID = existingRecord.ID
		installed.InstalledBy = existingRecord.InstalledBy
		saveErr = s.repo.Update(ctx, installed)
	} else {
		saveErr = s.repo.Create(ctx, installed)
	}
	if saveErr != nil {
		progress.Status = "failed"
		progress.Error = locale.Pick(ctx, "保存插件安装记录失败，请重试；若持续失败请联系管理员", "failed to save the plugin installation record; retry or contact an administrator if the problem persists")
		s.setInstallProgress(clusterID, req.PluginName, progress)
		logger.Error(ctx, "plugin install record persistence failed", zap.Uint("cluster_id", clusterID), zap.String("plugin", req.PluginName), zap.Error(saveErr))
		return nil, saveErr
	}
	if err := s.recordAttachedConnectorPlugins(ctx, clusterID, req.Version, artifactID, effectiveDeps); err != nil {
		progress.Status = "failed"
		progress.Error = locale.Pick(ctx, "记录随插件安装的连接器失败，请重试；若持续失败请联系管理员", "failed to record connectors installed with the plugin; retry or contact an administrator if the problem persists")
		s.setInstallProgress(clusterID, req.PluginName, progress)
		logger.Error(ctx, "attached connector plugin persistence failed", zap.Uint("cluster_id", clusterID), zap.String("plugin", req.PluginName), zap.Error(err))
		return nil, err
	}

	progress.Status = "completed"
	progress.Progress = 100
	progress.Message = locale.Pick(ctx, "插件安装成功", "Plugin installed successfully")
	s.setInstallProgress(clusterID, req.PluginName, progress)

	go func() {
		time.Sleep(30 * time.Second)
		s.clearInstallProgress(clusterID, req.PluginName)
	}()

	return installed, nil
}

func (s *Service) recordAttachedConnectorPlugins(ctx context.Context, clusterID uint, version, primaryArtifactID string, deps []PluginDependency) error {
	now := time.Now()
	for _, dep := range deps {
		if strings.TrimSpace(dep.TargetDir) != "connectors" {
			continue
		}
		artifactID := strings.TrimSpace(dep.ArtifactID)
		if artifactID == "" || artifactID == strings.TrimSpace(primaryArtifactID) {
			continue
		}
		pluginName := strings.TrimPrefix(artifactID, "connector-")
		if strings.TrimSpace(pluginName) == "" {
			continue
		}
		exists, err := s.repo.ExistsByClusterAndName(ctx, clusterID, pluginName)
		if err != nil {
			return err
		}
		if exists {
			continue
		}
		depVersion := strings.TrimSpace(dep.Version)
		if depVersion == "" {
			depVersion = version
		}
		if err := s.repo.Create(ctx, &InstalledPlugin{
			ClusterID:   clusterID,
			PluginName:  pluginName,
			ArtifactID:  artifactID,
			Category:    PluginCategoryConnector,
			Version:     depVersion,
			Status:      PluginStatusInstalled,
			InstallPath: fmt.Sprintf("connectors/%s-%s.jar", artifactID, depVersion),
			InstalledAt: now,
			UpdatedAt:   now,
		}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) UninstallPluginFromCluster(ctx context.Context, clusterID uint, pluginName string) error {
	if err := s.guardK8sPluginWrite(ctx, clusterID); err != nil {
		return err
	}

	plugin, err := s.repo.GetByClusterAndName(ctx, clusterID, pluginName)
	if err != nil {
		return err
	}

	progress := &PluginInstallStatus{
		PluginName: pluginName,
		Status:     "uninstalling",
		Progress:   0,
		Message:    locale.Pick(ctx, "正在卸载插件", "Uninstalling plugin"),
	}
	s.setInstallProgress(clusterID, pluginName, progress)

	if err := s.repo.Delete(ctx, plugin.ID); err != nil {
		progress.Status = "failed"
		progress.Error = err.Error()
		s.setInstallProgress(clusterID, pluginName, progress)
		return err
	}

	progress.Status = "completed"
	progress.Progress = 100
	progress.Message = locale.Pick(ctx, "插件卸载成功", "Plugin uninstalled successfully")
	s.setInstallProgress(clusterID, pluginName, progress)

	go func() {
		time.Sleep(30 * time.Second)
		s.clearInstallProgress(clusterID, pluginName)
	}()

	return nil
}

func (s *Service) transferPluginToAgent(ctx context.Context, agentID, artifactID, pluginName, version, installDir string, deps []PluginDependency, profileKeys []string) error {
	if s.agentCommandSender == nil {
		return fmt.Errorf("agent command sender not configured")
	}

	connectorFileName := fmt.Sprintf("%s-%s.jar", artifactID, version)

	fileData, err := s.downloader.ReadPluginFileByArtifactID(artifactID, version)
	if err != nil {
		return fmt.Errorf("failed to read plugin file: %w", err)
	}

	if err := s.transferFileToAgent(ctx, agentID, pluginName, version, "connector", "connectors", connectorFileName, fileData, installDir); err != nil {
		return fmt.Errorf("failed to transfer connector: %w", err)
	}

	selectedProfiles := normalizeProfileKeys(profileKeys)

	if len(deps) > 0 {
		logger.Debug(ctx, "plugin dependency transfer started", zap.String("plugin", pluginName), zap.Int("dependency_count", len(deps)))

		for _, dep := range deps {

			if !s.downloader.IsDependencyDownloaded(dep.ArtifactID, dep.Version, version, dep.TargetDir) {
				if err := s.DownloadPluginSync(ctx, pluginName, version, "", selectedProfiles); err != nil {
					return fmt.Errorf("failed to download missing dependency for %s: %w", pluginName, err)
				}
			}
			if !s.downloader.IsDependencyDownloaded(dep.ArtifactID, dep.Version, version, dep.TargetDir) {
				return fmt.Errorf("dependency %s-%s is not cached", dep.ArtifactID, dep.Version)
			}

			depPath := s.downloader.GetDependencyPath(dep.ArtifactID, dep.Version, version, dep.TargetDir)
			depData, err := s.readFile(depPath)
			if err != nil {
				return fmt.Errorf("failed to read dependency %s: %w", dep.ArtifactID, err)
			}

			depFileName := fmt.Sprintf("%s-%s.jar", dep.ArtifactID, dep.Version)
			if err := s.transferFileToAgent(ctx, agentID, pluginName, version, "dependency", dep.TargetDir, depFileName, depData, installDir); err != nil {
				return fmt.Errorf("failed to transfer dependency %s: %w", dep.ArtifactID, err)
			}

			logger.Debug(ctx, "plugin dependency transferred", zap.String("plugin", pluginName), zap.String("file_name", depFileName))
		}
	}

	installParams := map[string]string{
		"plugin_name":  pluginName,
		"artifact_id":  artifactID,
		"version":      version,
		"install_path": installDir,
	}

	success, message, err := s.agentCommandSender.SendCommand(ctx, agentID, "install_plugin", installParams)
	if err != nil {
		return fmt.Errorf("failed to send install command: %w", err)
	}
	if !success {
		return fmt.Errorf("plugin installation failed: %s", message)
	}

	return nil
}

func (s *Service) transferFileToAgent(ctx context.Context, agentID, pluginName, version, fileType, targetDir, fileName string, fileData []byte, installDir string) error {

	const chunkSize = 1024 * 1024
	totalSize := int64(len(fileData))
	var offset int64 = 0

	for offset < totalSize {
		end := offset + chunkSize
		if end > totalSize {
			end = totalSize
		}

		chunk := fileData[offset:end]
		isLast := end >= totalSize

		chunkBase64 := encodeBase64(chunk)

		params := map[string]string{
			"plugin_name":  pluginName,
			"version":      version,
			"file_type":    fileType,
			"target_dir":   targetDir,
			"file_name":    fileName,
			"chunk":        chunkBase64,
			"offset":       fmt.Sprintf("%d", offset),
			"total_size":   fmt.Sprintf("%d", totalSize),
			"is_last":      fmt.Sprintf("%t", isLast),
			"install_path": installDir,
		}

		if delayMS := os.Getenv("STX_PLUGIN_TRANSFER_CHUNK_DELAY_MS"); delayMS != "" {
			if ms, convErr := strconv.Atoi(delayMS); convErr == nil && ms > 0 {
				time.Sleep(time.Duration(ms) * time.Millisecond)
			}
		}
		success, message, err := s.agentCommandSender.SendCommand(ctx, agentID, "transfer_plugin", params)
		if err != nil {
			return fmt.Errorf("failed to transfer chunk at offset %d: %w", offset, err)
		}
		if !success {
			return fmt.Errorf("transfer chunk failed: %s", message)
		}

		offset = end
	}

	return nil
}

func (s *Service) arePluginDependenciesDownloaded(plugin *Plugin) bool {
	if plugin == nil {
		return false
	}
	return s.countDownloadedDependencies(plugin) == len(plugin.Dependencies)
}

func (s *Service) countDownloadedDependencies(plugin *Plugin) int {
	if plugin == nil {
		return 0
	}
	completed := 0
	for _, dep := range plugin.Dependencies {
		if s.downloader.IsDependencyDownloaded(dep.ArtifactID, dep.Version, plugin.Version, dep.TargetDir) {
			completed++
		}
	}
	return completed
}

func formatDependencyFailureSummary(failures []PluginDependencyFailure) string {
	parts := make([]string, 0, len(failures))
	for _, failure := range failures {
		label := failure.ArtifactID
		if strings.TrimSpace(failure.Version) != "" {
			label = fmt.Sprintf("%s-%s", label, failure.Version)
		}
		if strings.TrimSpace(failure.Error) != "" {
			parts = append(parts, fmt.Sprintf("%s (%s)", label, failure.Error))
		} else {
			parts = append(parts, label)
		}
	}
	return strings.Join(parts, "; ")
}

func (s *Service) readFile(path string) ([]byte, error) {
	return os.ReadFile(path)
}

func encodeBase64(data []byte) string {
	return base64.StdEncoding.EncodeToString(data)
}

func (s *Service) GetPluginDependencies(ctx context.Context, pluginName string) ([]PluginDependency, error) {
	return s.GetPluginDependenciesForVersion(ctx, pluginName, seatunnel.DefaultVersion())
}

func (s *Service) GetPluginDependenciesForVersion(ctx context.Context, pluginName, version string) ([]PluginDependency, error) {
	return s.GetPluginDependenciesForVersionAndProfiles(ctx, pluginName, version, nil)
}

func (s *Service) GetPluginDependenciesForVersionAndProfiles(ctx context.Context, pluginName, version string, profileKeys []string) ([]PluginDependency, error) {
	if strings.TrimSpace(version) == "" {
		version = seatunnel.DefaultVersion()
	}
	return s.GetEffectiveDependencies(ctx, pluginName, version, normalizeProfileKeys(profileKeys))
}

func (s *Service) ResolvePluginProfiles(ctx context.Context, pluginName, targetVersion string, candidateProfiles ...[]string) []string {
	if strings.TrimSpace(targetVersion) == "" {
		targetVersion = seatunnel.DefaultVersion()
	}

	merged := make(map[string]struct{})
	for _, candidates := range candidateProfiles {
		for _, key := range candidates {
			trimmed := canonicalProfileKey(key)
			if trimmed != "" {
				merged[trimmed] = struct{}{}
			}
		}
	}

	if s.downloader != nil {
		if meta, err := s.downloader.readPluginMetadata(pluginName, targetVersion); err == nil && meta != nil {
			for _, key := range meta.SelectedProfileKeys {
				trimmed := canonicalProfileKey(key)
				if trimmed != "" {
					merged[trimmed] = struct{}{}
				}
			}
		}
	}

	if len(merged) == 0 {
		inferred := s.inferProfileKeysFromCache(ctx, pluginName, targetVersion)
		for _, key := range inferred {
			trimmed := canonicalProfileKey(key)
			if trimmed != "" {
				merged[trimmed] = struct{}{}
			}
		}
	}

	if len(merged) == 0 && s.downloader != nil {
		if localPlugins, err := s.downloader.ListLocalPlugins(); err == nil {
			for _, lp := range localPlugins {
				if lp.Name == pluginName && len(lp.SelectedProfileKeys) > 0 {
					for _, key := range lp.SelectedProfileKeys {
						trimmed := canonicalProfileKey(key)
						if trimmed != "" {
							merged[trimmed] = struct{}{}
						}
					}
					if len(merged) > 0 {
						break
					}
				}
			}
		}
	}

	var result []string
	if s.repo != nil {
		profiles, err := s.repo.ListDependencyProfilesByPlugin(ctx, pluginName)
		if err == nil && len(profiles) > 0 {
			validProfiles := make(map[string]struct{})
			var defaultProfile string
			for _, p := range profiles {
				key := canonicalProfileKey(p.ProfileKey)
				if profileAppliesToVersion(p, targetVersion) {
					validProfiles[key] = struct{}{}
					if p.IsDefault && defaultProfile == "" {
						defaultProfile = key
					}
				}
			}
			for key := range merged {
				if _, ok := validProfiles[key]; ok {
					result = append(result, key)
				}
			}

			if len(result) == 0 && defaultProfile != "" {
				result = append(result, defaultProfile)
			}
		}
	}

	if len(result) == 0 && len(merged) > 0 {
		for key := range merged {
			result = append(result, key)
		}
	}

	sort.Strings(result)
	return normalizeProfileKeys(result)
}

func (s *Service) IsDependencyDownloaded(artifactID, depVersion, pluginVersion, targetDir string) bool {
	if s.downloader == nil {
		return false
	}
	return s.downloader.IsDependencyDownloaded(artifactID, depVersion, pluginVersion, targetDir)
}

func (s *Service) TransferPluginToAgent(ctx context.Context, agentID, pluginName, version, installDir string, profileKeys []string) error {

	artifactID := s.GetPluginArtifactID(pluginName)
	deps, err := s.GetPluginDependenciesForVersionAndProfiles(ctx, pluginName, version, profileKeys)
	if err != nil {
		return fmt.Errorf("failed to resolve plugin dependencies for %s@%s: %w", pluginName, version, err)
	}

	return s.transferPluginToAgent(ctx, agentID, artifactID, pluginName, version, installDir, deps, profileKeys)
}

func (s *Service) GetPluginArtifactID(pluginName string) string {
	return getArtifactID(pluginName)
}

func (s *Service) DownloadPluginSync(ctx context.Context, pluginName, version, mirror string, profileKeys []string) error {

	plugin, err := s.GetPluginInfo(ctx, pluginName, version)
	if err != nil {

		plugin = &Plugin{
			Name:       pluginName,
			ArtifactID: getArtifactID(pluginName),
			Version:    version,
			GroupID:    "org.apache.seatunnel",
		}
	}

	selectedProfiles := normalizeProfileKeys(profileKeys)

	deps, err := s.GetPluginDependenciesForVersionAndProfiles(ctx, pluginName, version, selectedProfiles)
	if err != nil {
		return fmt.Errorf("failed to resolve plugin dependencies for %s@%s: %w", pluginName, version, err)
	}
	plugin.Dependencies = deps
	logger.Debug(ctx, "plugin sync download dependencies loaded", zap.String("plugin", pluginName), zap.Int("dependency_count", len(deps)), zap.Strings("profiles", selectedProfiles))

	downloadMirror := MirrorSourceApache
	switch MirrorSource(strings.TrimSpace(mirror)) {
	case MirrorSourceAliyun:
		downloadMirror = MirrorSourceAliyun
	case MirrorSourceHuaweiCloud:
		downloadMirror = MirrorSourceHuaweiCloud
	case MirrorSourceApache:
		downloadMirror = MirrorSourceApache
	}

	connectorReady := s.isPluginConnectorDownloaded(plugin, version)
	dependenciesReady := s.arePluginDependenciesDownloaded(plugin)

	err = s.downloader.DownloadPlugin(ctx, plugin, downloadMirror, selectedProfiles, connectorReady, dependenciesReady, nil)
	if err == nil {
		s.InvalidateLocalPluginsCache()
	}
	return err
}

func (s *Service) GetPluginPreparationFingerprint(ctx context.Context, pluginName, version string, profileKeys []string) (string, error) {
	deps, err := s.GetPluginDependenciesForVersionAndProfiles(ctx, pluginName, version, profileKeys)
	if err != nil {
		return "", err
	}
	return buildPluginPreparationFingerprint(deps)
}

func buildPluginPreparationFingerprint(deps []PluginDependency) (string, error) {
	type dependencyFingerprintEntry struct {
		GroupID          string                 `json:"group_id"`
		ArtifactID       string                 `json:"artifact_id"`
		Version          string                 `json:"version"`
		TargetDir        string                 `json:"target_dir"`
		SourceType       PluginDependencySource `json:"source_type,omitempty"`
		OriginalFileName string                 `json:"original_file_name,omitempty"`
		StoredPath       string                 `json:"stored_path,omitempty"`
	}

	entries := make([]dependencyFingerprintEntry, 0, len(deps))
	for _, dep := range deps {
		entries = append(entries, dependencyFingerprintEntry{
			GroupID:          dep.GroupID,
			ArtifactID:       dep.ArtifactID,
			Version:          dep.Version,
			TargetDir:        dep.TargetDir,
			SourceType:       dep.SourceType,
			OriginalFileName: dep.OriginalFileName,
			StoredPath:       dep.StoredPath,
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		left := fmt.Sprintf("%s|%s|%s|%s|%s|%s|%s", entries[i].GroupID, entries[i].ArtifactID, entries[i].Version, entries[i].TargetDir, entries[i].SourceType, entries[i].OriginalFileName, entries[i].StoredPath)
		right := fmt.Sprintf("%s|%s|%s|%s|%s|%s|%s", entries[j].GroupID, entries[j].ArtifactID, entries[j].Version, entries[j].TargetDir, entries[j].SourceType, entries[j].OriginalFileName, entries[j].StoredPath)
		return left < right
	})

	payload, err := json.Marshal(entries)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:]), nil
}

func (s *Service) RecordInstalledPlugin(ctx context.Context, clusterID uint, pluginName, version string, profileKeys []string) error {

	category := PluginCategoryConnector
	artifactID := getArtifactID(pluginName)
	if info, err := s.GetPluginInfo(ctx, pluginName, version); err == nil && info != nil && info.Category != "" {
		category = info.Category
		if info.ArtifactID != "" {
			artifactID = info.ArtifactID
		}
	}

	selectedProfiles := normalizeProfileKeys(profileKeys)
	if len(selectedProfiles) == 0 {
		selectedProfiles = s.ResolvePluginProfiles(ctx, pluginName, version)
	}

	existing, err := s.repo.GetByClusterAndName(ctx, clusterID, pluginName)
	if err == nil && existing != nil {

		updated := false
		if existing.Version != version {
			existing.Version = version
			updated = true
		}
		if existing.Category != category {
			existing.Category = category
			updated = true
		}
		if existing.ArtifactID != artifactID {
			existing.ArtifactID = artifactID
			updated = true
		}
		if len(selectedProfiles) > 0 {
			existing.SelectedProfileKeys = append([]string(nil), selectedProfiles...)
			updated = true
		}
		if updated {
			if err := s.repo.Update(ctx, existing); err != nil {
				return err
			}
		}
	} else {

		installed := &InstalledPlugin{
			ClusterID:           clusterID,
			PluginName:          pluginName,
			ArtifactID:          artifactID,
			Category:            category,
			Version:             version,
			Status:              PluginStatusInstalled,
			InstalledAt:         time.Now(),
			SelectedProfileKeys: append([]string(nil), selectedProfiles...),
		}

		if err := s.repo.Create(ctx, installed); err != nil {
			return err
		}
	}

	return s.ensureTargetVersionMetadata(ctx, pluginName, version, selectedProfiles)
}

func (s *Service) HasApplicableDependencyProfiles(ctx context.Context, pluginName, version string) bool {
	if s.repo == nil {
		return false
	}
	if strings.TrimSpace(version) == "" {
		version = seatunnel.DefaultVersion()
	}
	profiles, err := s.repo.ListDependencyProfilesByPlugin(ctx, pluginName)
	if err != nil || len(profiles) == 0 {
		return false
	}
	for _, profile := range profiles {
		if profileAppliesToVersion(profile, version) {
			return true
		}
	}
	return false
}

func (s *Service) ensureTargetVersionMetadata(ctx context.Context, pluginName, version string, profileKeys []string) error {
	if s.downloader == nil {
		return nil
	}
	if meta, err := s.downloader.readPluginMetadata(pluginName, version); err == nil && meta != nil && len(meta.SelectedProfileKeys) > 0 {
		return nil
	}
	profiles := normalizeProfileKeys(profileKeys)
	if len(profiles) == 0 {
		profiles = s.ResolvePluginProfiles(ctx, pluginName, version)
	}

	if len(profiles) == 0 {
		return nil
	}
	deps, err := s.GetPluginDependenciesForVersionAndProfiles(ctx, pluginName, version, profiles)
	if err != nil {
		return fmt.Errorf("failed to resolve dependencies while writing metadata for %s@%s: %w", pluginName, version, err)
	}
	plugin := &Plugin{
		Name:         pluginName,
		ArtifactID:   getArtifactID(pluginName),
		Version:      version,
		GroupID:      "org.apache.seatunnel",
		Dependencies: deps,
	}
	if err := s.downloader.writePluginMetadata(plugin, profiles); err != nil {
		return fmt.Errorf("failed to write plugin metadata for %s@%s: %w", pluginName, version, err)
	}
	return nil
}
