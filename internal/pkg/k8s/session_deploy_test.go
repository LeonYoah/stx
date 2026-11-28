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
		metricsPort     int
		wantWorkerPort  int32
		wantMasterExtra bool
	}{
		{
			name:           "default metrics port 8080",
			metricsPort:    0,
			wantWorkerPort: 8080,
		},
		{
			name:            "custom metrics port",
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
			if !hasContainerPort(masterPorts, "http", 8080) {
				t.Fatalf("master missing http port: %+v", masterPorts)
			}
			gotMasterMetrics := hasContainerPort(masterPorts, "metrics", tc.wantWorkerPort)
			if gotMasterMetrics != tc.wantMasterExtra {
				t.Fatalf("master extra metrics port = %v, want %v (ports=%+v)", gotMasterMetrics, tc.wantMasterExtra, masterPorts)
			}
		})
	}
}
