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
	"database/sql"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/LeonYoah/stx/internal/config"
)

type runtimeCounter struct {
	ID    uint `gorm:"primaryKey"`
	Value int
}

func TestSQLiteSplitConnPoolConfiguration(t *testing.T) {
	t.Run("file database uses single writer and multi reader pool", func(t *testing.T) {
		database, err := OpenDB(config.DatabaseConfig{
			Type:        DatabaseTypeSQLite,
			SQLitePath:  filepath.Join(t.TempDir(), "split.db"),
			MaxOpenConn: 100,
			MaxIdleConn: 100,
			LogLevel:    "silent",
		})
		if err != nil {
			t.Fatalf("open database: %v", err)
		}
		t.Cleanup(func() {
			_ = CloseDB(database)
		})

		pool, ok := database.Config.ConnPool.(*sqliteSplitConnPool)
		if !ok {
			t.Fatalf("expected *sqliteSplitConnPool, got %T", database.Config.ConnPool)
		}
		if got := pool.writeDB.Stats().MaxOpenConnections; got != 1 {
			t.Fatalf("expected writer max open 1, got %d", got)
		}
		if pool.readDB == nil {
			t.Fatal("expected non-nil read pool for file sqlite database")
		}
		if got := pool.readDB.Stats().MaxOpenConnections; got != defaultSQLiteReadMaxOpenConns {
			t.Fatalf("expected capped reader max open %d, got %d", defaultSQLiteReadMaxOpenConns, got)
		}

		var queryOnly int
		if err := pool.readDB.QueryRow("PRAGMA query_only").Scan(&queryOnly); err != nil {
			t.Fatalf("PRAGMA query_only failed: %v", err)
		}
		if queryOnly != 1 {
			t.Fatalf("expected read pool query_only=1, got %d", queryOnly)
		}
	})

	t.Run("memory database stays single pool", func(t *testing.T) {
		database, err := OpenDB(config.DatabaseConfig{
			Type:       DatabaseTypeSQLite,
			SQLitePath: ":memory:",
			LogLevel:   "silent",
		})
		if err != nil {
			t.Fatalf("open memory database: %v", err)
		}
		t.Cleanup(func() {
			_ = CloseDB(database)
		})

		pool, ok := database.Config.ConnPool.(*sqliteSplitConnPool)
		if !ok {
			t.Fatalf("expected *sqliteSplitConnPool, got %T", database.Config.ConnPool)
		}
		if pool.readDB != nil {
			t.Fatal("expected nil read pool for in-memory sqlite database")
		}
		if got := pool.writeDB.Stats().MaxOpenConnections; got != 1 {
			t.Fatalf("expected memory max open 1, got %d", got)
		}
	})
}

func TestSQLiteSplitConnPool_ParallelReadsWhileWriteTransactionOpen(t *testing.T) {
	database, err := OpenDB(config.DatabaseConfig{
		Type:       DatabaseTypeSQLite,
		SQLitePath: filepath.Join(t.TempDir(), "wal_parallel.db"),
		LogLevel:   "silent",
	})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() {
		_ = CloseDB(database)
	})

	if err := database.AutoMigrate(&runtimeCounter{}); err != nil {
		t.Fatalf("migrate counter: %v", err)
	}
	if err := database.Create(&runtimeCounter{ID: 1, Value: 42}).Error; err != nil {
		t.Fatalf("create counter: %v", err)
	}

	txReady := make(chan struct{})
	releaseTx := make(chan struct{})
	txDone := make(chan error, 1)

	go func() {
		txDone <- database.Transaction(func(tx *gorm.DB) error {
			if err := tx.Exec("UPDATE runtime_counters SET value = 99 WHERE id = 1").Error; err != nil {
				return err
			}
			close(txReady)
			<-releaseTx
			return nil
		})
	}()

	<-txReady

	const readers = 12
	readErrs := make(chan error, readers)
	readVals := make(chan int, readers)
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var row runtimeCounter
			if err := database.Where("id = ?", 1).Take(&row).Error; err != nil {
				readErrs <- err
				return
			}
			readVals <- row.Value
		}()
	}

	readsDone := make(chan struct{})
	go func() {
		wg.Wait()
		close(readsDone)
	}()

	select {
	case <-readsDone:
	case <-time.After(3 * time.Second):
		close(releaseTx)
		t.Fatal("parallel WAL reads blocked while write transaction was held open")
	}

	close(releaseTx)
	if err := <-txDone; err != nil {
		t.Fatalf("write transaction failed: %v", err)
	}
	close(readErrs)
	close(readVals)
	for err := range readErrs {
		t.Fatalf("parallel read failed: %v", err)
	}
	for val := range readVals {
		if val != 42 {
			t.Fatalf("expected committed WAL snapshot value 42 while write tx uncommitted, got %d", val)
		}
	}

	var afterCommit runtimeCounter
	if err := database.Where("id = ?", 1).Take(&afterCommit).Error; err != nil {
		t.Fatalf("post-commit read failed: %v", err)
	}
	if afterCommit.Value != 99 {
		t.Fatalf("expected committed value 99 immediately visible on read pool, got %d", afterCommit.Value)
	}
}

