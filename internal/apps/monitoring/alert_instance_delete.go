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
	data := &BatchDeleteAlertInstancesData{Results: make([]*AlertInstanceDeleteResult, len(unique))}
	now := timex.Now()

	type parsedItem struct {
		idx    int
		id     string
		parsed *parsedAlertSourceKey
	}
	var (
		localItems   []parsedItem
		metricItems  []parsedItem
		episodeItems []parsedItem
	)
	for i, id := range unique {
		parsed, err := parseAlertSourceKey(id)
		if err != nil {
			data.Results[i] = &AlertInstanceDeleteResult{ID: id, Result: AlertInstanceDeleteResultInvalidID}
			data.Skipped++
			continue
		}
		item := parsedItem{idx: i, id: id, parsed: parsed}
		switch parsed.Kind {
		case alertStoreLocalEvent:
			localItems = append(localItems, item)
		case alertStoreMetricRecord:
			metricItems = append(metricItems, item)
		case alertStoreSyncEpisode:
			episodeItems = append(episodeItems, item)
		default:
			data.Results[i] = &AlertInstanceDeleteResult{ID: id, Result: AlertInstanceDeleteResultInvalidID}
			data.Skipped++
		}
	}

	var (
		deleteSourceKeys []string
		deleteEventIDs   []uint
		deleteMetricIDs  []uint
		deleteEpisodeIDs []uint
	)

	if len(localItems) > 0 {
		if s.monitorService == nil {
			for _, item := range localItems {
				data.Results[item.idx] = &AlertInstanceDeleteResult{ID: item.id, Result: AlertInstanceDeleteResultNotFound}
				data.Skipped++
			}
		} else {
			eventIDs := make([]uint, 0, len(localItems))
			for _, item := range localItems {
				eventIDs = append(eventIDs, item.parsed.EventID)
			}
			var events []monitor.ProcessEvent
			if err := s.repo.db.WithContext(ctx).Where("id IN ?", eventIDs).Find(&events).Error; err != nil {
				return nil, err
			}
			eventByID := make(map[uint]monitor.ProcessEvent, len(events))
			rows := make([]*AlertEventSource, 0, len(events))
			for _, event := range events {
				eventByID[event.ID] = event
				if isAlertableEventType(event.EventType) {
					rows = append(rows, &AlertEventSource{
						ID: event.ID, ClusterID: event.ClusterID, NodeID: event.NodeID, HostID: event.HostID,
						EventType: event.EventType, PID: event.PID, ProcessName: event.ProcessName,
						InstallDir: event.InstallDir, Role: event.Role, Details: event.Details, CreatedAt: event.CreatedAt,
					})
				}
			}
			var recoveryIndex *localRecoveryIndex
			if len(rows) > 0 {
				var err error
				recoveryIndex, err = s.loadLocalRecoveryIndex(ctx, rows)
				if err != nil {
					return nil, err
				}
			}
			rowByID := make(map[uint]*AlertEventSource, len(rows))
			for _, row := range rows {
				rowByID[row.ID] = row
			}
			for _, item := range localItems {
				row, ok := rowByID[item.parsed.EventID]
				if !ok {
					data.Results[item.idx] = &AlertInstanceDeleteResult{ID: item.id, Result: AlertInstanceDeleteResultNotFound}
					data.Skipped++
					continue
				}
				lifecycle, _, err := s.resolveLocalAlertLifecycle(ctx, row, recoveryIndex)
				if err != nil {
					return nil, err
				}
				if lifecycle != AlertLifecycleStatusResolved {
					data.Results[item.idx] = &AlertInstanceDeleteResult{ID: item.id, Result: AlertInstanceDeleteResultActive}
					data.Skipped++
					continue
				}
				deleteSourceKeys = append(deleteSourceKeys, item.parsed.SourceKey)
				deleteEventIDs = append(deleteEventIDs, row.ID)
				data.Results[item.idx] = &AlertInstanceDeleteResult{ID: item.id, Result: AlertInstanceDeleteResultDeleted}
				data.Deleted++
			}
		}
	}

	if len(metricItems) > 0 {
		for _, item := range metricItems {
			record, err := s.repo.GetRemoteAlertByFingerprintAndStartsAt(ctx, item.parsed.Fingerprint, item.parsed.StartsAt)
			if err != nil {
				return nil, err
			}
			if record == nil {
				data.Results[item.idx] = &AlertInstanceDeleteResult{ID: item.id, Result: AlertInstanceDeleteResultNotFound}
				data.Skipped++
				continue
			}
			lifecycle, _ := resolveRemoteLifecycleStatus(record.Status, record.EndsAt, record.LastReceivedAt, now)
			if lifecycle != AlertLifecycleStatusResolved {
				data.Results[item.idx] = &AlertInstanceDeleteResult{ID: item.id, Result: AlertInstanceDeleteResultActive}
				data.Skipped++
				continue
			}
			deleteSourceKeys = append(deleteSourceKeys, item.parsed.SourceKey)
			deleteMetricIDs = append(deleteMetricIDs, record.ID)
			data.Results[item.idx] = &AlertInstanceDeleteResult{ID: item.id, Result: AlertInstanceDeleteResultDeleted}
			data.Deleted++
		}
	}

	if len(episodeItems) > 0 {
		episodeIDs := make([]uint, 0, len(episodeItems))
		for _, item := range episodeItems {
			episodeIDs = append(episodeIDs, item.parsed.EpisodeID)
		}
		var episodes []SyncAlertEpisode
		if err := s.repo.db.WithContext(ctx).Where("id IN ?", episodeIDs).Find(&episodes).Error; err != nil {
			return nil, err
		}
		episodeByID := make(map[uint]SyncAlertEpisode, len(episodes))
		for _, ep := range episodes {
			episodeByID[ep.ID] = ep
		}
		for _, item := range episodeItems {
			episode, ok := episodeByID[item.parsed.EpisodeID]
			if !ok {
				data.Results[item.idx] = &AlertInstanceDeleteResult{ID: item.id, Result: AlertInstanceDeleteResultNotFound}
				data.Skipped++
				continue
			}
			if episode.Status != SyncAlertEpisodeResolved {
				data.Results[item.idx] = &AlertInstanceDeleteResult{ID: item.id, Result: AlertInstanceDeleteResultActive}
				data.Skipped++
				continue
			}
			deleteSourceKeys = append(deleteSourceKeys, item.parsed.SourceKey)
			deleteEpisodeIDs = append(deleteEpisodeIDs, episode.ID)
			data.Results[item.idx] = &AlertInstanceDeleteResult{ID: item.id, Result: AlertInstanceDeleteResultDeleted}
			data.Deleted++
		}
	}

	if len(deleteSourceKeys) > 0 {
		if err := s.repo.deleteAlertSourcesBatch(ctx, deleteSourceKeys, deleteEventIDs, deleteMetricIDs, deleteEpisodeIDs); err != nil {
			return nil, err
		}
	}
	return data, nil
}

func (r *Repository) deleteAlertSourcesBatch(ctx context.Context, sourceKeys []string, eventIDs, metricIDs, episodeIDs []uint) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if len(eventIDs) > 0 {
			if err := tx.Where("event_id IN ?", eventIDs).Delete(&AlertEventState{}).Error; err != nil {
				return err
			}
		}
		if len(sourceKeys) > 0 {
			if err := tx.Where("source_key IN ?", sourceKeys).Delete(&AlertState{}).Error; err != nil {
				return err
			}
			if err := tx.Where("source_key IN ?", sourceKeys).Delete(&NotificationDelivery{}).Error; err != nil {
				return err
			}
		}
		if len(eventIDs) > 0 {
			if err := tx.Where("id IN ?", eventIDs).Delete(&monitor.ProcessEvent{}).Error; err != nil {
				return err
			}
		}
		if len(metricIDs) > 0 {
			if err := tx.Where("id IN ?", metricIDs).Delete(&RemoteAlertRecord{}).Error; err != nil {
				return err
			}
		}
		if len(episodeIDs) > 0 {
			if err := tx.Where("id IN ?", episodeIDs).Delete(&SyncAlertEpisode{}).Error; err != nil {
				return err
			}
		}
		return nil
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
