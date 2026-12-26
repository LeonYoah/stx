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
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/LeonYoah/stx/internal/apps/audit"
	"github.com/LeonYoah/stx/internal/apps/auth"
	clusterapp "github.com/LeonYoah/stx/internal/apps/cluster"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/environment"
	"github.com/LeonYoah/stx/internal/pkg/httpx"
	"github.com/LeonYoah/stx/internal/pkg/locale"
	"github.com/LeonYoah/stx/internal/pkg/timex"
	"go.uber.org/zap"
)

type Handler struct {
	service   *Service
	auditRepo *audit.Repository
}

func NewHandler(service *Service) *Handler {
	return &Handler{service: service}
}

func (h *Handler) SetAuditRepository(repo *audit.Repository) {
	h.auditRepo = repo
}

func (h *Handler) GetWorkspaceBootstrap(c *gin.Context) {
	lang := diagnosticsLanguageFromRequest(c)
	envFilter, ok := parseDiagnosticsEnvironmentFilter(c.Query("environment"))
	if !ok {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: invalidEnvironmentFilterMessage(c)})
		return
	}
	req := &WorkspaceBootstrapRequest{
		Environment: envFilter,
		Source:      strings.TrimSpace(c.Query("source")),
		AlertID:     strings.TrimSpace(c.Query("alert_id")),
	}

	if clusterIDStr := strings.TrimSpace(c.Query("cluster_id")); clusterIDStr != "" {
		clusterID, err := strconv.ParseUint(clusterIDStr, 10, 32)
		if err != nil {
			c.JSON(http.StatusBadRequest, Response{ErrorMsg: "invalid cluster_id"})
			return
		}
		value := uint(clusterID)
		req.ClusterID = &value
	}

	data, err := h.service.GetWorkspaceBootstrap(c.Request.Context(), req)
	if err != nil {
		c.JSON(http.StatusInternalServerError, Response{ErrorMsg: "Failed to get diagnostics workspace bootstrap: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, Response{Data: localizeWorkspaceBootstrapData(data, lang)})
}

// @Tags diagnostics
// @Produce json
// @Success 200 {object} Response
// @Router /api/v1/diagnostics/resources [get]
func (h *Handler) ListDiagnosticResources(c *gin.Context) {
	c.JSON(http.StatusOK, Response{Data: ListDiagnosticResources()})
}

// @Tags diagnostics
// @Produce json
// @Param code path string true "诊断资源编码"
// @Success 200 {object} Response
// @Failure 404 {object} Response
// @Router /api/v1/diagnostics/resources/{code} [get]
func (h *Handler) GetDiagnosticResource(c *gin.Context) {
	resource, err := GetDiagnosticResource(DiagnosticResourceCode(c.Param("code")))
	if err != nil {
		c.JSON(getDiagnosticsStatusCode(err), Response{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, Response{Data: resource})
}

// @Tags diagnostics
// @Accept json
// @Produce json
// @Param code path string true "诊断资源编码"
// @Param request body RunDiagnosticResourceRequest true "单项诊断资源请求"
// @Success 201 {object} Response
// @Failure 400 {object} Response
// @Failure 403 {object} Response
// @Router /api/v1/diagnostics/resources/{code}/run [post]
func (h *Handler) RunDiagnosticResource(c *gin.Context) {
	code := DiagnosticResourceCode(strings.TrimSpace(c.Param("code")))
	var req RunDiagnosticResourceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	requestHash, err := executionapp.HashRequest(struct {
		Code    DiagnosticResourceCode       `json:"code"`
		Request RunDiagnosticResourceRequest `json:"request"`
	}{Code: code, Request: req})
	if err != nil {
		h.writeDiagnosticsError(c, err)
		return
	}
	actor := currentDiagnosticActor(c)
	metadata := executionapp.MetadataFromGin(c)
	task, err := h.service.CreateDiagnosticResourceTask(
		c.Request.Context(),
		code,
		&req,
		uint(actor.UserID),
		auth.GetUsernameFromContext(c),
		DiagnosticExecutionRequest{
			RequestID:      metadata.RequestID,
			IdempotencyKey: metadata.IdempotencyKey,
			RequestHash:    requestHash,
			Confirmed:      metadata.Confirmed,
			ConfirmationID: metadata.ConfirmationID,
			IsAdmin:        actor.IsAdmin,
			ClientType:     metadata.ClientType,
		},
	)
	if err != nil {
		if recordErr := audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
			"diagnostics.resource.run", "diagnostic_resource", audit.UintID(req.ClusterID), string(code), audit.AuditDetails{
				"cluster_id":    req.ClusterID,
				"resource_code": string(code),
				"environment":   h.service.resolveClusterEnvironment(c.Request.Context(), req.ClusterID),
				"result_status": "failed",
				"risk_level":    string(diagnosticResourceRiskLevel(code)),
				"client_type":   auditClientTypeForDiagnostics(c),
				"trigger":       "manual",
				"error":         truncateDiagnosticAuditText(audit.RedactText(err.Error()), 300),
			}); recordErr != nil {
			logger.WarnF(c.Request.Context(), "[Diagnostics] 记录诊断资源运行审计失败: %v", recordErr)
		}
		h.writeDiagnosticsError(c, err)
		return
	}
	if recordErr := audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
		"diagnostics.resource.run", "diagnostic_resource", audit.UintID(task.ID), string(code), audit.AuditDetails{
			"task_id":       task.ID,
			"execution_id":  task.ExecutionID,
			"cluster_id":    task.ClusterID,
			"resource_code": string(code),
			"environment":   h.service.resolveClusterEnvironment(c.Request.Context(), task.ClusterID),
			"result_status": "succeeded",
			"risk_level":    string(diagnosticTaskOptionsRiskLevel(task.Options)),
			"client_type":   auditClientTypeForDiagnostics(c),
			"trigger":       "manual",
		}); recordErr != nil {
		logger.WarnF(c.Request.Context(), "[Diagnostics] 记录诊断资源运行审计失败: %v", recordErr)
	}
	c.JSON(http.StatusCreated, Response{Data: localizeDiagnosticTask(task, diagnosticsLanguageFromRequest(c))})
}

// @Tags diagnostics
// @Produce json
// @Param id path int true "集群 ID"
// @Success 200 {object} Response
// @Failure 404 {object} Response
// @Router /api/v1/diagnostics/triage/{id} [get]
func (h *Handler) GetClusterTriage(c *gin.Context) {
	clusterID, err := parseUintQueryValue(c.Param("id"), "id")
	if err != nil {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: err.Error()})
		return
	}
	data, err := h.service.GetClusterTriageSnapshotForActor(c.Request.Context(), currentDiagnosticActor(c), clusterID)
	resultStatus := "succeeded"
	nodeCount := 0
	firingAlerts := 0
	degraded := false
	if data != nil {
		nodeCount = len(data.Nodes)
		firingAlerts = data.Alerts.Firing
		degraded = data.Degraded
	}
	if err != nil {
		resultStatus = "failed"
	}
	if recordErr := audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
		"diagnostics.triage.read", "cluster_triage", audit.UintID(clusterID), "", audit.AuditDetails{
			"risk_level":    "R0",
			"result_status": resultStatus,
			"client_type":   auditClientTypeForDiagnostics(c),
			"environment":   h.service.resolveClusterEnvironment(c.Request.Context(), clusterID),
			"node_count":    nodeCount,
			"firing_alerts": firingAlerts,
			"degraded":      degraded,
		}); recordErr != nil {
		logger.WarnF(c.Request.Context(), "[Diagnostics] 记录 Triage 审计失败: %v", recordErr)
	}
	if err != nil {
		c.JSON(getDiagnosticsStatusCode(err), Response{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, Response{Data: data})
}

func auditClientTypeForDiagnostics(c *gin.Context) string {
	if strings.EqualFold(strings.TrimSpace(c.GetHeader("X-STX-Client")), "cli") {
		return "cli"
	}
	if strings.TrimSpace(c.GetHeader("User-Agent")) == "" {
		return "api"
	}
	return "web"
}

func (h *Handler) ListSeatunnelErrorGroups(c *gin.Context) {
	filter, err := parseErrorGroupFilter(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: err.Error()})
		return
	}

	data, err := h.service.ListSeatunnelErrorGroups(c.Request.Context(), filter)
	if err != nil {
		c.JSON(http.StatusInternalServerError, Response{ErrorMsg: "Failed to list diagnostics error groups: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, Response{Data: data})
}

func (h *Handler) ListSeatunnelErrorEvents(c *gin.Context) {
	filter, err := parseErrorEventFilter(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: err.Error()})
		return
	}

	data, err := h.service.ListSeatunnelErrorEvents(c.Request.Context(), filter)
	if err != nil {
		c.JSON(http.StatusInternalServerError, Response{ErrorMsg: "Failed to list diagnostics error events: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, Response{Data: data})
}

func (h *Handler) GetSeatunnelErrorGroupDetail(c *gin.Context) {
	groupID, err := parseUintQueryValue(c.Param("id"), "id")
	if err != nil {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: err.Error()})
		return
	}

	eventLimit, err := parseOptionalInt(c.Query("event_limit"), 20)
	if err != nil {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: err.Error()})
		return
	}
	filter, err := parseErrorEventFilter(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: err.Error()})
		return
	}
	filter.ErrorGroupID = groupID

	data, err := h.service.GetSeatunnelErrorGroupDetail(c.Request.Context(), filter, eventLimit)
	if err != nil {
		if errors.Is(err, ErrSeatunnelErrorGroupNotFound) {
			c.JSON(http.StatusNotFound, Response{ErrorMsg: err.Error()})
			return
		}
		c.JSON(http.StatusInternalServerError, Response{ErrorMsg: "Failed to get diagnostics error group detail: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, Response{Data: data})
}

func (h *Handler) StartInspection(c *gin.Context) {
	lang := diagnosticsLanguageFromRequest(c)
	var req StartClusterInspectionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	executionItem, existing, err := h.beginDiagnosticsSynchronousWrite(c, "diagnostics.inspection.run", diagnosticsInspectionExecutionModule, "", executionapp.RiskLevelR1, diagnosticsInspectionRunImpact, req)
	if err != nil {
		h.writeDiagnosticsError(c, err)
		return
	}
	if existing {
		h.writeExistingDiagnosticsSynchronousWrite(c, executionItem)
		return
	}

	data, err := h.service.StartInspection(
		c.Request.Context(),
		&req,
		uint(auth.GetUserIDFromContext(c)),
		auth.GetUsernameFromContext(c),
	)
	resultRef := ""
	if data != nil && data.Report != nil {
		resultRef = strconv.FormatUint(uint64(data.Report.ID), 10)
	}
	h.finishDiagnosticsSynchronousWrite(c, executionItem, resultRef, err)
	inspectionEnv := h.service.resolveClusterEnvironment(c.Request.Context(), req.ClusterID)
	inspectionAuditStatus := "succeeded"
	if err != nil {
		inspectionAuditStatus = "failed"
	}
	inspectionDetails := audit.AuditDetails{
		"cluster_id":     req.ClusterID,
		"environment":    inspectionEnv,
		"trigger_source": string(req.TriggerSource),
		"result_status":  inspectionAuditStatus,
		"risk_level":     "R1",
		"client_type":    auditClientTypeForDiagnostics(c),
		"trigger":        "manual",
	}
	if resultRef != "" {
		inspectionDetails["report_id"] = resultRef
	}
	if err != nil {
		inspectionDetails["error"] = truncateDiagnosticAuditText(audit.RedactText(err.Error()), 300)
	}
	if recordErr := audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
		"diagnostics.inspection.run", "inspection_report", resultRef, "", inspectionDetails); recordErr != nil {
		logger.WarnF(c.Request.Context(), "[Diagnostics] 记录巡检运行审计失败: %v", recordErr)
	}
	if err != nil {
		c.JSON(getDiagnosticsStatusCode(err), Response{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusCreated, Response{Data: localizeInspectionReportDetailData(data, lang)})
}

func (h *Handler) ListInspectionReports(c *gin.Context) {
	lang := diagnosticsLanguageFromRequest(c)
	filter, err := parseInspectionReportFilter(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: err.Error()})
		return
	}

	data, err := h.service.ListInspectionReports(c.Request.Context(), filter)
	if err != nil {
		c.JSON(getDiagnosticsStatusCode(err), Response{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, Response{Data: localizeInspectionReportsData(data, lang)})
}

func (h *Handler) GetInspectionReportDetail(c *gin.Context) {
	lang := diagnosticsLanguageFromRequest(c)
	reportID, err := parseUintQueryValue(c.Param("id"), "id")
	if err != nil {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: err.Error()})
		return
	}

	data, err := h.service.GetInspectionReportDetail(c.Request.Context(), reportID)
	if err != nil {
		c.JSON(getDiagnosticsStatusCode(err), Response{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, Response{Data: localizeInspectionReportDetailData(data, lang)})
}

func (h *Handler) GetInspectionCleanupSettings(c *gin.Context) {
	data, err := h.service.GetInspectionCleanupSettings(c.Request.Context())
	if err != nil {
		c.JSON(getDiagnosticsStatusCode(err), Response{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, Response{Data: data})
}

func (h *Handler) PutInspectionCleanupSettings(c *gin.Context) {
	var req UpdateInspectionCleanupSettingsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	executionItem, existing, err := h.beginDiagnosticsSynchronousWrite(c, "diagnostics.inspection-cleanup.update", diagnosticsInspectionCleanupExecutionModule, "", executionapp.RiskLevelR1, diagnosticsInspectionCleanupUpdateImpact, req)
	if err != nil {
		h.writeDiagnosticsError(c, err)
		return
	}
	if existing {
		h.writeExistingDiagnosticsSynchronousWrite(c, executionItem)
		return
	}

	data, err := h.service.SaveInspectionCleanupSettings(c.Request.Context(), &req)
	h.finishDiagnosticsSynchronousWrite(c, executionItem, audit.UintID(inspectionCleanupSettingsRowID), err)
	if err != nil {
		c.JSON(getDiagnosticsStatusCode(err), Response{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, Response{Data: data})
}

func (h *Handler) BatchDeleteInspectionReports(c *gin.Context) {
	var req BatchDeleteInspectionReportsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	executionItem, existing, err := h.beginDiagnosticsSynchronousWrite(c, "diagnostics.inspection.batch-delete", diagnosticsInspectionCleanupExecutionModule, "", executionapp.RiskLevelR1, diagnosticsInspectionBatchDeleteImpact, req)
	if err != nil {
		h.writeDiagnosticsError(c, err)
		return
	}
	if existing {
		h.writeExistingDiagnosticsSynchronousWrite(c, executionItem)
		return
	}

	results, err := h.service.DeleteInspectionReports(c.Request.Context(), req.IDs)
	h.finishDiagnosticsSynchronousWrite(c, executionItem, "", err)
	if err != nil {
		c.JSON(getDiagnosticsStatusCode(err), Response{ErrorMsg: err.Error()})
		return
	}

	data := &BatchDeleteInspectionReportsData{Results: results}
	for _, item := range results {
		if item == nil {
			continue
		}
		if item.Result == InspectionDeleteResultDeleted {
			data.Deleted++
		} else {
			data.Skipped++
		}
	}
	if recordErr := audit.RecordFromGin(
		c,
		h.auditRepo,
		auth.GetUserIDFromContext(c),
		auth.GetUsernameFromContext(c),
		"diagnostics.inspection.batch-delete",
		"inspection_report",
		"",
		"inspection record cleanup",
		audit.AuditDetails{
			"ids":           req.IDs,
			"deleted":       data.Deleted,
			"skipped":       data.Skipped,
			"result_status": "succeeded",
			"trigger":       "manual",
		},
	); recordErr != nil {
		logger.WarnF(c.Request.Context(), "[Diagnostics] 记录巡检删除审计失败: %v", recordErr)
	}
	c.JSON(http.StatusOK, Response{Data: data})
}

func (h *Handler) BatchDeleteErrorGroups(c *gin.Context) {
	var req BatchDeleteErrorGroupsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	executionItem, existing, err := h.beginDiagnosticsSynchronousWrite(c, "diagnostics.error-group.batch-delete", diagnosticsErrorGroupExecutionModule, "", executionapp.RiskLevelR1, diagnosticsErrorGroupBatchDeleteImpact, req)
	if err != nil {
		h.writeDiagnosticsError(c, err)
		return
	}
	if existing {
		if executionItem == nil || executionItem.Status != executionapp.StatusSucceeded {
			h.writeDiagnosticsError(c, executionapp.ErrConcurrentUpdate)
			return
		}
		c.JSON(http.StatusOK, Response{Data: &BatchDeleteErrorGroupsData{Results: []*ErrorGroupDeleteResult{}}})
		return
	}
	data, err := h.service.DeleteErrorGroups(c.Request.Context(), req.IDs)
	h.finishDiagnosticsSynchronousWrite(c, executionItem, "", err)
	if err != nil {
		c.JSON(getDiagnosticsStatusCode(err), Response{ErrorMsg: err.Error()})
		return
	}
	if data.Deleted > 0 {
		if recordErr := audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
			"diagnostics.error-group.batch-delete", "error_group", "", "", audit.AuditDetails{
				"ids":           req.IDs,
				"deleted":       data.Deleted,
				"skipped":       data.Skipped,
				"result_status": "succeeded",
				"trigger":       "manual",
			}); recordErr != nil {
			logger.WarnF(c.Request.Context(), "[Diagnostics] 记录错误分组删除审计失败: %v", recordErr)
		}
	}
	c.JSON(http.StatusOK, Response{Data: data})
}

func (h *Handler) CreateDiagnosticTask(c *gin.Context) {
	lang := diagnosticsLanguageFromRequest(c)
	var req CreateDiagnosticTaskRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}

	actor := currentDiagnosticActor(c)
	metadata := executionapp.MetadataFromGin(c)
	requestHash, err := executionapp.HashRequest(struct {
		ClusterID       uint                     `json:"cluster_id"`
		TriggerSource   DiagnosticTaskSourceType `json:"trigger_source"`
		SourceRef       DiagnosticTaskSourceRef  `json:"source_ref"`
		NodeScope       DiagnosticTaskNodeScope  `json:"node_scope"`
		SelectedNodeIDs []uint                   `json:"selected_node_ids"`
		Options         DiagnosticTaskOptions    `json:"options"`
		LookbackMinutes int                      `json:"lookback_minutes"`
		AutoStart       bool                     `json:"auto_start"`
	}{
		ClusterID:       req.ClusterID,
		TriggerSource:   req.TriggerSource,
		SourceRef:       req.SourceRef,
		NodeScope:       req.NodeScope,
		SelectedNodeIDs: req.SelectedNodeIDs,
		Options:         req.Options,
		LookbackMinutes: req.LookbackMinutes,
		AutoStart:       req.AutoStart,
	})
	if err != nil {
		h.writeDiagnosticsError(c, err)
		return
	}

	data, err := h.service.CreateDiagnosticTaskWithExecution(
		c.Request.Context(),
		&req,
		uint(actor.UserID),
		auth.GetUsernameFromContext(c),
		DiagnosticExecutionRequest{
			RequestID:      metadata.RequestID,
			IdempotencyKey: metadata.IdempotencyKey,
			RequestHash:    requestHash,
			Confirmed:      metadata.Confirmed,
			ConfirmationID: metadata.ConfirmationID,
			IsAdmin:        actor.IsAdmin,
			ClientType:     metadata.ClientType,
		},
	)
	if err != nil {
		if recordErr := audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
			"diagnostics.task.create", "diagnostic_task", audit.UintID(req.ClusterID), "", audit.AuditDetails{
				"cluster_id":     req.ClusterID,
				"environment":    h.service.resolveClusterEnvironment(c.Request.Context(), req.ClusterID),
				"trigger_source": string(req.TriggerSource),
				"result_status":  "failed",
				"risk_level":     string(diagnosticTaskRiskLevel(&req)),
				"client_type":    auditClientTypeForDiagnostics(c),
				"trigger":        "manual",
				"error":          truncateDiagnosticAuditText(audit.RedactText(err.Error()), 300),
			}); recordErr != nil {
			logger.WarnF(c.Request.Context(), "[Diagnostics] 记录诊断任务创建审计失败: %v", recordErr)
		}
		h.writeDiagnosticsError(c, err)
		return
	}
	if recordErr := audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
		"diagnostics.task.create", "diagnostic_task", audit.UintID(data.ID), "", audit.AuditDetails{
			"task_id":        data.ID,
			"execution_id":   data.ExecutionID,
			"cluster_id":     data.ClusterID,
			"environment":    h.service.resolveClusterEnvironment(c.Request.Context(), data.ClusterID),
			"trigger_source": string(data.TriggerSource),
			"result_status":  "succeeded",
			"risk_level":     string(diagnosticTaskOptionsRiskLevel(data.Options)),
			"client_type":    auditClientTypeForDiagnostics(c),
			"trigger":        "manual",
		}); recordErr != nil {
		logger.WarnF(c.Request.Context(), "[Diagnostics] 记录诊断任务创建审计失败: %v", recordErr)
	}
	c.JSON(http.StatusCreated, Response{Data: localizeDiagnosticTask(data, lang)})
}

func (h *Handler) ListDiagnosticTasks(c *gin.Context) {
	lang := diagnosticsLanguageFromRequest(c)
	filter, err := parseDiagnosticTaskFilter(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: err.Error()})
		return
	}

	items, total, err := h.service.ListDiagnosticTasksForActor(c.Request.Context(), currentDiagnosticActor(c), filter)
	if err != nil {
		c.JSON(getDiagnosticsStatusCode(err), Response{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, Response{Data: localizeDiagnosticTaskListData(&DiagnosticTaskListData{
		Items:    items,
		Total:    total,
		Page:     filter.Page,
		PageSize: filter.PageSize,
	}, lang)})
}

func (h *Handler) GetDiagnosticTask(c *gin.Context) {
	lang := diagnosticsLanguageFromRequest(c)
	taskID, err := parseUintQueryValue(c.Param("id"), "id")
	if err != nil {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: err.Error()})
		return
	}

	data, err := h.service.GetDiagnosticTaskForActor(c.Request.Context(), currentDiagnosticActor(c), taskID)
	if err != nil {
		c.JSON(getDiagnosticsStatusCode(err), Response{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, Response{Data: localizeDiagnosticTask(data, lang)})
}

func (h *Handler) ListDiagnosticTaskSteps(c *gin.Context) {
	lang := diagnosticsLanguageFromRequest(c)
	taskID, err := parseUintQueryValue(c.Param("id"), "id")
	if err != nil {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: err.Error()})
		return
	}

	data, err := h.service.ListDiagnosticTaskStepsForActor(c.Request.Context(), currentDiagnosticActor(c), taskID)
	if err != nil {
		c.JSON(getDiagnosticsStatusCode(err), Response{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, Response{Data: localizeDiagnosticTaskSteps(data, lang)})
}

// @Tags diagnostics
// @Produce json
// @Param id path int true "诊断任务 ID"
// @Success 200 {object} Response
// @Failure 404 {object} Response
// @Router /api/v1/diagnostics/tasks/{id}/artifacts [get]
func (h *Handler) ListDiagnosticTaskArtifacts(c *gin.Context) {
	taskID, err := parseUintQueryValue(c.Param("id"), "id")
	if err != nil {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: err.Error()})
		return
	}
	items, err := h.service.ListDiagnosticTaskArtifacts(c.Request.Context(), currentDiagnosticActor(c), taskID)
	if err != nil {
		c.JSON(getDiagnosticsStatusCode(err), Response{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, Response{Data: map[string]any{"items": items, "total": len(items)}})
}

func (h *Handler) ListDiagnosticTaskLogs(c *gin.Context) {
	lang := diagnosticsLanguageFromRequest(c)
	taskID, err := parseUintQueryValue(c.Param("id"), "id")
	if err != nil {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: err.Error()})
		return
	}

	filter, err := parseDiagnosticTaskLogFilter(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: err.Error()})
		return
	}
	filter.TaskID = taskID

	items, total, err := h.service.ListDiagnosticStepLogsForActor(c.Request.Context(), currentDiagnosticActor(c), filter)
	if err != nil {
		c.JSON(getDiagnosticsStatusCode(err), Response{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, Response{Data: localizeDiagnosticTaskLogListData(&DiagnosticTaskLogListData{
		Items:    items,
		Total:    total,
		Page:     filter.Page,
		PageSize: filter.PageSize,
	}, lang)})
}

func (h *Handler) StartDiagnosticTask(c *gin.Context) {
	lang := diagnosticsLanguageFromRequest(c)
	taskID, err := parseUintQueryValue(c.Param("id"), "id")
	if err != nil {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: err.Error()})
		return
	}
	actor := currentDiagnosticActor(c)
	executionItem, existing, err := h.beginDiagnosticsSynchronousWrite(c, "diagnostics.task.start", diagnosticsTaskStartExecutionModule, strconv.FormatUint(uint64(taskID), 10), executionapp.RiskLevelR1, diagnosticsTaskStartImpact, struct {
		TaskID uint `json:"task_id"`
	}{TaskID: taskID})
	if err != nil {
		h.writeDiagnosticsError(c, err)
		return
	}
	if existing {
		h.writeExistingDiagnosticsSynchronousWrite(c, executionItem)
		return
	}
	if err := h.service.StartDiagnosticTaskForActor(c.Request.Context(), actor, taskID); err != nil {
		h.finishDiagnosticsSynchronousWrite(c, executionItem, strconv.FormatUint(uint64(taskID), 10), err)
		c.JSON(getDiagnosticsStatusCode(err), Response{ErrorMsg: err.Error()})
		return
	}
	data, err := h.service.GetDiagnosticTaskForActor(c.Request.Context(), actor, taskID)
	h.finishDiagnosticsSynchronousWrite(c, executionItem, strconv.FormatUint(uint64(taskID), 10), err)
	if err != nil {
		c.JSON(getDiagnosticsStatusCode(err), Response{ErrorMsg: err.Error()})
		return
	}
	if recordErr := audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
		"diagnostics.task.start", "diagnostic_task", audit.UintID(data.ID), "", audit.AuditDetails{
			"task_id":       data.ID,
			"execution_id":  data.ExecutionID,
			"cluster_id":    data.ClusterID,
			"environment":   h.service.resolveClusterEnvironment(c.Request.Context(), data.ClusterID),
			"result_status": "succeeded",
			"risk_level":    string(diagnosticTaskOptionsRiskLevel(data.Options)),
			"client_type":   auditClientTypeForDiagnostics(c),
			"trigger":       "manual",
		}); recordErr != nil {
		logger.WarnF(c.Request.Context(), "[Diagnostics] 记录诊断任务启动审计失败: %v", recordErr)
	}
	c.JSON(http.StatusOK, Response{Data: localizeDiagnosticTask(data, lang)})
}

