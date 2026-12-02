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
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func fakeJarLoader(epoch string) ([]byte, error) {
	return []byte(strings.Repeat("j", 1024)), nil
}

func buildTargetWorkloadSTS() *appsv1.StatefulSet {
	return &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{Name: "e2e-master", Namespace: "e2e-ns"},
		Spec: appsv1.StatefulSetSpec{
			Template: corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					ImagePullSecrets:   []corev1.LocalObjectReference{{Name: "registry-secret"}},
					ServiceAccountName: "e2e",
					InitContainers: []corev1.Container{{
						Name:  "plugin-installer",
						Image: "apache/seatunnel:3.1.0",
						VolumeMounts: []corev1.VolumeMount{{
							Name:      "plugins-shared",
							MountPath: "/opt/seatunnel/connectors",
						}},
					}},
					Containers: []corev1.Container{{
						Name:  "e2e-master",
						Image: "apache/seatunnel:3.1.0",
						Env:   []corev1.EnvVar{{Name: "TZ", Value: "Asia/Shanghai"}},
						VolumeMounts: []corev1.VolumeMount{
							{Name: "seatunnel-configs", MountPath: "/opt/seatunnel/config/seatunnel.yaml", SubPath: "seatunnel.yaml"},
							{Name: "plugins-shared", MountPath: "/opt/seatunnel/connectors"},
							{Name: "rwo-data", MountPath: "/tmp/seatunnel"},
							{Name: "rwx-shared", MountPath: "/opt/seatunnel/lib"},
							{Name: "random-volume", MountPath: "/var/other"},
						},
					}},
					Volumes: []corev1.Volume{
						{Name: "seatunnel-configs", VolumeSource: corev1.VolumeSource{
							ConfigMap: &corev1.ConfigMapVolumeSource{LocalObjectReference: corev1.LocalObjectReference{Name: "e2e-configs"}},
						}},
						{Name: "plugins-shared", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}},
						{Name: "rwo-data", VolumeSource: corev1.VolumeSource{
							PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: "data-e2e-master-0"},
						}},
						{Name: "rwx-shared", VolumeSource: corev1.VolumeSource{
							PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: "shared-lib"},
						}},
						{Name: "random-volume", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}},
					},
				},
			},
		},
	}
}

