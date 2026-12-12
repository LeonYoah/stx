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

package monitor

import (
	"context"
	"os"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/LeonYoah/stx/agent/internal/logger"
	"github.com/LeonYoah/stx/agent/internal/process"
)

const DefaultMonitorInterval = 5 * time.Second

const DefaultConsecutiveFailThreshold = 3

type ProcessStatus string

const (
	StatusRunning ProcessStatus = "running"
	StatusStopped ProcessStatus = "stopped"
	StatusUnknown ProcessStatus = "unknown"
)

type TrackedProcess struct {
	PID              int                  `json:"pid"`
	Name             string               `json:"name"`
	ClusterID        string               `json:"cluster_id,omitempty"`
	InstallDir       string               `json:"install_dir"`
	Role             string               `json:"role"`
	Status           ProcessStatus        `json:"status"`
	ManuallyStopped  bool                 `json:"manually_stopped"`
	Restarting       bool                 `json:"restarting"`
	ConsecutiveFails int                  `json:"consecutive_fails"`
	LastCheck        time.Time            `json:"last_check"`
	StartParams      *process.StartParams `json:"start_params"`
	OriginCommandID  string               `json:"origin_command_id,omitempty"`
	OriginRequestID  string               `json:"origin_request_id,omitempty"`
	ManualFollowup   bool                 `json:"manual_followup,omitempty"`
}

func (m *ProcessMonitor) SetProcessClusterID(name, clusterID string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if proc, exists := m.trackedProcesses[name]; exists {
		proc.ClusterID = clusterID
	}
}

func (m *ProcessMonitor) SetProcessOriginAttribution(name, commandID, requestID string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if proc, exists := m.trackedProcesses[name]; exists {
		proc.OriginCommandID = strings.TrimSpace(commandID)
		proc.OriginRequestID = strings.TrimSpace(requestID)
		proc.ManualFollowup = proc.OriginCommandID != "" || proc.OriginRequestID != ""
	}
}

func (m *ProcessMonitor) ConsumeManualFollowupAttribution(name string) (commandID, requestID string, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	proc, exists := m.trackedProcesses[name]
	if !exists || !proc.ManualFollowup {
		return "", "", false
	}
	commandID = proc.OriginCommandID
	requestID = proc.OriginRequestID
	proc.ManualFollowup = false
	return commandID, requestID, true
}

type ProcessEventType string

const (
	EventStarted       ProcessEventType = "started"
	EventStopped       ProcessEventType = "stopped"
	EventCrashed       ProcessEventType = "crashed"
	EventRestarted     ProcessEventType = "restarted"
	EventRestartFailed ProcessEventType = "restart_failed"
)

type ProcessEvent struct {
	Type      ProcessEventType       `json:"type"`
	PID       int                    `json:"pid"`
	Name      string                 `json:"name"`
	Timestamp time.Time              `json:"timestamp"`
	Details   map[string]interface{} `json:"details"`
}

type ProcessEventHandler func(event *ProcessEvent)

type CrashHandler func(proc *TrackedProcess)

type ProcessMonitor struct {
	trackedProcesses         map[string]*TrackedProcess
	monitorInterval          time.Duration
	consecutiveFailThreshold int
	eventHandler             ProcessEventHandler
	crashHandler             CrashHandler
	ctx                      context.Context
	cancel                   context.CancelFunc
	running                  bool
	mu                       sync.RWMutex
}

func NewProcessMonitor() *ProcessMonitor {
	return &ProcessMonitor{
		trackedProcesses:         make(map[string]*TrackedProcess),
		monitorInterval:          DefaultMonitorInterval,
		consecutiveFailThreshold: DefaultConsecutiveFailThreshold,
	}
}

func (m *ProcessMonitor) SetMonitorInterval(interval time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.monitorInterval = interval
}

func (m *ProcessMonitor) SetConsecutiveFailThreshold(threshold int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.consecutiveFailThreshold = threshold
}

func (m *ProcessMonitor) SetEventHandler(handler ProcessEventHandler) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.eventHandler = handler
}

func (m *ProcessMonitor) SetCrashHandler(handler CrashHandler) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.crashHandler = handler
}

