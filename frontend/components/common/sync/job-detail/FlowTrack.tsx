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
  engineEventFamily,
  EventRawData,
  LifecycleGroupDetail,
  useEventTitle,
  type TimelineRow,
} from '../JobEventTimelineDialog';
import {useJobEvents} from '../use-job-events';
import {jobStatusLabelKey} from '../event-copy';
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
import type {FlowContext, Stage} from './JobFlowView';

function TrackRow({
  tone,
  lit,
  head,
  moving,
  label,
  suffix,
  detail,
  onSelect,
}: {
  tone: string;
  lit: number[];
  head: boolean;
  moving: boolean;
  label: string;
  suffix: ReactNode;
  detail?: ReactNode;
  onSelect?: () => void;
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
        onClick={onSelect ?? (() => setOpen((v) => !v))}
        aria-expanded={detail ? open : undefined}
      >
        <span className='relative flex w-8 shrink-0 justify-center'>
          <DotNode lit={lit} tone={tone} chase={moving && lit === RING} />
          {head && <HeadRing tone={tone} reduceMotion={!moving} />}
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

function EventRow({
  row,
  head,
  moving,
  errorMessage,
}: {
  row: TimelineRow;
  head: boolean;
  moving: boolean;
  errorMessage?: string;
}) {
  const tEvents = useTranslations('workbenchStudio.jobEvents');
  const eventTitle = useEventTitle();
  const group = row.kind === 'lifecycle';
  const event = group ? row.events[row.events.length - 1] : row.event;
  const family = engineEventFamily(event.event_type);
  const failed = isFailedFlowEvent(event);
  const tone = failed
    ? FAIL
    : family === 'delay'
      ? WARN
      : family === 'schema'
        ? 'var(--primary)'
        : UP;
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
      lit={failed ? CROSS : group ? PLUS : RING}
      head={head}
      moving={moving && head}
      label={
        group
          ? tEvents('lifecycleGroup', {count: row.events.length})
          : failed
            ? tEvents('eventLabel.jobFailed')
            : eventTitle(event)
      }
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
        ) : (
          <>
            {failed && (
              <pre className='max-h-36 overflow-auto whitespace-pre-wrap text-destructive [overflow-wrap:anywhere]'>
                {typeof error === 'string'
                  ? error
                  : tEvents('eventLabel.jobFailed')}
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
  return {
    reason,
    canConfigure:
      (input.clusterId ?? 0) > 0 &&
      input.channelSupported !== false &&
      !input.error,
  };
}

export function isFailedFlowEvent(event: SyncEngineEvent) {
  return (
    jobStatusLabelKey(event.job_status ?? '') === 'failed' ||
    event.event_type === 'FAILED' ||
    event.event_type === 'JOB_FAILED'
  );
}

export function extractSchemaDdl(payload: Record<string, unknown>) {
  return [payload.ddl, payload.sql, payload.ddlSql].find(
    (value) => typeof value === 'string' && value.trim(),
  ) as string | undefined;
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
  events,
  moving,
  errorMessage,
}: {
  events: SyncEngineEvent[];
  moving: boolean;
  errorMessage?: string;
}) {
  const rows = useMemo(
    () =>
      buildTimelineRows(
        [...events].sort(
          (a, b) => a.event_time_ms - b.event_time_ms || a.id - b.id,
        ),
      ),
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
            key={row.kind === 'event' ? row.event.id : row.events[0].id}
            row={row}
            head={i === rows.length - 1}
            moving={moving}
            errorMessage={errorMessage}
          />
        ))}
      </ol>
    </div>
  );
}

function OperatorTrack({
  stages,
  moving,
  failed,
  canceled,
}: {
  stages: Stage[];
  moving: boolean;
  failed: boolean;
  canceled: boolean;
}) {
  const locale = useLocale();
  const t = useTranslations('workbenchStudio.jobDetail.flow');
  const max = Math.max(1, ...stages.map((s) => s.count ?? 0));
  return (
    <ol className={listClass}>
      {stages.map((stage) => {
        const broken = failed && stage.type === 'sink';
        const tone = broken
          ? FAIL
          : canceled && stage.type === 'sink'
            ? NEUTRAL
            : UP;
        return (
          <TrackRow
            key={stage.type}
            tone={tone}
            lit={
              broken ? CROSS : canceled && stage.type === 'sink' ? PLUS : RING
            }
            head={stage.type === 'sink'}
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

export function FlowTrack({
  jobId,
  context,
  running,
  moving,
  failed,
  canceled,
  stages,
}: {
  jobId: number;
  context: FlowContext;
  running: boolean;
  moving: boolean;
  failed: boolean;
  canceled: boolean;
  stages: Stage[];
}) {
  const t = useTranslations('workbenchStudio.jobDetail.flow');
  const {active, eventsSupported, clusterId, errorMessage} = context;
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
    disabled,
    error,
    clusterId,
  });

  if (checking || (enabled && loading)) {
    return <Skeleton className='m-4' label={t('loading')} lines={3} />;
  }
  const showEvents =
    resolveFlowTrackMode({
      enabled,
      eventCount: events.length,
      loading,
      error,
    }) === 'events';
  return (
    <div className='@container mx-auto flex min-h-0 w-full max-w-[720px] flex-1 flex-col px-2 py-2 @[720px]:py-4'>
      {showEvents ? (
        <EventTrack
          events={events}
          moving={moving}
          errorMessage={errorMessage}
        />
      ) : (
        <OperatorTrack
          stages={stages}
          moving={moving}
          failed={failed}
          canceled={canceled}
        />
      )}
      {!showEvents &&
        (fallback.canConfigure || fallback.reason === 'error') && (
          <div className='flex flex-wrap items-center justify-center gap-x-2 gap-y-1 px-2 py-2 text-xs text-muted-foreground'>
            <span>{t(fallback.reason)}</span>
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
