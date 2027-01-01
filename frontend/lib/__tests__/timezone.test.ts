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
  formatAxisTick,
  formatCompositionPeriods,
  formatDateTimeMinuteTz,
  formatDateTimeTz,
  formatDateTz,
  formatTimeTz,
  isSameDayInZone,
  isSameYearInZone,
  isValidTimezone,
  listTimezones,
  parseTime,
  formatDateTimeLocalInput,
  resolveCronTimezone,
  resolveDisplayTimezone,
  setSystemTimezone,
  setUserTimezonePreference,
  wallTimeToRFC3339,
  zonedMidnightMs,
  zonedWallTimeToDate,
} from '../timezone';

describe('timezone formatter', () => {
  afterEach(() => setUserTimezonePreference(''));

  it('formats UTC instants in the requested timezone', () => {
    expect(formatDateTimeTz('2026-10-14T05:31:03Z', {timeZone: 'Asia/Shanghai'})).toBe('2026/10/14 13:31:03');
    expect(formatDateTimeTz('2026-10-14T05:31:03Z', {timeZone: 'UTC'})).toBe('2026/10/14 05:31:03');
    expect(formatDateTz('2026-10-14T20:00:00Z', {timeZone: 'Asia/Shanghai'})).toBe('2026/10/15');
    expect(formatTimeTz('2026-10-14T05:31:03+08:00', {timeZone: 'UTC'})).toBe('21:31:03');
  });

  it('uses the user preference and falls back to the browser', () => {
    setUserTimezonePreference('America/New_York');
    expect(resolveDisplayTimezone()).toBe('America/New_York');
    expect(formatDateTimeTz('2026-01-01T12:00:00Z')).toBe('2026/01/01 07:00:00');
    setUserTimezonePreference('Invalid/Zone');
    expect(resolveDisplayTimezone()).toBe(new Intl.DateTimeFormat().resolvedOptions().timeZone);
  });

  it('treats legacy naive strings as UTC and handles empty values', () => {
    expect(parseTime('2026-10-14 05:31:03')?.toISOString()).toBe('2026-10-14T05:31:03.000Z');
    expect(formatDateTimeTz('', {fallback: '—'})).toBe('—');
    expect(formatDateTimeTz('0001-01-01T00:00:00Z')).toBe('-');
    expect(formatDateTimeTz('garbage')).toBe('-');
  });

  it('validates and lists timezones', () => {
    expect(isValidTimezone('Asia/Shanghai')).toBe(true);
    expect(isValidTimezone('Mars/Base')).toBe(false);
    expect(listTimezones()).toContain('UTC');
  });
});

describe('wall-time inputs', () => {
  afterEach(() => {
    setUserTimezonePreference('');
    setSystemTimezone('');
  });

  it('interprets datetime-local values in the explicit or user timezone, not the browser', () => {
    expect(wallTimeToRFC3339('2026-10-14T15:30', 'Asia/Shanghai')).toBe('2026-10-14T07:30:00.000Z');
    setUserTimezonePreference('America/New_York');
    expect(wallTimeToRFC3339('2026-10-14T03:30')).toBe('2026-10-14T07:30:00.000Z');
    expect(wallTimeToRFC3339('2026-10-14T23:59:59.999')).toBe('2026-10-15T03:59:59.999Z');
    expect(wallTimeToRFC3339('2026-10-14T00:00:00')).toBe('2026-10-14T04:00:00.000Z');
    expect(wallTimeToRFC3339('garbage')).toBeUndefined();
  });

  it('handles DST transitions', () => {
    expect(zonedWallTimeToDate('2026-03-08T01:30', 'America/New_York')?.toISOString()).toBe('2026-03-08T06:30:00.000Z');
    expect(zonedWallTimeToDate('2026-03-08T03:30', 'America/New_York')?.toISOString()).toBe('2026-03-08T07:30:00.000Z');
    expect(zonedWallTimeToDate('2026-11-01T12:00', 'America/New_York')?.toISOString()).toBe('2026-11-01T17:00:00.000Z');
  });

  it('formats instants as datetime-local values in the user timezone and round-trips', () => {
    const instant = new Date('2026-10-14T07:30:00Z');
    expect(formatDateTimeLocalInput(instant, 'Asia/Shanghai')).toBe('2026-10-14T15:30');
    setUserTimezonePreference('Europe/London');
    const local = formatDateTimeLocalInput(instant);
    expect(local).toBe('2026-10-14T08:30');
    expect(wallTimeToRFC3339(local)).toBe('2026-10-14T07:30:00.000Z');
  });

  it('cron timezone falls back to the system display timezone before the browser', () => {
    expect(resolveCronTimezone('America/New_York')).toBe('America/New_York');
    expect(resolveCronTimezone('')).toBe(new Intl.DateTimeFormat().resolvedOptions().timeZone);
    setSystemTimezone('Asia/Tokyo');
    expect(resolveCronTimezone('')).toBe('Asia/Tokyo');
    expect(resolveCronTimezone('Bad/Zone')).toBe('Asia/Tokyo');
  });
});

