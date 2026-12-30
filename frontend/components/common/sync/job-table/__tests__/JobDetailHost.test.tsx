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
import {beforeAll, beforeEach, describe, expect, it, vi} from 'vitest';
import zh from '@/lib/i18n/locales/zh.json';
import type {SyncJobInstance, SyncJobLogsResult} from '@/lib/services/sync';
import {JobDetailHost} from '../JobDetailHost';

const getJob = vi.hoisted(() => vi.fn());
const getJobLogs = vi.hoisted(() => vi.fn());
const downloadJobLogs = vi.hoisted(() => vi.fn());
const getJobPlanDag = vi.hoisted(() => vi.fn());
const getJobK8sEvents = vi.hoisted(() => vi.fn());
const getJobCheckpoint = vi.hoisted(() => vi.fn());

vi.mock('next/navigation', () => ({
  useRouter: () => ({push: vi.fn(), replace: vi.fn()}),
}));

vi.mock('@/lib/services', () => ({
  default: {
    sync: {
      getJob,
      getJobLogs,
      downloadJobLogs,
      getJobPlanDag,
      getJobK8sEvents,
      getJobCheckpoint,
    },
    cluster: {
      getRuntimeStorageSafe: vi.fn(),
      listRuntimeStorageSafe: vi.fn(),
    },
  },
}));

vi.mock('../../job-detail/JobTopology', () => ({
  default: () => <div data-testid='job-topology-stub' />,
}));

vi.mock('../../JobEventTimelineDialog', () => ({
  JobEventTimelineContent: () => <div data-testid='job-events-stub' />,
}));

vi.mock('../../ConnectorMissingHint', () => ({
  ConnectorMissingHint: () => null,
}));

vi.mock('../../JobOutcomeHints', () => ({
  JobOutcomeHints: () => null,
}));

vi.mock('../../StudioDialogs', () => ({
  JobScriptDialogContent: () => <div data-testid='job-script-stub' />,
}));

vi.mock('../../job-detail/JobMetricsPanel', () => ({
  JobMetricsPanel: () => <div data-testid='job-metrics-stub' />,
}));

vi.mock('@/components/common/cluster/SeaTunnelObserveMenu', () => ({
  SeaTunnelObserveMenu: () => null,
}));

const fullJob = {
  id: 88,
  task_id: 9,
  task_version: 2,
  run_type: 'run',
  source: 'stx',
  platform_job_id: 'plat-88',
  engine_job_id: 'eng-88',
  status: 'running',
  submit_spec: {
    cluster_id: 18,
    execution_mode: 'cluster',
    execution_backend: 'kubernetes_application',
    application_id: 'stx-app-88',
  },
  result_preview: {
    job_dag: {vertices: [{id: 'v1'}]},
  },
  error_message: '',
  created_by: 1,
  created_at: '2026-11-29T00:00:00Z',
  updated_at: '2026-11-29T00:00:00Z',
  started_at: '2026-11-29T00:00:00Z',
} as unknown as SyncJobInstance;

const sampleLogs = (
  overrides: Partial<SyncJobLogsResult> = {},
): SyncJobLogsResult => ({
  mode: 'application',
  source: 'k8s-pod',
  logs: '2026-11-29 10:00:00 INFO master started\n2026-11-29 10:00:01 INFO running pipeline',
  next_offset: '100',
  has_more: true,
  tail_lines: 2000,
  role: 'master',
  pod: 'stx-app-88-master-0',
  pods: [
    {name: 'stx-app-88-master-0', role: 'master', phase: 'Running', ready: true},
    {name: 'stx-app-88-worker-0', role: 'worker', phase: 'Running', ready: true},
    {name: 'stx-app-88-worker-1', role: 'worker', phase: 'Running', ready: true},
  ],
  updated_at: '2026-11-29T10:00:02Z',
  ...overrides,
});

beforeAll(() => {
  window.matchMedia = vi.fn().mockReturnValue({
    matches: false,
    media: '',
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
  }) as never;
});

beforeEach(() => {
  vi.clearAllMocks();
  getJob.mockResolvedValue(fullJob);
  getJobLogs.mockResolvedValue(sampleLogs());
  downloadJobLogs.mockResolvedValue('stx-job-88-master.log');
  getJobPlanDag.mockResolvedValue({available: false, reason: '', warnings: []});
  getJobK8sEvents.mockResolvedValue([]);
});

