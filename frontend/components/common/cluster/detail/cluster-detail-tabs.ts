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

export type ClusterDetailTab =
  | 'overview'
  | 'nodes'
  | 'configs'
  | 'plugins'
  | 'runtime'
  | 'ops';

export type RuntimeSubView = 'checkpoint' | 'imap' | 'proxy' | 'webui';
export type OpsSubView = 'guard' | 'diagnostics' | 'upgrades';

export const CLUSTER_DETAIL_TABS: readonly ClusterDetailTab[] = [
  'overview',
  'nodes',
  'configs',
  'plugins',
  'runtime',
  'ops',
] as const;

export interface ResolvedClusterDetailRoute {
  tab: ClusterDetailTab;
  runtimeView: RuntimeSubView;
  opsView: OpsSubView;
  isLegacy: boolean;
}

export function shouldAutoLoadRuntimeStorageList(
  isKubernetes: boolean,
  spec?: {
    enabled?: boolean;
    external?: boolean;
    storage_type?: string | null;
  } | null,
): boolean {
  if (!spec?.enabled) {
    return false;
  }
  if (!isKubernetes) {
    return true;
  }
  const storageType = (spec.storage_type || '').trim().toUpperCase();
  return Boolean(spec.external) && storageType === 'S3';
}

function resolveRuntimeView(
  view: string | null,
  hasWebUI: boolean,
): RuntimeSubView {
  if (view === 'imap' || view === 'proxy') {
    return view;
  }
  if (view === 'webui' && hasWebUI) {
    return 'webui';
  }
  return 'checkpoint';
}

function resolveOpsView(view: string | null): OpsSubView {
  if (view === 'diagnostics' || view === 'upgrades') {
    return view;
  }
  return 'guard';
}

export function resolveClusterDetailRoute(
  tabParam: string | null,
  viewParam: string | null,
  hasWebUI = false,
): ResolvedClusterDetailRoute {
  switch (tabParam) {
    case 'overview':
    case 'nodes':
    case 'configs':
    case 'plugins':
      return {
        tab: tabParam,
        runtimeView: resolveRuntimeView(viewParam, hasWebUI),
        opsView: resolveOpsView(viewParam),
        isLegacy: false,
      };
    case 'runtime':
      return {
        tab: 'runtime',
        runtimeView: resolveRuntimeView(viewParam, hasWebUI),
        opsView: 'guard',
        isLegacy: false,
      };
    case 'ops':
      return {
        tab: 'ops',
        runtimeView: 'checkpoint',
        opsView: resolveOpsView(viewParam),
        isLegacy: false,
      };
    case 'storage':
      return {
        tab: 'runtime',
        runtimeView: viewParam === 'imap' ? 'imap' : 'checkpoint',
        opsView: 'guard',
        isLegacy: true,
      };
    case 'proxy':
      return {
        tab: 'runtime',
        runtimeView: 'proxy',
        opsView: 'guard',
        isLegacy: true,
      };
    case 'webui':
      return {
        tab: 'runtime',
        runtimeView: hasWebUI ? 'webui' : 'checkpoint',
        opsView: 'guard',
        isLegacy: true,
      };
    case 'monitoring':
      return {
        tab: 'ops',
        runtimeView: 'checkpoint',
        opsView: 'guard',
        isLegacy: true,
      };
    case 'diagnostics':
      return {
        tab: 'ops',
        runtimeView: 'checkpoint',
        opsView: 'diagnostics',
        isLegacy: true,
      };
    case 'upgrades':
      return {
        tab: 'ops',
        runtimeView: 'checkpoint',
        opsView: 'upgrades',
        isLegacy: true,
      };
    default:
      return {
        tab: 'overview',
        runtimeView: 'checkpoint',
        opsView: 'guard',
        isLegacy: false,
      };
  }
}

export interface LegacyClusterRouteRewrite {
  tab: ClusterDetailTab;
  view: string;
}

export function getLegacyClusterRouteRewrite(
  rawTab: string | null,
  resolved: ResolvedClusterDetailRoute,
  options: {clusterDataReady: boolean},
): LegacyClusterRouteRewrite | null {
  if (!resolved.isLegacy) {
    return null;
  }
  if (rawTab === 'webui' && !options.clusterDataReady) {
    return null;
  }
  if (resolved.tab === 'runtime') {
    return {tab: 'runtime', view: resolved.runtimeView};
  }
  if (resolved.tab === 'ops') {
    return {tab: 'ops', view: resolved.opsView};
  }
  return null;
}
