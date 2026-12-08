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
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	LiveDiagnosticStatusCreated             = "created"
	LiveDiagnosticStatusLimited             = "limited"
	LiveDiagnosticReasonJDKToolMissing      = "JDK_TOOL_MISSING"
	LiveDiagnosticReasonUnsupportedPlatform = "UNSUPPORTED_PLATFORM"
)

type ThreadCPUOptions struct {
	DurationSeconds float64 `json:"duration_seconds"`
	Top             int     `json:"top"`
	WithThreadDump  bool    `json:"with_thread_dump"`
	SortBy          string  `json:"sort_by"`
}

type ThreadCPURow struct {
	TID             int     `json:"tid"`
	NID             string  `json:"nid"`
	Name            string  `json:"name"`
	CPUPercent      float64 `json:"cpu_percent"`
	TotalCPUSeconds float64 `json:"total_cpu_seconds"`
	State           string  `json:"state"`
	Stack           string  `json:"stack,omitempty"`
}

type ThreadCPUResult struct {
	Status             string         `json:"status"`
	ReasonCode         string         `json:"reason_code,omitempty"`
	Message            string         `json:"message,omitempty"`
	PID                int            `json:"pid"`
	Role               string         `json:"role"`
	InstallDir         string         `json:"install_dir"`
	Tool               string         `json:"tool"`
	DurationSeconds    float64        `json:"duration_seconds"`
	Top                int            `json:"top"`
	ThreadDumpIncluded bool           `json:"thread_dump_included"`
	SortBy             string         `json:"sort_by"`
	Rows               []ThreadCPURow `json:"rows"`
	ThreadDumpPath     string         `json:"thread_dump_path,omitempty"`
	CollectedAt        time.Time      `json:"collected_at"`
}

type GCStatSample struct {
	Index int     `json:"index"`
	S0    float64 `json:"s0"`
	S1    float64 `json:"s1"`
	E     float64 `json:"e"`
	O     float64 `json:"o"`
	M     float64 `json:"m"`
	CCS   float64 `json:"ccs"`
	YGC   int64   `json:"ygc"`
	YGCT  float64 `json:"ygct"`
	FGC   int64   `json:"fgc"`
	FGCT  float64 `json:"fgct"`
	LGCC  string  `json:"lgcc"`
	GCC   string  `json:"gcc"`
}

type GCStatSummary struct {
	S0          float64 `json:"s0"`
	S1          float64 `json:"s1"`
	E           float64 `json:"e"`
	O           float64 `json:"o"`
	M           float64 `json:"m"`
	CCS         float64 `json:"ccs"`
	PeakE       float64 `json:"peak_e"`
	PeakO       float64 `json:"peak_o"`
	PeakM       float64 `json:"peak_m"`
	YGCDelta    int64   `json:"ygc_delta"`
	YGCTDelta   float64 `json:"ygct_delta"`
	FGCDelta    int64   `json:"fgc_delta"`
	FGCTDelta   float64 `json:"fgct_delta"`
	LastLGCC    string  `json:"last_lgcc"`
	LastGCC     string  `json:"last_gcc"`
	SampleCount int     `json:"sample_count"`
	IntervalMS  int     `json:"interval_ms"`
	DurationMS  int     `json:"duration_ms"`
}

