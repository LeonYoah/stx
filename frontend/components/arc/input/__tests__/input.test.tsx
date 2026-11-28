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

import {readFileSync} from 'node:fs';
import path from 'node:path';
import {render, screen} from '@testing-library/react';
import {describe, expect, it} from 'vitest';
import {Input} from '../input';

describe('Arc Input label rendering & field CSS contract', () => {
  it('omits <label> when label is empty or undefined so no ghost spacing is rendered', () => {
    const {container, rerender} = render(
      <Input label='' aria-label='toleration-key' placeholder='dedicated' />,
    );

    expect(container.querySelector('label')).toBeNull();
    expect(screen.getByLabelText('toleration-key')).toBeInTheDocument();

    rerender(
      <Input
        aria-label='env-name'
        description='Optional env key'
        error='Invalid key'
      />,
    );

    expect(container.querySelector('label')).toBeNull();
    expect(screen.getByLabelText('env-name')).toHaveAttribute('aria-invalid', 'true');
  });

  it('renders a bound <label> when label is non-empty', () => {
    const {container} = render(<Input label='Namespace' placeholder='seatunnel' />);
    const label = container.querySelector('label');
    const input = screen.getByLabelText('Namespace');

    expect(label).not.toBeNull();
    expect(label).toHaveTextContent('Namespace');
    expect(label).toHaveAttribute('for', input.getAttribute('id'));
  });

  it('aligns Select and Combobox field CSS with Input label line-height and top alignment', () => {
    const selectCss = readFileSync(
      path.join(__dirname, '../../select/select.module.css'),
      'utf8',
    );
    const comboboxCss = readFileSync(
      path.join(__dirname, '../../combobox/combobox.module.css'),
      'utf8',
    );

    expect(selectCss).toContain('align-content: start');
    expect(selectCss).toContain('line-height: var(--leading-body)');
    expect(comboboxCss).toContain('align-content: start');
    expect(comboboxCss).toContain('line-height: var(--leading-body)');
  });
});
