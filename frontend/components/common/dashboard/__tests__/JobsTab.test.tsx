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

import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react';
import {NextIntlClientProvider} from 'next-intl';
import {beforeEach, describe, expect, it, vi} from 'vitest';
import zh from '@/lib/i18n/locales/zh.json';
import type {HomeJobDashboard, HomeVolume} from '@/lib/services/dashboard';
import {JobsTab} from '../JobsTab';
import type {DashboardQuery} from '../use-dashboard-query';

if (typeof window.matchMedia !== 'function') {
  window.matchMedia = ((query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addListener: () => {},
    removeListener: () => {},
    addEventListener: () => {},
    removeEventListener: () => {},
    dispatchEvent: () => false,
  })) as unknown as typeof window.matchMedia;
}

const home = vi.hoisted(() => ({getJobs: vi.fn(), getVolume: vi.fn()}));
vi.mock('@/lib/services/dashboard', async () => {
  const actual = await vi.importActual<
    typeof import('@/lib/services/dashboard')
  >('@/lib/services/dashboard');
  return {
    ...actual,
    HomeService: {
      ...actual.HomeService,
      getJobs: home.getJobs,
      getVolume: home.getVolume,
    },
  };
});
vi.mock('@/components/arc/brush-chart/brush-chart', () => ({
  BrushChart: ({
    label,
    data,
    annotations,
    formatValue,
    unit,
  }: {
    label: string;
    data: unknown[];
    annotations: {label: string}[];
    formatValue: (value: number) => string;
    unit?: string;
  }) => (
    <div
      data-testid='brush'
      data-formatted-rate={[formatValue(2048), unit].filter(Boolean).join(' ')}
      data-invalid-rate={[formatValue(Infinity), unit].filter(Boolean).join(' ')}
    >
      {label}|{data.length}|{annotations.map((item) => item.label).join(',')}
    </div>
  ),
}));
vi.mock('@/components/arc/bar-chart/bar-chart', () => ({
  BarChart: ({data}: {data: {label: string}[]}) => (
    <div data-testid='arc-bar'>{data.map((item) => item.label).join(',')}</div>
  ),
}));
vi.mock('@/components/charts/bar-chart', () => ({
  BarChart: ({
    categories,
    series,
    label,
  }: {
    categories: string[];
    series?: {name: string}[];
    label: string;
  }) => (
    <div data-testid='beui-bar'>
      {label}:{categories.join(',')}|{(series ?? []).map((s) => s.name).join(',')}
    </div>
  ),
}));
vi.mock('@/components/charts/sankey-chart', () => ({
  SankeyChart: ({
    nodes,
    links,
  }: {
    nodes: {label: string}[];
    links: unknown[];
  }) => (
    <div data-testid='sankey'>
      {nodes.map((node) => node.label).join(',')}|{links.length}
    </div>
  ),
}));
vi.mock('@/components/charts/heat-calendar', () => ({
  HeatCalendar: ({
    values,
    endDate,
    unit,
  }: {
    values: number[][];
    endDate: Date;
    unit: string;
  }) => (
    <div data-testid='calendar'>
      {unit}|{values.flat().reduce((a, b) => a + b, 0)}|
      {endDate.toISOString().slice(0, 10)}
    </div>
  ),
}));

const payload = (source: 'prometheus' | 'none'): HomeJobDashboard => ({
  source,
  range: '1h',
  start_ms: 0,
  end_ms: 3_600_000,
  step_seconds: 15,
  window_seconds: 3600,
  throughput: [
    {
      key: 'write',
      points: [
        [0, 5],
        [15_000, 6],
      ],
    },
    {key: 'read', points: [[0, 7]]},
    {key: 'write_bytes', points: []},
    {key: 'read_bytes', points: []},
  ],
  annotations: [
    {ts_ms: 1, kind: 'job_failed', title: 'orders', viewable: true},
  ],
  top_write: [{job_id: 1, name: 'orders', value: 2, viewable: true}],
  top_cdc: [],
  flow: [{source: 'MySQL-CDC', sink: '?', value: 10}],
  checkpoints: [
    {
      job_id: 1,
      name: 'orders',
      value: 2.5,
      max_seconds: 2.5,
      failures: 2,
      viewable: true,
    },
  ],
  hotspots: [
    {
      job_id: 1,
      name: 'orders',
      value: 0.82,
      kind: 'backpressure',
      vertex: 'Sink[0]',
      viewable: true,
    },
  ],
  calendar: {
    weeks: 2,
    end_date: '2026-11-15',
    runs: [
      [0, 0, 0, 0, 0, 0, 0],
      [0, 1, 0, 0, 0, 0, 2],
    ],
    failed: [
      [0, 0, 0, 0, 0, 0, 0],
      [0, 0, 0, 0, 0, 0, 1],
    ],
  },
});

