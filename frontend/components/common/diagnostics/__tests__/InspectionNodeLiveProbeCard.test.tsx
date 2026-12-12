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
import {InspectionNodeLiveProbeCard} from '../InspectionNodeLiveProbeCard';

const getClusterSafe = vi.hoisted(() => vi.fn());
const getClusterStatusSafe = vi.hoisted(() => vi.fn());
const getK8sPods = vi.hoisted(() => vi.fn());
const runResourceSafe = vi.hoisted(() => vi.fn());

vi.mock('@/lib/services', () => ({
  default: {
    cluster: {
      getClusterSafe,
      getClusterStatusSafe,
      getK8sPods,
    },
    diagnostics: {
      runResourceSafe,
      getTaskSafe: vi.fn(),
    },
  },
}));

vi.mock('@/lib/toast', () => ({
  toast: {
    error: vi.fn(),
    success: vi.fn(),
  },
}));

describe('InspectionNodeLiveProbeCard K8s pods', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('loads K8s pods via getClusterSafe + getK8sPods and runs live probe with pod_names', async () => {
    getClusterSafe.mockResolvedValue({
      success: true,
      data: {
        id: 53,
        name: 'k8s-session-prod',
        infra_type: 'kubernetes_session',
      },
    });
    getClusterStatusSafe.mockResolvedValue({
      success: true,
      data: {
        cluster_id: 53,
        cluster_name: 'k8s-session-prod',
        nodes: [],
      },
    });
    getK8sPods.mockResolvedValue([
      {
        name: 'seatunnelsession-master-hybrid-0',
        role: 'hybrid',
        ready: true,
        phase: 'Running',
        pod_ip: '10.42.0.5',
        node_name: 'kind-worker',
        restarts: 0,
        workload_kind: 'StatefulSet',
        workload_name: 'seatunnelsession-master-hybrid',
      },
    ]);
    runResourceSafe.mockResolvedValue({
      success: true,
      data: {
        id: 99,
        status: 'succeeded',
        steps: [],
      },
    });

    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <InspectionNodeLiveProbeCard clusterId={53} findings={[]} autoOpen />
      </NextIntlClientProvider>,
    );

    await waitFor(() => {
      expect(getK8sPods).toHaveBeenCalledWith(53);
    });
    await waitFor(() => {
      expect(screen.getByTestId('inspection-live-probe-run')).toBeEnabled();
    });

    fireEvent.click(screen.getByTestId('inspection-live-probe-run'));

    await waitFor(() => {
      expect(runResourceSafe).toHaveBeenCalledWith(
        'thread_cpu',
        expect.objectContaining({
          cluster_id: 53,
          node_scope: 'custom',
          pod_names: ['seatunnelsession-master-hybrid-0'],
        }),
        undefined,
      );
    });
  });
});