func TestEnsureProxy_clonesWorkloadWithSafetyFilters(t *testing.T) {
	rwoPVC := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: "data-e2e-master-0", Namespace: "e2e-ns"},
		Spec:       corev1.PersistentVolumeClaimSpec{AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce}},
	}
	rwxPVC := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: "shared-lib", Namespace: "e2e-ns"},
		Spec:       corev1.PersistentVolumeClaimSpec{AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteMany}},
	}
	client := fake.NewSimpleClientset(buildTargetWorkloadSTS(), rwoPVC, rwxPVC)
	mgr := newTestManager(client)
	pm := NewJavaProxyManager(mgr, fakeJarLoader)
	cfg := testSessionConfig()

	sha, err := pm.EnsureProxy(context.Background(), cfg, "e2e", 42, "v3")
	if err != nil {
		t.Fatalf("EnsureProxy error: %v", err)
	}
	if sha == "" {
		t.Fatal("expected sha256")
	}
	ctx := context.Background()

	jarCM, err := client.CoreV1().ConfigMaps("e2e-ns").Get(ctx, "stx-java-proxy-jar-e2e", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("jar configmap missing: %v", err)
	}
	if len(jarCM.BinaryData["stx-java-proxy.jar"]) != 1024 {
		t.Fatal("jar bytes mismatch")
	}
	if jarCM.Annotations["stx.seatunnel.apache.org/jar-sha256"] != sha {
		t.Fatal("sha256 annotation mismatch")
	}

	dep, err := client.AppsV1().Deployments("e2e-ns").Get(ctx, "stx-java-proxy-e2e", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("proxy deployment missing: %v", err)
	}
	if *dep.Spec.Replicas != 1 {
		t.Fatal("expected 1 replica")
	}
	if dep.Spec.Template.ObjectMeta.Annotations[proxySHAAnnotation] != sha {
		t.Fatalf("expected pod template sha256 annotation %q, got %q", sha, dep.Spec.Template.ObjectMeta.Annotations[proxySHAAnnotation])
	}
	container := dep.Spec.Template.Spec.Containers[0]
	if container.Image != "apache/seatunnel:3.1.0" {
		t.Fatalf("expected cloned image, got %q", container.Image)
	}
	if container.Command[0] != "java" {
		t.Fatalf("expected java command, got %v", container.Command)
	}
	joined := strings.Join(container.Command, " ")
	if !strings.Contains(joined, "-Dstx.java.proxy.port=18080") {
		t.Fatal("missing proxy port system property")
	}
	if !strings.Contains(joined, "io.github.leonyoah.stx.proxy.StxJavaProxyApplication") {
		t.Fatal("missing main class")
	}
	if !strings.Contains(joined, "/opt/stx-proxy/stx-java-proxy.jar") {
		t.Fatal("missing jar in classpath")
	}
	if len(dep.Spec.Template.Spec.ImagePullSecrets) != 1 || dep.Spec.Template.Spec.ImagePullSecrets[0].Name != "registry-secret" {
		t.Fatal("imagePullSecrets not cloned")
	}
	if dep.Spec.Template.Spec.ServiceAccountName != "e2e" {
		t.Fatal("service account not cloned")
	}
	if len(container.Env) != 1 || container.Env[0].Name != "TZ" {
		t.Fatal("env not cloned")
	}

	volumeNames := map[string]bool{}
	for _, vol := range dep.Spec.Template.Spec.Volumes {
		volumeNames[vol.Name] = true
	}
	if !volumeNames["seatunnel-configs"] {
		t.Fatal("config configmap volume should be cloned")
	}
	if !volumeNames["plugins-shared"] {
		t.Fatal("plugin emptyDir volume should be cloned")
	}
	if !volumeNames["rwx-shared"] {
		t.Fatal("RWX pvc should be cloned")
	}
	if volumeNames["rwo-data"] {
		t.Fatal("RWO pvc must be skipped")
	}
	if volumeNames["random-volume"] {
		t.Fatal("non-whitelisted volume must be skipped")
	}
	if !volumeNames["stx-java-proxy-jar"] {
		t.Fatal("jar configmap volume missing")
	}
	if len(dep.Spec.Template.Spec.InitContainers) != 1 || dep.Spec.Template.Spec.InitContainers[0].Name != "plugin-installer" {
		t.Fatal("plugin init container should be cloned")
	}

	jarMountFound := false
	for _, mount := range container.VolumeMounts {
		if mount.MountPath == "/opt/stx-proxy/stx-java-proxy.jar" && mount.SubPath == "stx-java-proxy.jar" && mount.ReadOnly {
			jarMountFound = true
		}
	}
	if !jarMountFound {
		t.Fatal("jar mount missing or wrong")
	}

	svc, err := client.CoreV1().Services("e2e-ns").Get(ctx, "stx-java-proxy-e2e", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("proxy service missing: %v", err)
	}
	if svc.Spec.Ports[0].Port != 18080 {
		t.Fatalf("expected proxy service port 18080, got %d", svc.Spec.Ports[0].Port)
	}
}

func TestEnsureProxy_idempotentSameSHA(t *testing.T) {
	client := fake.NewSimpleClientset(buildTargetWorkloadSTS())
	mgr := newTestManager(client)
	pm := NewJavaProxyManager(mgr, fakeJarLoader)
	cfg := testSessionConfig()
	if _, err := pm.EnsureProxy(context.Background(), cfg, "e2e", 42, "v3"); err != nil {
		t.Fatalf("first ensure error: %v", err)
	}
	if _, err := pm.EnsureProxy(context.Background(), cfg, "e2e", 42, "v3"); err != nil {
		t.Fatalf("second ensure error: %v", err)
	}
}

func TestEnsureProxy_rejectsOversizeJar(t *testing.T) {
	client := fake.NewSimpleClientset(buildTargetWorkloadSTS())
	mgr := newTestManager(client)
	pm := NewJavaProxyManager(mgr, func(epoch string) ([]byte, error) {
		return make([]byte, 1024*1024), nil
	})
	cfg := testSessionConfig()
	if _, err := pm.EnsureProxy(context.Background(), cfg, "e2e", 42, "v3"); err == nil {
		t.Fatal("expected error for oversize jar")
	}
}

