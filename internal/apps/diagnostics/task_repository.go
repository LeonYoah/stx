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
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (r *Repository) CreateDiagnosticTask(ctx context.Context, task *DiagnosticTask) error {
	if r == nil || r.db == nil {
		return ErrDiagnosticsRepositoryUnavailable
	}
	return r.db.WithContext(ctx).Create(task).Error
}

func (r *Repository) GetDiagnosticTaskByID(ctx context.Context, id uint) (*DiagnosticTask, error) {
	if r == nil || r.db == nil {
		return nil, ErrDiagnosticsRepositoryUnavailable
	}
	var task DiagnosticTask
	query := r.db.WithContext(ctx).
		Preload("Steps", func(db *gorm.DB) *gorm.DB {
			return db.Order("sequence ASC")
		}).
		Preload("NodeExecutions", func(db *gorm.DB) *gorm.DB {
			return db.Order("host_id ASC, role ASC")
		})
	if err := query.Take(&task, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrDiagnosticTaskNotFound
		}
		return nil, err
	}
	return &task, nil
}

func (r *Repository) GetDiagnosticTaskByIDForOwner(ctx context.Context, id, ownerUserID uint, includeAll bool) (*DiagnosticTask, error) {
	if r == nil || r.db == nil {
		return nil, ErrDiagnosticsRepositoryUnavailable
	}
	var task DiagnosticTask
	query := r.db.WithContext(ctx).Where("id = ?", id)
	if !includeAll {
		query = query.Where("created_by = ?", ownerUserID)
	}
	if err := query.
		Preload("Steps", func(db *gorm.DB) *gorm.DB { return db.Order("sequence ASC") }).
		Preload("NodeExecutions", func(db *gorm.DB) *gorm.DB { return db.Order("host_id ASC, role ASC") }).
		First(&task).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrDiagnosticTaskNotFound
		}
		return nil, err
	}
	return &task, nil
}

func (r *Repository) UpdateDiagnosticTask(ctx context.Context, task *DiagnosticTask) error {
	if r == nil || r.db == nil {
		return ErrDiagnosticsRepositoryUnavailable
	}
	result := r.db.WithContext(ctx).Omit(clause.Associations).Save(task)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrDiagnosticTaskNotFound
	}
	return nil
}

func (r *Repository) UpdateDiagnosticTaskFields(ctx context.Context, taskID uint, expected []DiagnosticTaskStatus, updates map[string]any) (bool, error) {
	if r == nil || r.db == nil {
		return false, ErrDiagnosticsRepositoryUnavailable
	}
	if taskID == 0 || len(expected) == 0 || len(updates) == 0 {
		return false, ErrInvalidDiagnosticTaskRequest
	}
	result := r.db.WithContext(ctx).
		Model(&DiagnosticTask{}).
		Where("id = ? AND status IN ?", taskID, expected).
		Updates(updates)
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected > 0, nil
}

func (r *Repository) GetLatestDiagnosticTaskByInspectionReportID(ctx context.Context, reportID uint) (*DiagnosticTask, error) {
	if r == nil || r.db == nil {
		return nil, ErrDiagnosticsRepositoryUnavailable
	}
	if reportID == 0 {
		return nil, nil
	}
	var task DiagnosticTask
	err := r.db.WithContext(ctx).
		Where("trigger_source = ? AND inspection_report_id = ?", DiagnosticTaskSourceInspectionFinding, reportID).
		Preload("Steps", func(db *gorm.DB) *gorm.DB {
			return db.Order("sequence ASC")
		}).
		Preload("NodeExecutions", func(db *gorm.DB) *gorm.DB {
			return db.Order("host_id ASC, role ASC")
		}).
		Order("created_at DESC, id DESC").
		Take(&task).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, fmt.Errorf("get latest diagnostic task by inspection_report_id: %w", err)
	}
	return &task, nil
}

func (r *Repository) ListDiagnosticTasks(ctx context.Context, filter *DiagnosticTaskListFilter) ([]*DiagnosticTaskSummary, int64, error) {
	if r == nil || r.db == nil {
		return nil, 0, ErrDiagnosticsRepositoryUnavailable
	}
	query := r.db.WithContext(ctx).Model(&DiagnosticTask{})
	if filter != nil {
		if filter.ClusterIDs != nil && len(filter.ClusterIDs) == 0 {
			return []*DiagnosticTaskSummary{}, 0, nil
		}
		if !filter.IncludeAll && filter.OwnerUserID > 0 {
			query = query.Where("created_by = ?", filter.OwnerUserID)
		}
		if filter.ClusterID > 0 {
			query = query.Where("cluster_id = ?", filter.ClusterID)
		}
		if len(filter.ClusterIDs) > 0 {
			query = query.Where("cluster_id IN ?", filter.ClusterIDs)
		}
		if status := strings.TrimSpace(string(filter.Status)); status != "" {
			query = query.Where("status = ?", status)
		}
		if triggerSource := strings.TrimSpace(string(filter.TriggerSource)); triggerSource != "" {
			query = query.Where("trigger_source = ?", triggerSource)
		}
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	page, pageSize := 1, 10
	if filter != nil {
		page, pageSize = normalizePagination(filter.Page, filter.PageSize)
	}

	items := make([]*DiagnosticTaskSummary, 0)
	err := query.
		Select([]string{
			"id",
			"execution_id",
			"cluster_id",
			"trigger_source",
			"status",
			"current_step",
			"failure_step",
			"failure_reason",
			"summary",
			"started_at",
			"completed_at",
			"created_by",
			"created_by_name",
			"created_at",
			"updated_at",
		}).
		Order("created_at DESC").
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		Find(&items).Error
	return items, total, err
}

func (r *Repository) CreateDiagnosticTaskSteps(ctx context.Context, steps []*DiagnosticTaskStep) error {
	if r == nil || r.db == nil {
		return ErrDiagnosticsRepositoryUnavailable
	}
	if len(steps) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Create(&steps).Error
}

func (r *Repository) UpdateDiagnosticTaskStep(ctx context.Context, step *DiagnosticTaskStep) error {
	if r == nil || r.db == nil {
		return ErrDiagnosticsRepositoryUnavailable
	}
	result := r.db.WithContext(ctx).Save(step)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrDiagnosticTaskStepNotFound
	}
	return nil
}

