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

package monitoring

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/apps/host"
	"github.com/LeonYoah/stx/internal/apps/monitor"
	"github.com/LeonYoah/stx/internal/config"
	"github.com/LeonYoah/stx/internal/pkg/embedts"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func TestEvaluateEmbeddedTSDBHealth_FiresWithErrorAndRecovers(t *testing.T) {
	_ = embedts.Close()
	t.Cleanup(func() { _ = embedts.Close() })

	prevObs := config.Config.Observability
	config.Config.Observability.Enabled = true
	config.Config.Observability.Storage.Dir = t.TempDir()
	t.Cleanup(func() { config.Config.Observability = prevObs })

	database, err := gorm.Open(
		sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())),
		&gorm.Config{Logger: gormlogger.Default.LogMode(gormlogger.Silent)},
	)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := database.AutoMigrate(&RemoteAlertRecord{}, &AlertState{}, &AlertPolicy{}, &NotificationChannel{}, &NotificationDelivery{}, &monitor.ProcessEvent{}, &SyncAlertEpisode{}, &host.Host{}, &cluster.Cluster{}, &cluster.ClusterNode{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	repo := NewRepository(database)
	svc := NewService(nil, nil, repo)
	ctx := context.Background()

	blockingFile := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(blockingFile, []byte("lock"), 0o600); err != nil {
		t.Fatalf("write blocking file: %v", err)
	}
	if err := embedts.Start(ctx, embedts.Options{Dir: blockingFile}); err == nil {
		t.Fatalf("expected embedts.Start to fail on non-directory path")
	}
	if strings.TrimSpace(embedts.LastError()) == "" {
		t.Fatalf("expected embedts.LastError() to capture startup error")
	}

	comp := svc.embeddedTSDBComponent(config.Config.Observability)
	if comp.Healthy || !strings.Contains(comp.Error, blockingFile) {
		t.Fatalf("expected unhealthy component exposing real start error, got %+v", comp)
	}

	now := time.Now().UTC()
	if err := svc.evaluateEmbeddedTSDBHealth(ctx, now); err != nil {
		t.Fatalf("evaluateEmbeddedTSDBHealth firing: %v", err)
	}
	unresolved, err := repo.ListUnresolvedRemoteAlerts(ctx, []string{embeddedTSDBAlertClusterID})
	if err != nil {
		t.Fatalf("ListUnresolvedRemoteAlerts: %v", err)
	}
	if len(unresolved) != 1 || unresolved[0].Fingerprint != embeddedTSDBAlertFingerprint {
		t.Fatalf("expected 1 firing embedded TSDB alert, got %+v", unresolved)
	}
	stored, err := repo.GetRemoteAlertByFingerprintAndStartsAt(ctx, unresolved[0].Fingerprint, unresolved[0].StartsAt)
	if err != nil || stored == nil || !strings.Contains(stored.Description, blockingFile) || stored.AlertName != embeddedTSDBAlertName {
		t.Fatalf("expected stored firing embedded TSDB alert with startup error, err=%v stored=%+v", err, stored)
	}

	later := now.Add(2 * time.Hour)
	if err := svc.evaluateEmbeddedTSDBHealth(ctx, later); err != nil {
		t.Fatalf("evaluateEmbeddedTSDBHealth heartbeat refresh: %v", err)
	}
	refreshed, err := repo.GetRemoteAlertByFingerprintAndStartsAt(ctx, unresolved[0].Fingerprint, unresolved[0].StartsAt)
	if err != nil || refreshed == nil || !refreshed.LastReceivedAt.Equal(later) {
		t.Fatalf("expected LastReceivedAt refreshed on prolonged outage, err=%v refreshed=%+v", err, refreshed)
	}
	lifecycle, _ := resolveRemoteLifecycleStatus(refreshed.Status, refreshed.EndsAt, refreshed.LastReceivedAt, later.Add(10*time.Minute))
	if lifecycle != AlertLifecycleStatusFiring {
		t.Fatalf("expected firing lifecycle after prolonged outage heartbeat, got %s", lifecycle)
	}

	platformAlerts, err := svc.ListAlertInstances(ctx, &AlertInstanceFilter{SourceType: AlertSourceTypePlatformHealth})
	if err != nil {
		t.Fatalf("ListAlertInstances platform_health: %v", err)
	}
	foundPlatform := false
	for _, item := range platformAlerts.Alerts {
		if item != nil && item.AlertName == embeddedTSDBAlertName && item.SourceType == AlertSourceTypePlatformHealth && item.RuleKey == "" {
			foundPlatform = true
			break
		}
	}
	if !foundPlatform {
		t.Fatalf("expected embedded TSDB alert in platform_health results, got %+v", platformAlerts.Alerts)
	}
	metricAlerts, err := svc.ListAlertInstances(ctx, &AlertInstanceFilter{SourceType: AlertSourceTypeMetric})
	if err != nil {
		t.Fatalf("ListAlertInstances metric: %v", err)
	}
	for _, item := range metricAlerts.Alerts {
		if item != nil && item.AlertName == embeddedTSDBAlertName {
			t.Fatalf("expected embedded TSDB alert excluded from metric results, got %+v", item)
		}
	}

	if err := embedts.Start(ctx, embedts.Options{Dir: t.TempDir()}); err != nil {
		t.Fatalf("embedts.Start valid dir: %v", err)
	}
	if embedts.LastError() != "" {
		t.Fatalf("expected LastError cleared after Start succeeds, got %q", embedts.LastError())
	}
	if err := svc.evaluateEmbeddedTSDBHealth(ctx, now.Add(time.Minute)); err != nil {
		t.Fatalf("evaluateEmbeddedTSDBHealth recovery: %v", err)
	}
	unresolvedAfter, err := repo.ListUnresolvedRemoteAlerts(ctx, []string{embeddedTSDBAlertClusterID})
	if err != nil {
		t.Fatalf("ListUnresolvedRemoteAlerts after recovery: %v", err)
	}
	if len(unresolvedAfter) != 0 {
		t.Fatalf("expected embedded TSDB alert resolved after Ready, got %+v", unresolvedAfter)
	}
}
