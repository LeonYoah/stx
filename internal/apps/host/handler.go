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

package host

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/LeonYoah/stx/internal/apps/audit"
	"github.com/LeonYoah/stx/internal/apps/auth"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/environment"
	"github.com/LeonYoah/stx/internal/pkg/httpx"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/LeonYoah/stx/internal/pkg/locale"
	"github.com/gin-gonic/gin"
)

type Handler struct {
	service          *Service
	auditRepo        *audit.Repository
	executionService *executionapp.Service
	k8sManager       *k8s.ClientManager
	adoptedLookup    AdoptedK8sWorkloadLookup
}

func NewHandler(service *Service, auditRepo *audit.Repository) *Handler {
	return &Handler{service: service, auditRepo: auditRepo}
}

type ListHostsRequest struct {
	Current     int         `json:"current" form:"current" binding:"min=1"`
	Size        int         `json:"size" form:"size" binding:"min=1,max=100"`
	Name        string      `json:"name" form:"name"`
	HostType    HostType    `json:"host_type" form:"host_type"`
	Environment *string     `json:"environment" form:"environment"`
	IPAddress   string      `json:"ip_address" form:"ip_address"`
	Status      HostStatus  `json:"status" form:"status"`
	AgentStatus AgentStatus `json:"agent_status" form:"agent_status"`
	IsOnline    *bool       `json:"is_online" form:"is_online"`
}

type ListHostsResponse struct {
	ErrorMsg string `json:"error_msg"`
	Data     *struct {
		Total int64       `json:"total"`
		Hosts []*HostInfo `json:"hosts"`
	} `json:"data"`
}

type CreateHostResponse struct {
	ErrorMsg string    `json:"error_msg"`
	Data     *HostInfo `json:"data"`
}

type GetHostResponse struct {
	ErrorMsg string    `json:"error_msg"`
	Data     *HostInfo `json:"data"`
}

type UpdateHostResponse struct {
	ErrorMsg string    `json:"error_msg"`
	Data     *HostInfo `json:"data"`
}

type DeleteHostResponse struct {
	ErrorMsg string `json:"error_msg"`
	Data     any    `json:"data"`
}

type GetInstallCommandResponse struct {
	ErrorMsg string `json:"error_msg"`
	Data     *struct {
		Command  string               `json:"command"`
		Endpoint *AgentEndpointStatus `json:"endpoint,omitempty"`
	} `json:"data"`
}

type AgentEndpointResponse struct {
	ErrorMsg string               `json:"error_msg"`
	Data     *AgentEndpointStatus `json:"data"`
}

// @Tags hosts
// @Accept json
// @Produce json
// @Param request body CreateHostRequest true "创建主机请求"
// @Success 200 {object} CreateHostResponse
// @Router /api/v1/hosts [post]
func (h *Handler) CreateHost(c *gin.Context) {
	var req CreateHostRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, CreateHostResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	if !h.checkCreateEnvironmentAdmin(c, req.Environment) {
		return
	}

	host, err := h.service.Create(c.Request.Context(), &req)
	if err != nil {
		statusCode := h.getStatusCodeForError(err)
		c.JSON(statusCode, CreateHostResponse{ErrorMsg: err.Error()})
		return
	}

	_ = audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
		"create", "host", audit.UintID(host.ID), host.Name, hostWriteAuditDetails("host.create", host.Environment))
	logger.InfoF(c.Request.Context(), "[Host] 创建主机成功: %s (type: %s)", host.Name, host.HostType)
	c.JSON(http.StatusOK, CreateHostResponse{Data: host.ToHostInfo(h.service.GetHeartbeatTimeout(), h.service.GetProcessStartedAt())})
}

