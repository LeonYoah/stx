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
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/LeonYoah/stx/internal/apps/auth"
	"github.com/LeonYoah/stx/internal/pkg/environment"
	"github.com/LeonYoah/stx/internal/pkg/httpx"
	"github.com/LeonYoah/stx/internal/pkg/locale"
	"github.com/gin-gonic/gin"
)

type HostEnvironmentResolver func(ctx context.Context) (map[uint]string, error)

type Handler struct {
	repo                    *Repository
	hostEnvironmentResolver HostEnvironmentResolver
}

func NewHandler(repo *Repository) *Handler {
	return &Handler{repo: repo}
}

func (h *Handler) SetHostEnvironmentResolver(resolver HostEnvironmentResolver) {
	h.hostEnvironmentResolver = resolver
}

type ListCommandLogsRequest struct {
	Current     int           `json:"current" form:"current" binding:"min=1"`
	Size        int           `json:"size" form:"size" binding:"min=1,max=100"`
	CommandID   string        `json:"command_id" form:"command_id"`
	AgentID     string        `json:"agent_id" form:"agent_id"`
	HostID      *uint         `json:"host_id" form:"host_id"`
	Environment string        `json:"environment" form:"environment"`
	CommandType string        `json:"command_type" form:"command_type"`
	RequestID   string        `json:"request_id" form:"request_id"`
	Status      CommandStatus `json:"status" form:"status"`
	StartTime   string        `json:"start_time" form:"start_time"`
	EndTime     string        `json:"end_time" form:"end_time"`
	Lite        bool          `json:"lite" form:"lite"`
}

type ListCommandLogsResponse struct {
	ErrorMsg string `json:"error_msg"`
	Data     *struct {
		Total    int64             `json:"total"`
		Commands []*CommandLogInfo `json:"commands"`
	} `json:"data"`
}

type GetCommandLogResponse struct {
	ErrorMsg string          `json:"error_msg"`
	Data     *CommandLogInfo `json:"data"`
}

type ListAuditLogsRequest struct {
	Current      int    `json:"current" form:"current" binding:"min=1"`
	Size         int    `json:"size" form:"size" binding:"min=1,max=100"`
	UserID       *uint  `json:"user_id" form:"user_id"`
	Username     string `json:"username" form:"username"`
	Action       string `json:"action" form:"action"`
	ActionGroup  string `json:"action_group" form:"action_group"`
	ResourceType string `json:"resource_type" form:"resource_type"`
	ResourceID   string `json:"resource_id" form:"resource_id"`
	RequestID    string `json:"request_id" form:"request_id"`
	ExecutionID  string `json:"execution_id" form:"execution_id"`
	CommandID    string `json:"command_id" form:"command_id"`
	ClientType   string `json:"client_type" form:"client_type"`
	ResultStatus string `json:"result_status" form:"result_status"`
	Environment  string `json:"environment" form:"environment"`
	Trigger      string `json:"trigger" form:"trigger"`
	StartTime    string `json:"start_time" form:"start_time"`
	EndTime      string `json:"end_time" form:"end_time"`
}

type ListAuditLogsResponse struct {
	ErrorMsg string `json:"error_msg"`
	Data     *struct {
		Total int64           `json:"total"`
		Logs  []*AuditLogInfo `json:"logs"`
	} `json:"data"`
}

type GetAuditLogResponse struct {
	ErrorMsg string        `json:"error_msg"`
	Data     *AuditLogInfo `json:"data"`
}

