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

import {useCallback, useEffect, useMemo, useRef, useState} from 'react';
import Link from 'next/link';
import {useFormatter, useTranslations} from 'next-intl';
import {ArrowDown, ArrowUpRight, X} from 'lucide-react';
import {LineChart} from '@/components/arc/line-chart/line-chart';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {TruncatedText} from '@/components/common/layout';
import {
  CompositionChart,
  type CompositionChartSeries,
} from '@/components/charts/composition-chart';
import {
  StatusBar,
  StatusBarPlot,
  StatusBarTooltip,
} from '@/components/charts/status-bar';
import {
  StudioTable,
  StudioTableBody,
  StudioTableCell,
  StudioTableColumn,
  StudioTableContent,
  StudioTableEmptyRow,
  StudioTableHeader,
  StudioTableRow,
  StudioTableScroll,
} from '@/components/common/sync/StudioDataTable';
import {
  colorByName,
  toLineChartData,
  type LineChartWindow,
  type NamedSeries,
} from '@/components/common/sync/job-detail/metrics-trend-data';
import {
  allocateMemorySeriesColors,
  buildMemoryBytesChart,
  formatByteTick,
  formatCoresTick,
  formatPercentTick,
  formatUsedOfLimit,
  type MemoryDisplayMode,
} from '@/components/common/observability/memory-chart';
import {Badge} from '@/components/ui/badge';
import {getClusterCapabilities} from '@/lib/cluster-capabilities';
import {buildClusterDetailHref} from '@/lib/observability-links';
import {
  HomeService,
  type HomeClusterDashboard,
  type HomeDashboardSeries,
} from '@/lib/services/dashboard';
import {
  createAxisTickFormatter,
  formatCompositionPeriods,
  formatDateTimeMinuteTz,
} from '@/lib/timezone';
import {cn} from '@/lib/utils';
import {formatBytes, formatDurationSeconds} from './dashboard-format';
import {
  EnvironmentBadge,
  environmentFilterToParam,
} from '@/components/common/cluster/ClusterEnvironment';
import {ClusterDetailGroups} from './ClusterDetailGroups';
import {
  ClusterScopeStrip,
  ClusterScopeStripSkeleton,
  type ClusterScopeItem,
} from './ClusterScopeStrip';
import {DashboardPanel} from './DashboardPanel';
import {NodeScrapeHint} from './NodeScrapeHint';
import {formatPartialErrorKeys} from './dashboard-copy';
import {TrendEmptyState} from './TrendEmptyState';
import {
  FOCUS_HIGHLIGHT_CLASS,
  useFocusPanelHighlight,
} from './use-focus-highlight';
import type {DashboardQuery} from './use-dashboard-query';
import {usePolledResource} from './use-polled-resource';

const CLUSTER_POLL_MS = 30_000;
const HEAP_REFERENCE = 85;
const MAX_COMPOSITION_PERIODS = 24;
const MAX_AVAILABILITY_CELLS = 96;

const formatLabel = (ts: number) => formatDateTimeMinuteTz(ts);

export function buildAvailabilityCells(
  points: [number, number][],
  startMs?: number,
  endMs?: number,
  cellSeconds?: number,
): {id: string; label: string; status: 'up' | 'down' | 'unknown'}[] {
  if (
    startMs !== undefined &&
    endMs !== undefined &&
    Number.isFinite(startMs) &&
    Number.isFinite(endMs) &&
    endMs > startMs &&
    cellSeconds !== undefined &&
    Number.isFinite(cellSeconds) &&
    cellSeconds > 0
  ) {
    const spanMs = endMs - startMs;
    const cellMs = cellSeconds * 1000;
    const cellCount = Math.max(
      1,
      Math.min(MAX_AVAILABILITY_CELLS, Math.round(spanMs / cellMs)),
    );
    const stepMs = spanMs / cellCount;
    const states: ('up' | 'down' | 'unknown')[] = Array.from(
      {length: cellCount},
      () => 'unknown',
    );
    for (const [ts, value] of points) {
      if (!Number.isFinite(ts) || !Number.isFinite(value)) {
        continue;
      }
      if (ts < startMs - stepMs / 2 || ts > endMs + stepMs / 2) {
        continue;
      }
      const idx = Math.min(
        cellCount - 1,
        Math.max(0, Math.floor((ts - startMs) / stepMs)),
      );
      const nextStatus: 'up' | 'down' = value >= 1 ? 'up' : 'down';
      if (states[idx] === 'unknown' || nextStatus === 'down') {
        states[idx] = nextStatus;
      }
    }
    return states.map((status, index) => {
      const cellTs = Math.round(startMs + index * stepMs);
      return {
        id: `${index}-${cellTs}`,
        label: formatDateTimeMinuteTz(cellTs),
        status,
      };
    });
  }
  return points.map((point) => ({
    id: String(point[0]),
    label: formatDateTimeMinuteTz(point[0]),
    status: point[1] >= 1 ? 'up' : 'down',
  }));
}

