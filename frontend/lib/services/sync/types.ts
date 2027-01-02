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
  | 'ended_unknown'
  | 'savepoint_done';
export type SyncFormat = 'hocon' | 'json';

export type SyncTaskAccessLevel = 'private' | 'public_readonly' | 'public_editable';

export interface TaskBundleExportVariable {
  key: string;
  type: string;
  description?: string;
  values?: Record<string, string>;
}

export interface TaskBundleExportResponse {
  schema_version?: number;
  exported_at?: string;
  source_version?: string;
  variable_values_omitted?: boolean;
  entries?: unknown[];
  variables?: TaskBundleExportVariable[];
  redacted_content_tasks?: string[];
  [key: string]: unknown;
}

export interface TaskBundleRequest {
  bundle: Record<string, unknown>;
  cluster_id: number;
  parent_id: number;
  conflict: 'skip' | 'rename' | 'overwrite';
  import_variable_values?: boolean;
}

export interface TaskBundleImportSecrets {
  secret_values?: Record<string, string>;
  local_secret_values?: Record<string, Record<string, string>>;
}

export interface TaskBundleSharedVariableReadiness {
  key: string;
  type: string;
  available_envs: string[];
  bundled_envs: string[];
  missing_envs: string[];
}

export interface TaskBundleVariableAction {
  key: string;
  env: string;
  reason?: string;
}

export interface TaskBundleLocalSecretItem {
  task_path: string;
  key: string;
}

export interface TaskBundleSummary {
  first_task_id?: number;
  overwrite_cluster_ids?: number[];
  environment?: string;
  target_environment?: string;
  prod_overwrite_warning?: boolean;
  can_fill_prod_secrets?: boolean;
  local_conflicts?: string[];
  ambiguous?: string[];
  unset_environment?: string[];
  normalized_execution_modes?: string[];
  dropped_k8s_overrides?: string[];
  missing_local_secrets?: string[];
  missing_local_secret_items?: TaskBundleLocalSecretItem[];
  redacted_content_tasks?: string[];
  imported_schedule_tasks?: string[];
  preserved_schedule_tasks?: string[];
  shared_variable_readiness?: TaskBundleSharedVariableReadiness[];
  planned_variables?: TaskBundleVariableAction[];
  created_variables?: TaskBundleVariableAction[];
  skipped_variables?: TaskBundleVariableAction[];
  filled_shared_secrets?: string[];
  filled_local_secrets?: TaskBundleLocalSecretItem[];
  preflight?: string;
  directories: string[];
  new_tasks: string[];
  conflicts: string[];
  missing: string[];
  missing_secrets: string[];
  directory_count: number;
  created: number;
  overwritten: number;
  skipped: number;
}
export interface SyncTask {
  unpublished_changes?: boolean;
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
  folder_path?: string;
  cluster_name?: string;
  cluster_environment?: string;
  dolphin_bound?: boolean;
  dolphin_workflow_name?: string;
  owner_name?: string;
  last_job_id?: number;
  last_job_status?: SyncJobStatus;
  last_job_started_at?: string;
  can_edit?: boolean;
  can_delete?: boolean;
  can_run?: boolean;
  is_owner?: boolean;
  is_collaborator?: boolean;
  is_public?: boolean;
  access_level?: SyncTaskAccessLevel;
  timeout_defaults?: SyncTaskTimeoutDefaults;
  created_by: number;
  created_at: string;
  updated_at: string;
}

export interface SyncTaskTimeoutDefaults {
  submit_timeout_seconds: number;
  stop_timeout_seconds: number;
}

export type SyncTaskAlertRule =
  | 'sync_submit_failed'
  | 'sync_submit_timeout'
  | 'sync_job_failed'
  | 'sync_stop_timeout'
  | 'sync_cdc_delay_high';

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
  cdc_delay_threshold_seconds: number;
  cdc_delay_duration_minutes: number;
}

