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

package monitor

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCollectCrashEvidenceMatchesExactPIDAndTimeWindowOnly(t *testing.T) {
	installDir := t.TempDir()
	logsDir := filepath.Join(installDir, "logs")
	if err := os.MkdirAll(logsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	crashedAt := time.Date(2026, 4, 1, 10, 0, 0, 0, time.UTC)

	wrongHSErr := filepath.Join(logsDir, "hs_err_pid9999.log")
	if err := os.WriteFile(wrongHSErr, []byte("# A fatal error has been detected by the Java Runtime Environment:\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	staleHProf := filepath.Join(logsDir, "java_pid777.hprof")
	if err := os.WriteFile(staleHProf, []byte("HPROF"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldTime := crashedAt.Add(-30 * time.Minute)
	_ = os.Chtimes(staleHProf, oldTime, oldTime)

	logFile := filepath.Join(logsDir, "seatunnel-engine-worker.log")
	if err := os.WriteFile(logFile, []byte("2026-04-01 09:00:00,000 ERROR Old failure\njava.lang.OutOfMemoryError: Java heap space\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	ev := CollectCrashEvidence(context.Background(), installDir, 4242, crashedAt, "")
	if ev.HasEvidence() {
		t.Fatalf("expected no evidence when pid/window do not match, got %+v", ev)
	}
}

func TestCollectCrashEvidenceCapturesVerifiedHSErrHeapDumpAndOOM(t *testing.T) {
	installDir := t.TempDir()
	logsDir := filepath.Join(installDir, "logs")
	if err := os.MkdirAll(logsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	crashedAt := time.Date(2026, 4, 1, 10, 0, 0, 0, time.UTC)

	hsErr := filepath.Join(logsDir, "hs_err_pid4242.log")
	if err := os.WriteFile(hsErr, []byte("# A fatal error has been detected by the Java Runtime Environment:\n#  SIGSEGV (0xb) at pc=0x01\n# Problematic frame:\n# V  [libjvm.so+0x123]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	heapDump := filepath.Join(logsDir, "java_pid4242.hprof")
	if err := os.WriteFile(heapDump, []byte("BINARY_HEAP_DUMP"), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(heapDump, crashedAt.Add(-10*time.Second), crashedAt.Add(-10*time.Second))

	logFile := filepath.Join(logsDir, "seatunnel-engine-worker.log")
	if err := os.WriteFile(logFile, []byte("2026-04-01T09:59:10Z ERROR Task failed\njava.lang.OutOfMemoryError: Direct buffer memory\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	ev := CollectCrashEvidence(context.Background(), installDir, 4242, crashedAt, "")
	if ev.HSErrPath != hsErr || !strings.Contains(ev.HSErrSummary, "Problematic frame") {
		t.Fatalf("expected exact hs_err evidence, got %+v", ev)
	}
	if ev.HeapDumpPath != heapDump || ev.HeapDumpBytes != int64(len("BINARY_HEAP_DUMP")) {
		t.Fatalf("expected exact heap dump metadata, got %+v", ev)
	}
	if ev.OOMLogPath != logFile || !strings.Contains(ev.OOMLogLine, "Direct buffer memory") {
		t.Fatalf("expected windowed OOM log line, got %+v", ev)
	}
}

func TestCollectCrashEvidenceRejectsUntimestampedOOMLine(t *testing.T) {
	installDir := t.TempDir()
	logsDir := filepath.Join(installDir, "logs")
	if err := os.MkdirAll(logsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	logFile := filepath.Join(logsDir, "seatunnel-engine-worker.log")
	if err := os.WriteFile(logFile, []byte("java.lang.OutOfMemoryError: MetaSpace\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ev := CollectCrashEvidence(context.Background(), installDir, 4242, time.Now().UTC(), "")
	if ev.OOMLogLine != "" {
		t.Fatalf("untimestamped OOM line must not be matched, got %+v", ev)
	}
}