func (h *Handler) StreamDiagnosticTaskEvents(c *gin.Context) {
	lang := diagnosticsLanguageFromRequest(c)
	taskID, err := parseUintQueryValue(c.Param("id"), "id")
	if err != nil {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: err.Error()})
		return
	}

	flusher, ok := c.Writer.(http.Flusher)
	if !ok {
		c.JSON(http.StatusInternalServerError, Response{ErrorMsg: "streaming is not supported"})
		return
	}

	task, err := h.service.GetDiagnosticTaskForActor(c.Request.Context(), currentDiagnosticActor(c), taskID)
	if err != nil {
		c.JSON(getDiagnosticsStatusCode(err), Response{ErrorMsg: err.Error()})
		return
	}

	events, unsubscribe := h.service.SubscribeDiagnosticTaskEvents(taskID)
	defer unsubscribe()

	c.Writer.Header().Set("Content-Type", "text/event-stream")
	c.Writer.Header().Set("Cache-Control", "no-cache, no-transform")
	c.Writer.Header().Set("Connection", "keep-alive")
	c.Writer.Header().Set("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)

	writeEvent := func(event DiagnosticTaskEvent) bool {
		event = localizeDiagnosticTaskEvent(event, lang)
		payload, marshalErr := json.Marshal(event)
		if marshalErr != nil {
			_, _ = fmt.Fprintf(c.Writer, "event: error\ndata: %q\n\n", marshalErr.Error())
			flusher.Flush()
			return false
		}
		_, _ = fmt.Fprintf(c.Writer, "event: %s\ndata: %s\n\n", event.EventType, payload)
		flusher.Flush()
		return true
	}

	if !writeEvent(newDiagnosticTaskSnapshotEvent(task)) {
		return
	}

	keepAliveTicker := time.NewTicker(15 * time.Second)
	defer keepAliveTicker.Stop()

	for {
		select {
		case <-c.Request.Context().Done():
			return
		case event, ok := <-events:
			if !ok {
				return
			}
			if !writeEvent(event) {
				return
			}
		case <-keepAliveTicker.C:
			_, _ = fmt.Fprint(c.Writer, ": keep-alive\n\n")
			flusher.Flush()
		}
	}
}

