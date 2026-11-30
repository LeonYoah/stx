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
  getClusterCapabilitiesFromCluster,
  getClusterK8sImage,
  getClusterK8sNamespace,
} from '@/lib/cluster-capabilities';
import {
  getStoredPreferredClusterId,
  isSoleDefaultCluster,
  resolvePreferredClusterId,
} from '@/lib/cluster-preference';
import {type ClusterDeployMode} from '@/lib/infra';
import type {ClusterInfo} from '@/lib/services/cluster/types';

export type SyncExecutionModeKey =
  | 'bare_metal'
  | 'kubernetes_session'
  | 'kubernetes_application'
  | 'local';

export type ReservedSyncExecutionModeKey =
  | 'yarn_session'
  | 'yarn_application';

export type AnySyncExecutionModeKey =
  | SyncExecutionModeKey
  | ReservedSyncExecutionModeKey;

export interface SyncExecutionModeDescriptor {
  key: SyncExecutionModeKey;
  runtimeExecutionMode: 'cluster' | 'local';
  deployMode?: ClusterDeployMode;
  requiresTarget: boolean;
  supportsOverrides: boolean;
  modeLabelKey:
    | 'modeBareMetal'
    | 'modeK8sSession'
    | 'modeK8sApplication'
    | 'localMode';
  targetLabelKey:
    | 'zetaCluster'
    | 'targetK8sSessionCluster'
    | 'targetAppTemplate';
  targetPlaceholderKey:
    | 'selectCluster'
    | 'selectK8sSessionCluster'
    | 'selectAppTemplate';
  matchesCluster: (cluster: ClusterInfo) => boolean;
}

export const SYNC_EXECUTION_MODE_ORDER: readonly SyncExecutionModeKey[] = [
  'bare_metal',
  'kubernetes_session',
  'kubernetes_application',
  'local',
] as const;

export const SYNC_EXECUTION_MODE_REGISTRY: Record<
  SyncExecutionModeKey,
  SyncExecutionModeDescriptor
> = {
  bare_metal: {
    key: 'bare_metal',
    runtimeExecutionMode: 'cluster',
    deployMode: 'standalone',
    requiresTarget: true,
    supportsOverrides: false,
    modeLabelKey: 'modeBareMetal',
    targetLabelKey: 'zetaCluster',
    targetPlaceholderKey: 'selectCluster',
    matchesCluster: (cluster) => getClusterCapabilitiesFromCluster(cluster).isBareMetal,
  },
  kubernetes_session: {
    key: 'kubernetes_session',
    runtimeExecutionMode: 'cluster',
    deployMode: 'kubernetes_session',
    requiresTarget: true,
    supportsOverrides: false,
    modeLabelKey: 'modeK8sSession',
    targetLabelKey: 'targetK8sSessionCluster',
    targetPlaceholderKey: 'selectK8sSessionCluster',
    matchesCluster: (cluster) => getClusterCapabilitiesFromCluster(cluster).isK8sSession,
  },
  kubernetes_application: {
    key: 'kubernetes_application',
    runtimeExecutionMode: 'cluster',
    deployMode: 'kubernetes_application',
    requiresTarget: true,
    supportsOverrides: true,
    modeLabelKey: 'modeK8sApplication',
    targetLabelKey: 'targetAppTemplate',
    targetPlaceholderKey: 'selectAppTemplate',
    matchesCluster: (cluster) =>
      getClusterCapabilitiesFromCluster(cluster).isK8sAppTemplate,
  },
  local: {
    key: 'local',
    runtimeExecutionMode: 'local',
    requiresTarget: false,
    supportsOverrides: false,
    modeLabelKey: 'localMode',
    targetLabelKey: 'zetaCluster',
    targetPlaceholderKey: 'selectCluster',
    matchesCluster: () => false,
  },
};

export function getSyncExecutionModeDescriptor(
  mode: SyncExecutionModeKey,
): SyncExecutionModeDescriptor {
  return SYNC_EXECUTION_MODE_REGISTRY[mode];
}

export function getSelectableSyncClusters(clusters: ClusterInfo[]): ClusterInfo[] {
  return clusters.filter(
    (cluster) => !getClusterCapabilitiesFromCluster(cluster).isEphemeralApp,
  );
}

