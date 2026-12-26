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

package audit

import (
	"context"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/LeonYoah/stx/internal/pkg/timex"
)

type Repository struct {
	db *gorm.DB
}

func NewRepository(db *gorm.DB) *Repository {
	return &Repository{db: db}
}

func (r *Repository) LookupUsername(ctx context.Context, userID uint) string {
	if r == nil || r.db == nil || userID == 0 {
		return ""
	}
	var username string
	err := r.db.WithContext(ctx).Table("auth_users").Select("username").Where("id = ?", userID).Limit(1).Scan(&username).Error
	if err != nil {
		return ""
	}
	return strings.TrimSpace(username)
}

func (r *Repository) CreateCommandLog(ctx context.Context, log *CommandLog) error {

	if log.CommandID == "" {
		return ErrCommandIDEmpty
	}
	if log.AgentID == "" {
		return ErrAgentIDEmpty
	}
	if log.CommandType == "" {
		return ErrCommandTypeEmpty
	}

	if ShouldSkipVolatileProbeCommandLog(log) {
		return nil
	}
	prepareCommandLogForWrite(log)
	result := r.db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(log)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrCommandIDDuplicate
	}
	return nil
}

func (r *Repository) GetCommandLogByID(ctx context.Context, id uint) (*CommandLog, error) {
	var log CommandLog
	if err := r.db.WithContext(ctx).First(&log, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrCommandLogNotFound
		}
		return nil, err
	}
	return &log, nil
}

func (r *Repository) GetCommandLogByIDForOwner(ctx context.Context, id, ownerUserID uint, includeAll bool) (*CommandLog, error) {
	var log CommandLog
	query := r.db.WithContext(ctx).Where("id = ?", id)
	if !includeAll {
		query = query.Where("created_by = ?", ownerUserID)
	}
	if err := query.First(&log).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrCommandLogNotFound
		}
		return nil, err
	}
	return &log, nil
}

func (r *Repository) GetCommandLogByCommandID(ctx context.Context, commandID string) (*CommandLog, error) {
	var log CommandLog
	if err := r.db.WithContext(ctx).Where("command_id = ?", commandID).Take(&log).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrCommandLogNotFound
		}
		return nil, err
	}
	return &log, nil
}

func (r *Repository) ListCommandLogs(ctx context.Context, filter *CommandLogFilter) ([]*CommandLog, int64, error) {
	query := r.db.WithContext(ctx).Model(&CommandLog{})

	if filter != nil {
		if filter.CommandID != "" {
			query = query.Where("command_id = ?", filter.CommandID)
		}
		if filter.AgentID != "" {
			query = query.Where("agent_id = ?", filter.AgentID)
		}
		if filter.HostID != nil {
			query = query.Where("host_id = ?", *filter.HostID)
		}
		if filter.FilterByHostIDs {
			if len(filter.HostIDs) == 0 {
				return []*CommandLog{}, 0, nil
			}
			query = query.Where("host_id IN ?", filter.HostIDs)
		}
		if filter.FilterUnsetHost && len(filter.ExcludeHostIDs) > 0 {
			query = query.Where("(host_id IS NULL OR host_id NOT IN ?)", filter.ExcludeHostIDs)
		}
		if filter.CommandType != "" {
			query = query.Where("command_type = ?", filter.CommandType)
		}
		if filter.Status != "" {
			query = query.Where("status = ?", filter.Status)
		}
		if filter.StartTime != nil {
			query = query.Where("created_at >= ?", timex.Bound(*filter.StartTime))
		}
		if filter.EndTime != nil {
			query = query.Where("created_at <= ?", timex.Bound(*filter.EndTime))
		}
		if filter.CreatedBy != nil {
			query = query.Where("created_by = ?", *filter.CreatedBy)
		}
		if filter.RequestID != "" {
			query = query.Where("request_id = ?", filter.RequestID)
		}
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	if filter != nil && filter.PageSize > 0 {
		offset := 0
		if filter.Page > 0 {
			offset = (filter.Page - 1) * filter.PageSize
		}
		query = query.Offset(offset).Limit(filter.PageSize)
	}

	if filter != nil && filter.Lite {
		query = query.Select(
			"id", "command_id", "request_id", "execution_id", "agent_id", "host_id", "command_type",
			"client_type", "display_command", "parameters", "status", "progress", "started_at",
			"finished_at", "created_at", "created_by",
		)
	}

	var logs []*CommandLog
	if err := query.Order("created_at DESC").Find(&logs).Error; err != nil {
		return nil, 0, err
	}

	return logs, total, nil
}

func (r *Repository) CountCommandsByRequestIDs(ctx context.Context, requestIDs []string) (map[string]int64, error) {
	counts := make(map[string]int64)
	if r == nil || r.db == nil || len(requestIDs) == 0 {
		return counts, nil
	}
	var rows []struct {
		RequestID string
		Total     int64
	}
	err := r.db.WithContext(ctx).Model(&CommandLog{}).
		Select("request_id, COUNT(*) as total").
		Where("request_id IN ?", requestIDs).
		Group("request_id").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		counts[row.RequestID] = row.Total
	}
	return counts, nil
}

