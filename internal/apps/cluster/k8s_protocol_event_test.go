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
	"errors"
	"strings"
	"testing"

	"github.com/LeonYoah/stx/internal/pkg/k8s"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

type recordingEventChannelEnabler struct {
	svc            *Service
	called         bool
	clusterID      uint
	version        string
	callbackURL    string
	patchConfigMap bool
	returnErr      error
}

func (r *recordingEventChannelEnabler) EnableEventChannelForK8sDeploy(ctx context.Context, clusterID uint, version string, callbackURL string) error {
	r.called = true
	r.clusterID = clusterID
	r.version = version
	r.callbackURL = callbackURL
	if r.returnErr != nil {
		return r.returnErr
	}
	if r.patchConfigMap && r.svc != nil {
		files, err := r.svc.ReadK8sConfigMapByID(ctx, clusterID)
		if err != nil {
			return err
		}
		patched, err := k8s.PatchSeatunnelYAMLEventReport(files["seatunnel.yaml"], callbackURL+"/api/v1/sync/engine-events/1", "tok-race-free", true)
		if err != nil {
			return err
		}
		return r.svc.WriteK8sConfigMapFileByID(ctx, clusterID, "seatunnel.yaml", patched)
	}
	return nil
}

type preparingEventChannelEnabler struct {
	recordingEventChannelEnabler
	prepared *K8sEventChannelSettings
}

func (p *preparingEventChannelEnabler) PrepareEventChannelForK8sDeploy(_ context.Context, clusterID uint, version string, callbackURL string) (*K8sEventChannelSettings, error) {
	p.called = true
	p.clusterID = clusterID
	p.version = version
	p.callbackURL = callbackURL
	return p.prepared, p.returnErr
}

