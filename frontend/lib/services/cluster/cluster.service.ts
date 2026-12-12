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

import {BaseService} from '../core/base.service';
import apiClient from '../core/api-client';
import {downloadBlobFromEndpoint} from '../core/download';
import {createWebExecutionHeaders} from '../core/execution-headers';
import {localizeBackendText} from '@/lib/i18n/localize-text';
import {
  ClusterInfo,
  ClusterListData,
  ClusterStatusInfo,
  NodeInfo,
  OperationResult,
  CreateClusterRequest,
  UpdateClusterRequest,
  AddNodeRequest,
  AddNodesRequest,
  UpdateNodeRequest,
  PrecheckRequest,
  PrecheckResult,
  ListClustersRequest,
  ListClustersResponse,
  CreateClusterResponse,
  GetClusterResponse,
  UpdateClusterResponse,
  GetNodesResponse,
  AddNodeResponse,
  AddNodesResponse,
  ClusterOperationResponse,
  GetClusterStatusResponse,
  GetRuntimeStorageResponse,
  CleanupRuntimeStorageResponse,
  ValidateRuntimeStorageResponse,
  ListRuntimeStorageResponse,
  PreviewRuntimeStorageResponse,
  InspectCheckpointRuntimeStorageResponse,
  InspectIMAPRuntimeStorageResponse,
  PrecheckNodeResponse,
  RuntimeStorageDetails,
  RuntimeStorageCleanupResult,
  RuntimeStorageValidationResult,
  ApplyRuntimeStorageResult,
  RuntimeStorageListResult,
  RuntimeStoragePreviewResult,
  RuntimeStorageCheckpointInspectResult,
  RuntimeStorageCheckpointInspectJobConfig,
  RuntimeStorageIMAPInspectResult,
  StxJavaProxyLogPreviewResponse,
  StxJavaProxyLogPreviewResult,
  StxJavaProxyResponse,
  StxJavaProxyStatus,
  ClusterWebUIEndpoints,
  UpdateStxJavaProxyConfigRequest,
  K8sPodInfo,
  K8sProxyStatus,
  K8sAppTemplateRequest,
  K8sAppTemplateResponse,
  K8sAppPrecheckRequest,
  K8sAppPrecheckResult,
  K8sAppRunInfo,
  K8sAppEphemeralCleanupResult,
  ResetK8sAppConfigMapFileResult,
  K8sSessionWorkloadSpec,
  K8sSessionWorkloadSpecUpdate,
} from './types';

function isPlainRecord(value: unknown): value is Record<string, unknown> {
  return Boolean(value && typeof value === 'object' && !Array.isArray(value));
}

export function normalizeK8sConfigDefaultsPayload(
  raw: unknown,
): Record<string, string> {
  if (!isPlainRecord(raw)) {
    return {};
  }
  const source = isPlainRecord(raw['files']) ? raw['files'] : raw;
  const out: Record<string, string> = {};
  for (const [key, value] of Object.entries(source)) {
    if (typeof value === 'string') {
      out[key] = value;
    }
  }
  return out;
}

export class ClusterService extends BaseService {
  protected static readonly basePath = '/clusters';

  static async getClusters(
    params: ListClustersRequest,
  ): Promise<ClusterListData> {
    const response = await apiClient.get<ListClustersResponse>(this.basePath, {
      params: {
        current: params.current,
        size: params.size,
        name: params.name,
        status: params.status,
        deployment_mode: params.deployment_mode,
        scope: params.scope,
      },
    });

    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }

