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
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/LeonYoah/stx/internal/apps/audit"
	"github.com/LeonYoah/stx/internal/apps/cluster"
	appconfig "github.com/LeonYoah/stx/internal/apps/config"
	executionapp "github.com/LeonYoah/stx/internal/apps/execution"
	"github.com/LeonYoah/stx/internal/apps/monitor"
	monitoringapp "github.com/LeonYoah/stx/internal/apps/monitoring"
	"github.com/LeonYoah/stx/internal/db"
	"github.com/LeonYoah/stx/internal/logger"
	"github.com/LeonYoah/stx/internal/pkg/infra"
	"github.com/LeonYoah/stx/internal/pkg/k8s"
	"github.com/LeonYoah/stx/internal/pkg/timex"
)

const (
	maxErrorMessageLength  = 2048
	maxErrorEvidenceLength = 8192
)

type clusterReader interface {
	List(ctx context.Context, filter *cluster.ClusterFilter) ([]*cluster.Cluster, int64, error)
	Get(ctx context.Context, id uint) (*cluster.Cluster, error)
	GetStatus(ctx context.Context, clusterID uint) (*cluster.ClusterStatusInfo, error)
}

type processEventReader interface {
	ListClusterEvents(ctx context.Context, clusterID uint, limit int) ([]*monitor.ProcessEvent, error)
}

type alertInstanceReader interface {
	ListAlertInstances(ctx context.Context, filter *monitoringapp.AlertInstanceFilter) (*monitoringapp.AlertInstanceListData, error)
}

type batchHostReader interface {
	GetHostsByIDs(ctx context.Context, ids []uint) (map[uint]*cluster.HostInfo, error)
}

type batchClusterReader interface {
	GetByIDs(ctx context.Context, ids []uint) (map[uint]*cluster.Cluster, error)
}

type hostReader interface {
	GetHostByID(ctx context.Context, id uint) (*cluster.HostInfo, error)
}

type diagnosticAgentCommandSender interface {
	SendCommand(ctx context.Context, agentID string, commandType string, params map[string]string) (bool, string, error)
}

type Service struct {
	repo                       *Repository
	defaultRetentionDays       func(context.Context) (int, error)
	configRepo                 *appconfig.Repository
	clusterService             clusterReader
	hostService                hostReader
	monitorService             processEventReader
	monitoringService          alertInstanceReader
	agentSender                diagnosticAgentCommandSender
	k8sAccessor                cluster.K8sRuntimeAccessor
	auditRepo                  *audit.Repository
	executionService           *executionapp.Service
	taskEvents                 *diagnosticTaskEventHub
	taskEventsOnce             sync.Once
	autoPolicyRuntime          sync.Once
	policyChecker              *AutoPolicyChecker
	troubleshooting            *TroubleshootingService
	inspectionCleanupLastSweep time.Time
}

func (s *Service) SetAuditRepository(repo *audit.Repository) {
	if s == nil {
		return
	}
	s.auditRepo = repo
}

func (s *Service) SetExecutionService(service *executionapp.Service) {
	if s == nil {
		return
	}
	s.executionService = service
}

func (s *Service) SetK8sClientManager(manager *k8s.ClientManager) {
	if s == nil || manager == nil {
		return
	}
	if s.k8sAccessor == nil {
		s.k8sAccessor = newK8sManagerRuntimeAccessor(manager, s.clusterService)
		return
	}
	if _, ok := s.k8sAccessor.(k8sPodCommandExecutor); !ok {
		s.k8sAccessor = newK8sManagerRuntimeAccessor(manager, s.clusterService)
	}
}

func (s *Service) SetK8sRuntimeAccessor(accessor cluster.K8sRuntimeAccessor) {
	if s == nil {
		return
	}
	s.k8sAccessor = accessor
}

func (s *Service) k8sRuntimeAccessor() cluster.K8sRuntimeAccessor {
	if s == nil {
		return nil
	}
	if s.k8sAccessor != nil {
		return s.k8sAccessor
	}
	if accessor, ok := s.clusterService.(cluster.K8sRuntimeAccessor); ok {
		return accessor
	}
	return nil
}

