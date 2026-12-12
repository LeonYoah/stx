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

package diagnostics

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/LeonYoah/stx/internal/jvmlive"
)

const (
	LiveDiagnosticStatusCreated             = "created"
	LiveDiagnosticStatusLimited             = "limited"
	LiveDiagnosticReasonJDKToolMissing      = "JDK_TOOL_MISSING"
	LiveDiagnosticReasonUnsupportedPlatform = "UNSUPPORTED_PLATFORM"
	LiveDiagnosticReasonThreadDumpFailed    = "THREAD_DUMP_FAILED"
)

type ThreadCPUOptions struct {
	DurationSeconds float64 `json:"duration_seconds"`
	Top             int     `json:"top"`
	WithThreadDump  bool    `json:"with_thread_dump"`
	SortBy          string  `json:"sort_by"`
}

type ThreadCPUResult struct {
	Status             string                 `json:"status"`
	ReasonCode         string                 `json:"reason_code,omitempty"`
	Message            string                 `json:"message,omitempty"`
	PID                int                    `json:"pid"`
	Role               string                 `json:"role"`
	InstallDir         string                 `json:"install_dir"`
	Tool               string                 `json:"tool"`
	DurationSeconds    float64                `json:"duration_seconds"`
	Top                int                    `json:"top"`
	ThreadDumpIncluded bool                   `json:"thread_dump_included"`
	SortBy             string                 `json:"sort_by"`
	Rows               []jvmlive.ThreadCPURow `json:"rows"`
	ThreadDumpPath     string                 `json:"thread_dump_path,omitempty"`
	CollectedAt        time.Time              `json:"collected_at"`
}

type GCStatResult struct {
	Status      string                 `json:"status"`
	ReasonCode  string                 `json:"reason_code,omitempty"`
	Message     string                 `json:"message,omitempty"`
	PID         int                    `json:"pid"`
	Role        string                 `json:"role"`
	InstallDir  string                 `json:"install_dir"`
	Tool        string                 `json:"tool"`
	IntervalMS  int                    `json:"interval_ms"`
	Count       int                    `json:"count"`
	RawOutput   string                 `json:"raw_output"`
	Samples     []jvmlive.GCStatSample `json:"samples"`
	Summary     jvmlive.GCStatSummary  `json:"summary"`
	CollectedAt time.Time              `json:"collected_at"`
}

type VMInfoResult struct {
	Status               string            `json:"status"`
	ReasonCode           string            `json:"reason_code,omitempty"`
	Message              string            `json:"message,omitempty"`
	PID                  int               `json:"pid"`
	Role                 string            `json:"role"`
	InstallDir           string            `json:"install_dir"`
	Tool                 string            `json:"tool"`
	Version              string            `json:"version"`
	Flags                string            `json:"flags"`
	Uptime               string            `json:"uptime"`
	CommandLine          string            `json:"command_line"`
	SystemProperties     string            `json:"system_properties,omitempty"`
	SystemPropertiesNote string            `json:"system_properties_note,omitempty"`
	Summary              map[string]string `json:"summary"`
	CollectedAt          time.Time         `json:"collected_at"`
}

var procRootPath = "/proc"
var procClockTicksPerSecond = detectProcClockTicks()

func detectProcClockTicks() int64 {
	output, err := exec.Command("getconf", "CLK_TCK").Output()
	if err == nil {
		if parsed, parseErr := strconv.ParseInt(strings.TrimSpace(string(output)), 10, 64); parseErr == nil && parsed > 0 {
			return parsed
		}
	}
	return 100
}

