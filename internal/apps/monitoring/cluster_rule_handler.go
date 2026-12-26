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

	"github.com/LeonYoah/stx/internal/pkg/httpx"
	"github.com/LeonYoah/stx/internal/pkg/locale"
	"github.com/gin-gonic/gin"
)

func (h *Handler) ListClusterRuleViews(c *gin.Context) {
	data, err := h.service.ListClusterRuleViews(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, Response{ErrorMsg: "Failed to list cluster rules: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, Response{Data: data})
}

func (h *Handler) GetClusterRuleView(c *gin.Context) {
	data, err := h.service.GetClusterRuleView(c.Request.Context(), c.Param("key"))
	if err != nil {
		c.JSON(clusterRuleErrorStatusCode(err), Response{ErrorMsg: "Failed to get cluster rule: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, Response{Data: data})
}

func (h *Handler) PutClusterRule(c *gin.Context) {
	if !requireProdAdmin(c, "仅管理员可修改全局告警规则", "Only administrators can modify global alert rules") {
		return
	}
	var req clusterRuleLayerRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	ctx := c.Request.Context()
	key := c.Param("key")
	if _, err := h.service.SaveClusterRuleConfig(ctx, key, req.toFields()); err != nil {
		c.JSON(clusterRuleErrorStatusCode(err), Response{ErrorMsg: "Failed to save cluster rule: " + err.Error()})
		return
	}
	data, err := h.service.GetClusterRuleView(ctx, key)
	if err != nil {
		c.JSON(clusterRuleErrorStatusCode(err), Response{ErrorMsg: "Failed to get cluster rule: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, Response{Data: data})
}

func (h *Handler) DeleteClusterRule(c *gin.Context) {
	if !requireProdAdmin(c, "仅管理员可重置全局告警规则", "Only administrators can delete global alert rule configs") {
		return
	}
	ctx := c.Request.Context()
	key := c.Param("key")
	if err := h.service.DeleteClusterRuleConfig(ctx, key); err != nil {
		c.JSON(clusterRuleErrorStatusCode(err), Response{ErrorMsg: "Failed to delete cluster rule config: " + err.Error()})
		return
	}
	data, err := h.service.GetClusterRuleView(ctx, key)
	if err != nil {
		c.JSON(clusterRuleErrorStatusCode(err), Response{ErrorMsg: "Failed to get cluster rule: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, Response{Data: data})
}

func (h *Handler) PutClusterRuleEnvironmentOverride(c *gin.Context) {
	env, err := parseRuleOverrideEnvironment(c.Param("env"))
	if err != nil {
		c.JSON(http.StatusBadRequest, Response{
			ErrorMsg: locale.Pick(c.Request.Context(),
				"environment 参数无效，仅支持 dev、test 或 prod",
				"invalid environment, expected dev, test or prod"),
		})
		return
	}
	setAuditEnvironment(c, env)
	if env == "prod" && !requireProdAdmin(c, "仅管理员可修改生产环境告警规则覆盖", "Only administrators can modify production alert rule overrides") {
		return
	}
	var req clusterRuleLayerRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	ctx := c.Request.Context()
	key := c.Param("key")
	if _, err := h.service.SaveClusterRuleEnvironmentOverride(ctx, key, env, req.toFields()); err != nil {
		c.JSON(clusterRuleErrorStatusCode(err), Response{ErrorMsg: "Failed to save cluster rule environment override: " + err.Error()})
		return
	}
	data, err := h.service.GetClusterRuleView(ctx, key)
	if err != nil {
		c.JSON(clusterRuleErrorStatusCode(err), Response{ErrorMsg: "Failed to get cluster rule: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, Response{Data: data})
}

func (h *Handler) DeleteClusterRuleEnvironmentOverride(c *gin.Context) {
	env, err := parseRuleOverrideEnvironment(c.Param("env"))
	if err != nil {
		c.JSON(http.StatusBadRequest, Response{
			ErrorMsg: locale.Pick(c.Request.Context(),
				"environment 参数无效，仅支持 dev、test 或 prod",
				"invalid environment, expected dev, test or prod"),
		})
		return
	}
	setAuditEnvironment(c, env)
	if env == "prod" && !requireProdAdmin(c, "仅管理员可删除生产环境告警规则覆盖", "Only administrators can delete production alert rule overrides") {
		return
	}
	ctx := c.Request.Context()
	key := c.Param("key")
	if err := h.service.DeleteClusterRuleEnvironmentOverride(ctx, key, env); err != nil {
		c.JSON(clusterRuleErrorStatusCode(err), Response{ErrorMsg: "Failed to delete cluster rule environment override: " + err.Error()})
		return
	}
	data, err := h.service.GetClusterRuleView(ctx, key)
	if err != nil {
		c.JSON(clusterRuleErrorStatusCode(err), Response{ErrorMsg: "Failed to get cluster rule: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, Response{Data: data})
}

func (h *Handler) PutClusterRuleOverride(c *gin.Context) {
	clusterID, err := strconv.ParseUint(c.Param("clusterId"), 10, 32)
	if err != nil || clusterID == 0 {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: "invalid cluster id"})
		return
	}
	ctx := c.Request.Context()
	clusterEnv, err := h.service.resolveClusterEnvironmentStrict(ctx, uint(clusterID))
	if err != nil {
		if errors.Is(err, ErrClusterRuleClusterNotFound) {
			c.JSON(http.StatusNotFound, Response{ErrorMsg: "Failed to save cluster rule override: " + err.Error()})
			return
		}
		c.JSON(http.StatusInternalServerError, Response{ErrorMsg: "Failed to resolve cluster environment: " + err.Error()})
		return
	}
	setAuditEnvironment(c, clusterEnv)
	if clusterEnv == "prod" && !requireProdAdmin(c, "仅管理员可修改生产集群告警规则例外", "Only administrators can modify alert rule overrides for production clusters") {
		return
	}
	var req clusterRuleLayerRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	key := c.Param("key")
	if _, err := h.service.SaveClusterRuleOverride(ctx, key, uint(clusterID), req.toFields()); err != nil {
		c.JSON(clusterRuleErrorStatusCode(err), Response{ErrorMsg: "Failed to save cluster rule override: " + err.Error()})
		return
	}
	data, err := h.service.GetClusterRuleView(ctx, key)
	if err != nil {
		c.JSON(clusterRuleErrorStatusCode(err), Response{ErrorMsg: "Failed to get cluster rule: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, Response{Data: data})
}

func (h *Handler) DeleteClusterRuleOverride(c *gin.Context) {
	clusterID, err := strconv.ParseUint(c.Param("clusterId"), 10, 32)
	if err != nil || clusterID == 0 {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: "invalid cluster id"})
		return
	}
	ctx := c.Request.Context()
	clusterEnv, err := h.service.resolveClusterEnvironmentStrict(ctx, uint(clusterID))
	if err != nil {
		if errors.Is(err, ErrClusterRuleClusterNotFound) {
			if !requireProdAdmin(c, "仅管理员可删除不存在集群的告警规则例外", "Only administrators can delete alert rule overrides for missing clusters") {
				return
			}
		} else {
			c.JSON(http.StatusInternalServerError, Response{ErrorMsg: "Failed to resolve cluster environment: " + err.Error()})
			return
		}
	} else {
		setAuditEnvironment(c, clusterEnv)
		if clusterEnv == "prod" && !requireProdAdmin(c, "仅管理员可删除生产集群告警规则例外", "Only administrators can delete alert rule overrides for production clusters") {
			return
		}
	}
	key := c.Param("key")
	if err := h.service.DeleteClusterRuleOverride(ctx, key, uint(clusterID)); err != nil {
		c.JSON(clusterRuleErrorStatusCode(err), Response{ErrorMsg: "Failed to delete cluster rule override: " + err.Error()})
		return
	}
	data, err := h.service.GetClusterRuleView(ctx, key)
	if err != nil {
		c.JSON(clusterRuleErrorStatusCode(err), Response{ErrorMsg: "Failed to get cluster rule: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, Response{Data: data})
}

func (h *Handler) GetAlertNotificationDefaults(c *gin.Context) {
	data, err := h.service.GetAlertNotificationDefaultsView(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, Response{ErrorMsg: "Failed to get alert notification defaults: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, Response{Data: data})
}

func (h *Handler) PutAlertNotificationDefaults(c *gin.Context) {
	if !requireProdAdmin(c, "仅管理员可修改默认告警通知配置", "Only administrators can modify default alert notification settings") {
		return
	}
	var req alertNotificationDefaultsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	var channelIDs []uint
	var receiverUserIDs []uint64
	cooldownMinutes := 0
	sendRecovery := true
	if req.ChannelIDs != nil {
		channelIDs = *req.ChannelIDs
	}
	if req.ReceiverUserIDs != nil {
		receiverUserIDs = *req.ReceiverUserIDs
	}
	if req.CooldownMinutes != nil {
		cooldownMinutes = *req.CooldownMinutes
	}
	if req.SendRecovery != nil {
		sendRecovery = *req.SendRecovery
	}
	if cooldownMinutes < 0 {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: "cooldown_minutes must not be negative"})
		return
	}
	ctx := c.Request.Context()
	if _, err := h.service.SaveAlertNotificationDefaults(ctx, channelIDs, receiverUserIDs, cooldownMinutes, sendRecovery); err != nil {
		c.JSON(clusterRuleErrorStatusCode(err), Response{ErrorMsg: "Failed to save alert notification defaults: " + err.Error()})
		return
	}
	data, err := h.service.GetAlertNotificationDefaultsView(ctx)
	if err != nil {
		c.JSON(http.StatusInternalServerError, Response{ErrorMsg: "Failed to get alert notification defaults: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, Response{Data: data})
}

func clusterRuleErrorStatusCode(err error) int {
	switch {
	case errors.Is(err, ErrClusterRuleNotFound),
		errors.Is(err, ErrClusterRuleClusterNotFound):
		return http.StatusNotFound
	case errors.Is(err, ErrClusterRuleInvalidSeverity),
		errors.Is(err, ErrClusterRuleInvalidNotifyMode),
		errors.Is(err, ErrClusterRuleInvalidThreshold),
		errors.Is(err, ErrClusterRuleInvalidFor),
		errors.Is(err, ErrClusterRuleInvalidEnvironment),
		errors.Is(err, ErrInvalidMonitoringEnvironment),
		errors.Is(err, ErrClusterRuleUnsupportedField),
		errors.Is(err, ErrClusterRuleChannelDisabled),
		errors.Is(err, ErrClusterRuleEmailRecipientMissing),
		errors.Is(err, ErrClusterRuleCriticalChannelRequired),
		errors.Is(err, ErrAlertPolicyNotificationChannelNotFound),
		errors.Is(err, ErrAlertPolicyReceiverUserNotFound):
		return http.StatusBadRequest
	default:
		if strings.Contains(err.Error(), "cluster id is required") {
			return http.StatusBadRequest
		}
		return http.StatusInternalServerError
	}
}
