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

package agent

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/LeonYoah/stx/internal/logger"
	pb "github.com/LeonYoah/stx/internal/proto/agent"
	"github.com/google/uuid"
	"go.uber.org/zap"
	"google.golang.org/grpc"
)

const (
	DefaultHeartbeatInterval = 10 * time.Second

	DefaultHeartbeatTimeout = 30 * time.Second

	DefaultCheckInterval = 5 * time.Second
)

type AgentStatus string

const (
	AgentStatusConnected    AgentStatus = "connected"
	AgentStatusDisconnected AgentStatus = "disconnected"
	AgentStatusOffline      AgentStatus = "offline"
)

var (
	ErrAgentNotFound      = errors.New("agent: agent not found")
	ErrAgentNotConnected  = errors.New("agent: agent not connected")
	ErrCommandTimeout     = errors.New("agent: command execution timeout")
	ErrStreamNotAvailable = errors.New("agent: command stream not available")
)

type AgentConnection struct {
	AgentID string

	HostID uint

	IPAddress string

	Hostname string

	Version string

	Stream grpc.BidiStreamingServer[pb.CommandResponse, pb.CommandRequest]

	LastHeartbeat time.Time

	Status AgentStatus

	ConnectedAt time.Time

	mu sync.RWMutex

	sendMu sync.Mutex
}

func (c *AgentConnection) sendCommand(stream grpc.BidiStreamingServer[pb.CommandResponse, pb.CommandRequest], req *pb.CommandRequest) error {
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	return stream.Send(req)
}

type AgentConnectionSnapshot struct {
	AgentID       string
	HostID        uint
	IPAddress     string
	Hostname      string
	Version       string
	Status        AgentStatus
	ConnectedAt   time.Time
	LastHeartbeat time.Time
}

func (c *AgentConnection) Snapshot() AgentConnectionSnapshot {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return AgentConnectionSnapshot{
		AgentID:       c.AgentID,
		HostID:        c.HostID,
		IPAddress:     c.IPAddress,
		Hostname:      c.Hostname,
		Version:       c.Version,
		Status:        c.Status,
		ConnectedAt:   c.ConnectedAt,
		LastHeartbeat: c.LastHeartbeat,
	}
}

func (c *AgentConnection) IsOnline(timeout time.Duration) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.Status == AgentStatusConnected && time.Since(c.LastHeartbeat) <= timeout
}

func (c *AgentConnection) UpdateHeartbeat() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.LastHeartbeat = time.Now()
}

func (c *AgentConnection) SetStatus(status AgentStatus) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.Status = status
}

func (c *AgentConnection) GetStatus() AgentStatus {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.Status
}

func (c *AgentConnection) SetStream(stream grpc.BidiStreamingServer[pb.CommandResponse, pb.CommandRequest]) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.Stream = stream
}

func (c *AgentConnection) GetStream() grpc.BidiStreamingServer[pb.CommandResponse, pb.CommandRequest] {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.Stream
}

func (c *AgentConnection) waitForStream(timeout time.Duration) grpc.BidiStreamingServer[pb.CommandResponse, pb.CommandRequest] {
	if s := c.GetStream(); s != nil {
		return s
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
		if s := c.GetStream(); s != nil {
			return s
		}
	}
	return nil
}

type CommandContext struct {
	CommandID string

	AgentID string

	Type pb.CommandType

	Parameters map[string]string

	Timeout time.Duration

	CreatedAt time.Time

	ResultChan chan *pb.CommandResponse

	Done bool

	LastStatus pb.CommandStatus

	LastProgress int32

	LastOutput string

	LastError string

	mu sync.RWMutex
}

func (c *CommandContext) MarkDone() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.Done = true
}

func (c *CommandContext) IsDone() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.Done
}

type HostStatusUpdater interface {
	UpdateAgentStatus(ctx context.Context, hostID uint, ipAddress string, agentID string, version string, systemInfo *SystemInfo, hostname string, localIPs []string) (hostIDOut uint, err error)

	UpdateHeartbeat(ctx context.Context, agentID string, cpuUsage, memoryUsage, diskUsage float64, timezone string) error

	MarkHostOffline(ctx context.Context, agentID string) error
}

type SystemInfo struct {
	OSType      string
	Arch        string
	CPUCores    int
	TotalMemory int64
	TotalDisk   int64
}

type ManagerConfig struct {
	HeartbeatInterval time.Duration

	HeartbeatTimeout time.Duration

	CheckInterval time.Duration
}

type Manager struct {
	agents sync.Map

	commands sync.Map

	packageServes sync.Map

	hostUpdater HostStatusUpdater

	config *ManagerConfig

	stopChan chan struct{}

	running bool

	mu sync.RWMutex

	paramEnricher atomic.Pointer[CommandParamEnricher]
}