func NormalizeThreadCPUOptions(durationSeconds float64, top int, withThreadDump bool, sortBy string) (ThreadCPUOptions, error) {
	if durationSeconds < 0 || top < 0 {
		return ThreadCPUOptions{}, fmt.Errorf("duration_seconds and top must not be negative")
	}
	sortBy = strings.TrimSpace(sortBy)
	if sortBy == "" {
		sortBy = "cpu_percent"
	}
	if sortBy != "cpu_percent" && sortBy != "cpu_time" {
		return ThreadCPUOptions{}, fmt.Errorf("sort_by must be cpu_percent or cpu_time")
	}
	if durationSeconds == 0 {
		durationSeconds = 2
	}
	if top == 0 {
		top = 20
	}
	if durationSeconds > 10 {
		return ThreadCPUOptions{}, fmt.Errorf("duration_seconds must be less than or equal to 10")
	}
	if durationSeconds < 0.1 {
		return ThreadCPUOptions{}, fmt.Errorf("duration_seconds must be at least 0.1")
	}
	if top > 100 {
		return ThreadCPUOptions{}, fmt.Errorf("top must be less than or equal to 100")
	}
	return ThreadCPUOptions{DurationSeconds: durationSeconds, Top: top, WithThreadDump: withThreadDump, SortBy: sortBy}, nil
}

func NormalizeGCStatOptions(intervalMS, count int) (int, int, error) {
	if intervalMS < 0 || count < 0 {
		return 0, 0, fmt.Errorf("interval_ms and count must not be negative")
	}
	if intervalMS == 0 {
		intervalMS = 1000
	}
	if count == 0 {
		count = 5
	}
	if intervalMS < 500 {
		return 0, 0, fmt.Errorf("interval_ms must be at least 500")
	}
	if count > 30 {
		return 0, 0, fmt.Errorf("count must be less than or equal to 30")
	}
	if int64(intervalMS)*int64(count) > 60000 {
		return 0, 0, fmt.Errorf("interval_ms * count must not exceed 60000")
	}
	return intervalMS, count, nil
}

func CollectThreadCPU(ctx context.Context, installDir, role, javaHome string, durationSeconds float64, top int, withThreadDump bool, sortBy string) (*ThreadCPUResult, error) {
	options, err := NormalizeThreadCPUOptions(durationSeconds, top, withThreadDump, sortBy)
	if err != nil {
		return nil, err
	}
	result := &ThreadCPUResult{
		Status:          LiveDiagnosticStatusCreated,
		Role:            normalizeRole(role),
		InstallDir:      installDir,
		Tool:            "procfs",
		DurationSeconds: options.DurationSeconds,
		Top:             options.Top,
		SortBy:          options.SortBy,
		Rows:            []jvmlive.ThreadCPURow{},
		CollectedAt:     time.Now().UTC(),
	}
	if runtime.GOOS != "linux" {
		return collectThreadCPUFromThreadDump(ctx, installDir, role, javaHome, options, result)
	}
	pid, err := findSeaTunnelPID(ctx, installDir, role)
	if err != nil {
		return nil, err
	}
	result.PID = pid
	sampleStart := time.Now()
	before, err := readProcThreadStats(pid)
	if err != nil {
		return nil, err
	}
	timer := time.NewTimer(time.Duration(options.DurationSeconds * float64(time.Second)))
	select {
	case <-ctx.Done():
		timer.Stop()
		return nil, ctx.Err()
	case <-timer.C:
	}
	after, err := readProcThreadStats(pid)
	if err != nil {
		return nil, err
	}
	elapsedSeconds := time.Since(sampleStart).Seconds()
	if elapsedSeconds < 0.05 {
		elapsedSeconds = options.DurationSeconds
	}
	result.DurationSeconds = jvmlive.RoundFloat(elapsedSeconds, 3)

	rows := make([]jvmlive.ThreadCPURow, 0, len(after))
	hz := procClockTicksPerSecond
	if hz <= 0 {
		hz = 100
	}
	for tid, endStat := range after {
		startStat, ok := before[tid]
		if !ok {
			continue
		}
		if startStat.HasStartTime && endStat.HasStartTime && startStat.StartTime != endStat.StartTime {
			continue
		}
		delta := endStat.TotalJiffies - startStat.TotalJiffies
		if delta < 0 {
			delta = 0
		}
		cpuPercent := float64(delta) * 100 / (elapsedSeconds * float64(hz))
		rows = append(rows, jvmlive.ThreadCPURow{
			TID:             tid,
			NID:             fmt.Sprintf("0x%x", tid),
			Name:            endStat.Name,
			CPUPercent:      jvmlive.RoundFloat(cpuPercent, 2),
			TotalCPUSeconds: jvmlive.RoundFloat(float64(endStat.TotalJiffies)/float64(hz), 3),
			State:           endStat.State,
		})
	}
	jvmlive.SortThreadCPURows(rows, options.SortBy)
	if len(rows) > options.Top {
		rows = rows[:options.Top]
	}
	result.Rows = rows
	if options.WithThreadDump {
		_, jcmdErr := lookupJDKTool(javaHome, "jcmd")
		_, jstackErr := lookupJDKTool(javaHome, "jstack")
		if jcmdErr != nil && jstackErr != nil {
			result.Status = LiveDiagnosticStatusLimited
			result.ReasonCode = LiveDiagnosticReasonJDKToolMissing
			result.Message = jdkToolHint(javaHome, "jcmd", "jstack").Error()
			return result, nil
		}
		content, tool, dumpErr := runThreadDumpCommand(ctx, pid, javaHome)
		if dumpErr != nil {
			result.Status = LiveDiagnosticStatusLimited
			result.ReasonCode = LiveDiagnosticReasonThreadDumpFailed
			result.Message = dumpErr.Error()
			return result, nil
		}
		result.ThreadDumpIncluded = true
		result.Tool = "procfs+" + tool
		nids := make(map[string]bool, len(rows))
		for _, row := range rows {
			nids[row.NID] = true
		}
		stacks := jvmlive.ExtractThreadStacksByNID(string(content), nids)
		for i := range result.Rows {
			result.Rows[i].Stack = stacks[result.Rows[i].NID]
		}
	}
	return result, nil
}

