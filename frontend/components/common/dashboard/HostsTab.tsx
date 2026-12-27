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

import {useMemo} from 'react';
import Link from 'next/link';
import {useTranslations} from 'next-intl';
import {ArrowUpRight, X} from 'lucide-react';
import {Button} from '@/components/arc/button/button';
import {EmptyState} from '@/components/arc/empty-state/empty-state';
import {LineChart} from '@/components/arc/line-chart/line-chart';
import {Sparkline} from '@/components/charts/sparkline';
import {
  EnvironmentBadge,
  environmentFilterToParam,
} from '@/components/common/cluster/ClusterEnvironment';
import {SoftChip, TruncatedText, type ChipTone} from '@/components/common/layout';
import {Progress} from '@/components/ui/progress';
import {
  latestValue,
  toLineChartData,
  type LineChartWindow,
} from '@/components/common/sync/job-detail/metrics-trend-data';
import {
  colorForLabels,
  formatBytes,
  formatCompactNumber,
  formatDurationSeconds,
  NEUTRAL_LINE,
} from './dashboard-format';
import {
  HomeService,
  type HomeDetailPanel,
  type HomeHostEntry,
  type HomeHostDashboard,
} from '@/lib/services/dashboard';
import {HostType} from '@/lib/services/host/types';
import {
  buildHostDetailHref,
  type DashboardFocusMetric,
} from '@/lib/observability-links';
import {createAxisTickFormatter, formatDateTimeMinuteTz} from '@/lib/timezone';
import {cn} from '@/lib/utils';
import {DashboardPanel} from './DashboardPanel';
import {formatPartialErrorKeys} from './dashboard-copy';
import {
  FOCUS_HIGHLIGHT_CLASS,
  useFocusPanelHighlight,
} from './use-focus-highlight';
import type {DashboardQuery} from './use-dashboard-query';
import {usePolledResource} from './use-polled-resource';
import {TrendEmptyState} from './TrendEmptyState';

const HOSTS_POLL_MS = 30_000;

type K8sHostStatusKey = 'connected' | 'pending' | 'offline' | 'error';

const formatLabel = (ts: number) => formatDateTimeMinuteTz(ts);

const unitSuffix = (unit: string, perSecondLabel: string) =>
  unit === 'percent'
    ? '%'
    : unit === 'per_second'
      ? perSecondLabel
      : unit === 'seconds'
        ? 's'
        : '';

const isByteUnit = (unit: string) =>
  unit === 'bytes' || unit === 'bytes_per_second';

const formatPanelValue = (unit: string, formatBytesRate: (value: number) => string) => (value: number) =>
  unit === 'bytes'
    ? formatBytes(value)
    : unit === 'bytes_per_second'
      ? formatBytesRate(value)
      : formatCompactNumber(value);

const usageTone = (percent: number) =>
  percent >= 95
    ? 'bg-[var(--danger)]'
    : percent >= 85
      ? 'bg-[var(--warning)]'
      : undefined;

function resolveK8sHostStatus(host: HomeHostEntry): K8sHostStatusKey {
  const normalized = (host.status || '').trim().toLowerCase();
  if (
    normalized === 'connected' ||
    normalized === 'pending' ||
    normalized === 'offline' ||
    normalized === 'error'
  ) {
    return normalized;
  }
  if (host.is_online === true) {
    return 'connected';
  }
  if (host.is_online === false) {
    return 'offline';
  }
  return 'pending';
}

function k8sStatusTone(status: K8sHostStatusKey): ChipTone {
  switch (status) {
    case 'connected':
      return 'emerald';
    case 'offline':
    case 'error':
      return 'rose';
    case 'pending':
    default:
      return 'amber';
  }
}

function filterHostsByParam(
  hosts: HomeHostEntry[],
  hostFilter: string,
): HomeHostEntry[] {
  const normalized = hostFilter.trim().toLowerCase();
  if (!normalized) {
    return hosts;
  }
  if (/^\d+$/.test(normalized)) {
    return hosts.filter((item) => String(item.id) === normalized);
  }
  const exact = hosts.filter(
    (item) =>
      item.name.trim().toLowerCase() === normalized ||
      item.ip.trim().toLowerCase() === normalized,
  );
  if (exact.length > 0) {
    return exact;
  }
  return hosts.filter((item) =>
    item.name.trim().toLowerCase().includes(normalized),
  );
}

