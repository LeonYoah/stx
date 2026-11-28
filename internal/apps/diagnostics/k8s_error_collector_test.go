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
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/pkg/infra"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
)

type fakeK8sDiagnosticsClient struct {
	mu               sync.Mutex
	podsByCluster    map[string][]*k8s.PodInfo
	podsErr          error
	configMapData    map[string]string
	configMapErr     error
	podLogsFn        func(ctx context.Context, cfg *k8s.SessionConfig, podName string, tailLines int64, sinceTime *time.Time) (string, error)
	podLogCalls      []fakePodLogCall
	warningEvents    []k8sWarningEvent
	warningForbidden bool
	warningErr       error
}

type fakePodLogCall struct {
	Namespace string
	PodName   string
	TailLines int64
	SinceTime *time.Time
}

func (f *fakeK8sDiagnosticsClient) SessionPods(_ context.Context, _ *k8s.SessionConfig, clusterCode string) ([]*k8s.PodInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.podsErr != nil {
		return nil, f.podsErr
	}
	return f.podsByCluster[clusterCode], nil
}

func (f *fakeK8sDiagnosticsClient) ReadConfigMap(_ context.Context, _ *k8s.SessionConfig) (map[string]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.configMapErr != nil {
		return nil, f.configMapErr
	}
	copyData := make(map[string]string, len(f.configMapData))
	for k, v := range f.configMapData {
		copyData[k] = v
	}
	return copyData, nil
}

func (f *fakeK8sDiagnosticsClient) PodLogs(ctx context.Context, cfg *k8s.SessionConfig, podName string, tailLines int64, sinceTime *time.Time) (string, error) {
	f.mu.Lock()
	var sinceCopy *time.Time
	if sinceTime != nil {
		v := *sinceTime
		sinceCopy = &v
	}
	f.podLogCalls = append(f.podLogCalls, fakePodLogCall{
		Namespace: cfg.Namespace,
		PodName:   podName,
		TailLines: tailLines,
		SinceTime: sinceCopy,
	})
	fn := f.podLogsFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, cfg, podName, tailLines, sinceCopy)
	}
	return "", nil
}

func (f *fakeK8sDiagnosticsClient) ListNamespaceWarningEvents(_ context.Context, _ *k8s.SessionConfig) ([]k8sWarningEvent, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.warningForbidden {
		return nil, true, nil
	}
	if f.warningErr != nil {
		return nil, false, f.warningErr
	}
	out := make([]k8sWarningEvent, len(f.warningEvents))
	copy(out, f.warningEvents)
	return out, false, nil
}

func (f *fakeK8sDiagnosticsClient) calls() []fakePodLogCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]fakePodLogCall, len(f.podLogCalls))
	copy(out, f.podLogCalls)
	return out
}

type fakeMultiClusterReader struct {
	clusters []*cluster.Cluster
	status   map[uint]*cluster.ClusterStatusInfo
}

func (f *fakeMultiClusterReader) List(_ context.Context, _ *cluster.ClusterFilter) ([]*cluster.Cluster, int64, error) {
	return f.clusters, int64(len(f.clusters)), nil
}

func (f *fakeMultiClusterReader) Get(_ context.Context, id uint) (*cluster.Cluster, error) {
	for _, c := range f.clusters {
		if c != nil && c.ID == id {
			return c, nil
		}
	}
	return nil, fmt.Errorf("cluster %d not found", id)
}

func (f *fakeMultiClusterReader) GetStatus(_ context.Context, clusterID uint) (*cluster.ClusterStatusInfo, error) {
	if f.status != nil {
		if st := f.status[clusterID]; st != nil {
			return st, nil
		}
	}
	for _, c := range f.clusters {
		if c != nil && c.ID == clusterID {
			return &cluster.ClusterStatusInfo{ClusterID: c.ID, ClusterName: c.Name}, nil
		}
	}
	return &cluster.ClusterStatusInfo{ClusterID: clusterID}, nil
}

