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
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/LeonYoah/stx/internal/apps/audit"
	"github.com/LeonYoah/stx/internal/apps/cluster"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/apps/monitor"
	monitoringapp "github.com/LeonYoah/stx/internal/apps/monitoring"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/LeonYoah/stx/internal/pkg/locale"
	"github.com/LeonYoah/stx/internal/pkg/promquery"
	"github.com/LeonYoah/stx/internal/pkg/timex"
	"gorm.io/gorm"
)

type DiagnosticTriageSnapshot struct {
	GeneratedAt time.Time                 `json:"generated_at"`
	Cluster     DiagnosticTriageCluster   `json:"cluster"`
	Nodes       []DiagnosticTriageNode    `json:"nodes"`
	Alerts      DiagnosticTriageAlerts    `json:"alerts"`
	Events      []DiagnosticTriageEvent   `json:"events"`
	ErrorGroups []DiagnosticTriageError   `json:"error_groups"`
	Jobs        DiagnosticTriageJobs      `json:"jobs"`
	Resources   DiagnosticTriageResources `json:"resources"`
	Degraded    bool                      `json:"degraded"`
	Notes       []string                  `json:"notes,omitempty"`
}

type DiagnosticTriageCluster struct {
	ID             uint   `json:"id"`
	Name           string `json:"name"`
	Status         string `json:"status"`
	HealthStatus   string `json:"health_status"`
	DeploymentMode string `json:"deployment_mode"`
	InfraType      string `json:"infra_type"`
	Version        string `json:"version"`
	TotalNodes     int    `json:"total_nodes"`
	OnlineNodes    int    `json:"online_nodes"`
	RunningNodes   int    `json:"running_nodes"`
}

type DiagnosticTriageNode struct {
	NodeID        uint   `json:"node_id"`
	HostID        uint   `json:"host_id"`
	HostName      string `json:"host_name"`
	HostIP        string `json:"host_ip"`
	Role          string `json:"role"`
	Status        string `json:"status"`
	IsOnline      bool   `json:"is_online"`
	ProcessPID    int    `json:"process_pid"`
	MemberCount   *int   `json:"member_count,omitempty"`
	WaitingReason string `json:"waiting_reason,omitempty"`
	Restarts      int32  `json:"restarts,omitempty"`
}

type DiagnosticTriageAlert struct {
	AlertID    string    `json:"alert_id"`
	Name       string    `json:"name"`
	Severity   string    `json:"severity"`
	Summary    string    `json:"summary"`
	Status     string    `json:"status"`
	FiringAt   time.Time `json:"firing_at"`
	LastSeenAt time.Time `json:"last_seen_at"`
}

type DiagnosticTriageAlerts struct {
	Firing int                     `json:"firing"`
	Items  []DiagnosticTriageAlert `json:"items"`
}

type DiagnosticTriageEvent struct {
	ID          uint      `json:"id"`
	NodeID      uint      `json:"node_id"`
	HostID      uint      `json:"host_id"`
	EventType   string    `json:"event_type"`
	PID         int       `json:"pid"`
	ProcessName string    `json:"process_name"`
	Role        string    `json:"role"`
	Details     string    `json:"details,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
}

type DiagnosticTriageError struct {
	ID              uint      `json:"id"`
	Title           string    `json:"title"`
	ExceptionClass  string    `json:"exception_class"`
	OccurrenceCount int64     `json:"occurrence_count"`
	LastSeenAt      time.Time `json:"last_seen_at"`
	LastHostName    string    `json:"last_host_name,omitempty"`
	LastJobID       string    `json:"last_job_id,omitempty"`
}

type DiagnosticTriageJob struct {
	ID            uint       `json:"id"`
	TaskID        uint       `json:"task_id"`
	PlatformJobID string     `json:"platform_job_id,omitempty"`
	EngineJobID   string     `json:"engine_job_id,omitempty"`
	Status        string     `json:"status"`
	ErrorMessage  string     `json:"error_message,omitempty"`
	StartedAt     *time.Time `json:"started_at,omitempty"`
	FinishedAt    *time.Time `json:"finished_at,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
}

