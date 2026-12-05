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
package logx

import (
	"context"
	"fmt"
	"os"
	"strings"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

type fieldsContextKey struct{}
type requestIDContextKey struct{}

func WithFields(ctx context.Context, fields ...zap.Field) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if len(fields) == 0 {
		return ctx
	}
	existing := FieldsFromContext(ctx)
	merged := MergeFields(existing, fields)
	return context.WithValue(ctx, fieldsContextKey{}, merged)
}

func FieldsFromContext(ctx context.Context) []zap.Field {
	if ctx == nil {
		return nil
	}
	fields, ok := ctx.Value(fieldsContextKey{}).([]zap.Field)
	if !ok || len(fields) == 0 {
		return nil
	}
	out := make([]zap.Field, len(fields))
	copy(out, fields)
	return out
}

func WithRequestID(ctx context.Context, requestID string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	trimmed := strings.TrimSpace(requestID)
	if trimmed == "" {
		return ctx
	}
	return context.WithValue(ctx, requestIDContextKey{}, trimmed)
}

func RequestIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	reqID, _ := ctx.Value(requestIDContextKey{}).(string)
	return reqID
}

func MergeFields(base []zap.Field, extra []zap.Field) []zap.Field {
	if len(base) == 0 && len(extra) == 0 {
		return nil
	}
	if len(base) == 0 {
		out := make([]zap.Field, len(extra))
		copy(out, extra)
		return out
	}
	if len(extra) == 0 {
		out := make([]zap.Field, len(base))
		copy(out, base)
		return out
	}

	overrideIdx := make(map[string]int, len(extra))
	for i, f := range extra {
		if f.Key != "" {
			overrideIdx[f.Key] = i
		}
	}

	out := make([]zap.Field, 0, len(base)+len(extra))
	replaced := make(map[string]bool, len(extra))
	for _, f := range base {
		if idx, exists := overrideIdx[f.Key]; exists {
			if !replaced[f.Key] {
				out = append(out, extra[idx])
				replaced[f.Key] = true
			}
			continue
		}
		out = append(out, f)
	}
	for i, f := range extra {
		if f.Key != "" {
			if replaced[f.Key] || overrideIdx[f.Key] != i {
				continue
			}
			replaced[f.Key] = true
		}
		out = append(out, f)
	}
	return out
}

func ParseLevel(level string) (zapcore.Level, error) {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "debug":
		return zapcore.DebugLevel, nil
	case "info", "":
		return zapcore.InfoLevel, nil
	case "warn", "warning":
		return zapcore.WarnLevel, nil
	case "error":
		return zapcore.ErrorLevel, nil
	case "dpanic":
		return zapcore.DPanicLevel, nil
	case "panic":
		return zapcore.PanicLevel, nil
	case "fatal":
		return zapcore.FatalLevel, nil
	default:
		return zapcore.InfoLevel, fmt.Errorf("invalid log level: %q", level)
	}
}

func IsTerminal(file *os.File) bool {
	if file == nil {
		return false
	}
	if os.Getenv("NO_COLOR") != "" || strings.EqualFold(os.Getenv("TERM"), "dumb") {
		return false
	}
	info, err := file.Stat()
	if err != nil {
		return false
	}
	return (info.Mode() & os.ModeCharDevice) != 0
}
