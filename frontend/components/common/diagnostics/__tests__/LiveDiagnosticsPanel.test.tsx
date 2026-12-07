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
import {LiveDiagnosticsPanel} from '../LiveDiagnosticsPanel';
import type {DiagnosticsTask} from '@/lib/services/diagnostics';
import type {NodeInfo} from '@/lib/services/cluster/types';

const getNodesSafe = vi.hoisted(() => vi.fn());
const getK8sPods = vi.hoisted(() => vi.fn());
const runResourceSafe = vi.hoisted(() => vi.fn());
const listTaskArtifacts = vi.hoisted(() => vi.fn());
const readTaskArtifactText = vi.hoisted(() => vi.fn());
const getTaskSafe = vi.hoisted(() => vi.fn());

vi.mock('@/lib/services', () => ({
  default: {
    cluster: {getNodesSafe, getK8sPods},
    diagnostics: {
      runResourceSafe,
      listTaskArtifacts,
      readTaskArtifactText,
      getTaskSafe,
    },
  },
}));

vi.mock('@/lib/toast', () => ({
  toast: {success: vi.fn(), error: vi.fn()},
}));

describe('LiveDiagnosticsPanel', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    getNodesSafe.mockResolvedValue({
      success: true,
      data: [{id: 11, host_name: 'worker-a', role: 'worker'} as NodeInfo],
    });
    getK8sPods.mockResolvedValue([
      {name: 'seatunnel-worker-0', role: 'worker', ready: true, phase: 'Running', pod_ip: '10.0.0.2', node_name: 'node-a', restarts: 0, workload_kind: 'StatefulSet', workload_name: 'seatunnel-worker'},
    ]);
    runResourceSafe.mockResolvedValue({
      success: true,
      data: {id: 91, status: 'succeeded'} as DiagnosticsTask,
    });
    listTaskArtifacts.mockResolvedValue({
      items: [{path: 'jvm-live/thread-cpu-host-1-worker.json', size: 100}],
    });
    readTaskArtifactText.mockResolvedValue(JSON.stringify({
      status: 'created',
      host_name: 'worker-a',
      rows: [{tid: 42, nid: '0x2a', name: 'hot-worker-thread', cpu_percent: 91.5, total_cpu_seconds: 1.8, state: 'R', stack: 'java.lang.Thread.run'}],
    }));
  });

  it('runs thread_cpu and renders hot rows with correlated stacks', async () => {
    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <LiveDiagnosticsPanel
          clusterId={6}
          clusterOptions={[{cluster_id: 6, cluster_name: 'prod'}]}
          onClusterChange={vi.fn()}
        />
      </NextIntlClientProvider>,
    );

    await waitFor(() => expect(getNodesSafe).toHaveBeenCalledWith(6));
    fireEvent.click(await screen.findByRole('button', {name: /开始诊断/}));

    await waitFor(() => expect(runResourceSafe).toHaveBeenCalled());
    expect(runResourceSafe.mock.calls[0][0]).toBe('thread_cpu');
    expect(runResourceSafe.mock.calls[0][1]).toMatchObject({
      cluster_id: 6,
      selected_node_ids: [11],
      duration_seconds: 2,
      top: 20,
    });
    expect(await screen.findByText('hot-worker-thread')).toBeTruthy();
    expect(screen.getByText('0x2a')).toBeTruthy();
    expect(screen.getAllByText('worker-a').length).toBeGreaterThan(0);
    expect(screen.getByText(/java\.lang\.Thread\.run/)).toBeTruthy();
  });


  it('runs vm_info against a selected Kubernetes pod by pod name', async () => {
    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <LiveDiagnosticsPanel
          clusterId={9}
          clusterOptions={[{cluster_id: 9, cluster_name: 'k8s-prod', infra_type: 'kubernetes_session'}]}
          onClusterChange={vi.fn()}
        />
      </NextIntlClientProvider>,
    );

    await waitFor(() => expect(getK8sPods).toHaveBeenCalledWith(9));
    fireEvent.click(screen.getByText('JVM 运行参数'));
    fireEvent.click(await screen.findByRole('button', {name: /开始诊断/}));

    await waitFor(() => expect(runResourceSafe).toHaveBeenCalled());
    expect(runResourceSafe.mock.calls[0][0]).toBe('vm_info');
    expect(runResourceSafe.mock.calls[0][1]).toMatchObject({
      cluster_id: 9,
      node_scope: 'custom',
      pod_names: ['seatunnel-worker-0'],
    });
    expect(runResourceSafe.mock.calls[0][1].selected_node_ids).toBeUndefined();
    expect(runResourceSafe.mock.calls[0][1].include_system_properties).toBe(false);
  });
});