func (r *Repository) UpdateCommandLog(ctx context.Context, log *CommandLog) error {

	var existing CommandLog
	if err := r.db.WithContext(ctx).First(&existing, log.ID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrCommandLogNotFound
		}
		return err
	}

	prepareCommandLogForWrite(log)
	return r.db.WithContext(ctx).Save(log).Error
}

func (r *Repository) UpdateCommandLogStatus(ctx context.Context, id uint, updates map[string]interface{}) error {
	prepareCommandLogUpdatesForWrite(updates)
	result := r.db.WithContext(ctx).Model(&CommandLog{}).Where("id = ?", id).Updates(updates)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrCommandLogNotFound
	}
	return nil
}

func (r *Repository) ApplyCommandResponse(ctx context.Context, commandID string, status CommandStatus, progress int, appendOutput, errMsg string, now time.Time) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var cmdLog CommandLog
		if err := tx.Select("id", "output", "started_at").Where("command_id = ?", commandID).Take(&cmdLog).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrCommandLogNotFound
			}
			return err
		}
		updates := map[string]interface{}{
			"status":   status,
			"progress": progress,
		}
		if appendOutput != "" {
			updates["output"] = AppendCommandLogOutput(cmdLog.Output, appendOutput)
		}
		if errMsg != "" {
			updates["error"] = errMsg
		}
		if status == CommandStatusRunning && cmdLog.StartedAt == nil {
			updates["started_at"] = now.UTC()
		}
		if status == CommandStatusSuccess || status == CommandStatusFailed || status == CommandStatusCancelled {
			updates["finished_at"] = now.UTC()
		}
		prepareCommandLogUpdatesForWrite(updates)
		return tx.Model(&CommandLog{}).Where("id = ?", cmdLog.ID).Updates(updates).Error
	})
}
func (r *Repository) DeleteCommandLog(ctx context.Context, id uint) error {
	result := r.db.WithContext(ctx).Delete(&CommandLog{}, id)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrCommandLogNotFound
	}
	return nil
}

func (r *Repository) CreateAuditLog(ctx context.Context, log *AuditLog) error {

	if log.Action == "" {
		return ErrActionEmpty
	}
	if log.ResourceType == "" {
		return ErrResourceTypeEmpty
	}
	log.Details = RedactDetails(log.Details)
	applyAuditEnvironment(log)

	return r.db.WithContext(ctx).Create(log).Error
}

func (r *Repository) GetAuditLogByID(ctx context.Context, id uint) (*AuditLog, error) {
	var log AuditLog
	if err := r.db.WithContext(ctx).First(&log, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrAuditLogNotFound
		}
		return nil, err
	}
	return &log, nil
}

func (r *Repository) GetAuditLogByIDForOwner(ctx context.Context, id, ownerUserID uint, includeAll bool) (*AuditLog, error) {
	var log AuditLog
	query := r.db.WithContext(ctx).Where("id = ?", id)
	if !includeAll {
		query = query.Where("user_id = ?", ownerUserID)
	}
	if err := query.First(&log).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrAuditLogNotFound
		}
		return nil, err
	}
	return &log, nil
}

func (r *Repository) UpdateAuditLogDetailsByExecutionID(ctx context.Context, executionID string, extraDetails map[string]any) error {
	if r == nil || r.db == nil || strings.TrimSpace(executionID) == "" || len(extraDetails) == 0 {
		return nil
	}
	var logs []*AuditLog
	if err := r.db.WithContext(ctx).Where("execution_id = ?", strings.TrimSpace(executionID)).Find(&logs).Error; err != nil {
		return err
	}
	for _, l := range logs {
		if l.Details == nil {
			l.Details = make(AuditDetails)
		}
		for k, v := range extraDetails {
			l.Details[k] = v
		}
		l.Details = RedactDetails(l.Details)
		if err := r.db.WithContext(ctx).Model(l).Update("details", l.Details).Error; err != nil {
			return err
		}
	}
	return nil
}