export interface SyncTaskAlertRequest {
  enabled?: boolean;
  rules: SyncTaskAlertRule[];
  channel_ids: number[];
  receiver_user_ids?: number[];
  notify_task_owner?: boolean;
  cooldown_minutes?: number;
  send_recovery?: boolean;
  cdc_delay_threshold_seconds?: number;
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
  content?: string;
  job_name: string;
  definition?: SyncJSON;
  sort_order: number;
  current_version: number;
  schedule_enabled?: boolean;
  schedule_cron_expr?: string;
  schedule_timezone?: string;
  schedule_last_triggered_at?: string;
  schedule_next_triggered_at?: string;
  folder_path?: string;
  cluster_name?: string;
  cluster_environment?: string;
  dolphin_bound?: boolean;
  dolphin_workflow_name?: string;
  owner_name?: string;
  last_job_id?: number;
  last_job_status?: SyncJobStatus;
  last_job_started_at?: string;
  can_edit?: boolean;
  can_delete?: boolean;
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

export type SyncGlobalVariableEnvFilter =
  | 'dev'
  | 'test'
  | 'prod'
  | 'needs_resolution'
  | 'common'
  | ''
  | (string & {});

export interface SyncGlobalVariable {
  env?: string;
  revision?: string;
  needs_resolution?: boolean;
  rows?: SyncGlobalVariable[];
  id: number;
  key: string;
  value: string;
  value_type?: 'string' | 'secret';
  description: string;
  created_by: number;
  created_by_name?: string;
  created_at: string;
  updated_at: string;
}

export interface SyncJobLogsPodOption {
  name: string;
  role: string;
  phase: string;
  ready: boolean;
}

export interface SyncJobLogsResult {
  mode: string;
  source: string;
  logs: string;
  metrics_log?: string;
  empty_reason?: string;
  cluster_job_log_mode?: string;
  cluster_id?: number;
  next_offset?: string;
  file_size?: number;
  updated_at: string;
  role?: string;
  pod?: string;
  pods?: SyncJobLogsPodOption[];
  has_more?: boolean;
  truncated?: boolean;
  cursor_reset?: boolean;
  tail_lines?: number;
}

export interface SyncJobK8sEvent {
  type: string;
  reason: string;
  message: string;
  object_kind: string;
  object_name: string;
  count: number;
  first_seen?: string;
  last_seen?: string;
}

export interface SyncPreviewSchemaChange {
  id: number;
  event_index: number;
  after_row_index: number;
  schema_version: number;
  event_type: string;
  is_restore?: boolean;
  statement?: string;
  detail?: SyncJSON;
  before_columns?: string[];
  after_columns?: string[];
  occurred_at?: string;
}

export interface SyncPreviewDataset {
  name: string;
  catalog?: SyncJSON;
  columns?: string[];
  rows?: SyncJSON[];
  page?: number;
  page_size?: number;
  total?: number;
  schema_change_count?: number;
  schema_mismatch_count?: number;
  schema_changes?: SyncPreviewSchemaChange[];
  updated_at?: string;
}

export interface SyncPreviewTableSnapshot {
  id: number;
  table_path: string;
  columns: string[];
  row_count: number;
  rows?: SyncJSON[];
  schema_change_count?: number;
  schema_mismatch_count?: number;
  schema_changes?: SyncPreviewSchemaChange[];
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
  total_schema_changes?: number;
  schema_mismatch_count?: number;
  preview_sink_mode?: string;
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
  available?: boolean;
  empty_reason?: string;
  message?: string;
  overview?: SyncCheckpointOverview;
  history?: SyncCheckpointRecord[];
}

export interface SyncJobInstance {
  execution_id?: string;
  id: number;
  task_id: number;
  task_version: number;
  run_type: SyncRunType;
  platform_job_id: string;
  engine_job_id: string;
  recovered_from_instance_id?: number;
  external_run_pending?: boolean;
  external_runs?: Array<Pick<SyncJobInstance, 'id' | 'status' | 'started_at' | 'finished_at'>>;
  status: SyncJobStatus;
  last_synced_at?: string;
  sync_state?: 'ok' | 'degraded' | 'stale' | 'unknown';
  sync_fail_count?: number;
  sync_lag_ms?: number;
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
  cluster_id?: number;
  task_name?: string;
  live?: SyncJobLiveMetrics;
  source?: SyncJobSource;
  task_deleted_at?: string;
  can_stop?: boolean;
  can_recover?: boolean;
  can_delete?: boolean;
  can_force_stop?: boolean;
}

export type SyncJobDeleteSkipReason = 'not_terminal' | 'forbidden' | 'not_found';

export interface SyncDeleteJobsResult {
  deleted: number[];
  skipped: {id: number; reason: SyncJobDeleteSkipReason}[];
  failed: {id: number; message: string}[];
}

export interface SyncJobCleanupRules {
  retention_days: number;
  success_retention_days: number | null;
  canceled_retention_days: number | null;
  failed_retention_days: number | null;
  max_instances_per_task: number;
  min_keep_per_task: number;
}

export interface SyncJobCleanupSettings extends SyncJobCleanupRules {
  enabled: boolean;
  follow_default_days?: boolean;
  default_days?: number;
  preview_retention_days: number;
  last_run_at?: string;
  last_run_deleted: number;
  updated_at?: string;
}

export type UpdateSyncJobCleanupSettingsRequest = Omit<
  SyncJobCleanupSettings,
  'last_run_at' | 'last_run_deleted' | 'updated_at' | 'default_days'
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

export interface SyncJobLiveMetrics {
  read_qps?: number;
  write_qps?: number;
  read_total?: number;
  write_total?: number;
  cdc_delay_seconds?: number;
  table_count?: number;
}

export interface SyncJobListResultPreview {
  job_name?: unknown;
  job_status?: unknown;
  cancel_outcome?: unknown;
  cancel_timeout_seconds?: unknown;
}

export interface SyncJobListSubmitSpec {
  job_name?: unknown;
  format?: unknown;
  submitted_format?: unknown;
  cluster_id?: unknown;
  execution_backend?: unknown;
  engine_api_mode?: unknown;
  enable_hazelcast_rest_v1?: unknown;
  engine_base_url?: unknown;
  engine_legacy_base_url?: unknown;
  engine_version?: unknown;
  trigger_source?: unknown;
  trigger_mode?: unknown;
  start_with_savepoint?: unknown;
  restore_mode?: unknown;
  restore_source_job_id?: unknown;
  stop_timeout_seconds?: unknown;
  submit_timeout_seconds?: unknown;
  submit_deadline?: unknown;
  submit_outcome?: unknown;
  target_host_id?: unknown;
  execution_mode?: unknown;
  checkpoint_enabled?: unknown;
  mode?: unknown;
  install_dir?: unknown;
  observability?: unknown;
}

export type SyncJobSummary = Omit<
  SyncJobInstance,
  'result_preview' | 'submit_spec'
> & {
  result_preview: SyncJobListResultPreview;
  submit_spec: SyncJobListSubmitSpec;
};

export type SyncJobStatusGroup =
  | 'failed'
  | 'running'
  | 'pending'
  | 'stopping'
  | 'canceled'
  | 'finished';

export type SyncJobListSort =
  | 'attention'
  | 'started_at'
  | 'created_at'
  | 'finished_at'
  | 'duration'
  | 'rate'
  | 'read_rate'
  | 'write_rate'
  | 'read_total'
  | 'write_total';

export type SyncJobListParams = {
  current?: number;
  size?: number;
  task_id?: number;
  run_type?: string;
  platform_job_id?: string;
  engine_job_id?: string;
  job_id?: number;
  status_group?: string;
  mode?: SyncTaskMode;
  source?: SyncJobSource;
  environment?: string;
  cluster_id?: number;
  keyword?: string;
  sink_table?: string;
  source_table?: string;
  exclude_run_type?: string;
  sort?: SyncJobListSort;
  order?: 'asc' | 'desc';
  with_counts?: 1;
  with_live?: 1;
  range?: string;
  start?: number;
  end?: number;
};

export interface SyncJobSparklines {
  source: 'prometheus' | 'none';
  reason?: string;
  range: string;
  metric: 'read' | 'write';
  step_seconds: number;
  items: Record<string, [number, number][]>;
}

export type SyncTaskPublishBucket = 'all' | 'draft' | 'dirty' | 'published';

export type SyncTaskScheduleFilter =
  | 'all'
  | 'builtin_on'
  | 'builtin_off'
  | 'dolphin'
  | 'none';

export interface SyncTaskListParams {
  page?: number;
  page_size?: number;
  current?: number;
  size?: number;
  status?: string;
  name?: string;
  keyword?: string;
  type?: SyncNodeType;
  mode?: SyncTaskMode;
  folder_id?: number;
  cluster_id?: number;
  environment?: string;
  publish_status?: Exclude<SyncTaskPublishBucket, 'all'>;
  schedule_state?: Exclude<SyncTaskScheduleFilter, 'all'>;
  ids?: string;
  lite?: 1;
  with_counts?: 1;
}

export interface SyncTaskListData {
  total: number;
  items: SyncTask[];
  publish_counts?: Partial<Record<SyncTaskPublishBucket, number>>;
}

export type SyncTaskBatchAction =
  | 'set_cluster'
  | 'publish'
  | 'start'
  | 'enable_schedule'
  | 'disable_schedule'
  | 'move'
  | 'delete';

export interface SyncTaskBatchRequest {
  action: SyncTaskBatchAction;
  task_ids: number[];
  dry_run?: boolean;
  cluster_id?: number;
  parent_id?: number;
  comment?: string;
  confirm_production?: boolean;
}

export interface SyncTaskBatchSkippedItem {
  id: number;
  name: string;
  reason: string;
}

export interface SyncTaskBatchFailedItem {
  id: number;
  name: string;
  message: string;
}

export interface SyncTaskBatchResult {
  action: SyncTaskBatchAction;
  dry_run: boolean;
  total_count: number;
  eligible_count: number;
  succeeded_count: number;
  skipped_count: number;
  failed_count: number;
  requires_prod_confirm: boolean;
  prod_cluster_names: string[];
  drop_k8s_override_ids: number[];
  published_version_start_ids: number[];
  skip_reasons: Record<string, number>;
  succeeded_ids: number[];
  skipped: SyncTaskBatchSkippedItem[];
  failures: SyncTaskBatchFailedItem[];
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
  severity?: string;
  message: string;
  table_total?: number;
  table_checked?: number;
  table_verified?: number;
  duration_ms?: number;
}

export type SyncAnalysisStatus =
  | 'running'
  | 'cancel_requested'
  | 'succeeded'
  | 'failed'
  | 'cancelled';

export type SyncAnalysisKind = 'connection_test' | 'dag' | 'sink_savemode';

export interface SyncAnalysisSnapshot {
  analysis_id: string;
  kind: SyncAnalysisKind;
  task_id: number;
  execution_id?: string;
  status: SyncAnalysisStatus;
  started_at: string;
  finished_at?: string;
  nodes: SyncValidationCheck[];
  result?: SyncValidateResult;
  dag?: SyncDagResult;
  save_mode_preview?: SyncJSON;
  error?: string;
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

export interface SyncSourceMetadata {
  source: {configIndex: number; plugin: string; actionName: string};
  origin: 'catalog' | 'checkpoint' | 'configuration';
  observedAt: string;
  pipelineId?: number;
  engineJobId?: string;
  checkpointId?: string;
  completedAt?: string;
  scope: 'selected' | 'assigned' | 'snapshotTracked' | 'pending' | 'tracked';
  coverage: 'complete' | 'partial' | 'unknown';
  knownCount: number;
  totalCount: number | null;
  reason?: string;
  truncated?: boolean;
  configured?: {'table-pattern'?: string; 'database-pattern'?: string; 'table-names'?: string[]; truncated?: boolean};
  objects: Array<{
    kind: 'table' | 'topic';
    fullName: string;
    catalog?: string;
    database?: string;
    schemaName?: string;
    name: string;
    schema: {
      coverage: 'complete' | 'partial' | 'unknown';
      reason?: string;
      primaryKey: string[] | null;
      keyOrigin?: string;
      columns: Array<{
        name: string;
        position: number;
        nativeType?: string;
        seaTunnelType?: string;
        length?: number | null;
        precision?: number | null;
        scale?: number | null;
        nullable?: boolean | null;
      }>;
    };
  }>;
  positions?: Array<{object?: string; objects?: string[]; subtask?: number; splitId?: string; partition?: number; startOffset?: string; endOffset?: string; offset?: Record<string, string>; snapshotId?: string; recordOffset?: string}>;
  relatedScopes?: SyncSourceMetadata[];
}

export interface SyncJobSourceMetadata {
  jobId: string;
  engineJobId: string;
  executionId: string;
  reason?: string;
  pipelines: Array<{pipelineId: number; checkpointId?: string; completedAt?: string; reason?: string; sources: SyncSourceMetadata[]}>;
}

export interface SyncWebUIDagVertexInfo {
  sourceMetadata?: SyncSourceMetadata;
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

export type SyncPlanDagReason =
  | ''
  | 'no_submitted_content'
  | 'local_mode'
  | 'config_tool_unavailable'
  | 'timeout'
  | 'inspect_failed';

export interface SyncJobPlanDag {
  job_id: number;
  available: boolean;
  reason: SyncPlanDagReason;
  message?: string;
  webui_job?: SyncWebUIDagPreviewJob;
  warnings: string[];
}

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

export type SyncRealtimeHintCode =
  | 'sink_slow'
  | 'transform_busy'
  | 'downstream_backpressure'
  | 'source_idle'
  | 'source_busy';

export interface SyncRealtimeHint {
  code: SyncRealtimeHintCode;
  severity: 'critical' | 'warning' | 'info';
  vertex_id?: number;
  queue_id?: number;
  buckets: number;
  value: number;
}

export type SyncRealtimePoint = Record<string, number>;

export interface SyncRealtimeVertex {
  vertex_id: number;
  type: string;
  name: string;
  points: SyncRealtimePoint[];
}

export interface SyncRealtimeEdge {
  queue_id: number;
  target_vertex_id: number;
  points: SyncRealtimePoint[];
}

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

export interface SyncJobCDCDelay {
  latest_ms: number;
  max_1m_ms: number;
  at: string;
  fresh: boolean;
}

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

export interface SyncJobEventList {
  total: number;
  events: SyncEngineEvent[];
}

export type SyncEventChannelState =
  | 'disabled'
  | 'pending_restart'
  | 'waiting_events'
  | 'healthy'
  | 'degraded';

export interface SyncEventChannelConfigResult {
  config_id: number;
  host_id?: number;
  template: boolean;
  changed: boolean;
  pushed: boolean;
  pending: boolean;
  error?: string;
}

export interface SyncEventChannelStatus {
  cluster_id: number;
  enabled: boolean;
  state: SyncEventChannelState;
  token_set: boolean;
  url: string;
  version: string;
  supported: boolean;
  unsupported_reason?: string;
  message?: string;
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
  is_kubernetes?: boolean;
  stx_callback_url?: string;
  default_url?: string;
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

export interface ReplaceSharedVariableRequest {
  key: string;
  revision?: string;
  description: string;
  value_type: 'string' | 'secret';
  convert: boolean;
  values: {env: string; value?: string | null}[];
}

export interface ReplaceSharedVariableResponse {
  key: string;
  environments: string[];
  revision?: string;
}

export interface CreateSyncGlobalVariableRequest {
  env?: string;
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
  application_overrides?: Record<string, unknown>;
}

export interface SchedulerConnection {
  id: number;
  name: string;
  kind: string;
  environment?: string;
  base_url: string;
  token_set?: boolean;
  default_project_code?: number;
  api_style?: string;
  dolphin_version?: string;
}

export interface SchedulerConnectionRequest {
  name?: string;
  kind?: string;
  environment?: string;
  base_url?: string;
  token?: string;
  default_project_code?: number;
  api_style?: string;
  dolphin_version?: string;
}

export interface TestSchedulerConnectionRequest {
  connection_id?: number;
  base_url?: string;
  token?: string;
  api_style?: string;
  dolphin_version?: string;
  version?: string;
}

export interface TestSchedulerConnectionResult {
  ok: boolean;
  latency_ms: number;
  project_count: number;
  tenant_count: number;
  api_style?: string;
  message?: string;
}

export interface DolphinProject {
  code: number;
  name: string;
}

export interface DolphinTenant {
  id: number;
  tenant_code: string;
  description?: string;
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

export interface DolphinScheduleInfo {
  id: number;
  crontab: string;
  timezone: string;
  release_state: string;
}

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
  tenant_code?: string;
  workflow_name?: string;
  workflow_code?: number;
  upstreams?: number[];
  downstreams?: number[];
  use_builtin_schedule?: boolean;
  schedule_cron?: string;
  schedule_timezone?: string;
  schedule_online?: boolean;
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
  environment_mismatch?: boolean;
  task_environment?: string;
  connection_environment?: string;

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

export type SyncRestoreMode = 'auto' | 'checkpoint' | 'savepoint';

export interface SyncRecoverJobRequest {
  draft?: UpdateSyncTaskRequest;
  restore_mode?: SyncRestoreMode;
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
  value_constraints?: Record<string, unknown>[];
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

export interface SyncJobTimeseries {
  source: 'prometheus' | 'none' | string;
  reason?: string;
  range: string;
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
