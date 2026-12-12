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

package diagnostics

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/remotecommand"

	"github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/pkg/infra"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
)

type k8sManagerRuntimeAccessor struct {
	manager  *k8s.ClientManager
	clusters clusterReader
}

var _ cluster.K8sRuntimeAccessor = (*k8sManagerRuntimeAccessor)(nil)

func newK8sManagerRuntimeAccessor(manager *k8s.ClientManager, clusters clusterReader) cluster.K8sRuntimeAccessor {
	if manager == nil {
		return nil
	}
	return &k8sManagerRuntimeAccessor{
		manager:  manager,
		clusters: clusters,
	}
}

func (a *k8sManagerRuntimeAccessor) ResolveK8sHostAndNamespace(c *cluster.Cluster) (uint, string, bool) {
	return cluster.ResolveK8sHostAndNamespace(c)
}

func (a *k8sManagerRuntimeAccessor) ListK8sRuntimePods(ctx context.Context, c *cluster.Cluster) ([]*k8s.PodInfo, error) {
	if c == nil || !c.IsKubernetes() || !c.Capabilities().HasRuntimePods {
		return []*k8s.PodInfo{}, nil
	}
	if a == nil || a.manager == nil {
		return nil, fmt.Errorf("k8s: client manager is unavailable")
	}
	if c.IsK8sAppInstance() {
		meta := c.K8sApplicationInstanceInfo()
		if meta == nil || strings.TrimSpace(meta.ApplicationID) == "" {
			return []*k8s.PodInfo{}, nil
		}
		return k8s.NewApplicationManager(a.manager).GetApplicationPods(ctx, meta.HostID, meta.Namespace, meta.ApplicationID)
	}
	cfg := c.K8sSessionConfig()
	if cfg == nil {
		return nil, fmt.Errorf("k8s: session config is unavailable")
	}
	return k8s.NewSessionManager(a.manager).SessionPods(ctx, cfg, c.EffectiveClusterCode())
}

func (a *k8sManagerRuntimeAccessor) ReadK8sPodLogs(ctx context.Context, c *cluster.Cluster, podName string, tailLines int64, since *time.Time) (string, error) {
	if c == nil || !c.IsKubernetes() {
		return "", errors.New("k8s: not a kubernetes cluster")
	}
	if !c.Capabilities().HasRuntimePods {
		return "", errors.New("k8s: kubernetes application template has no runtime pods")
	}
	if a == nil || a.manager == nil {
		return "", fmt.Errorf("k8s: client manager is unavailable")
	}
	if c.IsK8sAppInstance() {
		meta := c.K8sApplicationInstanceInfo()
		if meta == nil || strings.TrimSpace(meta.ApplicationID) == "" {
			return "", errors.New("k8s: invalid kubernetes application instance metadata")
		}
		return k8s.NewApplicationManager(a.manager).GetApplicationPodLogs(ctx, meta.HostID, meta.Namespace, meta.ApplicationID, podName, tailLines, since)
	}
	cfg := c.K8sSessionConfig()
	if cfg == nil {
		return "", fmt.Errorf("k8s: session config is unavailable")
	}
	return k8s.NewSessionManager(a.manager).PodLogs(ctx, cfg, podName, tailLines, since)
}

const maxK8sExecOutputBytes = 4 << 20

type limitedK8sExecBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (b *limitedK8sExecBuffer) Write(p []byte) (int, error) {
	if b.limit <= 0 {
		return len(p), nil
	}
	remaining := b.limit - b.buf.Len()
	if remaining <= 0 {
		b.truncated = true
		return len(p), nil
	}
	if len(p) > remaining {
		b.buf.Write(p[:remaining])
		b.truncated = true
		return len(p), nil
	}
	b.buf.Write(p)
	return len(p), nil
}

func (b *limitedK8sExecBuffer) String() string {
	if !b.truncated {
		return b.buf.String()
	}
	return b.buf.String() + "\n[output truncated at 4MiB]"
}