func (h *Handler) PreviewDiagnosticTaskHTML(c *gin.Context) {
	lang := diagnosticsLanguageFromRequest(c)
	task, path, err := h.resolveDiagnosticTaskFile(c, func(task *DiagnosticTask) string {
		return resolveDiagnosticLocalizedHTMLPath(task.IndexPath, lang)
	})
	if err != nil {
		h.recordDiagnosticResourceAccessFailure(c, task, "diagnostics.file.preview", "html", "", err)
		h.writeDiagnosticTaskFileError(c, err)
		return
	}
	content, readErr := os.ReadFile(path)
	if readErr != nil {
		h.recordDiagnosticResourceAccessFailure(c, task, "diagnostics.file.preview", "html", filepath.Base(path), readErr)
		c.JSON(http.StatusInternalServerError, Response{ErrorMsg: "failed to read diagnostic summary"})
		return
	}
	if err := h.recordDiagnosticResourceAccess(c, task, "diagnostics.file.preview", "html", filepath.Base(path)); err != nil {
		h.failDiagnosticResourceAccessAudit(c, task, "diagnostics.file.preview", err)
		return
	}
	redacted := []byte(audit.RedactText(string(content)))
	if c.Query("download") == "1" {
		c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%q", fmt.Sprintf("diagnostic-task-%d-summary.html", task.ID)))
		c.Data(http.StatusOK, "text/html; charset=utf-8", redacted)
		return
	}

	c.Data(http.StatusOK, "text/html; charset=utf-8", redacted)
}

