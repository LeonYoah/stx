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
import {
  useViewMorph,
  VIEW_MORPH_SETTLE_MS,
  VIEW_MORPH_TRANSITION,
  VIEW_SWITCH_FADE_TRANSITION,
} from '../view-morph';

const mockUseReducedMotion = vi.hoisted(() => vi.fn(() => false));

vi.mock('motion/react', async (importOriginal) => {
  const actual = await importOriginal<typeof import('motion/react')>();
  return {
    ...actual,
    useReducedMotion: mockUseReducedMotion,
  };
});

describe('useViewMorph', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    mockUseReducedMotion.mockReturnValue(false);
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it('stays idle on initial render, enters morphing synchronously on view switch, and settles after timer', () => {
    const {result, rerender} = renderHook(
      ({viewKey}) => useViewMorph('clusters', viewKey),
      {initialProps: {viewKey: 'list'}},
    );

    expect(result.current.id('42')).toBe('clusters-item-42');
    expect(result.current.id('42', 'title')).toBe('clusters-item-42-title');
    expect(result.current.layout).toBe(true);
    expect(result.current.positionLayout).toBe('position');
    expect(result.current.layoutDependency).toBe('list');
    expect(result.current.transition).toBe(VIEW_MORPH_TRANSITION);
    expect(result.current.morphing).toBe(false);
    expect(result.current.fadeInitial).toBe(false);

    rerender({viewKey: 'grid'});
    expect(result.current.layoutDependency).toBe('grid');
    expect(result.current.morphing).toBe(true);
    expect(result.current.fadeInitial).toEqual({opacity: 0, y: 4});
    expect(result.current.fadeTransition).toBe(VIEW_SWITCH_FADE_TRANSITION);

    act(() => {
      vi.advanceTimersByTime(VIEW_MORPH_SETTLE_MS);
    });
    expect(result.current.morphing).toBe(false);
    expect(result.current.fadeInitial).toBe(false);
  });

  it('degrades cleanly under reduced motion', () => {
    mockUseReducedMotion.mockReturnValue(true);
    const {result, rerender} = renderHook(
      ({viewKey}) => useViewMorph('clusters', viewKey),
      {initialProps: {viewKey: 'list'}},
    );

    rerender({viewKey: 'grid'});
    expect(result.current.id('42')).toBeUndefined();
    expect(result.current.layout).toBe(false);
    expect(result.current.positionLayout).toBe(false);
    expect(result.current.morphing).toBe(false);
    expect(result.current.fadeInitial).toBe(false);
    expect(result.current.transition).toEqual({duration: 0.01});
  });
});