type GCStatResult struct {
	Status      string         `json:"status"`
	ReasonCode  string         `json:"reason_code,omitempty"`
	Message     string         `json:"message,omitempty"`
	PID         int            `json:"pid"`
	Role        string         `json:"role"`
	InstallDir  string         `json:"install_dir"`
	Tool        string         `json:"tool"`
	IntervalMS  int            `json:"interval_ms"`
	Count       int            `json:"count"`
	RawOutput   string         `json:"raw_output"`
	Samples     []GCStatSample `json:"samples"`
	Summary     GCStatSummary  `json:"summary"`
	CollectedAt time.Time      `json:"collected_at"`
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

type procThreadStat struct {
	tid          int
	name         string
	state        string
	totalJiffies int64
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
		Rows:            []ThreadCPURow{},
		CollectedAt:     time.Now().UTC(),
	}
	if runtime.GOOS != "linux" {
		result.Status = LiveDiagnosticStatusLimited
		result.ReasonCode = LiveDiagnosticReasonUnsupportedPlatform
		result.Message = "thread cpu sampling requires Linux /proc"
		return result, nil
	}
	pid, err := findSeaTunnelPID(installDir, role)
	if err != nil {
		return nil, err
	}
	result.PID = pid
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
	rows := make([]ThreadCPURow, 0, len(after))
	hz := procClockTicksPerSecond
	if hz <= 0 {
		hz = 100
	}
	for tid, endStat := range after {
		startStat, ok := before[tid]
		if !ok {
			continue
		}
		delta := endStat.totalJiffies - startStat.totalJiffies
		if delta < 0 {
			delta = 0
		}
		cpuPercent := float64(delta) * 100 / (options.DurationSeconds * float64(hz))
		rows = append(rows, ThreadCPURow{
			TID:             tid,
			NID:             fmt.Sprintf("0x%x", tid),
			Name:            endStat.name,
			CPUPercent:      roundFloat(cpuPercent, 2),
			TotalCPUSeconds: roundFloat(float64(endStat.totalJiffies)/float64(hz), 3),
			State:           endStat.state,
		})
	}
	sortThreadCPURows(rows, options.SortBy)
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
			return nil, dumpErr
		}
		result.ThreadDumpIncluded = true
		result.Tool = "procfs+" + tool
		nids := make(map[string]bool, len(rows))
		for _, row := range rows {
			nids[row.NID] = true
		}
		stacks := extractThreadStacksByNID(string(content), nids)
		for i := range result.Rows {
			result.Rows[i].Stack = stacks[result.Rows[i].NID]
		}
	}
	return result, nil
}

func sortThreadCPURows(rows []ThreadCPURow, sortBy string) {
	sort.SliceStable(rows, func(i, j int) bool {
		if sortBy == "cpu_time" {
			if rows[i].TotalCPUSeconds != rows[j].TotalCPUSeconds {
				return rows[i].TotalCPUSeconds > rows[j].TotalCPUSeconds
			}
			if rows[i].CPUPercent != rows[j].CPUPercent {
				return rows[i].CPUPercent > rows[j].CPUPercent
			}
			return rows[i].TID < rows[j].TID
		}
		if rows[i].CPUPercent != rows[j].CPUPercent {
			return rows[i].CPUPercent > rows[j].CPUPercent
		}
		if rows[i].TotalCPUSeconds != rows[j].TotalCPUSeconds {
			return rows[i].TotalCPUSeconds > rows[j].TotalCPUSeconds
		}
		return rows[i].TID < rows[j].TID
	})
}

func CollectGCStat(ctx context.Context, installDir, role, javaHome string, intervalMS, count int) (*GCStatResult, error) {
	intervalMS, count, err := NormalizeGCStatOptions(intervalMS, count)
	if err != nil {
		return nil, err
	}
	pid, err := findSeaTunnelPID(installDir, role)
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
		Samples:     []GCStatSample{},
		CollectedAt: time.Now().UTC(),
	}
	toolPath, err := lookupJDKTool(javaHome, "jstat")
	if err != nil {
		result.Status = LiveDiagnosticStatusLimited
		result.ReasonCode = LiveDiagnosticReasonJDKToolMissing
		result.Message = jdkMissingToolMessage(javaHome, "jstat")
		return result, nil
	}
	output, err := exec.CommandContext(ctx, toolPath, jstatGCStatArgs(pid, intervalMS, count)...).CombinedOutput()
	result.RawOutput = string(output)
	if err != nil {
		return nil, fmt.Errorf("failed to collect jstat gccause: %s", formatCommandFailure("jstat", err, output))
	}
	result.Tool = "jstat"
	result.Samples = ParseGCStatSamples(result.RawOutput)
	result.Summary = SummarizeGCStatSamples(result.Samples, intervalMS)
	return result, nil
}

