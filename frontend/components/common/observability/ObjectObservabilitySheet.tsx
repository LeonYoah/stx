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
import {useLocale, useTranslations} from 'next-intl';
import {ArrowLeft, ArrowUpRight, RefreshCw} from 'lucide-react';
import {Button} from '@/components/arc/button/button';
import {LineChart} from '@/components/arc/line-chart/line-chart';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {Skeleton} from '@/components/arc/skeleton/skeleton';
import {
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
  type LineChartWindow,
  type NamedSeries,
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
import {createAxisTickFormatter, formatDateTimeMinuteTz} from '@/lib/timezone';
import {cn} from '@/lib/utils';
import {ObservabilityEmptyCard} from './ObservabilityEmptyCard';
import {
  allocateMemorySeriesColors,
  buildMemoryBytesChart,
  formatByteTick,
  formatCoresTick,
  formatPercentTick,
  formatUsedOfLimit,
  latestSeriesValue,
  type MemoryDisplayMode,
} from './memory-chart';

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

function matchesInstance(candidate: string, target: string): boolean {
  const c = candidate.trim().toLowerCase();
  const t = target.trim().toLowerCase();
  if (!c || !t) {
    return false;
  }
  return c === t || c.includes(t) || t.includes(c);
}

function findHostEntry(
  hosts: HomeHostEntry[],
  hostId?: number,
  hostName?: string,
): HomeHostEntry | null {
  if (hostId && hostId > 0) {
    return hosts.find((entry) => entry.id === hostId) ?? null;
  }
  const target = (hostName ?? '').trim().toLowerCase();
  if (!target) {
    return null;
  }
  return (
    hosts.find(
      (entry) =>
        entry.name.trim().toLowerCase() === target ||
        entry.ip.trim().toLowerCase() === target,
    ) ?? null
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
  const [memMode, setMemMode] = useState<MemoryDisplayMode>('percent');

  const [clusterData, setClusterData] = useState<HomeClusterDashboard | null>(null);
  const [detailData, setDetailData] = useState<HomeClusterDetail | null>(null);
  const [hostData, setHostData] = useState<HomeHostDashboard | null>(null);
  const [alerts, setAlerts] = useState<AlertInstance[]>([]);
  const [loading, setLoading] = useState(false);
  const [refreshing, setRefreshing] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const mountedRef = useRef(true);
  const requestIdRef = useRef(0);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  useEffect(() => {
    if (open && target) {
      setActiveTarget(target);
      setReturnAlertsTarget(null);
      setError(null);
    }
  }, [open, target]);

  const loadViewData = useCallback(
    async (silent = false) => {
      if (!open || !activeTarget) {
        return;
      }
      const reqId = ++requestIdRef.current;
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
          if (!mountedRef.current || requestIdRef.current !== reqId) {
            return;
          }
          setClusterData(clustersRes);
          setDetailData(detailRes);
        } else if (activeTarget.view === 'host') {
          const hostsRes = await HomeService.getHosts({
            cluster_id: activeTarget.clusterId,
            range,
          });
          if (!mountedRef.current || requestIdRef.current !== reqId) {
            return;
          }
          setHostData(hostsRes);
        } else {
          const res = await (
            services.monitoring?.getAlertInstances?.({
              cluster_id: activeTarget.clusterId
                ? String(activeTarget.clusterId)
                : undefined,
              status: 'firing',
              page: 1,
              page_size: 50,
            }) ?? Promise.resolve(null)
          );
          if (!mountedRef.current || requestIdRef.current !== reqId) {
            return;
          }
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
        if (!mountedRef.current || requestIdRef.current !== reqId) {
          return;
        }
        setError(err instanceof Error ? err.message : String(err));
      } finally {
        if (mountedRef.current && requestIdRef.current === reqId) {
          setLoading(false);
          setRefreshing(false);
        }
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

  const nodeCharts = useMemo(() => {
    if (!activeTarget || activeTarget.view !== 'node' || !clusterData) {
      return {
        mem: {data: [], series: []},
        memBytes: {data: [], series: []},
        cpu: {data: [], series: []},
        hasContainerMem: false,
      };
    }
    const filterByTarget = (
      seriesKey:
        | 'heap'
        | 'heap_used_bytes'
        | 'heap_max_bytes'
        | 'container_mem'
        | 'container_mem_bytes'
        | 'container_mem_limit_bytes'
        | 'cpu',
    ) =>
      (clusterData.series ?? []).filter(
        (item) =>
          item.key === seriesKey && matchesInstance(item.label, activeTarget.node),
      );

    const clusterWindow: LineChartWindow | undefined =
      Number.isFinite(clusterData.start_ms) &&
      Number.isFinite(clusterData.end_ms) &&
      clusterData.end_ms > clusterData.start_ms
        ? {
            startMs: clusterData.start_ms,
            endMs: clusterData.end_ms,
            stepSeconds: clusterData.step_seconds,
          }
        : undefined;
    const formatAxis = createAxisTickFormatter(clusterWindow);

    const containerMemMatching = activeTarget.isKubernetes
      ? filterByTarget('container_mem')
      : [];
    const heapMatching = filterByTarget('heap');
    const hasContainerMem = containerMemMatching.length > 0;
    const memSolidKeys = hasContainerMem
      ? [
          ...containerMemMatching.map((item, idx) => `container:${item.label}#${idx}`),
          ...heapMatching.map((item, idx) => `heap:${item.label}#${idx}`),
        ]
      : heapMatching.map((item, idx) => `heap:${item.label}#${idx}`);
    const memColors = allocateMemorySeriesColors(memSolidKeys);
    const memNamed: NamedSeries[] = hasContainerMem
      ? [
          ...containerMemMatching.map((item, idx) => ({
            key: `container:${item.label}`,
            name: tObs('charts.containerMemSeries'),
            points: item.points,
            color: memColors.get(`container:${item.label}#${idx}`),
          })),
          ...heapMatching.map((item, idx) => ({
            key: `heap:${item.label}`,
            name: tObs('charts.jvmHeapSeries'),
            points: item.points,
            color: memColors.get(`heap:${item.label}#${idx}`),
          })),
        ]
      : heapMatching.map((item, idx) => ({
          key: item.label,
          name: item.label,
          points: item.points,
          color: memColors.get(`heap:${item.label}#${idx}`),
        }));
    const memChart = toLineChartData(
      memNamed,
      formatLabel,
      formatAxis,
      undefined,
      clusterWindow,
    );
    if (memChart.data.length > 0) {
      memChart.series.push({
        key: '__warning',
        label: tObs('charts.warningLine'),
        dashed: true,
        color: 'var(--warning)',
      });
      memChart.data = memChart.data.map((datum) => ({
        ...datum,
        values: {...datum.values, __warning: 80},
      }));
    }

    const memBytes = buildMemoryBytesChart({
      containerUsed: activeTarget.isKubernetes
        ? filterByTarget('container_mem_bytes')
        : [],
      containerLimit: activeTarget.isKubernetes
        ? filterByTarget('container_mem_limit_bytes')
        : [],
      heapUsed: filterByTarget('heap_used_bytes'),
      heapMax: filterByTarget('heap_max_bytes'),
      labels: {
        containerUsed: tObs('charts.containerMemSeries'),
        containerLimit: tObs('charts.containerMemLimitSeries'),
        heapUsed: tObs('charts.jvmHeapUsedSeries'),
        heapMax: tObs('charts.jvmHeapMaxSeries'),
      },
      formatLabel,
      formatAxis,
      singleTarget: true,
      window: clusterWindow,
    });

    const cpuNamed: NamedSeries[] = filterByTarget('cpu').map((item) => ({
      key: item.label,
      name: item.label,
      points: item.points,
      color: TREND_COLORS.cpu,
    }));
    const cpuChart = toLineChartData(
      cpuNamed,
      formatLabel,
      formatAxis,
      undefined,
      clusterWindow,
    );

    return {
      mem: memChart,
      memBytes,
      cpu: cpuChart,
      hasContainerMem,
    };
  }, [activeTarget, clusterData, tObs]);

  const nodeSummary = useMemo(() => {
    if (!activeTarget || activeTarget.view !== 'node') {
      return null;
    }
    const filterSeries = (key: string) =>
      (clusterData?.series ?? []).filter(
        (s) => s.key === key && matchesInstance(s.label, activeTarget.node),
      );
    const matchedNode = (clusterData?.nodes ?? []).find((n) =>
      matchesInstance(n.instance, activeTarget.node),
    );
    const heapUsedBytes =
      matchedNode?.heap_used_bytes ??
      latestSeriesValue(filterSeries('heap_used_bytes'));
    const heapMaxBytes =
      matchedNode?.heap_max_bytes ??
      latestSeriesValue(filterSeries('heap_max_bytes'));

    if (activeTarget.isKubernetes) {
      const res = activeTarget.k8sResource;
      const heapSeries = filterSeries('heap');
      const jvmHeapPct =
        matchedNode?.heap_percent !== undefined
          ? matchedNode.heap_percent
          : heapSeries.length > 0 && heapSeries[0].points.length > 0
            ? heapSeries[0].points[heapSeries[0].points.length - 1][1]
            : undefined;
      const containerUsedBytes =
        res?.memory_working_set_bytes ??
        matchedNode?.container_mem_bytes ??
        latestSeriesValue(filterSeries('container_mem_bytes'));
      const containerLimitBytes =
        res?.memory_limit_bytes ??
        matchedNode?.container_mem_limit_bytes ??
        latestSeriesValue(filterSeries('container_mem_limit_bytes'));
      const containerMemPct =
        containerUsedBytes !== undefined &&
        containerLimitBytes !== undefined &&
        containerLimitBytes > 0
          ? (containerUsedBytes / containerLimitBytes) * 100
          : latestSeriesValue(filterSeries('container_mem'));
      const items: {label: string; value: string; subValue?: string}[] = [
        {
          label: tObs('summary.containerMemUsage'),
          value:
            containerMemPct !== undefined
              ? `${Math.round(containerMemPct)}%`
              : containerUsedBytes !== undefined
                ? formatBytes(containerUsedBytes)
                : '-',
          subValue: formatUsedOfLimit(containerUsedBytes, containerLimitBytes),
        },
        {
          label: tObs('summary.jvmHeapUsage'),
          value:
            jvmHeapPct !== undefined
              ? `${Math.round(jvmHeapPct)}%`
              : heapUsedBytes !== undefined
                ? formatBytes(heapUsedBytes)
                : '-',
          subValue: formatUsedOfLimit(heapUsedBytes, heapMaxBytes),
        },
        {
          label: tObs('summary.cpuUsage'),
          value: res
            ? res.cpu_limit_cores > 0
              ? `${Math.round((res.cpu_usage_cores / res.cpu_limit_cores) * 100)}%`
              : `${res.cpu_usage_cores.toFixed(2)}c`
            : '-',
          subValue:
            res && res.cpu_limit_cores > 0
              ? `${res.cpu_usage_cores.toFixed(2)} / ${res.cpu_limit_cores} c`
              : undefined,
        },
        {
          label: tObs('summary.restarts'),
          value: String(activeTarget.restarts ?? 0),
        },
      ];
      return {items};
    }
    const oldGenSeries = detailData?.panels
      ?.find((p) => p.key === 'heap_pools')
      ?.series.find(
        (s) =>
          matchesInstance(s.instance, activeTarget.node) &&
          s.label.toLowerCase().includes('old'),
      );
    const gcSeries = filterSeries('gc');
    const restartEvents = (detailData?.events ?? []).filter(
      (e) =>
        e.kind === 'node_restart' &&
        matchesInstance(e.label, activeTarget.node),
    ).length;
    const items: {label: string; value: string; subValue?: string}[] = [
      {
        label: tObs('summary.oldGen'),
        value: oldGenSeries
          ? formatBytes(latestValue(oldGenSeries.points))
          : matchedNode?.heap_percent !== undefined
            ? `${Math.round(matchedNode.heap_percent)}%`
            : '-',
        subValue: formatUsedOfLimit(heapUsedBytes, heapMaxBytes),
      },
      {
        label: tObs('summary.fullGc'),
        value:
          gcSeries.length > 0
            ? `${latestValue(gcSeries[0].points).toFixed(2)}%`
            : '-',
      },
      {
        label: tObs('summary.restarts'),
        value: String(activeTarget.restarts ?? restartEvents),
      },
    ];
    return {items};
  }, [activeTarget, clusterData, detailData, tObs]);

  const matchedHost = useMemo(() => {
    if (!activeTarget || activeTarget.view !== 'host' || !hostData) {
      return null;
    }
    return findHostEntry(
      hostData.hosts,
      activeTarget.hostId,
      activeTarget.hostName,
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

    const hostWindow: LineChartWindow | undefined =
      hostData &&
      Number.isFinite(hostData.start_ms) &&
      Number.isFinite(hostData.end_ms) &&
      hostData.end_ms > hostData.start_ms
        ? {
            startMs: hostData.start_ms,
            endMs: hostData.end_ms,
            stepSeconds: hostData.step_seconds,
          }
        : undefined;
    const formatAxis = createAxisTickFormatter(hostWindow);

    const diskChart = toLineChartData(
      (diskPanel?.series ?? []).map((entry) => ({
        key: entry.label,
        name: entry.label,
        points: entry.points,
        color: TREND_COLORS.read,
      })),
      formatLabel,
      formatAxis,
      undefined,
      hostWindow,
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
      undefined,
      hostWindow,
    );
    return {
      disk: diskChart,
      fds: fdChart,
      rootFs: rootEntry ? `${Math.round(latestValue(rootEntry.points))}%` : '-',
      inode: rootInode ? `${Math.round(latestValue(rootInode.points))}%` : '-',
      tcp: tcpSeries ? formatCompactNumber(latestValue(tcpSeries.points)) : '-',
    };
  }, [hostData, matchedHost]);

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
            <div className='space-y-4' data-testid='obs-sheet-node-view'>
              <div className='flex items-center justify-end'>{rangeControl}</div>

              {error && !clusterData ? (
                <ObservabilityEmptyCard
                  kind='error'
                  errorDetail={error}
                  onRetry={() => void loadViewData(false)}
                  heightClass='h-[200px]'
                />
              ) : loading && !clusterData ? (
                <div className='space-y-3'>
                  <Skeleton className='h-[176px] w-full rounded-lg' />
                  <Skeleton className='h-[176px] w-full rounded-lg' />
                </div>
              ) : clusterData?.source === 'none' ? (
                <ObservabilityEmptyCard
                  kind='tsdb_unavailable'
                  heightClass='h-[200px]'
                />
              ) : nodeCharts.mem.data.length === 0 &&
                nodeCharts.memBytes.data.length === 0 &&
                nodeCharts.cpu.data.length === 0 ? (
                <ObservabilityEmptyCard
                  kind='waiting_samples'
                  heightClass='h-[200px]'
                />
              ) : (
                <>
                  {nodeSummary ? (
                    <div
                      className={cn(
                        'grid gap-2.5',
                        nodeSummary.items.length === 4 ? 'grid-cols-2' : 'grid-cols-3',
                      )}
                    >
                      {nodeSummary.items.map((item) => (
                        <div
                          key={item.label}
                          className='min-w-0 rounded-md bg-muted/35 px-3 py-2.5'
                        >
                          <div className='truncate text-[11px] text-muted-foreground'>
                            {item.label}
                          </div>
                          <div className='mt-1 font-mono text-sm font-semibold text-foreground tabular-nums'>
                            {item.value}
                          </div>
                          {item.subValue ? (
                            <div className='mt-0.5 truncate font-mono text-[11px] text-muted-foreground tabular-nums'>
                              {item.subValue}
                            </div>
                          ) : null}
                        </div>
                      ))}
                    </div>
                  ) : null}

                  <section
                    className='space-y-2 border-t-[0.5px] border-border/80 pt-4'
                    data-testid='obs-sheet-node-memory-chart'
                  >
                    {(() => {
                      const hasBytes = nodeCharts.memBytes.data.length > 0;
                      const effectiveMode: MemoryDisplayMode =
                        memMode === 'bytes' && hasBytes ? 'bytes' : 'percent';
                      const chartTitle = nodeCharts.hasContainerMem
                        ? tObs('charts.containerAndHeapTitle')
                        : tObs('charts.heapTitle');
                      const chartData =
                        effectiveMode === 'bytes'
                          ? nodeCharts.memBytes
                          : nodeCharts.mem;
                      return (
                        <>
                          <div className='flex flex-wrap items-center justify-between gap-2'>
                            <h4 className='text-xs font-medium text-foreground'>
                              {chartTitle}
                            </h4>
                            {hasBytes ? (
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
                                    testId: 'obs-sheet-memory-mode-percent',
                                  },
                                  {
                                    value: 'bytes',
                                    label: tObs('charts.modeActual'),
                                    testId: 'obs-sheet-memory-mode-bytes',
                                  },
                                ]}
                              />
                            ) : (
                              <span className='text-[11px] text-muted-foreground tabular-nums'>
                                %
                              </span>
                            )}
                          </div>
                          <LineChart
                            label={chartTitle}
                            unit={effectiveMode === 'bytes' ? '' : '%'}
                            data={chartData.data}
                            series={chartData.series}
                            height={160}
                            emptyLabel={tObs('charts.empty')}
                            clearLabel={tObs('charts.legendClear')}
                            resetLabel={tObs('charts.legendAll')}
                            categoryLabel={tObs('charts.time')}
                            formatValue={(value) =>
                              effectiveMode === 'bytes'
                                ? formatBytes(value)
                                : value.toFixed(1)
                            }
                            formatTick={
                              effectiveMode === 'bytes'
                                ? formatByteTick
                                : formatPercentTick
                            }
                          />
                        </>
                      );
                    })()}
                  </section>

                  <section
                    className='space-y-2 border-t-[0.5px] border-border/80 pt-4'
                    data-testid='obs-sheet-node-cpu-chart'
                  >
                    <div className='flex items-baseline justify-between gap-2'>
                      <h4 className='text-xs font-medium text-foreground'>
                        {tObs('charts.cpuTitle')}
                      </h4>
                      <span className='text-[11px] text-muted-foreground tabular-nums'>
                        {tClusterTab('charts.cpuUnit')}
                      </span>
                    </div>
                    <LineChart
                      label={tObs('charts.cpuTitle')}
                      data={nodeCharts.cpu.data}
                      series={nodeCharts.cpu.series}
                      height={160}
                      emptyLabel={tObs('charts.empty')}
                      clearLabel={tObs('charts.legendClear')}
                      resetLabel={tObs('charts.legendAll')}
                      categoryLabel={tObs('charts.time')}
                      formatValue={(value) => value.toFixed(2)}
                      formatTick={formatCoresTick}
                    />
                  </section>
                </>
              )}
            </div>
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
                      formatValue={(value) => value.toFixed(1)}
                      formatTick={formatPercentTick}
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
                  focus: activeTarget.metric ?? 'mem',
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
