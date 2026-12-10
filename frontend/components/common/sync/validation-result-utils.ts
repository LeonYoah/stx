/**
 * Licensed to the Apache Software Foundation (ASF) under one or more
 * contributor license agreements.  See the NOTICE file distributed with
 * this work for additional information regarding copyright ownership.
 * The ASF licenses this file to You under the Apache License, Version 2.0
 * (the "License"); you may not use this file except in compliance with
 * the License.  You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

import type {SyncPluginType, SyncValidationCheck} from '@/lib/services/sync';
import {extractPluginBlockSnapshots} from './sync-option-rule-assist';

export type CheckBucket = 'failed' | 'warning' | 'success' | 'other';
export type CheckFilterStatus = 'all' | 'failed' | 'warning' | 'success' | 'other';
export type CheckViewMode = 'grouped' | 'flat';

export interface IndexedValidationCheck {
  check: SyncValidationCheck;
  index: number;
  bucket: CheckBucket;
  editorLine: number | null;
}

export interface ValidationTargetGroup {
  key: string;
  target: string;
  items: IndexedValidationCheck[];
  failedCount: number;
  warningCount: number;
  successCount: number;
  totalDurationMs: number;
  hasIssues: boolean;
}

const BUCKET_PRIORITY: Record<CheckBucket, number> = {
  failed: 0,
  warning: 1,
  other: 2,
  success: 3,
};

export function classifyCheckBucket(check: SyncValidationCheck): CheckBucket {
  const status = (check.status || '').toLowerCase();
  const severity = (check.severity || '').toLowerCase();
  if (status === 'failed' || severity === 'error') {
    return 'failed';
  }
  if (
    status === 'incomplete' ||
    status === 'warning' ||
    severity === 'warning'
  ) {
    return 'warning';
  }
  if (status === 'success') {
    return 'success';
  }
  return 'other';
}

export function sortChecksBySeverity(
  items: readonly IndexedValidationCheck[],
): IndexedValidationCheck[] {
  return [...items].sort((a, b) => {
    const rankDiff = BUCKET_PRIORITY[a.bucket] - BUCKET_PRIORITY[b.bucket];
    return rankDiff !== 0 ? rankDiff : a.index - b.index;
  });
}

export function hasSharedTargets(
  checks: readonly SyncValidationCheck[],
): boolean {
  const seen = new Set<string>();
  for (const check of checks) {
    const normalized = (check.target || '').trim();
    if (!normalized) {
      continue;
    }
    if (seen.has(normalized)) {
      return true;
    }
    seen.add(normalized);
  }
  return false;
}

export function shouldDefaultGroupByTarget(
  checks: readonly SyncValidationCheck[],
): boolean {
  return checks.length >= 6 && hasSharedTargets(checks);
}

export function groupChecksByTarget(
  items: readonly IndexedValidationCheck[],
): ValidationTargetGroup[] {
  const groups = new Map<string, ValidationTargetGroup>();
  for (const item of items) {
    const target = (item.check.target || '').trim();
    const key = target || '__no_target__';
    let group = groups.get(key);
    if (!group) {
      group = {
        key,
        target,
        items: [],
        failedCount: 0,
        warningCount: 0,
        successCount: 0,
        totalDurationMs: 0,
        hasIssues: false,
      };
      groups.set(key, group);
    }
    group.items.push(item);
    if (item.bucket === 'failed') {
      group.failedCount += 1;
      group.hasIssues = true;
    } else if (item.bucket === 'warning') {
      group.warningCount += 1;
      group.hasIssues = true;
    } else if (item.bucket === 'success') {
      group.successCount += 1;
    }
    if (typeof item.check.duration_ms === 'number' && item.check.duration_ms > 0) {
      group.totalDurationMs += item.check.duration_ms;
    }
  }

  return Array.from(groups.values())
    .map((group) => ({
      ...group,
      items: sortChecksBySeverity(group.items),
    }))
    .sort((a, b) => {
      if (a.failedCount > 0 !== b.failedCount > 0) {
        return a.failedCount > 0 ? -1 : 1;
      }
      if (a.warningCount > 0 !== b.warningCount > 0) {
        return a.warningCount > 0 ? -1 : 1;
      }
      return 0;
    });
}

export function formatCheckDuration(
  durationMs: number | undefined,
  formatSeconds: (seconds: string) => string,
): string | null {
  if (typeof durationMs !== 'number' || !Number.isFinite(durationMs) || durationMs <= 0) {
    return null;
  }
  if (durationMs < 1000) {
    return `${Math.round(durationMs)} ms`;
  }
  return formatSeconds((durationMs / 1000).toFixed(1));
}

function normalizeSectionType(raw: string): SyncPluginType | null {
  const lower = raw.trim().toLowerCase();
  if (lower === 'source' || lower === 'transform' || lower === 'sink' || lower === 'catalog') {
    return lower;
  }
  if (lower === 'savemode') {
    return 'sink';
  }
  return null;
}

function parseNodeLocator(check: SyncValidationCheck): {
  section: SyncPluginType | null;
  index: number | null;
  connectorName: string | null;
} {
  const nodeId = (check.node_id || '').trim();
  const connector = (check.connector_type || '').trim();

  const idMatch = nodeId.match(/^(source|transform|sink|catalog|savemode)-(\d+)$/i);
  const bracketMatch = connector.match(
    /^(source|transform|sink|catalog)\[(\d+)\](?:-(.+))?$/i,
  );

  const section =
    normalizeSectionType(check.kind || '') ??
    (idMatch ? normalizeSectionType(idMatch[1]) : null) ??
    (bracketMatch ? normalizeSectionType(bracketMatch[1]) : null);

  const index = idMatch
    ? Number.parseInt(idMatch[2], 10)
    : bracketMatch
      ? Number.parseInt(bracketMatch[2], 10)
      : null;

  const connectorName = bracketMatch?.[3]?.trim() || (connector && !bracketMatch ? connector : null);

  return {
    section,
    index: index !== null && Number.isFinite(index) ? index : null,
    connectorName,
  };
}

export function findCheckEditorLine(
  content: string,
  check: SyncValidationCheck,
): number | null {
  if (!content.trim()) {
    return null;
  }
  const snapshots = extractPluginBlockSnapshots(content);
  if (snapshots.length === 0) {
    return null;
  }

  const {section, index, connectorName} = parseNodeLocator(check);
  const candidates = section
    ? snapshots.filter((item) => item.pluginType === section)
    : snapshots;

  if (index !== null && index >= 0 && index < candidates.length) {
    return candidates[index].startLine;
  }

  if (connectorName) {
    const lowerName = connectorName.toLowerCase();
    const byFactory = candidates.find(
      (item) => item.factoryIdentifier.toLowerCase() === lowerName,
    );
    if (byFactory) {
      return byFactory.startLine;
    }
  }

  const target = (check.target || '').trim();
  if (target) {
    const byTarget = candidates.find((item) =>
      Object.values(item.values).some(
        (val) => typeof val === 'string' && val.includes(target),
      ),
    );
    if (byTarget) {
      return byTarget.startLine;
    }
  }

  return null;
}
