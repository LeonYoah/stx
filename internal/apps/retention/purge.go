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
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/LeonYoah/stx/internal/apps/audit"
	"github.com/LeonYoah/stx/internal/apps/diagnostics"
	"github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/apps/monitor"
	monitoringapp "github.com/LeonYoah/stx/internal/apps/monitoring"
	"github.com/LeonYoah/stx/internal/pkg/timex"
)

const (
	purgeChunkSize            = 500
	remoteAlertStaleThreshold = time.Hour
)

type purgeFunc func(ctx context.Context, db *gorm.DB, cutoff time.Time, limit int) (int64, error)

var purgers = map[string]purgeFunc{
	DomainAuditLogs:              purgeAuditLogs,
	DomainCommandLogs:            purgeCommandLogs,
	DomainAlertHistory:           purgeAlertHistory,
	DomainNotificationDeliveries: purgeNotificationDeliveries,
	DomainErrorDiagnostics:       purgeErrorDiagnostics,
}

func deleteInChunks(ctx context.Context, db *gorm.DB, model any, limit int, scope func(*gorm.DB) *gorm.DB, beforeDelete func(tx *gorm.DB, ids []uint64) error) (int64, error) {
	return deleteInChunksWithRecheck(ctx, db, model, limit, scope, beforeDelete, false)
}

func deleteInChunksWithRecheck(ctx context.Context, db *gorm.DB, model any, limit int, scope func(*gorm.DB) *gorm.DB, beforeDelete func(tx *gorm.DB, ids []uint64) error, recheck bool) (int64, error) {
	var total int64
	var lastID uint64
	for limit <= 0 || total < int64(limit) {
		size := purgeChunkSize
		if limit > 0 && int64(size) > int64(limit)-total {
			size = int(int64(limit) - total)
		}
		var ids []uint64
		if err := scope(db.WithContext(ctx).Model(model)).Where("id > ?", lastID).Order("id ASC").Limit(size).Pluck("id", &ids).Error; err != nil {
			return total, err
		}
		if len(ids) == 0 {
			break
		}
		lastID = ids[len(ids)-1]
		err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if beforeDelete != nil {
				if err := beforeDelete(tx, ids); err != nil {
					return err
				}
			}
			deleteQuery := tx.Where("id IN ?", ids)
			if recheck {
				deleteQuery = scope(deleteQuery)
			}
			result := deleteQuery.Delete(model)
			if result.Error != nil {
				return result.Error
			}
			total += result.RowsAffected
			return nil
		})
		if err != nil {
			return total, err
		}
		if len(ids) < size {
			break
		}
	}
	return total, nil
}

func purgeAuditLogs(ctx context.Context, db *gorm.DB, cutoff time.Time, limit int) (int64, error) {
	bound := timex.Bound(cutoff)
	deleted, err := deleteInChunks(ctx, db, &audit.AuditLog{}, limit, func(q *gorm.DB) *gorm.DB {
		return q.Where("created_at < ?", bound)
	}, nil)
	if err != nil {
		return deleted, fmt.Errorf("purge audit logs: %w", err)
	}
	finished := []execution.Status{
		execution.StatusCancelled,
		execution.StatusSucceeded,
		execution.StatusFailed,
		execution.StatusTimedOut,
	}
	executions, err := deleteInChunks(ctx, db, &execution.Execution{}, limit, func(q *gorm.DB) *gorm.DB {
		return q.Where("status IN ?", finished).Where("finished_at IS NOT NULL AND finished_at < ?", bound)
	}, nil)
	if err != nil {
		return deleted + executions, fmt.Errorf("purge executions: %w", err)
	}
	return deleted + executions, nil
}

func purgeCommandLogs(ctx context.Context, db *gorm.DB, cutoff time.Time, limit int) (int64, error) {
	active := []audit.CommandStatus{audit.CommandStatusPending, audit.CommandStatusRunning}
	return deleteInChunks(ctx, db, &audit.CommandLog{}, limit, func(q *gorm.DB) *gorm.DB {
		return q.Where("created_at < ?", timex.Bound(cutoff)).Where("status NOT IN ?", active)
	}, nil)
}