describe('JobDetailHost logs experience', () => {
  it('switches external run details and logs together', async () => {
    const external = {
      ...fullJob,
      task_id: 0,
      source: 'external' as const,
      submit_spec: {},
      external_runs: [
        {id: 88, status: 'running' as const},
        {id: 41, status: 'ended_unknown' as const},
      ],
    };
    getJob.mockImplementation(async (id: number) => ({
      ...external,
      id,
      status: id === 41 ? 'ended_unknown' : 'running',
    }));
    render(
      <NextIntlClientProvider locale='zh' messages={zh} timeZone='Asia/Shanghai'>
        <JobDetailHost
          job={external}
          open
          onOpenChange={vi.fn()}
          tab='logs'
          onTabChange={vi.fn()}
          actor={{isAdmin: true, isOwner: false, canRun: false, disableRecover: false}}
          onAction={vi.fn()}
          monacoTheme='vs-dark'
        />
      </NextIntlClientProvider>,
    );
    const label = zh.workbenchStudio.jobDetail.runHistory;
    fireEvent.click(await screen.findByLabelText(label));
    fireEvent.click(await screen.findByRole('option', {name: /#41/}));
    await waitFor(() => expect(screen.getByLabelText(label)).toHaveTextContent('#41'));
    await waitFor(() => expect(getJobLogs.mock.calls.at(-1)?.[0]).toBe(41));
    expect(screen.getByText(zh.workbenchStudio.jobDetail.endedUnknown)).toBeTruthy();
  });

  it('shows expand, load-earlier, role switch, and opens VirtualizedLogViewer with download & keyword search', async () => {
    render(
      <NextIntlClientProvider locale='zh' messages={zh} timeZone='Asia/Shanghai'>
        <JobDetailHost
          job={fullJob}
          open
          onOpenChange={vi.fn()}
          tab='logs'
          onTabChange={vi.fn()}
          actor={{
            isAdmin: true,
            isOwner: true,
            canRun: true,
            currentUserId: 1,
            disableRecover: false,
          }}
          onAction={vi.fn()}
          monacoTheme='vs-dark'
        />
      </NextIntlClientProvider>,
    );

    await waitFor(() =>
      expect(screen.getByText('2026-11-29 10:00:00 INFO master started')).toBeTruthy(),
    );

    expect(screen.getByTestId('console-logs-focus-hint')).toHaveTextContent(
      zh.workbenchStudio.logFocusHint,
    );
    expect(screen.getByTestId('console-logs-load-earlier-btn')).toBeTruthy();

    fireEvent.click(screen.getByTestId('console-logs-expand-btn'));

    const expandedDialog = await screen.findByTestId(
      'sync-job-logs-expanded-dialog',
    );
    expect(
      within(expandedDialog).getByTestId('virtualized-log-scroll'),
    ).toBeTruthy();

    await waitFor(() =>
      expect(getJobLogs).toHaveBeenCalledWith(
        88,
        expect.objectContaining({
          limit_bytes: 256 * 1024,
          tail_lines: 2000,
          role: 'master',
        }),
      ),
    );

    fireEvent.click(
      within(expandedDialog).getByRole('button', {
        name: zh.workbenchStudio.appLogRoleWorker,
      }),
    );

    await waitFor(() =>
      expect(getJobLogs).toHaveBeenCalledWith(
        88,
        expect.objectContaining({role: 'worker'}),
      ),
    );

    expect(
      within(expandedDialog).getByLabelText(zh.workbenchStudio.appLogPodSelect),
    ).toBeTruthy();

    const searchInput = within(expandedDialog).getByTestId(
      'expanded-logs-keyword-search',
    );
    fireEvent.change(searchInput, {target: {value: 'pipeline'}});

    await waitFor(() =>
      expect(getJobLogs).toHaveBeenCalledWith(
        88,
        expect.objectContaining({keyword: 'pipeline', role: 'worker'}),
      ),
    );

    fireEvent.click(
      within(expandedDialog).getByTestId('expanded-logs-load-earlier-btn'),
    );
    await waitFor(() =>
      expect(getJobLogs).toHaveBeenCalledWith(
        88,
        expect.objectContaining({
          tail_lines: 5000,
          limit_bytes: 2 * 1024 * 1024,
          offset: undefined,
        }),
      ),
    );

    fireEvent.click(
      within(expandedDialog).getByTestId('expanded-logs-download-btn'),
    );
    await waitFor(() =>
      expect(downloadJobLogs).toHaveBeenCalledWith(88, {role: 'worker'}),
    );
  });
});
