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

import {
  CheckCircle2,
  ChevronDown,
  CircleAlert,
  CircleDashed,
  Loader2,
  XCircle,
} from 'lucide-react';
import {useTranslations} from 'next-intl';
import {Button} from '@/components/ui/button';
import {Popover, PopoverContent, PopoverTrigger} from '@/components/ui/popover';
import {Progress} from '@/components/ui/progress';
import {TruncatedText} from '@/components/common/layout';
import {cn} from '@/lib/utils';
import type {
  SyncAnalysisSnapshot,
  SyncValidationCheck,
} from '@/lib/services/sync';

type NodeTone = 'pending' | 'running' | 'success' | 'failed' | 'warning' | 'muted';

export function resolveAnalysisNodeTone(status: string): NodeTone {
  switch (status) {
    case 'success':
      return 'success';
    case 'failed':
      return 'failed';
    case 'incomplete':
    case 'warning':
      return 'warning';
    case 'running':
      return 'running';
    case 'cancelled':
    case 'skipped':
      return 'muted';
    default:
      return 'pending';
  }
}

const statusLabelKeys: Record<string, string> = {
  pending: 'connectionTestStatusPending',
  running: 'analysisStatusRunning',
  success: 'analysisStatusSuccess',
  failed: 'connectionTestStatusFailed',
  incomplete: 'connectionTestStatusIncomplete',
  warning: 'connectionTestStatusIncomplete',
  cancelled: 'connectionTestStatusCancelled',
  skipped: 'connectionTestStatusSkipped',
};

const connectionStatusLabelKeys: Record<string, string> = {
  ...statusLabelKeys,
  running: 'connectionTestStatusRunning',
  success: 'connectionTestStatusSuccess',
};

const toneClassNames: Record<NodeTone, string> = {
  pending: 'text-muted-foreground',
  running: 'text-primary',
  success: 'text-emerald-600 dark:text-emerald-400',
  failed: 'text-red-600 dark:text-red-400',
  warning: 'text-amber-600 dark:text-amber-400',
  muted: 'text-muted-foreground',
};

function NodeStatusIcon({tone}: {tone: NodeTone}) {
  const className = cn('size-3.5 shrink-0', toneClassNames[tone]);
  switch (tone) {
    case 'running':
      return <Loader2 className={cn(className, 'animate-spin')} />;
    case 'success':
      return <CheckCircle2 className={className} />;
    case 'failed':
      return <XCircle className={className} />;
    case 'warning':
      return <CircleAlert className={className} />;
    default:
      return <CircleDashed className={className} />;
  }
}

function formatSeconds(durationMs: number): string {
  return (durationMs / 1000).toFixed(1);
}

function nodeTableChecked(node: SyncValidationCheck): number {
  const total = node.table_total ?? 0;
  return Math.min(node.table_checked ?? node.table_verified ?? 0, total);
}

export function summarizeAnalysisNodes(nodes: SyncValidationCheck[]) {
  let done = 0;
  const saveModeNodes = nodes.filter((node) => node.kind === 'savemode');
  const saveModeStarted = saveModeNodes.some(
    (node) => resolveAnalysisNodeTone(node.status) !== 'pending',
  );
  const tablePhase: 'schema' | 'savemode' = saveModeStarted
    ? 'savemode'
    : 'schema';
  let tableTotal = 0;
  let tableChecked = 0;
  for (const node of nodes) {
    const tone = resolveAnalysisNodeTone(node.status);
    if (tone !== 'pending' && tone !== 'running') {
      done += 1;
    }
    if ((node.kind === 'savemode') !== saveModeStarted) {
      continue;
    }
    tableTotal += node.table_total ?? 0;
    tableChecked += nodeTableChecked(node);
  }
  return {done, total: nodes.length, tableTotal, tableChecked, tablePhase};
}

function NodeRow({
  node,
  connectionTest,
}: {
  node: SyncValidationCheck;
  connectionTest: boolean;
}) {
  const t = useTranslations('workbenchStudio');
  const tone = resolveAnalysisNodeTone(node.status);
  const total = node.table_total ?? 0;
  const checked = nodeTableChecked(node);
  const labels = connectionTest ? connectionStatusLabelKeys : statusLabelKeys;
  const statusKey = labels[node.status] ?? 'connectionTestStatusPending';
  const name = node.connector_type || node.node_id;
  return (
    <li className='flex min-w-0 flex-col gap-1.5 py-2'>
      <div className='flex min-w-0 items-center gap-2'>
        <NodeStatusIcon tone={tone} />
        <TruncatedText
          className='min-w-0 flex-1 text-sm font-medium'
          text={
            node.kind === 'savemode'
              ? t('analysisNodeSaveMode', {name})
              : name
          }
        />
        {total > 0 ? (
          <span className='shrink-0 whitespace-nowrap text-xs tabular-nums text-muted-foreground'>
            {t('connectionTestTables', {checked, total})}
          </span>
        ) : null}
        {node.duration_ms ? (
          <span className='shrink-0 whitespace-nowrap text-xs tabular-nums text-muted-foreground'>
            {t('connectionTestDuration', {seconds: formatSeconds(node.duration_ms)})}
          </span>
        ) : null}
        <span
          className={cn(
            'shrink-0 whitespace-nowrap text-xs font-medium',
            toneClassNames[tone],
          )}
        >
          {t(statusKey)}
        </span>
      </div>
      {total > 0 && tone === 'running' ? (
        <Progress
          aria-label={t('connectionTestTables', {checked, total})}
          className='h-1'
          value={(checked / total) * 100}
        />
      ) : null}
    </li>
  );
}

