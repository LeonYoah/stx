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
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/LeonYoah/stx/internal/apps/auth"
	"github.com/LeonYoah/stx/internal/pkg/environment"
	"github.com/LeonYoah/stx/internal/pkg/timex"
)

type Repository struct {
	db           *gorm.DB
	onJobMutated func(jobID uint)
}

func (r *Repository) SetOnJobMutated(fn func(jobID uint)) {
	if r == nil {
		return
	}
	r.onJobMutated = fn
}

func (r *Repository) notifyJobMutated(jobID uint) {
	if r == nil || jobID == 0 || r.onJobMutated == nil {
		return
	}
	r.onJobMutated(jobID)
}

func (r *Repository) DeleteTaskVersionsByTaskIDs(ctx context.Context, taskIDs []uint) error {
	if len(taskIDs) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Where("task_id IN ?", taskIDs).Delete(&TaskVersion{}).Error
}

func (r *Repository) MarkJobInstancesTaskDeleted(ctx context.Context, taskIDs []uint, at time.Time) error {
	if len(taskIDs) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Model(&JobInstance{}).
		Where("task_id IN ? AND task_deleted_at IS NULL", taskIDs).
		UpdateColumn("task_deleted_at", at.UTC()).Error
}

func (r *Repository) ExistingEngineJobIDs(ctx context.Context, clusterID uint, engineJobIDs []string) (map[string]struct{}, error) {
	out := make(map[string]struct{}, len(engineJobIDs))
	for start := 0; start < len(engineJobIDs); start += 500 {
		end := min(start+500, len(engineJobIDs))
		var ids []string
		if err := r.db.WithContext(ctx).Model(&JobInstance{}).
			Where("cluster_id IN ? AND engine_job_id IN ?", []uint{clusterID, 0}, engineJobIDs[start:end]).
			Distinct().Pluck("engine_job_id", &ids).Error; err != nil {
			return nil, err
		}
		for _, id := range ids {
			out[id] = struct{}{}
		}
		tombstoned, err := r.tombstonedEngineJobIDs(ctx, clusterID, engineJobIDs[start:end])
		if err != nil {
			return nil, err
		}
		for _, id := range tombstoned {
			out[id] = struct{}{}
		}
	}
	return out, nil
}

func (r *Repository) DeletePreviewSchemaEventsByTaskIDs(ctx context.Context, taskIDs []uint) error {
	if len(taskIDs) == 0 {
		return nil
	}
	subQuery := r.db.WithContext(ctx).Model(&PreviewSession{}).Select("id").Where("task_id IN ?", taskIDs)
	return r.db.WithContext(ctx).Where("session_id IN (?)", subQuery).Delete(&PreviewSchemaEvent{}).Error
}
func (r *Repository) DeletePreviewRowsByTaskIDs(ctx context.Context, taskIDs []uint) error {
	if len(taskIDs) == 0 {
		return nil
	}
	subQuery := r.db.WithContext(ctx).Model(&PreviewSession{}).Select("id").Where("task_id IN ?", taskIDs)
	return r.db.WithContext(ctx).Where("session_id IN (?)", subQuery).Delete(&PreviewRow{}).Error
}

func (r *Repository) DeletePreviewTablesByTaskIDs(ctx context.Context, taskIDs []uint) error {
	if len(taskIDs) == 0 {
		return nil
	}
	subQuery := r.db.WithContext(ctx).Model(&PreviewSession{}).Select("id").Where("task_id IN ?", taskIDs)
	return r.db.WithContext(ctx).Where("session_id IN (?)", subQuery).Delete(&PreviewTable{}).Error
}

func (r *Repository) DeletePreviewSessionsByTaskIDs(ctx context.Context, taskIDs []uint) error {
	if len(taskIDs) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Where("task_id IN ?", taskIDs).Delete(&PreviewSession{}).Error
}

func (r *Repository) DeleteTasksByIDs(ctx context.Context, taskIDs []uint) error {
	if len(taskIDs) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Where("id IN ?", taskIDs).Delete(&Task{}).Error
}

func NewRepository(db *gorm.DB) *Repository {
	return &Repository{db: db}
}

func (r *Repository) Transaction(ctx context.Context, fn func(tx *Repository) error) error {
	var mutatedJobIDs []uint
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		txRepo := &Repository{
			db: tx,
			onJobMutated: func(jobID uint) {
				if jobID > 0 {
					mutatedJobIDs = append(mutatedJobIDs, jobID)
				}
			},
		}
		return fn(txRepo)
	})
	if err != nil {
		return err
	}
	for _, jobID := range mutatedJobIDs {
		r.notifyJobMutated(jobID)
	}
	return nil
}

func (r *Repository) CreateTask(ctx context.Context, task *Task) error {
	return r.db.WithContext(ctx).Create(task).Error
}

func (r *Repository) GetTaskByID(ctx context.Context, id uint) (*Task, error) {
	var task Task
	if err := r.db.WithContext(ctx).Take(&task, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrTaskNotFound
		}
		return nil, err
	}
	return &task, nil
}

func (r *Repository) ListTasks(ctx context.Context, filter *TaskFilter) ([]*Task, int64, error) {
	query := r.db.WithContext(ctx).Model(&Task{})
	if filter != nil {
		if filter.Name != "" {

			query = query.Where("LOWER(name) LIKE LOWER(?)", "%"+filter.Name+"%")
		}
		if filter.Status != "" {
			query = query.Where("status = ?", filter.Status)
		}
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if total == 0 {
		return []*Task{}, 0, nil
	}

	if filter != nil && filter.Size > 0 {
		offset := 0
		if filter.Page > 1 {
			offset = (filter.Page - 1) * filter.Size
		}
		query = query.Offset(offset).Limit(filter.Size)
	}

	var tasks []*Task
	if err := query.Order("node_type ASC").Order("sort_order ASC").Order("updated_at DESC").Find(&tasks).Error; err != nil {
		return nil, 0, err
	}
	return tasks, total, nil
}

func (r *Repository) ListAllTasks(ctx context.Context) ([]*Task, error) {
	var tasks []*Task
	if err := r.db.WithContext(ctx).
		Order("sort_order ASC").
		Order("CASE WHEN parent_id IS NULL THEN 0 ELSE 1 END ASC").
		Order("node_type ASC").
		Order("name ASC").
		Find(&tasks).Error; err != nil {
		return nil, err
	}
	return tasks, nil
}

func (r *Repository) ListAllTaskMetadata(ctx context.Context) ([]*Task, error) {
	var tasks []*Task
	if err := r.db.WithContext(ctx).
		Select(
			"id", "parent_id", "node_type", "name", "description", "cluster_id", "engine_version",
			"mode", "status", "content_format", "job_name", "definition", "sort_order", "current_version",
			"created_by", "created_at", "updated_at",
		).
		Order("sort_order ASC").
		Order("CASE WHEN parent_id IS NULL THEN 0 ELSE 1 END ASC").
		Order("node_type ASC").
		Order("name ASC").
		Find(&tasks).Error; err != nil {
		return nil, err
	}
	return tasks, nil
}

func (r *Repository) GetTaskMetadataByIDs(ctx context.Context, ids []uint) (map[uint]*Task, error) {
	out := make(map[uint]*Task, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	seen := make(map[uint]struct{}, len(ids))
	unique := make([]uint, 0, len(ids))
	for _, id := range ids {
		if id == 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		unique = append(unique, id)
	}
	for start := 0; start < len(unique); start += 500 {
		end := min(start+500, len(unique))
		var batch []*Task
		if err := r.db.WithContext(ctx).
			Select(
				"id", "parent_id", "node_type", "name", "description", "cluster_id", "engine_version",
				"mode", "status", "content_format", "job_name", "definition", "sort_order", "current_version",
				"created_by", "created_at", "updated_at",
			).
			Where("id IN ?", unique[start:end]).
			Find(&batch).Error; err != nil {
			return nil, err
		}
		for _, item := range batch {
			if item != nil {
				out[item.ID] = item
			}
		}
	}
	return out, nil
}

func (r *Repository) UpdateTaskParentID(ctx context.Context, id uint, parentID *uint) error {
	result := r.db.WithContext(ctx).Model(&Task{}).Where("id = ?", id).Updates(map[string]interface{}{"parent_id": parentID})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrTaskNotFound
	}
	return nil
}

func (r *Repository) UpdateTasksParentID(ctx context.Context, taskIDs []uint, parentID uint) error {
	if len(taskIDs) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Model(&Task{}).Where("id IN ?", taskIDs).Update("parent_id", parentID).Error
}
func (r *Repository) UpdateTask(ctx context.Context, task *Task) error {
	result := r.db.WithContext(ctx).Save(task)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrTaskNotFound
	}
	return nil
}

