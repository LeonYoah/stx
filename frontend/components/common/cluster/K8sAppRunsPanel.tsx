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

import {useCallback, useEffect, useState} from 'react';
import Link from 'next/link';
import {useTranslations} from 'next-intl';
import {AnimatedRefreshCwIcon as RefreshCw} from '@/components/icons/animated';
import {Button} from '@/components/arc/button/button';
import {EmptyState} from '@/components/arc/empty-state/empty-state';
import {SoftChip, TableCard, TruncatedText} from '@/components/common/layout';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import services from '@/lib/services';
import {resolveK8sPhaseTone} from '@/lib/k8s-pod-status';
import type {K8sAppRunInfo} from '@/lib/services/cluster/types';
import {formatDateTimeMinuteTz} from '@/lib/timezone';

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

function readPositiveId(...values: unknown[]): number | null {
  for (const value of values) {
    if (typeof value === 'number' && Number.isFinite(value) && value > 0) {
      return value;
    }
  }
  return null;
}

function readCount(...values: unknown[]): number {
  for (const value of values) {
    if (typeof value === 'number' && Number.isFinite(value) && value >= 0) {
      return value;
    }
  }
  return 0;
}

const TERMINAL_RUN_STATES = new Set([
  'SUCCEEDED',
  'SUCCESS',
  'COMPLETED',
  'FAILED',
  'ERROR',
  'CANCELED',
  'CANCELLED',
  'STOPPED',
]);

function isTerminalRunState(state: string): boolean {
  return TERMINAL_RUN_STATES.has(state.trim().toUpperCase());
}

function formatRunWorkers(
  state: string,
  runningWorkers: number,
  totalWorkers: number,
  configuredWorkers: number,
): string {
  if (totalWorkers > 0) {
    return `${runningWorkers} / ${totalWorkers}`;
  }
  if (!isTerminalRunState(state)) {
    return `${runningWorkers} / ${configuredWorkers}`;
  }
  return configuredWorkers > 0 ? String(configuredWorkers) : '-';
}

function resolveRunState(run: K8sAppRunInfo): string {
  const k8sState = readNonEmptyString(run.k8s_state);
  if (k8sState && k8sState.toUpperCase() !== 'UNKNOWN') {
    return k8sState;
  }
  const status = readNonEmptyString(run.status);
  if (status) {
    return status;
  }
  const phase = readNonEmptyString(run.phase);
  if (phase) {
    return phase;
  }
  return k8sState;
}