func (m *ProcessMonitor) Start(ctx context.Context) error {
	m.mu.Lock()
	if m.running {
		m.mu.Unlock()
		return nil
	}
	m.ctx, m.cancel = context.WithCancel(ctx)
	m.running = true
	m.mu.Unlock()

	logger.InfoF(ctx, "[ProcessMonitor] Starting with interval: %v", m.monitorInterval)

	go m.monitorLoop()

	return nil
}

func (m *ProcessMonitor) Stop() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.running {
		return nil
	}

	if m.cancel != nil {
		m.cancel()
	}
	m.running = false

	ctx := context.Background()
	logger.InfoF(ctx, "[ProcessMonitor] Stopped")
	return nil
}

func (m *ProcessMonitor) monitorLoop() {
	ticker := time.NewTicker(m.monitorInterval)
	defer ticker.Stop()

	for {
		select {
		case <-m.ctx.Done():
			return
		case <-ticker.C:
			m.checkAllProcesses()
		}
	}
}

func (m *ProcessMonitor) checkAllProcesses() {
	ctx := m.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	for name, proc := range m.trackedProcesses {
		if proc.Restarting {
			continue
		}

		if proc.PID <= 0 {
			if proc.StartParams != nil {
				logger.InfoF(ctx, "[ProcessMonitor] Process %s has PID=0, triggering auto-start", name)
				proc.Restarting = true

				if m.crashHandler != nil {
					procCopy := *proc
					go m.crashHandler(&procCopy)
				}
			}
			continue
		}

		alive := isProcessAlive(proc)
		proc.LastCheck = time.Now()

		if proc.ManuallyStopped {
			if alive {
				proc.Status = StatusRunning
			} else {
				proc.Status = StatusStopped
			}
			proc.ConsecutiveFails = 0
			proc.Restarting = false
			continue
		}

		if alive {
			proc.Status = StatusRunning
			proc.ConsecutiveFails = 0
		} else {
			proc.ConsecutiveFails++
			logger.WarnF(ctx, "[ProcessMonitor] Process %s (PID: %d) not alive, consecutive fails: %d", name, proc.PID, proc.ConsecutiveFails)

			if proc.ConsecutiveFails >= m.consecutiveFailThreshold {
				proc.Status = StatusStopped
				proc.Restarting = true

				jvmOpts := ""
				if proc.StartParams != nil && len(proc.StartParams.JVMOptions) > 0 {
					jvmOpts = strings.Join(proc.StartParams.JVMOptions, " ")
				}
				crashedAt := time.Now()
				event := &ProcessEvent{
					Type:      EventCrashed,
					PID:       proc.PID,
					Name:      proc.Name,
					Timestamp: crashedAt,
					Details: map[string]interface{}{
						"consecutive_fails": proc.ConsecutiveFails,
						"install_dir":       proc.InstallDir,
						"role":              proc.Role,
					},
				}
				m.notifyCrashEvent(event, proc.InstallDir, proc.PID, crashedAt, jvmOpts)

				if m.crashHandler != nil {
					procCopy := *proc
					go m.crashHandler(&procCopy)
				}
			}
		}
	}
}

func (m *ProcessMonitor) notifyCrashEvent(event *ProcessEvent, installDir string, pid int, crashedAt time.Time, jvmOpts string) {
	if m.eventHandler == nil {
		return
	}
	go func() {
		ev := CollectCrashEvidence(context.Background(), installDir, pid, crashedAt, jvmOpts)
		if ev != nil && ev.HasEvidence() {
			ev.ApplyToDetails(event.Details)
		}
		m.eventHandler(event)
	}()
}

func (m *ProcessMonitor) notifyEvent(event *ProcessEvent) {
	if m.eventHandler != nil {
		go m.eventHandler(event)
	}
}

func (m *ProcessMonitor) TrackProcess(name string, pid int, installDir, role string, startParams *process.StartParams) {
	m.TrackProcessWithEvent(name, pid, installDir, role, startParams, true)
}

func (m *ProcessMonitor) TrackProcessSilent(name string, pid int, installDir, role string, startParams *process.StartParams) {
	m.TrackProcessWithEvent(name, pid, installDir, role, startParams, false)
}

