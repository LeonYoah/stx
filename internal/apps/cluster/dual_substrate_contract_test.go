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
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	installerapp "github.com/LeonYoah/stx/internal/apps/installer"
	"github.com/LeonYoah/stx/internal/pkg/infra"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

type dualSubstrateHostProvider struct {
	hosts map[uint]*HostInfo
}

func (p *dualSubstrateHostProvider) GetHostByID(_ context.Context, id uint) (*HostInfo, error) {
	if h, ok := p.hosts[id]; ok {
		return h, nil
	}
	return nil, errors.New("host not found")
}

type dualSubstrateAgentCall struct {
	agentID     string
	commandType string
	params      map[string]string
}

type dualSubstrateAgentSender struct {
	calls   []dualSubstrateAgentCall
	handler func(agentID, commandType string, params map[string]string) (bool, string, error)
}

func (s *dualSubstrateAgentSender) SendCommand(_ context.Context, agentID, commandType string, params map[string]string) (bool, string, error) {
	copied := make(map[string]string, len(params))
	for k, v := range params {
		copied[k] = v
	}
	s.calls = append(s.calls, dualSubstrateAgentCall{
		agentID:     agentID,
		commandType: commandType,
		params:      copied,
	})
	if s.handler != nil {
		return s.handler(agentID, commandType, copied)
	}
	return true, `{"success":true}`, nil
}

func dualSubstrateMatrix() []infra.Type {
	return []infra.Type{
		infra.TypeBareMetal,
		infra.TypeK8sSession,
		infra.TypeK8sAppTemplate,
		infra.TypeYarnSession,
	}
}

func newDualSubstrateProxyDeployment(ns, code string, readyReplicas int32) *appsv1.Deployment {
	replicas := int32(1)
	depName, _, _ := k8s.ProxyResourceNames(code)
	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      depName,
			Namespace: ns,
			Labels: map[string]string{
				k8s.LabelManagedByKey:   k8s.LabelManagedByValue,
				k8s.LabelClusterCodeKey: code,
				k8s.LabelComponentKey:   "stx-java-proxy",
			},
		},
		Spec: appsv1.DeploymentSpec{
			Replicas: &replicas,
			Selector: &metav1.LabelSelector{
				MatchLabels: map[string]string{
					k8s.LabelClusterCodeKey: code,
					k8s.LabelComponentKey:   "stx-java-proxy",
				},
			},
		},
		Status: appsv1.DeploymentStatus{
			ReadyReplicas: readyReplicas,
		},
	}
}

func newDualSubstrateSessionCluster(t *testing.T, repo *Repository, code, ns string, source k8s.ManagementSource, accessMode k8s.AccessMode, externalBaseURL string, proxyCfg map[string]interface{}) *Cluster {
	t.Helper()
	hostID := uint(11)
	k8sMap := map[string]interface{}{
		"host_id":              hostID,
		"namespace":            ns,
		"management_source":    string(source),
		"access_mode":          string(accessMode),
		"external_base_url":    externalBaseURL,
		"image":                "apache/seatunnel:3.1.0",
		"master_workload_kind": "StatefulSet",
		"master_workload_name": code + "-master",
		"master_replicas":      1,
		"worker_workload_kind": "StatefulSet",
		"worker_workload_name": code + "-worker",
		"worker_replicas":      1,
		"master_service_name":  code + "-master",
		"cluster_service_name": code,
		"configmap_name":       code + "-configs",
		"master_http_port":     8080,
		"hazelcast_port":       5801,
	}
	if proxyCfg != nil {
		k8sMap["java_proxy"] = proxyCfg
	}
	c := &Cluster{
		Name:           "sess-" + code,
		ClusterCode:    code,
		DeploymentMode: DeploymentModeSeparated,
		Version:        "3.1.0",
		Status:         ClusterStatusRunning,
		InfraType:      string(infra.TypeK8sSession),
		K8sHostID:      &hostID,
		Config:         ClusterConfig{"kubernetes": k8sMap},
	}
	if err := repo.Create(context.Background(), c); err != nil {
		t.Fatalf("create k8s session cluster: %v", err)
	}
	return c
}

