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

package plugin

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/LeonYoah/stx/internal/apps/audit"
	"github.com/LeonYoah/stx/internal/apps/auth"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/httpx"
	"github.com/LeonYoah/stx/internal/pkg/locale"
	"github.com/gin-gonic/gin"
)

type Handler struct {
	service   *Service
	auditRepo *audit.Repository
}

func NewHandler(service *Service, auditRepo *audit.Repository) *Handler {
	return &Handler{service: service, auditRepo: auditRepo}
}

func (h *Handler) pluginClusterAuditDetails(c *gin.Context, clusterID uint, details audit.AuditDetails) audit.AuditDetails {
	if details == nil {
		details = audit.AuditDetails{}
	}
	if h == nil || h.auditRepo == nil || h.service == nil || h.service.clusterGetter == nil {
		return details
	}
	type clusterEnvironmentGetter interface {
		GetClusterEnvironment(ctx context.Context, clusterID uint) (string, error)
	}
	if getter, ok := h.service.clusterGetter.(clusterEnvironmentGetter); ok {
		if env, err := getter.GetClusterEnvironment(c.Request.Context(), clusterID); err == nil {
			if trimmed := strings.TrimSpace(env); trimmed != "" {
				details["environment"] = trimmed
			}
		}
	}
	return details
}

type ListPluginsResponse struct {
	ErrorMsg string                    `json:"error_msg"`
	Data     *AvailablePluginsResponse `json:"data"`
}

// @Tags plugins
// @Produce json
// @Param version query string false "SeaTunnel 版本"
// @Param mirror query string false "镜像源 (apache/aliyun/huaweicloud)"
// @Success 200 {object} ListPluginsResponse
// @Router /api/v1/plugins [get]
func (h *Handler) ListAvailablePlugins(c *gin.Context) {
	version := c.Query("version")
	mirror := MirrorSource(c.Query("mirror"))

	result, err := h.service.ListAvailablePlugins(c.Request.Context(), version, mirror)
	if err != nil {
		c.JSON(http.StatusInternalServerError, ListPluginsResponse{ErrorMsg: err.Error()})
		return
	}

	c.JSON(http.StatusOK, ListPluginsResponse{Data: result})
}

type RefreshAvailablePluginsRequest struct {
	Version string       `json:"version"`
	Mirror  MirrorSource `json:"mirror"`
}

// @Tags plugins
// @Accept json
// @Produce json
// @Param request body RefreshAvailablePluginsRequest false "刷新参数"
// @Success 200 {object} ListPluginsResponse
// @Router /api/v1/plugins/refresh [post]
func (h *Handler) RefreshAvailablePlugins(c *gin.Context) {
	var req RefreshAvailablePluginsRequest
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		c.JSON(http.StatusBadRequest, ListPluginsResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的请求参数", "Invalid request payload")})
		return
	}

	result, err := h.service.ListAvailablePlugins(c.Request.Context(), req.Version, req.Mirror)
	if err != nil {
		c.JSON(http.StatusInternalServerError, ListPluginsResponse{ErrorMsg: err.Error()})
		return
	}

	if _, err := h.service.RefreshPlugins(c.Request.Context(), result.Version, req.Mirror); err != nil {
		c.JSON(http.StatusInternalServerError, ListPluginsResponse{ErrorMsg: err.Error()})
		return
	}

	refreshed, err := h.service.ListAvailablePlugins(c.Request.Context(), result.Version, req.Mirror)
	if err != nil {
		c.JSON(http.StatusInternalServerError, ListPluginsResponse{ErrorMsg: err.Error()})
		return
	}

	c.JSON(http.StatusOK, ListPluginsResponse{Data: refreshed})
}

type GetPluginInfoResponse struct {
	ErrorMsg string  `json:"error_msg"`
	Data     *Plugin `json:"data"`
}

