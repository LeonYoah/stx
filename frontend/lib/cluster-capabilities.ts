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

import {
  getClusterDeployMode,
  getClusterDeployModeLabel,
  getClusterExecutionMode,
  getRuntimePlatform,
  isApplicationInfra,
  isBareMetalInfra,
  isEphemeralAppCluster,
  isK8sAppInstanceInfra,
  isK8sAppTemplateInfra,
  isK8sInfra,
  isK8sSessionInfra,
  type ClusterDeployMode,
  type ClusterExecutionMode,
  type RuntimePlatform,
} from '@/lib/infra';
import type {ClusterInfo} from '@/lib/services/cluster/types';

export type ClusterAppConfigSourceMode =
  | 'image_default'
  | 'stx_managed'
  | 'external_ref'
  | '';

export interface ClusterCapabilities {
  platform: RuntimePlatform;
  executionMode: ClusterExecutionMode;
  deployMode: ClusterDeployMode;
  deployModeLabel: string;
  isBareMetal: boolean;
  isKubernetes: boolean;
  isK8sSession: boolean;
  isK8sAppTemplate: boolean;
  isK8sAppInstance: boolean;
  isApplication: boolean;
  isEphemeralApp: boolean;
  hasPersistentNodes: boolean;
  hasRuntimePods: boolean;
  supportsWebUI: boolean;
  supportsPreview: boolean;
  supportsScale: boolean;
  supportsUpgradeImage: boolean;
  supportsRuntimeStorage: boolean;
  supportsCompanionProxy: boolean;
  supportsAppRuns: boolean;
  supportsEventChannel: boolean;
  supportsLifecycleOps: boolean;
  supportsAgentMonitorConfig: boolean;
  canEdit: boolean;
  canEditConfigs: boolean;
  canDelete: boolean;
}

export interface ClusterAppConfigSourceInfo {
  mode: ClusterAppConfigSourceMode;
  configMapName: string;
  files: string[];
}

export type ClusterConfigCarrier = Partial<
  Pick<ClusterInfo, 'infra_type' | 'k8s_namespace' | 'config' | 'auto_registered'>
>;

function asRecord(value: unknown): Record<string, unknown> {
  return value && typeof value === 'object' && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : {};
}

function readPositiveNumber(...values: unknown[]): number {
  for (const value of values) {
    const num = Number(value);
    if (Number.isFinite(num) && num > 0) {
      return num;
    }
  }
  return 0;
}

function readNonNegativeNumber(...values: unknown[]): number {
  for (const value of values) {
    const num = Number(value);
    if (Number.isFinite(num) && num >= 0) {
      return num;
    }
  }
  return 0;
}

function readNonEmptyString(...values: unknown[]): string {
  for (const value of values) {
    if (typeof value === 'string') {
      const trimmed = value.trim();
      if (trimmed) {
        return trimmed;
      }
    }
  }
  return '';
}

export function getClusterCapabilities(
  infraType?: string | null,
  autoRegistered?: boolean,
  configSourceMode?: ClusterAppConfigSourceMode,
): ClusterCapabilities {
  const platform = getRuntimePlatform(infraType);
  const executionMode = getClusterExecutionMode(infraType);
  const deployMode = getClusterDeployMode(infraType);
  const deployModeLabel = getClusterDeployModeLabel(infraType);

  const isBareMetal = isBareMetalInfra(infraType);
  const isKubernetes = isK8sInfra(infraType);
  const isK8sSession = isK8sSessionInfra(infraType);
  const isK8sAppTemplate = isK8sAppTemplateInfra(infraType);
  const isK8sAppInstance = isK8sAppInstanceInfra(infraType);
  const isApplication = isApplicationInfra(infraType);
  const isEphemeralApp = isEphemeralAppCluster({
    infra_type: infraType ?? undefined,
    auto_registered: autoRegistered,
  });

  const nonPersistentApp = isK8sAppTemplate || isK8sAppInstance || isEphemeralApp;
  const isExternalRefAppTemplate =
    isK8sAppTemplate && configSourceMode === 'external_ref';

  return {
    platform,
    executionMode,
    deployMode,
    deployModeLabel,
    isBareMetal,
    isKubernetes,
    isK8sSession,
    isK8sAppTemplate,
    isK8sAppInstance,
    isApplication,
    isEphemeralApp,
    hasPersistentNodes: !nonPersistentApp,
    hasRuntimePods: isK8sSession || isK8sAppInstance || isEphemeralApp,
    supportsWebUI: (isBareMetal || isK8sSession) && !isEphemeralApp,
    supportsPreview: !nonPersistentApp,
    supportsScale: isK8sSession && !isEphemeralApp,
    supportsUpgradeImage: isK8sSession && !isEphemeralApp,
    supportsRuntimeStorage: (isBareMetal || isK8sSession) && !isEphemeralApp,
    supportsCompanionProxy:
      (isBareMetal || isK8sSession || isK8sAppTemplate) && !isEphemeralApp,
    supportsAppRuns: isK8sAppTemplate,
    supportsEventChannel:
      (isBareMetal || isK8sSession || isK8sAppTemplate) && !isEphemeralApp,
    supportsLifecycleOps: !nonPersistentApp,
    supportsAgentMonitorConfig: isBareMetal && !isEphemeralApp,
    canEdit: !isK8sAppInstance && !isEphemeralApp,
    canEditConfigs:
      !isK8sAppInstance && !isEphemeralApp && !isExternalRefAppTemplate,
    canDelete: true,
  };
}

