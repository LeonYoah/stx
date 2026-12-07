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
