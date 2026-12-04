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
package logger

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/LeonYoah/stx/internal/pkg/logx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

func TestConsoleEncoder_FormatsSingleLineKV(t *testing.T) {
	var buf bytes.Buffer
	enc := logx.NewConsoleEncoder(false, func() *time.Location { return time.UTC })
	core := zapcore.NewCore(enc, zapcore.AddSync(&buf), zapcore.DebugLevel)
	l := zap.New(core, zap.AddCaller()).Named("http")

	l.Info("request\ncompleted",
		zap.String("method", "GET"),
		zap.String("path", "/api/v1/clusters?current=1"),
		zap.Int("status", 200),
		zap.Duration("latency", 16*time.Millisecond),
		zap.String("reason", "connection refused"),
	)

	line := buf.String()
	assert.Equal(t, 1, strings.Count(line, "\n"))
	assert.Contains(t, line, "INFO  [http] logger/logger_test.go:")
	assert.Contains(t, line, "request | completed")
	assert.Contains(t, line, `method=GET path=/api/v1/clusters?current=1 status=200 latency=16ms reason="connection refused"`)
}

func TestLogger_ZeroTraceSuppressedAndValidTraceIncluded(t *testing.T) {
	logFile := filepath.Join(t.TempDir(), "stx.log")
	err := InitWithOptions(Options{
		Level:    "debug",
		Format:   "json",
		Output:   "file",
		FilePath: logFile,
	})
	require.NoError(t, err)

	ctx := WithRequestID(context.Background(), "req-abc")
	ctx = WithFields(ctx, zap.Uint("host_id", 3), zap.String("step", "download"))
	Info(ctx, "install progress", zap.String("step", "extract"))

	traceID, err := trace.TraceIDFromHex("4bf92f3577b34da6a3ce929d0e0e4736")
	require.NoError(t, err)
	spanID, err := trace.SpanIDFromHex("00f067aa0ba902b7")
	require.NoError(t, err)
	spanCtx := trace.NewSpanContext(trace.SpanContextConfig{
		TraceID:    traceID,
		SpanID:     spanID,
		TraceFlags: trace.FlagsSampled,
	})
	tracedCtx := trace.ContextWithSpanContext(context.Background(), spanCtx)
	Named("grpc").Info("agent registered", zap.String("agent_id", "ag-1"))
	Info(tracedCtx, "traced op")
	_ = Sync()

	raw, err := os.ReadFile(logFile)
	require.NoError(t, err)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	require.Len(t, lines, 3)

	var first map[string]any
	require.NoError(t, json.Unmarshal([]byte(lines[0]), &first))
	assert.NotContains(t, first, "traceID")
	assert.NotContains(t, first, "trace_id")
	assert.Equal(t, "req-abc", first["req_id"])
	assert.Equal(t, float64(3), first["host_id"])
	assert.Equal(t, "extract", first["step"])
	assert.Contains(t, first["caller"], "logger/logger_test.go:")

	var second map[string]any
	require.NoError(t, json.Unmarshal([]byte(lines[1]), &second))
	assert.Equal(t, "grpc", second["module"])
	assert.Equal(t, "ag-1", second["agent_id"])
	assert.Contains(t, second["caller"], "logger/logger_test.go:")

	var third map[string]any
	require.NoError(t, json.Unmarshal([]byte(lines[2]), &third))
	assert.Equal(t, "4bf92f3577b34da6a3ce929d0e0e4736", third["trace_id"])
	assert.Equal(t, "00f067aa0ba902b7", third["span_id"])
}

func TestLogger_DefaultFormatWritesPlainConsoleWithoutANSI(t *testing.T) {
	logFile := filepath.Join(t.TempDir(), "stx-console.log")
	require.NoError(t, InitWithOptions(Options{
		Level:    "info",
		Output:   "file",
		FilePath: logFile,
	}))

	Info(context.Background(), "agent registered", zap.Uint("host_id", 3), zap.String("match_by", "ip"))
	_ = Sync()

	raw, err := os.ReadFile(logFile)
	require.NoError(t, err)
	line := strings.TrimSpace(string(raw))
	assert.NotContains(t, line, "\x1b[")
	assert.Contains(t, line, "INFO ")
	assert.Contains(t, line, "agent registered")
	assert.Contains(t, line, "host_id=3 match_by=ip")
}
