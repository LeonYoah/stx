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

package grpc

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/LeonYoah/stx/internal/apps/agent"
	"github.com/LeonYoah/stx/internal/apps/audit"
	"github.com/LeonYoah/stx/internal/apps/diagnostics"
	"github.com/LeonYoah/stx/internal/apps/host"
	"github.com/LeonYoah/stx/internal/apps/monitor"
	"github.com/LeonYoah/stx/internal/db"
	"github.com/LeonYoah/stx/internal/processidentity"
	pb "github.com/LeonYoah/stx/internal/proto/agent"
	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
)

func (s *Server) Register(ctx context.Context, req *pb.RegisterRequest) (*pb.RegisterResponse, error) {
	if req.IpAddress == "" {
		s.logger.Warn("agent registration rejected: missing ip_address",
			zap.String("agent_id", req.AgentId),
			zap.String("hostname", req.Hostname),
			zap.Uint64("requested_host_id", req.HostId),
		)
		return &pb.RegisterResponse{
			Success: false,
			Message: "ip_address is required",
		}, nil
	}

	generatedID := false
	if req.AgentId == "" {
		req.AgentId = generateAgentID(req.Hostname, req.IpAddress)
		generatedID = true
	}

	conn, err := s.agentManager.RegisterAgent(ctx, req)
	if err != nil {
		s.logger.Error("failed to register agent",
			zap.String("agent_id", req.AgentId),
			zap.String("hostname", req.Hostname),
			zap.String("ip", req.IpAddress),
			zap.Uint64("requested_host_id", req.HostId),
			zap.Error(err),
		)
		return &pb.RegisterResponse{
			Success: false,
			Message: "failed to register agent: " + err.Error(),
		}, nil
	}

	matchedHostName := ""
	if s.hostService != nil {
		if conn.HostID > 0 {
			if existingHost, getErr := s.hostService.Get(ctx, conn.HostID); getErr == nil && existingHost != nil {
				matchedHostName = existingHost.Name
			}
		} else {
			var sysInfo *host.SystemInfo
			if req.SystemInfo != nil {
				sysInfo = &host.SystemInfo{
					OSType:      req.OsType,
					Arch:        req.Arch,
					CPUCores:    int(req.SystemInfo.CpuCores),
					TotalMemory: req.SystemInfo.TotalMemory,
					TotalDisk:   req.SystemInfo.TotalDisk,
				}
			}

			updatedHost, err := s.hostService.UpdateAgentStatus(ctx, uint(req.HostId), req.IpAddress, req.AgentId, req.AgentVersion, sysInfo, req.Hostname, req.GetIpAddresses())
			if err != nil {
				s.logger.Warn("failed to bind registered agent to host",
					zap.String("agent_id", req.AgentId),
					zap.Uint64("requested_host_id", req.HostId),
					zap.String("hostname", req.Hostname),
					zap.String("ip", req.IpAddress),
					zap.Error(err),
				)
			} else if updatedHost != nil {
				conn.HostID = updatedHost.ID
				matchedHostName = updatedHost.Name
			}
		}
	}

	response := &pb.RegisterResponse{
		Success:    true,
		Message:    "registration successful",
		AssignedId: req.AgentId,
		Config: &pb.AgentConfig{
			HeartbeatInterval: int32(s.config.HeartbeatInterval),
			LogLevel:          int32(pb.LogLevel_INFO),
			Extra:             make(map[string]string),
		},
	}

	s.logger.Info("agent registered",
		zap.String("agent_id", req.AgentId),
		zap.Bool("generated_id", generatedID),
		zap.Uint("host_id", conn.HostID),
		zap.String("host_name", matchedHostName),
		zap.String("hostname", req.Hostname),
		zap.String("ip", req.IpAddress),
		zap.Strings("local_ips", req.GetIpAddresses()),
		zap.String("version", req.AgentVersion),
		zap.String("os", req.OsType),
		zap.String("arch", req.Arch),
		zap.Int("heartbeat_interval_sec", s.config.HeartbeatInterval),
	)

	if conn.HostID > 0 {
		go s.pushMonitorConfigToAgent(context.Background(), req.AgentId, conn.HostID)
		go s.runAgentReadyHooks(context.Background(), req.AgentId, conn.HostID)
	}

	return response, nil
}