func (s *Service) ListLogCursorsByAgent(ctx context.Context, agentID string) ([]*SeatunnelLogCursor, error) {
	if s == nil || s.repo == nil {
		return nil, ErrDiagnosticsRepositoryUnavailable
	}
	agentID = strings.TrimSpace(agentID)
	if agentID == "" {
		return []*SeatunnelLogCursor{}, nil
	}
	return s.repo.ListLogCursorsByAgent(ctx, agentID)
}

func NewService(clusterService *cluster.Service, monitorService *monitor.Service, monitoringService *monitoringapp.Service) *Service {
	var repo *Repository
	var configRepo *appconfig.Repository
	if db.IsDatabaseInitialized() {
		database := db.GetDB(context.Background())
		repo = NewRepository(database)
		configRepo = appconfig.NewRepository(database)
	}
	return newDiagnosticsService(repo, configRepo, clusterService, monitorService, monitoringService)
}

func NewServiceWithRepository(repo *Repository, clusterService clusterReader, monitorService processEventReader, monitoringService alertInstanceReader) *Service {
	var configRepo *appconfig.Repository
	if db.IsDatabaseInitialized() {
		configRepo = appconfig.NewRepository(db.GetDB(context.Background()))
	}
	return newDiagnosticsService(repo, configRepo, clusterService, monitorService, monitoringService)
}

func newDiagnosticsService(repo *Repository, configRepo *appconfig.Repository, clusterService clusterReader, monitorService processEventReader, monitoringService alertInstanceReader) *Service {
	svc := &Service{
		repo:              repo,
		configRepo:        configRepo,
		clusterService:    clusterService,
		monitorService:    monitorService,
		monitoringService: monitoringService,
		taskEvents:        newDiagnosticTaskEventHub(),
	}
	if accessor, ok := clusterService.(cluster.K8sRuntimeAccessor); ok {
		svc.k8sAccessor = accessor
	}
	if repo != nil {
		svc.policyChecker = NewAutoPolicyChecker(repo, svc)
		if repo.db != nil {
			svc.troubleshooting = NewTroubleshootingService(NewTroubleshootingRepository(repo.db))
		}
	}
	return svc
}

func (s *Service) SetHostReader(reader hostReader) {
	if s == nil {
		return
	}
	s.hostService = reader
}

func (s *Service) SetAgentCommandSender(sender diagnosticAgentCommandSender) {
	if s == nil {
		return
	}
	s.agentSender = sender
}

