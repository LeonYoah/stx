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

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"go.uber.org/zap"

	pb "github.com/LeonYoah/stx/agent"
	"github.com/LeonYoah/stx/agent/internal/collector"
	"github.com/LeonYoah/stx/agent/internal/config"
	agentdiagnostics "github.com/LeonYoah/stx/agent/internal/diagnostics"
	"github.com/LeonYoah/stx/agent/internal/discovery"
	"github.com/LeonYoah/stx/agent/internal/executor"
	agentgrpc "github.com/LeonYoah/stx/agent/internal/grpc"
	"github.com/LeonYoah/stx/agent/internal/installer"
	"github.com/LeonYoah/stx/agent/internal/javaenv"
	"github.com/LeonYoah/stx/agent/internal/logger"
	"github.com/LeonYoah/stx/agent/internal/logtime"
	"github.com/LeonYoah/stx/agent/internal/monitor"
	"github.com/LeonYoah/stx/agent/internal/process"
	"github.com/LeonYoah/stx/agent/internal/restart"
	"github.com/LeonYoah/stx/agent/internal/selfupdate"
	"github.com/LeonYoah/stx/internal/processidentity"
	"github.com/LeonYoah/stx/internal/seatunnel"
	stxversion "github.com/LeonYoah/stx/internal/version"
)

var agentLogTimestampPattern = regexp.MustCompile(`\b(\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}(?:,\d{3})?)\b`)

type Agent struct {
	config *config.Config

	ctx context.Context

	cancel context.CancelFunc

	grpcClient *agentgrpc.Client

	executor *executor.CommandExecutor

	processManager *process.ProcessManager

	metricsCollector *collector.MetricsCollector

	installerManager *installer.InstallerManager

	processMonitor *monitor.ProcessMonitor

	matchSeaTunnelProcess func(context.Context, int, string, string) (bool, error)

	findSeaTunnelProcess func(context.Context, string, string) (int, string, error)

	autoRestarter *restart.AutoRestarter

	eventReporter *monitor.EventReporter

	errorCollector *agentdiagnostics.Collector

	wg sync.WaitGroup

	registerMu sync.Mutex

	registeredCh   chan struct{}
	registeredOnce sync.Once

	selfUpdateMu sync.Mutex

	heartbeatIntervalNs atomic.Int64

	running bool

	mu sync.RWMutex
}

func NewAgent(cfg *config.Config) *Agent {
	ctx, cancel := context.WithCancel(context.Background())

	pm := process.NewProcessManager()

	mc := collector.NewMetricsCollector(pm)

	exec := executor.NewCommandExecutor()

	grpcClient := agentgrpc.NewClient(cfg)

	im := installer.NewInstallerManager()

	packageDir := cfg.SeaTunnel.EffectivePackageDir()
	im.SetLocalPackageDir(packageDir)
	executor.GetPackageTransferManager().SetDirectories(filepath.Join(packageDir, ".tmp", "packages"), packageDir)
	executor.SetPackageStreamOpener(func(ctx context.Context, transferID string, offset int64) (executor.PackageChunkStream, error) {
		return grpcClient.OpenPackageStream(ctx, transferID, offset)
	})

	pmon := monitor.NewProcessMonitor()

	ar := restart.NewAutoRestarter(pm)

	er := monitor.NewEventReporter(nil)

	ec := agentdiagnostics.NewCollector(grpcClient)

	agent := &Agent{
		config:                cfg,
		ctx:                   ctx,
		cancel:                cancel,
		grpcClient:            grpcClient,
		executor:              exec,
		processManager:        pm,
		metricsCollector:      mc,
		installerManager:      im,
		processMonitor:        pmon,
		matchSeaTunnelProcess: process.MatchesSeaTunnelProcess,
		findSeaTunnelProcess:  process.FindSeaTunnelProcess,
		autoRestarter:         ar,
		eventReporter:         er,
		errorCollector:        ec,
		registeredCh:          make(chan struct{}),
	}
	agent.heartbeatIntervalNs.Store(int64(cfg.Heartbeat.Interval))
	return agent
}

func (a *Agent) Run() error {
	a.mu.Lock()
	if a.running {
		a.mu.Unlock()
		return fmt.Errorf("agent is already running")
	}
	a.running = true
	a.mu.Unlock()

	ctx := a.ctx
	logger.Info(ctx, "agent starting",
		zap.String("version", stxversion.Version),
		zap.String("commit", stxversion.GitCommit),
		zap.String("build_time", stxversion.BuildTime),
		zap.Strings("control_plane", a.config.ControlPlane.Addresses),
		zap.Duration("heartbeat_interval", a.config.Heartbeat.Interval),
		zap.String("log_level", a.config.Log.Level),
		zap.String("log_format", a.config.Log.Format),
	)

	if err := a.processManager.Start(a.ctx); err != nil {
		return fmt.Errorf("failed to start process manager: %w", err)
	}

	a.processManager.SetEventHandler(a.handleProcessEvent)

	a.setupProcessMonitor()
	if err := a.processMonitor.Start(a.ctx); err != nil {
		logger.Warn(ctx, "failed to start process monitor", zap.Error(err))
	}

	a.eventReporter.Start()
	a.registerCommandHandlers()

	if err := a.connectToControlPlane(); err != nil {
		return fmt.Errorf("failed to connect to Control Plane: %w", err)
	}

	if err := a.registerWithControlPlane(); err != nil {
		return fmt.Errorf("failed to register with Control Plane: %w", err)
	}

	a.startBackgroundServices()

	logger.Info(ctx, "agent started",
		zap.String("agent_id", a.grpcClient.GetAgentID()),
		zap.String("version", stxversion.Version),
	)

	<-a.ctx.Done()

	return nil
}

func (a *Agent) setupProcessMonitor() {
	a.processMonitor.SetEventHandler(func(event *monitor.ProcessEvent) {
		ctx := context.Background()
		logger.InfoF(ctx, "[Agent] Process event: type=%s, name=%s, pid=%d", event.Type, event.Name, event.PID)

		go a.reportProcessEvent(event)
	})

	a.processMonitor.SetCrashHandler(func(proc *monitor.TrackedProcess) {
		ctx := context.Background()
		logger.ErrorF(ctx, "[Agent] Process crashed: %s (PID: %d), triggering auto restart", proc.Name, proc.PID)
		if err := a.autoRestarter.OnProcessCrashed(proc); err != nil {
			logger.ErrorF(ctx, "[Agent] Auto restart failed: %v", err)
		}
	})

	a.autoRestarter.SetCallback(func(processName string, success bool, err error) {
		ctx := context.Background()
		if !success {
			proc := a.processMonitor.GetTrackedProcess(processName)
			if proc != nil {
				event := &monitor.ProcessEvent{
					Type:      monitor.EventRestartFailed,
					PID:       proc.PID,
					Name:      processName,
					Timestamp: time.Now(),
					Details: map[string]interface{}{
						"install_dir": proc.InstallDir,
						"role":        proc.Role,
						"error":       err.Error(),
					},
				}
				go a.reportProcessEvent(event)
			}
			return
		}

		info, err := a.processManager.GetStatus(a.ctx, processName)
		if err != nil || info.PID <= 0 {
			logger.ErrorF(ctx, "[Agent] Failed to get new PID after restart: %v", err)
			return
		}

		a.processMonitor.UpdateProcessPID(processName, info.PID)

		proc := a.processMonitor.GetTrackedProcess(processName)
		installDir := ""
		role := ""
		if proc != nil {
			installDir = proc.InstallDir
			role = proc.Role
		}

		details := map[string]interface{}{
			"install_dir": installDir,
			"role":        role,
		}
		if commandID, requestID, ok := a.processMonitor.ConsumeManualFollowupAttribution(processName); ok {
			details["trigger"] = "manual_followup"
			if commandID != "" {
				details["command_id"] = commandID
			}
			if requestID != "" {
				details["request_id"] = requestID
			}
		}
		event := &monitor.ProcessEvent{
			Type:      monitor.EventRestarted,
			PID:       info.PID,
			Name:      processName,
			Timestamp: time.Now(),
			Details:   details,
		}
		go a.reportProcessEvent(event)

		logger.InfoF(ctx, "[Agent] Process restarted: %s (new PID: %d)", processName, info.PID)
	})
}

func (a *Agent) reportProcessEvent(event *monitor.ProcessEvent) {
	ctx := a.ctx
	if !a.grpcClient.IsConnected() {
		logger.WarnF(ctx, "[Agent] Not connected, caching event")
		a.eventReporter.ReportEvent(event)
		return
	}

	var eventType pb.ProcessEventType
	switch event.Type {
	case monitor.EventStarted:
		eventType = pb.ProcessEventType_PROCESS_STARTED
	case monitor.EventStopped:
		eventType = pb.ProcessEventType_PROCESS_STOPPED
	case monitor.EventCrashed:
		eventType = pb.ProcessEventType_PROCESS_CRASHED
	case monitor.EventRestarted:
		eventType = pb.ProcessEventType_PROCESS_RESTARTED
	case monitor.EventRestartFailed:
		eventType = pb.ProcessEventType_PROCESS_RESTART_FAILED
	}

	installDir, role, details := extractProcessEventReportFields(event)

	report := &pb.ProcessEventReport{
		AgentId:     a.grpcClient.GetAgentID(),
		EventType:   eventType,
		Pid:         int32(event.PID),
		ProcessName: event.Name,
		InstallDir:  installDir,
		Role:        role,
		Timestamp:   event.Timestamp.UnixMilli(),
		Details:     details,
	}

	if err := a.grpcClient.ReportProcessEvent(a.ctx, report); err != nil {
		logger.ErrorF(ctx, "[Agent] Failed to report event, caching: %v", err)
		a.eventReporter.ReportEvent(event)
		return
	}

	logger.InfoF(ctx, "[Agent] Event reported to Control Plane: type=%s, name=%s, pid=%d", event.Type, event.Name, event.PID)
}

func extractProcessEventReportFields(event *monitor.ProcessEvent) (installDir, role string, details map[string]string) {
	details = make(map[string]string)
	if event == nil || event.Details == nil {
		return "", "", details
	}
	for key, value := range event.Details {
		details[key] = fmt.Sprint(value)
	}
	if dir, ok := event.Details["install_dir"].(string); ok {
		installDir = dir
	}
	if r, ok := event.Details["role"].(string); ok {
		role = r
	}
	return installDir, role, details
}

func (a *Agent) connectToControlPlane() error {
	ctx := a.ctx
	connectCtx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
	defer cancel()

	if err := a.grpcClient.Connect(connectCtx); err != nil {
		logger.Warn(ctx, "initial control plane connection failed, retrying in background", zap.Error(err))

		a.wg.Add(1)
		go func() {
			defer a.wg.Done()
			if err := a.grpcClient.TryReconnect(a.ctx); err != nil {
				if errors.Is(err, agentgrpc.ErrReconnectInProgress) {
					return
				}
				logger.ErrorF(ctx, "Reconnection failed: %v", err)
				return
			}
			if err := a.registerWithControlPlane(); err != nil {
				logger.ErrorF(ctx, "Re-registration failed: %v", err)
			}
		}()
		return nil
	}

	logger.InfoF(ctx, "Connected to Control Plane")
	return nil
}