func (r *Repository) ExistsSiblingTaskName(ctx context.Context, parentID *uint, name string, excludeID *uint) (bool, error) {
	query := r.db.WithContext(ctx).Model(&Task{}).Where("name = ?", strings.TrimSpace(name))
	if parentID == nil || *parentID == 0 {
		query = query.Where("parent_id IS NULL")
	} else {
		query = query.Where("parent_id = ?", *parentID)
	}
	if excludeID != nil && *excludeID > 0 {
		query = query.Where("id <> ?", *excludeID)
	}
	var count int64
	if err := query.Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

func (r *Repository) CreateTaskVersion(ctx context.Context, version *TaskVersion) error {
	return r.db.WithContext(ctx).Create(version).Error
}

func (r *Repository) ListTaskVersionsByTaskID(ctx context.Context, taskID uint) ([]*TaskVersion, error) {
	items, _, err := r.ListTaskVersionsByTaskIDPaginated(ctx, taskID, 0, 0)
	return items, err
}

func (r *Repository) ListTaskVersionsByTaskIDPaginated(ctx context.Context, taskID uint, page, size int) ([]*TaskVersion, int64, error) {
	query := r.db.WithContext(ctx).Model(&TaskVersion{}).Where("task_id = ?", taskID)
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if total == 0 {
		return []*TaskVersion{}, 0, nil
	}
	var versions []*TaskVersion
	if size > 0 {
		offset := 0
		if page > 1 {
			offset = (page - 1) * size
		}
		query = query.Offset(offset).Limit(size)
	}
	if err := query.Order("version DESC, created_at DESC").Find(&versions).Error; err != nil {
		return nil, 0, err
	}
	return versions, total, nil
}

func (r *Repository) GetTaskVersionByID(ctx context.Context, taskID uint, versionID uint) (*TaskVersion, error) {
	var version TaskVersion
	if err := r.db.WithContext(ctx).
		Where("task_id = ?", taskID).
		First(&version, versionID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrTaskVersionNotFound
		}
		return nil, err
	}
	return &version, nil
}

func (r *Repository) GetTaskVersionByVersion(ctx context.Context, taskID uint, version int) (*TaskVersion, error) {
	var item TaskVersion
	if err := r.db.WithContext(ctx).Where("task_id = ? AND version = ?", taskID, version).First(&item).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrTaskVersionNotFound
		}
		return nil, err
	}
	return &item, nil
}

func (r *Repository) HasScheduledJobInstanceInWindow(ctx context.Context, taskID uint, startedAt time.Time, finishedAt time.Time) (bool, error) {
	var count int64
	err := r.db.WithContext(ctx).Model(&JobInstance{}).
		Where("task_id = ?", taskID).
		Where("run_type = ?", RunTypeSchedule).
		Where("created_at >= ? AND created_at < ?", timex.Bound(startedAt), timex.Bound(finishedAt)).
		Count(&count).Error
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

func (r *Repository) GetLatestScheduledJobInstancesByTaskIDs(ctx context.Context, taskIDs []uint) (map[uint]*JobInstance, error) {
	result := make(map[uint]*JobInstance)
	if len(taskIDs) == 0 {
		return result, nil
	}
	type latestRow struct {
		TaskID   uint
		LatestID uint
	}
	for start := 0; start < len(taskIDs); start += 500 {
		end := min(start+500, len(taskIDs))
		var latest []latestRow
		if err := r.db.WithContext(ctx).Model(&JobInstance{}).
			Select("task_id, MAX(id) AS latest_id").
			Where("task_id IN ?", taskIDs[start:end]).
			Where("run_type = ?", RunTypeSchedule).
			Group("task_id").
			Scan(&latest).Error; err != nil {
			return nil, err
		}
		if len(latest) == 0 {
			continue
		}
		ids := make([]uint, 0, len(latest))
		for _, row := range latest {
			if row.LatestID > 0 {
				ids = append(ids, row.LatestID)
			}
		}
		if len(ids) == 0 {
			continue
		}
		var instances []*JobInstance
		if err := r.db.WithContext(ctx).
			Select("id", "task_id", "status", "run_type", "started_at", "finished_at", "created_at").
			Where("id IN ?", ids).
			Find(&instances).Error; err != nil {
			return nil, err
		}
		for _, item := range instances {
			if item != nil {
				result[item.TaskID] = item
			}
		}
	}
	return result, nil
}

func (r *Repository) DeleteTaskVersion(ctx context.Context, taskID uint, versionID uint) error {
	result := r.db.WithContext(ctx).
		Where("task_id = ?", taskID).
		Delete(&TaskVersion{}, versionID)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrTaskVersionNotFound
	}
	return nil
}

func (r *Repository) CreateJobInstance(ctx context.Context, instance *JobInstance) error {
	if err := r.db.WithContext(ctx).Create(instance).Error; err != nil {
		return err
	}
	if instance != nil {
		r.notifyJobMutated(instance.ID)
	}
	return nil
}

func (r *Repository) GetJobInstanceByID(ctx context.Context, id uint) (*JobInstance, error) {
	var instance JobInstance
	if err := r.db.WithContext(ctx).First(&instance, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrJobInstanceNotFound
		}
		return nil, err
	}
	return &instance, nil
}

func (r *Repository) GetJobInstanceByIDForOwner(ctx context.Context, id, ownerUserID uint, includeAll bool) (*JobInstance, error) {
	query := r.db.WithContext(ctx).Where("id = ?", id)
	if !includeAll {
		query = query.Where("created_by = ?", ownerUserID)
	}
	var instance JobInstance
	if err := query.Take(&instance).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrJobInstanceNotFound
		}
		return nil, err
	}
	return &instance, nil
}

func jobListSubmitSpecSelect(dialect string) string {
	switch dialect {
	case "mysql":
		return "JSON_REMOVE(submit_spec, '$.submitted_content')"
	case "postgres":
		return "submit_spec::jsonb - 'submitted_content'"
	default:
		return "CASE WHEN json_valid(submit_spec) THEN json_remove(submit_spec, '$.submitted_content') ELSE submit_spec END"
	}
}

func jobListSelectColumns(dialect string) []string {
	return []string{
		"id", "execution_id", "task_id", "task_version", "run_type", "platform_job_id", "engine_job_id",
		"external_run_pending", "external_run_key", "external_next_id", "external_revision", "recovered_from_instance_id", "status", "cluster_id", "job_mode", "source", "task_deleted_at",
		"last_synced_at", "sync_state", "sync_fail_count", "result_preview", "error_message", "started_at",
		"finished_at", "created_by", "created_at", "updated_at", "external_ref", "attach_generation",
		jobListSubmitSpecSelect(dialect) + " AS submit_spec",
	}
}

