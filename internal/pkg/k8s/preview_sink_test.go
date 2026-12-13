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
	"bytes"
	"context"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestDeployAndUninstallWithPreviewSinkJar(t *testing.T) {
	ctx := context.Background()
	jarBytes := []byte("preview-sink-jar-v1")
	expectedCM := PreviewSinkConfigMapName("e2e")

	for _, mode := range []string{"separated", "hybrid"} {
		t.Run(mode, func(t *testing.T) {
			client := fake.NewSimpleClientset()
			sm := NewSessionManager(newTestManager(client))
			cfg := testSessionConfig()
			cfg.DeploymentMode = mode
			if mode == "hybrid" {
				cfg.HybridReplicas = 2
			}

			if _, err := sm.Deploy(ctx, &DeployOptions{
				Config:              cfg,
				ClusterCode:         "e2e",
				ClusterID:           42,
				PreviewSinkJarBytes: jarBytes,
			}); err != nil {
				t.Fatalf("Deploy error: %v", err)
			}

			cm, err := client.CoreV1().ConfigMaps("e2e-ns").Get(ctx, expectedCM, metav1.GetOptions{})
			if err != nil {
				t.Fatalf("get preview sink configmap: %v", err)
			}
			if !bytes.Equal(cm.BinaryData[PreviewSinkJarFileKey], jarBytes) {
				t.Fatalf("unexpected jar binary data length=%d", len(cm.BinaryData[PreviewSinkJarFileKey]))
			}
			if cm.Annotations[previewSinkSHAAnnotation] == "" {
				t.Fatalf("expected %s annotation on preview sink configmap", previewSinkSHAAnnotation)
			}

			stsNames := []string{"e2e-master", "e2e-worker"}
			if mode == "hybrid" {
				stsNames = []string{"e2e-master-hybrid"}
			}
			for _, stsName := range stsNames {
				sts, getErr := client.AppsV1().StatefulSets("e2e-ns").Get(ctx, stsName, metav1.GetOptions{})
				if getErr != nil {
					t.Fatalf("get statefulset %s: %v", stsName, getErr)
				}
				if !podSpecHasPreviewSinkMount(&sts.Spec.Template.Spec, expectedCM, stsName) {
					t.Fatalf("statefulset %s missing preview sink mount: volumes=%+v mounts=%+v",
						stsName, sts.Spec.Template.Spec.Volumes, sts.Spec.Template.Spec.Containers[0].VolumeMounts)
				}
			}

			if err := sm.Uninstall(ctx, cfg, "e2e"); err != nil {
				t.Fatalf("Uninstall error: %v", err)
			}
			if _, err := client.CoreV1().ConfigMaps("e2e-ns").Get(ctx, expectedCM, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
				t.Fatalf("expected preview sink configmap to be deleted on Uninstall, got err=%v", err)
			}
		})
	}
}

func TestDeployWithoutPreviewSinkJarSkipsMount(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset()
	sm := NewSessionManager(newTestManager(client))
	cfg := testSessionConfig()

	if _, err := sm.Deploy(ctx, &DeployOptions{
		Config:      cfg,
		ClusterCode: "plain",
		ClusterID:   9,
	}); err != nil {
		t.Fatalf("Deploy error: %v", err)
	}

	cmName := PreviewSinkConfigMapName("plain")
	if _, err := client.CoreV1().ConfigMaps("e2e-ns").Get(ctx, cmName, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("expected no preview sink configmap without PreviewSinkJarBytes, got err=%v", err)
	}
	masterSTS, err := client.AppsV1().StatefulSets("e2e-ns").Get(ctx, "plain-master", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get master sts: %v", err)
	}
	if podSpecHasPreviewSinkMount(&masterSTS.Spec.Template.Spec, cmName, "plain-master") {
		t.Fatalf("did not expect preview sink mount without PreviewSinkJarBytes")
	}
}

