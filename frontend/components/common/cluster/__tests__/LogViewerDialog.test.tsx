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

import {fireEvent, render, screen, waitFor} from '@testing-library/react';
import {NextIntlClientProvider} from 'next-intl';
import {beforeAll, describe, expect, it, vi} from 'vitest';
import zh from '@/lib/i18n/locales/zh.json';
import {LogViewerDialog} from '../LogViewerDialog';

beforeAll(() => {
  window.matchMedia = vi.fn().mockReturnValue({
    matches: true,
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
  }) as never;
  globalThis.ResizeObserver = class ResizeObserver {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
});

describe('LogViewerDialog', () => {
  it('renders virtualized logs, switches line presets, and exposes icon-only download button', async () => {
    const fetcher = vi.fn().mockResolvedValue({
      logs: '2026-11-29 INFO line 1\n2026-11-29 WARN line 2',
    });
    const onDownload = vi.fn().mockResolvedValue(undefined);

    render(
      <NextIntlClientProvider locale='zh' messages={zh} timeZone='Asia/Shanghai'>
        <LogViewerDialog
          open
          onOpenChange={vi.fn()}
          title='Pod Logs'
          fetcher={fetcher}
          onDownload={onDownload}
          capabilities={{modes: false, date: false}}
        />
      </NextIntlClientProvider>,
    );

    await waitFor(() =>
      expect(fetcher).toHaveBeenCalledWith(
        expect.objectContaining({lines: 200, mode: 'tail'}),
      ),
    );
    expect(screen.getByTestId('virtualized-log-scroll')).toBeTruthy();
    expect(screen.getByText('2026-11-29 INFO line 1')).toBeTruthy();
    expect(screen.getByText('2026-11-29 WARN line 2')).toBeTruthy();

    fireEvent.click(screen.getByTestId('log-lines-preset-1000'));
    await waitFor(() =>
      expect(fetcher).toHaveBeenLastCalledWith(
        expect.objectContaining({lines: 1000, mode: 'tail'}),
      ),
    );

    const downloadBtn = screen.getByTestId('cluster-log-download-btn');
    expect(downloadBtn.getAttribute('aria-label')).toBe(zh.cluster.downloadFullLogs);
    expect(downloadBtn.textContent?.trim()).toBe('');

    fireEvent.click(downloadBtn);
    await waitFor(() =>
      expect(onDownload).toHaveBeenCalledWith(
        expect.objectContaining({lines: 1000, mode: 'tail'}),
      ),
    );
  });
});
