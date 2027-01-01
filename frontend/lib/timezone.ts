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

export const TIMEZONE_STORAGE_KEY = 'stx.user.timezone';

export const FOLLOW_BROWSER_TIMEZONE = '';

const DAY_MS = 86_400_000;
const MONTH_SPAN_MS = 30 * DAY_MS;
const YEAR_SPAN_MS = 365 * DAY_MS;
const MAX_TIMEZONE_CACHE_SIZE = 256;
const MAX_FORMATTER_CACHE_SIZE = 256;

let userTimezone: string | null = null;

const validTimezoneCache = new Map<string, boolean>();
const formatterCache = new Map<string, Intl.DateTimeFormat>();

function setBounded<K, V>(cache: Map<K, V>, key: K, value: V, limit: number): void {
  if (cache.size >= limit && !cache.has(key)) {
    const oldest = cache.keys().next().value;
    if (oldest !== undefined) {
      cache.delete(oldest);
    }
  }
  cache.set(key, value);
}

function getCachedFormatter(
  locale: string,
  timeZone: string,
  optionsKey: string,
  options: Intl.DateTimeFormatOptions,
): Intl.DateTimeFormat {
  const cacheKey = `${locale}|${timeZone}|${optionsKey}`;
  const existing = formatterCache.get(cacheKey);
  if (existing) {
    return existing;
  }
  const formatter = new Intl.DateTimeFormat(locale, {...options, timeZone});
  setBounded(formatterCache, cacheKey, formatter, MAX_FORMATTER_CACHE_SIZE);
  return formatter;
}

const FALLBACK_TIMEZONES = [
  'UTC',
  'Asia/Shanghai',
  'Asia/Hong_Kong',
  'Asia/Tokyo',
  'Asia/Singapore',
  'Asia/Kolkata',
  'Europe/London',
  'Europe/Berlin',
  'Europe/Paris',
  'America/New_York',
  'America/Chicago',
  'America/Los_Angeles',
  'Australia/Sydney',
];

export function isValidTimezone(value: string | null | undefined): value is string {
  if (!value) {
    return false;
  }
  const cached = validTimezoneCache.get(value);
  if (cached !== undefined) {
    return cached;
  }
  let valid = false;
  try {
    new Intl.DateTimeFormat('en-US', {timeZone: value});
    valid = true;
  } catch {
    valid = false;
  }
  setBounded(validTimezoneCache, value, valid, MAX_TIMEZONE_CACHE_SIZE);
  return valid;
}

export function getBrowserTimezone(): string {
  try {
    return new Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC';
  } catch {
    return 'UTC';
  }
}

function readStoredTimezone(): string {
  if (typeof window === 'undefined') {
    return FOLLOW_BROWSER_TIMEZONE;
  }
  try {
    const stored = window.localStorage.getItem(TIMEZONE_STORAGE_KEY) || '';
    return isValidTimezone(stored) ? stored : FOLLOW_BROWSER_TIMEZONE;
  } catch {
    return FOLLOW_BROWSER_TIMEZONE;
  }
}

export function getUserTimezonePreference(): string {
  if (userTimezone === null) {
    userTimezone = readStoredTimezone();
  }
  return userTimezone;
}

export function setUserTimezonePreference(value: string | null | undefined): void {
  const next = isValidTimezone(value) ? value : FOLLOW_BROWSER_TIMEZONE;
  userTimezone = next;
  if (typeof window !== 'undefined') {
    try {
      if (next) {
        window.localStorage.setItem(TIMEZONE_STORAGE_KEY, next);
      } else {
        window.localStorage.removeItem(TIMEZONE_STORAGE_KEY);
      }
    } catch {
      return;
    }
  }
}

export function resolveDisplayTimezone(): string {
  return getUserTimezonePreference() || getBrowserTimezone();
}

export function listTimezones(): string[] {
  const intl = Intl as unknown as {supportedValuesOf?: (key: string) => string[]};
  let values: string[] = [];
  try {
    values = intl.supportedValuesOf ? intl.supportedValuesOf('timeZone') : [];
  } catch {
    values = [];
  }
  const merged = new Set<string>(['UTC', ...(values.length ? values : FALLBACK_TIMEZONES)]);
  return Array.from(merged);
}

type TimeInput = string | number | Date | null | undefined;

