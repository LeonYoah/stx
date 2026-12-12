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
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
)

func TestEvaluateInspectionFindings_K8sHealthySessionHasNoFindings(t *testing.T) {
	repo, _ := newFullDiagnosticsTestDB(t)
	k8sCluster := newK8sSessionClusterFixture(14, 15, "e2e-sess", "e2esess", "seatunnel-e2e-session")
	clusters := &fakeMultiClusterReader{
		clusters: []*cluster.Cluster{k8sCluster},
		status: map[uint]*cluster.ClusterStatusInfo{
			14: {ClusterID: 14, ClusterName: "e2e-sess"},
		},
	}
	svc := NewServiceWithRepository(repo, clusters, nil, nil)
	svc.SetK8sRuntimeAccessor(&fakeK8sRuntimeAccessor{
		podsByCluster: map[string][]*k8s.PodInfo{
			"e2esess": {
				{Name: "e2esess-master-0", Role: "master", Ready: true, Phase: "Running", PodIP: "10.42.0.10", Restarts: 0},
				{Name: "e2esess-worker-0", Role: "worker", Ready: true, Phase: "Running", PodIP: "10.42.0.11", Restarts: 1},
			},
		},
	})

	result, err := svc.EvaluateInspectionFindings(t.Context(), 14, 30*time.Minute, 1)
	require.NoError(t, err)
	assert.Equal(t, 0, result.FindingTotal)
	assert.Equal(t, 0, result.CriticalCount)
	assert.Equal(t, 0, result.WarningCount)
}

func TestEvaluateInspectionFindings_K8sDetectsPodHealthIssuesWhenStatusNodesEmpty(t *testing.T) {
	repo, _ := newFullDiagnosticsTestDB(t)
	k8sCluster := newK8sSessionClusterFixture(14, 15, "e2e-sess", "e2esess", "seatunnel-e2e-session")
	clusters := &fakeMultiClusterReader{
		clusters: []*cluster.Cluster{k8sCluster},
		status: map[uint]*cluster.ClusterStatusInfo{
			14: {ClusterID: 14, ClusterName: "e2e-sess", Nodes: []*cluster.NodeStatusInfo{}},
		},
	}
	svc := NewServiceWithRepository(repo, clusters, nil, nil)
	svc.SetK8sRuntimeAccessor(&fakeK8sRuntimeAccessor{
		podsByCluster: map[string][]*k8s.PodInfo{
			"e2esess": {
				{Name: "e2esess-master-0", Role: "master", Ready: false, Phase: "Running", PodIP: "10.42.0.10", Restarts: 0},
				{Name: "e2esess-worker-0", Role: "worker", Ready: false, Phase: "Running", PodIP: "10.42.0.11", Restarts: 5, WaitingReason: "CrashLoopBackOff", LastTerminated: &k8s.PodTerminationInfo{Reason: "Error", ExitCode: 1, FinishedAt: time.Now().Add(-5 * time.Minute)}},
				{Name: "e2esess-worker-1", Role: "worker", Ready: false, Phase: "Pending", Restarts: 0, WaitingReason: "ImagePullBackOff"},
				{Name: "e2esess-worker-2", Role: "worker", Ready: true, Phase: "Running", PodIP: "10.42.0.12", Restarts: 12, LastTerminated: &k8s.PodTerminationInfo{Reason: "OOMKilled", ExitCode: 137, FinishedAt: time.Now().Add(-5 * time.Minute)}},
			},
		},
	})

	result, err := svc.EvaluateInspectionFindings(t.Context(), 14, 30*time.Minute, 1)
	require.NoError(t, err)
	assert.Equal(t, 7, result.FindingTotal)
	assert.Equal(t, 6, result.CriticalCount)
	assert.Equal(t, 1, result.WarningCount)

	codeCounts := map[string]int{}
	for _, f := range result.Findings {
		codeCounts[f.CheckCode]++
		assert.Equal(t, uint(15), f.RelatedHostID)
	}
	assert.Equal(t, 1, codeCounts[inspectionCheckK8sPodNotReady])
	assert.Equal(t, 2, codeCounts[inspectionCheckK8sPodWaiting])
	assert.Equal(t, 2, codeCounts[inspectionCheckK8sPodRestarts])
	assert.Equal(t, 2, codeCounts[inspectionCheckK8sPodTerminated])
}

