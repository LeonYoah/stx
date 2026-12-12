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
	"math"
	"strings"
	"testing"
)

func TestParseGCStatSamplesRealJDK8AndJDK17LongCauses(t *testing.T) {
	jdk8Raw := strings.Join([]string{
		"  S0     S1     E      O      M     CCS    YGC     YGCT    FGC    FGCT     GCT   LGCC                 GCC                 ",
		"  0.00  99.80  34.12  71.45  94.10  89.20   1234   12.345    12    3.456   15.801 G1 Humongous Allocation No GC               ",
		"  0.00 100.00   8.11  78.90  94.20  89.25 12345678  1234.567   13    4.000 1238.567 Metadata GC Threshold Allocation Failure  ",
	}, "\n")

	samples8, err := ParseGCStatSamples(jdk8Raw)
	if err != nil {
		t.Fatalf("unexpected error parsing JDK 8 output: %v", err)
	}
	if len(samples8) != 2 {
		t.Fatalf("expected 2 samples, got %d", len(samples8))
	}
	if samples8[0].LGCC != "G1 Humongous Allocation" || samples8[0].GCC != "No GC" {
		t.Fatalf("corrupted JDK 8 LGCC/GCC: %+v", samples8[0])
	}
	if *samples8[1].YGC != 12345678 || samples8[1].LGCC != "Metadata GC Threshold" || samples8[1].GCC != "Allocation Failure" {
		t.Fatalf("corrupted JDK 8 wide YGC row: %+v", samples8[1])
	}

	jdk17Raw := strings.Join([]string{
		"  S0     S1     E      O      M     CCS    YGC     YGCT     FGC    FGCT     CGC    CGCT       GCT   LGCC                 GCC                 ",
		"     - 100.00  18.40  85.20  95.10      -    418   12.410       6    4.820      14    0.320    17.550 G1 Preventive Collection No GC               ",
		"     -      -      -      -      -      -      -        -       -        -       5    0.110     0.110 ZGC Allocation Stall ZGC Warmup          ",
	}, "\n")

	samples17, err := ParseGCStatSamples(jdk17Raw)
	if err != nil {
		t.Fatalf("unexpected error parsing JDK 17 output: %v", err)
	}
	if len(samples17) != 2 {
		t.Fatalf("expected 2 samples, got %d", len(samples17))
	}
	if samples17[0].S0 != nil || *samples17[0].S1 != 100.0 || *samples17[0].CGC != 14 || *samples17[0].CGCT != 0.32 || *samples17[0].GCT != 17.55 {
		t.Fatalf("unexpected JDK 17 numeric fields: %+v", samples17[0])
	}
	if samples17[0].LGCC != "G1 Preventive Collection" || samples17[0].GCC != "No GC" {
		t.Fatalf("corrupted JDK 17 LGCC/GCC: %+v", samples17[0])
	}
	if samples17[1].O != nil || samples17[1].LGCC != "ZGC Allocation Stall" || samples17[1].GCC != "ZGC Warmup" {
		t.Fatalf("unexpected ZGC row: %+v", samples17[1])
	}

	summary := SummarizeGCStatSamples(samples8, 1000)
	if summary.YGCDelta == nil || *summary.YGCDelta != 12345678-1234 || summary.LastLGCC != "Metadata GC Threshold" {
		t.Fatalf("unexpected summary: %+v", summary)
	}
}

func TestParseGCStatSamplesCommaLocaleAndEmptyInput(t *testing.T) {
	commaRaw := strings.Join([]string{
		"  S0     S1     E      O      M     CCS    YGC     YGCT    FGC    FGCT     GCT   LGCC                 GCC                 ",
		"  0,00  51,22  14,10  62,50  90,00  81,00     10    0,125     1    0,400    0,525 Allocation Failure   No GC               ",
	}, "\n")
	samples, err := ParseGCStatSamples(commaRaw)
	if err != nil {
		t.Fatalf("expected comma decimal parse to succeed, got %v", err)
	}
	if *samples[0].S1 != 51.22 || *samples[0].YGCT != 0.125 {
		t.Fatalf("unexpected comma parsed sample: %+v", samples[0])
	}

	if _, err := ParseGCStatSamples("  S0 S1 E O M CCS YGC YGCT FGC FGCT GCT LGCC GCC\n"); err == nil {
		t.Fatal("expected error when jstat produces zero samples")
	}
}

func TestExtractThreadStacksByNIDStopsAtBlankLineAndIgnoresNameNID(t *testing.T) {
	dump := strings.Join([]string{
		`"fake nid=0xdead thread" #1 prio=5 os_prio=0 tid=0x1 nid=0x10 runnable`,
		`   java.lang.Thread.State: RUNNABLE`,
		``,
		`"last-hot" #2 prio=5 os_prio=0 tid=0x2 nid=0x42 runnable`,
		`   java.lang.Thread.State: RUNNABLE`,
		`        at org.apache.seatunnel.Hot.run(Hot.java:10)`,
		``,
		`JNI global refs: 42, weak refs: 10`,
		`Found 1 Java-level deadlock:`,
	}, "\n")

	stacks := ExtractThreadStacksByNID(dump, map[string]bool{"0x42": true, "0xdead": true})
	if _, exists := stacks["0xdead"]; exists {
		t.Fatalf("must not parse nid= inside thread name: %#v", stacks)
	}
	if !strings.Contains(stacks["0x42"], "Hot.run") || strings.Contains(stacks["0x42"], "JNI global refs") {
		t.Fatalf("stack must terminate at blank line before JVM footers: %q", stacks["0x42"])
	}
}