const NAIVE_DATETIME = /^\d{4}-\d{2}-\d{2}[ T]\d{2}:\d{2}(:\d{2}(\.\d+)?)?$/;

export function parseTime(value: TimeInput): Date | null {
  if (value === null || value === undefined || value === '') {
    return null;
  }
  if (value instanceof Date) {
    return Number.isNaN(value.getTime()) ? null : value;
  }
  if (typeof value === 'number') {
    const date = new Date(value);
    return Number.isNaN(date.getTime()) ? null : date;
  }
  const trimmed = value.trim();
  const normalized = NAIVE_DATETIME.test(trimmed) ? `${trimmed.replace(' ', 'T')}Z` : trimmed;
  const date = new Date(normalized);
  if (Number.isNaN(date.getTime()) || date.getUTCFullYear() <= 1) {
    return null;
  }
  return date;
}

export interface FormatTimeOptions {
  timeZone?: string;
  locale?: string;
  fallback?: string;
}

export interface FormatAxisTickOptions extends FormatTimeOptions {
  sameDay?: boolean;
  crossYear?: boolean;
}

function resolveZone(timeZone?: string): string {
  return isValidTimezone(timeZone) ? timeZone : resolveDisplayTimezone();
}

function format(
  value: TimeInput,
  optionsKey: string,
  parts: Intl.DateTimeFormatOptions,
  options: FormatTimeOptions = {},
): string {
  const date = parseTime(value);
  if (!date) {
    return options.fallback ?? '-';
  }
  const timeZone = resolveZone(options.timeZone);
  const locale = options.locale ?? 'zh-CN';
  try {
    return getCachedFormatter(locale, timeZone, optionsKey, {hour12: false, ...parts}).format(date);
  } catch {
    return date.toISOString();
  }
}

const DATETIME_OPTIONS: Intl.DateTimeFormatOptions = {
  year: 'numeric',
  month: '2-digit',
  day: '2-digit',
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
};

const DATETIME_MINUTE_OPTIONS: Intl.DateTimeFormatOptions = {
  year: 'numeric',
  month: '2-digit',
  day: '2-digit',
  hour: '2-digit',
  minute: '2-digit',
};

const DATE_OPTIONS: Intl.DateTimeFormatOptions = {
  year: 'numeric',
  month: '2-digit',
  day: '2-digit',
};

const TIME_OPTIONS: Intl.DateTimeFormatOptions = {
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
};

const WALL_FIELDS_OPTIONS: Intl.DateTimeFormatOptions = {
  hourCycle: 'h23',
  year: 'numeric',
  month: '2-digit',
  day: '2-digit',
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
};

export function formatDateTimeTz(value: TimeInput, options?: FormatTimeOptions): string {
  return format(value, 'ymdhms', DATETIME_OPTIONS, options);
}

export function formatDateTimeMinuteTz(value: TimeInput, options?: FormatTimeOptions): string {
  return format(value, 'ymdhm', DATETIME_MINUTE_OPTIONS, options);
}

export function formatDateTz(value: TimeInput, options?: FormatTimeOptions): string {
  return format(value, 'ymd', DATE_OPTIONS, options);
}

export function formatTimeTz(value: TimeInput, options?: FormatTimeOptions): string {
  return format(value, 'hms', TIME_OPTIONS, options);
}

let systemTimezone = '';

export function setSystemTimezone(value: string | null | undefined): void {
  systemTimezone = isValidTimezone(value) ? value : '';
}

export function getSystemTimezone(): string {
  return systemTimezone;
}

export function resolveCronTimezone(taskTimezone?: string | null): string {
  if (isValidTimezone(taskTimezone)) {
    return taskTimezone;
  }
  return getSystemTimezone() || getBrowserTimezone();
}

const pad2 = (value: number) => String(value).padStart(2, '0');

export interface ZonedDateParts {
  year: number;
  month: number;
  day: number;
  hour: number;
  minute: number;
  second: number;
}

