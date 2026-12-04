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

import {fireEvent, render, screen} from '@testing-library/react';
import {NextIntlClientProvider} from 'next-intl';
import {describe, expect, it, vi} from 'vitest';

import zh from '@/lib/i18n/locales/zh.json';
import {StudioAnalysisSettings} from '../StudioAnalysisSettings';

function renderSettings(value: unknown, onChange = vi.fn()) {
  render(
    <NextIntlClientProvider locale='zh' messages={zh}>
      <StudioAnalysisSettings
        open
        value={value}
        onChange={onChange}
        onOpenChange={() => {}}
      />
    </NextIntlClientProvider>,
  );
  return onChange;
}

describe('StudioAnalysisSettings', () => {
  it('shows the effective parallelism and commits valid changes', () => {
    const onChange = renderSettings(6);
    const input = screen.getByRole('spinbutton');
    expect(input).toHaveValue(6);
    fireEvent.change(input, {target: {value: '8'}});
    expect(onChange).toHaveBeenLastCalledWith(8);
  });

  it('clamps values into the supported range', () => {
    const onChange = renderSettings(undefined);
    const input = screen.getByRole('spinbutton');
    fireEvent.change(input, {target: {value: '99'}});
    expect(onChange).toHaveBeenLastCalledWith(16);
  });

  it('resets the default by clearing the task override', () => {
    const onChange = renderSettings(8);
    fireEvent.click(screen.getByRole('button', {name: '重置'}));
    expect(onChange).toHaveBeenLastCalledWith(null);
  });
});
