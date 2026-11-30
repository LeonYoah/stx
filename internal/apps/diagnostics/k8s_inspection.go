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

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/LeonYoah/stx/internal/pkg/timex"
)

const (
	inspectionCheckK8sPodNotReady             = "k8s_pod_not_ready"
	inspectionCheckK8sPodWaiting              = "k8s_pod_waiting_error"
	inspectionCheckK8sPodRestarts             = "k8s_pod_high_restarts"
	inspectionCheckK8sWarningEvent            = "k8s_warning_event"
	inspectionCheckK8sHostUnreachable         = "k8s_host_unreachable"
	inspectionCheckK8sCompanionProxyUnhealthy = "k8s_companion_proxy_unhealthy"
	inspectionCheckK8sAppInstanceFailed       = "k8s_app_instance_failed"
	k8sPodRestartWarningThreshold             = int32(3)
	k8sPodRestartCriticalThreshold            = int32(10)
	maxK8sWarningEventFindingsPerRun          = 20
)

func (s *Service) evaluateK8sAppTemplateFindings(
	clusterInfo *cluster.Cluster,
	statusInfo *cluster.ClusterStatusInfo,
) []*ClusterInspectionFinding {
	if clusterInfo == nil || statusInfo == nil {
		return nil
	}
	hostID, namespace, _ := cluster.ResolveK8sHostAndNamespace(clusterInfo)
	findings := make([]*ClusterInspectionFinding, 0, 2)
	matchedDetail := false

	for _, detail := range statusInfo.HealthReasonDetails {
		switch detail.Code {
		case cluster.ClusterHealthReasonEngineNotReady:
			matchedDetail = true
			evidence := strings.TrimSpace(detail.Detail)
			if evidence == "" {
				evidence = strings.Join(statusInfo.HealthReasons, "; ")
			}
			findings = append(findings, &ClusterInspectionFinding{
				ClusterID:       clusterInfo.ID,
				Severity:        InspectionFindingSeverityCritical,
				Category:        "node_health",
				CheckCode:       inspectionCheckK8sHostUnreachable,
				CheckName:       bilingualText("K8s 主机不可达", "K8s Host Unreachable"),
				Summary:         bilingualText(fmt.Sprintf("App 模板 %s 关联的 Kubernetes 主机不可达", clusterInfo.Name), fmt.Sprintf("Kubernetes host for Application template %s is unreachable", clusterInfo.Name)),
				Recommendation:  bilingualText("检查 Kubernetes 主机网络连通性、APIServer 地址与访问凭证。", "Check Kubernetes host connectivity, APIServer endpoint, and credentials."),
				EvidenceSummary: truncateString(fmt.Sprintf("host_id=%d, namespace=%s, detail=%s", hostID, namespace, evidence), 1024),
				RelatedHostID:   hostID,
			})
		case cluster.ClusterHealthReasonProxyUnhealthy:
			matchedDetail = true
			evidence := strings.TrimSpace(detail.Detail)
			if evidence == "" {
				evidence = strings.Join(statusInfo.HealthReasons, "; ")
			}
			findings = append(findings, &ClusterInspectionFinding{
				ClusterID:       clusterInfo.ID,
				Severity:        InspectionFindingSeverityCritical,
				Category:        "node_health",
				CheckCode:       inspectionCheckK8sCompanionProxyUnhealthy,
				CheckName:       bilingualText("伴生 Proxy 异常", "Companion Proxy Unhealthy"),
				Summary:         bilingualText(fmt.Sprintf("App 模板 %s 的伴生 stx-java-proxy 处于异常状态", clusterInfo.Name), fmt.Sprintf("Companion stx-java-proxy for Application template %s is unhealthy", clusterInfo.Name)),
				Recommendation:  bilingualText("检查伴生 stx-java-proxy Deployment 状态、Pod 日志与外部访问地址配置。", "Check companion stx-java-proxy Deployment status, pod logs, and external endpoint configuration."),
				EvidenceSummary: truncateString(fmt.Sprintf("host_id=%d, namespace=%s, detail=%s", hostID, namespace, evidence), 1024),
				RelatedHostID:   hostID,
			})
		}
	}

	if !matchedDetail && statusInfo.HealthStatus == cluster.HealthStatusUnhealthy {
		reasonText := strings.TrimSpace(strings.Join(statusInfo.HealthReasons, "; "))
		if reasonText == "" {
			reasonText = "application template reported unhealthy"
		}
		findings = append(findings, &ClusterInspectionFinding{
			ClusterID:       clusterInfo.ID,
			Severity:        InspectionFindingSeverityCritical,
			Category:        "node_health",
			CheckCode:       inspectionCheckK8sHostUnreachable,
			CheckName:       bilingualText("K8s App 模板异常", "K8s App Template Unhealthy"),
			Summary:         bilingualText(fmt.Sprintf("App 模板 %s 健康检查未通过", clusterInfo.Name), fmt.Sprintf("Application template %s health check failed", clusterInfo.Name)),
			Recommendation:  bilingualText("检查 Kubernetes 主机连通性、伴生 Proxy 状态与模板配置。", "Check Kubernetes host connectivity, companion proxy status, and template configuration."),
			EvidenceSummary: truncateString(fmt.Sprintf("host_id=%d, namespace=%s, reasons=%s", hostID, namespace, reasonText), 1024),
			RelatedHostID:   hostID,
		})
	}

	return findings
}

