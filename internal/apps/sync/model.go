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
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/LeonYoah/stx/internal/db"
)

// JSONMap represents JSON object payload stored in database.
// JSONMap 表示存储在数据库中的 JSON 对象载荷。
type JSONMap map[string]interface{}

// Value implements the driver.Valuer interface.
// Value 实现 driver.Valuer 接口。
func (m JSONMap) Value() (driver.Value, error) {
	if m == nil {
		return nil, nil
	}
	return json.Marshal(m)
}

// Scan implements the sql.Scanner interface.
// Scan 实现 sql.Scanner 接口。
func (m *JSONMap) Scan(value interface{}) error {
	bytes, err := db.JSONScanBytes(value)
	if err != nil {
		return fmt.Errorf("sync: failed to scan JSONMap: %w", err)
	}
	if len(bytes) == 0 {
		*m = nil
		return nil
	}
	return json.Unmarshal(bytes, m)
}

// JSONStringSlice represents one JSON-encoded string array.
// JSONStringSlice 表示一个 JSON 编码的字符串数组。
type JSONStringSlice []string

// Value implements the driver.Valuer interface.
// Value 实现 driver.Valuer 接口。
func (s JSONStringSlice) Value() (driver.Value, error) {
	if s == nil {
		return nil, nil
	}
	return json.Marshal(s)
}

// Scan implements the sql.Scanner interface.
// Scan 实现 sql.Scanner 接口。
func (s *JSONStringSlice) Scan(value interface{}) error {
	bytes, err := db.JSONScanBytes(value)
	if err != nil {
		return fmt.Errorf("sync: failed to scan JSONStringSlice: %w", err)
	}
	if len(bytes) == 0 {
		*s = nil
		return nil
	}
	return json.Unmarshal(bytes, s)
}

// TaskStatus represents sync task lifecycle status.
// TaskStatus 表示同步任务生命周期状态。
type TaskStatus string

const (
	TaskStatusDraft     TaskStatus = "draft"
	TaskStatusPublished TaskStatus = "published"
	TaskStatusArchived  TaskStatus = "archived"
)

// TaskMode represents sync task runtime mode.
// TaskMode 表示同步任务运行模式。
type TaskMode string

const (
	TaskModeStreaming TaskMode = "streaming"
	TaskModeBatch     TaskMode = "batch"
)

// TaskNodeType represents sync workspace node type.
// TaskNodeType 表示同步工作台节点类型。
type TaskNodeType string

const (
	TaskNodeTypeFolder TaskNodeType = "folder"
	TaskNodeTypeFile   TaskNodeType = "file"
)

// ContentFormat represents the editor content format.
// ContentFormat 表示编辑器内容格式。
type ContentFormat string

const (
	ContentFormatHOCON ContentFormat = "hocon"
	ContentFormatJSON  ContentFormat = "json"
)

// RunType represents sync job instance run type.
// RunType 表示同步作业实例运行类型。
type RunType string

const (
	RunTypePreview  RunType = "preview"
	RunTypeRun      RunType = "run"
	RunTypeRecover  RunType = "recover"
	RunTypeSchedule RunType = "schedule"
	RunTypeExternal RunType = "external"
)

// JobSource 表示作业由谁提交：STX 自己提交，或在 SeaTunnel 集群上被外部（CLI、REST、其他调度器）提交后由对账发现。
// JobSource tells who submitted a job: STX itself, or an external client (CLI, REST, other schedulers) whose job
// the reconciler discovered on the SeaTunnel cluster.
type JobSource string

const (
	JobSourceSTX      JobSource = "stx"
	JobSourceExternal JobSource = "external"
)

// JobStatus represents sync job instance status.
// JobStatus 表示同步作业实例状态。
type JobStatus string

