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

import type {SyncSourceMetadata} from '../sync/types';
import type {K8sTolerationSpec} from '../host/types';

export enum DeploymentMode {
  HYBRID = 'hybrid',
  SEPARATED = 'separated',
}

export enum ClusterStatus {
  CREATED = 'created',
  DEPLOYING = 'deploying',
  RUNNING = 'running',
  STOPPED = 'stopped',
  ERROR = 'error',
}

export enum NodeRole {
  MASTER = 'master',
  WORKER = 'worker',
  MASTER_WORKER = 'master/worker',
}

export enum NodeStatus {
  PENDING = 'pending',
  INSTALLING = 'installing',
  RUNNING = 'running',
  STOPPED = 'stopped',
  ERROR = 'error',
  OFFLINE = 'offline',
}

export enum HealthStatus {
  HEALTHY = 'healthy',
  UNHEALTHY = 'unhealthy',
  UNKNOWN = 'unknown',
}

export enum OperationType {
  START = 'start',
  STOP = 'stop',
  RESTART = 'restart',
}

export type ClusterConfig = Record<string, unknown>;

export interface ClusterJVMConfig {
  hybrid_heap_size?: number;
  master_heap_size?: number;
  worker_heap_size?: number;
}

export interface ClusterPortConfig {
  master_hazelcast_port?: number;
  master_api_port?: number;
  worker_port?: number;
  java_proxy_port?: number;
}

export interface NodeJVMOverrides {
  hybrid_heap_size?: number;
  master_heap_size?: number;
  worker_heap_size?: number;
}

export interface NodeOverrides {
  jvm?: NodeJVMOverrides;
}

export interface ClusterInfo {
  production_hosts?: {id: number; name: string}[];
  environment?: string;
  id: number;
  name: string;
  cluster_code?: string;
  description: string;
  deployment_mode: DeploymentMode;
  infra_type?:
    | 'bare_metal'
    | 'kubernetes'
    | 'kubernetes_session'
    | 'kubernetes_application_template'
    | 'kubernetes_application_instance';
  k8s_host_id?: number;
  management_source?: string;
  k8s_namespace?: string;
  auto_registered?: boolean;
  parent_cluster_id?: number;
  source_job_instance_id?: number;
  version: string;
  status: ClusterStatus;
  install_dir: string;
  config: ClusterConfig;
  config_error?: string;
  node_count: number;
  online_nodes?: number;
  health_status?: string;
  created_at: string;
  updated_at: string;
}

export interface NodeInfo {
  id: number;
  cluster_id: number;
  host_id: number;
  host_name: string;
  host_environment?: string;
  host_ip: string;
  role: NodeRole;
  install_dir: string;
  java_home?: string;
  hazelcast_port: number;
  api_port: number;
  worker_port: number;
  overrides?: NodeOverrides;
  status: NodeStatus;
  is_online?: boolean;
  process_pid: number;
  process_status: string;
  master_state?: 'active' | 'standby';
  created_at: string;
  updated_at: string;
}

export interface NodeStatusInfo {
  node_id: number;
  host_id: number;
  host_name: string;
  host_environment?: string;
  host_ip: string;
  role: NodeRole;
  status: NodeStatus;
  is_online: boolean;
  process_pid: number;
  process_status: string;
}

export type ClusterHealthReasonCode =
  | 'node_offline'
  | 'process_not_running'
  | 'member_split_brain'
  | 'engine_not_ready'
  | 'proxy_unhealthy'
  | 'k8s_pods_starting'
  | 'k8s_pods_not_ready'
  | 'k8s_boot_failed';

export interface ClusterHealthReason {
  code: ClusterHealthReasonCode | string;
  node?: string;
  node_id?: number;
  metrics_port?: number;
  metrics_path?: string;
  status?: string;
  observed_members?: number;
  expected_members?: number;
  detail?: string;
}

export interface ClusterStatusInfo {
  cluster_id: number;
  cluster_name: string;
  status: ClusterStatus;
  health_status: HealthStatus;
  total_nodes: number;
  online_nodes: number;
  offline_nodes: number;
  running_nodes?: number;
  health_reasons?: string[];
  health_reason_details?: ClusterHealthReason[];
  nodes: NodeStatusInfo[];
}

export interface RuntimeStorageNodeStat {
  node_id: number;
  host_id: number;
  host_name: string;
  path?: string;
  exists: boolean;
  size_bytes: number;
  message?: string;
}

