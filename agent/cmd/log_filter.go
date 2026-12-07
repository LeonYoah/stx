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
)

const agentLogScanLimitBytes = 8 * 1024 * 1024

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
	if trimmed == "." || trimmed == ".." || strings.Contains(trimmed, "/") || strings.Contains(trimmed, "\\") || strings.Contains(trimmed, "\x00") {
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
	rel, err := filepath.Rel(resolvedBaseDir, resolvedTarget)
	if err != nil {
		return fmt.Errorf("verify log file boundary: %w", err)
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return fmt.Errorf("log file resolves outside the permitted log directory")
	}
	return nil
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
	size := info.Size()
	if size <= agentLogScanLimitBytes {
		content, err := io.ReadAll(file)
		return string(content), false, err
	}
	if fromStart {
		content, err := io.ReadAll(io.LimitReader(file, agentLogScanLimitBytes))
		return string(content), true, err
	}
	if _, err := file.Seek(size-agentLogScanLimitBytes, io.SeekStart); err != nil {
		return "", false, err
	}
	content, err := io.ReadAll(file)
	if err != nil {
		return "", false, err
	}
	text := string(content)
	if index := strings.IndexByte(text, '\n'); index >= 0 && index+1 < len(text) {
		text = text[index+1:]
	}
	return text, true, nil
}

func filterAgentLogContent(content string, options agentLogFilterOptions) ([]string, error) {
	if strings.TrimSpace(content) == "" {
		return []string{}, nil
	}
	var matcher *regexp.Regexp
	if options.Regex && strings.TrimSpace(options.Filter) != "" {
		compiled, err := regexp.Compile(options.Filter)
		if err != nil {
			return nil, fmt.Errorf("invalid log filter regex: %w", err)
		}
		matcher = compiled
	}
	level := strings.ToUpper(strings.TrimSpace(options.Level))
	lines := strings.Split(strings.TrimSuffix(content, "\n"), "\n")
	matched := make([]bool, len(lines))
	for index, line := range lines {
		if level != "" && !agentLogLineHasLevel(line, level) {
			continue
		}
		if matcher != nil {
			if !matcher.MatchString(line) {
				continue
			}
		} else if strings.TrimSpace(options.Filter) != "" && !strings.Contains(line, options.Filter) {
			continue
		}
		matched[index] = true
	}
	if level == "" && strings.TrimSpace(options.Filter) == "" {
		return lines, nil
	}
	contextLines := options.Context
	if contextLines < 0 {
		contextLines = 0
	}
	if contextLines > 20 {
		contextLines = 20
	}
	included := make([]bool, len(lines))
	for index, hit := range matched {
		if !hit {
			continue
		}
		start := index - contextLines
		if start < 0 {
			start = 0
		}
		end := index + contextLines
		if end >= len(lines) {
			end = len(lines) - 1
		}
		for current := start; current <= end; current++ {
			included[current] = true
		}
	}
	filtered := make([]string, 0, len(lines))
	for index, line := range lines {
		if included[index] {
			filtered = append(filtered, line)
		}
	}
	return filtered, nil
}

func agentLogLineHasLevel(line, level string) bool {
	upper := strings.ToUpper(line)
	return strings.Contains(upper, " "+level+" ") || strings.Contains(upper, " "+level+"\t") || strings.Contains(upper, "["+level+"]") || strings.Contains(upper, " "+level+"  ")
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

func parseAgentLogTimeRange(startRaw, endRaw string) (time.Time, time.Time, error) {
	startTime, parseStartErr := parseAgentLogWindowTime(startRaw)
	endTime, parseEndErr := parseAgentLogWindowTime(endRaw)
	if parseStartErr != nil || parseEndErr != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("start=%v end=%v", parseStartErr, parseEndErr)
	}
	return startTime, endTime, nil
}
