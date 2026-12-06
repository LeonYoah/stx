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
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/LeonYoah/stx/internal/pkg/timex"
)

type Repository struct {
	db *gorm.DB
}

func NewRepository(db *gorm.DB) *Repository {
	return &Repository{db: db}
}

func (r *Repository) CreateConfig(ctx context.Context, config *MonitorConfig) error {
	return r.db.WithContext(ctx).Create(config).Error
}

func (r *Repository) GetConfigByClusterID(ctx context.Context, clusterID uint) (*MonitorConfig, error) {
	var config MonitorConfig
	err := r.db.WithContext(ctx).Where("cluster_id = ?", clusterID).First(&config).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrConfigNotFound
		}
		return nil, err
	}
	return &config, nil
}

func (r *Repository) UpdateConfig(ctx context.Context, config *MonitorConfig) error {
	return r.db.WithContext(ctx).Save(config).Error
}

func (r *Repository) UpdateConfigLastSyncAt(ctx context.Context, clusterID uint, syncedAt time.Time) error {
	result := r.db.WithContext(ctx).Model(&MonitorConfig{}).
		Where("cluster_id = ?", clusterID).
		Update("last_sync_at", syncedAt.UTC())
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrConfigNotFound
	}
	return nil
}

func (r *Repository) DeleteConfigByClusterID(ctx context.Context, clusterID uint) error {
	return r.db.WithContext(ctx).Where("cluster_id = ?", clusterID).Delete(&MonitorConfig{}).Error
}

func (r *Repository) GetClusterInfraType(ctx context.Context, clusterID uint) (string, bool) {
	if r == nil || r.db == nil || clusterID == 0 {
		return "", false
	}
	var row struct {
		InfraType string `gorm:"column:infra_type"`
	}
	if err := r.db.WithContext(ctx).Table("clusters").Select("infra_type").Where("id = ?", clusterID).Take(&row).Error; err != nil {
		return "", false
	}
	return row.InfraType, true
}

func (r *Repository) CreateEvent(ctx context.Context, event *ProcessEvent) error {
	return r.db.WithContext(ctx).Create(event).Error
}

func (r *Repository) GetEventByID(ctx context.Context, id uint) (*ProcessEvent, error) {
	var event ProcessEvent
	err := r.db.WithContext(ctx).First(&event, id).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrEventNotFound
		}
		return nil, err
	}
	return &event, nil
}

func (r *Repository) ListEvents(ctx context.Context, filter *ProcessEventFilter) ([]*ProcessEvent, int64, error) {
	var events []*ProcessEvent
	var total int64

	query := r.db.WithContext(ctx).Model(&ProcessEvent{})

	if filter.ClusterID > 0 {
		query = query.Where("cluster_id = ?", filter.ClusterID)
	}
	if filter.NodeID > 0 {
		query = query.Where("node_id = ?", filter.NodeID)
	}
	if filter.HostID > 0 {
		query = query.Where("host_id = ?", filter.HostID)
	}
	if filter.EventType != "" {
		query = query.Where("event_type = ?", filter.EventType)
	}
	if filter.StartTime != nil {
		query = query.Where("created_at >= ?", timex.BoundPtr(filter.StartTime))
	}
	if filter.EndTime != nil {
		query = query.Where("created_at <= ?", timex.BoundPtr(filter.EndTime))
	}

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	if filter.Page > 0 && filter.PageSize > 0 {
		offset := (filter.Page - 1) * filter.PageSize
		query = query.Offset(offset).Limit(filter.PageSize)
	}

	query = query.Order("created_at DESC")

	if err := query.Find(&events).Error; err != nil {
		return nil, 0, err
	}

	return events, total, nil
}

