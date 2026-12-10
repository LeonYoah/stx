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

package config

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/LeonYoah/stx/internal/apps/audit"
	"github.com/LeonYoah/stx/internal/db"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/locale"
	"go.uber.org/zap"
	"gopkg.in/yaml.v3"
)

var (
	ErrTemplateNotFound      = errors.New("configuration template not found")
	ErrCannotPromoteTemplate = errors.New("cannot promote template config")
	ErrCannotSyncTemplate    = errors.New("cannot sync template config from itself")
)

type HostProvider interface {
	GetHostByID(ctx context.Context, id uint) (*HostInfo, error)
}

type NodeInfoProvider interface {
	GetNodeInstallDir(ctx context.Context, clusterID uint, hostID uint) (string, error)
	GetNodeInstallDirs(ctx context.Context, clusterID uint, hostID uint) ([]string, error)
	GetNodePorts(ctx context.Context, clusterID uint, hostID uint) ([]NodePortInfo, error)
	GetDeploymentMode(ctx context.Context, clusterID uint) (string, error)
}

type NodePortInfo struct {
	Role          string
	HazelcastPort int
	WorkerPort    int
}

type HostInfo struct {
	ID        uint
	Name      string
	IPAddress string
}

type AgentClient interface {
	PullConfig(ctx context.Context, hostID uint, installDir string, configType ConfigType) (string, error)
	PushConfig(ctx context.Context, hostID uint, installDir string, configType ConfigType, content string) error
}

type PortMetadataUpdater interface {
	UpdateSeatunnelAPIPortByHost(ctx context.Context, clusterID uint, hostID uint, port int) error
	UpdateHazelcastPortByHost(ctx context.Context, clusterID uint, hostID uint, configType ConfigType, port int) error
	UpdateClusterJobLogMode(ctx context.Context, clusterID uint, mode string) error
}

type Service struct {
	repo               *Repository
	hostProvider       HostProvider
	nodeInfoProvider   NodeInfoProvider
	agentClient        AgentClient
	portUpdater        PortMetadataUpdater
	k8sConfigMapSource K8sConfigMapSource
}

func NewService(repo *Repository, hostProvider HostProvider, nodeInfoProvider NodeInfoProvider, agentClient AgentClient) *Service {
	return &Service{
		repo:             repo,
		hostProvider:     hostProvider,
		nodeInfoProvider: nodeInfoProvider,
		agentClient:      agentClient,
	}
}

func (s *Service) SetPortMetadataUpdater(updater PortMetadataUpdater) {
	s.portUpdater = updater
}

func (s *Service) Get(ctx context.Context, id uint) (*ConfigInfo, error) {
	config, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	return s.toConfigInfo(ctx, config)
}

func (s *Service) NormalizeContent(_ context.Context, req *NormalizeConfigRequest) (string, error) {
	return normalizeConfigContent(req.ConfigType, req.Content)
}

type K8sConfigMapSource interface {
	IsKubernetesCluster(ctx context.Context, clusterID uint) bool
	ReadK8sConfigMapByID(ctx context.Context, clusterID uint) (map[string]string, error)
	WriteK8sConfigMapFileByID(ctx context.Context, clusterID uint, fileName, content string) error
}

func (s *Service) SetK8sConfigMapSource(src K8sConfigMapSource) {
	s.k8sConfigMapSource = src
}

