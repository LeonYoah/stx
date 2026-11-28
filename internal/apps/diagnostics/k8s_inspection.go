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
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/LeonYoah/stx/internal/pkg/timex"
)

const (
	inspectionCheckK8sPodNotReady    = "k8s_pod_not_ready"
	inspectionCheckK8sPodWaiting     = "k8s_pod_waiting_error"
	inspectionCheckK8sPodRestarts    = "k8s_pod_high_restarts"
	inspectionCheckK8sWarningEvent   = "k8s_warning_event"
	k8sPodRestartWarningThreshold    = int32(3)
	k8sPodRestartCriticalThreshold   = int32(10)
	maxK8sWarningEventFindingsPerRun = 20
)

func (s *Service) evaluateK8sSessionFindings(
	ctx context.Context,
	clusterInfo *cluster.Cluster,
	cfg *k8s.SessionConfig,
	lookbackWindow time.Duration,
) ([]*ClusterInspectionFinding, bool) {
	if s == nil || s.k8sClient == nil || clusterInfo == nil || cfg == nil {
		return nil, false
	}

	findings := make([]*ClusterInspectionFinding, 0)
	hostID := resolveK8sClusterHostID(clusterInfo, cfg)

	pods, podsErr := s.k8sClient.SessionPods(ctx, cfg, clusterInfo.EffectiveClusterCode())
	podsChecked := false
	if podsErr != nil {
		logger.WarnF(ctx, "[DiagnosticsInspection] list k8s session pods failed: cluster_id=%d err=%v", clusterInfo.ID, podsErr)
	} else {
		podsChecked = true
		findings = append(findings, evaluateK8sPodHealthFindings(clusterInfo, cfg, hostID, pods)...)
	}

	warningFindings := s.evaluateK8sNamespaceWarningEventFindings(ctx, clusterInfo, cfg, hostID, pods, lookbackWindow)
	findings = append(findings, warningFindings...)
	return findings, podsChecked
}

