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
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/selfmetrics"
	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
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
	assert.Equal(t, "boom", failEntry["error"])
}

func TestLoggerMiddleware_CapturesErrorBodiesAndPreservesInterfaces(t *testing.T) {
	gin.SetMode(gin.TestMode)
	logFile := filepath.Join(t.TempDir(), "errors.log")
	require.NoError(t, logger.InitWithOptions(logger.Options{
		Level:    "info",
		Format:   "json",
		Output:   "file",
		FilePath: logFile,
	}))

	oversizedText := strings.Repeat("A", 3000)

	r := gin.New()
	r.Use(loggerMiddleware())
	r.GET("/api/v1/err-msg", func(c *gin.Context) {
		c.JSON(http.StatusBadRequest, gin.H{"error_msg": "invalid cluster"})
	})
	r.GET("/api/v1/err-key", func(c *gin.Context) {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "missing token"})
	})
	r.GET("/api/v1/msg-key", func(c *gin.Context) {
		c.JSON(http.StatusForbidden, gin.H{"message": "forbidden action"})
	})
	r.GET("/api/v1/plain-multi", func(c *gin.Context) {
		c.String(http.StatusBadGateway, "upstream failed\n  retry later\t")
	})
	r.GET("/api/v1/oversized", func(c *gin.Context) {
		c.String(http.StatusInternalServerError, oversizedText)
	})
	r.GET("/api/v1/gin-error", func(c *gin.Context) {
		_ = c.Error(errors.New("private context failure"))
		c.JSON(http.StatusInternalServerError, gin.H{"error_msg": "ignored body"})
	})
	r.GET("/api/v1/ok-stream", func(c *gin.Context) {
		flusher, ok := c.Writer.(http.Flusher)
		require.True(t, ok)
		_, ok = c.Writer.(http.Hijacker)
		require.True(t, ok)
		cw, ok := c.Writer.(*errorBodyCaptureWriter)
		require.True(t, ok)
		c.Header("Content-Type", "text/event-stream")
		c.Status(http.StatusOK)
		_, _ = c.Writer.WriteString("data: hello\n\n")
		flusher.Flush()
		assert.Equal(t, 0, cw.buf.Len())
	})

	for _, path := range []string{
		"/api/v1/err-msg",
		"/api/v1/err-key",
		"/api/v1/msg-key",
		"/api/v1/plain-multi",
	} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		assert.GreaterOrEqual(t, w.Code, 400)
	}

	wOversized := httptest.NewRecorder()
	r.ServeHTTP(wOversized, httptest.NewRequest(http.MethodGet, "/api/v1/oversized", nil))
	assert.Equal(t, http.StatusInternalServerError, wOversized.Code)
	assert.Equal(t, oversizedText, wOversized.Body.String())

	wGinErr := httptest.NewRecorder()
	r.ServeHTTP(wGinErr, httptest.NewRequest(http.MethodGet, "/api/v1/gin-error", nil))
	assert.Equal(t, http.StatusInternalServerError, wGinErr.Code)

	wStream := httptest.NewRecorder()
	r.ServeHTTP(wStream, httptest.NewRequest(http.MethodGet, "/api/v1/ok-stream", nil))
	assert.Equal(t, http.StatusOK, wStream.Code)
	assert.True(t, wStream.Flushed)
	assert.Equal(t, "data: hello\n\n", wStream.Body.String())

	_ = logger.Sync()
	raw, err := os.ReadFile(logFile)
	require.NoError(t, err)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	require.Len(t, lines, 6)

	var entries []map[string]any
	for _, line := range lines {
		var entry map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &entry))
		entries = append(entries, entry)
	}

	assert.Equal(t, "warn", entries[0]["level"])
	assert.Equal(t, "invalid cluster", entries[0]["error"])

	assert.Equal(t, "warn", entries[1]["level"])
	assert.Equal(t, "missing token", entries[1]["error"])

	assert.Equal(t, "warn", entries[2]["level"])
	assert.Equal(t, "forbidden action", entries[2]["error"])

	assert.Equal(t, "error", entries[3]["level"])
	assert.Equal(t, "upstream failed retry later", entries[3]["error"])

	assert.Equal(t, "error", entries[4]["level"])
	oversizedLogged, _ := entries[4]["error"].(string)
	assert.Equal(t, maxLoggedErrorLength, utf8.RuneCountInString(oversizedLogged))
	assert.True(t, strings.HasSuffix(oversizedLogged, "..."))

	assert.Equal(t, "error", entries[5]["level"])
	assert.Contains(t, entries[5]["error"], "private context failure")
}