func (s *Service) GetByCluster(ctx context.Context, clusterID uint) ([]*ConfigInfo, error) {
	if s.k8sConfigMapSource != nil && s.k8sConfigMapSource.IsKubernetesCluster(ctx, clusterID) {
		files, err := s.k8sConfigMapSource.ReadK8sConfigMapByID(ctx, clusterID)
		if err != nil {
			return nil, err
		}
		out := make([]*ConfigInfo, 0, len(files))
		names := make([]string, 0, len(files))
		for name := range files {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			out = append(out, &ConfigInfo{
				ClusterID:     clusterID,
				ConfigType:    ConfigType(name),
				FilePath:      name,
				Content:       files[name],
				IsTemplate:    true,
				Version:       1,
				MatchTemplate: true,
				SyncStatus:    ConfigSyncStatusSynced,
			})
		}
		return out, nil
	}
	configs, err := s.repo.ListByCluster(ctx, clusterID)
	if err != nil {
		return nil, err
	}

	templates := make(map[ConfigType]*Config)
	for _, c := range configs {
		if c.IsTemplate() {
			templates[c.ConfigType] = c
		}
	}

	hostCache := make(map[uint]*HostInfo)
	if s.hostProvider != nil {
		for _, c := range configs {
			if c.HostID == nil {
				continue
			}
			if _, seen := hostCache[*c.HostID]; seen {
				continue
			}
			if h, err := s.hostProvider.GetHostByID(ctx, *c.HostID); err == nil {
				hostCache[*c.HostID] = h
			} else {
				hostCache[*c.HostID] = nil
			}
		}
	}

	result := make([]*ConfigInfo, 0, len(configs))
	for _, c := range configs {
		info := s.toConfigInfoWithHostCache(c, hostCache)
		if !c.IsTemplate() {
			if tpl, ok := templates[c.ConfigType]; ok {
				info.MatchTemplate = c.Content == tpl.Content
			}
		}
		result = append(result, info)
	}
	return result, nil
}

func (s *Service) Create(ctx context.Context, req *CreateConfigRequest, userID uint) (*ConfigInfo, error) {
	config := &Config{
		ClusterID:  req.ClusterID,
		HostID:     req.HostID,
		ConfigType: req.ConfigType,
		FilePath:   GetConfigFilePath(req.ConfigType),
		Content:    db.ScriptText(req.Content),
		Version:    1,
		UpdatedBy:  userID,
	}

	err := s.repo.Transaction(ctx, func(tx *Repository) error {
		if err := tx.Create(ctx, config); err != nil {
			return err
		}
		version := &ConfigVersion{
			ConfigID:  config.ID,
			Version:   1,
			Content:   db.ScriptText(req.Content),
			Comment:   req.Comment,
			CreatedBy: userID,
		}
		return tx.CreateVersion(ctx, version)
	})
	if err != nil {
		return nil, err
	}

	return s.toConfigInfo(ctx, config)
}

func (s *Service) Update(ctx context.Context, id uint, req *UpdateConfigRequest, userID uint) (*ConfigInfo, error) {
	config, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}

	baseline := config.Content.String()
	if strings.TrimSpace(config.PendingContent.String()) != "" {
		baseline = config.PendingContent.String()
	}
	restoredContent, err := audit.RestoreMaskedYAML(baseline, req.Content)
	if err != nil {
		if errors.Is(err, audit.ErrMaskedSecretCannotBeRestored) {
			return nil, &ValidationError{
				ConfigType: config.ConfigType,
				Message: locale.Pick(ctx,
					"配置中的掩码密钥无法按已保存配置还原，请显式填写新密钥",
					"masked secrets in the configuration cannot be restored from the saved configuration; provide the new secret explicitly"),
			}
		}
		return nil, err
	}
	req.Content = restoredContent

	if err := validateConfigContent(config.ConfigType, req.Content); err != nil {
		return nil, err
	}

	if config.Content.String() == req.Content {
		if config.HasPendingPush() {
			clearPendingPush(config)
			if err := s.repo.Update(ctx, config); err != nil {
				return nil, err
			}
		}
		return s.toConfigInfo(ctx, config)
	}

	outcome, err := s.applyNodeConfigContent(ctx, config, req.Content, req.Comment, userID)
	if err != nil {
		return nil, err
	}

	info, err := s.toConfigInfo(ctx, config)
	if err != nil {
		return nil, err
	}
	info.PushError = outcome.PushError
	if config.ConfigType == ConfigTypeLog4j2 && outcome.Applied {
		s.syncDerivedRuntimeMetadata(ctx, config.ClusterID, config.HostID, config.ConfigType, config.Content.String())
	}

	return info, nil
}

