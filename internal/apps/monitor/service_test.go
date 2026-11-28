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

package monitor

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/LeonYoah/stx/internal/pkg/infra"
)

func setupMonitorServiceTestDB(t *testing.T) (*gorm.DB, func()) {
	t.Helper()

	tempDir, err := os.MkdirTemp("", "monitor_service_test_*")
	if err != nil {
		t.Fatalf("create temp dir: %v", err)
	}

	dbPath := filepath.Join(tempDir, "test.db")
	database, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		_ = os.RemoveAll(tempDir)
		t.Fatalf("open database: %v", err)
	}
	if err := database.AutoMigrate(&MonitorConfig{}, &ProcessEvent{}); err != nil {
		_ = os.RemoveAll(tempDir)
		t.Fatalf("migrate monitor tables: %v", err)
	}

	cleanup := func() {
		sqlDB, _ := database.DB()
		if sqlDB != nil {
			_ = sqlDB.Close()
		}
		_ = os.RemoveAll(tempDir)
	}
	return database, cleanup
}

func TestGetOrCreateConfig_normalizesLegacyAutoMonitorFalse(t *testing.T) {
	database, cleanup := setupMonitorServiceTestDB(t)
	t.Cleanup(cleanup)

	ctx := context.Background()
	repo := NewRepository(database)
	service := NewService(repo)

	config := DefaultMonitorConfig(7)
	config.AutoMonitor = false
	if err := repo.CreateConfig(ctx, config); err != nil {
		t.Fatalf("create config: %v", err)
	}

	got, err := service.GetOrCreateConfig(ctx, 7)
	if err != nil {
		t.Fatalf("GetOrCreateConfig returned error: %v", err)
	}
	if !got.AutoMonitor {
		t.Fatalf("expected auto_monitor to be normalized to true")
	}

	stored, err := repo.GetConfigByClusterID(ctx, 7)
	if err != nil {
		t.Fatalf("reload config: %v", err)
	}
	if !stored.AutoMonitor {
		t.Fatalf("expected stored auto_monitor to be persisted as true")
	}
}

func TestGetOrCreateConfig_kubernetesReturnsReadOnlyUnsupportedWithoutPersisting(t *testing.T) {
	database, cleanup := setupMonitorServiceTestDB(t)
	t.Cleanup(cleanup)

	ctx := context.Background()
	repo := NewRepository(database)
	service := NewService(repo)
	service.SetKubernetesChecker(func(_ context.Context, clusterID uint) bool {
		return clusterID == 14
	})

	got, err := service.GetOrCreateConfig(ctx, 14)
	if err != nil {
		t.Fatalf("GetOrCreateConfig returned error: %v", err)
	}
	if got.ClusterID != 14 {
		t.Fatalf("cluster_id = %d, want 14", got.ClusterID)
	}
	if got.AutoMonitor || got.AutoRestart {
		t.Fatalf("expected auto_monitor=false and auto_restart=false, got %+v", got)
	}
	if got.Supported == nil || *got.Supported {
		t.Fatalf("expected supported=false, got %+v", got.Supported)
	}
	if _, err := repo.GetConfigByClusterID(ctx, 14); err != ErrConfigNotFound {
		t.Fatalf("expected no persisted config row for kubernetes cluster, got err=%v", err)
	}
}

func TestGetLatestSubjectEventByTypesAndProcess_isolatesPods(t *testing.T) {
	database, cleanup := setupMonitorServiceTestDB(t)
	t.Cleanup(cleanup)

	ctx := context.Background()
	repo := NewRepository(database)
	service := NewService(repo)

	if err := service.RecordEvent(ctx, &ProcessEvent{
		ClusterID:   14,
		NodeID:      0,
		HostID:      15,
		EventType:   EventTypeNodeOffline,
		ProcessName: "e2esess-master-0",
		Role:        "master",
	}); err != nil {
		t.Fatalf("record master offline: %v", err)
	}
	if err := service.RecordEvent(ctx, &ProcessEvent{
		ClusterID:   14,
		NodeID:      0,
		HostID:      15,
		EventType:   EventTypeNodeOffline,
		ProcessName: "e2esess-worker-0",
		Role:        "worker",
	}); err != nil {
		t.Fatalf("record worker offline: %v", err)
	}
	if err := service.RecordEvent(ctx, &ProcessEvent{
		ClusterID:   14,
		NodeID:      0,
		HostID:      15,
		EventType:   EventTypeNodeRecovered,
		ProcessName: "e2esess-worker-0",
		Role:        "worker",
	}); err != nil {
		t.Fatalf("record worker recovered: %v", err)
	}

	masterLatest, err := service.GetLatestSubjectEventByTypesAndProcess(ctx, 14, 0, 15, "e2esess-master-0", []ProcessEventType{EventTypeNodeOffline, EventTypeNodeRecovered})
	if err != nil {
		t.Fatalf("lookup master latest: %v", err)
	}
	if masterLatest == nil || masterLatest.EventType != EventTypeNodeOffline || masterLatest.ProcessName != "e2esess-master-0" {
		t.Fatalf("unexpected master latest: %+v", masterLatest)
	}

	workerLatest, err := service.GetLatestSubjectEventByTypesAndProcess(ctx, 14, 0, 15, "e2esess-worker-0", []ProcessEventType{EventTypeNodeOffline, EventTypeNodeRecovered})
	if err != nil {
		t.Fatalf("lookup worker latest: %v", err)
	}
	if workerLatest == nil || workerLatest.EventType != EventTypeNodeRecovered || workerLatest.ProcessName != "e2esess-worker-0" {
		t.Fatalf("unexpected worker latest: %+v", workerLatest)
	}
}

