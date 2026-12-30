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

// useJobDetail 契约（作业列表行瘦身后）：详情用摘要行先渲染，getJob 全量按字段级合并补齐；
// 摘要行绝不整行替换全量（最新 ≠ 最完整），updated_at 变新才重取；活动作业按 activePollMs 轮询。
// The useJobDetail contract (after list-row slimming): the detail renders the summary row first and the
// getJob full record merges field-wise on top; a summary row never wholesale-replaces the full record
// (freshest ≠ most complete) and only a newer updated_at refetches; active jobs poll at activePollMs.

import {act, renderHook, waitFor} from '@testing-library/react';
import {afterEach, beforeEach, describe, expect, it, vi} from 'vitest';
import type {
  SyncJobInstance,
  SyncJobSummary,
} from '@/lib/services/sync';
import {useJobDetail} from '../use-job-detail';

const getJob = vi.hoisted(() => vi.fn());
vi.mock('@/lib/services', () => ({default: {sync: {getJob}}}));

const T0 = '2026-01-01T00:00:00Z';
const T1 = '2026-01-01T00:00:01Z';
const T2 = '2026-01-01T00:00:02Z';

function summary(partial: Partial<SyncJobSummary>): SyncJobSummary {
  return {
    id: 1,
    task_id: 11,
    run_type: 'run',
    status: 'running',
    submit_spec: {job_name: 'job-1'},
    result_preview: {job_status: 'RUNNING'},
    error_message: '',
    created_by: 1,
    created_at: T0,
    updated_at: T0,
    ...partial,
  } as SyncJobSummary;
}

function full(partial: Partial<SyncJobInstance>): SyncJobInstance {
  return {
    ...summary({}),
    submit_spec: {job_name: 'job-1', submitted_content: 'env { parallel = 1 }'},
    result_preview: {
      job_status: 'RUNNING',
      job_dag: {vertices: [{id: 'v1'}]},
      metrics: {SourceReceivedCount: 10},
    },
    ...partial,
  } as SyncJobInstance;
}

const baseProps = {enabled: true, activePollMs: 0} as const;

