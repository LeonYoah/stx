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

import {isK8sAppTemplateInfra, isK8sInfra} from '@/lib/infra';
import {HostType} from '@/lib/services/host/types';
import {
  ONBOARDING_STEP_IDS,
  type OnboardingPath,
  type OnboardingPersistedState,
  type OnboardingStepId,
  type StepCheckResult,
} from './types';

export type HostAgentSnapshot = {
  id: number;
  name: string;
  hostType?: string;
  isOnline: boolean;
  agentReady: boolean;
};

export function isK8sHostType(hostType?: string | null): boolean {
  return (hostType || '').trim() === HostType.KUBERNETES;
}

export function isHostAgentReady(host: {
  host_type?: string;
  hostType?: string;
  is_online?: boolean;
  isOnline?: boolean;
  status?: string;
  agent_status?: string;
  agentStatus?: string;
}): boolean {
  const explicitOnline = host.is_online ?? host.isOnline;
  const online =
    explicitOnline !== undefined
      ? Boolean(explicitOnline)
      : host.status === 'connected';
  const hostType = (host.host_type ?? host.hostType ?? '').trim();
  if (hostType === HostType.KUBERNETES || hostType === HostType.DOCKER) {
    return online;
  }
  const installed =
    (host.agent_status ?? host.agentStatus) === 'installed';
  return online && installed;
}

export function shouldEvaluateOnboardingProgress(
  state: Pick<OnboardingPersistedState, 'path' | 'finished'>,
): boolean {
  return !!state.path && !state.finished;
}

export function shouldBindOnboardingTargetCluster(
  currentTargetClusterId: number | null | undefined,
  clusterId: number,
): boolean {
  if (!Number.isFinite(clusterId) || clusterId <= 0) {
    return false;
  }
  return currentTargetClusterId !== clusterId;
}

export type ClusterNodeSnapshot = {
  hostId: number;
  hostName: string;
  isOnline: boolean;
  processRunning: boolean;
};

export type LocalPackageSnapshot = {
  version: string;
  isLocal: boolean;
};

export type LocalPluginSnapshot = {
  name: string;
  version: string;
  selectedProfileKeys?: string[];
};

export type JobSnapshot = {
  id: number;
  clusterId?: number | null;
  status: string;
};

export type ClusterRef = {
  id: number;
  name?: string;
  infraType?: string | null;
  k8sHostId?: number | null;
};

export type CompletionInput = {
  path: OnboardingPath;
  state: OnboardingPersistedState;
  localPackages: LocalPackageSnapshot[];
  localPlugins: LocalPluginSnapshot[];
  hosts: HostAgentSnapshot[];
  clusters: ClusterRef[];
  targetNodes: ClusterNodeSnapshot[];
  resolvedTargetClusterId: number | null;
  targetAmbiguous?: boolean;
  clusterHealthyEnough: boolean;
  jobs: JobSnapshot[];
  hostsFetchFailed?: boolean;
  clusterStatusFailed?: boolean;
  packagesFetchFailed?: boolean;
  pluginsFetchFailed?: boolean;
};

export function isK8sOnboardingContext(input: {
  hosts: HostAgentSnapshot[];
  clusters: ClusterRef[];
  resolvedTargetClusterId: number | null;
}): boolean {
  if (input.resolvedTargetClusterId != null) {
    const target = input.clusters.find(
      (c) => c.id === input.resolvedTargetClusterId,
    );
    if (target) {
      return isK8sInfra(target.infraType);
    }
  }
  if (
    input.clusters.length > 0 &&
    input.clusters.every((c) => isK8sInfra(c.infraType))
  ) {
    return true;
  }
  if (
    input.hosts.length > 0 &&
    input.hosts.every((h) => isK8sHostType(h.hostType))
  ) {
    return true;
  }
  return false;
}

export function normalizeInventoryVersion(
  version: string | null | undefined,
): string {
  return String(version || '')
    .trim()
    .replace(/^v/i, '');
}

export function findReadyInventoryCombo(
  localPackages: LocalPackageSnapshot[],
  localPlugins: LocalPluginSnapshot[],
):
  | {ok: true; version: string; pluginNames: string[]}
  | {
      ok: false;
      reason: 'package_missing' | 'plugin_missing';
    } {
  const localVersions = [
    ...new Set(
      localPackages
        .filter((p) => p.isLocal && normalizeInventoryVersion(p.version))
        .map((p) => normalizeInventoryVersion(p.version)),
    ),
  ];
  if (localVersions.length === 0) {
    return {ok: false, reason: 'package_missing'};
  }
  for (const version of localVersions) {
    const plugins = localPlugins.filter(
      (p) => normalizeInventoryVersion(p.version) === version,
    );
    if (plugins.length > 0) {
      return {
        ok: true,
        version,
        pluginNames: [...new Set(plugins.map((p) => p.name))],
      };
    }
  }
  return {ok: false, reason: 'plugin_missing'};
}