export function HostsTab({
  query,
  update,
}: {
  query: DashboardQuery;
  update?: (
    patch: Partial<Record<keyof DashboardQuery, string | number | undefined>>,
  ) => void;
}) {
  const t = useTranslations('dashboard.home.hostsTab');
  const tHome = useTranslations('dashboard.home');
  const tObs = useTranslations('observability');

  const envFilter = query.environment ?? 'all';
  const envParam = environmentFilterToParam(envFilter);
  const resource = usePolledResource<HomeHostDashboard>(
    JSON.stringify([
      'home-hosts',
      envParam ?? 'all',
      query.clusterId ?? 'all',
      query.range,
      query.start,
      query.end,
    ]),
    () =>
      HomeService.getHosts({
        cluster_id: query.clusterId,
        environment: envParam,
        ...(query.start && query.end
          ? {start: query.start, end: query.end}
          : {range: query.range}),
      }),
    query.start ? 0 : HOSTS_POLL_MS,
  );
  const data = resource.data;
  const allHosts = useMemo(() => data?.hosts ?? [], [data?.hosts]);
  const hostFilter = (query.host ?? '').trim();
  const hosts = useMemo(
    () => filterHostsByParam(allHosts, hostFilter),
    [allHosts, hostFilter],
  );
  const hasMatchedHostFilter = Boolean(hostFilter) && hosts.length > 0;

  const activeFocus = useFocusPanelHighlight(
    query.focus ?? '',
    Boolean(data) && hosts.length > 0,
    `hosts:${envParam ?? 'all'}:${query.clusterId ?? 'all'}:${hostFilter}`,
  );

  const panelTitle = (item: HomeDetailPanel) =>
    t.has(`panels.${item.key}`) ? t(`panels.${item.key}`) : item.key;

  const metricsOff = data?.source === 'none' && allHosts.length > 0;

  return (
    <section className='flex flex-col gap-3' data-testid='home-hosts'>
      {hostFilter ? (
        <div
          className='flex flex-wrap items-center gap-2 text-xs'
          data-testid='hosts-active-filter'
        >
          <span className='inline-flex items-center gap-1.5 rounded-md border border-border/70 bg-muted/40 px-2.5 py-1 text-foreground'>
            <span>{tObs('hostFilter', {host: hostFilter})}</span>
            {update ? (
              <button
                type='button'
                onClick={() => update({host: undefined})}
                className='inline-flex items-center gap-0.5 text-muted-foreground transition-colors hover:text-foreground'
                aria-label={tObs('clearFilter')}
              >
                <X className='size-3' aria-hidden />
              </button>
            ) : null}
          </span>
          {!hasMatchedHostFilter && data ? (
            <span className='text-muted-foreground'>{tObs('clearFilter')}</span>
          ) : null}
        </div>
      ) : null}
      {metricsOff && data ? (
        <DashboardPanel>
          <TrendEmptyState reason={data.reason} />
        </DashboardPanel>
      ) : null}
      {data?.partial_errors?.length ? (
        <p className='text-xs text-amber-600 dark:text-amber-400' role='status'>
          {t('partial', {keys: formatPartialErrorKeys(data.partial_errors).map((key) => tHome(`partialBlocks.${key}`)).join(', ')})}
        </p>
      ) : null}

      {resource.loading && !data ? (
        <div className='grid gap-3'>
          {Array.from({length: 2}).map((_, index) => (
            <div
              key={index}
              className='h-[300px] animate-pulse rounded-xl bg-muted/40'
            />
          ))}
        </div>
      ) : !data || hosts.length === 0 ? (
        <DashboardPanel>
          {envFilter !== 'all' ? (
            <EmptyState
              title={tHome('envEmptyTitle')}
              description={tHome('envEmptyDesc')}
              action={
                update ? (
                  <Button
                    type='button'
                    size='sm'
                    variant='secondary'
                    onClick={() => update({environment: undefined, page: 1})}
                  >
                    {tHome('clearEnvFilter')}
                  </Button>
                ) : undefined
              }
            />
          ) : (
            <p className='py-10 text-center text-xs text-muted-foreground'>
              {t('emptyDescription')}
            </p>
          )}
        </DashboardPanel>
      ) : (
        hosts.map((item, idx) => (
          <HostCard
            key={item.id}
            host={item}
            startMs={data.start_ms}
            endMs={data.end_ms}
            stepSeconds={data.step_seconds}
            panelTitle={panelTitle}
            metricsOff={metricsOff}
            focusAnchor={idx === 0}
            activeFocus={idx === 0 ? activeFocus : ''}
          />
        ))
      )}
      {resource.refreshing ? (
        <span className='text-xs text-muted-foreground'>{t('refreshing')}</span>
      ) : null}
    </section>
  );
}

interface FsRow {
  mount: string;
  capacity: number;
  inodes: number;
}