func TestCreateKubernetesSessionPreDeployEventInjectionOrder(t *testing.T) {
	ctx := context.Background()

	t.Run("patches ConfigMap before creating StatefulSets to avoid subPath race", func(t *testing.T) {
		cs := fake.NewSimpleClientset()
		svc := setupK8sAppTestService(t, cs)
		enabler := &recordingEventChannelEnabler{svc: svc, patchConfigMap: true}
		svc.SetK8sEventChannelEnabler(enabler)

		res, err := svc.CreateKubernetes(ctx, &K8sClusterCreateRequest{
			Name:               "sess-ev-order",
			ClusterCode:        "sessev",
			Version:            "3.1.0",
			HostID:             1,
			ManagementSource:   string(k8s.ManagementSourceSTXDeployed),
			Namespace:          "sess-ns",
			Image:              "apache/seatunnel:3.1.0",
			JavaProxyMode:      string(k8s.JavaProxyModeDisabled),
			EnableEventChannel: true,
			STXCallbackURL:     "http://stx.internal:17800",
		})
		if err != nil {
			t.Fatalf("CreateKubernetes failed: %v", err)
		}
		if !enabler.called || enabler.version != "3.1.0" || res.EventChannelWarning != "" {
			t.Fatalf("expected enabler called cleanly, called=%v version=%q warn=%q", enabler.called, enabler.version, res.EventChannelWarning)
		}

		cm, err := cs.CoreV1().ConfigMaps("sess-ns").Get(ctx, "sessev-configs", metav1.GetOptions{})
		if err != nil {
			t.Fatalf("get configmap: %v", err)
		}
		if !strings.Contains(cm.Data["seatunnel.yaml"], "event-report-http") || !strings.Contains(cm.Data["seatunnel.yaml"], "Bearer tok-race-free") {
			t.Fatalf("expected patched seatunnel.yaml in ConfigMap:\n%s", cm.Data["seatunnel.yaml"])
		}

		createCMIdx, updateCMIdx, createSTSIdx := -1, -1, -1
		for i, act := range cs.Actions() {
			if act.GetResource().Resource == "configmaps" && act.GetVerb() == "create" && createCMIdx == -1 {
				createCMIdx = i
			}
			if act.GetResource().Resource == "configmaps" && act.GetVerb() == "update" && updateCMIdx == -1 {
				updateCMIdx = i
			}
			if act.GetResource().Resource == "statefulsets" && act.GetVerb() == "create" && createSTSIdx == -1 {
				createSTSIdx = i
			}
		}
		if createCMIdx < 0 || updateCMIdx < 0 || createSTSIdx < 0 || !(createCMIdx < updateCMIdx && updateCMIdx < createSTSIdx) {
			t.Fatalf("expected action order create(cm) < update(cm) < create(sts), got cm=%d upd=%d sts=%d", createCMIdx, updateCMIdx, createSTSIdx)
		}
	})

	t.Run("preparer injects event-report-http into initial ConfigMap create", func(t *testing.T) {
		cs := fake.NewSimpleClientset()
		svc := setupK8sAppTestService(t, cs)
		preparer := &preparingEventChannelEnabler{
			prepared: &K8sEventChannelSettings{
				CallbackURL:       "http://stx.internal:17800/api/v1/sync/engine-events/2",
				AuthToken:         "prep-tok",
				ReportNonTerminal: true,
			},
		}
		svc.SetK8sEventChannelEnabler(preparer)

		if _, err := svc.CreateKubernetes(ctx, &K8sClusterCreateRequest{
			Name:               "sess-prep",
			ClusterCode:        "sessprep",
			Version:            "3.1.0",
			HostID:             1,
			ManagementSource:   string(k8s.ManagementSourceSTXDeployed),
			Namespace:          "sess-ns",
			Image:              "apache/seatunnel:3.1.0",
			JavaProxyMode:      string(k8s.JavaProxyModeDisabled),
			EnableEventChannel: true,
			STXCallbackURL:     "http://stx.internal:17800",
		}); err != nil {
			t.Fatalf("CreateKubernetes with preparer failed: %v", err)
		}
		cm, err := cs.CoreV1().ConfigMaps("sess-ns").Get(ctx, "sessprep-configs", metav1.GetOptions{})
		if err != nil {
			t.Fatalf("get configmap: %v", err)
		}
		if !strings.Contains(cm.Data["seatunnel.yaml"], "Bearer prep-tok") {
			t.Fatalf("expected initial ConfigMap to contain prepared token:\n%s", cm.Data["seatunnel.yaml"])
		}
	})

	t.Run("adopted session passes empty version override so restart_required is true", func(t *testing.T) {
		cs := fake.NewSimpleClientset(
			&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "sess-ns"}},
			&appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: "adopted-master", Namespace: "sess-ns"}},
			&corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: "adopted-svc", Namespace: "sess-ns"}},
			&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "adopted-cm", Namespace: "sess-ns"}, Data: map[string]string{"seatunnel.yaml": "seatunnel: {}"}},
		)
		svc := setupK8sAppTestService(t, cs)
		enabler := &recordingEventChannelEnabler{}
		svc.SetK8sEventChannelEnabler(enabler)

		if _, err := svc.CreateKubernetes(ctx, &K8sClusterCreateRequest{
			Name:               "adopted-sess",
			Version:            "3.1.0",
			HostID:             1,
			ManagementSource:   string(k8s.ManagementSourceAdopted),
			Namespace:          "sess-ns",
			MasterWorkloadName: "adopted-master",
			MasterServiceName:  "adopted-svc",
			ConfigMapName:      "adopted-cm",
			JavaProxyMode:      string(k8s.JavaProxyModeDisabled),
			EnableEventChannel: true,
			STXCallbackURL:     "http://stx.internal:17800",
		}); err != nil {
			t.Fatalf("CreateKubernetes adopted failed: %v", err)
		}
		if !enabler.called || enabler.version != "" {
			t.Fatalf("expected adopted session to pass empty versionOverride for RestartRequired=true, called=%v version=%q", enabler.called, enabler.version)
		}
	})
}

