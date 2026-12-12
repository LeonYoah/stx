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
	"strings"
	"testing"

	"github.com/LeonYoah/stx/internal/jvmlive"
)

func TestParseProcThreadStat(t *testing.T) {
	stat, err := jvmlive.ParseProcThreadStat(123, "123 (worker thread) R 1 2 3 4 5 6 7 8 9 10 100 23 0 0 20 0 1 0 98765 0")
	if err != nil {
		t.Fatalf("parse proc stat: %v", err)
	}
	if stat.TID != 123 || stat.Name != "worker thread" || stat.State != "R" || stat.TotalJiffies != 123 || !stat.HasStartTime || stat.StartTime != 98765 {
		t.Fatalf("unexpected proc stat: %+v", stat)
	}
}

func TestParseGCStatSamplesAndSummary(t *testing.T) {
	raw := `      S0     S1      E      O      M     CCS    YGC    YGCT     FGC    FGCT    CGC    CGCT      GCT  LGCC                 GCC
    0.00  82.40  74.20  86.10  64.20   61.00    418  12.410       6   4.820      0   0.000   17.230  G1 Humongous Allocation No GC
   96.00   0.00  18.40  93.80  64.30   61.10    419  12.560       7   6.140      0   0.000   18.700  Allocation Failure   G1 Humongous Allocation`
	samples, err := jvmlive.ParseGCStatSamples(raw)
	if err != nil {
		t.Fatalf("unexpected parse error: %v", err)
	}
	if len(samples) != 2 {
		t.Fatalf("expected 2 samples, got %d", len(samples))
	}
	if samples[0].LGCC != "G1 Humongous Allocation" || samples[0].GCC != "No GC" {
		t.Fatalf("unexpected sample[0]: %+v", samples[0])
	}
	if *samples[1].YGC != 419 || *samples[1].FGC != 7 || samples[1].GCC != "G1 Humongous Allocation" {
		t.Fatalf("unexpected sample[1]: %+v", samples[1])
	}
	summary := jvmlive.SummarizeGCStatSamples(samples, 1000)
	if *summary.YGCDelta != 1 || *summary.FGCDelta != 1 || summary.LastLGCC != "Allocation Failure" || summary.SampleCount != 2 {
		t.Fatalf("unexpected summary: %+v", summary)
	}
}

func TestExtractThreadStacksByNID(t *testing.T) {
	dump := `"idle" #1 prio=5 os_prio=0 tid=0x1 nid=0x10 waiting
   java.lang.Thread.State: WAITING

"hot thread" #2 prio=5 os_prio=0 tid=0x2 nid=0x489f runnable
   java.lang.Thread.State: RUNNABLE
        at example.Hot.run(Hot.java:1)

"other" #3 prio=5 os_prio=0 tid=0x3 nid=0x20 runnable
   java.lang.Thread.State: RUNNABLE`
	stacks := jvmlive.ExtractThreadStacksByNID(dump, map[string]bool{"0x489f": true})
	if !strings.Contains(stacks["0x489f"], "example.Hot.run") || strings.Contains(stacks["0x489f"], "other") {
		t.Fatalf("unexpected stack extraction: %#v", stacks)
	}
}

func TestJstatGCStatArgsUseGCCauseAndEnglishLocale(t *testing.T) {
	args := jstatGCStatArgs(42, 1000, 5)
	expected := []string{"-J-Duser.language=en", "-J-Duser.country=US", "-gccause", "42", "1000", "5"}
	if len(args) != len(expected) {
		t.Fatalf("unexpected jstat args: %#v", args)
	}
	for i := range expected {
		if args[i] != expected[i] {
			t.Fatalf("arg[%d]=%q, want %q", i, args[i], expected[i])
		}
	}
}

func TestStripJCmdPIDHeaderAndSummarizeVersion(t *testing.T) {
	output := jvmlive.StripJCmdPIDHeader("42:\nOpenJDK 64-Bit Server VM version 17.0.13+11\nJDK 17.0.13")
	if !strings.HasPrefix(output, "OpenJDK 64-Bit Server VM") {
		t.Fatalf("unexpected stripped version: %q", output)
	}
	if got := jvmlive.SummarizeJVMVersion(output); got != "JDK 17.0.13" {
		t.Fatalf("unexpected java version summary: %q", got)
	}
}

