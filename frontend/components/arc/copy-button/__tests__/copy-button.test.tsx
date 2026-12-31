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
import {NextIntlClientProvider} from 'next-intl';
import {describe, expect, it} from 'vitest';
import en from '@/lib/i18n/locales/en.json';
import {CopyButton} from '../copy-button';
import styles from '../copy-button.module.css';

function renderCopyButton(ui: React.ReactElement) {
  return render(
    <NextIntlClientProvider locale='en' messages={en}>
      {ui}
    </NextIntlClientProvider>,
  );
}

describe('Arc CopyButton size variants', () => {
  it('defaults to compact sm sizing and applies md sizing when size="md"', () => {
    const {rerender} = renderCopyButton(
      <CopyButton value='stx_secret' label='Copy token' />,
    );

    const button = screen.getByRole('button', {name: 'Copy token'});
    expect(button.className).toContain(styles.button);
    expect(button.className).not.toContain(styles.md);

    rerender(
      <NextIntlClientProvider locale='en' messages={en}>
        <CopyButton value='stx_secret' label='Copy token' size='md' iconOnly />
      </NextIntlClientProvider>,
    );

    const mdIconButton = screen.getByRole('button', {name: 'Copy token'});
    expect(mdIconButton.className).toContain(styles.md);
    expect(mdIconButton.className).toContain(styles.iconOnly);
  });

  it('uses the xs variant and reserves a common slot for both labels', () => {
    renderCopyButton(<CopyButton value='sample' size='xs' />);
    const button = screen.getByRole('button', {name: 'Copy'});
    expect(button).toHaveClass(styles.xs);
    const labels = button.querySelectorAll(`.${styles.measure}`);
    expect(Array.from(labels, (label) => label.textContent)).toEqual(['Copy', 'Copied']);
  });

  it('defines 34px control height and square iconOnly width for .md in CSS module', () => {
    const css = readFileSync(
      path.join(__dirname, '../copy-button.module.css'),
      'utf8',
    );

    expect(css).toContain('min-height: var(--control-height-sm)');
    expect(css).toMatch(/\.md\s*\{\s*min-height:\s*var\(--control-height-md\);/);
    expect(css).toMatch(/\.md\.iconOnly\s*\{\s*width:\s*var\(--control-height-md\);/);
  });
});