export function resolveOnboardingTargetCluster(
  state: OnboardingPersistedState,
  clusters: ClusterRef[],
): {
  clusterId: number | null;
  ambiguous: boolean;
  clearStaleBinding: boolean;
} {
  const ids = new Set(clusters.map((c) => c.id));
  if (state.targetClusterId != null) {
    if (ids.has(state.targetClusterId)) {
      return {
        clusterId: state.targetClusterId,
        ambiguous: false,
        clearStaleBinding: false,
      };
    }
    if (clusters.length === 1) {
      return {
        clusterId: clusters[0]!.id,
        ambiguous: false,
        clearStaleBinding: true,
      };
    }
    if (clusters.length === 0) {
      return {clusterId: null, ambiguous: false, clearStaleBinding: true};
    }
    return {clusterId: null, ambiguous: true, clearStaleBinding: true};
  }
  if (clusters.length === 0) {
    return {clusterId: null, ambiguous: false, clearStaleBinding: false};
  }
  if (clusters.length === 1) {
    return {
      clusterId: clusters[0]!.id,
      ambiguous: false,
      clearStaleBinding: false,
    };
  }
  return {clusterId: null, ambiguous: true, clearStaleBinding: false};
}

export function stepsForPath(path: OnboardingPath): OnboardingStepId[] {
  if (path === 'new') {
    return [
      ONBOARDING_STEP_IDS.resources,
      ONBOARDING_STEP_IDS.hostsAgents,
      ONBOARDING_STEP_IDS.cluster,
      ONBOARDING_STEP_IDS.firstScript,
    ];
  }
  return [
    ONBOARDING_STEP_IDS.hostsAgents,
    ONBOARDING_STEP_IDS.cluster,
    ONBOARDING_STEP_IDS.firstScript,
  ];
}

export function evaluateResources(
  localPackages: LocalPackageSnapshot[],
  localPlugins: LocalPluginSnapshot[],
  options?: {
    packagesFetchFailed?: boolean;
    pluginsFetchFailed?: boolean;
    k8sImageMode?: boolean;
  },
): StepCheckResult {
  const id = ONBOARDING_STEP_IDS.resources;
  if (options?.k8sImageMode) {
    return {
      id,
      status: 'complete',
      meta: {
        k8sImageReady: true,
      },
    };
  }
  if (options?.packagesFetchFailed) {
    return {id, status: 'error', errorMessage: 'packages_fetch_failed'};
  }
  if (options?.pluginsFetchFailed) {
    return {id, status: 'error', errorMessage: 'plugins_fetch_failed'};
  }
  const combo = findReadyInventoryCombo(localPackages, localPlugins);
  if (!combo.ok) {
    return {
      id,
      status: 'incomplete',
      errorMessage: combo.reason,
    };
  }
  return {
    id,
    status: 'complete',
    meta: {
      matchedVersion: combo.version,
      pluginCount: combo.pluginNames.length,
    },
  };
}

export function evaluateHostsAgents(
  hosts: HostAgentSnapshot[],
  targetNodes: ClusterNodeSnapshot[],
  resolvedTargetClusterId: number | null,
  options?: {
    hostsFetchFailed?: boolean;
    clusterStatusFailed?: boolean;
    targetCluster?: ClusterRef | null;
  },
): StepCheckResult {
  const id = ONBOARDING_STEP_IDS.hostsAgents;
  if (options?.hostsFetchFailed) {
    return {id, status: 'error', errorMessage: 'hosts_fetch_failed'};
  }
  if (resolvedTargetClusterId != null && options?.clusterStatusFailed) {
    return {id, status: 'error', errorMessage: 'cluster_status_failed'};
  }

  let scopeIds: number[];
  if (resolvedTargetClusterId != null) {
    scopeIds = [
      ...new Set(targetNodes.map((n) => n.hostId).filter((hid) => hid > 0)),
    ];
    const fallbackK8sHostId = options?.targetCluster?.k8sHostId;
    if (
      scopeIds.length === 0 &&
      typeof fallbackK8sHostId === 'number' &&
      fallbackK8sHostId > 0
    ) {
      scopeIds = [fallbackK8sHostId];
    }
    if (scopeIds.length === 0) {
      return {id, status: 'incomplete', errorMessage: 'bound_nodes_empty'};
    }
  } else {
    scopeIds = hosts.map((h) => h.id);
    if (scopeIds.length === 0) {
      return {id, status: 'incomplete', errorMessage: 'hosts_missing'};
    }
  }

  const byId = new Map(hosts.map((h) => [h.id, h]));
  const missing: string[] = [];
  for (const hostId of scopeIds) {
    const host = byId.get(hostId);
    if (!host) {
      missing.push(`#${hostId}`);
      continue;
    }
    if (!host.agentReady) {
      missing.push(host.name || `#${hostId}`);
    }
  }
  if (missing.length > 0) {
    return {
      id,
      status: 'incomplete',
      missing,
      errorMessage: 'hosts_not_connected',
    };
  }
  return {id, status: 'complete'};
}

