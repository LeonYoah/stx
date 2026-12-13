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
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/LeonYoah/stx/internal/pkg/infra"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
)

const testProxySHAAnnotation = "stx.seatunnel.apache.org/jar-sha256"

func newMultiHostFakeK8sManager(clients map[uint]kubernetes.Interface, hostErrs map[uint]error) *k8s.ClientManager {
	return k8s.NewClientManagerWithFactory(
		func(_ context.Context, hostID uint) (*k8s.Credentials, error) {
			if err, ok := hostErrs[hostID]; ok {
				return nil, err
			}
			return &k8s.Credentials{
				AuthMode: k8s.AuthModeToken,
				APIURL:   fmt.Sprintf("https://host-%d.example.local", hostID),
				Token:    fmt.Sprintf("token-%d", hostID),
			}, nil
		},
		func(cfg *rest.Config) (kubernetes.Interface, error) {
			for hostID, client := range clients {
				if cfg.Host == fmt.Sprintf("https://host-%d.example.local", hostID) {
					return client, nil
				}
			}
			return nil, fmt.Errorf("unexpected host %s", cfg.Host)
		},
	)
}

func sha256HexBytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func seedTargetStatefulSet(t *testing.T, client *fake.Clientset, ns, name, image string) {
	t.Helper()
	sts := &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns},
		Spec: appsv1.StatefulSetSpec{
			Template: corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{{
						Name:  "seatunnel",
						Image: image,
					}},
				},
			},
		},
	}
	if _, err := client.AppsV1().StatefulSets(ns).Create(context.Background(), sts, metav1.CreateOptions{}); err != nil {
		t.Fatalf("seed statefulset %s/%s: %v", ns, name, err)
	}
}

func seedManagedProxyObjects(t *testing.T, client *fake.Clientset, ns, code string, jarBytes []byte, replicas int32, includeTemplateSHA bool) {
	t.Helper()
	ctx := context.Background()
	sha := sha256HexBytes(jarBytes)
	depName, _, cmName := k8s.ProxyResourceNames(code)
	labels := map[string]string{
		k8s.LabelManagedByKey:   k8s.LabelManagedByValue,
		k8s.LabelClusterCodeKey: code,
		k8s.LabelComponentKey:   "stx-java-proxy",
	}
	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:        cmName,
			Namespace:   ns,
			Labels:      labels,
			Annotations: map[string]string{testProxySHAAnnotation: sha},
		},
		BinaryData: map[string][]byte{"stx-java-proxy.jar": jarBytes},
	}
	if _, err := client.CoreV1().ConfigMaps(ns).Create(ctx, cm, metav1.CreateOptions{}); err != nil {
		t.Fatalf("seed configmap %s/%s: %v", ns, cmName, err)
	}
	templateAnn := map[string]string{}
	if includeTemplateSHA {
		templateAnn[testProxySHAAnnotation] = sha
	}
	dep := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      depName,
			Namespace: ns,
			Labels:    labels,
		},
		Spec: appsv1.DeploymentSpec{
			Replicas: &replicas,
			Selector: &metav1.LabelSelector{MatchLabels: map[string]string{
				k8s.LabelClusterCodeKey: code,
				k8s.LabelComponentKey:   "stx-java-proxy",
			}},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels:      labels,
					Annotations: templateAnn,
				},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{{
						Name:  "stx-java-proxy",
						Image: "apache/seatunnel:3.1.0",
					}},
				},
			},
		},
	}
	if _, err := client.AppsV1().Deployments(ns).Create(ctx, dep, metav1.CreateOptions{}); err != nil {
		t.Fatalf("seed deployment %s/%s: %v", ns, depName, err)
	}
}

