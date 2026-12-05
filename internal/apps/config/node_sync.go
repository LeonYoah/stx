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
	"fmt"
	"time"

	"github.com/LeonYoah/stx/internal/db"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/locale"
	"go.uber.org/zap"
)

type nodeApplyOutcome struct {
	Applied   bool
	Pending   bool
	PushError string
}

func (s *Service) canPushNodeConfig(config *Config) bool {
	return config != nil && config.HostID != nil && s.nodeInfoProvider != nil && s.agentClient != nil
}

func (s *Service) applyNodeConfigContent(ctx context.Context, config *Config, content, comment string, userID uint) (*nodeApplyOutcome, error) {
	if !s.canPushNodeConfig(config) {
		if err := s.commitConfigVersion(ctx, config, content, comment, userID); err != nil {
			logger.Error(ctx, "config version commit failed",
				zap.Uint("config_id", config.ID),
				zap.Uint("cluster_id", config.ClusterID),
				zap.String("config_type", string(config.ConfigType)),
				zap.Bool("is_template", config.IsTemplate()),
				zap.Error(err),
			)
			return nil, err
		}
		logger.Info(ctx, "config version committed",
			zap.Uint("config_id", config.ID),
			zap.Uint("cluster_id", config.ClusterID),
			zap.String("config_type", string(config.ConfigType)),
			zap.Int("version", config.Version),
			zap.Bool("is_template", config.IsTemplate()),
		)
		return &nodeApplyOutcome{Applied: true}, nil
	}

	startedAt := time.Now()
	hostID := *config.HostID

	if IsMemberListConfigType(config.ConfigType) {
		if derived, err := s.deriveHostEndpoint(ctx, config, content); err != nil {
			logger.Error(ctx, "config host endpoint derivation failed",
				zap.Uint("config_id", config.ID),
				zap.Uint("cluster_id", config.ClusterID),
				zap.Uint("host_id", hostID),
				zap.String("config_type", string(config.ConfigType)),
				zap.Error(err),
			)
			return nil, err
		} else {
			content = derived
		}
	}

	installDirs, dirErr := s.nodeInfoProvider.GetNodeInstallDirs(ctx, config.ClusterID, hostID)
	if dirErr != nil {
		logger.Warn(ctx, "config push deferred: failed to resolve node install dirs",
			zap.Uint("config_id", config.ID),
			zap.Uint("cluster_id", config.ClusterID),
			zap.Uint("host_id", hostID),
			zap.String("config_type", string(config.ConfigType)),
			zap.Error(dirErr),
		)
		pushErr := locale.Pick(ctx, "获取节点安装目录失败", "failed to resolve node install dir: ") + dirErr.Error()
		if err := s.markPendingPush(ctx, config, content, comment, userID, pushErr); err != nil {
			return nil, err
		}
		return &nodeApplyOutcome{Pending: true, PushError: pushErr}, nil
	}
	if len(installDirs) == 0 {
		if err := s.commitConfigVersion(ctx, config, content, comment, userID); err != nil {
			return nil, err
		}
		logger.Info(ctx, "config version committed without push targets",
			zap.Uint("config_id", config.ID),
			zap.Uint("cluster_id", config.ClusterID),
			zap.Uint("host_id", hostID),
			zap.String("config_type", string(config.ConfigType)),
			zap.Int("version", config.Version),
		)
		return &nodeApplyOutcome{Applied: true}, nil
	}

	for _, installDir := range installDirs {
		if err := s.agentClient.PushConfig(ctx, hostID, installDir, config.ConfigType, content); err != nil {
			logger.Warn(ctx, "config push to node failed, marked pending",
				zap.Uint("config_id", config.ID),
				zap.Uint("cluster_id", config.ClusterID),
				zap.Uint("host_id", hostID),
				zap.String("config_type", string(config.ConfigType)),
				zap.String("install_dir", installDir),
				zap.Int64("elapsed_ms", time.Since(startedAt).Milliseconds()),
				zap.Error(err),
			)
			pushErr := locale.Pick(ctx, "推送配置到节点失败", "failed to push config to node: ") + err.Error()
			if markErr := s.markPendingPush(ctx, config, content, comment, userID, pushErr); markErr != nil {
				return nil, markErr
			}
			return &nodeApplyOutcome{Pending: true, PushError: pushErr}, nil
		}
	}
	if err := s.commitConfigVersion(ctx, config, content, comment, userID); err != nil {
		logger.Error(ctx, "config commit failed after push succeeded",
			zap.Uint("config_id", config.ID),
			zap.Uint("cluster_id", config.ClusterID),
			zap.Uint("host_id", hostID),
			zap.String("config_type", string(config.ConfigType)),
			zap.Error(err),
		)
		return nil, err
	}
	s.syncDerivedRuntimeMetadata(ctx, config.ClusterID, config.HostID, config.ConfigType, content)
	logger.Info(ctx, "config pushed and committed",
		zap.Uint("config_id", config.ID),
		zap.Uint("cluster_id", config.ClusterID),
		zap.Uint("host_id", hostID),
		zap.String("config_type", string(config.ConfigType)),
		zap.Int("version", config.Version),
		zap.Int("dir_count", len(installDirs)),
		zap.Int64("elapsed_ms", time.Since(startedAt).Milliseconds()),
	)
	return &nodeApplyOutcome{Applied: true}, nil
}

