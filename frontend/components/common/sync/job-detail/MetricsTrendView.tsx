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

import {useCallback, useEffect, useMemo, useState, type CSSProperties, type ReactNode} from 'react';
import {useTranslations} from 'next-intl';
import {AnimatedActivityIcon as Activity} from '@/components/icons/animated';
import {BarChart} from '@/components/arc/bar-chart/bar-chart';
import {BrushChart} from '@/components/arc/brush-chart/brush-chart';
import {DonutChart} from '@/components/arc/donut-chart/donut-chart';
import {LineChart} from '@/components/arc/line-chart/line-chart';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {Switch} from '@/components/arc/switch/switch';
import type {DateRange} from '@/components/arc/date-range-picker/date-range-picker';
import {ArcDateRangePicker} from '@/components/common/layout/ArcDateRangePicker';
import {HelpPopover} from '@/components/common/layout';
import {useLocale} from '@/lib/i18n';
import {
  createAxisTickFormatter,
  formatDateTimeMinuteTz,
  formatTimeTz,
} from '@/lib/timezone';
import {cn} from '@/lib/utils';
import {SankeyChart} from '@/components/charts/sankey-chart';
import {type SyncJobInstance, type SyncJobTimeseries} from '@/lib/services/sync';
import {
  buildMetricFlowSankey,
  buildPairedMetricRows,
  formatByteRateCompact,
  formatByteRateParts,
  formatBytesCompact,
  isK8sApplicationJob,
  toObject,
  type MetricUnitMode,
} from '../sync-studio-utils';
import {fetchJobTimeseriesCached} from './metric-timeseries';
import {
  TREND_COLORS,
  brushMinSpan,
  MAX_TREND_WINDOW_MS,
  colorByName,
  colorByTable,
  jobLifetimeWindow,
  latestValue,
  scalePoints,
  toBarChartData,
  toBrushAnnotations,
  toBrushChartData,
  toLineChartData,
  toPipelineShare,
  toVolumePipelineShare,
  type LineChartWindow,
  type NamedSeries,
  type TrendWindow,
} from './metrics-trend-data';
import {engineEventLabelKey} from '../event-copy';

export function matchesSeriesKey(candidate: string, key: string): boolean {
  if (candidate === key) {
    return true;
  }
  if (!candidate.startsWith(key)) {
    return false;
  }
  const next = candidate[key.length];
  return next === ':' || next === '.' || next === '/' || next === '|';
}

const RANGES = ['15m', '1h', '6h', '24h', '7d', '30d', '90d', '1y'] as const;
const LIFETIME = 'lifetime';

type RangeKey = (typeof RANGES)[number];

type TrendSelection =
  | {kind: 'preset'; range: RangeKey}
  | {kind: 'lifetime'}
  | {kind: 'custom'; window: TrendWindow};

const isRunningStatus = (status?: string) => {
  const value = String(status || '').toLowerCase();
  return value === 'running' || value === 'pending' || value.includes('cancel') || value.includes('savepoint');
};

const isTerminalStatus = (status?: string) => {
  const value = String(status || '').trim().toLowerCase();
  return (
    value === 'success' ||
    value === 'finished' ||
    value === 'failed' ||
    value === 'canceled' ||
    value === 'cancelled' ||
    value === 'ended_unknown' ||
    value === 'savepoint_done'
  );
};

const defaultSelection = (job: SyncJobInstance | null): TrendSelection =>
  job && !isRunningStatus(job.status) && jobLifetimeWindow(job, false, Date.now())
    ? {kind: 'lifetime'}
    : {kind: 'preset', range: '1h'};