describe('useJobDetail', () => {
  beforeEach(() => {
    getJob.mockReset();
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it('外部终态低频刷新运行历史并解除待确认提示', async () => {
    vi.useFakeTimers();
    const first = full({
      source: 'external',
      status: 'savepoint_done',
      external_run_pending: true,
      result_preview: {job_status: 'SAVEPOINT_DONE'},
      updated_at: T1,
    });
    getJob.mockResolvedValueOnce(first).mockResolvedValue({
      ...first,
      updated_at: T2,
      external_run_pending: false,
      external_runs: [{id: 2, status: 'running'}, {id: 1, status: 'savepoint_done'}],
    });
    const {result, unmount} = renderHook(() =>
      useJobDetail({enabled: true, job: first, activePollMs: 3000}),
    );
    await act(async () => { await vi.advanceTimersByTimeAsync(29000); });
    expect(getJob).toHaveBeenCalledTimes(1);
    await act(async () => { await vi.advanceTimersByTimeAsync(1000); });
    expect(result.current?.external_run_pending).toBe(false);
    expect(result.current?.external_runs?.map(run => run.id)).toEqual([2, 1]);
    expect(result.current?.id).toBe(1);
    unmount();
  });

  it('停在第一轮详情时，即使自身更新时间未变也能看到第三轮', async () => {
    vi.useFakeTimers();
    const first = full({
      source: 'external',
      status: 'savepoint_done',
      updated_at: T1,
      external_runs: [{id: 2, status: 'running'}, {id: 1, status: 'savepoint_done'}],
    });
    getJob.mockResolvedValueOnce(first).mockResolvedValue({
      ...first,
      external_runs: [
        {id: 3, status: 'running'},
        {id: 2, status: 'canceled'},
        {id: 1, status: 'savepoint_done'},
      ],
    });
    const {result, unmount} = renderHook(() =>
      useJobDetail({enabled: true, job: first, activePollMs: 3000}),
    );
    await act(async () => { await vi.advanceTimersByTimeAsync(30_000); });
    expect(result.current?.external_runs?.map(run => run.id)).toEqual([3, 2, 1]);
    expect(result.current?.external_runs?.[1].status).toBe('canceled');
    expect(result.current?.id).toBe(1);
    unmount();
  });

  it('全量未落地前先用摘要行渲染，落地后补齐重字段', async () => {
    let resolveGet!: (job: SyncJobInstance) => void;
    getJob.mockReturnValueOnce(
      new Promise<SyncJobInstance>((resolve) => {
        resolveGet = resolve;
      }),
    );
    const {result, rerender} = renderHook(
      ({job}) => useJobDetail({...baseProps, job}),
      {initialProps: {job: summary({status: 'running'})}},
    );

    expect(result.current?.status).toBe('running');
    expect(result.current?.result_preview?.job_dag).toBeUndefined();

    await act(async () => {
      resolveGet(full({}));
    });
    rerender({job: summary({status: 'running'})});
    await waitFor(() =>
      expect(result.current?.result_preview?.job_dag).toEqual({
        vertices: [{id: 'v1'}],
      }),
    );
    expect(result.current?.submit_spec?.submitted_content).toBe(
      'env { parallel = 1 }',
    );
  });

  it('摘要行更新（同 updated_at 的新对象）不整行替换：全量重字段保留、轻字段刷新', async () => {
    getJob.mockResolvedValueOnce(full({updated_at: T1}));
    const {result, rerender} = renderHook(
      ({job}) => useJobDetail({...baseProps, job}),
      {initialProps: {job: summary({updated_at: T0})}},
    );
    await waitFor(() =>
      expect(result.current?.result_preview?.job_dag).toBeTruthy(),
    );

    rerender({
      job: summary({
        status: 'canceled',
        updated_at: T1,
        live: {read_total: 42},
      }),
    });
    await waitFor(() => expect(result.current?.status).toBe('canceled'));
    expect(result.current?.result_preview?.job_dag).toEqual({
      vertices: [{id: 'v1'}],
    });
    expect(result.current?.result_preview?.metrics).toEqual({
      SourceReceivedCount: 10,
    });
    expect(result.current?.submit_spec?.submitted_content).toBe(
      'env { parallel = 1 }',
    );
    expect(result.current?.live).toEqual({read_total: 42});
    expect(getJob).toHaveBeenCalledTimes(1);
  });

  it('摘要行 updated_at 新于已持有全量时重新 getJob', async () => {
    getJob
      .mockResolvedValueOnce(full({updated_at: T1}))
      .mockResolvedValue(
        full({updated_at: T2, status: 'success', result_preview: {
          job_status: 'FINISHED',
          job_dag: {vertices: [{id: 'v2'}]},
          metrics: {SourceReceivedCount: 99},
        }}),
      );
    const {result, rerender} = renderHook(
      ({job}) => useJobDetail({...baseProps, job}),
      {initialProps: {job: summary({updated_at: T0})}},
    );
    await waitFor(() => expect(result.current?.updated_at).toBe(T1));

    rerender({
      job: summary({
        status: 'success',
        updated_at: T2,
        result_preview: {job_status: 'FINISHED'},
      }),
    });
    await waitFor(() =>
      expect(getJob.mock.calls.length).toBeGreaterThanOrEqual(2),
    );
    await waitFor(() =>
      expect(result.current?.result_preview?.metrics).toEqual({
        SourceReceivedCount: 99,
      }),
    );
  });

  it('宿主喂进来的完整记录直接采纳：仍视为全量，不重复拉取', async () => {
    getJob.mockResolvedValueOnce(full({}));
    const {result} = renderHook(
      ({job}) => useJobDetail({...baseProps, job}),
      {initialProps: {job: full({updated_at: T1})}},
    );
    await waitFor(() => expect(getJob).toHaveBeenCalledTimes(1));
    await waitFor(() =>
      expect(result.current?.submit_spec?.submitted_content).toBe(
        'env { parallel = 1 }',
      ),
    );
  });

  it('活动作业按 activePollMs 轮询 getJob，转终态后停止', async () => {
    vi.useFakeTimers();
    getJob
      .mockResolvedValueOnce(full({updated_at: T1}))
      .mockResolvedValueOnce(full({updated_at: T1}))
      .mockResolvedValueOnce(
        full({
          updated_at: T2,
          status: 'success',
          result_preview: {job_status: 'FINISHED'},
        }),
      )
      .mockResolvedValue(
        full({
          updated_at: T2,
          status: 'success',
          result_preview: {job_status: 'FINISHED'},
        }),
      );
    renderHook(
      ({job}) => useJobDetail({enabled: true, activePollMs: 5000, job}),
      {initialProps: {job: summary({})}},
    );

    await act(async () => {
      await Promise.resolve();
    });
    expect(getJob).toHaveBeenCalledTimes(1);

    await act(async () => {
      vi.advanceTimersByTime(5000);
      await Promise.resolve();
    });
    expect(getJob).toHaveBeenCalledTimes(2);

    await act(async () => {
      vi.advanceTimersByTime(5000);
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(getJob).toHaveBeenCalledTimes(4);
    await act(async () => {
      vi.advanceTimersByTime(20000);
      await Promise.resolve();
    });
    expect(getJob).toHaveBeenCalledTimes(4);
  });

  it('enabled=false 时不发请求', async () => {
    renderHook(
      ({job}) => useJobDetail({enabled: false, activePollMs: 5000, job}),
      {initialProps: {job: summary({})}},
    );
    await Promise.resolve();
    expect(getJob).not.toHaveBeenCalled();
  });

  it('keeps polling while K8s application job is deploying until running', async () => {
    vi.useFakeTimers();
    getJob
      .mockResolvedValueOnce(
        full({
          updated_at: T1,
          status: 'pending',
          result_preview: {job_status: 'deploying'},
        }),
      )
      .mockResolvedValueOnce(
        full({
          updated_at: T2,
          status: 'running',
          result_preview: {job_status: 'RUNNING'},
        }),
      );
    const {result} = renderHook(
      ({job}) => useJobDetail({enabled: true, activePollMs: 3000, job}),
      {
        initialProps: {
          job: summary({
            updated_at: T1,
            status: 'pending',
            result_preview: {job_status: 'deploying'},
          }),
        },
      },
    );

    await act(async () => {
      await Promise.resolve();
    });
    expect(getJob).toHaveBeenCalledTimes(1);
    expect(result.current?.status).toBe('pending');

    await act(async () => {
      vi.advanceTimersByTime(3000);
      await Promise.resolve();
    });
    expect(getJob).toHaveBeenCalledTimes(2);
    expect(result.current?.status).toBe('running');
  });
});