func (a *Agent) registerWithControlPlane() error {
	a.registerMu.Lock()
	defer a.registerMu.Unlock()

	ctx := a.ctx
	if !a.grpcClient.IsConnected() {
		logger.WarnF(ctx, "Not connected yet, registration will happen after connection")
		return nil
	}

	sysInfo := a.metricsCollector.GetSystemInfo()
	hostname := a.metricsCollector.GetHostname()
	ipAddress := a.resolveAgentIP()
	localIPs := a.collectLocalIPAddresses(ipAddress)

	req := &pb.RegisterRequest{
		AgentId:      a.config.Agent.ID,
		Hostname:     hostname,
		IpAddress:    ipAddress,
		OsType:       runtime.GOOS,
		Arch:         runtime.GOARCH,
		AgentVersion: stxversion.Version,
		SystemInfo:   sysInfo,
		HostId:       a.config.Agent.HostID,
		IpAddresses:  localIPs,
	}

	resp, err := a.grpcClient.Register(a.ctx, req)
	if err != nil {
		return fmt.Errorf("registration failed: %w", err)
	}

	if !resp.Success {
		return fmt.Errorf("registration rejected: %s", resp.Message)
	}

	a.grpcClient.SetAgentID(resp.AssignedId)
	a.markRegistered()

	logger.InfoF(ctx, "Registered successfully with ID: %s", resp.AssignedId)

	if a.errorCollector != nil {
		if cursors, err := a.grpcClient.GetDiagnosticsLogCursors(ctx); err != nil {
			logger.WarnF(ctx, "[Diagnostics] Failed to load diagnostics cursors: %v", err)
		} else if cursors != nil {
			loaded := 0
			for _, item := range cursors.Cursors {
				if item == nil {
					continue
				}
				key := strings.TrimSpace(item.InstallDir) + "::" + strings.TrimSpace(item.Role) + "::" + strings.TrimSpace(item.SourceFile)
				if strings.TrimSpace(item.SourceFile) == "" || strings.TrimSpace(item.InstallDir) == "" || strings.TrimSpace(item.Role) == "" {
					continue
				}
				a.errorCollector.SetInitialCursor(key, item.Offset)
				loaded++
			}
			if loaded > 0 {
				logger.InfoF(ctx, "[Diagnostics] Loaded %d diagnostics cursors", loaded)
			}
		}
	}

	a.setupEventReporter()

	if resp.Config != nil {
		a.applyRemoteConfig(resp.Config)
	}

	return nil
}

func (a *Agent) resolveAgentIP() string {
	if configuredIP := strings.TrimSpace(a.config.Agent.IP); configuredIP != "" {
		logger.InfoF(a.ctx, "Using manually configured Agent IP: %s", configuredIP)
		return configuredIP
	}

	for _, addr := range a.config.ControlPlane.Addresses {
		if outbound := a.metricsCollector.GetOutboundIP(addr); outbound != "" {
			if outbound != "127.0.0.1" && outbound != "::1" {
				logger.InfoF(a.ctx, "Detected outbound IP towards Control Plane (%s): %s", addr, outbound)
				return outbound
			}
		}
	}

	fallbackIP := a.metricsCollector.GetIPAddress()
	if fallbackIP != "" {
		return fallbackIP
	}

	return "127.0.0.1"
}

func (a *Agent) collectLocalIPAddresses(primaryIP string) []string {
	ips := a.metricsCollector.ListLocalIPAddresses()
	primaryIP = strings.TrimSpace(primaryIP)
	if primaryIP == "" || primaryIP == "127.0.0.1" || primaryIP == "::1" || primaryIP == "localhost" {
		return ips
	}
	for _, ip := range ips {
		if ip == primaryIP {
			return ips
		}
	}
	return append(ips, primaryIP)
}

func (a *Agent) setupEventReporter() {
	ctx := a.ctx
	agentID := a.grpcClient.GetAgentID()

	reportFunc := func(events []*monitor.ProcessEvent) error {
		for _, event := range events {
			var eventType pb.ProcessEventType
			switch event.Type {
			case monitor.EventStarted:
				eventType = pb.ProcessEventType_PROCESS_STARTED
			case monitor.EventStopped:
				eventType = pb.ProcessEventType_PROCESS_STOPPED
			case monitor.EventCrashed:
				eventType = pb.ProcessEventType_PROCESS_CRASHED
			case monitor.EventRestarted:
				eventType = pb.ProcessEventType_PROCESS_RESTARTED
			case monitor.EventRestartFailed:
				eventType = pb.ProcessEventType_PROCESS_RESTART_FAILED
			}

			installDir, role, details := extractProcessEventReportFields(event)

			report := &pb.ProcessEventReport{
				AgentId:     agentID,
				EventType:   eventType,
				Pid:         int32(event.PID),
				ProcessName: event.Name,
				InstallDir:  installDir,
				Role:        role,
				Timestamp:   event.Timestamp.UnixMilli(),
				Details:     details,
			}

			if err := a.grpcClient.ReportProcessEvent(a.ctx, report); err != nil {
				logger.ErrorF(ctx, "[Agent] Failed to report event: %v", err)
				return err
			}
			logger.InfoF(ctx, "[Agent] Event reported: type=%s, name=%s, pid=%d", event.Type, event.Name, event.PID)
		}
		return nil
	}

	a.eventReporter.SetReportFunc(reportFunc)
	logger.InfoF(ctx, "[Agent] Event reporter configured")
}

func (a *Agent) applyRemoteConfig(cfg *pb.AgentConfig) {
	ctx := a.ctx
	logger.InfoF(ctx, "Received remote config from Control Plane: HeartbeatInterval=%d seconds", cfg.HeartbeatInterval)
	logger.InfoF(ctx, "Current local heartbeat interval: %v", a.config.Heartbeat.Interval)

	configChanged := false

	if cfg.HeartbeatInterval > 0 {
		newInterval := time.Duration(cfg.HeartbeatInterval) * time.Second
		if a.config.Heartbeat.Interval != newInterval {
			a.config.Heartbeat.Interval = newInterval
			a.heartbeatIntervalNs.Store(int64(newInterval))
			configChanged = true
			logger.InfoF(ctx, "Applied heartbeat interval from Control Plane: %v", newInterval)
		}
	} else {
		logger.WarnF(ctx, "Remote HeartbeatInterval is 0 or negative, keeping local config")
	}

	if configChanged {
		if err := a.persistConfigToFile(); err != nil {
			logger.WarnF(ctx, "Warning: Failed to persist config to file: %v", err)
		} else {
			logger.InfoF(ctx, "Config persisted to local file")
		}
	}
}

func (a *Agent) persistConfigToFile() error {
	ctx := a.ctx
	configPath := config.DefaultConfigPath

	content, err := os.ReadFile(configPath)
	if err != nil {
		return fmt.Errorf("failed to read config file: %w", err)
	}

	lines := strings.Split(string(content), "\n")
	inHeartbeatSection := false
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.Contains(strings.ToLower(trimmed), "heartbeat") {
			inHeartbeatSection = true
			continue
		}
		if inHeartbeatSection && len(trimmed) > 0 && !strings.HasPrefix(trimmed, "#") && !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") {
			inHeartbeatSection = false
		}
		if inHeartbeatSection && strings.HasPrefix(trimmed, "interval:") {
			indent := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
			lines[i] = fmt.Sprintf("%sinterval: %s", indent, a.config.Heartbeat.Interval.String())
			logger.InfoF(ctx, "Updated config line: %s", lines[i])
			break
		}
	}

	newContent := strings.Join(lines, "\n")
	if err := os.WriteFile(configPath, []byte(newContent), 0644); err != nil {
		return fmt.Errorf("failed to write config file: %w", err)
	}

	return nil
}

func (a *Agent) startBackgroundServices() {
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		a.runHeartbeatLoop()
	}()

	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		a.runHostMetricsLoop()
	}()

	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		a.runCommandStreamLoop()
	}()

	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		a.runConnectionMonitor()
	}()

	if a.errorCollector != nil {
		a.errorCollector.Start(a.ctx)
		a.updateDiagnosticsTargets(a.ctx)
	}
}

func (a *Agent) currentHeartbeatInterval() time.Duration {
	interval := time.Duration(a.heartbeatIntervalNs.Load())
	if interval <= 0 {
		interval = 10 * time.Second
	}
	return interval
}

func (a *Agent) runHeartbeatLoop() {
	ctx := a.ctx
	interval := a.currentHeartbeatInterval()

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	logger.InfoF(ctx, "Heartbeat loop started with interval: %v", interval)

	for {
		select {
		case <-a.ctx.Done():
			logger.InfoF(ctx, "Heartbeat loop stopped")
			return
		case <-ticker.C:
			if next := a.currentHeartbeatInterval(); next != interval {
				interval = next
				ticker.Reset(interval)
				logger.InfoF(ctx, "Heartbeat interval updated to: %v", interval)
			}
			a.sendHeartbeat()
		}
	}
}

func (a *Agent) sendHeartbeat() {
	ctx := a.ctx
	if !a.grpcClient.IsConnected() {
		return
	}

	usage, _ := a.metricsCollector.Collect()

	trackedProcesses := a.processMonitor.GetAllTrackedProcesses()
	processes := make([]*pb.ProcessStatus, 0, len(trackedProcesses))
	for _, proc := range trackedProcesses {
		status := "stopped"
		reportedPID := 0
		alive := isProcessAlive(proc.PID)
		if alive && proc.InstallDir != "" {
			if matched, matchErr := process.MatchesSeaTunnelProcess(a.ctx, proc.PID, proc.InstallDir, proc.Role); matchErr == nil {
				alive = matched
			}
		}
		cpuUsage := float64(0)
		memUsage := int64(0)
		if alive {
			status = "running"
			reportedPID = proc.PID
			cpuUsage, memUsage = getProcessMetrics(proc.PID)
		}

		processes = append(processes, &pb.ProcessStatus{
			Name:        proc.Name,
			Pid:         int32(reportedPID),
			Status:      status,
			CpuUsage:    cpuUsage,
			MemoryUsage: memUsage,
		})
	}

	_, err := a.grpcClient.SendHeartbeat(a.ctx, usage, processes)
	if err != nil {
		logger.ErrorF(ctx, "Heartbeat failed: %v", err)
		if a.metricsCollector != nil {
			a.metricsCollector.RecordHeartbeatFailure()
		}

		if isNotFoundError(err) {
			logger.WarnF(ctx, "Agent not found on Control Plane, re-registering...")
			go func() {
				ctx := context.Background()
				if regErr := a.registerWithControlPlane(); regErr != nil {
					logger.ErrorF(ctx, "Re-registration failed: %v", regErr)
				}
			}()
			return
		}

		if agentgrpc.IsTransportError(err) {
			logger.WarnF(ctx, "Heartbeat transport error, triggering fast reconnect...")
			a.grpcClient.MarkDisconnected()
			a.triggerReconnectAndRegister()
		}
		return
	}
}

const (
	hostMetricsCollectTimeout = 8 * time.Second
	hostMetricsReportTimeout  = 5 * time.Second
)

func (a *Agent) runHostMetricsLoop() {
	ctx := a.ctx
	interval := a.currentHeartbeatInterval()

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	logger.InfoF(ctx, "Host metrics loop started with interval: %v", interval)

	for {
		select {
		case <-a.ctx.Done():
			logger.InfoF(ctx, "Host metrics loop stopped")
			return
		case <-ticker.C:
			if next := a.currentHeartbeatInterval(); next != interval {
				interval = next
				ticker.Reset(interval)
				logger.InfoF(ctx, "Host metrics interval updated to: %v", interval)
			}
			if !a.grpcClient.IsConnected() {
				continue
			}
			collectCtx, collectCancel := context.WithTimeout(ctx, hostMetricsCollectTimeout)
			samples := a.metricsCollector.CollectHostMetrics(collectCtx)
			collectCancel()
			if len(samples) == 0 {
				continue
			}
			reportCtx, reportCancel := context.WithTimeout(ctx, hostMetricsReportTimeout)
			_, err := a.grpcClient.ReportHostMetrics(reportCtx, samples)
			reportCancel()
			if err != nil && !isUnimplementedError(err) && !isNotFoundError(err) {
				logger.WarnF(ctx, "Host metrics report failed: %v", err)
			}
		}
	}
}

func (a *Agent) triggerReconnectAndRegister() {
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		ctx := context.Background()
		if err := a.grpcClient.TryReconnect(a.ctx); err != nil {
			if errors.Is(err, agentgrpc.ErrReconnectInProgress) {
				return
			}
			logger.ErrorF(ctx, "Reconnection failed: %v", err)
			return
		}
		if err := a.registerWithControlPlane(); err != nil {
			logger.ErrorF(ctx, "Re-registration failed: %v", err)
		}
	}()
}

func (a *Agent) runCommandStreamLoop() {
	ctx := a.ctx
	logger.InfoF(ctx, "Command stream loop started")

	for {
		select {
		case <-a.ctx.Done():
			logger.InfoF(ctx, "Command stream loop stopped")
			return
		default:
		}

		if !a.grpcClient.IsConnected() {
			time.Sleep(1 * time.Second)
			continue
		}

		err := a.grpcClient.StartCommandStream(a.ctx, a.handleCommand)
		if err != nil {
			logger.ErrorF(ctx, "Command stream error: %v, will retry...", err)

			if isNotFoundError(err) {
				logger.WarnF(ctx, "Agent not found on Control Plane, re-registering...")
				if regErr := a.registerWithControlPlane(); regErr != nil {
					logger.ErrorF(ctx, "Re-registration failed: %v", regErr)
				}
				time.Sleep(1 * time.Second)
				continue
			}

			if agentgrpc.IsTransportError(err) {
				logger.WarnF(ctx, "Command stream transport error, triggering fast reconnect...")
				a.grpcClient.MarkDisconnected()
				a.triggerReconnectAndRegister()
				time.Sleep(1 * time.Second)
				continue
			}

			time.Sleep(5 * time.Second)
		}
	}
}