func (a *k8sManagerRuntimeAccessor) ExecuteK8sPodCommand(ctx context.Context, c *cluster.Cluster, namespace, podName string, command []string) (string, string, error) {
	if c == nil || !c.IsKubernetes() {
		return "", "", errors.New("k8s: not a kubernetes cluster")
	}
	if !c.Capabilities().HasRuntimePods {
		return "", "", errors.New("k8s: kubernetes cluster has no runtime pods")
	}
	if a == nil || a.manager == nil {
		return "", "", fmt.Errorf("k8s: client manager is unavailable")
	}
	hostID, resolvedNamespace, ok := a.ResolveK8sHostAndNamespace(c)
	if !ok {
		return "", "", fmt.Errorf("k8s: kubernetes runtime configuration is unavailable")
	}
	if strings.TrimSpace(namespace) == "" {
		namespace = resolvedNamespace
	}
	trimmedPodName := strings.TrimSpace(podName)
	if trimmedPodName == "" {
		return "", "", errors.New("k8s: pod name is required")
	}
	if len(command) == 0 {
		return "", "", errors.New("k8s: command is required")
	}
	pods, err := a.ListK8sRuntimePods(ctx, c)
	if err != nil {
		return "", "", err
	}
	var matchedPod *k8s.PodInfo
	for _, pod := range pods {
		if pod != nil && strings.TrimSpace(pod.Name) == trimmedPodName {
			matchedPod = pod
			break
		}
	}
	if matchedPod == nil {
		return "", "", fmt.Errorf("k8s: pod %q is not a managed runtime pod for cluster %d", trimmedPodName, c.ID)
	}
	targetContainer := strings.TrimSpace(matchedPod.MainContainerName)
	if targetContainer == "" && len(matchedPod.Containers) > 0 {
		targetContainer = strings.TrimSpace(matchedPod.Containers[0].Name)
	}
	clientset, err := a.manager.Clientset(ctx, hostID)
	if err != nil {
		return "", "", err
	}
	restConfig, err := a.manager.RESTConfig(ctx, hostID)
	if err != nil {
		return "", "", err
	}
	execConfig := *restConfig
	execConfig.Timeout = 0
	request := clientset.CoreV1().RESTClient().Post().
		Resource("pods").
		Name(trimmedPodName).
		Namespace(strings.TrimSpace(namespace)).
		SubResource("exec")
	request.VersionedParams(&corev1.PodExecOptions{
		Container: targetContainer,
		Command:   command,
		Stdout:    true,
		Stderr:    true,
	}, scheme.ParameterCodec)
	executor, err := remotecommand.NewSPDYExecutor(&execConfig, "POST", request.URL())
	if err != nil {
		return "", "", err
	}
	stdout := &limitedK8sExecBuffer{limit: maxK8sExecOutputBytes}
	stderr := &limitedK8sExecBuffer{limit: maxK8sExecOutputBytes}
	streamErr := executor.StreamWithContext(ctx, remotecommand.StreamOptions{
		Stdout: stdout,
		Stderr: stderr,
	})
	return stdout.String(), stderr.String(), streamErr
}

func (a *k8sManagerRuntimeAccessor) ReadK8sPodLogsWithOptions(ctx context.Context, c *cluster.Cluster, podName string, tailLines int64, since *time.Time, options k8s.PodLogOptions) (string, error) {
	if c == nil || c.IsK8sAppInstance() {
		return a.ReadK8sPodLogs(ctx, c, podName, tailLines, since)
	}
	if !c.IsKubernetes() {
		return "", errors.New("k8s: not a kubernetes cluster")
	}
	if !c.Capabilities().HasRuntimePods {
		return "", errors.New("k8s: kubernetes application template has no runtime pods")
	}
	if a == nil || a.manager == nil {
		return "", fmt.Errorf("k8s: client manager is unavailable")
	}
	cfg := c.K8sSessionConfig()
	if cfg == nil {
		return "", fmt.Errorf("k8s: session config is unavailable")
	}
	return k8s.NewSessionManager(a.manager).PodLogs(ctx, cfg, podName, tailLines, since, options)
}

