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
	"fmt"
	"strings"
	"time"

	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/LeonYoah/stx/internal/seatunnel"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func (s *Service) executeK8sSTXJavaProxyCommand(ctx context.Context, clusterInfo *Cluster, commandType string) (*STXJavaProxyStatus, error) {
	spec := clusterInfo.K8sCompanionProxyConfig()
	if spec == nil {
		return nil, fmt.Errorf("cluster: k8s companion proxy config missing")
	}
	mode := spec.JavaProxy.Mode
	if mode == "" {
		mode = k8s.JavaProxyModeManaged
	}
	code := clusterInfo.EffectiveClusterCode()
	proxyMgr := k8s.NewJavaProxyManager(s.k8sManager, s.k8sJarLoader)

	switch commandType {
	case "status":
		return s.k8sSTXJavaProxyStatus(ctx, clusterInfo), nil
	case "start":
		if mode == k8s.JavaProxyModeDisabled {
			return nil, fmt.Errorf("cluster: java proxy is disabled for this cluster")
		}
		ensure := s.EnsureK8sJavaProxy(ctx, clusterInfo)
		status := s.k8sSTXJavaProxyStatus(ctx, clusterInfo)
		if !ensure.Healthy && mode == k8s.JavaProxyModeManaged {
			status.Message = strings.TrimSpace(ensure.Message + " " + strings.Join(ensure.PodEvents, " · "))
			return status, fmt.Errorf("%s", firstNonEmpty(ensure.Message, "k8s java proxy failed to become healthy"))
		}
		return status, nil
	case "stop":
		if mode != k8s.JavaProxyModeManaged {
			return nil, fmt.Errorf("cluster: stop is only supported for managed java proxy mode")
		}
		if err := proxyMgr.StopProxyWithSpec(ctx, spec, code); err != nil {
			return s.k8sSTXJavaProxyStatus(ctx, clusterInfo), err
		}
		return s.k8sSTXJavaProxyStatus(ctx, clusterInfo), nil
	case "restart":
		if mode == k8s.JavaProxyModeManaged {
			restartSpec := spec.Clone()
			s.enrichStandaloneProxyPullSecrets(ctx, restartSpec)
			epoch := seatunnel.ProxyEpochForVersion(clusterInfo.Version)
			if err := proxyMgr.RestartProxyWithSpec(ctx, restartSpec, code, clusterInfo.ID, epoch); err != nil {
				return s.k8sSTXJavaProxyStatus(ctx, clusterInfo), err
			}
			return s.k8sSTXJavaProxyStatus(ctx, clusterInfo), nil
		}
		if mode == k8s.JavaProxyModeDisabled {
			return nil, fmt.Errorf("cluster: java proxy is disabled for this cluster")
		}
		return s.k8sSTXJavaProxyStatus(ctx, clusterInfo), nil
	}
	return nil, fmt.Errorf("cluster: unsupported stx java proxy command %q", commandType)
}

