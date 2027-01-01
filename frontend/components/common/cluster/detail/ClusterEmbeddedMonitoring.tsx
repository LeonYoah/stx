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
import {
  CompositionChart,
  type CompositionChartSeries,
} from '@/components/charts/composition-chart';
import {
  NeutralChip,
  SoftChip,
} from '@/components/common/layout';
import {formatBytes} from '@/components/common/dashboard/dashboard-format';
import {TrendSection} from '@/components/common/sync/job-detail/MetricsTrendView';
import {
  TREND_COLORS,
  colorByName,
  colorByTable,
  latestValue,
  toLineChartData,
  type LineChartWindow,
  type NamedSeries,
} from '@/components/common/sync/job-detail/metrics-trend-data';
import {ObservabilityEmptyCard} from '@/components/common/observability/ObservabilityEmptyCard';
import type {ObservabilitySheetTarget} from '@/components/common/observability/ObjectObservabilitySheet';
import {
  allocateMemorySeriesColors,
  buildMemoryBytesChart,
  formatByteTick,
  formatCoresTick,
  formatPercentTick,
  formatUsedOfLimit,
  latestSeriesValue,
  type MemoryDisplayMode,
} from '@/components/common/observability/memory-chart';
import {getClusterCapabilitiesFromCluster} from '@/lib/cluster-capabilities';
import {
  EMBEDDED_OBSERVABILITY_RANGES,
  buildClusterDashboardHref,
  buildJobsDashboardHref,
  type EmbeddedObservabilityRange,
} from '@/lib/observability-links';
import services from '@/lib/services';
import type {
  ClusterInfo,
  K8sAppRunInfo,
  K8sPodInfo,
  NodeInfo,
} from '@/lib/services/cluster/types';
import {
  HomeService,
  type HomeClusterDashboard,
  type HomeDashboardSeries,
} from '@/lib/services/dashboard';
import type {
  K8sContainerResource,
  K8sResourceSnapshot,
} from '@/lib/services/monitoring/types';
import type {SyncJobInstance} from '@/lib/services/sync';
import {
  createAxisTickFormatter,
  formatCompositionPeriods,
  formatDateTimeMinuteTz,
} from '@/lib/timezone';
import {cn} from '@/lib/utils';

const POLL_MS = 30_000;
const WARNING_PERCENT = 80;
const DAY_MS = 24 * 60 * 60 * 1000;
const BUCKET_COUNT = 8;

const formatLabel = (ts: number) => formatDateTimeMinuteTz(ts);

interface K8sSamplePod {
  key: string;
  cpu_cores: number;
  memory_bytes: number;
}

interface K8sSamplePoint {
  ts: number;
  cpu_cores: number;
  memory_bytes: number;
  pods: K8sSamplePod[];
}

function parseK8sJobSamples(job: SyncJobInstance | null): K8sSamplePoint[] {
  const rawSummary = (job?.result_preview as Record<string, unknown> | undefined)?.[
    'k8s_resource_summary'
  ];
  if (!rawSummary || typeof rawSummary !== 'object') {
    return [];
  }
  const rawSamples = (rawSummary as Record<string, unknown>)['samples'];
  if (!Array.isArray(rawSamples)) {
    return [];
  }
  const out: K8sSamplePoint[] = [];
  for (const item of rawSamples) {
    if (!item || typeof item !== 'object') {
      continue;
    }
    const obj = item as Record<string, unknown>;
    const ts = Date.parse(String(obj.ts || ''));
    if (!Number.isFinite(ts) || ts <= 0) {
      continue;
    }
    const pods: K8sSamplePod[] = Array.isArray(obj.pods)
      ? obj.pods
          .filter((p): p is Record<string, unknown> => Boolean(p && typeof p === 'object'))
          .map((p) => ({
            key: String(p.key || ''),
            cpu_cores: Number(p.cpu_cores) || 0,
            memory_bytes: Number(p.memory_bytes) || 0,
          }))
          .filter((p) => Boolean(p.key))
      : [];
    out.push({
      ts,
      cpu_cores: Number(obj.cpu_cores) || 0,
      memory_bytes: Number(obj.memory_bytes) || 0,
      pods,
    });
  }
  return out.sort((a, b) => a.ts - b.ts);
}

function resolveRunOutcome(run: K8sAppRunInfo): 'success' | 'failed' | 'other' {
  const raw = String(run.k8s_state || run.status || run.phase || '')
    .trim()
    .toUpperCase();
  if (raw === 'SUCCEEDED' || raw === 'SUCCESS' || raw === 'COMPLETED' || raw === 'FINISHED') {
    return 'success';
  }
  if (raw === 'FAILED' || raw === 'ERROR') {
    return 'failed';
  }
  return 'other';
}