func evaluateK8sPodHealthFindings(
	clusterInfo *cluster.Cluster,
	cfg *k8s.SessionConfig,
	hostID uint,
	pods []*k8s.PodInfo,
) []*ClusterInspectionFinding {
	findings := make([]*ClusterInspectionFinding, 0)
	if len(pods) == 0 {
		if clusterInfo.Status == cluster.ClusterStatusRunning || clusterInfo.Status == cluster.ClusterStatusError {
			findings = append(findings, &ClusterInspectionFinding{
				ClusterID:       clusterInfo.ID,
				Severity:        InspectionFindingSeverityCritical,
				Category:        "node_health",
				CheckCode:       inspectionCheckK8sPodNotReady,
				CheckName:       bilingualText("K8s Pod 缺失", "K8s Pods Missing"),
				Summary:         bilingualText(fmt.Sprintf("命名空间 %s 中未发现运行中的集群 Pod", cfg.Namespace), fmt.Sprintf("No running cluster pods found in namespace %s", cfg.Namespace)),
				Recommendation:  bilingualText("检查 StatefulSet/Deployment 副本数、调度状态与命名空间事件。", "Check StatefulSet/Deployment replicas, scheduling status, and namespace events."),
				EvidenceSummary: fmt.Sprintf("namespace=%s, cluster_code=%s, pods=0", cfg.Namespace, clusterInfo.EffectiveClusterCode()),
				RelatedHostID:   hostID,
			})
		}
		return findings
	}

	for _, pod := range pods {
		if pod == nil || strings.TrimSpace(pod.Name) == "" {
			continue
		}
		podName := strings.TrimSpace(pod.Name)
		role := normalizeK8sPodRole(pod.Role)
		phase := firstNonEmptyString(strings.TrimSpace(pod.Phase), "Unknown")
		waitingReason := strings.TrimSpace(pod.WaitingReason)

		if waitingReason != "" {
			severity := classifyK8sWaitingReasonSeverity(waitingReason)
			findings = append(findings, &ClusterInspectionFinding{
				ClusterID:       clusterInfo.ID,
				Severity:        severity,
				Category:        "node_health",
				CheckCode:       inspectionCheckK8sPodWaiting,
				CheckName:       bilingualText("K8s Pod 异常等待", "K8s Pod Waiting Error"),
				Summary:         bilingualText(fmt.Sprintf("Pod %s（%s）处于异常等待状态：%s", podName, role, waitingReason), fmt.Sprintf("Pod %s (%s) is waiting abnormally: %s", podName, role, waitingReason)),
				Recommendation:  bilingualText("检查 Pod 事件、镜像拉取凭据、ConfigMap 挂载与容器日志。", "Inspect pod events, image pull credentials, ConfigMap mounts, and container logs."),
				EvidenceSummary: fmt.Sprintf("namespace=%s, pod=%s, role=%s, phase=%s, ready=%t, waiting_reason=%s, restarts=%d, ip=%s", cfg.Namespace, podName, role, phase, pod.Ready, waitingReason, pod.Restarts, strings.TrimSpace(pod.PodIP)),
				RelatedHostID:   hostID,
			})
		} else if !pod.Ready || strings.EqualFold(phase, "Failed") || strings.EqualFold(phase, "Unknown") {
			findings = append(findings, &ClusterInspectionFinding{
				ClusterID:       clusterInfo.ID,
				Severity:        InspectionFindingSeverityCritical,
				Category:        "node_health",
				CheckCode:       inspectionCheckK8sPodNotReady,
				CheckName:       bilingualText("K8s Pod 未就绪", "K8s Pod Not Ready"),
				Summary:         bilingualText(fmt.Sprintf("Pod %s（%s）未就绪（阶段：%s）", podName, role, phase), fmt.Sprintf("Pod %s (%s) is not ready (phase: %s)", podName, role, phase)),
				Recommendation:  bilingualText("检查 Pod 就绪探针、容器日志、资源配额与节点调度状态。", "Check pod readiness probes, container logs, resource quotas, and node scheduling status."),
				EvidenceSummary: fmt.Sprintf("namespace=%s, pod=%s, role=%s, phase=%s, ready=%t, restarts=%d, ip=%s", cfg.Namespace, podName, role, phase, pod.Ready, pod.Restarts, strings.TrimSpace(pod.PodIP)),
				RelatedHostID:   hostID,
			})
		}

		if pod.Restarts >= k8sPodRestartWarningThreshold {
			severity := InspectionFindingSeverityWarning
			if pod.Restarts >= k8sPodRestartCriticalThreshold {
				severity = InspectionFindingSeverityCritical
			}
			findings = append(findings, &ClusterInspectionFinding{
				ClusterID:       clusterInfo.ID,
				Severity:        severity,
				Category:        "process_event",
				CheckCode:       inspectionCheckK8sPodRestarts,
				CheckName:       bilingualText("K8s Pod 频繁重启", "K8s Pod High Restarts"),
				Summary:         bilingualText(fmt.Sprintf("Pod %s（%s）累计重启 %d 次", podName, role, pod.Restarts), fmt.Sprintf("Pod %s (%s) restarted %d times", podName, role, pod.Restarts)),
				Recommendation:  bilingualText("查看容器日志、OOMKilled 状态与 JVM 内存或探针配置。", "Inspect container logs, OOMKilled status, and JVM memory or probe settings."),
				EvidenceSummary: fmt.Sprintf("namespace=%s, pod=%s, role=%s, phase=%s, ready=%t, restarts=%d, waiting_reason=%s", cfg.Namespace, podName, role, phase, pod.Ready, pod.Restarts, waitingReason),
				RelatedHostID:   hostID,
			})
		}
	}

	return findings
}

func (s *Service) evaluateK8sNamespaceWarningEventFindings(
	ctx context.Context,
	clusterInfo *cluster.Cluster,
	cfg *k8s.SessionConfig,
	hostID uint,
	pods []*k8s.PodInfo,
	lookbackWindow time.Duration,
) []*ClusterInspectionFinding {
	events, forbidden, err := s.k8sClient.ListNamespaceWarningEvents(ctx, cfg)
	if forbidden {
		logger.DebugF(ctx, "[DiagnosticsInspection] namespace warning events skipped due to 403 Forbidden: cluster_id=%d namespace=%s", clusterInfo.ID, cfg.Namespace)
		return nil
	}
	if err != nil {
		logger.WarnF(ctx, "[DiagnosticsInspection] list namespace warning events failed: cluster_id=%d namespace=%s err=%v", clusterInfo.ID, cfg.Namespace, err)
		return nil
	}
	if len(events) == 0 {
		return nil
	}

	matcher := newK8sClusterEventMatcher(clusterInfo, cfg, pods)
	cutoff := timex.Now().Add(-lookbackWindow)
	findings := make([]*ClusterInspectionFinding, 0)
	seen := make(map[string]struct{})

	for _, ev := range events {
		if !ev.LastSeenAt.IsZero() && ev.LastSeenAt.Before(cutoff) {
			continue
		}
		if !matcher.matches(ev.InvolvedName) {
			continue
		}
		kind := firstNonEmptyString(ev.InvolvedKind, "Object")
		name := firstNonEmptyString(ev.InvolvedName, cfg.Namespace)
		reason := firstNonEmptyString(ev.Reason, "Warning")
		dedupeKey := fmt.Sprintf("%s/%s:%s", kind, name, reason)
		if _, exists := seen[dedupeKey]; exists {
			continue
		}
		seen[dedupeKey] = struct{}{}

		count := ev.Count
		if count <= 0 {
			count = 1
		}
		severity := classifyK8sWarningEventSeverity(reason)
		findings = append(findings, &ClusterInspectionFinding{
			ClusterID:       clusterInfo.ID,
			Severity:        severity,
			Category:        "process_event",
			CheckCode:       inspectionCheckK8sWarningEvent,
			CheckName:       bilingualText("K8s 警告事件", "K8s Warning Event"),
			Summary:         bilingualText(fmt.Sprintf("命名空间 %s 对象 %s/%s 产生警告事件 %s（%d 次）", cfg.Namespace, kind, name, reason, count), fmt.Sprintf("Warning event %s on %s/%s in namespace %s (%d times)", reason, kind, name, cfg.Namespace, count)),
			Recommendation:  bilingualText("结合 Pod 状态、调度约束与容器日志排查对应 Kubernetes 警告事件。", "Review the Kubernetes warning event alongside pod status, scheduling constraints, and container logs."),
			EvidenceSummary: truncateString(fmt.Sprintf("namespace=%s, object=%s/%s, reason=%s, count=%d, message=%s", cfg.Namespace, kind, name, reason, count, ev.Message), 1024),
			RelatedHostID:   hostID,
		})
		if len(findings) >= maxK8sWarningEventFindingsPerRun {
			break
		}
	}
	return findings
}