    return response.data.data;
  }

  static async getCluster(clusterId: number): Promise<ClusterInfo> {
    const response = await apiClient.get<GetClusterResponse>(
      `${this.basePath}/${clusterId}`,
    );

    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }

    return response.data.data;
  }

  static async createCluster(data: CreateClusterRequest): Promise<ClusterInfo> {
    const response = await apiClient.post<CreateClusterResponse>(
      this.basePath,
      data,
    );

    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }

    return response.data.data;
  }

  static async updateCluster(
    clusterId: number,
    data: UpdateClusterRequest,
  ): Promise<ClusterInfo> {
    const response = await apiClient.put<UpdateClusterResponse>(
      `${this.basePath}/${clusterId}`,
      data,
    );

    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }

    return response.data.data;
  }

  static async deleteCluster(
    clusterId: number,
    options?: {forceDelete?: boolean},
    idempotencyKey?: string,
    confirmationId?: string,
  ): Promise<void> {
    const params =
      options?.forceDelete === true ? {force_delete: '1'} : undefined;
    const executionHeaders = createWebExecutionHeaders('cluster-delete', {
      idempotencyKey,
      confirmationId,
    });
    try {
      await this.deleteWithConfig<null>(`/${clusterId}`, {
        params,
        headers: executionHeaders.headers,
      });
    } catch (error) {
      const data = (
        error as Error & {
          data?: {confirmation_required?: boolean; confirmation_id?: string};
        }
      ).data;
      if (
        !confirmationId &&
        data?.confirmation_required &&
        data.confirmation_id
      ) {
        await this.deleteCluster(
          clusterId,
          options,
          executionHeaders.idempotencyKey,
          data.confirmation_id,
        );
        return;
      }
      throw error;
    }
  }

  static async getNodes(clusterId: number): Promise<NodeInfo[]> {
    const response = await apiClient.get<GetNodesResponse>(
      `${this.basePath}/${clusterId}/nodes`,
    );

    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }

    return response.data.data;
  }

  static async addNode(
    clusterId: number,
    data: AddNodeRequest,
  ): Promise<NodeInfo> {
    const response = await apiClient.post<AddNodeResponse>(
      `${this.basePath}/${clusterId}/nodes`,
      data,
    );

    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }

    return response.data.data;
  }

  static async addNodes(
    clusterId: number,
    data: AddNodesRequest,
  ): Promise<NodeInfo[]> {
    const response = await apiClient.post<AddNodesResponse>(
      `${this.basePath}/${clusterId}/nodes/batch`,
      data,
    );

    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }

    return response.data.data;
  }

  static async updateNode(
    clusterId: number,
    nodeId: number,
    data: UpdateNodeRequest,
  ): Promise<NodeInfo> {
    const response = await apiClient.put<AddNodeResponse>(
      `${this.basePath}/${clusterId}/nodes/${nodeId}`,
      data,
    );

    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }

    return response.data.data;
  }

  static async removeNode(
    clusterId: number,
    nodeId: number,
    idempotencyKey?: string,
    confirmationId?: string,
  ): Promise<void> {
    const executionHeaders = createWebExecutionHeaders('cluster-node-remove', {
      idempotencyKey,
      confirmationId,
    });
    try {
      await this.deleteWithConfig<null>(`/${clusterId}/nodes/${nodeId}`, {
        headers: executionHeaders.headers,
      });
    } catch (error) {
      const data = (
        error as Error & {
          data?: {confirmation_required?: boolean; confirmation_id?: string};
        }
      ).data;
      if (
        !confirmationId &&
        data?.confirmation_required &&
        data.confirmation_id
      ) {
        await this.removeNode(
          clusterId,
          nodeId,
          executionHeaders.idempotencyKey,
          data.confirmation_id,
        );
        return;
      }
      throw error;
    }
  }

  static async precheckNode(
    clusterId: number,
    data: PrecheckRequest,
  ): Promise<PrecheckResult> {
    const response = await apiClient.post<PrecheckNodeResponse>(
      `${this.basePath}/${clusterId}/nodes/precheck`,
      data,
    );

    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }

    return response.data.data;
  }

  static async startCluster(clusterId: number): Promise<OperationResult> {
    const response = await apiClient.post<ClusterOperationResponse>(
      `${this.basePath}/${clusterId}/start`,
    );

    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }

    return response.data.data;
  }

  static async stopCluster(clusterId: number): Promise<OperationResult> {
    const response = await apiClient.post<ClusterOperationResponse>(
      `${this.basePath}/${clusterId}/stop`,
    );

    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }

    return response.data.data;
  }

  static async restartCluster(clusterId: number): Promise<OperationResult> {
    const response = await apiClient.post<ClusterOperationResponse>(
      `${this.basePath}/${clusterId}/restart`,
    );

    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }

    return response.data.data;
  }

  static async getClusterStatus(clusterId: number): Promise<ClusterStatusInfo> {
    const response = await apiClient.get<GetClusterStatusResponse>(
      `${this.basePath}/${clusterId}/status`,
    );

    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }

    return response.data.data;
  }

  static async getRuntimeStorage(
    clusterId: number,
  ): Promise<RuntimeStorageDetails> {
    const response = await apiClient.get<GetRuntimeStorageResponse>(
      `${this.basePath}/${clusterId}/runtime-storage`,
    );
    if (response.data.error_msg) {
      throw new Error(localizeBackendText(response.data.error_msg));
    }
    const data = response.data.data;
    return {
      ...data,
      checkpoint: data.checkpoint
        ? {
            ...data.checkpoint,
            warning: localizeBackendText(data.checkpoint.warning),
            nodes: Array.isArray(data.checkpoint.nodes)
              ? data.checkpoint.nodes.map((node) => ({
                  ...node,
                  message: localizeBackendText(node.message),
                }))
              : [],
          }
        : data.checkpoint,
      imap: data.imap
        ? {
            ...data.imap,
            warning: localizeBackendText(data.imap.warning),
            nodes: Array.isArray(data.imap.nodes)
              ? data.imap.nodes.map((node) => ({
                  ...node,
                  message: localizeBackendText(node.message),
                }))
              : [],
          }
        : data.imap,
    };
  }

  static async cleanupIMAPStorage(
    clusterId: number,
  ): Promise<RuntimeStorageCleanupResult> {
    const response = await apiClient.post<CleanupRuntimeStorageResponse>(
      `${this.basePath}/${clusterId}/runtime-storage/imap/cleanup`,
      {},
    );
    if (response.data.error_msg) {
      throw new Error(localizeBackendText(response.data.error_msg));
    }
    const data = response.data.data;
    return {
      ...data,
      message: localizeBackendText(data.message),
      nodes: Array.isArray(data.nodes)
        ? data.nodes.map((node) => ({
            ...node,
            message: localizeBackendText(node.message),
          }))
        : [],
    };
  }

  static async listRuntimeStorage(
    clusterId: number,
    kind: 'checkpoint' | 'imap',
    params?: {path?: string; recursive?: boolean; limit?: number},
  ): Promise<RuntimeStorageListResult> {
    const response = await apiClient.post<ListRuntimeStorageResponse>(
      `${this.basePath}/${clusterId}/runtime-storage/${kind}/list`,
      {
        path: params?.path,
        recursive: params?.recursive ?? false,
        limit: params?.limit ?? 200,
      },
    );
    if (response.data.error_msg) {
      throw new Error(localizeBackendText(response.data.error_msg));
    }
    const data = response.data.data;
    return {
      ...data,
      items: Array.isArray(data.items)
        ? data.items.map((item) => ({
            ...item,
            path: localizeBackendText(item.path),
            name: localizeBackendText(item.name),
          }))
        : [],
    };
  }

  static async previewRuntimeStorage(
    clusterId: number,
    kind: 'checkpoint' | 'imap',
    params: {path: string; max_bytes?: number},
  ): Promise<RuntimeStoragePreviewResult> {
    const response = await apiClient.post<PreviewRuntimeStorageResponse>(
      `${this.basePath}/${clusterId}/runtime-storage/${kind}/preview`,
      params,
    );
    if (response.data.error_msg) {
      throw new Error(localizeBackendText(response.data.error_msg));
    }
    return response.data.data;
  }

  static async inspectCheckpointRuntimeStorage(
    clusterId: number,
    params: {
      path: string;
      job_config?: RuntimeStorageCheckpointInspectJobConfig;
      source_connector?: string;
    },
  ): Promise<RuntimeStorageCheckpointInspectResult> {
    const response =
      await apiClient.post<InspectCheckpointRuntimeStorageResponse>(
        `${this.basePath}/${clusterId}/runtime-storage/checkpoint/inspect`,
        params,
      );
    if (response.data.error_msg) {
      throw new Error(localizeBackendText(response.data.error_msg));
    }
    return response.data.data;
  }

  static async inspectIMAPRuntimeStorage(
    clusterId: number,
    path: string,
  ): Promise<RuntimeStorageIMAPInspectResult> {
    const response = await apiClient.post<InspectIMAPRuntimeStorageResponse>(
      `${this.basePath}/${clusterId}/runtime-storage/imap/inspect`,
      {path},
    );
    if (response.data.error_msg) {
      throw new Error(localizeBackendText(response.data.error_msg));
    }
    return response.data.data;
  }

  static async validateRuntimeStorage(
    clusterId: number,
    kind: 'checkpoint' | 'imap',
  ): Promise<RuntimeStorageValidationResult> {
    const response = await apiClient.post<ValidateRuntimeStorageResponse>(
      `${this.basePath}/${clusterId}/runtime-storage/${kind}/validate`,
      {},
    );
    if (response.data.error_msg) {
      throw new Error(localizeBackendText(response.data.error_msg));
    }
    const data = response.data.data;
    return {
      ...data,
      warning: localizeBackendText(data.warning),
      hosts: Array.isArray(data.hosts)
        ? data.hosts.map((host) => ({
            ...host,
            message: localizeBackendText(host.message),
          }))
        : [],
    };
  }

  static async getWebUIEndpoints(clusterId: number): Promise<ClusterWebUIEndpoints> {
    const response = await apiClient.get<{error_msg: string; data: ClusterWebUIEndpoints}>(
      `${this.basePath}/${clusterId}/webui-endpoints`,
    );
    if (response.data.error_msg) {
      throw new Error(localizeBackendText(response.data.error_msg));
    }
    return response.data.data;
  }

  static async getStxJavaProxyStatus(
    clusterId: number,
  ): Promise<StxJavaProxyStatus> {
    const response = await apiClient.get<StxJavaProxyResponse>(
      `${this.basePath}/${clusterId}/stx-java-proxy/status`,
    );
    if (response.data.error_msg) {
      throw new Error(localizeBackendText(response.data.error_msg));
    }
    return {
      ...response.data.data,
      message: localizeBackendText(response.data.data.message),
    };
  }

  static async startStxJavaProxy(
    clusterId: number,
  ): Promise<StxJavaProxyStatus> {
    const response = await apiClient.post<StxJavaProxyResponse>(
      `${this.basePath}/${clusterId}/stx-java-proxy/start`,
      {},
    );
    if (response.data.error_msg) {
      throw new Error(localizeBackendText(response.data.error_msg));
    }
    return {
      ...response.data.data,
      message: localizeBackendText(response.data.data.message),
    };
  }

  static async stopStxJavaProxy(
    clusterId: number,
  ): Promise<StxJavaProxyStatus> {
    const response = await apiClient.post<StxJavaProxyResponse>(
      `${this.basePath}/${clusterId}/stx-java-proxy/stop`,
      {},
    );
    if (response.data.error_msg) {
      throw new Error(localizeBackendText(response.data.error_msg));
    }
    return {
      ...response.data.data,
      message: localizeBackendText(response.data.data.message),
    };
  }

  static async restartStxJavaProxy(
    clusterId: number,
  ): Promise<StxJavaProxyStatus> {
    const response = await apiClient.post<StxJavaProxyResponse>(
      `${this.basePath}/${clusterId}/stx-java-proxy/restart`,
      {},
    );
    if (response.data.error_msg) {
      throw new Error(localizeBackendText(response.data.error_msg));
    }
    return {
      ...response.data.data,
      message: localizeBackendText(response.data.data.message),
    };
  }

  static async updateStxJavaProxyConfig(
    clusterId: number,
    data: UpdateStxJavaProxyConfigRequest,
  ): Promise<StxJavaProxyStatus> {
    const response = await apiClient.put<StxJavaProxyResponse>(
      `${this.basePath}/${clusterId}/stx-java-proxy/config`,
      data,
    );
    if (response.data.error_msg) {
      throw new Error(localizeBackendText(response.data.error_msg));
    }
    return {
      ...response.data.data,
      message: localizeBackendText(response.data.data.message),
    };
  }

  static async previewStxJavaProxyServiceLog(
    clusterId: number,
    params?: {lines?: number},
  ): Promise<StxJavaProxyLogPreviewResult> {
    const response = await apiClient.get<StxJavaProxyLogPreviewResponse>(
      `${this.basePath}/${clusterId}/stx-java-proxy/logs`,
      {params},
    );
    if (response.data.error_msg) {
      throw new Error(localizeBackendText(response.data.error_msg));
    }
    return response.data.data;
  }

  static async getClustersSafe(params: ListClustersRequest): Promise<{
    success: boolean;
    data?: ClusterListData;
    error?: string;
  }> {
    try {
      const data = await this.getClusters(params);
      return {success: true, data};
    } catch (error) {
      const errorMessage =
        error instanceof Error ? error.message : '获取集群列表失败';
      return {
        success: false,
        data: {total: 0, clusters: []},
        error: errorMessage,
      };
    }
  }

  static async getClusterSafe(clusterId: number): Promise<{
    success: boolean;
    data?: ClusterInfo;
    error?: string;
  }> {
    try {
      const data = await this.getCluster(clusterId);
      return {success: true, data};
    } catch (error) {
      const errorMessage =
        error instanceof Error ? error.message : '获取集群详情失败';
      return {success: false, error: errorMessage};
    }
  }

  static async createClusterSafe(data: CreateClusterRequest): Promise<{
    success: boolean;
    data?: ClusterInfo;
    error?: string;
  }> {
    try {
      const result = await this.createCluster(data);
      return {success: true, data: result};
    } catch (error) {
      const errorMessage =
        error instanceof Error ? error.message : '创建集群失败';
      return {success: false, error: errorMessage};
    }
  }

  static async updateClusterSafe(
    clusterId: number,
    data: UpdateClusterRequest,
  ): Promise<{
    success: boolean;
    data?: ClusterInfo;
    error?: string;
  }> {
    try {
      const result = await this.updateCluster(clusterId, data);
      return {success: true, data: result};
    } catch (error) {
      const errorMessage =
        error instanceof Error ? error.message : '更新集群失败';
      return {success: false, error: errorMessage};
    }
  }

  static async deleteClusterSafe(
    clusterId: number,
    options?: {forceDelete?: boolean},
  ): Promise<{
    success: boolean;
    error?: string;
  }> {
    try {
      await this.deleteCluster(clusterId, options);
      return {success: true};
    } catch (error) {
      const errorMessage =
        error instanceof Error ? error.message : '删除集群失败';
      return {success: false, error: errorMessage};
    }
  }

  static async getNodesSafe(clusterId: number): Promise<{
    success: boolean;
    data?: NodeInfo[];
    error?: string;
  }> {
    try {
      const data = await this.getNodes(clusterId);
      return {success: true, data};
    } catch (error) {
      const errorMessage =
        error instanceof Error ? error.message : '获取节点列表失败';
      return {success: false, data: [], error: errorMessage};
    }
  }

  static async addNodeSafe(
    clusterId: number,
    data: AddNodeRequest,
  ): Promise<{
    success: boolean;
    data?: NodeInfo;
    error?: string;
  }> {
    try {
      const result = await this.addNode(clusterId, data);
      return {success: true, data: result};
    } catch (error) {
      const errorMessage =
        error instanceof Error ? error.message : '添加节点失败';
      return {success: false, error: errorMessage};
    }
  }

  static async addNodesSafe(
    clusterId: number,
    data: AddNodesRequest,
  ): Promise<{
    success: boolean;
    data?: NodeInfo[];
    error?: string;
  }> {
    try {
      const result = await this.addNodes(clusterId, data);
      return {success: true, data: result};
    } catch (error) {
      const errorMessage =
        error instanceof Error ? error.message : '批量添加节点失败';
      return {success: false, error: errorMessage};
    }
  }

  static async updateNodeSafe(
    clusterId: number,
    nodeId: number,
    data: UpdateNodeRequest,
  ): Promise<{
    success: boolean;
    data?: NodeInfo;
    error?: string;
  }> {
    try {
      const result = await this.updateNode(clusterId, nodeId, data);
      return {success: true, data: result};
    } catch (error) {
      const errorMessage =
        error instanceof Error ? error.message : '更新节点失败';
      return {success: false, error: errorMessage};
    }
  }

  static async removeNodeSafe(
    clusterId: number,
    nodeId: number,
  ): Promise<{
    success: boolean;
    error?: string;
  }> {
    try {
      await this.removeNode(clusterId, nodeId);
      return {success: true};
    } catch (error) {
      const errorMessage =
        error instanceof Error ? error.message : '移除节点失败';
      return {success: false, error: errorMessage};
    }
  }

  static async precheckNodeSafe(
    clusterId: number,
    data: PrecheckRequest,
  ): Promise<{
    success: boolean;
    data?: PrecheckResult;
    error?: string;
  }> {
    try {
      const result = await this.precheckNode(clusterId, data);
      return {success: true, data: result};
    } catch (error) {
      const errorMessage =
        error instanceof Error ? error.message : '节点预检查失败';
      return {success: false, error: errorMessage};
    }
  }

  static async startClusterSafe(clusterId: number): Promise<{
    success: boolean;
    data?: OperationResult;
    error?: string;
  }> {
    try {
      const data = await this.startCluster(clusterId);
      if (!data.success) {
        return {success: false, data, error: data.message || '启动集群失败'};
      }
      return {success: true, data};
    } catch (error) {
      const errorMessage =
        error instanceof Error ? error.message : '启动集群失败';
      return {success: false, error: errorMessage};
    }
  }

  static async stopClusterSafe(clusterId: number): Promise<{
    success: boolean;
    data?: OperationResult;
    error?: string;
  }> {
    try {
      const data = await this.stopCluster(clusterId);
      if (!data.success) {
        return {success: false, data, error: data.message || '停止集群失败'};
      }
      return {success: true, data};
    } catch (error) {
      const errorMessage =
        error instanceof Error ? error.message : '停止集群失败';
      return {success: false, error: errorMessage};
    }
  }

  static async restartClusterSafe(clusterId: number): Promise<{
    success: boolean;
    data?: OperationResult;
    error?: string;
  }> {
    try {
      const data = await this.restartCluster(clusterId);
      if (!data.success) {
        return {success: false, data, error: data.message || '重启集群失败'};
      }
      return {success: true, data};
    } catch (error) {
      const errorMessage =
        error instanceof Error ? error.message : '重启集群失败';
      return {success: false, error: errorMessage};
    }
  }

  static async getClusterStatusSafe(clusterId: number): Promise<{
    success: boolean;
    data?: ClusterStatusInfo;
    error?: string;
  }> {
    try {
      const data = await this.getClusterStatus(clusterId);
      return {success: true, data};
    } catch (error) {
      const errorMessage =
        error instanceof Error ? error.message : '获取集群状态失败';
      return {success: false, error: errorMessage};
    }
  }

  static async getRuntimeStorageSafe(clusterId: number): Promise<{
    success: boolean;
    data?: RuntimeStorageDetails;
    error?: string;
  }> {
    try {
      const data = await this.getRuntimeStorage(clusterId);
      return {success: true, data};
    } catch (error) {
      const errorMessage =
        error instanceof Error ? error.message : '获取运行时存储详情失败';
      return {success: false, error: errorMessage};
    }
  }

  static async cleanupIMAPStorageSafe(clusterId: number): Promise<{
    success: boolean;
    data?: RuntimeStorageCleanupResult;
    error?: string;
  }> {
    try {
      const data = await this.cleanupIMAPStorage(clusterId);
      return {success: true, data};
    } catch (error) {
      const errorMessage =
        error instanceof Error ? error.message : '清理 IMAP 失败';
      return {success: false, error: errorMessage};
    }
  }

  static async listRuntimeStorageSafe(
    clusterId: number,
    kind: 'checkpoint' | 'imap',
    params?: {path?: string; recursive?: boolean; limit?: number},
  ): Promise<{
    success: boolean;
    data?: RuntimeStorageListResult;
    error?: string;
  }> {
    try {
      const data = await this.listRuntimeStorage(clusterId, kind, params);
      return {success: true, data};
    } catch (error) {
      const errorMessage =
        error instanceof Error ? error.message : '获取运行时存储文件列表失败';
      return {success: false, error: errorMessage};
    }
  }

  static async previewRuntimeStorageSafe(
    clusterId: number,
    kind: 'checkpoint' | 'imap',
    params: {path: string; max_bytes?: number},
  ): Promise<{
    success: boolean;
    data?: RuntimeStoragePreviewResult;
    error?: string;
  }> {
    try {
      const data = await this.previewRuntimeStorage(clusterId, kind, params);
      return {success: true, data};
    } catch (error) {
      const errorMessage =
        error instanceof Error ? error.message : '运行时存储预览失败';
      return {success: false, error: errorMessage};
    }
  }

  static async inspectCheckpointRuntimeStorageSafe(
    clusterId: number,
    params: {
      path: string;
      job_config?: RuntimeStorageCheckpointInspectJobConfig;
      source_connector?: string;
    },
  ): Promise<{
    success: boolean;
    data?: RuntimeStorageCheckpointInspectResult;
    error?: string;
  }> {
    try {
      const data = await this.inspectCheckpointRuntimeStorage(
        clusterId,
        params,
      );
      return {success: true, data};
    } catch (error) {
      const errorMessage =
        error instanceof Error ? error.message : 'Checkpoint 反序列化失败';
      return {success: false, error: errorMessage};
    }
  }

  static async inspectIMAPRuntimeStorageSafe(
    clusterId: number,
    path: string,
  ): Promise<{
    success: boolean;
    data?: RuntimeStorageIMAPInspectResult;
    error?: string;
  }> {
    try {
      const data = await this.inspectIMAPRuntimeStorage(clusterId, path);
      return {success: true, data};
    } catch (error) {
      const errorMessage =
        error instanceof Error ? error.message : 'IMAP WAL 解析失败';
      return {success: false, error: errorMessage};
    }
  }

  static async validateRuntimeStorageSafe(
    clusterId: number,
    kind: 'checkpoint' | 'imap',
  ): Promise<{
    success: boolean;
    data?: RuntimeStorageValidationResult;
    error?: string;
  }> {
    try {
      const data = await this.validateRuntimeStorage(clusterId, kind);
      return {success: true, data};
    } catch (error) {
      const errorMessage =
        error instanceof Error ? error.message : '运行时存储连通性校验失败';
      return {success: false, error: errorMessage};
    }
  }

  static async applyRuntimeStorageSafe(
    clusterId: number,
    kind: 'checkpoint' | 'imap',
    request: {
      enabled: boolean;
      storage_type: string;
      namespace?: string;
      endpoint?: string;
      bucket?: string;
      access_key?: string;
      secret_key?: string;
      hdfs_namenode_host?: string;
      hdfs_namenode_port?: number;
      hdfs_ha_enabled?: boolean;
      hdfs_name_services?: string;
      hdfs_ha_namenodes?: string;
      hdfs_namenode_rpc_address_1?: string;
      hdfs_namenode_rpc_address_2?: string;
      hdfs_failover_proxy_provider?: string;
      kerberos_principal?: string;
      kerberos_keytab_file_path?: string;
      hdfs_site_path?: string;
      disable_cache?: boolean;
      s3_credentials_provider?: string;
      s3_path_style_access?: boolean;
      s3_ssl_enabled?: boolean;
    },
  ): Promise<{success: boolean; data?: ApplyRuntimeStorageResult; error?: string}> {
    try {
      const response = await apiClient.post<{
        error_msg: string;
        data: ApplyRuntimeStorageResult;
      }>(`${this.basePath}/${clusterId}/runtime-storage/${kind}/apply`, request);
      if (response.data.error_msg) {
        throw new Error(localizeBackendText(response.data.error_msg));
      }
      return {success: true, data: response.data.data};
    } catch (error) {
      const errorMessage = error instanceof Error ? error.message : '保存运行时存储失败';
      return {success: false, error: errorMessage};
    }
  }

  static async switchJobLogMode(
    clusterId: number,
    mode: 'per_job' | 'mixed'
  ): Promise<{
    saved: boolean;
    restart_required: boolean;
    mode: 'per_job' | 'mixed';
    message: string;
    config_version?: number;
  }> {
    const response = await apiClient.post<{
      error_msg?: string;
      data: {
        saved: boolean;
        restart_required: boolean;
        mode: 'per_job' | 'mixed';
        message: string;
        config_version?: number;
      };
    }>(`${this.basePath}/${clusterId}/log-mode`, { mode });

    if (response.data.error_msg) {
      throw new Error(localizeBackendText(response.data.error_msg));
    }

    return response.data.data;
  }

  static async switchJobLogModeSafe(
    clusterId: number,
    mode: 'per_job' | 'mixed'
  ): Promise<{
    success: boolean;
    data?: {
      saved: boolean;
      restart_required: boolean;
      mode: 'per_job' | 'mixed';
      message: string;
      config_version?: number;
    };
    error?: string;
  }> {
    try {
      const data = await this.switchJobLogMode(clusterId, mode);
      return { success: true, data };
    } catch (error) {
      return {
        success: false,
        error: error instanceof Error ? error.message : '切换日志模式失败',
      };
    }
  }

  static async getStxJavaProxyStatusSafe(clusterId: number): Promise<{
    success: boolean;
    data?: StxJavaProxyStatus;
    error?: string;
  }> {
    try {
      const data = await this.getStxJavaProxyStatus(clusterId);
      return {success: true, data};
    } catch (error) {
      const errorMessage =
        error instanceof Error ? error.message : '获取 stx-java-proxy 状态失败';
      return {success: false, error: errorMessage};
    }
  }

  static async startStxJavaProxySafe(clusterId: number): Promise<{
    success: boolean;
    data?: StxJavaProxyStatus;
    error?: string;
  }> {
    try {
      const data = await this.startStxJavaProxy(clusterId);
      return {success: true, data};
    } catch (error) {
      const errorMessage =
        error instanceof Error ? error.message : '启动 stx-java-proxy 失败';
      return {success: false, error: errorMessage};
    }
  }

  static async stopStxJavaProxySafe(clusterId: number): Promise<{
    success: boolean;
    data?: StxJavaProxyStatus;
    error?: string;
  }> {
    try {
      const data = await this.stopStxJavaProxy(clusterId);
      return {success: true, data};
    } catch (error) {
      const errorMessage =
        error instanceof Error ? error.message : '停止 stx-java-proxy 失败';
      return {success: false, error: errorMessage};
    }
  }

  static async restartStxJavaProxySafe(clusterId: number): Promise<{
    success: boolean;
    data?: StxJavaProxyStatus;
    error?: string;
  }> {
    try {
      const data = await this.restartStxJavaProxy(clusterId);
      return {success: true, data};
    } catch (error) {
      const errorMessage =
        error instanceof Error ? error.message : '重启 stx-java-proxy 失败';
      return {success: false, error: errorMessage};
    }
  }

  static async updateStxJavaProxyConfigSafe(
    clusterId: number,
    request: UpdateStxJavaProxyConfigRequest,
  ): Promise<{
    success: boolean;
    data?: StxJavaProxyStatus;
    error?: string;
  }> {
    try {
      const data = await this.updateStxJavaProxyConfig(clusterId, request);
      return {success: true, data};
    } catch (error) {
      const errorMessage =
        error instanceof Error ? error.message : '更新 stx-java-proxy 配置失败';
      return {success: false, error: errorMessage};
    }
  }

  static async previewStxJavaProxyServiceLogSafe(
    clusterId: number,
    params?: {lines?: number},
  ): Promise<{
    success: boolean;
    data?: StxJavaProxyLogPreviewResult;
    error?: string;
  }> {
    try {
      const data = await this.previewStxJavaProxyServiceLog(clusterId, params);
      return {success: true, data};
    } catch (error) {
      const errorMessage =
        error instanceof Error ? error.message : '查看 stx-java-proxy 日志失败';
      return {success: false, error: errorMessage};
    }
  }

  static async startNode(
    clusterId: number,
    nodeId: number,
  ): Promise<OperationResult> {
    const response = await apiClient.post<ClusterOperationResponse>(
      `${this.basePath}/${clusterId}/nodes/${nodeId}/start`,
    );
    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }
    return response.data.data;
  }

  static async stopNode(
    clusterId: number,
    nodeId: number,
  ): Promise<OperationResult> {
    const response = await apiClient.post<ClusterOperationResponse>(
      `${this.basePath}/${clusterId}/nodes/${nodeId}/stop`,
    );
    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }
    return response.data.data;
  }

  static async restartNode(
    clusterId: number,
    nodeId: number,
  ): Promise<OperationResult> {
    const response = await apiClient.post<ClusterOperationResponse>(
      `${this.basePath}/${clusterId}/nodes/${nodeId}/restart`,
    );
    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }
    return response.data.data;
  }

  static async getNodeJavaRuntime(
    clusterId: number,
    nodeId: number,
  ): Promise<{
    node_id: number;
    host_id: number;
    configured_java_home: string;
    status: string;
    message: string;
    java_home: string;
    java_bin: string;
    source: string;
    version: number;
    version_string?: string;
  }> {
    const response = await apiClient.get<{
      error_msg: string;
      data: {
        node_id: number;
        host_id: number;
        configured_java_home: string;
        status: string;
        message: string;
        java_home: string;
        java_bin: string;
        source: string;
        version: number;
        version_string?: string;
      };
    }>(`${this.basePath}/${clusterId}/nodes/${nodeId}/java-runtime`);
    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }
    return response.data.data;
  }

  static async getNodeLogs(
    clusterId: number,
    nodeId: number,
    params?: {lines?: number; mode?: string; filter?: string; date?: string},
  ): Promise<{logs: string}> {
    const response = await apiClient.get<{
      error_msg: string;
      data: {logs: string};
    }>(`${this.basePath}/${clusterId}/nodes/${nodeId}/logs`, {params});
    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }
    return response.data.data;
  }

  static async startNodeSafe(
    clusterId: number,
    nodeId: number,
  ): Promise<{
    success: boolean;
    data?: OperationResult;
    error?: string;
  }> {
    try {
      const data = await this.startNode(clusterId, nodeId);
      if (!data.success) {
        return {success: false, data, error: data.message || '启动节点失败'};
      }
      return {success: true, data};
    } catch (error) {
      const errorMessage =
        error instanceof Error ? error.message : '启动节点失败';
      return {success: false, error: errorMessage};
    }
  }

  static async stopNodeSafe(
    clusterId: number,
    nodeId: number,
  ): Promise<{
    success: boolean;
    data?: OperationResult;
    error?: string;
  }> {
    try {
      const data = await this.stopNode(clusterId, nodeId);
      if (!data.success) {
        return {success: false, data, error: data.message || '停止节点失败'};
      }
      return {success: true, data};
    } catch (error) {
      const errorMessage =
        error instanceof Error ? error.message : '停止节点失败';
      return {success: false, error: errorMessage};
    }
  }

  static async restartNodeSafe(
    clusterId: number,
    nodeId: number,
  ): Promise<{
    success: boolean;
    data?: OperationResult;
    error?: string;
  }> {
    try {
      const data = await this.restartNode(clusterId, nodeId);
      if (!data.success) {
        return {success: false, data, error: data.message || '重启节点失败'};
      }
      return {success: true, data};
    } catch (error) {
      const errorMessage =
        error instanceof Error ? error.message : '重启节点失败';
      return {success: false, error: errorMessage};
    }
  }

  static async getNodeLogsSafe(
    clusterId: number,
    nodeId: number,
    params?: {lines?: number; mode?: string; filter?: string; date?: string},
  ): Promise<{
    success: boolean;
    data?: {logs: string};
    error?: string;
  }> {
    try {
      const data = await this.getNodeLogs(clusterId, nodeId, params);
      return {success: true, data};
    } catch (error) {
      const errorMessage =
        error instanceof Error ? error.message : '获取节点日志失败';
      return {success: false, error: errorMessage};
    }
  }

  static async createKubernetesCluster(data: Record<string, unknown>): Promise<unknown> {
    const response = await apiClient.post<{error_msg: string; data: unknown}>(
      `${this.basePath}/kubernetes`,
      data,
    );
    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }
    return response.data.data;
  }

  static async scaleK8s(clusterId: number, component: string, replicas: number): Promise<void> {
    const response = await apiClient.post<{error_msg: string}>(
      `${this.basePath}/${clusterId}/k8s/scale`,
      {component, replicas},
    );
    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }
  }

  static async rolloutRestartK8s(clusterId: number, component: string): Promise<void> {
    const response = await apiClient.post<{error_msg: string}>(
      `${this.basePath}/${clusterId}/k8s/rollout-restart`,
      {component},
    );
    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }
  }

  static async upgradeK8sImage(clusterId: number, image: string, targetVersion?: string): Promise<void> {
    const response = await apiClient.post<{error_msg: string}>(
      `${this.basePath}/${clusterId}/k8s/upgrade-image`,
      {image, target_version: targetVersion || ''},
    );
    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }
  }

  static async getK8sWorkloadSpec(clusterId: number): Promise<K8sSessionWorkloadSpec> {
    const response = await apiClient.get<{error_msg: string; data: K8sSessionWorkloadSpec}>(
      `${this.basePath}/${clusterId}/k8s/workload-spec`,
    );
    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }
    return response.data.data;
  }

  static async getK8sWorkloadSpecSafe(
    clusterId: number,
  ): Promise<{success: boolean; data?: K8sSessionWorkloadSpec; error?: string}> {
    try {
      const data = await this.getK8sWorkloadSpec(clusterId);
      return {success: true, data};
    } catch (error) {
      return {
        success: false,
        error: error instanceof Error ? error.message : 'Failed to load workload spec',
      };
    }
  }

  static async updateK8sWorkloadSpec(
    clusterId: number,
    payload: K8sSessionWorkloadSpecUpdate,
  ): Promise<K8sSessionWorkloadSpec> {
    const response = await apiClient.put<{error_msg: string; data: K8sSessionWorkloadSpec}>(
      `${this.basePath}/${clusterId}/k8s/workload-spec`,
      payload,
    );
    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }
    return response.data.data;
  }

  static async updateK8sWorkloadSpecSafe(
    clusterId: number,
    payload: K8sSessionWorkloadSpecUpdate,
  ): Promise<{success: boolean; data?: K8sSessionWorkloadSpec; error?: string}> {
    try {
      const data = await this.updateK8sWorkloadSpec(clusterId, payload);
      return {success: true, data};
    } catch (error) {
      return {
        success: false,
        error: error instanceof Error ? error.message : 'Failed to update workload spec',
      };
    }
  }

  static async getK8sPods(clusterId: number): Promise<K8sPodInfo[]> {
    const response = await apiClient.get<{error_msg: string; data: K8sPodInfo[]}>(
      `${this.basePath}/${clusterId}/k8s/pods`,
    );
    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }
    return response.data.data || [];
  }

  static async deleteK8sPod(clusterId: number, podName: string): Promise<void> {
    const response = await apiClient.delete<{error_msg: string}>(
      `${this.basePath}/${clusterId}/k8s/pods/${encodeURIComponent(podName)}`,
    );
    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }
  }

  static async getK8sPodLogs(
    clusterId: number,
    podName: string,
    tailLines = 500,
    mode: 'tail' | 'head' = 'tail',
  ): Promise<string> {
    const response = await apiClient.get<{error_msg: string; data: {logs?: string}}>(
      `${this.basePath}/${clusterId}/k8s/pods/${encodeURIComponent(podName)}/logs`,
      {params: {tail_lines: tailLines, ...(mode === 'head' ? {mode: 'head'} : {})}},
    );
    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }
    return response.data.data?.logs || '';
  }

  static async downloadK8sPodLogs(clusterId: number, podName: string): Promise<string> {
    const safePod = podName.trim().replace(/[^a-zA-Z0-9._-]/g, '_') || 'pod';
    return downloadBlobFromEndpoint(
      `${this.basePath}/${clusterId}/k8s/pods/${encodeURIComponent(podName)}/logs/download`,
      `stx-cluster-${clusterId}-${safePod}.log`,
    );
  }

  static async downloadNodeLogs(
    clusterId: number,
    nodeId: number,
    params?: {
      lines?: number;
      mode?: string;
      filter?: string;
      date?: string;
    },
  ): Promise<string> {
    const query: Record<string, string | number> = {};
    if (params?.lines && params.lines > 0) {
      query.lines = params.lines;
    }
    if (params?.mode?.trim()) {
      query.mode = params.mode.trim();
    }
    if (params?.filter?.trim()) {
      query.filter = params.filter.trim();
    }
    if (params?.date?.trim()) {
      query.date = params.date.trim();
    }
    return downloadBlobFromEndpoint(
      `${this.basePath}/${clusterId}/nodes/${nodeId}/logs/download`,
      `stx-cluster-${clusterId}-node-${nodeId}.log`,
      query,
    );
  }

  static async getK8sConfigMap(clusterId: number): Promise<Record<string, string>> {
    const response = await apiClient.get<{error_msg: string; data: Record<string, string>}>(
      `${this.basePath}/${clusterId}/k8s/configmap`,
    );
    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }
    return response.data.data || {};
  }

  static async updateK8sConfigMapFile(clusterId: number, fileName: string, content: string, restart: boolean): Promise<void> {
    const response = await apiClient.put<{error_msg: string}>(
      `${this.basePath}/${clusterId}/k8s/configmap/${encodeURIComponent(fileName)}`,
      {content, restart},
    );
    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }
  }

  static async resetK8sAppConfigMapFile(
    clusterId: number,
    fileName: string,
  ): Promise<ResetK8sAppConfigMapFileResult> {
    const response = await apiClient.post<{
      error_msg: string;
      data: ResetK8sAppConfigMapFileResult;
    }>(`${this.basePath}/${clusterId}/k8s/configmap/reset`, {
      file_name: fileName,
    });
    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }
    const payload = response.data.data;
    return {
      cluster_id: payload?.cluster_id ?? clusterId,
      file_name: payload?.file_name ?? fileName,
      mode: payload?.mode ?? 'image_default',
      configmap_name: payload?.configmap_name ?? '',
      files: Array.isArray(payload?.files) ? payload.files : [],
    };
  }

  static async retryK8sJavaProxy(clusterId: number): Promise<K8sProxyStatus> {
    const response = await apiClient.post<{error_msg: string; data: K8sProxyStatus}>(
      `${this.basePath}/${clusterId}/k8s/java-proxy/retry`,
      {},
    );
    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }
    return response.data.data;
  }

  static async createK8sApplicationTemplate(
    data: K8sAppTemplateRequest,
  ): Promise<K8sAppTemplateResponse> {
    const response = await apiClient.post<{
      error_msg: string;
      data: K8sAppTemplateResponse;
    }>(`${this.basePath}/kubernetes/application-templates`, data);
    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }
    return response.data.data;
  }

  static async updateK8sApplicationTemplate(
    clusterId: number,
    data: K8sAppTemplateRequest,
  ): Promise<K8sAppTemplateResponse> {
    const response = await apiClient.put<{
      error_msg: string;
      data: K8sAppTemplateResponse;
    }>(`${this.basePath}/${clusterId}/k8s/application-template`, data);
    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }
    return response.data.data;
  }

  static async k8sApplicationPrecheck(
    data: K8sAppPrecheckRequest,
  ): Promise<K8sAppPrecheckResult> {
    const response = await apiClient.post<{
      error_msg: string;
      data: K8sAppPrecheckResult;
    }>(`${this.basePath}/k8s/application-precheck`, data);
    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }
    return response.data.data;
  }

  static async getK8sConfigDefaults(
    clusterId: number,
  ): Promise<Record<string, string>> {
    const response = await apiClient.get<{
      error_msg: string;
      data:
        | {files?: Record<string, string> | null}
        | Record<string, string>
        | null;
    }>(`${this.basePath}/${clusterId}/k8s/config-defaults`);
    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }
    return normalizeK8sConfigDefaultsPayload(response.data.data);
  }

  static async listK8sApplications(clusterId: number): Promise<K8sAppRunInfo[]> {
    const response = await apiClient.get<{
      error_msg?: string;
      data: K8sAppRunInfo[] | {items?: K8sAppRunInfo[] | null} | null;
    }>(`${this.basePath}/${clusterId}/k8s/applications`);
    if (response.data?.error_msg) {
      throw new Error(response.data.error_msg);
    }
    const payload = response.data?.data;
    const rawItems = Array.isArray(payload)
      ? payload
      : Array.isArray(payload?.items)
        ? payload.items
        : [];
    return rawItems.filter(
      (item): item is K8sAppRunInfo => Boolean(item && typeof item === 'object'),
    );
  }

  static async cleanupEphemeralAppClusters(params?: {
    cluster_id?: number;
    older_than_hours?: number;
  }): Promise<K8sAppEphemeralCleanupResult> {
    const response = await apiClient.post<{
      error_msg: string;
      data: K8sAppEphemeralCleanupResult;
    }>(`${this.basePath}/k8s/ephemeral/cleanup`, params || {});
    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }
    return response.data.data;
  }

}
