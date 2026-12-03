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
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	k8syaml "k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/kubernetes/scheme"
)

func stripTransientManifestFields(node any) {
	m, ok := node.(map[string]any)
	if !ok {
		if list, isList := node.([]any); isList {
			for _, item := range list {
				stripTransientManifestFields(item)
			}
		}
		return
	}
	if meta, ok := m["metadata"].(map[string]any); ok {
		if ts, exists := meta["creationTimestamp"]; exists && ts == nil {
			delete(meta, "creationTimestamp")
		}
	}
	for _, val := range m {
		stripTransientManifestFields(val)
	}
}

func marshalK8sObjectToCleanYAML(t *testing.T, obj runtime.Object) string {
	t.Helper()
	rawJSON, err := json.Marshal(obj)
	if err != nil {
		t.Fatalf("marshal k8s object to json: %v", err)
	}
	var generic map[string]any
	if err := json.Unmarshal(rawJSON, &generic); err != nil {
		t.Fatalf("unmarshal k8s object json: %v", err)
	}
	delete(generic, "status")
	stripTransientManifestFields(generic)

	rawYAML, err := yaml.Marshal(generic)
	if err != nil {
		t.Fatalf("marshal cleaned k8s object to yaml: %v", err)
	}
	return strings.TrimSpace(string(rawYAML))
}

func joinYAMLDocuments(docs ...string) string {
	filtered := make([]string, 0, len(docs))
	for _, doc := range docs {
		trimmed := strings.TrimSpace(doc)
		if trimmed != "" {
			filtered = append(filtered, trimmed)
		}
	}
	return strings.Join(filtered, "\n---\n") + "\n"
}

func collectFakeClientsetManifests(t *testing.T, ctx context.Context, client kubernetes.Interface, ns string) []string {
	t.Helper()
	var docs []string

	cmList, err := client.CoreV1().ConfigMaps(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		t.Fatalf("list configmaps: %v", err)
	}
	sort.Slice(cmList.Items, func(i, j int) bool { return cmList.Items[i].Name < cmList.Items[j].Name })
	for i := range cmList.Items {
		item := cmList.Items[i].DeepCopy()
		item.TypeMeta = metav1.TypeMeta{APIVersion: "v1", Kind: "ConfigMap"}
		docs = append(docs, marshalK8sObjectToCleanYAML(t, item))
	}

	svcList, err := client.CoreV1().Services(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		t.Fatalf("list services: %v", err)
	}
	sort.Slice(svcList.Items, func(i, j int) bool { return svcList.Items[i].Name < svcList.Items[j].Name })
	for i := range svcList.Items {
		item := svcList.Items[i].DeepCopy()
		item.TypeMeta = metav1.TypeMeta{APIVersion: "v1", Kind: "Service"}
		docs = append(docs, marshalK8sObjectToCleanYAML(t, item))
	}

	stsList, err := client.AppsV1().StatefulSets(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		t.Fatalf("list statefulsets: %v", err)
	}
	sort.Slice(stsList.Items, func(i, j int) bool { return stsList.Items[i].Name < stsList.Items[j].Name })
	for i := range stsList.Items {
		item := stsList.Items[i].DeepCopy()
		item.TypeMeta = metav1.TypeMeta{APIVersion: "apps/v1", Kind: "StatefulSet"}
		docs = append(docs, marshalK8sObjectToCleanYAML(t, item))
	}

	depList, err := client.AppsV1().Deployments(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		t.Fatalf("list deployments: %v", err)
	}
	sort.Slice(depList.Items, func(i, j int) bool { return depList.Items[i].Name < depList.Items[j].Name })
	for i := range depList.Items {
		item := depList.Items[i].DeepCopy()
		item.TypeMeta = metav1.TypeMeta{APIVersion: "apps/v1", Kind: "Deployment"}
		docs = append(docs, marshalK8sObjectToCleanYAML(t, item))
	}

	saList, err := client.CoreV1().ServiceAccounts(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		t.Fatalf("list serviceaccounts: %v", err)
	}
	sort.Slice(saList.Items, func(i, j int) bool { return saList.Items[i].Name < saList.Items[j].Name })
	for i := range saList.Items {
		item := saList.Items[i].DeepCopy()
		item.TypeMeta = metav1.TypeMeta{APIVersion: "v1", Kind: "ServiceAccount"}
		docs = append(docs, marshalK8sObjectToCleanYAML(t, item))
	}

	roleList, err := client.RbacV1().Roles(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		t.Fatalf("list roles: %v", err)
	}
	sort.Slice(roleList.Items, func(i, j int) bool { return roleList.Items[i].Name < roleList.Items[j].Name })
	for i := range roleList.Items {
		item := roleList.Items[i].DeepCopy()
		item.TypeMeta = metav1.TypeMeta{APIVersion: "rbac.authorization.k8s.io/v1", Kind: "Role"}
		docs = append(docs, marshalK8sObjectToCleanYAML(t, item))
	}

	rbList, err := client.RbacV1().RoleBindings(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		t.Fatalf("list rolebindings: %v", err)
	}
	sort.Slice(rbList.Items, func(i, j int) bool { return rbList.Items[i].Name < rbList.Items[j].Name })
	for i := range rbList.Items {
		item := rbList.Items[i].DeepCopy()
		item.TypeMeta = metav1.TypeMeta{APIVersion: "rbac.authorization.k8s.io/v1", Kind: "RoleBinding"}
		docs = append(docs, marshalK8sObjectToCleanYAML(t, item))
	}

	return docs
}