const (
	JobStatusPending         JobStatus = "pending"
	JobStatusRunning         JobStatus = "running"
	JobStatusCancelRequested JobStatus = "cancel_requested"
	JobStatusCancelling      JobStatus = "cancelling"
	// JobStatusDoingSavepoint mirrors SeaTunnel DOING_SAVEPOINT (stop-with-savepoint in progress).
	// JobStatusDoingSavepoint 对应引擎 DOING_SAVEPOINT（带 Savepoint 停止进行中）。
	JobStatusDoingSavepoint JobStatus = "doing_savepoint"
	// JobStatusFailing mirrors SeaTunnel FAILING (transitioning to FAILED).
	// JobStatusFailing 对应引擎 FAILING（正在失败、尚未 FAILED）。
	JobStatusFailing  JobStatus = "failing"
	JobStatusSuccess  JobStatus = "success"
	JobStatusFailed   JobStatus = "failed"
	JobStatusCanceled JobStatus = "canceled"
	// JobStatusSavepointDone mirrors SeaTunnel SAVEPOINT_DONE (terminal after savepoint stop).
	// JobStatusSavepointDone 对应引擎 SAVEPOINT_DONE（Savepoint 停止完成的终态）。
	JobStatusSavepointDone JobStatus = "savepoint_done"
)

// JobSyncState 描述 STX 与 SeaTunnel 引擎状态对齐的新鲜度，不等同于作业生命周期 status。
// JobSyncState describes how fresh STX's cached engine view is; it is not the job lifecycle status.
type JobSyncState string

const (
	JobSyncStateOK       JobSyncState = "ok"
	JobSyncStateDegraded JobSyncState = "degraded"
	JobSyncStateStale    JobSyncState = "stale"
	JobSyncStateUnknown  JobSyncState = "unknown"
)

// TaskAccessLevel 表示工作台同步任务的团队共享访问级别。
// TaskAccessLevel represents the workspace sharing access level of a sync task.
type TaskAccessLevel string

const (
	// TaskAccessLevelPrivate 私有：仅所有者、管理员与指定共建者可见、可编辑运行。
	// TaskAccessLevelPrivate restricts visibility and editing to the owner, admins and named collaborators.
	TaskAccessLevelPrivate TaskAccessLevel = "private"
	// TaskAccessLevelPublicReadOnly 公开只读：全员可查看，仅所有者、管理员与共建者可编辑运行。
	// TaskAccessLevelPublicReadOnly lets everyone view while only owner, admins and collaborators may edit or run.
	TaskAccessLevelPublicReadOnly TaskAccessLevel = "public_readonly"
	// TaskAccessLevelPublicEditable 公开可协作：全员可查看、编辑与运行；删除与权限管理仍归所有者/管理员。
	// TaskAccessLevelPublicEditable lets everyone view, edit and run; delete and permission management stay owner/admin only.
	TaskAccessLevelPublicEditable TaskAccessLevel = "public_editable"
)

// normalizeTaskAccessLevel 把外部输入归一化为合法的三态共享级别，其余值返回 ErrInvalidTaskAccessLevel。
// normalizeTaskAccessLevel normalizes external input into a valid three-state access level;
// any other value returns ErrInvalidTaskAccessLevel.
func normalizeTaskAccessLevel(raw string) (TaskAccessLevel, error) {
	switch TaskAccessLevel(strings.ToLower(strings.TrimSpace(raw))) {
	case TaskAccessLevelPrivate:
		return TaskAccessLevelPrivate, nil
	case TaskAccessLevelPublicReadOnly:
		return TaskAccessLevelPublicReadOnly, nil
	case TaskAccessLevelPublicEditable:
		return TaskAccessLevelPublicEditable, nil
	default:
		return "", ErrInvalidTaskAccessLevel
	}
}

