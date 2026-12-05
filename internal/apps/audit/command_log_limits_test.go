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

package audit

import (
	"context"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestCreateCommandLogTruncatesLargeFieldsAndSkipsVolatileProbe(t *testing.T) {
	database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := database.AutoMigrate(&CommandLog{}); err != nil {
		t.Fatalf("migrate command logs: %v", err)
	}
	repo := NewRepository(database)
	ctx := context.Background()
	large := strings.Repeat("a", commandLogTextMaxBytes+1000)
	log := &CommandLog{
		CommandID:   "large-command",
		AgentID:     "agent-1",
		CommandType: "sync_job_logs",
		Parameters:  CommandParameters{"payload": strings.Repeat("p", commandLogParametersMaxBytes+1000)},
		Output:      large,
		Error:       large,
		Status:      CommandStatusSuccess,
	}
	if err := repo.CreateCommandLog(ctx, log); err != nil {
		t.Fatalf("create command log: %v", err)
	}
	stored, err := repo.GetCommandLogByCommandID(ctx, "large-command")
	if err != nil {
		t.Fatalf("load command log: %v", err)
	}
	if len(stored.Output) > commandLogTextMaxBytes || len(stored.Error) > commandLogTextMaxBytes {
		t.Fatalf("large text was not truncated: output=%d error=%d", len(stored.Output), len(stored.Error))
	}
	if !strings.Contains(stored.Output, "truncated") {
		t.Fatalf("truncation marker missing: %q", stored.Output[len(stored.Output)-80:])
	}

	probe := &CommandLog{CommandID: "probe-command", AgentID: "agent-1", CommandType: "check_process", Status: CommandStatusSuccess}
	if err := repo.CreateCommandLog(ctx, probe); err != nil {
		t.Fatalf("create probe command log: %v", err)
	}
	if _, err := repo.GetCommandLogByCommandID(ctx, "probe-command"); err == nil {
		t.Fatal("volatile probe should not be stored")
	}

	owner := uint(7)
	manual := &CommandLog{CommandID: "manual-probe", AgentID: "agent-1", CommandType: "check_process", Status: CommandStatusSuccess, CreatedBy: &owner}
	if err := repo.CreateCommandLog(ctx, manual); err != nil {
		t.Fatalf("create manual probe log: %v", err)
	}
	if _, err := repo.GetCommandLogByCommandID(ctx, "manual-probe"); err != nil {
		t.Fatalf("manual probe should be stored: %v", err)
	}
}

func TestCreateCommandLogDuplicateUsesConflictSemantics(t *testing.T) {
	database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := database.AutoMigrate(&CommandLog{}); err != nil {
		t.Fatalf("migrate command logs: %v", err)
	}
	repo := NewRepository(database)
	ctx := context.Background()
	first := &CommandLog{CommandID: "duplicate", AgentID: "agent-1", CommandType: "jvm_dump", Status: CommandStatusPending}
	second := &CommandLog{CommandID: "duplicate", AgentID: "agent-2", CommandType: "thread_dump", Status: CommandStatusSuccess}
	if err := repo.CreateCommandLog(ctx, first); err != nil {
		t.Fatalf("create first command log: %v", err)
	}
	if err := repo.CreateCommandLog(ctx, second); err != ErrCommandIDDuplicate {
		t.Fatalf("expected duplicate error, got %v", err)
	}
	var total int64
	if err := database.Model(&CommandLog{}).Where("command_id = ?", "duplicate").Count(&total).Error; err != nil {
		t.Fatalf("count duplicate rows: %v", err)
	}
	if total != 1 {
		t.Fatalf("duplicate insert should not create rows, total=%d", total)
	}
}

func TestCommandLogTextTruncationKeepsContentAfterInvalidUTF8(t *testing.T) {
	value := "\xff" + strings.Repeat("a", commandLogTextMaxBytes+100)
	truncated := truncateCommandLogText(value, commandLogTextMaxBytes)
	if len(truncated) > commandLogTextMaxBytes {
		t.Fatalf("truncated value exceeds limit: %d", len(truncated))
	}
	if !strings.Contains(truncated, strings.Repeat("a", 100)) {
		t.Fatal("valid content after invalid UTF-8 byte was removed")
	}
}

func TestFailedVolatileProbeIsStored(t *testing.T) {
	database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := database.AutoMigrate(&CommandLog{}); err != nil {
		t.Fatalf("migrate command logs: %v", err)
	}
	repo := NewRepository(database)
	failed := &CommandLog{CommandID: "failed-probe", AgentID: "agent-1", CommandType: "check_process", Status: CommandStatusFailed, Error: "process check failed"}
	if err := repo.CreateCommandLog(context.Background(), failed); err != nil {
		t.Fatalf("create failed probe: %v", err)
	}
	if _, err := repo.GetCommandLogByCommandID(context.Background(), "failed-probe"); err != nil {
		t.Fatalf("failed probe should be stored: %v", err)
	}
}

func TestAppendCommandLogOutputKeepsSingleTruncationMarker(t *testing.T) {
	first := AppendCommandLogOutput("", strings.Repeat("a", commandLogTextMaxBytes+100))
	second := AppendCommandLogOutput(first, strings.Repeat("b", 100))
	if got := strings.Count(second, "…[truncated "); got != 1 {
		t.Fatalf("expected one truncation marker, got %d", got)
	}
}
