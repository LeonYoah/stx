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
import {DataSyncStudio} from '../DataSyncStudio';

const {cancelJob, recoverJob, listJobs} = vi.hoisted(() => ({
  cancelJob: vi.fn(),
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
      cluster: {getClusters: async () => ({clusters: []})},
      monitoring: {listNotifiableUsers: async () => ({users: []})},
      sync: {
        getTree: async () => ({items: [task]}),
        getTask: async () => task,
        listVersions: async () => ({items: []}),
        listGlobalVariables: async () => ({items: []}),
        getJobSparklines: async () => null,
        getJob: async () => (await listJobs()).items[0],
        listJobs,
        cancelJob,
        recoverJob,
      },
    },
  };
});

async function renderStudio(status: 'running' | 'failed', locale: 'en' | 'zh') {
  const messages = locale === 'en' ? en : zh;
  const items = [26, 27].map((id) => ({
    id,
    task_id: 11,
    run_type: 'run',
    platform_job_id: String(id),
    status,
    submit_spec: {checkpoint_enabled: true, engine_version: '3.0.0'},
    created_by: 1,
    created_at: '2026-11-14T10:00:00Z',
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
  return {row: within(row), messages};
}

describe('studio job confirmation', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.stubGlobal('matchMedia', () => ({
      matches: false,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    }));
  });

  afterEach(() => vi.unstubAllGlobals());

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
