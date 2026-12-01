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
	if group.DeploymentMode != "separated" {
		t.Fatalf("DeploymentMode = %q, want separated", group.DeploymentMode)
	}
	if group.MasterServiceName != "custom-master" {
		t.Fatalf("MasterServiceName = %q, want custom-master", group.MasterServiceName)
	}
}

func TestDiscover_detectsNonStandardHybridWorkloadAndFiltersDummyAndProxy(t *testing.T) {
	hybridSTS := &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "legacy-st-hybrid",
			Namespace: "e2e-adopt-mix",
			Labels:    map[string]string{"app": "legacy-st"},
		},
		Spec: appsv1.StatefulSetSpec{
			Replicas: int32ptr(2),
			Selector: &metav1.LabelSelector{
				MatchLabels: map[string]string{"app": "legacy-st"},
			},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: map[string]string{"app": "legacy-st"},
				},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{
						{
							Name:  "seatunnel",
							Image: "apache/seatunnel:3.1.0-e2e-adopt",
							Ports: []corev1.ContainerPort{
								{Name: "hazelcast", ContainerPort: 5801},
								{Name: "http", ContainerPort: 8080},
							},
						},
					},
				},
			},
		},
		Status: appsv1.StatefulSetStatus{ReadyReplicas: 2},
	}
	legacySvc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "legacy-cluster-svc",
			Namespace: "e2e-adopt-mix",
		},
		Spec: corev1.ServiceSpec{
			Type:     corev1.ServiceTypeClusterIP,
			Selector: map[string]string{"app": "legacy-st"},
			Ports: []corev1.ServicePort{
				{Name: "hazelcast", Port: 5801},
				{Name: "http", Port: 8080},
			},
		},
	}
	proxyDeploy := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "stx-java-proxy-other",
			Namespace: "e2e-adopt-mix",
			Labels:    map[string]string{LabelComponentKey: "stx-java-proxy"},
		},
		Spec: appsv1.DeploymentSpec{
			Replicas: int32ptr(1),
			Template: corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{{Name: "proxy", Image: "apache/seatunnel:3.1.0"}},
				},
			},
		},
	}
	proxySvc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "stx-java-proxy-other",
			Namespace: "e2e-adopt-mix",
		},
		Spec: corev1.ServiceSpec{
			Type:  corev1.ServiceTypeClusterIP,
			Ports: []corev1.ServicePort{{Name: "http", Port: 18080}},
		},
	}
	dummyDeploy := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "biz-dummy",
			Namespace: "e2e-adopt-mix",
		},
		Spec: appsv1.DeploymentSpec{
			Replicas: int32ptr(1),
			Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "biz-dummy"}},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": "biz-dummy"}},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{
						{
							Name:  "web",
							Image: "nginx:1.27",
							Ports: []corev1.ContainerPort{{Name: "http", ContainerPort: 8080}},
						},
					},
				},
			},
		},
	}
	dummySvc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "biz-dummy",
			Namespace: "e2e-adopt-mix",
		},
		Spec: corev1.ServiceSpec{
			Type:     corev1.ServiceTypeClusterIP,
			Selector: map[string]string{"app": "biz-dummy"},
			Ports:    []corev1.ServicePort{{Name: "http", Port: 8080}},
		},
	}
	markerOnlySTS := &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "custom-engine-node",
			Namespace: "e2e-adopt-mix",
		},
		Spec: appsv1.StatefulSetSpec{
			Replicas: int32ptr(1),
			Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "custom-engine"}},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": "custom-engine"}},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{
						{
							Name:  "engine",
							Image: "corp.registry/data-engine:prod",
							Ports: []corev1.ContainerPort{{Name: "hazelcast", ContainerPort: 5801}},
							Env:   []corev1.EnvVar{{Name: "SEATUNNEL_HOME", Value: "/opt/seatunnel"}},
						},
					},
				},
			},
		},
		Status: appsv1.StatefulSetStatus{ReadyReplicas: 1},
	}

	client := fake.NewSimpleClientset(hybridSTS, legacySvc, proxyDeploy, proxySvc, dummyDeploy, dummySvc, markerOnlySTS)
	discoverer := NewDiscoverer(newTestManager(client))
	found, err := discoverer.Discover(context.Background(), 1, "e2e-adopt-mix")
	if err != nil {
		t.Fatalf("Discover failed: %v", err)
	}
	if len(found) != 2 {
		t.Fatalf("expected 2 hybrid clusters (excluding biz-dummy & stx-java-proxy-other), got %d: %+v", len(found), found)
	}

	byWorkload := map[string]*DiscoveredCluster{}
	for _, item := range found {
		byWorkload[item.HybridWorkloadName] = item
	}
	legacy := byWorkload["legacy-st-hybrid"]
	if legacy == nil {
		t.Fatalf("expected legacy-st-hybrid to be discovered, got %+v", found)
	}
	if legacy.DeploymentMode != "hybrid" {
		t.Fatalf("DeploymentMode = %q, want hybrid", legacy.DeploymentMode)
	}
	if legacy.HybridWorkloadKind != "StatefulSet" || legacy.HybridReplicas != 2 {
		t.Fatalf("unexpected hybrid workload metadata: kind=%q replicas=%d", legacy.HybridWorkloadKind, legacy.HybridReplicas)
	}
	if legacy.Image != "apache/seatunnel:3.1.0-e2e-adopt" || legacy.Version != "3.1.0" {
		t.Fatalf("unexpected image/version: image=%q version=%q", legacy.Image, legacy.Version)
	}
	if legacy.LabelSelector != "app=legacy-st" {
		t.Fatalf("LabelSelector = %q, want app=legacy-st", legacy.LabelSelector)
	}
	if legacy.MasterServiceName != "legacy-cluster-svc" || legacy.MasterServiceType != "ClusterIP" || legacy.MasterNodePort != 0 {
		t.Fatalf("unexpected service association: name=%q type=%q nodePort=%d", legacy.MasterServiceName, legacy.MasterServiceType, legacy.MasterNodePort)
	}
	if len(legacy.Services) != 1 || legacy.Services[0] != "legacy-cluster-svc" {
		t.Fatalf("unexpected Services = %v", legacy.Services)
	}
	if legacy.MasterHTTPPort != 8080 || legacy.HazelcastPort != 5801 {
		t.Fatalf("unexpected ports: http=%d hz=%d", legacy.MasterHTTPPort, legacy.HazelcastPort)
	}

	markerCluster := byWorkload["custom-engine-node"]
	if markerCluster == nil || markerCluster.DeploymentMode != "hybrid" || markerCluster.LabelSelector != "app=custom-engine" {
		t.Fatalf("expected port+marker hybrid workload custom-engine-node, got %+v", markerCluster)
	}
}