describe('formatAxisTick', () => {
  afterEach(() => setUserTimezonePreference(''));

  const HOUR = 3_600_000;
  const DAY = 86_400_000;

  it('formats same-day short windows as HH:mm in the user timezone', () => {
    setUserTimezonePreference('Asia/Shanghai');
    const ts = Date.parse('2026-10-14T05:30:00Z');
    expect(formatAxisTick(ts, HOUR, {sameDay: true})).toBe('13:30');
    const fmt = createAxisTickFormatter({
      startMs: Date.parse('2026-10-14T04:00:00Z'),
      endMs: Date.parse('2026-10-14T06:00:00Z'),
    });
    expect(fmt(ts)).toBe('13:30');
  });

  it('includes MM/DD HH:mm for cross-day windows under 30 days including 24h crossing midnight', () => {
    setUserTimezonePreference('Asia/Shanghai');
    const startMs = Date.parse('2026-10-14T14:00:00Z');
    const endMs = Date.parse('2026-10-15T14:00:00Z');
    expect(isSameDayInZone(startMs, endMs, 'Asia/Shanghai')).toBe(false);
    const fmt24h = createAxisTickFormatter({startMs, endMs});
    expect(fmt24h(Date.parse('2026-10-14T16:00:00Z'))).toBe('10/15 00:00');
    expect(fmt24h(Date.parse('2026-10-14T15:30:00Z'))).toBe('10/14 23:30');

    const crossMidnightShort = createAxisTickFormatter({
      startMs: Date.parse('2026-10-14T15:30:00Z'),
      endMs: Date.parse('2026-10-14T16:30:00Z'),
    });
    expect(crossMidnightShort(Date.parse('2026-10-14T16:15:00Z'))).toBe('10/15 00:15');

    expect(
      formatAxisTick(Date.parse('2026-10-14T05:30:00Z'), 7 * DAY, {
        timeZone: 'America/New_York',
      }),
    ).toBe('10/14 01:30');
  });

  it('formats >=30d same-year spans as MM/DD and cross-year spans as YYYY/MM/DD', () => {
    setUserTimezonePreference('Asia/Shanghai');
    const ts = Date.parse('2026-10-14T16:30:00Z');
    expect(formatAxisTick(ts, 30 * DAY)).toBe('10/15');
    expect(formatAxisTick(ts, 365 * DAY)).toBe('2026/10/15');

    const crossYear = createAxisTickFormatter({
      startMs: Date.parse('2025-12-30T00:00:00Z'),
      endMs: Date.parse('2026-01-03T00:00:00Z'),
    });
    expect(isSameYearInZone(Date.parse('2025-12-30T00:00:00Z'), Date.parse('2026-01-03T00:00:00Z'), 'Asia/Shanghai')).toBe(false);
    expect(crossYear(Date.parse('2025-12-31T16:30:00Z'))).toBe('2026/01/01');
  });

  it('keeps unique CompositionChart period labels across cross-year, long-span, and DST boundaries', () => {
    const startMs = Date.parse('2026-12-31T03:09:00Z');
    const endMs = Date.parse('2027-01-01T03:09:00Z');
    const bucketMs = DAY / 8;
    const crossYearBuckets = Array.from({length: 8}, (_, i) => startMs + (i + 1) * bucketMs);
    const periods = formatCompositionPeriods(crossYearBuckets, {startMs, endMs}, {timeZone: 'UTC'});
    expect(periods).toHaveLength(8);
    expect(new Set(periods).size).toBe(8);
    expect(periods[0]).toBe('12/31 06:09');
    expect(periods[6]).toBe('01/01 00:09');
    expect(periods[7]).toBe('01/01 03:09');

    const dstFold = [
      Date.parse('2026-11-01T05:30:00Z'),
      Date.parse('2026-11-01T06:30:00Z'),
    ];
    const dstPeriods = formatCompositionPeriods(dstFold, undefined, {timeZone: 'America/New_York'});
    expect(dstPeriods).toHaveLength(2);
    expect(new Set(dstPeriods).size).toBe(2);
  });

  it('aligns zonedMidnightMs to local midnight in non-UTC timezones', () => {
    expect(zonedMidnightMs(2026, 10, 15, 'Asia/Shanghai')).toBe(Date.parse('2026-10-14T16:00:00Z'));
    expect(zonedMidnightMs(2026, 10, 15, 'UTC')).toBe(Date.parse('2026-10-15T00:00:00Z'));
  });

  it('caches isValidTimezone and Intl.DateTimeFormat instances across repeated calls', () => {
    clearTimezoneFormatterCachesForTest();
    setUserTimezonePreference('Asia/Shanghai');
    const OriginalDTF = Intl.DateTimeFormat;
    let constructs = 0;
    const SpyDTF = function (
      this: unknown,
      locales?: string | string[],
      options?: Intl.DateTimeFormatOptions,
    ) {
      constructs += 1;
      return new OriginalDTF(locales, options);
    } as unknown as typeof Intl.DateTimeFormat;
    vi.stubGlobal('Intl', {...Intl, DateTimeFormat: SpyDTF});
    try {
      const startMs = Date.parse('2026-10-08T00:00:00Z');
      const endMs = Date.parse('2026-10-15T00:00:00Z');
      const axisFormatter = createAxisTickFormatter({startMs, endMs});
      for (let i = 0; i < 240; i += 1) {
        const ts = startMs + i * 3_600_000;
        formatDateTimeMinuteTz(ts);
        axisFormatter(ts);
      }
      expect(constructs).toBeLessThanOrEqual(4);
    } finally {
      vi.unstubAllGlobals();
      clearTimezoneFormatterCachesForTest();
    }
  });
});