func TestReconcileManagedK8sJavaProxies(t *testing.T) {
	ctx := context.Background()
	oldJarV3 := []byte(strings.Repeat("o", 1024))
	newJarV3 := []byte(strings.Repeat("n", 1024))
	oldJarV2 := []byte(strings.Repeat("x", 1024))
	newJarV2 := []byte(strings.Repeat("y", 1024))

	newSHAV3 := sha256HexBytes(newJarV3)
	newSHAV2 := sha256HexBytes(newJarV2)

	healthyClient := fake.NewSimpleClientset(&corev1.ServiceAccount{
		ObjectMeta: metav1.ObjectMeta{Name: "seatunnel-runner", Namespace: "app-ns"},
		ImagePullSecrets: []corev1.LocalObjectReference{
			{Name: "corp-registry"},
		},
	})
	seedTargetStatefulSet(t, healthyClient, "sess-ns", "sess1-master", "apache/seatunnel:3.1.0")
	seedTargetStatefulSet(t, healthyClient, "sess-ns", "sess2-master", "apache/seatunnel:2.3.13")
	seedTargetStatefulSet(t, healthyClient, "sess-ns", "uptodate-master", "apache/seatunnel:3.1.0")
	seedTargetStatefulSet(t, healthyClient, "sess-ns", "stopped-master", "apache/seatunnel:3.1.0")

	seedManagedProxyObjects(t, healthyClient, "sess-ns", "sess1", oldJarV3, 1, false)
	seedManagedProxyObjects(t, healthyClient, "sess-ns", "sess2", oldJarV2, 1, true)
	seedManagedProxyObjects(t, healthyClient, "sess-ns", "uptodate", newJarV3, 1, true)
	seedManagedProxyObjects(t, healthyClient, "sess-ns", "stopped", oldJarV3, 0, true)
	seedManagedProxyObjects(t, healthyClient, "app-ns", "apptpl", oldJarV3, 1, false)

	db, cleanup := setupServiceTestDB(t)
	defer cleanup()
	repo := NewRepository(db)

	host1 := uint(1)
	hostOffline := uint(99)

	createCluster := func(c *Cluster) *Cluster {
		t.Helper()
		if err := repo.Create(ctx, c); err != nil {
			t.Fatalf("create cluster %s: %v", c.Name, err)
		}
		return c
	}

	sessV3 := createCluster(&Cluster{
		Name:        "session-v3",
		ClusterCode: "sess1",
		Version:     "3.1.0",
		Status:      ClusterStatusRunning,
		InfraType:   string(infra.TypeK8sSession),
		K8sHostID:   &host1,
		Config: ClusterConfig{
			"kubernetes": map[string]interface{}{
				"host_id":              1,
				"namespace":            "sess-ns",
				"access_mode":          "in_cluster",
				"management_source":    "stx_deployed",
				"image":                "apache/seatunnel:3.1.0",
				"master_workload_name": "sess1-master",
			},
		},
	})

	createCluster(&Cluster{
		Name:        "session-v2",
		ClusterCode: "sess2",
		Version:     "2.3.13",
		Status:      ClusterStatusRunning,
		InfraType:   string(infra.TypeK8sSession),
		K8sHostID:   &host1,
		Config: ClusterConfig{
			"kubernetes": map[string]interface{}{
				"host_id":              1,
				"namespace":            "sess-ns",
				"access_mode":          "in_cluster",
				"management_source":    "stx_deployed",
				"image":                "apache/seatunnel:2.3.13",
				"master_workload_name": "sess2-master",
				"java_proxy":           map[string]interface{}{"mode": "managed"},
			},
		},
	})

	createCluster(&Cluster{
		Name:        "session-uptodate",
		ClusterCode: "uptodate",
		Version:     "3.1.0",
		Status:      ClusterStatusRunning,
		InfraType:   string(infra.TypeK8sSession),
		K8sHostID:   &host1,
		Config: ClusterConfig{
			"kubernetes": map[string]interface{}{
				"host_id":              1,
				"namespace":            "sess-ns",
				"access_mode":          "in_cluster",
				"management_source":    "stx_deployed",
				"image":                "apache/seatunnel:3.1.0",
				"master_workload_name": "uptodate-master",
			},
		},
	})

	createCluster(&Cluster{
		Name:        "session-stopped-proxy",
		ClusterCode: "stopped",
		Version:     "3.1.0",
		Status:      ClusterStatusRunning,
		InfraType:   string(infra.TypeK8sSession),
		K8sHostID:   &host1,
		Config: ClusterConfig{
			"kubernetes": map[string]interface{}{
				"host_id":              1,
				"namespace":            "sess-ns",
				"access_mode":          "in_cluster",
				"management_source":    "stx_deployed",
				"image":                "apache/seatunnel:3.1.0",
				"master_workload_name": "stopped-master",
			},
		},
	})

	appTpl := createCluster(&Cluster{
		Name:        "app-template-v3",
		ClusterCode: "apptpl",
		Version:     "3.1.0",
		Status:      ClusterStatusRunning,
		InfraType:   string(infra.TypeK8sAppTemplate),
		K8sHostID:   &host1,
		Config: ClusterConfig{
			"kubernetes_application": map[string]interface{}{
				"host_id":         1,
				"namespace":       "app-ns",
				"access_mode":     "in_cluster",
				"image":           "apache/seatunnel:3.1.0",
				"service_account": "seatunnel-runner",
			},
		},
	})

	parentID := appTpl.ID
	createCluster(&Cluster{
		Name:            "ephemeral-app-instance",
		ClusterCode:     "ephem1",
		Version:         "3.1.0",
		Status:          ClusterStatusRunning,
		InfraType:       string(infra.TypeK8sAppInstance),
		K8sHostID:       &host1,
		AutoRegistered:  true,
		ParentClusterID: &parentID,
		Config: ClusterConfig{
			"kubernetes_application_instance": map[string]interface{}{
				"host_id":     1,
				"namespace":   "app-ns",
				"template_id": appTpl.ID,
			},
		},
	})

	createCluster(&Cluster{
		Name:        "session-disabled-proxy",
		ClusterCode: "disabled1",
		Version:     "3.1.0",
		Status:      ClusterStatusRunning,
		InfraType:   string(infra.TypeK8sSession),
		K8sHostID:   &host1,
		Config: ClusterConfig{
			"kubernetes": map[string]interface{}{
				"host_id":    1,
				"namespace":  "sess-ns",
				"image":      "apache/seatunnel:3.1.0",
				"java_proxy": map[string]interface{}{"mode": "disabled"},
			},
		},
	})

	createCluster(&Cluster{
		Name:        "session-external-proxy",
		ClusterCode: "external1",
		Version:     "3.1.0",
		Status:      ClusterStatusRunning,
		InfraType:   string(infra.TypeK8sSession),
		K8sHostID:   &host1,
		Config: ClusterConfig{
			"kubernetes": map[string]interface{}{
				"host_id":   1,
				"namespace": "sess-ns",
				"image":     "apache/seatunnel:3.1.0",
				"java_proxy": map[string]interface{}{
					"mode":         "external",
					"external_url": "http://10.0.0.5:18080",
				},
			},
		},
	})

	createCluster(&Cluster{
		Name:        "session-reuse-proxy",
		ClusterCode: "reuse1",
		Version:     "3.1.0",
		Status:      ClusterStatusRunning,
		InfraType:   string(infra.TypeK8sSession),
		K8sHostID:   &host1,
		Config: ClusterConfig{
			"kubernetes": map[string]interface{}{
				"host_id":   1,
				"namespace": "sess-ns",
				"image":     "apache/seatunnel:3.1.0",
				"java_proxy": map[string]interface{}{
					"mode":             "reuse_cluster",
					"reuse_cluster_id": sessV3.ID,
				},
			},
		},
	})

	createCluster(&Cluster{
		Name:        "bare-metal-cluster",
		ClusterCode: "bm1",
		Version:     "3.1.0",
		Status:      ClusterStatusRunning,
		InfraType:   string(infra.TypeBareMetal),
	})

	createCluster(&Cluster{
		Name:        "offline-k8s-cluster",
		ClusterCode: "offline1",
		Version:     "3.1.0",
		Status:      ClusterStatusRunning,
		InfraType:   string(infra.TypeK8sSession),
		K8sHostID:   &hostOffline,
		Config: ClusterConfig{
			"kubernetes": map[string]interface{}{
				"host_id":              99,
				"namespace":            "sess-ns",
				"access_mode":          "in_cluster",
				"management_source":    "stx_deployed",
				"image":                "apache/seatunnel:3.1.0",
				"master_workload_name": "offline1-master",
			},
		},
	})

	mgr := newMultiHostFakeK8sManager(
		map[uint]kubernetes.Interface{1: healthyClient},
		map[uint]error{99: errors.New("dial tcp 10.99.0.1:6443: connect: connection refused")},
	)
	jarLoader := func(epoch string) ([]byte, error) {
		if epoch == "v3" {
			return newJarV3, nil
		}
		return newJarV2, nil
	}

	svc := &Service{repo: repo}
	svc.SetK8sDependencies(mgr, jarLoader, nil)

	updated, skipped, failed, err := svc.ReconcileManagedK8sJavaProxies(ctx)
	if err != nil {
		t.Fatalf("ReconcileManagedK8sJavaProxies error: %v", err)
	}
	if updated != 4 || skipped != 1 || failed != 1 {
		t.Fatalf("got updated=%d skipped=%d failed=%d, want updated=4 skipped=1 failed=1", updated, skipped, failed)
	}

	assertProxyState := func(ns, code, wantSHA string, wantReplicas int32) *appsv1.Deployment {
		t.Helper()
		depName, _, cmName := k8s.ProxyResourceNames(code)
		cm, getErr := healthyClient.CoreV1().ConfigMaps(ns).Get(ctx, cmName, metav1.GetOptions{})
		if getErr != nil {
			t.Fatalf("get configmap %s/%s: %v", ns, cmName, getErr)
		}
		if cm.Annotations[testProxySHAAnnotation] != wantSHA {
			t.Fatalf("configmap %s/%s sha=%q, want %q", ns, cmName, cm.Annotations[testProxySHAAnnotation], wantSHA)
		}
		dep, getErr := healthyClient.AppsV1().Deployments(ns).Get(ctx, depName, metav1.GetOptions{})
		if getErr != nil {
			t.Fatalf("get deployment %s/%s: %v", ns, depName, getErr)
		}
		if dep.Spec.Template.ObjectMeta.Annotations[testProxySHAAnnotation] != wantSHA {
			t.Fatalf("deployment %s/%s template sha=%q, want %q", ns, depName, dep.Spec.Template.ObjectMeta.Annotations[testProxySHAAnnotation], wantSHA)
		}
		if dep.Spec.Replicas == nil || *dep.Spec.Replicas != wantReplicas {
			t.Fatalf("deployment %s/%s replicas=%v, want %d", ns, depName, dep.Spec.Replicas, wantReplicas)
		}
		return dep
	}

	assertProxyState("sess-ns", "sess1", newSHAV3, 1)
	assertProxyState("sess-ns", "sess2", newSHAV2, 1)
	assertProxyState("sess-ns", "uptodate", newSHAV3, 1)
	assertProxyState("sess-ns", "stopped", newSHAV3, 0)

	appDep := assertProxyState("app-ns", "apptpl", newSHAV3, 1)
	if len(appDep.Spec.Template.Spec.ImagePullSecrets) != 1 || appDep.Spec.Template.Spec.ImagePullSecrets[0].Name != "corp-registry" {
		t.Fatalf("expected standalone app template pull secrets enriched from SA, got %+v", appDep.Spec.Template.Spec.ImagePullSecrets)
	}

	for _, skippedTarget := range []struct {
		ns   string
		code string
	}{
		{"app-ns", "ephem1"},
		{"sess-ns", "disabled1"},
		{"sess-ns", "external1"},
		{"sess-ns", "reuse1"},
	} {
		depName, _, _ := k8s.ProxyResourceNames(skippedTarget.code)
		if _, getErr := healthyClient.AppsV1().Deployments(skippedTarget.ns).Get(ctx, depName, metav1.GetOptions{}); !apierrors.IsNotFound(getErr) {
			t.Fatalf("expected no deployment for skipped cluster %s/%s, got err=%v", skippedTarget.ns, depName, getErr)
		}
	}

	healthyClient.ClearActions()
	updated2, skipped2, failed2, err2 := svc.ReconcileManagedK8sJavaProxies(ctx)
	if err2 != nil {
		t.Fatalf("second reconcile error: %v", err2)
	}
	if updated2 != 0 || skipped2 != 5 || failed2 != 1 {
		t.Fatalf("second reconcile got updated=%d skipped=%d failed=%d, want updated=0 skipped=5 failed=1", updated2, skipped2, failed2)
	}
	for _, act := range healthyClient.Actions() {
		if act.GetVerb() != "get" {
			t.Fatalf("expected zero write actions on second reconcile, saw %s on %s", act.GetVerb(), act.GetResource().Resource)
		}
	}
}

