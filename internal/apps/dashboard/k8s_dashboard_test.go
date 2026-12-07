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

package dashboard

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/LeonYoah/stx/internal/apps/cluster"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/apps/host"
	"github.com/LeonYoah/stx/internal/apps/monitoring"
	syncapp "github.com/LeonYoah/stx/internal/apps/sync"
	"github.com/LeonYoah/stx/internal/pkg/infra"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/LeonYoah/stx/internal/pkg/promquery"
)

type stubOverviewStatusProvider struct {
	statuses map[uint]*cluster.ClusterStatusInfo
}

func (s *stubOverviewStatusProvider) GetStatus(_ context.Context, clusterID uint) (*cluster.ClusterStatusInfo, error) {
	if st, ok := s.statuses[clusterID]; ok {
		return st, nil
	}
	return nil, cluster.ErrClusterNotFound
}

func setupOverviewTestDB(t *testing.T) (*gorm.DB, func()) {
	t.Helper()
	dir, err := os.MkdirTemp("", "dashboard_overview_k8s_*")
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	db, err := gorm.Open(sqlite.Open(filepath.Join(dir, "test.db")), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		_ = os.RemoveAll(dir)
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&host.Host{}, &cluster.Cluster{}, &cluster.ClusterNode{}); err != nil {
		_ = os.RemoveAll(dir)
		t.Fatalf("migrate: %v", err)
	}
	return db, func() {
		sqlDB, _ := db.DB()
		if sqlDB != nil {
			_ = sqlDB.Close()
		}
		_ = os.RemoveAll(dir)
	}
}

