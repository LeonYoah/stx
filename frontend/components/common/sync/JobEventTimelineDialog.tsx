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

import {useCallback, useMemo, useState} from 'react';
import {useLocale, useTranslations} from 'next-intl';
import {FileCode2, Waypoints} from 'lucide-react';
import {
  AnimatedActivityIcon as Activity,
  AnimatedClock3Icon as Clock3,
  AnimatedRefreshCwIcon as RefreshCw,
} from '@/components/icons/animated';
import {Badge} from '@/components/ui/badge';
import {Skeleton} from '@/components/ui/skeleton';
import {Timeline, type TimelineEvent} from '@/components/arc/timeline/timeline';
import {ExpandableTextPanel, TableLoadingBar} from '@/components/common/layout';
import {formatDateTimeTz, resolveDisplayTimezone} from '@/lib/timezone';
import {useJobEvents} from './use-job-events';
import type {SyncEngineEvent, SyncJobInstance} from '@/lib/services/sync';
import {getRealtimeEntry} from './sync-studio-utils';
import {
  delayMilliseconds,
  engineEventLabelKey,
  jobStatusLabelKey,
} from './event-copy';

export type EngineEventFamily = 'status' | 'schema' | 'delay' | 'lifecycle' | 'other';

export function engineEventFamily(eventType: string): EngineEventFamily {
  const normalized = eventType.trim().toUpperCase();
  if (normalized === 'JOB_STATUS') {
    return 'status';
  }
  if (normalized.startsWith('SCHEMA_CHANGE_')) {
    return 'schema';
  }
  if (normalized === 'READER_MESSAGE_DELAYED') {
    return 'delay';
  }
  if (normalized.startsWith('LIFECYCLE_')) {
    return 'lifecycle';
  }
  return 'other';
}

export type TimelineRow =
  | {kind: 'event'; event: SyncEngineEvent}
  | {kind: 'lifecycle'; events: SyncEngineEvent[]}
  | {kind: 'delay'; events: SyncEngineEvent[]};

function isStartupStatus(event: SyncEngineEvent) {
  return (
    engineEventFamily(event.event_type) === 'status' &&
    ['pending', 'scheduled', 'running'].includes(
      jobStatusLabelKey(event.job_status ?? ''),
    )
  );
}

function startupAnchorTime(events: SyncEngineEvent[]) {
  const preferred = events.filter(
    (event) =>
      isStartupStatus(event) &&
      ['scheduled', 'running'].includes(jobStatusLabelKey(event.job_status ?? '')),
  );
  const candidates = preferred.length ? preferred : events.filter(isStartupStatus);
  return candidates.reduce<number | null>(
    (minimum, event) =>
      minimum === null
        ? event.event_time_ms
        : Math.min(minimum, event.event_time_ms),
    null,
  );
}

export function orderTimelineEvents(events: SyncEngineEvent[]) {
  const startup = startupAnchorTime(events);
  const delayedBeforeStartup = events
    .filter(
      (event) =>
        engineEventFamily(event.event_type) === 'delay' &&
        startup !== null &&
        event.event_time_ms < startup,
    )
    .sort(
      (a, b) => a.event_time_ms - b.event_time_ms || a.id - b.id,
    );
  const corrected = new Map(
    delayedBeforeStartup.map((event, index) => [event.id, startup! + index + 1]),
  );
  return [...events].sort(
    (a, b) =>
      (corrected.get(a.id) ?? a.event_time_ms) -
        (corrected.get(b.id) ?? b.event_time_ms) ||
      a.id - b.id,
  );
}

export function delaySampleRange(events: SyncEngineEvent[]) {
  const values = events
    .map((event) => delayMilliseconds(event.payload))
    .filter((value): value is number => value !== null);
  return {
    min: values.length ? Math.min(...values) : null,
    max: values.length ? Math.max(...values) : null,
    count: values.length,
  };
}

export function lifecycleSummary(
  events: SyncEngineEvent[],
  label: (eventType: string) => string,
) {
  const counts = new Map<string, number>();
  for (const event of events) {
    const text = label(event.event_type);
    counts.set(text, (counts.get(text) ?? 0) + 1);
  }
  const parts = [...counts].map(([text, count]) => `${text} ×${count}`);
  return parts.length > 3
    ? `${parts.slice(0, 2).join(' · ')} · +${parts.length - 2} 类`
    : parts.join(' · ');
}