export function MetricsTrendView({
  job,
  active,
  unit = 'rows',
}: {
  job: SyncJobInstance | null;
  active: boolean;
  unit?: MetricUnitMode;
}) {
  const t = useTranslations('workbenchStudio.jobDetail.metricsView');
  const tEvents = useTranslations('workbenchStudio.jobEvents');
  const isBytes = unit === 'bytes';
  const {locale} = useLocale();
  const intlLocale = locale === 'zh' ? 'zh-CN' : 'en-US';
  const [selection, setSelection] = useState<TrendSelection>(() => defaultSelection(job));
  const [selectionJobId, setSelectionJobId] = useState(job?.id);
  if (selectionJobId !== job?.id) {
    setSelectionJobId(job?.id);
    setSelection(defaultSelection(job));
  }
  const [autoRefresh, setAutoRefresh] = useState(true);
  const [rangeTrimmed, setRangeTrimmed] = useState(false);
  const [data, setData] = useState<SyncJobTimeseries | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [fetchedAt, setFetchedAt] = useState<number | null>(null);

  const chartWindow = useMemo<LineChartWindow | undefined>(() => {
    if (
      !data ||
      !Number.isFinite(data.start_ms) ||
      !Number.isFinite(data.end_ms) ||
      data.end_ms <= data.start_ms
    ) {
      return undefined;
    }
    return {
      startMs: data.start_ms,
      endMs: data.end_ms,
      stepSeconds: data.step_seconds,
    };
  }, [data]);
  const chartDomain = useMemo<[number, number] | undefined>(
    () => (chartWindow ? [chartWindow.startMs, chartWindow.endMs] : undefined),
    [chartWindow],
  );
  const formatTime = useMemo(
    () => createAxisTickFormatter(chartWindow),
    [chartWindow],
  );
  const formatDateTime = useCallback(
    (ts: number) => formatDateTimeMinuteTz(ts),
    [],
  );

  const running = useMemo(() => isRunningStatus(job?.status), [job?.status]);
  const canLifetime = useMemo(() => jobLifetimeWindow(job, running, Date.now()) != null, [job, running]);

  const load = useCallback(async (signal?: AbortSignal) => {
    if (!job?.id) {return;}
    let query: {range?: string; start?: number; end?: number};
    if (selection.kind === 'preset') {
      query = {range: selection.range};
    } else if (selection.kind === 'custom') {
      query = {start: selection.window.start, end: selection.window.end};
    } else {
      const lifetime = jobLifetimeWindow(job, running, Date.now());
      if (!lifetime) {return;}
      query = running ? {start: lifetime.start} : lifetime;
    }
    setLoading(true);
    setError(null);
    try {
      const result = await fetchJobTimeseriesCached(job.id, query);
      if (signal?.aborted) {
        return;
      }
      setData(result);
      setFetchedAt(Date.now());
    } catch (err) {
      if (signal?.aborted) {
        return;
      }
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      if (!signal?.aborted) {
        setLoading(false);
      }
    }
  }, [job, running, selection]);

  useEffect(() => {
    if (!active || !job?.id) {return;}
    const ac = new AbortController();
    void load(ac.signal);
    return () => ac.abort();
  }, [active, job?.id, load]);

  useEffect(() => {
    if (!active || !autoRefresh || !running || !job?.id || selection.kind === 'custom') {return;}
    const timer = window.setInterval(() => {
      void load();
    }, 30_000);
    return () => window.clearInterval(timer);
  }, [active, autoRefresh, running, job?.id, load, selection.kind]);

  const pickerValue = useMemo<DateRange | null>(() => {
    if (selection.kind === 'custom') {
      return {start: new Date(selection.window.start), end: new Date(selection.window.end)};
    }
    if (selection.kind === 'lifetime' && data?.range === 'custom' && data.start_ms > 0 && data.end_ms > data.start_ms) {
      return {start: new Date(data.start_ms), end: new Date(data.end_ms)};
    }
    return null;
  }, [data?.end_ms, data?.range, data?.start_ms, selection]);
  const pickerMinDate = useMemo(() => {
    const lifetime = jobLifetimeWindow(job, running, Date.now());
    return lifetime ? new Date(lifetime.start) : undefined;
  }, [job, running]);
  const handlePickRange = useCallback((picked: DateRange) => {
    const end = picked.end.getTime();
    const start = picked.start.getTime();
    setRangeTrimmed(start < end - MAX_TREND_WINDOW_MS);
    setSelection({kind: 'custom', window: {start: Math.max(start, end - MAX_TREND_WINDOW_MS), end}});
  }, []);
  const segmentValue = selection.kind === 'preset' ? selection.range : selection.kind === 'lifetime' ? LIFETIME : '';

  const seriesByKey = useCallback(
    (key: string) =>
      (data?.series ?? []).filter((item) => matchesSeriesKey(item.key, key)),
    [data?.series],
  );

  const annotationLabel = useCallback(
    (kind: string) => {
      if (t.has(`annotations.${kind}`)) {
        return t(`annotations.${kind}`);
      }
      return tEvents(`eventLabel.${engineEventLabelKey(kind)}`);
    },
    [t, tEvents],
  );

  const charts = useMemo(() => {
    const vertexColors = colorByName(
      [...seriesByKey('busy'), ...seriesByKey('backpressure')].map((item) => item.label || item.key),
    );
    const named = (key: string, name: string, scale = 1): NamedSeries[] =>
      seriesByKey(key).map((item, index) => ({
        key: `${item.key}-${index}`,
        name: item.label || name,
        points: scale === 1 ? item.points : scalePoints(item.points, scale),
        color: vertexColors.get(item.label || item.key),
      }));

    const throughput = toLineChartData(
      isBytes
        ? [
            {key: 'read', name: t('series.read'), points: seriesByKey('bytes_throughput_read')[0]?.points ?? [], color: TREND_COLORS.read},
            {key: 'write', name: t('series.write'), points: seriesByKey('bytes_throughput_write')[0]?.points ?? [], color: TREND_COLORS.write},
          ]
        : [
            {key: 'read', name: t('series.read'), points: seriesByKey('throughput_read')[0]?.points ?? [], color: TREND_COLORS.read},
            {key: 'write', name: t('series.write'), points: seriesByKey('throughput_write')[0]?.points ?? [], color: TREND_COLORS.write},
          ],
      formatDateTime,
      formatTime,
      undefined,
      chartWindow,
    );
    const rows = toLineChartData(
      isBytes
        ? [
            {key: 'read', name: t('series.read'), points: seriesByKey('bytes_read')[0]?.points ?? [], color: TREND_COLORS.read},
            {key: 'write', name: t('series.write'), points: seriesByKey('bytes_write')[0]?.points ?? [], color: TREND_COLORS.write},
          ]
        : [
            {key: 'read', name: t('series.read'), points: seriesByKey('rows_read')[0]?.points ?? [], color: TREND_COLORS.read},
            {key: 'write', name: t('series.write'), points: seriesByKey('rows_write')[0]?.points ?? [], color: TREND_COLORS.write},
            {
              key: 'committed',
              name: t('series.committed'),
              points: seriesByKey('rows_committed')[0]?.points ?? [],
              color: TREND_COLORS.committed,
            },
          ],
      formatDateTime,
      formatTime,
      undefined,
      chartWindow,
    );
    const cdcPoints = seriesByKey('cdc_delay')[0]?.points ?? [];
    const checkpointPoints = seriesByKey('checkpoint_duration')[0]?.points ?? [];
    const tableNames = ['table_throughput_read', 'table_throughput_write', 'table_rows_read', 'table_rows_write']
      .flatMap((key) => seriesByKey(key).map((item) => item.label || item.key));
    const tableColors = colorByTable(tableNames);
    const tableNamed = (key: string, directionLabel: string): NamedSeries[] =>
      seriesByKey(key).map((item) => {
        const raw = item.label || item.key;
        const table = raw === 'other' ? t('otherLabel') : raw;
        return {
          key: `${key}|${raw}`,
          name: `${table}·${directionLabel}`,
          points: item.points,
          color: tableColors.get(raw),
        };
      });
    const tableThroughput = toLineChartData(
      [
        ...tableNamed('table_throughput_read', t('series.read')),
        ...tableNamed('table_throughput_write', t('series.write')),
      ],
      formatDateTime,
      formatTime,
      undefined,
      chartWindow,
    );
    const tableRows = toLineChartData(
      [
        ...tableNamed('table_rows_read', t('series.read')),
        ...tableNamed('table_rows_write', t('series.write')),
      ],
      formatDateTime,
      formatTime,
      undefined,
      chartWindow,
    );
    const busySeries = named('busy', t('charts.busy'), 100);
    const backpressureSeries = named('backpressure', t('charts.backpressure'), 100);
    const busy = toLineChartData(
      busySeries.length > 0 ? busySeries : [{key: 'busy', name: t('charts.busy'), points: []}],
      formatDateTime,
      formatTime,
      undefined,
      chartWindow,
    );
    const backpressure = toLineChartData(
      backpressureSeries.length > 0 ? backpressureSeries : [{key: 'backpressure', name: t('charts.backpressure'), points: []}],
      formatDateTime,
      formatTime,
      undefined,
      chartWindow,
    );
    const pipeline = isBytes
      ? toVolumePipelineShare(
          latestValue(seriesByKey('bytes_read')[0]?.points ?? []),
          latestValue(seriesByKey('bytes_write')[0]?.points ?? []),
          {
            written: t('pipeline.writtenTotal'),
            backlog: t('pipeline.backlog'),
          },
        )
      : toPipelineShare(
          latestValue(seriesByKey('rows_read')[0]?.points ?? []),
          latestValue(seriesByKey('rows_write')[0]?.points ?? []),
          latestValue(seriesByKey('rows_committed')[0]?.points ?? []),
          {
            committed: t('pipeline.committed'),
            written: t('pipeline.written'),
            backlog: t('pipeline.backlog'),
          },
        );
    const barPeriod = checkpointPoints.length >= 2
      ? t('periodSpan', {
        from: formatDateTime(checkpointPoints[0][0]),
        to: formatDateTime(checkpointPoints[checkpointPoints.length - 1][0]),
      })
      : t('periodCurrent');

    return {
      throughput,
      rows,
      tableThroughput,
      tableRows,
      hasTableSeries: tableNames.length > 0,
      cdc: toBrushChartData(cdcPoints),
      cdcMinSpan: brushMinSpan(cdcPoints, data?.step_seconds ?? 0, chartDomain),
      checkpoint: toBarChartData(checkpointPoints, formatDateTime, formatTime),
      barPeriod,
      busy,
      backpressure,
      pipeline,
      annotations: toBrushAnnotations(data?.annotations, annotationLabel),
    };
  }, [annotationLabel, chartDomain, chartWindow, data?.annotations, data?.step_seconds, formatDateTime, formatTime, isBytes, seriesByKey, t]);

  const flowSankey = useMemo(() => {
    const metrics = toObject(job?.result_preview?.metrics);
    const tableColors = colorByTable(
      buildPairedMetricRows(metrics).map((row) => row.sinkTable || row.sinkNode),
    );
    return buildMetricFlowSankey(metrics, {
      unit,
      labels: {
        committed: t('pipeline.committed'),
        written: t('flow.written'),
        pendingCommit: t('flow.pendingCommit'),
        backlog: t('flow.backlog'),
        otherSources: (count) => t('flow.otherSources', {count}),
        otherSink: t('flow.otherSink'),
      },
      colors: {
        table: ({sinkLabel, srcLabel}) =>
          tableColors.get(sinkLabel) ?? tableColors.get(srcLabel) ?? 'var(--muted-foreground)',
        outcome: TREND_COLORS.committed,
        pending: 'var(--info)',
        warning: 'var(--warning)',
      },
      maxLinks: 8,
    });
  }, [job, t, unit]);
  const sankeyLabels = useMemo(
    () => ({
      label: t.raw('sankey.label'),
      tableCaption: t.raw('sankey.tableCaption'),
      flow: t.raw('sankey.flow'),
      value: isBytes ? t.raw('sankey.valueBytes') : t.raw('sankey.value'),
      shareOfSource: t.raw('sankey.shareOfSource'),
      flowRow: t.raw('sankey.flowRow'),
      nodes: t.raw('sankey.nodes'),
      nodeFlows: t.raw('sankey.nodeFlows'),
      tooltipFlows: t.raw('sankey.tooltipFlows'),
      from: t.raw('sankey.from'),
      to: t.raw('sankey.to'),
      more: t.raw('sankey.more'),
      linkShare: t.raw('sankey.linkShare'),
      noFlows: t.raw('sankey.noFlows'),
      empty: t.raw('sankey.empty'),
    }),
    [isBytes, t],
  );

  const formatCount = (value: number) => Math.round(value).toLocaleString(intlLocale);
  const formatRate = (value: number) => value.toLocaleString(intlLocale, {maximumFractionDigits: 1});
  const formatSeconds = (value: number) => `${value.toLocaleString(intlLocale, {maximumFractionDigits: 2})}`;
  const formatBytesValue = (value: number) => formatBytesCompact(value);
  const formatByteRateValue = (value: number) => formatByteRateCompact(value);

  const showK8sAppTerminalHint =
    isK8sApplicationJob(job?.submit_spec) && isTerminalStatus(job?.status);
  const k8sAppTerminalBadge = showK8sAppTerminalHint ? (
    <span
      data-testid='metrics-trend-k8s-app-snapshot-hint'
      className='inline-flex shrink-0 items-center gap-1 rounded-md border border-border/70 bg-muted/50 px-2 py-0.5 text-[11px] font-medium text-muted-foreground'
    >
      <span>{t('k8sAppPreExitSnapshotBadge')}</span>
      <HelpPopover
        side='bottom'
        align='end'
        content={t('k8sAppTerminalSnapshotHint')}
        label={t('k8sAppPreExitSnapshotBadge')}
        data-testid='metrics-trend-k8s-app-snapshot-help'
      />
    </span>
  ) : null;

  const flowSection = flowSankey.totalLinks >= 2 ? (
    <TrendSection
      title={t('charts.flow')}
      unit={isBytes ? t('unit.bytes') : t('unit.rows')}
      className='md:col-span-2'
      badge={loading || !data || data.source === 'none' || data.reason === 'observability_disabled' || data.reason === 'prometheus_unavailable' ? k8sAppTerminalBadge : null}
    >
      <SankeyChart
        nodes={flowSankey.nodes}
        links={flowSankey.links}
        label={t('charts.flow')}
        formatValue={isBytes ? formatBytesValue : formatCount}
        labels={sankeyLabels}
      />
    </TrendSection>
  ) : null;

  if (!job) {
    return <div className='flex h-40 items-center justify-center text-sm text-muted-foreground'>{t('noJob')}</div>;
  }

  if (loading && !data) {
    return (
      <div className='flex flex-col gap-4'>
        <div className='flex h-40 items-center justify-center text-sm text-muted-foreground'>{t('loading')}</div>
        {flowSection}
      </div>
    );
  }

  if (!loading && data && (data.source === 'none' || data.reason === 'observability_disabled' || data.reason === 'prometheus_unavailable')) {
    const disabled = data.reason === 'observability_disabled';
    return (
      <div className='flex flex-col gap-4'>
        <div className='flex min-h-[420px] items-center justify-center rounded-lg border border-border'>
          <div className='max-w-md px-6 text-center'>
            <div className='mx-auto mb-3 flex h-11 w-11 items-center justify-center rounded-lg bg-muted text-muted-foreground'>
              <Activity className='h-5 w-5' />
            </div>
            <div className='text-[15px] font-medium'>{disabled ? t('emptyTitle') : t('unavailableTitle')}</div>
            <p className='mt-2 text-[12.5px] leading-relaxed text-muted-foreground'>{disabled ? t('emptyBody') : t('unavailableBody')}</p>
            <p className='mt-5 border-t border-border pt-3 text-xs text-muted-foreground'>{t('emptySnapshotHint')}</p>
            {!flowSection && k8sAppTerminalBadge ? (
              <div className='mt-2 flex justify-center'>{k8sAppTerminalBadge}</div>
            ) : null}
          </div>
        </div>
        {flowSection}
      </div>
    );
  }

  const engineObs = Boolean(data?.engine_observability_enabled);

  return (
    <div className='flex flex-col gap-4 pb-2'>
      <div className='flex flex-wrap items-center gap-3'>
        <div className='max-w-full overflow-x-auto'>
          <SegmentedControl
            label={t('range')}
            value={segmentValue}
            onValueChange={(value) => {
              setRangeTrimmed(false);
              setSelection(value === LIFETIME ? {kind: 'lifetime'} : {kind: 'preset', range: value as RangeKey});
            }}
            options={[
              ...RANGES.map((item) => ({value: item, label: item})),
              ...(canLifetime ? [{value: LIFETIME, label: t('rangeLifetime')}] : []),
            ]}
          />
        </div>
        <ArcDateRangePicker
          value={pickerValue}
          onChange={handlePickRange}
          label={t('customRange')}
          placeholder={t('customRange')}
          minDate={pickerMinDate}
          withTime
        />
        {rangeTrimmed ? (
          <span className='text-xs text-warning'>{t('rangeTrimmed')}</span>
        ) : null}
        <Switch
          checked={autoRefresh}
          onCheckedChange={setAutoRefresh}
          label={t('autoRefresh')}
        />
        <span className='text-xs text-muted-foreground'>
          {fetchedAt ? t('lastRefresh', {time: formatTimeTz(fetchedAt)}) : null}
          {loading ? ` · ${t('loading')}` : null}
        </span>
        <div className='ml-auto flex items-center gap-2 text-xs'>
          {k8sAppTerminalBadge}
          <span className='text-muted-foreground'>{t('source')}</span>
          <span className='inline-flex items-center gap-1.5 rounded border border-border px-2 py-0.5'>
            <span className='h-1.5 w-1.5 rounded-full bg-emerald-500' />
            {t('sourceBuiltin')}
          </span>
          {data?.step_seconds ? (
            <span className='font-mono text-[11px] text-muted-foreground'>step {data.step_seconds}s</span>
          ) : null}
        </div>
      </div>

      {error ? <div className='rounded-md border border-destructive/40 bg-destructive/5 px-3 py-2 text-xs text-destructive'>{error}</div> : null}

      <HeroStrip job={job} data={data} unit={unit} t={t} />

      <div className='grid gap-4 md:grid-cols-2'>
        <TrendSection title={t('charts.throughput')} unit={isBytes ? t('unit.bytesPerSec') : t('unit.rowsPerSec')}>
          <LineChart
            label={t('charts.throughput')}
            unit={isBytes ? undefined : t('unit.rowsPerSec')}
            data={charts.throughput.data}
            series={charts.throughput.series}
            height={200}
            loading={loading}
            emptyLabel={t('emptyChart')}
            clearLabel={t('legendClear')}
            resetLabel={t('legendAll')}
            categoryLabel={t('categoryTime')}
            formatValue={isBytes ? formatByteRateValue : formatRate}
            formatTick={isBytes ? formatByteRateValue : undefined}
          />
        </TrendSection>
        <TrendSection
          title={isBytes ? t('charts.volume') : t('charts.rows')}
          unit={isBytes ? t('unit.bytes') : t('unit.rows')}
        >
          <LineChart
            label={isBytes ? t('charts.volume') : t('charts.rows')}
            unit={isBytes ? undefined : t('unit.rows')}
            data={charts.rows.data}
            series={charts.rows.series}
            height={200}
            loading={loading}
            emptyLabel={t('emptyChart')}
            clearLabel={t('legendClear')}
            resetLabel={t('legendAll')}
            categoryLabel={t('categoryTime')}
            formatValue={isBytes ? formatBytesValue : formatCount}
            formatTick={isBytes ? formatBytesValue : undefined}
          />
        </TrendSection>
        {flowSection}
        {charts.hasTableSeries ? (
          <TrendSection title={t('charts.tableThroughput')} unit={t('unit.rowsPerSec')}>
            <LineChart
              label={t('charts.tableThroughput')}
              unit={t('unit.rowsPerSec')}
              data={charts.tableThroughput.data}
              series={charts.tableThroughput.series}
              height={200}
              loading={loading}
              emptyLabel={t('emptyChart')}
              clearLabel={t('legendClear')}
              resetLabel={t('legendAll')}
              categoryLabel={t('categoryTime')}
              formatValue={formatRate}
            />
          </TrendSection>
        ) : null}
        {charts.hasTableSeries ? (
          <TrendSection title={t('charts.tableRows')} unit={t('unit.rows')}>
            <LineChart
              label={t('charts.tableRows')}
              unit={t('unit.rows')}
              data={charts.tableRows.data}
              series={charts.tableRows.series}
              height={200}
              loading={loading}
              emptyLabel={t('emptyChart')}
              clearLabel={t('legendClear')}
              resetLabel={t('legendAll')}
              categoryLabel={t('categoryTime')}
              formatValue={formatCount}
            />
          </TrendSection>
        ) : null}
        <TrendSection title={t('charts.cdc')} unit={t('unit.seconds')} className='md:col-span-2'>
          <BrushChart
            data={charts.cdc}
            domain={chartDomain}
            stepMs={data?.step_seconds ? data.step_seconds * 1000 : undefined}
            label={t('charts.cdc')}
            unit={t('unit.seconds')}
            height={220}
            overviewHeight={48}
            minSpan={charts.cdcMinSpan}
            annotations={charts.annotations}
            formatDate={(date) => formatDateTime(date.getTime())}
            formatValue={formatSeconds}
            emptyLabel={t('emptyChart')}
          />
        </TrendSection>
        <TrendSection
          title={t('charts.checkpoint')}
          unit={t('unit.seconds')}
          style={{'--accent': TREND_COLORS.checkpoint} as CSSProperties}
        >
          <BarChart
            data={charts.checkpoint}
            label={t('charts.checkpoint')}
            period={charts.barPeriod}
            unit={t('unit.seconds')}
            averageLabel={t('averageLabel')}
            valueLabel={t('valueLabel')}
            categoryLabel={t('categoryTime')}
            formatValue={formatSeconds}
          />
        </TrendSection>
        <TrendSection
          title={isBytes ? t('pipeline.volumeLabel') : t('pipeline.label')}
          unit={isBytes ? t('unit.bytes') : t('unit.rows')}
        >
          <DonutChart
            label={isBytes ? t('pipeline.volumeLabel') : t('pipeline.label')}
            unit={isBytes ? undefined : t('unit.rows')}
            data={charts.pipeline}
            totalLabel={t('totalLabel')}
            emptyLabel={t('emptyChart')}
            otherLabel={t('otherLabel')}
            formatValue={isBytes ? formatBytesValue : formatCount}
            size={196}
          />
        </TrendSection>
        <TrendSection title={t('charts.busy')} unit='%'>
          {engineObs ? (
            <LineChart
              label={t('charts.busy')}
              unit='%'
              data={charts.busy.data}
              series={charts.busy.series}
              height={200}
              loading={loading}
              emptyLabel={t('emptyChart')}
              clearLabel={t('legendClear')}
              resetLabel={t('legendAll')}
              categoryLabel={t('categoryTime')}
              formatValue={(value) => `${value.toFixed(1)}%`}
            />
          ) : (
            <EngineObsEmpty t={t} />
          )}
        </TrendSection>
        <TrendSection title={t('charts.backpressure')} unit='%'>
          {engineObs ? (
            <LineChart
              label={t('charts.backpressure')}
              unit='%'
              data={charts.backpressure.data}
              series={charts.backpressure.series}
              height={200}
              loading={loading}
              emptyLabel={t('emptyChart')}
              clearLabel={t('legendClear')}
              resetLabel={t('legendAll')}
              categoryLabel={t('categoryTime')}
              formatValue={(value) => `${value.toFixed(1)}%`}
            />
          ) : (
            <EngineObsEmpty t={t} />
          )}
        </TrendSection>
      </div>
    </div>
  );
}

