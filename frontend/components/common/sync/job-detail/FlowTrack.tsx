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

import {useEffect, useMemo, useRef, useState, type ReactNode} from 'react';
import Link from 'next/link';
import {ChevronDown, ArrowUpRight} from 'lucide-react';
import {useLocale, useTranslations} from 'next-intl';
import {Skeleton} from '@/components/arc/skeleton/skeleton';
import {formatDateTimeTz, formatTimeTz} from '@/lib/timezone';
import {cn} from '@/lib/utils';
import services from '@/lib/services';
import type {
  SyncEngineEvent,
  SyncEventChannelStatus,
} from '@/lib/services/sync';
import {
  buildTimelineRows,
  orderTimelineEvents,
  engineEventFamily,
  lifecycleSummary,
  EventRawData,
  DelayGroupDetail,
  LifecycleGroupDetail,
  delaySampleRange,
  useEventTitle,
  type TimelineRow,
} from '../JobEventTimelineDialog';
import {useJobEvents} from '../use-job-events';
import {
  engineEventLabelKey,
  jobStatusLabelKey,
} from '../event-copy';
import {
  CROSS,
  DitherBar,
  DotNode,
  FAIL,
  HeadRing,
  NEUTRAL,
  PLUS,
  RING,
  Sql,
  UP,
  WARN,
} from './migration-ledger';
import type {EventTarget} from './flow-model';
import type {FlowContext, Stage} from './JobFlowView';

function TrackRow({
  tone,
  lit,
  head,
  moving,
  label,
  suffix,
  detail,
  headTone,
  onSelect,
  onHighlight,
}: {
  tone: string;
  lit: number[];
  head: boolean;
  moving: boolean;
  label: string;
  suffix: ReactNode;
  detail?: ReactNode;
  headTone?: string;
  onSelect?: () => void;
  onHighlight?: (active: boolean) => void;
}) {
  const [open, setOpen] = useState(false);
  const row = useRef<HTMLLIElement>(null);
  useEffect(() => {
    if (open) {
      row.current?.scrollIntoView({block: 'nearest'});
    }
  }, [open]);
  return (
    <li
      ref={row}
      className='relative rounded-lg has-[button:hover]:bg-muted/50'
    >
      <button
        type='button'
        className='flex w-full cursor-pointer items-center gap-2 py-2 pr-2 text-left'
        onMouseEnter={() => onHighlight?.(true)}
        onMouseLeave={() => onHighlight?.(false)}
        onFocus={() => onHighlight?.(true)}
        onBlur={() => onHighlight?.(false)}
        onClick={() => {
          onHighlight?.(true);
          if (onSelect) {
            onSelect();
          } else {
            setOpen((v) => !v);
          }
        }}
        aria-expanded={detail ? open : undefined}
      >
        <span className='relative flex w-8 shrink-0 justify-center'>
          <DotNode lit={lit} tone={tone} chase={moving && lit === RING} />
          {head && <HeadRing tone={headTone ?? tone} reduceMotion={!moving} />}
        </span>
        <span
          className={cn(
            'min-w-0 flex-1 truncate',
            tone === FAIL && 'text-destructive',
          )}
        >
          {label}
        </span>
        {suffix}
        <ChevronDown
          aria-hidden
          className={cn(
            'size-3.5 shrink-0 text-muted-foreground',
            open ? 'rotate-180' : !detail && '-rotate-90',
          )}
        />
      </button>
      {open && (
        <div className='min-w-0 space-y-2 pr-3 pb-3 pl-10'>{detail}</div>
      )}
    </li>
  );
}

interface Linkage {
  targets: Map<number, EventTarget>;
  highlight: (ids: number[]) => void;
}

