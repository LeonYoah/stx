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
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/pkg/infra"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
)

type fakeK8sRuntimeAccessor struct {
	mu               sync.Mutex
	podsByCluster    map[string][]*k8s.PodInfo
	podsByClusterID  map[uint][]*k8s.PodInfo
	podsByAppID      map[string][]*k8s.PodInfo
	podsErr          error
	configSource     string
	configSourceByID map[uint]string
	configMapData    map[string]string
	configDataByID   map[uint]map[string]string
	configMapErr     error
	podLogsFn        func(ctx context.Context, c *cluster.Cluster, podName string, tailLines int64, sinceTime *time.Time) (string, error)
	podLogCalls      []fakePodLogCall
	warningEvents    []k8s.WarningEvent
	warningsByID     map[uint][]k8s.WarningEvent
	warningForbidden bool
	warningErr       error
}

var _ cluster.K8sRuntimeAccessor = (*fakeK8sRuntimeAccessor)(nil)

type fakePodLogCall struct {
	ClusterID uint
	Namespace string
	PodName   string
	TailLines int64
	SinceTime *time.Time
}

func (f *fakeK8sRuntimeAccessor) ResolveK8sHostAndNamespace(c *cluster.Cluster) (uint, string, bool) {
	return cluster.ResolveK8sHostAndNamespace(c)
}

func (f *fakeK8sRuntimeAccessor) ListK8sRuntimePods(_ context.Context, c *cluster.Cluster) ([]*k8s.PodInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.podsErr != nil {
		return nil, f.podsErr
	}
	if c == nil || !c.Capabilities().HasRuntimePods {
		return []*k8s.PodInfo{}, nil
	}
	if f.podsByClusterID != nil {
		if pods, ok := f.podsByClusterID[c.ID]; ok {
			return pods, nil
		}
	}
	if c.IsK8sAppInstance() && f.podsByAppID != nil {
		if meta := c.K8sApplicationInstanceInfo(); meta != nil {
			if pods, ok := f.podsByAppID[meta.ApplicationID]; ok {
				return pods, nil
			}
		}
	}
	return f.podsByCluster[c.EffectiveClusterCode()], nil
}

func (f *fakeK8sRuntimeAccessor) ReadK8sEffectiveConfigFiles(_ context.Context, c *cluster.Cluster) (string, map[string]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.configMapErr != nil {
		return "", nil, f.configMapErr
	}
	source := f.configSource
	if c != nil && f.configSourceByID != nil {
		if override, ok := f.configSourceByID[c.ID]; ok {
			source = override
		}
	}
	if source == "" && c != nil {
		switch {
		case c.IsK8sAppTemplate():
			if appCfg := c.K8sApplicationConfig(); appCfg != nil {
				switch appCfg.ConfigSource.Mode {
				case k8s.ConfigSourceSTXManaged:
					source = cluster.K8sConfigSourceSTXManaged
				case k8s.ConfigSourceExternalRef:
					source = cluster.K8sConfigSourceExternalRef
				default:
					source = cluster.K8sConfigSourceImageDefault
				}
			}
		case c.IsK8sAppInstance():
			source = cluster.K8sConfigSourceImageDefault
		default:
			source = cluster.K8sConfigSourceConfigMap
		}
	}
	rawData := f.configMapData
	if c != nil && f.configDataByID != nil {
		if override, ok := f.configDataByID[c.ID]; ok {
			rawData = override
		}
	}
	copyData := make(map[string]string, len(rawData))
	for k, v := range rawData {
		copyData[k] = v
	}
	return source, copyData, nil
}

