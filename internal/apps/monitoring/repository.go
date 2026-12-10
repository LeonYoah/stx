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
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/LeonYoah/stx/internal/apps/monitor"
	"github.com/LeonYoah/stx/internal/pkg/timex"
)

type AlertEventQueryFilter struct {
	ClusterID  uint
	StartTime  *time.Time
	EndTime    *time.Time
	Page       int
	PageSize   int
	FiringOnly bool
}

type AlertEventSource struct {
	ID          uint                     `json:"id"`
	ClusterID   uint                     `json:"cluster_id"`
	ClusterName string                   `json:"cluster_name"`
	NodeID      uint                     `json:"node_id"`
	HostID      uint                     `json:"host_id"`
	EventType   monitor.ProcessEventType `json:"event_type"`
	PID         int                      `json:"pid"`
	ProcessName string                   `json:"process_name"`
	InstallDir  string                   `json:"install_dir"`
	Role        string                   `json:"role"`
	Details     string                   `json:"details"`
	CreatedAt   time.Time                `json:"created_at"`
	Hostname    string                   `json:"hostname"`
	IP          string                   `json:"ip"`
}

type RemoteAlertClusterStat struct {
	ClusterID     string `json:"cluster_id"`
	ActiveCount   int64  `json:"active_count"`
	CriticalCount int64  `json:"critical_count"`
}

type Repository struct {
	db *gorm.DB
}

func NewRepository(db *gorm.DB) *Repository {
	return &Repository{db: db}
}

func (r *Repository) ListCriticalEvents(ctx context.Context, filter *AlertEventQueryFilter) ([]*AlertEventSource, int64, error) {
	if filter == nil {
		filter = &AlertEventQueryFilter{}
	}

	criticalTypes := alertableProcessEventTypes()
	paged := filter.Page > 0 && filter.PageSize > 0
	var total int64
	if paged {
		countQuery := r.db.WithContext(ctx).
			Table("process_events").
			Where("process_events.event_type IN ?", criticalTypes)

		if filter.ClusterID > 0 {
			countQuery = countQuery.Where("process_events.cluster_id = ?", filter.ClusterID)
		}
		if filter.StartTime != nil {
			countQuery = countQuery.Where("process_events.created_at >= ?", timex.BoundPtr(filter.StartTime))
		}
		if filter.EndTime != nil {
			countQuery = countQuery.Where("process_events.created_at <= ?", timex.BoundPtr(filter.EndTime))
		}
		if filter.FiringOnly {
			countQuery = applyFiringCriticalEventFilter(countQuery)
		}
		if err := countQuery.Count(&total).Error; err != nil {
			return nil, 0, err
		}
	}

	query := r.db.WithContext(ctx).
		Table("process_events").
		Select("process_events.*, hosts.name AS hostname, hosts.ip_address AS ip, clusters.name AS cluster_name").
		Joins("LEFT JOIN hosts ON process_events.host_id = hosts.id").
		Joins("LEFT JOIN clusters ON process_events.cluster_id = clusters.id").
		Where("process_events.event_type IN ?", criticalTypes)

	if filter.ClusterID > 0 {
		query = query.Where("process_events.cluster_id = ?", filter.ClusterID)
	}
	if filter.StartTime != nil {
		query = query.Where("process_events.created_at >= ?", timex.BoundPtr(filter.StartTime))
	}
	if filter.EndTime != nil {
		query = query.Where("process_events.created_at <= ?", timex.BoundPtr(filter.EndTime))
	}
	if filter.FiringOnly {
		query = applyFiringCriticalEventFilter(query)
	}

	if filter.Page > 0 && filter.PageSize > 0 {
		offset := (filter.Page - 1) * filter.PageSize
		query = query.Offset(offset).Limit(filter.PageSize)
	}

	query = query.Order("process_events.created_at DESC")

	var rows []*AlertEventSource
	if err := query.Scan(&rows).Error; err != nil {
		return nil, 0, err
	}

	if !paged {
		total = int64(len(rows))
	}
	return rows, total, nil
}