export function resolveEventTrackTones(event: SyncEngineEvent) {
  const family = engineEventFamily(event.event_type);
  const failed = isFailedFlowEvent(event);
  const tone = failed
    ? FAIL
    : family === 'delay'
      ? WARN
      : family === 'schema'
        ? 'var(--primary)'
        : UP;
  return {
    tone,
    headTone: family === 'delay' && !failed ? NEUTRAL : tone,
  };
}
function EventRow({
  linkage,
  row,
  head,
  moving,
  errorMessage,
  jobFailed,
}: {
  linkage: Linkage;
  row: TimelineRow;
  head: boolean;
  moving: boolean;
  errorMessage?: string;
  jobFailed: boolean;
}) {
  const tEvents = useTranslations('workbenchStudio.jobEvents');
  const eventTitle = useEventTitle();
  const group = row.kind === 'lifecycle';
  const delayGroup = row.kind === 'delay';
  const event = row.kind === 'event' ? row.event : row.events[row.events.length - 1];
  const related = (group || delayGroup ? row.events : [event]).map((e) =>
    linkage.targets.get(e.id),
  );
  const ids = related.flatMap((target) => target?.ids ?? []);
  const prefix = [
    ...new Set(related.map((target) => target?.label).filter(Boolean)),
  ].join(', ');
  const family = engineEventFamily(event.event_type);
  const failed = isFailedFlowEvent(event);
  const overallFailure = jobFailed || isJobFailedFlowEvent(event);
  const failureTitle =
    overallFailure
      ? tEvents('eventLabel.jobFailed')
      : tEvents('eventLabel.operatorFailed');
  const {tone, headTone} = resolveEventTrackTones(event);
  const title = group
    ? tEvents('lifecycleGroup', {
        count: row.events.length,
        summary: lifecycleSummary(row.events, (eventType) =>
          tEvents(`eventLabel.${engineEventLabelKey(eventType)}`),
        ),
      })
    : delayGroup
      ? (() => {
          const range = delaySampleRange(row.events);
          if (range.count === 1) {
            return tEvents('delaySingle', {
              value: `${((range.min ?? 0) / 1000).toFixed(1)}s`,
            });
          }
          return range.min === range.max
            ? tEvents('delaySamplesSingle', {
                value: `${((range.min ?? 0) / 1000).toFixed(1)}s`,
                count: range.count,
              })
            : tEvents('delaySamplesRange', {
                min: `${((range.min ?? 0) / 1000).toFixed(1)}s`,
                max: `${((range.max ?? 0) / 1000).toFixed(1)}s`,
                count: range.count,
              });
        })()
    : failed
      ? failureTitle
      : eventTitle(event);
  const payload = event.payload ?? {};
  const ddl = extractSchemaDdl(payload);
  const error = [
    payload.errorMessage,
    payload.error_message,
    payload.message,
    payload.exception,
    errorMessage,
  ].find((v) => typeof v === 'string' && v.trim());
  return (
    <TrackRow
      tone={tone}
      headTone={headTone}
      lit={failed ? CROSS : group ? PLUS : RING}
      head={head}
      moving={moving && head}
      onHighlight={(active) => linkage.highlight(active ? ids : [])}
      label={prefix && !title.includes(prefix) ? `${prefix} · ${title}` : title}
      suffix={
        <time
          title={formatDateTimeTz(event.event_time_ms)}
          className='shrink-0 text-muted-foreground'
        >
          {formatTimeTz(event.event_time_ms)}
        </time>
      }
      detail={
        group ? (
          <LifecycleGroupDetail events={row.events} />
        ) : delayGroup ? (
          <DelayGroupDetail events={row.events} />
        ) : (
          <>
            {failed && (
              <pre className='max-h-36 overflow-auto whitespace-pre-wrap text-destructive [overflow-wrap:anywhere]'>
                {typeof error === 'string'
                  ? error
                  : failureTitle}
              </pre>
            )}
            {family === 'schema' && (
              <>
                {typeof ddl === 'string' && (
                  <pre className='overflow-x-auto'>
                    <Sql text={ddl} />
                  </pre>
                )}
                <DitherBar value={1} tone={tone} />
              </>
            )}
            <EventRawData event={event} />
          </>
        )
      }
    />
  );
}

export type FlowFallbackReason = 'unsupported' | 'disabled' | 'error' | 'empty';

export function resolveFlowFallback(input: {
  eventsSupported: boolean;
  channelSupported?: boolean;
  unsupportedMessage?: string;
  disabled: boolean;
  error: string | null;
  clusterId?: number;
}) {
  const reason: FlowFallbackReason =
    !input.eventsSupported || input.channelSupported === false
      ? 'unsupported'
      : input.disabled
        ? 'disabled'
        : input.error
          ? 'error'
          : 'empty';
  const message = input.unsupportedMessage?.trim();
  return {
    reason,
    canConfigure:
      input.eventsSupported &&
      input.channelSupported !== false &&
      input.disabled &&
      (input.clusterId ?? 0) > 0 &&
      !input.error,
    ...(reason === 'unsupported' && message ? {message} : {}),
  };
}

export function isJobFailedFlowEvent(event: SyncEngineEvent) {
  return ['failed', 'savepointFailed'].includes(jobStatusLabelKey(event.job_status ?? ''));
}

export function isOperatorFailedFlowEvent(event: SyncEngineEvent) {
  return (
    event.event_type === 'OPERATOR_FAILED' ||
    event.event_type === 'LIFECYCLE_FAILED'
  );
}

export function isFailedFlowEvent(event: SyncEngineEvent) {
  return (
    isJobFailedFlowEvent(event) ||
    isOperatorFailedFlowEvent(event) ||
    event.event_type === 'FAILED' ||
    event.event_type === 'JOB_FAILED'
  );
}