func jobMetricSortColumn(sortKey string) string {
	switch strings.ToLower(strings.TrimSpace(sortKey)) {
	case jobListSortReadTotal:
		return "read_total"
	case jobListSortWriteTotal:
		return "write_total"
	case jobListSortReadRate:
		return "read_rate"
	case jobListSortWriteRate, jobListSortRate:
		return "write_rate"
	default:
		return ""
	}
}

func (r *Repository) listJobsByMetric(ctx context.Context, filter *JobFilter, column string) ([]*JobInstance, int64, error) {
	var counts struct {
		Total        int64
		NonNullTotal int64
	}
	countQuery := r.applyJobFilter(ctx, r.db.WithContext(ctx).Model(&JobInstance{}), filter, true)
	if err := countQuery.Select("COUNT(*) AS total, COUNT(" + column + ") AS non_null_total").Scan(&counts).Error; err != nil {
		return nil, 0, err
	}
	if counts.Total == 0 {
		return []*JobInstance{}, 0, nil
	}

	direction := "DESC"
	if strings.EqualFold(filter.Order, "asc") {
		direction = "ASC"
	}
	selectCols := jobListSelectColumns(r.db.Dialector.Name())

	size := filter.Size
	offset := 0
	if size > 0 && filter.Page > 1 {
		if int64(filter.Page-1) > counts.Total/int64(size) {
			return []*JobInstance{}, counts.Total, nil
		}
		offset = (filter.Page - 1) * size
	}
	if size > 0 && int64(offset) >= counts.Total {
		return []*JobInstance{}, counts.Total, nil
	}

	var items []*JobInstance
	if counts.NonNullTotal > 0 && (size <= 0 || int64(offset) < counts.NonNullTotal) {
		q := r.applyJobFilter(ctx, r.db.WithContext(ctx).Model(&JobInstance{}), filter, true).
			Where(column + " IS NOT NULL").
			Order(column + " " + direction).
			Order("id DESC").
			Select(selectCols)
		if size > 0 {
			q = q.Offset(offset).Limit(size)
		}
		if err := q.Find(&items).Error; err != nil {
			return nil, 0, err
		}
	}

	needNull := false
	nullOffset := 0
	nullLimit := 0
	if size <= 0 {
		needNull = counts.Total > counts.NonNullTotal
	} else if int64(offset) >= counts.NonNullTotal {
		needNull = true
		nullOffset = offset - int(counts.NonNullTotal)
		nullLimit = size
	} else if len(items) < size && counts.Total > counts.NonNullTotal {
		needNull = true
		nullOffset = 0
		nullLimit = size - len(items)
	}

	if needNull {
		var nullItems []*JobInstance
		q := r.applyJobFilter(ctx, r.db.WithContext(ctx).Model(&JobInstance{}), filter, true).
			Where(column + " IS NULL").
			Order("id DESC").
			Select(selectCols)
		if size > 0 {
			q = q.Offset(nullOffset).Limit(nullLimit)
		}
		if err := q.Find(&nullItems).Error; err != nil {
			return nil, 0, err
		}
		if len(items) == 0 {
			items = nullItems
		} else if len(nullItems) > 0 {
			seen := make(map[uint]struct{}, len(items))
			for _, item := range items {
				seen[item.ID] = struct{}{}
			}
			for _, item := range nullItems {
				if _, exists := seen[item.ID]; !exists {
					items = append(items, item)
				}
			}
		}
	}

	if items == nil {
		items = []*JobInstance{}
	}
	return items, counts.Total, nil
}

func (r *Repository) listClusterIDsByEnvironment(ctx context.Context, env string) ([]uint, error) {
	var rows []struct {
		ID          uint
		Environment *string
	}
	query := r.db.WithContext(ctx).Table("clusters").Select("id, environment")
	if env == "unset" {
		query = query.Where("environment = '' OR environment IS NULL")
	}
	if err := query.Scan(&rows).Error; err != nil {
		return nil, err
	}
	ids := make([]uint, 0, len(rows))
	for _, row := range rows {
		raw := ""
		if row.Environment != nil {
			raw = *row.Environment
		}
		if env == "unset" {
			if strings.TrimSpace(raw) == "" {
				ids = append(ids, row.ID)
			}
			continue
		}
		parsed, err := environment.Parse(raw)
		if err == nil && parsed == env {
			ids = append(ids, row.ID)
		}
	}
	return ids, nil
}

func (r *Repository) mapClusterEnvironments(ctx context.Context, clusterIDs []uint) map[uint]string {
	if r == nil || r.db == nil || len(clusterIDs) == 0 {
		return nil
	}
	uniqueIDs := make([]uint, 0, len(clusterIDs))
	seen := make(map[uint]struct{}, len(clusterIDs))
	for _, id := range clusterIDs {
		if id == 0 {
			continue
		}
		if _, exists := seen[id]; exists {
			continue
		}
		seen[id] = struct{}{}
		uniqueIDs = append(uniqueIDs, id)
	}
	if len(uniqueIDs) == 0 {
		return nil
	}
	var rows []struct {
		ID          uint
		Environment *string
	}
	if err := r.db.WithContext(ctx).Table("clusters").Select("id, environment").Where("id IN ?", uniqueIDs).Scan(&rows).Error; err != nil {
		return nil
	}
	out := make(map[uint]string, len(rows))
	for _, row := range rows {
		if row.Environment == nil {
			continue
		}
		parsed, err := environment.Parse(*row.Environment)
		if err == nil && parsed != "" {
			out[row.ID] = parsed
		}
	}
	return out
}

func (r *Repository) resolveJobClusterFilter(ctx context.Context, filter *JobFilter) error {
	if filter == nil {
		return nil
	}
	env, err := parseJobEnvironmentFilter(filter.Environment)
	if err != nil {
		return err
	}
	filter.Environment = env
	if env == "" || filter.EmptyClusterMatch || len(filter.ClusterIDs) > 0 {
		return nil
	}
	ids, err := r.listClusterIDsByEnvironment(ctx, env)
	if err != nil {
		return err
	}
	if filter.ClusterID > 0 {
		matched := false
		for _, id := range ids {
			if id == filter.ClusterID {
				matched = true
				break
			}
		}
		if !matched {
			filter.ClusterIDs = nil
			filter.EmptyClusterMatch = true
			return nil
		}
		filter.ClusterIDs = []uint{filter.ClusterID}
		return nil
	}
	if len(ids) == 0 {
		filter.ClusterIDs = nil
		filter.EmptyClusterMatch = true
		return nil
	}
	filter.ClusterIDs = ids
	return nil
}

func (r *Repository) ListJobInstances(ctx context.Context, filter *JobFilter) ([]*JobInstance, int64, error) {
	if filter != nil {
		clone := *filter
		filter = &clone
		if err := r.resolveJobClusterFilter(ctx, filter); err != nil {
			return nil, 0, err
		}
		if filter.EmptyClusterMatch {
			return []*JobInstance{}, 0, nil
		}
		if column := jobMetricSortColumn(filter.Sort); column != "" {
			return r.listJobsByMetric(ctx, filter, column)
		}
	}
	query := r.applyJobFilter(ctx, r.db.WithContext(ctx).Model(&JobInstance{}), filter, true)

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if total == 0 {
		return []*JobInstance{}, 0, nil
	}

	if filter != nil && filter.Size > 0 {
		offset := 0
		if filter.Page > 1 {
			offset = (filter.Page - 1) * filter.Size
		}
		query = query.Offset(offset).Limit(filter.Size)
	}

	var instances []*JobInstance
	if err := applyJobListOrder(query.Select(jobListSelectColumns(r.db.Dialector.Name())), filter).Find(&instances).Error; err != nil {
		return nil, 0, err
	}
	return instances, total, nil
}

