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

export enum ConfigType {
  SEATUNNEL = 'seatunnel.yaml',
  HAZELCAST = 'hazelcast.yaml',
  HAZELCAST_CLIENT = 'hazelcast-client.yaml',
  JVM_OPTIONS = 'jvm_options',
  LOG4J2 = 'log4j2.properties',
  LOG4J2_CLIENT = 'log4j2_client.properties',
  SEATUNNEL_ENV = 'seatunnel-env.sh',
  HAZELCAST_MASTER = 'hazelcast-master.yaml',
  HAZELCAST_WORKER = 'hazelcast-worker.yaml',
  JVM_MASTER_OPTIONS = 'jvm_master_options',
  JVM_WORKER_OPTIONS = 'jvm_worker_options',
}

export const ConfigTypeNames: Record<ConfigType, string> = {
  [ConfigType.SEATUNNEL]: 'SeaTunnel 配置',
  [ConfigType.HAZELCAST]: 'Hazelcast 配置',
  [ConfigType.HAZELCAST_CLIENT]: 'Hazelcast Client 配置',
  [ConfigType.JVM_OPTIONS]: 'JVM 参数',
  [ConfigType.LOG4J2]: 'Log4j2 日志配置',
  [ConfigType.LOG4J2_CLIENT]: 'Log4j2 客户端配置',
  [ConfigType.SEATUNNEL_ENV]: 'SeaTunnel 环境变量 (seatunnel-env.sh)',
  [ConfigType.HAZELCAST_MASTER]: 'Hazelcast Master 配置',
  [ConfigType.HAZELCAST_WORKER]: 'Hazelcast Worker 配置',
  [ConfigType.JVM_MASTER_OPTIONS]: 'JVM Master 参数',
  [ConfigType.JVM_WORKER_OPTIONS]: 'JVM Worker 参数',
};

export const HybridConfigTypes: ConfigType[] = [
  ConfigType.SEATUNNEL,
  ConfigType.HAZELCAST,
  ConfigType.HAZELCAST_CLIENT,
  ConfigType.JVM_OPTIONS,
  ConfigType.LOG4J2,
  ConfigType.SEATUNNEL_ENV,
];

export const SeparatedConfigTypes: ConfigType[] = [
  ConfigType.SEATUNNEL,
  ConfigType.HAZELCAST_MASTER,
  ConfigType.HAZELCAST_WORKER,
  ConfigType.HAZELCAST_CLIENT,
  ConfigType.JVM_MASTER_OPTIONS,
  ConfigType.JVM_WORKER_OPTIONS,
  ConfigType.LOG4J2,
  ConfigType.SEATUNNEL_ENV,
];

export function getConfigTypesForMode(deploymentMode: string): ConfigType[] {
  return deploymentMode === 'separated' ? SeparatedConfigTypes : HybridConfigTypes;
}

export interface ConfigInfo {
  id: number;
  cluster_id: number;
  host_id: number | null;
  host_name?: string;
  host_ip?: string;
  config_type: ConfigType;
  file_path: string;
  content: string;
  version: number;
  is_template: boolean;
  match_template: boolean;
  updated_at: string;
  updated_by: number;
  push_error?: string;
  sync_status?: ConfigSyncStatus;
  sync_error?: string;
  pending_content?: string;
  pending_since?: string;
}

export type ConfigSyncStatus = 'synced' | 'pending_push';

export interface ConfigVersionInfo {
  id: number;
  config_id: number;
  version: number;
  content: string;
  comment: string;
  created_by: number;
  created_at: string;
}

export interface UpdateConfigRequest {
  content: string;
  comment?: string;
}

export interface RollbackConfigRequest {
  version: number;
  comment?: string;
}

export interface PromoteConfigRequest {
  comment?: string;
}

export interface SyncConfigRequest {
  comment?: string;
}

export interface NormalizeConfigRequest {
  config_type: ConfigType;
  content: string;
}

export interface BackendResponse<T = unknown> {
  error?: string;
  data?: T;
  message?: string;
}

export interface ApiResponse<T> {
  error_msg: string;
  data: T;
}

export type GetClusterConfigsResponse = ApiResponse<ConfigInfo[]>;

export type GetConfigResponse = ApiResponse<ConfigInfo>;

export type UpdateConfigResponse = ApiResponse<ConfigInfo>;

export type GetConfigVersionsResponse = ApiResponse<ConfigVersionInfo[]>;

export type RollbackConfigResponse = ApiResponse<ConfigInfo>;

export type PromoteConfigResponse = ApiResponse<SyncAllResult>;

export type SyncConfigResponse = ApiResponse<ConfigInfo>;

export type NormalizeConfigResponse = ApiResponse<{
  content: string;
}>;

export interface PushError {
  host_id: number;
  host_ip?: string;
  message: string;
}

export interface SyncAllResult {
  message?: string;
  partial?: boolean;
  synced_count: number;
  pending_count?: number;
  unchanged_count?: number;
  node_results?: NodeSyncResult[];
  push_errors: PushError[];
}

export interface NodeSyncResult {
  config_id: number;
  host_id: number;
  host_name?: string;
  host_ip?: string;
  status: 'synced' | 'pending_push' | 'unchanged';
  version: number;
  message?: string;
}

export type SyncAllResponse = ApiResponse<SyncAllResult>;

export function summarizeSyncResult(result: SyncAllResult | null | undefined): {
  kind: 'partial' | 'success' | 'noChanges';
  count: number;
  nodes: string;
} {
  const pushErrors = result?.push_errors ?? [];
  const pendingCount = result?.pending_count ?? pushErrors.length;
  const count = result?.synced_count ?? 0;
  if (pendingCount > 0 || pushErrors.length > 0) {
    const pendingNodes = (result?.node_results ?? [])
      .filter((item) => item.status === 'pending_push')
      .map((item) => item.host_ip || item.host_name || `Host ${item.host_id}`);
    const nodes = (pendingNodes.length > 0 ? pendingNodes : pushErrors.map((e) => e.host_ip || `Host ${e.host_id}`)).join(', ');
    return {kind: 'partial', count, nodes};
  }
  return {kind: count > 0 ? 'success' : 'noChanges', count, nodes: ''};
}
