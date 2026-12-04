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
package router

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LeonYoah/stx/internal/logger"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoggerMiddleware_DowngradesFastGETAndLogsWritesAndErrors(t *testing.T) {
	gin.SetMode(gin.TestMode)
	logFile := filepath.Join(t.TempDir(), "http.log")
	require.NoError(t, logger.InitWithOptions(logger.Options{
		Level:    "info",
		Format:   "json",
		Output:   "file",
		FilePath: logFile,
	}))

	r := gin.New()
	r.Use(loggerMiddleware())
	r.GET("/api/v1/clusters", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})
	r.POST("/api/v1/hosts", func(c *gin.Context) {
		assert.NotEmpty(t, logger.RequestIDFromContext(c.Request.Context()))
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})
	r.GET("/api/v1/fail", func(c *gin.Context) {
		c.JSON(http.StatusInternalServerError, gin.H{"error_msg": "boom"})
	})

	wGet := httptest.NewRecorder()
	reqGet := httptest.NewRequest(http.MethodGet, "/api/v1/clusters?current=1&token=secret123", nil)
	r.ServeHTTP(wGet, reqGet)
	assert.Equal(t, http.StatusOK, wGet.Code)
	assert.NotEmpty(t, wGet.Header().Get("X-Request-ID"))

	wPost := httptest.NewRecorder()
	reqPost := httptest.NewRequest(http.MethodPost, "/api/v1/hosts?token=secret123&lang=zh", nil)
	reqPost.Header.Set("X-Request-ID", "cli-req-001")
	r.ServeHTTP(wPost, reqPost)
	assert.Equal(t, http.StatusOK, wPost.Code)
	assert.Equal(t, "cli-req-001", wPost.Header().Get("X-Request-ID"))

	wFail := httptest.NewRecorder()
	reqFail := httptest.NewRequest(http.MethodGet, "/api/v1/fail", nil)
	r.ServeHTTP(wFail, reqFail)
	assert.Equal(t, http.StatusInternalServerError, wFail.Code)

	_ = logger.Sync()
	raw, err := os.ReadFile(logFile)
	require.NoError(t, err)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	require.Len(t, lines, 2)

	var postEntry map[string]any
	require.NoError(t, json.Unmarshal([]byte(lines[0]), &postEntry))
	assert.Equal(t, "info", postEntry["level"])
	assert.Equal(t, "POST", postEntry["method"])
	assert.Equal(t, "/api/v1/hosts", postEntry["path"])
	assert.Equal(t, "lang=zh&token=%2A%2A%2A", postEntry["query"])
	assert.Equal(t, "cli-req-001", postEntry["req_id"])

	var failEntry map[string]any
	require.NoError(t, json.Unmarshal([]byte(lines[1]), &failEntry))
	assert.Equal(t, "error", failEntry["level"])
	assert.Equal(t, "GET", failEntry["method"])
	assert.Equal(t, "/api/v1/fail", failEntry["path"])
	assert.Equal(t, float64(500), failEntry["status"])
}