export function evaluateCluster(
  resolvedTargetClusterId: number | null,
  targetNodes: ClusterNodeSnapshot[],
  clusterHealthyEnough: boolean,
  options?: {
    clusterStatusFailed?: boolean;
    targetAmbiguous?: boolean;
    targetCluster?: ClusterRef | null;
  },
): StepCheckResult {
  const id = ONBOARDING_STEP_IDS.cluster;
  if (options?.targetAmbiguous) {
    return {id, status: 'incomplete', errorMessage: 'cluster_ambiguous'};
  }
  if (resolvedTargetClusterId == null) {
    return {id, status: 'incomplete', errorMessage: 'target_unbound'};
  }
  if (options?.clusterStatusFailed) {
    return {id, status: 'error', errorMessage: 'cluster_status_failed'};
  }
  if (isK8sAppTemplateInfra(options?.targetCluster?.infraType)) {
    if (!clusterHealthyEnough) {
      return {
        id,
        status: 'incomplete',
        errorMessage: 'k8s_template_not_ready',
      };
    }
    return {
      id,
      status: 'complete',
      meta: {k8sAppTemplate: true},
    };
  }
  if (targetNodes.length === 0) {
    return {id, status: 'incomplete', errorMessage: 'nodes_empty'};
  }
  const allRunning = targetNodes.every((n) => n.processRunning && n.isOnline);
  const notRunning = targetNodes.filter((n) => !n.processRunning || !n.isOnline);
  if (!allRunning || notRunning.length > 0 || !clusterHealthyEnough) {
    return {
      id,
      status: 'incomplete',
      missing:
        notRunning.length > 0
          ? notRunning.map((n) => n.hostName || `#${n.hostId}`)
          : undefined,
      errorMessage: 'nodes_not_ready',
    };
  }
  return {id, status: 'complete'};
}

export function evaluateFirstScript(
  resolvedTargetClusterId: number | null,
  jobs: JobSnapshot[],
  options?: {targetAmbiguous?: boolean},
): StepCheckResult {
  const id = ONBOARDING_STEP_IDS.firstScript;
  if (options?.targetAmbiguous) {
    return {id, status: 'incomplete', errorMessage: 'cluster_ambiguous'};
  }
  if (resolvedTargetClusterId == null) {
    return {id, status: 'incomplete', errorMessage: 'target_unbound'};
  }
  const ok = jobs.some((job) => {
    if (job.clusterId !== resolvedTargetClusterId) {
      return false;
    }
    const status = (job.status || '').toLowerCase();
    return status === 'running' || status === 'success';
  });
  if (!ok) {
    return {id, status: 'incomplete', errorMessage: 'job_not_running_or_success'};
  }
  return {id, status: 'complete'};
}

export function evaluateAllSteps(input: CompletionInput): StepCheckResult[] {
  const targetCluster =
    input.resolvedTargetClusterId != null
      ? (input.clusters.find((c) => c.id === input.resolvedTargetClusterId) ??
          null)
      : null;
  const k8sImageMode = isK8sOnboardingContext({
    hosts: input.hosts,
    clusters: input.clusters,
    resolvedTargetClusterId: input.resolvedTargetClusterId,
  });
  const ids = stepsForPath(input.path);
  return ids.map((stepId) => {
    switch (stepId) {
      case ONBOARDING_STEP_IDS.resources:
        return evaluateResources(input.localPackages, input.localPlugins, {
          packagesFetchFailed: input.packagesFetchFailed,
          pluginsFetchFailed: input.pluginsFetchFailed,
          k8sImageMode,
        });
      case ONBOARDING_STEP_IDS.hostsAgents:
        return evaluateHostsAgents(
          input.hosts,
          input.targetNodes,
          input.resolvedTargetClusterId,
          {
            hostsFetchFailed: input.hostsFetchFailed,
            clusterStatusFailed: input.clusterStatusFailed,
            targetCluster,
          },
        );
      case ONBOARDING_STEP_IDS.cluster:
        return evaluateCluster(
          input.resolvedTargetClusterId,
          input.targetNodes,
          input.clusterHealthyEnough,
          {
            clusterStatusFailed: input.clusterStatusFailed,
            targetAmbiguous: input.targetAmbiguous,
            targetCluster,
          },
        );
      case ONBOARDING_STEP_IDS.firstScript:
        return evaluateFirstScript(
          input.resolvedTargetClusterId,
          input.jobs,
          {targetAmbiguous: input.targetAmbiguous},
        );
      default:
        return {id: stepId, status: 'incomplete'};
    }
  });
}

export function completedIdsFromResults(results: StepCheckResult[]): string[] {
  return results.filter((r) => r.status === 'complete').map((r) => r.id);
}

export function isPathFullyComplete(results: StepCheckResult[]): boolean {
  return (
    results.length > 0 &&
    results.every((r) => r.status === 'complete') &&
    !results.some((r) => r.status === 'error')
  );
}