func newK8sSessionClusterFixture(id uint, hostID uint, name, code, namespace string) *cluster.Cluster {
	hid := hostID
	return &cluster.Cluster{
		ID:             id,
		Name:           name,
		ClusterCode:    code,
		DeploymentMode: cluster.DeploymentModeSeparated,
		Version:        "3.1.0",
		Status:         cluster.ClusterStatusRunning,
		InfraType:      string(infra.TypeK8sSession),
		K8sHostID:      &hid,
		Config: cluster.ClusterConfig{
			"kubernetes": map[string]interface{}{
				"host_id":              hostID,
				"namespace":            namespace,
				"management_source":    string(k8s.ManagementSourceSTXDeployed),
				"access_mode":          string(k8s.AccessModeExternal),
				"master_workload_kind": "StatefulSet",
				"master_workload_name": code + "-master",
				"master_replicas":      1,
				"worker_workload_kind": "StatefulSet",
				"worker_workload_name": code + "-worker",
				"worker_replicas":      1,
				"master_service_name":  code + "-master",
				"cluster_service_name": code + "-headless",
				"configmap_name":       code + "-config",
				"label_selector":       k8s.LabelClusterCodeKey + "=" + code,
			},
		},
	}
}

func newFullDiagnosticsTestDB(t *testing.T) (*Repository, *gorm.DB) {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())
	database, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, database.AutoMigrate(
		&SeatunnelErrorGroup{},
		&SeatunnelErrorEvent{},
		&SeatunnelLogCursor{},
		&ClusterInspectionReport{},
		&ClusterInspectionFinding{},
		&InspectionAutoPolicy{},
		&DiagnosticTask{},
		&DiagnosticTaskStep{},
		&DiagnosticNodeExecution{},
		&DiagnosticStepLog{},
	))
	return NewRepository(database), database
}

func TestIngestSeatunnelError_AllowsPodNameWithoutAgentOrInstallDir(t *testing.T) {
	service, database := newDiagnosticsTestService(t)
	ctx := t.Context()

	err := service.IngestSeatunnelError(ctx, &IngestSeatunnelErrorRequest{
		ClusterID: 14,
		HostID:    15,
		Role:      "worker",
		Message:   "missing agent and pod",
	})
	require.ErrorIs(t, err, ErrInvalidSeatunnelErrorRequest)

	err = service.IngestSeatunnelError(ctx, &IngestSeatunnelErrorRequest{
		ClusterID:  14,
		HostID:     15,
		PodName:    "e2esess-worker-0",
		Role:       "worker",
		OccurredAt: time.Now().UTC(),
		Message:    "AssertConnectorException: assertion failed",
		Evidence:   "org.apache.seatunnel.connectors.seatunnel.assertion.excecutor.AssertExecutorException: assertion failed\n\tat org.apache.seatunnel.Test.run(Test.java:42)",
	})
	require.NoError(t, err)

	var event SeatunnelErrorEvent
	require.NoError(t, database.First(&event).Error)
	assert.Equal(t, uint(14), event.ClusterID)
	assert.Equal(t, uint(15), event.HostID)
	assert.Equal(t, "k8s-pod:e2esess-worker-0", event.AgentID)
	assert.Equal(t, "k8s", event.InstallDir)
	assert.Equal(t, "k8s-pod/e2esess-worker-0", event.SourceFile)
	assert.Equal(t, "k8s_pod", event.SourceKind)

	groups, err := service.ListSeatunnelErrorGroups(ctx, &SeatunnelErrorGroupFilter{ClusterID: 14})
	require.NoError(t, err)
	require.Len(t, groups.Items, 1)
	assert.Equal(t, int64(1), groups.Items[0].OccurrenceCount)
	assert.Contains(t, groups.Items[0].ExceptionClass, "AssertExecutorException")
}

