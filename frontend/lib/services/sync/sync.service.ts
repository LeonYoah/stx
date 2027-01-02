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

import {withAppBasePath} from '@/lib/app-path';
import {BaseService} from '../core/base.service';
import apiClient from '../core/api-client';
import {downloadBlobFromEndpoint} from '../core/download';
import {createWebExecutionHeaders} from '../core/execution-headers';
import {normalizeSyncJobK8sEvent} from '@/lib/sync-snapshots';
import type {ApiResponse} from '../core/types';
import type {
  TaskBundleExportResponse,
  TaskBundleImportSecrets,
  TaskBundleRequest,
  TaskBundleSummary,
  CreateSyncGlobalVariableRequest,
  ReplaceSharedVariableRequest,
  ReplaceSharedVariableResponse,
  CreateSyncTaskRequest,
  PreviewSyncTaskRequest,
  PublishSyncTaskRequest,
  SyncDagResult,
  SyncGlobalVariable,
  SyncGlobalVariableEnvFilter,
  SyncGlobalVariableListData,
  SyncJobInstance,
  SyncDeleteJobsResult,
  SyncJobCleanupRunResult,
  SyncJobCleanupSettings,
  UpdateSyncJobCleanupSettingsRequest,
  SyncJobListData,
  SyncJobListParams,
  SyncJobSparklines,
  SyncJobLogsResult,
  SyncJobPlanDag,
  SyncJobSourceMetadata,
  SyncJobRealtime,
  SyncJobTimeseries,
  SyncJobEventList,
  SyncEventChannelStatus,
  SyncCheckpointSnapshot,
  SyncPreviewSnapshot,
  SyncTask,
  SyncTaskAlertConfig,
  SyncTaskAlertRequest,
  SyncTaskBatchRequest,
  SyncTaskBatchResult,
  SyncTaskListParams,
  SyncTaskPermissions,
  SyncTaskListData,
  SyncTaskTreeData,
  SyncTaskVersion,
  SyncTaskVersionListData,
  SyncValidateResult,
  SyncAnalysisSnapshot,
  SyncTaskActionRequest,
  SyncRecoverJobRequest,
  UpdateSyncGlobalVariableRequest,
  UpdateSyncTaskRequest,
  UpdateSyncTaskPermissionsRequest,
  SyncPluginType,
  SyncPluginFactoryListResult,
  SyncPluginOptionSchemaResult,
  SyncPluginTemplateResult,
  SyncPluginEnumValuesResult,
  SyncPluginEnumCatalogResult,
  SyncCuratedTemplateListResult,
  SyncCuratedTemplateView,
  SyncCuratedComboParseResult,
  SchedulerConnection,
  SchedulerConnectionRequest,
  TestSchedulerConnectionRequest,
  TestSchedulerConnectionResult,
  DolphinProject,
  DolphinTenant,
  DolphinWorkflowSummary,
  DolphinWorkflowDetail,
  DolphinScriptResult,
  DolphinPushRequest,
  DolphinPushResult,
  DolphinTaskStatus,
} from './types';

