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
	"strconv"
	"strings"
	"time"

	"github.com/LeonYoah/stx/internal/apps/audit"
	"github.com/LeonYoah/stx/internal/apps/cluster"
	"github.com/LeonYoah/stx/internal/apps/monitor"
	monitoringapp "github.com/LeonYoah/stx/internal/apps/monitoring"
	"github.com/LeonYoah/stx/internal/pkg/promquery"
	"github.com/LeonYoah/stx/internal/pkg/timex"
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
		snapshot.Notes = append(snapshot.Notes, "cluster status unavailable: "+statusErr.Error())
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
	snapshot.Events = collectTriageEvents(ctx, s.monitorService, clusterID, now, snapshot)
	snapshot.ErrorGroups = collectTriageErrorGroups(ctx, s, clusterID, snapshot)
	snapshot.Jobs = collectTriageJobs(ctx, s, clusterID, snapshot)
	snapshot.Resources = collectTriageResources(ctx, clusterID, now, snapshot)
	return snapshot, nil
}

func collectTriageAlerts(ctx context.Context, service alertInstanceReader, clusterID uint, snapshot *DiagnosticTriageSnapshot) DiagnosticTriageAlerts {
	result := DiagnosticTriageAlerts{Items: []DiagnosticTriageAlert{}}
	if service == nil {
		snapshot.Degraded = true
		snapshot.Notes = append(snapshot.Notes, "alert service unavailable")
		return result
	}
	data, err := service.ListAlertInstances(ctx, &monitoringapp.AlertInstanceFilter{
		ClusterID:       strconv.FormatUint(uint64(clusterID), 10),
		LifecycleStatus: monitoringapp.AlertLifecycleStatusFiring,
		Page:            1,
		PageSize:        5,
	})
	if err != nil {
		snapshot.Degraded = true
		snapshot.Notes = append(snapshot.Notes, "alerts unavailable: "+err.Error())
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
		result.Items = append(result.Items, DiagnosticTriageAlert{
			AlertID: item.AlertID, Name: firstNonEmptyString(item.AlertNameEN, item.AlertName), Severity: string(item.Severity),
			Summary: audit.RedactText(item.Summary), Status: string(item.LifecycleStatus), FiringAt: item.FiringAt, LastSeenAt: item.LastSeenAt,
		})
	}
	return result
}