const JOB_STATE_COLORS: Record<string, string> = {
  running: 'var(--info)',
  scheduled: 'var(--series-3)',
  pending: 'var(--warning)',
  created: 'var(--series-4)',
  finished: 'var(--success)',
  failing: 'color-mix(in oklab, var(--danger) 60%, var(--warning))',
  failed: 'var(--danger)',
  cancelling: 'color-mix(in oklab, var(--text-muted) 70%, var(--warning))',
  canceled: 'var(--text-muted)',
};

const HEALTH_TONE: Record<string, string> = {
  healthy:
    'border-emerald-500/30 bg-emerald-500/10 text-emerald-600 dark:text-emerald-400',
  degraded:
    'border-amber-500/30 bg-amber-500/10 text-amber-600 dark:text-amber-400',
  unhealthy: 'border-red-500/30 bg-red-500/10 text-red-600 dark:text-red-400',
};

function filterByNodeQuery<T>(
  items: T[],
  nodeFilter: string,
  getLabel: (item: T) => string,
): T[] {
  const lower = nodeFilter.trim().toLowerCase();
  if (!lower) {
    return items;
  }
  const exact = items.filter(
    (item) => getLabel(item).trim().toLowerCase() === lower,
  );
  if (exact.length > 0) {
    return exact;
  }
  return items.filter((item) => {
    const candidate = getLabel(item).trim().toLowerCase();
    return (
      Boolean(candidate) &&
      (candidate.includes(lower) || lower.includes(candidate))
    );
  });
}