type DiagnosticTriageJobs struct {
	Running        int                   `json:"running"`
	Failed         int                   `json:"failed"`
	RunningItems   []DiagnosticTriageJob `json:"running_items"`
	FailedItems    []DiagnosticTriageJob `json:"failed_items"`
	Available      bool                  `json:"available"`
	DegradedReason string                `json:"degraded_reason,omitempty"`
}

type DiagnosticTriageResourceSignal struct {
	Key       string     `json:"key"`
	Title     string     `json:"title"`
	Status    string     `json:"status"`
	Unit      string     `json:"unit"`
	MaxValue  float64    `json:"max_value"`
	LastValue float64    `json:"last_value"`
	Instance  string     `json:"instance"`
	LastAt    *time.Time `json:"last_at,omitempty"`
}

type DiagnosticTriageResources struct {
	PrometheusAvailable bool                             `json:"prometheus_available"`
	DegradedReason      string                           `json:"degraded_reason,omitempty"`
	Signals             []DiagnosticTriageResourceSignal `json:"signals"`
}

func (s *Service) GetClusterTriageSnapshot(ctx context.Context, clusterID uint) (*DiagnosticTriageSnapshot, error) {
	return s.GetClusterTriageSnapshotForActor(ctx, executionapp.Actor{IsAdmin: true}, clusterID)
}

func (s *Service) GetClusterTriageSnapshotForActor(ctx context.Context, actor executionapp.Actor, clusterID uint) (*DiagnosticTriageSnapshot, error) {
	if s == nil || s.clusterService == nil {
		return nil, ErrDiagnosticsRepositoryUnavailable
	}
	clusterInfo, err := s.clusterService.Get(ctx, clusterID)
	if err != nil {
		return nil, err
	}
	now := timex.Now().UTC()
	snapshot := &DiagnosticTriageSnapshot{
		GeneratedAt: now,
		Cluster: DiagnosticTriageCluster{
			ID:             clusterInfo.ID,
			Name:           clusterInfo.Name,
			Status:         string(clusterInfo.Status),
			DeploymentMode: string(clusterInfo.DeploymentMode),
			InfraType:      string(clusterInfo.InfraType),
			Version:        clusterInfo.Version,
		},
		Nodes:       []DiagnosticTriageNode{},
		Events:      []DiagnosticTriageEvent{},
		ErrorGroups: []DiagnosticTriageError{},
		Resources: DiagnosticTriageResources{
			Signals: []DiagnosticTriageResourceSignal{},
		},
	}
	status, statusErr := s.clusterService.GetStatus(ctx, clusterID)
	if statusErr != nil {
		snapshot.Degraded = true
		snapshot.Notes = append(snapshot.Notes, locale.Pick(ctx,
			"集群状态获取失败："+audit.RedactText(statusErr.Error()),
			"cluster status unavailable: "+audit.RedactText(statusErr.Error()),
		))
	} else if status != nil {
		snapshot.Cluster.HealthStatus = string(status.HealthStatus)
		snapshot.Cluster.TotalNodes = status.TotalNodes
		snapshot.Cluster.OnlineNodes = status.OnlineNodes
		snapshot.Cluster.RunningNodes = status.RunningNodes
		for _, node := range status.Nodes {
			if node == nil {
				continue
			}
			snapshot.Nodes = append(snapshot.Nodes, DiagnosticTriageNode{
				NodeID: node.NodeID, HostID: node.HostID, HostName: node.HostName, HostIP: node.HostIP,
				Role: string(node.Role), Status: string(node.Status), IsOnline: node.IsOnline,
				ProcessPID: node.ProcessPID, MemberCount: node.MemberCount, WaitingReason: node.WaitingReason, Restarts: node.Restarts,
			})
		}
	}
	snapshot.Alerts = collectTriageAlerts(ctx, s.monitoringService, clusterID, snapshot)
	snapshot.Events = collectTriageEvents(ctx, s, clusterInfo, now, snapshot)
	snapshot.ErrorGroups = collectTriageErrorGroups(ctx, s, clusterID, snapshot)
	snapshot.Jobs = collectTriageJobs(ctx, s, actor, clusterID, snapshot)
	snapshot.Resources = collectTriageResources(ctx, clusterID, now, snapshot)
	return snapshot, nil
}

