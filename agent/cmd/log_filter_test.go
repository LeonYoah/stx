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
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestValidateAgentLogDateRejectsTraversal(t *testing.T) {
	for _, value := range []string{"../x", "..", "a/b", `a\b`} {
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
	filtered, err := filterAgentLogContent(strings.Join(lines, "\n"), agentLogFilterOptions{Filter: "target", Context: 1})
	if err != nil {
		t.Fatalf("filterAgentLogContent: %v", err)
	}
	truncated := truncateAgentLogLines(filtered, "tail", 2)
	if len(truncated) != 2 || !strings.Contains(truncated[0], "ERROR target failure") || !strings.Contains(truncated[1], "example.Frame") {
		t.Fatalf("unexpected filtered tail lines: %#v", truncated)
	}
}

func TestFilterAgentLogContentSupportsRegexAndLevel(t *testing.T) {
	content := "2026-01-01 10:00:00 INFO target ignored\n2026-01-01 10:00:01 INFO before context\n2026-01-01 10:00:02 ERROR OutOfMemoryError\n2026-01-01 10:00:03 INFO after"
	filtered, err := filterAgentLogContent(content, agentLogFilterOptions{Filter: "OutOfMemory(Error)?", Level: "error", Regex: true, Context: 1})
	if err != nil {
		t.Fatalf("filterAgentLogContent: %v", err)
	}
	joined := strings.Join(filtered, "\n")
	if !strings.Contains(joined, "OutOfMemoryError") || !strings.Contains(joined, "after") || strings.Contains(joined, "target ignored") || !strings.Contains(joined, "before context") {
		t.Fatalf("unexpected regex/level result: %q", joined)
	}
}

func TestFilterAgentLogContentRejectsInvalidRegex(t *testing.T) {
	if _, err := filterAgentLogContent("ERROR x", agentLogFilterOptions{Filter: "[", Regex: true}); err == nil {
		t.Fatal("expected invalid regex error")
	}
}

func TestFilterAgentLogWindowContentKeepsContinuationWithCorrectEntry(t *testing.T) {
	var builder strings.Builder
	builder.WriteString("2026-01-01 10:00:00,000 first\n")
	for index := 0; index < 300; index++ {
		builder.WriteString("2026-01-01 10:00:01,000 filler\n")
	}
	builder.WriteString("continuation-after-reallocation\n")
	builder.WriteString("2026-01-01 11:00:00,000 last\n")
	filtered := filterAgentLogWindowContent(builder.String(), time.Date(2026, 1, 1, 10, 30, 0, 0, time.Local), time.Time{})
	if strings.Contains(filtered, "continuation-after-reallocation") || !strings.Contains(filtered, "last") {
		t.Fatalf("continuation ownership changed across entries: %q", filtered)
	}
}

func TestValidateAgentLogTargetBoundaryRejectsExternalSymlink(t *testing.T) {
	root := t.TempDir()
	logDir := filepath.Join(root, "logs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		t.Fatalf("mkdir logs: %v", err)
	}
	outsideFile := filepath.Join(root, "secret.txt")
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
	internalLink := filepath.Join(logDir, "current-gc.log")
	if err := os.Symlink(insideFile, internalLink); err != nil {
		t.Fatalf("create internal symlink: %v", err)
	}
	if err := validateAgentLogTargetBoundary(insideFile, escapeLink); err == nil {
		t.Fatal("expected external symlink to be rejected")
	}
	if err := validateAgentLogTargetBoundary(insideFile, internalLink); err != nil {
		t.Fatalf("expected internal symlink to be accepted: %v", err)
	}
}