export function buildTimelineRows(events: SyncEngineEvent[]): TimelineRow[] {
  const rows: TimelineRow[] = [];
  for (const event of events) {
    if (engineEventFamily(event.event_type) === 'delay') {
      const last = rows[rows.length - 1];
      if (last && last.kind === 'delay') {
        last.events.push(event);
      } else {
        rows.push({kind: 'delay', events: [event]});
      }
      continue;
    }
    if (engineEventFamily(event.event_type) === 'lifecycle') {
      const last = rows[rows.length - 1];
      if (last && last.kind === 'lifecycle') {
        last.events.push(event);
      } else {
        rows.push({kind: 'lifecycle', events: [event]});
      }
      continue;
    }
    rows.push({kind: 'event', event});
  }
  return rows;
}

export function schemaChangeSummary(payload: Record<string, unknown>): string {
  const table = (payload.tableIdentifier ?? payload.tablePath) as Record<string, unknown> | undefined;
  const tableName = table
    ? [table.databaseName, table.schemaName, table.tableName].filter(Boolean).join('.')
    : '';

  const columnOf = (item: Record<string, unknown>) => {
    if (typeof item.column === 'string') {
      return item.column.trim();
    }
    const column = item.column as Record<string, unknown> | undefined;
    const name = String(column?.name ?? item.columnName ?? item.oldColumn ?? '').trim();
    const sourceType = String(column?.sourceType ?? '').trim();
    return name && sourceType ? `${name} ${sourceType}` : name;
  };

  const subEvents = Array.isArray(payload.events) ? (payload.events as Record<string, unknown>[]) : [];
  const columns = subEvents.length
    ? subEvents
        .map((item) => {
          const name = columnOf(item);
          const type = String(item.eventType ?? '').toUpperCase();
          if (!name) {
            return '';
          }
          if (type.endsWith('ADD_COLUMN')) {
            return `+${name}`;
          }
          if (type.endsWith('DROP_COLUMN')) {
            return `-${name}`;
          }
          return `~${name}`;
        })
        .filter(Boolean)
        .join(', ')
    : columnOf(payload);
  return [tableName, columns].filter(Boolean).join(' · ');
}

export function schemaEventLabelKey(
  eventType: string,
  payload: Record<string, unknown>,
) {
  const outer = engineEventLabelKey(eventType);
  if (outer !== 'schemaUpdate' || !Array.isArray(payload.events)) {
    return outer;
  }
  const childKeys = payload.events.map((item) => {
    if (!item || typeof item !== 'object') {
      return null;
    }
    const childType = (item as Record<string, unknown>).eventType;
    if (typeof childType !== 'string' || !childType.trim()) {
      return null;
    }
    const key = engineEventLabelKey(childType);
    return ['schemaAdd', 'schemaDrop', 'schemaUpdate'].includes(key)
      ? key
      : null;
  });
  if (!childKeys.length || childKeys.some((key) => key === null)) {
    return outer;
  }
  const first = childKeys[0];
  return childKeys.every((key) => key === first) ? first : outer;
}

export function EventRawData({event}: {event: SyncEngineEvent}) {
  const t = useTranslations('workbenchStudio.jobEvents');
  const payload = event.payload;
  if (!payload || typeof payload !== 'object' || Object.keys(payload).length === 0) {
    return (
      <p className='mt-1.5 text-[11px] text-muted-foreground'>
        {t('noDetails')}
      </p>
    );
  }
  const content = JSON.stringify(
    {
      id: event.id,
      event_type: event.event_type,
      job_status: event.job_status,
      engine_job_id: event.engine_job_id,
      event_time_ms: event.event_time_ms,
      received_at: event.received_at,
      payload: event.payload,
    },
    null,
    2,
  );
  return (
    <ExpandableTextPanel
      content={content}
      height={240}
      tone='plain'
      showToolbar
      className='mt-1.5 flex min-w-0 flex-col shadow-none'
    />
  );
}