func collectTriageAlerts(ctx context.Context, service alertInstanceReader, clusterID uint, snapshot *DiagnosticTriageSnapshot) DiagnosticTriageAlerts {
	result := DiagnosticTriageAlerts{Items: []DiagnosticTriageAlert{}}
	if service == nil {
		snapshot.Degraded = true
		snapshot.Notes = append(snapshot.Notes, locale.Pick(ctx, "告警服务不可用", "alert service unavailable"))
		return result
	}
	data, err := service.ListAlertInstances(ctx, &monitoringapp.AlertInstanceFilter{
		ClusterID: strconv.FormatUint(uint64(clusterID), 10),
		Status:    monitoringapp.AlertDisplayStatusFiring,
		Page:      1,
		PageSize:  5,
	})
	if err != nil {
		snapshot.Degraded = true
		snapshot.Notes = append(snapshot.Notes, locale.Pick(ctx,
			"告警列表获取失败："+audit.RedactText(err.Error()),
			"alerts unavailable: "+audit.RedactText(err.Error()),
		))
		return result
	}
	if data == nil {
		return result
	}
	result.Firing = int(data.Total)
	for _, item := range data.Alerts {
		if item == nil {
			continue
		}
		if item.Status != "" && item.Status != monitoringapp.AlertDisplayStatusFiring {
			continue
		}
		result.Items = append(result.Items, DiagnosticTriageAlert{
			AlertID:    item.AlertID,
			Name:       locale.Pick(ctx, firstNonEmptyString(item.AlertName, item.AlertNameEN), firstNonEmptyString(item.AlertNameEN, item.AlertName)),
			Severity:   string(item.Severity),
			Summary:    audit.RedactText(item.Summary),
			Status:     string(firstNonEmptyString(string(item.Status), string(item.LifecycleStatus))),
			FiringAt:   item.FiringAt,
			LastSeenAt: item.LastSeenAt,
		})
	}
	return result
}

func collectTriageEvents(ctx context.Context, service *Service, clusterInfo *cluster.Cluster, now time.Time, snapshot *DiagnosticTriageSnapshot) []DiagnosticTriageEvent {
	result := []DiagnosticTriageEvent{}
	cutoff := now.Add(-time.Hour)
	if service.monitorService == nil {
		snapshot.Degraded = true
		snapshot.Notes = append(snapshot.Notes, locale.Pick(ctx, "进程事件服务不可用", "process event service unavailable"))
	} else {
		items, err := service.monitorService.ListClusterEvents(ctx, clusterInfo.ID, 200)
		if err != nil {
			snapshot.Degraded = true
			snapshot.Notes = append(snapshot.Notes, locale.Pick(ctx,
				"进程事件获取失败："+audit.RedactText(err.Error()),
				"process events unavailable: "+audit.RedactText(err.Error()),
			))
		} else {
			for _, item := range items {
				if item == nil || item.CreatedAt.Before(cutoff) || !triageEventRelevant(item.EventType) {
					continue
				}
				result = append(result, DiagnosticTriageEvent{
					ID: item.ID, NodeID: item.NodeID, HostID: item.HostID, EventType: string(item.EventType), PID: item.PID,
					ProcessName: item.ProcessName, Role: item.Role, Details: audit.RedactText(item.Details), CreatedAt: item.CreatedAt,
				})
			}
		}
	}
	if clusterInfo != nil && clusterInfo.Capabilities().IsKubernetes && clusterInfo.Capabilities().HasRuntimePods {
		if accessor := service.k8sRuntimeAccessor(); accessor != nil {
			pods, err := accessor.ListK8sRuntimePods(ctx, clusterInfo)
			if err == nil {
				result = append(result, collectK8sTriagePodEvents(pods, now)...)
				warnings, warnErr := accessor.ListK8sWarningEvents(ctx, clusterInfo, pods)
				if warnErr == nil {
					result = append(result, collectK8sTriageWarningEvents(warnings, cutoff)...)
				}
			}
		}
	}
	sort.SliceStable(result, func(i, j int) bool {
		return result[i].CreatedAt.After(result[j].CreatedAt)
	})
	if len(result) > 15 {
		result = result[:15]
	}
	return result
}