func (f *fakeK8sRuntimeAccessor) ReadK8sPodLogs(ctx context.Context, c *cluster.Cluster, podName string, tailLines int64, sinceTime *time.Time) (string, error) {
	f.mu.Lock()
	var sinceCopy *time.Time
	if sinceTime != nil {
		v := *sinceTime
		sinceCopy = &v
	}
	_, namespace, _ := cluster.ResolveK8sHostAndNamespace(c)
	var cid uint
	if c != nil {
		cid = c.ID
	}
	f.podLogCalls = append(f.podLogCalls, fakePodLogCall{
		ClusterID: cid,
		Namespace: namespace,
		PodName:   podName,
		TailLines: tailLines,
		SinceTime: sinceCopy,
	})
	fn := f.podLogsFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, c, podName, tailLines, sinceCopy)
	}
	return "", nil
}

func (f *fakeK8sRuntimeAccessor) ListK8sWarningEvents(_ context.Context, c *cluster.Cluster, _ []*k8s.PodInfo) ([]k8s.WarningEvent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.warningForbidden {
		return nil, apierrors.NewForbidden(schema.GroupResource{Resource: "events"}, "", nil)
	}
	if f.warningErr != nil {
		return nil, f.warningErr
	}
	if c != nil && f.warningsByID != nil {
		if items, ok := f.warningsByID[c.ID]; ok {
			out := make([]k8s.WarningEvent, len(items))
			copy(out, items)
			return out, nil
		}
	}
	out := make([]k8s.WarningEvent, len(f.warningEvents))
	copy(out, f.warningEvents)
	return out, nil
}

