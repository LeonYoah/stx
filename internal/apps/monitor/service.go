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
	"encoding/json"
	"log"
	"time"

	"github.com/LeonYoah/stx/internal/pkg/infra"
	"github.com/LeonYoah/stx/internal/processidentity"
)

type ClusterCapabilityResolver func(ctx context.Context, clusterID uint) (infra.Capabilities, bool)

type AgentConfigSender interface {
	SendMonitorConfig(ctx context.Context, agentID string, config *MonitorConfig, processes []*TrackedProcessInfo) error
}

type TrackedProcessInfo struct {
	PID        int    `json:"pid"`
	Name       string `json:"name"`
	ClusterID  uint   `json:"cluster_id"`
	InstallDir string `json:"install_dir"`
	Role       string `json:"role"`
}

type ClusterNodeProvider interface {
	GetNodesByClusterID(ctx context.Context, clusterID uint) ([]*NodeInfoForMonitor, error)
}

type NodeInfoForMonitor struct {
	HostID     uint   `json:"host_id"`
	AgentID    string `json:"agent_id"`
	InstallDir string `json:"install_dir"`
	Role       string `json:"role"`
	ProcessPID int    `json:"process_pid"`
}

type Service struct {
	repo               *Repository
	configSender       AgentConfigSender
	nodeProvider       ClusterNodeProvider
	onEventRecorded    func(context.Context, *ProcessEvent) error
	capabilityResolver ClusterCapabilityResolver
}

func NewService(repo *Repository) *Service {
	return &Service{
		repo: repo,
	}
}

func (s *Service) SetConfigSender(sender AgentConfigSender) {
	s.configSender = sender
}

func (s *Service) SetClusterCapabilityResolver(resolver ClusterCapabilityResolver) {
	s.capabilityResolver = resolver
}

func (s *Service) SetKubernetesChecker(checker func(ctx context.Context, clusterID uint) bool) {
	if checker == nil {
		s.capabilityResolver = nil
		return
	}
	s.capabilityResolver = func(ctx context.Context, clusterID uint) (infra.Capabilities, bool) {
		if checker(ctx, clusterID) {
			return infra.CapabilitiesFor(infra.TypeK8sSession), true
		}
		return infra.Capabilities{}, false
	}
}

func (s *Service) supportsAgentMonitorConfig(ctx context.Context, clusterID uint) bool {
	if s.capabilityResolver != nil {
		if caps, ok := s.capabilityResolver(ctx, clusterID); ok {
			return caps.SupportsAgentMonitorConfig
		}
	}
	if s.repo != nil {
		if infraType, ok := s.repo.GetClusterInfraType(ctx, clusterID); ok {
			return infra.CapabilitiesOf(infraType).SupportsAgentMonitorConfig
		}
	}
	return infra.CapabilitiesFor(infra.TypeBareMetal).SupportsAgentMonitorConfig
}

func (s *Service) SetNodeProvider(provider ClusterNodeProvider) {
	s.nodeProvider = provider
}

func (s *Service) SetOnEventRecorded(fn func(context.Context, *ProcessEvent) error) {
	s.onEventRecorded = fn
}

func (s *Service) GetConfig(ctx context.Context, clusterID uint) (*MonitorConfig, error) {
	return s.repo.GetConfigByClusterID(ctx, clusterID)
}

