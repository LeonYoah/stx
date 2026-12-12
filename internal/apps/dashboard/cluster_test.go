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
	"errors"
	"strings"
	gosync "sync"
	"testing"
	"time"

	"github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/apps/monitoring"
	"github.com/LeonYoah/stx/internal/config"
	"github.com/LeonYoah/stx/internal/pkg/embedts"
	"github.com/LeonYoah/stx/internal/pkg/promquery"
)

type fakeClusterNodes struct{}

func (fakeClusterNodes) List(context.Context, *cluster.ClusterFilter) ([]*cluster.Cluster, int64, error) {
	return []*cluster.Cluster{{ID: 2, Name: "b", Version: "3.0.0"}, {ID: 1, Name: "a", Version: "3.0.0"}}, 2, nil
}

func (fakeClusterNodes) GetNodes(_ context.Context, clusterID uint) ([]*cluster.NodeInfo, error) {
	if clusterID == 1 {
		return []*cluster.NodeInfo{
			{ID: 11, HostIP: "10.0.0.1", HazelcastPort: 5801, Role: cluster.NodeRoleMaster, Status: "running", IsOnline: true},
			{ID: 12, HostIP: "10.0.0.2", HazelcastPort: 5801, Role: cluster.NodeRoleWorker, Status: "running", IsOnline: true},
		}, nil
	}
	return []*cluster.NodeInfo{{ID: 21, HostIP: "10.0.1.1", HazelcastPort: 5802, Role: cluster.NodeRoleMasterWorker, IsOnline: false}}, nil
}

type fakeHealth struct{}

func fakeHealthItems() []*monitoring.ClusterHealthItem {
	return []*monitoring.ClusterHealthItem{
		{ClusterID: 1, HealthStatus: "healthy", TotalNodes: 2, OnlineNodes: 2},
		{ClusterID: 2, HealthStatus: "unhealthy", TotalNodes: 1, ActiveAlerts: 2, CriticalAlerts: 1},
	}
}

func (fakeHealth) GetClustersHealthFor(_ context.Context, clusterID uint) (*monitoring.ClusterHealthData, error) {
	items := fakeHealthItems()
	if clusterID == 0 {
		return &monitoring.ClusterHealthData{Clusters: items}, nil
	}
	filtered := make([]*monitoring.ClusterHealthItem, 0, 1)
	for _, item := range items {
		if item != nil && item.ClusterID == clusterID {
			filtered = append(filtered, item)
		}
	}
	return &monitoring.ClusterHealthData{Clusters: filtered}, nil
}

type fakeRunning struct{}

func (fakeRunning) RunningJobCountsByCluster(context.Context) (map[uint]int64, error) {
	return map[uint]int64{1: 3}, nil
}

// withPrometheus 打开 observability.enabled；内嵌化后「Prometheus 可用」等价于 embedts 就绪，
// enabled=true 时起一份空 tsdb（用例注入的 rangeQuery/instantQuery 假实现不依赖其中数据）。
// withPrometheus flips observability.enabled; after the embedding, "Prometheus available" means
// embedts is ready, so enabled=true starts an empty tsdb (the injected rangeQuery/instantQuery
// fakes never touch its data anyway).
func withPrometheus(t *testing.T, enabled bool) {
	t.Helper()
	oldEnabled := config.Config.Observability.Enabled
	// t.TempDir 必须先建：它的删除清理在调用时就注册，而 t.Cleanup 是后进先出——
	// 若 Close 的清理先注册，结束时会先删 chunks_head 再关库，Head.Close 的
	// mmapHeadChunks 就会写进已删目录直接 panic。
	// t.TempDir must come first: its removal cleanup registers at call time and
	// cleanups run LIFO — registering Close first would delete chunks_head before
	// the db closes, and Head.Close's mmapHeadChunks then writes into a missing dir.
	dir := t.TempDir()
	t.Cleanup(func() {
		config.Config.Observability.Enabled = oldEnabled
		_ = embedts.Close()
	})
	config.Config.Observability.Enabled = enabled
	_ = embedts.Close()
	if enabled {
		if err := embedts.Start(context.Background(), embedts.Options{Dir: dir}); err != nil {
			t.Fatalf("start embedded tsdb: %v", err)
		}
	}
}