func TestLiveDiagnosticOptionLimits(t *testing.T) {
	if _, err := NormalizeThreadCPUOptions(11, 20, false, ""); err == nil {
		t.Fatal("expected duration limit error")
	}
	if _, err := NormalizeThreadCPUOptions(2, 101, false, ""); err == nil {
		t.Fatal("expected top limit error")
	}
	if _, _, err := NormalizeGCStatOptions(499, 5); err == nil {
		t.Fatal("expected interval limit error")
	}
	if _, _, err := NormalizeGCStatOptions(1000, 31); err == nil {
		t.Fatal("expected count limit error")
	}
	if _, _, err := NormalizeGCStatOptions(3000, 21); err == nil {
		t.Fatal("expected total duration limit error")
	}
	if _, err := NormalizeThreadCPUOptions(-1, 20, false, ""); err == nil {
		t.Fatal("expected negative duration error")
	}
	if _, _, err := NormalizeGCStatOptions(-1, 5); err == nil {
		t.Fatal("expected negative interval error")
	}
}

func TestThreadCPUSortByCPUTimeOrdersLongRunningThreads(t *testing.T) {
	rows := []jvmlive.ThreadCPURow{
		{TID: 1, CPUPercent: 90, TotalCPUSeconds: 5},
		{TID: 2, CPUPercent: 10, TotalCPUSeconds: 500},
		{TID: 3, CPUPercent: 90, TotalCPUSeconds: 50},
	}
	jvmlive.SortThreadCPURows(rows, "cpu_percent")
	if rows[0].TID != 3 || rows[1].TID != 1 {
		t.Fatalf("cpu_percent ordering is incorrect: %#v", rows)
	}
	jvmlive.SortThreadCPURows(rows, "cpu_time")
	if rows[0].TID != 2 || rows[1].TID != 3 || rows[2].TID != 1 {
		t.Fatalf("cpu_time ordering is incorrect: %#v", rows)
	}
	options, err := NormalizeThreadCPUOptions(2, 20, false, "cpu_time")
	if err != nil || options.SortBy != "cpu_time" {
		t.Fatalf("cpu_time sort option must pass: %+v %v", options, err)
	}
	if _, err := NormalizeThreadCPUOptions(2, 20, false, "name"); err == nil {
		t.Fatal("invalid sort option must be rejected")
	}
}

func TestBuildThreadCPURowsFromDumpStatsComputesDeltaAndRespectsWithThreadDump(t *testing.T) {
	before := jvmlive.ParseThreadDumpCPUStats(strings.Join([]string{
		`"hot-worker" #21 [29699] prio=5 os_prio=31 cpu=100.00ms tid=0x1 nid=29699 runnable`,
		`   java.lang.Thread.State: RUNNABLE`,
		`        at example.Hot.spin(Hot.java:12)`,
		``,
		`"idle-worker" #22 [29955] daemon prio=5 os_prio=31 cpu=5000.00ms tid=0x2 nid=29955 waiting on condition`,
		`   java.lang.Thread.State: WAITING`,
	}, "\n"))
	after := jvmlive.ParseThreadDumpCPUStats(strings.Join([]string{
		`"hot-worker" #21 [29699] prio=5 os_prio=31 cpu=900.00ms tid=0x1 nid=29699 runnable`,
		`   java.lang.Thread.State: RUNNABLE`,
		`        at example.Hot.spin(Hot.java:18)`,
		``,
		`"idle-worker" #22 [29955] daemon prio=5 os_prio=31 cpu=5000.00ms tid=0x2 nid=29955 waiting on condition`,
		`   java.lang.Thread.State: WAITING`,
	}, "\n"))

	rows := buildThreadCPURowsFromDumpStats(before, after, 1.0, ThreadCPUOptions{
		DurationSeconds: 1.0,
		Top:             1,
		WithThreadDump:  true,
		SortBy:          "cpu_percent",
	})
	if len(rows) != 1 || rows[0].TID != 29699 || rows[0].NID != "0x7403" || rows[0].CPUPercent != 80 || rows[0].TotalCPUSeconds != 0.9 || !strings.Contains(rows[0].Stack, "Hot.java:18") {
		t.Fatalf("unexpected macOS dump cpu rows: %+v", rows)
	}

	withoutDump := buildThreadCPURowsFromDumpStats(before, after, 1.0, ThreadCPUOptions{
		DurationSeconds: 1.0,
		Top:             5,
		WithThreadDump:  false,
		SortBy:          "cpu_time",
	})
	if len(withoutDump) != 2 || withoutDump[0].TID != 29955 || withoutDump[0].Stack != "" {
		t.Fatalf("unexpected cpu_time rows without stack: %+v", withoutDump)
	}
}
