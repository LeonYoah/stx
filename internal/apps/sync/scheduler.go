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
	"strings"
	"time"
)

const (
	SchedulerKindDolphin      = "dolphin"
	SchedulerAPIStyleAuto     = "auto"
	SchedulerAPIStyleProcess  = "process"
	SchedulerAPIStyleWorkflow = "workflow"
)

// SchedulerConnection 保存访问外部调度器的 API 地址和令牌。
// SchedulerConnection stores the API endpoint and token for an external scheduler.
type SchedulerConnection struct {
	ID                 uint   `json:"id" gorm:"primaryKey;autoIncrement"`
	Name               string `json:"name" gorm:"size:120;not null"`
	Kind               string `json:"kind" gorm:"size:32;not null;index;default:dolphin"`
	Environment        string `json:"environment" gorm:"size:32;not null;default:'dev';index"`
	BaseURL            string `json:"base_url" gorm:"size:512;not null"`
	Token              string `json:"-" gorm:"type:text"`
	TokenSet           bool   `json:"token_set" gorm:"-"`
	DefaultProjectCode int64  `json:"default_project_code"`
	APIStyle           string `json:"api_style" gorm:"size:32;not null;default:auto"`
	// DolphinVersion 可选，例如 3.2.2 / 3.3.1；空则运行时探测 3.1/3.2 与 3.3+ 路径。
	// DolphinVersion is optional, e.g. 3.2.2 / 3.3.1; empty means probe 3.1/3.2 vs 3.3+ paths at runtime.
	DolphinVersion string    `json:"dolphin_version,omitempty" gorm:"size:32"`
	CreatedBy      uint      `json:"created_by"`
	CreatedAt      time.Time `json:"created_at" gorm:"autoCreateTime"`
	UpdatedAt      time.Time `json:"updated_at" gorm:"autoUpdateTime"`
}

// TableName 指定调度器连接表名。
// TableName specifies the scheduler connection table.
func (SchedulerConnection) TableName() string {
	return "sync_scheduler_connections"
}

// MaskToken 把令牌从 API 响应当中去掉，只保留是否已配置。
// MaskToken removes the raw token from API responses and only reports whether it is set.
func (c *SchedulerConnection) MaskToken() {
	if c == nil {
		return
	}
	c.TokenSet = strings.TrimSpace(c.Token) != ""
	c.Token = ""
}

// TaskSchedulerBinding 记录任务与 Dolphin 项目/工作流/节点的绑定，不保存上下游。
// TaskSchedulerBinding records the task-to-Dolphin project/workflow/node mapping without upstream/downstream.
type TaskSchedulerBinding struct {
	ID           uint       `json:"id" gorm:"primaryKey;autoIncrement"`
	TaskID       uint       `json:"task_id" gorm:"uniqueIndex;not null"`
	Kind         string     `json:"kind" gorm:"size:32;not null;index;default:dolphin"`
	ConnectionID uint       `json:"connection_id" gorm:"index;not null"`
	ProjectCode  int64      `json:"project_code" gorm:"not null"`
	WorkflowCode int64      `json:"workflow_code" gorm:"not null"`
	TaskCode     int64      `json:"task_code" gorm:"not null"`
	WorkflowName string     `json:"workflow_name" gorm:"size:255"`
	ConsoleURL   string     `json:"console_url" gorm:"size:1024"`
	PushedAt     *time.Time `json:"pushed_at"`
	PushedBy     uint       `json:"pushed_by"`
	// TaskVersion 记录这次推送对应的 STX 已发布版本；同一版本不能再更新推送。
	// TaskVersion is the STX published version this push deployed; the same version cannot be pushed again.
	TaskVersion int       `json:"task_version"`
	CreatedAt   time.Time `json:"created_at" gorm:"autoCreateTime"`
	UpdatedAt   time.Time `json:"updated_at" gorm:"autoUpdateTime"`
}

// TableName 指定任务调度绑定表名。
// TableName specifies the task scheduler binding table.
func (TaskSchedulerBinding) TableName() string {
	return "sync_task_scheduler_bindings"
}

// SchedulerConnectionRequest 创建或更新调度器连接。
// SchedulerConnectionRequest creates or updates a scheduler connection.
type SchedulerConnectionRequest struct {
	Name               string  `json:"name"`
	Kind               string  `json:"kind"`
	Environment        *string `json:"environment,omitempty"`
	BaseURL            string  `json:"base_url"`
	Token              string  `json:"token"`
	DefaultProjectCode int64   `json:"default_project_code"`
	APIStyle           string  `json:"api_style"`
	DolphinVersion     string  `json:"dolphin_version"`
}