export function K8sAppRunsPanel({clusterId}: {clusterId: number}) {
  const t = useTranslations();
  const [runs, setRuns] = useState<K8sAppRunInfo[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const safeRuns = Array.isArray(runs)
    ? runs.filter((item): item is K8sAppRunInfo =>
        Boolean(item && typeof item === 'object'),
      )
    : [];

  const loadRuns = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const items = await services.cluster.listK8sApplications(clusterId);
      setRuns(Array.isArray(items) ? items : []);
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setLoading(false);
    }
  }, [clusterId]);

  useEffect(() => {
    void loadRuns();
  }, [loadRuns]);

  return (
    <div className='min-w-0 space-y-3' data-testid='k8s-app-runs-panel'>
      <div className='flex items-center justify-between gap-2'>
        <h3 className='text-sm font-medium text-foreground'>
          {t('cluster.k8s.appRunsTitle')}
        </h3>
        <Button
          type='button'
          size='sm'
          variant='secondary'
          loading={loading}
          onClick={() => void loadRuns()}
        >
          <RefreshCw className='size-3.5' aria-hidden />
          {t('common.refresh')}
        </Button>
      </div>

      <TableCard
        loading={loading}
        hasData={safeRuns.length > 0}
        skeletonColumns={6}
        skeletonRows={3}
        error={error}
        onRetry={() => void loadRuns()}
        bodyClassName='min-w-0'
        empty={
          <EmptyState
            title={t('cluster.k8s.appRunsTitle')}
            description={t('cluster.k8s.appRunsEmpty')}
          />
        }
      >
        <div
          className='w-full min-w-0 overflow-x-auto'
          data-testid='k8s-app-runs-table-scroll'
        >
          <Table className='[&_tr]:border-b-[0.5px] [&_tr]:border-border/70'>
            <TableHeader>
              <TableRow>
                <TableHead className='h-9 px-2.5 pl-4 text-xs'>
                  {t('cluster.k8s.appRunId')}
                </TableHead>
                <TableHead className='h-9 px-2.5 text-xs'>
                  {t('cluster.k8s.appRunJobName')}
                </TableHead>
                <TableHead className='h-9 px-2.5 text-xs'>
                  {t('cluster.k8s.appRunPhase')}
                </TableHead>
                <TableHead className='h-9 px-2.5 text-xs'>
                  {t('cluster.k8s.appRunMaster')}
                </TableHead>
                <TableHead className='h-9 px-2.5 text-center text-xs'>
                  {t('cluster.k8s.appRunWorkers')}
                </TableHead>
                <TableHead className='h-9 px-2.5 pr-4 text-right text-xs'>
                  {t('cluster.updatedAt')}
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {safeRuns.map((run, index) => {
                const appId = readNonEmptyString(run.application_id);
                const namespace = readNonEmptyString(run.namespace);
                const jobName = readNonEmptyString(run.job_name);
                const ephemeralClusterId = readPositiveId(
                  run.cluster_id,
                  run.ephemeral_cluster_id,
                );
                const syncJobId = readPositiveId(
                  run.source_job_instance_id,
                  run.job_id,
                );
                const state = resolveRunState(run);
                const failureMessage = readNonEmptyString(
                  run.failure_reason,
                  run.message,
                );
                const masterPodName = readNonEmptyString(
                  run.master_pod_name,
                  run.master_pod,
                );
                const masterMeta = readNonEmptyString(
                  run.master_pod_ip,
                  run.master_phase,
                );
                const runningWorkers = readCount(
                  run.running_workers,
                  run.worker_ready,
                );
                const totalWorkers = readCount(
                  run.total_workers,
                  run.worker_pods,
                );
                const configuredWorkers = readCount(run.configured_workers);
                const workerDisplay = formatRunWorkers(
                  state,
                  runningWorkers,
                  totalWorkers,
                  configuredWorkers,
                );
                const displayTimestamp = readNonEmptyString(
                  run.finished_at,
                  run.created_at,
                  run.started_at,
                );
                const rowKey = ephemeralClusterId
                  ? `${ephemeralClusterId}-${appId || index}`
                  : appId || `run-${index}`;

                return (
                  <TableRow key={rowKey}>
                    <TableCell className='px-2.5 py-2 pl-4 font-mono text-xs'>
                      {appId && ephemeralClusterId ? (
                        <Link
                          href={`/clusters/${ephemeralClusterId}`}
                          className='inline-block max-w-[168px] align-middle text-primary underline-offset-2 hover:underline'
                        >
                          <TruncatedText
                            text={appId}
                            mono
                            className='max-w-[168px] text-primary'
                          />
                        </Link>
                      ) : appId ? (
                        <TruncatedText
                          text={appId}
                          mono
                          className='max-w-[168px]'
                        />
                      ) : (
                        '-'
                      )}
                    </TableCell>
                    <TableCell className='px-2.5 py-2 font-mono text-xs text-muted-foreground'>
                      {jobName || syncJobId || namespace ? (
                        <div className='flex max-w-[120px] flex-col gap-0.5'>
                          {jobName ? (
                            <TruncatedText
                              text={jobName}
                              mono
                              className='max-w-[120px] text-xs'
                            />
                          ) : null}
                          {syncJobId ? (
                            <Link
                              href={`/workbench?job=${syncJobId}`}
                              aria-label={`${t('cluster.k8s.appOpenSourceJob')} #${syncJobId}`}
                              className='text-primary tabular-nums underline-offset-2 hover:underline'
                            >
                              #{syncJobId}
                            </Link>
                          ) : null}
                          {namespace ? (
                            <TruncatedText
                              text={namespace}
                              mono
                              className='max-w-[120px] text-[11px] text-muted-foreground'
                            />
                          ) : null}
                        </div>
                      ) : (
                        '-'
                      )}
                    </TableCell>
                    <TableCell className='px-2.5 py-2'>
                      <div className='flex flex-col items-start gap-1'>
                        <SoftChip tone={resolveK8sPhaseTone(state)}>
                          {state || '-'}
                        </SoftChip>
                        {failureMessage ? (
                          <TruncatedText
                            text={failureMessage}
                            className='max-w-[152px] text-xs text-rose-600 dark:text-rose-400'
                          />
                        ) : null}
                      </div>
                    </TableCell>
                    <TableCell className='px-2.5 py-2 font-mono text-xs'>
                      {masterPodName || masterMeta ? (
                        <div className='flex max-w-[172px] flex-col gap-0.5'>
                          <TruncatedText
                            text={masterPodName}
                            mono
                            className='max-w-[172px] text-xs'
                          />
                          {masterMeta ? (
                            <span className='text-[11px] text-muted-foreground tabular-nums'>
                              {masterMeta}
                            </span>
                          ) : null}
                        </div>
                      ) : (
                        '-'
                      )}
                    </TableCell>
                    <TableCell className='px-2.5 py-2 text-center font-mono text-xs tabular-nums'>
                      {workerDisplay}
                    </TableCell>
                    <TableCell className='px-2.5 py-2 pr-4 text-right text-xs whitespace-nowrap text-muted-foreground tabular-nums'>
                      {displayTimestamp
                        ? formatDateTimeMinuteTz(displayTimestamp)
                        : '-'}
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        </div>
      </TableCard>
    </div>
  );
}
