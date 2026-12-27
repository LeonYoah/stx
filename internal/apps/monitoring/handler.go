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
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	audit "github.com/LeonYoah/stx/internal/apps/audit"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/config"
	"github.com/LeonYoah/stx/internal/pkg/httpx"
	"github.com/LeonYoah/stx/internal/pkg/promquery"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type Handler struct {
	service          *Service
	executionService *executionapp.Service
	auditRepo        *audit.Repository
	resourceScans    *K8sResourceCollector
}

func (h *Handler) SetK8sResourceCollector(collector *K8sResourceCollector) {
	h.resourceScans = collector
}

func (h *Handler) SetWriteDependencies(executionService *executionapp.Service, auditRepo *audit.Repository) {
	h.executionService = executionService
	h.auditRepo = auditRepo
}

func NewHandler(service *Service) *Handler {
	return &Handler{service: service}
}

func (h *Handler) GetOverview(c *gin.Context) {
	data, err := h.service.GetOverview(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, Response{ErrorMsg: "Failed to get monitoring overview: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, Response{Data: data})
}

func (h *Handler) GetClusterOverview(c *gin.Context) {
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: "invalid cluster id"})
		return
	}

	data, err := h.service.GetClusterOverview(c.Request.Context(), uint(clusterID))
	if err != nil {
		c.JSON(http.StatusInternalServerError, Response{ErrorMsg: "Failed to get cluster monitoring overview: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, Response{Data: data})
}

func (h *Handler) GetClusterK8sResources(c *gin.Context) {
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: "invalid cluster id"})
		return
	}
	if h.resourceScans == nil {
		c.JSON(http.StatusOK, Response{Data: &K8sResourceSnapshot{ClusterID: uint(clusterID), Error: "collector unavailable"}})
		return
	}
	snapshot := h.resourceScans.SnapshotOrCollectLive(c.Request.Context(), uint(clusterID))
	if snapshot == nil {
		snapshot = &K8sResourceSnapshot{ClusterID: uint(clusterID), Error: "no sample collected yet"}
	}
	c.JSON(http.StatusOK, Response{Data: snapshot})
}

