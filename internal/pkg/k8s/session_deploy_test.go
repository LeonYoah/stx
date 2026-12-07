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

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func hasContainerPort(ports []corev1.ContainerPort, name string, port int32) bool {
	for _, p := range ports {
		if p.Name == name && p.ContainerPort == port {
			return true
		}
	}
	return false
}

func TestDeploy_workerContainerDeclaresMetricsPort(t *testing.T) {
	cases := []struct {
		name            string
		masterHTTPPort  int
		metricsPort     int
		wantWorkerPort  int32
		wantMasterExtra bool
	}{
		{
			name:           "default metrics port follows 8080 http port",
			masterHTTPPort: 8080,
			metricsPort:    0,
			wantWorkerPort: 8080,
		},
		{
			name:           "custom http port 18080 inherits metrics port",
			masterHTTPPort: 18080,
			metricsPort:    0,
			wantWorkerPort: 18080,
		},
		{
			name:           "legacy stx_deployed config with 18080 http and 8080 metrics port resolves to 18080",
			masterHTTPPort: 18080,
			metricsPort:    8080,
			wantWorkerPort: 18080,
		},
		{
			name:            "custom metrics port",
			masterHTTPPort:  8080,
			metricsPort:     9090,
			wantWorkerPort:  9090,
			wantMasterExtra: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := fake.NewSimpleClientset()
			mgr := newTestManager(client)
			sm := NewSessionManager(mgr)
			cfg := testSessionConfig()
			cfg.MasterHTTPPort = tc.masterHTTPPort
			cfg.MetricsPort = tc.metricsPort

			if _, err := sm.Deploy(context.Background(), &DeployOptions{
				Config:      cfg,
				ClusterCode: "e2e",
				ClusterID:   42,
			}); err != nil {
				t.Fatalf("Deploy error: %v", err)
			}

			workerSTS, err := client.AppsV1().StatefulSets("e2e-ns").Get(context.Background(), "e2e-worker", metav1.GetOptions{})
			if err != nil {
				t.Fatalf("get worker statefulset: %v", err)
			}
			workerPorts := workerSTS.Spec.Template.Spec.Containers[0].Ports
			if !hasContainerPort(workerPorts, "hazelcast-port", 5801) {
				t.Fatalf("worker missing hazelcast-port: %+v", workerPorts)
			}
			if !hasContainerPort(workerPorts, "metrics", tc.wantWorkerPort) {
				t.Fatalf("worker missing metrics port %d: %+v", tc.wantWorkerPort, workerPorts)
			}

			masterSTS, err := client.AppsV1().StatefulSets("e2e-ns").Get(context.Background(), "e2e-master", metav1.GetOptions{})
			if err != nil {
				t.Fatalf("get master statefulset: %v", err)
			}
			masterPorts := masterSTS.Spec.Template.Spec.Containers[0].Ports
			if !hasContainerPort(masterPorts, "http", int32(tc.masterHTTPPort)) {
				t.Fatalf("master missing http port %d: %+v", tc.masterHTTPPort, masterPorts)
			}
			gotMasterMetrics := hasContainerPort(masterPorts, "metrics", tc.wantWorkerPort)
			if gotMasterMetrics != tc.wantMasterExtra {
				t.Fatalf("master extra metrics port = %v, want %v (ports=%+v)", gotMasterMetrics, tc.wantMasterExtra, masterPorts)
			}
		})
	}
}

func TestDeploy_preInjectsEventReportIntoInitialConfigMap(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset()
	mgr := newTestManager(client)
	sm := NewSessionManager(mgr)
	cfg := testSessionConfig()

	if _, err := sm.Deploy(ctx, &DeployOptions{
		Config:      cfg,
		ClusterCode: "evsess",
		ClusterID:   55,
		EventReport: &ApplicationEventReportConfig{
			CallbackURL:       "http://stx.internal:17800/api/v1/sync/engine-events/55",
			AuthToken:         "tok-55",
			ReportNonTerminal: true,
		},
	}); err != nil {
		t.Fatalf("Deploy error: %v", err)
	}

	cm, err := client.CoreV1().ConfigMaps("e2e-ns").Get(ctx, "evsess-configs", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get configmap: %v", err)
	}
	stYAML := cm.Data["seatunnel.yaml"]
	if !strings.Contains(stYAML, "event-report-http") || !strings.Contains(stYAML, "http://stx.internal:17800/api/v1/sync/engine-events/55") || !strings.Contains(stYAML, "Bearer tok-55") || !strings.Contains(stYAML, "report-non-terminal-job-state: true") {
		t.Fatalf("expected initial ConfigMap seatunnel.yaml to contain event-report-http:\n%s", stYAML)
	}
	var createCMIdx, createSTSIdx int
	createCMIdx, createSTSIdx = -1, -1
	for i, act := range client.Actions() {
		if act.GetVerb() == "create" && act.GetResource().Resource == "configmaps" && createCMIdx == -1 {
			createCMIdx = i
		}
		if act.GetVerb() == "create" && act.GetResource().Resource == "statefulsets" && createSTSIdx == -1 {
			createSTSIdx = i
		}
	}
	if createCMIdx < 0 || createSTSIdx < 0 || createCMIdx >= createSTSIdx {
		t.Fatalf("expected ConfigMap created before StatefulSet, cmIdx=%d stsIdx=%d", createCMIdx, createSTSIdx)
	}
}

