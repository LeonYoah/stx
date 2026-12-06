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

package stupgrade

import (
	"context"
	"errors"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Repository struct {
	db *gorm.DB
}

func NewRepository(db *gorm.DB) *Repository {
	return &Repository{db: db}
}

func (r *Repository) CreatePlan(ctx context.Context, plan *UpgradePlanRecord) error {
	return r.db.WithContext(ctx).Create(plan).Error
}

func (r *Repository) GetPlanByID(ctx context.Context, id uint) (*UpgradePlanRecord, error) {
	var plan UpgradePlanRecord
	if err := r.db.WithContext(ctx).First(&plan, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrUpgradePlanNotFound
		}
		return nil, err
	}
	return &plan, nil
}

func (r *Repository) GetPlanByIDForOwner(ctx context.Context, id, ownerUserID uint, includeAll bool) (*UpgradePlanRecord, error) {
	var plan UpgradePlanRecord
	query := r.db.WithContext(ctx).Where("id = ?", id)
	if !includeAll {
		query = query.Where("created_by = ?", ownerUserID)
	}
	if err := query.First(&plan).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrUpgradePlanNotFound
		}
		return nil, err
	}
	return &plan, nil
}

func (r *Repository) UpdatePlan(ctx context.Context, plan *UpgradePlanRecord) error {
	result := r.db.WithContext(ctx).Save(plan)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrUpgradePlanNotFound
	}
	return nil
}

func (r *Repository) CreateTask(ctx context.Context, task *UpgradeTask) error {
	return r.db.WithContext(ctx).Create(task).Error
}

func (r *Repository) GetTaskByID(ctx context.Context, id uint) (*UpgradeTask, error) {
	var task UpgradeTask
	query := r.db.WithContext(ctx).
		Preload("Plan").
		Preload("Steps", func(db *gorm.DB) *gorm.DB {
			return db.Order("sequence ASC")
		}).
		Preload("NodeExecutions", func(db *gorm.DB) *gorm.DB {
			return db.Order("host_id ASC, role ASC")
		})
	if err := query.Take(&task, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrUpgradeTaskNotFound
		}
		return nil, err
	}
	return &task, nil
}

func (r *Repository) GetTaskByIDForOwner(ctx context.Context, id, ownerUserID uint, includeAll bool) (*UpgradeTask, error) {
	var task UpgradeTask
	query := r.db.WithContext(ctx).Where("id = ?", id)
	if !includeAll {
		query = query.Where("created_by = ?", ownerUserID)
	}
	if err := query.
		Preload("Plan").
		Preload("Steps", func(db *gorm.DB) *gorm.DB { return db.Order("sequence ASC") }).
		Preload("NodeExecutions", func(db *gorm.DB) *gorm.DB { return db.Order("host_id ASC, role ASC") }).
		First(&task).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrUpgradeTaskNotFound
		}
		return nil, err
	}
	return &task, nil
}

func (r *Repository) UpdateTask(ctx context.Context, task *UpgradeTask) error {
	result := r.db.WithContext(ctx).Omit(clause.Associations).Save(task)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrUpgradeTaskNotFound
	}
	return nil
}

func (r *Repository) UpdateTaskFields(ctx context.Context, taskID uint, expected []ExecutionStatus, updates map[string]any) (bool, error) {
	result := r.db.WithContext(ctx).
		Model(&UpgradeTask{}).
		Where("id = ? AND status IN ?", taskID, expected).
		Updates(updates)
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected > 0, nil
}

