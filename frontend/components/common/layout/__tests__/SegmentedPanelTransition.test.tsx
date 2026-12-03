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

import {render, screen, waitFor} from '@testing-library/react';
import {describe, expect, it} from 'vitest';
import {
  resolveSegmentedPanelDirection,
  SegmentedPanelTransition,
} from '../SegmentedPanelTransition';

const ORDER = ['online', 'local', 'images'] as const;

describe('resolveSegmentedPanelDirection', () => {
  it('returns +1 when moving forward and -1 when moving backward', () => {
    expect(resolveSegmentedPanelDirection(ORDER, 'online', 'local')).toBe(1);
    expect(resolveSegmentedPanelDirection(ORDER, 'online', 'images')).toBe(1);
    expect(resolveSegmentedPanelDirection(ORDER, 'images', 'local')).toBe(-1);
    expect(resolveSegmentedPanelDirection(ORDER, 'local', 'online')).toBe(-1);
  });

  it('preserves fallback for identical or unknown keys', () => {
    expect(resolveSegmentedPanelDirection(ORDER, 'local', 'local', -1)).toBe(
      -1,
    );
    expect(resolveSegmentedPanelDirection(ORDER, 'unknown', 'local', -1)).toBe(
      -1,
    );
    expect(resolveSegmentedPanelDirection(ORDER, 'online', 'unknown', 1)).toBe(
      1,
    );
  });
});

describe('SegmentedPanelTransition', () => {
  it('updates direction attribute as activeKey moves forward and backward', async () => {
    const {rerender} = render(
      <SegmentedPanelTransition activeKey='online' order={ORDER}>
        <div>online-body</div>
      </SegmentedPanelTransition>,
    );

    const initialFrame = screen.getByTestId('segmented-panel-frame');
    expect(initialFrame).toHaveAttribute('data-panel-key', 'online');
    expect(initialFrame).toHaveAttribute('data-panel-direction', '1');
    expect(initialFrame).toHaveAttribute('data-panel-state', 'active');
    expect(screen.getByText('online-body')).toBeInTheDocument();

    rerender(
      <SegmentedPanelTransition activeKey='images' order={ORDER}>
        <div>images-body</div>
      </SegmentedPanelTransition>,
    );

    await waitFor(() => {
      const frames = screen.getAllByTestId('segmented-panel-frame');
      const active = frames.find(
        (el) => el.getAttribute('data-panel-key') === 'images',
      );
      expect(active).toBeDefined();
      expect(active).toHaveAttribute('data-panel-direction', '1');
      expect(active).toHaveAttribute('data-panel-state', 'active');
    });

    rerender(
      <SegmentedPanelTransition activeKey='online' order={ORDER}>
        <div>online-body-again</div>
      </SegmentedPanelTransition>,
    );

    await waitFor(() => {
      const frames = screen.getAllByTestId('segmented-panel-frame');
      const active = frames.find(
        (el) => el.getAttribute('data-panel-key') === 'online',
      );
      expect(active).toBeDefined();
      expect(active).toHaveAttribute('data-panel-direction', '-1');
      expect(active).toHaveAttribute('data-panel-state', 'active');
    });
  });
});
