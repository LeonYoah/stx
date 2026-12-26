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

package cluster

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/LeonYoah/stx/internal/apps/audit"
	"github.com/LeonYoah/stx/internal/apps/auth"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	installerapp "github.com/LeonYoah/stx/internal/apps/installer"
	"github.com/LeonYoah/stx/internal/apps/javaruntime"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/environment"
	"github.com/LeonYoah/stx/internal/pkg/httpx"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/LeonYoah/stx/internal/pkg/locale"
)

type Handler struct {
	service             *Service
	auditRepo           *audit.Repository
	executionService    *executionapp.Service
	onOperationExecuted func(context.Context, *OperationEvent) error
	webUIMaster         webUIMasterSelector
}

type OperationEvent struct {
	ClusterID   uint
	ClusterName string
	NodeID      uint
	HostID      uint
	HostName    string
	HostIP      string
	Role        string
	Operation   OperationType
	Success     bool
	Message     string
	Operator    string
	Trigger     string
}

func NewHandler(service *Service, auditRepo *audit.Repository) *Handler {
	return &Handler{service: service, auditRepo: auditRepo}
}

func (h *Handler) SetOnOperationExecuted(fn func(context.Context, *OperationEvent) error) {
	h.onOperationExecuted = fn
}

func (h *Handler) notifyOperationExecuted(ctx context.Context, event *OperationEvent) {
	if h == nil || h.onOperationExecuted == nil || event == nil {
		return
	}
	if err := h.onOperationExecuted(ctx, event); err != nil {
		logger.WarnF(ctx, "[Cluster] operation event hook failed: cluster_id=%d, operation=%s, err=%v", event.ClusterID, event.Operation, err)
	}
}

func (h *Handler) buildNodeOperationEvent(ctx context.Context, clusterID uint, nodeID uint, operation OperationType, result *OperationResult, operator string) *OperationEvent {
	if h == nil {
		return nil
	}

	event := &OperationEvent{
		ClusterID: clusterID,
		NodeID:    nodeID,
		Operation: operation,
		Success:   result != nil && result.Success,
		Operator:  strings.TrimSpace(operator),
		Trigger:   "manual_api",
	}
	if result != nil {
		event.Message = strings.TrimSpace(result.Message)
	}
	if h.service == nil {
		return event
	}

	clusterName, _ := h.service.GetClusterNodeDisplayInfo(ctx, clusterID, nodeID)
	event.ClusterName = clusterName

	nodes, err := h.service.GetNodes(ctx, clusterID)
	if err != nil {
		return event
	}
	for _, node := range nodes {
		if node == nil || node.ID != nodeID {
			continue
		}
		event.HostID = node.HostID
		event.HostName = strings.TrimSpace(node.HostName)
		event.HostIP = strings.TrimSpace(node.HostIP)
		event.Role = strings.TrimSpace(string(node.Role))
		break
	}
	return event
}

type ListClustersRequest struct {
	Current        int            `json:"current" form:"current" binding:"min=1"`
	Size           int            `json:"size" form:"size" binding:"min=1,max=100"`
	Name           string         `json:"name" form:"name"`
	Status         ClusterStatus  `json:"status" form:"status"`
	DeploymentMode DeploymentMode `json:"deployment_mode" form:"deployment_mode"`
	Scope          string         `json:"scope" form:"scope"`
}

type ListClustersResponse struct {
	ErrorMsg string `json:"error_msg"`
	Data     *struct {
		Total    int64          `json:"total"`
		Clusters []*ClusterInfo `json:"clusters"`
		Warnings []string       `json:"warnings,omitempty"`
	} `json:"data"`
}

type CreateClusterResponse struct {
	ErrorMsg string       `json:"error_msg"`
	Data     *ClusterInfo `json:"data"`
}

type GetClusterResponse struct {
	ErrorMsg string       `json:"error_msg"`
	Data     *ClusterInfo `json:"data"`
}

type UpdateClusterResponse struct {
	ErrorMsg string       `json:"error_msg"`
	Data     *ClusterInfo `json:"data"`
}

type DeleteClusterResponse struct {
	ErrorMsg string `json:"error_msg"`
	Data     any    `json:"data"`
}

type AddNodeResponse struct {
	ErrorMsg string    `json:"error_msg"`
	Data     *NodeInfo `json:"data"`
}

type AddNodesResponse struct {
	ErrorMsg string      `json:"error_msg"`
	Data     []*NodeInfo `json:"data"`
}

type RemoveNodeResponse struct {
	ErrorMsg string `json:"error_msg"`
	Data     any    `json:"data"`
}

type GetNodesResponse struct {
	ErrorMsg string      `json:"error_msg"`
	Data     []*NodeInfo `json:"data"`
}

type ClusterOperationResponse struct {
	ErrorMsg string           `json:"error_msg"`
	Data     *OperationResult `json:"data"`
}

type GetClusterStatusResponse struct {
	ErrorMsg string             `json:"error_msg"`
	Data     *ClusterStatusInfo `json:"data"`
}

type ApplyRuntimeStorageResponse struct {
	ErrorMsg string                     `json:"error_msg"`
	Data     *ApplyRuntimeStorageResult `json:"data"`
}

type SwitchJobLogModeResponse struct {
	ErrorMsg string                  `json:"error_msg"`
	Data     *SwitchJobLogModeResult `json:"data"`
}

type GetRuntimeStorageResponse struct {
	ErrorMsg string                 `json:"error_msg"`
	Data     *RuntimeStorageDetails `json:"data"`
}

type CleanupRuntimeStorageResponse struct {
	ErrorMsg string                       `json:"error_msg"`
	Data     *RuntimeStorageCleanupResult `json:"data"`
}

type ValidateRuntimeStorageResponse struct {
	ErrorMsg string                                       `json:"error_msg"`
	Data     *installerapp.RuntimeStorageValidationResult `json:"data"`
}

type ListRuntimeStorageResponse struct {
	ErrorMsg string                    `json:"error_msg"`
	Data     *RuntimeStorageListResult `json:"data"`
}

type PreviewRuntimeStorageResponse struct {
	ErrorMsg string                       `json:"error_msg"`
	Data     *RuntimeStoragePreviewResult `json:"data"`
}

type InspectCheckpointRuntimeStorageResponse struct {
	ErrorMsg string                                 `json:"error_msg"`
	Data     *RuntimeStorageCheckpointInspectResult `json:"data"`
}

type InspectIMAPRuntimeStorageResponse struct {
	ErrorMsg string                           `json:"error_msg"`
	Data     *RuntimeStorageIMAPInspectResult `json:"data"`
}

type STXJavaProxyResponse struct {
	ErrorMsg string              `json:"error_msg"`
	Data     *STXJavaProxyStatus `json:"data"`
}

type STXJavaProxyLogPreviewResponse struct {
	ErrorMsg string                        `json:"error_msg"`
	Data     *STXJavaProxyLogPreviewResult `json:"data"`
}

type PrecheckNodeResponse struct {
	ErrorMsg string          `json:"error_msg"`
	Data     *PrecheckResult `json:"data"`
}

func isAdminUser(c *gin.Context) bool {
	user := auth.GetUserFromContext(c)
	return user != nil && user.IsAdmin
}

func (h *Handler) checkCreateEnvironmentAdmin(c *gin.Context, rawEnv string) bool {
	env, err := environment.ParseResource(rawEnv)
	if err != nil {
		return true
	}
	if env == "prod" && !environment.CanManageProdEnv(isAdminUser(c)) {
		c.JSON(http.StatusForbidden, gin.H{
			"error_msg": locale.Pick(c.Request.Context(),
				"仅管理员可将集群环境设为 prod",
				"Only administrators can set cluster environment to prod"),
		})
		return false
	}
	return true
}