type TestSchedulerConnectionRequest struct {
	ConnectionID   uint   `json:"connection_id,omitempty"`
	BaseURL        string `json:"base_url"`
	Token          string `json:"token"`
	APIStyle       string `json:"api_style,omitempty"`
	DolphinVersion string `json:"dolphin_version,omitempty"`
	Version        string `json:"version,omitempty"`
}

type TestSchedulerConnectionResult struct {
	OK           bool   `json:"ok"`
	LatencyMS    int64  `json:"latency_ms"`
	ProjectCount int    `json:"project_count"`
	TenantCount  int    `json:"tenant_count"`
	APIStyle     string `json:"api_style"`
	Message      string `json:"message,omitempty"`
}

// DolphinPushRequest 描述一次推送到 Dolphin 的请求。
// DolphinPushRequest describes one push into DolphinScheduler.
type DolphinPushRequest struct {
	Mode               string  `json:"mode"`
	ConnectionID       uint    `json:"connection_id"`
	ProjectCode        int64   `json:"project_code"`
	TenantCode         string  `json:"tenant_code"`
	WorkflowName       string  `json:"workflow_name"`
	WorkflowCode       int64   `json:"workflow_code"`
	Upstreams          []int64 `json:"upstreams"`
	Downstreams        []int64 `json:"downstreams"`
	UseBuiltinSchedule bool              `json:"use_builtin_schedule"`
	ScheduleCron       string            `json:"schedule_cron"`
	ScheduleTimezone   string            `json:"schedule_timezone"`
	ScheduleOnline     *bool             `json:"schedule_online,omitempty"`
	// Timeout 已忽略：生成脚本不再写入 --timeout，保留字段只为兼容旧请求体。
	// Timeout is ignored: generated scripts omit --timeout; kept only for old request bodies.
	Timeout         string            `json:"timeout"`
	Variables       map[string]string `json:"variables"`
	WorkerGroup     string            `json:"worker_group"`
	Environment     string            `json:"environment"`
	DryRun          bool              `json:"dry_run"`
	ExpectedVersion int               `json:"expected_version"`
}

// DolphinScriptResult 是给 Dolphin SHELL 节点使用的脚本和环境说明。
// DolphinScriptResult is the SHELL script and environment notes for a Dolphin node.
type DolphinScriptResult struct {
	Script      string            `json:"script"`
	EnvNotes    string            `json:"env_notes"`
	Timeout     string            `json:"timeout,omitempty"`
	WorkerGroup string            `json:"worker_group"`
	Environment string            `json:"environment"`
	Variables   map[string]string `json:"variables,omitempty"`
}

// DolphinPushResult 返回推送预览或实际写入结果。
// DolphinPushResult returns a dry-run preview or the written binding.
type DolphinPushResult struct {
	DryRun                bool                  `json:"dry_run"`
	Mode                  string                `json:"mode"`
	Script                *DolphinScriptResult  `json:"script,omitempty"`
	Binding               *TaskSchedulerBinding `json:"binding,omitempty"`
	WorkflowCode          int64                 `json:"workflow_code,omitempty"`
	TaskCode              int64                 `json:"task_code,omitempty"`
	Version               int                   `json:"version,omitempty"`
	ReleaseState          string                `json:"release_state,omitempty"`
	WouldOffline          bool                  `json:"would_offline,omitempty"`
	Cycle                 bool                  `json:"cycle"`
	Message               string                `json:"message,omitempty"`
	Warning               string                `json:"warning,omitempty"`
	EnvironmentMismatch   bool                  `json:"environment_mismatch"`
	TaskEnvironment       string                `json:"task_environment,omitempty"`
	ConnectionEnvironment string                `json:"connection_environment,omitempty"`
	// Schedules 是推送前目标工作流的定时（复用 / 更新模式），供告知用户「沿用工作流定时」与上下线影响。
	// Schedules are the target workflow's schedules before the push (reuse / update), so users learn the
	// workflow's own schedule takes over and how re-onlining affects it.
	Schedules []DolphinScheduleInfo `json:"schedules"`
	// SchedulesRestored 是重新上线后恢复为在线的定时 ID；推送前已暂停的定时保持暂停，不在此列。
	// SchedulesRestored lists schedule IDs brought back online after re-onlining; schedules paused before the
	// push stay paused and are not listed.
	SchedulesRestored []int64 `json:"schedules_restored"`
}