func (s *Server) GetDiagnosticsLogCursors(ctx context.Context, req *pb.DiagnosticsCursorRequest) (*pb.DiagnosticsCursorResponse, error) {
	if req == nil || req.AgentId == "" {
		return &pb.DiagnosticsCursorResponse{}, nil
	}
	if !db.IsDatabaseInitialized() {
		return &pb.DiagnosticsCursorResponse{}, nil
	}

	repo := diagnostics.NewRepository(db.GetDB(ctx))
	cursors, err := repo.ListLogCursorsByAgent(ctx, req.AgentId)
	if err != nil {
		s.logger.Error("GetDiagnosticsLogCursors failed",
			zap.String("agent_id", req.AgentId),
			zap.Error(err),
		)
		return nil, status.Errorf(codes.Internal, "failed to list log cursors: %v", err)
	}

	resp := &pb.DiagnosticsCursorResponse{
		Cursors: make([]*pb.DiagnosticsCursor, 0, len(cursors)),
	}
	for _, c := range cursors {
		item := &pb.DiagnosticsCursor{
			InstallDir: c.InstallDir,
			Role:       c.Role,
			SourceFile: c.SourceFile,
			Offset:     c.CursorOffset,
		}
		if c.LastOccurredAt != nil {
			item.LastOccurredAt = c.LastOccurredAt.UnixMilli()
		}
		resp.Cursors = append(resp.Cursors, item)
	}
	return resp, nil
}

func (s *Server) Heartbeat(ctx context.Context, req *pb.HeartbeatRequest) (*pb.HeartbeatResponse, error) {
	if req.AgentId == "" {
		return nil, status.Error(codes.InvalidArgument, "agent_id is required")
	}

	if err := s.agentManager.HandleHeartbeat(ctx, req); err != nil {
		if err == agent.ErrAgentNotFound {
			return nil, status.Error(codes.NotFound, "agent not found, please re-register")
		}
		s.logger.Error("Failed to handle heartbeat",
			zap.String("agent_id", req.AgentId),
			zap.Error(err),
		)
		return nil, status.Error(codes.Internal, "failed to process heartbeat")
	}

	if s.hostService != nil && req.ResourceUsage != nil {
		if err := s.hostService.UpdateHeartbeatWithTimezone(
			ctx,
			req.AgentId,
			req.ResourceUsage.CpuUsage,
			req.ResourceUsage.MemoryUsage,
			req.ResourceUsage.DiskUsage,
			req.GetTimezone(),
		); err != nil {
			s.logger.Warn("Failed to update host heartbeat",
				zap.String("agent_id", req.AgentId),
				zap.Error(err),
			)
		}
	}

	if clusterNodeProvider != nil && len(req.Processes) > 0 {
		conn, ok := s.agentManager.GetAgent(req.AgentId)
		if ok && conn.HostID > 0 {
			go s.updateProcessStatusFromHeartbeat(context.Background(), conn.HostID, req.Processes)
		}
	}

	return &pb.HeartbeatResponse{
		Success:    true,
		ServerTime: time.Now().UnixMilli(),
	}, nil
}

func (s *Server) CommandStream(stream grpc.BidiStreamingServer[pb.CommandResponse, pb.CommandRequest]) error {
	peerAddr := "unknown"
	if p, ok := peer.FromContext(stream.Context()); ok {
		peerAddr = p.Addr.String()
	}

	s.logger.Debug("command stream opened", zap.String("peer", peerAddr))

	firstMsg, err := stream.Recv()
	if err != nil {
		s.logger.Warn("failed to receive initial handshake in command stream",
			zap.String("peer", peerAddr),
			zap.Error(err),
		)
		return status.Error(codes.InvalidArgument, "failed to receive agent identification")
	}

	agentID := extractAgentIDFromResponse(firstMsg)
	if agentID == "" {
		s.logger.Warn("command stream handshake missing agent_id", zap.String("peer", peerAddr))
		return status.Error(codes.InvalidArgument, "agent_id not provided in first message")
	}

	conn, ok := s.agentManager.GetAgent(agentID)
	if !ok {
		s.logger.Warn("command stream rejected for unregistered agent",
			zap.String("agent_id", agentID),
			zap.String("peer", peerAddr),
		)
		return status.Error(codes.NotFound, "agent not registered, please register first")
	}

	if err := s.agentManager.SetAgentStream(agentID, stream); err != nil {
		s.logger.Error("failed to bind agent command stream",
			zap.String("agent_id", agentID),
			zap.Uint("host_id", conn.HostID),
			zap.Error(err),
		)
		return status.Error(codes.Internal, "failed to set agent stream")
	}

	s.logger.Info("agent command stream established",
		zap.String("agent_id", agentID),
		zap.Uint("host_id", conn.HostID),
		zap.String("peer", peerAddr),
	)

	if firstMsg.CommandId != "" {
		s.handleCommandResponse(agentID, firstMsg)
	}

	for {
		resp, err := stream.Recv()
		if err != nil {
			removed := s.agentManager.RemoveAgentStream(agentID, stream)
			if err == io.EOF {
				s.logger.Info("agent command stream closed",
					zap.String("agent_id", agentID),
					zap.Uint("host_id", conn.HostID),
					zap.String("peer", peerAddr),
					zap.Bool("active_stream_removed", removed),
				)
			} else {
				s.logger.Warn("agent command stream disconnected",
					zap.String("agent_id", agentID),
					zap.Uint("host_id", conn.HostID),
					zap.String("peer", peerAddr),
					zap.Bool("active_stream_removed", removed),
					zap.Error(err),
				)
			}
			return err
		}

		s.handleCommandResponse(agentID, resp)
	}
}

