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

package monitor

import (
	"net/http"
	"strconv"
	"time"

	"github.com/LeonYoah/stx/internal/pkg/httpx"
	"github.com/LeonYoah/stx/internal/pkg/locale"
	"github.com/gin-gonic/gin"
)

type Handler struct {
	service *Service
}

func NewHandler(service *Service) *Handler {
	return &Handler{service: service}
}

// @Summary Get monitor configuration for a cluster
// @Description Get the monitoring configuration for a specific cluster
// @Tags Monitor
// @Accept json
// @Produce json
// @Param id path int true "Cluster ID"
// @Success 200 {object} MonitorConfig
// @Failure 400 {object} map[string]string
// @Failure 404 {object} map[string]string
// @Router /api/v1/clusters/{id}/monitor-config [get]
func (h *Handler) GetMonitorConfig(c *gin.Context) {
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error_msg": locale.Pick(c.Request.Context(), "无效的集群 ID", "invalid cluster id")})
		return
	}

	config, err := h.service.GetOrCreateConfig(c.Request.Context(), uint(clusterID))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error_msg": err.Error()})
		return
	}

	c.JSON(http.StatusOK, config)
}

// @Summary Update monitor configuration for a cluster
// @Description Update the monitoring configuration for a specific cluster
// @Tags Monitor
// @Accept json
// @Produce json
// @Param id path int true "Cluster ID"
// @Param config body UpdateMonitorConfigRequest true "Monitor config update"
// @Success 200 {object} MonitorConfig
// @Failure 400 {object} map[string]string
// @Failure 500 {object} map[string]string
// @Router /api/v1/clusters/{id}/monitor-config [put]
func (h *Handler) UpdateMonitorConfig(c *gin.Context) {
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error_msg": locale.Pick(c.Request.Context(), "无效的集群 ID", "invalid cluster id")})
		return
	}

	var req UpdateMonitorConfigRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error_msg": httpx.FormatBindError(c.Request.Context(), err)})
		return
	}

	config, err := h.service.UpdateConfig(c.Request.Context(), uint(clusterID), &req)
	if err != nil {
		if err == ErrKubernetesMonitorConfigUnsupported {
			c.JSON(http.StatusBadRequest, gin.H{"error_msg": locale.Pick(c.Request.Context(),
				"K8s 集群的进程自愈由 kubelet RestartPolicy 与 Liveness/Readiness Probe 原生托管，无需配置主机 Agent 自愈参数",
				"Process self-healing for Kubernetes clusters is natively managed by the kubelet RestartPolicy and Liveness/Readiness probes; host agent self-healing parameters are not applicable")})
			return
		}
		if err == ErrInvalidMonitorInterval || err == ErrInvalidRestartDelay ||
			err == ErrInvalidMaxRestarts || err == ErrInvalidTimeWindow ||
			err == ErrInvalidCooldownPeriod {
			c.JSON(http.StatusBadRequest, gin.H{"error_msg": err.Error()})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error_msg": err.Error()})
		return
	}

	c.JSON(http.StatusOK, config)
}

// @Summary List process events for a cluster
// @Description Get a list of process events for a specific cluster
// @Tags Monitor
// @Accept json
// @Produce json
// @Param id path int true "Cluster ID"
// @Param event_type query string false "Event type filter"
// @Param node_id query int false "Node ID filter"
// @Param start_time query string false "Start time (RFC3339)"
// @Param end_time query string false "End time (RFC3339)"
// @Param page query int false "Page number" default(1)
// @Param page_size query int false "Page size" default(20)
// @Success 200 {object} map[string]interface{}
// @Failure 400 {object} map[string]string
// @Failure 500 {object} map[string]string
// @Router /api/v1/clusters/{id}/events [get]
func (h *Handler) ListProcessEvents(c *gin.Context) {
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error_msg": locale.Pick(c.Request.Context(), "无效的集群 ID", "invalid cluster id")})
		return
	}

	filter := &ProcessEventFilter{
		ClusterID: uint(clusterID),
	}

	if eventType := c.Query("event_type"); eventType != "" {
		filter.EventType = ProcessEventType(eventType)
	}
	if nodeIDStr := c.Query("node_id"); nodeIDStr != "" {
		if nodeID, err := strconv.ParseUint(nodeIDStr, 10, 32); err == nil {
			filter.NodeID = uint(nodeID)
		}
	}
	if startTimeStr := c.Query("start_time"); startTimeStr != "" {
		if startTime, err := time.Parse(time.RFC3339, startTimeStr); err == nil {
			filter.StartTime = &startTime
		}
	}
	if endTimeStr := c.Query("end_time"); endTimeStr != "" {
		if endTime, err := time.Parse(time.RFC3339, endTimeStr); err == nil {
			filter.EndTime = &endTime
		}
	}
	if pageStr := c.Query("page"); pageStr != "" {
		if page, err := strconv.Atoi(pageStr); err == nil {
			filter.Page = page
		}
	}
	if pageSizeStr := c.Query("page_size"); pageSizeStr != "" {
		if pageSize, err := strconv.Atoi(pageSizeStr); err == nil {
			filter.PageSize = pageSize
		}
	}

	events, total, err := h.service.ListEvents(c.Request.Context(), filter)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error_msg": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"events":    events,
		"total":     total,
		"page":      filter.Page,
		"page_size": filter.PageSize,
	})
}

// @Summary Get event statistics for a cluster
// @Description Get event statistics for a specific cluster
// @Tags Monitor
// @Accept json
// @Produce json
// @Param id path int true "Cluster ID"
// @Param since query string false "Since time (RFC3339)"
// @Success 200 {object} map[string]int64
// @Failure 400 {object} map[string]string
// @Failure 500 {object} map[string]string
// @Router /api/v1/clusters/{id}/events/stats [get]
func (h *Handler) GetEventStats(c *gin.Context) {
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error_msg": locale.Pick(c.Request.Context(), "无效的集群 ID", "invalid cluster id")})
		return
	}

	var since *time.Time
	if sinceStr := c.Query("since"); sinceStr != "" {
		if t, err := time.Parse(time.RFC3339, sinceStr); err == nil {
			since = &t
		}
	}

	stats, err := h.service.GetEventStats(c.Request.Context(), uint(clusterID), since)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error_msg": err.Error()})
		return
	}

	c.JSON(http.StatusOK, stats)
}
