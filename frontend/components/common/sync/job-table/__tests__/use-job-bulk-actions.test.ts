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
import {buildRecoverRequest, restoreModeRestriction} from '../job-recovery';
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
  it('allows a normal stop while an external job is failing', () => {
    expect(canApplyJobBulkAction('stop', job('failing', {source: 'external', can_stop: true}))).toBe(true);
  });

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

describe('recovery mode eligibility', () => {
  it.each([
    [undefined, false],
    [null, false],
    [3, false],
    ['', false],
    ['unknown', false],
    ['3.x.y', false],
    ['v2.3.13', false],
    ['3.0.0-SNAPSHOT', false],
    ['3.0.0', true],
    [' v3.0.0 ', true],
    ['V3.1.0', true],
  ] as const)(
    'checks engine version %s for both manual modes',
    (engineVersion, supported) => {
      const source = job('failed', {submit_spec: {engine_version: engineVersion}});
      expect(restoreModeRestriction(source, 'auto')).toBeNull();
      for (const restoreMode of ['checkpoint', 'savepoint'] as const) {
        expect(getJobBulkSkipReason('recover', source, {restoreMode})).toBe(
          supported ? null : 'restore_version',
        );
      }
    },
  );

  it('also respects the cluster selected for the current draft', () => {
    const source = job('failed', {submit_spec: {engine_version: '3.0.0'}});
    expect(
      restoreModeRestriction(source, 'checkpoint', {version: '2.3.13'}),
    ).toBe('restore_version');
    expect(
      restoreModeRestriction(source, 'savepoint', {
        version: '3.0.0',
        infra_type: 'kubernetes_application_template',
      }),
    ).toBe('application_savepoint');
  });

  it('preserves drafts without setting a manual mode for Auto', () => {
    const draft = {name: 'Stream', content: 'env {}'};
    expect(buildRecoverRequest('auto', draft)).toEqual({draft});
    expect(buildRecoverRequest('auto')).toBeUndefined();
  });

  it('counts incompatible jobs separately when selecting a manual mode', () => {
    const jobs = [
      job('failed'),
      job('failed', {submit_spec: {engine_version: '3.0.0'}}),
      job('canceled', {
        submit_spec: {
          engine_version: '3.0.1',
          execution_backend: 'kubernetes_application',
        },
      }),
    ];
    expect(
      summarizeJobBulkSelection('recover', jobs, {restoreMode: 'auto'}),
    ).toEqual({eligible: 3, skipped: 0, reasons: {}});
    expect(
      summarizeJobBulkSelection('recover', jobs, {restoreMode: 'checkpoint'}),
    ).toEqual({eligible: 2, skipped: 1, reasons: {restore_version: 1}});
    expect(
      summarizeJobBulkSelection('recover', jobs, {restoreMode: 'savepoint'}),
    ).toEqual({
      eligible: 1,
      skipped: 2,
      reasons: {restore_version: 1, application_savepoint: 1},
    });
  });
});
