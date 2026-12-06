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
	"time"
)

type MonitorConfig struct {
	ID              uint       `json:"id" gorm:"primaryKey;autoIncrement"`
	ClusterID       uint       `json:"cluster_id" gorm:"uniqueIndex;not null"`
	AutoMonitor     bool       `json:"auto_monitor" gorm:"not null"`
	AutoRestart     bool       `json:"auto_restart" gorm:"not null"`
	MonitorInterval int        `json:"monitor_interval" gorm:"default:5"`
	RestartDelay    int        `json:"restart_delay" gorm:"default:10"`
	MaxRestarts     int        `json:"max_restarts" gorm:"default:3"`
	TimeWindow      int        `json:"time_window" gorm:"default:300"`
	CooldownPeriod  int        `json:"cooldown_period" gorm:"default:1800"`
	ConfigVersion   int        `json:"config_version" gorm:"default:1"`
	LastSyncAt      *time.Time `json:"last_sync_at"`
	Supported       *bool      `json:"supported,omitempty" gorm:"-"`
	CreatedAt       time.Time  `json:"created_at" gorm:"autoCreateTime"`
	UpdatedAt       time.Time  `json:"updated_at" gorm:"autoUpdateTime"`
}

func (MonitorConfig) TableName() string {
	return "monitor_configs"
}

type ProcessEventType string

const (
	EventTypeStarted                 ProcessEventType = "started"
	EventTypeStopped                 ProcessEventType = "stopped"
	EventTypeCrashed                 ProcessEventType = "crashed"
	EventTypeRestarted               ProcessEventType = "restarted"
	EventTypeRestartFailed           ProcessEventType = "restart_failed"
	EventTypeRestartLimitReached     ProcessEventType = "restart_limit_reached"
	EventTypeClusterRestartRequested ProcessEventType = "cluster_restart_requested"
	EventTypeNodeRestartRequested    ProcessEventType = "node_restart_requested"
	EventTypeNodeStopRequested       ProcessEventType = "node_stop_requested"
	EventTypeNodeOffline             ProcessEventType = "node_offline"
	EventTypeNodeRecovered           ProcessEventType = "node_recovered"
	EventTypeAgentOffline            ProcessEventType = "agent_offline"
	EventTypeAgentRecovered          ProcessEventType = "agent_recovered"
	EventTypeMasterUnavailable       ProcessEventType = "master_unavailable"
	EventTypeMasterRecovered         ProcessEventType = "master_recovered"
	EventTypeWorkerInsufficient      ProcessEventType = "worker_insufficient"
	EventTypeWorkerRecovered         ProcessEventType = "worker_recovered"
)

type ProcessEvent struct {
	ID          uint             `json:"id" gorm:"primaryKey;autoIncrement"`
	ClusterID   uint             `json:"cluster_id" gorm:"index:idx_process_events_cluster_type_created,priority:1;index:idx_process_events_cluster_created,priority:1"`
	NodeID      uint             `json:"node_id" gorm:"index:idx_process_events_node_type_created,priority:1;index:idx_process_events_node_created,priority:1"`
	HostID      uint             `json:"host_id" gorm:"index"`
	EventType   ProcessEventType `json:"event_type" gorm:"size:30;index;index:idx_process_events_node_type_created,priority:2;index:idx_process_events_cluster_type_created,priority:2"`
	PID         int              `json:"pid"`
	ProcessName string           `json:"process_name" gorm:"size:100"`
	InstallDir  string           `json:"install_dir" gorm:"size:255"`
	Role        string           `json:"role" gorm:"size:20"`
	Details     string           `json:"details" gorm:"type:text"`
	CreatedAt   time.Time        `json:"created_at" gorm:"autoCreateTime;index;index:idx_process_events_node_type_created,priority:3;index:idx_process_events_cluster_type_created,priority:3;index:idx_process_events_cluster_created,priority:2;index:idx_process_events_node_created,priority:2"`
}

func (ProcessEvent) TableName() string {
	return "process_events"
}

type UpdateMonitorConfigRequest struct {
	AutoMonitor     *bool `json:"auto_monitor"`
	AutoRestart     *bool `json:"auto_restart"`
	MonitorInterval *int  `json:"monitor_interval"`
	RestartDelay    *int  `json:"restart_delay"`
	MaxRestarts     *int  `json:"max_restarts"`
	TimeWindow      *int  `json:"time_window"`
	CooldownPeriod  *int  `json:"cooldown_period"`
}

func (r *UpdateMonitorConfigRequest) Validate() error {
	if r.MonitorInterval != nil {
		if *r.MonitorInterval < 1 || *r.MonitorInterval > 60 {
			return ErrInvalidMonitorInterval
		}
	}
	if r.RestartDelay != nil {
		if *r.RestartDelay < 1 || *r.RestartDelay > 300 {
			return ErrInvalidRestartDelay
		}
	}
	if r.MaxRestarts != nil {
		if *r.MaxRestarts < 1 || *r.MaxRestarts > 10 {
			return ErrInvalidMaxRestarts
		}
	}
	if r.TimeWindow != nil {
		if *r.TimeWindow < 60 || *r.TimeWindow > 3600 {
			return ErrInvalidTimeWindow
		}
	}
	if r.CooldownPeriod != nil {
		if *r.CooldownPeriod < 60 || *r.CooldownPeriod > 86400 {
			return ErrInvalidCooldownPeriod
		}
	}
	return nil
}

type ProcessEventFilter struct {
	ClusterID uint             `json:"cluster_id"`
	NodeID    uint             `json:"node_id"`
	HostID    uint             `json:"host_id"`
	EventType ProcessEventType `json:"event_type"`
	StartTime *time.Time       `json:"start_time"`
	EndTime   *time.Time       `json:"end_time"`
	Page      int              `json:"page"`
	PageSize  int              `json:"page_size"`
}

type ProcessEventWithHost struct {
	ProcessEvent
	Hostname string `json:"hostname"`
	IP       string `json:"ip"`
}

func DefaultMonitorConfig(clusterID uint) *MonitorConfig {
	return &MonitorConfig{
		ClusterID:       clusterID,
		AutoMonitor:     true,
		AutoRestart:     true,
		MonitorInterval: 5,
		RestartDelay:    10,
		MaxRestarts:     3,
		TimeWindow:      300,
		CooldownPeriod:  1800,
		ConfigVersion:   1,
	}
}
