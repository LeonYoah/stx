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
import {AttentionStrip} from '@/components/common/dashboard/AttentionStrip';
import {ClusterEmbeddedMonitoring} from '@/components/common/cluster/detail/ClusterEmbeddedMonitoring';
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

const mocks = vi.hoisted(() => ({
  getClusters: vi.fn(),
  getClustersDetail: vi.fn(),
  getHosts: vi.fn(),
  getAlertInstances: vi.fn(),
  getClusterK8sResources: vi.fn(),
  listK8sApplications: vi.fn(),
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
});
