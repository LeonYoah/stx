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
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/LeonYoah/stx/internal/jvmlive"
)

const (
	crashEvidenceTimeout      = 2 * time.Second
	maxCrashHSErrReadBytes    = 16 << 10
	maxCrashLogTailReadBytes  = 256 << 10
	maxCrashJVMOptionsBytes   = 64 << 10
	maxCrashLogFilesToScan    = 6
	maxCrashHeapDirEntries    = 200
	maxCrashEvidenceTextBytes = 512
)

var (
	crashLogTimestampPrefix = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(?:\.\d{1,9})?(?:Z|[+-]\d{2}:?\d{2})?)`)
	crashTimestampLayouts   = []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05.000",
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05.000-0700",
		"2006-01-02T15:04:05-0700",
		"2006-01-02T15:04:05.000",
		"2006-01-02T15:04:05",
	}
)

type CrashEvidence struct {
	HSErrPath     string `json:"hs_err_path,omitempty"`
	HSErrSummary  string `json:"hs_err_summary,omitempty"`
	HeapDumpPath  string `json:"heap_dump_path,omitempty"`
	HeapDumpBytes int64  `json:"heap_dump_bytes,omitempty"`
	OOMLogPath    string `json:"oom_log_path,omitempty"`
	OOMLogLine    string `json:"oom_log_line,omitempty"`
}

func (e *CrashEvidence) HasEvidence() bool {
	if e == nil {
		return false
	}
	return e.HSErrPath != "" || e.HSErrSummary != "" || e.HeapDumpPath != "" || e.OOMLogLine != ""
}

func (e *CrashEvidence) ApplyToDetails(details map[string]interface{}) {
	if e == nil || details == nil || !e.HasEvidence() {
		return
	}
	if e.HSErrPath != "" {
		details["hs_err_path"] = e.HSErrPath
	}
	if e.HSErrSummary != "" {
		details["hs_err_summary"] = e.HSErrSummary
	}
	if e.HeapDumpPath != "" {
		details["heap_dump_path"] = e.HeapDumpPath
		details["heap_dump_bytes"] = strconv.FormatInt(e.HeapDumpBytes, 10)
	}
	if e.OOMLogPath != "" {
		details["oom_log_path"] = e.OOMLogPath
	}
	if e.OOMLogLine != "" {
		details["oom_log_line"] = e.OOMLogLine
	}
}

func CollectCrashEvidence(ctx context.Context, installDir string, pid int, crashedAt time.Time, jvmOpts string) *CrashEvidence {
	evidence := &CrashEvidence{}
	installDir = strings.TrimSpace(installDir)
	if installDir == "" && strings.TrimSpace(jvmOpts) == "" {
		return evidence
	}
	if crashedAt.IsZero() {
		crashedAt = time.Now()
	}
	if ctx == nil {
		ctx = context.Background()
	}
	boundedCtx, cancel := context.WithTimeout(ctx, crashEvidenceTimeout)
	defer cancel()

	if strings.TrimSpace(jvmOpts) == "" && installDir != "" {
		jvmOpts = readBoundedTextFile(filepath.Join(installDir, "config", "jvm_options"), maxCrashJVMOptionsBytes)
	}
	errorFileSpec, heapDumpSpec := parseCrashJVMFlags(jvmOpts)

	if pid > 0 && boundedCtx.Err() == nil {
		evidence.HSErrPath, evidence.HSErrSummary = findExactHSErrEvidence(installDir, pid, errorFileSpec)
	}
	if boundedCtx.Err() == nil {
		evidence.HeapDumpPath, evidence.HeapDumpBytes = findVerifiedHeapDumpEvidence(installDir, pid, crashedAt, heapDumpSpec)
	}
	if boundedCtx.Err() == nil {
		evidence.OOMLogPath, evidence.OOMLogLine = findWindowedOOMEvidence(boundedCtx, installDir, crashedAt)
	}
	return evidence
}

func parseCrashJVMFlags(jvmOpts string) (errorFile string, heapDumpPath string) {
	for _, line := range strings.Split(jvmOpts, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		for _, token := range strings.Fields(trimmed) {
			switch {
			case strings.HasPrefix(token, "-XX:ErrorFile="):
				errorFile = strings.TrimSpace(strings.TrimPrefix(token, "-XX:ErrorFile="))
			case strings.HasPrefix(token, "-XX:HeapDumpPath="):
				heapDumpPath = strings.TrimSpace(strings.TrimPrefix(token, "-XX:HeapDumpPath="))
			}
		}
	}
	return errorFile, heapDumpPath
}

func findExactHSErrEvidence(installDir string, pid int, errorFileSpec string) (string, string) {
	candidates := make([]string, 0, 3)
	if errorFileSpec != "" {
		resolved := strings.ReplaceAll(errorFileSpec, "%p", strconv.Itoa(pid))
		if !filepath.IsAbs(resolved) && installDir != "" {
			resolved = filepath.Join(installDir, resolved)
		}
		candidates = append(candidates, resolved)
	}
	if installDir != "" {
		fileName := fmt.Sprintf("hs_err_pid%d.log", pid)
		candidates = append(candidates,
			filepath.Join(installDir, "logs", fileName),
			filepath.Join(installDir, fileName),
		)
	}
	seen := make(map[string]struct{}, len(candidates))
	for _, candidate := range candidates {
		cleaned := filepath.Clean(candidate)
		if _, ok := seen[cleaned]; ok {
			continue
		}
		seen[cleaned] = struct{}{}
		info, err := os.Stat(cleaned)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		summary := summarizeHSErrHeader(readBoundedTextFile(cleaned, maxCrashHSErrReadBytes))
		return cleaned, summary
	}
	return "", ""
}

func summarizeHSErrHeader(raw string) string {
	lines := make([]string, 0, 4)
	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "# A fatal error") ||
			strings.HasPrefix(trimmed, "# Problematic frame:") ||
			strings.HasPrefix(trimmed, "# There is insufficient memory") ||
			strings.HasPrefix(trimmed, "#   SIG") ||
			strings.HasPrefix(trimmed, "#  SIG") {
			lines = append(lines, trimmed)
			if len(lines) >= 4 {
				break
			}
		}
	}
	return clampCrashText(jvmlive.RedactJVMText(strings.Join(lines, " | ")), maxCrashEvidenceTextBytes)
}

func findVerifiedHeapDumpEvidence(installDir string, pid int, crashedAt time.Time, heapDumpSpec string) (string, int64) {
	windowStart := crashedAt.Add(-60 * time.Second)
	windowEnd := crashedAt.Add(30 * time.Second)

	if heapDumpSpec != "" {
		resolved := strings.ReplaceAll(heapDumpSpec, "%p", strconv.Itoa(pid))
		if !filepath.IsAbs(resolved) && installDir != "" {
			resolved = filepath.Join(installDir, resolved)
		}
		info, err := os.Stat(resolved)
		if err == nil {
			if info.Mode().IsRegular() && strings.HasSuffix(strings.ToLower(info.Name()), ".hprof") {
				if heapDumpMatchesCrash(info.Name(), info.ModTime(), pid, windowStart, windowEnd) {
					return resolved, info.Size()
				}
			} else if info.IsDir() {
				if path, size := scanHeapDumpDirectory(resolved, pid, windowStart, windowEnd); path != "" {
					return path, size
				}
			}
		}
	}
	if installDir != "" {
		return scanHeapDumpDirectory(filepath.Join(installDir, "logs"), pid, windowStart, windowEnd)
	}
	return "", 0
}

func scanHeapDumpDirectory(dir string, pid int, windowStart, windowEnd time.Time) (string, int64) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", 0
	}
	limit := len(entries)
	if limit > maxCrashHeapDirEntries {
		limit = maxCrashHeapDirEntries
	}
	var bestPath string
	var bestSize int64
	var bestMod time.Time
	for _, entry := range entries[:limit] {
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".hprof") {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		if !heapDumpMatchesCrash(entry.Name(), info.ModTime(), pid, windowStart, windowEnd) {
			continue
		}
		if bestPath == "" || info.ModTime().After(bestMod) {
			bestPath = filepath.Join(dir, entry.Name())
			bestSize = info.Size()
			bestMod = info.ModTime()
		}
	}
	return bestPath, bestSize
}

func heapDumpMatchesCrash(fileName string, modTime time.Time, pid int, windowStart, windowEnd time.Time) bool {
	if !modTime.Before(windowStart) && !modTime.After(windowEnd) {
		return true
	}
	if pid > 0 {
		pidToken := strconv.Itoa(pid)
		lower := strings.ToLower(fileName)
		if strings.Contains(lower, "pid"+pidToken) || strings.Contains(lower, "_"+pidToken+".hprof") {
			return true
		}
	}
	return false
}

func findWindowedOOMEvidence(ctx context.Context, installDir string, crashedAt time.Time) (string, string) {
	if installDir == "" {
		return "", ""
	}
	logsDir := filepath.Join(installDir, "logs")
	entries, err := os.ReadDir(logsDir)
	if err != nil {
		return "", ""
	}
	type candidateLog struct {
		path    string
		modTime time.Time
	}
	candidates := make([]candidateLog, 0, maxCrashLogFilesToScan)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		lower := strings.ToLower(name)
		if !(strings.HasPrefix(lower, "seatunnel-engine-") && strings.HasSuffix(lower, ".log")) &&
			!(strings.HasPrefix(lower, "gc") && strings.HasSuffix(lower, ".log")) {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		candidates = append(candidates, candidateLog{path: filepath.Join(logsDir, name), modTime: info.ModTime()})
	}
	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].modTime.After(candidates[j].modTime)
	})
	if len(candidates) > maxCrashLogFilesToScan {
		candidates = candidates[:maxCrashLogFilesToScan]
	}

	windowStart := crashedAt.Add(-120 * time.Second)
	windowEnd := crashedAt.Add(30 * time.Second)
	loc := crashedAt.Location()
	if loc == nil {
		loc = time.Local
	}

	for _, candidate := range candidates {
		if ctx.Err() != nil {
			return "", ""
		}
		tail := readTailTextFile(candidate.path, maxCrashLogTailReadBytes)
		if tail == "" {
			continue
		}
		var currentEntryTS time.Time
		hasCurrentTS := false
		for _, line := range strings.Split(tail, "\n") {
			trimmed := strings.TrimRight(line, "\r")
			if ts, ok := parseCrashLogTimestamp(trimmed, loc); ok {
				currentEntryTS = ts
				hasCurrentTS = true
			}
			if !strings.Contains(trimmed, "java.lang.OutOfMemoryError") {
				continue
			}
			if !hasCurrentTS {
				continue
			}
			if !currentEntryTS.Before(windowStart) && !currentEntryTS.After(windowEnd) {
				cleanLine := clampCrashText(jvmlive.RedactJVMText(strings.TrimSpace(trimmed)), maxCrashEvidenceTextBytes)
				return candidate.path, cleanLine
			}
		}
	}
	return "", ""
}

func parseCrashLogTimestamp(line string, loc *time.Location) (time.Time, bool) {
	trimmed := strings.TrimLeft(line, "[ ")
	match := crashLogTimestampPrefix.FindStringSubmatch(trimmed)
	if len(match) < 2 {
		return time.Time{}, false
	}
	normalized := strings.ReplaceAll(match[1], ",", ".")
	for _, layout := range crashTimestampLayouts {
		if strings.Contains(layout, "Z") || strings.Contains(layout, "-0700") || strings.Contains(layout, "07:00") {
			if parsed, err := time.Parse(layout, normalized); err == nil {
				return parsed, true
			}
		} else {
			if parsed, err := time.ParseInLocation(layout, normalized, loc); err == nil {
				return parsed, true
			}
		}
	}
	return time.Time{}, false
}

func readBoundedTextFile(path string, maxBytes int64) string {
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, maxBytes))
	if err != nil {
		return ""
	}
	return string(raw)
}

func readTailTextFile(path string, maxBytes int64) string {
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	if info.Size() > maxBytes {
		if _, err := file.Seek(info.Size()-maxBytes, io.SeekStart); err != nil {
			return ""
		}
	}
	raw, err := io.ReadAll(io.LimitReader(file, maxBytes))
	if err != nil {
		return ""
	}
	text := string(raw)
	if info.Size() > maxBytes {
		if nl := strings.IndexByte(text, '\n'); nl >= 0 {
			text = text[nl+1:]
		}
	}
	return text
}

func clampCrashText(value string, limit int) string {
	if limit <= 0 || len(value) <= limit {
		return value
	}
	lastValid := 0
	for idx := range value {
		if idx > limit {
			break
		}
		lastValid = idx
	}
	return value[:lastValid] + "..."
}
