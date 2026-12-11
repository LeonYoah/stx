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
import {afterEach, describe, expect, it, vi} from 'vitest';
import {JobK8sResourcesSection} from '../JobK8sResourcesSection';
import services from '@/lib/services';
import type {SyncJobInstance} from '@/lib/services/sync';

vi.mock('next-intl', () => ({
  useTranslations: () => (key: string) => key,
}));

vi.mock('@/lib/i18n', () => ({
  useLocale: () => ({locale: 'zh'}),
}));

vi.mock('@/components/arc/line-chart/line-chart', () => ({
  LineChart: ({label, series}: {label: string; series: {key: string}[]}) => (
    <div
      data-testid='k8s-resource-line-chart'
      data-series={series.map((item) => item.key).join(',')}
    >
      {label}
    </div>
  ),
}));

vi.mock('@/lib/services', () => ({
  default: {
    monitoring: {
      getClusterK8sResources: vi.fn(),
    },
  },
}));

describe('JobK8sResourcesSection', () => {
  afterEach(() => {
    vi.clearAllMocks();
  });

  it('returns null for non-k8s-app jobs', () => {
    const job = {
      id: 1,
      status: 'running',
      cluster_id: 1,
      submit_spec: {execution_backend: 'session'},
    } as unknown as SyncJobInstance;
    const {container} = render(
      <JobK8sResourcesSection job={job} active view='snapshot' />,
    );
    expect(container.firstChild).toBeNull();
  });

  const finishedJobWithSamples = () =>
    ({
      id: 2,
      status: 'success',
      cluster_id: 10,
      submit_spec: {execution_backend: 'kubernetes_application'},
      result_preview: {
        k8s_resource_summary: {
          max_pods: 3,
          peak_cpu_cores: 2.5,
          peak_memory_bytes: 2 * 1024 ** 3,
          peak_pod_memory_ratio: 88.5,
          oom_killed: true,
          samples: [
            {
              ts: '2026-12-08T07:45:00Z',
              active_pods: 2,
              cpu_cores: 0.4,
              memory_bytes: 512 * 1024 ** 2,
              max_pod_memory_ratio: 50,
            },
            {
              ts: '2026-12-08T07:45:30Z',
              active_pods: 3,
              cpu_cores: 2.5,
              memory_bytes: 2 * 1024 ** 3,
              max_pod_memory_ratio: 88.5,
            },
          ],
        },
      },
    }) as unknown as SyncJobInstance;

  it('renders peak cards without trend charts in snapshot view', () => {
    render(
      <JobK8sResourcesSection
        job={finishedJobWithSamples()}
        active
        view='snapshot'
      />,
    );
    expect(screen.getByTestId('job-k8s-resources-section')).toBeTruthy();
    expect(screen.getByText('2.50 cores')).toBeTruthy();
    expect(screen.getByText('2.00 GiB')).toBeTruthy();
    expect(screen.getByText('88.5%')).toBeTruthy();
    expect(screen.getByText('k8sResourcesOomDetected')).toBeTruthy();
    expect(screen.queryByTestId('job-k8s-resources-trends')).toBeNull();
    expect(screen.queryAllByTestId('k8s-resource-line-chart')).toHaveLength(0);
  });

  it('renders only trend charts in trend view', () => {
    render(
      <JobK8sResourcesSection
        job={finishedJobWithSamples()}
        active
        view='trend'
      />,
    );
    expect(screen.getByTestId('job-k8s-resources-trends')).toBeTruthy();
    expect(screen.getAllByTestId('k8s-resource-line-chart')).toHaveLength(2);
    expect(screen.queryByText('2.50 cores')).toBeNull();
    expect(screen.queryByText('k8sResourcesPeakBadge')).toBeNull();
  });

  it('renders one line per pod when samples carry pod breakdown', () => {
    const job = {
      id: 8,
      status: 'running',
      cluster_id: 2,
      submit_spec: {execution_backend: 'kubernetes_application'},
      result_preview: {
        k8s_resource_summary: {
          max_pods: 3,
          samples: [
            {
              ts: '2026-12-08T14:24:00Z',
              cpu_cores: 1.8,
              memory_bytes: 900 * 1024 ** 2,
            },
            {
              ts: '2026-12-08T14:24:30Z',
              cpu_cores: 0.6,
              memory_bytes: 960 * 1024 ** 2,
              pods: [
                {
                  key: 'worker-2',
                  cpu_cores: 0.2,
                  memory_bytes: 300 * 1024 ** 2,
                },
                {key: 'master', cpu_cores: 0.3, memory_bytes: 360 * 1024 ** 2},
                {
                  key: 'worker-1',
                  cpu_cores: 0.1,
                  memory_bytes: 300 * 1024 ** 2,
                },
              ],
            },
            {
              ts: '2026-12-08T14:25:00Z',
              cpu_cores: 0.5,
              memory_bytes: 990 * 1024 ** 2,
              pods: [
                {key: 'master', cpu_cores: 0.2, memory_bytes: 370 * 1024 ** 2},
                {
                  key: 'worker-1',
                  cpu_cores: 0.1,
                  memory_bytes: 310 * 1024 ** 2,
                },
                {
                  key: 'worker-2',
                  cpu_cores: 0.2,
                  memory_bytes: 310 * 1024 ** 2,
                },
              ],
            },
          ],
        },
      },
    } as unknown as SyncJobInstance;
    render(<JobK8sResourcesSection job={job} active view='trend' />);
    const charts = screen.getAllByTestId('k8s-resource-line-chart');
    expect(charts).toHaveLength(2);
    for (const chart of charts) {
      expect(chart.getAttribute('data-series')).toBe(
        'master,worker-1,worker-2',
      );
    }
  });

  it('renders nothing in trend view with fewer than two samples', () => {
    const job = {
      id: 6,
      status: 'success',
      cluster_id: 10,
      submit_spec: {execution_backend: 'kubernetes_application'},
      result_preview: {k8s_resource_summary: {max_pods: 2, peak_cpu_cores: 1}},
    } as unknown as SyncJobInstance;
    const {container} = render(
      <JobK8sResourcesSection job={job} active view='trend' />,
    );
    expect(container.firstChild).toBeNull();
  });

  it('polls live master and worker container resources while running', async () => {
    vi.mocked(services.monitoring.getClusterK8sResources).mockResolvedValue({
      cluster_id: 11,
      collected_at: '2026-12-08T00:00:00Z',
      result: {
        l1: {available: true},
        l2: {available: false},
        containers: [
          {
            pod_name: 'app-job-master-0',
            namespace: 'st-apps',
            container: 'seatunnel',
            node_name: 'node-1',
            role: 'master',
            cpu_usage_cores: 0.4,
            cpu_limit_cores: 1,
            memory_working_set_bytes: 512 * 1024 ** 2,
            memory_limit_bytes: 1024 ** 3,
          },
          {
            pod_name: 'app-job-worker-0',
            namespace: 'st-apps',
            container: 'seatunnel',
            node_name: 'node-2',
            role: 'worker',
            cpu_usage_cores: 1.5,
            cpu_limit_cores: 2,
            memory_working_set_bytes: 1024 ** 3,
            memory_limit_bytes: 2 * 1024 ** 3,
          },
        ],
      },
    });
    const job = {
      id: 3,
      status: 'running',
      cluster_id: 2,
      submit_spec: {
        execution_backend: 'kubernetes_application',
        ephemeral_cluster_id: 11,
      },
    } as unknown as SyncJobInstance;
    render(<JobK8sResourcesSection job={job} active view='snapshot' />);
    await waitFor(() => {
      expect(screen.getByText('app-job-master-0')).toBeTruthy();
      expect(screen.getByText('app-job-worker-0')).toBeTruthy();
    });
    expect(services.monitoring.getClusterK8sResources).toHaveBeenCalledWith(11);
    expect(screen.getByText('master')).toBeTruthy();
    expect(screen.getByText('worker')).toBeTruthy();
  });

  it('does not poll template cluster or savepoint_done jobs', () => {
    const templateOnlyJob = {
      id: 4,
      status: 'running',
      cluster_id: 2,
      submit_spec: {execution_backend: 'kubernetes_application'},
    } as unknown as SyncJobInstance;
    render(
      <JobK8sResourcesSection job={templateOnlyJob} active view='snapshot' />,
    );
    expect(services.monitoring.getClusterK8sResources).not.toHaveBeenCalled();

    const savepointDoneJob = {
      id: 5,
      status: 'savepoint_done',
      cluster_id: 2,
      submit_spec: {
        execution_backend: 'kubernetes_application',
        ephemeral_cluster_id: 12,
      },
    } as unknown as SyncJobInstance;
    render(
      <JobK8sResourcesSection job={savepointDoneJob} active view='snapshot' />,
    );
    expect(services.monitoring.getClusterK8sResources).not.toHaveBeenCalled();
  });

  it('does not poll live resources in trend view', () => {
    const runningJob = {
      id: 7,
      status: 'running',
      cluster_id: 2,
      submit_spec: {
        execution_backend: 'kubernetes_application',
        ephemeral_cluster_id: 13,
      },
    } as unknown as SyncJobInstance;
    render(<JobK8sResourcesSection job={runningJob} active view='trend' />);
    expect(services.monitoring.getClusterK8sResources).not.toHaveBeenCalled();
  });
});
