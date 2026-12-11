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
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func intPtr(v int) *int       { return &v }
func strPtr(v string) *string { return &v }

func TestSessionWorkloadSpecReadUpdateAndProxySync(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "e2e-ns"}})
	mgr := newTestManager(client)
	sm := NewSessionManager(mgr)
	pm := NewJavaProxyManager(mgr, fakeJarLoader)

	cfg := testSessionConfig()
	cfg.MasterWorkloadName = "e2e-master"
	cfg.WorkerWorkloadName = "e2e-worker"
	cfg.ConfigMapName = "e2e-configs"
	cfg.Resources = SessionResources{
		Master: ResourceRequirement{CPU: "0.5", Memory: "2048Mi"},
		Worker: ResourceRequirement{CPU: "1", Memory: "2048Mi"},
	}
	cfg.NodeSelector = map[string]string{"pool": "shared"}
	cfg.Tolerations = []Toleration{{Key: "dedicated", Operator: "Equal", Value: "st", Effect: "NoSchedule"}}

	if _, err := sm.Deploy(ctx, &DeployOptions{ClusterID: 42, ClusterCode: "e2e", Config: cfg}); err != nil {
		t.Fatalf("Deploy failed: %v", err)
	}
	if _, err := pm.EnsureProxy(ctx, cfg, "e2e", 42, "v1"); err != nil {
		t.Fatalf("EnsureProxy failed: %v", err)
	}

	spec, err := sm.GetWorkloadSpec(ctx, cfg)
	if err != nil {
		t.Fatalf("GetWorkloadSpec failed: %v", err)
	}
	if !spec.JVMEditable {
		t.Fatalf("expected JVMEditable=true for stx_deployed cluster")
	}
	if spec.SplitNodeScheduling {
		t.Fatalf("expected unified scheduling when master and worker match")
	}
	if spec.Master == nil || spec.Master.Replicas != 1 || spec.Master.CPU != "0.5" || spec.Master.Memory != "2048Mi" || spec.Master.HeapMB != 0 {
		t.Fatalf("unexpected master spec: %#v", spec.Master)
	}
	if spec.Worker == nil || spec.Worker.Replicas != 2 || spec.Worker.CPU != "1" || spec.Worker.Memory != "2048Mi" {
		t.Fatalf("unexpected worker spec: %#v", spec.Worker)
	}
	if spec.NodeSelector["pool"] != "shared" || len(spec.Tolerations) != 1 {
		t.Fatalf("unexpected unified scheduling: sel=%#v tols=%#v", spec.NodeSelector, spec.Tolerations)
	}

	emptySel := map[string]string{}
	masterSel := map[string]string{"role": "master"}
	workerSel := map[string]string{"role": "worker"}
	masterTols := []Toleration{{Key: "dedicated", Operator: "Equal", Value: "master", Effect: "NoSchedule"}}
	workerTols := []Toleration{{Key: "gpu", Operator: "Exists", Effect: "NoSchedule"}}

	updated, err := sm.UpdateWorkloadSpec(ctx, cfg, &SessionWorkloadSpecUpdate{
		ServiceAccount: strPtr("custom-sa"),
		Master: &SessionRoleWorkloadUpdate{
			Replicas: intPtr(2),
			CPU:      strPtr("1"),
			Memory:   strPtr("4096Mi"),
			HeapMB:   intPtr(2560),
		},
		Worker: &SessionRoleWorkloadUpdate{
			Replicas: intPtr(4),
			CPU:      strPtr("2"),
			Memory:   strPtr("4096Mi"),
		},
		NodeSelector:       &emptySel,
		MasterNodeSelector: &masterSel,
		WorkerNodeSelector: &workerSel,
		MasterTolerations:  &masterTols,
		WorkerTolerations:  &workerTols,
	})
	if err != nil {
		t.Fatalf("UpdateWorkloadSpec failed: %v", err)
	}
	if !updated.SplitNodeScheduling {
		t.Fatalf("expected SplitNodeScheduling=true after master/worker split")
	}
	if updated.ServiceAccount != "custom-sa" {
		t.Fatalf("expected ServiceAccount=custom-sa, got %q", updated.ServiceAccount)
	}
	if updated.Master.Replicas != 2 || updated.Master.CPU != "1" || updated.Master.Memory != "4096Mi" || updated.Master.HeapMB != 2560 {
		t.Fatalf("unexpected updated master spec: %#v", updated.Master)
	}
	if updated.Worker.Replicas != 4 || updated.Worker.CPU != "2" || updated.Worker.Memory != "4096Mi" {
		t.Fatalf("unexpected updated worker spec: %#v", updated.Worker)
	}
	if updated.MasterNodeSelector["role"] != "master" || updated.WorkerNodeSelector["role"] != "worker" {
		t.Fatalf("unexpected split node selectors: master=%#v worker=%#v", updated.MasterNodeSelector, updated.WorkerNodeSelector)
	}

	cm, err := client.CoreV1().ConfigMaps("e2e-ns").Get(ctx, "e2e-configs", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get configmap: %v", err)
	}
	if !strings.Contains(cm.Data["jvm_master_options"], "-Xms2560m -Xmx2560m") {
		t.Fatalf("expected updated master jvm options, got:\n%s", cm.Data["jvm_master_options"])
	}
	if !strings.Contains(cm.Data["jvm_worker_options"], "-Xms3072m -Xmx3072m") {
		t.Fatalf("expected auto-scaled worker jvm options (75%% of 4096Mi = 3072m), got:\n%s", cm.Data["jvm_worker_options"])
	}

	if err := sm.PatchProxyScheduling(ctx, cfg, "stx-java-proxy-e2e", strPtr("custom-sa"), masterSel, masterTols); err != nil {
		t.Fatalf("PatchProxyScheduling failed: %v", err)
	}
	proxyDep, err := client.AppsV1().Deployments("e2e-ns").Get(ctx, "stx-java-proxy-e2e", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get proxy deployment: %v", err)
	}
	if proxyDep.Spec.Template.Spec.NodeSelector["role"] != "master" {
		t.Fatalf("expected proxy to inherit master nodeSelector, got %#v", proxyDep.Spec.Template.Spec.NodeSelector)
	}
	if len(proxyDep.Spec.Template.Spec.Tolerations) != 1 || proxyDep.Spec.Template.Spec.Tolerations[0].Value != "master" {
		t.Fatalf("expected proxy to inherit master tolerations, got %#v", proxyDep.Spec.Template.Spec.Tolerations)
	}
	if proxyDep.Spec.Template.Spec.ServiceAccountName != "custom-sa" {
		t.Fatalf("expected proxy to inherit ServiceAccount, got %q", proxyDep.Spec.Template.Spec.ServiceAccountName)
	}
}

