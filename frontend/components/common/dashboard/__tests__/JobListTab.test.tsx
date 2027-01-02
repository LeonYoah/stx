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
import type {SyncJobInstance, SyncJobListData} from '@/lib/services/sync';
import {JobListTab} from '../JobListTab';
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
if (typeof globalThis.ResizeObserver === 'undefined') {
  globalThis.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  } as unknown as typeof ResizeObserver;
}
if (!HTMLElement.prototype.hasPointerCapture) {
  HTMLElement.prototype.hasPointerCapture = () => false;
}
if (!HTMLElement.prototype.scrollIntoView) {
  HTMLElement.prototype.scrollIntoView = () => {};
}

const sync = vi.hoisted(() => ({
  getTask: vi.fn(),
  listJobs: vi.fn(),
  getJobSparklines: vi.fn(),
  cancelJob: vi.fn(),
  recoverJob: vi.fn(),
  getJobTimeseries: vi.fn(),
}));
const auth = vi.hoisted(() => ({getUserInfo: vi.fn()}));
const monitoring = vi.hoisted(() => ({listNotifiableUsers: vi.fn()}));

const cluster = vi.hoisted(() => ({getCluster: vi.fn()}));
vi.mock('@/lib/services', () => ({default: {sync, auth, monitoring, cluster}}));
vi.mock('next/navigation', () => ({
  useRouter: () => ({push: vi.fn(), replace: vi.fn(), prefetch: vi.fn()}),
  useSearchParams: () => new URLSearchParams(),
}));
vi.mock('@/components/charts/sparkline', () => ({
  Sparkline: ({label}: {label: string}) => (
    <span data-testid='sparkline'>{label}</span>
  ),
}));
vi.mock('@/components/common/sync/job-table/JobDetailHost', () => ({
  JobDetailHost: ({job, open}: {job: SyncJobInstance | null; open: boolean}) =>
    open && job ? <div data-testid='detail-host'>{job.id}</div> : null,
}));

const job = (
  id: number,
  status: SyncJobInstance['status'],
  extra: Partial<SyncJobInstance> = {},
): SyncJobInstance => ({
  id,
  task_id: 10 + id,
  task_version: 1,
  run_type: 'run',
  platform_job_id: String(id),
  engine_job_id: `e${id}`,
  status,
  submit_spec: {job_name: `job-${id}`},
  result_preview: {},
  error_message: '',
  created_by: 1,
  created_at: '2026-11-14T10:00:00Z',
  updated_at: '2026-11-14T10:00:00Z',
  started_at: '2026-11-14T10:00:00Z',
  cluster_id: 1,
  mode: 'streaming',
  ...extra,
});

const listData: SyncJobListData = {
  total: 2,
  items: [
    job(1, 'running', {live: {write_qps: 1234, write_total: 9000}}),
    job(2, 'failed'),
  ],
  status_counts: {failed: 1, running: 1},
};