func (r *Repository) ListTasks(ctx context.Context, filter *TaskListFilter) ([]*UpgradeTaskSummary, int64, error) {
	query := r.db.WithContext(ctx).Model(&UpgradeTask{})
	if filter != nil {
		if !filter.IncludeAll && filter.OwnerUserID > 0 {
			query = query.Where("created_by = ?", filter.OwnerUserID)
		}
		if filter.ClusterID > 0 {
			query = query.Where("cluster_id = ?", filter.ClusterID)
		}
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	page := 1
	pageSize := 10
	if filter != nil {
		if filter.Page > 0 {
			page = filter.Page
		}
		if filter.PageSize > 0 {
			pageSize = filter.PageSize
		}
	}

	items := make([]*UpgradeTaskSummary, 0)
	err := query.
		Select([]string{
			"id",
			"execution_id",
			"cluster_id",
			"plan_id",
			"source_version",
			"target_version",
			"status",
			"current_step",
			"failure_step",
			"failure_reason",
			"rollback_status",
			"rollback_reason",
			"started_at",
			"completed_at",
			"created_by",
			"created_at",
			"updated_at",
		}).
		Order("created_at DESC").
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		Find(&items).Error
	return items, total, err
}

func (r *Repository) CreateTaskSteps(ctx context.Context, steps []*UpgradeTaskStep) error {
	if len(steps) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Create(&steps).Error
}

func (r *Repository) UpdateTaskStep(ctx context.Context, step *UpgradeTaskStep) error {
	result := r.db.WithContext(ctx).Save(step)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrUpgradeTaskStepNotFound
	}
	return nil
}

func (r *Repository) ListTaskSteps(ctx context.Context, taskID uint) ([]*UpgradeTaskStep, error) {
	var steps []*UpgradeTaskStep
	err := r.db.WithContext(ctx).Where("task_id = ?", taskID).Order("sequence ASC").Find(&steps).Error
	return steps, err
}

func (r *Repository) ListTaskStepsForOwner(ctx context.Context, taskID, ownerUserID uint, includeAll bool) ([]*UpgradeTaskStep, error) {
	query := r.db.WithContext(ctx).Model(&UpgradeTask{}).Select("id").Where("id = ?", taskID)
	if !includeAll {
		query = query.Where("created_by = ?", ownerUserID)
	}
	var id uint
	if err := query.Take(&id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrUpgradeTaskNotFound
		}
		return nil, err
	}
	return r.ListTaskSteps(ctx, taskID)
}

func (r *Repository) CreateNodeExecutions(ctx context.Context, nodes []*UpgradeNodeExecution) error {
	if len(nodes) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Create(&nodes).Error
}

func (r *Repository) UpdateNodeExecution(ctx context.Context, node *UpgradeNodeExecution) error {
	result := r.db.WithContext(ctx).Save(node)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrUpgradeNodeExecutionNotFound
	}
	return nil
}

func (r *Repository) ListNodeExecutions(ctx context.Context, taskID uint) ([]*UpgradeNodeExecution, error) {
	var nodes []*UpgradeNodeExecution
	err := r.db.WithContext(ctx).Where("task_id = ?", taskID).Order("host_id ASC, role ASC").Find(&nodes).Error
	return nodes, err
}

func (r *Repository) CreateStepLog(ctx context.Context, log *UpgradeStepLog) error {
	return r.db.WithContext(ctx).Create(log).Error
}

func (r *Repository) ListStepLogs(ctx context.Context, filter *StepLogFilter) ([]*UpgradeStepLog, int64, error) {
	query := r.db.WithContext(ctx).Model(&UpgradeStepLog{})
	if filter != nil {
		if !filter.IncludeAll && filter.OwnerUserID > 0 {
			query = query.Where("task_id IN (?)", r.db.WithContext(ctx).Model(&UpgradeTask{}).Select("id").Where("created_by = ?", filter.OwnerUserID))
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

	page := 1
	pageSize := 50
	if filter != nil {
		if filter.Page > 0 {
			page = filter.Page
		}
		if filter.PageSize > 0 {
			pageSize = filter.PageSize
		}
	}

	var logs []*UpgradeStepLog
	err := query.Order("created_at ASC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&logs).Error
	return logs, total, err
}

func (r *Repository) Transaction(ctx context.Context, fn func(tx *Repository) error) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return fn(&Repository{db: tx})
	})
}
