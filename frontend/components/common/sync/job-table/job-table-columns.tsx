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

import {HelpCircle} from 'lucide-react';
import {Badge} from '@/components/ui/badge';
import {Checkbox} from '@/components/arc/checkbox/checkbox';
import {TruncatedText, mergeIdsIntoSelection} from '@/components/common/layout';
import {Tooltip, TooltipContent, TooltipTrigger} from '@/components/ui/tooltip';
import {Sparkline} from '@/components/charts/sparkline';
import type {SyncJobListSort, SyncJobSummary} from '@/lib/services/sync';
import {
  formatDateTimeMinuteTz,
  formatDateTimeTz,
  formatTimeTz,
} from '@/lib/timezone';
import {cn} from '@/lib/utils';
import {JobOutcomeHints} from '../JobOutcomeHints';
import {
  formatJobDateTime,
  getDisplayJobLifecycleStatus,
  getExecutionChannelLabel,
  getJobStatusBadgeClass,
  getJobStatusLabel,
  getRunModeLabel,
  isK8sApplicationJob,
} from '../sync-studio-utils';
import {JobRowActions} from './JobRowActions';
import {
  formatJobDurationSeconds,
  formatRatePair,
  formatTotalPair,
  isRunningStatus,
  jobDisplayName,
  jobDurationSeconds,
  jobListRates,
  jobTimeBounds,
  resolveJobInitiatorName,
} from './job-table-format';
import type {JobColumnDef, JobTableContext} from './types';

type CellProps = {job: SyncJobSummary; ctx: JobTableContext};

export const TIME_SORT_KEYS = [
  'started_at',
  'finished_at',
  'duration',
] as const satisfies readonly SyncJobListSort[];

function SelectAllHeader({ctx}: {ctx: JobTableContext}) {
  const selection = ctx.selection;
  if (!selection) {
    return null;
  }
  const allSelected =
    ctx.items.length > 0 &&
    ctx.items.every((job) => selection.ids.has(job.id));
  const someSelected =
    !allSelected && ctx.items.some((job) => selection.ids.has(job.id));
  return (
    <Checkbox
      checked={allSelected ? true : someSelected ? 'indeterminate' : false}
      aria-label={ctx.t('selectAll')}
      onCheckedChange={(checked) =>
        selection.onChange(
          mergeIdsIntoSelection(
            selection.ids,
            ctx.items.map((job) => job.id),
            checked === true,
          ),
        )
      }
    />
  );
}

function RowCheckbox({job, ctx}: CellProps) {
  const selection = ctx.selection;
  if (!selection) {
    return null;
  }
  return (
    <Checkbox
      checked={selection.ids.has(job.id)}
      aria-label={jobDisplayName(job)}
      onClick={(event) => event.stopPropagation()}
      onCheckedChange={(checked) => {
        const next = new Set(selection.ids);
        if (checked) {
          next.add(job.id);
        } else {
          next.delete(job.id);
        }
        selection.onChange(next);
      }}
    />
  );
}

function JobNameCell({job, ctx}: CellProps) {
  if (ctx.preset === 'task') {
    const secondary = job.engine_job_id || job.platform_job_id || '';
    return (
      <div className='flex min-w-0 max-w-[220px] flex-col'>
        <span
          className='truncate font-medium text-foreground'
          title={`#${job.id}`}
        >
          #{job.id}
        </span>
        {secondary ? (
          <TruncatedText
            text={secondary}
            mono
            className='text-[11px] text-muted-foreground'
          />
        ) : null}
      </div>
    );
  }
  const name = jobDisplayName(job);
  const engineRef = job.engine_job_id ? ` · ${job.engine_job_id}` : '';
  const taskRef =
    job.task_id > 0 ? ctx.t('taskRef', {id: job.task_id}) : `#${job.id}`;
  return (
    <div className='flex min-w-0 max-w-[280px] flex-col'>
      <TruncatedText text={name} className='font-medium text-foreground' />
      <TruncatedText
        text={`#${job.id}${engineRef}`}
        tooltip={`${taskRef}${engineRef}`}
        alwaysTooltip={job.task_id > 0}
        mono
        className='text-[11px] text-muted-foreground'
      />
    </div>
  );
}

