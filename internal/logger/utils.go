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

package logger

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/LeonYoah/stx/internal/pkg/logx"
	"github.com/LeonYoah/stx/internal/pkg/timex"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"gopkg.in/natefinch/lumberjack.v2"
)

func buildCore(opts Options) (zapcore.Core, error) {
	level, err := logx.ParseLevel(opts.Level)
	if err != nil {
		return nil, fmt.Errorf("[Logger] %w", err)
	}

	output := strings.ToLower(strings.TrimSpace(opts.Output))
	if output == "" {
		output = "stdout"
	}
	format := strings.ToLower(strings.TrimSpace(opts.Format))

	var cores []zapcore.Core

	if output == "file" || output == "both" {
		logPath := strings.TrimSpace(opts.FilePath)
		if logPath == "" {
			logPath = "./logs/stx.log"
		}
		logDir := filepath.Dir(logPath)
		if err := os.MkdirAll(logDir, 0750); err != nil {
			return nil, fmt.Errorf("[Logger] create log file dir err: %w", err)
		}

		fileWriter := &lumberjack.Logger{
			Filename:   logPath,
			MaxSize:    opts.MaxSize,
			MaxBackups: opts.MaxBackups,
			MaxAge:     opts.MaxAge,
			Compress:   opts.Compress,
		}
		var fileEnc zapcore.Encoder
		if format == "json" {
			fileEnc = logx.NewJSONEncoder(timex.DisplayLocation)
		} else {
			fileEnc = logx.NewConsoleEncoder(false, timex.DisplayLocation)
		}
		cores = append(cores, zapcore.NewCore(fileEnc, zapcore.AddSync(fileWriter), level))
	}

	if output == "stdout" || output == "both" || len(cores) == 0 {
		var stdoutEnc zapcore.Encoder
		if format == "json" {
			stdoutEnc = logx.NewJSONEncoder(timex.DisplayLocation)
		} else {
			stdoutEnc = logx.NewConsoleEncoder(logx.IsTerminal(os.Stdout), timex.DisplayLocation)
		}
		cores = append(cores, zapcore.NewCore(stdoutEnc, zapcore.AddSync(os.Stdout), level))
	}

	if len(cores) == 1 {
		return cores[0], nil
	}
	return zapcore.NewTee(cores...), nil
}

func buildDefaultStdoutCore() zapcore.Core {
	enc := logx.NewConsoleEncoder(logx.IsTerminal(os.Stdout), timex.DisplayLocation)
	return zapcore.NewCore(enc, zapcore.AddSync(os.Stdout), zapcore.InfoLevel)
}

func buildFields(ctx context.Context, callFields []zap.Field) []zap.Field {
	var traceFields []zap.Field
	if ctx != nil {
		sc := trace.SpanFromContext(ctx).SpanContext()
		if sc.IsValid() {
			traceFields = append(traceFields,
				zap.String("trace_id", sc.TraceID().String()),
				zap.String("span_id", sc.SpanID().String()),
			)
		} else if reqID := logx.RequestIDFromContext(ctx); reqID != "" {
			traceFields = append(traceFields, zap.String("req_id", reqID))
		}
	}
	ctxFields := logx.FieldsFromContext(ctx)
	base := logx.MergeFields(traceFields, ctxFields)
	return logx.MergeFields(base, callFields)
}
