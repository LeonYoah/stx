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

import type {SyncJobK8sEvent} from '@/lib/services/sync';

export interface ExtractedLogsSnapshot {
  logs: string;
  updatedAt?: string;
}

export interface ExtractedK8sEventsSnapshot {
  events: SyncJobK8sEvent[];
  capturedAt?: string;
}

function asRecord(value: unknown): Record<string, unknown> | null {
  return value && typeof value === 'object' && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : null;
}

function readOptionalString(...values: unknown[]): string | undefined {
  for (const value of values) {
    if (typeof value === 'string') {
      const trimmed = value.trim();
      if (trimmed) {
        return trimmed;
      }
    }
  }
  return undefined;
}

function joinLogContent(value: unknown): string {
  if (typeof value === 'string') {
    return value;
  }
  if (Array.isArray(value)) {
    return value
      .filter((item): item is string => typeof item === 'string')
      .join('\n');
  }
  const obj = asRecord(value);
  if (!obj) {
    return '';
  }
  const direct =
    readLogField(obj['logs']) ||
    readLogField(obj['content']) ||
    readLogField(obj['text']) ||
    readLogField(obj['tail']) ||
    readLogField(obj['lines']);
  return direct;
}

function readLogField(value: unknown): string {
  if (typeof value === 'string') {
    return value;
  }
  if (Array.isArray(value)) {
    return value
      .filter((item): item is string => typeof item === 'string')
      .join('\n');
  }
  return '';
}

export function extractFinalLogsSnapshot(
  resultPreview: unknown,
  role?: 'master' | 'worker',
): ExtractedLogsSnapshot | null {
  const preview = asRecord(resultPreview);
  if (!preview) {
    return null;
  }
  const raw = preview['final_logs_snapshot'];
  if (!raw) {
    return null;
  }
  if (typeof raw === 'string') {
    if (!raw.trim() || role === 'worker') {
      return null;
    }
    return {logs: raw};
  }
  const obj = asRecord(raw);
  if (!obj) {
    const joined = joinLogContent(raw);
    if (!joined.trim() || role === 'worker') {
      return null;
    }
    return {logs: joined};
  }
  const updatedAt = readOptionalString(
    obj['captured_at'],
    obj['updated_at'],
    obj['timestamp'],
    obj['saved_at'],
  );
  if (role && obj[role] !== undefined) {
    const scoped = joinLogContent(obj[role]);
    if (scoped.trim()) {
      return {logs: scoped, updatedAt};
    }
  }
  const roleScopedField =
    role === 'worker' ? obj['worker_logs'] : obj['master_logs'];
  const roleScopedText = readLogField(roleScopedField);
  if (roleScopedText.trim()) {
    return {logs: roleScopedText, updatedAt};
  }
  const explicitRole = readOptionalString(obj['role'])?.toLowerCase();
  if (role && explicitRole && explicitRole !== role) {
    return null;
  }
  if (role === 'worker' && obj['master'] !== undefined && obj['worker'] === undefined) {
    return null;
  }
  const logs = joinLogContent(obj);
  if (!logs.trim()) {
    return null;
  }
  return {logs, updatedAt};
}

export function normalizeSyncJobK8sEvent(raw: unknown): SyncJobK8sEvent | null {
  const obj = asRecord(raw);
  if (!obj) {
    return null;
  }
  const type = readOptionalString(obj['type']) || 'Normal';
  const reason = readOptionalString(obj['reason']) || '';
  const message = readOptionalString(obj['message']) || '';
  const objectKind =
    readOptionalString(
      obj['object_kind'],
      obj['involved_kind'],
      obj['objectKind'],
      obj['involvedKind'],
    ) || '';
  const objectName =
    readOptionalString(
      obj['object_name'],
      obj['involved_name'],
      obj['objectName'],
      obj['involvedName'],
    ) || '';
  const countNum = Number(obj['count']);
  const count = Number.isFinite(countNum) && countNum > 0 ? countNum : 1;
  const firstSeen = readOptionalString(
    obj['first_seen'],
    obj['first_timestamp'],
    obj['firstSeen'],
    obj['firstTimestamp'],
  );
  const lastSeen = readOptionalString(
    obj['last_seen'],
    obj['last_timestamp'],
    obj['lastSeen'],
    obj['lastTimestamp'],
  );
  return {
    type,
    reason,
    message,
    object_kind: objectKind,
    object_name: objectName,
    count,
    ...(firstSeen ? {first_seen: firstSeen} : {}),
    ...(lastSeen ? {last_seen: lastSeen} : {}),
  };
}

export function extractK8sEventsSnapshot(
  resultPreview: unknown,
): ExtractedK8sEventsSnapshot | null {
  const preview = asRecord(resultPreview);
  if (!preview) {
    return null;
  }
  const raw = preview['k8s_events_snapshot'];
  if (!raw) {
    return null;
  }
  let rawItems: unknown[] = [];
  let capturedAt: string | undefined;
  if (Array.isArray(raw)) {
    rawItems = raw;
  } else {
    const obj = asRecord(raw);
    if (!obj) {
      return null;
    }
    capturedAt = readOptionalString(
      obj['captured_at'],
      obj['updated_at'],
      obj['timestamp'],
      obj['saved_at'],
    );
    if (Array.isArray(obj['events'])) {
      rawItems = obj['events'];
    } else if (Array.isArray(obj['items'])) {
      rawItems = obj['items'];
    }
  }
  const events = rawItems
    .map((item) => normalizeSyncJobK8sEvent(item))
    .filter((item): item is SyncJobK8sEvent => item !== null);
  if (events.length === 0) {
    return null;
  }
  return {events, capturedAt};
}

export function filterArchivedLogLines(
  logs: string,
  filterMode: 'all' | 'warn' | 'error',
): string {
  if (!logs || filterMode === 'all') {
    return logs;
  }
  const lines = logs.replace(/\r\n/g, '\n').replace(/\r/g, '\n').split('\n');
  return lines
    .filter((line) => {
      const upper = line.toUpperCase();
      if (filterMode === 'error') {
        return upper.includes('ERROR');
      }
      return upper.includes('WARN') || upper.includes('WARNING');
    })
    .join('\n');
}

export function isCheckpointTerminalStatus(status?: string | null): boolean {
  const normalized = String(status || '')
    .trim()
    .toUpperCase();
  return (
    normalized === 'SUCCESS' ||
    normalized === 'FINISHED' ||
    normalized === 'FAILED' ||
    normalized === 'CANCELED' ||
    normalized === 'CANCELLED' ||
    normalized === 'SAVEPOINT_DONE' ||
    normalized === 'SAVEDPOINT_DONE'
  );
}