func TestErrorBodyCaptureWriter_ZeroBufferOnSuccessAndCapsAt2KB(t *testing.T) {
	gin.SetMode(gin.TestMode)

	recOK := httptest.NewRecorder()
	cOK, _ := gin.CreateTestContext(recOK)
	cwOK := &errorBodyCaptureWriter{ResponseWriter: cOK.Writer}
	cwOK.WriteHeader(http.StatusOK)
	_, err := cwOK.Write([]byte("ok-payload"))
	require.NoError(t, err)
	assert.Equal(t, 0, cwOK.buf.Len())
	assert.Equal(t, "ok-payload", recOK.Body.String())

	recRedirect := httptest.NewRecorder()
	cRedirect, _ := gin.CreateTestContext(recRedirect)
	cwRedirect := &errorBodyCaptureWriter{ResponseWriter: cRedirect.Writer}
	cwRedirect.WriteHeader(http.StatusFound)
	_, err = cwRedirect.WriteString("redirect-payload")
	require.NoError(t, err)
	assert.Equal(t, 0, cwRedirect.buf.Len())

	recErr := httptest.NewRecorder()
	cErr, _ := gin.CreateTestContext(recErr)
	cwErr := &errorBodyCaptureWriter{ResponseWriter: cErr.Writer}
	cwErr.WriteHeader(http.StatusBadRequest)
	large := strings.Repeat("z", 4096)
	_, err = cwErr.WriteString(large)
	require.NoError(t, err)
	assert.Equal(t, maxErrorBodyCaptureBytes, cwErr.buf.Len())
	assert.True(t, cwErr.truncated)
	assert.Equal(t, large, recErr.Body.String())
}

func TestLoggerMiddleware_ExemptsSSEFromSlowRequestWarning(t *testing.T) {
	gin.SetMode(gin.TestMode)
	logFile := filepath.Join(t.TempDir(), "sse.log")
	require.NoError(t, logger.InitWithOptions(logger.Options{
		Level:    "info",
		Format:   "json",
		Output:   "file",
		FilePath: logFile,
	}))

	prevThreshold := slowHTTPRequestThreshold
	slowHTTPRequestThreshold = 15 * time.Millisecond
	t.Cleanup(func() {
		slowHTTPRequestThreshold = prevThreshold
	})

	r := gin.New()
	r.Use(loggerMiddleware())
	r.GET("/api/v1/events/stream", func(c *gin.Context) {
		c.Header("Content-Type", "text/event-stream; charset=utf-8")
		time.Sleep(25 * time.Millisecond)
		c.String(http.StatusOK, "data: ok\n\n")
	})
	r.GET("/api/v1/slow", func(c *gin.Context) {
		time.Sleep(25 * time.Millisecond)
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})

	wSSE := httptest.NewRecorder()
	r.ServeHTTP(wSSE, httptest.NewRequest(http.MethodGet, "/api/v1/events/stream", nil))
	assert.Equal(t, http.StatusOK, wSSE.Code)

	wSlow := httptest.NewRecorder()
	r.ServeHTTP(wSlow, httptest.NewRequest(http.MethodGet, "/api/v1/slow", nil))
	assert.Equal(t, http.StatusOK, wSlow.Code)

	_ = logger.Sync()
	raw, err := os.ReadFile(logFile)
	require.NoError(t, err)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	require.Len(t, lines, 1)

	var entry map[string]any
	require.NoError(t, json.Unmarshal([]byte(lines[0]), &entry))
	assert.Equal(t, "warn", entry["level"])
	assert.Equal(t, "http slow request", entry["msg"])
	assert.Equal(t, "/api/v1/slow", entry["path"])
}

func TestRecoveryMiddleware_LogsStructuredPanicWithRequestID(t *testing.T) {
	gin.SetMode(gin.TestMode)
	logFile := filepath.Join(t.TempDir(), "panic.log")
	require.NoError(t, logger.InitWithOptions(logger.Options{
		Level:    "info",
		Format:   "json",
		Output:   "file",
		FilePath: logFile,
	}))

	r := gin.New()
	r.Use(recoveryMiddleware(), loggerMiddleware())
	r.GET("/api/v1/boom", func(c *gin.Context) {
		panic("unexpected nil pointer")
	})

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/boom?token=topsecret", nil)
	req.Header.Set("X-Request-ID", "panic-req-1")
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusInternalServerError, w.Code)
	assert.Contains(t, w.Header().Get("Content-Type"), "application/json")

	var respBody map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &respBody))
	assert.Equal(t, "服务器内部错误（请求 ID: panic-req-1）", respBody["error_msg"])

	_ = logger.Sync()
	raw, err := os.ReadFile(logFile)
	require.NoError(t, err)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	require.Len(t, lines, 1)

	var entry map[string]any
	require.NoError(t, json.Unmarshal([]byte(lines[0]), &entry))
	assert.Equal(t, "error", entry["level"])
	assert.Equal(t, "http request panic", entry["msg"])
	assert.Equal(t, "/api/v1/boom", entry["path"])
	assert.Equal(t, "token=%2A%2A%2A", entry["query"])
	assert.Equal(t, "panic-req-1", entry["req_id"])
	assert.Equal(t, "unexpected nil pointer", entry["panic"])
	assert.NotEmpty(t, entry["stack"])
}