func collectThreadCPUFromThreadDump(ctx context.Context, installDir, role, javaHome string, options ThreadCPUOptions, result *ThreadCPUResult) (*ThreadCPUResult, error) {
	_, jcmdErr := lookupJDKTool(javaHome, "jcmd")
	_, jstackErr := lookupJDKTool(javaHome, "jstack")
	if jcmdErr != nil && jstackErr != nil {
		result.Status = LiveDiagnosticStatusLimited
		result.ReasonCode = LiveDiagnosticReasonJDKToolMissing
		result.Message = jdkToolHint(javaHome, "jcmd", "jstack").Error()
		return result, nil
	}
	pid, err := findSeaTunnelPID(ctx, installDir, role)
	if err != nil {
		return nil, err
	}
	result.PID = pid
	sampleStart := time.Now()
	beforeDump, tool, err := runThreadDumpCommand(ctx, pid, javaHome)
	if err != nil {
		result.Status = LiveDiagnosticStatusLimited
		result.ReasonCode = LiveDiagnosticReasonThreadDumpFailed
		result.Message = err.Error()
		return result, nil
	}
	result.Tool = tool
	beforeStats := jvmlive.ParseThreadDumpCPUStats(string(beforeDump))
	if len(beforeStats) == 0 {
		result.Status = LiveDiagnosticStatusLimited
		result.ReasonCode = LiveDiagnosticReasonUnsupportedPlatform
		result.Message = "thread cpu sampling requires Linux /proc or JDK 11+ thread dump cpu metrics"
		return result, nil
	}
	timer := time.NewTimer(time.Duration(options.DurationSeconds * float64(time.Second)))
	select {
	case <-ctx.Done():
		timer.Stop()
		return nil, ctx.Err()
	case <-timer.C:
	}
	afterDump, afterTool, err := runThreadDumpCommand(ctx, pid, javaHome)
	if err != nil {
		result.Status = LiveDiagnosticStatusLimited
		result.ReasonCode = LiveDiagnosticReasonThreadDumpFailed
		result.Message = err.Error()
		return result, nil
	}
	if afterTool != "" {
		result.Tool = afterTool
	}
	elapsedSeconds := time.Since(sampleStart).Seconds()
	if elapsedSeconds < 0.05 {
		elapsedSeconds = options.DurationSeconds
	}
	result.DurationSeconds = jvmlive.RoundFloat(elapsedSeconds, 3)
	afterStats := jvmlive.ParseThreadDumpCPUStats(string(afterDump))
	result.Rows = buildThreadCPURowsFromDumpStats(beforeStats, afterStats, elapsedSeconds, options)
	result.ThreadDumpIncluded = options.WithThreadDump
	return result, nil
}