// @Tags plugins
// @Produce json
// @Param name path string true "插件名称"
// @Param version query string false "SeaTunnel 版本"
// @Success 200 {object} GetPluginInfoResponse
// @Router /api/v1/plugins/{name} [get]
func (h *Handler) GetPluginInfo(c *gin.Context) {
	name := c.Param("name")
	if name == "" {
		c.JSON(http.StatusBadRequest, GetPluginInfoResponse{ErrorMsg: locale.Pick(c.Request.Context(), "插件名称不能为空", "Plugin name is required")})
		return
	}

	version := c.Query("version")

	plugin, err := h.service.GetPluginInfo(c.Request.Context(), name, version)
	if err != nil {
		c.JSON(http.StatusNotFound, GetPluginInfoResponse{ErrorMsg: err.Error()})
		return
	}

	c.JSON(http.StatusOK, GetPluginInfoResponse{Data: plugin})
}

type ListInstalledPluginsResponse struct {
	ErrorMsg string            `json:"error_msg"`
	Data     []InstalledPlugin `json:"data"`
}

// @Tags plugins
// @Produce json
// @Param id path int true "集群ID"
// @Success 200 {object} ListInstalledPluginsResponse
// @Router /api/v1/clusters/{id}/plugins [get]
func (h *Handler) ListInstalledPlugins(c *gin.Context) {
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, ListInstalledPluginsResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的集群 ID", "Invalid cluster ID")})
		return
	}

	plugins, err := h.service.ListVisibleInstalledPlugins(c.Request.Context(), uint(clusterID))
	if err != nil {
		c.JSON(http.StatusInternalServerError, ListInstalledPluginsResponse{ErrorMsg: err.Error()})
		return
	}

	c.JSON(http.StatusOK, ListInstalledPluginsResponse{Data: plugins})
}

type InstallPluginResponse struct {
	ErrorMsg string               `json:"error_msg"`
	Data     *PluginInstallStatus `json:"data"`
}

// @Tags plugins
// @Accept json
// @Produce json
// @Param id path int true "集群ID"
// @Param request body InstallPluginRequest true "安装请求"
// @Success 200 {object} InstallPluginResponse
// @Router /api/v1/clusters/{id}/plugins [post]
func (h *Handler) InstallPlugin(c *gin.Context) {
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, InstallPluginResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的集群 ID", "Invalid cluster ID")})
		return
	}

	var req InstallPluginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, InstallPluginResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}

	progress, err := h.service.StartInstallPluginAsync(c.Request.Context(), uint(clusterID), &req)
	if err != nil {
		c.JSON(http.StatusInternalServerError, InstallPluginResponse{ErrorMsg: err.Error()})
		return
	}

	resID := audit.UintID(uint(clusterID)) + "/" + req.PluginName
	_ = audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
		"install", "plugin", resID, req.PluginName, h.pluginClusterAuditDetails(c, uint(clusterID), audit.AuditDetails{"trigger": "manual", "async": true, "task_id": progress.TaskID}))
	logger.InfoF(c.Request.Context(), "[Plugin] async install task created: cluster=%d plugin=%s task=%s", clusterID, req.PluginName, progress.TaskID)
	c.JSON(http.StatusOK, InstallPluginResponse{Data: progress})
}

type UninstallPluginResponse struct {
	ErrorMsg string `json:"error_msg"`
	Data     any    `json:"data"`
}

// @Tags plugins
// @Produce json
// @Param id path int true "集群ID"
// @Param name path string true "插件名称"
// @Success 200 {object} UninstallPluginResponse
// @Router /api/v1/clusters/{id}/plugins/{name} [delete]
func (h *Handler) UninstallPlugin(c *gin.Context) {
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, UninstallPluginResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的集群 ID", "Invalid cluster ID")})
		return
	}

	pluginName := c.Param("name")
	if pluginName == "" {
		c.JSON(http.StatusBadRequest, UninstallPluginResponse{ErrorMsg: locale.Pick(c.Request.Context(), "插件名称不能为空", "Plugin name is required")})
		return
	}

	if err := h.service.UninstallPlugin(c.Request.Context(), uint(clusterID), pluginName); err != nil {
		c.JSON(http.StatusInternalServerError, UninstallPluginResponse{ErrorMsg: err.Error()})
		return
	}

	resID := audit.UintID(uint(clusterID)) + "/" + pluginName
	_ = audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
		"uninstall", "plugin", resID, pluginName, h.pluginClusterAuditDetails(c, uint(clusterID), audit.AuditDetails{"trigger": "manual"}))
	logger.InfoF(c.Request.Context(), "[Plugin] plugin uninstall succeeded: cluster=%d plugin=%s", clusterID, pluginName)
	c.JSON(http.StatusOK, UninstallPluginResponse{})
}

