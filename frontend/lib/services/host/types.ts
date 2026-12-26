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

export type K8sAuthMode = 'kubeconfig' | 'token' | 'in_cluster';

export type K8sAccessMode = 'in_cluster' | 'external';

export interface LocalClusterInfo {
  environment?: string;
  available: boolean;
  namespace?: string;
  service_account?: string;
  api_url?: string;
  target_namespaces: string[];
  host_id?: number;
  host_name?: string;
  dismissed: boolean;
}

export type K8sNamespaceObjectKind =
  | 'configmaps'
  | 'secrets'
  | 'all_secrets'
  | 'serviceaccounts'
  | 'pvcs'
  | 'sa_pull_secrets'
  | 'rbac_capabilities';

export interface K8sTolerationSpec {
  key: string;
  operator?: 'Equal' | 'Exists';
  value?: string;
  effect?: '' | 'NoSchedule' | 'PreferNoSchedule' | 'NoExecute';
}

export interface K8sNodeLabelOption {
  key: string;
  value: string;
  pair: string;
  node_count: number;
  system?: boolean;
}

export interface K8sNodeTaintOption {
  key: string;
  value?: string;
  effect: string;
  node_count: number;
}

export interface K8sNodeSchedulingSummary {
  name: string;
  ready: boolean;
  unschedulable?: boolean;
  labels: Record<string, string>;
  taints: K8sTolerationSpec[];
}

export interface K8sNodeSchedulingCatalog {
  available: boolean;
  reason?: string;
  node_count: number;
  labels: K8sNodeLabelOption[];
  taints: K8sNodeTaintOption[];
  nodes: K8sNodeSchedulingSummary[];
}

export interface K8sKubeconfigContextSummary {
  name: string;
  cluster: string;
  user: string;
  namespace?: string;
  server: string;
  has_external_files: boolean;
  has_exec_plugin: boolean;
  has_loopback_server: boolean;
  credential_expires_at?: string | null;
  credential_kind: string;
}

export interface K8sKubeconfigInspectResult {
  valid: boolean;
  error?: string;
  current_context?: string;
  selected_context?: string;
  contexts: K8sKubeconfigContextSummary[];
  warnings?: string[];
}

export enum HostType {
  BARE_METAL = 'bare_metal',
  DOCKER = 'docker',
  KUBERNETES = 'kubernetes',
}

export enum HostStatus {
  PENDING = 'pending',
  CONNECTED = 'connected',
  OFFLINE = 'offline',
  ERROR = 'error',
}

export enum AgentStatus {
  NOT_INSTALLED = 'not_installed',
  INSTALLED = 'installed',
  OFFLINE = 'offline',
}

export interface HostInfo {
  id: number;
  name: string;
  host_type: HostType;
  environment?: string;
  description: string;
  status: HostStatus;
  cpu_usage: number;
  memory_usage: number;
  disk_usage: number;
  is_online: boolean;
  last_check: string | null;
  ip_address?: string;
  ssh_port?: number;
  agent_id?: string;
  agent_status?: AgentStatus;
  agent_version?: string;
  os_type?: string;
  arch?: string;
  cpu_cores?: number;
  total_memory?: number;
  total_disk?: number;
  last_heartbeat?: string | null;
  seatunnel_installed?: boolean;
  seatunnel_version?: string;
  seatunnel_path?: string;
  docker_api_url?: string;
  docker_tls_enabled?: boolean;
  docker_version?: string;
  k8s_api_url?: string;
  k8s_namespace?: string;
  k8s_version?: string;
  k8s_auth_mode?: K8sAuthMode;
  k8s_access_mode?: K8sAccessMode;
  has_k8s_kubeconfig?: boolean;
  has_k8s_token?: boolean;
  k8s_insecure_skip_tls?: boolean;
  k8s_default_service_account?: string;
  k8s_permission_mode?: K8sPermissionMode;
  k8s_credential_expires_at?: string | null;
  created_at: string;
  updated_at: string;
}

export interface CreateHostRequest {
  name: string;
  host_type?: HostType;
  environment?: string;
  description?: string;
  ip_address?: string;
  ssh_port?: number;
  docker_api_url?: string;
  docker_tls_enabled?: boolean;
  docker_cert_path?: string;
  k8s_api_url?: string;
  k8s_namespace?: string;
  k8s_kubeconfig?: string;
  k8s_context?: string;
  k8s_token?: string;
  k8s_auth_mode?: K8sAuthMode;
  k8s_access_mode?: K8sAccessMode;
  k8s_ca_cert?: string;
  k8s_insecure_skip_tls?: boolean;
  k8s_default_service_account?: string;
}