func (h *Handler) checkUpdateEnvironmentAdmin(c *gin.Context, clusterID uint, reqEnv *string) bool {
	if h.service == nil || h.service.repo == nil {
		return true
	}
	existing, err := h.service.repo.GetByID(c.Request.Context(), clusterID, false)
	if err != nil {
		return true
	}
	curEnv := strings.TrimSpace(existing.Environment)
	if parsed, parseErr := environment.Parse(curEnv); parseErr == nil {
		curEnv = parsed
	}
	if curEnv == "prod" && !environment.CanManageProdEnv(isAdminUser(c)) {
		c.JSON(http.StatusForbidden, gin.H{
			"error_msg": locale.Pick(c.Request.Context(),
				"仅管理员可修改生产环境集群",
				"Only administrators can modify production clusters"),
		})
		return false
	}
	if reqEnv == nil {
		return true
	}
	nextEnv, err := environment.Parse(*reqEnv)
	if err != nil {
		return true
	}
	if nextEnv != curEnv && !environment.CanManageInfraEnv(isAdminUser(c)) {
		c.JSON(http.StatusForbidden, gin.H{
			"error_msg": locale.Pick(c.Request.Context(),
				"仅管理员可修改或清空集群环境",
				"Only administrators can change or clear cluster environment"),
		})
		return false
	}
	return true
}

func (h *Handler) checkDeleteClusterAdmin(c *gin.Context, clusterID uint) bool {
	if h.service == nil || h.service.repo == nil {
		return true
	}
	existing, err := h.service.repo.GetByID(c.Request.Context(), clusterID, false)
	if err != nil {
		return true
	}
	curEnv := strings.TrimSpace(existing.Environment)
	if parsed, parseErr := environment.Parse(curEnv); parseErr == nil {
		curEnv = parsed
	}
	if curEnv == "prod" && !environment.CanManageProdEnv(isAdminUser(c)) {
		c.JSON(http.StatusForbidden, DeleteClusterResponse{
			ErrorMsg: locale.Pick(c.Request.Context(),
				"仅管理员可删除生产环境集群",
				"Only administrators can delete production clusters"),
		})
		return false
	}
	return true
}

func (h *Handler) recordClusterEnvironment(c *gin.Context, action string, cluster *Cluster) {
	if cluster != nil && h.auditRepo != nil {
		_ = audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c), action, "cluster", audit.UintID(cluster.ID), cluster.Name, audit.AuditDetails{"environment": cluster.Environment})
	}
}

// @Tags clusters
// @Accept json
// @Produce json
// @Param request body CreateClusterRequest true "创建集群请求"
// @Success 200 {object} CreateClusterResponse
// @Router /api/v1/clusters [post]
func (h *Handler) CreateCluster(c *gin.Context) {
	var req CreateClusterRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, CreateClusterResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	if !h.checkCreateEnvironmentAdmin(c, req.Environment) {
		return
	}

	cluster, err := h.service.Create(c.Request.Context(), &req)
	if err != nil {
		statusCode := h.getStatusCodeForError(err)
		c.JSON(statusCode, CreateClusterResponse{ErrorMsg: err.Error()})
		return
	}

	_ = audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
		"create", "cluster", audit.UintID(cluster.ID), cluster.Name, audit.AuditDetails{"trigger": "manual", "environment": cluster.Environment})
	logger.InfoF(c.Request.Context(), "[Cluster] 创建集群成功: %s (mode: %s)", cluster.Name, cluster.DeploymentMode)
	c.JSON(http.StatusOK, CreateClusterResponse{Data: cluster.ToClusterInfo()})
}

func (h *Handler) GetSTXJavaProxyStatus(c *gin.Context) {
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, STXJavaProxyResponse{ErrorMsg: "invalid cluster id"})
		return
	}
	status, err := h.service.GetSTXJavaProxyStatus(c.Request.Context(), uint(clusterID))
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), STXJavaProxyResponse{ErrorMsg: err.Error(), Data: status})
		return
	}
	c.JSON(http.StatusOK, STXJavaProxyResponse{Data: status})
}

func (h *Handler) StartSTXJavaProxy(c *gin.Context) {
	h.handleSTXJavaProxyOperation(c, func(ctx context.Context, clusterID uint) (*STXJavaProxyStatus, error) {
		return h.service.StartSTXJavaProxy(ctx, clusterID)
	})
}

func (h *Handler) StopSTXJavaProxy(c *gin.Context) {
	h.handleSTXJavaProxyOperation(c, func(ctx context.Context, clusterID uint) (*STXJavaProxyStatus, error) {
		return h.service.StopSTXJavaProxy(ctx, clusterID)
	})
}

func (h *Handler) RestartSTXJavaProxy(c *gin.Context) {
	h.handleSTXJavaProxyOperation(c, func(ctx context.Context, clusterID uint) (*STXJavaProxyStatus, error) {
		return h.service.RestartSTXJavaProxy(ctx, clusterID)
	})
}

func (h *Handler) UpdateSTXJavaProxyConfig(c *gin.Context) {
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, STXJavaProxyResponse{ErrorMsg: "invalid cluster id"})
		return
	}
	var req UpdateSTXJavaProxyConfigRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, STXJavaProxyResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	status, err := h.service.UpdateSTXJavaProxyConfig(c.Request.Context(), uint(clusterID), &req)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), STXJavaProxyResponse{ErrorMsg: err.Error(), Data: status})
		return
	}
	c.JSON(http.StatusOK, STXJavaProxyResponse{Data: status})
}

func (h *Handler) PreviewSTXJavaProxyServiceLog(c *gin.Context) {
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, STXJavaProxyLogPreviewResponse{ErrorMsg: "invalid cluster id"})
		return
	}
	lines := 200
	if linesValue := strings.TrimSpace(c.Query("lines")); linesValue != "" {
		parsed, parseErr := strconv.Atoi(linesValue)
		if parseErr != nil || parsed <= 0 {
			c.JSON(http.StatusBadRequest, STXJavaProxyLogPreviewResponse{ErrorMsg: "invalid lines"})
			return
		}
		lines = parsed
	}
	result, err := h.service.GetSTXJavaProxyServiceLog(c.Request.Context(), uint(clusterID), lines)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), STXJavaProxyLogPreviewResponse{ErrorMsg: err.Error(), Data: result})
		return
	}
	c.JSON(http.StatusOK, STXJavaProxyLogPreviewResponse{Data: result})
}

func (h *Handler) handleSTXJavaProxyOperation(c *gin.Context, fn func(context.Context, uint) (*STXJavaProxyStatus, error)) {
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, STXJavaProxyResponse{ErrorMsg: "invalid cluster id"})
		return
	}
	status, err := fn(c.Request.Context(), uint(clusterID))
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), STXJavaProxyResponse{ErrorMsg: err.Error(), Data: status})
		return
	}
	c.JSON(http.StatusOK, STXJavaProxyResponse{Data: status})
}

// @Tags clusters
// @Param request query ListClustersRequest true "查询参数"
// @Produce json
// @Success 200 {object} ListClustersResponse
// @Router /api/v1/clusters [get]
func (h *Handler) ListClusters(c *gin.Context) {
	req := &ListClustersRequest{Current: 1, Size: 20}
	if err := c.ShouldBindQuery(req); err != nil {
		c.JSON(http.StatusBadRequest, ListClustersResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}

	scope, err := NormalizeClusterScope(req.Scope)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), ListClustersResponse{ErrorMsg: err.Error()})
		return
	}

	filter := &ClusterFilter{
		Name:           req.Name,
		Status:         req.Status,
		DeploymentMode: req.DeploymentMode,
		Scope:          scope,
		Page:           req.Current,
		PageSize:       req.Size,
	}

	clusters, total, warnings, err := h.service.ListWithInfoAndWarnings(c.Request.Context(), filter)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), ListClustersResponse{ErrorMsg: err.Error()})
		return
	}

	c.JSON(http.StatusOK, ListClustersResponse{
		Data: &struct {
			Total    int64          `json:"total"`
			Clusters []*ClusterInfo `json:"clusters"`
			Warnings []string       `json:"warnings,omitempty"`
		}{
			Total:    total,
			Clusters: clusters,
			Warnings: warnings,
		},
	})
}

// @Tags clusters
// @Produce json
// @Param id path int true "集群ID"
// @Success 200 {object} GetClusterResponse
// @Router /api/v1/clusters/{id} [get]
func (h *Handler) GetCluster(c *gin.Context) {
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, GetClusterResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的集群 ID", "Invalid cluster ID")})
		return
	}

	info, err := h.service.GetWithInfo(c.Request.Context(), uint(clusterID))
	if err != nil {
		statusCode := h.getStatusCodeForError(err)
		c.JSON(statusCode, GetClusterResponse{ErrorMsg: err.Error()})
		return
	}

	c.JSON(http.StatusOK, GetClusterResponse{Data: info})
}