func buildThreadCPURowsFromDumpStats(beforeStats, afterStats []jvmlive.ThreadDumpCPUStat, elapsedSeconds float64, options ThreadCPUOptions) []jvmlive.ThreadCPURow {
	beforeByTID := make(map[int]jvmlive.ThreadDumpCPUStat, len(beforeStats))
	for _, item := range beforeStats {
		beforeByTID[item.TID] = item
	}
	rows := make([]jvmlive.ThreadCPURow, 0, len(afterStats))
	for _, endStat := range afterStats {
		startStat, ok := beforeByTID[endStat.TID]
		if !ok {
			continue
		}
		deltaMS := endStat.CPUMillis - startStat.CPUMillis
		if deltaMS < 0 {
			deltaMS = 0
		}
		cpuPercent := deltaMS * 100 / (elapsedSeconds * 1000)
		row := jvmlive.ThreadCPURow{
			TID:             endStat.TID,
			NID:             endStat.NID,
			Name:            endStat.Name,
			CPUPercent:      jvmlive.RoundFloat(cpuPercent, 2),
			TotalCPUSeconds: jvmlive.RoundFloat(endStat.CPUMillis/1000, 3),
			State:           endStat.State,
		}
		if options.WithThreadDump {
			row.Stack = endStat.Stack
		}
		rows = append(rows, row)
	}
	jvmlive.SortThreadCPURows(rows, options.SortBy)
	if options.Top > 0 && len(rows) > options.Top {
		rows = rows[:options.Top]
	}
	return rows
}

func CollectGCStat(ctx context.Context, installDir, role, javaHome string, intervalMS, count int) (*GCStatResult, error) {
	intervalMS, count, err := NormalizeGCStatOptions(intervalMS, count)
	if err != nil {
		return nil, err
	}
	pid, err := findSeaTunnelPID(ctx, installDir, role)
	if err != nil {
		return nil, err
	}
	result := &GCStatResult{
		Status:      LiveDiagnosticStatusCreated,
		PID:         pid,
		Role:        normalizeRole(role),
		InstallDir:  installDir,
		IntervalMS:  intervalMS,
		Count:       count,
		Samples:     []jvmlive.GCStatSample{},
		CollectedAt: time.Now().UTC(),
	}
	toolPath, err := lookupJDKTool(javaHome, "jstat")
	if err != nil {
		result.Status = LiveDiagnosticStatusLimited
		result.ReasonCode = LiveDiagnosticReasonJDKToolMissing
		result.Message = jdkMissingToolMessage(javaHome, "jstat")
		return result, nil
	}
	cmd := exec.CommandContext(ctx, toolPath, jstatGCStatArgs(pid, intervalMS, count)...)
	cmd.Env = append(os.Environ(), "LC_ALL=C", "LANG=C")
	output, err := cmd.CombinedOutput()
	result.RawOutput = string(output)
	if err != nil {
		return nil, fmt.Errorf("failed to collect jstat gccause: %s", formatCommandFailure("jstat", err, output))
	}
	samples, parseErr := jvmlive.ParseGCStatSamples(result.RawOutput)
	if parseErr != nil {
		return nil, fmt.Errorf("failed to parse jstat gccause output: %w", parseErr)
	}
	result.Tool = "jstat"
	result.Samples = samples
	result.Summary = jvmlive.SummarizeGCStatSamples(samples, intervalMS)
	return result, nil
}

func jstatGCStatArgs(pid, intervalMS, count int) []string {
	return []string{"-J-Duser.language=en", "-J-Duser.country=US", "-gccause", strconv.Itoa(pid), strconv.Itoa(intervalMS), strconv.Itoa(count)}
}