func (r *Repository) CountJobInstances(ctx context.Context, filter *JobFilter) (int64, error) {
	if filter != nil {
		clone := *filter
		filter = &clone
		if err := r.resolveJobClusterFilter(ctx, filter); err != nil {
			return 0, err
		}
		if filter.EmptyClusterMatch {
			return 0, nil
		}
	}
	query := r.applyJobFilter(ctx, r.db.WithContext(ctx).Model(&JobInstance{}), filter, true)
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return 0, err
	}
	return total, nil
}
func (r *Repository) CountJobInstancesByStatus(ctx context.Context, filter *JobFilter) (map[JobStatus]int64, error) {
	if filter != nil {
		clone := *filter
		filter = &clone
		if err := r.resolveJobClusterFilter(ctx, filter); err != nil {
			return nil, err
		}
		if filter.EmptyClusterMatch {
			return map[JobStatus]int64{}, nil
		}
	}
	type row struct {
		Status JobStatus
		Total  int64
	}
	var rows []row
	query := r.applyJobFilter(ctx, r.db.WithContext(ctx).Model(&JobInstance{}), filter, false)
	if err := query.Select("status, COUNT(*) AS total").Group("status").Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[JobStatus]int64, len(rows))
	for _, item := range rows {
		out[item.Status] = item.Total
	}
	return out, nil
}

func (r *Repository) applyJobFilter(ctx context.Context, query *gorm.DB, filter *JobFilter, withStatus bool) *gorm.DB {
	if filter == nil || (filter.JobID == 0 && !filter.includeExternalHistory) {
		query = query.Where("external_next_id IS NULL")
	}
	if filter == nil {
		return query
	}
	if !filter.IncludeAll {

		if len(filter.VisibleTaskIDs) > 0 {
			query = query.Where("(source = ? OR created_by = ? OR (task_id IN ? AND task_deleted_at IS NULL))",
				JobSourceExternal, filter.OwnerUserID, filter.VisibleTaskIDs)
		} else {
			query = query.Where("(source = ? OR created_by = ?)", JobSourceExternal, filter.OwnerUserID)
		}
	}
	if filter.JobID > 0 {
		query = query.Where("id = ?", filter.JobID)
	}
	if filter.TaskID > 0 {

		query = query.Where("task_id = ? AND task_deleted_at IS NULL", filter.TaskID)
	}
	if filter.Source != "" {
		query = query.Where("source = ?", filter.Source)
	}
	if len(filter.IDs) > 0 {
		query = query.Where("id IN ?", filter.IDs)
	}
	if filter.FinishedAfter != nil {
		query = query.Where("finished_at IS NOT NULL AND finished_at >= ?", timex.Bound(*filter.FinishedAfter))
	}
	if filter.FinishedBefore != nil {
		query = query.Where("finished_at IS NOT NULL AND finished_at < ?", timex.Bound(*filter.FinishedBefore))
	}

	if filter.ActiveFrom != nil {
		query = query.Where("(finished_at IS NULL OR finished_at >= ?)", timex.Bound(*filter.ActiveFrom))
	}
	if filter.ActiveTo != nil {
		query = query.Where("(started_at IS NULL OR started_at <= ?)", timex.Bound(*filter.ActiveTo))
	}
	if filter.RunType != "" {
		query = query.Where("run_type = ?", filter.RunType)
	}
	if len(filter.ExcludeRunTypes) > 0 {
		query = query.Where("run_type NOT IN ?", filter.ExcludeRunTypes)
	}
	if strings.TrimSpace(filter.PlatformJobID) != "" {
		query = query.Where("platform_job_id = ?", strings.TrimSpace(filter.PlatformJobID))
	}
	if strings.TrimSpace(filter.EngineJobID) != "" {
		query = query.Where("engine_job_id = ?", strings.TrimSpace(filter.EngineJobID))
	}
	if withStatus && len(filter.Statuses) > 0 {
		query = query.Where("status IN ?", filter.Statuses)
	}
	if filter.Mode != "" {
		query = query.Where("job_mode = ?", filter.Mode)
	}
	if filter.EmptyClusterMatch {
		return query.Where("1 = 0")
	}
	if filter.ClusterID > 0 {
		query = query.Where("cluster_id = ?", filter.ClusterID)
	}
	if len(filter.ClusterIDs) > 0 {
		query = query.Where("cluster_id IN ?", filter.ClusterIDs)
	}
	if sinkTable := strings.TrimSpace(filter.SinkTable); sinkTable != "" {
		query = r.applyJobTableFilter(query, JobTableSideSink, sinkTable, filter.ClusterID, filter.TaskID)
	}
	if sourceTable := strings.TrimSpace(filter.SourceTable); sourceTable != "" {
		query = r.applyJobTableFilter(query, JobTableSideSource, sourceTable, filter.ClusterID, filter.TaskID)
	}
	return r.applyJobKeywordFilter(ctx, query, filter)
}

func escapeJobLikePattern(keyword string) string {
	return "%" + strings.NewReplacer("!", "!!", "_", "!_", "%", "!%").Replace(keyword) + "%"
}

func (r *Repository) applyJobTableFilter(query *gorm.DB, side JobTableSide, needle string, clusterID, taskID uint) *gorm.DB {
	pattern := escapeJobLikePattern(needle)
	var prefix strings.Builder
	var prefixArgs []any
	if taskID > 0 {
		prefix.WriteString("task_id = ? AND ")
		prefixArgs = append(prefixArgs, taskID)
	}
	if clusterID > 0 {
		prefix.WriteString("cluster_id = ? AND ")
		prefixArgs = append(prefixArgs, clusterID)
	}
	prefix.WriteString("side = ?")
	prefixArgs = append(prefixArgs, side)

	branch1 := "SELECT job_instance_id FROM sync_job_tables WHERE " + prefix.String() + " AND table_path <> '' AND LOWER(table_path) LIKE LOWER(?) ESCAPE '!'"
	branch2 := "SELECT job_instance_id FROM sync_job_tables WHERE " + prefix.String() + " AND table_path = '' AND LOWER(long_table_path) LIKE LOWER(?) ESCAPE '!'"
	args := make([]any, 0, len(prefixArgs)*2+2)
	args = append(args, prefixArgs...)
	args = append(args, pattern)
	args = append(args, prefixArgs...)
	args = append(args, pattern)
	return query.Where("id IN (SELECT job_instance_id FROM ("+branch1+" UNION "+branch2+") AS tbl_jobs)", args...)
}

