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

export type SyncJSON = Record<string, unknown>;

export type SyncTaskStatus = 'draft' | 'published' | 'archived';
export type SyncTaskMode = 'streaming' | 'batch';
export type SyncNodeType = 'folder' | 'file';
export type SyncRunType =
  | 'preview'
  | 'run'
  | 'recover'
  | 'schedule'
  | 'external';

/** 作业来源：stx = 平台提交；external = 在集群上发现的外部作业 / Job source: stx = submitted by STX; external = discovered on the cluster. */
export type SyncJobSource = 'stx' | 'external';
export type SyncJobStatus =
  | 'pending'
  | 'running'
  | 'cancel_requested'
  | 'cancelling'
  | 'doing_savepoint'
  | 'failing'
  | 'success'
  | 'failed'
  | 'canceled'
  | 'savepoint_done';
export type SyncFormat = 'hocon' | 'json';

/** 任务三态共享级别：私有 / 公开只读 / 公开可协作。/ Task three-state sharing level: private / public read-only / public editable. */
export type SyncTaskAccessLevel = 'private' | 'public_readonly' | 'public_editable';

export interface SyncTask {
  id: number;
  parent_id?: number;
  node_type: SyncNodeType;
  name: string;
  description: string;
  cluster_id: number;
  engine_version: string;
  mode: SyncTaskMode;
  status: SyncTaskStatus;
  content_format: SyncFormat;
  content: string;
  job_name: string;
  definition: SyncJSON;
  sort_order: number;
  current_version: number;
  schedule_enabled?: boolean;
  schedule_cron_expr?: string;
  schedule_timezone?: string;
  schedule_last_triggered_at?: string;
  schedule_next_triggered_at?: string;
  can_edit?: boolean;
  can_run?: boolean;
  is_owner?: boolean;
  is_collaborator?: boolean;
  is_public?: boolean;
  access_level?: SyncTaskAccessLevel;
  /** 全局超时默认值，只在任务详情里返回 / Global timeout defaults, returned on task detail only. */
  timeout_defaults?: SyncTaskTimeoutDefaults;
  created_by: number;
  created_at: string;
  updated_at: string;
}

/** 任务设置占位提示用的全局超时默认值（秒）/ Global timeout defaults (seconds) for the task settings placeholders. */
export interface SyncTaskTimeoutDefaults {
  submit_timeout_seconds: number;
  stop_timeout_seconds: number;
}

/**
 * 作业级告警规则键。/ Job-level alert rule keys.
 * - sync_submit_failed：提交失败 / submit failed
 * - sync_submit_timeout：提交超时 / submit timed out
 * - sync_job_failed：作业失败 / job failed
 * - sync_stop_timeout：停止超时 / stop timed out
 * - sync_cdc_delay_high：CDC 读取延迟过高（B4）/ CDC read delay too high (B4)
 */
export type SyncTaskAlertRule =
  | 'sync_submit_failed'
  | 'sync_submit_timeout'
  | 'sync_job_failed'
  | 'sync_stop_timeout'
  | 'sync_cdc_delay_high';

/** 任务的作业告警配置（GET/PUT /sync/tasks/:id/alert）。/ A task's job alert config (GET/PUT /sync/tasks/:id/alert). */
export interface SyncTaskAlertConfig {
  configured: boolean;
  policy_id?: number;
  enabled: boolean;
  rules: SyncTaskAlertRule[];
  channel_ids: number[];
  receiver_user_ids: number[];
  notify_task_owner: boolean;
  cooldown_minutes: number;
  send_recovery: boolean;
  /** B4 阈值（秒），默认 60 / B4 threshold in seconds, default 60 */
  cdc_delay_threshold_seconds: number;
  /** B4 持续时间（分钟），默认 5 / B4 duration in minutes, default 5 */
  cdc_delay_duration_minutes: number;
}

