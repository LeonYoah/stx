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
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/LeonYoah/stx/internal/apps/audit"
	"github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/jvmlive"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestParseK8sThreadCPUResultCalculatesHotRows(t *testing.T) {
	raw := `PID 42
HZ 100
SNAPSHOT start
1|1 (hot thread) R 1 1 1 1 1 1 1 1 1 1 100 50 0 0 0 0 0 0
2|2 (idle) S 1 1 1 1 1 1 1 1 1 1 0 0 0 0 0 0 0 0
SNAPSHOT end
1|1 (hot thread) R 1 1 1 1 1 1 1 1 1 1 300 50 0 0 0 0 0 0
2|2 (idle) S 1 1 1 1 1 1 1 1 1 1 10 0 0 0 0 0 0 0
`
	result, err := parseK8sThreadCPUResult(raw, DiagnosticResourceParams{DurationSeconds: 2, Top: 1})
	if err != nil {
		t.Fatalf("thread cpu 解析失败 / parsing thread cpu failed: %v", err)
	}
	rows := decodeThreadCPURows(result["rows"])
	if len(rows) != 1 || rows[0]["tid"] != 1 || rows[0]["nid"] != "0x1" || rows[0]["cpu_percent"] != float64(100) {
		t.Fatalf("thread cpu 行错误 / thread cpu rows are incorrect: %#v", rows)
	}
}

func TestParseK8sThreadCPUResultSortsByCPUTime(t *testing.T) {
	raw := `PID 42
HZ 100
SNAPSHOT start
1|1 (hot-now) R 1 1 1 1 1 1 1 1 1 1 0 0 0 0 0 0 0 0
2|2 (long-running) R 1 1 1 1 1 1 1 1 1 1 500 0 0 0 0 0 0 0
SNAPSHOT end
1|1 (hot-now) R 1 1 1 1 1 1 1 1 1 1 200 0 0 0 0 0 0 0
2|2 (long-running) R 1 1 1 1 1 1 1 1 1 1 510 0 0 0 0 0 0 0
`
	result, err := parseK8sThreadCPUResult(raw, DiagnosticResourceParams{DurationSeconds: 2, Top: 2, SortBy: "cpu_time"})
	if err != nil {
		t.Fatalf("thread cpu 解析失败 / parsing thread cpu failed: %v", err)
	}
	rows := decodeThreadCPURows(result["rows"])
	if len(rows) != 2 || rows[0]["tid"] != 2 || rows[1]["tid"] != 1 {
		t.Fatalf("cpu_time 排序错误 / cpu_time ordering is incorrect: %#v", rows)
	}
	if result["sort_by"] != "cpu_time" {
		t.Fatalf("结果缺少排序口径 / result sort_by is incorrect: %#v", result["sort_by"])
	}
}

func TestK8sGCStatShellUsesGCCause(t *testing.T) {
	if !strings.Contains(k8sJStatScript, `-gccause "$pid" "$1" "$2"`) {
		t.Fatalf("K8s jstat 脚本缺少 -gccause / k8s jstat script misses -gccause")
	}
	if !strings.Contains(k8sJStatScript, `-J-Duser.language=en`) {
		t.Fatalf("K8s jstat 脚本缺少英文区域参数 / k8s jstat script misses English locale flag")
	}
}

func TestParseK8sVMInfoResultExtractsVersionAndStripsPIDHeaders(t *testing.T) {
	result := parseK8sVMInfoResult(`PID 42
SECTION version
42:
OpenJDK 64-Bit Server VM version 17.0.13+11

SECTION flags
42:
-XX:+UseG1GC -Xmx2g

SECTION uptime
42:
123.4 s

SECTION command_line
42:
VM Arguments:
java_command: org.example.Main
`)
	if result["version"] != "OpenJDK 64-Bit Server VM version 17.0.13+11" || result["uptime"] != "123.4 s" {
		t.Fatalf("unexpected vm info parse: %#v", result)
	}
	summary, ok := result["summary"].(map[string]string)
	if !ok || summary["java_version"] != "17.0.13+11" || summary["xmx"] != "2g" || summary["gc_algorithm"] != "G1" {
		t.Fatalf("unexpected vm info summary: %#v", result["summary"])
	}
}