func (s *Service) GetVersions(ctx context.Context, configID uint) ([]*ConfigVersionInfo, error) {
	versions, err := s.repo.ListVersions(ctx, configID)
	if err != nil {
		return nil, err
	}

	result := make([]*ConfigVersionInfo, len(versions))
	for i, v := range versions {
		result[i] = &ConfigVersionInfo{
			ID:        v.ID,
			ConfigID:  v.ConfigID,
			Version:   v.Version,
			Content:   v.Content.String(),
			Comment:   v.Comment,
			CreatedBy: v.CreatedBy,
			CreatedAt: v.CreatedAt,
		}
	}
	return result, nil
}

func (s *Service) Rollback(ctx context.Context, id uint, req *RollbackConfigRequest, userID uint) (*ConfigInfo, error) {
	config, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}

	targetVersion, err := s.repo.GetVersion(ctx, id, req.Version)
	if err != nil {
		return nil, err
	}

	if err := validateConfigContent(config.ConfigType, targetVersion.Content.String()); err != nil {
		return nil, err
	}

	comment := req.Comment
	if comment == "" {
		comment = fmt.Sprintf("Rollback to version %d", req.Version)
	}

	logger.Info(ctx, "config rollback started",
		zap.Uint("config_id", id),
		zap.Uint("cluster_id", config.ClusterID),
		zap.String("config_type", string(config.ConfigType)),
		zap.Int("from_version", config.Version),
		zap.Int("target_version", req.Version),
		zap.Uint("user_id", userID),
	)

	outcome, err := s.applyNodeConfigContent(ctx, config, targetVersion.Content.String(), comment, userID)
	if err != nil {
		return nil, err
	}

	info, err := s.toConfigInfo(ctx, config)
	if err != nil {
		return nil, err
	}
	info.PushError = outcome.PushError
	return info, nil
}

func (s *Service) Promote(ctx context.Context, id uint, req *PromoteConfigRequest, userID uint) (*SyncAllResult, error) {
	config, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}

	if config.IsTemplate() {
		return nil, ErrCannotPromoteTemplate
	}

	if err := validateConfigContent(config.ConfigType, config.Content.String()); err != nil {
		return nil, err
	}

	err = s.repo.Transaction(ctx, func(tx *Repository) error {
		template, err := tx.GetTemplate(ctx, config.ClusterID, config.ConfigType)
		if errors.Is(err, ErrConfigNotFound) {
			template = &Config{
				ClusterID:  config.ClusterID,
				HostID:     nil,
				ConfigType: config.ConfigType,
				FilePath:   config.FilePath,
				Content:    config.Content,
				Version:    1,
				UpdatedBy:  userID,
			}
			if err := tx.Create(ctx, template); err != nil {
				return err
			}
		} else if err != nil {
			return err
		} else {
			template.Content = config.Content
			template.Version = template.Version + 1
			template.UpdatedBy = userID
			template.UpdatedAt = time.Now()
			if err := tx.Update(ctx, template); err != nil {
				return err
			}
		}

		templateVersion := &ConfigVersion{
			ConfigID:  template.ID,
			Version:   template.Version,
			Content:   config.Content,
			Comment:   req.Comment,
			CreatedBy: userID,
		}
		return tx.CreateVersion(ctx, templateVersion)
	})
	if err != nil {
		return nil, err
	}

	logger.Info(ctx, "config promoted to cluster template",
		zap.Uint("config_id", id),
		zap.Uint("cluster_id", config.ClusterID),
		zap.String("config_type", string(config.ConfigType)),
		zap.Uint("user_id", userID),
	)

	nodeConfigs, err := s.repo.ListNodeConfigs(ctx, config.ClusterID, config.ConfigType)
	if err != nil {
		return nil, err
	}
	return s.syncNodesToContent(ctx, nodeConfigs, config.Content.String(), "Synced from cluster template", userID)
}