export function getClusterCapabilitiesFromCluster(
  cluster?: ClusterConfigCarrier | null,
): ClusterCapabilities {
  const configSourceMode = getClusterAppConfigSource(cluster).mode;
  return getClusterCapabilities(
    cluster?.infra_type,
    cluster?.auto_registered,
    configSourceMode,
  );
}

export function isTerminalK8sAppInstance(
  cluster?: Pick<ClusterInfo, 'infra_type' | 'auto_registered' | 'status'> | null,
  liveStatus?: string | null,
): boolean {
  const caps = getClusterCapabilitiesFromCluster(cluster);
  if (!caps.isK8sAppInstance) {
    return false;
  }
  const effectiveStatus = (liveStatus || cluster?.status || '')
    .toString()
    .toLowerCase();
  return effectiveStatus === 'stopped' || effectiveStatus === 'error';
}

export function getClusterConfigBlocks(
  cluster?: ClusterConfigCarrier | null,
): {
  k8sCfg: Record<string, unknown>;
  appCfg: Record<string, unknown>;
  primaryCfg: Record<string, unknown>;
} {
  const root = asRecord(cluster?.config);
  const k8sCfg = asRecord(root['kubernetes']);
  const appCfg = asRecord(root['kubernetes_application']);
  const preferApp = isApplicationInfra(cluster?.infra_type);
  const primaryCfg = preferApp
    ? Object.keys(appCfg).length > 0
      ? appCfg
      : k8sCfg
    : Object.keys(k8sCfg).length > 0
      ? k8sCfg
      : appCfg;
  return {k8sCfg, appCfg, primaryCfg};
}

export function getClusterK8sImage(
  cluster?: ClusterConfigCarrier | null,
): string {
  const {k8sCfg, appCfg} = getClusterConfigBlocks(cluster);
  if (isApplicationInfra(cluster?.infra_type)) {
    return readNonEmptyString(appCfg['image'], k8sCfg['image']);
  }
  return readNonEmptyString(k8sCfg['image'], appCfg['image']);
}

export function getClusterK8sNamespace(
  cluster?: ClusterConfigCarrier | null,
): string {
  const {k8sCfg, appCfg} = getClusterConfigBlocks(cluster);
  if (isApplicationInfra(cluster?.infra_type)) {
    return readNonEmptyString(
      cluster?.k8s_namespace,
      appCfg['namespace'],
      k8sCfg['namespace'],
    );
  }
  return readNonEmptyString(
    cluster?.k8s_namespace,
    k8sCfg['namespace'],
    appCfg['namespace'],
  );
}

export function getClusterMasterPort(
  cluster?: ClusterConfigCarrier | null,
): number {
  const {k8sCfg, appCfg} = getClusterConfigBlocks(cluster);
  return isApplicationInfra(cluster?.infra_type)
    ? readPositiveNumber(appCfg['master_port'], k8sCfg['master_port'])
    : readPositiveNumber(k8sCfg['master_port'], appCfg['master_port']);
}

export function getClusterMasterHttpPort(
  cluster?: ClusterConfigCarrier | null,
): number {
  const {k8sCfg, appCfg} = getClusterConfigBlocks(cluster);
  return isApplicationInfra(cluster?.infra_type)
    ? readPositiveNumber(appCfg['master_http_port'], k8sCfg['master_http_port'])
    : readPositiveNumber(k8sCfg['master_http_port'], appCfg['master_http_port']);
}

