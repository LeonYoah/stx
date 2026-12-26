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

import "time"

const (
	DefaultFingerprintVersion = "v1"
)

type SeatunnelErrorGroup struct {
	ID                 uint      `json:"id" gorm:"primaryKey;autoIncrement"`
	Fingerprint        string    `json:"fingerprint" gorm:"size:64;uniqueIndex;not null"`
	FingerprintVersion string    `json:"fingerprint_version" gorm:"size:20;not null"`
	Title              string    `json:"title" gorm:"type:text"`
	ExceptionClass     string    `json:"exception_class" gorm:"size:255;index"`
	NormalizedText     string    `json:"normalized_text" gorm:"type:text"`
	SampleMessage      string    `json:"sample_message" gorm:"type:text"`
	SampleEvidence     string    `json:"sample_evidence" gorm:"type:text"`
	OccurrenceCount    int64     `json:"occurrence_count" gorm:"default:0"`
	FirstSeenAt        time.Time `json:"first_seen_at" gorm:"index"`
	LastSeenAt         time.Time `json:"last_seen_at" gorm:"index"`
	LastClusterID      uint      `json:"last_cluster_id" gorm:"index"`
	LastNodeID         uint      `json:"last_node_id" gorm:"index"`
	LastHostID         uint      `json:"last_host_id" gorm:"index"`
	CreatedAt          time.Time `json:"created_at" gorm:"autoCreateTime"`
	UpdatedAt          time.Time `json:"updated_at" gorm:"autoUpdateTime"`
}

func (SeatunnelErrorGroup) TableName() string {
	return "diagnostics_error_groups"
}

type SeatunnelErrorEvent struct {
	ID             uint      `json:"id" gorm:"primaryKey;autoIncrement"`
	ErrorGroupID   uint      `json:"error_group_id" gorm:"not null;index:idx_diagnostics_error_events_cluster_error_group,priority:2;index:idx_diag_err_events_group_occurred,priority:1"`
	Fingerprint    string    `json:"fingerprint" gorm:"size:64;index;not null"`
	ClusterID      uint      `json:"cluster_id" gorm:"index:idx_diagnostics_error_events_cluster_error_group,priority:1;index:idx_diag_err_events_cluster_occurred,priority:1"`
	NodeID         uint      `json:"node_id" gorm:"index"`
	HostID         uint      `json:"host_id" gorm:"index"`
	AgentID        string    `json:"agent_id" gorm:"size:100;index;not null"`
	Role           string    `json:"role" gorm:"size:20"`
	InstallDir     string    `json:"install_dir" gorm:"size:255"`
	SourceFile     string    `json:"source_file" gorm:"size:500"`
	SourceKind     string    `json:"source_kind" gorm:"size:20"`
	JobID          string    `json:"job_id" gorm:"size:100;index"`
	OccurredAt     time.Time `json:"occurred_at" gorm:"index;index:idx_diag_err_events_cluster_occurred,priority:2;index:idx_diag_err_events_group_occurred,priority:2"`
	Message        string    `json:"message" gorm:"type:text"`
	ExceptionClass string    `json:"exception_class" gorm:"size:255;index"`
	NormalizedText string    `json:"normalized_text" gorm:"type:text"`
	Evidence       string    `json:"evidence" gorm:"type:text"`
	CursorStart    int64     `json:"cursor_start"`
	CursorEnd      int64     `json:"cursor_end"`
	CreatedAt      time.Time `json:"created_at" gorm:"autoCreateTime;index"`
}

func (SeatunnelErrorEvent) TableName() string {
	return "diagnostics_error_events"
}