func TestDeleteProxy_removesExactlyProxyResources(t *testing.T) {
	client := fake.NewSimpleClientset(buildTargetWorkloadSTS())
	mgr := newTestManager(client)
	pm := NewJavaProxyManager(mgr, fakeJarLoader)
	cfg := testSessionConfig()
	ctx := context.Background()
	if _, err := pm.EnsureProxy(ctx, cfg, "e2e", 42, "v3"); err != nil {
		t.Fatalf("ensure error: %v", err)
	}
	if err := pm.DeleteProxy(ctx, cfg, "e2e"); err != nil {
		t.Fatalf("delete error: %v", err)
	}
	if _, err := client.AppsV1().Deployments("e2e-ns").Get(ctx, "stx-java-proxy-e2e", metav1.GetOptions{}); err == nil {
		t.Fatal("proxy deployment should be deleted")
	}
	if _, err := client.CoreV1().Services("e2e-ns").Get(ctx, "stx-java-proxy-e2e", metav1.GetOptions{}); err == nil {
		t.Fatal("proxy service should be deleted")
	}
	if _, err := client.CoreV1().ConfigMaps("e2e-ns").Get(ctx, "stx-java-proxy-jar-e2e", metav1.GetOptions{}); err == nil {
		t.Fatal("jar configmap should be deleted")
	}
	if _, err := client.AppsV1().StatefulSets("e2e-ns").Get(ctx, "e2e-master", metav1.GetOptions{}); err != nil {
		t.Fatal("user workload must stay untouched")
	}
}

func TestSplitJVMOpts(t *testing.T) {
	parts := splitJVMOpts("-Xms64m -Xmx512m   -XX:+UseG1GC")
	if len(parts) != 3 {
		t.Fatalf("expected 3 parts, got %v", parts)
	}
	if len(splitJVMOpts("")) != 0 {
		t.Fatal("empty opts should yield no parts")
	}
}

func TestCloneProxyVolumesDropsDanglingMounts(t *testing.T) {
	clientset := fake.NewSimpleClientset(&corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: "data-rwo", Namespace: "ns"},
		Spec: corev1.PersistentVolumeClaimSpec{
			AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
		},
	})
	template := &corev1.PodSpec{
		Containers: []corev1.Container{{
			Name: "seatunnel",
			VolumeMounts: []corev1.VolumeMount{
				{Name: "plugins", MountPath: "/opt/seatunnel/plugins/custom"},
				{Name: "data", MountPath: "/opt/seatunnel/data"},
				{Name: "checkpoint", MountPath: "/tmp/seatunnel"},
			},
		}},
		Volumes: []corev1.Volume{
			{Name: "plugins", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}},
			{Name: "data", VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: "data-rwo"}}},
		},
	}
	volumes, mounts, _ := cloneProxyVolumes(context.Background(), clientset, "ns", template)
	volNames := map[string]bool{}
	for _, v := range volumes {
		volNames[v.Name] = true
	}
	if !volNames["plugins"] {
		t.Fatal("emptyDir plugins volume must be cloned")
	}
	if volNames["data"] {
		t.Fatal("RWO pvc volume must be skipped")
	}
	for _, m := range mounts {
		if !volNames[m.Name] {
			t.Fatalf("dangling mount %q survived filtering", m.Name)
		}
	}
	if len(mounts) != 1 || mounts[0].Name != "plugins" {
		t.Fatalf("expected only plugins mount to survive, got %+v", mounts)
	}
}

