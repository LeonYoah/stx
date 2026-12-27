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
import type {PlatformSnapshotData} from '@/lib/services/monitoring';
import {PlatformTab} from '../PlatformTab';
import type {DashboardQuery} from '../use-dashboard-query';

const mock = vi.hoisted(() => ({
  getPlatformSnapshotSafe: vi.fn(),
}));
vi.mock('@/lib/services', () => ({
  default: {
    monitoring: {
      getPlatformSnapshotSafe: mock.getPlatformSnapshotSafe,
    },
  },
}));
vi.mock('@/components/arc/line-chart/line-chart', () => ({
  LineChart: ({
    label,
    series,
    data,
  }: {
    label: string;
    series: {key: string}[];
    data: {key: string; axisLabel?: string; values: Record<string, number | undefined>}[];
  }) => (
    <div
      data-testid='line-chart'
      data-points={String(data.length)}
      data-first-axis={data[0]?.axisLabel ?? ''}
      data-first-missing={
        data.length > 0 && series.every((s) => data[0]?.values[s.key] === undefined)
          ? 'true'
          : 'false'
      }
    >
      {label}:{series.map((item) => item.key).join(',')}
    </div>
  ),
}));

const baseQuery: DashboardQuery = {
  tab: 'platform',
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

function snapshot(overrides: Partial<PlatformSnapshotData> = {}): PlatformSnapshotData {
  return {
    available: true,
    server: {
      version: '1.2.3',
      uptime_seconds: 7200,
      goroutines: 42,
      rss_bytes: 256 * 1024 * 1024,
      heap_inuse_bytes: 96 * 1024 * 1024,
      http_rps: 12.5,
      http_5xx_ratio: 0.001,
      http_p95_seconds: 0.05,
      db_open: 4,
      db_in_use: 2,
      db_wait_count_rate: 0.01,
      agents_connected: 1,
      tsdb: {
        head_series: 1500,
        blocks_bytes: 2 * 1024 * 1024,
        compactions_failed: 0,
      },
    },
    agents: [
      {
        host_id: 7,
        host_name: 'prod-01',
        online: true,
        version: '1.2.3',
        uptime_seconds: 3600,
        rss_bytes: 40 * 1024 * 1024,
        cpu_ratio: 0.12,
        goroutines: 18,
        command_failures_1h: 0,
        last_report_at: '2025-01-01T12:00:00+08:00',
      },
      {
        host_id: 8,
        host_name: 'legacy-02',
        online: false,
        version: '1.0.0',
        uptime_seconds: null,
        rss_bytes: null,
        cpu_ratio: null,
        goroutines: null,
        command_failures_1h: null,
        last_report_at: null,
      },
    ],
    trends: {
      rss_bytes: [
        [0, 100],
        [60_000, 120],
      ],
      heap_inuse_bytes: [[0, 50]],
      http_rps: [],
      http_5xx_ratio: [],
    },
    ...overrides,
  };
}

const renderTab = (query?: Partial<DashboardQuery>) =>
  render(
    <NextIntlClientProvider locale='zh' messages={zh} timeZone='UTC'>
      <PlatformTab query={query ? {...baseQuery, ...query} : undefined} />
    </NextIntlClientProvider>,
  );

describe('PlatformTab', () => {
  beforeEach(() => vi.clearAllMocks());

  it('renders server overview panels and the agent table', async () => {
    mock.getPlatformSnapshotSafe.mockResolvedValue({
      success: true,
      data: snapshot(),
    });
    renderTab();

    expect(await screen.findByText('STX Server')).toBeTruthy();
    expect(screen.getByText('v1.2.3')).toBeTruthy();
    const charts = await screen.findAllByTestId('line-chart');
    expect(charts).toHaveLength(3);
    expect(charts[0].textContent).toBe('内存:rss,heap');
    expect(screen.getByText('HTTP P95')).toBeTruthy();
    expect(screen.getByText('DB 连接池')).toBeTruthy();
    expect(screen.getByText('压缩失败')).toBeTruthy();
    expect(screen.getByText('prod-01')).toBeTruthy();
    expect(screen.getByText('legacy-02')).toBeTruthy();
    expect(screen.getByText('版本不一致')).toBeTruthy();
    expect(screen.getAllByText('-').length).toBeGreaterThan(0);
  });

  it('renders agent table when trends and window metadata are absent', async () => {
    mock.getPlatformSnapshotSafe.mockResolvedValue({
      success: true,
      data: {
        available: true,
        server: {version: '1.7.0'},
        agents: [{host_id: 1, host_name: 'agent-initial', online: true}],
      } as PlatformSnapshotData,
    });

    renderTab({range: '1h'});
    const table = await screen.findByTestId('home-agent-table');
    expect(mock.getPlatformSnapshotSafe).toHaveBeenCalledWith({range: '1h'});
    expect(table.textContent).toContain('agent-initial');
  });

  it('passes preset range and renders full window with leading gaps and cross-day ticks', async () => {
    const DAY = 86_400_000;
    const end = Date.parse('2026-10-15T12:00:00Z');
    const start = end - 7 * DAY;
    mock.getPlatformSnapshotSafe.mockResolvedValue({
      success: true,
      data: snapshot({
        trends: {
          start_ms: start,
          end_ms: end,
          step_seconds: 1800,
          rss_bytes: [
            [end - 3_600_000, 200],
            [end, 220],
          ],
          heap_inuse_bytes: [[end, 100]],
          http_rps: [],
          http_5xx_ratio: [],
        },
      }),
    });

    renderTab({range: '7d'});
    const charts = await screen.findAllByTestId('line-chart');
    expect(mock.getPlatformSnapshotSafe).toHaveBeenCalledWith({range: '7d'});
    expect(Number(charts[0].getAttribute('data-points'))).toBeGreaterThan(100);
    expect(charts[0].getAttribute('data-first-missing')).toBe('true');
    expect(charts[0].getAttribute('data-first-axis')).toMatch(/^\d{2}\/\d{2} \d{2}:\d{2}$/);
  });

  it('passes custom start/end window and disables polling', async () => {
    const setIntervalSpy = vi.spyOn(window, 'setInterval');
    try {
      const start = Date.parse('2026-10-01T00:00:00Z');
      const end = Date.parse('2026-10-05T00:00:00Z');
      mock.getPlatformSnapshotSafe.mockResolvedValue({
        success: true,
        data: snapshot({
          trends: {
            start_ms: start,
            end_ms: end,
            step_seconds: 1800,
            rss_bytes: [[end, 220]],
          },
        }),
      });

      renderTab({start, end});
      await waitFor(() => {
        expect(mock.getPlatformSnapshotSafe).toHaveBeenCalledWith({start, end});
      });
      const pollCalls = setIntervalSpy.mock.calls.filter((call) => call[1] === 30_000);
      expect(pollCalls).toHaveLength(0);
    } finally {
      setIntervalSpy.mockRestore();
    }
  });

  it('degrades to the shared empty state plus the external probe note', async () => {
    mock.getPlatformSnapshotSafe.mockResolvedValue({
      success: true,
      data: {
        available: false,
        reason: 'observability_disabled',
        agents: [],
      } as unknown as PlatformSnapshotData,
    });
    renderTab();
    expect(await screen.findByTestId('home-trend-empty')).toBeTruthy();
    expect(screen.getByText(/api\/v1\/health/)).toBeTruthy();
    expect(screen.queryByText('STX Server')).toBeNull();
  });

  it('shows an empty agent table message when no agents are registered', async () => {
    mock.getPlatformSnapshotSafe.mockResolvedValue({
      success: true,
      data: snapshot({agents: []}),
    });
    renderTab();
    expect(await screen.findByText('暂无已注册 Agent')).toBeTruthy();
  });

  it('keeps the error line when the snapshot request fails', async () => {
    mock.getPlatformSnapshotSafe.mockResolvedValue({
      success: false,
      error: 'boom',
    });
    renderTab();
    expect(
      await screen.findByText('加载平台监控数据失败'),
    ).toBeTruthy();
  });

  it('renders db pool rows, slow-sql disclosure and expands details on click', async () => {
    mock.getPlatformSnapshotSafe.mockResolvedValue({
      success: true,
      data: snapshot({
        server: {
          ...snapshot().server,
          db_p95_seconds: 0.012,
          db_slow_queries_1h: 2,
          db_errors_1h: 1,
          db_wait_duration_rate: 0.004,
          db_slow_threshold_ms: 200,
          db_pools: [
            {name: 'write', open: 1, in_use: 1, wait_count_rate: 0, wait_duration_rate: 0},
            {name: 'read', open: 8, in_use: 3, wait_count_rate: 0.1, wait_duration_rate: 0.002},
          ],
        },
        recent_slow_sql: [
          {
            timestamp: '2025-01-01T12:00:00+08:00',
            elapsed_ms: 350,
            rows: 12,
            op: 'select',
            sql: 'select * from sync_jobs',
          },
        ],
        slow_routes: [
          {method: 'GET', route: '/api/v1/sync/jobs', p95_seconds: 0.8},
        ],
        error_routes: [
          {method: 'POST', route: '/api/v1/clusters', error_rate: 0.5},
        ],
      } as unknown as PlatformSnapshotData),
    });
    renderTab();

    expect(await screen.findByText('数据库查询 P95')).toBeTruthy();
    expect(screen.getByText('慢查询（1 小时）')).toBeTruthy();
    expect(screen.getByText('写连接池')).toBeTruthy();
    expect(screen.getByText('读连接池')).toBeTruthy();
    expect(screen.getByText('3/8')).toBeTruthy();

    expect(screen.queryByText('select * from sync_jobs')).toBeNull();
    fireEvent.click(screen.getByText('慢查询与慢接口'));
    expect(await screen.findByText('select * from sync_jobs')).toBeTruthy();
    expect(screen.getByText('350ms')).toBeTruthy();
    expect(screen.getByText(/\/api\/v1\/sync\/jobs/)).toBeTruthy();
    expect(screen.getByText(/\/api\/v1\/clusters/)).toBeTruthy();
  });

  it('collapses to the no-slow-sql line when nothing is slow', async () => {
    mock.getPlatformSnapshotSafe.mockResolvedValue({
      success: true,
      data: snapshot(),
    });
    renderTab();
    expect(await screen.findByText('近 1 小时无慢查询')).toBeTruthy();
  });

  it('counts ring-buffer records before tsdb catches up and rounds fractional increase', async () => {
    mock.getPlatformSnapshotSafe.mockResolvedValue({
      success: true,
      data: snapshot({
        server: {
          ...snapshot().server,
          db_slow_queries_1h: 0.4,
          db_slow_threshold_ms: 200,
        },
        recent_slow_sql: [
          {
            timestamp: '2025-01-01T12:00:00+08:00',
            elapsed_ms: 350,
            rows: 12,
            op: 'select',
            sql: 'select * from sync_jobs',
          },
        ],
      } as unknown as PlatformSnapshotData),
    });
    renderTab();
    expect(await screen.findByText(/1 条慢查询/)).toBeTruthy();

    mock.getPlatformSnapshotSafe.mockResolvedValue({
      success: true,
      data: snapshot({
        server: {
          ...snapshot().server,
          db_slow_queries_1h: 9.6,
          db_slow_threshold_ms: 200,
        },
        recent_slow_sql: [],
      } as unknown as PlatformSnapshotData),
    });
    renderTab();
    expect(await screen.findByText(/10 条慢查询/)).toBeTruthy();
  });
});
