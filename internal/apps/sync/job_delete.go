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
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/LeonYoah/stx/internal/apps/audit"
	"github.com/LeonYoah/stx/internal/apps/auth"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm/clause"

	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/httpx"
)

const (
	jobTombstoneRetention = 30 * 24 * time.Hour
	maxJobDeleteBatch     = 500

	JobDeleteSkipNotTerminal = "not_terminal"
	JobDeleteSkipForbidden   = "forbidden"
	JobDeleteSkipNotFound    = "not_found"
)

type JobTombstone struct {
	ID            uint      `json:"id" gorm:"primaryKey;autoIncrement"`
	JobInstanceID uint      `json:"job_instance_id" gorm:"index:idx_sync_job_tombstones_instance"`
	ClusterID     uint      `json:"cluster_id" gorm:"uniqueIndex:idx_sync_job_tombstone,priority:1"`
	EngineJobID   string    `json:"engine_job_id" gorm:"size:255;uniqueIndex:idx_sync_job_tombstone,priority:2"`
	JobName       string    `json:"job_name" gorm:"size:255"`
	DeletedAt     time.Time `json:"deleted_at" gorm:"index"`
}

const (
	jobDeleteOperationID = "sync.job.delete"
	jobDeleteImpact      = "删除已结束作业实例的数据库记录（含引擎事件与预览数据），不可恢复；运行中的作业会被跳过，不删除 Agent 本地日志。"
)

func (JobTombstone) TableName() string {
	return "sync_job_tombstones"
}

type DeleteJobsRequest struct {
	IDs []uint `json:"ids"`
}

type JobDeleteSkip struct {
	ID     uint   `json:"id"`
	Reason string `json:"reason"`
}

type JobDeleteFailure struct {
	ID      uint   `json:"id"`
	Message string `json:"message"`
}

type DeleteJobsResult struct {
	Deleted []uint             `json:"deleted"`
	Skipped []JobDeleteSkip    `json:"skipped"`
	Failed  []JobDeleteFailure `json:"failed"`
}

type DeleteJobsResponse struct {
	ErrorMsg string            `json:"error_msg,omitempty"`
	Data     *DeleteJobsResult `json:"data,omitempty"`
}

var ErrInvalidJobDeleteRequest = errors.New("sync: invalid job delete request")

func isJobDeletableStatus(status JobStatus) bool {
	switch status {
	case JobStatusSuccess, JobStatusSavepointDone, JobStatusEndedUnknown, JobStatusFailed, JobStatusCanceled:
		return true
	default:
		return false
	}
}

func tombstoneJobName(job *JobInstance, task *Task) string {
	if job == nil {
		return ""
	}
	var name string
	if job.Source == JobSourceExternal {
		name = jobDisplayName(job)
	} else if task != nil && task.IsPublic() {
		copyJob := *job
		if strings.TrimSpace(copyJob.TaskName) == "" {
			copyJob.TaskName = task.Name
		}
		name = jobDisplayName(&copyJob)
	}
	name = strings.TrimSpace(name)
	if name == "" || strings.HasPrefix(name, "#") {
		return ""
	}
	return name
}

func (r *Repository) ListJobInstancesByIDs(ctx context.Context, ids []uint) ([]*JobInstance, error) {
	var jobs []*JobInstance
	if len(ids) == 0 {
		return jobs, nil
	}
	err := r.db.WithContext(ctx).Where("id IN ?", ids).Find(&jobs).Error
	return jobs, err
}

