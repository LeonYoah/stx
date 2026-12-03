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

import {CheckCircle2, CircleAlert, CircleDashed, Loader2, XCircle} from 'lucide-react';
import {useTranslations} from 'next-intl';
import {Button} from '@/components/ui/button';
import {Progress} from '@/components/ui/progress';
import {TruncatedText} from '@/components/common/layout';
import {cn} from '@/lib/utils';
import type {
  SyncConnectionTestSnapshot,
  SyncValidationCheck,
} from '@/lib/services/sync';

type NodeTone = 'pending' | 'running' | 'success' | 'failed' | 'warning' | 'muted';

function resolveNodeTone(status: string): NodeTone {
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
  running: 'connectionTestStatusRunning',
  success: 'connectionTestStatusSuccess',
  failed: 'connectionTestStatusFailed',
  incomplete: 'connectionTestStatusIncomplete',
  warning: 'connectionTestStatusIncomplete',
  cancelled: 'connectionTestStatusCancelled',
  skipped: 'connectionTestStatusSkipped',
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

function NodeRow({node}: {node: SyncValidationCheck}) {
  const t = useTranslations('workbenchStudio');
  const tone = resolveNodeTone(node.status);
  const total = node.table_total ?? 0;
  const checked = Math.min(node.table_checked ?? 0, total);
  const statusKey = statusLabelKeys[node.status] ?? 'connectionTestStatusPending';
  return (
    <li className='flex min-w-0 flex-col gap-1.5 py-2'>
      <div className='flex min-w-0 items-center gap-2'>
        <NodeStatusIcon tone={tone} />
        <TruncatedText
          className='min-w-0 flex-1 text-sm font-medium'
          text={node.connector_type || node.node_id}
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

export function ConnectionTestProgress({
  snapshot,
  elapsedSeconds,
  onCancel,
}: {
  snapshot: SyncConnectionTestSnapshot | null;
  elapsedSeconds: number;
  onCancel: () => void;
}) {
  const t = useTranslations('workbenchStudio');
  const cancelling = snapshot?.status === 'cancel_requested';
  const nodes = snapshot?.nodes ?? [];
  return (
    <div
      aria-live='polite'
      className='flex min-w-0 flex-col rounded-lg border border-primary/20 bg-primary/5 px-3 py-2 shadow-sm'
      role='status'
    >
      <div className='flex min-w-0 items-center gap-2 text-sm'>
        <Loader2 className='size-4 shrink-0 animate-spin text-primary' />
        <span className='min-w-0 truncate font-medium text-primary'>
          {t('connectionTestProgressTitle')}
        </span>
        <span className='shrink-0 whitespace-nowrap tabular-nums text-muted-foreground'>
          {t('connectionTestElapsed', {seconds: elapsedSeconds})}
        </span>
        <Button
          className='ml-auto h-7 shrink-0 px-2 text-xs'
          disabled={!snapshot || cancelling}
          onClick={onCancel}
          size='sm'
          variant='outline'
        >
          {cancelling ? (
            <Loader2 className='size-3.5 animate-spin' />
          ) : null}
          {cancelling ? t('connectionTestCancelling') : t('connectionTestCancel')}
        </Button>
      </div>
      {nodes.length > 0 ? (
        <ul className='mt-1 max-h-56 divide-y divide-border/60 overflow-y-auto'>
          {nodes.map((node) => (
            <NodeRow key={node.node_id} node={node} />
          ))}
        </ul>
      ) : (
        <div className='mt-1 text-xs text-muted-foreground'>
          {t('connectionTestPreparing')}
        </div>
      )}
    </div>
  );
}