func TestOverviewService_k8sClusterStatusAndHostNodeCounts(t *testing.T) {
	db, cleanup := setupOverviewTestDB(t)
	t.Cleanup(cleanup)

	ctx := context.Background()
	now := time.Now().UTC()
	hostRepo := host.NewRepository(db)
	clusterRepo := cluster.NewRepository(db)

	bmHost := &host.Host{
		Name:          "bm-1",
		HostType:      host.HostTypeBareMetal,
		IPAddress:     "10.0.0.1",
		AgentID:       "agent-1",
		AgentStatus:   host.AgentStatusInstalled,
		Status:        host.HostStatusConnected,
		LastHeartbeat: &now,
	}
	k8sHost := &host.Host{
		Name:      "k8s-15",
		HostType:  host.HostTypeKubernetes,
		Status:    host.HostStatusConnected,
		K8sAPIURL: "https://10.0.0.15:6443",
	}
	if err := db.Create(bmHost).Error; err != nil {
		t.Fatalf("create bmHost: %v", err)
	}
	if err := db.Create(k8sHost).Error; err != nil {
		t.Fatalf("create k8sHost: %v", err)
	}

	k8sHostID := k8sHost.ID
	k8sCluster := &cluster.Cluster{
		Name:           "e2e-sess",
		ClusterCode:    "e2esess",
		DeploymentMode: cluster.DeploymentModeSeparated,
		Version:        "3.1.0",
		Status:         cluster.ClusterStatusRunning,
		InfraType:      string(infra.TypeK8sSession),
		K8sHostID:      &k8sHostID,
		Config: cluster.ClusterConfig{
			"kubernetes": map[string]interface{}{
				"host_id":         k8sHostID,
				"namespace":       "st-ns",
				"master_replicas": 1,
				"worker_replicas": 1,
			},
		},
	}
	appTemplate := &cluster.Cluster{
		Name:           "st-app",
		ClusterCode:    "stapp",
		DeploymentMode: cluster.DeploymentModeSeparated,
		Version:        "3.1.0",
		Status:         cluster.ClusterStatusRunning,
		InfraType:      string(infra.TypeK8sAppTemplate),
		K8sHostID:      &k8sHostID,
	}
	appInstance := &cluster.Cluster{
		Name:           "st-app-run-1",
		ClusterCode:    "stapp1",
		DeploymentMode: cluster.DeploymentModeSeparated,
		Version:        "3.1.0",
		Status:         cluster.ClusterStatusError,
		InfraType:      string(infra.TypeK8sAppInstance),
		AutoRegistered: true,
		K8sHostID:      &k8sHostID,
	}
	bmCluster := &cluster.Cluster{
		Name:           "bm-cluster",
		DeploymentMode: cluster.DeploymentModeHybrid,
		Version:        "3.1.0",
		Status:         cluster.ClusterStatusRunning,
	}
	for _, c := range []*cluster.Cluster{bmCluster, k8sCluster, appTemplate, appInstance} {
		if err := db.Create(c).Error; err != nil {
			t.Fatalf("create cluster %s: %v", c.Name, err)
		}
	}
	if err := db.Create(&cluster.ClusterNode{
		ClusterID:     bmCluster.ID,
		HostID:        bmHost.ID,
		Role:          cluster.NodeRoleMasterWorker,
		HazelcastPort: 5801,
		Status:        cluster.NodeStatusRunning,
		ProcessPID:    100,
	}).Error; err != nil {
		t.Fatalf("create bm node: %v", err)
	}

	svc := NewOverviewService(hostRepo, clusterRepo, nil, 30*time.Second, now.Add(-time.Minute))
	svc.SetClusterStatusProvider(&stubOverviewStatusProvider{
		statuses: map[uint]*cluster.ClusterStatusInfo{
			k8sCluster.ID: {
				ClusterID:    k8sCluster.ID,
				ClusterName:  k8sCluster.Name,
				Status:       cluster.ClusterStatusRunning,
				HealthStatus: cluster.HealthStatusHealthy,
				TotalNodes:   2,
				OnlineNodes:  2,
				RunningNodes: 2,
				Nodes: []*cluster.NodeStatusInfo{
					{HostName: "e2esess-master-0", Role: cluster.NodeRoleMaster, Status: cluster.NodeStatusRunning, IsOnline: true},
					{HostName: "e2esess-worker-0", Role: cluster.NodeRoleWorker, Status: cluster.NodeStatusRunning, IsOnline: true},
				},
			},
		},
	})

	stats, err := svc.GetOverviewStats(ctx)
	if err != nil {
		t.Fatalf("GetOverviewStats: %v", err)
	}
	if stats.OnlineHosts != 2 || stats.TotalHosts != 2 {
		t.Fatalf("hosts stats = %d/%d, want 2/2", stats.OnlineHosts, stats.TotalHosts)
	}
	if stats.TotalClusters != 2 || stats.RunningClusters != 2 || stats.StoppedClusters != 0 || stats.ErrorClusters != 0 {
		t.Fatalf("unexpected cluster stats (ghost clusters detected): %+v", stats)
	}
	if stats.TotalClusters != stats.RunningClusters+stats.StoppedClusters+stats.ErrorClusters {
		t.Fatalf("total_clusters=%d must match status buckets: %+v", stats.TotalClusters, stats)
	}
	if stats.TotalNodes != 3 || stats.RunningNodes != 3 {
		t.Fatalf("unexpected node stats: %+v", stats)
	}

	summaries, err := svc.GetClusterSummaries(ctx, 10)
	if err != nil {
		t.Fatalf("GetClusterSummaries: %v", err)
	}
	if len(summaries) != 2 {
		t.Fatalf("expected only 2 runtime clusters in summaries, got %d: %+v", len(summaries), summaries)
	}
	byID := map[uint]*ClusterSummary{}
	for _, s := range summaries {
		byID[s.ID] = s
	}
	k8sSummary := byID[k8sCluster.ID]
	if k8sSummary == nil || k8sSummary.Status != "running" || k8sSummary.TotalNodes != 2 || k8sSummary.OnlineNodes != 2 || k8sSummary.MasterNodes != 1 || k8sSummary.WorkerNodes != 1 {
		t.Fatalf("unexpected k8s summary: %+v", k8sSummary)
	}
	if byID[appTemplate.ID] != nil || byID[appInstance.ID] != nil {
		t.Fatalf("app template or instance must be excluded from overview summaries: %+v", byID)
	}

	hostSummaries, err := svc.GetHostSummaries(ctx, 10)
	if err != nil {
		t.Fatalf("GetHostSummaries: %v", err)
	}
	hostByID := map[uint]*HostSummary{}
	for _, h := range hostSummaries {
		hostByID[h.ID] = h
	}
	if hs := hostByID[k8sHost.ID]; hs == nil || !hs.IsOnline || hs.NodeCount != 2 {
		t.Fatalf("unexpected k8s host summary: %+v", hs)
	}

	fallbackSvc := NewOverviewService(hostRepo, clusterRepo, nil, 30*time.Second, now.Add(-time.Minute))
	fbSummaries, err := fallbackSvc.GetClusterSummaries(ctx, 10)
	if err != nil {
		t.Fatalf("fallback GetClusterSummaries: %v", err)
	}
	for _, s := range fbSummaries {
		if s.ID == k8sCluster.ID && (s.Status != "unknown" || s.TotalNodes != 2 || s.OnlineNodes != 0 || s.RunningNodes != 0) {
			t.Fatalf("fallback k8s summary must degrade to unknown without fabricated online nodes: %+v", s)
		}
	}
}