export interface RuntimeStorageSpec {
  kind: string;
  enabled: boolean;
  storage_type: string;
  namespace?: string;
  endpoint?: string;
  bucket?: string;
  external: boolean;
  hdfs_ha_enabled?: boolean;
  hdfs_name_services?: string;
  hdfs_ha_namenodes?: string;
  hdfs_namenode_rpc_address_1?: string;
  hdfs_namenode_rpc_address_2?: string;
  hdfs_failover_proxy_provider?: string;
  hdfs_namenode_host?: string;
  hdfs_namenode_port?: number;
  kerberos_principal?: string;
  kerberos_keytab_file_path?: string;
  hdfs_site_path?: string;
  disable_cache?: boolean;
  s3_credentials_provider?: string;
  s3_path_style_access?: boolean;
  s3_ssl_enabled?: boolean;
  size_available: boolean;
  total_size_bytes: number;
  cleanup_supported: boolean;
  warning?: string;
  nodes?: RuntimeStorageNodeStat[];
}

export interface RuntimeStorageDetails {
  cluster_id: number;
  config_source?: string;
  checkpoint?: RuntimeStorageSpec;
  imap?: RuntimeStorageSpec;
  configured_checkpoint?: RuntimeStorageSpec;
  configured_imap?: RuntimeStorageSpec;
}

export interface ApplyRuntimeStorageVersion {
  config_type: string;
  config_id: number;
  version: number;
}

export interface ApplyRuntimeStorageResult {
  saved: boolean;
  restart_required: boolean;
  message: string;
  warning?: string;
  versions?: ApplyRuntimeStorageVersion[];
  validation?: RuntimeStorageValidationResult;
}

export interface RuntimeStorageCleanupNodeResult {
  host_id: number;
  host_name: string;
  success: boolean;
  message: string;
}

export interface RuntimeStorageCleanupResult {
  cluster_id: number;
  success: boolean;
  message: string;
  nodes?: RuntimeStorageCleanupNodeResult[];
}

export interface RuntimeStorageValidationHostResult {
  host_id: number;
  host_name?: string;
  success: boolean;
  message: string;
  details?: Record<string, string>;
}

export interface RuntimeStorageValidationResult {
  success: boolean;
  kind: 'checkpoint' | 'imap';
  warning?: string;
  hosts?: RuntimeStorageValidationHostResult[];
}

export interface RuntimeStorageListItem {
  path?: string;
  name?: string;
  directory?: boolean;
  size_bytes?: number;
  modified_at?: string;
}

export interface RuntimeStorageListResult {
  cluster_id: number;
  kind: 'checkpoint' | 'imap' | string;
  path?: string;
  items?: RuntimeStorageListItem[];
}

export interface RuntimeStoragePreviewResult {
  cluster_id: number;
  kind: 'checkpoint' | 'imap' | string;
  storage_type?: string;
  path?: string;
  file_name?: string;
  size_bytes?: number;
  truncated?: boolean;
  binary?: boolean;
  encoding?: string;
  text_preview?: string;
  hex_preview?: string;
}

export interface RuntimeStorageCheckpointInspectResult {
  cluster_id: number;
  path?: string;
  file_name?: string;
  storage_type?: string;
  size_bytes?: number;
  truncated?: boolean;
  binary?: boolean;
  encoding?: string;
  text_preview?: string;
  hex_preview?: string;
  pipeline_state?: Record<string, unknown>;
  completed_checkpoint?: Record<string, unknown>;
  action_states?: Record<string, unknown>[];
  task_statistics?: Record<string, unknown>[];
  source_state_inspect?: RuntimeStorageCheckpointSourceStateInspectResult;
}

export interface RuntimeStorageCheckpointInspectJobConfig {
  content: string;
  content_format?: string;
  variables?: Record<string, unknown>;
}

export interface NormalizedProgressSubtask {
  subtaskIndex: number;
  target?: string;
  currentOffset?: string;
  latestOffset?: string;
  lag?: number;
  status?: string;
  chunks?: number;
  bytes?: number;
}

