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

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"time"

	"github.com/LeonYoah/stx/internal/db"
	"gorm.io/gorm"
)

type DiagnosticTaskStatus string

const (
	DiagnosticTaskStatusPending         DiagnosticTaskStatus = "pending"
	DiagnosticTaskStatusReady           DiagnosticTaskStatus = "ready"
	DiagnosticTaskStatusRunning         DiagnosticTaskStatus = "running"
	DiagnosticTaskStatusCancelRequested DiagnosticTaskStatus = "cancel_requested"
	DiagnosticTaskStatusCancelling      DiagnosticTaskStatus = "cancelling"
	DiagnosticTaskStatusSucceeded       DiagnosticTaskStatus = "succeeded"
	DiagnosticTaskStatusFailed          DiagnosticTaskStatus = "failed"
	DiagnosticTaskStatusSkipped         DiagnosticTaskStatus = "skipped"
	DiagnosticTaskStatusCancelled       DiagnosticTaskStatus = "cancelled"
)

type DiagnosticTaskSourceType string

const (
	DiagnosticTaskSourceManual            DiagnosticTaskSourceType = "manual"
	DiagnosticTaskSourceErrorGroup        DiagnosticTaskSourceType = "error_group"
	DiagnosticTaskSourceInspectionFinding DiagnosticTaskSourceType = "inspection_finding"
	DiagnosticTaskSourceAlert             DiagnosticTaskSourceType = "alert"
)

type DiagnosticTaskNodeScope string

const (
	DiagnosticTaskNodeScopeAll     DiagnosticTaskNodeScope = "all"
	DiagnosticTaskNodeScopeRelated DiagnosticTaskNodeScope = "related"
	DiagnosticTaskNodeScopeCustom  DiagnosticTaskNodeScope = "custom"
)

type DiagnosticStepCode string

const (
	DiagnosticStepCodeCollectErrorContext   DiagnosticStepCode = "COLLECT_ERROR_CONTEXT"
	DiagnosticStepCodeCollectProcessEvents  DiagnosticStepCode = "COLLECT_PROCESS_EVENTS"
	DiagnosticStepCodeCollectAlertSnapshot  DiagnosticStepCode = "COLLECT_ALERT_SNAPSHOT"
	DiagnosticStepCodeCollectConfigSnapshot DiagnosticStepCode = "COLLECT_CONFIG_SNAPSHOT"
	DiagnosticStepCodeCollectLogSample      DiagnosticStepCode = "COLLECT_LOG_SAMPLE"
	DiagnosticStepCodeCollectThreadCPU      DiagnosticStepCode = "COLLECT_THREAD_CPU"
	DiagnosticStepCodeCollectGCStat         DiagnosticStepCode = "COLLECT_GC_STAT"
	DiagnosticStepCodeCollectVMInfo         DiagnosticStepCode = "COLLECT_VM_INFO"
	DiagnosticStepCodeCollectThreadDump     DiagnosticStepCode = "COLLECT_THREAD_DUMP"
	DiagnosticStepCodeCollectJVMDump        DiagnosticStepCode = "COLLECT_JVM_DUMP"
	DiagnosticStepCodeAssembleManifest      DiagnosticStepCode = "ASSEMBLE_MANIFEST"
	DiagnosticStepCodeRenderHTMLSummary     DiagnosticStepCode = "RENDER_HTML_SUMMARY"
	DiagnosticStepCodeComplete              DiagnosticStepCode = "COMPLETE"
)

type DiagnosticLogLevel string

const (
	DiagnosticLogLevelInfo  DiagnosticLogLevel = "INFO"
	DiagnosticLogLevelWarn  DiagnosticLogLevel = "WARN"
	DiagnosticLogLevelError DiagnosticLogLevel = "ERROR"
)

type DiagnosticLogEventType string

const (
	DiagnosticLogEventTypeStarted  DiagnosticLogEventType = "started"
	DiagnosticLogEventTypeProgress DiagnosticLogEventType = "progress"
	DiagnosticLogEventTypeSuccess  DiagnosticLogEventType = "success"
	DiagnosticLogEventTypeFailed   DiagnosticLogEventType = "failed"
	DiagnosticLogEventTypeNote     DiagnosticLogEventType = "note"
)

