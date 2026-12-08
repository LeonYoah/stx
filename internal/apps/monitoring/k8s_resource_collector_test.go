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
	"context"
	"math"
	"testing"
	"time"

	"github.com/prometheus/prometheus/promql"

	clusterapp "github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/pkg/embedts"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
)

func k8sResourceInstantVector(t *testing.T, qs string, ts time.Time) promql.Vector {
	t.Helper()
	engine, queryable := embedts.QueryEngine()
	if engine == nil {
		t.Fatal("embedded tsdb not ready")
	}
	qry, err := engine.NewInstantQuery(context.Background(), queryable, nil, qs, ts)
	if err != nil {
		t.Fatalf("build query: %v", err)
	}
	res := qry.Exec(context.Background())
	if res.Err != nil {
		t.Fatalf("query %s: %v", qs, res.Err)
	}
	vec, ok := res.Value.(promql.Vector)
	if !ok {
		t.Fatalf("query %s: not a vector", qs)
	}
	return vec
}

func testClusterFixture() *clusterapp.Cluster {
	return &clusterapp.Cluster{
		Name:        "res-cluster",
		ClusterCode: "resclus",
	}
}

func TestK8sResourceWriteSamplesAndStale(t *testing.T) {
	if err := embedts.Start(context.Background(), embedts.Options{Dir: t.TempDir()}); err != nil {
		t.Fatalf("start embedded tsdb: %v", err)
	}
	t.Cleanup(func() {
		_ = embedts.Close()
	})
	ctx := context.Background()

	item := testClusterFixture()
	item.ID = 42
	cfg := &k8s.SessionConfig{Namespace: "seatunnel"}

	collector := NewK8sResourceCollector(nil)
	collector.trackers.Delete(uint(42))
	t.Cleanup(func() { collector.trackers.Delete(uint(42)) })

	result := &k8s.ResourceCollectionResult{
		Containers: []k8s.ContainerResourceUsage{
			{
				PodName:              "st-master-0",
				Namespace:            "seatunnel",
				Container:            "seatunnel",
				NodeName:             "node-a",
				CPUUsageCores:        0.75,
				MemoryWorkingSetByte: 512 << 20,
				CPULimitCores:        2,
				MemoryLimitBytes:     1 << 30,
			},
		},
		PVCs: []k8s.PVCUsage{
			{PodName: "st-master-0", PVCName: "data-pvc", UsedBytes: 40 << 30, CapacityBytes: 100 << 30},
		},
		Conditions: []k8s.NodeConditionInfo{
			{NodeName: "node-a", Condition: "MemoryPressure", Active: true},
			{NodeName: "node-a", Condition: "DiskPressure", Active: false},
		},
	}
	collector.writeSamples(ctx, item, cfg, result)

	at := time.Now().Add(30 * time.Second)
	vec := k8sResourceInstantVector(t, `stx_k8s_container_cpu_usage_cores{cluster_id="42"}`, at)
	if len(vec) != 1 || vec[0].F != 0.75 {
		t.Fatalf("cpu usage = %+v", vec)
	}
	labels := vec[0].Metric
	for key, want := range map[string]string{
		"job":       "seatunnel_k8s_container",
		"instance":  "st-master-0",
		"namespace": "seatunnel",
		"container": "seatunnel",
		"node":      "node-a",
		"cluster":   "res-cluster",
	} {
		if labels.Get(key) != want {
			t.Errorf("label %s = %q, want %q", key, labels.Get(key), want)
		}
	}

	vec = k8sResourceInstantVector(t, `stx_k8s_container_memory_limit_bytes{cluster_id="42"}`, at)
	if len(vec) != 1 || vec[0].F != float64(1<<30) {
		t.Fatalf("memory limit = %+v", vec)
	}
	vec = k8sResourceInstantVector(t, `stx_k8s_pvc_used_bytes{cluster_id="42"}`, at)
	if len(vec) != 1 || vec[0].F != float64(40<<30) {
		t.Fatalf("pvc used = %+v", vec)
	}
	vec = k8sResourceInstantVector(t, `stx_k8s_node_condition{cluster_id="42",condition="MemoryPressure"}`, at)
	if len(vec) != 1 || vec[0].F != 1 {
		t.Fatalf("memory pressure = %+v", vec)
	}
	vec = k8sResourceInstantVector(t, `stx_k8s_node_condition{cluster_id="42",condition="DiskPressure"}`, at)
	if len(vec) != 1 || vec[0].F != 0 {
		t.Fatalf("disk pressure = %+v", vec)
	}

	vanished := &k8s.ResourceCollectionResult{
		Containers: []k8s.ContainerResourceUsage{
			{
				PodName:              "st-master-1",
				Namespace:            "seatunnel",
				Container:            "seatunnel",
				NodeName:             "node-a",
				CPUUsageCores:        0.5,
				MemoryWorkingSetByte: 256 << 20,
			},
		},
	}
	collector.writeSamples(ctx, item, cfg, vanished)

	at = time.Now().Add(30 * time.Second)
	if vec := k8sResourceInstantVector(t, `stx_k8s_container_cpu_usage_cores{cluster_id="42",instance="st-master-0"}`, at); len(vec) != 0 {
		t.Fatalf("vanished pod series still visible: %+v", vec)
	}
	if vec := k8sResourceInstantVector(t, `stx_k8s_pvc_used_bytes{cluster_id="42"}`, at); len(vec) != 0 {
		t.Fatalf("vanished pvc series still visible: %+v", vec)
	}
	if vec := k8sResourceInstantVector(t, `stx_k8s_container_cpu_usage_cores{cluster_id="42",instance="st-master-1"}`, at); len(vec) != 1 {
		t.Fatalf("new pod series missing: %+v", vec)
	}
}