func (s *Server) handleCommandResponse(agentID string, resp *pb.CommandResponse) {
	if resp.CommandId == "" {
		return
	}

	if resp.CommandId == "PROCESS_EVENT_REPORT" {
		report, err := parseProcessEventFromResponse(resp.Output)
		if err != nil {
			s.logger.Error("failed to parse process event report",
				zap.String("agent_id", agentID),
				zap.String("output", truncateString(resp.Output, 200)),
				zap.Error(err),
			)
			return
		}

		if err := s.HandleProcessEventReport(context.Background(), agentID, report); err != nil {
			s.logger.Error("failed to handle process event report",
				zap.String("agent_id", agentID),
				zap.Error(err),
			)
		}
		return
	}

	s.logger.Debug("Received command response",
		zap.String("agent_id", agentID),
		zap.String("command_id", resp.CommandId),
		zap.String("status", resp.Status.String()),
		zap.Int32("progress", resp.Progress),
	)

	var cmdCtx *agent.CommandContext
	if s.agentManager != nil {
		cmdCtx, _ = s.agentManager.GetCommand(resp.CommandId)
	}
	s.agentManager.HandleCommandResponse(resp)

	if s.auditRepo != nil {
		s.updateCommandLog(resp, cmdCtx)
	}
}

func truncateString(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}

func (s *Server) skipsVolatileProbeCommandLogUpdate(cmdCtx *agent.CommandContext) bool {
	if cmdCtx == nil {
		return false
	}
	if strings.TrimSpace(cmdCtx.Parameters["request_id"]) != "" || strings.TrimSpace(cmdCtx.Parameters["execution_id"]) != "" {
		return false
	}
	if cmdCtx.Type == pb.CommandType_PULL_CONFIG {
		return true
	}
	switch strings.TrimSpace(cmdCtx.Parameters["sub_command"]) {
	case "check_process", "check_engine_health":
		return true
	default:
		return false
	}
}

func (s *Server) updateCommandLog(resp *pb.CommandResponse, cmdCtx *agent.CommandContext) {
	ctx := context.Background()
	if s.skipsVolatileProbeCommandLogUpdate(cmdCtx) {
		return
	}

	var auditStatus audit.CommandStatus
	switch resp.Status {
	case pb.CommandStatus_PENDING:
		auditStatus = audit.CommandStatusPending
	case pb.CommandStatus_RUNNING:
		auditStatus = audit.CommandStatusRunning
	case pb.CommandStatus_SUCCESS:
		auditStatus = audit.CommandStatusSuccess
	case pb.CommandStatus_FAILED:
		auditStatus = audit.CommandStatusFailed
	case pb.CommandStatus_CANCELLED:
		auditStatus = audit.CommandStatusCancelled
	default:
		auditStatus = audit.CommandStatusPending
	}

	if err := s.auditRepo.ApplyCommandResponse(ctx, resp.CommandId, auditStatus, int(resp.Progress), resp.Output, resp.Error, time.Now().UTC()); err != nil && !errors.Is(err, audit.ErrCommandLogNotFound) {
		s.logger.Warn("Failed to update command log",
			zap.String("command_id", resp.CommandId),
			zap.Error(err),
		)
	}
}

func (s *Server) LogStream(stream grpc.ClientStreamingServer[pb.LogEntry, pb.LogStreamResponse]) error {
	peerAddr := "unknown"
	if p, ok := peer.FromContext(stream.Context()); ok {
		peerAddr = p.Addr.String()
	}

	s.logger.Debug("LogStream started", zap.String("peer", peerAddr))

	var receivedCount int64
	var agentID string

	for {
		entry, err := stream.Recv()
		if err != nil {
			if err == io.EOF {
				s.logger.Debug("LogStream completed",
					zap.String("agent_id", agentID),
					zap.Int64("received_count", receivedCount),
				)
				return stream.SendAndClose(&pb.LogStreamResponse{
					Success:       true,
					ReceivedCount: receivedCount,
				})
			}

			s.logger.Error("LogStream receive error",
				zap.String("agent_id", agentID),
				zap.Error(err),
			)
			return err
		}

		if agentID == "" {
			agentID = entry.AgentId
		}

		if isSeatunnelErrorLogEntry(entry) {
			if err := s.handleSeatunnelErrorLogEntry(stream.Context(), entry); err != nil {
				s.logger.Warn("Failed to ingest seatunnel diagnostics log entry",
					zap.String("agent_id", entry.AgentId),
					zap.Error(err),
				)
				if s.auditRepo != nil {
					s.storeLogEntry(entry)
				}
			}
		} else if s.auditRepo != nil {
			s.storeLogEntry(entry)
		}

		receivedCount++
	}
}