func TestReconcileAndAttachSessionPreviewSink(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset()
	sm := NewSessionManager(newTestManager(client))
	cfg := testSessionConfig()
	cfg.DeploymentMode = "hybrid"
	cfg.HybridReplicas = 2

	if _, err := sm.Deploy(ctx, &DeployOptions{
		Config:      cfg,
		ClusterCode: "hyb",
		ClusterID:   77,
	}); err != nil {
		t.Fatalf("Deploy error: %v", err)
	}

	jarV1 := []byte("preview-jar-bytes-v1")
	cmName := PreviewSinkConfigMapName("hyb")

	client.ClearActions()
	recUnmounted, err := sm.ReconcileSessionPreviewSinkConfigMap(ctx, cfg, "hyb", 77, jarV1)
	if err != nil {
		t.Fatalf("ReconcileSessionPreviewSinkConfigMap on unmounted error: %v", err)
	}
	if recUnmounted {
		t.Fatalf("expected unmounted cluster reconcile to skip StatefulSet mutation")
	}
	for _, act := range client.Actions() {
		if act.GetVerb() != "get" {
			t.Fatalf("expected zero write actions for unmounted cluster reconcile, saw %s on %s", act.GetVerb(), act.GetResource().Resource)
		}
	}
	if _, cmErr := client.CoreV1().ConfigMaps("e2e-ns").Get(ctx, cmName, metav1.GetOptions{}); !apierrors.IsNotFound(cmErr) {
		t.Fatalf("expected no preview sink configmap created by reconcile on unmounted cluster, got err=%v", cmErr)
	}

	changed, err := sm.AttachSessionPreviewSink(ctx, cfg, "hyb", 77, jarV1, "")
	if err != nil {
		t.Fatalf("AttachSessionPreviewSink error: %v", err)
	}
	if !changed {
		t.Fatalf("expected AttachSessionPreviewSink to create ConfigMap and patch StatefulSet")
	}
	sts, err := client.AppsV1().StatefulSets("e2e-ns").Get(ctx, "hyb-master-hybrid", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get statefulset: %v", err)
	}
	if !podSpecHasPreviewSinkMount(&sts.Spec.Template.Spec, cmName, "hyb-master-hybrid") {
		t.Fatalf("expected preview sink mount on hybrid statefulset after attach")
	}

	client.ClearActions()
	changed2, err := sm.ReconcileSessionPreviewSinkConfigMap(ctx, cfg, "hyb", 77, jarV1)
	if err != nil {
		t.Fatalf("second ReconcileSessionPreviewSinkConfigMap error: %v", err)
	}
	if changed2 {
		t.Fatalf("expected idempotent reconcile to report changed=false")
	}
	for _, act := range client.Actions() {
		if act.GetVerb() != "get" {
			t.Fatalf("expected zero write actions when up-to-date, saw %s on %s", act.GetVerb(), act.GetResource().Resource)
		}
	}

	client.ClearActions()
	jarV2 := []byte("preview-jar-bytes-v2-updated")
	changed3, err := sm.ReconcileSessionPreviewSinkConfigMap(ctx, cfg, "hyb", 77, jarV2)
	if err != nil {
		t.Fatalf("third ReconcileSessionPreviewSinkConfigMap error: %v", err)
	}
	if !changed3 {
		t.Fatalf("expected updated jar bytes to trigger ConfigMap update")
	}
	for _, act := range client.Actions() {
		if act.GetVerb() != "get" && act.GetResource().Resource == "statefulsets" {
			t.Fatalf("expected no StatefulSet write during ConfigMap reconcile, saw %s", act.GetVerb())
		}
	}
	updatedCM, err := client.CoreV1().ConfigMaps("e2e-ns").Get(ctx, cmName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get updated configmap: %v", err)
	}
	if !bytes.Equal(updatedCM.BinaryData[PreviewSinkJarFileKey], jarV2) {
		t.Fatalf("expected configmap binaryData updated to jarV2")
	}

	sepClient := fake.NewSimpleClientset()
	sepSM := NewSessionManager(newTestManager(sepClient))
	sepCfg := testSessionConfig()
	if _, err := sepSM.Deploy(ctx, &DeployOptions{Config: sepCfg, ClusterCode: "sep", ClusterID: 80}); err != nil {
		t.Fatalf("Deploy sep error: %v", err)
	}
	roleChanged, roleErr := sepSM.AttachSessionPreviewSink(ctx, sepCfg, "sep", 80, jarV1, "worker")
	if roleErr != nil || !roleChanged {
		t.Fatalf("AttachSessionPreviewSink worker-only failed: changed=%v err=%v", roleChanged, roleErr)
	}
	sepWorker, _ := sepClient.AppsV1().StatefulSets("e2e-ns").Get(ctx, "sep-worker", metav1.GetOptions{})
	sepMaster, _ := sepClient.AppsV1().StatefulSets("e2e-ns").Get(ctx, "sep-master", metav1.GetOptions{})
	sepCM := PreviewSinkConfigMapName("sep")
	if !podSpecHasPreviewSinkMount(&sepWorker.Spec.Template.Spec, sepCM, "sep-worker") {
		t.Fatalf("expected worker statefulset mounted on role=worker attach")
	}
	if podSpecHasPreviewSinkMount(&sepMaster.Spec.Template.Spec, sepCM, "sep-master") {
		t.Fatalf("did not expect master statefulset mutated on role=worker attach")
	}

	adopted := testSessionConfig()
	adopted.ManagementSource = ManagementSourceAdopted
	client.ClearActions()
	adoptedChanged, adoptedErr := sm.AttachSessionPreviewSink(ctx, adopted, "ext", 88, jarV1, "")
	if adoptedErr != nil || adoptedChanged {
		t.Fatalf("expected adopted cluster to be skipped cleanly, changed=%v err=%v", adoptedChanged, adoptedErr)
	}
	if len(client.Actions()) != 0 {
		t.Fatalf("expected zero K8s calls for adopted cluster, got %d", len(client.Actions()))
	}

	oversized := []byte(strings.Repeat("x", previewSinkJarMaxBytes+1))
	if _, sizeErr := sm.AttachSessionPreviewSink(ctx, cfg, "hyb", 77, oversized, ""); sizeErr == nil {
		t.Fatalf("expected oversized jar to be rejected")
	}
}