type SeatunnelLogCursor struct {
	ID             uint       `json:"id" gorm:"primaryKey;autoIncrement"`
	AgentID        string     `json:"agent_id" gorm:"size:80;not null;uniqueIndex:idx_diag_log_cursor"`
	HostID         uint       `json:"host_id" gorm:"index"`
	ClusterID      uint       `json:"cluster_id" gorm:"index"`
	NodeID         uint       `json:"node_id" gorm:"index"`
	InstallDir     string     `json:"install_dir" gorm:"size:128;not null;uniqueIndex:idx_diag_log_cursor"`
	Role           string     `json:"role" gorm:"size:20;not null;uniqueIndex:idx_diag_log_cursor"`
	SourceFile     string     `json:"source_file" gorm:"size:255;not null;uniqueIndex:idx_diag_log_cursor"`
	CursorOffset   int64      `json:"cursor_offset"`
	LastOccurredAt *time.Time `json:"last_occurred_at"`
	CreatedAt      time.Time  `json:"created_at" gorm:"autoCreateTime"`
	UpdatedAt      time.Time  `json:"updated_at" gorm:"autoUpdateTime"`
}

func (SeatunnelLogCursor) TableName() string {
	return "diagnostics_log_cursors"
}

type IngestSeatunnelErrorRequest struct {
	ClusterID   uint      `json:"cluster_id"`
	NodeID      uint      `json:"node_id"`
	HostID      uint      `json:"host_id"`
	AgentID     string    `json:"agent_id"`
	PodName     string    `json:"pod_name,omitempty"`
	Role        string    `json:"role"`
	InstallDir  string    `json:"install_dir"`
	SourceFile  string    `json:"source_file"`
	SourceKind  string    `json:"source_kind"`
	JobID       string    `json:"job_id"`
	OccurredAt  time.Time `json:"occurred_at"`
	Message     string    `json:"message"`
	Evidence    string    `json:"evidence"`
	CursorStart int64     `json:"cursor_start"`
	CursorEnd   int64     `json:"cursor_end"`
}

type SeatunnelErrorGroupFilter struct {
	ClusterID      uint       `json:"cluster_id"`
	ClusterIDs     []uint     `json:"-"`
	Environment    string     `json:"environment,omitempty"`
	NodeID         uint       `json:"node_id"`
	HostID         uint       `json:"host_id"`
	Role           string     `json:"role"`
	JobID          string     `json:"job_id"`
	Keyword        string     `json:"keyword"`
	ExceptionClass string     `json:"exception_class"`
	StartTime      *time.Time `json:"start_time"`
	EndTime        *time.Time `json:"end_time"`
	MinOccurrences *int       `json:"min_occurrences"`
	MaxOccurrences *int       `json:"max_occurrences"`
	Page           int        `json:"page"`
	PageSize       int        `json:"page_size"`
}

type SeatunnelErrorEventFilter struct {
	ErrorGroupID   uint       `json:"error_group_id"`
	ClusterID      uint       `json:"cluster_id"`
	ClusterIDs     []uint     `json:"-"`
	Environment    string     `json:"environment,omitempty"`
	NodeID         uint       `json:"node_id"`
	HostID         uint       `json:"host_id"`
	Role           string     `json:"role"`
	JobID          string     `json:"job_id"`
	Keyword        string     `json:"keyword"`
	ExceptionClass string     `json:"exception_class"`
	StartTime      *time.Time `json:"start_time"`
	EndTime        *time.Time `json:"end_time"`
	Page           int        `json:"page"`
	PageSize       int        `json:"page_size"`
}

type SeatunnelErrorGroupInfo struct {
	ID                 uint      `json:"id"`
	Fingerprint        string    `json:"fingerprint"`
	FingerprintVersion string    `json:"fingerprint_version"`
	Title              string    `json:"title"`
	ExceptionClass     string    `json:"exception_class"`
	SampleMessage      string    `json:"sample_message"`
	OccurrenceCount    int64     `json:"occurrence_count"`
	FirstSeenAt        time.Time `json:"first_seen_at"`
	LastSeenAt         time.Time `json:"last_seen_at"`
	LastClusterID      uint      `json:"last_cluster_id"`
	ClusterEnvironment string    `json:"cluster_environment,omitempty"`
	LastNodeID         uint      `json:"last_node_id"`
	LastHostID         uint      `json:"last_host_id"`
	LastHostName       string    `json:"last_host_name"`
	LastHostIP         string    `json:"last_host_ip"`
}