export function getClusterAppConfigSource(
  cluster?: ClusterConfigCarrier | null,
): ClusterAppConfigSourceInfo {
  const {appCfg} = getClusterConfigBlocks(cluster);
  const src = asRecord(appCfg['config_source']);
  const rawMode = readNonEmptyString(src['mode']).toLowerCase();
  const mode: ClusterAppConfigSourceMode =
    rawMode === 'image_default' ||
    rawMode === 'stx_managed' ||
    rawMode === 'external_ref'
      ? rawMode
      : '';
  const configMapName = readNonEmptyString(src['configmap_name']);
  const files = Array.isArray(src['files'])
    ? src['files'].filter((item): item is string => typeof item === 'string' && item.trim().length > 0)
    : [];
  return {mode, configMapName, files};
}

function sanitizeDNSLabelFragment(raw: string): string {
  const cleaned = raw
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9-]+/g, '-')
    .replace(/^-+|-+$/g, '');
  return cleaned || 'cfg';
}

export function getAppInstanceRuntimeConfigMapName(
  applicationId?: string | null,
): string {
  const raw = readNonEmptyString(applicationId);
  if (!raw) {
    return '';
  }
  const suffix = 'runtime';
  const maxBase = 63 - suffix.length - 1;
  let base = sanitizeDNSLabelFragment(raw);
  if (base.length > maxBase) {
    base = base.slice(0, maxBase).replace(/-+$/g, '') || 'app';
  }
  return `${base}-${suffix}`;
}

export function getClusterConfigMapName(
  cluster?: ClusterConfigCarrier | null,
): string {
  const {k8sCfg} = getClusterConfigBlocks(cluster);
  const appSrc = getClusterAppConfigSource(cluster);
  const explicitAppCfgName = appSrc.configMapName;
  const explicitK8sCfgName = readNonEmptyString(
    k8sCfg['configmap_name'],
    k8sCfg['configmap'],
  );
  if (isK8sAppInstanceInfra(cluster?.infra_type)) {
    const root = asRecord(cluster?.config);
    const instCfg = asRecord(root['kubernetes_application_instance']);
    const derivedRuntimeName = getAppInstanceRuntimeConfigMapName(
      readNonEmptyString(instCfg['application_id']),
    );
    return explicitAppCfgName || explicitK8sCfgName || derivedRuntimeName;
  }
  if (isApplicationInfra(cluster?.infra_type)) {
    return explicitAppCfgName || explicitK8sCfgName;
  }
  return explicitK8sCfgName || explicitAppCfgName;
}

export function supportsClusterWebUI(
  cluster?: ClusterConfigCarrier | null,
  hasBareMetalWebUINode = false,
): boolean {
  const caps = getClusterCapabilitiesFromCluster(cluster);
  if (!caps.supportsWebUI) {
    return false;
  }
  if (caps.isK8sSession) {
    return getClusterMasterHttpPort(cluster) > 0;
  }
  return Boolean(hasBareMetalWebUINode);
}

export interface K8sAppTemplateDefaults {
  worker_count: number;
  worker_slots: number;
  worker_memory_mb: number;
  worker_cpu_cores: number;
  master_memory_mb: number;
  master_cpu_cores: number;
  active_deadline_seconds: number;
}

export function getK8sAppTemplateDefaults(
  cluster?: ClusterConfigCarrier | null,
): K8sAppTemplateDefaults {
  const {appCfg} = getClusterConfigBlocks(cluster);
  return {
    worker_count: readPositiveNumber(appCfg['worker_count']) || 1,
    worker_slots: readPositiveNumber(appCfg['worker_slots']) || 2,
    worker_memory_mb: readPositiveNumber(appCfg['worker_memory_mb']) || 2048,
    worker_cpu_cores: readPositiveNumber(appCfg['worker_cpu_cores']) || 1,
    master_memory_mb: readPositiveNumber(appCfg['master_memory_mb']) || 2048,
    master_cpu_cores: readPositiveNumber(appCfg['master_cpu_cores']) || 1,
    active_deadline_seconds: readNonNegativeNumber(
      appCfg['active_deadline_seconds'],
    ),
  };
}

export function supportsClusterRuntimeStorageQuery(
  cluster?: ClusterConfigCarrier | null,
): boolean {
  const caps = getClusterCapabilitiesFromCluster(cluster);
  if (caps.supportsRuntimeStorage) {
    return true;
  }
  if (caps.isK8sAppTemplate) {
    const src = getClusterAppConfigSource(cluster);
    return (
      src.mode !== '' &&
      src.mode !== 'image_default' &&
      src.configMapName.length > 0
    );
  }
  return false;
}