export function ClusterTab({
  query,
  update,
}: {
  query: DashboardQuery;
  update: (
    patch: Partial<Record<keyof DashboardQuery, string | number | undefined>>,
  ) => void;
}) {
  const t = useTranslations('dashboard.home.clusterTab');
  const tHome = useTranslations('dashboard.home');
  const tObs = useTranslations('observability');
  const format = useFormatter();
  const envParam = environmentFilterToParam(query.environment);
  const resource = usePolledResource<HomeClusterDashboard>(
    JSON.stringify([
      envParam ?? 'all',
      query.clusterId ?? 'all',
      query.range,
      query.start,
      query.end,
    ]),
    () =>
      HomeService.getClusters({
        cluster_id: query.clusterId,
        environment: envParam,
        ...(query.start && query.end
          ? {start: query.start, end: query.end}
          : {range: query.range}),
      }),
    query.start ? 0 : CLUSTER_POLL_MS,
  );
  const data = resource.data;
  const hasMetrics = data?.source === 'prometheus';
  const durationUnits = {d: t('units.d'), h: t('units.h'), m: t('units.m')};

  const byKey = useMemo(() => {
    const map = new Map<string, HomeDashboardSeries[]>();
    for (const item of data?.series ?? []) {
      map.set(item.key, [...(map.get(item.key) ?? []), item]);
    }
    return map;
  }, [data]);
  const nodeColors = useMemo(
    () =>
      colorByName(
        (data?.nodes ?? []).map((node) => node.instance).filter(Boolean),
      ),
    [data],
  );
  const clusterNames = useMemo(() => {
    const map = new Map<number, string>();
    for (const card of data?.clusters ?? []) {
      map.set(card.id, card.name);
    }
    return map;
  }, [data]);
  const clusterEnvs = useMemo(() => {
    const map = new Map<number, string | undefined>();
    for (const card of data?.clusters ?? []) {
      map.set(card.id, card.environment);
    }
    return map;
  }, [data]);
  const disambiguate = useCallback(
    (items: HomeDashboardSeries[]) => {
      const counts = new Map<string, number>();
      for (const item of items) {
        counts.set(item.label, (counts.get(item.label) ?? 0) + 1);
      }
      return items.map((item, index) => {
        const clusterName =
          item.cluster_id != null ? clusterNames.get(item.cluster_id) : undefined;
        const dup = (counts.get(item.label) ?? 0) > 1;
        const key =
          item.cluster_id != null
            ? `${item.label}#${item.cluster_id}`
            : dup
              ? `${item.label}#${index}`
              : item.label;
        return {
          key,
          clusterId: item.cluster_id,
          name: dup && clusterName ? `${item.label} · ${clusterName}` : item.label,
          points: item.points,
          color: nodeColors.get(item.label),
        };
      });
    },
    [clusterNames, nodeColors],
  );
  const chartWindow = useMemo<LineChartWindow | undefined>(() => {
    if (!data || !Number.isFinite(data.start_ms) || !Number.isFinite(data.end_ms) || data.end_ms <= data.start_ms) {
      return undefined;
    }
    return {
      startMs: data.start_ms,
      endMs: data.end_ms,
      stepSeconds: data.step_seconds,
    };
  }, [data]);
  const formatAxis = useMemo(
    () => createAxisTickFormatter(chartWindow),
    [chartWindow],
  );
  const nodeFilter = (query.node ?? '').trim();
  const [memMode, setMemMode] = useState<MemoryDisplayMode>('percent');
  const lineFor = (key: string, reference?: {label: string; value: number}) => {
    const items = filterByNodeQuery(
      byKey.get(key) ?? [],
      nodeFilter,
      (item) => item.label,
    );
    const named = disambiguate(items);
    const chart = toLineChartData(
      named,
      formatLabel,
      formatAxis,
      undefined,
      chartWindow,
    );
    if (reference && chart.data.length > 0) {
      chart.series.push({
        key: '__reference',
        label: reference.label,
        dashed: true,
        color: 'var(--warning)',
      });
      chart.data = chart.data.map((datum) => ({
        ...datum,
        values: {...datum.values, __reference: reference.value},
      }));
    }
    return chart;
  };

  const memPercentChart = useMemo(() => {
    const containerItems = filterByNodeQuery(
      byKey.get('container_mem') ?? [],
      nodeFilter,
      (item) => item.label,
    );
    const heapItems = filterByNodeQuery(
      byKey.get('heap') ?? [],
      nodeFilter,
      (item) => item.label,
    );
    if (containerItems.length === 0) {
      return lineFor('heap', {label: t('charts.heapLine'), value: HEAP_REFERENCE});
    }
    const containerKeys = containerItems.map(
      (item, idx) => `container:${item.label}#${item.cluster_id ?? idx}`,
    );
    const heapKeys = heapItems.map(
      (item, idx) => `heap:${item.label}#${item.cluster_id ?? idx}`,
    );
    const colors = allocateMemorySeriesColors([...containerKeys, ...heapKeys]);
    const named: NamedSeries[] = [
      ...containerItems.map((item, idx) => {
        const key = containerKeys[idx];
        return {
          key,
          name: `${item.label} · ${tObs('charts.containerMemSeries')}`,
          points: item.points,
          color: colors.get(key),
        };
      }),
      ...heapItems.map((item, idx) => {
        const key = heapKeys[idx];
        return {
          key,
          name: `${item.label} · ${tObs('charts.jvmHeapSeries')}`,
          points: item.points,
          color: colors.get(key),
        };
      }),
    ];
    const chart = toLineChartData(
      named,
      formatLabel,
      formatAxis,
      undefined,
      chartWindow,
    );
    if (chart.data.length > 0) {
      chart.series.push({
        key: '__reference',
        label: t('charts.heapLine'),
        dashed: true,
        color: 'var(--warning)',
      });
      chart.data = chart.data.map((datum) => ({
        ...datum,
        values: {...datum.values, __reference: HEAP_REFERENCE},
      }));
    }
    return chart;
    // eslint-disable-next-line react-hooks/exhaustive-deps -- derived from filtered series
  }, [byKey, chartWindow, formatAxis, nodeFilter, nodeColors, t, tObs]);

  const memBytesChart = useMemo(
    () =>
      buildMemoryBytesChart({
        containerUsed: filterByNodeQuery(
          byKey.get('container_mem_bytes') ?? [],
          nodeFilter,
          (item) => item.label,
        ),
        containerLimit: filterByNodeQuery(
          byKey.get('container_mem_limit_bytes') ?? [],
          nodeFilter,
          (item) => item.label,
        ),
        heapUsed: filterByNodeQuery(
          byKey.get('heap_used_bytes') ?? [],
          nodeFilter,
          (item) => item.label,
        ),
        heapMax: filterByNodeQuery(
          byKey.get('heap_max_bytes') ?? [],
          nodeFilter,
          (item) => item.label,
        ),
        labels: {
          containerUsed: tObs('charts.containerMemSeries'),
          containerLimit: tObs('charts.containerMemLimitSeries'),
          heapUsed: tObs('charts.jvmHeapUsedSeries'),
          heapMax: tObs('charts.jvmHeapMaxSeries'),
        },
        formatLabel,
        formatAxis,
        nodeColors,
        window: chartWindow,
      }),
    [byKey, chartWindow, formatAxis, nodeFilter, nodeColors, tObs],
  );

  const composition = useMemo(() => {
    const items = byKey.get('job_state') ?? [];
    const activeItems = items.filter((item) =>
      item.points.some((point) => point[1] > 0),
    );
    if (activeItems.length === 0) {
      return {series: [] as CompositionChartSeries[], periods: [] as string[]};
    }
    const order = Object.keys(JOB_STATE_COLORS);
    const sortedItems = [...activeItems].sort(
      (a, b) => order.indexOf(a.label) - order.indexOf(b.label),
    );

    if (chartWindow) {
      const spanMs = chartWindow.endMs - chartWindow.startMs;
      const stepMs =
        chartWindow.stepSeconds && chartWindow.stepSeconds > 0
          ? chartWindow.stepSeconds * 1000
          : 0;
      const maxByMinutes = Math.max(2, Math.floor(spanMs / 60_000) + 1);
      const maxByStep =
        stepMs > 0 ? Math.max(2, Math.floor(spanMs / stepMs) + 1) : MAX_COMPOSITION_PERIODS;
      const periodCount = Math.min(MAX_COMPOSITION_PERIODS, maxByMinutes, maxByStep);
      const intervals = Math.max(1, periodCount - 1);
      const slotStepMs = spanMs / intervals;
      const slotTimestamps = Array.from({length: periodCount}, (_, index) =>
        index === intervals
          ? chartWindow.endMs
          : Math.round(chartWindow.startMs + (spanMs * index) / intervals),
      );
      const series: CompositionChartSeries[] = sortedItems.map((item) => {
        const bucketed = new Map<number, {value: number; distance: number}>();
        for (const [ts, value] of item.points) {
          if (!Number.isFinite(ts) || !Number.isFinite(value)) {
            continue;
          }
          if (ts < chartWindow.startMs - slotStepMs || ts > chartWindow.endMs + slotStepMs) {
            continue;
          }
          const slotIndex = Math.min(
            intervals,
            Math.max(0, Math.round((ts - chartWindow.startMs) / slotStepMs)),
          );
          const distance = Math.abs(ts - slotTimestamps[slotIndex]);
          const existing = bucketed.get(slotIndex);
          if (!existing || distance <= existing.distance) {
            bucketed.set(slotIndex, {value, distance});
          }
        }
        return {
          id: item.label,
          name: t.has(`jobStates.${item.label}`)
            ? t(`jobStates.${item.label}`)
            : item.label,
          color: JOB_STATE_COLORS[item.label] ?? 'var(--series-2)',
          values: slotTimestamps.map((_, idx) => bucketed.get(idx)?.value ?? null),
        };
      });
      return {
        series,
        periods: formatCompositionPeriods(slotTimestamps, chartWindow),
      };
    }

    const timestamps = Array.from(
      new Set(sortedItems.flatMap((item) => item.points.map((point) => point[0]))),
    ).sort((a, b) => a - b);
    const stride = Math.max(
      1,
      Math.ceil(timestamps.length / MAX_COMPOSITION_PERIODS),
    );
    const picked = timestamps.filter(
      (_, index) => index % stride === 0 || index === timestamps.length - 1,
    );
    const series: CompositionChartSeries[] = sortedItems.map((item) => {
      const values = new Map(item.points.map((point) => [point[0], point[1]]));
      return {
        id: item.label,
        name: t.has(`jobStates.${item.label}`)
          ? t(`jobStates.${item.label}`)
          : item.label,
        color: JOB_STATE_COLORS[item.label] ?? 'var(--series-2)',
        values: picked.map((ts) => values.get(ts) ?? null),
      };
    });
    return {series, periods: formatCompositionPeriods(picked)};
  }, [byKey, chartWindow, t]);

  const cards = (data?.clusters ?? []).filter(
    (card) => getClusterCapabilities(card.infra_type).hasPersistentNodes,
  );
  const excludedClusterIds = useMemo(() => {
    const ids = new Set<number>();
    for (const card of data?.clusters ?? []) {
      if (!getClusterCapabilities(card.infra_type).hasPersistentNodes) {
        ids.add(card.id);
      }
    }
    return ids;
  }, [data?.clusters]);
  const visibleNodes = useMemo(
    () =>
      (data?.nodes ?? []).filter(
        (node) => !excludedClusterIds.has(node.cluster_id),
      ),
    [data?.nodes, excludedClusterIds],
  );
  const totals = cards.reduce(
    (acc, card) => ({
      online: acc.online + card.nodes_online,
      total: acc.total + card.nodes_total,
      running: acc.running + card.running_jobs,
      alerts: acc.alerts + card.active_alerts,
      heap: Math.max(acc.heap, card.max_heap_percent ?? 0),
    }),
    {online: 0, total: 0, running: 0, alerts: 0, heap: 0},
  );
  const cardDescription = (info: {
    online: number;
    total: number;
    running: number;
    heap?: number;
    alerts: number;
  }) => (
    <span className='flex flex-col gap-0.5'>
      <span>
        {t('cardDesc', {
          online: info.online,
          total: info.total,
          running: info.running,
        })}
      </span>
      <span>
        {info.heap !== undefined && info.heap > 0
          ? `${t('cardHeap', {value: format.number(info.heap, {maximumFractionDigits: 0})})} · `
          : ''}
        {t('cardAlerts', {count: info.alerts})}
      </span>
    </span>
  );
  const items: ClusterScopeItem[] = useMemo(
    () => [
      {
        key: 'all',
        title: t('allClusters'),
        description: cardDescription({
          ...totals,
          heap: totals.heap || undefined,
        }),
      },
      ...cards.map((card) => ({
        key: String(card.id),
        title: card.version ? `${card.name} · ${card.version}` : card.name,
        description: cardDescription({
          online: card.nodes_online,
          total: card.nodes_total,
          running: card.running_jobs,
          heap: card.max_heap_percent,
          alerts: card.active_alerts,
        }),
        badge: (
          <EnvironmentBadge
            environment={card.environment}
            className='px-1.5 py-0 text-[10px]'
          />
        ),
        meta: (
          <Badge
            variant='outline'
            className={cn(
              'rounded-sm px-1.5 py-0 text-[11px]',
              HEALTH_TONE[card.health_status],
            )}
          >
            {t.has(`health.${card.health_status}`)
              ? t(`health.${card.health_status}`)
              : card.health_status}
          </Badge>
        ),
      })),
    ],
    // eslint-disable-next-line react-hooks/exhaustive-deps -- cards/totals derive directly from data
    [data, format, t],
  );
  const lastItems = useRef<ClusterScopeItem[]>([]);
  useEffect(() => {
    if (data) {
      lastItems.current = items;
    }
  }, [data, items]);
  const stripItems =
    data || lastItems.current.length === 0 ? items : lastItems.current;

  const availability = byKey.get('availability') ?? [];
  const latestScrapes = useMemo(
    () =>
      new Map(
        (data?.nodes ?? []).map((node) => [
          `${node.instance}#${node.cluster_id}`,
          node.latest_scrape,
        ]),
      ),
    [data],
  );
  const cellText = data
    ? formatDurationSeconds(data.cell_seconds, durationUnits)
    : '';
  const signals = data?.signals;
  const signalItems = signals
    ? [
        {
          key: 'clusterSafe',
          ok: signals.clusters_safe === signals.clusters_total,
          value: `${signals.clusters_safe}/${signals.clusters_total}`,
        },
        {
          key: 'deadlocked',
          ok: (signals.deadlocked_threads ?? 0) === 0,
          value: format.number(signals.deadlocked_threads ?? 0),
        },
        {
          key: 'fd',
          ok: (signals.fd_percent_max ?? 0) < 80,
          value: `${format.number(signals.fd_percent_max ?? 0, {maximumFractionDigits: 1})}%`,
        },
        {
          key: 'reject',
          ok: (signals.pool_reject_rate ?? 0) === 0,
          value: t('signals.perSec', {
            value: format.number(signals.pool_reject_rate ?? 0, {
              maximumFractionDigits: 2,
            }),
          }),
        },
        {
          key: 'hzQueue',
          ok: (signals.hz_queue_util_max ?? 0) < 80,
          value: `${format.number(signals.hz_queue_util_max ?? 0, {maximumFractionDigits: 1})}%`,
        },
        {
          key: 'endpoints',
          ok: signals.endpoints_down === 0,
          value: format.number(signals.endpoints_down),
        },
      ]
    : [];
  const allGood =
    signalItems.length > 0 && signalItems.every((item) => item.ok);

  const activeFocus = useFocusPanelHighlight(
    query.focus === 'mem' || query.focus === 'cpu' ? query.focus : '',
    Boolean(data && hasMetrics),
    `cluster-tab:${query.clusterId ?? 'all'}:${nodeFilter}`,
  );
  const displayedNodes = useMemo(
    () => filterByNodeQuery(visibleNodes, nodeFilter, (node) => node.instance),
    [visibleNodes, nodeFilter],
  );

  return (
    <div className='flex flex-col gap-3' data-testid='home-cluster-tab'>
      {resource.loading && !data && lastItems.current.length === 0 ? (
        <ClusterScopeStripSkeleton count={3} />
      ) : (
        <ClusterScopeStrip
          label={t('cardsLabel')}
          value={query.clusterId ? String(query.clusterId) : 'all'}
          onValueChange={(value) =>
            update({clusterId: value === 'all' ? undefined : value, page: 1})
          }
          items={stripItems}
        />
      )}
      {query.clusterId || nodeFilter || data ? (
        <div className='flex flex-wrap items-center gap-2 text-xs'>
          {nodeFilter ? (
            <span
              className='inline-flex items-center gap-1.5 rounded-md border border-border/70 bg-muted/40 px-2.5 py-1 text-foreground'
              data-testid='cluster-tab-node-filter'
            >
              <span>{tObs('nodeFilter', {node: nodeFilter})}</span>
              <button
                type='button'
                onClick={() => update({node: undefined})}
                className='inline-flex items-center text-muted-foreground transition-colors hover:text-foreground'
                aria-label={tObs('clearFilter')}
              >
                <X className='size-3' aria-hidden />
              </button>
            </span>
          ) : null}
          {query.clusterId || data ? (
            <Link
              href={
                query.clusterId
                  ? buildClusterDetailHref(query.clusterId, 'nodes')
                  : '#cluster-nodes'
              }
              data-testid='cluster-tab-open-cluster-detail'
              className='ml-auto inline-flex items-center gap-1 rounded-md border border-border/70 bg-background/70 px-2.5 py-1 text-xs text-muted-foreground transition-colors hover:border-border hover:text-foreground'
            >
              <span>{tObs('clusterNodes')}</span>
              {query.clusterId ? (
                <ArrowUpRight className='size-3.5' aria-hidden />
              ) : (
                <ArrowDown className='size-3.5' aria-hidden />
              )}
            </Link>
          ) : null}
        </div>
      ) : null}
      {data?.partial_errors?.length ? (
        <p className='text-xs text-amber-600 dark:text-amber-400' role='status'>
          {t('partial', {keys: formatPartialErrorKeys(data.partial_errors).map((key) => tHome(`partialBlocks.${key}`)).join(', ')})}
        </p>
      ) : null}

      {data && !hasMetrics ? (
        <TrendEmptyState reason={data.reason} />
      ) : data ? (
        <>
          <DashboardPanel
            title={t('availability.title')}
            hint={t('availability.hint', {cell: cellText})}
            testId='home-availability'
          >
                {availability.length === 0 ? (
                  <p className='py-4 text-center text-xs text-muted-foreground'>
                    {t('availability.empty')}
                  </p>
                ) : (
                  <div className='flex flex-col gap-2'>
                    {disambiguate(availability).map((item) => {
                      const ok = item.points.filter(
                        (point) => point[1] >= 1,
                      ).length;
                      const percent = item.points.length
                        ? (ok / item.points.length) * 100
                        : 0;
                      return (
                        <div
                          key={item.key}
                          className='grid grid-cols-[minmax(0,1fr)_3.5rem] items-center gap-x-3 gap-y-1 sm:grid-cols-[minmax(0,10rem)_minmax(0,1fr)_3.5rem]'
                        >
                          <div className='flex min-w-0 flex-col items-start'>
                            <TruncatedText
                              text={item.name}
                              mono
                              className='max-w-full text-xs text-muted-foreground'
                            />
                            <NodeScrapeHint
                              name={item.name}
                              status={item.clusterId ? latestScrapes.get(item.key) : undefined}
                            />
                          </div>
                          <StatusBar
                            className='order-last col-span-2 sm:order-none sm:col-span-1'
                            label={item.name}
                            statuses={[
                              {
                                id: 'up',
                                label: t('availability.up'),
                                color: 'var(--success)',
                              },
                              {
                                id: 'down',
                                label: t('availability.down'),
                                color: 'var(--danger)',
                              },
                              {
                                id: 'unknown',
                                label: t('availability.unknown'),
                                color: 'var(--text-muted)',
                              },
                            ]}
                            data={buildAvailabilityCells(
                              item.points,
                              data.start_ms,
                              data.end_ms,
                              data.cell_seconds,
                            )}
                          >
                            <StatusBarPlot />
                            <StatusBarTooltip />
                          </StatusBar>
                          <span
                            className={cn(
                              'text-right text-xs tabular-nums',
                              percent < 100
                                ? 'text-foreground'
                                : 'text-muted-foreground',
                            )}
                          >
                            {format.number(percent, {maximumFractionDigits: 1})}%
                          </span>
                        </div>
                      );
                    })}
                  </div>
                )}
              </DashboardPanel>

          <div className='grid gap-3 lg:grid-cols-2'>
            {(() => {
              const hasBytes = memBytesChart.data.length > 0;
              const effectiveMode: MemoryDisplayMode =
                memMode === 'bytes' && hasBytes ? 'bytes' : 'percent';
              const isBytes = effectiveMode === 'bytes';
              const activeHeapLine = isBytes ? memBytesChart : memPercentChart;
              const isFocused = activeFocus === 'mem';
              return (
                <DashboardPanel
                  key='heap'
                  title={t('charts.heap')}
                  hint={isBytes ? undefined : t('charts.heapUnit')}
                  focusMetric='mem'
                  actions={
                    hasBytes ? (
                      <SegmentedControl
                        label={tObs('charts.memoryModeLabel')}
                        value={effectiveMode}
                        onValueChange={(value) =>
                          setMemMode(value as MemoryDisplayMode)
                        }
                        options={[
                          {
                            value: 'percent',
                            label: tObs('charts.modePercent'),
                            testId: 'cluster-tab-memory-mode-percent',
                          },
                          {
                            value: 'bytes',
                            label: tObs('charts.modeActual'),
                            testId: 'cluster-tab-memory-mode-bytes',
                          },
                        ]}
                      />
                    ) : undefined
                  }
                  className={cn(isFocused && FOCUS_HIGHLIGHT_CLASS)}
                >
                  <LineChart
                    label={t('charts.heap')}
                    unit={isBytes ? '' : t('charts.heapUnit')}
                    data={activeHeapLine.data}
                    series={activeHeapLine.series}
                    height={200}
                    emptyLabel={t('charts.empty')}
                    clearLabel={t('charts.legendClear')}
                    resetLabel={t('charts.legendAll')}
                    categoryLabel={t('charts.time')}
                    formatValue={(value) =>
                      isBytes
                        ? formatBytes(value)
                        : `${format.number(value, {maximumFractionDigits: 2})}%`
                    }
                    formatTick={isBytes ? formatByteTick : formatPercentTick}
                  />
                </DashboardPanel>
              );
            })()}
            {[
              {
                key: 'cpu',
                focusMetric: 'cpu' as const,
                title: t('charts.cpu'),
                unit: t('charts.cpuUnit'),
                suffix: '',
                tickFormatter: formatCoresTick,
              },
              {
                key: 'gc',
                focusMetric: undefined,
                title: t('charts.gc'),
                unit: t('charts.gcUnit'),
                suffix: '%',
                tickFormatter: formatPercentTick,
              },
            ].map((chart) => {
              const line = lineFor(chart.key);
              const isFocused =
                Boolean(chart.focusMetric) && activeFocus === chart.focusMetric;
              return (
                <DashboardPanel
                  key={chart.key}
                  title={chart.title}
                  hint={chart.unit}
                  focusMetric={chart.focusMetric}
                  className={cn(isFocused && FOCUS_HIGHLIGHT_CLASS)}
                >
                  <LineChart
                    label={chart.title}
                    unit={chart.unit}
                    data={line.data}
                    series={line.series}
                    height={200}
                    emptyLabel={t('charts.empty')}
                    clearLabel={t('charts.legendClear')}
                    resetLabel={t('charts.legendAll')}
                    categoryLabel={t('charts.time')}
                    formatValue={(value) =>
                      `${format.number(value, {maximumFractionDigits: 2})}${chart.suffix}`
                    }
                    formatTick={chart.tickFormatter}
                  />
                </DashboardPanel>
              );
            })}
            <DashboardPanel
              title={t('charts.jobState')}
              hint={t('charts.jobStateUnit')}
            >
              {composition.series.length === 0 ? (
                <p className='py-16 text-center text-xs text-muted-foreground'>
                  {t('charts.empty')}
                </p>
              ) : (
                <CompositionChart
                  label={t('charts.jobState')}
                  series={composition.series}
                  periods={composition.periods}
                  formatValue={(value) => format.number(value)}
                />
              )}
            </DashboardPanel>
          </div>

          <ClusterDetailGroups query={query} nodeColors={nodeColors} />
        </>
      ) : null}

      {data ? (
        <div
          id='cluster-nodes'
          tabIndex={-1}
          className='grid scroll-mt-4 gap-3 xl:grid-cols-[minmax(0,1fr)_20rem]'
        >
          <DashboardPanel
            title={t('nodes.title')}
            hint={t('nodes.count', {count: displayedNodes.length})}
            flush
            className='overflow-hidden'
            testId='home-node-table'
          >
            <StudioTable label={t('nodes.title')}>
              <StudioTableScroll>
                <StudioTableContent minWidth={760}>
                  <StudioTableHeader>
                    <StudioTableColumn>{t('nodes.node')}</StudioTableColumn>
                    <StudioTableColumn>{t('nodes.cluster')}</StudioTableColumn>
                    <StudioTableColumn>{t('nodes.role')}</StudioTableColumn>
                    <StudioTableColumn>{t('nodes.status')}</StudioTableColumn>
                    <StudioTableColumn>{t('nodes.heap')}</StudioTableColumn>
                    <StudioTableColumn align='end' style={{minWidth: 0}}>
                      {t('nodes.cpu')}
                    </StudioTableColumn>
                    <StudioTableColumn align='end' style={{minWidth: 0}}>
                      {t('nodes.threads')}
                    </StudioTableColumn>
                    <StudioTableColumn align='end' style={{minWidth: 0}}>
                      {t('nodes.fd')}
                    </StudioTableColumn>
                    <StudioTableColumn>{t('nodes.uptime')}</StudioTableColumn>
                  </StudioTableHeader>
                  <StudioTableBody dimmed={resource.refreshing}>
                    {displayedNodes.length === 0 ? (
                      <StudioTableEmptyRow colSpan={9}>
                        {t('nodes.empty')}
                      </StudioTableEmptyRow>
                    ) : (
                      displayedNodes.map((node) => {
                        const problem = !node.agent_online
                          ? t('nodes.agentOffline')
                          : node.scrape_up === false
                            ? t('nodes.scrapeDown')
                            : node.node_active === false
                              ? t('nodes.nodeDown')
                              : null;
                        const isNodeMatch =
                          Boolean(nodeFilter) &&
                          node.instance
                            .toLowerCase()
                            .includes(nodeFilter.toLowerCase());
                        return (
                          <StudioTableRow
                            key={node.node_id}
                            className={cn(isNodeMatch && 'bg-primary/[0.04]')}
                          >
                            <StudioTableCell className='font-mono'>
                              <Link
                                href={buildClusterDetailHref(
                                  node.cluster_id,
                                  'nodes',
                                )}
                                className='inline-flex items-center gap-1.5 transition-colors hover:text-primary'
                              >
                                <span
                                  className='size-2 shrink-0 rounded-full'
                                  style={{
                                    background:
                                      nodeColors.get(node.instance) ??
                                      'var(--text-muted)',
                                  }}
                                  aria-hidden='true'
                                />
                                {node.instance || '-'}
                              </Link>
                            </StudioTableCell>
                            <StudioTableCell className='text-muted-foreground'>
                              <span className='inline-flex items-center gap-1.5'>
                                <Link
                                  href={buildClusterDetailHref(
                                    node.cluster_id,
                                    'nodes',
                                  )}
                                  data-testid={`cluster-node-link-${node.cluster_id}`}
                                  className='inline-flex items-center gap-1 transition-colors hover:text-foreground'
                                >
                                  <span>{node.cluster_name}</span>
                                  <ArrowUpRight
                                    className='size-3 shrink-0 opacity-60'
                                    aria-hidden
                                  />
                                </Link>
                                <EnvironmentBadge
                                  environment={clusterEnvs.get(node.cluster_id)}
                                  className='shrink-0 px-1.5 py-0 text-[10px]'
                                />
                              </span>
                            </StudioTableCell>
                            <StudioTableCell className='text-muted-foreground'>
                              {node.role}
                              {node.master ? ` · ${t('nodes.master')}` : ''}
                            </StudioTableCell>
                            <StudioTableCell>
                              <Badge
                                variant='outline'
                                className={cn(
                                  'rounded-sm px-1.5 py-0 text-[11px]',
                                  problem
                                    ? HEALTH_TONE.degraded
                                    : HEALTH_TONE.healthy,
                                )}
                              >
                                {problem ?? node.status}
                              </Badge>
                            </StudioTableCell>
                            <StudioTableCell>
                              {node.heap_percent === undefined ? (
                                '-'
                              ) : (
                                <div className='flex flex-col gap-0.5'>
                                  <span className='flex items-center gap-2'>
                                    <span className='h-1.5 w-16 overflow-hidden rounded-full bg-muted'>
                                      <span
                                        className='block h-full rounded-full'
                                        style={{
                                          width: `${Math.min(100, node.heap_percent)}%`,
                                          background:
                                            node.heap_percent >= HEAP_REFERENCE
                                              ? 'var(--danger)'
                                              : 'var(--series-1)',
                                        }}
                                      />
                                    </span>
                                    <span className='tabular-nums'>
                                      {format.number(node.heap_percent, {
                                        maximumFractionDigits: 0,
                                      })}
                                      %
                                    </span>
                                  </span>
                                  {formatUsedOfLimit(
                                    node.heap_used_bytes,
                                    node.heap_max_bytes,
                                  ) ? (
                                    <span className='font-mono text-[11px] text-muted-foreground tabular-nums'>
                                      {formatUsedOfLimit(
                                        node.heap_used_bytes,
                                        node.heap_max_bytes,
                                      )}
                                    </span>
                                  ) : null}
                                </div>
                              )}
                            </StudioTableCell>
                            <StudioTableCell
                              align='end'
                              className='tabular-nums'
                            >
                              {node.cpu_cores === undefined
                                ? '-'
                                : t('nodes.cores', {
                                    value: format.number(node.cpu_cores, {
                                      maximumFractionDigits: 2,
                                    }),
                                  })}
                            </StudioTableCell>
                            <StudioTableCell
                              align='end'
                              className='tabular-nums'
                            >
                              {node.threads === undefined
                                ? '-'
                                : format.number(node.threads)}
                            </StudioTableCell>
                            <StudioTableCell
                              align='end'
                              className='tabular-nums'
                            >
                              {node.fd_percent === undefined
                                ? '-'
                                : `${format.number(node.fd_percent, {maximumFractionDigits: 1})}%`}
                            </StudioTableCell>
                            <StudioTableCell className='whitespace-nowrap tabular-nums text-muted-foreground'>
                              {node.uptime_seconds === undefined
                                ? '-'
                                : formatDurationSeconds(
                                    node.uptime_seconds,
                                    durationUnits,
                                  )}
                            </StudioTableCell>
                          </StudioTableRow>
                        );
                      })
                    )}
                  </StudioTableBody>
                </StudioTableContent>
              </StudioTableScroll>
            </StudioTable>
          </DashboardPanel>

          {signals ? (
            <DashboardPanel
              title={t('signals.title')}
              hint={allGood ? t('signals.allGood') : undefined}
              testId='home-signals'
            >
              <ul className='mt-1 flex flex-col divide-y divide-border/60'>
                {signalItems.map((item) => (
                  <li
                    key={item.key}
                    className='flex items-center gap-2 py-2 text-xs'
                  >
                    <TruncatedText
                      text={t(`signals.${item.key}`)}
                      className='min-w-0 flex-1 text-muted-foreground'
                    />
                    <span className='shrink-0 text-sm font-medium tabular-nums'>
                      {item.value}
                    </span>
                    <Badge
                      variant='outline'
                      className={cn(
                        'shrink-0 rounded-sm px-1 py-0 text-[10px]',
                        item.ok ? HEALTH_TONE.healthy : HEALTH_TONE.degraded,
                      )}
                    >
                      {item.ok ? t('signals.ok') : t('signals.bad')}
                    </Badge>
                  </li>
                ))}
              </ul>
            </DashboardPanel>
          ) : null}
        </div>
      ) : null}
    </div>
  );
}