func (s *Service) k8sSTXJavaProxyStatus(ctx context.Context, clusterInfo *Cluster) *STXJavaProxyStatus {
	spec := clusterInfo.K8sCompanionProxyConfig()
	status := &STXJavaProxyStatus{
		ClusterID:   clusterInfo.ID,
		ClusterName: clusterInfo.Name,
		Version:     clusterInfo.Version,
		Service:     "stx_java_proxy",
		Role:        "",
	}
	if spec == nil {
		status.Message = "k8s companion proxy config missing"
		return status
	}
	mode := spec.JavaProxy.Mode
	if mode == "" {
		mode = k8s.JavaProxyModeManaged
	}
	port := spec.JavaProxy.Port
	if port <= 0 {
		port = 18080
	}
	status.Port = port
	status.JvmOpts = spec.JavaProxy.JVMOpts
	status.Managed = mode == k8s.JavaProxyModeManaged
	if xmxMi := k8s.JVMHeapMaxMi(status.JvmOpts); xmxMi > 0 {
		status.JvmMemory = map[string]interface{}{"maxMemoryMb": xmxMi}
	}

	code := clusterInfo.EffectiveClusterCode()
	deploymentName, serviceName, _ := k8s.ProxyResourceNames(code)
	if spec.JavaProxy.DeploymentName != "" {
		deploymentName = spec.JavaProxy.DeploymentName
	}
	if spec.JavaProxy.ServiceName != "" {
		serviceName = spec.JavaProxy.ServiceName
	}

	switch mode {
	case k8s.JavaProxyModeDisabled:
		status.Message = "java proxy disabled"
		return status
	case k8s.JavaProxyModeExternal:
		status.HostName = "external"
		status.Endpoint = strings.TrimRight(spec.JavaProxy.ExternalURL, "/")
		if status.Endpoint != "" && probeK8sProxyHealthzDirect(status.Endpoint) {
			status.Running = true
			status.Healthy = true
		} else {
			status.Message = "external java proxy health probe failed"
		}
		return status
	}

	targetNs := spec.Namespace
	targetService := serviceName
	if mode == k8s.JavaProxyModeReuseCluster && spec.JavaProxy.ReuseClusterID > 0 {
		if targetSpec, targetCode, targetErr := s.ResolveK8sCompanionProxyTarget(ctx, clusterInfo); targetErr == nil && targetSpec != nil {
			targetNs = targetSpec.Namespace
			_, reuseSvc, _ := k8s.ProxyResourceNames(targetCode)
			if targetSpec.JavaProxy.ServiceName != "" {
				reuseSvc = targetSpec.JavaProxy.ServiceName
			}
			targetService = reuseSvc
			if targetSpec.JavaProxy.Port > 0 {
				port = targetSpec.JavaProxy.Port
				status.Port = port
			}
			if targetSpec.JavaProxy.JVMOpts != "" {
				status.JvmOpts = targetSpec.JavaProxy.JVMOpts
				if xmxMi := k8s.JVMHeapMaxMi(status.JvmOpts); xmxMi > 0 {
					status.JvmMemory = map[string]interface{}{"maxMemoryMb": xmxMi}
				}
			}
		}
		status.HostName = fmt.Sprintf("%s/%s", targetNs, targetService)
	} else {
		status.HostName = fmt.Sprintf("%s/%s", spec.Namespace, deploymentName)
	}
	status.Endpoint = fmt.Sprintf("http://%s.%s.svc:%d", targetService, targetNs, port)

	if mode == k8s.JavaProxyModeManaged && s.k8sManager != nil {
		proxyMgr := k8s.NewJavaProxyManager(s.k8sManager, s.k8sJarLoader)
		if ps, err := proxyMgr.GetProxyStatusWithSpec(ctx, spec, code); err == nil && ps != nil {
			desired := int32(1)
			if clientset, cerr := s.k8sManager.Clientset(ctx, spec.HostID); cerr == nil {
				if dep, derr := clientset.AppsV1().Deployments(spec.Namespace).Get(ctx, deploymentName, metav1.GetOptions{}); derr == nil && dep.Spec.Replicas != nil {
					desired = *dep.Spec.Replicas
				}
			}
			status.Running = ps.Exists && desired > 0
			if ps.Exists {
				status.LogPath = firstActiveProxyPodName(ctx, s, spec, code)
			}
			if !status.Running {
				if len(ps.PodEvents) > 0 {
					status.Message = strings.Join(ps.PodEvents, " · ")
				}
				return status
			}
		}
	}

	if (status.Running || mode == k8s.JavaProxyModeReuseCluster) && s.k8sManager != nil {
		if targetSpec, targetCode, err := s.ResolveK8sCompanionProxyTarget(ctx, clusterInfo); err == nil {
			if targetSpec.JavaProxy.Mode == k8s.JavaProxyModeDisabled {
				status.Running = false
				status.Healthy = false
				status.Message = "java proxy disabled"
				return status
			}
			if base, err := k8s.ResolveCompanionProxyBaseURL(ctx, s.k8sManager, targetSpec, targetCode); err == nil {
				status.Endpoint = base
				transport := k8s.NewTransport(s.k8sManager, targetSpec.HostID, targetSpec.Namespace, targetSpec.AccessMode, targetSpec.ExternalBaseURL)
				if client, err := transport.HTTPClient(ctx, 6*time.Second); err == nil {
					if resp, err := client.Get(strings.TrimRight(base, "/") + "/healthz"); err == nil {
						resp.Body.Close()
						status.Healthy = resp.StatusCode >= 200 && resp.StatusCode < 300
						status.Running = true
					}
				}
			}
		}
		if !status.Healthy && status.Message == "" {
			status.Message = "java proxy health probe failed"
		}
	}
	return status
}

func probeK8sProxyHealthzDirect(baseURL string) bool {
	probe := &K8sProxyStatus{PodEvents: []string{}}
	probeExternalProxy(probe, baseURL)
	return probe.Healthy
}

func firstActiveProxyPodName(ctx context.Context, s *Service, spec *k8s.CompanionProxySpec, code string) string {
	proxyMgr := k8s.NewJavaProxyManager(s.k8sManager, s.k8sJarLoader)
	podName, _, err := proxyMgr.GetProxyLogsWithSpec(ctx, spec, code, 1)
	if err != nil {
		return ""
	}
	return podName
}