func purgeAlertHistory(ctx context.Context, db *gorm.DB, cutoff time.Time, limit int) (int64, error) {
	bound := timex.Bound(cutoff)
	staleBound := timex.Bound(cutoff.Add(-remoteAlertStaleThreshold))
	remote, err := deleteInChunks(ctx, db, &monitoringapp.RemoteAlertRecord{}, limit, func(q *gorm.DB) *gorm.DB {
		return q.Where(
			"(status = ? AND resolved_at IS NOT NULL AND resolved_at < ?) OR (status <> ? AND ends_at > 0 AND ends_at < ?) OR (status <> ? AND ends_at = 0 AND last_received_at < ?)",
			"resolved", bound, "resolved", cutoff.Unix(), "resolved", staleBound,
		)
	}, func(tx *gorm.DB, ids []uint64) error {
		var rows []monitoringapp.RemoteAlertRecord
		if err := tx.Select("fingerprint", "starts_at").Where("id IN ?", ids).Find(&rows).Error; err != nil {
			return err
		}
		keys := make([]string, 0, len(rows))
		for _, row := range rows {
			keys = append(keys, fmt.Sprintf("remote:%s:%d", row.Fingerprint, row.StartsAt))
		}
		return deleteAlertStates(tx, keys)
	})
	if err != nil {
		return remote, fmt.Errorf("purge remote alerts: %w", err)
	}
	episodes, err := deleteInChunks(ctx, db, &monitoringapp.SyncAlertEpisode{}, limit, func(q *gorm.DB) *gorm.DB {
		return q.Where("status = ?", monitoringapp.SyncAlertEpisodeResolved).Where("resolved_at IS NOT NULL AND resolved_at < ?", bound)
	}, func(tx *gorm.DB, ids []uint64) error {
		keys := make([]string, 0, len(ids))
		for _, id := range ids {
			keys = append(keys, fmt.Sprintf("sync:episode:%d", id))
		}
		return deleteAlertStates(tx, keys)
	})
	if err != nil {
		return remote + episodes, fmt.Errorf("purge sync alert episodes: %w", err)
	}
	return remote + episodes, nil
}

func deleteAlertStates(tx *gorm.DB, sourceKeys []string) error {
	if len(sourceKeys) == 0 {
		return nil
	}
	return tx.Where("source_key IN ?", sourceKeys).Delete(&monitoringapp.AlertState{}).Error
}

func purgeNotificationDeliveries(ctx context.Context, db *gorm.DB, cutoff time.Time, limit int) (int64, error) {
	finished := []monitoringapp.NotificationDeliveryStatus{
		monitoringapp.NotificationDeliveryStatusSent,
		monitoringapp.NotificationDeliveryStatusFailed,
		monitoringapp.NotificationDeliveryStatusCanceled,
		monitoringapp.NotificationDeliveryStatusExhausted,
	}
	deliveryTable := (monitoringapp.NotificationDelivery{}).TableName()
	stateTable := (monitoringapp.AlertState{}).TableName()
	receiptStillNeeded := fmt.Sprintf(
		"event_type = ? AND NOT EXISTS (SELECT 1 FROM %[1]s s WHERE s.source_key = %[2]s.source_key AND s.handling_status = ?) AND NOT EXISTS (SELECT 1 FROM %[2]s r WHERE r.source_key = %[2]s.source_key AND r.channel_id = %[2]s.channel_id AND r.event_type = ?) AND (status = ? OR NOT EXISTS (SELECT 1 FROM %[2]s a WHERE a.source_key = %[2]s.source_key AND a.event_type = ?))",
		stateTable, deliveryTable,
	)
	return deleteInChunks(ctx, db, &monitoringapp.NotificationDelivery{}, limit, func(q *gorm.DB) *gorm.DB {
		return q.Where("created_at < ?", timex.Bound(cutoff)).Where("status IN ?", finished).
			Where("NOT ("+receiptStillNeeded+")",
				monitoringapp.NotificationDeliveryEventTypeFiring,
				monitoringapp.AlertHandlingStatusClosed,
				monitoringapp.NotificationDeliveryEventTypeResolved,
				monitoringapp.NotificationDeliveryStatusSent,
				monitoringapp.NotificationDeliveryEventTypeResolved)
	}, nil)
}