func (s *Service) GetWorkspaceBootstrap(ctx context.Context, req *WorkspaceBootstrapRequest) (*WorkspaceBootstrapData, error) {
	result := &WorkspaceBootstrapData{
		GeneratedAt: timex.Now(),
		DefaultTab:  WorkspaceTabErrors,
		Tabs: []*WorkspaceTab{
			{
				Key:         WorkspaceTabErrors,
				Label:       bilingualText("错误中心", "Error Center"),
				Description: bilingualText("追踪结构化 Seatunnel ERROR 分组及其关联上下文。", "Track structured Seatunnel ERROR groups and related context."),
			},
			{
				Key:         WorkspaceTabInspections,
				Label:       bilingualText("巡检中心", "Inspections"),
				Description: bilingualText("基于受管运行时信号发起并查看集群巡检。", "Run and review cluster inspections based on managed runtime signals."),
			},
			{
				Key:         WorkspaceTabMemories,
				Label:       bilingualText("排障经验库", "Troubleshooting Memories"),
				Description: bilingualText("沉淀并复用集群与任务排障经验、解决方案与根因记录。", "Accumulate and reuse troubleshooting solutions, root causes, and prevention notes."),
			},
		},
		ClusterOptions: make([]*ClusterOption, 0),
		Boundaries: []*WorkspaceBoundary{
			{
				Key:         "errors",
				Title:       bilingualText("错误证据", "Error Evidence"),
				Description: bilingualText("诊断中心负责维护 Seatunnel ERROR 证据，并关联集群 / 告警上下文。", "Diagnostics owns Seatunnel ERROR evidence and links to cluster / alert context."),
			},
			{
				Key:         "inspection",
				Title:       bilingualText("巡检信号", "Inspection Signals"),
				Description: bilingualText("诊断中心消费监控、进程事件与告警信号用于巡检。", "Diagnostics consumes monitoring, process events, and alert signals for inspections."),
			},
		},
	}

	if req == nil {
		req = &WorkspaceBootstrapRequest{}
	}
	envFilter := strings.TrimSpace(req.Environment)
	seenClusterOptions := make(map[uint]struct{})
	if s.clusterService != nil {
		clusters, _, err := s.clusterService.List(ctx, &cluster.ClusterFilter{Page: 1, PageSize: 1000})
		if err != nil {
			return nil, err
		}
		for _, item := range clusters {
			if item == nil {
				continue
			}
			if !matchesEnvironmentFilter(item.Environment, envFilter) {
				continue
			}
			result.ClusterOptions = append(result.ClusterOptions, buildDiagnosticClusterOption(item))
			seenClusterOptions[item.ID] = struct{}{}
		}
	}

	contextInfo := &WorkspaceContext{
		Source:  strings.TrimSpace(req.Source),
		AlertID: strings.TrimSpace(req.AlertID),
	}
	if req.ClusterID != nil {
		contextInfo.ClusterID = req.ClusterID
		if s.clusterService != nil {
			clusterInfo, err := s.clusterService.Get(ctx, *req.ClusterID)
			if err != nil {
				return nil, err
			}
			contextInfo.ClusterName = clusterInfo.Name
			if _, exists := seenClusterOptions[clusterInfo.ID]; !exists && matchesEnvironmentFilter(clusterInfo.Environment, envFilter) {
				result.ClusterOptions = append(result.ClusterOptions, buildDiagnosticClusterOption(clusterInfo))
			}
		}
	}
	if contextInfo.ClusterID != nil || contextInfo.Source != "" || contextInfo.AlertID != "" {
		result.EntryContext = contextInfo
	}
	return result, nil
}

func buildDiagnosticClusterOption(item *cluster.Cluster) *ClusterOption {
	if item == nil {
		return nil
	}
	return &ClusterOption{
		ClusterID:          item.ID,
		ClusterName:        item.Name,
		Environment:        normalizeClusterEnvironment(item.Environment),
		InfraType:          infra.Effective(item.InfraType),
		SupportedResources: supportedDiagnosticResourcesForCluster(item),
	}
}

func supportedDiagnosticResourcesForCluster(item *cluster.Cluster) []DiagnosticResourceCode {
	if item == nil {
		return []DiagnosticResourceCode{}
	}
	caps := item.Capabilities()
	resources := make([]DiagnosticResourceCode, 0, len(diagnosticResourceDefinitions))
	for _, def := range diagnosticResourceDefinitions {
		switch def.Code {
		case DiagnosticResourceErrorContext,
			DiagnosticResourceProcessEvents,
			DiagnosticResourceAlertSnapshot:
			resources = append(resources, def.Code)
		case DiagnosticResourceConfig:
			if caps.SupportsConfigMapSnapshot || caps.HasPersistentNodes {
				resources = append(resources, def.Code)
			}
		case DiagnosticResourceLogSample:
			if caps.HasRuntimePods || (!caps.IsKubernetes && caps.HasPersistentNodes) {
				resources = append(resources, def.Code)
			}
		case DiagnosticResourceThreadCPU, DiagnosticResourceGCStat, DiagnosticResourceVMInfo:
			if caps.SupportsAgentMonitorConfig || caps.HasRuntimePods {
				resources = append(resources, def.Code)
			}
		case DiagnosticResourceThreadDump, DiagnosticResourceJVMDump:
			if caps.SupportsAgentMonitorConfig {
				resources = append(resources, def.Code)
			}
		}
	}
	return resources
}