function LifecycleSubRow({event}: {event: SyncEngineEvent}) {
  const t = useTranslations('workbenchStudio.jobEvents');
  const [open, setOpen] = useState(false);
  return (
    <li>
      <button
        type='button'
        className='flex w-full flex-wrap items-center gap-2 py-0.5 text-left font-mono text-[11px] tabular-nums text-muted-foreground hover:text-foreground'
        onClick={() => setOpen((v) => !v)}
        aria-expanded={open}
      >
        <span className='whitespace-nowrap'>
          {formatDateTimeTz(event.event_time_ms)}
        </span>
        <span>{t(`eventLabel.${engineEventLabelKey(event.event_type)}`)}</span>
      </button>
      {open ? <EventRawData event={event} /> : null}
    </li>
  );
}

export function LifecycleGroupDetail({events}: {events: SyncEngineEvent[]}) {
  const t = useTranslations('workbenchStudio.jobEvents');
  const summary = lifecycleSummary(events, (eventType) =>
    t(`eventLabel.${engineEventLabelKey(eventType)}`),
  );
  const first = events[0]?.event_time_ms;
  const last = events.at(-1)?.event_time_ms;
  return (
    <div className='space-y-1.5'>
      <div className='flex min-w-0 items-center justify-between gap-2 text-[11px] tabular-nums text-muted-foreground'>
        <span className='min-w-0 truncate'>{summary}</span>
        {first != null && last != null ? (
          <time className='shrink-0 tabular-nums'>
            {formatDateTimeTz(first)}
            {first !== last ? ` – ${formatDateTimeTz(last)}` : ''}
          </time>
        ) : null}
      </div>
      <ul className='space-y-0.5'>
        {events.map((event) => (
          <LifecycleSubRow key={event.id} event={event} />
        ))}
      </ul>
    </div>
  );
}

export function DelayGroupDetail({events}: {events: SyncEngineEvent[]}) {
  const t = useTranslations('workbenchStudio.jobEvents');
  return (
    <ul className='space-y-0.5 text-[11px] tabular-nums text-muted-foreground'>
      {events.map((event) => {
        const value = delayMilliseconds(event.payload);
        return (
          <li className='flex items-center justify-between gap-2' key={event.id}>
            <time className='tabular-nums' title={formatDateTimeTz(event.event_time_ms)}>
              {formatDateTimeTz(event.event_time_ms)}
            </time>
            <span className='tabular-nums'>
              {value === null
                ? t('delayUnavailable')
                : `${(value / 1000).toFixed(1)}s`}
            </span>
          </li>
        );
      })}
    </ul>
  );
}

function eventTone(event: SyncEngineEvent): TimelineEvent['tone'] {
  const family = engineEventFamily(event.event_type);
  if (family === 'delay') {
    return 'warning';
  }
  if (family !== 'status') {
    return undefined;
  }
  const status = (event.job_status ?? '').toUpperCase();
  if (status === 'FAILING') {
    return 'warning';
  }
  if (
    status === 'FAILED' ||
    status === 'SAVEPOINT_FAILED' ||
    status === 'CANCELED' ||
    status === 'ERROR'
  ) {
    return 'danger';
  }
  if (status === 'FINISHED' || status === 'SAVEPOINT_DONE') {
    return 'success';
  }
  return undefined;
}

const FAMILY_ICON: Record<EngineEventFamily, React.ReactNode> = {
  status: <Activity className='size-3.5' aria-hidden />,
  schema: <FileCode2 className='size-3.5' aria-hidden />,
  delay: <Clock3 className='size-3.5' aria-hidden />,
  lifecycle: <RefreshCw className='size-3.5' aria-hidden />,
  other: <Waypoints className='size-3.5' aria-hidden />,
};

export function useEventTitle() {
  const t = useTranslations('workbenchStudio.jobEvents');
  return useCallback((event: SyncEngineEvent): string => {
      const payload = (event.payload ?? {}) as Record<string, unknown>;
      switch (engineEventFamily(event.event_type)) {
        case 'status':
          return t(`status.${jobStatusLabelKey(event.job_status || '')}`);
        case 'delay':
          return delayMilliseconds(payload) === null
            ? t('delayUnavailable')
            : t('delayValue', {
                value: `${(delayMilliseconds(payload)! / 1000).toFixed(1)}s`,
              });
        case 'schema':
          const summary = schemaChangeSummary(payload);
          const labelKey = schemaEventLabelKey(event.event_type, payload);
          return summary
            ? `${t(`eventLabel.${labelKey}`)} · ${summary}`
            : t(`eventLabel.${labelKey}`);
        default:
          return t(`eventLabel.${engineEventLabelKey(event.event_type)}`);
      }
    }, [t]);
}