/** 保存任务告警配置的请求体；enabled、send_recovery 默认 true，cooldown_minutes 默认 60。 */
/** Request body to save a task alert config; enabled and send_recovery default to true, cooldown_minutes to 60. */
export interface SyncTaskAlertRequest {
  enabled?: boolean;
  rules: SyncTaskAlertRule[];
  channel_ids: number[];
  receiver_user_ids?: number[];
  notify_task_owner?: boolean;
  cooldown_minutes?: number;
  send_recovery?: boolean;
  /** 不填保留已保存的值（新建时 60），0 恢复默认 60，范围 10–86400 / Omitted keeps the stored value (60 on create), 0 resets to 60, range 10–86400 */
  cdc_delay_threshold_seconds?: number;
  /** 不填保留已保存的值（新建时 5），0 恢复默认 5，范围 1–60 / Omitted keeps the stored value (5 on create), 0 resets to 5, range 1–60 */
  cdc_delay_duration_minutes?: number;
}

export interface SyncTaskTreeNode {
  id: number;
  parent_id?: number;
  node_type: SyncNodeType;
  name: string;
  description: string;
  cluster_id: number;
  engine_version: string;
  mode: SyncTaskMode;
  status: SyncTaskStatus;
  content_format: SyncFormat;
  content: string;
  job_name: string;
  definition: SyncJSON;
  sort_order: number;
  current_version: number;
  schedule_enabled?: boolean;
  schedule_cron_expr?: string;
  schedule_timezone?: string;
  schedule_last_triggered_at?: string;
  schedule_next_triggered_at?: string;
  can_edit?: boolean;
  can_run?: boolean;
  is_owner?: boolean;
  is_collaborator?: boolean;
  is_public?: boolean;
  access_level?: SyncTaskAccessLevel;
  created_by?: number;
  children?: SyncTaskTreeNode[];
}

export interface SyncTaskVersion {
  id: number;
  task_id: number;
  version: number;
  name_snapshot: string;
  description_snapshot: string;
  cluster_id_snapshot: number;
  engine_version_snapshot: string;
  mode_snapshot: SyncTaskMode;
  content_format_snapshot: SyncFormat;
  content_snapshot: string;
  job_name_snapshot: string;
  definition_snapshot: SyncJSON;
  comment: string;
  created_by: number;
  created_at: string;
}

export interface SyncGlobalVariable {
  id: number;
  key: string;
  value: string;
  value_type?: 'string' | 'secret';
  description: string;
  created_by: number;
  created_at: string;
  updated_at: string;
}

export interface SyncJobLogsResult {
  mode: string;
  source: string;
  logs: string;
  /** Latest metrics snapshot from STX result_preview; not covered by log offset. */
  metrics_log?: string;
  empty_reason?: string;
  cluster_job_log_mode?: string;
  cluster_id?: number;
  next_offset?: string;
  file_size?: number;
  updated_at: string;
}

export interface SyncPreviewDataset {
  name: string;
  catalog?: SyncJSON;
  columns?: string[];
  rows?: SyncJSON[];
  page?: number;
  page_size?: number;
  total?: number;
  updated_at?: string;
}

export interface SyncPreviewTableSnapshot {
  id: number;
  table_path: string;
  columns: string[];
  row_count: number;
  rows?: SyncJSON[];
}

export interface SyncPreviewSnapshot {
  session_id: number;
  job_instance_id: number;
  platform_job_id: string;
  engine_job_id: string;
  status: string;
  empty_reason?: string;
  row_limit: number;
  total_rows: number;
  table_count: number;
  truncated: boolean;
  injected_script?: string;
  content_format?: string;
  tables: SyncPreviewTableSnapshot[];
  selected_table?: SyncPreviewTableSnapshot;
  warnings?: string[];
}

export interface SyncCheckpointRecord {
  pipelineId: number;
  checkpoint?: {
    checkpointId: number;
    checkpointType?: string;
    status?: string;
    triggerTimestamp?: number;
    completedTimestamp?: number;
    durationMillis?: number;
    stateSize?: number;
    failureReason?: string;
  };
}

export interface SyncCheckpointPipelineOverview {
  pipelineId: number;
  counts?: Record<string, number>;
  latestCompleted?: SyncCheckpointRecord['checkpoint'];
  latestFailed?: SyncCheckpointRecord['checkpoint'];
  latestSavepoint?: SyncCheckpointRecord['checkpoint'] | null;
  inProgress?: Array<{
    checkpointId: number;
    checkpointType?: string;
    triggerTimestamp?: number;
    acknowledged?: number;
    total?: number;
  }>;
  history?: SyncCheckpointRecord[];
}

export interface SyncCheckpointOverview {
  jobId: string;
  updatedAt?: number;
  pipelines: SyncCheckpointPipelineOverview[];
}