func (h *Handler) GetIntegrationStatus(c *gin.Context) {
	data, err := h.service.GetIntegrationStatus(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, Response{ErrorMsg: "Failed to get integration status: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, Response{Data: data})
}

func (h *Handler) ListNotifiableUsers(c *gin.Context) {
	data, err := h.service.ListNotifiableUsers(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, Response{ErrorMsg: "Failed to list notifiable users: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, Response{Data: data})
}

func (h *Handler) ListRemoteAlerts(c *gin.Context) {
	if !config.Config.Observability.Enabled {
		c.JSON(http.StatusServiceUnavailable, Response{ErrorMsg: "observability is disabled"})
		return
	}

	filter := &RemoteAlertFilter{}
	if clusterID := strings.TrimSpace(c.Query("cluster_id")); clusterID != "" {
		filter.ClusterID = clusterID
	}
	if status := strings.TrimSpace(c.Query("status")); status != "" {
		filter.Status = strings.ToLower(status)
	}
	if startTimeStr := strings.TrimSpace(c.Query("start_time")); startTimeStr != "" {
		startTime, err := time.Parse(time.RFC3339, startTimeStr)
		if err != nil {
			c.JSON(http.StatusBadRequest, Response{ErrorMsg: "invalid start_time, expected RFC3339"})
			return
		}
		filter.StartTime = &startTime
	}
	if endTimeStr := strings.TrimSpace(c.Query("end_time")); endTimeStr != "" {
		endTime, err := time.Parse(time.RFC3339, endTimeStr)
		if err != nil {
			c.JSON(http.StatusBadRequest, Response{ErrorMsg: "invalid end_time, expected RFC3339"})
			return
		}
		filter.EndTime = &endTime
	}
	if filter.StartTime != nil && filter.EndTime != nil && filter.StartTime.After(*filter.EndTime) {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: "start_time must be earlier than end_time"})
		return
	}
	if pageStr := strings.TrimSpace(c.Query("page")); pageStr != "" {
		page, err := strconv.Atoi(pageStr)
		if err != nil {
			c.JSON(http.StatusBadRequest, Response{ErrorMsg: "invalid page"})
			return
		}
		filter.Page = page
	}
	if pageSizeStr := strings.TrimSpace(c.Query("page_size")); pageSizeStr != "" {
		pageSize, err := strconv.Atoi(pageSizeStr)
		if err != nil {
			c.JSON(http.StatusBadRequest, Response{ErrorMsg: "invalid page_size"})
			return
		}
		filter.PageSize = pageSize
	}

	data, err := h.service.ListRemoteAlerts(c.Request.Context(), filter)
	if err != nil {
		c.JSON(http.StatusInternalServerError, Response{ErrorMsg: "Failed to list remote alerts: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, Response{Data: data})
}

func (h *Handler) GetClustersHealth(c *gin.Context) {
	if !config.Config.Observability.Enabled {
		c.JSON(http.StatusServiceUnavailable, Response{ErrorMsg: "observability is disabled"})
		return
	}

	data, err := h.service.GetClustersHealth(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, Response{ErrorMsg: "Failed to get clusters health: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, Response{Data: data})
}

func (h *Handler) GetPlatformHealth(c *gin.Context) {
	if !config.Config.Observability.Enabled {
		c.JSON(http.StatusServiceUnavailable, Response{ErrorMsg: "observability is disabled"})
		return
	}

	data, err := h.service.GetPlatformHealth(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, Response{ErrorMsg: "Failed to get platform health: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, Response{Data: data})
}

func (h *Handler) GetPlatformSnapshot(c *gin.Context) {
	window, err := promquery.ParseWindow(c.Query("start"), c.Query("end"), time.Now())
	if err != nil {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: err.Error()})
		return
	}
	data, err := h.service.GetPlatformSnapshotWithWindow(c.Request.Context(), c.Query("range"), window)
	if err != nil {
		if errors.Is(err, ErrInvalidPlatformWindow) {
			c.JSON(http.StatusBadRequest, Response{ErrorMsg: err.Error()})
			return
		}
		c.JSON(http.StatusInternalServerError, Response{ErrorMsg: "Failed to get platform snapshot: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, Response{Data: data})
}

func (h *Handler) ListNotificationChannels(c *gin.Context) {
	data, err := h.service.ListNotificationChannels(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, Response{ErrorMsg: "Failed to list notification channels: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, Response{Data: data})
}

func (h *Handler) CreateNotificationChannel(c *gin.Context) {
	if !requireProdAdmin(c, "仅管理员可创建通知渠道", "Only administrators can create notification channels") {
		return
	}
	var req UpsertNotificationChannelRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	if err := req.Validate(); err != nil {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: err.Error()})
		return
	}

	data, err := h.service.CreateNotificationChannel(c.Request.Context(), &req)
	if err != nil {
		c.JSON(notificationChannelUpsertStatusCode(err), Response{ErrorMsg: "Failed to create notification channel: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, Response{Data: data})
}

func (h *Handler) UpdateNotificationChannel(c *gin.Context) {
	if !requireProdAdmin(c, "仅管理员可修改通知渠道", "Only administrators can update notification channels") {
		return
	}
	channelID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: "invalid channel id"})
		return
	}

	var req UpsertNotificationChannelRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	if err := req.Validate(); err != nil {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: err.Error()})
		return
	}

	data, err := h.service.UpdateNotificationChannel(c.Request.Context(), uint(channelID), &req)
	if err != nil {
		c.JSON(notificationChannelUpsertStatusCode(err), Response{ErrorMsg: "Failed to update notification channel: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, Response{Data: data})
}

func notificationChannelUpsertStatusCode(err error) int {
	switch {
	case errors.Is(err, ErrInvalidNotificationChannel):
		return http.StatusBadRequest
	case errors.Is(err, gorm.ErrRecordNotFound), errors.Is(err, ErrNotificationChannelNotFound):
		return http.StatusNotFound
	default:
		return http.StatusInternalServerError
	}
}

func (h *Handler) DeleteNotificationChannel(c *gin.Context) {
	if !requireProdAdmin(c, "仅管理员可删除通知渠道", "Only administrators can delete notification channels") {
		return
	}
	channelID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: "invalid channel id"})
		return
	}

	if err := h.service.DeleteNotificationChannel(c.Request.Context(), uint(channelID)); err != nil {
		c.JSON(http.StatusInternalServerError, Response{ErrorMsg: "Failed to delete notification channel: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, Response{Data: gin.H{"id": channelID}})
}