function normalizeTaskBundleSummary(
  data: TaskBundleSummary | null | undefined,
): TaskBundleSummary {
  return {
    environment: data?.environment,
    target_environment: data?.target_environment,
    first_task_id: data?.first_task_id,
    overwrite_cluster_ids: Array.isArray(data?.overwrite_cluster_ids)
      ? data.overwrite_cluster_ids
      : undefined,
    prod_overwrite_warning: Boolean(data?.prod_overwrite_warning),
    can_fill_prod_secrets: Boolean(data?.can_fill_prod_secrets),
    local_conflicts: Array.isArray(data?.local_conflicts)
      ? data.local_conflicts
      : undefined,
    ambiguous: Array.isArray(data?.ambiguous) ? data.ambiguous : undefined,
    unset_environment: Array.isArray(data?.unset_environment)
      ? data.unset_environment
      : undefined,
    normalized_execution_modes: Array.isArray(data?.normalized_execution_modes)
      ? data.normalized_execution_modes
      : undefined,
    dropped_k8s_overrides: Array.isArray(data?.dropped_k8s_overrides)
      ? data.dropped_k8s_overrides
      : undefined,
    missing_local_secrets: Array.isArray(data?.missing_local_secrets)
      ? data.missing_local_secrets
      : undefined,
    missing_local_secret_items: Array.isArray(data?.missing_local_secret_items)
      ? data.missing_local_secret_items
      : undefined,
    redacted_content_tasks: Array.isArray(data?.redacted_content_tasks)
      ? data.redacted_content_tasks
      : undefined,
    imported_schedule_tasks: Array.isArray(data?.imported_schedule_tasks)
      ? data.imported_schedule_tasks
      : undefined,
    preserved_schedule_tasks: Array.isArray(data?.preserved_schedule_tasks)
      ? data.preserved_schedule_tasks
      : undefined,
    shared_variable_readiness: Array.isArray(data?.shared_variable_readiness)
      ? data.shared_variable_readiness.map((item) => ({
          key: item.key,
          type: item.type,
          available_envs: Array.isArray(item.available_envs)
            ? item.available_envs
            : [],
          bundled_envs: Array.isArray(item.bundled_envs)
            ? item.bundled_envs
            : [],
          missing_envs: Array.isArray(item.missing_envs)
            ? item.missing_envs
            : [],
        }))
      : undefined,
    planned_variables: Array.isArray(data?.planned_variables)
      ? data.planned_variables
      : undefined,
    created_variables: Array.isArray(data?.created_variables)
      ? data.created_variables
      : undefined,
    skipped_variables: Array.isArray(data?.skipped_variables)
      ? data.skipped_variables
      : undefined,
    filled_shared_secrets: Array.isArray(data?.filled_shared_secrets)
      ? data.filled_shared_secrets
      : undefined,
    filled_local_secrets: Array.isArray(data?.filled_local_secrets)
      ? data.filled_local_secrets
      : undefined,
    preflight: data?.preflight,
    directories: Array.isArray(data?.directories) ? data.directories : [],
    new_tasks: Array.isArray(data?.new_tasks) ? data.new_tasks : [],
    conflicts: Array.isArray(data?.conflicts) ? data.conflicts : [],
    missing: Array.isArray(data?.missing) ? data.missing : [],
    missing_secrets: Array.isArray(data?.missing_secrets)
      ? data.missing_secrets
      : [],
    directory_count: data?.directory_count ?? 0,
    created: data?.created ?? 0,
    overwritten: data?.overwritten ?? 0,
    skipped: data?.skipped ?? 0,
  };
}

function normalizeTaskAlertConfig(
  data: SyncTaskAlertConfig | null | undefined,
): SyncTaskAlertConfig {
  return {
    configured: Boolean(data?.configured),
    policy_id: data?.policy_id,
    enabled: data?.enabled ?? false,
    rules: Array.isArray(data?.rules) ? data!.rules : [],
    channel_ids: Array.isArray(data?.channel_ids) ? data!.channel_ids : [],
    receiver_user_ids: Array.isArray(data?.receiver_user_ids)
      ? data!.receiver_user_ids
      : [],
    notify_task_owner: Boolean(data?.notify_task_owner),
    cooldown_minutes:
      typeof data?.cooldown_minutes === 'number' ? data.cooldown_minutes : 60,
    send_recovery: data?.send_recovery ?? true,
    cdc_delay_threshold_seconds: data?.cdc_delay_threshold_seconds || 60,
    cdc_delay_duration_minutes: data?.cdc_delay_duration_minutes || 5,
  };
}

export class SyncService extends BaseService {
  protected static readonly basePath = '/sync';

  static async getTree(): Promise<SyncTaskTreeData> {
    return this.get<SyncTaskTreeData>('/tree', {lite: 1});
  }

  static async listTasks(
    params?: SyncTaskListParams,
  ): Promise<SyncTaskListData> {
    const data = await this.get<SyncTaskListData>(
      '/tasks',
      params ? {...params} : undefined,
    );
    return {
      total: data?.total ?? 0,
      items: Array.isArray(data?.items) ? data.items : [],
      publish_counts: data?.publish_counts,
    };
  }

