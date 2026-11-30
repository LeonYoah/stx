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
	"testing"
	"time"

	"github.com/LeonYoah/stx/internal/db"
	"gorm.io/gorm"
)

func reloadSyncConfig(t *testing.T, database *gorm.DB, id uint) *Config {
	t.Helper()
	var config Config
	if err := database.Where("id = ?", id).First(&config).Error; err != nil {
		t.Fatalf("failed to reload config %d: %v", id, err)
	}
	return &config
}

func latestSyncVersion(t *testing.T, database *gorm.DB, configID uint) *ConfigVersion {
	t.Helper()
	var version ConfigVersion
	if err := database.Where("config_id = ?", configID).Order("version DESC").First(&version).Error; err != nil {
		t.Fatalf("failed to load config version for %d: %v", configID, err)
	}
	return &version
}

func countSyncVersions(t *testing.T, database *gorm.DB, configID uint) int64 {
	t.Helper()
	var count int64
	if err := database.Model(&ConfigVersion{}).Where("config_id = ?", configID).Count(&count).Error; err != nil {
		t.Fatalf("failed to count config versions for %d: %v", configID, err)
	}
	return count
}

func TestSyncUpgradedClusterConfigs_updatesPreservesVariantsAndSkipsRedundant(t *testing.T) {
	service, database, agent, _ := newConfigTestService(t)
	ctx := context.Background()
	hostA := uint(101)
	hostB := uint(102)
	hostC := uint(103)
	hostD := uint(104)
	pendingSince := time.Now().Add(-time.Hour)

	template := &Config{
		ClusterID:  9101,
		ConfigType: ConfigTypeJVMOptions,
		FilePath:   GetConfigFilePath(ConfigTypeJVMOptions),
		Content:    db.ScriptText("-Xmx2g"),
		Version:    3,
		UpdatedBy:  1,
	}
	nodeA := &Config{
		ClusterID:  9101,
		HostID:     &hostA,
		ConfigType: ConfigTypeJVMOptions,
		FilePath:   GetConfigFilePath(ConfigTypeJVMOptions),
		Content:    db.ScriptText("-Xmx2g"),
		Version:    1,
		UpdatedBy:  1,
	}
	nodeB := &Config{
		ClusterID:      9101,
		HostID:         &hostB,
		ConfigType:     ConfigTypeJVMOptions,
		FilePath:       GetConfigFilePath(ConfigTypeJVMOptions),
		Content:        db.ScriptText("-Xmx4g"),
		Version:        2,
		UpdatedBy:      1,
		SyncStatus:     ConfigSyncStatusPendingPush,
		SyncError:      "agent offline",
		PendingContent: db.ScriptText("-Xmx8g"),
		PendingSince:   &pendingSince,
	}
	nodeD := &Config{
		ClusterID:      9101,
		HostID:         &hostD,
		ConfigType:     ConfigTypeJVMOptions,
		FilePath:       GetConfigFilePath(ConfigTypeJVMOptions),
		Content:        db.ScriptText("-Xmx64g"),
		Version:        5,
		UpdatedBy:      1,
		SyncStatus:     ConfigSyncStatusPendingPush,
		SyncError:      "agent offline",
		PendingContent: db.ScriptText("-Xmx128g"),
		PendingSince:   &pendingSince,
	}
	for _, config := range []*Config{template, nodeA, nodeB, nodeD} {
		if err := database.WithContext(ctx).Create(config).Error; err != nil {
			t.Fatalf("failed to seed config: %v", err)
		}
	}

	err := service.SyncUpgradedClusterConfigs(ctx, 9101, []UpgradeConfigSyncItem{{
		ConfigType:      ConfigTypeJVMOptions,
		HasTemplate:     true,
		TemplateContent: "-Xmx2g",
		NodeContents: map[uint]string{
			hostA: "-Xmx16g",
			hostB: "-Xmx32g",
			hostC: "-Xmx48g",
			hostD: "-Xmx64g",
		},
	}}, "upgrade writeback", 7)
	if err != nil {
		t.Fatalf("SyncUpgradedClusterConfigs returned error: %v", err)
	}
	if agent.pushCalls != 0 {
		t.Fatalf("upgrade writeback must not push to agents, got %d calls", agent.pushCalls)
	}

	reloadedTemplate := reloadSyncConfig(t, database, template.ID)
	if reloadedTemplate.Version != 3 || reloadedTemplate.Content.String() != "-Xmx2g" {
		t.Fatalf("unchanged template must not be version-bumped, got %+v", reloadedTemplate)
	}
	if count := countSyncVersions(t, database, template.ID); count != 0 {
		t.Fatalf("unchanged template must not gain config versions, got %d", count)
	}

	reloadedA := reloadSyncConfig(t, database, nodeA.ID)
	if reloadedA.Version != 2 || reloadedA.Content.String() != "-Xmx16g" {
		t.Fatalf("expected host A config version 2 with variant content, got %+v", reloadedA)
	}
	versionA := latestSyncVersion(t, database, nodeA.ID)
	if versionA.Version != 2 || versionA.Content.String() != "-Xmx16g" || versionA.Comment != "upgrade writeback" || versionA.CreatedBy != 7 {
		t.Fatalf("unexpected config version for host A: %+v", versionA)
	}

	reloadedB := reloadSyncConfig(t, database, nodeB.ID)
	if reloadedB.Version != 3 || reloadedB.Content.String() != "-Xmx32g" {
		t.Fatalf("expected host B config version 3 with variant content, got %+v", reloadedB)
	}
	if reloadedB.HasPendingPush() || reloadedB.PendingContent.String() != "" || reloadedB.SyncError != "" || reloadedB.PendingSince != nil {
		t.Fatalf("expected pending push cleared on host B, got %+v", reloadedB)
	}

	reloadedD := reloadSyncConfig(t, database, nodeD.ID)
	if reloadedD.Version != 5 || reloadedD.Content.String() != "-Xmx64g" {
		t.Fatalf("matching content must not be version-bumped on host D, got %+v", reloadedD)
	}
	if reloadedD.HasPendingPush() || reloadedD.PendingContent.String() != "" || reloadedD.SyncError != "" {
		t.Fatalf("expected stale pending push cleared on host D, got %+v", reloadedD)
	}
	if count := countSyncVersions(t, database, nodeD.ID); count != 0 {
		t.Fatalf("matching content must not gain config versions on host D, got %d", count)
	}

	var created Config
	if err := database.WithContext(ctx).Where("cluster_id = ? AND host_id = ? AND config_type = ?", 9101, hostC, ConfigTypeJVMOptions).First(&created).Error; err != nil {
		t.Fatalf("expected missing host C row to be created: %v", err)
	}
	if created.Version != 1 || created.Content.String() != "-Xmx48g" || created.FilePath != GetConfigFilePath(ConfigTypeJVMOptions) {
		t.Fatalf("unexpected created node config: %+v", created)
	}
	if created.SyncStatus != ConfigSyncStatusSynced {
		t.Fatalf("expected created node config to be synced, got %q", created.SyncStatus)
	}
	createdVersion := latestSyncVersion(t, database, created.ID)
	if createdVersion.Version != 1 || createdVersion.Content.String() != "-Xmx48g" {
		t.Fatalf("expected initial config version for created row, got %+v", createdVersion)
	}
}