func collectTriageEvents(ctx context.Context, service processEventReader, clusterID uint, now time.Time, snapshot *DiagnosticTriageSnapshot) []DiagnosticTriageEvent {
	result := []DiagnosticTriageEvent{}
	if service == nil {
		snapshot.Degraded = true
		snapshot.Notes = append(snapshot.Notes, "process event service unavailable")
		return result
	}
	items, err := service.ListClusterEvents(ctx, clusterID, 50)
	if err != nil {
		snapshot.Degraded = true
		snapshot.Notes = append(snapshot.Notes, "process events unavailable: "+err.Error())
		return result
	}
	cutoff := now.Add(-time.Hour)
	for _, item := range items {
		if item == nil || item.CreatedAt.Before(cutoff) || !triageEventRelevant(item.EventType) {
			continue
		}
		result = append(result, DiagnosticTriageEvent{
			ID: item.ID, NodeID: item.NodeID, HostID: item.HostID, EventType: string(item.EventType), PID: item.PID,
			ProcessName: item.ProcessName, Role: item.Role, Details: audit.RedactText(item.Details), CreatedAt: item.CreatedAt,
		})
		if len(result) >= 10 {
			break
		}
	}
	return result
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
	if service.repo == nil {
		snapshot.Degraded = true
		snapshot.Notes = append(snapshot.Notes, "diagnostics repository unavailable")
		return result
	}
	if service.repo.db == nil {
		snapshot.Degraded = true
		snapshot.Notes = append(snapshot.Notes, "diagnostics database unavailable")
		return result
	}
	eventQuery := service.repo.db.WithContext(ctx).Model(&SeatunnelErrorEvent{}).Select("distinct error_group_id").Where("cluster_id = ?", clusterID)
	var groups []*SeatunnelErrorGroup
	if err := service.repo.db.WithContext(ctx).Model(&SeatunnelErrorGroup{}).
		Where("id IN (?)", eventQuery).
		Omit("normalized_text", "sample_evidence").
		Order("occurrence_count DESC, last_seen_at DESC").Limit(5).Find(&groups).Error; err != nil {
		snapshot.Degraded = true
		snapshot.Notes = append(snapshot.Notes, "error groups unavailable: "+err.Error())
		return result
	}
	displays := service.resolveDiagnosticHostDisplayBatch(ctx, hostIDsOfGroups(groups))
	for _, group := range groups {
		if group == nil {
			continue
		}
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

func collectTriageJobs(ctx context.Context, service *Service, clusterID uint, snapshot *DiagnosticTriageSnapshot) DiagnosticTriageJobs {
	result := DiagnosticTriageJobs{Available: true, RunningItems: []DiagnosticTriageJob{}, FailedItems: []DiagnosticTriageJob{}}
	if service.repo == nil || service.repo.db == nil {
		result.Available = false
		result.DegradedReason = "sync job repository unavailable"
		snapshot.Degraded = true
		snapshot.Notes = append(snapshot.Notes, result.DegradedReason)
		return result
	}
	activeStatuses := []string{"pending", "running", "cancel_requested", "cancelling", "doing_savepoint", "failing"}
	failedCutoff := timex.Now().Add(-24 * time.Hour)
	var rows []triageJobRow
	err := service.repo.db.WithContext(ctx).Table("sync_job_instances").
		Select("id, task_id, platform_job_id, engine_job_id, status, error_message, started_at, finished_at, created_at").
		Where("cluster_id = ?", clusterID).
		Where("status IN ? OR (status = ? AND updated_at >= ?)", activeStatuses, "failed", failedCutoff).
		Order("updated_at DESC").Limit(10).Scan(&rows).Error
	if err != nil {
		result.Available = false
		result.DegradedReason = "sync jobs unavailable: " + err.Error()
		snapshot.Degraded = true
		snapshot.Notes = append(snapshot.Notes, result.DegradedReason)
		return result
	}
	var activeCount int64
	if err := service.repo.db.WithContext(ctx).Table("sync_job_instances").
		Where("cluster_id = ?", clusterID).
		Where("status IN ?", activeStatuses).
		Count(&activeCount).Error; err != nil {
		result.Available = false
		result.DegradedReason = "sync jobs unavailable: " + err.Error()
		snapshot.Degraded = true
		snapshot.Notes = append(snapshot.Notes, result.DegradedReason)
		return result
	}
	var failedCount int64
	if err := service.repo.db.WithContext(ctx).Table("sync_job_instances").
		Where("cluster_id = ?", clusterID).
		Where("status = ? AND updated_at >= ?", "failed", failedCutoff).
		Count(&failedCount).Error; err != nil {
		result.Available = false
		result.DegradedReason = "sync jobs unavailable: " + err.Error()
		snapshot.Degraded = true
		snapshot.Notes = append(snapshot.Notes, result.DegradedReason)
		return result
	}
	result.Running = int(activeCount)
	result.Failed = int(failedCount)
	for _, row := range rows {
		item := DiagnosticTriageJob{
			ID: row.ID, TaskID: row.TaskID, PlatformJobID: row.PlatformJobID, EngineJobID: row.EngineJobID,
			Status: row.Status, ErrorMessage: audit.RedactText(row.ErrorMessage), StartedAt: row.StartedAt, FinishedAt: row.FinishedAt, CreatedAt: row.CreatedAt,
		}
		if row.Status == "failed" {
			if len(result.FailedItems) < 5 {
				result.FailedItems = append(result.FailedItems, item)
			}
		} else if len(result.RunningItems) < 5 {
			result.RunningItems = append(result.RunningItems, item)
		}
	}
	return result
}

func collectTriageResources(ctx context.Context, clusterID uint, now time.Time, snapshot *DiagnosticTriageSnapshot) DiagnosticTriageResources {
	result := DiagnosticTriageResources{PrometheusAvailable: true, Signals: []DiagnosticTriageResourceSignal{}}
	if reason := strings.TrimSpace(promquery.UnavailableReason()); reason != "" {
		result.PrometheusAvailable = false
		result.DegradedReason = reason
		snapshot.Degraded = true
		snapshot.Notes = append(snapshot.Notes, "prometheus unavailable: "+reason)
		return result
	}
	window := diagnosticCollectionWindow{Start: now.Add(-time.Hour), End: now, LookbackMinutes: 60}
	stepSeconds := computeDiagnosticPrometheusStepSeconds(window)
	for _, spec := range buildDiagnosticPrometheusSignalSpecs(clusterID) {
		if spec.Key != "cpu_usage_high" && spec.Key != "memory_usage_high" && spec.Key != "old_gen_usage_high" && spec.Key != "fd_usage_high" && spec.Key != "gc_time_ratio_high" {
			continue
		}
		signal, err := queryDiagnosticPrometheusSignal(ctx, window, stepSeconds, spec)
		if err != nil {
			result.PrometheusAvailable = false
			result.DegradedReason = err.Error()
			snapshot.Degraded = true
			snapshot.Notes = append(snapshot.Notes, fmt.Sprintf("prometheus signal %s unavailable: %v", spec.Key, err))
			continue
		}
		if len(signal.Series) == 0 {
			continue
		}
		top := signal.Series[0]
		result.Signals = append(result.Signals, DiagnosticTriageResourceSignal{
			Key: signal.Key, Title: signal.Title, Status: signal.Status, Unit: signal.Unit,
			MaxValue: top.MaxValue, LastValue: top.LastValue, Instance: top.Instance, LastAt: top.LastAt,
		})
	}
	if len(result.Signals) == 0 && result.DegradedReason == "" {
		result.PrometheusAvailable = false
		result.DegradedReason = "no recent host or JVM samples"
		snapshot.Degraded = true
		snapshot.Notes = append(snapshot.Notes, "prometheus returned no recent host or JVM samples")
	}
	return result
}

func triageClusterRef(clusterInfo *cluster.Cluster) string {
	if clusterInfo == nil {
		return ""
	}
	return fmt.Sprintf("%d:%s", clusterInfo.ID, clusterInfo.Name)
}
