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
import {createWebExecutionHeaders} from '../core/execution-headers';
import {
  AgentEndpointStatus,
  GetAgentEndpointResponse,
  HostInfo,
  HostListData,
  CreateHostRequest,
  UpdateAgentEndpointRequest,
  UpdateAgentEndpointResponse,
  UpdateHostRequest,
  ListHostsRequest,
  ListHostsResponse,
  CreateHostResponse,
  GetHostResponse,
  UpdateHostResponse,
  K8sDraftTestRequest,
  K8sKubeconfigInspectResult,
  K8sNamespaceObjectKind,
  K8sNodeSchedulingCatalog,
  K8sTestConnectionResult,
  GetInstallCommandResponse,
  InstallCommandData,
  LocalClusterInfo,
} from './types';

export class HostService extends BaseService {
  protected static readonly basePath = '/hosts';

  static async getHosts(params: ListHostsRequest): Promise<HostListData> {
    const response = await apiClient.get<ListHostsResponse>(this.basePath, {
      params: {
        current: params.current,
        size: params.size,
        name: params.name,
        host_type: params.host_type,
        environment: params.environment,
        ip_address: params.ip_address,
        status: params.status,
        agent_status: params.agent_status,
        is_online: params.is_online,
      },
    });

    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }

    return response.data.data;
  }

  static async getHost(hostId: number): Promise<HostInfo> {
    const response = await apiClient.get<GetHostResponse>(
      `${this.basePath}/${hostId}`,
    );

    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }

    return response.data.data;
  }

  static async createHost(data: CreateHostRequest): Promise<HostInfo> {
    const response = await apiClient.post<CreateHostResponse>(
      this.basePath,
      data,
    );

    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }

    return response.data.data;
  }

  static async updateHost(
    hostId: number,
    data: UpdateHostRequest,
  ): Promise<HostInfo> {
    const response = await apiClient.put<UpdateHostResponse>(
      `${this.basePath}/${hostId}`,
      data,
    );

    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }

    return response.data.data;
  }

  static async deleteHost(
    hostId: number,
    idempotencyKey?: string,
    confirmationId?: string,
  ): Promise<void> {
    const executionHeaders = createWebExecutionHeaders('host-delete', {
      idempotencyKey,
      confirmationId,
    });
    try {
      await this.deleteWithConfig<null>(`/${hostId}`, {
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
        await this.deleteHost(
          hostId,
          executionHeaders.idempotencyKey,
          data.confirmation_id,
        );
        return;
      }
      throw error;
    }
  }

  static async getInstallCommand(hostId: number): Promise<InstallCommandData> {
    const response = await apiClient.get<GetInstallCommandResponse>(
      `${this.basePath}/${hostId}/install-command`,
    );

    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }

    return response.data.data;
  }

  static async getAgentEndpoint(): Promise<AgentEndpointStatus> {
    const response = await apiClient.get<GetAgentEndpointResponse>(
      `${this.basePath}/agent-endpoint`,
    );
    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }
    return response.data.data;
  }

  static async updateAgentEndpoint(
    data: UpdateAgentEndpointRequest,
  ): Promise<AgentEndpointStatus> {
    const executionHeaders = createWebExecutionHeaders(
      'host.agent-endpoint.update',
    );
    const response = await apiClient.put<UpdateAgentEndpointResponse>(
      `${this.basePath}/agent-endpoint`,
      data,
      {headers: executionHeaders.headers},
    );
    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }
    return response.data.data;
  }

  static async updateAgentEndpointSafe(
    data: UpdateAgentEndpointRequest,
  ): Promise<{
    success: boolean;
    data?: AgentEndpointStatus;
    error?: string;
  }> {
    try {
      const result = await this.updateAgentEndpoint(data);
      return {success: true, data: result};
    } catch (error) {
      const errorMessage =
        error instanceof Error ? error.message : '更新 Agent 接入地址失败';
      return {success: false, error: errorMessage};
    }
  }

  static async getHostsSafe(params: ListHostsRequest): Promise<{
    success: boolean;
    data?: HostListData;
    error?: string;
  }> {
    try {
      const data = await this.getHosts(params);
      return {success: true, data};
    } catch (error) {
      const errorMessage =
        error instanceof Error ? error.message : '获取主机列表失败';
      return {
        success: false,
        data: {total: 0, hosts: []},
        error: errorMessage,
      };
    }
  }

  static async getAllHostsByTypeSafe(hostType: string): Promise<{
    success: boolean;
    hosts: HostInfo[];
    error?: string;
  }> {
    const pageSize = 100;
    const all: HostInfo[] = [];
    for (let page = 1; page <= 50; page++) {
      const res = await this.getHostsSafe({
        current: page,
        size: pageSize,
        host_type: hostType,
      } as ListHostsRequest);
      if (!res.success) {
        return {success: false, hosts: all, error: res.error};
      }
      const items = res.data?.hosts || [];
      all.push(...items);
      if (items.length < pageSize) {
        break;
      }
    }
    return {success: true, hosts: all};
  }

  static async getHostSafe(hostId: number): Promise<{
    success: boolean;
    data?: HostInfo;
    error?: string;
  }> {
    try {
      const data = await this.getHost(hostId);
      return {success: true, data};
    } catch (error) {
      const errorMessage =
        error instanceof Error ? error.message : '获取主机详情失败';
      return {success: false, error: errorMessage};
    }
  }

  static async createHostSafe(data: CreateHostRequest): Promise<{
    success: boolean;
    data?: HostInfo;
    error?: string;
  }> {
    try {
      const result = await this.createHost(data);
      return {success: true, data: result};
    } catch (error) {
      const errorMessage =
        error instanceof Error ? error.message : '创建主机失败';
      return {success: false, error: errorMessage};
    }
  }

  static async updateHostSafe(
    hostId: number,
    data: UpdateHostRequest,
  ): Promise<{
    success: boolean;
    data?: HostInfo;
    error?: string;
  }> {
    try {
      const result = await this.updateHost(hostId, data);
      return {success: true, data: result};
    } catch (error) {
      const errorMessage =
        error instanceof Error ? error.message : '更新主机失败';
      return {success: false, error: errorMessage};
    }
  }

  static async deleteHostSafe(hostId: number): Promise<{
    success: boolean;
    error?: string;
  }> {
    try {
      await this.deleteHost(hostId);
      return {success: true};
    } catch (error) {
      const errorMessage =
        error instanceof Error ? error.message : '删除主机失败';
      return {success: false, error: errorMessage};
    }
  }

  static async getInstallCommandSafe(hostId: number): Promise<{
    success: boolean;
    data?: InstallCommandData;
    error?: string;
  }> {
    try {
      const data = await this.getInstallCommand(hostId);
      return {success: true, data};
    } catch (error) {
      const errorMessage =
        error instanceof Error ? error.message : '获取安装命令失败';
      return {success: false, error: errorMessage};
    }
  }

  static async testK8sConnection(
    hostId: number,
    options?: {signal?: AbortSignal; timeoutMs?: number},
  ): Promise<K8sTestConnectionResult> {
    const response = await apiClient.post<{
      error_msg: string;
      data: K8sTestConnectionResult;
    }>(
      `${this.basePath}/${hostId}/test-connection`,
      {},
      {
        signal: options?.signal,
        timeout: options?.timeoutMs ?? 20000,
      },
    );
    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }
    return response.data.data;
  }

  static async testK8sDraftConnection(
    payload: K8sDraftTestRequest,
    options?: {signal?: AbortSignal; timeoutMs?: number},
  ): Promise<K8sTestConnectionResult> {
    const response = await apiClient.post<{
      error_msg: string;
      data: K8sTestConnectionResult;
    }>(`${this.basePath}/k8s/test-connection`, payload, {
      signal: options?.signal,
      timeout: options?.timeoutMs ?? 20000,
    });
    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }
    return response.data.data;
  }

  static async inspectK8sKubeconfig(
    kubeconfig: string,
    context?: string,
    signal?: AbortSignal,
  ): Promise<K8sKubeconfigInspectResult> {
    const response = await apiClient.post<{
      error_msg: string;
      data: K8sKubeconfigInspectResult;
    }>(`${this.basePath}/k8s/inspect-kubeconfig`, {kubeconfig, context}, {signal});
    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }
    return response.data.data;
  }

  static async listK8sNamespaces(
    hostId: number,
    options?: {signal?: AbortSignal},
  ): Promise<string[]> {
    const response = await apiClient.get<{error_msg: string; data: string[]}>(
      `${this.basePath}/${hostId}/k8s/namespaces`,
      options?.signal ? {signal: options.signal} : undefined,
    );
    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }
    return response.data.data || [];
  }

  static async listK8sNamespacesSafe(
    hostId: number,
    options?: {signal?: AbortSignal},
  ): Promise<string[]> {
    try {
      const list = await this.listK8sNamespaces(hostId, options);
      return Array.isArray(list) ? list : [];
    } catch {
      return [];
    }
  }

  static async listK8sNamespaceObjects(
    hostId: number,
    namespace: string,
    kind: K8sNamespaceObjectKind | (string & {}),
    extraParams?: Record<string, string>,
    options?: {signal?: AbortSignal},
  ): Promise<string[]> {
    const query = new URLSearchParams({kind, ...(extraParams || {})});
    const response = await apiClient.get<{error_msg: string; data: string[]}>(
      `${this.basePath}/${hostId}/k8s/namespaces/${encodeURIComponent(namespace)}/objects?${query.toString()}`,
      options?.signal ? {signal: options.signal} : undefined,
    );
    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }
    return response.data.data || [];
  }

  static async listK8sNamespaceObjectsSafe(
    hostId: number,
    namespace: string,
    kind: K8sNamespaceObjectKind | (string & {}),
    extraParams?: Record<string, string>,
    options?: {signal?: AbortSignal},
  ): Promise<string[]> {
    try {
      const list = await this.listK8sNamespaceObjects(
        hostId,
        namespace,
        kind,
        extraParams,
        options,
      );
      return Array.isArray(list) ? list : [];
    } catch {
      return [];
    }
  }

  static async getK8sNodeScheduling(
    hostId: number,
    options?: {signal?: AbortSignal},
  ): Promise<K8sNodeSchedulingCatalog> {
    const response = await apiClient.get<{
      error_msg: string;
      data?: K8sNodeSchedulingCatalog | null;
    }>(
      `${this.basePath}/${hostId}/k8s/node-scheduling`,
      options?.signal ? {signal: options.signal} : undefined,
    );
    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }
    const raw = response.data.data;
    return {
      available: Boolean(raw?.available),
      reason: raw?.reason,
      node_count: typeof raw?.node_count === 'number' ? raw.node_count : 0,
      labels: Array.isArray(raw?.labels) ? raw.labels : [],
      taints: Array.isArray(raw?.taints) ? raw.taints : [],
      nodes: Array.isArray(raw?.nodes)
        ? raw.nodes.map((node) => ({
            ...node,
            labels: node?.labels && typeof node.labels === 'object' ? node.labels : {},
            taints: Array.isArray(node?.taints) ? node.taints : [],
          }))
        : [],
    };
  }

  static async getK8sNodeSchedulingSafe(
    hostId: number,
    options?: {signal?: AbortSignal},
  ): Promise<K8sNodeSchedulingCatalog> {
    try {
      return await this.getK8sNodeScheduling(hostId, options);
    } catch {
      return {
        available: false,
        reason: 'error',
        node_count: 0,
        labels: [],
        taints: [],
        nodes: [],
      };
    }
  }

  static async getLocalCluster(
    options?: {signal?: AbortSignal},
  ): Promise<LocalClusterInfo> {
    const response = await apiClient.get<{
      error_msg: string;
      data: LocalClusterInfo;
    }>(
      `${this.basePath}/k8s/local`,
      options?.signal ? {signal: options.signal} : undefined,
    );
    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }
    return response.data.data;
  }

  static async getLocalClusterSafe(
    options?: {signal?: AbortSignal},
  ): Promise<LocalClusterInfo | null> {
    try {
      const info = await this.getLocalCluster(options);
      if (info && !Array.isArray(info.target_namespaces)) {
        info.target_namespaces = [];
      }
      return info;
    } catch {
      return null;
    }
  }

  static async registerLocalCluster(environment?: string): Promise<HostInfo> {
    const executionHeaders = createWebExecutionHeaders(
      'host.k8s-local-register',
    );
    const response = await apiClient.post<CreateHostResponse>(
      `${this.basePath}/k8s/local`,
      {environment},
      {headers: executionHeaders.headers},
    );
    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }
    return response.data.data;
  }

  static async registerLocalClusterSafe(environment?: string): Promise<{
    success: boolean;
    data?: HostInfo;
    error?: string;
  }> {
    try {
      const result = await this.registerLocalCluster(environment);
      return {success: true, data: result};
    } catch (error) {
      const errorMessage =
        error instanceof Error ? error.message : '接入本集群失败';
      return {success: false, error: errorMessage};
    }
  }

  static async discoverK8sClusters(
    hostId: number,
    namespace: string,
  ): Promise<unknown[]> {
    const response = await apiClient.get<{error_msg: string; data: unknown[]}>(
      `${this.basePath}/${hostId}/k8s/discover?namespace=${encodeURIComponent(namespace)}`,
    );
    if (response.data.error_msg) {
      throw new Error(response.data.error_msg);
    }
    return response.data.data || [];
  }
}
