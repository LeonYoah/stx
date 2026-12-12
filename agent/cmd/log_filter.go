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
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	agentLogScanLimitBytes   = 8 * 1024 * 1024
	agentLogOutputLimitBytes = 4 * 1024 * 1024
	maxAgentLogContextLines  = 50
	maxAgentLogRegexLength   = 512
)

type agentLogFilterOptions struct {
	Filter  string
	Level   string
	Regex   bool
	Context int
}

func validateAgentLogDate(date string) error {
	trimmed := strings.TrimSpace(date)
	if trimmed == "" {
		return nil
	}
	if trimmed == "." || trimmed == ".." || strings.ContainsAny(trimmed, `/\?*[]`+"\x00") {
		return fmt.Errorf("invalid log date suffix")
	}
	return nil
}

func validateAgentLogTargetBoundary(baseLogFile, targetLogFile string) error {
	baseDir := filepath.Dir(baseLogFile)
	resolvedBaseDir, err := filepath.EvalSymlinks(baseDir)
	if err != nil {
		return fmt.Errorf("resolve log directory: %w", err)
	}
	resolvedTarget, err := filepath.EvalSymlinks(targetLogFile)
	if err != nil {
		return fmt.Errorf("resolve log file: %w", err)
	}
	if !isWithinResolvedDir(resolvedBaseDir, resolvedTarget) {
		return fmt.Errorf("log file resolves outside the permitted log directory")
	}
	return nil
}

func validateAgentLogDirectoryBoundary(baseDir, targetDir, installDir string) error {
	resolvedParent, err := filepath.EvalSymlinks(filepath.Dir(filepath.Clean(baseDir)))
	if err != nil {
		return fmt.Errorf("resolve parent directory: %w", err)
	}
	resolvedTarget, err := filepath.EvalSymlinks(targetDir)
	if err != nil {
		return fmt.Errorf("resolve target directory: %w", err)
	}
	if !isWithinResolvedDir(resolvedParent, resolvedTarget) {
		return fmt.Errorf("directory resolves outside the permitted root")
	}
	if trimmedInstall := strings.TrimSpace(installDir); trimmedInstall != "" {
		resolvedInstall, installErr := filepath.EvalSymlinks(trimmedInstall)
		if installErr != nil {
			return fmt.Errorf("resolve install directory: %w", installErr)
		}
		if !isWithinResolvedDir(resolvedInstall, resolvedTarget) {
			return fmt.Errorf("directory resolves outside the SeaTunnel install directory")
		}
	}
	return nil
}

func isWithinResolvedDir(resolvedBaseDir, resolvedTarget string) bool {
	rel, err := filepath.Rel(resolvedBaseDir, resolvedTarget)
	if err != nil {
		return false
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false
	}
	return true
}

func readAgentLogScanWindow(path string, fromStart bool) (string, bool, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", false, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", false, err
	}
	if !info.Mode().IsRegular() {
		return "", false, fmt.Errorf("log target is not a regular file")
	}
	size := info.Size()
	if size <= agentLogScanLimitBytes {
		content, readErr := io.ReadAll(io.LimitReader(file, agentLogScanLimitBytes+1))
		if readErr != nil {
			return "", false, readErr
		}
		truncated := int64(len(content)) > agentLogScanLimitBytes
		if truncated {
			content = content[:agentLogScanLimitBytes]
		}
		return string(content), truncated, nil
	}
	if fromStart {
		content, readErr := io.ReadAll(io.LimitReader(file, agentLogScanLimitBytes))
		return string(content), true, readErr
	}
	if _, seekErr := file.Seek(size-agentLogScanLimitBytes, io.SeekStart); seekErr != nil {
		return "", false, seekErr
	}
	content, readErr := io.ReadAll(io.LimitReader(file, agentLogScanLimitBytes))
	if readErr != nil {
		return "", false, readErr
	}
	text := string(content)
	if index := strings.IndexByte(text, '\n'); index >= 0 && index+1 < len(text) {
		text = text[index+1:]
	}
	return text, true, nil
}

type agentLogEntrySpan struct {
	startLine int
	endLine   int
	hasTS     bool
}

