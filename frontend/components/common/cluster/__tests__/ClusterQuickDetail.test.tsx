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
import {beforeEach, describe, expect, it, vi} from 'vitest';
import zh from '@/lib/i18n/locales/zh.json';
import {
  ClusterStatus,
  DeploymentMode,
  NodeRole,
  NodeStatus,
  type ClusterInfo,
} from '@/lib/services/cluster/types';
import {ClusterQuickDetail} from '../ClusterQuickDetail';

const mockPush = vi.hoisted(() => vi.fn());

vi.mock('next/navigation', () => ({
  useRouter: () => ({push: mockPush}),
}));

const getClusterSafe = vi.hoisted(() => vi.fn());
const getClusterStatusSafe = vi.hoisted(() => vi.fn());
const getNodesSafe = vi.hoisted(() => vi.fn());
const getClusterOverviewSafe = vi.hoisted(() => vi.fn());

vi.mock('@/lib/services', () => ({
  default: {
    cluster: {
      getClusterSafe,
      getClusterStatusSafe,
      getNodesSafe,
    },
    monitoring: {
      getClusterOverviewSafe,
    },
  },
}));

vi.mock('../K8sUpgradeImageDialog', () => ({
  K8sUpgradeImageDialog: () => null,
}));

function makeK8sCluster(overrides: Partial<ClusterInfo> = {}): ClusterInfo {
  return {
    id: 14,
    name: 'e2e-sess',
    cluster_code: 'e2esess',
    description: '',
    infra_type: 'kubernetes_session',
    deployment_mode: DeploymentMode.SEPARATED,
    version: '3.1.0',
    status: ClusterStatus.RUNNING,
    install_dir: '',
    config: {
      kubernetes: {
        image: 'apache/seatunnel:3.1.0-e2e-upgrade',
        namespace: 'seatunnel-e2e-session',
      },
    },
    node_count: 2,
    online_nodes: 2,
    health_status: 'healthy',
    created_at: '2026-11-28T00:00:00Z',
    updated_at: '2026-11-28T00:00:00Z',
    ...overrides,
  };
}