func TestDeriveProxyContainerResources(t *testing.T) {
	cases := []struct {
		jvmOpts   string
		wantLimit string
		wantReq   string
	}{
		{"-Xmx512m", "1Gi", "256Mi"},
		{"-Xmx1024m", "1536Mi", "256Mi"},
		{"-Xmx1024m -Xms128m", "1536Mi", "320Mi"},
		{"-Xmx2048m -Xms256m", "2560Mi", "448Mi"},
		{"-Xmx4096m", "5Gi", "256Mi"},
		{"-Xmx6g", "7680Mi", "256Mi"},
		{"", "1Gi", "256Mi"},
		{"-Xmx1G", "1536Mi", "256Mi"},
		{"-Xmx512m -Xmx1024m", "1536Mi", "256Mi"},
		{"-Xmxabc", "1Gi", "256Mi"},
	}
	for _, tc := range cases {
		res := deriveProxyContainerResources(tc.jvmOpts)
		limit := res.Limits.Memory().String()
		req := res.Requests.Memory().String()
		if limit != tc.wantLimit || req != tc.wantReq {
			t.Errorf("jvmOpts %q: limit=%s req=%s, want limit=%s req=%s", tc.jvmOpts, limit, req, tc.wantLimit, tc.wantReq)
		}
		if res.Requests.Cpu().String() != "100m" || res.Limits.Cpu().String() != "1" {
			t.Errorf("jvmOpts %q: unexpected cpu %+v", tc.jvmOpts, res)
		}
	}
}

func TestEnsureProxyExternalNodePortAndResolveURL(t *testing.T) {
	ctx := context.Background()
	cs := fake.NewSimpleClientset()
	mgr := newTestManager(cs)
	proxyMgr := NewJavaProxyManager(mgr, fakeJarLoader)

	cfg := &SessionConfig{
		HostID:     1,
		Namespace:  "app-ns",
		AccessMode: AccessModeExternal,
		Image:      "apache/seatunnel:3.1.1",
		JavaProxy: JavaProxyConfig{
			Mode:     JavaProxyModeManaged,
			Port:     18080,
			NodePort: 31808,
		},
	}
	cfg.ApplyDefaults()

	if _, err := proxyMgr.EnsureProxy(ctx, cfg, "tpl1", 9, "3.x"); err != nil {
		t.Fatalf("EnsureProxy external failed: %v", err)
	}
	svc, err := cs.CoreV1().Services("app-ns").Get(ctx, "stx-java-proxy-tpl1", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get proxy service failed: %v", err)
	}
	if svc.Spec.Type != corev1.ServiceTypeNodePort {
		t.Fatalf("expected ServiceTypeNodePort in external mode, got %s", svc.Spec.Type)
	}
	if len(svc.Spec.Ports) != 1 || svc.Spec.Ports[0].NodePort != 31808 {
		t.Fatalf("expected explicit nodePort 31808, got %+v", svc.Spec.Ports)
	}

	cfgAuto := *cfg
	cfgAuto.JavaProxy.NodePort = 0
	if _, err := proxyMgr.EnsureProxy(ctx, &cfgAuto, "tpl1", 9, "3.x"); err != nil {
		t.Fatalf("EnsureProxy re-run failed: %v", err)
	}
	svcAfter, _ := cs.CoreV1().Services("app-ns").Get(ctx, "stx-java-proxy-tpl1", metav1.GetOptions{})
	if svcAfter.Spec.Ports[0].NodePort != 31808 {
		t.Fatalf("expected preserved nodePort 31808, got %d", svcAfter.Spec.Ports[0].NodePort)
	}

	base, err := ResolveJavaProxyBaseURL(ctx, mgr, &cfgAuto, "tpl1")
	if err != nil || base != "http://127.0.0.1:31808" {
		t.Fatalf("ResolveJavaProxyBaseURL apiHost fallback: got %q err=%v, want http://127.0.0.1:31808", base, err)
	}

	cfgWithExt := cfgAuto
	cfgWithExt.ExternalBaseURL = "http://10.20.30.40:30080"
	base, err = ResolveJavaProxyBaseURL(ctx, mgr, &cfgWithExt, "tpl1")
	if err != nil || base != "http://10.20.30.40:31808" {
		t.Fatalf("ResolveJavaProxyBaseURL ExternalBaseURL host: got %q err=%v, want http://10.20.30.40:31808", base, err)
	}

	cfgOverride := cfgWithExt
	cfgOverride.JavaProxy.ExternalURL = "https://proxy.example.com/"
	base, err = ResolveJavaProxyBaseURL(ctx, mgr, &cfgOverride, "tpl1")
	if err != nil || base != "https://proxy.example.com" {
		t.Fatalf("ResolveJavaProxyBaseURL override: got %q err=%v, want https://proxy.example.com", base, err)
	}

	cfgInCluster := cfgAuto
	cfgInCluster.AccessMode = AccessModeInCluster
	base, err = ResolveJavaProxyBaseURL(ctx, mgr, &cfgInCluster, "tpl1")
	if err != nil || base != "http://stx-java-proxy-tpl1.app-ns.svc.cluster.local:18080" {
		t.Fatalf("ResolveJavaProxyBaseURL in_cluster: got %q err=%v", base, err)
	}
}