function EngineObsEmpty({t}: {t: ReturnType<typeof useTranslations>}) {
  return (
    <div className='flex h-[200px] flex-col items-center justify-center gap-1 rounded-md border border-dashed border-border text-muted-foreground'>
      <div className='text-[12.5px] text-foreground'>{t('engineObsEmptyTitle')}</div>
      <div className='text-[11.5px]'>{t('engineObsEmptyBody')}</div>
    </div>
  );
}

export function TrendSection({
  title,
  unit,
  badge,
  className,
  style,
  children,
}: {
  title: string;
  unit?: string;
  badge?: ReactNode;
  className?: string;
  style?: CSSProperties;
  children: ReactNode;
}) {
  return (
    <section className={cn('min-w-0 rounded-lg border border-border p-3', className)} style={style} aria-label={title}>
      <div className='mb-2 flex min-h-6 items-center gap-2'>
        <h3 className='text-[13px] font-medium'>{title}</h3>
        {unit ? <span className='text-[11.5px] text-muted-foreground'>{unit}</span> : null}
        {badge ? <div className='ml-auto flex items-center'>{badge}</div> : null}
      </div>
      {children}
    </section>
  );
}

function HeroStrip({
  job,
  data,
  unit = 'rows',
  t,
}: {
  job: SyncJobInstance;
  data: SyncJobTimeseries | null;
  unit?: MetricUnitMode;
  t: ReturnType<typeof useTranslations>;
}) {
  const metrics = (job.result_preview?.metrics || {}) as Record<string, unknown>;
  const isBytes = unit === 'bytes';
  const numericMetric = (key: string) => {
    const raw = metrics[key];
    if (typeof raw !== 'number' && (typeof raw !== 'string' || !raw.trim())) {
      return null;
    }
    const value = Number(raw);
    return Number.isFinite(value) && value >= 0 ? value : null;
  };
  const readQps = numericMetric('SourceReceivedQPS');
  const writeQps = numericMetric('SinkWriteQPS');
  const readBps = numericMetric('SourceReceivedBytesPerSeconds');
  const writeBps = numericMetric('SinkWriteBytesPerSeconds');
  const lag = isBytes
    ? readBps !== null && writeBps !== null
      ? Math.max(0, readBps - writeBps)
      : null
    : readQps !== null && writeQps !== null
      ? Math.max(0, readQps - writeQps)
      : null;
  const cdc = job.cdc_delay?.latest_ms != null ? job.cdc_delay.latest_ms / 1000 : null;
  const readParts = readBps === null ? {value: '-', unit: ''} : formatByteRateParts(readBps);
  const writeParts = writeBps === null ? {value: '-', unit: ''} : formatByteRateParts(writeBps);
  const lagParts = lag === null ? {value: '-', unit: ''} : formatByteRateParts(lag);
  const items: {k: string; v: string; u: string; color?: string}[] = isBytes
    ? [
        {k: t('hero.readBps'), v: readParts.value, u: readParts.unit, color: TREND_COLORS.read},
        {k: t('hero.writeBps'), v: writeParts.value, u: writeParts.unit, color: TREND_COLORS.write},
        {k: t('hero.lag'), v: lagParts.value, u: lagParts.unit},
        {k: t('hero.cdc'), v: cdc == null ? '-' : cdc.toFixed(1), u: 's'},
        {k: t('hero.checkpoint'), v: '-', u: 's'},
      ]
    : [
        {k: t('hero.readQps'), v: fmtNum(readQps), u: t('unit.rowsPerSec'), color: TREND_COLORS.read},
        {k: t('hero.writeQps'), v: fmtNum(writeQps), u: t('unit.rowsPerSec'), color: TREND_COLORS.write},
        {k: t('hero.lag'), v: fmtNum(lag), u: t('unit.rowsPerSec')},
        {k: t('hero.cdc'), v: cdc == null ? '-' : cdc.toFixed(1), u: 's'},
        {k: t('hero.checkpoint'), v: '-', u: 's'},
      ];
  return (
    <div className='grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-5'>
      {items.map((item) => (
        <div key={item.k} className='min-w-0 rounded-lg border border-border px-3.5 py-3'>
          <div className='flex items-center gap-1.5 text-xs text-muted-foreground'>
            {item.color ? (
              <span aria-hidden className='h-[2.5px] w-2.5 shrink-0 rounded-full' style={{background: item.color}} />
            ) : null}
            {item.k}
          </div>
          <div className='mt-1 font-mono text-[26px] font-medium leading-none tracking-tight tabular-nums'>
            {item.v}
            {item.v !== '-' && item.u ? (
              <small className='ml-1 text-xs font-normal text-muted-foreground'>{item.u}</small>
            ) : null}
          </div>
          {data?.source === 'prometheus' ? (
            <div className='mt-1 text-[11.5px] text-muted-foreground'>{t('heroFromSnapshot')}</div>
          ) : null}
        </div>
      ))}
    </div>
  );
}

function fmtNum(n: number | null) {
  if (n === null || !Number.isFinite(n)) {return '-';}
  return Math.round(n).toLocaleString();
}