func (a *Agent) handleCommand(ctx context.Context, cmd *pb.CommandRequest) (*pb.CommandResponse, error) {
	startedAt := time.Now()
	cmdFields := []zap.Field{
		zap.String("command_id", cmd.CommandId),
		zap.String("command_type", cmd.Type.String()),
	}
	if subCmd := strings.TrimSpace(cmd.Parameters["sub_command"]); subCmd != "" {
		cmdFields = append(cmdFields, zap.String("sub_command", subCmd))
	}
	ctx = logger.WithFields(ctx, cmdFields...)
	logger.Info(ctx, "agent command received")

	reporter := &executor.CallbackReporter{
		CommandID: cmd.CommandId,
		Callback: func(commandID string, progress int32, output string) error {
			resp := executor.CreateProgressResponse(commandID, progress, output)
			return a.grpcClient.ReportCommandResult(ctx, resp)
		},
	}

	resp, err := a.executor.Execute(ctx, cmd, reporter)
	elapsedMs := time.Since(startedAt).Milliseconds()
	if a.metricsCollector != nil {
		result := "success"
		if err != nil || resp == nil || resp.Status == pb.CommandStatus_FAILED {
			result = "failed"
		}
		a.metricsCollector.RecordCommandResult(cmd.Type.String(), result)
	}
	if err != nil {
		logger.Error(ctx, "agent command failed",
			zap.Int64("elapsed_ms", elapsedMs),
			zap.Error(err),
		)
	} else if resp == nil {
		logger.Warn(ctx, "agent command returned nil response",
			zap.Int64("elapsed_ms", elapsedMs),
		)
	} else if resp.Status == pb.CommandStatus_FAILED {
		reason := resp.Error
		if reason == "" {
			reason = "unknown"
		}
		logger.Warn(ctx, "agent command completed with failure",
			zap.String("status", resp.Status.String()),
			zap.String("reason", reason),
			zap.Int64("elapsed_ms", elapsedMs),
		)
	} else {
		logger.Info(ctx, "agent command completed",
			zap.String("status", resp.Status.String()),
			zap.Int64("elapsed_ms", elapsedMs),
		)
	}

	return resp, err
}

func (a *Agent) runConnectionMonitor() {
	ctx := a.ctx
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	logger.InfoF(ctx, "Connection monitor started")

	for {
		select {
		case <-a.ctx.Done():
			logger.InfoF(ctx, "Connection monitor stopped")
			return
		case <-ticker.C:
			if !a.grpcClient.IsConnected() {
				logger.WarnF(ctx, "Connection lost, attempting reconnection...")
				a.triggerReconnectAndRegister()
			}
		}
	}
}

func (a *Agent) handleProcessEvent(name string, event process.ProcessEvent, info *process.ProcessInfo) {
	ctx := a.ctx
	logger.InfoF(ctx, "Process event: %s - %s (PID: %d, Status: %s)", name, event, info.PID, info.Status)

}

func (a *Agent) registerCommandHandlers() {
	ctx := a.ctx
	a.executor.RegisterHandler(pb.CommandType_PRECHECK, a.handlePrecheckCommand)

	a.executor.RegisterHandler(pb.CommandType_INSTALL, a.handleInstallCommand)
	a.executor.RegisterHandler(pb.CommandType_UNINSTALL, a.handleUninstallCommand)
	a.executor.RegisterHandler(pb.CommandType_UPGRADE, a.handleUpgradeCommand)

	a.executor.RegisterHandler(pb.CommandType_START, a.handleStartCommand)
	a.executor.RegisterHandler(pb.CommandType_STOP, a.handleStopCommand)
	a.executor.RegisterHandler(pb.CommandType_RESTART, a.handleRestartCommand)
	a.executor.RegisterHandler(pb.CommandType_STATUS, a.handleStatusCommand)

	a.executor.RegisterHandler(pb.CommandType_COLLECT_LOGS, a.handleCollectLogsCommand)
	a.executor.RegisterHandler(pb.CommandType_THREAD_DUMP, a.handleThreadDumpCommand)
	a.executor.RegisterHandler(pb.CommandType_THREAD_CPU, a.handleThreadCPUCommand)
	a.executor.RegisterHandler(pb.CommandType_GC_STAT, a.handleGCStatCommand)
	a.executor.RegisterHandler(pb.CommandType_VM_INFO, a.handleVMInfoCommand)
	a.executor.RegisterHandler(pb.CommandType_JVM_DUMP, a.handleJVMDumpCommand)

	a.executor.RegisterHandler(pb.CommandType_DISCOVER_CLUSTERS, a.handleDiscoverClustersCommand)
	a.executor.RegisterHandler(pb.CommandType_UPDATE_MONITOR_CONFIG, a.handleUpdateMonitorConfigCommand)
	a.executor.RegisterHandler(pb.CommandType_REMOVE_INSTALL_DIR, a.handleRemoveInstallDirCommand)

	executor.InitPluginManager(a.config.SeaTunnel.InstallDir)
	if manager := executor.GetPluginManager(); manager != nil {
		manager.SetTempDir(filepath.Join(a.config.SeaTunnel.EffectivePackageDir(), ".tmp", "plugins"))
	}
	executor.RegisterPluginHandlers(a.executor)

	executor.RegisterPackageHandlers(a.executor)

	configHandlers := executor.NewConfigHandlers()
	configHandlers.RegisterHandlers(a.executor)

	logger.InfoF(ctx, "Registered %d command handlers", len(a.executor.GetRegisteredTypes()))
}

func (a *Agent) handlePrecheckCommand(ctx context.Context, cmd *pb.CommandRequest, reporter executor.ProgressReporter) (*pb.CommandResponse, error) {
	subCommand := cmd.Parameters["sub_command"]
	if subCommand != "" && subCommand != "full" {
		return executor.HandlePrecheckCommand(ctx, cmd, reporter)
	}

	reporter.Report(10, "Starting precheck...")

	params := &installer.PrecheckParams{
		InstallDir:     getParamString(cmd.Parameters, "install_dir", "/opt/seatunnel"),
		MinMemoryMB:    int64(getParamInt(cmd.Parameters, "min_memory_mb", 4096)),
		MinCPUCores:    getParamInt(cmd.Parameters, "min_cpu_cores", 2),
		MinDiskSpaceMB: int64(getParamInt(cmd.Parameters, "min_disk_mb", 10240)),
		Ports:          getParamIntSlice(cmd.Parameters, "required_ports", []int{5801, 8080}),
	}

	prechecker := installer.NewPrechecker(params)
	result, err := prechecker.RunAll(ctx)
	if err != nil {
		return executor.CreateErrorResponse(cmd.CommandId, err.Error()), err
	}

	reporter.Report(100, "Precheck completed")

	output := formatPrecheckResult(result)
	return executor.CreateSuccessResponse(cmd.CommandId, output), nil
}

