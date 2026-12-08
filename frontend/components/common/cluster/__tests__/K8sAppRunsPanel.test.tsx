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
import apiClient from '@/lib/services/core/api-client';
import {ClusterService} from '@/lib/services/cluster/cluster.service';
import {
  ClusterStatus,
  type K8sAppRunInfo,
} from '@/lib/services/cluster/types';
import {K8sAppRunsPanel} from '../K8sAppRunsPanel';

const listK8sApplications = vi.hoisted(() => vi.fn());
const apiClientGet = vi.hoisted(() => vi.fn());

vi.mock('@/lib/services/core/api-client', () => ({
  default: {
    get: apiClientGet,
  },
}));

vi.mock('@/lib/services', () => ({
  default: {
    cluster: {
      listK8sApplications,
    },
  },
}));

vi.mock('@/lib/timezone', () => ({
  formatDateTimeMinuteTz: (value: string) => value,
}));

const runningRunFromBackend: K8sAppRunInfo = {
  cluster_id: 24,
  application_id: 'h14-batch-ok-run-1',
  namespace: 'seatunnel-app',
  parent_cluster_id: 18,
  source_job_instance_id: 26,
  status: ClusterStatus.RUNNING,
  k8s_state: 'RUNNING',
  master_pod_name: 'h14-batch-ok-run-1-master',
  master_pod_ip: '10.244.0.12',
  running_workers: 2,
  total_workers: 2,
  created_at: '2026-11-28T09:44:36Z',
};

const failedRunFromBackend: K8sAppRunInfo = {
  cluster_id: 23,
  application_id: 'h14-batch-init-fail-run-2',
  namespace: 'seatunnel-app',
  parent_cluster_id: 18,
  source_job_instance_id: 25,
  status: ClusterStatus.ERROR,
  k8s_state: 'FAILED',
  master_pod_name: 'h14-batch-init-fail-run-2-master',
  running_workers: 0,
  total_workers: 1,
  failure_reason: 'ExitCode 1: invalid FakeSource config',
  created_at: '2026-11-28T09:30:00Z',
  finished_at: '2026-11-28T09:31:05Z',
};

const canceledRunFromBackend: K8sAppRunInfo = {
  cluster_id: 26,
  application_id: 'w3-cdc-app-7b1e36a45466',
  namespace: 'seatunnel-app',
  parent_cluster_id: 18,
  source_job_instance_id: 28,
  status: ClusterStatus.STOPPED,
  k8s_state: 'CANCELED',
  running_workers: 0,
  total_workers: 0,
  created_at: '2026-11-28T11:30:26Z',
  finished_at: '2026-11-28T11:32:57Z',
};

const retainedRunWithoutLiveJob: K8sAppRunInfo = {
  cluster_id: 21,
  application_id: 'h14-batch-ok-archived',
  namespace: 'seatunnel-app',
  parent_cluster_id: 18,
  source_job_instance_id: null,
  status: ClusterStatus.STOPPED,
  k8s_state: 'UNKNOWN',
  running_workers: 0,
  total_workers: 0,
  created_at: '2026-11-28T08:00:00Z',
  finished_at: '2026-11-28T08:05:00Z',
};

function renderPanel() {
  return render(
    <NextIntlClientProvider locale='zh' messages={zh}>
      <K8sAppRunsPanel clusterId={18} />
    </NextIntlClientProvider>,
  );
}