export interface SyncCheckpointSnapshot {
  job_instance_id: number;
  platform_job_id: string;
  engine_job_id: string;
  status: string;
  empty_reason?: string;
  message?: string;
  overview?: SyncCheckpointOverview;
  history?: SyncCheckpointRecord[];
}

export interface SyncJobInstance {
  id: number;
  task_id: number;
  task_version: number;
  run_type: SyncRunType;
  platform_job_id: string;
  engine_job_id: string;
  recovered_from_instance_id?: number;
  status: SyncJobStatus;
  last_synced_at?: string;
  sync_state?: 'ok' | 'degraded' | 'stale' | 'unknown';
  sync_fail_count?: number;
  sync_lag_ms?: number;
  /** 取消中作业已越过停止截止时间（后端派生）/ A cancelling job has passed its stop deadline (derived by the backend). */
  cancel_overdue?: boolean;
  mode?: SyncTaskMode;
  submit_spec: SyncJSON;
  result_preview: SyncJSON;
  cdc_delay?: SyncJobCDCDelay;
  error_message: string;
  started_at?: string;
  finished_at?: string;
  created_by: number;
  created_at: string;
  updated_at: string;
  external_ref?: string;
  attach_generation?: number;
  /** 从提交快照派生的集群 ID（0 = 未知）/ Cluster ID derived from the submit snapshot (0 = unknown). */
  cluster_id?: number;
  /** 仅全局列表 with_live=1 时返回 / Only returned by the global list with with_live=1. */
  task_name?: string;
  live?: SyncJobLiveMetrics;
  source?: SyncJobSource;
  /** 所属任务被删除的时间；作业记录仍保留 / When the owning task was deleted; the job row is kept. */
  task_deleted_at?: string;
  /** 后端按当前用户裁决的操作权限 / Action permissions decided by the backend for the caller. */
  can_stop?: boolean;
  can_recover?: boolean;
  can_delete?: boolean;
}

export type SyncJobDeleteSkipReason = 'not_terminal' | 'forbidden' | 'not_found';

export interface SyncDeleteJobsResult {
  deleted: number[];
  skipped: {id: number; reason: SyncJobDeleteSkipReason}[];
  failed: {id: number; message: string}[];
}

export interface SyncJobCleanupRules {
  success_retention_days: number;
  canceled_retention_days: number;
  failed_retention_days: number;
  max_instances_per_task: number;
}

export interface SyncJobCleanupSettings extends SyncJobCleanupRules {
  enabled: boolean;
  preview_retention_days: number;
  last_run_at?: string;
  last_run_deleted: number;
  updated_at?: string;
}

export type UpdateSyncJobCleanupSettingsRequest = Omit<
  SyncJobCleanupSettings,
  'last_run_at' | 'last_run_deleted' | 'updated_at'
>;

export type SyncJobCleanupReason =
  | 'success'
  | 'canceled'
  | 'failed'
  | 'preview'
  | 'max_instances';

export interface SyncJobCleanupRunResult {
  dry_run: boolean;
  matched: number;
  deleted: number;
  truncated: boolean;
  by_reason: Partial<Record<SyncJobCleanupReason, number>>;
}

export type SyncTaskJobCleanupMode = 'inherit' | 'custom' | 'never';

export interface SyncTaskJobCleanup extends Partial<SyncJobCleanupRules> {
  mode: SyncTaskJobCleanupMode;
}

/**
 * 作业列表行的当前值，来自 10 秒对账，不访问引擎；速率只在运行中出现。
 * Live values of a job list row, from the 10s reconcile without engine calls; rates appear only while running.
 */
export interface SyncJobLiveMetrics {
  read_qps?: number;
  write_qps?: number;
  read_total?: number;
  write_total?: number;
  cdc_delay_seconds?: number;
  /** 按逻辑表去重后的表数量（Source/Sink 两端同表只算一张）；>1 时展示多表徽章。
   *  Deduplicated logical table count (same table on source/sink counts once); >1 shows the multi-table badge. */
  table_count?: number;
}

