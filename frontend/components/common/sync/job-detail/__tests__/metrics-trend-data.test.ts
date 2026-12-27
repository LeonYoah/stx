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

import {afterEach, describe, expect, it, vi} from 'vitest';
import {
  clearTimezoneFormatterCachesForTest,
  createAxisTickFormatter,
  formatDateTimeMinuteTz,
  setUserTimezonePreference,
} from '@/lib/timezone';
import {
  brushMinSpan,
  downsamplePoints,
  latestValue,
  TREND_COLORS,
  colorByName,
  jobLifetimeWindow,
  LIFETIME_TAIL_MS,
  MAX_TREND_WINDOW_MS,
  pickAxisLabel,
  scalePoints,
  shouldPickAxisLabel,
  toBarChartData,
  toBrushAnnotations,
  toLineChartData,
  toPipelineShare,
  toVolumePipelineShare,
} from '../metrics-trend-data';

const label = (ts: number) => `t-${ts}`;

describe('metrics-trend-data', () => {
  it('downsamples while keeping the first and last points', () => {
    const points = Array.from({length: 10}, (_, i) => [i * 1000, i] as [number, number]);
    const sampled = downsamplePoints(points, 4);
    expect(sampled[0]).toEqual([0, 0]);
    expect(sampled[sampled.length - 1]).toEqual([9000, 9]);
    expect(sampled.length).toBeLessThanOrEqual(4);
  });

  it('aligns staggered series onto one line-chart axis with undefined for missing samples', () => {
    const {data, series} = toLineChartData(
      [
        {key: 'read', name: 'Read', points: [[1, 2], [3, 4]]},
        {key: 'write', name: 'Write', points: [[1, 1], [2, 8]]},
      ],
      label,
      label,
    );
    expect(series.map((item) => item.key)).toEqual(['read', 'write']);
    expect(data).toHaveLength(3);
    expect(data[0].values).toEqual({read: 2, write: 1});
    expect(data[1].values).toEqual({read: undefined, write: 8});
    expect(data[2].values).toEqual({read: 4, write: undefined});
  });

  it('spans the full 7d and 30d window with undefined leading gaps when only today has samples', () => {
    const DAY = 86_400_000;
    const end7d = Date.parse('2026-10-15T12:00:00Z');
    const start7d = end7d - 7 * DAY;
    const result7d = toLineChartData(
      [
        {
          key: 'heap',
          name: 'Heap',
          points: [
            [end7d - 3_600_000, 42],
            [end7d, 48],
          ],
        },
      ],
      label,
      label,
      undefined,
      {startMs: start7d, endMs: end7d, stepSeconds: 3600},
    );
    expect(result7d.data[0].key).toBe(String(start7d));
    expect(result7d.data[result7d.data.length - 1].key).toBe(String(end7d));
    expect(result7d.data[0].values.heap).toBeUndefined();
    expect(result7d.data[result7d.data.length - 2].values.heap).toBe(42);
    expect(result7d.data[result7d.data.length - 1].values.heap).toBe(48);
    expect(
      result7d.data.slice(0, result7d.data.length - 2).every((d) => d.values.heap === undefined),
    ).toBe(true);

    const start30d = end7d - 30 * DAY;
    const result30d = toLineChartData(
      [
        {
          key: 'cpu',
          name: 'CPU',
          points: [
            [end7d - 6 * 3_600_000, 1.2],
            [end7d, 1.5],
          ],
        },
      ],
      label,
      label,
      undefined,
      {startMs: start30d, endMs: end7d, stepSeconds: 21600},
    );
    expect(result30d.data[0].key).toBe(String(start30d));
    expect(result30d.data[result30d.data.length - 1].key).toBe(String(end7d));
    expect(result30d.data[0].values.cpu).toBeUndefined();
    expect(result30d.data[result30d.data.length - 1].values.cpu).toBe(1.5);
  });

  it('returns empty data even with window when all series have zero samples', () => {
    const result = toLineChartData(
      [{key: 'heap', name: 'Heap', points: []}],
      label,
      label,
      undefined,
      {startMs: 0, endMs: 3_600_000, stepSeconds: 60},
    );
    expect(result.data).toEqual([]);
  });

  it('splits pipeline counts into exclusive donut slices', () => {
    expect(toPipelineShare(100, 80, 50, {
      committed: 'Committed',
      written: 'Written',
      backlog: 'Backlog',
    })).toEqual([
      {key: 'committed', label: 'Committed', value: 50, color: TREND_COLORS.committed},
      {key: 'written', label: 'Written', value: 30, color: TREND_COLORS.write},
      {key: 'backlog', label: 'Backlog', value: 20, color: TREND_COLORS.read},
    ]);
    expect(toPipelineShare(0, 0, 0, {
      committed: 'Committed',
      written: 'Written',
      backlog: 'Backlog',
    })).toEqual([]);
    expect(toVolumePipelineShare(10240, 7168, {
      written: 'Written',
      backlog: 'Backlog',
    })).toEqual([
      {key: 'written', label: 'Written', value: 7168, color: TREND_COLORS.write},
      {key: 'backlog', label: 'Backlog', value: 3072, color: TREND_COLORS.read},
    ]);
  });

  it('maps checkpoint points onto bars and annotations onto brush labels', () => {
    const bars = toBarChartData([[10, 1.5], [20, 2]], label, label);
    expect(bars).toEqual([
      {key: '10', label: 't-10', axisLabel: 't-10', value: 1.5},
      {key: '20', label: 't-20', axisLabel: 't-20', value: 2},
    ]);
    expect(toBrushAnnotations(
      [{ts_ms: 10, kind: 'restart', summary: 'engine restart'}],
      (kind) => kind === 'restart' ? 'Restart' : kind,
    )).toEqual([{date: 10, label: 'Restart', description: 'engine restart'}]);
  });

  it('keeps brush min span inside the series or domain window', () => {
    const points: [number, number][] = [[0, 1], [60_000, 2]];
    expect(brushMinSpan(points, 15)).toBeLessThanOrEqual(60_000);
    expect(brushMinSpan(points, 15)).toBeGreaterThanOrEqual(1000);
    expect(brushMinSpan([[50_000, 1]], 15, [0, 3_600_000])).toBe(60_000);
    expect(latestValue([[1, 1], [2, Number.NaN], [3, 9]])).toBe(9);
    expect(scalePoints([[1, 0.25]], 100)).toEqual([[1, 25]]);
    expect(pickAxisLabel(0, 20, 'a')).toBe('a');
    expect(pickAxisLabel(1, 20, 'a')).toBeUndefined();
  });

  it('drops an even-step tick that would crowd the forced last tick', () => {
    expect(pickAxisLabel(80, 101, 'a')).toBe('a');
    expect(pickAxisLabel(100, 101, 'a')).toBe('a');
    const labeled = Array.from({length: 102}, (_, i) => pickAxisLabel(i, 102, String(i))).filter(Boolean);
    expect(labeled).toContain('101');
    expect(labeled).not.toContain('100');
  });

  it('pins stage colors on lines and keeps vertex colors stable by name', () => {
    const {series} = toLineChartData(
      [
        {key: 'read', name: 'Read', points: [[1, 1]], color: TREND_COLORS.read},
        {key: 'write', name: 'Write', points: [[1, 1]]},
      ],
      label,
      label,
    );
    expect(series[0].color).toBe(TREND_COLORS.read);
    expect(series[1]).not.toHaveProperty('color');
    const source = 'pipeline-1 [Source[0]-FakeSource]';
    const sink = 'pipeline-1 [Sink[0]-Console-MultiTableSink]';
    const colors = colorByName([sink, source, 'pipeline-1 [Transform[0]-Sql]', 'queue--5→2']);
    expect(colors.get(source)).toBe(TREND_COLORS.read);
    expect(colors.get(sink)).toBe(TREND_COLORS.write);
    expect(colors.get('pipeline-1 [Transform[0]-Sql]')).not.toBe(colors.get('queue--5→2'));
    const reordered = colorByName(['queue--5→2', 'pipeline-1 [Transform[0]-Sql]', source, sink]);
    expect(reordered.get('queue--5→2')).toBe(colors.get('queue--5→2'));
  });

  it('derives the job lifetime window with fallbacks and the 366-day cap', () => {
    const now = Date.parse('2026-11-14T13:00:00Z');
    const start = Date.parse('2026-11-14T12:13:03Z');
    expect(jobLifetimeWindow({started_at: '2026-11-14T12:13:03Z', finished_at: '2026-11-14T12:38:28Z'}, false, now))
      .toEqual({start, end: Date.parse('2026-11-14T12:38:28Z') + LIFETIME_TAIL_MS});
    expect(jobLifetimeWindow({
      started_at: '2026-11-14T12:13:03Z',
      finished_at: '2026-11-14T04:38:28Z',
      updated_at: '2026-11-14T12:39:44Z',
    }, false, now)).toEqual({start, end: Date.parse('2026-11-14T12:39:44Z') + LIFETIME_TAIL_MS});
    expect(jobLifetimeWindow({started_at: '2026-11-14T12:13:03Z'}, true, now)).toEqual({start, end: now});
    const long = jobLifetimeWindow({started_at: '2025-01-01T00:00:00Z'}, true, now)!;
    expect(long.end - long.start).toBe(MAX_TREND_WINDOW_MS);
    expect(jobLifetimeWindow({}, false, now)).toBeNull();
    expect(jobLifetimeWindow(null, false, now)).toBeNull();
  });
});

