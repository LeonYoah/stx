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
	svc.setK8sDiagnosticsClient(&fakeK8sDiagnosticsClient{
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
	svc.setK8sDiagnosticsClient(&fakeK8sDiagnosticsClient{
		podsByCluster: map[string][]*k8s.PodInfo{
			"e2esess": {
				{Name: "e2esess-master-0", Role: "master", Ready: false, Phase: "Running", PodIP: "10.42.0.10", Restarts: 0},
				{Name: "e2esess-worker-0", Role: "worker", Ready: false, Phase: "Running", PodIP: "10.42.0.11", Restarts: 5, WaitingReason: "CrashLoopBackOff"},
				{Name: "e2esess-worker-1", Role: "worker", Ready: false, Phase: "Pending", Restarts: 0, WaitingReason: "ImagePullBackOff"},
				{Name: "e2esess-worker-2", Role: "worker", Ready: true, Phase: "Running", PodIP: "10.42.0.12", Restarts: 12},
			},
		},
	})

	result, err := svc.EvaluateInspectionFindings(t.Context(), 14, 30*time.Minute, 1)
	require.NoError(t, err)
	assert.Equal(t, 5, result.FindingTotal)
	assert.Equal(t, 4, result.CriticalCount)
	assert.Equal(t, 1, result.WarningCount)

	codeCounts := map[string]int{}
	for _, f := range result.Findings {
		codeCounts[f.CheckCode]++
		assert.Equal(t, uint(15), f.RelatedHostID)
	}
	assert.Equal(t, 1, codeCounts[inspectionCheckK8sPodNotReady])
	assert.Equal(t, 2, codeCounts[inspectionCheckK8sPodWaiting])
	assert.Equal(t, 2, codeCounts[inspectionCheckK8sPodRestarts])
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
	svc.setK8sDiagnosticsClient(&fakeK8sDiagnosticsClient{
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

func TestEvaluateInspectionFindings_K8sNamespaceWarningEventsAndFiltering(t *testing.T) {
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
	svc.setK8sDiagnosticsClient(&fakeK8sDiagnosticsClient{
		podsByCluster: map[string][]*k8s.PodInfo{
			"e2esess": {
				{Name: "e2esess-master-0", Role: "master", Ready: true, Phase: "Running", WorkloadName: "e2esess-master"},
				{Name: "e2esess-worker-0", Role: "worker", Ready: true, Phase: "Running", WorkloadName: "e2esess-worker"},
			},
		},
		warningEvents: []k8sWarningEvent{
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
				Reason:       "FailedScheduling",
				Message:      "unrelated app warning",
				InvolvedKind: "Pod",
				InvolvedName: "other-app-0",
				Count:        1,
				LastSeenAt:   now.Add(-1 * time.Minute),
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
		assert.NotContains(t, f.EvidenceSummary, "other-app-0")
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
	svc.setK8sDiagnosticsClient(&fakeK8sDiagnosticsClient{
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