func (r *Repository) ListEventsWithHost(ctx context.Context, filter *ProcessEventFilter) ([]*ProcessEventWithHost, int64, error) {
	var total int64

	countQuery := r.db.WithContext(ctx).Model(&ProcessEvent{})
	if filter.ClusterID > 0 {
		countQuery = countQuery.Where("cluster_id = ?", filter.ClusterID)
	}
	if filter.NodeID > 0 {
		countQuery = countQuery.Where("node_id = ?", filter.NodeID)
	}
	if filter.HostID > 0 {
		countQuery = countQuery.Where("host_id = ?", filter.HostID)
	}
	if filter.EventType != "" {
		countQuery = countQuery.Where("event_type = ?", filter.EventType)
	}
	if filter.StartTime != nil {
		countQuery = countQuery.Where("created_at >= ?", timex.BoundPtr(filter.StartTime))
	}
	if filter.EndTime != nil {
		countQuery = countQuery.Where("created_at <= ?", timex.BoundPtr(filter.EndTime))
	}
	if err := countQuery.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	query := r.db.WithContext(ctx).
		Table("process_events").
		Select("process_events.*, COALESCE(hosts.name, clusters.name) as hostname, hosts.ip_address as ip").
		Joins("LEFT JOIN hosts ON process_events.host_id = hosts.id").
		Joins("LEFT JOIN clusters ON process_events.cluster_id = clusters.id")

	if filter.ClusterID > 0 {
		query = query.Where("process_events.cluster_id = ?", filter.ClusterID)
	}
	if filter.NodeID > 0 {
		query = query.Where("process_events.node_id = ?", filter.NodeID)
	}
	if filter.HostID > 0 {
		query = query.Where("process_events.host_id = ?", filter.HostID)
	}
	if filter.EventType != "" {
		query = query.Where("process_events.event_type = ?", filter.EventType)
	}
	if filter.StartTime != nil {
		query = query.Where("process_events.created_at >= ?", timex.BoundPtr(filter.StartTime))
	}
	if filter.EndTime != nil {
		query = query.Where("process_events.created_at <= ?", timex.BoundPtr(filter.EndTime))
	}

	if filter.Page > 0 && filter.PageSize > 0 {
		offset := (filter.Page - 1) * filter.PageSize
		query = query.Offset(offset).Limit(filter.PageSize)
	}

	query = query.Order("process_events.created_at DESC")

	var events []*ProcessEventWithHost
	if err := query.Scan(&events).Error; err != nil {
		return nil, 0, err
	}

	return events, total, nil
}

func (r *Repository) ListEventsByClusterID(ctx context.Context, clusterID uint, limit int) ([]*ProcessEvent, error) {
	var events []*ProcessEvent
	query := r.db.WithContext(ctx).Where("cluster_id = ?", clusterID).Order("created_at DESC")
	if limit > 0 {
		query = query.Limit(limit)
	}
	if err := query.Find(&events).Error; err != nil {
		return nil, err
	}
	return events, nil
}

func (r *Repository) DeleteEventsByClusterID(ctx context.Context, clusterID uint) error {
	return r.db.WithContext(ctx).Where("cluster_id = ?", clusterID).Delete(&ProcessEvent{}).Error
}

func (r *Repository) GetLatestEventByNodeID(ctx context.Context, nodeID uint) (*ProcessEvent, error) {
	var event ProcessEvent
	err := r.db.WithContext(ctx).Where("node_id = ?", nodeID).Order("created_at DESC, id DESC").Take(&event).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &event, nil
}

func (r *Repository) GetLatestEventByNodeIDAndTypes(ctx context.Context, nodeID uint, eventTypes []ProcessEventType) (*ProcessEvent, error) {
	if nodeID == 0 || len(eventTypes) == 0 {
		return nil, nil
	}

	var event ProcessEvent
	err := r.db.WithContext(ctx).
		Where("node_id = ? AND event_type IN ?", nodeID, eventTypes).
		Order("created_at DESC, id DESC").
		Take(&event).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &event, nil
}

func (r *Repository) HasNodeEventAfter(ctx context.Context, nodeID uint, after time.Time, eventTypes []ProcessEventType) (bool, *ProcessEvent, error) {
	if nodeID == 0 || len(eventTypes) == 0 {
		return false, nil, nil
	}

	var event ProcessEvent
	err := r.db.WithContext(ctx).
		Where("node_id = ? AND event_type IN ? AND created_at > ?", nodeID, eventTypes, timex.Bound(after)).
		Order("created_at ASC, id ASC").
		Take(&event).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, nil, nil
		}
		return false, nil, err
	}
	return true, &event, nil
}

func (r *Repository) ListNodeEventsAfter(ctx context.Context, nodeIDs []uint, after time.Time, eventTypes []ProcessEventType) ([]ProcessEvent, error) {
	if len(nodeIDs) == 0 || len(eventTypes) == 0 {
		return nil, nil
	}
	var events []ProcessEvent
	for start := 0; start < len(nodeIDs); start += 500 {
		end := start + 500
		if end > len(nodeIDs) {
			end = len(nodeIDs)
		}
		var batch []ProcessEvent
		if err := r.db.WithContext(ctx).
			Where("node_id IN ? AND event_type IN ? AND created_at > ?", nodeIDs[start:end], eventTypes, timex.Bound(after)).
			Order("created_at ASC").
			Find(&batch).Error; err != nil {
			return nil, err
		}
		events = append(events, batch...)
	}
	return events, nil
}