export interface NormalizedProgress {
  category:
    | 'LOG_STREAM'
    | 'PARTITION_QUEUE'
    | 'LAKE_SPLIT'
    | 'SINK_2PC'
    | 'GENERIC';
  primaryLabel: string;
  primaryValue: string;
  secondaryLabel?: string;
  secondaryValue?: string;
  phaseBadge?: string;
  eventTime?: number;
  lagSeconds?: number;
  targetTables?: string[];
  subtaskProgress?: NormalizedProgressSubtask[];
}

export interface CheckpointInspectSourceItem {
  sourceMetadata?: SyncSourceMetadata;
  actionName?: string;
  pluginName?: string;
  configIndex?: number;
  subtaskCount?: number;
  stateBytesTotal?: number;
  splitCountTotal?: number;
  stateRepresentation?: string;
  decodeStrategy?: string;
  subtasks?: Record<string, unknown>[];
  normalizedProgress?: NormalizedProgress;
  error?: string;
  [key: string]: unknown;
}

export interface CheckpointInspectSinkItem {
  actionName?: string;
  pluginName?: string;
  configIndex?: number;
  subtaskCount?: number;
  stateBytesTotal?: number;
  chunksTotal?: number;
  stateRepresentation?: string;
  decodeStrategy?: string;
  subtasks?: Record<string, unknown>[];
  normalizedProgress?: NormalizedProgress;
  error?: string;
  [key: string]: unknown;
}

export interface RuntimeStorageCheckpointSourceStateInspectResult {
  pipeline_state?: Record<string, unknown>;
  completed_checkpoint?: Record<string, unknown>;
  sources?: CheckpointInspectSourceItem[];
  sinks?: CheckpointInspectSinkItem[];
  unsupported_sources?: Record<string, unknown>[];
  warnings?: string[];
  error_message?: string;
}

export interface RuntimeStorageIMAPInspectResult {
  cluster_id: number;
  path?: string;
  file_name?: string;
  storage_type?: string;
  size_bytes?: number;
  truncated?: boolean;
  binary?: boolean;
  encoding?: string;
  text_preview?: string;
  hex_preview?: string;
  entry_count?: number;
  entries?: Record<string, unknown>[];
}

export interface StxJavaProxyJvmMemory {
  maxMemoryBytes?: number;
  totalMemoryBytes?: number;
  freeMemoryBytes?: number;
  usedMemoryBytes?: number;
  maxMemoryMb?: number;
}

export interface ClusterWebUIEndpoints {
  available: boolean;
  reason?:
    | 'version_unsupported'
    | 'http_disabled'
    | 'no_webui_node'
    | 'node_address_missing'
    | string;
  proxy_base_url: string;
  native_base_url: string;
  node_id?: number;
  host_name?: string;
  job_path_template: string;
}

export interface StxJavaProxyStatus {
  cluster_id: number;
  cluster_name?: string;
  node_id?: number;
  host_id?: number;
  host_name?: string;
  host_ip?: string;
  role?: string;
  install_dir?: string;
  version?: string;
  service?: string;
  managed: boolean;
  running: boolean;
  healthy: boolean;
  endpoint?: string;
  port?: number;
  pid?: number;
  log_path?: string;
  message?: string;
  jvm_opts?: string;
  jvm_memory?: StxJavaProxyJvmMemory;
}

export interface UpdateStxJavaProxyConfigRequest {
  jvm_opts?: string;
  port?: number;
  restart?: boolean;
}

export interface StxJavaProxyLogPreviewResult {
  cluster_id: number;
  log_path?: string;
  lines?: number;
  logs?: string;
}

export interface NodeOperationResult {
  node_id: number;
  host_id: number;
  host_name: string;
  success: boolean;
  message: string;
}

export interface OperationResult {
  cluster_id: number;
  operation: OperationType;
  success: boolean;
  message: string;
  node_results: NodeOperationResult[];
}

export interface CreateClusterRequest {
  environment?: string;
  name: string;
  cluster_code?: string;
  description?: string;
  deployment_mode: DeploymentMode;
  version?: string;
  install_dir?: string;
  config?: ClusterConfig;
  nodes?: Array<{
    host_id: number;
    install_dir: string;
    role: string;
    pid?: number;
    hazelcast_port?: number;
    api_port?: number;
    cluster_name?: string;
    java_home?: string;
  }>;
}

export interface UpdateClusterRequest {
  environment?: string;
  name?: string;
  description?: string;
  version?: string;
  install_dir?: string;
  config?: ClusterConfig;
}

