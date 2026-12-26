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
import type {AlertInstance, NotificationChannel} from '@/lib/services/monitoring';
import {AlertsPanel} from '../alerts/AlertsPanel';
import {NotifyPanel} from '../notify/NotifyPanel';
import {ChannelDrawerBody} from '../notify/ChannelDrawerBody';

const mockPush = vi.hoisted(() => vi.fn());
const mockReplace = vi.hoisted(() => vi.fn());
const mockIsAdmin = vi.hoisted(() => ({value: true}));
let currentSearch = 'page=2';

vi.mock('next/navigation', () => ({
  useRouter: () => ({replace: mockReplace, push: mockPush}),
  usePathname: () => '/monitoring',
  useSearchParams: () => new URLSearchParams(currentSearch),
}));

vi.mock('@/lib/i18n/provider', () => ({
  useLocale: () => 'zh',
}));

vi.mock('@/hooks/use-auth', () => ({
  useAuth: () => ({
    user: {id: 1, username: 'tester', is_admin: mockIsAdmin.value},
    isAuthenticated: true,
    isLoading: false,
  }),
}));

vi.mock('@/components/common/DisabledReasonTooltip', () => ({
  DisabledReasonTooltip: ({
    reason,
    children,
  }: {
    reason?: string | null;
    children: React.ReactElement;
  }) => (
    <span data-disabled-reason={reason ?? undefined}>{children}</span>
  ),
}));

vi.mock('@/components/common/troubleshooting/TroubleshootingMemoryCard', () => ({
  TroubleshootingMemoryCard: () => null,
}));

vi.mock('@/components/common/troubleshooting/SaveMemoryDialog', () => ({
  SaveMemoryDialog: () => null,
}));

const getAlertInstances = vi.hoisted(() => vi.fn());
const silenceAlertInstance = vi.hoisted(() => vi.fn());
const closeAlertInstance = vi.hoisted(() => vi.fn());
const getClusters = vi.hoisted(() => vi.fn());
const listNotificationChannels = vi.hoisted(() => vi.fn());
const listNotifiableUsers = vi.hoisted(() => vi.fn());
const getAlertNotificationDefaults = vi.hoisted(() => vi.fn());
const listNotificationDeliveries = vi.hoisted(() => vi.fn());

vi.mock('@/lib/services', () => ({
  default: {
    monitoring: {
      getAlertInstances,
      acknowledgeAlertInstance: vi.fn(),
      silenceAlertInstance,
      closeAlertInstance,
      batchDeleteAlertInstances: vi.fn(),
      getClusterRule: vi.fn().mockRejectedValue(new Error('not found')),
      listNotificationDeliveries,
      listNotificationChannels,
      listNotifiableUsers,
      getAlertNotificationDefaults,
      updateAlertNotificationDefaults: vi.fn(),
      updateNotificationChannel: vi.fn(),
      createNotificationChannel: vi.fn(),
      deleteNotificationChannel: vi.fn(),
      testNotificationChannel: vi.fn(),
    },
    cluster: {
      getClusters,
    },
    troubleshooting: {
      findMatchingMemories: () => [],
    },
  },
}));

const sampleProdAlert: AlertInstance = {
  alert_id: 'a-prod',
  source_type: 'metric',
  cluster_id: '6',
  cluster_name: 'prod-st-1',
  environment: 'prod',
  severity: 'critical',
  alert_name: '生产节点离线',
  rule_key: 'node_offline',
  summary: 'node down',
  description: 'node down',
  status: 'firing',
  lifecycle_status: 'firing',
  handling_status: 'pending',
  created_at: '2026-12-20T00:00:00Z',
  firing_at: '2026-12-20T00:00:00Z',
  last_seen_at: '2026-12-20T00:00:00Z',
};

const sampleDevAlert: AlertInstance = {
  ...sampleProdAlert,
  alert_id: 'a-dev',
  cluster_id: '7',
  cluster_name: 'dev-st-1',
  environment: 'dev',
  alert_name: '开发节点离线',
};

const sampleChannel: NotificationChannel = {
  id: 1,
  name: 'ops-webhook',
  type: 'webhook',
  enabled: true,
  endpoint: 'https://example.com/hook',
  secret: '',
  description: '',
  created_at: '2026-12-20T00:00:00Z',
  updated_at: '2026-12-20T00:00:00Z',
};

