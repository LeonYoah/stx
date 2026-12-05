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

	"github.com/LeonYoah/stx/internal/pkg/timex"
)

// Repository provides persistence operations for sync tasks and instances.
type Repository struct {
	db *gorm.DB
}

// DeleteTaskVersionsByTaskIDs deletes snapshots for the provided task ids.
func (r *Repository) DeleteTaskVersionsByTaskIDs(ctx context.Context, taskIDs []uint) error {
	if len(taskIDs) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Where("task_id IN ?", taskIDs).Delete(&TaskVersion{}).Error
}

// MarkJobInstancesTaskDeleted 给已删除任务的作业行写删除时间，保留运行历史。
// MarkJobInstancesTaskDeleted stamps jobs of deleted tasks and keeps their run history.
func (r *Repository) MarkJobInstancesTaskDeleted(ctx context.Context, taskIDs []uint, at time.Time) error {
	if len(taskIDs) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Model(&JobInstance{}).
		Where("task_id IN ? AND task_deleted_at IS NULL", taskIDs).
		UpdateColumn("task_deleted_at", at.UTC()).Error
}

// BackfillEngineEventJobInstanceID 把导入前就已入库的该作业事件挂到新建的作业行上，详情「事件」页不漏首条事件。
// BackfillEngineEventJobInstanceID links events stored before the import to the new job row so the detail events tab
// keeps the first ones.
func (r *Repository) BackfillEngineEventJobInstanceID(ctx context.Context, clusterID uint, engineJobID string, jobInstanceID uint) error {
	return r.db.WithContext(ctx).Model(&EngineEvent{}).
		Where("cluster_id = ? AND engine_job_id = ? AND job_instance_id IS NULL", clusterID, engineJobID).
		UpdateColumn("job_instance_id", jobInstanceID).Error
}

// ExistingEngineJobIDs 返回某集群下已有作业行（任意来源、任意状态）的引擎作业 ID，供外部发现判重。
// ExistingEngineJobIDs returns engine job IDs that already have rows on one cluster (any source or status),
// used to dedupe external discovery.
func (r *Repository) ExistingEngineJobIDs(ctx context.Context, clusterID uint, engineJobIDs []string) (map[string]struct{}, error) {
	out := make(map[string]struct{}, len(engineJobIDs))
	for start := 0; start < len(engineJobIDs); start += 500 {
		end := min(start+500, len(engineJobIDs))
		var ids []string
		if err := r.db.WithContext(ctx).Model(&JobInstance{}).
			Where("(cluster_id = ? OR cluster_id = 0) AND engine_job_id IN ?", clusterID, engineJobIDs[start:end]).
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

// DeletePreviewRowsByTaskIDs deletes preview rows for the provided task ids.
// DeletePreviewRowsByTaskIDs 删除指定任务的预览数据行。
func (r *Repository) DeletePreviewRowsByTaskIDs(ctx context.Context, taskIDs []uint) error {
	if len(taskIDs) == 0 {
		return nil
	}
	subQuery := r.db.WithContext(ctx).Model(&PreviewSession{}).Select("id").Where("task_id IN ?", taskIDs)
	return r.db.WithContext(ctx).Where("session_id IN (?)", subQuery).Delete(&PreviewRow{}).Error
}

// DeletePreviewTablesByTaskIDs deletes preview tables for the provided task ids.
// DeletePreviewTablesByTaskIDs 删除指定任务的预览表分组。
func (r *Repository) DeletePreviewTablesByTaskIDs(ctx context.Context, taskIDs []uint) error {
	if len(taskIDs) == 0 {
		return nil
	}
	subQuery := r.db.WithContext(ctx).Model(&PreviewSession{}).Select("id").Where("task_id IN ?", taskIDs)
	return r.db.WithContext(ctx).Where("session_id IN (?)", subQuery).Delete(&PreviewTable{}).Error
}

// DeletePreviewSessionsByTaskIDs deletes preview sessions for the provided task ids.
// DeletePreviewSessionsByTaskIDs 删除指定任务的预览会话。
func (r *Repository) DeletePreviewSessionsByTaskIDs(ctx context.Context, taskIDs []uint) error {
	if len(taskIDs) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Where("task_id IN ?", taskIDs).Delete(&PreviewSession{}).Error
}

// DeleteTasksByIDs deletes the provided workspace nodes.
func (r *Repository) DeleteTasksByIDs(ctx context.Context, taskIDs []uint) error {
	if len(taskIDs) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Where("id IN ?", taskIDs).Delete(&Task{}).Error
}

// NewRepository creates a new sync repository.
func NewRepository(db *gorm.DB) *Repository {
	return &Repository{db: db}
}

// Transaction executes fn inside one database transaction.
func (r *Repository) Transaction(ctx context.Context, fn func(tx *Repository) error) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return fn(&Repository{db: tx})
	})
}