func collectK8sTriagePodEvents(pods []*k8s.PodInfo, now time.Time) []DiagnosticTriageEvent {
	events := make([]DiagnosticTriageEvent, 0)
	for _, pod := range pods {
		if pod == nil {
			continue
		}
		if pod.LastTerminated != nil && k8sTerminationRecentlyRelevant(pod.LastTerminated, now, time.Duration(defaultInspectionLookbackMinutes)*time.Minute) && k8sTerminationAbnormal(pod.LastTerminated) {
			events = append(events, DiagnosticTriageEvent{
				EventType:   firstNonEmptyString(pod.LastTerminated.Reason, "PodTerminated"),
				ProcessName: pod.Name,
				Role:        pod.Role,
				Details:     audit.RedactText(k8sTerminationDescription("last", pod.LastTerminated)),
				CreatedAt:   pod.LastTerminated.FinishedAt,
			})
		}
	}
	return events
}

func collectK8sTriageWarningEvents(warnings []k8s.WarningEvent, cutoff time.Time) []DiagnosticTriageEvent {
	events := make([]DiagnosticTriageEvent, 0, len(warnings))
	for _, ev := range warnings {
		if !ev.LastSeenAt.IsZero() && ev.LastSeenAt.Before(cutoff) {
			continue
		}
		createdAt := ev.LastSeenAt
		if createdAt.IsZero() {
			createdAt = timex.Now().UTC()
		}
		events = append(events, DiagnosticTriageEvent{
			EventType:   firstNonEmptyString(ev.Reason, "Warning"),
			ProcessName: ev.InvolvedName,
			Role:        ev.InvolvedKind,
			Details:     audit.RedactText(ev.Message),
			CreatedAt:   createdAt,
		})
	}
	return events
}

func triageEventRelevant(eventType monitor.ProcessEventType) bool {
	switch eventType {
	case monitor.EventTypeStopped, monitor.EventTypeCrashed, monitor.EventTypeRestarted, monitor.EventTypeRestartFailed, monitor.EventTypeRestartLimitReached, monitor.EventTypeNodeOffline, monitor.EventTypeNodeRecovered, monitor.EventTypeAgentOffline, monitor.EventTypeAgentRecovered:
		return true
	default:
		return false
	}
}

func collectTriageErrorGroups(ctx context.Context, service *Service, clusterID uint, snapshot *DiagnosticTriageSnapshot) []DiagnosticTriageError {
	result := []DiagnosticTriageError{}
	if service.repo == nil || service.repo.db == nil {
		snapshot.Degraded = true
		snapshot.Notes = append(snapshot.Notes, locale.Pick(ctx, "诊断数据库不可用", "diagnostics repository unavailable"))
		return result
	}
	bursts, err := service.repo.ListRecentErrorGroupBursts(ctx, clusterID, timex.Now().UTC().Add(-24*time.Hour), 20)
	if err != nil {
		snapshot.Degraded = true
		snapshot.Notes = append(snapshot.Notes, locale.Pick(ctx,
			"错误分组获取失败："+audit.RedactText(err.Error()),
			"error groups unavailable: "+audit.RedactText(err.Error()),
		))
		return result
	}
	groups := make([]*SeatunnelErrorGroup, 0, len(bursts))
	for _, burst := range bursts {
		if burst != nil && burst.Group != nil {
			groups = append(groups, burst.Group)
		}
	}
	sort.SliceStable(groups, func(i, j int) bool {
		if groups[i].OccurrenceCount != groups[j].OccurrenceCount {
			return groups[i].OccurrenceCount > groups[j].OccurrenceCount
		}
		return groups[i].LastSeenAt.After(groups[j].LastSeenAt)
	})
	if len(groups) > 5 {
		groups = groups[:5]
	}
	displays := service.resolveDiagnosticHostDisplayBatch(ctx, hostIDsOfGroups(groups))
	for _, group := range groups {
		item := group.ToInfo(displays[group.LastHostID])
		result = append(result, DiagnosticTriageError{
			ID: item.ID, Title: audit.RedactText(item.Title), ExceptionClass: item.ExceptionClass, OccurrenceCount: item.OccurrenceCount,
			LastSeenAt: item.LastSeenAt, LastHostName: firstNonEmptyString(item.LastHostName, item.LastHostIP),
		})
	}
	return result
}

type triageJobRow struct {
	ID            uint
	TaskID        uint
	PlatformJobID string
	EngineJobID   string
	Status        string
	ErrorMessage  string
	StartedAt     *time.Time
	FinishedAt    *time.Time
	CreatedAt     time.Time
}

