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
	"sort"

	"github.com/LeonYoah/stx/internal/db"
)

// UpgradeConfigSyncItem 升级完成后单个配置类型的回写内容：
// 模板为全集群生效内容，NodeContents 为每台主机的生效内容（含变体差异与派生 endpoint）。
// UpgradeConfigSyncItem is the writeback content of one config type after an upgrade:
// the template holds the cluster-effective content and NodeContents the per-host
// effective content (variant differences and derived endpoints included).
type UpgradeConfigSyncItem struct {
	ConfigType      ConfigType
	HasTemplate     bool
	TemplateContent string
	NodeContents    map[uint]string
}

// SyncUpgradedClusterConfigs 把升级合并后的配置回写到 configs 表：
// 已存在的记录提交新版本并清除待推送，缺失的记录按版本 1 创建，内容一致时只清 pending。
// 不向节点推送——升级流程已经把相同内容写到了节点磁盘。
// SyncUpgradedClusterConfigs writes the merged upgrade result back into the configs table:
// existing records get a new version with pending push cleared, missing records are created
// at version 1, and identical content only clears a pending push. Nothing is pushed to the
// nodes because the upgrade flow already wrote the same content to disk.
func (s *Service) SyncUpgradedClusterConfigs(ctx context.Context, clusterID uint, items []UpgradeConfigSyncItem, comment string, userID uint) error {
	if s == nil || s.repo == nil || clusterID == 0 || len(items) == 0 {
		return nil
	}
	for _, item := range items {
		filePath := GetConfigFilePath(item.ConfigType)
		if filePath == "" {
			continue
		}
		if item.HasTemplate {
			if err := s.upsertUpgradeConfig(ctx, clusterID, nil, item.ConfigType, filePath, item.TemplateContent, comment, userID); err != nil {
				return err
			}
		}
		hostIDs := make([]uint, 0, len(item.NodeContents))
		for hostID := range item.NodeContents {
			hostIDs = append(hostIDs, hostID)
		}
		sort.Slice(hostIDs, func(i, j int) bool { return hostIDs[i] < hostIDs[j] })
		for _, hostID := range hostIDs {
			hostIDCopy := hostID
			content := item.NodeContents[hostID]
			if err := s.upsertUpgradeConfig(ctx, clusterID, &hostIDCopy, item.ConfigType, filePath, content, comment, userID); err != nil {
				return err
			}
			s.syncDerivedRuntimeMetadata(ctx, clusterID, &hostIDCopy, item.ConfigType, content)
		}
	}
	return nil
}

func (s *Service) upsertUpgradeConfig(ctx context.Context, clusterID uint, hostID *uint, configType ConfigType, filePath, content, comment string, userID uint) error {
	var existing *Config
	var err error
	if hostID == nil {
		existing, err = s.repo.GetTemplate(ctx, clusterID, configType)
	} else {
		existing, err = s.repo.GetNodeConfig(ctx, clusterID, *hostID, configType)
	}
	if errors.Is(err, ErrConfigNotFound) {
		config := &Config{
			ClusterID:  clusterID,
			HostID:     hostID,
			ConfigType: configType,
			FilePath:   filePath,
			Content:    db.ScriptText(content),
			Version:    1,
			UpdatedBy:  userID,
			SyncStatus: ConfigSyncStatusSynced,
		}
		return s.repo.Transaction(ctx, func(tx *Repository) error {
			if err := tx.Create(ctx, config); err != nil {
				return err
			}
			return tx.CreateVersion(ctx, &ConfigVersion{
				ConfigID:  config.ID,
				Version:   1,
				Content:   db.ScriptText(content),
				Comment:   comment,
				CreatedBy: userID,
			})
		})
	}
	if err != nil {
		return err
	}
	if existing.Content.String() == content {
		if existing.HasPendingPush() {
			clearPendingPush(existing)
			return s.repo.Update(ctx, existing)
		}
		return nil
	}
	return s.commitConfigVersion(ctx, existing, content, comment, userID)
}