func series(label, value string, points ...[2]float64) promquery.Series {
	return promquery.Series{Metric: map[string]string{label: value}, Points: points}
}

func sample(value float64, labels ...string) promquery.Sample {
	metric := map[string]string{}
	for i := 0; i+1 < len(labels); i += 2 {
		metric[labels[i]] = labels[i+1]
	}
	return promquery.Sample{Metric: metric, Value: value}
}

// queryMu 保护假查询函数里的记录切片：大盘查询是并发执行的。
// queryMu guards the recorded query slice in the fakes: dashboard queries run concurrently.
var queryMu gosync.Mutex

func recordQuery(queries *[]string, q string) {
	queryMu.Lock()
	defer queryMu.Unlock()
	*queries = append(*queries, q)
}

func newTestClusterService(queries *[]string) *ClusterDashboardService {
	svc := NewClusterDashboardService(fakeHealth{}, fakeClusterNodes{}, fakeRunning{})
	svc.now = func() time.Time { return time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC) }
	svc.rangeQuery = func(_ context.Context, q string, _, _ time.Time, _ int) ([]promquery.Series, error) {
		recordQuery(queries, q)
		switch {
		case strings.Contains(q, "min_over_time(up{"):
			return []promquery.Series{
				series("instance", "10.0.0.1:5801", [2]float64{1000, 1}, [2]float64{2000, 1}),
				series("instance", "10.0.0.2:5801", [2]float64{1000, 0}, [2]float64{2000, 1}),
			}, nil
		case strings.Contains(q, "node_state"):
			return []promquery.Series{series("instance", "10.0.0.1:5801", [2]float64{1000, 1}, [2]float64{2000, 0})}, nil
		case strings.Contains(q, "job_count"):
			return []promquery.Series{series("type", "running", [2]float64{1000, 3})}, nil
		case strings.Contains(q, "jvm_gc_collection"):
			return nil, errors.New("boom")
		}
		return []promquery.Series{series("instance", "10.0.0.1:5801", [2]float64{1000, 42})}, nil
	}
	svc.instantQuery = func(_ context.Context, q string, _ time.Time) ([]promquery.Sample, error) {
		recordQuery(queries, q)
		switch {
		case strings.Contains(q, "max by (cluster_id, instance) (up{"):
			return []promquery.Sample{sample(1, "instance", "10.0.0.1:5801", "cluster_id", "1"), sample(0, "instance", "10.0.0.2:5801", "cluster_id", "1"), sample(0, "instance", "10.0.1.1:5802", "cluster_id", "2")}, nil
		case strings.Contains(q, "cluster_info"):
			// 每个节点都上报同一条 master 标签，和 SeaTunnel ClusterMetricExports 一致。
			// Every node reports the same master label, matching SeaTunnel ClusterMetricExports.
			return []promquery.Sample{
				sample(1, "master", "10.0.0.1:5801", "instance", "10.0.0.1:5801", "cluster_id", "1"),
				sample(1, "master", "10.0.0.1:5801", "instance", "10.0.0.2:5801", "cluster_id", "1"),
				sample(1, "master", "10.0.1.1:5802", "instance", "10.0.1.1:5802", "cluster_id", "2"),
			}, nil
		case strings.Contains(q, "isClusterSafe"):
			return []promquery.Sample{sample(1, "cluster_id", "1")}, nil
		case strings.Contains(q, "jvm_memory_bytes_used"):
			return []promquery.Sample{sample(71.5, "instance", "10.0.0.1:5801", "cluster_id", "1"), sample(40, "instance", "10.0.0.2:5801", "cluster_id", "1"), sample(55, "instance", "10.0.1.1:5802", "cluster_id", "2")}, nil
		case strings.Contains(q, "jvm_threads_deadlocked"):
			return []promquery.Sample{sample(0)}, nil
		}
		return nil, nil
	}
	return svc
}