func TestDeployExternalMasterNodePortAndResolveURL(t *testing.T) {
	ctx := context.Background()
	cs := fake.NewSimpleClientset()
	mgr := newTestManager(cs)
	sm := NewSessionManager(mgr)

	cfg := testSessionConfig()
	cfg.Namespace = "ext-ns"
	cfg.AccessMode = AccessModeExternal
	cfg.MasterNodePort = 30880

	if _, err := sm.Deploy(ctx, &DeployOptions{
		Config:      cfg,
		ClusterCode: "demo",
		ClusterID:   12,
	}); err != nil {
		t.Fatalf("Deploy external failed: %v", err)
	}

	clusterSvc, err := cs.CoreV1().Services("ext-ns").Get(ctx, "demo", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get hazelcast service: %v", err)
	}
	if clusterSvc.Spec.ClusterIP != corev1.ClusterIPNone {
		t.Fatalf("hazelcast discovery service must stay headless, got clusterIP=%q", clusterSvc.Spec.ClusterIP)
	}

	masterSvc, err := cs.CoreV1().Services("ext-ns").Get(ctx, "demo-master", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get master service: %v", err)
	}
	if masterSvc.Spec.Type != corev1.ServiceTypeNodePort {
		t.Fatalf("expected master service NodePort in external mode, got %s", masterSvc.Spec.Type)
	}
	if len(masterSvc.Spec.Ports) != 1 || masterSvc.Spec.Ports[0].NodePort != 30880 {
		t.Fatalf("expected master nodePort 30880, got %+v", masterSvc.Spec.Ports)
	}

	cfgAuto := *cfg
	cfgAuto.MasterNodePort = 0
	if _, err := sm.Deploy(ctx, &DeployOptions{
		Config:      &cfgAuto,
		ClusterCode: "demo",
		ClusterID:   12,
	}); err != nil {
		t.Fatalf("Deploy external re-run failed: %v", err)
	}
	resolved, err := ResolveMasterBaseURL(ctx, mgr, &cfgAuto, "demo")
	if err != nil || resolved != "http://127.0.0.1:30880" {
		t.Fatalf("ResolveMasterBaseURL auto NodePort: got %q err=%v, want http://127.0.0.1:30880", resolved, err)
	}

	cfgOverride := cfgAuto
	cfgOverride.ExternalBaseURL = "https://seatunnel.example.com/"
	resolved, err = ResolveMasterBaseURL(ctx, mgr, &cfgOverride, "demo")
	if err != nil || resolved != "https://seatunnel.example.com" {
		t.Fatalf("ResolveMasterBaseURL override: got %q err=%v", resolved, err)
	}
}

