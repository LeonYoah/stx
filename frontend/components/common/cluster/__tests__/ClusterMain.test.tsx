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
import buttonStyles from '@/components/arc/button/button.module.css';
import {toast} from '@/lib/toast';
import zh from '@/lib/i18n/locales/zh.json';
import {
  ClusterStatus,
  DeploymentMode,
  NodeRole,
  NodeStatus,
  type ClusterInfo,
} from '@/lib/services/cluster/types';
import {ClusterMain} from '../ClusterMain';

const mockPush = vi.hoisted(() => vi.fn());
let currentSearch = '';
const mockReplace = vi.hoisted(() =>
  vi.fn((url: string) => {
    const idx = url.indexOf('?');
    currentSearch = idx >= 0 ? url.slice(idx + 1) : '';
  }),
);

vi.mock('next/navigation', () => ({
  useRouter: () => ({push: mockPush, replace: mockReplace}),
  usePathname: () => '/clusters',
  useSearchParams: () => new URLSearchParams(currentSearch),
}));

const getClustersSafe = vi.hoisted(() => vi.fn());
const getClusterSafe = vi.hoisted(() => vi.fn());
const getClusterStatusSafe = vi.hoisted(() => vi.fn());
const getNodesSafe = vi.hoisted(() => vi.fn());
const getClusterOverviewSafe = vi.hoisted(() => vi.fn());
const startClusterSafe = vi.hoisted(() => vi.fn());
const stopClusterSafe = vi.hoisted(() => vi.fn());
const restartClusterSafe = vi.hoisted(() => vi.fn());
const deleteClusterSafe = vi.hoisted(() => vi.fn());
const cleanupEphemeralAppClusters = vi.hoisted(() => vi.fn());
const upgradeK8sImage = vi.hoisted(() => vi.fn());
const getStxJavaProxyStatusSafe = vi.hoisted(() => vi.fn());
const getLocalClusterSafe = vi.hoisted(() => vi.fn());
const discoverK8sClusters = vi.hoisted(() => vi.fn());

vi.mock('@/lib/services', () => ({
  default: {
    host: {
      getLocalClusterSafe,
      discoverK8sClusters,
    },
    cluster: {
      getClustersSafe,
      getClusterSafe,
      getClusterStatusSafe,
      getNodesSafe,
      startClusterSafe,
      stopClusterSafe,
      restartClusterSafe,
      deleteClusterSafe,
      cleanupEphemeralAppClusters,
      upgradeK8sImage,
      getStxJavaProxyStatusSafe,
    },
    monitoring: {
      getClusterOverviewSafe,
    },
  },
}));

vi.mock('@/components/common/k8s/K8sImagePicker', () => ({
  K8sImagePicker: () => <div data-testid='k8s-image-picker-stub' />,
}));
vi.mock('../CreateClusterDialog', () => ({
  CreateClusterDialog: () => null,
}));
vi.mock('../ClusterDeployWizard', () => ({
  ClusterDeployWizard: () => null,
}));
vi.mock('../EditClusterDialog', () => ({
  EditClusterDialog: () => null,
}));
vi.mock('../K8sAppTemplateDialog', () => ({
  K8sAppTemplateDialog: ({
    open,
    onSuccess,
  }: {
    open: boolean;
    onSuccess?: () => void;
  }) =>
    open ? (
      <div data-testid='k8s-app-template-dialog-stub'>
        <button
          type='button'
          data-testid='k8s-app-template-save-stub'
          onClick={() => onSuccess?.()}
        >
          save-template
        </button>
      </div>
    ) : null,
}));

function makeCluster(overrides: Partial<ClusterInfo> = {}): ClusterInfo {
  return {
    id: 1,
    name: 'prod-seatunnel',
    cluster_code: 'st-prod-01',
    description: 'Production cluster',
    deployment_mode: DeploymentMode.HYBRID,
    version: '2.3.12',
    status: ClusterStatus.RUNNING,
    install_dir: '/opt/seatunnel',
    config: {},
    node_count: 3,
    online_nodes: 3,
    health_status: 'healthy',
    created_at: '2026-11-01T08:00:00Z',
    updated_at: '2026-11-22T01:00:00Z',
    ...overrides,
  };
}

function renderMain() {
  return render(
    <NextIntlClientProvider locale='zh' messages={zh}>
      <ClusterMain />
    </NextIntlClientProvider>,
  );
}

