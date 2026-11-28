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
import zhMessages from '@/lib/i18n/locales/zh.json';
import {
  ClusterStatus,
  DeploymentMode,
  type ClusterInfo,
} from '@/lib/services/cluster/types';
import {K8sNodesPanel} from '../K8sNodesPanel';

const getK8sPods = vi.hoisted(() => vi.fn());

vi.mock('@/lib/services', () => ({
  default: {
    cluster: {
      getK8sPods,
      scaleK8s: vi.fn(),
      rolloutRestartK8s: vi.fn(),
      deleteK8sPod: vi.fn(),
      getK8sPodLogs: vi.fn(),
    },
  },
}));

vi.mock('@/lib/toast', () => ({
  toast: {
    success: vi.fn(),
    error: vi.fn(),
    warning: vi.fn(),
    info: vi.fn(),
  },
}));

describe('K8sNodesPanel', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    getK8sPods.mockResolvedValue([]);
  });

  it('displays the current K8s image strip for session clusters', async () => {
    const cluster: ClusterInfo = {
      id: 14,
      name: 'e2e-session',
      cluster_code: 'e2e-session',
      description: '',
      deployment_mode: DeploymentMode.SEPARATED,
      infra_type: 'kubernetes_session',
      version: '3.1.0',
      status: ClusterStatus.RUNNING,
      install_dir: '',
      config: {
        kubernetes: {
          image: 'apache/seatunnel:3.1.0-e2e-upgrade',
          deployment_mode: 'separated',
          master_workload_name: 'e2esess-master',
          worker_workload_name: 'e2esess-worker',
          master_replicas: 1,
          worker_replicas: 1,
        },
      },
      node_count: 2,
      online_nodes: 2,
      health_status: 'healthy',
      created_at: '2026-11-28T00:00:00Z',
      updated_at: '2026-11-28T00:00:00Z',
    };

    render(
      <NextIntlClientProvider locale='zh' messages={zhMessages}>
        <K8sNodesPanel clusterId={14} cluster={cluster} />
      </NextIntlClientProvider>,
    );

    await waitFor(() => {
      expect(getK8sPods).toHaveBeenCalledWith(14);
    });

    const imageStrip = screen.getByTestId('k8s-nodes-current-image');
    expect(imageStrip.textContent).toContain(
      zhMessages.cluster.k8s.upgradeCurrentImage,
    );
    expect(imageStrip.textContent).toContain(
      'apache/seatunnel:3.1.0-e2e-upgrade',
    );
  });
});