func (h *Handler) PreviewDiagnosticTaskFile(c *gin.Context) {
	relativePath := strings.TrimPrefix(strings.TrimSpace(c.Param("path")), "/")
	if relativePath == "" {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: "diagnostic bundle file path is required"})
		return
	}

	task, path, err := h.resolveDiagnosticTaskFile(c, func(task *DiagnosticTask) string {
		bundleDir := strings.TrimSpace(task.BundleDir)
		if bundleDir == "" {
			bundleDir = diagnosticTaskBundleDir(task.ID)
		}
		return filepath.Join(bundleDir, filepath.Clean(filepath.FromSlash(relativePath)))
	})
	if err != nil {
		h.recordDiagnosticResourceAccessFailure(c, task, "diagnostics.file.read", strings.TrimPrefix(strings.ToLower(filepath.Ext(relativePath)), "."), relativePath, err)
		h.writeDiagnosticTaskFileError(c, err)
		return
	}
	fileType := strings.TrimPrefix(strings.ToLower(filepath.Ext(path)), ".")
	contentType, content, textual, truncated, readErr := readDiagnosticTextFilePreview(path)
	if textual && readErr != nil {
		h.recordDiagnosticResourceAccessFailure(c, task, "diagnostics.file.read", fileType, relativePath, readErr)
		c.JSON(http.StatusInternalServerError, Response{ErrorMsg: "failed to read diagnostic bundle file"})
		return
	}
	if err := h.recordDiagnosticResourceAccess(c, task, "diagnostics.file.read", fileType, relativePath); err != nil {
		h.failDiagnosticResourceAccessAudit(c, task, "diagnostics.file.read", err)
		return
	}
	sendDiagnosticFilePreview(c, path, contentType, content, textual, truncated)
}