func TestEvaluateInspectionFindings_K8sIgnoresStaleRecoveredLastTerminationOutsideLookback(t *testing.T) {
	repo, _ := newFullDiagnosticsTestDB(t)
	k8sCluster := newK8sSessionClusterFixture(14, 15, "e2e-sess", "e2esess", "seatunnel-e2e-session")
	clusters := &fakeMultiClusterReader{
		clusters: []*cluster.Cluster{k8sCluster},
		status: map[uint]*cluster.ClusterStatusInfo{
			14: {ClusterID: 14, ClusterName: "e2e-sess"},
		},
	}
	svc := NewServiceWithRepository(repo, clusters, nil, nil)
	svc.SetK8sRuntimeAccessor(&fakeK8sRuntimeAccessor{
		podsByCluster: map[string][]*k8s.PodInfo{
			"e2esess": {
				{
					Name:           "e2esess-hybrid-0",
					Role:           "hybrid",
					Ready:          true,
					Phase:          "Running",
					Restarts:       1,
					LastTerminated: &k8s.PodTerminationInfo{Reason: "Error", ExitCode: 1, FinishedAt: time.Now().Add(-2 * time.Hour)},
				},
				{
					Name:           "e2esess-worker-0",
					Role:           "worker",
					Ready:          true,
					Phase:          "Running",
					Restarts:       1,
					LastTerminated: &k8s.PodTerminationInfo{Reason: "Error", ExitCode: 1},
				},
			},
		},
	})

	result, err := svc.EvaluateInspectionFindings(t.Context(), 14, 30*time.Minute, 1)
	require.NoError(t, err)
	assert.Equal(t, 0, result.FindingTotal)
}

func TestEvaluateInspectionFindings_K8sDowngradesRecentRecoveredNonOOMTerminationToWarning(t *testing.T) {
	repo, _ := newFullDiagnosticsTestDB(t)
	k8sCluster := newK8sSessionClusterFixture(14, 15, "e2e-sess", "e2esess", "seatunnel-e2e-session")
	clusters := &fakeMultiClusterReader{
		clusters: []*cluster.Cluster{k8sCluster},
		status: map[uint]*cluster.ClusterStatusInfo{
			14: {ClusterID: 14, ClusterName: "e2e-sess"},
		},
	}
	svc := NewServiceWithRepository(repo, clusters, nil, nil)
	svc.SetK8sRuntimeAccessor(&fakeK8sRuntimeAccessor{
		podsByCluster: map[string][]*k8s.PodInfo{
			"e2esess": {
				{
					Name:           "e2esess-hybrid-0",
					Role:           "hybrid",
					Ready:          true,
					Phase:          "Running",
					Restarts:       1,
					LastTerminated: &k8s.PodTerminationInfo{Reason: "Error", ExitCode: 1, FinishedAt: time.Now().Add(-5 * time.Minute)},
				},
				{
					Name:           "e2esess-worker-0",
					Role:           "worker",
					Ready:          true,
					Phase:          "Running",
					Restarts:       1,
					LastTerminated: &k8s.PodTerminationInfo{Reason: "OOMKilled", ExitCode: 137, FinishedAt: time.Now().Add(-5 * time.Minute)},
				},
			},
		},
	})

	result, err := svc.EvaluateInspectionFindings(t.Context(), 14, 30*time.Minute, 1)
	require.NoError(t, err)
	require.Equal(t, 2, result.FindingTotal)
	assert.Equal(t, 1, result.CriticalCount)
	assert.Equal(t, 1, result.WarningCount)
}