// @Tags clusters
// @Accept json
// @Produce json
// @Param id path int true "集群ID"
// @Param request body UpdateClusterRequest true "更新集群请求"
// @Success 200 {object} UpdateClusterResponse
// @Router /api/v1/clusters/{id} [put]
func (h *Handler) UpdateCluster(c *gin.Context) {
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, UpdateClusterResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的集群 ID", "Invalid cluster ID")})
		return
	}

	var req UpdateClusterRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, UpdateClusterResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	if !h.checkUpdateEnvironmentAdmin(c, uint(clusterID), req.Environment) {
		return
	}

	cluster, err := h.service.Update(c.Request.Context(), uint(clusterID), &req)
	if err != nil {
		statusCode := h.getStatusCodeForError(err)
		c.JSON(statusCode, UpdateClusterResponse{ErrorMsg: err.Error()})
		return
	}

	_ = audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
		"update", "cluster", audit.UintID(cluster.ID), cluster.Name, audit.AuditDetails{"trigger": "manual", "environment": cluster.Environment})
	logger.InfoF(c.Request.Context(), "[Cluster] 更新集群成功: %s", cluster.Name)
	c.JSON(http.StatusOK, UpdateClusterResponse{Data: cluster.ToClusterInfo()})
}

// @Tags clusters
// @Produce json
// @Param id path int true "集群ID"
// @Success 200 {object} DeleteClusterResponse
// @Router /api/v1/clusters/{id} [delete]
func (h *Handler) DeleteCluster(c *gin.Context) {
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, DeleteClusterResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的集群 ID", "Invalid cluster ID")})
		return
	}

	if !h.checkDeleteClusterAdmin(c, uint(clusterID)) {
		return
	}

	forceDelete := c.Query("force_delete") == "1" || c.Query("force_delete") == "true"
	requestHash, err := clusterDeleteRequestHash(clusterID, forceDelete)
	if err != nil {
		c.JSON(http.StatusInternalServerError, DeleteClusterResponse{ErrorMsg: err.Error()})
		return
	}
	impact := h.clusterDeleteImpactMessage(c.Request.Context(), uint(clusterID), forceDelete)
	item, existing, beginErr := h.beginDeleteWrite(c, clusterDeleteOperationID, moduleRefUint(clusterID), impact, requestHash)
	if beginErr != nil {
		executionapp.WriteError(c, beginErr)
		return
	}
	if existing {
		h.writeExistingDelete(c, item, func() { c.JSON(http.StatusOK, DeleteClusterResponse{}) })
		return
	}

	cluster, err := h.service.Get(c.Request.Context(), uint(clusterID))
	if err != nil {
		h.finishDeleteWrite(c, item, "", err)
		statusCode := h.getStatusCodeForError(err)
		c.JSON(statusCode, DeleteClusterResponse{ErrorMsg: err.Error()})
		return
	}

	if err := h.service.Delete(c.Request.Context(), uint(clusterID), forceDelete); err != nil {
		h.finishDeleteWrite(c, item, "", err)
		statusCode := h.getStatusCodeForError(err)
		c.JSON(statusCode, DeleteClusterResponse{ErrorMsg: err.Error()})
		return
	}

	resultRef := moduleRefUint(clusterID)
	h.finishDeleteWrite(c, item, resultRef, nil)
	_ = audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
		"delete", "cluster", audit.UintID(uint(clusterID)), cluster.Name, withClusterEnvironment(audit.AuditDetails{"trigger": "manual"}, cluster.Environment))
	logger.InfoF(c.Request.Context(), "[Cluster] 删除集群成功: %s", cluster.Name)
	c.JSON(http.StatusOK, DeleteClusterResponse{})
}

// @Tags clusters
// @Accept json
// @Produce json
// @Param id path int true "集群ID"
// @Param request body AddNodeRequest true "添加节点请求"
// @Success 200 {object} AddNodeResponse
// @Router /api/v1/clusters/{id}/nodes [post]
func (h *Handler) AddNode(c *gin.Context) {
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, AddNodeResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的集群 ID", "Invalid cluster ID")})
		return
	}

	var req AddNodeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, AddNodeResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}

	node, err := h.service.AddNode(c.Request.Context(), uint(clusterID), &req)
	if err != nil {
		statusCode := h.getStatusCodeForError(err)
		c.JSON(statusCode, AddNodeResponse{ErrorMsg: err.Error()})
		return
	}

	resourceName := h.getClusterNodeResourceName(c, uint(clusterID), node.ID)
	resID := audit.UintID(uint(clusterID)) + "/" + audit.UintID(node.ID)
	_ = audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
		"add_node", "cluster_node", resID, resourceName, withClusterEnvironment(audit.AuditDetails{"trigger": "manual"}, h.getClusterEnvironmentForAudit(c.Request.Context(), uint(clusterID))))
	logger.InfoF(c.Request.Context(), "[Cluster] 添加节点成功: cluster_id=%d, host_id=%d, role=%s, hazelcast_port=%d", clusterID, req.HostID, node.Role, node.HazelcastPort)
	c.JSON(http.StatusOK, AddNodeResponse{Data: buildNodeInfo(node)})
}

func (h *Handler) AddNodes(c *gin.Context) {
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, AddNodesResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的集群 ID", "Invalid cluster ID")})
		return
	}

	var req AddNodesRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, AddNodesResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}

	nodes, err := h.service.AddNodes(c.Request.Context(), uint(clusterID), &req)
	if err != nil {
		statusCode := h.getStatusCodeForError(err)
		c.JSON(statusCode, AddNodesResponse{ErrorMsg: err.Error()})
		return
	}

	nodeInfos := make([]*NodeInfo, 0, len(nodes))
	roleLabels := make([]string, 0, len(nodes))
	for _, node := range nodes {
		if node == nil {
			continue
		}
		nodeInfos = append(nodeInfos, buildNodeInfo(node))
		roleLabels = append(roleLabels, string(node.Role))
	}

	clusterName := h.getClusterNameForAudit(c.Request.Context(), uint(clusterID))
	_ = audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
		"add_nodes", "cluster", audit.UintID(uint(clusterID)), clusterName, withClusterEnvironment(audit.AuditDetails{
			"trigger": "manual",
			"count":   len(nodeInfos),
			"roles":   strings.Join(roleLabels, ","),
		}, h.getClusterEnvironmentForAudit(c.Request.Context(), uint(clusterID))))
	logger.InfoF(c.Request.Context(), "[Cluster] 批量添加节点成功: cluster_id=%d, host_id=%d, roles=%s", clusterID, req.HostID, strings.Join(roleLabels, ","))
	c.JSON(http.StatusOK, AddNodesResponse{Data: nodeInfos})
}

// @Tags clusters
// @Produce json
// @Param id path int true "集群ID"
// @Param nodeId path int true "节点ID"
// @Success 200 {object} RemoveNodeResponse
// @Router /api/v1/clusters/{id}/nodes/{nodeId} [delete]
func (h *Handler) RemoveNode(c *gin.Context) {
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, RemoveNodeResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的集群 ID", "Invalid cluster ID")})
		return
	}

	nodeID, err := strconv.ParseUint(c.Param("nodeId"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, RemoveNodeResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的节点 ID", "Invalid node ID")})
		return
	}

	requestHash, err := clusterNodeRemoveRequestHash(clusterID, nodeID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, RemoveNodeResponse{ErrorMsg: err.Error()})
		return
	}
	item, existing, beginErr := h.beginDeleteWrite(c, clusterNodeRemoveOperationID, moduleRefClusterNode(clusterID, nodeID), clusterNodeRemoveImpact, requestHash)
	if beginErr != nil {
		executionapp.WriteError(c, beginErr)
		return
	}
	if existing {
		h.writeExistingDelete(c, item, func() { c.JSON(http.StatusOK, RemoveNodeResponse{}) })
		return
	}

	resourceName := h.getClusterNodeResourceName(c, uint(clusterID), uint(nodeID))
	if err := h.service.RemoveNode(c.Request.Context(), uint(clusterID), uint(nodeID)); err != nil {
		h.finishDeleteWrite(c, item, "", err)
		statusCode := h.getStatusCodeForError(err)
		c.JSON(statusCode, RemoveNodeResponse{ErrorMsg: err.Error()})
		return
	}

	resultRef := moduleRefClusterNode(clusterID, nodeID)
	h.finishDeleteWrite(c, item, resultRef, nil)
	resID := audit.UintID(uint(clusterID)) + "/" + audit.UintID(uint(nodeID))
	_ = audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
		"remove_node", "cluster_node", resID, resourceName, withClusterEnvironment(audit.AuditDetails{"trigger": "manual"}, h.getClusterEnvironmentForAudit(c.Request.Context(), uint(clusterID))))
	logger.InfoF(c.Request.Context(), "[Cluster] 移除节点成功: cluster_id=%d, node_id=%d", clusterID, nodeID)
	c.JSON(http.StatusOK, RemoveNodeResponse{})
}