type CommandParamEnricher func(ctx context.Context, agentID string, cmdType pb.CommandType, params map[string]string) map[string]string

func (m *Manager) SetCommandParamEnricher(enricher CommandParamEnricher) {
	if enricher == nil {
		m.paramEnricher.Store(nil)
		return
	}
	m.paramEnricher.Store(&enricher)
}

func (m *Manager) enrichParams(ctx context.Context, agentID string, cmdType pb.CommandType, params map[string]string) map[string]string {
	ptr := m.paramEnricher.Load()
	if ptr == nil || *ptr == nil {
		return params
	}
	extra := (*ptr)(ctx, agentID, cmdType, params)
	if len(extra) == 0 {
		return params
	}
	merged := make(map[string]string, len(params)+len(extra))
	for key, value := range params {
		merged[key] = value
	}
	for key, value := range extra {
		if _, exists := merged[key]; exists {
			continue
		}
		merged[key] = value
	}
	return merged
}

func NewManager(config *ManagerConfig) *Manager {
	if config == nil {
		config = &ManagerConfig{}
	}

	if config.HeartbeatInterval <= 0 {
		config.HeartbeatInterval = DefaultHeartbeatInterval
	}
	if config.HeartbeatTimeout <= 0 {
		config.HeartbeatTimeout = DefaultHeartbeatTimeout
	}
	if config.CheckInterval <= 0 {
		config.CheckInterval = DefaultCheckInterval
	}

	return &Manager{
		config:   config,
		stopChan: make(chan struct{}),
	}
}

func (m *Manager) SetHostUpdater(updater HostStatusUpdater) {
	m.hostUpdater = updater
}

func (m *Manager) Start(ctx context.Context) error {
	m.mu.Lock()
	if m.running {
		m.mu.Unlock()
		return nil
	}
	m.running = true
	m.stopChan = make(chan struct{})
	m.mu.Unlock()

	go m.heartbeatChecker(ctx)

	return nil
}

func (m *Manager) Stop() {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.running {
		return
	}

	m.running = false
	close(m.stopChan)
}

func (m *Manager) IsRunning() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.running
}

func (m *Manager) RegisterAgent(ctx context.Context, req *pb.RegisterRequest) (*AgentConnection, error) {
	conn, ok := m.GetAgent(req.AgentId)
	if ok {
		conn.mu.Lock()
		conn.IPAddress = req.IpAddress
		conn.Hostname = req.Hostname
		conn.Version = req.AgentVersion
		conn.Status = AgentStatusConnected
		conn.ConnectedAt = time.Now()
		conn.LastHeartbeat = time.Now()
		conn.mu.Unlock()
	} else {
		conn = &AgentConnection{
			AgentID:       req.AgentId,
			IPAddress:     req.IpAddress,
			Hostname:      req.Hostname,
			Version:       req.AgentVersion,
			Status:        AgentStatusConnected,
			ConnectedAt:   time.Now(),
			LastHeartbeat: time.Now(),
		}
		m.agents.Store(req.AgentId, conn)
	}

	if m.hostUpdater != nil {
		var sysInfo *SystemInfo
		if req.SystemInfo != nil {
			sysInfo = &SystemInfo{
				OSType:      req.OsType,
				Arch:        req.Arch,
				CPUCores:    int(req.SystemInfo.CpuCores),
				TotalMemory: req.SystemInfo.TotalMemory,
				TotalDisk:   req.SystemInfo.TotalDisk,
			}
		}

		hostID, err := m.hostUpdater.UpdateAgentStatus(ctx, uint(req.HostId), req.IpAddress, req.AgentId, req.AgentVersion, sysInfo, req.Hostname, req.GetIpAddresses())
		if err != nil {
			logger.Warn(ctx, "failed to update host status during agent registration",
				zap.String("agent_id", req.AgentId),
				zap.Uint64("requested_host_id", req.HostId),
				zap.String("ip", req.IpAddress),
				zap.Error(err),
			)
		} else {
			conn.mu.Lock()
			conn.HostID = hostID
			conn.mu.Unlock()
		}
	}

	return conn, nil
}

func (m *Manager) UnregisterAgent(agentID string) {
	if conn, ok := m.agents.Load(agentID); ok {
		agentConn := conn.(*AgentConnection)
		agentConn.SetStatus(AgentStatusDisconnected)
	}
	m.agents.Delete(agentID)
}

func (m *Manager) GetAgent(agentID string) (*AgentConnection, bool) {
	if conn, ok := m.agents.Load(agentID); ok {
		return conn.(*AgentConnection), true
	}
	return nil, false
}

func (m *Manager) GetAgentByIP(ipAddress string) (*AgentConnection, bool) {
	var found *AgentConnection
	m.agents.Range(func(key, value any) bool {
		conn := value.(*AgentConnection)
		if conn.IPAddress == ipAddress {
			found = conn
			return false
		}
		return true
	})
	return found, found != nil
}