func (s *Service) evaluateK8sRuntimeFindings(
	ctx context.Context,
	clusterInfo *cluster.Cluster,
	statusInfo *cluster.ClusterStatusInfo,
	lookbackWindow time.Duration,
) ([]*ClusterInspectionFinding, bool) {
	if s == nil || clusterInfo == nil {
		return nil, false
	}
	accessor := s.k8sRuntimeAccessor()
	var hostID uint
	var namespace string
	var ok bool
	if accessor != nil {
		hostID, namespace, ok = accessor.ResolveK8sHostAndNamespace(clusterInfo)
	} else {
		hostID, namespace, ok = cluster.ResolveK8sHostAndNamespace(clusterInfo)
	}
	if !ok {
		if clusterInfo.IsK8sAppInstance() {
			return evaluateK8sAppInstanceFailureFindings(clusterInfo, statusInfo, namespace, hostID, nil), false
		}
		return nil, false
	}

	findings := make([]*ClusterInspectionFinding, 0)
	podsChecked := false
	var pods []*k8s.PodInfo
	if accessor != nil {
		var podsErr error
		pods, podsErr = accessor.ListK8sRuntimePods(ctx, clusterInfo)
		if podsErr != nil {
			logger.WarnF(ctx, "[DiagnosticsInspection] list k8s runtime pods failed: cluster_id=%d infra=%s err=%v", clusterInfo.ID, clusterInfo.InfraType, podsErr)
		} else {
			podsChecked = true
			findings = append(findings, evaluateK8sPodHealthFindings(clusterInfo, statusInfo, namespace, hostID, pods)...)
		}

		warningFindings := s.evaluateK8sWarningEventFindings(ctx, accessor, clusterInfo, statusInfo, namespace, hostID, pods, lookbackWindow)
		findings = append(findings, warningFindings...)
	}

	if clusterInfo.IsK8sAppInstance() {
		findings = append(findings, evaluateK8sAppInstanceFailureFindings(clusterInfo, statusInfo, namespace, hostID, findings)...)
	}
	return findings, podsChecked
}

func isK8sCompletedPodPhase(phase string) bool {
	trimmed := strings.TrimSpace(phase)
	return strings.EqualFold(trimmed, "Succeeded") || strings.EqualFold(trimmed, "Completed")
}

func isK8sCompletedAppInstance(clusterInfo *cluster.Cluster, statusInfo *cluster.ClusterStatusInfo) bool {
	if clusterInfo == nil || !clusterInfo.IsK8sAppInstance() {
		return false
	}
	if statusInfo != nil && statusInfo.Status == cluster.ClusterStatusStopped && statusInfo.HealthStatus == cluster.HealthStatusHealthy {
		return true
	}
	return clusterInfo.Status == cluster.ClusterStatusStopped && (statusInfo == nil || statusInfo.HealthStatus != cluster.HealthStatusUnhealthy)
}