func (r *Repository) applyJobKeywordFilter(ctx context.Context, query *gorm.DB, filter *JobFilter) *gorm.DB {
	keyword := strings.TrimSpace(filter.Keyword)
	if keyword == "" {
		return query
	}
	pattern := escapeJobLikePattern(keyword)
	if filter.TaskID > 0 || filter.JobID > 0 || len(filter.IDs) > 0 {
		var scopePrefix string
		var scopeArgs []any
		if filter.TaskID > 0 {
			scopePrefix = "task_id = ? AND "
			scopeArgs = append(scopeArgs, filter.TaskID)
		}
		tableBranch1 := "SELECT job_instance_id FROM sync_job_tables WHERE " + scopePrefix + "side IN ('sink', 'source') AND table_path <> '' AND LOWER(table_path) LIKE LOWER(?) ESCAPE '!'"
		tableBranch2 := "SELECT job_instance_id FROM sync_job_tables WHERE " + scopePrefix + "side IN ('sink', 'source') AND table_path = '' AND LOWER(long_table_path) LIKE LOWER(?) ESCAPE '!'"
		tableSubquery := "SELECT job_instance_id FROM (" + tableBranch1 + " UNION " + tableBranch2 + ") AS kw_tables"

		if filter.Source == JobSourceExternal {
			args := make([]any, 0, 3+len(scopeArgs)*2+2)
			args = append(args, pattern, keyword, keyword)
			args = append(args, scopeArgs...)
			args = append(args, pattern)
			args = append(args, scopeArgs...)
			args = append(args, pattern)
			return query.Where(
				"(LOWER(COALESCE(long_job_name, job_name)) LIKE LOWER(?) ESCAPE '!' OR engine_job_id = ? OR platform_job_id = ? OR id IN ("+tableSubquery+"))",
				args...,
			)
		}
		taskIDs := r.db.WithContext(ctx).Model(&Task{}).Select("id").Where("LOWER(name) LIKE LOWER(?) ESCAPE '!'", pattern)
		if filter.TaskID > 0 {
			taskIDs = taskIDs.Where("id = ?", filter.TaskID)
		}
		args := make([]any, 0, 4+len(scopeArgs)*2+2)
		args = append(args, pattern, taskIDs, keyword, keyword)
		args = append(args, scopeArgs...)
		args = append(args, pattern)
		args = append(args, scopeArgs...)
		args = append(args, pattern)
		return query.Where(
			"(LOWER(COALESCE(long_job_name, job_name)) LIKE LOWER(?) ESCAPE '!' OR task_id IN (?) OR engine_job_id = ? OR platform_job_id = ? OR id IN ("+tableSubquery+"))",
			args...,
		)
	}

	branches := make([]string, 0, 7)
	args := make([]any, 0, 9)
	branches = append(branches, "SELECT id FROM sync_job_instances WHERE engine_job_id = ?")
	args = append(args, keyword)
	branches = append(branches, "SELECT id FROM sync_job_instances WHERE platform_job_id = ?")
	args = append(args, keyword)
	if filter.Source != "" {
		branches = append(branches, "SELECT id FROM sync_job_instances WHERE source = ? AND job_name <> '' AND LOWER(job_name) LIKE LOWER(?) ESCAPE '!'")
		args = append(args, filter.Source, pattern)
	} else {
		branches = append(branches, "SELECT id FROM sync_job_instances WHERE job_name <> '' AND LOWER(job_name) LIKE LOWER(?) ESCAPE '!'")
		args = append(args, pattern)
	}
	sources := []JobSource{JobSourceSTX, JobSourceExternal}
	if filter.Source != "" {
		sources = []JobSource{filter.Source}
	}
	branches = append(branches, "SELECT id FROM sync_job_instances WHERE source IN ? AND job_name = '' AND LOWER(long_job_name) LIKE LOWER(?) ESCAPE '!'")
	args = append(args, sources, pattern)
	if filter.Source != JobSourceExternal {
		branches = append(branches, "SELECT j.id FROM sync_job_instances AS j INNER JOIN sync_tasks AS t ON j.task_id = t.id WHERE LOWER(t.name) LIKE LOWER(?) ESCAPE '!'")
		args = append(args, pattern)
	}
	var tableScopePrefix string
	var tableScopeArgs []any
	if filter.ClusterID > 0 {
		tableScopePrefix = "cluster_id = ? AND "
		tableScopeArgs = append(tableScopeArgs, filter.ClusterID)
	}
	branches = append(branches, "SELECT job_instance_id AS id FROM sync_job_tables WHERE "+tableScopePrefix+"side IN ('sink', 'source') AND table_path <> '' AND LOWER(table_path) LIKE LOWER(?) ESCAPE '!'")
	args = append(args, append(append([]any{}, tableScopeArgs...), pattern)...)
	branches = append(branches, "SELECT job_instance_id AS id FROM sync_job_tables WHERE "+tableScopePrefix+"side IN ('sink', 'source') AND table_path = '' AND LOWER(long_table_path) LIKE LOWER(?) ESCAPE '!'")
	args = append(args, append(append([]any{}, tableScopeArgs...), pattern)...)

	return query.Where("id IN (SELECT id FROM ("+strings.Join(branches, " UNION ")+") AS kw_jobs)", args...)
}

func applyJobListOrder(query *gorm.DB, filter *JobFilter) *gorm.DB {
	sortKey, desc := "", true
	if filter != nil {
		sortKey = filter.Sort
		desc = !strings.EqualFold(filter.Order, "asc")
	}
	direction := "DESC"
	if !desc {
		direction = "ASC"
	}

	switch sortKey {
	case jobListSortAttention:
		return query.Order(jobAttentionOrderExpr()).Order("sort_started_at DESC").Order("id DESC")
	case jobListSortStartedAt:
		return query.Order("sort_started_at " + direction).Order("id " + direction)
	case jobListSortFinishedAt:
		return query.Order("CASE WHEN finished_at IS NULL THEN 1 ELSE 0 END").
			Order("finished_at " + direction).Order("id " + direction)
	case jobListSortDuration:
		return query.Order(jobDurationOrderExpr(query.Dialector.Name()) + " " + direction).
			Order("id " + direction)
	case jobListSortCreatedAt:
		return query.Order("created_at " + direction).Order("id " + direction)
	default:
		return query.Order("created_at DESC").Order("id DESC")
	}
}

func jobDurationOrderExpr(dialect string) string {
	switch dialect {
	case "mysql":
		return "TIMESTAMPDIFF(SECOND, sort_started_at, COALESCE(finished_at, NOW()))"
	case "postgres":
		return "EXTRACT(EPOCH FROM (COALESCE(finished_at, NOW()) - sort_started_at))"
	default:
		return "julianday(COALESCE(finished_at, CURRENT_TIMESTAMP)) - julianday(sort_started_at)"
	}
}

func (r *Repository) GetTaskNamesByIDs(ctx context.Context, ids []uint) (map[uint]string, error) {
	out := map[uint]string{}
	if len(ids) == 0 {
		return out, nil
	}
	var rows []struct {
		ID   uint
		Name string
	}
	if err := r.db.WithContext(ctx).Model(&Task{}).Select("id, name").Where("id IN ?", ids).Scan(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.ID] = row.Name
	}
	return out, nil
}

func (r *Repository) BackfillJobDimensions(ctx context.Context, batch int) (int, error) {
	if batch <= 0 {
		batch = 500
	}
	updated := 0
	lastID := uint(0)
	taskCache := map[uint]*Task{}
	for {
		var jobs []*JobInstance
		err := r.db.WithContext(ctx).
			Select("id", "task_id", "cluster_id", "job_mode", "submit_spec").
			Where("id > ?", lastID).
			Where("(cluster_id IS NULL OR cluster_id = 0 OR job_mode IS NULL OR job_mode = '')").
			Where("source <> ?", JobSourceExternal).
			Order("id ASC").Limit(batch).Find(&jobs).Error
		if err != nil {
			return updated, err
		}
		if len(jobs) == 0 {
			return updated, nil
		}
		for _, job := range jobs {
			lastID = job.ID
			beforeCluster, beforeMode := job.ClusterID, job.JobMode
			fillJobDimensions(job)
			if (job.ClusterID == 0 || job.JobMode == "") && job.TaskID > 0 {
				task, ok := taskCache[job.TaskID]
				if !ok {
					task = &Task{}
					if err := r.db.WithContext(ctx).Select("id", "cluster_id", "mode").First(task, job.TaskID).Error; err != nil {
						task = nil
					}
					taskCache[job.TaskID] = task
				}
				if task != nil {
					if job.ClusterID == 0 {
						job.ClusterID = task.ClusterID
					}
					if job.JobMode == "" {
						job.JobMode = normalizeJobMode(string(task.Mode))
					}
				}
			}
			if job.ClusterID == beforeCluster && job.JobMode == beforeMode {
				continue
			}

			if err := r.db.WithContext(ctx).Model(&JobInstance{}).Where("id = ?", job.ID).
				UpdateColumns(map[string]interface{}{"cluster_id": job.ClusterID, "job_mode": job.JobMode}).Error; err != nil {
				return updated, err
			}
			if job.ClusterID != beforeCluster {
				if err := r.db.WithContext(ctx).Model(&JobTable{}).Where("job_instance_id = ?", job.ID).
					UpdateColumn("cluster_id", job.ClusterID).Error; err != nil {
					return updated, err
				}
			}
			updated++
		}
	}
}

