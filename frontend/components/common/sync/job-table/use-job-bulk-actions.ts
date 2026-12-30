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

'use client';

import {useCallback, useState} from 'react';
import services from '@/lib/services';
import type {
  SyncJobStatus,
  SyncJobSummary,
  SyncRestoreMode,
} from '@/lib/services/sync';
import {buildRecoverRequest, restoreModeRestriction} from './job-recovery';
import {isForceStoppable, submitSpecExecutionMode} from '../sync-studio-utils';

export type JobBulkAction =
  | 'stop'
  | 'savepointStop'
  | 'forceStop'
  | 'recover'
  | 'delete';

export const RECOVERABLE_JOB_STATUSES = [
  'savepoint_done',
  'failed',
  'canceled',
] as const;

export type JobBulkSkipReason =
  | 'external'
  | 'no_permission'
  | 'local'
  | 'preview'
  | 'no_job_id'
  | 'batch_no_checkpoint'
  | 'restore_version'
  | 'application_savepoint'
  | 'status_filtered'
  | 'ineligible_status';

export interface JobBulkRunOptions {
  restoreMode?: SyncRestoreMode;
  allowedRecoverStatuses?: SyncJobStatus[];
}

export interface JobBulkSelectionSummary {
  eligible: number;
  skipped: number;
  reasons: Partial<Record<JobBulkSkipReason, number>>;
}

const STOPPABLE: SyncJobStatus[] = ['pending', 'running', 'failing', 'doing_savepoint'];
const DELETABLE: SyncJobStatus[] = [
  'success',
  'savepoint_done',
  'failed',
  'canceled',
];

export function isBatchWithoutCheckpoint(job: SyncJobSummary): boolean {
  const mode = job.mode ?? job.submit_spec.mode;
  return mode === 'batch' && job.submit_spec.checkpoint_enabled !== true;
}

function hasPlatformJobID(job: SyncJobSummary): boolean {
  return String(job.platform_job_id ?? '').trim() !== '';
}

function hasPermission(action: JobBulkAction, job: SyncJobSummary): boolean {
  if (action === 'delete') {
    return job.can_delete !== false;
  }
  if (action === 'forceStop') {
    return job.can_force_stop !== false;
  }
  return job.can_stop !== false;
}

export function getJobBulkSkipReason(
  action: JobBulkAction,
  job: SyncJobSummary,
  options?: JobBulkRunOptions,
): JobBulkSkipReason | null {
  if (action === 'recover') {
    if (job.source === 'external') {
      return 'external';
    }
    if (job.can_recover === false) {
      return 'no_permission';
    }
    if (job.run_type === 'preview') {
      return 'preview';
    }
    if (submitSpecExecutionMode(job.submit_spec) === 'local') {
      return 'local';
    }
    if (!hasPlatformJobID(job)) {
      return 'no_job_id';
    }
    if (!RECOVERABLE_JOB_STATUSES.includes(job.status as (typeof RECOVERABLE_JOB_STATUSES)[number])) {
      return 'ineligible_status';
    }
    if (
      options?.allowedRecoverStatuses &&
      !options.allowedRecoverStatuses.includes(job.status)
    ) {
      return 'status_filtered';
    }
    return restoreModeRestriction(job, options?.restoreMode);
  }

  if (!hasPermission(action, job)) {
    return 'no_permission';
  }
  if (action === 'savepointStop') {
    if (job.status !== 'running') {
      return 'ineligible_status';
    }
    if (submitSpecExecutionMode(job.submit_spec) === 'local') {
      return 'local';
    }
    if (isBatchWithoutCheckpoint(job)) {
      return 'batch_no_checkpoint';
    }
    return null;
  }
  if (action === 'stop' && !STOPPABLE.includes(job.status)) {
    return 'ineligible_status';
  }
  if (action === 'forceStop' && !isForceStoppable(job)) {
    return 'ineligible_status';
  }
  if (action === 'delete' && !DELETABLE.includes(job.status)) {
    return 'ineligible_status';
  }
  return null;
}

export function canApplyJobBulkAction(
  action: JobBulkAction,
  job: SyncJobSummary,
  options?: JobBulkRunOptions,
): boolean {
  return getJobBulkSkipReason(action, job, options) === null;
}

export function summarizeJobBulkSelection(
  action: JobBulkAction,
  jobs: SyncJobSummary[],
  options?: JobBulkRunOptions,
): JobBulkSelectionSummary {
  const summary: JobBulkSelectionSummary = {
    eligible: 0,
    skipped: 0,
    reasons: {},
  };
  for (const job of jobs) {
    const reason = getJobBulkSkipReason(action, job, options);
    if (reason === null) {
      summary.eligible += 1;
    } else {
      summary.skipped += 1;
      summary.reasons[reason] = (summary.reasons[reason] ?? 0) + 1;
    }
  }
  return summary;
}

export interface JobBulkResult {
  action: JobBulkAction;
  ok: number;
  skipped: number;
  skipReasons: Partial<Record<JobBulkSkipReason, number>>;
  failures: {id: number; message: string}[];
  deletedIds?: number[];
  stopped?: SyncJobSummary[];
}

export function useJobBulkActions(onDone?: () => void) {
  const [running, setRunning] = useState<JobBulkAction | null>(null);
  const [result, setResult] = useState<JobBulkResult | null>(null);

  const run = useCallback(
    async (
      action: JobBulkAction,
      jobs: SyncJobSummary[],
      options?: JobBulkRunOptions,
    ): Promise<JobBulkResult> => {
      setRunning(action);
      const preview = summarizeJobBulkSelection(action, jobs, options);
      const outcome: JobBulkResult = {
        action,
        ok: 0,
        skipped: preview.skipped,
        skipReasons: preview.reasons,
        failures: [],
      };
      try {
        const eligible = jobs.filter((job) =>
          canApplyJobBulkAction(action, job, options),
        );
        if (action === 'delete') {
          outcome.deletedIds = [];
          if (eligible.length > 0) {
            try {
              const res = await services.sync.deleteJobs(
                eligible.map((job) => job.id),
              );
              outcome.ok = res.deleted.length;
              outcome.deletedIds = res.deleted;
              outcome.skipped += res.skipped.length;
              outcome.failures = res.failed;
            } catch (err) {
              const message = err instanceof Error ? err.message : String(err);
              outcome.failures = eligible.map((job) => ({id: job.id, message}));
            }
          }
          return outcome;
        }
        for (const job of eligible) {
          try {
            if (action === 'stop') {
              await services.sync.cancelJob(job.id, {
                stop_with_savepoint: false,
              });
            } else if (action === 'savepointStop') {
              await services.sync.cancelJob(job.id, {
                stop_with_savepoint: true,
              });
            } else if (action === 'forceStop') {
              const stopped = await services.sync.forceStopJob(job.id);
              if (stopped) {
                (outcome.stopped ??= []).push(stopped);
              }
            } else {
              await services.sync.recoverJob(
                job.id,
                buildRecoverRequest(options?.restoreMode),
              );
            }
            outcome.ok += 1;
          } catch (err) {
            outcome.failures.push({
              id: job.id,
              message: err instanceof Error ? err.message : String(err),
            });
          }
        }
      } finally {
        setRunning(null);
        setResult(outcome);
        onDone?.();
      }
      return outcome;
    },
    [onDone],
  );

  return {running, result, run, clearResult: () => setResult(null)};
}