func (m *Manager) ListAgents() []*AgentConnection {
	var agents []*AgentConnection
	m.agents.Range(func(key, value any) bool {
		agents = append(agents, value.(*AgentConnection))
		return true
	})
	return agents
}

func (m *Manager) GetConnectedCount() int {
	count := 0
	m.agents.Range(func(key, value any) bool {
		conn := value.(*AgentConnection)
		if conn.GetStatus() == AgentStatusConnected {
			count++
		}
		return true
	})
	return count
}

func (m *Manager) HandleHeartbeat(ctx context.Context, req *pb.HeartbeatRequest) error {
	conn, ok := m.GetAgent(req.AgentId)
	if !ok {
		return ErrAgentNotFound
	}

	conn.SetStatus(AgentStatusConnected)

	conn.UpdateHeartbeat()

	if m.hostUpdater != nil && req.ResourceUsage != nil {
		err := m.hostUpdater.UpdateHeartbeat(
			ctx,
			req.AgentId,
			req.ResourceUsage.CpuUsage,
			req.ResourceUsage.MemoryUsage,
			req.ResourceUsage.DiskUsage,
			req.GetTimezone(),
		)
		if err != nil {
		}
	}

	return nil
}

func (m *Manager) SetAgentStream(agentID string, stream grpc.BidiStreamingServer[pb.CommandResponse, pb.CommandRequest]) error {
	conn, ok := m.GetAgent(agentID)
	if !ok {
		return ErrAgentNotFound
	}

	conn.SetStatus(AgentStatusConnected)
	conn.SetStream(stream)
	return nil
}

func (m *Manager) SendCommand(ctx context.Context, agentID string, cmdType pb.CommandType, params map[string]string, timeout time.Duration) (*pb.CommandResponse, error) {
	return m.SendCommandWithID(ctx, uuid.New().String(), agentID, cmdType, params, timeout)
}

func (m *Manager) SendCommandWithID(ctx context.Context, commandID, agentID string, cmdType pb.CommandType, params map[string]string, timeout time.Duration) (*pb.CommandResponse, error) {
	if commandID == "" {
		commandID = uuid.New().String()
	}
	conn, ok := m.GetAgent(agentID)
	if !ok {
		return nil, ErrAgentNotFound
	}

	if conn.GetStatus() != AgentStatusConnected {
		return nil, ErrAgentNotConnected
	}

	stream := conn.waitForStream(2 * time.Second)
	if stream == nil {
		return nil, ErrStreamNotAvailable
	}
	params = m.enrichParams(ctx, agentID, cmdType, params)

	cmdCtx := &CommandContext{
		CommandID:  commandID,
		AgentID:    agentID,
		Type:       cmdType,
		Parameters: params,
		Timeout:    timeout,
		CreatedAt:  time.Now(),
		ResultChan: make(chan *pb.CommandResponse, 1),
	}

	m.commands.Store(commandID, cmdCtx)
	defer m.commands.Delete(commandID)

	cmdReq := &pb.CommandRequest{
		CommandId:  commandID,
		Type:       cmdType,
		Parameters: params,
		Timeout:    int32(timeout.Seconds()),
	}

	if err := conn.sendCommand(stream, cmdReq); err != nil {
		return nil, err
	}

	select {
	case result := <-cmdCtx.ResultChan:
		return result, nil
	case <-time.After(timeout):
		cmdCtx.MarkDone()
		return nil, ErrCommandTimeout
	case <-ctx.Done():
		cmdCtx.MarkDone()
		return nil, ctx.Err()
	}
}

func (m *Manager) SendCommandAsync(agentID string, cmdType pb.CommandType, params map[string]string, timeout time.Duration) (string, error) {
	conn, ok := m.GetAgent(agentID)
	if !ok {
		return "", ErrAgentNotFound
	}

	if conn.GetStatus() != AgentStatusConnected {
		return "", ErrAgentNotConnected
	}

	stream := conn.waitForStream(2 * time.Second)
	if stream == nil {
		return "", ErrStreamNotAvailable
	}
	params = m.enrichParams(context.Background(), agentID, cmdType, params)

	commandID := uuid.New().String()

	cmdCtx := &CommandContext{
		CommandID:    commandID,
		AgentID:      agentID,
		Type:         cmdType,
		Parameters:   params,
		Timeout:      timeout,
		CreatedAt:    time.Now(),
		LastStatus:   pb.CommandStatus_RUNNING,
		LastProgress: 0,
		LastOutput:   "Command sent, waiting for response",
	}

	m.commands.Store(commandID, cmdCtx)

	cmdReq := &pb.CommandRequest{
		CommandId:  commandID,
		Type:       cmdType,
		Parameters: params,
		Timeout:    int32(timeout.Seconds()),
	}

	if err := conn.sendCommand(stream, cmdReq); err != nil {
		m.commands.Delete(commandID)
		return "", err
	}

	return commandID, nil
}