func TestUpdateConfig_keepsAutoMonitorEnabled(t *testing.T) {
	database, cleanup := setupMonitorServiceTestDB(t)
	t.Cleanup(cleanup)

	ctx := context.Background()
	repo := NewRepository(database)
	service := NewService(repo)

	got, err := service.UpdateConfig(ctx, 8, &UpdateMonitorConfigRequest{
		AutoMonitor: boolPtr(false),
		AutoRestart: boolPtr(false),
	})
	if err != nil {
		t.Fatalf("UpdateConfig returned error: %v", err)
	}
	if !got.AutoMonitor {
		t.Fatalf("expected auto_monitor to remain enabled")
	}
	if got.AutoRestart {
		t.Fatalf("expected auto_restart update to still be applied")
	}
}

func boolPtr(value bool) *bool {
	return &value
}

func TestUpdateConfig_rejectsKubernetesCluster(t *testing.T) {
	database, cleanup := setupMonitorServiceTestDB(t)
	t.Cleanup(cleanup)

	ctx := context.Background()
	repo := NewRepository(database)
	service := NewService(repo)
	service.SetKubernetesChecker(func(_ context.Context, clusterID uint) bool {
		return clusterID == 42
	})

	if _, err := service.UpdateConfig(ctx, 42, &UpdateMonitorConfigRequest{
		AutoRestart: boolPtr(true),
	}); err != ErrKubernetesMonitorConfigUnsupported {
		t.Fatalf("expected ErrKubernetesMonitorConfigUnsupported, got %v", err)
	}

	if _, err := service.UpdateConfig(ctx, 8, &UpdateMonitorConfigRequest{
		AutoRestart: boolPtr(true),
	}); err != nil {
		t.Fatalf("bare-metal update must not be rejected: %v", err)
	}
}

func TestGetOrCreateConfig_usesCapabilitiesSupportsAgentMonitorConfig(t *testing.T) {
	database, cleanup := setupMonitorServiceTestDB(t)
	t.Cleanup(cleanup)

	ctx := context.Background()
	repo := NewRepository(database)
	service := NewService(repo)
	typesByCluster := map[uint]infra.Type{
		1: infra.TypeBareMetal,
		2: infra.TypeK8sSession,
		3: infra.TypeK8sAppTemplate,
		4: infra.TypeK8sAppInstance,
		5: infra.TypeYarnSession,
	}
	service.SetClusterCapabilityResolver(func(_ context.Context, clusterID uint) (infra.Capabilities, bool) {
		tpe, ok := typesByCluster[clusterID]
		if !ok {
			return infra.Capabilities{}, false
		}
		return infra.CapabilitiesFor(tpe), true
	})

	bmCfg, err := service.GetOrCreateConfig(ctx, 1)
	if err != nil {
		t.Fatalf("bare_metal GetOrCreateConfig: %v", err)
	}
	if !bmCfg.AutoMonitor || (bmCfg.Supported != nil && !*bmCfg.Supported) {
		t.Fatalf("expected bare_metal monitor config supported, got %+v", bmCfg)
	}

	for _, id := range []uint{2, 3, 4, 5} {
		cfg, err := service.GetOrCreateConfig(ctx, id)
		if err != nil {
			t.Fatalf("cluster %d GetOrCreateConfig: %v", id, err)
		}
		if cfg.Supported == nil || *cfg.Supported || cfg.AutoMonitor || cfg.AutoRestart {
			t.Fatalf("expected unsupported read-only config for cluster %d, got %+v", id, cfg)
		}
		if _, err := repo.GetConfigByClusterID(ctx, id); err != ErrConfigNotFound {
			t.Fatalf("cluster %d must not persist monitor config, got %v", id, err)
		}
		if _, err := service.UpdateConfig(ctx, id, &UpdateMonitorConfigRequest{AutoRestart: boolPtr(true)}); err != ErrKubernetesMonitorConfigUnsupported {
			t.Fatalf("cluster %d UpdateConfig err = %v, want ErrKubernetesMonitorConfigUnsupported", id, err)
		}
	}
}

func TestGetOrCreateConfig_fallsBackToClusterTableInfraType(t *testing.T) {
	database, cleanup := setupMonitorServiceTestDB(t)
	t.Cleanup(cleanup)

	ctx := context.Background()
	if err := database.Exec(`CREATE TABLE clusters (id INTEGER PRIMARY KEY, infra_type TEXT)`).Error; err != nil {
		t.Fatalf("create clusters table: %v", err)
	}
	if err := database.Exec(`INSERT INTO clusters (id, infra_type) VALUES (10, 'bare_metal'), (11, 'kubernetes_application_template'), (12, 'yarn_session')`).Error; err != nil {
		t.Fatalf("seed clusters: %v", err)
	}

	service := NewService(NewRepository(database))
	if cfg, err := service.GetOrCreateConfig(ctx, 10); err != nil || !cfg.AutoMonitor {
		t.Fatalf("expected bare_metal supported, got cfg=%+v err=%v", cfg, err)
	}
	for _, id := range []uint{11, 12} {
		cfg, err := service.GetOrCreateConfig(ctx, id)
		if err != nil {
			t.Fatalf("cluster %d GetOrCreateConfig: %v", id, err)
		}
		if cfg.Supported == nil || *cfg.Supported {
			t.Fatalf("cluster %d expected supported=false from DB infra_type, got %+v", id, cfg)
		}
	}
}
