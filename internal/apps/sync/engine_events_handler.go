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
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/LeonYoah/stx/internal/apps/audit"
	"github.com/LeonYoah/stx/internal/apps/auth"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/httpx"
	"github.com/gin-gonic/gin"
)

const (
	eventChannelUpdateOperationID = "sync.event-channel.update"
	eventChannelUpdateImpact      = "会修改该集群全部节点的 seatunnel.yaml（event-report-http），需滚动重启集群后生效。"
)

type EventChannelResponse struct {
	ErrorMsg string              `json:"error_msg"`
	Data     *EventChannelStatus `json:"data"`
}

type EngineEventIngestResponse struct {
	ErrorMsg string                   `json:"error_msg"`
	Data     *EngineEventIngestResult `json:"data"`
}

type JobEventListResponse struct {
	ErrorMsg string              `json:"error_msg"`
	Data     *JobEventListResult `json:"data"`
}

// @Summary 接收 SeaTunnel 引擎事件上报
// @Tags Sync
// @Accept json
// @Produce json
// @Param cluster_id path int true "集群 ID"
// @Param Authorization header string true "Bearer <事件通道 token>"
// @Param request body []object true "引擎事件批次"
// @Success 200 {object} EngineEventIngestResponse
// @Failure 401 {object} EngineEventIngestResponse
// @Router /api/v1/sync/engine-events/{cluster_id} [post]
func (h *Handler) IngestEngineEvents(c *gin.Context) {
	clusterID, ok := parseUintParam(c, "cluster_id")
	if !ok || clusterID == 0 {
		c.JSON(http.StatusOK, EngineEventIngestResponse{Data: &EngineEventIngestResult{Ignored: "invalid_cluster"}})
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, EngineEventIngestMaxBytes))
	if err != nil {
		logger.WarnF(c.Request.Context(), "[Sync] engine event batch rejected while reading: cluster=%d err=%v", clusterID, err)
		c.JSON(http.StatusOK, EngineEventIngestResponse{Data: &EngineEventIngestResult{Ignored: "body_too_large"}})
		return
	}
	result, err := h.service.IngestEngineEvents(context.WithoutCancel(c.Request.Context()), clusterID, c.GetHeader("Authorization"), body)
	if err != nil {
		if errors.Is(err, ErrEventChannelUnauthorized) {
			c.JSON(http.StatusUnauthorized, EngineEventIngestResponse{ErrorMsg: err.Error()})
			return
		}
		logger.ErrorF(c.Request.Context(), "[Sync] engine event batch failed: cluster=%d err=%v", clusterID, err)
		c.JSON(http.StatusInternalServerError, EngineEventIngestResponse{ErrorMsg: "failed to store engine events"})
		return
	}
	c.JSON(http.StatusOK, EngineEventIngestResponse{Data: result})
}

// @Summary 获取集群事件通道状态
// @Tags Sync
// @Produce json
// @Param cluster_id path int true "集群 ID"
// @Success 200 {object} EventChannelResponse
// @Failure 400 {object} EventChannelResponse
// @Failure 404 {object} EventChannelResponse
// @Router /api/v1/sync/event-channels/{cluster_id} [get]
func (h *Handler) GetEventChannel(c *gin.Context) {
	clusterID, ok := parseUintParam(c, "cluster_id")
	if !ok {
		c.JSON(http.StatusBadRequest, EventChannelResponse{ErrorMsg: "invalid cluster id"})
		return
	}
	status, err := h.service.GetEventChannel(c.Request.Context(), clusterID)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), EventChannelResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, EventChannelResponse{Data: status})
}