func (s *Server) storeLogEntry(entry *pb.LogEntry) {
	ctx := context.Background()

	action := "agent_log"
	switch entry.Level {
	case pb.LogLevel_ERROR:
		action = "agent_error"
	case pb.LogLevel_WARN:
		action = "agent_warning"
	}

	details := audit.AuditDetails{
		"message":    entry.Message,
		"level":      entry.Level.String(),
		"timestamp":  entry.Timestamp,
		"command_id": entry.CommandId,
	}

	for k, v := range entry.Fields {
		details[k] = v
	}

	auditLog := &audit.AuditLog{
		Username:     "agent",
		Action:       action,
		ResourceType: "agent",
		Trigger:      "auto",
		ResourceID:   entry.AgentId,
		Details:      details,
	}

	if err := s.auditRepo.CreateAuditLog(ctx, auditLog); err != nil {
		s.logger.Warn("Failed to store log entry",
			zap.String("agent_id", entry.AgentId),
			zap.Error(err),
		)
	}
}

func isSeatunnelErrorLogEntry(entry *pb.LogEntry) bool {
	if entry == nil || entry.Fields == nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(entry.Fields["source"]), "seatunnel_error")
}

func (s *Server) handleSeatunnelErrorLogEntry(ctx context.Context, entry *pb.LogEntry) error {
	if diagnosticsService == nil {
		return diagnostics.ErrDiagnosticsRepositoryUnavailable
	}
	if s == nil || s.agentManager == nil || entry == nil {
		return diagnostics.ErrInvalidSeatunnelErrorRequest
	}

	conn, ok := s.agentManager.GetAgent(entry.AgentId)
	if !ok {
		return fmt.Errorf("agent connection not found for %s", entry.AgentId)
	}

	installDir := strings.TrimSpace(entry.Fields["install_dir"])
	role := strings.TrimSpace(entry.Fields["role"])
	sourceFile := strings.TrimSpace(entry.Fields["source_file"])
	if installDir == "" || role == "" || sourceFile == "" {
		return fmt.Errorf("missing diagnostics fields for seatunnel_error entry")
	}

	var clusterID, nodeID uint
	if clusterNodeProvider != nil && conn.HostID > 0 {
		resolvedClusterID, resolvedNodeID, _, err := clusterNodeProvider.GetNodeByHostAndInstallDirAndRole(ctx, conn.HostID, installDir, role)
		if err != nil {
			return err
		}
		clusterID = resolvedClusterID
		nodeID = resolvedNodeID
	}

	occurredAt := time.UnixMilli(entry.Timestamp)
	if entry.Timestamp <= 0 {
		occurredAt = time.Now()
	}

	return diagnosticsService.IngestSeatunnelError(ctx, &diagnostics.IngestSeatunnelErrorRequest{
		ClusterID:   clusterID,
		NodeID:      nodeID,
		HostID:      conn.HostID,
		AgentID:     entry.AgentId,
		Role:        role,
		InstallDir:  installDir,
		SourceFile:  sourceFile,
		SourceKind:  strings.TrimSpace(entry.Fields["source_kind"]),
		JobID:       strings.TrimSpace(entry.Fields["job_id"]),
		OccurredAt:  occurredAt,
		Message:     strings.TrimSpace(entry.Message),
		Evidence:    strings.TrimSpace(entry.Fields["body"]),
		CursorStart: parseInt64Field(entry.Fields["cursor_start"]),
		CursorEnd:   parseInt64Field(entry.Fields["cursor_end"]),
	})
}

func parseInt64Field(value string) int64 {
	parsed, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	if err != nil {
		return 0
	}
	return parsed
}

func extractAgentIDFromResponse(resp *pb.CommandResponse) string {
	if resp.CommandId == "" || resp.CommandId == "AGENT_INIT" {
		return resp.Output
	}
	return ""
}

func generateAgentID(hostname, ipAddress string) string {
	data := fmt.Sprintf("%s-%s-%d", hostname, ipAddress, time.Now().UnixNano())
	hash := sha256.Sum256([]byte(data))
	return fmt.Sprintf("agent-%x", hash[:8])
}

type MonitorService interface {
	GetConfig(ctx context.Context, clusterID uint) (*monitor.MonitorConfig, error)
	RecordEventFromReport(ctx context.Context, clusterID, nodeID, hostID uint, eventType monitor.ProcessEventType, pid int, processName, installDir, role string, details map[string]string) error
}

type ClusterNodeProvider interface {
	GetNodeByHostAndInstallDirAndRole(ctx context.Context, hostID uint, installDir, role string) (clusterID, nodeID uint, found bool, err error)
	GetNodesByHostID(ctx context.Context, hostID uint) ([]*NodeWithMonitorConfig, error)
	UpdateNodeProcessStatus(ctx context.Context, nodeID uint, pid int, status string) error
	RefreshClusterStatusFromNodes(ctx context.Context, clusterID uint)
	GetClusterNodeDisplayInfo(ctx context.Context, clusterID, nodeID uint) (clusterName, nodeDisplay string)
}