func (s *Service) GetOrCreateConfig(ctx context.Context, clusterID uint) (*MonitorConfig, error) {
	if !s.supportsAgentMonitorConfig(ctx, clusterID) {
		unsupported := false
		return &MonitorConfig{
			ClusterID:   clusterID,
			AutoMonitor: false,
			AutoRestart: false,
			Supported:   &unsupported,
		}, nil
	}

	config, err := s.repo.GetConfigByClusterID(ctx, clusterID)
	if err == ErrConfigNotFound {
		config = DefaultMonitorConfig(clusterID)
		if err := s.repo.CreateConfig(ctx, config); err != nil {
			return nil, err
		}
		log.Printf("[Monitor] Created default config for cluster %d", clusterID)
		return config, nil
	}
	if err != nil {
		return nil, err
	}

	needsUpdate := false
	defaults := DefaultMonitorConfig(clusterID)

	if config.MonitorInterval <= 0 {
		config.MonitorInterval = defaults.MonitorInterval
		needsUpdate = true
	}
	if config.RestartDelay <= 0 {
		config.RestartDelay = defaults.RestartDelay
		needsUpdate = true
	}
	if config.MaxRestarts <= 0 {
		config.MaxRestarts = defaults.MaxRestarts
		needsUpdate = true
	}
	if config.TimeWindow <= 0 {
		config.TimeWindow = defaults.TimeWindow
		needsUpdate = true
	}
	if config.CooldownPeriod <= 0 {
		config.CooldownPeriod = defaults.CooldownPeriod
		needsUpdate = true
	}
	if !config.AutoMonitor {
		config.AutoMonitor = true
		needsUpdate = true
	}

	if needsUpdate {
		if err := s.repo.UpdateConfig(ctx, config); err != nil {
			log.Printf("[Monitor] Failed to update legacy config for cluster %d: %v", clusterID, err)
		} else {
			log.Printf("[Monitor] Applied default values to legacy config for cluster %d", clusterID)
		}
	}

	return config, nil
}

func (s *Service) UpdateConfig(ctx context.Context, clusterID uint, req *UpdateMonitorConfigRequest) (*MonitorConfig, error) {
	if !s.supportsAgentMonitorConfig(ctx, clusterID) {
		return nil, ErrKubernetesMonitorConfigUnsupported
	}

	if err := req.Validate(); err != nil {
		return nil, err
	}

	config, err := s.GetOrCreateConfig(ctx, clusterID)
	if err != nil {
		return nil, err
	}

	config.AutoMonitor = true
	if req.AutoRestart != nil {
		config.AutoRestart = *req.AutoRestart
	}
	if req.MonitorInterval != nil {
		config.MonitorInterval = *req.MonitorInterval
	}
	if req.RestartDelay != nil {
		config.RestartDelay = *req.RestartDelay
	}
	if req.MaxRestarts != nil {
		config.MaxRestarts = *req.MaxRestarts
	}
	if req.TimeWindow != nil {
		config.TimeWindow = *req.TimeWindow
	}
	if req.CooldownPeriod != nil {
		config.CooldownPeriod = *req.CooldownPeriod
	}

	config.ConfigVersion++

	if err := s.repo.UpdateConfig(ctx, config); err != nil {
		return nil, err
	}

	log.Printf("[Monitor] Updated config for cluster %d, version %d", clusterID, config.ConfigVersion)

	go s.pushConfigToAgents(context.Background(), clusterID, config)

	return config, nil
}

func (s *Service) pushConfigToAgents(ctx context.Context, clusterID uint, config *MonitorConfig) {
	if s.configSender == nil || s.nodeProvider == nil {
		log.Printf("[Monitor] Config sender or node provider not configured, skipping push")
		return
	}

	nodes, err := s.nodeProvider.GetNodesByClusterID(ctx, clusterID)
	if err != nil {
		log.Printf("[Monitor] Failed to get nodes for cluster %d: %v", clusterID, err)
		return
	}

	agentProcesses := make(map[string][]*TrackedProcessInfo)
	for _, node := range nodes {
		if node.AgentID == "" {
			continue
		}
		if config.AutoRestart || node.ProcessPID > 0 {
			agentProcesses[node.AgentID] = append(agentProcesses[node.AgentID], &TrackedProcessInfo{
				PID:        node.ProcessPID,
				Name:       processidentity.ManagedName(node.InstallDir, node.Role),
				ClusterID:  clusterID,
				InstallDir: node.InstallDir,
				Role:       node.Role,
			})
		}
	}

	for agentID, processes := range agentProcesses {
		if err := s.configSender.SendMonitorConfig(ctx, agentID, config, processes); err != nil {
			log.Printf("[Monitor] Failed to send config to agent %s: %v", agentID, err)
		} else {
			log.Printf("[Monitor] Sent config to agent %s with %d processes", agentID, len(processes))
		}
	}

	_ = s.MarkConfigSynced(ctx, clusterID)
}