func TestProxyServiceLinkedNodePortAndSAPullSecrets(t *testing.T) {
	ctx := context.Background()
	cs := fake.NewSimpleClientset(&corev1.ServiceAccount{
		ObjectMeta: metav1.ObjectMeta{Name: "seatunnel-application", Namespace: "ext-ns"},
		ImagePullSecrets: []corev1.LocalObjectReference{
			{Name: "corp-harbor"},
			{Name: "corp-harbor"},
			{Name: "backup-reg"},
		},
	})
	pm := NewJavaProxyManager(nil, nil)
	labels := map[string]string{LabelClusterCodeKey: "demo", LabelComponentKey: "stx-java-proxy"}

	cfgLinked := &SessionConfig{
		HostID:     1,
		Namespace:  "ext-ns",
		AccessMode: AccessModeExternal,
		JavaProxy:  JavaProxyConfig{Port: 31808, NodePort: 0},
	}
	if err := pm.ensureProxyService(ctx, cs, cfgLinked, "demo-proxy-linked", labels); err != nil {
		t.Fatalf("ensureProxyService linked failed: %v", err)
	}
	svcLinked, err := cs.CoreV1().Services("ext-ns").Get(ctx, "demo-proxy-linked", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get linked proxy svc: %v", err)
	}
	if svcLinked.Spec.Type != corev1.ServiceTypeNodePort || svcLinked.Spec.Ports[0].NodePort != 31808 || svcLinked.Spec.Ports[0].Port != 31808 {
		t.Fatalf("expected linked NodePort=Port=31808, got type=%s ports=%+v", svcLinked.Spec.Type, svcLinked.Spec.Ports)
	}

	cfgAuto := &SessionConfig{
		HostID:     1,
		Namespace:  "ext-ns",
		AccessMode: AccessModeExternal,
		JavaProxy:  JavaProxyConfig{Port: 18080, NodePort: 0},
	}
	if err := pm.ensureProxyService(ctx, cs, cfgAuto, "demo-proxy-auto", labels); err != nil {
		t.Fatalf("ensureProxyService auto failed: %v", err)
	}
	svcAuto, err := cs.CoreV1().Services("ext-ns").Get(ctx, "demo-proxy-auto", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get auto proxy svc: %v", err)
	}
	if svcAuto.Spec.Type != corev1.ServiceTypeNodePort || svcAuto.Spec.Ports[0].NodePort != 0 {
		t.Fatalf("expected auto NodePort=0, got type=%s ports=%+v", svcAuto.Spec.Type, svcAuto.Spec.Ports)
	}

	saSecrets, err := ServiceAccountPullSecrets(ctx, cs, "ext-ns", "seatunnel-application")
	if err != nil {
		t.Fatalf("ServiceAccountPullSecrets failed: %v", err)
	}
	if len(saSecrets) != 2 || saSecrets[0] != "corp-harbor" || saSecrets[1] != "backup-reg" {
		t.Fatalf("unexpected SA pull secrets: %+v", saSecrets)
	}
}