func applyFiringCriticalEventFilter(query *gorm.DB) *gorm.DB {
	return query.Where(`(
		process_events.event_type IN (?, ?, ?) AND NOT EXISTS (
			SELECT 1 FROM process_events recovery
			WHERE recovery.node_id = process_events.node_id
				AND recovery.event_type IN (?, ?, ?)
				AND recovery.created_at > process_events.created_at
		)
	) OR (
		process_events.event_type = ? AND process_events.node_id <> 0 AND NOT EXISTS (
			SELECT 1 FROM process_events recovery
			WHERE recovery.node_id = process_events.node_id
				AND recovery.event_type = ?
				AND recovery.created_at > process_events.created_at
		)
	) OR (
		process_events.event_type = ? AND process_events.node_id = 0 AND process_events.process_name <> '' AND NOT EXISTS (
			SELECT 1 FROM process_events recovery
			WHERE recovery.cluster_id = process_events.cluster_id
				AND recovery.node_id = 0
				AND TRIM(recovery.process_name) = TRIM(process_events.process_name)
				AND recovery.event_type = ?
				AND recovery.created_at > process_events.created_at
		)
	) OR (
		process_events.event_type = ? AND NOT EXISTS (
			SELECT 1 FROM process_events recovery
			WHERE recovery.cluster_id = process_events.cluster_id
				AND recovery.node_id = process_events.node_id
				AND recovery.host_id = process_events.host_id
				AND recovery.event_type = ?
				AND recovery.created_at > process_events.created_at
		)
	) OR (
		process_events.event_type = ? AND NOT EXISTS (
			SELECT 1 FROM process_events recovery
			WHERE recovery.cluster_id = process_events.cluster_id
				AND recovery.node_id = process_events.node_id
				AND recovery.host_id = process_events.host_id
				AND recovery.event_type = ?
				AND recovery.created_at > process_events.created_at
		)
	) OR (
		process_events.event_type = ? AND NOT EXISTS (
			SELECT 1 FROM process_events recovery
			WHERE recovery.cluster_id = process_events.cluster_id
				AND recovery.node_id = process_events.node_id
				AND recovery.host_id = process_events.host_id
				AND recovery.event_type = ?
				AND recovery.created_at > process_events.created_at
		)
	)`,
		monitor.EventTypeCrashed, monitor.EventTypeRestartFailed, monitor.EventTypeRestartLimitReached,
		monitor.EventTypeStarted, monitor.EventTypeRestarted, monitor.EventTypeNodeRecovered,
		monitor.EventTypeNodeOffline, monitor.EventTypeNodeRecovered,
		monitor.EventTypeNodeOffline, monitor.EventTypeNodeRecovered,
		monitor.EventTypeAgentOffline, monitor.EventTypeAgentRecovered,
		monitor.EventTypeMasterUnavailable, monitor.EventTypeMasterRecovered,
		monitor.EventTypeWorkerInsufficient, monitor.EventTypeWorkerRecovered,
	)
}

func (r *Repository) GetEventStateByEventID(ctx context.Context, eventID uint) (*AlertEventState, error) {
	var state AlertEventState
	err := r.db.WithContext(ctx).Where("event_id = ?", eventID).First(&state).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &state, nil
}

func (r *Repository) SaveEventState(ctx context.Context, state *AlertEventState) error {
	if state == nil {
		return nil
	}
	row := *state
	row.UpdatedAt = timex.Now()
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "event_id"}},
		DoUpdates: clause.Assignments(map[string]interface{}{
			"cluster_id":      row.ClusterID,
			"status":          row.Status,
			"acknowledged_by": row.AcknowledgedBy,
			"acknowledged_at": row.AcknowledgedAt,
			"silenced_by":     row.SilencedBy,
			"silenced_until":  row.SilencedUntil,
			"note":            row.Note,
			"updated_at":      row.UpdatedAt,
		}),
	}).Create(&row).Error
}

func (r *Repository) ListEventStatesByEventIDs(ctx context.Context, eventIDs []uint) (map[uint]*AlertEventState, error) {
	result := make(map[uint]*AlertEventState)
	if len(eventIDs) == 0 {
		return result, nil
	}

	for start := 0; start < len(eventIDs); start += 500 {
		end := start + 500
		if end > len(eventIDs) {
			end = len(eventIDs)
		}
		var states []*AlertEventState
		if err := r.db.WithContext(ctx).
			Where("event_id IN ?", eventIDs[start:end]).
			Find(&states).Error; err != nil {
			return nil, err
		}
		for _, s := range states {
			result[s.EventID] = s
		}
	}
	return result, nil
}

func (r *Repository) ListNotificationChannels(ctx context.Context) ([]*NotificationChannel, error) {
	var channels []*NotificationChannel
	if err := r.db.WithContext(ctx).
		Order("id DESC").
		Find(&channels).Error; err != nil {
		return nil, err
	}
	for _, channel := range channels {
		if err := decryptNotificationChannelSecrets(channel); err != nil {
			return nil, err
		}
	}
	return channels, nil
}

