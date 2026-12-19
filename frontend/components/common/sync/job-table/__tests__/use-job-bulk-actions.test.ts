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

import {describe, expect, it} from 'vitest';
import type {SyncJobStatus, SyncJobSummary} from '@/lib/services/sync';
import {
  canApplyJobBulkAction,
  getJobBulkSkipReason,
  isBatchWithoutCheckpoint,
  RECOVERABLE_JOB_STATUSES,
  summarizeJobBulkSelection,
} from '../use-job-bulk-actions';

const job = (
  status: SyncJobStatus,
  extra: Partial<SyncJobSummary> = {},
) =>
  ({
    id: 1,
    status,
    source: 'stx',
    run_type: 'run',
    platform_job_id: '1',
    mode: 'streaming',
    submit_spec: {checkpoint_enabled: true},
    ...extra,
  }) as SyncJobSummary;

describe('job bulk action eligibility', () => {
  it('accepts every unfinished force stop status and rejects terminal statuses', () => {
    for (const status of [
      'pending',
      'running',
      'cancel_requested',
      'cancelling',
      'doing_savepoint',
      'failing',
    ] as SyncJobStatus[]) {
      expect(canApplyJobBulkAction('forceStop', job(status))).toBe(true);
    }
    for (const status of [
      'success',
      'failed',
      'canceled',
      'savepoint_done',
    ] as SyncJobStatus[]) {
      expect(canApplyJobBulkAction('forceStop', job(status))).toBe(false);
    }
  });

  it('reports savepoint stop reasons', () => {
    expect(
      getJobBulkSkipReason(
        'savepointStop',
        job('running', {can_stop: false}),
      ),
    ).toBe('no_permission');
    expect(
      getJobBulkSkipReason(
        'savepointStop',
        job('running', {submit_spec: {execution_mode: 'local'}}),
      ),
    ).toBe('local');
    expect(
      getJobBulkSkipReason(
        'savepointStop',
        job('running', {
          mode: 'batch',
          submit_spec: {checkpoint_enabled: false},
        }),
      ),
    ).toBe('batch_no_checkpoint');
    expect(getJobBulkSkipReason('savepointStop', job('failed'))).toBe(
      'ineligible_status',
    );
    expect(
      getJobBulkSkipReason('savepointStop', job('running', {source: 'external'})),
    ).toBeNull();
    expect(
      getJobBulkSkipReason(
        'savepointStop',
        job('running', {source: 'external', can_stop: false}),
      ),
    ).toBe('no_permission');
    expect(
      getJobBulkSkipReason(
        'savepointStop',
        job('running', {source: 'external', mode: 'batch', submit_spec: {}}),
      ),
    ).toBe('batch_no_checkpoint');
    expect(canApplyJobBulkAction('savepointStop', job('running'))).toBe(true);
  });

  it('reports recover reasons and supports status filtering', () => {
    expect(getJobBulkSkipReason('recover', job('failed', {source: 'external'}))).toBe(
      'external',
    );
    expect(getJobBulkSkipReason('recover', job('failed', {can_recover: false}))).toBe(
      'no_permission',
    );
    expect(getJobBulkSkipReason('recover', job('failed', {run_type: 'preview'}))).toBe(
      'preview',
    );
    expect(
      getJobBulkSkipReason(
        'recover',
        job('failed', {submit_spec: {execution_mode: 'local'}}),
      ),
    ).toBe('local');
    expect(
      getJobBulkSkipReason('recover', job('failed', {platform_job_id: ''})),
    ).toBe('no_job_id');
    expect(getJobBulkSkipReason('recover', job('running'))).toBe(
      'ineligible_status',
    );
    expect(
      getJobBulkSkipReason('recover', job('failed'), {
        allowedRecoverStatuses: ['canceled'],
      }),
    ).toBe('status_filtered');
    expect(RECOVERABLE_JOB_STATUSES).toEqual([
      'savepoint_done',
      'failed',
      'canceled',
    ]);
  });

  it('summarizes mixed selections and treats missing checkpoint metadata as unsafe', () => {
    const jobs = [
      job('running'),
      job('running', {
        mode: 'batch',
        submit_spec: {},
      }),
      job('failed'),
    ];
    expect(isBatchWithoutCheckpoint(jobs[1])).toBe(true);
    expect(summarizeJobBulkSelection('savepointStop', jobs)).toEqual({
      eligible: 1,
      skipped: 2,
      reasons: {batch_no_checkpoint: 1, ineligible_status: 1},
    });
  });
});

describe('canApplyJobBulkAction permissions', () => {
  it('skips external recovery and respects server permissions', () => {
    expect(canApplyJobBulkAction('recover', job('savepoint_done'))).toBe(true);
    expect(
      canApplyJobBulkAction('recover', {
        ...job('savepoint_done'),
        source: 'external',
      } as SyncJobSummary),
    ).toBe(false);
    expect(
      canApplyJobBulkAction('stop', {...job('running'), can_stop: false} as SyncJobSummary),
    ).toBe(false);
    expect(
      canApplyJobBulkAction('forceStop', {
        ...job('running'),
        can_force_stop: false,
      } as SyncJobSummary),
    ).toBe(false);
    expect(
      canApplyJobBulkAction('delete', {...job('success'), can_delete: false} as SyncJobSummary),
    ).toBe(false);
    expect(
      canApplyJobBulkAction('recover', {...job('failed'), can_recover: false} as SyncJobSummary),
    ).toBe(false);
  });
});