// Task represents one sync studio workspace node.
// Task 表示一个数据同步工作台节点。
type Task struct {
	ID            uint          `json:"id" gorm:"primaryKey;autoIncrement"`
	ParentID      *uint         `json:"parent_id,omitempty" gorm:"index"`
	NodeType      TaskNodeType  `json:"node_type" gorm:"size:20;not null;default:file;index"`
	Name          string        `json:"name" gorm:"size:120;not null;index"`
	Description   string        `json:"description" gorm:"type:text"`
	ClusterID     uint          `json:"cluster_id" gorm:"index"`
	EngineVersion string        `json:"engine_version" gorm:"size:50"`
	Mode          TaskMode      `json:"mode" gorm:"size:20;default:streaming"`
	Status        TaskStatus    `json:"status" gorm:"size:20;default:draft;index"`
	ContentFormat ContentFormat `json:"content_format" gorm:"size:20;not null;default:hocon"`
	// Content 存储任务定义内容（HOCON 或 JSON）；MySQL 用 MEDIUMTEXT，PG/SQLite 用 TEXT。
	// Content stores task definition (HOCON/JSON); MySQL uses MEDIUMTEXT, PG/SQLite use TEXT.
	Content                 db.ScriptText `json:"content"`
	JobName                 string        `json:"job_name" gorm:"size:255"`
	Definition              JSONMap       `json:"definition" gorm:"type:json"`
	SortOrder               int           `json:"sort_order" gorm:"default:0;index"`
	CurrentVersion          int           `json:"current_version" gorm:"default:0"`
	ScheduleEnabled         bool          `json:"schedule_enabled" gorm:"-"`
	ScheduleCronExpr        string        `json:"schedule_cron_expr,omitempty" gorm:"-"`
	ScheduleTimezone        string        `json:"schedule_timezone,omitempty" gorm:"-"`
	ScheduleLastTriggeredAt *time.Time    `json:"schedule_last_triggered_at,omitempty" gorm:"-"`
	ScheduleNextTriggeredAt *time.Time    `json:"schedule_next_triggered_at,omitempty" gorm:"-"`
	CanEdit                 bool          `json:"can_edit" gorm:"-"`
	CanRun                  bool          `json:"can_run" gorm:"-"`
	IsOwner                 bool          `json:"is_owner" gorm:"-"`
	IsCollaborator          bool          `json:"is_collaborator" gorm:"-"`
	IsPublicTask            bool          `json:"is_public" gorm:"-"`
	// TaskAccessLevel 是响应里输出的共享访问级别，由 DecoratePermissions 填充，不落库。
	// TaskAccessLevel is the sharing level serialized to clients; DecoratePermissions fills it and it is not persisted.
	TaskAccessLevel TaskAccessLevel `json:"access_level" gorm:"-"`
	CreatedBy       uint            `json:"created_by"`
	CreatedAt       time.Time       `json:"created_at" gorm:"autoCreateTime"`
	UpdatedAt       time.Time       `json:"updated_at" gorm:"autoUpdateTime"`

	// TimeoutDefaults 只在任务详情里返回全局超时默认值，供任务设置的占位提示使用。
	// TimeoutDefaults is returned on task detail only, carrying global timeout defaults for the settings placeholders.
	TimeoutDefaults *TaskTimeoutDefaults `json:"timeout_defaults,omitempty" gorm:"-"`
}

// TableName returns the sync task table name.
// TableName 返回同步任务表名。
func (Task) TableName() string {
	return "sync_tasks"
}

// AccessLevel 解析任务的共享访问级别，是共享权限判断的唯一入口。
// 历史记录只有 is_public：false 视为私有，其余（含缺失）保持公开只读的安全默认；
// access_level 存了脏字符串时回退到 is_public 推导，避免异常数据让读取崩溃。
// AccessLevel resolves the task's sharing level and is the single entry point for sharing checks.
// Legacy rows only carry is_public: false maps to private and everything else (including a missing
// key) stays public-read-only; a dirty access_level falls back to the is_public derivation so
// malformed data cannot break reads.
func (t *Task) AccessLevel() TaskAccessLevel {
	if t == nil || t.Definition == nil {
		return TaskAccessLevelPublicReadOnly
	}
	if raw, exists := t.Definition["access_level"]; exists {
		if s, ok := raw.(string); ok && strings.TrimSpace(s) != "" {
			if level, err := normalizeTaskAccessLevel(s); err == nil {
				return level
			}
		}
	}
	return t.legacyIsPublicAccessLevel()
}

// legacyIsPublicAccessLevel 按历史 is_public 字段推导共享级别：false 为私有，其余为公开只读。
// legacyIsPublicAccessLevel derives the sharing level from the legacy is_public field:
// false means private; any other value means public-read-only.
func (t *Task) legacyIsPublicAccessLevel() TaskAccessLevel {
	val, exists := t.Definition["is_public"]
	if !exists {
		return TaskAccessLevelPublicReadOnly
	}
	switch v := val.(type) {
	case bool:
		if !v {
			return TaskAccessLevelPrivate
		}
	case string:
		if strings.EqualFold(v, "false") {
			return TaskAccessLevelPrivate
		}
	}
	return TaskAccessLevelPublicReadOnly
}

