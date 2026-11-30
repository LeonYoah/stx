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

import type {
  AvailableVersions,
  SeaTunnelVersionCapabilities,
} from '@/lib/services/installer/types';

export const DEFAULT_SEATUNNEL_INSTALL_DIR_TEMPLATE =
  '/opt/seatunnel-{version}';
export const DEFAULT_SEATUNNEL_DOC_VERSION = '2.3.13';

type SeatunnelVersionMetadata = Partial<
  Pick<AvailableVersions, 'versions' | 'local_packages' | 'recommended_version'>
>;

/**
 * 合并本地安装包与可用版本目录，去重并按版本号降序排列，确保内网手动上传的新版本或自定义版本始终可选。
 * Merge local packages with catalog versions, deduplicate, and sort descending so manually uploaded intranet or custom builds are always selectable.
 */
export function resolveSelectableSeatunnelVersions(
  metadata?: SeatunnelVersionMetadata | null,
  extraVersions?: readonly (string | undefined | null)[],
): string[] {
  const unique = new Set<string>();
  const add = (value?: string | null) => {
    const trimmed = String(value || '').trim();
    if (trimmed) {
      unique.add(trimmed);
    }
  };

  for (const pkg of metadata?.local_packages || []) {
    add(pkg?.version);
  }
  for (const version of metadata?.versions || []) {
    add(version);
  }
  for (const extra of extraVersions || []) {
    add(extra);
  }
  if (unique.size === 0) {
    add(metadata?.recommended_version);
  }

  return Array.from(unique).sort((a, b) => {
    const cmp = compareSeatunnelVersions(b, a);
    return cmp !== 0 ? cmp : a.localeCompare(b);
  });
}

/**
 * 解析默认选中的 SeaTunnel 版本：存在本地安装包时优先选最新本地版本（内网即选即装），否则选最新可用版本。
 * Resolve the default SeaTunnel version: prefer the newest local package when present (ready offline), otherwise pick the newest available version.
 */
export function resolveSeatunnelVersion(
  metadata?: SeatunnelVersionMetadata | null,
): string {
  const localVersions = resolveSelectableSeatunnelVersions({
    local_packages: metadata?.local_packages,
  });
  if (localVersions.length > 0) {
    return localVersions[0];
  }
  const catalogVersions = resolveSelectableSeatunnelVersions({
    versions: metadata?.versions,
  });
  if (catalogVersions.length > 0) {
    return catalogVersions[0];
  }
  return metadata?.recommended_version?.trim() || '';
}

/**
 * 解析集群升级的默认目标版本：优先选严格高于当前版本的最新本地安装包，其次选严格高于当前版本的最新可用版本，避免默认选中当前版本触发 same_version 阻断。
 * Resolve the default upgrade target version: prefer the newest local package strictly newer than currentVersion, then the newest catalog version strictly newer than currentVersion, avoiding same_version precheck blocks.
 */
export function resolveUpgradeTargetVersion(
  metadata?: SeatunnelVersionMetadata | null,
  currentVersion?: string | null,
): string {
  const current = String(currentVersion || '').trim();
  if (current) {
    const newerLocal = resolveSelectableSeatunnelVersions({
      local_packages: metadata?.local_packages,
    }).find((version) => compareSeatunnelVersions(version, current) > 0);
    if (newerLocal) {
      return newerLocal;
    }
    const newerCatalog = resolveSelectableSeatunnelVersions({
      versions: metadata?.versions,
    }).find((version) => compareSeatunnelVersions(version, current) > 0);
    if (newerCatalog) {
      return newerCatalog;
    }
  }
  return resolveSeatunnelVersion(metadata);
}

export function buildSeatunnelInstallDir(version?: string): string {
  return version
    ? `/opt/seatunnel-${version}`
    : DEFAULT_SEATUNNEL_INSTALL_DIR_TEMPLATE;
}

export function buildSeatunnelConnectorDocsUrl(
  version?: string,
  locale?: string,
): string {
  const normalizedVersion = version?.trim() || DEFAULT_SEATUNNEL_DOC_VERSION;
  const localePrefix = locale === 'zh' ? '/zh-CN' : '';
  return `https://seatunnel.apache.org${localePrefix}/docs/${normalizedVersion}/connectors/`;
}

export function compareSeatunnelVersions(v1?: string, v2?: string): number {
  const parts1 = String(v1 || '').trim().split('.');
  const parts2 = String(v2 || '').trim().split('.');
  const maxLen = Math.max(parts1.length, parts2.length);

  const parsePart = (part?: string): [number, string] => {
    const value = String(part || '').trim();
    if (!value) {
      return [0, ''];
    }
    const suffixIndex = value.indexOf('-');
    if (suffixIndex === -1) {
      return [Number.parseInt(value, 10) || 0, ''];
    }
    return [
      Number.parseInt(value.slice(0, suffixIndex), 10) || 0,
      value.slice(suffixIndex),
    ];
  };

  for (let index = 0; index < maxLen; index += 1) {
    const [n1, s1] = parsePart(parts1[index]);
    const [n2, s2] = parsePart(parts2[index]);
    if (n1 !== n2) {
      return n1 > n2 ? 1 : -1;
    }
    if (s1 !== s2) {
      if (!s1) {
        return 1;
      }
      if (!s2) {
        return -1;
      }
      return s1 > s2 ? 1 : -1;
    }
  }

  return 0;
}