func (s *Service) IngestSeatunnelError(ctx context.Context, req *IngestSeatunnelErrorRequest) error {
	if s == nil || s.repo == nil {
		return ErrDiagnosticsRepositoryUnavailable
	}
	if req == nil {
		return ErrInvalidSeatunnelErrorRequest
	}

	req.PodName = strings.TrimSpace(req.PodName)
	req.AgentID = strings.TrimSpace(req.AgentID)
	req.Role = strings.TrimSpace(req.Role)
	req.InstallDir = strings.TrimSpace(req.InstallDir)
	req.SourceFile = strings.TrimSpace(req.SourceFile)
	req.SourceKind = strings.TrimSpace(req.SourceKind)
	req.JobID = strings.TrimSpace(req.JobID)
	if req.PodName != "" {
		if req.AgentID == "" {
			req.AgentID = k8sPodErrorAgentID(req.PodName)
		}
		if req.InstallDir == "" {
			req.InstallDir = k8sErrorDefaultInstallDir
		}
		if req.Role == "" {
			req.Role = "pod"
		}
		if req.SourceFile == "" {
			req.SourceFile = k8sPodErrorSourceFile("", req.PodName)
		}
		if req.SourceKind == "" {
			req.SourceKind = k8sErrorDefaultSourceKind
		}
	} else if req.AgentID == "" || req.InstallDir == "" || req.Role == "" || req.SourceFile == "" {
		return fmt.Errorf("%w: missing agent/install_dir/role/source_file", ErrInvalidSeatunnelErrorRequest)
	}

	req.Message = truncateString(strings.TrimSpace(req.Message), maxErrorMessageLength)
	req.Evidence = truncateString(strings.TrimSpace(req.Evidence), maxErrorEvidenceLength)
	if req.OccurredAt.IsZero() {
		req.OccurredAt = time.Now()
	}
	req.OccurredAt = req.OccurredAt.UTC()
	if req.CursorEnd < req.CursorStart {
		req.CursorEnd = req.CursorStart
	}

	fingerprint, normalized, exceptionClass, title := BuildErrorFingerprint(req.Message, req.Evidence)
	txErr := s.repo.Transaction(ctx, func(tx *Repository) error {
		cursor, err := tx.GetLogCursor(ctx, req.AgentID, req.InstallDir, req.Role, req.SourceFile)
		if err != nil && !errors.Is(err, ErrSeatunnelLogCursorNotFound) {
			return err
		}
		if cursor != nil && req.CursorEnd > 0 && req.CursorEnd <= cursor.CursorOffset {
			if req.CursorEnd < cursor.CursorOffset {
				cursor.CursorOffset = 0
			} else {
				return nil
			}
		}

		cursorOffset := req.CursorEnd
		if cursorOffset <= 0 {
			cursorOffset = req.CursorStart
		}
		if fingerprint == "" {
			return tx.UpsertLogCursor(ctx, &SeatunnelLogCursor{
				AgentID:        req.AgentID,
				HostID:         req.HostID,
				ClusterID:      req.ClusterID,
				NodeID:         req.NodeID,
				InstallDir:     req.InstallDir,
				Role:           req.Role,
				SourceFile:     req.SourceFile,
				CursorOffset:   cursorOffset,
				LastOccurredAt: &req.OccurredAt,
			})
		}

		group, err := tx.UpsertErrorGroupOccurrence(ctx, &SeatunnelErrorGroup{
			Fingerprint:        fingerprint,
			FingerprintVersion: DefaultFingerprintVersion,
			Title:              title,
			ExceptionClass:     exceptionClass,
			NormalizedText:     normalized,
			SampleMessage:      req.Message,
			SampleEvidence:     req.Evidence,
			OccurrenceCount:    1,
			FirstSeenAt:        req.OccurredAt,
			LastSeenAt:         req.OccurredAt,
			LastClusterID:      req.ClusterID,
			LastNodeID:         req.NodeID,
			LastHostID:         req.HostID,
		})
		if err != nil {
			return err
		}

		event := &SeatunnelErrorEvent{
			ErrorGroupID:   group.ID,
			Fingerprint:    fingerprint,
			ClusterID:      req.ClusterID,
			NodeID:         req.NodeID,
			HostID:         req.HostID,
			AgentID:        req.AgentID,
			Role:           req.Role,
			InstallDir:     req.InstallDir,
			SourceFile:     req.SourceFile,
			SourceKind:     req.SourceKind,
			JobID:          req.JobID,
			OccurredAt:     req.OccurredAt,
			Message:        req.Message,
			ExceptionClass: exceptionClass,
			NormalizedText: normalized,
			Evidence:       req.Evidence,
			CursorStart:    req.CursorStart,
			CursorEnd:      req.CursorEnd,
		}
		if err := tx.CreateErrorEvent(ctx, event); err != nil {
			return err
		}

		return tx.UpsertLogCursor(ctx, &SeatunnelLogCursor{
			AgentID:        req.AgentID,
			HostID:         req.HostID,
			ClusterID:      req.ClusterID,
			NodeID:         req.NodeID,
			InstallDir:     req.InstallDir,
			Role:           req.Role,
			SourceFile:     req.SourceFile,
			CursorOffset:   cursorOffset,
			LastOccurredAt: &req.OccurredAt,
		})
	})
	if txErr != nil {
		return txErr
	}

	if s.policyChecker != nil && s.clusterService != nil && req.ClusterID > 0 {
		clusterID := req.ClusterID
		ec := exceptionClass
		msg := req.Message
		occurredAt := req.OccurredAt
		go func() {
			bgCtx := context.Background()
			if err := s.policyChecker.CheckJavaErrorTrigger(bgCtx, clusterID, ec, msg); err != nil {
				logger.WarnF(bgCtx, "[DiagnosticsAutoPolicy] auto-policy check failed: cluster_id=%d err=%v", clusterID, err)
			}
			if err := s.policyChecker.CheckErrorSpikePolicies(bgCtx, clusterID, occurredAt); err != nil {
				logger.WarnF(bgCtx, "[DiagnosticsAutoPolicy] error-spike check failed: cluster_id=%d err=%v", clusterID, err)
			}
		}()
	}

	return nil
}

