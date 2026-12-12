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

export type DashboardFocusMetric = 'cpu' | 'mem' | 'disk';

export type EmbeddedObservabilityRange = '15m' | '1h' | '6h';

export const EMBEDDED_OBSERVABILITY_RANGES: readonly EmbeddedObservabilityRange[] = [
  '15m',
  '1h',
  '6h',
];

const ALERT_LEAD_MS = 30 * 60 * 1000;
const ALERT_MIN_TRAIL_MS = 5 * 60 * 1000;
const JOB_WINDOW_PAD_MS = 60 * 1000;

export function parsePositiveIntId(raw?: string | number | null): number | undefined {
  if (raw === null || raw === undefined || raw === '') {
    return undefined;
  }
  const num = typeof raw === 'number' ? raw : Number(String(raw).trim());
  return Number.isInteger(num) && num > 0 ? num : undefined;
}

export function normalizeFocusMetric(raw?: string | null): DashboardFocusMetric | '' {
  const value = (raw ?? '').trim().toLowerCase();
  if (value === 'cpu' || value === 'mem' || value === 'disk') {
    return value;
  }
  return '';
}

export function normalizeNodeParam(raw?: string | null): string {
  const value = (raw ?? '').trim();
  if (!value || value.toLowerCase() === 'all') {
    return '';
  }
  return value;
}

export function buildAlertTimeWindow(
  firedAt?: string | null,
  nowMs: number = Date.now(),
): {start?: number; end?: number} {
  if (!firedAt) {
    return {};
  }
  const firedMs = Date.parse(firedAt);
  if (!Number.isFinite(firedMs) || firedMs <= 0) {
    return {};
  }
  const start = Math.max(1, Math.floor(firedMs - ALERT_LEAD_MS));
  const end = Math.floor(Math.max(nowMs, firedMs + ALERT_MIN_TRAIL_MS));
  if (end <= start) {
    return {};
  }
  return {start, end};
}

export function buildJobTimeWindow(
  startedAt?: string | null,
  finishedAt?: string | null,
  nowMs: number = Date.now(),
): {start?: number; end?: number} {
  if (!startedAt) {
    return {};
  }
  const startMs = Date.parse(startedAt);
  if (!Number.isFinite(startMs) || startMs <= 0) {
    return {};
  }
  const finishedMs = finishedAt ? Date.parse(finishedAt) : NaN;
  const endBase =
    Number.isFinite(finishedMs) && finishedMs > startMs ? finishedMs : Math.max(nowMs, startMs);
  const start = Math.max(1, Math.floor(startMs - JOB_WINDOW_PAD_MS));
  const end = Math.floor(endBase + JOB_WINDOW_PAD_MS);
  if (end <= start) {
    return {};
  }
  return {start, end};
}

function appendWindowParams(
  params: URLSearchParams,
  options: {range?: string; start?: number; end?: number},
) {
  if (
    options.start &&
    options.end &&
    Number.isFinite(options.start) &&
    Number.isFinite(options.end) &&
    options.end > options.start
  ) {
    params.set('start', String(Math.floor(options.start)));
    params.set('end', String(Math.floor(options.end)));
  } else if (options.range && options.range.trim()) {
    params.set('range', options.range.trim());
  }
}

export function buildClusterDashboardHref(options: {
  clusterId?: number | string;
  node?: string;
  range?: string;
  start?: number;
  end?: number;
  focus?: DashboardFocusMetric;
}): string {
  const params = new URLSearchParams();
  params.set('tab', 'cluster');
  const clusterId = parsePositiveIntId(options.clusterId);
  if (clusterId) {
    params.set('cluster', String(clusterId));
  }
  const node = normalizeNodeParam(options.node);
  if (node) {
    params.set('node', node);
  }
  appendWindowParams(params, options);
  if (options.focus) {
    params.set('focus', options.focus);
  }
  return `/dashboard?${params.toString()}`;
}

export function buildJobsDashboardHref(options: {
  clusterId?: number | string;
  range?: string;
  start?: number;
  end?: number;
}): string {
  const params = new URLSearchParams();
  params.set('tab', 'jobs');
  const clusterId = parsePositiveIntId(options.clusterId);
  if (clusterId) {
    params.set('cluster', String(clusterId));
  }
  appendWindowParams(params, options);
  return `/dashboard?${params.toString()}`;
}

export function buildHostDashboardHref(options: {
  host?: number | string;
  clusterId?: number | string;
  range?: string;
  start?: number;
  end?: number;
  focus?: DashboardFocusMetric;
}): string {
  const params = new URLSearchParams();
  params.set('tab', 'hosts');
  const host = options.host !== undefined && options.host !== null ? String(options.host).trim() : '';
  if (host) {
    params.set('host', host);
  }
  const clusterId = parsePositiveIntId(options.clusterId);
  if (clusterId) {
    params.set('cluster', String(clusterId));
  }
  appendWindowParams(params, options);
  if (options.focus) {
    params.set('focus', options.focus);
  }
  return `/dashboard?${params.toString()}`;
}

export function buildAlertsHref(options?: {
  clusterId?: number | string;
  status?: 'firing' | 'resolved' | 'closed' | 'acknowledged' | 'silenced';
}): string {
  const params = new URLSearchParams();
  params.set('tab', 'alerts');
  const clusterId = parsePositiveIntId(options?.clusterId);
  if (clusterId) {
    params.set('cluster_id', String(clusterId));
  }
  if (options?.status) {
    params.set('status', options.status);
  }
  return `/monitoring?${params.toString()}`;
}

export function buildClusterDetailHref(
  clusterId: number | string,
  tab?: 'overview' | 'nodes' | 'configs' | 'runtime' | 'ops',
): string {
  const id = parsePositiveIntId(clusterId);
  if (!id) {
    return '/clusters';
  }
  return tab ? `/clusters/${id}?tab=${tab}` : `/clusters/${id}`;
}

export function buildHostDetailHref(hostId: number | string): string {
  const id = parsePositiveIntId(hostId);
  return id ? `/hosts/${id}` : '/hosts';
}

export function buildPlatformMonitoringHref(): string {
  return '/dashboard?tab=platform';
}