// CreateTask creates a sync task.
func (r *Repository) CreateTask(ctx context.Context, task *Task) error {
	return r.db.WithContext(ctx).Create(task).Error
}

// GetTaskByID returns one task by id.
func (r *Repository) GetTaskByID(ctx context.Context, id uint) (*Task, error) {
	var task Task
	if err := r.db.WithContext(ctx).First(&task, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrTaskNotFound
		}
		return nil, err
	}
	return &task, nil
}

// ListTasks lists tasks with filter and pagination.
func (r *Repository) ListTasks(ctx context.Context, filter *TaskFilter) ([]*Task, int64, error) {
	query := r.db.WithContext(ctx).Model(&Task{})
	if filter != nil {
		if filter.Name != "" {
			// 按任务名称模糊过滤（使用 LOWER 忽略大小写，兼容多数据库）
			// Filter by task name (case-insensitive using LOWER for multi-database compatibility)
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

// ListAllTasks returns all nodes for tree building.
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
	var tasks []*Task
	if err := r.db.WithContext(ctx).
		Select(
			"id", "parent_id", "node_type", "name", "description", "cluster_id", "engine_version",
			"mode", "status", "content_format", "job_name", "definition", "sort_order", "current_version",
			"created_by", "created_at", "updated_at",
		).
		Where("id IN ?", ids).
		Find(&tasks).Error; err != nil {
		return nil, err
	}
	for _, task := range tasks {
		out[task.ID] = task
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

// UpdateTask updates a sync task.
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

// ExistsSiblingTaskName reports whether the same folder already contains a node with the provided name.
// ExistsSiblingTaskName 返回同级目录下是否已存在同名节点。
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

// CreateTaskVersion stores one immutable task snapshot.
func (r *Repository) CreateTaskVersion(ctx context.Context, version *TaskVersion) error {
	return r.db.WithContext(ctx).Create(version).Error
}

// ListTaskVersionsByTaskID lists immutable snapshots for one task.
func (r *Repository) ListTaskVersionsByTaskID(ctx context.Context, taskID uint) ([]*TaskVersion, error) {
	items, _, err := r.ListTaskVersionsByTaskIDPaginated(ctx, taskID, 0, 0)
	return items, err
}

// ListTaskVersionsByTaskIDPaginated lists immutable snapshots for one task with pagination.
func (r *Repository) ListTaskVersionsByTaskIDPaginated(ctx context.Context, taskID uint, page, size int) ([]*TaskVersion, int64, error) {
	query := r.db.WithContext(ctx).Model(&TaskVersion{}).Where("task_id = ?", taskID)
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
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

// GetTaskVersionByID returns one immutable task snapshot.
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

// GetTaskVersionByVersion returns one immutable task snapshot by version number.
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

// HasScheduledJobInstanceInWindow reports whether a scheduled job already exists in the target trigger window.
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

// GetLatestScheduledJobInstancesByTaskIDs returns the latest scheduled job instance keyed by task id.
func (r *Repository) GetLatestScheduledJobInstancesByTaskIDs(ctx context.Context, taskIDs []uint) (map[uint]*JobInstance, error) {
	result := make(map[uint]*JobInstance)
	if len(taskIDs) == 0 {
		return result, nil
	}
	var instances []*JobInstance
	if err := r.db.WithContext(ctx).
		Select("id", "task_id", "started_at", "created_at").
		Where("task_id IN ?", taskIDs).
		Where("run_type = ?", RunTypeSchedule).
		Order("task_id ASC").
		Order("created_at DESC").
		Find(&instances).Error; err != nil {
		return nil, err
	}
	for _, item := range instances {
		if item == nil {
			continue
		}
		if _, ok := result[item.TaskID]; ok {
			continue
		}
		result[item.TaskID] = item
	}
	return result, nil
}

// DeleteTaskVersion removes one immutable task snapshot.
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

// CreateJobInstance creates a new job instance record.
func (r *Repository) CreateJobInstance(ctx context.Context, instance *JobInstance) error {
	return r.db.WithContext(ctx).Create(instance).Error
}

// GetJobInstanceByID returns one job instance by id.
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

// GetJobInstanceByIDForOwner 按用户归属读取作业实例，管理员可跳过归属限制。
// GetJobInstanceByIDForOwner loads a job instance under owner scope, while administrators may bypass the owner filter.
func (r *Repository) GetJobInstanceByIDForOwner(ctx context.Context, id, ownerUserID uint, includeAll bool) (*JobInstance, error) {
	query := r.db.WithContext(ctx).Where("id = ?", id)
	if !includeAll {
		query = query.Where("created_by = ?", ownerUserID)
	}
	var instance JobInstance
	if err := query.First(&instance).Error; err != nil {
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
		"recovered_from_instance_id", "status", "cluster_id", "job_mode", "source", "task_deleted_at",
		"last_synced_at", "sync_state", "sync_fail_count", "result_preview", "error_message", "started_at",
		"finished_at", "created_by", "created_at", "updated_at", "external_ref", "attach_generation",
		jobListSubmitSpecSelect(dialect) + " AS submit_spec",
	}
}

// ListJobInstances lists job instances with filter and pagination.
func (r *Repository) ListJobInstances(ctx context.Context, filter *JobFilter) ([]*JobInstance, int64, error) {
	query := r.applyJobFilter(r.db.WithContext(ctx).Model(&JobInstance{}), filter, true)

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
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

// CountJobInstancesByStatus 按状态计数，套用除状态外的全部筛选，供列表状态胶囊显示。
// CountJobInstancesByStatus counts jobs per status with every filter except status, for the list's status pills.
func (r *Repository) CountJobInstancesByStatus(ctx context.Context, filter *JobFilter) (map[JobStatus]int64, error) {
	type row struct {
		Status JobStatus
		Total  int64
	}
	var rows []row
	query := r.applyJobFilter(r.db.WithContext(ctx).Model(&JobInstance{}), filter, false)
	if err := query.Select("status, COUNT(*) AS total").Group("status").Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[JobStatus]int64, len(rows))
	for _, item := range rows {
		out[item.Status] = item.Total
	}
	return out, nil
}

// applyJobFilter 把 JobFilter 翻译成 WHERE 条件；withStatus=false 时跳过状态条件（用于状态计数）。
// applyJobFilter turns a JobFilter into WHERE clauses; withStatus=false skips the status clause (for status counts).
func (r *Repository) applyJobFilter(query *gorm.DB, filter *JobFilter, withStatus bool) *gorm.DB {
	if filter == nil {
		return query
	}
	if !filter.IncludeAll {
		// 与 EvaluateJobPermissions 的 CanView 等价：外部作业登录可见；已删任务的作业只对发起人可见。
		// Mirrors CanView in EvaluateJobPermissions: external jobs are visible to signed-in users; jobs of deleted
		// tasks stay visible to their submitter only.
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
		// 按任务筛选时排除已删任务留下的作业：MySQL 重启后自增 ID 可能被新任务复用。
		// Filtering by task skips rows left by a deleted task: MySQL may reuse the auto-increment ID after restart.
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
	// 「窗口内活跃」重叠条件：未在窗口开始前结束 且 不晚于窗口结束才开始；NULL 端（排队 / 运行中）视为活跃。
	// Active-in-window overlap: not finished before the window start and not started after the window end;
	// a NULL end (pending / running) counts as active.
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
	if filter.ClusterID > 0 {
		query = query.Where("cluster_id = ?", filter.ClusterID)
	}
	if keyword := strings.TrimSpace(filter.Keyword); keyword != "" {
		// 任务名模糊匹配走子查询，作业 ID 精确匹配；按规范统一 LOWER(...) LIKE LOWER(?)，三库一致。
		// Task names match fuzzily via a subquery and job IDs exactly; LOWER(...) LIKE LOWER(?) keeps the three
		// databases consistent.
		taskIDs := r.db.Model(&Task{}).Select("id").Where("LOWER(name) LIKE LOWER(?)", "%"+keyword+"%")
		query = query.Where("(task_id IN (?) OR engine_job_id = ? OR platform_job_id = ?)", taskIDs, keyword, keyword)
	}
	return query
}

// applyJobListOrder 按 Sort 排序；空值保持 created_at DESC，兼容旧调用方。
// applyJobListOrder orders by Sort; empty keeps created_at DESC for old callers.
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
	// started_at 可能为空，统一用 COALESCE 回退到 created_at，避免各库 NULL 排序位置不同。
	// started_at may be NULL; COALESCE to created_at so NULL ordering does not differ across databases.
	startedExpr := "COALESCE(started_at, created_at)"
	switch sortKey {
	case jobListSortAttention:
		return query.Order(jobAttentionOrderExpr()).Order(startedExpr + " DESC").Order("id DESC")
	case jobListSortStartedAt:
		return query.Order(startedExpr + " " + direction).Order("id " + direction)
	case jobListSortFinishedAt:
		// finished_at 为空的行（运行中 / 等待中）不论方向都排最后。/ Rows without finished_at
		// (running / pending) always sort last regardless of direction.
		return query.Order("CASE WHEN finished_at IS NULL THEN 1 ELSE 0 END").
			Order("finished_at " + direction).Order("id " + direction)
	case jobListSortDuration:
		return query.Order(jobDurationOrderExpr(query.Dialector.Name()) + " " + direction).
			Order("id " + direction)
	case jobListSortCreatedAt:
		return query.Order("created_at " + direction).Order("id " + direction)
	default:
		return query.Order("created_at DESC")
	}
}

// jobDurationOrderExpr 生成「结束-开始」时长的方言排序表达式：未结束的作业按当前时间计，
// started_at 缺失时回退 created_at。/ jobDurationOrderExpr builds the dialect-specific elapsed-time
// expression; unfinished jobs count to now and a missing started_at falls back to created_at.
func jobDurationOrderExpr(dialect string) string {
	switch dialect {
	case "mysql":
		return "TIMESTAMPDIFF(SECOND, COALESCE(started_at, created_at), COALESCE(finished_at, NOW()))"
	case "postgres":
		return "EXTRACT(EPOCH FROM (COALESCE(finished_at, NOW()) - COALESCE(started_at, created_at)))"
	default:
		// SQLite：julianday 差值是以天为单位的浮点，排序只取相对大小。
		// SQLite: the julianday difference is fractional days; only relative order matters.
		return "julianday(COALESCE(finished_at, CURRENT_TIMESTAMP)) - julianday(COALESCE(started_at, created_at))"
	}
}

// GetTaskNamesByIDs 批量取任务名，避免作业列表逐行查询。
// GetTaskNamesByIDs loads task names in one query so the job list avoids per-row lookups.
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

// BackfillJobDimensions 按 id 递增分批补齐缺失的 cluster_id / job_mode，返回更新行数。
// 快照取不到时退回任务当前的集群与模式；仍取不到的行保持原样，下次启动再试。
// BackfillJobDimensions fills missing cluster_id / job_mode in id-ordered batches and returns the updated row count.
// It falls back to the task's current cluster and mode; rows still unresolved stay as-is for the next startup.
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
			// UpdateColumns 不触发钩子也不改 updated_at，回填不应伪造「最近更新」。
			// UpdateColumns skips hooks and leaves updated_at alone; a backfill must not fake a recent update.
			if err := r.db.WithContext(ctx).Model(&JobInstance{}).Where("id = ?", job.ID).
				UpdateColumns(map[string]interface{}{"cluster_id": job.ClusterID, "job_mode": job.JobMode}).Error; err != nil {
				return updated, err
			}
			updated++
		}
	}
}

// ListNonTerminalJobInstances 返回仍需与引擎对齐的作业实例。
// ListNonTerminalJobInstances returns job instances that still need engine reconciliation.
// ListRecentFailedJobsWithoutError 返回 since 之后失败、错误信息仍为空且有引擎作业 ID 的作业，用于补拉引擎迟到的错误信息。
// ListRecentFailedJobsWithoutError returns failed jobs finished after since with an empty error and an engine job id,
// used to backfill the engine's late error message.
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

// ListRecentTerminalJobInstances 返回近期已终态且仍带引擎作业 ID 的实例（用于补拉终态指标）。
// ListRecentTerminalJobInstances returns recently finished job instances that still have an engine job id (for final metrics backfill).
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

// UpdateJobSyncMetadata 更新作业观察字段，不参与 status 条件竞争。
// UpdateJobSyncMetadata updates observation metadata without status CAS.
func (r *Repository) UpdateJobSyncMetadata(ctx context.Context, id uint, updates map[string]any) error {
	if len(updates) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Model(&JobInstance{}).Where("id = ?", id).Updates(updates).Error
}

// UpdateJobStatus 使用旧状态条件更新作业，防止完成回调覆盖取消状态。
// UpdateJobStatus updates a job under an expected-status condition so completion callbacks cannot overwrite cancellation state.
func (r *Repository) UpdateJobStatus(ctx context.Context, id uint, expected []JobStatus, updates map[string]any) error {
	if len(expected) == 0 {
		return ErrJobStatusChanged
	}
	result := r.db.WithContext(ctx).Model(&JobInstance{}).
		Where("id = ? AND status IN ?", id, expected).
		Updates(updates)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		if _, err := r.GetJobInstanceByID(ctx, id); err != nil {
			return err
		}
		return ErrJobStatusChanged
	}
	return nil
}

// GetPreviewJobInstanceByPlatformOrEngineJobID retrieves one preview job by platform or engine job id.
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
	if err := query.Order("created_at DESC").First(&instance).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrJobInstanceNotFound
		}
		return nil, err
	}
	return &instance, nil
}

