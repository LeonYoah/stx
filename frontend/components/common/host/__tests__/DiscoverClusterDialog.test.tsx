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
import {beforeEach, describe, expect, it, vi} from 'vitest';
import zh from '@/lib/i18n/locales/zh.json';
import {DiscoverClusterDialog} from '../DiscoverClusterDialog';

const triggerDiscovery = vi.hoisted(() => vi.fn());
const confirmDiscovery = vi.hoisted(() => vi.fn());

vi.mock('@/lib/services/discovery', () => ({
  triggerDiscovery,
  confirmDiscovery,
}));

vi.mock('@/components/common/java/JavaHomePicker', () => ({
  JavaHomePicker: () => null,
}));

vi.mock('@/lib/toast', () => ({
  toast: {
    error: vi.fn(),
    success: vi.fn(),
  },
}));

describe('DiscoverClusterDialog error handling', () => {
  beforeEach(() => {
    triggerDiscovery.mockReset();
    confirmDiscovery.mockReset();
  });

  it('displays backend error message when discovery fails and falls back when empty', async () => {
    triggerDiscovery.mockRejectedValueOnce(new Error('agent RPC timed out'));

    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <DiscoverClusterDialog
          open
          onOpenChange={vi.fn()}
          hostId={7}
          hostName='node-7'
        />
      </NextIntlClientProvider>,
    );

    fireEvent.click(
      screen.getByRole('button', {name: zh.discovery.startDiscover}),
    );

    expect(await screen.findByText('agent RPC timed out')).toBeInTheDocument();

    triggerDiscovery.mockRejectedValueOnce(new Error(''));
    fireEvent.click(screen.getByRole('button', {name: zh.common.retry}));
    fireEvent.click(
      await screen.findByRole('button', {name: zh.discovery.startDiscover}),
    );

    expect(
      await screen.findByText(zh.discovery.discoverFailed),
    ).toBeInTheDocument();
  });

  it('displays backend error message when confirm import fails', async () => {
    triggerDiscovery.mockResolvedValueOnce({
      success: true,
      message: 'ok',
      new_count: 1,
      exist_count: 0,
      clusters: [
        {
          name: 'cluster-a',
          install_dir: '/opt/seatunnel',
          version: '2.3.13',
          deployment_mode: 'hybrid',
          nodes: [{pid: 101, role: 'hybrid', hazelcast_port: 5801, api_port: 8080, start_time: '2026-01-01T00:00:00Z'}],
          config: {},
          discovered_at: '2026-01-01T00:00:00Z',
          is_new: true,
          existing_id: 0,
        },
      ],
    });
    confirmDiscovery.mockRejectedValueOnce(new Error('cluster already imported'));

    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <DiscoverClusterDialog
          open
          onOpenChange={vi.fn()}
          hostId={7}
          hostName='node-7'
        />
      </NextIntlClientProvider>,
    );

    fireEvent.click(
      screen.getByRole('button', {name: zh.discovery.startDiscover}),
    );
    const importBtn = await screen.findByRole('button', {
      name: zh.discovery.importSelected.replace('{count}', '1'),
    });
    await waitFor(() => expect(screen.getByText(zh.configCheck.continueImport)).toBeVisible());
    fireEvent.click(screen.getByText(zh.configCheck.showDetails));
    expect(await screen.findByText(/hybrid · PID 101/)).toBeVisible();
    expect(screen.getByRole('checkbox')).toBeChecked();
    fireEvent.click(screen.getByRole('button', {name: zh.common.close}));
    fireEvent.click(screen.getByRole('checkbox'));
    expect(screen.queryByText(zh.configCheck.continueImport)).toBeNull();
    fireEvent.click(screen.getByRole('checkbox'));
    fireEvent.click(importBtn);

    await waitFor(() => {
      expect(screen.getByText('cluster already imported')).toBeInTheDocument();
    });
  });
});
