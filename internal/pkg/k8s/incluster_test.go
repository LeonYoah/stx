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
	"errors"
	"reflect"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/rest"
)

func TestDetectLocalRuntime(t *testing.T) {
	original := inClusterConfigFn
	defer func() { inClusterConfigFn = original }()

	t.Run("outside pod without service host", func(t *testing.T) {
		inClusterConfigFn = func() (*rest.Config, error) { return &rest.Config{Host: "https://kubernetes.default.svc"}, nil }
		t.Setenv("KUBERNETES_SERVICE_HOST", "")
		runtime := DetectLocalRuntime()
		if runtime.InPod {
			t.Fatalf("must not detect in-pod without KUBERNETES_SERVICE_HOST")
		}
	})

	t.Run("outside pod when in-cluster config fails", func(t *testing.T) {
		inClusterConfigFn = func() (*rest.Config, error) { return nil, errors.New("not in cluster") }
		t.Setenv("KUBERNETES_SERVICE_HOST", "10.96.0.1")
		runtime := DetectLocalRuntime()
		if runtime.InPod {
			t.Fatalf("must not detect in-pod when InClusterConfig fails")
		}
	})

	t.Run("inside pod reads injected env", func(t *testing.T) {
		inClusterConfigFn = func() (*rest.Config, error) { return &rest.Config{Host: "https://kubernetes.default.svc"}, nil }
		t.Setenv("KUBERNETES_SERVICE_HOST", "10.96.0.1")
		t.Setenv("STX_POD_NAMESPACE", "stx-system")
		t.Setenv("STX_SERVICE_ACCOUNT", "stx")
		t.Setenv("STX_HELM_RELEASE", "my-stx")
		t.Setenv("STX_GRPC_SERVICE_NAME", "my-stx-grpc")
		t.Setenv("STX_K8S_TARGET_NAMESPACES", " seatunnel , logs,,seatunnel, ,")
		t.Setenv("STX_K8S_LOCAL_AUTO_REGISTER", "true")
		runtime := DetectLocalRuntime()
		if !runtime.InPod || runtime.APIURL != "https://kubernetes.default.svc" {
			t.Fatalf("unexpected runtime: %+v", runtime)
		}
		if runtime.Namespace != "stx-system" || runtime.ServiceAccount != "stx" || runtime.HelmRelease != "my-stx" || runtime.GRPCServiceName != "my-stx-grpc" {
			t.Fatalf("unexpected identity: %+v", runtime)
		}
		if !reflect.DeepEqual(runtime.TargetNamespaces, []string{"seatunnel", "logs"}) {
			t.Fatalf("target namespaces must drop empties and dedup: %v", runtime.TargetNamespaces)
		}
		if !runtime.AutoRegister {
			t.Fatalf("auto register must be enabled by 'true'")
		}
	})

	t.Run("target namespaces fall back to pod namespace", func(t *testing.T) {
		inClusterConfigFn = func() (*rest.Config, error) { return &rest.Config{Host: "https://kubernetes.default.svc"}, nil }
		t.Setenv("KUBERNETES_SERVICE_HOST", "10.96.0.1")
		t.Setenv("STX_POD_NAMESPACE", "stx-system")
		t.Setenv("STX_K8S_TARGET_NAMESPACES", " , ,")
		t.Setenv("STX_K8S_LOCAL_AUTO_REGISTER", "0")
		runtime := DetectLocalRuntime()
		if !reflect.DeepEqual(runtime.TargetNamespaces, []string{"stx-system"}) {
			t.Fatalf("target namespaces must fall back to pod namespace: %v", runtime.TargetNamespaces)
		}
		if runtime.AutoRegister {
			t.Fatalf("auto register must stay disabled")
		}
	})
}

func TestExtractLocalGRPCServiceStatus(t *testing.T) {
	clusterIP := extractLocalGRPCServiceStatus(&corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "stx-backend", Namespace: "stx"},
		Spec: corev1.ServiceSpec{
			Type:  corev1.ServiceTypeClusterIP,
			Ports: []corev1.ServicePort{{Name: "grpc", Port: 17890}},
		},
	})
	if clusterIP.Exposed || clusterIP.ServiceType != "ClusterIP" || clusterIP.Port != 17890 {
		t.Fatalf("unexpected ClusterIP status: %+v", clusterIP)
	}

	nodePort := extractLocalGRPCServiceStatus(&corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "stx-grpc", Namespace: "stx"},
		Spec: corev1.ServiceSpec{
			Type:  corev1.ServiceTypeNodePort,
			Ports: []corev1.ServicePort{{Name: "grpc", Port: 17890, NodePort: 30890}},
		},
	})
	if !nodePort.Exposed || nodePort.NodePort != 30890 {
		t.Fatalf("unexpected NodePort status: %+v", nodePort)
	}

	lb := extractLocalGRPCServiceStatus(&corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "stx-grpc", Namespace: "stx"},
		Spec: corev1.ServiceSpec{
			Type:  corev1.ServiceTypeLoadBalancer,
			Ports: []corev1.ServicePort{{Name: "grpc", Port: 17890}},
		},
		Status: corev1.ServiceStatus{
			LoadBalancer: corev1.LoadBalancerStatus{
				Ingress: []corev1.LoadBalancerIngress{{IP: "10.0.1.99"}},
			},
		},
	})
	if !lb.Exposed || lb.LoadBalancerAddress != "10.0.1.99" {
		t.Fatalf("unexpected LoadBalancer status: %+v", lb)
	}
}
