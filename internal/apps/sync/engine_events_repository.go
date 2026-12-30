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

package sync

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (r *Repository) GetEngineEventChannel(ctx context.Context, clusterID uint) (*EngineEventChannel, error) {
	var channel EngineEventChannel
	if err := r.db.WithContext(ctx).First(&channel, "cluster_id = ?", clusterID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrEventChannelNotFound
		}
		return nil, err
	}
	return &channel, nil
}

func (r *Repository) ListEngineEventChannels(ctx context.Context) ([]*EngineEventChannel, error) {
	var channels []*EngineEventChannel
	if err := r.db.WithContext(ctx).Order("cluster_id ASC").Find(&channels).Error; err != nil {
		return nil, err
	}
	return channels, nil
}

func (r *Repository) SaveEngineEventChannel(ctx context.Context, channel *EngineEventChannel) error {
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "cluster_id"}},
		UpdateAll: true,
	}).Create(channel).Error
}

func (r *Repository) UpdateEngineEventChannelStats(ctx context.Context, clusterID uint, counters map[string]int64, fields map[string]any) error {
	updates := map[string]any{}
	for column, delta := range counters {
		if delta == 0 {
			continue
		}
		updates[column] = gorm.Expr(column+" + ?", delta)
	}
	for column, value := range fields {
		updates[column] = value
	}
	if len(updates) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Model(&EngineEventChannel{}).Where("cluster_id = ?", clusterID).Updates(updates).Error
}

func (r *Repository) ExistingEngineEventDedupeKeys(ctx context.Context, keys []string) (map[string]bool, error) {
	existing := map[string]bool{}
	for start := 0; start < len(keys); start += 500 {
		end := start + 500
		if end > len(keys) {
			end = len(keys)
		}
		var found []string
		if err := r.db.WithContext(ctx).Model(&EngineEvent{}).Where("dedupe_key IN ?", keys[start:end]).Pluck("dedupe_key", &found).Error; err != nil {
			return nil, err
		}
		for _, key := range found {
			existing[key] = true
		}
	}
	return existing, nil
}

func (r *Repository) BumpEngineEventDelayIfGreater(ctx context.Context, events []*EngineEvent) (int, error) {
	updated := 0
	for _, event := range events {
		if event == nil || event.EventType != EngineEventTypeMessageDelayed || event.DedupeKey == "" {
			continue
		}
		newDelay := int64Field(event.Payload, "delay_ms")
		if newDelay <= 0 {
			continue
		}
		var existing EngineEvent
		if err := r.db.WithContext(ctx).Where("dedupe_key = ?", event.DedupeKey).First(&existing).Error; err != nil {
			if err == gorm.ErrRecordNotFound {
				continue
			}
			return updated, err
		}
		oldDelay := int64Field(existing.Payload, "delay_ms")
		if newDelay <= oldDelay {
			continue
		}
		payload := existing.Payload
		if payload == nil {
			payload = JSONMap{}
		}
		payload["delay_ms"] = newDelay
		if err := r.db.WithContext(ctx).Model(&existing).Update("payload", payload).Error; err != nil {
			return updated, err
		}
		updated++
	}
	return updated, nil
}

func (r *Repository) InsertEngineEventsIgnoreDuplicates(ctx context.Context, events []*EngineEvent) error {
	if len(events) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "dedupe_key"}},
		DoNothing: true,
	}).CreateInBatches(events, 200).Error
}