func (r *Repository) ListRecentFailedJobsWithoutError(ctx context.Context, since time.Time, limit int) ([]*JobInstance, error) {
	if limit <= 0 {
		limit = 20
	}
	var instances []*JobInstance
	err := r.db.WithContext(ctx).
		Where("status = ?", JobStatusFailed).
		Where("engine_job_id <> ''").
		Where("(error_message IS NULL OR error_message = '')").
		Where("finished_at IS NOT NULL AND finished_at >= ?", timex.Bound(since)).
		Order("finished_at DESC").
		Limit(limit).
		Find(&instances).Error
	return instances, err
}

func (r *Repository) ListNonTerminalJobInstances(ctx context.Context, limit int) ([]*JobInstance, error) {
	if limit <= 0 {
		limit = 500
	}
	active := []JobStatus{
		JobStatusPending,
		JobStatusRunning,
		JobStatusCancelRequested,
		JobStatusCancelling,
		JobStatusDoingSavepoint,
		JobStatusFailing,
	}
	var instances []*JobInstance
	err := r.db.WithContext(ctx).
		Where("status IN ?", active).
		Where("engine_job_id <> ''").
		Order("updated_at ASC").
		Limit(limit).
		Find(&instances).Error
	if err != nil {
		return nil, err
	}
	return instances, nil
}

func (r *Repository) listReconcileJobsAfterID(ctx context.Context, afterID uint, limit int) ([]*JobInstance, error) {
	if limit <= 0 {
		limit = 500
	}
	active := []JobStatus{
		JobStatusPending,
		JobStatusRunning,
		JobStatusCancelRequested,
		JobStatusCancelling,
		JobStatusDoingSavepoint,
		JobStatusFailing,
	}
	var instances []*JobInstance
	err := r.db.WithContext(ctx).
		Where("id > ?", afterID).
		Where("(status IN ? OR (source = ? AND external_run_pending = ? AND external_next_id IS NULL))", active, JobSourceExternal, true).
		Where("engine_job_id <> ''").
		Order("id ASC").
		Limit(limit).
		Find(&instances).Error
	if err != nil {
		return nil, err
	}
	return instances, nil
}

func (r *Repository) ListRecentTerminalJobInstances(ctx context.Context, limit int, since time.Time) ([]*JobInstance, error) {
	if limit <= 0 {
		limit = 100
	}
	terminal := []JobStatus{
		JobStatusSuccess,
		JobStatusFailed,
		JobStatusCanceled,
		JobStatusSavepointDone,
	}
	var instances []*JobInstance
	q := r.db.WithContext(ctx).
		Where("external_next_id IS NULL").
		Where("status IN ?", terminal).
		Where("engine_job_id <> ''")
	if !since.IsZero() {
		q = q.Where("updated_at >= ?", since)
	}
	err := q.Order("updated_at DESC").Limit(limit).Find(&instances).Error
	if err != nil {
		return nil, err
	}
	return instances, nil
}

func (r *Repository) prepareJobUpdates(ctx context.Context, id uint, updates map[string]any) (*JobInstance, error) {
	if _, computed := updates["sort_started_at"]; computed {
		return nil, nil
	}
	for _, field := range []string{"submit_spec", "result_preview", "status", "started_at", "finished_at", "created_at"} {
		if _, changed := updates[field]; !changed {
			continue
		}
		var job JobInstance
		if err := r.db.WithContext(ctx).Select("id", "task_id", "cluster_id", "status", "started_at", "created_at", "updated_at", "finished_at", "result_preview", jobListSubmitSpecSelect(r.db.Dialector.Name())+" AS submit_spec").Where("id = ?", id).Take(&job).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, ErrJobInstanceNotFound
			}
			return nil, err
		}
		applyJobDerivedUpdates(&job, updates)
		return &job, nil
	}
	return nil, nil
}

func coerceJobUpdateUint(raw any) (uint, bool) {
	switch typed := raw.(type) {
	case uint:
		return typed, true
	case int:
		if typed >= 0 {
			return uint(typed), true
		}
	case int64:
		if typed >= 0 {
			return uint(typed), true
		}
	case uint64:
		return uint(typed), true
	}
	return 0, false
}

func (r *Repository) syncJobTablesFromUpdates(ctx context.Context, id uint, loaded *JobInstance, updates map[string]any) error {
	rawPreview, hasPreview := updates["result_preview"]
	if !hasPreview {
		return nil
	}
	preview := coerceJobUpdateJSONMap(rawPreview)
	var jobDag, metrics map[string]interface{}
	if preview != nil {
		jobDag = asJobStringAnyMap(preview["job_dag"])
		metrics = asJobStringAnyMap(preview["metrics"])
	}
	var taskID, clusterID uint
	if loaded != nil {
		taskID = loaded.TaskID
		clusterID = loaded.ClusterID
		if clusterID == 0 {
			clusterID = uintValue(loaded.SubmitSpec, "cluster_id")
		}
	} else if len(jobDag) > 0 || len(metrics) > 0 {
		var meta JobInstance
		if err := r.db.WithContext(ctx).Select("id", "task_id", "cluster_id").Where("id = ?", id).Take(&meta).Error; err == nil {
			taskID = meta.TaskID
			clusterID = meta.ClusterID
		}
	}
	if rawTaskID, ok := updates["task_id"]; ok {
		if tid, ok := coerceJobUpdateUint(rawTaskID); ok {
			taskID = tid
		}
	}
	if rawClusterID, ok := updates["cluster_id"]; ok {
		if cid, ok := coerceJobUpdateUint(rawClusterID); ok {
			clusterID = cid
		}
	}
	desired := ExtractJobTablesFromParts(id, taskID, clusterID, jobDag, metrics)
	return SyncJobTablesWithDB(r.db.WithContext(ctx), id, desired)
}

func (r *Repository) UpdateJobSyncMetadata(ctx context.Context, id uint, updates map[string]any) error {
	if len(updates) == 0 {
		return nil
	}
	loaded, err := r.prepareJobUpdates(ctx, id, updates)
	if err != nil {
		return err
	}
	if err := r.db.WithContext(ctx).Model(&JobInstance{}).Where("id = ?", id).Updates(updates).Error; err != nil {
		return err
	}
	if err := r.syncJobTablesFromUpdates(ctx, id, loaded, updates); err != nil {
		return err
	}
	r.notifyJobMutated(id)
	return nil
}

func (r *Repository) FindJobInstancesBySubmitSpecSubstring(ctx context.Context, needle string, limit int) ([]*JobInstance, error) {
	needle = strings.TrimSpace(needle)
	if needle == "" {
		return nil, nil
	}
	if limit <= 0 {
		limit = 20
	}
	escaped := strings.NewReplacer(`!`, `!!`, `%`, `!%`, `_`, `!_`).Replace(needle)
	pattern := "%" + escaped + "%"
	var instances []*JobInstance
	query := r.db.WithContext(ctx)
	switch r.db.Dialector.Name() {
	case "mysql":
		query = query.Where(`CAST(submit_spec AS CHAR) LIKE ? ESCAPE '!'`, pattern)
	default:
		query = query.Where(`CAST(submit_spec AS TEXT) LIKE ? ESCAPE '!'`, pattern)
	}
	if err := query.Order("id DESC").Limit(limit).Find(&instances).Error; err != nil {
		return nil, err
	}
	return instances, nil
}