func TestScrapeInstanceMatchesMaster(t *testing.T) {
	cases := []struct {
		name      string
		instance  string
		master    string
		portCount map[string]int
		want      bool
	}{
		{name: "exact IP:port", instance: "10.0.0.1:5801", master: "10.0.0.1:5801", want: true},
		{name: "worker different IP same port", instance: "10.0.0.2:5801", master: "10.0.0.1:5801", portCount: map[string]int{"5801": 3}, want: false},
		{name: "IPv4-mapped same host", instance: "10.0.0.1:5801", master: "[::ffff:10.0.0.1]:5801", want: true},
		{name: "single-node loopback", instance: "10.0.0.1:5801", master: "127.0.0.1:5801", portCount: map[string]int{"5801": 1}, want: true},
		{name: "shared-port loopback is not unique", instance: "10.0.0.1:5801", master: "127.0.0.1:5801", portCount: map[string]int{"5801": 2}, want: false},
		{name: "loopback worker still not unique", instance: "10.0.0.2:5801", master: "127.0.0.1:5801", portCount: map[string]int{"5801": 2}, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := scrapeInstanceMatchesMaster(tc.instance, tc.master, tc.portCount); got != tc.want {
				t.Fatalf("got %v want %v", got, tc.want)
			}
		})
	}
}

func TestClusterDashboardMatchesLoopbackMaster(t *testing.T) {
	withPrometheus(t, true)
	var queries []string
	svc := newTestClusterService(&queries)
	svc.instantQuery = func(_ context.Context, q string, _ time.Time) ([]promquery.Sample, error) {
		recordQuery(&queries, q)
		if strings.Contains(q, "cluster_info") {
			// 单节点安装：每个（仅一个）节点上报回环 master。
			// Single-node install: the only node reports a loopback master.
			return []promquery.Sample{
				sample(1, "master", "127.0.0.1:5802", "instance", "10.0.1.1:5802", "cluster_id", "2"),
			}, nil
		}
		return newTestClusterService(&queries).instantQuery(context.Background(), q, time.Time{})
	}
	got, err := svc.GetClusterDashboard(context.Background(), 2, "1h", nil)
	if err != nil {
		t.Fatalf("dashboard: %v", err)
	}
	if len(got.Nodes) != 1 || got.Nodes[0].Instance != "10.0.1.1:5802" {
		t.Fatalf("nodes = %+v", got.Nodes)
	}
	if got.Nodes[0].Master == nil || !*got.Nodes[0].Master {
		t.Fatalf("single-node loopback master must match, got %+v", got.Nodes[0])
	}
}

func TestClusterDashboardEveryNodeReportsSameMaster(t *testing.T) {
	withPrometheus(t, true)
	var queries []string
	svc := NewClusterDashboardService(fakeHealth{}, threeNodeCluster{}, fakeRunning{})
	svc.now = func() time.Time { return time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC) }
	svc.rangeQuery = func(_ context.Context, q string, _, _ time.Time, _ int) ([]promquery.Series, error) {
		recordQuery(&queries, q)
		return nil, nil
	}
	svc.instantQuery = func(_ context.Context, q string, _ time.Time) ([]promquery.Sample, error) {
		recordQuery(&queries, q)
		if strings.Contains(q, "cluster_info") {
			return []promquery.Sample{
				sample(1, "master", "10.0.0.1:5801", "instance", "10.0.0.1:5801", "cluster_id", "1"),
				sample(1, "master", "10.0.0.1:5801", "instance", "10.0.0.2:5801", "cluster_id", "1"),
				sample(1, "master", "10.0.0.1:5801", "instance", "10.0.0.3:5801", "cluster_id", "1"),
			}, nil
		}
		return nil, nil
	}
	got, err := svc.GetClusterDashboard(context.Background(), 1, "1h", nil)
	if err != nil {
		t.Fatalf("dashboard: %v", err)
	}
	if len(got.Nodes) != 3 {
		t.Fatalf("nodes = %+v", got.Nodes)
	}
	marked := 0
	for i := range got.Nodes {
		row := &got.Nodes[i]
		if row.Master == nil {
			t.Fatalf("node %s missing master flag: %+v", row.Instance, row)
		}
		if *row.Master {
			marked++
			if row.Instance != "10.0.0.1:5801" {
				t.Fatalf("only 10.0.0.1:5801 should be master, got %s", row.Instance)
			}
		}
	}
	if marked != 1 {
		t.Fatalf("want exactly 1 master, got %d in %+v", marked, got.Nodes)
	}
}