func TestDiscover_InfersMetricsPortsAndPathForHazelcast5801_5802AndHTTP18080(t *testing.T) {
	hzCM := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: "legacy23-config", Namespace: "seatunnel"},
		Data: map[string]string{
			"seatunnel.yaml": `seatunnel:
  engine:
    http:
      enable-http: false
`,
			"hazelcast-master.yaml": `hazelcast:
  network:
    rest-api:
      enabled: true
    port:
      port: 5801
`,
			"hazelcast-worker.yaml": `hazelcast:
  network:
    rest-api:
      enabled: true
    port:
      port: 5802
`,
		},
	}
	legacyMaster := &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{Name: "legacy23-master", Namespace: "seatunnel"},
		Spec: appsv1.StatefulSetSpec{
			Replicas: int32ptr(1),
			Template: corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{{
						Name:  "seatunnel",
						Image: "apache/seatunnel:2.3.13",
						Ports: []corev1.ContainerPort{{Name: "hazelcast", ContainerPort: 5801}},
					}},
					Volumes: []corev1.Volume{{
						Name:         "config",
						VolumeSource: corev1.VolumeSource{ConfigMap: &corev1.ConfigMapVolumeSource{LocalObjectReference: corev1.LocalObjectReference{Name: "legacy23-config"}}},
					}},
				},
			},
		},
	}
	legacyWorker := &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{Name: "legacy23-worker", Namespace: "seatunnel"},
		Spec: appsv1.StatefulSetSpec{
			Replicas: int32ptr(2),
			Template: corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{{
						Name:  "seatunnel",
						Image: "apache/seatunnel:2.3.13",
						Ports: []corev1.ContainerPort{{Name: "hazelcast", ContainerPort: 5802}},
					}},
					Volumes: []corev1.Volume{{
						Name:         "config",
						VolumeSource: corev1.VolumeSource{ConfigMap: &corev1.ConfigMapVolumeSource{LocalObjectReference: corev1.LocalObjectReference{Name: "legacy23-config"}}},
					}},
				},
			},
		},
	}

	httpCM := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: "st31-config", Namespace: "seatunnel"},
		Data: map[string]string{
			"seatunnel.yaml": `seatunnel:
  engine:
    http:
      enable-http: true
      port: 18080
`,
			"hazelcast-master.yaml": `hazelcast:
  network:
    rest-api:
      enabled: false
    port:
      port: 15801
`,
		},
	}
	st31Master := &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{Name: "st31-master", Namespace: "seatunnel"},
		Spec: appsv1.StatefulSetSpec{
			Replicas: int32ptr(1),
			Template: corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{{
						Name:  "seatunnel",
						Image: "apache/seatunnel:3.1.0",
						Ports: []corev1.ContainerPort{
							{Name: "hazelcast", ContainerPort: 15801},
							{Name: "http", ContainerPort: 18080},
						},
					}},
					Volumes: []corev1.Volume{{
						Name:         "config",
						VolumeSource: corev1.VolumeSource{ConfigMap: &corev1.ConfigMapVolumeSource{LocalObjectReference: corev1.LocalObjectReference{Name: "st31-config"}}},
					}},
				},
			},
		},
	}
	st31Worker := &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{Name: "st31-worker", Namespace: "seatunnel"},
		Spec: appsv1.StatefulSetSpec{
			Replicas: int32ptr(2),
			Template: corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{{
						Name:  "seatunnel",
						Image: "apache/seatunnel:3.1.0",
						Ports: []corev1.ContainerPort{{Name: "hazelcast", ContainerPort: 15801}},
					}},
					Volumes: []corev1.Volume{{
						Name:         "config",
						VolumeSource: corev1.VolumeSource{ConfigMap: &corev1.ConfigMapVolumeSource{LocalObjectReference: corev1.LocalObjectReference{Name: "st31-config"}}},
					}},
				},
			},
		},
	}

	noCMMaster := &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{Name: "nocm-master", Namespace: "seatunnel"},
		Spec: appsv1.StatefulSetSpec{
			Replicas: int32ptr(1),
			Template: corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{{
						Name:  "seatunnel",
						Image: "apache/seatunnel:2.3.12",
						Ports: []corev1.ContainerPort{{Name: "hazelcast", ContainerPort: 5801}},
					}},
				},
			},
		},
	}
	noCMWorker := &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{Name: "nocm-worker", Namespace: "seatunnel"},
		Spec: appsv1.StatefulSetSpec{
			Replicas: int32ptr(1),
			Template: corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{{
						Name:  "seatunnel",
						Image: "apache/seatunnel:2.3.12",
						Ports: []corev1.ContainerPort{{Name: "hazelcast", ContainerPort: 5802}},
					}},
				},
			},
		},
	}

	client := fake.NewSimpleClientset(hzCM, legacyMaster, legacyWorker, httpCM, st31Master, st31Worker, noCMMaster, noCMWorker)
	found, err := NewDiscoverer(newTestManager(client)).Discover(context.Background(), 1, "seatunnel")
	if err != nil {
		t.Fatalf("Discover failed: %v", err)
	}
	byName := map[string]*DiscoveredCluster{}
	for _, g := range found {
		byName[g.BaseName] = g
	}

	l23 := byName["legacy23"]
	if l23 == nil || l23.MetricsPath != "/hazelcast/rest/instance/metrics" || l23.MetricsPort != 5801 || l23.WorkerMetricsPort != 5802 {
		t.Fatalf("legacy23 metrics inference wrong: %+v", l23)
	}
	s31 := byName["st31"]
	if s31 == nil || s31.MetricsPath != "/metrics" || s31.MetricsPort != 18080 || s31.WorkerMetricsPort != 18080 || s31.MasterHTTPPort != 18080 {
		t.Fatalf("st31 metrics inference wrong: %+v", s31)
	}
	ncm := byName["nocm"]
	if ncm == nil || ncm.MetricsPath != "/hazelcast/rest/instance/metrics" || ncm.MetricsPort != 5801 || ncm.WorkerMetricsPort != 5802 {
		t.Fatalf("nocm container-port fallback inference wrong: %+v", ncm)
	}
}
