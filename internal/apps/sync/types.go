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

// CreateTaskRequest represents the payload for creating a sync workspace node.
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

// UpdateTaskRequest represents the payload for updating a sync workspace node.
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

// UpdateTaskPermissionsRequest 表示一次只修改共享权限字段的请求。
// UpdateTaskPermissionsRequest represents a partial sharing-permission update.
type UpdateTaskPermissionsRequest struct {
	// AccessLevel 是新式三态共享级别；与 is_public 同传时必须保持一致。
	// AccessLevel is the new three-state sharing level; when sent together with is_public they must agree.
	AccessLevel     *string `json:"access_level"`
	IsPublic        *bool   `json:"is_public"`
	CollaboratorIDs []uint  `json:"collaborator_ids"`
}

// PublishTaskRequest represents the payload for publishing a sync task.
type PublishTaskRequest struct {
	Comment string `json:"comment"`
}

// CreateGlobalVariableRequest represents one global variable payload.
// CreateGlobalVariableRequest 表示创建全局变量请求体。
type CreateGlobalVariableRequest struct {
	Key         string `json:"key" binding:"required"`
	Value       string `json:"value"`
	ValueType   string `json:"value_type"`
	Description string `json:"description"`
}

// UpdateGlobalVariableRequest represents one global variable update payload.
// UpdateGlobalVariableRequest 表示更新全局变量请求体。
type UpdateGlobalVariableRequest struct {
	Key         string `json:"key" binding:"required"`
	Value       string `json:"value"`
	ValueType   string `json:"value_type"`
	Description string `json:"description"`
}

// RecoverTaskRequest represents the payload for recovering from one previous job.
type RecoverTaskRequest struct {
	Comment string `json:"comment,omitempty"`
}

// CancelJobRequest represents stop-job behavior.
type CancelJobRequest struct {
	StopWithSavepoint bool `json:"stop_with_savepoint"`
}

// TaskDraftPayload represents one unsaved in-memory task draft used by actions.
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

// TaskActionRequest represents an action request with an optional unsaved draft.
type TaskActionRequest struct {
	Draft                *TaskDraftPayload            `json:"draft,omitempty"`
	Variables            map[string]string            `json:"variables,omitempty"`
	ExternalRef          string                       `json:"external_ref,omitempty"`
	ScheduleTime         string                       `json:"schedule_time,omitempty"`
	CloseJob             *bool                        `json:"close_job,omitempty"`
	ApplicationOverrides *k8s.ApplicationJobOverrides `json:"application_overrides,omitempty"`
}

// PreviewTaskRequest represents optional preview execution parameters.
type PreviewTaskRequest struct {
	RowLimit        int               `json:"row_limit"`
	TimeoutMinutes  int               `json:"timeout_minutes"`
	SourceNodeID    string            `json:"source_node_id,omitempty"`
	SourceIndex     *int              `json:"source_index,omitempty"`
	TransformNodeID string            `json:"transform_node_id,omitempty"`
	TransformIndex  *int              `json:"transform_index,omitempty"`
	Mode            string            `json:"mode,omitempty"`
	Draft           *TaskDraftPayload `json:"draft,omitempty"`
}

// RecoverJobRequest represents a recover request with an optional unsaved task draft.
type RecoverJobRequest struct {
	Draft *TaskDraftPayload `json:"draft,omitempty"`
}

// TaskFilter represents task list query filters.
type TaskFilter struct {
	Name   string
	Status TaskStatus
	Page   int
	Size   int
}

// JobFilter represents job instance list query filters.
type JobFilter struct {
	TaskID        uint
	RunType       RunType
	PlatformJobID string
	EngineJobID   string
	// JobID は内部数値 ID（UI の #N 表示）での完全一致検索用。
	// JobID filters by the internal numeric id (the UI's #N display).
	JobID       uint
	OwnerUserID uint
	IncludeAll  bool
	Page        int
	Size        int
	// VisibleTaskIDs 是非管理员可查看的任务；与 OwnerUserID 取并集（自己创建的作业 + 可见任务下的作业）。
	// VisibleTaskIDs are tasks a non-admin may view; unioned with OwnerUserID (own jobs + jobs under visible tasks).
	VisibleTaskIDs []uint
	// Statuses / Mode / ClusterID / Keyword 是全局作业列表的筛选条件，均可为空。
	// Statuses / Mode / ClusterID / Keyword are the global job list filters; all optional.
	Statuses  []JobStatus
	Mode      string
	ClusterID uint
	Keyword   string
	// Source 为空表示全部来源，否则只取 stx 或 external。
	// Source empty means every source; otherwise only stx or external.
	Source JobSource
	// Sort 为空时保持 created_at DESC，兼容旧调用方；取值见 jobListSort*。
	// Sort keeps created_at DESC when empty for old callers; see jobListSort* for values.
	Sort  string
	Order string
	// ExcludeRunTypes 排除的运行类型；全局作业列表用它去掉预览运行。
	// ExcludeRunTypes are run types to leave out; the global job list uses it to drop preview runs.
	ExcludeRunTypes []RunType
	// IDs 限定作业 ID（sparklines 用它和可见范围求交集）。
	// IDs restricts job IDs (sparklines intersect them with the visibility scope).
	IDs []uint
	// FinishedAfter / FinishedBefore 按结束时间筛选（首页统计 24 小时失败数用）。
	// FinishedAfter / FinishedBefore filter by finish time (used for the home page's 24h failure counts).
	FinishedAfter  *time.Time
	FinishedBefore *time.Time
	// ActiveFrom / ActiveTo 是「窗口内活跃」重叠筛选：作业在 [ActiveFrom, ActiveTo] 内运行过才命中——
	// 条件为 started_at <= ActiveTo（含未启动的排队作业）且 finished_at >= ActiveFrom（含仍在运行的作业）。
	// 大盘作业页签的时间窗（15m/1h/…/自定义）翻译成它，运行中的作业在任何窗口都会出现。
	// ActiveFrom / ActiveTo is the "active within window" overlap filter: a job matches when it ran during
	// [ActiveFrom, ActiveTo] — started_at <= ActiveTo (pending jobs count) and finished_at >= ActiveFrom
	// (running jobs count). The dashboard jobs tab maps its range picker to it, so a running job shows in
	// every window.
	ActiveFrom *time.Time
	ActiveTo   *time.Time
}

