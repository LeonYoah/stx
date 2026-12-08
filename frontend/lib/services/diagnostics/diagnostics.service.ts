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

import apiClient from '../core/api-client';
import {BaseService} from '../core/base.service';
import {createWebExecutionHeaders} from '../core/execution-headers';
import {getCurrentLocale} from '@/lib/i18n/config';
import type {
  CreateDiagnosticsTaskRequest,
  CreateInspectionAutoPolicyRequest,
  DiagnosticsErrorEventListData,
  DiagnosticsErrorEventListParams,
  DiagnosticsErrorGroupDetailData,
  DiagnosticsErrorGroupListData,
  DiagnosticsErrorGroupListParams,
  DiagnosticsInspectionCleanupSettings,
  DiagnosticsInspectionReportDetailData,
  DiagnosticsInspectionReportListData,
  DiagnosticsInspectionReportListParams,
  BatchDeleteInspectionReportsData,
  BatchDeleteErrorGroupsData,
  UpdateDiagnosticsInspectionCleanupSettingsRequest,
  DiagnosticsArtifactListData,
  DiagnosticsResourceDefinition,
  DiagnosticsTask,
  DiagnosticsTaskCreateRequestOptions,
  DiagnosticsTaskListData,
  DiagnosticsTaskListParams,
  DiagnosticsTaskLogListData,
  DiagnosticsTaskLogQuery,
  InspectionAutoPolicy,
  InspectionAutoPolicyListData,
  InspectionConditionTemplate,
  RunDiagnosticsResourceRequest,
  StartDiagnosticsInspectionRequest,
  DiagnosticsWorkspaceBootstrapData,
  DiagnosticsWorkspaceBootstrapParams,
  UpdateInspectionAutoPolicyRequest,
} from './types';

function normalizeDiagnosticsTask(task: DiagnosticsTask): DiagnosticsTask {
  return {
    ...task,
    selected_nodes: Array.isArray(task.selected_nodes)
      ? task.selected_nodes
      : [],
    steps: Array.isArray(task.steps) ? task.steps : [],
    node_executions: Array.isArray(task.node_executions)
      ? task.node_executions
      : [],
  };
}

function withDiagnosticsLanguage(
  params?: Record<string, unknown>,
): Record<string, unknown> {
  return {
    ...(params || {}),
    lang: getCurrentLocale(),
  };
}

