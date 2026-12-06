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
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/LeonYoah/stx/internal/pkg/timex"
)

// GetAlertStateBySourceKey returns one unified alert state by source key.
// GetAlertStateBySourceKey 根据 source key 返回统一告警状态。
func (r *Repository) GetAlertStateBySourceKey(ctx context.Context, sourceKey string) (*AlertState, error) {
	var state AlertState
	if err := r.db.WithContext(ctx).Where("source_key = ?", sourceKey).First(&state).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &state, nil
}

func (r *Repository) ListAlertStatesBySourceKeys(ctx context.Context, sourceKeys []string) (map[string]*AlertState, error) {
	result := make(map[string]*AlertState)
	if len(sourceKeys) == 0 {
		return result, nil
	}

	for start := 0; start < len(sourceKeys); start += 500 {
		end := start + 500
		if end > len(sourceKeys) {
			end = len(sourceKeys)
		}
		var states []*AlertState
		if err := r.db.WithContext(ctx).
			Where("source_key IN ?", sourceKeys[start:end]).
			Find(&states).Error; err != nil {
			return nil, err
		}
		for _, state := range states {
			if state == nil {
				continue
			}
			result[state.SourceKey] = state
		}
	}
	return result, nil
}

func (r *Repository) SaveAlertState(ctx context.Context, state *AlertState) error {
	if state == nil {
		return nil
	}
	row := *state
	row.UpdatedAt = timex.Now()
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "source_key"}},
		DoUpdates: clause.Assignments(map[string]interface{}{
			"source_type":     row.SourceType,
			"cluster_id":      row.ClusterID,
			"handling_status": row.HandlingStatus,
			"acknowledged_by": row.AcknowledgedBy,
			"acknowledged_at": row.AcknowledgedAt,
			"silenced_by":     row.SilencedBy,
			"silenced_until":  row.SilencedUntil,
			"closed_by":       row.ClosedBy,
			"closed_at":       row.ClosedAt,
			"note":            row.Note,
			"updated_at":      row.UpdatedAt,
		}),
	}).Create(&row).Error
}

func (r *Repository) GetLatestClosedJobAlertTimesByTaskIDs(ctx context.Context, clusterID uint, ruleKey string, taskIDs []uint) (map[uint]time.Time, error) {
	out := make(map[uint]time.Time)
	if len(taskIDs) == 0 {
		return out, nil
	}
	type epRow struct {
		ID     uint
		TaskID uint
	}
	epQuery := r.db.WithContext(ctx).Model(&SyncAlertEpisode{}).
		Select("id, task_id").
		Where("scope = ? AND rule_key = ? AND task_id IN ?", SyncAlertEpisodeScopeTask, ruleKey, taskIDs)
	if clusterID > 0 {
		epQuery = epQuery.Where("cluster_id = ?", clusterID)
	}
	var episodes []epRow
	if err := epQuery.Scan(&episodes).Error; err != nil {
		return nil, err
	}
	if len(episodes) == 0 {
		return out, nil
	}
	sourceKeys := make([]string, 0, len(episodes))
	taskBySourceKey := make(map[string]uint, len(episodes))
	for _, ep := range episodes {
		key := buildSyncAlertSourceKey(ep.ID)
		sourceKeys = append(sourceKeys, key)
		taskBySourceKey[key] = ep.TaskID
	}
	for start := 0; start < len(sourceKeys); start += 500 {
		end := start + 500
		if end > len(sourceKeys) {
			end = len(sourceKeys)
		}
		var states []AlertState
		if err := r.db.WithContext(ctx).
			Select("source_key", "closed_at").
			Where("source_key IN ? AND handling_status = ? AND closed_at IS NOT NULL", sourceKeys[start:end], AlertHandlingStatusClosed).
			Find(&states).Error; err != nil {
			return nil, err
		}
		for _, st := range states {
			if st.ClosedAt == nil {
				continue
			}
			taskID := taskBySourceKey[st.SourceKey]
			if until, ok := out[taskID]; !ok || st.ClosedAt.After(until) {
				out[taskID] = *st.ClosedAt
			}
		}
	}
	return out, nil
}

// GetRemoteAlertByFingerprintAndStartsAt returns one remote alert record by unique key.
// GetRemoteAlertByFingerprintAndStartsAt 根据唯一键返回一条远程告警记录。
func (r *Repository) GetRemoteAlertByFingerprintAndStartsAt(ctx context.Context, fingerprint string, startsAt int64) (*RemoteAlertRecord, error) {
	var record RemoteAlertRecord
	if err := r.db.WithContext(ctx).
		Where("fingerprint = ? AND starts_at = ?", fingerprint, startsAt).
		First(&record).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &record, nil
}
