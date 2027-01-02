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
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/LeonYoah/stx/internal/apps/audit"
	"github.com/LeonYoah/stx/internal/apps/auth"
	clusterapp "github.com/LeonYoah/stx/internal/apps/cluster"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/config"
	"github.com/LeonYoah/stx/internal/pkg/controlplaneurl"
	"github.com/LeonYoah/stx/internal/pkg/httpx"
	"github.com/LeonYoah/stx/internal/pkg/promquery"
	"github.com/LeonYoah/stx/internal/pkg/syncalert"
)

type Handler struct {
	service   *Service
	auditRepo *audit.Repository
}

func NewHandler(service *Service) *Handler { return &Handler{service: service} }

func (h *Handler) SetAuditRepository(repo *audit.Repository) { h.auditRepo = repo }

type TaskResponse struct {
	ErrorCode string `json:"error_code,omitempty"`
	ErrorMsg  string `json:"error_msg"`
	Data      *Task  `json:"data"`
}
type TaskListResponse struct {
	ErrorMsg string        `json:"error_msg"`
	Data     *TaskListData `json:"data"`
}
type TaskTreeResponse struct {
	ErrorMsg string        `json:"error_msg"`
	Data     *TaskTreeData `json:"data"`
}
type TaskVersionResponse struct {
	ErrorCode string       `json:"error_code,omitempty"`
	ErrorMsg  string       `json:"error_msg"`
	Data      *TaskVersion `json:"data"`
}
type TaskPermissionsResponse struct {
	ErrorMsg string           `json:"error_msg"`
	Data     *TaskPermissions `json:"data"`
}
type TaskVersionListResponse struct {
	ErrorMsg string               `json:"error_msg"`
	Data     *TaskVersionListData `json:"data"`
}
type GlobalVariableResponse struct {
	ErrorCode string          `json:"error_code,omitempty"`
	ErrorMsg  string          `json:"error_msg"`
	Data      *GlobalVariable `json:"data"`
}
type GlobalVariableListResponse struct {
	ErrorMsg string                  `json:"error_msg"`
	Data     *GlobalVariableListData `json:"data"`
}
type ValidateResponse struct {
	ErrorMsg string          `json:"error_msg"`
	Data     *ValidateResult `json:"data"`
}
type DAGResponse struct {
	ErrorMsg string     `json:"error_msg"`
	Data     *DAGResult `json:"data"`
}
type JobResponse struct {
	ErrorCode string       `json:"error_code,omitempty"`
	ErrorMsg  string       `json:"error_msg"`
	Data      *JobInstance `json:"data"`
}

type JobRealtimeResponse struct {
	ErrorMsg string             `json:"error_msg"`
	Data     *JobRealtimeResult `json:"data"`
}

type JobPlanDAGResponse struct {
	ErrorMsg string            `json:"error_msg"`
	Data     *JobPlanDAGResult `json:"data"`
}

type JobTimeseriesResponse struct {
	ErrorMsg string               `json:"error_msg"`
	Data     *JobTimeseriesResult `json:"data"`
}

type JobSparklinesResponse struct {
	ErrorMsg string               `json:"error_msg"`
	Data     *JobSparklinesResult `json:"data"`
}
type JobListResponse struct {
	ErrorMsg string       `json:"error_msg"`
	Data     *JobListData `json:"data"`
}
type JobLogsResponse struct {
	ErrorMsg string         `json:"error_msg"`
	Data     *JobLogsResult `json:"data"`
}
type PreviewSnapshotResponse struct {
	ErrorMsg string           `json:"error_msg"`
	Data     *PreviewSnapshot `json:"data"`
}
type CheckpointSnapshotResponse struct {
	ErrorMsg string              `json:"error_msg"`
	Data     *CheckpointSnapshot `json:"data"`
}
type BasicResponse struct {
	ErrorCode string      `json:"error_code,omitempty"`
	ErrorMsg  string      `json:"error_msg"`
	Data      interface{} `json:"data"`
}

func (h *Handler) CreateTask(c *gin.Context) {
	var req CreateTaskRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, TaskResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	actor := currentExecutionActor(c)
	task, err := h.service.CreateTask(c.Request.Context(), &req, getCurrentUserID(c))
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), TaskResponse{ErrorCode: syncErrorCode(err), ErrorMsg: err.Error()})
		return
	}
	task.DecoratePermissions(uint(actor.UserID), actor.IsAdmin)
	c.JSON(http.StatusOK, TaskResponse{Data: sanitizeTaskForResponse(task)})
}

func parseUintSliceQuery(raw string) []uint {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]uint, 0, len(parts))
	for _, part := range parts {
		v, err := strconv.ParseUint(strings.TrimSpace(part), 10, 64)
		if err == nil && v > 0 {
			out = append(out, uint(v))
		}
	}
	return out
}

func (h *Handler) ListTasks(c *gin.Context) {
	page := parsePositiveInt(c.Query("page"), parsePositiveInt(c.Query("current"), 1))
	size := parsePositiveInt(c.Query("page_size"), parsePositiveInt(c.Query("size"), 200))
	filter := &TaskFilter{
		Name:          c.Query("name"),
		Keyword:       c.Query("keyword"),
		Environment:   c.Query("environment"),
		PublishStatus: c.Query("publish_status"),
		ScheduleState: c.Query("schedule_state"),
		IDs:           parseUintSliceQuery(c.Query("ids")),
		Lite:          queryFlag(c, "lite"),
		WithCounts:    queryFlag(c, "with_counts"),
		Page:          page,
		Size:          size,
	}
	if status := c.Query("status"); status != "" {
		filter.Status = TaskStatus(status)
	}
	if nodeType := strings.TrimSpace(c.Query("type")); nodeType != "" {
		filter.NodeType = TaskNodeType(nodeType)
	}
	if mode := strings.TrimSpace(c.Query("mode")); mode != "" {
		filter.Mode = TaskMode(mode)
	}
	if rawFolder := strings.TrimSpace(c.Query("folder_id")); rawFolder != "" {
		if fid, err := strconv.ParseUint(rawFolder, 10, 64); err == nil {
			filter.FolderID = uint(fid)
		}
	}
	if rawCluster := strings.TrimSpace(c.Query("cluster_id")); rawCluster != "" {
		if cid, err := strconv.ParseUint(rawCluster, 10, 64); err == nil {
			filter.ClusterID = uint(cid)
			filter.HasClusterID = true
		}
	}
	tasks, total, publishCounts, err := h.service.ListTasksWithMetadataForActor(c.Request.Context(), currentExecutionActor(c), filter)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), TaskListResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, TaskListResponse{Data: &TaskListData{
		Total:         total,
		Items:         sanitizeTasksForResponse(tasks),
		PublishCounts: publishCounts,
	}})
}

