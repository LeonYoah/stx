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

	"github.com/LeonYoah/stx/internal/apps/monitor"
	"github.com/LeonYoah/stx/internal/pkg/timex"
	"gorm.io/gorm"
)

const AlertInstanceBatchDeleteLimit = 500

var ErrAlertInstanceBatchInvalid = errors.New("ids must contain 1-500 alert ids")

type AlertInstanceDeleteResultCode string

const (
	AlertInstanceDeleteResultDeleted   AlertInstanceDeleteResultCode = "deleted"
	AlertInstanceDeleteResultNotFound  AlertInstanceDeleteResultCode = "not_found"
	AlertInstanceDeleteResultInvalidID AlertInstanceDeleteResultCode = "invalid_id"
	AlertInstanceDeleteResultActive    AlertInstanceDeleteResultCode = "skipped_active"
)

type BatchDeleteAlertInstancesRequest struct {
	IDs []string `json:"ids" binding:"required"`
}

type AlertInstanceDeleteResult struct {
	ID     string                        `json:"id"`
	Result AlertInstanceDeleteResultCode `json:"result"`
}

type BatchDeleteAlertInstancesData struct {
	Results []*AlertInstanceDeleteResult `json:"results"`
	Deleted int                          `json:"deleted"`
	Skipped int                          `json:"skipped"`
}

func (s *Service) DeleteAlertInstances(ctx context.Context, ids []string) (*BatchDeleteAlertInstancesData, error) {
	if s.repo == nil {
		return nil, errors.New("monitoring repository is not configured")
	}
	unique := make([]string, 0, len(ids))
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		unique = append(unique, id)
	}
	if len(unique) == 0 || len(unique) > AlertInstanceBatchDeleteLimit {
		return nil, ErrAlertInstanceBatchInvalid
	}
	data := &BatchDeleteAlertInstancesData{Results: make([]*AlertInstanceDeleteResult, 0, len(unique))}
	now := timex.Now()
	for _, id := range unique {
		code, err := s.deleteAlertInstance(ctx, id, now)
		if err != nil {
			return nil, err
		}
		data.Results = append(data.Results, &AlertInstanceDeleteResult{ID: id, Result: code})
		if code == AlertInstanceDeleteResultDeleted {
			data.Deleted++
		} else {
			data.Skipped++
		}
	}
	return data, nil
}

func (s *Service) deleteAlertInstance(ctx context.Context, alertID string, now time.Time) (AlertInstanceDeleteResultCode, error) {
	parsed, err := parseAlertSourceKey(alertID)
	if err != nil {
		return AlertInstanceDeleteResultInvalidID, nil
	}
	switch parsed.Kind {
	case alertStoreLocalEvent:
		if s.monitorService == nil {
			return AlertInstanceDeleteResultNotFound, nil
		}
		event, err := s.monitorService.GetEvent(ctx, parsed.EventID)
		if err != nil {
			if errors.Is(err, monitor.ErrEventNotFound) {
				return AlertInstanceDeleteResultNotFound, nil
			}
			return "", err
		}
		if !isAlertableEventType(event.EventType) {
			return AlertInstanceDeleteResultNotFound, nil
		}
		row := &AlertEventSource{
			ID: event.ID, ClusterID: event.ClusterID, NodeID: event.NodeID, HostID: event.HostID,
			EventType: event.EventType, PID: event.PID, ProcessName: event.ProcessName,
			InstallDir: event.InstallDir, Role: event.Role, Details: event.Details, CreatedAt: event.CreatedAt,
		}
		recoveryIndex, err := s.loadLocalRecoveryIndex(ctx, []*AlertEventSource{row})
		if err != nil {
			return "", err
		}
		lifecycle, _, err := s.resolveLocalAlertLifecycle(ctx, row, recoveryIndex)
		if err != nil {
			return "", err
		}
		if lifecycle != AlertLifecycleStatusResolved {
			return AlertInstanceDeleteResultActive, nil
		}
		return AlertInstanceDeleteResultDeleted, s.repo.deleteLocalAlertSource(ctx, parsed.SourceKey, event.ID)
	case alertStoreMetricRecord:
		record, err := s.repo.GetRemoteAlertByFingerprintAndStartsAt(ctx, parsed.Fingerprint, parsed.StartsAt)
		if err != nil {
			return "", err
		}
		if record == nil {
			return AlertInstanceDeleteResultNotFound, nil
		}
		lifecycle, _ := resolveRemoteLifecycleStatus(record.Status, record.EndsAt, record.LastReceivedAt, now)
		if lifecycle != AlertLifecycleStatusResolved {
			return AlertInstanceDeleteResultActive, nil
		}
		return AlertInstanceDeleteResultDeleted, s.repo.deleteAlertSource(ctx, parsed.SourceKey, &RemoteAlertRecord{}, record.ID)
	case alertStoreSyncEpisode:
		episode, err := s.repo.GetSyncAlertEpisodeByID(ctx, parsed.EpisodeID)
		if err != nil {
			return "", err
		}
		if episode == nil {
			return AlertInstanceDeleteResultNotFound, nil
		}
		if episode.Status != SyncAlertEpisodeResolved {
			return AlertInstanceDeleteResultActive, nil
		}
		return AlertInstanceDeleteResultDeleted, s.repo.deleteAlertSource(ctx, parsed.SourceKey, &SyncAlertEpisode{}, episode.ID)
	default:
		return AlertInstanceDeleteResultInvalidID, nil
	}
}

func (r *Repository) deleteLocalAlertSource(ctx context.Context, sourceKey string, eventID uint) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("event_id = ?", eventID).Delete(&AlertEventState{}).Error; err != nil {
			return err
		}
		if err := tx.Where("source_key = ?", sourceKey).Delete(&AlertState{}).Error; err != nil {
			return err
		}
		if err := tx.Where("source_key = ?", sourceKey).Delete(&NotificationDelivery{}).Error; err != nil {
			return err
		}
		return tx.Delete(&monitor.ProcessEvent{}, eventID).Error
	})
}

func (r *Repository) deleteAlertSource(ctx context.Context, sourceKey string, model any, id uint) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("source_key = ?", sourceKey).Delete(&AlertState{}).Error; err != nil {
			return err
		}
		if err := tx.Where("source_key = ?", sourceKey).Delete(&NotificationDelivery{}).Error; err != nil {
			return err
		}
		return tx.Delete(model, id).Error
	})
}

func (s *Service) UnresolvedLocalAlertEventIDs(ctx context.Context, events []monitor.ProcessEvent) (map[uint]struct{}, error) {
	unresolved := map[uint]struct{}{}
	rows := make([]*AlertEventSource, 0, len(events))
	for _, event := range events {
		if !isAlertableEventType(event.EventType) {
			continue
		}
		rows = append(rows, &AlertEventSource{
			ID: event.ID, ClusterID: event.ClusterID, NodeID: event.NodeID, HostID: event.HostID,
			EventType: event.EventType, PID: event.PID, ProcessName: event.ProcessName,
			InstallDir: event.InstallDir, Role: event.Role, Details: event.Details, CreatedAt: event.CreatedAt,
		})
	}
	if len(rows) == 0 {
		return unresolved, nil
	}
	recoveryIndex, err := s.loadLocalRecoveryIndex(ctx, rows)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		lifecycle, _, err := s.resolveLocalAlertLifecycle(ctx, row, recoveryIndex)
		if err != nil {
			return nil, err
		}
		if lifecycle != AlertLifecycleStatusResolved {
			unresolved[row.ID] = struct{}{}
		}
	}
	return unresolved, nil
}
