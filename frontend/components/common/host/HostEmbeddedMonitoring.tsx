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
import {useTranslations} from 'next-intl';
import {ArrowUpRight, RefreshCw} from 'lucide-react';
import {LineChart} from '@/components/arc/line-chart/line-chart';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {Skeleton} from '@/components/arc/skeleton/skeleton';
import {SoftChip} from '@/components/common/layout';
import layout from '@/components/common/layout/list-detail.module.css';
import {
  formatBytes,
  formatCompactNumber,
} from '@/components/common/dashboard/dashboard-format';
import {TrendSection} from '@/components/common/sync/job-detail/MetricsTrendView';
import {
  TREND_COLORS,
  colorByName,
  toLineChartData,
  type LineChartWindow,
} from '@/components/common/sync/job-detail/metrics-trend-data';
import {
  formatByteTick,
  formatPercentTick,
} from '@/components/common/observability/memory-chart';
import {ObservabilityEmptyCard} from '@/components/common/observability/ObservabilityEmptyCard';
import {
  ObjectObservabilitySheet,
  type ObservabilitySheetTarget,
} from '@/components/common/observability/ObjectObservabilitySheet';
import {
  EMBEDDED_OBSERVABILITY_RANGES,
  buildClusterDetailHref,
  buildHostDashboardHref,
  type EmbeddedObservabilityRange,
} from '@/lib/observability-links';
import services from '@/lib/services';
import {
  HomeService,
  type HomeDetailPanel,
  type HomeHostDashboard,
  type HomeHostEntry,
} from '@/lib/services/dashboard';
import {HostType, type HostInfo} from '@/lib/services/host/types';
import {createAxisTickFormatter, formatDateTimeMinuteTz} from '@/lib/timezone';

const POLL_MS = 30_000;

const formatLabel = (ts: number) => formatDateTimeMinuteTz(ts);

