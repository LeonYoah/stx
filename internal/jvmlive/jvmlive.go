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

package jvmlive

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

type ProcThreadStat struct {
	TID          int
	Name         string
	State        string
	TotalJiffies int64
	StartTime    int64
	HasStartTime bool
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

type ThreadDumpCPUStat struct {
	TID       int
	NID       string
	Name      string
	State     string
	CPUMillis float64
	Stack     string
}

type GCStatSample struct {
	Index int      `json:"index"`
	S0    *float64 `json:"s0"`
	S1    *float64 `json:"s1"`
	E     *float64 `json:"e"`
	O     *float64 `json:"o"`
	M     *float64 `json:"m"`
	CCS   *float64 `json:"ccs"`
	YGC   *int64   `json:"ygc"`
	YGCT  *float64 `json:"ygct"`
	FGC   *int64   `json:"fgc"`
	FGCT  *float64 `json:"fgct"`
	CGC   *int64   `json:"cgc,omitempty"`
	CGCT  *float64 `json:"cgct,omitempty"`
	GCT   *float64 `json:"gct,omitempty"`
	LGCC  string   `json:"lgcc"`
	GCC   string   `json:"gcc"`
}

type GCStatSummary struct {
	S0          *float64 `json:"s0"`
	S1          *float64 `json:"s1"`
	E           *float64 `json:"e"`
	O           *float64 `json:"o"`
	M           *float64 `json:"m"`
	CCS         *float64 `json:"ccs"`
	PeakE       *float64 `json:"peak_e"`
	PeakO       *float64 `json:"peak_o"`
	PeakM       *float64 `json:"peak_m"`
	YGCDelta    *int64   `json:"ygc_delta"`
	YGCTDelta   *float64 `json:"ygct_delta"`
	FGCDelta    *int64   `json:"fgc_delta"`
	FGCTDelta   *float64 `json:"fgct_delta"`
	CGCDelta    *int64   `json:"cgc_delta,omitempty"`
	CGCTDelta   *float64 `json:"cgct_delta,omitempty"`
	GCTDelta    *float64 `json:"gct_delta,omitempty"`
	LastLGCC    string   `json:"last_lgcc"`
	LastGCC     string   `json:"last_gcc"`
	SampleCount int      `json:"sample_count"`
	IntervalMS  int      `json:"interval_ms"`
	DurationMS  int      `json:"duration_ms"`
}

var knownHotSpotGCCauses = []string{
	"Metadata GC Clear Soft References",
	"WhiteBox Initiated Concurrent Mark",
	"JvmtiEnv ForceGarbageCollection",
	"Heap Inspection Initiated GC",
	"WhiteBox Initiated Young GC",
	"WhiteBox Initiated Full GC",
	"G1 Preventive Collection",
	"G1 Humongous Allocation",
	"Heap Dump Initiated GC",
	"G1 Periodic Collection",
	"CodeCache GC Threshold",
	"Metadata GC Threshold",
	"Concurrent Mark Abort",
	"GCLocker Initiated GC",
	"ZGC Allocation Stall",
	"G1 Evacuation Pause",
	"G1 Compaction Pause",
	"ZGC Allocation Rate",
	"Allocation Profiler",
	"Allocation Failure",
	"Diagnostic Command",
	"unknown GCCause",
	"ZGC High Usage",
	"Scavenge Alot",
	"ZGC Proactive",
	"Full GC Alot",
	"System.gc()",
	"ZGC Warmup",
	"Ergonomics",
	"ZGC Timer",
	"No GC",
}

var (
	multiSpaceSeparator = regexp.MustCompile(`\s{2,}`)
	urlUserinfoPattern  = regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*://[^\s/@:'"<>]+:)[^\s/@'"<>]+(@)`)
	bearerTokenPattern  = regexp.MustCompile(`(?i)\b(Bearer)\s+[A-Za-z0-9._~+/=-]+`)
	camelSplitPattern   = regexp.MustCompile(`([a-z0-9])([A-Z])`)
	inlineAssignPattern = regexp.MustCompile(`(^|[\s,;{(])(-D|--|-)?([A-Za-z_][A-Za-z0-9_.-]*)([ \t]*[:=][ \t]*)("[^"]*"|'[^']*'|[^\s,;}\]"']+)`)
	spaceFlagPattern    = regexp.MustCompile(`(?i)(^|\s)(--?[A-Za-z0-9_.-]+)(\s+)([^\s]+)`)
)

var sensitiveKeyTokens = []string{
	"password", "passwd", "pass", "pwd", "secret", "token", "apikey", "api_key",
	"access_key", "accesskey", "secret_key", "secretkey", "private_key", "privatekey",
	"passphrase", "credential", "credentials", "auth", "authorization", "cookie",
	"keystore", "truststore", "bearer",
}

func RoundFloat(value float64, places int) float64 {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return 0
	}
	if places <= 0 {
		return math.Round(value)
	}
	factor := math.Pow10(places)
	if math.IsNaN(factor) || math.IsInf(factor, 0) {
		return value
	}
	return math.Round(value*factor) / factor
}

