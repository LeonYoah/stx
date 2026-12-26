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
  DeploymentMode,
  NodeRole,
  NodeStatus,
  type NodeInfo,
  type ScalePlan,
} from '@/lib/services/cluster';
import {AddNodeDialog} from '../AddNodeDialog';
import {RemoveNodeDialog} from '../RemoveNodeDialog';
import {K8sUpgradeImageDialog} from '../K8sUpgradeImageDialog';
import {ClusterPlugins} from '../ClusterPlugins';

const loadSelectableHosts = vi.hoisted(() => vi.fn());
const planScaleOut = vi.hoisted(() => vi.fn());
const submitScaleOut = vi.hoisted(() => vi.fn());
const planScaleIn = vi.hoisted(() => vi.fn());
const submitScaleIn = vi.hoisted(() => vi.fn());
const getOperation = vi.hoisted(() => vi.fn());
const upgradeK8sImage = vi.hoisted(() => vi.fn());
const getCluster = vi.hoisted(() => vi.fn());
const listInstalledPlugins = vi.hoisted(() => vi.fn());
const uninstallPlugin = vi.hoisted(() => vi.fn());

vi.mock('next/navigation', () => ({
  useRouter: () => ({push: vi.fn()}),
}));

vi.mock('../host-selection', () => ({
  loadSelectableHosts,
}));

vi.mock('@/components/common/java/JavaHomePicker', () => ({
  JavaHomePicker: () => <div data-testid='mock-java-home-picker' />,
}));

vi.mock('@/components/common/k8s/K8sImagePicker', () => ({
  K8sImagePicker: ({
    onChange,
  }: {
    onChange: (next: {image: string; seatunnelVersion: string}) => void;
  }) => (
    <button
      type='button'
      data-testid='mock-pick-image'
      onClick={() =>
        onChange({
          image: 'apache/seatunnel:3.2.0',
          seatunnelVersion: '3.2.0',
        })
      }
    >
      pick
    </button>
  ),
}));