func TestCheckSessionPreviewSinkMount(t *testing.T) {
	ctx := context.Background()
	cfg := testSessionConfig()
	cfg.DeploymentMode = "hybrid"
	cmName := PreviewSinkConfigMapName("chk")

	t.Run("absent when configmap missing", func(t *testing.T) {
		client := fake.NewSimpleClientset()
		sm := NewSessionManager(newTestManager(client))
		state, err := sm.CheckSessionPreviewSinkMount(ctx, cfg, "chk")
		if err != nil {
			t.Fatalf("CheckSessionPreviewSinkMount error: %v", err)
		}
		if state != PreviewSinkMountAbsent {
			t.Fatalf("got state=%q, want %q", state, PreviewSinkMountAbsent)
		}
	})

	t.Run("rolling out when zero running pods", func(t *testing.T) {
		client := fake.NewSimpleClientset(&corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: cmName, Namespace: "e2e-ns"},
			BinaryData: map[string][]byte{PreviewSinkJarFileKey: []byte("jar")},
		})
		sm := NewSessionManager(newTestManager(client))
		state, err := sm.CheckSessionPreviewSinkMount(ctx, cfg, "chk")
		if err != nil {
			t.Fatalf("CheckSessionPreviewSinkMount error: %v", err)
		}
		if state != PreviewSinkMountRollingOut {
			t.Fatalf("got state=%q, want %q", state, PreviewSinkMountRollingOut)
		}
	})

	t.Run("rolling out when one running pod lacks mount", func(t *testing.T) {
		mountedPod := &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "chk-master-hybrid-0",
				Namespace: "e2e-ns",
				Labels:    sessionLabels("chk", 1, "hybrid"),
			},
			Spec: corev1.PodSpec{
				Volumes: []corev1.Volume{previewSinkVolume(cmName)},
				Containers: []corev1.Container{{
					Name:         "chk-master-hybrid",
					VolumeMounts: []corev1.VolumeMount{previewSinkVolumeMount()},
				}},
			},
			Status: corev1.PodStatus{Phase: corev1.PodRunning},
		}
		mountedPod.Labels[LabelEngineMemberKey] = "true"

		unmountedPod := &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "chk-master-hybrid-1",
				Namespace: "e2e-ns",
				Labels:    sessionLabels("chk", 1, "hybrid"),
			},
			Spec: corev1.PodSpec{
				Containers: []corev1.Container{{Name: "chk-master-hybrid"}},
			},
			Status: corev1.PodStatus{Phase: corev1.PodRunning},
		}
		unmountedPod.Labels[LabelEngineMemberKey] = "true"

		client := fake.NewSimpleClientset(
			&corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{Name: cmName, Namespace: "e2e-ns"},
				BinaryData: map[string][]byte{PreviewSinkJarFileKey: []byte("jar")},
			},
			mountedPod,
			unmountedPod,
		)
		sm := NewSessionManager(newTestManager(client))
		state, err := sm.CheckSessionPreviewSinkMount(ctx, cfg, "chk")
		if err != nil {
			t.Fatalf("CheckSessionPreviewSinkMount error: %v", err)
		}
		if state != PreviewSinkMountRollingOut {
			t.Fatalf("got state=%q, want %q", state, PreviewSinkMountRollingOut)
		}
	})

	t.Run("ready when configmap present and all running pods mounted", func(t *testing.T) {
		pod := &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "chk-master-hybrid-0",
				Namespace: "e2e-ns",
				Labels:    sessionLabels("chk", 1, "hybrid"),
			},
			Spec: corev1.PodSpec{
				Volumes: []corev1.Volume{previewSinkVolume(cmName)},
				Containers: []corev1.Container{{
					Name:         "chk-master-hybrid",
					VolumeMounts: []corev1.VolumeMount{previewSinkVolumeMount()},
				}},
			},
			Status: corev1.PodStatus{Phase: corev1.PodRunning},
		}
		pod.Labels[LabelEngineMemberKey] = "true"

		client := fake.NewSimpleClientset(
			&corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{Name: cmName, Namespace: "e2e-ns"},
				BinaryData: map[string][]byte{PreviewSinkJarFileKey: []byte("jar")},
			},
			&appsv1.StatefulSet{
				ObjectMeta: metav1.ObjectMeta{Name: "chk-master-hybrid", Namespace: "e2e-ns"},
			},
			pod,
		)
		sm := NewSessionManager(newTestManager(client))
		state, err := sm.CheckSessionPreviewSinkMount(ctx, cfg, "chk")
		if err != nil {
			t.Fatalf("CheckSessionPreviewSinkMount error: %v", err)
		}
		if state != PreviewSinkMountReady {
			t.Fatalf("got state=%q, want %q", state, PreviewSinkMountReady)
		}
	})
}