func TestExtractThreadStacksByNIDMatchesDecimalMacOSNIDWithHexKey(t *testing.T) {
	dump := strings.Join([]string{
		`"C2 CompilerThread0" #14 [29699] daemon prio=9 os_prio=31 cpu=4365.56ms elapsed=400.55s tid=0x0000000127010800 nid=29699 waiting on condition  [0x0000000000000000]`,
		`   java.lang.Thread.State: RUNNABLE`,
		`   No compile task`,
	}, "\n")

	stacks := ExtractThreadStacksByNID(dump, map[string]bool{"0x7403": true})
	if !strings.Contains(stacks["0x7403"], "C2 CompilerThread0") {
		t.Fatalf("expected decimal nid=29699 to match hex key 0x7403, got: %#v", stacks)
	}
}

func TestParseThreadDumpCPUStatsSupportsMacOSJDK21AndRejectsJDK8WithoutCPU(t *testing.T) {
	macDump := strings.Join([]string{
		`"Reference Handler" #9 [22275] daemon prio=10 os_prio=31 cpu=1.25s elapsed=312.86s tid=0x000000012901d000 nid=22275 waiting on condition  [0x000000016caf2000]`,
		`   java.lang.Thread.State: RUNNABLE`,
		`        at java.lang.ref.Reference.processPendingReferences(Reference.java:246)`,
		``,
		`"Worker-Hex" #12 prio=5 os_prio=0 cpu=42.50ms tid=0x2 nid=0x489f runnable`,
		`   java.lang.Thread.State: TIMED_WAITING`,
	}, "\n")

	stats := ParseThreadDumpCPUStats(macDump)
	if len(stats) != 2 {
		t.Fatalf("expected 2 thread cpu stats, got %d (%+v)", len(stats), stats)
	}
	if stats[0].TID != 22275 || stats[0].NID != "0x5703" || stats[0].CPUMillis != 1250 || stats[0].State != "RUNNABLE" || !strings.Contains(stats[0].Stack, "processPendingReferences") {
		t.Fatalf("unexpected decimal thread stat: %+v", stats[0])
	}
	if stats[1].TID != 0x489f || stats[1].NID != "0x489f" || stats[1].CPUMillis != 42.5 || stats[1].State != "TIMED_WAITING" {
		t.Fatalf("unexpected hex thread stat: %+v", stats[1])
	}

	jdk8Dump := `"main" #1 prio=5 os_prio=0 tid=0x00007f001 nid=0x10 runnable` + "\n   java.lang.Thread.State: RUNNABLE\n"
	if len(ParseThreadDumpCPUStats(jdk8Dump)) != 0 {
		t.Fatalf("expected empty stats when cpu= is absent")
	}
}

func TestSummarizeJVMVersionMultiLineAndRoundFloat(t *testing.T) {
	v8 := "OpenJDK 64-Bit Server VM version 25.492-b09\nJDK 8.0_492"
	if got := SummarizeJVMVersion(v8); got != "JDK 8.0_492" {
		t.Fatalf("expected JDK 8.0_492, got %q", got)
	}
	v17 := "OpenJDK 64-Bit Server VM version 17.0.14+1-b1367.22\nJDK 17.0.14"
	if got := SummarizeJVMVersion(v17); got != "JDK 17.0.14" {
		t.Fatalf("expected JDK 17.0.14, got %q", got)
	}
	if strings.Contains(SummarizeJVMVersion("42:\nOpenJDK 64-Bit Server VM version 17.0.13+11"), "\n") {
		t.Fatal("SummarizeJVMVersion must not emit embedded newlines")
	}
	if RoundFloat(-1.266, 2) != -1.27 || RoundFloat(-1.5, 0) != -2 || RoundFloat(math.NaN(), 2) != 0 {
		t.Fatalf("RoundFloat failed on negative or NaN: got=%v", RoundFloat(-1.266, 2))
	}
}

func TestRedactJVMText(t *testing.T) {
	input := strings.Join([]string{
		"jvm_args: -Xmx2g -Djavax.net.ssl.keyStorePassword=mysecret -Dcustom.token=tok123 --password plainpass -Duser.dir=/opt/st",
		"mysql.url=mysql://admin:topsecret@10.0.0.1:3306/db",
		"Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.payload.sig",
		"custom.passphrase=hello world",
		"escaped.key\\=password=val123",
	}, "\n")
	out := RedactJVMText(input)
	for _, leaked := range []string{"mysecret", "tok123", "plainpass", "topsecret", "eyJhbGciOiJIUzI1NiJ9", "hello world", "val123"} {
		if strings.Contains(out, leaked) {
			t.Fatalf("secret %q leaked in redacted text:\n%s", leaked, out)
		}
	}
	if !strings.Contains(out, "-Duser.dir=/opt/st") {
		t.Fatalf("non-secret flag should be preserved:\n%s", out)
	}
}