func classifyK8sWaitingReasonSeverity(waitingReason string) InspectionFindingSeverity {
	lower := strings.ToLower(strings.TrimSpace(waitingReason))
	for _, token := range []string{
		"crashloopbackoff",
		"imagepullbackoff",
		"errimagepull",
		"createcontainerconfigerror",
		"createcontainererror",
		"invalidimagename",
		"runcontainererror",
		"oomkilled",
	} {
		if strings.Contains(lower, token) {
			return InspectionFindingSeverityCritical
		}
	}
	return InspectionFindingSeverityWarning
}

func classifyK8sWarningEventSeverity(reason string) InspectionFindingSeverity {
	switch strings.ToLower(strings.TrimSpace(reason)) {
	case "backoff", "failed", "failedscheduling", "failedmount", "failedattachvolume", "oomkilling", "evicted", "failedcreate", "nodenotready":
		return InspectionFindingSeverityCritical
	default:
		return InspectionFindingSeverityWarning
	}
}

type k8sClusterEventMatcher struct {
	exactNames map[string]struct{}
	prefixes   []string
}

func newK8sClusterEventMatcher(clusterInfo *cluster.Cluster, cfg *k8s.SessionConfig, pods []*k8s.PodInfo) *k8sClusterEventMatcher {
	m := &k8sClusterEventMatcher{
		exactNames: make(map[string]struct{}),
		prefixes:   make([]string, 0, 4),
	}
	addExact := func(name string) {
		if trimmed := strings.TrimSpace(name); trimmed != "" {
			m.exactNames[trimmed] = struct{}{}
		}
	}
	addPrefix := func(name string) {
		if trimmed := strings.TrimSpace(name); trimmed != "" {
			m.prefixes = append(m.prefixes, trimmed+"-")
		}
	}

	for _, pod := range pods {
		if pod != nil {
			addExact(pod.Name)
			addExact(pod.WorkloadName)
			addPrefix(pod.WorkloadName)
		}
	}
	if cfg != nil {
		addExact(cfg.MasterWorkloadName)
		addPrefix(cfg.MasterWorkloadName)
		addExact(cfg.WorkerWorkloadName)
		addPrefix(cfg.WorkerWorkloadName)
		addExact(cfg.HybridWorkloadName)
		addPrefix(cfg.HybridWorkloadName)
		addExact(cfg.MasterServiceName)
		addExact(cfg.ClusterServiceName)
		addExact(cfg.ConfigMapName)
		addExact(cfg.JavaProxy.DeploymentName)
		addPrefix(cfg.JavaProxy.DeploymentName)
		addExact(cfg.JavaProxy.ServiceName)
	}
	if clusterInfo != nil {
		code := strings.TrimSpace(clusterInfo.ClusterCode)
		if code != "" {
			addExact(code)
			addPrefix(code)
		}
	}
	return m
}

func (m *k8sClusterEventMatcher) matches(involvedName string) bool {
	if m == nil || (len(m.exactNames) == 0 && len(m.prefixes) == 0) {
		return true
	}
	name := strings.TrimSpace(involvedName)
	if name == "" {
		return false
	}
	if _, ok := m.exactNames[name]; ok {
		return true
	}
	for _, prefix := range m.prefixes {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}
