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

let userTimezone: string | null = null;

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
  try {
    new Intl.DateTimeFormat('en-US', {timeZone: value});
    return true;
  } catch {
    return false;
  }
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

function format(value: TimeInput, parts: Intl.DateTimeFormatOptions, options: FormatTimeOptions = {}): string {
  const date = parseTime(value);
  if (!date) {
    return options.fallback ?? '-';
  }
  const timeZone = resolveZone(options.timeZone);
  try {
    return new Intl.DateTimeFormat(options.locale ?? 'zh-CN', {hour12: false, ...parts, timeZone}).format(date);
  } catch {
    return date.toISOString();
  }
}

export function formatDateTimeTz(value: TimeInput, options?: FormatTimeOptions): string {
  return format(
    value,
    {year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit'},
    options,
  );
}

export function formatDateTimeMinuteTz(value: TimeInput, options?: FormatTimeOptions): string {
  return format(value, {year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit'}, options);
}

export function formatDateTz(value: TimeInput, options?: FormatTimeOptions): string {
  return format(value, {year: 'numeric', month: '2-digit', day: '2-digit'}, options);
}

export function formatTimeTz(value: TimeInput, options?: FormatTimeOptions): string {
  return format(value, {hour: '2-digit', minute: '2-digit', second: '2-digit'}, options);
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
  const parts = new Intl.DateTimeFormat('en-US', {
    timeZone,
    hourCycle: 'h23',
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
  }).formatToParts(date);
  const get = (type: string) => Number(parts.find((part) => part.type === type)?.value ?? 0);
  return {
    year: get('year'),
    month: get('month'),
    day: get('day'),
    hour: get('hour') % 24,
    minute: get('minute'),
    second: get('second'),
  };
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

export function formatAxisTick(
  ts: number,
  spanMs: number,
  options: FormatAxisTickOptions = {},
): string {
  const date = parseTime(ts);
  if (!date) {
    return options.fallback ?? '-';
  }
  const zone = resolveZone(options.timeZone);
  const f = wallFieldsInZone(date, zone);
  const safeSpan = Number.isFinite(spanMs) ? Math.max(0, spanMs) : 0;
  const crossYear = options.crossYear ?? safeSpan >= YEAR_SPAN_MS;
  if (crossYear) {
    return `${f.year}/${pad2(f.month)}/${pad2(f.day)}`;
  }
  if (safeSpan >= MONTH_SPAN_MS) {
    return `${pad2(f.month)}/${pad2(f.day)}`;
  }
  const sameDay = options.sameDay ?? safeSpan < DAY_MS;
  if (sameDay && safeSpan < DAY_MS) {
    return `${pad2(f.hour)}:${pad2(f.minute)}`;
  }
  return `${pad2(f.month)}/${pad2(f.day)} ${pad2(f.hour)}:${pad2(f.minute)}`;
}

export function createAxisTickFormatter(
  window?: {startMs?: number; endMs?: number} | null,
  options: FormatTimeOptions = {},
): (ts: number) => string {
  const hasWindow =
    window !== null &&
    window !== undefined &&
    typeof window.startMs === 'number' &&
    typeof window.endMs === 'number' &&
    Number.isFinite(window.startMs) &&
    Number.isFinite(window.endMs) &&
    window.endMs > window.startMs;
  if (!hasWindow) {
    return (ts: number) => formatAxisTick(ts, 0, {...options, sameDay: true});
  }
  const startMs = window.startMs as number;
  const endMs = window.endMs as number;
  const spanMs = endMs - startMs;
  return (ts: number) =>
    formatAxisTick(ts, spanMs, {
      ...options,
      sameDay: isSameDayInZone(startMs, endMs, options.timeZone),
      crossYear: !isSameYearInZone(startMs, endMs, options.timeZone),
    });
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
