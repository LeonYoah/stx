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

import {render, screen, waitFor} from '@testing-library/react';
import {NextIntlClientProvider} from 'next-intl';
import {beforeEach, describe, expect, it, vi} from 'vitest';
import zh from '@/lib/i18n/locales/zh.json';
import apiClient from '@/lib/services/core/api-client';
import {ClusterService} from '@/lib/services/cluster/cluster.service';
import type {K8sAppRunInfo} from '@/lib/services/cluster/types';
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

const sampleRun: K8sAppRunInfo = {
  application_id: 'app-run-1',
  namespace: 'seatunnel-app-ns',
  job_name: 'seatunnel-app-job-1',
  phase: 'RUNNING',
  master_pod: 'seatunnel-app-job-1-master-0',
  master_phase: 'Running',
  worker_pods: 2,
  worker_ready: 2,
  started_at: '2026-11-28T10:00:00Z',
};

describe('ClusterService.listK8sApplications & K8sAppRunsPanel', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    void apiClient;
  });

  it('unwraps both {items} object payloads and bare arrays from backend response', async () => {
    apiClientGet.mockResolvedValueOnce({
      data: {
        error_msg: '',
        data: {items: [sampleRun]},
      },
    });
    const unwrapped = await ClusterService.listK8sApplications(42);
    expect(unwrapped).toEqual([sampleRun]);

    apiClientGet.mockResolvedValueOnce({
      data: {
        error_msg: '',
        data: {items: null},
      },
    });
    expect(await ClusterService.listK8sApplications(42)).toEqual([]);

    apiClientGet.mockResolvedValueOnce({
      data: {
        error_msg: '',
        data: [sampleRun],
      },
    });
    expect(await ClusterService.listK8sApplications(42)).toEqual([sampleRun]);
  });

  it('renders application run rows without crashing', async () => {
    listK8sApplications.mockResolvedValueOnce([sampleRun]);
    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <K8sAppRunsPanel clusterId={42} />
      </NextIntlClientProvider>,
    );

    expect(await screen.findByText('app-run-1')).toBeInTheDocument();
    expect(screen.getByText('seatunnel-app-job-1')).toBeInTheDocument();
    expect(screen.getByText('2 / 2')).toBeInTheDocument();
  });

  it('guards against non-array payloads and renders empty state when list is empty', async () => {
    listK8sApplications.mockResolvedValueOnce({items: []} as unknown as K8sAppRunInfo[]);
    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <K8sAppRunsPanel clusterId={42} />
      </NextIntlClientProvider>,
    );

    await waitFor(() => {
      expect(screen.getByText(zh.cluster.k8s.appRunsEmpty)).toBeInTheDocument();
    });
  });
});
