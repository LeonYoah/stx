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

import {buildWorkbenchDeepLinkQuery} from '@/components/common/sync/task-alert-utils';
import {formatCompactNumber} from '@/components/common/dashboard/dashboard-format';
import type {NotificationRecipientUser} from '@/lib/services/monitoring';
import type {SyncJobInstance, SyncJobSummary} from '@/lib/services/sync';

export function jobDisplayName(job: {
  id: number;
  submit_spec?: {job_name?: unknown} | null;
  result_preview?: {job_name?: unknown} | null;
  task_name?: string | null;
  engine_job_id?: string | null;
}): string {
  const values = [
    job.submit_spec?.job_name,
    job.result_preview?.job_name,
    job.task_name,
    job.engine_job_id,
  ];
  for (const value of values) {
    if (typeof value === 'string' && value.trim()) {
      return value.trim();
    }
  }
  return `#${job.id}`;
}

export function jobWorkbenchHref(job: {
  task_id?: number;
  id?: number;
  job_id?: number;
}): string {
  const query = buildWorkbenchDeepLinkQuery({
    task: job.task_id ? String(job.task_id) : undefined,
    job: String(job.job_id ?? job.id ?? ''),
  });
  return query ? `/workbench?${query}` : '/workbench';
}

export function isRunningStatus(status: string): boolean {
  return status === 'running' || status === 'doing_savepoint';
}

export function jobTimeBounds(
  job: Pick<
    SyncJobSummary,
    'started_at' | 'created_at' | 'finished_at' | 'updated_at' | 'status'
  >,
): {startMs: number | null; endMs: number | null} {
  const parse = (value?: string) => {
    const ms = value ? Date.parse(value) : Number.NaN;
    return Number.isFinite(ms) ? ms : null;
  };
  const startMs = parse(job.started_at) ?? parse(job.created_at);
  if (isRunningStatus(job.status) || !job.finished_at) {
    return {startMs, endMs: null};
  }
  const finished = parse(job.finished_at);
  const updated = parse(job.updated_at);
  const after = (ms: number | null) =>
    ms !== null && (startMs === null || ms >= startMs) ? ms : null;
  return {startMs, endMs: after(finished) ?? after(updated)};
}

export function jobDurationSeconds(
  job: Pick<
    SyncJobSummary,
    'started_at' | 'created_at' | 'finished_at' | 'updated_at' | 'status'
  >,
  nowMs: number | null,
): number {
  const {startMs, endMs} = jobTimeBounds(job);
  const untilMs = endMs ?? (isRunningStatus(job.status) ? nowMs : null);
  if (startMs === null || untilMs === null || untilMs <= startMs) {
    return 0;
  }
  return (untilMs - startMs) / 1000;
}

export function formatJobDurationSeconds(
  seconds: number,
  units: {d: string; h: string; m: string; s: string},
): string {
  const total = Math.max(0, Math.floor(seconds));
  const days = Math.floor(total / 86400);
  const hours = Math.floor((total % 86400) / 3600);
  const minutes = Math.floor((total % 3600) / 60);
  const secs = total % 60;
  const pad = (v: number) => String(v).padStart(2, '0');
  if (days > 0) {
    return `${days}${units.d} ${pad(hours)}${units.h} ${pad(minutes)}${units.m} ${pad(secs)}${units.s}`;
  }
  if (hours > 0) {
    return `${hours}${units.h} ${pad(minutes)}${units.m} ${pad(secs)}${units.s}`;
  }
  if (minutes > 0) {
    return `${minutes}${units.m} ${pad(secs)}${units.s}`;
  }
  return `${secs}${units.s}`;
}

export function jobListRates(
  running: boolean,
  live: SyncJobInstance['live'],
  durationSeconds: number,
): {read?: number; write?: number; average: boolean} {
  if (running) {
    return {read: live?.read_qps, write: live?.write_qps, average: false};
  }
  if (!live || durationSeconds <= 0) {
    return {average: true};
  }
  const avg = (total?: number) =>
    total === undefined ? undefined : total / durationSeconds;
  return {
    read: avg(live.read_total),
    write: avg(live.write_total),
    average: true,
  };
}

export function resolveJobInitiatorName(
  job: Pick<SyncJobSummary, 'created_by'>,
  currentUserId?: number,
  currentUsername?: string,
  workspaceUsers: NotificationRecipientUser[] = [],
): string {
  if (!job.created_by) {
    return '-';
  }
  if (currentUserId && job.created_by === currentUserId) {
    return currentUsername || 'admin';
  }
  const matched = workspaceUsers.find((user) => user.id === job.created_by);
  if (matched?.username) {
    return matched.username;
  }
  if (matched?.nickname) {
    return matched.nickname;
  }
  if (job.created_by === 1) {
    return 'admin';
  }
  return `User #${job.created_by}`;
}

export function formatRatePair(
  read: number | undefined,
  write: number | undefined,
  unit = 'rows/s',
): string {
  const readText = formatCompactNumber(read);
  const writeText = formatCompactNumber(write);
  if (readText === '-' && writeText === '-') {
    return '-';
  }
  return `${readText} / ${writeText} ${unit}`;
}

export function formatTotalPair(
  read: number | undefined,
  write: number | undefined,
): string {
  if (read === undefined && write === undefined) {
    return '-';
  }
  return `${formatCompactNumber(read)} / ${formatCompactNumber(write)}`;
}
