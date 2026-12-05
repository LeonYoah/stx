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

package diagnostics

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/LeonYoah/stx/internal/pkg/timex"
)

const inspectionCleanupSettingsRowID = 1

func (r *Repository) GetInspectionCleanupSettings(ctx context.Context) (*InspectionCleanupSettings, error) {
	if r == nil || r.db == nil {
		return nil, ErrDiagnosticsRepositoryUnavailable
	}
	var row InspectionCleanupSettings
	err := r.db.WithContext(ctx).First(&row, inspectionCleanupSettingsRowID).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return &InspectionCleanupSettings{FollowDefaultDays: true}, nil
		}
		return nil, fmt.Errorf("get inspection cleanup settings: %w", err)
	}
	return &row, nil
}

func (r *Repository) SaveInspectionCleanupSettings(ctx context.Context, retentionDays, maxReports int, followDefaultDays bool) (*InspectionCleanupSettings, error) {
	if r == nil || r.db == nil {
		return nil, ErrDiagnosticsRepositoryUnavailable
	}
	row := &InspectionCleanupSettings{
		ID:                inspectionCleanupSettingsRowID,
		RetentionDays:     retentionDays,
		MaxReports:        maxReports,
		FollowDefaultDays: followDefaultDays,
	}
	if err := r.db.WithContext(ctx).Save(row).Error; err != nil {
		return nil, fmt.Errorf("save inspection cleanup settings: %w", err)
	}
	return r.GetInspectionCleanupSettings(ctx)
}

func zombieUpdatedAtScope(dialector string, processStartedAt, staleBefore time.Time) func(*gorm.DB) *gorm.DB {
	return func(db *gorm.DB) *gorm.DB {
		if strings.EqualFold(dialector, "sqlite") {
			return db.Where(
				"(julianday(updated_at) < julianday(?) OR julianday(updated_at) < julianday(?))",
				processStartedAt.UTC().Format(time.RFC3339Nano), staleBefore.UTC().Format(time.RFC3339Nano),
			)
		}
		return db.Where("(updated_at < ? OR updated_at < ?)", processStartedAt, staleBefore)
	}
}

func (r *Repository) ListDiagnosticTasksByInspectionReportIDs(ctx context.Context, reportIDs []uint) ([]*DiagnosticTask, error) {
	if r == nil || r.db == nil {
		return nil, ErrDiagnosticsRepositoryUnavailable
	}
	if len(reportIDs) == 0 {
		return []*DiagnosticTask{}, nil
	}
	dialector := r.db.Dialector.Name()
	var query *gorm.DB
	switch dialector {
	case "sqlite":
		query = r.db.WithContext(ctx).Where(
			"trigger_source = ? AND json_extract(source_ref, '$.inspection_report_id') IN ?",
			DiagnosticTaskSourceInspectionFinding, reportIDs,
		)
	case "mysql":
		query = r.db.WithContext(ctx).Where(
			"trigger_source = ? AND CAST(JSON_UNQUOTE(JSON_EXTRACT(source_ref, '$.inspection_report_id')) AS UNSIGNED) IN ?",
			DiagnosticTaskSourceInspectionFinding, reportIDs,
		)
	default:
		query = r.db.WithContext(ctx).Where(
			"trigger_source = ? AND (source_ref->>'inspection_report_id')::bigint IN ?",
			DiagnosticTaskSourceInspectionFinding, reportIDs,
		)
	}
	tasks := make([]*DiagnosticTask, 0, len(reportIDs))
	if err := query.Order("created_at DESC").Find(&tasks).Error; err != nil {
		return nil, fmt.Errorf("list diagnostic tasks by inspection_report_id: %w", err)
	}
	return tasks, nil
}