type EnableDisablePluginResponse struct {
	ErrorMsg string           `json:"error_msg"`
	Data     *InstalledPlugin `json:"data"`
}

// @Tags plugins
// @Produce json
// @Param id path int true "集群ID"
// @Param name path string true "插件名称"
// @Success 200 {object} EnableDisablePluginResponse
// @Router /api/v1/clusters/{id}/plugins/{name}/enable [put]
func (h *Handler) EnablePlugin(c *gin.Context) {
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, EnableDisablePluginResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的集群 ID", "Invalid cluster ID")})
		return
	}

	pluginName := c.Param("name")
	if pluginName == "" {
		c.JSON(http.StatusBadRequest, EnableDisablePluginResponse{ErrorMsg: locale.Pick(c.Request.Context(), "插件名称不能为空", "Plugin name is required")})
		return
	}

	plugin, err := h.service.EnablePlugin(c.Request.Context(), uint(clusterID), pluginName)
	if err != nil {
		c.JSON(http.StatusInternalServerError, EnableDisablePluginResponse{ErrorMsg: err.Error()})
		return
	}

	resID := audit.UintID(uint(clusterID)) + "/" + pluginName
	_ = audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
		"enable", "plugin", resID, pluginName, h.pluginClusterAuditDetails(c, uint(clusterID), audit.AuditDetails{"trigger": "manual"}))
	logger.InfoF(c.Request.Context(), "[Plugin] plugin enable succeeded: cluster=%d plugin=%s", clusterID, pluginName)
	c.JSON(http.StatusOK, EnableDisablePluginResponse{Data: plugin})
}

// @Tags plugins
// @Produce json
// @Param id path int true "集群ID"
// @Param name path string true "插件名称"
// @Success 200 {object} EnableDisablePluginResponse
// @Router /api/v1/clusters/{id}/plugins/{name}/disable [put]
func (h *Handler) DisablePlugin(c *gin.Context) {
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, EnableDisablePluginResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的集群 ID", "Invalid cluster ID")})
		return
	}

	pluginName := c.Param("name")
	if pluginName == "" {
		c.JSON(http.StatusBadRequest, EnableDisablePluginResponse{ErrorMsg: locale.Pick(c.Request.Context(), "插件名称不能为空", "Plugin name is required")})
		return
	}

	plugin, err := h.service.DisablePlugin(c.Request.Context(), uint(clusterID), pluginName)
	if err != nil {
		c.JSON(http.StatusInternalServerError, EnableDisablePluginResponse{ErrorMsg: err.Error()})
		return
	}

	resID := audit.UintID(uint(clusterID)) + "/" + pluginName
	_ = audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
		"disable", "plugin", resID, pluginName, h.pluginClusterAuditDetails(c, uint(clusterID), audit.AuditDetails{"trigger": "manual"}))
	logger.InfoF(c.Request.Context(), "[Plugin] plugin disable succeeded: cluster=%d plugin=%s", clusterID, pluginName)
	c.JSON(http.StatusOK, EnableDisablePluginResponse{Data: plugin})
}

type DownloadPluginRequest struct {
	Version     string       `json:"version" binding:"required"`
	Mirror      MirrorSource `json:"mirror,omitempty"`
	ProfileKeys []string     `json:"profile_keys,omitempty"`
}

type DownloadPluginResponse struct {
	ErrorMsg string            `json:"error_msg"`
	Data     *DownloadProgress `json:"data"`
}