func (h *Handler) BatchTasks(c *gin.Context) {
	var req TaskBatchRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, BasicResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	execReq := syncExecutionRequest(c, map[string]any{
		"action":     req.Action,
		"task_ids":   req.TaskIDs,
		"cluster_id": req.ClusterID,
		"parent_id":  req.ParentID,
	})
	result, err := h.service.BatchTasksForActorWithExecution(c.Request.Context(), currentExecutionActor(c), &req, execReq)
	if !req.DryRun {
		details := audit.AuditDetails{
			"operation_id": "sync.task.batch",
			"action":       string(req.Action),
			"success":      err == nil,
			"task_count":   len(req.TaskIDs),
		}
		if req.ClusterID > 0 {
			details["cluster_id"] = req.ClusterID
		}
		if req.ParentID > 0 {
			details["parent_id"] = req.ParentID
		}
		if result != nil {
			details["succeeded_count"] = result.SucceededCount
			details["skipped_count"] = result.SkippedCount
			details["failed_count"] = result.FailedCount
		}
		_ = audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c), "batch_"+string(req.Action), "sync_task", "", "", details)
	}
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), BasicResponse{ErrorCode: syncErrorCode(err), ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, BasicResponse{Data: result})
}

func (h *Handler) GetTaskTree(c *gin.Context) {
	lite := queryFlag(c, "lite")
	items, err := h.service.GetTaskTreeForActorMode(c.Request.Context(), currentExecutionActor(c), lite)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), TaskTreeResponse{ErrorMsg: err.Error()})
		return
	}
	if lite {
		stripTaskTreeEditorPayload(items)
	}
	c.JSON(http.StatusOK, TaskTreeResponse{Data: &TaskTreeData{Items: sanitizeTaskTreeForResponse(items)}})
}

func stripTaskTreeEditorPayload(nodes []*TaskTreeNode) {
	for _, node := range nodes {
		if node == nil {
			continue
		}
		node.Content = ""
		node.Definition = nil
		stripTaskTreeEditorPayload(node.Children)
	}
}

func (h *Handler) GetTask(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		c.JSON(http.StatusBadRequest, TaskResponse{ErrorMsg: "invalid task id"})
		return
	}
	task, err := h.service.GetTaskForActor(c.Request.Context(), currentExecutionActor(c), id)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), TaskResponse{ErrorCode: syncErrorCode(err), ErrorMsg: err.Error()})
		return
	}
	response := sanitizeTaskForResponse(task)
	response.TimeoutDefaults = currentTaskTimeoutDefaults()
	c.JSON(http.StatusOK, TaskResponse{Data: response})
}

// @Summary 获取同步任务共享权限
// @Tags Sync
// @Produce json
// @Param id path int true "任务 ID"
// @Success 200 {object} TaskPermissionsResponse
// @Failure 400 {object} TaskPermissionsResponse
// @Failure 403 {object} TaskPermissionsResponse
// @Failure 404 {object} TaskPermissionsResponse
// @Router /api/v1/sync/tasks/{id}/permissions [get]
func (h *Handler) GetTaskPermissions(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		c.JSON(http.StatusBadRequest, TaskPermissionsResponse{ErrorMsg: "invalid task id"})
		return
	}
	permissions, err := h.service.GetTaskPermissionsForActor(c.Request.Context(), currentExecutionActor(c), id)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), TaskPermissionsResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, TaskPermissionsResponse{Data: permissions})
}

// @Summary 更新同步任务共享权限
// @Tags Sync
// @Accept json
// @Produce json
// @Param id path int true "任务 ID"
// @Param request body UpdateTaskPermissionsRequest true "共享权限请求"
// @Success 200 {object} TaskPermissionsResponse
// @Failure 400 {object} TaskPermissionsResponse
// @Failure 403 {object} TaskPermissionsResponse
// @Failure 404 {object} TaskPermissionsResponse
// @Router /api/v1/sync/tasks/{id}/permissions [put]
func (h *Handler) UpdateTaskPermissions(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		c.JSON(http.StatusBadRequest, TaskPermissionsResponse{ErrorMsg: "invalid task id"})
		return
	}
	var req UpdateTaskPermissionsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, TaskPermissionsResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	before, after, err := h.service.UpdateTaskPermissionsForActor(c.Request.Context(), currentExecutionActor(c), id, &req)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), TaskPermissionsResponse{ErrorMsg: err.Error()})
		return
	}
	_ = audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
		"update", "sync_task_permissions", strconv.FormatUint(uint64(id), 10), "", audit.AuditDetails{
			"operation_id": "sync.task.permissions.update",
			"before":       before,
			"after":        after,
		})
	c.JSON(http.StatusOK, TaskPermissionsResponse{Data: after})
}

func (h *Handler) ListGlobalVariables(c *gin.Context) {
	page := parsePositiveInt(c.Query("current"), parsePositiveInt(c.Query("page"), 1))
	size := parsePositiveInt(c.Query("size"), parsePositiveInt(c.Query("page_size"), 20))
	var filter []string
	if env, ok := c.GetQuery("env"); ok {
		filter = []string{env}
	}
	items, total, err := h.service.ListGlobalVariablesPaginated(c.Request.Context(), page, size, filter...)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), GlobalVariableListResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, GlobalVariableListResponse{Data: &GlobalVariableListData{Total: total, Items: items}})
}

func (h *Handler) CreateGlobalVariable(c *gin.Context) {
	var req CreateGlobalVariableRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, GlobalVariableResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	item, err := h.service.CreateGlobalVariableForActor(c.Request.Context(), currentExecutionActor(c), &req)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), GlobalVariableResponse{ErrorCode: syncErrorCode(err), ErrorMsg: err.Error()})
		return
	}
	h.auditVariable(c, "create", "sync.variable.create", item.Key, item.ID, []string{item.Env}, item.ValueType, false)
	c.JSON(http.StatusOK, GlobalVariableResponse{Data: item})
}