export function RunModeCell({job, ctx}: CellProps) {
  const t = ctx.t;
  const external = job.source === 'external';
  return (
    <div className='flex items-center gap-1 whitespace-nowrap'>
      <Badge
        variant='outline'
        className='rounded-sm px-1 py-0 text-[10px]'
      >
        {t(external ? 'source.external' : 'source.stx')}
      </Badge>
      {!external && (
        <Badge
          variant='outline'
          className='rounded-sm px-1 py-0 text-[10px]'
          title={job.external_ref || undefined}
        >
          {getRunModeLabel(job, t)}
        </Badge>
      )}
      {job.mode ? (
        <Badge
          variant='outline'
          className='rounded-sm px-1.5 py-0 text-[11px]'
        >
          {t(`mode.${job.mode}`)}
        </Badge>
      ) : (
        <span className='text-muted-foreground'>-</span>
      )}
      {job.task_version > 0 ? (
        <span className='font-mono text-[10px] text-muted-foreground'>
          v{job.task_version}
        </span>
      ) : null}
      <span className='font-mono text-[10px] text-muted-foreground'>
        {getExecutionChannelLabel(job)}
      </span>
    </div>
  );
}

function StatusCell({job}: {job: SyncJobSummary}) {
  const displayStatus = getDisplayJobLifecycleStatus(job);
  return (
    <div className='flex items-center whitespace-nowrap'>
      <Badge
        variant='outline'
        className={cn(
          'rounded-sm px-2 py-0 text-[11px] leading-tight',
          getJobStatusBadgeClass(displayStatus),
        )}
      >
        {getJobStatusLabel(displayStatus)}
      </Badge>
      <JobOutcomeHints job={job} className='ml-1 align-middle' />
    </div>
  );
}

function InitiatorCell({job, ctx}: CellProps) {
  const name = resolveJobInitiatorName(
    job,
    ctx.currentUserId,
    ctx.currentUsername,
    ctx.initiatorUsers,
  );
  const isSelf =
    ctx.currentUserId !== undefined && job.created_by === ctx.currentUserId;
  return (
    <div className='flex items-center gap-1 whitespace-nowrap'>
      <span className='text-[11px] font-medium text-foreground'>{name}</span>
      {isSelf ? (
        <Badge
          variant='secondary'
          className='h-3.5 px-1 text-[9px] font-normal text-muted-foreground'
        >
          {ctx.t('you')}
        </Badge>
      ) : null}
    </div>
  );
}

function RatesCell({job, ctx}: CellProps) {
  const points = ctx.sparklines?.items[String(job.id)];
  const running = isRunningStatus(job.status);
  const {endMs} = jobTimeBounds(job);
  const duration = jobDurationSeconds(job, ctx.updatedAt);
  const rates = jobListRates(
    running,
    job.live,
    endMs !== null ? duration : 0,
  );
  return (
    <div className='flex items-center gap-2'>
      {ctx.sparklines?.source === 'prometheus' ? (
        <div className='w-24 shrink-0'>
          {points && points.length > 1 ? (
            <Sparkline
              data={points.map((point) => point[1])}
              label={ctx.t('sparklineLabel', {name: jobDisplayName(job)})}
              height={22}
              variant='area'
              interactive={false}
              color='var(--series-2)'
            />
          ) : null}
        </div>
      ) : null}
      {rates.read === undefined && rates.write === undefined ? (
        <span>-</span>
      ) : (
        <span
          className={cn(
            'whitespace-nowrap tabular-nums',
            rates.average && 'text-muted-foreground',
          )}
          title={rates.average ? ctx.t('avgRateHint') : undefined}
        >
          {rates.average ? ctx.t('avgPrefix') : ''}
          {formatRatePair(rates.read, rates.write)}
        </span>
      )}
    </div>
  );
}

function isTerminalJobStatus(status?: string): boolean {
  const value = String(status || '').trim().toLowerCase();
  return (
    value === 'success' ||
    value === 'finished' ||
    value === 'failed' ||
    value === 'canceled' ||
    value === 'cancelled' ||
    value === 'savepoint_done'
  );
}

