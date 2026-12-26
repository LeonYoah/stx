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
import {HostType} from '@/lib/services/host/types';
import {HomeDashboard} from '../HomeDashboard';
import type {DashboardQuery} from '../use-dashboard-query';

const mockUpdate = vi.hoisted(() => vi.fn());
const currentQuery = vi.hoisted<{current: DashboardQuery}>(() => ({
  current: {
    tab: 'cluster',
    environment: 'all',
    clusterId: undefined,
    status: '',
    mode: '',
    source: '',
    q: '',
    sort: '',
    order: '',
    page: 1,
    range: '1h',
    listRange: 'all',
    start: undefined,
    end: undefined,
  },
}));

const getClustersSafe = vi.hoisted(() => vi.fn());
const getHostsSafe = vi.hoisted(() => vi.fn());
const getSummary = vi.hoisted(() => vi.fn());
const getVolume = vi.hoisted(() => vi.fn());

vi.mock('@/lib/services', () => ({
  default: {
    cluster: {
      getClustersSafe,
    },
    host: {
      getHostsSafe,
    },
  },
}));

vi.mock('@/lib/services/dashboard', () => ({
  HomeService: {
    getSummary,
    getVolume,
  },
}));

vi.mock('../use-dashboard-query', async () => {
  const actual = await vi.importActual<typeof import('../use-dashboard-query')>(
    '../use-dashboard-query',
  );
  return {
    ...actual,
    useDashboardQuery: () => ({
      query: currentQuery.current,
      update: mockUpdate,
    }),
  };
});

vi.mock('../DashboardKpiRow', () => ({
  DashboardKpiRow: () => <div data-testid='kpi-stub' />,
}));

vi.mock('../AttentionStrip', () => ({
  AttentionStrip: () => <div data-testid='attention-stub' />,
}));

vi.mock('../ClusterTab', () => ({
  ClusterTab: () => <div data-testid='cluster-tab-stub' />,
}));

vi.mock('../JobsTab', () => ({
  JobsTab: () => <div data-testid='jobs-tab-stub' />,
}));

vi.mock('../HostsTab', () => ({
  HostsTab: () => <div data-testid='hosts-tab-stub' />,
}));

vi.mock('../PlatformTab', () => ({
  PlatformTab: () => <div data-testid='platform-tab-stub' />,
}));

vi.mock('../JobListTab', () => ({
  JobListTab: () => <div data-testid='job-list-tab-stub' />,
}));

vi.mock('@/components/common/layout', () => ({
  WorkspaceHeader: ({
    title,
    actions,
  }: {
    title: string;
    actions: React.ReactNode;
  }) => (
    <div>
      <h1>{title}</h1>
      <div>{actions}</div>
    </div>
  ),
  SoftChip: ({
    children,
    className,
  }: {
    children: React.ReactNode;
    className?: string;
  }) => (
    <span data-testid='soft-chip' className={className}>
      {children}
    </span>
  ),
}));

vi.mock('@/components/common/layout/ArcDateRangePicker', () => ({
  ArcDateRangePicker: () => <div data-testid='date-range-stub' />,
}));

const lastComboboxOptions = vi.hoisted<{current: {value: string; label: string}[]}>(() => ({
  current: [],
}));

vi.mock('@/components/arc/combobox/combobox', () => ({
  Combobox: ({options}: {options: {value: string; label: string}[]}) => {
    lastComboboxOptions.current = options;
    return <div data-testid='combobox-stub' />;
  },
}));

vi.mock('@/components/arc/select/select', () => ({
  Select: ({
    'aria-label': ariaLabel,
    'data-testid': dataTestId,
    value,
    onValueChange,
    options,
  }: {
    'aria-label'?: string;
    'data-testid'?: string;
    value?: string;
    onValueChange?: (value: string) => void;
    options: {value: string; label: string}[];
  }) => (
    <select
      aria-label={ariaLabel}
      data-testid={dataTestId}
      value={value}
      onChange={(e) => onValueChange?.(e.target.value)}
    >
      {options.map((opt) => (
        <option key={opt.value} value={opt.value}>
          {opt.label}
        </option>
      ))}
    </select>
  ),
}));

