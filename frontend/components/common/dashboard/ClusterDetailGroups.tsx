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

import {useEffect, useMemo, useState} from 'react';
import {useTranslations} from 'next-intl';
import {ChevronDown} from 'lucide-react';
import {LineChart} from '@/components/arc/line-chart/line-chart';
import {DonutChart} from '@/components/arc/donut-chart/donut-chart';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {Select} from '@/components/arc/select/select';
import {BarChart} from '@/components/charts/bar-chart';
import {
  StatusBar,
  StatusBarPlot,
  StatusBarTooltip,
} from '@/components/charts/status-bar';
import {
  SegmentedPanelTransition,
  SoftChip,
  TruncatedText,
} from '@/components/common/layout';
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover';
import {Progress} from '@/components/ui/progress';
import {cn} from '@/lib/utils';
import {
  latestValue,
  toLineChartData,
  type LineChartWindow,
} from '@/components/common/sync/job-detail/metrics-trend-data';
import {
  colorForLabels,
  formatBytes,
  formatCompactNumber,
} from './dashboard-format';
import {
  HomeService,
  type HomeClusterDetail,
  type HomeDetailPanel,
} from '@/lib/services/dashboard';
import {
  createAxisTickFormatter,
  formatAxisTick,
  formatDateTimeMinuteTz,
  isSameDayInZone,
} from '@/lib/timezone';
import {environmentFilterToParam} from '@/components/common/cluster/ClusterEnvironment';
import {DashboardPanel} from './DashboardPanel';
import {formatPartialErrorKeys} from './dashboard-copy';
import {
  FOCUS_HIGHLIGHT_CLASS,
  useFocusPanelHighlight,
} from './use-focus-highlight';
import type {DashboardQuery} from './use-dashboard-query';
import {usePolledResource} from './use-polled-resource';

const DETAIL_POLL_MS = 30_000;

const DETAIL_GROUPS = ['jvm', 'gc', 'sched', 'store', 'proc'] as const;
type DetailGroup = (typeof DETAIL_GROUPS)[number];

const ALL_INSTANCES = '__all__';

const formatLabel = (ts: number) => formatDateTimeMinuteTz(ts);

const unitSuffix = (unit: string, perSecondLabel: string) =>
  unit === 'bytes'
    ? 'B'
    : unit === 'percent'
      ? '%'
      : unit === 'per_second'
        ? perSecondLabel
        : unit === 'ms'
          ? 'ms'
          : '';

const DASHED_DIMS: Record<string, string[]> = {
  heap: ['committed'],
  threads: ['peak'],
};

const REF_LINES: Record<string, number> = {
  gc_pause: 10,
};

const isAllZero = (points: [number, number][]) =>
  points.every((point) => Math.abs(point[1]) < 1e-9);

const fdTone = (percent: number) =>
  percent >= 80 ? 'bg-[var(--warning)]' : undefined;

const eventKindTone = (kind: string) =>
  kind === 'node_restart'
    ? 'amber'
    : kind === 'members_change'
      ? 'blue'
      : 'muted';

export function bucketSignalPoints(
  points: [number, number][],
  maxBuckets = 24,
): {id: string; startTs: number; endTs: number; peak: number}[] {
  if (points.length === 0) {
    return [];
  }
  if (points.length <= maxBuckets) {
    return points.map(([ts, value], index) => ({
      id: `b-${index}-${ts}`,
      startTs: ts,
      endTs: ts,
      peak: value,
    }));
  }
  const buckets: {id: string; startTs: number; endTs: number; peak: number}[] =
    [];
  for (let index = 0; index < maxBuckets; index += 1) {
    const start = Math.floor((index * points.length) / maxBuckets);
    const end = Math.floor(((index + 1) * points.length) / maxBuckets);
    const slice = points.slice(start, end);
    const startTs = slice[0]?.[0];
    const endTs = slice[slice.length - 1]?.[0];
    if (startTs === undefined || endTs === undefined) {
      continue;
    }
    buckets.push({
      id: `b-${index}-${startTs}`,
      startTs,
      endTs,
      peak: slice.reduce((max, point) => Math.max(max, point[1]), 0),
    });
  }
  return buckets;
}