func decodeAndValidateManifestBundle(t *testing.T, bundleName, content string) []runtime.Object {
	t.Helper()
	if strings.Contains(content, "pods/proxy") || strings.Contains(content, "services/proxy") {
		t.Fatalf("%s must not contain pods/proxy or services/proxy", bundleName)
	}
	if strings.Contains(content, "kind: ClusterRole") {
		t.Fatalf("%s must not contain ClusterRole or ClusterRoleBinding", bundleName)
	}

	dec := yaml.NewDecoder(bytes.NewBufferString(content))
	deserializer := scheme.Codecs.UniversalDeserializer()
	objects := make([]runtime.Object, 0)
	for {
		var raw map[string]any
		err := dec.Decode(&raw)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("%s contains invalid yaml: %v", bundleName, err)
		}
		if len(raw) == 0 {
			continue
		}
		apiVersion, _ := raw["apiVersion"].(string)
		kind, _ := raw["kind"].(string)
		meta, _ := raw["metadata"].(map[string]any)
		metaName, _ := meta["name"].(string)
		if strings.TrimSpace(apiVersion) == "" || strings.TrimSpace(kind) == "" || strings.TrimSpace(metaName) == "" {
			t.Fatalf("%s document missing apiVersion/kind/metadata.name: %+v", bundleName, raw)
		}

		docYAML, err := yaml.Marshal(raw)
		if err != nil {
			t.Fatalf("%s re-marshal doc %s/%s: %v", bundleName, kind, metaName, err)
		}
		docJSON, err := k8syaml.ToJSON(docYAML)
		if err != nil {
			t.Fatalf("%s convert doc %s/%s to json: %v", bundleName, kind, metaName, err)
		}
		obj, _, err := deserializer.Decode(docJSON, nil, nil)
		if err != nil {
			t.Fatalf("%s kubernetes scheme decode failed for %s/%s: %v", bundleName, kind, metaName, err)
		}
		objects = append(objects, obj)
	}
	if len(objects) == 0 {
		t.Fatalf("%s produced zero kubernetes objects", bundleName)
	}
	return objects
}

