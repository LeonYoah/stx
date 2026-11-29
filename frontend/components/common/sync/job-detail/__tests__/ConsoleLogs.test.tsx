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
import {beforeAll, beforeEach, describe, expect, it, vi} from 'vitest';
import zh from '@/lib/i18n/locales/zh.json';
import type {SyncJobInstance, SyncJobLogsResult} from '@/lib/services/sync';
import {ConsolePanel, type ConsolePanelProps} from '../../ConsolePanel';

const downloadJobLogs = vi.hoisted(() => vi.fn());
vi.mock('@/lib/services', () => ({
  default: {
    sync: {
      downloadJobLogs,
    },
  },
}));

const job = {
  id: 32,
  task_id: 16,
  task_version: 1,
  run_type: 'run',
  platform_job_id: '1',
  engine_job_id: '1',
  status: 'running',
  submit_spec: {cluster_id: 1},
  result_preview: {},
  error_message: '',
  created_by: 1,
  created_at: '',
} as unknown as SyncJobInstance;

const k8sAppJob = {
  ...job,
  id: 33,
  submit_spec: {
    cluster_id: 18,
    execution_mode: 'cluster',
    execution_backend: 'kubernetes_application',
    application_id: 'w3-cdc-app-7b1e36a45466',
  },
} as unknown as SyncJobInstance;

function renderLogs(
  logsResult: SyncJobLogsResult | null,
  loading: boolean,
  targetJob: SyncJobInstance = job,
  onOpenK8sEvents?: () => void,
  extraProps: Partial<ConsolePanelProps> = {},
) {
  render(
    <NextIntlClientProvider locale='zh' messages={zh} timeZone='Asia/Shanghai'>
      <ConsolePanel
        job={targetJob}
        logsResult={logsResult}
        loading={loading}
        filterMode='all'
        onFilterChange={vi.fn()}
        onOpenK8sEvents={onOpenK8sEvents}
        onExpand={vi.fn()}
        {...extraProps}
      />
    </NextIntlClientProvider>,
  );
}

beforeAll(() => {
  window.matchMedia = vi.fn().mockReturnValue({
    matches: true,
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
  }) as never;
});

beforeEach(() => {
  downloadJobLogs.mockReset();
  downloadJobLogs.mockResolvedValue('stx-job-33-master.log');
});