func TestEvaluateInspectionFindings_K8sDoesNotDuplicateOfflineNodeWhenStatusNodesPopulated(t *testing.T) {
	repo, _ := newFullDiagnosticsTestDB(t)
	k8sCluster := newK8sSessionClusterFixture(14, 15, "e2e-sess", "e2esess", "seatunnel-e2e-session")
	clusters := &fakeMultiClusterReader{
		clusters: []*cluster.Cluster{k8sCluster},
		status: map[uint]*cluster.ClusterStatusInfo{
			14: {
				ClusterID:   14,
				ClusterName: "e2e-sess",
				Nodes: []*cluster.NodeStatusInfo{
					{HostID: 15, HostName: "e2esess-worker-0", Role: cluster.NodeRoleWorker, IsOnline: false, Status: cluster.NodeStatusOffline},
				},
			},
		},
	}
	svc := NewServiceWithRepository(repo, clusters, nil, nil)
	svc.SetK8sRuntimeAccessor(&fakeK8sRuntimeAccessor{
		podsByCluster: map[string][]*k8s.PodInfo{
			"e2esess": {
				{Name: "e2esess-worker-0", Role: "worker", Ready: false, Phase: "Running", WaitingReason: "CrashLoopBackOff", Restarts: 1},
			},
		},
	})

	result, err := svc.EvaluateInspectionFindings(t.Context(), 14, 30*time.Minute, 1)
	require.NoError(t, err)
	require.Len(t, result.Findings, 1)
	assert.Equal(t, inspectionCheckK8sPodWaiting, result.Findings[0].CheckCode)
}

func TestEvaluateInspectionFindings_K8sWarningEventsAndWindowFiltering(t *testing.T) {
	repo, _ := newFullDiagnosticsTestDB(t)
	k8sCluster := newK8sSessionClusterFixture(14, 15, "e2e-sess", "e2esess", "seatunnel-e2e-session")
	clusters := &fakeMultiClusterReader{
		clusters: []*cluster.Cluster{k8sCluster},
		status: map[uint]*cluster.ClusterStatusInfo{
			14: {ClusterID: 14, ClusterName: "e2e-sess"},
		},
	}
	now := time.Now().UTC()
	svc := NewServiceWithRepository(repo, clusters, nil, nil)
	svc.SetK8sRuntimeAccessor(&fakeK8sRuntimeAccessor{
		podsByCluster: map[string][]*k8s.PodInfo{
			"e2esess": {
				{Name: "e2esess-master-0", Role: "master", Ready: true, Phase: "Running", WorkloadName: "e2esess-master"},
				{Name: "e2esess-worker-0", Role: "worker", Ready: true, Phase: "Running", WorkloadName: "e2esess-worker"},
			},
		},
		warningEvents: []k8s.WarningEvent{
			{
				Reason:       "FailedScheduling",
				Message:      "0/1 nodes are available: insufficient memory",
				InvolvedKind: "Pod",
				InvolvedName: "e2esess-worker-1",
				Count:        3,
				LastSeenAt:   now.Add(-5 * time.Minute),
			},
			{
				Reason:       "Unhealthy",
				Message:      "Readiness probe failed: connection refused",
				InvolvedKind: "Pod",
				InvolvedName: "e2esess-master-0",
				Count:        2,
				LastSeenAt:   now.Add(-2 * time.Minute),
			},
			{
				Reason:       "BackOff",
				Message:      "stale warning outside window",
				InvolvedKind: "Pod",
				InvolvedName: "e2esess-worker-0",
				Count:        4,
				LastSeenAt:   now.Add(-2 * time.Hour),
			},
		},
	})

	result, err := svc.EvaluateInspectionFindings(t.Context(), 14, 30*time.Minute, 1)
	require.NoError(t, err)
	require.Equal(t, 2, result.FindingTotal)
	assert.Equal(t, 1, result.CriticalCount)
	assert.Equal(t, 1, result.WarningCount)
	for _, f := range result.Findings {
		assert.Equal(t, inspectionCheckK8sWarningEvent, f.CheckCode)
		assert.NotContains(t, f.EvidenceSummary, "stale warning")
	}
}

func TestEvaluateInspectionFindings_K8sWarningEvents403SkipsGracefully(t *testing.T) {
	repo, _ := newFullDiagnosticsTestDB(t)
	k8sCluster := newK8sSessionClusterFixture(14, 15, "e2e-sess", "e2esess", "seatunnel-e2e-session")
	clusters := &fakeMultiClusterReader{
		clusters: []*cluster.Cluster{k8sCluster},
		status: map[uint]*cluster.ClusterStatusInfo{
			14: {ClusterID: 14, ClusterName: "e2e-sess"},
		},
	}
	svc := NewServiceWithRepository(repo, clusters, nil, nil)
	svc.SetK8sRuntimeAccessor(&fakeK8sRuntimeAccessor{
		podsByCluster: map[string][]*k8s.PodInfo{
			"e2esess": {
				{Name: "e2esess-master-0", Role: "master", Ready: true, Phase: "Running"},
				{Name: "e2esess-worker-0", Role: "worker", Ready: false, Phase: "Running", WaitingReason: "CrashLoopBackOff"},
			},
		},
		warningForbidden: true,
	})

	result, err := svc.EvaluateInspectionFindings(t.Context(), 14, 30*time.Minute, 1)
	require.NoError(t, err)
	require.Equal(t, 1, result.FindingTotal)
	assert.Equal(t, inspectionCheckK8sPodWaiting, result.Findings[0].CheckCode)
}

