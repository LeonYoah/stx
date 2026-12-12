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
import {
  DiagnosticResourceInlineFields,
  pruneResourceParams,
} from '../ResourceAdvancedFields';

function renderInline(
  code: 'thread_cpu' | 'gc_stat' | 'vm_info' | 'log_sample',
  onChange = vi.fn(),
) {
  const result = render(
    <NextIntlClientProvider locale='zh' messages={zh}>
      <DiagnosticResourceInlineFields
        code={code}
        value={{}}
        onChange={onChange}
      />
    </NextIntlClientProvider>,
  );
  return {...result, onChange};
}

describe('DiagnosticResourceInlineFields', () => {
  it('renders nothing for resources without inline parameters', () => {
    const {container} = renderInline('log_sample');
    expect(container).toBeEmptyDOMElement();
  });

  it('renders thread_cpu inline params and emits sort_by and with_thread_dump', async () => {
    const {onChange} = renderInline('thread_cpu');

    expect(screen.getByText('采样窗口（秒）')).toBeInTheDocument();
    fireEvent.click(
      screen.getByRole('button', {name: '采样窗口（秒） 说明'}),
    );
    expect(await screen.findByText(/10 秒上限/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', {name: '累计 CPU 时间'}));
    expect(onChange).toHaveBeenLastCalledWith(
      expect.objectContaining({sort_by: 'cpu_time'}),
    );

    fireEvent.click(screen.getByRole('checkbox', {name: /联动采集线程栈/}));
    expect(onChange).toHaveBeenLastCalledWith(
      expect.objectContaining({
        duration_seconds: 2,
        top: 20,
        with_thread_dump: true,
      }),
    );
  });

  it('renders gc_stat and vm_info inline params', async () => {
    renderInline('gc_stat');
    expect(screen.getByText('采样间隔（毫秒）')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', {name: '采样次数 说明'}));
    expect(await screen.findByText(/30 次上限/)).toBeInTheDocument();

    const {onChange} = renderInline('vm_info');
    fireEvent.click(screen.getByRole('checkbox', {name: /包含系统属性/}));
    expect(onChange).toHaveBeenLastCalledWith(
      expect.objectContaining({include_system_properties: true}),
    );
  });

  it('prunes resource params to only selected resources', () => {
    expect(
      pruneResourceParams(['gc_stat'], {
        duration_seconds: 5,
        interval_ms: 2000,
        count: 10,
        include_system_properties: true,
      }),
    ).toEqual({interval_ms: 2000, count: 10});
    expect(pruneResourceParams(['log_sample'], {duration_seconds: 5})).toBeUndefined();
  });
});
