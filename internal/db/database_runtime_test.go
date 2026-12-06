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
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/LeonYoah/stx/internal/config"
	"gorm.io/gorm"
)

func TestBuildDSN_EscapesSpecialCharacters(t *testing.T) {
	mysqlDSN := buildMySQLDSN(config.DatabaseConfig{
		Host:     "127.0.0.1",
		Port:     3306,
		Username: "stx",
		Password: "p@ss/w:o?rd#1&2",
		Database: "stx_db",
	})
	if !strings.Contains(mysqlDSN, "parseTime=true") || !strings.Contains(mysqlDSN, "timeout=10s") {
		t.Fatalf("unexpected mysql DSN: %s", mysqlDSN)
	}

	pgDSN := buildPostgresDSN(config.DatabaseConfig{
		Host:     "127.0.0.1",
		Port:     5432,
		Username: "stx",
		Password: "p@ss/w:o?rd#1&2",
		Database: "stx_db",
		SSLMode:  "require",
	})
	if !strings.Contains(pgDSN, "sslmode=require") || !strings.Contains(pgDSN, "connect_timeout=10") {
		t.Fatalf("unexpected postgres DSN: %s", pgDSN)
	}
	if strings.Contains(pgDSN, "p@ss/w:o?rd#1&2") {
		t.Fatalf("postgres password should be URL-escaped: %s", pgDSN)
	}

	sqliteDSN := buildSQLiteDSN("/tmp/stx.db")
	for _, want := range []string{"_txlock=immediate", "_pragma=journal_mode(WAL)", "_pragma=temp_store(MEMORY)", "_pragma=cache_size(-32000)"} {
		if !strings.Contains(sqliteDSN, want) {
			t.Fatalf("sqlite DSN missing %s: %s", want, sqliteDSN)
		}
	}
}

func TestSanitizeSQLForLog(t *testing.T) {
	raw := "UPDATE auth_users SET password_hash = 'super-secret-value', k8s_token = 'tok-123' WHERE id = 1"
	got := sanitizeSQLForLog(raw)
	if strings.Contains(got, "super-secret-value") || strings.Contains(got, "tok-123") {
		t.Fatalf("sensitive values leaked in sanitized SQL: %s", got)
	}
	if !strings.Contains(got, "'[REDACTED]'") {
		t.Fatalf("expected redaction marker in SQL: %s", got)
	}

	longSQL := "SELECT '" + strings.Repeat("a", maxLoggedSQLLength+500) + "'"
	truncated := sanitizeSQLForLog(longSQL)
	if !strings.HasSuffix(truncated, "...(truncated)") || len(truncated) > maxLoggedSQLLength+32 {
		t.Fatalf("expected truncated SQL, got len=%d", len(truncated))
	}
}

func TestOpenDB_TranslateErrorAndQueryObserver(t *testing.T) {
	type uniqueItem struct {
		ID   uint   `gorm:"primaryKey"`
		Code string `gorm:"size:64;uniqueIndex"`
	}

	var observed atomic.Int64
	SetQueryObserver(func(_ time.Duration, _ error, _ bool) {
		observed.Add(1)
	})
	defer SetQueryObserver(nil)

	database, err := OpenDB(config.DatabaseConfig{
		Enabled:    true,
		Type:       DatabaseTypeSQLite,
		SQLitePath: filepath.Join(t.TempDir(), "runtime.db"),
		LogLevel:   "silent",
	})
	if err != nil {
		t.Fatalf("OpenDB failed: %v", err)
	}
	if err := database.AutoMigrate(&uniqueItem{}); err != nil {
		t.Fatalf("AutoMigrate failed: %v", err)
	}
	if err := database.Create(&uniqueItem{Code: "dup"}).Error; err != nil {
		t.Fatalf("first insert failed: %v", err)
	}
	err = database.Create(&uniqueItem{Code: "dup"}).Error
	if !errors.Is(err, gorm.ErrDuplicatedKey) {
		t.Fatalf("expected gorm.ErrDuplicatedKey, got: %v", err)
	}
	if observed.Load() == 0 {
		t.Fatal("expected query observer to record queries even in silent log mode")
	}
}

func TestOpenDB_SQLitePragmasAndConcurrentReadWrite(t *testing.T) {
	type counterRow struct {
		ID   uint   `gorm:"primaryKey"`
		Name string `gorm:"size:64;index"`
		Val  int
	}

	database, err := OpenDB(config.DatabaseConfig{
		Enabled:    true,
		Type:       DatabaseTypeSQLite,
		SQLitePath: filepath.Join(t.TempDir(), "concurrent.db"),
		LogLevel:   "silent",
	})
	if err != nil {
		t.Fatalf("OpenDB failed: %v", err)
	}
	t.Cleanup(func() {
		_ = CloseDB(database)
	})

	var journalMode string
	if err := database.Raw("PRAGMA journal_mode").Scan(&journalMode).Error; err != nil {
		t.Fatalf("PRAGMA journal_mode failed: %v", err)
	}
	if !strings.EqualFold(journalMode, "wal") {
		t.Fatalf("expected WAL journal mode, got %q", journalMode)
	}

	var foreignKeys int
	if err := database.Raw("PRAGMA foreign_keys").Scan(&foreignKeys).Error; err != nil {
		t.Fatalf("PRAGMA foreign_keys failed: %v", err)
	}
	if foreignKeys != 1 {
		t.Fatalf("expected foreign_keys=1, got %d", foreignKeys)
	}

	if err := database.AutoMigrate(&counterRow{}); err != nil {
		t.Fatalf("AutoMigrate failed: %v", err)
	}

	const workers = 8
	const opsPerWorker = 20
	errCh := make(chan error, workers*opsPerWorker*2)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		workerID := w
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < opsPerWorker; i++ {
				row := counterRow{Name: fmt.Sprintf("w%d-%d", workerID, i), Val: i}
				if createErr := database.Create(&row).Error; createErr != nil {
					errCh <- createErr
					return
				}
				var count int64
				if readErr := database.Model(&counterRow{}).Where("name = ?", row.Name).Count(&count).Error; readErr != nil {
					errCh <- readErr
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent sqlite operation failed: %v", err)
	}

	var total int64
	if err := database.Model(&counterRow{}).Count(&total).Error; err != nil {
		t.Fatalf("final count failed: %v", err)
	}
	if total != workers*opsPerWorker {
		t.Fatalf("expected %d rows, got %d", workers*opsPerWorker, total)
	}
}