// @Tags clusters
// @Accept json
// @Produce json
// @Param id path int true "集群ID"
// @Param nodeId path int true "节点ID"
// @Param request body UpdateNodeRequest true "更新节点请求"
// @Success 200 {object} AddNodeResponse
// @Router /api/v1/clusters/{id}/nodes/{nodeId} [put]
func (h *Handler) UpdateNode(c *gin.Context) {
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, AddNodeResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的集群 ID", "Invalid cluster ID")})
		return
	}

	nodeID, err := strconv.ParseUint(c.Param("nodeId"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, AddNodeResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的节点 ID", "Invalid node ID")})
		return
	}

	var req UpdateNodeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, AddNodeResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}

	node, err := h.service.UpdateNode(c.Request.Context(), uint(clusterID), uint(nodeID), &req)
	if err != nil {
		statusCode := h.getStatusCodeForError(err)
		c.JSON(statusCode, AddNodeResponse{ErrorMsg: err.Error()})
		return
	}

	resourceName := h.getClusterNodeResourceName(c, uint(clusterID), node.ID)
	resID := audit.UintID(uint(clusterID)) + "/" + audit.UintID(node.ID)
	_ = audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
		"update_node", "cluster_node", resID, resourceName, withClusterEnvironment(audit.AuditDetails{"trigger": "manual"}, h.getClusterEnvironmentForAudit(c.Request.Context(), uint(clusterID))))
	logger.InfoF(c.Request.Context(), "[Cluster] 更新节点成功: cluster_id=%d, node_id=%d", clusterID, nodeID)
	c.JSON(http.StatusOK, AddNodeResponse{Data: buildNodeInfo(node)})
}

// @Tags clusters
// @Produce json
// @Param id path int true "集群ID"
// @Success 200 {object} GetNodesResponse
// @Router /api/v1/clusters/{id}/nodes [get]
func (h *Handler) GetNodes(c *gin.Context) {
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, GetNodesResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的集群 ID", "Invalid cluster ID")})
		return
	}

	nodes, err := h.service.GetNodes(c.Request.Context(), uint(clusterID))
	if err != nil {
		statusCode := h.getStatusCodeForError(err)
		c.JSON(statusCode, GetNodesResponse{ErrorMsg: err.Error()})
		return
	}

	h.annotateMasterStates(c.Request.Context(), uint(clusterID), nodes)
	c.JSON(http.StatusOK, GetNodesResponse{Data: nodes})
}

func (h *Handler) annotateMasterStates(ctx context.Context, clusterID uint, nodes []*NodeInfo) {
	activeID, ok := h.webUIMaster.activeMasterNodeID(ctx, clusterID, nodes)
	if !ok {
		return
	}
	for _, node := range nodes {
		if node == nil || !node.IsOnline || node.Status != NodeStatusRunning {
			continue
		}
		if node.Role != NodeRoleMaster && node.Role != NodeRoleMasterWorker {
			continue
		}
		if node.ID == activeID {
			node.MasterState = NodeMasterStateActive
		} else {
			node.MasterState = NodeMasterStateStandby
		}
	}
}

// @Tags clusters
// @Produce json
// @Param id path int true "集群ID"
// @Success 200 {object} ClusterOperationResponse
// @Router /api/v1/clusters/{id}/start [post]
func (h *Handler) StartCluster(c *gin.Context) {
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, ClusterOperationResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的集群 ID", "Invalid cluster ID")})
		return
	}

	result, err := h.service.Start(c.Request.Context(), uint(clusterID))
	if err != nil {
		statusCode := h.getStatusCodeForError(err)
		c.JSON(statusCode, ClusterOperationResponse{ErrorMsg: err.Error()})
		return
	}
	clusterName := h.getClusterNameForAudit(c.Request.Context(), uint(clusterID))
	_ = audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
		"start", "cluster", audit.UintID(uint(clusterID)), clusterName, withClusterEnvironment(audit.AuditDetails{"trigger": "manual"}, h.getClusterEnvironmentForAudit(c.Request.Context(), uint(clusterID))))
	logger.InfoF(c.Request.Context(), "[Cluster] 启动集群: cluster_id=%d, success=%v", clusterID, result.Success)
	c.JSON(http.StatusOK, ClusterOperationResponse{Data: result})
}

// @Tags clusters
// @Produce json
// @Param id path int true "集群ID"
// @Success 200 {object} ClusterOperationResponse
// @Router /api/v1/clusters/{id}/stop [post]
func (h *Handler) StopCluster(c *gin.Context) {
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, ClusterOperationResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的集群 ID", "Invalid cluster ID")})
		return
	}

	result, err := h.service.Stop(c.Request.Context(), uint(clusterID))
	if err != nil {
		statusCode := h.getStatusCodeForError(err)
		c.JSON(statusCode, ClusterOperationResponse{ErrorMsg: err.Error()})
		return
	}
	clusterName := h.getClusterNameForAudit(c.Request.Context(), uint(clusterID))
	_ = audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
		"stop", "cluster", audit.UintID(uint(clusterID)), clusterName, withClusterEnvironment(audit.AuditDetails{"trigger": "manual"}, h.getClusterEnvironmentForAudit(c.Request.Context(), uint(clusterID))))
	logger.InfoF(c.Request.Context(), "[Cluster] 停止集群: cluster_id=%d, success=%v", clusterID, result.Success)
	c.JSON(http.StatusOK, ClusterOperationResponse{Data: result})
}

// @Tags clusters
// @Produce json
// @Param id path int true "集群ID"
// @Success 200 {object} ClusterOperationResponse
// @Router /api/v1/clusters/{id}/restart [post]
func (h *Handler) RestartCluster(c *gin.Context) {
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, ClusterOperationResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的集群 ID", "Invalid cluster ID")})
		return
	}

	clusterName := h.getClusterNameForAudit(c.Request.Context(), uint(clusterID))
	accepted := &OperationResult{
		ClusterID: uint(clusterID),
		Operation: OperationRestart,
		Success:   true,
		Message:   locale.Pick(c.Request.Context(), "重启已受理", "restart accepted"),
	}
	h.notifyOperationExecuted(c.Request.Context(), &OperationEvent{
		ClusterID:   uint(clusterID),
		ClusterName: clusterName,
		Operation:   OperationRestart,
		Success:     true,
		Message:     accepted.Message,
		Operator:    auth.GetUsernameFromContext(c),
		Trigger:     "manual_api",
	})
	if h.service != nil {
		_ = h.service.ClearClusterProcessesForRestart(c.Request.Context(), uint(clusterID))
	}

	bgCtx := context.WithoutCancel(c.Request.Context())
	userID := auth.GetUserIDFromContext(c)
	username := auth.GetUsernameFromContext(c)
	reqCopy := c.Request.Clone(bgCtx)
	go func() {
		result, err := h.service.Restart(bgCtx, uint(clusterID))
		if err != nil {
			logger.WarnF(bgCtx, "async Restart failed: cluster_id=%d, err=%v", clusterID, err)
			h.notifyOperationExecuted(bgCtx, &OperationEvent{
				ClusterID:   uint(clusterID),
				ClusterName: clusterName,
				Operation:   OperationRestart,
				Success:     false,
				Message:     err.Error(),
				Operator:    username,
				Trigger:     "manual_api",
			})
			return
		}
		if result != nil && !result.Success {
			logger.WarnF(bgCtx, "async Restart unsuccessful: cluster_id=%d, msg=%s", clusterID, result.Message)
			h.notifyOperationExecuted(bgCtx, &OperationEvent{
				ClusterID:   uint(clusterID),
				ClusterName: clusterName,
				Operation:   OperationRestart,
				Success:     false,
				Message:     result.Message,
				Operator:    username,
				Trigger:     "manual_api",
			})
			return
		}
		_ = audit.RecordFromGinNoUser(h.auditRepo, reqCopy, userID, username,
			"restart", "cluster", audit.UintID(uint(clusterID)), clusterName, withClusterEnvironment(audit.AuditDetails{"trigger": "manual"}, h.getClusterEnvironmentForAudit(bgCtx, uint(clusterID))))
		logger.InfoF(bgCtx, "[Cluster] 重启集群: cluster_id=%d, success=%v", clusterID, result.Success)
	}()

	c.JSON(http.StatusOK, ClusterOperationResponse{Data: accepted})
}