// UpdateJobInstance updates one job instance.
func (r *Repository) UpdateJobInstance(ctx context.Context, instance *JobInstance) error {
	result := r.db.WithContext(ctx).Model(instance).Select("*").Updates(instance)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrJobInstanceNotFound
	}
	return nil
}

// CreatePreviewSession creates one preview session.
// CreatePreviewSession 创建一条预览会话记录。
func (r *Repository) CreatePreviewSession(ctx context.Context, session *PreviewSession) error {
	return r.db.WithContext(ctx).Create(session).Error
}

// GetPreviewSessionByJobInstanceID returns the preview session for one job instance.
// GetPreviewSessionByJobInstanceID 返回指定作业实例的预览会话。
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

// UpdatePreviewSession updates one preview session.
// UpdatePreviewSession 更新一条预览会话。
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

// UpdatePreviewSessionColumns 只更新给定列，避免整行保存覆盖并发写入的预览计数。
// UpdatePreviewSessionColumns updates only the given columns so a full-row save cannot overwrite concurrently written preview counts.
func (r *Repository) UpdatePreviewSessionColumns(ctx context.Context, sessionID uint, updates map[string]any) error {
	return r.db.WithContext(ctx).Model(&PreviewSession{}).Where("id = ?", sessionID).Updates(updates).Error
}