// IsPublic 表示任务是否对团队可见，等价于访问级别不是私有。
// IsPublic reports whether this task is publicly visible in the workspace (non-private access level).
func (t *Task) IsPublic() bool {
	return t.AccessLevel() != TaskAccessLevelPrivate
}

// CollaboratorIDs returns the list of user IDs specified as co-developers.
func (t *Task) CollaboratorIDs() []uint {
	if t == nil || t.Definition == nil {
		return nil
	}
	val, exists := t.Definition["collaborators"]
	if !exists {
		val = t.Definition["collaborator_ids"]
	}
	if val == nil {
		return nil
	}
	var ids []uint
	switch items := val.(type) {
	case []interface{}:
		for _, item := range items {
			switch idVal := item.(type) {
			case float64:
				ids = append(ids, uint(idVal))
			case int:
				ids = append(ids, uint(idVal))
			case uint:
				ids = append(ids, idVal)
			case string:
				if parsed, err := strconv.ParseUint(strings.TrimSpace(idVal), 10, 64); err == nil && parsed > 0 {
					ids = append(ids, uint(parsed))
				}
			case map[string]interface{}:
				if rawID, exists := idVal["id"]; exists {
					switch rid := rawID.(type) {
					case float64:
						ids = append(ids, uint(rid))
					case int:
						ids = append(ids, uint(rid))
					case uint:
						ids = append(ids, rid)
					case string:
						if parsed, err := strconv.ParseUint(strings.TrimSpace(rid), 10, 64); err == nil && parsed > 0 {
							ids = append(ids, uint(parsed))
						}
					}
				}
			}
		}
	case []uint:
		return items
	case []int:
		for _, v := range items {
			if v > 0 {
				ids = append(ids, uint(v))
			}
		}
	}
	return ids
}

// HasCollaborator checks if the given user ID is in collaborators list.
func (t *Task) HasCollaborator(userID uint) bool {
	if userID == 0 {
		return false
	}
	for _, id := range t.CollaboratorIDs() {
		if id == userID {
			return true
		}
	}
	return false
}

// CanUserEdit 裁决编辑、保存、发布、运行与预览等协作权限；
// 删除任务与修改共享设置不走这里，分别由 DeleteTaskForActor 与 canManageTaskPermissions 校验所有者/管理员。
// CanUserEdit decides collaborative rights such as editing, saving, publishing, running and previewing;
// deleting the task or changing sharing settings is checked separately by DeleteTaskForActor and
// canManageTaskPermissions, which require the owner or an admin.
func (t *Task) CanUserEdit(userID uint, isAdmin bool) bool {
	if isAdmin {
		return true
	}
	if t == nil {
		return false
	}
	if t.CreatedBy == 0 || t.CreatedBy == userID {
		return true
	}
	if t.HasCollaborator(userID) {
		return true
	}
	return t.AccessLevel() == TaskAccessLevelPublicEditable
}

// CanUserRun reports whether the given user can run/submit/preview this task.
func (t *Task) CanUserRun(userID uint, isAdmin bool) bool {
	return t.CanUserEdit(userID, isAdmin)
}

// CanUserView reports whether the given user can view this task.
func (t *Task) CanUserView(userID uint, isAdmin bool) bool {
	if isAdmin {
		return true
	}
	if t == nil {
		return false
	}
	if t.CreatedBy == 0 || t.CreatedBy == userID || t.HasCollaborator(userID) {
		return true
	}
	return t.IsPublic()
}

// DecoratePermissions populates permission flags based on the caller's identity.
func (t *Task) DecoratePermissions(userID uint, isAdmin bool) {
	if t == nil {
		return
	}
	t.CanEdit = t.CanUserEdit(userID, isAdmin)
	t.CanRun = t.CanUserRun(userID, isAdmin)
	t.IsOwner = isAdmin || (t.CreatedBy != 0 && t.CreatedBy == userID)
	t.IsCollaborator = t.HasCollaborator(userID)
	t.IsPublicTask = t.IsPublic()
	t.TaskAccessLevel = t.AccessLevel()
}