// @Tags hosts
// @Param request query ListHostsRequest true "查询参数"
// @Produce json
// @Param environment query string false "主机环境，空值筛选未设置，省略则不限"
// @Success 200 {object} ListHostsResponse
// @Router /api/v1/hosts [get]
func (h *Handler) ListHosts(c *gin.Context) {
	req := &ListHostsRequest{Current: 1, Size: 20}
	if err := c.ShouldBindQuery(req); err != nil {
		c.JSON(http.StatusBadRequest, ListHostsResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}

	filter := &HostFilter{
		Name:        req.Name,
		HostType:    req.HostType,
		Environment: req.Environment,
		IPAddress:   req.IPAddress,
		Status:      req.Status,
		AgentStatus: req.AgentStatus,
		IsOnline:    req.IsOnline,
		Page:        req.Current,
		PageSize:    req.Size,
	}

	hosts, total, err := h.service.ListWithInfo(c.Request.Context(), filter)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), ListHostsResponse{ErrorMsg: err.Error()})
		return
	}

	c.JSON(http.StatusOK, ListHostsResponse{
		Data: &struct {
			Total int64       `json:"total"`
			Hosts []*HostInfo `json:"hosts"`
		}{
			Total: total,
			Hosts: hosts,
		},
	})
}

// @Tags hosts
// @Produce json
// @Param id path int true "主机ID"
// @Success 200 {object} GetHostResponse
// @Router /api/v1/hosts/{id} [get]
func (h *Handler) GetHost(c *gin.Context) {
	hostID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, GetHostResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的主机 ID", "Invalid host ID")})
		return
	}

	host, err := h.service.Get(c.Request.Context(), uint(hostID))
	if err != nil {
		statusCode := h.getStatusCodeForError(err)
		c.JSON(statusCode, GetHostResponse{ErrorMsg: err.Error()})
		return
	}

	c.JSON(http.StatusOK, GetHostResponse{Data: host.ToHostInfo(h.service.GetHeartbeatTimeout(), h.service.GetProcessStartedAt())})
}

// @Tags hosts
// @Accept json
// @Produce json
// @Param id path int true "主机ID"
// @Param request body UpdateHostRequest true "更新主机请求"
// @Success 200 {object} UpdateHostResponse
// @Router /api/v1/hosts/{id} [put]
func (h *Handler) UpdateHost(c *gin.Context) {
	hostID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, UpdateHostResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的主机 ID", "Invalid host ID")})
		return
	}

	var req UpdateHostRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, UpdateHostResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	if !h.checkUpdateEnvironmentAdmin(c, uint(hostID), req.Environment) {
		return
	}

	host, err := h.service.Update(c.Request.Context(), uint(hostID), &req)
	if err != nil {
		statusCode := h.getStatusCodeForError(err)
		c.JSON(statusCode, UpdateHostResponse{ErrorMsg: err.Error()})
		return
	}

	_ = audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
		"update", "host", audit.UintID(host.ID), host.Name, hostWriteAuditDetails("host.update", host.Environment))
	logger.InfoF(c.Request.Context(), "[Host] 更新主机成功: %s", host.Name)
	c.JSON(http.StatusOK, UpdateHostResponse{Data: host.ToHostInfo(h.service.GetHeartbeatTimeout(), h.service.GetProcessStartedAt())})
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
		c.JSON(http.StatusForbidden, CreateHostResponse{
			ErrorMsg: locale.Pick(c.Request.Context(),
				"仅管理员可将主机环境设为 prod",
				"Only administrators can set host environment to prod"),
		})
		return false
	}
	return true
}

