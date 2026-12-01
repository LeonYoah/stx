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

package monitoring

import (
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes/fake"

	clusterapp "github.com/LeonYoah/stx/internal/apps/cluster"
	hostapp "github.com/LeonYoah/stx/internal/apps/host"
	"github.com/LeonYoah/stx/internal/apps/monitor"
	"github.com/LeonYoah/stx/internal/pkg/infra"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
)

func dualSubstrateMonitoringMatrix() []infra.Type {
	return []infra.Type{
		infra.TypeBareMetal,
		infra.TypeK8sSession,
		infra.TypeK8sAppTemplate,
		infra.TypeYarnSession,
	}
}

func TestDualSubstrate_MetricsScrapeTargetConstruction(t *testing.T) {
	now := time.Now().UTC()

	for _, substrate := range dualSubstrateMonitoringMatrix() {
		t.Run(string(substrate), func(t *testing.T) {
			hosts := map[uint]*clusterapp.HostInfo{
				1: {
					ID:            1,
					Name:          "bm-mon-1",
					IPAddress:     "10.30.0.10",
					AgentID:       "agent-mon-1",
					AgentStatus:   "installed",
					LastHeartbeat: &now,
				},
			}
			service, database, ctx := setupIntegrationStatusService(t, hosts)
			clientset := fake.NewSimpleClientset(
				makeK8sPod("st-ns", "e2esess", "e2esess-master-0", "master", "10.244.8.10", true, corev1.PodRunning, ""),
				makeK8sPod("st-ns", "e2esess", "e2esess-worker-0", "worker", "10.244.8.11", true, corev1.PodRunning, ""),
			)
			service.SetK8sClientManager(newFakeK8sManagerForMonitoring(clientset))

			switch substrate {
			case infra.TypeBareMetal:
				bmCluster := &clusterapp.Cluster{
					Name:           "mon-bm",
					DeploymentMode: clusterapp.DeploymentModeHybrid,
					Version:        "3.1.0",
					Status:         clusterapp.ClusterStatusRunning,
					InstallDir:     "/opt/seatunnel",
					InfraType:      string(infra.TypeBareMetal),
					CreatedBy:      1,
				}
				if err := database.WithContext(ctx).Create(bmCluster).Error; err != nil {
					t.Fatalf("create bmCluster: %v", err)
				}
				if err := database.WithContext(ctx).Create(&clusterapp.ClusterNode{
					ClusterID:     bmCluster.ID,
					HostID:        1,
					Role:          clusterapp.NodeRoleMasterWorker,
					InstallDir:    "/opt/seatunnel",
					HazelcastPort: 5801,
					Status:        clusterapp.NodeStatusRunning,
					ProcessPID:    1234,
				}).Error; err != nil {
					t.Fatalf("create bm node: %v", err)
				}

				targets, err := service.collectManagedMetricsTargets(ctx)
				if err != nil {
					t.Fatalf("bare_metal collectManagedMetricsTargets: %v", err)
				}
				if len(targets) != 1 || targets[0].Scope != metricsTargetScopeNode || targets[0].Target != "10.30.0.10:5801" {
					t.Fatalf("unexpected bare_metal metrics targets: %+v", targets)
				}

			case infra.TypeK8sSession:
				c := seedK8sSessionCluster(t, service, ctx, k8s.AccessModeInCluster, "", false)
				targets, err := service.collectManagedMetricsTargets(ctx)
				if err != nil {
					t.Fatalf("k8s session collectManagedMetricsTargets: %v", err)
				}
				if len(targets) != 2 {
					t.Fatalf("expected 2 pod metrics targets for k8s session, got %d: %+v", len(targets), targets)
				}
				for _, target := range targets {
					if target.ClusterID != c.ID || target.Scope != metricsTargetScopePod {
						t.Fatalf("unexpected k8s session pod target: %+v", target)
					}
				}

			case infra.TypeK8sAppTemplate:
				hostID := uint(15)
				appTpl := &clusterapp.Cluster{
					Name:           "mon-app-tpl",
					ClusterCode:    "monapptpl",
					DeploymentMode: clusterapp.DeploymentModeSeparated,
					Version:        "3.1.0",
					Status:         clusterapp.ClusterStatusRunning,
					InfraType:      string(infra.TypeK8sAppTemplate),
					K8sHostID:      &hostID,
					CreatedBy:      1,
				}
				appInst := &clusterapp.Cluster{
					Name:           "mon-app-inst",
					ClusterCode:    "monappinst",
					DeploymentMode: clusterapp.DeploymentModeSeparated,
					Version:        "3.1.0",
					Status:         clusterapp.ClusterStatusError,
					InfraType:      string(infra.TypeK8sAppInstance),
					AutoRegistered: true,
					K8sHostID:      &hostID,
					CreatedBy:      1,
				}
				for _, c := range []*clusterapp.Cluster{appTpl, appInst} {
					if err := database.WithContext(ctx).Create(c).Error; err != nil {
						t.Fatalf("create %s: %v", c.Name, err)
					}
				}

				targets, err := service.collectManagedMetricsTargets(ctx)
				if err != nil {
					t.Fatalf("k8s app collectManagedMetricsTargets: %v", err)
				}
				if len(targets) != 0 {
					t.Fatalf("k8s app template and ephemeral instance must emit 0 scrape targets, got %+v", targets)
				}
				overview, err := service.GetOverview(ctx)
				if err != nil {
					t.Fatalf("GetOverview: %v", err)
				}
				if overview.Stats.TotalClusters != 0 || len(overview.Clusters) != 0 {
					t.Fatalf("k8s app template and instance must not appear in monitoring overview: %+v", overview)
				}

			case infra.TypeYarnSession:
				caps := infra.CapabilitiesFor(substrate)
				if !caps.IsYarn || !caps.SupportsRuntimeMetricsScrape || caps.IsKubernetes || !caps.CountsAsRuntimeCluster {
					t.Fatalf("unexpected yarn_session metrics capabilities: %+v", caps)
				}
			}
		})
	}
}