type HeartbeatNodeProvider interface {
	GetNodesForHeartbeatByHostID(ctx context.Context, hostID uint) ([]*NodeWithMonitorConfig, error)
}
type NodeWithMonitorConfig struct {
	ClusterID     uint                   `json:"cluster_id"`
	NodeID        uint                   `json:"node_id"`
	InstallDir    string                 `json:"install_dir"`
	Role          string                 `json:"role"`
	ProcessPID    int                    `json:"process_pid"`
	Status        string                 `json:"status"`
	MonitorConfig *monitor.MonitorConfig `json:"monitor_config"`
	JavaHome      string                 `json:"java_home"`
}

var monitorService MonitorService

var clusterNodeProvider ClusterNodeProvider

var diagnosticsService *diagnostics.Service

func SetMonitorService(svc MonitorService) {
	monitorService = svc
}

func SetClusterNodeProvider(provider ClusterNodeProvider) {
	clusterNodeProvider = provider
}

func SetDiagnosticsService(svc *diagnostics.Service) {
	diagnosticsService = svc
}

func (s *Server) HandleDiscoverClusters(ctx context.Context, agentID string, params map[string]string) (*pb.CommandResponse, error) {
	s.logger.Info("Handling DISCOVER_CLUSTERS command",
		zap.String("agent_id", agentID),
	)

	conn, ok := s.agentManager.GetAgent(agentID)
	if !ok {
		return nil, agent.ErrAgentNotFound
	}

	cmdResp, err := s.agentManager.SendCommand(ctx, agentID, pb.CommandType_DISCOVER_CLUSTERS, params, 60*time.Second)
	if err != nil {
		s.logger.Error("Failed to send DISCOVER_CLUSTERS command",
			zap.String("agent_id", agentID),
			zap.Error(err),
		)
		return nil, err
	}

	s.logger.Info("DISCOVER_CLUSTERS command completed",
		zap.String("agent_id", agentID),
		zap.Uint("host_id", conn.HostID),
		zap.String("status", cmdResp.Status.String()),
	)

	return cmdResp, nil
}

func (s *Server) HandleUpdateMonitorConfig(ctx context.Context, agentID string, config *monitor.MonitorConfig, processes []*monitor.TrackedProcessInfo) error {
	s.logger.Info("Handling UPDATE_MONITOR_CONFIG command",
		zap.String("agent_id", agentID),
		zap.Uint("cluster_id", config.ClusterID),
		zap.Int("config_version", config.ConfigVersion),
		zap.Int("process_count", len(processes)),
	)

	params := map[string]string{
		"cluster_id":       fmt.Sprintf("%d", config.ClusterID),
		"config_version":   fmt.Sprintf("%d", config.ConfigVersion),
		"auto_monitor":     fmt.Sprintf("%t", config.AutoMonitor),
		"auto_restart":     fmt.Sprintf("%t", config.AutoRestart),
		"monitor_interval": fmt.Sprintf("%d", config.MonitorInterval),
		"restart_delay":    fmt.Sprintf("%d", config.RestartDelay),
		"max_restarts":     fmt.Sprintf("%d", config.MaxRestarts),
		"time_window":      fmt.Sprintf("%d", config.TimeWindow),
		"cooldown_period":  fmt.Sprintf("%d", config.CooldownPeriod),
	}

	if len(processes) > 0 {
		processesJSON, err := json.Marshal(processes)
		if err != nil {
			s.logger.Error("Failed to marshal processes", zap.Error(err))
		} else {
			params["tracked_processes"] = string(processesJSON)
		}
	}

	_, err := s.agentManager.SendCommand(ctx, agentID, pb.CommandType_UPDATE_MONITOR_CONFIG, params, 30*time.Second)
	if err != nil {
		s.logger.Error("Failed to send UPDATE_MONITOR_CONFIG command",
			zap.String("agent_id", agentID),
			zap.Error(err),
		)
		return err
	}

	s.logger.Info("UPDATE_MONITOR_CONFIG command sent",
		zap.String("agent_id", agentID),
		zap.Uint("cluster_id", config.ClusterID),
		zap.Int("process_count", len(processes)),
	)

	return nil
}

