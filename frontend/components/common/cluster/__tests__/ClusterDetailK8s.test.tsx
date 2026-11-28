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
import {
  ClusterStatus,
  DeploymentMode,
  type ClusterInfo,
} from '@/lib/services/cluster/types';
import {ClusterDetail} from '../ClusterDetail';

const mockPush = vi.hoisted(() => vi.fn());
let currentSearch = 'tab=runtime&view=webui';
const mockReplace = vi.hoisted(() =>
  vi.fn((url: string) => {
    const idx = url.indexOf('?');
    currentSearch = idx >= 0 ? url.slice(idx + 1) : '';
  }),
);

vi.mock('next/navigation', () => ({
  useRouter: () => ({push: mockPush, replace: mockReplace}),
  usePathname: () => '/clusters/14',
  useSearchParams: () => new URLSearchParams(currentSearch),
}));

vi.mock('@/lib/toast', () => ({
  toast: {
    success: vi.fn(),
    error: vi.fn(),
    warning: vi.fn(),
    info: vi.fn(),
  },
}));

vi.mock('@/components/common/onboarding/OnboardingContext', () => ({
  useOnboardingOptional: () => null,
}));

vi.mock('../ClusterPlugins', () => ({
  ClusterPlugins: ({readOnly}: {readOnly?: boolean}) => (
    <div data-testid='cluster-plugins-stub' data-readonly={String(Boolean(readOnly))} />
  ),
}));
vi.mock('../ClusterConfigs', () => ({
  ClusterConfigs: ({readOnly}: {readOnly?: boolean}) => (
    <div data-testid='cluster-configs-stub' data-readonly={String(Boolean(readOnly))} />
  ),
}));
vi.mock('../EngineEventChannelCard', () => ({
  EngineEventChannelCard: () => null,
}));
vi.mock('../detail/ClusterOverviewTab', () => ({
  ClusterOverviewTab: ({isReadOnly}: {isReadOnly?: boolean}) => (
    <div data-testid='cluster-overview-stub' data-readonly={String(Boolean(isReadOnly))} />
  ),
}));
vi.mock('../detail/ClusterOpsTab', () => ({
  ClusterOpsTab: ({
    readOnly,
    supportsUpgradeImage,
  }: {
    readOnly?: boolean;
    supportsUpgradeImage?: boolean;
  }) => (
    <div
      data-testid='cluster-ops-stub'
      data-readonly={String(Boolean(readOnly))}
      data-upgrade={String(Boolean(supportsUpgradeImage))}
    />
  ),
}));
vi.mock('../K8sNodesPanel', () => ({
  K8sNodesPanel: ({readOnly}: {readOnly?: boolean}) => (
    <div data-testid='k8s-nodes-panel-stub' data-readonly={String(Boolean(readOnly))} />
  ),
}));
vi.mock('../AddNodeDialog', () => ({AddNodeDialog: () => null}));
vi.mock('../EditNodeDialog', () => ({EditNodeDialog: () => null}));
vi.mock('../RemoveNodeDialog', () => ({RemoveNodeDialog: () => null}));
vi.mock('../EditClusterDialog', () => ({EditClusterDialog: () => null}));
vi.mock('../K8sUpgradeImageDialog', () => ({K8sUpgradeImageDialog: () => null}));
vi.mock('../ClusterNodeLogDialog', () => ({
  ClusterNodeLogDialog: () => null,
}));
vi.mock('../scale/ScaleOperationProgress', () => ({
  ScaleOperationProgress: () => null,
}));
vi.mock('../SeaTunnelObserveMenu', () => ({
  SeaTunnelObserveMenu: () => null,
}));
vi.mock('../RuntimeStorageEditor', () => ({
  RuntimeStorageEditor: () => null,
}));
vi.mock('../RuntimeStorageFileExplorer', () => ({
  RuntimeStorageFileExplorer: () => null,
}));
vi.mock('@/components/common/sync/CheckpointPanels', () => ({
  CheckpointInspectDialog: () => null,
}));

const getClusterSafe = vi.hoisted(() => vi.fn());
const getNodesSafe = vi.hoisted(() => vi.fn());
const getClusterStatusSafe = vi.hoisted(() => vi.fn());
const getRuntimeStorageSafe = vi.hoisted(() => vi.fn());
const listRuntimeStorageSafe = vi.hoisted(() => vi.fn());
const getStxJavaProxyStatusSafe = vi.hoisted(() => vi.fn());
const getK8sPods = vi.hoisted(() => vi.fn());