func (s *Service) SyncFromTemplate(ctx context.Context, id uint, req *SyncConfigRequest, userID uint) (*ConfigInfo, error) {
	config, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}

	if config.IsTemplate() {
		return nil, ErrCannotSyncTemplate
	}

	template, err := s.repo.GetTemplate(ctx, config.ClusterID, config.ConfigType)
	if err != nil {
		return nil, ErrTemplateNotFound
	}

	if err := validateConfigContent(config.ConfigType, template.Content.String()); err != nil {
		return nil, err
	}

	comment := req.Comment
	if comment == "" {
		comment = "Synced from cluster template"
	}

	result, err := s.syncNodesToContent(ctx, []*Config{config}, template.Content.String(), comment, userID)
	if err != nil {
		return nil, err
	}
	info, err := s.toConfigInfo(ctx, config)
	if err != nil {
		return nil, err
	}
	if result.PendingCount > 0 && len(result.PushErrors) > 0 {
		info.PushError = result.PushErrors[0].Message
	}
	return info, nil
}

func (s *Service) InitClusterConfigs(ctx context.Context, clusterID uint, hostID uint, installDir string, userID uint) error {
	startedAt := time.Now()
	_, err := s.importConfigsFromNode(ctx, clusterID, hostID, installDir, userID, templateOverwrite)
	if err != nil {
		logger.Warn(ctx, "init cluster configs from node failed",
			zap.Uint("cluster_id", clusterID),
			zap.Uint("host_id", hostID),
			zap.String("install_dir", installDir),
			zap.Int64("elapsed_ms", time.Since(startedAt).Milliseconds()),
			zap.Error(err),
		)
		return err
	}
	logger.Info(ctx, "init cluster configs from node completed",
		zap.Uint("cluster_id", clusterID),
		zap.Uint("host_id", hostID),
		zap.String("install_dir", installDir),
		zap.Int64("elapsed_ms", time.Since(startedAt).Milliseconds()),
	)
	return nil
}

func (s *Service) SyncTemplateToAllNodes(ctx context.Context, clusterID uint, configType ConfigType, userID uint) (*SyncAllResult, error) {
	template, err := s.repo.GetTemplate(ctx, clusterID, configType)
	if err != nil {
		return nil, ErrTemplateNotFound
	}

	if err := validateConfigContent(configType, template.Content.String()); err != nil {
		return nil, err
	}

	nodeConfigs, err := s.repo.ListNodeConfigs(ctx, clusterID, configType)
	if err != nil {
		return nil, err
	}

	return s.syncNodesToContent(ctx, nodeConfigs, template.Content.String(), "Synced from cluster template (batch)", userID)
}

