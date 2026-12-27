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

import {MAX_CUSTOM_WINDOW_MS} from '@/lib/time-window';
import type {BarChartDatum} from '@/components/arc/bar-chart/bar-chart';
import type {BrushChartAnnotation, BrushChartDatum} from '@/components/arc/brush-chart/brush-chart';
import type {DonutChartDatum} from '@/components/arc/donut-chart/donut-chart';
import type {LineChartDatum, LineChartSeries} from '@/components/arc/line-chart/line-chart';
import type {SyncJobTimeseriesAnnotation} from '@/lib/services/sync';

export const MAX_LINE_POINTS = 240;
export const MAX_BAR_POINTS = 36;

export type TrendPoint = [number, number];

export type LineChartWindow = {
  startMs: number;
  endMs: number;
  stepSeconds?: number;
};

export type NamedSeries = {
  key: string;
  name: string;
  points: TrendPoint[];
  color?: string;
  dashed?: boolean;
};

export const TREND_COLORS = {
  read: 'var(--series-1)',
  write: 'var(--series-2)',
  checkpoint: 'var(--series-3)',
  committed: 'var(--series-4)',
  cpu: 'var(--series-3)',
  memory: 'var(--series-4)',
} as const;

const OTHER_CYCLE = [TREND_COLORS.checkpoint, TREND_COLORS.committed] as const;

const TABLE_PALETTE = [
  TREND_COLORS.read,
  TREND_COLORS.write,
  TREND_COLORS.checkpoint,
  TREND_COLORS.committed,
  'color-mix(in oklab, var(--series-1) 55%, var(--series-3))',
  'color-mix(in oklab, var(--series-2) 55%, var(--series-4))',
] as const;

export function colorByTable(names: string[]): Map<string, string> {
  const colors = new Map<string, string>();
  Array.from(new Set(names)).sort().forEach((name, index) => {
    colors.set(name, TABLE_PALETTE[index % TABLE_PALETTE.length]);
  });
  return colors;
}