describe('ConsolePanel logs', () => {
  it('shows a skeleton, not the empty-state guide, before the first result', () => {
    renderLogs(null, true);
    expect(screen.getByTestId('sync-job-logs-skeleton')).toBeTruthy();
    expect(screen.queryByText(zh.workbenchStudio.noLogsTitle)).toBeNull();
  });

  it('shows the bare-metal empty-state guide only for non-k8s-pod empty results', () => {
    renderLogs(
      {
        mode: 'cluster',
        source: 'agent-file',
        logs: '',
        updated_at: '2026-10-28T04:00:00Z',
      },
      false,
    );
    expect(screen.getByText(zh.workbenchStudio.noLogsTitle)).toBeTruthy();
  });

  it('shows the k8s-pod empty guide without bare-metal mixed-log hints when logs_not_ready', () => {
    const onOpenK8sEvents = vi.fn();
    renderLogs(
      {
        mode: 'application',
        source: 'k8s-pod',
        logs: '',
        empty_reason: 'logs_not_ready',
        updated_at: '2026-11-28T11:32:57Z',
      },
      false,
      k8sAppJob,
      onOpenK8sEvents,
    );
    expect(screen.getByTestId('k8s-pod-logs-empty-banner')).toBeTruthy();
    expect(screen.getByText(zh.workbenchStudio.k8sPodLogsEmptyTitle)).toBeTruthy();
    expect(screen.getByText(zh.workbenchStudio.k8sPodLogsEmptyHint)).toBeTruthy();
    expect(screen.queryByText(zh.workbenchStudio.noLogsTitle)).toBeNull();
    expect(screen.queryByText(zh.workbenchStudio.noLogsGuideHint)).toBeNull();
    expect(screen.queryByText(zh.workbenchStudio.mixedLogModeTitle)).toBeNull();
    expect(
      screen.queryByText(zh.workbenchStudio.switchLogModeInCluster),
    ).toBeNull();

    fireEvent.click(
      screen.getByRole('button', {name: zh.workbenchStudio.switchToK8sEvents}),
    );
    expect(onOpenK8sEvents).toHaveBeenCalledTimes(1);
  });

  it('keeps k8s-pod empty guidance for cleaned-up pods even if mixed_log_mode fields were unset or absent', () => {
    renderLogs(
      {
        mode: 'cluster',
        source: 'k8s-pod',
        logs: '',
        updated_at: '2026-11-28T11:32:57Z',
      },
      false,
    );
    expect(screen.getByText(zh.workbenchStudio.k8sPodLogsEmptyHint)).toBeTruthy();
    expect(screen.queryByText(zh.workbenchStudio.noLogsGuideHint)).toBeNull();
    expect(screen.queryByText(zh.workbenchStudio.mixedLogModeTitle)).toBeNull();
  });

  it('keeps rendered lines while a refresh is in flight', () => {
    renderLogs(
      {
        mode: 'cluster',
        source: 'agent-file',
        logs: '2026-10-28 INFO started',
        updated_at: '2026-10-28T04:00:00Z',
      },
      true,
    );
    expect(screen.getByText('2026-10-28 INFO started')).toBeTruthy();
    expect(screen.queryByTestId('sync-job-logs-skeleton')).toBeNull();
  });

  it('falls back to archived final_logs_snapshot when live pod logs return empty', () => {
    const jobWithSnapshot = {
      ...k8sAppJob,
      status: 'success',
      result_preview: {
        final_logs_snapshot: {
          captured_at: '2026-11-28T12:00:00Z',
          master:
            '2026-11-28 INFO archived master tail line 1\n2026-11-28 WARN archived warning',
        },
      },
    } as unknown as SyncJobInstance;

    renderLogs(
      {
        mode: 'application',
        source: 'k8s-pod',
        logs: '',
        empty_reason: 'logs_not_ready',
        updated_at: '',
      },
      false,
      jobWithSnapshot,
    );

    expect(screen.getByTestId('sync-job-logs-archived-badge')).toHaveTextContent(
      zh.workbenchStudio.archivedSnapshotBadge,
    );
    expect(
      screen.getByText('2026-11-28 INFO archived master tail line 1'),
    ).toBeTruthy();
  });

  it('renders logFocusHint only when onExpand is provided', () => {
    renderLogs(
      {
        mode: 'application',
        source: 'k8s-pod',
        logs: '2026-11-28 INFO line 1',
        updated_at: '2026-11-28T12:00:00Z',
      },
      false,
      k8sAppJob,
      undefined,
      {onExpand: undefined},
    );
    expect(screen.queryByText(zh.workbenchStudio.logFocusHint)).toBeNull();
    expect(screen.queryByTestId('console-logs-expand-btn')).toBeNull();

    renderLogs(
      {
        mode: 'application',
        source: 'k8s-pod',
        logs: '2026-11-28 INFO line 2',
        updated_at: '2026-11-28T12:00:00Z',
      },
      false,
      k8sAppJob,
    );
    expect(screen.getByText(zh.workbenchStudio.logFocusHint)).toBeTruthy();
    expect(screen.getByTestId('console-logs-expand-btn')).toBeTruthy();
  });

  it('renders tail window and load-earlier-logs button when hasMoreLogs is true', () => {
    const onLoadEarlier = vi.fn();
    renderLogs(
      {
        mode: 'application',
        source: 'k8s-pod',
        logs: '2026-11-28 INFO line 1',
        has_more: true,
        tail_lines: 2000,
        updated_at: '2026-11-28T12:00:00Z',
      },
      false,
      k8sAppJob,
      undefined,
      {
        tailLines: 2000,
        hasMoreLogs: true,
        onLoadEarlier,
      },
    );

    expect(screen.getByTestId('console-logs-tail-window')).toHaveTextContent(
      '最近 2000 行',
    );
    const loadEarlierBtn = screen.getByTestId('console-logs-load-earlier-btn');
    fireEvent.click(loadEarlierBtn);
    expect(onLoadEarlier).toHaveBeenCalledTimes(1);
  });

  it('triggers downloadJobLogs with active role and pod when download button is clicked', async () => {
    renderLogs(
      {
        mode: 'application',
        source: 'k8s-pod',
        logs: '2026-11-28 INFO worker line',
        updated_at: '2026-11-28T12:00:00Z',
      },
      false,
      k8sAppJob,
      undefined,
      {
        logRole: 'worker',
        logPod: 'app-worker-1',
      },
    );

    const downloadBtn = screen.getByTestId('console-logs-download-btn');
    expect(downloadBtn.getAttribute('aria-label')).toBe(
      zh.workbenchStudio.downloadFullLogs,
    );
    expect(downloadBtn.textContent?.trim()).toBe('');
    fireEvent.click(downloadBtn);
    await waitFor(() =>
      expect(downloadJobLogs).toHaveBeenCalledWith(33, {
        role: 'worker',
        pod: 'app-worker-1',
      }),
    );
  });

  it('renders interactive tail-line selector when onTailLinesChange is provided', () => {
    const onTailLinesChange = vi.fn();
    renderLogs(
      {
        mode: 'application',
        source: 'k8s-pod',
        logs: '2026-11-28 INFO line 1',
        has_more: true,
        tail_lines: 1000,
        updated_at: '2026-11-28T12:00:00Z',
      },
      false,
      k8sAppJob,
      undefined,
      {
        tailLines: 1000,
        onTailLinesChange,
      },
    );

    expect(screen.getByTestId('console-logs-tail-window')).toHaveTextContent(
      '最近 1000 行',
    );
    expect(
      screen.getByLabelText(zh.workbenchStudio.logTailWindowSelect),
    ).toBeTruthy();
  });
});
