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

import React from 'react';
import {
  Settings,
  Server,
  SlidersHorizontal,
  CircleCheck,
  Package,
  PlayCircle,
  PartyPopper,
} from 'lucide-react';
import {HostInfo, type K8sTolerationSpec} from '@/lib/services/host/types';
import {DeploymentMode, NodeRole} from '@/lib/services/cluster/types';
import type {
  MirrorSource,
  JVMConfig,
  CheckpointConfig,
  IMAPConfig,
  RuntimeEngineConfig,
  PrecheckResult,
} from '@/lib/services/installer/types';
import {buildSeatunnelInstallDir} from '@/lib/seatunnel-version';

export type DeployWizardStep =
  | 'basic'
  | 'hosts'
  | 'config'
  | 'precheck'
  | 'plugins'
  | 'deploy'
  | 'complete';

export interface StepConfig {
  id: DeployWizardStep;
  titleKey: string;
  descKey: string;
  icon: React.ComponentType<{className?: string}>;
}

export const WIZARD_STEPS: StepConfig[] = [
  {
    id: 'basic',
    titleKey: 'cluster.wizard.basic',
    descKey: 'cluster.wizard.basicDesc',
    icon: Settings,
  },
  {
    id: 'hosts',
    titleKey: 'cluster.wizard.hosts',
    descKey: 'cluster.wizard.hostsDesc',
    icon: Server,
  },
  {
    id: 'config',
    titleKey: 'cluster.wizard.config',
    descKey: 'cluster.wizard.configDesc',
    icon: SlidersHorizontal,
  },
  {
    id: 'precheck',
    titleKey: 'cluster.wizard.precheck',
    descKey: 'cluster.wizard.precheckDesc',
    icon: CircleCheck,
  },
  {
    id: 'plugins',
    titleKey: 'cluster.wizard.plugins',
    descKey: 'cluster.wizard.pluginsDesc',
    icon: Package,
  },
  {
    id: 'deploy',
    titleKey: 'cluster.wizard.deploy',
    descKey: 'cluster.wizard.deployDesc',
    icon: PlayCircle,
  },
  {
    id: 'complete',
    titleKey: 'cluster.wizard.complete',
    descKey: 'cluster.wizard.completeDesc',
    icon: PartyPopper,
  },
];

export interface HostWithRole {
  host: HostInfo;
  selected: boolean;
  roles: NodeRole[];
  javaHome?: string;
  javaHomeAutoPrefilled?: boolean;
}

export interface HostPrecheckResult {
  hostId: number;
  hostName: string;
  loading: boolean;
  result: PrecheckResult | null;
  error: string | null;
}

export interface DeployStepItem {
  step: string;
  status: 'pending' | 'running' | 'success' | 'failed';
  message: string;
  hostName?: string;
  progress?: number;
}

export interface ClusterDeployConfig {
  name: string;
  clusterCode: string;
  environment?: string;
  description: string;
  deploymentMode: DeploymentMode;
  version: string;
  installDir: string;
  mirror: MirrorSource;
  clusterPort: number;
  httpPort: number;
  workerPort: number;
  javaProxyPort: number;
  runtime: RuntimeEngineConfig;
  jvm: JVMConfig;
  checkpoint: CheckpointConfig;
  imap: IMAPConfig;
  selectedPlugins: string[];
  selectedPluginProfiles: Record<string, string[]>;
}

export const defaultClusterDeployConfig: ClusterDeployConfig = {
  name: '',
  clusterCode: '',
  environment: '',
  description: '',
  deploymentMode: DeploymentMode.SEPARATED,
  version: '',
  installDir: buildSeatunnelInstallDir(),
  mirror: 'aliyun',
  clusterPort: 5801,
  httpPort: 8080,
  workerPort: 5802,
  javaProxyPort: 18080,
  runtime: {
    dynamic_slot: true,
    slot_num: 2,
    slot_allocation_strategy: 'RANDOM',
    job_schedule_strategy: 'REJECT',
    history_job_expire_minutes: 1440,
    scheduled_deletion_enable: true,
    enable_http: true,
    enable_event_channel: true,
    job_log_mode: 'per_job',
  },
  jvm: {
    hybrid_heap_size: 2048,
    master_heap_size: 2048,
    worker_heap_size: 2048,
  },
  checkpoint: {
    storage_type: 'LOCAL_FILE',
    namespace: '/opt/seatunnel/checkpoint/',
  },
  imap: {
    storage_type: 'DISABLED',
    namespace: '/opt/seatunnel/imap/',
  },
  selectedPlugins: [],
  selectedPluginProfiles: {},
};

