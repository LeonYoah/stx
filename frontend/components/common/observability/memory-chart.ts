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

import {
  NEUTRAL_LINE,
  formatBytes,
} from '@/components/common/dashboard/dashboard-format';
import {
  toLineChartData,
  type LineChartWindow,
  type NamedSeries,
} from '@/components/common/sync/job-detail/metrics-trend-data';
import type {HomeDashboardSeries} from '@/lib/services/dashboard';

export type MemoryDisplayMode = 'percent' | 'bytes';

export const MEMORY_SOLID_PALETTE = [
  'var(--series-4)',
  'var(--series-1)',
  'var(--series-2)',
  'var(--series-3)',
  'var(--info)',
  'var(--success)',
  'color-mix(in oklab, var(--series-1) 55%, var(--series-2))',
  'color-mix(in oklab, var(--series-4) 55%, var(--series-1))',
  'color-mix(in oklab, var(--series-2) 55%, var(--danger))',
  'color-mix(in oklab, var(--series-3) 55%, var(--series-2))',
  'color-mix(in oklab, var(--series-1) 60%, var(--foreground))',
  'color-mix(in oklab, var(--series-4) 60%, var(--foreground))',
] as const;

export function allocateMemorySeriesColors(keys: string[]): Map<string, string> {
  const colors = new Map<string, string>();
  let index = 0;
  for (const key of keys) {
    if (colors.has(key)) {
      continue;
    }
    colors.set(key, MEMORY_SOLID_PALETTE[index % MEMORY_SOLID_PALETTE.length]);
    index += 1;
  }
  return colors;
}

export const formatPercentTick = (value: number): string =>
  `${Math.round(value)}%`;

export const formatByteTick = (value: number): string =>
  value === 0 ? '0' : formatBytes(value);

export const formatCoresTick = (value: number): string =>
  value === 0 ? '0' : String(Number(value.toFixed(2)));

export function formatUsedOfLimit(
  used?: number,
  limit?: number,
): string | undefined {
  if (used === undefined || !Number.isFinite(used) || used < 0) {
    return undefined;
  }
  if (limit !== undefined && Number.isFinite(limit) && limit > 0) {
    return `${formatBytes(used)} / ${formatBytes(limit)}`;
  }
  return used > 0 ? formatBytes(used) : undefined;
}

function maxSeriesPositiveValue(items: HomeDashboardSeries[]): number | undefined {
  let maxVal: number | undefined;
  for (const item of items) {
    for (const point of item.points) {
      const value = point[1];
      if (Number.isFinite(value) && value > 0) {
        maxVal = maxVal === undefined ? value : Math.max(maxVal, value);
      }
    }
  }
  return maxVal;
}

export function latestSeriesValue(
  items: HomeDashboardSeries[],
): number | undefined {
  for (const item of items) {
    for (let i = item.points.length - 1; i >= 0; i -= 1) {
      const val = item.points[i]?.[1];
      if (val !== undefined && Number.isFinite(val)) {
        return val;
      }
    }
  }
  return undefined;
}

function seriesInstanceKey(
  prefix: string,
  item: HomeDashboardSeries,
  index: number,
): string {
  return `${prefix}:${item.label}#${item.cluster_id ?? index}`;
}