type threeNodeCluster struct{}

func (threeNodeCluster) List(context.Context, *cluster.ClusterFilter) ([]*cluster.Cluster, int64, error) {
	return []*cluster.Cluster{{ID: 1, Name: "prod", Version: "3.0.0"}}, 1, nil
}

func (threeNodeCluster) GetNodes(_ context.Context, clusterID uint) ([]*cluster.NodeInfo, error) {
	if clusterID != 1 {
		return nil, nil
	}
	return []*cluster.NodeInfo{
		{ID: 11, HostIP: "10.0.0.1", HazelcastPort: 5801, Role: cluster.NodeRoleMaster, Status: "running", IsOnline: true},
		{ID: 12, HostIP: "10.0.0.2", HazelcastPort: 5801, Role: cluster.NodeRoleWorker, Status: "running", IsOnline: true},
		{ID: 13, HostIP: "10.0.0.3", HazelcastPort: 5801, Role: cluster.NodeRoleWorker, Status: "running", IsOnline: true},
	}, nil
}

type twoLoopbackSingletons struct{}

func (twoLoopbackSingletons) List(context.Context, *cluster.ClusterFilter) ([]*cluster.Cluster, int64, error) {
	return []*cluster.Cluster{
		{ID: 1, Name: "a", Version: "3.0.0"},
		{ID: 2, Name: "b", Version: "3.0.0"},
	}, 2, nil
}

func (twoLoopbackSingletons) GetNodes(_ context.Context, clusterID uint) ([]*cluster.NodeInfo, error) {
	if clusterID == 1 {
		return []*cluster.NodeInfo{{ID: 11, HostIP: "10.0.0.1", HazelcastPort: 5801, Role: cluster.NodeRoleMasterWorker, IsOnline: true}}, nil
	}
	return []*cluster.NodeInfo{{ID: 21, HostIP: "10.0.1.1", HazelcastPort: 5801, Role: cluster.NodeRoleMasterWorker, IsOnline: true}}, nil
}

func TestClusterDashboardLoopbackMasterGroupedByCluster(t *testing.T) {
	withPrometheus(t, true)
	svc := NewClusterDashboardService(fakeHealth{}, twoLoopbackSingletons{}, fakeRunning{})
	svc.now = func() time.Time { return time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC) }
	svc.rangeQuery = func(context.Context, string, time.Time, time.Time, int) ([]promquery.Series, error) {
		return nil, nil
	}
	svc.instantQuery = func(_ context.Context, q string, _ time.Time) ([]promquery.Sample, error) {
		if strings.Contains(q, "cluster_info") {
			return []promquery.Sample{
				sample(1, "master", "127.0.0.1:5801", "instance", "10.0.0.1:5801", "cluster_id", "1"),
				sample(1, "master", "127.0.0.1:5801", "instance", "10.0.1.1:5801", "cluster_id", "2"),
			}, nil
		}
		return nil, nil
	}
	got, err := svc.GetClusterDashboard(context.Background(), 0, "1h", nil)
	if err != nil {
		t.Fatalf("dashboard: %v", err)
	}
	if len(got.Nodes) != 2 {
		t.Fatalf("nodes = %+v", got.Nodes)
	}
	for i := range got.Nodes {
		row := &got.Nodes[i]
		if row.Master == nil || !*row.Master {
			t.Fatalf("loopback singleton in cluster %d should be master, got %+v", row.ClusterID, row)
		}
	}
}

