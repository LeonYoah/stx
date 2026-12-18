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

import {RetentionToolbarButton} from '@/components/common/admin/retention/RetentionToolbarButton';
import {useCallback, useEffect, useRef, useState} from 'react';
import {useTranslations} from 'next-intl';
import {CircleX, TriangleAlert} from 'lucide-react';
import {
  AnimatedActivityIcon as Activity,
  AnimatedPlayIcon as Play,
  AnimatedRefreshCwIcon as RefreshCw,
  AnimatedSquareIcon as Square,
} from '@/components/icons/animated';
import {Button} from '@/components/arc/button/button';
import {EmptyState} from '@/components/arc/empty-state/empty-state';
import {Select} from '@/components/arc/select/select';
import {
  NeutralChip,
  SoftChip,
  TableCard,
  type ChipTone,
} from '@/components/common/layout';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import {
  listProcessEvents,
  type ProcessEvent,
  type ProcessEventFilter,
  type ProcessEventType,
} from '@/lib/services/monitor';
import {formatDateTimeMinuteTz} from '@/lib/timezone';
import {
  LIFECYCLE_POLL_INTERVAL_MS,
  LIFECYCLE_POLL_TIMEOUT_MS,
} from './lifecycle-status-poll';

interface ProcessEventListProps {
  clusterId: number;
  nodeId?: number;
  onMainStatusRefresh?: () => void;
  lifecyclePollEpoch?: number;
}

const EVENT_TYPE_META: Record<
  ProcessEventType,
  {tone: ChipTone; icon: React.ReactNode; labelKey: string}
> = {
  started: {
    tone: 'emerald',
    icon: <Play className='size-3.5' aria-hidden />,
    labelKey: 'monitor.events.started',
  },
  stopped: {
    tone: 'muted',
    icon: <Square className='size-3.5' aria-hidden />,
    labelKey: 'monitor.events.stopped',
  },
  crashed: {
    tone: 'rose',
    icon: <CircleX className='size-3.5' aria-hidden />,
    labelKey: 'monitor.events.crashed',
  },
  restarted: {
    tone: 'emerald',
    icon: <RefreshCw className='size-3.5' aria-hidden />,
    labelKey: 'monitor.events.restarted',
  },
  restart_failed: {
    tone: 'rose',
    icon: <TriangleAlert className='size-3.5' aria-hidden />,
    labelKey: 'monitor.events.restartFailed',
  },
  restart_limit_reached: {
    tone: 'rose',
    icon: <TriangleAlert className='size-3.5' aria-hidden />,
    labelKey: 'monitor.events.restartLimitReached',
  },
  cluster_restart_requested: {
    tone: 'blue',
    icon: <RefreshCw className='size-3.5' aria-hidden />,
    labelKey: 'monitor.events.clusterRestartRequested',
  },
  node_restart_requested: {
    tone: 'blue',
    icon: <RefreshCw className='size-3.5' aria-hidden />,
    labelKey: 'monitor.events.nodeRestartRequested',
  },
  node_stop_requested: {
    tone: 'amber',
    icon: <Square className='size-3.5' aria-hidden />,
    labelKey: 'monitor.events.nodeStopRequested',
  },
  node_offline: {
    tone: 'rose',
    icon: <TriangleAlert className='size-3.5' aria-hidden />,
    labelKey: 'monitor.events.nodeOffline',
  },
  node_recovered: {
    tone: 'emerald',
    icon: <Activity className='size-3.5' aria-hidden />,
    labelKey: 'monitor.events.nodeRecovered',
  },
  agent_offline: {
    tone: 'rose',
    icon: <TriangleAlert className='size-3.5' aria-hidden />,
    labelKey: 'monitor.events.agentOffline',
  },
  agent_recovered: {
    tone: 'emerald',
    icon: <Activity className='size-3.5' aria-hidden />,
    labelKey: 'monitor.events.agentRecovered',
  },
  master_unavailable: {
    tone: 'rose',
    icon: <TriangleAlert className='size-3.5' aria-hidden />,
    labelKey: 'monitor.events.masterUnavailable',
  },
  master_recovered: {
    tone: 'emerald',
    icon: <Activity className='size-3.5' aria-hidden />,
    labelKey: 'monitor.events.masterRecovered',
  },
  worker_insufficient: {
    tone: 'amber',
    icon: <TriangleAlert className='size-3.5' aria-hidden />,
    labelKey: 'monitor.events.workerInsufficient',
  },
  worker_recovered: {
    tone: 'emerald',
    icon: <Activity className='size-3.5' aria-hidden />,
    labelKey: 'monitor.events.workerRecovered',
  },
};

const PAGE_SIZE = 20;