func TestReconcileManagedK8sJavaProxies_emptyVersionUsesV2Epoch(t *testing.T) {
	ctx := context.Background()
	jarV2 := []byte(strings.Repeat("2", 1024))
	jarV3 := []byte(strings.Repeat("3", 1024))
	shaV2 := sha256HexBytes(jarV2)

	client := fake.NewSimpleClientset()
	seedTargetStatefulSet(t, client, "ns", "novers-master", "apache/seatunnel:2.3.13")

	db, cleanup := setupServiceTestDB(t)
	defer cleanup()
	repo := NewRepository(db)

	host1 := uint(1)
	if err := repo.Create(ctx, &Cluster{
		Name:        "empty-version-session",
		ClusterCode: "novers",
		Version:     "",
		Status:      ClusterStatusRunning,
		InfraType:   string(infra.TypeK8sSession),
		K8sHostID:   &host1,
		Config: ClusterConfig{
			"kubernetes": map[string]interface{}{
				"host_id":              1,
				"namespace":            "ns",
				"access_mode":          "in_cluster",
				"management_source":    "stx_deployed",
				"image":                "apache/seatunnel:2.3.13",
				"master_workload_name": "novers-master",
			},
		},
	}); err != nil {
		t.Fatalf("create cluster: %v", err)
	}

	svc := &Service{repo: repo}
	svc.SetK8sDependencies(newFakeK8sManager(client), func(epoch string) ([]byte, error) {
		if epoch == "v3" {
			return jarV3, nil
		}
		return jarV2, nil
	}, nil)

	updated, skipped, failed, err := svc.ReconcileManagedK8sJavaProxies(ctx)
	if err != nil {
		t.Fatalf("reconcile error: %v", err)
	}
	if updated != 1 || skipped != 0 || failed != 0 {
		t.Fatalf("got updated=%d skipped=%d failed=%d, want 1/0/0", updated, skipped, failed)
	}
	dep, err := client.AppsV1().Deployments("ns").Get(ctx, "stx-java-proxy-novers", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get deployment: %v", err)
	}
	if dep.Spec.Template.ObjectMeta.Annotations[testProxySHAAnnotation] != shaV2 {
		t.Fatalf("expected v2 epoch sha %q for empty version, got %q", shaV2, dep.Spec.Template.ObjectMeta.Annotations[testProxySHAAnnotation])
	}
}