function wallFieldsInZone(date: Date, timeZone: string): ZonedDateParts {
  const parts = getCachedFormatter('en-US', timeZone, 'wall-h23', WALL_FIELDS_OPTIONS).formatToParts(date);
  let year = 0;
  let month = 0;
  let day = 0;
  let hour = 0;
  let minute = 0;
  let second = 0;
  for (const part of parts) {
    if (part.type === 'year') {
      year = Number(part.value);
    } else if (part.type === 'month') {
      month = Number(part.value);
    } else if (part.type === 'day') {
      day = Number(part.value);
    } else if (part.type === 'hour') {
      hour = Number(part.value) % 24;
    } else if (part.type === 'minute') {
      minute = Number(part.value);
    } else if (part.type === 'second') {
      second = Number(part.value);
    }
  }
  return {year, month, day, hour, minute, second};
}

export function getZonedDateParts(value: TimeInput, timeZone?: string): ZonedDateParts | null {
  const date = parseTime(value);
  if (!date) {
    return null;
  }
  return wallFieldsInZone(date, resolveZone(timeZone));
}

export function isSameDayInZone(startMs: number, endMs: number, timeZone?: string): boolean {
  const start = parseTime(startMs);
  const end = parseTime(endMs);
  if (!start || !end) {
    return false;
  }
  const zone = resolveZone(timeZone);
  const a = wallFieldsInZone(start, zone);
  const b = wallFieldsInZone(end, zone);
  return a.year === b.year && a.month === b.month && a.day === b.day;
}

export function isSameYearInZone(startMs: number, endMs: number, timeZone?: string): boolean {
  const start = parseTime(startMs);
  const end = parseTime(endMs);
  if (!start || !end) {
    return true;
  }
  const zone = resolveZone(timeZone);
  return wallFieldsInZone(start, zone).year === wallFieldsInZone(end, zone).year;
}

function formatAxisTickResolved(
  ts: number,
  safeSpan: number,
  zone: string,
  sameDay: boolean,
  crossYear: boolean,
  fallback: string,
): string {
  const date = parseTime(ts);
  if (!date) {
    return fallback;
  }
  const f = wallFieldsInZone(date, zone);
  if (crossYear) {
    if (safeSpan >= MONTH_SPAN_MS) {
      return `${f.year}/${pad2(f.month)}/${pad2(f.day)}`;
    }
    return `${f.year}/${pad2(f.month)}/${pad2(f.day)} ${pad2(f.hour)}:${pad2(f.minute)}`;
  }
  if (safeSpan >= MONTH_SPAN_MS) {
    return `${pad2(f.month)}/${pad2(f.day)}`;
  }
  if (sameDay && safeSpan < DAY_MS) {
    return `${pad2(f.hour)}:${pad2(f.minute)}`;
  }
  return `${pad2(f.month)}/${pad2(f.day)} ${pad2(f.hour)}:${pad2(f.minute)}`;
}

export function formatAxisTick(
  ts: number,
  spanMs: number,
  options: FormatAxisTickOptions = {},
): string {
  const zone = resolveZone(options.timeZone);
  const safeSpan = Number.isFinite(spanMs) ? Math.max(0, spanMs) : 0;
  const crossYear = options.crossYear ?? safeSpan >= YEAR_SPAN_MS;
  const sameDay = options.sameDay ?? safeSpan < DAY_MS;
  return formatAxisTickResolved(ts, safeSpan, zone, sameDay, crossYear, options.fallback ?? '-');
}

export function createAxisTickFormatter(
  window?: {startMs?: number; endMs?: number} | null,
  options: FormatTimeOptions = {},
): (ts: number) => string {
  const zone = resolveZone(options.timeZone);
  const fallback = options.fallback ?? '-';
  const hasWindow =
    window !== null &&
    window !== undefined &&
    typeof window.startMs === 'number' &&
    typeof window.endMs === 'number' &&
    Number.isFinite(window.startMs) &&
    Number.isFinite(window.endMs) &&
    window.endMs > window.startMs;
  if (!hasWindow) {
    return (ts: number) => formatAxisTickResolved(ts, 0, zone, true, false, fallback);
  }
  const startMs = window.startMs as number;
  const endMs = window.endMs as number;
  const spanMs = endMs - startMs;
  const startParts = wallFieldsInZone(new Date(startMs), zone);
  const endParts = wallFieldsInZone(new Date(endMs), zone);
  const sameDay =
    startParts.year === endParts.year &&
    startParts.month === endParts.month &&
    startParts.day === endParts.day;
  const crossYear = startParts.year !== endParts.year || spanMs >= YEAR_SPAN_MS;
  return (ts: number) => formatAxisTickResolved(ts, spanMs, zone, sameDay, crossYear, fallback);
}

