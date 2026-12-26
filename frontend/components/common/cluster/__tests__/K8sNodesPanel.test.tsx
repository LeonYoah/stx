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
import zhMessages from '@/lib/i18n/locales/zh.json';
import {
  ClusterStatus,
  DeploymentMode,
  type ClusterInfo,
} from '@/lib/services/cluster/types';
import {K8sNodesPanel} from '../K8sNodesPanel';

const getK8sPods = vi.hoisted(() => vi.fn());
const scaleK8s = vi.hoisted(() => vi.fn());
const rolloutRestartK8s = vi.hoisted(() => vi.fn());
const deleteK8sPod = vi.hoisted(() => vi.fn());

const getClusterK8sResources = vi.hoisted(() => vi.fn());

vi.mock('@/lib/services', () => ({
  default: {
    cluster: {
      getK8sPods,
      scaleK8s,
      rolloutRestartK8s,
      deleteK8sPod,
      getK8sPodLogs: vi.fn(),
    },
    monitoring: {
      getClusterK8sResources,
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
    getClusterK8sResources.mockRejectedValue(new Error('not available'));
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

  it('renders Succeeded pods with emerald tone and excludes them from abnormal filter while flagging non-ready and failed pods properly', async () => {
    getK8sPods.mockResolvedValueOnce([
      {
        name: 'app-job-succeeded-master',
        role: 'master',
        ready: false,
        phase: 'Succeeded',
        pod_ip: '10.244.0.10',
        node_name: 'k8s-node-1',
        restarts: 0,
        workload_kind: 'Job',
        workload_name: 'app-job-succeeded',
      },
      {
        name: 'sess-running-ready',
        role: 'worker',
        ready: true,
        phase: 'Running',
        pod_ip: '10.244.0.11',
        node_name: 'k8s-node-1',
        restarts: 0,
        workload_kind: 'Deployment',
        workload_name: 'sess-worker',
      },
      {
        name: 'sess-running-not-ready',
        role: 'worker',
        ready: false,
        phase: 'Running',
        pod_ip: '10.244.0.12',
        node_name: 'k8s-node-1',
        restarts: 1,
        workload_kind: 'Deployment',
        workload_name: 'sess-worker',
      },
      {
        name: 'app-job-pending',
        role: 'worker',
        ready: false,
        phase: 'Pending',
        pod_ip: '',
        node_name: 'k8s-node-1',
        restarts: 0,
        workload_kind: 'Job',
        workload_name: 'app-job-pending',
      },
      {
        name: 'app-job-failed',
        role: 'worker',
        ready: false,
        phase: 'Failed',
        pod_ip: '10.244.0.14',
        node_name: 'k8s-node-1',
        restarts: 2,
        workload_kind: 'Job',
        workload_name: 'app-job-failed',
      },
    ]);

    const cluster: ClusterInfo = {
      id: 18,
      name: 'k8s-app-tpl',
      cluster_code: 'k8s-app-tpl',
      description: '',
      deployment_mode: DeploymentMode.SEPARATED,
      infra_type: 'kubernetes_application_instance',
      version: '3.1.0',
      status: ClusterStatus.RUNNING,
      install_dir: '',
      config: {},
      node_count: 0,
      online_nodes: 0,
      created_at: '2026-11-28T00:00:00Z',
      updated_at: '2026-11-28T00:00:00Z',
    };

    render(
      <NextIntlClientProvider locale='zh' messages={zhMessages}>
        <K8sNodesPanel clusterId={cluster.id} cluster={cluster} />
      </NextIntlClientProvider>,
    );

    const succeededBadge = await screen.findByText('Succeeded');
    expect(succeededBadge).toHaveClass('bg-emerald-500/10');
    expect(succeededBadge).not.toHaveClass('bg-rose-500/10');

    expect(screen.getByText('sess-running-ready')).toBeInTheDocument();
    expect(screen.getByText('Pending')).toHaveClass('bg-amber-500/10');
    expect(screen.getByText('Failed')).toHaveClass('bg-rose-500/10');

    const notReadyPodRow = screen
      .getByText('sess-running-not-ready')
      .closest('tr');
    expect(notReadyPodRow?.textContent).toContain('Running');
    expect(
      notReadyPodRow?.querySelector('.bg-amber-500\\/10'),
    ).not.toBeNull();

    fireEvent.click(screen.getByText(zhMessages.cluster.k8s.filterAbnormal));

    expect(
      screen.queryByText('app-job-succeeded-master'),
    ).not.toBeInTheDocument();
    expect(screen.queryByText('sess-running-ready')).not.toBeInTheDocument();
    expect(screen.getByText('sess-running-not-ready')).toBeInTheDocument();
    expect(screen.getByText('app-job-pending')).toBeInTheDocument();
    expect(screen.getByText('app-job-failed')).toBeInTheDocument();
  });

  it('shows container usage ratios when L1 available and hides columns with hint when metrics server missing', async () => {
    getK8sPods.mockResolvedValue([
      {
        name: 'sess-worker-0',
        role: 'worker',
        ready: true,
        phase: 'Running',
        pod_ip: '10.244.0.11',
        node_name: 'k8s-node-1',
        restarts: 0,
        workload_kind: 'Deployment',
        workload_name: 'sess-worker',
      },
    ]);
    getClusterK8sResources.mockResolvedValue({
      cluster_id: 18,
      collected_at: '2026-12-07T00:00:00Z',
      result: {
        l1: {available: true},
        l2: {available: true},
        containers: [
          {
            pod_name: 'sess-worker-0',
            namespace: 'seatunnel',
            container: 'seatunnel',
            node_name: 'k8s-node-1',
            cpu_usage_cores: 1.5,
            memory_working_set_bytes: 966367641.6,
            cpu_limit_cores: 2,
            memory_limit_bytes: 1073741824,
          },
        ],
        pvcs: [
          {
            pod_name: 'sess-worker-0',
            pvc_name: 'data',
            used_bytes: 42949672960,
            capacity_bytes: 107374182400,
          },
        ],
        conditions: [
          {node_name: 'k8s-node-1', condition: 'MemoryPressure', active: true},
        ],
      },
    });

    const cluster: ClusterInfo = {
      id: 18,
      name: 'k8s-res',
      cluster_code: 'k8s-res',
      description: '',
      deployment_mode: DeploymentMode.SEPARATED,
      infra_type: 'kubernetes_session',
      version: '3.1.0',
      status: ClusterStatus.RUNNING,
      install_dir: '',
      config: {},
      node_count: 1,
      online_nodes: 1,
      created_at: '2026-11-28T00:00:00Z',
      updated_at: '2026-11-28T00:00:00Z',
    };

    render(
      <NextIntlClientProvider locale='zh' messages={zhMessages}>
        <K8sNodesPanel clusterId={cluster.id} cluster={cluster} />
      </NextIntlClientProvider>,
    );

    await waitFor(() => {
      expect(screen.getByTestId('k8s-nodes-panel').textContent).toContain('90%');
    });
    expect(screen.getByTestId('k8s-nodes-panel').textContent).toContain('75%');
    expect(screen.getByTestId('k8s-nodes-panel').textContent).toContain('40%');
    expect(
      screen.getByTestId('k8s-node-pressure-k8s-node-1-MemoryPressure'),
    ).toBeInTheDocument();
    expect(screen.queryByTestId('k8s-resource-l1-hint')).not.toBeInTheDocument();
  });

  it('shows degradation hint instead of fake zero when metrics server missing', async () => {
    getK8sPods.mockResolvedValue([
      {
        name: 'sess-worker-0',
        role: 'worker',
        ready: true,
        phase: 'Running',
        pod_ip: '10.244.0.11',
        node_name: 'k8s-node-1',
        restarts: 0,
        workload_kind: 'Deployment',
        workload_name: 'sess-worker',
      },
    ]);
    getClusterK8sResources.mockResolvedValue({
      cluster_id: 18,
      collected_at: '2026-12-07T00:00:00Z',
      result: {
        l1: {available: false, reason: 'metrics_server_not_installed'},
        l2: {available: false, reason: 'forbidden'},
      },
    });

    const cluster: ClusterInfo = {
      id: 18,
      name: 'k8s-res',
      cluster_code: 'k8s-res',
      description: '',
      deployment_mode: DeploymentMode.SEPARATED,
      infra_type: 'kubernetes_session',
      version: '3.1.0',
      status: ClusterStatus.RUNNING,
      install_dir: '',
      config: {},
      node_count: 1,
      online_nodes: 1,
      created_at: '2026-11-28T00:00:00Z',
      updated_at: '2026-11-28T00:00:00Z',
    };

    render(
      <NextIntlClientProvider locale='zh' messages={zhMessages}>
        <K8sNodesPanel clusterId={cluster.id} cluster={cluster} />
      </NextIntlClientProvider>,
    );

    await waitFor(() => {
      expect(screen.getByTestId('k8s-resource-l1-hint')).toBeInTheDocument();
    });
    expect(screen.getByTestId('k8s-resource-l1-hint').textContent).toContain(
      'Metrics Server',
    );
    expect(screen.getByTestId('k8s-resource-l2-hint')).toBeInTheDocument();
    const panel = screen.getByTestId('k8s-nodes-panel');
    expect(panel.textContent).not.toContain('0%');
    expect(screen.queryByText(zhMessages.cluster.k8s.colCpu)).not.toBeInTheDocument();
  });

  it('silently polls pod list every 10 seconds and clears timer on unmount', async () => {
    vi.useFakeTimers();
    try {
      const cluster: ClusterInfo = {
        id: 19,
        name: 'k8s-poll',
        cluster_code: 'k8s-poll',
        description: '',
        deployment_mode: DeploymentMode.SEPARATED,
        infra_type: 'kubernetes_session',
        version: '3.1.0',
        status: ClusterStatus.RUNNING,
        install_dir: '',
        config: {},
        node_count: 1,
        online_nodes: 1,
        created_at: '2026-11-28T00:00:00Z',
        updated_at: '2026-11-28T00:00:00Z',
      };

      const {unmount} = render(
        <NextIntlClientProvider locale='zh' messages={zhMessages}>
          <K8sNodesPanel clusterId={cluster.id} cluster={cluster} />
        </NextIntlClientProvider>,
      );

      expect(getK8sPods).toHaveBeenCalledTimes(1);
      await vi.advanceTimersByTimeAsync(10000);
      expect(getK8sPods).toHaveBeenCalledTimes(2);
      unmount();
      await vi.advanceTimersByTimeAsync(20000);
      expect(getK8sPods).toHaveBeenCalledTimes(2);
    } finally {
      vi.useRealTimers();
    }
  });

  it('gates scale, rollout restart, and pod delete behind prod confirm on prod clusters', async () => {
    scaleK8s.mockResolvedValue(undefined);
    rolloutRestartK8s.mockResolvedValue(undefined);
    deleteK8sPod.mockResolvedValue(undefined);
    getK8sPods.mockResolvedValue([
      {
        name: 'prod-worker-0',
        role: 'worker',
        ready: true,
        phase: 'Running',
        pod_ip: '10.244.0.21',
        node_name: 'k8s-node-1',
        restarts: 0,
        workload_kind: 'Deployment',
        workload_name: 'prod-worker',
      },
    ]);

    const cluster: ClusterInfo = {
      id: 21,
      name: 'k8s-prod',
      cluster_code: 'k8s-prod',
      environment: 'prod',
      description: '',
      deployment_mode: DeploymentMode.SEPARATED,
      infra_type: 'kubernetes_session',
      version: '3.1.0',
      status: ClusterStatus.RUNNING,
      install_dir: '',
      config: {
        kubernetes: {
          deployment_mode: 'separated',
          master_workload_name: 'prod-master',
          worker_workload_name: 'prod-worker',
          master_replicas: 1,
          worker_replicas: 1,
        },
      },
      node_count: 2,
      online_nodes: 2,
      created_at: '2026-11-28T00:00:00Z',
      updated_at: '2026-11-28T00:00:00Z',
    };

    render(
      <NextIntlClientProvider locale='zh' messages={zhMessages}>
        <K8sNodesPanel
          clusterId={cluster.id}
          cluster={cluster}
          clusterName={cluster.name}
          clusterEnvironment={cluster.environment}
        />
      </NextIntlClientProvider>,
    );

    await screen.findByText('prod-worker-0');

    fireEvent.click(screen.getByTestId('k8s-scale-open'));
    expect(screen.getByText(zhMessages.workbenchStudio.production)).toBeInTheDocument();
    const workerInput = screen.getByLabelText(zhMessages.cluster.roles.worker);
    fireEvent.change(workerInput, {target: {value: '3'}});
    fireEvent.click(screen.getByTestId('k8s-scale-submit'));

    const scaleConfirm = await screen.findByTestId('k8s-prod-confirm-dialog');
    expect(scaleConfirm.textContent).toContain('k8s-prod');
    expect(scaleK8s).not.toHaveBeenCalled();

    fireEvent.click(screen.getByTestId('k8s-prod-confirm-submit'));
    await waitFor(() => {
      expect(scaleK8s).toHaveBeenCalledWith(21, 'worker', 3);
    });

    fireEvent.click(screen.getByTestId('k8s-rollout-open'));
    fireEvent.click(screen.getByTestId('k8s-rollout-submit'));
    await screen.findByTestId('k8s-prod-confirm-dialog');
    expect(rolloutRestartK8s).not.toHaveBeenCalled();

    fireEvent.click(screen.getByTestId('k8s-prod-confirm-submit'));
    await waitFor(() => {
      expect(rolloutRestartK8s).toHaveBeenCalledWith(21, 'worker');
    });

    fireEvent.click(screen.getByRole('button', {name: zhMessages.cluster.k8s.recreatePod}));
    const podConfirm = await screen.findByTestId('k8s-delete-pod-confirm-dialog');
    expect(podConfirm.textContent).toContain(zhMessages.cluster.k8s.prodConfirmOpTitle);
    expect(deleteK8sPod).not.toHaveBeenCalled();
    fireEvent.click(screen.getByTestId('k8s-delete-pod-confirm-submit'));
    await waitFor(() => {
      expect(deleteK8sPod).toHaveBeenCalledWith(21, 'prod-worker-0');
    });
    expect(screen.queryByTestId('k8s-prod-confirm-dialog')).toBeNull();
  });

  it('executes scale and rollout restart directly on dev clusters', async () => {
    scaleK8s.mockResolvedValue(undefined);
    rolloutRestartK8s.mockResolvedValue(undefined);
    deleteK8sPod.mockResolvedValue(undefined);
    getK8sPods.mockResolvedValue([
      {
        name: 'dev-worker-0',
        role: 'worker',
        ready: true,
        phase: 'Running',
        pod_ip: '10.244.0.22',
        node_name: 'k8s-node-1',
        restarts: 0,
        workload_kind: 'Deployment',
        workload_name: 'dev-worker',
      },
    ]);

    const cluster: ClusterInfo = {
      id: 22,
      name: 'k8s-dev',
      cluster_code: 'k8s-dev',
      environment: 'dev',
      description: '',
      deployment_mode: DeploymentMode.SEPARATED,
      infra_type: 'kubernetes_session',
      version: '3.1.0',
      status: ClusterStatus.RUNNING,
      install_dir: '',
      config: {
        kubernetes: {
          deployment_mode: 'separated',
          master_workload_name: 'dev-master',
          worker_workload_name: 'dev-worker',
          master_replicas: 1,
          worker_replicas: 1,
        },
      },
      node_count: 2,
      online_nodes: 2,
      created_at: '2026-11-28T00:00:00Z',
      updated_at: '2026-11-28T00:00:00Z',
    };

    render(
      <NextIntlClientProvider locale='zh' messages={zhMessages}>
        <K8sNodesPanel
          clusterId={cluster.id}
          cluster={cluster}
          clusterName={cluster.name}
          clusterEnvironment={cluster.environment}
        />
      </NextIntlClientProvider>,
    );

    await screen.findByText('dev-worker-0');

    fireEvent.click(screen.getByTestId('k8s-scale-open'));
    fireEvent.change(screen.getByLabelText(zhMessages.cluster.roles.worker), {
      target: {value: '2'},
    });
    fireEvent.click(screen.getByTestId('k8s-scale-submit'));
    await waitFor(() => {
      expect(scaleK8s).toHaveBeenCalledWith(22, 'worker', 2);
    });
    expect(screen.queryByTestId('k8s-prod-confirm-dialog')).toBeNull();

    fireEvent.click(screen.getByTestId('k8s-rollout-open'));
    fireEvent.click(screen.getByTestId('k8s-rollout-submit'));
    await waitFor(() => {
      expect(rolloutRestartK8s).toHaveBeenCalledWith(22, 'worker');
    });
    expect(screen.queryByTestId('k8s-prod-confirm-dialog')).toBeNull();
  });
});
