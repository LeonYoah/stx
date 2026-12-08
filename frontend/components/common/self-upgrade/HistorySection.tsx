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

import {useState} from 'react';
import {useTranslations} from 'next-intl';
import {ChevronDown, CircleAlert, CircleX, Clock3, History} from 'lucide-react';
import {AnimatedRefreshCwIcon as RefreshCw} from '@/components/icons/animated';
import {Button} from '@/components/arc/button/button';
import {EmptyState} from '@/components/arc/empty-state/empty-state';
import {CollapsiblePanel} from '@/components/common/layout/CollapsiblePanel';
import {TruncatedText} from '@/components/common/layout/TruncatedText';
import {Badge} from '@/components/ui/badge';
import type {UpgradeHistoryRecord} from '@/lib/services/self-upgrade';
import {formatDateTimeMinuteTz} from '@/lib/timezone';
import {cn} from '@/lib/utils';
import {AgentNodeList} from './AgentNodesPanel';
import {
  ExecutionModeBadge,
  ProcessRestartList,
  translateSafe,
  type SelfUpgradeTranslator,
} from './shared';

const MODE_KEYS: Record<string, string> = {
  online: 'modeOnline',
  offline: 'modeOffline',
  agent_rollout: 'modeAgentRollout',
};

const DEPLOYMENT_KEYS: Record<string, string> = {
  host: 'hostMode',
  docker: 'dockerMode',
  kubernetes: 'kubernetesMode',
};

function formatModeLabel(mode: string | undefined, t: SelfUpgradeTranslator): string {
  const value = mode || 'online';
  const key = MODE_KEYS[value];
  return key ? translateSafe(t, key, value) : value;
}

function formatDeploymentLabel(
  deployment: string | undefined,
  t: SelfUpgradeTranslator,
): string {
  const value = deployment || 'host';
  const key = DEPLOYMENT_KEYS[value];
  return key ? translateSafe(t, key, value) : value;
}

export interface HistorySectionProps {
  history: UpgradeHistoryRecord[];
  historyError: string | null;
  retryingHistory: boolean;
  onRetryHistory: () => void | Promise<void>;
}