func (m *Manager) HandleCommandResponse(resp *pb.CommandResponse) {
	cmdCtxVal, ok := m.commands.Load(resp.CommandId)
	if !ok {
		return
	}

	cmdCtx := cmdCtxVal.(*CommandContext)

	if cmdCtx.IsDone() {
		return
	}

	cmdCtx.mu.Lock()
	cmdCtx.LastStatus = resp.Status
	cmdCtx.LastProgress = resp.Progress
	cmdCtx.LastOutput = resp.Output
	cmdCtx.LastError = resp.Error
	cmdCtx.mu.Unlock()

	isTerminal := resp.Status == pb.CommandStatus_SUCCESS ||
		resp.Status == pb.CommandStatus_FAILED ||
		resp.Status == pb.CommandStatus_CANCELLED

	if isTerminal && cmdCtx.ResultChan != nil {
		select {
		case cmdCtx.ResultChan <- resp:
		default:
		}
	}

	if isTerminal {
		cmdCtx.MarkDone()
		go func(commandID string) {
			time.Sleep(5 * time.Minute)
			m.commands.Delete(commandID)
		}(resp.CommandId)
	}
}

func (m *Manager) GetCommand(commandID string) (*CommandContext, bool) {
	if cmdCtx, ok := m.commands.Load(commandID); ok {
		return cmdCtx.(*CommandContext), true
	}
	return nil, false
}

func (m *Manager) GetCommandStatus(commandID string) (status string, progress int, message string, err error) {
	cmdCtx, ok := m.GetCommand(commandID)
	if !ok {
		return "", 0, "", ErrAgentNotFound
	}

	cmdCtx.mu.RLock()
	defer cmdCtx.mu.RUnlock()

	var statusStr string
	switch cmdCtx.LastStatus {
	case pb.CommandStatus_PENDING:
		statusStr = "pending"
	case pb.CommandStatus_RUNNING:
		statusStr = "running"
	case pb.CommandStatus_SUCCESS:
		statusStr = "success"
	case pb.CommandStatus_FAILED:
		statusStr = "failed"
	case pb.CommandStatus_CANCELLED:
		statusStr = "cancelled"
	default:
		statusStr = "unknown"
	}

	msg := cmdCtx.LastOutput
	if cmdCtx.LastError != "" {
		msg = cmdCtx.LastError
	}

	return statusStr, int(cmdCtx.LastProgress), msg, nil
}

func (m *Manager) HandleDisconnect(agentID string) {
	conn, ok := m.GetAgent(agentID)
	if !ok {
		return
	}

	conn.SetStatus(AgentStatusDisconnected)
	conn.SetStream(nil)

	ctx := context.Background()
	logger.Info(ctx, "agent disconnected",
		zap.String("agent_id", agentID),
		zap.Uint("host_id", conn.HostID),
		zap.String("ip", conn.IPAddress),
	)

	if m.hostUpdater != nil {
		_ = m.hostUpdater.MarkHostOffline(ctx, agentID)
	}
}

func (m *Manager) RemoveAgentStream(agentID string, stream grpc.BidiStreamingServer[pb.CommandResponse, pb.CommandRequest]) bool {
	conn, ok := m.GetAgent(agentID)
	if !ok {
		return false
	}

	conn.mu.Lock()
	defer conn.mu.Unlock()
	if conn.Stream == stream {
		conn.Stream = nil
		conn.Status = AgentStatusDisconnected
		return true
	}
	return false
}

func (m *Manager) heartbeatChecker(ctx context.Context) {
	ticker := time.NewTicker(m.config.CheckInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			m.checkHeartbeatTimeouts(ctx)
		case <-m.stopChan:
			return
		case <-ctx.Done():
			return
		}
	}
}

func (m *Manager) checkHeartbeatTimeouts(ctx context.Context) {
	m.agents.Range(func(key, value any) bool {
		conn := value.(*AgentConnection)

		if conn.GetStatus() != AgentStatusConnected {
			return true
		}

		if !conn.IsOnline(m.config.HeartbeatTimeout) {
			conn.SetStatus(AgentStatusOffline)
			logger.Warn(ctx, "agent marked offline due to heartbeat timeout",
				zap.String("agent_id", conn.AgentID),
				zap.Uint("host_id", conn.HostID),
				zap.String("ip", conn.IPAddress),
				zap.Duration("timeout", m.config.HeartbeatTimeout),
			)

			if m.hostUpdater != nil {
				_ = m.hostUpdater.MarkHostOffline(ctx, conn.AgentID)
			}
		}

		return true
	})
}

func (m *Manager) GetConfig() *ManagerConfig {
	return m.config
}