const lastSegmentedOptions = vi.hoisted<{current: {value: string}[]}>(() => ({
  current: [],
}));

vi.mock('@/components/arc/segmented-control/segmented-control', () => ({
  default: ({options}: {options: {value: string; label: string}[]}) => {
    lastSegmentedOptions.current = options;
    return <div data-testid='seg-stub' data-option-count={options.length} />;
  },
}));

describe('HomeDashboard Hosts tab visibility', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    Object.defineProperty(window, 'matchMedia', {
      writable: true,
      value: () => ({
        matches: false,
        media: '',
        addEventListener: () => undefined,
        removeEventListener: () => undefined,
      }),
    });
    currentQuery.current = {
      ...currentQuery.current,
      tab: 'cluster',
      environment: 'all',
      clusterId: undefined,
    };
    getClustersSafe.mockResolvedValue({
      success: true,
      data: {clusters: [], total: 0},
    });
    getSummary.mockResolvedValue({
      generated_at: '2026-11-28T00:00:00Z',
      jobs: null,
      clusters: {
        total: 0,
        healthy: 0,
        degraded: 0,
        unhealthy: 0,
        nodes_online: 0,
        nodes_total: 0,
      },
      alerts: {active: 0, critical: 0},
      attention: [],
    });
    getVolume.mockResolvedValue({points: [], total_rows: 0});
  });

  it('keeps the Hosts tab visible in pure-Kubernetes environments without redirecting ?tab=hosts', async () => {
    currentQuery.current.tab = 'hosts';
    getHostsSafe.mockResolvedValue({
      success: true,
      data: {
        total: 1,
        hosts: [{id: 9, name: 'k8s-dev', host_type: HostType.KUBERNETES}],
      },
    });

    render(
      <NextIntlClientProvider locale='zh' messages={zh} timeZone='UTC'>
        <HomeDashboard />
      </NextIntlClientProvider>,
    );

    expect(
      await screen.findByRole('tab', {name: zh.dashboard.home.tabs.hosts}),
    ).toBeInTheDocument();
    expect(mockUpdate).not.toHaveBeenCalledWith({tab: 'cluster'});
  });

  it('shows the Hosts tab before the first host is onboarded', async () => {
    getHostsSafe.mockResolvedValue({
      success: true,
      data: {total: 0, hosts: []},
    });

    render(
      <NextIntlClientProvider locale='zh' messages={zh} timeZone='UTC'>
        <HomeDashboard />
      </NextIntlClientProvider>,
    );

    expect(
      await screen.findByRole('tab', {name: zh.dashboard.home.tabs.hosts}),
    ).toBeInTheDocument();
  });

  it('shows the Hosts tab when bare-metal hosts exist', async () => {
    getHostsSafe.mockResolvedValue({
      success: true,
      data: {
        total: 1,
        hosts: [{id: 1, name: 'bm-node-1', host_type: HostType.BARE_METAL}],
      },
    });

    render(
      <NextIntlClientProvider locale='zh' messages={zh} timeZone='UTC'>
        <HomeDashboard />
      </NextIntlClientProvider>,
    );

    expect(
      await screen.findByRole('tab', {name: zh.dashboard.home.tabs.hosts}),
    ).toBeInTheDocument();
  });

  it('renders a retryable error state without raw error text when summary fails', async () => {
    getSummary.mockRejectedValueOnce(new Error('boom internal stack'));

    render(
      <NextIntlClientProvider locale='zh' messages={zh} timeZone='UTC'>
        <HomeDashboard />
      </NextIntlClientProvider>,
    );

    const errorCard = await screen.findByTestId('home-summary-error');
    expect(errorCard).toHaveTextContent(zh.dashboard.home.loadError);
    expect(errorCard).toHaveTextContent(zh.dashboard.home.loadErrorHint);
    expect(errorCard.textContent).not.toContain('boom internal stack');

    const retry = screen.getByTestId('home-summary-retry');
    fireEvent.click(retry);
    await waitFor(() => expect(getSummary).toHaveBeenCalledTimes(2));
    await waitFor(() =>
      expect(screen.queryByTestId('home-summary-error')).toBeNull(),
    );
  });

  it('keeps SegmentedControl option count stable between cluster and list tabs and applies tabular-nums on updatedAt', async () => {
    const view = render(
      <NextIntlClientProvider locale='zh' messages={zh} timeZone='UTC'>
        <HomeDashboard />
      </NextIntlClientProvider>,
    );

    const segCluster = await screen.findByTestId('seg-stub');
    const clusterCount = Number(segCluster.getAttribute('data-option-count'));
    const updatedAt = await screen.findByText(/更新于|Updated/);
    expect(updatedAt.className).toContain('tabular-nums');

    currentQuery.current = {...currentQuery.current, tab: 'list'};
    view.rerender(
      <NextIntlClientProvider locale='zh' messages={zh} timeZone='UTC'>
        <HomeDashboard />
      </NextIntlClientProvider>,
    );

    const segList = await screen.findByTestId('seg-stub');
    expect(Number(segList.getAttribute('data-option-count'))).toBe(
      clusterCount,
    );
  });

  it('propagates environment filter, filters cluster options, and clears stale clusterId on env change', async () => {
    getClustersSafe.mockResolvedValue({
      success: true,
      data: {
        total: 2,
        clusters: [
          {id: 1, name: 'prod-a', environment: 'prod'},
          {id: 2, name: 'dev-b', environment: 'dev'},
        ],
      },
    });
    currentQuery.current = {
      ...currentQuery.current,
      environment: 'prod',
      clusterId: 1,
    };

    render(
      <NextIntlClientProvider locale='zh' messages={zh} timeZone='UTC'>
        <HomeDashboard />
      </NextIntlClientProvider>,
    );

    await waitFor(() =>
      expect(getSummary).toHaveBeenCalledWith({
        cluster_id: 1,
        environment: 'prod',
      }),
    );
    await waitFor(() =>
      expect(getVolume).toHaveBeenCalledWith({
        cluster_id: 1,
        environment: 'prod',
        range: '1h',
      }),
    );
    await waitFor(() =>
      expect(lastComboboxOptions.current.map((opt) => opt.value)).toEqual([
        'all',
        '1',
      ]),
    );

    fireEvent.change(screen.getByTestId('home-env-filter'), {
      target: {value: 'dev'},
    });
    expect(mockUpdate).toHaveBeenCalledWith({
      environment: 'dev',
      clusterId: undefined,
      page: 1,
    });
  });

  it('shows mismatch state when URL environment excludes the selected cluster', async () => {
    getClustersSafe.mockResolvedValue({
      success: true,
      data: {
        total: 1,
        clusters: [{id: 1, name: 'prod-a', environment: 'prod'}],
      },
    });
    currentQuery.current = {
      ...currentQuery.current,
      environment: 'dev',
      clusterId: 1,
    };

    render(
      <NextIntlClientProvider locale='zh' messages={zh} timeZone='UTC'>
        <HomeDashboard />
      </NextIntlClientProvider>,
    );

    const mismatch = await screen.findByTestId('home-env-mismatch');
    expect(mismatch).toHaveTextContent(zh.dashboard.home.envMismatchTitle);
    expect(mismatch).toHaveTextContent(zh.dashboard.home.envMismatchDesc);
  });

  it('shows env empty state when no clusters match the selected environment', async () => {
    getClustersSafe.mockResolvedValue({
      success: true,
      data: {
        total: 1,
        clusters: [{id: 1, name: 'prod-a', environment: 'prod'}],
      },
    });
    currentQuery.current = {
      ...currentQuery.current,
      environment: 'test',
      clusterId: undefined,
    };

    render(
      <NextIntlClientProvider locale='zh' messages={zh} timeZone='UTC'>
        <HomeDashboard />
      </NextIntlClientProvider>,
    );

    const empty = await screen.findByTestId('home-env-empty');
    expect(empty).toHaveTextContent(zh.dashboard.home.envEmptyTitle);
    expect(empty).toHaveTextContent(zh.dashboard.home.envEmptyDesc);
  });
});