func (s *Server) HandleProcessEventReport(ctx context.Context, agentID string, report *pb.ProcessEventReport) error {
	if monitorService == nil {
		s.logger.Error("process event skipped: monitorService is nil")
		return nil
	}
	if clusterNodeProvider == nil {
		s.logger.Error("process event skipped: clusterNodeProvider is nil")
		return nil
	}

	conn, ok := s.agentManager.GetAgent(agentID)
	if !ok {
		s.logger.Warn("process event agent not found", zap.String("agent_id", agentID))
		return agent.ErrAgentNotFound
	}

	clusterID, nodeID, found, err := clusterNodeProvider.GetNodeByHostAndInstallDirAndRole(ctx, conn.HostID, report.InstallDir, report.Role)
	if err != nil {
		s.logger.Error("failed to find cluster node for process event",
			zap.Uint("host_id", conn.HostID),
			zap.String("install_dir", report.InstallDir),
			zap.String("role", report.Role),
			zap.Error(err),
		)
		return err
	}

	if !found {
		s.logger.Warn("cluster node not found for process event",
			zap.String("agent_id", agentID),
			zap.Uint("host_id", conn.HostID),
			zap.String("install_dir", report.InstallDir),
			zap.String("role", report.Role),
		)
		return nil
	}

	var eventType monitor.ProcessEventType
	switch report.EventType {
	case pb.ProcessEventType_PROCESS_STARTED:
		eventType = monitor.EventTypeStarted
	case pb.ProcessEventType_PROCESS_STOPPED:
		eventType = monitor.EventTypeStopped
	case pb.ProcessEventType_PROCESS_CRASHED:
		eventType = monitor.EventTypeCrashed
	case pb.ProcessEventType_PROCESS_RESTARTED:
		eventType = monitor.EventTypeRestarted
	case pb.ProcessEventType_PROCESS_RESTART_FAILED:
		eventType = monitor.EventTypeRestartFailed
	default:
		s.logger.Warn("unknown process event type", zap.String("event_type", report.EventType.String()))
		return nil
	}

	err = monitorService.RecordEventFromReport(
		ctx,
		clusterID,
		nodeID,
		conn.HostID,
		eventType,
		int(report.Pid),
		report.ProcessName,
		report.InstallDir,
		report.Role,
		report.Details,
	)
	if err != nil {
		s.logger.Error("failed to record process event",
			zap.Uint("cluster_id", clusterID),
			zap.Uint("node_id", nodeID),
			zap.Error(err),
		)
		return err
	}

	var processStatus string
	switch eventType {
	case monitor.EventTypeStarted, monitor.EventTypeRestarted:
		processStatus = "running"
	case monitor.EventTypeStopped:
		processStatus = "stopped"
	case monitor.EventTypeCrashed, monitor.EventTypeRestartFailed:
		processStatus = "crashed"
	}

	if processStatus != "" {
		if err := clusterNodeProvider.UpdateNodeProcessStatus(ctx, nodeID, int(report.Pid), processStatus); err != nil {
			s.logger.Error("failed to update node process status",
				zap.Uint("cluster_id", clusterID),
				zap.Uint("node_id", nodeID),
				zap.Int32("pid", report.Pid),
				zap.String("status", processStatus),
				zap.Error(err),
			)
		} else {
			clusterNodeProvider.RefreshClusterStatusFromNodes(ctx, clusterID)
		}
	}

	s.logger.Info("process event handled",
		zap.String("agent_id", agentID),
		zap.Uint("host_id", conn.HostID),
		zap.Uint("cluster_id", clusterID),
		zap.Uint("node_id", nodeID),
		zap.String("role", report.Role),
		zap.String("event_type", string(eventType)),
		zap.String("status", processStatus),
		zap.Int32("pid", report.Pid),
		zap.String("install_dir", report.InstallDir),
	)

	if s.auditRepo != nil {
		action := eventTypeToAuditAction(eventType)
		if action != "" {
			resourceID := strconv.FormatUint(uint64(clusterID), 10) + "/" + strconv.FormatUint(uint64(nodeID), 10)
			resourceName := report.ProcessName
			if clusterNodeProvider != nil {
				clusterName, nodeDisplay := clusterNodeProvider.GetClusterNodeDisplayInfo(ctx, clusterID, nodeID)
				if clusterName != "" {
					if nodeDisplay != "" {
						resourceName = clusterName + "（" + nodeDisplay + "）"
					} else {
						resourceName = clusterName
					}
				}
			}
			details := audit.AuditDetails{
				"event_type":   string(eventType),
				"process_name": report.ProcessName,
				"pid":          report.Pid,
				"agent_id":     agentID,
			}
			for key, value := range report.GetDetails() {
				if strings.TrimSpace(key) == "" || strings.TrimSpace(value) == "" {
					continue
				}
				details[key] = value
			}
			auditLog := &audit.AuditLog{
				Username:     "agent",
				Action:       action,
				ResourceType: "cluster_node",
				ResourceID:   resourceID,
				ResourceName: resourceName,
				Trigger:      "auto",
				ClientType:   "system",
				Details:      details,
				IPAddress:    "",
				UserAgent:    "stx-agent",
			}
			applyManualFollowupAttribution(ctx, s.auditRepo, auditLog, report)
			if err := s.auditRepo.CreateAuditLog(ctx, auditLog); err != nil {
				s.logger.Warn("Failed to create audit log for process event", zap.Error(err))
			}
		}
	}

	return nil
}