func TestK8sResourceCollectorWriteAppAggregatedAndActivePods(t *testing.T) {
	if err := embedts.Start(context.Background(), embedts.Options{Dir: t.TempDir()}); err != nil {
		t.Fatalf("start embedded tsdb: %v", err)
	}
	t.Cleanup(func() { _ = embedts.Close() })

	collector := NewK8sResourceCollector(nil)
	item := &clusterapp.Cluster{Name: "k8s-app-tpl", ClusterCode: "st-app-tpl"}
	item.ID = 77
	ctx := context.Background()

	noMetrics := &k8s.ResourceCollectionResult{ActivePodCount: 3}
	collector.writeAppAggregatedSamples(ctx, item, 9, "st-apps", noMetrics)
	at := time.Now().Add(10 * time.Second)
	if vec := k8sResourceInstantVector(t, `stx_k8s_active_pods{host_id="9",cluster_id="77",workload_mode="application"}`, at); len(vec) != 1 || vec[0].F != 3 {
		t.Fatalf("active pods without metrics = %+v", vec)
	}

	withMetrics := &k8s.ResourceCollectionResult{
		ActivePodCount: 2,
		Containers: []k8s.ContainerResourceUsage{
			{PodName: "app-job-1", Namespace: "st-apps", Container: "seatunnel", CPUUsageCores: 0.4, CPULimitCores: 1.0, MemoryWorkingSetByte: 400 << 20, MemoryLimitBytes: 1000 << 20},
			{PodName: "app-job-2", Namespace: "st-apps", Container: "seatunnel", CPUUsageCores: 0.6, CPULimitCores: 1.0, MemoryWorkingSetByte: 800 << 20, MemoryLimitBytes: 1000 << 20},
		},
	}
	collector.writeAppAggregatedSamples(ctx, item, 9, "st-apps", withMetrics)
	at = time.Now().Add(20 * time.Second)
	if vec := k8sResourceInstantVector(t, `stx_k8s_container_cpu_usage_cores{host_id="9",cluster_id="77",workload_mode="application"}`, at); len(vec) != 1 || vec[0].F != 1.0 {
		t.Fatalf("aggregated app cpu = %+v", vec)
	}
	if vec := k8sResourceInstantVector(t, `stx_k8s_app_max_pod_memory_ratio{host_id="9",cluster_id="77"}`, at); len(vec) != 1 || vec[0].F != 80 {
		t.Fatalf("app max pod memory ratio = %+v", vec)
	}
}