// GetPreviewTableByPath returns one preview table by session and table path.
// GetPreviewTableByPath 按会话和表路径返回一条预览表记录。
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

// CreatePreviewTable creates one preview table.
// CreatePreviewTable 创建一条预览表记录。
func (r *Repository) CreatePreviewTable(ctx context.Context, table *PreviewTable) error {
	return r.db.WithContext(ctx).Create(table).Error
}

// UpdatePreviewTable updates one preview table.
// UpdatePreviewTable 更新一条预览表记录。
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

// CreatePreviewRows appends preview rows in batch.
// CreatePreviewRows 批量追加预览数据行。
func (r *Repository) CreatePreviewRows(ctx context.Context, rows []*PreviewRow) error {
	if len(rows) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Create(&rows).Error
}

// DeletePreviewRowsByTableID deletes preview rows by table.
// DeletePreviewRowsByTableID 按表删除预览数据行。
func (r *Repository) DeletePreviewRowsByTableID(ctx context.Context, tableID uint) error {
	return r.db.WithContext(ctx).Where("table_id = ?", tableID).Delete(&PreviewRow{}).Error
}

// ListPreviewTablesBySessionID lists preview tables for one session.
// ListPreviewTablesBySessionID 返回一个会话下的预览表列表。
func (r *Repository) ListPreviewTablesBySessionID(ctx context.Context, sessionID uint) ([]*PreviewTable, error) {
	var items []*PreviewTable
	if err := r.db.WithContext(ctx).Where("session_id = ?", sessionID).Order("table_path ASC").Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

// ListPreviewRowsByTableID lists preview rows for one table with pagination.
// ListPreviewRowsByTableID 按表分页返回预览数据行。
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

// ListExpiredPreviewSessions returns finished preview sessions older than cutoff.
// ListExpiredPreviewSessions 返回超过截止时间的已完成预览会话。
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

// ListTimedOutPreviewSessions returns collecting preview sessions that exceeded timeout.
// ListTimedOutPreviewSessions 返回超过超时时间仍在收集中预览会话。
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

// DeletePreviewRowsBySessionIDs deletes preview rows for sessions.
// DeletePreviewRowsBySessionIDs 删除指定会话的预览数据行。
func (r *Repository) DeletePreviewRowsBySessionIDs(ctx context.Context, sessionIDs []uint) error {
	if len(sessionIDs) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Where("session_id IN ?", sessionIDs).Delete(&PreviewRow{}).Error
}

// DeletePreviewTablesBySessionIDs deletes preview tables for sessions.
// DeletePreviewTablesBySessionIDs 删除指定会话的预览表。
func (r *Repository) DeletePreviewTablesBySessionIDs(ctx context.Context, sessionIDs []uint) error {
	if len(sessionIDs) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Where("session_id IN ?", sessionIDs).Delete(&PreviewTable{}).Error
}

// DeletePreviewSessionsByIDs deletes preview sessions by ids.
// DeletePreviewSessionsByIDs 删除指定预览会话。
func (r *Repository) DeletePreviewSessionsByIDs(ctx context.Context, sessionIDs []uint) error {
	if len(sessionIDs) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Where("id IN ?", sessionIDs).Delete(&PreviewSession{}).Error
}

// ListGlobalVariables returns all global variables ordered by key.
func (r *Repository) ListGlobalVariables(ctx context.Context) ([]*GlobalVariable, error) {
	items, _, err := r.ListGlobalVariablesPaginated(ctx, 0, 0)
	return items, err
}

// ListGlobalVariablesPaginated returns global variables ordered by key with pagination.
func (r *Repository) ListGlobalVariablesPaginated(ctx context.Context, page, size int) ([]*GlobalVariable, int64, error) {
	query := r.db.WithContext(ctx).Model(&GlobalVariable{})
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
	if err := query.Order(clause.OrderByColumn{Column: clause.Column{Name: "key"}}).Find(&items).Error; err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

// GetGlobalVariableByID returns one global variable by id.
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

// GetGlobalVariableByKey returns one global variable by key.
func (r *Repository) GetGlobalVariableByKey(ctx context.Context, key string) (*GlobalVariable, error) {
	var item GlobalVariable
	if err := r.db.WithContext(ctx).Where(clause.Eq{Column: clause.Column{Name: "key"}, Value: strings.TrimSpace(key)}).First(&item).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrGlobalVariableNotFound
		}
		return nil, err
	}
	return &item, nil
}