func jstatGCStatArgs(pid, intervalMS, count int) []string {
	return []string{"-gccause", strconv.Itoa(pid), strconv.Itoa(intervalMS), strconv.Itoa(count)}
}

func CollectVMInfo(ctx context.Context, installDir, role, javaHome string, includeSystemProperties bool) (*VMInfoResult, error) {
	pid, err := findSeaTunnelPID(installDir, role)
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
		name   string
		args   []string
		assign func(string)
	}{
		{name: "VM.version", args: []string{strconv.Itoa(pid), "VM.version"}, assign: func(value string) { result.Version = value }},
		{name: "VM.flags", args: []string{strconv.Itoa(pid), "VM.flags"}, assign: func(value string) { result.Flags = value }},
		{name: "VM.uptime", args: []string{strconv.Itoa(pid), "VM.uptime"}, assign: func(value string) { result.Uptime = value }},
		{name: "VM.command_line", args: []string{strconv.Itoa(pid), "VM.command_line"}, assign: func(value string) { result.CommandLine = value }},
	}
	if includeSystemProperties {
		sections = append(sections, struct {
			name   string
			args   []string
			assign func(string)
		}{name: "VM.system_properties", args: []string{strconv.Itoa(pid), "VM.system_properties"}, assign: func(value string) {
			result.SystemProperties = value
		}})
	}
	for _, section := range sections {
		output, cmdErr := exec.CommandContext(ctx, toolPath, section.args...).CombinedOutput()
		if cmdErr != nil {
			return nil, fmt.Errorf("failed to collect %s: %s", section.name, formatCommandFailure("jcmd", cmdErr, output))
		}
		section.assign(stripJCmdPIDHeader(string(output)))
	}
	result.Summary = summarizeVMInfo(result)
	return result, nil
}