vi.mock('@/lib/services', () => ({
  default: {
    cluster: {
      getClusterSafe,
      getNodesSafe,
      getClusterStatusSafe,
      getNodeJavaRuntime: vi.fn(),
      getRuntimeStorageSafe,
      listRuntimeStorageSafe,
      getStxJavaProxyStatusSafe,
      getK8sPods,
      startClusterSafe: vi.fn(),
      stopClusterSafe: vi.fn(),
      restartClusterSafe: vi.fn(),
      deleteClusterSafe: vi.fn(),
    },
    clusterScale: {
      listOperations: vi.fn().mockResolvedValue([]),
    },
    diagnostics: {
      getErrorGroupsSafe: vi.fn().mockResolvedValue({
        success: true,
        data: {items: [], total: 0},
      }),
    },
    monitoring: {
      getClusterOverviewSafe: vi.fn().mockResolvedValue({success: true, data: null}),
    },
    sync: {
      getEventChannel: vi.fn().mockResolvedValue(null),
    },
    stUpgrade: {
      listTasksSafe: vi.fn().mockResolvedValue({success: true, data: {items: [], total: 0}}),
    },
  },
}));

vi.mock('@/lib/services/monitor', () => ({
  listProcessEvents: vi.fn().mockResolvedValue({events: [], total: 0}),
}));

vi.mock('@/lib/timezone', () => ({
  formatDateTimeMinuteTz: (value: string) => value,
}));

function makeK8sCluster(): ClusterInfo {
  return {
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
        namespace: 'seatunnel-e2e-session',
        master_service_name: 'e2esess-master',
        master_http_port: 8080,
        hazelcast_port: 5801,
      },
    },
    node_count: 2,
    online_nodes: 2,
    health_status: 'healthy',
    created_at: '2026-11-28T00:00:00Z',
    updated_at: '2026-11-28T00:00:00Z',
  };
}