export function isSeatunnelVersionAtLeast(version: string | undefined, baseline: string): boolean {
  return compareSeatunnelVersions(version, baseline) >= 0;
}

export function supportsAppMasterHttpV2(version?: string): boolean {
  const trimmed = String(version || '')
    .trim()
    .replace(/^v/, '')
    .split(/[-+]/)[0];
  if (!trimmed || !/^\d+\.\d+(?:\.\d+)?$/.test(trimmed)) {
    return false;
  }
  return compareSeatunnelVersions(trimmed, '3.1.0') > 0;
}

export function defaultAppEnableHazelcastRestV1(version?: string): boolean {
  const trimmed = String(version || '')
    .trim()
    .replace(/^v/, '')
    .split(/[-+]/)[0];
  if (!trimmed) {
    return true;
  }
  return !supportsAppMasterHttpV2(trimmed);
}

export function supportsSeatunnelEventChannel(version?: string): boolean {
  const trimmed = String(version || '').trim();
  return Boolean(trimmed) && isSeatunnelVersionAtLeast(trimmed, '2.3.12');
}

export function needsImapCheckpointMonitorWorkaround(version?: string | null): boolean {
  return String(version || '').trim().replace(/^v/i, '') === '2.3.13';
}

export function nextEventChannelEnabled(
  supported: boolean,
  current: boolean,
  userSet: boolean,
): boolean {
  if (!supported) {
    return false;
  }
  if (userSet) {
    return current;
  }
  return true;
}

export function resolveSeatunnelVersionCapabilities(
  metadata?: Pick<AvailableVersions, 'version_capabilities'> | null,
  version?: string,
): SeaTunnelVersionCapabilities | null {
  if (!metadata || !version) {
    return null;
  }
  return metadata.version_capabilities?.[version] ?? null;
}

export const SEATUNNEL_MAX_SUPPORTED_JAVA_VERSION = 23;

export interface SeatunnelJavaRequirement {
  minSupported: number;
  recommended: number[];
  maxRecommended: number;
  maxSupported: number;
}

export type SeatunnelJavaCapabilitiesHint = Pick<
  SeaTunnelVersionCapabilities,
  'min_java_version' | 'recommended_java_versions' | 'max_recommended_java_version'
>;

export function resolveSeatunnelJavaRequirement(
  version?: string,
  capabilities?: SeatunnelJavaCapabilitiesHint | null,
): SeatunnelJavaRequirement {
  if (capabilities && capabilities.min_java_version > 0) {
    const recommended = capabilities.recommended_java_versions?.length
      ? [...capabilities.recommended_java_versions]
      : [capabilities.min_java_version];
    return {
      minSupported: capabilities.min_java_version,
      recommended,
      maxRecommended:
        capabilities.max_recommended_java_version || Math.max(...recommended),
      maxSupported: SEATUNNEL_MAX_SUPPORTED_JAVA_VERSION,
    };
  }
  if (version?.trim() && isSeatunnelVersionAtLeast(version, '3.1.0')) {
    return {
      minSupported: 11,
      recommended: [11, 17],
      maxRecommended: 17,
      maxSupported: SEATUNNEL_MAX_SUPPORTED_JAVA_VERSION,
    };
  }
  return {
    minSupported: 8,
    recommended: [8, 11],
    maxRecommended: 11,
    maxSupported: SEATUNNEL_MAX_SUPPORTED_JAVA_VERSION,
  };
}

export function isJavaVersionCompatible(
  version: number,
  requirement: SeatunnelJavaRequirement,
): boolean {
  return (
    version <= 0 ||
    (version >= requirement.minSupported && version <= requirement.maxSupported)
  );
}

export function sortJavaCandidatesForVersion<
  T extends {java_home: string; version: number},
>(candidates: readonly T[], requirement: SeatunnelJavaRequirement): T[] {
  const rankOf = (version: number): number => {
    if (requirement.recommended.includes(version)) {
      return 0;
    }
    if (
      version >= requirement.minSupported &&
      version <= requirement.maxSupported
    ) {
      return 1;
    }
    if (version <= 0) {
      return 2;
    }
    return 3;
  };

  return [...candidates].sort((a, b) => {
    const tierDiff = rankOf(a.version) - rankOf(b.version);
    if (tierDiff !== 0) {
      return tierDiff;
    }
    if (rankOf(a.version) === 0 && a.version !== b.version) {
      return b.version - a.version;
    }
    if (
      (rankOf(a.version) === 1 || rankOf(a.version) === 3) &&
      a.version !== b.version
    ) {
      return a.version - b.version;
    }
    return a.java_home.localeCompare(b.java_home);
  });
}

export function pickDefaultJavaCandidate<
  T extends {java_home: string; version: number},
>(candidates: readonly T[], requirement: SeatunnelJavaRequirement): T | null {
  const ordered = sortJavaCandidatesForVersion(candidates, requirement);
  return (
    ordered.find((candidate) =>
      isJavaVersionCompatible(candidate.version, requirement),
    ) ?? null
  );
}