function TotalsCell({job, ctx}: CellProps) {
  const live = job.live;
  const tableCount = live?.table_count ?? 0;
  const showK8sAppSnapshotHint =
    isK8sApplicationJob(job.submit_spec) && isTerminalJobStatus(job.status);
  return (
    <div className='flex items-center justify-end gap-1.5 whitespace-nowrap tabular-nums'>
      <span>{formatTotalPair(live?.read_total, live?.write_total)}</span>
      {showK8sAppSnapshotHint ? (
        <Tooltip>
          <TooltipTrigger asChild>
            <button
              type='button'
              aria-label={ctx.t('k8sAppSnapshotHintLabel')}
              data-testid={`${ctx.testIdPrefix}-k8s-app-snapshot-hint-${job.id}`}
              className='inline-flex shrink-0 items-center text-muted-foreground/70 transition-colors hover:text-foreground focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring'
              onClick={(event) => event.stopPropagation()}
            >
              <HelpCircle className='size-3' aria-hidden />
            </button>
          </TooltipTrigger>
          <TooltipContent side='top' className='max-w-xs whitespace-normal text-xs leading-relaxed'>
            {ctx.t('k8sAppSnapshotHint')}
          </TooltipContent>
        </Tooltip>
      ) : null}
      {tableCount > 1 ? (
        <Tooltip>
          <TooltipTrigger asChild>
            <Badge
              variant='outline'
              className='cursor-pointer rounded-sm border-border/60 bg-muted/50 px-1 py-0 font-sans text-[10px] text-muted-foreground transition-colors hover:bg-muted'
              data-testid={`${ctx.testIdPrefix}-multi-table-${job.id}`}
              onClick={(event) => {
                event.stopPropagation();
                ctx.onOpenDetail(job, 'metrics');
              }}
            >
              {ctx.t('multiTableBadge', {count: tableCount})}
            </Badge>
          </TooltipTrigger>
          <TooltipContent side='top' className='text-xs'>
            {ctx.t('viewMultiTableMetricsHint')}
          </TooltipContent>
        </Tooltip>
      ) : null}
    </div>
  );
}

function CdcCell({job, ctx}: CellProps) {
  const delay = job.live?.cdc_delay_seconds;
  if (delay === undefined) {
    return <span>-</span>;
  }
  const body = (
    <span
      className={cn(
        'whitespace-nowrap tabular-nums',
        delay >= 60
          ? 'text-red-600 dark:text-red-400'
          : delay > 0
            ? 'text-amber-600 dark:text-amber-400'
            : '',
      )}
      data-testid={`${ctx.testIdPrefix}-cdc-${job.id}`}
    >
      {`${ctx.format.number(delay, {maximumFractionDigits: 1})}s`}
    </span>
  );
  if (job.cdc_delay?.fresh) {
    return (
      <Tooltip>
        <TooltipTrigger asChild>{body}</TooltipTrigger>
        <TooltipContent side='top' className='text-xs'>
          {ctx.t('cdcDelayTooltip', {
            max: `${(job.cdc_delay.max_1m_ms / 1000).toFixed(1)}s`,
            time: formatTimeTz(job.cdc_delay.at),
          })}
        </TooltipContent>
      </Tooltip>
    );
  }
  return body;
}

function TimelineCell({job, ctx}: CellProps) {
  const {startMs, endMs} = jobTimeBounds(job);
  const running = isRunningStatus(job.status);
  const duration = jobDurationSeconds(job, ctx.updatedAt);
  const units = {
    d: ctx.t('units.d'),
    h: ctx.t('units.h'),
    m: ctx.t('units.m'),
    s: ctx.t('units.s'),
  };
  const durationText =
    duration > 0 ? formatJobDurationSeconds(duration, units) : null;
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <div className='flex cursor-default flex-col whitespace-nowrap'>
          <span className='tabular-nums text-foreground'>
            {startMs !== null ? formatDateTimeMinuteTz(startMs) : '-'}
          </span>
          {durationText ? (
            <span className='tabular-nums text-[11px] text-muted-foreground'>
              {running
                ? ctx.t('ranFor', {duration: durationText})
                : ctx.t('tookFor', {duration: durationText})}
            </span>
          ) : null}
        </div>
      </TooltipTrigger>
      <TooltipContent side='top' className='space-y-1 font-mono text-xs'>
        <div>
          {ctx.t('startedAt')}: {formatJobDateTime(job.started_at || job.created_at)}
        </div>
        <div>
          {ctx.t('finishedAt')}: {endMs !== null ? formatDateTimeTz(endMs) : '-'}
        </div>
        <div>
          {ctx.t('duration')}: {durationText ?? '-'}
        </div>
      </TooltipContent>
    </Tooltip>
  );
}

