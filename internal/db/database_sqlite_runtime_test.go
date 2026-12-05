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
	"sync"
	"testing"

	"github.com/LeonYoah/stx/internal/config"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

type runtimeCounter struct {
	ID    uint `gorm:"primaryKey"`
	Value int
}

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

func TestSQLiteConcurrentReadWriteTransactions(t *testing.T) {
	database, err := OpenDB(config.DatabaseConfig{
		Type:        DatabaseTypeSQLite,
		SQLitePath:  filepath.Join(t.TempDir(), "concurrent.db"),
		MaxOpenConn: 100,
		MaxIdleConn: 100,
		LogLevel:    "silent",
	})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	sqlDB, err := database.DB()
	if err != nil {
		t.Fatalf("get sql db: %v", err)
	}
	if got := sqlDB.Stats().MaxOpenConnections; got != 16 {
		t.Fatalf("expected capped max open 16, got %d", got)
	}
	if err := database.AutoMigrate(&runtimeCounter{}); err != nil {
		t.Fatalf("migrate counter: %v", err)
	}
	if err := database.Create(&runtimeCounter{ID: 1}).Error; err != nil {
		t.Fatalf("create counter: %v", err)
	}

	const workers = 8
	const iterations = 5
	errs := make(chan error, workers*iterations)
	var wg sync.WaitGroup
	for worker := 0; worker < workers; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for iteration := 0; iteration < iterations; iteration++ {
				errs <- database.Transaction(func(tx *gorm.DB) error {
					var value int
					if err := tx.Raw("SELECT value FROM runtime_counters WHERE id = 1").Scan(&value).Error; err != nil {
						return err
					}
					return tx.Exec("UPDATE runtime_counters SET value = value + 1 WHERE id = 1").Error
				})
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent transaction: %v", err)
		}
	}
	var value int
	if err := database.Raw("SELECT value FROM runtime_counters WHERE id = 1").Scan(&value).Error; err != nil {
		t.Fatalf("read counter: %v", err)
	}
	if value != workers*iterations {
		t.Fatalf("expected counter %d, got %d", workers*iterations, value)
	}
}