func (g *SeatunnelErrorGroup) ToInfo(display *DiagnosticHostDisplayContext) *SeatunnelErrorGroupInfo {
	if g == nil {
		return nil
	}
	info := &SeatunnelErrorGroupInfo{
		ID:                 g.ID,
		Fingerprint:        g.Fingerprint,
		FingerprintVersion: g.FingerprintVersion,
		Title:              g.Title,
		ExceptionClass:     g.ExceptionClass,
		SampleMessage:      g.SampleMessage,
		OccurrenceCount:    g.OccurrenceCount,
		FirstSeenAt:        g.FirstSeenAt,
		LastSeenAt:         g.LastSeenAt,
		LastClusterID:      g.LastClusterID,
		LastNodeID:         g.LastNodeID,
		LastHostID:         g.LastHostID,
	}
	if display != nil {
		info.LastHostName = display.HostName
		info.LastHostIP = display.HostIP
	}
	return info
}

type SeatunnelErrorEventInfo struct {
	ID                 uint      `json:"id"`
	ErrorGroupID       uint      `json:"error_group_id"`
	Fingerprint        string    `json:"fingerprint"`
	ClusterID          uint      `json:"cluster_id"`
	ClusterEnvironment string    `json:"cluster_environment,omitempty"`
	NodeID             uint      `json:"node_id"`
	HostID             uint      `json:"host_id"`
	HostName           string    `json:"host_name"`
	HostIP             string    `json:"host_ip"`
	AgentID            string    `json:"agent_id"`
	Role               string    `json:"role"`
	InstallDir         string    `json:"install_dir"`
	SourceFile         string    `json:"source_file"`
	SourceKind         string    `json:"source_kind"`
	JobID              string    `json:"job_id"`
	OccurredAt         time.Time `json:"occurred_at"`
	Message            string    `json:"message"`
	ExceptionClass     string    `json:"exception_class"`
	Evidence           string    `json:"evidence"`
	CursorStart        int64     `json:"cursor_start"`
	CursorEnd          int64     `json:"cursor_end"`
}

func (e *SeatunnelErrorEvent) ToInfo(display *DiagnosticHostDisplayContext) *SeatunnelErrorEventInfo {
	if e == nil {
		return nil
	}
	info := &SeatunnelErrorEventInfo{
		ID:             e.ID,
		ErrorGroupID:   e.ErrorGroupID,
		Fingerprint:    e.Fingerprint,
		ClusterID:      e.ClusterID,
		NodeID:         e.NodeID,
		HostID:         e.HostID,
		AgentID:        e.AgentID,
		Role:           e.Role,
		InstallDir:     e.InstallDir,
		SourceFile:     e.SourceFile,
		SourceKind:     e.SourceKind,
		JobID:          e.JobID,
		OccurredAt:     e.OccurredAt,
		Message:        e.Message,
		ExceptionClass: e.ExceptionClass,
		Evidence:       e.Evidence,
		CursorStart:    e.CursorStart,
		CursorEnd:      e.CursorEnd,
	}
	if display != nil {
		info.HostName = display.HostName
		info.HostIP = display.HostIP
	}
	return info
}

type SeatunnelErrorGroupsData struct {
	Items    []*SeatunnelErrorGroupInfo `json:"items"`
	Total    int64                      `json:"total"`
	Page     int                        `json:"page"`
	PageSize int                        `json:"page_size"`
}

type SeatunnelErrorEventsData struct {
	Items    []*SeatunnelErrorEventInfo `json:"items"`
	Total    int64                      `json:"total"`
	Page     int                        `json:"page"`
	PageSize int                        `json:"page_size"`
}

type SeatunnelErrorGroupDetailData struct {
	Group  *SeatunnelErrorGroupInfo   `json:"group"`
	Events []*SeatunnelErrorEventInfo `json:"events"`
}

type DiagnosticHostDisplayContext struct {
	HostName string
	HostIP   string
}