type DiagnosticTaskSourceRef struct {
	ErrorGroupID        uint   `json:"error_group_id,omitempty"`
	InspectionReportID  uint   `json:"inspection_report_id,omitempty"`
	InspectionFindingID uint   `json:"inspection_finding_id,omitempty"`
	AlertID             string `json:"alert_id,omitempty"`
}

func (r DiagnosticTaskSourceRef) Value() (driver.Value, error) {
	return json.Marshal(r)
}

func (r *DiagnosticTaskSourceRef) Scan(value interface{}) error {
	bytes, err := normalizeJSONScanBytes(value)
	if err != nil {
		return err
	}
	if bytes == nil {
		*r = DiagnosticTaskSourceRef{}
		return nil
	}
	return json.Unmarshal(bytes, r)
}

type DiagnosticTaskNodeTarget struct {
	ClusterNodeID uint   `json:"cluster_node_id"`
	NodeID        uint   `json:"node_id"`
	HostID        uint   `json:"host_id"`
	HostName      string `json:"host_name"`
	HostIP        string `json:"host_ip"`
	Role          string `json:"role"`
	AgentID       string `json:"agent_id"`
	InstallDir    string `json:"install_dir"`
	JavaHome      string `json:"java_home,omitempty"`
	PodName       string `json:"pod_name,omitempty"`
	Namespace     string `json:"namespace,omitempty"`
}

type DiagnosticTaskNodeTargets []DiagnosticTaskNodeTarget

func (n DiagnosticTaskNodeTargets) Value() (driver.Value, error) {
	if n == nil {
		return []byte("[]"), nil
	}
	return json.Marshal(n)
}

func (n *DiagnosticTaskNodeTargets) Scan(value interface{}) error {
	bytes, err := normalizeJSONScanBytes(value)
	if err != nil {
		return err
	}
	if bytes == nil {
		*n = DiagnosticTaskNodeTargets{}
		return nil
	}
	return json.Unmarshal(bytes, n)
}

type DiagnosticLogMetadata map[string]interface{}

func (m DiagnosticLogMetadata) Value() (driver.Value, error) {
	if m == nil {
		return nil, nil
	}
	return json.Marshal(m)
}

func (m *DiagnosticLogMetadata) Scan(value interface{}) error {
	bytes, err := normalizeJSONScanBytes(value)
	if err != nil {
		return err
	}
	if bytes == nil {
		*m = nil
		return nil
	}
	return json.Unmarshal(bytes, m)
}

type DiagnosticResourceParams struct {
	DurationSeconds         float64 `json:"duration_seconds,omitempty"`
	Top                     int     `json:"top,omitempty"`
	WithThreadDump          bool    `json:"with_thread_dump,omitempty"`
	SortBy                  string  `json:"sort_by,omitempty"`
	IntervalMS              int     `json:"interval_ms,omitempty"`
	Count                   int     `json:"count,omitempty"`
	IncludeSystemProperties bool    `json:"include_system_properties,omitempty"`
}

func (p DiagnosticResourceParams) Normalize() DiagnosticResourceParams {
	if p.DurationSeconds <= 0 {
		p.DurationSeconds = 2
	}
	if p.Top <= 0 {
		p.Top = 20
	}
	if p.IntervalMS <= 0 {
		p.IntervalMS = 1000
	}
	if p.Count <= 0 {
		p.Count = 5
	}
	if p.SortBy == "" {
		p.SortBy = "cpu_percent"
	}
	return p
}

type DiagnosticTaskOptions struct {
	IncludeThreadDump bool                     `json:"include_thread_dump"`
	IncludeJVMDump    bool                     `json:"include_jvm_dump"`
	JVMDumpMinFreeMB  int                      `json:"jvm_dump_min_free_mb,omitempty"`
	SelectedResources []DiagnosticResourceCode `json:"selected_resources,omitempty"`
	ResourceOnly      bool                     `json:"resource_only,omitempty"`
	ResourceParams    DiagnosticResourceParams `json:"resource_params,omitempty"`
}