// @Tags audit
// @Param request query ListCommandLogsRequest true "查询参数"
// @Produce json
// @Success 200 {object} ListCommandLogsResponse
// @Router /api/v1/commands [get]
func (h *Handler) ListCommandLogs(c *gin.Context) {
	req := &ListCommandLogsRequest{Current: 1, Size: 20}
	if err := c.ShouldBindQuery(req); err != nil {
		c.JSON(http.StatusBadRequest, ListCommandLogsResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}

	var startTime, endTime *time.Time
	if req.StartTime != "" {
		t, err := time.Parse(time.RFC3339, req.StartTime)
		if err != nil {
			c.JSON(http.StatusBadRequest, ListCommandLogsResponse{
				ErrorMsg: locale.Pick(c.Request.Context(), "无效的开始时间格式，请使用 RFC3339 格式", "Invalid start_time format, use RFC3339"),
			})
			return
		}
		startTime = &t
	}
	if req.EndTime != "" {
		t, err := time.Parse(time.RFC3339, req.EndTime)
		if err != nil {
			c.JSON(http.StatusBadRequest, ListCommandLogsResponse{
				ErrorMsg: locale.Pick(c.Request.Context(), "无效的结束时间格式，请使用 RFC3339 格式", "Invalid end_time format, use RFC3339"),
			})
			return
		}
		utc := t.UTC()
		y, m, d := utc.Date()
		endOfDay := time.Date(y, m, d, 23, 59, 59, 999999999, time.UTC)
		endTime = &endOfDay
	}

	envFilter, ok := parseEnvironmentFilter(req.Environment)
	if !ok {
		c.JSON(http.StatusBadRequest, ListCommandLogsResponse{
			ErrorMsg: invalidEnvironmentFilterMsg(c),
		})
		return
	}

	filter := &CommandLogFilter{
		CommandID:   req.CommandID,
		AgentID:     req.AgentID,
		HostID:      req.HostID,
		CommandType: req.CommandType,
		RequestID:   req.RequestID,
		Status:      req.Status,
		StartTime:   startTime,
		EndTime:     endTime,
		Page:        req.Current,
		PageSize:    req.Size,
	}
	user := auth.GetUserFromContext(c)
	if user == nil {
		c.JSON(http.StatusForbidden, ListCommandLogsResponse{ErrorMsg: "permission denied"})
		return
	}
	if !user.IsAdmin {
		ownerUserID := uint(user.ID)
		filter.CreatedBy = &ownerUserID
	}

	var hostEnvs map[uint]string
	if h.hostEnvironmentResolver != nil {
		resolved, resolveErr := h.hostEnvironmentResolver(c.Request.Context())
		if resolveErr != nil {
			if envFilter != "" {
				c.JSON(http.StatusInternalServerError, ListCommandLogsResponse{ErrorMsg: resolveErr.Error()})
				return
			}
		} else {
			hostEnvs = resolved
		}
	}
	if envFilter != "" {
		if h.hostEnvironmentResolver == nil {
			c.JSON(http.StatusOK, ListCommandLogsResponse{
				Data: &struct {
					Total    int64             `json:"total"`
					Commands []*CommandLogInfo `json:"commands"`
				}{
					Total:    0,
					Commands: []*CommandLogInfo{},
				},
			})
			return
		}
		if envFilter == "unset" {
			filter.FilterUnsetHost = true
			for hostID, rawEnv := range hostEnvs {
				if parsed, err := environment.Parse(rawEnv); err == nil && parsed != "" {
					filter.ExcludeHostIDs = append(filter.ExcludeHostIDs, hostID)
				}
			}
		} else {
			filter.FilterByHostIDs = true
			for hostID, rawEnv := range hostEnvs {
				if parsed, err := environment.Parse(rawEnv); err == nil && parsed == envFilter {
					filter.HostIDs = append(filter.HostIDs, hostID)
				}
			}
		}
	}

	logs, total, err := h.repo.ListCommandLogs(c.Request.Context(), filter)
	if err != nil {
		c.JSON(http.StatusInternalServerError, ListCommandLogsResponse{ErrorMsg: err.Error()})
		return
	}

	commands := make([]*CommandLogInfo, len(logs))
	for i, log := range logs {
		info := log.ToCommandLogInfo()
		if hostEnvs != nil && log.HostID != nil {
			if parsed, parseErr := environment.Parse(hostEnvs[*log.HostID]); parseErr == nil && parsed != "" {
				info.HostEnvironment = parsed
			}
		}
		commands[i] = info
	}

	c.JSON(http.StatusOK, ListCommandLogsResponse{
		Data: &struct {
			Total    int64             `json:"total"`
			Commands []*CommandLogInfo `json:"commands"`
		}{
			Total:    total,
			Commands: commands,
		},
	})
}

// @Tags audit
// @Produce json
// @Param id path int true "命令日志ID"
// @Success 200 {object} GetCommandLogResponse
// @Router /api/v1/commands/{id} [get]
func (h *Handler) GetCommandLog(c *gin.Context) {
	logID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, GetCommandLogResponse{
			ErrorMsg: locale.Pick(c.Request.Context(), "无效的命令日志 ID", "Invalid command log ID"),
		})
		return
	}

	user := auth.GetUserFromContext(c)
	if user == nil {
		c.JSON(http.StatusForbidden, GetCommandLogResponse{ErrorMsg: "permission denied"})
		return
	}
	log, err := h.repo.GetCommandLogByIDForOwner(c.Request.Context(), uint(logID), uint(user.ID), user.IsAdmin)
	if err != nil {
		statusCode := h.getStatusCodeForError(err)
		c.JSON(statusCode, GetCommandLogResponse{ErrorMsg: err.Error()})
		return
	}

	c.JSON(http.StatusOK, GetCommandLogResponse{Data: log.ToCommandLogInfo()})
}

