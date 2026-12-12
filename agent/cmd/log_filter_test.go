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

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	pb "github.com/LeonYoah/stx/agent"
	"github.com/LeonYoah/stx/agent/internal/config"
)

func TestValidateAgentLogDateRejectsTraversalAndGlobChars(t *testing.T) {
	for _, value := range []string{"../x", "..", "a/b", `a\b`, "2026*", "2026?", "2026[1]"} {
		if err := validateAgentLogDate(value); err == nil {
			t.Fatalf("date %q should be rejected", value)
		}
	}
	if err := validateAgentLogDate("2026-12-08"); err != nil {
		t.Fatalf("date suffix should be accepted: %v", err)
	}
}

func TestFilterAgentLogContentAppliesFilterBeforeTailTruncation(t *testing.T) {
	lines := []string{"2026-01-01 10:00:00 INFO startup", "2026-01-01 10:00:01 ERROR target failure", "\tat example.Frame.run(Frame.java:1)"}
	for index := 0; index < 50; index++ {
		lines = append(lines, "2026-01-01 10:01:00 INFO noisy line")
	}
	filtered, err := filterAgentLogContent(strings.Join(lines, "\n"), agentLogFilterOptions{Filter: "target", Context: 0})
	if err != nil {
		t.Fatalf("filterAgentLogContent: %v", err)
	}
	truncated := truncateAgentLogLines(filtered, "tail", 2)
	if len(truncated) != 2 || !strings.Contains(truncated[0], "ERROR target failure") || !strings.Contains(truncated[1], "example.Frame") {
		t.Fatalf("unexpected filtered tail lines: %#v", truncated)
	}
}

func TestFilterAgentLogContentPreservesMultiLineExceptionAcrossLevelAndFilter(t *testing.T) {
	content := strings.Join([]string{
		"2026-01-01 10:00:00 INFO [Worker] - error count is zero",
		"2026-01-01 10:00:01 INFO [Worker] - before context",
		"2026-01-01 10:00:02 ERROR [Worker] - task execution failed",
		"java.lang.OutOfMemoryError: Java heap space",
		"\tat org.apache.seatunnel.Worker.run(Worker.java:42)",
		"Caused by: java.lang.IllegalStateException: buffer exhausted",
		"\tat org.apache.seatunnel.Buffer.alloc(Buffer.java:18)",
		"2026-01-01 10:00:03 INFO [Worker] - after",
	}, "\n")

	filtered, err := filterAgentLogContent(content, agentLogFilterOptions{
		Filter:  "OutOfMemory(Error)?",
		Level:   "error",
		Regex:   true,
		Context: 0,
	})
	if err != nil {
		t.Fatalf("filterAgentLogContent: %v", err)
	}
	joined := strings.Join(filtered, "\n")
	if strings.Contains(joined, "error count is zero") {
		t.Fatalf("INFO line containing word error must not match level=ERROR: %q", joined)
	}
	for _, want := range []string{"task execution failed", "java.lang.OutOfMemoryError", "Worker.java:42", "Caused by:", "Buffer.java:18"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected full multi-line stack trace including %q, got:\n%s", want, joined)
		}
	}
}

func TestFilterAgentLogContentRejectsInvalidRegex(t *testing.T) {
	if _, err := filterAgentLogContent("ERROR x", agentLogFilterOptions{Filter: "[", Regex: true}); err == nil {
		t.Fatal("expected invalid regex error")
	}
}

func TestFilterAgentLogWindowContentSupportsGCLogISO8601AndDropsLeadingOrphans(t *testing.T) {
	content := strings.Join([]string{
		"orphan continuation from seek boundary",
		"[2026-10-14T03:30:00.100+0000] GC(1) Pause Young",
		"[2026-10-14T03:35:00.200+0000] GC(2) Pause Full (G1 Humongous Allocation)",
		"  Eden regions: 100->0",
		"[2026-10-14T03:45:00.300+0000] GC(3) Pause Young",
	}, "\n")
	start := time.Date(2026, 10, 14, 3, 33, 0, 0, time.UTC)
	end := time.Date(2026, 10, 14, 3, 40, 0, 0, time.UTC)
	got := filterAgentLogWindowContent(content, start, end)
	if strings.Contains(got, "orphan continuation") || strings.Contains(got, "GC(1)") || strings.Contains(got, "GC(3)") {
		t.Fatalf("out-of-window or orphan lines leaked: %q", got)
	}
	if !strings.Contains(got, "GC(2)") || !strings.Contains(got, "Eden regions: 100->0") {
		t.Fatalf("in-window GC entry missing: %q", got)
	}
}

func TestValidateAgentLogTargetBoundaryRejectsExternalSymlinkAndListMode(t *testing.T) {
	root := t.TempDir()
	logDir := filepath.Join(root, "logs")
	outsideDir := filepath.Join(root, "etc")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		t.Fatalf("mkdir logs: %v", err)
	}
	if err := os.MkdirAll(outsideDir, 0o755); err != nil {
		t.Fatalf("mkdir outside: %v", err)
	}
	outsideFile := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("secret"), 0o600); err != nil {
		t.Fatalf("write outside file: %v", err)
	}
	insideFile := filepath.Join(logDir, "gc.log")
	if err := os.WriteFile(insideFile, []byte("gc"), 0o644); err != nil {
		t.Fatalf("write inside file: %v", err)
	}
	escapeLink := filepath.Join(logDir, "escape.log")
	if err := os.Symlink(outsideFile, escapeLink); err != nil {
		t.Fatalf("create external symlink: %v", err)
	}
	escapeDirLink := filepath.Join(logDir, "escape-dir")
	if err := os.Symlink(outsideDir, escapeDirLink); err != nil {
		t.Fatalf("create external dir symlink: %v", err)
	}
	if err := validateAgentLogTargetBoundary(insideFile, escapeLink); err == nil {
		t.Fatal("expected external symlink to be rejected")
	}

	agent := NewAgent(&config.Config{})
	resp, err := agent.handleCollectLogsCommand(context.Background(), &pb.CommandRequest{
		CommandId: "list-escape",
		Parameters: map[string]string{
			"log_file":    escapeDirLink,
			"install_dir": root,
			"mode":        "list",
		},
	}, noopLogReporter{})
	if err != nil {
		t.Fatalf("handleCollectLogsCommand returned unexpected error: %v", err)
	}
	if resp.Status == pb.CommandStatus_SUCCESS {
		t.Fatalf("expected symlink list outside install_dir to fail, got success: %s", resp.Output)
	}
}