  static async batchTasks(
    request: SyncTaskBatchRequest,
  ): Promise<SyncTaskBatchResult> {
    const data = request.dry_run
      ? await this.post<SyncTaskBatchResult>('/tasks/batch', request)
      : await this.postWithConfig<SyncTaskBatchResult>(
          '/tasks/batch',
          request,
          {
            headers: createWebExecutionHeaders(`sync-task-batch-${request.action}`)
              .headers,
          },
        );
    return {
      action: data?.action ?? request.action,
      dry_run: Boolean(data?.dry_run),
      total_count: data?.total_count ?? 0,
      eligible_count: data?.eligible_count ?? 0,
      succeeded_count: data?.succeeded_count ?? 0,
      skipped_count: data?.skipped_count ?? 0,
      failed_count: data?.failed_count ?? 0,
      requires_prod_confirm: Boolean(data?.requires_prod_confirm),
      prod_cluster_names: Array.isArray(data?.prod_cluster_names)
        ? data.prod_cluster_names
        : [],
      drop_k8s_override_ids: Array.isArray(data?.drop_k8s_override_ids)
        ? data.drop_k8s_override_ids
        : [],
      published_version_start_ids: Array.isArray(
        data?.published_version_start_ids,
      )
        ? data.published_version_start_ids
        : [],
      skip_reasons: data?.skip_reasons ?? {},
      succeeded_ids: Array.isArray(data?.succeeded_ids)
        ? data.succeeded_ids
        : [],
      skipped: Array.isArray(data?.skipped) ? data.skipped : [],
      failures: Array.isArray(data?.failures) ? data.failures : [],
    };
  }

  static async getTask(taskId: number): Promise<SyncTask> {
    return this.get<SyncTask>(`/tasks/${taskId}`);
  }

  static async getTaskAlert(taskId: number): Promise<SyncTaskAlertConfig> {
    const data = await this.get<SyncTaskAlertConfig>(`/tasks/${taskId}/alert`);
    return normalizeTaskAlertConfig(data);
  }

  static async updateTaskAlert(
    taskId: number,
    request: SyncTaskAlertRequest,
  ): Promise<SyncTaskAlertConfig> {
    const data = await this.put<SyncTaskAlertConfig>(
      `/tasks/${taskId}/alert`,
      request,
    );
    return normalizeTaskAlertConfig(data);
  }

  static async deleteTaskAlert(taskId: number): Promise<SyncTaskAlertConfig> {
    const data = await this.delete<SyncTaskAlertConfig>(
      `/tasks/${taskId}/alert`,
    );
    return normalizeTaskAlertConfig(data);
  }

  static async createTask(request: CreateSyncTaskRequest): Promise<SyncTask> {
    return this.post<SyncTask>('/tasks', request);
  }

  static async updateTask(
    taskId: number,
    request: UpdateSyncTaskRequest,
  ): Promise<SyncTask> {
    return this.put<SyncTask>(`/tasks/${taskId}`, request);
  }

  static async getTaskPermissions(
    taskId: number,
  ): Promise<SyncTaskPermissions> {
    return this.get<SyncTaskPermissions>(`/tasks/${taskId}/permissions`);
  }

  static async updateTaskPermissions(
    taskId: number,
    request: UpdateSyncTaskPermissionsRequest,
  ): Promise<SyncTaskPermissions> {
    const executionHeaders = createWebExecutionHeaders(
      'sync-task-permissions-update',
    );
    return this.putWithConfig<SyncTaskPermissions>(
      `/tasks/${taskId}/permissions`,
      request,
      {headers: executionHeaders.headers},
    );
  }

  static async deleteTask(taskId: number): Promise<{deleted: boolean}> {
    return this.delete<{deleted: boolean}>(`/tasks/${taskId}`);
  }

  static exportBundle(
    ids: number[],
    options?: {includeVariableValues?: boolean},
  ) {
    const payload: Record<string, unknown> = ids.length ? {ids} : {all: true};
    if (options?.includeVariableValues) {
      payload.include_variable_values = true;
    }
    return this.post<TaskBundleExportResponse>('/bundles/export', payload);
  }
  static async preflightBundle(request: TaskBundleRequest) {
    const data = await this.post<TaskBundleSummary>(
      '/bundles/preflight',
      request,
    );
    return normalizeTaskBundleSummary(data);
  }
  static async importBundle(
    request: TaskBundleRequest,
    preflight: string,
    secrets?: TaskBundleImportSecrets,
  ) {
    const payload: Record<string, unknown> = {
      ...request,
      preflight,
      confirm: true,
    };
    if (secrets?.secret_values && Object.keys(secrets.secret_values).length > 0) {
      payload.secret_values = secrets.secret_values;
    }
    if (
      secrets?.local_secret_values &&
      Object.keys(secrets.local_secret_values).length > 0
    ) {
      payload.local_secret_values = secrets.local_secret_values;
    }
    const data = await this.post<TaskBundleSummary>('/bundles/import', payload);
    return normalizeTaskBundleSummary(data);
  }
  static async listGlobalVariables(params?: {
    env?: SyncGlobalVariableEnvFilter;
    current?: number;
    size?: number;
  }): Promise<SyncGlobalVariableListData> {
    return this.get<SyncGlobalVariableListData>('/global-variables', params);
  }

