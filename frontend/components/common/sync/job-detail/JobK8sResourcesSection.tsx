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
import {LineChart} from '@/components/arc/line-chart/line-chart';
import {Badge} from '@/components/ui/badge';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import {useLocale} from '@/lib/i18n';
import services from '@/lib/services';
import type {
  K8sContainerResource,
  K8sResourceSnapshot,
} from '@/lib/services/monitoring/types';
import type {SyncJobInstance} from '@/lib/services/sync';
import {TrendSection} from './MetricsTrendView';
import {
  TREND_COLORS,
  colorByTable,
  toLineChartData,
  type NamedSeries,
  type TrendPoint,
} from './metrics-trend-data';

interface K8sJobPodUsage {
  key: string;
  cpu_cores: number;
  memory_bytes: number;
}

interface K8sJobResourceSample {
  ts: string;
  pods?: K8sJobPodUsage[];
  active_pods: number;
  cpu_cores: number;
  memory_bytes: number;
  max_pod_memory_ratio: number;
}

interface K8sJobResourceSummary {
  max_pods?: number;
  peak_cpu_cores?: number;
  peak_memory_bytes?: number;
  peak_pod_memory_ratio?: number;
  oom_killed?: boolean;
  last_sampled_at?: string;
  samples?: K8sJobResourceSample[];
}

function isTerminalStatus(status?: string): boolean {
  const s = String(status || '')
    .trim()
    .toLowerCase();
  return (
    s === 'success' ||
    s === 'finished' ||
    s === 'failed' ||
    s === 'canceled' ||
    s === 'cancelled' ||
    s === 'stopped' ||
    s === 'savepoint_done'
  );
}

function resolveEphemeralClusterId(
  submitSpec: Record<string, unknown>,
): number | null {
  const raw = submitSpec['ephemeral_cluster_id'];
  if (typeof raw === 'number' && Number.isFinite(raw) && raw > 0) {
    return raw;
  }
  if (typeof raw === 'string') {
    const parsed = Number(raw);
    if (Number.isFinite(parsed) && parsed > 0) {
      return parsed;
    }
  }
  return null;
}

function extractSummary(
  resultPreview?: Record<string, unknown> | null,
): K8sJobResourceSummary | null {
  if (!resultPreview || typeof resultPreview !== 'object') {
    return null;
  }
  const raw = resultPreview['k8s_resource_summary'];
  if (!raw || typeof raw !== 'object') {
    return null;
  }
  const obj = raw as Record<string, unknown>;
  const rawSamples = Array.isArray(obj.samples) ? obj.samples : [];
  const samples: K8sJobResourceSample[] = [];
  for (const item of rawSamples) {
    if (!item || typeof item !== 'object') {
      continue;
    }
    const row = item as Record<string, unknown>;
    if (typeof row.ts !== 'string' || !row.ts) {
      continue;
    }
    const pods: K8sJobPodUsage[] = [];
    for (const rawPod of Array.isArray(row.pods) ? row.pods : []) {
      if (!rawPod || typeof rawPod !== 'object') {
        continue;
      }
      const pod = rawPod as Record<string, unknown>;
      if (typeof pod.key !== 'string' || !pod.key) {
        continue;
      }
      pods.push({
        key: pod.key,
        cpu_cores: typeof pod.cpu_cores === 'number' ? pod.cpu_cores : 0,
        memory_bytes:
          typeof pod.memory_bytes === 'number' ? pod.memory_bytes : 0,
      });
    }
    samples.push({
      ts: row.ts,
      ...(pods.length > 0 ? {pods} : {}),
      active_pods: typeof row.active_pods === 'number' ? row.active_pods : 0,
      cpu_cores: typeof row.cpu_cores === 'number' ? row.cpu_cores : 0,
      memory_bytes: typeof row.memory_bytes === 'number' ? row.memory_bytes : 0,
      max_pod_memory_ratio:
        typeof row.max_pod_memory_ratio === 'number'
          ? row.max_pod_memory_ratio
          : 0,
    });
  }
  const summary: K8sJobResourceSummary = {
    max_pods: typeof obj.max_pods === 'number' ? obj.max_pods : undefined,
    peak_cpu_cores:
      typeof obj.peak_cpu_cores === 'number' ? obj.peak_cpu_cores : undefined,
    peak_memory_bytes:
      typeof obj.peak_memory_bytes === 'number'
        ? obj.peak_memory_bytes
        : undefined,
    peak_pod_memory_ratio:
      typeof obj.peak_pod_memory_ratio === 'number'
        ? obj.peak_pod_memory_ratio
        : undefined,
    oom_killed: Boolean(obj.oom_killed),
    last_sampled_at:
      typeof obj.last_sampled_at === 'string' ? obj.last_sampled_at : undefined,
    samples: samples.length > 0 ? samples : undefined,
  };
  const hasValue =
    (summary.max_pods ?? 0) > 0 ||
    (summary.peak_cpu_cores ?? 0) > 0 ||
    (summary.peak_memory_bytes ?? 0) > 0 ||
    (summary.peak_pod_memory_ratio ?? 0) > 0 ||
    Boolean(summary.oom_killed) ||
    samples.length > 0;
  return hasValue ? summary : null;
}