export const JOB_COLUMNS: JobColumnDef[] = [
  {
    id: 'select',
    presets: ['global', 'task'],
    visibleWhen: (_items, ctx) => Boolean(ctx.selection),
    width: 36,
    minWidth: 0,
    header: (ctx) => <SelectAllHeader ctx={ctx} />,
    cell: (job, ctx) => <RowCheckbox job={job} ctx={ctx} />,
  },
  {
    id: 'job',
    presets: ['global', 'task'],
    minWidth: 220,
    header: (ctx) => ctx.t('columns.job'),
    cell: (job, ctx) => <JobNameCell job={job} ctx={ctx} />,
  },
  {
    id: 'cluster',
    presets: ['global'],
    header: (ctx) => ctx.t('columns.cluster'),
    cell: (job, ctx) => (
      <span className='text-muted-foreground'>
        {job.cluster_id
          ? (ctx.clusterNames?.get(job.cluster_id) ?? `#${job.cluster_id}`)
          : '-'}
      </span>
    ),
  },
  {
    id: 'run',
    presets: ['global', 'task'],
    minWidth: 0,
    header: (ctx) => ctx.t('columns.run'),
    cell: (job, ctx) => <RunModeCell job={job} ctx={ctx} />,
  },
  {
    id: 'status',
    presets: ['global', 'task'],
    sortKey: 'attention',
    header: (ctx) => ctx.t('columns.status'),
    cell: (job, _ctx) => <StatusCell job={job} />,
  },
  {
    id: 'initiator',
    presets: ['global', 'task'],
    header: (ctx) => ctx.t('columns.initiator'),
    cell: (job, ctx) => <InitiatorCell job={job} ctx={ctx} />,
  },
  {
    id: 'rates',
    presets: ['global', 'task'],
    sortKey: 'rate',
    sortableWhen: (query) => query.statusGroup === 'running',
    minWidth: 180,
    header: (ctx) => ctx.t('columns.rates'),
    cell: (job, ctx) => <RatesCell job={job} ctx={ctx} />,
  },
  {
    id: 'totals',
    presets: ['global', 'task'],
    align: 'end',
    header: (ctx) => ctx.t('columns.totals'),
    cell: (job, ctx) => <TotalsCell job={job} ctx={ctx} />,
  },
  {
    id: 'cdc',
    presets: ['global', 'task'],
    align: 'end',
    sortKey: 'cdc_delay',
    sortableWhen: (query) => query.statusGroup === 'running',
    visibleWhen: (items, ctx) =>
      ctx.preset === 'global' ||
      items.some(
        (job) =>
          job.live?.cdc_delay_seconds !== undefined || job.cdc_delay?.fresh,
      ),
    header: (ctx) => ctx.t('columns.cdc'),
    cell: (job, ctx) => <CdcCell job={job} ctx={ctx} />,
  },
  {
    id: 'timeline',
    presets: ['global', 'task'],
    sortKey: 'started_at',
    sortKeys: [...TIME_SORT_KEYS],
    minWidth: 120,
    header: (ctx) => ctx.t('columns.timeline'),
    cell: (job, ctx) => <TimelineCell job={job} ctx={ctx} />,
  },
  {
    id: 'actions',
    presets: ['global', 'task'],
    align: 'end',
    minWidth: 0,
    header: (ctx) => ctx.t('columns.actions'),
    cell: (job, ctx) => (
      <JobRowActions
        job={job}
        actor={ctx.actorOf(job)}
        showWorkbenchLink={
          ctx.preset === 'global' && job.source !== 'external'
        }
        t={ctx.t}
        onOpenDetail={ctx.onOpenDetail}
        onAction={ctx.onAction}
      />
    ),
  },
];