func ParseProcThreadStat(tid int, content string) (ProcThreadStat, error) {
	open := strings.IndexByte(content, '(')
	closeIdx := strings.LastIndexByte(content, ')')
	if open < 0 || closeIdx <= open {
		return ProcThreadStat{}, fmt.Errorf("invalid proc stat format")
	}
	name := content[open+1 : closeIdx]
	rest := strings.Fields(strings.TrimSpace(content[closeIdx+1:]))
	if len(rest) < 13 {
		return ProcThreadStat{}, fmt.Errorf("invalid proc stat field count")
	}
	utime, err := strconv.ParseInt(rest[11], 10, 64)
	if err != nil {
		return ProcThreadStat{}, err
	}
	stime, err := strconv.ParseInt(rest[12], 10, 64)
	if err != nil {
		return ProcThreadStat{}, err
	}
	stat := ProcThreadStat{
		TID:          tid,
		Name:         name,
		State:        rest[0],
		TotalJiffies: utime + stime,
	}
	if len(rest) >= 20 {
		if startTime, parseErr := strconv.ParseInt(rest[19], 10, 64); parseErr == nil {
			stat.StartTime = startTime
			stat.HasStartTime = true
		}
	}
	return stat, nil
}

func SortThreadCPURows(rows []ThreadCPURow, sortBy string) {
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

func ParseNIDFromThreadHeader(line string) string {
	searchArea := line
	if lastQuote := strings.LastIndexByte(line, '"'); lastQuote >= 0 {
		searchArea = line[lastQuote+1:]
	}
	idx := strings.Index(searchArea, "nid=")
	if idx < 0 {
		return ""
	}
	value := searchArea[idx+4:]
	end := strings.IndexAny(value, " \t")
	if end >= 0 {
		value = value[:end]
	}
	return strings.TrimSpace(value)
}

func NormalizeThreadNID(raw string) (int, string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0, "", false
	}
	parsed, err := strconv.ParseInt(trimmed, 0, 64)
	if err != nil || parsed <= 0 {
		return 0, "", false
	}
	return int(parsed), fmt.Sprintf("0x%x", parsed), true
}