func (s *Service) deriveHostEndpoint(ctx context.Context, config *Config, content string) (string, error) {
	hostIP := ""
	if s.hostProvider != nil {
		if host, err := s.hostProvider.GetHostByID(ctx, *config.HostID); err == nil && host != nil {
			hostIP = host.IPAddress
		}
	}
	mode := ""
	ports := []NodePortInfo(nil)
	if s.nodeInfoProvider != nil {
		mode, _ = s.nodeInfoProvider.GetDeploymentMode(ctx, config.ClusterID)
		ports, _ = s.nodeInfoProvider.GetNodePorts(ctx, config.ClusterID, *config.HostID)
	}
	return ApplyHazelcastEndpoint(content, config.ConfigType, mode, hostIP, ports)
}

func (s *Service) commitConfigVersion(ctx context.Context, config *Config, content, comment string, userID uint) error {
	config.Content = db.ScriptText(content)
	config.Version = config.Version + 1
	config.UpdatedBy = userID
	config.UpdatedAt = time.Now()
	clearPendingPush(config)
	return s.repo.Transaction(ctx, func(tx *Repository) error {
		if err := tx.Update(ctx, config); err != nil {
			return err
		}
		return tx.CreateVersion(ctx, &ConfigVersion{
			ConfigID:  config.ID,
			Version:   config.Version,
			Content:   db.ScriptText(content),
			Comment:   comment,
			CreatedBy: userID,
		})
	})
}

func (s *Service) markPendingPush(ctx context.Context, config *Config, content, comment string, userID uint, reason string) error {
	now := time.Now()
	config.SyncStatus = ConfigSyncStatusPendingPush
	config.SyncError = truncateSyncError(reason)
	config.PendingContent = db.ScriptText(content)
	config.PendingComment = comment
	config.PendingBy = userID
	if config.PendingSince == nil {
		config.PendingSince = &now
	}
	return s.repo.Update(ctx, config)
}

func clearPendingPush(config *Config) {
	config.SyncStatus = ConfigSyncStatusSynced
	config.SyncError = ""
	config.PendingContent = ""
	config.PendingComment = ""
	config.PendingBy = 0
	config.PendingSince = nil
}

func truncateSyncError(reason string) string {
	const maxLen = 1000
	runes := []rune(reason)
	if len(runes) <= maxLen {
		return reason
	}
	return string(runes[:maxLen]) + "..."
}

func (s *Service) RetryPendingPushes(ctx context.Context, hostID uint) (int, error) {
	if hostID == 0 {
		return 0, nil
	}
	pending, err := s.repo.ListPendingPushByHost(ctx, hostID)
	if err != nil {
		return 0, err
	}
	committed := 0
	var firstErr error
	for _, config := range pending {
		outcome, err := s.retryPendingPush(ctx, config)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if outcome != nil && outcome.Applied {
			committed++
		}
	}
	return committed, firstErr
}