/**
 * 列表行 result_preview 的瘦身契约：/sync/jobs 每行只留白名单键（job_status 显示态、
 * cancel_outcome / cancel_timeout_seconds 结果提示）；metrics / job_dag / datasets /
 * preview_* 等重字段只由 getJob 详情返回。值保持 unknown，让完整记录（Record）可赋值进来。
 * The slim result_preview contract of a /sync/jobs row: only allow-listed keys are kept
 * (job_status for display state, cancel_outcome / cancel_timeout_seconds for outcome hints);
 * heavy fields like metrics / job_dag / datasets / preview_* ship only via getJob. Values stay
 * unknown so a full record (Record) remains assignable here.
 */
export interface SyncJobListResultPreview {
  job_status?: unknown;
  cancel_outcome?: unknown;
  cancel_timeout_seconds?: unknown;
}

/**
 * 列表行 submit_spec 的瘦身契约：行展示消费的元数据键保留，但不含 submitted_content
 * （整段提交脚本只由 getJob 详情返回）。故意不加索引签名：读未列出的键会在编译期失败。
 * The slim submit_spec contract of a list row: metadata keys the row displays are kept, but
 * submitted_content is absent (the submitted script ships only via getJob). No index signature
 * on purpose — reading an unlisted key fails at compile time.
 */
export interface SyncJobListSubmitSpec {
  job_name?: unknown;
  format?: unknown;
  submitted_format?: unknown;
  cluster_id?: unknown;
  engine_api_mode?: unknown;
  engine_base_url?: unknown;
  engine_legacy_base_url?: unknown;
  engine_version?: unknown;
  trigger_source?: unknown;
  trigger_mode?: unknown;
  start_with_savepoint?: unknown;
  stop_timeout_seconds?: unknown;
  submit_timeout_seconds?: unknown;
  submit_deadline?: unknown;
  submit_outcome?: unknown;
  target_host_id?: unknown;
  execution_mode?: unknown;
  mode?: unknown;
  install_dir?: unknown;
  observability?: unknown;
}

/**
 * /sync/jobs 列表行摘要：与 SyncJobInstance 同构，但 result_preview / submit_spec 是瘦身形状。
 * SyncJobInstance 可赋给 SyncJobSummary（全量记录可以进摘要上下文），反之不行——需要完整字段的
 * 地方必须走 getJob。多来源合并时禁止用摘要行整行替换完整记录（最新 ≠ 最完整）。
 * A /sync/jobs list-row summary: same shape as SyncJobInstance but result_preview / submit_spec
 * are the slim variants. SyncJobInstance is assignable to SyncJobSummary (a full record can enter
 * summary contexts), never the reverse — anything needing heavy fields must go through getJob.
 * When merging rows from multiple sources, a summary row must never wholesale-replace a full
 * record (freshest ≠ most complete).
 */
export type SyncJobSummary = Omit<
  SyncJobInstance,
  'result_preview' | 'submit_spec'
> & {
  result_preview: SyncJobListResultPreview;
  submit_spec: SyncJobListSubmitSpec;
};

/** 全局作业列表的状态组 / Status groups of the global job list. */
export type SyncJobStatusGroup =
  | 'failed'
  | 'running'
  | 'pending'
  | 'stopping'
  | 'canceled'
  | 'finished';

/** 全局作业列表的排序键 / Sort keys of the global job list. */
export type SyncJobListSort =
  | 'attention'
  | 'started_at'
  | 'created_at'
  | 'finished_at'
  | 'duration'
  | 'rate'
  | 'cdc_delay';

export type SyncJobListParams = {
  current?: number;
  size?: number;
  task_id?: number;
  run_type?: string;
  platform_job_id?: string;
  engine_job_id?: string;
  /** 内部数値 ID（UI の #N 表示）での完全一致検索 / Exact match on the internal numeric id (UI #N). */
  job_id?: number;
  status_group?: string;
  mode?: SyncTaskMode;
  source?: SyncJobSource;
  cluster_id?: number;
  keyword?: string;
  exclude_run_type?: string;
  sort?: SyncJobListSort;
  order?: 'asc' | 'desc';
  with_counts?: 1;
  with_live?: 1;
  /** 活跃窗口预设：15m|1h|6h|24h|7d（窗口内运行过的作业）/ Active-in window preset for jobs that ran during it. */
  range?: string;
  /** 自定义活跃窗口毫秒端点，成对使用并优先于 range / Custom active window ms ends, paired and wins over range. */
  start?: number;
  end?: number;
};

