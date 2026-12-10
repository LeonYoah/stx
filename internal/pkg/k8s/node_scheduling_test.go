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
	"net/http"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func TestSessionConfigSchedulingValidationAndEffectiveMerge(t *testing.T) {
	cfg := testSessionConfig()
	cfg.NodeSelector = map[string]string{"env": "prod", "pool": "shared"}
	cfg.MasterNodeSelector = map[string]string{"pool": "master"}
	cfg.WorkerNodeSelector = map[string]string{"pool": "worker", "disk": "nvme"}
	cfg.Tolerations = []Toleration{{Key: "dedicated", Operator: "Equal", Value: "seatunnel", Effect: "NoSchedule"}}
	cfg.WorkerTolerations = []Toleration{
		{Key: "dedicated", Operator: "Equal", Value: "seatunnel", Effect: "NoSchedule"},
		{Key: "gpu", Operator: "Exists", Effect: "NoExecute"},
	}

	if err := cfg.Validate(); err != nil {
		t.Fatalf("expected valid scheduling config, got %v", err)
	}

	masterSel := cfg.EffectiveNodeSelectorForRole("master")
	if masterSel["env"] != "prod" || masterSel["pool"] != "master" || len(masterSel) != 2 {
		t.Fatalf("unexpected master selector: %#v", masterSel)
	}
	workerSel := cfg.EffectiveNodeSelectorForRole("worker")
	if workerSel["env"] != "prod" || workerSel["pool"] != "worker" || workerSel["disk"] != "nvme" {
		t.Fatalf("unexpected worker selector: %#v", workerSel)
	}
	hybridSel := cfg.EffectiveNodeSelectorForRole("hybrid")
	if hybridSel["env"] != "prod" || hybridSel["pool"] != "shared" || len(hybridSel) != 2 {
		t.Fatalf("unexpected hybrid selector: %#v", hybridSel)
	}

	workerTols := cfg.EffectiveTolerationsForRole("worker")
	if len(workerTols) != 2 {
		t.Fatalf("expected 2 deduplicated worker tolerations, got %#v", workerTols)
	}
	if workerTols[1].Operator != corev1.TolerationOpExists || workerTols[1].Value != "" {
		t.Fatalf("unexpected Exists toleration: %#v", workerTols[1])
	}

	badKey := testSessionConfig()
	badKey.NodeSelector = map[string]string{"invalid key!": "v"}
	if err := badKey.Validate(); err == nil {
		t.Fatal("expected error for invalid label key")
	}

	badExistsVal := testSessionConfig()
	badExistsVal.Tolerations = []Toleration{{Key: "dedicated", Operator: "Exists", Value: "unexpected", Effect: "NoSchedule"}}
	if err := badExistsVal.Validate(); err == nil {
		t.Fatal("expected error when Exists toleration has non-empty value")
	}

	badEffect := testSessionConfig()
	badEffect.WorkerTolerations = []Toleration{{Key: "dedicated", Operator: "Equal", Value: "st", Effect: "BadEffect"}}
	if err := badEffect.Validate(); err == nil {
		t.Fatal("expected error for invalid toleration effect")
	}
}

func TestSessionDeployAndJavaProxyInheritNodeScheduling(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "e2e-ns"}})
	mgr := newTestManager(client)
	sm := NewSessionManager(mgr)
	pm := NewJavaProxyManager(mgr, fakeJarLoader)

	cfg := testSessionConfig()
	cfg.NodeSelector = map[string]string{"workload": "seatunnel"}
	cfg.MasterNodeSelector = map[string]string{"role": "master"}
	cfg.WorkerNodeSelector = map[string]string{"role": "worker"}
	cfg.MasterTolerations = []Toleration{{Key: "dedicated", Operator: "Equal", Value: "master", Effect: "NoSchedule"}}
	cfg.WorkerTolerations = []Toleration{{Key: "dedicated", Operator: "Equal", Value: "worker", Effect: "NoSchedule"}}

	if _, err := sm.Deploy(ctx, &DeployOptions{ClusterID: 42, ClusterCode: "e2e", Config: cfg}); err != nil {
		t.Fatalf("Deploy failed: %v", err)
	}

	masterSTS, err := client.AppsV1().StatefulSets("e2e-ns").Get(ctx, "e2e-master", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get master sts: %v", err)
	}
	if masterSTS.Spec.Template.Spec.NodeSelector["workload"] != "seatunnel" ||
		masterSTS.Spec.Template.Spec.NodeSelector["role"] != "master" {
		t.Fatalf("unexpected master nodeSelector: %#v", masterSTS.Spec.Template.Spec.NodeSelector)
	}
	if len(masterSTS.Spec.Template.Spec.Tolerations) != 1 || masterSTS.Spec.Template.Spec.Tolerations[0].Value != "master" {
		t.Fatalf("unexpected master tolerations: %#v", masterSTS.Spec.Template.Spec.Tolerations)
	}

	workerSTS, err := client.AppsV1().StatefulSets("e2e-ns").Get(ctx, "e2e-worker", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get worker sts: %v", err)
	}
	if workerSTS.Spec.Template.Spec.NodeSelector["workload"] != "seatunnel" ||
		workerSTS.Spec.Template.Spec.NodeSelector["role"] != "worker" {
		t.Fatalf("unexpected worker nodeSelector: %#v", workerSTS.Spec.Template.Spec.NodeSelector)
	}
	if len(workerSTS.Spec.Template.Spec.Tolerations) != 1 || workerSTS.Spec.Template.Spec.Tolerations[0].Value != "worker" {
		t.Fatalf("unexpected worker tolerations: %#v", workerSTS.Spec.Template.Spec.Tolerations)
	}

	if _, err := pm.EnsureProxy(ctx, cfg, "e2e", 42, "v3"); err != nil {
		t.Fatalf("EnsureProxy failed: %v", err)
	}
	proxyDep, err := client.AppsV1().Deployments("e2e-ns").Get(ctx, "stx-java-proxy-e2e", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get proxy deployment: %v", err)
	}
	if proxyDep.Spec.Template.Spec.NodeSelector["workload"] != "seatunnel" ||
		proxyDep.Spec.Template.Spec.NodeSelector["role"] != "master" {
		t.Fatalf("proxy did not inherit master nodeSelector: %#v", proxyDep.Spec.Template.Spec.NodeSelector)
	}
	if len(proxyDep.Spec.Template.Spec.Tolerations) != 1 || proxyDep.Spec.Template.Spec.Tolerations[0].Value != "master" {
		t.Fatalf("proxy did not inherit master tolerations: %#v", proxyDep.Spec.Template.Spec.Tolerations)
	}
}

