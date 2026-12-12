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
	inspectionCheckK8sPodTerminated           = "k8s_pod_terminated"
	inspectionCheckK8sPodTerminatingStuck     = "k8s_pod_terminating_stuck"
	inspectionCheckK8sInitContainerFailed     = "k8s_init_container_failed"
	k8sPodRestartWarningThreshold             = int32(3)
	k8sPodRestartCriticalThreshold            = int32(10)
	maxK8sWarningEventFindingsPerRun          = 20
	k8sTerminatingStuckWindow                 = 10 * time.Minute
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
				CheckName:       bilingualText("STX Java Proxy 异常", "STX Java Proxy Unhealthy"),
				Summary:         bilingualText(fmt.Sprintf("App 模板 %s 的 STX Java Proxy 处于异常状态", clusterInfo.Name), fmt.Sprintf("STX Java Proxy for Application template %s is unhealthy", clusterInfo.Name)),
				Recommendation:  bilingualText("检查 STX Java Proxy Deployment 状态、Pod 日志与外部访问地址配置。", "Check STX Java Proxy Deployment status, pod logs, and external endpoint configuration."),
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
			Recommendation:  bilingualText("检查 Kubernetes 主机连通性、STX Java Proxy 状态与模板配置。", "Check Kubernetes host connectivity, STX Java Proxy status, and template configuration."),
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
			findings = append(findings, &ClusterInspectionFinding{
				ClusterID:       clusterInfo.ID,
				Severity:        InspectionFindingSeverityCritical,
				Category:        "node_health",
				CheckCode:       inspectionCheckK8sHostUnreachable,
				CheckName:       bilingualText("Kubernetes APIServer 不可达", "Kubernetes APIServer Unreachable"),
				Summary:         bilingualText(fmt.Sprintf("集群 %s 的运行时 Pod 无法读取，Kubernetes APIServer 可能不可达", clusterInfo.Name), fmt.Sprintf("Runtime pods for cluster %s cannot be listed; the Kubernetes APIServer may be unreachable", clusterInfo.Name)),
				Recommendation:  bilingualText("检查 Kubernetes 主机网络、APIServer 地址、凭据有效期与 RBAC 权限。", "Check Kubernetes host networking, APIServer endpoint, credential expiry, and RBAC permissions."),
				EvidenceSummary: truncateString(fmt.Sprintf("host_id=%d, namespace=%s, error=%v", hostID, namespace, podsErr), 1024),
				RelatedHostID:   hostID,
			})
		} else {
			podsChecked = true
			findings = append(findings, evaluateK8sPodHealthFindings(clusterInfo, statusInfo, namespace, hostID, pods, lookbackWindow)...)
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

func normalizeK8sInspectionLookback(window time.Duration) time.Duration {
	if window <= 0 {
		return time.Duration(defaultInspectionLookbackMinutes) * time.Minute
	}
	return window
}

func k8sTerminationRecentlyRelevant(termination *k8s.PodTerminationInfo, now time.Time, window time.Duration) bool {
	if termination == nil || termination.FinishedAt.IsZero() {
		return false
	}
	window = normalizeK8sInspectionLookback(window)
	return !termination.FinishedAt.Before(now.UTC().Add(-window))
}

func k8sPodHasRecentTermination(pod *k8s.PodInfo, now time.Time, window time.Duration) bool {
	if pod == nil {
		return false
	}
	if pod.Terminated != nil || k8sTerminationRecentlyRelevant(pod.LastTerminated, now, window) {
		return true
	}
	for _, status := range pod.ContainerStatuses {
		if status.Terminated != nil || k8sTerminationRecentlyRelevant(status.LastTerminated, now, window) {
			return true
		}
	}
	for _, status := range pod.InitContainerStatuses {
		if status.Terminated != nil || k8sTerminationRecentlyRelevant(status.LastTerminated, now, window) {
			return true
		}
	}
	return false
}

func k8sTerminationAbnormal(termination *k8s.PodTerminationInfo) bool {
	if termination == nil {
		return false
	}
	reason := strings.ToLower(strings.TrimSpace(termination.Reason))
	if termination.ExitCode != 0 {
		return true
	}
	for _, token := range []string{"oomkilled", "evicted", "error", "deadlineexceeded", "containerstatusunknown"} {
		if strings.Contains(reason, token) {
			return true
		}
	}
	return false
}

func k8sTerminationDescription(prefix string, termination *k8s.PodTerminationInfo) string {
	if termination == nil {
		return ""
	}
	reason := strings.TrimSpace(termination.Reason)
	if reason == "" {
		reason = fmt.Sprintf("exit_code=%d", termination.ExitCode)
	}
	if strings.TrimSpace(prefix) == "" {
		return reason
	}
	return prefix + ":" + reason
}

func isK8sInitContainerWaitingAbnormal(reason string) bool {
	lower := strings.ToLower(strings.TrimSpace(reason))
	if lower == "" {
		return false
	}
	for _, token := range []string{"crashloopbackoff", "imagepullbackoff", "errimagepull", "createcontainerconfigerror", "createcontainererror", "invalidimagename", "runcontainererror"} {
		if strings.Contains(lower, token) {
			return true
		}
	}
	return false
}

func evaluateK8sInitContainerFinding(clusterInfo *cluster.Cluster, namespace string, hostID uint, pod *k8s.PodInfo, role string, now time.Time, lookbackWindow time.Duration) *ClusterInspectionFinding {
	if pod == nil {
		return nil
	}
	evidence := make([]string, 0, len(pod.InitContainerStatuses))
	critical := false
	for _, status := range pod.InitContainerStatuses {
		name := firstNonEmptyString(strings.TrimSpace(status.Name), "init-container")
		if waiting := strings.TrimSpace(status.WaitingReason); waiting != "" && isK8sInitContainerWaitingAbnormal(waiting) {
			evidence = append(evidence, fmt.Sprintf("%s waiting=%s", name, waiting))
			critical = true
		}
		if status.Terminated != nil && status.Terminated.ExitCode != 0 {
			evidence = append(evidence, fmt.Sprintf("%s terminated=%s", name, k8sTerminationDescription("", status.Terminated)))
			critical = true
		}
		if status.LastTerminated != nil && status.LastTerminated.ExitCode != 0 && k8sTerminationRecentlyRelevant(status.LastTerminated, now, lookbackWindow) {
			evidence = append(evidence, fmt.Sprintf("%s last_terminated=%s", name, k8sTerminationDescription("", status.LastTerminated)))
			critical = true
		}
	}
	if len(evidence) == 0 {
		return nil
	}
	severity := InspectionFindingSeverityWarning
	if critical {
		severity = InspectionFindingSeverityCritical
	}
	podName := strings.TrimSpace(pod.Name)
	return &ClusterInspectionFinding{
		ClusterID:       clusterInfo.ID,
		Severity:        severity,
		Category:        "node_health",
		CheckCode:       inspectionCheckK8sInitContainerFailed,
		CheckName:       bilingualText("K8s InitContainer 异常", "K8s InitContainer Error"),
		Summary:         bilingualText(fmt.Sprintf("Pod %s（%s）的 InitContainer 异常", podName, role), fmt.Sprintf("InitContainer for pod %s (%s) is abnormal", podName, role)),
		Recommendation:  bilingualText("检查 InitContainer 日志、镜像拉取凭据、配置挂载与初始化命令。", "Inspect InitContainer logs, image pull credentials, config mounts, and initialization commands."),
		EvidenceSummary: truncateString(fmt.Sprintf("namespace=%s, pod=%s, %s", namespace, podName, strings.Join(evidence, "; ")), 1024),
		RelatedHostID:   hostID,
	}
}

func evaluateK8sTerminatedFinding(clusterInfo *cluster.Cluster, namespace string, hostID uint, pod *k8s.PodInfo, role string, now time.Time, lookbackWindow time.Duration) *ClusterInspectionFinding {
	if pod == nil {
		return nil
	}
	reasons := make([]string, 0, 4)
	hasActiveTermination := false
	hasOOMKilled := false
	if k8sTerminationAbnormal(pod.Terminated) {
		if value := k8sTerminationDescription("current", pod.Terminated); value != "" {
			reasons = append(reasons, value)
			hasActiveTermination = true
			if strings.Contains(strings.ToLower(pod.Terminated.Reason), "oomkilled") {
				hasOOMKilled = true
			}
		}
	}
	if k8sTerminationRecentlyRelevant(pod.LastTerminated, now, lookbackWindow) && k8sTerminationAbnormal(pod.LastTerminated) {
		if value := k8sTerminationDescription("last", pod.LastTerminated); value != "" {
			reasons = append(reasons, value)
			if strings.Contains(strings.ToLower(pod.LastTerminated.Reason), "oomkilled") {
				hasOOMKilled = true
			}
		}
	}
	if podReason := strings.TrimSpace(pod.PodReason); strings.EqualFold(podReason, "Evicted") {
		reasons = append(reasons, "pod:"+podReason)
		hasActiveTermination = true
	}
	if len(reasons) == 0 {
		return nil
	}
	podName := strings.TrimSpace(pod.Name)
	isHealthyRecovered := pod.Ready && strings.EqualFold(strings.TrimSpace(pod.Phase), "Running")
	if !hasActiveTermination && !hasOOMKilled && isHealthyRecovered {
		return &ClusterInspectionFinding{
			ClusterID:       clusterInfo.ID,
			Severity:        InspectionFindingSeverityWarning,
			Category:        "node_health",
			CheckCode:       inspectionCheckK8sPodTerminated,
			CheckName:       bilingualText("K8s 容器近期曾异常退出（已恢复）", "K8s Container Previously Terminated (Recovered)"),
			Summary:         bilingualText(fmt.Sprintf("Pod %s（%s）在回溯窗口内曾异常退出（%s），当前已恢复运行", podName, role, strings.Join(reasons, ",")), fmt.Sprintf("Pod %s (%s) terminated abnormally within lookback (%s) and is currently Running/Ready", podName, role, strings.Join(reasons, ","))),
			Recommendation:  bilingualText("查看 previous 容器日志确认此前退出原因；当前 Pod 已恢复就绪，请观察是否再次重启。", "Inspect previous container logs for the historical exit cause; the pod is currently Running/Ready."),
			EvidenceSummary: truncateString(fmt.Sprintf("namespace=%s, pod=%s, phase=%s, restarts=%d, termination=%s", namespace, podName, pod.Phase, pod.Restarts, strings.Join(reasons, "; ")), 1024),
			RelatedHostID:   hostID,
		}
	}
	return &ClusterInspectionFinding{
		ClusterID:       clusterInfo.ID,
		Severity:        InspectionFindingSeverityCritical,
		Category:        "node_health",
		CheckCode:       inspectionCheckK8sPodTerminated,
		CheckName:       bilingualText("K8s 容器异常终止", "K8s Container Terminated"),
		Summary:         bilingualText(fmt.Sprintf("Pod %s（%s）存在异常终止：%s", podName, role, strings.Join(reasons, ",")), fmt.Sprintf("Pod %s (%s) has abnormal termination: %s", podName, role, strings.Join(reasons, ","))),
		Recommendation:  bilingualText("查看当前与 previous 容器日志，核查 OOMKilled、Evicted、资源限额与节点压力。", "Inspect current and previous container logs; check OOMKilled, Evicted, resource limits, and node pressure."),
		EvidenceSummary: truncateString(fmt.Sprintf("namespace=%s, pod=%s, phase=%s, restarts=%d, termination=%s", namespace, podName, pod.Phase, pod.Restarts, strings.Join(reasons, "; ")), 1024),
		RelatedHostID:   hostID,
	}
}

func evaluateK8sTerminatingStuckFinding(clusterInfo *cluster.Cluster, namespace string, hostID uint, pod *k8s.PodInfo, role string, now time.Time) *ClusterInspectionFinding {
	if pod == nil || pod.DeletionTimestamp == nil {
		return nil
	}
	if now.UTC().Sub(pod.DeletionTimestamp.UTC()) < k8sTerminatingStuckWindow {
		return nil
	}
	podName := strings.TrimSpace(pod.Name)
	return &ClusterInspectionFinding{
		ClusterID:       clusterInfo.ID,
		Severity:        InspectionFindingSeverityCritical,
		Category:        "node_health",
		CheckCode:       inspectionCheckK8sPodTerminatingStuck,
		CheckName:       bilingualText("K8s Pod 卡死 Terminating", "K8s Pod Stuck Terminating"),
		Summary:         bilingualText(fmt.Sprintf("Pod %s（%s）长时间处于 Terminating 状态", podName, role), fmt.Sprintf("Pod %s (%s) has been stuck in Terminating state", podName, role)),
		Recommendation:  bilingualText("检查容器 graceful shutdown、finalizer、节点状态与存储卷卸载情况。", "Check graceful shutdown, finalizers, node health, and volume detach status."),
		EvidenceSummary: fmt.Sprintf("namespace=%s, pod=%s, deletion_timestamp=%s", namespace, podName, pod.DeletionTimestamp.UTC().Format(time.RFC3339)),
		RelatedHostID:   hostID,
	}
}

func evaluateK8sPodHealthFindings(
	clusterInfo *cluster.Cluster,
	statusInfo *cluster.ClusterStatusInfo,
	namespace string,
	hostID uint,
	pods []*k8s.PodInfo,
	lookbackWindow time.Duration,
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

		now := timex.Now().UTC()
		if finding := evaluateK8sTerminatedFinding(clusterInfo, namespace, hostID, pod, role, now, lookbackWindow); finding != nil {
			findings = append(findings, finding)
		}
		if finding := evaluateK8sTerminatingStuckFinding(clusterInfo, namespace, hostID, pod, role, now); finding != nil {
			findings = append(findings, finding)
		}
		if finding := evaluateK8sInitContainerFinding(clusterInfo, namespace, hostID, pod, role, now, lookbackWindow); finding != nil {
			findings = append(findings, finding)
		}

		if pod.Restarts >= k8sPodRestartWarningThreshold && k8sPodHasRecentTermination(pod, now, lookbackWindow) {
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
