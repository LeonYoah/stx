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
import {setUserTimezonePreference} from '@/lib/timezone';
import {AttentionStrip} from '@/components/common/dashboard/AttentionStrip';
import {ClusterTab} from '@/components/common/dashboard/ClusterTab';
import {HostsTab} from '@/components/common/dashboard/HostsTab';
import {ClusterEmbeddedMonitoring} from '@/components/common/cluster/detail/ClusterEmbeddedMonitoring';
import {HostEmbeddedMonitoring} from '@/components/common/host/HostEmbeddedMonitoring';
import {
  ObjectObservabilitySheet,
  type ObservabilitySheetTarget,
} from '@/components/common/observability/ObjectObservabilitySheet';
import {
  ClusterStatus,
  DeploymentMode,
  HealthStatus,
  NodeRole,
  NodeStatus,
  type ClusterInfo,
} from '@/lib/services/cluster/types';
import {
  AgentStatus,
  HostStatus,
  HostType,
  type HostInfo,
} from '@/lib/services/host/types';

const mocks = vi.hoisted(() => ({
  getClusters: vi.fn(),
  getClustersDetail: vi.fn(),
  getHosts: vi.fn(),
  getAlertInstances: vi.fn(),
  getClusterK8sResources: vi.fn(),
  listK8sApplications: vi.fn(),
  getClustersSafe: vi.fn(),
  getNodeLogsSafe: vi.fn(),
  getK8sPodLogs: vi.fn(),
  getJob: vi.fn(),
}));

vi.mock('@/lib/services/dashboard', () => ({
  HomeService: {
    getClusters: mocks.getClusters,
    getClustersDetail: mocks.getClustersDetail,
    getHosts: mocks.getHosts,
  },
}));

vi.mock('@/lib/services', () => ({
  default: {
    monitoring: {
      getAlertInstances: mocks.getAlertInstances,
      getClusterK8sResources: mocks.getClusterK8sResources,
    },
    cluster: {
      listK8sApplications: mocks.listK8sApplications,
      getClustersSafe: mocks.getClustersSafe,
      getNodeLogsSafe: mocks.getNodeLogsSafe,
      getK8sPodLogs: mocks.getK8sPodLogs,
    },
    sync: {
      getJob: mocks.getJob,
    },
  },
}));

const wrap = (ui: React.ReactNode) =>
  render(
    <NextIntlClientProvider locale='zh' messages={zh}>
      {ui}
    </NextIntlClientProvider>,
  );

const baseCluster: ClusterInfo = {
  id: 7,
  name: 'prod-baremetal',
  description: '',
  deployment_mode: DeploymentMode.SEPARATED,
  infra_type: 'bare_metal',
  version: '2.3.13',
  status: ClusterStatus.RUNNING,
  health_status: HealthStatus.HEALTHY,
  install_dir: '/opt/seatunnel',
  config: {},
  node_count: 2,
  online_nodes: 2,
  created_at: '2026-12-01T00:00:00Z',
  updated_at: '2026-12-01T00:00:00Z',
};