func (s *Service) PushConfigToNode(ctx context.Context, id uint, installDir string) error {
	startedAt := time.Now()
	config, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return err
	}

	if config.HostID == nil {
		return errors.New("cannot push template config directly")
	}

	hadPending := config.HasPendingPush()
	content := config.Content.String()
	if hadPending {
		content = config.PendingContent.String()
	}
	if err := validateConfigContent(config.ConfigType, content); err != nil {
		return err
	}

	installDirs := []string{installDir}
	if s.nodeInfoProvider != nil {
		if dirs, dirErr := s.nodeInfoProvider.GetNodeInstallDirs(ctx, config.ClusterID, *config.HostID); dirErr == nil {
			norm := func(dir string) string {
				return strings.TrimRight(strings.TrimSpace(dir), "/")
			}
			installDirs = []string{}
			seen := map[string]struct{}{}
			for _, dir := range append([]string{installDir}, dirs...) {
				dir = norm(dir)
				if dir == "" {
					continue
				}
				if _, ok := seen[dir]; ok {
					continue
				}
				seen[dir] = struct{}{}
				installDirs = append(installDirs, dir)
			}
			if len(installDirs) == 0 {
				installDirs = []string{installDir}
			}
		}
	}
	for _, dir := range installDirs {
		if err := s.agentClient.PushConfig(ctx, *config.HostID, dir, config.ConfigType, content); err != nil {
			logger.Warn(ctx, "manual config push to node failed",
				zap.Uint("config_id", config.ID),
				zap.Uint("cluster_id", config.ClusterID),
				zap.Uint("host_id", *config.HostID),
				zap.String("config_type", string(config.ConfigType)),
				zap.String("install_dir", dir),
				zap.Int64("elapsed_ms", time.Since(startedAt).Milliseconds()),
				zap.Error(err),
			)
			if hadPending {
				config.SyncError = truncateSyncError(locale.Pick(ctx, "推送配置到节点失败", "failed to push config to node: ") + err.Error())
				_ = s.repo.Update(ctx, config)
			}
			return err
		}
	}
	if hadPending {
		comment := config.PendingComment
		if comment == "" {
			comment = locale.Pick(ctx, "重推待推送变更", "Re-pushed pending change")
		}
		if content == config.Content.String() {
			clearPendingPush(config)
			if err := s.repo.Update(ctx, config); err != nil {
				return err
			}
		} else if err := s.commitConfigVersion(ctx, config, content, comment, config.PendingBy); err != nil {
			return err
		}
		s.syncDerivedRuntimeMetadata(ctx, config.ClusterID, config.HostID, config.ConfigType, content)
	}
	logger.Info(ctx, "manual config push to node succeeded",
		zap.Uint("config_id", config.ID),
		zap.Uint("cluster_id", config.ClusterID),
		zap.Uint("host_id", *config.HostID),
		zap.String("config_type", string(config.ConfigType)),
		zap.Int("version", config.Version),
		zap.Bool("had_pending", hadPending),
		zap.Int("dir_count", len(installDirs)),
		zap.Int64("elapsed_ms", time.Since(startedAt).Milliseconds()),
	)
	return nil
}

func (s *Service) toConfigInfoWithHostCache(config *Config, hostCache map[uint]*HostInfo) *ConfigInfo {
	info := &ConfigInfo{
		ID:         config.ID,
		ClusterID:  config.ClusterID,
		HostID:     config.HostID,
		ConfigType: config.ConfigType,
		FilePath:   config.FilePath,
		Content:    config.Content.String(),
		Version:    config.Version,
		IsTemplate: config.IsTemplate(),
		UpdatedAt:  config.UpdatedAt,
		UpdatedBy:  config.UpdatedBy,
	}
	if !config.IsTemplate() {
		info.SyncStatus = ConfigSyncStatusSynced
		if config.HasPendingPush() {
			info.SyncStatus = ConfigSyncStatusPendingPush
			info.SyncError = config.SyncError
			info.PendingContent = config.PendingContent.String()
			info.PendingSince = config.PendingSince
		}
	}
	if config.HostID != nil && hostCache != nil {
		if h := hostCache[*config.HostID]; h != nil {
			info.HostName = h.Name
			info.HostIP = h.IPAddress
		}
	}
	return info
}

func (s *Service) toConfigInfo(ctx context.Context, config *Config) (*ConfigInfo, error) {
	var hostCache map[uint]*HostInfo
	if config.HostID != nil && s.hostProvider != nil {
		if h, err := s.hostProvider.GetHostByID(ctx, *config.HostID); err == nil && h != nil {
			hostCache = map[uint]*HostInfo{*config.HostID: h}
		}
	}
	return s.toConfigInfoWithHostCache(config, hostCache), nil
}

