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

import {renderHook, waitFor} from '@testing-library/react';
import {expect, it, vi} from 'vitest';
import type {SyncJobSummary} from '@/lib/services/sync';
import {useJobCheckpoint} from '../use-job-checkpoint';

const {getJobCheckpoint, listRuntimeStorageSafe, t} = vi.hoisted(() => ({
  getJobCheckpoint: vi.fn(),
  listRuntimeStorageSafe: vi.fn(),
  t: (key: string) => key,
}));
vi.mock('next-intl', () => ({useTranslations: () => t}));
vi.mock('@/lib/services', () => ({
  default: {
    sync: {getJobCheckpoint},
    cluster: {
      getRuntimeStorageSafe: async () => ({
        success: true,
        data: {checkpoint: {namespace: '/checkpoints'}},
      }),
      listRuntimeStorageSafe,
    },
  },
}));

it('单轮终态可查看检查点，待确认或同 ID 多轮时隐藏旧快照和文件', async () => {
  const job = {
    id: 20,
    source: 'external',
    status: 'savepoint_done',
    engine_job_id: '9001',
    submit_spec: {cluster_id: 1},
    started_at: '2026-12-30T03:32:50Z',
    finished_at: '2026-12-30T03:33:00Z',
    external_runs: [{id: 20, status: 'savepoint_done'}],
  } as SyncJobSummary;
  const file = {path: '9001/1', modified_at: '2026-12-30T03:32:55Z'};
  listRuntimeStorageSafe.mockResolvedValue({success: true, data: {items: [file]}});
  getJobCheckpoint.mockResolvedValueOnce({available: true})
    .mockResolvedValue({available: false, empty_reason: 'checkpoint_run_unavailable'});
  const {result, rerender} = renderHook(
    ({job}) => useJobCheckpoint({job, enabled: true}),
    {initialProps: {job}},
  );
  await waitFor(() => expect(result.current.files).toEqual([file]));
  expect(result.current.snapshot?.available).toBe(true);
  rerender({job: {...job, external_run_pending: true}});
  await waitFor(() => expect(result.current.snapshot?.empty_reason).toBe('checkpoint_run_unavailable'));
  expect(result.current.files).toEqual([]);
  rerender({job: {...job, id: 21, external_runs: [
    {id: 21, status: 'canceled'}, {id: 20, status: 'savepoint_done'},
  ]}});
  await waitFor(() => expect(result.current.snapshot?.available).toBe(false));
  expect(result.current.files).toEqual([]);
  expect(listRuntimeStorageSafe).toHaveBeenCalledTimes(1);
});