func (h *Handler) UpdateGlobalVariable(c *gin.Context) {
	actor := currentExecutionActor(c)
	id, ok := parseUintParam(c, "id")
	if !ok {
		c.JSON(http.StatusBadRequest, GlobalVariableResponse{ErrorMsg: "invalid shared variable id"})
		return
	}
	var req struct {
		UpdateGlobalVariableRequest
		Value       *string `json:"value"`
		Description *string `json:"description"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, GlobalVariableResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	update := req.UpdateGlobalVariableRequest
	if req.Value == nil {
		update.keepValue = true
	} else {
		update.Value = *req.Value
	}
	if req.Description == nil {
		update.keepDescription = true
	} else {
		update.Description = *req.Description
	}
	item, affectedEnvs, err := h.service.updateGlobalVariableForActorWithAudit(c.Request.Context(), actor, id, &update)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), GlobalVariableResponse{ErrorCode: syncErrorCode(err), ErrorMsg: err.Error()})
		return
	}
	h.auditVariable(c, "update", "sync.variable.update", item.Key, item.ID, affectedEnvs, item.ValueType, false)
	c.JSON(http.StatusOK, GlobalVariableResponse{Data: item})
}

func (h *Handler) DeleteGlobalVariable(c *gin.Context) {
	actor := currentExecutionActor(c)
	id, ok := parseUintParam(c, "id")
	if !ok {
		c.JSON(http.StatusBadRequest, BasicResponse{ErrorMsg: "invalid shared variable id"})
		return
	}
	deleted, err := h.service.deleteGlobalVariableForActor(c.Request.Context(), actor, id)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), BasicResponse{ErrorCode: syncErrorCode(err), ErrorMsg: err.Error()})
		return
	}
	h.auditVariable(c, "delete", "sync.variable.delete", deleted.Key, deleted.ID, []string{deleted.Env}, deleted.ValueType, false)
	c.JSON(http.StatusOK, BasicResponse{Data: gin.H{"deleted": true}})
}

func (h *Handler) UpdateTask(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		c.JSON(http.StatusBadRequest, TaskResponse{ErrorMsg: "invalid task id"})
		return
	}
	var req UpdateTaskRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, TaskResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	task, changedLocalKeys, err := h.service.updateTaskForActorWithAudit(c.Request.Context(), currentExecutionActor(c), id, &req)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), TaskResponse{ErrorCode: syncErrorCode(err), ErrorMsg: err.Error()})
		return
	}
	details := audit.AuditDetails{
		"operation_id": "sync.task.update",
		"field_scope":  "task_content",
	}
	if len(changedLocalKeys) > 0 {
		details["local_variables_changed"] = true
		details["local_variable_keys"] = changedLocalKeys
	}
	_ = audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
		"update", "sync_task", strconv.FormatUint(uint64(id), 10), task.Name, details)
	c.JSON(http.StatusOK, TaskResponse{Data: sanitizeTaskForResponse(task)})
}

func (h *Handler) DeleteTask(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		c.JSON(http.StatusBadRequest, BasicResponse{ErrorMsg: "invalid task id"})
		return
	}
	if err := h.service.DeleteTaskForActor(c.Request.Context(), currentExecutionActor(c), id); err != nil {
		c.JSON(h.getStatusCodeForError(err), BasicResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, BasicResponse{Data: gin.H{"deleted": true}})
}

func (h *Handler) PublishTask(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		c.JSON(http.StatusBadRequest, TaskVersionResponse{ErrorMsg: "invalid task id"})
		return
	}
	var req PublishTaskRequest
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		c.JSON(http.StatusBadRequest, TaskVersionResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	_, version, err := h.service.PublishTaskForActor(c.Request.Context(), currentExecutionActor(c), id, req.Comment, getCurrentUserID(c))
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), TaskVersionResponse{ErrorCode: syncErrorCode(err), ErrorMsg: err.Error()})
		return
	}
	_ = audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
		"publish", "sync_task", strconv.FormatUint(uint64(id), 10), "", audit.AuditDetails{
			"operation_id": "sync.task.publish",
			"version_id":   version.ID,
			"version":      version.Version,
		})
	c.JSON(http.StatusOK, TaskVersionResponse{Data: sanitizeTaskVersionForResponse(version)})
}

func (h *Handler) ListTaskVersions(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		c.JSON(http.StatusBadRequest, TaskVersionListResponse{ErrorMsg: "invalid task id"})
		return
	}
	page := parsePositiveInt(c.Query("current"), 1)
	size := parsePositiveInt(c.Query("size"), 10)
	versions, total, err := h.service.ListTaskVersionsPaginatedForActor(c.Request.Context(), currentExecutionActor(c), id, page, size)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), TaskVersionListResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, TaskVersionListResponse{Data: &TaskVersionListData{Total: total, Items: sanitizeTaskVersionsForResponse(versions)}})
}

func (h *Handler) RollbackTaskVersion(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		c.JSON(http.StatusBadRequest, TaskResponse{ErrorMsg: "invalid task id"})
		return
	}
	versionID, ok := parseUintParam(c, "versionId")
	if !ok {
		c.JSON(http.StatusBadRequest, TaskResponse{ErrorMsg: "invalid version id"})
		return
	}
	task, err := h.service.RollbackTaskVersionForActor(c.Request.Context(), currentExecutionActor(c), id, versionID)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), TaskResponse{ErrorCode: syncErrorCode(err), ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, TaskResponse{Data: sanitizeTaskForResponse(task)})
}

func (h *Handler) DeleteTaskVersion(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		c.JSON(http.StatusBadRequest, BasicResponse{ErrorMsg: "invalid task id"})
		return
	}
	versionID, ok := parseUintParam(c, "versionId")
	if !ok {
		c.JSON(http.StatusBadRequest, BasicResponse{ErrorMsg: "invalid version id"})
		return
	}
	if err := h.service.DeleteTaskVersionForActor(c.Request.Context(), currentExecutionActor(c), id, versionID); err != nil {
		c.JSON(h.getStatusCodeForError(err), BasicResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, BasicResponse{Data: gin.H{"deleted": true}})
}

func (h *Handler) ValidateTask(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		c.JSON(http.StatusBadRequest, ValidateResponse{ErrorMsg: "invalid task id"})
		return
	}
	var req TaskActionRequest
	if c.Request.ContentLength > 0 {
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, ValidateResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
			return
		}
	}
	result, err := h.service.ValidateTaskForActor(c.Request.Context(), currentExecutionActor(c), id, req.Draft)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), ValidateResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, ValidateResponse{Data: sanitizeValidateResultForResponse(result)})
}

func (h *Handler) TestTaskConnections(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		c.JSON(http.StatusBadRequest, ValidateResponse{ErrorMsg: "invalid task id"})
		return
	}
	var req TaskActionRequest
	if c.Request.ContentLength > 0 {
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, ValidateResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
			return
		}
	}
	result, err := h.service.TestTaskConnectionsForActor(c.Request.Context(), currentExecutionActor(c), id, req.Draft)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), ValidateResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, ValidateResponse{Data: sanitizeValidateResultForResponse(result)})
}

func (h *Handler) GetTaskDAG(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		c.JSON(http.StatusBadRequest, DAGResponse{ErrorMsg: "invalid task id"})
		return
	}
	var req TaskActionRequest
	if c.Request.ContentLength > 0 {
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, DAGResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
			return
		}
	}
	result, err := h.service.BuildTaskDAGForActor(c.Request.Context(), currentExecutionActor(c), id, req.Draft)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), DAGResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, DAGResponse{Data: sanitizeDAGResultForResponse(result)})
}

func (h *Handler) PreviewTask(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		c.JSON(http.StatusBadRequest, JobResponse{ErrorMsg: "invalid task id"})
		return
	}
	var req PreviewTaskRequest
	if c.Request.ContentLength > 0 {
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, JobResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
			return
		}
	}
	req.requestBaseURL = controlplaneurl.ExtractRequestBaseURL(c.Request)
	job, err := h.service.PreviewTaskForActor(c.Request.Context(), currentExecutionActor(c), id, &req, syncExecutionRequest(c, map[string]any{"task_id": id, "request": req}))
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), JobResponse{ErrorCode: syncErrorCode(err), ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, JobResponse{Data: sanitizeJobForResponse(job)})
}

func (h *Handler) SubmitTask(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		c.JSON(http.StatusBadRequest, JobResponse{ErrorMsg: "invalid task id"})
		return
	}
	var req TaskActionRequest
	if c.Request.ContentLength > 0 {
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, JobResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
			return
		}
	}
	opts, err := parseSubmitOptions(req)
	if err != nil {
		c.JSON(http.StatusBadRequest, JobResponse{ErrorMsg: err.Error()})
		return
	}
	execReq := syncExecutionRequest(c, map[string]any{
		"task_id":       id,
		"draft":         req.Draft,
		"variables":     req.Variables,
		"external_ref":  req.ExternalRef,
		"schedule_time": req.ScheduleTime,
	})
	job, err := h.service.SubmitTaskForActorWithOptions(c.Request.Context(), currentExecutionActor(c), id, opts, execReq)
	details := audit.AuditDetails{
		"operation_id": "sync.task.submit",
		"request_id":   execReq.RequestID,
	}
	if len(opts.Variables) > 0 {
		keys := make([]string, 0, len(opts.Variables))
		for key := range opts.Variables {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		details["runtime_parameter_keys"] = keys
	}
	if strings.TrimSpace(req.ExternalRef) != "" {
		details["external_ref"] = strings.TrimSpace(req.ExternalRef)
	}
	if err != nil {
		details["result_status"] = "failed"
		details["error"] = err.Error()
		_ = audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
			"submit", "sync_task", strconv.FormatUint(uint64(id), 10), "", details)
		var rateErr *SubmitRateLimitedError
		if errors.As(err, &rateErr) {
			c.Header("Retry-After", strconv.Itoa(rateErr.RetryAfterSeconds()))
		}
		c.JSON(h.getStatusCodeForError(err), JobResponse{ErrorCode: syncErrorCode(err), ErrorMsg: err.Error()})
		return
	}
	details["result_status"] = "success"
	if job != nil {
		details["execution_id"] = job.ExecutionID
		details["job_id"] = job.ID
		if job.EngineJobID != "" {
			details["engine_job_id"] = job.EngineJobID
		}
		if job.PlatformJobID != "" {
			details["platform_job_id"] = job.PlatformJobID
		}
		if submitOutcomeIsUnknown(job) {
			details["submit_outcome"] = submitOutcomeUnknown
		}
	}
	_ = audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
		"submit", "sync_task", strconv.FormatUint(uint64(id), 10), "", details)
	c.JSON(http.StatusOK, JobResponse{Data: sanitizeJobForResponse(job)})
}

// @Summary 作业实例列表（支持全局筛选、排序与当前值）
// @Tags Sync
// @Produce json
// @Param current query int false "页码（CLI 用 page）" default(1)
// @Param size query int false "每页条数（CLI 用 page_size）" default(50)
// @Param task_id query int false "任务 ID"
// @Param status query string false "原始状态，逗号分隔"
// @Param status_group query string false "状态组，逗号分隔：running|failed|pending|stopping|canceled|finished"
// @Param mode query string false "streaming|batch"
// @Param source query string false "stx|external"
// @Param cluster_id query int false "集群 ID"
// @Param keyword query string false "作业名、任务名或同步表名（模糊）、引擎作业 ID 或平台作业 ID（精确）"
// @Param sink_table query string false "按目标（Sink）表名或表路径模糊筛选"
// @Param source_table query string false "按源（Source）表名或表路径模糊筛选"
// @Param exclude_run_type query string false "排除的运行类型，逗号分隔，如 preview"
// @Param sort query string false "attention|started_at|created_at|finished_at|duration|read_total|write_total|read_rate|write_rate，rate 等同 write_rate"
// @Param order query string false "asc|desc" default(desc)
// @Param with_counts query int false "1 = 返回各状态组计数"
// @Param with_live query int false "1 = 返回任务名与当前读写速率、条数与逻辑表数"
// @Param range query string false "活跃窗口预设：15m|1h|6h|24h|7d（窗口内运行过的作业，运行中恒命中）"
// @Param start query string false "自定义活跃窗口起点（unix 秒/毫秒或 RFC3339），与 end 一起用时优先于 range"
// @Param end query string false "自定义活跃窗口终点（unix 秒/毫秒或 RFC3339）"
// @Success 200 {object} JobListResponse
// @Failure 400 {object} JobListResponse
// @Router /api/v1/sync/jobs [get]
func (h *Handler) ListJobs(c *gin.Context) {
	filter := &JobFilter{
		Page:          parsePositiveInt(firstQuery(c, "current", "page"), 1),
		Size:          parsePositiveInt(firstQuery(c, "size", "page_size"), 50),
		PlatformJobID: strings.TrimSpace(c.Query("platform_job_id")),
		EngineJobID:   strings.TrimSpace(c.Query("engine_job_id")),
	}
	if raw := strings.TrimSpace(c.Query("job_id")); raw != "" {
		parsed, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			c.JSON(http.StatusBadRequest, JobListResponse{ErrorMsg: "invalid job_id"})
			return
		}
		filter.JobID = uint(parsed)
	}
	if taskID := c.Query("task_id"); taskID != "" {
		parsed, err := strconv.ParseUint(taskID, 10, 64)
		if err != nil {
			c.JSON(http.StatusBadRequest, JobListResponse{ErrorMsg: "invalid task_id"})
			return
		}
		filter.TaskID = uint(parsed)
	}
	if runType := c.Query("run_type"); runType != "" {
		filter.RunType = RunType(runType)
	}
	if raw := strings.TrimSpace(c.Query("status_group")); raw != "" {
		statuses, err := ResolveJobStatusGroups(raw)
		if err != nil {
			c.JSON(http.StatusBadRequest, JobListResponse{ErrorMsg: err.Error()})
			return
		}
		filter.Statuses = append(filter.Statuses, statuses...)
	}
	for _, raw := range strings.Split(c.Query("status"), ",") {
		if status := strings.TrimSpace(raw); status != "" {
			filter.Statuses = append(filter.Statuses, JobStatus(strings.ToLower(status)))
		}
	}
	for _, raw := range strings.Split(c.Query("exclude_run_type"), ",") {
		if runType := strings.TrimSpace(raw); runType != "" {
			filter.ExcludeRunTypes = append(filter.ExcludeRunTypes, RunType(strings.ToLower(runType)))
		}
	}
	if env, err := parseJobEnvironmentFilter(c.Query("environment")); err != nil {
		c.JSON(http.StatusBadRequest, JobListResponse{ErrorMsg: err.Error()})
		return
	} else {
		filter.Environment = env
	}
	if clusterID := strings.TrimSpace(c.Query("cluster_id")); clusterID != "" {
		parsed, err := strconv.ParseUint(clusterID, 10, 64)
		if err != nil {
			c.JSON(http.StatusBadRequest, JobListResponse{ErrorMsg: "invalid cluster_id"})
			return
		}
		filter.ClusterID = uint(parsed)
	}
	filter.Mode = strings.TrimSpace(c.Query("mode"))
	filter.Source = JobSource(c.Query("source"))
	filter.Keyword = strings.TrimSpace(c.Query("keyword"))
	filter.SinkTable = strings.TrimSpace(c.Query("sink_table"))
	filter.SourceTable = strings.TrimSpace(c.Query("source_table"))
	filter.Sort = c.Query("sort")
	filter.Order = c.Query("order")
	if window, err := promquery.ParseWindow(c.Query("start"), c.Query("end"), time.Now()); err != nil {
		c.JSON(http.StatusBadRequest, JobListResponse{ErrorMsg: err.Error()})
		return
	} else if window != nil {
		filter.ActiveFrom, filter.ActiveTo = &window.Start, &window.End
	} else if rangeKey := strings.TrimSpace(c.Query("range")); rangeKey != "" {
		if _, start, end, err := promquery.ResolveWindow(rangeKey, nil, time.Now()); err != nil {
			c.JSON(http.StatusBadRequest, JobListResponse{ErrorMsg: err.Error()})
			return
		} else {
			filter.ActiveFrom, filter.ActiveTo = &start, &end
		}
	}
	opts := JobListOptions{WithCounts: queryFlag(c, "with_counts"), WithLive: queryFlag(c, "with_live")}
	data, err := h.service.ListJobsWithOptions(c.Request.Context(), currentExecutionActor(c), filter, opts)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), JobListResponse{ErrorMsg: err.Error()})
		return
	}
	data.Items = sanitizeJobsForResponse(data.Items)
	c.JSON(http.StatusOK, JobListResponse{Data: data})
}

// @Summary 批量获取作业速率迷你曲线
// @Tags Sync
// @Produce json
// @Param ids query string true "逗号分隔的作业 ID，最多 100 个；无权查看的 ID 被忽略"
// @Param range query string false "时间范围：15m|1h|6h|24h|7d|30d|90d|1y" default(1h)
// @Param metric query string false "write|read" default(write)
// @Success 200 {object} JobSparklinesResponse
// @Failure 400 {object} JobSparklinesResponse
// @Router /api/v1/sync/jobs/sparklines [get]
func (h *Handler) GetJobSparklines(c *gin.Context) {
	ids, err := ParseJobIDList(c.Query("ids"))
	if err != nil {
		c.JSON(http.StatusBadRequest, JobSparklinesResponse{ErrorMsg: err.Error()})
		return
	}
	data, err := h.service.GetJobSparklinesForActor(c.Request.Context(), currentExecutionActor(c), ids, c.Query("range"), c.Query("metric"))
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), JobSparklinesResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, JobSparklinesResponse{Data: data})
}

func parseWatchQuery(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return true
	}
	switch strings.ToLower(trimmed) {
	case "0", "false", "no", "n", "off":
		return false
	default:
		return true
	}
}

func (h *Handler) GetJob(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		c.JSON(http.StatusBadRequest, JobResponse{ErrorMsg: "invalid job id"})
		return
	}
	fresh := strings.EqualFold(strings.TrimSpace(c.Query("fresh")), "1") ||
		strings.EqualFold(strings.TrimSpace(c.Query("fresh")), "true")
	watch := parseWatchQuery(c.Query("watch"))
	job, err := h.service.GetJobForActor(c.Request.Context(), currentExecutionActor(c), id, fresh, watch)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), JobResponse{ErrorMsg: err.Error()})
		return
	}
	sanitized := sanitizeJobForResponse(job)
	etag := computeJobETag(sanitized)
	if etag != "" {
		c.Header("ETag", etag)
		if etagMatches(c.GetHeader("If-None-Match"), etag) {
			c.Status(http.StatusNotModified)
			return
		}
	}
	c.JSON(http.StatusOK, JobResponse{Data: sanitized})
}

// @Summary 长轮询等待作业状态变更或进入终态
// @Tags Sync
// @Produce json
// @Param id path int true "作业 ID"
// @Param timeout query string false "本次长轮询等待时长（秒或 Go duration，默认 25s，上限 30s）"
// @Param since_status query string false "客户端上次观察到的作业状态"
// @Param since_updated_at query string false "客户端上次观察到的更新时间（RFC3339 或 Unix 时间戳）"
// @Success 200 {object} JobResponse
// @Failure 400 {object} JobResponse
// @Failure 403 {object} JobResponse
// @Failure 404 {object} JobResponse
// @Router /api/v1/sync/jobs/{id}/wait [get]
func (h *Handler) WaitJob(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		c.JSON(http.StatusBadRequest, JobResponse{ErrorMsg: "invalid job id"})
		return
	}
	opts := JobWaitOptions{
		Timeout:        parseWaitTimeoutQuery(c.Query("timeout")),
		SinceStatus:    strings.TrimSpace(c.Query("since_status")),
		SinceUpdatedAt: strings.TrimSpace(c.Query("since_updated_at")),
	}
	job, err := h.service.WaitJobForActor(c.Request.Context(), currentExecutionActor(c), id, opts)
	if err != nil {
		if errors.Is(err, context.Canceled) && c.Request.Context().Err() != nil {
			c.Status(http.StatusRequestTimeout)
			return
		}
		c.JSON(h.getStatusCodeForError(err), JobResponse{ErrorMsg: err.Error()})
		return
	}
	sanitized := sanitizeJobForResponse(job)
	if etag := computeJobETag(sanitized); etag != "" {
		c.Header("ETag", etag)
	}
	c.JSON(http.StatusOK, JobResponse{Data: sanitized})
}

// @Summary 获取作业实时指标与瓶颈提示
// @Tags Sync
// @Produce json
// @Param id path int true "作业 ID"
// @Param window_ms query int false "时间窗口（毫秒），超出引擎上限时截断"
// @Success 200 {object} JobRealtimeResponse
// @Failure 400 {object} JobRealtimeResponse
// @Failure 403 {object} JobRealtimeResponse
// @Failure 404 {object} JobRealtimeResponse
// @Router /api/v1/sync/jobs/{id}/realtime [get]
func (h *Handler) GetJobRealtime(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		c.JSON(http.StatusBadRequest, JobRealtimeResponse{ErrorMsg: "invalid job id"})
		return
	}
	windowMs := int64(parseNonNegativeInt(c.Query("window_ms"), 0))
	result, err := h.service.GetJobRealtimeForActor(c.Request.Context(), currentExecutionActor(c), id, windowMs)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), JobRealtimeResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, JobRealtimeResponse{Data: result})
}

// @Summary 获取作业指标时序
// @Tags Sync
// @Produce json
// @Param id path int true "作业 ID"
// @Param range query string false "时间范围：15m|1h|6h|24h|7d|30d|90d|1y" default(1h)
// @Param step query int false "步长（秒），0 表示按范围自动"
// @Param metrics query string false "逗号分隔指标：throughput,rows,cdc_delay,checkpoint,busy,backpressure,table"
// @Success 200 {object} JobTimeseriesResponse
// @Failure 400 {object} JobTimeseriesResponse
// @Failure 403 {object} JobTimeseriesResponse
// @Failure 404 {object} JobTimeseriesResponse
// @Router /api/v1/sync/jobs/{id}/timeseries [get]
func (h *Handler) GetJobTimeseries(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		c.JSON(http.StatusBadRequest, JobTimeseriesResponse{ErrorMsg: "invalid job id"})
		return
	}
	rangeKey := strings.TrimSpace(c.Query("range"))
	window, err := ParseJobTimeseriesWindow(c.Query("start"), c.Query("end"), time.Now())
	if err != nil {
		c.JSON(http.StatusBadRequest, JobTimeseriesResponse{ErrorMsg: err.Error()})
		return
	}
	step := parseNonNegativeInt(c.Query("step"), 0)
	metrics := strings.TrimSpace(c.Query("metrics"))
	result, err := h.service.GetJobTimeseriesForActor(c.Request.Context(), currentExecutionActor(c), id, rangeKey, window, metrics, step)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), JobTimeseriesResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, JobTimeseriesResponse{Data: result})
}

// @Summary 获取作业提交配置推导的计划 DAG（表结构与建表计划）
// @Tags Sync
// @Produce json
// @Param id path int true "作业 ID"
// @Success 200 {object} JobPlanDAGResponse
// @Failure 400 {object} JobPlanDAGResponse
// @Failure 403 {object} JobPlanDAGResponse
// @Failure 404 {object} JobPlanDAGResponse
// @Router /api/v1/sync/jobs/{id}/plan-dag [get]
func (h *Handler) GetJobPlanDAG(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		c.JSON(http.StatusBadRequest, JobPlanDAGResponse{ErrorMsg: "invalid job id"})
		return
	}
	result, err := h.service.GetJobPlanDAGForActor(c.Request.Context(), currentExecutionActor(c), id)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), JobPlanDAGResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, JobPlanDAGResponse{Data: result})
}

func (h *Handler) GetJobLogs(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		c.JSON(http.StatusBadRequest, JobLogsResponse{ErrorMsg: "invalid job id"})
		return
	}
	if _, exists := c.GetQuery("lines"); exists {
		c.JSON(http.StatusBadRequest, JobLogsResponse{ErrorMsg: "lines is no longer supported; use offset and limit_bytes"})
		return
	}
	if _, exists := c.GetQuery("all"); exists {
		c.JSON(http.StatusBadRequest, JobLogsResponse{ErrorMsg: "all is no longer supported; use offset and limit_bytes"})
		return
	}
	result, err := h.service.GetJobLogsWithAppOptions(
		c.Request.Context(),
		currentExecutionActor(c),
		id,
		c.Query("offset"),
		parseNonNegativeInt(c.Query("limit_bytes"), 0),
		c.Query("keyword"),
		c.Query("level"),
		c.Query("role"),
		c.Query("pod"),
		parseNonNegativeInt(c.Query("tail_lines"), 0),
	)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), JobLogsResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, JobLogsResponse{Data: sanitizeJobLogsForResponse(result)})
}

func (h *Handler) DownloadJobLogs(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		c.JSON(http.StatusBadRequest, BasicResponse{ErrorMsg: "invalid job id"})
		return
	}
	stream, err := h.service.OpenJobLogsDownloadForActor(
		c.Request.Context(),
		currentExecutionActor(c),
		id,
		c.Query("role"),
		c.Query("pod"),
	)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), BasicResponse{ErrorMsg: err.Error()})
		return
	}
	defer stream.Reader.Close()

	c.Header("Content-Type", "text/plain; charset=utf-8")
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, stream.Filename))
	c.Header("Cache-Control", "no-store")
	if stream.Source != "" {
		c.Header("X-STX-Log-Source", stream.Source)
	}
	c.Status(http.StatusOK)
	_, _ = streamRedactedLogs(c.Writer, stream.Reader, maxJobLogDownloadBytes)
}

// @Summary 获取 Application 作业的 K8s 事件 / List Kubernetes events for an Application job
// @Tags sync
// @Produce json
// @Param id path int true "作业实例 ID / Job instance ID"
// @Success 200 {object} map[string]interface{}
// @Router /api/v1/sync/jobs/{id}/k8s-events [get]
func (h *Handler) GetJobK8sEvents(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error_msg": "invalid job id"})
		return
	}
	result, err := h.service.GetJobK8sEventsForActor(c.Request.Context(), currentExecutionActor(c), id)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), gin.H{"error_msg": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"error_msg": "", "data": result})
}

func (h *Handler) GetPreviewSnapshot(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		c.JSON(http.StatusBadRequest, PreviewSnapshotResponse{ErrorMsg: "invalid job id"})
		return
	}
	result, err := h.service.GetPreviewSnapshotForActor(c.Request.Context(), currentExecutionActor(c), id, c.Query("table_path"))
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), PreviewSnapshotResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, PreviewSnapshotResponse{Data: sanitizePreviewSnapshotForResponse(result)})
}

func (h *Handler) GetJobCheckpointSnapshot(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		c.JSON(http.StatusBadRequest, CheckpointSnapshotResponse{ErrorMsg: "invalid job id"})
		return
	}
	var pipelineID *int
	if raw := strings.TrimSpace(c.Query("pipeline_id")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil {
			c.JSON(http.StatusBadRequest, CheckpointSnapshotResponse{ErrorMsg: "invalid pipeline_id"})
			return
		}
		pipelineID = &parsed
	}
	result, err := h.service.GetJobCheckpointSnapshotForActor(
		c.Request.Context(),
		currentExecutionActor(c),
		id,
		pipelineID,
		parsePositiveInt(c.Query("limit"), 20),
		c.Query("status"),
	)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), CheckpointSnapshotResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, CheckpointSnapshotResponse{Data: result})
}

func (h *Handler) CollectPreview(c *gin.Context) {
	rawBody, _ := c.GetRawData()
	c.Request.Body = io.NopCloser(bytes.NewReader(rawBody))
	var req PreviewCollectRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, BasicResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	if strings.TrimSpace(req.PlatformJobID) == "" {
		req.PlatformJobID = strings.TrimSpace(c.Query("platform_job_id"))
	}
	if strings.TrimSpace(req.EngineJobID) == "" {
		req.EngineJobID = strings.TrimSpace(c.Query("engine_job_id"))
	}
	if req.RowLimit <= 0 {
		req.RowLimit = parseNonNegativeInt(c.Query("row_limit"), 0)
	}
	if !validatePreviewCollectAuthToken(strings.TrimSpace(req.PlatformJobID), strings.TrimSpace(c.GetHeader("X-Preview-Token"))) {
		c.JSON(http.StatusUnauthorized, BasicResponse{ErrorMsg: "unauthorized preview collect request"})
		return
	}
	normalizePreviewCollectRequest(&req, rawBody)
	if err := h.service.CollectPreview(c.Request.Context(), &req); err != nil {
		c.JSON(h.getStatusCodeForError(err), BasicResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, BasicResponse{Data: gin.H{"collected": true}})
}

func validatePreviewCollectAuthToken(platformJobID, token string) bool {
	platformJobID = strings.TrimSpace(platformJobID)
	token = strings.TrimSpace(token)
	secret := strings.TrimSpace(config.Config.App.SessionSecret)
	if platformJobID == "" || token == "" || secret == "" {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte("preview-collect:"))
	_, _ = mac.Write([]byte(platformJobID))
	expected := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(expected), []byte(token))
}

func (h *Handler) RecoverJob(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		c.JSON(http.StatusBadRequest, JobResponse{ErrorMsg: "invalid job id"})
		return
	}
	var req RecoverJobRequest
	if c.Request.ContentLength > 0 {
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, JobResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
			return
		}
	}
	actor := currentExecutionActor(c)
	sourceJob, err := h.service.GetJobForActor(c.Request.Context(), actor, id, false)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), JobResponse{ErrorMsg: err.Error()})
		return
	}
	if sourceJob.Source == JobSourceExternal || sourceJob.TaskID == 0 {
		c.JSON(h.getStatusCodeForError(ErrRecoverSourceRequired), JobResponse{ErrorCode: syncErrorCode(ErrRecoverSourceRequired), ErrorMsg: ErrRecoverSourceRequired.Error()})
		return
	}
	if !sourceJob.CanRecover {
		c.JSON(http.StatusForbidden, JobResponse{ErrorMsg: ErrTaskReadOnly.Error()})
		return
	}
	job, err := h.service.RecoverJobWithExecutionOptions(
		c.Request.Context(),
		id,
		getCurrentUserID(c),
		&RecoverJobOptions{Draft: req.Draft, RestoreMode: req.RestoreMode},
		syncExecutionRequest(c, map[string]any{"source_job_id": id, "draft": req.Draft, "restore_mode": req.RestoreMode}),
	)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), JobResponse{ErrorCode: syncErrorCode(err), ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, JobResponse{Data: sanitizeJobForResponse(job)})
}

func (h *Handler) CancelJob(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		c.JSON(http.StatusBadRequest, JobResponse{ErrorMsg: "invalid job id"})
		return
	}
	var req CancelJobRequest
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		c.JSON(http.StatusBadRequest, JobResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	job, err := h.service.CancelJobForActor(c.Request.Context(), currentExecutionActor(c), id, req.StopWithSavepoint)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), JobResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, JobResponse{Data: sanitizeJobForResponse(job)})
}

func (h *Handler) ForceStopJob(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		c.JSON(http.StatusBadRequest, JobResponse{ErrorMsg: "invalid job id"})
		return
	}
	job, err := h.service.ForceStopJobForActor(c.Request.Context(), currentExecutionActor(c), id)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), JobResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, JobResponse{Data: sanitizeJobForResponse(job)})
}

// @Summary 按外部调度引用停止作业
// @Tags Sync
// @Accept json
// @Produce json
// @Param request body CancelByRefRequest true "外部引用与接管序号"
// @Success 200 {object} JobResponse
// @Failure 400 {object} JobResponse
// @Failure 409 {object} JobResponse
// @Router /api/v1/sync/jobs/cancel-by-ref [post]
func (h *Handler) CancelJobByRef(c *gin.Context) {
	var req CancelByRefRequest
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		c.JSON(http.StatusBadRequest, JobResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	job, err := h.service.cancelJobByRef(c.Request.Context(), currentExecutionActor(c), req)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), JobResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, JobResponse{Data: sanitizeJobForResponse(job)})
}

func (h *Handler) getStatusCodeForError(err error) int {
	switch {
	case errors.Is(err, ErrTaskNotFound), errors.Is(err, ErrAnalysisNotFound), errors.Is(err, ErrTaskVersionNotFound), errors.Is(err, ErrJobInstanceNotFound), errors.Is(err, ErrJobLogsUnavailable), errors.Is(err, ErrGlobalVariableNotFound), errors.Is(err, ErrCuratedTemplateNotFound), errors.Is(err, ErrSchedulerConnectionNotFound), errors.Is(err, ErrSchedulerBindingNotFound), errors.Is(err, ErrEventChannelNotFound), errors.Is(err, clusterapp.ErrClusterNotFound), errors.Is(err, gorm.ErrRecordNotFound):
		return http.StatusNotFound
	case errors.Is(err, ErrEventChannelUnauthorized):
		return http.StatusUnauthorized
	case errors.Is(err, syncalert.ErrInvalidConfig), errors.Is(err, errApplicationLogRoleMismatch):
		return http.StatusBadRequest
	case errors.Is(err, syncalert.ErrConflict):
		return http.StatusConflict
	case errors.Is(err, ErrTaskAlertUnavailable), errors.Is(err, ErrLocalExecutionUnavailable):
		return http.StatusServiceUnavailable
	case errors.Is(err, ErrJobCleanupRunning):
		return http.StatusConflict
	case errors.Is(err, ErrJobCleanupPermissionDenied), errors.Is(err, ErrTaskReadOnly), errors.Is(err, ErrTaskPermissionDenied), errors.Is(err, ErrEventChannelPermissionDenied), errors.Is(err, ErrGlobalVariablePermissionDenied), errors.Is(err, ErrCuratedTemplatePermissionDenied), errors.Is(err, ErrCuratedTemplateBuiltinReadonly):
		return http.StatusForbidden
	case errors.Is(err, ErrVariableMode), errors.Is(err, ErrVariableChanged), errors.Is(err, ErrProductionLocalVariable), errors.Is(err, ErrProductionPublishRequired), errors.Is(err, ErrProductionConfirmRequired):
		return http.StatusConflict
	case errors.Is(err, ErrInvalidTaskBatchRequest), errors.Is(err, ErrTaskBatchStartLimitExceeded), errors.Is(err, ErrTaskNameRequired), errors.Is(err, ErrTaskNameInvalid), errors.Is(err, ErrTaskParentCycle), errors.Is(err, ErrRootFileNotAllowed), errors.Is(err, ErrInvalidTaskMode), errors.Is(err, ErrInvalidTaskStatus), errors.Is(err, ErrInvalidRunType), errors.Is(err, ErrInvalidPreviewMode), errors.Is(err, ErrTaskDefinitionEmpty), errors.Is(err, ErrPreviewHTTPSinkEmpty), errors.Is(err, ErrPreviewUnsupportedForCluster), errors.Is(err, ErrTaskNotPublished), errors.Is(err, ErrInvalidNodeType), errors.Is(err, ErrParentTaskNotFolder), errors.Is(err, ErrFolderContentUnsupported), errors.Is(err, ErrTaskNotFile), errors.Is(err, ErrInvalidContentFormat), errors.Is(err, ErrRecoverSourceRequired), errors.Is(err, ErrLocalClusterRequired), errors.Is(err, ErrLocalSavepointUnsupported), errors.Is(err, ErrPreviewPayloadInvalid), errors.Is(err, ErrGlobalVariableKeyRequired), errors.Is(err, ErrGlobalVariableKeyInvalid), errors.Is(err, ErrGlobalVariableValueInvalid), errors.Is(err, ErrReservedBuiltinVariableKey), errors.Is(err, ErrExecutionTargetClusterMismatch), errors.Is(err, ErrMaskedSecretCannotBeRestored), errors.Is(err, ErrInvalidTaskCollaborator), errors.Is(err, ErrInvalidTaskAccessLevel), errors.Is(err, ErrCuratedTemplateNameRequired), errors.Is(err, ErrCuratedTemplateContentRequired), errors.Is(err, ErrCuratedTemplateSectionInvalid), errors.Is(err, ErrCuratedTemplateSource), errors.Is(err, ErrUnreplacedVariable), errors.Is(err, ErrUndefinedTemplateVariable), errors.Is(err, ErrInvalidScheduleTime), errors.Is(err, ErrSchedulerConnectionInvalid), errors.Is(err, ErrDolphinPushInvalid), errors.Is(err, ErrDolphinCycle), errors.Is(err, ErrScheduleLockedByDolphin), errors.Is(err, ErrDolphinNodeMissing), errors.Is(err, ErrDolphinUnsupportedVersion), errors.Is(err, ErrEventChannelUnsupportedInfra), errors.Is(err, ErrEventChannelVersionUnsupported), errors.Is(err, ErrEventChannelExternalURLMissing), errors.Is(err, ErrEventChannelSecretMissing), errors.Is(err, ErrEventChannelCallbackLoopback), errors.Is(err, ErrEventChannelCallbackNotApplicable), errors.Is(err, ErrInvalidTaskTimeout), errors.Is(err, ErrInvalidJobListQuery), errors.Is(err, ErrInvalidJobDeleteRequest), errors.Is(err, ErrInvalidJobCleanupRequest), errors.Is(err, ErrEphemeralClusterTargetForbidden), errors.Is(err, ErrApplicationSavepointUnavailable), errors.Is(err, ErrInvalidRestoreMode), errors.Is(err, ErrApplicationSavepointRestoreUnsupported):
		return http.StatusBadRequest
	case errors.Is(err, ErrTaskArchived), errors.Is(err, ErrJobAlreadyFinished), errors.Is(err, ErrJobStatusChanged), errors.Is(err, ErrGlobalVariableKeyDuplicate), errors.Is(err, ErrTaskNameDuplicate), errors.Is(err, executionapp.ErrIdempotencyConflict), errors.Is(err, ErrAttachGenerationMismatch), errors.Is(err, ErrJobCancellingTimeout), errors.Is(err, ErrDolphinVersionConflict), errors.Is(err, ErrDolphinWorkflowExists), errors.Is(err, ErrSchedulerBindingExists), errors.Is(err, ErrDolphinPushNoNewVersion), errors.Is(err, ErrSubmitOutcomePending), errors.Is(err, ErrTaskAlreadyRunning):
		return http.StatusConflict
	case errors.Is(err, ErrConnectorMissing), errors.Is(err, ErrConnectorInitFailed), errors.Is(err, ErrPreviewSinkIncompatible), errors.Is(err, ErrRestoreCheckpointNotFound):
		return http.StatusConflict
	case errors.Is(err, ErrSubmitRateLimited):
		return http.StatusTooManyRequests
	default:
		return http.StatusInternalServerError
	}
}

func parseUintParam(c *gin.Context, name string) (uint, bool) {
	value, err := strconv.ParseUint(c.Param(name), 10, 64)
	if err != nil {
		return 0, false
	}
	return uint(value), true
}

func parsePositiveInt(raw string, defaultValue int) int {
	if raw == "" {
		return defaultValue
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value <= 0 {
		return defaultValue
	}
	return value
}

func parseNonNegativeInt(raw string, defaultValue int) int {
	if raw == "" {
		return defaultValue
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < 0 {
		return defaultValue
	}
	return value
}

func isTruthy(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes", "y", "on":
		return true
	default:
		return false
	}
}

func getCurrentUserID(c *gin.Context) uint {
	if c == nil {
		return 0
	}
	if user := auth.GetUserFromContext(c); user != nil {
		return uint(user.ID)
	}
	value, exists := c.Get("user_id")
	if !exists {
		return 0
	}
	switch v := value.(type) {
	case uint:
		return v
	case int:
		if v > 0 {
			return uint(v)
		}
	}
	return 0
}

func currentExecutionActor(c *gin.Context) executionapp.Actor {
	user := auth.GetUserFromContext(c)
	if user == nil {
		return executionapp.Actor{UserID: uint64(getCurrentUserID(c))}
	}
	return executionapp.Actor{UserID: uint64(user.ID), IsAdmin: user.IsAdmin}
}

func syncExecutionRequest(c *gin.Context, value any) ExecutionRequest {
	metadata := executionapp.MetadataFromGin(c)
	requestHash, err := executionapp.HashRequest(value)
	if err != nil {
		requestHash = executionapp.HashString("sync-request")
	}
	return ExecutionRequest{
		RequestID:      metadata.RequestID,
		IdempotencyKey: metadata.IdempotencyKey,
		RequestHash:    requestHash,
		ClientType:     metadata.ClientType,
	}
}

func variableRiskLevel(envs []string) string {
	for _, env := range envs {
		if productionEnvironment(env) {
			return "R2"
		}
	}
	return "R1"
}

func normalizeAuditEnvs(envs []string) []string {
	seen := make(map[string]struct{}, len(envs))
	result := make([]string, 0, len(envs))
	for _, raw := range envs {
		env := normalizeEnvironment(raw)
		if _, ok := seen[env]; ok {
			continue
		}
		seen[env] = struct{}{}
		result = append(result, env)
	}
	sort.Strings(result)
	return result
}

func (h *Handler) auditVariable(c *gin.Context, action, operationID, key string, id uint, envs []string, valueType string, convert bool) {
	if h.auditRepo == nil {
		return
	}
	normalizedEnvs := normalizeAuditEnvs(envs)
	details := audit.AuditDetails{
		"operation_id": operationID,
		"risk_level":   variableRiskLevel(normalizedEnvs),
		"environments": normalizedEnvs,
		"value_type":   normalizeGlobalVariableType(valueType),
		"convert":      convert,
	}
	_ = audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
		action, "sync_shared_variable", audit.UintID(id), key, details)
}

func (h *Handler) ReplaceSharedVariable(c *gin.Context) {
	var req ReplaceSharedVariableRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, BasicResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	summary, err := h.service.replaceSharedVariable(c.Request.Context(), currentExecutionActor(c), req)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), GlobalVariableResponse{ErrorMsg: err.Error(), ErrorCode: syncErrorCode(err)})
		return
	}
	action := "update"
	if summary.Created {
		action = "create"
	}
	h.auditVariable(c, action, "sync.variable.replace", summary.Key, 0, summary.AffectedEnvs, summary.ValueType, req.Convert)
	c.JSON(http.StatusOK, BasicResponse{Data: gin.H{
		"key":          summary.Key,
		"environments": summary.ResultEnvs,
		"revision":     summary.Revision,
	}})
}
