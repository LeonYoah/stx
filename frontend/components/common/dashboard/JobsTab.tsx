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

import {type CSSProperties, useMemo, useState} from 'react';
import {useFormatter, useLocale, useTranslations} from 'next-intl';
import {BarChart as ArcBarChart} from '@/components/arc/bar-chart/bar-chart';
import {BrushChart} from '@/components/arc/brush-chart/brush-chart';
import {EmptyState} from '@/components/arc/empty-state/empty-state';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {environmentFilterToParam} from '@/components/common/cluster/ClusterEnvironment';
import {BarChart} from '@/components/charts/bar-chart';
import {LocaleProvider} from '@/components/charts/beui-i18n';
import {HeatCalendar} from '@/components/charts/heat-calendar';
import {SankeyChart} from '@/components/charts/sankey-chart';
import {
  StudioTable,
  StudioTableBody,
  StudioTableCell,
  StudioTableColumn,
  StudioTableContent,
  StudioTableHeader,
  StudioTableRow,
  StudioTableScroll,
} from '@/components/common/sync/StudioDataTable';
import {
  brushMinSpan,
  toBrushChartData,
} from '@/components/common/sync/job-detail/metrics-trend-data';
import {
  HomeService,
  type HomeJobDashboard,
  type HomeJobRank,
  type HomeVolume,
} from '@/lib/services/dashboard';
import {formatDateTimeMinuteTz, formatDateTz} from '@/lib/timezone';
import {
  formatBytes,
  formatCompactNumber,
  SERIES_PALETTE,
  summarizeRate,
} from './dashboard-format';
import {DashboardPanel} from './DashboardPanel';
import {formatPartialErrorKeys} from './dashboard-copy';
import {
  THROUGHPUT_COLOR,
  THROUGHPUT_KEYS,
  ThroughputTabs,
  type ThroughputKey,
} from './ThroughputTabs';
import {TrendEmptyState} from './TrendEmptyState';
import {dashboardAnnotationLabelKey} from '@/components/common/sync/event-copy';
import type {DashboardQuery} from './use-dashboard-query';
import {usePolledResource} from './use-polled-resource';

const JOBS_POLL_MS = 30_000;

const VOLUME_METRICS = [
  'write_rows',
  'read_rows',
  'write_bytes',
  'read_bytes',
] as const;
type VolumeMetricKey = (typeof VOLUME_METRICS)[number];
const VOLUME_SPLITS = ['none', 'cluster', 'task'] as const;
type VolumeSplit = (typeof VOLUME_SPLITS)[number];

const VOLUME_COLORS = SERIES_PALETTE;

const formatDay = (date: Date) =>
  `${String(date.getMonth() + 1).padStart(2, '0')}/${String(date.getDate()).padStart(2, '0')}`;

