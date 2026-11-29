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
  it('supports instant level/keyword filtering, range select, and icon-only actions', async () => {
    const fetcher = vi.fn().mockResolvedValue({
      logs: [
        '2026-11-29 INFO line 1',
        '2026-11-29 WARN disk slow',
        '2026-11-29 ERROR failed to connect',
        '\tat org.apache.seatunnel.Client.open(Client.java:10)',
      ].join('\n'),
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
          capabilities={{modes: true, allMode: false, filter: false, date: false}}
        />
      </NextIntlClientProvider>,
    );

    await waitFor(() =>
      expect(fetcher).toHaveBeenCalledWith(
        expect.objectContaining({lines: 200, mode: 'tail'}),
      ),
    );
    expect(screen.getByTestId('virtualized-log-scroll')).toBeTruthy();
    expect(screen.getByTestId('log-range-select')).toBeTruthy();
    expect(screen.queryByTestId('log-advanced-options-btn')).toBeNull();

    fireEvent.click(screen.getByRole('button', {name: 'ERROR'}));
    expect(screen.getByTestId('virtualized-log-line-count')).toHaveTextContent(
      '2 / 4',
    );
    expect(screen.getByText('2026-11-29 ERROR failed to connect')).toBeTruthy();
    expect(
      screen.getByText(/at org\.apache\.seatunnel\.Client\.open\(Client\.java:10\)/),
    ).toBeTruthy();
    expect(fetcher).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByTestId('virtualized-log-clear-filters'));
    expect(screen.getByTestId('virtualized-log-line-count')).toHaveTextContent(
      '4',
    );

    const downloadBtn = screen.getByTestId('cluster-log-download-btn');
    expect(downloadBtn.getAttribute('aria-label')).toBe(
      zh.cluster.downloadFullLogs,
    );
    expect(downloadBtn.textContent?.trim()).toBe('');

    fireEvent.click(downloadBtn);
    await waitFor(() =>
      expect(onDownload).toHaveBeenCalledWith(
        expect.objectContaining({lines: 200, mode: 'tail'}),
      ),
    );
  });

  it('tucks bare-metal date and server grep into an advanced popover with removable chips', async () => {
    const fetcher = vi.fn().mockResolvedValue({
      logs: '2026-11-29 INFO boot complete',
    });

    render(
      <NextIntlClientProvider locale='zh' messages={zh} timeZone='Asia/Shanghai'>
        <LogViewerDialog
          open
          onOpenChange={vi.fn()}
          title='Node Logs'
          fetcher={fetcher}
        />
      </NextIntlClientProvider>,
    );

    await waitFor(() => expect(fetcher).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByTestId('log-advanced-options-btn'));
    fireEvent.change(screen.getByTestId('log-date-input'), {
      target: {value: '2026-11-22-1'},
    });
    fireEvent.change(screen.getByTestId('log-server-filter-input'), {
      target: {value: 'Coordinator'},
    });
    fireEvent.click(screen.getByTestId('log-advanced-apply-btn'));

    await waitFor(() =>
      expect(fetcher).toHaveBeenLastCalledWith(
        expect.objectContaining({
          lines: 200,
          mode: 'tail',
          date: '2026-11-22-1',
          filter: 'Coordinator',
        }),
      ),
    );
    expect(screen.getByTestId('log-active-date-chip')).toHaveTextContent(
      '2026-11-22-1',
    );
    expect(
      screen.getByTestId('log-active-server-filter-chip'),
    ).toHaveTextContent('Coordinator');
  });
});