describe('ClusterQuickDetail', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    getClusterOverviewSafe.mockResolvedValue({
      success: true,
      data: {stats: {active_alerts_1h: 0}},
    });
  });

  it('renders K8s pod nodes from cluster status when getNodesSafe returns empty', async () => {
    const k8sCluster = makeK8sCluster();
    getClusterSafe.mockResolvedValue({success: true, data: k8sCluster});
    getNodesSafe.mockResolvedValue({success: true, data: []});
    getClusterStatusSafe.mockResolvedValue({
      success: true,
      data: {
        cluster_id: 14,
        cluster_name: 'e2e-sess',
        status: ClusterStatus.RUNNING,
        health_status: 'healthy',
        total_nodes: 2,
        online_nodes: 2,
        offline_nodes: 0,
        nodes: [
          {
            node_id: 0,
            host_id: 15,
            host_name: 'e2esess-master-0',
            host_ip: '192.168.194.15',
            role: NodeRole.MASTER,
            status: NodeStatus.RUNNING,
            is_online: true,
            process_pid: 0,
            process_status: 'running',
          },
          {
            node_id: 0,
            host_id: 15,
            host_name: 'e2esess-worker-0',
            host_ip: '192.168.194.16',
            role: NodeRole.WORKER,
            status: NodeStatus.RUNNING,
            is_online: true,
            process_pid: 0,
            process_status: 'running',
          },
        ],
      },
    });

    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <ClusterQuickDetail
          cluster={k8sCluster}
          operatingAction={null}
          onEdit={vi.fn()}
          onLifecycle={vi.fn()}
          onDelete={vi.fn()}
        />
      </NextIntlClientProvider>,
    );

    const list = await screen.findByTestId('cluster-quick-nodes');
    expect(within(list).getByText('e2esess-master-0')).toBeInTheDocument();
    expect(within(list).getByText('192.168.194.15')).toBeInTheDocument();
    expect(within(list).getByText('e2esess-worker-0')).toBeInTheDocument();
    expect(within(list).getByText('192.168.194.16')).toBeInTheDocument();
    expect(within(list).getByText(zh.cluster.roles.master)).toBeInTheDocument();
    expect(within(list).getByText(zh.cluster.roles.worker)).toBeInTheDocument();
    expect(screen.queryByText(zh.cluster.noNodes)).not.toBeInTheDocument();
  });

  it('shows empty nodes label for K8s Session when both node list and status nodes are empty', async () => {
    const emptySessionCluster = makeK8sCluster({
      id: 12,
      name: 'empty-session',
      infra_type: 'kubernetes_session',
      node_count: 0,
      online_nodes: 0,
    });
    getClusterSafe.mockResolvedValue({success: true, data: emptySessionCluster});
    getNodesSafe.mockResolvedValue({success: true, data: []});
    getClusterStatusSafe.mockResolvedValue({
      success: true,
      data: {
        cluster_id: 12,
        cluster_name: 'empty-session',
        status: ClusterStatus.RUNNING,
        health_status: 'healthy',
        total_nodes: 0,
        online_nodes: 0,
        offline_nodes: 0,
        nodes: [],
      },
    });

    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <ClusterQuickDetail
          cluster={emptySessionCluster}
          operatingAction={null}
          onEdit={vi.fn()}
          onLifecycle={vi.fn()}
          onDelete={vi.fn()}
        />
      </NextIntlClientProvider>,
    );

    await waitFor(() => {
      expect(screen.getByText(zh.cluster.noNodes)).toBeInTheDocument();
    });
    expect(screen.queryByTestId('cluster-quick-nodes')).not.toBeInTheDocument();
  });

  it('renders ready template summary and routes template actions to template drawer URL without 0/0 nodes', async () => {
    const appTemplate = makeK8sCluster({
      id: 13,
      name: 'st-app',
      infra_type: 'kubernetes_application_template',
      node_count: 0,
      online_nodes: 0,
      config: {
        kubernetes_application: {
          image: 'apache/seatunnel:2.3.13',
          namespace: 'seatunnel-app-ns',
          config_source: {mode: 'image_default'},
        },
      },
    });
    getClusterSafe.mockResolvedValue({success: true, data: appTemplate});
    getNodesSafe.mockResolvedValue({success: true, data: []});
    getClusterStatusSafe.mockResolvedValue({
      success: true,
      data: {
        cluster_id: 13,
        cluster_name: 'st-app',
        status: ClusterStatus.STOPPED,
        health_status: 'healthy',
        total_nodes: 0,
        online_nodes: 0,
        offline_nodes: 0,
        nodes: [],
      },
    });

    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <ClusterQuickDetail
          cluster={appTemplate}
          operatingAction={null}
          onEdit={vi.fn()}
          onLifecycle={vi.fn()}
          onDelete={vi.fn()}
        />
      </NextIntlClientProvider>,
    );

    const summary = await screen.findByTestId('cluster-quick-template-summary');
    expect(summary).toBeInTheDocument();
    expect(screen.getByText(zh.cluster.k8s.appTemplateReadyStatus)).toBeInTheDocument();
    expect(screen.getByText('seatunnel-app-ns')).toBeInTheDocument();
    expect(screen.getByText('apache/seatunnel:2.3.13')).toBeInTheDocument();
    expect(screen.queryByText(zh.cluster.noNodes)).not.toBeInTheDocument();
    expect(screen.queryByTestId('cluster-quick-upgrade')).not.toBeInTheDocument();
    expect(screen.queryByTestId('cluster-quick-nodes')).not.toBeInTheDocument();

    fireEvent.click(screen.getByTestId('cluster-quick-open-console'));
    fireEvent.click(
      screen.getByRole('button', {name: zh.cluster.k8s.appRunsTitle}),
    );
    fireEvent.click(
      screen.getByRole('button', {name: zh.cluster.stxJavaProxy.title}),
    );
    fireEvent.click(
      screen.getByRole('button', {name: zh.cluster.detailTabs.configs}),
    );
    fireEvent.click(
      screen.getByRole('button', {name: zh.cluster.detailTabs.plugins}),
    );

    expect(mockPush).toHaveBeenCalledWith(
      '/clusters?scope=app_templates&template=13&panel=overview',
    );
    expect(mockPush).toHaveBeenCalledWith(
      '/clusters?scope=app_templates&template=13&panel=runs',
    );
    expect(mockPush).toHaveBeenCalledWith(
      '/clusters?scope=app_templates&template=13&panel=proxy',
    );
    expect(mockPush).toHaveBeenCalledWith(
      '/clusters?scope=app_templates&template=13&panel=configs',
    );
    expect(mockPush).not.toHaveBeenCalledWith('/clusters/13');
  });

  it('routes parent template button on ephemeral instance quick detail to template drawer URL', async () => {
    const appInstance = makeK8sCluster({
      id: 22,
      name: 'st-app-run-1',
      infra_type: 'kubernetes_application_instance',
      parent_cluster_id: 13,
      node_count: 0,
      online_nodes: 0,
    });
    getClusterSafe.mockResolvedValue({success: true, data: appInstance});
    getNodesSafe.mockResolvedValue({success: true, data: []});
    getClusterStatusSafe.mockResolvedValue({
      success: true,
      data: {
        cluster_id: 22,
        cluster_name: 'st-app-run-1',
        status: ClusterStatus.RUNNING,
        health_status: 'healthy',
        total_nodes: 0,
        online_nodes: 0,
        offline_nodes: 0,
        nodes: [],
      },
    });

    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <ClusterQuickDetail
          cluster={appInstance}
          operatingAction={null}
          onEdit={vi.fn()}
          onLifecycle={vi.fn()}
          onDelete={vi.fn()}
        />
      </NextIntlClientProvider>,
    );

    const parentBtn = await screen.findByRole('button', {
      name: `${zh.cluster.k8s.appParentTemplate} #13`,
    });
    fireEvent.click(parentBtn);
    expect(mockPush).toHaveBeenCalledWith(
      '/clusters?scope=app_templates&template=13&panel=overview',
    );
    expect(
      screen.getByText(zh.cluster.k8s.appInstanceNoRuntimePodsHint),
    ).toBeInTheDocument();
  });
});