export function HistorySection({
  history,
  historyError,
  retryingHistory,
  onRetryHistory,
}: HistorySectionProps) {
  const t = useTranslations('selfUpgrade');
  const [expandedRecordId, setExpandedRecordId] = useState<string | null>(null);

  return (
    <section
      className='overflow-hidden border border-border bg-card'
      style={{borderRadius: 'var(--radius-panel)'}}
    >
      <div className='flex flex-wrap items-center justify-between gap-2 border-b-[0.5px] border-border/80 px-5 py-3.5'>
        <div className='flex items-center gap-2'>
          <History className='size-4 text-muted-foreground' aria-hidden />
          <h2 className='text-sm font-semibold text-foreground'>
            {t('historyCard')}
          </h2>
        </div>
        {history.length > 0 ? (
          <Badge variant='outline' className='text-xs font-normal tabular-nums'>
            {history.length}
          </Badge>
        ) : null}
      </div>

      {historyError && history.length === 0 ? (
        <div className='px-5 py-6'>
          <EmptyState
            icon={<CircleAlert className='size-6 text-destructive' aria-hidden />}
            title={t('historyLoadFailed')}
            description={t('historyLoadFailedDesc')}
            action={
              <Button
                type='button'
                size='sm'
                variant='secondary'
                loading={retryingHistory}
                onClick={() => void onRetryHistory()}
              >
                <RefreshCw className='size-3.5' />
                {t('retry')}
              </Button>
            }
          />
        </div>
      ) : history.length === 0 ? (
        <div className='px-5 py-6'>
          <EmptyState
            icon={<History className='size-6' aria-hidden />}
            title={t('historyEmpty')}
            description={t('historyEmptyDesc')}
          />
        </div>
      ) : (
        <div className='divide-y-[0.5px] divide-border/70'>
          {history.map((record) => {
            const isExpanded = expandedRecordId === record.id;
            const isSuccess = record.status === 'succeeded';
            const isRolledBack = record.status === 'rolled_back';
            const durationLabel = Number.isFinite(record.duration_ms)
              ? `${(record.duration_ms / 1000).toFixed(1)}s`
              : '—';
            const hasDetails =
              Boolean(record.steps?.length) ||
              Boolean(record.restarts?.length) ||
              Boolean(record.agent_nodes?.length);

            return (
              <div
                key={record.id}
                className='px-5 py-3.5 transition-colors hover:bg-muted/20 space-y-2'
              >
                <div className='flex flex-wrap items-center justify-between gap-2'>
                  <div className='flex flex-wrap items-center gap-2'>
                    <span className='font-mono tabular-nums text-xs font-semibold px-2 py-0.5 rounded-md bg-muted/60 text-foreground'>
                      v{record.from_version || '1.0.0'} → v{record.target_version}
                    </span>
                    <ExecutionModeBadge
                      mode={record.execution_mode}
                      dryRun={record.dry_run}
                      t={t}
                    />
                    <Badge variant='outline' className='text-xs font-normal'>
                      {formatModeLabel(record.mode, t)}
                    </Badge>
                    <Badge variant='outline' className='text-xs font-normal'>
                      {formatDeploymentLabel(record.deployment_type, t)}
                    </Badge>
                  </div>

                  <div className='flex flex-wrap items-center gap-2 ml-auto'>
                    <span className='text-xs text-muted-foreground inline-flex items-center gap-1 tabular-nums'>
                      <Clock3 className='size-3.5' aria-hidden />
                      {durationLabel}
                    </span>
                    <span className='text-xs text-muted-foreground tabular-nums'>
                      {record.completed_at
                        ? formatDateTimeMinuteTz(record.completed_at, {fallback: '—'})
                        : '—'}
                    </span>
                    <Badge
                      variant='outline'
                      className={cn(
                        'text-xs font-medium',
                        isSuccess &&
                          'bg-emerald-500/10 text-emerald-700 dark:text-emerald-400 border-emerald-500/20',
                        isRolledBack &&
                          'bg-amber-500/10 text-amber-700 dark:text-amber-400 border-amber-500/20',
                        !isSuccess &&
                          !isRolledBack &&
                          'bg-destructive/10 text-destructive border-destructive/20',
                      )}
                    >
                      {isSuccess && record.dry_run
                        ? t('historyDryRunDone')
                        : isSuccess
                          ? t('statusSucceeded')
                          : isRolledBack
                            ? t('historyRolledBack')
                            : t('statusFailed')}
                    </Badge>
                    {hasDetails ? (
                      <Button
                        type='button'
                        variant='ghost'
                        size='sm'
                        iconOnly
                        aria-label={t('historyToggleDetails')}
                        aria-expanded={isExpanded}
                        onClick={() =>
                          setExpandedRecordId(isExpanded ? null : record.id)
                        }
                      >
                        <ChevronDown
                          className={cn(
                            'size-3.5 transition-transform duration-200 ease-[cubic-bezier(0.22,1,0.36,1)] motion-reduce:transition-none',
                            isExpanded && 'rotate-180',
                          )}
                          aria-hidden
                        />
                      </Button>
                    ) : null}
                  </div>
                </div>

                {record.failure_step || record.failure_reason ? (
                  <div className='rounded-lg bg-destructive/10 px-3 py-2 text-xs text-destructive flex items-start gap-2'>
                    <CircleX className='size-3.5 shrink-0 mt-0.5' aria-hidden />
                    <div className='min-w-0 break-words'>
                      <span className='font-semibold'>
                        {t('historyFailedStep')}: {record.failure_step}
                      </span>
                      {record.failure_reason ? (
                        <span className='ml-1.5 opacity-90'>
                          {record.failure_reason}
                        </span>
                      ) : null}
                      {isRolledBack ? (
                        <span className='ml-2 font-medium text-amber-700 dark:text-amber-400'>
                          ({t('historyRolledBack')})
                        </span>
                      ) : null}
                    </div>
                  </div>
                ) : null}

                {hasDetails ? (
                  <CollapsiblePanel
                    open={isExpanded}
                    className='border-t-[0.5px] border-border/70 pt-3 mt-2 space-y-3'
                  >
                    {record.steps && record.steps.length > 0 ? (
                      <div className='grid gap-1.5 sm:grid-cols-2 text-xs'>
                        {record.steps.map((st) => (
                          <div
                            key={st.code}
                            className={cn(
                              'min-w-0 rounded-lg px-2.5 py-1.5 flex items-center justify-between gap-2',
                              st.status === 'succeeded' && 'bg-emerald-500/10',
                              st.status === 'failed' && 'bg-destructive/10',
                              st.status !== 'succeeded' &&
                                st.status !== 'failed' &&
                                'bg-muted/35 text-muted-foreground',
                            )}
                          >
                            <TruncatedText
                              text={st.label || st.code}
                              className='min-w-0 flex-1 font-medium'
                            />
                            <Badge
                              variant='outline'
                              className='text-xs font-normal shrink-0'
                            >
                              {st.status === 'succeeded'
                                ? t('stepDone')
                                : st.status === 'failed'
                                  ? t('stepFailed')
                                  : st.status === 'partial'
                                    ? t('stepPartial')
                                    : t('stepPending')}
                            </Badge>
                          </div>
                        ))}
                      </div>
                    ) : null}
                    <ProcessRestartList restarts={record.restarts} t={t} />
                    {record.agent_nodes && record.agent_nodes.length > 0 ? (
                      <AgentNodeList nodes={record.agent_nodes} />
                    ) : null}
                  </CollapsiblePanel>
                ) : null}
              </div>
            );
          })}
        </div>
      )}
    </section>
  );
}