func TestReconcileProxyJarWithSpec_lifecycleAndPreservesStoppedReplicas(t *testing.T) {
	ctx := context.Background()
	jarBytes := []byte(strings.Repeat("a", 1024))
	loader := func(epoch string) ([]byte, error) {
		return jarBytes, nil
	}

	client := fake.NewSimpleClientset(buildTargetWorkloadSTS())
	mgr := newTestManager(client)
	pm := NewJavaProxyManager(mgr, loader)
	spec := testSessionConfig().CompanionProxySpec()

	t.Run("creates proxy with pod template jar sha annotation", func(t *testing.T) {
		updated, err := pm.ReconcileProxyJarWithSpec(ctx, spec, "e2e", 42, "v3")
		if err != nil {
			t.Fatalf("initial reconcile failed: %v", err)
		}
		if !updated {
			t.Fatal("expected initial reconcile to update")
		}
		cm, err := client.CoreV1().ConfigMaps("e2e-ns").Get(ctx, "stx-java-proxy-jar-e2e", metav1.GetOptions{})
		if err != nil {
			t.Fatalf("get configmap: %v", err)
		}
		dep, err := client.AppsV1().Deployments("e2e-ns").Get(ctx, "stx-java-proxy-e2e", metav1.GetOptions{})
		if err != nil {
			t.Fatalf("get deployment: %v", err)
		}
		sha := cm.Annotations[proxySHAAnnotation]
		if sha == "" {
			t.Fatal("expected non-empty configmap sha annotation")
		}
		if dep.Spec.Template.ObjectMeta.Annotations[proxySHAAnnotation] != sha {
			t.Fatalf("deployment template sha=%q, want %q", dep.Spec.Template.ObjectMeta.Annotations[proxySHAAnnotation], sha)
		}
		if dep.Spec.Replicas == nil || *dep.Spec.Replicas != 1 {
			t.Fatalf("expected replicas=1, got %v", dep.Spec.Replicas)
		}
	})

	t.Run("idempotent no-op with zero writes on same jar", func(t *testing.T) {
		client.ClearActions()
		updated, err := pm.ReconcileProxyJarWithSpec(ctx, spec, "e2e", 42, "v3")
		if err != nil {
			t.Fatalf("idempotent reconcile failed: %v", err)
		}
		if updated {
			t.Fatal("expected updated=false for matching jar")
		}
		for _, act := range client.Actions() {
			if act.GetVerb() != "get" {
				t.Fatalf("expected zero write actions, saw %s on %s", act.GetVerb(), act.GetResource().Resource)
			}
		}
	})

	t.Run("updates configmap and pod template sha while preserving existing annotations", func(t *testing.T) {
		dep, err := client.AppsV1().Deployments("e2e-ns").Get(ctx, "stx-java-proxy-e2e", metav1.GetOptions{})
		if err != nil {
			t.Fatalf("get deployment: %v", err)
		}
		oldSHA := dep.Spec.Template.ObjectMeta.Annotations[proxySHAAnnotation]
		dep.Spec.Template.ObjectMeta.Annotations["kubectl.kubernetes.io/restartedAt"] = "2026-01-01T00:00:00Z"
		dep.Spec.Template.ObjectMeta.Annotations["custom.example.com/keep"] = "yes"
		if _, err := client.AppsV1().Deployments("e2e-ns").Update(ctx, dep, metav1.UpdateOptions{}); err != nil {
			t.Fatalf("seed annotations: %v", err)
		}

		jarBytes = []byte(strings.Repeat("b", 1024))
		updated, err := pm.ReconcileProxyJarWithSpec(ctx, spec, "e2e", 42, "v3")
		if err != nil {
			t.Fatalf("upgrade reconcile failed: %v", err)
		}
		if !updated {
			t.Fatal("expected updated=true after jar changed")
		}
		cm, err := client.CoreV1().ConfigMaps("e2e-ns").Get(ctx, "stx-java-proxy-jar-e2e", metav1.GetOptions{})
		if err != nil {
			t.Fatalf("get configmap: %v", err)
		}
		depAfter, err := client.AppsV1().Deployments("e2e-ns").Get(ctx, "stx-java-proxy-e2e", metav1.GetOptions{})
		if err != nil {
			t.Fatalf("get deployment: %v", err)
		}
		newSHA := cm.Annotations[proxySHAAnnotation]
		if newSHA == "" || newSHA == oldSHA {
			t.Fatalf("expected configmap sha to change from %q, got %q", oldSHA, newSHA)
		}
		if string(cm.BinaryData[proxyJarFileKey]) != string(jarBytes) {
			t.Fatal("expected configmap binaryData to contain new jar bytes")
		}
		ann := depAfter.Spec.Template.ObjectMeta.Annotations
		if ann[proxySHAAnnotation] != newSHA {
			t.Fatalf("deployment template sha=%q, want %q", ann[proxySHAAnnotation], newSHA)
		}
		if ann["kubectl.kubernetes.io/restartedAt"] != "2026-01-01T00:00:00Z" {
			t.Fatalf("expected restartedAt annotation preserved, got %+v", ann)
		}
		if ann["custom.example.com/keep"] != "yes" {
			t.Fatalf("expected custom annotation preserved, got %+v", ann)
		}
		if depAfter.Spec.Replicas == nil || *depAfter.Spec.Replicas != 1 {
			t.Fatalf("expected running proxy replicas=1, got %v", depAfter.Spec.Replicas)
		}
	})

	t.Run("stopped proxy preserves replicas zero on jar upgrade", func(t *testing.T) {
		dep, err := client.AppsV1().Deployments("e2e-ns").Get(ctx, "stx-java-proxy-e2e", metav1.GetOptions{})
		if err != nil {
			t.Fatalf("get deployment: %v", err)
		}
		zero := int32(0)
		dep.Spec.Replicas = &zero
		if _, err := client.AppsV1().Deployments("e2e-ns").Update(ctx, dep, metav1.UpdateOptions{}); err != nil {
			t.Fatalf("scale to 0: %v", err)
		}

		jarBytes = []byte(strings.Repeat("c", 1024))
		updated, err := pm.ReconcileProxyJarWithSpec(ctx, spec, "e2e", 42, "v3")
		if err != nil {
			t.Fatalf("reconcile stopped proxy failed: %v", err)
		}
		if !updated {
			t.Fatal("expected updated=true for stopped proxy with new jar")
		}
		cm, err := client.CoreV1().ConfigMaps("e2e-ns").Get(ctx, "stx-java-proxy-jar-e2e", metav1.GetOptions{})
		if err != nil {
			t.Fatalf("get configmap: %v", err)
		}
		depAfter, err := client.AppsV1().Deployments("e2e-ns").Get(ctx, "stx-java-proxy-e2e", metav1.GetOptions{})
		if err != nil {
			t.Fatalf("get deployment: %v", err)
		}
		if depAfter.Spec.Replicas == nil || *depAfter.Spec.Replicas != 0 {
			t.Fatalf("expected stopped proxy replicas to remain 0, got %v", depAfter.Spec.Replicas)
		}
		if depAfter.Spec.Template.ObjectMeta.Annotations[proxySHAAnnotation] != cm.Annotations[proxySHAAnnotation] {
			t.Fatalf("expected stopped proxy template sha=%q, got %q", cm.Annotations[proxySHAAnnotation], depAfter.Spec.Template.ObjectMeta.Annotations[proxySHAAnnotation])
		}
		if depAfter.Spec.Template.ObjectMeta.Annotations["kubectl.kubernetes.io/restartedAt"] != "2026-01-01T00:00:00Z" {
			t.Fatalf("expected restartedAt annotation preserved on stopped proxy")
		}

		if _, err := pm.EnsureProxyWithSpec(ctx, spec, "e2e", 42, "v3"); err != nil {
			t.Fatalf("explicit EnsureProxyWithSpec failed: %v", err)
		}
		depStarted, err := client.AppsV1().Deployments("e2e-ns").Get(ctx, "stx-java-proxy-e2e", metav1.GetOptions{})
		if err != nil {
			t.Fatalf("get deployment after start: %v", err)
		}
		if depStarted.Spec.Replicas == nil || *depStarted.Spec.Replicas != 1 {
			t.Fatalf("expected explicit EnsureProxyWithSpec to restore replicas=1, got %v", depStarted.Spec.Replicas)
		}
	})

	t.Run("stamps missing pod template annotation on legacy deployment", func(t *testing.T) {
		dep, err := client.AppsV1().Deployments("e2e-ns").Get(ctx, "stx-java-proxy-e2e", metav1.GetOptions{})
		if err != nil {
			t.Fatalf("get deployment: %v", err)
		}
		delete(dep.Spec.Template.ObjectMeta.Annotations, proxySHAAnnotation)
		if _, err := client.AppsV1().Deployments("e2e-ns").Update(ctx, dep, metav1.UpdateOptions{}); err != nil {
			t.Fatalf("clear template sha annotation: %v", err)
		}

		updated, err := pm.ReconcileProxyJarWithSpec(ctx, spec, "e2e", 42, "v3")
		if err != nil {
			t.Fatalf("legacy reconcile failed: %v", err)
		}
		if !updated {
			t.Fatal("expected updated=true when legacy deployment lacks pod template sha annotation")
		}
		cm, err := client.CoreV1().ConfigMaps("e2e-ns").Get(ctx, "stx-java-proxy-jar-e2e", metav1.GetOptions{})
		if err != nil {
			t.Fatalf("get configmap: %v", err)
		}
		depAfter, err := client.AppsV1().Deployments("e2e-ns").Get(ctx, "stx-java-proxy-e2e", metav1.GetOptions{})
		if err != nil {
			t.Fatalf("get deployment after legacy reconcile: %v", err)
		}
		if depAfter.Spec.Template.ObjectMeta.Annotations[proxySHAAnnotation] != cm.Annotations[proxySHAAnnotation] {
			t.Fatalf("expected template sha=%q, got %q", cm.Annotations[proxySHAAnnotation], depAfter.Spec.Template.ObjectMeta.Annotations[proxySHAAnnotation])
		}

		client.ClearActions()
		updatedAgain, err := pm.ReconcileProxyJarWithSpec(ctx, spec, "e2e", 42, "v3")
		if err != nil {
			t.Fatalf("second reconcile failed: %v", err)
		}
		if updatedAgain {
			t.Fatal("expected updated=false once annotation is stamped")
		}
		for _, act := range client.Actions() {
			if act.GetVerb() != "get" {
				t.Fatalf("expected zero write actions after stamp, saw %s on %s", act.GetVerb(), act.GetResource().Resource)
			}
		}
	})
}
