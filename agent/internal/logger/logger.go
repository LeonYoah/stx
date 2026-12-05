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
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/LeonYoah/stx/agent/internal/config"
	"github.com/LeonYoah/stx/internal/pkg/logx"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"gopkg.in/natefinch/lumberjack.v2"
)

var (
	mu           sync.RWMutex
	baseLogger   *zap.Logger
	callerLogger *zap.Logger
	fallbackOnce sync.Once
	fallbackBase *zap.Logger
	fallbackCall *zap.Logger
	stdLogUndo   func()
)

func localLocation() *time.Location {
	return time.Local
}

func Init(cfg *config.Config) error {
	if cfg == nil {
		return fmt.Errorf("nil config")
	}

	logPath := cfg.Log.File
	if logPath == "" {
		logPath = config.DefaultLogFile
	}

	logDir := filepath.Dir(logPath)
	if err := os.MkdirAll(logDir, 0755); err != nil {
		return fmt.Errorf("[AgentLogger] create log dir err: %w", err)
	}

	fileWriter := &lumberjack.Logger{
		Filename:   logPath,
		MaxSize:    cfg.Log.MaxSize,
		MaxBackups: cfg.Log.MaxBackups,
		MaxAge:     cfg.Log.MaxAge,
		Compress:   false,
	}

	level, err := logx.ParseLevel(cfg.Log.Level)
	if err != nil {
		level = zapcore.InfoLevel
	}

	useJSON := strings.EqualFold(strings.TrimSpace(cfg.Log.Format), "json")
	var consoleEnc, fileEnc zapcore.Encoder
	if useJSON {
		consoleEnc = logx.NewJSONEncoder(localLocation)
		fileEnc = logx.NewJSONEncoder(localLocation)
	} else {
		consoleEnc = logx.NewConsoleEncoder(logx.IsTerminal(os.Stdout), localLocation)
		fileEnc = logx.NewConsoleEncoder(false, localLocation)
	}

	consoleCore := zapcore.NewCore(
		consoleEnc,
		zapcore.AddSync(os.Stdout),
		level,
	)
	fileCore := zapcore.NewCore(
		fileEnc,
		zapcore.AddSync(fileWriter),
		level,
	)

	builtBase := zap.New(zapcore.NewTee(consoleCore, fileCore), zap.AddCaller())
	builtCaller := builtBase.WithOptions(zap.AddCallerSkip(1))

	mu.Lock()
	if stdLogUndo != nil {
		stdLogUndo()
	}
	baseLogger = builtBase
	callerLogger = builtCaller
	stdLogUndo = zap.RedirectStdLog(builtBase.Named("stdlib"))
	mu.Unlock()
	return nil
}

func Sync() error {
	return getBaseLogger().Sync()
}

func L() *zap.SugaredLogger {
	return getBaseLogger().Sugar()
}

func WithFields(ctx context.Context, fields ...zap.Field) context.Context {
	return logx.WithFields(ctx, fields...)
}

func Debug(ctx context.Context, msg string, fields ...zap.Field) {
	getCallerLogger().Debug(msg, logx.MergeFields(logx.FieldsFromContext(ctx), fields)...)
}

func Info(ctx context.Context, msg string, fields ...zap.Field) {
	getCallerLogger().Info(msg, logx.MergeFields(logx.FieldsFromContext(ctx), fields)...)
}

func Warn(ctx context.Context, msg string, fields ...zap.Field) {
	getCallerLogger().Warn(msg, logx.MergeFields(logx.FieldsFromContext(ctx), fields)...)
}

func Error(ctx context.Context, msg string, fields ...zap.Field) {
	getCallerLogger().Error(msg, logx.MergeFields(logx.FieldsFromContext(ctx), fields)...)
}

func DebugF(ctx context.Context, format string, args ...interface{}) {
	getCallerLogger().Debug(fmt.Sprintf(format, args...), logx.FieldsFromContext(ctx)...)
}

func InfoF(ctx context.Context, format string, args ...interface{}) {
	getCallerLogger().Info(fmt.Sprintf(format, args...), logx.FieldsFromContext(ctx)...)
}

func WarnF(ctx context.Context, format string, args ...interface{}) {
	getCallerLogger().Warn(fmt.Sprintf(format, args...), logx.FieldsFromContext(ctx)...)
}

func ErrorF(ctx context.Context, format string, args ...interface{}) {
	getCallerLogger().Error(fmt.Sprintf(format, args...), logx.FieldsFromContext(ctx)...)
}

func getBaseLogger() *zap.Logger {
	mu.RLock()
	l := baseLogger
	mu.RUnlock()
	if l != nil {
		return l
	}
	ensureFallback()
	return fallbackBase
}

func getCallerLogger() *zap.Logger {
	mu.RLock()
	l := callerLogger
	mu.RUnlock()
	if l != nil {
		return l
	}
	ensureFallback()
	return fallbackCall
}

func ensureFallback() {
	fallbackOnce.Do(func() {
		core := zapcore.NewCore(
			logx.NewConsoleEncoder(logx.IsTerminal(os.Stdout), localLocation),
			zapcore.AddSync(os.Stdout),
			zapcore.InfoLevel,
		)
		fallbackBase = zap.New(core, zap.AddCaller())
		fallbackCall = fallbackBase.WithOptions(zap.AddCallerSkip(1))
	})
}