type fakeK8sClusterSource struct {
	clusters              []*cluster.Cluster
	byID                  map[uint]*cluster.Cluster
	nodes                 map[uint][]*cluster.NodeInfo
	statuses              map[uint]*cluster.ClusterStatusInfo
	pods                  map[uint][]*k8s.PodInfo
	listRuntimePodsCalled map[uint]int
}

var _ cluster.K8sRuntimeAccessor = (*fakeK8sClusterSource)(nil)

func (f *fakeK8sClusterSource) List(context.Context, *cluster.ClusterFilter) ([]*cluster.Cluster, int64, error) {
	return f.clusters, int64(len(f.clusters)), nil
}

func (f *fakeK8sClusterSource) Get(_ context.Context, id uint) (*cluster.Cluster, error) {
	if c, ok := f.byID[id]; ok {
		return c, nil
	}
	for _, c := range f.clusters {
		if c.ID == id {
			return c, nil
		}
	}
	return nil, cluster.ErrClusterNotFound
}

func (f *fakeK8sClusterSource) GetNodes(_ context.Context, clusterID uint) ([]*cluster.NodeInfo, error) {
	if list, ok := f.nodes[clusterID]; ok {
		return list, nil
	}
	return []*cluster.NodeInfo{}, nil
}

func (f *fakeK8sClusterSource) GetStatus(_ context.Context, clusterID uint) (*cluster.ClusterStatusInfo, error) {
	if st, ok := f.statuses[clusterID]; ok {
		return st, nil
	}
	return nil, cluster.ErrClusterNotFound
}

func (f *fakeK8sClusterSource) ResolveK8sHostAndNamespace(c *cluster.Cluster) (uint, string, bool) {
	return cluster.ResolveK8sHostAndNamespace(c)
}

func (f *fakeK8sClusterSource) ListK8sRuntimePods(_ context.Context, c *cluster.Cluster) ([]*k8s.PodInfo, error) {
	if f.listRuntimePodsCalled == nil {
		f.listRuntimePodsCalled = map[uint]int{}
	}
	f.listRuntimePodsCalled[c.ID]++
	return f.pods[c.ID], nil
}

func (f *fakeK8sClusterSource) ReadK8sPodLogs(context.Context, *cluster.Cluster, string, int64, *time.Time) (string, error) {
	return "", nil
}

func (f *fakeK8sClusterSource) ReadK8sEffectiveConfigFiles(context.Context, *cluster.Cluster) (string, map[string]string, error) {
	return "", map[string]string{}, nil
}

func (f *fakeK8sClusterSource) ListK8sWarningEvents(context.Context, *cluster.Cluster, []*k8s.PodInfo) ([]k8s.WarningEvent, error) {
	return []k8s.WarningEvent{}, nil
}

type fakeSingleClusterHealth struct {
	items []*monitoring.ClusterHealthItem
}

func (f fakeSingleClusterHealth) GetClustersHealthFor(_ context.Context, _ uint) (*monitoring.ClusterHealthData, error) {
	return &monitoring.ClusterHealthData{Clusters: f.items}, nil
}

