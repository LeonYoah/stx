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
import {afterEach, beforeEach, describe, expect, it, vi} from 'vitest';
import en from '@/lib/i18n/locales/en.json';
import zh from '@/lib/i18n/locales/zh.json';
import {toast} from '@/lib/toast';
import {DataSyncStudio} from '../DataSyncStudio';

const {
  cancelJob,
  forceStopJob,
  recoverJob,
  listJobs,
  getClusters,
  getCluster,
  getTask,
  submitTask,
} = vi.hoisted(() => ({
  getClusters: vi.fn(),
  getCluster: vi.fn(),
  getTask: vi.fn(),
  submitTask: vi.fn(),
  cancelJob: vi.fn(),
  forceStopJob: vi.fn(),
  recoverJob: vi.fn(),
  listJobs: vi.fn(),
}));

vi.mock('next/navigation', () => ({
  useRouter: () => ({}),
  usePathname: () => '/workbench',
  useSearchParams: () => new URLSearchParams('task=11'),
}));
vi.mock('@/hooks/use-auth', () => ({useAuth: () => ({user: {id: 1}})}));
vi.mock('@/components/common/monaco', () => ({
  useMonaco: () => null,
  MonacoEditor: () => null,
  MonacoDiffEditor: () => null,
}));
vi.mock('@/lib/services', () => {
  const task = {id: 11, node_type: 'file', name: 'Stream', content: 'env {}'};
  return {
    default: {
      cluster: {getClusters, getCluster},
      monitoring: {listNotifiableUsers: async () => ({users: []})},
      sync: {
        getTree: async () => ({items: [task]}),
        getTask,
        submitTask,
        listVersions: async () => ({items: []}),
        listGlobalVariables: async () => ({items: []}),
        getJobSparklines: async () => null,
        getJob: async () => (await listJobs()).items[0],
        listJobs,
        forceStopJob,
        cancelJob,
        recoverJob,
      },
    },
  };
});

async function renderStudio(
  status: 'running' | 'failed' | 'cancelling' | 'cancel_requested',
  locale: 'en' | 'zh',
  allowed = true,
) {
  const messages = locale === 'en' ? en : zh;
  const items = [26, 27].map((id) => ({
    id,
    task_id: 11,
    can_force_stop: allowed,
    cancel_overdue: status === 'cancelling',
    run_type: 'run',
    platform_job_id: String(id),
    status,
    submit_spec: {checkpoint_enabled: true, engine_version: '3.0.0'},
    created_by: 1,
    created_at: '2026-11-14T10:00:00Z',
    updated_at: '2026-11-14T10:00:00Z',
  }));
  listJobs.mockResolvedValue({items, total: items.length});
  cancelJob.mockResolvedValue(items[0]);
  recoverJob.mockResolvedValue(items[0]);
  render(
    <NextIntlClientProvider locale={locale} messages={messages} timeZone='UTC'>
      <DataSyncStudio />
    </NextIntlClientProvider>,
  );
  const row = await screen.findByTestId(
    'studio-job-row-26',
    {},
    {timeout: 5_000},
  );
  return {row: within(row), messages, items};
}