func (r *Repository) ListAuditLogs(ctx context.Context, filter *AuditLogFilter) ([]*AuditLog, int64, error) {
	query := r.db.WithContext(ctx).Model(&AuditLog{})

	query = query.Where("action NOT IN ? AND resource_type NOT IN ?",
		[]string{"agent.command", "agent_log", "agent_error", "agent_warning"},
		[]string{"agent", "agent_command"},
	)

	if filter != nil {
		if !filter.IncludeAll && filter.UserID != nil {
			query = query.Where("user_id = ?", *filter.UserID)
		}

		if filter.IncludeAll && filter.UserID != nil {
			query = query.Where("user_id = ?", *filter.UserID)
		}

		if filter.Username != "" {

			like := "%" + filter.Username + "%"
			clause := "LOWER(username) LIKE LOWER(?)"
			args := []interface{}{like}
			if strings.Contains(strings.ToLower(filter.Username), "agent") {
				clause += " OR LOWER(resource_type) LIKE LOWER(?) OR LOWER(action) LIKE LOWER(?)"
				args = append(args, "%agent%", "agent%")
			}
			query = query.Where(clause, args...)
		}

		if filter.Action != "" {
			query = query.Where("action = ?", filter.Action)
		}
		if actions := ActionsForGroup(filter.ActionGroup); len(actions) > 0 {
			query = query.Where("action IN ?", actions)
		}

		if filter.ResourceType != "" {
			query = query.Where("resource_type = ?", filter.ResourceType)
		}

		if filter.ResourceID != "" {
			query = query.Where("resource_id = ?", filter.ResourceID)
		}
		if filter.RequestID != "" {
			query = query.Where("request_id = ?", filter.RequestID)
		}
		if filter.ExecutionID != "" {
			query = query.Where("execution_id = ?", filter.ExecutionID)
		}
		if filter.CommandID != "" {
			query = query.Where("command_id = ?", filter.CommandID)
		}
		if filter.ClientType != "" {
			switch filter.ClientType {
			case "web":

				query = query.Where("(client_type = ? OR (COALESCE(client_type, '') = '' AND user_id IS NOT NULL))", "web")
			case "system":
				query = query.Where("(client_type IN ? OR (COALESCE(client_type, '') = '' AND user_id IS NULL))", []string{"system", "api"})
			default:
				query = query.Where("client_type = ?", filter.ClientType)
			}
		}
		if filter.ResultStatus != "" {
			query = query.Where("result_status = ?", filter.ResultStatus)
		}
		if filter.Environment == "unset" {
			query = query.Where("COALESCE(environment, '') = ''")
		} else if filter.Environment != "" {
			query = query.Where("environment = ?", filter.Environment)
		}

		if filter.Trigger == "auto" || filter.Trigger == "manual" {
			query = query.Where("trigger = ?", filter.Trigger)
		}

		if filter.StartTime != nil {
			query = query.Where("created_at >= ?", timex.Bound(*filter.StartTime))
		}
		if filter.EndTime != nil {
			query = query.Where("created_at <= ?", timex.Bound(*filter.EndTime))
		}
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	if filter != nil && filter.PageSize > 0 {
		offset := 0
		if filter.Page > 0 {
			offset = (filter.Page - 1) * filter.PageSize
		}
		query = query.Offset(offset).Limit(filter.PageSize)
	}

	var logs []*AuditLog
	if err := query.Order("created_at DESC").Find(&logs).Error; err != nil {
		return nil, 0, err
	}

	return logs, total, nil
}

func (r *Repository) DeleteAuditLog(ctx context.Context, id uint) error {
	result := r.db.WithContext(ctx).Delete(&AuditLog{}, id)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrAuditLogNotFound
	}
	return nil
}

func (r *Repository) DeleteAuditLogsBefore(ctx context.Context, before interface{}) (int64, error) {
	result := r.db.WithContext(ctx).Where("created_at < ?", timex.BoundAny(before)).Delete(&AuditLog{})
	return result.RowsAffected, result.Error
}

func (r *Repository) DeleteCommandLogsBefore(ctx context.Context, before interface{}) (int64, error) {
	result := r.db.WithContext(ctx).Where("created_at < ?", timex.BoundAny(before)).Delete(&CommandLog{})
	return result.RowsAffected, result.Error
}

func (r *Repository) ExistsByCommandID(ctx context.Context, commandID string) (bool, error) {
	var count int64
	if err := r.db.WithContext(ctx).Model(&CommandLog{}).Where("command_id = ?", commandID).Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}