beforeEach(() => {
  vi.clearAllMocks();
  mockIsAdmin.value = true;
  currentSearch = 'page=2';
  Object.defineProperty(window, 'matchMedia', {
    writable: true,
    value: () => ({
      matches: false,
      media: '',
      addEventListener: () => undefined,
      removeEventListener: () => undefined,
    }),
  });
  getClusters.mockResolvedValue({
    clusters: [
      {id: 6, name: 'prod-st-1', environment: 'prod'},
      {id: 7, name: 'dev-st-1', environment: 'dev'},
    ],
  });
  getAlertInstances.mockResolvedValue({
    generated_at: '2026-12-20T00:00:00Z',
    page: 1,
    page_size: 10,
    total: 2,
    stats: {firing: 2, resolved: 0, closed: 0},
    alerts: [sampleProdAlert, sampleDevAlert],
  });
  silenceAlertInstance.mockResolvedValue({
    alert_id: 'a-prod',
    handling_status: 'silenced',
  });
  closeAlertInstance.mockResolvedValue({
    alert_id: 'a-prod',
    status: 'closed',
    handling_status: 'closed',
  });
  listNotificationChannels.mockResolvedValue({
    generated_at: '2026-12-20T00:00:00Z',
    total: 1,
    channels: [sampleChannel],
  });
  listNotifiableUsers.mockResolvedValue({
    generated_at: '2026-12-20T00:00:00Z',
    users: [],
    default_receiver_user_ids: [],
  });
  getAlertNotificationDefaults.mockResolvedValue({
    channel_ids: [1],
    receiver_user_ids: [],
    cooldown_minutes: 30,
    send_recovery: true,
    configured: true,
  });
  listNotificationDeliveries.mockResolvedValue({
    generated_at: '2026-12-20T00:00:00Z',
    page: 1,
    page_size: 10,
    total: 0,
    deliveries: [],
  });
});

