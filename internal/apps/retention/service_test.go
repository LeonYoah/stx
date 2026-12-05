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
package retention

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/LeonYoah/stx/internal/apps/audit"
	"github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/apps/monitor"
	monitoringapp "github.com/LeonYoah/stx/internal/apps/monitoring"
)

func newTestService(t *testing.T) (*Service, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "retention.db")), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&Setting{}, &audit.AuditLog{}, &audit.CommandLog{}, &execution.Execution{}, &execution.Confirmation{},
		&monitor.ProcessEvent{}, &monitoringapp.AlertEventState{}, &monitoringapp.AlertState{}))
	return NewService(db), db
}

func TestEffectiveDaysFollowsDefault(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	defaultDays := 30
	_, after, err := svc.SaveSettings(ctx, &UpdateRequest{
		DefaultDays: &defaultDays,
		Domains: []DomainUpdate{
			{Key: DomainCommandLogs, Mode: ModeCustom, Days: 7},
			{Key: DomainProcessEvents, Mode: ModeNever},
		},
	})
	require.NoError(t, err)
	got := map[string]int{}
	for _, item := range after.Domains {
		got[item.Key] = item.EffectiveDays
	}
	require.Equal(t, 30, got[DomainAuditLogs])
	require.Equal(t, 7, got[DomainCommandLogs])
	require.Equal(t, 0, got[DomainProcessEvents])
}

func TestValidateUpdateRejectsBadInput(t *testing.T) {
	require.ErrorIs(t, validateUpdate(&UpdateRequest{Domains: []DomainUpdate{{Key: "unknown", Mode: ModeInherit}}}), ErrInvalidRequest)
	require.ErrorIs(t, validateUpdate(&UpdateRequest{Domains: []DomainUpdate{{Key: DomainAuditLogs, Mode: ModeCustom, Days: 0}}}), ErrInvalidRequest)
	require.ErrorIs(t, validateUpdate(&UpdateRequest{}), ErrInvalidRequest)
}

func TestDefaultRetentionIs90Days(t *testing.T) {
	svc, db := newTestService(t)
	ctx := context.Background()
	info, err := svc.GetSettings(ctx)
	require.NoError(t, err)
	require.Equal(t, DefaultRetentionDays, info.DefaultDays)
	for _, item := range info.Domains {
		require.Equal(t, ModeInherit, item.Mode)
		require.Equal(t, DefaultRetentionDays, item.EffectiveDays)
	}
	days, err := svc.DefaultDays(ctx)
	require.NoError(t, err)
	require.Equal(t, DefaultRetentionDays, days)

	now := time.Now().UTC()
	require.NoError(t, db.Create(&audit.AuditLog{Action: "update", ResourceType: "x", CreatedAt: now.Add(-100 * 24 * time.Hour)}).Error)
	require.NoError(t, db.Create(&audit.AuditLog{Action: "update", ResourceType: "x", CreatedAt: now.Add(-80 * 24 * time.Hour)}).Error)
	svc.Sweep(ctx)

	var count int64
	require.NoError(t, db.Model(&audit.AuditLog{}).Count(&count).Error)
	require.Equal(t, int64(1), count)
}

func TestSweepExplicitOffKeepsData(t *testing.T) {
	svc, db := newTestService(t)
	ctx := context.Background()
	off := 0
	_, _, err := svc.SaveSettings(ctx, &UpdateRequest{DefaultDays: &off})
	require.NoError(t, err)
	old := time.Now().UTC().Add(-400 * 24 * time.Hour)
	require.NoError(t, db.Create(&audit.AuditLog{Action: "update", ResourceType: "x", CreatedAt: old}).Error)
	svc.Sweep(ctx)
	var count int64
	require.NoError(t, db.Model(&audit.AuditLog{}).Count(&count).Error)
	require.Equal(t, int64(1), count)
}

func TestSweepPurgesExpiredRowsOnly(t *testing.T) {
	svc, db := newTestService(t)
	ctx := context.Background()
	now := time.Now().UTC()
	old := now.Add(-10 * 24 * time.Hour)
	fresh := now.Add(-1 * time.Hour)
	defaultDays := 3
	_, _, err := svc.SaveSettings(ctx, &UpdateRequest{DefaultDays: &defaultDays})
	require.NoError(t, err)

	require.NoError(t, db.Create(&audit.AuditLog{Action: "update", ResourceType: "x", CreatedAt: old}).Error)
	require.NoError(t, db.Create(&audit.AuditLog{Action: "update", ResourceType: "x", CreatedAt: fresh}).Error)
	require.NoError(t, db.Create(&audit.CommandLog{CommandID: "a", Status: audit.CommandStatusSuccess, CreatedAt: old}).Error)
	require.NoError(t, db.Create(&audit.CommandLog{CommandID: "b", Status: audit.CommandStatusRunning, CreatedAt: old}).Error)
	event := &monitor.ProcessEvent{EventType: "crashed", CreatedAt: old}
	require.NoError(t, db.Create(event).Error)
	require.NoError(t, db.Create(&monitoringapp.AlertEventState{EventID: event.ID, Status: monitoringapp.AlertStatusAcknowledged}).Error)
	require.NoError(t, db.Create(&execution.Confirmation{ConfirmationHash: "old", OperationID: "op", IdempotencyKeyHash: "k", RequestHash: "r", RiskLevel: execution.RiskLevelR2, ExpiresAt: now.Add(-48 * time.Hour)}).Error)
	require.NoError(t, db.Create(&execution.Confirmation{ConfirmationHash: "live", OperationID: "op", IdempotencyKeyHash: "k", RequestHash: "r", RiskLevel: execution.RiskLevelR2, ExpiresAt: now.Add(time.Minute)}).Error)

	svc.Sweep(ctx)

	count := func(model any) int64 {
		var n int64
		require.NoError(t, db.Model(model).Count(&n).Error)
		return n
	}
	require.Equal(t, int64(1), count(&audit.AuditLog{}))
	require.Equal(t, int64(1), count(&audit.CommandLog{}))
	require.Equal(t, int64(0), count(&monitor.ProcessEvent{}))
	require.Equal(t, int64(0), count(&monitoringapp.AlertEventState{}))
	require.Equal(t, int64(1), count(&execution.Confirmation{}))

	info, err := svc.GetSettings(ctx)
	require.NoError(t, err)
	for _, item := range info.Domains {
		if item.Key == DomainAuditLogs {
			require.NotNil(t, item.LastRunAt)
			require.Equal(t, int64(1), item.LastDeleted)
		}
	}
}