export function ClusterDetailGroups({
  query,
  nodeColors,
}: {
  query: DashboardQuery;
  nodeColors: Map<string, string>;
}) {
  const t = useTranslations('dashboard.home.clusterTab.detail');
  const tHome = useTranslations('dashboard.home');
  const [group, setGroup] = useState<DetailGroup>(
    query.focus === 'disk' ? 'store' : 'jvm',
  );
  const [selectedInstance, setSelectedInstance] = useState<string>('');

  useEffect(() => {
    if (query.focus === 'disk') {
      setGroup('store');
    }
  }, [query.focus]);

  const envParam = environmentFilterToParam(query.environment);
  const resource = usePolledResource<HomeClusterDetail>(
    JSON.stringify([
      'cluster-detail',
      group,
      envParam ?? 'all',
      query.clusterId ?? 'all',
      query.range,
      query.start,
      query.end,
    ]),
    () =>
      HomeService.getClustersDetail({
        cluster_id: query.clusterId,
        environment: envParam,
        group,
        ...(query.start && query.end
          ? {start: query.start, end: query.end}
          : {range: query.range}),
      }),
    query.start ? 0 : DETAIL_POLL_MS,
  );
  const data =
    resource.data && (!resource.data.group || resource.data.group === group)
      ? resource.data
      : null;
  const isGroupLoading = resource.loading || (resource.data !== null && !data);
  const activeFocus = useFocusPanelHighlight(
    query.focus === 'disk' ? 'disk' : '',
    Boolean(data) && group === 'store',
    `cluster-detail:${envParam ?? 'all'}:${query.clusterId ?? 'all'}:${group}`,
  );

  const instances = useMemo(() => {
    const set = new Set<string>();
    for (const panel of data?.panels ?? []) {
      if (panel.key === 'members') {
        continue;
      }
      for (const entry of panel.series) {
        if (entry.instance) {
          set.add(entry.instance);
        }
      }
    }
    return Array.from(set).sort((a, b) => a.localeCompare(b));
  }, [data]);

  const matchedQueryInstance = useMemo(() => {
    const target = (query.node ?? '').trim().toLowerCase();
    if (!target) {
      return '';
    }
    return (
      instances.find((item) => item.toLowerCase() === target) ??
      instances.find((item) => item.toLowerCase().includes(target)) ??
      ''
    );
  }, [instances, query.node]);

  const effectiveInstance =
    instances.length <= 1
      ? (instances[0] ?? ALL_INSTANCES)
      : selectedInstance === ALL_INSTANCES
        ? ALL_INSTANCES
        : selectedInstance && instances.includes(selectedInstance)
          ? selectedInstance
          : matchedQueryInstance || instances[0];

  const panelsByKey = useMemo(() => {
    const map = new Map<string, HomeDetailPanel>();
    for (const item of data?.panels ?? []) {
      map.set(item.key, item);
    }
    return map;
  }, [data]);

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

  const charts = useMemo(() => {
    const map = new Map<string, ReturnType<typeof toLineChartData>>();
    for (const item of data?.panels ?? []) {
      const baseSeries =
        item.key === 'hz_queue'
          ? item.series.filter((entry) => !isAllZero(entry.points))
          : item.key === 'classes'
            ? item.series.filter((entry) => entry.label === 'loaded')
            : item.series;
      const series =
        effectiveInstance !== ALL_INSTANCES && item.key !== 'members'
          ? baseSeries.filter((entry) => entry.instance === effectiveInstance)
          : baseSeries;
      const singleLabel = new Set(series.map((entry) => entry.label)).size <= 1;
      const singleInstanceView =
        new Set(series.map((entry) => entry.instance)).size <= 1;
      const dimColors = colorForLabels(series.map((entry) => entry.label));
      const instColors = colorForLabels(
        series.map((entry) => entry.instance),
      );
      const dashed = new Set(DASHED_DIMS[item.key] ?? []);
      const named = series.map((entry) => {
        const seriesName =
          singleInstanceView && !singleLabel
            ? entry.label
            : `${entry.instance} · ${entry.label}`;
        return {
          key: seriesName,
          name: seriesName,
          points: entry.points,
          color: singleLabel
            ? (nodeColors.get(entry.instance) ?? instColors.get(entry.instance))
            : dimColors.get(entry.label),
          dashed: dashed.has(entry.label) || undefined,
        };
      });
      const chart = toLineChartData(
        named,
        formatLabel,
        formatAxis,
        undefined,
        chartWindow,
      );
      const refValue = item.reference ?? REF_LINES[item.key];
      const refLabel =
        item.reference !== undefined
          ? t('referenceNodes')
          : `${refValue}${item.unit === 'percent' ? '%' : ''}`;
      if (refValue !== undefined && chart.data.length > 0) {
        chart.series.push({
          key: '__reference',
          label: refLabel,
          dashed: true,
          color: 'var(--warning)',
        });
        chart.data = chart.data.map((datum) => ({
          ...datum,
          values: {...datum.values, __reference: refValue},
        }));
      }
      map.set(item.key, chart);
    }
    return map;
  }, [chartWindow, data, effectiveInstance, formatAxis, nodeColors, t]);

  const panelTitle = (item: HomeDetailPanel) =>
    t.has(`panels.${item.key}`) ? t(`panels.${item.key}`) : item.key;

  const storeBars = useMemo(() => {
    const owned = (panelsByKey.get('store_owned')?.series ?? []).filter(
      (entry) =>
        effectiveInstance === ALL_INSTANCES ||
        entry.instance === effectiveInstance,
    );
    const backup = (panelsByKey.get('store_backup')?.series ?? []).filter(
      (entry) =>
        effectiveInstance === ALL_INSTANCES ||
        entry.instance === effectiveInstance,
    );
    const singleNode = new Set(owned.map((entry) => entry.instance)).size <= 1;
    const categories: string[] = [];
    const ownedValues: number[] = [];
    const backupValues: number[] = [];
    const backupMap = new Map(
      backup.map((entry) => [`${entry.instance}|${entry.label}`, entry]),
    );
    for (const entry of owned) {
      categories.push(
        singleNode ? entry.label : `${entry.instance} · ${entry.label}`,
      );
      ownedValues.push(latestValue(entry.points));
      backupValues.push(
        latestValue(
          backupMap.get(`${entry.instance}|${entry.label}`)?.points ?? [],
        ),
      );
    }
    return {categories, ownedValues, backupValues};
  }, [panelsByKey, effectiveInstance]);

  const metricRows = useMemo(() => {
    const build = (key: string, preferred: string[]) => {
      const item = panelsByKey.get(key);
      if (!item) {
        return [] as {
          instance: string;
          value: number;
          peak: number;
          points: [number, number][];
        }[];
      }
      const byInstance = new Map<
        string,
        {value: number; peak: number; points: [number, number][]}
      >();
      for (const entry of item.series) {
        if (
          effectiveInstance !== ALL_INSTANCES &&
          entry.instance !== effectiveInstance
        ) {
          continue;
        }
        if (!preferred.includes(entry.label)) {
          continue;
        }
        const value = latestValue(entry.points);
        const peak = entry.points.reduce(
          (max, point) => Math.max(max, point[1]),
          0,
        );
        const slot = byInstance.get(entry.instance);
        if (
          !slot ||
          peak > slot.peak ||
          (peak === slot.peak &&
            (value > slot.value || slot.points.length === 0))
        ) {
          byInstance.set(entry.instance, {value, peak, points: entry.points});
        }
      }
      return Array.from(byInstance, ([instance, slot]) => ({
        instance,
        value: slot.value,
        peak: slot.peak,
        points: slot.points,
      })).sort((a, b) => a.instance.localeCompare(b.instance));
    };
    return {
      deadlocked: build('deadlocked', ['deadlocked', 'monitor']),
      reject: build('reject', ['reject']),
    };
  }, [panelsByKey, effectiveInstance]);

  const partitionDonut = useMemo(() => {
    const item = panelsByKey.get('partitions');
    if (!item) {
      return [];
    }
    const byInstance = new Map<string, number>();
    for (const entry of item.series) {
      if (entry.label === 'total') {
        continue;
      }
      byInstance.set(
        entry.instance,
        (byInstance.get(entry.instance) ?? 0) + latestValue(entry.points),
      );
    }
    const colors = colorForLabels(Array.from(byInstance.keys()));
    return Array.from(byInstance, ([instance, value]) => ({
      key: instance,
      label: instance,
      value,
      color: colors.get(instance),
    })).sort((a, b) => a.label.localeCompare(b.label));
  }, [panelsByKey]);

  const fdRows = useMemo(() => {
    const item = panelsByKey.get('fds');
    if (!item) {
      return [];
    }
    const open = new Map<string, number>();
    const max = new Map<string, number>();
    for (const entry of item.series) {
      if (
        effectiveInstance !== ALL_INSTANCES &&
        entry.instance !== effectiveInstance
      ) {
        continue;
      }
      if (entry.label === 'open') {
        open.set(entry.instance, latestValue(entry.points));
      } else if (entry.label === 'max') {
        max.set(entry.instance, latestValue(entry.points));
      }
    }
    return Array.from(open, ([instance, openFd]) => {
      const maxFd = max.get(instance) ?? 0;
      return {
        instance,
        open: openFd,
        max: maxFd,
        percent: maxFd > 0 ? (openFd / maxFd) * 100 : 0,
      };
    }).sort((a, b) => b.percent - a.percent);
  }, [panelsByKey, effectiveInstance]);

  const eventSummary = useMemo(() => {
    const raw = data?.events ?? [];
    if (raw.length === 0) {
      return null;
    }
    const sorted = [...raw].sort((a, b) => b.ts_ms - a.ts_ms);
    const counts = new Map<string, number>();
    for (const event of sorted) {
      counts.set(event.kind, (counts.get(event.kind) ?? 0) + 1);
    }
    const preferredOrder = ['node_restart', 'members_change'];
    const orderedKinds = [
      ...preferredOrder.filter((kind) => counts.has(kind)),
      ...Array.from(counts.keys()).filter(
        (kind) => !preferredOrder.includes(kind),
      ),
    ];
    return {
      sorted,
      latest: sorted[0]!,
      counts: orderedKinds.map((kind) => ({kind, count: counts.get(kind)!})),
    };
  }, [data?.events]);

  const hasOwned = panelsByKey.has('store_owned');
  const hasClasses = panelsByKey.has('classes');
  const cellOrder = (data?.panels ?? [])
    .filter(
      (item) =>
        !(item.key === 'store_backup' && hasOwned) &&
        !(item.key === 'class_load_rate' && hasClasses),
    )
    .map((item) => item.key);

  const cellProps = (key: string, wide = false, testKey?: string) => ({
    className: `rounded-[var(--radius-panel)] border border-border/50 p-3${wide ? ' md:col-span-2' : ''}`,
    'data-testid': `detail-panel-${testKey ?? key}`,
  });

  return (
    <DashboardPanel
      title={t('title')}
      focusMetric={group === 'store' ? 'disk' : undefined}
      className={cn(activeFocus === 'disk' && FOCUS_HIGHLIGHT_CLASS)}
      actions={
        <div className='flex flex-wrap items-center gap-2'>
          {instances.length >= 2 ? (
            <Select
              key='node-select'
              aria-label={t('nodeFilter')}
              data-testid='detail-node-select'
              className='w-[196px]'
              value={effectiveInstance}
              onValueChange={setSelectedInstance}
              options={[
                ...instances.map((inst) => ({value: inst, label: inst})),
                {
                  value: ALL_INSTANCES,
                  label: t('allNodes', {count: instances.length}),
                },
              ]}
            />
          ) : null}
          <SegmentedControl
            key='groups'
            label={t('title')}
            value={group}
            onValueChange={(value) => setGroup(value as DetailGroup)}
            options={DETAIL_GROUPS.map((key) => ({
              value: key,
              label: t(`groups.${key}`),
            }))}
          />
          {resource.refreshing ? (
            <span
              key='refreshing'
              className='ml-1 text-xs text-muted-foreground'
            >
              {t('refreshing')}
            </span>
          ) : null}
        </div>
      }
      testId='home-cluster-detail'
    >

      <SegmentedPanelTransition activeKey={group} order={DETAIL_GROUPS}>
        {data?.partial_errors?.length ? (
          <p
            key='partial-errors'
            className='mb-3 text-xs text-amber-600 dark:text-amber-400'
            role='status'
          >
            {t('partial', {keys: formatPartialErrorKeys(data.partial_errors).map((key) => tHome(`partialBlocks.${key}`)).join(', ')})}
          </p>
        ) : null}

        {eventSummary ? (
        <div
          key='detail-events'
          className='mb-3 flex flex-wrap items-center justify-between gap-x-3 gap-y-1.5 rounded-[calc(var(--radius-panel)-4px)] bg-muted/40 px-3 py-1.5 text-xs'
          data-testid='detail-events'
        >
          <div className='flex min-w-0 flex-1 flex-wrap items-center gap-x-2 gap-y-1'>
            <span className='shrink-0 font-medium text-foreground/85'>
              {t('eventsSummary.title')}
            </span>
            {eventSummary.counts.map(({kind, count}) => (
              <SoftChip
                key={kind}
                tone={eventKindTone(kind)}
                className='shrink-0 px-1.5 py-0 text-[11px] font-medium tabular-nums'
              >
                {t.has(`events.${kind}`) ? t(`events.${kind}`) : kind} {count}
              </SoftChip>
            ))}
            <TruncatedText
              text={t('eventsSummary.latest', {
                time: formatAxis(eventSummary.latest.ts_ms),
                label: eventSummary.latest.label,
              })}
              mono
              className='min-w-0 max-w-full flex-1 text-[11px] text-muted-foreground'
            />
          </div>
          <Popover>
            <PopoverTrigger asChild>
              <button
                type='button'
                data-testid='detail-events-trigger'
                className='group inline-flex shrink-0 items-center gap-1 rounded-md px-1.5 py-0.5 text-[11px] font-medium text-muted-foreground tabular-nums transition-colors hover:bg-muted hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring'
              >
                <span>
                  {t('eventsSummary.viewAll', {
                    count: eventSummary.sorted.length,
                  })}
                </span>
                <ChevronDown className='size-3.5 transition-transform duration-150 group-data-[state=open]:rotate-180' />
              </button>
            </PopoverTrigger>
            <PopoverContent
              align='end'
              sideOffset={6}
              className='arc-compact w-[min(460px,calc(100vw-2rem))] rounded-[var(--radius-popover)] p-0'
              data-testid='detail-events-popover'
            >
              <div className='flex items-center justify-between gap-2 border-b-[0.5px] border-border/80 px-3 py-2 text-xs'>
                <span className='font-medium text-foreground'>
                  {t('eventsSummary.title')}
                </span>
                <span className='font-mono text-[11px] tabular-nums text-muted-foreground'>
                  {t('eventsSummary.total', {
                    count: eventSummary.sorted.length,
                  })}
                </span>
              </div>
              <ul className='max-h-[280px] divide-y-[0.5px] divide-border/70 overflow-y-auto px-3'>
                {eventSummary.sorted.map((event, index) => {
                  const kindText = t.has(`events.${event.kind}`)
                    ? t(`events.${event.kind}`)
                    : event.kind;
                  return (
                    <li
                      key={`${event.ts_ms}-${event.kind}-${index}`}
                      className='flex items-center gap-2 py-2 text-xs'
                    >
                      <span className='shrink-0 font-mono text-[11px] tabular-nums text-muted-foreground'>
                        {formatDateTimeMinuteTz(event.ts_ms)}
                      </span>
                      <SoftChip
                        tone={eventKindTone(event.kind)}
                        className='shrink-0 px-1.5 py-0 text-[10px] font-medium'
                      >
                        {kindText}
                      </SoftChip>
                      <TruncatedText
                        text={event.label}
                        mono
                        className='min-w-0 flex-1 text-[11px] text-foreground'
                      />
                    </li>
                  );
                })}
              </ul>
            </PopoverContent>
          </Popover>
        </div>
      ) : null}

      {isGroupLoading && !data ? (
        <div
          key='cells-loading'
          className='grid gap-3 md:grid-cols-2 xl:grid-cols-3'
        >
          {Array.from({length: 3}).map((_, index) => (
            <div
              key={index}
              className='h-[220px] animate-pulse rounded-xl bg-muted/40'
            />
          ))}
        </div>
      ) : data && data.panels.every((item) => item.series.length === 0) ? (
        <p
          key='cells-empty'
          className='py-10 text-center text-xs text-muted-foreground'
        >
          {t('emptyGroup')}
        </p>
      ) : (
        <div
          key='cells-grid'
          className='grid gap-3 md:grid-cols-2 xl:grid-cols-3'
        >
          {cellOrder.map((key) => {
            const item = panelsByKey.get(key);
            if (!item) {
              return null;
            }
            const title = panelTitle(item);
            const props = cellProps(key);

            if (key === 'deadlocked' || key === 'reject') {
              const rows =
                key === 'deadlocked' ? metricRows.deadlocked : metricRows.reject;
              const suffix = unitSuffix(item.unit, t('units.per_second'));
              return (
                <div key={key} {...props}>
                  <div className='mb-2 flex items-baseline gap-2'>
                    <h4 className='text-xs font-medium'>{title}</h4>
                    <span className='text-[11px] text-muted-foreground'>
                      {t.has(`units.${item.unit}`) ? t(`units.${item.unit}`) : ''}
                    </span>
                  </div>
                  {rows.length === 0 ? (
                    <p
                      key='body'
                      className='py-6 text-center text-xs text-muted-foreground'
                    >
                      {t('emptyPanel')}
                    </p>
                  ) : (
                    <ul
                      key='body'
                      className='divide-y-[0.5px] divide-border/70'
                    >
                      {rows.map((row) => {
                        const buckets = bucketSignalPoints(row.points);
                        const hasAnomaly = row.value > 0 || row.peak > 0;
                        return (
                          <li
                            key={row.instance}
                            className='py-2 first:pt-0.5 last:pb-0'
                          >
                            <div className='flex items-center justify-between gap-2'>
                              <TruncatedText
                                text={row.instance}
                                mono
                                className='min-w-0 text-xs text-muted-foreground'
                              />
                              <span className='flex shrink-0 items-center gap-2'>
                                {row.peak > 0 && row.value === 0 ? (
                                  <span className='text-[11px] tabular-nums text-[var(--danger)]'>
                                    {t('signalPeak', {
                                      value: formatCompactNumber(row.peak),
                                    })}
                                  </span>
                                ) : null}
                                <span
                                  className={cn(
                                    'font-mono text-sm font-semibold tabular-nums',
                                    row.value > 0
                                      ? 'text-[var(--danger)]'
                                      : 'text-foreground',
                                  )}
                                >
                                  {formatCompactNumber(row.value)}
                                </span>
                                <SoftChip
                                  tone={hasAnomaly ? 'rose' : 'emerald'}
                                  className='px-1.5 py-0 text-[10px] font-medium'
                                >
                                  {hasAnomaly
                                    ? t('signalAlert')
                                    : t('signalClear')}
                                </SoftChip>
                              </span>
                            </div>
                            {buckets.length > 0 ? (
                              <StatusBar
                                className='mt-1 space-y-0'
                                label={`${row.instance} ${title}`}
                                statuses={[
                                  {
                                    id: 'ok',
                                    label: t('signalClear'),
                                    color:
                                      'color-mix(in oklab, var(--success) 42%, transparent)',
                                  },
                                  {
                                    id: 'alert',
                                    label: t('signalAlert'),
                                    color: 'var(--danger)',
                                  },
                                ]}
                                data={buckets.map((bucket) => ({
                                  id: bucket.id,
                                  label:
                                    bucket.startTs === bucket.endTs
                                      ? formatDateTimeMinuteTz(bucket.startTs)
                                      : isSameDayInZone(bucket.startTs, bucket.endTs)
                                        ? `${formatDateTimeMinuteTz(bucket.startTs)}–${formatAxisTick(bucket.endTs, 0, {sameDay: true})}`
                                        : `${formatDateTimeMinuteTz(bucket.startTs)}–${formatDateTimeMinuteTz(bucket.endTs)}`,
                                  status: bucket.peak > 0 ? 'alert' : 'ok',
                                  description: `${title}: ${formatCompactNumber(bucket.peak)}${suffix}`,
                                }))}
                              >
                                <StatusBarPlot
                                  barClassName='h-3.5 rounded-[3px]'
                                  showLabels={false}
                                />
                                <StatusBarTooltip />
                              </StatusBar>
                            ) : null}
                          </li>
                        );
                      })}
                    </ul>
                  )}
                </div>
              );
            }

            if (key === 'partitions') {
              return (
                <div key={key} {...props}>
                  <div className='mb-2 flex items-center gap-2'>
                    <h4 className='text-xs font-medium'>{title}</h4>
                    <SoftChip
                      tone='muted'
                      className='px-1.5 py-0 text-[10px] font-medium'
                    >
                      {t('clusterScope')}
                    </SoftChip>
                  </div>
                  <DonutChart
                    key='body'
                    data={partitionDonut}
                    label={title}
                    size={170}
                    legend
                    otherLabel={t('other')}
                    emptyLabel={t('emptyPanel')}
                  />
                </div>
              );
            }

            if (key === 'store_owned') {
              return (
                <div key={key} {...props}>
                  <div className='mb-2 flex items-baseline gap-2'>
                    <h4 className='text-xs font-medium'>
                      {t('panels.store_entries')}
                    </h4>
                  </div>
                  {storeBars.categories.length === 0 ? (
                    <p
                      key='body'
                      className='py-6 text-center text-xs text-muted-foreground'
                    >
                      {t('emptyPanel')}
                    </p>
                  ) : (
                    <BarChart
                      key='body'
                      categories={storeBars.categories}
                      series={[
                        {
                          id: 'owned',
                          name: t('legendOwned'),
                          values: storeBars.ownedValues,
                          color: 'var(--series-1)',
                        },
                        {
                          id: 'backup',
                          name: t('legendBackup'),
                          values: storeBars.backupValues,
                          color: 'var(--series-4)',
                        },
                      ]}
                      orientation='horizontal'
                      layout='grouped'
                      label={title}
                      formatValue={(value) => formatCompactNumber(value)}
                    />
                  )}
                </div>
              );
            }

            if (key === 'fds') {
              return (
                <div key={key} {...props}>
                  <div className='mb-2 flex items-baseline gap-2'>
                    <h4 className='text-xs font-medium'>{title}</h4>
                  </div>
                  {fdRows.length === 0 ? (
                    <p
                      key='body'
                      className='py-6 text-center text-xs text-muted-foreground'
                    >
                      {t('emptyPanel')}
                    </p>
                  ) : (
                    <ul key='body' className='flex flex-col gap-2'>
                      {fdRows.map((row) => (
                        <li
                          key={row.instance}
                          className='grid grid-cols-[minmax(0,8rem)_1fr_auto] items-center gap-2'
                        >
                          <TruncatedText
                            text={row.instance}
                            className='text-[11px] text-muted-foreground'
                          />
                          <Progress
                            value={row.percent}
                            className='h-1.5'
                            indicatorClassName={fdTone(row.percent)}
                            aria-label={`${row.instance} ${title}`}
                          />
                          <span className='font-mono text-[11px]'>
                            {formatCompactNumber(row.open)} /{' '}
                            {formatCompactNumber(row.max)}
                          </span>
                        </li>
                      ))}
                    </ul>
                  )}
                </div>
              );
            }

            const suffix = unitSuffix(item.unit, t('units.per_second'));
            const chart = charts.get(item.key);
            return (
              <div key={key} {...props}>
                <div className='mb-2 flex items-center gap-2'>
                  <h4 className='text-xs font-medium'>{title}</h4>
                  <span className='text-[11px] text-muted-foreground'>
                    {t.has(`units.${item.unit}`) ? t(`units.${item.unit}`) : ''}
                  </span>
                  {key === 'members' ? (
                    <SoftChip
                      tone='muted'
                      className='px-1.5 py-0 text-[10px] font-medium'
                    >
                      {t('clusterScope')}
                    </SoftChip>
                  ) : null}
                </div>
                <LineChart
                  label={title}
                  unit={item.unit === 'bytes' ? '' : suffix}
                  data={chart?.data ?? []}
                  series={chart?.series ?? []}
                  height={170}
                  legendPosition='bottom'
                  maxLegendItems={4}
                  moreLabel={(count) => t('legendMore', {count})}
                  emptySelectionLabel={t('legendEmptySelection')}
                  emptyLabel={t('emptyPanel')}
                  clearLabel={t('legendClear')}
                  resetLabel={t('legendAll')}
                  categoryLabel={t('time')}
                  formatValue={(value) =>
                    item.unit === 'bytes'
                      ? formatBytes(value)
                      : formatCompactNumber(value)
                  }
                />
              </div>
            );
          })}
        </div>
      )}
      </SegmentedPanelTransition>
    </DashboardPanel>
  );
}