func TestDeploy_storageCredentialsSecretAndProductionPodTemplate(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset()
	sm := NewSessionManager(newTestManager(client))
	cfg := testSessionConfig()
	cfg.Checkpoint = &SessionStorageSpec{Enabled: true, StorageType: "S3", AccessKey: "checkpoint-ak", SecretKey: "checkpoint-sk"}
	cfg.IMAP = &SessionStorageSpec{Enabled: true, StorageType: "OSS", AccessKey: "imap-ak", SecretKey: "imap-sk"}
	cfg.Storage.DataStorageClass = "fast-ssd"
	cfg.Storage.DataSize = "20Gi"

	_, err := sm.Deploy(ctx, &DeployOptions{Config: cfg, ClusterCode: "e2e", ClusterID: 42, CreateRBAC: true})
	if err != nil {
		t.Fatalf("Deploy error: %v", err)
	}

	secret, err := client.CoreV1().Secrets("e2e-ns").Get(ctx, "e2e-storage-credentials", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get credential secret: %v", err)
	}
	if string(secret.Data["STX_CHECKPOINT_STORAGE_ACCESS_KEY"]) != "checkpoint-ak" || string(secret.Data["STX_IMAP_STORAGE_SECRET_KEY"]) != "imap-sk" {
		t.Fatalf("unexpected credential secret data keys: %+v", secret.Data)
	}
	cm, err := client.CoreV1().ConfigMaps("e2e-ns").Get(ctx, "e2e-configs", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get configmap: %v", err)
	}
	for file, content := range cm.Data {
		for _, plaintext := range []string{"checkpoint-ak", "checkpoint-sk", "imap-ak", "imap-sk"} {
			if strings.Contains(content, plaintext) {
				t.Fatalf("configmap %s contains plaintext credential", file)
			}
		}
	}

	sts, err := client.AppsV1().StatefulSets("e2e-ns").Get(ctx, "e2e-master", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get master statefulset: %v", err)
	}
	container := sts.Spec.Template.Spec.Containers[0]
	if container.StartupProbe == nil || container.StartupProbe.FailureThreshold < 30 {
		t.Fatalf("missing protective startup probe: %+v", container.StartupProbe)
	}
	if container.Lifecycle == nil || container.Lifecycle.PreStop == nil {
		t.Fatal("missing prestop lifecycle hook")
	}
	if container.SecurityContext == nil || container.SecurityContext.AllowPrivilegeEscalation == nil || *container.SecurityContext.AllowPrivilegeEscalation {
		t.Fatalf("missing non-privileged security context: %+v", container.SecurityContext)
	}
	if sts.Spec.Template.Spec.SecurityContext == nil || sts.Spec.Template.Spec.SecurityContext.SeccompProfile == nil {
		t.Fatal("missing pod seccomp security context")
	}
	if sts.Spec.Template.Annotations["stx.seatunnel.apache.org/config-sha256"] == "" {
		t.Fatal("missing config hash pod template annotation")
	}
	if len(sts.Spec.VolumeClaimTemplates) != 1 {
		t.Fatalf("expected one volume claim template, got %+v", sts.Spec.VolumeClaimTemplates)
	}
	claim := sts.Spec.VolumeClaimTemplates[0]
	if claim.Spec.StorageClassName == nil || *claim.Spec.StorageClassName != "fast-ssd" {
		t.Fatalf("unexpected storage class: %+v", claim.Spec.StorageClassName)
	}
	if claim.Spec.Resources.Requests.Storage().String() != "20Gi" {
		t.Fatalf("unexpected storage size: %s", claim.Spec.Resources.Requests.Storage().String())
	}
	envByName := map[string]corev1.EnvVar{}
	for _, item := range container.Env {
		envByName[item.Name] = item
	}
	for _, name := range []string{"STX_CHECKPOINT_STORAGE_ACCESS_KEY", "STX_CHECKPOINT_STORAGE_SECRET_KEY", "STX_IMAP_STORAGE_ACCESS_KEY", "STX_IMAP_STORAGE_SECRET_KEY"} {
		item, ok := envByName[name]
		if !ok || item.ValueFrom == nil || item.ValueFrom.SecretKeyRef == nil || item.ValueFrom.SecretKeyRef.Name != "e2e-storage-credentials" {
			t.Fatalf("missing secret env ref %s: %+v", name, container.Env)
		}
	}
}