func TestAdoptedDeploymentPartialUpdatePreservesExternalFields(t *testing.T) {
	ctx := context.Background()
	masterDep := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "ext-master", Namespace: "prod"},
		Spec: appsv1.DeploymentSpec{
			Replicas: int32ptr(1),
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Annotations: map[string]string{"prometheus.io/scrape": "true"},
				},
				Spec: corev1.PodSpec{
					ServiceAccountName: "ext-sa",
					NodeSelector:       map[string]string{"zone": "a"},
					Volumes: []corev1.Volume{
						{Name: "custom-data", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}},
					},
					Containers: []corev1.Container{
						{
							Name:  "sidecar-metrics",
							Image: "prom/exporter:latest",
						},
						{
							Name:    "seatunnel",
							Image:   "apache/seatunnel:3.1.0",
							Command: []string{"/opt/seatunnel/bin/seatunnel-cluster.sh", "-r", "master"},
							Env:     []corev1.EnvVar{{Name: "CUSTOM_TOKEN", Value: "keep-me"}},
							Resources: corev1.ResourceRequirements{
								Requests: corev1.ResourceList{
									corev1.ResourceCPU:    resource.MustParse("500m"),
									corev1.ResourceMemory: resource.MustParse("2Gi"),
								},
								Limits: corev1.ResourceList{
									corev1.ResourceCPU:    resource.MustParse("500m"),
									corev1.ResourceMemory: resource.MustParse("2Gi"),
								},
							},
						},
					},
				},
			},
		},
	}
	workerSTS := &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{Name: "ext-worker", Namespace: "prod"},
		Spec: appsv1.StatefulSetSpec{
			Replicas: int32ptr(3),
			Template: corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					ServiceAccountName: "ext-sa",
					NodeSelector:       map[string]string{"zone": "a"},
					Containers: []corev1.Container{
						{
							Name:    "seatunnel",
							Image:   "apache/seatunnel:3.1.0",
							Command: []string{"/opt/seatunnel/bin/seatunnel-cluster.sh", "-r", "worker"},
							Resources: corev1.ResourceRequirements{
								Limits: corev1.ResourceList{
									corev1.ResourceCPU:    resource.MustParse("2"),
									corev1.ResourceMemory: resource.MustParse("4Gi"),
								},
							},
						},
					},
				},
			},
		},
	}

	client := fake.NewSimpleClientset(masterDep, workerSTS)
	sm := NewSessionManager(newTestManager(client))
	cfg := &SessionConfig{
		HostID:             1,
		Namespace:          "prod",
		ManagementSource:   ManagementSourceAdopted,
		MasterWorkloadKind: "Deployment",
		MasterWorkloadName: "ext-master",
		WorkerWorkloadKind: "StatefulSet",
		WorkerWorkloadName: "ext-worker",
	}

	spec, err := sm.GetWorkloadSpec(ctx, cfg)
	if err != nil {
		t.Fatalf("GetWorkloadSpec adopted failed: %v", err)
	}
	if spec.JVMEditable {
		t.Fatalf("expected JVMEditable=false when no ConfigMap is configured")
	}
	if spec.Master.CPU != "0.5" || spec.Master.Memory != "2048Mi" || spec.Worker.Replicas != 3 || spec.Worker.Memory != "4096Mi" {
		t.Fatalf("unexpected adopted live spec: master=%#v worker=%#v", spec.Master, spec.Worker)
	}

	newSel := map[string]string{"pool": "compute"}
	_, err = sm.UpdateWorkloadSpec(ctx, cfg, &SessionWorkloadSpecUpdate{
		Master: &SessionRoleWorkloadUpdate{
			CPU:    strPtr("1"),
			Memory: strPtr("4096Mi"),
		},
		NodeSelector: &newSel,
	})
	if err != nil {
		t.Fatalf("UpdateWorkloadSpec adopted failed: %v", err)
	}

	dep, err := client.AppsV1().Deployments("prod").Get(ctx, "ext-master", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get updated adopted deployment: %v", err)
	}
	if len(dep.Spec.Template.Spec.Containers) != 2 || dep.Spec.Template.Spec.Containers[0].Name != "sidecar-metrics" {
		t.Fatalf("expected sidecar container preserved, got %#v", dep.Spec.Template.Spec.Containers)
	}
	mainContainer := dep.Spec.Template.Spec.Containers[1]
	if len(mainContainer.Env) != 1 || mainContainer.Env[0].Name != "CUSTOM_TOKEN" || mainContainer.Env[0].Value != "keep-me" {
		t.Fatalf("expected custom env preserved, got %#v", mainContainer.Env)
	}
	if len(dep.Spec.Template.Spec.Volumes) != 1 || dep.Spec.Template.Spec.Volumes[0].Name != "custom-data" {
		t.Fatalf("expected custom volumes preserved, got %#v", dep.Spec.Template.Spec.Volumes)
	}
	if dep.Spec.Template.Annotations["prometheus.io/scrape"] != "true" {
		t.Fatalf("expected custom pod annotations preserved, got %#v", dep.Spec.Template.Annotations)
	}
	if dep.Spec.Template.Spec.NodeSelector["pool"] != "compute" {
		t.Fatalf("expected updated nodeSelector, got %#v", dep.Spec.Template.Spec.NodeSelector)
	}
	if got := mainContainer.Resources.Limits[corev1.ResourceMemory]; formatMemoryQuantity(got) != "4096Mi" {
		t.Fatalf("expected updated master memory 4096Mi, got %s", got.String())
	}

	if _, err := sm.UpdateWorkloadSpec(ctx, cfg, &SessionWorkloadSpecUpdate{
		Master: &SessionRoleWorkloadUpdate{HeapMB: intPtr(1024)},
	}); err == nil {
		t.Fatalf("expected error when editing heap on cluster with JVMEditable=false")
	}
}