func (o DiagnosticTaskOptions) Normalize() DiagnosticTaskOptions {
	if o.JVMDumpMinFreeMB <= 0 {
		o.JVMDumpMinFreeMB = 2048
	}
	o.SelectedResources = normalizeDiagnosticResourceCodes(o.SelectedResources)
	o.ResourceParams = o.ResourceParams.Normalize()
	if containsDiagnosticResource(o.SelectedResources, DiagnosticResourceThreadDump) {
		o.IncludeThreadDump = true
	}
	if containsDiagnosticResource(o.SelectedResources, DiagnosticResourceJVMDump) {
		o.IncludeJVMDump = true
	}
	return o
}

func (o DiagnosticTaskOptions) Value() (driver.Value, error) {
	normalized := o.Normalize()
	return json.Marshal(normalized)
}

func (o *DiagnosticTaskOptions) Scan(value interface{}) error {
	bytes, err := normalizeJSONScanBytes(value)
	if err != nil {
		return err
	}
	if bytes == nil {
		*o = DiagnosticTaskOptions{}.Normalize()
		return nil
	}
	if err := json.Unmarshal(bytes, o); err != nil {
		return err
	}
	*o = o.Normalize()
	return nil
}

type DiagnosticPlanStep struct {
	Sequence    int                `json:"sequence"`
	Code        DiagnosticStepCode `json:"code"`
	Title       string             `json:"title"`
	Description string             `json:"description"`
	NodeScoped  bool               `json:"node_scoped"`
	Required    bool               `json:"required"`
}

func DefaultDiagnosticTaskSteps() []DiagnosticPlanStep {
	return []DiagnosticPlanStep{
		{Sequence: 1, Code: DiagnosticStepCodeCollectErrorContext, Title: bilingualText("汇总错误上下文", "Collect Error Context"), Description: bilingualText("加载错误组、巡检结果和来源上下文。", "Load error groups, inspection results, and source context."), NodeScoped: false, Required: true},
		{Sequence: 2, Code: DiagnosticStepCodeCollectProcessEvents, Title: bilingualText("收集进程事件", "Collect Process Events"), Description: bilingualText("采集近期进程事件和自动拉起记录。", "Collect recent process events and auto-restart history."), NodeScoped: false, Required: true},
		{Sequence: 3, Code: DiagnosticStepCodeCollectAlertSnapshot, Title: bilingualText("收集告警快照", "Collect Alert Snapshot"), Description: bilingualText("采集相关告警状态与通知上下文。", "Collect related alert states and notification context."), NodeScoped: false, Required: true},
		{Sequence: 4, Code: DiagnosticStepCodeCollectConfigSnapshot, Title: bilingualText("收集配置快照", "Collect Config Snapshot"), Description: bilingualText("导出 Seatunnel 与相关运行配置快照。", "Export Seatunnel runtime config snapshots and related settings."), NodeScoped: true, Required: true},
		{Sequence: 5, Code: DiagnosticStepCodeCollectLogSample, Title: bilingualText("收集日志样本", "Collect Log Sample"), Description: bilingualText("采集错误附近日志样本和近期运行日志片段。", "Collect nearby log samples and recent runtime log fragments."), NodeScoped: true, Required: false},
		{Sequence: 6, Code: DiagnosticStepCodeCollectThreadCPU, Title: bilingualText("采样线程 CPU", "Sample Thread CPU"), Description: bilingualText("基于 /proc 采样线程 CPU 热点。", "Sample thread CPU hotspots from /proc."), NodeScoped: true, Required: false},
		{Sequence: 7, Code: DiagnosticStepCodeCollectGCStat, Title: bilingualText("采样 GC 状态", "Sample GC Statistics"), Description: bilingualText("连续采样 JVM GC 代际利用率和回收次数。", "Sample JVM generation utilization and GC counts."), NodeScoped: true, Required: false},
		{Sequence: 8, Code: DiagnosticStepCodeCollectVMInfo, Title: bilingualText("读取 JVM 运行参数", "Collect JVM Runtime Information"), Description: bilingualText("读取 JVM flags、启动命令和运行时间。", "Read JVM flags, command line, and uptime."), NodeScoped: true, Required: false},
		{Sequence: 9, Code: DiagnosticStepCodeCollectThreadDump, Title: bilingualText("收集线程栈", "Collect Thread Dump"), Description: bilingualText("对选中节点执行线程栈采集。", "Collect thread dumps on selected nodes."), NodeScoped: true, Required: false},
		{Sequence: 10, Code: DiagnosticStepCodeCollectJVMDump, Title: bilingualText("收集 JVM Dump", "Collect JVM Dump"), Description: bilingualText("对选中节点执行 JVM Dump 采集。", "Collect JVM dumps on selected nodes."), NodeScoped: true, Required: false},
		{Sequence: 11, Code: DiagnosticStepCodeAssembleManifest, Title: bilingualText("生成 Manifest", "Assemble Manifest"), Description: bilingualText("生成机器可读的诊断证据清单。", "Generate a machine-readable diagnostic evidence manifest."), NodeScoped: false, Required: true},
		{Sequence: 12, Code: DiagnosticStepCodeRenderHTMLSummary, Title: bilingualText("生成诊断报告", "Render Diagnostic Report"), Description: bilingualText("渲染 index.html 诊断报告，便于离线查看与分享。", "Render the offline diagnostic report for viewing and sharing."), NodeScoped: false, Required: true},
		{Sequence: 13, Code: DiagnosticStepCodeComplete, Title: bilingualText("完成", "Complete"), Description: bilingualText("标记诊断任务完成并输出入口索引。", "Mark the diagnostic task as completed and publish the entry index."), NodeScoped: false, Required: true},
	}
}