// @Summary 开关集群事件通道或轮换 token（改写 seatunnel.yaml，需滚动重启生效）
// @Tags Sync
// @Accept json
// @Produce json
// @Param cluster_id path int true "集群 ID"
// @Param request body UpdateEventChannelRequest true "事件通道设置"
// @Success 200 {object} EventChannelResponse
// @Failure 400 {object} EventChannelResponse
// @Failure 403 {object} EventChannelResponse
// @Failure 404 {object} EventChannelResponse
// @Failure 409 {object} EventChannelResponse
// @Failure 428 {object} EventChannelResponse
// @Router /api/v1/sync/event-channels/{cluster_id} [put]
func (h *Handler) UpdateEventChannel(c *gin.Context) {
	clusterID, ok := parseUintParam(c, "cluster_id")
	if !ok {
		c.JSON(http.StatusBadRequest, EventChannelResponse{ErrorMsg: "invalid cluster id"})
		return
	}
	var req UpdateEventChannelRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, EventChannelResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	actor := currentExecutionActor(c)
	moduleRef := strconv.FormatUint(uint64(clusterID), 10)
	item, reused, err := h.beginSyncSynchronousWrite(c, actor, eventChannelUpdateOperationID, moduleRef, executionapp.RiskLevelR2, eventChannelUpdateImpact, gin.H{"cluster_id": clusterID, "request": req})
	if err != nil {
		executionapp.WriteError(c, err)
		return
	}
	if reused {
		status, getErr := h.service.GetEventChannel(c.Request.Context(), clusterID)
		if getErr != nil {
			c.JSON(h.getStatusCodeForError(getErr), EventChannelResponse{ErrorMsg: getErr.Error()})
			return
		}
		c.JSON(http.StatusOK, EventChannelResponse{Data: status})
		return
	}
	status, err := h.service.UpdateEventChannelForActor(c.Request.Context(), actor, clusterID, &req)
	h.finishSyncSynchronousWrite(c, item, moduleRef, err)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), EventChannelResponse{ErrorMsg: err.Error()})
		return
	}
	_ = audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
		"update", "sync_event_channel", moduleRef, "", audit.AuditDetails{
			"operation_id":     eventChannelUpdateOperationID,
			"enabled":          status.Enabled,
			"rotate_token":     req.RotateToken,
			"restart_required": status.RestartRequired,
			"config_errors":    status.ConfigApplyError,
		})
	c.JSON(http.StatusOK, EventChannelResponse{Data: status})
}

// @Summary 获取作业事件时间线
// @Tags Sync
// @Produce json
// @Param id path int true "作业 ID"
// @Param types query string false "按事件类型过滤，逗号分隔"
// @Param page query int false "页码，从 1 开始"
// @Param page_size query int false "每页条数"
// @Success 200 {object} JobEventListResponse
// @Failure 400 {object} JobEventListResponse
// @Failure 403 {object} JobEventListResponse
// @Failure 404 {object} JobEventListResponse
// @Router /api/v1/sync/jobs/{id}/events [get]
func (h *Handler) ListJobEvents(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		c.JSON(http.StatusBadRequest, JobEventListResponse{ErrorMsg: "invalid job id"})
		return
	}
	var types []string
	if raw := strings.TrimSpace(c.Query("types")); raw != "" {
		types = strings.Split(raw, ",")
	}
	result, err := h.service.ListJobEventsForActor(c.Request.Context(), currentExecutionActor(c), id, types,
		parsePositiveInt(c.Query("page"), 1), parsePositiveInt(c.Query("page_size"), 50))
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), JobEventListResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, JobEventListResponse{Data: result})
}

func (h *Handler) beginSyncSynchronousWrite(c *gin.Context, actor executionapp.Actor, operationID, moduleRef string, risk executionapp.RiskLevel, impact string, payload any) (*executionapp.Execution, bool, error) {
	metadata := executionapp.MetadataFromGin(c)
	if h == nil || h.service == nil || h.service.executionService == nil || metadata.ClientType == "web" {
		return nil, false, nil
	}
	requestHash, err := executionapp.HashRequest(payload)
	if err != nil {
		return nil, false, err
	}
	return h.service.executionService.BeginSynchronous(c.Request.Context(), actor, executionapp.SynchronousInput{
		OperationID:    operationID,
		Module:         "sync",
		ModuleRef:      moduleRef,
		RequestID:      metadata.RequestID,
		IdempotencyKey: metadata.IdempotencyKey,
		RequestHash:    requestHash,
		RiskLevel:      risk,
		Impact:         impact,
		Confirmed:      metadata.Confirmed,
		ConfirmationID: metadata.ConfirmationID,
		ClientType:     metadata.ClientType,
	})
}

func (h *Handler) finishSyncSynchronousWrite(c *gin.Context, item *executionapp.Execution, resultRef string, runErr error) {
	if h == nil || h.service == nil || h.service.executionService == nil || item == nil {
		return
	}
	finishContext := context.WithoutCancel(c.Request.Context())
	if err := h.service.executionService.FinishSynchronous(finishContext, item, resultRef, runErr); err != nil {
		logger.WarnF(finishContext, "failed to finish execution: execution_id=%s err=%v", item.ExecutionID, err)
	}
}