func (a *Agent) handleInstallCommand(ctx context.Context, cmd *pb.CommandRequest, reporter executor.ProgressReporter) (*pb.CommandResponse, error) {
	reporter.Report(5, "Preparing installation...")

	version := getParamString(cmd.Parameters, "version", seatunnel.DefaultVersion())
	installDir := getParamString(cmd.Parameters, "install_dir", seatunnel.DefaultInstallDir(version))
	params := &installer.InstallParams{
		Version:        version,
		InstallDir:     installDir,
		DeploymentMode: installer.DeploymentMode(getParamString(cmd.Parameters, "deployment_mode", "hybrid")),
		NodeRole:       installer.NodeRole(getParamString(cmd.Parameters, "node_role", "master")),
		ClusterPort:    getParamInt(cmd.Parameters, "cluster_port", 5801),
		WorkerPort:     getParamInt(cmd.Parameters, "worker_port", 5802),
		HTTPPort:       getParamInt(cmd.Parameters, "http_port", 8080),
		JavaProxyPort:  getParamInt(cmd.Parameters, "java_proxy_port", 0),
		ClusterID:      getParamString(cmd.Parameters, "cluster_id", ""),
		ClusterName:    getParamString(cmd.Parameters, "cluster_name", ""),
	}
	if enableHTTPValue := strings.TrimSpace(getParamString(cmd.Parameters, "enable_http", "")); enableHTTPValue != "" {
		enableHTTP := strings.EqualFold(enableHTTPValue, "true")
		params.EnableHTTP = &enableHTTP
	}

	if dynamicSlotValue := strings.TrimSpace(getParamString(cmd.Parameters, "dynamic_slot", "")); dynamicSlotValue != "" {
		dynamicSlot := strings.EqualFold(dynamicSlotValue, "true")
		params.DynamicSlot = &dynamicSlot
	}
	if slotNumValue := strings.TrimSpace(getParamString(cmd.Parameters, "slot_num", "")); slotNumValue != "" {
		if slotNum, err := strconv.Atoi(slotNumValue); err == nil && slotNum > 0 {
			params.SlotNum = &slotNum
		}
	}
	if slotAllocationStrategy := strings.TrimSpace(getParamString(cmd.Parameters, "slot_allocation_strategy", "")); slotAllocationStrategy != "" {
		params.SlotAllocationStrategy = strings.ToUpper(slotAllocationStrategy)
	}
	if jobScheduleStrategy := strings.TrimSpace(getParamString(cmd.Parameters, "job_schedule_strategy", "")); jobScheduleStrategy != "" {
		params.JobScheduleStrategy = strings.ToUpper(jobScheduleStrategy)
	}
	if historyJobExpireValue := strings.TrimSpace(getParamString(cmd.Parameters, "history_job_expire_minutes", "")); historyJobExpireValue != "" {
		if historyJobExpireMinutes, err := strconv.Atoi(historyJobExpireValue); err == nil && historyJobExpireMinutes > 0 {
			params.HistoryJobExpireMinutes = &historyJobExpireMinutes
		}
	}
	if scheduledDeletionValue := strings.TrimSpace(getParamString(cmd.Parameters, "scheduled_deletion_enable", "")); scheduledDeletionValue != "" {
		scheduledDeletionEnable := strings.EqualFold(scheduledDeletionValue, "true")
		params.ScheduledDeletionEnable = &scheduledDeletionEnable
	}
	if jobLogMode := strings.TrimSpace(getParamString(cmd.Parameters, "job_log_mode", "")); jobLogMode != "" {
		params.JobLogMode = installer.JobLogMode(strings.ToLower(jobLogMode))
	}

	jvmHybridHeap := getParamInt(cmd.Parameters, "jvm_hybrid_heap", 0)
	jvmMasterHeap := getParamInt(cmd.Parameters, "jvm_master_heap", 0)
	jvmWorkerHeap := getParamInt(cmd.Parameters, "jvm_worker_heap", 0)
	logger.InfoF(ctx, "[Install] JVM params received: hybrid=%d, master=%d, worker=%d", jvmHybridHeap, jvmMasterHeap, jvmWorkerHeap)
	if jvmHybridHeap > 0 || jvmMasterHeap > 0 || jvmWorkerHeap > 0 {
		params.JVM = &installer.JVMConfig{
			HybridHeapSize: jvmHybridHeap,
			MasterHeapSize: jvmMasterHeap,
			WorkerHeapSize: jvmWorkerHeap,
		}
		logger.InfoF(ctx, "[Install] JVM config created: %+v", params.JVM)
	} else {
		logger.InfoF(ctx, "[Install] JVM config not created (all values are 0)")
	}

	checkpointStorageType := getParamString(cmd.Parameters, "checkpoint_storage_type", "")
	checkpointNamespace := getParamString(cmd.Parameters, "checkpoint_namespace", "")
	if checkpointStorageType != "" {
		params.Checkpoint = &installer.CheckpointConfig{
			StorageType: installer.CheckpointStorageType(checkpointStorageType),
			Namespace:   checkpointNamespace,
		}
		hdfsHost := getParamString(cmd.Parameters, "checkpoint_hdfs_host", "")
		if hdfsHost != "" {
			params.Checkpoint.HDFSNameNodeHost = hdfsHost
			params.Checkpoint.HDFSNameNodePort = getParamInt(cmd.Parameters, "checkpoint_hdfs_port", 8020)
		}
		kerberosPrincipal := getParamString(cmd.Parameters, "checkpoint_kerberos_principal", "")
		if kerberosPrincipal != "" {
			params.Checkpoint.KerberosPrincipal = kerberosPrincipal
		}
		kerberosKeytabPath := getParamString(cmd.Parameters, "checkpoint_kerberos_keytab_path", "")
		if kerberosKeytabPath != "" {
			params.Checkpoint.KerberosKeytabFilePath = kerberosKeytabPath
		}
		hdfsHAEnabled := getParamString(cmd.Parameters, "checkpoint_hdfs_ha_enabled", "")
		if hdfsHAEnabled == "true" {
			params.Checkpoint.HDFSHAEnabled = true
			params.Checkpoint.HDFSNameServices = getParamString(cmd.Parameters, "checkpoint_hdfs_name_services", "")
			params.Checkpoint.HDFSHANamenodes = getParamString(cmd.Parameters, "checkpoint_hdfs_ha_namenodes", "")
			params.Checkpoint.HDFSNamenodeRPCAddress1 = getParamString(cmd.Parameters, "checkpoint_hdfs_namenode_rpc_address_1", "")
			params.Checkpoint.HDFSNamenodeRPCAddress2 = getParamString(cmd.Parameters, "checkpoint_hdfs_namenode_rpc_address_2", "")
			params.Checkpoint.HDFSFailoverProxyProvider = getParamString(cmd.Parameters, "checkpoint_hdfs_failover_proxy_provider", "")
		}
		storageEndpoint := getParamString(cmd.Parameters, "checkpoint_storage_endpoint", "")
		storageBucket := getParamString(cmd.Parameters, "checkpoint_storage_bucket", "")
		if storageEndpoint != "" || storageBucket != "" {
			params.Checkpoint.StorageEndpoint = storageEndpoint
			params.Checkpoint.StorageBucket = storageBucket
			params.Checkpoint.StorageAccessKey = getParamString(cmd.Parameters, "checkpoint_storage_access_key", "")
			params.Checkpoint.StorageSecretKey = getParamString(cmd.Parameters, "checkpoint_storage_secret_key", "")
		}
		params.Checkpoint.HdfsSitePath = getParamString(cmd.Parameters, "checkpoint_hdfs_site_path", "")
		params.Checkpoint.S3CredentialsProvider = getParamString(cmd.Parameters, "checkpoint_s3_credentials_provider", "")
		logger.InfoF(ctx, "[Install] Checkpoint config created: type=%s, namespace=%s", checkpointStorageType, checkpointNamespace)
	}

	imapStorageType := getParamString(cmd.Parameters, "imap_storage_type", "")
	imapNamespace := getParamString(cmd.Parameters, "imap_namespace", "")
	if imapStorageType != "" {
		params.IMAP = &installer.IMAPConfig{
			StorageType: installer.IMAPStorageType(imapStorageType),
			Namespace:   imapNamespace,
		}
		imapHDFSHost := getParamString(cmd.Parameters, "imap_hdfs_host", "")
		if imapHDFSHost != "" {
			params.IMAP.HDFSNameNodeHost = imapHDFSHost
			params.IMAP.HDFSNameNodePort = getParamInt(cmd.Parameters, "imap_hdfs_port", 8020)
		}
		imapKerberosPrincipal := getParamString(cmd.Parameters, "imap_kerberos_principal", "")
		if imapKerberosPrincipal != "" {
			params.IMAP.KerberosPrincipal = imapKerberosPrincipal
		}
		imapKerberosKeytabPath := getParamString(cmd.Parameters, "imap_kerberos_keytab_path", "")
		if imapKerberosKeytabPath != "" {
			params.IMAP.KerberosKeytabFilePath = imapKerberosKeytabPath
		}
		if getParamString(cmd.Parameters, "imap_hdfs_ha_enabled", "") == "true" {
			params.IMAP.HDFSHAEnabled = true
			params.IMAP.HDFSNameServices = getParamString(cmd.Parameters, "imap_hdfs_name_services", "")
			params.IMAP.HDFSHANamenodes = getParamString(cmd.Parameters, "imap_hdfs_ha_namenodes", "")
			params.IMAP.HDFSNamenodeRPCAddress1 = getParamString(cmd.Parameters, "imap_hdfs_namenode_rpc_address_1", "")
			params.IMAP.HDFSNamenodeRPCAddress2 = getParamString(cmd.Parameters, "imap_hdfs_namenode_rpc_address_2", "")
			params.IMAP.HDFSFailoverProxyProvider = getParamString(cmd.Parameters, "imap_hdfs_failover_proxy_provider", "")
		}
		imapStorageEndpoint := getParamString(cmd.Parameters, "imap_storage_endpoint", "")
		imapStorageBucket := getParamString(cmd.Parameters, "imap_storage_bucket", "")
		if imapStorageEndpoint != "" || imapStorageBucket != "" {
			params.IMAP.StorageEndpoint = imapStorageEndpoint
			params.IMAP.StorageBucket = imapStorageBucket
			params.IMAP.StorageAccessKey = getParamString(cmd.Parameters, "imap_storage_access_key", "")
			params.IMAP.StorageSecretKey = getParamString(cmd.Parameters, "imap_storage_secret_key", "")
		}
		params.IMAP.HdfsSitePath = getParamString(cmd.Parameters, "imap_hdfs_site_path", "")
		params.IMAP.S3CredentialsProvider = getParamString(cmd.Parameters, "imap_s3_credentials_provider", "")
		logger.InfoF(ctx, "[Install] IMAP config created: type=%s, namespace=%s", imapStorageType, imapNamespace)
	}

	masterAddressesStr := getParamString(cmd.Parameters, "master_addresses", "")
	if masterAddressesStr != "" {
		params.MasterAddresses = strings.Split(masterAddressesStr, ",")
	}

	workerAddressesStr := getParamString(cmd.Parameters, "worker_addresses", "")
	if workerAddressesStr != "" {
		params.WorkerAddresses = strings.Split(workerAddressesStr, ",")
	}

	installMode := getParamString(cmd.Parameters, "install_mode", "online")
	if installMode == "offline" {
		params.Mode = installer.InstallModeOffline
	} else {
		params.Mode = installer.InstallModeOnline
	}

	packagePath := getParamString(cmd.Parameters, "package_path", "")
	if packagePath != "" {
		params.PackagePath = packagePath
		params.Mode = installer.InstallModeOffline
		params.ExpectedChecksum = getParamString(cmd.Parameters, "package_checksum", "")
	}

	params.PackageFileName = getParamString(cmd.Parameters, "package_file_name", "")
	params.AgentLocalPackagePath = getParamString(cmd.Parameters, "agent_package_path", "")

	mirror := getParamString(cmd.Parameters, "mirror", "")
	if mirror != "" {
		params.Mirror = installer.MirrorSource(mirror)
	}

	if javaHome := javaenv.NormalizeHome(getParamString(cmd.Parameters, javaenv.ParamJavaHome, "")); javaHome != "" {
		ctx = javaenv.WithHome(ctx, javaHome)
	}

	ctx = logger.WithFields(ctx,
		zap.String("command_id", cmd.CommandId),
		zap.String("cluster_id", params.ClusterID),
		zap.String("version", params.Version),
		zap.String("role", string(params.NodeRole)),
		zap.String("install_dir", params.InstallDir),
	)

	installReporter := &installerProgressAdapter{
		reporter:  reporter,
		commandID: cmd.CommandId,
	}

	result, err := a.installerManager.InstallStepByStep(ctx, params, installReporter)
	if err != nil {
		return executor.CreateErrorResponse(cmd.CommandId, err.Error()), err
	}

	if !result.Success {
		return executor.CreateErrorResponse(cmd.CommandId, result.Message), fmt.Errorf("%s", result.Message)
	}

	return executor.CreateSuccessResponse(cmd.CommandId, "Installation completed"), nil
}

func (a *Agent) handleUninstallCommand(ctx context.Context, cmd *pb.CommandRequest, reporter executor.ProgressReporter) (*pb.CommandResponse, error) {
	reporter.Report(10, "Starting uninstallation...")

	installDir := getParamString(cmd.Parameters, "install_dir", "/opt/seatunnel")

	err := a.installerManager.Uninstall(ctx, installDir)
	if err != nil {
		return executor.CreateErrorResponse(cmd.CommandId, err.Error()), err
	}

	return executor.CreateSuccessResponse(cmd.CommandId, "Uninstallation completed"), nil
}

func (a *Agent) handleUpgradeCommand(ctx context.Context, cmd *pb.CommandRequest, reporter executor.ProgressReporter) (*pb.CommandResponse, error) {
	return a.handleManagedUpgradeCommand(ctx, cmd, reporter)
}

func (a *Agent) handleStartCommand(ctx context.Context, cmd *pb.CommandRequest, reporter executor.ProgressReporter) (*pb.CommandResponse, error) {
	if isSTXJavaProxyServiceCommand(cmd.Parameters) {
		ctx = stxJavaProxyCommandContext(ctx, cmd.Parameters)
		reporter.Report(10, "Starting managed stx-java-proxy service...")
		status, err := installer.StartManagedSTXJavaProxyService(
			ctx,
			getParamString(cmd.Parameters, "install_dir", a.config.SeaTunnel.InstallDir),
			getParamString(cmd.Parameters, "version", seatunnel.DefaultVersion()),
			getParamInt(cmd.Parameters, "port", 0),
			getParamString(cmd.Parameters, "jvm_opts", ""),
			javaenv.NormalizeHome(getParamString(cmd.Parameters, javaenv.ParamJavaHome, "")),
			getParamString(cmd.Parameters, "asset_base_url", ""),
		)
		if err != nil {
			return executor.CreateErrorResponse(cmd.CommandId, err.Error()), err
		}
		reporter.Report(100, "Managed stx-java-proxy service started")
		return createSTXJavaProxyCommandResponse(cmd.CommandId, status), nil
	}

	reporter.Report(10, "Starting SeaTunnel process...")

	role := getParamString(cmd.Parameters, "role", "")
	installDir := getParamString(cmd.Parameters, "install_dir", a.config.SeaTunnel.InstallDir)
	clusterID := strings.TrimSpace(getParamString(cmd.Parameters, "cluster_id", ""))

	processName := getParamString(cmd.Parameters, "process_name", processidentity.ManagedName(installDir, role))

	params := &process.StartParams{
		InstallDir: installDir,
		Role:       role,
		ConfigDir:  getParamString(cmd.Parameters, "config_dir", ""),
		LogDir:     getParamString(cmd.Parameters, "log_dir", ""),
		JavaHome:   javaenv.NormalizeHome(getParamString(cmd.Parameters, javaenv.ParamJavaHome, "")),
	}

	err := a.processManager.StartProcess(ctx, processName, params)
	if err != nil {
		if errors.Is(err, process.ErrProcessAlreadyRunning) {
			logger.InfoF(ctx, "[Agent] Process already running, treating start as success: %s", processName)
			if info, statusErr := a.processManager.GetStatus(ctx, processName); statusErr == nil && info.PID > 0 {
				a.processMonitor.TrackProcessSilent(processName, info.PID, installDir, role, params)
				a.processMonitor.SetProcessClusterID(processName, clusterID)
				a.processMonitor.ClearManuallyStopped(processName)
			}
			reporter.Report(100, "Process already running")
			return executor.CreateSuccessResponse(cmd.CommandId, fmt.Sprintf("process is already running (role: %s)", role)), nil
		}
		return executor.CreateErrorResponse(cmd.CommandId, err.Error()), err
	}

	if info, statusErr := a.processManager.GetStatus(ctx, processName); statusErr == nil && info.PID > 0 {
		a.processMonitor.TrackProcess(processName, info.PID, installDir, role, params)
		a.processMonitor.SetProcessClusterID(processName, clusterID)
		a.processMonitor.SetProcessOriginAttribution(processName, cmd.CommandId, getParamString(cmd.Parameters, "request_id", ""))
		if a.autoRestarter.IsEnabled() {
			a.autoRestarter.ResetRestartCount(processName)
		}
		a.updateDiagnosticsTargets(ctx)
		logger.InfoF(ctx, "[Agent] Process started and tracked: %s (PID: %d)", processName, info.PID)
	}

	reporter.Report(100, "Process started")
	return executor.CreateSuccessResponse(cmd.CommandId, fmt.Sprintf("Process started successfully (role: %s)", role)), nil
}

