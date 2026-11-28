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
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestDiscover_enrichesVersionNodePortLabelSelectorAndFiltersProxyServices(t *testing.T) {
	stsMaster := &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "e2esess-master",
			Namespace: "seatunnel-e2e-session",
			Labels: map[string]string{
				LabelManagedByKey:   LabelManagedByValue,
				LabelClusterCodeKey: "e2esess",
				LabelComponentKey:   "master",
			},
		},
		Spec: appsv1.StatefulSetSpec{
			Replicas: int32ptr(1),
			Selector: &metav1.LabelSelector{
				MatchLabels: map[string]string{
					LabelClusterCodeKey:  "e2esess",
					LabelComponentKey:    "master",
					LabelEngineMemberKey: "true",
				},
			},
			Template: corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{{Name: "m", Image: "apache/seatunnel:3.1.0-e2e-upgrade"}},
				},
			},
		},
		Status: appsv1.StatefulSetStatus{ReadyReplicas: 1},
	}
	stsWorker := &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "e2esess-worker",
			Namespace: "seatunnel-e2e-session",
			Labels: map[string]string{
				LabelManagedByKey:   LabelManagedByValue,
				LabelClusterCodeKey: "e2esess",
				LabelComponentKey:   "worker",
			},
		},
		Spec: appsv1.StatefulSetSpec{
			Replicas: int32ptr(1),
			Selector: &metav1.LabelSelector{
				MatchLabels: map[string]string{
					LabelClusterCodeKey:  "e2esess",
					LabelComponentKey:    "worker",
					LabelEngineMemberKey: "true",
				},
			},
			Template: corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{{Name: "w", Image: "apache/seatunnel:3.1.0-e2e-upgrade"}},
				},
			},
		},
		Status: appsv1.StatefulSetStatus{ReadyReplicas: 1},
	}
	masterSvc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "e2esess-master",
			Namespace: "seatunnel-e2e-session",
			Labels: map[string]string{
				LabelClusterCodeKey: "e2esess",
				LabelComponentKey:   "master-service",
			},
		},
		Spec: corev1.ServiceSpec{
			Type: corev1.ServiceTypeNodePort,
			Ports: []corev1.ServicePort{
				{Name: "http", Port: 8080, NodePort: 31398},
			},
		},
	}
	clusterSvc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "e2esess",
			Namespace: "seatunnel-e2e-session",
			Labels: map[string]string{
				LabelClusterCodeKey: "e2esess",
				LabelComponentKey:   "cluster-service",
			},
		},
		Spec: corev1.ServiceSpec{
			ClusterIP: corev1.ClusterIPNone,
			Ports: []corev1.ServicePort{
				{Name: "hazelcast", Port: 5801},
			},
		},
	}
	proxySvcOwn := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "stx-java-proxy-e2esess",
			Namespace: "seatunnel-e2e-session",
			Labels: map[string]string{
				LabelClusterCodeKey: "e2esess",
				LabelComponentKey:   "stx-java-proxy",
			},
		},
		Spec: corev1.ServiceSpec{
			Type:  corev1.ServiceTypeNodePort,
			Ports: []corev1.ServicePort{{Name: "http", Port: 18080, NodePort: 31888}},
		},
	}
	proxySvcForeign := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "stx-java-proxy-e2esesszc",
			Namespace: "seatunnel-e2e-session",
			Labels: map[string]string{
				LabelClusterCodeKey: "e2esesszc",
				LabelComponentKey:   "stx-java-proxy",
			},
		},
		Spec: corev1.ServiceSpec{
			Type:  corev1.ServiceTypeClusterIP,
			Ports: []corev1.ServicePort{{Name: "http", Port: 18080}},
		},
	}

	client := fake.NewSimpleClientset(stsMaster, stsWorker, masterSvc, clusterSvc, proxySvcOwn, proxySvcForeign)
	discoverer := NewDiscoverer(newTestManager(client))
	found, err := discoverer.Discover(context.Background(), 1, "seatunnel-e2e-session")
	if err != nil {
		t.Fatalf("Discover failed: %v", err)
	}
	if len(found) != 1 {
		t.Fatalf("expected 1 cluster, got %d", len(found))
	}
	group := found[0]
	if group.Version != "3.1.0" {
		t.Fatalf("Version = %q, want 3.1.0", group.Version)
	}
	if group.MasterServiceType != "NodePort" {
		t.Fatalf("MasterServiceType = %q, want NodePort", group.MasterServiceType)
	}
	if group.MasterNodePort != 31398 {
		t.Fatalf("MasterNodePort = %d, want 31398", group.MasterNodePort)
	}
	if group.LabelSelector != LabelClusterCodeKey+"=e2esess" {
		t.Fatalf("LabelSelector = %q, want %s=e2esess", group.LabelSelector, LabelClusterCodeKey)
	}
	if len(group.Services) != 2 || group.Services[0] != "e2esess" || group.Services[1] != "e2esess-master" {
		t.Fatalf("unexpected Services = %v, proxy services must be excluded", group.Services)
	}
}

func TestDiscover_fallsBackToMatchLabelsAndHandlesNonSemverClusterIP(t *testing.T) {
	stsMaster := &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "custom-master",
			Namespace: "custom-ns",
		},
		Spec: appsv1.StatefulSetSpec{
			Replicas: int32ptr(1),
			Selector: &metav1.LabelSelector{
				MatchLabels: map[string]string{
					"app":       "custom-seatunnel",
					"component": "master",
				},
			},
			Template: corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{{Name: "m", Image: "harbor.corp/seatunnel:prod-202604"}},
				},
			},
		},
	}
	masterSvc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "custom-master", Namespace: "custom-ns"},
		Spec: corev1.ServiceSpec{
			Type:  corev1.ServiceTypeClusterIP,
			Ports: []corev1.ServicePort{{Name: "http", Port: 8081}},
		},
	}

	client := fake.NewSimpleClientset(stsMaster, masterSvc)
	discoverer := NewDiscoverer(newTestManager(client))
	found, err := discoverer.Discover(context.Background(), 1, "custom-ns")
	if err != nil {
		t.Fatalf("Discover failed: %v", err)
	}
	if len(found) != 1 {
		t.Fatalf("expected 1 cluster, got %d", len(found))
	}
	group := found[0]
	if group.Version != "" {
		t.Fatalf("non-semver tag must yield empty Version, got %q", group.Version)
	}
	if group.LabelSelector != "app=custom-seatunnel" {
		t.Fatalf("LabelSelector = %q, want app=custom-seatunnel", group.LabelSelector)
	}
	if group.MasterServiceType != "ClusterIP" {
		t.Fatalf("MasterServiceType = %q, want ClusterIP", group.MasterServiceType)
	}
	if group.MasterNodePort != 0 {
		t.Fatalf("MasterNodePort = %d, want 0", group.MasterNodePort)
	}
	if group.MasterHTTPPort != 8081 {
		t.Fatalf("MasterHTTPPort = %d, want 8081", group.MasterHTTPPort)
	}
}