const volumePayload = (): HomeVolume => ({
  source: 'prometheus',
  range: '24h',
  start_ms: 1_000,
  end_ms: 90_000_000,
  granularity: 'day',
  split: 'none',
  oldest_sample_ms: 0,
  totals: null,
  buckets: [
    {start_ms: 1_000, end_ms: 86_400_000, label: '2026-11-15', partial: true},
    {
      start_ms: 86_400_000,
      end_ms: 90_000_000,
      label: '2026-11-16',
      partial: true,
    },
  ],
  series: [
    {metric: 'write_rows', group_id: '0', totals: [100, 50]},
    {metric: 'read_rows', group_id: '0', totals: [80, 40]},
  ],
  groups: {},
});

const base: DashboardQuery = {
  tab: 'jobs',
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
const renderTab = (query: Partial<DashboardQuery> = {}) =>
  render(
    <NextIntlClientProvider locale='zh' messages={zh} timeZone='UTC'>
      <JobsTab query={{...base, ...query}} />
    </NextIntlClientProvider>,
  );

describe('JobsTab', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    home.getVolume.mockResolvedValue(volumePayload());
  });

  it('renders every block with Prometheus and switches throughput metrics', async () => {
    home.getJobs.mockResolvedValue(payload('prometheus'));
    renderTab({clusterId: 2});
    expect((await screen.findByTestId('brush')).textContent).toBe(
      '写入（行/秒）|2|作业失败',
    );
    expect(home.getJobs).toHaveBeenCalledWith({
      cluster_id: 2,
      environment: undefined,
      range: '1h',
    });
    expect(screen.getByTestId('brush')).toHaveAttribute('data-formatted-rate', '2K 行/秒');
    const tablist = screen.getByRole('tablist', {name: '吞吐指标'});
    expect(
      screen.queryByRole('group', {name: '吞吐指标'}),
    ).toBeNull();
    const writeTab = within(tablist).getByTestId('home-throughput-tab-write');
    expect(writeTab.textContent).toContain('5.5');
    expect(writeTab.textContent).toContain('峰值 6 行/秒');
    expect(
      within(tablist).getByTestId('home-throughput-tab-write_bytes')
        .textContent,
    ).toContain('—');
    fireEvent.click(
      within(tablist).getByTestId('home-throughput-tab-read'),
    );
    expect(screen.getByTestId('brush').textContent).toBe(
      '读取（行/秒）|1|作业失败',
    );
    const readTab = within(tablist).getByTestId(
      'home-throughput-tab-read',
    );
    readTab.focus();
    fireEvent.keyDown(readTab, {key: 'ArrowRight'});
    const bytesTab = within(tablist).getByTestId(
      'home-throughput-tab-write_bytes',
    );
    expect(bytesTab.getAttribute('aria-selected')).toBe('true');
    expect(bytesTab).toHaveFocus();
    expect(screen.getByTestId('brush').textContent).toBe(
      '写入（B/s）|0|作业失败',
    );
    expect(screen.getByTestId('brush')).toHaveAttribute('data-formatted-rate', '2.0 KB/s');
    expect(screen.getByTestId('brush')).toHaveAttribute('data-invalid-rate', '-');
    expect(
      within(screen.getByTestId('home-top-write')).getByTestId('beui-bar')
        .textContent,
    ).toBe('写入速率 Top 8:orders|平均写入速率');
    expect(
      within(screen.getByTestId('home-top-cdc')).getByText(
        '该时间窗口内没有数据',
      ),
    ).toBeTruthy();
    expect(screen.getByTestId('sankey').textContent).toBe('MySQL-CDC,未识别|1');
    expect(screen.getByTestId('arc-bar').textContent).toBe('orders（失败 2）');
    expect(
      within(screen.getByTestId('home-hotspots')).getByText('82%'),
    ).toBeTruthy();
    expect(screen.getByTestId('calendar').textContent).toBe(
      '次运行|3|2026-11-15',
    );
    fireEvent.click(screen.getByText('失败'));
    expect(screen.getByTestId('calendar').textContent).toBe(
      '次失败|1|2026-11-15',
    );
  });

  it('shows sub-tick nonzero rates as "<step" instead of 0', async () => {
    const tiny = payload('prometheus');
    tiny.throughput = [
      {
        key: 'write',
        points: [
          [0, 0.00208],
          [15_000, 0.00417],
        ],
      },
      {key: 'read', points: [[0, 0]]},
      {
        key: 'write_bytes',
        points: [
          [0, 0.01875],
          [15_000, 0.0375],
        ],
      },
      {key: 'read_bytes', points: [[0, 0]]},
    ];
    home.getJobs.mockResolvedValue(tiny);
    renderTab();
    await screen.findByTestId('home-throughput');
    const tablist = screen.getByRole('tablist', {name: '吞吐指标'});
    const writeTab = within(tablist).getByTestId('home-throughput-tab-write');
    expect(writeTab.textContent).toContain('<0.1');
    expect(writeTab.textContent).toContain('峰值 <0.1 行/秒');
    const bytesTab = within(tablist).getByTestId(
      'home-throughput-tab-write_bytes',
    );
    expect(bytesTab.textContent).toContain('<1');
    expect(bytesTab.textContent).toContain('峰值 <1 B/s');
    const readTab = within(tablist).getByTestId('home-throughput-tab-read');
    expect(readTab.textContent).toContain('峰值 0 行/秒');
    expect(readTab.textContent).not.toContain('<');
  });

  it('collapses empty secondary panels into one-line strips', async () => {
    const empty = payload('prometheus');
    empty.top_write = [];
    empty.top_cdc = [];
    empty.checkpoints = [];
    empty.hotspots = [];
    empty.flow = [];
    home.getJobs.mockResolvedValue(empty);
    home.getVolume.mockResolvedValue({...volumePayload(), series: []});
    renderTab();
    await screen.findByTestId('home-throughput');
    await waitFor(() =>
      expect(screen.getByTestId('home-volume').className).toContain('h-11'),
    );
    for (const testId of [
      'home-top-write',
      'home-top-cdc',
      'home-flow',
      'home-checkpoints',
      'home-hotspots',
      'home-volume',
    ]) {
      const strip = screen.getByTestId(testId);
      expect(strip.className).toContain('h-11');
      expect(strip.textContent).toContain('该时间窗口内没有数据');
      expect(strip.querySelector('h3')?.textContent).toBeTruthy();
    }
    expect(screen.queryByTestId('beui-bar')).toBeNull();
    expect(screen.queryByText('按集群')).toBeNull();
    expect(screen.queryByRole('table')).toBeNull();
  });

  it('shows only the calendar without Prometheus and requests a custom window as given', async () => {
    home.getJobs.mockResolvedValue(payload('none'));
    renderTab({start: 1_000, end: 2_000});
    expect(await screen.findByTestId('home-trend-empty')).toBeTruthy();
    expect(screen.getByTestId('calendar')).toBeTruthy();
    expect(screen.queryByTestId('home-throughput')).toBeNull();
    expect(home.getJobs).toHaveBeenCalledWith({
      cluster_id: undefined,
      environment: undefined,
      start: 1_000,
      end: 2_000,
    });
  });

  it('renders the volume chart and refetches on split changes', async () => {
    home.getJobs.mockResolvedValue(payload('prometheus'));
    renderTab();
    const panel = await screen.findByTestId('home-volume');
    expect(within(panel).getByTestId('beui-bar').textContent).toBe(
      '数据量:11-15,11-16|全部',
    );
    expect(home.getVolume).toHaveBeenCalledWith({
      cluster_id: undefined,
      environment: undefined,
      granularity: 'auto',
      split: 'none',
      range: '1h',
    });
    expect(within(panel).queryByText(/首末桶被时间窗裁掉/)).toBeNull();

    fireEvent.click(within(panel).getByText('按集群'));
    expect(home.getVolume).toHaveBeenLastCalledWith(
      expect.objectContaining({split: 'cluster'}),
    );
    const calls = home.getVolume.mock.calls.length;
    fireEvent.click(within(panel).getByText('读取行数'));
    expect(home.getVolume.mock.calls.length).toBe(calls);
  });

  it('renders week buckets as Mon–Sun ranges and gaps no_data buckets', async () => {
    home.getJobs.mockResolvedValue(payload('prometheus'));
    home.getVolume.mockResolvedValue({
      ...volumePayload(),
      granularity: 'week',
      buckets: [
        {
          start_ms: 1_000,
          end_ms: 86_400_000,
          label: '2026-11-09',
          partial: false,
          no_data: true,
        },
        {
          start_ms: 86_400_000,
          end_ms: 90_000_000,
          label: '2026-11-16',
          partial: true,
        },
      ],
    });
    renderTab();
    const panel = await screen.findByTestId('home-volume');
    expect(within(panel).getByTestId('beui-bar').textContent).toBe(
      '数据量:11/09–11/15,11/16–11/22|全部',
    );
    expect(within(panel).queryByText(/首末桶被时间窗裁掉/)).toBeNull();
    expect(within(panel).queryByText(/早于最早样本的桶没有数据/)).toBeNull();
  });

  it('names split groups from the groups map', async () => {
    home.getJobs.mockResolvedValue(payload('prometheus'));
    home.getVolume.mockResolvedValue({
      ...volumePayload(),
      split: 'cluster',
      series: [
        {metric: 'write_rows', group_id: '3', totals: [10, 5]},
        {metric: 'write_rows', group_id: '9', totals: [2, 1]},
      ],
      groups: {'3': 'prod'},
    });
    renderTab();
    const panel = await screen.findByTestId('home-volume');
    fireEvent.click(within(panel).getByText('按集群'));
    await within(panel).findByText('按集群');
    expect(
      within(panel).getByTestId('beui-bar').textContent,
    ).toContain('prod,#9');
  });

  it('keeps the date on sub-day labels spanning days and drops it within one day', async () => {
    home.getJobs.mockResolvedValue(payload('prometheus'));
    home.getVolume.mockResolvedValue({
      ...volumePayload(),
      granularity: 'hour',
      buckets: [
        {start_ms: 1, end_ms: 2, label: '2026-11-15 22:00', partial: false},
        {start_ms: 2, end_ms: 3, label: '2026-11-15 23:00', partial: false},
        {start_ms: 3, end_ms: 4, label: '2026-11-16 00:00', partial: false},
        {start_ms: 4, end_ms: 5, label: '2026-11-16 01:00', partial: false},
      ],
      series: [{metric: 'write_rows', group_id: '0', totals: [1, 2, 3, 4]}],
    });
    renderTab();
    const panel = await screen.findByTestId('home-volume');
    expect(within(panel).getByTestId('beui-bar').textContent).toBe(
      '数据量:11-15 22:00,11-15 23:00,11-16 00:00,11-16 01:00|全部',
    );
  });

  it('shows bare clock labels when all sub-day buckets share one day', async () => {
    home.getJobs.mockResolvedValue(payload('prometheus'));
    home.getVolume.mockResolvedValue({
      ...volumePayload(),
      granularity: 'hour',
      buckets: [
        {start_ms: 1, end_ms: 2, label: '2026-11-15 12:00', partial: true},
        {start_ms: 2, end_ms: 3, label: '2026-11-15 13:00', partial: false},
      ],
      series: [{metric: 'write_rows', group_id: '0', totals: [7, 9]}],
    });
    renderTab();
    const panel = await screen.findByTestId('home-volume');
    expect(within(panel).getByTestId('beui-bar').textContent).toBe(
      '数据量:12:00,13:00|全部',
    );
  });

  it('propagates environment filter to jobs and volume requests', async () => {
    home.getJobs.mockResolvedValue(payload('prometheus'));
    renderTab({environment: 'test'});
    await screen.findByTestId('home-throughput');
    expect(home.getJobs).toHaveBeenCalledWith({
      cluster_id: undefined,
      environment: 'test',
      range: '1h',
    });
    expect(home.getVolume).toHaveBeenCalledWith({
      cluster_id: undefined,
      environment: 'test',
      granularity: 'auto',
      split: 'none',
      range: '1h',
    });
  });
});