func TestParseK8sSeatunnelErrorLogs_FoldsMultilineStackTraceAndFatalWrapper(t *testing.T) {
	raw := "" +
		"[1083779072695205889] 2026-11-28 07:50:10,123 INFO  [o.a.s.e.s.TaskExecutionService] [main] - starting task\n" +
		"[1083779072695205889] 2026-11-28 07:50:12,456 ERROR [o.a.s.e.s.TaskExecutionService] [hz.worker-1] - Task failed\n" +
		"org.apache.seatunnel.engine.common.exception.SeaTunnelEngineException: job execution failed\n" +
		"\tat org.apache.seatunnel.engine.server.TaskExecutionService.run(TaskExecutionService.java:120)\n" +
		"Caused by: org.apache.seatunnel.connectors.seatunnel.assertion.exception.AssertConnectorException: ErrorCode:[ASSERT-01], ErrorDescription:[Row count mismatch]\n" +
		"\tat org.apache.seatunnel.connectors.seatunnel.assertion.sink.AssertSinkWriter.write(AssertSinkWriter.java:88)\n" +
		"[] 2026-11-28 07:50:15,000 ERROR [o.a.s.c.s.SeaTunnel           ] [main] - Fatal Error,\n" +
		"[] 2026-11-28 07:50:15,001 ERROR [o.a.s.c.s.SeaTunnel           ] [main] - Please submit bug report in https://github.com/apache/seatunnel/issues\n" +
		"[] 2026-11-28 07:50:15,002 ERROR [o.a.s.c.s.SeaTunnel           ] [main] - Reason:SeaTunnel job executed failed\n" +
		"[] 2026-11-28 07:50:15,003 ERROR [o.a.s.c.s.SeaTunnel           ] [main] - Exception StackTrace:java.lang.IllegalStateException: broker unreachable\n" +
		"\tat org.apache.seatunnel.Client.connect(Client.java:55)\n" +
		"2026-11-28 07:50:18,000 INFO  [o.a.s.e.s.TaskExecutionService] [main] - done\n" +
		"Exception in thread \"hz.worker-2\" java.lang.OutOfMemoryError: Java heap space\n" +
		"\tat java.base/java.util.Arrays.copyOf(Arrays.java:3512)\n"

	fallback := time.Date(2026, 11, 28, 7, 50, 20, 0, time.UTC)
	entries := parseK8sSeatunnelErrorLogs(raw, time.UTC, fallback)
	require.Len(t, entries, 3)

	assert.Equal(t, "1083779072695205889", entries[0].JobID)
	assert.Contains(t, entries[0].Summary, "AssertConnectorException")
	assert.Contains(t, entries[0].Evidence, "AssertSinkWriter.java:88")
	assert.Equal(t, time.Date(2026, 11, 28, 7, 50, 12, 456000000, time.UTC), entries[0].OccurredAt)

	assert.Contains(t, entries[1].Summary, "IllegalStateException: broker unreachable")
	assert.Contains(t, entries[1].Evidence, "Client.connect")

	assert.Contains(t, entries[2].Summary, "OutOfMemoryError: Java heap space")
	assert.Contains(t, entries[2].Evidence, "Arrays.copyOf")
}

