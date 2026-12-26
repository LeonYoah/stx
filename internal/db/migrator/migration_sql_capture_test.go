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
package migrator

import (
	"context"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm/logger"
)

type migrationSQLCaptureState struct {
	mu         sync.Mutex
	statements []string
}

type migrationSQLCaptureLogger struct {
	logger.Interface
	state *migrationSQLCaptureState
}

func newMigrationSQLCaptureLogger() *migrationSQLCaptureLogger {
	return &migrationSQLCaptureLogger{
		Interface: logger.Discard.LogMode(logger.Info),
		state:     &migrationSQLCaptureState{},
	}
}

func (l *migrationSQLCaptureLogger) LogMode(level logger.LogLevel) logger.Interface {
	return &migrationSQLCaptureLogger{
		Interface: l.Interface.LogMode(level),
		state:     l.state,
	}
}

func (l *migrationSQLCaptureLogger) Trace(_ context.Context, _ time.Time, fc func() (string, int64), _ error) {
	sql, _ := fc()
	l.state.mu.Lock()
	l.state.statements = append(l.state.statements, sql)
	l.state.mu.Unlock()
}

func (l *migrationSQLCaptureLogger) reset() {
	l.state.mu.Lock()
	l.state.statements = nil
	l.state.mu.Unlock()
}

func (l *migrationSQLCaptureLogger) countContaining(parts ...string) int {
	l.state.mu.Lock()
	defer l.state.mu.Unlock()
	count := 0
	for _, statement := range l.state.statements {
		matched := true
		for _, part := range parts {
			if !strings.Contains(statement, part) {
				matched = false
				break
			}
		}
		if matched {
			count++
		}
	}
	return count
}