export function formatCompositionPeriods(
  timestamps: readonly number[],
  window?: {startMs?: number; endMs?: number} | null,
  options: FormatTimeOptions = {},
): string[] {
  if (timestamps.length === 0) {
    return [];
  }
  const zone = resolveZone(options.timeZone);
  const fallback = options.fallback ?? '-';
  const hasWindow =
    window !== null &&
    window !== undefined &&
    typeof window.startMs === 'number' &&
    typeof window.endMs === 'number' &&
    Number.isFinite(window.startMs) &&
    Number.isFinite(window.endMs) &&
    window.endMs > window.startMs;
  const startMs = hasWindow ? (window.startMs as number) : timestamps[0];
  const endMs = hasWindow ? (window.endMs as number) : timestamps[timestamps.length - 1];
  const spanMs = Math.max(0, endMs - startMs);
  const sameDay = isSameDayInZone(startMs, endMs, zone);
  const crossYear = !isSameYearInZone(startMs, endMs, zone) || spanMs >= YEAR_SPAN_MS;
  const baseLabels = timestamps.map((ts) =>
    formatAxisTickResolved(ts, spanMs, zone, sameDay, crossYear, fallback),
  );
  if (new Set(baseLabels).size === baseLabels.length) {
    return baseLabels;
  }
  const minuteLabels = timestamps.map((ts) =>
    formatDateTimeMinuteTz(ts, {...options, timeZone: zone}),
  );
  if (new Set(minuteLabels).size === minuteLabels.length) {
    return minuteLabels;
  }
  const seen = new Map<string, number>();
  return timestamps.map((ts) => {
    const label = formatDateTimeTz(ts, {...options, timeZone: zone});
    const count = (seen.get(label) ?? 0) + 1;
    seen.set(label, count);
    return count === 1 ? label : `${label} (${count})`;
  });
}

export function clearTimezoneFormatterCachesForTest(): void {
  validTimezoneCache.clear();
  formatterCache.clear();
}

export function timezoneOffsetMs(date: Date, timeZone: string): number {
  const f = wallFieldsInZone(date, timeZone);
  const asUTC = Date.UTC(f.year, f.month - 1, f.day, f.hour, f.minute, f.second);
  return asUTC - Math.floor(date.getTime() / 1000) * 1000;
}

export function zonedMidnightMs(
  year: number,
  month: number,
  day: number,
  timeZone?: string,
): number {
  const zone = resolveZone(timeZone);
  const wallAsUTC = Date.UTC(year, month - 1, day, 0, 0, 0, 0);
  let instant = wallAsUTC - timezoneOffsetMs(new Date(wallAsUTC), zone);
  instant = wallAsUTC - timezoneOffsetMs(new Date(instant), zone);
  return instant;
}

const WALL_TIME = /^(\d{4})-(\d{2})-(\d{2})(?:[T ](\d{2}):(\d{2})(?::(\d{2})(?:\.(\d{1,3}))?)?)?$/;

export function zonedWallTimeToDate(value: string, timeZone?: string): Date | null {
  const match = WALL_TIME.exec((value || '').trim());
  if (!match) {
    return null;
  }
  const zone = resolveZone(timeZone);
  const [, y, mo, d, h = '0', mi = '0', s = '0', ms = '0'] = match;
  const wallAsUTC = Date.UTC(Number(y), Number(mo) - 1, Number(d), Number(h), Number(mi), Number(s), Number(ms.padEnd(3, '0')));
  let instant = wallAsUTC - timezoneOffsetMs(new Date(wallAsUTC), zone);
  instant = wallAsUTC - timezoneOffsetMs(new Date(instant), zone);
  return new Date(instant);
}

export function wallTimeToRFC3339(value: string, timeZone?: string): string | undefined {
  const date = zonedWallTimeToDate(value, timeZone);
  return date ? date.toISOString() : undefined;
}

export function formatDateTimeLocalInput(date: Date, timeZone?: string): string {
  const zone = resolveZone(timeZone);
  const f = wallFieldsInZone(date, zone);
  return `${f.year}-${pad2(f.month)}-${pad2(f.day)}T${pad2(f.hour)}:${pad2(f.minute)}`;
}