function nonEmptyText(value: unknown) {
  if (typeof value !== 'string') {
    return undefined;
  }
  const text = value.trim();
  return text || undefined;
}

export function extractSchemaDdl(payload: Record<string, unknown>) {
  const topLevel = [
    payload.statement,
    payload.ddl,
    payload.sql,
    payload.ddlSql,
  ]
    .map(nonEmptyText)
    .find((value): value is string => Boolean(value));
  if (topLevel) {
    return topLevel;
  }
  if (!Array.isArray(payload.events)) {
    return undefined;
  }
  const statements = payload.events.flatMap((item) => {
    if (!item || typeof item !== 'object') {
      return [];
    }
    const event = item as Record<string, unknown>;
    return [event.statement, event.ddl, event.sql, event.ddlSql]
      .map(nonEmptyText)
      .filter((value): value is string => Boolean(value));
  });
  return [...new Set(statements)].join('\n') || undefined;
}

export type FlowTrackMode = 'events' | 'operators';

export function resolveFlowTrackMode(input: {
  enabled: boolean;
  eventCount: number;
  loading: boolean;
  error: string | null;
}): FlowTrackMode {
  return input.enabled && input.eventCount > 0 && !input.error
    ? 'events'
    : 'operators';
}

const listClass =
  'relative space-y-0.5 p-2 font-mono text-xs tabular-nums before:absolute before:inset-y-6 before:left-6 before:border-l before:border-dotted before:border-muted-foreground/50';

function EventTrack({
  linkage,
  events,
  moving,
  errorMessage,
  jobFailed,
}: {
  linkage: Linkage;
  events: SyncEngineEvent[];
  moving: boolean;
  errorMessage?: string;
  jobFailed: boolean;
}) {
  const rows = useMemo(
    () => buildTimelineRows(orderTimelineEvents(events)),
    [events],
  );
  const track = useRef<HTMLDivElement>(null);
  const following = useRef(true);
  const newest = events[0]?.id;
  useEffect(() => {
    const element = track.current;
    if (
      element &&
      following.current &&
      !element.contains(document.activeElement)
    ) {
      element.scrollTop = element.scrollHeight;
    }
  }, [newest]);
  return (
    <div
      ref={track}
      className='min-h-0 flex-1 @[520px]:overflow-auto'
      onScroll={(event) => {
        const el = event.currentTarget;
        following.current =
          el.scrollHeight - el.scrollTop - el.clientHeight < 16;
      }}
    >
      <ol className={listClass}>
        {rows.map((row, i) => (
          <EventRow
            linkage={linkage}
            key={row.kind === 'event' ? row.event.id : `${row.kind}-${row.events[0].id}`}
            row={row}
            head={i === rows.length - 1}
            moving={moving}
            errorMessage={errorMessage}
            jobFailed={jobFailed}
          />
        ))}
      </ol>
    </div>
  );
}

function OperatorTrack({
  highlight,
  stages,
  moving,
  failed,
  canceled,
  unlocatedFailure,
}: {
  highlight: Linkage['highlight'];
  stages: Stage[];
  moving: boolean;
  failed: boolean;
  canceled: boolean;
  unlocatedFailure: boolean;
}) {
  const locale = useLocale();
  const t = useTranslations('workbenchStudio.jobDetail.flow');
  const max = Math.max(1, ...stages.map((s) => s.count ?? 0));
  return (
    <ol className={cn(listClass, 'min-h-0 overflow-auto')}>
      {stages.map((stage) => {
        const broken = stage.failed ?? (failed && stage.type === 'sink');
        const stopped = unlocatedFailure || (canceled && stage.type === 'sink');
        const tone = broken
          ? FAIL
          : stopped
            ? NEUTRAL
            : UP;
        return (
          <TrackRow
            key={stage.ids?.[0] ?? stage.type}
            onHighlight={(active) => highlight(active ? (stage.ids ?? []) : [])}
            tone={tone}
            lit={
              broken
                ? CROSS
                : stopped
                  ? PLUS
                  : RING
            }
            head={stage === stages.at(-1)}
            moving={moving}
            label={stage.label}
            onSelect={stage.onClick}
            suffix={
              <>
                {stage.count !== null && (
                  <span className='hidden @[380px]:block'>
                    <DitherBar value={stage.count / max} tone={tone} />
                  </span>
                )}
                <span className='shrink-0 text-muted-foreground'>
                  {stage.count === null
                    ? (stage.activity ?? '–')
                    : stage.type === 'transform'
                      ? t('sample', {count: stage.count})
                      : stage.count.toLocaleString(locale)}
                </span>
              </>
            }
          />
        );
      })}
    </ol>
  );
}