describe('toLineChartData performance regression', () => {
  afterEach(() => {
    setUserTimezonePreference('');
    clearTimezoneFormatterCachesForTest();
  });

  it('builds 8 charts x 240 points rapidly while lazily invoking formatAxis and reusing Intl.DateTimeFormat', () => {
    clearTimezoneFormatterCachesForTest();
    setUserTimezonePreference('Asia/Shanghai');
    const OriginalDTF = Intl.DateTimeFormat;
    let dtfConstructs = 0;
    const SpyDTF = function (
      this: unknown,
      locales?: string | string[],
      options?: Intl.DateTimeFormatOptions,
    ) {
      dtfConstructs += 1;
      return new OriginalDTF(locales, options);
    } as unknown as typeof Intl.DateTimeFormat;
    vi.stubGlobal('Intl', {...Intl, DateTimeFormat: SpyDTF});

    try {
      const startMs = Date.parse('2026-10-08T00:00:00Z');
      const endMs = Date.parse('2026-10-15T00:00:00Z');
      const stepSeconds = Math.floor((endMs - startMs) / 239 / 1000);
      const points: [number, number][] = Array.from({length: 240}, (_, i) => [
        startMs + Math.round(((endMs - startMs) * i) / 239),
        i % 100,
      ]);

      let formatAxisCalls = 0;
      const baseAxis = createAxisTickFormatter({startMs, endMs});
      const trackedAxis = (ts: number) => {
        formatAxisCalls += 1;
        return baseAxis(ts);
      };

      const startedAt = performance.now();
      for (let chartIdx = 0; chartIdx < 8; chartIdx += 1) {
        const result = toLineChartData(
          [
            {key: `a-${chartIdx}`, name: 'A', points},
            {key: `b-${chartIdx}`, name: 'B', points},
          ],
          (ts) => formatDateTimeMinuteTz(ts),
          trackedAxis,
          240,
          {startMs, endMs, stepSeconds},
        );
        expect(result.data).toHaveLength(240);
      }
      const elapsedMs = performance.now() - startedAt;

      expect(shouldPickAxisLabel(0, 240)).toBe(true);
      expect(shouldPickAxisLabel(1, 240)).toBe(false);
      expect(formatAxisCalls).toBeLessThanOrEqual(8 * 8);
      expect(dtfConstructs).toBeLessThanOrEqual(4);
      expect(elapsedMs).toBeLessThan(300);
    } finally {
      vi.unstubAllGlobals();
    }
  });
});