func TestK8sResourceCollectorRecordAppJobSamples(t *testing.T) {
	collector := NewK8sResourceCollector(nil)
	recorded := map[string]K8sAppJobResourceSample{}
	collector.SetAppJobResourceRecorder(func(_ context.Context, sample K8sAppJobResourceSample) {
		recorded[sample.ApplicationID] = sample
	})

	result := &k8s.ResourceCollectionResult{
		AppJobPods: []k8s.AppJobPodSummary{
			{ApplicationID: "app-run-101", ActivePods: 3, OOMKilled: false},
			{ApplicationID: "app-run-102", ActivePods: 1, OOMKilled: true},
		},
		Containers: []k8s.ContainerResourceUsage{
			{PodName: "app-101-master-0", Role: "master", ApplicationID: "app-run-101", CPUUsageCores: 0.4, MemoryWorkingSetByte: 500 << 20, MemoryLimitBytes: 1000 << 20},
			{PodName: "app-101-worker-0", Role: "worker", ApplicationID: "app-run-101", CPUUsageCores: 1.2, MemoryWorkingSetByte: 1800 << 20, MemoryLimitBytes: 2000 << 20},
			{PodName: "app-101-worker-1", Role: "worker", ApplicationID: "app-run-101", CPUUsageCores: 0.3, MemoryWorkingSetByte: 600 << 20, MemoryLimitBytes: 2000 << 20},
			{PodName: "app-102-x7k2p", Role: "master", ApplicationID: "app-run-102", CPUUsageCores: 0.1, MemoryWorkingSetByte: 100 << 20, MemoryLimitBytes: 1000 << 20},
			{PodName: "app-102-q9z1m", Role: "master", ApplicationID: "app-run-102", CPUUsageCores: 0.2, MemoryWorkingSetByte: 150 << 20, MemoryLimitBytes: 1000 << 20},
		},
	}
	collector.recordAppJobSamples(context.Background(), 77, "st-apps", result)

	s101, ok := recorded["app-run-101"]
	if !ok {
		t.Fatalf("missing sample for app-run-101")
	}
	if s101.TemplateClusterID != 77 || s101.Namespace != "st-apps" || s101.ActivePods != 3 || math.Abs(s101.TotalCPUCores-1.9) > 1e-9 || s101.MaxPodMemoryRatio != 90 || s101.OOMKilled {
		t.Fatalf("unexpected sample 101 = %+v", s101)
	}
	wantPods := []K8sAppJobPodUsage{
		{Key: "master", Role: "master", CPUCores: 0.4, MemoryBytes: 500 << 20},
		{Key: "worker-0", Role: "worker", CPUCores: 1.2, MemoryBytes: 1800 << 20},
		{Key: "worker-1", Role: "worker", CPUCores: 0.3, MemoryBytes: 600 << 20},
	}
	if len(s101.Pods) != len(wantPods) {
		t.Fatalf("sample 101 pods = %+v", s101.Pods)
	}
	for i, want := range wantPods {
		if s101.Pods[i] != want {
			t.Fatalf("sample 101 pod[%d] = %+v, want %+v", i, s101.Pods[i], want)
		}
	}
	s102, ok := recorded["app-run-102"]
	if !ok || !s102.OOMKilled || s102.ActivePods != 2 {
		t.Fatalf("unexpected sample 102 = %+v", s102)
	}
	if len(s102.Pods) != 2 || s102.Pods[0].Key != "app-102-x7k2p" || s102.Pods[1].Key != "master" {
		t.Fatalf("sample 102 duplicate master keys = %+v", s102.Pods)
	}
}
