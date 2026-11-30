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
	"os"
	"strings"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

type LocalRuntime struct {
	InPod            bool
	Namespace        string
	ServiceAccount   string
	HelmRelease      string
	GRPCServiceName  string
	APIURL           string
	TargetNamespaces []string
	AutoRegister     bool
}

type LocalGRPCServiceStatus struct {
	ServiceName         string
	Namespace           string
	ServiceType         string
	Exposed             bool
	Port                int32
	NodePort            int32
	LoadBalancerAddress string
	Error               string
}

const serviceAccountNamespacePath = "/var/run/secrets/kubernetes.io/serviceaccount/namespace"

var (
	inClusterConfigFn       = rest.InClusterConfig
	probeLocalGRPCServiceFn = defaultProbeLocalGRPCService
)

func DetectLocalRuntime() LocalRuntime {
	runtime := LocalRuntime{
		Namespace:       strings.TrimSpace(os.Getenv("STX_POD_NAMESPACE")),
		ServiceAccount:  strings.TrimSpace(os.Getenv("STX_SERVICE_ACCOUNT")),
		HelmRelease:     strings.TrimSpace(os.Getenv("STX_HELM_RELEASE")),
		GRPCServiceName: strings.TrimSpace(os.Getenv("STX_GRPC_SERVICE_NAME")),
	}
	if os.Getenv("KUBERNETES_SERVICE_HOST") != "" {
		if cfg, err := inClusterConfigFn(); err == nil && cfg != nil {
			runtime.InPod = true
			runtime.APIURL = strings.TrimRight(strings.TrimSpace(cfg.Host), "/")
		}
	}
	if runtime.Namespace == "" {
		if data, err := os.ReadFile(serviceAccountNamespacePath); err == nil {
			runtime.Namespace = strings.TrimSpace(string(data))
		}
	}
	runtime.TargetNamespaces = parseTargetNamespaces(os.Getenv("STX_K8S_TARGET_NAMESPACES"), runtime.Namespace)
	switch strings.ToLower(strings.TrimSpace(os.Getenv("STX_K8S_LOCAL_AUTO_REGISTER"))) {
	case "true", "1":
		runtime.AutoRegister = true
	}
	return runtime
}

func ProbeLocalGRPCService(ctx context.Context, runtime LocalRuntime) LocalGRPCServiceStatus {
	return probeLocalGRPCServiceFn(ctx, runtime)
}

func defaultProbeLocalGRPCService(ctx context.Context, runtime LocalRuntime) LocalGRPCServiceStatus {
	status := LocalGRPCServiceStatus{
		ServiceName: runtime.GRPCServiceName,
		Namespace:   runtime.Namespace,
	}
	if !runtime.InPod || runtime.Namespace == "" {
		return status
	}
	cfg, err := inClusterConfigFn()
	if err != nil || cfg == nil {
		if err != nil {
			status.Error = err.Error()
		}
		return status
	}
	client, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		status.Error = err.Error()
		return status
	}
	candidates := candidateGRPCServiceNames(runtime)
	if len(candidates) == 0 {
		return status
	}
	var lastErr error
	for _, name := range candidates {
		svc, getErr := client.CoreV1().Services(runtime.Namespace).Get(ctx, name, metav1.GetOptions{})
		if getErr != nil {
			lastErr = getErr
			continue
		}
		return extractLocalGRPCServiceStatus(svc)
	}
	if lastErr != nil {
		status.Error = lastErr.Error()
	}
	return status
}

func candidateGRPCServiceNames(runtime LocalRuntime) []string {
	seen := map[string]struct{}{}
	out := make([]string, 0, 4)
	add := func(name string) {
		trimmed := strings.TrimSpace(name)
		if trimmed == "" {
			return
		}
		if _, ok := seen[trimmed]; ok {
			return
		}
		seen[trimmed] = struct{}{}
		out = append(out, trimmed)
	}
	add(runtime.GRPCServiceName)
	if release := strings.TrimSpace(runtime.HelmRelease); release != "" {
		fullname := release
		if !strings.Contains(release, "stx") {
			fullname = release + "-stx"
		}
		add(fullname + "-grpc")
		add(fullname + "-backend")
		add(fullname)
	}
	return out
}

func extractLocalGRPCServiceStatus(svc *corev1.Service) LocalGRPCServiceStatus {
	if svc == nil {
		return LocalGRPCServiceStatus{}
	}
	status := LocalGRPCServiceStatus{
		ServiceName: svc.Name,
		Namespace:   svc.Namespace,
		ServiceType: string(svc.Spec.Type),
	}
	for _, port := range svc.Spec.Ports {
		if port.Name == "grpc" || port.Port == 17890 || port.TargetPort.IntVal == 17890 {
			status.Port = port.Port
			status.NodePort = port.NodePort
			break
		}
	}
	for _, ing := range svc.Status.LoadBalancer.Ingress {
		if ip := strings.TrimSpace(ing.IP); ip != "" {
			status.LoadBalancerAddress = ip
			break
		}
		if host := strings.TrimSpace(ing.Hostname); host != "" {
			status.LoadBalancerAddress = host
			break
		}
	}
	switch svc.Spec.Type {
	case corev1.ServiceTypeNodePort:
		status.Exposed = status.NodePort > 0
	case corev1.ServiceTypeLoadBalancer:
		status.Exposed = true
	default:
		status.Exposed = false
	}
	return status
}

func parseTargetNamespaces(raw string, fallback string) []string {
	seen := map[string]struct{}{}
	namespaces := make([]string, 0)
	for _, part := range strings.Split(raw, ",") {
		ns := strings.TrimSpace(part)
		if ns == "" {
			continue
		}
		if _, ok := seen[ns]; ok {
			continue
		}
		seen[ns] = struct{}{}
		namespaces = append(namespaces, ns)
	}
	if len(namespaces) == 0 && fallback != "" {
		namespaces = append(namespaces, fallback)
	}
	return namespaces
}