export function JobEventTimelineContent({
  job,
  active,
}: {
  job: SyncJobInstance | null;
  active: boolean;
}) {
  const t = useTranslations('workbenchStudio.jobEvents');
  const locale = useLocale();
  const {events, total, loading, refreshing, error} = useJobEvents(job?.id ?? 0, active, getRealtimeEntry(job).running);
  const eventTitle = useEventTitle();
  const rows = useMemo(() => buildTimelineRows(orderTimelineEvents(events)), [events]);

  const timelineEvents = useMemo<TimelineEvent[]>(() => {
    return rows.map((row): TimelineEvent => {
      if (row.kind === 'lifecycle') {
        const last = row.events[row.events.length - 1];
        return {
          id: `lifecycle-${last.id}`,
          at: last.event_time_ms,
          title: t('lifecycleGroup', {
            count: row.events.length,
            summary: lifecycleSummary(row.events, (eventType) =>
              t(`eventLabel.${engineEventLabelKey(eventType)}`),
            ),
          }),
          meta: t('family.lifecycle'),
          detail: <LifecycleGroupDetail events={row.events} />,
          icon: FAMILY_ICON.lifecycle,
        };
      }
      if (row.kind === 'delay') {
        const range = delaySampleRange(row.events);
        const title =
          range.count === 1
            ? t('delaySingle', {
                value: `${((range.min ?? 0) / 1000).toFixed(1)}s`,
              })
            : range.min === range.max
              ? t('delaySamplesSingle', {
                  value: `${((range.min ?? 0) / 1000).toFixed(1)}s`,
                  count: range.count,
                })
              : t('delaySamplesRange', {
                  min: `${((range.min ?? 0) / 1000).toFixed(1)}s`,
                  max: `${((range.max ?? 0) / 1000).toFixed(1)}s`,
                  count: range.count,
                });
        return {
          id: `delay-${row.events.at(-1)?.id ?? row.events[0].id}`,
          at: row.events.at(-1)?.event_time_ms ?? row.events[0].event_time_ms,
          title,
          meta: t('family.delay'),
          detail: <DelayGroupDetail events={row.events} />,
          tone: 'warning',
          icon: FAMILY_ICON.delay,
        };
      }
      const family = engineEventFamily(row.event.event_type);
      return {
        id: String(row.event.id),
        at: row.event.event_time_ms,
        title: eventTitle(row.event),
        meta: t(`family.${family}`),
        detail: <EventRawData event={row.event} />,
        tone: eventTone(row.event),
        icon: FAMILY_ICON[family],
      };
    });
  }, [rows, t, eventTitle]);

  return (
    <div className='flex h-full min-h-0 flex-col'>
        <div className='flex items-center gap-2 pb-2'>
          <Badge variant='outline' className='whitespace-nowrap text-[10px] font-normal' data-testid='sync-job-event-total'>
            {t('totalBadge', {total})}
          </Badge>
          <span
            className='text-[10px] text-muted-foreground'
            data-testid='sync-job-event-retention-hint'
          >
            {t('retentionHint')}
          </span>
        </div>
        <div className='relative min-h-0 flex-1 overflow-auto'>
          <TableLoadingBar loading={refreshing} />
          {loading ? (
            <div className='space-y-2 p-1'>
              {Array.from({length: 4}).map((_, index) => (
                <Skeleton key={index} className='h-6 w-full' />
              ))}
            </div>
          ) : error ? (
            <p className='p-2 text-xs text-destructive'>{error}</p>
          ) : timelineEvents.length === 0 ? (
            <p className='p-6 text-center text-xs text-muted-foreground'>{t('empty')}</p>
          ) : (
            <div data-testid='sync-job-event-timeline'>
              <Timeline
                events={timelineEvents}
                now={Date.now()}
                label={t('feedLabel')}
                timeZone={resolveDisplayTimezone()}
                locale={locale}
                headingLevel={4}
              />
            </div>
          )}
        </div>
    </div>
  );
}