describe('Global observability linking flows', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('AttentionStrip alert items carry cluster_id and firing status to monitoring', () => {
    wrap(
      <AttentionStrip
        items={[
          {
            kind: 'alert',
            severity: 'critical',
            title: 'Heap 高水位',
            detail: 'prod-baremetal',
            cluster_id: '7',
            alert_id: 'a-1',
            at: '2026-12-10T10:00:00Z',
            viewable: true,
          },
        ]}
        jobHref={() => '/workbench'}
      />,
    );

    const link = screen.getByRole('link');
    expect(link).toHaveAttribute(
      'href',
      '/monitoring?tab=alerts&cluster_id=7&status=firing',
    );
  });

  it('ClusterEmbeddedMonitoring renders bare-metal dashboard link, clickable peak tile, and TSDB empty link', async () => {
    const onOpenSheet = vi.fn();
    mocks.getClusters.mockResolvedValueOnce({
      source: 'prometheus',
      range: '1h',
      start_ms: 1700000000000,
      end_ms: 1700003600000,
      step_seconds: 60,
      cell_seconds: 300,
      clusters: [],
      nodes: [
        {
          cluster_id: 7,
          cluster_name: 'prod-baremetal',
          node_id: 11,
          instance: '10.0.0.1:5801',
          role: 'master',
          status: 'running',
          agent_online: true,
          heap_percent: 84,
          cpu_cores: 1.5,
        },
      ],
      signals: null,
      series: [
        {
          key: 'heap',
          label: '10.0.0.1:5801',
          points: [
            [1700000000000, 72],
            [1700003600000, 84],
          ],
        },
      ],
    });

    wrap(
      <ClusterEmbeddedMonitoring
        cluster={baseCluster}
        nodes={[
          {
            id: 11,
            cluster_id: 7,
            host_id: 2,
            host_name: 'node-a',
            host_ip: '10.0.0.1',
            role: NodeRole.MASTER,
            status: NodeStatus.RUNNING,
            install_dir: '/opt/seatunnel',
            hazelcast_port: 5801,
            api_port: 8080,
            worker_port: 0,
            process_pid: 1234,
            process_status: 'running',
            created_at: '2026-12-01T00:00:00Z',
            updated_at: '2026-12-01T00:00:00Z',
          },
        ]}
        onOpenSheet={onOpenSheet}
      />,
    );

    const dashboardLink = await screen.findByTestId(
      'cluster-embedded-dashboard-link',
    );
    expect(dashboardLink).toHaveAttribute(
      'href',
      '/dashboard?tab=cluster&cluster=7&range=1h',
    );

    const peakTile = await screen.findByTestId('cluster-peak-memory-tile');
    fireEvent.click(peakTile);
    expect(onOpenSheet).toHaveBeenCalledWith(
      expect.objectContaining({
        view: 'node',
        clusterId: 7,
        node: '10.0.0.1:5801',
        metric: 'mem',
      }),
    );
  });

  it('ClusterEmbeddedMonitoring shows TSDB unavailable empty state linking to platform status', async () => {
    mocks.getClusters.mockResolvedValueOnce({
      source: 'none',
      reason: 'prometheus_unavailable',
      range: '1h',
      start_ms: 0,
      end_ms: 0,
      step_seconds: 60,
      cell_seconds: 300,
      clusters: [],
      nodes: [],
      signals: null,
      series: [],
    });

    wrap(<ClusterEmbeddedMonitoring cluster={baseCluster} nodes={[]} />);

    const link = await screen.findByTestId('obs-empty-platform-link');
    expect(link).toHaveAttribute('href', '/dashboard?tab=platform');
  });

  it('ClusterEmbeddedMonitoring adapts for K8s App template with jobs dashboard link', async () => {
    mocks.listK8sApplications.mockResolvedValueOnce([]);
    const tplCluster: ClusterInfo = {
      ...baseCluster,
      id: 19,
      name: 'app-tpl-1',
      infra_type: 'kubernetes_application_template',
    };

    wrap(<ClusterEmbeddedMonitoring cluster={tplCluster} nodes={[]} />);

    const link = await screen.findByTestId('cluster-embedded-dashboard-link');
    expect(link).toHaveAttribute('href', '/dashboard?tab=jobs&cluster=19');
    expect(await screen.findByTestId('obs-empty-no_runs')).toBeInTheDocument();
  });

  it('ObjectObservabilitySheet transitions from alerts to node trend with back-to-alerts continuity', async () => {
    mocks.getAlertInstances.mockResolvedValueOnce({
      generated_at: '2026-12-10T10:00:00Z',
      page: 1,
      page_size: 50,
      total: 1,
      stats: {
        firing: 1,
        resolved: 0,
        closed: 0,
        critical: 1,
        warning: 0,
        acknowledged: 0,
        silenced: 0,
      },
      alerts: [
        {
          alert_id: 'alert-42',
          source_type: 'metric',
          cluster_id: '7',
          cluster_name: 'prod-baremetal',
          severity: 'critical',
          alert_name: 'JVM Heap 过高',
          rule_key: 'jvm_heap_high',
          summary: '10.0.0.1:5801 堆内存 89%',
          description: '',
          status: 'firing',
          lifecycle_status: 'firing',
          handling_status: 'pending',
          created_at: '2026-12-10T09:50:00Z',
          firing_at: '2026-12-10T09:50:00Z',
          last_seen_at: '2026-12-10T10:00:00Z',
          source_ref: {hostname: '10.0.0.1:5801'},
        },
      ],
    });
    mocks.getClusters.mockResolvedValue({
      source: 'prometheus',
      range: '1h',
      start_ms: 1700000000000,
      end_ms: 1700003600000,
      step_seconds: 60,
      cell_seconds: 300,
      clusters: [],
      nodes: [],
      signals: null,
      series: [
        {
          key: 'heap',
          label: '10.0.0.1:5801',
          points: [[1700000000000, 89]],
        },
      ],
    });
    mocks.getClustersDetail.mockResolvedValue({
      source: 'prometheus',
      range: '1h',
      start_ms: 1700000000000,
      end_ms: 1700003600000,
      step_seconds: 60,
      group: 'jvm',
      panels: [],
      events: [],
    });

    const target: ObservabilitySheetTarget = {
      view: 'alerts',
      clusterId: 7,
      clusterName: 'prod-baremetal',
    };
    wrap(
      <ObjectObservabilitySheet
        open
        target={target}
        onOpenChange={() => undefined}
      />,
    );

    const viewNodeBtn = await screen.findByTestId(
      'obs-alert-node-trend-alert-42',
    );
    fireEvent.click(viewNodeBtn);

    const backBtn = await screen.findByTestId('obs-sheet-back-to-alerts');
    const dashLink = await screen.findByTestId('obs-sheet-open-dashboard');
    expect(dashLink).toHaveAttribute(
      'href',
      '/dashboard?tab=cluster&cluster=7&node=10.0.0.1%3A5801&range=1h&focus=mem',
    );

    fireEvent.click(backBtn);
    await waitFor(() => {
      expect(screen.getByTestId('obs-sheet-alerts-list')).toBeInTheDocument();
    });
  });

  it('ObjectObservabilitySheet host view exposes host detail and host dashboard links', async () => {
    mocks.getHosts.mockResolvedValueOnce({
      source: 'prometheus',
      range: '1h',
      step_seconds: 60,
      start_ms: 1700000000000,
      end_ms: 1700003600000,
      hosts: [
        {
          id: 5,
          name: 'worker-host-1',
          ip: '10.0.0.5',
          host_type: 'bare_metal',
          agent_status: 'online',
          cpu_cores: 8,
          total_memory_bytes: 16 * 1024 ** 3,
          metrics_supported: true,
          panels: [
            {
              key: 'fs_used',
              unit: 'percent',
              series: [{instance: '10.0.0.5', label: '/', points: [[1700000000000, 74]]}],
            },
          ],
        },
      ],
    });

    wrap(
      <ObjectObservabilitySheet
        open
        target={{view: 'host', hostId: 5, hostName: 'worker-host-1', clusterId: 7}}
        onOpenChange={() => undefined}
      />,
    );

    expect(
      await screen.findByTestId('obs-sheet-open-host-detail'),
    ).toHaveAttribute('href', '/hosts/5');
    expect(screen.getByTestId('obs-sheet-open-dashboard')).toHaveAttribute(
      'href',
      '/dashboard?tab=hosts&host=5&cluster=7&range=1h&focus=disk',
    );
  });

  it('ObjectObservabilitySheet node view renders memory and CPU panels on a single page without tabs', async () => {
    mocks.getClusters.mockResolvedValueOnce({
      source: 'prometheus',
      range: '1h',
      start_ms: 1700000000000,
      end_ms: 1700003600000,
      step_seconds: 60,
      cell_seconds: 300,
      clusters: [],
      nodes: [],
      signals: null,
      series: [
        {
          key: 'heap',
          label: '10.0.0.1:5801',
          points: [[1700000000000, 65]],
        },
        {
          key: 'cpu',
          label: '10.0.0.1:5801',
          points: [[1700000000000, 1.25]],
        },
      ],
    });
    mocks.getClustersDetail.mockResolvedValueOnce({
      source: 'prometheus',
      range: '1h',
      start_ms: 1700000000000,
      end_ms: 1700003600000,
      step_seconds: 60,
      group: 'jvm',
      panels: [],
      events: [],
    });

    wrap(
      <ObjectObservabilitySheet
        open
        target={{
          view: 'node',
          clusterId: 7,
          clusterName: 'prod-baremetal',
          node: '10.0.0.1:5801',
          nodeId: 11,
        }}
        onOpenChange={() => undefined}
      />,
    );

    expect(
      await screen.findByTestId('obs-sheet-node-memory-chart'),
    ).toBeInTheDocument();
    expect(
      screen.getByTestId('obs-sheet-node-cpu-chart'),
    ).toBeInTheDocument();
    expect(screen.queryByTestId('obs-sheet-tab-trend')).not.toBeInTheDocument();
    expect(screen.queryByTestId('obs-sheet-tab-logs')).not.toBeInTheDocument();
  });

  it('ObjectObservabilitySheet displays actual bytes and switches between percent and actual mode', async () => {
    mocks.getClusters.mockResolvedValueOnce({
      source: 'prometheus',
      range: '1h',
      start_ms: 1700000000000,
      end_ms: 1700003600000,
      step_seconds: 60,
      cell_seconds: 300,
      clusters: [],
      nodes: [
        {
          cluster_id: 53,
          cluster_name: 'k8s-sess',
          node_id: 1,
          instance: 'pod-0',
          role: 'hybrid',
          status: 'running',
          agent_online: false,
          heap_percent: 50,
          heap_used_bytes: 512 * 1024 * 1024,
          heap_max_bytes: 768 * 1024 * 1024,
        },
      ],
      signals: null,
      series: [
        {
          key: 'container_mem',
          label: 'pod-0',
          points: [[1700000000000, 91]],
        },
        {
          key: 'heap',
          label: 'pod-0',
          points: [[1700000000000, 50]],
        },
        {
          key: 'container_mem_bytes',
          label: 'pod-0',
          points: [[1700000000000, 930 * 1024 * 1024]],
        },
        {
          key: 'container_mem_limit_bytes',
          label: 'pod-0',
          points: [[1700000000000, 1024 * 1024 * 1024]],
        },
        {
          key: 'heap_used_bytes',
          label: 'pod-0',
          points: [[1700000000000, 512 * 1024 * 1024]],
        },
        {
          key: 'heap_max_bytes',
          label: 'pod-0',
          points: [[1700000000000, 768 * 1024 * 1024]],
        },
      ],
    });
    mocks.getClustersDetail.mockResolvedValueOnce({
      source: 'prometheus',
      range: '1h',
      start_ms: 1700000000000,
      end_ms: 1700003600000,
      step_seconds: 60,
      group: 'jvm',
      panels: [],
      events: [],
    });

    wrap(
      <ObjectObservabilitySheet
        open
        target={{
          view: 'node',
          clusterId: 53,
          clusterName: 'k8s-sess',
          node: 'pod-0',
          isKubernetes: true,
          podName: 'pod-0',
          restarts: 1,
          k8sResource: {
            pod_name: 'pod-0',
            namespace: 'default',
            container: 'seatunnel',
            node_name: 'worker-0',
            cpu_usage_cores: 0.02,
            cpu_limit_cores: 1,
            memory_working_set_bytes: 930 * 1024 * 1024,
            memory_limit_bytes: 1024 * 1024 * 1024,
          },
        }}
        onOpenChange={() => undefined}
      />,
    );

    expect(await screen.findByText('930 MB / 1.0 GB')).toBeInTheDocument();
    expect(screen.getByText('512 MB / 768 MB')).toBeInTheDocument();

    const modeSwitch = screen.getByRole('group', {name: '内存维度'});
    fireEvent.click(within(modeSwitch).getByRole('button', {name: '实际值'}));

    const memSection = screen.getByTestId('obs-sheet-node-memory-chart');
    expect(
      within(memSection).getByRole('button', {name: '容器限额'}),
    ).toBeInTheDocument();
    expect(
      within(memSection).getByRole('button', {name: 'JVM 堆上限'}),
    ).toBeInTheDocument();
    expect(
      within(memSection).getByRole('cell', {name: '930 MB'}),
    ).toBeInTheDocument();
    expect(
      within(memSection).getByRole('cell', {name: '1.0 GB'}),
    ).toBeInTheDocument();
  });

  it('ObjectObservabilitySheet node view shows waiting empty state instead of falling back to other nodes', async () => {
    mocks.getClusters.mockResolvedValueOnce({
      source: 'prometheus',
      range: '1h',
      start_ms: 1700000000000,
      end_ms: 1700003600000,
      step_seconds: 60,
      cell_seconds: 300,
      clusters: [],
      nodes: [],
      signals: null,
      series: [
        {
          key: 'heap',
          label: '10.0.0.99:5801',
          points: [[1700000000000, 77]],
        },
      ],
    });
    mocks.getClustersDetail.mockResolvedValueOnce({
      source: 'prometheus',
      range: '1h',
      start_ms: 1700000000000,
      end_ms: 1700003600000,
      step_seconds: 60,
      group: 'jvm',
      panels: [],
      events: [],
    });

    wrap(
      <ObjectObservabilitySheet
        open
        target={{
          view: 'node',
          clusterId: 7,
          clusterName: 'prod-baremetal',
          node: '10.0.0.2:5801',
          nodeId: 12,
        }}
        onOpenChange={() => undefined}
      />,
    );

    expect(
      await screen.findByTestId('obs-empty-waiting_samples'),
    ).toBeInTheDocument();
    expect(
      screen.queryByTestId('obs-sheet-node-memory-chart'),
    ).not.toBeInTheDocument();
  });

  it('ObjectObservabilitySheet host view prioritizes exact hostId over earlier fuzzy name matches', async () => {
    mocks.getHosts.mockResolvedValueOnce({
      source: 'prometheus',
      range: '1h',
      step_seconds: 60,
      start_ms: 1700000000000,
      end_ms: 1700003600000,
      hosts: [
        {
          id: 5,
          name: 'worker-10',
          ip: '10.0.0.10',
          host_type: 'bare_metal',
          agent_status: 'online',
          cpu_cores: 8,
          total_memory_bytes: 16 * 1024 ** 3,
          metrics_supported: true,
          panels: [
            {
              key: 'fs_used',
              unit: 'percent',
              series: [{instance: '10.0.0.10', label: '/', points: [[1700000000000, 88]]}],
            },
          ],
        },
        {
          id: 12,
          name: 'worker-1',
          ip: '10.0.0.1',
          host_type: 'bare_metal',
          agent_status: 'online',
          cpu_cores: 8,
          total_memory_bytes: 16 * 1024 ** 3,
          metrics_supported: true,
          panels: [
            {
              key: 'fs_used',
              unit: 'percent',
              series: [{instance: '10.0.0.1', label: '/', points: [[1700000000000, 31]]}],
            },
          ],
        },
      ],
    });

    wrap(
      <ObjectObservabilitySheet
        open
        target={{view: 'host', hostId: 12, hostName: 'worker-1', clusterId: 7}}
        onOpenChange={() => undefined}
      />,
    );

    expect(
      await screen.findByTestId('obs-sheet-open-host-detail'),
    ).toHaveAttribute('href', '/hosts/12');
    expect(screen.getByText('31%')).toBeInTheDocument();
    expect(screen.queryByText('88%')).not.toBeInTheDocument();
  });

  it('HostEmbeddedMonitoring separates CPU and memory into unit-compatible charts and keeps all series', async () => {
    mocks.getClustersSafe.mockResolvedValue({
      success: true,
      data: {clusters: []},
    });
    mocks.getClusters.mockResolvedValue({
      source: 'prometheus',
      range: '1h',
      start_ms: 1700000000000,
      end_ms: 1700003600000,
      step_seconds: 60,
      cell_seconds: 300,
      clusters: [],
      nodes: [],
      signals: null,
      series: [],
    });
    mocks.getAlertInstances.mockResolvedValue({
      generated_at: '2026-12-10T10:00:00Z',
      page: 1,
      page_size: 50,
      total: 0,
      stats: {
        firing: 0,
        resolved: 0,
        closed: 0,
        critical: 0,
        warning: 0,
        acknowledged: 0,
        silenced: 0,
      },
      alerts: [],
    });
    mocks.getHosts.mockResolvedValueOnce({
      source: 'prometheus',
      range: '1h',
      step_seconds: 60,
      start_ms: 1700000000000,
      end_ms: 1700003600000,
      hosts: [
        {
          id: 5,
          name: 'worker-host-1',
          ip: '10.0.0.5',
          host_type: 'bare_metal',
          agent_status: 'online',
          cpu_cores: 8,
          total_memory_bytes: 16 * 1024 ** 3,
          metrics_supported: true,
          panels: [
            {
              key: 'cpu',
              unit: 'percent',
              series: [
                {instance: '10.0.0.5', label: 'user', points: [[1700000000000, 42]]},
                {instance: '10.0.0.5', label: 'system', points: [[1700000000000, 12]]},
              ],
            },
            {
              key: 'memory',
              unit: 'bytes',
              series: [
                {instance: '10.0.0.5', label: 'available', points: [[1700000000000, 8 * 1024 ** 3]]},
                {instance: '10.0.0.5', label: 'used', points: [[1700000000000, 6 * 1024 ** 3]]},
              ],
            },
          ],
        },
      ],
    });

    const host: HostInfo = {
      id: 5,
      name: 'worker-host-1',
      host_type: HostType.BARE_METAL,
      description: '',
      ip_address: '10.0.0.5',
      status: HostStatus.CONNECTED,
      agent_status: AgentStatus.INSTALLED,
      cpu_usage: 0,
      memory_usage: 0,
      disk_usage: 0,
      is_online: true,
      last_check: null,
      cpu_cores: 8,
      total_memory: 16 * 1024 ** 3,
      total_disk: 100 * 1024 ** 3,
      created_at: '2026-12-01T00:00:00Z',
      updated_at: '2026-12-01T00:00:00Z',
    };

    wrap(<HostEmbeddedMonitoring host={host} />);

    const cpuChart = await screen.findByTestId('host-chart-cpu');
    const memChart = screen.getByTestId('host-chart-memory');
    expect(within(cpuChart).getByTitle('user')).toBeInTheDocument();
    expect(within(cpuChart).getByTitle('system')).toBeInTheDocument();
    expect(within(cpuChart).queryByTitle('used')).not.toBeInTheDocument();
    expect(within(memChart).getByTitle('available')).toBeInTheDocument();
    expect(within(memChart).getByTitle('used')).toBeInTheDocument();
  });

  it('ClusterEmbeddedMonitoring counts only completed template runs as succeeded and shows unknown when K8s snapshot is null', async () => {
    vi.useFakeTimers({toFake: ['Date']});
    try {
      const fixedNow = '2027-01-01T03:09:00Z';
      vi.setSystemTime(new Date(fixedNow));
      mocks.listK8sApplications.mockResolvedValueOnce([
        {
          cluster_id: 19,
          name: 'app-run-1',
          namespace: 'st-apps',
          status: 'RUNNING',
          phase: 'Running',
          started_at: fixedNow,
        },
        {
          cluster_id: 19,
          name: 'app-run-2',
          namespace: 'st-apps',
          status: 'CANCELED',
          phase: 'Canceled',
          started_at: fixedNow,
        },
        {
          cluster_id: 19,
          name: 'app-run-3',
          namespace: 'st-apps',
          status: 'COMPLETED',
          phase: 'Completed',
          started_at: fixedNow,
        },
      ]);
      const tplCluster: ClusterInfo = {
        ...baseCluster,
        id: 19,
        name: 'app-tpl-1',
        infra_type: 'kubernetes_application_template',
      };

      const {unmount} = wrap(
        <ClusterEmbeddedMonitoring cluster={tplCluster} nodes={[]} />,
      );

      const succeededBtn = await screen.findByRole('button', {
        name: /Highlight 成功/,
      });
      expect(within(succeededBtn).getByTitle('1')).toBeInTheDocument();
      expect(
        screen.queryByRole('button', {name: /Highlight 失败/}),
      ).not.toBeInTheDocument();
      unmount();

      mocks.getClusters.mockResolvedValueOnce({
        source: 'prometheus',
        range: '1h',
        start_ms: 1700000000000,
        end_ms: 1700003600000,
        step_seconds: 60,
        cell_seconds: 300,
        clusters: [],
        nodes: [],
        signals: null,
        series: [
          {
            key: 'heap',
            label: 'stsession-master-0',
            points: [[1700000000000, 40]],
          },
        ],
      });
      mocks.getClusterK8sResources.mockRejectedValueOnce(new Error('timeout'));

      const sessionCluster: ClusterInfo = {
        ...baseCluster,
        id: 21,
        name: 'k8s-session',
        infra_type: 'kubernetes_session',
      };

      wrap(<ClusterEmbeddedMonitoring cluster={sessionCluster} nodes={[]} />);

      expect(await screen.findByText('未知')).toBeInTheDocument();
      expect(screen.queryByText('正常')).not.toBeInTheDocument();
    } finally {
      vi.useRealTimers();
    }
  });

  it.each([
    '2027-01-01T02:45:00Z',
    '2027-01-01T03:09:00Z',
    '2027-01-01T03:18:00Z',
    '2026-10-15T00:05:00Z',
  ])(
    'ClusterEmbeddedMonitoring preserves latest 24h template bucket at %s',
    async (fixedNow) => {
      vi.useFakeTimers({toFake: ['Date']});
      setUserTimezonePreference('UTC');
      try {
        vi.setSystemTime(new Date(fixedNow));
        mocks.listK8sApplications.mockResolvedValueOnce([
          {
            cluster_id: 19,
            name: 'app-run-ok',
            namespace: 'st-apps',
            status: 'COMPLETED',
            phase: 'Completed',
            started_at: fixedNow,
          },
        ]);
        const tplCluster: ClusterInfo = {
          ...baseCluster,
          id: 19,
          name: 'app-tpl-1',
          infra_type: 'kubernetes_application_template',
        };
        const {container, unmount} = wrap(
          <ClusterEmbeddedMonitoring cluster={tplCluster} nodes={[]} />,
        );
        const succeededBtn = await screen.findByRole('button', {
          name: /Highlight 成功/,
        });
        expect(within(succeededBtn).getByTitle('1')).toBeInTheDocument();
        if (fixedNow.startsWith('2027-01-01')) {
          const text = container.textContent ?? '';
          expect(text).toContain('2026/12/31');
          expect(text).toContain('2027/01/01');
        }
        unmount();
      } finally {
        setUserTimezonePreference('');
        vi.useRealTimers();
      }
    },
  );

  it('ClusterTab filters chart series and node table rows by query.node', async () => {
    mocks.getClusters.mockResolvedValueOnce({
      source: 'prometheus',
      range: '1h',
      start_ms: 1700000000000,
      end_ms: 1700003600000,
      step_seconds: 60,
      cell_seconds: 300,
      clusters: [
        {
          id: 7,
          name: 'prod-baremetal',
          deployment_mode: 'separated',
          status: 'running',
          health: 'healthy',
          online_nodes: 2,
          total_nodes: 2,
          running_jobs: 1,
          active_alerts: 0,
        },
      ],
      nodes: [
        {
          cluster_id: 7,
          cluster_name: 'prod-baremetal',
          node_id: 11,
          instance: '10.0.0.1:5801',
          role: 'master',
          status: 'running',
          agent_online: true,
          heap_percent: 62,
          cpu_cores: 1.1,
        },
        {
          cluster_id: 7,
          cluster_name: 'prod-baremetal',
          node_id: 12,
          instance: '10.0.0.2:5801',
          role: 'worker',
          status: 'running',
          agent_online: true,
          heap_percent: 81,
          cpu_cores: 2.4,
        },
      ],
      signals: null,
      series: [
        {
          key: 'heap',
          label: '10.0.0.1:5801',
          cluster_id: 7,
          points: [[1700000000000, 62]],
        },
        {
          key: 'heap',
          label: '10.0.0.2:5801',
          cluster_id: 7,
          points: [[1700000000000, 81]],
        },
      ],
    });
    mocks.getClustersDetail.mockResolvedValue({
      source: 'prometheus',
      range: '1h',
      start_ms: 1700000000000,
      end_ms: 1700003600000,
      step_seconds: 60,
      group: 'jvm',
      panels: [],
      events: [],
    });

    wrap(
      <ClusterTab
        query={{
          tab: 'cluster',
          range: '1h',
          clusterId: 7,
          node: '10.0.0.2:5801',
          status: '',
          mode: '',
          source: '',
          q: '',
          sort: '',
          order: '',
          page: 1,
          listRange: '24h',
          start: undefined,
          end: undefined,
        }}
        update={() => undefined}
      />,
    );

    const heapFigure = await screen.findByRole('figure', {
      name: 'JVM 堆内存使用率',
    });
    await waitFor(() => {
      expect(heapFigure).toHaveTextContent('10.0.0.2:5801');
      expect(heapFigure).not.toHaveTextContent('10.0.0.1:5801');
    });
  });

  it('ClusterTab matches K8s Session service label when query.node is a pod name', async () => {
    mocks.getClusters.mockResolvedValueOnce({
      source: 'prometheus',
      range: '1h',
      start_ms: 1700000000000,
      end_ms: 1700003600000,
      step_seconds: 60,
      cell_seconds: 300,
      clusters: [
        {
          id: 53,
          name: 'k8s-session-prod',
          deployment_mode: 'hybrid',
          infra_type: 'kubernetes_session',
          status: 'running',
          health: 'healthy',
          online_nodes: 1,
          total_nodes: 1,
          running_jobs: 0,
          active_alerts: 0,
        },
      ],
      nodes: [
        {
          cluster_id: 53,
          cluster_name: 'k8s-session-prod',
          node_id: 2140064171,
          instance: 'seatunnelsession-master-hybrid-0',
          role: 'master/worker',
          status: 'running',
          agent_online: true,
          heap_percent: 18,
          cpu_cores: 0.03,
        },
      ],
      signals: null,
      series: [
        {
          key: 'heap',
          label: 'seatunnelsession',
          cluster_id: 53,
          points: [[1700000000000, 18]],
        },
        {
          key: 'heap',
          label: 'other-cluster-pod',
          cluster_id: 53,
          points: [[1700000000000, 42]],
        },
      ],
    });
    mocks.getClustersDetail.mockResolvedValue({
      source: 'prometheus',
      range: '1h',
      start_ms: 1700000000000,
      end_ms: 1700003600000,
      step_seconds: 60,
      group: 'jvm',
      panels: [],
      events: [],
    });

    wrap(
      <ClusterTab
        query={{
          tab: 'cluster',
          range: '1h',
          clusterId: 53,
          node: 'seatunnelsession-master-hybrid-0',
          status: '',
          mode: '',
          source: '',
          q: '',
          sort: '',
          order: '',
          page: 1,
          listRange: '24h',
          start: undefined,
          end: undefined,
        }}
        update={() => undefined}
      />,
    );

    const heapFigure = await screen.findByRole('figure', {
      name: 'JVM 堆内存使用率',
    });
    await waitFor(() => {
      expect(heapFigure).toHaveTextContent('seatunnelsession');
      expect(heapFigure).not.toHaveTextContent('other-cluster-pod');
    });
  });

  it('HostsTab filters numeric query.host strictly by host id', async () => {
    mocks.getHosts.mockResolvedValueOnce({
      source: 'prometheus',
      range: '1h',
      step_seconds: 60,
      start_ms: 1700000000000,
      end_ms: 1700003600000,
      hosts: [
        {
          id: 5,
          name: 'worker-alpha',
          ip: '10.0.0.5',
          host_type: 'bare_metal',
          agent_status: 'online',
          cpu_cores: 8,
          total_memory_bytes: 16 * 1024 ** 3,
          metrics_supported: true,
          panels: [],
        },
        {
          id: 19,
          name: 'worker-50',
          ip: '10.0.0.50',
          host_type: 'bare_metal',
          agent_status: 'online',
          cpu_cores: 8,
          total_memory_bytes: 16 * 1024 ** 3,
          metrics_supported: true,
          panels: [],
        },
      ],
    });

    wrap(
      <HostsTab
        query={{
          tab: 'hosts',
          range: '1h',
          clusterId: undefined,
          host: '5',
          status: '',
          mode: '',
          source: '',
          q: '',
          sort: '',
          order: '',
          page: 1,
          listRange: '24h',
          start: undefined,
          end: undefined,
        }}
        update={() => undefined}
      />,
    );

    expect(await screen.findByTestId('host-card-link-5')).toBeInTheDocument();
    expect(screen.queryByTestId('host-card-link-19')).not.toBeInTheDocument();
  });

  it('HostEmbeddedMonitoring shows agent-not-installed message for bare-metal hosts without an agent', async () => {
    mocks.getClustersSafe.mockResolvedValue({
      success: true,
      data: {clusters: []},
    });
    mocks.getClusters.mockResolvedValue({
      source: 'prometheus',
      range: '1h',
      start_ms: 1700000000000,
      end_ms: 1700003600000,
      step_seconds: 60,
      cell_seconds: 300,
      clusters: [],
      nodes: [],
      signals: null,
      series: [],
    });
    mocks.getAlertInstances.mockResolvedValue({
      generated_at: '2026-12-10T10:00:00Z',
      page: 1,
      page_size: 50,
      total: 0,
      stats: {
        firing: 0,
        resolved: 0,
        closed: 0,
        critical: 0,
        warning: 0,
        acknowledged: 0,
        silenced: 0,
      },
      alerts: [],
    });
    mocks.getHosts.mockResolvedValueOnce({
      source: 'prometheus',
      range: '1h',
      step_seconds: 60,
      start_ms: 1700000000000,
      end_ms: 1700003600000,
      hosts: [
        {
          id: 11,
          name: 'baremetal-no-agent',
          ip: '192.0.2.22',
          host_type: 'bare_metal',
          agent_status: 'not_installed',
          cpu_cores: 0,
          total_memory_bytes: 0,
          metrics_supported: false,
          panels: [],
        },
      ],
    });

    const host: HostInfo = {
      id: 11,
      name: 'baremetal-no-agent',
      host_type: HostType.BARE_METAL,
      description: '',
      ip_address: '192.0.2.22',
      status: HostStatus.OFFLINE,
      agent_status: AgentStatus.NOT_INSTALLED,
      cpu_usage: 0,
      memory_usage: 0,
      disk_usage: 0,
      is_online: false,
      last_check: null,
      created_at: '2026-12-01T00:00:00Z',
      updated_at: '2026-12-01T00:00:00Z',
    };

    wrap(<HostEmbeddedMonitoring host={host} />);

    const emptyCard = await screen.findByTestId('obs-empty-agent_not_installed');
    expect(emptyCard).toHaveTextContent('该主机未绑定 Agent，无主机指标');
  });
});