func TestParseK8sGCStatSamplesSupportsStandardGCCauseColumns(t *testing.T) {
	raw := `      S0      S1       E       O       M     CCS     YGC    YGCT     FGC    FGCT  LGCC                          GCC
    0.00   82.40   74.20   86.10   64.20   61.00     418  12.410       6   4.820  Allocation Failure            No GC
   96.00    0.00   18.40   93.80   64.30   61.10     419  12.560       7   6.140  Allocation Failure            G1 Humongous Allocation`
	samples := parseK8sGCStatSamples(raw)
	if len(samples) != 2 {
		t.Fatalf("GC 样本数量错误 / unexpected gc sample count: %d", len(samples))
	}
	if samples[1].YGC == nil || *samples[1].YGC != 419 || samples[1].FGC == nil || *samples[1].FGC != 7 || samples[1].GCC != "G1 Humongous Allocation" {
		t.Fatalf("GC 样本错误 / unexpected gc sample: %+v", samples[1])
	}
	summary := jvmlive.SummarizeGCStatSamples(samples, 1000)
	if summary.YGCDelta == nil || *summary.YGCDelta != 1 || summary.FGCDelta == nil || *summary.FGCDelta != 1 || summary.LastGCC != "G1 Humongous Allocation" {
		t.Fatalf("GC 摘要错误 / unexpected gc summary: %#v", summary)
	}
}

func TestWriteLiveJVMResultArtifactRedactsSensitiveValues(t *testing.T) {
	dir := t.TempDir()
	artifact, meta, err := writeLiveJVMResultArtifact(dir, `{"status":"created","pid":12,"flags":"-Ddb.password=secret123"}`, DiagnosticStepCodeCollectVMInfo, DiagnosticResourceVMInfo, DiagnosticTaskNodeTarget{HostID: 7, Role: "worker"})
	if err != nil {
		t.Fatalf("写入 JVM 产物失败 / writing live JVM artifact failed: %v", err)
	}
	if meta.PID != 12 {
		t.Fatalf("JVM 产物元数据错误 / unexpected metadata: %+v", meta)
	}
	content, err := os.ReadFile(filepath.Join(dir, filepath.Base(artifact.Path)))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(content), "secret123") || !strings.Contains(string(content), "***") {
		t.Fatalf("JVM 产物未脱敏 / artifact is not redacted: %s", string(content))
	}
}

func TestMarshalLimitedK8sLiveResultUsesStableReason(t *testing.T) {
	raw, err := marshalLimitedK8sLiveResult(DiagnosticResourceGCStat, "jstat", "JDK_TOOL_MISSING jstat")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(raw, `"reason_code":"JDK_TOOL_MISSING"`) || !strings.Contains(raw, `"status":"limited"`) {
		t.Fatalf("受限原因码错误 / limited reason is incorrect: %s", raw)
	}
}

func TestMarshalK8sExecutionLimitedResultUsesStableRBACReason(t *testing.T) {
	raw, limited, err := marshalK8sExecutionLimitedResult(DiagnosticResourceThreadCPU, "", staticError("pods/exec is forbidden"))
	if err != nil || !limited {
		t.Fatalf("expected limited result: limited=%v err=%v", limited, err)
	}
	if !strings.Contains(raw, `"reason_code":"K8S_EXEC_FORBIDDEN"`) || !strings.Contains(raw, "grant create pods/exec") {
		t.Fatalf("unexpected RBAC limited result: %s", raw)
	}
}

type staticError string

func (e staticError) Error() string { return string(e) }

