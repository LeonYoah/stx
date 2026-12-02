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
import {CollapsiblePanel} from '../CollapsiblePanel';

describe('CollapsiblePanel', () => {
  it('omits children from DOM while closed, mounts when opened, and unmounts when closed', async () => {
    const {rerender} = render(
      <CollapsiblePanel open={false}>
        <div data-testid='panel-body'>content</div>
      </CollapsiblePanel>,
    );
    expect(screen.queryByTestId('panel-body')).not.toBeInTheDocument();

    rerender(
      <CollapsiblePanel open>
        <div data-testid='panel-body'>content</div>
      </CollapsiblePanel>,
    );
    expect(screen.getByTestId('panel-body')).toBeInTheDocument();

    rerender(
      <CollapsiblePanel open={false}>
        <div data-testid='panel-body'>content</div>
      </CollapsiblePanel>,
    );
    await waitFor(() => {
      expect(screen.queryByTestId('panel-body')).not.toBeInTheDocument();
    });
  });

  it('renders immediately when initially open', () => {
    render(
      <CollapsiblePanel open>
        <div data-testid='panel-initial-open'>visible</div>
      </CollapsiblePanel>,
    );
    expect(screen.getByTestId('panel-initial-open')).toBeInTheDocument();
  });
});