func readProcThreadStats(pid int) (map[int]procThreadStat, error) {
	taskDir := filepath.Join(procRootPath, strconv.Itoa(pid), "task")
	entries, err := os.ReadDir(taskDir)
	if err != nil {
		return nil, fmt.Errorf("read proc task directory: %w", err)
	}
	result := make(map[int]procThreadStat, len(entries))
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
		stat, err := parseProcThreadStat(tid, string(content))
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

func parseProcThreadStat(tid int, content string) (procThreadStat, error) {
	open := strings.IndexByte(content, '(')
	closeIdx := strings.LastIndexByte(content, ')')
	if open < 0 || closeIdx <= open {
		return procThreadStat{}, fmt.Errorf("invalid proc stat format")
	}
	name := content[open+1 : closeIdx]
	rest := strings.Fields(strings.TrimSpace(content[closeIdx+1:]))
	if len(rest) < 13 {
		return procThreadStat{}, fmt.Errorf("invalid proc stat field count")
	}
	utime, err := strconv.ParseInt(rest[11], 10, 64)
	if err != nil {
		return procThreadStat{}, err
	}
	stime, err := strconv.ParseInt(rest[12], 10, 64)
	if err != nil {
		return procThreadStat{}, err
	}
	return procThreadStat{tid: tid, name: name, state: rest[0], totalJiffies: utime + stime}, nil
}

func extractThreadStacksByNID(dump string, wanted map[string]bool) map[string]string {
	result := map[string]string{}
	if strings.TrimSpace(dump) == "" || len(wanted) == 0 {
		return result
	}
	lines := strings.Split(dump, "\n")
	currentNID := ""
	var current []string
	flush := func() {
		if currentNID != "" && wanted[strings.ToLower(currentNID)] && len(current) > 0 {
			result[currentNID] = strings.TrimSpace(strings.Join(current, "\n"))
		}
		currentNID = ""
		current = nil
	}
	for _, line := range lines {
		if strings.HasPrefix(line, "\"") {
			flush()
			nid := parseNIDFromThreadHeader(line)
			if nid != "" {
				currentNID = strings.ToLower(nid)
				current = append(current, line)
			}
			continue
		}
		if currentNID != "" {
			current = append(current, line)
		}
	}
	flush()
	return result
}

func parseNIDFromThreadHeader(line string) string {
	idx := strings.Index(line, "nid=")
	if idx < 0 {
		return ""
	}
	value := line[idx+4:]
	end := strings.IndexAny(value, " \t")
	if end >= 0 {
		value = value[:end]
	}
	return strings.TrimSpace(value)
}

func ParseGCStatSamples(raw string) []GCStatSample {
	lines := strings.Split(raw, "\n")
	samples := make([]GCStatSample, 0, len(lines))
	lgccStart := -1
	gccStart := -1
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "S0") && strings.Contains(line, "LGCC") {
			lgccStart = strings.Index(line, "LGCC")
			gccStart = strings.LastIndex(line, "GCC")
			continue
		}
		if lgccStart < 0 || gccStart <= lgccStart {
			continue
		}
		if len(line) <= lgccStart {
			continue
		}
		numericFields := strings.Fields(line[:lgccStart])
		if len(numericFields) < 10 {
			continue
		}
		lgccEnd := gccStart
		if len(line) < lgccEnd {
			lgccEnd = len(line)
		}
		gccText := ""
		if len(line) > gccStart {
			gccText = strings.TrimSpace(line[gccStart:])
		}
		sample := GCStatSample{
			Index: len(samples) + 1,
			S0:    parseFloatField(numericFields[0]),
			S1:    parseFloatField(numericFields[1]),
			E:     parseFloatField(numericFields[2]),
			O:     parseFloatField(numericFields[3]),
			M:     parseFloatField(numericFields[4]),
			CCS:   parseFloatField(numericFields[5]),
			YGC:   parseIntField(numericFields[6]),
			YGCT:  parseFloatField(numericFields[7]),
			FGC:   parseIntField(numericFields[8]),
			FGCT:  parseFloatField(numericFields[9]),
			LGCC:  strings.TrimSpace(line[lgccStart:lgccEnd]),
			GCC:   gccText,
		}
		samples = append(samples, sample)
	}
	return samples
}

func SummarizeGCStatSamples(samples []GCStatSample, intervalMS int) GCStatSummary {
	summary := GCStatSummary{SampleCount: len(samples), IntervalMS: intervalMS}
	if len(samples) == 0 {
		return summary
	}
	latest := samples[len(samples)-1]
	summary.S0 = latest.S0
	summary.S1 = latest.S1
	summary.E = latest.E
	summary.O = latest.O
	summary.M = latest.M
	summary.CCS = latest.CCS
	summary.LastLGCC = latest.LGCC
	summary.LastGCC = latest.GCC
	for _, sample := range samples {
		summary.PeakE = maxFloat(summary.PeakE, sample.E)
		summary.PeakO = maxFloat(summary.PeakO, sample.O)
		summary.PeakM = maxFloat(summary.PeakM, sample.M)
	}
	first := samples[0]
	summary.YGCDelta = latest.YGC - first.YGC
	summary.YGCTDelta = roundFloat(latest.YGCT-first.YGCT, 3)
	summary.FGCDelta = latest.FGC - first.FGC
	summary.FGCTDelta = roundFloat(latest.FGCT-first.FGCT, 3)
	summary.DurationMS = intervalMS * maxInt(len(samples)-1, 0)
	return summary
}