func (s *Service) retryPendingPush(ctx context.Context, config *Config) (*nodeApplyOutcome, error) {
	if config == nil || !config.HasPendingPush() {
		return &nodeApplyOutcome{}, nil
	}
	content := config.PendingContent.String()
	comment := config.PendingComment
	if comment == "" {
		comment = locale.Pick(ctx, "重推待推送变更", "Re-pushed pending change")
	}
	userID := config.PendingBy
	if config.Content.String() == content {
		clearPendingPush(config)
		if err := s.repo.Update(ctx, config); err != nil {
			return nil, err
		}
		return &nodeApplyOutcome{Applied: true}, nil
	}
	return s.applyNodeConfigContent(ctx, config, content, comment, userID)
}

func (s *Service) syncNodesToContent(ctx context.Context, nodeConfigs []*Config, content, comment string, userID uint) (*SyncAllResult, error) {
	startedAt := time.Now()
	result := &SyncAllResult{
		NodeResults: make([]*NodeSyncResult, 0, len(nodeConfigs)),
		PushErrors:  make([]*PushError, 0),
	}
	var clusterID uint
	var configType ConfigType
	for _, nc := range nodeConfigs {
		if nc == nil || nc.HostID == nil {
			continue
		}
		if clusterID == 0 {
			clusterID = nc.ClusterID
			configType = nc.ConfigType
		}
		nodeResult := &NodeSyncResult{ConfigID: nc.ID, HostID: *nc.HostID}
		if s.hostProvider != nil {
			if host, err := s.hostProvider.GetHostByID(ctx, *nc.HostID); err == nil && host != nil {
				nodeResult.HostName = host.Name
				nodeResult.HostIP = host.IPAddress
			}
		}
		if nc.Content.String() == content && !nc.HasPendingPush() {
			nodeResult.Status = ConfigSyncStatusUnchanged
			nodeResult.Version = nc.Version
			result.UnchangedCount++
			result.NodeResults = append(result.NodeResults, nodeResult)
			continue
		}
		var (
			outcome *nodeApplyOutcome
			err     error
		)
		if nc.Content.String() == content {
			clearPendingPush(nc)
			err = s.repo.Update(ctx, nc)
			outcome = &nodeApplyOutcome{Applied: true}
		} else {
			outcome, err = s.applyNodeConfigContent(ctx, nc, content, comment, userID)
		}
		if err != nil {
			return nil, err
		}
		nodeResult.Version = nc.Version
		switch {
		case outcome.Pending:
			nodeResult.Status = ConfigSyncStatusPendingPush
			nodeResult.Message = outcome.PushError
			result.PendingCount++
			result.PushErrors = append(result.PushErrors, &PushError{HostID: *nc.HostID, HostIP: nodeResult.HostIP, Message: outcome.PushError})
		default:
			nodeResult.Status = ConfigSyncStatusSynced
			result.SyncedCount++
		}
		result.NodeResults = append(result.NodeResults, nodeResult)
	}
	if len(result.NodeResults) > 0 {
		fields := []zap.Field{
			zap.Uint("cluster_id", clusterID),
			zap.String("config_type", string(configType)),
			zap.Int("total", len(result.NodeResults)),
			zap.Int("synced", result.SyncedCount),
			zap.Int("unchanged", result.UnchangedCount),
			zap.Int("pending", result.PendingCount),
			zap.Int64("elapsed_ms", time.Since(startedAt).Milliseconds()),
		}
		if result.PendingCount > 0 {
			logger.Warn(ctx, "config batch sync partially completed", fields...)
		} else {
			logger.Info(ctx, "config batch sync completed", fields...)
		}
	}
	return result, nil
}

func SyncResultMessage(result *SyncAllResult) string {
	if result == nil {
		return ""
	}
	if result.PendingCount == 0 {
		return fmt.Sprintf("template synced: %d updated, %d unchanged", result.SyncedCount, result.UnchangedCount)
	}
	return fmt.Sprintf("template partially synced: %d updated, %d unchanged, %d pending push (will retry when the agent reconnects)", result.SyncedCount, result.UnchangedCount, result.PendingCount)
}