func (a *Agent) handleStopCommand(ctx context.Context, cmd *pb.CommandRequest, reporter executor.ProgressReporter) (*pb.CommandResponse, error) {
	if isSTXJavaProxyServiceCommand(cmd.Parameters) {
		ctx = stxJavaProxyCommandContext(ctx, cmd.Parameters)
		reporter.Report(10, "Stopping managed stx-java-proxy service...")
		status, err := installer.StopManagedSTXJavaProxyService(
			ctx,
			getParamString(cmd.Parameters, "install_dir", a.config.SeaTunnel.InstallDir),
		)
		if err != nil {
			return executor.CreateErrorResponse(cmd.CommandId, err.Error()), err
		}
		reporter.Report(100, "Managed stx-java-proxy service stopped")
		return createSTXJavaProxyCommandResponse(cmd.CommandId, status), nil
	}

	reporter.Report(10, "Stopping SeaTunnel process...")

	role := getParamString(cmd.Parameters, "role", "")
	installDir := getParamString(cmd.Parameters, "install_dir", a.config.SeaTunnel.InstallDir)
	graceful := getParamBool(cmd.Parameters, "graceful", true)

	processName := getParamString(cmd.Parameters, "process_name", processidentity.ManagedName(installDir, role))

	stopParams := &process.StopParams{
		Graceful:   graceful,
		Timeout:    30 * time.Second,
		InstallDir: installDir,
		Role:       role,
	}

	a.processMonitor.MarkManuallyStopped(processName)

	err := a.processManager.StopProcess(ctx, processName, stopParams)
	if err != nil {
		a.processMonitor.ClearManuallyStopped(processName)
		return executor.CreateErrorResponse(cmd.CommandId, err.Error()), err
	}

	a.processMonitor.UntrackProcess(processName)

	reporter.Report(100, "Process stopped")
	return executor.CreateSuccessResponse(cmd.CommandId, fmt.Sprintf("Process stopped successfully (role: %s)", role)), nil
}

func (a *Agent) handleRestartCommand(ctx context.Context, cmd *pb.CommandRequest, reporter executor.ProgressReporter) (*pb.CommandResponse, error) {
	if isSTXJavaProxyServiceCommand(cmd.Parameters) {
		ctx = stxJavaProxyCommandContext(ctx, cmd.Parameters)
		reporter.Report(10, "Restarting managed stx-java-proxy service...")
		installDir := getParamString(cmd.Parameters, "install_dir", a.config.SeaTunnel.InstallDir)
		if _, err := installer.StopManagedSTXJavaProxyService(ctx, installDir); err != nil && !strings.Contains(strings.ToLower(err.Error()), "already stopped") {
			return executor.CreateErrorResponse(cmd.CommandId, err.Error()), err
		}
		status, err := installer.StartManagedSTXJavaProxyService(
			ctx,
			installDir,
			getParamString(cmd.Parameters, "version", seatunnel.DefaultVersion()),
			getParamInt(cmd.Parameters, "port", 0),
			getParamString(cmd.Parameters, "jvm_opts", ""),
			javaenv.NormalizeHome(getParamString(cmd.Parameters, javaenv.ParamJavaHome, "")),
			getParamString(cmd.Parameters, "asset_base_url", ""),
		)
		if err != nil {
			return executor.CreateErrorResponse(cmd.CommandId, err.Error()), err
		}
		reporter.Report(100, "Managed stx-java-proxy service restarted")
		return createSTXJavaProxyCommandResponse(cmd.CommandId, status), nil
	}

	reporter.Report(10, "Restarting SeaTunnel process...")

	role := getParamString(cmd.Parameters, "role", "")
	installDir := getParamString(cmd.Parameters, "install_dir", a.config.SeaTunnel.InstallDir)
	clusterID := strings.TrimSpace(getParamString(cmd.Parameters, "cluster_id", ""))

	processName := getParamString(cmd.Parameters, "process_name", processidentity.ManagedName(installDir, role))

	startParams := &process.StartParams{
		InstallDir: installDir,
		Role:       role,
		JavaHome:   javaenv.NormalizeHome(getParamString(cmd.Parameters, javaenv.ParamJavaHome, "")),
	}
	stopParams := &process.StopParams{
		Graceful:   true,
		Timeout:    30 * time.Second,
		InstallDir: installDir,
		Role:       role,
	}

	a.processMonitor.MarkManuallyStopped(processName)

	if a.autoRestarter.IsEnabled() {
		err := a.processManager.StopProcess(ctx, processName, stopParams)
		if err != nil {
			a.processMonitor.ClearManuallyStopped(processName)
			return executor.CreateErrorResponse(cmd.CommandId, err.Error()), err
		}

		a.processMonitor.TrackProcessSilent(processName, 0, installDir, role, startParams)
		a.processMonitor.SetProcessClusterID(processName, clusterID)
		a.processMonitor.SetProcessOriginAttribution(processName, cmd.CommandId, getParamString(cmd.Parameters, "request_id", ""))
		a.autoRestarter.ResetRestartCount(processName)
		a.updateDiagnosticsTargets(ctx)
		logger.InfoF(ctx, "[Agent] Process stopped, registered for auto-restart: %s", processName)
		reporter.Report(100, "Process stopped, auto-restart will start it")
		return executor.CreateSuccessResponse(cmd.CommandId, fmt.Sprintf("Process stopped, auto-restart will start it (role: %s)", role)), nil
	}

	err := a.processManager.RestartProcess(ctx, processName, startParams, stopParams)
	if err != nil {
		return executor.CreateErrorResponse(cmd.CommandId, err.Error()), err
	}

	if info, err := a.processManager.GetStatus(ctx, processName); err == nil && info.PID > 0 {
		a.processMonitor.TrackProcess(processName, info.PID, installDir, role, startParams)
		a.processMonitor.SetProcessClusterID(processName, clusterID)
		a.processMonitor.SetProcessOriginAttribution(processName, cmd.CommandId, getParamString(cmd.Parameters, "request_id", ""))
		a.updateDiagnosticsTargets(ctx)
		logger.InfoF(ctx, "[Agent] Process restarted and tracked: %s (PID: %d)", processName, info.PID)
	}

	reporter.Report(100, "Process restarted")
	return executor.CreateSuccessResponse(cmd.CommandId, fmt.Sprintf("Process restarted successfully (role: %s)", role)), nil
}

func (a *Agent) handleStatusCommand(ctx context.Context, cmd *pb.CommandRequest, reporter executor.ProgressReporter) (*pb.CommandResponse, error) {
	if isSTXJavaProxyServiceCommand(cmd.Parameters) {
		ctx = stxJavaProxyCommandContext(ctx, cmd.Parameters)
		status, err := installer.GetManagedSTXJavaProxyServiceStatus(
			ctx,
			getParamString(cmd.Parameters, "install_dir", a.config.SeaTunnel.InstallDir),
		)
		if err != nil {
			return executor.CreateErrorResponse(cmd.CommandId, err.Error()), err
		}
		return createSTXJavaProxyCommandResponse(cmd.CommandId, status), nil
	}

	installDir := getParamString(cmd.Parameters, "install_dir", a.config.SeaTunnel.InstallDir)
	role := getParamString(cmd.Parameters, "role", "")
	processName := getParamString(cmd.Parameters, "process_name", processidentity.ManagedName(installDir, role))

	info, err := a.processManager.GetStatus(ctx, processName)
	if err != nil {
		return executor.CreateSuccessResponse(cmd.CommandId, fmt.Sprintf("Process not found: %s", processName)), nil
	}

	output := fmt.Sprintf("Process: %s\nPID: %d\nStatus: %s\nUptime: %v\nCPU: %.2f%%\nMemory: %d bytes",
		info.Name, info.PID, info.Status, info.Uptime, info.CPUUsage, info.MemoryUsage)

	return executor.CreateSuccessResponse(cmd.CommandId, output), nil
}

func isSTXJavaProxyServiceCommand(params map[string]string) bool {
	service := strings.TrimSpace(getParamString(params, "service", ""))
	target := strings.TrimSpace(getParamString(params, "target", ""))
	return service == "stx_java_proxy" || target == "stx_java_proxy"
}

func stxJavaProxyCommandContext(ctx context.Context, params map[string]string) context.Context {
	if port := getParamInt(params, "port", 0); port > 0 {
		return installer.ContextWithSTXJavaProxyPort(ctx, port)
	}
	return ctx
}

func createSTXJavaProxyCommandResponse(commandID string, status *installer.STXJavaProxyServiceStatus) *pb.CommandResponse {
	payload, err := json.Marshal(status)
	if err != nil {
		return executor.CreateErrorResponse(commandID, err.Error())
	}
	return executor.CreateSuccessResponse(commandID, string(payload))
}