func TestRecordK8sPodExecAuditLinksExecutionAndOmitsRawOutput(t *testing.T) {
	database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := database.AutoMigrate(&audit.AuditLog{}); err != nil {
		t.Fatalf("migrate audit log: %v", err)
	}
	repo := audit.NewRepository(database)
	service := &Service{auditRepo: repo}
	ctx := audit.WithCommandMetadata(context.Background(), audit.CommandMetadata{
		RequestID: "request-k8s-exec", ExecutionID: "exec-k8s-1", OwnerUserID: 17, OwnerUsername: "operator", ClientType: "cli",
	})
	service.recordK8sPodExecAudit(ctx, &cluster.Cluster{ID: 6}, "seatunnel", "worker-0", k8sThreadDumpScript, time.Minute, 2, "password=stdout-secret", "", nil)
	logs, total, err := repo.ListAuditLogs(ctx, &audit.AuditLogFilter{Action: "diagnostics.k8s.pod.exec", IncludeAll: true})
	if err != nil {
		t.Fatalf("list audit logs: %v", err)
	}
	if total != 1 || len(logs) != 1 {
		t.Fatalf("expected one exec audit row, total=%d len=%d", total, len(logs))
	}
	item := logs[0]
	if item.ExecutionID != "exec-k8s-1" || item.RequestID != "request-k8s-exec" || item.ClientType != "cli" || item.RiskLevel != "R1" || item.ResultStatus != "succeeded" {
		t.Fatalf("unexpected exec audit linkage: %+v", item)
	}
	for key := range item.Details {
		if key == "stdout" || key == "stderr" || key == "script" {
			t.Fatalf("exec audit details must not contain raw output or script: %#v", item.Details)
		}
	}
}

func TestBuildK8sDiagnosticTaskTargetsFiltersSelectedPods(t *testing.T) {
	service := &Service{}
	service.SetK8sRuntimeAccessor(&fakeK8sRuntimeAccessor{
		podsByCluster: map[string][]*k8s.PodInfo{
			"diag-k8s": {
				{Name: "diag-k8s-master-0", Role: "master"},
				{Name: "diag-k8s-worker-0", Role: "worker"},
			},
		},
	})
	clusterInfo := newK8sSessionClusterFixture(6, 10, "diag-k8s", "diag-k8s", "seatunnel")
	targets, err := service.buildK8sDiagnosticTaskTargets(context.Background(), clusterInfo, nil, []string{"diag-k8s-worker-0"}, DiagnosticTaskOptions{SelectedResources: []DiagnosticResourceCode{DiagnosticResourceThreadCPU}})
	if err != nil {
		t.Fatalf("build selected pod targets: %v", err)
	}
	if len(targets) != 1 || targets[0].PodName != "diag-k8s-worker-0" || targets[0].Role != "worker" {
		t.Fatalf("unexpected selected pod targets: %#v", targets)
	}

	targets, err = service.buildK8sDiagnosticTaskTargets(context.Background(), clusterInfo, []uint{2}, nil, DiagnosticTaskOptions{SelectedResources: []DiagnosticResourceCode{DiagnosticResourceThreadCPU}})
	if err != nil {
		t.Fatalf("build pod ordinal targets: %v", err)
	}
	if len(targets) != 1 || targets[0].PodName != "diag-k8s-worker-0" {
		t.Fatalf("unexpected pod ordinal targets: %#v", targets)
	}
	_, err = service.buildK8sDiagnosticTaskTargets(context.Background(), clusterInfo, nil, []string{"missing-pod"}, DiagnosticTaskOptions{SelectedResources: []DiagnosticResourceCode{DiagnosticResourceThreadCPU}})
	if err == nil {
		t.Fatal("missing selected pod must fail")
	}
}