export class DiagnosticsService extends BaseService {
  protected static readonly basePath = '/diagnostics';
  static async listResources(): Promise<DiagnosticsResourceDefinition[]> {
    const data = await this.get<DiagnosticsResourceDefinition[]>(
      '/resources',
      withDiagnosticsLanguage(),
    );
    return Array.isArray(data) ? data : [];
  }
  static async listResourcesSafe(): Promise<{
    success: boolean;
    data?: DiagnosticsResourceDefinition[];
    error?: string;
  }> {
    try {
      return {success: true, data: await this.listResources()};
    } catch (error) {
      return {
        success: false,
        error: error instanceof Error ? error.message : '加载诊断资源失败',
      };
    }
  }
  static async getWorkspaceBootstrap(
    params?: DiagnosticsWorkspaceBootstrapParams,
  ): Promise<DiagnosticsWorkspaceBootstrapData> {
    return this.get<DiagnosticsWorkspaceBootstrapData>(
      '/bootstrap',
      withDiagnosticsLanguage(params as Record<string, unknown> | undefined),
    );
  }
  static async getWorkspaceBootstrapSafe(
    params?: DiagnosticsWorkspaceBootstrapParams,
  ): Promise<{
    success: boolean;
    data?: DiagnosticsWorkspaceBootstrapData;
    error?: string;
  }> {
    try {
      const data = await this.getWorkspaceBootstrap(params);
      return {success: true, data};
    } catch (error) {
      const errorMessage =
        error instanceof Error ? error.message : '加载诊断中心失败';
      return {success: false, error: errorMessage};
    }
  }
  static async getErrorGroups(
    params?: DiagnosticsErrorGroupListParams,
  ): Promise<DiagnosticsErrorGroupListData> {
    return this.get<DiagnosticsErrorGroupListData>(
      '/errors/groups',
      withDiagnosticsLanguage(params as Record<string, unknown> | undefined),
    );
  }
  static async getErrorGroupsSafe(
    params?: DiagnosticsErrorGroupListParams,
  ): Promise<{
    success: boolean;
    data?: DiagnosticsErrorGroupListData;
    error?: string;
  }> {
    try {
      const data = await this.getErrorGroups(params);
      return {success: true, data};
    } catch (error) {
      return {
        success: false,
        error: error instanceof Error ? error.message : '加载错误组失败',
      };
    }
  }
  static async getErrorEvents(
    params?: DiagnosticsErrorEventListParams,
  ): Promise<DiagnosticsErrorEventListData> {
    return this.get<DiagnosticsErrorEventListData>(
      '/errors/events',
      withDiagnosticsLanguage(params as Record<string, unknown> | undefined),
    );
  }
  static async getErrorEventsSafe(
    params?: DiagnosticsErrorEventListParams,
  ): Promise<{
    success: boolean;
    data?: DiagnosticsErrorEventListData;
    error?: string;
  }> {
    try {
      const data = await this.getErrorEvents(params);
      return {success: true, data};
    } catch (error) {
      return {
        success: false,
        error: error instanceof Error ? error.message : '加载错误事件失败',
      };
    }
  }
  static async getErrorGroupDetail(
    groupId: number,
    eventLimit = 20,
    params?: Pick<
      DiagnosticsErrorEventListParams,
      'cluster_id' | 'node_id' | 'host_id' | 'role' | 'job_id'
    >,
  ): Promise<DiagnosticsErrorGroupDetailData> {
    return this.get<DiagnosticsErrorGroupDetailData>(
      `/errors/groups/${groupId}`,
      withDiagnosticsLanguage({
        event_limit: eventLimit,
        ...params,
      }),
    );
  }
  static async getErrorGroupDetailSafe(
    groupId: number,
    eventLimit = 20,
    params?: Pick<
      DiagnosticsErrorEventListParams,
      'cluster_id' | 'node_id' | 'host_id' | 'role' | 'job_id'
    >,
  ): Promise<{
    success: boolean;
    data?: DiagnosticsErrorGroupDetailData;
    error?: string;
  }> {
    try {
      const data = await this.getErrorGroupDetail(groupId, eventLimit, params);
      return {success: true, data};
    } catch (error) {
      return {
        success: false,
        error: error instanceof Error ? error.message : '加载错误详情失败',
      };
    }
  }
  static async startInspection(
    payload: StartDiagnosticsInspectionRequest,
  ): Promise<DiagnosticsInspectionReportDetailData> {
    return this.postWithParams<DiagnosticsInspectionReportDetailData>(
      '/inspections',
      payload,
      withDiagnosticsLanguage(),
    );
  }
  static async startInspectionSafe(
    payload: StartDiagnosticsInspectionRequest,
  ): Promise<{
    success: boolean;
    data?: DiagnosticsInspectionReportDetailData;
    error?: string;
  }> {
    try {
      const data = await this.startInspection(payload);
      return {success: true, data};
    } catch (error) {
      return {
        success: false,
        error: error instanceof Error ? error.message : '发起巡检失败',
      };
    }
  }
  static async getInspectionReports(
    params?: DiagnosticsInspectionReportListParams,
  ): Promise<DiagnosticsInspectionReportListData> {
    return this.get<DiagnosticsInspectionReportListData>(
      '/inspections',
      withDiagnosticsLanguage(params as Record<string, unknown> | undefined),
    );
  }
  static async getInspectionReportsSafe(
    params?: DiagnosticsInspectionReportListParams,
  ): Promise<{
    success: boolean;
    data?: DiagnosticsInspectionReportListData;
    error?: string;
  }> {
    try {
      const data = await this.getInspectionReports(params);
      return {success: true, data};
    } catch (error) {
      return {
        success: false,
        error: error instanceof Error ? error.message : '加载巡检报告失败',
      };
    }
  }
  static async getInspectionReportDetail(
    reportId: number,
  ): Promise<DiagnosticsInspectionReportDetailData> {
    return this.get<DiagnosticsInspectionReportDetailData>(
      `/inspections/${reportId}`,
      withDiagnosticsLanguage(),
    );
  }
  static async getInspectionReportDetailSafe(reportId: number): Promise<{
    success: boolean;
    data?: DiagnosticsInspectionReportDetailData;
    error?: string;
  }> {
    try {
      const data = await this.getInspectionReportDetail(reportId);
      return {success: true, data};
    } catch (error) {
      return {
        success: false,
        error: error instanceof Error ? error.message : '加载巡检详情失败',
      };
    }
  }
  static async getInspectionCleanupSettings(): Promise<DiagnosticsInspectionCleanupSettings> {
    return this.get<DiagnosticsInspectionCleanupSettings>(
      '/inspection-cleanup-settings',
      withDiagnosticsLanguage(),
    );
  }
  static async getInspectionCleanupSettingsSafe(): Promise<{
    success: boolean;
    data?: DiagnosticsInspectionCleanupSettings;
    error?: string;
  }> {
    try {
      const data = await this.getInspectionCleanupSettings();
      return {success: true, data};
    } catch (error) {
      return {
        success: false,
        error: error instanceof Error ? error.message : '加载清理设置失败',
      };
    }
  }
  static async updateInspectionCleanupSettings(
    payload: UpdateDiagnosticsInspectionCleanupSettingsRequest,
  ): Promise<DiagnosticsInspectionCleanupSettings> {
    const executionHeaders = createWebExecutionHeaders(
      'diagnostics-inspection-cleanup',
      {confirmed: true},
    );
    return this.putWithConfig<DiagnosticsInspectionCleanupSettings>(
      '/inspection-cleanup-settings',
      payload,
      {
        params: withDiagnosticsLanguage(),
        headers: executionHeaders.headers,
      },
    );
  }
  static async updateInspectionCleanupSettingsSafe(
    payload: UpdateDiagnosticsInspectionCleanupSettingsRequest,
  ): Promise<{
    success: boolean;
    data?: DiagnosticsInspectionCleanupSettings;
    error?: string;
  }> {
    try {
      const data = await this.updateInspectionCleanupSettings(payload);
      return {success: true, data};
    } catch (error) {
      return {
        success: false,
        error: error instanceof Error ? error.message : '保存清理设置失败',
      };
    }
  }