// @Tags clusters
// @Produce json
// @Param id path int true "集群ID"
// @Success 200 {object} GetClusterStatusResponse
// @Router /api/v1/clusters/{id}/status [get]
func (h *Handler) GetClusterStatus(c *gin.Context) {
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, GetClusterStatusResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的集群 ID", "Invalid cluster ID")})
		return
	}

	status, err := h.service.GetStatus(c.Request.Context(), uint(clusterID))
	if err != nil {
		statusCode := h.getStatusCodeForError(err)
		c.JSON(statusCode, GetClusterStatusResponse{ErrorMsg: err.Error()})
		return
	}

	c.JSON(http.StatusOK, GetClusterStatusResponse{Data: status})
}

func (h *Handler) GetRuntimeStorage(c *gin.Context) {
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, GetRuntimeStorageResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的集群 ID", "Invalid cluster ID")})
		return
	}
	result, err := h.service.GetRuntimeStorageDetails(c.Request.Context(), uint(clusterID))
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), GetRuntimeStorageResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, GetRuntimeStorageResponse{Data: result})
}

func (h *Handler) ValidateRuntimeStorage(c *gin.Context) {
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, ValidateRuntimeStorageResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的集群 ID", "Invalid cluster ID")})
		return
	}
	kind := installerapp.RuntimeStorageValidationKind(strings.ToLower(strings.TrimSpace(c.Param("kind"))))
	result, err := h.service.ValidateRuntimeStorage(c.Request.Context(), uint(clusterID), kind)
	if err != nil {
		c.JSON(http.StatusBadRequest, ValidateRuntimeStorageResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, ValidateRuntimeStorageResponse{Data: result})
}

func (h *Handler) ApplyRuntimeStorage(c *gin.Context) {
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, ApplyRuntimeStorageResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的集群 ID", "Invalid cluster ID")})
		return
	}
	kind := installerapp.RuntimeStorageValidationKind(strings.ToLower(strings.TrimSpace(c.Param("kind"))))
	var req ApplyRuntimeStorageRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, ApplyRuntimeStorageResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	result, err := h.service.ApplyRuntimeStorage(c.Request.Context(), uint(clusterID), kind, &req, uint(auth.GetUserIDFromContext(c)))
	if err != nil {
		c.JSON(http.StatusBadRequest, ApplyRuntimeStorageResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, ApplyRuntimeStorageResponse{Data: result})
}

func (h *Handler) SwitchJobLogMode(c *gin.Context) {
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, SwitchJobLogModeResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的集群 ID", "Invalid cluster ID")})
		return
	}
	var req SwitchJobLogModeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, SwitchJobLogModeResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	result, err := h.service.SwitchJobLogMode(c.Request.Context(), uint(clusterID), &req, uint(auth.GetUserIDFromContext(c)))
	if err != nil {
		c.JSON(http.StatusBadRequest, SwitchJobLogModeResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, SwitchJobLogModeResponse{Data: result})
}

func (h *Handler) ListRuntimeStorage(c *gin.Context) {
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, ListRuntimeStorageResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的集群 ID", "Invalid cluster ID")})
		return
	}
	kind := installerapp.RuntimeStorageValidationKind(strings.ToLower(strings.TrimSpace(c.Param("kind"))))
	var req struct {
		Path      string `json:"path"`
		Recursive bool   `json:"recursive"`
		Limit     int    `json:"limit"`
	}
	if c.Request.Body != nil {
		_ = c.ShouldBindJSON(&req)
	}
	if req.Limit <= 0 {
		req.Limit = 200
	}
	result, err := h.service.ListRuntimeStorage(c.Request.Context(), uint(clusterID), kind, req.Path, req.Recursive, req.Limit)
	if err != nil {
		c.JSON(http.StatusBadRequest, ListRuntimeStorageResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, ListRuntimeStorageResponse{Data: result})
}

func (h *Handler) PreviewRuntimeStorage(c *gin.Context) {
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, PreviewRuntimeStorageResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的集群 ID", "Invalid cluster ID")})
		return
	}
	kind := installerapp.RuntimeStorageValidationKind(strings.ToLower(strings.TrimSpace(c.Param("kind"))))
	var req struct {
		Path     string `json:"path"`
		MaxBytes int    `json:"max_bytes"`
	}
	if c.Request.Body != nil {
		_ = c.ShouldBindJSON(&req)
	}
	result, err := h.service.PreviewRuntimeStorage(c.Request.Context(), uint(clusterID), kind, req.Path, req.MaxBytes)
	if err != nil {
		c.JSON(http.StatusBadRequest, PreviewRuntimeStorageResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, PreviewRuntimeStorageResponse{Data: result})
}

func (h *Handler) InspectCheckpointRuntimeStorage(c *gin.Context) {
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, InspectCheckpointRuntimeStorageResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的集群 ID", "Invalid cluster ID")})
		return
	}
	var req struct {
		Path            string                                    `json:"path"`
		JobConfig       *RuntimeStorageCheckpointInspectJobConfig `json:"job_config"`
		SourceConnector string                                    `json:"source_connector"`
	}
	if c.Request.Body != nil {
		_ = c.ShouldBindJSON(&req)
	}
	if req.JobConfig == nil && strings.TrimSpace(req.SourceConnector) != "" {
		req.JobConfig = buildMinimalHoconJobConfig(req.SourceConnector)
	}
	result, err := h.service.InspectCheckpointRuntimeStorage(
		c.Request.Context(),
		uint(clusterID),
		req.Path,
		req.JobConfig,
	)
	if err != nil {
		c.JSON(http.StatusBadRequest, InspectCheckpointRuntimeStorageResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, InspectCheckpointRuntimeStorageResponse{Data: result})
}

func (h *Handler) InspectIMAPRuntimeStorage(c *gin.Context) {
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, InspectIMAPRuntimeStorageResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的集群 ID", "Invalid cluster ID")})
		return
	}
	var req struct {
		Path string `json:"path"`
	}
	if c.Request.Body != nil {
		_ = c.ShouldBindJSON(&req)
	}
	result, err := h.service.InspectIMAPRuntimeStorage(c.Request.Context(), uint(clusterID), req.Path)
	if err != nil {
		c.JSON(http.StatusBadRequest, InspectIMAPRuntimeStorageResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, InspectIMAPRuntimeStorageResponse{Data: result})
}