func (r *Repository) GetNotificationChannelByID(ctx context.Context, id uint) (*NotificationChannel, error) {
	var channel NotificationChannel
	if err := r.db.WithContext(ctx).First(&channel, id).Error; err != nil {
		return nil, err
	}
	if err := decryptNotificationChannelSecrets(&channel); err != nil {
		return nil, err
	}
	return &channel, nil
}

func (r *Repository) CreateNotificationChannel(ctx context.Context, channel *NotificationChannel) error {
	return r.db.WithContext(ctx).Select("*").Create(channel).Error
}

func (r *Repository) SaveNotificationChannel(ctx context.Context, channel *NotificationChannel) error {
	return r.db.WithContext(ctx).Save(channel).Error
}

func (r *Repository) DeleteNotificationChannel(ctx context.Context, id uint) error {
	return r.db.WithContext(ctx).Delete(&NotificationChannel{}, id).Error
}

func (r *Repository) UpsertRemoteAlert(ctx context.Context, record *RemoteAlertRecord) error {
	if record == nil {
		return nil
	}
	return r.db.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns: []clause.Column{
				{Name: "fingerprint"},
				{Name: "starts_at"},
			},
			DoUpdates: clause.Assignments(map[string]interface{}{
				"status":           record.Status,
				"receiver":         record.Receiver,
				"alert_name":       record.AlertName,
				"severity":         record.Severity,
				"cluster_id":       record.ClusterID,
				"cluster_name":     record.ClusterName,
				"env":              record.Env,
				"generator_url":    record.GeneratorURL,
				"summary":          record.Summary,
				"description":      record.Description,
				"labels_json":      record.LabelsJSON,
				"annotations_json": record.AnnotationsJSON,
				"ends_at":          record.EndsAt,
				"resolved_at":      record.ResolvedAt,
				"last_received_at": record.LastReceivedAt,
				"updated_at":       timex.Now(),
			}),
		}).
		Create(record).Error
}

func (r *Repository) ListRemoteAlerts(ctx context.Context, filter *RemoteAlertFilter) ([]*RemoteAlertRecord, int64, error) {
	if filter == nil {
		filter = &RemoteAlertFilter{}
	}

	query := r.db.WithContext(ctx).Model(&RemoteAlertRecord{})
	if filter.ClusterID != "" {
		query = query.Where("cluster_id = ?", filter.ClusterID)
	}
	if filter.Status != "" {
		query = query.Where("status = ?", strings.ToLower(strings.TrimSpace(filter.Status)))
	}
	if filter.StartTime != nil {
		query = query.Where("starts_at >= ?", filter.StartTime.Unix())
	}
	if filter.EndTime != nil {
		query = query.Where("starts_at <= ?", filter.EndTime.Unix())
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if total == 0 {
		return []*RemoteAlertRecord{}, 0, nil
	}

	if filter.Page > 0 && filter.PageSize > 0 {
		offset := (filter.Page - 1) * filter.PageSize
		query = query.Offset(offset).Limit(filter.PageSize)
	}

	var rows []*RemoteAlertRecord
	if err := query.Order("starts_at DESC").Order("id DESC").Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	return rows, total, nil
}

func (r *Repository) ListUnresolvedRemoteAlerts(ctx context.Context, clusterIDs []string) ([]*RemoteAlertRecord, error) {
	if len(clusterIDs) == 0 {
		return nil, nil
	}
	var rows []*RemoteAlertRecord
	err := r.db.WithContext(ctx).Model(&RemoteAlertRecord{}).
		Select("cluster_id", "severity", "fingerprint", "starts_at").
		Where("cluster_id IN ?", clusterIDs).
		Where("status <> ?", "resolved").
		Find(&rows).Error
	return rows, err
}

func (r *Repository) ResolveStaleRemoteAlertsByFingerprint(ctx context.Context, fingerprint string, keepStartsAt int64, resolvedAt time.Time) error {
	fingerprint = strings.TrimSpace(fingerprint)
	if fingerprint == "" {
		return nil
	}
	return r.db.WithContext(ctx).Model(&RemoteAlertRecord{}).
		Where("fingerprint = ?", fingerprint).
		Where("starts_at <> ?", keepStartsAt).
		Where("status <> ?", "resolved").
		Updates(map[string]interface{}{
			"status":      "resolved",
			"resolved_at": resolvedAt.UTC(),
			"ends_at":     resolvedAt.Unix(),
			"updated_at":  timex.Now(),
		}).Error
}