func newDualSubstrateAppTemplateCluster(t *testing.T, repo *Repository, code, ns string, cfgMode k8s.ConfigSourceMode, cmName string, proxyCfg map[string]interface{}) *Cluster {
	t.Helper()
	hostID := uint(11)
	appMap := map[string]interface{}{
		"host_id":         hostID,
		"namespace":       ns,
		"access_mode":     string(k8s.AccessModeInCluster),
		"image":           "apache/seatunnel:3.1.0",
		"service_account": k8s.DefaultSeaTunnelAppServiceAccount,
		"config_source": map[string]interface{}{
			"mode":           string(cfgMode),
			"configmap_name": cmName,
		},
	}
	if proxyCfg != nil {
		appMap["java_proxy"] = proxyCfg
	}
	c := &Cluster{
		Name:           "apptpl-" + code,
		ClusterCode:    code,
		DeploymentMode: DeploymentModeSeparated,
		Version:        "3.1.0",
		Status:         ClusterStatusRunning,
		InfraType:      string(infra.TypeK8sAppTemplate),
		K8sHostID:      &hostID,
		Config:         ClusterConfig{"kubernetes_application": appMap},
	}
	if err := repo.Create(context.Background(), c); err != nil {
		t.Fatalf("create k8s app template cluster: %v", err)
	}
	return c
}

func newDualSubstrateBareMetalCluster(t *testing.T, repo *Repository, name string, status ClusterStatus) *Cluster {
	t.Helper()
	c := &Cluster{
		Name:           name,
		ClusterCode:    "bmcode",
		DeploymentMode: DeploymentModeHybrid,
		Version:        "3.1.0",
		Status:         status,
		InstallDir:     "/opt/seatunnel",
		InfraType:      string(infra.TypeBareMetal),
		Config:         ClusterConfig{},
	}
	if err := repo.Create(context.Background(), c); err != nil {
		t.Fatalf("create bare metal cluster: %v", err)
	}
	node := &ClusterNode{
		ClusterID:     c.ID,
		HostID:        1,
		Role:          NodeRoleMasterWorker,
		InstallDir:    "/opt/seatunnel",
		HazelcastPort: 5801,
		APIPort:       8080,
		Status:        NodeStatusRunning,
	}
	if status == ClusterStatusStopped {
		node.Status = NodeStatusStopped
	}
	if err := repo.AddNode(context.Background(), node); err != nil {
		t.Fatalf("add bare metal node: %v", err)
	}
	return c
}