func renderSessionHybridManifestBundle(t *testing.T, ctx context.Context) string {
	t.Helper()
	const ns = "seatunnel-schema"
	const clusterCode = "sthybrid"

	client := fake.NewSimpleClientset()
	mgr := newTestManager(client)
	sm := NewSessionManager(mgr)
	proxyMgr := NewJavaProxyManager(mgr, func(string) ([]byte, error) {
		return []byte("PK\x03\x04stx-java-proxy-schema-hybrid"), nil
	})

	cfg := &SessionConfig{
		HostID:             1,
		Namespace:          ns,
		ManagementSource:   ManagementSourceSTXDeployed,
		AccessMode:         AccessModeInCluster,
		Version:            "3.1.0",
		Image:              "apache/seatunnel:3.1.0",
		ImagePullPolicy:    "IfNotPresent",
		ImagePullSecrets:   []string{"regcred"},
		ServiceAccount:     DefaultSeaTunnelRunnerServiceAccount,
		DeploymentMode:     "hybrid",
		HybridReplicas:     2,
		HybridWorkloadName: clusterCode + "-master-hybrid",
		MasterHTTPPort:     8080,
		HazelcastPort:      5801,
		MetricsPort:        8080,
		MetricsPath:        "/metrics",
		Resources: SessionResources{
			Hybrid: &ResourceRequirement{CPU: "500m", Memory: "1Gi"},
		},
		Storage: SessionStorage{
			CheckpointPVC: "seatunnel-ckpt-pvc",
		},
		JavaProxy: JavaProxyConfig{
			Mode:    JavaProxyModeManaged,
			Port:    18080,
			JVMOpts: "-Xms64m -Xmx256m",
		},
	}
	cfg.ApplyDefaults()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("hybrid SessionConfig.Validate: %v", err)
	}
	if _, err := sm.Deploy(ctx, &DeployOptions{
		Config:      cfg,
		ClusterCode: clusterCode,
		ClusterID:   101,
		CreateRBAC:  false,
		EventReport: &ApplicationEventReportConfig{
			CallbackURL: "http://stx-backend.stx.svc.cluster.local:17800/api/v1/sync/engine-events",
			AuthToken:   "schema-event-token",
		},
	}); err != nil {
		t.Fatalf("hybrid SessionManager.Deploy: %v", err)
	}
	if _, err := proxyMgr.EnsureProxy(ctx, cfg, clusterCode, 101, "v3"); err != nil {
		t.Fatalf("hybrid JavaProxyManager.EnsureProxy: %v", err)
	}

	docs := collectFakeClientsetManifests(t, ctx, client, ns)
	docs = append(docs,
		RenderSeaTunnelRunnerRBACYAML(ns, DefaultSeaTunnelRunnerServiceAccount),
		RenderMinimalRBACYAMLWithOptions(ns, DefaultSTXManagerServiceAccount, MinimalRBACOptions{
			IncludeDeleteRules:    true,
			IncludeSecretRules:    true,
			IncludeAppSubmitRules: true,
		}),
	)
	return joinYAMLDocuments(docs...)
}

func renderSessionSeparatedManifestBundle(t *testing.T, ctx context.Context) string {
	t.Helper()
	const ns = "seatunnel-schema"
	const clusterCode = "stsep"

	client := fake.NewSimpleClientset()
	mgr := newTestManager(client)
	sm := NewSessionManager(mgr)
	proxyMgr := NewJavaProxyManager(mgr, func(string) ([]byte, error) {
		return []byte("PK\x03\x04stx-java-proxy-schema-separated"), nil
	})

	cfg := &SessionConfig{
		HostID:             1,
		Namespace:          ns,
		ManagementSource:   ManagementSourceSTXDeployed,
		AccessMode:         AccessModeExternal,
		Version:            "3.1.0",
		Image:              "apache/seatunnel:3.1.0",
		ImagePullPolicy:    "IfNotPresent",
		ImagePullSecrets:   []string{"regcred"},
		DeploymentMode:     "separated",
		MasterWorkloadKind: "StatefulSet",
		MasterWorkloadName: clusterCode + "-master",
		MasterReplicas:     1,
		WorkerWorkloadKind: "StatefulSet",
		WorkerWorkloadName: clusterCode + "-worker",
		WorkerReplicas:     2,
		MasterHTTPPort:     8080,
		MasterNodePort:     30880,
		HazelcastPort:      5801,
		MetricsPort:        8080,
		MetricsPath:        "/metrics",
		Resources: SessionResources{
			Master: ResourceRequirement{CPU: "500m", Memory: "1Gi"},
			Worker: ResourceRequirement{CPU: "1", Memory: "2Gi"},
		},
		Checkpoint: &SessionStorageSpec{
			Enabled:     true,
			StorageType: "S3",
			Endpoint:    "http://minio.seatunnel-schema.svc.cluster.local:9000",
			Bucket:      "seatunnel-checkpoint",
			Namespace:   "/checkpoints",
		},
		IMAP: &SessionStorageSpec{
			Enabled:     true,
			StorageType: "S3",
			Endpoint:    "http://minio.seatunnel-schema.svc.cluster.local:9000",
			Bucket:      "seatunnel-imap",
			Namespace:   "/imap",
		},
		JavaProxy: JavaProxyConfig{
			Mode:     JavaProxyModeManaged,
			Port:     18080,
			NodePort: 30881,
			JVMOpts:  "-Xms64m -Xmx256m",
		},
	}
	cfg.ApplyDefaults()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("separated SessionConfig.Validate: %v", err)
	}
	if _, err := sm.Deploy(ctx, &DeployOptions{
		Config:      cfg,
		ClusterCode: clusterCode,
		ClusterID:   102,
		CreateRBAC:  true,
	}); err != nil {
		t.Fatalf("separated SessionManager.Deploy: %v", err)
	}
	if _, err := proxyMgr.EnsureProxy(ctx, cfg, clusterCode, 102, "v3"); err != nil {
		t.Fatalf("separated JavaProxyManager.EnsureProxy: %v", err)
	}

	docs := collectFakeClientsetManifests(t, ctx, client, ns)
	docs = append(docs, RenderSeaTunnelRunnerRBACYAML(ns, DefaultSeaTunnelRunnerServiceAccount))
	return joinYAMLDocuments(docs...)
}