export function filterClustersByExecutionMode(
  clusters: ClusterInfo[],
  mode: SyncExecutionModeKey,
): ClusterInfo[] {
  const selectable = getSelectableSyncClusters(clusters);
  const descriptor = getSyncExecutionModeDescriptor(mode);
  if (!descriptor.requiresTarget) {
    return [];
  }
  return selectable.filter((cluster) => descriptor.matchesCluster(cluster));
}

export function resolveSyncExecutionMode(
  executionMode: 'cluster' | 'local',
  selectedCluster?: ClusterInfo | null,
  clusters?: ClusterInfo[],
): SyncExecutionModeKey {
  if (executionMode === 'local') {
    return 'local';
  }
  if (selectedCluster) {
    const caps = getClusterCapabilitiesFromCluster(selectedCluster);
    if (caps.isK8sAppTemplate) {
      return 'kubernetes_application';
    }
    if (caps.isK8sSession) {
      return 'kubernetes_session';
    }
    return 'bare_metal';
  }
  if (clusters && clusters.length > 0) {
    const clusterModes: SyncExecutionModeKey[] = [
      'bare_metal',
      'kubernetes_session',
      'kubernetes_application',
    ];
    for (const candidate of clusterModes) {
      if (filterClustersByExecutionMode(clusters, candidate).length > 0) {
        return candidate;
      }
    }
  }
  return 'bare_metal';
}

export function pickDefaultClusterForMode(
  clusters: ClusterInfo[],
  mode: SyncExecutionModeKey,
  preferredClusterId?: number | string | null,
): ClusterInfo | null {
  const matched = filterClustersByExecutionMode(clusters, mode);
  if (matched.length === 0) {
    return null;
  }
  const preferredNum =
    typeof preferredClusterId === 'number'
      ? preferredClusterId
      : Number.parseInt(String(preferredClusterId ?? ''), 10);
  if (Number.isFinite(preferredNum) && preferredNum > 0) {
    const direct = matched.find((item) => item.id === preferredNum);
    if (direct) {
      return direct;
    }
  }
  const storedId = getStoredPreferredClusterId();
  const resolvedId = resolvePreferredClusterId(
    storedId && matched.some((item) => item.id === storedId) ? matched : matched,
    {fallbackToFirst: true},
  );
  return matched.find((item) => item.id === resolvedId) ?? matched[0] ?? null;
}

export function formatSyncTargetSecondaryMeta(cluster: ClusterInfo): string {
  const caps = getClusterCapabilitiesFromCluster(cluster);
  const parts: string[] = [];
  if (caps.isKubernetes) {
    const namespace = getClusterK8sNamespace(cluster);
    if (namespace) {
      parts.push(namespace);
    }
    const image = getClusterK8sImage(cluster);
    const version = (cluster.version || '').trim();
    if (version) {
      parts.push(`v${version}`);
    } else if (image) {
      parts.push(image);
    }
  } else {
    const version = (cluster.version || '').trim();
    if (version) {
      parts.push(`v${version}`);
    }
  }
  return parts.join(' · ');
}

export interface SyncTargetClusterOption {
  value: string;
  label: string;
  secondaryMeta: string;
  keywords: string[];
}

export function buildSyncTargetClusterOptions(
  clustersInMode: ClusterInfo[],
  defaultBadgeLabel: string,
): SyncTargetClusterOption[] {
  return clustersInMode.map((cluster) => {
    const secondaryMeta = formatSyncTargetSecondaryMeta(cluster);
    const isDefault = isSoleDefaultCluster(clustersInMode, cluster.id);
    const parts = [cluster.name];
    if (secondaryMeta) {
      parts.push(secondaryMeta);
    }
    if (isDefault && defaultBadgeLabel) {
      parts.push(defaultBadgeLabel);
    }
    const keywords = [cluster.name];
    if (secondaryMeta) {
      keywords.push(secondaryMeta);
    }
    if (cluster.cluster_code) {
      keywords.push(cluster.cluster_code);
    }
    return {
      value: String(cluster.id),
      label: parts.join(' · '),
      secondaryMeta,
      keywords,
    };
  });
}