export function ProcessEventList({
  clusterId,
  nodeId,
  onMainStatusRefresh,
  lifecyclePollEpoch = 0,
}: ProcessEventListProps) {
  const t = useTranslations();
  const [events, setEvents] = useState<ProcessEvent[]>([]);
  const [total, setTotal] = useState(0);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [page, setPage] = useState(1);
  const [eventTypeFilter, setEventTypeFilter] = useState<
    ProcessEventType | 'all'
  >('all');
  const reqSeqRef = useRef(0);
  const loadingOwnerSeqRef = useRef<number | null>(null);
  const mountedRef = useRef(true);
  const pollSessionRef = useRef(0);
  const pollTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const onMainStatusRefreshRef = useRef(onMainStatusRefresh);
  onMainStatusRefreshRef.current = onMainStatusRefresh;
  const pageRef = useRef(page);
  pageRef.current = page;
  const eventTypeFilterRef = useRef(eventTypeFilter);
  eventTypeFilterRef.current = eventTypeFilter;
  const nodeIdRef = useRef(nodeId);
  nodeIdRef.current = nodeId;
  const clusterIdRef = useRef(clusterId);
  clusterIdRef.current = clusterId;

  const clearPollTimer = useCallback(() => {
    if (pollTimerRef.current !== null) {
      clearTimeout(pollTimerRef.current);
      pollTimerRef.current = null;
    }
  }, []);

  const stopLifecycleEventPoll = useCallback(() => {
    pollSessionRef.current += 1;
    clearPollTimer();
  }, [clearPollTimer]);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      stopLifecycleEventPoll();
    };
  }, [stopLifecycleEventPoll]);

  type LoadEventsOptions = {
    silent?: boolean;
    skipMainStatusRefresh?: boolean;
  };

  const loadEvents = useCallback(
    async (options?: LoadEventsOptions) => {
      const silent = options?.silent === true;
      const skipMainStatusRefresh = options?.skipMainStatusRefresh === true;
      const seq = ++reqSeqRef.current;
      if (!silent) {
        setLoading(true);
        loadingOwnerSeqRef.current = seq;
        setError(null);
      } else if (
        loadingOwnerSeqRef.current !== null &&
        loadingOwnerSeqRef.current < seq
      ) {
        loadingOwnerSeqRef.current = null;
        setLoading(false);
      }
      const releaseLoadingIfOwned = () => {
        if (loadingOwnerSeqRef.current !== seq) {
          return;
        }
        loadingOwnerSeqRef.current = null;
        if (mountedRef.current) {
          setLoading(false);
        }
      };
      try {
        const filter: ProcessEventFilter = {
          page: pageRef.current,
          page_size: PAGE_SIZE,
        };
        const currentNodeId = nodeIdRef.current;
        if (currentNodeId) {
          filter.node_id = currentNodeId;
        }
        if (eventTypeFilterRef.current !== 'all') {
          filter.event_type = eventTypeFilterRef.current;
        }

        const response = await listProcessEvents(
          clusterIdRef.current,
          filter,
        );
        if (!mountedRef.current || seq !== reqSeqRef.current) {
          releaseLoadingIfOwned();
          return;
        }
        setEvents(response.events ?? []);
        setTotal(response.total ?? 0);
        setError(null);
        if (!skipMainStatusRefresh) {
          onMainStatusRefreshRef.current?.();
        }
      } catch (err) {
        if (!mountedRef.current || seq !== reqSeqRef.current) {
          releaseLoadingIfOwned();
          return;
        }
        if (!silent) {
          setError(
            err instanceof Error ? err.message : t('monitor.loadEventsError'),
          );
        }
      } finally {
        releaseLoadingIfOwned();
      }
    },
    [t],
  );

  useEffect(() => {
    void loadEvents();
  }, [loadEvents, clusterId, eventTypeFilter, nodeId, page]);

  const loadEventsRef = useRef(loadEvents);
  loadEventsRef.current = loadEvents;

  useEffect(() => {
    if (!lifecyclePollEpoch || lifecyclePollEpoch < 1) {
      return;
    }
    let cancelled = false;
    const session = ++pollSessionRef.current;
    const startedAt = Date.now();

    const schedule = (delayMs: number) => {
      if (cancelled || session !== pollSessionRef.current) {
        return;
      }
      clearPollTimer();
      pollTimerRef.current = setTimeout(() => {
        void tick();
      }, delayMs);
    };

    const tick = async () => {
      if (cancelled || !mountedRef.current || session !== pollSessionRef.current) {
        return;
      }
      await loadEventsRef.current({
        silent: true,
        skipMainStatusRefresh: true,
      });
      if (cancelled || !mountedRef.current || session !== pollSessionRef.current) {
        return;
      }
      if (Date.now() - startedAt >= LIFECYCLE_POLL_TIMEOUT_MS) {
        clearPollTimer();
        return;
      }
      schedule(LIFECYCLE_POLL_INTERVAL_MS);
    };

    void tick();
    return () => {
      cancelled = true;
      if (session === pollSessionRef.current) {
        clearPollTimer();
      }
    };
  }, [lifecyclePollEpoch, clearPollTimer]);

  const filterOptions = [
    {value: 'all', label: t('monitor.allEvents')},
    ...(Object.keys(EVENT_TYPE_META) as ProcessEventType[]).map((key) => ({
      value: key,
      label: t.has(EVENT_TYPE_META[key].labelKey)
        ? t(EVENT_TYPE_META[key].labelKey)
        : key,
    })),
  ];

  const totalPages = Math.max(1, Math.ceil(total / PAGE_SIZE));

  return (
    <section className='space-y-3'>
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <div className='flex items-baseline gap-2'>
          <h3 className='text-sm font-semibold text-foreground'>
            {t('monitor.eventsTitle')}
          </h3>
          <span className='text-xs text-muted-foreground tabular-nums'>
            {t('monitor.eventsDescription', {total})}
          </span>
        </div>
        <div className='flex items-center gap-2'>
          <div className='w-44'>
            <Select
              aria-label={t('monitor.filterByType')}
              value={eventTypeFilter}
              onValueChange={(value) => {
                setEventTypeFilter(value as ProcessEventType | 'all');
                setPage(1);
              }}
              options={filterOptions}
            />
          </div>
          <RetentionToolbarButton domain='process_events' />
          <Button
            type='button'
            variant='secondary'
            size='md'
            iconOnly
            aria-label={t('common.refresh')}
            title={t('common.refresh')}
            onClick={() => void loadEvents()}
          >
            <RefreshCw
              className={`size-3.5 ${loading ? 'animate-spin' : ''}`}
              aria-hidden
            />
          </Button>
        </div>
      </div>

      <TableCard
        loading={loading}
        hasData={events.length > 0}
        skeletonColumns={7}
        skeletonRows={5}
        error={error}
        onRetry={() => void loadEvents()}
        pagination={
          total > 0
            ? {
                currentPage: page,
                totalPages,
                pageSize: PAGE_SIZE,
                totalItems: total,
                onPageChange: setPage,
              }
            : undefined
        }
        empty={
          <EmptyState
            icon={<Activity className='size-6' aria-hidden />}
            title={t('monitor.noEvents')}
            description={t('monitor.eventsDescription', {total: 0})}
          />
        }
      >
        <div className='overflow-x-auto'>
          <Table className='[&_tr]:border-b-[0.5px] [&_tr]:border-border/70'>
            <TableHeader>
              <TableRow>
                <TableHead>{t('monitor.eventType')}</TableHead>
                <TableHead>{t('monitor.hostname')}</TableHead>
                <TableHead>{t('monitor.ip')}</TableHead>
                <TableHead>{t('monitor.processName')}</TableHead>
                <TableHead>{t('monitor.pid')}</TableHead>
                <TableHead>{t('monitor.role')}</TableHead>
                <TableHead>{t('monitor.eventTime')}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {events.map((event) => {
                const meta = EVENT_TYPE_META[event.event_type];
                return (
                  <TableRow key={event.id}>
                    <TableCell>
                      {meta ? (
                        <SoftChip tone={meta.tone} className='font-medium'>
                          {meta.icon}
                          <span className='whitespace-nowrap'>
                            {t.has(meta.labelKey)
                              ? t(meta.labelKey)
                              : event.event_type}
                          </span>
                        </SoftChip>
                      ) : (
                        <NeutralChip>{t('monitor.events.other')}</NeutralChip>
                      )}
                    </TableCell>
                    <TableCell className='text-sm'>
                      {event.hostname || '-'}
                    </TableCell>
                    <TableCell className='font-mono text-xs tabular-nums'>
                      {event.ip || '-'}
                    </TableCell>
                    <TableCell className='font-mono text-xs'>
                      {event.process_name || '-'}
                    </TableCell>
                    <TableCell className='font-mono text-xs tabular-nums'>
                      {event.pid || '-'}
                    </TableCell>
                    <TableCell>
                      <NeutralChip>{event.role || '-'}</NeutralChip>
                    </TableCell>
                    <TableCell className='text-xs text-muted-foreground tabular-nums'>
                      {formatDateTimeMinuteTz(event.created_at)}
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        </div>
      </TableCard>
    </section>
  );
}