func TestClusterDashboard_k8sInventoryFromStatusAndPodsAndDirectSignals(t *testing.T) {
	withPrometheus(t, true)
	hostID := uint(15)

	externalCluster := &cluster.Cluster{
		ID:             14,
		Name:           "e2e-sess",
		ClusterCode:    "e2esess",
		DeploymentMode: cluster.DeploymentModeSeparated,
		Version:        "3.1.0",
		Status:         cluster.ClusterStatusRunning,
		InfraType:      string(infra.TypeK8sSession),
		K8sHostID:      &hostID,
		Config: cluster.ClusterConfig{
			"kubernetes": map[string]interface{}{
				"host_id":        hostID,
				"access_mode":    string(k8s.AccessModeExternal),
				"hazelcast_port": 5801,
			},
		},
	}

	t.Run("prefers statusInfo.Nodes and aggregates FDPercentMax and EndpointsDown directly", func(t *testing.T) {
		src := &fakeK8sClusterSource{
			clusters: []*cluster.Cluster{externalCluster},
			statuses: map[uint]*cluster.ClusterStatusInfo{
				14: {
					ClusterID:    14,
					ClusterName:  "e2e-sess",
					Status:       cluster.ClusterStatusRunning,
					HealthStatus: cluster.HealthStatusHealthy,
					TotalNodes:   2,
					OnlineNodes:  2,
					Nodes: []*cluster.NodeStatusInfo{
						{HostName: "e2esess-master-0", HostIP: "10.244.0.10", Role: cluster.NodeRoleMaster, Status: cluster.NodeStatusRunning, IsOnline: true},
						{HostName: "e2esess-worker-0", HostIP: "10.244.0.11", Role: cluster.NodeRoleWorker, Status: cluster.NodeStatusRunning, IsOnline: true},
					},
				},
			},
		}
		svc := NewClusterDashboardService(
			fakeSingleClusterHealth{items: []*monitoring.ClusterHealthItem{{ClusterID: 14, HealthStatus: "healthy", TotalNodes: 2, OnlineNodes: 2}}},
			src,
			fakeRunning{},
		)
		svc.now = func() time.Time { return time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC) }
		svc.rangeQuery = func(context.Context, string, time.Time, time.Time, int) ([]promquery.Series, error) {
			return nil, nil
		}
		svc.instantQuery = func(_ context.Context, q string, _ time.Time) ([]promquery.Sample, error) {
			switch {
			case strings.Contains(q, "process_open_fds"):
				return []promquery.Sample{sample(12.5, "cluster_id", "14", "instance", "e2esess")}, nil
			case strings.Contains(q, "max by (cluster_id, instance) (up{"):
				return []promquery.Sample{sample(0, "cluster_id", "14", "instance", "e2esess")}, nil
			case strings.Contains(q, "jvm_memory_bytes_used"):
				return []promquery.Sample{sample(45.0, "cluster_id", "14", "instance", "e2esess")}, nil
			}
			return nil, nil
		}

		got, err := svc.GetClusterDashboard(context.Background(), 14, "1h", nil)
		if err != nil {
			t.Fatalf("GetClusterDashboard: %v", err)
		}
		if len(got.Clusters) != 1 || got.Clusters[0].InfraType != string(infra.TypeK8sSession) {
			t.Fatalf("expected cluster card with infra_type=kubernetes_session, got %+v", got.Clusters)
		}
		if len(got.Nodes) != 2 {
			t.Fatalf("expected 2 k8s pod rows, got %+v", got.Nodes)
		}
		if got.Nodes[0].NodeID == 0 || got.Nodes[1].NodeID == 0 || got.Nodes[0].NodeID == got.Nodes[1].NodeID {
			t.Fatalf("expected distinct non-zero virtual NodeIDs, got %+v", got.Nodes)
		}
		if got.Nodes[0].Instance != "e2esess-master-0" || got.Nodes[0].HeapPercent == nil || *got.Nodes[0].HeapPercent != 45.0 {
			t.Fatalf("expected master row with external metrics fallback, got %+v", got.Nodes[0])
		}
		if got.Nodes[1].Instance != "e2esess-worker-0" || got.Nodes[1].HeapPercent != nil {
			t.Fatalf("expected worker row without master metrics bleed, got %+v", got.Nodes[1])
		}
		if got.Signals == nil || got.Signals.FDPercentMax == nil || *got.Signals.FDPercentMax != 12.5 {
			t.Fatalf("expected FDPercentMax=12.5 directly from PromQL samples, got %+v", got.Signals)
		}
		if got.Signals.EndpointsDown != 1 {
			t.Fatalf("expected EndpointsDown=1 directly from up_now samples, got %+v", got.Signals)
		}
	})

	t.Run("falls back to K8sRuntimeAccessor.ListK8sRuntimePods when statusInfo.Nodes is empty", func(t *testing.T) {
		src := &fakeK8sClusterSource{
			clusters: []*cluster.Cluster{externalCluster},
			statuses: map[uint]*cluster.ClusterStatusInfo{
				14: {
					ClusterID:  14,
					TotalNodes: 2,
					Nodes:      []*cluster.NodeStatusInfo{},
				},
			},
			pods: map[uint][]*k8s.PodInfo{
				14: {
					{Name: "e2esess-master-0", Role: "master", PodIP: "10.244.0.10", Ready: true, Phase: "Running"},
					{Name: "e2esess-worker-0", Role: "worker", PodIP: "10.244.0.11", Ready: false, Phase: "Running", WaitingReason: "CrashLoopBackOff"},
				},
			},
		}
		svc := NewClusterDashboardService(fakeSingleClusterHealth{}, src, fakeRunning{})
		svc.now = func() time.Time { return time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC) }
		svc.rangeQuery = func(context.Context, string, time.Time, time.Time, int) ([]promquery.Series, error) {
			return nil, nil
		}
		svc.instantQuery = func(context.Context, string, time.Time) ([]promquery.Sample, error) {
			return nil, nil
		}

		got, err := svc.GetClusterDashboard(context.Background(), 14, "1h", nil)
		if err != nil {
			t.Fatalf("GetClusterDashboard: %v", err)
		}
		if src.listRuntimePodsCalled[14] != 1 {
			t.Fatalf("expected ListK8sRuntimePods called once for cluster 14, got %d", src.listRuntimePodsCalled[14])
		}
		if len(got.Nodes) != 2 {
			t.Fatalf("expected 2 fallback pod rows, got %+v", got.Nodes)
		}
		if got.Nodes[0].Status != "running" || !got.Nodes[0].AgentOnline {
			t.Fatalf("unexpected master pod row: %+v", got.Nodes[0])
		}
		if got.Nodes[1].Status != "error" || got.Nodes[1].AgentOnline {
			t.Fatalf("unexpected unhealthy worker pod row: %+v", got.Nodes[1])
		}
	})
}

