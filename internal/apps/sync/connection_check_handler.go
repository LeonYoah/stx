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
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
)

type AnalysisResponse struct {
	ErrorMsg string            `json:"error_msg"`
	Data     *AnalysisSnapshot `json:"data"`
}

// StartTaskConnectionTest godoc
// @Summary 启动同步任务后台连接测试
// @Tags Sync
// @Accept json
// @Produce json
// @Param id path int true "任务 ID"
// @Param request body TaskActionRequest false "草稿内容"
// @Success 200 {object} AnalysisResponse
// @Failure 400 {object} AnalysisResponse
// @Failure 403 {object} AnalysisResponse
// @Failure 404 {object} AnalysisResponse
// @Router /api/v1/sync/tasks/{id}/connection-tests [post]
func (h *Handler) StartTaskConnectionTest(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		c.JSON(http.StatusBadRequest, AnalysisResponse{ErrorMsg: "invalid task id"})
		return
	}
	var req TaskActionRequest
	if c.Request.ContentLength > 0 {
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, AnalysisResponse{ErrorMsg: err.Error()})
			return
		}
	}
	snapshot, err := h.service.StartTaskConnectionTestForActor(c.Request.Context(), currentExecutionActor(c), id, req.Draft, syncExecutionRequest(c, req))
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), AnalysisResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, AnalysisResponse{Data: snapshot})
}

// StartTaskDAGAnalysis godoc
// @Summary 启动同步任务后台 DAG 解析
// @Tags Sync
// @Accept json
// @Produce json
// @Param id path int true "任务 ID"
// @Param request body TaskActionRequest false "草稿内容"
// @Success 200 {object} AnalysisResponse
// @Failure 400 {object} AnalysisResponse
// @Failure 403 {object} AnalysisResponse
// @Failure 404 {object} AnalysisResponse
// @Router /api/v1/sync/tasks/{id}/dag-analyses [post]
func (h *Handler) StartTaskDAGAnalysis(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		c.JSON(http.StatusBadRequest, AnalysisResponse{ErrorMsg: "invalid task id"})
		return
	}
	var req TaskActionRequest
	if c.Request.ContentLength > 0 {
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, AnalysisResponse{ErrorMsg: err.Error()})
			return
		}
	}
	snapshot, err := h.service.StartTaskDAGAnalysisForActor(c.Request.Context(), currentExecutionActor(c), id, req.Draft, syncExecutionRequest(c, req))
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), AnalysisResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, AnalysisResponse{Data: snapshot})
}

// StartTaskSinkSaveModeAnalysis godoc
// @Summary 启动同步任务后台 Sink SaveMode 预览
// @Tags Sync
// @Accept json
// @Produce json
// @Param id path int true "任务 ID"
// @Param request body PreviewSyncSinkSaveModeRequest true "SaveMode 预览参数"
// @Success 200 {object} AnalysisResponse
// @Failure 400 {object} AnalysisResponse
// @Failure 403 {object} AnalysisResponse
// @Failure 404 {object} AnalysisResponse
// @Router /api/v1/sync/tasks/{id}/sink-savemode-analyses [post]
func (h *Handler) StartTaskSinkSaveModeAnalysis(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		c.JSON(http.StatusBadRequest, AnalysisResponse{ErrorMsg: "invalid task id"})
		return
	}
	var req PreviewSyncSinkSaveModeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, AnalysisResponse{ErrorMsg: err.Error()})
		return
	}
	snapshot, err := h.service.StartTaskSinkSaveModeAnalysisForActor(c.Request.Context(), currentExecutionActor(c), id, &req, syncExecutionRequest(c, req))
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), AnalysisResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, AnalysisResponse{Data: snapshot})
}

// GetAnalysis godoc
// @Summary 获取后台解析任务状态
// @Tags Sync
// @Produce json
// @Param analysisId path string true "后台解析任务 ID"
// @Success 200 {object} AnalysisResponse
// @Failure 404 {object} AnalysisResponse
// @Router /api/v1/sync/analyses/{analysisId} [get]
func (h *Handler) GetAnalysis(c *gin.Context) {
	snapshot, err := h.service.GetAnalysisForActor(currentExecutionActor(c), c.Param("analysisId"))
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), AnalysisResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, AnalysisResponse{Data: snapshot})
}

// CancelAnalysis godoc
// @Summary 取消后台解析任务
// @Tags Sync
// @Produce json
// @Param analysisId path string true "后台解析任务 ID"
// @Success 200 {object} AnalysisResponse
// @Failure 404 {object} AnalysisResponse
// @Router /api/v1/sync/analyses/{analysisId}/cancel [post]
func (h *Handler) CancelAnalysis(c *gin.Context) {
	snapshot, err := h.service.CancelAnalysisForActor(c.Request.Context(), currentExecutionActor(c), c.Param("analysisId"))
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), AnalysisResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, AnalysisResponse{Data: snapshot})
}

// StreamAnalysisEvents godoc
// @Summary 订阅后台解析任务进度
// @Tags Sync
// @Produce text/event-stream
// @Param analysisId path string true "后台解析任务 ID"
// @Success 200 {string} string "SSE 事件流"
// @Failure 404 {object} AnalysisResponse
// @Router /api/v1/sync/analyses/{analysisId}/events/stream [get]
func (h *Handler) StreamAnalysisEvents(c *gin.Context) {
	flusher, ok := c.Writer.(http.Flusher)
	if !ok {
		c.JSON(http.StatusInternalServerError, AnalysisResponse{ErrorMsg: "streaming is not supported"})
		return
	}
	actor := currentExecutionActor(c)
	analysisID := c.Param("analysisId")
	snapshot, events, unsubscribe, err := h.service.SubscribeAnalysisForActor(actor, analysisID)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), AnalysisResponse{ErrorMsg: err.Error()})
		return
	}
	defer unsubscribe()

	c.Writer.Header().Set("Content-Type", "text/event-stream")
	c.Writer.Header().Set("Cache-Control", "no-cache, no-transform")
	c.Writer.Header().Set("Connection", "keep-alive")
	c.Writer.Header().Set("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)

	writeSnapshot := func(current AnalysisSnapshot) {
		payload, marshalErr := json.Marshal(current)
		if marshalErr != nil {
			_, _ = fmt.Fprintf(c.Writer, "event: error\ndata: %q\n\n", marshalErr.Error())
			flusher.Flush()
			return
		}
		_, _ = fmt.Fprintf(c.Writer, "event: snapshot\ndata: %s\n\n", payload)
		flusher.Flush()
	}

	writeSnapshot(snapshot)
	keepAliveTicker := time.NewTicker(15 * time.Second)
	defer keepAliveTicker.Stop()
	for {
		select {
		case <-c.Request.Context().Done():
			return
		case current, ok := <-events:
			if !ok {
				if final, getErr := h.service.GetAnalysisForActor(actor, analysisID); getErr == nil {
					writeSnapshot(*final)
				}
				return
			}
			writeSnapshot(current)
		case <-keepAliveTicker.C:
			_, _ = fmt.Fprint(c.Writer, ": keep-alive\n\n")
			flusher.Flush()
		}
	}
}