// TaskPermissions 只包含独立权限接口对外提供的共享字段。
// TaskPermissions contains only the sharing fields exposed by the dedicated permissions API.
type TaskPermissions struct {
	TaskID          uint            `json:"task_id"`
	AccessLevel     TaskAccessLevel `json:"access_level"`
	IsPublic        bool            `json:"is_public"`
	CollaboratorIDs []uint          `json:"collaborator_ids"`
	CanEdit         bool            `json:"can_edit"`
	CanManage       bool            `json:"can_manage"`
	IsOwner         bool            `json:"is_owner"`
	IsCollaborator  bool            `json:"is_collaborator"`
}

// TaskVersion stores one immutable snapshot of a sync file task.
// TaskVersion 存储同步文件任务的一次不可变快照。
type TaskVersion struct {
	ID                    uint          `json:"id" gorm:"primaryKey;autoIncrement"`
	TaskID                uint          `json:"task_id" gorm:"index;not null"`
	Version               int           `json:"version" gorm:"not null"`
	NameSnapshot          string        `json:"name_snapshot" gorm:"size:120"`
	DescriptionSnapshot   string        `json:"description_snapshot" gorm:"type:text"`
	ClusterIDSnapshot     uint          `json:"cluster_id_snapshot"`
	EngineVersionSnapshot string        `json:"engine_version_snapshot" gorm:"size:50"`
	ModeSnapshot          TaskMode      `json:"mode_snapshot" gorm:"size:20"`
	ContentFormatSnapshot ContentFormat `json:"content_format_snapshot" gorm:"size:20"`
	// ContentSnapshot 存储版本快照内容（HOCON 或 JSON）；MySQL 用 MEDIUMTEXT，PG/SQLite 用 TEXT。
	// ContentSnapshot stores version snapshot (HOCON/JSON); MySQL uses MEDIUMTEXT, PG/SQLite use TEXT.
	ContentSnapshot    db.ScriptText `json:"content_snapshot"`
	JobNameSnapshot    string        `json:"job_name_snapshot" gorm:"size:255"`
	DefinitionSnapshot JSONMap       `json:"definition_snapshot" gorm:"type:json"`
	Comment            string        `json:"comment" gorm:"size:255"`
	CreatedBy          uint          `json:"created_by"`
	CreatedAt          time.Time     `json:"created_at" gorm:"autoCreateTime"`
}

// TableName returns the sync task version table name.
// TableName 返回同步任务版本表名。
func (TaskVersion) TableName() string {
	return "sync_task_versions"
}