func (r *Repository) UpdateJobStatus(ctx context.Context, id uint, expected []JobStatus, updates map[string]any) error {
	return r.updateJobStatus(ctx, id, expected, updates, nil)
}

func (r *Repository) updateObservedJob(ctx context.Context, job *JobInstance, expected []JobStatus, updates map[string]any) error {
	return r.updateJobStatus(ctx, job.ID, expected, updates, job)
}

func (r *Repository) updateJobStatus(ctx context.Context, id uint, expected []JobStatus, updates map[string]any, observed *JobInstance) error {
	if len(expected) == 0 {
		return ErrJobStatusChanged
	}
	loaded, err := r.prepareJobUpdates(ctx, id, updates)
	if err != nil {
		return err
	}
	query := r.db.WithContext(ctx).Model(&JobInstance{}).
		Where("id = ? AND status IN ? AND external_next_id IS NULL", id, expected)
	if observed != nil && observed.AttachGeneration > 0 && updates["status"] == JobStatusCancelRequested {
		query = query.Where("attach_generation = ?", observed.AttachGeneration)
	}
	external := observed != nil && observed.Source == JobSourceExternal
	if external {
		query = query.Where("external_revision = ?", observed.ExternalRevision)
		if _, changesPending := updates["external_run_pending"]; !changesPending {
			query = query.Where("external_run_pending = ?", false)
		}
		updates["external_revision"] = gorm.Expr("external_revision + 1")
	}
	result := query.Updates(updates)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		if _, err := r.GetJobInstanceByID(ctx, id); err != nil {
			return err
		}
		return ErrJobStatusChanged
	}
	if external {
		observed.ExternalRevision++
	}
	if err := r.syncJobTablesFromUpdates(ctx, id, loaded, updates); err != nil {
		return err
	}
	r.notifyJobMutated(id)
	return nil
}

func (r *Repository) GetPreviewJobInstanceByPlatformOrEngineJobID(ctx context.Context, platformJobID string, engineJobID string) (*JobInstance, error) {
	query := r.db.WithContext(ctx).Where("run_type = ?", RunTypePreview)
	if strings.TrimSpace(platformJobID) != "" {
		query = query.Where("platform_job_id = ?", strings.TrimSpace(platformJobID))
	} else if strings.TrimSpace(engineJobID) != "" {
		query = query.Where("engine_job_id = ?", strings.TrimSpace(engineJobID))
	} else {
		return nil, ErrJobInstanceNotFound
	}
	var instance JobInstance
	if err := query.Order("created_at DESC, id DESC").Take(&instance).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrJobInstanceNotFound
		}
		return nil, err
	}
	return &instance, nil
}

func (r *Repository) UpdateJobInstance(ctx context.Context, instance *JobInstance) error {
	fillJobDimensions(instance)
	fillJobListColumns(instance)
	result := r.db.WithContext(ctx).Model(instance).Select("*").Omit("GuardID", "AttachGeneration").Updates(instance)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrJobInstanceNotFound
	}
	if instance.ResultPreview != nil {
		if err := SyncJobTablesWithDB(r.db.WithContext(ctx), instance.ID, ExtractJobTables(instance)); err != nil {
			return err
		}
	}
	r.notifyJobMutated(instance.ID)
	return nil
}

func (r *Repository) CreatePreviewSession(ctx context.Context, session *PreviewSession) error {
	return r.db.WithContext(ctx).Create(session).Error
}

func (r *Repository) GetPreviewSessionByJobInstanceID(ctx context.Context, jobInstanceID uint) (*PreviewSession, error) {
	var session PreviewSession
	if err := r.db.WithContext(ctx).Where("job_instance_id = ?", jobInstanceID).First(&session).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrPreviewSessionNotFound
		}
		return nil, err
	}
	return &session, nil
}

func (r *Repository) UpdatePreviewSession(ctx context.Context, session *PreviewSession) error {
	result := r.db.WithContext(ctx).Save(session)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrJobInstanceNotFound
	}
	return nil
}

func (r *Repository) UpdatePreviewSessionColumns(ctx context.Context, sessionID uint, updates map[string]any) error {
	return r.db.WithContext(ctx).Model(&PreviewSession{}).Where("id = ?", sessionID).Updates(updates).Error
}

func (r *Repository) GetPreviewTableByPath(ctx context.Context, sessionID uint, tablePath string) (*PreviewTable, error) {
	var table PreviewTable
	if err := r.db.WithContext(ctx).Where("session_id = ? AND table_path = ?", sessionID, strings.TrimSpace(tablePath)).First(&table).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrTaskNotFound
		}
		return nil, err
	}
	return &table, nil
}

func (r *Repository) CreatePreviewTable(ctx context.Context, table *PreviewTable) error {
	return r.db.WithContext(ctx).Create(table).Error
}

func (r *Repository) UpdatePreviewTable(ctx context.Context, table *PreviewTable) error {
	result := r.db.WithContext(ctx).Save(table)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrTaskNotFound
	}
	return nil
}

func (r *Repository) CreatePreviewRows(ctx context.Context, rows []*PreviewRow) error {
	if len(rows) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).CreateInBatches(&rows, 200).Error
}

func (r *Repository) DeletePreviewRowsByTableID(ctx context.Context, tableID uint) error {
	return r.db.WithContext(ctx).Where("table_id = ?", tableID).Delete(&PreviewRow{}).Error
}

func (r *Repository) CreatePreviewSchemaEvents(ctx context.Context, events []*PreviewSchemaEvent) error {
	if len(events) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Create(&events).Error
}

