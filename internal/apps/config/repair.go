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

package config

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/pkg/locale"
	"github.com/LeonYoah/stx/internal/seatunnel/precheck"
	"github.com/gin-gonic/gin"
)

type NodeRepairer interface {
	RepairNodeConfig(context.Context, uint, uint, string) (bool, error)
}

func (h *Handler) SetRepairer(r NodeRepairer) { h.repairer = r }

type RepairRequest struct {
	NodeID uint   `json:"node_id"`
	File   string `json:"file"`
}

// @Summary 补齐物理机节点的必需配置
// @Tags Config
// @Accept json
// @Produce json
// @Param id path int true "Cluster ID"
// @Param body body RepairRequest true "Node and file kind"
// @Param Idempotency-Key header string true "Stable retry key"
// @Param X-STX-Confirm header string true "Explicit confirmation"
// @Param X-STX-Confirmation-ID header string false "One-time confirmation ID"
// @Success 200 {object} Response
// @Router /api/v1/clusters/{id}/configs/repair [post]
func (h *Handler) RepairNodeConfig(c *gin.Context) {
	ctx := c.Request.Context()
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	var req RepairRequest
	decoder := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 4096))
	decoder.DisallowUnknownFields()
	if err != nil || id == 0 || decoder.Decode(&req) != nil || decoder.Decode(new(any)) != io.EOF || req.NodeID == 0 || (req.File != precheck.Engine && req.File != precheck.Hazelcast) {
		c.JSON(http.StatusBadRequest, Response{ErrorMsg: locale.Pick(ctx, "请指定节点及配置类型。", "Specify a node and configuration type.")})
		return
	}
	if h.executionService == nil || h.repairer == nil || !executionapp.MetadataFromGin(c).Confirmed {
		c.JSON(http.StatusForbidden, Response{ErrorMsg: locale.Pick(ctx, "请明确确认本次配置修改。", "Explicit confirmation is required.")})
		return
	}
	item, existing, err := h.beginConfigWrite(c, "config.cluster.repair", strconv.FormatUint(id, 10), executionapp.RiskLevelR2, locale.Pick(ctx, "备份后启用所选文件的必需开关，可能开放 REST 服务。请检查网络访问权限并自行滚动重启。", "Backs up the selected file and enables required switches. Review REST network access before a manual rolling restart."), struct {
		ID      uint64
		Request RepairRequest
	}{id, req})
	if err != nil {
		executionapp.WriteError(c, err)
		return
	}
	if existing {
		h.writeExistingConfigWrite(c, item)
		return
	}
	changed, err := h.repairer.RepairNodeConfig(ctx, uint(id), req.NodeID, req.File)
	ref := "unchanged"
	if changed {
		ref = "updated"
	}
	h.finishConfigWrite(c, item, ref, err)
	if errors.Is(err, precheck.ErrInvalidVersion) {
		c.JSON(http.StatusConflict, Response{ErrorMsg: locale.Pick(ctx, "无法识别 SeaTunnel 集群版本。请核对版本后重试，未修改配置或创建备份。", "Cannot determine the SeaTunnel cluster version. Verify the version and retry. No configuration was changed or backed up.")})
		return
	}
	if err != nil {
		c.JSON(http.StatusConflict, Response{ErrorMsg: locale.Pick(ctx, "无法安全补齐。请检查 Agent 版本、运行节点、文件和备份权限，重新发现后再试。", "Cannot safely apply changes. Verify the Agent version, running node, file and backup permissions, then rediscover.")})
		return
	}
	writeRepairResult(c, changed)
}

func writeRepairResult(c *gin.Context, changed bool) {
	ctx := c.Request.Context()
	message := locale.Pick(ctx, "配置已满足要求，未写盘。", "Already configured. No files changed.")
	if changed {
		message = locale.Pick(ctx, "已备份并写盘。请自行滚动重启使配置生效。", "Backed up and written to disk. Perform a rolling restart to apply the changes.")
	}
	c.JSON(http.StatusOK, Response{Data: gin.H{"changed": changed, "rolling_restart_required": changed, "message": message}})
}
