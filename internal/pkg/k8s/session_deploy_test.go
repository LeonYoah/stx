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
