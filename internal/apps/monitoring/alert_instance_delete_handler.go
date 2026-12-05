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

package monitoring

import (
	"context"
	"errors"
	"net/http"

	"github.com/LeonYoah/stx/internal/apps/audit"
	"github.com/LeonYoah/stx/internal/apps/auth"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/httpx"
	"github.com/gin-gonic/gin"
)

const (
	AlertInstanceBatchDeleteOperationID = "monitoring.alert-instance.batch-delete"
	alertInstanceDeleteExecutionModule  = "monitoring_alert_instance"
	alertInstanceBatchDeleteImpact      = "只删除已恢复的告警，并同时删除它的处理记录和通知发送记录；本地告警会一并删除对应的进程事件，不可恢复。"
)

func (h *Handler) BatchDeleteAlertInstances(c *gin.Context) {
	var req BatchDeleteAlertInstancesRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	item, reused, err := h.beginAlertInstanceDelete(c, req)
	if err != nil {
		executionapp.WriteError(c, err)
		return
	}
	if reused {
		if item == nil || item.Status != executionapp.StatusSucceeded {
			executionapp.WriteError(c, executionapp.ErrConcurrentUpdate)
			return
		}
		c.JSON(http.StatusOK, Response{Data: &BatchDeleteAlertInstancesData{Results: []*AlertInstanceDeleteResult{}}})
		return
	}
	data, err := h.service.DeleteAlertInstances(c.Request.Context(), req.IDs)
	h.finishAlertInstanceDelete(c, item, err)
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, ErrAlertInstanceBatchInvalid) {
			status = http.StatusBadRequest
		}
		c.JSON(status, Response{ErrorMsg: err.Error()})
		return
	}
	if data.Deleted > 0 && h.auditRepo != nil {
		if recordErr := audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
			AlertInstanceBatchDeleteOperationID, "alert_instance", "", "", audit.AuditDetails{
				"ids":           req.IDs,
				"deleted":       data.Deleted,
				"skipped":       data.Skipped,
				"result_status": "succeeded",
				"trigger":       "manual",
			}); recordErr != nil {
			logger.WarnF(c.Request.Context(), "[Monitoring] 记录告警删除审计失败: %v", recordErr)
		}
	}
	c.JSON(http.StatusOK, Response{Data: data})
}

func (h *Handler) beginAlertInstanceDelete(c *gin.Context, payload any) (*executionapp.Execution, bool, error) {
	metadata := executionapp.MetadataFromGin(c)
	if h.executionService == nil || metadata.ClientType == "web" {
		return nil, false, nil
	}
	requestHash, err := executionapp.HashRequest(payload)
	if err != nil {
		return nil, false, err
	}
	actor := executionapp.Actor{}
	if user := auth.GetUserFromContext(c); user != nil {
		actor = executionapp.Actor{UserID: uint64(user.ID), IsAdmin: user.IsAdmin}
	}
	return h.executionService.BeginSynchronous(c.Request.Context(), actor, executionapp.SynchronousInput{
		OperationID: AlertInstanceBatchDeleteOperationID, Module: alertInstanceDeleteExecutionModule,
		RequestID: metadata.RequestID, IdempotencyKey: metadata.IdempotencyKey, RequestHash: requestHash,
		RiskLevel: executionapp.RiskLevelR1, Impact: alertInstanceBatchDeleteImpact, Confirmed: metadata.Confirmed,
		ConfirmationID: metadata.ConfirmationID, ClientType: metadata.ClientType,
	})
}

func (h *Handler) finishAlertInstanceDelete(c *gin.Context, item *executionapp.Execution, runErr error) {
	if h.executionService == nil || item == nil {
		return
	}
	finishContext := context.WithoutCancel(c.Request.Context())
	if err := h.executionService.FinishSynchronous(finishContext, item, "", runErr); err != nil {
		logger.WarnF(finishContext, "[Monitoring] 更新同步执行记录失败: execution_id=%s err=%v", item.ExecutionID, err)
	}
}