  static async batchDeleteErrorGroups(
    ids: number[],
  ): Promise<BatchDeleteErrorGroupsData> {
    const executionHeaders = createWebExecutionHeaders(
      'diagnostics-error-group-batch-delete',
      {confirmed: true},
    );
    return this.postWithConfig<BatchDeleteErrorGroupsData>(
      '/errors/groups/batch-delete',
      {ids},
      {
        params: withDiagnosticsLanguage(),
        headers: executionHeaders.headers,
      },
    );
  }
  static async batchDeleteInspectionReports(
    ids: number[],
  ): Promise<BatchDeleteInspectionReportsData> {
    const executionHeaders = createWebExecutionHeaders(
      'diagnostics-inspection-batch-delete',
      {confirmed: true},
    );
    return this.postWithConfig<BatchDeleteInspectionReportsData>(
      '/inspections/batch-delete',
      {ids},
      {
        params: withDiagnosticsLanguage(),
        headers: executionHeaders.headers,
      },
    );
  }
  static async batchDeleteInspectionReportsSafe(ids: number[]): Promise<{
    success: boolean;
    data?: BatchDeleteInspectionReportsData;
    error?: string;
  }> {
    try {
      const data = await this.batchDeleteInspectionReports(ids);
      return {success: true, data};
    } catch (error) {
      return {
        success: false,
        error: error instanceof Error ? error.message : '删除巡检记录失败',
      };
    }
  }
  static async createTask(
    payload: CreateDiagnosticsTaskRequest,
    options?: DiagnosticsTaskCreateRequestOptions,
  ): Promise<DiagnosticsTask> {
    const executionHeaders = createWebExecutionHeaders(
      'diagnostics-task-create',
      {
        idempotencyKey: options?.idempotency_key,
        confirmationId: options?.confirmation_id,
        confirmed: options?.confirmed,
      },
    );

    try {
      const data = await this.postWithConfig<DiagnosticsTask>(
        '/tasks',
        payload,
        {
          params: withDiagnosticsLanguage(),
          headers: executionHeaders.headers,
        },
      );
      return normalizeDiagnosticsTask(data);
    } catch (error) {
      const confirmationData = (
        error as Error & {
          data?: {confirmation_required?: boolean; confirmation_id?: string};
        }
      ).data;
      if (
        !options?.confirmation_id &&
        confirmationData?.confirmation_required &&
        confirmationData.confirmation_id
      ) {
        return this.createTask(payload, {
          ...options,
          confirmed: true,
          idempotency_key: executionHeaders.idempotencyKey,
          confirmation_id: confirmationData.confirmation_id,
        });
      }
      throw error;
    }
  }
  static async createTaskSafe(
    payload: CreateDiagnosticsTaskRequest,
    options?: DiagnosticsTaskCreateRequestOptions,
  ): Promise<{
    success: boolean;
    data?: DiagnosticsTask;
    error?: string;
  }> {
    try {
      return {success: true, data: await this.createTask(payload, options)};
    } catch (error) {
      return {
        success: false,
        error: error instanceof Error ? error.message : '创建诊断任务失败',
      };
    }
  }