const maxDiagnosticTextPreviewBytes = 1 << 20

func readDiagnosticTextFilePreview(path string) (string, []byte, bool, bool, error) {
	extension := strings.ToLower(filepath.Ext(path))
	switch extension {
	case ".html", ".log", ".txt", ".json", ".yaml", ".yml", ".properties":
		file, err := os.Open(path)
		if err != nil {
			return "", nil, true, false, err
		}
		defer file.Close()
		raw, err := io.ReadAll(io.LimitReader(file, maxDiagnosticTextPreviewBytes+1))
		if err != nil {
			return "", nil, true, false, err
		}
		truncated := len(raw) > maxDiagnosticTextPreviewBytes
		if truncated {
			raw = raw[:maxDiagnosticTextPreviewBytes]
		}
		contentType := "text/plain; charset=utf-8"
		if extension == ".html" {
			contentType = "text/html; charset=utf-8"
		}
		return contentType, raw, true, truncated, nil
	default:
		return "", nil, false, false, nil
	}
}

func sendDiagnosticFilePreview(c *gin.Context, path, contentType string, content []byte, textual, truncated bool) {
	if textual {
		if truncated {
			c.Header("X-STX-Preview-Truncated", "true")
		}
		c.Data(http.StatusOK, contentType, []byte(audit.RedactText(string(content))))
		return
	}
	c.File(path)
}

func writeDiagnosticFilePreview(c *gin.Context, path string) {
	contentType, content, textual, truncated, err := readDiagnosticTextFilePreview(path)
	if textual && err != nil {
		c.JSON(http.StatusInternalServerError, Response{ErrorMsg: "failed to read diagnostic bundle file"})
		return
	}
	sendDiagnosticFilePreview(c, path, contentType, content, textual, truncated)
}

func (h *Handler) DownloadDiagnosticTaskBundle(c *gin.Context) {
	task, bundleDir, err := h.resolveDiagnosticTaskFile(c, func(task *DiagnosticTask) string {
		return task.BundleDir
	})
	if err != nil {
		h.writeDiagnosticTaskFileError(c, err)
		return
	}
	if err := h.recordDiagnosticResourceAccess(c, task, "diagnostics.bundle.download", "zip", ""); err != nil {
		h.failDiagnosticResourceAccessAudit(c, task, "diagnostics.bundle.download", err)
		return
	}

	c.Header("Content-Type", "application/zip")
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%q", fmt.Sprintf("diagnostic-task-%d.zip", task.ID)))

	zipWriter := zip.NewWriter(c.Writer)
	defer func() {
		_ = zipWriter.Close()
	}()

	walkErr := filepath.Walk(bundleDir, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if info == nil || info.IsDir() {
			return nil
		}

		relativePath, err := filepath.Rel(bundleDir, path)
		if err != nil {
			return err
		}

		header, err := zip.FileInfoHeader(info)
		if err != nil {
			return err
		}
		header.Name = filepath.ToSlash(relativePath)
		header.Method = zip.Deflate

		writer, err := zipWriter.CreateHeader(header)
		if err != nil {
			return err
		}

		file, err := os.Open(path)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(writer, file)
		closeErr := file.Close()
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	})
	if walkErr != nil {
		c.Error(walkErr)
	}
}

func (h *Handler) failDiagnosticResourceAccessAudit(c *gin.Context, task *DiagnosticTask, action string, err error) {
	var taskID uint
	if task != nil {
		taskID = task.ID
	}
	logger.Error(c.Request.Context(), "failed to record diagnostic resource access",
		zap.Uint("task_id", taskID),
		zap.String("action", action),
		zap.Error(err),
	)
	c.JSON(http.StatusInternalServerError, Response{ErrorMsg: "failed to record diagnostic resource access"})
}

func (h *Handler) recordDiagnosticResourceAccessFailure(c *gin.Context, task *DiagnosticTask, action, fileType, relativePath string, cause error) {
	if task == nil {
		return
	}
	_ = audit.RecordFromGin(
		c,
		h.auditRepo,
		auth.GetUserIDFromContext(c),
		auth.GetUsernameFromContext(c),
		action,
		"diagnostic_resource",
		audit.UintID(task.ID),
		fileType,
		audit.AuditDetails{
			"task_id":       task.ID,
			"execution_id":  task.ExecutionID,
			"environment":   h.service.resolveClusterEnvironment(c.Request.Context(), task.ClusterID),
			"file_type":     fileType,
			"relative_path": audit.RedactText(relativePath),
			"result_status": "failed",
			"risk_level":    string(diagnosticTaskOptionsRiskLevel(task.Options)),
			"client_type":   auditClientTypeForDiagnostics(c),
			"trigger":       "manual",
			"error":         truncateDiagnosticAuditText(audit.RedactText(cause.Error()), 300),
		},
	)
}

func (h *Handler) recordDiagnosticResourceAccess(c *gin.Context, task *DiagnosticTask, action, fileType, relativePath string) error {
	if task == nil {
		return nil
	}
	details := audit.AuditDetails{
		"task_id":       task.ID,
		"execution_id":  task.ExecutionID,
		"environment":   h.service.resolveClusterEnvironment(c.Request.Context(), task.ClusterID),
		"file_type":     fileType,
		"relative_path": audit.RedactText(relativePath),
		"result_status": "succeeded",
		"risk_level":    string(diagnosticTaskOptionsRiskLevel(task.Options)),
		"client_type":   auditClientTypeForDiagnostics(c),
		"trigger":       "manual",
	}
	return audit.RecordFromGin(
		c,
		h.auditRepo,
		auth.GetUserIDFromContext(c),
		auth.GetUsernameFromContext(c),
		action,
		"diagnostic_resource",
		audit.UintID(task.ID),
		fileType,
		details,
	)
}

func (h *Handler) resolveDiagnosticTaskFile(c *gin.Context, selector func(task *DiagnosticTask) string) (*DiagnosticTask, string, error) {
	taskID, err := parseUintQueryValue(c.Param("id"), "id")
	if err != nil {
		return nil, "", err
	}

	task, err := h.service.GetDiagnosticTaskForActor(c.Request.Context(), currentDiagnosticActor(c), taskID)
	if err != nil {
		return nil, "", err
	}

	path := strings.TrimSpace(selector(task))
	if path == "" {
		return task, "", os.ErrNotExist
	}

	bundleDir := strings.TrimSpace(task.BundleDir)
	if bundleDir == "" {
		bundleDir = diagnosticTaskBundleDir(task.ID)
	}

	absBundleDir, err := filepath.Abs(bundleDir)
	if err != nil {
		return task, "", err
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		return task, "", err
	}
	if absPath != absBundleDir && !strings.HasPrefix(absPath, absBundleDir+string(os.PathSeparator)) {
		return task, "", fmt.Errorf("diagnostics: invalid task file path")
	}
	if _, err := os.Stat(absPath); err != nil {
		return task, "", err
	}
	return task, absPath, nil
}