export interface AddNodeRequest {
  host_id: number;
  role: NodeRole;
  install_dir?: string;
  java_home?: string;
  hazelcast_port?: number;
  api_port?: number;
  worker_port?: number;
  overrides?: NodeOverrides;
  skip_precheck?: boolean;
}

export interface AddNodeEntryRequest {
  role: NodeRole;
  install_dir?: string;
  hazelcast_port?: number;
  api_port?: number;
  worker_port?: number;
  overrides?: NodeOverrides;
}

export interface AddNodesRequest {
  host_id: number;
  install_dir?: string;
  entries: AddNodeEntryRequest[];
  skip_precheck?: boolean;
}

export interface UpdateNodeRequest {
  install_dir?: string;
  hazelcast_port?: number;
  api_port?: number;
  worker_port?: number;
  overrides?: NodeOverrides;
  java_home?: string;
}

export const DefaultPorts = {
  MASTER_HAZELCAST: 5801,
  MASTER_API: 8080,
  WORKER_HAZELCAST: 5802,
};

const JVM_OVERRIDE_KEYS: Record<NodeRole, keyof NodeJVMOverrides> = {
  [NodeRole.MASTER]: 'master_heap_size',
  [NodeRole.WORKER]: 'worker_heap_size',
  [NodeRole.MASTER_WORKER]: 'hybrid_heap_size',
};

function toNumberOrUndefined(value: unknown): number | undefined {
  if (typeof value === 'number' && Number.isFinite(value)) {
    return value;
  }
  if (typeof value === 'string' && value.trim() !== '') {
    const parsed = Number(value);
    return Number.isFinite(parsed) ? parsed : undefined;
  }
  return undefined;
}

function toPositivePortOrUndefined(value: unknown): number | undefined {
  const parsed = toNumberOrUndefined(value);
  if (parsed === undefined) {
    return undefined;
  }
  return parsed > 0 ? parsed : undefined;
}

export function getClusterJVMConfig(
  config?: ClusterConfig | null,
): ClusterJVMConfig | undefined {
  const raw = config?.jvm;
  if (!raw || typeof raw !== 'object') {
    return undefined;
  }
  const jvm = raw as Record<string, unknown>;
  const result: ClusterJVMConfig = {
    hybrid_heap_size: toNumberOrUndefined(jvm.hybrid_heap_size),
    master_heap_size: toNumberOrUndefined(jvm.master_heap_size),
    worker_heap_size: toNumberOrUndefined(jvm.worker_heap_size),
  };
  if (
    result.hybrid_heap_size === undefined &&
    result.master_heap_size === undefined &&
    result.worker_heap_size === undefined
  ) {
    return undefined;
  }
  return result;
}

export function getClusterPortConfig(
  config?: ClusterConfig | null,
): ClusterPortConfig | undefined {
  const nestedPorts =
    config?.ports && typeof config.ports === 'object'
      ? (config.ports as Record<string, unknown>)
      : undefined;
  const fallbackRoot =
    config && typeof config === 'object'
      ? (config as Record<string, unknown>)
      : undefined;
  const ports = nestedPorts ?? fallbackRoot;

  if (!ports) {
    return undefined;
  }

  const result: ClusterPortConfig = {
    master_hazelcast_port: toPositivePortOrUndefined(
      ports.master_hazelcast_port,
    ),
    master_api_port: toPositivePortOrUndefined(ports.master_api_port),
    worker_port: toPositivePortOrUndefined(ports.worker_port),
    java_proxy_port: toPositivePortOrUndefined(ports.java_proxy_port),
  };

  if (
    result.master_hazelcast_port === undefined &&
    result.master_api_port === undefined &&
    result.worker_port === undefined &&
    result.java_proxy_port === undefined
  ) {
    return undefined;
  }

  return result;
}

export function getClusterPortDefaultsForRole(
  role: NodeRole,
  config?: ClusterConfig | null,
): {
  hazelcastPort?: number;
  apiPort?: number;
  workerPort?: number;
} {
  const ports = getClusterPortConfig(config);

  if (role === NodeRole.WORKER) {
    return {
      hazelcastPort: ports?.worker_port,
    };
  }

  if (role === NodeRole.MASTER_WORKER) {
    return {
      hazelcastPort: ports?.master_hazelcast_port,
      apiPort: ports?.master_api_port,
      workerPort: ports?.worker_port,
    };
  }

  return {
    hazelcastPort: ports?.master_hazelcast_port,
    apiPort: ports?.master_api_port,
  };
}

