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

import {act, renderHook} from '@testing-library/react';
import {afterEach, beforeEach, describe, expect, it, vi} from 'vitest';
import {useDelayedBusy} from '../use-delayed-busy';

describe('useDelayedBusy', () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it('does not show busy state when work finishes within delay threshold', () => {
    const {result, rerender} = renderHook(
      ({busy}: {busy: boolean}) => useDelayedBusy(busy, 300, 500),
      {initialProps: {busy: true}},
    );

    expect(result.current).toBe(false);

    act(() => {
      vi.advanceTimersByTime(250);
    });
    expect(result.current).toBe(false);

    rerender({busy: false});
    act(() => {
      vi.advanceTimersByTime(500);
    });
    expect(result.current).toBe(false);
  });

  it('shows busy state after 300ms and holds it for at least 500ms', () => {
    const {result, rerender} = renderHook(
      ({busy}: {busy: boolean}) => useDelayedBusy(busy, 300, 500),
      {initialProps: {busy: true}},
    );

    act(() => {
      vi.advanceTimersByTime(299);
    });
    expect(result.current).toBe(false);

    act(() => {
      vi.advanceTimersByTime(1);
    });
    expect(result.current).toBe(true);

    act(() => {
      vi.advanceTimersByTime(150);
    });
    rerender({busy: false});
    expect(result.current).toBe(true);

    act(() => {
      vi.advanceTimersByTime(349);
    });
    expect(result.current).toBe(true);

    act(() => {
      vi.advanceTimersByTime(1);
    });
    expect(result.current).toBe(false);
  });

  it('clears immediately after min duration has already elapsed', () => {
    const {result, rerender} = renderHook(
      ({busy}: {busy: boolean}) => useDelayedBusy(busy, 300, 500),
      {initialProps: {busy: true}},
    );

    act(() => {
      vi.advanceTimersByTime(900);
    });
    expect(result.current).toBe(true);

    rerender({busy: false});
    act(() => {
      vi.advanceTimersByTime(0);
    });
    expect(result.current).toBe(false);
  });
});