export function useFlowEvents(
  jobId: number,
  context: FlowContext,
  running: boolean,
) {
  const {active, eventsSupported, clusterId} = context;
  const [channel, setChannel] = useState<SyncEventChannelStatus | null>();
  const checkChannel = active && eventsSupported && (clusterId ?? 0) > 0;
  useEffect(() => {
    setChannel(undefined);
    if (!checkChannel || !clusterId) {
      return;
    }
    let disposed = false;
    const load = async () => {
      if (document.visibilityState !== 'visible') {
        return;
      }
      const result = await services.sync
        .getEventChannel(clusterId)
        .catch(() => null);
      if (!disposed) {
        setChannel(result);
      }
    };
    void load();
    document.addEventListener('visibilitychange', load);
    return () => {
      disposed = true;
      document.removeEventListener('visibilitychange', load);
    };
  }, [checkChannel, clusterId]);
  const checking = checkChannel && channel === undefined;
  const unavailable = channel?.supported === false;
  const disabled = channel?.enabled === false || channel?.state === 'disabled';
  const enabled =
    active &&
    eventsSupported &&
    !checking &&
    !unavailable &&
    !disabled &&
    Boolean(jobId);
  const {events, loading, error} = useJobEvents(jobId, enabled, running);
  const fallback = resolveFlowFallback({
    eventsSupported,
    channelSupported: channel?.supported,
    unsupportedMessage: channel?.message,
    disabled,
    error,
    clusterId,
  });

  const showEvents =
    resolveFlowTrackMode({
      enabled,
      eventCount: events.length,
      loading,
      error,
    }) === 'events';
  return {
    pending: checking || (enabled && loading),
    events: showEvents ? events : [],
    fallback,
  };
}

export function FlowTrack({
  data,
  context,
  moving,
  failed,
  canceled,
  unlocatedFailure = false,
  stages,
  linkage,
  focus,
  clear,
}: {
  data: ReturnType<typeof useFlowEvents>;
  context: FlowContext;
  moving: boolean;
  failed: boolean;
  canceled: boolean;
  unlocatedFailure?: boolean;
  stages: Stage[];
  linkage: Linkage;
  focus?: {ids: number[]; label: string};
  clear: () => void;
}) {
  const {clusterId, errorMessage} = context;
  const {events, fallback, pending} = data;
  const t = useTranslations('workbenchStudio.jobDetail.flow');
  if (pending) {
    return <Skeleton className='m-4' label={t('loading')} lines={3} />;
  }
  const showEvents = events.length > 0;
  const matches = new Set(
    focus
      ? events
          .filter((e) =>
            linkage.targets.get(e.id)?.ids.some((id) => focus.ids.includes(id)),
          )
          .map((e) => e.id)
      : [],
  );
  const filtered = matches.size
    ? events.filter(
        (e) =>
          matches.has(e.id) ||
          (!linkage.targets.get(e.id)?.label &&
            ['JOB_STATUS', 'FAILED', 'JOB_FAILED'].includes(e.event_type)),
      )
    : events;
  return (
    <div className='@container mx-auto flex min-h-0 w-full max-w-[720px] flex-1 flex-col px-2 py-2 @[720px]:py-4'>
      {focus && matches.size > 0 && (
        <button
          type='button'
          onClick={clear}
          className='mx-2 flex shrink-0 cursor-pointer items-center gap-2 rounded-md bg-muted px-3 py-1.5 text-xs'
        >
          <span className='min-w-0 truncate'>
            {t('focused', {name: focus.label, count: matches.size})}
          </span>
          <span className='ml-auto shrink-0'>{t('clearFocus')} ×</span>
        </button>
      )}
      {showEvents ? (
        <EventTrack
          events={filtered}
          linkage={linkage}
          moving={moving}
          errorMessage={errorMessage}
          jobFailed={failed}
        />
      ) : (
        <OperatorTrack
          highlight={linkage.highlight}
          stages={stages}
          moving={moving}
          failed={failed}
          canceled={canceled}
          unlocatedFailure={unlocatedFailure}
        />
      )}
      {!showEvents && (
        <div className='flex flex-wrap items-center justify-center gap-x-2 gap-y-1 px-2 py-2 text-xs text-muted-foreground'>
          <span>{fallback.message ?? t(fallback.reason)}</span>
          {fallback.canConfigure && (
            <Link
              className='inline-flex items-center gap-1 whitespace-nowrap text-foreground hover:underline'
              href={`/clusters/${clusterId}?tab=configs`}
            >
              <span>{t('configure')}</span>
              <ArrowUpRight aria-hidden className='size-3' />
            </Link>
          )}
        </div>
      )}
    </div>
  );
}