function buildLineWithWarning(
  items: HomeDashboardSeries[],
  colors: Map<string, string>,
  fallbackColor: string,
  formatAxis: (ts: number) => string,
  window?: LineChartWindow,
  warningLabel?: string,
) {
  const named: NamedSeries[] = items.map((item) => ({
    key: item.label,
    name: item.label,
    points: item.points,
    color: colors.get(item.label) ?? fallbackColor,
  }));
  const chart = toLineChartData(named, formatLabel, formatAxis, undefined, window);
  if (warningLabel && chart.data.length > 0) {
    chart.series.push({
      key: '__warning',
      label: warningLabel,
      dashed: true,
      color: 'var(--warning)',
    });
    chart.data = chart.data.map((datum) => ({
      ...datum,
      values: {...datum.values, __warning: WARNING_PERCENT},
    }));
  }
  return chart;
}

export function ClusterEmbeddedMonitoring({
  cluster,
  nodes,
  k8sPods,
  onOpenSheet,
  variant = 'card',
}: {
  cluster: ClusterInfo;
  nodes: NodeInfo[];
  k8sPods?: K8sPodInfo[];
  onOpenSheet?: (target: ObservabilitySheetTarget) => void;
  variant?: 'card' | 'section';
}) {
  const tObs = useTranslations('observability');
  const caps = getClusterCapabilitiesFromCluster(cluster);
  const [range, setRange] = useState<EmbeddedObservabilityRange>('1h');
  const [memMode, setMemMode] = useState<MemoryDisplayMode>('percent');

  const [clusterMetrics, setClusterMetrics] = useState<HomeClusterDashboard | null>(null);
  const [k8sResources, setK8sResources] = useState<K8sResourceSnapshot | null>(null);
  const [appRuns, setAppRuns] = useState<K8sAppRunInfo[] | null>(null);
  const [sourceJob, setSourceJob] = useState<SyncJobInstance | null>(null);
  const [loading, setLoading] = useState(true);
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

  const loadData = useCallback(
    async (silent = false) => {
      const reqId = ++requestIdRef.current;
      if (silent) {
        setRefreshing(true);
      } else {
        setLoading(true);
      }
      setError(null);
      try {
        if (caps.isK8sAppTemplate) {
          const runs = await (
            services.cluster?.listK8sApplications?.(cluster.id) ??
            Promise.resolve([])
          );
          if (!mountedRef.current || requestIdRef.current !== reqId) {
            return;
          }
          setAppRuns(Array.isArray(runs) ? runs : []);
        } else if (caps.isK8sAppInstance) {
          const [snap, job] = await Promise.all([
            (
              services.monitoring?.getClusterK8sResources?.(cluster.id) ??
              Promise.resolve(null)
            ).catch(() => null),
            cluster.source_job_instance_id
              ? (
                  services.sync?.getJob?.(cluster.source_job_instance_id) ??
                  Promise.resolve(null)
                ).catch(() => null)
              : Promise.resolve(null),
          ]);
          if (!mountedRef.current || requestIdRef.current !== reqId) {
            return;
          }
          setK8sResources(snap);
          setSourceJob(job);
        } else if (caps.isK8sSession) {
          const [metrics, snap] = await Promise.all([
            HomeService.getClusters({cluster_id: cluster.id, range}),
            (
              services.monitoring?.getClusterK8sResources?.(cluster.id) ??
              Promise.resolve(null)
            ).catch(() => null),
          ]);
          if (!mountedRef.current || requestIdRef.current !== reqId) {
            return;
          }
          setClusterMetrics(metrics);
          setK8sResources(snap);
        } else {
          const metrics = await HomeService.getClusters({
            cluster_id: cluster.id,
            range,
          });
          if (!mountedRef.current || requestIdRef.current !== reqId) {
            return;
          }
          setClusterMetrics(metrics);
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
    [
      caps.isK8sAppInstance,
      caps.isK8sAppTemplate,
      caps.isK8sSession,
      cluster.id,
      cluster.source_job_instance_id,
      range,
    ],
  );

  useEffect(() => {
    const hasExisting =
      clusterMetrics !== null ||
      appRuns !== null ||
      k8sResources !== null ||
      sourceJob !== null;
    void loadData(hasExisting);
    const timer = window.setInterval(() => {
      void loadData(true);
    }, POLL_MS);
    return () => window.clearInterval(timer);
    // eslint-disable-next-line react-hooks/exhaustive-deps -- re-fetch on cluster/range/archetype changes
  }, [loadData]);

  const seriesByKey = useMemo(() => {
    const map = new Map<string, HomeDashboardSeries[]>();
    for (const item of clusterMetrics?.series ?? []) {
      map.set(item.key, [...(map.get(item.key) ?? []), item]);
    }
    return map;
  }, [clusterMetrics]);

  const nodeColors = useMemo(() => {
    const names = (clusterMetrics?.series ?? []).map((item) => item.label);
    return colorByName(names);
  }, [clusterMetrics]);

  const containerMemSeries = useMemo(
    () => seriesByKey.get('container_mem') ?? [],
    [seriesByKey],
  );

  const metricsWindow = useMemo<LineChartWindow | undefined>(() => {
    if (
      !clusterMetrics ||
      !Number.isFinite(clusterMetrics.start_ms) ||
      !Number.isFinite(clusterMetrics.end_ms) ||
      clusterMetrics.end_ms <= clusterMetrics.start_ms
    ) {
      return undefined;
    }
    return {
      startMs: clusterMetrics.start_ms,
      endMs: clusterMetrics.end_ms,
      stepSeconds: clusterMetrics.step_seconds,
    };
  }, [clusterMetrics]);
  const metricsFormatAxis = useMemo(
    () => createAxisTickFormatter(metricsWindow),
    [metricsWindow],
  );

  const heapChart = useMemo(() => {
    const heapSeries = seriesByKey.get('heap') ?? [];
    if (caps.isK8sSession && containerMemSeries.length > 0) {
      const containerKeys = containerMemSeries.map(
        (item, idx) => `container:${item.label}#${item.cluster_id ?? idx}`,
      );
      const heapKeys = heapSeries.map(
        (item, idx) => `heap:${item.label}#${item.cluster_id ?? idx}`,
      );
      const colors = allocateMemorySeriesColors([...containerKeys, ...heapKeys]);
      const combined: NamedSeries[] = [
        ...containerMemSeries.map((item, idx) => ({
          key: `container:${item.label}`,
          name: `${item.label} · ${tObs('charts.containerMemSeries')}`,
          points: item.points,
          color: colors.get(containerKeys[idx]),
        })),
        ...heapSeries.map((item, idx) => ({
          key: `heap:${item.label}`,
          name: `${item.label} · ${tObs('charts.jvmHeapSeries')}`,
          points: item.points,
          color: colors.get(heapKeys[idx]),
        })),
      ];
      const chart = toLineChartData(
        combined,
        formatLabel,
        metricsFormatAxis,
        undefined,
        metricsWindow,
      );
      if (chart.data.length > 0) {
        chart.series.push({
          key: '__warning',
          label: tObs('charts.warningLine'),
          dashed: true,
          color: 'var(--warning)',
        });
        chart.data = chart.data.map((datum) => ({
          ...datum,
          values: {...datum.values, __warning: WARNING_PERCENT},
        }));
      }
      return chart;
    }
    return buildLineWithWarning(
      heapSeries,
      nodeColors,
      TREND_COLORS.memory,
      metricsFormatAxis,
      metricsWindow,
      tObs('charts.warningLine'),
    );
  }, [
    caps.isK8sSession,
    containerMemSeries,
    metricsFormatAxis,
    metricsWindow,
    seriesByKey,
    nodeColors,
    tObs,
  ]);

  const heapBytesChart = useMemo(
    () =>
      buildMemoryBytesChart({
        containerUsed: caps.isK8sSession
          ? (seriesByKey.get('container_mem_bytes') ?? [])
          : [],
        containerLimit: caps.isK8sSession
          ? (seriesByKey.get('container_mem_limit_bytes') ?? [])
          : [],
        heapUsed: seriesByKey.get('heap_used_bytes') ?? [],
        heapMax: seriesByKey.get('heap_max_bytes') ?? [],
        labels: {
          containerUsed: tObs('charts.containerMemSeries'),
          containerLimit: tObs('charts.containerMemLimitSeries'),
          heapUsed: tObs('charts.jvmHeapUsedSeries'),
          heapMax: tObs('charts.jvmHeapMaxSeries'),
        },
        formatLabel,
        formatAxis: metricsFormatAxis,
        nodeColors,
        window: metricsWindow,
      }),
    [caps.isK8sSession, metricsFormatAxis, metricsWindow, seriesByKey, nodeColors, tObs],
  );

  const cpuChart = useMemo(
    () =>
      buildLineWithWarning(
        seriesByKey.get('cpu') ?? [],
        nodeColors,
        TREND_COLORS.cpu,
        metricsFormatAxis,
        metricsWindow,
      ),
    [metricsFormatAxis, metricsWindow, seriesByKey, nodeColors],
  );

  const gcChart = useMemo(
    () =>
      buildLineWithWarning(
        seriesByKey.get('gc') ?? [],
        nodeColors,
        TREND_COLORS.read,
        metricsFormatAxis,
        metricsWindow,
      ),
    [metricsFormatAxis, metricsWindow, seriesByKey, nodeColors],
  );

  const peakStats = useMemo(() => {
    const metricNodes = clusterMetrics?.nodes ?? [];
    let peakHeapNode = '';
    let peakHeapVal: number | undefined;
    let peakHeapUsedBytes: number | undefined;
    let peakHeapMaxBytes: number | undefined;
    let peakCpuNode = '';
    let peakCpuVal: number | undefined;

    for (const node of metricNodes) {
      if (
        node.heap_percent !== undefined &&
        (peakHeapVal === undefined || node.heap_percent > peakHeapVal)
      ) {
        peakHeapVal = node.heap_percent;
        peakHeapNode = node.instance;
        peakHeapUsedBytes = node.heap_used_bytes;
        peakHeapMaxBytes = node.heap_max_bytes;
      }
      if (
        node.cpu_cores !== undefined &&
        (peakCpuVal === undefined || node.cpu_cores > peakCpuVal)
      ) {
        peakCpuVal = node.cpu_cores;
        peakCpuNode = node.instance;
      }
    }

    if (peakHeapVal === undefined) {
      for (const s of seriesByKey.get('heap') ?? []) {
        const val = latestValue(s.points);
        if (s.points.length > 0 && (peakHeapVal === undefined || val > peakHeapVal)) {
          peakHeapVal = val;
          peakHeapNode = s.label;
        }
      }
    }

    if (peakHeapUsedBytes === undefined && peakHeapNode) {
      peakHeapUsedBytes = latestSeriesValue(
        (seriesByKey.get('heap_used_bytes') ?? []).filter(
          (s) => s.label === peakHeapNode,
        ),
      );
      peakHeapMaxBytes = latestSeriesValue(
        (seriesByKey.get('heap_max_bytes') ?? []).filter(
          (s) => s.label === peakHeapNode,
        ),
      );
    }

    if (peakCpuVal === undefined) {
      for (const s of seriesByKey.get('cpu') ?? []) {
        const val = latestValue(s.points);
        if (s.points.length > 0 && (peakCpuVal === undefined || val > peakCpuVal)) {
          peakCpuVal = val;
          peakCpuNode = s.label;
        }
      }
    }

    return {
      peakHeapNode,
      peakHeapVal,
      peakHeapUsedBytes,
      peakHeapMaxBytes,
      peakCpuNode,
      peakCpuVal,
    };
  }, [clusterMetrics, seriesByKey]);

  const k8sSummary = useMemo(() => {
    const containers = k8sResources?.result?.containers ?? [];
    const pvcs = k8sResources?.result?.pvcs ?? [];
    const pressures = (k8sResources?.result?.conditions ?? []).filter((c) => c.active);
    let peakPod: K8sContainerResource | null = null;
    let peakMemPercent: number | undefined;
    let peakMemPodName = '';
    for (const item of containers) {
      if (!peakPod || item.memory_working_set_bytes > peakPod.memory_working_set_bytes) {
        peakPod = item;
      }
      if (item.memory_limit_bytes > 0) {
        const pct = (item.memory_working_set_bytes / item.memory_limit_bytes) * 100;
        if (peakMemPercent === undefined || pct > peakMemPercent) {
          peakMemPercent = pct;
          peakMemPodName = item.pod_name;
        }
      }
    }
    const pvcUsed = pvcs.reduce((sum, p) => sum + p.used_bytes, 0);
    const pvcCap = pvcs.reduce((sum, p) => sum + p.capacity_bytes, 0);
    return {containers, peakPod, peakMemPercent, peakMemPodName, pvcUsed, pvcCap, pressures};
  }, [k8sResources]);

  const appTemplateStats = useMemo(() => {
    const runs = appRuns ?? [];
    const now = Date.now();
    const cutoff = now - DAY_MS;
    const recent = runs.filter((run) => {
      const ts = Date.parse(run.started_at || run.created_at || '');
      return Number.isFinite(ts) && ts >= cutoff;
    });
    const bucketMs = DAY_MS / BUCKET_COUNT;
    const succeededBuckets = Array.from({length: BUCKET_COUNT}, () => 0);
    const failedBuckets = Array.from({length: BUCKET_COUNT}, () => 0);
    const bucketEnds: number[] = [];
    for (let i = 0; i < BUCKET_COUNT; i += 1) {
      bucketEnds.push(cutoff + (i + 1) * bucketMs);
    }
    const periods = formatCompositionPeriods(bucketEnds, {
      startMs: cutoff,
      endMs: now,
    });

    let totalSuccess = 0;
    let totalFailed = 0;
    for (const run of recent) {
      const ts = Date.parse(run.started_at || run.created_at || '');
      const idx = Math.min(
        BUCKET_COUNT - 1,
        Math.max(0, Math.floor((ts - cutoff) / bucketMs)),
      );
      const outcome = resolveRunOutcome(run);
      if (outcome === 'failed') {
        failedBuckets[idx] += 1;
        totalFailed += 1;
      } else if (outcome === 'success') {
        succeededBuckets[idx] += 1;
        totalSuccess += 1;
      }
    }

    const compositionSeries: CompositionChartSeries[] = [];
    if (totalSuccess > 0) {
      compositionSeries.push({
        id: 'succeeded',
        name: tObs('charts.appSucceeded'),
        color: 'var(--success)',
        values: succeededBuckets,
      });
    }
    if (totalFailed > 0) {
      compositionSeries.push({
        id: 'failed',
        name: tObs('charts.appFailed'),
        color: 'var(--danger)',
        values: failedBuckets,
      });
    }

    return {
      total24h: recent.length,
      totalSuccess,
      totalFailed,
      periods,
      compositionSeries,
    };
  }, [appRuns, tObs]);

  const ephemeralCharts = useMemo(() => {
    const samples = parseK8sJobSamples(sourceJob);
    if (samples.length === 0) {
      return {mem: {data: [], series: []}, cpu: {data: [], series: []}};
    }
    const formatEphemeralAxis = createAxisTickFormatter({
      startMs: samples[0].ts,
      endMs: samples[samples.length - 1].ts,
    });
    const podKeys = Array.from(
      new Set(samples.flatMap((s) => s.pods.map((p) => p.key))),
    );
    if (podKeys.length === 0) {
      const mem = toLineChartData(
        [
          {
            key: 'memory',
            name: tObs('charts.podMemoryTitle'),
            points: samples.map((s) => [s.ts, s.memory_bytes / (1024 * 1024)]),
            color: TREND_COLORS.memory,
          },
        ],
        formatLabel,
        formatEphemeralAxis,
      );
      const cpu = toLineChartData(
        [
          {
            key: 'cpu',
            name: tObs('charts.podCpuTitle'),
            points: samples.map((s) => [s.ts, s.cpu_cores]),
            color: TREND_COLORS.cpu,
          },
        ],
        formatLabel,
        formatEphemeralAxis,
      );
      return {mem, cpu};
    }

    const palette = colorByTable(podKeys);
    const memSeries: NamedSeries[] = podKeys.map((key) => ({
      key,
      name: key,
      color: palette.get(key) ?? TREND_COLORS.memory,
      points: samples
        .map((s): [number, number] | null => {
          const found = s.pods.find((p) => p.key === key);
          return found ? [s.ts, found.memory_bytes / (1024 * 1024)] : null;
        })
        .filter((pt): pt is [number, number] => pt !== null),
    }));
    const cpuSeries: NamedSeries[] = podKeys.map((key) => ({
      key,
      name: key,
      color: palette.get(key) ?? TREND_COLORS.cpu,
      points: samples
        .map((s): [number, number] | null => {
          const found = s.pods.find((p) => p.key === key);
          return found ? [s.ts, found.cpu_cores] : null;
        })
        .filter((pt): pt is [number, number] => pt !== null),
    }));
    return {
      mem: toLineChartData(memSeries, formatLabel, formatEphemeralAxis),
      cpu: toLineChartData(cpuSeries, formatLabel, formatEphemeralAxis),
    };
  }, [sourceJob, tObs]);

  const openNodeSheet = (
    nodeLabel: string,
    metricChoice: 'mem' | 'cpu',
  ) => {
    if (!onOpenSheet || !nodeLabel) {
      return;
    }
    const matchedNode = nodes.find(
      (n) =>
        n.host_ip === nodeLabel.split(':')[0] ||
        n.host_name === nodeLabel,
    );
    const matchedPod = (k8sPods ?? []).find((p) => p.name === nodeLabel);
    const podRes = k8sSummary.containers.find((c) => c.pod_name === nodeLabel);
    onOpenSheet({
      view: 'node',
      clusterId: cluster.id,
      clusterName: cluster.name,
      node: nodeLabel,
      isKubernetes: caps.isKubernetes,
      nodeId: matchedNode?.id,
      podName: matchedPod?.name ?? (caps.isKubernetes ? nodeLabel : undefined),
      restarts: matchedPod?.restarts,
      k8sResource: podRes ?? null,
      metric: metricChoice,
    });
  };

  const onlineNodes = nodes.filter((n) => n.status === 'running').length;
  const headerActionHref = caps.isK8sAppTemplate
    ? buildJobsDashboardHref({clusterId: cluster.id})
    : caps.isK8sAppInstance && cluster.source_job_instance_id
      ? `/workbench?job=${cluster.source_job_instance_id}`
      : buildClusterDashboardHref({clusterId: cluster.id, range});
  const headerActionLabel = caps.isK8sAppTemplate
    ? tObs('jobsDashboard')
    : caps.isK8sAppInstance && cluster.source_job_instance_id
      ? tObs('openSourceJob')
      : tObs('expandDashboard');

  const showRangeSwitcher = !caps.isK8sAppTemplate && !caps.isK8sAppInstance;

  return (
    <div
      className={
        variant === 'section'
          ? 'space-y-3 border-b-[0.5px] border-border/80 pb-5'
          : 'rounded-(--radius-panel) border border-(--border) bg-card px-6 py-5'
      }
      data-testid='cluster-embedded-monitoring'
    >
      <div className='mb-4 flex flex-wrap items-center justify-between gap-2'>
        <div className='flex items-center gap-2'>
          <h3 className='text-sm font-semibold text-foreground text-balance'>
            {tObs('coreMonitoring')}
          </h3>
          {refreshing ? (
            <RefreshCw
              className='size-3.5 animate-spin text-muted-foreground'
              aria-hidden
            />
          ) : null}
        </div>
        <div className='flex flex-wrap items-center gap-2'>
          {showRangeSwitcher ? (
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
          ) : null}
          <Link
            href={headerActionHref}
            data-testid='cluster-embedded-dashboard-link'
            className='inline-flex h-8 items-center gap-1 rounded-md border border-border/70 bg-background px-2.5 text-xs font-medium text-foreground transition-colors hover:bg-muted/60'
          >
            <span>{headerActionLabel}</span>
            <ArrowUpRight className='size-3.5' aria-hidden />
          </Link>
        </div>
      </div>

      {error && !clusterMetrics && !appRuns && !k8sResources && !sourceJob ? (
        <ObservabilityEmptyCard
          kind='error'
          errorDetail={error}
          onRetry={() => void loadData(false)}
          heightClass='h-[180px]'
        />
      ) : loading && !clusterMetrics && !appRuns && !k8sResources && !sourceJob ? (
        <div className='grid gap-3 lg:grid-cols-2'>
          <Skeleton className='h-[224px] w-full rounded-lg' />
          <Skeleton className='h-[224px] w-full rounded-lg' />
        </div>
      ) : caps.isK8sAppTemplate ? (
        <div className='space-y-3'>
          <div className='flex flex-wrap items-center gap-2 text-xs'>
            <NeutralChip className='tabular-nums'>
              {tObs('summary.runs24h')}: {appTemplateStats.total24h}
            </NeutralChip>
            {appTemplateStats.totalFailed > 0 ? (
              <SoftChip tone='rose' className='tabular-nums'>
                {tObs('summary.runsFailed', {count: appTemplateStats.totalFailed})}
              </SoftChip>
            ) : null}
          </div>
          {appTemplateStats.total24h === 0 ? (
            <ObservabilityEmptyCard kind='no_runs' heightClass='h-[180px]' />
          ) : (
            <TrendSection title={tObs('charts.appRuns24h')}>
              <CompositionChart
                label={tObs('charts.appRuns24h')}
                series={appTemplateStats.compositionSeries}
                periods={appTemplateStats.periods}
                formatValue={(value) => String(Math.round(value))}
              />
            </TrendSection>
          )}
        </div>
      ) : caps.isK8sAppInstance ? (
        <div className='space-y-3'>
          {k8sSummary.containers.length > 0 ? (
            <div className='grid gap-2.5 sm:grid-cols-3'>
              {k8sSummary.containers.slice(0, 6).map((item) => {
                const memPct =
                  item.memory_limit_bytes > 0
                    ? `${Math.round((item.memory_working_set_bytes / item.memory_limit_bytes) * 100)}%`
                    : formatBytes(item.memory_working_set_bytes);
                return (
                  <button
                    key={item.pod_name}
                    type='button'
                    onClick={() => openNodeSheet(item.pod_name, 'mem')}
                    className='min-w-0 rounded-md bg-muted/35 px-3 py-2 text-left transition-colors hover:bg-muted/60'
                  >
                    <div className='truncate font-mono text-[11px] text-muted-foreground'>
                      {item.pod_name}
                    </div>
                    <div className='mt-1 flex items-baseline gap-2 font-mono text-xs font-medium text-foreground tabular-nums'>
                      <span>{memPct}</span>
                      <span className='text-muted-foreground'>
                        {item.cpu_usage_cores.toFixed(2)}c
                      </span>
                    </div>
                  </button>
                );
              })}
            </div>
          ) : null}

          {ephemeralCharts.mem.data.length === 0 &&
          ephemeralCharts.cpu.data.length === 0 ? (
            <ObservabilityEmptyCard
              kind='waiting_samples'
              heightClass='h-[180px]'
            />
          ) : (
            <div className='grid gap-3 lg:grid-cols-2'>
              <TrendSection title={tObs('charts.podMemoryTitle')} unit='MB'>
                <LineChart
                  label={tObs('charts.podMemoryTitle')}
                  unit='MB'
                  data={ephemeralCharts.mem.data}
                  series={ephemeralCharts.mem.series}
                  height={180}
                  emptyLabel={tObs('charts.empty')}
                  clearLabel={tObs('charts.legendClear')}
                  resetLabel={tObs('charts.legendAll')}
                  categoryLabel={tObs('charts.time')}
                  formatValue={(value) => value.toFixed(1)}
                />
              </TrendSection>
              <TrendSection title={tObs('charts.podCpuTitle')} unit='Cores'>
                <LineChart
                  label={tObs('charts.podCpuTitle')}
                  unit='Cores'
                  data={ephemeralCharts.cpu.data}
                  series={ephemeralCharts.cpu.series}
                  height={180}
                  emptyLabel={tObs('charts.empty')}
                  clearLabel={tObs('charts.legendClear')}
                  resetLabel={tObs('charts.legendAll')}
                  categoryLabel={tObs('charts.time')}
                  formatValue={(value) => value.toFixed(2)}
                />
              </TrendSection>
            </div>
          )}
        </div>
      ) : clusterMetrics?.source === 'none' ? (
        <ObservabilityEmptyCard
          kind='tsdb_unavailable'
          heightClass='h-[180px]'
        />
      ) : (
        <div className='space-y-3'>
          <div className='grid grid-cols-2 gap-2.5 sm:grid-cols-3'>
            <button
              type='button'
              disabled={
                !(caps.isK8sSession
                  ? k8sSummary.peakMemPodName || peakStats.peakHeapNode
                  : peakStats.peakHeapNode) || !onOpenSheet
              }
              data-testid='cluster-peak-memory-tile'
              onClick={() =>
                openNodeSheet(
                  caps.isK8sSession && k8sSummary.peakMemPodName
                    ? k8sSummary.peakMemPodName
                    : peakStats.peakHeapNode,
                  'mem',
                )
              }
              className={cn(
                'rounded-md bg-muted/35 px-3 py-2 text-left transition-colors',
                (caps.isK8sSession
                  ? k8sSummary.peakMemPodName || peakStats.peakHeapNode
                  : peakStats.peakHeapNode) &&
                  onOpenSheet &&
                  'hover:bg-muted/60',
              )}
            >
              <div className='text-[11px] text-muted-foreground'>
                {caps.isK8sSession
                  ? k8sSummary.peakMemPercent !== undefined
                    ? tObs('summary.peakContainerMem')
                    : tObs('summary.peakMem')
                  : tObs('summary.peakHeap')}
              </div>
              <div className='mt-0.5 flex items-baseline gap-1.5 font-mono text-sm font-semibold tabular-nums'>
                {(() => {
                  const displayVal =
                    caps.isK8sSession && k8sSummary.peakMemPercent !== undefined
                      ? k8sSummary.peakMemPercent
                      : peakStats.peakHeapVal;
                  const displayNode =
                    caps.isK8sSession && k8sSummary.peakMemPodName
                      ? k8sSummary.peakMemPodName
                      : peakStats.peakHeapNode;
                  return (
                    <>
                      <span
                        className={cn(
                          displayVal !== undefined &&
                            displayVal >= WARNING_PERCENT
                            ? 'text-rose-500 dark:text-rose-400'
                            : 'text-foreground',
                        )}
                      >
                        {displayVal !== undefined
                          ? `${Math.round(displayVal)}%`
                          : k8sSummary.peakPod
                            ? formatBytes(k8sSummary.peakPod.memory_working_set_bytes)
                            : '-'}
                      </span>
                      {displayNode ? (
                        <span className='truncate text-[11px] font-normal text-muted-foreground'>
                          {displayNode}
                        </span>
                      ) : null}
                    </>
                  );
                })()}
              </div>
              {(() => {
                const subBytes =
                  caps.isK8sSession && k8sSummary.peakPod
                    ? formatUsedOfLimit(
                        k8sSummary.peakPod.memory_working_set_bytes,
                        k8sSummary.peakPod.memory_limit_bytes,
                      )
                    : formatUsedOfLimit(
                        peakStats.peakHeapUsedBytes,
                        peakStats.peakHeapMaxBytes,
                      );
                return subBytes ? (
                  <div className='mt-0.5 truncate font-mono text-[11px] font-normal text-muted-foreground tabular-nums'>
                    {subBytes}
                  </div>
                ) : null;
              })()}
            </button>

            <button
              type='button'
              disabled={!peakStats.peakCpuNode || !onOpenSheet}
              data-testid='cluster-peak-cpu-tile'
              onClick={() => openNodeSheet(peakStats.peakCpuNode, 'cpu')}
              className={cn(
                'rounded-md bg-muted/35 px-3 py-2 text-left transition-colors',
                peakStats.peakCpuNode && onOpenSheet && 'hover:bg-muted/60',
              )}
            >
              <div className='text-[11px] text-muted-foreground'>
                {tObs('summary.peakCpu')}
              </div>
              <div className='mt-0.5 flex items-baseline gap-1.5 font-mono text-sm font-semibold text-foreground tabular-nums'>
                <span>
                  {peakStats.peakCpuVal !== undefined
                    ? `${peakStats.peakCpuVal.toFixed(2)}`
                    : '-'}
                </span>
                {peakStats.peakCpuNode ? (
                  <span className='truncate text-[11px] font-normal text-muted-foreground'>
                    {peakStats.peakCpuNode}
                  </span>
                ) : null}
              </div>
            </button>

            <div className='col-span-2 rounded-md bg-muted/35 px-3 py-2 sm:col-span-1'>
              <div className='text-[11px] text-muted-foreground'>
                {caps.isK8sSession
                  ? k8sSummary.pressures.length > 0
                    ? tObs('summary.nodePressure')
                    : tObs('summary.pvcUsage')
                  : tObs('summary.onlineNodes')}
              </div>
              <div className='mt-0.5 font-mono text-sm font-semibold text-foreground tabular-nums'>
                {caps.isK8sSession
                  ? !k8sResources?.result
                    ? tObs('summary.unknown')
                    : k8sSummary.pressures.length > 0
                      ? k8sSummary.pressures.map((p) => p.condition).join(', ')
                      : k8sSummary.pvcCap > 0
                        ? `${Math.round((k8sSummary.pvcUsed / k8sSummary.pvcCap) * 100)}%`
                        : tObs('summary.normal')
                  : `${onlineNodes} / ${nodes.length}`}
              </div>
            </div>
          </div>

          {heapChart.data.length === 0 &&
          heapBytesChart.data.length === 0 &&
          cpuChart.data.length === 0 &&
          gcChart.data.length === 0 ? (
            <ObservabilityEmptyCard
              kind='waiting_samples'
              heightClass='h-[180px]'
            />
          ) : (
            <div className='grid gap-3 lg:grid-cols-2'>
              {(() => {
                const hasBytes = heapBytesChart.data.length > 0;
                const effectiveMode: MemoryDisplayMode =
                  memMode === 'bytes' && hasBytes ? 'bytes' : 'percent';
                const activeMemChart =
                  effectiveMode === 'bytes' ? heapBytesChart : heapChart;
                const memTitle =
                  caps.isK8sSession && containerMemSeries.length > 0
                    ? tObs('charts.containerAndHeapTitle')
                    : tObs('charts.heapTitle');
                return (
                  <TrendSection
                    title={memTitle}
                    unit={effectiveMode === 'bytes' ? undefined : '%'}
                    badge={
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
                              testId: 'cluster-embedded-memory-mode-percent',
                            },
                            {
                              value: 'bytes',
                              label: tObs('charts.modeActual'),
                              testId: 'cluster-embedded-memory-mode-bytes',
                            },
                          ]}
                        />
                      ) : undefined
                    }
                  >
                    <LineChart
                      label={memTitle}
                      unit={effectiveMode === 'bytes' ? '' : '%'}
                      data={activeMemChart.data}
                      series={activeMemChart.series}
                      height={180}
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
                  </TrendSection>
                );
              })()}

              <TrendSection
                title={
                  !caps.isK8sSession && gcChart.data.length > 0
                    ? tObs('charts.gcTitle')
                    : tObs('charts.cpuTitle')
                }
                unit={
                  !caps.isK8sSession && gcChart.data.length > 0 ? '%' : 'Cores'
                }
              >
                <LineChart
                  label={
                    !caps.isK8sSession && gcChart.data.length > 0
                      ? tObs('charts.gcTitle')
                      : tObs('charts.cpuTitle')
                  }
                  unit={
                    !caps.isK8sSession && gcChart.data.length > 0 ? '%' : ''
                  }
                  data={
                    !caps.isK8sSession && gcChart.data.length > 0
                      ? gcChart.data
                      : cpuChart.data
                  }
                  series={
                    !caps.isK8sSession && gcChart.data.length > 0
                      ? gcChart.series
                      : cpuChart.series
                  }
                  height={180}
                  emptyLabel={tObs('charts.empty')}
                  clearLabel={tObs('charts.legendClear')}
                  resetLabel={tObs('charts.legendAll')}
                  categoryLabel={tObs('charts.time')}
                  formatValue={(value) => value.toFixed(2)}
                  formatTick={
                    !caps.isK8sSession && gcChart.data.length > 0
                      ? formatPercentTick
                      : formatCoresTick
                  }
                />
              </TrendSection>
            </div>
          )}
        </div>
      )}
    </div>
  );
}