func TestReconcileManagedK8sPreviewSinks(t *testing.T) {
	ctx := context.Background()
	jarOld := []byte("preview-sink-jar-v1")
	jarNew := []byte("preview-sink-jar-v2")
	client := fake.NewSimpleClientset()

	seedSessionSTS := func(ns, code, name string, replicas int32, mounted bool, jarBytes []byte) {
		t.Helper()
		podSpec := corev1.PodSpec{
			Containers: []corev1.Container{{
				Name:  name,
				Image: "apache/seatunnel:3.1.0",
			}},
		}
		if mounted {
			cmName := k8s.PreviewSinkConfigMapName(code)
			podSpec.Volumes = []corev1.Volume{{
				Name: k8s.PreviewSinkJarVolumeName,
				VolumeSource: corev1.VolumeSource{
					ConfigMap: &corev1.ConfigMapVolumeSource{
						LocalObjectReference: corev1.LocalObjectReference{Name: cmName},
					},
				},
			}}
			podSpec.Containers[0].VolumeMounts = []corev1.VolumeMount{{
				Name:      k8s.PreviewSinkJarVolumeName,
				MountPath: k8s.PreviewSinkJarMountDir,
				ReadOnly:  true,
			}}
			cm := &corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Name:      cmName,
					Namespace: ns,
					Labels: map[string]string{
						k8s.LabelManagedByKey:   k8s.LabelManagedByValue,
						k8s.LabelClusterCodeKey: code,
					},
					Annotations: map[string]string{
						testProxySHAAnnotation: sha256HexBytes(jarBytes),
					},
				},
				BinaryData: map[string][]byte{k8s.PreviewSinkJarFileKey: jarBytes},
			}
			if _, err := client.CoreV1().ConfigMaps(ns).Create(ctx, cm, metav1.CreateOptions{}); err != nil {
				t.Fatalf("seed cm %s/%s: %v", ns, cmName, err)
			}
		}
		sts := &appsv1.StatefulSet{
			ObjectMeta: metav1.ObjectMeta{
				Name:      name,
				Namespace: ns,
				Labels: map[string]string{
					k8s.LabelManagedByKey:   k8s.LabelManagedByValue,
					k8s.LabelClusterCodeKey: code,
				},
			},
			Spec: appsv1.StatefulSetSpec{
				Replicas: &replicas,
				Template: corev1.PodTemplateSpec{Spec: podSpec},
			},
		}
		if _, err := client.AppsV1().StatefulSets(ns).Create(ctx, sts, metav1.CreateOptions{}); err != nil {
			t.Fatalf("seed sts %s/%s: %v", ns, name, err)
		}
	}

	seedSessionSTS("sess-ns", "stale1", "stale1-master-hybrid", 2, true, jarOld)
	seedSessionSTS("sess-ns", "fresh1", "fresh1-master-hybrid", 2, true, jarNew)
	seedSessionSTS("sess-ns", "legacy1", "legacy1-master-hybrid", 2, false, nil)
	seedSessionSTS("sess-ns", "adopt1", "adopt1-master", 1, false, nil)

	db, cleanup := setupServiceTestDB(t)
	defer cleanup()
	repo := NewRepository(db)

	host1 := uint(1)
	createCluster := func(item *Cluster) {
		t.Helper()
		if err := repo.Create(ctx, item); err != nil {
			t.Fatalf("create cluster %s: %v", item.ClusterCode, err)
		}
	}

	createCluster(&Cluster{
		Name:        "stale1",
		ClusterCode: "stale1",
		Version:     "3.1.0",
		Status:      ClusterStatusRunning,
		InfraType:   string(infra.TypeK8sSession),
		K8sHostID:   &host1,
		Config: ClusterConfig{
			"kubernetes": map[string]interface{}{
				"host_id":           1,
				"namespace":         "sess-ns",
				"deployment_mode":   "hybrid",
				"management_source": "stx_deployed",
			},
		},
	})
	createCluster(&Cluster{
		Name:        "fresh1",
		ClusterCode: "fresh1",
		Version:     "3.1.0",
		Status:      ClusterStatusRunning,
		InfraType:   string(infra.TypeK8sSession),
		K8sHostID:   &host1,
		Config: ClusterConfig{
			"kubernetes": map[string]interface{}{
				"host_id":           1,
				"namespace":         "sess-ns",
				"deployment_mode":   "hybrid",
				"management_source": "stx_deployed",
			},
		},
	})
	createCluster(&Cluster{
		Name:        "legacy1",
		ClusterCode: "legacy1",
		Version:     "3.1.0",
		Status:      ClusterStatusRunning,
		InfraType:   string(infra.TypeK8sSession),
		K8sHostID:   &host1,
		Config: ClusterConfig{
			"kubernetes": map[string]interface{}{
				"host_id":           1,
				"namespace":         "sess-ns",
				"deployment_mode":   "hybrid",
				"management_source": "stx_deployed",
			},
		},
	})
	createCluster(&Cluster{
		Name:        "adopt1",
		ClusterCode: "adopt1",
		Version:     "3.1.0",
		Status:      ClusterStatusRunning,
		InfraType:   string(infra.TypeK8sSession),
		K8sHostID:   &host1,
		Config: ClusterConfig{
			"kubernetes": map[string]interface{}{
				"host_id":              1,
				"namespace":            "sess-ns",
				"management_source":    "adopted",
				"master_workload_name": "adopt1-master",
			},
		},
	})
	createCluster(&Cluster{
		Name:        "apptpl",
		ClusterCode: "apptpl",
		Version:     "3.1.0",
		Status:      ClusterStatusRunning,
		InfraType:   string(infra.TypeK8sAppTemplate),
		K8sHostID:   &host1,
		Config: ClusterConfig{
			"kubernetes_application": map[string]interface{}{
				"host_id":   1,
				"namespace": "app-ns",
			},
		},
	})

	mgr := newFakeK8sManager(client)
	svc := &Service{repo: repo}
	svc.SetK8sDependencies(mgr, nil, nil)
	svc.SetK8sPreviewSinkJarLoader(func(_ string) ([]byte, error) {
		return jarNew, nil
	})

	client.ClearActions()
	updated, skipped, failed, err := svc.ReconcileManagedK8sPreviewSinks(ctx)
	if err != nil {
		t.Fatalf("ReconcileManagedK8sPreviewSinks error: %v", err)
	}
	if updated != 1 || skipped != 2 || failed != 0 {
		t.Fatalf("got updated=%d skipped=%d failed=%d, want 1/2/0", updated, skipped, failed)
	}
	for _, act := range client.Actions() {
		if act.GetVerb() != "get" && act.GetResource().Resource == "statefulsets" {
			t.Fatalf("reconcile must never mutate StatefulSets, saw %s", act.GetVerb())
		}
	}

	staleCM, err := client.CoreV1().ConfigMaps("sess-ns").Get(ctx, k8s.PreviewSinkConfigMapName("stale1"), metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get stale1 cm: %v", err)
	}
	if staleCM.Annotations[testProxySHAAnnotation] != sha256HexBytes(jarNew) {
		t.Fatalf("expected stale1 configmap refreshed to new sha, got %q", staleCM.Annotations[testProxySHAAnnotation])
	}
	if _, getErr := client.CoreV1().ConfigMaps("sess-ns").Get(ctx, k8s.PreviewSinkConfigMapName("legacy1"), metav1.GetOptions{}); !apierrors.IsNotFound(getErr) {
		t.Fatalf("expected legacy unmounted cluster not to get configmap on reconcile, got err=%v", getErr)
	}
	if _, getErr := client.CoreV1().ConfigMaps("sess-ns").Get(ctx, k8s.PreviewSinkConfigMapName("adopt1"), metav1.GetOptions{}); !apierrors.IsNotFound(getErr) {
		t.Fatalf("expected adopted cluster not to get preview sink configmap, got err=%v", getErr)
	}

	client.ClearActions()
	updated2, skipped2, failed2, err2 := svc.ReconcileManagedK8sPreviewSinks(ctx)
	if err2 != nil {
		t.Fatalf("second reconcile error: %v", err2)
	}
	if updated2 != 0 || skipped2 != 3 || failed2 != 0 {
		t.Fatalf("second reconcile got updated=%d skipped=%d failed=%d, want 0/3/0", updated2, skipped2, failed2)
	}
	for _, act := range client.Actions() {
		if act.GetVerb() != "get" {
			t.Fatalf("expected zero write actions on second reconcile, saw %s on %s", act.GetVerb(), act.GetResource().Resource)
		}
	}
}