describe('ClusterDetail K8s WebUI deep link and runtime storage list guard', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    currentSearch = 'tab=runtime&view=webui';
    Object.defineProperty(window, 'matchMedia', {
      writable: true,
      value: (query: string) => ({
        matches: false,
        media: query,
        onchange: null,
        addListener: () => undefined,
        removeListener: () => undefined,
        addEventListener: () => undefined,
        removeEventListener: () => undefined,
        dispatchEvent: () => false,
      }),
    });

    getClusterSafe.mockResolvedValue({success: true, data: makeK8sCluster()});
    getNodesSafe.mockResolvedValue({success: true, data: []});
    getClusterStatusSafe.mockResolvedValue({
      success: true,
      data: {
        cluster_id: 14,
        cluster_name: 'e2e-session',
        status: ClusterStatus.RUNNING,
        online_nodes: 2,
        total_nodes: 2,
        offline_nodes: 0,
        health_status: 'healthy',
        nodes: [],
      },
    });
    getK8sPods.mockResolvedValue([]);
    getStxJavaProxyStatusSafe.mockResolvedValue({
      success: true,
      data: {enabled: false, service_status: 'stopped'},
    });
    getRuntimeStorageSafe.mockResolvedValue({
      success: true,
      data: {
        cluster_id: 14,
        config_source: 'k8s_configmap',
        checkpoint: {
          kind: 'checkpoint',
          enabled: true,
          storage_type: 'LOCAL_FILE',
          external: false,
          namespace: '/tmp/seatunnel/checkpoint_snapshot',
          size_available: false,
          total_size_bytes: 0,
          cleanup_supported: false,
        },
        imap: {
          kind: 'imap',
          enabled: false,
          storage_type: 'DISABLED',
          external: false,
          size_available: false,
          total_size_bytes: 0,
          cleanup_supported: false,
        },
      },
    });
    listRuntimeStorageSafe.mockResolvedValue({success: true, data: {items: []}});
  });

  it('opens the WebUI iframe directly on ?tab=runtime&view=webui and skips runtime-storage list for K8s LOCAL_FILE', async () => {
    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <ClusterDetail clusterId={14} />
      </NextIntlClientProvider>,
    );

    const iframe = await screen.findByTitle('SeaTunnel Web UI');
    expect(iframe).toHaveAttribute('src', '/api/v1/clusters/14/webui/');

    await waitFor(() => {
      expect(getRuntimeStorageSafe).toHaveBeenCalledWith(14);
    });
    expect(listRuntimeStorageSafe).not.toHaveBeenCalled();
  });

  it('redirects legacy K8s App Template /clusters/:id routes to /clusters?template=<id>&panel=<mapped> without polling runtime storage or proxy', async () => {
    const appTemplate: ClusterInfo = {
      ...makeK8sCluster(),
      id: 21,
      name: 'ui-e2e-app',
      cluster_code: 'ui-e2e-app',
      infra_type: 'kubernetes_application_template',
      status: ClusterStatus.STOPPED,
      node_count: 0,
      online_nodes: 0,
      config: {
        kubernetes_application: {
          image: 'apache/seatunnel:2.3.13',
          namespace: 'seatunnel-app-ns',
          config_source: {mode: 'image_default'},
        },
      },
    };
    getClusterSafe.mockResolvedValue({success: true, data: appTemplate});

    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <ClusterDetail clusterId={21} />
      </NextIntlClientProvider>,
    );

    await waitFor(() => {
      expect(mockReplace).toHaveBeenCalledWith(
        '/clusters?scope=app_templates&template=21&panel=proxy',
      );
    });
    expect(screen.queryByTestId('cluster-detail-page')).not.toBeInTheDocument();
    expect(getRuntimeStorageSafe).not.toHaveBeenCalled();
    expect(listRuntimeStorageSafe).not.toHaveBeenCalled();
    expect(getStxJavaProxyStatusSafe).not.toHaveBeenCalled();
  });

  it('routes parent template button on ephemeral K8s App Instance detail page to /clusters?template=<parentId>&panel=overview', async () => {
    currentSearch = '';
    const appInstance: ClusterInfo = {
      ...makeK8sCluster(),
      id: 22,
      name: 'ui-e2e-app-run-1',
      cluster_code: 'ui-e2e-app-run-1',
      infra_type: 'kubernetes_application_instance',
      parent_cluster_id: 21,
      source_job_instance_id: 99,
      status: ClusterStatus.RUNNING,
      node_count: 0,
      online_nodes: 0,
    };
    getClusterSafe.mockResolvedValue({success: true, data: appInstance});
    getClusterStatusSafe.mockResolvedValue({
      success: true,
      data: {
        cluster_id: 22,
        cluster_name: 'ui-e2e-app-run-1',
        status: ClusterStatus.RUNNING,
        online_nodes: 0,
        total_nodes: 0,
        offline_nodes: 0,
        health_status: 'healthy',
        nodes: [],
      },
    });

    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <ClusterDetail clusterId={22} />
      </NextIntlClientProvider>,
    );

    const parentBtn = await screen.findByRole('button', {
      name: `${zh.cluster.k8s.appParentTemplate} #21`,
    });
    fireEvent.click(parentBtn);
    expect(mockPush).toHaveBeenCalledWith(
      '/clusters?scope=app_templates&template=21&panel=overview',
    );

    const sourceJobBtn = screen.getByRole('button', {
      name: `${zh.cluster.k8s.appOpenSourceJob} #99`,
    });
    fireEvent.click(sourceJobBtn);
    expect(mockPush).toHaveBeenCalledWith('/workbench?job=99');
  });

  it('shows terminal read-only banner and enforces readOnly across panels for stopped or error ephemeral App instances', async () => {
    currentSearch = 'tab=configs';
    const terminalInstance: ClusterInfo = {
      ...makeK8sCluster(),
      id: 23,
      name: 'ui-e2e-app-run-finished',
      cluster_code: 'ui-e2e-app-run-finished',
      infra_type: 'kubernetes_application_instance',
      parent_cluster_id: 21,
      source_job_instance_id: 99,
      status: ClusterStatus.STOPPED,
      node_count: 0,
      online_nodes: 0,
    };
    getClusterSafe.mockResolvedValue({success: true, data: terminalInstance});
    getClusterStatusSafe.mockResolvedValue({
      success: true,
      data: {
        cluster_id: 23,
        cluster_name: 'ui-e2e-app-run-finished',
        status: ClusterStatus.ERROR,
        online_nodes: 0,
        total_nodes: 0,
        offline_nodes: 0,
        health_status: 'unhealthy',
        nodes: [],
      },
    });

    const {rerender} = render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <ClusterDetail clusterId={23} />
      </NextIntlClientProvider>,
    );

    const banner = await screen.findByTestId('k8s-app-instance-readonly-banner');
    expect(banner).toHaveTextContent(zh.cluster.k8s.appInstanceTerminalBannerTitle);
    expect(screen.getByTestId('cluster-configs-stub')).toHaveAttribute(
      'data-readonly',
      'true',
    );
    expect(
      screen.getByRole('button', {
        name: `${zh.cluster.k8s.appParentTemplate} #21`,
      }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('button', {
        name: `${zh.cluster.k8s.appOpenSourceJob} #99`,
      }),
    ).toBeInTheDocument();

    currentSearch = 'tab=nodes';
    rerender(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <ClusterDetail clusterId={23} />
      </NextIntlClientProvider>,
    );
    expect(await screen.findByTestId('k8s-nodes-panel-stub')).toHaveAttribute(
      'data-readonly',
      'true',
    );

    currentSearch = 'tab=plugins';
    rerender(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <ClusterDetail clusterId={23} />
      </NextIntlClientProvider>,
    );
    expect(await screen.findByTestId('cluster-plugins-stub')).toHaveAttribute(
      'data-readonly',
      'true',
    );

    currentSearch = 'tab=ops';
    rerender(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <ClusterDetail clusterId={23} />
      </NextIntlClientProvider>,
    );
    const opsStub = await screen.findByTestId('cluster-ops-stub');
    expect(opsStub).toHaveAttribute('data-readonly', 'true');
    expect(opsStub).toHaveAttribute('data-upgrade', 'false');
  });
});