func (r *Repository) ListPreviewSchemaEventsByTableID(ctx context.Context, tableID uint) ([]*PreviewSchemaEvent, error) {
	var items []*PreviewSchemaEvent
	if err := r.db.WithContext(ctx).Where("table_id = ?", tableID).Order("event_index ASC, id ASC").Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

func (r *Repository) DeletePreviewSchemaEventsByTableID(ctx context.Context, tableID uint) error {
	return r.db.WithContext(ctx).Where("table_id = ?", tableID).Delete(&PreviewSchemaEvent{}).Error
}

func (r *Repository) DeletePreviewSchemaEventsBySessionIDs(ctx context.Context, sessionIDs []uint) error {
	if len(sessionIDs) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Where("session_id IN ?", sessionIDs).Delete(&PreviewSchemaEvent{}).Error
}
func (r *Repository) ListPreviewTablesBySessionID(ctx context.Context, sessionID uint) ([]*PreviewTable, error) {
	var items []*PreviewTable
	if err := r.db.WithContext(ctx).Where("session_id = ?", sessionID).Order("table_path ASC").Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

func (r *Repository) ListPreviewRowsByTableID(ctx context.Context, tableID uint, offset, limit int) ([]*PreviewRow, error) {
	query := r.db.WithContext(ctx).Where("table_id = ?", tableID).Order("row_index ASC")
	if offset > 0 {
		query = query.Offset(offset)
	}
	if limit > 0 {
		query = query.Limit(limit)
	}
	var items []*PreviewRow
	if err := query.Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

func (r *Repository) ListExpiredPreviewSessions(ctx context.Context, cutoff time.Time) ([]*PreviewSession, error) {
	var items []*PreviewSession
	if err := r.db.WithContext(ctx).
		Where("finished_at IS NOT NULL AND finished_at < ?", timex.Bound(cutoff)).
		Order("finished_at ASC").
		Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

func (r *Repository) ListTimedOutPreviewSessions(ctx context.Context, now time.Time) ([]*PreviewSession, error) {
	var items []*PreviewSession
	if err := r.db.WithContext(ctx).
		Where("finished_at IS NULL AND status = ?", "collecting").
		Find(&items).Error; err != nil {
		return nil, err
	}
	result := make([]*PreviewSession, 0, len(items))
	for _, item := range items {
		if item == nil || item.StartedAt == nil {
			continue
		}
		timeoutMinutes := item.TimeoutMinutes
		if timeoutMinutes <= 0 {
			timeoutMinutes = 10
		}
		if item.StartedAt.Add(time.Duration(timeoutMinutes) * time.Minute).Before(now) {
			result = append(result, item)
		}
	}
	return result, nil
}

func (r *Repository) DeletePreviewRowsBySessionIDs(ctx context.Context, sessionIDs []uint) error {
	if len(sessionIDs) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Where("session_id IN ?", sessionIDs).Delete(&PreviewRow{}).Error
}

func (r *Repository) DeletePreviewTablesBySessionIDs(ctx context.Context, sessionIDs []uint) error {
	if len(sessionIDs) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Where("session_id IN ?", sessionIDs).Delete(&PreviewTable{}).Error
}

func (r *Repository) DeletePreviewSessionsByIDs(ctx context.Context, sessionIDs []uint) error {
	if len(sessionIDs) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Where("id IN ?", sessionIDs).Delete(&PreviewSession{}).Error
}

func (r *Repository) ListGlobalVariables(ctx context.Context) ([]*GlobalVariable, error) {
	items, _, err := r.ListGlobalVariablesPaginated(ctx, 0, 0)
	return items, err
}

func (r *Repository) ListGlobalVariablesPaginated(ctx context.Context, page, size int, env ...string) ([]*GlobalVariable, int64, error) {
	query := r.db.WithContext(ctx).Model(&GlobalVariable{})
	if len(env) > 0 {
		query = query.Where("env = ?", normalizeEnvironment(env[0]))
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var items []*GlobalVariable
	if size > 0 {
		offset := 0
		if page > 1 {
			offset = (page - 1) * size
		}
		query = query.Offset(offset).Limit(size)
	}
	if err := query.Order("env").Order(clause.OrderByColumn{Column: clause.Column{Name: "key"}}).Find(&items).Error; err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

func (r *Repository) ListGlobalVariableCreatorNames(ctx context.Context, userIDs []uint) (map[uint]string, error) {
	result := make(map[uint]string, len(userIDs))
	if len(userIDs) == 0 {
		return result, nil
	}
	var users []auth.User
	if err := r.db.WithContext(ctx).Select("id", "username", "nickname").Where("id IN ?", userIDs).Find(&users).Error; err != nil {
		return nil, err
	}
	for _, user := range users {
		name := strings.TrimSpace(user.Nickname)
		if name == "" {
			name = strings.TrimSpace(user.Username)
		}
		if name != "" {
			result[uint(user.ID)] = name
		}
	}
	return result, nil
}

func (r *Repository) GetGlobalVariableByID(ctx context.Context, id uint) (*GlobalVariable, error) {
	var item GlobalVariable
	if err := r.db.WithContext(ctx).First(&item, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrGlobalVariableNotFound
		}
		return nil, err
	}
	return &item, nil
}

func (r *Repository) GetGlobalVariableByKey(ctx context.Context, key, env string) (*GlobalVariable, error) {
	var item GlobalVariable
	if err := r.db.WithContext(ctx).Where("env = ?", env).Where(clause.Eq{Column: clause.Column{Name: "key"}, Value: strings.TrimSpace(key)}).First(&item).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrGlobalVariableNotFound
		}
		return nil, err
	}
	return &item, nil
}

func (r *Repository) CreateGlobalVariable(ctx context.Context, item *GlobalVariable) error {
	return r.db.WithContext(ctx).Create(item).Error
}

func (r *Repository) UpdateGlobalVariable(ctx context.Context, item *GlobalVariable) error {
	result := r.db.WithContext(ctx).Save(item)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrGlobalVariableNotFound
	}
	return nil
}

func (r *Repository) DeleteGlobalVariable(ctx context.Context, id uint) error {
	result := r.db.WithContext(ctx).Delete(&GlobalVariable{}, id)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrGlobalVariableNotFound
	}
	return nil
}

func (r *Repository) ListCuratedTemplatesByOwner(ctx context.Context, ownerUserID uint) ([]*CuratedTemplate, error) {
	var items []*CuratedTemplate
	if err := r.db.WithContext(ctx).
		Where("owner_user_id = ?", ownerUserID).
		Order("updated_at DESC, id DESC").
		Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

func (r *Repository) GetCuratedTemplateByID(ctx context.Context, id uint) (*CuratedTemplate, error) {
	var item CuratedTemplate
	if err := r.db.WithContext(ctx).First(&item, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrCuratedTemplateNotFound
		}
		return nil, err
	}
	return &item, nil
}

func (r *Repository) GetCuratedTemplateByOwnerAndBuiltin(ctx context.Context, ownerUserID uint, builtinID string) (*CuratedTemplate, error) {
	var item CuratedTemplate
	if err := r.db.WithContext(ctx).
		Where("owner_user_id = ? AND builtin_id = ?", ownerUserID, builtinID).
		First(&item).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrCuratedTemplateNotFound
		}
		return nil, err
	}
	return &item, nil
}

func (r *Repository) CreateCuratedTemplate(ctx context.Context, item *CuratedTemplate) error {
	return r.db.WithContext(ctx).Create(item).Error
}

func (r *Repository) UpdateCuratedTemplate(ctx context.Context, item *CuratedTemplate) error {
	result := r.db.WithContext(ctx).Save(item)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrCuratedTemplateNotFound
	}
	return nil
}

func (r *Repository) DeleteCuratedTemplate(ctx context.Context, id uint) error {
	result := r.db.WithContext(ctx).Delete(&CuratedTemplate{}, id)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrCuratedTemplateNotFound
	}
	return nil
}

func (r *Repository) CountRunningJobsByCluster(ctx context.Context) (map[uint]int64, error) {
	var rows []struct {
		ClusterID uint
		Total     int64
	}
	err := r.db.WithContext(ctx).Model(&JobInstance{}).
		Select("cluster_id, COUNT(*) AS total").
		Where("status IN ?", []JobStatus{JobStatusRunning, JobStatusDoingSavepoint}).
		Where("run_type <> ?", RunTypePreview).
		Group("cluster_id").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make(map[uint]int64, len(rows))
	for _, row := range rows {
		out[row.ClusterID] = row.Total
	}
	return out, nil
}

type JobTimeRow struct {
	Status    JobStatus
	StartedAt *time.Time
	CreatedAt time.Time
}

func (r *Repository) ListJobTimesSince(ctx context.Context, since time.Time, clusterID uint) ([]JobTimeRow, error) {
	query := r.db.WithContext(ctx).Model(&JobInstance{}).
		Select("status", "started_at", "created_at").
		Where("run_type <> ?", RunTypePreview).
		Where("sort_started_at >= ?", timex.Bound(since))
	if clusterID > 0 {
		query = query.Where("cluster_id = ?", clusterID)
	}
	var rows []JobTimeRow
	err := query.Scan(&rows).Error
	return rows, err
}

func (r *Repository) ListRecoverJobsStartedBetween(ctx context.Context, start, end time.Time, clusterID uint, limit int) ([]*JobInstance, error) {
	query := r.db.WithContext(ctx).
		Where("run_type = ?", RunTypeRecover).
		Where("started_at IS NOT NULL").
		Where("sort_started_at >= ? AND sort_started_at < ?", timex.Bound(start), timex.Bound(end))
	if clusterID > 0 {
		query = query.Where("cluster_id = ?", clusterID)
	}
	var jobs []*JobInstance
	err := query.Order("sort_started_at DESC, id DESC").Limit(limit).Find(&jobs).Error
	return jobs, err
}