func ExtractThreadStacksByNID(dump string, wanted map[string]bool) map[string]string {
	result := map[string]string{}
	if strings.TrimSpace(dump) == "" || len(wanted) == 0 {
		return result
	}
	wantedNormalized := make(map[string]string, len(wanted)*2)
	for rawKey, enabled := range wanted {
		if !enabled {
			continue
		}
		lowerKey := strings.ToLower(strings.TrimSpace(rawKey))
		if lowerKey != "" {
			wantedNormalized[lowerKey] = rawKey
		}
		if _, hexNID, ok := NormalizeThreadNID(rawKey); ok {
			if _, exists := wantedNormalized[hexNID]; !exists {
				wantedNormalized[hexNID] = rawKey
			}
		}
	}
	lines := strings.Split(dump, "\n")
	currentMatchedKey := ""
	var current []string
	flush := func() {
		if currentMatchedKey != "" && len(current) > 0 {
			result[currentMatchedKey] = strings.TrimSpace(strings.Join(current, "\n"))
		}
		currentMatchedKey = ""
		current = nil
	}
	matchWanted := func(nid string) string {
		lower := strings.ToLower(strings.TrimSpace(nid))
		if targetKey, ok := wantedNormalized[lower]; ok {
			return targetKey
		}
		if _, hexNID, ok := NormalizeThreadNID(nid); ok {
			if targetKey, ok := wantedNormalized[hexNID]; ok {
				return targetKey
			}
		}
		return ""
	}
	for _, rawLine := range lines {
		line := strings.TrimRight(rawLine, "\r")
		if strings.TrimSpace(line) == "" {
			flush()
			continue
		}
		if strings.HasPrefix(line, "\"") {
			flush()
			nid := ParseNIDFromThreadHeader(line)
			if nid != "" {
				if matchedKey := matchWanted(nid); matchedKey != "" {
					currentMatchedKey = matchedKey
					current = append(current, line)
				}
			}
			continue
		}
		if currentMatchedKey != "" {
			current = append(current, line)
		}
	}
	flush()
	return result
}

func ParseThreadDumpCPUStats(dump string) []ThreadDumpCPUStat {
	if strings.TrimSpace(dump) == "" {
		return []ThreadDumpCPUStat{}
	}
	lines := strings.Split(dump, "\n")
	stats := make([]ThreadDumpCPUStat, 0)
	var current *ThreadDumpCPUStat
	var block []string

	flush := func() {
		if current != nil {
			current.Stack = strings.TrimSpace(strings.Join(block, "\n"))
			stats = append(stats, *current)
		}
		current = nil
		block = nil
	}

	for _, rawLine := range lines {
		line := strings.TrimRight(rawLine, "\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			flush()
			continue
		}
		if strings.HasPrefix(line, "\"") {
			flush()
			parsed, ok := parseThreadDumpHeaderCPUStat(line)
			if ok {
				current = &parsed
				block = []string{line}
			}
			continue
		}
		if current == nil {
			continue
		}
		block = append(block, line)
		if strings.HasPrefix(trimmed, "java.lang.Thread.State:") {
			stateRest := strings.TrimSpace(strings.TrimPrefix(trimmed, "java.lang.Thread.State:"))
			if stateFields := strings.Fields(stateRest); len(stateFields) > 0 {
				current.State = stateFields[0]
			}
		}
	}
	flush()
	return stats
}

func parseThreadDumpHeaderCPUStat(line string) (ThreadDumpCPUStat, bool) {
	firstQuote := strings.IndexByte(line, '"')
	lastQuote := strings.LastIndexByte(line, '"')
	if firstQuote < 0 || lastQuote <= firstQuote {
		return ThreadDumpCPUStat{}, false
	}
	name := strings.TrimSpace(line[firstQuote+1 : lastQuote])
	rest := strings.TrimSpace(line[lastQuote+1:])
	tid, hexNID, ok := NormalizeThreadNID(ParseNIDFromThreadHeader(line))
	if !ok {
		return ThreadDumpCPUStat{}, false
	}
	cpuMillis, hasCPU := parseThreadHeaderCPUMillis(rest)
	if !hasCPU {
		return ThreadDumpCPUStat{}, false
	}
	return ThreadDumpCPUStat{
		TID:       tid,
		NID:       hexNID,
		Name:      name,
		State:     parseThreadHeaderFallbackState(rest),
		CPUMillis: cpuMillis,
	}, true
}

func parseThreadHeaderCPUMillis(rest string) (float64, bool) {
	for _, field := range strings.Fields(rest) {
		if !strings.HasPrefix(field, "cpu=") {
			continue
		}
		rawVal := strings.TrimSpace(strings.TrimPrefix(field, "cpu="))
		if strings.HasSuffix(rawVal, "ms") {
			ms, err := strconv.ParseFloat(strings.TrimSuffix(rawVal, "ms"), 64)
			if err == nil && !math.IsNaN(ms) && !math.IsInf(ms, 0) && ms >= 0 {
				return ms, true
			}
			return 0, false
		}
		if strings.HasSuffix(rawVal, "s") {
			sec, err := strconv.ParseFloat(strings.TrimSuffix(rawVal, "s"), 64)
			if err == nil && !math.IsNaN(sec) && !math.IsInf(sec, 0) && sec >= 0 {
				return sec * 1000, true
			}
			return 0, false
		}
	}
	return 0, false
}

