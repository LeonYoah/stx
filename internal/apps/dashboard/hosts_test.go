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
	"testing"
	"time"

	"github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/apps/host"
	"github.com/LeonYoah/stx/internal/pkg/promquery"
)

type fakeHostInventory struct{}

func (fakeHostInventory) List(context.Context, *host.HostFilter) ([]*host.Host, int64, error) {
	hb := time.Date(2026, 11, 15, 11, 59, 0, 0, time.UTC)
	return []*host.Host{
		{ID: 1, Name: "t1", IPAddress: "10.66.0.2", HostType: host.HostTypeBareMetal, AgentID: "agent-1", AgentStatus: host.AgentStatusInstalled, CPUCores: 4, TotalMemory: 8 << 30, LastHeartbeat: &hb},
		{ID: 2, Name: "t2-no-agent", IPAddress: "10.66.0.3", HostType: host.HostTypeBareMetal, AgentStatus: host.AgentStatusNotInstalled},
		{ID: 3, Name: "k8s-ctrl", HostType: host.HostTypeKubernetes, Status: host.HostStatusConnected, K8sAPIURL: "https://10.66.0.10:6443"},
		{ID: 4, Name: "dock", IPAddress: "10.66.0.9", HostType: host.HostTypeDocker},
	}, 4, nil
}

type fakeHostNodes struct{}

func (fakeHostNodes) GetNodes(_ context.Context, clusterID uint) ([]*cluster.NodeInfo, error) {
	if clusterID == 1 {
		return []*cluster.NodeInfo{{HostID: 1}}, nil
	}
	return []*cluster.NodeInfo{}, nil
}

func newHostDashboardService(queries *[]string) *HostDashboardService {
	svc := NewHostDashboardService(fakeHostInventory{}, fakeHostNodes{})
	svc.now = func() time.Time { return time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC) }
	svc.rangeQuery = func(_ context.Context, q string, _, _ time.Time, _ int) ([]promquery.Series, error) {
		if queries != nil {
			queryMu.Lock()
			*queries = append(*queries, q)
			queryMu.Unlock()
		}
		switch {
		case strings.Contains(q, "fds_allocated"):
			return nil, errors.New("fds query boom")
		case strings.Contains(q, "stx_host_cpu_seconds_total"):
			return []promquery.Series{
				{Metric: map[string]string{"host_id": "1", "mode": "user"}, Points: [][2]float64{{1000, 20}}},
				{Metric: map[string]string{"host_id": "1", "mode": "system"}, Points: [][2]float64{{1000, 10}}},
			}, nil
		case strings.Contains(q, "stx_host_net_"):
			return []promquery.Series{
				{Metric: map[string]string{"host_id": "1", "iface": "eth0"}, Points: [][2]float64{{1000, 1024}}},
			}, nil
		case strings.Contains(q, "stx_k8s_container_cpu_usage_cores"):
			return []promquery.Series{
				{Metric: map[string]string{"host_id": "3", "cluster_name": "k8s-sess"}, Points: [][2]float64{{1000, 0.45}}},
			}, nil
		case strings.Contains(q, "stx_k8s_container_memory_working_set_bytes"):
			return []promquery.Series{
				{Metric: map[string]string{"host_id": "3", "cluster_name": "k8s-sess"}, Points: [][2]float64{{1000, 512 << 20}}},
			}, nil
		case strings.Contains(q, "stx_k8s_active_pods"):
			return []promquery.Series{
				{Metric: map[string]string{"host_id": "3", "cluster_name": "k8s-sess"}, Points: [][2]float64{{1000, 2}}},
			}, nil
		case strings.Contains(q, "stx_k8s_pvc_used_bytes"):
			return []promquery.Series{
				{Metric: map[string]string{"host_id": "3", "namespace": "ns-a", "pvc": "data-0"}, Points: [][2]float64{{1000, 32}}},
				{Metric: map[string]string{"host_id": "3", "namespace": "ns-b", "pvc": "data-0"}, Points: [][2]float64{{1000, 68}}},
			}, nil
		case strings.Contains(q, "stx_k8s_"):
			return nil, nil
		}
		return []promquery.Series{{Metric: map[string]string{"host_id": "1"}, Points: [][2]float64{{1000, 1}}}}, nil
	}
	svc.instantQuery = func(_ context.Context, _ string, _ time.Time) ([]promquery.Sample, error) {
		return []promquery.Sample{
			{Metric: map[string]string{"host_id": "1"}, Value: float64(time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC).Unix())},
		}, nil
	}
	return svc
}