describe('ClusterMain', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    currentSearch = '';
    Object.defineProperty(window, 'matchMedia', {
      writable: true,
      value: vi.fn().mockImplementation((query: string) => ({
        matches: false,
        media: query,
        addEventListener: vi.fn(),
        removeEventListener: vi.fn(),
      })),
    });

    getClustersSafe.mockResolvedValue({
      success: true,
      data: {
        total: 2,
        clusters: [
          makeCluster({id: 1, name: 'prod-seatunnel'}),
          makeCluster({
            id: 2,
            name: 'staging-seatunnel',
            cluster_code: 'st-stage-02',
            deployment_mode: DeploymentMode.SEPARATED,
            status: ClusterStatus.RUNNING,
            node_count: 2,
            online_nodes: 0,
            health_status: 'unhealthy',
          }),
        ],
      },
    });
    getClusterSafe.mockImplementation(async (id: number) => ({
      success: true,
      data: makeCluster({id, name: id === 1 ? 'prod-seatunnel' : 'staging-seatunnel'}),
    }));
    getClusterStatusSafe.mockResolvedValue({
      success: true,
      data: {
        cluster_id: 1,
        cluster_name: 'prod-seatunnel',
        status: ClusterStatus.RUNNING,
        health_status: 'healthy',
        total_nodes: 3,
        online_nodes: 3,
        offline_nodes: 0,
        nodes: [],
      },
    });
    getLocalClusterSafe.mockResolvedValue(null);
    discoverK8sClusters.mockResolvedValue([]);
    getNodesSafe.mockResolvedValue({
      success: true,
      data: [
        {
          id: 11,
          cluster_id: 1,
          host_id: 101,
          host_name: 'node-01',
          host_ip: '10.0.0.11',
          role: NodeRole.MASTER_WORKER,
          install_dir: '/opt/seatunnel',
          hazelcast_port: 5801,
          api_port: 8080,
          worker_port: 5802,
          status: NodeStatus.RUNNING,
          process_pid: 1234,
          process_status: 'running',
          created_at: '2026-11-01T08:00:00Z',
          updated_at: '2026-11-22T01:00:00Z',
        },
      ],
    });
    getClusterOverviewSafe.mockResolvedValue({
      success: true,
      data: {stats: {active_alerts_1h: 0}},
    });
  });

  it('defaults to table view and highlights running cluster with 0 online nodes as unhealthy', async () => {
    renderMain();

    await waitFor(() => {
      expect(screen.getByTestId('cluster-list-view')).toBeInTheDocument();
    });

    expect(screen.getByTestId('cluster-row-1')).toBeInTheDocument();
    expect(screen.getByTestId('cluster-row-2')).toBeInTheDocument();
    expect(
      screen.getByText(zh.cluster.healthStatuses.unhealthy),
    ).toBeInTheDocument();

    expect(
      screen.getByRole('button', {name: zh.cluster.registerCluster}),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('button', {name: zh.cluster.createCluster}),
    ).toBeInTheDocument();
    expect(screen.queryByRole('button', {name: /K8s/i})).not.toBeInTheDocument();
  });

  it('switches to card view via ViewToggle and syncs view=grid to URL', async () => {
    const {rerender} = renderMain();
    await waitFor(() => {
      expect(screen.getByTestId('cluster-list-view')).toBeInTheDocument();
    });

    fireEvent.click(screen.getByLabelText(zh.cluster.list.viewGrid));
    expect(mockReplace).toHaveBeenCalledWith('/clusters?view=grid', {
      scroll: false,
    });

    rerender(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <ClusterMain />
      </NextIntlClientProvider>,
    );
    expect(screen.getByTestId('cluster-grid-view')).toBeInTheDocument();
    expect(screen.getByTestId('cluster-card-1')).toBeInTheDocument();
  });

  it('opens DetailHost quick detail rail on row click and navigates to console', async () => {
    const {rerender} = renderMain();
    await waitFor(() => {
      expect(screen.getByTestId('cluster-row-1')).toBeInTheDocument();
    });

    fireEvent.click(screen.getByTestId('cluster-row-1'));
    expect(mockReplace).toHaveBeenCalledWith('/clusters?cluster=1', {
      scroll: false,
    });

    rerender(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <ClusterMain />
      </NextIntlClientProvider>,
    );

    await waitFor(() => {
      expect(screen.getByTestId('cluster-quick-detail')).toBeInTheDocument();
    });
    expect(screen.getByText('node-01')).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('cluster-quick-open-console'));
    expect(mockPush).toHaveBeenCalledWith('/clusters/1');
  });

  it('renders first-run empty state vs filtered empty state', async () => {
    getClustersSafe.mockResolvedValueOnce({
      success: true,
      data: {total: 0, clusters: []},
    });
    renderMain();

    await waitFor(() => {
      expect(
        screen.getByText(zh.cluster.list.emptyFirstTitle),
      ).toBeInTheDocument();
    });

    currentSearch = 'status=running';
    getClustersSafe.mockResolvedValueOnce({
      success: true,
      data: {total: 0, clusters: []},
    });
    renderMain();

    await waitFor(() => {
      expect(
        screen.getByText(zh.cluster.list.emptyFilteredTitle),
      ).toBeInTheDocument();
    });
  });

  it('keeps stale rows on refresh error and exposes inline retry', async () => {
    renderMain();
    await waitFor(() => {
      expect(screen.getByTestId('cluster-row-1')).toBeInTheDocument();
    });

    getClustersSafe.mockResolvedValueOnce({
      success: false,
      error: 'network timeout',
    });
    fireEvent.click(screen.getByRole('button', {name: zh.common.refresh}));

    await waitFor(() => {
      expect(screen.getByText('network timeout')).toBeInTheDocument();
    });
    expect(screen.getByTestId('cluster-row-1')).toBeInTheDocument();
  });

  it('shows error state instead of empty state when list load fails, including after retry', async () => {
    getClustersSafe.mockResolvedValue({
      success: false,
      error: 'sql: Scan error on column index 8',
    });
    renderMain();

    await waitFor(() => {
      expect(
        screen.getByText('sql: Scan error on column index 8'),
      ).toBeInTheDocument();
    });
    expect(
      screen.queryByText(zh.cluster.list.emptyFirstTitle),
    ).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', {name: zh.common.retry}));

    await waitFor(() => {
      expect(
        screen.getByText('sql: Scan error on column index 8'),
      ).toBeInTheDocument();
    });
    expect(
      screen.queryByText(zh.cluster.list.emptyFirstTitle),
    ).not.toBeInTheDocument();
    expect(getClustersSafe.mock.calls.length).toBeGreaterThanOrEqual(2);
  });

  it('surfaces config soft-load warnings from the list response', async () => {
    getClustersSafe.mockResolvedValueOnce({
      success: true,
      data: {
        total: 1,
        clusters: [
          makeCluster({
            id: 7,
            name: 'degraded',
            config_error: 'invalid config JSON',
          }),
        ],
        warnings: ['cluster "degraded" (id=7): invalid config JSON'],
      },
    });
    renderMain();

    await waitFor(() => {
      expect(screen.getByTestId('cluster-list-warnings')).toBeInTheDocument();
    });
    expect(screen.getByTestId('cluster-config-error-7')).toBeInTheDocument();
    expect(
      screen.getByText(zh.cluster.list.configReadFailed),
    ).toBeInTheDocument();
  });

  it('hides stale config warnings while the list request is in error', async () => {
    getClustersSafe.mockResolvedValueOnce({
      success: true,
      data: {
        total: 1,
        clusters: [
          makeCluster({
            id: 7,
            name: 'degraded',
            config_error: 'invalid config JSON',
          }),
        ],
        warnings: ['cluster "degraded" (id=7): invalid config JSON'],
      },
    });
    renderMain();
    await waitFor(() => {
      expect(screen.getByTestId('cluster-list-warnings')).toBeInTheDocument();
    });

    getClustersSafe.mockResolvedValueOnce({
      success: false,
      error: 'network timeout',
    });
    fireEvent.click(screen.getByRole('button', {name: zh.common.refresh}));

    await waitFor(() => {
      expect(screen.getByText('network timeout')).toBeInTheDocument();
    });
    expect(
      screen.queryByTestId('cluster-list-warnings'),
    ).not.toBeInTheDocument();
  });

  it('marks config read failures in grid card view', async () => {
    currentSearch = 'view=grid';
    getClustersSafe.mockResolvedValueOnce({
      success: true,
      data: {
        total: 1,
        clusters: [
          makeCluster({
            id: 8,
            name: 'card-degraded',
            config_error: 'invalid config JSON',
          }),
        ],
        warnings: ['cluster "card-degraded" (id=8): invalid config JSON'],
      },
    });
    renderMain();

    await waitFor(() => {
      expect(screen.getByTestId('cluster-card-8')).toBeInTheDocument();
    });
    expect(screen.getByTestId('cluster-config-error-8')).toBeInTheDocument();
    expect(
      screen.getByText(zh.cluster.list.configReadFailed),
    ).toBeInTheDocument();
  });

  it('reloads /clusters after restart finishes (onComplete, not only on confirm)', async () => {
    restartClusterSafe.mockResolvedValue({
      success: true,
      data: {
        cluster_id: 1,
        operation: 'restart',
        success: true,
        message: 'restart accepted / 重启已受理',
      },
    });

    renderMain();
    await waitFor(() => {
      expect(screen.getByTestId('cluster-row-1')).toBeInTheDocument();
    });
    const loadsBefore = getClustersSafe.mock.calls.length;

    const row = screen.getByTestId('cluster-row-1');
    const more = within(row).getByRole('button', {
      name: zh.common.moreActions,
    });
    fireEvent.keyDown(more, {key: 'ArrowDown'});
    const restartItem = await screen.findByRole('menuitem', {
      name: zh.cluster.restart,
    });
    fireEvent.click(restartItem);

    const dialog = await screen.findByRole('alertdialog');
    fireEvent.click(
      within(dialog).getByRole('button', {
        name: zh.cluster.list.confirmRestartAction,
      }),
    );

    await waitFor(() => {
      expect(restartClusterSafe).toHaveBeenCalledWith(1);
    });
    await waitFor(() => {
      expect(getClustersSafe.mock.calls.length).toBeGreaterThan(loadsBefore);
    });
    expect(restartClusterSafe).toHaveBeenCalledTimes(1);
  });

  it('opens K8sUpgradeImageDialog instead of bare-metal wizard from table row and quick detail for K8s cluster', async () => {
    const k8sCluster = makeCluster({
      id: 14,
      production_hosts: [{id: 35, name: 'production-k8s'}],
      name: 'k8s-session-demo',
      cluster_code: 'k8s-session-demo',
      infra_type: 'kubernetes_session',
      deployment_mode: DeploymentMode.SEPARATED,
      config: {
        kubernetes: {
          image: 'apache/seatunnel:3.1.0',
          namespace: 'seatunnel-e2e-session',
        },
      },
    });

    getClustersSafe.mockResolvedValue({
      success: true,
      data: {
        total: 1,
        clusters: [k8sCluster],
      },
    });
    getClusterSafe.mockResolvedValue({
      success: true,
      data: k8sCluster,
    });

    const {rerender} = renderMain();
    await waitFor(() => {
      expect(screen.getByTestId('cluster-row-14')).toBeInTheDocument();
    });

    const row = screen.getByTestId('cluster-row-14');
    fireEvent.keyDown(
      within(row).getByRole('button', {name: zh.common.moreActions}),
      {key: 'ArrowDown'},
    );
    fireEvent.click(
      await screen.findByRole('menuitem', {name: zh.stUpgrade.entry}),
    );

    expect(
      await screen.findByTestId('k8s-upgrade-image-dialog'),
    ).toBeInTheDocument();
    expect(mockPush).not.toHaveBeenCalled();
    expect(within(screen.getByTestId('k8s-upgrade-image-dialog')).getByRole('alert')).toHaveTextContent('production-k8s (#35)');
    expect(upgradeK8sImage).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole('button', {name: zh.common.cancel}));
    expect(upgradeK8sImage).not.toHaveBeenCalled();
    await waitFor(() => {
      expect(
        screen.queryByTestId('k8s-upgrade-image-dialog'),
      ).not.toBeInTheDocument();
    });

    fireEvent.click(screen.getByTestId('cluster-row-14'));
    rerender(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <ClusterMain />
      </NextIntlClientProvider>,
    );
    const upgradeQuickBtn = await screen.findByTestId('cluster-quick-upgrade');
    fireEvent.click(upgradeQuickBtn);
    expect(
      await screen.findByTestId('k8s-upgrade-image-dialog'),
    ).toBeInTheDocument();
    expect(mockPush).not.toHaveBeenCalled();
  });

  it('routes grid card upgrade action to K8sUpgradeImageDialog for K8s cluster and /upgrade/prepare for bare-metal', async () => {
    currentSearch = 'view=grid';
    const k8sCluster = makeCluster({
      id: 14,
      name: 'k8s-session-demo',
      cluster_code: 'k8s-session-demo',
      infra_type: 'kubernetes_session',
      deployment_mode: DeploymentMode.SEPARATED,
      config: {
        kubernetes: {
          image: 'apache/seatunnel:3.1.0',
          namespace: 'seatunnel-e2e-session',
        },
      },
    });
    const bareCluster = makeCluster({
      id: 1,
      name: 'prod-seatunnel',
      infra_type: 'bare_metal',
    });

    getClustersSafe.mockResolvedValue({
      success: true,
      data: {
        total: 2,
        clusters: [k8sCluster, bareCluster],
      },
    });
    getClusterSafe.mockImplementation(async (id: number) => ({
      success: true,
      data: id === 14 ? k8sCluster : bareCluster,
    }));

    renderMain();
    const card = await screen.findByTestId('cluster-card-14');
    fireEvent.keyDown(
      within(card).getByRole('button', {name: zh.common.moreActions}),
      {key: 'ArrowDown'},
    );
    fireEvent.click(
      await screen.findByRole('menuitem', {name: zh.stUpgrade.entry}),
    );
    expect(
      await screen.findByTestId('k8s-upgrade-image-dialog'),
    ).toBeInTheDocument();
    expect(mockPush).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole('button', {name: zh.common.cancel}));
    await waitFor(() => {
      expect(
        screen.queryByTestId('k8s-upgrade-image-dialog'),
      ).not.toBeInTheDocument();
    });

    const bareCard = screen.getByTestId('cluster-card-1');
    fireEvent.keyDown(
      within(bareCard).getByRole('button', {name: zh.common.moreActions}),
      {key: 'ArrowDown'},
    );
    fireEvent.click(
      await screen.findByRole('menuitem', {name: zh.stUpgrade.entry}),
    );
    expect(mockPush).toHaveBeenCalledWith('/clusters/1/upgrade/prepare');
  });

  it('supports 3 cluster scopes (persistent default, app_instances, app_templates) and opens template drawer cleanly', async () => {
    const appTemplate = makeCluster({
      id: 31,
      name: 'ui-e2e-app',
      cluster_code: 'ui-e2e-app',
      infra_type: 'kubernetes_application_template',
      status: ClusterStatus.STOPPED,
      health_status: 'healthy',
      node_count: 0,
      online_nodes: 0,
      config: {
        kubernetes_application: {
          image: 'apache/seatunnel:2.3.13',
          namespace: 'seatunnel-app-ns',
        },
      },
    });
    const appInstance = makeCluster({
      id: 32,
      name: 'ui-e2e-app-run-1',
      cluster_code: 'ui-e2e-app-run-1',
      infra_type: 'kubernetes_application_instance',
      source_job_instance_id: 88,
      status: ClusterStatus.RUNNING,
      health_status: 'healthy',
      node_count: 0,
      online_nodes: 0,
      config: {
        kubernetes_application: {
          image: 'apache/seatunnel:2.3.13',
          namespace: 'seatunnel-app-ns',
        },
      },
    });

    getClustersSafe.mockImplementation(async (params?: {scope?: string}) => {
      if (params?.scope === 'app_instances') {
        return {success: true, data: {total: 1, clusters: [appInstance]}};
      }
      if (params?.scope === 'app_templates') {
        return {success: true, data: {total: 1, clusters: [appTemplate]}};
      }
      return {
        success: true,
        data: {total: 1, clusters: [makeCluster({id: 1, name: 'prod-seatunnel'})]},
      };
    });
    getClusterSafe.mockResolvedValue({success: true, data: appTemplate});
    getStxJavaProxyStatusSafe.mockResolvedValue({
      success: true,
      data: {cluster_id: 31, managed: true, running: true, healthy: true},
    });

    const {rerender} = renderMain();

    await waitFor(() => {
      expect(getClustersSafe).toHaveBeenCalledWith(
        expect.objectContaining({scope: 'persistent'}),
      );
    });
    expect(screen.getByTestId('cluster-mode-filter')).toBeInTheDocument();

    fireEvent.click(
      screen.getByRole('button', {name: zh.cluster.k8s.scopeAppInstances}),
    );
    expect(mockReplace).toHaveBeenCalledWith('/clusters?scope=app_instances', {
      scroll: false,
    });
    rerender(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <ClusterMain />
      </NextIntlClientProvider>,
    );

    const instanceRow = await screen.findByTestId('cluster-row-32');
    expect(getClustersSafe).toHaveBeenCalledWith(
      expect.objectContaining({scope: 'app_instances'}),
    );
    expect(screen.queryByTestId('cluster-mode-filter')).not.toBeInTheDocument();
    expect(screen.getByTestId('cluster-cleanup-ephemeral-btn')).toBeInTheDocument();
    expect(within(instanceRow).getByText('seatunnel-app-ns')).toBeInTheDocument();
    expect(
      within(instanceRow).queryByText(zh.cluster.k8s.appTemplateNoNodesShort),
    ).not.toBeInTheDocument();

    fireEvent.click(screen.getByTestId('cluster-instance-job-32'));
    expect(mockPush).toHaveBeenCalledWith('/workbench?job=88');

    const consoleBtn = within(instanceRow).getByRole('button', {
      name: zh.cluster.list.openConsole,
    });
    fireEvent.click(consoleBtn);
    expect(mockPush).toHaveBeenCalledWith('/clusters/32');

    fireEvent.click(
      screen.getByRole('button', {name: zh.cluster.k8s.scopeAppTemplates}),
    );
    expect(mockReplace).toHaveBeenCalledWith('/clusters?scope=app_templates', {
      scroll: false,
    });
    rerender(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <ClusterMain />
      </NextIntlClientProvider>,
    );

    const templateRow = await screen.findByTestId('cluster-row-31');
    expect(getClustersSafe).toHaveBeenCalledWith(
      expect.objectContaining({scope: 'app_templates'}),
    );
    await waitFor(() => {
      expect(
        screen.queryByText(zh.cluster.list.onlineNodes),
      ).not.toBeInTheDocument();
    });
    expect(
      screen.getByText(zh.cluster.k8s.imageOrVersion),
    ).toBeInTheDocument();
    expect(within(templateRow).getByText('ui-e2e-app')).toBeInTheDocument();
    expect(
      within(templateRow).getByText(zh.cluster.k8s.appTemplateReadyStatus),
    ).toBeInTheDocument();
    expect(templateRow).toHaveTextContent('apache/seatunnel:2.3.13');
    expect(within(templateRow).queryByText('0 / 0')).not.toBeInTheDocument();

    expect(templateRow.getAttribute('role')).toBeNull();
    const moreBtn = within(templateRow).getByRole('button', {
      name: zh.common.moreActions,
    });
    expect(moreBtn.closest('button')).toBe(moreBtn);
    fireEvent.click(moreBtn);
    expect(getClusterSafe).not.toHaveBeenCalled();

    const manageBtn = within(templateRow).getByRole('button', {
      name: zh.cluster.k8s.manageTemplate,
    });
    fireEvent.click(manageBtn);

    expect(mockReplace).toHaveBeenCalledWith(
      '/clusters?scope=app_templates&template=31&panel=overview',
      {scroll: false},
    );
    expect(mockPush).not.toHaveBeenCalledWith('/clusters/31');

    rerender(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <ClusterMain />
      </NextIntlClientProvider>,
    );

    expect(
      await screen.findByTestId('k8s-app-template-drawer'),
    ).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('template-drawer-edit-btn'));
    expect(
      screen.getByTestId('k8s-app-template-dialog-stub'),
    ).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('k8s-app-template-save-stub'));
    await waitFor(() => {
      expect(screen.getByTestId('k8s-app-template-drawer')).toHaveAttribute(
        'data-state',
        'open',
      );
    });

    fireEvent.click(screen.getByRole('button', {name: 'Close drawer'}));
    expect(mockReplace).toHaveBeenCalledWith('/clusters?scope=app_templates', {
      scroll: false,
    });
  });

  it('auto-switches legacy ?template=<id> deep links into app_templates scope', async () => {
    currentSearch = 'template=31&panel=configs';
    const appTemplate = makeCluster({
      id: 31,
      name: 'ui-e2e-app',
      cluster_code: 'ui-e2e-app',
      infra_type: 'kubernetes_application_template',
      status: ClusterStatus.STOPPED,
      health_status: 'healthy',
    });
    getClustersSafe.mockResolvedValue({
      success: true,
      data: {total: 1, clusters: [appTemplate]},
    });
    getClusterSafe.mockResolvedValue({success: true, data: appTemplate});

    renderMain();

    await waitFor(() => {
      expect(getClustersSafe).toHaveBeenCalledWith(
        expect.objectContaining({scope: 'app_templates'}),
      );
    });
    expect(
      await screen.findByTestId('k8s-app-template-drawer'),
    ).toBeInTheDocument();
    expect(mockReplace).toHaveBeenCalledWith(
      '/clusters?template=31&panel=configs&scope=app_templates',
      {scroll: false},
    );
  });

  it('immediately refreshes cluster list and redirects to app_templates after creating a K8s Application template', async () => {
    currentSearch = 'status=running&page=2';
    getClustersSafe.mockResolvedValue({
      success: true,
      data: {total: 0, clusters: []},
    });

    const {rerender} = renderMain();

    await waitFor(() => {
      expect(getClustersSafe).toHaveBeenCalledTimes(1);
    });

    const createMenuBtn = screen.getByTestId('cluster-create-menu-btn');
    fireEvent.keyDown(createMenuBtn, {key: 'ArrowDown'});
    fireEvent.click(
      await screen.findByRole('menuitem', {
        name: zh.cluster.k8s.createDropdownApp,
      }),
    );

    const saveBtn = await screen.findByTestId('k8s-app-template-save-stub');
    fireEvent.click(saveBtn);

    await waitFor(() => {
      expect(mockReplace).toHaveBeenCalledWith('/clusters?scope=app_templates', {
        scroll: false,
      });
    });

    rerender(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <ClusterMain />
      </NextIntlClientProvider>,
    );
    await waitFor(() => {
      expect(getClustersSafe).toHaveBeenCalledWith(
        expect.objectContaining({scope: 'app_templates'}),
      );
    });
  });

  it('supports table page select-all and row checkboxes without opening quick detail', async () => {
    renderMain();
    const row1 = await screen.findByTestId('cluster-row-1');
    const row2 = screen.getByTestId('cluster-row-2');
    const selectAll = screen.getByRole('checkbox', {
      name: zh.cluster.selectAll,
    });

    fireEvent.click(within(row1).getByRole('checkbox'));
    expect(within(row1).getByRole('checkbox')).toBeChecked();
    expect(within(row2).getByRole('checkbox')).not.toBeChecked();
    expect(screen.getByTestId('cluster-batch-bar')).toBeInTheDocument();
    expect(getClusterSafe).not.toHaveBeenCalled();

    fireEvent.click(selectAll);
    expect(within(row1).getByRole('checkbox')).toBeChecked();
    expect(within(row2).getByRole('checkbox')).toBeChecked();

    fireEvent.click(selectAll);
    expect(within(row1).getByRole('checkbox')).not.toBeChecked();
    expect(within(row2).getByRole('checkbox')).not.toBeChecked();
    expect(screen.queryByTestId('cluster-batch-bar')).not.toBeInTheDocument();
  });

  it('supports card view checkbox selection without triggering detail rail or drawer', async () => {
    currentSearch = 'view=grid';
    renderMain();
    const card1 = await screen.findByTestId('cluster-card-1');
    const cardCheck = within(card1).getByRole('checkbox');

    fireEvent.click(cardCheck);
    expect(cardCheck).toBeChecked();
    expect(screen.getByTestId('cluster-batch-bar')).toBeInTheDocument();
    expect(getClusterSafe).not.toHaveBeenCalled();
    expect(mockReplace).not.toHaveBeenCalled();
  });

  it('clears multi-select state when switching cluster scope tabs', async () => {
    const {rerender} = renderMain();
    const row1 = await screen.findByTestId('cluster-row-1');
    fireEvent.click(within(row1).getByRole('checkbox'));
    expect(screen.getByTestId('cluster-batch-bar')).toBeInTheDocument();

    getClustersSafe.mockResolvedValueOnce({
      success: true,
      data: {
        total: 1,
        clusters: [
          makeCluster({
            id: 21,
            name: 'app-inst-21',
            infra_type: 'kubernetes_application_instance',
            status: ClusterStatus.STOPPED,
            health_status: 'healthy',
          }),
        ],
      },
    });

    fireEvent.click(
      screen.getByRole('button', {name: zh.cluster.k8s.scopeAppInstances}),
    );
    rerender(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <ClusterMain />
      </NextIntlClientProvider>,
    );

    await screen.findByTestId('cluster-row-21');
    expect(screen.queryByTestId('cluster-batch-bar')).not.toBeInTheDocument();
  });

  it('unbinds running and stopped bare-metal clusters by default during batch delete and keeps failed items selected for retry', async () => {
    const warnSpy = vi.spyOn(toast, 'warning').mockImplementation(() => '');
    getClustersSafe.mockResolvedValue({
      success: true,
      data: {
        total: 3,
        clusters: [
          makeCluster({
            id: 1,
            name: 'bm-running',
            infra_type: 'bare_metal',
            status: ClusterStatus.RUNNING,
          }),
          makeCluster({
            id: 2,
            name: 'bm-stopped-ok',
            infra_type: 'bare_metal',
            status: ClusterStatus.STOPPED,
          }),
          makeCluster({
            id: 3,
            name: 'bm-stopped-fail',
            infra_type: 'bare_metal',
            status: ClusterStatus.STOPPED,
          }),
        ],
      },
    });
    deleteClusterSafe
      .mockResolvedValueOnce({success: true})
      .mockResolvedValueOnce({success: true})
      .mockResolvedValueOnce({success: false, error: 'node busy'});

    renderMain();
    const row1 = await screen.findByTestId('cluster-row-1');
    const row2 = screen.getByTestId('cluster-row-2');
    const row3 = screen.getByTestId('cluster-row-3');

    fireEvent.click(within(row1).getByRole('checkbox'));
    fireEvent.click(within(row2).getByRole('checkbox'));
    fireEvent.click(within(row3).getByRole('checkbox'));

    const batchBar = screen.getByTestId('cluster-batch-bar');
    fireEvent.click(
      within(batchBar).getByRole('button', {name: zh.cluster.batchDelete}),
    );

    const dialog = await screen.findByTestId('cluster-batch-delete-dialog');
    const forceCheckbox = within(dialog).getByRole('checkbox');
    expect(forceCheckbox).not.toBeChecked();
    expect(forceCheckbox).not.toBeDisabled();
    expect(dialog).toHaveTextContent(zh.cluster.batchRemoveConfirmTitle);
    expect(dialog).toHaveTextContent('仅从 STX 列表移除所选 3 个集群');
    const removeBtn = within(dialog).getByRole('button', {
      name: zh.cluster.list.confirmRemoveAction,
    });
    expect(removeBtn).toHaveClass(buttonStyles.primary);

    fireEvent.click(removeBtn);

    await waitFor(() => {
      expect(deleteClusterSafe).toHaveBeenCalledTimes(3);
    });
    expect(deleteClusterSafe).toHaveBeenNthCalledWith(1, 1, {
      forceDelete: false,
    });
    expect(deleteClusterSafe).toHaveBeenNthCalledWith(2, 2, {
      forceDelete: false,
    });
    expect(deleteClusterSafe).toHaveBeenNthCalledWith(3, 3, {
      forceDelete: false,
    });
    expect(warnSpy).toHaveBeenCalled();
    expect(screen.getByTestId('cluster-batch-bar')).toHaveTextContent(
      '成功 2 个，跳过 0 个，失败 1 个',
    );
    await waitFor(() => {
      expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument();
      expect(
        within(screen.getByTestId('cluster-row-1')).getByRole('checkbox'),
      ).not.toBeChecked();
      expect(
        within(screen.getByTestId('cluster-row-2')).getByRole('checkbox'),
      ).not.toBeChecked();
      expect(
        within(screen.getByTestId('cluster-row-3')).getByRole('checkbox'),
      ).toBeChecked();
    });
    warnSpy.mockRestore();
  });

  it('allows both unbind (default) and opt-in physical delete on a running bare-metal cluster', async () => {
    getClustersSafe.mockResolvedValue({
      success: true,
      data: {
        total: 1,
        clusters: [
          makeCluster({
            id: 51,
            name: 'bm-running-only',
            infra_type: 'bare_metal',
            status: ClusterStatus.RUNNING,
          }),
        ],
      },
    });
    deleteClusterSafe.mockResolvedValue({success: true});

    renderMain();
    const row51 = await screen.findByTestId('cluster-row-51');
    fireEvent.click(within(row51).getByRole('checkbox'));
    fireEvent.click(
      within(screen.getByTestId('cluster-batch-bar')).getByRole('button', {
        name: zh.cluster.batchDelete,
      }),
    );

    const dialog = await screen.findByTestId('cluster-batch-delete-dialog');
    const forceCheckbox = within(dialog).getByRole('checkbox');
    expect(forceCheckbox).not.toBeChecked();
    expect(forceCheckbox).not.toBeDisabled();
    expect(
      within(dialog).getByRole('button', {
        name: zh.cluster.list.confirmRemoveAction,
      }),
    ).toHaveClass(buttonStyles.primary);

    fireEvent.click(forceCheckbox);
    expect(forceCheckbox).toBeChecked();
    expect(dialog).toHaveTextContent(zh.cluster.batchDeleteConfirmTitle);
    const forceDeleteBtn = within(dialog).getByRole('button', {
      name: zh.cluster.list.confirmForceDeleteAction,
    });
    expect(forceDeleteBtn).toHaveClass(buttonStyles.danger);

    fireEvent.click(forceDeleteBtn);

    await waitFor(() => {
      expect(deleteClusterSafe).toHaveBeenCalledWith(51, {forceDelete: true});
    });
  });

  it('passes forceDelete=true for single and batch deletion of ephemeral K8s App instances', async () => {
    currentSearch = 'scope=app_instances';
    getClustersSafe.mockResolvedValue({
      success: true,
      data: {
        total: 2,
        clusters: [
          makeCluster({
            id: 31,
            name: 'ephemeral-running',
            infra_type: 'kubernetes_application_instance',
            deployment_mode: DeploymentMode.SEPARATED,
            status: ClusterStatus.RUNNING,
            health_status: 'healthy',
          }),
          makeCluster({
            id: 32,
            name: 'ephemeral-stopped',
            infra_type: 'kubernetes_application_instance',
            deployment_mode: DeploymentMode.SEPARATED,
            status: ClusterStatus.STOPPED,
            health_status: 'healthy',
          }),
        ],
      },
    });
    deleteClusterSafe.mockResolvedValue({success: true});

    renderMain();
    const row31 = await screen.findByTestId('cluster-row-31');

    const moreBtn = within(row31).getByRole('button', {
      name: zh.common.moreActions,
    });
    fireEvent.pointerDown(moreBtn, {button: 0, ctrlKey: false});
    fireEvent.click(moreBtn);
    fireEvent.click(
      await screen.findByRole('menuitem', {name: zh.common.delete}),
    );
    const singleDialog = await screen.findByRole('alertdialog');
    fireEvent.click(
      within(singleDialog).getByRole('button', {
        name: zh.cluster.k8s.confirmDeleteEphemeralAction,
      }),
    );

    await waitFor(() => {
      expect(deleteClusterSafe).toHaveBeenCalledWith(31, {forceDelete: true});
      expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument();
    });

    const refreshedRow32 = await screen.findByTestId('cluster-row-32');
    const row32Check = await waitFor(() =>
      within(refreshedRow32).getByRole('checkbox'),
    );
    fireEvent.click(row32Check);
    fireEvent.click(
      within(screen.getByTestId('cluster-batch-bar')).getByRole('button', {
        name: zh.cluster.batchDelete,
      }),
    );
    const batchDialog = await screen.findByTestId('cluster-batch-delete-dialog');
    fireEvent.click(
      within(batchDialog).getByRole('button', {
        name: zh.cluster.k8s.confirmDeleteEphemeralAction,
      }),
    );

    await waitFor(() => {
      expect(deleteClusterSafe).toHaveBeenCalledWith(32, {forceDelete: true});
    });
  });

  it('shows the local-cluster adopt banner when the local cluster has unadopted SeaTunnel workloads', async () => {
    getLocalClusterSafe.mockResolvedValue({
      available: true,
      namespace: 'stx-system',
      service_account: 'stx',
      api_url: 'https://kubernetes.default.svc',
      target_namespaces: ['seatunnel', 'stx-system'],
      host_id: 7,
      host_name: 'local',
      dismissed: false,
    });
    discoverK8sClusters.mockImplementation(async (_hostId: number, ns: string) =>
      ns === 'seatunnel'
        ? [
            {base_name: 'st-one', already_adopted: true, adopted_cluster_name: 'prod'},
            {base_name: 'st-two'},
          ]
        : [],
    );

    renderMain();

    const banner = await screen.findByTestId('local-cluster-adopt-banner');
    expect(banner).toHaveTextContent(
      zh.cluster.list.localClusterAdoptHint.replace('{count}', '1').replace('{name}', 'local'),
    );
    expect(discoverK8sClusters).toHaveBeenCalledWith(7, 'seatunnel');
    expect(discoverK8sClusters).toHaveBeenCalledWith(7, 'stx-system');

    fireEvent.click(screen.getByTestId('local-cluster-adopt-action'));
  });

  it('hides the local-cluster adopt banner when every discovered workload is already adopted', async () => {
    getLocalClusterSafe.mockResolvedValue({
      available: true,
      namespace: 'stx-system',
      service_account: 'stx',
      target_namespaces: ['seatunnel'],
      host_id: 7,
      host_name: 'local',
      dismissed: false,
    });
    discoverK8sClusters.mockResolvedValue([
      {base_name: 'st-one', already_adopted: true, adopted_cluster_name: 'prod'},
    ]);

    renderMain();

    await waitFor(() => {
      expect(discoverK8sClusters).toHaveBeenCalledWith(7, 'seatunnel');
    });
    expect(
      screen.queryByTestId('local-cluster-adopt-banner'),
    ).not.toBeInTheDocument();
  });

  it('defaults K8s session delete to forceDelete=false and requires explicit opt-in checkbox for stx_deployed and adopted', async () => {
    getClustersSafe.mockResolvedValue({
      success: true,
      data: {
        total: 2,
        clusters: [
          makeCluster({
            id: 41,
            name: 'k8s-deployed-demo',
            infra_type: 'kubernetes_session',
            deployment_mode: DeploymentMode.SEPARATED,
            status: ClusterStatus.RUNNING,
            health_status: 'healthy',
            config: {
              kubernetes: {
                namespace: 'seatunnel',
                management_source: 'stx_deployed',
              },
            },
          }),
          makeCluster({
            id: 42,
            name: 'k8s-adopted-demo',
            infra_type: 'kubernetes_session',
            deployment_mode: DeploymentMode.SEPARATED,
            status: ClusterStatus.RUNNING,
            health_status: 'healthy',
            config: {
              kubernetes: {
                namespace: 'seatunnel',
                management_source: 'adopted',
                master_workload_kind: 'StatefulSet',
                master_workload_name: 'ext-master',
                worker_workload_kind: 'StatefulSet',
                worker_workload_name: 'ext-worker',
                master_service_name: 'ext-master-svc',
              },
            },
          }),
        ],
      },
    });
    deleteClusterSafe.mockResolvedValue({success: true});

    renderMain();

    const row41 = await screen.findByTestId('cluster-row-41');
    const moreBtn41 = within(row41).getByRole('button', {
      name: zh.common.moreActions,
    });
    fireEvent.pointerDown(moreBtn41, {button: 0, ctrlKey: false});
    fireEvent.click(moreBtn41);
    fireEvent.click(
      await screen.findByRole('menuitem', {name: zh.common.delete}),
    );
    const dialog41 = await screen.findByRole('alertdialog');
    const checkbox41 = within(dialog41).getByRole('checkbox');
    expect(checkbox41).not.toBeChecked();
    expect(dialog41).toHaveTextContent(zh.cluster.removeClusterTitle);
    expect(
      within(dialog41).getAllByText(
        zh.cluster.k8s.deleteDeployedDesc.replace('{name}', 'k8s-deployed-demo'),
      ),
    ).toHaveLength(1);
    const removeBtn41 = within(dialog41).getByRole('button', {
      name: zh.cluster.list.confirmRemoveAction,
    });
    expect(removeBtn41).toHaveClass(buttonStyles.primary);
    fireEvent.click(removeBtn41);
    await waitFor(() => {
      expect(deleteClusterSafe).toHaveBeenCalledWith(41, {forceDelete: false});
      expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument();
    });

    const row42 = await screen.findByTestId('cluster-row-42');
    const moreBtn42 = within(row42).getByRole('button', {
      name: zh.common.moreActions,
    });
    fireEvent.pointerDown(moreBtn42, {button: 0, ctrlKey: false});
    fireEvent.click(moreBtn42);
    fireEvent.click(
      await screen.findByRole('menuitem', {name: zh.common.delete}),
    );
    const dialog42 = await screen.findByRole('alertdialog');
    const checkbox42 = within(dialog42).getByRole('checkbox');
    expect(checkbox42).not.toBeChecked();
    expect(
      within(dialog42).queryByTestId('cluster-delete-adopted-targets'),
    ).not.toBeInTheDocument();
    fireEvent.click(checkbox42);
    expect(checkbox42).toBeChecked();
    const targetsBox = await within(dialog42).findByTestId(
      'cluster-delete-adopted-targets',
    );
    expect(targetsBox).toHaveTextContent('statefulset/ext-master');
    expect(targetsBox).toHaveTextContent('service/ext-master-svc');
    expect(dialog42).toHaveTextContent(zh.cluster.deleteCluster);
    expect(dialog42).toHaveTextContent(
      zh.cluster.k8s.deleteAdoptedForceDesc.replace('{name}', 'k8s-adopted-demo'),
    );
    const forceBtn42 = within(dialog42).getByRole('button', {
      name: zh.cluster.k8s.confirmForceDeleteAction,
    });
    expect(forceBtn42).toHaveClass(buttonStyles.danger);
    fireEvent.click(forceBtn42);
    await waitFor(() => {
      expect(deleteClusterSafe).toHaveBeenCalledWith(42, {forceDelete: true});
    });
  });

  it('displays deleted_count and skipped_count including zero after ephemeral cleanup', async () => {
    currentSearch = 'scope=app_instances';
    const successSpy = vi.spyOn(toast, 'success').mockImplementation(() => '');
    getClustersSafe.mockResolvedValue({
      success: true,
      data: {
        total: 1,
        clusters: [
          makeCluster({
            id: 99,
            name: 'ephemeral-run-1',
            status: ClusterStatus.STOPPED,
            infra_type: 'kubernetes_application_instance',
            auto_registered: true,
            parent_cluster_id: 2,
          }),
        ],
      },
    });
    cleanupEphemeralAppClusters.mockResolvedValueOnce({
      deleted_count: 0,
      skipped_count: 22,
      deleted_ids: [],
    });

    renderMain();

    const cleanupBtn = await screen.findByRole('button', {
      name: zh.cluster.k8s.cleanupEphemeral,
    });
    fireEvent.click(cleanupBtn);

    const dialog = await screen.findByRole('alertdialog');
    expect(dialog).toHaveTextContent(zh.cluster.k8s.cleanupEphemeralDesc);
    fireEvent.click(
      within(dialog).getByRole('button', {
        name: zh.cluster.k8s.cleanupEphemeral,
      }),
    );

    await waitFor(() => {
      expect(successSpy).toHaveBeenCalledWith(
        '已清理 0 个临时实例（保留 22 个）',
      );
    });
    successSpy.mockRestore();
  });

  it('switches bare-metal single delete dialog between plain STX removal and irreversible SeaTunnel deletion', async () => {
    getClustersSafe.mockResolvedValue({
      success: true,
      data: {
        total: 1,
        clusters: [
          makeCluster({
            id: 71,
            name: 'standalone-prod',
            infra_type: 'bare_metal',
            status: ClusterStatus.RUNNING,
          }),
        ],
      },
    });
    deleteClusterSafe.mockResolvedValue({success: true});

    renderMain();
    const row = await screen.findByTestId('cluster-row-71');
    const moreBtn = within(row).getByRole('button', {
      name: zh.common.moreActions,
    });
    fireEvent.pointerDown(moreBtn, {button: 0, ctrlKey: false});
    fireEvent.click(moreBtn);
    fireEvent.click(
      await screen.findByRole('menuitem', {name: zh.common.delete}),
    );

    const dialog = await screen.findByRole('alertdialog');
    expect(dialog).toHaveTextContent(zh.cluster.removeClusterTitle);
    const expectedUncheckedDesc = zh.cluster.removeClusterConfirmDesc.replace(
      '{name}',
      'standalone-prod',
    );
    expect(within(dialog).getAllByText(expectedUncheckedDesc)).toHaveLength(1);
    expect(dialog.textContent).not.toContain('控制面');
    expect(dialog.textContent).not.toContain('解绑');
    expect(dialog.textContent).not.toContain('节点登记');

    const checkbox = within(dialog).getByRole('checkbox');
    expect(checkbox).not.toBeChecked();
    expect(
      within(dialog).getByRole('button', {
        name: zh.cluster.list.confirmRemoveAction,
      }),
    ).toHaveClass(buttonStyles.primary);

    fireEvent.click(checkbox);
    expect(checkbox).toBeChecked();
    expect(dialog).toHaveTextContent(zh.cluster.deleteCluster);
    const expectedCheckedDesc =
      zh.cluster.deleteClusterForceConfirmDesc.replace(
        '{name}',
        'standalone-prod',
      );
    expect(within(dialog).getAllByText(expectedCheckedDesc)).toHaveLength(1);
    const forceBtn = within(dialog).getByRole('button', {
      name: zh.cluster.list.confirmForceDeleteAction,
    });
    expect(forceBtn).toHaveClass(buttonStyles.danger);

    fireEvent.click(forceBtn);
    await waitFor(() => {
      expect(deleteClusterSafe).toHaveBeenCalledWith(71, {forceDelete: true});
    });
  });
});