func (h *Handler) ProxyWebUI(c *gin.Context) {
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error_msg": locale.Pick(c.Request.Context(), "无效的集群 ID", "Invalid cluster ID")})
		return
	}

	if clusterObj, getErr := h.service.Get(c.Request.Context(), uint(clusterID)); getErr == nil && clusterObj != nil && clusterObj.IsKubernetes() {
		h.proxyK8sWebUI(c, clusterObj, uint(clusterID))
		return
	}

	nodes, err := h.service.GetNodes(c.Request.Context(), uint(clusterID))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error_msg": err.Error()})
		return
	}

	targetNode := h.webUIMaster.pick(c.Request.Context(), uint(clusterID), nodes)

	if targetNode == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error_msg": locale.Pick(c.Request.Context(), "当前集群未找到可用的 SeaTunnel Web UI 节点", "No available SeaTunnel Web UI node found")})
		return
	}

	upstreamHost := strings.TrimSpace(targetNode.HostIP)
	if upstreamHost == "" {
		upstreamHost = strings.TrimSpace(targetNode.HostName)
	}
	if upstreamHost == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error_msg": locale.Pick(c.Request.Context(), "目标节点缺少主机地址，无法代理 Web UI", "Target node has no host address for Web UI proxy")})
		return
	}

	target, err := url.Parse("http://" + upstreamHost + ":" + strconv.Itoa(targetNode.APIPort))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error_msg": err.Error()})
		return
	}

	prefix := webUIProxyPrefix(c.Request.Header, clusterID)
	proxyPath := c.Param("proxyPath")
	if proxyPath == "" {
		proxyPath = "/"
	}

	proxy := httputil.NewSingleHostReverseProxy(target)
	originalDirector := proxy.Director
	proxy.Director = func(req *http.Request) {
		originalDirector(req)
		if proxyPath == "/" {
			req.URL.Path = "/"
		} else {
			req.URL.Path = proxyPath
		}
		req.URL.RawPath = req.URL.EscapedPath()
		req.Host = target.Host
		req.Header.Del("Accept-Encoding")
		req.Header.Set("X-Forwarded-Prefix", prefix)
		req.Header.Set("X-Forwarded-Host", c.Request.Host)
		if req.TLS != nil {
			req.Header.Set("X-Forwarded-Proto", "https")
		} else {
			req.Header.Set("X-Forwarded-Proto", "http")
		}
	}
	proxy.ModifyResponse = seaTunnelWebUIModifyResponse(prefix)
	proxy.ErrorHandler = func(rw http.ResponseWriter, req *http.Request, proxyErr error) {
		logger.WarnF(c.Request.Context(), "[Cluster] Web UI proxy failed: cluster=%d, target=%s, err=%v", clusterID, target.String(), proxyErr)
		rw.Header().Set("Content-Type", "application/json")
		rw.WriteHeader(http.StatusBadGateway)
		_, _ = rw.Write([]byte(`{"error_msg":"SeaTunnel Web UI 代理失败 / Failed to proxy SeaTunnel Web UI"}`))
	}

	proxy.ServeHTTP(c.Writer, c.Request)
}

func (h *Handler) CleanupIMAPStorage(c *gin.Context) {
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, CleanupRuntimeStorageResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的集群 ID", "Invalid cluster ID")})
		return
	}
	result, err := h.service.CleanupIMAPStorage(c.Request.Context(), uint(clusterID))
	if err != nil {
		c.JSON(http.StatusBadRequest, CleanupRuntimeStorageResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, CleanupRuntimeStorageResponse{Data: result})
}

// @Tags clusters
// @Accept json
// @Produce json
// @Param id path int true "集群ID"
// @Param request body PrecheckRequest true "预检查请求"
// @Success 200 {object} PrecheckNodeResponse
// @Router /api/v1/clusters/{id}/nodes/precheck [post]
func (h *Handler) PrecheckNode(c *gin.Context) {
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, PrecheckNodeResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的集群 ID", "Invalid cluster ID")})
		return
	}

	var req PrecheckRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, PrecheckNodeResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}

	result, err := h.service.PrecheckNode(c.Request.Context(), uint(clusterID), &req)
	if err != nil {
		statusCode := h.getStatusCodeForError(err)
		c.JSON(statusCode, PrecheckNodeResponse{ErrorMsg: err.Error()})
		return
	}

	logger.InfoF(c.Request.Context(), "[Cluster] 节点预检查完成: cluster_id=%d, host_id=%d, success=%v", clusterID, req.HostID, result.Success)
	c.JSON(http.StatusOK, PrecheckNodeResponse{Data: result})
}

func (h *Handler) getClusterNodeResourceName(c *gin.Context, clusterID, nodeID uint) string {
	clusterName, nodeDisplay := h.service.GetClusterNodeDisplayInfo(c.Request.Context(), clusterID, nodeID)
	if clusterName == "" {
		return ""
	}
	if nodeDisplay != "" {
		return clusterName + "（" + nodeDisplay + "）"
	}
	return clusterName
}

func (h *Handler) getClusterNameForAudit(ctx context.Context, clusterID uint) string {
	cluster, err := h.service.Get(ctx, clusterID)
	if err != nil || cluster == nil {
		return ""
	}
	return cluster.Name
}

func (h *Handler) getClusterEnvironmentForAudit(ctx context.Context, clusterID uint) string {
	if h == nil || h.auditRepo == nil || h.service == nil || h.service.repo == nil {
		return ""
	}
	cluster, err := h.service.repo.GetByID(ctx, clusterID, false)
	if err != nil || cluster == nil {
		return ""
	}
	return strings.TrimSpace(cluster.Environment)
}

func withClusterEnvironment(details audit.AuditDetails, env string) audit.AuditDetails {
	if details == nil {
		details = audit.AuditDetails{}
	}
	if trimmed := strings.TrimSpace(env); trimmed != "" {
		details["environment"] = trimmed
	}
	return details
}

func (h *Handler) getStatusCodeForError(err error) int {
	switch {
	case errors.Is(err, ErrClusterNotFound):
		return http.StatusNotFound
	case errors.Is(err, ErrClusterNameDuplicate):
		return http.StatusConflict
	case errors.Is(err, ErrClusterNameEmpty),
		errors.Is(err, environment.ErrInvalid),
		errors.Is(err, environment.ErrRequired),
		errors.Is(err, ErrInvalidDeploymentMode),
		errors.Is(err, ErrInvalidClusterScope),
		errors.Is(err, ErrInvalidNodeRole):
		return http.StatusBadRequest
	case errors.Is(err, ErrClusterHasRunningTask),
		errors.Is(err, ErrNodeStillRunning),
		errors.Is(err, ErrK8sClusterAlreadyAdopted):
		return http.StatusConflict
	case errors.Is(err, ErrNodeNotFound):
		return http.StatusNotFound
	case errors.Is(err, ErrNodeAlreadyExists):
		return http.StatusConflict
	case errors.Is(err, ErrRegistrySecretForbidden),
		errors.Is(err, k8s.ErrWorkloadDeleteForbidden):
		return http.StatusForbidden
	case errors.Is(err, audit.ErrMaskedSecretCannotBeRestored),
		errors.Is(err, ErrInvalidEncryptedSecretInput):
		return http.StatusBadRequest
	case errors.Is(err, ErrNodeAgentNotInstalled),
		errors.Is(err, ErrInvalidHazelcastPort),
		errors.Is(err, ErrInvalidAPIPort),
		errors.Is(err, ErrInvalidWorkerPort),
		errors.Is(err, ErrNodeBatchEntriesRequired),
		errors.Is(err, ErrInvalidNodeJVMOverride),
		errors.Is(err, ErrPrecheckFailed),
		errors.Is(err, javaruntime.ErrInvalidJavaHome),
		errors.Is(err, ErrK8sAdoptExternalURLRequired),
		errors.Is(err, ErrSeparatedClusterRequiresMasterAndWorker),
		errors.Is(err, ErrNotK8sAppTemplate),
		errors.Is(err, ErrK8sConfigMapReadOnly),
		errors.Is(err, ErrInvalidK8sConfigMapFileName),
		errors.Is(err, ErrInvalidK8sConfigMapContent),
		errors.Is(err, ErrInvalidNodeLogRequest):
		return http.StatusBadRequest
	default:
		return http.StatusInternalServerError
	}
}