func TestHostDashboardPanelsAndSupport(t *testing.T) {
	withPrometheus(t, true)
	var queries []string
	svc := newHostDashboardService(&queries)
	got, err := svc.GetHostDashboard(context.Background(), 0, "1h", nil)
	if err != nil {
		t.Fatalf("dashboard: %v", err)
	}
	if got.Source != "prometheus" || len(got.Hosts) != 3 {
		t.Fatalf("meta = %s hosts %d (want 2 bare-metal + 1 kubernetes)", got.Source, len(got.Hosts))
	}
	for _, entry := range got.Hosts {
		if entry.HostType != string(host.HostTypeBareMetal) && entry.HostType != string(host.HostTypeKubernetes) {
			t.Fatalf("unexpected host type in host dashboard: %+v", entry)
		}
	}
	supported, unsupported, k8sHost := got.Hosts[0], got.Hosts[1], got.Hosts[2]
	if !supported.MetricsSupported || unsupported.MetricsSupported || !k8sHost.MetricsSupported {
		t.Fatalf("support flags = %v / %v / %v", supported.MetricsSupported, unsupported.MetricsSupported, k8sHost.MetricsSupported)
	}
	if len(unsupported.Panels) != 0 {
		t.Fatalf("unsupported panels = %d", len(unsupported.Panels))
	}
	if len(supported.Panels) != len(hostPanels) {
		t.Fatalf("panels = %d want %d", len(supported.Panels), len(hostPanels))
	}
	if len(k8sHost.Panels) != 4 {
		t.Fatalf("k8s panels = %d want 4 (cpu, memory, active_pods, fs_used): %+v", len(k8sHost.Panels), k8sHost.Panels)
	}
	for _, panel := range k8sHost.Panels {
		if panel.Key == "fs_used" {
			if len(panel.Series) != 2 || panel.Series[0].Label != "ns-a/data-0" || panel.Series[1].Label != "ns-b/data-0" {
				t.Fatalf("k8s fs_used labels = %+v", panel.Series)
			}
		}
	}
	var cpu, net *DetailPanel
	for i := range supported.Panels {
		switch supported.Panels[i].Key {
		case "cpu":
			cpu = &supported.Panels[i]
		case "net":
			net = &supported.Panels[i]
		}
	}
	if cpu == nil || cpu.Unit != "percent" || len(cpu.Series) != 2 || cpu.Series[0].Label != "system" && cpu.Series[0].Label != "user" {
		t.Fatalf("cpu panel = %+v", cpu)
	}
	if net == nil || len(net.Series) != 2 || net.Series[0].Label != "rx eth0" || net.Series[1].Label != "tx eth0" {
		t.Fatalf("net panel = %+v", net)
	}
	joined := strings.Join(queries, "\n")
	if !strings.Contains(joined, `host_id=~"1"`) || !strings.Contains(joined, `host_id=~"3"`) || strings.Contains(joined, `|"2"`) || strings.Contains(joined, `2|"`) || strings.Contains(joined, `~"2"`) {
		t.Fatalf("bad selectors:\n%s", joined)
	}
	wantTasks := 0
	for _, p := range hostPanels {
		wantTasks += len(p.queries)
	}
	for _, p := range k8sHostPanels {
		wantTasks += len(p.queries)
	}
	if len(queries) != wantTasks {
		t.Fatalf("queries = %d want %d", len(queries), wantTasks)
	}
	if supported.BootTimeMs == nil || *supported.BootTimeMs != time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC).UnixMilli() {
		t.Fatalf("boot_time_ms = %v", supported.BootTimeMs)
	}
	if len(got.PartialErrors) != 1 || got.PartialErrors[0] != "fds" {
		t.Fatalf("partial_errors = %v", got.PartialErrors)
	}
}

func TestHostDashboardClusterFilter(t *testing.T) {
	withPrometheus(t, true)
	svc := newHostDashboardService(nil)
	got, err := svc.GetHostDashboard(context.Background(), 1, "1h", nil)
	if err != nil {
		t.Fatalf("dashboard: %v", err)
	}
	if len(got.Hosts) != 1 || got.Hosts[0].ID != 1 {
		t.Fatalf("hosts = %+v", got.Hosts)
	}
	got, err = svc.GetHostDashboard(context.Background(), 9, "1h", nil)
	if err != nil {
		t.Fatalf("dashboard: %v", err)
	}
	if len(got.Hosts) != 0 {
		t.Fatalf("empty cluster hosts = %+v", got.Hosts)
	}
}

func TestHostDashboardWithoutPrometheus(t *testing.T) {
	withPrometheus(t, false)
	svc := newHostDashboardService(nil)
	got, err := svc.GetHostDashboard(context.Background(), 0, "1h", nil)
	if err != nil {
		t.Fatalf("dashboard: %v", err)
	}
	if got.Source != "none" || got.Reason == "" || len(got.Hosts) != 3 || !got.Hosts[0].MetricsSupported || len(got.Hosts[0].Panels) != 0 {
		t.Fatalf("unavailable payload = %+v", got)
	}
}