func (a *k8sManagerRuntimeAccessor) ReadK8sEffectiveConfigFiles(ctx context.Context, c *cluster.Cluster) (string, map[string]string, error) {
	if c == nil || !c.IsKubernetes() {
		return "", nil, errors.New("k8s: not a kubernetes cluster")
	}
	if a == nil || a.manager == nil {
		return "", nil, fmt.Errorf("k8s: client manager is unavailable")
	}
	switch {
	case infra.IsK8sSession(c.InfraType):
		cfg := c.K8sSessionConfig()
		if cfg == nil {
			return "", nil, fmt.Errorf("k8s: session config is unavailable")
		}
		files, err := k8s.NewSessionManager(a.manager).ReadConfigMap(ctx, cfg)
		if err != nil {
			return cluster.K8sConfigSourceConfigMap, nil, err
		}
		return cluster.K8sConfigSourceConfigMap, files, nil
	case c.IsK8sAppTemplate():
		cfg := c.K8sApplicationConfig()
		if cfg == nil {
			return "", nil, errors.New("k8s: invalid kubernetes application template config")
		}
		switch cfg.ConfigSource.Mode {
		case "", k8s.ConfigSourceImageDefault:
			return cluster.K8sConfigSourceImageDefault, map[string]string{}, nil
		case k8s.ConfigSourceSTXManaged:
			cmName := strings.TrimSpace(cfg.ConfigSource.ConfigMapName)
			if cmName == "" {
				return cluster.K8sConfigSourceSTXManaged, map[string]string{}, nil
			}
			files, err := k8s.NewApplicationManager(a.manager).ReadConfigMapByName(ctx, cfg.HostID, cfg.Namespace, cmName)
			if err != nil {
				if apierrors.IsNotFound(err) {
					return cluster.K8sConfigSourceSTXManaged, map[string]string{}, nil
				}
				return cluster.K8sConfigSourceSTXManaged, nil, err
			}
			return cluster.K8sConfigSourceSTXManaged, files, nil
		case k8s.ConfigSourceExternalRef:
			cmName := strings.TrimSpace(cfg.ConfigSource.ConfigMapName)
			if cmName == "" {
				return cluster.K8sConfigSourceExternalRef, map[string]string{}, nil
			}
			files, err := k8s.NewApplicationManager(a.manager).ReadConfigMapByName(ctx, cfg.HostID, cfg.Namespace, cmName)
			if err != nil {
				return cluster.K8sConfigSourceExternalRef, nil, err
			}
			return cluster.K8sConfigSourceExternalRef, files, nil
		default:
			return cluster.K8sConfigSourceImageDefault, map[string]string{}, nil
		}
	case c.IsK8sAppInstance():
		parentID := resolveK8sAppParentClusterID(c)
		if parentID > 0 && a.clusters != nil {
			if parent, err := a.clusters.Get(ctx, parentID); err == nil && parent != nil && parent.IsK8sAppTemplate() {
				return a.ReadK8sEffectiveConfigFiles(ctx, parent)
			}
		}
		return cluster.K8sConfigSourceImageDefault, map[string]string{}, nil
	default:
		return "", map[string]string{}, nil
	}
}

func hybridWorkloadKindForDiagnostics(cfg *k8s.SessionConfig) string {
	if cfg != nil && strings.EqualFold(strings.TrimSpace(cfg.MasterWorkloadKind), "Deployment") {
		return "Deployment"
	}
	return "StatefulSet"
}