func (s *Service) syncDerivedRuntimeMetadata(ctx context.Context, clusterID uint, hostID *uint, configType ConfigType, content string) {
	if s.portUpdater == nil {
		return
	}
	switch configType {
	case ConfigTypeSeatunnel:
		if hostID == nil {
			return
		}
		port, ok, err := extractSeatunnelHTTPPort(content)
		if err != nil || !ok || port <= 0 {
			return
		}
		_ = s.portUpdater.UpdateSeatunnelAPIPortByHost(ctx, clusterID, *hostID, port)
	case ConfigTypeHazelcast, ConfigTypeHazelcastMaster, ConfigTypeHazelcastWorker:
		if hostID == nil {
			return
		}
		port, ok, err := extractHazelcastNetworkPort(content)
		if err != nil || !ok || port <= 0 {
			return
		}
		_ = s.portUpdater.UpdateHazelcastPortByHost(ctx, clusterID, *hostID, configType, port)
	case ConfigTypeLog4j2:
		mode, ok := extractJobLogMode(content)
		if !ok {
			return
		}
		_ = s.portUpdater.UpdateClusterJobLogMode(ctx, clusterID, mode)
	}
}

func extractSeatunnelHTTPPort(content string) (int, bool, error) {
	if strings.TrimSpace(content) == "" {
		return 0, false, nil
	}
	var root yaml.Node
	if err := yaml.Unmarshal([]byte(content), &root); err != nil {
		return 0, false, fmt.Errorf("invalid seatunnel yaml: %w", err)
	}
	if len(root.Content) == 0 {
		return 0, false, nil
	}
	seatunnel := findYAMLMapChild(root.Content[0], "seatunnel")
	if seatunnel == nil {
		return 0, false, nil
	}
	engine := findYAMLMapChild(seatunnel, "engine")
	if engine == nil {
		return 0, false, nil
	}
	httpNode := findYAMLMapChild(engine, "http")
	if httpNode == nil {
		return 0, false, nil
	}
	portNode := findYAMLMapChild(httpNode, "port")
	if portNode == nil {
		return 0, false, nil
	}
	port, err := strconv.Atoi(strings.TrimSpace(portNode.Value))
	if err != nil {
		return 0, false, err
	}
	return port, true, nil
}

func findYAMLMapChild(parent *yaml.Node, key string) *yaml.Node {
	if parent == nil || parent.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i < len(parent.Content)-1; i += 2 {
		if parent.Content[i].Value == key {
			return parent.Content[i+1]
		}
	}
	return nil
}

func extractHazelcastNetworkPort(content string) (int, bool, error) {
	if strings.TrimSpace(content) == "" {
		return 0, false, nil
	}
	var root yaml.Node
	if err := yaml.Unmarshal([]byte(content), &root); err != nil {
		return 0, false, fmt.Errorf("invalid hazelcast yaml: %w", err)
	}
	if len(root.Content) == 0 {
		return 0, false, nil
	}
	hazelcast := findYAMLMapChild(root.Content[0], "hazelcast")
	if hazelcast == nil {
		return 0, false, nil
	}
	network := findYAMLMapChild(hazelcast, "network")
	if network == nil {
		return 0, false, nil
	}
	portNode := findYAMLMapChild(network, "port")
	if portNode == nil {
		return 0, false, nil
	}
	if portNode.Kind == yaml.MappingNode {
		portValue := findYAMLMapChild(portNode, "port")
		if portValue == nil {
			return 0, false, nil
		}
		portNode = portValue
	}
	port, err := strconv.Atoi(strings.TrimSpace(portNode.Value))
	if err != nil {
		return 0, false, err
	}
	return port, true, nil
}

func extractJobLogMode(content string) (string, bool) {
	for _, rawLine := range strings.Split(content, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if !strings.HasPrefix(line, "rootLogger.appenderRef.file.ref") {
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			return "", false
		}
		value := strings.TrimSpace(parts[1])
		if strings.EqualFold(value, "routingAppender") {
			return "per_job", true
		}
		return "mixed", true
	}
	return "", false
}
