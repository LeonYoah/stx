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
import {canApplyJobBulkAction} from '../use-job-bulk-actions';

const job = (status: SyncJobStatus) => ({id: 1, status}) as SyncJobSummary;

describe('canApplyJobBulkAction forceStop', () => {
  it('accepts every unfinished status', () => {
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
  });

  it('skips finished jobs', () => {
    for (const status of [
      'success',
      'failed',
      'canceled',
      'savepoint_done',
    ] as SyncJobStatus[]) {
      expect(canApplyJobBulkAction('forceStop', job(status))).toBe(false);
    }
  });
});