func TestClusterDashboard_excludesAppTemplatesAndDrillsDownEphemeralInstance(t *testing.T) {
	withPrometheus(t, false)
	hostID := uint(15)
	bmCluster := &cluster.Cluster{ID: 1, Name: "bm-prod", Version: "3.1.0", InfraType: ""}
	sessCluster := &cluster.Cluster{ID: 14, Name: "k8s-sess", Version: "3.1.0", InfraType: string(infra.TypeK8sSession), K8sHostID: &hostID}
	appTpl := &cluster.Cluster{ID: 18, Name: "app-tpl", Version: "3.1.0", InfraType: string(infra.TypeK8sAppTemplate), K8sHostID: &hostID}
	appInst := &cluster.Cluster{ID: 17, Name: "app-inst-17", Version: "3.1.0", InfraType: string(infra.TypeK8sAppInstance), AutoRegistered: true, K8sHostID: &hostID}

	src := &fakeK8sClusterSource{
		clusters: []*cluster.Cluster{bmCluster, sessCluster, appTpl},
		byID: map[uint]*cluster.Cluster{
			1:  bmCluster,
			14: sessCluster,
			17: appInst,
			18: appTpl,
		},
		nodes: map[uint][]*cluster.NodeInfo{
			1: {{ID: 101, HostIP: "10.0.0.1", HazelcastPort: 5801, Role: cluster.NodeRoleMasterWorker, Status: cluster.NodeStatusRunning, IsOnline: true}},
		},
		pods: map[uint][]*k8s.PodInfo{
			14: {{Name: "sess-master-0", Role: "master", PodIP: "10.244.0.10", Ready: true, Phase: "Running"}},
			17: {
				{Name: "app-17-master-0", Role: "master", PodIP: "10.244.1.10", Ready: false, Phase: "Failed"},
				{Name: "app-17-worker-0", Role: "worker", PodIP: "10.244.1.11", Ready: false, Phase: "Succeeded"},
			},
		},
	}

	svc := NewClusterDashboardService(
		fakeSingleClusterHealth{items: []*monitoring.ClusterHealthItem{
			{ClusterID: 1, HealthStatus: "healthy", TotalNodes: 1, OnlineNodes: 1},
			{ClusterID: 14, HealthStatus: "healthy", TotalNodes: 1, OnlineNodes: 1},
		}},
		src,
		fakeRunning{},
	)
	svc.now = func() time.Time { return time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC) }

	all, err := svc.GetClusterDashboard(context.Background(), 0, "1h", nil)
	if err != nil {
		t.Fatalf("GetClusterDashboard(0): %v", err)
	}
	if len(all.Clusters) != 2 {
		t.Fatalf("expected only 2 persistent clusters, got %+v", all.Clusters)
	}
	if all.Clusters[0].ID != 1 || all.Clusters[0].InfraType != string(infra.TypeBareMetal) {
		t.Fatalf("unexpected bare-metal card: %+v", all.Clusters[0])
	}
	if all.Clusters[1].ID != 14 || all.Clusters[1].InfraType != string(infra.TypeK8sSession) {
		t.Fatalf("unexpected k8s session card: %+v", all.Clusters[1])
	}
	if len(all.Nodes) != 2 {
		t.Fatalf("expected 2 nodes from persistent clusters only, got %+v", all.Nodes)
	}

	instView, err := svc.GetClusterDashboard(context.Background(), 17, "1h", nil)
	if err != nil {
		t.Fatalf("GetClusterDashboard(17): %v", err)
	}
	if len(instView.Clusters) != 2 {
		t.Fatalf("card list should still keep persistent clusters only, got %+v", instView.Clusters)
	}
	if src.listRuntimePodsCalled[17] != 1 {
		t.Fatalf("expected ListK8sRuntimePods called for ephemeral app instance 17, got %d", src.listRuntimePodsCalled[17])
	}
	if len(instView.Nodes) != 2 || instView.Nodes[0].Instance != "app-17-master-0" || instView.Nodes[0].Status != "error" || instView.Nodes[1].Status != "stopped" {
		t.Fatalf("unexpected ephemeral app instance nodes: %+v", instView.Nodes)
	}

	tplView, err := svc.GetClusterDashboard(context.Background(), 18, "1h", nil)
	if err != nil {
		t.Fatalf("GetClusterDashboard(18): %v", err)
	}
	if len(tplView.Nodes) != 0 {
		t.Fatalf("expected empty nodes for app template 18, got %+v", tplView.Nodes)
	}
}