func CollectVMInfo(ctx context.Context, installDir, role, javaHome string, includeSystemProperties bool) (*VMInfoResult, error) {
	pid, err := findSeaTunnelPID(ctx, installDir, role)
	if err != nil {
		return nil, err
	}
	result := &VMInfoResult{
		Status:      LiveDiagnosticStatusCreated,
		PID:         pid,
		Role:        normalizeRole(role),
		InstallDir:  installDir,
		Summary:     map[string]string{},
		CollectedAt: time.Now().UTC(),
	}
	toolPath, err := lookupJDKTool(javaHome, "jcmd")
	if err != nil {
		result.Status = LiveDiagnosticStatusLimited
		result.ReasonCode = LiveDiagnosticReasonJDKToolMissing
		result.Message = jdkMissingToolMessage(javaHome, "jcmd")
		return result, nil
	}
	result.Tool = "jcmd"
	sections := []struct {
		name     string
		args     []string
		optional bool
		assign   func(string)
	}{
		{name: "VM.version", args: []string{strconv.Itoa(pid), "VM.version"}, assign: func(value string) { result.Version = value }},
		{name: "VM.flags", args: []string{strconv.Itoa(pid), "VM.flags"}, assign: func(value string) { result.Flags = jvmlive.RedactJVMText(value) }},
		{name: "VM.uptime", args: []string{strconv.Itoa(pid), "VM.uptime"}, assign: func(value string) { result.Uptime = value }},
		{name: "VM.command_line", args: []string{strconv.Itoa(pid), "VM.command_line"}, assign: func(value string) { result.CommandLine = jvmlive.RedactJVMText(value) }},
	}
	if includeSystemProperties {
		sections = append(sections, struct {
			name     string
			args     []string
			optional bool
			assign   func(string)
		}{
			name:     "VM.system_properties",
			args:     []string{strconv.Itoa(pid), "VM.system_properties"},
			optional: true,
			assign:   func(value string) { result.SystemProperties = jvmlive.RedactJVMText(value) },
		})
	}
	for _, section := range sections {
		output, cmdErr := exec.CommandContext(ctx, toolPath, section.args...).CombinedOutput()
		if cmdErr != nil {
			if section.optional {
				result.SystemPropertiesNote = fmt.Sprintf("failed to collect %s: %s", section.name, formatCommandFailure("jcmd", cmdErr, output))
				continue
			}
			return nil, fmt.Errorf("failed to collect %s: %s", section.name, formatCommandFailure("jcmd", cmdErr, output))
		}
		section.assign(jvmlive.StripJCmdPIDHeader(string(output)))
	}
	result.Summary = jvmlive.SummarizeVMInfo(result.Version, result.Flags, result.Uptime, result.SystemProperties)
	return result, nil
}

func readProcThreadStats(pid int) (map[int]jvmlive.ProcThreadStat, error) {
	taskDir := filepath.Join(procRootPath, strconv.Itoa(pid), "task")
	entries, err := os.ReadDir(taskDir)
	if err != nil {
		return nil, fmt.Errorf("read proc task directory: %w", err)
	}
	result := make(map[int]jvmlive.ProcThreadStat, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		tid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		content, err := os.ReadFile(filepath.Join(taskDir, entry.Name(), "stat"))
		if err != nil {
			continue
		}
		stat, err := jvmlive.ParseProcThreadStat(tid, string(content))
		if err != nil {
			continue
		}
		result[tid] = stat
	}
	if len(result) == 0 {
		return nil, fmt.Errorf("no readable threads under %s", taskDir)
	}
	return result, nil
}

func jdkMissingToolMessage(javaHome, tool string) string {
	if strings.TrimSpace(javaHome) != "" {
		return fmt.Sprintf("%s not found under the node JDK directory %s; use a full JDK image or configure a full JDK", tool, filepath.Join(javaHome, "bin"))
	}
	return fmt.Sprintf("%s not found; use a full JDK or install JDK tools", tool)
}

func MarshalThreadCPUResult(result *ThreadCPUResult) (string, error) {
	payload, err := json.Marshal(result)
	if err != nil {
		return "", err
	}
	return string(payload), nil
}

func MarshalGCStatResult(result *GCStatResult) (string, error) {
	payload, err := json.Marshal(result)
	if err != nil {
		return "", err
	}
	return string(payload), nil
}

func MarshalVMInfoResult(result *VMInfoResult) (string, error) {
	payload, err := json.Marshal(result)
	if err != nil {
		return "", err
	}
	return string(payload), nil
}