func TestK8sErrorLogCollector_IncrementalCursorsAndDeduplication(t *testing.T) {
	repo, _ := newFullDiagnosticsTestDB(t)
	ctx := t.Context()

	k8sCluster := newK8sSessionClusterFixture(14, 15, "e2e-sess", "e2esess", "seatunnel-e2e-session")
	bareMetal := &cluster.Cluster{ID: 11, Name: "bm-cluster", InfraType: string(infra.TypeBareMetal), Status: cluster.ClusterStatusRunning}
	appTemplate := &cluster.Cluster{ID: 13, Name: "st-app", InfraType: string(infra.TypeK8sAppTemplate), Status: cluster.ClusterStatusRunning}
	clusters := &fakeMultiClusterReader{clusters: []*cluster.Cluster{k8sCluster, bareMetal, appTemplate}}

	svc := NewServiceWithRepository(repo, clusters, nil, nil)
	svc.policyChecker = nil

	baseTime := time.Date(2026, 11, 28, 8, 0, 0, 0, time.UTC)
	currentTime := baseTime
	pollRound := 1

	k8sClient := &fakeK8sDiagnosticsClient{
		podsByCluster: map[string][]*k8s.PodInfo{
			"e2esess": {
				{Name: "e2esess-master-0", Role: "master", Ready: true, Phase: "Running", PodIP: "10.42.0.10"},
				{Name: "e2esess-worker-0", Role: "worker", Ready: true, Phase: "Running", PodIP: "10.42.0.11"},
				{Name: "e2esess-worker-pending", Role: "worker", Ready: false, Phase: "Pending", Restarts: 0},
			},
		},
		podLogsFn: func(_ context.Context, _ *k8s.SessionConfig, podName string, _ int64, _ *time.Time) (string, error) {
			if podName == "e2esess-master-0" {
				return "[1000001] 2026-11-28 07:59:50,100 ERROR [o.a.s.Coordinator] [main] - failed\n" +
					"Caused by: org.apache.seatunnel.connectors.seatunnel.assertion.exception.AssertConnectorException: row count mismatch 10 vs 20\n" +
					"\tat org.apache.seatunnel.Assert.check(Assert.java:10)\n", nil
			}
			if podName == "e2esess-worker-0" {
				base := "[1000002] 2026-11-28 07:59:55,200 ERROR [o.a.s.Worker] [worker-1] - failed\n" +
					"Caused by: org.apache.seatunnel.connectors.seatunnel.assertion.exception.AssertConnectorException: row count mismatch 30 vs 40\n" +
					"\tat org.apache.seatunnel.Assert.check(Assert.java:10)\n"
				if pollRound >= 2 {
					base += "[1000003] 2026-11-28 08:00:10,500 ERROR [o.a.s.Worker] [worker-1] - failed again\n" +
						"Caused by: org.apache.seatunnel.connectors.seatunnel.assertion.exception.AssertConnectorException: row count mismatch 50 vs 60\n" +
						"\tat org.apache.seatunnel.Assert.check(Assert.java:10)\n"
				}
				return base, nil
			}
			return "", nil
		},
	}
	svc.setK8sDiagnosticsClient(k8sClient)

	collector := newK8sErrorLogCollectorWithClient(svc, clusters, k8sClient)
	collector.nowFn = func() time.Time { return currentTime }

	require.NoError(t, collector.CollectOnce(ctx))
	callsAfterRound1 := k8sClient.calls()
	require.Len(t, callsAfterRound1, 2)
	for _, call := range callsAfterRound1 {
		require.NotNil(t, call.SinceTime)
		assert.Equal(t, baseTime.Add(-defaultK8sErrorInitialLookback), *call.SinceTime)
	}

	groups, err := svc.ListSeatunnelErrorGroups(ctx, &SeatunnelErrorGroupFilter{ClusterID: 14})
	require.NoError(t, err)
	require.Len(t, groups.Items, 1)
	assert.Equal(t, int64(2), groups.Items[0].OccurrenceCount)
	assert.Contains(t, groups.Items[0].ExceptionClass, "AssertConnectorException")

	pollRound = 2
	currentTime = baseTime.Add(15 * time.Second)
	require.NoError(t, collector.CollectOnce(ctx))

	callsAfterRound2 := k8sClient.calls()
	require.Len(t, callsAfterRound2, 4)
	assert.Equal(t, baseTime.Add(-k8sErrorPollOverlapWindow), *callsAfterRound2[2].SinceTime)

	groups, err = svc.ListSeatunnelErrorGroups(ctx, &SeatunnelErrorGroupFilter{ClusterID: 14})
	require.NoError(t, err)
	require.Len(t, groups.Items, 1)
	assert.Equal(t, int64(3), groups.Items[0].OccurrenceCount)

	restartedCollector := newK8sErrorLogCollectorWithClient(svc, clusters, k8sClient)
	restartedCollector.nowFn = func() time.Time { return baseTime.Add(30 * time.Second) }
	require.NoError(t, restartedCollector.CollectOnce(ctx))

	groups, err = svc.ListSeatunnelErrorGroups(ctx, &SeatunnelErrorGroupFilter{ClusterID: 14})
	require.NoError(t, err)
	require.Len(t, groups.Items, 1)
	assert.Equal(t, int64(3), groups.Items[0].OccurrenceCount)
}

