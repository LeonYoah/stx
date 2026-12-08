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
import type {
  LineChartDatum,
  LineChartSeries,
} from '@/components/arc/line-chart/line-chart';
import {Badge} from '@/components/ui/badge';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import services from '@/lib/services';
import type {
  K8sContainerResource,
  K8sResourceSnapshot,
} from '@/lib/services/monitoring/types';
import type {SyncJobInstance} from '@/lib/services/sync';

interface K8sJobResourceSample {
  ts: string;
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
  const s = String(status || '').trim().toLowerCase();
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
    samples.push({
      ts: row.ts,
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

function formatSampleClock(ts: string): string {
  const date = new Date(ts);
  if (Number.isNaN(date.getTime())) {
    return ts;
  }
  const hh = String(date.getHours()).padStart(2, '0');
  const mm = String(date.getMinutes()).padStart(2, '0');
  const ss = String(date.getSeconds()).padStart(2, '0');
  return `${hh}:${mm}:${ss}`;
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
}: {
  job: SyncJobInstance | null;
  active: boolean;
}) {
  const t = useTranslations('workbenchStudio.jobDetail.metricsView');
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
    active && isK8sAppJob && !terminal && ephemeralClusterId,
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
    const samples = summary?.samples ?? [];
    if (samples.length < 2) {
      return null;
    }
    const cpuData: LineChartDatum[] = samples.map((s, idx) => ({
      key: `${s.ts}-${idx}`,
      label: formatSampleClock(s.ts),
      values: {cpu: s.cpu_cores},
    }));
    const memData: LineChartDatum[] = samples.map((s, idx) => ({
      key: `${s.ts}-${idx}`,
      label: formatSampleClock(s.ts),
      values: {memory: s.memory_bytes},
    }));
    const cpuSeries: LineChartSeries[] = [
      {key: 'cpu', label: t('k8sResourcesColCpu')},
    ];
    const memSeries: LineChartSeries[] = [
      {key: 'memory', label: t('k8sResourcesColMemory')},
    ];
    return {cpuData, memData, cpuSeries, memSeries};
  }, [summary?.samples, t]);

  if (!isK8sAppJob) {
    return null;
  }

  const containers: K8sContainerResource[] =
    snapshot?.result?.containers ?? [];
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
      className='mt-4 rounded-lg border border-border/70 bg-card/40 p-3 space-y-3'
      data-testid='job-k8s-resources-section'
    >
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <div className='flex items-center gap-2'>
          <span className='text-xs font-semibold text-foreground'>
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
        <div className='grid grid-cols-2 gap-2 sm:grid-cols-4'>
          <div className='rounded-md border border-border/60 bg-background/60 px-2.5 py-2'>
            <div className='text-[11px] text-muted-foreground'>
              {t('k8sResourcesPeakPods')}
            </div>
            <div className='mt-0.5 text-sm font-semibold tabular-nums'>
              {summary.max_pods ?? '—'}
            </div>
          </div>
          <div className='rounded-md border border-border/60 bg-background/60 px-2.5 py-2'>
            <div className='text-[11px] text-muted-foreground'>
              {t('k8sResourcesPeakCpu')}
            </div>
            <div className='mt-0.5 text-sm font-semibold tabular-nums'>
              {formatCores(summary.peak_cpu_cores)}
            </div>
          </div>
          <div className='rounded-md border border-border/60 bg-background/60 px-2.5 py-2'>
            <div className='text-[11px] text-muted-foreground'>
              {t('k8sResourcesPeakMem')}
            </div>
            <div className='mt-0.5 text-sm font-semibold tabular-nums'>
              {formatMemoryBytes(summary.peak_memory_bytes)}
            </div>
          </div>
          <div className='rounded-md border border-border/60 bg-background/60 px-2.5 py-2'>
            <div className='text-[11px] text-muted-foreground'>
              {t('k8sResourcesPeakPodMemRatio')}
            </div>
            <div className='mt-0.5 text-sm font-semibold tabular-nums'>
              {summary.peak_pod_memory_ratio &&
              summary.peak_pod_memory_ratio > 0
                ? `${summary.peak_pod_memory_ratio.toFixed(1)}%`
                : '—'}
            </div>
          </div>
        </div>
      ) : null}

      {trendCharts ? (
        <div
          className='grid gap-3 md:grid-cols-2'
          data-testid='job-k8s-resources-trends'
        >
          <div className='rounded-md border border-border/60 bg-background/60 p-2.5'>
            <div className='mb-1.5 text-[11px] font-medium text-muted-foreground'>
              {t('k8sResourcesTrendCpu')}
            </div>
            <LineChart
              label={t('k8sResourcesTrendCpu')}
              unit='cores'
              data={trendCharts.cpuData}
              series={trendCharts.cpuSeries}
              height={160}
              categoryLabel={t('k8sResourcesTrendTime')}
              formatValue={(v) => formatCores(v)}
            />
          </div>
          <div className='rounded-md border border-border/60 bg-background/60 p-2.5'>
            <div className='mb-1.5 text-[11px] font-medium text-muted-foreground'>
              {t('k8sResourcesTrendMemory')}
            </div>
            <LineChart
              label={t('k8sResourcesTrendMemory')}
              data={trendCharts.memData}
              series={trendCharts.memSeries}
              height={160}
              categoryLabel={t('k8sResourcesTrendTime')}
              formatValue={(v) => formatMemoryBytes(v)}
              formatTick={(v) => formatMemoryBytes(v)}
            />
          </div>
        </div>
      ) : null}

      {l1Unavailable ? (
        <p className='text-xs text-muted-foreground'>
          {t('k8sResourcesUnavailable')}
        </p>
      ) : null}

      {!terminal && containers.length > 0 ? (
        <div className='overflow-x-auto rounded-md border border-border/60'>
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
