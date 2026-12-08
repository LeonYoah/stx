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
)

func TestParseProcThreadStat(t *testing.T) {
	stat, err := parseProcThreadStat(123, "123 (worker thread) R 1 2 3 4 5 6 7 8 9 10 100 23 0 0 20 0 1 0 0 0")
	if err != nil {
		t.Fatalf("parse proc stat: %v", err)
	}
	if stat.tid != 123 || stat.name != "worker thread" || stat.state != "R" || stat.totalJiffies != 123 {
		t.Fatalf("unexpected proc stat: %+v", stat)
	}
}

func TestParseGCStatSamplesAndSummary(t *testing.T) {
	raw := `      S0      S1       E       O       M     CCS     YGC    YGCT     FGC    FGCT     CGC    CGCT  LGCC                          GCC
    0.00   82.40   74.20   86.10   64.20   61.00     418  12.410       6   4.820       0   0.000  Allocation Failure            No GC
   96.00    0.00   18.40   93.80   64.30   61.10     419  12.560       7   6.140       0   0.000  Allocation Failure            G1 Humongous Allocation`
	samples := ParseGCStatSamples(raw)
	if len(samples) != 2 {
		t.Fatalf("expected 2 samples, got %d", len(samples))
	}
	if samples[1].YGC != 419 || samples[1].FGC != 7 || samples[1].GCC != "G1 Humongous Allocation" {
		t.Fatalf("unexpected sample: %+v", samples[1])
	}
	summary := SummarizeGCStatSamples(samples, 1000)
	if summary.YGCDelta != 1 || summary.FGCDelta != 1 || summary.LastLGCC != "Allocation Failure" || summary.SampleCount != 2 {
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
	stacks := extractThreadStacksByNID(dump, map[string]bool{"0x489f": true})
	if !strings.Contains(stacks["0x489f"], "example.Hot.run") || strings.Contains(stacks["0x489f"], "other") {
		t.Fatalf("unexpected stack extraction: %#v", stacks)
	}
}

func TestCommandLineMatchesSeaTunnelUsesExactRoleToken(t *testing.T) {
	hybrid := "java\x00org.apache.seatunnel.core.starter.seatunnel.SeaTunnelServer\x00-c\x00/opt/seatunnel/config/seatunnel.yaml"
	worker := "java\x00org.apache.seatunnel.core.starter.seatunnel.SeaTunnelServer\x00-c\x00/opt/seatunnel/config/seatunnel.yaml\x00-r\x00worker"
	if !commandLineMatchesSeaTunnel(hybrid, "/opt/seatunnel", "hybrid") {
		t.Fatal("hybrid process should match")
	}
	if commandLineMatchesSeaTunnel(worker, "/opt/seatunnel", "hybrid") {
		t.Fatal("worker process must not match hybrid discovery")
	}
	if !commandLineMatchesSeaTunnel(worker, "/opt/seatunnel", "worker") {
		t.Fatal("worker process should match exact role")
	}
	if commandLineMatchesSeaTunnel(worker, "/opt/seatunnel-shell-shock;id", "worker") {
		t.Fatal("install dir mismatch must not match")
	}
}

func TestJstatGCStatArgsUseGCCause(t *testing.T) {
	args := jstatGCStatArgs(42, 1000, 5)
	if len(args) != 4 || args[0] != "-gccause" || args[1] != "42" || args[2] != "1000" || args[3] != "5" {
		t.Fatalf("unexpected jstat args: %#v", args)
	}
}

func TestStripJCmdPIDHeaderAndSummarizeVersion(t *testing.T) {
	output := stripJCmdPIDHeader("42:\nOpenJDK 64-Bit Server VM version 17.0.13+11")
	if output != "OpenJDK 64-Bit Server VM version 17.0.13+11" {
		t.Fatalf("unexpected stripped version: %q", output)
	}
	if got := summarizeJVMVersion(output); got != "17.0.13+11" {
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
	rows := []ThreadCPURow{
		{TID: 1, CPUPercent: 90, TotalCPUSeconds: 5},
		{TID: 2, CPUPercent: 10, TotalCPUSeconds: 500},
		{TID: 3, CPUPercent: 90, TotalCPUSeconds: 50},
	}
	sortThreadCPURows(rows, "cpu_percent")
	if rows[0].TID != 3 || rows[1].TID != 1 {
		t.Fatalf("cpu_percent 排序错误 / cpu_percent ordering is incorrect: %#v", rows)
	}
	sortThreadCPURows(rows, "cpu_time")
	if rows[0].TID != 2 || rows[1].TID != 3 || rows[2].TID != 1 {
		t.Fatalf("cpu_time 排序错误 / cpu_time ordering is incorrect: %#v", rows)
	}
	options, err := NormalizeThreadCPUOptions(2, 20, false, "cpu_time")
	if err != nil || options.SortBy != "cpu_time" {
		t.Fatalf("cpu_time 排序参数不应失败 / cpu_time sort option must pass: %+v %v", options, err)
	}
	if _, err := NormalizeThreadCPUOptions(2, 20, false, "name"); err == nil {
		t.Fatal("非法排序参数应被拒绝 / invalid sort option must be rejected")
	}
}