func TestK8sErrorLogCollector_TriggersInspectionAndAutoPolicy(t *testing.T) {
	repo, _ := newFullDiagnosticsTestDB(t)
	ctx := t.Context()

	k8sCluster := newK8sSessionClusterFixture(14, 15, "e2e-sess", "e2esess", "seatunnel-e2e-session")
	clusters := &fakeMultiClusterReader{
		clusters: []*cluster.Cluster{k8sCluster},
		status: map[uint]*cluster.ClusterStatusInfo{
			14: {ClusterID: 14, ClusterName: "e2e-sess"},
		},
	}

	svc := NewServiceWithRepository(repo, clusters, nil, nil)
	now := time.Now().UTC()
	oomTimestamp := now.Add(-1 * time.Minute).Format("2006-01-02 15:04:05,000")

	k8sClient := &fakeK8sDiagnosticsClient{
		podsByCluster: map[string][]*k8s.PodInfo{
			"e2esess": {
				{Name: "e2esess-worker-0", Role: "worker", Ready: true, Phase: "Running", PodIP: "10.42.0.11"},
			},
		},
		podLogsFn: func(_ context.Context, _ *k8s.SessionConfig, _ string, _ int64, _ *time.Time) (string, error) {
			return fmt.Sprintf(
				"[2000001] %s ERROR [o.a.s.Worker] [worker-1] - JVM heap exhausted\njava.lang.OutOfMemoryError: Java heap space\n\tat org.apache.seatunnel.Buffer.alloc(Buffer.java:33)\n",
				oomTimestamp,
			), nil
		},
	}
	svc.setK8sDiagnosticsClient(k8sClient)

	policy := &InspectionAutoPolicy{
		ClusterID:       14,
		Name:            "k8s-oom-policy",
		Enabled:         true,
		CooldownMinutes: 30,
		Conditions: InspectionConditionItems{
			{TemplateCode: ConditionCodeJavaOOM, Enabled: true},
		},
	}
	require.NoError(t, repo.CreateAutoPolicy(ctx, policy))

	collector := newK8sErrorLogCollectorWithClient(svc, clusters, k8sClient)
	collector.nowFn = func() time.Time { return now }
	require.NoError(t, collector.CollectOnce(ctx))

	evalResult, err := svc.EvaluateInspectionFindings(ctx, 14, 30*time.Minute, 1)
	require.NoError(t, err)
	foundErrorBurst := false
	for _, f := range evalResult.Findings {
		if f.CheckCode == inspectionCheckRecentErrorBurst {
			foundErrorBurst = true
			break
		}
	}
	assert.True(t, foundErrorBurst, "expected recent_error_burst finding from K8s pod OOM log")

	require.Eventually(t, func() bool {
		reports, _, listErr := repo.ListInspectionReports(ctx, &ClusterInspectionReportFilter{
			ClusterID:     14,
			TriggerSource: InspectionTriggerSourceAuto,
			AutoPolicyID:  policy.ID,
			Page:          1,
			PageSize:      10,
		})
		return listErr == nil && len(reports) == 1 && reports[0].Status == InspectionReportStatusCompleted
	}, 3*time.Second, 50*time.Millisecond)
}

func TestK8sErrorLogCollector_StartStopGraceful(t *testing.T) {
	repo, _ := newFullDiagnosticsTestDB(t)
	k8sCluster := newK8sSessionClusterFixture(14, 15, "e2e-sess", "e2esess", "seatunnel-e2e-session")
	clusters := &fakeMultiClusterReader{clusters: []*cluster.Cluster{k8sCluster}}
	svc := NewServiceWithRepository(repo, clusters, nil, nil)
	svc.policyChecker = nil

	k8sClient := &fakeK8sDiagnosticsClient{
		podsByCluster: map[string][]*k8s.PodInfo{
			"e2esess": {
				{Name: "e2esess-master-0", Role: "master", Ready: true, Phase: "Running"},
			},
		},
	}
	svc.setK8sDiagnosticsClient(k8sClient)

	collector := newK8sErrorLogCollectorWithClient(svc, clusters, k8sClient)
	collector.interval = 20 * time.Millisecond

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	collector.Start(ctx)
	collector.Start(ctx)

	require.Eventually(t, func() bool {
		return len(k8sClient.calls()) >= 2
	}, 2*time.Second, 15*time.Millisecond)

	collector.Stop()
	collector.Stop()
}