func truncateString(value string, limit int) string {
	if limit <= 0 || len(value) <= limit {
		return value
	}
	return value[:limit]
}

func (s *Service) ListSeatunnelErrorGroups(ctx context.Context, filter *SeatunnelErrorGroupFilter) (*SeatunnelErrorGroupsData, error) {
	if s == nil || s.repo == nil {
		return nil, ErrDiagnosticsRepositoryUnavailable
	}
	if filter == nil {
		filter = &SeatunnelErrorGroupFilter{}
	} else {
		clone := *filter
		filter = &clone
	}
	page, pageSize := normalizePagination(filter.Page, filter.PageSize)
	if filter.Environment != "" {
		clusterIDs, err := s.resolveClusterIDsForEnvironment(ctx, filter.Environment)
		if err != nil {
			return nil, err
		}
		if len(clusterIDs) == 0 || (filter.ClusterID > 0 && !uintSliceContains(clusterIDs, filter.ClusterID)) {
			return &SeatunnelErrorGroupsData{Items: []*SeatunnelErrorGroupInfo{}, Total: 0, Page: page, PageSize: pageSize}, nil
		}
		filter.ClusterIDs = clusterIDs
	}
	groups, total, err := s.repo.ListErrorGroups(ctx, filter)
	if err != nil {
		return nil, err
	}
	items := make([]*SeatunnelErrorGroupInfo, 0, len(groups))
	displays := s.resolveDiagnosticHostDisplayBatch(ctx, hostIDsOfGroups(groups))
	clusterEnvs := s.resolveClusterEnvironmentsMap(ctx, clusterIDsOfGroups(groups))
	for _, group := range groups {
		if group == nil {
			continue
		}
		info := group.ToInfo(displays[group.LastHostID])
		if info != nil {
			info.ClusterEnvironment = clusterEnvs[group.LastClusterID]
		}
		items = append(items, info)
	}
	return &SeatunnelErrorGroupsData{Items: items, Total: total, Page: page, PageSize: pageSize}, nil
}