describe('ClusterService.listK8sApplications & K8sAppRunsPanel', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    void apiClient;
  });

  it('unwraps both {items} object payloads and bare arrays from backend response', async () => {
    apiClientGet.mockResolvedValueOnce({
      data: {
        error_msg: '',
        data: {items: [runningRunFromBackend]},
      },
    });
    const unwrapped = await ClusterService.listK8sApplications(18);
    expect(unwrapped).toEqual([runningRunFromBackend]);

    apiClientGet.mockResolvedValueOnce({
      data: {
        error_msg: '',
        data: {items: null},
      },
    });
    expect(await ClusterService.listK8sApplications(18)).toEqual([]);

    apiClientGet.mockResolvedValueOnce({
      data: {
        error_msg: '',
        data: [runningRunFromBackend],
      },
    });
    expect(await ClusterService.listK8sApplications(18)).toEqual([
      runningRunFromBackend,
    ]);

    apiClientGet.mockResolvedValueOnce({
      data: {
        error_msg: '',
        data: {items: [null, runningRunFromBackend, undefined]},
      },
    });
    expect(await ClusterService.listK8sApplications(18)).toEqual([
      runningRunFromBackend,
    ]);
  });

  it('renders backend K8sApplicationRunSummary rows without phase and preserves workbench links and scroll container', async () => {
    listK8sApplications.mockResolvedValueOnce([
      runningRunFromBackend,
      failedRunFromBackend,
      canceledRunFromBackend,
      retainedRunWithoutLiveJob,
    ]);
    renderPanel();

    const appLink = await screen.findByRole('link', {
      name: 'h14-batch-ok-run-1',
    });
    expect(appLink).toHaveAttribute('href', '/clusters/24');

    const jobLink = await screen.findByRole('link', {
      name: `${zh.cluster.k8s.appOpenSourceJob} #26`,
    });
    expect(jobLink).toHaveAttribute('href', '/workbench?job=26');
    expect(jobLink).toHaveTextContent('#26');

    const canceledJobLink = await screen.findByRole('link', {
      name: `${zh.cluster.k8s.appOpenSourceJob} #28`,
    });
    expect(canceledJobLink).toHaveAttribute('href', '/workbench?job=28');

    expect(screen.getByTestId('k8s-app-runs-table-scroll')).toHaveClass(
      'overflow-x-auto',
    );
    expect(screen.getByText('RUNNING')).toBeInTheDocument();
    expect(screen.getByText('FAILED')).toBeInTheDocument();
    expect(screen.getByText('CANCELED')).toBeInTheDocument();
    expect(screen.getByText('stopped')).toBeInTheDocument();
    expect(
      screen.getByText('ExitCode 1: invalid FakeSource config'),
    ).toBeInTheDocument();
    expect(screen.getByText('h14-batch-ok-run-1-master')).toBeInTheDocument();
    expect(screen.getByText('10.244.0.12')).toBeInTheDocument();
    expect(screen.getByText('2 / 2')).toBeInTheDocument();
    expect(screen.getByText('0 / 1')).toBeInTheDocument();
    expect(screen.queryByText('0 / 0')).not.toBeInTheDocument();
    expect(screen.getByText('2026-11-28T09:44:36Z')).toBeInTheDocument();
    expect(screen.getByText('2026-11-28T09:31:05Z')).toBeInTheDocument();
  });

  it('displays configured_workers for terminal runs when live workers are gone', async () => {
    listK8sApplications.mockResolvedValueOnce([
      {
        ...canceledRunFromBackend,
        running_workers: 0,
        total_workers: 0,
        configured_workers: 3,
      },
    ]);
    renderPanel();

    expect(await screen.findByText('3')).toBeInTheDocument();
    expect(screen.queryByText('0 / 0')).not.toBeInTheDocument();
  });

  it('does not crash on empty objects or records with all optional fields undefined', async () => {
    const emptyRecord = {} as unknown as K8sAppRunInfo;
    const minimalRecord = {
      application_id: 'minimal-run',
      namespace: '',
      k8s_state: undefined,
      status: undefined,
      phase: undefined,
      running_workers: undefined,
      total_workers: undefined,
      created_at: undefined,
      finished_at: undefined,
    } as unknown as K8sAppRunInfo;

    listK8sApplications.mockResolvedValueOnce([emptyRecord, minimalRecord]);
    renderPanel();

    expect(await screen.findByText('minimal-run')).toBeInTheDocument();
    expect(screen.getAllByText('0 / 0')).toHaveLength(2);
    expect(screen.getAllByText('-').length).toBeGreaterThanOrEqual(4);
  });

  it('guards against non-array payloads and renders empty state when list is empty', async () => {
    listK8sApplications.mockResolvedValueOnce({
      items: [],
    } as unknown as K8sAppRunInfo[]);
    renderPanel();

    await waitFor(() => {
      expect(screen.getByText(zh.cluster.k8s.appRunsEmpty)).toBeInTheDocument();
    });
  });

  it('renders error state and retries loading when retry button is clicked', async () => {
    listK8sApplications
      .mockRejectedValueOnce(new Error('network down'))
      .mockResolvedValueOnce([runningRunFromBackend]);
    renderPanel();

    expect(await screen.findByText('network down')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', {name: zh.common.retry}));

    expect(
      await screen.findByRole('link', {name: 'h14-batch-ok-run-1'}),
    ).toBeInTheDocument();
    expect(listK8sApplications).toHaveBeenCalledTimes(2);
  });

  it('renders SUCCEEDED phase badge with emerald tone via shared phase helper', async () => {
    listK8sApplications.mockResolvedValueOnce([
      {
        ...runningRunFromBackend,
        cluster_id: 35,
        application_id: 'h14-batch-ok-succeeded',
        status: ClusterStatus.STOPPED,
        phase: 'SUCCEEDED',
        k8s_state: 'SUCCEEDED',
      },
    ]);
    renderPanel();

    const succeededChip = await screen.findByText('SUCCEEDED');
    expect(succeededChip).toHaveClass('bg-emerald-500/10');
  });
});