/** sparklines 接口返回：作业 ID → [毫秒时间戳, 值] / Sparklines payload: job ID → [epoch ms, value]. */
export interface SyncJobSparklines {
  source: 'prometheus' | 'none';
  reason?: string;
  range: string;
  metric: 'read' | 'write';
  step_seconds: number;
  items: Record<string, [number, number][]>;
}

export interface SyncTaskListData {
  total: number;
  items: SyncTask[];
}

export interface SyncTaskTreeData {
  items: SyncTaskTreeNode[];
}

export interface SyncTaskVersionListData {
  total: number;
  items: SyncTaskVersion[];
}

export interface SyncJobListData {
  total: number;
  items: SyncJobSummary[];
  /** 仅 with_counts=1 时返回 / Only returned with with_counts=1. */
  status_counts?: Partial<Record<SyncJobStatusGroup, number>>;
}

export interface SyncGlobalVariableListData {
  total: number;
  items: SyncGlobalVariable[];
}

export interface SyncValidateResult {
  valid: boolean;
  errors: string[];
  warnings: string[];
  summary: string;
  resolved?: Record<string, string>;
  detected_vars?: string[];
  detected_files?: string[];
  checks?: SyncValidationCheck[];
}

export interface SyncValidationCheck {
  node_id: string;
  kind: string;
  connector_type: string;
  target?: string;
  probe_method?: string;
  status: string;
  message: string;
}

export interface SyncDagResult {
  nodes: SyncJSON[];
  edges: SyncJSON[];
  warnings?: string[];
  simple_graph?: boolean;
  webui_job?: SyncWebUIDagPreviewJob;
}

export interface SyncWebUIDagEdge {
  inputVertexId: number;
  targetVertexId: number;
}

export interface SyncSinkSaveModePreviewAction {
  phase?: string;
  actionType?: string;
  resultType?: string;
  content?: string;
  native?: boolean;
}

export interface SyncSinkSaveModePreviewTable {
  tablePath?: string;
  supported: boolean;
  completeness?: string;
  schemaSaveMode?: string;
  dataSaveMode?: string;
  actions?: SyncSinkSaveModePreviewAction[];
  warnings?: string[];
}

export interface SyncWebUIDagVertexInfo {
  vertexId: number;
  type: string;
  connectorType: string;
  tablePaths?: string[];
  tableColumns?: Record<string, string[]>;
  tableSchemas?: Record<string, SyncJSON>;
  saveModePreviews?: Record<string, SyncSinkSaveModePreviewTable>;
  saveModeWarnings?: string[];
}

export interface SyncWebUIJobDag {
  jobId: string;
  pipelineEdges: Record<string, SyncWebUIDagEdge[]>;
  vertexInfoMap: Record<string, SyncWebUIDagVertexInfo>;
  envOptions?: SyncJSON;
}

export interface SyncWebUIDagPreviewJob {
  jobId: string;
  jobName: string;
  jobStatus: string;
  errorMsg?: string;
  createTime?: string;
  finishTime?: string;
  jobDag: SyncWebUIJobDag;
  metrics?: SyncJSON;
  pluginJarsUrls?: string[];
  simpleGraph?: boolean;
  warnings?: string[];
}

/**
 * 计划 DAG 不可用原因码（后端稳定常量，前端负责本地化）。
 * Plan DAG unavailability reason codes (stable backend constants, localized by the frontend).
 */
export type SyncPlanDagReason =
  | ''
  | 'no_submitted_content'
  | 'local_mode'
  | 'config_tool_unavailable'
  | 'inspect_failed';

/**
 * 作业提交配置推导的计划 DAG；webui_job 与任务 DAG 的 webui_job 同构。
 * Plan DAG derived from a job's submitted config; webui_job has the same shape as the task DAG's webui_job.
 */
export interface SyncJobPlanDag {
  job_id: number;
  available: boolean;
  reason: SyncPlanDagReason;
  message?: string;
  webui_job?: SyncWebUIDagPreviewJob;
  warnings: string[];
}

/**
 * 实时可观测性不可用原因码（后端稳定常量，前端负责本地化）。
 * Realtime observability unavailability reason codes (stable backend constants, localized by the frontend).
 */
export type SyncRealtimeReason =
  | ''
  | 'version_unsupported'
  | 'not_cluster_mode'
  | 'not_running'
  | 'not_enabled'
  | 'master_unreachable'
  | 'no_engine_job'
  | 'collecting'
  | 'client_unsupported';