func purgeErrorDiagnostics(ctx context.Context, db *gorm.DB, cutoff time.Time, limit int) (int64, error) {
	bound := timex.Bound(cutoff)
	events, err := deleteInChunks(ctx, db, &diagnostics.SeatunnelErrorEvent{}, limit, func(q *gorm.DB) *gorm.DB {
		return q.Where("occurred_at < ?", bound)
	}, nil)
	if err != nil {
		return events, fmt.Errorf("purge error events: %w", err)
	}
	eventTable := (&diagnostics.SeatunnelErrorEvent{}).TableName()
	groups, err := deleteInChunksWithRecheck(ctx, db, &diagnostics.SeatunnelErrorGroup{}, limit, func(q *gorm.DB) *gorm.DB {
		return q.Where("last_seen_at < ?", bound).
			Where(fmt.Sprintf("NOT EXISTS (SELECT 1 FROM %s e WHERE e.error_group_id = %s.id)", eventTable, (&diagnostics.SeatunnelErrorGroup{}).TableName()))
	}, nil, true)
	if err != nil {
		return events + groups, fmt.Errorf("purge error groups: %w", err)
	}
	return events + groups, nil
}

func (s *Service) purgeProcessEvents(ctx context.Context, db *gorm.DB, cutoff time.Time, limit int) (int64, error) {
	var total int64
	var lastID uint
	for limit <= 0 || total < int64(limit) {
		var events []monitor.ProcessEvent
		if err := db.WithContext(ctx).Where("created_at < ? AND id > ?", timex.Bound(cutoff), lastID).
			Order("id ASC").Limit(purgeChunkSize).Find(&events).Error; err != nil {
			return total, err
		}
		if len(events) == 0 {
			break
		}
		lastID = events[len(events)-1].ID
		protected := map[uint]struct{}{}
		if s.unresolvedLocalAlerts != nil {
			unresolved, err := s.unresolvedLocalAlerts(ctx, events)
			if err != nil {
				return total, err
			}
			protected = unresolved
		}
		ids := make([]uint64, 0, len(events))
		for _, event := range events {
			if _, keep := protected[event.ID]; keep {
				continue
			}
			if limit > 0 && total+int64(len(ids)) >= int64(limit) {
				break
			}
			ids = append(ids, uint64(event.ID))
		}
		if len(ids) > 0 {
			err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
				if err := tx.Where("event_id IN ?", ids).Delete(&monitoringapp.AlertEventState{}).Error; err != nil {
					return err
				}
				keys := make([]string, 0, len(ids))
				for _, id := range ids {
					keys = append(keys, fmt.Sprintf("local:event:%d", id))
				}
				if err := deleteAlertStates(tx, keys); err != nil {
					return err
				}
				result := tx.Where("id IN ?", ids).Delete(&monitor.ProcessEvent{})
				if result.Error != nil {
					return result.Error
				}
				total += result.RowsAffected
				return nil
			})
			if err != nil {
				return total, err
			}
		}
		if len(events) < purgeChunkSize {
			break
		}
	}
	return total, nil
}

func purgeExpiredConfirmations(ctx context.Context, db *gorm.DB, cutoff time.Time) (int64, error) {
	return deleteInChunks(ctx, db, &execution.Confirmation{}, sweepDomainLimit, func(q *gorm.DB) *gorm.DB {
		return q.Where("expires_at < ?", timex.Bound(cutoff))
	}, nil)
}