func (r *Repository) ListExpiredInspectionReportIDs(ctx context.Context, retentionDays, maxReports int, now time.Time, limit int) ([]uint, error) {
	if r == nil || r.db == nil {
		return nil, ErrDiagnosticsRepositoryUnavailable
	}
	terminal := []InspectionReportStatus{InspectionReportStatusCompleted, InspectionReportStatusFailed}
	idSet := map[uint]struct{}{}
	if retentionDays > 0 {
		cutoff := now.Add(-time.Duration(retentionDays) * 24 * time.Hour)
		var ids []uint
		query := r.db.WithContext(ctx).Model(&ClusterInspectionReport{}).
			Where("status IN ?", terminal)
		query = applyOccurredAtUpperBound(query, "created_at", cutoff)
		if err := query.Pluck("id", &ids).Error; err != nil {
			return nil, fmt.Errorf("list expired inspection reports by retention: %w", err)
		}
		for _, id := range ids {
			idSet[id] = struct{}{}
		}
	}
	if maxReports > 0 {
		var ids []uint
		if err := r.db.WithContext(ctx).Model(&ClusterInspectionReport{}).
			Where("status IN ?", terminal).
			Order("created_at ASC").
			Pluck("id", &ids).Error; err != nil {
			return nil, fmt.Errorf("list inspection reports for overflow: %w", err)
		}
		for i, id := range ids {
			if len(ids)-i <= maxReports {
				break
			}
			idSet[id] = struct{}{}
		}
	}
	result := make([]uint, 0, len(idSet))
	for id := range idSet {
		result = append(result, id)
	}
	sort.Slice(result, func(i, j int) bool { return result[i] < result[j] })
	if limit > 0 && len(result) > limit {
		result = result[:limit]
	}
	return result, nil
}

func (r *Repository) DeleteInspectionReportsCascade(ctx context.Context, reportIDs, taskIDs []uint) ([]string, error) {
	if r == nil || r.db == nil {
		return nil, ErrDiagnosticsRepositoryUnavailable
	}
	if len(reportIDs) == 0 {
		return nil, nil
	}
	bundleDirs := make([]string, 0, len(taskIDs))
	if len(taskIDs) > 0 {
		var dirs []string
		if err := r.db.WithContext(ctx).Model(&DiagnosticTask{}).
			Where("id IN ?", taskIDs).
			Where("bundle_dir <> ''").
			Pluck("bundle_dir", &dirs).Error; err != nil {
			return nil, fmt.Errorf("collect bundle dirs: %w", err)
		}
		bundleDirs = dirs
		if err := r.db.WithContext(ctx).
			Where("task_id IN ?", taskIDs).
			Delete(&DiagnosticStepLog{}).Error; err != nil {
			return nil, fmt.Errorf("delete diagnostics task logs: %w", err)
		}
		if err := r.db.WithContext(ctx).
			Where("task_id IN ?", taskIDs).
			Delete(&DiagnosticNodeExecution{}).Error; err != nil {
			return nil, fmt.Errorf("delete diagnostics task nodes: %w", err)
		}
		if err := r.db.WithContext(ctx).
			Where("task_id IN ?", taskIDs).
			Delete(&DiagnosticTaskStep{}).Error; err != nil {
			return nil, fmt.Errorf("delete diagnostics task steps: %w", err)
		}
		if err := r.db.WithContext(ctx).
			Where("id IN ?", taskIDs).
			Delete(&DiagnosticTask{}).Error; err != nil {
			return nil, fmt.Errorf("delete diagnostics tasks: %w", err)
		}
	}
	if err := r.db.WithContext(ctx).
		Where("report_id IN ?", reportIDs).
		Delete(&ClusterInspectionFinding{}).Error; err != nil {
		return nil, fmt.Errorf("delete inspection findings: %w", err)
	}
	if err := r.db.WithContext(ctx).
		Where("id IN ?", reportIDs).
		Delete(&ClusterInspectionReport{}).Error; err != nil {
		return nil, fmt.Errorf("delete inspection reports: %w", err)
	}
	return bundleDirs, nil
}

func (r *Repository) ReconcileInterruptedInspectionReports(ctx context.Context, processStartedAt, staleBefore time.Time, message string) ([]uint, error) {
	if r == nil || r.db == nil {
		return nil, ErrDiagnosticsRepositoryUnavailable
	}
	var ids []uint
	zombie := zombieUpdatedAtScope(r.db.Dialector.Name(), processStartedAt, staleBefore)
	if err := zombie(r.db.WithContext(ctx).Model(&ClusterInspectionReport{}).
		Where("status IN ?", []InspectionReportStatus{InspectionReportStatusPending, InspectionReportStatusRunning})).
		Pluck("id", &ids).Error; err != nil {
		return nil, fmt.Errorf("list interrupted inspection reports: %w", err)
	}
	if len(ids) == 0 {
		return ids, nil
	}
	now := timex.Now()
	result := r.db.WithContext(ctx).Model(&ClusterInspectionReport{}).
		Where("id IN ?", ids).
		Updates(map[string]any{
			"status":        InspectionReportStatusFailed,
			"error_message": message,
			"finished_at":   now,
			"updated_at":    now,
		})
	if result.Error != nil {
		return nil, fmt.Errorf("reconcile interrupted inspection reports: %w", result.Error)
	}
	return ids, nil
}