// @Tags plugins
// @Accept json
// @Produce json
// @Param name path string true "插件名称"
// @Param request body DownloadPluginRequest true "下载请求"
// @Success 200 {object} DownloadPluginResponse
// @Router /api/v1/plugins/{name}/download [post]
func (h *Handler) DownloadPlugin(c *gin.Context) {
	name := c.Param("name")
	if name == "" {
		c.JSON(http.StatusBadRequest, DownloadPluginResponse{ErrorMsg: locale.Pick(c.Request.Context(), "插件名称不能为空", "Plugin name is required")})
		return
	}

	var req DownloadPluginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, DownloadPluginResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}

	progress, err := h.service.DownloadPlugin(c.Request.Context(), name, req.Version, req.Mirror, req.ProfileKeys)
	if err != nil {
		c.JSON(http.StatusInternalServerError, DownloadPluginResponse{ErrorMsg: err.Error()})
		return
	}

	_ = audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
		"download", "plugin", name+"/"+req.Version, name, audit.AuditDetails{"trigger": "manual"})
	logger.InfoF(c.Request.Context(), "[Plugin] plugin download started: plugin=%s version=%s", name, req.Version)
	c.JSON(http.StatusOK, DownloadPluginResponse{Data: progress})
}

type DownloadAllPluginsRequest struct {
	Version                string              `json:"version" binding:"required"`
	Mirror                 MirrorSource        `json:"mirror,omitempty"`
	SelectedPluginProfiles map[string][]string `json:"selected_plugin_profiles,omitempty"`
}

type DownloadAllPluginsResponse struct {
	ErrorMsg string                      `json:"error_msg"`
	Data     *DownloadAllPluginsProgress `json:"data"`
}

// @Tags plugins
// @Accept json
// @Produce json
// @Param request body DownloadAllPluginsRequest true "下载请求"
// @Success 200 {object} DownloadAllPluginsResponse
// @Router /api/v1/plugins/download-all [post]
func (h *Handler) DownloadAllPlugins(c *gin.Context) {
	var req DownloadAllPluginsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, DownloadAllPluginsResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}

	progress, err := h.service.DownloadAllPlugins(c.Request.Context(), req.Version, req.Mirror, req.SelectedPluginProfiles)
	if err != nil {
		c.JSON(http.StatusInternalServerError, DownloadAllPluginsResponse{ErrorMsg: err.Error()})
		return
	}

	_ = audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
		"download_all", "plugin", req.Version, "all", audit.AuditDetails{"trigger": "manual"})
	logger.InfoF(c.Request.Context(), "[Plugin] batch plugin download started: version=%s total=%d", req.Version, progress.Total)
	c.JSON(http.StatusOK, DownloadAllPluginsResponse{Data: progress})
}

type GetDownloadStatusResponse struct {
	ErrorMsg string            `json:"error_msg"`
	Data     *DownloadProgress `json:"data"`
}

// @Tags plugins
// @Produce json
// @Param name path string true "插件名称"
// @Param version query string true "版本号"
// @Success 200 {object} GetDownloadStatusResponse
// @Router /api/v1/plugins/{name}/download/status [get]
func (h *Handler) GetDownloadStatus(c *gin.Context) {
	name := c.Param("name")
	if name == "" {
		c.JSON(http.StatusBadRequest, GetDownloadStatusResponse{ErrorMsg: locale.Pick(c.Request.Context(), "插件名称不能为空", "Plugin name is required")})
		return
	}

	version := c.Query("version")
	if version == "" {
		c.JSON(http.StatusBadRequest, GetDownloadStatusResponse{ErrorMsg: locale.Pick(c.Request.Context(), "版本号不能为空", "Version is required")})
		return
	}

	profileKeys := c.QueryArray("profile_keys")
	progress := h.service.GetDownloadStatus(name, version, profileKeys)
	c.JSON(http.StatusOK, GetDownloadStatusResponse{Data: progress})
}

type ListLocalPluginsResponse struct {
	ErrorMsg string        `json:"error_msg"`
	Data     []LocalPlugin `json:"data"`
}

// @Tags plugins
// @Produce json
// @Success 200 {object} ListLocalPluginsResponse
// @Router /api/v1/plugins/local [get]
func (h *Handler) ListLocalPlugins(c *gin.Context) {
	plugins, err := h.service.ListLocalPlugins()
	if err != nil {
		c.JSON(http.StatusInternalServerError, ListLocalPluginsResponse{ErrorMsg: err.Error()})
		return
	}

	c.JSON(http.StatusOK, ListLocalPluginsResponse{Data: plugins})
}