func TestClusterDashboardCombinesInventoryAndMetrics(t *testing.T) {
	withPrometheus(t, true)
	var queries []string
	svc := newTestClusterService(&queries)
	got, err := svc.GetClusterDashboard(context.Background(), 0, "1h", nil)
	if err != nil {
		t.Fatalf("dashboard: %v", err)
	}
	if got.Source != "prometheus" || got.StepSeconds != 15 || got.CellSeconds != 75 {
		t.Fatalf("window = %s step %d cell %d, want prometheus / 15 / 75 (1h / 48)", got.Source, got.StepSeconds, got.CellSeconds)
	}
	if len(got.Clusters) != 2 || got.Clusters[0].ID != 1 || got.Clusters[0].RunningJobs != 3 || got.Clusters[1].HealthStatus != "unhealthy" {
		t.Fatalf("clusters = %+v", got.Clusters)
	}
	if got.Clusters[0].MaxHeapPercent == nil || *got.Clusters[0].MaxHeapPercent != 71.5 || *got.Clusters[0].EndpointsDown != 1 {
		t.Fatalf("card metrics = %+v", got.Clusters[0])
	}
	master, worker := got.Nodes[0], got.Nodes[1]
	if master.Instance != "10.0.0.1:5801" || master.Master == nil || !*master.Master || *master.ScrapeUp != true {
		t.Fatalf("master row = %+v", master)
	}
	if worker.Master == nil || *worker.Master || *worker.ScrapeUp != false || *worker.HeapPercent != 40 {
		t.Fatalf("worker row = %+v", worker)
	}
	// 抓取正常但 node_state=0 也算不可用；没有 node_state 时只看 up。
	// Up but node_state=0 still counts as unavailable; without node_state only up matters.
	avail := map[string][][2]float64{}
	for _, item := range got.Series {
		if item.Key == "availability" {
			avail[item.Label] = item.Points
		}
	}
	if avail["10.0.0.1:5801"][1][1] != 0 || avail["10.0.0.1:5801"][0][1] != 1 || avail["10.0.0.2:5801"][0][1] != 0 || avail["10.0.0.2:5801"][1][1] != 1 {
		t.Fatalf("availability = %v", avail)
	}
	if got.Signals == nil || got.Signals.ClustersSafe != 1 || got.Signals.EndpointsDown != 2 || *got.Signals.DeadlockedThreads != 0 {
		t.Fatalf("signals = %+v", got.Signals)
	}
	if len(got.PartialErrors) != 1 || got.PartialErrors[0] != "gc" {
		t.Fatalf("partial errors = %v, want only gc", got.PartialErrors)
	}
	sawClusterInfo := false
	for _, q := range queries {
		if strings.Contains(q, "seatunnel:") {
			t.Fatalf("query %q depends on a recording rule", q)
		}
		if strings.Contains(q, "cluster_info") {
			sawClusterInfo = true
			if !strings.Contains(q, "max by (cluster_id, master)") || strings.Contains(q, "instance") {
				t.Fatalf("cluster_info query must aggregate by cluster_id, master only: %s", q)
			}
		}
	}
	if !sawClusterInfo {
		t.Fatal("expected a cluster_info query")
	}
}

func TestClusterDashboardCardsKeepOtherClusterHealth(t *testing.T) {
	withPrometheus(t, true)
	var queries []string
	got, err := newTestClusterService(&queries).GetClusterDashboard(context.Background(), 1, "1h", nil)
	if err != nil {
		t.Fatalf("dashboard: %v", err)
	}
	if len(got.Clusters) != 2 {
		t.Fatalf("cards = %+v", got.Clusters)
	}
	if got.Clusters[0].ID != 1 || got.Clusters[0].HealthStatus != "healthy" || got.Clusters[0].NodesOnline != 2 || got.Clusters[0].NodesTotal != 2 {
		t.Fatalf("selected cluster card = %+v", got.Clusters[0])
	}
	if got.Clusters[1].ID != 2 || got.Clusters[1].HealthStatus != "unhealthy" || got.Clusters[1].ActiveAlerts != 2 || got.Clusters[1].CriticalAlerts != 1 {
		t.Fatalf("other cluster card must keep health while cluster 1 is selected, got %+v", got.Clusters[1])
	}
}