func (r *Repository) ReconcileInterruptedDiagnosticTasks(ctx context.Context, processStartedAt, staleBefore time.Time, failureMessage string) ([]uint, error) {
	if r == nil || r.db == nil {
		return nil, ErrDiagnosticsRepositoryUnavailable
	}
	now := timex.Now()
	zombie := zombieUpdatedAtScope(r.db.Dialector.Name(), processStartedAt, staleBefore)

	pluckZombie := func(statuses []DiagnosticTaskStatus) ([]uint, error) {
		var ids []uint
		err := zombie(r.db.WithContext(ctx).Model(&DiagnosticTask{}).
			Where("status IN ?", statuses)).
			Pluck("id", &ids).Error
		return ids, err
	}
	cancelIDs, err := pluckZombie([]DiagnosticTaskStatus{DiagnosticTaskStatusCancelRequested, DiagnosticTaskStatusCancelling})
	if err != nil {
		return nil, fmt.Errorf("list cancelling zombie tasks: %w", err)
	}
	failIDs, err := pluckZombie([]DiagnosticTaskStatus{DiagnosticTaskStatusPending, DiagnosticTaskStatusReady, DiagnosticTaskStatusRunning})
	if err != nil {
		return nil, fmt.Errorf("list interrupted zombie tasks: %w", err)
	}
	reconciled := append(append([]uint{}, cancelIDs...), failIDs...)

	if len(cancelIDs) > 0 {
		if err := r.db.WithContext(ctx).Model(&DiagnosticTask{}).
			Where("id IN ?", cancelIDs).
			Updates(map[string]any{
				"status":       DiagnosticTaskStatusCancelled,
				"completed_at": now,
				"updated_at":   now,
			}).Error; err != nil {
			return nil, fmt.Errorf("reconcile cancelling diagnostic tasks: %w", err)
		}
	}
	if len(failIDs) > 0 {
		if err := r.db.WithContext(ctx).Model(&DiagnosticTask{}).
			Where("id IN ?", failIDs).
			Updates(map[string]any{
				"status":         DiagnosticTaskStatusFailed,
				"failure_reason": failureMessage,
				"completed_at":   now,
				"updated_at":     now,
			}).Error; err != nil {
			return nil, fmt.Errorf("reconcile interrupted diagnostic tasks: %w", err)
		}
	}

	nonTerminal := []DiagnosticTaskStatus{
		DiagnosticTaskStatusPending, DiagnosticTaskStatusReady, DiagnosticTaskStatusRunning,
		DiagnosticTaskStatusCancelRequested, DiagnosticTaskStatusCancelling, DiagnosticTaskStatusSkipped,
	}
	closeChildren := func(taskIDs []uint, status DiagnosticTaskStatus) error {
		if len(taskIDs) == 0 {
			return nil
		}
		if err := r.db.WithContext(ctx).Model(&DiagnosticTaskStep{}).
			Where("task_id IN ? AND status IN ?", taskIDs, nonTerminal).
			Updates(map[string]any{"status": status, "completed_at": now, "updated_at": now}).Error; err != nil {
			return err
		}
		if err := r.db.WithContext(ctx).Model(&DiagnosticNodeExecution{}).
			Where("task_id IN ? AND status IN ?", taskIDs, nonTerminal).
			Updates(map[string]any{"status": status, "completed_at": now, "updated_at": now}).Error; err != nil {
			return err
		}
		return nil
	}
	if err := closeChildren(cancelIDs, DiagnosticTaskStatusCancelled); err != nil {
		return reconciled, fmt.Errorf("close cancelled task children: %w", err)
	}
	if err := closeChildren(failIDs, DiagnosticTaskStatusFailed); err != nil {
		return reconciled, fmt.Errorf("close failed task children: %w", err)
	}
	return reconciled, nil
}

func (r *Repository) DeleteErrorGroupsCascade(ctx context.Context, groupIDs []uint) ([]uint, error) {
	if r == nil || r.db == nil {
		return nil, ErrDiagnosticsRepositoryUnavailable
	}
	var existing []uint
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&SeatunnelErrorGroup{}).Where("id IN ?", groupIDs).Pluck("id", &existing).Error; err != nil {
			return err
		}
		if len(existing) == 0 {
			return nil
		}
		if err := tx.Where("error_group_id IN ?", existing).Delete(&SeatunnelErrorEvent{}).Error; err != nil {
			return err
		}
		return tx.Where("id IN ?", existing).Delete(&SeatunnelErrorGroup{}).Error
	})
	if err != nil {
		return nil, err
	}
	return existing, nil
}