/** 瓶颈提示码 / Bottleneck hint codes. */
export type SyncRealtimeHintCode =
  | 'sink_slow'
  | 'transform_busy'
  | 'downstream_backpressure'
  | 'source_idle'
  | 'source_busy';

/** 一条瓶颈提示 / One bottleneck hint. */
export interface SyncRealtimeHint {
  code: SyncRealtimeHintCode;
  severity: 'critical' | 'warning' | 'info';
  vertex_id?: number;
  queue_id?: number;
  buckets: number;
  value: number;
}

/** 引擎原样透传的时间序列点（camelCase 字段）/ Engine time-series point passed through as-is (camelCase fields). */
export type SyncRealtimePoint = Record<string, number>;

/** 节点时间序列 / Vertex time series. */
export interface SyncRealtimeVertex {
  vertex_id: number;
  type: string;
  name: string;
  points: SyncRealtimePoint[];
}

/** 带队列的边时间序列 / Queue-backed edge time series. */
export interface SyncRealtimeEdge {
  queue_id: number;
  target_vertex_id: number;
  points: SyncRealtimePoint[];
}

/** GET /sync/jobs/:id/realtime 返回 / Response of GET /sync/jobs/:id/realtime. */
export interface SyncJobRealtime {
  available: boolean;
  reason: SyncRealtimeReason;
  job_id: number;
  engine_job_id: string;
  cluster_id: number;
  bucket_ms: number;
  window_ms: number;
  from_ms: number;
  to_ms: number;
  fetched_at_ms: number;
  webui_path: string;
  observability: SyncJSON;
  vertices: SyncRealtimeVertex[];
  edges: SyncRealtimeEdge[];
  hints: SyncRealtimeHint[];
}

/** 作业 CDC 延迟摘要（来自事件通道，内存态）/ Job CDC delay summary (from the event channel, in memory). */
export interface SyncJobCDCDelay {
  latest_ms: number;
  max_1m_ms: number;
  at: string;
  fresh: boolean;
}

/** 一条清洗后的引擎事件 / One sanitized engine event. */
export interface SyncEngineEvent {
  id: number;
  cluster_id: number;
  engine_job_id: string;
  job_instance_id?: number;
  event_type: string;
  job_status?: string;
  event_time_ms: number;
  payload: SyncJSON;
  received_at: string;
}

/** 作业事件时间线 / Job event timeline. */
export interface SyncJobEventList {
  total: number;
  events: SyncEngineEvent[];
}

/** 事件通道状态 / Event channel state. */
export type SyncEventChannelState =
  | 'disabled'
  | 'pending_restart'
  | 'waiting_events'
  | 'healthy'
  | 'degraded';

/** 事件通道写入 seatunnel.yaml 的单项结果 / Per-config outcome of writing seatunnel.yaml. */
export interface SyncEventChannelConfigResult {
  config_id: number;
  host_id?: number;
  template: boolean;
  changed: boolean;
  pushed: boolean;
  pending: boolean;
  error?: string;
}

/** 集群事件通道状态（token 只以 token_set 表示）/ Cluster event channel status (token only as token_set). */
export interface SyncEventChannelStatus {
  cluster_id: number;
  enabled: boolean;
  state: SyncEventChannelState;
  token_set: boolean;
  url: string;
  version: string;
  supported: boolean;
  report_non_terminal: boolean;
  restart_required: boolean;
  config_applied_at?: string;
  config_apply_error?: string;
  last_event_at?: string;
  last_batch_at?: string;
  received_count: number;
  duplicate_count: number;
  dropped_count: number;
  parse_error_count: number;
  auth_fail_count: number;
  expect_missed_at?: string;
  expect_satisfied_at?: string;
  configs?: SyncEventChannelConfigResult[];
}

export interface CreateSyncTaskRequest {
  parent_id?: number;
  node_type?: SyncNodeType;
  name: string;
  description?: string;
  cluster_id?: number;
  engine_version?: string;
  mode?: SyncTaskMode;
  content_format?: SyncFormat;
  content?: string;
  job_name?: string;
  sort_order?: number;
  definition?: SyncJSON;
}

export type UpdateSyncTaskRequest = CreateSyncTaskRequest;

