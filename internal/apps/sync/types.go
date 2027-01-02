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

package sync

import (
	"encoding/json"
	"time"

	"github.com/LeonYoah/stx/internal/pkg/k8s"
)

type CreateTaskRequest struct {
	ParentID      *uint   `json:"parent_id"`
	NodeType      string  `json:"node_type"`
	Name          string  `json:"name" binding:"required"`
	Description   string  `json:"description"`
	ClusterID     uint    `json:"cluster_id"`
	EngineVersion string  `json:"engine_version"`
	Mode          string  `json:"mode"`
	ContentFormat string  `json:"content_format"`
	Content       string  `json:"content"`
	JobName       string  `json:"job_name"`
	SortOrder     int     `json:"sort_order"`
	Definition    JSONMap `json:"definition"`
}

type UpdateTaskRequest struct {
	ParentID      *uint   `json:"parent_id"`
	NodeType      string  `json:"node_type"`
	Name          string  `json:"name" binding:"required"`
	Description   string  `json:"description"`
	ClusterID     uint    `json:"cluster_id"`
	EngineVersion string  `json:"engine_version"`
	Mode          string  `json:"mode"`
	ContentFormat string  `json:"content_format"`
	Content       string  `json:"content"`
	JobName       string  `json:"job_name"`
	SortOrder     int     `json:"sort_order"`
	Definition    JSONMap `json:"definition"`
}

type UpdateTaskPermissionsRequest struct {
	AccessLevel     *string `json:"access_level"`
	IsPublic        *bool   `json:"is_public"`
	CollaboratorIDs []uint  `json:"collaborator_ids"`
}

type PublishTaskRequest struct {
	Comment string `json:"comment"`
}

type CreateGlobalVariableRequest struct {
	Env         string `json:"env"`
	Key         string `json:"key" binding:"required"`
	Value       string `json:"value"`
	ValueType   string `json:"value_type"`
	Description string `json:"description"`
}

type UpdateGlobalVariableRequest struct {
	keepValue, keepDescription bool
	Env                        *string `json:"env"`
	Key                        string  `json:"key"`
	Value                      string  `json:"value"`
	ValueType                  string  `json:"value_type"`
	Description                string  `json:"description"`
}

type RecoverTaskRequest struct {
	Comment string `json:"comment,omitempty"`
}

type CancelJobRequest struct {
	StopWithSavepoint bool `json:"stop_with_savepoint"`
}

type TaskDraftPayload struct {
	Name          string  `json:"name"`
	Description   string  `json:"description"`
	ClusterID     uint    `json:"cluster_id"`
	EngineVersion string  `json:"engine_version"`
	Mode          string  `json:"mode"`
	ContentFormat string  `json:"content_format"`
	Content       string  `json:"content"`
	JobName       string  `json:"job_name"`
	Definition    JSONMap `json:"definition"`
}

type TaskActionRequest struct {
	GuardID              string                       `json:"guard_id,omitempty" binding:"omitempty,uuid4"`
	Draft                *TaskDraftPayload            `json:"draft,omitempty"`
	Variables            map[string]string            `json:"variables,omitempty"`
	ExternalRef          string                       `json:"external_ref,omitempty"`
	ScheduleTime         string                       `json:"schedule_time,omitempty"`
	CloseJob             *bool                        `json:"close_job,omitempty"`
	ApplicationOverrides *k8s.ApplicationJobOverrides `json:"application_overrides,omitempty"`
}

type PreviewTaskRequest struct {
	requestBaseURL  string
	RowLimit        int               `json:"row_limit"`
	TimeoutMinutes  int               `json:"timeout_minutes"`
	SourceNodeID    string            `json:"source_node_id,omitempty"`
	SourceIndex     *int              `json:"source_index,omitempty"`
	TransformNodeID string            `json:"transform_node_id,omitempty"`
	TransformIndex  *int              `json:"transform_index,omitempty"`
	Mode            string            `json:"mode,omitempty"`
	Draft           *TaskDraftPayload `json:"draft,omitempty"`
}

type RecoverJobRequest struct {
	Draft       *TaskDraftPayload `json:"draft,omitempty"`
	RestoreMode string            `json:"restore_mode,omitempty"`
}