func TestEvaluateInspectionFindings_K8sAppTemplateChecksHostProxyAndErrorsWithoutOfflineNode(t *testing.T) {
	repo, _ := newFullDiagnosticsTestDB(t)
	ctx := t.Context()

	tplHealthy := newK8sAppTemplateClusterFixture(13, 15, "st-app-healthy", "stapp1", "seatunnel-app", k8s.ConfigSourceImageDefault, "")
	tplProxyBad := newK8sAppTemplateClusterFixture(16, 15, "st-app-proxy", "stapp2", "seatunnel-app", k8s.ConfigSourceSTXManaged, "stapp2-config")
	tplHostBad := newK8sAppTemplateClusterFixture(18, 15, "st-app-host", "stapp3", "seatunnel-app", k8s.ConfigSourceImageDefault, "")

	clusters := &fakeMultiClusterReader{
		clusters: []*cluster.Cluster{tplHealthy, tplProxyBad, tplHostBad},
		status: map[uint]*cluster.ClusterStatusInfo{
			13: {
				ClusterID:    13,
				ClusterName:  "st-app-healthy",
				Status:       cluster.ClusterStatusRunning,
				HealthStatus: cluster.HealthStatusHealthy,
				Nodes: []*cluster.NodeStatusInfo{
					{HostID: 15, HostName: "phantom", IsOnline: false, Status: cluster.NodeStatusOffline},
				},
			},
			16: {
				ClusterID:     16,
				ClusterName:   "st-app-proxy",
				Status:        cluster.ClusterStatusRunning,
				HealthStatus:  cluster.HealthStatusUnhealthy,
				HealthReasons: []string{"STX Java Proxy is not ready"},
				HealthReasonDetails: []cluster.ClusterHealthReason{
					{Code: cluster.ClusterHealthReasonProxyUnhealthy, Detail: "STX Java Proxy is not ready"},
				},
			},
			18: {
				ClusterID:     18,
				ClusterName:   "st-app-host",
				Status:        cluster.ClusterStatusRunning,
				HealthStatus:  cluster.HealthStatusUnhealthy,
				HealthReasons: []string{"Kubernetes host unreachable: dial tcp timeout"},
				HealthReasonDetails: []cluster.ClusterHealthReason{
					{Code: cluster.ClusterHealthReasonEngineNotReady, Detail: "dial tcp timeout"},
				},
			},
		},
	}

	svc := NewServiceWithRepository(repo, clusters, nil, nil)
	svc.policyChecker = nil

	require.NoError(t, svc.IngestSeatunnelError(ctx, &IngestSeatunnelErrorRequest{
		ClusterID:  16,
		HostID:     15,
		PodName:    "st-app-17-master-0",
		Role:       "master",
		OccurredAt: time.Now().UTC().Add(-2 * time.Minute),
		Message:    "AssertConnectorException: row mismatch",
		Evidence:   "org.apache.seatunnel.AssertConnectorException: row mismatch\n\tat org.apache.seatunnel.Assert.run(Assert.java:10)",
	}))

	healthyRes, err := svc.EvaluateInspectionFindings(ctx, 13, 30*time.Minute, 1)
	require.NoError(t, err)
	assert.Equal(t, 0, healthyRes.FindingTotal, "healthy app template must not report offline_node")

	proxyRes, err := svc.EvaluateInspectionFindings(ctx, 16, 30*time.Minute, 1)
	require.NoError(t, err)
	codes16 := map[string]int{}
	for _, f := range proxyRes.Findings {
		codes16[f.CheckCode]++
	}
	assert.Equal(t, 0, codes16[inspectionCheckOfflineNode])
	assert.Equal(t, 1, codes16[inspectionCheckK8sCompanionProxyUnhealthy])
	assert.Equal(t, 1, codes16[inspectionCheckRecentErrorBurst])

	hostRes, err := svc.EvaluateInspectionFindings(ctx, 18, 30*time.Minute, 1)
	require.NoError(t, err)
	require.Len(t, hostRes.Findings, 1)
	assert.Equal(t, inspectionCheckK8sHostUnreachable, hostRes.Findings[0].CheckCode)
	assert.Equal(t, InspectionFindingSeverityCritical, hostRes.Findings[0].Severity)
}