func evaluateK8sPodHealthFindings(
	clusterInfo *cluster.Cluster,
	statusInfo *cluster.ClusterStatusInfo,
	namespace string,
	hostID uint,
	pods []*k8s.PodInfo,
) []*ClusterInspectionFinding {
	findings := make([]*ClusterInspectionFinding, 0)
	if len(pods) == 0 {
		if isK8sCompletedAppInstance(clusterInfo, statusInfo) {
			return findings
		}
		if clusterInfo.Status == cluster.ClusterStatusRunning || clusterInfo.Status == cluster.ClusterStatusError {
			findings = append(findings, &ClusterInspectionFinding{
				ClusterID:       clusterInfo.ID,
				Severity:        InspectionFindingSeverityCritical,
				Category:        "node_health",
				CheckCode:       inspectionCheckK8sPodNotReady,
				CheckName:       bilingualText("K8s Pod 缺失", "K8s Pods Missing"),
				Summary:         bilingualText(fmt.Sprintf("命名空间 %s 中未发现运行中的集群 Pod", namespace), fmt.Sprintf("No running cluster pods found in namespace %s", namespace)),
				Recommendation:  bilingualText("检查 StatefulSet/Deployment/Job 副本数、调度状态与命名空间事件。", "Check StatefulSet/Deployment/Job replicas, scheduling status, and namespace events."),
				EvidenceSummary: fmt.Sprintf("namespace=%s, cluster_code=%s, pods=0", namespace, clusterInfo.EffectiveClusterCode()),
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
		completedPod := isK8sCompletedPodPhase(phase) || (isK8sCompletedAppInstance(clusterInfo, statusInfo) && waitingReason == "")

		if !completedPod {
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
					EvidenceSummary: fmt.Sprintf("namespace=%s, pod=%s, role=%s, phase=%s, ready=%t, waiting_reason=%s, restarts=%d, ip=%s", namespace, podName, role, phase, pod.Ready, waitingReason, pod.Restarts, strings.TrimSpace(pod.PodIP)),
					RelatedHostID:   hostID,
				})
			} else if strings.EqualFold(phase, "Failed") || strings.EqualFold(phase, "Unknown") || !pod.Ready {
				findings = append(findings, &ClusterInspectionFinding{
					ClusterID:       clusterInfo.ID,
					Severity:        InspectionFindingSeverityCritical,
					Category:        "node_health",
					CheckCode:       inspectionCheckK8sPodNotReady,
					CheckName:       bilingualText("K8s Pod 未就绪", "K8s Pod Not Ready"),
					Summary:         bilingualText(fmt.Sprintf("Pod %s（%s）未就绪（阶段：%s）", podName, role, phase), fmt.Sprintf("Pod %s (%s) is not ready (phase: %s)", podName, role, phase)),
					Recommendation:  bilingualText("检查 Pod 就绪探针、容器日志、资源配额与节点调度状态。", "Check pod readiness probes, container logs, resource quotas, and node scheduling status."),
					EvidenceSummary: fmt.Sprintf("namespace=%s, pod=%s, role=%s, phase=%s, ready=%t, restarts=%d, ip=%s", namespace, podName, role, phase, pod.Ready, pod.Restarts, strings.TrimSpace(pod.PodIP)),
					RelatedHostID:   hostID,
				})
			}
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
				EvidenceSummary: fmt.Sprintf("namespace=%s, pod=%s, role=%s, phase=%s, ready=%t, restarts=%d, waiting_reason=%s", namespace, podName, role, phase, pod.Ready, pod.Restarts, waitingReason),
				RelatedHostID:   hostID,
			})
		}
	}

	return findings
}

