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
package retention

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/LeonYoah/stx/internal/apps/audit"
	"github.com/LeonYoah/stx/internal/apps/auth"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/httpx"
)

const (
	SetOperationID = "admin.retention.set"
	setImpact      = "修改数据保留设置会改变后续自动清理的范围；超过保留天数的历史记录会被永久删除。"
)

type Handler struct {
	service          *Service
	executionService *executionapp.Service
	auditRepo        *audit.Repository
}

func NewHandler(service *Service, executionService *executionapp.Service, auditRepo *audit.Repository) *Handler {
	return &Handler{service: service, executionService: executionService, auditRepo: auditRepo}
}

func statusForError(err error) int {
	if errors.Is(err, ErrInvalidRequest) {
		return http.StatusBadRequest
	}
	return http.StatusInternalServerError
}

func (h *Handler) GetSettings(c *gin.Context) {
	data, err := h.service.GetSettings(c.Request.Context())
	if err != nil {
		c.JSON(statusForError(err), SettingsResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, SettingsResponse{Data: data})
}

func (h *Handler) PutSettings(c *gin.Context) {
	var req UpdateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, SettingsResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	if err := validateUpdate(&req); err != nil {
		c.JSON(http.StatusBadRequest, SettingsResponse{ErrorMsg: err.Error()})
		return
	}
	item, reused, err := h.begin(c, req)
	if err != nil {
		executionapp.WriteError(c, err)
		return
	}
	if reused {
		if item == nil || item.Status != executionapp.StatusSucceeded {
			executionapp.WriteError(c, executionapp.ErrConcurrentUpdate)
			return
		}
		h.GetSettings(c)
		return
	}
	before, after, err := h.service.SaveSettings(c.Request.Context(), &req)
	h.finish(c, item, err)
	if err != nil {
		c.JSON(statusForError(err), SettingsResponse{ErrorMsg: err.Error()})
		return
	}
	_ = audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
		"update", "data_retention_settings", "", "", audit.AuditDetails{
			"operation_id": SetOperationID,
			"before":       before,
			"after":        after,
		})
	c.JSON(http.StatusOK, SettingsResponse{Data: after})
}

func (h *Handler) begin(c *gin.Context, req UpdateRequest) (*executionapp.Execution, bool, error) {
	metadata := executionapp.MetadataFromGin(c)
	if h.executionService == nil || metadata.ClientType == "web" {
		return nil, false, nil
	}
	requestHash, err := executionapp.HashRequest(req)
	if err != nil {
		return nil, false, err
	}
	actor := executionapp.Actor{UserID: auth.GetUserIDFromContext(c)}
	if user := auth.GetUserFromContext(c); user != nil {
		actor.IsAdmin = user.IsAdmin
	}
	return h.executionService.BeginSynchronous(c.Request.Context(), actor, executionapp.SynchronousInput{
		OperationID: SetOperationID, Module: "admin", ModuleRef: "data_retention",
		RequestID: metadata.RequestID, IdempotencyKey: metadata.IdempotencyKey, RequestHash: requestHash,
		RiskLevel: executionapp.RiskLevelR1, Impact: setImpact, Confirmed: metadata.Confirmed,
		ConfirmationID: metadata.ConfirmationID, ClientType: metadata.ClientType,
	})
}

func (h *Handler) finish(c *gin.Context, item *executionapp.Execution, runErr error) {
	if h.executionService == nil || item == nil {
		return
	}
	finishContext := context.WithoutCancel(c.Request.Context())
	if err := h.executionService.FinishSynchronous(finishContext, item, "data_retention", runErr); err != nil {
		logger.WarnF(finishContext, "[DataRetention] 更新公共执行记录失败: execution_id=%s err=%v", item.ExecutionID, err)
	}
}