func (h *Handler) checkUpdateEnvironmentAdmin(c *gin.Context, hostID uint, reqEnv *string) bool {
	if h.service == nil || h.service.repo == nil {
		return true
	}
	existing, err := h.service.repo.GetByID(c.Request.Context(), hostID)
	if err != nil {
		return true
	}
	curEnv := strings.TrimSpace(existing.Environment)
	if parsed, parseErr := environment.Parse(curEnv); parseErr == nil {
		curEnv = parsed
	}
	if curEnv == "prod" && !environment.CanManageProdEnv(isAdminUser(c)) {
		c.JSON(http.StatusForbidden, UpdateHostResponse{
			ErrorMsg: locale.Pick(c.Request.Context(),
				"仅管理员可修改生产环境主机",
				"Only administrators can modify production hosts"),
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
		c.JSON(http.StatusForbidden, UpdateHostResponse{
			ErrorMsg: locale.Pick(c.Request.Context(),
				"仅管理员可修改或清空主机环境",
				"Only administrators can change or clear host environment"),
		})
		return false
	}
	return true
}

func (h *Handler) checkDeleteHostAdmin(c *gin.Context, hostID uint) bool {
	if h.service == nil || h.service.repo == nil {
		return true
	}
	existing, err := h.service.repo.GetByID(c.Request.Context(), hostID)
	if err != nil {
		return true
	}
	curEnv := strings.TrimSpace(existing.Environment)
	if parsed, parseErr := environment.Parse(curEnv); parseErr == nil {
		curEnv = parsed
	}
	if curEnv == "prod" && !environment.CanManageProdEnv(isAdminUser(c)) {
		c.JSON(http.StatusForbidden, DeleteHostResponse{
			ErrorMsg: locale.Pick(c.Request.Context(),
				"仅管理员可删除生产环境主机",
				"Only administrators can delete production hosts"),
		})
		return false
	}
	return true
}

func hostWriteAuditDetails(operationID, env string) audit.AuditDetails {
	return hostAuditDetails(operationID, env, "R1")
}

func hostAuditDetails(operationID, env, riskLevel string) audit.AuditDetails {
	return audit.AuditDetails{
		"trigger": "manual", "operation_id": operationID, "environment": env,
		"risk_level": riskLevel, "result_status": "succeeded",
	}
}

// @Tags hosts
// @Produce json
// @Param id path int true "主机ID"
// @Success 200 {object} DeleteHostResponse
// @Router /api/v1/hosts/{id} [delete]
func (h *Handler) DeleteHost(c *gin.Context) {
	hostID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, DeleteHostResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的主机 ID", "Invalid host ID")})
		return
	}

	if !h.checkDeleteHostAdmin(c, uint(hostID)) {
		return
	}

	requestHash, err := hostDeleteRequestHash(hostID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, DeleteHostResponse{ErrorMsg: err.Error()})
		return
	}
	item, existing, beginErr := h.beginDeleteWrite(c, hostModuleRef(hostID), requestHash)
	if beginErr != nil {
		executionapp.WriteError(c, beginErr)
		return
	}
	if existing {
		h.writeExistingDelete(c, item, func() { c.JSON(http.StatusOK, DeleteHostResponse{}) })
		return
	}

	host, err := h.service.Get(c.Request.Context(), uint(hostID))
	if err != nil {
		h.finishDeleteWrite(c, item, "", err)
		statusCode := h.getStatusCodeForError(err)
		c.JSON(statusCode, DeleteHostResponse{ErrorMsg: err.Error()})
		return
	}

	if err := h.service.Delete(c.Request.Context(), uint(hostID)); err != nil {
		h.finishDeleteWrite(c, item, "", err)
		statusCode := h.getStatusCodeForError(err)

		if errors.Is(err, ErrHostHasCluster) || errors.Is(err, ErrHostHasRunningNode) {
			clusters, _ := h.service.GetAssociatedClusters(c.Request.Context(), uint(hostID))
			c.JSON(statusCode, DeleteHostResponse{
				ErrorMsg: err.Error(),
				Data:     clusters,
			})
			return
		}
		c.JSON(statusCode, DeleteHostResponse{ErrorMsg: err.Error()})
		return
	}

	resultRef := hostModuleRef(hostID)
	h.finishDeleteWrite(c, item, resultRef, nil)
	_ = audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
		"delete", "host", audit.UintID(uint(hostID)), host.Name, hostAuditDetails(hostDeleteOperationID, host.Environment, string(executionapp.RiskLevelR2)))
	logger.InfoF(c.Request.Context(), "[Host] 删除主机成功: %s", host.Name)
	c.JSON(http.StatusOK, DeleteHostResponse{})
}

