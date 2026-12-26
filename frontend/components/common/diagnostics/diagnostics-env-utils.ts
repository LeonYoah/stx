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
  environmentFilterToParam,
  normalizeEnvironment,
  type EnvironmentFilterValue,
} from '@/components/common/cluster/ClusterEnvironment';
import {isProduction} from '@/components/common/sync/environment';
import type {
  DiagnosticsClusterOption,
  DiagnosticsResourceCode,
  InspectionAutoPolicy,
} from '@/lib/services/diagnostics';

export type PolicyScopeMode = 'all' | 'env' | 'cluster';

export function parseEnvironmentFilter(
  value: string | null | undefined,
): EnvironmentFilterValue {
  const normalized = value?.trim().toLowerCase() ?? '';
  if (
    normalized === 'prod' ||
    normalized === 'test' ||
    normalized === 'dev' ||
    normalized === 'unset'
  ) {
    return normalized;
  }
  return 'all';
}

export function clusterMatchesEnvironment(
  cluster: Pick<DiagnosticsClusterOption, 'environment'>,
  filter: EnvironmentFilterValue,
): boolean {
  const param = environmentFilterToParam(filter);
  if (!param) {
    return true;
  }
  const normalized = normalizeEnvironment(cluster.environment);
  if (param === 'unset') {
    return normalized === '';
  }
  return normalized === param;
}

export function resolveClusterEnvironment(
  clusterOptions: DiagnosticsClusterOption[],
  clusterId?: number,
  explicitEnvironment?: string,
): string {
  const trimmed = explicitEnvironment?.trim();
  if (trimmed) {
    return trimmed;
  }
  if (!clusterId || clusterId <= 0) {
    return '';
  }
  return (
    clusterOptions.find((item) => item.cluster_id === clusterId)?.environment ??
    ''
  );
}

export function isPolicyScopeAdminLocked(
  scopeMode: PolicyScopeMode,
  environment: string | undefined,
  clusterId: number,
  clusterOptions: DiagnosticsClusterOption[],
): boolean {
  if (scopeMode === 'all') {
    return true;
  }
  if (scopeMode === 'env') {
    return isProduction({environment});
  }
  const env = resolveClusterEnvironment(clusterOptions, clusterId);
  return isProduction({environment: env});
}

export function isPolicyAdminLocked(
  policy: Pick<
    InspectionAutoPolicy,
    'cluster_id' | 'environment' | 'cluster_environment'
  >,
  clusterOptions: DiagnosticsClusterOption[],
): boolean {
  if (policy.cluster_id > 0) {
    const env = resolveClusterEnvironment(
      clusterOptions,
      policy.cluster_id,
      policy.cluster_environment,
    );
    return isProduction({environment: env});
  }
  const policyEnv = normalizeEnvironment(policy.environment);
  if (!policyEnv) {
    return true;
  }
  return policyEnv === 'prod';
}

export type StwRiskResourceCode = 'thread_dump' | 'jvm_dump';

export function getStwRiskResourceNames(
  resources?: DiagnosticsResourceCode[] | null,
  options?: {
    includeThreadDump?: boolean;
    includeJvmDump?: boolean;
    withThreadDump?: boolean;
  },
): StwRiskResourceCode[] {
  const list = new Set<StwRiskResourceCode>();
  if (
    resources?.includes('thread_dump') ||
    options?.includeThreadDump ||
    options?.withThreadDump
  ) {
    list.add('thread_dump');
  }
  if (resources?.includes('jvm_dump') || options?.includeJvmDump) {
    list.add('jvm_dump');
  }
  return Array.from(list);
}

export function formatStwRiskResourceLabels(
  codes: StwRiskResourceCode[],
  labels: Record<StwRiskResourceCode, string>,
): string {
  return codes.map((code) => labels[code]).join(', ');
}

export function hasStwRisk(
  resources?: DiagnosticsResourceCode[] | null,
  options?: {
    includeThreadDump?: boolean;
    includeJvmDump?: boolean;
    withThreadDump?: boolean;
  },
): boolean {
  return getStwRiskResourceNames(resources, options).length > 0;
}