func (s *Service) PushDisableConfigForCluster(ctx context.Context, clusterID uint) {
	if s.configSender == nil || s.nodeProvider == nil {
		log.Printf("[Monitor] PushDisableConfigForCluster: config sender or node provider not set, skip")
		return
	}
	nodes, err := s.nodeProvider.GetNodesByClusterID(ctx, clusterID)
	if err != nil || len(nodes) == 0 {
		return
	}
	config, _ := s.repo.GetConfigByClusterID(ctx, clusterID)
	if config == nil {
		config = DefaultMonitorConfig(clusterID)
	}
	config.AutoMonitor = false
	config.AutoRestart = false
	config.ConfigVersion++
	agentIDs := make(map[string]struct{})
	for _, node := range nodes {
		if node.AgentID != "" {
			agentIDs[node.AgentID] = struct{}{}
		}
	}
	for agentID := range agentIDs {
		if err := s.configSender.SendMonitorConfig(ctx, agentID, config, nil); err != nil {
			log.Printf("[Monitor] PushDisableConfigForCluster: send to agent %s failed: %v", agentID, err)
		} else {
			log.Printf("[Monitor] PushDisableConfigForCluster: sent disable config to agent %s", agentID)
		}
	}
}

func (s *Service) DeleteConfig(ctx context.Context, clusterID uint) error {
	return s.repo.DeleteConfigByClusterID(ctx, clusterID)
}

func (s *Service) MarkConfigSynced(ctx context.Context, clusterID uint) error {
	config, err := s.repo.GetConfigByClusterID(ctx, clusterID)
	if err != nil {
		return err
	}
	now := time.Now()
	config.LastSyncAt = &now
	return s.repo.UpdateConfig(ctx, config)
}

func (s *Service) RecordEvent(ctx context.Context, event *ProcessEvent) error {
	if err := s.repo.CreateEvent(ctx, event); err != nil {
		return err
	}
	log.Printf("[Monitor] Recorded event: type=%s, cluster=%d, node=%d, pid=%d", event.EventType, event.ClusterID, event.NodeID, event.PID)
	s.notifyEventRecorded(ctx, event)
	return nil
}

func (s *Service) RecordEventFromReport(ctx context.Context, clusterID, nodeID, hostID uint, eventType ProcessEventType, pid int, processName, installDir, role string, details map[string]string) error {
	detailsJSON, _ := json.Marshal(details)
	event := &ProcessEvent{
		ClusterID:   clusterID,
		NodeID:      nodeID,
		HostID:      hostID,
		EventType:   eventType,
		PID:         pid,
		ProcessName: processName,
		InstallDir:  installDir,
		Role:        role,
		Details:     string(detailsJSON),
	}
	return s.RecordEvent(ctx, event)
}

func (s *Service) notifyEventRecorded(ctx context.Context, event *ProcessEvent) {
	if s.onEventRecorded == nil || event == nil {
		return
	}

	eventCopy := *event
	go func(parent context.Context, copied ProcessEvent) {
		hookCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := s.onEventRecorded(hookCtx, &copied); err != nil {
			log.Printf("[Monitor] onEventRecorded failed: cluster=%d event=%d type=%s err=%v",
				copied.ClusterID, copied.ID, copied.EventType, err)
		}
		_ = parent
	}(ctx, eventCopy)
}

func (s *Service) GetEvent(ctx context.Context, id uint) (*ProcessEvent, error) {
	return s.repo.GetEventByID(ctx, id)
}