func (h *Handler) StartNode(c *gin.Context) {
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, ClusterOperationResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的集群 ID", "Invalid cluster ID")})
		return
	}

	nodeID, err := strconv.ParseUint(c.Param("nodeId"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, ClusterOperationResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的节点 ID", "Invalid node ID")})
		return
	}

	result, err := h.service.StartNode(c.Request.Context(), uint(clusterID), uint(nodeID))
	if err != nil {
		statusCode := h.getStatusCodeForError(err)
		c.JSON(statusCode, ClusterOperationResponse{ErrorMsg: err.Error()})
		return
	}

	clusterName, nodeDisplay := h.service.GetClusterNodeDisplayInfo(c.Request.Context(), uint(clusterID), uint(nodeID))
	resourceName := clusterName
	if nodeDisplay != "" {
		resourceName = clusterName + "（" + nodeDisplay + "）"
	}
	resID := audit.UintID(uint(clusterID)) + "/" + audit.UintID(uint(nodeID))
	_ = audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
		"start_node", "cluster_node", resID, resourceName, withClusterEnvironment(audit.AuditDetails{"trigger": "manual"}, h.getClusterEnvironmentForAudit(c.Request.Context(), uint(clusterID))))
	logger.InfoF(c.Request.Context(), "[Cluster] 启动节点: cluster_id=%d, node_id=%d, success=%v", clusterID, nodeID, result.Success)
	c.JSON(http.StatusOK, ClusterOperationResponse{Data: result})
}

func (h *Handler) StopNode(c *gin.Context) {
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, ClusterOperationResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的集群 ID", "Invalid cluster ID")})
		return
	}

	nodeID, err := strconv.ParseUint(c.Param("nodeId"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, ClusterOperationResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的节点 ID", "Invalid node ID")})
		return
	}

	result, err := h.service.StopNode(c.Request.Context(), uint(clusterID), uint(nodeID))
	if err != nil {
		statusCode := h.getStatusCodeForError(err)
		c.JSON(statusCode, ClusterOperationResponse{ErrorMsg: err.Error()})
		return
	}

	clusterName, nodeDisplay := h.service.GetClusterNodeDisplayInfo(c.Request.Context(), uint(clusterID), uint(nodeID))
	resourceName := clusterName
	if nodeDisplay != "" {
		resourceName = clusterName + "（" + nodeDisplay + "）"
	}
	resID := audit.UintID(uint(clusterID)) + "/" + audit.UintID(uint(nodeID))
	_ = audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
		"stop_node", "cluster_node", resID, resourceName, withClusterEnvironment(audit.AuditDetails{"trigger": "manual"}, h.getClusterEnvironmentForAudit(c.Request.Context(), uint(clusterID))))
	logger.InfoF(c.Request.Context(), "[Cluster] 停止节点: cluster_id=%d, node_id=%d, success=%v", clusterID, nodeID, result.Success)
	h.notifyOperationExecuted(c.Request.Context(), h.buildNodeOperationEvent(
		c.Request.Context(),
		uint(clusterID),
		uint(nodeID),
		OperationStop,
		result,
		auth.GetUsernameFromContext(c),
	))
	c.JSON(http.StatusOK, ClusterOperationResponse{Data: result})
}

func (h *Handler) RestartNode(c *gin.Context) {
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, ClusterOperationResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的集群 ID", "Invalid cluster ID")})
		return
	}

	nodeID, err := strconv.ParseUint(c.Param("nodeId"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, ClusterOperationResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的节点 ID", "Invalid node ID")})
		return
	}

	accepted := &OperationResult{
		ClusterID: uint(clusterID),
		Operation: OperationRestart,
		Success:   true,
		Message:   locale.Pick(c.Request.Context(), "重启已受理", "restart accepted"),
	}

	h.notifyOperationExecuted(c.Request.Context(), h.buildNodeOperationEvent(
		c.Request.Context(),
		uint(clusterID),
		uint(nodeID),
		OperationRestart,
		accepted,
		auth.GetUsernameFromContext(c),
	))
	if h.service != nil {
		_ = h.service.ClearNodeProcessForRestart(c.Request.Context(), uint(nodeID))
	}

	bgCtx := context.WithoutCancel(c.Request.Context())
	userID := auth.GetUserIDFromContext(c)
	username := auth.GetUsernameFromContext(c)
	reqCopy := c.Request.Clone(bgCtx)
	go func() {
		result, err := h.service.RestartNode(bgCtx, uint(clusterID), uint(nodeID))
		if err != nil {
			logger.WarnF(bgCtx, "async RestartNode failed: cluster_id=%d, node_id=%d, err=%v", clusterID, nodeID, err)
			failResult := &OperationResult{
				ClusterID: uint(clusterID),
				Operation: OperationRestart,
				Success:   false,
				Message:   err.Error(),
			}
			h.notifyOperationExecuted(bgCtx, h.buildNodeOperationEvent(
				bgCtx, uint(clusterID), uint(nodeID), OperationRestart, failResult, username,
			))
			return
		}
		if result != nil && !result.Success {
			logger.WarnF(bgCtx, "async RestartNode unsuccessful: cluster_id=%d, node_id=%d, msg=%s", clusterID, nodeID, result.Message)
			h.notifyOperationExecuted(bgCtx, h.buildNodeOperationEvent(
				bgCtx, uint(clusterID), uint(nodeID), OperationRestart, result, username,
			))
			return
		}
		clusterName, nodeDisplay := h.service.GetClusterNodeDisplayInfo(bgCtx, uint(clusterID), uint(nodeID))
		resourceName := clusterName
		if nodeDisplay != "" {
			resourceName = clusterName + "（" + nodeDisplay + "）"
		}
		resID := audit.UintID(uint(clusterID)) + "/" + audit.UintID(uint(nodeID))
		_ = audit.RecordFromGinNoUser(h.auditRepo, reqCopy, userID, username,
			"restart_node", "cluster_node", resID, resourceName, withClusterEnvironment(audit.AuditDetails{"trigger": "manual"}, h.getClusterEnvironmentForAudit(bgCtx, uint(clusterID))))
		logger.InfoF(bgCtx, "[Cluster] 重启节点: cluster_id=%d, node_id=%d, success=%v", clusterID, nodeID, result.Success)
	}()

	c.JSON(http.StatusOK, ClusterOperationResponse{Data: accepted})
}

// @Tags clusters
func parseNodeLogsQueryRequest(c *gin.Context) (*GetNodeLogsRequest, error) {
	req := &GetNodeLogsRequest{
		Mode:      strings.ToLower(strings.TrimSpace(c.Query("mode"))),
		Filter:    c.Query("filter"),
		Date:      c.Query("date"),
		StartTime: c.Query("start_time"),
		EndTime:   c.Query("end_time"),
		Level:     c.Query("level"),
		File:      c.Query("file"),
	}
	if linesStr := strings.TrimSpace(c.Query("lines")); linesStr != "" {
		lines, err := strconv.Atoi(linesStr)
		if err != nil || lines <= 0 {
			return nil, fmt.Errorf("%w: lines must be a positive integer", ErrInvalidNodeLogRequest)
		}
		req.Lines = lines
	}
	if contextRaw := strings.TrimSpace(c.Query("context")); contextRaw != "" {
		contextLines, err := strconv.Atoi(contextRaw)
		if err != nil || contextLines < 0 {
			return nil, fmt.Errorf("%w: context must be a non-negative integer", ErrInvalidNodeLogRequest)
		}
		req.Context = contextLines
	}
	if regexRaw := strings.TrimSpace(c.Query("regex")); regexRaw != "" {
		switch strings.ToLower(regexRaw) {
		case "true", "1":
			req.Regex = true
		case "false", "0":
			req.Regex = false
		default:
			return nil, fmt.Errorf("%w: regex must be true or false", ErrInvalidNodeLogRequest)
		}
	}
	if err := validateNodeLogRequest(req); err != nil {
		return nil, err
	}
	return req, nil
}

