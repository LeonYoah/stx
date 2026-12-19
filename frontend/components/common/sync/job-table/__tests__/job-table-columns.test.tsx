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

import {fireEvent, render, screen, within} from '@testing-library/react';
import {NextIntlClientProvider} from 'next-intl';
import {describe, expect, it, vi} from 'vitest';
import zh from '@/lib/i18n/locales/zh.json';
import type {SyncJobInstance} from '@/lib/services/sync';
import {JobTable} from '../JobTable';
import {DEFAULT_JOB_LIST_QUERY, type JobListQuery} from '../types';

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

vi.mock('next/link', () => ({
  default: ({href, children}: {href: string; children: React.ReactNode}) => (
    <a href={href}>{children}</a>
  ),
}));
vi.mock('@/components/charts/sparkline', () => ({
  Sparkline: () => <span data-testid='sparkline' />,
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

const renderTable = (
  items: SyncJobInstance[],
  props: {
    preset?: 'global' | 'task';
    query?: Partial<JobListQuery>;
    updatedAt?: number | null;
    onQueryChange?: (patch: Partial<JobListQuery>) => void;
    selection?: {ids: Set<number>; onChange: (ids: Set<number>) => void};
  } = {},
) => {
  const onQueryChange = props.onQueryChange ?? vi.fn();
  render(
    <NextIntlClientProvider locale='zh' messages={zh}>
      <JobTable
        preset={props.preset ?? 'global'}
        data={{
          items,
          total: items.length,
          loading: false,
          refreshing: false,
          error: null,
          updatedAt: props.updatedAt ?? null,
        }}
        query={{...DEFAULT_JOB_LIST_QUERY, ...props.query}}
        onQueryChange={onQueryChange}
        pageSize={50}
        clusterNames={new Map([[1, 'prod']])}
        actor={{
          isAdmin: true,
          isOwner: false,
          canRun: true,
          disableRecover: false,
        }}
        selection={props.selection}
        onRowActivate={vi.fn()}
        onOpenDetail={vi.fn()}
        onAction={vi.fn()}
        testIdPrefix='job'
      />
    </NextIntlClientProvider>,
  );
  return onQueryChange;
};

describe('JobTable column registry', () => {
  it('global preset shows the cluster column; the task preset hides it', () => {
    const items = [job(1, 'running', {live: {write_qps: 5}})];
    const {unmount} = render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <JobTable
          preset='global'
          data={{
            items,
            total: 1,
            loading: false,
            refreshing: false,
            error: null,
            updatedAt: null,
          }}
          query={DEFAULT_JOB_LIST_QUERY}
          onQueryChange={vi.fn()}
          pageSize={50}
          clusterNames={new Map([[1, 'prod']])}
          actor={{
            isAdmin: true,
            isOwner: false,
            canRun: true,
            disableRecover: false,
          }}
          onRowActivate={vi.fn()}
          onOpenDetail={vi.fn()}
          onAction={vi.fn()}
          testIdPrefix='job'
        />
      </NextIntlClientProvider>,
    );
    expect(screen.getByText('集群')).toBeTruthy();
    expect(
      within(screen.getByTestId('job-row-1')).getByText('prod'),
    ).toBeTruthy();
    unmount();

    renderTable(items, {preset: 'task'});
    expect(screen.queryByText('集群')).toBeNull();
    expect(screen.getByRole('button', {name: '按 读取条数 排序'})).toBeTruthy();
  });

  it('task preset shows the CDC column only when some row reports a delay', () => {
    renderTable([job(1, 'running', {live: {write_qps: 5}})], {preset: 'task'});
    expect(screen.queryByText('CDC 延迟')).toBeNull();
    renderTable([job(1, 'running', {live: {cdc_delay_seconds: 2}})], {
      preset: 'task',
    });
    expect(screen.getByText('CDC 延迟')).toBeTruthy();
  });

  it('shows the checkbox column only when the host passes a selection', () => {
    renderTable([job(1, 'running')]);
    expect(screen.queryAllByRole('checkbox')).toHaveLength(0);
    renderTable([job(1, 'running')], {
      selection: {ids: new Set(), onChange: vi.fn()},
    });
    expect(screen.getAllByRole('checkbox').length).toBeGreaterThan(0);
  });

  it('select-all merges the page into the selection instead of replacing it', () => {
    const onChange = vi.fn();
    renderTable([job(1, 'running'), job(2, 'running')], {
      selection: {ids: new Set([999]), onChange},
    });
    const header = screen.getByRole('checkbox', {name: '全选本页'});
    expect(header).toHaveAttribute('aria-checked', 'false');
    fireEvent.click(header);
    expect(onChange).toHaveBeenCalledWith(new Set([999, 1, 2]));
  });

  it('shows indeterminate when only part of the page is selected', () => {
    renderTable([job(1, 'running'), job(2, 'running')], {
      selection: {ids: new Set([1]), onChange: vi.fn()},
    });
    expect(screen.getByRole('checkbox', {name: '全选本页'})).toHaveAttribute(
      'aria-checked',
      'mixed',
    );
  });

  it('deselect-all clears only the current page and keeps off-page picks', () => {
    const onChange = vi.fn();
    renderTable([job(1, 'running'), job(2, 'running')], {
      selection: {ids: new Set([1, 2, 999]), onChange},
    });
    const header = screen.getByRole('checkbox', {name: '全选本页'});
    expect(header).toHaveAttribute('aria-checked', 'true');
    fireEvent.click(header);
    expect(onChange).toHaveBeenCalledWith(new Set([999]));
  });

  it('renders live QPS for running jobs and the muted average for finished ones', () => {
    const items = [
      job(1, 'running', {live: {read_qps: 8, write_qps: 4}}),
      job(2, 'success', {
        started_at: '2026-11-14T10:00:00Z',
        finished_at: '2026-11-14T10:10:00Z',
        updated_at: '2026-11-14T10:10:05Z',
        live: {read_total: 6000, write_total: 3000},
      }),
    ];
    renderTable(items);
    expect(
      within(screen.getByTestId('job-row-1')).getByText('8 / 4 行/秒'),
    ).toBeTruthy();
    const avg = within(screen.getByTestId('job-row-2')).getByText(
      '均 10 / 5 行/秒',
    );
    expect(avg.getAttribute('title')).toContain('平均速率');
    expect(avg.className).toContain('text-muted-foreground');
  });

  it('shows the multi-table badge from live.table_count and opens the metrics tab on click', () => {
    const onOpenDetail = vi.fn();
    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <JobTable
          preset='global'
          data={{
            items: [
              job(1, 'running', {
                live: {write_qps: 5, table_count: 3, read_total: 10},
              }),
              job(2, 'running', {live: {write_qps: 5, table_count: 1}}),
            ],
            total: 2,
            loading: false,
            refreshing: false,
            error: null,
            updatedAt: null,
          }}
          query={DEFAULT_JOB_LIST_QUERY}
          onQueryChange={vi.fn()}
          pageSize={50}
          actor={{
            isAdmin: true,
            isOwner: false,
            canRun: true,
            disableRecover: false,
          }}
          onRowActivate={vi.fn()}
          onOpenDetail={onOpenDetail}
          onAction={vi.fn()}
          testIdPrefix='job'
        />
      </NextIntlClientProvider>,
    );
    const badge = screen.getByTestId('job-multi-table-1');
    expect(badge.textContent).toContain('3');
    expect(screen.queryByTestId('job-multi-table-2')).toBeNull();
    fireEvent.click(badge);
    expect(onOpenDetail).toHaveBeenCalledWith(
      expect.objectContaining({id: 1}),
      'metrics',
    );
  });

  it('colors CDC delay red at >=60s, amber above 0 and plain at 0', () => {
    renderTable([
      job(1, 'running', {live: {cdc_delay_seconds: 65}}),
      job(2, 'running', {live: {cdc_delay_seconds: 12.5}}),
      job(3, 'running', {live: {cdc_delay_seconds: 0}}),
    ]);
    expect(screen.getByTestId('job-cdc-1').className).toContain('text-red-600');
    expect(screen.getByTestId('job-cdc-2').className).toContain(
      'text-amber-600',
    );
    const zero = screen.getByTestId('job-cdc-3');
    expect(zero.className).not.toContain('text-red-600');
    expect(zero.className).not.toContain('text-amber-600');
  });

  it('shows the one-minute maximum on hover for a fresh CDC sample', async () => {
    renderTable([
      job(1, 'running', {
        live: {cdc_delay_seconds: 12.5},
        cdc_delay: {
          latest_ms: 12500,
          max_1m_ms: 18000,
          at: '2026-11-14T10:00:00Z',
          fresh: true,
        },
      }),
    ]);
    fireEvent.pointerMove(screen.getByTestId('job-cdc-1'), {
      pointerType: 'mouse',
    });
    expect(await screen.findByRole('tooltip')).toHaveTextContent('18.0s');
  });

  describe.each(['global', 'task'] as const)('%s metric sorting', (preset) => {
    it('shows CDC delay without a sort control for running jobs', () => {
      const onQueryChange = renderTable(
        [job(1, 'running', {live: {cdc_delay_seconds: 12.5}})],
        {preset, query: {statusGroup: 'running'}},
      );
      const header = screen.getByText(zh.jobTable.columns.cdc).closest('th')!;
      expect(within(header).queryByRole('button')).toBeNull();
      expect(header).not.toHaveAttribute('title');
      fireEvent.click(header);
      expect(onQueryChange).not.toHaveBeenCalled();
      expect(screen.getByTestId('job-cdc-1')).toHaveTextContent('12.5s');
    });

    it.each([
      ['读取速率', 'read_rate'],
      ['写入速率', 'write_rate'],
      ['读取条数', 'read_total'],
      ['写入条数', 'write_total'],
    ] as const)('toggles %s independently and resets paging', (label, sort) => {
      const onQueryChange = renderTable([job(1, 'running')], {
        preset,
        query: {statusGroup: 'running', sort, order: 'desc', page: 3},
      });
      const button = screen.getByRole('button', {name: `按 ${label} 排序`});
      expect(button.getAttribute('aria-pressed')).toBe('true');
      expect(button.closest('th')?.getAttribute('aria-sort')).toBe(
        'descending',
      );
      fireEvent.click(button);
      expect(onQueryChange).toHaveBeenCalledWith({sort, order: 'asc', page: 1});
      const other = screen.getByRole('button', {
        name: sort === 'write_total' ? '按 读取条数 排序' : '按 写入条数 排序',
      });
      expect(other.getAttribute('aria-pressed')).toBe('false');
      fireEvent.click(other);
      expect(onQueryChange).toHaveBeenLastCalledWith({
        sort: sort === 'write_total' ? 'read_total' : 'write_total',
        order: 'desc',
        page: 1,
      });
    });

    it('allows totals and average rates on finished jobs', () => {
      const onQueryChange = renderTable([job(1, 'success')], {
        preset,
        query: {statusGroup: 'finished'},
      });
      fireEvent.click(screen.getByRole('button', {name: '按 写入速率 排序'}));
      expect(onQueryChange).toHaveBeenCalledWith({
        sort: 'write_rate',
        order: 'desc',
        page: 1,
      });
      fireEvent.click(screen.getByRole('button', {name: '按 读取条数 排序'}));
      expect(onQueryChange).toHaveBeenCalledWith({
        sort: 'read_total',
        order: 'desc',
        page: 1,
      });
    });
  });

  it('treats the legacy rate sort as write rate', () => {
    const onQueryChange = renderTable([job(1, 'running')], {
      query: {statusGroup: 'running', sort: 'rate', order: 'desc', page: 3},
    });
    fireEvent.click(screen.getByRole('button', {name: '按 写入速率 排序'}));
    expect(onQueryChange).toHaveBeenCalledWith({
      sort: 'write_rate',
      order: 'asc',
      page: 1,
    });
  });

  it('falls back to descending when sorting a different column', () => {
    const onQueryChange = renderTable([job(1, 'running')], {
      query: {statusGroup: 'running', sort: 'rate', order: 'desc', page: 3},
    });
    fireEvent.click(screen.getByText('时间'));
    expect(onQueryChange).toHaveBeenCalledWith({
      sort: 'started_at',
      order: 'desc',
      page: 1,
    });
  });

  it('switches the sort direction on the sorted time column header', () => {
    const onQueryChange = renderTable([job(1, 'running')], {
      query: {sort: 'started_at', order: 'asc', page: 2},
    });
    const th = screen.getByText('时间').closest('th')!;
    expect(th.getAttribute('aria-sort')).toBe('ascending');
    fireEvent.click(screen.getByText('时间'));
    expect(onQueryChange).toHaveBeenCalledWith({
      sort: 'started_at',
      order: 'desc',
      page: 1,
    });
  });

  it('lights the time column for any of its dimensions and toggles that one', () => {
    const onQueryChange = renderTable([job(1, 'running')], {
      query: {sort: 'duration', order: 'asc', page: 2},
    });
    const th = screen.getByText('时间').closest('th')!;
    expect(th.getAttribute('aria-sort')).toBe('ascending');
    fireEvent.click(screen.getByText('时间'));
    expect(onQueryChange).toHaveBeenCalledWith({
      sort: 'duration',
      order: 'desc',
      page: 1,
    });
  });

  it('external jobs get the source badge, a mode placeholder, no task ref and no workbench link', async () => {
    renderTable([
      job(7, 'success', {
        source: 'external',
        run_type: 'external',
        task_id: 0,
        task_version: 0,
        mode: undefined,
      }),
      job(8, 'running'),
    ]);
    const ext = screen.getByTestId('job-row-7');
    expect(within(ext).getByText('外部')).toBeTruthy();
    expect(within(ext).queryByText('外部提交')).toBeNull();
    expect(within(ext).getByText('外部').parentElement!.textContent).toContain(
      '-',
    );
    const extSub = within(ext).getByText('#7 · e7');
    Object.defineProperty(extSub, 'scrollWidth', {
      configurable: true,
      value: 200,
    });
    Object.defineProperty(extSub, 'clientWidth', {
      configurable: true,
      value: 80,
    });
    fireEvent.focus(extSub);
    expect(screen.getByRole('tooltip').textContent).toBe('#7 · e7');
    fireEvent.blur(extSub);

    const stx = screen.getByTestId('job-row-8');
    expect(within(stx).getByText('STX')).toBeTruthy();
    expect(within(stx).getByText('手动')).toBeTruthy();
    const stxSub = within(stx).getByText('#8 · e8');
    fireEvent.focus(stxSub);
    expect(screen.getByRole('tooltip').textContent).toBe('任务 #18 · e8');
    fireEvent.blur(stxSub);

    const extTrigger = within(ext).getByRole('button', {name: '更多操作'});
    fireEvent.pointerDown(extTrigger);
    expect(
      await screen.findByRole('menuitem', {name: '复制作业 ID'}),
    ).toBeTruthy();
    expect(screen.queryByRole('menuitem', {name: '在工作台打开'})).toBeNull();
  });

  it('keeps the workbench link for STX jobs in the global preset', async () => {
    renderTable([job(8, 'running')]);
    const row = screen.getByTestId('job-row-8');
    const trigger = within(row).getByRole('button', {name: '更多操作'});
    fireEvent.pointerDown(trigger);
    await screen.findByRole('menu');
    expect(screen.getByText('在工作台打开')).toBeTruthy();
  });

  it('shows a snapshot tooltip trigger in TotalsCell only for terminal kubernetes_application rows', async () => {
    const onRowActivate = vi.fn();
    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <JobTable
          preset='global'
          data={{
            items: [
              job(31, 'success', {
                submit_spec: {
                  job_name: 'app-done-metrics',
                  execution_backend: 'kubernetes_application',
                },
                live: {read_total: 1200, write_total: 1180},
              }),
              job(32, 'failed', {
                submit_spec: {
                  job_name: 'app-failed-empty',
                  execution_backend: 'kubernetes_application',
                },
              }),
              job(33, 'running', {
                submit_spec: {
                  job_name: 'app-running',
                  execution_backend: 'kubernetes_application',
                },
                live: {read_total: 100, write_total: 100},
              }),
              job(34, 'success', {
                submit_spec: {job_name: 'session-done'},
                live: {read_total: 500, write_total: 500},
              }),
            ],
            total: 4,
            loading: false,
            refreshing: false,
            error: null,
            updatedAt: null,
          }}
          query={DEFAULT_JOB_LIST_QUERY}
          onQueryChange={vi.fn()}
          pageSize={50}
          actor={{
            isAdmin: true,
            isOwner: false,
            canRun: true,
            disableRecover: false,
          }}
          onRowActivate={onRowActivate}
          onOpenDetail={vi.fn()}
          onAction={vi.fn()}
          testIdPrefix='job'
        />
      </NextIntlClientProvider>,
    );

    const hintWithCounts = screen.getByTestId('job-k8s-app-snapshot-hint-31');
    expect(hintWithCounts).toBeTruthy();
    expect(screen.getByTestId('job-k8s-app-snapshot-hint-32')).toBeTruthy();
    expect(screen.queryByTestId('job-k8s-app-snapshot-hint-33')).toBeNull();
    expect(screen.queryByTestId('job-k8s-app-snapshot-hint-34')).toBeNull();

    fireEvent.click(hintWithCounts);
    expect(onRowActivate).not.toHaveBeenCalled();
    expect(
      await screen.findByText(zh.jobTable.k8sAppSnapshotHint),
    ).toBeInTheDocument();
  });

  it('shows v1 and K8s App without duplicate V1 suffix in RunModeCell and exposes protocol in Arc tooltip', async () => {
    renderTable([
      job(35, 'running', {
        task_version: 1,
        submit_spec: {
          job_name: 'app-v1-check',
          execution_backend: 'kubernetes_application',
          engine_version: '3.1.0',
          engine_api_mode: 'v1',
        },
      }),
    ]);

    const row = screen.getByTestId('job-row-35');
    expect(within(row).getByText('v1')).toBeInTheDocument();
    const channelEl = within(row).getByText('K8s App');
    expect(channelEl).toBeInTheDocument();
    expect(within(row).queryByText('K8s App · V1')).toBeNull();

    fireEvent.focus(channelEl);
    expect(await screen.findByRole('tooltip')).toHaveTextContent(
      'REST V1 · 5801',
    );
  });
});