func (a *Agent) handleCollectLogsCommand(ctx context.Context, cmd *pb.CommandRequest, reporter executor.ProgressReporter) (*pb.CommandResponse, error) {
	reporter.Report(10, "Collecting logs...")

	logFile := getParamString(cmd.Parameters, "log_file", "")
	if logFile == "" {
		return executor.CreateErrorResponse(cmd.CommandId, "log_file parameter is required"), nil
	}

	lines := getParamInt(cmd.Parameters, "lines", 100)
	if lines <= 0 {
		lines = 100
	}
	if lines > 10000 {
		lines = 10000
	}

	mode := getParamString(cmd.Parameters, "mode", "tail")
	filter := getParamString(cmd.Parameters, "filter", "")
	date := getParamString(cmd.Parameters, "date", "")
	startTimeRaw := getParamString(cmd.Parameters, "start_time", "")
	endTimeRaw := getParamString(cmd.Parameters, "end_time", "")

	actualLogFile := logFile
	if err := validateAgentLogDate(date); err != nil {
		return executor.CreateErrorResponse(cmd.CommandId, err.Error()), nil
	}
	if date != "" {
		datedFile := logFile + "." + date
		if _, err := os.Stat(datedFile); err == nil {
			actualLogFile = datedFile
		} else {
			matches, _ := filepath.Glob(logFile + "." + date + "*")
			if len(matches) > 0 {
				actualLogFile = matches[len(matches)-1]
			} else {
				actualLogFile = datedFile
			}
		}
	}

	fileInfo, statErr := os.Stat(actualLogFile)
	if os.IsNotExist(statErr) {
		dir := filepath.Dir(logFile)
		base := filepath.Base(logFile)
		files, _ := filepath.Glob(filepath.Join(dir, base+"*"))
		availableFiles := strings.Join(files, ", ")
		return executor.CreateErrorResponse(cmd.CommandId, fmt.Sprintf("Log file not found: %s. Available files: %s", actualLogFile, availableFiles)), nil
	}
	if statErr != nil {
		return executor.CreateErrorResponse(cmd.CommandId, fmt.Sprintf("Failed to stat file: %v", statErr)), nil
	}
	if mode != "list" {
		if err := validateAgentLogTargetBoundary(logFile, actualLogFile); err != nil {
			return executor.CreateErrorResponse(cmd.CommandId, err.Error()), nil
		}
	}

	if mode == "list" {
		if !fileInfo.IsDir() {
			return executor.CreateErrorResponse(cmd.CommandId, fmt.Sprintf("Path is not a directory: %s", actualLogFile)), nil
		}
		type directoryEntry struct {
			Name    string    `json:"name"`
			Path    string    `json:"path"`
			Size    int64     `json:"size"`
			Mode    string    `json:"mode"`
			ModTime time.Time `json:"mod_time"`
			IsDir   bool      `json:"is_dir"`
		}
		type directoryListing struct {
			Path    string           `json:"path"`
			Entries []directoryEntry `json:"entries"`
		}
		entries, err := os.ReadDir(actualLogFile)
		if err != nil {
			return executor.CreateErrorResponse(cmd.CommandId, fmt.Sprintf("Failed to list directory: %v", err)), nil
		}
		items := make([]directoryEntry, 0, len(entries))
		for _, entry := range entries {
			info, err := entry.Info()
			if err != nil {
				continue
			}
			items = append(items, directoryEntry{
				Name:    entry.Name(),
				Path:    filepath.Join(actualLogFile, entry.Name()),
				Size:    info.Size(),
				Mode:    info.Mode().String(),
				ModTime: info.ModTime(),
				IsDir:   info.IsDir(),
			})
		}
		sort.SliceStable(items, func(i, j int) bool {
			if items[i].IsDir != items[j].IsDir {
				return !items[i].IsDir
			}
			return items[i].Name < items[j].Name
		})
		payload, err := json.Marshal(directoryListing{
			Path:    actualLogFile,
			Entries: items,
		})
		if err != nil {
			return executor.CreateErrorResponse(cmd.CommandId, fmt.Sprintf("Failed to encode directory listing: %v", err)), nil
		}
		reporter.Report(100, "Directory listed successfully")
		return executor.CreateSuccessResponse(cmd.CommandId, string(payload)), nil
	}

	var output []byte
	var err error

	switch mode {
	case "chunk":
		offset, _ := strconv.ParseInt(strings.TrimSpace(getParamString(cmd.Parameters, "offset", "0")), 10, 64)
		if offset < 0 {
			offset = 0
		}
		limitBytes := getParamInt(cmd.Parameters, "limit_bytes", 512*1024)
		if limitBytes < 1024 {
			limitBytes = 1024
		}
		if limitBytes > 1024*1024 {
			limitBytes = 1024 * 1024
		}
		fileSize := fileInfo.Size()
		type logChunkPayload struct {
			Logs       string `json:"logs"`
			Offset     int64  `json:"offset"`
			NextOffset int64  `json:"next_offset"`
			FileSize   int64  `json:"file_size"`
			EOF        bool   `json:"eof"`
		}
		if offset >= fileSize {
			encoded, encErr := json.Marshal(logChunkPayload{
				Logs:       "",
				Offset:     offset,
				NextOffset: fileSize,
				FileSize:   fileSize,
				EOF:        true,
			})
			if encErr != nil {
				return executor.CreateErrorResponse(cmd.CommandId, fmt.Sprintf("Failed to encode log chunk: %v", encErr)), nil
			}
			reporter.Report(100, "Logs collected")
			return executor.CreateSuccessResponse(cmd.CommandId, string(encoded)), nil
		}
		f, openErr := os.Open(actualLogFile)
		if openErr != nil {
			return executor.CreateErrorResponse(cmd.CommandId, fmt.Sprintf("Failed to open log file: %v", openErr)), nil
		}
		defer f.Close()
		if _, seekErr := f.Seek(offset, io.SeekStart); seekErr != nil {
			return executor.CreateErrorResponse(cmd.CommandId, fmt.Sprintf("Failed to seek log file: %v", seekErr)), nil
		}
		rawChunk, readErr := io.ReadAll(io.LimitReader(f, int64(limitBytes)))
		if readErr != nil {
			return executor.CreateErrorResponse(cmd.CommandId, fmt.Sprintf("Failed to read log chunk: %v", readErr)), nil
		}
		nextOffset := offset + int64(len(rawChunk))
		eof := nextOffset >= fileSize || len(rawChunk) == 0
		if !eof && filter != "" {
			if lastNL := strings.LastIndexByte(string(rawChunk), '\n'); lastNL >= 0 {
				rawChunk = rawChunk[:lastNL+1]
				nextOffset = offset + int64(len(rawChunk))
			}
		}
		chunkText := string(rawChunk)
		if filter != "" && chunkText != "" {
			hasTrailingNL := strings.HasSuffix(chunkText, "\n")
			filteredLines := make([]string, 0)
			for _, line := range strings.Split(strings.TrimSuffix(chunkText, "\n"), "\n") {
				if strings.Contains(line, filter) {
					filteredLines = append(filteredLines, line)
				}
			}
			chunkText = strings.Join(filteredLines, "\n")
			if chunkText != "" && hasTrailingNL {
				chunkText += "\n"
			}
		}
		encoded, encErr := json.Marshal(logChunkPayload{
			Logs:       chunkText,
			Offset:     offset,
			NextOffset: nextOffset,
			FileSize:   fileSize,
			EOF:        eof,
		})
		if encErr != nil {
			return executor.CreateErrorResponse(cmd.CommandId, fmt.Sprintf("Failed to encode log chunk: %v", encErr)), nil
		}
		reporter.Report(100, "Logs collected")
		return executor.CreateSuccessResponse(cmd.CommandId, string(encoded)), nil
	case "head", "all", "tail", "":
		content, scanTruncated, readErr := readAgentLogScanWindow(actualLogFile, mode == "head")
		if readErr != nil {
			err = readErr
			break
		}
		startTime, endTime, parseErr := parseAgentLogTimeRange(startTimeRaw, endTimeRaw)
		if parseErr != nil {
			return executor.CreateErrorResponse(cmd.CommandId, "Failed to parse time window: "+parseErr.Error()), nil
		}
		if !startTime.IsZero() || !endTime.IsZero() {
			content = filterAgentLogWindowContent(content, startTime, endTime)
		}
		filteredLines, filterErr := filterAgentLogContent(content, agentLogFilterOptions{
			Filter:  filter,
			Level:   getParamString(cmd.Parameters, "level", ""),
			Regex:   getParamBool(cmd.Parameters, "regex", false),
			Context: getParamInt(cmd.Parameters, "context", 0),
		})
		if filterErr != nil {
			return executor.CreateErrorResponse(cmd.CommandId, filterErr.Error()), nil
		}
		if mode != "all" {
			filteredLines = truncateAgentLogLines(filteredLines, mode, lines)
		}
		if scanTruncated {
			message := fmt.Sprintf("... [scan truncated: searched last %d MiB]", agentLogScanLimitBytes/1024/1024)
			if mode == "head" {
				message = fmt.Sprintf("... [scan truncated: searched first %d MiB]", agentLogScanLimitBytes/1024/1024)
			}
			filteredLines = append([]string{message}, filteredLines...)
		}
		output = []byte(strings.Join(filteredLines, "\n"))
		if mode == "all" && len(output) > 4*1024*1024 {
			output = output[len(output)-4*1024*1024:]
		}
	default:
		content, scanTruncated, readErr := readAgentLogScanWindow(actualLogFile, false)
		if readErr != nil {
			err = readErr
			break
		}
		startTime, endTime, parseErr := parseAgentLogTimeRange(startTimeRaw, endTimeRaw)
		if parseErr != nil {
			return executor.CreateErrorResponse(cmd.CommandId, "Failed to parse time window: "+parseErr.Error()), nil
		}
		if !startTime.IsZero() || !endTime.IsZero() {
			content = filterAgentLogWindowContent(content, startTime, endTime)
		}
		filteredLines, filterErr := filterAgentLogContent(content, agentLogFilterOptions{
			Filter:  filter,
			Level:   getParamString(cmd.Parameters, "level", ""),
			Regex:   getParamBool(cmd.Parameters, "regex", false),
			Context: getParamInt(cmd.Parameters, "context", 0),
		})
		if filterErr != nil {
			return executor.CreateErrorResponse(cmd.CommandId, filterErr.Error()), nil
		}
		filteredLines = truncateAgentLogLines(filteredLines, "tail", lines)
		if scanTruncated {
			filteredLines = append([]string{fmt.Sprintf("... [scan truncated: searched last %d MiB]", agentLogScanLimitBytes/1024/1024)}, filteredLines...)
		}
		output = []byte(strings.Join(filteredLines, "\n"))
		if len(output) > 4*1024*1024 {
			output = output[len(output)-4*1024*1024:]
		}
	}

	if err != nil {
		return executor.CreateErrorResponse(cmd.CommandId, fmt.Sprintf("Failed to read log file: %v", err)), nil
	}

	reporter.Report(100, "Logs collected")
	return executor.CreateSuccessResponse(cmd.CommandId, string(output)), nil
}

func (a *Agent) handleThreadDumpCommand(ctx context.Context, cmd *pb.CommandRequest, reporter executor.ProgressReporter) (*pb.CommandResponse, error) {
	reporter.Report(10, "Collecting thread dump...")

	installDir := getParamString(cmd.Parameters, "install_dir", a.config.SeaTunnel.InstallDir)
	role := getParamString(cmd.Parameters, "role", "")
	outputDir := getParamString(cmd.Parameters, "output_dir", filepath.Join(installDir, "logs", "diagnostics"))

	result, err := agentdiagnostics.CollectThreadDump(ctx, installDir, role, outputDir, javaenv.NormalizeHome(getParamString(cmd.Parameters, javaenv.ParamJavaHome, "")))
	if err != nil {
		return executor.CreateErrorResponse(cmd.CommandId, fmt.Sprintf("Failed to collect thread dump: %v", err)), nil
	}
	payload, err := agentdiagnostics.MarshalThreadDumpResult(result)
	if err != nil {
		return executor.CreateErrorResponse(cmd.CommandId, fmt.Sprintf("Failed to encode thread dump result: %v", err)), nil
	}

	reporter.Report(100, "Thread dump collected")
	return executor.CreateSuccessResponse(cmd.CommandId, payload), nil
}

func (a *Agent) handleThreadCPUCommand(ctx context.Context, cmd *pb.CommandRequest, reporter executor.ProgressReporter) (*pb.CommandResponse, error) {
	reporter.Report(10, "Collecting thread CPU samples...")

	installDir := getParamString(cmd.Parameters, "install_dir", a.config.SeaTunnel.InstallDir)
	role := getParamString(cmd.Parameters, "role", "")
	durationSeconds := getParamFloat(cmd.Parameters, "duration_seconds", 2)
	result, err := agentdiagnostics.CollectThreadCPU(
		ctx,
		installDir,
		role,
		javaenv.NormalizeHome(getParamString(cmd.Parameters, javaenv.ParamJavaHome, "")),
		durationSeconds,
		getParamInt(cmd.Parameters, "top", 20),
		getParamBool(cmd.Parameters, "with_thread_dump", false),
		getParamString(cmd.Parameters, "sort_by", "cpu_percent"),
	)
	if err != nil {
		return executor.CreateErrorResponse(cmd.CommandId, fmt.Sprintf("Failed to collect thread CPU samples: %v", err)), nil
	}
	payload, err := agentdiagnostics.MarshalThreadCPUResult(result)
	if err != nil {
		return executor.CreateErrorResponse(cmd.CommandId, fmt.Sprintf("Failed to encode thread CPU result: %v", err)), nil
	}
	reporter.Report(100, "Thread CPU samples collected")
	return executor.CreateSuccessResponse(cmd.CommandId, payload), nil
}

func (a *Agent) handleGCStatCommand(ctx context.Context, cmd *pb.CommandRequest, reporter executor.ProgressReporter) (*pb.CommandResponse, error) {
	reporter.Report(10, "Collecting GC statistics...")

	installDir := getParamString(cmd.Parameters, "install_dir", a.config.SeaTunnel.InstallDir)
	role := getParamString(cmd.Parameters, "role", "")
	result, err := agentdiagnostics.CollectGCStat(
		ctx,
		installDir,
		role,
		javaenv.NormalizeHome(getParamString(cmd.Parameters, javaenv.ParamJavaHome, "")),
		getParamInt(cmd.Parameters, "interval_ms", 1000),
		getParamInt(cmd.Parameters, "count", 5),
	)
	if err != nil {
		return executor.CreateErrorResponse(cmd.CommandId, fmt.Sprintf("Failed to collect GC statistics: %v", err)), nil
	}
	payload, err := agentdiagnostics.MarshalGCStatResult(result)
	if err != nil {
		return executor.CreateErrorResponse(cmd.CommandId, fmt.Sprintf("Failed to encode GC statistics result: %v", err)), nil
	}
	reporter.Report(100, "GC statistics collected")
	return executor.CreateSuccessResponse(cmd.CommandId, payload), nil
}

func (a *Agent) handleVMInfoCommand(ctx context.Context, cmd *pb.CommandRequest, reporter executor.ProgressReporter) (*pb.CommandResponse, error) {
	reporter.Report(10, "Collecting JVM runtime information...")

	installDir := getParamString(cmd.Parameters, "install_dir", a.config.SeaTunnel.InstallDir)
	role := getParamString(cmd.Parameters, "role", "")
	result, err := agentdiagnostics.CollectVMInfo(
		ctx,
		installDir,
		role,
		javaenv.NormalizeHome(getParamString(cmd.Parameters, javaenv.ParamJavaHome, "")),
		getParamBool(cmd.Parameters, "include_system_properties", false),
	)
	if err != nil {
		return executor.CreateErrorResponse(cmd.CommandId, fmt.Sprintf("Failed to collect JVM runtime information: %v", err)), nil
	}
	payload, err := agentdiagnostics.MarshalVMInfoResult(result)
	if err != nil {
		return executor.CreateErrorResponse(cmd.CommandId, fmt.Sprintf("Failed to encode JVM runtime information result: %v", err)), nil
	}
	reporter.Report(100, "JVM runtime information collected")
	return executor.CreateSuccessResponse(cmd.CommandId, payload), nil
}