type DiagnosticTask struct {
	ID                 uint                      `json:"id" gorm:"primaryKey;autoIncrement"`
	ExecutionID        string                    `json:"execution_id,omitempty" gorm:"size:36;index"`
	ClusterID          uint                      `json:"cluster_id" gorm:"not null;index:idx_diag_tasks_cluster_created,priority:1"`
	ClusterEnvironment string                    `json:"cluster_environment,omitempty" gorm:"-"`
	TriggerSource      DiagnosticTaskSourceType  `json:"trigger_source" gorm:"size:40;index;not null"`
	InspectionReportID uint                      `json:"inspection_report_id,omitempty" gorm:"not null;default:0;index"`
	SourceRef          DiagnosticTaskSourceRef   `json:"source_ref" gorm:"type:json;not null"`
	Options            DiagnosticTaskOptions     `json:"options" gorm:"type:json;not null"`
	LookbackMinutes    int                       `json:"lookback_minutes" gorm:"default:0"`
	Status             DiagnosticTaskStatus      `json:"status" gorm:"size:32;index;not null"`
	CurrentStep        DiagnosticStepCode        `json:"current_step" gorm:"size:64;index"`
	FailureStep        DiagnosticStepCode        `json:"failure_step" gorm:"size:64"`
	FailureReason      string                    `json:"failure_reason" gorm:"type:text"`
	SelectedNodes      DiagnosticTaskNodeTargets `json:"selected_nodes" gorm:"type:json;not null"`
	Summary            string                    `json:"summary" gorm:"type:text"`
	BundleDir          string                    `json:"bundle_dir" gorm:"size:500"`
	ManifestPath       string                    `json:"manifest_path" gorm:"size:500"`
	IndexPath          string                    `json:"index_path" gorm:"size:500"`
	StartedAt          *time.Time                `json:"started_at"`
	CompletedAt        *time.Time                `json:"completed_at"`
	CreatedBy          uint                      `json:"created_by" gorm:"index"`
	CreatedByName      string                    `json:"created_by_name" gorm:"size:120;index"`
	CreatedAt          time.Time                 `json:"created_at" gorm:"autoCreateTime;index;index:idx_diag_tasks_cluster_created,priority:2"`
	UpdatedAt          time.Time                 `json:"updated_at" gorm:"autoUpdateTime;index"`
	Steps              []DiagnosticTaskStep      `json:"steps" gorm:"foreignKey:TaskID"`
	NodeExecutions     []DiagnosticNodeExecution `json:"node_executions" gorm:"foreignKey:TaskID"`
}