type ListActiveDownloadsResponse struct {
	ErrorMsg string              `json:"error_msg"`
	Data     []*DownloadProgress `json:"data"`
}

// @Tags plugins
// @Produce json
// @Success 200 {object} ListActiveDownloadsResponse
// @Router /api/v1/plugins/downloads [get]
func (h *Handler) ListActiveDownloads(c *gin.Context) {
	downloads := h.service.ListActiveDownloads()
	c.JSON(http.StatusOK, ListActiveDownloadsResponse{Data: downloads})
}

type DeleteLocalPluginResponse struct {
	ErrorMsg string `json:"error_msg"`
	Data     any    `json:"data"`
}

// @Tags plugins
// @Produce json
// @Param name path string true "插件名称"
// @Param version query string true "版本号"
// @Success 200 {object} DeleteLocalPluginResponse
// @Router /api/v1/plugins/{name}/local [delete]
func (h *Handler) DeleteLocalPlugin(c *gin.Context) {
	name := c.Param("name")
	if name == "" {
		c.JSON(http.StatusBadRequest, DeleteLocalPluginResponse{ErrorMsg: locale.Pick(c.Request.Context(), "插件名称不能为空", "Plugin name is required")})
		return
	}

	version := c.Query("version")
	if version == "" {
		c.JSON(http.StatusBadRequest, DeleteLocalPluginResponse{ErrorMsg: locale.Pick(c.Request.Context(), "版本号不能为空", "Version is required")})
		return
	}

	if err := h.service.DeleteLocalPlugin(name, version); err != nil {
		c.JSON(http.StatusInternalServerError, DeleteLocalPluginResponse{ErrorMsg: err.Error()})
		return
	}

	_ = audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
		"delete_local", "plugin", name+"/"+version, name, audit.AuditDetails{"trigger": "manual"})
	logger.InfoF(c.Request.Context(), "[Plugin] local plugin deleted: plugin=%s version=%s", name, version)
	c.JSON(http.StatusOK, DeleteLocalPluginResponse{})
}

type GetInstallProgressResponse struct {
	ErrorMsg string               `json:"error_msg"`
	Data     *PluginInstallStatus `json:"data"`
}

// @Tags plugins
// @Produce json
// @Param id path int true "集群ID"
// @Param name path string true "插件名称"
// @Success 200 {object} GetInstallProgressResponse
// @Router /api/v1/clusters/{id}/plugins/{name}/progress [get]
func (h *Handler) GetInstallProgress(c *gin.Context) {
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, GetInstallProgressResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的集群 ID", "Invalid cluster ID")})
		return
	}

	pluginName := c.Param("name")
	if pluginName == "" {
		c.JSON(http.StatusBadRequest, GetInstallProgressResponse{ErrorMsg: locale.Pick(c.Request.Context(), "插件名称不能为空", "Plugin name is required")})
		return
	}

	progress := h.service.GetInstallProgress(uint(clusterID), pluginName)
	c.JSON(http.StatusOK, GetInstallProgressResponse{Data: progress})
}

type ListDependenciesResponse struct {
	ErrorMsg string                   `json:"error_msg"`
	Data     []PluginDependencyConfig `json:"data"`
}

// @Tags plugins
// @Produce json
// @Param name path string true "插件名称"
// @Success 200 {object} ListDependenciesResponse
// @Router /api/v1/plugins/{name}/dependencies [get]
func (h *Handler) ListDependencies(c *gin.Context) {
	name := c.Param("name")
	if name == "" {
		c.JSON(http.StatusBadRequest, ListDependenciesResponse{ErrorMsg: locale.Pick(c.Request.Context(), "插件名称不能为空", "Plugin name is required")})
		return
	}

	version := c.Query("version")
	deps, err := h.service.ListDependencies(c.Request.Context(), name, version)
	if err != nil {
		c.JSON(http.StatusInternalServerError, ListDependenciesResponse{ErrorMsg: err.Error()})
		return
	}

	c.JSON(http.StatusOK, ListDependenciesResponse{Data: deps})
}

type AddDependencyResponse struct {
	ErrorMsg string                  `json:"error_msg"`
	Data     *PluginDependencyConfig `json:"data"`
}