func stripJCmdPIDHeader(output string) string {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	if len(lines) > 0 {
		first := strings.TrimSpace(lines[0])
		if strings.HasSuffix(first, ":") {
			if _, err := strconv.Atoi(strings.TrimSuffix(first, ":")); err == nil {
				lines = lines[1:]
			}
		}
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

func summarizeJVMVersion(output string) string {
	trimmed := strings.TrimSpace(output)
	if index := strings.Index(trimmed, " version "); index >= 0 {
		return strings.TrimSpace(trimmed[index+len(" version "):])
	}
	return trimmed
}

func summarizeVMInfo(result *VMInfoResult) map[string]string {
	summary := map[string]string{}
	if result == nil {
		return summary
	}
	if version := summarizeJVMVersion(result.Version); version != "" {
		summary["java_version"] = version
	}
	for _, line := range strings.Split(result.SystemProperties, "\n") {
		if strings.HasPrefix(line, "java.version=") {
			summary["java_version"] = strings.TrimPrefix(line, "java.version=")
		}
		if strings.HasPrefix(line, "java.home=") {
			summary["java_home"] = strings.TrimPrefix(line, "java.home=")
		}
		if strings.HasPrefix(line, "java.vm.name=") {
			summary["java_vm_name"] = strings.TrimPrefix(line, "java.vm.name=")
		}
	}
	for _, token := range strings.Fields(result.Flags) {
		switch {
		case strings.HasPrefix(token, "-Xmx"):
			summary["xmx"] = strings.TrimPrefix(token, "-Xmx")
		case strings.HasPrefix(token, "-Xms"):
			summary["xms"] = strings.TrimPrefix(token, "-Xms")
		case strings.HasPrefix(token, "-XX:MaxHeapSize="):
			if summary["xmx"] == "" {
				summary["xmx"] = formatJVMHeapBytes(strings.TrimPrefix(token, "-XX:MaxHeapSize="))
			}
		case strings.HasPrefix(token, "-XX:InitialHeapSize="):
			if summary["xms"] == "" {
				summary["xms"] = formatJVMHeapBytes(strings.TrimPrefix(token, "-XX:InitialHeapSize="))
			}
		case strings.HasPrefix(token, "-XX:+Use") && strings.HasSuffix(token, "GC"):
			summary["gc_algorithm"] = strings.TrimSuffix(strings.TrimPrefix(token, "-XX:+Use"), "GC")
		}
	}
	if fields := strings.Fields(result.Uptime); len(fields) > 0 {
		summary["uptime"] = strings.TrimSpace(strings.TrimSuffix(result.Uptime, "\n"))
	}
	return summary
}

func jdkMissingToolMessage(javaHome, tool string) string {
	if strings.TrimSpace(javaHome) != "" {
		return fmt.Sprintf("%s not found under the node JDK directory %s; use a full JDK image or configure a full JDK", tool, filepath.Join(javaHome, "bin"))
	}
	return fmt.Sprintf("%s not found; use a full JDK or install JDK tools", tool)
}

func parseFloatField(value string) float64 {
	parsed, _ := strconv.ParseFloat(strings.TrimSpace(value), 64)
	return parsed
}

func parseIntField(value string) int64 {
	parsed, _ := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	return parsed
}

func formatJVMHeapBytes(raw string) string {
	trimmed := strings.TrimSpace(raw)
	bytes, err := strconv.ParseInt(trimmed, 10, 64)
	if err != nil || bytes <= 0 {
		return trimmed
	}
	const (
		kib = int64(1024)
		mib = 1024 * kib
		gib = 1024 * mib
	)
	switch {
	case bytes%gib == 0:
		return fmt.Sprintf("%dg", bytes/gib)
	case bytes%mib == 0:
		return fmt.Sprintf("%dm", bytes/mib)
	case bytes%kib == 0:
		return fmt.Sprintf("%dk", bytes/kib)
	default:
		return trimmed
	}
}

func roundFloat(value float64, places int) float64 {
	factor := 1.0
	for i := 0; i < places; i++ {
		factor *= 10
	}
	return float64(int(value*factor+0.5)) / factor
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func maxFloat(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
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