func TestDualSubstrate_CompanionJavaProxyRouting(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()

	for _, substrate := range dualSubstrateMatrix() {
		t.Run(string(substrate), func(t *testing.T) {
			db, cleanup := setupServiceTestDB(t)
			defer cleanup()
			repo := NewRepository(db)
			agentSender := &dualSubstrateAgentSender{
				handler: func(_ string, commandType string, params map[string]string) (bool, string, error) {
					if commandType == "status" && params["service"] == "stx_java_proxy" {
						return true, `{"managed":true,"running":true,"healthy":true,"endpoint":"http://127.0.0.1:18080","port":18080,"pid":4321}`, nil
					}
					return false, "unexpected command", nil
				},
			}
			hostProv := &dualSubstrateHostProvider{
				hosts: map[uint]*HostInfo{
					1: {
						ID:            1,
						Name:          "bm-master-1",
						IPAddress:     "10.10.0.21",
						AgentID:       "agent-bm-1",
						AgentStatus:   "installed",
						LastHeartbeat: &now,
					},
				},
			}
			client := fake.NewSimpleClientset(
				newDualSubstrateProxyDeployment("st-dual", "sessproxy", 1),
				newDualSubstrateProxyDeployment("st-dual", "appproxy", 1),
			)
			svc := NewService(repo, hostProv, &ServiceConfig{HeartbeatTimeout: 30 * time.Second})
			svc.SetAgentCommandSender(agentSender)
			svc.SetK8sDependencies(newFakeK8sManager(client), func(string) ([]byte, error) { return []byte("jar"), nil }, nil)

			switch substrate {
			case infra.TypeBareMetal:
				c := newDualSubstrateBareMetalCluster(t, repo, "bm-proxy", ClusterStatusRunning)
				if spec := c.K8sCompanionProxyConfig(); spec != nil {
					t.Fatalf("bare_metal must not build K8s companion proxy spec, got %+v", spec)
				}
				status, err := svc.GetSTXJavaProxyStatus(ctx, c.ID)
				if err != nil {
					t.Fatalf("bare_metal GetSTXJavaProxyStatus: %v", err)
				}
				if len(agentSender.calls) != 1 || agentSender.calls[0].params["service"] != "stx_java_proxy" {
					t.Fatalf("expected agent sender status call for bare_metal, got %+v", agentSender.calls)
				}
				if !status.Running || !status.Healthy || status.Endpoint != "http://10.10.0.21:18080" || status.PID != 4321 {
					t.Fatalf("unexpected bare_metal proxy status: %+v", status)
				}

			case infra.TypeK8sSession:
				c := newDualSubstrateSessionCluster(t, repo, "sessproxy", "st-dual", k8s.ManagementSourceSTXDeployed, k8s.AccessModeInCluster, "", nil)
				spec := c.K8sCompanionProxyConfig()
				if spec == nil || spec.Standalone || len(spec.CloneWorkloads) == 0 {
					t.Fatalf("expected non-standalone K8s Session proxy spec with CloneWorkloads, got %+v", spec)
				}
				baseURL, _, err := svc.ResolveK8sCompanionProxyEndpoint(ctx, c)
				if err != nil {
					t.Fatalf("ResolveK8sCompanionProxyEndpoint session: %v", err)
				}
				if baseURL != "http://stx-java-proxy-sessproxy.st-dual.svc.cluster.local:18080" {
					t.Fatalf("unexpected session proxy baseURL %q", baseURL)
				}
				status, err := svc.GetSTXJavaProxyStatus(ctx, c.ID)
				if err != nil {
					t.Fatalf("session GetSTXJavaProxyStatus: %v", err)
				}
				if len(agentSender.calls) != 0 {
					t.Fatalf("k8s session must never invoke agent sender, got %d calls", len(agentSender.calls))
				}
				if status.Role != "" || status.PID != 0 || status.HostName != "st-dual/stx-java-proxy-sessproxy" || !status.Running {
					t.Fatalf("unexpected k8s session proxy status: %+v", status)
				}

			case infra.TypeK8sAppTemplate:
				c := newDualSubstrateAppTemplateCluster(t, repo, "appproxy", "st-dual", k8s.ConfigSourceImageDefault, "", nil)
				spec := c.K8sCompanionProxyConfig()
				if spec == nil || !spec.Standalone || len(spec.CloneWorkloads) != 0 {
					t.Fatalf("expected standalone K8s App Template proxy spec without CloneWorkloads, got %+v", spec)
				}
				baseURL, _, err := svc.ResolveK8sCompanionProxyEndpoint(ctx, c)
				if err != nil {
					t.Fatalf("ResolveK8sCompanionProxyEndpoint app template: %v", err)
				}
				if baseURL != "http://stx-java-proxy-appproxy.st-dual.svc.cluster.local:18080" {
					t.Fatalf("unexpected app template proxy baseURL %q", baseURL)
				}
				status, err := svc.GetSTXJavaProxyStatus(ctx, c.ID)
				if err != nil {
					t.Fatalf("app template GetSTXJavaProxyStatus: %v", err)
				}
				if len(agentSender.calls) != 0 {
					t.Fatalf("k8s app template must never invoke agent sender, got %d calls", len(agentSender.calls))
				}
				if status.HostName != "st-dual/stx-java-proxy-appproxy" || !status.Managed || !status.Running {
					t.Fatalf("unexpected app template proxy status: %+v", status)
				}

				parentID := c.ID
				ephemeral := &Cluster{
					ID:              999,
					Name:            "app-run-1",
					ClusterCode:     "apprun1",
					InfraType:       string(infra.TypeK8sAppInstance),
					ParentClusterID: &parentID,
					AutoRegistered:  true,
					K8sHostID:       c.K8sHostID,
				}
				instSpec := ephemeral.K8sCompanionProxyConfig()
				if instSpec == nil || instSpec.JavaProxy.Mode != k8s.JavaProxyModeReuseCluster || instSpec.JavaProxy.ReuseClusterID != c.ID {
					t.Fatalf("expected app instance proxy to reuse parent template %d, got %+v", c.ID, instSpec)
				}

			case infra.TypeYarnSession:
				caps := infra.CapabilitiesFor(substrate)
				if !caps.IsYarn || caps.IsKubernetes || caps.SupportsCompanionProxy || !caps.IsSession {
					t.Fatalf("unexpected yarn_session capabilities: %+v", caps)
				}
				yarnCluster := &Cluster{Name: "yarn-sess", InfraType: string(substrate)}
				if yarnCluster.K8sCompanionProxyConfig() != nil {
					t.Fatalf("yarn_session must not build K8s companion proxy spec")
				}
			}
		})
	}
}

