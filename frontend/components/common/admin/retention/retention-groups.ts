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

import type {
  RetentionDomainInfo,
  RetentionDomainKey,
} from '@/lib/services/admin/retention.service';
import type {DiagnosticsInspectionCleanupSettings} from '@/lib/services/diagnostics/types';
import type {SyncJobCleanupSettings} from '@/lib/services/sync';
import type {RetentionRule} from './RetentionRuleEditor';

export type RetentionGroupKey = 'audit' | 'monitoring' | 'diagnostics' | 'jobs';
export type RetentionAdvancedGroupKey = Exclude<RetentionGroupKey, 'jobs'>;

export interface RetentionGroupConfig {
  key: RetentionGroupKey;
  domains: readonly RetentionDomainKey[];
  includesInspections?: boolean;
  includesJobs?: boolean;
}

export const RETENTION_GROUPS: readonly RetentionGroupConfig[] = [
  {
    key: 'audit',
    domains: ['audit_logs', 'command_logs'],
  },
  {
    key: 'monitoring',
    domains: ['alert_history', 'notification_deliveries', 'process_events'],
  },
  {
    key: 'diagnostics',
    domains: ['error_diagnostics'],
    includesInspections: true,
  },
  {
    key: 'jobs',
    domains: [],
    includesJobs: true,
  },
];

export const DEFAULT_RETENTION_DAYS = 90;

export function getRetentionGroup(
  key: RetentionGroupKey,
): RetentionGroupConfig {
  const match = RETENTION_GROUPS.find((group) => group.key === key);
  return match ?? RETENTION_GROUPS[0];
}

export function sameRetentionRule(a: RetentionRule, b: RetentionRule): boolean {
  return a.mode === b.mode && (a.mode !== 'custom' || a.days === b.days);
}

export function jobRuleOf(settings: SyncJobCleanupSettings): RetentionRule {
  if (!settings.enabled) {
    return {mode: 'never', days: settings.retention_days};
  }
  return {
    mode: settings.follow_default_days ? 'inherit' : 'custom',
    days: settings.retention_days,
  };
}

export function inspectionRuleOf(
  settings: DiagnosticsInspectionCleanupSettings,
): RetentionRule {
  if (settings.follow_default_days) {
    return {mode: 'inherit', days: settings.retention_days};
  }
  if (settings.retention_days === 0 && settings.max_reports === 0) {
    return {mode: 'never', days: 0};
  }
  return {mode: 'custom', days: settings.retention_days};
}

export function resolveUnifiedRule(
  rules: readonly RetentionRule[],
): RetentionRule | null {
  if (rules.length === 0) {
    return null;
  }
  const [first, ...rest] = rules;
  return rest.every((rule) => sameRetentionRule(rule, first)) ? first : null;
}

export function summarizeDomainRuns(items: readonly RetentionDomainInfo[]): {
  lastRunAt: string | null;
  lastDeleted: number;
} {
  let lastRunAt: string | null = null;
  let lastRunMs = -1;
  let lastDeleted = 0;
  for (const item of items) {
    lastDeleted += item.last_deleted ?? 0;
    if (!item.last_run_at) {
      continue;
    }
    const ms = Date.parse(item.last_run_at);
    if (!Number.isNaN(ms) && ms >= lastRunMs) {
      lastRunMs = ms;
      lastRunAt = item.last_run_at;
    } else if (lastRunAt === null) {
      lastRunAt = item.last_run_at;
    }
  }
  return {lastRunAt, lastDeleted};
}