func TestK8sAppTemplateProtocolFieldsEventChannelAndRestV1(t *testing.T) {
	ctx := context.Background()
	cs := fake.NewSimpleClientset(
		&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "seatunnel-application", Namespace: "app-ns"}},
	)
	svc := setupK8sAppTestService(t, cs)
	enabler := &recordingEventChannelEnabler{}
	svc.SetK8sEventChannelEnabler(enabler)

	if _, err := svc.CreateK8sApplicationTemplate(ctx, &K8sAppTemplateRequest{
		Name:               "bad-loopback-tpl",
		HostID:             1,
		Namespace:          "app-ns",
		Image:              "apache/seatunnel:3.1.0",
		ServiceAccount:     "seatunnel-application",
		JavaProxyMode:      string(k8s.JavaProxyModeDisabled),
		EnableEventChannel: true,
		STXCallbackURL:     "http://127.0.0.1:17800",
	}); !errors.Is(err, ErrEventCallbackLoopback) {
		t.Fatalf("expected ErrEventCallbackLoopback, got %v", err)
	}

	trueVal := true
	falseVal := false
	res31Default, err := svc.CreateK8sApplicationTemplate(ctx, &K8sAppTemplateRequest{
		Name:           "default-31-restv1",
		ClusterCode:    "def31rv1",
		HostID:         1,
		Namespace:      "app-ns",
		Image:          "apache/seatunnel:3.1.0",
		ServiceAccount: "seatunnel-application",
		ConfigSource:   k8s.ApplicationConfigSource{Mode: k8s.ConfigSourceSTXManaged},
		JavaProxyMode:  string(k8s.JavaProxyModeDisabled),
	})
	if err != nil {
		t.Fatalf("CreateK8sApplicationTemplate 3.1.0 default failed: %v", err)
	}
	cfg31Default := res31Default.Cluster.K8sApplicationConfig()
	if cfg31Default == nil || !cfg31Default.EffectiveEnableHazelcastRestV1("") {
		t.Fatalf("expected 3.1.0 nil enable_hazelcast_rest_v1 to default true, got %+v", cfg31Default)
	}
	cmDefault31, err := cs.CoreV1().ConfigMaps("app-ns").Get(ctx, "stx-app-cfg-def31rv1", metav1.GetOptions{})
	if err != nil || !strings.Contains(cmDefault31.Data["hazelcast-master.yaml"], "enabled: true") {
		t.Fatalf("expected default 3.1.0 managed ConfigMap to enable rest-api v1, err=%v data=%+v", err, cmDefault31)
	}

	res31ExplicitFalse, err := svc.CreateK8sApplicationTemplate(ctx, &K8sAppTemplateRequest{
		Name:                  "explicit-false-31",
		ClusterCode:           "expfalse31",
		HostID:                1,
		Namespace:             "app-ns",
		Image:                 "apache/seatunnel:3.1.0",
		ServiceAccount:        "seatunnel-application",
		EnableHazelcastRestV1: &falseVal,
		JavaProxyMode:         string(k8s.JavaProxyModeDisabled),
	})
	if err != nil {
		t.Fatalf("CreateK8sApplicationTemplate explicit false failed: %v", err)
	}
	cfg31ExplicitFalse := res31ExplicitFalse.Cluster.K8sApplicationConfig()
	if cfg31ExplicitFalse == nil || cfg31ExplicitFalse.EnableHazelcastRestV1 == nil || *cfg31ExplicitFalse.EnableHazelcastRestV1 {
		t.Fatalf("expected explicit false enable_hazelcast_rest_v1 preserved on 3.1.0, got %+v", cfg31ExplicitFalse)
	}

	res31, err := svc.CreateK8sApplicationTemplate(ctx, &K8sAppTemplateRequest{
		Name:                  "full-protocol-31",
		ClusterCode:           "full31",
		HostID:                1,
		Namespace:             "app-ns",
		Image:                 "apache/seatunnel:3.1.0",
		ImagePullPolicy:       "Always",
		ServiceAccount:        "seatunnel-application",
		SeatunnelHome:         "/opt/seatunnel",
		CheckpointDirectory:   "/opt/seatunnel/checkpoints",
		SecretDirectory:       "/etc/seatunnel-secrets/application",
		CheckpointPVC:         "ckpt-pvc",
		StartupTimeoutMillis:  180000,
		SeatunnelConfigFile:   "config/seatunnel.yaml",
		Log4jConfigFile:       "log4j2_client.properties",
		WorkerHazelcastConfig: "hazelcast-worker.yaml",
		JVMOptionsFile:        "jvm_options",
		MasterJVMOptionsFile:  "jvm_master_options",
		WorkerJVMOptionsFile:  "jvm_worker_options",
		MasterLabels:          map[string]string{"tier": "master"},
		WorkerLabels:          map[string]string{"tier": "worker"},
		MasterAnnotations:     map[string]string{"a": "1"},
		WorkerAnnotations:     map[string]string{"b": "2"},
		MasterNodeSelector:    map[string]string{"role": "m"},
		WorkerNodeSelector:    map[string]string{"role": "w"},
		MasterTolerations:     []k8s.ApplicationToleration{{Key: "k1", Value: "v1", Effect: "NoSchedule"}},
		WorkerTolerations:     []k8s.ApplicationToleration{{Key: "k2", Effect: "NoExecute"}},
		EnvFrom:               []k8s.ApplicationEnvFrom{{Source: "configmap", Name: "shared-cm"}},
		ConfigSource:          k8s.ApplicationConfigSource{Mode: k8s.ConfigSourceSTXManaged},
		ManagedFiles:          map[string]string{"seatunnel.yaml": "seatunnel:\n  engine:\n    backup-count: 0\n"},
		ExtraConfigMaps:       []k8s.ApplicationConfigMapEntry{{Entry: "custom", Data: map[string]string{"a.conf": "x=1"}}},
		ExtraSecretData:       map[string]string{"API_KEY": "initial-secret"},
		EnableHazelcastRestV1: &trueVal,
		EnableEventChannel:    true,
		STXCallbackURL:        "http://stx.internal:17800",
		JavaProxyMode:         string(k8s.JavaProxyModeDisabled),
	})
	if err != nil {
		t.Fatalf("CreateK8sApplicationTemplate full protocol failed: %v", err)
	}
	cfg31 := res31.Cluster.K8sApplicationConfig()
	if cfg31 == nil {
		t.Fatalf("expected parsed application config")
	}
	if cfg31.MasterHTTPPort == nil || *cfg31.MasterHTTPPort != 0 {
		t.Fatalf("expected 3.1.0 default master_http_port=0, got %v", cfg31.MasterHTTPPort)
	}
	if !cfg31.EffectiveEnableHazelcastRestV1("") || cfg31.MasterHazelcastConfig != "hazelcast-master.yaml" {
		t.Fatalf("expected EnableHazelcastRestV1 + MasterHazelcastConfig set, got %+v", cfg31)
	}
	if cfg31.ExtraSecretData["API_KEY"] != "initial-secret" || len(cfg31.ExtraConfigMaps) != 1 || cfg31.CheckpointPVC != "ckpt-pvc" {
		t.Fatalf("protocol fields not persisted properly: %+v", cfg31)
	}
	if !enabler.called || enabler.clusterID != res31.Cluster.ID || enabler.callbackURL != "http://stx.internal:17800" {
		t.Fatalf("expected event channel enabler called for app template, got %+v", enabler)
	}
	cm, err := cs.CoreV1().ConfigMaps("app-ns").Get(ctx, "stx-app-cfg-full31", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get managed configmap: %v", err)
	}
	if !strings.Contains(cm.Data["hazelcast-master.yaml"], "enabled: true") {
		t.Fatalf("expected rest-api.enabled=true in managed hazelcast-master.yaml:\n%s", cm.Data["hazelcast-master.yaml"])
	}

	updRes, err := svc.UpdateK8sApplicationTemplate(ctx, res31.Cluster.ID, &K8sAppTemplateRequest{
		Name:                  "full-protocol-31",
		HostID:                1,
		Namespace:             "app-ns",
		Image:                 "apache/seatunnel:3.1.0",
		ServiceAccount:        "seatunnel-application",
		ConfigSource:          k8s.ApplicationConfigSource{Mode: k8s.ConfigSourceSTXManaged},
		ExtraSecretData:       map[string]string{"API_KEY": "******"},
		EnableHazelcastRestV1: &falseVal,
		JavaProxyMode:         string(k8s.JavaProxyModeDisabled),
	})
	if err != nil {
		t.Fatalf("UpdateK8sApplicationTemplate failed: %v", err)
	}
	updCfg := updRes.Cluster.K8sApplicationConfig()
	if updCfg.ExtraSecretData["API_KEY"] != "initial-secret" {
		t.Fatalf("expected masked extra_secret_data preserved on update, got %+v", updCfg.ExtraSecretData)
	}
	if updCfg.EnableHazelcastRestV1 == nil || *updCfg.EnableHazelcastRestV1 {
		t.Fatalf("expected explicit false enable_hazelcast_rest_v1 preserved after update, got %+v", updCfg.EnableHazelcastRestV1)
	}
	cmAfter, err := cs.CoreV1().ConfigMaps("app-ns").Get(ctx, "stx-app-cfg-full31", metav1.GetOptions{})
	if err != nil || !strings.Contains(cmAfter.Data["hazelcast-master.yaml"], "enabled: false") {
		t.Fatalf("expected hazelcast rest-api disabled on update, err=%v yaml:\n%s", err, cmAfter.Data["hazelcast-master.yaml"])
	}

	res311, err := svc.CreateK8sApplicationTemplate(ctx, &K8sAppTemplateRequest{
		Name:           "default-311",
		ClusterCode:    "def311",
		HostID:         1,
		Namespace:      "app-ns",
		Image:          "apache/seatunnel:3.1.1",
		ServiceAccount: "seatunnel-application",
		JavaProxyMode:  string(k8s.JavaProxyModeDisabled),
	})
	if err != nil {
		t.Fatalf("CreateK8sApplicationTemplate 3.1.1 failed: %v", err)
	}
	cfg311 := res311.Cluster.K8sApplicationConfig()
	if cfg311.MasterHTTPPort == nil || *cfg311.MasterHTTPPort != 8080 {
		t.Fatalf("expected 3.1.1 default master_http_port=8080, got %v", cfg311.MasterHTTPPort)
	}
	if cfg311.EffectiveEnableHazelcastRestV1("") {
		t.Fatalf("expected 3.1.1 default enable_hazelcast_rest_v1=false, got %+v", cfg311.EnableHazelcastRestV1)
	}

	res32, err := svc.CreateK8sApplicationTemplate(ctx, &K8sAppTemplateRequest{
		Name:           "default-32",
		ClusterCode:    "def32",
		HostID:         1,
		Namespace:      "app-ns",
		Image:          "apache/seatunnel:3.2.0",
		ServiceAccount: "seatunnel-application",
		JavaProxyMode:  string(k8s.JavaProxyModeDisabled),
	})
	if err != nil {
		t.Fatalf("CreateK8sApplicationTemplate 3.2.0 failed: %v", err)
	}
	cfg32 := res32.Cluster.K8sApplicationConfig()
	if cfg32.MasterHTTPPort == nil || *cfg32.MasterHTTPPort != 8080 {
		t.Fatalf("expected 3.2.0 default master_http_port=8080, got %v", cfg32.MasterHTTPPort)
	}
	if k8s.EffectiveExposeMasterNodePort(cfg32) || cfg32.ExposeMasterNodePort == nil || *cfg32.ExposeMasterNodePort {
		t.Fatalf("expected in_cluster expose_master_node_port default false, got %+v", cfg32.ExposeMasterNodePort)
	}

	resExtDefault, err := svc.CreateK8sApplicationTemplate(ctx, &K8sAppTemplateRequest{
		Name:           "ext-default-np-tpl",
		ClusterCode:    "extdefnp",
		HostID:         1,
		Namespace:      "app-ns",
		AccessMode:     string(k8s.AccessModeExternal),
		Image:          "apache/seatunnel:3.1.0",
		ServiceAccount: "seatunnel-application",
		JavaProxyMode:  string(k8s.JavaProxyModeDisabled),
	})
	if err != nil {
		t.Fatalf("CreateK8sApplicationTemplate external default failed: %v", err)
	}
	if cfg := resExtDefault.Cluster.K8sApplicationConfig(); cfg == nil || cfg.ExposeMasterNodePort == nil || !*cfg.ExposeMasterNodePort || !k8s.EffectiveExposeMasterNodePort(cfg) {
		t.Fatalf("expected external template expose_master_node_port default true, got %+v", cfg)
	}
	extDefaultInfo, err := svc.GetWithInfo(ctx, resExtDefault.Cluster.ID)
	if err != nil {
		t.Fatalf("GetWithInfo external default failed: %v", err)
	}
	if rawApp, _ := extDefaultInfo.Config["kubernetes_application"].(map[string]interface{}); rawApp["expose_master_node_port"] != true {
		t.Fatalf("expected GetWithInfo expose_master_node_port=true, got %+v", rawApp["expose_master_node_port"])
	}

	resExtOff, err := svc.CreateK8sApplicationTemplate(ctx, &K8sAppTemplateRequest{
		Name:                 "ext-explicit-off-tpl",
		ClusterCode:          "extoff",
		HostID:               1,
		Namespace:            "app-ns",
		AccessMode:           string(k8s.AccessModeExternal),
		Image:                "apache/seatunnel:3.1.0",
		ServiceAccount:       "seatunnel-application",
		ExposeMasterNodePort: &falseVal,
		JavaProxyMode:        string(k8s.JavaProxyModeDisabled),
	})
	if err != nil {
		t.Fatalf("CreateK8sApplicationTemplate external explicit false failed: %v", err)
	}
	if cfg := resExtOff.Cluster.K8sApplicationConfig(); cfg == nil || cfg.ExposeMasterNodePort == nil || *cfg.ExposeMasterNodePort || k8s.EffectiveExposeMasterNodePort(cfg) {
		t.Fatalf("expected external template explicit expose_master_node_port=false preserved, got %+v", cfg)
	}
	extOffInfo, err := svc.GetWithInfo(ctx, resExtOff.Cluster.ID)
	if err != nil {
		t.Fatalf("GetWithInfo external explicit false failed: %v", err)
	}
	if rawApp, _ := extOffInfo.Config["kubernetes_application"].(map[string]interface{}); rawApp["expose_master_node_port"] != false {
		t.Fatalf("expected GetWithInfo explicit false preserved, got %+v", rawApp["expose_master_node_port"])
	}

	resExtNP, err := svc.CreateK8sApplicationTemplate(ctx, &K8sAppTemplateRequest{
		Name:                 "ext-nodeport-tpl",
		ClusterCode:          "extnp",
		HostID:               1,
		Namespace:            "app-ns",
		AccessMode:           string(k8s.AccessModeExternal),
		Image:                "apache/seatunnel:3.1.0",
		ServiceAccount:       "seatunnel-application",
		ExposeMasterNodePort: &trueVal,
		JavaProxyMode:        string(k8s.JavaProxyModeDisabled),
	})
	if err != nil {
		t.Fatalf("CreateK8sApplicationTemplate with expose_master_node_port failed: %v", err)
	}
	if cfg := resExtNP.Cluster.K8sApplicationConfig(); cfg == nil || !k8s.EffectiveExposeMasterNodePort(cfg) {
		t.Fatalf("expected expose_master_node_port=true persisted on create, got %+v", cfg)
	}

	updExtNP, err := svc.UpdateK8sApplicationTemplate(ctx, resExtNP.Cluster.ID, &K8sAppTemplateRequest{
		Name:                 "ext-nodeport-tpl",
		HostID:               1,
		Namespace:            "app-ns",
		AccessMode:           string(k8s.AccessModeExternal),
		Image:                "apache/seatunnel:3.1.0",
		ServiceAccount:       "seatunnel-application",
		ExposeMasterNodePort: &falseVal,
		JavaProxyMode:        string(k8s.JavaProxyModeDisabled),
	})
	if err != nil {
		t.Fatalf("UpdateK8sApplicationTemplate clearing expose_master_node_port failed: %v", err)
	}
	if cfg := updExtNP.Cluster.K8sApplicationConfig(); cfg == nil || cfg.ExposeMasterNodePort == nil || *cfg.ExposeMasterNodePort || k8s.EffectiveExposeMasterNodePort(cfg) {
		t.Fatalf("expected expose_master_node_port=false persisted on update, got %+v", cfg)
	}

	legacyRaw := resExtNP.Cluster.Config["kubernetes_application"].(map[string]interface{})
	delete(legacyRaw, "expose_master_node_port")
	resExtNP.Cluster.Config["kubernetes_application"] = legacyRaw
	if err := svc.repo.Update(ctx, resExtNP.Cluster); err != nil {
		t.Fatalf("simulate legacy db record without expose_master_node_port failed: %v", err)
	}
	legacyDetail, err := svc.GetWithInfo(ctx, resExtNP.Cluster.ID)
	if err != nil {
		t.Fatalf("GetWithInfo legacy record failed: %v", err)
	}
	if rawApp, _ := legacyDetail.Config["kubernetes_application"].(map[string]interface{}); rawApp["expose_master_node_port"] != true {
		t.Fatalf("expected legacy external template detail response to normalize expose_master_node_port=true, got %+v", rawApp)
	}
	listedInfos, _, err := svc.ListWithInfo(ctx, &ClusterFilter{Scope: ClusterScopeAppTemplates, Page: 1, PageSize: 20})
	if err != nil {
		t.Fatalf("ListWithInfo app templates failed: %v", err)
	}
	foundLegacy := false
	for _, item := range listedInfos {
		if item.ID == resExtNP.Cluster.ID {
			foundLegacy = true
			if rawApp, _ := item.Config["kubernetes_application"].(map[string]interface{}); rawApp["expose_master_node_port"] != true {
				t.Fatalf("expected legacy external template list response to normalize expose_master_node_port=true, got %+v", rawApp)
			}
		}
		if item.ID == resExtOff.Cluster.ID {
			if rawApp, _ := item.Config["kubernetes_application"].(map[string]interface{}); rawApp["expose_master_node_port"] != false {
				t.Fatalf("expected explicit-false template list response to stay false, got %+v", rawApp)
			}
		}
	}
	if !foundLegacy {
		t.Fatalf("expected legacy template in ListWithInfo results")
	}
}