// @Tags plugins
// @Accept json
// @Produce json
// @Param name path string true "插件名称"
// @Param request body AddDependencyRequest true "添加依赖请求"
// @Success 200 {object} AddDependencyResponse
// @Router /api/v1/plugins/{name}/dependencies [post]
func (h *Handler) AddDependency(c *gin.Context) {
	name := c.Param("name")
	if name == "" {
		c.JSON(http.StatusBadRequest, AddDependencyResponse{ErrorMsg: locale.Pick(c.Request.Context(), "插件名称不能为空", "Plugin name is required")})
		return
	}

	var req AddDependencyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, AddDependencyResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	req.PluginName = name

	dep, err := h.service.AddDependency(c.Request.Context(), &req)
	if err != nil {
		c.JSON(http.StatusInternalServerError, AddDependencyResponse{ErrorMsg: err.Error()})
		return
	}

	_ = audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
		"add_dependency", "plugin", name, name, audit.AuditDetails{"trigger": "manual"})
	logger.InfoF(c.Request.Context(), "[Plugin] dependency added: plugin=%s dep=%s:%s", name, req.GroupID, req.ArtifactID)
	c.JSON(http.StatusOK, AddDependencyResponse{Data: dep})
}

func (h *Handler) UploadDependency(c *gin.Context) {
	name := c.Param("name")
	if name == "" {
		c.JSON(http.StatusBadRequest, AddDependencyResponse{ErrorMsg: locale.Pick(c.Request.Context(), "插件名称不能为空", "Plugin name is required")})
		return
	}
	file, err := c.FormFile("file")
	if err != nil {
		c.JSON(http.StatusBadRequest, AddDependencyResponse{ErrorMsg: locale.Pick(c.Request.Context(), "必须上传 jar 文件", "jar file is required")})
		return
	}
	req := &UploadDependencyRequest{
		PluginName:       name,
		SeatunnelVersion: c.PostForm("seatunnel_version"),
		GroupID:          c.PostForm("group_id"),
		ArtifactID:       c.PostForm("artifact_id"),
		Version:          c.PostForm("version"),
		TargetDir:        c.PostForm("target_dir"),
	}
	dep, err := h.service.UploadDependency(c.Request.Context(), req, file)
	if err != nil {
		c.JSON(http.StatusInternalServerError, AddDependencyResponse{ErrorMsg: err.Error()})
		return
	}
	_ = audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
		"upload_dependency", "plugin", name, name, audit.AuditDetails{"trigger": "manual", "artifact_id": dep.ArtifactID})
	logger.InfoF(c.Request.Context(), "[Plugin] custom dependency uploaded: plugin=%s dep=%s", name, dep.ArtifactID)
	c.JSON(http.StatusOK, AddDependencyResponse{Data: dep})
}

type DeleteDependencyResponse struct {
	ErrorMsg string `json:"error_msg"`
	Data     any    `json:"data"`
}

// @Tags plugins
// @Produce json
// @Param name path string true "插件名称"
// @Param depId path int true "依赖ID"
// @Success 200 {object} DeleteDependencyResponse
// @Router /api/v1/plugins/{name}/dependencies/{depId} [delete]
func (h *Handler) DeleteDependency(c *gin.Context) {
	name := c.Param("name")
	depID, err := strconv.ParseUint(c.Param("depId"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, DeleteDependencyResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的依赖 ID", "Invalid dependency ID")})
		return
	}

	if err := h.service.DeleteDependency(c.Request.Context(), uint(depID)); err != nil {
		c.JSON(http.StatusInternalServerError, DeleteDependencyResponse{ErrorMsg: err.Error()})
		return
	}

	_ = audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
		"delete_dependency", "plugin", name+"/"+strconv.FormatUint(depID, 10), name, audit.AuditDetails{"trigger": "manual"})
	logger.InfoF(c.Request.Context(), "[Plugin] dependency deleted: dependency_id=%d", depID)
	c.JSON(http.StatusOK, DeleteDependencyResponse{})
}

type DisableDependencyResponse struct {
	ErrorMsg string                   `json:"error_msg"`
	Data     *PluginDependencyDisable `json:"data"`
}