func collectTriageJobs(ctx context.Context, service *Service, actor executionapp.Actor, clusterID uint, snapshot *DiagnosticTriageSnapshot) DiagnosticTriageJobs {
	result := DiagnosticTriageJobs{Available: true, RunningItems: []DiagnosticTriageJob{}, FailedItems: []DiagnosticTriageJob{}}
	if service.repo == nil || service.repo.db == nil {
		result.Available = false
		result.DegradedReason = locale.Pick(ctx, "同步作业仓储不可用", "sync job repository unavailable")
		snapshot.Degraded = true
		snapshot.Notes = append(snapshot.Notes, result.DegradedReason)
		return result
	}
	if !actor.IsAdmin && actor.UserID == 0 {
		return result
	}
	activeStatuses := []string{"pending", "running", "cancel_requested", "cancelling", "doing_savepoint", "failing"}
	failedCutoff := timex.Now().Add(-24 * time.Hour)
	baseQuery := func() *gorm.DB {
		q := service.repo.db.WithContext(ctx).Table("sync_job_instances").Where("cluster_id = ?", clusterID)
		if !actor.IsAdmin && actor.UserID > 0 {
			if service.repo.db.Migrator().HasColumn("sync_job_instances", "source") {
				q = q.Where("(source = ? OR created_by = ?)", "external", actor.UserID)
			} else {
				q = q.Where("created_by = ?", actor.UserID)
			}
		}
		return q
	}

	var activeCount int64
	if err := baseQuery().Where("status IN ?", activeStatuses).Count(&activeCount).Error; err != nil {
		result.Available = false
		result.DegradedReason = locale.Pick(ctx, "同步作业查询失败："+audit.RedactText(err.Error()), "sync jobs unavailable: "+audit.RedactText(err.Error()))
		snapshot.Degraded = true
		snapshot.Notes = append(snapshot.Notes, result.DegradedReason)
		return result
	}
	var failedCount int64
	if err := baseQuery().Where("status = ? AND updated_at >= ?", "failed", failedCutoff).Count(&failedCount).Error; err != nil {
		result.Available = false
		result.DegradedReason = locale.Pick(ctx, "同步作业查询失败："+audit.RedactText(err.Error()), "sync jobs unavailable: "+audit.RedactText(err.Error()))
		snapshot.Degraded = true
		snapshot.Notes = append(snapshot.Notes, result.DegradedReason)
		return result
	}
	var runningRows []triageJobRow
	if err := baseQuery().Select("id, task_id, platform_job_id, engine_job_id, status, error_message, started_at, finished_at, created_at").
		Where("status IN ?", activeStatuses).
		Order("updated_at DESC").Limit(5).Scan(&runningRows).Error; err != nil {
		result.Available = false
		result.DegradedReason = locale.Pick(ctx, "同步作业查询失败："+audit.RedactText(err.Error()), "sync jobs unavailable: "+audit.RedactText(err.Error()))
		snapshot.Degraded = true
		snapshot.Notes = append(snapshot.Notes, result.DegradedReason)
		return result
	}
	var failedRows []triageJobRow
	if err := baseQuery().Select("id, task_id, platform_job_id, engine_job_id, status, error_message, started_at, finished_at, created_at").
		Where("status = ? AND updated_at >= ?", "failed", failedCutoff).
		Order("updated_at DESC").Limit(5).Scan(&failedRows).Error; err != nil {
		result.Available = false
		result.DegradedReason = locale.Pick(ctx, "同步作业查询失败："+audit.RedactText(err.Error()), "sync jobs unavailable: "+audit.RedactText(err.Error()))
		snapshot.Degraded = true
		snapshot.Notes = append(snapshot.Notes, result.DegradedReason)
		return result
	}
	result.Running = int(activeCount)
	result.Failed = int(failedCount)
	result.RunningItems = mapTriageJobRows(runningRows)
	result.FailedItems = mapTriageJobRows(failedRows)
	return result
}