export function colorByName(names: string[]): Map<string, string> {
  const colors = new Map<string, string>();
  let other = 0;
  Array.from(new Set(names)).sort().forEach((name) => {
    if (/\bSource\[/i.test(name)) {
      colors.set(name, TREND_COLORS.read);
    } else if (/\bSink\[/i.test(name)) {
      colors.set(name, TREND_COLORS.write);
    } else {
      colors.set(name, OTHER_CYCLE[other % OTHER_CYCLE.length]);
      other += 1;
    }
  });
  return colors;
}

export function downsamplePoints(points: TrendPoint[], max: number): TrendPoint[] {
  if (max < 2 || points.length <= max) {
    return points;
  }
  const step = (points.length - 1) / (max - 1);
  const out: TrendPoint[] = [];
  let last = -1;
  for (let i = 0; i < max; i += 1) {
    const index = Math.round(i * step);
    if (index === last) {
      continue;
    }
    last = index;
    out.push(points[index]);
  }
  return out;
}

export function latestValue(points: TrendPoint[]): number {
  for (let i = points.length - 1; i >= 0; i -= 1) {
    const value = points[i][1];
    if (Number.isFinite(value)) {
      return value;
    }
  }
  return 0;
}

export function shouldPickAxisLabel(index: number, total: number): boolean {
  if (total <= 6) {
    return true;
  }
  const last = total - 1;
  const step = Math.max(1, Math.round(last / 5));
  if (index === 0 || index === last) {
    return true;
  }
  return index % step === 0 && last - index >= step / 2;
}

export function pickAxisLabel(index: number, total: number, label: string): string | undefined {
  return shouldPickAxisLabel(index, total) ? label : undefined;
}

function inferSampleStepMs(series: NamedSeries[]): number {
  const deltas: number[] = [];
  for (const item of series) {
    for (let i = 1; i < item.points.length; i += 1) {
      const delta = item.points[i][0] - item.points[i - 1][0];
      if (Number.isFinite(delta) && delta > 0) {
        deltas.push(delta);
      }
    }
  }
  if (deltas.length === 0) {
    return 0;
  }
  deltas.sort((a, b) => a - b);
  return deltas[Math.floor(deltas.length / 2)];
}

export function toLineChartData(
  series: NamedSeries[],
  formatLabel: (ts: number) => string,
  formatAxis: (ts: number) => string,
  maxPoints = MAX_LINE_POINTS,
  window?: LineChartWindow,
): {data: LineChartDatum[]; series: LineChartSeries[]} {
  const lineSeries: LineChartSeries[] = series.map((item, index) => ({
    key: item.key,
    label: item.name,
    area: index === 0,
    ...(item.color ? {color: item.color} : {}),
    ...(item.dashed ? {dashed: true} : {}),
  }));

  const hasAnyPoint = series.some((item) =>
    item.points.some((point) => Number.isFinite(point[0]) && Number.isFinite(point[1])),
  );
  if (!hasAnyPoint) {
    return {data: [], series: lineSeries};
  }

  const hasValidWindow =
    window !== undefined &&
    Number.isFinite(window.startMs) &&
    Number.isFinite(window.endMs) &&
    window.endMs > window.startMs;

  if (hasValidWindow) {
    const startMs = window.startMs;
    const endMs = window.endMs;
    const spanMs = endMs - startMs;
    const clampedMax = Math.max(2, maxPoints);
    const minStepMs = spanMs / (clampedMax - 1);
    const explicitStepMs =
      window.stepSeconds && window.stepSeconds > 0 ? window.stepSeconds * 1000 : 0;
    const inferredStepMs = explicitStepMs > 0 ? explicitStepMs : inferSampleStepMs(series);
    const targetStepMs =
      inferredStepMs > 0
        ? Math.max(inferredStepMs, minStepMs)
        : spanMs / Math.max(1, Math.min(clampedMax, 60) - 1);
    const intervals = Math.max(
      1,
      Math.min(clampedMax - 1, Math.floor(spanMs / targetStepMs)),
    );
    const slotCount = intervals + 1;
    const slotStepMs = spanMs / intervals;
    const slotTimestamps = Array.from({length: slotCount}, (_, i) =>
      i === intervals ? endMs : Math.round(startMs + (spanMs * i) / intervals),
    );

    const seriesBuckets = series.map((item) => {
      const bucketed = new Map<number, {value: number; distance: number}>();
      for (const [ts, value] of item.points) {
        if (!Number.isFinite(ts) || !Number.isFinite(value)) {
          continue;
        }
        if (ts < startMs - slotStepMs || ts > endMs + slotStepMs) {
          continue;
        }
        const slotIndex = Math.min(
          intervals,
          Math.max(0, Math.round((ts - startMs) / slotStepMs)),
        );
        const distance = Math.abs(ts - slotTimestamps[slotIndex]);
        const existing = bucketed.get(slotIndex);
        if (!existing || distance <= existing.distance) {
          bucketed.set(slotIndex, {value, distance});
        }
      }
      return bucketed;
    });

    const data: LineChartDatum[] = slotTimestamps.map((ts, index) => {
      const values: Record<string, number | undefined> = {};
      series.forEach((item, seriesIndex) => {
        values[item.key] = seriesBuckets[seriesIndex].get(index)?.value;
      });
      return {
        key: String(ts),
        label: formatLabel(ts),
        axisLabel: shouldPickAxisLabel(index, slotTimestamps.length) ? formatAxis(ts) : undefined,
        values,
      };
    });
    return {data, series: lineSeries};
  }

  const tsSet = new Set<number>();
  const lookup = series.map((item) => {
    const map = new Map<number, number>();
    downsamplePoints(item.points, maxPoints).forEach(([ts, value]) => {
      if (!Number.isFinite(ts) || !Number.isFinite(value)) {
        return;
      }
      tsSet.add(ts);
      map.set(ts, value);
    });
    return map;
  });
  const timestamps = Array.from(tsSet).sort((a, b) => a - b);
  const data: LineChartDatum[] = timestamps.map((ts, index) => {
    const values: Record<string, number | undefined> = {};
    series.forEach((item, seriesIndex) => {
      values[item.key] = lookup[seriesIndex].get(ts);
    });
    const label = formatLabel(ts);
    return {
      key: String(ts),
      label,
      axisLabel: shouldPickAxisLabel(index, timestamps.length) ? formatAxis(ts) : undefined,
      values,
    };
  });
  return {data, series: lineSeries};
}

export function toBrushChartData(points: TrendPoint[]): BrushChartDatum[] {
  return points.map(([date, value]) => ({date, value}));
}

export function brushMinSpan(
  points: TrendPoint[],
  stepSeconds: number,
  domain?: [number, number],
): number {
  const domainSpan =
    domain && Number.isFinite(domain[0]) && Number.isFinite(domain[1]) && domain[1] > domain[0]
      ? domain[1] - domain[0]
      : 0;
  if (domainSpan > 0) {
    const stepMs = stepSeconds > 0 ? stepSeconds * 1000 : Math.max(1_000, Math.round(domainSpan / 60));
    return Math.min(domainSpan, Math.max(stepMs * 4, 1_000));
  }
  if (points.length < 2) {
    return Math.max(1_000, stepSeconds * 1000);
  }
  const span = Math.max(1, points[points.length - 1][0] - points[0][0]);
  const stepMs = stepSeconds > 0
    ? stepSeconds * 1000
    : Math.max(1_000, Math.round(span / Math.max(1, points.length - 1)));
  return Math.min(span, Math.max(stepMs * 4, 1_000));
}

export function toBrushAnnotations(
  annotations: SyncJobTimeseriesAnnotation[] | undefined,
  labelOf: (kind: string) => string,
): BrushChartAnnotation[] {
  return (annotations ?? []).map((item) => ({
    date: item.ts_ms,
    label: labelOf(item.kind),
    description: labelOf(item.summary || item.kind),
  }));
}

export function toBarChartData(
  points: TrendPoint[],
  formatLabel: (ts: number) => string,
  formatAxis: (ts: number) => string,
  maxPoints = MAX_BAR_POINTS,
): BarChartDatum[] {
  const sampled = downsamplePoints(points, maxPoints);
  return sampled.map(([ts, value], index) => {
    const label = formatLabel(ts);
    return {
      key: String(ts),
      label,
      axisLabel: shouldPickAxisLabel(index, sampled.length) ? formatAxis(ts) : undefined,
      value,
    };
  });
}

export type PipelineShareLabels = {
  committed: string;
  written: string;
  backlog: string;
};

export function toPipelineShare(
  readCount: number,
  writeCount: number,
  committedCount: number,
  labels: PipelineShareLabels,
): DonutChartDatum[] {
  const read = Math.max(0, readCount);
  const write = Math.max(0, writeCount);
  const committed = Math.max(0, Math.min(committedCount, write, read || committedCount));
  const written = Math.max(0, Math.min(write, read || write) - committed);
  const backlog = Math.max(0, read - write);
  return [
    {key: 'committed', label: labels.committed, value: committed, color: TREND_COLORS.committed},
    {key: 'written', label: labels.written, value: written, color: TREND_COLORS.write},
    {key: 'backlog', label: labels.backlog, value: backlog, color: TREND_COLORS.read},
  ].filter((item) => item.value > 0);
}

export function toVolumePipelineShare(
  readBytes: number,
  writeBytes: number,
  labels: {written: string; backlog: string},
): DonutChartDatum[] {
  const read = Math.max(0, readBytes);
  const write = Math.max(0, writeBytes);
  const written = Math.max(0, Math.min(write, read || write));
  const backlog = Math.max(0, read - write);
  return [
    {key: 'written', label: labels.written, value: written, color: TREND_COLORS.write},
    {key: 'backlog', label: labels.backlog, value: backlog, color: TREND_COLORS.read},
  ].filter((item) => item.value > 0);
}

export function scalePoints(points: TrendPoint[], factor: number): TrendPoint[] {
  return points.map(([ts, value]) => [ts, Math.min(1, Math.max(0, value)) * factor]);
}

export const MAX_TREND_WINDOW_MS = MAX_CUSTOM_WINDOW_MS;

export const LIFETIME_TAIL_MS = 30 * 1000;

export type TrendWindow = {start: number; end: number};

const parseInstant = (value?: string | null): number | null => {
  if (!value) {return null;}
  const ms = Date.parse(value);
  return Number.isFinite(ms) ? ms : null;
};

export function jobLifetimeWindow(
  job: {started_at?: string; finished_at?: string; created_at?: string; updated_at?: string} | null,
  running: boolean,
  now: number,
): TrendWindow | null {
  if (!job) {return null;}
  const start = parseInstant(job.started_at) ?? parseInstant(job.created_at);
  if (start == null || start >= now) {return null;}
  const after = (ms: number | null) => (ms != null && ms > start ? ms : null);
  const endBase =
    after(parseInstant(job.finished_at)) ??
    after(parseInstant(job.updated_at)) ??
    now;
  const end = running ? now : Math.min(endBase + LIFETIME_TAIL_MS, now);
  return {start: Math.max(start, end - MAX_TREND_WINDOW_MS), end};
}