func (r *Repository) ListDiagnosticTaskSteps(ctx context.Context, taskID uint) ([]*DiagnosticTaskStep, error) {
	if r == nil || r.db == nil {
		return nil, ErrDiagnosticsRepositoryUnavailable
	}
	var steps []*DiagnosticTaskStep
	err := r.db.WithContext(ctx).Where("task_id = ?", taskID).Order("sequence ASC").Find(&steps).Error
	return steps, err
}

func (r *Repository) ListDiagnosticTaskStepsForOwner(ctx context.Context, taskID, ownerUserID uint, includeAll bool) ([]*DiagnosticTaskStep, error) {
	if r == nil || r.db == nil {
		return nil, ErrDiagnosticsRepositoryUnavailable
	}
	query := r.db.WithContext(ctx).Model(&DiagnosticTask{}).Select("id").Where("id = ?", taskID)
	if !includeAll {
		query = query.Where("created_by = ?", ownerUserID)
	}
	var id uint
	if err := query.Take(&id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrDiagnosticTaskNotFound
		}
		return nil, err
	}
	return r.ListDiagnosticTaskSteps(ctx, taskID)
}

func (r *Repository) CreateDiagnosticNodeExecutions(ctx context.Context, nodes []*DiagnosticNodeExecution) error {
	if r == nil || r.db == nil {
		return ErrDiagnosticsRepositoryUnavailable
	}
	if len(nodes) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Create(&nodes).Error
}

func (r *Repository) UpdateDiagnosticNodeExecution(ctx context.Context, node *DiagnosticNodeExecution) error {
	if r == nil || r.db == nil {
		return ErrDiagnosticsRepositoryUnavailable
	}
	result := r.db.WithContext(ctx).Save(node)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrDiagnosticNodeExecutionNotFound
	}
	return nil
}

func (r *Repository) ListDiagnosticNodeExecutions(ctx context.Context, taskID uint) ([]*DiagnosticNodeExecution, error) {
	if r == nil || r.db == nil {
		return nil, ErrDiagnosticsRepositoryUnavailable
	}
	var nodes []*DiagnosticNodeExecution
	err := r.db.WithContext(ctx).Where("task_id = ?", taskID).Order("host_id ASC, role ASC").Find(&nodes).Error
	return nodes, err
}

func (r *Repository) SkipPendingDiagnosticNodeExecutions(ctx context.Context, taskID uint, message string, completedAt time.Time) error {
	if r == nil || r.db == nil {
		return ErrDiagnosticsRepositoryUnavailable
	}
	return r.db.WithContext(ctx).
		Model(&DiagnosticNodeExecution{}).
		Where("task_id = ? AND status = ?", taskID, DiagnosticTaskStatusPending).
		Updates(map[string]any{
			"status":       DiagnosticTaskStatusSkipped,
			"message":      strings.TrimSpace(message),
			"completed_at": completedAt,
			"updated_at":   completedAt,
		}).Error
}

func (r *Repository) CreateDiagnosticStepLog(ctx context.Context, log *DiagnosticStepLog) error {
	if r == nil || r.db == nil {
		return ErrDiagnosticsRepositoryUnavailable
	}
	return r.db.WithContext(ctx).Create(log).Error
}

func (r *Repository) ListDiagnosticStepLogs(ctx context.Context, filter *DiagnosticTaskLogFilter) ([]*DiagnosticStepLog, int64, error) {
	if r == nil || r.db == nil {
		return nil, 0, ErrDiagnosticsRepositoryUnavailable
	}
	query := r.db.WithContext(ctx).Model(&DiagnosticStepLog{})
	if filter != nil {
		if !filter.IncludeAll && filter.OwnerUserID > 0 {
			query = query.Where("task_id IN (?)", r.db.WithContext(ctx).Model(&DiagnosticTask{}).Select("id").Where("created_by = ?", filter.OwnerUserID))
		}
		if filter.TaskID > 0 {
			query = query.Where("task_id = ?", filter.TaskID)
		}
		if filter.StepCode != "" {
			query = query.Where("step_code = ?", filter.StepCode)
		}
		if filter.NodeExecutionID != nil {
			query = query.Where("node_execution_id = ?", *filter.NodeExecutionID)
		}
		if filter.Level != "" {
			query = query.Where("level = ?", filter.Level)
		}
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	page, pageSize := 1, 50
	if filter != nil {
		page, pageSize = normalizePagination(filter.Page, filter.PageSize)
	}

	logs := make([]*DiagnosticStepLog, 0)
	err := query.
		Order("created_at ASC, id ASC").
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		Find(&logs).Error
	return logs, total, err
}
