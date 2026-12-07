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

package k8s

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	clienttesting "k8s.io/client-go/testing"
	metricsv1beta1 "k8s.io/metrics/pkg/apis/metrics/v1beta1"
	metricsv "k8s.io/metrics/pkg/client/clientset/versioned"
	metricsfake "k8s.io/metrics/pkg/client/clientset/versioned/fake"
)

func newTestPod(name, node string, cpuMilli, memBytes int64) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "seatunnel"},
		Spec: corev1.PodSpec{
			NodeName: node,
			Containers: []corev1.Container{
				{
					Name: "seatunnel",
					Resources: corev1.ResourceRequirements{
						Limits: corev1.ResourceList{
							corev1.ResourceCPU:    *resource.NewMilliQuantity(cpuMilli, resource.DecimalSI),
							corev1.ResourceMemory: *resource.NewQuantity(memBytes, resource.BinarySI),
						},
					},
				},
			},
		},
	}
}


func metricsClientWithPods(pods ...*metricsv1beta1.PodMetrics) *metricsfake.Clientset {
	client := metricsfake.NewSimpleClientset()
	client.Fake.PrependReactor("list", "pods", func(action clienttesting.Action) (bool, runtime.Object, error) {
		list := &metricsv1beta1.PodMetricsList{}
		for _, pod := range pods {
			list.Items = append(list.Items, *pod)
		}
		return true, list, nil
	})
	return client
}

func podMetricsFixture(name string, cpuMilli, memBytes int64) *metricsv1beta1.PodMetrics {
	return &metricsv1beta1.PodMetrics{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "seatunnel"},
		Containers: []metricsv1beta1.ContainerMetrics{
			{
				Name: "seatunnel",
				Usage: corev1.ResourceList{
					corev1.ResourceCPU:    *resource.NewMilliQuantity(cpuMilli, resource.DecimalSI),
					corev1.ResourceMemory: *resource.NewQuantity(memBytes, resource.BinarySI),
				},
			},
		},
	}
}

func TestCollectL1JoinsUsageWithLimits(t *testing.T) {
	pod := newTestPod("st-master-0", "node-a", 2000, 1<<30)
	kubeClient := fake.NewSimpleClientset(pod)
	metricsClient := metricsClientWithPods(podMetricsFixture("st-master-0", 500, 256<<20))

	collector := NewResourceMetricsCollector(newTestManager(kubeClient))
	collector.SetMetricsClientFactory(func(cfg *rest.Config) (metricsv.Interface, error) {
		return metricsClient, nil
	})
	collector.SetStatsSummaryFetcher(func(ctx context.Context, hostID uint, node string) ([]byte, error) {
		return nil, apierrors.NewForbidden(schema.GroupResource{Resource: "nodes/proxy"}, "stats", fmt.Errorf("denied"))
	})

	result, err := collector.Collect(context.Background(), 1, "seatunnel", "")
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if !result.L1.Available {
		t.Fatalf("expected L1 available, got %+v", result.L1)
	}
	if len(result.Containers) != 1 {
		t.Fatalf("expected 1 container, got %d", len(result.Containers))
	}
	got := result.Containers[0]
	if got.CPUUsageCores != 0.5 {
		t.Errorf("cpu usage = %v, want 0.5", got.CPUUsageCores)
	}
	if got.MemoryWorkingSetByte != float64(256<<20) {
		t.Errorf("memory working set = %v", got.MemoryWorkingSetByte)
	}
	if got.CPULimitCores != 2 {
		t.Errorf("cpu limit = %v, want 2", got.CPULimitCores)
	}
	if got.MemoryLimitBytes != float64(1<<30) {
		t.Errorf("memory limit = %v", got.MemoryLimitBytes)
	}
	if got.NodeName != "node-a" {
		t.Errorf("node = %q", got.NodeName)
	}
}

func TestCollectL1UnavailableOn404Cached(t *testing.T) {
	pod := newTestPod("st-master-0", "node-a", 2000, 1<<30)
	kubeClient := fake.NewSimpleClientset(pod)
	metricsClient := metricsfake.NewSimpleClientset()
	metricsClient.Fake.PrependReactor("list", "pods", func(action clienttesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewNotFound(schema.GroupResource{Group: "metrics.k8s.io", Resource: "pods"}, "")
	})

	calls := 0
	collector := NewResourceMetricsCollector(newTestManager(kubeClient))
	collector.SetMetricsClientFactory(func(cfg *rest.Config) (metricsv.Interface, error) {
		calls++
		return metricsClient, nil
	})
	collector.SetStatsSummaryFetcher(func(ctx context.Context, hostID uint, node string) ([]byte, error) {
		return nil, apierrors.NewForbidden(schema.GroupResource{Resource: "nodes/proxy"}, "stats", fmt.Errorf("denied"))
	})

	now := time.Now()
	collector.SetClock(func() time.Time { return now })

	first, err := collector.Collect(context.Background(), 1, "seatunnel", "")
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if first.L1.Available || first.L1.Reason != ResourceReasonNotInstalled {
		t.Fatalf("expected L1 unavailable not_installed, got %+v", first.L1)
	}

	second, err := collector.Collect(context.Background(), 1, "seatunnel", "")
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if second.L1.Available || second.L1.Reason != ResourceReasonNotInstalled {
		t.Fatalf("expected cached L1 unavailable, got %+v", second.L1)
	}
	if calls != 1 {
		t.Fatalf("expected negative cache to skip client construction on second round, calls=%d", calls)
	}

	now = now.Add(6 * time.Minute)
	third, err := collector.Collect(context.Background(), 1, "seatunnel", "")
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if third.L1.Available {
		t.Fatalf("expected L1 still unavailable after TTL re-probe, got %+v", third.L1)
	}
	if calls != 2 {
		t.Fatalf("expected re-probe after TTL expiry, calls=%d", calls)
	}
}