func TestClusterDashboardScopesToOneCluster(t *testing.T) {
	withPrometheus(t, true)
	var queries []string
	got, err := newTestClusterService(&queries).GetClusterDashboard(context.Background(), 2, "15m", nil)
	if err != nil {
		t.Fatalf("dashboard: %v", err)
	}
	// 卡片仍是全部集群（可切换），节点与查询只含集群 2；卡片指标的两条即时查询不限范围。
	// Cards still list every cluster (switchable); nodes and queries cover only cluster 2, except the two unscoped card
	// instants.
	if len(got.Clusters) != 2 || len(got.Nodes) != 1 || got.Nodes[0].Instance != "10.0.1.1:5802" {
		t.Fatalf("scoped = %+v / %+v", got.Clusters, got.Nodes)
	}
	if got.Clusters[0].HealthStatus != "healthy" || got.Clusters[0].NodesOnline != 2 {
		t.Fatalf("cluster 1 card must keep health while viewing cluster 2: %+v", got.Clusters[0])
	}
	if got.Clusters[0].MaxHeapPercent == nil || *got.Clusters[0].MaxHeapPercent != 71.5 || *got.Clusters[1].MaxHeapPercent != 55 {
		t.Fatalf("card heap must cover every cluster: %+v", got.Clusters)
	}
	unscoped := 0
	for _, q := range queries {
		if !strings.Contains(q, `cluster_id="2"`) {
			unscoped++
		}
	}
	if unscoped != 2 {
		t.Fatalf("unscoped queries = %d, want 2 (up_now, heap_all)", unscoped)
	}
}

func TestClusterDashboardWithoutPrometheus(t *testing.T) {
	withPrometheus(t, false)
	var queries []string
	got, err := newTestClusterService(&queries).GetClusterDashboard(context.Background(), 0, "", nil)
	if err != nil {
		t.Fatalf("dashboard: %v", err)
	}
	if got.Source != "none" || got.Reason != "observability_disabled" || got.Signals != nil || len(got.Series) != 0 || len(queries) != 0 {
		t.Fatalf("no-prometheus dashboard = %+v (queries %d)", got, len(queries))
	}
	if len(got.Clusters) != 2 || len(got.Nodes) != 3 || got.Nodes[0].HeapPercent != nil {
		t.Fatalf("inventory must still load: %+v", got.Nodes)
	}
	if _, err := newTestClusterService(&queries).GetClusterDashboard(context.Background(), 0, "2h", nil); !errors.Is(err, ErrInvalidClusterDashboardQuery) {
		t.Fatalf("bad range err = %v", err)
	}
}