func parseThreadHeaderFallbackState(rest string) string {
	lower := strings.ToLower(rest)
	switch {
	case strings.Contains(lower, "runnable"):
		return "RUNNABLE"
	case strings.Contains(lower, "in object.wait"):
		return "WAITING"
	case strings.Contains(lower, "waiting"):
		return "WAITING"
	case strings.Contains(lower, "blocked"):
		return "BLOCKED"
	default:
		return ""
	}
}

func ParseGCStatSamples(raw string) ([]GCStatSample, error) {
	lines := strings.Split(raw, "\n")
	samples := make([]GCStatSample, 0, len(lines))
	var numericHeaders []string
	for _, rawLine := range lines {
		line := strings.TrimRight(rawLine, "\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if cols, ok := parseGCStatHeader(trimmed); ok {
			numericHeaders = cols
			continue
		}
		if len(numericHeaders) == 0 {
			continue
		}
		tokens, causeRest, ok := splitLeadingTokens(line, len(numericHeaders))
		if !ok {
			continue
		}
		sample, valid := buildGCStatSample(len(samples)+1, numericHeaders, tokens, causeRest)
		if !valid {
			continue
		}
		samples = append(samples, sample)
	}
	if len(samples) == 0 {
		return []GCStatSample{}, fmt.Errorf("no valid jstat -gccause samples parsed")
	}
	return samples, nil
}

func parseGCStatHeader(trimmed string) ([]string, bool) {
	fields := strings.Fields(trimmed)
	if len(fields) < 12 || fields[0] != "S0" {
		return nil, false
	}
	lgccIdx := -1
	for i, field := range fields {
		if field == "LGCC" {
			lgccIdx = i
			break
		}
	}
	if lgccIdx < 10 || lgccIdx+1 >= len(fields) || fields[lgccIdx+1] != "GCC" {
		return nil, false
	}
	return fields[:lgccIdx], true
}

func splitLeadingTokens(line string, count int) ([]string, string, bool) {
	tokens := make([]string, 0, count)
	i := 0
	n := len(line)
	for len(tokens) < count {
		for i < n && unicode.IsSpace(rune(line[i])) {
			i++
		}
		if i >= n {
			return nil, "", false
		}
		start := i
		for i < n && !unicode.IsSpace(rune(line[i])) {
			i++
		}
		tokens = append(tokens, line[start:i])
	}
	return tokens, strings.TrimSpace(line[i:]), true
}

