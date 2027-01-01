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

import {render, screen} from '@testing-library/react';
import {afterEach, describe, expect, it} from 'vitest';
import {setUserTimezonePreference} from '@/lib/timezone';
import {BrushChart, buildBrushTimeTicks} from '../brush-chart';

if (typeof globalThis.IntersectionObserver === 'undefined') {
  globalThis.IntersectionObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  } as unknown as typeof IntersectionObserver;
}
if (typeof globalThis.ResizeObserver === 'undefined') {
  globalThis.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  } as unknown as typeof ResizeObserver;
}

describe('BrushChart', () => {
  afterEach(() => {
    setUserTimezonePreference('');
  });

  it('builds timezone-aligned multi-day and cross-year ticks without hardcoded English UTC months', () => {
    setUserTimezonePreference('Asia/Shanghai');
    const start7d = Date.parse('2026-10-08T00:00:00Z');
    const end7d = Date.parse('2026-10-15T00:00:00Z');
    const ticks7d = buildBrushTimeTicks(start7d, end7d, 800, {
      timeZone: 'Asia/Shanghai',
    });
    expect(ticks7d.length).toBeGreaterThan(0);
    for (const tick of ticks7d) {
      expect(tick.label).toMatch(/^\d{2}\/\d{2} 00:00$/);
      expect(tick.label).not.toMatch(/Oct|Nov|Dec|Jan/);
    }
    expect(ticks7d[0].t).toBe(Date.parse('2026-10-08T16:00:00Z'));

    const startCrossYear12h = Date.parse('2026-12-31T18:00:00Z');
    const endCrossYear12h = Date.parse('2027-01-01T06:00:00Z');
    const ticksCrossYear12h = buildBrushTimeTicks(
      startCrossYear12h,
      endCrossYear12h,
      800,
      {timeZone: 'UTC'},
    );
    expect(ticksCrossYear12h.length).toBeGreaterThan(2);
    expect(new Set(ticksCrossYear12h.map((tick) => tick.label)).size).toBe(
      ticksCrossYear12h.length,
    );
    for (const tick of ticksCrossYear12h) {
      expect(tick.label).toMatch(/^\d{4}\/\d{2}\/\d{2} \d{2}:\d{2}$/);
    }

    const startYear = Date.parse('2025-11-01T00:00:00Z');
    const endYear = Date.parse('2026-11-01T00:00:00Z');
    const ticksYear = buildBrushTimeTicks(startYear, endYear, 800, {
      timeZone: 'Asia/Shanghai',
    });
    expect(ticksYear.length).toBeGreaterThan(0);
    for (const tick of ticksYear) {
      expect(tick.label).toMatch(/^\d{4}\/\d{2}\/\d{2}$/);
    }
  });

  it('renders a single valid sample point as a marker instead of empty state and respects domain', () => {
    setUserTimezonePreference('Asia/Shanghai');
    const start = Date.parse('2026-10-08T00:00:00Z');
    const end = Date.parse('2026-10-15T00:00:00Z');
    const sample = Date.parse('2026-10-15T00:00:00Z') - 3_600_000;

    const {container} = render(
      <BrushChart
        label='Throughput'
        data={[{date: sample, value: 120}]}
        domain={[start, end]}
        emptyLabel='无数据'
      />,
    );

    expect(screen.queryByText('无数据')).toBeNull();
    const markers = container.querySelectorAll('circle[data-point-marker="true"]');
    expect(markers).toHaveLength(1);
    const windowSlider = screen.getByRole('slider', {name: 'Throughput window'});
    expect(windowSlider).toHaveAttribute('aria-valuemin', String(start));
    expect(windowSlider).toHaveAttribute('aria-valuemax', String(end));
  });
});