export interface SyncTaskPermissions {
  task_id: number;
  access_level: SyncTaskAccessLevel;
  is_public: boolean;
  collaborator_ids: number[];
  can_edit: boolean;
  can_manage: boolean;
  is_owner: boolean;
  is_collaborator: boolean;
}

export interface UpdateSyncTaskPermissionsRequest {
  access_level?: SyncTaskAccessLevel;
  is_public?: boolean;
  collaborator_ids?: number[];
}

export interface PublishSyncTaskRequest {
  comment?: string;
}

export interface CreateSyncGlobalVariableRequest {
  key: string;
  value?: string;
  value_type?: 'string' | 'secret';
  description?: string;
}

export type UpdateSyncGlobalVariableRequest = CreateSyncGlobalVariableRequest;

export interface PreviewSyncTaskRequest {
  row_limit?: number;
  timeout_minutes?: number;
  draft?: UpdateSyncTaskRequest;
}

export interface SyncTaskActionRequest {
  draft?: UpdateSyncTaskRequest;
  variables?: Record<string, string>;
  external_ref?: string;
  schedule_time?: string;
  close_job?: boolean;
}

export interface SchedulerConnection {
  id: number;
  name: string;
  kind: string;
  base_url: string;
  token_set?: boolean;
  default_project_code?: number;
  api_style?: string;
  dolphin_version?: string;
}

export interface SchedulerConnectionRequest {
  name?: string;
  kind?: string;
  base_url?: string;
  token?: string;
  default_project_code?: number;
  api_style?: string;
  dolphin_version?: string;
}

export interface DolphinProject {
  code: number;
  name: string;
}

export interface DolphinWorkflowSummary {
  code: number;
  name: string;
  release_state?: string;
  version?: number;
}

export interface DolphinWorkflowTask {
  code: number;
  name: string;
  task_type?: string;
  raw_script?: string;
}

export interface DolphinWorkflowRelation {
  pre_task_code: number;
  post_task_code: number;
}

// Dolphin 工作流的一条定时（独立资源，按工作流关联，有自己的上下线状态）。
// One schedule of a Dolphin workflow (a separate resource linked to the workflow, with its own release state).
export interface DolphinScheduleInfo {
  id: number;
  crontab: string;
  timezone: string;
  release_state: string;
}

// 任务配置的 STX 内置定时摘要。/ Summary of the task's configured STX built-in schedule.
export interface DolphinBuiltinSchedule {
  cron_expr: string;
  timezone: string;
  enabled: boolean;
}

export interface DolphinWorkflowDetail {
  code: number;
  name: string;
  version: number;
  release_state?: string;
  tasks: DolphinWorkflowTask[];
  relations?: DolphinWorkflowRelation[];
  // 工作流定时；schedule_error 非空表示读取失败。/ Workflow schedules; schedule_error is set when they could not be read.
  schedules: DolphinScheduleInfo[];
  schedule_error?: string;
}

export interface DolphinScriptResult {
  script: string;
  env_notes: string;
  timeout?: string;
  worker_group: string;
  environment: string;
  variables?: Record<string, string>;
}

export interface TaskSchedulerBinding {
  id: number;
  task_id: number;
  kind: string;
  connection_id: number;
  project_code: number;
  workflow_code: number;
  task_code: number;
  workflow_name?: string;
  console_url?: string;
  pushed_at?: string;
  task_version?: number;
}

export interface DolphinPushRequest {
  mode: 'new' | 'reuse' | 'update';
  connection_id: number;
  project_code?: number;
  workflow_name?: string;
  workflow_code?: number;
  upstreams?: number[];
  downstreams?: number[];
  use_builtin_schedule?: boolean;
  timeout?: string;
  variables?: Record<string, string>;
  worker_group?: string;
  environment?: string;
  dry_run?: boolean;
  expected_version?: number;
}

export interface DolphinPushResult {
  dry_run: boolean;
  mode: string;
  script?: DolphinScriptResult;
  binding?: TaskSchedulerBinding;
  workflow_code?: number;
  task_code?: number;
  version?: number;
  release_state?: string;
  would_offline?: boolean;
  cycle: boolean;
  message?: string;
  warning?: string;
  // 推送前的工作流定时与重新上线后恢复的定时 ID。/ Workflow schedules before the push and IDs restored afterwards.
  schedules?: DolphinScheduleInfo[];
  schedules_restored?: number[];
}