func (h *Handler) writeDiagnosticTaskFileError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, os.ErrNotExist):
		c.JSON(http.StatusNotFound, Response{ErrorMsg: "diagnostic bundle file not found"})
	case errors.Is(err, ErrDiagnosticTaskNotFound):
		c.JSON(http.StatusNotFound, Response{ErrorMsg: err.Error()})
	case strings.Contains(err.Error(), "invalid task file path"):
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: err.Error()})
	default:
		c.JSON(getDiagnosticsStatusCode(err), Response{ErrorMsg: err.Error()})
	}
}

func diagnosticsLanguageFromRequest(c *gin.Context) DiagnosticLanguage {
	if c == nil {
		return DiagnosticLanguageZH
	}
	return normalizeDiagnosticLanguage(string(locale.FromContext(c.Request.Context())))
}

func parseErrorGroupFilter(c *gin.Context) (*SeatunnelErrorGroupFilter, error) {
	clusterID, err := parseOptionalUint(c.Query("cluster_id"))
	if err != nil {
		return nil, err
	}
	nodeID, err := parseOptionalUint(c.Query("node_id"))
	if err != nil {
		return nil, err
	}
	hostID, err := parseOptionalUint(c.Query("host_id"))
	if err != nil {
		return nil, err
	}
	page, err := parseOptionalInt(c.Query("page"), 1)
	if err != nil {
		return nil, err
	}
	pageSize, err := parseOptionalInt(c.Query("page_size"), 20)
	if err != nil {
		return nil, err
	}
	startTime, err := parseOptionalTime(c.Query("start_time"), c.Query("tz"))
	if err != nil {
		return nil, err
	}
	endTime, err := parseOptionalTime(c.Query("end_time"), c.Query("tz"))
	if err != nil {
		return nil, err
	}
	minOccurrences, err := parseOptionalNonNegativeInt(c.Query("min_occurrences"))
	if err != nil {
		return nil, err
	}
	maxOccurrences, err := parseOptionalNonNegativeInt(c.Query("max_occurrences"))
	if err != nil {
		return nil, err
	}
	envFilter, ok := parseDiagnosticsEnvironmentFilter(c.Query("environment"))
	if !ok {
		return nil, errors.New(invalidEnvironmentFilterMessage(c))
	}

	return &SeatunnelErrorGroupFilter{
		ClusterID:      clusterID,
		Environment:    envFilter,
		NodeID:         nodeID,
		HostID:         hostID,
		Role:           strings.TrimSpace(c.Query("role")),
		JobID:          strings.TrimSpace(c.Query("job_id")),
		Keyword:        strings.TrimSpace(c.Query("keyword")),
		ExceptionClass: strings.TrimSpace(c.Query("exception_class")),
		StartTime:      startTime,
		EndTime:        endTime,
		MinOccurrences: minOccurrences,
		MaxOccurrences: maxOccurrences,
		Page:           page,
		PageSize:       pageSize,
	}, nil
}

func parseErrorEventFilter(c *gin.Context) (*SeatunnelErrorEventFilter, error) {
	groupID, err := parseOptionalUint(c.Query("group_id"))
	if err != nil {
		return nil, err
	}
	clusterID, err := parseOptionalUint(c.Query("cluster_id"))
	if err != nil {
		return nil, err
	}
	nodeID, err := parseOptionalUint(c.Query("node_id"))
	if err != nil {
		return nil, err
	}
	hostID, err := parseOptionalUint(c.Query("host_id"))
	if err != nil {
		return nil, err
	}
	page, err := parseOptionalInt(c.Query("page"), 1)
	if err != nil {
		return nil, err
	}
	pageSize, err := parseOptionalInt(c.Query("page_size"), 20)
	if err != nil {
		return nil, err
	}
	startTime, err := parseOptionalTime(c.Query("start_time"), c.Query("tz"))
	if err != nil {
		return nil, err
	}
	endTime, err := parseOptionalTime(c.Query("end_time"), c.Query("tz"))
	if err != nil {
		return nil, err
	}
	envFilter, ok := parseDiagnosticsEnvironmentFilter(c.Query("environment"))
	if !ok {
		return nil, errors.New(invalidEnvironmentFilterMessage(c))
	}

	return &SeatunnelErrorEventFilter{
		ErrorGroupID:   groupID,
		ClusterID:      clusterID,
		Environment:    envFilter,
		NodeID:         nodeID,
		HostID:         hostID,
		Role:           strings.TrimSpace(c.Query("role")),
		JobID:          strings.TrimSpace(c.Query("job_id")),
		Keyword:        strings.TrimSpace(c.Query("keyword")),
		ExceptionClass: strings.TrimSpace(c.Query("exception_class")),
		StartTime:      startTime,
		EndTime:        endTime,
		Page:           page,
		PageSize:       pageSize,
	}, nil
}

func parseInspectionReportFilter(c *gin.Context) (*ClusterInspectionReportFilter, error) {
	clusterID, err := parseOptionalUint(c.Query("cluster_id"))
	if err != nil {
		return nil, err
	}
	autoPolicyID, err := parseOptionalUint(c.Query("auto_policy_id"))
	if err != nil {
		return nil, err
	}
	page, err := parseOptionalInt(c.Query("page"), 1)
	if err != nil {
		return nil, err
	}
	pageSize, err := parseOptionalInt(c.Query("page_size"), 20)
	if err != nil {
		return nil, err
	}
	startTime, err := parseOptionalTime(c.Query("start_time"), c.Query("tz"))
	if err != nil {
		return nil, err
	}
	endTime, err := parseOptionalTime(c.Query("end_time"), c.Query("tz"))
	if err != nil {
		return nil, err
	}
	envFilter, ok := parseDiagnosticsEnvironmentFilter(c.Query("environment"))
	if !ok {
		return nil, errors.New(invalidEnvironmentFilterMessage(c))
	}

	return &ClusterInspectionReportFilter{
		ClusterID:     clusterID,
		Environment:   envFilter,
		Status:        InspectionReportStatus(strings.TrimSpace(c.Query("status"))),
		TriggerSource: InspectionTriggerSource(strings.TrimSpace(c.Query("trigger_source"))),
		AutoPolicyID:  autoPolicyID,
		Severity:      InspectionFindingSeverity(strings.TrimSpace(c.Query("severity"))),
		Keyword:       strings.TrimSpace(c.Query("keyword")),
		StartTime:     startTime,
		EndTime:       endTime,
		Page:          page,
		PageSize:      pageSize,
	}, nil
}

func parseDiagnosticTaskFilter(c *gin.Context) (*DiagnosticTaskListFilter, error) {
	clusterID, err := parseOptionalUint(c.Query("cluster_id"))
	if err != nil {
		return nil, err
	}
	page, err := parseOptionalInt(c.Query("page"), 1)
	if err != nil {
		return nil, err
	}
	pageSize, err := parseOptionalInt(c.Query("page_size"), 20)
	if err != nil {
		return nil, err
	}
	envFilter, ok := parseDiagnosticsEnvironmentFilter(c.Query("environment"))
	if !ok {
		return nil, errors.New(invalidEnvironmentFilterMessage(c))
	}
	return &DiagnosticTaskListFilter{
		ClusterID:     clusterID,
		Environment:   envFilter,
		TriggerSource: DiagnosticTaskSourceType(strings.TrimSpace(c.Query("trigger_source"))),
		Status:        DiagnosticTaskStatus(strings.TrimSpace(c.Query("status"))),
		Page:          page,
		PageSize:      pageSize,
	}, nil
}