// @Summary 跨节点搜索集群日志 / Search logs across cluster nodes
// @Tags clusters
// @Produce json
// @Param id path int true "集群 ID"
// @Param lines query int false "Log line count"
// @Param mode query string false "Read mode: tail, head, or all"
// @Param filter query string false "Log filter pattern"
// @Param date query string false "Rolling log date suffix"
// @Param start_time query string false "Start time in RFC3339 format"
// @Param end_time query string false "End time in RFC3339 format"
// @Param level query string false "Log level filter"
// @Param regex query bool false "Treat filter as a regular expression"
// @Param context query int false "Context lines around each match"
// @Param file query string false "Sibling log file name inside the node log directory"
// @Success 200 {object} map[string]interface{}
// @Router /api/v1/clusters/{id}/logs/search [get]
func (h *Handler) SearchClusterNodeLogs(c *gin.Context) {
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, GetNodeLogsResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的集群 ID", "Invalid cluster ID")})
		return
	}
	req, err := parseNodeLogsQueryRequest(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, GetNodeLogsResponse{ErrorMsg: audit.RedactText(err.Error())})
		return
	}
	data, err := h.service.SearchClusterNodeLogs(c.Request.Context(), uint(clusterID), req)
	resultStatus := "succeeded"
	if err != nil {
		resultStatus = "failed"
	}
	_ = audit.RecordFromGin(c, h.auditRepo, clusterAuditUserID(c), clusterAuditUsername(c),
		"cluster.logs.search", "cluster_logs", audit.UintID(uint(clusterID)), "", withClusterEnvironment(audit.AuditDetails{
			"risk_level":    "R0",
			"result_status": resultStatus,
			"client_type":   clusterAuditClientType(c),
			"mode":          req.Mode,
			"lines":         req.Lines,
			"file":          audit.RedactText(req.File),
			"start_time":    req.StartTime,
			"end_time":      req.EndTime,
			"level":         req.Level,
			"regex":         req.Regex,
			"context":       req.Context,
			"has_filter":    req.Filter != "",
		}, h.getClusterEnvironmentForAudit(c.Request.Context(), uint(clusterID))))
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), GetNodeLogsResponse{ErrorMsg: audit.RedactText(err.Error())})
		return
	}
	c.JSON(http.StatusOK, gin.H{"error_msg": "", "data": data})
}

type GetNodeLogsResponse struct {
	ErrorMsg string `json:"error_msg"`
	Data     *struct {
		Logs string `json:"logs"`
	} `json:"data"`
}

// @Summary 查询节点日志 / Get node logs
// @Tags clusters
// @Produce json
// @Param id path int true "集群 ID"
// @Param nodeId path int true "节点 ID"
// @Param lines query int false "Log line count"
// @Param mode query string false "Read mode: tail, head, or all"
// @Param filter query string false "Log filter pattern"
// @Param date query string false "Rolling log date suffix"
// @Param start_time query string false "Start time in RFC3339 format"
// @Param end_time query string false "End time in RFC3339 format"
// @Param level query string false "Log level filter"
// @Param regex query bool false "Treat filter as a regular expression"
// @Param context query int false "Context lines around each match"
// @Param file query string false "Sibling log file name inside the node log directory"
// @Success 200 {object} GetNodeLogsResponse
// @Router /api/v1/clusters/{id}/nodes/{nodeId}/logs [get]
func (h *Handler) GetNodeLogs(c *gin.Context) {
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, GetNodeLogsResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的集群 ID", "Invalid cluster ID")})
		return
	}

	nodeID, err := strconv.ParseUint(c.Param("nodeId"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, GetNodeLogsResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的节点 ID", "Invalid node ID")})
		return
	}

	req, err := parseNodeLogsQueryRequest(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, GetNodeLogsResponse{ErrorMsg: audit.RedactText(err.Error())})
		return
	}

	logs, err := h.service.GetNodeLogs(c.Request.Context(), uint(clusterID), uint(nodeID), req)
	resultStatus := "succeeded"
	if err != nil {
		resultStatus = "failed"
	}
	resID := audit.UintID(uint(clusterID)) + "/" + audit.UintID(uint(nodeID))
	_ = audit.RecordFromGin(c, h.auditRepo, clusterAuditUserID(c), clusterAuditUsername(c),
		"cluster.node.logs.read", "cluster_node_logs", resID, "", withClusterEnvironment(audit.AuditDetails{
			"risk_level":         "R0",
			"result_status":      resultStatus,
			"client_type":        clusterAuditClientType(c),
			"mode":               req.Mode,
			"lines":              req.Lines,
			"file":               audit.RedactText(req.File),
			"start_time":         req.StartTime,
			"end_time":           req.EndTime,
			"level":              req.Level,
			"regex":              req.Regex,
			"context":            req.Context,
			"has_filter":         req.Filter != "",
			"log_bytes_returned": len(logs),
		}, h.getClusterEnvironmentForAudit(c.Request.Context(), uint(clusterID))))
	if err != nil {
		statusCode := h.getStatusCodeForError(err)
		c.JSON(statusCode, GetNodeLogsResponse{ErrorMsg: audit.RedactText(err.Error())})
		return
	}

	c.JSON(http.StatusOK, GetNodeLogsResponse{Data: &struct {
		Logs string `json:"logs"`
	}{Logs: logs}})
}

func clusterAuditUserID(c *gin.Context) uint64 {
	if user := auth.GetUserFromContext(c); user != nil {
		return user.ID
	}
	return 0
}

func clusterAuditUsername(c *gin.Context) string {
	if user := auth.GetUserFromContext(c); user != nil {
		return user.Username
	}
	return ""
}

func clusterAuditClientType(c *gin.Context) string {
	if strings.EqualFold(strings.TrimSpace(c.GetHeader("X-STX-Client")), "cli") {
		return "cli"
	}
	if strings.TrimSpace(c.GetHeader("User-Agent")) == "" {
		return "api"
	}
	return "web"
}

// @Summary 下载节点日志 / Download cluster node logs
// @Tags clusters
// @Produce plain
// @Param id path int true "集群 ID / Cluster ID"
// @Param nodeId path int true "节点 ID / Node ID"
// @Success 200 {string} string
// @Router /api/v1/clusters/{id}/nodes/{nodeId}/logs/download [get]
func (h *Handler) DownloadNodeLogs(c *gin.Context) {
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, GetNodeLogsResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的集群 ID", "Invalid cluster ID")})
		return
	}

	nodeID, err := strconv.ParseUint(c.Param("nodeId"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, GetNodeLogsResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的节点 ID", "Invalid node ID")})
		return
	}

	req := &GetNodeLogsRequest{}
	if linesStr := c.Query("lines"); linesStr != "" {
		if lines, err := strconv.Atoi(linesStr); err == nil {
			req.Lines = lines
		}
	}
	req.Mode = strings.TrimSpace(c.Query("mode"))
	req.Filter = c.Query("filter")
	req.Date = c.Query("date")

	stream, err := h.service.OpenNodeLogsDownload(c.Request.Context(), uint(clusterID), uint(nodeID), req)
	if err != nil {
		statusCode := h.getStatusCodeForError(err)
		c.JSON(statusCode, GetNodeLogsResponse{ErrorMsg: err.Error()})
		return
	}
	defer stream.Close()

	filename := fmt.Sprintf("stx-cluster-%d-node-%d.log", clusterID, nodeID)
	c.Header("Content-Type", "text/plain; charset=utf-8")
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	c.Header("Cache-Control", "no-store")
	c.Header("X-STX-Log-Source", "agent-file")
	c.Status(http.StatusOK)
	_, _ = audit.StreamRedactedText(c.Writer, stream, k8s.MaxPodLogDownloadBytes)
}

type GetNodeJavaRuntimeResponse struct {
	ErrorMsg string           `json:"error_msg"`
	Data     *NodeJavaRuntime `json:"data"`
}

// @Summary 查询节点生效的 JDK / Get the node's effective JDK
// @Tags clusters
// @Produce json
// @Param id path int true "集群 ID / Cluster ID"
// @Param nodeId path int true "节点 ID / Node ID"
// @Success 200 {object} GetNodeJavaRuntimeResponse
// @Router /api/v1/clusters/{id}/nodes/{nodeId}/java-runtime [get]
func (h *Handler) GetNodeJavaRuntime(c *gin.Context) {
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, GetNodeJavaRuntimeResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的集群 ID", "Invalid cluster ID")})
		return
	}
	nodeID, err := strconv.ParseUint(c.Param("nodeId"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, GetNodeJavaRuntimeResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的节点 ID", "Invalid node ID")})
		return
	}
	runtimeInfo, err := h.service.GetNodeJavaRuntime(c.Request.Context(), uint(clusterID), uint(nodeID))
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), GetNodeJavaRuntimeResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, GetNodeJavaRuntimeResponse{Data: runtimeInfo})
}
