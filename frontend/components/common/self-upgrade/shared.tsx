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

'use client';

import type {useTranslations} from 'next-intl';
import {Badge} from '@/components/ui/badge';
import {TruncatedText} from '@/components/common/layout/TruncatedText';
import type {
  ProcessRestart,
  StatusResponse,
} from '@/lib/services/self-upgrade';
import {cn} from '@/lib/utils';

export type SelfUpgradeAction =
  | 'check'
  | 'download'
  | 'import'
  | 'dry_run'
  | 'apply'
  | 'rollout'
  | 'cancel'
  | null;

export type SelfUpgradeTranslator = ReturnType<typeof useTranslations>;

export function translateSafe(
  t: SelfUpgradeTranslator,
  key: string,
  fallback: string,
): string {
  const hasFn = (t as {has?: (k: string) => boolean}).has;
  if (typeof hasFn === 'function') {
    return hasFn(key) ? t(key) : fallback;
  }
  return t(key);
}

export function normalizeVersion(version: string): string {
  const trimmed = version.trim();
  return /^[vV]\d/.test(trimmed) ? trimmed.slice(1) : trimmed;
}

export function statusPillClass(status: string): string {
  switch (status) {
    case 'available':
    case 'staged':
      return 'bg-primary/10 text-primary border-primary/20';
    case 'up_to_date':
    case 'succeeded':
      return 'bg-emerald-500/10 text-emerald-700 dark:text-emerald-400 border-emerald-500/20';
    case 'staging':
    case 'upgrading':
    case 'checking':
      return 'bg-amber-500/10 text-amber-700 dark:text-amber-400 border-amber-500/20';
    case 'failed':
      return 'bg-destructive/10 text-destructive border-destructive/20';
    default:
      return 'bg-muted text-muted-foreground border-border';
  }
}

export type StageBlockKind =
  | 'docker'
  | 'kubernetes'
  | 'upgrading'
  | 'staging'
  | 'completed'
  | 'checkFirst'
  | 'alreadyStaged';

export const STAGE_BLOCK_REASON_KEY: Record<
  Exclude<StageBlockKind, 'staging'>,
  string
> = {
  docker: 'dockerStageDisabled',
  kubernetes: 'kubernetesStageDisabled',
  upgrading: 'blockedUpgrading',
  completed: 'blockedCompleted',
  checkFirst: 'blockedCheckFirst',
  alreadyStaged: 'blockedAlreadyStaged',
};

export function isHostUpgradeSucceeded(
  status: StatusResponse | null | undefined,
): boolean {
  return (
    status?.overall_status === 'succeeded' &&
    status.active_task?.kind !== 'agent_rollout' &&
    !status.update_available
  );
}

export function stageBlockKind(
  status: StatusResponse | null | undefined,
  newerThanStaged: boolean,
): StageBlockKind | null {
  if (status?.deployment_type === 'docker') {
    return 'docker';
  }
  if (status?.deployment_type === 'kubernetes') {
    return 'kubernetes';
  }
  if (status?.overall_status === 'upgrading') {
    return 'upgrading';
  }
  if (status?.stage.status === 'staging') {
    return 'staging';
  }
  if (isHostUpgradeSucceeded(status)) {
    return 'completed';
  }
  if (!status?.checked || !status.update_available) {
    return 'checkFirst';
  }
  if (status.stage.status === 'staged' && !newerThanStaged) {
    return 'alreadyStaged';
  }
  return null;
}

export function offlineStageBlockKind(
  status: StatusResponse | null | undefined,
): Exclude<StageBlockKind, 'checkFirst' | 'alreadyStaged'> | null {
  if (status?.deployment_type === 'docker') {
    return 'docker';
  }
  if (status?.deployment_type === 'kubernetes') {
    return 'kubernetes';
  }
  if (status?.overall_status === 'upgrading') {
    return 'upgrading';
  }
  if (status?.stage.status === 'staging') {
    return 'staging';
  }
  if (isHostUpgradeSucceeded(status)) {
    return 'completed';
  }
  return null;
}

export function ExecutionModeBadge({
  mode,
  dryRun,
  t,
}: {
  mode?: string;
  dryRun?: boolean;
  t: SelfUpgradeTranslator;
}) {
  if (!mode && !dryRun) {
    return null;
  }
  const isDryRun = dryRun || mode === 'dry_run';
  return (
    <Badge
      variant='outline'
      data-testid='execution-mode-badge'
      className={cn(
        'text-xs font-normal',
        isDryRun
          ? 'bg-sky-500/10 text-sky-700 dark:text-sky-400 border-sky-500/20'
          : 'bg-primary/10 text-primary border-primary/20',
      )}
    >
      {isDryRun ? t('modeDryRun') : t('modeApply')}
    </Badge>
  );
}

const RESTART_STATUS_KEYS: Record<string, string> = {
  planned: 'restartPlanned',
  pending: 'restartPending',
  restarting: 'restartRestarting',
  restarted: 'restartRestarted',
  rolled_back: 'restartRolledBack',
  failed: 'restartFailed',
  skipped: 'restartSkipped',
};

export function ProcessRestartList({
  restarts,
  t,
}: {
  restarts?: ProcessRestart[];
  t: SelfUpgradeTranslator;
}) {
  if (!restarts?.length) {
    return null;
  }
  return (
    <div className='space-y-2' data-testid='process-restarts'>
      <div className='text-xs font-medium text-muted-foreground'>
        {t('restartsTitle')}
      </div>
      <div className='divide-y-[0.5px] divide-border/70 rounded-lg bg-muted/30 text-xs'>
        {restarts.map((r) => {
          const statusKey = RESTART_STATUS_KEYS[r.status];
          const label = statusKey ? translateSafe(t, statusKey, r.status) : r.status;
          return (
            <div
              key={r.component}
              className='flex flex-wrap items-center gap-2 px-3 py-2'
            >
              <div className='min-w-0 flex-1 space-y-0.5'>
                <div className='font-medium'>
                  {r.component === 'frontend'
                    ? t('componentFrontend')
                    : t('componentControlPlane')}
                  {r.strategy ? (
                    <span className='ml-1.5 font-normal text-muted-foreground'>
                      ({r.strategy})
                    </span>
                  ) : null}
                </div>
                {r.message ? (
                  <TruncatedText
                    text={r.message}
                    className='text-muted-foreground'
                  />
                ) : null}
              </div>
              {r.old_pid || r.new_pid ? (
                <span className='font-mono tabular-nums text-muted-foreground shrink-0'>
                  PID {r.old_pid || '—'} → {r.new_pid || '—'}
                </span>
              ) : null}
              <Badge
                variant='outline'
                className={cn(
                  'text-xs font-normal shrink-0',
                  r.status === 'restarted' &&
                    'bg-emerald-500/10 text-emerald-700 dark:text-emerald-400 border-emerald-500/20',
                  (r.status === 'rolled_back' || r.status === 'restarting') &&
                    'bg-amber-500/10 text-amber-700 dark:text-amber-400 border-amber-500/20',
                  r.status === 'failed' &&
                    'bg-destructive/10 text-destructive border-destructive/20',
                )}
              >
                {label}
              </Badge>
            </div>
          );
        })}
      </div>
    </div>
  );
}