func TestManualCleanupCommandIncludesFullLifecycleResources(t *testing.T) {
	cmd := ManualCleanupCommand("seatunnel", "demo")
	for _, resource := range []string{"statefulset", "deployment", "service", "configmap", "secret", "serviceaccount", "role", "rolebinding"} {
		if !strings.Contains(cmd, resource) {
			t.Fatalf("cleanup command missing %s: %s", resource, cmd)
		}
	}
	if strings.Contains(cmd, ",pvc") {
		t.Fatalf("cleanup command should preserve persistent volumes and omit pvc: %s", cmd)
	}
}

func TestStorageCredentialSecretPreservesExistingValuesForReadBackReferences(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset(&corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "e2e-storage-credentials",
			Namespace: "e2e-ns",
			Labels:    sessionLabels("e2e", 42, "storage-credentials"),
		},
		Data: map[string][]byte{
			"STX_CHECKPOINT_STORAGE_ACCESS_KEY": []byte("real-ak"),
			"STX_CHECKPOINT_STORAGE_SECRET_KEY": []byte("real-sk"),
		},
	})
	cfg := testSessionConfig()
	cfg.Checkpoint = &SessionStorageSpec{
		Enabled:   true,
		AccessKey: "${STX_CHECKPOINT_STORAGE_ACCESS_KEY}",
		SecretKey: "${STX_CHECKPOINT_STORAGE_SECRET_KEY}",
	}
	names := ResourceNamesFor("e2e")
	if err := ensureSessionStorageCredentialSecret(ctx, client, cfg, names, "e2e", 42); err != nil {
		t.Fatalf("ensure secret: %v", err)
	}
	secret, err := client.CoreV1().Secrets("e2e-ns").Get(ctx, "e2e-storage-credentials", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get secret: %v", err)
	}
	if string(secret.Data["STX_CHECKPOINT_STORAGE_ACCESS_KEY"]) != "real-ak" || string(secret.Data["STX_CHECKPOINT_STORAGE_SECRET_KEY"]) != "real-sk" {
		t.Fatalf("read-back references overwrote real credentials: %+v", secret.Data)
	}
	env := storageCredentialEnv(cfg, names.StorageCredentialSecret)
	if len(env) != 2 {
		t.Fatalf("expected env refs to remain for read-back placeholders, got %+v", env)
	}
}

func TestSessionConfigContentHashChangesWithConfigAndCredentials(t *testing.T) {
	cfg := testSessionConfig()
	base := sessionConfigContentHash(cfg, "e2e")
	changed := testSessionConfig()
	changed.MasterHTTPPort = 18080
	if sessionConfigContentHash(changed, "e2e") == base {
		t.Fatal("config hash did not change when config content changed")
	}
	withCredentials := testSessionConfig()
	withCredentials.Checkpoint = &SessionStorageSpec{Enabled: true, AccessKey: "ak", SecretKey: "sk"}
	if sessionConfigContentHash(withCredentials, "e2e") != base {
		t.Fatal("config hash must describe configmap content only")
	}
}

func TestSessionContainerCommandMaterializesCredentialConfig(t *testing.T) {
	cfg := &SessionConfig{
		Checkpoint: &SessionStorageSpec{Enabled: true, StorageType: "S3", AccessKey: "access", SecretKey: "secret"},
	}
	plain := sessionContainerCommand(&SessionConfig{}, "master")
	if strings.Join(plain, " ") != "/opt/seatunnel/bin/seatunnel-cluster.sh -r master" {
		t.Fatalf("expected direct command without storage credentials, got %v", plain)
	}
	cmd := sessionContainerCommand(cfg, "hybrid")
	if len(cmd) != 3 || cmd[0] != "/bin/bash" || cmd[1] != "-c" {
		t.Fatalf("expected bash materialization wrapper, got %v", cmd)
	}
	for _, fragment := range []string{
		"SEATUNNEL_CONFIG=$(materialize_config /opt/seatunnel/config/seatunnel.yaml)",
		"HAZELCAST_CONFIG=$(materialize_config \"/opt/seatunnel/config/hazelcast.yaml\")",
		"STX_CHECKPOINT_STORAGE_ACCESS_KEY",
		"STX_IMAP_STORAGE_SECRET_KEY",
		"exec /opt/seatunnel/bin/seatunnel-cluster.sh -r master_and_worker",
	} {
		if !strings.Contains(cmd[2], fragment) {
			t.Fatalf("credential materialization command missing %q: %s", fragment, cmd[2])
		}
	}
}
