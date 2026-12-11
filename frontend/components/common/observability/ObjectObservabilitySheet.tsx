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

import {useCallback, useEffect, useMemo, useState} from 'react';
import Link from 'next/link';
import {useLocale, useTranslations} from 'next-intl';
import {ArrowLeft, ArrowUpRight, RefreshCw} from 'lucide-react';
import {Button} from '@/components/arc/button/button';
import {LineChart} from '@/components/arc/line-chart/line-chart';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {Skeleton} from '@/components/arc/skeleton/skeleton';
import {
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
} from '@/components/arc/tabs/tabs';
import {
  ExpandableTextPanel,
  NeutralChip,
  SoftChip,
  TruncatedText,
} from '@/components/common/layout';
import {
  Sheet,
  SheetContent,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet';
import {
  formatBytes,
  formatCompactNumber,
  formatDurationSeconds,
} from '@/components/common/dashboard/dashboard-format';
import {
  TREND_COLORS,
  latestValue,
  toLineChartData,
} from '@/components/common/sync/job-detail/metrics-trend-data';
import {
  EMBEDDED_OBSERVABILITY_RANGES,
  buildAlertsHref,
  buildClusterDashboardHref,
  buildHostDashboardHref,
  buildHostDetailHref,
  parsePositiveIntId,
  type EmbeddedObservabilityRange,
} from '@/lib/observability-links';
import services from '@/lib/services';
import {
  HomeService,
  type HomeClusterDashboard,
  type HomeClusterDetail,
  type HomeHostDashboard,
  type HomeHostEntry,
} from '@/lib/services/dashboard';
import type {
  AlertInstance,
  K8sContainerResource,
} from '@/lib/services/monitoring/types';
import {formatDateTimeMinuteTz} from '@/lib/timezone';
import {ObservabilityEmptyCard} from './ObservabilityEmptyCard';

export type ObservabilitySheetTarget =
  | {
      view: 'node';
      clusterId: number;
      clusterName?: string;
      node: string;
      isKubernetes?: boolean;
      nodeId?: number;
      podName?: string;
      restarts?: number;
      k8sResource?: K8sContainerResource | null;
      metric?: 'mem' | 'cpu';
      defaultTab?: 'trend' | 'logs';
    }
  | {
      view: 'host';
      hostId?: number;
      hostName: string;
      clusterId?: number;
    }
  | {
      view: 'alerts';
      clusterId?: number;
      clusterName?: string;
      hostId?: number;
      hostName?: string;
    };

const formatLabel = (ts: number) => formatDateTimeMinuteTz(ts);
const formatAxis = (ts: number) => formatDateTimeMinuteTz(ts).slice(-5);

function matchesInstance(candidate: string, target: string): boolean {
  const c = candidate.trim().toLowerCase();
  const t = target.trim().toLowerCase();
  if (!c || !t) {
    return false;
  }
  return c === t || c.includes(t) || t.includes(c);
}

function matchesHostEntry(entry: HomeHostEntry, hostId?: number, hostName?: string): boolean {
  if (hostId && entry.id === hostId) {
    return true;
  }
  const target = (hostName ?? '').trim().toLowerCase();
  if (!target) {
    return false;
  }
  return (
    entry.name.trim().toLowerCase() === target ||
    entry.ip.trim().toLowerCase() === target ||
    entry.name.trim().toLowerCase().includes(target)
  );
}

function formatAlertDuration(firedAt: string, nowMs: number, units: {d: string; h: string; m: string}): string {
  const ts = Date.parse(firedAt);
  if (!Number.isFinite(ts) || ts <= 0) {
    return '-';
  }
  const seconds = Math.max(0, Math.floor((nowMs - ts) / 1000));
  if (seconds < 60) {
    return `${seconds}s`;
  }
  return formatDurationSeconds(seconds, units);
}

export function ObjectObservabilitySheet({
  open,
  target,
  onOpenChange,
}: {
  open: boolean;
  target: ObservabilitySheetTarget | null;
  onOpenChange: (open: boolean) => void;
}) {
  const tObs = useTranslations('observability');
  const tClusterTab = useTranslations('dashboard.home.clusterTab');
  const tMon = useTranslations('monitoring');
  const locale = useLocale();

  const [activeTarget, setActiveTarget] =
    useState<ObservabilitySheetTarget | null>(target);
  const [returnAlertsTarget, setReturnAlertsTarget] = useState<Extract<
    ObservabilitySheetTarget,
    {view: 'alerts'}
  > | null>(null);
  const [range, setRange] = useState<EmbeddedObservabilityRange>('1h');
  const [metric, setMetric] = useState<'mem' | 'cpu'>('mem');
  const [nodeTab, setNodeTab] = useState<'trend' | 'logs'>('trend');

  const [clusterData, setClusterData] = useState<HomeClusterDashboard | null>(null);
  const [detailData, setDetailData] = useState<HomeClusterDetail | null>(null);
  const [hostData, setHostData] = useState<HomeHostDashboard | null>(null);
  const [alerts, setAlerts] = useState<AlertInstance[]>([]);
  const [loading, setLoading] = useState(false);
  const [refreshing, setRefreshing] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const [logs, setLogs] = useState<string>('');
  const [logsLoading, setLogsLoading] = useState(false);
  const [logsError, setLogsError] = useState<string | null>(null);

  useEffect(() => {
    if (open && target) {
      setActiveTarget(target);
      setReturnAlertsTarget(null);
      setError(null);
      setLogs('');
      setLogsError(null);
      if (target.view === 'node') {
        setMetric(target.metric ?? 'mem');
        setNodeTab(target.defaultTab ?? 'trend');
      }
    }
  }, [open, target]);

  const loadViewData = useCallback(
    async (silent = false) => {
      if (!open || !activeTarget) {
        return;
      }
      if (silent) {
        setRefreshing(true);
      } else {
        setLoading(true);
      }
      setError(null);
      try {
        if (activeTarget.view === 'node') {
          const [clustersRes, detailRes] = await Promise.all([
            HomeService.getClusters({cluster_id: activeTarget.clusterId, range}),
            HomeService.getClustersDetail({
              cluster_id: activeTarget.clusterId,
              group: 'jvm',
              range,
            }).catch(() => null),
          ]);
          setClusterData(clustersRes);
          setDetailData(detailRes);
        } else if (activeTarget.view === 'host') {
          const hostsRes = await HomeService.getHosts({
            cluster_id: activeTarget.clusterId,
            range,
          });
          setHostData(hostsRes);
        } else {
          const res = await services.monitoring.getAlertInstances({
            cluster_id: activeTarget.clusterId
              ? String(activeTarget.clusterId)
              : undefined,
            status: 'firing',
            page: 1,
            page_size: 50,
          });
          const rows = res?.alerts ?? [];
          const filtered = activeTarget.hostName
            ? rows.filter((item) => {
                const hostVal = item.source_ref?.hostname?.trim().toLowerCase() ?? '';
                const targetHost = activeTarget.hostName!.trim().toLowerCase();
                return (
                  hostVal === targetHost ||
                  hostVal.includes(targetHost) ||
                  item.summary.toLowerCase().includes(targetHost)
                );
              })
            : rows;
          setAlerts(filtered);
        }
      } catch (err) {
        setError(err instanceof Error ? err.message : String(err));
      } finally {
        setLoading(false);
        setRefreshing(false);
      }
    },
    [open, activeTarget, range],
  );

  useEffect(() => {
    if (!open || !activeTarget) {
      return;
    }
    const hasExisting =
      (activeTarget.view === 'node' && clusterData !== null) ||
      (activeTarget.view === 'host' && hostData !== null) ||
      (activeTarget.view === 'alerts' && alerts.length > 0);
    void loadViewData(hasExisting);
    // eslint-disable-next-line react-hooks/exhaustive-deps -- only re-fetch when target/range/open changes
  }, [open, activeTarget, range]);

  const loadLogs = useCallback(async () => {
    if (!open || !activeTarget || activeTarget.view !== 'node') {
      return;
    }
    if (activeTarget.isKubernetes && activeTarget.podName) {
      setLogsLoading(true);
      setLogsError(null);
      try {
        const text = await services.cluster.getK8sPodLogs(
          activeTarget.clusterId,
          activeTarget.podName,
          200,
        );
        setLogs(text || '');
      } catch (err) {
        setLogsError(err instanceof Error ? err.message : tObs('logs.loadError'));
      } finally {
        setLogsLoading(false);
      }
      return;
    }
    if (activeTarget.nodeId) {
      setLogsLoading(true);
      setLogsError(null);
      try {
        const res = await services.cluster.getNodeLogsSafe(
          activeTarget.clusterId,
          activeTarget.nodeId,
          {lines: 200},
        );
        if (res.success && res.data) {
          setLogs(res.data.logs || '');
        } else {
          setLogsError(res.error || tObs('logs.loadError'));
        }
      } catch (err) {
        setLogsError(err instanceof Error ? err.message : tObs('logs.loadError'));
      } finally {
        setLogsLoading(false);
      }
    }
  }, [open, activeTarget, tObs]);

  useEffect(() => {
    if (open && activeTarget?.view === 'node' && nodeTab === 'logs') {
      void loadLogs();
    }
  }, [open, activeTarget, nodeTab, loadLogs]);

  const nodeChart = useMemo(() => {
    if (!activeTarget || activeTarget.view !== 'node' || !clusterData) {
      return {data: [], series: []};
    }
    const seriesKey = metric === 'mem' ? 'heap' : 'cpu';
    const matching = (clusterData.series ?? []).filter(
      (item) =>
        item.key === seriesKey && matchesInstance(item.label, activeTarget.node),
    );
    const chosen =
      matching.length > 0
        ? matching
        : (clusterData.series ?? []).filter((item) => item.key === seriesKey);
    const named = chosen.map((item) => ({
      key: item.label,
      name: item.label,
      points: item.points,
      color: metric === 'mem' ? TREND_COLORS.memory : TREND_COLORS.cpu,
    }));
    const chart = toLineChartData(named, formatLabel, formatAxis);
    if (metric === 'mem' && chart.data.length > 0) {
      chart.series.push({
        key: '__warning',
        label: tObs('charts.warningLine'),
        dashed: true,
        color: 'var(--warning)',
      });
      chart.data = chart.data.map((datum) => ({
        ...datum,
        values: {...datum.values, __warning: 80},
      }));
    }
    return chart;
  }, [activeTarget, clusterData, metric, tObs]);

  const nodeSummary = useMemo(() => {
    if (!activeTarget || activeTarget.view !== 'node') {
      return null;
    }
    if (activeTarget.isKubernetes) {
      const res = activeTarget.k8sResource;
      return {
        items: [
          {
            label: tObs('summary.memUsage'),
            value: res
              ? res.memory_limit_bytes > 0
                ? `${Math.round((res.memory_working_set_bytes / res.memory_limit_bytes) * 100)}%`
                : formatBytes(res.memory_working_set_bytes)
              : '-',
          },
          {
            label: tObs('summary.cpuUsage'),
            value: res
              ? res.cpu_limit_cores > 0
                ? `${Math.round((res.cpu_usage_cores / res.cpu_limit_cores) * 100)}%`
                : `${res.cpu_usage_cores.toFixed(2)}c`
              : '-',
          },
          {
            label: tObs('summary.restarts'),
            value: String(activeTarget.restarts ?? 0),
          },
        ],
      };
    }
    const matchedNode = (clusterData?.nodes ?? []).find((n) =>
      matchesInstance(n.instance, activeTarget.node),
    );
    const oldGenSeries = detailData?.panels
      ?.find((p) => p.key === 'heap_pools')
      ?.series.find(
        (s) =>
          matchesInstance(s.instance, activeTarget.node) &&
          s.label.toLowerCase().includes('old'),
      );
    const gcSeries = (clusterData?.series ?? []).find(
      (s) => s.key === 'gc' && matchesInstance(s.label, activeTarget.node),
    );
    const restartEvents = (detailData?.events ?? []).filter(
      (e) =>
        e.kind === 'node_restart' &&
        matchesInstance(e.label, activeTarget.node),
    ).length;
    return {
      items: [
        {
          label: tObs('summary.oldGen'),
          value: oldGenSeries
            ? formatBytes(latestValue(oldGenSeries.points))
            : matchedNode?.heap_percent !== undefined
              ? `${Math.round(matchedNode.heap_percent)}%`
              : '-',
        },
        {
          label: tObs('summary.fullGc'),
          value: gcSeries
            ? `${latestValue(gcSeries.points).toFixed(2)}%`
            : '-',
        },
        {
          label: tObs('summary.restarts'),
          value: String(activeTarget.restarts ?? restartEvents),
        },
      ],
    };
  }, [activeTarget, clusterData, detailData, tObs]);

  const matchedHost = useMemo(() => {
    if (!activeTarget || activeTarget.view !== 'host' || !hostData) {
      return null;
    }
    return (
      hostData.hosts.find((entry) =>
        matchesHostEntry(entry, activeTarget.hostId, activeTarget.hostName),
      ) ?? null
    );
  }, [activeTarget, hostData]);

  const hostCharts = useMemo(() => {
    if (!matchedHost) {
      return {disk: {data: [], series: []}, fds: {data: [], series: []}, rootFs: '-', inode: '-', tcp: '-'};
    }
    const byKey = new Map(matchedHost.panels.map((p) => [p.key, p]));
    const diskPanel = byKey.get('disk_util') ?? byKey.get('disk_io');
    const fdPanel = byKey.get('fds');
    const fsUsed = byKey.get('fs_used')?.series ?? [];
    const fsInodes = byKey.get('fs_inodes')?.series ?? [];
    const tcpSeries = byKey.get('tcp')?.series[0];

    const rootEntry =
      fsUsed.find((s) => s.label === '/') ??
      [...fsUsed].sort((a, b) => latestValue(b.points) - latestValue(a.points))[0];
    const rootInode = rootEntry
      ? fsInodes.find((s) => s.label === rootEntry.label)
      : fsInodes[0];

    const diskChart = toLineChartData(
      (diskPanel?.series ?? []).map((entry) => ({
        key: entry.label,
        name: entry.label,
        points: entry.points,
        color: TREND_COLORS.read,
      })),
      formatLabel,
      formatAxis,
    );
    const fdChart = toLineChartData(
      (fdPanel?.series ?? []).map((entry) => ({
        key: entry.label,
        name: entry.label,
        points: entry.points,
        color: TREND_COLORS.memory,
      })),
      formatLabel,
      formatAxis,
    );
    return {
      disk: diskChart,
      fds: fdChart,
      rootFs: rootEntry ? `${Math.round(latestValue(rootEntry.points))}%` : '-',
      inode: rootInode ? `${Math.round(latestValue(rootInode.points))}%` : '-',
      tcp: tcpSeries ? formatCompactNumber(latestValue(tcpSeries.points)) : '-',
    };
  }, [matchedHost]);

  const durationUnits = {
    d: tClusterTab('units.d'),
    h: tClusterTab('units.h'),
    m: tClusterTab('units.m'),
  };

  const titleText = !activeTarget
    ? ''
    : activeTarget.view === 'node'
      ? activeTarget.node
      : activeTarget.view === 'host'
        ? activeTarget.hostName
        : tObs('alerts.title');

  const canLoadLogs =
    activeTarget?.view === 'node' &&
    Boolean(
      (activeTarget.isKubernetes && activeTarget.podName) || activeTarget.nodeId,
    );

  const rangeControl = (
    <SegmentedControl
      label={tObs('rangeLabel')}
      value={range}
      onValueChange={(value) => setRange(value as EmbeddedObservabilityRange)}
      options={EMBEDDED_OBSERVABILITY_RANGES.map((item) => ({
        value: item,
        label: tObs(`range.${item}`),
      }))}
    />
  );

  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent
        side='right'
        className='arc-compact w-[min(94vw,600px)] sm:max-w-[600px] gap-0 p-0'
        aria-describedby={undefined}
        data-testid='object-observability-sheet'
      >
        <SheetHeader className='border-b-[0.5px] border-border/80 px-5 py-4 pr-12'>
          {returnAlertsTarget ? (
            <button
              type='button'
              data-testid='obs-sheet-back-to-alerts'
              onClick={() => {
                setActiveTarget(returnAlertsTarget);
                setReturnAlertsTarget(null);
              }}
              className='mb-1 inline-flex w-fit items-center gap-1 text-xs font-medium text-muted-foreground transition-colors hover:text-foreground'
            >
              <ArrowLeft className='size-3.5' aria-hidden />
              <span>{tObs('backToAlerts')}</span>
            </button>
          ) : null}
          <div className='flex flex-wrap items-center gap-2'>
            <SheetTitle className='text-sm font-semibold text-balance'>
              {titleText}
            </SheetTitle>
            {activeTarget?.view === 'node' && activeTarget.clusterName ? (
              <NeutralChip>{activeTarget.clusterName}</NeutralChip>
            ) : null}
            {activeTarget?.view === 'alerts' && activeTarget.clusterName ? (
              <NeutralChip>{activeTarget.clusterName}</NeutralChip>
            ) : null}
            {refreshing ? (
              <RefreshCw
                className='size-3.5 animate-spin text-muted-foreground'
                aria-hidden
              />
            ) : null}
          </div>
        </SheetHeader>

        <div className='min-h-0 flex-1 overflow-y-auto px-5 py-4'>
          {activeTarget?.view === 'node' ? (
            <Tabs
              value={nodeTab}
              onValueChange={(v) => setNodeTab(v as 'trend' | 'logs')}
              className='flex flex-col gap-4'
            >
              <div className='flex flex-wrap items-center justify-between gap-2'>
                <TabsList aria-label={titleText}>
                  <TabsTrigger value='trend' data-testid='obs-sheet-tab-trend'>
                    {tObs('tabs.trend')}
                  </TabsTrigger>
                  <TabsTrigger value='logs' data-testid='obs-sheet-tab-logs'>
                    {tObs('tabs.logs')}
                  </TabsTrigger>
                </TabsList>
                {nodeTab === 'trend' ? rangeControl : null}
              </div>

              <TabsContent value='trend' className='space-y-4'>
                <div className='flex items-center justify-between gap-2'>
                  <SegmentedControl
                    label={tObs('metricSwitch.label')}
                    value={metric}
                    onValueChange={(v) => setMetric(v as 'mem' | 'cpu')}
                    options={[
                      {value: 'mem', label: tObs('metricSwitch.mem')},
                      {value: 'cpu', label: tObs('metricSwitch.cpu')},
                    ]}
                  />
                  <span className='text-xs text-muted-foreground tabular-nums'>
                    {metric === 'mem' ? '%' : 'Cores'}
                  </span>
                </div>

                {error && !clusterData ? (
                  <ObservabilityEmptyCard
                    kind='error'
                    errorDetail={error}
                    onRetry={() => void loadViewData(false)}
                    heightClass='h-[200px]'
                  />
                ) : loading && !clusterData ? (
                  <Skeleton className='h-[200px] w-full rounded-lg' />
                ) : clusterData?.source === 'none' ? (
                  <ObservabilityEmptyCard
                    kind='tsdb_unavailable'
                    heightClass='h-[200px]'
                  />
                ) : nodeChart.data.length === 0 ? (
                  <ObservabilityEmptyCard
                    kind='waiting_samples'
                    heightClass='h-[200px]'
                  />
                ) : (
                  <div className='rounded-lg border border-border/60 p-3'>
                    <LineChart
                      label={
                        metric === 'mem'
                          ? tObs('metricSwitch.mem')
                          : tObs('metricSwitch.cpu')
                      }
                      unit={metric === 'mem' ? '%' : ''}
                      data={nodeChart.data}
                      series={nodeChart.series}
                      height={200}
                      emptyLabel={tObs('charts.empty')}
                      clearLabel={tObs('charts.legendClear')}
                      resetLabel={tObs('charts.legendAll')}
                      categoryLabel={tObs('charts.time')}
                      formatValue={(value) =>
                        metric === 'mem'
                          ? `${value.toFixed(1)}%`
                          : value.toFixed(2)
                      }
                    />
                  </div>
                )}

                {nodeSummary ? (
                  <div className='grid grid-cols-3 gap-2.5'>
                    {nodeSummary.items.map((item) => (
                      <div
                        key={item.label}
                        className='rounded-md bg-muted/35 px-3 py-2.5'
                      >
                        <div className='truncate text-[11px] text-muted-foreground'>
                          {item.label}
                        </div>
                        <div className='mt-1 font-mono text-sm font-semibold text-foreground tabular-nums'>
                          {item.value}
                        </div>
                      </div>
                    ))}
                  </div>
                ) : null}
              </TabsContent>

              <TabsContent value='logs' className='space-y-3'>
                {!canLoadLogs ? (
                  <p className='rounded-lg bg-muted/30 px-4 py-8 text-center text-xs text-muted-foreground'>
                    {tObs('logs.unavailable')}
                  </p>
                ) : (
                  <>
                    <div className='flex justify-end'>
                      <Button
                        type='button'
                        size='sm'
                        variant='secondary'
                        loading={logsLoading}
                        onClick={() => void loadLogs()}
                      >
                        <RefreshCw className='size-3.5' aria-hidden />
                        {tObs('logs.refresh')}
                      </Button>
                    </div>
                    {logsError ? (
                      <ObservabilityEmptyCard
                        kind='error'
                        errorDetail={logsError}
                        onRetry={() => void loadLogs()}
                        heightClass='h-[240px]'
                      />
                    ) : logsLoading && !logs ? (
                      <Skeleton className='h-[320px] w-full rounded-lg' />
                    ) : !logs ? (
                      <p className='rounded-lg bg-muted/30 px-4 py-12 text-center text-xs text-muted-foreground'>
                        {tObs('logs.empty')}
                      </p>
                    ) : (
                      <ExpandableTextPanel content={logs} height={360} />
                    )}
                  </>
                )}
              </TabsContent>
            </Tabs>
          ) : activeTarget?.view === 'host' ? (
            <div className='space-y-4'>
              <div className='flex items-center justify-end'>{rangeControl}</div>

              {error && !hostData ? (
                <ObservabilityEmptyCard
                  kind='error'
                  errorDetail={error}
                  onRetry={() => void loadViewData(false)}
                  heightClass='h-[200px]'
                />
              ) : loading && !hostData ? (
                <div className='space-y-3'>
                  <Skeleton className='h-[180px] w-full rounded-lg' />
                  <Skeleton className='h-[180px] w-full rounded-lg' />
                </div>
              ) : hostData?.source === 'none' ? (
                <ObservabilityEmptyCard
                  kind='tsdb_unavailable'
                  heightClass='h-[200px]'
                />
              ) : !matchedHost ? (
                <ObservabilityEmptyCard
                  kind='waiting_samples'
                  heightClass='h-[200px]'
                />
              ) : (
                <>
                  <div className='grid grid-cols-3 gap-2.5'>
                    <div className='rounded-md bg-muted/35 px-3 py-2.5'>
                      <div className='text-[11px] text-muted-foreground'>
                        {tObs('summary.rootFs')}
                      </div>
                      <div className='mt-1 font-mono text-sm font-semibold text-foreground tabular-nums'>
                        {hostCharts.rootFs}
                      </div>
                    </div>
                    <div className='rounded-md bg-muted/35 px-3 py-2.5'>
                      <div className='text-[11px] text-muted-foreground'>
                        {tObs('summary.inode')}
                      </div>
                      <div className='mt-1 font-mono text-sm font-semibold text-foreground tabular-nums'>
                        {hostCharts.inode}
                      </div>
                    </div>
                    <div className='rounded-md bg-muted/35 px-3 py-2.5'>
                      <div className='text-[11px] text-muted-foreground'>
                        {tObs('summary.tcpConn')}
                      </div>
                      <div className='mt-1 font-mono text-sm font-semibold text-foreground tabular-nums'>
                        {hostCharts.tcp}
                      </div>
                    </div>
                  </div>

                  <div className='rounded-lg border border-border/60 p-3'>
                    <div className='mb-2 flex items-baseline gap-2'>
                      <h4 className='text-xs font-medium'>{tObs('charts.hostDisk')}</h4>
                      <span className='text-[11px] text-muted-foreground'>%</span>
                    </div>
                    <LineChart
                      label={tObs('charts.hostDisk')}
                      unit='%'
                      data={hostCharts.disk.data}
                      series={hostCharts.disk.series}
                      height={160}
                      emptyLabel={tObs('charts.empty')}
                      clearLabel={tObs('charts.legendClear')}
                      resetLabel={tObs('charts.legendAll')}
                      categoryLabel={tObs('charts.time')}
                      formatValue={(value) => `${value.toFixed(1)}%`}
                    />
                  </div>

                  <div className='rounded-lg border border-border/60 p-3'>
                    <div className='mb-2 flex items-baseline gap-2'>
                      <h4 className='text-xs font-medium'>{tObs('charts.hostFd')}</h4>
                    </div>
                    <LineChart
                      label={tObs('charts.hostFd')}
                      data={hostCharts.fds.data}
                      series={hostCharts.fds.series}
                      height={160}
                      emptyLabel={tObs('charts.empty')}
                      clearLabel={tObs('charts.legendClear')}
                      resetLabel={tObs('charts.legendAll')}
                      categoryLabel={tObs('charts.time')}
                      formatValue={(value) => formatCompactNumber(value)}
                    />
                  </div>
                </>
              )}
            </div>
          ) : activeTarget?.view === 'alerts' ? (
            <div className='space-y-3'>
              {error && alerts.length === 0 ? (
                <ObservabilityEmptyCard
                  kind='error'
                  errorDetail={error}
                  onRetry={() => void loadViewData(false)}
                  heightClass='h-[200px]'
                />
              ) : loading && alerts.length === 0 ? (
                <div className='space-y-2.5'>
                  <Skeleton className='h-20 w-full rounded-lg' />
                  <Skeleton className='h-20 w-full rounded-lg' />
                </div>
              ) : alerts.length === 0 ? (
                <p className='rounded-lg bg-muted/30 px-4 py-12 text-center text-xs text-muted-foreground'>
                  {tObs('alerts.empty')}
                </p>
              ) : (
                <ul className='divide-y-[0.5px] divide-border/80' data-testid='obs-sheet-alerts-list'>
                  {alerts.map((alert) => {
                    const alertClusterId =
                      parsePositiveIntId(alert.cluster_id) ?? activeTarget.clusterId;
                    const alertNode = alert.source_ref?.hostname?.trim() || '';
                    const alertTitle =
                      locale === 'en'
                        ? alert.alert_name_en || alert.alert_name
                        : alert.alert_name;
                    const firedAt = alert.firing_at || alert.created_at;
                    return (
                      <li key={alert.alert_id} className='space-y-2 py-3 first:pt-0'>
                        <div className='flex flex-wrap items-center gap-2'>
                          <SoftChip
                            tone={alert.severity === 'critical' ? 'rose' : 'amber'}
                          >
                            {alert.severity === 'critical'
                              ? tMon('severityCritical')
                              : tMon('severityWarning')}
                          </SoftChip>
                          <span className='min-w-0 flex-1 truncate text-xs font-medium text-foreground'>
                            {alertTitle}
                          </span>
                          <span className='font-mono text-[11px] text-muted-foreground tabular-nums'>
                            {formatAlertDuration(firedAt, Date.now(), durationUnits)}
                          </span>
                        </div>
                        {alert.summary ? (
                          <p className='text-xs leading-relaxed text-muted-foreground'>
                            {alert.summary}
                          </p>
                        ) : null}
                        <div className='flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px] text-muted-foreground'>
                          {alert.rule_key ? (
                            <TruncatedText
                              text={alert.rule_key}
                              mono
                              className='max-w-[200px]'
                            />
                          ) : null}
                          {alertNode ? (
                            <span className='font-mono'>{alertNode}</span>
                          ) : null}
                          <span className='font-mono tabular-nums'>
                            {formatDateTimeMinuteTz(firedAt)}
                          </span>
                        </div>
                        {alertClusterId || alertNode ? (
                          <div className='flex flex-wrap items-center gap-1.5 pt-0.5'>
                            {alertClusterId && alertNode ? (
                              <Button
                                type='button'
                                size='sm'
                                variant='secondary'
                                data-testid={`obs-alert-node-trend-${alert.alert_id}`}
                                onClick={() => {
                                  setReturnAlertsTarget(activeTarget);
                                  setMetric('mem');
                                  setNodeTab('trend');
                                  setActiveTarget({
                                    view: 'node',
                                    clusterId: alertClusterId,
                                    clusterName:
                                      alert.cluster_name || activeTarget.clusterName,
                                    node: alertNode,
                                  });
                                }}
                              >
                                {tObs('viewNodeTrend')}
                              </Button>
                            ) : null}
                            {alertNode ? (
                              <Button
                                type='button'
                                size='sm'
                                variant='secondary'
                                data-testid={`obs-alert-host-trend-${alert.alert_id}`}
                                onClick={() => {
                                  setReturnAlertsTarget(activeTarget);
                                  setActiveTarget({
                                    view: 'host',
                                    hostId: activeTarget.hostId,
                                    hostName: alertNode,
                                    clusterId: alertClusterId,
                                  });
                                }}
                              >
                                {tObs('viewHostTrend')}
                              </Button>
                            ) : null}
                          </div>
                        ) : null}
                      </li>
                    );
                  })}
                </ul>
              )}
            </div>
          ) : null}
        </div>

        {activeTarget ? (
          <SheetFooter className='flex-row flex-wrap items-center justify-end gap-2 border-t-[0.5px] border-border/80 px-5 py-3'>
            {activeTarget.view === 'node' ? (
              <Link
                href={buildClusterDashboardHref({
                  clusterId: activeTarget.clusterId,
                  node: activeTarget.node,
                  range,
                  focus: metric,
                })}
                data-testid='obs-sheet-open-dashboard'
                className='inline-flex h-8 items-center gap-1.5 rounded-md border border-border/80 bg-secondary px-3 text-xs font-medium text-foreground transition-colors hover:bg-muted'
              >
                <span>{tObs('openInDashboard')}</span>
                <ArrowUpRight className='size-3.5' aria-hidden />
              </Link>
            ) : activeTarget.view === 'host' ? (
              <>
                {matchedHost?.id || activeTarget.hostId ? (
                  <Link
                    href={buildHostDetailHref(
                      matchedHost?.id ?? activeTarget.hostId!,
                    )}
                    data-testid='obs-sheet-open-host-detail'
                    className='inline-flex h-8 items-center gap-1.5 rounded-md border border-border/80 bg-background px-3 text-xs font-medium text-foreground transition-colors hover:bg-muted'
                  >
                    <span>{tObs('goHostDetail')}</span>
                    <ArrowUpRight className='size-3.5' aria-hidden />
                  </Link>
                ) : null}
                <Link
                  href={buildHostDashboardHref({
                    host: matchedHost?.id ?? activeTarget.hostId ?? activeTarget.hostName,
                    clusterId: activeTarget.clusterId,
                    range,
                    focus: 'disk',
                  })}
                  data-testid='obs-sheet-open-dashboard'
                  className='inline-flex h-8 items-center gap-1.5 rounded-md border border-border/80 bg-secondary px-3 text-xs font-medium text-foreground transition-colors hover:bg-muted'
                >
                  <span>{tObs('openInDashboard')}</span>
                  <ArrowUpRight className='size-3.5' aria-hidden />
                </Link>
              </>
            ) : (
              <Link
                href={buildAlertsHref({
                  clusterId: activeTarget.clusterId,
                  status: 'firing',
                })}
                data-testid='obs-sheet-open-alert-center'
                className='inline-flex h-8 items-center gap-1.5 rounded-md border border-border/80 bg-secondary px-3 text-xs font-medium text-foreground transition-colors hover:bg-muted'
              >
                <span>{tObs('goAlertCenter')}</span>
                <ArrowUpRight className='size-3.5' aria-hidden />
              </Link>
            )}
          </SheetFooter>
        ) : null}
      </SheetContent>
    </Sheet>
  );
}