func (DiagnosticTask) TableName() string {
	return "diagnostics_tasks"
}

func (t *DiagnosticTask) BeforeSave(_ *gorm.DB) error {
	if t != nil && t.InspectionReportID == 0 && t.SourceRef.InspectionReportID > 0 {
		t.InspectionReportID = t.SourceRef.InspectionReportID
	}
	return nil
}

type DiagnosticTaskStep struct {
	ID          uint                 `json:"id" gorm:"primaryKey;autoIncrement"`
	TaskID      uint                 `json:"task_id" gorm:"not null;uniqueIndex:idx_diagnostics_task_step_code"`
	Code        DiagnosticStepCode   `json:"code" gorm:"size:64;not null;uniqueIndex:idx_diagnostics_task_step_code"`
	Sequence    int                  `json:"sequence" gorm:"not null;index"`
	Title       string               `json:"title" gorm:"size:120"`
	Description string               `json:"description" gorm:"type:text"`
	Status      DiagnosticTaskStatus `json:"status" gorm:"size:32;index;not null"`
	Message     string               `json:"message" gorm:"type:text"`
	Error       string               `json:"error" gorm:"type:text"`
	StartedAt   *time.Time           `json:"started_at"`
	CompletedAt *time.Time           `json:"completed_at"`
	CreatedAt   time.Time            `json:"created_at" gorm:"autoCreateTime"`
	UpdatedAt   time.Time            `json:"updated_at" gorm:"autoUpdateTime"`
}

func (DiagnosticTaskStep) TableName() string {
	return "diagnostics_task_steps"
}

type DiagnosticNodeExecution struct {
	ID            uint                 `json:"id" gorm:"primaryKey;autoIncrement"`
	TaskID        uint                 `json:"task_id" gorm:"not null;uniqueIndex:idx_diagnostics_task_node_scope"`
	TaskStepID    *uint                `json:"task_step_id" gorm:"index"`
	ClusterNodeID uint                 `json:"cluster_node_id" gorm:"index"`
	NodeID        uint                 `json:"node_id" gorm:"index"`
	HostID        uint                 `json:"host_id" gorm:"index;not null;uniqueIndex:idx_diagnostics_task_node_scope"`
	HostName      string               `json:"host_name" gorm:"size:100"`
	HostIP        string               `json:"host_ip" gorm:"size:64"`
	Role          string               `json:"role" gorm:"size:32;not null;uniqueIndex:idx_diagnostics_task_node_scope"`
	AgentID       string               `json:"agent_id" gorm:"size:120;index"`
	InstallDir    string               `json:"install_dir" gorm:"size:255"`
	Status        DiagnosticTaskStatus `json:"status" gorm:"size:32;index;not null"`
	CurrentStep   DiagnosticStepCode   `json:"current_step" gorm:"size:64;index"`
	Message       string               `json:"message" gorm:"type:text"`
	Error         string               `json:"error" gorm:"type:text"`
	StartedAt     *time.Time           `json:"started_at"`
	CompletedAt   *time.Time           `json:"completed_at"`
	CreatedAt     time.Time            `json:"created_at" gorm:"autoCreateTime"`
	UpdatedAt     time.Time            `json:"updated_at" gorm:"autoUpdateTime"`
}

func (DiagnosticNodeExecution) TableName() string {
	return "diagnostics_task_nodes"
}