type TaskFilter struct {
	Name          string
	Keyword       string
	Status        TaskStatus
	NodeType      TaskNodeType
	FolderID      uint
	ClusterID     uint
	HasClusterID  bool
	Environment   string
	PublishStatus string
	ScheduleState string
	Mode          TaskMode
	IDs           []uint
	Lite          bool
	WithCounts    bool
	Page          int
	Size          int
}

type JobFilter struct {
	includeExternalHistory bool
	TaskID                 uint
	RunType                RunType
	PlatformJobID          string
	EngineJobID            string
	JobID                  uint
	OwnerUserID            uint
	IncludeAll             bool
	Page                   int
	Size                   int
	VisibleTaskIDs         []uint
	Statuses               []JobStatus
	Mode                   string
	ClusterID              uint
	Environment            string
	ClusterIDs             []uint
	EmptyClusterMatch      bool
	Keyword                string
	SinkTable              string
	SourceTable            string
	Source                 JobSource
	Sort                   string
	Order                  string
	ExcludeRunTypes        []RunType
	IDs                    []uint
	FinishedAfter          *time.Time
	FinishedBefore         *time.Time
	ActiveFrom             *time.Time
	ActiveTo               *time.Time
}

type ValidateResult struct {
	Valid         bool              `json:"valid"`
	Errors        []string          `json:"errors"`
	Warnings      []string          `json:"warnings"`
	Summary       string            `json:"summary"`
	Resolved      map[string]string `json:"resolved,omitempty"`
	DetectedVars  []string          `json:"detected_vars,omitempty"`
	DetectedFiles []string          `json:"detected_files,omitempty"`
	Checks        []ValidateCheck   `json:"checks,omitempty"`
}

func (r ValidateResult) MarshalJSON() ([]byte, error) {
	type validateResultJSON ValidateResult
	out := validateResultJSON(r)
	if out.Errors == nil {
		out.Errors = []string{}
	}
	if out.Warnings == nil {
		out.Warnings = []string{}
	}
	return json.Marshal(out)
}

type ValidateCheck struct {
	NodeID        string `json:"node_id"`
	Kind          string `json:"kind"`
	ConnectorType string `json:"connector_type"`
	Target        string `json:"target,omitempty"`
	ProbeMethod   string `json:"probe_method,omitempty"`
	Status        string `json:"status"`
	Severity      string `json:"severity,omitempty"`
	Message       string `json:"message"`
	TableTotal    int    `json:"table_total,omitempty"`
	TableChecked  int    `json:"table_checked,omitempty"`
	TableVerified int    `json:"table_verified,omitempty"`
	DurationMs    int64  `json:"duration_ms,omitempty"`
}

type DAGResult struct {
	Nodes       []JSONMap `json:"nodes"`
	Edges       []JSONMap `json:"edges"`
	WebUIJob    JSONMap   `json:"webui_job,omitempty"`
	SimpleGraph bool      `json:"simple_graph,omitempty"`
	Warnings    []string  `json:"warnings,omitempty"`
}

type PreviewSnapshot struct {
	SessionID           uint                `json:"session_id"`
	JobInstanceID       uint                `json:"job_instance_id"`
	PlatformJobID       string              `json:"platform_job_id"`
	EngineJobID         string              `json:"engine_job_id"`
	Status              string              `json:"status"`
	EmptyReason         string              `json:"empty_reason,omitempty"`
	RowLimit            int                 `json:"row_limit"`
	TimeoutMinutes      int                 `json:"timeout_minutes"`
	TotalRows           int                 `json:"total_rows"`
	TableCount          int                 `json:"table_count"`
	TotalSchemaChanges  int                 `json:"total_schema_changes"`
	SchemaMismatchCount int                 `json:"schema_mismatch_count,omitempty"`
	PreviewSinkMode     string              `json:"preview_sink_mode,omitempty"`
	Truncated           bool                `json:"truncated"`
	InjectedScript      string              `json:"injected_script,omitempty"`
	ContentFormat       string              `json:"content_format,omitempty"`
	Tables              []*PreviewTableData `json:"tables"`
	SelectedTable       *PreviewTableData   `json:"selected_table,omitempty"`
	Warnings            []string            `json:"warnings,omitempty"`
}