  static async runResource(
    code: string,
    payload: RunDiagnosticsResourceRequest,
    options?: DiagnosticsTaskCreateRequestOptions,
  ): Promise<DiagnosticsTask> {
    const executionHeaders = createWebExecutionHeaders(
      'diagnostics-resource-run',
      {
        idempotencyKey: options?.idempotency_key,
        confirmationId: options?.confirmation_id,
        confirmed: options?.confirmed,
      },
    );

    try {
      const data = await this.postWithConfig<DiagnosticsTask>(
        `/resources/${encodeURIComponent(code)}/run`,
        payload,
        {
          params: withDiagnosticsLanguage(),
          headers: executionHeaders.headers,
        },
      );
      return normalizeDiagnosticsTask(data);
    } catch (error) {
      const confirmationData = (
        error as Error & {
          data?: {confirmation_required?: boolean; confirmation_id?: string};
        }
      ).data;
      if (
        !options?.confirmation_id &&
        confirmationData?.confirmation_required &&
        confirmationData.confirmation_id
      ) {
        return this.runResource(code, payload, {
          ...options,
          confirmed: true,
          idempotency_key: executionHeaders.idempotencyKey,
          confirmation_id: confirmationData.confirmation_id,
        });
      }
      throw error;
    }
  }

  static async runResourceSafe(
    code: string,
    payload: RunDiagnosticsResourceRequest,
    options?: DiagnosticsTaskCreateRequestOptions,
  ): Promise<{success: boolean; data?: DiagnosticsTask; error?: string}> {
    try {
      return {success: true, data: await this.runResource(code, payload, options)};
    } catch (error) {
      return {
        success: false,
        error: error instanceof Error ? error.message : '运行诊断资源失败',
      };
    }
  }

  static async listTaskArtifacts(taskId: number): Promise<DiagnosticsArtifactListData> {
    const data = await this.get<DiagnosticsArtifactListData>(
      `/tasks/${taskId}/artifacts`,
      withDiagnosticsLanguage(),
    );
    return {...data, items: Array.isArray(data.items) ? data.items : []};
  }