func renderApplicationSTIP41ManifestBundle(t *testing.T, ctx context.Context) (string, *AssembledApplication) {
	t.Helper()
	const ns = "seatunnel-app"
	const templateCode = "appdemo"

	activeDeadline := int64(7200)
	tplCfg := &ApplicationTemplateConfig{
		HostID:                1,
		Namespace:             ns,
		AccessMode:            AccessModeExternal,
		Version:               "3.1.0",
		Image:                 "apache/seatunnel:3.1.0",
		ImagePullPolicy:       "IfNotPresent",
		ImagePullSecrets:      []string{"regcred"},
		ServiceAccount:        DefaultSeaTunnelAppServiceAccount,
		MasterMemoryMB:        1024,
		MasterCPUCores:        1,
		MasterPort:            5801,
		WorkerCount:           2,
		WorkerMemoryMB:        1024,
		WorkerCPUCores:        1,
		WorkerSlots:           2,
		RetentionSeconds:      3600,
		ActiveDeadlineSeconds: &activeDeadline,
		CheckpointPVC:         "seatunnel-app-ckpt-pvc",
		ConfigSource: ApplicationConfigSource{
			Mode:          ConfigSourceSTXManaged,
			ConfigMapName: ManagedAppConfigMapName(templateCode),
			Files:         []string{"seatunnel.yaml", "hazelcast-master.yaml"},
		},
		ExtraConfigMaps: []ApplicationConfigMapEntry{
			{
				Entry: "custom",
				Data:  map[string]string{"custom.properties": "k=v"},
			},
		},
		ExtraSecretData:    map[string]string{"extra.token": "placeholder"},
		MasterLabels:       map[string]string{"env": "schema-test"},
		MasterAnnotations:  map[string]string{"team": "data-platform"},
		MasterNodeSelector: map[string]string{"kubernetes.io/os": "linux"},
		MasterTolerations: []ApplicationToleration{
			{Key: "workload", Value: "seatunnel", Effect: "NoSchedule"},
		},
		Env: []ApplicationEnvVar{
			{Name: "TZ", Value: "UTC"},
			{Name: "DB_PASS", SecretRef: "db-credentials", Key: "password"},
		},
		EnvFrom: []ApplicationEnvFrom{
			{Source: "configmap", Name: "shared-app-env"},
		},
		JavaProxy: JavaProxyConfig{
			Mode:     JavaProxyModeManaged,
			Port:     18080,
			NodePort: 30882,
			JVMOpts:  "-Xms64m -Xmx256m",
		},
	}
	tplCfg.ApplyDefaults()
	if err := tplCfg.Validate(); err != nil {
		t.Fatalf("ApplicationTemplateConfig.Validate: %v", err)
	}

	assembled, err := AssembleApplicationResources(&ApplicationSubmitRequest{
		Template:            tplCfg,
		ApplicationID:       "appdemo-run-001",
		ApplicationName:     "appdemo",
		JobID:               9001001,
		JobConfig:           "env { job.mode = BATCH }\nsource { FakeSource {} }\nsink { Console {} }\n",
		TemplateClusterID:   201,
		TemplateClusterCode: templateCode,
		SyncJobInstanceID:   301,
		EventReport: &ApplicationEventReportConfig{
			CallbackURL: "http://stx-backend.stx.svc.cluster.local:17800/api/v1/sync/engine-events",
			AuthToken:   "schema-app-event-token",
		},
	})
	if err != nil {
		t.Fatalf("AssembleApplicationResources: %v", err)
	}

	proxyClient := fake.NewSimpleClientset()
	proxyMgr := NewJavaProxyManager(newTestManager(proxyClient), func(string) ([]byte, error) {
		return []byte("PK\x03\x04stx-java-proxy-schema-app"), nil
	})
	if _, err := proxyMgr.EnsureProxyWithSpec(ctx, tplCfg.CompanionProxySpec(), templateCode, 201, "v3"); err != nil {
		t.Fatalf("application JavaProxyManager.EnsureProxyWithSpec: %v", err)
	}

	docs := []string{
		marshalK8sObjectToCleanYAML(t, assembled.Job),
		marshalK8sObjectToCleanYAML(t, assembled.Service),
		marshalK8sObjectToCleanYAML(t, assembled.Secret),
	}
	if assembled.RestNodePortService != nil {
		docs = append(docs, marshalK8sObjectToCleanYAML(t, assembled.RestNodePortService))
	}
	if assembled.TemplateRuntimeConfigMap != nil {
		docs = append(docs, marshalK8sObjectToCleanYAML(t, assembled.TemplateRuntimeConfigMap))
	}
	for _, cm := range assembled.ConfigMaps {
		docs = append(docs, marshalK8sObjectToCleanYAML(t, cm))
	}
	docs = append(docs, collectFakeClientsetManifests(t, ctx, proxyClient, ns)...)
	docs = append(docs,
		RenderSeaTunnelAppRunnerRBACYAML(ns, DefaultSeaTunnelAppServiceAccount),
		RenderNamespaceGrantYAML(ns, "stx", DefaultSTXManagerServiceAccount, MinimalRBACOptions{
			IncludeDeleteRules:    true,
			IncludeSecretRules:    true,
			IncludeAppSubmitRules: true,
		}),
	)
	return joinYAMLDocuments(docs...), assembled
}