// JobInstance stores one preview/run/recover execution instance.
// JobInstance 存储一次预览/运行/恢复执行实例。
type JobInstance struct {
	ID                      uint      `json:"id" gorm:"primaryKey;autoIncrement"`
	ExecutionID             string    `json:"execution_id" gorm:"size:36;index"`
	TaskID                  uint      `json:"task_id" gorm:"index;not null"`
	TaskVersion             int       `json:"task_version" gorm:"not null"`
	RunType                 RunType   `json:"run_type" gorm:"size:20;not null;index"`
	PlatformJobID           string    `json:"platform_job_id" gorm:"size:32;index"`
	EngineJobID             string    `json:"engine_job_id" gorm:"size:255;index;index:idx_cluster_engine_job,priority:2"`
	RecoveredFromInstanceID *uint     `json:"recovered_from_instance_id,omitempty" gorm:"index"`
	Status                  JobStatus `json:"status" gorm:"size:20;default:pending;index"`
	// ClusterID / JobMode 是从提交快照派生的维度列，创建时由 BeforeCreate 填写、启动时回填历史行，供作业列表按集群 / 模式筛选。
	// ClusterID / JobMode are dimension columns derived from the submit snapshot: BeforeCreate fills them and startup
	// backfills old rows, so the job list can filter by cluster and mode in SQL.
	ClusterID uint   `json:"cluster_id" gorm:"index;index:idx_cluster_engine_job,priority:1"`
	JobMode   string `json:"-" gorm:"size:20;index"`
	// Source 区分 STX 提交与外部发现的作业；老数据靠列默认值视为 stx。
	// Source separates STX-submitted jobs from discovered external ones; old rows default to stx via the column.
	Source JobSource `json:"source" gorm:"size:20;not null;default:'stx';index"`
	// TaskDeletedAt 记录所属任务被删除的时间：作业行保留，避免引擎上的历史作业被再次当作外部作业导入。
	// TaskDeletedAt marks when the owning task was deleted; the row is kept so the engine's history is not
	// re-imported as external jobs.
	TaskDeletedAt *time.Time `json:"task_deleted_at,omitempty" gorm:"index"`
	// LastSyncedAt 记录最近一次成功向 SeaTunnel 对齐状态的时间（UTC）。
	// LastSyncedAt is when STX last successfully synced runtime state from SeaTunnel (UTC).
	LastSyncedAt *time.Time `json:"last_synced_at,omitempty"`
	// SyncState 表示观察面新鲜度：ok / degraded / stale / unknown。
	// SyncState indicates observation freshness: ok / degraded / stale / unknown.
	SyncState JobSyncState `json:"sync_state" gorm:"size:20;default:unknown;index"`
	// SyncFailCount 连续问引擎失败次数，成功对齐后归零。
	// SyncFailCount counts consecutive engine sync failures; reset after a successful sync.
	SyncFailCount int `json:"sync_fail_count" gorm:"not null;default:0"`
	// SyncLagMs 由 API 根据 last_synced_at 派生，不落库。
	// SyncLagMs is derived from last_synced_at at read time and is not persisted.
	SyncLagMs int64 `json:"sync_lag_ms,omitempty" gorm:"-"`
	// CancelOverdue 表示取消中作业已越过停止截止时间，由 API 派生，不落库。
	// CancelOverdue reports a cancelling job past its stop deadline; derived at read time and not persisted.
	CancelOverdue bool `json:"cancel_overdue,omitempty" gorm:"-"`
	// Mode 从提交快照回填，供 CLI --wait 区分批任务和实时任务，不落库。
	// Mode is copied from the submit snapshot so CLI --wait can tell batch from streaming; it is not persisted.
	Mode          string  `json:"mode,omitempty" gorm:"-"`
	SubmitSpec    JSONMap `json:"submit_spec" gorm:"type:json"`
	ResultPreview JSONMap `json:"result_preview" gorm:"type:json"`
	ErrorMessage  string  `json:"error_message" gorm:"type:text"`
	// StartedAt / FinishedAt / CreatedBy / CreatedAt 是列表默认排序、24 小时窗口与非管理员可见性筛选的
	// 高频条件列，建索引避免全表扫描与 filesort。
	// StartedAt / FinishedAt / CreatedBy / CreatedAt back the list's default ordering, 24h windows and the
	// non-admin visibility filter; index them to avoid full scans and filesorts.
	StartedAt  *time.Time `json:"started_at" gorm:"index"`
	FinishedAt *time.Time `json:"finished_at" gorm:"index"`
	CreatedBy  uint       `json:"created_by" gorm:"index"`
	CreatedAt  time.Time  `json:"created_at" gorm:"autoCreateTime;index"`
	UpdatedAt  time.Time  `json:"updated_at" gorm:"autoUpdateTime"`
	// ExternalRef 记录外部调度器这次运行的引用，例如 ds:{工作流实例}:{节点 code}。
	// ExternalRef stores the external scheduler run identity such as ds:{workflowInstance}:{taskCode}.
	ExternalRef string `json:"external_ref,omitempty" gorm:"size:255;index"`
	// AttachGeneration 在同一 external_ref 被 CLI 接管时递增，用来忽略过期停止请求。
	// AttachGeneration increments when another CLI attaches to the same external_ref so stale cancel requests are ignored.
	AttachGeneration int `json:"attach_generation" gorm:"not null;default:0"`
	// CDCDelay 是事件通道聚合的 CDC 延迟摘要（内存态，响应时补充，不落库）。
	// CDCDelay is the CDC delay summary aggregated from the event channel (in memory, filled at response time).
	CDCDelay *JobCDCDelay `json:"cdc_delay,omitempty" gorm:"-"`
	// TaskName / Live 只在全局作业列表（with_live=1）里补充，不落库。
	// TaskName / Live are filled only for the global job list (with_live=1) and are not persisted.
	TaskName string          `json:"task_name,omitempty" gorm:"-"`
	Live     *JobLiveMetrics `json:"live,omitempty" gorm:"-"`
	// CanStop / CanRecover 是按当前用户裁决的操作权限，响应时填充，不落库。
	// CanStop / CanRecover are the caller's action permissions, filled at response time and not persisted.
	CanStop      bool `json:"can_stop" gorm:"-"`
	CanRecover   bool `json:"can_recover" gorm:"-"`
	CanDelete    bool `json:"can_delete" gorm:"-"`
	CanForceStop bool `json:"can_force_stop" gorm:"-"`
}