func parseAgentLogWindowTime(raw string) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, nil
	}
	parsed, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return time.Time{}, err
	}
	return parsed, nil
}

func filterAgentLogWindowContent(content string, start, end time.Time) string {
	if strings.TrimSpace(content) == "" {
		return ""
	}
	if !start.IsZero() {
		start = start.Local()
	}
	if !end.IsZero() {
		end = end.Local()
	}
	type logEntry struct {
		ts      time.Time
		hasTime bool
		lines   []string
	}

	entries := make([]logEntry, 0, 256)
	currentIndex := -1
	for _, line := range strings.Split(content, "\n") {
		if ts, ok := parseAgentLogTimestamp(line); ok {
			entries = append(entries, logEntry{
				ts:      ts,
				hasTime: true,
				lines:   []string{line},
			})
			currentIndex = len(entries) - 1
			continue
		}
		if currentIndex < 0 {
			entries = append(entries, logEntry{lines: []string{line}})
			currentIndex = len(entries) - 1
			continue
		}
		entries[currentIndex].lines = append(entries[currentIndex].lines, line)
	}

	filtered := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.hasTime {
			if !start.IsZero() && entry.ts.Before(start) {
				continue
			}
			if !end.IsZero() && entry.ts.After(end) {
				continue
			}
		}
		filtered = append(filtered, entry.lines...)
	}
	return strings.TrimSpace(strings.Join(filtered, "\n"))
}

func parseAgentLogTimestamp(line string) (time.Time, bool) {
	matches := agentLogTimestampPattern.FindStringSubmatch(line)
	if len(matches) != 2 {
		return time.Time{}, false
	}
	value := strings.TrimSpace(matches[1])
	return logtime.Parse(value, "2006-01-02 15:04:05,000", "2006-01-02 15:04:05")
}

func (a *Agent) handleJVMDumpCommand(ctx context.Context, cmd *pb.CommandRequest, reporter executor.ProgressReporter) (*pb.CommandResponse, error) {
	reporter.Report(10, "Preparing JVM dump...")

	installDir := getParamString(cmd.Parameters, "install_dir", a.config.SeaTunnel.InstallDir)
	role := getParamString(cmd.Parameters, "role", "")
	outputDir := getParamString(cmd.Parameters, "output_dir", filepath.Join(installDir, "logs", "diagnostics"))
	minFreeMB := getParamInt(cmd.Parameters, "min_free_mb", agentdiagnostics.DefaultJVMDumpMinFreeMB)

	result, err := agentdiagnostics.CollectJVMDump(ctx, installDir, role, outputDir, int64(minFreeMB)*1024*1024, javaenv.NormalizeHome(getParamString(cmd.Parameters, javaenv.ParamJavaHome, "")))
	if err != nil {
		return executor.CreateErrorResponse(cmd.CommandId, fmt.Sprintf("Failed to create JVM dump: %v", err)), nil
	}
	payload, err := agentdiagnostics.MarshalJVMDumpResult(result)
	if err != nil {
		return executor.CreateErrorResponse(cmd.CommandId, fmt.Sprintf("Failed to encode JVM dump result: %v", err)), nil
	}

	if result.Status == agentdiagnostics.DumpStatusSkipped {
		reporter.Report(100, "JVM dump skipped due to disk policy")
	} else {
		reporter.Report(100, "JVM dump created")
	}
	return executor.CreateSuccessResponse(cmd.CommandId, payload), nil
}

func readLastNLines(filename string, n int) ([]byte, error) {
	content, err := os.ReadFile(filename)
	if err != nil {
		return nil, err
	}
	lines := strings.Split(string(content), "\n")
	startIdx := len(lines) - n
	if startIdx < 0 {
		startIdx = 0
	}
	return []byte(strings.Join(lines[startIdx:], "\n")), nil
}

func readFirstNLines(filename string, n int) ([]byte, error) {
	content, err := os.ReadFile(filename)
	if err != nil {
		return nil, err
	}
	lines := strings.Split(string(content), "\n")
	if len(lines) > n {
		lines = lines[:n]
	}
	return []byte(strings.Join(lines, "\n")), nil
}

func (a *Agent) Shutdown() {
	a.mu.Lock()
	if !a.running {
		a.mu.Unlock()
		return
	}
	a.running = false
	a.mu.Unlock()

	ctx := context.Background()
	agentID := ""
	if a.grpcClient != nil {
		agentID = a.grpcClient.GetAgentID()
	}
	logger.Info(ctx, "agent shutting down", zap.String("agent_id", agentID))

	if err := a.processMonitor.Stop(); err != nil {
		logger.Warn(ctx, "failed to stop process monitor", zap.Error(err))
	}

	a.eventReporter.Stop()

	if err := a.processManager.Stop(); err != nil {
		logger.Warn(ctx, "failed to stop process manager", zap.Error(err))
	}

	if err := a.grpcClient.Disconnect(); err != nil {
		logger.Warn(ctx, "failed to disconnect gRPC client", zap.Error(err))
	}

	a.cancel()

	done := make(chan struct{})
	go func() {
		a.wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		logger.Info(ctx, "agent background goroutines stopped")
	case <-time.After(10 * time.Second):
		logger.Warn(ctx, "timeout waiting for agent background goroutines")
	}

	logger.Info(ctx, "agent shutdown complete", zap.String("agent_id", agentID))
	_ = logger.Sync()
}

func getParamString(params map[string]string, key, defaultValue string) string {
	if v, ok := params[key]; ok && v != "" {
		return v
	}
	return defaultValue
}

func getParamInt(params map[string]string, key string, defaultValue int) int {
	if v, ok := params[key]; ok && v != "" {
		var result int
		if _, err := fmt.Sscanf(v, "%d", &result); err == nil {
			return result
		}
	}
	return defaultValue
}

func getParamFloat(params map[string]string, key string, defaultValue float64) float64 {
	if value, ok := params[key]; ok && strings.TrimSpace(value) != "" {
		if parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64); err == nil {
			return parsed
		}
	}
	return defaultValue
}

func getParamBool(params map[string]string, key string, defaultValue bool) bool {
	if v, ok := params[key]; ok {
		return v == "true" || v == "1" || v == "yes"
	}
	return defaultValue
}

func getParamIntSlice(params map[string]string, key string, defaultValue []int) []int {
	return defaultValue
}

func formatPrecheckResult(result *installer.PrecheckResult) string {
	var sb string
	sb = "Precheck Results"
	sb += "================================\n"

	for _, item := range result.Items {
		statusIcon := "✓"
		if item.Status == installer.CheckStatusFailed {
			statusIcon = "✗"
		} else if item.Status == installer.CheckStatusWarning {
			statusIcon = "⚠"
		}
		sb += fmt.Sprintf("%s %s: %s\n", statusIcon, item.Name, item.Message)
	}

	sb += "================================\n"
	if result.OverallStatus == installer.CheckStatusPassed {
		sb += "Overall: PASSED"
	} else if result.OverallStatus == installer.CheckStatusWarning {
		sb += "Overall: PASSED WITH WARNINGS"
	} else {
		sb += "Overall: FAILED"
	}

	return sb
}

type installerProgressAdapter struct {
	reporter  executor.ProgressReporter
	commandID string
}

func (a *installerProgressAdapter) Report(step installer.InstallStep, progress int, message string) error {
	return a.reporter.Report(int32(progress), fmt.Sprintf("[%s] %s", step, message))
}

func (a *installerProgressAdapter) ReportStepStart(step installer.InstallStep) error {
	return a.reporter.Report(0, fmt.Sprintf("Starting step: %s", step))
}

func (a *installerProgressAdapter) ReportStepComplete(step installer.InstallStep) error {
	return a.reporter.Report(100, fmt.Sprintf("Completed step: %s", step))
}

func (a *installerProgressAdapter) ReportStepFailed(step installer.InstallStep, err error) error {
	return a.reporter.Report(0, fmt.Sprintf("Failed step: %s - %v", step, err))
}

func (a *installerProgressAdapter) ReportStepSkipped(step installer.InstallStep, reason string) error {
	return a.reporter.Report(0, fmt.Sprintf("Skipped step: %s - %s", step, reason))
}

var rootCmd = &cobra.Command{
	Use:   "stx-agent",
	Short: "STX Agent - Node daemon for SeaTunnel cluster management",
	Long: `STX Agent is a daemon process deployed on physical/VM nodes.
STX Agent 是部署在物理机/VM 节点上的守护进程。

It communicates with the Control Plane via gRPC to:
它通过 gRPC 与 Control Plane 通信，用于：
- Register and report heartbeat / 注册和上报心跳
- Execute installation and deployment commands / 执行安装和部署命令
- Manage SeaTunnel process lifecycle / 管理 SeaTunnel 进程生命周期
- Collect and report metrics / 采集和上报指标`,
	RunE: runAgent,
}

var versionCmd = &cobra.Command{
	Use:   "version",
	Short: "Print version information",
	Run: func(cmd *cobra.Command, args []string) {
		ctx := context.Background()
		msg := fmt.Sprintf(
			"STX Agent\n  Version:    %s\n  Git Commit: %s\n  Build Time: %s\n  Go Version: %s\n  OS/Arch:    %s/%s\n",
			stxversion.Version, stxversion.GitCommit, stxversion.BuildTime, runtime.Version(), runtime.GOOS, runtime.GOARCH,
		)
		fmt.Print(msg)
		logger.InfoF(ctx, "%s", strings.TrimSpace(msg))
	},
}

var (
	configFile string
	hostIDFlag uint64
	ipFlag     string
)

func init() {
	rootCmd.PersistentFlags().StringVarP(&configFile, "config", "c", "", "config file path (default: /etc/stx-agent/config.yaml)")
	rootCmd.PersistentFlags().Uint64Var(&hostIDFlag, "host-id", 0, "pre-assigned host ID from Control Plane")
	rootCmd.PersistentFlags().StringVar(&ipFlag, "ip", "", "manually override outbound IP")

	rootCmd.AddCommand(versionCmd)
}

func runAgent(cmd *cobra.Command, args []string) error {
	cfg, err := config.Load(configFile)
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}

	if hostIDFlag > 0 {
		cfg.Agent.HostID = hostIDFlag
	}
	if ipFlag != "" {
		cfg.Agent.IP = ipFlag
	}

	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("invalid config: %w", err)
	}

	if err := logger.Init(cfg); err != nil {
		return fmt.Errorf("failed to init logger: %w", err)
	}

	agent := NewAgent(cfg)

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)

	errChan := make(chan error, 1)
	startFailed := make(chan struct{})
	go func() {
		err := agent.Run()
		if err != nil {
			close(startFailed)
		}
		errChan <- err
	}()

	if trial := selfupdate.TrialFromEnv(); trial != nil {
		logger.InfoF(context.Background(), "[SelfUpdate] Trial run after upgrade from %s (timeout %s)", trial.FromVersion, trial.Timeout)
		trialDone := make(chan bool, 1)
		go func() {
			trialDone <- trial.Watch(agent.registeredCh, startFailed, func(reason string, err error) {
				logger.ErrorF(context.Background(), "[SelfUpdate] Rolling back to previous binary: %s, rollback error: %v", reason, err)
			})
		}()
		defer func() {
			select {
			case <-startFailed:
				<-trialDone
			default:
			}
		}()
	}

	select {
	case sig := <-sigChan:
		ctx := context.Background()
		logger.InfoF(ctx, "Received signal: %v", sig)
		agent.Shutdown()
	case err := <-errChan:
		if err != nil {
			return err
		}
	}

	return nil
}