describe('AlertsPanel environment filter and prod confirmations', () => {
  it('renders inline EnvironmentBadge and updates URL environment while resetting page', async () => {
    render(
      <NextIntlClientProvider locale='zh' messages={zh} timeZone='UTC'>
        <AlertsPanel />
      </NextIntlClientProvider>,
    );

    expect(await screen.findByTestId('alert-row-a-prod')).toHaveTextContent('prod-st-1');
    expect(screen.getByTestId('alert-row-a-prod')).toHaveTextContent('生产');
    expect(screen.getByTestId('alert-row-a-dev')).toHaveTextContent('开发');

    fireEvent.click(screen.getByTestId('alerts-env-filter'));
    fireEvent.click(await screen.findByRole('option', {name: '生产'}));
    expect(mockReplace).toHaveBeenCalledWith(
      '/monitoring?environment=prod',
      {scroll: false},
    );
  });

  it('requires ConfirmDialog before batch silencing or closing when selection contains a prod alert', async () => {
    render(
      <NextIntlClientProvider locale='zh' messages={zh} timeZone='UTC'>
        <AlertsPanel />
      </NextIntlClientProvider>,
    );

    const prodRow = await screen.findByTestId('alert-row-a-prod');
    const checkbox = prodRow.querySelector('[role="checkbox"]') as HTMLElement;
    fireEvent.click(checkbox);

    fireEvent.click(screen.getByRole('button', {name: zh.monitoring.actionSilence}));
    expect(silenceAlertInstance).not.toHaveBeenCalled();
    expect(await screen.findByTestId('prod-alert-confirm')).toBeInTheDocument();
    expect(
      screen.getByText(zh.monitoring.prodAlertSilenceConfirmTitle),
    ).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('prod-alert-confirm-action'));
    await waitFor(() =>
      expect(silenceAlertInstance).toHaveBeenCalledWith('a-prod', {
        duration_minutes: 30,
      }),
    );

    await waitFor(() =>
      expect(screen.queryByTestId('prod-alert-confirm')).toBeNull(),
    );
    fireEvent.click(
      await screen.findByRole('button', {name: zh.monitoring.actionClose}),
    );
    expect(closeAlertInstance).not.toHaveBeenCalled();
    expect(
      await screen.findByText(zh.monitoring.prodAlertCloseConfirmTitle),
    ).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('prod-alert-confirm-action'));
    await waitFor(() =>
      expect(closeAlertInstance).toHaveBeenCalledWith('a-prod'),
    );
  });

  it('skips prod confirmation dialog when acting on dev alert only', async () => {
    render(
      <NextIntlClientProvider locale='zh' messages={zh} timeZone='UTC'>
        <AlertsPanel />
      </NextIntlClientProvider>,
    );

    const devRow = await screen.findByTestId('alert-row-a-dev');
    const checkbox = devRow.querySelector('[role="checkbox"]') as HTMLElement;
    fireEvent.click(checkbox);

    fireEvent.click(screen.getByRole('button', {name: zh.monitoring.actionSilence}));
    await waitFor(() =>
      expect(silenceAlertInstance).toHaveBeenCalledWith('a-dev', {
        duration_minutes: 30,
      }),
    );
    expect(screen.queryByTestId('prod-alert-confirm')).toBeNull();
  });

  it.each([
    {
      search: '',
      expected: [
        'prod-st-1',
        'test-st-1',
        'dev-st-1',
        'unset-empty-1',
        'unset-undef-1',
      ],
      excluded: [] as string[],
    },
    {
      search: 'environment=prod',
      expected: ['prod-st-1'],
      excluded: ['test-st-1', 'dev-st-1', 'unset-empty-1', 'unset-undef-1'],
    },
    {
      search: 'environment=test',
      expected: ['test-st-1'],
      excluded: ['prod-st-1', 'dev-st-1', 'unset-empty-1', 'unset-undef-1'],
    },
    {
      search: 'environment=dev',
      expected: ['dev-st-1'],
      excluded: ['prod-st-1', 'test-st-1', 'unset-empty-1', 'unset-undef-1'],
    },
    {
      search: 'environment=unset',
      expected: ['unset-empty-1', 'unset-undef-1'],
      excluded: ['prod-st-1', 'test-st-1', 'dev-st-1'],
    },
  ])(
    'narrows cluster combobox options for filter "$search"',
    async ({search, expected, excluded}) => {
      currentSearch = search;
      getClusters.mockResolvedValue({
        clusters: [
          {id: 6, name: 'prod-st-1', environment: 'prod'},
          {id: 7, name: 'dev-st-1', environment: 'dev'},
          {id: 8, name: 'test-st-1', environment: 'test'},
          {id: 9, name: 'unset-empty-1', environment: ''},
          {id: 10, name: 'unset-undef-1'},
        ],
      });

      render(
        <NextIntlClientProvider locale='zh' messages={zh} timeZone='UTC'>
          <AlertsPanel />
        </NextIntlClientProvider>,
      );

      await screen.findByTestId('alert-row-a-prod');
      fireEvent.click(
        screen.getByRole('combobox', {name: zh.monitoring.colCluster}),
      );

      for (const name of expected) {
        expect(
          await screen.findByRole('option', {name}),
        ).toBeInTheDocument();
      }
      for (const name of excluded) {
        expect(screen.queryByRole('option', {name})).toBeNull();
      }
    },
  );

  it('clears mismatched cluster_id and resets page when switching environment', async () => {
    currentSearch = 'environment=prod&cluster_id=6&page=3';
    getClusters.mockResolvedValue({
      clusters: [
        {id: 6, name: 'prod-st-1', environment: 'prod'},
        {id: 7, name: 'dev-st-1', environment: 'dev'},
      ],
    });

    render(
      <NextIntlClientProvider locale='zh' messages={zh} timeZone='UTC'>
        <AlertsPanel />
      </NextIntlClientProvider>,
    );

    await screen.findByTestId('alert-row-a-prod');
    fireEvent.click(
      screen.getByRole('combobox', {name: zh.monitoring.colCluster}),
    );
    expect(
      await screen.findByRole('option', {name: 'prod-st-1'}),
    ).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('alerts-env-filter'));
    fireEvent.click(await screen.findByRole('option', {name: '开发'}));
    expect(mockReplace).toHaveBeenCalledWith(
      '/monitoring?environment=dev',
      {scroll: false},
    );
  });

  it('keeps matching cluster_id and resets page when switching environment', async () => {
    currentSearch = 'cluster_id=6&page=3';
    getClusters.mockResolvedValue({
      clusters: [
        {id: 6, name: 'prod-st-1', environment: 'prod'},
        {id: 7, name: 'dev-st-1', environment: 'dev'},
      ],
    });

    render(
      <NextIntlClientProvider locale='zh' messages={zh} timeZone='UTC'>
        <AlertsPanel />
      </NextIntlClientProvider>,
    );

    await screen.findByTestId('alert-row-a-prod');
    fireEvent.click(
      screen.getByRole('combobox', {name: zh.monitoring.colCluster}),
    );
    expect(
      await screen.findByRole('option', {name: 'prod-st-1'}),
    ).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('alerts-env-filter'));
    fireEvent.click(await screen.findByRole('option', {name: '生产'}));
    expect(mockReplace).toHaveBeenCalledWith(
      '/monitoring?environment=prod&cluster_id=6',
      {scroll: false},
    );
  });

  it('keeps unset cluster_id for unset filter and clears it for prod filter', async () => {
    currentSearch = 'cluster_id=9&page=2';
    getClusters.mockResolvedValue({
      clusters: [
        {id: 6, name: 'prod-st-1', environment: 'prod'},
        {id: 9, name: 'unset-empty-1', environment: ''},
      ],
    });

    render(
      <NextIntlClientProvider locale='zh' messages={zh} timeZone='UTC'>
        <AlertsPanel />
      </NextIntlClientProvider>,
    );

    await screen.findByTestId('alert-row-a-prod');
    fireEvent.click(
      screen.getByRole('combobox', {name: zh.monitoring.colCluster}),
    );
    expect(
      await screen.findByRole('option', {name: 'unset-empty-1'}),
    ).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('alerts-env-filter'));
    fireEvent.click(await screen.findByRole('option', {name: '未设置'}));
    expect(mockReplace).toHaveBeenLastCalledWith(
      '/monitoring?environment=unset&cluster_id=9',
      {scroll: false},
    );

    fireEvent.click(screen.getByTestId('alerts-env-filter'));
    fireEvent.click(await screen.findByRole('option', {name: '生产'}));
    expect(mockReplace).toHaveBeenLastCalledWith(
      '/monitoring?environment=prod',
      {scroll: false},
    );
  });
});