function HostCard({
  host,
  startMs,
  endMs,
  stepSeconds,
  panelTitle,
  metricsOff,
  focusAnchor,
  activeFocus,
}: {
  host: HomeHostEntry;
  startMs?: number;
  endMs: number;
  stepSeconds?: number;
  panelTitle: (item: HomeDetailPanel) => string;
  metricsOff?: boolean;
  focusAnchor?: boolean;
  activeFocus?: DashboardFocusMetric | '';
}) {
  const t = useTranslations('dashboard.home.hostsTab');
  const formatBytesRate = (value: number) => {
    const text = formatBytes(value);
    const index = text.lastIndexOf(' ');
    return index === -1
      ? text
      : `${text.slice(0, index)} ${t('units.bytes_rate', {unit: text.slice(index + 1)})}`;
  };
  const durationUnits = {d: t('units.d'), h: t('units.h'), m: t('units.m')};

  const panelsByKey = useMemo(() => {
    const map = new Map<string, HomeDetailPanel>();
    for (const item of host.panels) {
      map.set(item.key, item);
    }
    return map;
  }, [host.panels]);

  const chartWindow = useMemo<LineChartWindow | undefined>(() => {
    if (
      startMs === undefined ||
      !Number.isFinite(startMs) ||
      !Number.isFinite(endMs) ||
      endMs <= startMs
    ) {
      return undefined;
    }
    return {startMs, endMs, stepSeconds};
  }, [endMs, startMs, stepSeconds]);
  const formatAxis = useMemo(
    () => createAxisTickFormatter(chartWindow),
    [chartWindow],
  );

  const charts = useMemo(() => {
    const map = new Map<string, ReturnType<typeof toLineChartData>>();
    for (const item of host.panels) {
      if (item.key === 'fs_used' || item.key === 'fs_inodes') {
        continue;
      }
      const colors = colorForLabels(item.series.map((entry) => entry.label));
      const named = item.series.map((entry) => ({
        key: entry.label,
        name: entry.label,
        points: entry.points,
        color: colors.get(entry.label),
      }));
      const chart = toLineChartData(
        named,
        formatLabel,
        formatAxis,
        undefined,
        chartWindow,
      );
      const reference =
        item.key === 'load' && host.cpu_cores > 0
          ? {label: t('refCores'), value: host.cpu_cores}
          : item.key === 'disk_util'
            ? {label: '100%', value: 100}
            : undefined;
      if (reference && chart.data.length > 0) {
        chart.series.push({
          key: '__reference',
          label: reference.label,
          dashed: true,
          color:
            item.key === 'disk_util' ? 'var(--warning)' : NEUTRAL_LINE,
        });
        chart.data = chart.data.map((datum) => ({
          ...datum,
          values: {...datum.values, __reference: reference.value},
        }));
      }
      map.set(item.key, chart);
    }
    return map;
  }, [chartWindow, formatAxis, host.panels, host.cpu_cores, t]);

  const fsRows = useMemo<FsRow[]>(() => {
    const used = panelsByKey.get('fs_used')?.series ?? [];
    const inodes = new Map(
      (panelsByKey.get('fs_inodes')?.series ?? []).map((entry) => [
        entry.label,
        latestValue(entry.points),
      ]),
    );
    return used
      .map((entry) => ({
        mount: entry.label,
        capacity: latestValue(entry.points),
        inodes: inodes.get(entry.label) ?? 0,
      }))
      .sort((a, b) => b.capacity - a.capacity);
  }, [panelsByKey]);

  const connCards = useMemo(
    () =>
      (['tcp', 'fds'] as const)
        .map((key) => {
          const item = panelsByKey.get(key);
          const points = item?.series[0]?.points ?? [];
          return item
            ? {key, title: panelTitle(item), value: latestValue(points), points}
            : null;
        })
        .filter((item): item is NonNullable<typeof item> => item !== null),
    [panelsByKey, panelTitle],
  );

  const memory = host.total_memory_bytes
    ? formatBytes(host.total_memory_bytes)
    : '—';
  const uptime =
    host.boot_time_ms && endMs > host.boot_time_ms
      ? formatDurationSeconds((endMs - host.boot_time_ms) / 1000, durationUnits)
      : null;

  const hasTcp = panelsByKey.has('tcp');
  const cellOrder = host.panels
    .filter(
      (item) =>
        item.key !== 'fs_inodes' && !(item.key === 'fds' && hasTcp),
    )
    .map((item) => item.key);

  const isK8sHost = host.host_type === HostType.KUBERNETES;
  const k8sStatusKey = isK8sHost ? resolveK8sHostStatus(host) : null;
  const k8sStatusLabels: Record<K8sHostStatusKey, string> = {
    connected: t('k8sStatus.connected'),
    pending: t('k8sStatus.pending'),
    offline: t('k8sStatus.offline'),
    error: t('k8sStatus.error'),
  };
  const k8sAddress = (host.k8s_api_url || host.ip || '').trim();

  return (
    <DashboardPanel>
      <div className='mb-3 flex flex-wrap items-center gap-x-3 gap-y-1'>
        <h3 className='text-sm font-medium text-balance'>
          <Link
            href={buildHostDetailHref(host.id)}
            data-testid={`host-card-link-${host.id}`}
            className='inline-flex items-center gap-1 transition-colors hover:text-primary'
          >
            <span>{host.name}</span>
            <ArrowUpRight className='size-3.5 opacity-60' aria-hidden />
          </Link>
        </h3>
        <EnvironmentBadge
          environment={host.environment}
          className='shrink-0 px-1.5 py-0 text-[10px]'
        />
        {isK8sHost ? (
          <>
            {k8sAddress ? (
              <TruncatedText
                text={k8sAddress}
                mono
                alwaysTooltip
                copyable
                className='max-w-[280px] text-xs text-muted-foreground'
                data-testid={`host-k8s-api-${host.id}`}
              />
            ) : null}
            {k8sStatusKey ? (
              <span data-testid={`host-k8s-status-${host.id}`}>
                <SoftChip tone={k8sStatusTone(k8sStatusKey)}>
                  {k8sStatusLabels[k8sStatusKey]}
                </SoftChip>
              </span>
            ) : null}
          </>
        ) : (
          <>
            <span className='font-mono text-xs text-muted-foreground'>{host.ip}</span>
            <span
              className='rounded-md border border-border/60 bg-muted/30 px-1.5 py-0.5 text-[11px] text-muted-foreground'
              data-testid={`host-agent-${host.id}`}
            >
              {t.has(`agentStatus.${host.agent_status}`)
                ? t(`agentStatus.${host.agent_status}`)
                : host.agent_status || t('agentStatus.none')}
            </span>
          </>
        )}
        {!isK8sHost || host.cpu_cores > 0 || host.total_memory_bytes > 0 ? (
          <span className='text-xs text-muted-foreground tabular-nums'>
            {t('spec', {cores: host.cpu_cores || 0, memory})}
          </span>
        ) : null}
        {uptime ? (
          <span className='text-xs text-muted-foreground tabular-nums'>
            {t('uptime', {d: uptime})}
          </span>
        ) : null}
        {host.last_heartbeat_ms ? (
          <span className='text-xs text-muted-foreground tabular-nums'>
            {t('heartbeat', {at: formatDateTimeMinuteTz(host.last_heartbeat_ms)})}
          </span>
        ) : null}
      </div>

      {!host.metrics_supported ? (
        <p
          className='py-6 text-center text-xs text-muted-foreground'
          data-testid={`host-unsupported-${host.id}`}
        >
          {isK8sHost ? t('k8sUnsupported') : t('unsupported')}
        </p>
      ) : metricsOff ? null : host.panels.every((item) => item.series.length === 0) ? (
        <p className='py-6 text-center text-xs text-muted-foreground'>
          {isK8sHost ? t('k8sNoSamples') : t('noSamples')}
        </p>
      ) : (
        <div className='grid gap-3 md:grid-cols-2 xl:grid-cols-3'>
          {cellOrder.map((key) => {
            if (key === 'fs_used') {
              const hasInodes = panelsByKey.has('fs_inodes');
              const isK8sPvc = isK8sHost && !hasInodes;
              const isDiskFocused = focusAnchor && activeFocus === 'disk';
              return (
                <div
                  key='fs'
                  className={cn(
                    'rounded-lg border border-border/50 p-3 xl:col-span-2',
                    isDiskFocused && FOCUS_HIGHLIGHT_CLASS,
                  )}
                  data-testid={`host-panel-${host.id}-fs`}
                  data-focus-metric={focusAnchor ? 'disk' : undefined}
                >
                  <div className='mb-2 flex items-baseline gap-2'>
                    <h4 className='text-xs font-medium'>
                      {isK8sPvc ? t('panels.pvc') : t('panels.fs')}
                    </h4>
                    <span className='text-[11px] text-muted-foreground'>
                      {isK8sPvc ? t('pvcHint') : t('fsHint')}
                    </span>
                  </div>
                  {fsRows.length === 0 ? (
                    <p className='py-6 text-center text-xs text-muted-foreground'>
                      {t('emptyPanel')}
                    </p>
                  ) : (
                    <ul className='flex flex-col gap-2'>
                      {fsRows.map((row) => (
                        <li
                          key={row.mount}
                          className={
                            isK8sPvc
                              ? 'grid grid-cols-[minmax(0,10rem)_1fr_2.8rem] items-center gap-2'
                              : 'grid grid-cols-[minmax(0,7rem)_1fr_2.6rem_1fr_2.6rem] items-center gap-2'
                          }
                        >
                          <TruncatedText
                            text={row.mount}
                            mode='path'
                            mono
                            className='text-[11px] text-muted-foreground'
                          />
                          <Progress
                            value={row.capacity}
                            className='h-1.5'
                            indicatorClassName={usageTone(row.capacity)}
                            aria-label={`${row.mount} ${t('fsCapacity')}`}
                          />
                          <span className='text-right font-mono text-[11px] tabular-nums'>
                            {Math.round(row.capacity)}%
                          </span>
                          {isK8sPvc ? null : (
                            <>
                              <Progress
                                value={row.inodes}
                                className='h-1.5'
                                indicatorClassName={usageTone(row.inodes)}
                                aria-label={`${row.mount} ${t('fsInodes')}`}
                              />
                              <span className='text-right font-mono text-[11px] tabular-nums'>
                                {Math.round(row.inodes)}%
                              </span>
                            </>
                          )}
                        </li>
                      ))}
                    </ul>
                  )}
                </div>
              );
            }
            if (key === 'tcp' || key === 'fds') {
              return (
                <div
                  key='conn'
                  className='rounded-lg border border-border/50 p-3'
                  data-testid={`host-panel-${host.id}-conn`}
                >
                  <div className='mb-2 flex items-baseline gap-2'>
                    <h4 className='text-xs font-medium'>{t('panels.conn')}</h4>
                  </div>
                  <ul className='divide-y-[0.5px] divide-border/70'>
                    {connCards.map((card) => (
                      <li
                        key={card.key}
                        className='py-2.5 first:pt-1 last:pb-0'
                      >
                        <div className='flex items-baseline justify-between gap-2'>
                          <span className='truncate text-xs text-muted-foreground'>
                            {card.title}
                          </span>
                          <span className='shrink-0 font-mono text-base font-semibold tabular-nums text-foreground'>
                            {formatCompactNumber(card.value)}
                            <span className='ml-1 text-[11px] font-normal text-muted-foreground'>
                              {t('units.count')}
                            </span>
                          </span>
                        </div>
                        {card.points.length >= 2 ? (
                          <Sparkline
                            data={card.points.map((point) => point[1])}
                            label={card.title}
                            variant='line'
                            height={26}
                            strokeWidth={1.5}
                            interactive
                            className='mt-1.5 text-[var(--series-1)]'
                          />
                        ) : null}
                      </li>
                    ))}
                  </ul>
                </div>
              );
            }
            const item = panelsByKey.get(key);
            if (!item) {
              return null;
            }
            const suffix = unitSuffix(item.unit, t('units.per_second'));
            const chart = charts.get(item.key);
            const panelFocusMetric: DashboardFocusMetric | undefined =
              item.key === 'cpu'
                ? 'cpu'
                : item.key === 'memory' || item.key === 'mem'
                  ? 'mem'
                  : item.key === 'disk_util'
                    ? 'disk'
                    : undefined;
            const isPanelFocused =
              focusAnchor &&
              Boolean(panelFocusMetric) &&
              activeFocus === panelFocusMetric;
            return (
              <div
                key={item.key}
                className={cn(
                  'rounded-lg border border-border/50 p-3',
                  isPanelFocused && FOCUS_HIGHLIGHT_CLASS,
                )}
                data-testid={`host-panel-${host.id}-${item.key}`}
                data-focus-metric={focusAnchor ? panelFocusMetric : undefined}
              >
                <div className='mb-2 flex items-baseline gap-2'>
                  <h4 className='text-xs font-medium'>{panelTitle(item)}</h4>
                  <span className='text-[11px] text-muted-foreground'>
                    {t.has(`units.${item.unit}`) ? t(`units.${item.unit}`) : ''}
                  </span>
                </div>
                <LineChart
                  label={panelTitle(item)}
                  unit={isByteUnit(item.unit) ? '' : suffix}
                  data={chart?.data ?? []}
                  series={chart?.series ?? []}
                  height={150}
                  emptyLabel={t('emptyPanel')}
                  clearLabel={t('legendClear')}
                  resetLabel={t('legendAll')}
                  categoryLabel={t('time')}
                  formatValue={formatPanelValue(item.unit, formatBytesRate)}
                />
              </div>
            );
          })}
        </div>
      )}
    </DashboardPanel>
  );
}