func (s *Service) ListSeatunnelErrorEvents(ctx context.Context, filter *SeatunnelErrorEventFilter) (*SeatunnelErrorEventsData, error) {
	if s == nil || s.repo == nil {
		return nil, ErrDiagnosticsRepositoryUnavailable
	}
	if filter == nil {
		filter = &SeatunnelErrorEventFilter{}
	} else {
		clone := *filter
		filter = &clone
	}
	page, pageSize := normalizePagination(filter.Page, filter.PageSize)
	if filter.Environment != "" {
		clusterIDs, err := s.resolveClusterIDsForEnvironment(ctx, filter.Environment)
		if err != nil {
			return nil, err
		}
		if len(clusterIDs) == 0 || (filter.ClusterID > 0 && !uintSliceContains(clusterIDs, filter.ClusterID)) {
			return &SeatunnelErrorEventsData{Items: []*SeatunnelErrorEventInfo{}, Total: 0, Page: page, PageSize: pageSize}, nil
		}
		filter.ClusterIDs = clusterIDs
	}
	events, total, err := s.repo.ListErrorEvents(ctx, filter)
	if err != nil {
		return nil, err
	}
	items := make([]*SeatunnelErrorEventInfo, 0, len(events))
	displays := s.resolveDiagnosticHostDisplayBatch(ctx, hostIDsOfEvents(events))
	clusterEnvs := s.resolveClusterEnvironmentsMap(ctx, clusterIDsOfEvents(events))
	for _, event := range events {
		if event == nil {
			continue
		}
		info := event.ToInfo(displays[event.HostID])
		if info != nil {
			info.ClusterEnvironment = clusterEnvs[event.ClusterID]
		}
		items = append(items, info)
	}
	return &SeatunnelErrorEventsData{Items: items, Total: total, Page: page, PageSize: pageSize}, nil
}

func (s *Service) GetSeatunnelErrorGroupDetail(ctx context.Context, filter *SeatunnelErrorEventFilter, eventLimit int) (*SeatunnelErrorGroupDetailData, error) {
	if s == nil || s.repo == nil {
		return nil, ErrDiagnosticsRepositoryUnavailable
	}
	if filter == nil || filter.ErrorGroupID == 0 {
		return nil, ErrInvalidSeatunnelErrorRequest
	}
	clone := *filter
	filter = &clone
	if filter.Environment != "" {
		clusterIDs, err := s.resolveClusterIDsForEnvironment(ctx, filter.Environment)
		if err != nil {
			return nil, err
		}
		if filter.ClusterID > 0 && !uintSliceContains(clusterIDs, filter.ClusterID) {
			clusterIDs = []uint{}
		}
		filter.ClusterIDs = clusterIDs
	}
	group, err := s.repo.GetErrorGroupByID(ctx, filter.ErrorGroupID)
	if err != nil {
		return nil, err
	}
	events, err := s.repo.ListEventsByGroupID(ctx, filter, eventLimit)
	if err != nil {
		return nil, err
	}
	hostIDs := make([]uint, 0, len(events)+1)
	clusterIDs := make([]uint, 0, len(events)+1)
	if group != nil && group.LastHostID > 0 {
		hostIDs = append(hostIDs, group.LastHostID)
	}
	if group != nil && group.LastClusterID > 0 {
		clusterIDs = append(clusterIDs, group.LastClusterID)
	}
	for _, event := range events {
		if event != nil && event.HostID > 0 {
			hostIDs = append(hostIDs, event.HostID)
		}
		if event != nil && event.ClusterID > 0 {
			clusterIDs = append(clusterIDs, event.ClusterID)
		}
	}
	hostDisplays := s.resolveDiagnosticHostDisplayMap(ctx, hostIDs)
	clusterEnvs := s.resolveClusterEnvironmentsMap(ctx, clusterIDs)
	items := make([]*SeatunnelErrorEventInfo, 0, len(events))
	for _, event := range events {
		if event == nil {
			continue
		}
		info := event.ToInfo(hostDisplays[event.HostID])
		if info != nil {
			info.ClusterEnvironment = clusterEnvs[event.ClusterID]
		}
		items = append(items, info)
	}
	var groupInfo *SeatunnelErrorGroupInfo
	if group != nil {
		groupInfo = group.ToInfo(hostDisplays[group.LastHostID])
	}
	if groupInfo != nil && len(events) > 0 {
		latestEvent := events[0]
		groupInfo.LastClusterID = latestEvent.ClusterID
		groupInfo.LastNodeID = latestEvent.NodeID
		groupInfo.LastHostID = latestEvent.HostID
		groupInfo.LastSeenAt = latestEvent.OccurredAt
		if display := hostDisplays[latestEvent.HostID]; display != nil {
			groupInfo.LastHostName = display.HostName
			groupInfo.LastHostIP = display.HostIP
		}
	}
	if groupInfo != nil {
		groupInfo.ClusterEnvironment = clusterEnvs[groupInfo.LastClusterID]
	}
	return &SeatunnelErrorGroupDetailData{Group: groupInfo, Events: items}, nil
}