export function buildMemoryBytesChart({
  containerUsed,
  containerLimit,
  heapUsed,
  heapMax,
  labels,
  formatLabel,
  formatAxis,
  singleTarget = false,
  window,
}: {
  containerUsed: HomeDashboardSeries[];
  containerLimit: HomeDashboardSeries[];
  heapUsed: HomeDashboardSeries[];
  heapMax: HomeDashboardSeries[];
  labels: {
    containerUsed: string;
    containerLimit: string;
    heapUsed: string;
    heapMax: string;
  };
  formatLabel: (ts: number) => string;
  formatAxis: (ts: number) => string;
  nodeColors?: Map<string, string>;
  singleTarget?: boolean;
  window?: LineChartWindow;
}) {
  const hasContainer = containerUsed.length > 0;
  const distinctInstances = new Set(
    [...containerUsed, ...heapUsed].map((item) => item.label).filter(Boolean),
  );
  const instanceCount = distinctInstances.size;
  const compactSeries = singleTarget || instanceCount <= 1;
  const solidKeys = [
    ...containerUsed.map((item, idx) => seriesInstanceKey('container_used', item, idx)),
    ...heapUsed.map((item, idx) => seriesInstanceKey('heap_used', item, idx)),
  ];
  const solidColors = allocateMemorySeriesColors(solidKeys);
  const named: NamedSeries[] = [];

  if (compactSeries) {
    if (hasContainer) {
      named.push(
        ...containerUsed.map((item, idx) => ({
          key: idx === 0 ? 'container_used' : `container_used:${idx}`,
          name: labels.containerUsed,
          points: item.points,
          color: solidColors.get(seriesInstanceKey('container_used', item, idx)),
        })),
        ...containerLimit.map((item, idx) => ({
          key: idx === 0 ? 'container_limit' : `container_limit:${idx}`,
          name: labels.containerLimit,
          points: item.points,
          color: 'var(--warning)',
          dashed: true,
        })),
        ...heapUsed.map((item, idx) => ({
          key: idx === 0 ? 'heap_used' : `heap_used:${idx}`,
          name: labels.heapUsed,
          points: item.points,
          color: solidColors.get(seriesInstanceKey('heap_used', item, idx)),
        })),
        ...heapMax.map((item, idx) => ({
          key: idx === 0 ? 'heap_max' : `heap_max:${idx}`,
          name: labels.heapMax,
          points: item.points,
          color: NEUTRAL_LINE,
          dashed: true,
        })),
      );
    } else {
      named.push(
        ...heapUsed.map((item, idx) => ({
          key: idx === 0 ? 'heap_used' : `heap_used:${idx}`,
          name: labels.heapUsed,
          points: item.points,
          color: solidColors.get(seriesInstanceKey('heap_used', item, idx)),
        })),
        ...heapMax.map((item, idx) => ({
          key: idx === 0 ? 'heap_max' : `heap_max:${idx}`,
          name: labels.heapMax,
          points: item.points,
          color: 'var(--warning)',
          dashed: true,
        })),
      );
    }
    return toLineChartData(named, formatLabel, formatAxis, undefined, window);
  }

  if (instanceCount <= 2) {
    if (hasContainer) {
      named.push(
        ...containerUsed.map((item, idx) => ({
          key: `container_used:${item.label}`,
          name: `${item.label} · ${labels.containerUsed}`,
          points: item.points,
          color: solidColors.get(seriesInstanceKey('container_used', item, idx)),
        })),
        ...containerLimit.map((item) => ({
          key: `container_limit:${item.label}`,
          name: `${item.label} · ${labels.containerLimit}`,
          points: item.points,
          color: 'var(--warning)',
          dashed: true,
        })),
        ...heapUsed.map((item, idx) => ({
          key: `heap_used:${item.label}`,
          name: `${item.label} · ${labels.heapUsed}`,
          points: item.points,
          color: solidColors.get(seriesInstanceKey('heap_used', item, idx)),
        })),
        ...heapMax.map((item) => ({
          key: `heap_max:${item.label}`,
          name: `${item.label} · ${labels.heapMax}`,
          points: item.points,
          color: NEUTRAL_LINE,
          dashed: true,
        })),
      );
    } else {
      named.push(
        ...heapUsed.map((item, idx) => ({
          key: `heap_used:${item.label}`,
          name: `${item.label} · ${labels.heapUsed}`,
          points: item.points,
          color: solidColors.get(seriesInstanceKey('heap_used', item, idx)),
        })),
        ...heapMax.map((item) => ({
          key: `heap_max:${item.label}`,
          name: `${item.label} · ${labels.heapMax}`,
          points: item.points,
          color: 'var(--warning)',
          dashed: true,
        })),
      );
    }
    return toLineChartData(named, formatLabel, formatAxis, undefined, window);
  }

  if (hasContainer) {
    named.push(
      ...containerUsed.map((item, idx) => ({
        key: `container_used:${item.label}`,
        name: `${item.label} · ${labels.containerUsed}`,
        points: item.points,
        color: solidColors.get(seriesInstanceKey('container_used', item, idx)),
      })),
      ...heapUsed.map((item, idx) => ({
        key: `heap_used:${item.label}`,
        name: `${item.label} · ${labels.heapUsed}`,
        points: item.points,
        color: solidColors.get(seriesInstanceKey('heap_used', item, idx)),
      })),
    );
  } else {
    named.push(
      ...heapUsed.map((item, idx) => ({
        key: `heap_used:${item.label}`,
        name: `${item.label} · ${labels.heapUsed}`,
        points: item.points,
        color: solidColors.get(seriesInstanceKey('heap_used', item, idx)),
      })),
    );
  }

  const chart = toLineChartData(named, formatLabel, formatAxis, undefined, window);
  if (chart.data.length === 0) {
    return chart;
  }

  const maxContainerLimit = hasContainer
    ? maxSeriesPositiveValue(containerLimit)
    : undefined;
  const maxHeapLimit = maxSeriesPositiveValue(heapMax);
  const refs: {key: string; label: string; value: number; color: string}[] = [];

  if (maxContainerLimit !== undefined) {
    refs.push({
      key: '__container_limit',
      label: labels.containerLimit,
      value: maxContainerLimit,
      color: 'var(--warning)',
    });
  }
  if (maxHeapLimit !== undefined) {
    refs.push({
      key: '__heap_max',
      label: labels.heapMax,
      value: maxHeapLimit,
      color: hasContainer ? NEUTRAL_LINE : 'var(--warning)',
    });
  }

  if (refs.length > 0) {
    for (const ref of refs) {
      chart.series.push({
        key: ref.key,
        label: ref.label,
        dashed: true,
        color: ref.color,
      });
    }
    chart.data = chart.data.map((datum) => {
      const extra: Record<string, number> = {};
      for (const ref of refs) {
        extra[ref.key] = ref.value;
      }
      return {...datum, values: {...datum.values, ...extra}};
    });
  }

  return chart;
}