func TestClusterDetail_schedMembersReferenceUsesStatusTotalNodesAndCapabilities(t *testing.T) {
	withPrometheus(t, true)
	src := &fakeK8sClusterSource{
		clusters: []*cluster.Cluster{
			{ID: 14, Name: "e2e-sess", InfraType: string(infra.TypeK8sSession)},
			{ID: 18, Name: "app-tpl", InfraType: string(infra.TypeK8sAppTemplate)},
		},
		statuses: map[uint]*cluster.ClusterStatusInfo{
			14: {ClusterID: 14, TotalNodes: 3, OnlineNodes: 3},
			18: {ClusterID: 18, TotalNodes: 0, OnlineNodes: 0},
		},
	}
	svc := NewClusterDashboardService(fakeSingleClusterHealth{}, src, fakeRunning{})
	svc.now = func() time.Time { return time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC) }
	svc.rangeQuery = func(context.Context, string, time.Time, time.Time, int) ([]promquery.Series, error) {
		return []promquery.Series{series("cluster_id", "14", [2]float64{1000, 3})}, nil
	}

	got, err := svc.GetClusterDetail(context.Background(), 14, "1h", nil, "sched")
	if err != nil {
		t.Fatalf("GetClusterDetail(14): %v", err)
	}
	var members *DetailPanel
	for i := range got.Panels {
		if got.Panels[i].Key == "members" {
			members = &got.Panels[i]
		}
	}
	if members == nil || members.Reference == nil || *members.Reference != 3 {
		t.Fatalf("expected members reference=3 from status.TotalNodes, got %+v", members)
	}

	tplDetail, err := svc.GetClusterDetail(context.Background(), 18, "1h", nil, "sched")
	if err != nil {
		t.Fatalf("GetClusterDetail(18): %v", err)
	}
	for i := range tplDetail.Panels {
		if tplDetail.Panels[i].Key == "members" && tplDetail.Panels[i].Reference != nil {
			t.Fatalf("expected nil members reference for app template 18, got %+v", *tplDetail.Panels[i].Reference)
		}
	}
}

type fakeK8sHostInventory struct{}