func TestDumpRenderedK8sManifests(t *testing.T) {
	ctx := context.Background()

	hybridYAML := renderSessionHybridManifestBundle(t, ctx)
	hybridObjs := decodeAndValidateManifestBundle(t, "session-hybrid.yaml", hybridYAML)
	var foundHybridSTS, foundHybridCM, foundHybridProxyDep, foundHybridRunnerRole bool
	for _, obj := range hybridObjs {
		switch typed := obj.(type) {
		case *appsv1.StatefulSet:
			if typed.Name == "sthybrid-master-hybrid" && typed.Spec.Replicas != nil && *typed.Spec.Replicas == 2 {
				foundHybridSTS = true
			}
		case *corev1.ConfigMap:
			if typed.Name == "sthybrid-configs" && typed.Data["seatunnel.yaml"] != "" && typed.Data["hazelcast.yaml"] != "" {
				foundHybridCM = true
			}
		case *appsv1.Deployment:
			if typed.Name == "stx-java-proxy-sthybrid" {
				foundHybridProxyDep = true
			}
		case *rbacv1.Role:
			if typed.Name == DefaultSeaTunnelRunnerServiceAccount+"-role" {
				foundHybridRunnerRole = true
			}
		}
	}
	if !foundHybridSTS || !foundHybridCM || !foundHybridProxyDep || !foundHybridRunnerRole {
		t.Fatalf("session-hybrid bundle missing expected objects: sts=%v cm=%v proxyDep=%v runnerRole=%v",
			foundHybridSTS, foundHybridCM, foundHybridProxyDep, foundHybridRunnerRole)
	}

	separatedYAML := renderSessionSeparatedManifestBundle(t, ctx)
	separatedObjs := decodeAndValidateManifestBundle(t, "session-separated.yaml", separatedYAML)
	var foundMasterSTS, foundWorkerSTS, foundNodePortSvc, foundJarCM bool
	for _, obj := range separatedObjs {
		switch typed := obj.(type) {
		case *appsv1.StatefulSet:
			if typed.Name == "stsep-master" {
				foundMasterSTS = true
			}
			if typed.Name == "stsep-worker" {
				foundWorkerSTS = true
			}
		case *corev1.Service:
			if typed.Name == "stsep-master" && typed.Spec.Type == corev1.ServiceTypeNodePort {
				foundNodePortSvc = true
			}
		case *corev1.ConfigMap:
			if typed.Name == "stx-java-proxy-jar-stsep" && len(typed.BinaryData[proxyJarFileKey]) > 0 {
				foundJarCM = true
			}
		}
	}
	if !foundMasterSTS || !foundWorkerSTS || !foundNodePortSvc || !foundJarCM {
		t.Fatalf("session-separated bundle missing expected objects: masterSTS=%v workerSTS=%v nodePortSvc=%v jarCM=%v",
			foundMasterSTS, foundWorkerSTS, foundNodePortSvc, foundJarCM)
	}

	appYAML, assembled := renderApplicationSTIP41ManifestBundle(t, ctx)
	appObjs := decodeAndValidateManifestBundle(t, "application-stip41.yaml", appYAML)
	if assembled.Job == nil || assembled.Job.Spec.Suspend == nil || !*assembled.Job.Spec.Suspend {
		t.Fatalf("expected STIP-41 Job spec.suspend=true, got %+v", assembled.Job)
	}
	if assembled.Job.Spec.TTLSecondsAfterFinished == nil || *assembled.Job.Spec.TTLSecondsAfterFinished != 3600 {
		t.Fatalf("expected STIP-41 Job ttlSecondsAfterFinished=3600, got %+v", assembled.Job.Spec.TTLSecondsAfterFinished)
	}
	if assembled.Job.Spec.BackoffLimit == nil || *assembled.Job.Spec.BackoffLimit != 0 {
		t.Fatalf("expected STIP-41 Job backoffLimit=0, got %+v", assembled.Job.Spec.BackoffLimit)
	}
	if assembled.Service == nil || assembled.Service.Spec.ClusterIP != corev1.ClusterIPNone {
		t.Fatalf("expected STIP-41 headless Service, got %+v", assembled.Service)
	}
	if assembled.Secret == nil || strings.TrimSpace(assembled.Secret.StringData[AppJobConfigKey]) == "" {
		t.Fatalf("expected STIP-41 Secret with %s", AppJobConfigKey)
	}
	if assembled.TemplateRuntimeConfigMap == nil {
		t.Fatalf("expected STIP-41 template runtime ConfigMap")
	}

	var foundJob, foundHeadlessSvc, foundSecret, foundRuntimeCM, foundAppRunnerRole bool
	for _, obj := range appObjs {
		switch typed := obj.(type) {
		case *batchv1.Job:
			if typed.Name == "appdemo-run-001" && typed.Spec.Suspend != nil && *typed.Spec.Suspend &&
				typed.Spec.TTLSecondsAfterFinished != nil && *typed.Spec.TTLSecondsAfterFinished == 3600 {
				foundJob = true
			}
		case *corev1.Service:
			if typed.Name == "appdemo-run-001" && typed.Spec.ClusterIP == corev1.ClusterIPNone {
				foundHeadlessSvc = true
			}
		case *corev1.Secret:
			if typed.Name == "appdemo-run-001" && typed.StringData[AppJobConfigKey] != "" {
				foundSecret = true
			}
		case *corev1.ConfigMap:
			if typed.Name == TemplateRuntimeConfigMapName("appdemo") {
				foundRuntimeCM = true
			}
		case *rbacv1.Role:
			if typed.Name == DefaultSeaTunnelAppServiceAccount+"-role" {
				foundAppRunnerRole = true
			}
		}
	}
	if !foundJob || !foundHeadlessSvc || !foundSecret || !foundRuntimeCM || !foundAppRunnerRole {
		t.Fatalf("application-stip41 bundle missing expected objects: job=%v svc=%v secret=%v runtimeCM=%v appRunnerRole=%v",
			foundJob, foundHeadlessSvc, foundSecret, foundRuntimeCM, foundAppRunnerRole)
	}

	dumpDir := strings.TrimSpace(os.Getenv("STX_K8S_SCHEMA_DUMP_DIR"))
	if dumpDir == "" {
		return
	}
	if err := os.MkdirAll(dumpDir, 0o755); err != nil {
		t.Fatalf("create STX_K8S_SCHEMA_DUMP_DIR %q: %v", dumpDir, err)
	}
	outputs := map[string]string{
		"session-hybrid.yaml":     hybridYAML,
		"session-separated.yaml":  separatedYAML,
		"application-stip41.yaml": appYAML,
	}
	for name, payload := range outputs {
		target := filepath.Join(dumpDir, name)
		if err := os.WriteFile(target, []byte(payload), 0o644); err != nil {
			t.Fatalf("write manifest %q: %v", target, err)
		}
		info, err := os.Stat(target)
		if err != nil || info.Size() == 0 {
			t.Fatalf("expected non-empty dumped manifest %q, err=%v", target, err)
		}
	}
}
