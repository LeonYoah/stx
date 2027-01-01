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

import {fireEvent, render, screen, waitFor, within} from '@testing-library/react';
import {NextIntlClientProvider} from 'next-intl';
import {beforeEach, describe, expect, it, vi} from 'vitest';
import en from '@/lib/i18n/locales/en.json';
import zh from '@/lib/i18n/locales/zh.json';
import {formatDateTimeTz, setUserTimezonePreference} from '@/lib/timezone';
import type {
  HomeClusterDashboard,
  HomeClusterDetail,
} from '@/lib/services/dashboard';
import {ClusterTab} from '../ClusterTab';
import type {DashboardQuery} from '../use-dashboard-query';

const home = vi.hoisted(() => ({
  getClusters: vi.fn(),
  getClustersDetail: vi.fn(),
}));
vi.mock('@/lib/services/dashboard', async () => {
  const actual = await vi.importActual<
    typeof import('@/lib/services/dashboard')
  >('@/lib/services/dashboard');
  return {
    ...actual,
    HomeService: {
      ...actual.HomeService,
      getClusters: home.getClusters,
      getClustersDetail: home.getClustersDetail,
    },
  };
});
vi.mock('@/components/arc/line-chart/line-chart', () => ({
  LineChart: ({
    label,
    data,
    series,
  }: {
    label: string;
    data?: {axisLabel?: string}[];
    series: {key: string; color?: string; dashed?: boolean}[];
  }) => (
    <div
      data-testid='line-chart'
      data-axis-labels={(data ?? [])
        .map((item) => item.axisLabel)
        .filter((value): value is string => Boolean(value))
        .join('|')}
      data-series-colors={series
        .filter((item) => !item.dashed)
        .map((item) => `${item.key}=${item.color ?? ''}`)
        .join('|')}
    >
      {label}:{series.map((item) => item.key).join(',')}
    </div>
  ),
}));
vi.mock('@/components/charts/composition-chart', () => ({
  CompositionChart: ({
    series,
    periods,
  }: {
    series: {id: string; values: (number | null)[]}[];
    periods: string[];
  }) => (
    <div
      data-testid='composition'
      data-periods={periods.join('|')}
      data-values={JSON.stringify(series.map((item) => ({id: item.id, values: item.values})))}
    >
      {series.map((item) => item.id).join(',')}
    </div>
  ),
}));
vi.mock('@/components/charts/bar-chart', () => ({
  BarChart: ({categories}: {categories: string[]}) => (
    <div data-testid='bar-chart'>{categories.join(',')}</div>
  ),
}));
vi.mock('@/components/charts/status-bar', () => ({
  StatusBar: ({label, data}: {label: string; data: {status: string}[]}) => (
    <div data-testid='status-bar'>
      {label}:{data.map((item) => item.status).join(',')}
    </div>
  ),
  StatusBarPlot: () => null,
  StatusBarTooltip: () => null,
}));

const dashboard = (source: 'prometheus' | 'none'): HomeClusterDashboard => ({
  source,
  reason: source === 'none' ? 'observability_disabled' : undefined,
  range: '1h',
  start_ms: 0,
  end_ms: 3_600_000,
  step_seconds: 15,
  cell_seconds: 75,
  clusters: [
    {
      id: 1,
      name: 'prod',
      version: '3.0.0',
      health_status: 'healthy',
      nodes_online: 2,
      nodes_total: 2,
      running_jobs: 3,
      active_alerts: 0,
      critical_alerts: 0,
      max_heap_percent: 71,
    },
    {
      id: 2,
      name: 'single',
      version: '3.0.0',
      health_status: 'unhealthy',
      nodes_online: 1,
      nodes_total: 1,
      running_jobs: 0,
      active_alerts: 2,
      critical_alerts: 1,
    },
  ],
  nodes: [
    {
      cluster_id: 1,
      cluster_name: 'prod',
      node_id: 11,
      instance: '10.0.0.1:5801',
      role: 'master',
      status: 'running',
      agent_online: true,
      master: true,
      scrape_up: true,
      heap_percent: 71,
      cpu_cores: 0.5,
      threads: 120,
      fd_percent: 1,
      uptime_seconds: 90_000,
    },
    {
      cluster_id: 1,
      cluster_name: 'prod',
      node_id: 12,
      instance: '10.0.0.2:5801',
      role: 'worker',
      status: 'running',
      agent_online: true,
      scrape_up: false,
    },
  ],
  signals:
    source === 'prometheus'
      ? {
          clusters_safe: 1,
          clusters_total: 1,
          deadlocked_threads: 0,
          fd_percent_max: 1,
          pool_reject_rate: 0,
          hz_queue_util_max: 0,
          endpoints_down: 1,
        }
      : null,
  series:
    source === 'prometheus'
      ? [
          {
            key: 'availability',
            label: '10.0.0.1:5801',
            points: [
              [0, 1],
              [75_000, 0],
            ],
          },
          {
            key: 'heap',
            label: '10.0.0.1:5801',
            points: [
              [0, 70],
              [15_000, 71],
            ],
          },
          {
            key: 'job_state',
            label: 'running',
            points: [
              [0, 3],
              [15_000, 3],
            ],
          },
          {
            key: 'job_state',
            label: 'pending',
            points: [
              [0, 0],
              [15_000, 0],
            ],
          },
        ]
      : [],
});

