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

import {render, screen} from '@testing-library/react';
import {describe, expect, it, vi} from 'vitest';
import {StatPillsBar} from '../StatPillsBar';

describe('StatPillsBar', () => {
  it('keeps zero readable and reserves the danger tone for positive counts', () => {
    render(
      <StatPillsBar
        activeKey='all'
        onChange={vi.fn()}
        items={[
          {key: 'all', label: 'All', count: 8},
          {key: 'failed', label: 'Failed', count: 0, variant: 'danger'},
          {key: 'errors', label: 'Errors', count: 18, variant: 'danger'},
        ]}
      />,
    );

    for (const value of ['0', '8', '18']) {
      const badge = screen.getByText(value);
      expect(badge).toHaveClass(
        'font-sans',
        'tabular-nums',
        'text-xs',
        'min-w-5',
      );
      expect(badge).not.toHaveClass('font-mono');
    }
    expect(screen.getByText('0')).toHaveClass('text-foreground/80');
    expect(screen.getByText('18')).toHaveClass('text-destructive');
  });
});