func TestDualSubstrate_AvailabilityAlertsAndAgentOfflineGate(t *testing.T) {
	for _, substrate := range dualSubstrateMonitoringMatrix() {
		t.Run(string(substrate), func(t *testing.T) {
			switch substrate {
			case infra.TypeBareMetal:
				node := &clusterapp.ClusterNode{
					HostID:        9,
					Role:          clusterapp.NodeRoleMasterWorker,
					HazelcastPort: 5801,
					Status:        clusterapp.NodeStatusRunning,
					ProcessPID:    5050,
				}
				database, _, monitorService, bmCluster, ctx := setupAvailabilityCluster(t, []*clusterapp.ClusterNode{node}, nil)
				stale := time.Now().UTC().Add(-time.Hour)
				hosts := map[uint]*clusterapp.HostInfo{
					9: {
						ID:            9,
						Name:          "bm-offline-host",
						IPAddress:     "10.30.0.9",
						AgentID:       "agent-9",
						AgentStatus:   "installed",
						LastHeartbeat: &stale,
					},
				}
				clusterRepo := clusterapp.NewRepository(database)
				clusterSvc := clusterapp.NewService(clusterRepo, &stubNodeOfflineHostProvider{hosts: hosts}, &clusterapp.ServiceConfig{HeartbeatTimeout: 30 * time.Second})
				svc := NewService(clusterSvc, monitorService, NewRepository(database))

				if err := svc.EvaluateAvailabilityAlerts(ctx); err != nil {
					t.Fatalf("bare_metal EvaluateAvailabilityAlerts 1: %v", err)
				}
				ageAvailabilityPending(svc, availabilityPendingKey{
					RuleKey: clusterRuleKeyAgentOffline, ClusterID: bmCluster.ID, HostID: 9,
				}, time.Hour)
				if err := svc.EvaluateAvailabilityAlerts(ctx); err != nil {
					t.Fatalf("bare_metal EvaluateAvailabilityAlerts 2: %v", err)
				}
				if got := countAvailabilityEvents(t, database, bmCluster.ID, monitor.EventTypeAgentOffline); got != 1 {
					t.Fatalf("bare_metal must fire agent_offline on stale agent heartbeat, got %d", got)
				}

			case infra.TypeK8sSession:
				service, database, ctx := setupIntegrationStatusService(t, nil)
				k8sHost := &hostapp.Host{
					ID:        15,
					Name:      "k8s-avail-host",
					HostType:  hostapp.HostTypeKubernetes,
					Status:    hostapp.HostStatusConnected,
					K8sAPIURL: "https://127.0.0.1:6443",
				}
				if err := database.WithContext(ctx).Create(k8sHost).Error; err != nil {
					t.Fatalf("create k8s host: %v", err)
				}
				clientset := fake.NewSimpleClientset(
					makeK8sSTS("st-ns", "e2esess-master", 1),
					makeK8sSTS("st-ns", "e2esess-worker", 1),
					makeK8sPod("st-ns", "e2esess", "e2esess-master-0", "master", "10.244.9.10", false, corev1.PodFailed, ""),
					makeK8sPod("st-ns", "e2esess", "e2esess-worker-0", "worker", "10.244.9.11", false, corev1.PodRunning, "CrashLoopBackOff"),
				)
				service.SetK8sClientManager(newFakeK8sManagerForMonitoring(clientset))
				sess := seedK8sSessionCluster(t, service, ctx, k8s.AccessModeInCluster, "", false)

				if err := service.EvaluateAvailabilityAlerts(ctx); err != nil {
					t.Fatalf("k8s session EvaluateAvailabilityAlerts 1: %v", err)
				}
				ageAvailabilityPending(service, availabilityPendingKey{
					RuleKey: AlertRuleKeyNodeOffline, ClusterID: sess.ID, NodeID: 0, HostID: 15, ProcessName: "e2esess-worker-0",
				}, time.Hour)
				ageAvailabilityPending(service, availabilityPendingKey{
					RuleKey: clusterRuleKeyMasterUnavailable, ClusterID: sess.ID,
				}, time.Hour)
				ageAvailabilityPending(service, availabilityPendingKey{
					RuleKey: clusterRuleKeyWorkerInsufficient, ClusterID: sess.ID,
				}, time.Hour)
				if err := service.EvaluateAvailabilityAlerts(ctx); err != nil {
					t.Fatalf("k8s session EvaluateAvailabilityAlerts 2: %v", err)
				}

				if got := countAvailabilityEvents(t, database, sess.ID, monitor.EventTypeAgentOffline); got != 0 {
					t.Fatalf("k8s session must strictly skip agent_offline, got %d", got)
				}
				if got := countAvailabilityEvents(t, database, sess.ID, monitor.EventTypeMasterUnavailable); got != 1 {
					t.Fatalf("k8s session expected 1 master_unavailable event, got %d", got)
				}
				if got := countAvailabilityEvents(t, database, sess.ID, monitor.EventTypeWorkerInsufficient); got != 1 {
					t.Fatalf("k8s session expected 1 worker_insufficient event, got %d", got)
				}

			case infra.TypeK8sAppTemplate:
				service, database, ctx := setupIntegrationStatusService(t, nil)
				hostID := uint(15)
				appTpl := &clusterapp.Cluster{
					Name:           "avail-app-tpl",
					ClusterCode:    "availapptpl",
					DeploymentMode: clusterapp.DeploymentModeSeparated,
					Version:        "3.1.0",
					Status:         clusterapp.ClusterStatusRunning,
					InfraType:      string(infra.TypeK8sAppTemplate),
					K8sHostID:      &hostID,
					CreatedBy:      1,
				}
				appInstFailed := &clusterapp.Cluster{
					Name:           "avail-app-inst-failed",
					ClusterCode:    "availappinst",
					DeploymentMode: clusterapp.DeploymentModeSeparated,
					Version:        "3.1.0",
					Status:         clusterapp.ClusterStatusError,
					InfraType:      string(infra.TypeK8sAppInstance),
					AutoRegistered: true,
					K8sHostID:      &hostID,
					CreatedBy:      1,
				}
				for _, c := range []*clusterapp.Cluster{appTpl, appInstFailed} {
					if err := database.WithContext(ctx).Create(c).Error; err != nil {
						t.Fatalf("create %s: %v", c.Name, err)
					}
				}
				if err := service.EvaluateAvailabilityAlerts(ctx); err != nil {
					t.Fatalf("k8s app EvaluateAvailabilityAlerts: %v", err)
				}
				for _, c := range []*clusterapp.Cluster{appTpl, appInstFailed} {
					for _, evType := range []monitor.ProcessEventType{
						monitor.EventTypeAgentOffline,
						monitor.EventTypeNodeOffline,
						monitor.EventTypeMasterUnavailable,
						monitor.EventTypeWorkerInsufficient,
					} {
						if got := countAvailabilityEvents(t, database, c.ID, evType); got != 0 {
							t.Fatalf("app cluster %s (%s) must not emit %s alert, got %d", c.Name, c.InfraType, evType, got)
						}
					}
				}

			case infra.TypeYarnSession:
				caps := infra.CapabilitiesFor(substrate)
				if !caps.IsYarn || !caps.SupportsAvailabilityAlerts || caps.SupportsAgentMonitorConfig || caps.IsKubernetes {
					t.Fatalf("unexpected yarn_session availability alert capabilities: %+v", caps)
				}
			}
		})
	}
}
