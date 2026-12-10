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

package cluster

import (
	"context"
	"strings"
	"testing"

	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestCreateKubernetesSessionPersistsAndAppliesNodeScheduling(t *testing.T) {
	ctx := context.Background()
	cs := fake.NewSimpleClientset(
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "stx-sched"}},
	)
	hosts := NewMockHostProvider()
	hosts.AddHost(&HostInfo{
		ID:           9,
		Name:         "k8s-sched",
		HostType:     "kubernetes",
		K8sNamespace: "stx-sched",
	})
	svc := setupAdoptTestService(t, cs, hosts)
	svc.SetK8sDependencies(newLifecycleTestManager(cs), func(string) ([]byte, error) {
		return []byte(strings.Repeat("x", 1024)), nil
	}, func(context.Context, uint) (bool, error) {
		return true, nil
	})

	res, err := svc.CreateKubernetes(ctx, &K8sClusterCreateRequest{
		Name:               "sched-separated",
		ClusterCode:        "schedsep",
		HostID:             9,
		ManagementSource:   string(k8s.ManagementSourceSTXDeployed),
		Namespace:          "stx-sched",
		DeploymentMode:     "separated",
		Image:              "apache/seatunnel:2.3.13",
		JavaProxyMode:      string(k8s.JavaProxyModeManaged),
		NodeSelector:       map[string]string{"env": "prod"},
		MasterNodeSelector: map[string]string{"pool": "master"},
		WorkerNodeSelector: map[string]string{"pool": "worker"},
		MasterTolerations:  []k8s.Toleration{{Key: "dedicated", Operator: "Equal", Value: "master", Effect: "NoSchedule"}},
		WorkerTolerations:  []k8s.Toleration{{Key: "dedicated", Operator: "Equal", Value: "worker", Effect: "NoSchedule"}},
	})
	require.NoError(t, err)
	require.NotNil(t, res)
	require.NotNil(t, res.Cluster)

	masterSTS, err := cs.AppsV1().StatefulSets("stx-sched").Get(ctx, "schedsep-master", metav1.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, map[string]string{"env": "prod", "pool": "master"}, masterSTS.Spec.Template.Spec.NodeSelector)
	require.Len(t, masterSTS.Spec.Template.Spec.Tolerations, 1)
	require.Equal(t, "master", masterSTS.Spec.Template.Spec.Tolerations[0].Value)

	workerSTS, err := cs.AppsV1().StatefulSets("stx-sched").Get(ctx, "schedsep-worker", metav1.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, map[string]string{"env": "prod", "pool": "worker"}, workerSTS.Spec.Template.Spec.NodeSelector)
	require.Len(t, workerSTS.Spec.Template.Spec.Tolerations, 1)
	require.Equal(t, "worker", workerSTS.Spec.Template.Spec.Tolerations[0].Value)

	proxyDep, err := cs.AppsV1().Deployments("stx-sched").Get(ctx, "stx-java-proxy-schedsep", metav1.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, map[string]string{"env": "prod", "pool": "master"}, proxyDep.Spec.Template.Spec.NodeSelector)
	require.Len(t, proxyDep.Spec.Template.Spec.Tolerations, 1)
	require.Equal(t, "master", proxyDep.Spec.Template.Spec.Tolerations[0].Value)
}

func TestK8sPrecheckNodeScheduling(t *testing.T) {
	ctx := context.Background()
	cs := fake.NewSimpleClientset(
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "stx-precheck"}},
		&corev1.Node{
			ObjectMeta: metav1.ObjectMeta{
				Name:   "n1",
				Labels: map[string]string{"pool": "master"},
			},
			Spec: corev1.NodeSpec{
				Taints: []corev1.Taint{{Key: "dedicated", Value: "seatunnel", Effect: corev1.TaintEffectNoSchedule}},
			},
			Status: corev1.NodeStatus{
				Conditions: []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue}},
			},
		},
	)
	hosts := NewMockHostProvider()
	hosts.AddHost(&HostInfo{ID: 11, Name: "k8s-pre", HostType: "kubernetes", K8sNamespace: "stx-precheck"})
	svc := setupAdoptTestService(t, cs, hosts)

	findItem := func(res *K8sPrecheckResult, name string) *K8sPrecheckItem {
		for _, item := range res.Items {
			if item.Name == name {
				return item
			}
		}
		return nil
	}

	badRes, err := svc.K8sPrecheck(ctx, &K8sPrecheckRequest{
		HostID:       11,
		Namespace:    "stx-precheck",
		NodeSelector: map[string]string{"bad key!": "v"},
	})
	require.NoError(t, err)
	badItem := findItem(badRes, "node_scheduling")
	require.NotNil(t, badItem)
	require.False(t, badItem.Passed)
	require.Equal(t, "error", badItem.Level)

	warnRes, err := svc.K8sPrecheck(ctx, &K8sPrecheckRequest{
		HostID:         11,
		Namespace:      "stx-precheck",
		DeploymentMode: "hybrid",
		NodeSelector:   map[string]string{"pool": "master"},
	})
	require.NoError(t, err)
	warnItem := findItem(warnRes, "node_scheduling")
	require.NotNil(t, warnItem)
	require.True(t, warnItem.Passed)
	require.Equal(t, "warning", warnItem.Level)

	okRes, err := svc.K8sPrecheck(ctx, &K8sPrecheckRequest{
		HostID:         11,
		Namespace:      "stx-precheck",
		DeploymentMode: "hybrid",
		NodeSelector:   map[string]string{"pool": "master"},
		Tolerations:    []k8s.Toleration{{Key: "dedicated", Operator: "Equal", Value: "seatunnel", Effect: "NoSchedule"}},
	})
	require.NoError(t, err)
	okItem := findItem(okRes, "node_scheduling")
	require.NotNil(t, okItem)
	require.True(t, okItem.Passed)
	require.Equal(t, "info", okItem.Level)
}