func (r *Repository) GetLatestEventBySubject(ctx context.Context, clusterID, nodeID, hostID uint, eventTypes []ProcessEventType) (*ProcessEvent, error) {
	if clusterID == 0 || len(eventTypes) == 0 {
		return nil, nil
	}
	var event ProcessEvent
	err := r.db.WithContext(ctx).
		Where("cluster_id = ? AND node_id = ? AND host_id = ? AND event_type IN ?", clusterID, nodeID, hostID, eventTypes).
		Order("created_at DESC, id DESC").
		Take(&event).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &event, nil
}

func (r *Repository) GetLatestEventBySubjectWithProcess(ctx context.Context, clusterID, nodeID, hostID uint, processName string, eventTypes []ProcessEventType) (*ProcessEvent, error) {
	trimmed := strings.TrimSpace(processName)
	if trimmed == "" {
		return r.GetLatestEventBySubject(ctx, clusterID, nodeID, hostID, eventTypes)
	}
	if clusterID == 0 || len(eventTypes) == 0 {
		return nil, nil
	}
	var event ProcessEvent
	err := r.db.WithContext(ctx).
		Where("cluster_id = ? AND node_id = ? AND host_id = ? AND process_name = ? AND event_type IN ?", clusterID, nodeID, hostID, trimmed, eventTypes).
		Order("created_at DESC, id DESC").
		Take(&event).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &event, nil
}

func (r *Repository) ListLatestEventsByTypes(ctx context.Context, clusterID uint, eventTypes []ProcessEventType) ([]ProcessEvent, error) {
	if clusterID == 0 || len(eventTypes) == 0 {
		return nil, nil
	}
	var ids []uint
	if err := r.db.WithContext(ctx).Raw(`
		SELECT id
		FROM (
			SELECT id, ROW_NUMBER() OVER (
				PARTITION BY cluster_id, node_id, host_id, process_name, event_type
				ORDER BY created_at DESC, id DESC
			) AS ranking
			FROM process_events
			WHERE cluster_id = ? AND event_type IN ?
		) ranked
		WHERE ranking = 1`, clusterID, eventTypes).Scan(&ids).Error; err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, nil
	}
	events := make([]ProcessEvent, 0, len(ids))
	for start := 0; start < len(ids); start += 500 {
		end := min(start+500, len(ids))
		var batch []ProcessEvent
		if err := r.db.WithContext(ctx).Where("id IN ?", ids[start:end]).Find(&batch).Error; err != nil {
			return nil, err
		}
		events = append(events, batch...)
	}
	return events, nil
}

func (r *Repository) ListClusterEventsAfter(ctx context.Context, clusterIDs []uint, after time.Time, eventTypes []ProcessEventType) ([]ProcessEvent, error) {
	if len(clusterIDs) == 0 || len(eventTypes) == 0 {
		return nil, nil
	}
	var events []ProcessEvent
	for start := 0; start < len(clusterIDs); start += 500 {
		end := start + 500
		if end > len(clusterIDs) {
			end = len(clusterIDs)
		}
		var batch []ProcessEvent
		if err := r.db.WithContext(ctx).
			Where("cluster_id IN ? AND event_type IN ? AND created_at > ?", clusterIDs[start:end], eventTypes, timex.Bound(after)).
			Order("created_at ASC").
			Find(&batch).Error; err != nil {
			return nil, err
		}
		events = append(events, batch...)
	}
	return events, nil
}

func (r *Repository) CountEventsByType(ctx context.Context, clusterID uint, eventType ProcessEventType, since *time.Time) (int64, error) {
	var count int64
	query := r.db.WithContext(ctx).Model(&ProcessEvent{}).Where("cluster_id = ? AND event_type = ?", clusterID, eventType)
	if since != nil {
		query = query.Where("created_at >= ?", timex.BoundPtr(since))
	}
	if err := query.Count(&count).Error; err != nil {
		return 0, err
	}
	return count, nil
}

func (r *Repository) CountEventsGroupedByType(ctx context.Context, clusterID uint, eventTypes []ProcessEventType, since *time.Time) (map[ProcessEventType]int64, error) {
	stats := make(map[ProcessEventType]int64, len(eventTypes))
	for _, et := range eventTypes {
		stats[et] = 0
	}
	if len(eventTypes) == 0 {
		return stats, nil
	}
	type row struct {
		EventType ProcessEventType
		Total     int64
	}
	query := r.db.WithContext(ctx).Model(&ProcessEvent{}).
		Select("event_type, COUNT(*) AS total").
		Where("cluster_id = ? AND event_type IN ?", clusterID, eventTypes)
	if since != nil {
		query = query.Where("created_at >= ?", timex.BoundPtr(since))
	}
	var rows []row
	if err := query.Group("event_type").Scan(&rows).Error; err != nil {
		return nil, err
	}
	for _, item := range rows {
		stats[item.EventType] = item.Total
	}
	return stats, nil
}