export function JobsTab({query}: {query: DashboardQuery}) {
  const t = useTranslations('dashboard.home.jobsTab');
  const tHome = useTranslations('dashboard.home');
  const tEvents = useTranslations('workbenchStudio.jobEvents');
  const format = useFormatter();
  const locale = useLocale();
  const [metric, setMetric] = useState<ThroughputKey>('write');
  const [calendarMode, setCalendarMode] = useState<'runs' | 'failed'>('runs');
  const [volumeMetric, setVolumeMetric] = useState<VolumeMetricKey>('write_rows');
  const [volumeSplit, setVolumeSplit] = useState<VolumeSplit>('none');
  const envParam = environmentFilterToParam(query.environment);
  const resource = usePolledResource<HomeJobDashboard>(
    JSON.stringify([
      'jobs',
      envParam ?? 'all',
      query.clusterId ?? 'all',
      query.range,
      query.start,
      query.end,
    ]),
    () =>
      HomeService.getJobs({
        cluster_id: query.clusterId,
        environment: envParam,
        ...(query.start && query.end
          ? {start: query.start, end: query.end}
          : {range: query.range}),
      }),
    query.start ? 0 : JOBS_POLL_MS,
  );
  const data = resource.data;
  const hasMetrics = data?.source === 'prometheus';
  const formatThroughputValue = (key: ThroughputKey, value: number) => {
    if (!Number.isFinite(value) || value < 0) {
      return {text: '-', unit: ''};
    }
    if (key.endsWith('bytes')) {
      if (value > 0 && value < 1) {
        return {text: '<1', unit: t('throughput.bytesPerSec', {unit: 'B'})};
      }
      const text = formatBytes(value);
      const index = text.lastIndexOf(' ');
      return index === -1
        ? {text, unit: ''}
        : {
            text: text.slice(0, index),
            unit: t('throughput.bytesPerSec', {unit: text.slice(index + 1)}),
          };
    }
    if (value > 0 && value < 0.1) {
      return {text: '<0.1', unit: t('throughput.rowsPerSec')};
    }
    return {text: formatCompactNumber(value), unit: t('throughput.rowsPerSec')};
  };
  const formatThroughputRate = (key: ThroughputKey, value: number) => {
    const parts = formatThroughputValue(key, value);
    return parts.unit ? `${parts.text} ${parts.unit}` : parts.text;
  };
  const formatWriteRate = (value: number) => formatThroughputRate('write', value);

  const volume = usePolledResource<HomeVolume>(
    JSON.stringify([
      'volume',
      envParam ?? 'all',
      query.clusterId ?? 'all',
      query.range,
      query.start,
      query.end,
      volumeSplit,
    ]),
    () =>
      HomeService.getVolume({
        cluster_id: query.clusterId,
        environment: envParam,
        granularity: 'auto',
        split: volumeSplit,
        ...(query.start && query.end
          ? {start: query.start, end: query.end}
          : {range: query.range}),
      }),
    query.start ? 0 : JOBS_POLL_MS,
  );
  const volumeData = volume.data;
  const volumeIsBytes = volumeMetric.endsWith('bytes');
  const formatVolume = (value: number) =>
    volumeIsBytes ? formatBytes(value) : formatCompactNumber(value);
  const volumeChart = useMemo(() => {
    const buckets = volumeData?.buckets ?? [];
    const rows = (volumeData?.series ?? []).filter(
      (item) => item.metric === volumeMetric,
    );
    const granularity = volumeData?.granularity;
    const subDay =
      granularity === 'quarter_hour' || granularity === 'hour';
    const sameDay =
      subDay &&
      buckets.length > 0 &&
      buckets.every(
        (bucket) => bucket.label.slice(0, 10) === buckets[0].label.slice(0, 10),
      );
    return {
      categories: buckets.map((bucket) => {
        let label: string;
        if (granularity === 'month') {
          label = bucket.label;
        } else if (granularity === 'week') {
          const monday = new Date(`${bucket.label}T00:00:00`);
          const sunday = new Date(monday.getTime() + 6 * 24 * 60 * 60 * 1000);
          label = `${formatDay(monday)}–${formatDay(sunday)}`;
        } else if (granularity === 'day') {
          label = bucket.label.slice(5);
        } else {
          label = sameDay ? bucket.label.slice(11) : bucket.label.slice(5);
        }
        return label;
      }),
      series: rows.map((row, index) => ({
        id: row.group_id,
        name:
          volumeSplit === 'none'
            ? t('volume.all')
            : (volumeData?.groups?.[row.group_id] ?? (row.group_id === '0' ? t('volume.externalJobs') : `#${row.group_id}`)),
        color: VOLUME_COLORS[index % VOLUME_COLORS.length],
        values: row.totals.map((value, i) => (buckets[i]?.no_data ? NaN : value)),
      })),
    };
  }, [volumeData, volumeMetric, volumeSplit, t]);

  const throughputDomain = useMemo<[number, number] | undefined>(() => {
    if (
      !data ||
      !Number.isFinite(data.start_ms) ||
      !Number.isFinite(data.end_ms) ||
      data.end_ms <= data.start_ms
    ) {
      return undefined;
    }
    return [data.start_ms, data.end_ms];
  }, [data]);
  const throughput = useMemo(() => {
    const points =
      data?.throughput.find((item) => item.key === metric)?.points ?? [];
    return {
      data: toBrushChartData(points),
      minSpan: brushMinSpan(points, data?.step_seconds ?? 0, throughputDomain),
    };
  }, [data, metric, throughputDomain]);
  const throughputTabs = useMemo(
    () =>
      THROUGHPUT_KEYS.map((key) => ({
        key,
        label: t(`throughput.${key}`),
        summary: summarizeRate(
          data?.throughput.find((item) => item.key === key)?.points ?? [],
        ),
        color: THROUGHPUT_COLOR[key],
      })),
    [data, t],
  );
  const annotations = useMemo(
    () =>
      (data?.annotations ?? []).map((item) => ({
        date: item.ts_ms,
        label: tEvents(`eventLabel.${dashboardAnnotationLabelKey(item.kind, item.title)}`),
        description: tEvents(`eventLabel.${dashboardAnnotationLabelKey(item.kind, item.title)}`),
      })),
    [data, tEvents],
  );

  const bars = (items: HomeJobRank[], name: string, color: string) => ({
    categories: items.map((item) => item.name),
    series: [
      {id: 'value', name, color, values: items.map((item) => item.value)},
    ],
  });

  const flow = useMemo(() => {
    const links = data?.flow ?? [];
    const label = (name: string) => (name === '?' ? t('flow.unknown') : name);
    const nodes = new Map<string, {id: string; label: string}>();
    for (const link of links) {
      nodes.set(`src:${link.source}`, {
        id: `src:${link.source}`,
        label: label(link.source),
      });
      nodes.set(`sink:${link.sink}`, {
        id: `sink:${link.sink}`,
        label: label(link.sink),
      });
    }
    return {
      nodes: Array.from(nodes.values()),
      links: links.map((link) => ({
        source: `src:${link.source}`,
        target: `sink:${link.sink}`,
        value: link.value,
      })),
    };
  }, [data, t]);

  const calendar = data?.calendar;
  const calendarEnd = useMemo(() => {
    if (!calendar?.end_date) {
      return undefined;
    }
    const [y, m, d] = calendar.end_date.split('-').map(Number);
    return new Date(Date.UTC(y, m - 1, d));
  }, [calendar?.end_date]);

  const checkpointData = (data?.checkpoints ?? []).map((item) => ({
    key: String(item.job_id),
    label: item.failures
      ? t('checkpoint.failures', {name: item.name, count: item.failures})
      : item.name,
    axisLabel: item.name,
    value: item.max_seconds ?? item.value,
  }));

  const empty = (height: string) => (
    <div className={`${height} flex items-center justify-center`}>
      <EmptyState title={t('empty')} description='' />
    </div>
  );

  if (resource.loading && !data) {
    return (
      <div
        className='grid gap-3 lg:grid-cols-2'
        data-testid='home-jobs-loading'
      >
        <div className='h-[424px] animate-pulse rounded-xl bg-muted/40 lg:col-span-2' />
        <div className='h-[300px] animate-pulse rounded-xl bg-muted/40' />
        <div className='h-[300px] animate-pulse rounded-xl bg-muted/40' />
      </div>
    );
  }

  const calendarBlock = calendar ? (
    <DashboardPanel
      title={t('calendar.title')}
      hint={t('calendar.hint', {weeks: calendar.weeks})}
      actions={
        <SegmentedControl
          label={t('calendar.modeLabel')}
          value={calendarMode}
          onValueChange={(value) => setCalendarMode(value as 'runs' | 'failed')}
          options={[
            {value: 'runs', label: t('calendar.runs')},
            {value: 'failed', label: t('calendar.failed')},
          ]}
        />
      }
      testId='home-calendar'
    >
      <div className='overflow-x-auto'>
        <LocaleProvider locale={locale === 'zh' ? 'zh-CN' : 'en-US'}>
          <HeatCalendar
            weeks={calendar.weeks}
            values={calendarMode === 'runs' ? calendar.runs : calendar.failed}
            endDate={calendarEnd}
            color={
              calendarMode === 'runs' ? 'var(--series-1)' : 'var(--danger)'
            }
            unit={
              calendarMode === 'runs'
                ? t('calendar.unitRuns')
                : t('calendar.unitFailed')
            }
            labels={{
              cell: t.raw('calendar.cell'),
              cellUndated: t.raw('calendar.cellUndated'),
              range: t.raw('calendar.range'),
              days: t.raw('calendar.days'),
              less: t('calendar.less'),
              more: t('calendar.more'),
              level: t.raw('calendar.level'),
            }}
          />
        </LocaleProvider>
      </div>
    </DashboardPanel>
  ) : null;

  return (
    <div className='flex flex-col gap-3' data-testid='home-jobs-tab'>
      {data?.partial_errors?.length ? (
        <p className='text-xs text-amber-600 dark:text-amber-400' role='status'>
          {t('partial', {keys: formatPartialErrorKeys(data.partial_errors).map((key) => tHome(`partialBlocks.${key}`)).join(', ')})}
        </p>
      ) : null}
      {!hasMetrics ? (
        <>
          <TrendEmptyState
            reason={data?.reason}
            description={t('noPromDesc')}
            unavailableDescription={t('unavailableDesc')}
          />
          {calendarBlock}
        </>
      ) : (
        <>
          <DashboardPanel
            variant='primary'
            flush
            testId='home-throughput'
          >
            <ThroughputTabs
              items={throughputTabs}
              value={metric}
              onValueChange={setMetric}
              label={t('throughput.metricLabel')}
              panelId='home-throughput-panel'
              formatValue={formatThroughputValue}
              peakLabel={(v) => t('throughput.peak', {value: v})}
              valueHint={t('throughput.avgHint')}
            />
            <div
              id='home-throughput-panel'
              role='tabpanel'
              className='p-4'
            >
              <p className='mb-2 text-xs text-muted-foreground'>
                {t('throughput.title')} · {t('throughput.hint')}
              </p>
              <div
                style={
                  metric === 'write' || metric === 'write_bytes'
                    ? ({'--series-1': 'var(--series-2)'} as CSSProperties)
                    : undefined
                }
              >
                <BrushChart
                  data={throughput.data}
                  domain={throughputDomain}
                  stepMs={data?.step_seconds ? data.step_seconds * 1000 : undefined}
                  label={t(`throughput.${metric}`)}
                  height={240}
                  overviewHeight={48}
                  minSpan={throughput.minSpan}
                  annotations={annotations}
                  formatDate={(date) => formatDateTimeMinuteTz(date.getTime())}
                  formatValue={(value) => formatThroughputRate(metric, value)}
                  emptyLabel={t('empty')}
                />
              </div>
            </div>
          </DashboardPanel>

          <DashboardPanel
            title={t('volume.title')}
            hint={
              volumeData?.oldest_sample_ms &&
              volumeData.oldest_sample_ms > volumeData.start_ms
                ? t('volume.since', {
                    date: formatDateTz(volumeData.oldest_sample_ms),
                  })
                : undefined
            }
            actions={
              <div className='flex flex-wrap items-center gap-2'>
                <SegmentedControl
                  label={t('volume.metricLabel')}
                  value={volumeMetric}
                  onValueChange={(value) =>
                    setVolumeMetric(value as VolumeMetricKey)
                  }
                  options={VOLUME_METRICS.map((key) => ({
                    value: key,
                    label: t(`volume.metrics.${key}`),
                  }))}
                />
                <SegmentedControl
                  label={t('volume.splitLabel')}
                  value={volumeSplit}
                  onValueChange={(value) => setVolumeSplit(value as VolumeSplit)}
                  options={VOLUME_SPLITS.map((key) => ({
                    value: key,
                    label: t(`volume.splits.${key}`),
                  }))}
                />
              </div>
            }
            empty={
              volumeData != null &&
              volumeSplit === 'none' &&
              (volumeData.series ?? []).length === 0
            }
            emptyLabel={t('empty')}
            testId='home-volume'
          >
            {volume.loading && !volumeData ? (
              <div className='h-[240px] animate-pulse rounded-lg bg-muted/40' />
            ) : volumeChart.series.length === 0 ? (
              empty('h-[240px]')
            ) : (
              <>
                <BarChart
                  categories={volumeChart.categories}
                  series={volumeChart.series}
                  layout={volumeSplit === 'none' ? 'grouped' : 'stacked'}
                  label={t('volume.title')}
                  formatValue={formatVolume}
                />
              </>
            )}
          </DashboardPanel>

          <div className='grid gap-3 lg:grid-cols-2'>
            <DashboardPanel
              title={t('topWrite.title')}
              hint={t('topWrite.hint')}
              empty={data.top_write.length === 0}
              emptyLabel={t('empty')}
              testId='home-top-write'
            >
              <BarChart
                {...bars(
                  data.top_write,
                  t('topWrite.series'),
                  'var(--series-2)',
                )}
                orientation='horizontal'
                label={t('topWrite.title')}
                formatValue={formatWriteRate}
                formatTick={formatWriteRate}
                labelWidth={132}
              />
            </DashboardPanel>
            <DashboardPanel
              title={t('topCdc.title')}
              hint={t('topCdc.hint')}
              empty={data.top_cdc.length === 0}
              emptyLabel={t('empty')}
              testId='home-top-cdc'
            >
              <BarChart
                {...bars(data.top_cdc, t('topCdc.series'), 'var(--warning)')}
                orientation='horizontal'
                label={t('topCdc.title')}
                formatValue={(value) =>
                  `${format.number(value, {maximumFractionDigits: 1})}s`
                }
              />
            </DashboardPanel>
            <DashboardPanel
              title={t('flow.title')}
              hint={t('flow.hint')}
              empty={flow.links.length === 0}
              emptyLabel={t('empty')}
              testId='home-flow'
            >
              <SankeyChart
                nodes={flow.nodes}
                links={flow.links}
                label={t('flow.title')}
                formatValue={(value) => formatCompactNumber(value)}
              />
            </DashboardPanel>
            {calendarBlock}
            <DashboardPanel
              title={t('checkpoint.title')}
              hint={t('checkpoint.hint')}
              empty={checkpointData.length === 0}
              emptyLabel={t('empty')}
              testId='home-checkpoints'
              style={{'--accent': 'var(--series-3)'} as CSSProperties}
            >
              <ArcBarChart
                data={checkpointData}
                label={t('checkpoint.title')}
                period={t('checkpoint.period')}
                unit={t('checkpoint.unit')}
                height={220}
                showAverage={false}
                averageLabel={t('checkpoint.average')}
                valueLabel={t('checkpoint.value')}
                categoryLabel={t('checkpoint.category')}
                formatValue={(value) =>
                  format.number(value, {maximumFractionDigits: 2})
                }
              />
            </DashboardPanel>
            <DashboardPanel
              title={t('hotspots.title')}
              hint={t('hotspots.hint')}
              empty={data.hotspots.length === 0}
              emptyLabel={t('empty')}
              flush
              className='overflow-hidden'
              testId='home-hotspots'
            >
              <StudioTable label={t('hotspots.title')}>
                <StudioTableScroll>
                  <StudioTableContent>
                    <StudioTableHeader>
                      <StudioTableColumn>{t('hotspots.job')}</StudioTableColumn>
                      <StudioTableColumn>
                        {t('hotspots.vertex')}
                      </StudioTableColumn>
                      <StudioTableColumn style={{minWidth: 0}}>
                        {t('hotspots.kind')}
                      </StudioTableColumn>
                      <StudioTableColumn align='end' style={{minWidth: 0}}>
                        {t('hotspots.value')}
                      </StudioTableColumn>
                    </StudioTableHeader>
                    <StudioTableBody>
                      {data.hotspots.map((item) => (
                        <StudioTableRow
                          key={`${item.kind}-${item.job_id}-${item.vertex}`}
                        >
                          <StudioTableCell
                            className='max-w-[14rem] truncate'
                            title={item.name}
                          >
                            {item.name}
                          </StudioTableCell>
                          <StudioTableCell className='font-mono text-muted-foreground'>
                            {item.vertex || '-'}
                          </StudioTableCell>
                          <StudioTableCell className='text-muted-foreground'>
                            {t(`hotspots.${item.kind ?? 'busy'}`)}
                          </StudioTableCell>
                          <StudioTableCell
                            align='end'
                            className='tabular-nums'
                          >
                            {format.number(item.value, {
                              style: 'percent',
                              maximumFractionDigits: 0,
                            })}
                          </StudioTableCell>
                        </StudioTableRow>
                      ))}
                    </StudioTableBody>
                  </StudioTableContent>
                </StudioTableScroll>
              </StudioTable>
            </DashboardPanel>
          </div>
        </>
      )}
    </div>
  );
}