func (fakeK8sHostInventory) List(context.Context, *host.HostFilter) ([]*host.Host, int64, error) {
	now := time.Now().UTC()
	return []*host.Host{
		{ID: 1, Name: "bm-1", IPAddress: "10.0.0.1", HostType: host.HostTypeBareMetal, AgentID: "agent-1", AgentStatus: host.AgentStatusInstalled, Status: host.HostStatusConnected, LastHeartbeat: &now},
		{ID: 15, Name: "k8s-prod", HostType: host.HostTypeKubernetes, Status: host.HostStatusConnected, K8sAPIURL: "https://10.0.0.15:6443", AgentStatus: host.AgentStatusNotInstalled},
	}, 2, nil
}

func TestHostDashboard_planAOnlyReturnsBareMetalHosts(t *testing.T) {
	withPrometheus(t, false)
	hostID := uint(15)
	src := &fakeK8sClusterSource{
		clusters: []*cluster.Cluster{
			{
				ID:        1,
				Name:      "bm-cluster",
				InfraType: string(infra.TypeBareMetal),
			},
			{
				ID:        14,
				Name:      "e2e-sess",
				InfraType: string(infra.TypeK8sSession),
				K8sHostID: &hostID,
			},
			{
				ID:        18,
				Name:      "app-tpl",
				InfraType: string(infra.TypeK8sAppTemplate),
				K8sHostID: &hostID,
			},
		},
		nodes: map[uint][]*cluster.NodeInfo{
			1: {{ID: 10, HostID: 1}},
		},
	}
	svc := NewHostDashboardService(fakeK8sHostInventory{}, src)
	svc.now = func() time.Time { return time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC) }

	all, err := svc.GetHostDashboard(context.Background(), 0, "1h", nil)
	if err != nil {
		t.Fatalf("GetHostDashboard(0): %v", err)
	}
	if len(all.Hosts) != 2 || all.Hosts[0].ID != 1 || all.Hosts[1].ID != 15 || all.Hosts[1].HostType != string(host.HostTypeKubernetes) {
		t.Fatalf("expected bare-metal host 1 and kubernetes host 15, got %+v", all.Hosts)
	}

	bmScoped, err := svc.GetHostDashboard(context.Background(), 1, "1h", nil)
	if err != nil {
		t.Fatalf("GetHostDashboard(1): %v", err)
	}
	if len(bmScoped.Hosts) != 1 || bmScoped.Hosts[0].ID != 1 {
		t.Fatalf("expected bare-metal host 1 for cluster 1, got %+v", bmScoped.Hosts)
	}

	for _, k8sClusterID := range []uint{14, 18} {
		got, err := svc.GetHostDashboard(context.Background(), k8sClusterID, "1h", nil)
		if err != nil {
			t.Fatalf("GetHostDashboard(%d): %v", k8sClusterID, err)
		}
		if len(got.Hosts) != 1 || got.Hosts[0].ID != 15 || got.Hosts[0].HostType != string(host.HostTypeKubernetes) {
			t.Fatalf("expected kubernetes host 15 for k8s cluster %d, got %+v", k8sClusterID, got.Hosts)
		}
	}
}

type fakeAppTemplateJobSource struct {
	templateClusterID uint
	lastCalendarID    uint
	lastAnnotationID  uint
}

func (f *fakeAppTemplateJobSource) DescribeJobsForDashboard(_ context.Context, _ executionapp.Actor, ids []uint) (map[uint]syncapp.JobBrief, error) {
	out := map[uint]syncapp.JobBrief{}
	for _, id := range ids {
		if id == 26 {
			out[id] = syncapp.JobBrief{
				ID:        26,
				TaskID:    88,
				ClusterID: f.templateClusterID,
				Name:      "k8s-app-batch-job",
				Sources:   []string{"FakeSource"},
				Sinks:     []string{"Console"},
				Viewable:  true,
			}
		}
	}
	return out, nil
}

func (f *fakeAppTemplateJobSource) JobRunCalendar(_ context.Context, clusterID uint, weeks int, _ time.Time) (*syncapp.JobCalendar, error) {
	f.lastCalendarID = clusterID
	return &syncapp.JobCalendar{Weeks: weeks, EndDate: "2026-11-28"}, nil
}

func (f *fakeAppTemplateJobSource) JobAnnotationsBetween(_ context.Context, _ executionapp.Actor, clusterID uint, _, _ time.Time) ([]syncapp.JobAnnotation, error) {
	f.lastAnnotationID = clusterID
	return []syncapp.JobAnnotation{{TsMs: 1000, Kind: "job_failed", Title: "k8s-app-failed", JobID: 23, TaskID: 87, Viewable: true}}, nil
}