func parseDiagnosticTaskLogFilter(c *gin.Context) (*DiagnosticTaskLogFilter, error) {
	page, err := parseOptionalInt(c.Query("page"), 1)
	if err != nil {
		return nil, err
	}
	pageSize, err := parseOptionalInt(c.Query("page_size"), 50)
	if err != nil {
		return nil, err
	}
	nodeExecutionID, err := parseOptionalUintPointer(c.Query("node_execution_id"))
	if err != nil {
		return nil, err
	}
	return &DiagnosticTaskLogFilter{
		StepCode:        DiagnosticStepCode(strings.TrimSpace(c.Query("step_code"))),
		NodeExecutionID: nodeExecutionID,
		Level:           DiagnosticLogLevel(strings.TrimSpace(c.Query("level"))),
		Page:            page,
		PageSize:        pageSize,
	}, nil
}

func parseOptionalUint(raw string) (uint, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return 0, nil
	}
	return parseUintQueryValue(value, value)
}

func parseUintQueryValue(raw string, field string) (uint, error) {
	parsed, err := strconv.ParseUint(strings.TrimSpace(raw), 10, 32)
	if err != nil {
		return 0, errors.New("invalid " + field)
	}
	return uint(parsed), nil
}

func parseOptionalUintPointer(raw string) (*uint, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return nil, nil
	}
	parsed, err := parseUintQueryValue(value, value)
	if err != nil {
		return nil, err
	}
	return &parsed, nil
}

func parseOptionalInt(raw string, defaultValue int) (int, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return defaultValue, nil
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return 0, errors.New("invalid integer query value")
	}
	return parsed, nil
}

func parseOptionalNonNegativeInt(raw string) (*int, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return nil, nil
	}
	parsed, err := strconv.Atoi(value)
	if err != nil || parsed < 0 {
		return nil, errors.New("invalid integer query value")
	}
	return &parsed, nil
}

func parseOptionalTime(raw, tz string) (*time.Time, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return nil, nil
	}
	ts, err := timex.ParseAPITime(value, tz)
	if err != nil {
		return nil, fmt.Errorf("invalid time query value: %w", err)
	}
	return &ts, nil
}

func getDiagnosticsStatusCode(err error) int {
	switch {
	case errors.Is(err, ErrInvalidSeatunnelErrorRequest), errors.Is(err, ErrInvalidInspectionRequest), errors.Is(err, ErrInvalidDiagnosticTaskRequest), errors.Is(err, ErrInvalidAutoPolicyRequest), errors.Is(err, ErrInvalidInspectionCleanupRequest):
		return http.StatusBadRequest
	case errors.Is(err, executionapp.ErrIdempotencyKeyMissing):
		return http.StatusBadRequest
	case errors.Is(err, ErrSeatunnelErrorGroupNotFound), errors.Is(err, ErrInspectionReportNotFound), errors.Is(err, ErrInspectionFindingNotFound), errors.Is(err, ErrDiagnosticTaskNotFound), errors.Is(err, ErrDiagnosticResourceNotFound), errors.Is(err, clusterapp.ErrClusterNotFound), errors.Is(err, ErrAutoPolicyNotFound):
		return http.StatusNotFound
	case errors.Is(err, executionapp.ErrPermissionDenied), errors.Is(err, executionapp.ErrAdminRequired):
		return http.StatusForbidden
	case errors.Is(err, ErrDiagnosticTaskAlreadyFinished), errors.Is(err, executionapp.ErrIdempotencyConflict), errors.Is(err, executionapp.ErrConcurrentUpdate), errors.Is(err, executionapp.ErrInvalidTransition), errors.Is(err, executionapp.ErrConfirmationInvalid):
		return http.StatusConflict
	case errors.Is(err, executionapp.ErrExplicitConfirmNeeded), errors.Is(err, executionapp.ErrConfirmationRequired):
		return http.StatusPreconditionRequired
	default:
		return http.StatusInternalServerError
	}
}

func (h *Handler) writeDiagnosticsError(c *gin.Context, err error) {
	var confirmationErr *executionapp.ConfirmationRequiredError
	if errors.As(err, &confirmationErr) {
		c.JSON(http.StatusPreconditionRequired, Response{
			ErrorMsg: confirmationErr.Error(),
			Data: map[string]any{
				"confirmation_required": true,
				"confirmation_id":       confirmationErr.ConfirmationID,
				"risk_level":            confirmationErr.RiskLevel,
				"impact":                confirmationErr.Impact,
				"expires_at":            confirmationErr.ExpiresAt,
			},
		})
		return
	}
	c.JSON(getDiagnosticsStatusCode(err), Response{ErrorMsg: err.Error()})
}

func currentDiagnosticActor(c *gin.Context) executionapp.Actor {
	user := auth.GetUserFromContext(c)
	if user == nil {
		return executionapp.Actor{}
	}
	return executionapp.Actor{UserID: uint64(user.ID), IsAdmin: user.IsAdmin}
}

func validateAutoPolicyTaskOptionsForActor(actor executionapp.Actor, options *DiagnosticTaskOptions) error {
	if options == nil {
		return nil
	}
	if options.Normalize().IncludeJVMDump && !actor.IsAdmin {
		return executionapp.ErrAdminRequired
	}
	return nil
}

func (h *Handler) ListBuiltinConditionTemplates(c *gin.Context) {
	lang := diagnosticsLanguageFromRequest(c)
	templates := h.service.ListBuiltinConditionTemplates()
	c.JSON(http.StatusOK, Response{Data: localizeBuiltinConditionTemplates(templates, lang)})
}

func (h *Handler) ListAutoPolicies(c *gin.Context) {
	var clusterID *uint
	if raw := strings.TrimSpace(c.Query("cluster_id")); raw != "" {
		parsed, err := parseUintQueryValue(raw, "cluster_id")
		if err != nil {
			c.JSON(http.StatusBadRequest, Response{ErrorMsg: err.Error()})
			return
		}
		clusterID = &parsed
	}
	envFilter, ok := parseDiagnosticsEnvironmentFilter(c.Query("environment"))
	if !ok {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: invalidEnvironmentFilterMessage(c)})
		return
	}
	page, err := parseOptionalInt(c.Query("page"), 1)
	if err != nil {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: err.Error()})
		return
	}
	pageSize, err := parseOptionalInt(c.Query("page_size"), 20)
	if err != nil {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: err.Error()})
		return
	}

	data, err := h.service.ListAutoPoliciesWithEnvironment(c.Request.Context(), clusterID, envFilter, page, pageSize)
	if err != nil {
		c.JSON(getDiagnosticsStatusCode(err), Response{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, Response{Data: data})
}

func diagnosticResourceRiskLevel(code DiagnosticResourceCode) executionapp.RiskLevel {
	if resource, err := GetDiagnosticResource(code); err == nil && resource != nil && resource.Risk != "" {
		return executionapp.RiskLevel(resource.Risk)
	}
	return executionapp.RiskLevelR0
}

func (h *Handler) checkAutoPolicyProdAdmin(c *gin.Context, touchesProd bool) bool {
	if !touchesProd || environment.CanManageProdEnv(isAdminUser(c)) {
		return true
	}
	c.JSON(http.StatusForbidden, Response{
		ErrorMsg: locale.Pick(c.Request.Context(),
			"仅管理员可管理生产环境或全局自动巡检策略",
			"Only administrators can manage production or global auto-inspection policies"),
	})
	return false
}

func (h *Handler) CreateAutoPolicy(c *gin.Context) {
	var req CreateInspectionAutoPolicyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	policyEnv, err := parseAutoPolicyEnvironment(c.Request.Context(), req.Environment)
	if err != nil {
		c.JSON(getDiagnosticsStatusCode(err), Response{ErrorMsg: err.Error()})
		return
	}
	if req.ClusterID > 0 && policyEnv != "" {
		conflictErr := autoPolicyScopeConflictError(c.Request.Context())
		c.JSON(getDiagnosticsStatusCode(conflictErr), Response{ErrorMsg: conflictErr.Error()})
		return
	}
	req.Environment = policyEnv
	if !h.checkAutoPolicyProdAdmin(c, h.service.autoPolicyScopeTouchesProd(c.Request.Context(), req.ClusterID, policyEnv)) {
		return
	}
	if err := validateAutoPolicyTaskOptionsForActor(currentDiagnosticActor(c), req.TaskOptions); err != nil {
		c.JSON(getDiagnosticsStatusCode(err), Response{ErrorMsg: err.Error()})
		return
	}
	executionItem, existing, err := h.beginDiagnosticsSynchronousWrite(c, "diagnostics.auto-policy.create", diagnosticsAutoPolicyExecutionModule, "", executionapp.RiskLevelR1, diagnosticsAutoPolicyCreateImpact, req)
	if err != nil {
		h.writeDiagnosticsError(c, err)
		return
	}
	if existing {
		h.writeExistingDiagnosticsSynchronousWrite(c, executionItem)
		return
	}

	data, err := h.service.CreateAutoPolicy(
		c.Request.Context(),
		uint(auth.GetUserIDFromContext(c)),
		&req,
	)
	resultRef := ""
	if data != nil {
		resultRef = strconv.FormatUint(uint64(data.ID), 10)
	}
	h.finishDiagnosticsSynchronousWrite(c, executionItem, resultRef, err)
	if err != nil {
		c.JSON(getDiagnosticsStatusCode(err), Response{ErrorMsg: err.Error()})
		return
	}
	if recordErr := audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
		"diagnostics.auto-policy.create", "inspection_auto_policy", resultRef, data.Name, audit.AuditDetails{
			"policy_id":     data.ID,
			"cluster_id":    data.ClusterID,
			"environment":   h.service.resolveAutoPolicyAuditEnvironment(c.Request.Context(), data.ClusterID, data.Environment),
			"result_status": "succeeded",
			"risk_level":    "R1",
			"client_type":   auditClientTypeForDiagnostics(c),
			"trigger":       "manual",
		}); recordErr != nil {
		logger.WarnF(c.Request.Context(), "[Diagnostics] 记录自动策略创建审计失败: %v", recordErr)
	}
	c.JSON(http.StatusCreated, Response{Data: data})
}