func TestEvaluateInspectionFindings_K8sAppInstanceDetectsFailuresAndIgnoresSucceededBatchPods(t *testing.T) {
	repo, _ := newFullDiagnosticsTestDB(t)
	ctx := t.Context()
	now := time.Now().UTC()

	failedApp := newK8sAppInstanceClusterFixture(17, 16, 15, 20, "seatunnel-app", "st-app-17", cluster.ClusterStatusError, now, now.Format(time.RFC3339))
	failedStatusOnlyApp := newK8sAppInstanceClusterFixture(23, 18, 15, 25, "seatunnel-app", "st-app-23", cluster.ClusterStatusError, now, now.Format(time.RFC3339))
	succeededBatchApp := newK8sAppInstanceClusterFixture(24, 18, 15, 26, "seatunnel-app", "st-app-24", cluster.ClusterStatusStopped, now, now.Format(time.RFC3339))

	clusters := &fakeMultiClusterReader{
		clusters: []*cluster.Cluster{failedApp, failedStatusOnlyApp, succeededBatchApp},
		status: map[uint]*cluster.ClusterStatusInfo{
			17: {
				ClusterID:     17,
				ClusterName:   "st-app-17",
				Status:        cluster.ClusterStatusError,
				HealthStatus:  cluster.HealthStatusUnhealthy,
				HealthReasons: []string{"BackoffLimitExceeded"},
			},
			23: {
				ClusterID:     23,
				ClusterName:   "st-app-23",
				Status:        cluster.ClusterStatusError,
				HealthStatus:  cluster.HealthStatusUnhealthy,
				HealthReasons: []string{"BackoffLimitExceeded: Job has reached the specified backoff limit"},
			},
			24: {
				ClusterID:    24,
				ClusterName:  "st-app-24",
				Status:       cluster.ClusterStatusStopped,
				HealthStatus: cluster.HealthStatusHealthy,
				Nodes: []*cluster.NodeStatusInfo{
					{HostID: 15, HostName: "st-app-24-master-0", Role: cluster.NodeRoleMaster, Status: cluster.NodeStatusStopped, IsOnline: false},
				},
			},
		},
	}

	svc := NewServiceWithRepository(repo, clusters, nil, nil)
	svc.SetK8sRuntimeAccessor(&fakeK8sRuntimeAccessor{
		podsByClusterID: map[uint][]*k8s.PodInfo{
			17: {
				{Name: "st-app-17-master-0", Role: "master", Ready: false, Phase: "Failed", PodIP: "10.42.1.17"},
				{Name: "st-app-17-worker-0", Role: "worker", Ready: false, Phase: "Pending", WaitingReason: "ImagePullBackOff"},
			},
			23: {
				{Name: "st-app-23-master-0", Role: "master", Ready: false, Phase: "Failed", PodIP: "10.42.1.23"},
			},
			24: {
				{Name: "st-app-24-master-0", Role: "master", Ready: false, Phase: "Succeeded", PodIP: "10.42.1.24"},
				{Name: "st-app-24-worker-0", Role: "worker", Ready: false, Phase: "Completed", PodIP: "10.42.1.25"},
			},
		},
		warningsByID: map[uint][]k8s.WarningEvent{
			17: {
				{
					Reason:       "BackoffLimitExceeded",
					Message:      "Job has reached the specified backoff limit",
					InvolvedKind: "Job",
					InvolvedName: "st-app-17",
					Count:        1,
					LastSeenAt:   now.Add(-1 * time.Minute),
				},
			},
		},
	})

	failedRes, err := svc.EvaluateInspectionFindings(ctx, 17, 30*time.Minute, 1)
	require.NoError(t, err)
	require.Equal(t, 3, failedRes.FindingTotal)
	assert.Equal(t, 3, failedRes.CriticalCount)
	codes17 := map[string]int{}
	for _, f := range failedRes.Findings {
		codes17[f.CheckCode]++
	}
	assert.Equal(t, 1, codes17[inspectionCheckK8sPodNotReady])
	assert.Equal(t, 1, codes17[inspectionCheckK8sPodWaiting])
	assert.Equal(t, 1, codes17[inspectionCheckK8sWarningEvent])

	statusFallbackRes, err := svc.EvaluateInspectionFindings(ctx, 23, 30*time.Minute, 1)
	require.NoError(t, err)
	codes23 := map[string]int{}
	for _, f := range statusFallbackRes.Findings {
		codes23[f.CheckCode]++
	}
	assert.Equal(t, 1, codes23[inspectionCheckK8sPodNotReady])
	assert.Equal(t, 1, codes23[inspectionCheckK8sAppInstanceFailed])

	succeededRes, err := svc.EvaluateInspectionFindings(ctx, 24, 30*time.Minute, 1)
	require.NoError(t, err)
	assert.Equal(t, 0, succeededRes.FindingTotal, "succeeded/completed batch app pods must not trigger false positives")
	assert.Equal(t, 0, succeededRes.CriticalCount)
	assert.Equal(t, 0, succeededRes.WarningCount)
}