func (m *ProcessMonitor) TrackProcessWithEvent(name string, pid int, installDir, role string, startParams *process.StartParams, sendEvent bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	proc := &TrackedProcess{
		PID:              pid,
		Name:             name,
		InstallDir:       installDir,
		Role:             role,
		Status:           StatusRunning,
		ManuallyStopped:  false,
		ConsecutiveFails: 0,
		LastCheck:        time.Now(),
		StartParams:      startParams,
	}

	m.trackedProcesses[name] = proc
	ctx := context.Background()
	logger.InfoF(ctx, "[ProcessMonitor] Tracking process: %s (PID: %d)", name, pid)

	if sendEvent {
		event := &ProcessEvent{
			Type:      EventStarted,
			PID:       pid,
			Name:      name,
			Timestamp: time.Now(),
			Details: map[string]interface{}{
				"install_dir": installDir,
				"role":        role,
			},
		}
		m.notifyEvent(event)
	}
}

func (m *ProcessMonitor) UntrackProcess(name string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if proc, exists := m.trackedProcesses[name]; exists {
		event := &ProcessEvent{
			Type:      EventStopped,
			PID:       proc.PID,
			Name:      name,
			Timestamp: time.Now(),
			Details:   map[string]interface{}{},
		}
		m.notifyEvent(event)

		delete(m.trackedProcesses, name)
		ctx := context.Background()
		logger.InfoF(ctx, "[ProcessMonitor] Untracked process: %s", name)
	}
}

func (m *ProcessMonitor) UntrackProcessSilent(name string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, exists := m.trackedProcesses[name]; exists {
		delete(m.trackedProcesses, name)
		ctx := context.Background()
		logger.InfoF(ctx, "[ProcessMonitor] Silently untracked process (still running): %s", name)
	}
}

func (m *ProcessMonitor) UpdateProcessPID(name string, newPID int) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if proc, exists := m.trackedProcesses[name]; exists {
		proc.PID = newPID
		if newPID > 0 {
			proc.Status = StatusRunning
			proc.ConsecutiveFails = 0
		} else {
			proc.Status = StatusStopped
		}
		proc.Restarting = false
		ctx := context.Background()
		logger.InfoF(ctx, "[ProcessMonitor] Updated process PID: %s -> %d", name, newPID)
	}
}

func (m *ProcessMonitor) MarkManuallyStopped(name string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if proc, exists := m.trackedProcesses[name]; exists {
		proc.ManuallyStopped = true
		proc.Restarting = false
		proc.ConsecutiveFails = 0
	}
}

func (m *ProcessMonitor) ClearManuallyStopped(name string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if proc, exists := m.trackedProcesses[name]; exists {
		proc.ManuallyStopped = false
	}
}

func (m *ProcessMonitor) IsManuallyStopped(name string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if proc, exists := m.trackedProcesses[name]; exists {
		return proc.ManuallyStopped
	}
	return false
}

func (m *ProcessMonitor) GetTrackedProcess(name string) *TrackedProcess {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if proc, exists := m.trackedProcesses[name]; exists {
		procCopy := *proc
		return &procCopy
	}
	return nil
}

func (m *ProcessMonitor) GetAllTrackedProcesses() []*TrackedProcess {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var processes []*TrackedProcess
	for _, proc := range m.trackedProcesses {
		procCopy := *proc
		processes = append(processes, &procCopy)
	}
	return processes
}

func isProcessAlive(proc *TrackedProcess) bool {
	if proc == nil {
		return false
	}
	pid := proc.PID
	if !isPidAlive(pid) {
		return false
	}

	if proc.InstallDir == "" {
		return true
	}

	matched, err := process.MatchesSeaTunnelProcess(context.Background(), pid, proc.InstallDir, proc.Role)
	if err != nil {
		return true
	}
	return matched
}

func isPidAlive(pid int) bool {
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

	return checkProcessWindows(pid)
}

func checkProcessWindows(pid int) bool {
	process, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	err = process.Signal(syscall.Signal(0))
	return err == nil
}