func TestDualSubstrate_RuntimeStorageProbeDispatch(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()

	for _, substrate := range dualSubstrateMatrix() {
		t.Run(string(substrate), func(t *testing.T) {
			db, cleanup := setupServiceTestDB(t)
			defer cleanup()
			repo := NewRepository(db)

			proxyProbeCalls := 0
			proxyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/v1/storage/checkpoint/probe" {
					proxyProbeCalls++
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"ok":true,"message":"s3 checkpoint probe ok"}`))
					return
				}
				w.WriteHeader(http.StatusNotFound)
			}))
			defer proxyServer.Close()

			seatunnelLocalYAML := "seatunnel:\n  engine:\n    checkpoint:\n      storage:\n        type: hdfs\n        plugin-config:\n          namespace: /tmp/seatunnel/checkpoint\n          storage.type: hdfs\n          fs.defaultFS: file:///tmp/\n"
			seatunnelS3YAML := "seatunnel:\n  engine:\n    checkpoint:\n      storage:\n        type: hdfs\n        plugin-config:\n          namespace: /checkpoints\n          storage.type: s3\n          fs.s3a.endpoint: " + proxyServer.URL + "\n          s3.bucket: s3a://st-ckpt\n          fs.s3a.access.key: ak\n          fs.s3a.secret.key: sk\n"
			hazelcastLocalIMAP := "hazelcast:\n  map:\n    engine*:\n      map-store:\n        enabled: true\n        properties:\n          namespace: /tmp/seatunnel/imap\n          storage.type: hdfs\n          fs.defaultFS: file:///tmp/\n"

			agentSender := &dualSubstrateAgentSender{
				handler: func(_ string, commandType string, params map[string]string) (bool, string, error) {
					switch commandType {
					case "pull_config":
						content := seatunnelLocalYAML
						if strings.Contains(params["config_type"], "hazelcast") {
							content = hazelcastLocalIMAP
						}
						payload, _ := json.Marshal(map[string]any{"success": true, "content": content})
						return true, string(payload), nil
					case "stat_path":
						return true, `{"success":true,"message":"ok","details":{"exists":"true","size_bytes":"2048","path":"/tmp/seatunnel/imap"}}`, nil
					default:
						return true, `{"success":true}`, nil
					}
				},
			}
			hostProv := &dualSubstrateHostProvider{
				hosts: map[uint]*HostInfo{
					1: {
						ID:            1,
						Name:          "bm-node-1",
						IPAddress:     "10.10.0.21",
						AgentID:       "agent-bm-1",
						AgentStatus:   "installed",
						LastHeartbeat: &now,
					},
				},
			}
			client := fake.NewSimpleClientset(
				&corev1.ConfigMap{
					ObjectMeta: metav1.ObjectMeta{Name: "stor-configs", Namespace: "st-dual"},
					Data: map[string]string{
						"seatunnel.yaml":        seatunnelS3YAML,
						"hazelcast-master.yaml": hazelcastLocalIMAP,
					},
				},
			)
			svc := NewService(repo, hostProv, &ServiceConfig{HeartbeatTimeout: 30 * time.Second})
			svc.SetAgentCommandSender(agentSender)
			svc.SetK8sDependencies(newFakeK8sManager(client), func(string) ([]byte, error) { return []byte("jar"), nil }, nil)

			switch substrate {
			case infra.TypeBareMetal:
				c := newDualSubstrateBareMetalCluster(t, repo, "bm-stor", ClusterStatusRunning)
				details, err := svc.GetRuntimeStorageDetails(ctx, c.ID)
				if err != nil {
					t.Fatalf("bare_metal GetRuntimeStorageDetails: %v", err)
				}
				if details.ConfigSource != "live" || details.Checkpoint == nil || details.IMAP == nil {
					t.Fatalf("expected live bare_metal storage details, got %+v", details)
				}
				if !details.IMAP.SizeAvailable || !details.IMAP.CleanupSupported || details.IMAP.TotalSizeBytes != 2048 {
					t.Fatalf("expected bare_metal LOCAL_FILE IMAP sizing & cleanup enabled, got %+v", details.IMAP)
				}
				if len(agentSender.calls) == 0 || proxyProbeCalls != 0 {
					t.Fatalf("bare_metal should dispatch via agent only, agent=%d proxy=%d", len(agentSender.calls), proxyProbeCalls)
				}

			case infra.TypeK8sSession:
				c := newDualSubstrateSessionCluster(t, repo, "stor", "st-dual", k8s.ManagementSourceSTXDeployed, k8s.AccessModeExternal, "", map[string]interface{}{
					"mode":         string(k8s.JavaProxyModeExternal),
					"external_url": proxyServer.URL,
				})
				details, err := svc.GetRuntimeStorageDetails(ctx, c.ID)
				if err != nil {
					t.Fatalf("k8s session GetRuntimeStorageDetails: %v", err)
				}
				if details.IMAP == nil || details.IMAP.SizeAvailable || details.IMAP.CleanupSupported {
					t.Fatalf("k8s session LOCAL_FILE IMAP must disable sizing and cleanup, got %+v", details.IMAP)
				}
				if _, err := svc.CleanupIMAPStorage(ctx, c.ID); err == nil {
					t.Fatalf("k8s session CleanupIMAPStorage must reject LOCAL_FILE cleanup")
				}
				valRes, err := svc.ValidateRuntimeStorage(ctx, c.ID, installerapp.RuntimeStorageValidationCheckpoint)
				if err != nil {
					t.Fatalf("k8s session ValidateRuntimeStorage: %v", err)
				}
				if !valRes.Success || proxyProbeCalls != 1 || len(agentSender.calls) != 0 {
					t.Fatalf("expected k8s S3 probe via companion proxy without agent calls, res=%+v proxyCalls=%d agentCalls=%d",
						valRes, proxyProbeCalls, len(agentSender.calls))
				}

			case infra.TypeK8sAppTemplate:
				c := newDualSubstrateAppTemplateCluster(t, repo, "apptplstor", "st-dual", k8s.ConfigSourceImageDefault, "", map[string]interface{}{
					"mode": string(k8s.JavaProxyModeDisabled),
				})
				details, err := svc.GetRuntimeStorageDetails(ctx, c.ID)
				if err != nil {
					t.Fatalf("k8s app template GetRuntimeStorageDetails: %v", err)
				}
				if details.ConfigSource != K8sConfigSourceImageDefault || details.Checkpoint == nil ||
					details.Checkpoint.SizeAvailable || details.Checkpoint.CleanupSupported {
					t.Fatalf("unexpected app template image_default storage details: %+v checkpoint=%+v", details, details.Checkpoint)
				}
				if _, err := svc.CleanupIMAPStorage(ctx, c.ID); err == nil {
					t.Fatalf("k8s app template CleanupIMAPStorage must reject LOCAL_FILE cleanup")
				}
				valRes, err := svc.ValidateRuntimeStorage(ctx, c.ID, installerapp.RuntimeStorageValidationCheckpoint)
				if err != nil {
					t.Fatalf("k8s app template ValidateRuntimeStorage: %v", err)
				}
				if !valRes.Success || valRes.Warning == "" || len(agentSender.calls) != 0 {
					t.Fatalf("expected structured local_file warning without agent calls, res=%+v agentCalls=%d", valRes, len(agentSender.calls))
				}

			case infra.TypeYarnSession:
				caps := infra.CapabilitiesFor(substrate)
				if !caps.IsYarn || caps.SupportsConfigMapSnapshot || caps.SupportsCompanionProxy || caps.SupportsAgentMonitorConfig {
					t.Fatalf("unexpected yarn_session runtime storage capabilities: %+v", caps)
				}
			}
		})
	}
}

func TestDualSubstrate_ClusterHealthCheck(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()

	for _, substrate := range dualSubstrateMatrix() {
		t.Run(string(substrate), func(t *testing.T) {
			db, cleanup := setupServiceTestDB(t)
			defer cleanup()
			repo := NewRepository(db)

			overviewSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/overview" {
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte(`{"projectVersion":"3.1.0"}`))
					return
				}
				w.WriteHeader(http.StatusNotFound)
			}))
			defer overviewSrv.Close()

			hostProv := &dualSubstrateHostProvider{
				hosts: map[uint]*HostInfo{
					1: {
						ID:            1,
						Name:          "bm-health-1",
						IPAddress:     "10.10.0.21",
						AgentID:       "agent-bm-1",
						AgentStatus:   "installed",
						LastHeartbeat: &now,
					},
				},
			}
			masterReplicas := int32(1)
			workerReplicas := int32(1)
			client := fake.NewSimpleClientset(
				&appsv1.StatefulSet{
					ObjectMeta: metav1.ObjectMeta{Name: "hlth-master", Namespace: "st-dual"},
					Spec:       appsv1.StatefulSetSpec{Replicas: &masterReplicas},
				},
				&appsv1.StatefulSet{
					ObjectMeta: metav1.ObjectMeta{Name: "hlth-worker", Namespace: "st-dual"},
					Spec:       appsv1.StatefulSetSpec{Replicas: &workerReplicas},
				},
				&corev1.Pod{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "hlth-master-0",
						Namespace: "st-dual",
						Labels:    map[string]string{k8s.LabelClusterCodeKey: "hlth", k8s.LabelComponentKey: "master"},
						OwnerReferences: []metav1.OwnerReference{
							{Kind: "StatefulSet", Name: "hlth-master"},
						},
					},
					Status: corev1.PodStatus{
						Phase:      corev1.PodRunning,
						PodIP:      "10.244.0.10",
						Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}},
					},
				},
				&corev1.Pod{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "hlth-worker-0",
						Namespace: "st-dual",
						Labels:    map[string]string{k8s.LabelClusterCodeKey: "hlth", k8s.LabelComponentKey: "worker"},
						OwnerReferences: []metav1.OwnerReference{
							{Kind: "StatefulSet", Name: "hlth-worker"},
						},
					},
					Status: corev1.PodStatus{
						Phase:      corev1.PodRunning,
						PodIP:      "10.244.0.11",
						Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}},
					},
				},
				newDualSubstrateProxyDeployment("st-dual", "tplhlth", 1),
			)
			svc := NewService(repo, hostProv, &ServiceConfig{HeartbeatTimeout: 30 * time.Second})
			svc.SetK8sDependencies(newFakeK8sManager(client), func(string) ([]byte, error) { return []byte("jar"), nil }, nil)

			switch substrate {
			case infra.TypeBareMetal:
				c := newDualSubstrateBareMetalCluster(t, repo, "bm-hlth", ClusterStatusRunning)
				st, err := svc.GetStatus(ctx, c.ID)
				if err != nil {
					t.Fatalf("bare_metal GetStatus: %v", err)
				}
				if st.HealthStatus != HealthStatusHealthy || st.RunningNodes != 1 {
					t.Fatalf("expected healthy bare_metal cluster, got %+v", st)
				}
				stale := now.Add(-10 * time.Minute)
				hostProv.hosts[1].LastHeartbeat = &stale
				stDown, err := svc.GetStatus(ctx, c.ID)
				if err != nil {
					t.Fatalf("bare_metal offline GetStatus: %v", err)
				}
				if stDown.HealthStatus != HealthStatusUnhealthy || len(stDown.HealthReasonDetails) == 0 ||
					stDown.HealthReasonDetails[0].Code != ClusterHealthReasonNodeOffline {
					t.Fatalf("expected node_offline unhealthy bare_metal cluster, got %+v", stDown)
				}

			case infra.TypeK8sSession:
				c := newDualSubstrateSessionCluster(t, repo, "hlth", "st-dual", k8s.ManagementSourceSTXDeployed, k8s.AccessModeExternal, overviewSrv.URL, nil)
				st, err := svc.GetStatus(ctx, c.ID)
				if err != nil {
					t.Fatalf("k8s session GetStatus: %v", err)
				}
				if st.HealthStatus != HealthStatusHealthy || st.RunningNodes != 2 || st.TotalNodes != 2 {
					t.Fatalf("expected healthy k8s session cluster (2/2 pods), got %+v", st)
				}
				if err := client.CoreV1().Pods("st-dual").Delete(ctx, "hlth-worker-0", metav1.DeleteOptions{}); err != nil {
					t.Fatalf("delete worker pod: %v", err)
				}
				stDegraded, err := svc.GetStatus(ctx, c.ID)
				if err != nil {
					t.Fatalf("k8s session degraded GetStatus: %v", err)
				}
				if stDegraded.HealthStatus != HealthStatusUnhealthy || len(stDegraded.HealthReasonDetails) == 0 ||
					stDegraded.HealthReasonDetails[0].Code != ClusterHealthReasonK8sPodsNotReady {
					t.Fatalf("expected k8s_pods_not_ready unhealthy status, got %+v", stDegraded)
				}

			case infra.TypeK8sAppTemplate:
				c := newDualSubstrateAppTemplateCluster(t, repo, "tplhlth", "st-dual", k8s.ConfigSourceImageDefault, "", nil)
				st, err := svc.GetStatus(ctx, c.ID)
				if err != nil {
					t.Fatalf("k8s app template GetStatus: %v", err)
				}
				if st.HealthStatus != HealthStatusHealthy || st.TotalNodes != 0 {
					t.Fatalf("expected healthy k8s app template with 0 persistent nodes, got %+v", st)
				}
				depName, _, _ := k8s.ProxyResourceNames("tplhlth")
				if err := client.AppsV1().Deployments("st-dual").Delete(ctx, depName, metav1.DeleteOptions{}); err != nil {
					t.Fatalf("delete app template proxy deployment: %v", err)
				}
				stBroken, err := svc.GetStatus(ctx, c.ID)
				if err != nil {
					t.Fatalf("k8s app template missing proxy GetStatus: %v", err)
				}
				if stBroken.HealthStatus != HealthStatusUnhealthy || len(stBroken.HealthReasonDetails) == 0 ||
					stBroken.HealthReasonDetails[0].Code != ClusterHealthReasonProxyUnhealthy {
					t.Fatalf("expected proxy_unhealthy on missing app template proxy, got %+v", stBroken)
				}

			case infra.TypeYarnSession:
				caps := infra.CapabilitiesFor(substrate)
				if !caps.IsYarn || !caps.HasPersistentNodes || caps.HasRuntimePods || !caps.CountsAsRuntimeCluster {
					t.Fatalf("unexpected yarn_session health capabilities: %+v", caps)
				}
			}
		})
	}
}

func TestDualSubstrate_DeleteProtectionBoundary(t *testing.T) {
	ctx := context.Background()

	for _, substrate := range dualSubstrateMatrix() {
		t.Run(string(substrate), func(t *testing.T) {
			db, cleanup := setupServiceTestDB(t)
			defer cleanup()
			repo := NewRepository(db)

			adoptedSTS := &appsv1.StatefulSet{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "adopt-master",
					Namespace: "st-dual",
					Labels:    map[string]string{"app": "external-seatunnel"},
				},
			}
			managedSTS := &appsv1.StatefulSet{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "managed-master",
					Namespace: "st-dual",
					Labels: map[string]string{
						k8s.LabelManagedByKey:   k8s.LabelManagedByValue,
						k8s.LabelClusterCodeKey: "managed",
					},
				},
			}
			appManagedCM := &corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Name:      k8s.ManagedAppConfigMapName("tpldel"),
					Namespace: "st-dual",
					Labels: map[string]string{
						k8s.LabelManagedByKey:   k8s.LabelManagedByValue,
						k8s.LabelClusterCodeKey: "tpldel",
					},
				},
				Data: map[string]string{"seatunnel.yaml": "seatunnel: {}"},
			}
			client := fake.NewSimpleClientset(
				adoptedSTS,
				newDualSubstrateProxyDeployment("st-dual", "adopt", 1),
				managedSTS,
				newDualSubstrateProxyDeployment("st-dual", "managed", 1),
				appManagedCM,
				newDualSubstrateProxyDeployment("st-dual", "tpldel", 1),
			)
			svc := NewService(repo, nil, &ServiceConfig{HeartbeatTimeout: 30 * time.Second})
			svc.SetK8sDependencies(newFakeK8sManager(client), func(string) ([]byte, error) { return []byte("jar"), nil }, nil)

			switch substrate {
			case infra.TypeBareMetal:
				cUnbind := newDualSubstrateBareMetalCluster(t, repo, "bm-running-unbind", ClusterStatusRunning)
				if err := svc.Delete(ctx, cUnbind.ID, false); err != nil {
					t.Fatalf("running bare_metal cluster unbind (force=false) must succeed, got %v", err)
				}
				cForce := newDualSubstrateBareMetalCluster(t, repo, "bm-running-force", ClusterStatusRunning)
				if err := svc.Delete(ctx, cForce.ID, true); err != nil {
					t.Fatalf("running bare_metal cluster force Delete (force=true) must stop and remove, got %v", err)
				}

			case infra.TypeK8sSession:
				adopted := newDualSubstrateSessionCluster(t, repo, "adopt", "st-dual", k8s.ManagementSourceAdopted, k8s.AccessModeInCluster, "", nil)
				if err := svc.Delete(ctx, adopted.ID, false); err != nil {
					t.Fatalf("unbind adopted k8s session failed: %v", err)
				}
				if _, err := client.AppsV1().StatefulSets("st-dual").Get(ctx, "adopt-master", metav1.GetOptions{}); err != nil {
					t.Fatalf("adopted StatefulSet must remain untouched after unbind, got %v", err)
				}
				adoptProxyDep, _, _ := k8s.ProxyResourceNames("adopt")
				if _, err := client.AppsV1().Deployments("st-dual").Get(ctx, adoptProxyDep, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
					t.Fatalf("companion proxy Deployment must be deleted on adopted unbind, got %v", err)
				}

				managed := newDualSubstrateSessionCluster(t, repo, "managed", "st-dual", k8s.ManagementSourceSTXDeployed, k8s.AccessModeInCluster, "", nil)
				if err := svc.Delete(ctx, managed.ID, true); err != nil {
					t.Fatalf("uninstall stx_deployed k8s session failed: %v", err)
				}
				if _, err := client.AppsV1().StatefulSets("st-dual").Get(ctx, "managed-master", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
					t.Fatalf("stx_deployed StatefulSet must be deleted when forceRemoveInstallDir=true, got %v", err)
				}

			case infra.TypeK8sAppTemplate:
				tpl := newDualSubstrateAppTemplateCluster(t, repo, "tpldel", "st-dual", k8s.ConfigSourceSTXManaged, k8s.ManagedAppConfigMapName("tpldel"), nil)
				if err := svc.Delete(ctx, tpl.ID, false); err != nil {
					t.Fatalf("delete running k8s app template failed: %v", err)
				}
				tplProxyDep, _, _ := k8s.ProxyResourceNames("tpldel")
				if _, err := client.AppsV1().Deployments("st-dual").Get(ctx, tplProxyDep, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
					t.Fatalf("app template proxy Deployment must be deleted, got %v", err)
				}
				if _, err := client.CoreV1().ConfigMaps("st-dual").Get(ctx, k8s.ManagedAppConfigMapName("tpldel"), metav1.GetOptions{}); !apierrors.IsNotFound(err) {
					t.Fatalf("app template managed ConfigMap must be deleted, got %v", err)
				}

			case infra.TypeYarnSession:
				caps := infra.CapabilitiesFor(substrate)
				if !caps.IsYarn || !caps.IsSession || caps.IsKubernetes || caps.IsApplication {
					t.Fatalf("unexpected yarn_session capabilities: %+v", caps)
				}
				yarnRunning := &Cluster{
					Name:           "yarn-running",
					DeploymentMode: DeploymentModeSeparated,
					Version:        "3.1.0",
					Status:         ClusterStatusRunning,
					InfraType:      string(substrate),
				}
				if err := repo.Create(ctx, yarnRunning); err != nil {
					t.Fatalf("create yarn cluster: %v", err)
				}
				if err := svc.Delete(ctx, yarnRunning.ID, false); err != nil {
					t.Fatalf("running non-K8s yarn_session unbind (force=false) must succeed, got %v", err)
				}
			}
		})
	}
}