func TestPurgeNotificationDeliveriesKeepsActiveFiringReceipts(t *testing.T) {
	_, db := newTestService(t)
	require.NoError(t, db.AutoMigrate(&monitoringapp.NotificationDelivery{}, &monitoringapp.RemoteAlertRecord{}))
	ctx := context.Background()
	old := time.Now().UTC().Add(-10 * 24 * time.Hour)
	sent := string(monitoringapp.NotificationDeliveryStatusSent)
	rows := []monitoringapp.NotificationDelivery{
		{SourceKey: "active", ChannelID: 1, EventType: string(monitoringapp.NotificationDeliveryEventTypeFiring), Status: sent, CreatedAt: old},
		{SourceKey: "active", ChannelID: 1, EventType: string(monitoringapp.NotificationDeliveryEventTypeReminder), Status: sent, CreatedAt: old},
		{SourceKey: "done", ChannelID: 1, EventType: string(monitoringapp.NotificationDeliveryEventTypeFiring), Status: sent, CreatedAt: old},
		{SourceKey: "done", ChannelID: 1, EventType: string(monitoringapp.NotificationDeliveryEventTypeResolved), Status: sent, CreatedAt: old},
		{SourceKey: "done", ChannelID: 2, EventType: string(monitoringapp.NotificationDeliveryEventTypeFiring), Status: sent, CreatedAt: old},
		{SourceKey: "done", ChannelID: 3, EventType: string(monitoringapp.NotificationDeliveryEventTypeFiring), Status: string(monitoringapp.NotificationDeliveryStatusFailed), CreatedAt: old},
	}
	for i := range rows {
		require.NoError(t, db.Create(&rows[i]).Error)
	}
	deleted, err := purgeNotificationDeliveries(ctx, db, time.Now().UTC().Add(-3*24*time.Hour), 0)
	require.NoError(t, err)
	require.Equal(t, int64(4), deleted)
	var left []monitoringapp.NotificationDelivery
	require.NoError(t, db.Find(&left).Error)
	require.Len(t, left, 2)
	for _, row := range left {
		require.Equal(t, string(monitoringapp.NotificationDeliveryEventTypeFiring), row.EventType)
		require.True(t, row.SourceKey == "active" || row.ChannelID == 2)
	}
}

func TestPurgeAlertHistoryIncludesInferredResolutions(t *testing.T) {
	_, db := newTestService(t)
	require.NoError(t, db.AutoMigrate(&monitoringapp.RemoteAlertRecord{}, &monitoringapp.SyncAlertEpisode{}))
	ctx := context.Background()
	now := time.Now().UTC()
	old := now.Add(-10 * 24 * time.Hour)
	rows := []monitoringapp.RemoteAlertRecord{
		{Fingerprint: "ended", StartsAt: 1, Status: "firing", EndsAt: old.Unix(), LastReceivedAt: old},
		{Fingerprint: "stale", StartsAt: 2, Status: "firing", LastReceivedAt: old},
		{Fingerprint: "live", StartsAt: 3, Status: "firing", LastReceivedAt: now},
	}
	for i := range rows {
		require.NoError(t, db.Create(&rows[i]).Error)
	}
	deleted, err := purgeAlertHistory(ctx, db, now.Add(-3*24*time.Hour), 0)
	require.NoError(t, err)
	require.Equal(t, int64(2), deleted)
}

func TestPurgeProcessEventsKeepsUnresolvedLocalAlerts(t *testing.T) {
	svc, db := newTestService(t)
	ctx := context.Background()
	old := time.Now().Add(-10 * 24 * time.Hour)
	var events []*monitor.ProcessEvent
	for i := 0; i < purgeChunkSize+3; i++ {
		event := &monitor.ProcessEvent{EventType: "crashed", CreatedAt: old}
		require.NoError(t, db.Create(event).Error)
		events = append(events, event)
	}
	firing := events[0].ID
	svc.SetLocalAlertGuard(func(_ context.Context, batch []monitor.ProcessEvent) (map[uint]struct{}, error) {
		kept := map[uint]struct{}{}
		for _, event := range batch {
			if event.ID == firing {
				kept[event.ID] = struct{}{}
			}
		}
		return kept, nil
	})
	deleted, err := svc.purgeProcessEvents(ctx, db, time.Now().Add(-24*time.Hour), 0)
	require.NoError(t, err)
	require.Equal(t, int64(len(events)-1), deleted)
	var left []monitor.ProcessEvent
	require.NoError(t, db.Find(&left).Error)
	require.Len(t, left, 1)
	require.Equal(t, firing, left[0].ID)
}