export interface DolphinTaskStatus {
  binding?: TaskSchedulerBinding | null;
  connection?: SchedulerConnection;
  script?: DolphinScriptResult;
  recent_jobs?: SyncJobInstance[];
  builtin_locked?: boolean;
  published_version?: number;
  pushed_version?: number;
  builtin_schedule?: DolphinBuiltinSchedule | null;
}

export interface SyncRecoverJobRequest {
  draft?: UpdateSyncTaskRequest;
}

export type SyncPluginType = 'source' | 'transform' | 'sink' | 'catalog';

export interface SyncPluginFactoryInfo {
  factory_identifier: string;
  class_name?: string;
  origin?: string;
}

export interface SyncPluginFactoryListResult {
  plugin_type: SyncPluginType;
  plugins: SyncPluginFactoryInfo[];
  warnings?: string[];
}

export interface SyncPluginOptionDescriptor {
  key: string;
  type?: string;
  element_type?: string;
  default_value?: unknown;
  description?: string;
  fallback_keys?: string[];
  enum_values?: string[];
  enum_display_values?: string[];
  required_mode?: string;
  condition_expression?: string;
  constraint_group?: string;
  origins?: string[];
  declared_classes?: string[];
  advanced: boolean;
}

export interface SyncPluginOptionSchemaResult {
  plugin_type: SyncPluginType;
  factory_identifier: string;
  options: SyncPluginOptionDescriptor[];
  /** SeaTunnel 3.0 valueConstraints；2.x 为空 */
  value_constraints?: Record<string, unknown>[];
  /** SeaTunnel 3.0 conditionRules；2.x 为空 */
  condition_rules?: Record<string, unknown>[];
  warnings?: string[];
}

export interface SyncPluginTemplateResult {
  plugin_type: SyncPluginType;
  factory_identifier: string;
  content_format: string;
  template: string;
  warnings?: string[];
}

export interface SyncPluginEnumValuesResult {
  plugin_type: SyncPluginType;
  factory_identifier: string;
  option_key: string;
  enum_values: string[];
  warnings?: string[];
}

export interface SyncPluginEnumCatalogPlugin {
  plugin_type: SyncPluginType;
  factory_identifier: string;
  options: SyncPluginOptionDescriptor[];
}

export interface SyncPluginEnumCatalogResult {
  env_options: SyncPluginOptionDescriptor[];
  plugins: SyncPluginEnumCatalogPlugin[];
  warnings?: string[];
}

export type SyncCuratedSection =
  | 'env'
  | 'source'
  | 'transform'
  | 'sink'
  | 'combo';

export interface SyncCuratedTemplateView {
  id?: number;
  builtin_id?: string;
  name: string;
  description?: string;
  section: SyncCuratedSection;
  mode: string;
  pattern: string;
  connectors?: string[];
  content: string;
  enabled: boolean;
  origin: 'builtin' | 'user' | 'override';
  has_override?: boolean;
  owner_user_id?: number;
}

export interface SyncCuratedTemplateListResult {
  items: SyncCuratedTemplateView[];
  total: number;
}

export interface SyncCuratedComboParseResult {
  env: string;
  source: string;
  transform: string;
  sink: string;
  present: SyncCuratedSection[];
  combined: string;
}

/** GET /sync/jobs/:id/timeseries 返回 / Response of GET /sync/jobs/:id/timeseries. */
export interface SyncJobTimeseries {
  source: 'prometheus' | 'none' | string;
  reason?: string;
  /** 预设窗口（15m…7d）或自定义时间窗时为 `custom`。 / Preset window (15m…7d), or `custom` for a start/end window. */
  range: string;
  /** 实际查询的起止毫秒，旧后端缺省为 0。 / Queried window bounds in ms; 0 from older backends. */
  start_ms: number;
  end_ms: number;
  step_seconds: number;
  engine_observability_enabled: boolean;
  series: SyncJobTimeseriesSeries[];
  annotations: SyncJobTimeseriesAnnotation[];
}

export interface SyncJobTimeseriesSeries {
  key: string;
  label: string;
  unit: string;
  points: [number, number][];
}

export interface SyncJobTimeseriesAnnotation {
  ts_ms: number;
  kind: string;
  summary: string;
  event_id?: number;
}
