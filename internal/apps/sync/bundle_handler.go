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
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/LeonYoah/stx/internal/apps/audit"
	"github.com/LeonYoah/stx/internal/apps/auth"
	"github.com/gin-gonic/gin"
)

func readBundle(c *gin.Context, v any) bool {
	d := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, bundleMaxBytes+bundleRequestHeadroomBytes))
	d.DisallowUnknownFields()
	err := d.Decode(v)
	if err == nil {
		if trailingErr := d.Decode(new(any)); !errors.Is(trailingErr, io.EOF) {
			err = trailingErr
			if err == nil {
				err = errInvalidBundle
			}
		}
	}
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error_msg": errBundleLimit.Error()})
			return false
		}
		c.JSON(http.StatusBadRequest, gin.H{"error_msg": "Invalid task bundle JSON"})
		return false
	}
	return true
}

func bundleResult(c *gin.Context, data any, err error) {
	if err == nil {
		c.JSON(http.StatusOK, gin.H{"data": data, "error_msg": ""})
		return
	}
	status := http.StatusBadRequest
	switch {
	case errors.Is(err, ErrTaskPermissionDenied):
		status = http.StatusForbidden
	case errors.Is(err, errBundleChanged), errors.Is(err, errBundleConflict):
		status = http.StatusConflict
	case errors.Is(err, errBundleLimit):
		status = http.StatusRequestEntityTooLarge
	case errors.Is(err, errInvalidBundle), errors.Is(err, ErrRootFileNotAllowed):
	default:
		status = http.StatusInternalServerError
		err = errors.New("task bundle operation failed")
	}
	c.JSON(status, gin.H{"error_msg": err.Error()})
}

func bundleExportResourceID(req BundleSelection) string {
	if req.All {
		return "all"
	}
	if len(req.IDs) == 0 {
		return ""
	}
	if len(req.IDs) > 8 {
		return fmt.Sprintf("ids:%d", len(req.IDs))
	}
	parts := make([]string, len(req.IDs))
	for i, id := range req.IDs {
		parts[i] = strconv.FormatUint(uint64(id), 10)
	}
	return strings.Join(parts, ",")
}

func (h *Handler) ExportBundle(c *gin.Context) {
	var req BundleSelection
	if !readBundle(c, &req) {
		return
	}
	data, err := h.service.ExportBundle(c.Request.Context(), currentExecutionActor(c), req)
	taskCount, folderCount, redactedContentTaskCount, scheduledTaskCount := 0, 0, 0, 0
	if data != nil {
		redactedContentTaskCount = len(data.RedactedContentTasks)
		for _, entry := range data.Entries {
			if entry.NodeType == TaskNodeTypeFolder {
				folderCount++
			} else {
				taskCount++
				if entry.Schedule != nil && strings.TrimSpace(entry.Schedule.CronExpr) != "" {
					scheduledTaskCount++
				}
			}
		}
	}
	details := audit.AuditDetails{
		"operation_id":                "sync.bundle.export",
		"success":                     err == nil,
		"all":                         req.All,
		"include_variable_values":     req.IncludeVariableValues,
		"task_count":                  taskCount,
		"folder_count":                folderCount,
		"scheduled_task_count":        scheduledTaskCount,
		"redacted_content_task_count": redactedContentTaskCount,
	}
	_ = audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c), "export", "sync_task_bundle", bundleExportResourceID(req), "", details)
	c.Header("Cache-Control", "no-store")
	bundleResult(c, data, err)
}

func (h *Handler) PreflightBundle(c *gin.Context) { h.importBundle(c, false) }
func (h *Handler) ImportBundle(c *gin.Context)    { h.importBundle(c, true) }
func (h *Handler) importBundle(c *gin.Context, execute bool) {
	var req BundleImport
	if !readBundle(c, &req) {
		return
	}
	summary, err := h.service.ImportBundle(c.Request.Context(), currentExecutionActor(c), req, execute)
	if execute {
		details := audit.AuditDetails{
			"operation_id": "sync.bundle.import",
			"success":      err == nil,
		}
		if summary != nil {
			details["created"] = summary.Created
			details["overwritten"] = summary.Overwritten
			details["imported_variable_count"] = len(summary.CreatedVariables)
			details["filled_shared_secret_count"] = len(summary.FilledSharedSecrets)
			details["filled_local_secret_count"] = len(summary.FilledLocalSecrets)
			details["imported_schedule_count"] = len(summary.ImportedScheduleTasks)
			details["preserved_schedule_count"] = len(summary.PreservedScheduleTasks)
		}
		_ = audit.RecordFromGin(c, h.auditRepo, auth.GetUserIDFromContext(c), auth.GetUsernameFromContext(c), "import", "sync_task_bundle", strconv.FormatUint(uint64(req.ClusterID), 10), "", details)
	}
	bundleResult(c, summary, err)
}