  static async readTaskArtifactText(taskId: number, artifactPath: string): Promise<string> {
    const encodedPath = artifactPath
      .split('/')
      .filter(Boolean)
      .map((part) => encodeURIComponent(part))
      .join('/');
    const response = await apiClient.get<string>(
      `/diagnostics/tasks/${taskId}/files/${encodedPath}`,
      {responseType: 'text'},
    );
    return typeof response.data === 'string' ? response.data : String(response.data || '');
  }
  static async listTasks(
    params?: DiagnosticsTaskListParams,
  ): Promise<DiagnosticsTaskListData> {
    const data = await this.get<DiagnosticsTaskListData>(
      '/tasks',
      withDiagnosticsLanguage(params as Record<string, unknown> | undefined),
    );
    return {
      ...data,
      items: Array.isArray(data.items) ? data.items : [],
    };
  }
  static async listTasksSafe(params?: DiagnosticsTaskListParams): Promise<{
    success: boolean;
    data?: DiagnosticsTaskListData;
    error?: string;
  }> {
    try {
      return {success: true, data: await this.listTasks(params)};
    } catch (error) {
      return {
        success: false,
        error: error instanceof Error ? error.message : '加载诊断任务失败',
      };
    }
  }
  static async getTask(taskId: number): Promise<DiagnosticsTask> {
    const data = await this.get<DiagnosticsTask>(
      `/tasks/${taskId}`,
      withDiagnosticsLanguage(),
    );
    return normalizeDiagnosticsTask(data);
  }
  static async getTaskSafe(taskId: number): Promise<{
    success: boolean;
    data?: DiagnosticsTask;
    error?: string;
  }> {
    try {
      return {success: true, data: await this.getTask(taskId)};
    } catch (error) {
      return {
        success: false,
        error: error instanceof Error ? error.message : '加载诊断任务详情失败',
      };
    }
  }
  static async startTask(taskId: number): Promise<DiagnosticsTask> {
    const data = await this.postWithParams<DiagnosticsTask>(
      `/tasks/${taskId}/start`,
      undefined,
      withDiagnosticsLanguage(),
    );
    return normalizeDiagnosticsTask(data);
  }
  static async startTaskSafe(taskId: number): Promise<{
    success: boolean;
    data?: DiagnosticsTask;
    error?: string;
  }> {
    try {
      return {success: true, data: await this.startTask(taskId)};
    } catch (error) {
      return {
        success: false,
        error: error instanceof Error ? error.message : '启动诊断任务失败',
      };
    }
  }
  static async getTaskLogs(
    taskId: number,
    params?: DiagnosticsTaskLogQuery,
  ): Promise<DiagnosticsTaskLogListData> {
    const data = await this.get<DiagnosticsTaskLogListData>(
      `/tasks/${taskId}/logs`,
      withDiagnosticsLanguage(params as Record<string, unknown> | undefined),
    );
    return {
      ...data,
      items: Array.isArray(data.items) ? data.items : [],
    };
  }
  static async getTaskLogsSafe(
    taskId: number,
    params?: DiagnosticsTaskLogQuery,
  ): Promise<{
    success: boolean;
    data?: DiagnosticsTaskLogListData;
    error?: string;
  }> {
    try {
      return {success: true, data: await this.getTaskLogs(taskId, params)};
    } catch (error) {
      return {
        success: false,
        error: error instanceof Error ? error.message : '加载诊断任务日志失败',
      };
    }
  }
  static getTaskEventsUrl(taskId: number): string {
    return `/api/v1${this.basePath}/tasks/${taskId}/events/stream?lang=${getCurrentLocale()}`;
  }
  static getTaskHTMLUrl(taskId: number, download = false): string {
    const query = new URLSearchParams({
      lang: getCurrentLocale(),
    });
    if (download) {
      query.set('download', '1');
    }
    return `/api/v1${this.basePath}/tasks/${taskId}/html?${query.toString()}`;
  }
  static getTaskBundleUrl(taskId: number): string {
    return `/api/v1${this.basePath}/tasks/${taskId}/bundle`;
  }

  static getTaskFileUrl(taskId: number, artifactPath: string): string {
    const encodedPath = artifactPath
      .split('/')
      .filter(Boolean)
      .map((part) => encodeURIComponent(part))
      .join('/');
    const query = new URLSearchParams({lang: getCurrentLocale()});
    return `/api/v1${this.basePath}/tasks/${taskId}/files/${encodedPath}?${query.toString()}`;
  }