func (a *k8sManagerRuntimeAccessor) ListK8sWarningEvents(ctx context.Context, c *cluster.Cluster, pods []*k8s.PodInfo) ([]k8s.WarningEvent, error) {
	if c == nil || !c.IsKubernetes() || a == nil || a.manager == nil {
		return []k8s.WarningEvent{}, nil
	}
	if c.IsK8sAppTemplate() {
		return []k8s.WarningEvent{}, nil
	}
	if c.IsK8sAppInstance() {
		meta := c.K8sApplicationInstanceInfo()
		if meta == nil || strings.TrimSpace(meta.ApplicationID) == "" {
			return []k8s.WarningEvent{}, nil
		}
		appEvents, err := k8s.NewApplicationManager(a.manager).GetApplicationEvents(ctx, meta.HostID, meta.Namespace, meta.ApplicationID)
		if err != nil {
			if apierrors.IsForbidden(err) {
				return []k8s.WarningEvent{}, nil
			}
			return nil, err
		}
		out := make([]k8s.WarningEvent, 0)
		for _, ev := range appEvents {
			if !strings.EqualFold(strings.TrimSpace(ev.Type), "Warning") {
				continue
			}
			firstSeen, _ := time.Parse(time.RFC3339, strings.TrimSpace(ev.FirstTimestamp))
			lastSeen, _ := time.Parse(time.RFC3339, strings.TrimSpace(ev.LastTimestamp))
			if firstSeen.IsZero() {
				firstSeen = lastSeen
			}
			if lastSeen.IsZero() {
				lastSeen = firstSeen
			}
			count := ev.Count
			if count <= 0 {
				count = 1
			}
			out = append(out, k8s.WarningEvent{
				Reason:       strings.TrimSpace(ev.Reason),
				Message:      strings.TrimSpace(ev.Message),
				InvolvedKind: strings.TrimSpace(ev.InvolvedKind),
				InvolvedName: strings.TrimSpace(ev.InvolvedName),
				Count:        count,
				FirstSeenAt:  firstSeen.UTC(),
				LastSeenAt:   lastSeen.UTC(),
			})
		}
		sort.SliceStable(out, func(i, j int) bool {
			if !out[i].LastSeenAt.Equal(out[j].LastSeenAt) {
				return out[i].LastSeenAt.After(out[j].LastSeenAt)
			}
			if out[i].InvolvedName != out[j].InvolvedName {
				return out[i].InvolvedName < out[j].InvolvedName
			}
			return out[i].Reason < out[j].Reason
		})
		return out, nil
	}
	cfg := c.K8sSessionConfig()
	if cfg == nil {
		return []k8s.WarningEvent{}, nil
	}
	events, forbidden, err := a.manager.ListNamespaceWarningEvents(ctx, cfg.HostID, cfg.Namespace)
	if forbidden {
		return []k8s.WarningEvent{}, nil
	}
	if err != nil {
		return nil, err
	}
	if len(events) == 0 {
		return []k8s.WarningEvent{}, nil
	}
	if len(pods) == 0 {
		if listed, listErr := a.ListK8sRuntimePods(ctx, c); listErr == nil {
			pods = listed
		}
	}
	exactNames := make(map[string]struct{})
	addExact := func(name string) {
		if trimmed := strings.TrimSpace(name); trimmed != "" {
			exactNames[trimmed] = struct{}{}
		}
	}
	for _, pod := range pods {
		if pod != nil {
			addExact(pod.Name)
			addExact(pod.WorkloadName)
		}
	}
	addExact(cfg.MasterWorkloadName)
	addExact(cfg.WorkerWorkloadName)
	addExact(cfg.HybridWorkloadName)
	addStatefulPodNames := func(kind, workloadName string, replicas int) {
		if strings.TrimSpace(workloadName) == "" || strings.EqualFold(strings.TrimSpace(kind), "Deployment") {
			return
		}
		if replicas < 0 {
			replicas = 0
		}
		for ordinal := 0; ordinal < replicas; ordinal++ {
			addExact(fmt.Sprintf("%s-%d", strings.TrimSpace(workloadName), ordinal))
		}
	}
	if cfg.IsHybrid() {
		addStatefulPodNames(hybridWorkloadKindForDiagnostics(cfg), cfg.HybridWorkloadName, cfg.HybridReplicas)
	} else {
		addStatefulPodNames(cfg.MasterWorkloadKind, cfg.MasterWorkloadName, cfg.MasterReplicas)
		addStatefulPodNames(cfg.WorkerWorkloadKind, cfg.WorkerWorkloadName, cfg.WorkerReplicas)
	}
	addExact(cfg.MasterServiceName)
	addExact(cfg.ClusterServiceName)
	addExact(cfg.ConfigMapName)
	addExact(cfg.JavaProxy.DeploymentName)
	addExact(cfg.JavaProxy.ServiceName)
	filtered := make([]k8s.WarningEvent, 0, len(events))
	for _, ev := range events {
		name := strings.TrimSpace(ev.InvolvedName)
		if name == "" {
			continue
		}
		if _, ok := exactNames[name]; ok {
			filtered = append(filtered, ev)
		}
	}
	return filtered, nil
}

func resolveK8sAppParentClusterID(c *cluster.Cluster) uint {
	if c == nil {
		return 0
	}
	if c.ParentClusterID != nil && *c.ParentClusterID > 0 {
		return *c.ParentClusterID
	}
	if meta := c.K8sApplicationInstanceInfo(); meta != nil && meta.TemplateID > 0 {
		return meta.TemplateID
	}
	return 0
}