func TestAdoptedClusterWithConfigMapPreservesCustomJVMFlags(t *testing.T) {
	ctx := context.Background()
	sts := &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{Name: "my-hybrid", Namespace: "prod"},
		Spec: appsv1.StatefulSetSpec{
			Replicas: int32ptr(2),
			Template: corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{
						{
							Name:  "seatunnel",
							Image: "apache/seatunnel:3.1.0",
							Resources: corev1.ResourceRequirements{
								Limits: corev1.ResourceList{
									corev1.ResourceCPU:    resource.MustParse("2"),
									corev1.ResourceMemory: resource.MustParse("4Gi"),
								},
							},
						},
					},
				},
			},
		},
	}
	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: "my-hybrid-cfg", Namespace: "prod"},
		Data: map[string]string{
			"jvm_options": "-Xms2g -Xmx2g\n-XX:+UseZGC\n-Dcustom.flag=keep\n",
		},
	}
	client := fake.NewSimpleClientset(sts, cm)
	sm := NewSessionManager(newTestManager(client))
	cfg := &SessionConfig{
		HostID:             1,
		Namespace:          "prod",
		DeploymentMode:     "hybrid",
		ManagementSource:   ManagementSourceAdopted,
		HybridWorkloadName: "my-hybrid",
		ConfigMapName:      "my-hybrid-cfg",
	}

	spec, err := sm.GetWorkloadSpec(ctx, cfg)
	if err != nil {
		t.Fatalf("GetWorkloadSpec failed: %v", err)
	}
	if !spec.JVMEditable || spec.Hybrid == nil || spec.Hybrid.HeapMB != 2048 {
		t.Fatalf("expected JVMEditable=true and HeapMB=2048, got %#v", spec)
	}

	updated, err := sm.UpdateWorkloadSpec(ctx, cfg, &SessionWorkloadSpecUpdate{
		Hybrid: &SessionRoleWorkloadUpdate{HeapMB: intPtr(3072)},
	})
	if err != nil {
		t.Fatalf("UpdateWorkloadSpec failed: %v", err)
	}
	if updated.Hybrid.HeapMB != 3072 {
		t.Fatalf("expected updated HeapMB=3072, got %d", updated.Hybrid.HeapMB)
	}
	afterCM, err := client.CoreV1().ConfigMaps("prod").Get(ctx, "my-hybrid-cfg", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get configmap: %v", err)
	}
	if !strings.Contains(afterCM.Data["jvm_options"], "-Xms3072m -Xmx3072m") ||
		!strings.Contains(afterCM.Data["jvm_options"], "-XX:+UseZGC") ||
		!strings.Contains(afterCM.Data["jvm_options"], "-Dcustom.flag=keep") {
		t.Fatalf("expected custom jvm flags preserved alongside updated heap, got:\n%s", afterCM.Data["jvm_options"])
	}
}