const detail = (group: string): HomeClusterDetail => ({
  source: 'prometheus',
  range: '1h',
  start_ms: 0,
  end_ms: 3_600_000,
  step_seconds: 15,
  group,
  panels:
    group === 'jvm'
      ? [
          {
            key: 'heap_pools',
            unit: 'bytes',
            series: [
              {
                instance: '10.0.0.1:5801',
                label: 'G1 Old Gen',
                points: [
                  [0, 30],
                  [15_000, 35],
                ],
              },
            ],
          },
        ]
      : [],
  events: [
    {ts_ms: 60_000, kind: 'node_restart', label: '10.0.0.1:5801'},
    {ts_ms: 120_000, kind: 'members_change', label: '2 → 3'},
  ],
  partial_errors: [],
});

const query: DashboardQuery = {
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
};

const renderTab = (update = vi.fn()) => {
  render(
    <NextIntlClientProvider locale='zh' messages={zh} timeZone='UTC'>
      <ClusterTab query={query} update={update} />
    </NextIntlClientProvider>,
  );
  return update;
};

describe('ClusterTab', () => {
  beforeEach(() => vi.clearAllMocks());

  it('links to the node table for all clusters and to the nodes tab for a selected cluster', async () => {
    home.getClusters.mockResolvedValue(dashboard('none'));
    const view = (clusterId?: number) => (
      <NextIntlClientProvider locale='zh' messages={zh} timeZone='UTC'>
        <ClusterTab query={{...query, clusterId}} update={vi.fn()} />
      </NextIntlClientProvider>
    );
    const {rerender} = render(view());
    const entry = () => screen.findByRole('link', {name: '集群节点'});
    expect(await entry()).toHaveAttribute('href', '#cluster-nodes');
    expect(document.getElementById('cluster-nodes')).toContainElement(
      screen.getByTestId('home-node-table'),
    );
    rerender(view(2));
    expect(await entry()).toHaveAttribute('href', '/clusters/2?tab=nodes');
    rerender(view());
    expect(await entry()).toHaveAttribute('href', '#cluster-nodes');
  });

  it('keeps the latest endpoint separate from historical cells and scopes it to the cluster', async () => {
    const data = dashboard('prometheus');
    const lastSuccess = '2026-12-29T07:03:04Z';
    data.nodes[0]!.latest_scrape = {
      state: 'up',
      kind: 'http',
      url: 'http://user:private@10.0.0.1:28080/custom/metrics?token=private#hidden',
      last_scrape_at: lastSuccess,
      last_success_at: lastSuccess,
      switched_from: {
        kind: 'hazelcast',
        code: 'http',
        status_code: 404,
        url: 'http://10.0.0.1:5801/custom/metrics',
      },
    };
    data.series[0]!.cluster_id = 1;
    data.series.push({...data.series[0]!, cluster_id: 2});
    home.getClusters.mockResolvedValue(data);
    renderTab();
    const panel = within(await screen.findByTestId('home-availability'));
    const [trigger] = panel.getAllByRole('button', {name: /最近采集 · HTTP/});
    expect(panel.getAllByText('最近采集 · HTTP :28080')).toHaveLength(1);
    expect(trigger).toHaveAccessibleName(/prod/);
    expect(panel.getAllByTestId('status-bar')[0]).toHaveTextContent('up,down');
    expect(screen.queryByText('切换原因')).toBeNull();
    fireEvent.mouseEnter(trigger!);
    expect(await screen.findByText('切换原因')).toBeVisible();
    expect(screen.getByText('http://10.0.0.1:28080/custom/metrics')).toBeVisible();
    expect(screen.getByText(formatDateTimeTz(lastSuccess))).toBeVisible();
    expect(screen.getByText(/Hazelcast · 路径不存在/)).toBeVisible();
    expect(document.body.textContent).not.toMatch(/private|token=|hidden/);
    fireEvent.click(trigger!);
    fireEvent.mouseLeave(trigger!);
    expect(trigger).toHaveAttribute('data-pinned', 'true');
    fireEvent.keyDown(document, {key: 'Escape'});
    await waitFor(() => expect(screen.queryByText('切换原因')).toBeNull());
  });

  it('opens both sanitized failures on tap and supports keyboard dismissal in English', async () => {
    const data = dashboard('prometheus');
    data.series[0]!.cluster_id = 1;
    data.nodes[0]!.latest_scrape = {
      state: 'down',
      kind: 'http',
      url: 'http://10.0.0.1:8080/metrics',
      last_scrape_at: '2026-12-29T07:04:04Z',
      failures: [
        {kind: 'hazelcast', url: 'http://10.0.0.1:5801/custom?token=private', code: 'timeout'},
        {kind: 'http', url: 'http://10.0.0.1:8080/metrics', code: 'http', status_code: 403},
      ],
    };
    home.getClusters.mockResolvedValue(data);
    render(
      <NextIntlClientProvider locale='en' messages={en} timeZone='UTC'>
        <ClusterTab query={query} update={vi.fn()} />
      </NextIntlClientProvider>,
    );
    const panel = within(await screen.findByTestId('home-availability'));
    const trigger = panel.getByRole('button', {name: /Scrape failed/});
    expect(trigger).toHaveClass('text-[var(--danger)]');
    fireEvent.pointerDown(trigger, {pointerType: 'touch'});
    fireEvent.click(trigger);
    expect(await screen.findByText('Hazelcast · Request timed out')).toBeVisible();
    expect(screen.getByText('HTTP · Access denied (HTTP 403)')).toBeVisible();
    expect(screen.getByText('No successful scrapes')).toBeVisible();
    expect(screen.getByText('http://10.0.0.1:5801/custom')).toBeVisible();
    expect(document.body.textContent).not.toContain('private');
    fireEvent.keyDown(document, {key: 'Escape'});
    await waitFor(() => expect(trigger).toHaveAttribute('aria-expanded', 'false'));
    trigger.focus();
    expect(trigger).toHaveFocus();
    fireEvent.click(trigger, {detail: 0});
    expect(await screen.findByText('No successful scrapes')).toBeVisible();
  });

  it('does not infer an endpoint from the instance or previous availability', async () => {
    const data = dashboard('prometheus');
    data.series[0]!.cluster_id = 1;
    home.getClusters.mockResolvedValue(data);
    renderTab();
    const panel = within(await screen.findByTestId('home-availability'));
    expect(panel.queryByRole('button', {name: /最近采集/})).toBeNull();
    expect(panel.getByTestId('status-bar')).toHaveTextContent('up,down');
  });

  it('renders cards, availability, trends with the heap reference line, nodes and signals', async () => {
    home.getClusters.mockResolvedValue(dashboard('prometheus'));
    const update = renderTab();
    expect(await screen.findByTestId('home-availability')).toBeTruthy();
    expect(home.getClusters).toHaveBeenCalledWith({
      cluster_id: undefined,
      environment: undefined,
      range: '1h',
    });
    const statusBarText = screen.getByTestId('status-bar').textContent ?? '';
    const statuses = statusBarText.slice(statusBarText.lastIndexOf(':') + 1).split(',');
    expect(statuses).toHaveLength(48);
    expect(statuses.slice(0, 3)).toEqual(['up', 'down', 'unknown']);
    expect(statuses.slice(2).every((s) => s === 'unknown')).toBe(true);
    const heap = screen
      .getAllByTestId('line-chart')
      .find((node) => node.textContent?.startsWith('JVM'));
    expect(heap?.textContent).toBe(
      'JVM 堆内存使用率:10.0.0.1:5801,__reference',
    );
    expect(screen.getByTestId('composition').textContent).toBe('running');
    const table = screen.getByTestId('home-node-table');
    expect(within(table).getByText('采集失败')).toBeTruthy();
    expect(within(table).getByText('1 天 1 小时')).toBeTruthy();
    expect(
      within(screen.getByTestId('home-signals')).getAllByText('异常'),
    ).toHaveLength(1);

    const scope = screen.getByTestId('home-cluster-scope');
    const cells = within(scope).getAllByRole('radio');
    expect(cells).toHaveLength(3);
    expect(cells[0]?.getAttribute('aria-checked')).toBe('true');
    expect(cells[1]?.getAttribute('aria-checked')).toBe('false');
    expect(within(cells[2]!).getByText('异常')).toBeTruthy();
    fireEvent.click(
      within(scope).getByText('single · 3.0.0'),
    );
    expect(update).toHaveBeenCalledWith({clusterId: '2', page: 1});
  });

  it('keeps cards and the node table without Prometheus and shows the trend empty state', async () => {
    home.getClusters.mockResolvedValue(dashboard('none'));
    renderTab();
    expect(await screen.findByTestId('home-trend-empty')).toBeTruthy();
    expect(screen.queryByTestId('home-availability')).toBeNull();
    expect(screen.queryByTestId('home-signals')).toBeNull();
    expect(
      within(screen.getByTestId('home-node-table')).getByText('10.0.0.1:5801'),
    ).toBeTruthy();
    expect(
      within(screen.getByTestId('home-cluster-scope')).getAllByRole('radio'),
    ).toHaveLength(3);
  });

  it('lazily loads detail groups and renders panels plus the events strip', async () => {
    home.getClusters.mockResolvedValue(dashboard('prometheus'));
    home.getClustersDetail.mockImplementation(({group}) =>
      Promise.resolve(detail(group)),
    );
    renderTab();
    const section = await screen.findByTestId('home-cluster-detail');
    await waitFor(() => {
      expect(home.getClustersDetail).toHaveBeenCalledWith({
        cluster_id: undefined,
        environment: undefined,
        group: 'jvm',
        range: '1h',
      });
    });
    expect(await within(section).findByText('堆内存池')).toBeTruthy();
    const events = within(section).getByTestId('detail-events');
    expect(events.textContent).toContain('近期节点变动');
    expect(events.textContent).toContain('节点重启 1');
    expect(events.textContent).toContain('成员数变化 1');
    expect(events.textContent).toContain('2 → 3');

    fireEvent.click(within(events).getByTestId('detail-events-trigger'));
    const popover = await screen.findByTestId('detail-events-popover');
    expect(popover.textContent).toContain('共 2 条');
    const items = within(popover).getAllByRole('listitem');
    expect(items).toHaveLength(2);
    expect(items[0]?.textContent).toContain('2 → 3');
    expect(items[1]?.textContent).toContain('10.0.0.1:5801');

    fireEvent.click(
      within(section).getByRole('button', {name: '状态存储'}),
    );
    expect(
      await within(section).findByText(
        '该集群未上报此组指标（引擎版本或配置不支持）',
      ),
    ).toBeTruthy();
    expect(home.getClustersDetail).toHaveBeenLastCalledWith(
      expect.objectContaining({group: 'store'}),
    );
  });

  it('defaults detail groups to the first node on multi-node clusters and switches between node & all views', async () => {
    const pools = [
      "CodeHeap 'non-nmethods'",
      "CodeHeap 'non-profiled nmethods'",
      "CodeHeap 'profiled nmethods'",
      'Compressed Class Space',
      'Metaspace',
    ];
    const multiDetail: HomeClusterDetail = {
      source: 'prometheus',
      range: '1h',
      start_ms: 0,
      end_ms: 3_600_000,
      step_seconds: 15,
      group: 'jvm',
      panels: [
        {
          key: 'nonheap',
          unit: 'bytes',
          series: [
            ...pools.map((pool) => ({
              instance: '192.168.0.105:15801',
              label: pool,
              points: [
                [0, 100],
                [15_000, 110],
              ] as [number, number][],
            })),
            ...pools.map((pool) => ({
              instance: '192.168.0.105:35801',
              label: pool,
              points: [
                [0, 200],
                [15_000, 220],
              ] as [number, number][],
            })),
          ],
        },
      ],
      events: [],
      partial_errors: [],
    };
    home.getClusters.mockResolvedValue(dashboard('prometheus'));
    home.getClustersDetail.mockResolvedValue(multiDetail);
    renderTab();

    const section = await screen.findByTestId('home-cluster-detail');
    const nonheapChart = await within(section).findByText(/^非堆内存:/);
    expect(nonheapChart.textContent).toBe(`非堆内存:${pools.join(',')}`);

    const selectBtn = within(section).getByTestId('detail-node-select');
    expect(selectBtn.textContent).toContain('192.168.0.105:15801');

    fireEvent.click(selectBtn);
    fireEvent.click(
      await screen.findByRole('option', {name: '192.168.0.105:35801'}),
    );
    expect(selectBtn.textContent).toContain('192.168.0.105:35801');
    expect(nonheapChart.textContent).toBe(`非堆内存:${pools.join(',')}`);

    fireEvent.click(selectBtn);
    fireEvent.click(await screen.findByRole('option', {name: '全部节点 (2)'}));
    const keys = (nonheapChart.textContent ?? '').replace('非堆内存:', '').split(',');
    expect(keys).toHaveLength(10);
    expect(keys[0]).toBe("192.168.0.105:15801 · CodeHeap 'non-nmethods'");
    expect(keys[5]).toBe("192.168.0.105:35801 · CodeHeap 'non-nmethods'");
  });

  it('flattens deadlocked/reject into signal rows and keeps members visible under node filter', async () => {
    const spikePoints = (
      count: number,
      spikeIndex: number,
      spikeValue: number,
    ): [number, number][] =>
      Array.from(
        {length: count},
        (_, index): [number, number] => [
          index * 15_000,
          index === spikeIndex ? spikeValue : 0,
        ],
      );
    const detailFor = (group: string): HomeClusterDetail => ({
      source: 'prometheus',
      range: '1h',
      start_ms: 0,
      end_ms: 3_600_000,
      step_seconds: 15,
      group,
      panels:
        group === 'gc'
          ? [
              {
                key: 'deadlocked',
                unit: 'count',
                series: [
                  {
                    instance: '10.0.0.1:5801',
                    label: 'deadlocked',
                    points: spikePoints(30, 10, 5),
                  },
                ],
              },
            ]
          : group === 'sched'
            ? [
                {
                  key: 'reject',
                  unit: 'per_second',
                  series: [
                    {
                      instance: '10.0.0.1:5801',
                      label: 'reject',
                      points: spikePoints(30, 3, 2),
                    },
                    {
                      instance: '10.0.0.2:5801',
                      label: 'reject',
                      points: [
                        [0, 0],
                        [15_000, 0],
                      ],
                    },
                  ],
                },
                {
                  key: 'members',
                  unit: 'count',
                  series: [
                    {
                      instance: 'prod',
                      label: 'members',
                      points: [
                        [0, 2],
                        [15_000, 3],
                      ],
                    },
                  ],
                },
              ]
            : group === 'store'
              ? [
                  {
                    key: 'store_owned',
                    unit: 'count',
                    series: [
                      {
                        instance: '10.0.0.1:5801',
                        label: 'running_job_info',
                        points: [[0, 12]],
                      },
                      {
                        instance: '10.0.0.2:5801',
                        label: 'running_job_info',
                        points: [[0, 8]],
                      },
                    ],
                  },
                  {
                    key: 'store_backup',
                    unit: 'count',
                    series: [
                      {
                        instance: '10.0.0.1:5801',
                        label: 'running_job_info',
                        points: [[0, 2]],
                      },
                      {
                        instance: '10.0.0.2:5801',
                        label: 'running_job_info',
                        points: [[0, 1]],
                      },
                    ],
                  },
                ]
              : group === 'proc'
                ? [
                    {
                      key: 'fds',
                      unit: 'count',
                      series: [
                        {
                          instance: '10.0.0.1:5801',
                          label: 'open',
                          points: [[0, 120]],
                        },
                        {
                          instance: '10.0.0.1:5801',
                          label: 'max',
                          points: [[0, 1024]],
                        },
                        {
                          instance: '10.0.0.2:5801',
                          label: 'open',
                          points: [[0, 240]],
                        },
                        {
                          instance: '10.0.0.2:5801',
                          label: 'max',
                          points: [[0, 1024]],
                        },
                      ],
                    },
                  ]
                : [],
      events: [],
      partial_errors: [],
    });
    home.getClusters.mockResolvedValue(dashboard('prometheus'));
    home.getClustersDetail.mockImplementation(({group}) =>
      Promise.resolve(detailFor(group)),
    );
    renderTab();
    const section = await screen.findByTestId('home-cluster-detail');

    fireEvent.click(within(section).getByRole('button', {name: 'GC 与线程'}));
    const deadlocked = await within(section).findByTestId(
      'detail-panel-deadlocked',
    );
    expect(deadlocked.querySelector('article')).toBeNull();
    const deadBar = within(deadlocked).getByTestId('status-bar');
    const deadText = deadBar.textContent ?? '';
    const deadStatuses = deadText.slice(deadText.lastIndexOf(':') + 1).split(',');
    expect(deadStatuses.length).toBeLessThanOrEqual(24);
    expect(deadStatuses).toContain('alert');
    expect(deadlocked.textContent).toContain('窗内峰值 5');
    expect(deadlocked.textContent).toContain('检出异常');

    fireEvent.click(within(section).getByRole('button', {name: '调度与集群'}));
    const reject = await within(section).findByTestId('detail-panel-reject');
    expect(reject.querySelector('article')).toBeNull();
    expect(within(reject).getAllByTestId('status-bar')).toHaveLength(1);
    expect(reject.textContent).toContain('10.0.0.1:5801');
    expect(reject.textContent).not.toContain('10.0.0.2:5801');

    const selectBtn = within(section).getByTestId('detail-node-select');
    fireEvent.click(selectBtn);
    expect(screen.queryByRole('option', {name: 'prod'})).toBeNull();
    fireEvent.click(
      await screen.findByRole('option', {name: '10.0.0.2:5801'}),
    );
    expect(within(reject).getAllByTestId('status-bar')).toHaveLength(1);
    expect(reject.textContent).toContain('10.0.0.2:5801');
    expect(reject.textContent).not.toContain('10.0.0.1:5801');

    const members = within(section).getByTestId('detail-panel-members');
    expect(members.textContent).toContain('集群级');
    expect(
      within(members).getByTestId('line-chart').textContent,
    ).toContain('prod · members');

    fireEvent.click(within(section).getByRole('button', {name: '状态存储'}));
    const storeOwned = await within(section).findByTestId(
      'detail-panel-store_owned',
    );
    expect(within(storeOwned).getByTestId('bar-chart').textContent).toBe(
      'running_job_info',
    );

    fireEvent.click(within(section).getByRole('button', {name: '进程与类加载'}));
    const fds = await within(section).findByTestId('detail-panel-fds');
    expect(fds.textContent).toContain('10.0.0.2:5801');
    expect(fds.textContent).not.toContain('10.0.0.1:5801');

    fireEvent.click(within(section).getByTestId('detail-node-select'));
    fireEvent.click(await screen.findByRole('option', {name: /全部节点/}));
    expect(fds.textContent).toContain('10.0.0.1:5801');
    expect(fds.textContent).toContain('10.0.0.2:5801');
  });

  it('excludes K8s Application templates and ephemeral instances from ClusterTab scope cards', async () => {
    const mixedDashboard: HomeClusterDashboard = {
      ...dashboard('none'),
      clusters: [
        ...dashboard('none').clusters,
        {
          id: 21,
          name: 'ui-e2e-app',
          version: '2.3.13',
          infra_type: 'kubernetes_application_template',
          health_status: 'healthy',
          nodes_online: 0,
          nodes_total: 0,
          running_jobs: 2,
          active_alerts: 1,
          critical_alerts: 0,
        },
        {
          id: 22,
          name: 'ephemeral-run-1',
          version: '2.3.13',
          infra_type: 'kubernetes_application_instance',
          health_status: 'healthy',
          nodes_online: 0,
          nodes_total: 0,
          running_jobs: 1,
          active_alerts: 0,
          critical_alerts: 0,
        },
      ],
    };
    home.getClusters.mockResolvedValue(mixedDashboard);

    render(
      <NextIntlClientProvider locale='zh' messages={zh} timeZone='UTC'>
        <ClusterTab query={query} update={vi.fn()} />
      </NextIntlClientProvider>,
    );

    const scope = await screen.findByTestId('home-cluster-scope');
    expect(within(scope).getAllByRole('radio')).toHaveLength(3);
    expect(within(scope).queryByText(/ui-e2e-app/)).toBeNull();
    expect(within(scope).queryByText(/ephemeral-run-1/)).toBeNull();
  });

  it('propagates environment to cluster queries and renders EnvironmentBadge on scope cards and node table', async () => {
    const envDashboard: HomeClusterDashboard = {
      ...dashboard('none'),
      clusters: [
        {
          ...dashboard('none').clusters[0]!,
          environment: 'prod',
        },
        {
          ...dashboard('none').clusters[1]!,
          environment: 'dev',
        },
      ],
    };
    home.getClusters.mockResolvedValue(envDashboard);
    render(
      <NextIntlClientProvider locale='zh' messages={zh} timeZone='UTC'>
        <ClusterTab query={{...query, environment: 'prod'}} update={vi.fn()} />
      </NextIntlClientProvider>,
    );

    const scope = await screen.findByTestId('home-cluster-scope');
    expect(home.getClusters).toHaveBeenCalledWith({
      cluster_id: undefined,
      environment: 'prod',
      range: '1h',
    });
    expect(within(scope).getByText('生产')).toBeInTheDocument();
    expect(within(scope).getByText('开发')).toBeInTheDocument();
    expect(
      within(screen.getByTestId('home-node-table')).getAllByText('生产').length,
    ).toBeGreaterThan(0);
  });

  it('fills unsampled historical availability cells as unknown, nulls missing composition periods, and avoids memory color collisions', async () => {
    const DAY = 86_400_000;
    const end = Date.parse('2026-10-15T12:00:00Z');
    const start = end - 7 * DAY;
    const sevenDay: HomeClusterDashboard = {
      ...dashboard('prometheus'),
      range: '7d',
      start_ms: start,
      end_ms: end,
      step_seconds: 3600,
      cell_seconds: 12600,
      series: [
        {
          key: 'availability',
          label: 'pod-0',
          points: [[end - 3_600_000, 1]],
        },
        {
          key: 'container_mem',
          label: 'pod-0',
          cluster_id: 1,
          points: [[end - 3_600_000, 55], [end, 60]],
        },
        {
          key: 'container_mem',
          label: 'pod-1',
          cluster_id: 1,
          points: [[end - 3_600_000, 45], [end, 50]],
        },
        {
          key: 'heap',
          label: 'pod-0',
          cluster_id: 1,
          points: [[end - 3_600_000, 35], [end, 38]],
        },
        {
          key: 'heap',
          label: 'pod-1',
          cluster_id: 1,
          points: [[end - 3_600_000, 28], [end, 30]],
        },
        {
          key: 'job_state',
          label: 'running',
          points: [[end - 3_600_000, 2], [end, 3]],
        },
      ],
    };
    home.getClusters.mockResolvedValue(sevenDay);
    render(
      <NextIntlClientProvider locale='zh' messages={zh} timeZone='UTC'>
        <ClusterTab query={{...query, range: '7d'}} update={vi.fn()} />
      </NextIntlClientProvider>,
    );

    const statusText = (await screen.findByTestId('status-bar')).textContent ?? '';
    const cells = statusText.slice(statusText.lastIndexOf(':') + 1).split(',');
    expect(cells).toHaveLength(48);
    expect(cells[0]).toBe('unknown');
    expect(cells[cells.length - 1]).toBe('up');

    const compEl = screen.getByTestId('composition');
    const periods = (compEl.getAttribute('data-periods') ?? '').split('|');
    expect(periods).toHaveLength(24);
    expect(periods[0]).toMatch(/^\d{2}\/\d{2} \d{2}:\d{2}$/);
    const compValues = JSON.parse(compEl.getAttribute('data-values') ?? '[]') as {
      id: string;
      values: (number | null)[];
    }[];
    expect(compValues[0].values[0]).toBeNull();
    expect(compValues[0].values[compValues[0].values.length - 1]).toBe(3);

    const heapChart = screen
      .getAllByTestId('line-chart')
      .find((node) => node.textContent?.startsWith('JVM'));
    const colorEntries = (heapChart?.getAttribute('data-series-colors') ?? '')
      .split('|')
      .filter(Boolean);
    expect(colorEntries).toHaveLength(4);
    const assignedColors = colorEntries.map((entry) => entry.split('=')[1]);
    expect(new Set(assignedColors).size).toBe(4);
  });

  it.each([
    {
      range: '1h' as const,
      start: '2026-12-31T23:30:00Z',
      end: '2027-01-01T00:30:00Z',
      stepSeconds: 60,
      pattern: /^\d{4}\/\d{2}\/\d{2} \d{2}:\d{2}$/,
    },
    {
      range: '24h' as const,
      start: '2026-12-31T03:09:00Z',
      end: '2027-01-01T03:09:00Z',
      stepSeconds: 300,
      pattern: /^\d{4}\/\d{2}\/\d{2} \d{2}:\d{2}$/,
    },
    {
      range: '7d' as const,
      start: '2026-12-26T00:00:00Z',
      end: '2027-01-02T00:00:00Z',
      stepSeconds: 1800,
      pattern: /^\d{4}\/\d{2}\/\d{2} \d{2}:\d{2}$/,
    },
    {
      range: '30d' as const,
      start: '2026-12-03T00:00:00Z',
      end: '2027-01-02T00:00:00Z',
      stepSeconds: 7200,
      pattern: /^\d{4}\/\d{2}\/\d{2}$/,
    },
  ])(
    'keeps unique CompositionChart period labels and line axis ticks across a cross-year $range window',
    async ({range, start: startIso, end: endIso, stepSeconds, pattern}) => {
      setUserTimezonePreference('UTC');
      try {
        const start = Date.parse(startIso);
        const end = Date.parse(endIso);
        const crossYear: HomeClusterDashboard = {
          ...dashboard('prometheus'),
          range,
          start_ms: start,
          end_ms: end,
          step_seconds: stepSeconds,
          cell_seconds: 1800,
          series: [
            {
              key: 'heap',
              label: 'node-1',
              points: [
                [start, 32],
                [end, 48],
              ],
            },
            {
              key: 'job_state',
              label: 'running',
              points: [
                [start, 1],
                [end, 4],
              ],
            },
          ],
        };
        home.getClusters.mockResolvedValueOnce(crossYear);
        render(
          <NextIntlClientProvider locale='zh' messages={zh} timeZone='UTC'>
            <ClusterTab query={{...query, range}} update={vi.fn()} />
          </NextIntlClientProvider>,
        );

        const compEl = await screen.findByTestId('composition');
        const periods = (compEl.getAttribute('data-periods') ?? '').split('|');
        expect(periods).toHaveLength(24);
        expect(new Set(periods).size).toBe(24);
        for (const period of periods) {
          expect(period).toMatch(pattern);
        }
        const compValues = JSON.parse(compEl.getAttribute('data-values') ?? '[]') as {
          id: string;
          values: (number | null)[];
        }[];
        expect(compValues[0].values[0]).toBe(1);
        expect(compValues[0].values[compValues[0].values.length - 1]).toBe(4);

        const lineEl = screen.getAllByTestId('line-chart')[0];
        const axisLabels = (lineEl.getAttribute('data-axis-labels') ?? '')
          .split('|')
          .filter(Boolean);
        expect(axisLabels.length).toBeGreaterThanOrEqual(2);
        expect(new Set(axisLabels).size).toBe(axisLabels.length);
        for (const axisLabel of axisLabels) {
          expect(axisLabel).toMatch(pattern);
        }
      } finally {
        setUserTimezonePreference('');
      }
    },
  );
});