type DiagnosticStepLog struct {
	ID              uint                   `json:"id" gorm:"primaryKey;autoIncrement"`
	TaskID          uint                   `json:"task_id" gorm:"index:idx_diag_task_logs_task_created,priority:1;not null"`
	TaskStepID      *uint                  `json:"task_step_id" gorm:"index"`
	NodeExecutionID *uint                  `json:"node_execution_id" gorm:"index"`
	StepCode        DiagnosticStepCode     `json:"step_code" gorm:"size:64;index"`
	Level           DiagnosticLogLevel     `json:"level" gorm:"size:10;index;not null"`
	EventType       DiagnosticLogEventType `json:"event_type" gorm:"size:20;index;not null"`
	Message         string                 `json:"message" gorm:"type:text"`
	CommandSummary  string                 `json:"command_summary" gorm:"type:text"`
	Metadata        DiagnosticLogMetadata  `json:"metadata" gorm:"type:json"`
	CreatedAt       time.Time              `json:"created_at" gorm:"autoCreateTime;index;index:idx_diag_task_logs_task_created,priority:2"`
}

func (DiagnosticStepLog) TableName() string {
	return "diagnostics_task_logs"
}

type DiagnosticTaskListFilter struct {
	ClusterID     uint                     `json:"cluster_id"`
	ClusterIDs    []uint                   `json:"-"`
	Environment   string                   `json:"environment,omitempty"`
	TriggerSource DiagnosticTaskSourceType `json:"trigger_source"`
	Status        DiagnosticTaskStatus     `json:"status"`
	Page          int                      `json:"page"`
	PageSize      int                      `json:"page_size"`
	OwnerUserID   uint                     `json:"-"`
	IncludeAll    bool                     `json:"-"`
}

type DiagnosticTaskSummary struct {
	ID                 uint                     `json:"id"`
	ExecutionID        string                   `json:"execution_id,omitempty"`
	ClusterID          uint                     `json:"cluster_id"`
	ClusterEnvironment string                   `json:"cluster_environment,omitempty"`
	TriggerSource      DiagnosticTaskSourceType `json:"trigger_source"`
	Status        DiagnosticTaskStatus     `json:"status"`
	CurrentStep   DiagnosticStepCode       `json:"current_step"`
	FailureStep   DiagnosticStepCode       `json:"failure_step"`
	FailureReason string                   `json:"failure_reason"`
	Summary       string                   `json:"summary"`
	StartedAt     *time.Time               `json:"started_at"`
	CompletedAt   *time.Time               `json:"completed_at"`
	CreatedBy     uint                     `json:"created_by"`
	CreatedByName string                   `json:"created_by_name"`
	CreatedAt     time.Time                `json:"created_at"`
	UpdatedAt     time.Time                `json:"updated_at"`
}

type DiagnosticTaskLogFilter struct {
	TaskID          uint
	StepCode        DiagnosticStepCode
	NodeExecutionID *uint
	Level           DiagnosticLogLevel
	Page            int
	PageSize        int
	OwnerUserID     uint
	IncludeAll      bool
}

type CreateDiagnosticTaskRequest struct {
	ClusterID        uint                     `json:"cluster_id"`
	TriggerSource    DiagnosticTaskSourceType `json:"trigger_source"`
	SourceRef        DiagnosticTaskSourceRef  `json:"source_ref"`
	NodeScope        DiagnosticTaskNodeScope  `json:"node_scope,omitempty"`
	SelectedNodeIDs  []uint                   `json:"selected_node_ids"`
	SelectedPodNames []string                 `json:"selected_pod_names,omitempty"`
	Options          DiagnosticTaskOptions    `json:"options"`
	LookbackMinutes  int                      `json:"lookback_minutes,omitempty"`
	Summary          string                   `json:"summary"`
	AutoStart        bool                     `json:"auto_start"`
}

type DiagnosticTaskListData struct {
	Items    []*DiagnosticTaskSummary `json:"items"`
	Total    int64                    `json:"total"`
	Page     int                      `json:"page"`
	PageSize int                      `json:"page_size"`
}

type DiagnosticTaskLogListData struct {
	Items    []*DiagnosticStepLog `json:"items"`
	Total    int64                `json:"total"`
	Page     int                  `json:"page"`
	PageSize int                  `json:"page_size"`
}

func normalizeJSONScanBytes(value interface{}) ([]byte, error) {
	bytes, err := db.JSONScanBytes(value)
	if err != nil {
		return nil, errors.New("diagnostics: failed to scan JSON value")
	}
	return bytes, nil
}