export function StudioAnalysisProgress({
  title,
  snapshot,
  elapsedSeconds,
  cancelRequested = false,
  onCancel,
}: {
  title: string;
  snapshot: SyncAnalysisSnapshot | null;
  elapsedSeconds: number;
  cancelRequested?: boolean;
  onCancel: () => void;
}) {
  const t = useTranslations('workbenchStudio');
  const cancelling = cancelRequested || snapshot?.status === 'cancel_requested';
  const nodes = snapshot?.nodes ?? [];
  const summary = summarizeAnalysisNodes(nodes);
  const progressValue =
    summary.tableTotal > 0
      ? (summary.tableChecked / summary.tableTotal) * 100
      : summary.total > 0
        ? (summary.done / summary.total) * 100
        : 0;
  return (
    <div
      aria-live='polite'
      className='flex h-10 min-w-0 shrink-0 items-center gap-2 rounded-lg border border-primary/20 bg-primary/5 px-3 text-sm shadow-sm'
      data-testid='studio-analysis-progress'
      role='status'
    >
      <Loader2 className='size-4 shrink-0 animate-spin text-primary' />
      <span className='min-w-0 truncate font-medium text-primary'>{title}</span>
      {summary.total > 0 ? (
        <span className='shrink-0 whitespace-nowrap text-xs tabular-nums text-muted-foreground'>
          {t('analysisNodesDone', {done: summary.done, total: summary.total})}
        </span>
      ) : (
        <span className='min-w-0 truncate text-xs text-muted-foreground'>
          {t('connectionTestPreparing')}
        </span>
      )}
      {summary.tableTotal > 0 ? (
        <span className='hidden shrink-0 whitespace-nowrap text-xs tabular-nums text-muted-foreground sm:inline'>
          {t(
            summary.tablePhase === 'savemode'
              ? 'analysisSaveModeTables'
              : 'connectionTestTables',
            {checked: summary.tableChecked, total: summary.tableTotal},
          )}
        </span>
      ) : null}
      <Progress
        aria-label={title}
        className='hidden h-1 w-24 min-w-12 shrink md:block lg:w-40'
        value={progressValue}
      />
      <span className='shrink-0 whitespace-nowrap text-xs tabular-nums text-muted-foreground'>
        {t('connectionTestElapsed', {seconds: elapsedSeconds})}
      </span>
      <div className='ml-auto flex shrink-0 items-center gap-1.5'>
        {nodes.length > 0 ? (
          <Popover>
            <PopoverTrigger asChild>
              <Button
                className='h-7 shrink-0 gap-1 px-2 text-xs'
                size='sm'
                variant='ghost'
              >
                {t('analysisDetails')}
                <ChevronDown className='size-3.5' />
              </Button>
            </PopoverTrigger>
            <PopoverContent
              align='end'
              className='w-[min(28rem,calc(100vw-2rem))] p-0'
            >
              <div className='border-b border-border/60 px-3 py-2 text-xs font-medium text-muted-foreground'>
                {title}
              </div>
              <ul
                className='max-h-72 divide-y divide-border/60 overflow-y-auto px-3'
                data-testid='studio-analysis-progress-nodes'
              >
                {nodes.map((node) => (
                  <NodeRow
                    connectionTest={snapshot?.kind === 'connection_test'}
                    key={`${node.kind ?? ''}:${node.node_id}`}
                    node={node}
                  />
                ))}
              </ul>
            </PopoverContent>
          </Popover>
        ) : null}
        <Button
          className='h-7 shrink-0 px-2 text-xs'
          disabled={cancelling}
          onClick={onCancel}
          size='sm'
          variant='outline'
        >
          {cancelling ? <Loader2 className='size-3.5 animate-spin' /> : null}
          {cancelling ? t('connectionTestCancelling') : t('analysisCancel')}
        </Button>
      </div>
    </div>
  );
}