func (s *Service) resolveDiagnosticHostDisplayMap(ctx context.Context, hostIDs []uint) map[uint]*DiagnosticHostDisplayContext {
	out := make(map[uint]*DiagnosticHostDisplayContext)
	if s == nil || s.hostService == nil || len(hostIDs) == 0 {
		return out
	}
	if batch, ok := s.hostService.(batchHostReader); ok {
		hosts, err := batch.GetHostsByIDs(ctx, hostIDs)
		if err == nil {
			for id, hostInfo := range hosts {
				if hostInfo == nil {
					continue
				}
				out[id] = &DiagnosticHostDisplayContext{
					HostName: strings.TrimSpace(hostInfo.Name),
					HostIP:   strings.TrimSpace(hostInfo.IPAddress),
				}
			}
			return out
		}
	}
	for _, id := range hostIDs {
		if id == 0 {
			continue
		}
		if _, seen := out[id]; seen {
			continue
		}
		out[id] = s.resolveDiagnosticHostDisplayContext(ctx, id)
	}
	return out
}

func (s *Service) resolveClusterNamesMap(ctx context.Context, clusterIDs []uint) map[uint]string {
	meta := s.resolveClusterMetaMap(ctx, clusterIDs)
	out := make(map[uint]string, len(meta))
	for id, item := range meta {
		out[id] = item.Name
	}
	return out
}

func (s *Service) buildSeatunnelErrorGroupInfo(ctx context.Context, group *SeatunnelErrorGroup) *SeatunnelErrorGroupInfo {
	if group == nil {
		return nil
	}
	return group.ToInfo(s.resolveDiagnosticHostDisplayContext(ctx, group.LastHostID))
}

func (s *Service) buildSeatunnelErrorEventInfo(ctx context.Context, event *SeatunnelErrorEvent) *SeatunnelErrorEventInfo {
	if event == nil {
		return nil
	}
	return event.ToInfo(s.resolveDiagnosticHostDisplayContext(ctx, event.HostID))
}

func hostIDsOfGroups(groups []*SeatunnelErrorGroup) []uint {
	seen := map[uint]struct{}{}
	ids := make([]uint, 0, len(groups))
	for _, g := range groups {
		if g != nil && g.LastHostID != 0 {
			if _, ok := seen[g.LastHostID]; !ok {
				seen[g.LastHostID] = struct{}{}
				ids = append(ids, g.LastHostID)
			}
		}
	}
	return ids
}

