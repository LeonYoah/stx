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
	"errors"
	"io"
	"net/http"

	"github.com/LeonYoah/stx/internal/pkg/httpx"
	"github.com/gin-gonic/gin"
)

func (h *Handler) ListCuratedTemplates(c *gin.Context) {
	var req ListCuratedTemplatesRequest
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		if c.Request.ContentLength != 0 {
			c.JSON(http.StatusBadRequest, CuratedTemplateListResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
			return
		}
	}
	data, err := h.service.ListCuratedTemplates(c.Request.Context(), &req, getCurrentUserID(c))
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), CuratedTemplateListResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, CuratedTemplateListResponse{Data: data})
}

func (h *Handler) CreateCuratedTemplate(c *gin.Context) {
	var req CreateCuratedTemplateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, CuratedTemplateResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	item, err := h.service.CreateCuratedTemplate(c.Request.Context(), &req, getCurrentUserID(c))
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), CuratedTemplateResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, CuratedTemplateResponse{Data: item})
}

func (h *Handler) UpdateCuratedTemplate(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		c.JSON(http.StatusBadRequest, CuratedTemplateResponse{ErrorMsg: "invalid id"})
		return
	}
	var req UpdateCuratedTemplateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, CuratedTemplateResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	item, err := h.service.UpdateCuratedTemplate(c.Request.Context(), id, &req, getCurrentUserID(c))
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), CuratedTemplateResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, CuratedTemplateResponse{Data: item})
}

func (h *Handler) DeleteCuratedTemplate(c *gin.Context) {
	id, ok := parseUintParam(c, "id")
	if !ok {
		c.JSON(http.StatusBadRequest, CuratedTemplateResponse{ErrorMsg: "invalid id"})
		return
	}
	if err := h.service.DeleteCuratedTemplate(c.Request.Context(), id, getCurrentUserID(c)); err != nil {
		c.JSON(h.getStatusCodeForError(err), CuratedTemplateResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, CuratedTemplateResponse{})
}

func (h *Handler) ForkCuratedTemplate(c *gin.Context) {
	var req ForkCuratedTemplateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, CuratedTemplateResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	item, err := h.service.ForkCuratedTemplate(c.Request.Context(), &req, getCurrentUserID(c))
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), CuratedTemplateResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, CuratedTemplateResponse{Data: item})
}

func (h *Handler) ParseCuratedCombo(c *gin.Context) {
	var req ParseCuratedComboRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, CuratedComboParseResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	data, err := h.service.ParseCuratedCombo(c.Request.Context(), &req)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), CuratedComboParseResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, CuratedComboParseResponse{Data: data})
}

type curatedInsertRequest struct {
	BuiltinID string `json:"builtin_id"`
	ID        uint   `json:"id"`
	ClusterID uint   `json:"cluster_id"`
}

type curatedInsertResponse struct {
	ErrorMsg string `json:"error_msg"`
	Data     *struct {
		Content string `json:"content"`
	} `json:"data"`
}

func (h *Handler) RenderCuratedTemplate(c *gin.Context) {
	var req curatedInsertRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, curatedInsertResponse{ErrorMsg: httpx.FormatBindError(c.Request.Context(), err)})
		return
	}
	content, err := h.service.GetCuratedTemplateContentForInsert(
		c.Request.Context(),
		req.BuiltinID,
		getCurrentUserID(c),
		req.ID,
		req.ClusterID,
	)
	if err != nil {
		c.JSON(h.getStatusCodeForError(err), curatedInsertResponse{ErrorMsg: err.Error()})
		return
	}
	c.JSON(http.StatusOK, curatedInsertResponse{Data: &struct {
		Content string `json:"content"`
	}{Content: content}})
}