// CreateGlobalVariable creates one global variable.
func (r *Repository) CreateGlobalVariable(ctx context.Context, item *GlobalVariable) error {
	return r.db.WithContext(ctx).Create(item).Error
}

// UpdateGlobalVariable updates one global variable.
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

// DeleteGlobalVariable deletes one global variable.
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

// ListCuratedTemplatesByOwner returns curated templates owned by one user.
// ListCuratedTemplatesByOwner 返回某用户拥有的精选模板。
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

// GetCuratedTemplateByID returns one curated template by id.
// GetCuratedTemplateByID 按 id 返回精选模板。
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

// GetCuratedTemplateByOwnerAndBuiltin returns override row for one builtin id.
// GetCuratedTemplateByOwnerAndBuiltin 返回用户对某内置 id 的副本行。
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

// CreateCuratedTemplate creates one curated template row.
// CreateCuratedTemplate 创建一条精选模板。
func (r *Repository) CreateCuratedTemplate(ctx context.Context, item *CuratedTemplate) error {
	return r.db.WithContext(ctx).Create(item).Error
}

// UpdateCuratedTemplate updates one curated template row.
// UpdateCuratedTemplate 更新一条精选模板。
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

// DeleteCuratedTemplate deletes one curated template by id.
// DeleteCuratedTemplate 按 id 删除精选模板。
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

