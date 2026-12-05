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
	"sync"

	"github.com/LeonYoah/stx/internal/config"
	"github.com/LeonYoah/stx/internal/pkg/logx"
	"go.uber.org/zap"
)

type Options struct {
	Level      string
	Format     string
	Output     string
	FilePath   string
	MaxSize    int
	MaxAge     int
	MaxBackups int
	Compress   bool
}

var (
	mu           sync.RWMutex
	baseLogger   *zap.Logger
	callerLogger *zap.Logger
	fallbackOnce sync.Once
	fallbackBase *zap.Logger
	fallbackCall *zap.Logger
	stdLogUndo   func()
)

func Init() error {
	var opts Options
	if config.Config != nil {
		opts = Options{
			Level:      config.Config.Log.Level,
			Format:     config.Config.Log.Format,
			Output:     config.Config.Log.Output,
			FilePath:   config.Config.Log.FilePath,
			MaxSize:    config.Config.Log.MaxSize,
			MaxAge:     config.Config.Log.MaxAge,
			MaxBackups: config.Config.Log.MaxBackups,
			Compress:   config.Config.Log.Compress,
		}
	}
	return InitWithOptions(opts)
}

func InitWithOptions(opts Options) error {
	core, err := buildCore(opts)
	if err != nil {
		return err
	}

	builtBase := zap.New(core, zap.AddCaller())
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

func Zap() *zap.Logger {
	return getBaseLogger()
}

func Named(name string) *zap.Logger {
	return getBaseLogger().Named(name)
}

func WithFields(ctx context.Context, fields ...zap.Field) context.Context {
	return logx.WithFields(ctx, fields...)
}

func WithRequestID(ctx context.Context, requestID string) context.Context {
	return logx.WithRequestID(ctx, requestID)
}

func RequestIDFromContext(ctx context.Context) string {
	return logx.RequestIDFromContext(ctx)
}

func Debug(ctx context.Context, msg string, fields ...zap.Field) {
	getCallerLogger().Debug(msg, buildFields(ctx, fields)...)
}

func Info(ctx context.Context, msg string, fields ...zap.Field) {
	getCallerLogger().Info(msg, buildFields(ctx, fields)...)
}

func Warn(ctx context.Context, msg string, fields ...zap.Field) {
	getCallerLogger().Warn(msg, buildFields(ctx, fields)...)
}

func Error(ctx context.Context, msg string, fields ...zap.Field) {
	getCallerLogger().Error(msg, buildFields(ctx, fields)...)
}

func DebugF(ctx context.Context, format string, args ...interface{}) {
	getCallerLogger().Debug(fmt.Sprintf(format, args...), buildFields(ctx, nil)...)
}

func InfoF(ctx context.Context, format string, args ...interface{}) {
	getCallerLogger().Info(fmt.Sprintf(format, args...), buildFields(ctx, nil)...)
}

func WarnF(ctx context.Context, format string, args ...interface{}) {
	getCallerLogger().Warn(fmt.Sprintf(format, args...), buildFields(ctx, nil)...)
}

func ErrorF(ctx context.Context, format string, args ...interface{}) {
	getCallerLogger().Error(fmt.Sprintf(format, args...), buildFields(ctx, nil)...)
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
		core := buildDefaultStdoutCore()
		fallbackBase = zap.New(core, zap.AddCaller())
		fallbackCall = fallbackBase.WithOptions(zap.AddCallerSkip(1))
	})
}