func TestInspectNodeSchedulingCatalogAndMatchReport(t *testing.T) {
	ctx := context.Background()
	nodes := []runtime.Object{
		&corev1.Node{
			ObjectMeta: metav1.ObjectMeta{
				Name: "node-a",
				Labels: map[string]string{
					"kubernetes.io/hostname":   "node-a",
					"kubernetes.io/os":         "linux",
					"workload":                 "seatunnel",
					"tier":                     "compute",
					"node.kubernetes.io/exclude-from-external-load-balancers": "",
				},
			},
			Spec: corev1.NodeSpec{
				Taints: []corev1.Taint{
					{Key: "dedicated", Value: "seatunnel", Effect: corev1.TaintEffectNoSchedule},
					{Key: "node.kubernetes.io/not-ready", Effect: corev1.TaintEffectNoExecute},
				},
			},
			Status: corev1.NodeStatus{
				Conditions: []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue}},
			},
		},
		&corev1.Node{
			ObjectMeta: metav1.ObjectMeta{
				Name: "node-b",
				Labels: map[string]string{
					"kubernetes.io/hostname": "node-b",
					"kubernetes.io/os":       "linux",
					"workload":               "seatunnel",
				},
			},
			Status: corev1.NodeStatus{
				Conditions: []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue}},
			},
		},
	}

	client := fake.NewSimpleClientset(nodes...)
	mgr := newTestManager(client)

	catalog, err := mgr.InspectNodeScheduling(ctx, 1)
	if err != nil {
		t.Fatalf("InspectNodeScheduling failed: %v", err)
	}
	if !catalog.Available || catalog.NodeCount != 2 {
		t.Fatalf("unexpected catalog header: %+v", catalog)
	}
	if len(catalog.Labels) == 0 || catalog.Labels[0].Pair != "workload=seatunnel" || catalog.Labels[0].System {
		t.Fatalf("expected custom label workload=seatunnel first, got %+v", catalog.Labels)
	}
	if catalog.Labels[len(catalog.Labels)-1].Key != "kubernetes.io/hostname" {
		t.Fatalf("expected hostname labels sorted last, got %+v", catalog.Labels)
	}
	if len(catalog.Taints) != 1 || catalog.Taints[0].Key != "dedicated" || catalog.Taints[0].Effect != "NoSchedule" {
		t.Fatalf("expected transient taint filtered out, got %+v", catalog.Taints)
	}

	blockedReport := MatchNodesForScheduling(catalog.Nodes, map[string]string{"tier": "compute"}, nil)
	if blockedReport.MatchedSchedulable != 0 || blockedReport.MatchedBlockedByTaint != 1 || len(blockedReport.UntoleratedTaints) != 1 {
		t.Fatalf("expected compute node blocked by taint, got %+v", blockedReport)
	}

	toleratedReport := MatchNodesForScheduling(
		catalog.Nodes,
		map[string]string{"tier": "compute"},
		[]Toleration{{Key: "dedicated", Operator: "Equal", Value: "seatunnel", Effect: "NoSchedule"}},
	)
	if toleratedReport.MatchedSchedulable != 1 || toleratedReport.MatchedBlockedByTaint != 0 {
		t.Fatalf("expected compute node schedulable after toleration, got %+v", toleratedReport)
	}
}

func TestInspectNodeSchedulingForbiddenDegradesGracefully(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset()
	client.PrependReactor("list", "nodes", func(action k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "nodes"}, "", &apierrors.StatusError{
			ErrStatus: metav1.Status{Code: http.StatusForbidden, Message: "nodes is forbidden"},
		})
	})
	mgr := newTestManager(client)

	catalog, err := mgr.InspectNodeScheduling(ctx, 1)
	if err != nil {
		t.Fatalf("expected nil error on forbidden, got %v", err)
	}
	if catalog.Available || catalog.Reason != "forbidden" {
		t.Fatalf("expected unavailable forbidden catalog, got %+v", catalog)
	}
	if catalog.Labels == nil || catalog.Taints == nil || catalog.Nodes == nil {
		t.Fatalf("expected non-nil empty slices, got %+v", catalog)
	}
}