// DolphinScheduleInfo 是 Dolphin 工作流的一条定时（定时是独立资源，按工作流 code 关联，有自己的上下线状态）。
// DolphinScheduleInfo is one schedule of a Dolphin workflow (schedules are separate resources linked by workflow
// code, with their own release state).
type DolphinScheduleInfo struct {
	ID           int64  `json:"id"`
	Crontab      string `json:"crontab"`
	Timezone     string `json:"timezone"`
	ReleaseState string `json:"release_state"`
}

// DolphinBuiltinSchedule 是任务的 STX 内置定时摘要，用于推送时告知 cron 是否被沿用。
// DolphinBuiltinSchedule summarizes the task's STX built-in schedule so the push dialog can tell whether the cron
// carries over.
type DolphinBuiltinSchedule struct {
	CronExpr string `json:"cron_expr"`
	Timezone string `json:"timezone"`
	Enabled  bool   `json:"enabled"`
}

// DolphinTaskStatus 是任务侧边栏需要的绑定、脚本和最近作业摘要。
// DolphinTaskStatus is the sidebar summary of binding, script, and recent Dolphin-triggered jobs.
type DolphinTaskStatus struct {
	Binding       *TaskSchedulerBinding `json:"binding"`
	Connection    *SchedulerConnection  `json:"connection,omitempty"`
	Script        *DolphinScriptResult  `json:"script,omitempty"`
	RecentJobs    []*JobInstance        `json:"recent_jobs"`
	BuiltinLocked bool                  `json:"builtin_locked"`
	// PublishedVersion 是任务当前已发布版本；PushedVersion 是上次推到 Dolphin 的版本。
	// PublishedVersion is the task's current published version; PushedVersion is the last version pushed to Dolphin.
	PublishedVersion int `json:"published_version"`
	PushedVersion    int `json:"pushed_version"`
	// BuiltinSchedule 是任务配置的 STX 内置定时（未配置 cron 时为空）。
	// BuiltinSchedule is the task's configured STX built-in schedule (nil when no cron is configured).
	BuiltinSchedule *DolphinBuiltinSchedule `json:"builtin_schedule,omitempty"`
}

// DolphinProject 是连接上可选的 Dolphin 项目。
// DolphinProject is a Dolphin project available on a connection.
type DolphinProject struct {
	Code int64  `json:"code"`
	Name string `json:"name"`
}

type DolphinTenant struct {
	ID          int64  `json:"id"`
	TenantCode  string `json:"tenant_code"`
	Description string `json:"description,omitempty"`
}

// DolphinWorkflowSummary 是复用工作流时的候选列表项。
// DolphinWorkflowSummary is one reusable workflow candidate.
type DolphinWorkflowSummary struct {
	Code         int64  `json:"code"`
	Name         string `json:"name"`
	ReleaseState string `json:"release_state"`
	Version      int    `json:"version"`
}

// DolphinWorkflowTask 是上下游勾选项，可选带回当前 SHELL 脚本供 Diff。
// DolphinWorkflowTask is one upstream/downstream checkbox candidate and may include the current SHELL script for diffs.
type DolphinWorkflowTask struct {
	Code      int64  `json:"code"`
	Name      string `json:"name"`
	TaskType  string `json:"task_type"`
	RawScript string `json:"raw_script,omitempty"`
}

// DolphinWorkflowRelation 是工作流里的一条有向边，供前端成环预检。
// DolphinWorkflowRelation is one directed edge used by the frontend cycle preview.
type DolphinWorkflowRelation struct {
	PreTaskCode  int64 `json:"pre_task_code"`
	PostTaskCode int64 `json:"post_task_code"`
}

// DolphinWorkflowDetail 供复用工作流时展示节点列表、连线和当前版本。
// DolphinWorkflowDetail is the workflow snapshot used when reusing a graph.
type DolphinWorkflowDetail struct {
	Code         int64                     `json:"code"`
	Name         string                    `json:"name"`
	Version      int                       `json:"version"`
	ReleaseState string                    `json:"release_state"`
	Tasks        []DolphinWorkflowTask     `json:"tasks"`
	Relations    []DolphinWorkflowRelation `json:"relations"`
	// Schedules 是工作流的定时；ScheduleError 非空表示读取失败（不阻断查看工作流）。
	// Schedules are the workflow's schedules; a non-empty ScheduleError means they could not be read (viewing the
	// workflow still works).
	Schedules     []DolphinScheduleInfo `json:"schedules"`
	ScheduleError string                `json:"schedule_error,omitempty"`
}

// SchedulerConnectionListData 是调度器连接列表。
// SchedulerConnectionListData is the scheduler connection list payload.
type SchedulerConnectionListData struct {
	Items []*SchedulerConnection `json:"items"`
}