func (s *Service) evaluateK8sWarningEventFindings(
	ctx context.Context,
	accessor cluster.K8sRuntimeAccessor,
	clusterInfo *cluster.Cluster,
	statusInfo *cluster.ClusterStatusInfo,
	namespace string,
	hostID uint,
	pods []*k8s.PodInfo,
	lookbackWindow time.Duration,
) []*ClusterInspectionFinding {
	events, err := accessor.ListK8sWarningEvents(ctx, clusterInfo, pods)
	if err != nil {
		if apierrors.IsForbidden(err) {
			logger.DebugF(ctx, "[DiagnosticsInspection] k8s warning events skipped due to 403 Forbidden: cluster_id=%d namespace=%s", clusterInfo.ID, namespace)
			return nil
		}
		logger.WarnF(ctx, "[DiagnosticsInspection] list k8s warning events failed: cluster_id=%d namespace=%s err=%v", clusterInfo.ID, namespace, err)
		return nil
	}
	if len(events) == 0 {
		return nil
	}

	cutoff := timex.Now().Add(-lookbackWindow)
	findings := make([]*ClusterInspectionFinding, 0)
	seen := make(map[string]struct{})
	completedAppInstance := isK8sCompletedAppInstance(clusterInfo, statusInfo)

	for _, ev := range events {
		if !ev.LastSeenAt.IsZero() && ev.LastSeenAt.Before(cutoff) {
			continue
		}
		kind := firstNonEmptyString(ev.InvolvedKind, "Object")
		name := firstNonEmptyString(ev.InvolvedName, namespace)
		reason := firstNonEmptyString(ev.Reason, "Warning")
		if completedAppInstance && strings.EqualFold(strings.TrimSpace(reason), "DeadlineExceeded") {
			continue
		}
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
			Summary:         bilingualText(fmt.Sprintf("命名空间 %s 对象 %s/%s 产生警告事件 %s（%d 次）", namespace, kind, name, reason, count), fmt.Sprintf("Warning event %s on %s/%s in namespace %s (%d times)", reason, kind, name, namespace, count)),
			Recommendation:  bilingualText("结合 Pod 状态、调度约束与容器日志排查对应 Kubernetes 警告事件。", "Review the Kubernetes warning event alongside pod status, scheduling constraints, and container logs."),
			EvidenceSummary: truncateString(fmt.Sprintf("namespace=%s, object=%s/%s, reason=%s, count=%d, message=%s", namespace, kind, name, reason, count, ev.Message), 1024),
			RelatedHostID:   hostID,
		})
		if len(findings) >= maxK8sWarningEventFindingsPerRun {
			break
		}
	}
	return findings
}

func evaluateK8sAppInstanceFailureFindings(
	clusterInfo *cluster.Cluster,
	statusInfo *cluster.ClusterStatusInfo,
	namespace string,
	hostID uint,
	existing []*ClusterInspectionFinding,
) []*ClusterInspectionFinding {
	if clusterInfo == nil || statusInfo == nil {
		return nil
	}
	if statusInfo.Status != cluster.ClusterStatusError && statusInfo.HealthStatus != cluster.HealthStatusUnhealthy {
		return nil
	}
	reasonText := strings.TrimSpace(strings.Join(statusInfo.HealthReasons, "; "))
	if reasonText == "" && len(existing) > 0 {
		return nil
	}
	if reasonText != "" {
		lowerReason := strings.ToLower(reasonText)
		for _, item := range existing {
			if item != nil && strings.Contains(strings.ToLower(item.EvidenceSummary), lowerReason) {
				return nil
			}
		}
	}
	if reasonText == "" {
		reasonText = "application instance failed"
	}
	appID := ""
	if meta := clusterInfo.K8sApplicationInstanceInfo(); meta != nil {
		appID = strings.TrimSpace(meta.ApplicationID)
	}
	return []*ClusterInspectionFinding{
		{
			ClusterID:       clusterInfo.ID,
			Severity:        InspectionFindingSeverityCritical,
			Category:        "node_health",
			CheckCode:       inspectionCheckK8sAppInstanceFailed,
			CheckName:       bilingualText("K8s App 实例执行失败", "K8s App Instance Failed"),
			Summary:         bilingualText(fmt.Sprintf("App 运行实例 %s 处于失败状态：%s", firstNonEmptyString(appID, clusterInfo.Name), truncateString(reasonText, 240)), fmt.Sprintf("Application instance %s failed: %s", firstNonEmptyString(appID, clusterInfo.Name), truncateString(reasonText, 240))),
			Recommendation:  bilingualText("检查作业 Pod 日志、ServiceAccount RBAC 权限、镜像配置与 Kubernetes Job 事件。", "Inspect job pod logs, ServiceAccount RBAC permissions, image configuration, and Kubernetes Job events."),
			EvidenceSummary: truncateString(fmt.Sprintf("namespace=%s, app_id=%s, status=%s, reason=%s", namespace, appID, statusInfo.Status, reasonText), 1024),
			RelatedHostID:   hostID,
		},
	}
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
	case "backoff",
		"backofflimitexceeded",
		"deadlineexceeded",
		"crashloopbackoff",
		"imagepullbackoff",
		"errimagepull",
		"failed",
		"failedscheduling",
		"failedmount",
		"failedattachvolume",
		"failedcreatepodsandbox",
		"oomkilling",
		"evicted",
		"failedcreate",
		"nodenotready":
		return InspectionFindingSeverityCritical
	default:
		return InspectionFindingSeverityWarning
	}
}