func (h *Handler) DisableDependency(c *gin.Context) {
	name := c.Param("name")
	if name == "" {
		c.JSON(http.StatusBadRequest, DisableDependencyResponse{ErrorMsg: locale.Pick(c.Request.Context(), "插件名称不能为空", "Plugin name is required")})
		return
	}
	var req DisableDependencyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, DisableDependencyResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	req.PluginName = name
	item, err := h.service.DisableDependency(c.Request.Context(), &req)
	if err != nil {
		c.JSON(http.StatusInternalServerError, DisableDependencyResponse{ErrorMsg: err.Error()})
		return
	}
	_ = audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
		"disable_official_dependency", "plugin", name, name, audit.AuditDetails{"artifact_id": req.ArtifactID, "version": req.Version})
	logger.InfoF(c.Request.Context(), "[Plugin] official dependency disabled: plugin=%s dep=%s:%s", name, req.GroupID, req.ArtifactID)
	c.JSON(http.StatusOK, DisableDependencyResponse{Data: item})
}

func (h *Handler) EnableDependency(c *gin.Context) {
	name := c.Param("name")
	disableID, err := strconv.ParseUint(c.Param("disableId"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, DeleteDependencyResponse{ErrorMsg: locale.Pick(c.Request.Context(), "无效的禁用依赖 ID", "Invalid disable ID")})
		return
	}
	if err := h.service.EnableDependency(c.Request.Context(), uint(disableID)); err != nil {
		c.JSON(http.StatusInternalServerError, DeleteDependencyResponse{ErrorMsg: err.Error()})
		return
	}
	_ = audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
		"enable_official_dependency", "plugin", name+"/"+strconv.FormatUint(disableID, 10), name, audit.AuditDetails{"trigger": "manual"})
	logger.InfoF(c.Request.Context(), "[Plugin] official dependency restored: disable_id=%d", disableID)
	c.JSON(http.StatusOK, DeleteDependencyResponse{})
}

type GetOfficialDependenciesResponse struct {
	ErrorMsg string                        `json:"error_msg"`
	Data     *OfficialDependenciesResponse `json:"data"`
}

type AnalyzeOfficialDependenciesRequest struct {
	Version      string `json:"version"`
	ProfileKey   string `json:"profile_key"`
	ForceRefresh bool   `json:"force_refresh"`
}

func (h *Handler) GetOfficialDependencies(c *gin.Context) {
	name := c.Param("name")
	if name == "" {
		c.JSON(http.StatusBadRequest, GetOfficialDependenciesResponse{ErrorMsg: locale.Pick(c.Request.Context(), "插件名称不能为空", "Plugin name is required")})
		return
	}
	version := c.Query("version")
	profileKey := c.Query("profile_key")
	data, err := h.service.GetOfficialDependencies(c.Request.Context(), name, version, profileKey)
	if err != nil {
		c.JSON(http.StatusInternalServerError, GetOfficialDependenciesResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, GetOfficialDependenciesResponse{Data: data})
}

func (h *Handler) AnalyzeOfficialDependencies(c *gin.Context) {
	name := c.Param("name")
	if name == "" {
		c.JSON(http.StatusBadRequest, GetOfficialDependenciesResponse{ErrorMsg: locale.Pick(c.Request.Context(), "插件名称不能为空", "Plugin name is required")})
		return
	}
	var req AnalyzeOfficialDependenciesRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, GetOfficialDependenciesResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	data, err := h.service.AnalyzeOfficialDependencies(c.Request.Context(), name, req.Version, req.ProfileKey, req.ForceRefresh)
	if err != nil {
		c.JSON(http.StatusInternalServerError, GetOfficialDependenciesResponse{ErrorMsg: err.Error()})
		return
	}
	_ = audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c),
		"analyze_official_dependency", "plugin", name, name, audit.AuditDetails{"trigger": "manual", "profile_key": req.ProfileKey, "version": req.Version})
	logger.InfoF(c.Request.Context(), "[Plugin] official dependency analysis completed: plugin=%s profile=%s version=%s", name, req.ProfileKey, req.Version)
	c.JSON(http.StatusOK, GetOfficialDependenciesResponse{Data: data})
}
