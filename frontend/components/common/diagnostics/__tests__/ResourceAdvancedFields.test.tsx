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
import {DiagnosticsResourceAdvancedFields} from '../ResourceAdvancedFields';

function renderFields(
  selectedResources: Array<'thread_cpu' | 'gc_stat' | 'vm_info' | 'log_sample'>,
  onChange = vi.fn(),
) {
  const result = render(
    <NextIntlClientProvider locale='zh' messages={zh}>
      <DiagnosticsResourceAdvancedFields
        selectedResources={selectedResources}
        value={{}}
        onChange={onChange}
      />
    </NextIntlClientProvider>,
  );
  return {...result, onChange};
}

describe('DiagnosticsResourceAdvancedFields', () => {
  it('renders nothing when no live JVM resource is selected', () => {
    const {container} = renderFields(['log_sample']);
    expect(container).toBeEmptyDOMElement();
  });

  it('shows selected resource sections and emits advanced params', () => {
    const {onChange} = renderFields(['thread_cpu', 'gc_stat', 'vm_info']);

    fireEvent.click(screen.getByTestId('diagnostics-resource-advanced-toggle'));

    expect(screen.getByText('线程 CPU 热点')).toBeInTheDocument();
    expect(screen.getByText('GC 连续采样')).toBeInTheDocument();
    expect(screen.getByText('JVM 运行参数')).toBeInTheDocument();
    expect(screen.getByText('采样窗口（秒）')).toBeInTheDocument();
    expect(screen.getByText('采样间隔（毫秒）')).toBeInTheDocument();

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

    fireEvent.click(screen.getByRole('checkbox', {name: /包含系统属性/}));
    expect(onChange).toHaveBeenLastCalledWith(
      expect.objectContaining({include_system_properties: true}),
    );
  });
});