func buildGCStatSample(index int, headers, tokens []string, causeRest string) (GCStatSample, bool) {
	sample := GCStatSample{Index: index}
	parsedNumeric := false
	for i, col := range headers {
		rawVal := strings.TrimSpace(tokens[i])
		switch col {
		case "S0":
			v, ok, bad := parseOptionalFloat(rawVal)
			if bad {
				return GCStatSample{}, false
			}
			sample.S0 = v
			parsedNumeric = parsedNumeric || ok
		case "S1":
			v, ok, bad := parseOptionalFloat(rawVal)
			if bad {
				return GCStatSample{}, false
			}
			sample.S1 = v
			parsedNumeric = parsedNumeric || ok
		case "E":
			v, ok, bad := parseOptionalFloat(rawVal)
			if bad {
				return GCStatSample{}, false
			}
			sample.E = v
			parsedNumeric = parsedNumeric || ok
		case "O":
			v, ok, bad := parseOptionalFloat(rawVal)
			if bad {
				return GCStatSample{}, false
			}
			sample.O = v
			parsedNumeric = parsedNumeric || ok
		case "M":
			v, ok, bad := parseOptionalFloat(rawVal)
			if bad {
				return GCStatSample{}, false
			}
			sample.M = v
			parsedNumeric = parsedNumeric || ok
		case "CCS":
			v, ok, bad := parseOptionalFloat(rawVal)
			if bad {
				return GCStatSample{}, false
			}
			sample.CCS = v
			parsedNumeric = parsedNumeric || ok
		case "YGC":
			v, ok, bad := parseOptionalInt(rawVal)
			if bad {
				return GCStatSample{}, false
			}
			sample.YGC = v
			parsedNumeric = parsedNumeric || ok
		case "YGCT":
			v, ok, bad := parseOptionalFloat(rawVal)
			if bad {
				return GCStatSample{}, false
			}
			sample.YGCT = v
			parsedNumeric = parsedNumeric || ok
		case "FGC":
			v, ok, bad := parseOptionalInt(rawVal)
			if bad {
				return GCStatSample{}, false
			}
			sample.FGC = v
			parsedNumeric = parsedNumeric || ok
		case "FGCT":
			v, ok, bad := parseOptionalFloat(rawVal)
			if bad {
				return GCStatSample{}, false
			}
			sample.FGCT = v
			parsedNumeric = parsedNumeric || ok
		case "CGC":
			v, ok, bad := parseOptionalInt(rawVal)
			if bad {
				return GCStatSample{}, false
			}
			sample.CGC = v
			parsedNumeric = parsedNumeric || ok
		case "CGCT":
			v, ok, bad := parseOptionalFloat(rawVal)
			if bad {
				return GCStatSample{}, false
			}
			sample.CGCT = v
			parsedNumeric = parsedNumeric || ok
		case "GCT":
			v, ok, bad := parseOptionalFloat(rawVal)
			if bad {
				return GCStatSample{}, false
			}
			sample.GCT = v
			parsedNumeric = parsedNumeric || ok
		}
	}
	if !parsedNumeric {
		return GCStatSample{}, false
	}
	sample.LGCC, sample.GCC = splitGCCausePair(causeRest)
	return sample, true
}

func parseOptionalFloat(raw string) (*float64, bool, bool) {
	if raw == "" || raw == "-" {
		return nil, false, false
	}
	normalized := normalizeLocaleDecimal(raw)
	parsed, err := strconv.ParseFloat(normalized, 64)
	if err != nil || math.IsNaN(parsed) || math.IsInf(parsed, 0) {
		return nil, false, true
	}
	return &parsed, true, false
}

func parseOptionalInt(raw string) (*int64, bool, bool) {
	if raw == "" || raw == "-" {
		return nil, false, false
	}
	parsed, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return nil, false, true
	}
	return &parsed, true, false
}

func normalizeLocaleDecimal(raw string) string {
	if !strings.Contains(raw, ".") && strings.Count(raw, ",") == 1 {
		return strings.ReplaceAll(raw, ",", ".")
	}
	return raw
}

func splitGCCausePair(rest string) (string, string) {
	trimmed := strings.TrimSpace(rest)
	if trimmed == "" {
		return "", ""
	}
	for _, cause := range knownHotSpotGCCauses {
		if trimmed == cause {
			return cause, ""
		}
		suffix := " " + cause
		if strings.HasSuffix(trimmed, suffix) {
			lgcc := strings.TrimSpace(strings.TrimSuffix(trimmed, suffix))
			return lgcc, cause
		}
	}
	if locs := multiSpaceSeparator.FindAllStringIndex(trimmed, -1); len(locs) > 0 {
		last := locs[len(locs)-1]
		return strings.TrimSpace(trimmed[:last[0]]), strings.TrimSpace(trimmed[last[1]:])
	}
	return trimmed, ""
}