export function getNodeJVMOverrideKey(role: NodeRole): keyof NodeJVMOverrides {
  return JVM_OVERRIDE_KEYS[role];
}

export function getNodeJVMOverrideValue(
  role: NodeRole,
  overrides?: NodeOverrides | null,
): number | undefined {
  const key = getNodeJVMOverrideKey(role);
  return overrides?.jvm?.[key];
}

export function getClusterJVMValueForRole(
  role: NodeRole,
  config?: ClusterConfig | null,
): number | undefined {
  const key = getNodeJVMOverrideKey(role);
  return getClusterJVMConfig(config)?.[key];
}

export function buildNodeJVMOverride(
  role: NodeRole,
  heapSize?: number,
): NodeOverrides | undefined {
  if (!heapSize || heapSize <= 0) {
    return undefined;
  }
  const key = getNodeJVMOverrideKey(role);
  const jvm: NodeJVMOverrides = {};
  jvm[key] = heapSize;
  return {
    jvm,
  };
}

export type ClusterListScope =
  | 'persistent'
  | 'app_templates'
  | 'app_instances'
  | 'managed'
  | 'all';

export interface ListClustersRequest {
  current: number;
  size: number;
  name?: string;
  status?: ClusterStatus;
  deployment_mode?: DeploymentMode;
  scope?: ClusterListScope;
}

export interface ClusterListData {
  total: number;
  clusters: ClusterInfo[];
  warnings?: string[];
}

export interface BackendResponse<T = unknown> {
  error_msg: string;
  data: T;
}

export type ListClustersResponse = BackendResponse<ClusterListData>;

export type CreateClusterResponse = BackendResponse<ClusterInfo>;

export type GetClusterResponse = BackendResponse<ClusterInfo>;

export type UpdateClusterResponse = BackendResponse<ClusterInfo>;

export type DeleteClusterResponse = BackendResponse<null>;

export type GetNodesResponse = BackendResponse<NodeInfo[]>;

export type AddNodeResponse = BackendResponse<NodeInfo>;

export type AddNodesResponse = BackendResponse<NodeInfo[]>;

export type RemoveNodeResponse = BackendResponse<null>;

export type ClusterOperationResponse = BackendResponse<OperationResult>;

export type GetClusterStatusResponse = BackendResponse<ClusterStatusInfo>;

export type GetRuntimeStorageResponse = BackendResponse<RuntimeStorageDetails>;

export type CleanupRuntimeStorageResponse =
  BackendResponse<RuntimeStorageCleanupResult>;

export type ValidateRuntimeStorageResponse =
  BackendResponse<RuntimeStorageValidationResult>;
export type ListRuntimeStorageResponse =
  BackendResponse<RuntimeStorageListResult>;
export type PreviewRuntimeStorageResponse =
  BackendResponse<RuntimeStoragePreviewResult>;
export type InspectCheckpointRuntimeStorageResponse =
  BackendResponse<RuntimeStorageCheckpointInspectResult>;
export type InspectIMAPRuntimeStorageResponse =
  BackendResponse<RuntimeStorageIMAPInspectResult>;

export type StxJavaProxyResponse = BackendResponse<StxJavaProxyStatus>;
export type StxJavaProxyLogPreviewResponse =
  BackendResponse<StxJavaProxyLogPreviewResult>;

export interface PrecheckRequest {
  host_id: number;
  role: NodeRole;
  install_dir?: string;
  hazelcast_port: number;
  api_port?: number;
  worker_port?: number;
}

export interface PrecheckCheckItem {
  name: string;
  status: 'passed' | 'failed' | 'skipped';
  message: string;
}

export interface PrecheckResult {
  success: boolean;
  message: string;
  checks: PrecheckCheckItem[];
}

export type PrecheckNodeResponse = BackendResponse<PrecheckResult>;

export type UpdateNodeResponse = BackendResponse<NodeInfo>;

export interface K8sPodInfo {
  name: string;
  role: string;
  ready: boolean;
  phase: string;
  pod_ip: string;
  node_name: string;
  started_at?: string;
  restarts: number;
  workload_kind: string;
  workload_name: string;
}

export interface K8sProxyStatus {
  healthy: boolean;
  message?: string;
  pod_phase?: string;
  pod_events?: string[];
  service_url?: string;
}