func TestK8sMaintenanceAttachesPreviewSink(t *testing.T) {
	ctx := context.Background()
	jarBytes := []byte("preview-sink-jar-maintenance")
	newLegacyClient := func(code string) *fake.Clientset {
		stsName := code + "-master-hybrid"
		replicas := int32(2)
		return fake.NewSimpleClientset(&appsv1.StatefulSet{
			ObjectMeta: metav1.ObjectMeta{
				Name:      stsName,
				Namespace: "sess-ns",
				Labels: map[string]string{
					k8s.LabelManagedByKey:   k8s.LabelManagedByValue,
					k8s.LabelClusterCodeKey: code,
				},
			},
			Spec: appsv1.StatefulSetSpec{
				Replicas: &replicas,
				Template: corev1.PodTemplateSpec{
					Spec: corev1.PodSpec{
						Containers: []corev1.Container{{
							Name:  stsName,
							Image: "apache/seatunnel:3.1.0",
						}},
					},
				},
			},
		})
	}
	hasMount := func(sts *appsv1.StatefulSet) bool {
		for _, m := range sts.Spec.Template.Spec.Containers[0].VolumeMounts {
			if m.Name == k8s.PreviewSinkJarVolumeName && m.MountPath == k8s.PreviewSinkJarMountDir {
				return true
			}
		}
		return false
	}

	t.Run("rollout restart attaches preview sink to legacy cluster", func(t *testing.T) {
		client := newLegacyClient("roll1")
		db, cleanup := setupServiceTestDB(t)
		defer cleanup()
		repo := NewRepository(db)
		host1 := uint(1)
		c := &Cluster{
			Name:        "roll1",
			ClusterCode: "roll1",
			Version:     "3.1.0",
			Status:      ClusterStatusRunning,
			InfraType:   string(infra.TypeK8sSession),
			K8sHostID:   &host1,
			Config: ClusterConfig{
				"kubernetes": map[string]interface{}{
					"host_id":              1,
					"namespace":            "sess-ns",
					"deployment_mode":      "hybrid",
					"management_source":    "stx_deployed",
					"hybrid_workload_name": "roll1-master-hybrid",
				},
			},
		}
		if err := repo.Create(ctx, c); err != nil {
			t.Fatalf("create cluster: %v", err)
		}
		svc := &Service{repo: repo}
		svc.SetK8sDependencies(newFakeK8sManager(client), nil, nil)
		svc.SetK8sPreviewSinkJarLoader(func(_ string) ([]byte, error) { return jarBytes, nil })

		if err := svc.RolloutRestartK8s(ctx, c, ""); err != nil {
			t.Fatalf("RolloutRestartK8s error: %v", err)
		}
		if _, cmErr := client.CoreV1().ConfigMaps("sess-ns").Get(ctx, k8s.PreviewSinkConfigMapName("roll1"), metav1.GetOptions{}); cmErr != nil {
			t.Fatalf("expected ConfigMap created on RolloutRestartK8s: %v", cmErr)
		}
		sts, _ := client.AppsV1().StatefulSets("sess-ns").Get(ctx, "roll1-master-hybrid", metav1.GetOptions{})
		if !hasMount(sts) {
			t.Fatalf("expected StatefulSet mounted on RolloutRestartK8s")
		}
	})

	t.Run("full-form noop cpu plus replica scale does not mutate pod template while cpu change attaches", func(t *testing.T) {
		client := newLegacyClient("scale1")
		stsInit, _ := client.AppsV1().StatefulSets("sess-ns").Get(ctx, "scale1-master-hybrid", metav1.GetOptions{})
		q2 := resource.MustParse("2")
		stsInit.Spec.Template.Spec.Containers[0].Resources = corev1.ResourceRequirements{
			Requests: corev1.ResourceList{corev1.ResourceCPU: q2},
			Limits:   corev1.ResourceList{corev1.ResourceCPU: q2},
		}
		_, _ = client.AppsV1().StatefulSets("sess-ns").Update(ctx, stsInit, metav1.UpdateOptions{})

		db, cleanup := setupServiceTestDB(t)
		defer cleanup()
		repo := NewRepository(db)
		host1 := uint(1)
		c := &Cluster{
			Name:        "scale1",
			ClusterCode: "scale1",
			Version:     "3.1.0",
			Status:      ClusterStatusRunning,
			InfraType:   string(infra.TypeK8sSession),
			K8sHostID:   &host1,
			Config: ClusterConfig{
				"kubernetes": map[string]interface{}{
					"host_id":              1,
					"namespace":            "sess-ns",
					"deployment_mode":      "hybrid",
					"management_source":    "stx_deployed",
					"hybrid_workload_name": "scale1-master-hybrid",
					"java_proxy":           map[string]interface{}{"mode": "disabled"},
				},
			},
		}
		if err := repo.Create(ctx, c); err != nil {
			t.Fatalf("create cluster: %v", err)
		}
		svc := &Service{repo: repo}
		svc.SetK8sDependencies(newFakeK8sManager(client), nil, nil)
		svc.SetK8sPreviewSinkJarLoader(func(_ string) ([]byte, error) { return jarBytes, nil })

		replicas := 3
		sameCPU := "2"
		if _, err := svc.UpdateK8sWorkloadSpec(ctx, c, &k8s.SessionWorkloadSpecUpdate{
			Hybrid: &k8s.SessionRoleWorkloadUpdate{Replicas: &replicas, CPU: &sameCPU},
		}); err != nil {
			t.Fatalf("full-form noop UpdateK8sWorkloadSpec error: %v", err)
		}
		if _, cmErr := client.CoreV1().ConfigMaps("sess-ns").Get(ctx, k8s.PreviewSinkConfigMapName("scale1"), metav1.GetOptions{}); !apierrors.IsNotFound(cmErr) {
			t.Fatalf("expected no ConfigMap on full-form noop scale, got err=%v", cmErr)
		}
		sts, _ := client.AppsV1().StatefulSets("sess-ns").Get(ctx, "scale1-master-hybrid", metav1.GetOptions{})
		if hasMount(sts) {
			t.Fatalf("expected no PodTemplate mount on full-form noop scale")
		}

		cpu := "4"
		if _, err := svc.UpdateK8sWorkloadSpec(ctx, c, &k8s.SessionWorkloadSpecUpdate{
			Hybrid: &k8s.SessionRoleWorkloadUpdate{CPU: &cpu},
		}); err != nil {
			t.Fatalf("cpu UpdateK8sWorkloadSpec error: %v", err)
		}
		if _, cmErr := client.CoreV1().ConfigMaps("sess-ns").Get(ctx, k8s.PreviewSinkConfigMapName("scale1"), metav1.GetOptions{}); cmErr != nil {
			t.Fatalf("expected ConfigMap created on CPU update: %v", cmErr)
		}
		stsAfter, _ := client.AppsV1().StatefulSets("sess-ns").Get(ctx, "scale1-master-hybrid", metav1.GetOptions{})
		if !hasMount(stsAfter) {
			t.Fatalf("expected StatefulSet mounted on CPU update")
		}
	})

	t.Run("separated worker-only cpu update mounts worker without touching master", func(t *testing.T) {
		q2 := resource.MustParse("2")
		masterReplicas := int32(1)
		workerReplicas := int32(2)
		mkSTS := func(name string, rep int32) *appsv1.StatefulSet {
			return &appsv1.StatefulSet{
				ObjectMeta: metav1.ObjectMeta{
					Name:      name,
					Namespace: "sess-ns",
					Labels: map[string]string{
						k8s.LabelManagedByKey:   k8s.LabelManagedByValue,
						k8s.LabelClusterCodeKey: "sepmod",
					},
				},
				Spec: appsv1.StatefulSetSpec{
					Replicas: &rep,
					Template: corev1.PodTemplateSpec{
						Spec: corev1.PodSpec{
							Containers: []corev1.Container{{
								Name:  name,
								Image: "apache/seatunnel:3.1.0",
								Resources: corev1.ResourceRequirements{
									Requests: corev1.ResourceList{corev1.ResourceCPU: q2},
									Limits:   corev1.ResourceList{corev1.ResourceCPU: q2},
								},
							}},
						},
					},
				},
			}
		}
		client := fake.NewSimpleClientset(
			mkSTS("sepmod-master", masterReplicas),
			mkSTS("sepmod-worker", workerReplicas),
		)

		db, cleanup := setupServiceTestDB(t)
		defer cleanup()
		repo := NewRepository(db)
		host1 := uint(1)
		c := &Cluster{
			Name:        "sepmod",
			ClusterCode: "sepmod",
			Version:     "3.1.0",
			Status:      ClusterStatusRunning,
			InfraType:   string(infra.TypeK8sSession),
			K8sHostID:   &host1,
			Config: ClusterConfig{
				"kubernetes": map[string]interface{}{
					"host_id":              1,
					"namespace":            "sess-ns",
					"deployment_mode":      "separated",
					"management_source":    "stx_deployed",
					"master_workload_name": "sepmod-master",
					"worker_workload_name": "sepmod-worker",
					"java_proxy":           map[string]interface{}{"mode": "disabled"},
				},
			},
		}
		if err := repo.Create(ctx, c); err != nil {
			t.Fatalf("create cluster: %v", err)
		}
		svc := &Service{repo: repo}
		svc.SetK8sDependencies(newFakeK8sManager(client), nil, nil)
		svc.SetK8sPreviewSinkJarLoader(func(_ string) ([]byte, error) { return jarBytes, nil })

		client.ClearActions()
		cpu4 := "4"
		if _, err := svc.UpdateK8sWorkloadSpec(ctx, c, &k8s.SessionWorkloadSpecUpdate{
			Worker: &k8s.SessionRoleWorkloadUpdate{CPU: &cpu4},
		}); err != nil {
			t.Fatalf("worker cpu UpdateK8sWorkloadSpec error: %v", err)
		}
		masterSTS, _ := client.AppsV1().StatefulSets("sess-ns").Get(ctx, "sepmod-master", metav1.GetOptions{})
		workerSTS, _ := client.AppsV1().StatefulSets("sess-ns").Get(ctx, "sepmod-worker", metav1.GetOptions{})
		if hasMount(masterSTS) {
			t.Fatalf("expected master statefulset not mounted when only worker cpu changed")
		}
		if !hasMount(workerSTS) {
			t.Fatalf("expected worker statefulset mounted when worker cpu changed")
		}
	})

	t.Run("operation start only attaches when replicas is zero", func(t *testing.T) {
		client := newLegacyClient("start1")
		db, cleanup := setupServiceTestDB(t)
		defer cleanup()
		repo := NewRepository(db)
		host1 := uint(1)
		c := &Cluster{
			Name:        "start1",
			ClusterCode: "start1",
			Version:     "3.1.0",
			Status:      ClusterStatusRunning,
			InfraType:   string(infra.TypeK8sSession),
			K8sHostID:   &host1,
			Config: ClusterConfig{
				"kubernetes": map[string]interface{}{
					"host_id":              1,
					"namespace":            "sess-ns",
					"deployment_mode":      "hybrid",
					"management_source":    "stx_deployed",
					"hybrid_workload_name": "start1-master-hybrid",
					"hybrid_replicas":      2,
				},
			},
		}
		if err := repo.Create(ctx, c); err != nil {
			t.Fatalf("create cluster: %v", err)
		}
		svc := &Service{repo: repo}
		svc.SetK8sDependencies(newFakeK8sManager(client), nil, nil)
		svc.SetK8sPreviewSinkJarLoader(func(_ string) ([]byte, error) { return jarBytes, nil })

		if _, err := svc.executeK8sLifecycleOperation(ctx, c, OperationStart); err != nil {
			t.Fatalf("idempotent OperationStart error: %v", err)
		}
		if _, cmErr := client.CoreV1().ConfigMaps("sess-ns").Get(ctx, k8s.PreviewSinkConfigMapName("start1"), metav1.GetOptions{}); !apierrors.IsNotFound(cmErr) {
			t.Fatalf("expected no ConfigMap when starting already-running cluster, got err=%v", cmErr)
		}
		stsRunning, _ := client.AppsV1().StatefulSets("sess-ns").Get(ctx, "start1-master-hybrid", metav1.GetOptions{})
		if hasMount(stsRunning) {
			t.Fatalf("expected no mount when starting already-running cluster")
		}

		zero := int32(0)
		stsRunning.Spec.Replicas = &zero
		_, _ = client.AppsV1().StatefulSets("sess-ns").Update(ctx, stsRunning, metav1.UpdateOptions{})

		if _, err := svc.executeK8sLifecycleOperation(ctx, c, OperationStart); err != nil {
			t.Fatalf("stopped OperationStart error: %v", err)
		}
		if _, cmErr := client.CoreV1().ConfigMaps("sess-ns").Get(ctx, k8s.PreviewSinkConfigMapName("start1"), metav1.GetOptions{}); cmErr != nil {
			t.Fatalf("expected ConfigMap created when starting stopped cluster: %v", cmErr)
		}
		stsStarted, _ := client.AppsV1().StatefulSets("sess-ns").Get(ctx, "start1-master-hybrid", metav1.GetOptions{})
		if !hasMount(stsStarted) {
			t.Fatalf("expected mount added when starting stopped cluster")
		}
	})

	t.Run("upgrade image skips attach when target image matches current image", func(t *testing.T) {
		client := newLegacyClient("img1")
		stsInit, _ := client.AppsV1().StatefulSets("sess-ns").Get(ctx, "img1-master-hybrid", metav1.GetOptions{})
		stsInit.Generation = 1
		stsInit.Status = appsv1.StatefulSetStatus{
			ObservedGeneration: 1,
			Replicas:           2,
			UpdatedReplicas:    2,
			ReadyReplicas:      2,
		}
		_, _ = client.AppsV1().StatefulSets("sess-ns").Update(ctx, stsInit, metav1.UpdateOptions{})

		db, cleanup := setupServiceTestDB(t)
		defer cleanup()
		repo := NewRepository(db)
		host1 := uint(1)
		c := &Cluster{
			Name:        "img1",
			ClusterCode: "img1",
			Version:     "3.1.0",
			Status:      ClusterStatusRunning,
			InfraType:   string(infra.TypeK8sSession),
			K8sHostID:   &host1,
			Config: ClusterConfig{
				"kubernetes": map[string]interface{}{
					"host_id":              1,
					"namespace":            "sess-ns",
					"deployment_mode":      "hybrid",
					"management_source":    "stx_deployed",
					"image":                "apache/seatunnel:3.1.0",
					"hybrid_workload_name": "img1-master-hybrid",
					"java_proxy":           map[string]interface{}{"mode": "disabled"},
				},
			},
		}
		if err := repo.Create(ctx, c); err != nil {
			t.Fatalf("create cluster: %v", err)
		}
		svc := &Service{repo: repo}
		svc.SetK8sDependencies(newFakeK8sManager(client), nil, nil)
		svc.SetK8sPreviewSinkJarLoader(func(_ string) ([]byte, error) { return jarBytes, nil })

		if err := svc.UpgradeK8sImage(ctx, c, "apache/seatunnel:3.1.0", "3.1.0"); err != nil {
			t.Fatalf("same-image UpgradeK8sImage error: %v", err)
		}
		if _, cmErr := client.CoreV1().ConfigMaps("sess-ns").Get(ctx, k8s.PreviewSinkConfigMapName("img1"), metav1.GetOptions{}); !apierrors.IsNotFound(cmErr) {
			t.Fatalf("expected no ConfigMap on identical image upgrade, got err=%v", cmErr)
		}
		stsAfter, _ := client.AppsV1().StatefulSets("sess-ns").Get(ctx, "img1-master-hybrid", metav1.GetOptions{})
		if hasMount(stsAfter) {
			t.Fatalf("expected no mount on identical image upgrade")
		}
	})
}