export function HostEmbeddedMonitoring({host}: {host: HostInfo}) {
  const tObs = useTranslations('observability');
  const [range, setRange] = useState<EmbeddedObservabilityRange>('1h');
  const [hostDashboard, setHostDashboard] = useState<HomeHostDashboard | null>(
    null,
  );
  const [deployedClusters, setDeployedClusters] = useState<
    {id: number; name: string}[]
  >([]);
  const [firingAlertCount, setFiringAlertCount] = useState(0);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [sheetTarget, setSheetTarget] =
    useState<ObservabilitySheetTarget | null>(null);
  const mountedRef = useRef(true);
  const requestIdRef = useRef(0);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const loadMetrics = useCallback(
    async (silent = false) => {
      const reqId = ++requestIdRef.current;
      if (silent) {
        setRefreshing(true);
      } else {
        setLoading(true);
      }
      setError(null);
      try {
        const res = await HomeService.getHosts({range});
        if (!mountedRef.current || requestIdRef.current !== reqId) {
          return;
        }
        setHostDashboard(res);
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
    [range],
  );

  useEffect(() => {
    void loadMetrics(hostDashboard !== null);
    const timer = window.setInterval(() => {
      void loadMetrics(true);
    }, POLL_MS);
    return () => window.clearInterval(timer);
    // eslint-disable-next-line react-hooks/exhaustive-deps -- re-fetch when host or range changes
  }, [host.id, loadMetrics]);

  useEffect(() => {
    let alive = true;
    void Promise.all([
      (
        services.cluster?.getClustersSafe?.({current: 1, size: 100}) ??
        Promise.resolve(null)
      ).catch(() => null),
      HomeService.getClusters({range: '1h'}).catch(() => null),
    ]).then(([clustersRes, clusterDash]) => {
      if (!alive) {
        return;
      }
      const found = new Map<number, string>();
      if (clustersRes?.success && clustersRes.data) {
        for (const cluster of clustersRes.data.clusters ?? []) {
          if (cluster.k8s_host_id === host.id) {
            found.set(cluster.id, cluster.name);
          }
        }
      }
      const hostIp = (host.ip_address || '').trim();
      if (hostIp && clusterDash?.nodes) {
        for (const node of clusterDash.nodes) {
          const instanceHost = node.instance.split(':')[0]?.trim() ?? '';
          if (instanceHost === hostIp && node.cluster_id > 0) {
            found.set(node.cluster_id, node.cluster_name || `#${node.cluster_id}`);
          }
        }
      }
      setDeployedClusters(
        Array.from(found.entries()).map(([id, name]) => ({id, name})),
      );
    });

    void (
      services.monitoring?.getAlertInstances?.({
        status: 'firing',
        page: 1,
        page_size: 50,
      }) ?? Promise.resolve(null)
    )
      .then((res) => {
        if (!alive || !res) {
          return;
        }
        const hostNameLower = host.name.trim().toLowerCase();
        const hostIpLower = (host.ip_address || '').trim().toLowerCase();
        const count = (res.alerts ?? []).filter((item) => {
          const refHost = item.source_ref?.hostname?.trim().toLowerCase() ?? '';
          if (!refHost) {
            return false;
          }
          return (
            refHost === hostNameLower ||
            (Boolean(hostIpLower) && refHost === hostIpLower) ||
            refHost.includes(hostNameLower)
          );
        }).length;
        setFiringAlertCount(count);
      })
      .catch(() => undefined);

    return () => {
      alive = false;
    };
  }, [host.id, host.ip_address, host.name]);

  const matchedEntry = useMemo<HomeHostEntry | null>(() => {
    const entries = hostDashboard?.hosts ?? [];
    return (
      entries.find((item) => item.id === host.id) ??
      entries.find(
        (item) =>
          item.name.trim().toLowerCase() === host.name.trim().toLowerCase(),
      ) ??
      null
    );
  }, [host.id, host.name, hostDashboard]);

  const hostWindow = useMemo<LineChartWindow | undefined>(() => {
    if (
      !hostDashboard ||
      !Number.isFinite(hostDashboard.start_ms) ||
      !Number.isFinite(hostDashboard.end_ms) ||
      hostDashboard.end_ms <= hostDashboard.start_ms
    ) {
      return undefined;
    }
    return {
      startMs: hostDashboard.start_ms,
      endMs: hostDashboard.end_ms,
      stepSeconds: hostDashboard.step_seconds,
    };
  }, [hostDashboard]);
  const formatAxis = useMemo(
    () => createAxisTickFormatter(hostWindow),
    [hostWindow],
  );

  const charts = useMemo(() => {
    const empty = {data: [], series: []};
    if (!matchedEntry) {
      return {
        cpu: empty,
        memory: empty,
        disk: empty,
        fds: empty,
        diskIsBytes: false,
      };
    }
    const buildPanelChart = (
      panel: HomeDetailPanel | undefined,
      fallbackColor: string,
    ) => {
      const series = panel?.series ?? [];
      if (series.length === 0) {
        return empty;
      }
      const colors = colorByName(series.map((s) => s.label));
      return toLineChartData(
        series.map((s) => ({
          key: s.label,
          name: s.label,
          points: s.points,
          color: colors.get(s.label) ?? fallbackColor,
        })),
        formatLabel,
        formatAxis,
        undefined,
        hostWindow,
      );
    };
    const byKey = new Map(matchedEntry.panels.map((p) => [p.key, p]));
    const cpuPanel = byKey.get('cpu');
    const memPanel = byKey.get('memory') ?? byKey.get('mem');
    const diskPanel = byKey.get('disk_util') ?? byKey.get('fs_used');
    const fdPanel = byKey.get('fds');

    return {
      cpu: buildPanelChart(cpuPanel, TREND_COLORS.cpu),
      memory: buildPanelChart(memPanel, TREND_COLORS.memory),
      disk: buildPanelChart(diskPanel, TREND_COLORS.read),
      fds: buildPanelChart(fdPanel, TREND_COLORS.write),
      diskIsBytes: diskPanel?.unit === 'bytes',
    };
  }, [formatAxis, hostWindow, matchedEntry]);

  return (
    <section
      className={layout.detailSection}
      data-testid='host-embedded-monitoring'
    >
      <div className='mb-3 flex flex-wrap items-center justify-between gap-2'>
        <div className='flex items-center gap-2'>
          <h3 className={`${layout.sectionTitle} text-balance`}>
            {tObs('coreMonitoring')}
          </h3>
          {firingAlertCount > 0 ? (
            <button
              type='button'
              data-testid='host-header-alerts-badge'
              onClick={() =>
                setSheetTarget({
                  view: 'alerts',
                  hostId: host.id,
                  hostName: host.name,
                })
              }
              className='transition-opacity hover:opacity-85'
            >
              <SoftChip tone='rose' className='tabular-nums'>
                {tObs('alertBadge', {count: firingAlertCount})}
              </SoftChip>
            </button>
          ) : null}
          {refreshing ? (
            <RefreshCw
              className='size-3.5 animate-spin text-muted-foreground'
              aria-hidden
            />
          ) : null}
        </div>
        <div className='flex flex-wrap items-center gap-2'>
          <SegmentedControl
            label={tObs('rangeLabel')}
            value={range}
            onValueChange={(value) =>
              setRange(value as EmbeddedObservabilityRange)
            }
            options={EMBEDDED_OBSERVABILITY_RANGES.map((item) => ({
              value: item,
              label: tObs(`range.${item}`),
            }))}
          />
          <Link
            href={buildHostDashboardHref({host: host.id, range})}
            data-testid='host-embedded-dashboard-link'
            className='inline-flex h-8 items-center gap-1 rounded-md border border-border/70 bg-background px-2.5 text-xs font-medium text-foreground transition-colors hover:bg-muted/60'
          >
            <span>{tObs('hostDashboard')}</span>
            <ArrowUpRight className='size-3.5' aria-hidden />
          </Link>
        </div>
      </div>

      {error && !hostDashboard ? (
        <ObservabilityEmptyCard
          kind='error'
          errorDetail={error}
          onRetry={() => void loadMetrics(false)}
          heightClass='h-[150px]'
        />
      ) : loading && !hostDashboard ? (
        <div className='grid gap-3'>
          <Skeleton className='h-[190px] w-full rounded-lg' />
          <Skeleton className='h-[190px] w-full rounded-lg' />
        </div>
      ) : hostDashboard?.source === 'none' ? (
        <ObservabilityEmptyCard
          kind='tsdb_unavailable'
          heightClass='h-[150px]'
        />
      ) : matchedEntry && !matchedEntry.metrics_supported ? (
        <ObservabilityEmptyCard
          kind={
            host.host_type === HostType.BARE_METAL
              ? 'agent_not_installed'
              : 'unsupported'
          }
          heightClass='h-[120px]'
        />
      ) : charts.cpu.data.length === 0 &&
        charts.memory.data.length === 0 &&
        charts.disk.data.length === 0 &&
        charts.fds.data.length === 0 ? (
        <ObservabilityEmptyCard
          kind='waiting_samples'
          heightClass='h-[150px]'
        />
      ) : (
        <div className='grid gap-3 lg:grid-cols-2'>
          <div data-testid='host-chart-cpu'>
            <TrendSection title={tObs('charts.hostCpu')} unit='%'>
              <LineChart
                label={tObs('charts.hostCpu')}
                unit='%'
                data={charts.cpu.data}
                series={charts.cpu.series}
                height={150}
                emptyLabel={tObs('charts.empty')}
                clearLabel={tObs('charts.legendClear')}
                resetLabel={tObs('charts.legendAll')}
                categoryLabel={tObs('charts.time')}
                formatValue={(value) => value.toFixed(1)}
                formatTick={formatPercentTick}
              />
            </TrendSection>
          </div>

          <div data-testid='host-chart-memory'>
            <TrendSection title={tObs('charts.hostMemory')}>
              <LineChart
                label={tObs('charts.hostMemory')}
                data={charts.memory.data}
                series={charts.memory.series}
                height={150}
                emptyLabel={tObs('charts.empty')}
                clearLabel={tObs('charts.legendClear')}
                resetLabel={tObs('charts.legendAll')}
                categoryLabel={tObs('charts.time')}
                formatValue={(value) => formatBytes(value)}
                formatTick={formatByteTick}
              />
            </TrendSection>
          </div>

          {charts.disk.data.length > 0 ? (
            <div data-testid='host-chart-disk'>
              <TrendSection
                title={tObs('charts.hostDisk')}
                unit={charts.diskIsBytes ? undefined : '%'}
              >
                <LineChart
                  label={tObs('charts.hostDisk')}
                  unit={charts.diskIsBytes ? '' : '%'}
                  data={charts.disk.data}
                  series={charts.disk.series}
                  height={150}
                  emptyLabel={tObs('charts.empty')}
                  clearLabel={tObs('charts.legendClear')}
                  resetLabel={tObs('charts.legendAll')}
                  categoryLabel={tObs('charts.time')}
                  formatValue={(value) =>
                    charts.diskIsBytes
                      ? formatBytes(value)
                      : value.toFixed(1)
                  }
                  formatTick={
                    charts.diskIsBytes ? formatByteTick : formatPercentTick
                  }
                />
              </TrendSection>
            </div>
          ) : null}

          {charts.fds.data.length > 0 ? (
            <div data-testid='host-chart-fds'>
              <TrendSection title={tObs('charts.hostFd')}>
                <LineChart
                  label={tObs('charts.hostFd')}
                  data={charts.fds.data}
                  series={charts.fds.series}
                  height={150}
                  emptyLabel={tObs('charts.empty')}
                  clearLabel={tObs('charts.legendClear')}
                  resetLabel={tObs('charts.legendAll')}
                  categoryLabel={tObs('charts.time')}
                  formatValue={(value) => formatCompactNumber(value)}
                />
              </TrendSection>
            </div>
          ) : null}
        </div>
      )}

      {deployedClusters.length > 0 ? (
        <div
          className='mt-3 flex flex-wrap items-center gap-1.5 text-xs'
          data-testid='host-deployed-clusters'
        >
          <span className='text-muted-foreground'>
            {tObs('summary.deployedClusters')}
          </span>
          {deployedClusters.map((cluster) => (
            <Link
              key={cluster.id}
              href={buildClusterDetailHref(cluster.id)}
              className='inline-flex items-center gap-1 rounded-md border border-border/70 bg-muted/35 px-2 py-0.5 text-xs font-medium text-foreground transition-colors hover:bg-muted/70'
            >
              <span>{cluster.name}</span>
              <ArrowUpRight className='size-3 opacity-60' aria-hidden />
            </Link>
          ))}
        </div>
      ) : null}

      <ObjectObservabilitySheet
        open={sheetTarget !== null}
        target={sheetTarget}
        onOpenChange={(open) => {
          if (!open) {
            setSheetTarget(null);
          }
        }}
      />
    </section>
  );
}