  static async listBuiltinConditionTemplates(): Promise<
    InspectionConditionTemplate[]
  > {
    return this.get<InspectionConditionTemplate[]>(
      '/auto-policies/templates',
      withDiagnosticsLanguage(),
    );
  }
  static async listBuiltinConditionTemplatesSafe(): Promise<{
    success: boolean;
    data?: InspectionConditionTemplate[];
    error?: string;
  }> {
    try {
      const data = await this.listBuiltinConditionTemplates();
      return {success: true, data};
    } catch (error) {
      return {
        success: false,
        error: error instanceof Error ? error.message : '加载条件模板失败',
      };
    }
  }
  static async listAutoPolicies(params?: {
    cluster_id?: number;
    page?: number;
    page_size?: number;
  }): Promise<InspectionAutoPolicyListData> {
    return this.get<InspectionAutoPolicyListData>(
      '/auto-policies',
      withDiagnosticsLanguage(params as Record<string, unknown> | undefined),
    );
  }
  static async listAutoPoliciesSafe(params?: {
    cluster_id?: number;
    page?: number;
    page_size?: number;
  }): Promise<{
    success: boolean;
    data?: InspectionAutoPolicyListData;
    error?: string;
  }> {
    try {
      const data = await this.listAutoPolicies(params);
      return {success: true, data};
    } catch (error) {
      return {
        success: false,
        error: error instanceof Error ? error.message : '加载自动巡检策略失败',
      };
    }
  }
  static async createAutoPolicy(
    payload: CreateInspectionAutoPolicyRequest,
  ): Promise<InspectionAutoPolicy> {
    return this.postWithParams<InspectionAutoPolicy>(
      '/auto-policies',
      payload,
      withDiagnosticsLanguage(),
    );
  }
  static async createAutoPolicySafe(
    payload: CreateInspectionAutoPolicyRequest,
  ): Promise<{
    success: boolean;
    data?: InspectionAutoPolicy;
    error?: string;
  }> {
    try {
      const data = await this.createAutoPolicy(payload);
      return {success: true, data};
    } catch (error) {
      return {
        success: false,
        error: error instanceof Error ? error.message : '创建自动巡检策略失败',
      };
    }
  }
  static async getAutoPolicy(id: number): Promise<InspectionAutoPolicy> {
    return this.get<InspectionAutoPolicy>(
      `/auto-policies/${id}`,
      withDiagnosticsLanguage(),
    );
  }
  static async getAutoPolicySafe(id: number): Promise<{
    success: boolean;
    data?: InspectionAutoPolicy;
    error?: string;
  }> {
    try {
      const data = await this.getAutoPolicy(id);
      return {success: true, data};
    } catch (error) {
      return {
        success: false,
        error:
          error instanceof Error ? error.message : '加载自动巡检策略详情失败',
      };
    }
  }
  static async updateAutoPolicy(
    id: number,
    payload: UpdateInspectionAutoPolicyRequest,
  ): Promise<InspectionAutoPolicy> {
    return this.putWithParams<InspectionAutoPolicy>(
      `/auto-policies/${id}`,
      payload,
      withDiagnosticsLanguage(),
    );
  }
  static async updateAutoPolicySafe(
    id: number,
    payload: UpdateInspectionAutoPolicyRequest,
  ): Promise<{
    success: boolean;
    data?: InspectionAutoPolicy;
    error?: string;
  }> {
    try {
      const data = await this.updateAutoPolicy(id, payload);
      return {success: true, data};
    } catch (error) {
      return {
        success: false,
        error: error instanceof Error ? error.message : '更新自动巡检策略失败',
      };
    }
  }
  static async deleteAutoPolicy(id: number): Promise<void> {
    await this.delete<void>(`/auto-policies/${id}`, withDiagnosticsLanguage());
  }
  static async deleteAutoPolicySafe(id: number): Promise<{
    success: boolean;
    error?: string;
  }> {
    try {
      await this.deleteAutoPolicy(id);
      return {success: true};
    } catch (error) {
      return {
        success: false,
        error: error instanceof Error ? error.message : '删除自动巡检策略失败',
      };
    }
  }
}