vi.mock('@/lib/services', () => ({
  default: {
    clusterScale: {
      planScaleOut,
      submitScaleOut,
      planScaleIn,
      submitScaleIn,
      getOperation,
      retryOperation: vi.fn(),
    },
    cluster: {
      upgradeK8sImage,
      getCluster,
      removeNodeSafe: vi.fn(),
    },
    plugin: {
      listInstalledPlugins,
      uninstallPlugin,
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

function makePlan(kind: 'scale_out' | 'scale_in'): ScalePlan {
  return {
    kind,
    mode: 'install',
    detected_mode: 'install',
    cluster_id: 1,
    deployment_mode: DeploymentMode.HYBRID,
    cluster_version: '3.0.0',
    target: {
      host_id: 10,
      host_name: 'worker-10',
      host_ip: '10.0.0.10',
      role: NodeRole.MASTER_WORKER,
      install_dir: '/opt/seatunnel',
      hazelcast_port: 5801,
      api_port: 8080,
      worker_port: 5802,
      address: '10.0.0.10:5801',
    },
    fingerprint: 'fp-1',
    members_before: ['10.0.0.1:5801'],
    members_after:
      kind === 'scale_out'
        ? ['10.0.0.1:5801', '10.0.0.10:5801']
        : ['10.0.0.1:5801'],
    checks: [],
    loopback_nodes: [],
    requires_restart_ack: false,
    plugins_to_replay: [],
    running_jobs: [],
    running_jobs_known: true,
    requires_jobs_ack: false,
    checkpoint_storage: null,
    java_proxy_follow: null,
    steps: ['validate_plan'],
    can_submit: true,
    blocking_reasons: [],
    warnings: [],
  };
}

function makeNode(id: number): NodeInfo {
  return {
    id,
    cluster_id: 1,
    host_id: 10,
    host_name: 'worker-10',
    host_ip: '10.0.0.10',
    role: NodeRole.MASTER_WORKER,
    status: NodeStatus.RUNNING,
    install_dir: '/opt/seatunnel',
    hazelcast_port: 5801,
    api_port: 8080,
    worker_port: 5802,
    process_pid: 1234,
    process_status: 'running',
    created_at: '2026-12-01T00:00:00Z',
    updated_at: '2026-12-01T00:00:00Z',
  };
}

function renderWithIntl(ui: React.ReactElement) {
  return render(
    <NextIntlClientProvider locale='zh' messages={zhMessages}>
      {ui}
    </NextIntlClientProvider>,
  );
}

describe('Cluster infra production confirm gating', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    window.matchMedia = vi.fn().mockImplementation((query: string) => ({
      matches: false,
      media: query,
      onchange: null,
      addListener: vi.fn(),
      removeListener: vi.fn(),
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
      dispatchEvent: vi.fn(),
    }));
    loadSelectableHosts.mockResolvedValue({
      success: true,
      data: {
        hosts: [
          {
            id: 10,
            name: 'host-10',
            ip_address: '10.0.0.10',
            environment: 'dev',
          },
        ],
      },
    });
    planScaleOut.mockResolvedValue(makePlan('scale_out'));
    submitScaleOut.mockResolvedValue({
      operation_id: 91,
      operation: {
        id: 91,
        execution_id: 'ex-91',
        cluster_id: 1,
        host_id: 10,
        node_ids: [10],
        kind: 'scale_out',
        status: 'succeeded',
        current_step: 'validate_plan',
        loopback_restart_ack: false,
        jobs_risk_ack: false,
        retryable: false,
        error: '',
        warnings: [],
        plan: null,
        steps: [],
        created_by: 1,
        created_by_name: 'tester',
        created_at: '2026-12-26T00:00:00Z',
        updated_at: '2026-12-26T00:00:00Z',
      },
    });
    planScaleIn.mockResolvedValue(makePlan('scale_in'));
    submitScaleIn.mockResolvedValue({
      operation_id: 92,
      operation: {
        id: 92,
        execution_id: 'ex-92',
        cluster_id: 1,
        host_id: 10,
        node_ids: [10],
        kind: 'scale_in',
        status: 'succeeded',
        current_step: 'validate_plan',
        loopback_restart_ack: false,
        jobs_risk_ack: false,
        retryable: false,
        error: '',
        warnings: [],
        plan: null,
        steps: [],
        created_by: 1,
        created_by_name: 'tester',
        created_at: '2026-12-26T00:00:00Z',
        updated_at: '2026-12-26T00:00:00Z',
      },
    });
    getOperation.mockResolvedValue({
      id: 91,
      status: 'succeeded',
      steps: [],
      warnings: [],
      updated_at: '2026-12-26T00:00:00Z',
    });
    upgradeK8sImage.mockResolvedValue(undefined);
    getCluster.mockResolvedValue({
      id: 1,
      name: 'prod-fallback',
      environment: 'prod',
      infra_type: 'bare_metal',
    });
    listInstalledPlugins.mockResolvedValue([
      {
        id: 7,
        plugin_name: 'jdbc',
        version: '2.3.12',
        category: 'source',
        status: 'installed',
        bundled: false,
        installed_at: '2026-12-01T00:00:00Z',
      },
    ]);
    uninstallPlugin.mockResolvedValue(undefined);
  });

  it('AddNodeDialog gates submit behind ScaleProdConfirmDialog on prod and submits directly on dev', async () => {
    const view = renderWithIntl(
      <AddNodeDialog
        open
        onOpenChange={vi.fn()}
        clusterId={1}
        clusterName='orders-prod'
        clusterEnvironment='prod'
        deploymentMode={DeploymentMode.HYBRID}
        onSuccess={vi.fn()}
      />,
    );

    const trigger = await screen.findByRole('combobox', {
      name: zhMessages.cluster.selectHost,
    });
    fireEvent.click(trigger);
    fireEvent.click(await screen.findByRole('option', {name: /host-10/}));
    fireEvent.click(screen.getByRole('button', {name: zhMessages.cluster.scale.next}));

    const submitBtn = await screen.findByRole('button', {
      name: zhMessages.cluster.scale.submitScaleOut,
    });
    expect(screen.getAllByText(zhMessages.workbenchStudio.production).length).toBeGreaterThan(0);
    fireEvent.click(submitBtn);

    const dialog = await screen.findByTestId('scale-prod-confirm-dialog');
    expect(dialog.textContent).toContain('orders-prod');
    expect(submitScaleOut).not.toHaveBeenCalled();

    fireEvent.click(screen.getByTestId('scale-prod-confirm-submit'));
    await waitFor(() => {
      expect(submitScaleOut).toHaveBeenCalledTimes(1);
    });
    view.unmount();

    submitScaleOut.mockClear();
    renderWithIntl(
      <AddNodeDialog
        open
        onOpenChange={vi.fn()}
        clusterId={2}
        clusterName='orders-dev'
        clusterEnvironment='dev'
        deploymentMode={DeploymentMode.HYBRID}
        onSuccess={vi.fn()}
      />,
    );
    fireEvent.click(
      await screen.findByRole('combobox', {name: zhMessages.cluster.selectHost}),
    );
    fireEvent.click(await screen.findByRole('option', {name: /host-10/}));
    fireEvent.click(screen.getByRole('button', {name: zhMessages.cluster.scale.next}));
    fireEvent.click(
      await screen.findByRole('button', {
        name: zhMessages.cluster.scale.submitScaleOut,
      }),
    );
    await waitFor(() => {
      expect(submitScaleOut).toHaveBeenCalledTimes(1);
    });
    expect(screen.queryByTestId('scale-prod-confirm-dialog')).toBeNull();
  });

  it('RemoveNodeDialog gates submit behind ScaleProdConfirmDialog on prod and submits directly on dev', async () => {
    const view = renderWithIntl(
      <RemoveNodeDialog
        clusterId={1}
        clusterName='orders-prod'
        clusterEnvironment='prod'
        node={makeNode(11)}
        onOpenChange={vi.fn()}
        onRemoved={vi.fn()}
      />,
    );

    const submitBtn = await screen.findByRole('button', {
      name: zhMessages.cluster.scale.submitScaleIn,
    });
    expect(screen.getByText(zhMessages.workbenchStudio.production)).toBeInTheDocument();
    fireEvent.click(submitBtn);

    const dialog = await screen.findByTestId('scale-prod-confirm-dialog');
    expect(dialog.textContent).toContain('orders-prod');
    expect(submitScaleIn).not.toHaveBeenCalled();

    fireEvent.click(screen.getByTestId('scale-prod-confirm-submit'));
    await waitFor(() => {
      expect(submitScaleIn).toHaveBeenCalledTimes(1);
    });
    view.unmount();

    submitScaleIn.mockClear();
    renderWithIntl(
      <RemoveNodeDialog
        clusterId={2}
        clusterName='orders-dev'
        clusterEnvironment='dev'
        node={makeNode(12)}
        onOpenChange={vi.fn()}
        onRemoved={vi.fn()}
      />,
    );
    fireEvent.click(
      await screen.findByRole('button', {
        name: zhMessages.cluster.scale.submitScaleIn,
      }),
    );
    await waitFor(() => {
      expect(submitScaleIn).toHaveBeenCalledTimes(1);
    });
    expect(screen.queryByTestId('scale-prod-confirm-dialog')).toBeNull();
  });

  it('K8sUpgradeImageDialog gates submit behind prod confirm on prod and upgrades directly on dev', async () => {
    const view = renderWithIntl(
      <K8sUpgradeImageDialog
        open
        onOpenChange={vi.fn()}
        clusterId={1}
        clusterName='k8s-prod'
        clusterEnvironment='prod'
        currentImage='apache/seatunnel:3.1.0'
      />,
    );

    expect(screen.getByText(zhMessages.workbenchStudio.production)).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('mock-pick-image'));
    fireEvent.click(screen.getByTestId('k8s-upgrade-submit'));

    const dialog = await screen.findByTestId('k8s-upgrade-prod-confirm-dialog');
    expect(dialog.textContent).toContain('k8s-prod');
    expect(upgradeK8sImage).not.toHaveBeenCalled();

    fireEvent.click(screen.getByTestId('k8s-upgrade-prod-confirm-submit'));
    await waitFor(() => {
      expect(upgradeK8sImage).toHaveBeenCalledWith(
        1,
        'apache/seatunnel:3.2.0',
        '3.2.0',
      );
    });
    view.unmount();

    upgradeK8sImage.mockClear();
    renderWithIntl(
      <K8sUpgradeImageDialog
        open
        onOpenChange={vi.fn()}
        clusterId={2}
        clusterName='k8s-dev'
        clusterEnvironment='dev'
        currentImage='apache/seatunnel:3.1.0'
      />,
    );
    fireEvent.click(screen.getByTestId('mock-pick-image'));
    fireEvent.click(screen.getByTestId('k8s-upgrade-submit'));
    await waitFor(() => {
      expect(upgradeK8sImage).toHaveBeenCalledWith(
        2,
        'apache/seatunnel:3.2.0',
        '3.2.0',
      );
    });
    expect(screen.queryByTestId('k8s-upgrade-prod-confirm-dialog')).toBeNull();
  });

  it('ClusterPlugins upgrades uninstall confirm on prod using getCluster fallback metadata', async () => {
    renderWithIntl(<ClusterPlugins clusterId={1} />);

    await screen.findByTestId('cluster-plugin-view-jdbc-2.3.12');
    expect(screen.getByText(zhMessages.workbenchStudio.production)).toBeInTheDocument();

    fireEvent.click(screen.getByRole('checkbox', {name: 'jdbc'}));
    const batchBar = await screen.findByTestId('cluster-plugins-batch-bar');
    fireEvent.click(batchBar.querySelector('button:last-of-type')!);

    const confirmDialog = await screen.findByTestId(
      'cluster-plugins-uninstall-confirm-dialog',
    );
    expect(confirmDialog.textContent).toContain(
      zhMessages.plugin.prodConfirmUninstallTitle,
    );
    expect(confirmDialog.textContent).toContain('prod-fallback');
    expect(uninstallPlugin).not.toHaveBeenCalled();

    fireEvent.click(screen.getByTestId('cluster-plugins-uninstall-confirm-submit'));
    await waitFor(() => {
      expect(uninstallPlugin).toHaveBeenCalledWith(1, 'jdbc');
    });
  });

  it('ClusterPlugins keeps standard uninstall copy on dev clusters', async () => {
    renderWithIntl(
      <ClusterPlugins
        clusterId={2}
        clusterName='dev-cluster'
        clusterEnvironment='dev'
      />,
    );

    await screen.findByTestId('cluster-plugin-view-jdbc-2.3.12');
    expect(screen.queryByText(zhMessages.workbenchStudio.production)).toBeNull();

    fireEvent.click(screen.getByRole('checkbox', {name: 'jdbc'}));
    const batchBar = await screen.findByTestId('cluster-plugins-batch-bar');
    fireEvent.click(batchBar.querySelector('button:last-of-type')!);

    const confirmDialog = await screen.findByTestId(
      'cluster-plugins-uninstall-confirm-dialog',
    );
    expect(confirmDialog.textContent).toContain(zhMessages.plugin.uninstallPlugin);
    expect(confirmDialog.textContent).not.toContain(
      zhMessages.plugin.prodConfirmUninstallTitle,
    );
  });
});
