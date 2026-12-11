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
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"github.com/LeonYoah/stx/internal/config"
)

func TestTrace_SlowAndErrorCarriesBothSignals(t *testing.T) {
	var events []QueryEvent
	SetQueryObserver(func(ev QueryEvent) {
		events = append(events, ev)
	})
	defer SetQueryObserver(nil)

	l := newZapGormLogger(gormlogger.Silent, time.Millisecond)
	slowErr := errors.New("database is locked")
	l.Trace(context.Background(), time.Now().Add(-50*time.Millisecond), func() (string, int64) {
		return "UPDATE hosts SET name='x' WHERE id=1", 1
	}, slowErr)

	if len(events) != 1 {
		t.Fatalf("expected 1 event, got %d", len(events))
	}
	ev := events[0]
	if !ev.Slow {
		t.Fatal("expected slow=true on a slow erroring query")
	}
	if ev.Err == nil {
		t.Fatal("expected error preserved on the event")
	}
	if ev.Op != "update" {
		t.Fatalf("expected op=update, got %q", ev.Op)
	}
	if ev.SQL == "" {
		t.Fatal("expected sanitized SQL captured for slow/error query")
	}
	if ev.Rows != 1 {
		t.Fatalf("expected rows=1, got %d", ev.Rows)
	}
}

func TestTrace_FastQuerySkipsSQLCapture(t *testing.T) {
	var events []QueryEvent
	SetQueryObserver(func(ev QueryEvent) {
		events = append(events, ev)
	})
	defer SetQueryObserver(nil)

	l := newZapGormLogger(gormlogger.Silent, time.Hour)
	fcCalls := 0
	l.Trace(context.Background(), time.Now(), func() (string, int64) {
		fcCalls++
		return "SELECT * FROM hosts", 7
	}, nil)

	if len(events) != 1 {
		t.Fatalf("expected 1 event, got %d", len(events))
	}
	if events[0].Slow {
		t.Fatal("fast query must not be marked slow")
	}
	if events[0].SQL != "" {
		t.Fatalf("fast query must skip SQL capture, got %q", events[0].SQL)
	}
	if fcCalls != 0 {
		t.Fatalf("fc() must not run for fast silent queries, ran %d times", fcCalls)
	}
}

func TestSQLOpOf(t *testing.T) {
	cases := map[string]string{
		"SELECT * FROM t":        "select",
		"  insert into t":        "insert",
		"UPDATE t SET a=1":       "update",
		"DELETE FROM t":          "delete",
		"BEGIN":                  "tx",
		"commit":                 "tx",
		"ROLLBACK":               "tx",
		"CREATE TABLE x (a int)": "other",
		"":                       "other",
	}
	for sql, want := range cases {
		if got := sqlOpOf(sql); got != want {
			t.Fatalf("sqlOpOf(%q) = %q, want %q", sql, got, want)
		}
	}
}

func TestTrace_SensitiveSQLRedactedInEvent(t *testing.T) {
	var events []QueryEvent
	SetQueryObserver(func(ev QueryEvent) {
		events = append(events, ev)
	})
	defer SetQueryObserver(nil)

	l := newZapGormLogger(gormlogger.Silent, time.Millisecond)
	l.Trace(context.Background(), time.Now().Add(-50*time.Millisecond), func() (string, int64) {
		return "UPDATE users SET password_hash='supersecret' WHERE id=1", 1
	}, nil)

	if len(events) != 1 {
		t.Fatalf("expected 1 event, got %d", len(events))
	}
	if got := events[0].SQL; got == "" || strings.Contains(got, "supersecret") {
		t.Fatalf("expected redacted SQL, got %q", got)
	}
}

func TestTrace_DefaultSlowThresholdIsOneSecond(t *testing.T) {
	var events []QueryEvent
	SetQueryObserver(func(ev QueryEvent) {
		events = append(events, ev)
	})
	defer SetQueryObserver(nil)

	l := newZapGormLogger(gormlogger.Silent, 0)
	l.Trace(context.Background(), time.Now().Add(-500*time.Millisecond), func() (string, int64) {
		return "SELECT 1", 1
	}, nil)
	l.Trace(context.Background(), time.Now().Add(-1200*time.Millisecond), func() (string, int64) {
		return "SELECT 2", 1
	}, nil)

	if len(events) != 2 {
		t.Fatalf("expected 2 events, got %d", len(events))
	}
	if events[0].Slow {
		t.Fatal("500ms query must not be marked slow under 1s default threshold")
	}
	if !events[1].Slow {
		t.Fatal("1200ms query must be marked slow under 1s default threshold")
	}
}

func TestDBStatsTargets_SQLiteSplitPools(t *testing.T) {
	database := openSplitPoolTestDB(t)
	targets := DBStatsTargets(database)
	if len(targets) != 2 {
		t.Fatalf("expected write+read pools, got %d targets", len(targets))
	}
	names := map[string]bool{}
	for _, target := range targets {
		names[target.Name] = true
		if target.DB == nil {
			t.Fatal("expected non-nil *sql.DB handle")
		}
	}
	if !names["stx_write"] || !names["stx_read"] {
		t.Fatalf("expected stx_write/stx_read names, got %v", names)
	}
}

func openSplitPoolTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	database, err := OpenDB(config.DatabaseConfig{
		Enabled:    true,
		Type:       DatabaseTypeSQLite,
		SQLitePath: filepath.Join(t.TempDir(), "split.db"),
		LogLevel:   "silent",
	})
	if err != nil {
		t.Fatalf("OpenDB failed: %v", err)
	}
	return database
}