func (r *Repository) DeleteJobInstancesCascade(ctx context.Context, jobs []*JobInstance, at time.Time) error {
	if len(jobs) == 0 {
		return nil
	}
	ids := make([]uint, 0, len(jobs))
	for _, job := range jobs {
		ids = append(ids, job.ID)
	}
	return r.Transaction(ctx, func(tx *Repository) error {
		var locked []uint
		if err := tx.db.WithContext(ctx).Model(&JobInstance{}).Clauses(clause.Locking{Strength: "UPDATE"}).Where("id IN ?", ids).Order("id ASC").Pluck("id", &locked).Error; err != nil {
			return err
		}
		sessions := tx.db.WithContext(ctx).Model(&PreviewSession{}).Select("id").Where("job_instance_id IN ?", ids)
		if err := tx.db.WithContext(ctx).Where("session_id IN (?)", sessions).Delete(&PreviewSchemaEvent{}).Error; err != nil {
			return err
		}
		if err := tx.db.WithContext(ctx).Where("session_id IN (?)", sessions).Delete(&PreviewRow{}).Error; err != nil {
			return err
		}
		if err := tx.db.WithContext(ctx).Where("session_id IN (?)", sessions).Delete(&PreviewTable{}).Error; err != nil {
			return err
		}
		if err := tx.db.WithContext(ctx).Where("job_instance_id IN ?", ids).Delete(&PreviewSession{}).Error; err != nil {
			return err
		}
		if err := tx.db.WithContext(ctx).Where("job_instance_id IN ?", ids).Delete(&EngineEvent{}).Error; err != nil {
			return err
		}
		if err := tx.db.WithContext(ctx).Where("job_instance_id IN ?", ids).Delete(&JobTable{}).Error; err != nil {
			return err
		}
		taskIDs := make([]uint, 0, len(jobs))
		seenTaskIDs := make(map[uint]struct{}, len(jobs))
		for _, job := range jobs {
			if job == nil || job.Source == JobSourceExternal || job.TaskID == 0 || job.TaskDeletedAt != nil {
				continue
			}
			if _, ok := seenTaskIDs[job.TaskID]; ok {
				continue
			}
			seenTaskIDs[job.TaskID] = struct{}{}
			taskIDs = append(taskIDs, job.TaskID)
		}
		tasks, err := tx.GetTaskMetadataByIDs(ctx, taskIDs)
		if err != nil {
			return err
		}
		tombstoned := map[string]struct{}{}
		tombstones := make([]JobTombstone, 0, len(jobs))
		deletedAt := at.UTC()
		for _, job := range jobs {
			engineJobID := strings.TrimSpace(job.EngineJobID)
			if engineJobID == "" {
				continue
			}
			key := strconv.FormatUint(uint64(job.ClusterID), 10) + "/" + engineJobID
			if _, done := tombstoned[key]; done {
				continue
			}
			tombstoned[key] = struct{}{}
			var task *Task
			if job.Source != JobSourceExternal && job.TaskID > 0 && job.TaskDeletedAt == nil {
				task = tasks[job.TaskID]
			}
			tombstones = append(tombstones, JobTombstone{
				JobInstanceID: job.ID,
				ClusterID:     job.ClusterID,
				EngineJobID:   engineJobID,
				JobName:       tombstoneJobName(job, task),
				DeletedAt:     deletedAt,
			})
		}
		if len(tombstones) > 0 {
			if err := tx.db.WithContext(ctx).Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "cluster_id"}, {Name: "engine_job_id"}},
				DoUpdates: clause.AssignmentColumns([]string{"job_instance_id", "job_name", "deleted_at"}),
			}).CreateInBatches(&tombstones, 200).Error; err != nil {
				return err
			}
		}
		return tx.db.WithContext(ctx).Where("id IN ?", ids).Delete(&JobInstance{}).Error
	})
}

func (r *Repository) ListJobTombstonesByInstanceIDs(ctx context.Context, ids []uint) (map[uint]JobTombstone, error) {
	out := map[uint]JobTombstone{}
	if len(ids) == 0 {
		return out, nil
	}
	var rows []JobTombstone
	if err := r.db.WithContext(ctx).Where("job_instance_id IN ?", ids).Order("deleted_at DESC, id DESC").Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		if _, exists := out[row.JobInstanceID]; !exists {
			out[row.JobInstanceID] = row
		}
	}
	return out, nil
}

func (r *Repository) tombstonedEngineJobIDs(ctx context.Context, clusterID uint, engineJobIDs []string) ([]string, error) {
	var ids []string
	err := r.db.WithContext(ctx).Model(&JobTombstone{}).
		Where("cluster_id IN ? AND engine_job_id IN ?", []uint{clusterID, 0}, engineJobIDs).
		Distinct().Pluck("engine_job_id", &ids).Error
	return ids, err
}

func (r *Repository) PurgeJobTombstonesBefore(ctx context.Context, cutoff time.Time) (int64, error) {
	result := r.db.WithContext(ctx).Where("deleted_at < ?", cutoff).Delete(&JobTombstone{})
	return result.RowsAffected, result.Error
}