func (f *fakeK8sRuntimeAccessor) calls() []fakePodLogCall {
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

func (f *fakeMultiClusterReader) List(_ context.Context, filter *cluster.ClusterFilter) ([]*cluster.Cluster, int64, error) {
	scope := ""
	if filter != nil {
		scope = filter.Scope
	}
	out := make([]*cluster.Cluster, 0, len(f.clusters))
	for _, item := range f.clusters {
		if item == nil {
			continue
		}
		switch scope {
		case "", "managed":
			if item.AutoRegistered {
				continue
			}
		case "app_instances":
			if !item.AutoRegistered {
				continue
			}
		case "all":
		}
		out = append(out, item)
	}
	return out, int64(len(out)), nil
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

func newK8sAppTemplateClusterFixture(id uint, hostID uint, name, code, namespace string, mode k8s.ConfigSourceMode, cmName string) *cluster.Cluster {
	hid := hostID
	return &cluster.Cluster{
		ID:             id,
		Name:           name,
		ClusterCode:    code,
		DeploymentMode: cluster.DeploymentModeSeparated,
		Version:        "3.1.0",
		Status:         cluster.ClusterStatusRunning,
		InfraType:      string(infra.TypeK8sAppTemplate),
		K8sHostID:      &hid,
		Config: cluster.ClusterConfig{
			"kubernetes_application": map[string]interface{}{
				"host_id":         hostID,
				"namespace":       namespace,
				"access_mode":     string(k8s.AccessModeExternal),
				"image":           "apache/seatunnel:3.1.0",
				"service_account": "seatunnel-runner",
				"config_source": map[string]interface{}{
					"mode":           string(mode),
					"configmap_name": cmName,
				},
			},
		},
	}
}

func newK8sAppInstanceClusterFixture(
	id uint,
	parentID uint,
	hostID uint,
	jobID uint,
	namespace string,
	appID string,
	status cluster.ClusterStatus,
	updatedAt time.Time,
	finishedAt string,
) *cluster.Cluster {
	hid := hostID
	var parentPtr *uint
	if parentID > 0 {
		p := parentID
		parentPtr = &p
	}
	var jobPtr *uint
	if jobID > 0 {
		j := jobID
		jobPtr = &j
	}
	return &cluster.Cluster{
		ID:                  id,
		Name:                appID,
		ClusterCode:         appID,
		DeploymentMode:      cluster.DeploymentModeSeparated,
		Version:             "3.1.0",
		Status:              status,
		InfraType:           string(infra.TypeK8sAppInstance),
		AutoRegistered:      true,
		K8sHostID:           &hid,
		ParentClusterID:     parentPtr,
		SourceJobInstanceID: jobPtr,
		UpdatedAt:           updatedAt,
		Config: cluster.ClusterConfig{
			"kubernetes_application_instance": map[string]interface{}{
				"application_id":       appID,
				"namespace":            namespace,
				"host_id":              hostID,
				"access_mode":          string(k8s.AccessModeExternal),
				"master_http_port":     8080,
				"master_pod_name":      appID + "-master-0",
				"master_pod_ip":        "10.42.1.10",
				"job_mode":             "batch",
				"template_id":          parentID,
				"sync_job_instance_id": jobID,
				"finished_at":          finishedAt,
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

	accessor := &fakeK8sRuntimeAccessor{
		podsByCluster: map[string][]*k8s.PodInfo{
			"e2esess": {
				{Name: "e2esess-master-0", Role: "master", Ready: true, Phase: "Running", PodIP: "10.42.0.10"},
				{Name: "e2esess-worker-0", Role: "worker", Ready: true, Phase: "Running", PodIP: "10.42.0.11"},
				{Name: "e2esess-worker-pending", Role: "worker", Ready: false, Phase: "Pending", Restarts: 0},
			},
		},
		podLogsFn: func(_ context.Context, _ *cluster.Cluster, podName string, _ int64, _ *time.Time) (string, error) {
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
	svc.SetK8sRuntimeAccessor(accessor)

	collector := newK8sErrorLogCollectorWithAccessor(svc, clusters, accessor)
	collector.nowFn = func() time.Time { return currentTime }

	require.NoError(t, collector.CollectOnce(ctx))
	callsAfterRound1 := accessor.calls()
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

	callsAfterRound2 := accessor.calls()
	require.Len(t, callsAfterRound2, 4)
	assert.Equal(t, baseTime.Add(-k8sErrorPollOverlapWindow), *callsAfterRound2[2].SinceTime)

	groups, err = svc.ListSeatunnelErrorGroups(ctx, &SeatunnelErrorGroupFilter{ClusterID: 14})
	require.NoError(t, err)
	require.Len(t, groups.Items, 1)
	assert.Equal(t, int64(3), groups.Items[0].OccurrenceCount)

	restartedCollector := newK8sErrorLogCollectorWithAccessor(svc, clusters, accessor)
	restartedCollector.nowFn = func() time.Time { return baseTime.Add(30 * time.Second) }
	require.NoError(t, restartedCollector.CollectOnce(ctx))

	groups, err = svc.ListSeatunnelErrorGroups(ctx, &SeatunnelErrorGroupFilter{ClusterID: 14})
	require.NoError(t, err)
	require.Len(t, groups.Items, 1)
	assert.Equal(t, int64(3), groups.Items[0].OccurrenceCount)
}

func TestK8sErrorLogCollector_PollsAppInstancesAndAttributesToParentTemplate(t *testing.T) {
	repo, database := newFullDiagnosticsTestDB(t)
	ctx := t.Context()
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)

	appTemplate := newK8sAppTemplateClusterFixture(18, 15, "cli-e2e-app-h14", "clie2e", "seatunnel-app", k8s.ConfigSourceSTXManaged, "clie2e-config")
	recentFailedApp := newK8sAppInstanceClusterFixture(
		23, 18, 15, 25, "seatunnel-app", "st-app-23",
		cluster.ClusterStatusError,
		now.Add(-5*time.Minute),
		now.Add(-5*time.Minute).Format(time.RFC3339),
	)
	staleFailedApp := newK8sAppInstanceClusterFixture(
		29, 18, 15, 29, "seatunnel-app", "st-app-stale",
		cluster.ClusterStatusError,
		now.Add(-2*time.Hour),
		now.Add(-2*time.Hour).Format(time.RFC3339),
	)
	orphanApp := newK8sAppInstanceClusterFixture(
		31, 0, 15, 31, "seatunnel-app", "st-app-orphan",
		cluster.ClusterStatusRunning,
		now.Add(-1*time.Minute),
		"",
	)

	clusters := &fakeMultiClusterReader{
		clusters: []*cluster.Cluster{appTemplate, recentFailedApp, staleFailedApp, orphanApp},
	}
	svc := NewServiceWithRepository(repo, clusters, nil, nil)
	svc.policyChecker = nil

	accessor := &fakeK8sRuntimeAccessor{
		podsByClusterID: map[uint][]*k8s.PodInfo{
			23: {
				{Name: "st-app-23-master-0", Role: "master", Ready: false, Phase: "Failed", PodIP: "10.42.1.23"},
			},
			29: {
				{Name: "st-app-stale-master-0", Role: "master", Ready: false, Phase: "Failed", PodIP: "10.42.1.29"},
			},
			31: {
				{Name: "st-app-orphan-worker-0", Role: "worker", Ready: true, Phase: "Running", PodIP: "10.42.1.31"},
			},
		},
		podLogsFn: func(_ context.Context, _ *cluster.Cluster, podName string, _ int64, _ *time.Time) (string, error) {
			switch podName {
			case "st-app-23-master-0":
				return "2026-11-28 08:55:10,000 ERROR [o.a.s.c.s.SeaTunnel] [main] - OptionValidationException: missing required sink option\n" +
					"org.apache.seatunnel.api.configuration.util.OptionValidationException: missing required sink option\n" +
					"\tat org.apache.seatunnel.api.configuration.util.ConfigValidator.validate(ConfigValidator.java:44)\n", nil
			case "st-app-orphan-worker-0":
				return "2026-11-28 08:59:10,000 ERROR [o.a.s.Worker] [worker-0] - java.lang.IllegalStateException: orphan boom\n" +
					"\tat org.apache.seatunnel.Worker.run(Worker.java:21)\n", nil
			default:
				return "2026-11-28 07:00:00,000 ERROR [o.a.s.Stale] [main] - java.lang.RuntimeException: stale\n", nil
			}
		},
	}
	svc.SetK8sRuntimeAccessor(accessor)

	collector := newK8sErrorLogCollectorWithAccessor(svc, clusters, accessor)
	collector.nowFn = func() time.Time { return now }
	require.NoError(t, collector.CollectOnce(ctx))

	tplGroups, err := svc.ListSeatunnelErrorGroups(ctx, &SeatunnelErrorGroupFilter{ClusterID: 18})
	require.NoError(t, err)
	require.Len(t, tplGroups.Items, 1)
	assert.Contains(t, tplGroups.Items[0].ExceptionClass, "OptionValidationException")

	var events []SeatunnelErrorEvent
	require.NoError(t, database.Where("cluster_id = ?", 18).Find(&events).Error)
	require.Len(t, events, 1)
	assert.Equal(t, uint(18), events[0].ClusterID)
	assert.Equal(t, "k8s-pod:st-app-23-master-0", events[0].AgentID)
	assert.Contains(t, events[0].SourceFile, "app=st-app-23")
	assert.Contains(t, events[0].SourceFile, "cluster=23")
	assert.Contains(t, events[0].SourceFile, "job=25")
	assert.Equal(t, "25", events[0].JobID)

	orphanGroups, err := svc.ListSeatunnelErrorGroups(ctx, &SeatunnelErrorGroupFilter{ClusterID: 31})
	require.NoError(t, err)
	require.Len(t, orphanGroups.Items, 1)

	for _, call := range accessor.calls() {
		assert.NotEqual(t, "st-app-stale-master-0", call.PodName, "stale terminal app instance older than 30m should not be polled")
	}
}

func TestK8sErrorLogCollector_CaptureAppJobFailureAndDedupWithPolling(t *testing.T) {
	repo, database := newFullDiagnosticsTestDB(t)
	ctx := t.Context()
	now := time.Date(2026, 11, 28, 9, 30, 0, 0, time.UTC)

	appTemplate := newK8sAppTemplateClusterFixture(16, 15, "cli-e2e-app", "clie2eapp", "seatunnel-app", k8s.ConfigSourceImageDefault, "")
	failedApp := newK8sAppInstanceClusterFixture(
		17, 16, 15, 20, "seatunnel-app", "st-app-17",
		cluster.ClusterStatusError,
		now.Add(-10*time.Second),
		now.Add(-10*time.Second).Format(time.RFC3339),
	)
	clusters := &fakeMultiClusterReader{
		clusters: []*cluster.Cluster{appTemplate, failedApp},
	}
	svc := NewServiceWithRepository(repo, clusters, nil, nil)
	svc.policyChecker = nil

	podLog := "[900001] 2026-11-28 09:29:45,100 ERROR [o.a.s.e.s.Master] [main] - pods is forbidden\n" +
		"io.fabric8.kubernetes.client.KubernetesClientException: pods is forbidden: User cannot create pods\n" +
		"\tat io.fabric8.kubernetes.client.dsl.internal.OperationSupport.requestFailure(OperationSupport.java:660)\n"

	accessor := &fakeK8sRuntimeAccessor{
		podsByClusterID: map[uint][]*k8s.PodInfo{
			17: {
				{Name: "st-app-17-master-0", Role: "master", Ready: false, Phase: "Failed", PodIP: "10.42.1.17"},
			},
		},
		podsByAppID: map[string][]*k8s.PodInfo{
			"st-app-deleted": {
				{Name: "st-app-deleted-master-0", Role: "master", Ready: false, Phase: "Failed"},
			},
		},
		podLogsFn: func(_ context.Context, _ *cluster.Cluster, podName string, _ int64, _ *time.Time) (string, error) {
			if podName == "st-app-deleted-master-0" {
				return "2026-11-28 09:29:50,000 ERROR [o.a.s.Master] [main] - java.lang.IllegalStateException: deleted cluster pod error\n", nil
			}
			return podLog, nil
		},
	}
	svc.SetK8sRuntimeAccessor(accessor)

	collector := newK8sErrorLogCollectorWithAccessor(svc, clusters, accessor)
	collector.nowFn = func() time.Time { return now }

	collector.CaptureAppJobFailure(ctx, 16, 17, 20, "st-app-17")

	groups, err := svc.ListSeatunnelErrorGroups(ctx, &SeatunnelErrorGroupFilter{ClusterID: 16})
	require.NoError(t, err)
	require.Len(t, groups.Items, 1)
	assert.Equal(t, int64(1), groups.Items[0].OccurrenceCount)
	assert.Contains(t, groups.Items[0].ExceptionClass, "KubernetesClientException")

	var ev SeatunnelErrorEvent
	require.NoError(t, database.First(&ev).Error)
	assert.Equal(t, uint(16), ev.ClusterID)
	assert.Equal(t, "k8s-pod:st-app-17-master-0", ev.AgentID)
	assert.Contains(t, ev.SourceFile, "app=st-app-17")
	assert.Contains(t, ev.SourceFile, "cluster=17")
	assert.Contains(t, ev.SourceFile, "job=20")
	assert.Equal(t, "900001", ev.JobID)

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		collector.CaptureAppJobFailure(ctx, 16, 17, 20, "st-app-17")
	}()
	go func() {
		defer wg.Done()
		_ = collector.CollectOnce(ctx)
	}()
	wg.Wait()

	groups, err = svc.ListSeatunnelErrorGroups(ctx, &SeatunnelErrorGroupFilter{ClusterID: 16})
	require.NoError(t, err)
	require.Len(t, groups.Items, 1)
	assert.Equal(t, int64(1), groups.Items[0].OccurrenceCount, "repeated capture and polling must deduplicate")

	collector.CaptureAppJobFailure(ctx, 16, 999, 88, "st-app-deleted")
	groups, err = svc.ListSeatunnelErrorGroups(ctx, &SeatunnelErrorGroupFilter{ClusterID: 16})
	require.NoError(t, err)
	assert.Len(t, groups.Items, 2, "fallback synthesis from template cluster should capture logs even if ephemeral row is gone")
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

	accessor := &fakeK8sRuntimeAccessor{
		podsByCluster: map[string][]*k8s.PodInfo{
			"e2esess": {
				{Name: "e2esess-worker-0", Role: "worker", Ready: true, Phase: "Running", PodIP: "10.42.0.11"},
			},
		},
		podLogsFn: func(_ context.Context, _ *cluster.Cluster, _ string, _ int64, _ *time.Time) (string, error) {
			return fmt.Sprintf(
				"[2000001] %s ERROR [o.a.s.Worker] [worker-1] - JVM heap exhausted\njava.lang.OutOfMemoryError: Java heap space\n\tat org.apache.seatunnel.Buffer.alloc(Buffer.java:33)\n",
				oomTimestamp,
			), nil
		},
	}
	svc.SetK8sRuntimeAccessor(accessor)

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

	collector := newK8sErrorLogCollectorWithAccessor(svc, clusters, accessor)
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

	accessor := &fakeK8sRuntimeAccessor{
		podsByCluster: map[string][]*k8s.PodInfo{
			"e2esess": {
				{Name: "e2esess-master-0", Role: "master", Ready: true, Phase: "Running"},
			},
		},
	}
	svc.SetK8sRuntimeAccessor(accessor)

	collector := newK8sErrorLogCollectorWithAccessor(svc, clusters, accessor)
	collector.interval = 20 * time.Millisecond

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	collector.Start(ctx)
	collector.Start(ctx)

	require.Eventually(t, func() bool {
		return len(accessor.calls()) >= 2
	}, 2*time.Second, 15*time.Millisecond)

	collector.Stop()
	collector.Stop()
}

type optionCapturingK8sAccessor struct {
	cluster.K8sRuntimeAccessor
	options []k8s.PodLogOptions
}

func (f *optionCapturingK8sAccessor) ReadK8sPodLogsWithOptions(_ context.Context, _ *cluster.Cluster, _ string, _ int64, _ *time.Time, options k8s.PodLogOptions) (string, error) {
	f.options = append(f.options, options)
	if options.Previous {
		return "previous-line", nil
	}
	return "current-line", nil
}

func TestReadK8sPodLogsWithOptionsUsesMainContainerAndPrevious(t *testing.T) {
	accessor := &optionCapturingK8sAccessor{}
	pod := &k8s.PodInfo{Name: "demo-master-0", MainContainerName: "demo-master", Restarts: 1}
	raw, err := readK8sPodLogsWithOptions(accessor, context.Background(), &cluster.Cluster{}, pod, "demo-master-0", 100, nil)
	require.NoError(t, err)
	assert.Equal(t, "previous-line\ncurrent-line", raw)
	require.Len(t, accessor.options, 2)
	assert.Equal(t, "demo-master", accessor.options[0].Container)
	assert.False(t, accessor.options[0].Previous)
	assert.Equal(t, "demo-master", accessor.options[1].Container)
	assert.True(t, accessor.options[1].Previous)
}

func TestK8sPodHasInitContainerIssueDetectsPendingWaitingInit(t *testing.T) {
	pod := &k8s.PodInfo{
		Phase: "Pending",
		InitContainerStatuses: []k8s.PodContainerStatusInfo{
			{Name: "init-plugins", WaitingReason: "CrashLoopBackOff"},
		},
	}
	assert.True(t, k8sPodHasInitContainerIssue(pod))
	assert.False(t, k8sPodHasInitContainerIssue(&k8s.PodInfo{Phase: "Pending"}))
}
