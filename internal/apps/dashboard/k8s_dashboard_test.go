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
	"github.com/LeonYoah/stx/internal/apps/host"
	"github.com/LeonYoah/stx/internal/apps/monitoring"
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
	bmCluster := &cluster.Cluster{
		Name:           "bm-cluster",
		DeploymentMode: cluster.DeploymentModeHybrid,
		Version:        "3.1.0",
		Status:         cluster.ClusterStatusRunning,
	}
	for _, c := range []*cluster.Cluster{bmCluster, k8sCluster, appTemplate} {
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
	if stats.RunningClusters != 2 || stats.TotalNodes != 3 || stats.RunningNodes != 3 {
		t.Fatalf("unexpected overview stats: %+v", stats)
	}

	summaries, err := svc.GetClusterSummaries(ctx, 10)
	if err != nil {
		t.Fatalf("GetClusterSummaries: %v", err)
	}
	byID := map[uint]*ClusterSummary{}
	for _, s := range summaries {
		byID[s.ID] = s
	}
	k8sSummary := byID[k8sCluster.ID]
	if k8sSummary == nil || k8sSummary.Status != "running" || k8sSummary.TotalNodes != 2 || k8sSummary.OnlineNodes != 2 || k8sSummary.MasterNodes != 1 || k8sSummary.WorkerNodes != 1 {
		t.Fatalf("unexpected k8s summary: %+v", k8sSummary)
	}
	if byID[appTemplate.ID] == nil || byID[appTemplate.ID].Status == "unhealthy" {
		t.Fatalf("app template must not be marked unhealthy: %+v", byID[appTemplate.ID])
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
		if s.ID == k8sCluster.ID && (s.Status != "running" || s.TotalNodes != 2 || s.OnlineNodes != 2) {
			t.Fatalf("fallback k8s summary should remain healthy: %+v", s)
		}
	}
}

type fakeK8sClusterSource struct {
	clusters []*cluster.Cluster
	statuses map[uint]*cluster.ClusterStatusInfo
	pods     map[uint][]*k8s.PodInfo
}

func (f *fakeK8sClusterSource) List(context.Context, *cluster.ClusterFilter) ([]*cluster.Cluster, int64, error) {
	return f.clusters, int64(len(f.clusters)), nil
}

func (f *fakeK8sClusterSource) Get(_ context.Context, id uint) (*cluster.Cluster, error) {
	for _, c := range f.clusters {
		if c.ID == id {
			return c, nil
		}
	}
	return nil, cluster.ErrClusterNotFound
}

func (f *fakeK8sClusterSource) GetNodes(context.Context, uint) ([]*cluster.NodeInfo, error) {
	return []*cluster.NodeInfo{}, nil
}

func (f *fakeK8sClusterSource) GetStatus(_ context.Context, clusterID uint) (*cluster.ClusterStatusInfo, error) {
	if st, ok := f.statuses[clusterID]; ok {
		return st, nil
	}
	return nil, cluster.ErrClusterNotFound
}

func (f *fakeK8sClusterSource) GetK8sPods(_ context.Context, c *cluster.Cluster) ([]*k8s.PodInfo, error) {
	return f.pods[c.ID], nil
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

	t.Run("falls back to GetK8sPods when statusInfo.Nodes is empty", func(t *testing.T) {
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

func TestClusterDetail_schedMembersReferenceUsesStatusTotalNodes(t *testing.T) {
	withPrometheus(t, true)
	src := &fakeK8sClusterSource{
		clusters: []*cluster.Cluster{{ID: 14, Name: "e2e-sess", InfraType: string(infra.TypeK8sSession)}},
		statuses: map[uint]*cluster.ClusterStatusInfo{
			14: {ClusterID: 14, TotalNodes: 3, OnlineNodes: 3},
		},
	}
	svc := NewClusterDashboardService(fakeSingleClusterHealth{}, src, fakeRunning{})
	svc.now = func() time.Time { return time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC) }
	svc.rangeQuery = func(context.Context, string, time.Time, time.Time, int) ([]promquery.Series, error) {
		return []promquery.Series{series("cluster_id", "14", [2]float64{1000, 3})}, nil
	}

	got, err := svc.GetClusterDetail(context.Background(), 14, "1h", nil, "sched")
	if err != nil {
		t.Fatalf("GetClusterDetail: %v", err)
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
}

type fakeK8sHostInventory struct{}

func (fakeK8sHostInventory) List(context.Context, *host.HostFilter) ([]*host.Host, int64, error) {
	now := time.Now().UTC()
	return []*host.Host{
		{ID: 1, Name: "bm-1", IPAddress: "10.0.0.1", HostType: host.HostTypeBareMetal, AgentID: "agent-1", AgentStatus: host.AgentStatusInstalled, Status: host.HostStatusConnected, LastHeartbeat: &now},
		{ID: 15, Name: "k8s-prod", HostType: host.HostTypeKubernetes, Status: host.HostStatusConnected, K8sAPIURL: "https://10.0.0.15:6443", AgentStatus: host.AgentStatusNotInstalled},
	}, 2, nil
}

func TestHostDashboard_k8sClusterFilterAndEntryFields(t *testing.T) {
	withPrometheus(t, false)
	hostID := uint(15)
	src := &fakeK8sClusterSource{
		clusters: []*cluster.Cluster{
			{
				ID:        14,
				Name:      "e2e-sess",
				InfraType: string(infra.TypeK8sSession),
				K8sHostID: &hostID,
			},
		},
	}
	svc := NewHostDashboardService(fakeK8sHostInventory{}, src)
	svc.now = func() time.Time { return time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC) }

	got, err := svc.GetHostDashboard(context.Background(), 14, "1h", nil)
	if err != nil {
		t.Fatalf("GetHostDashboard: %v", err)
	}
	if len(got.Hosts) != 1 {
		t.Fatalf("expected k8s host 15 for cluster_id=14, got %+v", got.Hosts)
	}
	entry := got.Hosts[0]
	if entry.ID != 15 || entry.HostType != "kubernetes" || entry.Status != "connected" || !entry.IsOnline || entry.K8sAPIURL != "https://10.0.0.15:6443" || entry.MetricsSupported {
		t.Fatalf("unexpected k8s HomeHostEntry: %+v", entry)
	}
}