// TableName returns the sync job instance table name.
// TableName 返回同步作业实例表名。
func (JobInstance) TableName() string {
	return "sync_job_instances"
}

const (
	// GlobalVariableTypeString represents a plain text variable.
	// GlobalVariableTypeString 表示普通文本变量。
	GlobalVariableTypeString = "string"

	// GlobalVariableTypeSecret represents a password/secret variable that is never displayed after creation.
	// GlobalVariableTypeSecret 表示密码/机密变量，创建或更新后不回显明文。
	GlobalVariableTypeSecret = "secret"
)

// GlobalVariable represents one workspace-wide runtime variable.
// GlobalVariable 表示一个工作台级别的全局运行时变量。
type GlobalVariable struct {
	ID          uint      `json:"id" gorm:"primaryKey;autoIncrement"`
	Key         string    `json:"key" gorm:"size:120;not null;uniqueIndex"`
	Value       string    `json:"value" gorm:"type:text"`
	ValueType   string    `json:"value_type" gorm:"size:32;not null;default:'string'"`
	Description string    `json:"description" gorm:"type:text"`
	CreatedBy   uint      `json:"created_by"`
	CreatedAt   time.Time `json:"created_at" gorm:"autoCreateTime"`
	UpdatedAt   time.Time `json:"updated_at" gorm:"autoUpdateTime"`
}

// TableName returns the sync global variable table name.
// TableName 返回同步全局变量表名。
func (GlobalVariable) TableName() string {
	return "sync_global_variables"
}

// MaskSecret returns a safe copy with value masked to "******" if it is a secret variable.
// MaskSecret 若为敏感机密变量，返回变量值脱敏为 "******" 的安全副本。
func (v *GlobalVariable) MaskSecret() *GlobalVariable {
	if v == nil {
		return nil
	}
	clone := *v
	if clone.ValueType == GlobalVariableTypeSecret {
		clone.Value = "******"
	}
	return &clone
}

// PreviewSession stores one incremental preview session snapshot.
// PreviewSession 存储一次增量预览会话快照。
type PreviewSession struct {
	ID             uint       `json:"id" gorm:"primaryKey;autoIncrement"`
	JobInstanceID  uint       `json:"job_instance_id" gorm:"uniqueIndex;not null"`
	TaskID         uint       `json:"task_id" gorm:"index;not null"`
	PlatformJobID  string     `json:"platform_job_id" gorm:"size:32;index"`
	EngineJobID    string     `json:"engine_job_id" gorm:"size:255;index"`
	RowLimit       int        `json:"row_limit" gorm:"not null;default:100"`
	TimeoutMinutes int        `json:"timeout_minutes" gorm:"not null;default:10"`
	Status         string     `json:"status" gorm:"size:32;not null;default:collecting;index"`
	TotalRows      int        `json:"total_rows" gorm:"not null;default:0"`
	TableCount     int        `json:"table_count" gorm:"not null;default:0"`
	Truncated      bool       `json:"truncated" gorm:"not null;default:false"`
	LastError      string     `json:"last_error" gorm:"type:text"`
	StartedAt      *time.Time `json:"started_at"`
	FinishedAt     *time.Time `json:"finished_at"`
	CreatedAt      time.Time  `json:"created_at" gorm:"autoCreateTime"`
	UpdatedAt      time.Time  `json:"updated_at" gorm:"autoUpdateTime"`
}