type PreviewSchemaChange struct {
	ID            uint                   `json:"id"`
	EventIndex    int                    `json:"event_index"`
	AfterRowIndex int                    `json:"after_row_index"`
	SchemaVersion int                    `json:"schema_version"`
	EventType     string                 `json:"event_type"`
	IsRestore     bool                   `json:"is_restore,omitempty"`
	Statement     string                 `json:"statement,omitempty"`
	Detail        map[string]interface{} `json:"detail,omitempty"`
	BeforeColumns []string               `json:"before_columns"`
	AfterColumns  []string               `json:"after_columns"`
	OccurredAt    string                 `json:"occurred_at"`
}

type PreviewTableData struct {
	ID                  uint                     `json:"id"`
	TablePath           string                   `json:"table_path"`
	Columns             []string                 `json:"columns"`
	RowCount            int                      `json:"row_count"`
	Rows                []map[string]interface{} `json:"rows,omitempty"`
	SchemaChangeCount   int                      `json:"schema_change_count"`
	SchemaMismatchCount int                      `json:"schema_mismatch_count,omitempty"`
	SchemaChanges       []*PreviewSchemaChange   `json:"schema_changes,omitempty"`
}

type CheckpointSnapshot struct {
	JobInstanceID uint                      `json:"job_instance_id"`
	PlatformJobID string                    `json:"platform_job_id"`
	EngineJobID   string                    `json:"engine_job_id"`
	Status        string                    `json:"status"`
	Available     bool                      `json:"available"`
	EmptyReason   string                    `json:"empty_reason,omitempty"`
	Message       string                    `json:"message,omitempty"`
	Overview      *EngineCheckpointOverview `json:"overview,omitempty"`
	History       []*EngineCheckpointRecord `json:"history,omitempty"`
}

type TaskListData struct {
	Total         int64            `json:"total"`
	Items         []*Task          `json:"items"`
	PublishCounts map[string]int64 `json:"publish_counts,omitempty"`
}

type TaskVersionListData struct {
	Total int64          `json:"total"`
	Items []*TaskVersion `json:"items"`
}

type JobListData struct {
	Total        int64            `json:"total"`
	Items        []*JobInstance   `json:"items"`
	StatusCounts map[string]int64 `json:"status_counts,omitempty"`
}

type GlobalVariableListData struct {
	Total int64             `json:"total"`
	Items []*GlobalVariable `json:"items"`
}

type TaskTreeNode struct {
	ID                      uint            `json:"id"`
	ParentID                *uint           `json:"parent_id,omitempty"`
	NodeType                TaskNodeType    `json:"node_type"`
	Name                    string          `json:"name"`
	Description             string          `json:"description"`
	ClusterID               uint            `json:"cluster_id"`
	EngineVersion           string          `json:"engine_version"`
	Mode                    TaskMode        `json:"mode"`
	Status                  TaskStatus      `json:"status"`
	ContentFormat           ContentFormat   `json:"content_format"`
	Content                 string          `json:"content,omitempty"`
	JobName                 string          `json:"job_name"`
	Definition              JSONMap         `json:"definition,omitempty"`
	SortOrder               int             `json:"sort_order"`
	CurrentVersion          int             `json:"current_version"`
	ScheduleEnabled         bool            `json:"schedule_enabled,omitempty"`
	ScheduleCronExpr        string          `json:"schedule_cron_expr,omitempty"`
	ScheduleTimezone        string          `json:"schedule_timezone,omitempty"`
	ScheduleLastTriggeredAt *time.Time      `json:"schedule_last_triggered_at,omitempty"`
	ScheduleNextTriggeredAt *time.Time      `json:"schedule_next_triggered_at,omitempty"`
	CreatedBy               uint            `json:"created_by"`
	CanEdit                 bool            `json:"can_edit"`
	CanRun                  bool            `json:"can_run"`
	IsOwner                 bool            `json:"is_owner"`
	IsCollaborator          bool            `json:"is_collaborator"`
	IsPublicTask            bool            `json:"is_public"`
	AccessLevel             TaskAccessLevel `json:"access_level"`
	Children                []*TaskTreeNode `json:"children,omitempty"`
}

type TaskTreeData struct {
	Items []*TaskTreeNode `json:"items"`
}
