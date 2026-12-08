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
package db

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	appLogger "github.com/LeonYoah/stx/internal/logger"
	"go.uber.org/zap"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

const (
	defaultSlowSQLThreshold = 200 * time.Millisecond
	maxLoggedSQLLength      = 2048
)

type QueryEvent struct {
	Elapsed   time.Duration
	Err       error
	Slow      bool
	Rows      int64
	Op        string
	SQL       string
	RequestID string
	Timestamp time.Time
}

type QueryObserver func(ev QueryEvent)

var (
	queryObserverPtr atomic.Pointer[QueryObserver]
	sensitiveSQLRe   = regexp.MustCompile(`(?i)((?:password|passwd|secret|token|kubeconfig|private_key|api_key|access_key|token_hash|password_hash|ssh_key|ca_cert)[^=,\s]*\s*=\s*)'(?:''|[^'])*'`)
)

func SetQueryObserver(fn QueryObserver) {
	if fn == nil {
		queryObserverPtr.Store(nil)
		return
	}
	queryObserverPtr.Store(&fn)
}

func observeSQLQuery(ev QueryEvent) {
	if p := queryObserverPtr.Load(); p != nil && *p != nil {
		(*p)(ev)
	}
}

func sqlOpOf(sql string) string {
	trimmed := strings.TrimSpace(sql)
	if trimmed == "" {
		return "other"
	}
	end := strings.IndexAny(trimmed, " \t\r\n(")
	word := trimmed
	if end > 0 {
		word = trimmed[:end]
	}
	switch strings.ToLower(word) {
	case "select":
		return "select"
	case "insert":
		return "insert"
	case "update":
		return "update"
	case "delete":
		return "delete"
	case "begin", "commit", "rollback", "savepoint":
		return "tx"
	default:
		return "other"
	}
}

func sanitizeSQLForLog(raw string) string {
	sanitized := sensitiveSQLRe.ReplaceAllString(raw, `${1}'[REDACTED]'`)
	if len(sanitized) <= maxLoggedSQLLength {
		return sanitized
	}
	return sanitized[:maxLoggedSQLLength] + "...(truncated)"
}

type zapGormLogger struct {
	level         gormlogger.LogLevel
	slowThreshold time.Duration
}

func newZapGormLogger(level gormlogger.LogLevel, slowThreshold time.Duration) gormlogger.Interface {
	if slowThreshold <= 0 {
		slowThreshold = defaultSlowSQLThreshold
	}
	return &zapGormLogger{
		level:         level,
		slowThreshold: slowThreshold,
	}
}

func (l *zapGormLogger) LogMode(level gormlogger.LogLevel) gormlogger.Interface {
	return &zapGormLogger{
		level:         level,
		slowThreshold: l.slowThreshold,
	}
}

func (l *zapGormLogger) Info(ctx context.Context, msg string, data ...interface{}) {
	if l.level >= gormlogger.Info {
		appLogger.Info(ctx, strings.TrimSpace(fmt.Sprintf(msg, data...)), zap.String("component", "gorm"))
	}
}

func (l *zapGormLogger) Warn(ctx context.Context, msg string, data ...interface{}) {
	if l.level >= gormlogger.Warn {
		appLogger.Warn(ctx, strings.TrimSpace(fmt.Sprintf(msg, data...)), zap.String("component", "gorm"))
	}
}

func (l *zapGormLogger) Error(ctx context.Context, msg string, data ...interface{}) {
	if l.level >= gormlogger.Error {
		appLogger.Error(ctx, strings.TrimSpace(fmt.Sprintf(msg, data...)), zap.String("component", "gorm"))
	}
}

func (l *zapGormLogger) Trace(ctx context.Context, begin time.Time, fc func() (sql string, rowsAffected int64), err error) {
	elapsed := time.Since(begin)
	threshold := l.slowThreshold
	if threshold <= 0 {
		threshold = defaultSlowSQLThreshold
	}
	isErr := err != nil && !errors.Is(err, gorm.ErrRecordNotFound)
	isSlow := elapsed >= threshold

	ev := QueryEvent{
		Elapsed:   elapsed,
		Err:       err,
		Slow:      isSlow,
		Timestamp: begin,
	}
	if isSlow || isErr {
		sql, rows := fc()
		ev.Rows = rows
		ev.Op = sqlOpOf(sql)
		ev.SQL = sanitizeSQLForLog(sql)
		ev.RequestID = appLogger.RequestIDFromContext(ctx)
	} else {
		ev.Op = "other"
	}
	observeSQLQuery(ev)

	if l.level <= gormlogger.Silent {
		return
	}
	switch {
	case isErr && l.level >= gormlogger.Error:
		appLogger.Error(ctx, "sql execution failed",
			zap.Duration("elapsed", elapsed),
			zap.Int64("rows", ev.Rows),
			zap.String("sql", ev.SQL),
			zap.Bool("slow", isSlow),
			zap.Error(err),
		)
	case isSlow && l.level >= gormlogger.Warn:
		appLogger.Warn(ctx, "slow sql query",
			zap.Duration("elapsed", elapsed),
			zap.Int64("rows", ev.Rows),
			zap.String("sql", ev.SQL),
		)
	case l.level >= gormlogger.Info:
		sql, rows := fc()
		appLogger.Debug(ctx, "sql query",
			zap.Duration("elapsed", elapsed),
			zap.Int64("rows", rows),
			zap.String("sql", sanitizeSQLForLog(sql)),
		)
	}
}