  static async replaceSharedVariable(
    request: ReplaceSharedVariableRequest,
  ): Promise<ReplaceSharedVariableResponse> {
    return this.post<ReplaceSharedVariableResponse>(
      '/global-variables/replace',
      request,
    );
  }

  static async createGlobalVariable(
    request: CreateSyncGlobalVariableRequest,
  ): Promise<SyncGlobalVariable> {
    return this.post<SyncGlobalVariable>('/global-variables', request);
  }

  static async updateGlobalVariable(
    id: number,
    request: UpdateSyncGlobalVariableRequest,
  ): Promise<SyncGlobalVariable> {
    return this.put<SyncGlobalVariable>(`/global-variables/${id}`, request);
  }

  static async deleteGlobalVariable(id: number): Promise<{deleted: boolean}> {
    return this.delete<{deleted: boolean}>(`/global-variables/${id}`);
  }

  static async publishTask(
    taskId: number,
    request?: PublishSyncTaskRequest,
  ): Promise<SyncTaskVersion> {
    return this.post<SyncTaskVersion>(
      `/tasks/${taskId}/publish`,
      request || {},
    );
  }

  static async listVersions(
    taskId: number,
    params?: {
      current?: number;
      size?: number;
    },
  ): Promise<SyncTaskVersionListData> {
    return this.get<SyncTaskVersionListData>(
      `/tasks/${taskId}/versions`,
      params,
    );
  }

  static async rollbackVersion(
    taskId: number,
    versionId: number,
  ): Promise<SyncTask> {
    return this.post<SyncTask>(
      `/tasks/${taskId}/versions/${versionId}/rollback`,
      {},
    );
  }

  static async deleteVersion(
    taskId: number,
    versionId: number,
  ): Promise<{deleted: boolean}> {
    return this.delete<{deleted: boolean}>(
      `/tasks/${taskId}/versions/${versionId}`,
    );
  }

  static async validateTask(
    taskId: number,
    request?: SyncTaskActionRequest,
  ): Promise<SyncValidateResult> {
    return this.post<SyncValidateResult>(
      `/tasks/${taskId}/validate`,
      request || {},
    );
  }

  static async testConnections(
    taskId: number,
    request?: SyncTaskActionRequest,
  ): Promise<SyncValidateResult> {
    return this.post<SyncValidateResult>(
      `/tasks/${taskId}/test-connections`,
      request || {},
    );
  }

  static async startConnectionTest(
    taskId: number,
    request?: SyncTaskActionRequest,
  ): Promise<SyncAnalysisSnapshot> {
    return this.post<SyncAnalysisSnapshot>(
      `/tasks/${taskId}/connection-tests`,
      request || {},
    );
  }

  static async startDagAnalysis(
    taskId: number,
    request?: SyncTaskActionRequest,
  ): Promise<SyncAnalysisSnapshot> {
    return this.post<SyncAnalysisSnapshot>(
      `/tasks/${taskId}/dag-analyses`,
      request || {},
    );
  }

  static async getAnalysis(analysisId: string): Promise<SyncAnalysisSnapshot> {
    return this.get<SyncAnalysisSnapshot>(
      `/analyses/${encodeURIComponent(analysisId)}`,
    );
  }

  static async cancelAnalysis(
    analysisId: string,
  ): Promise<SyncAnalysisSnapshot> {
    return this.post<SyncAnalysisSnapshot>(
      `/analyses/${encodeURIComponent(analysisId)}/cancel`,
      {},
    );
  }

  static getAnalysisEventsUrl(analysisId: string): string {
    return withAppBasePath(
      `/api/v1${this.basePath}/analyses/${encodeURIComponent(analysisId)}/events/stream`,
    );
  }

  static async buildDag(
    taskId: number,
    request?: SyncTaskActionRequest,
  ): Promise<SyncDagResult> {
    return this.post<SyncDagResult>(`/tasks/${taskId}/dag`, request || {});
  }

  static async previewTask(
    taskId: number,
    request?: PreviewSyncTaskRequest,
  ): Promise<SyncJobInstance> {
    return this.post<SyncJobInstance>(
      `/tasks/${taskId}/preview`,
      request || {},
    );
  }

  static async submitTask(
    taskId: number,
    request?: SyncTaskActionRequest,
  ): Promise<SyncJobInstance> {
    return this.post<SyncJobInstance>(`/tasks/${taskId}/submit`, request || {});
  }

