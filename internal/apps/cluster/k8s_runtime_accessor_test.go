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
	"time"

	"github.com/LeonYoah/stx/internal/pkg/infra"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestK8sRuntimeAccessorUnified(t *testing.T) {
	ctx := context.Background()
	t0 := metav1.NewTime(time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC))
	t1 := metav1.NewTime(time.Date(2026, 11, 28, 9, 5, 0, 0, time.UTC))

	cs := fake.NewSimpleClientset(
		&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "seatunnel-application", Namespace: "app-ns"}},
		&corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: "sess-cm", Namespace: "sess-ns"},
			Data:       map[string]string{"seatunnel.yaml": "seatunnel:\n  engine:\n    backup-count: 1\n"},
		},
		&corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: "ext-app-cm", Namespace: "app-ns"},
			Data:       map[string]string{"seatunnel.yaml": "seatunnel:\n  engine:\n    backup-count: 2\n"},
		},
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:              "sess-master-0",
				Namespace:         "sess-ns",
				CreationTimestamp: t0,
				Labels: map[string]string{
					k8s.LabelClusterCodeKey: "sesscode",
					k8s.LabelComponentKey:   "master",
				},
			},
			Status: corev1.PodStatus{
				Phase:     corev1.PodRunning,
				PodIP:     "10.0.1.10",
				StartTime: &t0,
				Conditions: []corev1.PodCondition{
					{Type: corev1.PodReady, Status: corev1.ConditionTrue},
				},
			},
		},
		&corev1.Event{
			ObjectMeta:     metav1.ObjectMeta{Name: "ev-sess", Namespace: "sess-ns"},
			Type:           corev1.EventTypeWarning,
			Reason:         "BackOff",
			Message:        "Back-off restarting failed container",
			InvolvedObject: corev1.ObjectReference{Kind: "Pod", Name: "sess-master-0"},
			LastTimestamp:  t1,
			Count:          2,
		},
		&corev1.Event{
			ObjectMeta:     metav1.ObjectMeta{Name: "ev-other", Namespace: "sess-ns"},
			Type:           corev1.EventTypeWarning,
			Reason:         "Failed",
			Message:        "unrelated pod",
			InvolvedObject: corev1.ObjectReference{Kind: "Pod", Name: "other-app-pod"},
			LastTimestamp:  t1,
			Count:          1,
		},
		&batchv1.Job{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "run-app-01",
				Namespace: "app-ns",
				Labels: map[string]string{
					k8s.AppLabelApplicationID: "run-app-01",
				},
			},
			Status: batchv1.JobStatus{Active: 1},
		},
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:              "run-app-01-master-xyz",
				Namespace:         "app-ns",
				CreationTimestamp: t0,
				Labels: map[string]string{
					k8s.AppLabelApplicationID: "run-app-01",
					k8s.AppLabelRole:          "master",
				},
			},
			Status: corev1.PodStatus{
				Phase:     corev1.PodRunning,
				PodIP:     "10.0.2.10",
				StartTime: &t0,
				Conditions: []corev1.PodCondition{
					{Type: corev1.PodReady, Status: corev1.ConditionTrue},
				},
			},
		},
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:              "run-app-01-worker-0",
				Namespace:         "app-ns",
				CreationTimestamp: t0,
				Labels: map[string]string{
					k8s.AppLabelApplicationID: "run-app-01",
					k8s.AppLabelRole:          "worker",
				},
			},
			Status: corev1.PodStatus{
				Phase:     corev1.PodRunning,
				PodIP:     "10.0.2.11",
				StartTime: &t0,
				Conditions: []corev1.PodCondition{
					{Type: corev1.PodReady, Status: corev1.ConditionTrue},
				},
			},
		},
		&corev1.Event{
			ObjectMeta:     metav1.ObjectMeta{Name: "ev-app-warn", Namespace: "app-ns"},
			Type:           corev1.EventTypeWarning,
			Reason:         "FailedScheduling",
			Message:        "0/3 nodes available",
			InvolvedObject: corev1.ObjectReference{Kind: "Pod", Name: "run-app-01-worker-0"},
			LastTimestamp:  t1,
			Count:          3,
		},
		&corev1.Event{
			ObjectMeta:     metav1.ObjectMeta{Name: "ev-app-normal", Namespace: "app-ns"},
			Type:           corev1.EventTypeNormal,
			Reason:         "Started",
			Message:        "Started container",
			InvolvedObject: corev1.ObjectReference{Kind: "Pod", Name: "run-app-01-master-xyz"},
			LastTimestamp:  t1,
			Count:          1,
		},
	)

	svc := setupK8sAppTestService(t, cs)
	var accessor K8sRuntimeAccessor = svc

	hostID := uint(1)
	sessCluster := &Cluster{
		Name:        "sess-1",
		ClusterCode: "sesscode",
		InfraType:   string(infra.TypeK8sSession),
		K8sHostID:   &hostID,
		Config: ClusterConfig{
			"kubernetes": map[string]interface{}{
				"host_id":              1,
				"namespace":            "sess-ns",
				"configmap_name":       "sess-cm",
				"master_workload_name": "sess-master",
			},
		},
	}
	if err := svc.repo.Create(ctx, sessCluster); err != nil {
		t.Fatalf("create session cluster: %v", err)
	}

	if hid, ns, ok := accessor.ResolveK8sHostAndNamespace(&Cluster{InfraType: string(infra.TypeBareMetal)}); ok || hid != 0 || ns != "" {
		t.Fatalf("expected bare_metal resolve false, got hid=%d ns=%q ok=%v", hid, ns, ok)
	}
	if hid, ns, ok := accessor.ResolveK8sHostAndNamespace(sessCluster); !ok || hid != 1 || ns != "sess-ns" {
		t.Fatalf("session resolve mismatch: hid=%d ns=%q ok=%v", hid, ns, ok)
	}

	sessPods, err := accessor.ListK8sRuntimePods(ctx, sessCluster)
	if err != nil || len(sessPods) != 1 || sessPods[0].Name != "sess-master-0" {
		t.Fatalf("session pods mismatch: pods=%+v err=%v", sessPods, err)
	}
	sessSource, sessFiles, err := accessor.ReadK8sEffectiveConfigFiles(ctx, sessCluster)
	if err != nil || sessSource != K8sConfigSourceConfigMap || !strings.Contains(sessFiles["seatunnel.yaml"], "backup-count: 1") {
		t.Fatalf("session config mismatch: source=%q files=%+v err=%v", sessSource, sessFiles, err)
	}
	sessEvents, err := accessor.ListK8sWarningEvents(ctx, sessCluster, sessPods)
	if err != nil || len(sessEvents) != 1 || sessEvents[0].InvolvedName != "sess-master-0" {
		t.Fatalf("session warning events mismatch: events=%+v err=%v", sessEvents, err)
	}

	imgDefaultRes, err := svc.CreateK8sApplicationTemplate(ctx, &K8sAppTemplateRequest{
		Name:           "acc-img-default",
		ClusterCode:    "accimgdef",
		HostID:         1,
		Namespace:      "app-ns",
		Image:          "apache/seatunnel:3.1.1",
		ServiceAccount: "seatunnel-application",
		ConfigSource:   k8s.ApplicationConfigSource{Mode: k8s.ConfigSourceImageDefault},
		JavaProxyMode:  string(k8s.JavaProxyModeDisabled),
	})
	if err != nil {
		t.Fatalf("create image_default template: %v", err)
	}
	tplPods, err := accessor.ListK8sRuntimePods(ctx, imgDefaultRes.Cluster)
	if err != nil || len(tplPods) != 0 {
		t.Fatalf("expected empty pods for template, got len=%d err=%v", len(tplPods), err)
	}
	if _, err := accessor.ReadK8sPodLogs(ctx, imgDefaultRes.Cluster, "any-pod", 50, nil); err == nil {
		t.Fatalf("expected error reading logs from app template")
	}
	imgSrc, imgFiles, err := accessor.ReadK8sEffectiveConfigFiles(ctx, imgDefaultRes.Cluster)
	if err != nil || imgSrc != K8sConfigSourceImageDefault || len(imgFiles) != 0 {
		t.Fatalf("expected image_default empty files without error, got src=%q files=%+v err=%v", imgSrc, imgFiles, err)
	}
	tplEvents, err := accessor.ListK8sWarningEvents(ctx, imgDefaultRes.Cluster, nil)
	if err != nil || len(tplEvents) != 0 {
		t.Fatalf("expected empty warning events for template, got %+v err=%v", tplEvents, err)
	}

	extRes, err := svc.CreateK8sApplicationTemplate(ctx, &K8sAppTemplateRequest{
		Name:           "acc-ext-tpl",
		ClusterCode:    "accexttpl",
		HostID:         1,
		Namespace:      "app-ns",
		Image:          "apache/seatunnel:3.1.1",
		ServiceAccount: "seatunnel-application",
		ConfigSource:   k8s.ApplicationConfigSource{Mode: k8s.ConfigSourceExternalRef, ConfigMapName: "ext-app-cm"},
		JavaProxyMode:  string(k8s.JavaProxyModeDisabled),
	})
	if err != nil {
		t.Fatalf("create external_ref template: %v", err)
	}
	inst, err := svc.RegisterEphemeralAppCluster(ctx, &RegisterEphemeralAppClusterRequest{
		TemplateClusterID: extRes.Cluster.ID,
		SyncJobInstanceID: 55,
		ApplicationID:     "run-app-01",
		HostID:            1,
		Namespace:         "app-ns",
		AccessMode:        k8s.AccessModeInCluster,
		Version:           "3.1.1",
		Image:             "apache/seatunnel:3.1.1",
	})
	if err != nil {
		t.Fatalf("register ephemeral instance: %v", err)
	}

	if hid, ns, ok := accessor.ResolveK8sHostAndNamespace(inst); !ok || hid != 1 || ns != "app-ns" {
		t.Fatalf("instance resolve mismatch: hid=%d ns=%q ok=%v", hid, ns, ok)
	}
	appPods, err := accessor.ListK8sRuntimePods(ctx, inst)
	if err != nil || len(appPods) != 2 {
		t.Fatalf("expected 2 runtime pods for app instance, got %+v err=%v", appPods, err)
	}
	for _, p := range appPods {
		if p.StartedAt.IsZero() {
			t.Fatalf("expected non-zero StartedAt on app instance pod %s", p.Name)
		}
	}
	if _, err := accessor.ReadK8sPodLogs(ctx, inst, "foreign-pod-0", 10, nil); err == nil {
		t.Fatalf("expected ReadK8sPodLogs to reject pod not belonging to app instance")
	}
	instSrc, instFiles, err := accessor.ReadK8sEffectiveConfigFiles(ctx, inst)
	if err != nil || instSrc != K8sConfigSourceExternalRef || !strings.Contains(instFiles["seatunnel.yaml"], "backup-count: 2") {
		t.Fatalf("expected app instance to inherit parent template external_ref config, got src=%q files=%+v err=%v", instSrc, instFiles, err)
	}
	appEvents, err := accessor.ListK8sWarningEvents(ctx, inst, appPods)
	if err != nil || len(appEvents) != 1 || appEvents[0].Reason != "FailedScheduling" {
		t.Fatalf("expected 1 Warning event for app instance, got %+v err=%v", appEvents, err)
	}
}