func TestClusterDashboardExposesRawMemoryBytesSeriesAndNodeFields(t *testing.T) {
	withPrometheus(t, true)
	svc := NewClusterDashboardService(fakeHealth{}, fakeClusterNodes{}, fakeRunning{})
	svc.now = func() time.Time { return time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC) }
	svc.rangeQuery = func(_ context.Context, q string, _, _ time.Time, _ int) ([]promquery.Series, error) {
		switch {
		case strings.Contains(q, "100 *") && strings.Contains(q, "jvm_memory_bytes_used"):
			return []promquery.Series{{Metric: map[string]string{"cluster_id": "1", "instance": "10.0.0.1:5801"}, Points: [][2]float64{{1000, 50}}}}, nil
		case strings.Contains(q, "jvm_memory_bytes_used"):
			return []promquery.Series{{Metric: map[string]string{"cluster_id": "1", "instance": "10.0.0.1:5801"}, Points: [][2]float64{{1000, 512 * 1024 * 1024}}}}, nil
		case strings.Contains(q, "jvm_memory_bytes_max"):
			return []promquery.Series{{Metric: map[string]string{"cluster_id": "1", "instance": "10.0.0.1:5801"}, Points: [][2]float64{{1000, 1024 * 1024 * 1024}}}}, nil
		case strings.Contains(q, "100 *") && strings.Contains(q, "stx_k8s_container_memory_working_set_bytes"):
			return []promquery.Series{{Metric: map[string]string{"cluster_id": "1", "instance": "10.0.0.1:5801"}, Points: [][2]float64{{1000, 91}}}}, nil
		case strings.Contains(q, "stx_k8s_container_memory_working_set_bytes"):
			return []promquery.Series{{Metric: map[string]string{"cluster_id": "1", "instance": "10.0.0.1:5801"}, Points: [][2]float64{{1000, 930 * 1024 * 1024}}}}, nil
		case strings.Contains(q, "stx_k8s_container_memory_limit_bytes"):
			return []promquery.Series{{Metric: map[string]string{"cluster_id": "1", "instance": "10.0.0.1:5801"}, Points: [][2]float64{{1000, 1024 * 1024 * 1024}}}}, nil
		}
		return nil, nil
	}
	svc.instantQuery = func(_ context.Context, q string, _ time.Time) ([]promquery.Sample, error) {
		switch {
		case strings.Contains(q, "100 *") && strings.Contains(q, "jvm_memory_bytes_used"):
			return []promquery.Sample{sample(50, "cluster_id", "1", "instance", "10.0.0.1:5801")}, nil
		case strings.Contains(q, "jvm_memory_bytes_used"):
			return []promquery.Sample{sample(512*1024*1024, "cluster_id", "1", "instance", "10.0.0.1:5801")}, nil
		case strings.Contains(q, "jvm_memory_bytes_max"):
			return []promquery.Sample{sample(1024*1024*1024, "cluster_id", "1", "instance", "10.0.0.1:5801")}, nil
		case strings.Contains(q, "stx_k8s_container_memory_working_set_bytes"):
			return []promquery.Sample{sample(930*1024*1024, "cluster_id", "1", "instance", "10.0.0.1:5801")}, nil
		case strings.Contains(q, "stx_k8s_container_memory_limit_bytes"):
			return []promquery.Sample{sample(1024*1024*1024, "cluster_id", "1", "instance", "10.0.0.1:5801")}, nil
		}
		return nil, nil
	}

	got, err := svc.GetClusterDashboard(context.Background(), 1, "1h", nil)
	if err != nil {
		t.Fatalf("dashboard: %v", err)
	}
	if len(got.Nodes) == 0 {
		t.Fatalf("expected nodes in dashboard response")
	}
	node := got.Nodes[0]
	if node.HeapUsedBytes == nil || *node.HeapUsedBytes != 512*1024*1024 {
		t.Fatalf("expected HeapUsedBytes=512MiB, got %v", node.HeapUsedBytes)
	}
	if node.HeapMaxBytes == nil || *node.HeapMaxBytes != 1024*1024*1024 {
		t.Fatalf("expected HeapMaxBytes=1GiB, got %v", node.HeapMaxBytes)
	}
	if node.ContainerMemBytes == nil || *node.ContainerMemBytes != 930*1024*1024 {
		t.Fatalf("expected ContainerMemBytes=930MiB, got %v", node.ContainerMemBytes)
	}
	if node.ContainerMemLimitBytes == nil || *node.ContainerMemLimitBytes != 1024*1024*1024 {
		t.Fatalf("expected ContainerMemLimitBytes=1GiB, got %v", node.ContainerMemLimitBytes)
	}
	seenKeys := map[string]bool{}
	for _, s := range got.Series {
		seenKeys[s.Key] = true
	}
	for _, wantKey := range []string{"heap_used_bytes", "heap_max_bytes", "container_mem_bytes", "container_mem_limit_bytes"} {
		if !seenKeys[wantKey] {
			t.Fatalf("expected series key %q in %+v", wantKey, got.Series)
		}
	}
}