function podSeriesRank(key: string): number {
  if (key === 'master') {
    return 0;
  }
  return /^worker-\d+$/.test(key) ? 1 : 2;
}

function comparePodSeriesKeys(a: string, b: string): number {
  const diff = podSeriesRank(a) - podSeriesRank(b);
  if (diff !== 0) {
    return diff;
  }
  return a.localeCompare(b, undefined, {numeric: true});
}

function formatMemoryBytes(bytes?: number): string {
  if (!bytes || !Number.isFinite(bytes) || bytes <= 0) {
    return '—';
  }
  if (bytes >= 1024 ** 3) {
    return `${(bytes / 1024 ** 3).toFixed(2)} GiB`;
  }
  return `${(bytes / 1024 ** 2).toFixed(0)} MiB`;
}

function formatCores(cores?: number): string {
  if (!cores || !Number.isFinite(cores) || cores <= 0) {
    return '—';
  }
  return `${cores.toFixed(2)} cores`;
}

function formatRatio(used: number, limit: number): string | null {
  if (!Number.isFinite(used) || !Number.isFinite(limit) || limit <= 0) {
    return null;
  }
  return `${((used / limit) * 100).toFixed(1)}%`;
}

export function JobK8sResourcesSection({
  job,
  active,
  view,
}: {
  job: SyncJobInstance | null;
  active: boolean;
  view: 'snapshot' | 'trend';
}) {
  const t = useTranslations('workbenchStudio.jobDetail.metricsView');
  const {locale} = useLocale();
  const intlLocale = locale === 'zh' ? 'zh-CN' : 'en-US';
  const axisFormat = useMemo(
    () =>
      new Intl.DateTimeFormat(intlLocale, {hour: '2-digit', minute: '2-digit'}),
    [intlLocale],
  );
  const labelFormat = useMemo(
    () =>
      new Intl.DateTimeFormat(intlLocale, {
        month: 'short',
        day: 'numeric',
        hour: '2-digit',
        minute: '2-digit',
        second: '2-digit',
      }),
    [intlLocale],
  );
  const submitSpec = (job?.submit_spec ?? {}) as Record<string, unknown>;
  const isK8sAppJob =
    submitSpec['execution_backend'] === 'kubernetes_application';
  const terminal = isTerminalStatus(job?.status);
  const summary = useMemo(
    () => extractSummary(job?.result_preview as Record<string, unknown> | null),
    [job?.result_preview],
  );
  const [snapshot, setSnapshot] = useState<K8sResourceSnapshot | null>(null);

  const ephemeralClusterId = resolveEphemeralClusterId(submitSpec);
  const shouldPollLive = Boolean(
    active &&
    view === 'snapshot' &&
    isK8sAppJob &&
    !terminal &&
    ephemeralClusterId,
  );

  useEffect(() => {
    if (!shouldPollLive || !ephemeralClusterId) {
      return;
    }
    let cancelled = false;
    const fetchOnce = async () => {
      try {
        const res =
          await services.monitoring.getClusterK8sResources(ephemeralClusterId);
        if (!cancelled) {
          setSnapshot(res);
        }
      } catch {
        if (!cancelled) {
          setSnapshot(null);
        }
      }
    };
    void fetchOnce();
    const timer = window.setInterval(() => void fetchOnce(), 15000);
    return () => {
      cancelled = true;
      window.clearInterval(timer);
    };
  }, [shouldPollLive, ephemeralClusterId]);

  const trendCharts = useMemo(() => {
    const timed = (summary?.samples ?? []).flatMap((sample) => {
      const ts = Date.parse(sample.ts);
      return Number.isFinite(ts) ? [{ts, sample}] : [];
    });
    const withPods = timed.filter(({sample}) => (sample.pods?.length ?? 0) > 0);
    const formatLabel = (ts: number) => labelFormat.format(new Date(ts));
    const formatAxis = (ts: number) => axisFormat.format(new Date(ts));
    if (withPods.length >= 2) {
      const keys = Array.from(
        new Set(
          withPods.flatMap(({sample}) =>
            (sample.pods ?? []).map((pod) => pod.key),
          ),
        ),
      ).sort(comparePodSeriesKeys);
      const colors = colorByTable(keys);
      const seriesOf = (pick: (pod: K8sJobPodUsage) => number): NamedSeries[] =>
        keys.map((key) => ({
          key,
          name: key,
          color: colors.get(key),
          points: withPods.flatMap(({ts, sample}): TrendPoint[] => {
            const pod = sample.pods?.find((item) => item.key === key);
            return pod ? [[ts, pick(pod)]] : [];
          }),
        }));
      return {
        cpu: toLineChartData(
          seriesOf((pod) => pod.cpu_cores),
          formatLabel,
          formatAxis,
        ),
        memory: toLineChartData(
          seriesOf((pod) => pod.memory_bytes),
          formatLabel,
          formatAxis,
        ),
      };
    }
    if (timed.length < 2) {
      return null;
    }
    return {
      cpu: toLineChartData(
        [
          {
            key: 'cpu',
            name: t('k8sResourcesColCpu'),
            points: timed.map(
              ({ts, sample}): TrendPoint => [ts, sample.cpu_cores],
            ),
            color: TREND_COLORS.cpu,
          },
        ],
        formatLabel,
        formatAxis,
      ),
      memory: toLineChartData(
        [
          {
            key: 'memory',
            name: t('k8sResourcesColMemory'),
            points: timed.map(
              ({ts, sample}): TrendPoint => [ts, sample.memory_bytes],
            ),
            color: TREND_COLORS.memory,
          },
        ],
        formatLabel,
        formatAxis,
      ),
    };
  }, [summary?.samples, t, labelFormat, axisFormat]);

  if (!isK8sAppJob) {
    return null;
  }

  if (view === 'trend') {
    if (!trendCharts) {
      return null;
    }
    return (
      <div
        className='mt-4 grid gap-4 md:grid-cols-2'
        data-testid='job-k8s-resources-trends'
      >
        <TrendSection title={t('k8sResourcesTrendCpu')} unit='cores'>
          <LineChart
            label={t('k8sResourcesTrendCpu')}
            data={trendCharts.cpu.data}
            series={trendCharts.cpu.series}
            height={200}
            categoryLabel={t('k8sResourcesTrendTime')}
            clearLabel={t('legendClear')}
            resetLabel={t('legendAll')}
            formatValue={(v) => `${v.toFixed(2)} cores`}
            formatTick={(v) => v.toFixed(2)}
          />
        </TrendSection>
        <TrendSection title={t('k8sResourcesTrendMemory')} unit='MiB'>
          <LineChart
            label={t('k8sResourcesTrendMemory')}
            data={trendCharts.memory.data}
            series={trendCharts.memory.series}
            height={200}
            categoryLabel={t('k8sResourcesTrendTime')}
            clearLabel={t('legendClear')}
            resetLabel={t('legendAll')}
            formatValue={(v) => `${(v / 1024 ** 2).toFixed(0)} MiB`}
            formatTick={(v) => (v / 1024 ** 2).toFixed(0)}
          />
        </TrendSection>
      </div>
    );
  }

  const containers: K8sContainerResource[] = snapshot?.result?.containers ?? [];
  const l1Available = snapshot?.result?.l1?.available ?? false;
  const l1Unavailable =
    shouldPollLive &&
    snapshot?.result?.l1 != null &&
    !snapshot.result.l1.available;

  if (!summary && containers.length === 0 && !l1Unavailable) {
    return null;
  }

  return (
    <section
      className='mt-4 space-y-3 border-t-[0.5px] border-border/80 pt-4'
      data-testid='job-k8s-resources-section'
    >
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <div className='flex items-center gap-2'>
          <span className='text-xs font-medium text-foreground'>
            {t('k8sResourcesTitle')}
          </span>
          {!terminal && l1Available && containers.length > 0 ? (
            <Badge variant='secondary' className='text-[11px]'>
              {t('k8sResourcesLiveBadge')}
            </Badge>
          ) : null}
          {summary ? (
            <Badge variant='outline' className='text-[11px]'>
              {t('k8sResourcesPeakBadge')}
            </Badge>
          ) : null}
          {summary?.oom_killed || containers.some((c) => c.oom_killed) ? (
            <Badge variant='destructive' className='text-[11px]'>
              {t('k8sResourcesOomDetected')}
            </Badge>
          ) : null}
        </div>
      </div>

      {summary ? (
        <div className='grid grid-cols-2 gap-4 sm:grid-cols-4'>
          <div>
            <div className='text-[11px] text-muted-foreground'>
              {t('k8sResourcesPeakPods')}
            </div>
            <div className='mt-0.5 text-sm font-medium tabular-nums'>
              {summary.max_pods ?? '—'}
            </div>
          </div>
          <div>
            <div className='text-[11px] text-muted-foreground'>
              {t('k8sResourcesPeakCpu')}
            </div>
            <div className='mt-0.5 text-sm font-medium tabular-nums'>
              {formatCores(summary.peak_cpu_cores)}
            </div>
          </div>
          <div>
            <div className='text-[11px] text-muted-foreground'>
              {t('k8sResourcesPeakMem')}
            </div>
            <div className='mt-0.5 text-sm font-medium tabular-nums'>
              {formatMemoryBytes(summary.peak_memory_bytes)}
            </div>
          </div>
          <div>
            <div className='text-[11px] text-muted-foreground'>
              {t('k8sResourcesPeakPodMemRatio')}
            </div>
            <div className='mt-0.5 text-sm font-medium tabular-nums'>
              {summary.peak_pod_memory_ratio &&
              summary.peak_pod_memory_ratio > 0
                ? `${summary.peak_pod_memory_ratio.toFixed(1)}%`
                : '—'}
            </div>
          </div>
        </div>
      ) : null}

      {l1Unavailable ? (
        <p className='text-xs text-muted-foreground'>
          {t('k8sResourcesUnavailable')}
        </p>
      ) : null}

      {!terminal && containers.length > 0 ? (
        <div className='overflow-x-auto [&_tr]:border-b-[0.5px] [&_tr]:border-border/70'>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t('k8sResourcesColPod')}</TableHead>
                <TableHead>{t('k8sResourcesColRole')}</TableHead>
                <TableHead>{t('k8sResourcesColCpu')}</TableHead>
                <TableHead>{t('k8sResourcesColMemory')}</TableHead>
                <TableHead>{t('k8sResourcesColNode')}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {containers.map((c) => {
                const cpuRatio = formatRatio(
                  c.cpu_usage_cores,
                  c.cpu_limit_cores,
                );
                const memRatio = formatRatio(
                  c.memory_working_set_bytes,
                  c.memory_limit_bytes,
                );
                return (
                  <TableRow key={`${c.pod_name}/${c.container}`}>
                    <TableCell className='font-mono text-xs'>
                      {c.pod_name}
                    </TableCell>
                    <TableCell className='text-xs'>
                      {c.role ? (
                        <Badge variant='outline' className='text-[11px]'>
                          {c.role}
                        </Badge>
                      ) : (
                        '—'
                      )}
                    </TableCell>
                    <TableCell className='text-xs tabular-nums'>
                      {formatCores(c.cpu_usage_cores)}
                      {cpuRatio ? ` (${cpuRatio})` : ''}
                    </TableCell>
                    <TableCell className='text-xs tabular-nums'>
                      {formatMemoryBytes(c.memory_working_set_bytes)}
                      {memRatio ? ` (${memRatio})` : ''}
                    </TableCell>
                    <TableCell className='text-xs text-muted-foreground'>
                      {c.node_name || '—'}
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        </div>
      ) : null}
    </section>
  );
}