func SummarizeGCStatSamples(samples []GCStatSample, intervalMS int) GCStatSummary {
	summary := GCStatSummary{SampleCount: len(samples), IntervalMS: intervalMS}
	if len(samples) == 0 {
		return summary
	}
	first := samples[0]
	latest := samples[len(samples)-1]
	summary.S0 = cloneFloatPtr(latest.S0)
	summary.S1 = cloneFloatPtr(latest.S1)
	summary.E = cloneFloatPtr(latest.E)
	summary.O = cloneFloatPtr(latest.O)
	summary.M = cloneFloatPtr(latest.M)
	summary.CCS = cloneFloatPtr(latest.CCS)
	summary.LastLGCC = latest.LGCC
	summary.LastGCC = latest.GCC
	for _, sample := range samples {
		summary.PeakE = maxFloatPtr(summary.PeakE, sample.E)
		summary.PeakO = maxFloatPtr(summary.PeakO, sample.O)
		summary.PeakM = maxFloatPtr(summary.PeakM, sample.M)
	}
	summary.YGCDelta = int64DeltaPtr(first.YGC, latest.YGC)
	summary.YGCTDelta = floatDeltaPtr(first.YGCT, latest.YGCT, 3)
	summary.FGCDelta = int64DeltaPtr(first.FGC, latest.FGC)
	summary.FGCTDelta = floatDeltaPtr(first.FGCT, latest.FGCT, 3)
	summary.CGCDelta = int64DeltaPtr(first.CGC, latest.CGC)
	summary.CGCTDelta = floatDeltaPtr(first.CGCT, latest.CGCT, 3)
	summary.GCTDelta = floatDeltaPtr(first.GCT, latest.GCT, 3)
	if len(samples) > 1 {
		summary.DurationMS = intervalMS * (len(samples) - 1)
	}
	return summary
}

func cloneFloatPtr(v *float64) *float64 {
	if v == nil {
		return nil
	}
	copyVal := *v
	return &copyVal
}

func maxFloatPtr(cur, candidate *float64) *float64 {
	if candidate == nil {
		return cur
	}
	if cur == nil || *candidate > *cur {
		copyVal := *candidate
		return &copyVal
	}
	return cur
}

func int64DeltaPtr(first, latest *int64) *int64 {
	if first == nil || latest == nil {
		return nil
	}
	delta := *latest - *first
	return &delta
}

func floatDeltaPtr(first, latest *float64, places int) *float64 {
	if first == nil || latest == nil {
		return nil
	}
	delta := RoundFloat(*latest-*first, places)
	return &delta
}

func StripJCmdPIDHeader(output string) string {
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

func SummarizeJVMVersion(output string) string {
	var firstNonEmpty string
	for _, rawLine := range strings.Split(output, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		if firstNonEmpty == "" {
			firstNonEmpty = line
		}
		if strings.HasPrefix(line, "JDK ") {
			return line
		}
	}
	if index := strings.Index(firstNonEmpty, " version "); index >= 0 {
		return strings.TrimSpace(firstNonEmpty[index+len(" version "):])
	}
	return firstNonEmpty
}

func FormatJVMHeapBytes(raw string) string {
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

func SummarizeVMInfo(version, flags, uptime, systemProperties string) map[string]string {
	summary := map[string]string{}
	if v := SummarizeJVMVersion(version); v != "" {
		summary["java_version"] = v
	}
	for _, line := range strings.Split(systemProperties, "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, "java.version="):
			summary["java_version"] = strings.TrimPrefix(trimmed, "java.version=")
		case strings.HasPrefix(trimmed, "java.home="):
			summary["java_home"] = strings.TrimPrefix(trimmed, "java.home=")
		case strings.HasPrefix(trimmed, "java.vm.name="):
			summary["java_vm_name"] = strings.TrimPrefix(trimmed, "java.vm.name=")
		}
	}
	for _, token := range strings.Fields(flags) {
		switch {
		case strings.HasPrefix(token, "-Xmx"):
			summary["xmx"] = strings.TrimPrefix(token, "-Xmx")
		case strings.HasPrefix(token, "-Xms"):
			summary["xms"] = strings.TrimPrefix(token, "-Xms")
		case strings.HasPrefix(token, "-XX:MaxHeapSize="):
			if summary["xmx"] == "" {
				summary["xmx"] = FormatJVMHeapBytes(strings.TrimPrefix(token, "-XX:MaxHeapSize="))
			}
		case strings.HasPrefix(token, "-XX:InitialHeapSize="):
			if summary["xms"] == "" {
				summary["xms"] = FormatJVMHeapBytes(strings.TrimPrefix(token, "-XX:InitialHeapSize="))
			}
		case strings.HasPrefix(token, "-XX:+Use") && strings.HasSuffix(token, "GC"):
			summary["gc_algorithm"] = strings.TrimSuffix(strings.TrimPrefix(token, "-XX:+Use"), "GC")
		}
	}
	if fields := strings.Fields(uptime); len(fields) > 0 {
		summary["uptime"] = strings.TrimSpace(strings.TrimSuffix(uptime, "\n"))
	}
	return summary
}

func RedactJVMText(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return raw
	}
	lines := strings.Split(raw, "\n")
	for i, line := range lines {
		lines[i] = redactJVMLine(line)
	}
	return strings.Join(lines, "\n")
}