func applyManualFollowupAttribution(ctx context.Context, repo *audit.Repository, log *audit.AuditLog, report *pb.ProcessEventReport) {
	if log == nil || report == nil || repo == nil {
		return
	}
	details := report.GetDetails()
	if details == nil {
		return
	}
	trigger := strings.TrimSpace(details["trigger"])
	commandID := strings.TrimSpace(details["command_id"])
	requestID := strings.TrimSpace(details["request_id"])
	if trigger != "manual_followup" && commandID == "" && requestID == "" {
		return
	}
	if commandID == "" {
		return
	}
	cmdLog, err := repo.GetCommandLogByCommandID(ctx, commandID)
	if err != nil || cmdLog == nil {
		return
	}
	log.CommandID = commandID
	if requestID == "" {
		requestID = strings.TrimSpace(cmdLog.RequestID)
	}
	log.RequestID = requestID
	log.Trigger = "manual_followup"
	log.ClientType = strings.TrimSpace(cmdLog.ClientType)
	if log.ClientType == "" {
		log.ClientType = "system"
	}
	if cmdLog.CreatedBy != nil && *cmdLog.CreatedBy > 0 {
		uid := *cmdLog.CreatedBy
		log.UserID = &uid
		log.Username = repo.LookupUsername(ctx, uid)
	}
	if log.Details == nil {
		log.Details = audit.AuditDetails{}
	}
	log.Details["trigger"] = "manual_followup"
	log.Details["origin_command_id"] = commandID
	if requestID != "" {
		log.Details["request_id"] = requestID
	}
}

func eventTypeToAuditAction(t monitor.ProcessEventType) string {
	switch t {
	case monitor.EventTypeStarted:
		return "start"
	case monitor.EventTypeStopped:
		return "stop"
	case monitor.EventTypeRestarted:
		return "restart"
	case monitor.EventTypeCrashed:
		return "crashed"
	case monitor.EventTypeRestartFailed:
		return "restart_failed"
	default:
		return ""
	}
}

func parseProcessEventFromResponse(output string) (*pb.ProcessEventReport, error) {
	var rawData map[string]interface{}
	if err := json.Unmarshal([]byte(output), &rawData); err != nil {
		return nil, fmt.Errorf("failed to parse JSON: %w", err)
	}

	report := &pb.ProcessEventReport{}

	if v, ok := rawData["agent_id"].(string); ok {
		report.AgentId = v
	}

	if v, ok := rawData["event_type"].(float64); ok {
		report.EventType = pb.ProcessEventType(int32(v))
	} else if v, ok := rawData["event_type"].(string); ok {
		if enumVal, ok := pb.ProcessEventType_value[v]; ok {
			report.EventType = pb.ProcessEventType(enumVal)
		}
	}

	if v, ok := rawData["pid"].(float64); ok {
		report.Pid = int32(v)
	}

	if v, ok := rawData["process_name"].(string); ok {
		report.ProcessName = v
	}

	if v, ok := rawData["install_dir"].(string); ok {
		report.InstallDir = v
	}

	if v, ok := rawData["role"].(string); ok {
		report.Role = v
	}

	if v, ok := rawData["timestamp"].(float64); ok {
		report.Timestamp = int64(v)
	}

	if v, ok := rawData["details"].(map[string]interface{}); ok {
		report.Details = make(map[string]string)
		for k, val := range v {
			if s, ok := val.(string); ok {
				report.Details[k] = s
			}
		}
	}

	return report, nil
}