  static async listJobs(params?: SyncJobListParams): Promise<SyncJobListData> {
    const query = params
      ? {
          ...params,
          ...(params.environment !== undefined
            ? {environment: params.environment.trim() || undefined}
            : {}),
        }
      : undefined;
    const data = await this.get<SyncJobListData>('/jobs', query);

    return {...data, items: data?.items ?? []};
  }

  static async getJobSparklines(params: {
    ids: number[];
    range?: string;
    metric?: 'read' | 'write';
  }): Promise<SyncJobSparklines> {
    const data = await this.get<SyncJobSparklines>('/jobs/sparklines', {
      ids: params.ids.join(','),
      range: params.range,
      metric: params.metric,
    });
    return {...data, items: data?.items ?? {}};
  }

  static async getJob(jobId: number): Promise<SyncJobInstance> {
    return this.get<SyncJobInstance>(`/jobs/${jobId}`);
  }

  static async getPreviewSnapshot(
    jobId: number,
    params?: {table_path?: string},
  ): Promise<SyncPreviewSnapshot> {
    return this.get<SyncPreviewSnapshot>(`/jobs/${jobId}/preview`, params);
  }

  static async getJobCheckpoint(
    jobId: number,
    params?: {pipeline_id?: number; limit?: number; status?: string},
  ): Promise<SyncCheckpointSnapshot> {
    return this.get<SyncCheckpointSnapshot>(
      `/jobs/${jobId}/checkpoint`,
      params,
    );
  }

  static async getJobLogs(
    jobId: number,
    params?: {
      offset?: string;
      limit_bytes?: number;
      keyword?: string;
      level?: 'warn' | 'error' | 'all';
      role?: 'master' | 'worker';
      pod?: string;
      tail_lines?: number;
      signal?: AbortSignal;
    },
  ): Promise<SyncJobLogsResult> {
    const {signal, ...query} = params || {};
    const response = await apiClient.get<ApiResponse<SyncJobLogsResult>>(
      `${this.basePath}/jobs/${jobId}/logs`,
      {params: query, signal},
    );
    return response.data.data;
  }

  static getJobLogsDownloadUrl(
    jobId: number,
    params?: {
      role?: 'master' | 'worker';
      pod?: string;
    },
  ): string {
    const query = new URLSearchParams();
    if (params?.role) {
      query.set('role', params.role);
    }
    if (params?.pod?.trim()) {
      query.set('pod', params.pod.trim());
    }
    const suffix = query.toString();
    return withAppBasePath(
      `/api/v1${this.basePath}/jobs/${jobId}/logs/download${suffix ? `?${suffix}` : ''}`,
    );
  }

  static async downloadJobLogs(
    jobId: number,
    params?: {
      role?: 'master' | 'worker';
      pod?: string;
    },
  ): Promise<string> {
    const query: Record<string, string> = {};
    if (params?.role) {
      query.role = params.role;
    }
    if (params?.pod?.trim()) {
      query.pod = params.pod.trim();
    }
    return downloadBlobFromEndpoint(
      `${this.basePath}/jobs/${jobId}/logs/download`,
      `stx-job-${jobId}${params?.role ? `-${params.role}` : ''}.log`,
      query,
    );
  }

  static async getJobK8sEvents(
    jobId: number,
    signal?: AbortSignal,
  ): Promise<import('./types').SyncJobK8sEvent[]> {
    const response = await apiClient.get<
      ApiResponse<unknown[] | {events?: unknown[]}>
    >(`${this.basePath}/jobs/${jobId}/k8s-events`, {signal});
    const data = response.data.data;
    const rawItems = Array.isArray(data) ? data : (data?.events ?? []);
    return rawItems
      .map((item) => normalizeSyncJobK8sEvent(item))
      .filter(
        (item): item is import('./types').SyncJobK8sEvent => item !== null,
      );
  }

  static async getJobRealtime(
    jobId: number,
    params?: {window_ms?: number; signal?: AbortSignal},
  ): Promise<SyncJobRealtime> {
    const {signal, ...query} = params || {};
    const response = await apiClient.get<ApiResponse<SyncJobRealtime>>(
      `${this.basePath}/jobs/${jobId}/realtime`,
      {params: query, signal},
    );
    const data = response.data.data;
    return {
      ...data,
      observability: data?.observability ?? {},
      vertices: (data?.vertices ?? []).map((vertex) => ({
        ...vertex,
        points: vertex.points ?? [],
      })),
      edges: (data?.edges ?? []).map((edge) => ({
        ...edge,
        points: edge.points ?? [],
      })),
      hints: data?.hints ?? [],
    };
  }