func TestSQLiteSplitConnPool_LegacyDeleteJournalSeamlessUpgrade(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "legacy_delete.db")

	legacyDB, err := sql.Open(sqlite.DriverName, "file:"+dbPath+"?_pragma=journal_mode(DELETE)")
	if err != nil {
		t.Fatalf("open legacy sqlite: %v", err)
	}
	if _, err := legacyDB.Exec("CREATE TABLE runtime_counters (id INTEGER PRIMARY KEY, value INTEGER)"); err != nil {
		_ = legacyDB.Close()
		t.Fatalf("create legacy table: %v", err)
	}
	if _, err := legacyDB.Exec("INSERT INTO runtime_counters (id, value) VALUES (1, 7)"); err != nil {
		_ = legacyDB.Close()
		t.Fatalf("insert legacy row: %v", err)
	}
	var legacyMode string
	if err := legacyDB.QueryRow("PRAGMA journal_mode").Scan(&legacyMode); err != nil {
		_ = legacyDB.Close()
		t.Fatalf("read legacy journal_mode: %v", err)
	}
	if !strings.EqualFold(legacyMode, "delete") {
		_ = legacyDB.Close()
		t.Fatalf("expected legacy journal_mode=delete, got %q", legacyMode)
	}
	if err := legacyDB.Close(); err != nil {
		t.Fatalf("close legacy db: %v", err)
	}

	upgraded, err := OpenDB(config.DatabaseConfig{
		Type:       DatabaseTypeSQLite,
		SQLitePath: dbPath,
		LogLevel:   "silent",
	})
	if err != nil {
		t.Fatalf("OpenDB on legacy DELETE-mode db failed: %v", err)
	}

	var mode string
	if err := upgraded.Raw("PRAGMA journal_mode").Scan(&mode).Error; err != nil {
		_ = CloseDB(upgraded)
		t.Fatalf("check upgraded journal_mode: %v", err)
	}
	if !strings.EqualFold(mode, "wal") {
		_ = CloseDB(upgraded)
		t.Fatalf("expected upgraded journal_mode=wal, got %q", mode)
	}

	var existing runtimeCounter
	if err := upgraded.Where("id = ?", 1).Take(&existing).Error; err != nil {
		_ = CloseDB(upgraded)
		t.Fatalf("read legacy row after upgrade: %v", err)
	}
	if existing.Value != 7 {
		_ = CloseDB(upgraded)
		t.Fatalf("expected legacy value 7, got %d", existing.Value)
	}

	if err := upgraded.Create(&runtimeCounter{ID: 2, Value: 15}).Error; err != nil {
		_ = CloseDB(upgraded)
		t.Fatalf("insert row after upgrade: %v", err)
	}
	var inserted runtimeCounter
	if err := upgraded.Where("id = ?", 2).Take(&inserted).Error; err != nil {
		_ = CloseDB(upgraded)
		t.Fatalf("read inserted row from read pool: %v", err)
	}
	if inserted.Value != 15 {
		_ = CloseDB(upgraded)
		t.Fatalf("expected value 15, got %d", inserted.Value)
	}
	if err := CloseDB(upgraded); err != nil {
		t.Fatalf("CloseDB failed: %v", err)
	}
}

func TestIsSQLiteReadOnlyQuery(t *testing.T) {
	cases := []struct {
		sql  string
		want bool
	}{
		{"SELECT * FROM hosts WHERE id = ?", true},
		{"  \n\tselect count(*) from clusters", true},
		{"/* trace */ SELECT id FROM hosts", true},
		{"-- note\nSELECT id FROM hosts", true},
		{"WITH cte AS (SELECT id FROM hosts) SELECT * FROM cte", true},
		{"WITH cte AS (SELECT 'INSERT' AS op) SELECT * FROM cte", true},
		{"INSERT INTO hosts (name) VALUES (?) RETURNING id", false},
		{"UPDATE hosts SET status = ? WHERE id = ?", false},
		{"DELETE FROM hosts WHERE id = ?", false},
		{"PRAGMA journal_mode", false},
		{"CREATE TABLE t (id INTEGER)", false},
		{"WITH cte AS (SELECT 1) DELETE FROM hosts", false},
	}
	for _, tc := range cases {
		if got := isSQLiteReadOnlyQuery(tc.sql); got != tc.want {
			t.Fatalf("isSQLiteReadOnlyQuery(%q) = %v, want %v", tc.sql, got, tc.want)
		}
	}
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
	t.Cleanup(func() {
		_ = CloseDB(database)
	})
	if err := database.AutoMigrate(&runtimeCounter{}); err != nil {
		t.Fatalf("migrate counter: %v", err)
	}
	if err := database.Create(&runtimeCounter{ID: 1}).Error; err != nil {
		t.Fatalf("create counter: %v", err)
	}

	const workers = 8
	const iterations = 10
	errs := make(chan error, workers*iterations*2)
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
				var snapshot int
				errs <- database.Raw("SELECT value FROM runtime_counters WHERE id = 1").Scan(&snapshot).Error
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