// ValidateResult represents validation result payload.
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

// MarshalJSON 保证 errors / warnings 始终序列化为数组而不是 null。
// 多条提前返回路径（如未定义模板变量）只填了部分字段，nil 切片会被编码成 null，
// 前端按数组读取 length 时会直接崩溃。
// MarshalJSON guarantees errors / warnings always encode as arrays, never null.
// Several early-return paths (e.g. undefined template variables) fill only some
// fields; nil slices would encode as null and crash clients reading .length.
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

// ValidateCheck 表示单个连接器配置/连接探测校验结果条目。
// ValidateCheck represents one connector config/connection validation entry.
type ValidateCheck struct {
	NodeID        string `json:"node_id"`
	Kind          string `json:"kind"`
	ConnectorType string `json:"connector_type"`
	Target        string `json:"target,omitempty"`
	ProbeMethod   string `json:"probe_method,omitempty"`
	Status        string `json:"status"`
	Message       string `json:"message"`
}

// DAGResult represents DAG response payload.
type DAGResult struct {
	Nodes       []JSONMap `json:"nodes"`
	Edges       []JSONMap `json:"edges"`
	WebUIJob    JSONMap   `json:"webui_job,omitempty"`
	SimpleGraph bool      `json:"simple_graph,omitempty"`
	Warnings    []string  `json:"warnings,omitempty"`
}

// PreviewSnapshot represents one incremental preview snapshot payload.
// PreviewSnapshot 表示一次增量预览快照返回。
type PreviewSnapshot struct {
	SessionID      uint                `json:"session_id"`
	JobInstanceID  uint                `json:"job_instance_id"`
	PlatformJobID  string              `json:"platform_job_id"`
	EngineJobID    string              `json:"engine_job_id"`
	Status         string              `json:"status"`
	EmptyReason    string              `json:"empty_reason,omitempty"`
	RowLimit       int                 `json:"row_limit"`
	TimeoutMinutes int                 `json:"timeout_minutes"`
	TotalRows      int                 `json:"total_rows"`
	TableCount     int                 `json:"table_count"`
	Truncated      bool                `json:"truncated"`
	InjectedScript string              `json:"injected_script,omitempty"`
	ContentFormat  string              `json:"content_format,omitempty"`
	Tables         []*PreviewTableData `json:"tables"`
	SelectedTable  *PreviewTableData   `json:"selected_table,omitempty"`
	Warnings       []string            `json:"warnings,omitempty"`
}

// PreviewTableData represents one table group inside a preview snapshot.
// PreviewTableData 表示预览快照中的单张表数据。
type PreviewTableData struct {
	ID        uint                     `json:"id"`
	TablePath string                   `json:"table_path"`
	Columns   []string                 `json:"columns"`
	RowCount  int                      `json:"row_count"`
	Rows      []map[string]interface{} `json:"rows,omitempty"`
}

// CheckpointSnapshot represents checkpoint overview and history for one job.
// CheckpointSnapshot 表示单个作业的 checkpoint 概览与历史。
type CheckpointSnapshot struct {
	JobInstanceID uint                      `json:"job_instance_id"`
	PlatformJobID string                    `json:"platform_job_id"`
	EngineJobID   string                    `json:"engine_job_id"`
	Status        string                    `json:"status"`
	EmptyReason   string                    `json:"empty_reason,omitempty"`
	Message       string                    `json:"message,omitempty"`
	Overview      *EngineCheckpointOverview `json:"overview,omitempty"`
	History       []*EngineCheckpointRecord `json:"history,omitempty"`
}

// TaskListData represents task list response data.
type TaskListData struct {
	Total int64   `json:"total"`
	Items []*Task `json:"items"`
}

// TaskVersionListData represents paginated task versions.
type TaskVersionListData struct {
	Total int64          `json:"total"`
	Items []*TaskVersion `json:"items"`
}

// JobListData represents job list response data.
type JobListData struct {
	Total int64          `json:"total"`
	Items []*JobInstance `json:"items"`
	// StatusCounts 只在 with_counts=1 时返回：按状态组计数，不受状态筛选影响。
	// StatusCounts is returned only with with_counts=1: counts per status group, ignoring the status filter.
	StatusCounts map[string]int64 `json:"status_counts,omitempty"`
}

// GlobalVariableListData represents paginated global variables.
type GlobalVariableListData struct {
	Total int64             `json:"total"`
	Items []*GlobalVariable `json:"items"`
}

// TaskTreeNode represents one node in the sync workspace tree.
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
	Content                 string          `json:"content"`
	JobName                 string          `json:"job_name"`
	Definition              JSONMap         `json:"definition"`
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

// TaskTreeData represents tree response payload.
type TaskTreeData struct {
	Items []*TaskTreeNode `json:"items"`
}