func TestSessionWorkloadSpecValidationErrors(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "e2e-ns"}})
	sm := NewSessionManager(newTestManager(client))
	cfg := testSessionConfig()
	cfg.MasterWorkloadName = "e2e-master"
	cfg.WorkerWorkloadName = "e2e-worker"
	cfg.ConfigMapName = "e2e-configs"
	cfg.Resources = SessionResources{
		Master: ResourceRequirement{CPU: "0.5", Memory: "2048Mi"},
		Worker: ResourceRequirement{CPU: "1", Memory: "2048Mi"},
	}
	if _, err := sm.Deploy(ctx, &DeployOptions{ClusterID: 42, ClusterCode: "e2e", Config: cfg}); err != nil {
		t.Fatalf("Deploy failed: %v", err)
	}

	if _, err := sm.UpdateWorkloadSpec(ctx, cfg, &SessionWorkloadSpecUpdate{
		Master: &SessionRoleWorkloadUpdate{HeapMB: intPtr(1900)},
	}); err == nil || !strings.Contains(err.Error(), "80%") {
		t.Fatalf("expected heap > 80%% rejection, got %v", err)
	}

	badSel := map[string]string{"bad key!": "v"}
	if _, err := sm.UpdateWorkloadSpec(ctx, cfg, &SessionWorkloadSpecUpdate{
		NodeSelector: &badSel,
	}); err == nil {
		t.Fatalf("expected invalid label key rejection")
	}

	badTols := []Toleration{{Key: "k", Operator: "Exists", Value: "nope", Effect: "NoSchedule"}}
	if _, err := sm.UpdateWorkloadSpec(ctx, cfg, &SessionWorkloadSpecUpdate{
		Tolerations: &badTols,
	}); err == nil {
		t.Fatalf("expected invalid toleration rejection")
	}

	if _, err := sm.UpdateWorkloadSpec(ctx, cfg, &SessionWorkloadSpecUpdate{
		Worker: &SessionRoleWorkloadUpdate{Memory: strPtr("128Mi")},
	}); err == nil {
		t.Fatalf("expected memory below 256Mi rejection")
	}
}