func TestWriteLiveJVMResultArtifactRedactsNonAllowlistedSystemProperties(t *testing.T) {
	outputDir := t.TempDir()
	raw := `{"status":"created","tool":"jcmd","system_properties":"java.version=11.0.22\nos.name=Linux\ncustom.db.cred=super-secret-value\noss.ak=AKIAEXAMPLE"}`
	artifact, _, err := writeLiveJVMResultArtifact(outputDir, raw, DiagnosticStepCodeCollectVMInfo, DiagnosticResourceVMInfo, DiagnosticTaskNodeTarget{
		NodeID:   1,
		HostID:   2,
		HostName: "node-1",
		Role:     "worker",
	})
	if err != nil {
		t.Fatalf("writeLiveJVMResultArtifact: %v", err)
	}
	data, err := os.ReadFile(artifact.Path)
	if err != nil {
		t.Fatalf("read artifact: %v", err)
	}
	text := string(data)
	if !strings.Contains(text, "java.version=11.0.22") || !strings.Contains(text, "os.name=Linux") {
		t.Fatalf("allowlisted properties should be preserved: %s", text)
	}
	if strings.Contains(text, "super-secret-value") || strings.Contains(text, "AKIAEXAMPLE") {
		t.Fatalf("non-allowlisted system property values must be redacted: %s", text)
	}
	if !strings.Contains(text, "custom.db.cred=[REDACTED]") || !strings.Contains(text, "oss.ak=[REDACTED]") {
		t.Fatalf("expected redacted property placeholders: %s", text)
	}
}

type fakeK8sPodCommandExecutor struct {
	handler func(ctx context.Context, c *cluster.Cluster, namespace, podName string, command []string) (string, string, error)
}

func (f *fakeK8sPodCommandExecutor) ExecuteK8sPodCommand(ctx context.Context, c *cluster.Cluster, namespace, podName string, command []string) (string, string, error) {
	return f.handler(ctx, c, namespace, podName, command)
}

func TestParseK8sThreadCPUResultUsesUptimeAndSkipsTIDReuse(t *testing.T) {
	raw := `PID 42
HZ 100
UPTIME start 100.00
SNAPSHOT start
10|10 (worker-a) R 1 1 1 1 1 1 1 1 1 1 0 0 0 0 0 0 0 0 500
11|11 (reused-tid) S 1 1 1 1 1 1 1 1 1 1 0 0 0 0 0 0 0 0 100
UPTIME end 104.00
SNAPSHOT end
10|10 (worker-a) R 1 1 1 1 1 1 1 1 1 1 200 0 0 0 0 0 0 0 500
11|11 (reused-tid) R 1 1 1 1 1 1 1 1 1 1 100 0 0 0 0 0 0 0 999
`
	result, err := parseK8sThreadCPUResult(raw, DiagnosticResourceParams{DurationSeconds: 2, Top: 5})
	if err != nil {
		t.Fatalf("parseK8sThreadCPUResult: %v", err)
	}
	if result["elapsed_seconds"] != float64(4) {
		t.Fatalf("expected uptime delta 4s, got %#v", result["elapsed_seconds"])
	}
	rows := decodeThreadCPURows(result["rows"])
	if len(rows) != 1 || rows[0]["tid"] != 10 || rows[0]["cpu_percent"] != float64(50) {
		t.Fatalf("expected TID reuse skipped and 50%% cpu over 4s, got %#v", rows)
	}
}

func TestCollectK8sThreadCPUDegradesWhenThreadDumpFails(t *testing.T) {
	service := &Service{}
	exec := &fakeK8sPodCommandExecutor{
		handler: func(_ context.Context, _ *cluster.Cluster, _, _ string, command []string) (string, string, error) {
			script := strings.Join(command, " ")
			if strings.Contains(script, "SNAPSHOT start") {
				return `PID 42
HZ 100
UPTIME start 10.00
SNAPSHOT start
7|7 (hot) R 1 1 1 1 1 1 1 1 1 1 0 0 0 0 0 0 0 0 10
UPTIME end 11.00
SNAPSHOT end
7|7 (hot) R 1 1 1 1 1 1 1 1 1 1 50 0 0 0 0 0 0 0 10
`, "", nil
			}
			return "", "JDK_TOOL_MISSING jcmd/jstack", os.ErrNotExist
		},
	}
	payload, err := service.collectK8sThreadCPU(context.Background(), exec, &cluster.Cluster{ID: 6}, "ns", "pod-0", DiagnosticResourceParams{
		DurationSeconds: 1,
		Top:             5,
		WithThreadDump:  true,
	})
	if err != nil {
		t.Fatalf("expected degraded limited payload instead of error, got %v", err)
	}
	if !strings.Contains(payload, `"status":"limited"`) || !strings.Contains(payload, `"tid":7`) || !strings.Contains(payload, `"thread_dump_included":false`) {
		t.Fatalf("unexpected degraded thread_cpu payload: %s", payload)
	}
}