export interface K8sWizardFormState {
  environmentManual?: boolean;
  host_id: number;
  namespace: string;
  name: string;
  cluster_code: string;
  environment?: string;
  description: string;
  image: string;
  version: string;
  image_pull_policy: string;
  image_pull_strategy: 'auto' | 'cluster_global' | 'manual';
  image_pull_secrets: string;
  service_account: string;
  access_mode: 'in_cluster' | 'external';
  master_node_port: string;
  external_base_url: string;
  deployment_mode: 'separated' | 'hybrid';
  master_replicas: number;
  worker_replicas: number;
  hybrid_replicas: number;
  master_http_port: number;
  hazelcast_port: number;
  master_cpu: string;
  master_memory: string;
  master_heap_mb: string;
  worker_cpu: string;
  worker_memory: string;
  worker_heap_mb: string;
  hybrid_cpu: string;
  hybrid_memory: string;
  hybrid_heap_mb: string;
  checkpoint_pvc: string;
  data_storage_class: string;
  data_size: string;
  java_proxy_mode: string;
  java_proxy_port: string;
  java_proxy_node_port: string;
  java_proxy_heap: string;
  java_proxy_external_url: string;
  runtime_dynamic_slot: boolean;
  runtime_slot_num: string;
  runtime_slot_allocation_strategy: string;
  runtime_job_schedule_strategy: string;
  runtime_history_job_expire_minutes: string;
  runtime_scheduled_deletion_enable: boolean;
  runtime_job_log_mode: string;
  event_report_enabled: boolean;
  stx_callback_url: string;
  checkpoint: CheckpointConfig;
  imap: IMAPConfig;
  split_node_scheduling: boolean;
  node_selector_pairs: string[];
  master_node_selector_pairs: string[];
  worker_node_selector_pairs: string[];
  tolerations: K8sTolerationSpec[];
  master_tolerations: K8sTolerationSpec[];
  worker_tolerations: K8sTolerationSpec[];
}

export const INITIAL_K8S_WIZARD_FORM: K8sWizardFormState = {
  host_id: 0,
  namespace: 'default',
  name: '',
  cluster_code: '',
  environment: '',
  description: '',
  image: '',
  version: '',
  image_pull_policy: 'IfNotPresent',
  image_pull_strategy: 'auto',
  image_pull_secrets: '',
  service_account: '',
  access_mode: 'in_cluster',
  master_node_port: '',
  external_base_url: '',
  deployment_mode: 'separated',
  master_replicas: 1,
  worker_replicas: 2,
  hybrid_replicas: 2,
  master_http_port: 8080,
  hazelcast_port: 5801,
  master_cpu: '0.5',
  master_memory: '2048',
  master_heap_mb: '',
  worker_cpu: '1',
  worker_memory: '2048',
  worker_heap_mb: '',
  hybrid_cpu: '1',
  hybrid_memory: '4096',
  hybrid_heap_mb: '',
  checkpoint_pvc: '',
  data_storage_class: '',
  data_size: '',
  java_proxy_mode: 'managed',
  java_proxy_port: '18080',
  java_proxy_node_port: '',
  java_proxy_heap: '512m',
  java_proxy_external_url: '',
  runtime_dynamic_slot: true,
  runtime_slot_num: '',
  runtime_slot_allocation_strategy: '',
  runtime_job_schedule_strategy: '',
  runtime_history_job_expire_minutes: '',
  runtime_scheduled_deletion_enable: true,
  runtime_job_log_mode: 'mixed',
  event_report_enabled: false,
  stx_callback_url: '',
  checkpoint: {
    storage_type: 'LOCAL_FILE',
    namespace: '/opt/seatunnel/checkpoint/',
  },
  imap: {
    storage_type: 'DISABLED',
    namespace: '/opt/seatunnel/imap/',
  },
  split_node_scheduling: false,
  node_selector_pairs: [],
  master_node_selector_pairs: [],
  worker_node_selector_pairs: [],
  tolerations: [],
  master_tolerations: [],
  worker_tolerations: [],
};

export const K8S_WIZARD_STEPS: StepConfig[] = WIZARD_STEPS.filter(
  (step) => step.id !== 'plugins',
);