// CountRunningJobsByCluster 按集群统计运行中组（running / doing_savepoint）的作业数，不含预览运行。
// CountRunningJobsByCluster counts running-group jobs (running / doing_savepoint) per cluster, excluding preview runs.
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

// JobTimeRow 是运行日历统计用的精简行。
// JobTimeRow is the slim row used for the run calendar.
type JobTimeRow struct {
	Status    JobStatus
	StartedAt *time.Time
	CreatedAt time.Time
}

// ListJobTimesSince 返回 since 之后开始（无开始时间按创建时间）的非预览作业的状态与时间，可按集群过滤。
// ListJobTimesSince returns status and times of non-preview jobs started (or created) after since, optionally per
// cluster.
func (r *Repository) ListJobTimesSince(ctx context.Context, since time.Time, clusterID uint) ([]JobTimeRow, error) {
	query := r.db.WithContext(ctx).Model(&JobInstance{}).
		Select("status", "started_at", "created_at").
		Where("run_type <> ?", RunTypePreview).
		Where("COALESCE(started_at, created_at) >= ?", timex.Bound(since))
	if clusterID > 0 {
		query = query.Where("cluster_id = ?", clusterID)
	}
	var rows []JobTimeRow
	err := query.Scan(&rows).Error
	return rows, err
}

// ListRecoverJobsStartedBetween 返回时间窗内开始的恢复运行（作业大盘标注用），可按集群过滤。
// ListRecoverJobsStartedBetween returns recover runs started in the window (job dashboard annotations).
func (r *Repository) ListRecoverJobsStartedBetween(ctx context.Context, start, end time.Time, clusterID uint, limit int) ([]*JobInstance, error) {
	query := r.db.WithContext(ctx).
		Where("run_type = ?", RunTypeRecover).
		Where("started_at IS NOT NULL AND started_at >= ? AND started_at < ?", timex.Bound(start), timex.Bound(end))
	if clusterID > 0 {
		query = query.Where("cluster_id = ?", clusterID)
	}
	var jobs []*JobInstance
	err := query.Order("started_at DESC").Limit(limit).Find(&jobs).Error
	return jobs, err
}
