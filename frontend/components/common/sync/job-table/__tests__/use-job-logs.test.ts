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

import {act, renderHook, waitFor} from '@testing-library/react';
import {afterEach, beforeEach, describe, expect, it, vi} from 'vitest';
import type {SyncJobLogsResult} from '@/lib/services/sync';
import {useJobLogs} from '../use-job-logs';

const getJobLogs = vi.hoisted(() => vi.fn());
vi.mock('@/lib/services', () => ({default: {sync: {getJobLogs}}}));

const makeResult = (
  logs: string,
  nextOffset = '',
  extra: Partial<SyncJobLogsResult> = {},
): SyncJobLogsResult => ({
  mode: 'per-job',
  source: 'file',
  logs,
  next_offset: nextOffset,
  updated_at: '2025-01-01T00:00:00Z',
  ...extra,
});

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (error: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return {promise, resolve, reject};
}

const baseProps = {jobId: 1, enabled: true, keyword: '', level: 'all'} as const;

describe('useJobLogs', () => {
  beforeEach(() => {
    getJobLogs.mockReset();
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it('增量拼接：带 offset 的后续块追加到已显示日志之后', async () => {
    getJobLogs
      .mockResolvedValueOnce(makeResult('first chunk', 'o1'))
      .mockResolvedValueOnce(makeResult('second chunk', 'o2'));
    const {result} = renderHook(() => useJobLogs(baseProps));

    await waitFor(() => expect(result.current.result?.logs).toBe('first chunk'));
    expect(result.current.offset).toBe('o1');

    await act(async () => {
      result.current.reload();
    });
    await waitFor(() =>
      expect(result.current.result?.logs).toBe('first chunk\nsecond chunk'),
    );
    expect(result.current.offset).toBe('o2');
    expect(getJobLogs).toHaveBeenNthCalledWith(
      2,
      1,
      expect.objectContaining({offset: 'o1', tail_lines: 2000}),
    );
  });

  it('游标重置：cursor_reset 为 true 时直接替换当前缓冲而不重复拼接', async () => {
    getJobLogs
      .mockResolvedValueOnce(makeResult('line-1\nline-2', '2000'))
      .mockResolvedValueOnce(
        makeResult('line-2\nline-3', '1500', {cursor_reset: true}),
      )
      .mockResolvedValueOnce(
        makeResult('line-4', '', {cursor_reset: true}),
      );
    const {result} = renderHook(() => useJobLogs(baseProps));

    await waitFor(() =>
      expect(result.current.result?.logs).toBe('line-1\nline-2'),
    );

    await act(async () => {
      result.current.reload();
    });
    await waitFor(() =>
      expect(result.current.result?.logs).toBe('line-2\nline-3'),
    );
    expect(result.current.offset).toBe('1500');

    await act(async () => {
      result.current.reload();
    });
    await waitFor(() => expect(result.current.result?.logs).toBe('line-4'));
    expect(result.current.offset).toBe('');
  });

  it('阶梯加载更早日志：tailLines 按 2000 -> 5000 -> 10000 递增并重置 offset', async () => {
    const slow5k = deferred<SyncJobLogsResult>();
    getJobLogs
      .mockResolvedValueOnce(
        makeResult('tail-2k', 'o2k', {has_more: true, tail_lines: 2000}),
      )
      .mockReturnValueOnce(slow5k.promise)
      .mockResolvedValueOnce(
        makeResult('tail-10k', 'o10k', {has_more: true, tail_lines: 10000}),
      );
    const {result} = renderHook(() => useJobLogs(baseProps));

    await waitFor(() => expect(result.current.result?.logs).toBe('tail-2k'));
    expect(result.current.tailLines).toBe(2000);
    expect(result.current.hasMoreLogs).toBe(true);

    act(() => {
      result.current.loadEarlierLogs();
    });
    expect(result.current.tailLines).toBe(5000);
    expect(result.current.loadingEarlier).toBe(true);
    expect(getJobLogs).toHaveBeenNthCalledWith(
      2,
      1,
      expect.objectContaining({
        offset: undefined,
        tail_lines: 5000,
        limit_bytes: 1024 * 1024,
      }),
    );

    await act(async () => {
      slow5k.resolve(
        makeResult('tail-5k', 'o5k', {has_more: true, tail_lines: 5000}),
      );
    });
    await waitFor(() => expect(result.current.loadingEarlier).toBe(false));
    expect(result.current.result?.logs).toBe('tail-5k');
    expect(result.current.hasMoreLogs).toBe(true);

    await act(async () => {
      result.current.loadEarlierLogs();
    });
    await waitFor(() => expect(result.current.result?.logs).toBe('tail-10k'));
    expect(result.current.tailLines).toBe(10000);
    expect(result.current.hasMoreLogs).toBe(false);
    expect(getJobLogs).toHaveBeenNthCalledWith(
      3,
      1,
      expect.objectContaining({offset: undefined, tail_lines: 10000}),
    );

    await act(async () => {
      result.current.loadEarlierLogs();
    });
    expect(getJobLogs).toHaveBeenCalledTimes(3);
  });

  it('加载更早日志失败时回滚 tailLines，便于重试当前阶梯', async () => {
    getJobLogs
      .mockResolvedValueOnce(makeResult('tail-2k', 'o2k', {has_more: true}))
      .mockRejectedValueOnce(new Error('network fail'));
    const {result} = renderHook(() => useJobLogs(baseProps));

    await waitFor(() => expect(result.current.result?.logs).toBe('tail-2k'));

    await act(async () => {
      result.current.loadEarlierLogs();
    });
    await waitFor(() => expect(result.current.loadingEarlier).toBe(false));
    expect(result.current.tailLines).toBe(2000);
    expect(result.current.hasMoreLogs).toBe(true);
  });

  it('错误重置：保留已显示日志，offset 归零，下一次从头拉取', async () => {
    getJobLogs.mockResolvedValueOnce(makeResult('kept logs', 'o1'));
    const {result} = renderHook(() => useJobLogs(baseProps));
    await waitFor(() => expect(result.current.result?.logs).toBe('kept logs'));

    getJobLogs.mockRejectedValueOnce(new Error('boom'));
    await act(async () => {
      result.current.reload();
    });
    await waitFor(() => expect(result.current.loading).toBe(false));
    expect(result.current.result?.logs).toBe('kept logs');
    expect(result.current.offset).toBe('');

    getJobLogs.mockResolvedValueOnce(makeResult('fresh start', 'o9'));
    await act(async () => {
      result.current.reload();
    });
    await waitFor(() =>
      expect(result.current.result?.logs).toBe('fresh start'),
    );
    expect(getJobLogs).toHaveBeenLastCalledWith(
      1,
      expect.objectContaining({offset: undefined}),
    );
  });

  it('jobId 切换时 reset：清空旧结果，新作业从空游标与默认 2000 行开始', async () => {
    getJobLogs.mockImplementation((id: number) =>
      Promise.resolve(
        makeResult(`logs-of-${id}`, `offset-${id}`, {has_more: true}),
      ),
    );
    const {result, rerender} = renderHook(
      ({jobId}) => useJobLogs({...baseProps, jobId}),
      {initialProps: {jobId: 1}},
    );
    await waitFor(() =>
      expect(result.current.result?.logs).toBe('logs-of-1'),
    );

    await act(async () => {
      result.current.loadEarlierLogs();
    });
    await waitFor(() => expect(result.current.tailLines).toBe(5000));

    rerender({jobId: 2});
    expect(result.current.result).toBeNull();
    expect(result.current.tailLines).toBe(2000);

    await waitFor(() =>
      expect(result.current.result?.logs).toBe('logs-of-2'),
    );
    expect(getJobLogs).toHaveBeenLastCalledWith(
      2,
      expect.objectContaining({offset: undefined, tail_lines: 2000}),
    );
    expect(result.current.offset).toBe('offset-2');
  });

  it('abort / 版本防串：慢响应在切换 jobId 后才返回时被丢弃', async () => {
    const slow = deferred<SyncJobLogsResult>();
    getJobLogs.mockImplementation((id: number) =>
      id === 1 ? slow.promise : Promise.resolve(makeResult('job-2 logs', 'o2')),
    );
    const {result, rerender} = renderHook(
      ({jobId}) => useJobLogs({...baseProps, jobId}),
      {initialProps: {jobId: 1}},
    );
    rerender({jobId: 2});
    await waitFor(() =>
      expect(result.current.result?.logs).toBe('job-2 logs'),
    );

    await act(async () => {
      slow.resolve(makeResult('stale-job-1-logs'));
    });
    expect(result.current.result?.logs).toBe('job-2 logs');
    expect(result.current.offset).toBe('o2');
  });

  it('enabled=false 时不发请求', async () => {
    renderHook(() => useJobLogs({...baseProps, enabled: false}));
    await act(async () => {
      await Promise.resolve();
    });
    expect(getJobLogs).not.toHaveBeenCalled();
  });

  it('enabled 期间每 3s 轮询增量拉取', async () => {
    vi.useFakeTimers();
    getJobLogs.mockResolvedValue(makeResult('tick', 'o1'));
    renderHook(() => useJobLogs(baseProps));
    await act(async () => {
      await vi.advanceTimersByTimeAsync(10);
    });
    expect(getJobLogs).toHaveBeenCalledTimes(1);

    await act(async () => {
      await vi.advanceTimersByTimeAsync(3000);
    });
    expect(getJobLogs).toHaveBeenCalledTimes(2);
  });

  it('setTailLinesWindow 直接切换到指定行数档位并重置游标拉取', async () => {
    getJobLogs.mockResolvedValueOnce(
      makeResult('initial 2000', 'o1', {has_more: true, tail_lines: 2000}),
    );
    const {result} = renderHook(() => useJobLogs(baseProps));
    await waitFor(() => expect(result.current.tailLines).toBe(2000));

    getJobLogs.mockResolvedValueOnce(
      makeResult('direct 1000', 'o2', {has_more: true, tail_lines: 1000}),
    );
    await act(async () => {
      result.current.setTailLinesWindow(1000);
    });
    await waitFor(() => expect(result.current.result?.logs).toBe('direct 1000'));
    expect(result.current.tailLines).toBe(1000);
    expect(getJobLogs).toHaveBeenLastCalledWith(
      1,
      expect.objectContaining({offset: undefined, tail_lines: 1000}),
    );
  });
});