func (h *Handler) GetAutoPolicy(c *gin.Context) {
	policyID, err := parseUintQueryValue(c.Param("id"), "id")
	if err != nil {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: err.Error()})
		return
	}

	data, err := h.service.GetAutoPolicy(c.Request.Context(), policyID)
	if err != nil {
		c.JSON(getDiagnosticsStatusCode(err), Response{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, Response{Data: data})
}

func (h *Handler) UpdateAutoPolicy(c *gin.Context) {
	policyID, err := parseUintQueryValue(c.Param("id"), "id")
	if err != nil {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: err.Error()})
		return
	}

	var req UpdateInspectionAutoPolicyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	existingPolicy, err := h.service.GetAutoPolicy(c.Request.Context(), policyID)
	if err != nil {
		c.JSON(getDiagnosticsStatusCode(err), Response{ErrorMsg: err.Error()})
		return
	}
	nextEnv := existingPolicy.Environment
	if req.Environment != nil {
		parsedEnv, parseErr := parseAutoPolicyEnvironment(c.Request.Context(), *req.Environment)
		if parseErr != nil {
			c.JSON(getDiagnosticsStatusCode(parseErr), Response{ErrorMsg: parseErr.Error()})
			return
		}
		if existingPolicy.ClusterID > 0 && parsedEnv != "" {
			conflictErr := autoPolicyScopeConflictError(c.Request.Context())
			c.JSON(getDiagnosticsStatusCode(conflictErr), Response{ErrorMsg: conflictErr.Error()})
			return
		}
		nextEnv = parsedEnv
		req.Environment = &nextEnv
	}
	existingTouchesProd := h.service.autoPolicyScopeTouchesProd(c.Request.Context(), existingPolicy.ClusterID, existingPolicy.Environment)
	targetTouchesProd := h.service.autoPolicyScopeTouchesProd(c.Request.Context(), existingPolicy.ClusterID, nextEnv)
	if !h.checkAutoPolicyProdAdmin(c, existingTouchesProd || targetTouchesProd) {
		return
	}
	if err := validateAutoPolicyTaskOptionsForActor(currentDiagnosticActor(c), req.TaskOptions); err != nil {
		c.JSON(getDiagnosticsStatusCode(err), Response{ErrorMsg: err.Error()})
		return
	}
	executionItem, existing, err := h.beginDiagnosticsSynchronousWrite(c, "diagnostics.auto-policy.update", diagnosticsAutoPolicyExecutionModule, strconv.FormatUint(uint64(policyID), 10), executionapp.RiskLevelR1, diagnosticsAutoPolicyUpdateImpact, struct {
		ID      uint                              `json:"id"`
		Request UpdateInspectionAutoPolicyRequest `json:"request"`
	}{ID: policyID, Request: req})
	if err != nil {
		h.writeDiagnosticsError(c, err)
		return
	}
	if existing {
		h.writeExistingDiagnosticsSynchronousWrite(c, executionItem)
		return
	}

	data, err := h.service.UpdateAutoPolicy(c.Request.Context(), policyID, &req)
	resultRef := ""
	if data != nil {
		resultRef = strconv.FormatUint(uint64(data.ID), 10)
	}
	h.finishDiagnosticsSynchronousWrite(c, executionItem, resultRef, err)
	if err != nil {
		c.JSON(getDiagnosticsStatusCode(err), Response{ErrorMsg: err.Error()})
		return
	}
	if recordErr := audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
		"diagnostics.auto-policy.update", "inspection_auto_policy", resultRef, data.Name, audit.AuditDetails{
			"policy_id":     data.ID,
			"cluster_id":    data.ClusterID,
			"environment":   h.service.resolveAutoPolicyAuditEnvironment(c.Request.Context(), data.ClusterID, data.Environment),
			"result_status": "succeeded",
			"risk_level":    "R1",
			"client_type":   auditClientTypeForDiagnostics(c),
			"trigger":       "manual",
		}); recordErr != nil {
		logger.WarnF(c.Request.Context(), "[Diagnostics] 记录自动策略更新审计失败: %v", recordErr)
	}
	c.JSON(http.StatusOK, Response{Data: data})
}

func (h *Handler) DeleteAutoPolicy(c *gin.Context) {
	policyID, err := parseUintQueryValue(c.Param("id"), "id")
	if err != nil {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: err.Error()})
		return
	}
	existingPolicy, err := h.service.GetAutoPolicy(c.Request.Context(), policyID)
	if err != nil {
		c.JSON(getDiagnosticsStatusCode(err), Response{ErrorMsg: err.Error()})
		return
	}
	if !h.checkAutoPolicyProdAdmin(c, h.service.autoPolicyScopeTouchesProd(c.Request.Context(), existingPolicy.ClusterID, existingPolicy.Environment)) {
		return
	}

	if err := h.service.DeleteAutoPolicy(c.Request.Context(), policyID); err != nil {
		c.JSON(getDiagnosticsStatusCode(err), Response{ErrorMsg: err.Error()})
		return
	}
	if recordErr := audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
		"diagnostics.auto-policy.delete", "inspection_auto_policy", audit.UintID(existingPolicy.ID), existingPolicy.Name, audit.AuditDetails{
			"policy_id":     existingPolicy.ID,
			"cluster_id":    existingPolicy.ClusterID,
			"environment":   h.service.resolveAutoPolicyAuditEnvironment(c.Request.Context(), existingPolicy.ClusterID, existingPolicy.Environment),
			"result_status": "succeeded",
			"risk_level":    "R1",
			"client_type":   auditClientTypeForDiagnostics(c),
			"trigger":       "manual",
		}); recordErr != nil {
		logger.WarnF(c.Request.Context(), "[Diagnostics] 记录自动策略删除审计失败: %v", recordErr)
	}
	c.JSON(http.StatusOK, Response{Data: nil})
}