func TestJobAndVolumeDashboard_preserveK8sAppTemplateJobs(t *testing.T) {
	withPrometheus(t, true)
	const appTplID = uint(18)

	jobSource := &fakeAppTemplateJobSource{templateClusterID: appTplID}
	var jobQueries []string
	jobSvc := NewJobDashboardService(jobSource)
	jobSvc.now = func() time.Time { return time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC) }
	jobSvc.rangeQuery = func(_ context.Context, q string, _, _ time.Time, _ int) ([]promquery.Series, error) {
		recordQuery(&jobQueries, q)
		return []promquery.Series{{Metric: map[string]string{}, Points: [][2]float64{{1000, 12}}}}, nil
	}
	jobSvc.instantQuery = func(_ context.Context, q string, _ time.Time) ([]promquery.Sample, error) {
		recordQuery(&jobQueries, q)
		if strings.Contains(q, "increase(stx_job_sink_write_rows_total") {
			return []promquery.Sample{{Metric: map[string]string{"job_id": "26"}, Value: 3600}}, nil
		}
		return nil, nil
	}

	gotJobs, err := jobSvc.GetJobDashboard(context.Background(), executionapp.Actor{UserID: 1, IsAdmin: true}, appTplID, "1h", nil, 16)
	if err != nil {
		t.Fatalf("GetJobDashboard(appTplID): %v", err)
	}
	if jobSource.lastCalendarID != appTplID || jobSource.lastAnnotationID != appTplID {
		t.Fatalf("expected job calendar & annotations scoped to app template %d, got cal=%d ann=%d", appTplID, jobSource.lastCalendarID, jobSource.lastAnnotationID)
	}
	if len(gotJobs.TopWrite) != 1 || gotJobs.TopWrite[0].JobID != 26 || gotJobs.TopWrite[0].ClusterID != appTplID {
		t.Fatalf("expected k8s app template job in top_write, got %+v", gotJobs.TopWrite)
	}
	if len(gotJobs.Annotations) != 1 || gotJobs.Annotations[0].JobID != 23 {
		t.Fatalf("expected failed k8s app template job annotation preserved, got %+v", gotJobs.Annotations)
	}
	if len(gotJobs.Throughput) != 4 || len(gotJobs.Throughput[0].Points) != 1 {
		t.Fatalf("expected throughput curves for k8s app template jobs, got %+v", gotJobs.Throughput)
	}
	for _, q := range jobQueries {
		if !strings.Contains(q, `cluster_id="18"`) {
			t.Fatalf("expected job query scoped to app template cluster_id=18, got %s", q)
		}
	}

	clusterSource := &fakeK8sClusterSource{
		clusters: []*cluster.Cluster{
			{ID: appTplID, Name: "cli-e2e-app-h14", InfraType: string(infra.TypeK8sAppTemplate)},
		},
	}
	volSvc := NewVolumeService(nil, clusterSource)
	volSvc.now = func() time.Time { return time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC) }
	volSvc.oldestSample = func() (time.Time, bool) { return time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), true }
	volSvc.instantQuery = func(_ context.Context, _ string, _ time.Time) ([]promquery.Sample, error) {
		return []promquery.Sample{{Metric: map[string]string{"cluster_id": "18"}, Value: 500}}, nil
	}
	volSvc.rangeQuery = func(_ context.Context, _ string, start, end time.Time, _ int) ([]promquery.Series, error) {
		return []promquery.Series{{Metric: map[string]string{"cluster_id": "18"}, Points: [][2]float64{{float64(end.UnixMilli()), 500}}}}, nil
	}

	gotVol, err := volSvc.GetVolume(context.Background(), executionapp.Actor{UserID: 1, IsAdmin: true}, appTplID, "1h", nil, "quarter_hour", "cluster")
	if err != nil {
		t.Fatalf("GetVolume(appTplID): %v", err)
	}
	if gotVol.Totals == nil || gotVol.Totals.Window.WriteRows != 500 || gotVol.Totals.Window.ReadRows != 500 {
		t.Fatalf("expected k8s app template volume totals preserved, got %+v", gotVol.Totals)
	}
	if gotVol.Groups["18"] != "cli-e2e-app-h14" {
		t.Fatalf("expected app template cluster name resolved in volume split=cluster, got %+v", gotVol.Groups)
	}
}