func TestRecoveryMiddleware_LocalizedJSONResponse(t *testing.T) {
	gin.SetMode(gin.TestMode)
	logFile := filepath.Join(t.TempDir(), "panic-locale.log")
	require.NoError(t, logger.InitWithOptions(logger.Options{
		Level:    "info",
		Format:   "json",
		Output:   "file",
		FilePath: logFile,
	}))

	r := gin.New()
	r.Use(recoveryMiddleware(), loggerMiddleware(), localeMiddleware())
	r.GET("/api/v1/boom", func(c *gin.Context) {
		panic("boom")
	})

	wEn := httptest.NewRecorder()
	reqEn := httptest.NewRequest(http.MethodGet, "/api/v1/boom?lang=en", nil)
	reqEn.Header.Set("X-Request-ID", "panic-req-en")
	r.ServeHTTP(wEn, reqEn)
	assert.Equal(t, http.StatusInternalServerError, wEn.Code)

	var bodyEn map[string]any
	require.NoError(t, json.Unmarshal(wEn.Body.Bytes(), &bodyEn))
	assert.Equal(t, "Internal server error (request ID: panic-req-en)", bodyEn["error_msg"])

	rNoReqID := gin.New()
	rNoReqID.Use(recoveryMiddleware(), localeMiddleware())
	rNoReqID.GET("/api/v1/boom", func(c *gin.Context) {
		panic("boom")
	})

	wNoReqID := httptest.NewRecorder()
	rNoReqID.ServeHTTP(wNoReqID, httptest.NewRequest(http.MethodGet, "/api/v1/boom?lang=en", nil))
	assert.Equal(t, http.StatusInternalServerError, wNoReqID.Code)

	var bodyNoReqID map[string]any
	require.NoError(t, json.Unmarshal(wNoReqID.Body.Bytes(), &bodyNoReqID))
	assert.Equal(t, "Internal server error", bodyNoReqID["error_msg"])
}

func TestPanicChainRecords5xxAndPanicMetrics(t *testing.T) {
	gin.SetMode(gin.TestMode)
	logFile := filepath.Join(t.TempDir(), "panic-chain.log")
	require.NoError(t, logger.InitWithOptions(logger.Options{
		Level:    "info",
		Format:   "json",
		Output:   "file",
		FilePath: logFile,
	}))

	self := selfmetrics.New("test", nil)
	r := gin.New()
	r.Use(self.GinMiddleware(), loggerMiddleware(), recoveryMiddleware(self.RecordHTTPPanic), localeMiddleware())
	r.GET("/api/v1/boom", func(c *gin.Context) {
		panic("boom")
	})
	r.GET("/api/v1/ok", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	wBoom := httptest.NewRecorder()
	r.ServeHTTP(wBoom, httptest.NewRequest(http.MethodGet, "/api/v1/boom", nil))
	assert.Equal(t, http.StatusInternalServerError, wBoom.Code)

	wOK := httptest.NewRecorder()
	r.ServeHTTP(wOK, httptest.NewRequest(http.MethodGet, "/api/v1/ok", nil))
	assert.Equal(t, http.StatusOK, wOK.Code)

	reg := prometheus.NewRegistry()
	for _, collector := range self.Collectors() {
		require.NoError(t, reg.Register(collector))
	}
	mfs, err := reg.Gather()
	require.NoError(t, err)

	var panics float64
	var req5xx, req2xx float64
	for _, mf := range mfs {
		switch mf.GetName() {
		case "stx_server_http_panics_total":
			for _, m := range mf.GetMetric() {
				panics += m.GetCounter().GetValue()
			}
		case "stx_server_http_requests_total":
			for _, m := range mf.GetMetric() {
				for _, lp := range m.GetLabel() {
					if lp.GetName() == "code" && lp.GetValue() == "5xx" {
						req5xx += m.GetCounter().GetValue()
					}
					if lp.GetName() == "code" && lp.GetValue() == "2xx" {
						req2xx += m.GetCounter().GetValue()
					}
				}
			}
		}
	}
	assert.Equal(t, 1.0, panics)
	assert.Equal(t, 1.0, req5xx)
	assert.Equal(t, 1.0, req2xx)

	_ = logger.Sync()
	raw, err := os.ReadFile(logFile)
	require.NoError(t, err)
	assert.Contains(t, string(raw), "http request panic")
	assert.Contains(t, string(raw), "\"status\":500")
}