func TestEvaluateInspectionFindings_K8sCanceledAppIgnoresDeadlineExceeded(t *testing.T) {
	repo, _ := newFullDiagnosticsTestDB(t)
	ctx := t.Context()
	now := time.Now().UTC()

	canceledApp := newK8sAppInstanceClusterFixture(26, 18, 14, 28, "seatunnel-app", "w3-cdc-app-canceled", cluster.ClusterStatusError, now, now.Format(time.RFC3339))
	realDeadlineApp := newK8sAppInstanceClusterFixture(27, 18, 14, 29, "seatunnel-app", "w3-cdc-app-timeout", cluster.ClusterStatusError, now, now.Format(time.RFC3339))

	clusters := &fakeMultiClusterReader{
		clusters: []*cluster.Cluster{canceledApp, realDeadlineApp},
		status: map[uint]*cluster.ClusterStatusInfo{
			26: {
				ClusterID:    26,
				ClusterName:  "w3-cdc-app-canceled",
				Status:       cluster.ClusterStatusStopped,
				HealthStatus: cluster.HealthStatusHealthy,
			},
			27: {
				ClusterID:     27,
				ClusterName:   "w3-cdc-app-timeout",
				Status:        cluster.ClusterStatusError,
				HealthStatus:  cluster.HealthStatusUnhealthy,
				HealthReasons: []string{"DeadlineExceeded: Job was active longer than specified deadline"},
			},
		},
	}

	svc := NewServiceWithRepository(repo, clusters, nil, nil)
	svc.SetK8sRuntimeAccessor(&fakeK8sRuntimeAccessor{
		podsByClusterID: map[uint][]*k8s.PodInfo{
			26: {
				{Name: "w3-cdc-app-canceled-master", Role: "master", Ready: false, Phase: "Failed"},
			},
			27: {},
		},
		warningsByID: map[uint][]k8s.WarningEvent{
			26: {
				{
					Reason:       "DeadlineExceeded",
					Message:      "Job was active longer than specified deadline",
					InvolvedKind: "Job",
					InvolvedName: "w3-cdc-app-canceled",
					Count:        1,
					LastSeenAt:   now.Add(-1 * time.Minute),
				},
			},
			27: {
				{
					Reason:       "DeadlineExceeded",
					Message:      "Job was active longer than specified deadline",
					InvolvedKind: "Job",
					InvolvedName: "w3-cdc-app-timeout",
					Count:        1,
					LastSeenAt:   now.Add(-1 * time.Minute),
				},
			},
		},
	})

	canceledRes, err := svc.EvaluateInspectionFindings(ctx, 26, 30*time.Minute, 1)
	require.NoError(t, err)
	assert.Equal(t, 0, canceledRes.FindingTotal, "canceled zero-delete app instance must not report DeadlineExceeded or failed findings")
	assert.Equal(t, 0, canceledRes.CriticalCount)
	assert.Equal(t, 0, canceledRes.WarningCount)

	timeoutRes, err := svc.EvaluateInspectionFindings(ctx, 27, 30*time.Minute, 1)
	require.NoError(t, err)
	require.GreaterOrEqual(t, timeoutRes.FindingTotal, 1)
	codes27 := map[string]int{}
	for _, f := range timeoutRes.Findings {
		codes27[f.CheckCode]++
	}
	assert.Equal(t, 1, codes27[inspectionCheckK8sWarningEvent])
}