export interface DiscoveredK8sWorkloadSummary {
  config_checks?: import('../discovery/discovery.service').ConfigCheck[];
  kind?: string;
  name?: string;
  replicas?: number;
  ready_replicas?: number;
  image?: string;
}

export interface DiscoveredK8sCluster {
  base_name?: string;
  namespace?: string;
  deployment_mode?: 'separated' | 'hybrid' | string;
  version?: string;
  image?: string;
  master?: DiscoveredK8sWorkloadSummary;
  worker?: DiscoveredK8sWorkloadSummary;
  hybrid?: DiscoveredK8sWorkloadSummary;
  hybrid_workload_name?: string;
  hybrid_workload_kind?: string;
  hybrid_replicas?: number;
  services?: string[];
  master_service_name?: string;
  master_service_type?: string;
  master_node_port?: number;
  configmap_name?: string;
  label_selector?: string;
  master_http_port?: number;
  hazelcast_port?: number;
  metrics_port?: number;
  worker_metrics_port?: number;
  metrics_path?: string;
  already_adopted?: boolean;
  adopted_cluster_id?: number;
  adopted_cluster_name?: string;
}

export type K8sAppConfigSourceMode =
  | 'image_default'
  | 'external_ref'
  | 'stx_managed';

export interface K8sAppConfigSource {
  mode: K8sAppConfigSourceMode;
  configmap_name?: string;
  files?: string[];
}

export interface K8sAppToleration {
  key?: string;
  operator?: string;
  value?: string;
  effect?: string;
  toleration_seconds?: number;
}

export interface K8sAppEnvVar {
  name: string;
  value?: string;
  secret_ref?: string;
  configmap_ref?: string;
  key?: string;
}

export interface K8sAppEnvFrom {
  source: 'secret' | 'configmap';
  name: string;
}

export interface K8sAppConfigMapEntry {
  entry: string;
  ref?: string;
  name?: string;
  data?: Record<string, string>;
  mount_paths?: Record<string, string>;
}

export interface K8sAppTemplateRequest {
  environment?: string;
  name: string;
  cluster_code?: string;
  description?: string;
  host_id: number;
  namespace: string;
  access_mode?: 'in_cluster' | 'external';
  external_base_url?: string;
  stx_callback_url?: string;
  enable_event_channel?: boolean;
  enable_hazelcast_rest_v1?: boolean;
  expose_master_node_port?: boolean;
  image: string;
  version?: string;
  image_pull_policy?: string;
  image_pull_strategy?: 'auto' | 'cluster_global' | 'manual';
  image_pull_secrets?: string[];
  service_account: string;
  seatunnel_home?: string;
  secret_directory?: string;
  master_cpu_cores?: number;
  master_memory_mb?: number;
  master_port?: number;
  master_http_port?: number;
  worker_count?: number;
  worker_cpu_cores?: number;
  worker_memory_mb?: number;
  worker_slots?: number;
  checkpoint_pvc?: string;
  checkpoint_directory?: string;
  startup_timeout_millis?: number;
  config_source?: K8sAppConfigSource;
  managed_files?: Record<string, string>;
  seatunnel_config_file?: string;
  log4j_config_file?: string;
  master_hazelcast_config?: string;
  worker_hazelcast_config?: string;
  jvm_options_file?: string;
  master_jvm_options_file?: string;
  worker_jvm_options_file?: string;
  master_labels?: Record<string, string>;
  worker_labels?: Record<string, string>;
  master_annotations?: Record<string, string>;
  worker_annotations?: Record<string, string>;
  master_node_selector?: Record<string, string>;
  worker_node_selector?: Record<string, string>;
  master_tolerations?: K8sAppToleration[];
  worker_tolerations?: K8sAppToleration[];
  env?: K8sAppEnvVar[];
  env_from?: K8sAppEnvFrom[];
  extra_configmaps?: K8sAppConfigMapEntry[];
  secret_ref?: string;
  extra_secret_data?: Record<string, string>;
  retention_seconds?: number;
  active_deadline_seconds?: number;
  ephemeral_retention_hours?: number;
  java_proxy_mode?: 'managed' | 'reuse_cluster' | 'external' | 'disabled';
  java_proxy_port?: number;
  java_proxy_node_port?: number;
  java_proxy_jvm_opts?: string;
  java_proxy_external_url?: string;
}