func (s *Server) pushMonitorConfigToAgent(ctx context.Context, agentID string, hostID uint) {
	maxRetries := 5
	for i := 0; i < maxRetries; i++ {
		time.Sleep(3 * time.Second)

		conn, ok := s.agentManager.GetAgent(agentID)
		if ok && conn.Stream != nil {
			break
		}

		if i == maxRetries-1 {
			s.logger.Warn("Agent command stream not ready after retries, skipping config push",
				zap.String("agent_id", agentID),
				zap.Int("retries", maxRetries),
			)
			return
		}
	}

	if clusterNodeProvider == nil {
		s.logger.Debug("Cluster node provider not configured, skipping monitor config push")
		return
	}

	nodes, err := clusterNodeProvider.GetNodesByHostID(ctx, hostID)
	if err != nil {
		s.logger.Warn("Failed to get nodes for host",
			zap.Uint("host_id", hostID),
			zap.Error(err),
		)
		return
	}

	if len(nodes) == 0 {
		s.logger.Debug("No nodes found on host, skipping monitor config push",
			zap.Uint("host_id", hostID),
		)
		return
	}

	var trackedProcesses []map[string]interface{}
	var firstConfig *monitor.MonitorConfig

	for _, node := range nodes {
		if shouldTrackNodeForMonitor(node) {
			trackedProcesses = append(trackedProcesses, map[string]interface{}{
				"pid":         node.ProcessPID,
				"name":        processidentity.ManagedName(node.InstallDir, node.Role),
				"cluster_id":  node.ClusterID,
				"install_dir": node.InstallDir,
				"role":        node.Role,
				"java_home":   node.JavaHome,
			})
		}
		if firstConfig == nil && node.MonitorConfig != nil {
			firstConfig = node.MonitorConfig
		}
	}

	if len(trackedProcesses) == 0 {
		s.logger.Debug("No nodes to track on host",
			zap.Uint("host_id", hostID),
		)
		return
	}

	if firstConfig == nil {
		firstConfig = monitor.DefaultMonitorConfig(0)
	}

	params := map[string]string{
		"cluster_id":       "0",
		"config_version":   fmt.Sprintf("%d", firstConfig.ConfigVersion),
		"auto_monitor":     fmt.Sprintf("%t", firstConfig.AutoMonitor),
		"auto_restart":     fmt.Sprintf("%t", firstConfig.AutoRestart),
		"monitor_interval": fmt.Sprintf("%d", firstConfig.MonitorInterval),
		"restart_delay":    fmt.Sprintf("%d", firstConfig.RestartDelay),
		"max_restarts":     fmt.Sprintf("%d", firstConfig.MaxRestarts),
		"time_window":      fmt.Sprintf("%d", firstConfig.TimeWindow),
		"cooldown_period":  fmt.Sprintf("%d", firstConfig.CooldownPeriod),
	}

	processesJSON, err := json.Marshal(trackedProcesses)
	if err != nil {
		s.logger.Error("Failed to marshal tracked processes", zap.Error(err))
		return
	}
	params["tracked_processes"] = string(processesJSON)

	_, err = s.agentManager.SendCommand(ctx, agentID, pb.CommandType_UPDATE_MONITOR_CONFIG, params, 30*time.Second)
	if err != nil {
		s.logger.Warn("Failed to push monitor config to agent",
			zap.String("agent_id", agentID),
			zap.Error(err),
		)
		return
	}

	s.logger.Info("Monitor config pushed to agent after registration",
		zap.String("agent_id", agentID),
		zap.Uint("host_id", hostID),
		zap.Int("process_count", len(trackedProcesses)),
	)
}

func mapHeartbeatProcessStatus(processStatus string) string {
	switch processStatus {
	case "running":
		return "running"
	case "crashed":
		return "error"
	default:
		return "stopped"
	}
}
func (s *Server) updateProcessStatusFromHeartbeat(ctx context.Context, hostID uint, processes []*pb.ProcessStatus) {
	if clusterNodeProvider == nil {
		return
	}

	var (
		nodes []*NodeWithMonitorConfig
		err   error
	)
	if hbProvider, ok := clusterNodeProvider.(HeartbeatNodeProvider); ok {
		nodes, err = hbProvider.GetNodesForHeartbeatByHostID(ctx, hostID)
	} else {
		nodes, err = clusterNodeProvider.GetNodesByHostID(ctx, hostID)
	}
	if err != nil {
		s.logger.Warn("Failed to get nodes for heartbeat update",
			zap.Uint("host_id", hostID),
			zap.Error(err),
		)
		return
	}

	processMap := make(map[string]*pb.ProcessStatus, len(processes))
	for _, proc := range processes {
		processMap[proc.Name] = proc
	}

	clusterIDsChanged := make(map[uint]struct{})
	for _, node := range nodes {
		processName := processidentity.ManagedName(node.InstallDir, node.Role)

		proc, found := processMap[processName]
		if !found {
			continue
		}

		mappedStatus := mapHeartbeatProcessStatus(proc.Status)
		if node.ProcessPID == int(proc.Pid) && node.Status == mappedStatus {
			continue
		}
		if err := clusterNodeProvider.UpdateNodeProcessStatus(ctx, node.NodeID, int(proc.Pid), proc.Status); err != nil {
			s.logger.Warn("Failed to update node process status from heartbeat",
				zap.Uint("node_id", node.NodeID),
				zap.Error(err),
			)
			continue
		}
		clusterIDsChanged[node.ClusterID] = struct{}{}
	}

	for cid := range clusterIDsChanged {
		clusterNodeProvider.RefreshClusterStatusFromNodes(ctx, cid)
	}
}

func (s *Server) DownloadPackage(req *pb.DownloadPackageRequest, stream grpc.ServerStreamingServer[pb.PackageChunk]) error {
	if req.GetAgentId() == "" || req.GetTransferId() == "" {
		return status.Error(codes.InvalidArgument, "agent_id and transfer_id are required / agent_id 和 transfer_id 为必填")
	}
	err := s.agentManager.StreamPackage(stream.Context(), req, stream.Send)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, agent.ErrPackageServeNotFound):
		return status.Error(codes.NotFound, err.Error())
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return status.FromContextError(err).Err()
	default:
		return status.Error(codes.Internal, err.Error())
	}
}