func redactJVMLine(line string) string {
	line = urlUserinfoPattern.ReplaceAllString(line, `${1}******${2}`)
	line = bearerTokenPattern.ReplaceAllString(line, `${1} ******`)

	if redactedProp, ok := redactPropertyLine(line); ok {
		return redactedProp
	}

	line = inlineAssignPattern.ReplaceAllStringFunc(line, func(match string) string {
		parts := inlineAssignPattern.FindStringSubmatch(match)
		if len(parts) < 6 {
			return match
		}
		if !isSensitiveJVMKey(parts[3]) || isPlaceholderValue(parts[5]) {
			return match
		}
		return parts[1] + parts[2] + parts[3] + parts[4] + "******"
	})

	line = spaceFlagPattern.ReplaceAllStringFunc(line, func(match string) string {
		parts := spaceFlagPattern.FindStringSubmatch(match)
		if len(parts) < 5 {
			return match
		}
		key := strings.TrimLeft(parts[2], "-")
		if strings.ContainsAny(key, "=:") || !isSensitiveJVMKey(key) || isPlaceholderValue(parts[4]) {
			return match
		}
		if strings.HasPrefix(parts[4], "-") {
			return match
		}
		return parts[1] + parts[2] + parts[3] + "******"
	})
	return line
}

func redactPropertyLine(line string) (string, bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "-") {
		return "", false
	}
	sepIdx := -1
	sepLen := 1
	for i := 0; i < len(line); i++ {
		if line[i] == '\\' && i+1 < len(line) && (line[i+1] == '=' || line[i+1] == ':') {
			i++
			continue
		}
		if line[i] == '=' || line[i] == ':' {
			sepIdx = i
			break
		}
	}
	if sepIdx <= 0 {
		return "", false
	}
	keyPart := strings.TrimSpace(line[:sepIdx])
	if strings.ContainsAny(keyPart, " \t") {
		return "", false
	}
	cleanKey := strings.ReplaceAll(strings.ReplaceAll(keyPart, `\=`, "="), `\:`, ":")
	if !isSensitiveJVMKey(cleanKey) {
		return "", false
	}
	valPart := strings.TrimSpace(line[sepIdx+sepLen:])
	if isPlaceholderValue(valPart) {
		return line, true
	}
	return line[:sepIdx+sepLen] + "******", true
}

func isSensitiveJVMKey(key string) bool {
	split := camelSplitPattern.ReplaceAllString(strings.TrimSpace(key), "${1}_${2}")
	normalized := strings.ToLower(strings.NewReplacer(".", "_", "-", "_", "=", "_", ":", "_").Replace(split))
	parts := strings.FieldsFunc(normalized, func(r rune) bool { return r == '_' })
	for _, token := range sensitiveKeyTokens {
		if normalized == token || strings.HasSuffix(normalized, "_"+token) {
			return true
		}
		for _, part := range parts {
			if part == token {
				return true
			}
		}
	}
	return false
}

func isPlaceholderValue(val string) bool {
	trimmed := strings.TrimSpace(val)
	if len(trimmed) >= 2 && ((trimmed[0] == '"' && trimmed[len(trimmed)-1] == '"') || (trimmed[0] == '\'' && trimmed[len(trimmed)-1] == '\'')) {
		trimmed = strings.TrimSpace(trimmed[1 : len(trimmed)-1])
	}
	return (strings.HasPrefix(trimmed, "{{") && strings.HasSuffix(trimmed, "}}")) ||
		(strings.HasPrefix(trimmed, "${") && strings.HasSuffix(trimmed, "}"))
}