func TestSyncUpgradedClusterConfigs_createsMissingTemplate(t *testing.T) {
	service, database, agent, _ := newConfigTestService(t)
	ctx := context.Background()

	err := service.SyncUpgradedClusterConfigs(ctx, 9102, []UpgradeConfigSyncItem{{
		ConfigType:      ConfigTypeSeatunnel,
		HasTemplate:     true,
		TemplateContent: "seatunnel: upgraded",
	}}, "upgrade writeback", 3)
	if err != nil {
		t.Fatalf("SyncUpgradedClusterConfigs returned error: %v", err)
	}
	if agent.pushCalls != 0 {
		t.Fatalf("upgrade writeback must not push to agents, got %d calls", agent.pushCalls)
	}

	var created Config
	if err := database.WithContext(ctx).Where("cluster_id = ? AND config_type = ? AND host_id IS NULL", 9102, ConfigTypeSeatunnel).First(&created).Error; err != nil {
		t.Fatalf("expected missing template row to be created: %v", err)
	}
	if created.Version != 1 || created.Content.String() != "seatunnel: upgraded" {
		t.Fatalf("unexpected created template: %+v", created)
	}
	createdVersion := latestSyncVersion(t, database, created.ID)
	if createdVersion.Version != 1 || createdVersion.Content.String() != "seatunnel: upgraded" {
		t.Fatalf("expected initial config version for created template, got %+v", createdVersion)
	}
}

func TestSyncUpgradedClusterConfigs_nilGuards(t *testing.T) {
	service, _, _, _ := newConfigTestService(t)
	ctx := context.Background()

	if err := service.SyncUpgradedClusterConfigs(ctx, 0, []UpgradeConfigSyncItem{{ConfigType: ConfigTypeSeatunnel, HasTemplate: true}}, "x", 1); err != nil {
		t.Fatalf("expected nil for zero cluster id, got %v", err)
	}
	if err := service.SyncUpgradedClusterConfigs(ctx, 1, nil, "x", 1); err != nil {
		t.Fatalf("expected nil for empty items, got %v", err)
	}
	var nilService *Service
	if err := nilService.SyncUpgradedClusterConfigs(ctx, 1, []UpgradeConfigSyncItem{{ConfigType: ConfigTypeSeatunnel}}, "x", 1); err != nil {
		t.Fatalf("expected nil for nil service, got %v", err)
	}
}