func main() {
	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func isNotFoundError(err error) bool {
	if err == nil {
		return false
	}
	errStr := err.Error()
	return strings.Contains(errStr, "NotFound") ||
		strings.Contains(errStr, "not found") ||
		strings.Contains(errStr, "not registered") ||
		strings.Contains(errStr, "re-register")
}

func isUnimplementedError(err error) bool {
	return err != nil && strings.Contains(err.Error(), "Unimplemented")
}

func (a *Agent) handleDiscoverClustersCommand(ctx context.Context, cmd *pb.CommandRequest, reporter executor.ProgressReporter) (*pb.CommandResponse, error) {
	reporter.Report(10, "Scanning for SeaTunnel processes...")

	processDiscovery := discovery.NewProcessDiscovery()
	processes, err := processDiscovery.DiscoverProcesses()
	if err != nil {
		return executor.CreateErrorResponse(cmd.CommandId, err.Error()), err
	}

	reporter.Report(80, fmt.Sprintf("Found %d process(es)", len(processes)))

	type ProcessInfo struct {
		PID           int    `json:"pid"`
		Role          string `json:"role"`
		InstallDir    string `json:"install_dir"`
		Version       string `json:"version"`
		HazelcastPort int    `json:"hazelcast_port"`
		APIPort       int    `json:"api_port"`
		ClusterName   string `json:"cluster_name,omitempty"`
		JavaHome      string `json:"java_home,omitempty"`
	}
	type DiscoveryResult struct {
		Success   bool          `json:"success"`
		Message   string        `json:"message"`
		Processes []ProcessInfo `json:"processes"`
	}

	result := DiscoveryResult{
		Success:   true,
		Message:   fmt.Sprintf("Discovered %d SeaTunnel process(es)", len(processes)),
		Processes: make([]ProcessInfo, 0, len(processes)),
	}
	for _, p := range processes {
		result.Processes = append(result.Processes, ProcessInfo{
			PID:           p.PID,
			Role:          p.Role,
			InstallDir:    p.InstallDir,
			Version:       p.Version,
			HazelcastPort: p.HazelcastPort,
			APIPort:       p.APIPort,
			ClusterName:   p.ClusterName,
			JavaHome:      p.JavaHome,
		})
	}

	jsonOutput, err := json.Marshal(result)
	if err != nil {
		return executor.CreateErrorResponse(cmd.CommandId, err.Error()), err
	}

	reporter.Report(100, "Process discovery completed")
	return executor.CreateSuccessResponse(cmd.CommandId, string(jsonOutput)), nil
}

func (a *Agent) updateDiagnosticsTargets(ctx context.Context) {
	if a.errorCollector == nil {
		return
	}

	trackedProcesses := a.processMonitor.GetAllTrackedProcesses()
	targets := make([]*agentdiagnostics.ScanTarget, 0, len(trackedProcesses))
	for _, proc := range trackedProcesses {
		targets = append(targets, &agentdiagnostics.ScanTarget{
			Name:       proc.Name,
			InstallDir: proc.InstallDir,
			Role:       proc.Role,
		})
	}

	a.errorCollector.ReplaceTargets(targets)
	logger.InfoF(ctx, "[Diagnostics] Updated %d scan targets", len(targets))
}

func (a *Agent) handleUpdateMonitorConfigCommand(ctx context.Context, cmd *pb.CommandRequest, reporter executor.ProgressReporter) (*pb.CommandResponse, error) {
	reporter.Report(10, "Updating monitor config...")

	autoMonitorEnabled := getParamBool(cmd.Parameters, "auto_monitor", true)
	autoRestartEnabled := getParamBool(cmd.Parameters, "auto_restart", true)
	clusterID := strings.TrimSpace(getParamString(cmd.Parameters, "cluster_id", ""))
	trackedProcessesJSON := getParamString(cmd.Parameters, "tracked_processes", "")
	config := &restart.RestartConfig{
		Enabled:        autoRestartEnabled,
		RestartDelay:   time.Duration(getParamInt(cmd.Parameters, "restart_delay", 10)) * time.Second,
		MaxRestarts:    getParamInt(cmd.Parameters, "max_restarts", 3),
		TimeWindow:     time.Duration(getParamInt(cmd.Parameters, "time_window", 300)) * time.Second,
		CooldownPeriod: time.Duration(getParamInt(cmd.Parameters, "cooldown_period", 1800)) * time.Second,
	}

	a.autoRestarter.UpdateConfig(config)

	if monitorInterval := getParamInt(cmd.Parameters, "monitor_interval", 0); monitorInterval > 0 {
		a.processMonitor.SetMonitorInterval(time.Duration(monitorInterval) * time.Second)
	}

	if !autoMonitorEnabled {
		trackedProcesses := a.processMonitor.GetAllTrackedProcesses()
		for _, proc := range trackedProcesses {
			if clusterID != "" && clusterID != "0" && proc.ClusterID != clusterID {
				continue
			}
			a.processMonitor.UntrackProcessSilent(proc.Name)
			logger.InfoF(ctx, "[Agent] Auto-monitor disabled, stopped monitoring process: %s", proc.Name)
		}
		a.updateDiagnosticsTargets(ctx)
		reporter.Report(100, "Monitor config updated (auto-monitor disabled, stopped monitoring)")
		return executor.CreateSuccessResponse(cmd.CommandId, "Monitor config updated, auto-monitor disabled"), nil
	}

	if trackedProcessesJSON != "" {
		var trackedProcesses []struct {
			PID        int    `json:"pid"`
			Name       string `json:"name"`
			ClusterID  uint   `json:"cluster_id"`
			InstallDir string `json:"install_dir"`
			Role       string `json:"role"`
			JavaHome   string `json:"java_home"`
		}
		if err := json.Unmarshal([]byte(trackedProcessesJSON), &trackedProcesses); err != nil {
			logger.ErrorF(ctx, "[Agent] Failed to parse tracked_processes: %v", err)
		} else {
			logger.InfoF(ctx, "[Agent] Received %d processes to track (auto_monitor=%t, auto_restart=%t)", len(trackedProcesses), autoMonitorEnabled, autoRestartEnabled)

			expected := make(map[string]struct{}, len(trackedProcesses))
			for _, proc := range trackedProcesses {
				expected[processidentity.ManagedName(proc.InstallDir, proc.Role)] = struct{}{}
			}
			for _, existing := range a.processMonitor.GetAllTrackedProcesses() {
				if clusterID != "" && clusterID != "0" && existing.ClusterID != clusterID {
					continue
				}
				if _, ok := expected[existing.Name]; ok {
					continue
				}
				a.processMonitor.UntrackProcessSilent(existing.Name)
				logger.InfoF(ctx, "[Agent] Untracked stale monitored process: %s", existing.Name)
			}

			for _, proc := range trackedProcesses {
				processName := processidentity.ManagedName(proc.InstallDir, proc.Role)
				processClusterID := ""
				if proc.ClusterID > 0 {
					processClusterID = strconv.FormatUint(uint64(proc.ClusterID), 10)
				}
				if processClusterID == "" {
					processClusterID = clusterID
				}
				resolvedPID := a.resolveMonitorProcessPID(ctx, processName, proc.PID, proc.InstallDir, proc.Role)
				startParams := &process.StartParams{
					InstallDir: proc.InstallDir,
					Role:       proc.Role,
					JavaHome:   javaenv.NormalizeHome(proc.JavaHome),
				}

				if resolvedPID > 0 {
					a.processMonitor.TrackProcessSilent(processName, resolvedPID, proc.InstallDir, proc.Role, startParams)
					a.processMonitor.SetProcessClusterID(processName, processClusterID)
					logger.InfoF(ctx, "[Agent] Tracking running process (silent): %s (PID: %d, Role: %s, Dir: %s)", processName, resolvedPID, proc.Role, proc.InstallDir)
				} else if autoRestartEnabled {
					a.processMonitor.TrackProcessSilent(processName, 0, proc.InstallDir, proc.Role, startParams)
					a.processMonitor.SetProcessClusterID(processName, processClusterID)
					logger.InfoF(ctx, "[Agent] Registered stopped process (will auto-restart): %s (Role: %s, Dir: %s)", processName, proc.Role, proc.InstallDir)
				} else {
					logger.InfoF(ctx, "[Agent] Skip stopped process without auto-restart: %s (Role: %s, Dir: %s)", processName, proc.Role, proc.InstallDir)
				}
			}
		}
	}
	a.updateDiagnosticsTargets(ctx)

	reporter.Report(100, "Monitor config updated")
	return executor.CreateSuccessResponse(cmd.CommandId, "Monitor config updated successfully"), nil
}

func (a *Agent) resolveMonitorProcessPID(ctx context.Context, processName string, configuredPID int, installDir, role string) int {
	candidates := make([]int, 0, 2)
	if existing := a.processMonitor.GetTrackedProcess(processName); existing != nil && existing.PID > 0 {
		candidates = append(candidates, existing.PID)
	}
	if configuredPID > 0 && (len(candidates) == 0 || candidates[0] != configuredPID) {
		candidates = append(candidates, configuredPID)
	}

	for _, pid := range candidates {
		matched, err := a.matchSeaTunnelProcess(ctx, pid, installDir, role)
		if err != nil {
			logger.WarnF(ctx, "[Agent] Failed to verify monitored PID %d for %s: %v", pid, processName, err)
			return pid
		}
		if matched {
			return pid
		}
		logger.WarnF(ctx, "[Agent] Ignoring stale monitored PID %d for %s (Role: %s, Dir: %s)", pid, processName, role, installDir)
	}

	discoveredPID, _, err := a.findSeaTunnelProcess(ctx, installDir, role)
	if err == nil {
		logger.InfoF(ctx, "[Agent] Discovered monitored process %s with PID %d (Role: %s, Dir: %s)", processName, discoveredPID, role, installDir)
		return discoveredPID
	}
	if err != process.ErrProcessNotFound {
		logger.WarnF(ctx, "[Agent] Failed to discover monitored process %s: %v", processName, err)
	}
	return 0
}

func (a *Agent) handleRemoveInstallDirCommand(ctx context.Context, cmd *pb.CommandRequest, reporter executor.ProgressReporter) (*pb.CommandResponse, error) {
	reporter.Report(10, "Removing install directory...")

	installDir := getParamString(cmd.Parameters, "install_dir", "")
	if installDir == "" {
		msg := "install_dir is required"
		return executor.CreateErrorResponse(cmd.CommandId, msg), fmt.Errorf("%s", msg)
	}

	removedDir, err := installer.RemoveManagedInstallDir(installDir)
	if err != nil {
		return executor.CreateErrorResponse(cmd.CommandId, err.Error()), err
	}

	logger.InfoF(ctx, "[Agent] Removed install directory: %s", removedDir)
	reporter.Report(100, "Install directory removed")
	return executor.CreateSuccessResponse(cmd.CommandId, fmt.Sprintf("Install directory removed: %s", removedDir)), nil
}

func isProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}

	process, err := os.FindProcess(pid)
	if err != nil {
		return false
	}

	if runtime.GOOS != "windows" {
		err = process.Signal(syscall.Signal(0))
		return err == nil
	}

	cmd := exec.Command("tasklist", "/FI", fmt.Sprintf("PID eq %d", pid), "/NH")
	output, err := cmd.Output()
	if err != nil {
		return false
	}
	return strings.Contains(string(output), strconv.Itoa(pid))
}

func getProcessMetrics(pid int) (cpuUsage float64, memoryUsage int64) {
	if pid <= 0 {
		return 0, 0
	}

	switch runtime.GOOS {
	case "linux":
		statmPath := fmt.Sprintf("/proc/%d/statm", pid)
		statmData, err := os.ReadFile(statmPath)
		if err != nil {
			return 0, 0
		}
		statmFields := strings.Fields(string(statmData))
		if len(statmFields) >= 2 {
			rss, _ := strconv.ParseInt(statmFields[1], 10, 64)
			memoryUsage = rss * 4096
		}
		return 0, memoryUsage

	case "darwin":
		cmd := exec.Command("ps", "-o", "rss=,pcpu=", "-p", strconv.Itoa(pid))
		output, err := cmd.Output()
		if err != nil {
			return 0, 0
		}
		fields := strings.Fields(string(output))
		if len(fields) >= 2 {
			rss, _ := strconv.ParseInt(fields[0], 10, 64)
			memoryUsage = rss * 1024
			cpu, _ := strconv.ParseFloat(fields[1], 64)
			cpuUsage = cpu
		}
		return cpuUsage, memoryUsage

	case "windows":
		cmd := exec.Command("wmic", "process", "where", fmt.Sprintf("ProcessId=%d", pid), "get", "WorkingSetSize", "/value")
		output, err := cmd.Output()
		if err != nil {
			return 0, 0
		}
		lines := strings.Split(string(output), "\n")
		for _, line := range lines {
			if strings.HasPrefix(line, "WorkingSetSize=") {
				value := strings.TrimPrefix(line, "WorkingSetSize=")
				value = strings.TrimSpace(value)
				mem, _ := strconv.ParseInt(value, 10, 64)
				memoryUsage = mem
			}
		}
		return 0, memoryUsage

	default:
		return 0, 0
	}
}