export interface K8sAppTemplateResponse {
  cluster: ClusterInfo;
  proxy_status?: K8sProxyStatus;
  warnings?: string[];
}

export interface K8sAppPrecheckRequest {
  host_id: number;
  name?: string;
  namespace?: string;
  image?: string;
  image_pull_strategy?: 'auto' | 'cluster_global' | 'manual';
  image_pull_secrets?: string[];
  service_account?: string;
  checkpoint_pvc?: string;
  config_source?: K8sAppConfigSource;
  expose_master_node_port?: boolean;
  template_cluster_id?: number;
}

export interface K8sAppPrecheckItem {
  name: string;
  passed: boolean;
  level?: 'error' | 'warning' | 'info';
  severity?: 'error' | 'warning' | 'info';
  message: string;
}

export interface K8sAppPrecheckResult {
  passed: boolean;
  items: K8sAppPrecheckItem[];
  recommended_app_rbac_yaml?: string;
  control_plane_ns?: string;
  control_plane_sa?: string;
}

export type K8sApplicationRuntimeState =
  | 'DEPLOYING'
  | 'RUNNING'
  | 'SUCCEEDED'
  | 'FAILED'
  | 'UNKNOWN';

export interface K8sAppRunInfo {
  cluster_id?: number;
  application_id: string;
  namespace: string;
  parent_cluster_id?: number;
  source_job_instance_id?: number | null;
  status?: ClusterStatus | string;
  k8s_state?: K8sApplicationRuntimeState | string;
  master_pod_name?: string;
  master_pod_ip?: string;
  running_workers?: number;
  total_workers?: number;
  configured_workers?: number;
  failure_reason?: string;
  created_at?: string;
  finished_at?: string;
  ephemeral_cluster_id?: number;
  job_id?: number;
  job_name?: string;
  phase?: string;
  master_pod?: string;
  master_phase?: string;
  worker_pods?: number;
  worker_ready?: number;
  started_at?: string;
  message?: string;
}

export interface K8sAppEphemeralCleanupResult {
  deleted_count: number;
  skipped_count: number;
  deleted_ids?: number[];
  warnings?: string[];
}

export interface ResetK8sAppConfigMapFileResult {
  cluster_id: number;
  file_name: string;
  mode: 'stx_managed' | 'image_default';
  configmap_name: string;
  files: string[];
}

export interface K8sAppJobOverrides {
  worker_count?: number;
  worker_slots?: number;
  worker_memory_mb?: number;
  worker_cpu_cores?: number;
  master_memory_mb?: number;
  active_deadline_seconds?: number;
  node_selector?: Record<string, string>;
}

export interface K8sSessionRoleWorkloadSpec {
  workload_kind: string;
  workload_name: string;
  replicas: number;
  cpu: string;
  memory: string;
  heap_mb?: number;
}

export interface K8sSessionWorkloadSpec {
  host_id: number;
  namespace: string;
  deployment_mode: 'separated' | 'hybrid' | string;
  management_source: 'stx_deployed' | 'adopted' | string;
  service_account: string;
  jvm_editable: boolean;
  master?: K8sSessionRoleWorkloadSpec;
  worker?: K8sSessionRoleWorkloadSpec;
  hybrid?: K8sSessionRoleWorkloadSpec;
  split_node_scheduling: boolean;
  node_selector?: Record<string, string>;
  master_node_selector?: Record<string, string>;
  worker_node_selector?: Record<string, string>;
  tolerations?: K8sTolerationSpec[];
  master_tolerations?: K8sTolerationSpec[];
  worker_tolerations?: K8sTolerationSpec[];
}

export interface K8sSessionRoleWorkloadUpdate {
  replicas?: number;
  cpu?: string;
  memory?: string;
  heap_mb?: number;
}

export interface K8sSessionWorkloadSpecUpdate {
  service_account?: string;
  master?: K8sSessionRoleWorkloadUpdate;
  worker?: K8sSessionRoleWorkloadUpdate;
  hybrid?: K8sSessionRoleWorkloadUpdate;
  node_selector?: Record<string, string>;
  master_node_selector?: Record<string, string>;
  worker_node_selector?: Record<string, string>;
  tolerations?: K8sTolerationSpec[];
  master_tolerations?: K8sTolerationSpec[];
  worker_tolerations?: K8sTolerationSpec[];
}