describe('studio job confirmation', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    getClusters.mockResolvedValue({clusters: []});
    getTask.mockResolvedValue({
      id: 11,
      node_type: 'file',
      name: 'Stream',
      content: 'env {}',
    });
    vi.stubGlobal('matchMedia', () => ({
      matches: false,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    }));
  });

  afterEach(() => vi.unstubAllGlobals());

  describe('workbench run', () => {
    const task = {
      id: 11,
      node_type: 'file',
      name: 'Stream',
      content: 'env {}',
      cluster_id: 55,
      status: 'published',
      current_version: 3,
    };
    const target = {id: 55, name: 'Warehouse', environment: 'test'};

    async function renderRun(content = task.content) {
      getTask.mockResolvedValue({...task, content});
      submitTask.mockResolvedValue({id: 28, task_id: 11, status: 'running'});
      await renderStudio('failed', 'en');
      const toolbar = screen.getByRole('group', {
        name: en.workbenchStudio.toolbarActions,
      });
      return toolbar.querySelector<HTMLButtonElement>(
        'button[data-key="run"]',
      )!;
    }

    it(
      'sends only explicitly selected parameters once and keeps them out of the draft',
      {timeout: 15000},
      async () => {
        getCluster.mockResolvedValue(target);
        const run = await renderRun(
          'env {region="{{REGION}}" date="{{yyyyMMdd}}"}',
        );
        fireEvent.click(
          screen.getByRole('button', {name: en.workbenchStudio.expandRightSidebar}),
        );
        fireEvent.click(screen.getByText(/Runtime Parameters/));
        expect(screen.queryByRole('checkbox', {name: 'yyyyMMdd'})).toBeNull();
        fireEvent.click(screen.getByRole('checkbox', {name: 'REGION'}));
        const field = document.querySelector<HTMLInputElement>(
          'input[type="password"][aria-label="REGION"]',
        )!;
        fireEvent.change(field, {target: {value: 'one-run'}});
        fireEvent.click(run);
        await waitFor(() => expect(submitTask).toHaveBeenCalledTimes(1));
        const payload = submitTask.mock.calls[0][1];
        expect(payload.variables).toEqual({REGION: 'one-run'});
        expect(JSON.stringify(payload.draft)).not.toContain('one-run');
        expect(
          screen.getByRole('checkbox', {name: 'REGION'}),
        ).not.toBeChecked();
      },
    );

    it.each([
      ['off page', [], 'prod'],
      ['stale page', [target], ' PrD '],
    ] as const)(
      'confirms the actual production cluster when %s',
      {timeout: 15_000},
      async (_, clusters, environment) => {
        getClusters.mockResolvedValue({clusters});
        getCluster.mockResolvedValue({...target, name: 'Live', environment});
        const run = await renderRun();
        fireEvent.click(run);
        const dialog = await screen.findByRole('alertdialog');
        expect(getCluster).toHaveBeenCalledWith(55);
        expect(dialog).toHaveTextContent('Live · Production · #11 · v3');
        const cancel = within(dialog).getByRole('button', {
          name: en.workbenchStudio.cancel,
        });
        await waitFor(() => expect(cancel).toHaveFocus());
        expect(submitTask).not.toHaveBeenCalled();
        fireEvent.click(cancel);
        await waitFor(() =>
          expect(screen.queryByRole('alertdialog')).toBeNull(),
        );
        expect(submitTask).not.toHaveBeenCalled();
        fireEvent.click(run);
        const next = await screen.findByRole('alertdialog');
        expect(submitTask).not.toHaveBeenCalled();
        fireEvent.click(
          within(next).getByRole('button', {
            name: en.workbenchStudio.production_run,
          }),
        );
        await waitFor(() => expect(submitTask).toHaveBeenCalledTimes(1));
        expect(submitTask).toHaveBeenCalledWith(11, {draft: undefined});
      },
    );

    it(
      'waits for the cluster check before submitting a non-production draft',
      {timeout: 15_000},
      async () => {
        let resolve!: (value: typeof target) => void;
        getCluster.mockReturnValue(
          new Promise<typeof target>((done) => {
            resolve = done;
          }),
        );
        const run = await renderRun();
        fireEvent.click(run);
        fireEvent.click(run);
        expect(getCluster).toHaveBeenCalledTimes(1);
        expect(submitTask).not.toHaveBeenCalled();
        resolve(target);
        await waitFor(() => expect(submitTask).toHaveBeenCalledTimes(1));
        expect(submitTask).toHaveBeenCalledWith(11, {
          draft: expect.objectContaining({cluster_id: 55}),
        });
        expect(screen.queryByRole('alertdialog')).toBeNull();
      },
    );

    it(
      'uses a cleared environment even with stale production config',
      {timeout: 15000},
      async () => {
        getCluster.mockResolvedValue({
          ...target,
          environment: '',
          config: {env: 'prod'},
        });
        fireEvent.click(await renderRun());
        await waitFor(() => expect(submitTask).toHaveBeenCalledTimes(1));
        expect(screen.queryByRole('alertdialog')).toBeNull();
      },
    );

    it.each([null, {...target, id: 56}, {...target, config_error: 'invalid'}])(
      'blocks an unverifiable cluster %j',
      {timeout: 15_000},
      async (result) => {
        const error = vi.spyOn(toast, 'error');
        try {
          if (result) {
            getCluster.mockResolvedValue(result);
          } else {
            getCluster.mockRejectedValue(new Error('offline'));
          }
          fireEvent.click(await renderRun());
          await waitFor(() =>
            expect(error).toHaveBeenCalledWith(
              en.workbenchStudio.targetCheckFailed,
            ),
          );
          expect(submitTask).not.toHaveBeenCalled();
        } finally {
          error.mockRestore();
        }
      },
    );
  });

  it.each(['cancelling', 'cancel_requested', 'running'] as const)(
    'requires confirmation and refreshes %s after a force stop',
    {timeout: 15000},
    async (status) => {
      const {items} = await renderStudio(status, 'zh');
      const active = within(await screen.findByTestId('studio-active-job'));
      expect(active.getByRole('button', {name: '强制停止'})).toBeEnabled();
      fireEvent.click(active.getByText('查看作业 #26'));
      const detail = within(await screen.findByTestId('sync-job-detail'));
      fireEvent.click(detail.getByRole('button', {name: '强制停止'}));
      const dialog = await screen.findByTestId('studio-job-force-stop-confirm');
      expect(dialog).toHaveTextContent(zh.jobTable.confirm.forceStopDesc);
      expect(forceStopJob).not.toHaveBeenCalled();
      const stopped = {
        ...items[0],
        status: 'canceled',
        cancel_overdue: false,
        updated_at: '2026-11-14T10:05:00Z',
      };
      forceStopJob.mockResolvedValue(stopped);
      listJobs.mockResolvedValue({items: [stopped], total: 1});
      fireEvent.click(
        within(dialog).getByRole('button', {
          name: zh.jobTable.confirm.forceStopConfirm,
        }),
      );
      await waitFor(() => expect(forceStopJob).toHaveBeenCalledWith(26));
      await waitFor(() =>
        expect(screen.queryByTestId('studio-active-job')).toBeNull(),
      );
      expect(detail.queryByText('强制停止')).toBeNull();
    },
  );
  it('keeps bundleImport out of the explorer header and groups import/export in the explorer menu', async () => {
    await renderStudio('failed', 'zh');
    expect(
      screen.queryByRole('button', {name: zh.workbenchStudio.bundleImport}),
    ).toBeNull();
    fireEvent.keyDown(
      screen.getByRole('button', {name: zh.workbenchStudio.explorerActions}),
      {key: 'ArrowDown'},
    );
    const items = await screen.findAllByRole('menuitem');
    const labels = items.map((item) => item.textContent?.trim());
    expect(labels.slice(-2)).toEqual([
      zh.workbenchStudio.bundleImport,
      zh.workbenchStudio.bundleExport,
    ]);
  });

  it('hides force stop if the server denies permission', async () => {
    await renderStudio('cancelling', 'zh', false);
    const active = within(await screen.findByTestId('studio-active-job'));
    expect(active.queryByText('强制停止')).toBeNull();
    fireEvent.click(active.getByText('查看作业 #26'));
    expect(
      within(await screen.findByTestId('sync-job-detail')).queryByText(
        '强制停止',
      ),
    ).toBeNull();
  });
  it('reveals a verified active job after a submission conflict', async () => {
    const {items} = await renderStudio('failed', 'zh');
    submitTask.mockRejectedValueOnce(
      Object.assign(
        new Error(
          'sync: task already has an active job: job #26 (cancelling) is still active',
        ),
        {status: 409},
      ),
    );
    listJobs.mockResolvedValue({
      items: [{...items[0], status: 'cancelling'}],
      total: 1,
    });
    const toolbar = within(
      screen.getByRole('group', {name: zh.workbenchStudio.toolbarActions}),
    );
    fireEvent.click(
      toolbar.getByRole('button', {name: zh.workbenchStudio.run}),
    );
    const active = within(await screen.findByTestId('studio-active-job'));
    expect(submitTask).toHaveBeenCalledOnce();
    expect(active.getByText('查看作业 #26')).toBeVisible();
    fireEvent.click(active.getByText('强制停止'));
    const confirm = await screen.findByTestId('studio-job-force-stop-confirm');
    await waitFor(() => expect(confirm).toBeVisible());
    expect(forceStopJob).not.toHaveBeenCalled();
  });

  it.each([
    ['row', 'stop', 'zh'],
    ['row', 'savepointStop', 'zh'],
    ['row', 'recover', 'zh'],
    ['drawer', 'stop', 'zh'],
    ['drawer', 'savepointStop', 'zh'],
    ['drawer', 'recover', 'zh'],
    ['toolbar', 'stop', 'en'],
    ['toolbar', 'savepointStop', 'en'],
    ['toolbar', 'recover', 'en'],
    ['bulk', 'stop', 'zh'],
    ['bulk', 'savepointStop', 'zh'],
    ['bulk', 'recover', 'zh'],
    ['bulk', 'stop', 'en'],
    ['bulk', 'savepointStop', 'en'],
    ['bulk', 'recover', 'en'],
  ] as const)(
    'confirms %s %s in %s before calling the service',
    {timeout: 15_000},
    async (entry, action, locale) => {
      const {row, messages} = await renderStudio(
        action === 'recover' ? 'failed' : 'running',
        locale,
      );
      const {jobTable, workbenchStudio} = messages;
      const bulk = entry === 'bulk';
      let controls = row;
      if (bulk) {
        fireEvent.click(
          screen.getByRole('checkbox', {name: jobTable.selectAll}),
        );
        controls = within(await screen.findByTestId('studio-job-bulk'));
      } else if (entry === 'drawer') {
        fireEvent.click(row.getByRole('button', {name: jobTable.detail}));
        controls = within(await screen.findByTestId('sync-job-detail'));
      } else if (entry === 'toolbar') {
        controls = within(
          screen.getByRole('group', {name: workbenchStudio.toolbarActions}),
        );
      }
      const openConfirmation = async () => {
        if (
          (entry === 'toolbar' && action !== 'stop') ||
          (entry === 'row' && action === 'savepointStop')
        ) {
          const labels = entry === 'toolbar' ? workbenchStudio : jobTable;
          fireEvent.keyDown(
            controls.getByRole('button', {name: labels.moreActions}),
            {key: 'ArrowDown'},
          );
          fireEvent.click(
            await screen.findByRole('menuitem', {
              name:
                action === 'recover'
                  ? workbenchStudio.savepointRecover
                  : labels.savepointStop,
            }),
          );
        } else {
          fireEvent.click(
            controls.getByRole('button', {name: jobTable[action]}),
          );
        }
        return screen.findByTestId('studio-job-action-confirm');
      };
      const dialog = await openConfirmation();
      expect(dialog).toHaveAttribute('role', 'alertdialog');
      const recovery = jobTable.recoverDialog;
      const title =
        action === 'recover'
          ? bulk
            ? recovery.title.replace('{count}', '2')
            : recovery.singleTitle.replace('{id}', '26')
          : bulk
            ? jobTable.confirm[`${action}Title`].replace('{count}', '2')
            : workbenchStudio.jobConfirm[`${action}Title`].replace(
                '{id}',
                '26',
              );
      expect(dialog).toHaveAccessibleName(title);
      if (action === 'recover') {
        expect(dialog).toHaveTextContent(recovery.autoDescription);
        if (entry === 'toolbar') {
          expect(dialog).toHaveTextContent(recovery.useDraft);
        }
        fireEvent.click(within(dialog).getByTestId('recover-mode-savepoint'));
      } else {
        expect(dialog).toHaveTextContent(
          workbenchStudio.jobConfirm[`${action}Desc`],
        );
      }
      expect(cancelJob).not.toHaveBeenCalled();
      expect(recoverJob).not.toHaveBeenCalled();
      fireEvent.click(
        within(dialog).getByRole('button', {name: jobTable.confirm.cancel}),
      );
      await waitFor(() => expect(dialog).not.toBeInTheDocument());
      expect(cancelJob).not.toHaveBeenCalled();
      expect(recoverJob).not.toHaveBeenCalled();
      const reopened = await openConfirmation();
      const mode =
        entry === 'drawer' || (bulk && locale === 'en')
          ? 'savepoint'
          : 'checkpoint';
      if (action === 'recover') {
        expect(
          within(reopened).getByTestId('recover-mode-auto'),
        ).toHaveAttribute('aria-pressed', 'true');
        fireEvent.click(within(reopened).getByTestId(`recover-mode-${mode}`));
      }
      fireEvent.click(
        within(reopened).getByRole('button', {
          name:
            action === 'recover'
              ? recovery.confirm
              : (bulk ? jobTable.confirm : workbenchStudio.jobConfirm)[
                  `${action}Confirm`
                ],
        }),
      );
      const service = action === 'recover' ? recoverJob : cancelJob;
      expect(
        action === 'recover' ? cancelJob : recoverJob,
      ).not.toHaveBeenCalled();
      await waitFor(() => expect(service).toHaveBeenCalledTimes(bulk ? 2 : 1));
      expect(service.mock.calls.map(([id]) => id)).toEqual(
        bulk ? [26, 27] : [26],
      );
      if (action !== 'recover') {
        expect(cancelJob).toHaveBeenCalledWith(26, {
          stop_with_savepoint: action === 'savepointStop',
        });
      } else {
        expect(recoverJob).toHaveBeenCalledWith(26, {
          restore_mode: mode,
          ...(entry === 'toolbar' && {
            draft: expect.objectContaining({content: 'env {}'}),
          }),
        });
        if (bulk) {
          expect(recoverJob).toHaveBeenCalledWith(27, {restore_mode: mode});
        }
      }
    },
  );
});