  static async getJobTimeseries(
    jobId: number,
    params?: {
      range?: string;
      start?: number;
      end?: number;
      step?: number;
      metrics?: string;
      signal?: AbortSignal;
    },
  ): Promise<SyncJobTimeseries> {
    const {signal, ...query} = params || {};
    const response = await apiClient.get<ApiResponse<SyncJobTimeseries>>(
      `${this.basePath}/jobs/${jobId}/timeseries`,
      {params: query, signal},
    );
    const data = response.data.data;
    return {
      source: data?.source ?? 'none',
      reason: data?.reason,
      range: data?.range ?? '1h',
      start_ms: data?.start_ms ?? 0,
      end_ms: data?.end_ms ?? 0,
      step_seconds: data?.step_seconds ?? 0,
      engine_observability_enabled: Boolean(data?.engine_observability_enabled),
      series: data?.series ?? [],
      annotations: data?.annotations ?? [],
    };
  }

  static async getJobSourceMetadata(
    jobId: number,
    params: {pipelineId?: number; sourceIndex?: number; checkpointId?: string; signal: AbortSignal},
  ): Promise<SyncJobSourceMetadata> {
    const response = await apiClient.get<ApiResponse<SyncJobSourceMetadata>>(
      `${this.basePath}/jobs/${jobId}/source-metadata`,
      {
        params: {pipeline_id: params.pipelineId, source_index: params.sourceIndex, checkpoint_id: params.checkpointId},
        signal: params.signal,
        timeout: 5500,
        validateStatus: (status) => status === 200 || status === 401 || status === 403 || status === 404,
      },
    );
    if (response.status !== 200) {
      return {jobId: String(jobId), engineJobId: '', executionId: '', pipelines: [], reason: 'forbidden'};
    }
    const data = response.data.data;
    return {...data, pipelines: (data.pipelines ?? []).map((group) => ({...group, sources: group.sources ?? []}))};
  }

  static async getJobPlanDag(
    jobId: number,
    params?: {signal?: AbortSignal},
  ): Promise<SyncJobPlanDag> {
    const response = await apiClient.get<ApiResponse<SyncJobPlanDag>>(
      `${this.basePath}/jobs/${jobId}/plan-dag`,
      {signal: params?.signal},
    );
    const data = response.data.data;
    return {
      ...data,
      available: Boolean(data?.available),
      reason: data?.reason ?? '',
      warnings: data?.warnings ?? [],
    };
  }

  static async listJobEvents(
    jobId: number,
    params?: {types?: string; page?: number; page_size?: number},
  ): Promise<SyncJobEventList> {
    const data = await this.get<SyncJobEventList>(
      `/jobs/${jobId}/events`,
      params,
    );
    return {total: data?.total ?? 0, events: data?.events ?? []};
  }

  static async getEventChannel(
    clusterId: number,
  ): Promise<SyncEventChannelStatus> {
    return this.get<SyncEventChannelStatus>(`/event-channels/${clusterId}`);
  }

  static async updateEventChannel(
    clusterId: number,
    request: {
      enabled?: boolean;
      rotate_token?: boolean;
      stx_callback_url?: string;
    },
  ): Promise<SyncEventChannelStatus> {
    return this.put<SyncEventChannelStatus>(
      `/event-channels/${clusterId}`,
      request,
    );
  }

  static async recoverJob(
    jobId: number,
    request?: SyncRecoverJobRequest,
  ): Promise<SyncJobInstance> {
    return this.post<SyncJobInstance>(`/jobs/${jobId}/recover`, request || {});
  }

  static async cancelJob(
    jobId: number,
    request?: {stop_with_savepoint?: boolean},
  ): Promise<SyncJobInstance> {
    return this.post<SyncJobInstance>(`/jobs/${jobId}/cancel`, request || {});
  }

  static async forceStopJob(jobId: number): Promise<SyncJobInstance> {
    return this.post<SyncJobInstance>(`/jobs/${jobId}/force-stop`, {});
  }

  static async deleteJobs(ids: number[]): Promise<SyncDeleteJobsResult> {
    const executionHeaders = createWebExecutionHeaders('sync-job-delete');
    return this.postWithConfig<SyncDeleteJobsResult>(
      '/jobs/batch-delete',
      {ids},
      {headers: executionHeaders.headers},
    );
  }

  static async getJobCleanupSettings(): Promise<SyncJobCleanupSettings> {
    return this.get<SyncJobCleanupSettings>('/job-cleanup-settings');
  }