export type K8sPermissionMode = 'full' | 'minimal' | 'insufficient';

export type K8sConnectErrorCode =
  | 'timeout'
  | 'tls_error'
  | 'unauthorized'
  | 'unreachable'
  | 'invalid_config'
  | 'unknown';

export interface K8sRBACCheckItem {
  resource: string;
  verb: string;
  allowed: boolean;
  reason?: string;
  scope?: 'required' | 'optional' | 'extended';
}

export interface K8sTestConnectionResult {
  connected: boolean;
  server_version?: string;
  message?: string;
  error_code?: K8sConnectErrorCode;
  permission_mode?: K8sPermissionMode;
  can_manage_rbac?: boolean;
  can_list_namespaces?: boolean;
  control_plane_sa?: string;
  service_accounts?: string[];
  credential_expires_at?: string | null;
  rbac: K8sRBACCheckItem[];
  elapsed_ms: number;
}

export interface K8sDraftTestRequest {
  host_id?: number;
  k8s_auth_mode: K8sAuthMode;
  k8s_namespace?: string;
  k8s_kubeconfig?: string;
  k8s_context?: string;
  k8s_api_url?: string;
  k8s_token?: string;
  k8s_ca_cert?: string;
  k8s_insecure_skip_tls?: boolean;
}

export interface UpdateHostRequest {
  name?: string;
  environment?: string;
  description?: string;
  ip_address?: string;
  ssh_port?: number;
  docker_api_url?: string;
  docker_tls_enabled?: boolean;
  docker_cert_path?: string;
  k8s_api_url?: string;
  k8s_namespace?: string;
  k8s_kubeconfig?: string;
  k8s_context?: string;
  k8s_token?: string;
  k8s_auth_mode?: K8sAuthMode;
  k8s_access_mode?: K8sAccessMode;
  k8s_ca_cert?: string;
  k8s_insecure_skip_tls?: boolean;
  k8s_default_service_account?: string;
}

export interface ListHostsRequest {
  environment?: string;
  current: number;
  size: number;
  name?: string;
  host_type?: HostType;
  ip_address?: string;
  status?: HostStatus;
  agent_status?: AgentStatus;
  is_online?: boolean;
}

export interface HostListData {
  total: number;
  hosts: HostInfo[];
}

export interface BackendResponse<T = unknown> {
  error_msg: string;
  data: T;
}

export type ListHostsResponse = BackendResponse<HostListData>;
export type CreateHostResponse = BackendResponse<HostInfo>;
export type GetHostResponse = BackendResponse<HostInfo>;
export type UpdateHostResponse = BackendResponse<HostInfo>;
export type DeleteHostResponse = BackendResponse<null>;

export interface AgentEndpointExposeCommands {
  node_port: string;
  load_balancer: string;
}

export interface AgentEndpointStatus {
  http_url: string;
  http_source: string;
  http_loopback?: boolean;
  http_cluster_internal: boolean;
  grpc_addr: string;
  grpc_source: string;
  grpc_exposed: boolean;
  in_kubernetes: boolean;
  helm_release?: string;
  namespace?: string;
  service_name?: string;
  service_type?: string;
  service_port?: number;
  service_node_port?: number;
  service_load_balancer?: string;
  service_probe_error?: string;
  override_http_url: string;
  override_grpc_addr: string;
  suggested_http_url?: string;
  needs_setup: boolean;
  expose_commands?: AgentEndpointExposeCommands;
  warnings?: string[];
}

export interface UpdateAgentEndpointRequest {
  external_url: string;
  grpc_addr: string;
}

export interface InstallCommandData {
  command: string;
  endpoint?: AgentEndpointStatus;
}

export type GetInstallCommandResponse = BackendResponse<InstallCommandData>;
export type GetAgentEndpointResponse = BackendResponse<AgentEndpointStatus>;
export type UpdateAgentEndpointResponse = BackendResponse<AgentEndpointStatus>;

export interface AssociatedCluster {
  id: number;
  name: string;
}