// @Tags hosts
// @Produce json
// @Param id path int true "主机ID"
// @Success 200 {object} GetInstallCommandResponse
// @Router /api/v1/hosts/{id}/install-command [get]
func (h *Handler) GetInstallCommand(c *gin.Context) {
	hostID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, GetInstallCommandResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的主机 ID", "Invalid host ID")})
		return
	}

	command, endpoint, err := h.service.GetInstallCommandWithEndpoint(
		c.Request.Context(),
		uint(hostID),
		extractRequestOriginFromHTTP(c.Request),
	)
	if err != nil {
		statusCode := h.getStatusCodeForError(err)
		c.JSON(statusCode, GetInstallCommandResponse{ErrorMsg: err.Error()})
		return
	}

	c.JSON(http.StatusOK, GetInstallCommandResponse{
		Data: &struct {
			Command  string               `json:"command"`
			Endpoint *AgentEndpointStatus `json:"endpoint,omitempty"`
		}{
			Command:  command,
			Endpoint: endpoint,
		},
	})
}

// @Tags hosts
// @Produce json
// @Success 200 {object} AgentEndpointResponse
// @Router /api/v1/hosts/agent-endpoint [get]
func (h *Handler) GetAgentEndpoint(c *gin.Context) {
	status := h.service.ResolveAgentEndpoint(c.Request.Context(), extractRequestOriginFromHTTP(c.Request))
	c.JSON(http.StatusOK, AgentEndpointResponse{Data: status})
}

// @Tags hosts
// @Accept json
// @Produce json
// @Param request body UpdateAgentEndpointRequest true "Agent 接入地址覆盖配置"
// @Success 200 {object} AgentEndpointResponse
// @Router /api/v1/hosts/agent-endpoint [put]
func (h *Handler) UpdateAgentEndpoint(c *gin.Context) {
	var req UpdateAgentEndpointRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, AgentEndpointResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	userID := auth.GetUserIDFromContext(c)
	status, err := h.service.UpdateAgentEndpoint(
		c.Request.Context(),
		&req,
		uint(userID),
		extractRequestOriginFromHTTP(c.Request),
	)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), AgentEndpointResponse{ErrorMsg: err.Error()})
		return
	}
	_ = audit.RecordFromGin(c, h.auditRepo, userID, auth.GetUsernameFromContext(c),
		"update", "agent_endpoint", "default", "agent-endpoint", audit.AuditDetails{
			"external_url": status.OverrideHTTPURL,
			"grpc_addr":    status.OverrideGRPCAddr,
		})
	c.JSON(http.StatusOK, AgentEndpointResponse{Data: status})
}

func (h *Handler) getStatusCodeForError(err error) int {
	switch {
	case errors.Is(err, ErrHostNotFound):
		return http.StatusNotFound
	case errors.Is(err, ErrHostNameDuplicate):
		return http.StatusConflict
	case errors.Is(err, ErrHostIPDuplicate):
		return http.StatusConflict
	case errors.Is(err, ErrHostIPInvalid),
		errors.Is(err, ErrHostNameEmpty),
		errors.Is(err, ErrHostTypeInvalid),
		errors.Is(err, environment.ErrInvalid),
		errors.Is(err, environment.ErrRequired),
		errors.Is(err, ErrDockerAPIURLInvalid),
		errors.Is(err, ErrK8sAPIURLInvalid),
		errors.Is(err, ErrK8sCredentialsRequired),
		errors.Is(err, ErrK8sAuthModeInvalid),
		errors.Is(err, ErrK8sAccessModeInvalid),
		errors.Is(err, ErrK8sKubeconfigInvalid),
		errors.Is(err, ErrAgentEndpointInvalid):
		return http.StatusBadRequest
	case errors.Is(err, ErrHostHasCluster),
		errors.Is(err, ErrHostHasRunningNode):
		return http.StatusConflict
	default:
		return http.StatusInternalServerError
	}
}