func TestCollectL2NodeConditionsAndPVC(t *testing.T) {
	pod := newTestPod("st-worker-0", "node-b", 2000, 1<<30)
	node := &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: "node-b"},
		Status: corev1.NodeStatus{
			Conditions: []corev1.NodeCondition{
				{Type: corev1.NodeMemoryPressure, Status: corev1.ConditionTrue},
				{Type: corev1.NodeDiskPressure, Status: corev1.ConditionFalse},
			},
		},
	}
	kubeClient := fake.NewSimpleClientset(pod, node)
	metricsClient := metricsClientWithPods(podMetricsFixture("st-worker-0", 500, 256<<20))

	used := uint64(40 << 30)
	capacity := uint64(100 << 30)
	ephemeral := uint64(1 << 30)
	summary := map[string]interface{}{
		"pods": []map[string]interface{}{
			{
				"podRef":            map[string]string{"name": "st-worker-0", "namespace": "seatunnel"},
				"ephemeral-storage": map[string]interface{}{"usedBytes": ephemeral},
				"volume": []map[string]interface{}{
					{
						"name":          "data",
						"pvcRef":        map[string]string{"name": "data-pvc"},
						"usedBytes":     used,
						"capacityBytes": capacity,
					},
					{
						"name":          "nonpvc",
						"usedBytes":     used,
						"capacityBytes": capacity,
					},
				},
			},
			{
				"podRef": map[string]string{"name": "unmanaged", "namespace": "seatunnel"},
				"volume": []map[string]interface{}{
					{
						"name":          "x",
						"pvcRef":        map[string]string{"name": "x-pvc"},
						"usedBytes":     used,
						"capacityBytes": capacity,
					},
				},
			},
		},
	}
	raw, _ := json.Marshal(summary)

	collector := NewResourceMetricsCollector(newTestManager(kubeClient))
	collector.SetMetricsClientFactory(func(cfg *rest.Config) (metricsv.Interface, error) {
		return metricsClient, nil
	})
	collector.SetStatsSummaryFetcher(func(ctx context.Context, hostID uint, nodeName string) ([]byte, error) {
		return raw, nil
	})

	result, err := collector.Collect(context.Background(), 1, "seatunnel", "")
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if !result.L2.Available {
		t.Fatalf("expected L2 available, got %+v", result.L2)
	}
	if len(result.Conditions) != 2 {
		t.Fatalf("expected 2 conditions, got %d", len(result.Conditions))
	}
	pressureByName := map[string]bool{}
	for _, cond := range result.Conditions {
		pressureByName[cond.Condition] = cond.Active
	}
	if !pressureByName["MemoryPressure"] || pressureByName["DiskPressure"] {
		t.Errorf("unexpected conditions: %+v", pressureByName)
	}
	if len(result.PVCs) != 1 {
		t.Fatalf("expected 1 pvc (non-pvc volume and unmanaged pod excluded), got %d", len(result.PVCs))
	}
	if result.PVCs[0].PVCName != "data-pvc" || result.PVCs[0].UsedBytes != float64(used) {
		t.Errorf("unexpected pvc: %+v", result.PVCs[0])
	}
	if len(result.Ephemeral) != 1 || result.Ephemeral[0].UsedBytes != float64(ephemeral) {
		t.Errorf("unexpected ephemeral: %+v", result.Ephemeral)
	}
}

func TestCollectL2ForbiddenDoesNotBlockL1(t *testing.T) {
	pod := newTestPod("st-master-0", "node-a", 2000, 1<<30)
	kubeClient := fake.NewSimpleClientset(pod)
	metricsClient := metricsClientWithPods(podMetricsFixture("st-master-0", 100, 128<<20))

	collector := NewResourceMetricsCollector(newTestManager(kubeClient))
	collector.SetMetricsClientFactory(func(cfg *rest.Config) (metricsv.Interface, error) {
		return metricsClient, nil
	})
	collector.SetStatsSummaryFetcher(func(ctx context.Context, hostID uint, node string) ([]byte, error) {
		return nil, apierrors.NewForbidden(schema.GroupResource{Resource: "nodes/proxy"}, "", fmt.Errorf("denied"))
	})

	result, err := collector.Collect(context.Background(), 1, "seatunnel", "")
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if !result.L1.Available {
		t.Errorf("L1 should stay available, got %+v", result.L1)
	}
	if len(result.Containers) != 1 {
		t.Errorf("L1 containers should still be collected, got %d", len(result.Containers))
	}
}