func filterAgentLogContent(content string, options agentLogFilterOptions) ([]string, error) {
	if strings.TrimSpace(content) == "" {
		return []string{}, nil
	}
	trimmedFilter := strings.TrimSpace(options.Filter)
	var matcher *regexp.Regexp
	if options.Regex && trimmedFilter != "" {
		if len(options.Filter) > maxAgentLogRegexLength {
			return nil, fmt.Errorf("log filter regex exceeds %d characters", maxAgentLogRegexLength)
		}
		compiled, err := regexp.Compile(options.Filter)
		if err != nil {
			return nil, fmt.Errorf("invalid log filter regex: %w", err)
		}
		matcher = compiled
	}
	level := strings.ToUpper(strings.TrimSpace(options.Level))
	lines := strings.Split(strings.TrimSuffix(content, "\n"), "\n")
	if level == "" && options.Filter == "" {
		return lines, nil
	}

	entries := make([]agentLogEntrySpan, 0, len(lines)/2+1)
	for index, line := range lines {
		_, hasTS := parseAgentLogTimestamp(line)
		if hasTS || len(entries) == 0 || !entries[len(entries)-1].hasTS {
			entries = append(entries, agentLogEntrySpan{startLine: index, endLine: index, hasTS: hasTS})
			continue
		}
		entries[len(entries)-1].endLine = index
	}

	lineMatch := func(line string) bool {
		if matcher != nil {
			return matcher.MatchString(line)
		}
		if options.Filter == "" {
			return true
		}
		return strings.Contains(line, options.Filter)
	}

	contextLines := options.Context
	if contextLines < 0 {
		contextLines = 0
	}
	if contextLines > maxAgentLogContextLines {
		contextLines = maxAgentLogContextLines
	}

	included := make([]bool, len(lines))
	for _, entry := range entries {
		if level != "" && !agentLogLineHasLevel(lines[entry.startLine], level) {
			continue
		}
		entryMatched := false
		if options.Filter == "" {
			entryMatched = true
		} else {
			for idx := entry.startLine; idx <= entry.endLine; idx++ {
				if lineMatch(lines[idx]) {
					entryMatched = true
					break
				}
			}
		}
		if !entryMatched {
			continue
		}

		start := entry.startLine - contextLines
		if start < 0 {
			start = 0
		}
		end := entry.endLine + contextLines
		if end >= len(lines) {
			end = len(lines) - 1
		}
		for current := start; current <= end; current++ {
			included[current] = true
		}
	}

	filtered := make([]string, 0, len(lines))
	prevIncluded := -1
	for index, line := range lines {
		if !included[index] {
			continue
		}
		if prevIncluded >= 0 && index > prevIncluded+1 && contextLines > 0 {
			filtered = append(filtered, "--")
		}
		filtered = append(filtered, line)
		prevIncluded = index
	}
	return filtered, nil
}

func agentLogLineHasLevel(line, level string) bool {
	upper := strings.ToUpper(line)
	if idx := strings.Index(upper, " - "); idx > 0 {
		upper = upper[:idx]
	}
	return strings.Contains(upper, " "+level+" ") ||
		strings.Contains(upper, " "+level+"\t") ||
		strings.Contains(upper, "["+level+"]") ||
		strings.HasPrefix(strings.TrimSpace(upper), level+" ")
}

func truncateAgentLogLines(lines []string, mode string, count int) []string {
	if count <= 0 || len(lines) <= count {
		return append([]string(nil), lines...)
	}
	if mode == "head" {
		return append([]string(nil), lines[:count]...)
	}
	return append([]string(nil), lines[len(lines)-count:]...)
}

func capAgentLogTailUTF8(output []byte, maxBytes int) []byte {
	if maxBytes <= 0 || len(output) <= maxBytes {
		return output
	}
	trimmed := output[len(output)-maxBytes:]
	for len(trimmed) > 0 && !utf8.RuneStart(trimmed[0]) {
		trimmed = trimmed[1:]
	}
	return trimmed
}

func parseAgentLogTimeRange(startRaw, endRaw string) (time.Time, time.Time, error) {
	startTime, parseStartErr := parseAgentLogWindowTime(startRaw)
	endTime, parseEndErr := parseAgentLogWindowTime(endRaw)
	if parseStartErr != nil || parseEndErr != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("start=%v end=%v", parseStartErr, parseEndErr)
	}
	return startTime, endTime, nil
}
