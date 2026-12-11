/*
 * MIT License
 *
 * Copyright (c) 2025 linux.do
 *
 * Permission is hereby granted, free of charge, to any person obtaining a copy
 * of this software and associated documentation files (the "Software"), to deal
 * in the Software without restriction, including without limitation the rights
 * to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
 * copies of the Software, and to permit persons to whom the Software is
 * furnished to do so, subject to the following conditions:
 *
 * The above copyright notice and this permission notice shall be included in all
 * copies or substantial portions of the Software.
 *
 * THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
 * IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
 * FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
 * AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
 * LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
 * OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
 * SOFTWARE.
 */

package router

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/otel_trace"
	"github.com/LeonYoah/stx/internal/pkg/locale"
	"github.com/gin-gonic/gin"
	"go.opentelemetry.io/otel/codes"
	"go.uber.org/zap"
)

const (
	maxErrorBodyCaptureBytes = 2048
	maxLoggedErrorLength     = 512
)

type errorBodyCaptureWriter struct {
	gin.ResponseWriter
	buf       bytes.Buffer
	truncated bool
}

var _ gin.ResponseWriter = (*errorBodyCaptureWriter)(nil)

func (w *errorBodyCaptureWriter) Write(data []byte) (int, error) {
	n, err := w.ResponseWriter.Write(data)
	if n > 0 && w.Status() >= http.StatusBadRequest {
		if take := w.nextCaptureSliceLen(n); take > 0 {
			_, _ = w.buf.Write(data[:take])
		}
	}
	return n, err
}

func (w *errorBodyCaptureWriter) WriteString(s string) (int, error) {
	n, err := w.ResponseWriter.WriteString(s)
	if n > 0 && w.Status() >= http.StatusBadRequest {
		if take := w.nextCaptureSliceLen(n); take > 0 {
			_, _ = w.buf.WriteString(s[:take])
		}
	}
	return n, err
}

func (w *errorBodyCaptureWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (w *errorBodyCaptureWriter) nextCaptureSliceLen(length int) int {
	if w.truncated || length <= 0 {
		return 0
	}
	remaining := maxErrorBodyCaptureBytes - w.buf.Len()
	if remaining <= 0 {
		w.truncated = true
		return 0
	}
	if length > remaining {
		w.truncated = true
		return remaining
	}
	return length
}

var slowHTTPRequestThreshold = time.Second

var sensitiveQueryKeys = map[string]struct{}{
	"token":         {},
	"access_token":  {},
	"refresh_token": {},
	"password":      {},
	"secret":        {},
	"client_secret": {},
	"code":          {},
}

func loggerMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		reqID := strings.TrimSpace(c.GetHeader("X-Request-ID"))
		if reqID == "" {
			reqID = newShortRequestID()
		}
		c.Header("X-Request-ID", reqID)

		ctx := logger.WithRequestID(c.Request.Context(), reqID)
		ctx, span := otel_trace.Start(ctx, "LoggerMiddleware")
		defer span.End()
		c.Request = c.Request.WithContext(ctx)

		captureWriter := &errorBodyCaptureWriter{ResponseWriter: c.Writer}
		c.Writer = captureWriter
		defer func(orig gin.ResponseWriter) {
			if c.Writer == captureWriter {
				c.Writer = orig
			}
		}(captureWriter.ResponseWriter)

		start := time.Now()
		method := c.Request.Method
		requestPath := c.Request.URL.Path
		rawQuery := c.Request.URL.RawQuery

		c.Next()

		latency := time.Since(start)
		statusCode := captureWriter.Status()
		respBytes := captureWriter.Size()
		if respBytes < 0 {
			respBytes = 0
		}

		fields := make([]zap.Field, 0, 8)
		fields = append(fields,
			zap.String("method", method),
			zap.String("path", requestPath),
		)
		if rawQuery != "" {
			fields = append(fields, zap.String("query", redactQueryString(rawQuery)))
		}
		fields = append(fields,
			zap.Int("status", statusCode),
			zap.Duration("latency", latency),
			zap.Int("bytes", respBytes),
			zap.String("ip", c.ClientIP()),
		)
		if len(c.Errors) > 0 {
			fields = append(fields, zap.String("error", strings.TrimSpace(c.Errors.ByType(gin.ErrorTypePrivate).String())))
		} else if statusCode >= http.StatusBadRequest {
			if errText := extractErrorFromResponseBody(captureWriter.buf.Bytes()); errText != "" {
				fields = append(fields, zap.String("error", errText))
			}
		}

		if statusCode >= 400 {
			span.SetStatus(codes.Error, strconv.Itoa(statusCode))
		}

		switch {
		case statusCode >= http.StatusInternalServerError:
			logger.Error(c.Request.Context(), "http request", fields...)
		case statusCode >= http.StatusBadRequest:
			logger.Warn(c.Request.Context(), "http request", fields...)
		case !isStreamingHTTPRequest(c) && latency >= slowHTTPRequestThreshold:
			logger.Warn(c.Request.Context(), "http slow request", fields...)
		case isReadOnlyHTTPMethod(method):
			logger.Debug(c.Request.Context(), "http request", fields...)
		default:
			logger.Info(c.Request.Context(), "http request", fields...)
		}
	}
}