func hostIDsOfEvents(events []*SeatunnelErrorEvent) []uint {
	seen := map[uint]struct{}{}
	ids := make([]uint, 0, len(events))
	for _, e := range events {
		if e != nil && e.HostID != 0 {
			if _, ok := seen[e.HostID]; !ok {
				seen[e.HostID] = struct{}{}
				ids = append(ids, e.HostID)
			}
		}
	}
	return ids
}

func (s *Service) resolveDiagnosticHostDisplayBatch(ctx context.Context, hostIDs []uint) map[uint]*DiagnosticHostDisplayContext {
	out := make(map[uint]*DiagnosticHostDisplayContext, len(hostIDs))
	if s == nil || s.hostService == nil || len(hostIDs) == 0 {
		return out
	}
	type hostBatchReader interface {
		GetHostsByIDs(ctx context.Context, ids []uint) (map[uint]*cluster.HostInfo, error)
	}
	if batch, ok := s.hostService.(hostBatchReader); ok {
		hosts, err := batch.GetHostsByIDs(ctx, hostIDs)
		if err == nil {
			for id, h := range hosts {
				if h != nil {
					out[id] = &DiagnosticHostDisplayContext{HostName: strings.TrimSpace(h.Name), HostIP: strings.TrimSpace(h.IPAddress)}
				}
			}
			return out
		}
	}
	for _, id := range hostIDs {
		out[id] = s.resolveDiagnosticHostDisplayContext(ctx, id)
	}
	return out
}

func (s *Service) resolveDiagnosticHostDisplayContext(ctx context.Context, hostID uint) *DiagnosticHostDisplayContext {
	if s == nil || s.hostService == nil || hostID == 0 {
		return nil
	}
	hostInfo, err := s.hostService.GetHostByID(ctx, hostID)
	if err != nil || hostInfo == nil {
		return nil
	}
	return &DiagnosticHostDisplayContext{
		HostName: strings.TrimSpace(hostInfo.Name),
		HostIP:   strings.TrimSpace(hostInfo.IPAddress),
	}
}

func (s *Service) Troubleshooting() *TroubleshootingService {
	if s == nil {
		return nil
	}
	return s.troubleshooting
}

func (s *Service) ListTroubleshootingMemories(ctx context.Context, query *TroubleshootingMemoryQuery) ([]*TroubleshootingMemoryItem, int64, error) {
	if s == nil || s.troubleshooting == nil {
		return nil, 0, ErrDiagnosticsRepositoryUnavailable
	}
	return s.troubleshooting.ListMemories(ctx, query)
}

func (s *Service) GetTroubleshootingMemory(ctx context.Context, id uint) (*TroubleshootingMemoryItem, error) {
	if s == nil || s.troubleshooting == nil {
		return nil, ErrDiagnosticsRepositoryUnavailable
	}
	return s.troubleshooting.GetMemory(ctx, id)
}

func (s *Service) CreateTroubleshootingMemory(ctx context.Context, req *CreateTroubleshootingMemoryRequest) (*TroubleshootingMemoryItem, error) {
	if s == nil || s.troubleshooting == nil {
		return nil, ErrDiagnosticsRepositoryUnavailable
	}
	return s.troubleshooting.CreateMemory(ctx, req)
}

func (s *Service) UpdateTroubleshootingMemory(ctx context.Context, id uint, req *UpdateTroubleshootingMemoryRequest) (*TroubleshootingMemoryItem, error) {
	if s == nil || s.troubleshooting == nil {
		return nil, ErrDiagnosticsRepositoryUnavailable
	}
	return s.troubleshooting.UpdateMemory(ctx, id, req)
}

func (s *Service) DeleteTroubleshootingMemory(ctx context.Context, id uint) error {
	if s == nil || s.troubleshooting == nil {
		return ErrDiagnosticsRepositoryUnavailable
	}
	return s.troubleshooting.DeleteMemory(ctx, id)
}