  static async updateJobCleanupSettings(
    payload: UpdateSyncJobCleanupSettingsRequest,
  ): Promise<SyncJobCleanupSettings> {
    const executionHeaders = createWebExecutionHeaders('sync-job-cleanup', {
      confirmed: true,
    });
    return this.putWithConfig<SyncJobCleanupSettings>(
      '/job-cleanup-settings',
      payload,
      {headers: executionHeaders.headers},
    );
  }

  static async runJobCleanup(
    dryRun: boolean,
  ): Promise<SyncJobCleanupRunResult> {
    const executionHeaders = createWebExecutionHeaders('sync-job-cleanup-run', {
      confirmed: true,
    });
    return this.postWithConfig<SyncJobCleanupRunResult>(
      '/job-cleanup/run',
      {dry_run: dryRun},
      {headers: executionHeaders.headers},
    );
  }

  static async listPluginFactories(request: {
    cluster_id: number;
    plugin_type: SyncPluginType;
  }): Promise<SyncPluginFactoryListResult> {
    return this.post<SyncPluginFactoryListResult>('/plugins/list', request);
  }

  static async getPluginOptions(request: {
    cluster_id: number;
    plugin_type: SyncPluginType;
    factory_identifier: string;
    include_supplement?: boolean;
  }): Promise<SyncPluginOptionSchemaResult> {
    return this.post<SyncPluginOptionSchemaResult>('/plugins/options', request);
  }

  static async renderPluginTemplate(request: {
    cluster_id: number;
    plugin_type: SyncPluginType;
    factory_identifier: string;
    include_supplement?: boolean;
    include_comments?: boolean;
    include_advanced?: boolean;
  }): Promise<SyncPluginTemplateResult> {
    return this.post<SyncPluginTemplateResult>('/plugins/template', request);
  }

  static async listPluginEnumValues(request: {
    cluster_id: number;
    plugin_type: SyncPluginType;
    factory_identifier: string;
    option_key: string;
    include_supplement?: boolean;
  }): Promise<SyncPluginEnumValuesResult> {
    return this.post<SyncPluginEnumValuesResult>(
      '/plugins/enum-values',
      request,
    );
  }

  static async listPluginEnumCatalog(request: {
    cluster_id: number;
    include_supplement?: boolean;
  }): Promise<SyncPluginEnumCatalogResult> {
    return this.post<SyncPluginEnumCatalogResult>(
      '/plugins/enum-catalog',
      request,
    );
  }

  static async listCuratedTemplates(request?: {
    section?: string;
    mode?: string;
    q?: string;
    origin?: string;
  }): Promise<SyncCuratedTemplateListResult> {
    return this.post<SyncCuratedTemplateListResult>(
      '/curated-templates/list',
      request || {},
    );
  }

  static async createCuratedTemplate(request: {
    name: string;
    description?: string;
    section?: string;
    mode?: string;
    pattern?: string;
    connectors?: string[];
    content: string;
    builtin_id?: string;
  }): Promise<SyncCuratedTemplateView> {
    return this.post<SyncCuratedTemplateView>('/curated-templates', request);
  }

  static async updateCuratedTemplate(
    id: number,
    request: {
      name?: string;
      description?: string;
      section?: string;
      mode?: string;
      pattern?: string;
      connectors?: string[];
      content?: string;
      enabled?: boolean;
    },
  ): Promise<SyncCuratedTemplateView> {
    return this.put<SyncCuratedTemplateView>(
      `/curated-templates/${id}`,
      request,
    );
  }

  static async forkCuratedTemplate(request: ({builtin_id: string} | {id: number}) & {
    name?: string;
    description?: string;
  }): Promise<SyncCuratedTemplateView> {
    return this.post<SyncCuratedTemplateView>(
      '/curated-templates/fork',
      request,
    );
  }

  static async deleteCuratedTemplate(id: number): Promise<void> {
    await this.delete(`/curated-templates/${id}`);
  }

  static async parseCuratedCombo(request: {
    content: string;
  }): Promise<SyncCuratedComboParseResult> {
    return this.post<SyncCuratedComboParseResult>(
      '/curated-templates/parse-combo',
      request,
    );
  }

  static async renderCuratedTemplate(request: {
    builtin_id?: string;
    id?: number;
    cluster_id?: number;
  }): Promise<{content: string}> {
    return this.post<{content: string}>('/curated-templates/render', request);
  }