func TestEvaluateK8sPodHealthFindingsTerminationLifecycleAndStableRestarts(t *testing.T) {
	clusterInfo := newK8sSessionClusterFixture(14, 15, "e2e-sess", "e2esess", "seatunnel-e2e-session")
	now := time.Now().UTC()
	stuckAt := now.Add(-20 * time.Minute)
	pods := []*k8s.PodInfo{
		{Name: "oom-pod", Role: "worker", Ready: true, Phase: "Running", Restarts: 4, LastTerminated: &k8s.PodTerminationInfo{Reason: "OOMKilled", ExitCode: 137, FinishedAt: now.Add(-5 * time.Minute)}},
		{Name: "evicted-pod", Role: "worker", Ready: false, Phase: "Failed", PodReason: "Evicted"},
		{Name: "stable-pod", Role: "worker", Ready: true, Phase: "Running", Restarts: 20, LastTerminated: &k8s.PodTerminationInfo{Reason: "Error", ExitCode: 1, FinishedAt: now.Add(-72 * time.Hour)}},
		{Name: "stuck-pod", Role: "worker", Ready: false, Phase: "Running", DeletionTimestamp: &stuckAt},
		{Name: "init-pod", Role: "worker", Ready: false, Phase: "Pending", InitContainerStatuses: []k8s.PodContainerStatusInfo{{Name: "init", WaitingReason: "CrashLoopBackOff"}}},
		{Name: "completed-init-pod", Role: "worker", Ready: true, Phase: "Running", Terminated: &k8s.PodTerminationInfo{Reason: "Completed", ExitCode: 0, FinishedAt: now.Add(-time.Hour)}, InitContainerStatuses: []k8s.PodContainerStatusInfo{{Name: "init", Terminated: &k8s.PodTerminationInfo{Reason: "Completed", ExitCode: 0, FinishedAt: now.Add(-time.Hour)}}}},
	}

	findings := evaluateK8sPodHealthFindings(clusterInfo, nil, "seatunnel-e2e-session", 15, pods, 30*time.Minute)
	counts := map[string]int{}
	for _, finding := range findings {
		counts[finding.CheckCode]++
	}
	if counts[inspectionCheckK8sPodTerminated] != 2 {
		t.Fatalf("expected OOMKilled and Evicted termination findings, got counts=%v findings=%+v", counts, findings)
	}
	if counts[inspectionCheckK8sPodTerminatingStuck] != 1 {
		t.Fatalf("expected stuck terminating finding, got counts=%v", counts)
	}
	if counts[inspectionCheckK8sInitContainerFailed] != 1 {
		t.Fatalf("expected init container finding, got counts=%v", counts)
	}
	if counts[inspectionCheckK8sPodRestarts] != 1 {
		t.Fatalf("old stable restarts must not create a permanent restart finding, got counts=%v", counts)
	}
}

func TestEvaluateInspectionFindingsK8sListPodsErrorProducesCriticalFinding(t *testing.T) {
	repo, _ := newFullDiagnosticsTestDB(t)
	k8sCluster := newK8sSessionClusterFixture(14, 15, "e2e-sess", "e2esess", "seatunnel-e2e-session")
	clusters := &fakeMultiClusterReader{
		clusters: []*cluster.Cluster{k8sCluster},
		status:   map[uint]*cluster.ClusterStatusInfo{14: {ClusterID: 14, ClusterName: "e2e-sess"}},
	}
	svc := NewServiceWithRepository(repo, clusters, nil, nil)
	svc.SetK8sRuntimeAccessor(&fakeK8sRuntimeAccessor{podsErr: assert.AnError})

	result, err := svc.EvaluateInspectionFindings(t.Context(), 14, 30*time.Minute, 1)
	require.NoError(t, err)
	require.NotEmpty(t, result.Findings)
	var critical *ClusterInspectionFinding
	for _, finding := range result.Findings {
		if finding.CheckCode == inspectionCheckK8sHostUnreachable {
			critical = finding
			break
		}
	}
	require.NotNil(t, critical)
	assert.Equal(t, InspectionFindingSeverityCritical, critical.Severity)
	assert.Contains(t, critical.EvidenceSummary, "host_id=15")
}