func TestMarshalK8sExecutionLimitedResultHandlesMissingShell(t *testing.T) {
	payload, limited, err := marshalK8sExecutionLimitedResult(DiagnosticResourceVMInfo, `exec: "sh": executable file not found in $PATH`, os.ErrNotExist)
	if err != nil || !limited {
		t.Fatalf("expected limited result for missing shell, limited=%v err=%v", limited, err)
	}
	if !strings.Contains(payload, k8sShellUnavailableReason) {
		t.Fatalf("expected SHELL_UNAVAILABLE reason code, got %s", payload)
	}
}

func TestLimitedK8sExecBufferCapsAtLimit(t *testing.T) {
	buf := &limitedK8sExecBuffer{limit: 8}
	if _, err := buf.Write([]byte("1234567890")); err != nil {
		t.Fatalf("unexpected write error: %v", err)
	}
	if !buf.truncated || !strings.HasPrefix(buf.String(), "12345678\n") {
		t.Fatalf("expected truncated buffer at 8 bytes, got %q", buf.String())
	}
}

func TestWriteLiveJVMResultArtifactIncludesNodeIDAndClampsLargeOutput(t *testing.T) {
	dir := t.TempDir()
	bigProps := strings.Repeat("java.version=17.0.13\n", 20000)
	artifact, _, err := writeLiveJVMResultArtifact(dir, `{"status":"created","pid":9,"system_properties":"`+strings.ReplaceAll(bigProps, "\n", `\n`)+`"}`, DiagnosticStepCodeCollectVMInfo, DiagnosticResourceVMInfo, DiagnosticTaskNodeTarget{
		NodeID: 15,
		HostID: 7,
		Role:   "worker",
	})
	if err != nil {
		t.Fatalf("writeLiveJVMResultArtifact: %v", err)
	}
	if filepath.Base(artifact.Path) != "vm-info-node-15-host-7-worker.json" {
		t.Fatalf("unexpected artifact file name: %s", artifact.Path)
	}
	content, err := os.ReadFile(artifact.Path)
	if err != nil {
		t.Fatalf("read artifact: %v", err)
	}
	if !strings.Contains(string(content), `"truncated": true`) {
		t.Fatalf("expected clamped artifact to mark truncated=true")
	}
}

type fakeClusterReaderWithRuntimeAccessor struct {
	clusterReader
	cluster.K8sRuntimeAccessor
}

func TestSetK8sClientManagerUpgradesAccessorWithPodExecutor(t *testing.T) {
	svc := NewServiceWithRepository(nil, fakeClusterReaderWithRuntimeAccessor{
		clusterReader:      &fakeMultiClusterReader{},
		K8sRuntimeAccessor: &fakeK8sRuntimeAccessor{},
	}, nil, nil)
	if _, ok := svc.k8sRuntimeAccessor().(k8sPodCommandExecutor); ok {
		t.Fatal("expected initial cluster runtime accessor not to implement pod exec")
	}
	svc.SetK8sClientManager(&k8s.ClientManager{})
	if _, ok := svc.k8sRuntimeAccessor().(k8sPodCommandExecutor); !ok {
		t.Fatal("expected SetK8sClientManager to upgrade accessor with k8sPodCommandExecutor")
	}
}