  static async listSchedulerConnections(params?: {
    environment?: string;
  }): Promise<{
    items: SchedulerConnection[];
  }> {
    const query =
      params && params.environment !== undefined
        ? {environment: params.environment}
        : undefined;
    const data = await this.get<
      {items?: SchedulerConnection[]} | SchedulerConnection[]
    >('/scheduler-connections', query);
    if (Array.isArray(data)) {
      return {items: data ?? []};
    }
    return {items: data?.items ?? []};
  }

  static async createSchedulerConnection(
    request: SchedulerConnectionRequest,
  ): Promise<SchedulerConnection> {
    const executionHeaders = createWebExecutionHeaders(
      'sync-scheduler-connection-create',
    );
    return this.postWithConfig<SchedulerConnection>(
      '/scheduler-connections',
      request,
      {headers: executionHeaders.headers},
    );
  }

  static async testSchedulerConnection(
    request: TestSchedulerConnectionRequest,
  ): Promise<TestSchedulerConnectionResult> {
    return this.post<TestSchedulerConnectionResult>(
      '/scheduler-connections/test',
      request,
    );
  }

  static async updateSchedulerConnection(
    id: number,
    request: SchedulerConnectionRequest,
  ): Promise<SchedulerConnection> {
    const executionHeaders = createWebExecutionHeaders(
      'sync-scheduler-connection-update',
    );
    return this.putWithConfig<SchedulerConnection>(
      `/scheduler-connections/${id}`,
      request,
      {headers: executionHeaders.headers},
    );
  }

  static async deleteSchedulerConnection(
    id: number,
  ): Promise<{deleted: boolean}> {
    const executionHeaders = createWebExecutionHeaders(
      'sync-scheduler-connection-delete',
    );
    return this.deleteWithConfig<{deleted: boolean}>(
      `/scheduler-connections/${id}`,
      {headers: executionHeaders.headers},
    );
  }

  static async listDolphinProjects(
    connectionId: number,
  ): Promise<DolphinProject[]> {
    const data = await this.get<DolphinProject[]>(
      `/scheduler-connections/${connectionId}/projects`,
    );
    return data ?? [];
  }

  static async listDolphinTenants(
    connectionId: number,
  ): Promise<DolphinTenant[]> {
    const data = await this.get<DolphinTenant[]>(
      `/scheduler-connections/${connectionId}/tenants`,
    );
    return data ?? [];
  }

  static async listDolphinWorkflows(
    connectionId: number,
    projectCode: number,
  ): Promise<DolphinWorkflowSummary[]> {
    const data = await this.get<DolphinWorkflowSummary[]>(
      `/scheduler-connections/${connectionId}/projects/${projectCode}/workflows`,
    );
    return data ?? [];
  }

  static async getDolphinWorkflow(
    connectionId: number,
    projectCode: number,
    workflowCode: number,
  ): Promise<DolphinWorkflowDetail> {
    const data = await this.get<DolphinWorkflowDetail>(
      `/scheduler-connections/${connectionId}/projects/${projectCode}/workflows/${workflowCode}`,
    );
    return {
      ...data,
      tasks: data?.tasks ?? [],
      relations: data?.relations ?? [],
      schedules: data?.schedules ?? [],
    };
  }

  static async getDolphinTaskStatus(
    taskId: number,
  ): Promise<DolphinTaskStatus> {
    const data = await this.get<DolphinTaskStatus>(`/tasks/${taskId}/dolphin`);
    return {
      ...data,
      recent_jobs: data?.recent_jobs ?? [],
    };
  }

  static async getDolphinScript(taskId: number): Promise<DolphinScriptResult> {
    return this.get<DolphinScriptResult>(`/tasks/${taskId}/dolphin/script`);
  }

  static async pushDolphin(
    taskId: number,
    request: DolphinPushRequest,
  ): Promise<DolphinPushResult> {
    const executionHeaders = createWebExecutionHeaders(
      'sync-task-dolphin-push',
    );
    const result = await this.postWithConfig<DolphinPushResult>(
      `/tasks/${taskId}/dolphin/push`,
      request,
      {headers: executionHeaders.headers},
    );
    return {
      ...result,
      schedules: result?.schedules ?? [],
      schedules_restored: result?.schedules_restored ?? [],
    };
  }

  static async unbindDolphin(taskId: number): Promise<{unbound: boolean}> {
    const executionHeaders = createWebExecutionHeaders(
      'sync-task-dolphin-unbind',
    );
    return this.postWithConfig<{unbound: boolean}>(
      `/tasks/${taskId}/dolphin/unbind`,
      {},
      {headers: executionHeaders.headers},
    );
  }
}