// TableName returns the preview session table name.
// TableName 返回预览会话表名。
func (PreviewSession) TableName() string {
	return "sync_preview_sessions"
}

// PreviewTable stores one preview table group under a session.
// PreviewTable 存储预览会话中的一张表分组。
type PreviewTable struct {
	ID          uint            `json:"id" gorm:"primaryKey;autoIncrement"`
	SessionID   uint            `json:"session_id" gorm:"index;not null"`
	TablePath   string          `json:"table_path" gorm:"size:512;index;not null"`
	DisplayName string          `json:"display_name" gorm:"size:512"`
	Columns     JSONStringSlice `json:"columns" gorm:"type:json"`
	RowCount    int             `json:"row_count" gorm:"not null;default:0"`
	CreatedAt   time.Time       `json:"created_at" gorm:"autoCreateTime"`
	UpdatedAt   time.Time       `json:"updated_at" gorm:"autoUpdateTime"`
}

// TableName returns the preview table table name.
// TableName 返回预览表分组表名。
func (PreviewTable) TableName() string {
	return "sync_preview_tables"
}

// PreviewRow stores one preview data row.
// PreviewRow 存储一条预览数据行。
type PreviewRow struct {
	ID        uint      `json:"id" gorm:"primaryKey;autoIncrement"`
	SessionID uint      `json:"session_id" gorm:"index;not null"`
	TableID   uint      `json:"table_id" gorm:"index;not null"`
	RowIndex  int       `json:"row_index" gorm:"index;not null"`
	RowData   JSONMap   `json:"row_data" gorm:"type:json"`
	CreatedAt time.Time `json:"created_at" gorm:"autoCreateTime"`
}

// TableName returns the preview row table name.
// TableName 返回预览数据行表名。
func (PreviewRow) TableName() string {
	return "sync_preview_rows"
}

// Curated template section / origin constants.
// 精选模板分区与来源常量。
const (
	CuratedSectionEnv       = "env"
	CuratedSectionSource    = "source"
	CuratedSectionTransform = "transform"
	CuratedSectionSink      = "sink"
	CuratedSectionCombo     = "combo"

	CuratedOriginBuiltin  = "builtin"
	CuratedOriginUser     = "user"
	CuratedOriginOverride = "override"

	CuratedModeBatch     = "BATCH"
	CuratedModeStreaming = "STREAMING"
	CuratedModeAny       = "ANY"
)

// CuratedTemplate stores one user-owned or forked curated template row.
// CuratedTemplate 存储用户自建或从内置 fork 的精选模板行。
type CuratedTemplate struct {
	ID          uint            `json:"id" gorm:"primaryKey;autoIncrement"`
	BuiltinID   string          `json:"builtin_id" gorm:"size:120;index"`
	OwnerUserID uint            `json:"owner_user_id" gorm:"index;not null"`
	Name        string          `json:"name" gorm:"size:200;not null"`
	Description string          `json:"description" gorm:"type:text"`
	Section     string          `json:"section" gorm:"size:32;not null;index"`
	Mode        string          `json:"mode" gorm:"size:32;not null;default:'ANY'"`
	Pattern     string          `json:"pattern" gorm:"size:32;not null;default:'other'"`
	Connectors  JSONStringSlice `json:"connectors" gorm:"type:json"`
	// Content 精选模板脚本正文；MySQL 用 MEDIUMTEXT，PG/SQLite 用 TEXT。
	// Content is curated template script body; MySQL uses MEDIUMTEXT, PG/SQLite use TEXT.
	Content   db.ScriptText `json:"content" gorm:"not null"`
	Enabled   bool          `json:"enabled" gorm:"not null;default:true"`
	CreatedAt time.Time     `json:"created_at" gorm:"autoCreateTime"`
	UpdatedAt time.Time     `json:"updated_at" gorm:"autoUpdateTime"`
}

// TableName returns the curated template table name.
// TableName 返回精选模板表名。
func (CuratedTemplate) TableName() string {
	return "sync_curated_templates"
}