// @Tags audit
// @Param request query ListAuditLogsRequest true "查询参数"
// @Produce json
// @Success 200 {object} ListAuditLogsResponse
// @Router /api/v1/audit-logs [get]
func (h *Handler) ListAuditLogs(c *gin.Context) {
	req := &ListAuditLogsRequest{Current: 1, Size: 20}
	if err := c.ShouldBindQuery(req); err != nil {
		c.JSON(http.StatusBadRequest, ListAuditLogsResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}

	var startTime, endTime *time.Time
	if req.StartTime != "" {
		t, err := time.Parse(time.RFC3339, req.StartTime)
		if err != nil {
			c.JSON(http.StatusBadRequest, ListAuditLogsResponse{
				ErrorMsg: locale.Pick(c.Request.Context(), "无效的开始时间格式，请使用 RFC3339 格式", "Invalid start_time format, use RFC3339"),
			})
			return
		}
		startTime = &t
	}
	if req.EndTime != "" {
		t, err := time.Parse(time.RFC3339, req.EndTime)
		if err != nil {
			c.JSON(http.StatusBadRequest, ListAuditLogsResponse{
				ErrorMsg: locale.Pick(c.Request.Context(), "无效的结束时间格式，请使用 RFC3339 格式", "Invalid end_time format, use RFC3339"),
			})
			return
		}
		utc := t.UTC()
		y, m, d := utc.Date()
		endOfDay := time.Date(y, m, d, 23, 59, 59, 999999999, time.UTC)
		endTime = &endOfDay
	}

	envFilter, ok := parseEnvironmentFilter(req.Environment)
	if !ok {
		c.JSON(http.StatusBadRequest, ListAuditLogsResponse{
			ErrorMsg: invalidEnvironmentFilterMsg(c),
		})
		return
	}

	filter := &AuditLogFilter{
		UserID:       req.UserID,
		Username:     req.Username,
		Action:       req.Action,
		ActionGroup:  req.ActionGroup,
		ResourceType: req.ResourceType,
		ResourceID:   req.ResourceID,
		RequestID:    req.RequestID,
		ExecutionID:  req.ExecutionID,
		CommandID:    req.CommandID,
		ClientType:   req.ClientType,
		ResultStatus: req.ResultStatus,
		Environment:  envFilter,
		Trigger:      req.Trigger,
		StartTime:    startTime,
		EndTime:      endTime,
		Page:         req.Current,
		PageSize:     req.Size,
	}
	user := auth.GetUserFromContext(c)
	if user == nil {
		c.JSON(http.StatusForbidden, ListAuditLogsResponse{ErrorMsg: "permission denied"})
		return
	}
	if user.IsAdmin {
		filter.IncludeAll = true
	} else {
		ownerUserID := uint(user.ID)
		filter.UserID = &ownerUserID
		filter.Username = ""
	}

	logs, total, err := h.repo.ListAuditLogs(c.Request.Context(), filter)
	if err != nil {
		c.JSON(http.StatusInternalServerError, ListAuditLogsResponse{ErrorMsg: err.Error()})
		return
	}

	auditLogs := make([]*AuditLogInfo, len(logs))
	requestIDs := make([]string, 0, len(logs))
	for i, log := range logs {
		auditLogs[i] = log.ToAuditLogInfo()
		if log.RequestID != "" {
			requestIDs = append(requestIDs, log.RequestID)
		}
	}
	if counts, countErr := h.repo.CountCommandsByRequestIDs(c.Request.Context(), requestIDs); countErr == nil {
		for _, item := range auditLogs {
			if item != nil && item.RequestID != "" {
				item.CommandCount = int(counts[item.RequestID])
			}
		}
	}

	c.JSON(http.StatusOK, ListAuditLogsResponse{
		Data: &struct {
			Total int64           `json:"total"`
			Logs  []*AuditLogInfo `json:"logs"`
		}{
			Total: total,
			Logs:  auditLogs,
		},
	})
}

// @Tags audit
// @Produce json
// @Param id path int true "审计日志ID"
// @Success 200 {object} GetAuditLogResponse
// @Router /api/v1/audit-logs/{id} [get]
func (h *Handler) GetAuditLog(c *gin.Context) {
	logID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, GetAuditLogResponse{
			ErrorMsg: locale.Pick(c.Request.Context(), "无效的审计日志 ID", "Invalid audit log ID"),
		})
		return
	}

	user := auth.GetUserFromContext(c)
	if user == nil {
		c.JSON(http.StatusForbidden, GetAuditLogResponse{ErrorMsg: "permission denied"})
		return
	}
	log, err := h.repo.GetAuditLogByIDForOwner(c.Request.Context(), uint(logID), uint(user.ID), user.IsAdmin)
	if err != nil {
		statusCode := h.getStatusCodeForError(err)
		c.JSON(statusCode, GetAuditLogResponse{ErrorMsg: err.Error()})
		return
	}

	c.JSON(http.StatusOK, GetAuditLogResponse{Data: log.ToAuditLogInfo()})
}

func (h *Handler) getStatusCodeForError(err error) int {
	switch {
	case errors.Is(err, ErrCommandLogNotFound):
		return http.StatusNotFound
	case errors.Is(err, ErrAuditLogNotFound):
		return http.StatusNotFound
	case errors.Is(err, ErrCommandIDDuplicate):
		return http.StatusConflict
	case errors.Is(err, ErrCommandIDEmpty),
		errors.Is(err, ErrAgentIDEmpty),
		errors.Is(err, ErrCommandTypeEmpty),
		errors.Is(err, ErrActionEmpty),
		errors.Is(err, ErrResourceTypeEmpty):
		return http.StatusBadRequest
	default:
		return http.StatusInternalServerError
	}
}

func parseEnvironmentFilter(raw string) (string, bool) {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" {
		return "", true
	}
	if trimmed == "unset" {
		return "unset", true
	}
	parsed, err := environment.Parse(trimmed)
	if err != nil || parsed == "" {
		return "", false
	}
	return parsed, true
}

func invalidEnvironmentFilterMsg(c *gin.Context) string {
	return locale.Pick(c.Request.Context(),
		"无效的环境筛选参数，仅支持 dev、test、prod 或 unset",
		"Invalid environment filter, use dev, test, prod or unset")
}