func (s *Service) DeleteJobsForActor(ctx context.Context, actor executionapp.Actor, ids []uint) (*DeleteJobsResult, error) {
	unique := make([]uint, 0, len(ids))
	seen := make(map[uint]struct{}, len(ids))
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
	if len(unique) == 0 || len(unique) > maxJobDeleteBatch {
		return nil, ErrInvalidJobDeleteRequest
	}
	jobs, err := s.repo.ListJobInstancesByIDs(ctx, unique)
	if err != nil {
		return nil, err
	}
	byID := make(map[uint]*JobInstance, len(jobs))
	for _, job := range jobs {
		byID[job.ID] = job
	}
	taskIDs := make([]uint, 0, len(jobs))
	for _, job := range jobs {
		if job != nil && job.Source != JobSourceExternal && job.TaskID > 0 && job.TaskDeletedAt == nil {
			taskIDs = append(taskIDs, job.TaskID)
		}
	}
	tasks, _ := s.repo.GetTaskMetadataByIDs(ctx, taskIDs)
	result := &DeleteJobsResult{Deleted: []uint{}, Skipped: []JobDeleteSkip{}, Failed: []JobDeleteFailure{}}
	var targets []*JobInstance
	for _, id := range unique {
		job, ok := byID[id]
		if !ok {
			result.Skipped = append(result.Skipped, JobDeleteSkip{ID: id, Reason: JobDeleteSkipNotFound})
			continue
		}
		var task *Task
		if job.Source != JobSourceExternal && job.TaskID > 0 && job.TaskDeletedAt == nil {
			task = tasks[job.TaskID]
		}
		perms := EvaluateJobPermissions(job, task, actor)
		if !perms.CanView {
			result.Skipped = append(result.Skipped, JobDeleteSkip{ID: id, Reason: JobDeleteSkipNotFound})
			continue
		}
		if !perms.CanDelete {
			result.Skipped = append(result.Skipped, JobDeleteSkip{ID: id, Reason: JobDeleteSkipForbidden})
			continue
		}
		if !isJobDeletableStatus(job.Status) {
			result.Skipped = append(result.Skipped, JobDeleteSkip{ID: id, Reason: JobDeleteSkipNotTerminal})
			continue
		}
		targets = append(targets, job)
	}
	if len(targets) == 0 {
		return result, nil
	}
	if err := s.repo.DeleteJobInstancesCascade(ctx, targets, time.Now()); err != nil {
		for _, job := range targets {
			result.Failed = append(result.Failed, JobDeleteFailure{ID: job.ID, Message: err.Error()})
		}
		logger.WarnF(ctx, "[Sync] delete job instances failed: count=%d err=%v", len(targets), err)
		return result, nil
	}
	for _, job := range targets {
		s.forgetCDCDelayJob(job.ID)
		s.notifyJobStateChanged(job.ID)
		result.Deleted = append(result.Deleted, job.ID)
	}
	return result, nil
}

// @Summary 批量删除已结束的作业实例
// @Tags Sync
// @Accept json
// @Produce json
// @Param request body DeleteJobsRequest true "作业实例 ID 列表"
// @Success 200 {object} DeleteJobsResponse
// @Failure 400 {object} DeleteJobsResponse
// @Router /api/v1/sync/jobs/batch-delete [post]
func (h *Handler) DeleteJobs(c *gin.Context) {
	var req DeleteJobsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, DeleteJobsResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	actor := currentExecutionActor(c)
	item, reused, err := h.beginSyncSynchronousWrite(c, actor, jobDeleteOperationID, "", executionapp.RiskLevelR1, jobDeleteImpact, req)
	if err != nil {
		executionapp.WriteError(c, err)
		return
	}
	if reused {
		c.JSON(http.StatusOK, DeleteJobsResponse{Data: &DeleteJobsResult{Deleted: []uint{}, Skipped: []JobDeleteSkip{}, Failed: []JobDeleteFailure{}}})
		return
	}
	result, err := h.service.DeleteJobsForActor(c.Request.Context(), actor, req.IDs)
	h.finishSyncSynchronousWrite(c, item, "", err)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), DeleteJobsResponse{ErrorMsg: err.Error()})
		return
	}
	if len(result.Deleted) > 0 {
		_ = audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
			"delete", "sync_job", "", "", audit.AuditDetails{
				"operation_id": jobDeleteOperationID,
				"deleted":      result.Deleted,
				"skipped":      len(result.Skipped),
				"failed":       len(result.Failed),
			})
	}
	c.JSON(http.StatusOK, DeleteJobsResponse{Data: result})
}