func (s *Service) ListEvents(ctx context.Context, filter *ProcessEventFilter) ([]*ProcessEventWithHost, int64, error) {
	if filter.Page <= 0 {
		filter.Page = 1
	}
	if filter.PageSize <= 0 {
		filter.PageSize = 20
	}
	if filter.PageSize > 100 {
		filter.PageSize = 100
	}
	return s.repo.ListEventsWithHost(ctx, filter)
}

func (s *Service) ListClusterEvents(ctx context.Context, clusterID uint, limit int) ([]*ProcessEvent, error) {
	if limit <= 0 {
		limit = 50
	}
	return s.repo.ListEventsByClusterID(ctx, clusterID, limit)
}

func (s *Service) DeleteClusterEvents(ctx context.Context, clusterID uint) error {
	return s.repo.DeleteEventsByClusterID(ctx, clusterID)
}

func (s *Service) GetLatestNodeEvent(ctx context.Context, nodeID uint) (*ProcessEvent, error) {
	return s.repo.GetLatestEventByNodeID(ctx, nodeID)
}

func (s *Service) GetLatestNodeEventByTypes(ctx context.Context, nodeID uint, eventTypes []ProcessEventType) (*ProcessEvent, error) {
	return s.repo.GetLatestEventByNodeIDAndTypes(ctx, nodeID, eventTypes)
}

func (s *Service) HasNodeEventAfter(ctx context.Context, nodeID uint, after time.Time, eventTypes []ProcessEventType) (bool, *ProcessEvent, error) {
	return s.repo.HasNodeEventAfter(ctx, nodeID, after, eventTypes)
}

func (s *Service) ListNodeEventsAfter(ctx context.Context, nodeIDs []uint, after time.Time, eventTypes []ProcessEventType) ([]ProcessEvent, error) {
	return s.repo.ListNodeEventsAfter(ctx, nodeIDs, after, eventTypes)
}

func (s *Service) GetLatestSubjectEventByTypes(ctx context.Context, clusterID, nodeID, hostID uint, eventTypes []ProcessEventType) (*ProcessEvent, error) {
	return s.repo.GetLatestEventBySubject(ctx, clusterID, nodeID, hostID, eventTypes)
}

func (s *Service) ListLatestEventsByTypes(ctx context.Context, clusterID uint, eventTypes []ProcessEventType) ([]ProcessEvent, error) {
	return s.repo.ListLatestEventsByTypes(ctx, clusterID, eventTypes)
}

func (s *Service) GetLatestSubjectEventByTypesAndProcess(ctx context.Context, clusterID, nodeID, hostID uint, processName string, eventTypes []ProcessEventType) (*ProcessEvent, error) {
	return s.repo.GetLatestEventBySubjectWithProcess(ctx, clusterID, nodeID, hostID, processName, eventTypes)
}

func (s *Service) ListClusterEventsAfter(ctx context.Context, clusterIDs []uint, after time.Time, eventTypes []ProcessEventType) ([]ProcessEvent, error) {
	return s.repo.ListClusterEventsAfter(ctx, clusterIDs, after, eventTypes)
}

func (s *Service) GetEventStats(ctx context.Context, clusterID uint, since *time.Time) (map[ProcessEventType]int64, error) {
	stats := make(map[ProcessEventType]int64)
	eventTypes := []ProcessEventType{
		EventTypeStarted,
		EventTypeStopped,
		EventTypeCrashed,
		EventTypeRestarted,
		EventTypeRestartFailed,
		EventTypeRestartLimitReached,
		EventTypeNodeOffline,
		EventTypeNodeRecovered,
	}
	for _, eventType := range eventTypes {
		count, err := s.repo.CountEventsByType(ctx, clusterID, eventType, since)
		if err != nil {
			return nil, err
		}
		stats[eventType] = count
	}
	return stats, nil
}