func extractErrorFromResponseBody(body []byte) string {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return ""
	}
	if trimmed[0] == '{' {
		var payload map[string]any
		if json.Unmarshal(trimmed, &payload) == nil {
			hasErrorKey := false
			for _, key := range []string{"error_msg", "error", "message"} {
				rawVal, ok := payload[key]
				if !ok {
					continue
				}
				hasErrorKey = true
				if rawVal == nil {
					continue
				}
				switch v := rawVal.(type) {
				case string:
					if text := normalizeLoggedErrorText(v); text != "" {
						return text
					}
				case map[string]any:
					for _, nestedKey := range []string{"error_msg", "message", "error"} {
						if msg, ok := v[nestedKey].(string); ok {
							if text := normalizeLoggedErrorText(msg); text != "" {
								return text
							}
						}
					}
				}
			}
			if hasErrorKey {
				return ""
			}
		}
	}
	return normalizeLoggedErrorText(string(trimmed))
}

func normalizeLoggedErrorText(raw string) string {
	valid := strings.ToValidUTF8(raw, "")
	cleaned := strings.Join(strings.Fields(valid), " ")
	if cleaned == "" {
		return ""
	}
	runes := []rune(cleaned)
	if len(runes) <= maxLoggedErrorLength {
		return cleaned
	}
	return string(runes[:maxLoggedErrorLength-3]) + "..."
}

func recoveryMiddleware(panicObservers ...func()) gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			r := recover()
			if r == nil {
				return
			}
			ctx := c.Request.Context()
			fields := make([]zap.Field, 0, 6)
			fields = append(fields,
				zap.String("method", c.Request.Method),
				zap.String("path", c.Request.URL.Path),
			)
			if rawQuery := c.Request.URL.RawQuery; rawQuery != "" {
				fields = append(fields, zap.String("query", redactQueryString(rawQuery)))
			}
			fields = append(fields,
				zap.String("ip", c.ClientIP()),
				zap.Any("panic", r),
			)
			if isBrokenPipeError(r) {
				logger.Warn(ctx, "http client disconnected", fields...)
				if err, ok := r.(error); ok {
					_ = c.Error(err)
				}
				c.Abort()
				return
			}
			fields = append(fields, zap.String("stack", string(debug.Stack())))
			logger.Error(ctx, "http request panic", fields...)
			for _, observe := range panicObservers {
				if observe != nil {
					observe()
				}
			}
			reqID := strings.TrimSpace(logger.RequestIDFromContext(ctx))
			errorMsg := locale.Pick(ctx, "服务器内部错误", "Internal server error")
			if reqID != "" {
				errorMsg = fmt.Sprintf(locale.Pick(ctx, "服务器内部错误（请求 ID: %s）", "Internal server error (request ID: %s)"), reqID)
			}
			c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"error_msg": errorMsg})
		}()
		c.Next()
	}
}

func isBrokenPipeError(r any) bool {
	err, ok := r.(error)
	if !ok {
		return false
	}
	var opErr *net.OpError
	if !errors.As(err, &opErr) {
		return false
	}
	var sysErr *os.SyscallError
	if !errors.As(opErr, &sysErr) {
		return false
	}
	msg := strings.ToLower(sysErr.Error())
	return strings.Contains(msg, "broken pipe") || strings.Contains(msg, "connection reset by peer")
}

func isStreamingHTTPRequest(c *gin.Context) bool {
	if c.Writer.Status() == http.StatusSwitchingProtocols {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(c.GetHeader("Upgrade")), "websocket") {
		return true
	}
	contentType := strings.ToLower(strings.TrimSpace(c.Writer.Header().Get("Content-Type")))
	if strings.HasPrefix(contentType, "text/event-stream") {
		return true
	}
	accept := strings.ToLower(c.GetHeader("Accept"))
	return strings.Contains(accept, "text/event-stream")
}

func isReadOnlyHTTPMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	default:
		return false
	}
}

func newShortRequestID() string {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	return hex.EncodeToString(b[:])
}

func redactQueryString(raw string) string {
	lower := strings.ToLower(raw)
	needsRedact := false
	for key := range sensitiveQueryKeys {
		if strings.Contains(lower, key+"=") {
			needsRedact = true
			break
		}
	}
	if !needsRedact {
		return raw
	}
	values, err := url.ParseQuery(raw)
	if err != nil {
		return "[redacted]"
	}
	for k := range values {
		if _, secret := sensitiveQueryKeys[strings.ToLower(k)]; secret {
			values.Set(k, "***")
		}
	}
	return values.Encode()
}

func localeMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		loc, ok := resolveRequestLocale(c)
		if !ok {
			loc = locale.Default
		}
		c.Request = c.Request.WithContext(locale.WithLocale(c.Request.Context(), loc))
		c.Next()
	}
}

func resolveRequestLocale(c *gin.Context) (locale.Locale, bool) {
	for _, key := range []string{"lang", "language", "locale"} {
		if loc, ok := locale.Normalize(c.Query(key)); ok {
			return loc, true
		}
	}
	return locale.ParseAcceptLanguage(c.GetHeader("Accept-Language"))
}