describe('NotifyPanel and ChannelDrawerBody Scheme A non-admin locks', () => {
  it('locks defaults save, new channel, and row switch for non-admin without inline overflowY scroll trap', async () => {
    mockIsAdmin.value = false;
    const {container} = render(
      <NextIntlClientProvider locale='zh' messages={zh} timeZone='UTC'>
        <NotifyPanel />
      </NextIntlClientProvider>,
    );

    await screen.findByTestId('channel-row-1');
    const pageRoot = container.firstElementChild as HTMLElement;
    expect(pageRoot.style.overflowY).toBe('');

    const defaultsSave = screen.getByTestId('notify-defaults-save');
    expect(defaultsSave).toBeDisabled();
    expect(defaultsSave.className).toContain('pointer-events-none');
    expect(defaultsSave.parentElement).toHaveClass('inline-flex');
    expect(defaultsSave.closest('[data-disabled-reason]')).toHaveAttribute(
      'data-disabled-reason',
      zh.monitoring.adminOnlyNotifyDefaults,
    );

    const newChannelBtn = screen.getByTestId('notify-new-channel');
    expect(newChannelBtn).toBeDisabled();
    expect(newChannelBtn.className).toContain('pointer-events-none');
    expect(newChannelBtn.parentElement).toHaveClass('inline-flex');
    expect(newChannelBtn.closest('[data-disabled-reason]')).toHaveAttribute(
      'data-disabled-reason',
      zh.monitoring.adminOnlyNotifyChannels,
    );

    const row = screen.getByTestId('channel-row-1');
    const rowSwitch = row.querySelector('[role="switch"]') as HTMLElement;
    expect(rowSwitch).toBeDisabled();
    expect(rowSwitch.className).toContain('pointer-events-none');
    expect(rowSwitch.parentElement).toHaveClass('inline-flex');
    expect(rowSwitch.closest('[data-disabled-reason]')).toHaveAttribute(
      'data-disabled-reason',
      zh.monitoring.adminOnlyNotifyChannels,
    );
  });

  it('locks ChannelDrawerBody save and delete buttons for non-admin', async () => {
    mockIsAdmin.value = false;
    render(
      <NextIntlClientProvider locale='zh' messages={zh} timeZone='UTC'>
        <ChannelDrawerBody
          channel={sampleChannel}
          isAdmin={false}
          onSaved={vi.fn()}
          onCancel={vi.fn()}
          onDelete={vi.fn().mockResolvedValue(undefined)}
        />
      </NextIntlClientProvider>,
    );

    const saveBtn = await screen.findByTestId('channel-drawer-save');
    expect(saveBtn).toBeDisabled();
    expect(saveBtn.closest('[data-disabled-reason]')).toHaveAttribute(
      'data-disabled-reason',
      zh.monitoring.adminOnlyNotifyChannels,
    );

    const delBtn = screen.getByTestId('channel-drawer-delete');
    expect(delBtn).toBeDisabled();
    expect(delBtn.closest('[data-disabled-reason]')).toHaveAttribute(
      'data-disabled-reason',
      zh.monitoring.adminOnlyNotifyChannels,
    );
  });
});