func (r *Repository) ListEngineEventsByJob(ctx context.Context, jobInstanceID uint, eventTypes []string, page, size int) ([]*EngineEvent, int64, error) {
	query := r.db.WithContext(ctx).Model(&EngineEvent{}).Where("job_instance_id = ?", jobInstanceID)
	if len(eventTypes) > 0 {
		query = query.Where("event_type IN ?", eventTypes)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if page <= 0 {
		page = 1
	}
	if size <= 0 {
		size = 50
	}
	var events []*EngineEvent
	if err := query.Order("event_time_ms DESC").Order("id DESC").Offset((page - 1) * size).Limit(size).Find(&events).Error; err != nil {
		return nil, 0, err
	}
	return events, total, nil
}

func (r *Repository) PurgeEngineEventsBefore(ctx context.Context, cutoff time.Time) (int64, error) {
	result := r.db.WithContext(ctx).Where("received_at < ?", cutoff).Delete(&EngineEvent{})
	return result.RowsAffected, result.Error
}

func (s *Service) clusterEventJobs(ctx context.Context, clusterID uint, engineJobID string) []*JobInstance {
	var jobs []*JobInstance
	if err := s.repo.db.WithContext(ctx).Select("id,cluster_id,task_id,source,started_at,finished_at,status,last_synced_at,external_next_id,external_run_pending").Where("cluster_id IN ? AND engine_job_id = ?", []uint{0, clusterID}, engineJobID).Order("id DESC").Find(&jobs).Error; err != nil {
		return nil
	}
	matches := jobs[:0]
	for _, job := range jobs {
		if job.ClusterID == 0 {
			full, err := s.repo.GetJobInstanceByID(ctx, job.ID)
			if err != nil || clusterIDForJob(ctx, s, full, map[uint]uint{}) != clusterID {
				continue
			}
			job = full
		}
		if job.Source != JobSourceExternal {
			return []*JobInstance{job}
		}
		matches = append(matches, job)
	}
	return matches
}

func eventRun(jobs []*JobInstance, at int64) *JobInstance {
	for i, job := range jobs {
		if job.Source != JobSourceExternal {
			return job
		}
		if runStart(job) == 0 || at <= 0 {
			return nil
		}
		if at < runStart(job)*1000 {
			continue
		}
		if job.ExternalRunPending {
			return nil
		}
		if job.Status == JobStatusEndedUnknown && i > 0 && at < runStart(jobs[i-1])*1000 {
			return job
		}
		if end := externalEventEnd(job); end > 0 && at < end {
			return job
		}
		return nil
	}
	return nil
}

func externalEventEnd(job *JobInstance) int64 {
	if job.FinishedAt != nil {
		return (job.FinishedAt.Unix() + 1) * 1000
	}
	if job.LastSyncedAt != nil {
		return job.LastSyncedAt.UnixMilli() + 1
	}
	return 0
}

func (r *Repository) reconcileExternalEvents(ctx context.Context, old, job *JobInstance) error {
	boundary := runStart(job) * 1000
	if err := r.db.WithContext(ctx).Model(&EngineEvent{}).Where("cluster_id = ? AND engine_job_id = ? AND job_instance_id = ? AND event_time_ms >= ?", job.ClusterID, job.EngineJobID, old.ID, boundary).UpdateColumn("job_instance_id", nil).Error; err != nil {
		return err
	}
	end := min(boundary, externalEventEnd(old))
	if old.Status == JobStatusEndedUnknown {
		end = boundary
	}
	return r.db.WithContext(ctx).Model(&EngineEvent{}).Where("cluster_id = ? AND engine_job_id = ? AND job_instance_id IS NULL AND event_time_ms >= ? AND event_time_ms < ?", old.ClusterID, old.EngineJobID, runStart(old)*1000, end).UpdateColumn("job_instance_id", old.ID).Error
}

func (r *Repository) assignExternalEvents(ctx context.Context, job *JobInstance) error {
	if job.Source != JobSourceExternal || runStart(job) == 0 || job.ExternalNextID != nil || job.ExternalRunPending {
		return nil
	}
	return r.db.WithContext(ctx).Model(&EngineEvent{}).Where("cluster_id = ? AND engine_job_id = ? AND job_instance_id IS NULL AND event_time_ms >= ? AND event_time_ms < ?", job.ClusterID, job.EngineJobID, runStart(job)*1000, externalEventEnd(job)).UpdateColumn("job_instance_id", job.ID).Error
}

func (r *Repository) ListSchemaChangeEventsBetween(ctx context.Context, start, end time.Time, clusterID uint, limit int) ([]*EngineEvent, error) {
	query := r.db.WithContext(ctx).
		Where("event_type LIKE ?", "SCHEMA_CHANGE%").
		Where("event_time_ms >= ? AND event_time_ms < ?", start.UnixMilli(), end.UnixMilli())
	if clusterID > 0 {
		query = query.Where("cluster_id = ?", clusterID)
	}
	var events []*EngineEvent
	err := query.Order("event_time_ms DESC").Limit(limit).Find(&events).Error
	return events, err
}