func mapTriageJobRows(rows []triageJobRow) []DiagnosticTriageJob {
	items := make([]DiagnosticTriageJob, 0, len(rows))
	for _, row := range rows {
		items = append(items, DiagnosticTriageJob{
			ID:            row.ID,
			TaskID:        row.TaskID,
			PlatformJobID: row.PlatformJobID,
			EngineJobID:   row.EngineJobID,
			Status:        row.Status,
			ErrorMessage:  audit.RedactText(row.ErrorMessage),
			StartedAt:     row.StartedAt,
			FinishedAt:    row.FinishedAt,
			CreatedAt:     row.CreatedAt,
		})
	}
	return items
}

func collectTriageResources(ctx context.Context, clusterID uint, now time.Time, snapshot *DiagnosticTriageSnapshot) DiagnosticTriageResources {
	result := DiagnosticTriageResources{PrometheusAvailable: true, Signals: []DiagnosticTriageResourceSignal{}}
	if reason := strings.TrimSpace(promquery.UnavailableReason()); reason != "" {
		result.PrometheusAvailable = false
		result.DegradedReason = audit.RedactText(reason)
		snapshot.Degraded = true
		snapshot.Notes = append(snapshot.Notes, locale.Pick(ctx,
			"内置时序库不可用："+result.DegradedReason,
			"prometheus unavailable: "+result.DegradedReason,
		))
		return result
	}
	window := diagnosticCollectionWindow{Start: now.Add(-time.Hour), End: now, LookbackMinutes: 60}
	stepSeconds := computeDiagnosticPrometheusStepSeconds(window)
	specs := make([]diagnosticPrometheusSignalSpec, 0, 5)
	for _, spec := range buildDiagnosticPrometheusSignalSpecs(clusterID) {
		switch spec.Key {
		case "cpu_usage_high", "memory_usage_high", "old_gen_usage_high", "fd_usage_high", "gc_time_ratio_high":
			specs = append(specs, spec)
		}
	}
	type signalResult struct {
		signal DiagnosticTriageResourceSignal
		hasSig bool
		err    error
		key    string
	}
	outcomes := make([]signalResult, len(specs))
	queryCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for idx, spec := range specs {
		wg.Add(1)
		go func(i int, sp diagnosticPrometheusSignalSpec) {
			defer wg.Done()
			sig, err := queryDiagnosticPrometheusSignal(queryCtx, window, stepSeconds, sp)
			if err != nil {
				outcomes[i] = signalResult{key: sp.Key, err: err}
				return
			}
			if sig == nil || len(sig.Series) == 0 {
				return
			}
			top := sig.Series[0]
			outcomes[i] = signalResult{
				key:    sp.Key,
				hasSig: true,
				signal: DiagnosticTriageResourceSignal{
					Key:       sig.Key,
					Title:     localizeTriageResourceSignalTitle(queryCtx, sig.Key, sig.Title),
					Status:    sig.Status,
					Unit:      sig.Unit,
					MaxValue:  top.MaxValue,
					LastValue: top.LastValue,
					Instance:  top.Instance,
					LastAt:    top.LastAt,
				},
			}
		}(idx, spec)
	}
	wg.Wait()
	for _, out := range outcomes {
		if out.err != nil {
			redactedErr := audit.RedactText(out.err.Error())
			result.PrometheusAvailable = false
			if result.DegradedReason == "" {
				result.DegradedReason = redactedErr
			}
			snapshot.Degraded = true
			snapshot.Notes = append(snapshot.Notes, locale.Pick(ctx,
				fmt.Sprintf("监控指标 %s 查询失败：%s", out.key, redactedErr),
				fmt.Sprintf("prometheus signal %s unavailable: %s", out.key, redactedErr),
			))
			continue
		}
		if out.hasSig {
			result.Signals = append(result.Signals, out.signal)
		}
	}
	return result
}

func localizeTriageResourceSignalTitle(ctx context.Context, key, fallback string) string {
	switch key {
	case "cpu_usage_high":
		return locale.Pick(ctx, "主机 CPU 使用率", "Host CPU Usage")
	case "memory_usage_high":
		return locale.Pick(ctx, "主机内存使用率", "Host Memory Usage")
	case "old_gen_usage_high":
		return locale.Pick(ctx, "JVM 老年代占比", "JVM Old Gen Usage")
	case "fd_usage_high":
		return locale.Pick(ctx, "文件句柄占比", "File Descriptor Usage")
	case "gc_time_ratio_high":
		return locale.Pick(ctx, "JVM GC 耗时占比", "JVM GC Time Ratio")
	default:
		return fallback
	}
}
