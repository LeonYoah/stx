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
	"path/filepath"
	"testing"

	"github.com/LeonYoah/stx/internal/config"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestConfigureSQLiteRuntimePool(t *testing.T) {
	open := func(path string) *gorm.DB {
		database, err := gorm.Open(sqlite.Open(path), &gorm.Config{})
		if err != nil {
			t.Fatalf("open sqlite: %v", err)
		}
		return database
	}

	t.Run("file database allows concurrent readers", func(t *testing.T) {
		database := open(filepath.Join(t.TempDir(), "test.db"))
		if err := configureSQLiteRuntime(database, config.DatabaseConfig{}); err != nil {
			t.Fatalf("configure sqlite runtime: %v", err)
		}
		sqlDB, err := database.DB()
		if err != nil {
			t.Fatalf("get sql db: %v", err)
		}
		if got := sqlDB.Stats().MaxOpenConnections; got != 16 {
			t.Fatalf("expected default max open 16, got %d", got)
		}
	})

	t.Run("memory database stays single connection", func(t *testing.T) {
		database := open(":memory:")
		if err := configureSQLiteRuntime(database, config.DatabaseConfig{SQLitePath: ":memory:"}); err != nil {
			t.Fatalf("configure sqlite runtime: %v", err)
		}
		sqlDB, err := database.DB()
		if err != nil {
			t.Fatalf("get sql db: %v", err)
		}
		if got := sqlDB.Stats().MaxOpenConnections; got != 1 {
			t.Fatalf("expected memory max open 1, got %d", got)
		}
	})
}