const baseQuery: DashboardQuery = {
  tab: 'list',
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

const renderTab = (query: Partial<DashboardQuery> = {}, update = vi.fn()) => {
  render(
    <NextIntlClientProvider locale='zh' messages={zh}>
      <JobListTab
        query={{...baseQuery, ...query}}
        update={update}
        clusterNames={new Map([[1, 'prod']])}
      />
    </NextIntlClientProvider>,
  );
  return update;
};

describe('JobListTab', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    auth.getUserInfo.mockRejectedValue(new Error('unauthorized'));
    monitoring.listNotifiableUsers.mockResolvedValue({users: []});
    cluster.getCluster.mockResolvedValue({
      id: 1,
      name: 'qa',
      environment: 'test',
    });
    sync.getTask.mockResolvedValue({
      cluster_id: 1,
      status: 'published',
      current_version: 3,
    });
    sync.listJobs.mockResolvedValue(listData);
    sync.getJobSparklines.mockResolvedValue({
      source: 'none',
      range: '1h',
      metric: 'write',
      step_seconds: 15,
      items: {},
    });
    sync.cancelJob.mockResolvedValue(job(1, 'cancelling'));
  });

  it('requests the global list with server-side filters, excluding previews', async () => {
    renderTab({
      status: 'failed',
      mode: 'batch',
      q: 'orders',
      clusterId: 3,
      page: 2,
    });
    await screen.findByTestId('home-job-row-1');
    expect(sync.listJobs).toHaveBeenCalledWith({
      current: 2,
      size: 50,
      status_group: 'failed',
      mode: 'batch',
      cluster_id: 3,
      keyword: 'orders',
      sort: 'started_at',
      order: 'desc',
      with_counts: 1,
      with_live: 1,
    });
  });

  it.each(['prod', 'test', 'dev', 'unset'] as const)(
    'forwards environment=%s to the job list query',
    async (environment) => {
      renderTab({environment});
      await screen.findByTestId('home-job-row-1');
      expect(sync.listJobs.mock.calls[0][0]).toMatchObject({environment});
    },
  );

  it('omits environment when dashboard environment is all', async () => {
    renderTab({environment: 'all'});
    await screen.findByTestId('home-job-row-1');
    expect(sync.listJobs.mock.calls[0][0]).not.toHaveProperty('environment');
  });

  it('maps the header range onto the active-window list params', async () => {
    renderTab({listRange: '6h'});
    await screen.findByTestId('home-job-row-1');
    expect(sync.listJobs.mock.calls[0][0]).toMatchObject({range: '6h'});

    vi.clearAllMocks();
    sync.listJobs.mockResolvedValue(listData);
    renderTab({start: 1700000000000, end: 1700003600000});
    await screen.findByTestId('home-job-row-1');
    expect(sync.listJobs.mock.calls[0][0]).toMatchObject({
      start: 1700000000000,
      end: 1700003600000,
    });
    expect(sync.listJobs.mock.calls[0][0].range).toBeUndefined();
  });

  it.each(['', 'running'])(
    'falls back to start time for legacy CDC delay bookmarks with status "%s"',
    async (status) => {
      renderTab({status, sort: 'cdc_delay'});
      await screen.findByTestId('home-job-row-1');
      expect(sync.listJobs.mock.calls[0][0]).toMatchObject({
        status_group: status || undefined,
        sort: 'started_at',
        order: 'desc',
        with_live: 1,
      });
    },
  );

  it.each(['rate', 'read_rate', 'write_rate', 'read_total', 'write_total'])(
    'keeps %s sorting for all jobs',
    async (sort) => {
      renderTab({sort});
      await screen.findByTestId('home-job-row-1');
      expect(sync.listJobs.mock.calls[0][0].sort).toBe(sort);
    },
  );

  it('removes the saved search and resets paging as soon as the input is emptied', async () => {
    const update = renderTab({q: 'orders', page: 2});
    const field = await screen.findByTestId('home-job-search');
    fireEvent.change(field, {target: {value: ''}});
    expect(update).toHaveBeenCalledWith({q: undefined, page: 1});
  });

  it('searches by name without requiring Enter', async () => {
    const update = renderTab();
    fireEvent.change(await screen.findByTestId('home-job-search'), {
      target: {value: ' bank_7022 '},
    });
    await waitFor(() =>
      expect(update).toHaveBeenCalledWith({q: 'bank_7022', page: 1}),
    );
  });

  it('switches status through the pills and resets the page', async () => {
    const update = renderTab();
    await screen.findByTestId('home-job-row-1');
    fireEvent.click(screen.getByTestId('home-job-pill-failed'));
    expect(update).toHaveBeenCalledWith({status: 'failed', page: 1});
  });

  it('shows sparklines only when Prometheus answers, from one batched request', async () => {
    sync.getJobSparklines.mockResolvedValue({
      source: 'prometheus',
      range: '1h',
      metric: 'write',
      step_seconds: 15,
      items: {
        '1': [
          [1, 10],
          [2, 12],
        ],
      },
    });
    renderTab();
    expect(await screen.findByTestId('sparkline')).toBeTruthy();
    expect(sync.getJobSparklines).toHaveBeenCalledWith({ids: [1], range: '1h'});
    expect(
      within(screen.getByTestId('home-job-row-1')).getByText('- / 1.2K 行/秒'),
    ).toBeTruthy();
  });

  it('hides sparklines without Prometheus', async () => {
    renderTab();
    await screen.findByTestId('home-job-row-1');
    await waitFor(() => expect(sync.getJobSparklines).toHaveBeenCalled());
    expect(screen.queryByTestId('sparkline')).toBeNull();
  });

  it('bulk-stops only eligible jobs and reports the outcome in the page', async () => {
    renderTab();
    await screen.findByTestId('home-job-row-1');
    for (const id of [1, 2]) {
      fireEvent.click(
        within(screen.getByTestId(`home-job-row-${id}`)).getByRole('checkbox'),
      );
    }
    fireEvent.click(
      within(screen.getByTestId('home-job-bulk')).getByRole('button', {
        name: '停止',
      }),
    );
    const stopConfirm = await screen.findByRole('button', {name: '停止作业'});
    await waitFor(() => expect(stopConfirm).not.toBeDisabled());
    fireEvent.click(stopConfirm);
    await waitFor(() => expect(sync.cancelJob).toHaveBeenCalledTimes(1));
    expect(sync.cancelJob).toHaveBeenCalledWith(1, {
      stop_with_savepoint: false,
    });
    expect(
      await screen.findByText('完成 1 个，失败 0 个，跳过 0 个'),
    ).toBeTruthy();
  });

  it.each([undefined, '2.3.13', '3.0.0-SNAPSHOT'])(
    'only offers automatic recovery for version %s',
    async (engineVersion) => {
      sync.listJobs.mockResolvedValue({
        total: 1,
        items: [job(10, 'failed', {submit_spec: {engine_version: engineVersion}})],
      });
      renderTab();
      const row = await screen.findByTestId('home-job-row-10');
      fireEvent.click(within(row).getByRole('button', {name: '恢复'}));
      const dialog = await screen.findByTestId('home-job-action-confirm');
      expect(dialog).toHaveTextContent('自动恢复');
      expect(screen.queryByTestId('recover-mode-checkpoint')).toBeNull();
      expect(screen.queryByTestId('recover-mode-savepoint')).toBeNull();
      const confirmBtn = within(dialog).getByTestId(
        'job-recover-confirm-action',
      );
      await waitFor(() => expect(confirmBtn).not.toBeDisabled());
      fireEvent.click(confirmBtn);
      await waitFor(() =>
        expect(sync.recoverJob).toHaveBeenCalledWith(10, undefined),
      );
    },
  );

  it('merges the production destination warning and published version into the single confirm dialog', async () => {
    cluster.getCluster.mockResolvedValueOnce({
      id: 8,
      name: 'live-west',
      environment: 'Production',
    });
    sync.getTask.mockResolvedValueOnce({
      cluster_id: 8,
      status: 'published',
      current_version: 7,
    });
    renderTab();
    const row = await screen.findByTestId('home-job-row-2');
    fireEvent.click(within(row).getByRole('button', {name: '恢复'}));
    const dialog = await screen.findByTestId('home-job-action-confirm');
    const warning = await within(dialog).findByTestId('home-job-prod-warning');
    expect(warning.textContent).toMatch(/live-west.*生产.*v7/);
    expect(screen.getAllByRole('alertdialog')).toHaveLength(1);
    expect(cluster.getCluster).toHaveBeenCalledWith(8);
    expect(sync.recoverJob).not.toHaveBeenCalled();
    fireEvent.click(
      within(dialog).getByRole('button', {name: '重跑作业'}),
    );
    await waitFor(() =>
      expect(sync.recoverJob).toHaveBeenCalledWith(2, undefined),
    );
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
  });

  it('only offers Auto and Checkpoint for Kubernetes Application', async () => {
    sync.listJobs.mockResolvedValue({
      total: 1,
      items: [
        job(10, 'failed', {
          submit_spec: {
            engine_version: '3.0.0',
            execution_backend: 'kubernetes_application',
          },
        }),
      ],
    });
    renderTab();
    const row = await screen.findByTestId('home-job-row-10');
    fireEvent.click(within(row).getByRole('button', {name: '恢复'}));
    const dialog = await screen.findByTestId('home-job-action-confirm');
    expect(screen.queryByTestId('recover-mode-savepoint')).toBeNull();
    fireEvent.click(within(dialog).getByTestId('recover-mode-checkpoint'));
    const recoverBtn = within(dialog).getByTestId('job-recover-confirm-action');
    await waitFor(() => expect(recoverBtn).not.toBeDisabled());
    fireEvent.click(recoverBtn);
    await waitFor(() =>
      expect(sync.recoverJob).toHaveBeenCalledWith(10, {
        restore_mode: 'checkpoint',
      }),
    );
  });

  it('bulk-recovers selected statuses with the chosen restore mode', async () => {
    sync.listJobs.mockResolvedValue({
      total: 5,
      items: [
        job(10, 'savepoint_done', {submit_spec: {engine_version: 'v3.0.0'}}),
        job(11, 'failed'),
        job(12, 'failed', {source: 'external'}),
        job(13, 'canceled', {submit_spec: {engine_version: '2.3.13'}}),
        job(14, 'canceled', {
          submit_spec: {
            engine_version: '3.0.1',
            execution_backend: 'kubernetes_application',
          },
        }),
      ],
      status_counts: {failed: 2, finished: 1},
    });
    sync.recoverJob.mockResolvedValue(job(20, 'running'));
    renderTab();
    await screen.findByTestId('home-job-row-10');
    for (const id of [10, 11, 12, 13, 14]) {
      fireEvent.click(
        within(screen.getByTestId(`home-job-row-${id}`)).getByRole('checkbox'),
      );
    }
    fireEvent.click(
      within(screen.getByTestId('home-job-bulk')).getByRole('button', {
        name: '恢复',
      }),
    );
    const dialog = await screen.findByTestId('home-job-action-confirm');
    expect(within(dialog).getByText('失败 (1)')).toBeTruthy();
    fireEvent.click(screen.getByTestId('recover-status-failed'));
    expect(within(dialog).getByText('处理 3 个，跳过 2 个')).toBeTruthy();
    fireEvent.click(screen.getByTestId('recover-mode-savepoint'));
    fireEvent.click(screen.getByTestId('recover-status-savepoint_done'));
    expect(dialog).toHaveTextContent('处理 0 个，跳过 5 个');
    expect(
      within(dialog).getByTestId('job-recover-confirm-action'),
    ).toBeDisabled();
    fireEvent.click(screen.getByTestId('recover-status-savepoint_done'));
    expect(dialog).toHaveTextContent('处理 1 个，跳过 4 个');
    expect(dialog).toHaveTextContent('版本低于 3.0.0 或未知 1');
    expect(dialog).toHaveTextContent(
      'Kubernetes Application 不支持 Savepoint 1',
    );
    const recoverBtn = within(dialog).getByTestId('job-recover-confirm-action');
    await waitFor(() => expect(recoverBtn).not.toBeDisabled());
    fireEvent.click(recoverBtn);
    await waitFor(() => expect(sync.recoverJob).toHaveBeenCalledTimes(1));
    expect(sync.recoverJob).toHaveBeenCalledWith(10, {
      restore_mode: 'savepoint',
    });
  });

  it('allows single-row savepoint stop on running external streaming jobs', async () => {
    sync.listJobs.mockResolvedValue({
      total: 1,
      items: [job(31, 'running', {source: 'external', can_stop: true})],
      status_counts: {running: 1},
    });
    renderTab();
    const row = await screen.findByTestId('home-job-row-31');
    const trigger = within(row).getByRole('button', {name: '更多操作'});
    fireEvent.keyDown(trigger, {key: 'ArrowDown'});
    fireEvent.click(
      await screen.findByRole('menuitem', {name: 'Savepoint 停止'}),
    );
    const dialog = await screen.findByTestId('home-job-action-confirm');
    expect(within(dialog).queryByText('执行预览')).toBeNull();
    const confirmBtn = within(dialog).getByRole('button', {
      name: 'Savepoint 停止',
    }) as HTMLButtonElement;
    await waitFor(() => expect(confirmBtn.disabled).toBe(false));
    fireEvent.click(confirmBtn);
    await waitFor(() => expect(sync.cancelJob).toHaveBeenCalledTimes(1));
    expect(sync.cancelJob).toHaveBeenCalledWith(31, {
      stop_with_savepoint: true,
    });
  });

  it('bulk savepoint-stops only running jobs with checkpoint enabled', async () => {
    sync.listJobs.mockResolvedValue({
      total: 3,
      items: [
        job(21, 'running'),
        job(22, 'running', {
          mode: 'batch',
          submit_spec: {checkpoint_enabled: false},
        }),
        job(23, 'failed'),
      ],
      status_counts: {running: 2, failed: 1},
    });
    renderTab();
    await screen.findByTestId('home-job-row-21');
    for (const id of [21, 22, 23]) {
      fireEvent.click(
        within(screen.getByTestId(`home-job-row-${id}`)).getByRole('checkbox'),
      );
    }
    fireEvent.click(screen.getByTestId('home-job-bulk-savepoint-stop'));
    const dialog = await screen.findByTestId('home-job-action-confirm');
    expect(within(dialog).getByText('处理 1 个，跳过 2 个')).toBeTruthy();
    const confirmBtn = within(dialog).getByRole('button', {name: 'Savepoint 停止'});
    await waitFor(() => expect(confirmBtn).not.toBeDisabled());
    fireEvent.click(confirmBtn);
    await waitFor(() => expect(sync.cancelJob).toHaveBeenCalledTimes(1));
    expect(sync.cancelJob).toHaveBeenCalledWith(21, {
      stop_with_savepoint: true,
    });
  });

  it('hides the pager on a single page and pages server-side beyond 50 jobs', async () => {
    renderTab();
    await screen.findByTestId('home-job-row-1');
    expect(screen.getByText('共 2 条')).toBeTruthy();
    expect(screen.queryByTitle('下一页')).toBeNull();

    vi.clearAllMocks();
    sync.listJobs.mockResolvedValue({...listData, total: 120});
    sync.getJobSparklines.mockResolvedValue({
      source: 'none',
      range: '1h',
      metric: 'write',
      step_seconds: 15,
      items: {},
    });
    document.body.innerHTML = '';
    const update = renderTab({page: 2});
    await screen.findByTestId('home-job-row-1');
    expect(sync.listJobs.mock.calls[0][0]).toMatchObject({
      current: 2,
      size: 50,
    });
    expect(screen.getByText('共 120 条')).toBeTruthy();
    fireEvent.click(screen.getByTitle('下一页'));
    expect(update).toHaveBeenCalledWith({page: 3});
  });

  it('shows the average rate for finished jobs and the end time column', async () => {
    sync.listJobs.mockResolvedValue({
      total: 1,
      items: [
        job(3, 'success', {
          started_at: '2026-11-14T10:00:00Z',
          finished_at: '2026-11-14T10:10:00Z',
          updated_at: '2026-11-14T10:10:05Z',
          live: {read_total: 6000, write_total: 3000},
        }),
      ],
      status_counts: {finished: 1},
    });
    renderTab();
    const row = await screen.findByTestId('home-job-row-3');
    const rate = within(row).getByText('均 10 / 5 行/秒');
    expect(rate.getAttribute('title')).toContain('平均速率');
    expect(within(row).getByText('6K / 3K')).toBeTruthy();
    expect(within(row).getByText('耗时 10 分 00 秒')).toBeTruthy();
  });

  it('opens the full detail dialog on row click', async () => {
    renderTab();
    fireEvent.click(await screen.findByTestId('home-job-row-2'));
    expect(screen.getByTestId('detail-host').textContent).toBe('2');
  });

  it('offers retry when prod environment check fails', async () => {
    cluster.getCluster
      .mockRejectedValueOnce(new Error('network'))
      .mockResolvedValueOnce({
        id: 8,
        name: 'live-west',
        environment: 'prod',
      });
    sync.getTask.mockResolvedValue({
      cluster_id: 8,
      status: 'published',
      current_version: 5,
    });
    renderTab();
    const row = await screen.findByTestId('home-job-row-2');
    fireEvent.click(within(row).getByRole('button', {name: '恢复'}));
    const errorBox = await screen.findByTestId('home-job-prod-error');
    expect(errorBox).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('home-job-prod-retry'));
    const warning = await screen.findByTestId('home-job-prod-warning');
    expect(warning.textContent).toMatch(/live-west.*生产.*v5/);
  });

  it('changes page size on home job list, resets to page 1, and passes size to backend', async () => {
    const update = vi.fn();
    renderTab({page: 2, pageSize: 100}, update);
    await screen.findByTestId('home-job-row-1');
    expect(sync.listJobs).toHaveBeenCalledWith(
      expect.objectContaining({current: 2, size: 100}),
    );

    fireEvent.click(screen.getByTestId('pagination-page-size'));
    fireEvent.click(await screen.findByRole('option', {name: '20'}));
    expect(update).toHaveBeenCalledWith({pageSize: 20, page: 1});
  });
});
