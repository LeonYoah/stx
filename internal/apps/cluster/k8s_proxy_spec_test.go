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
	"testing"

	"github.com/LeonYoah/stx/internal/pkg/infra"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestK8sSessionConfigStrictAndCompanionProxySpec(t *testing.T) {
	ctx := context.Background()
	hostID := uint(1)

	sessionCluster := &Cluster{
		ID:        10,
		Name:      "k8s-sess",
		InfraType: string(infra.TypeK8sSession),
		K8sHostID: &hostID,
		Config: ClusterConfig{
			"kubernetes": map[string]interface{}{
				"host_id":              1,
				"namespace":            "sess-ns",
				"access_mode":          "in_cluster",
				"master_workload_name": "st-master",
				"java_proxy": map[string]interface{}{
					"mode": "managed",
					"port": 18080,
				},
			},
		},
	}
	if sessionCluster.K8sSessionConfig() == nil {
		t.Fatalf("expected non-nil K8sSessionConfig for k8s session")
	}
	sessSpec := sessionCluster.K8sCompanionProxyConfig()
	if sessSpec == nil || sessSpec.Standalone || len(sessSpec.CloneWorkloads) == 0 || sessSpec.Namespace != "sess-ns" {
		t.Fatalf("unexpected session companion proxy spec: %+v", sessSpec)
	}

	legacySessionCluster := &Cluster{
		ID:        11,
		Name:      "k8s-legacy",
		InfraType: "kubernetes",
		Config:    sessionCluster.Config,
	}
	if legacySessionCluster.K8sSessionConfig() == nil {
		t.Fatalf("expected legacy kubernetes infra type to keep K8sSessionConfig")
	}

	tplCluster := &Cluster{
		ID:        20,
		Name:      "app-tpl",
		InfraType: string(infra.TypeK8sAppTemplate),
		K8sHostID: &hostID,
		Config: ClusterConfig{
			"kubernetes_application": map[string]interface{}{
				"host_id":         1,
				"namespace":       "app-ns",
				"access_mode":     "external",
				"image":           "apache/seatunnel:3.1.1",
				"service_account": "seatunnel-application",
				"java_proxy": map[string]interface{}{
					"mode": "managed",
					"port": 18081,
				},
			},
			"kubernetes": map[string]interface{}{
				"host_id":          1,
				"namespace":        "app-ns",
				"stx_callback_url": "http://legacy-stx:17800",
			},
		},
	}
	if tplCluster.K8sSessionConfig() != nil {
		t.Fatalf("K8sSessionConfig must return nil for kubernetes_application_template even with legacy kubernetes map")
	}
	tplSpec := tplCluster.K8sCompanionProxyConfig()
	if tplSpec == nil || !tplSpec.Standalone || len(tplSpec.CloneWorkloads) != 0 {
		t.Fatalf("unexpected app template companion proxy spec: %+v", tplSpec)
	}
	if tplSpec.STXCallbackURL != "http://legacy-stx:17800" || tplSpec.JavaProxy.Port != 18081 {
		t.Fatalf("expected legacy fallback stx_callback_url and port 18081, got %+v", tplSpec)
	}

	parentID := uint(20)
	instCluster := &Cluster{
		ID:              30,
		Name:            "app-run-1",
		InfraType:       string(infra.TypeK8sAppInstance),
		K8sHostID:       &hostID,
		ParentClusterID: &parentID,
		Config: ClusterConfig{
			"kubernetes_application_instance": map[string]interface{}{
				"application_id": "app-run-1",
				"namespace":      "app-ns",
				"host_id":        1,
				"access_mode":    "external",
				"template_id":    20,
			},
			"kubernetes": map[string]interface{}{
				"host_id":   1,
				"namespace": "app-ns",
			},
		},
	}
	if instCluster.K8sSessionConfig() != nil {
		t.Fatalf("K8sSessionConfig must return nil for kubernetes_application_instance")
	}
	instSpec := instCluster.K8sCompanionProxyConfig()
	if instSpec == nil || instSpec.JavaProxy.Mode != k8s.JavaProxyModeReuseCluster || instSpec.JavaProxy.ReuseClusterID != 20 {
		t.Fatalf("expected app instance proxy spec to reuse parent template 20, got %+v", instSpec)
	}

	cs := fake.NewSimpleClientset(
		&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "seatunnel-application", Namespace: "app-ns"}},
	)
	svc := setupK8sAppTestService(t, cs)

	created, err := svc.CreateK8sApplicationTemplate(ctx, &K8sAppTemplateRequest{
		Name:           "clean-tpl",
		ClusterCode:    "cleantpl",
		HostID:         1,
		Namespace:      "app-ns",
		Image:          "apache/seatunnel:3.1.1",
		ServiceAccount: "seatunnel-application",
		ConfigSource:   k8s.ApplicationConfigSource{Mode: k8s.ConfigSourceImageDefault},
		JavaProxyMode:  string(k8s.JavaProxyModeDisabled),
	})
	if err != nil {
		t.Fatalf("CreateK8sApplicationTemplate failed: %v", err)
	}
	if _, hasLegacy := created.Cluster.Config["kubernetes"]; hasLegacy {
		t.Fatalf("CreateK8sApplicationTemplate must not write fake Config[\"kubernetes\"]")
	}

	if err := svc.SetK8sSTXCallbackURL(ctx, created.Cluster.ID, "http://stx.example:17800"); err != nil {
		t.Fatalf("SetK8sSTXCallbackURL on app template failed: %v", err)
	}
	cbURL, err := svc.GetK8sSTXCallbackURL(ctx, created.Cluster.ID)
	if err != nil || cbURL != "http://stx.example:17800" {
		t.Fatalf("GetK8sSTXCallbackURL mismatch: url=%q err=%v", cbURL, err)
	}
	reloaded, err := svc.repo.GetByID(ctx, created.Cluster.ID, false)
	if err != nil {
		t.Fatalf("reload template: %v", err)
	}
	if _, hasLegacy := reloaded.Config["kubernetes"]; hasLegacy {
		t.Fatalf("SetK8sSTXCallbackURL must not write fake Config[\"kubernetes\"]")
	}

	jvmOpts := "-Xmx768m"
	proxyPort := 18085
	noRestart := false
	if _, err := svc.UpdateSTXJavaProxyConfig(ctx, created.Cluster.ID, &UpdateSTXJavaProxyConfigRequest{
		JvmOpts: &jvmOpts,
		Port:    &proxyPort,
		Restart: &noRestart,
	}); err != nil {
		t.Fatalf("UpdateSTXJavaProxyConfig on app template failed: %v", err)
	}
	reloaded, _ = svc.repo.GetByID(ctx, created.Cluster.ID, false)
	if _, hasLegacy := reloaded.Config["kubernetes"]; hasLegacy {
		t.Fatalf("UpdateSTXJavaProxyConfig on app template must not write Config[\"kubernetes\"]")
	}
	if reloaded.K8sCompanionProxyConfig().JavaProxy.JVMOpts != "-Xmx768m" || reloaded.K8sCompanionProxyConfig().JavaProxy.Port != 18085 {
		t.Fatalf("expected updated jvm_opts and port on app template, got %+v", reloaded.K8sCompanionProxyConfig())
	}

	ephemeral, err := svc.RegisterEphemeralAppCluster(ctx, &RegisterEphemeralAppClusterRequest{
		TemplateClusterID: created.Cluster.ID,
		SyncJobInstanceID: 99,
		ApplicationID:     "clean-run-1",
		HostID:            1,
		Namespace:         "app-ns",
		AccessMode:        k8s.AccessModeInCluster,
		Version:           "3.1.1",
		Image:             "apache/seatunnel:3.1.1",
	})
	if err != nil {
		t.Fatalf("RegisterEphemeralAppCluster failed: %v", err)
	}
	if _, hasLegacy := ephemeral.Config["kubernetes"]; hasLegacy {
		t.Fatalf("RegisterEphemeralAppCluster must not write fake Config[\"kubernetes\"]")
	}
	resolvedSpec, resolvedCode, err := svc.ResolveK8sCompanionProxyTarget(ctx, ephemeral)
	if err != nil || resolvedCode != "cleantpl" || resolvedSpec.JavaProxy.Port != 18085 || resolvedSpec.JavaProxy.JVMOpts != "-Xmx768m" {
		t.Fatalf("ResolveK8sCompanionProxyTarget failed: code=%q spec=%+v err=%v", resolvedCode, resolvedSpec, err)
	}
}
