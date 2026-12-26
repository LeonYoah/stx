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
  AgentStatus,
  HostStatus,
  HostType,
  type HostInfo,
} from '@/lib/services/host/types';
import {DeploymentMode, type NodeInfo} from '@/lib/services/cluster/types';
import {AddNodeDialog} from '../AddNodeDialog';
import {CreateClusterDialog} from '../CreateClusterDialog';
import {ClusterDeployWizard} from '../ClusterDeployWizard';
import {
  deriveK8sSessionHeapMB,
  K8sResourcesStep,
} from '../wizard/K8sResourcesStep';
import {deriveLinkedProxyNodePort} from '@/components/common/k8s/K8sJavaProxySection';
import {K8sImagePullSecretField} from '@/components/common/k8s/K8sImagePullSecretField';
import {INITIAL_K8S_WIZARD_FORM, type K8sWizardFormState} from '../wizard/types';

const mockIsAdmin = vi.hoisted(() => ({value: true}));
vi.mock('@/hooks/use-auth', () => ({
  useAuth: () => ({
    user: {id: 1, username: 'tester', is_admin: mockIsAdmin.value},
    isAuthenticated: true,
    isLoading: false,
    error: null,
  }),
}));

vi.mock('@/components/common/java/JavaHomePicker', () => ({
  JavaHomePicker: () => null,
}));
const planScaleOut = vi.hoisted(() => vi.fn());
const submitScaleOut = vi.hoisted(() => vi.fn());
const mockPush = vi.hoisted(() => vi.fn());
const getHostsSafe = vi.hoisted(() => vi.fn());
const getAllHostsByTypeSafe = vi.hoisted(() => vi.fn());
const listK8sNamespaces = vi.hoisted(() => vi.fn());
const listK8sNamespaceObjects = vi.hoisted(() => vi.fn().mockResolvedValue([]));
const getK8sNodeSchedulingSafe = vi.hoisted(() =>
  vi.fn().mockResolvedValue({
    available: false,
    reason: 'forbidden',
    node_count: 0,
    labels: [],
    taints: [],
    nodes: [],
  }),
);
const discoverK8sClusters = vi.hoisted(() => vi.fn());
const createKubernetesCluster = vi.hoisted(() => vi.fn());
const toastSuccess = vi.hoisted(() => vi.fn());
const toastWarning = vi.hoisted(() => vi.fn());
const toastError = vi.hoisted(() => vi.fn());

vi.mock('next/navigation', () => ({
  useRouter: () => ({push: mockPush, replace: vi.fn()}),
  usePathname: () => '/clusters',
  useSearchParams: () => new URLSearchParams(),
}));

vi.mock('@/hooks/use-installer', () => ({
  usePackages: () => ({packages: null, loading: false, refresh: vi.fn()}),
}));

vi.mock('@/lib/services', () => ({
  default: {
    host: {
      getHostsSafe,
      getAllHostsByTypeSafe,
      listK8sNamespaces,
      listK8sNamespaceObjects,
      getK8sNodeSchedulingSafe,
      discoverK8sClusters,
    },
    clusterScale: {planScaleOut, submitScaleOut},
    cluster: {
      createKubernetesCluster,
      createClusterSafe: vi.fn(),
      addNodeSafe: vi.fn(),
      startStxJavaProxySafe: vi.fn(),
    },
    discovery: {
      discoverProcessesSafe: vi.fn(),
    },
    config: {
      initClusterConfigsSafe: vi.fn(),
    },
    installer: {
      runPrecheck: vi.fn(),
      startInstallation: vi.fn(),
      getInstallationStatus: vi.fn(),
    },
  },
}));

vi.mock('@/lib/toast', () => ({
  toast: {
    success: toastSuccess,
    warning: toastWarning,
    error: toastError,
    message: vi.fn(),
  },
}));

const listContainerRegistries = vi.hoisted(() => vi.fn());
vi.mock('@/lib/services/installer/registry.service', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/services/installer/registry.service')>();
  return {...actual, listContainerRegistries};
});

const apiClientPost = vi.hoisted(() => vi.fn());
vi.mock('@/lib/services/core/api-client', () => ({
  default: {post: apiClientPost, get: vi.fn(), put: vi.fn(), delete: vi.fn()},
}));

const K8S_HOST: HostInfo = {
  environment: 'dev',
  id: 7,
  name: 'k8s-staging',
  host_type: HostType.KUBERNETES,
  description: '',
  status: HostStatus.CONNECTED,
  agent_status: AgentStatus.NOT_INSTALLED,
  k8s_api_url: 'https://10.10.0.1:6443',
  k8s_namespace: 'seatunnel',
  k8s_auth_mode: 'kubeconfig',
  has_k8s_kubeconfig: true,
  has_k8s_token: false,
  cpu_usage: 0,
  memory_usage: 0,
  disk_usage: 0,
  last_check: null,
  is_online: true,
  created_at: '2026-11-20T08:00:00Z',
  updated_at: '2026-11-20T08:00:00Z',
};

describe('Unified Kubernetes Cluster Flows', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    Object.defineProperty(window, 'matchMedia', {
      writable: true,
      value: vi.fn().mockImplementation((query: string) => ({
        matches: false,
        media: query,
        addEventListener: vi.fn(),
        removeEventListener: vi.fn(),
      })),
    });
    if (!HTMLElement.prototype.hasPointerCapture) {
      HTMLElement.prototype.hasPointerCapture = () => false;
    }
    if (!HTMLElement.prototype.scrollIntoView) {
      HTMLElement.prototype.scrollIntoView = () => {};
    }

    getAllHostsByTypeSafe.mockImplementation(async (hostType?: HostType) => ({
      success: true,
      hosts: hostType === HostType.KUBERNETES ? [K8S_HOST] : [],
    }));
    getHostsSafe.mockImplementation(
      async (params?: {host_type?: HostType}) => {
        if (params?.host_type === HostType.KUBERNETES) {
          return {success: true, data: {hosts: [K8S_HOST], total: 1}};
        }
        return {success: true, data: {hosts: [], total: 0}};
      },
    );
    listK8sNamespaces.mockResolvedValue(['seatunnel', 'default']);
    discoverK8sClusters.mockResolvedValue([
      {
        base_name: 'st-deploy',
        namespace: 'seatunnel',
        master: {
          kind: 'Deployment',
          name: 'st-deploy-master',
          replicas: 2,
          ready_replicas: 2,
          image: 'apache/seatunnel:3.1.0-custom',
        },
        worker: {
          kind: 'Deployment',
          name: 'st-deploy-worker',
          replicas: 3,
          ready_replicas: 3,
          image: 'apache/seatunnel:3.1.0-custom',
        },
        services: ['st-deploy-master', 'st-deploy'],
        configmap_name: 'st-deploy-config',
        label_selector: 'app=st-deploy',
        master_http_port: 8080,
        hazelcast_port: 5801,
      },
    ]);
  });

  it('keeps the existing cluster environment when adding a host and warns before a production restart', async () => {
    const host = {
      ...K8S_HOST,
      name: 'dev-machine',
      host_type: HostType.BARE_METAL,
      ip_address: '',
      agent_status: AgentStatus.INSTALLED,
    };
    getHostsSafe.mockResolvedValue({
      success: true,
      data: {hosts: [host], total: 1},
    });
    const existing = {
      host_id: 12,
      host_name: 'prod-machine',
      host_environment: 'prod',
      id: 42,
    } as NodeInfo;
    planScaleOut.mockResolvedValue({
      kind: 'scale_out',
      can_submit: true,
      mode: 'install',
      target: {host_id: host.id, host_name: host.name, install_dir: '/tmp/stx'},
      checks: [],
      members_before: [],
      members_after: [],
      loopback_nodes: [],
      plugins_to_replay: [],
      steps: [],
      rolling_restart: {
        available: true,
        recommended: true,
        nodes: [{node_id: 42, host_id: 12, host_name: existing.host_name}],
      },
    });
    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <AddNodeDialog
          open
          clusterId={98}
          clusterEnvironment='test'
          existingNodes={[existing]}
          deploymentMode={DeploymentMode.HYBRID}
          onOpenChange={vi.fn()}
          onSuccess={vi.fn()}
        />
      </NextIntlClientProvider>,
    );
    const select = await screen.findByRole('combobox', {
      name: zh.cluster.selectHost,
    });
    fireEvent.keyDown(select, {key: 'Enter'});
    fireEvent.click(
      await screen.findByRole('option', {
        name: `${zh.workbenchStudio.developmentEnv} · dev-machine`,
      }),
    );
    expect(screen.getByRole('alert')).toHaveTextContent('dev-machine');
    expect(
      screen.queryByRole('combobox', {
        name: zh.workbenchStudio.clusterEnvironment,
      }),
    ).toBeNull();
    fireEvent.click(screen.getByRole('button', {name: zh.cluster.scale.next}));
    expect(planScaleOut).toHaveBeenCalledWith(98, {host_id: host.id});
    await screen.findByRole('button', {name: zh.cluster.scale.submitScaleOut});
    expect(screen.getByRole('alert')).toHaveTextContent('prod-machine');
    fireEvent.click(screen.getByRole('button', {name: zh.cluster.scale.back}));
    fireEvent.click(screen.getByRole('button', {name: zh.common.cancel}));
    expect(submitScaleOut).not.toHaveBeenCalled();
  });

  it('derives environment only for uniform selections and preserves manual edits and clears', async () => {
    const hosts = ['dev', 'dev', 'prod', ''].map((environment, index) => ({
      ...K8S_HOST,
      environment,
      id: index + 1,
      host_type: HostType.BARE_METAL,
      agent_status: AgentStatus.INSTALLED,
      name: `machine-${index + 1}`,
    }));
    getHostsSafe.mockImplementation(async ({current}: {current: number}) => ({
      success: true,
      data: {
        hosts: hosts.slice((current - 1) * 2, current * 2),
        total: hosts.length,
      },
    }));
    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <CreateClusterDialog open onOpenChange={vi.fn()} onSuccess={vi.fn()} />
      </NextIntlClientProvider>,
    );
    const toggle = async (id: number) =>
      fireEvent.click(
        await screen.findByRole('checkbox', {name: `machine-${id}`}),
      );
    const field = () =>
      screen.getByRole('combobox', {
        name: zh.workbenchStudio.clusterEnvironment,
      });
    const check = async (label: string) =>
      waitFor(() => expect(field()).toHaveTextContent(label));
    const set = async (label: string) => {
      fireEvent.keyDown(field(), {key: 'Enter'});
      fireEvent.click(await screen.findByRole('option', {name: label}));
    };
    const {developmentEnv, unsetEnv, production, testEnv} = zh.workbenchStudio;
    await toggle(1);
    await toggle(2);
    await check(developmentEnv);
    expect(getHostsSafe).toHaveBeenCalledWith(
      expect.objectContaining({
        current: 2,
        agent_status: AgentStatus.INSTALLED,
      }),
    );
    const filter = screen.getByRole('combobox', {
      name: zh.workbenchStudio.hostEnvironment,
    });
    fireEvent.keyDown(filter, {key: 'Enter'});
    fireEvent.click(await screen.findByRole('option', {name: production}));
    expect(screen.queryByRole('checkbox', {name: 'machine-1'})).toBeNull();
    expect(screen.getByRole('checkbox', {name: 'machine-3'})).toBeVisible();
    fireEvent.keyDown(filter, {key: 'Enter'});
    fireEvent.click(
      await screen.findByRole('option', {
        name: zh.workbenchStudio.allHostEnvironments,
      }),
    );
    await toggle(3);
    await check(developmentEnv);
    await toggle(3);
    await check(developmentEnv);
    await toggle(4);
    await check(developmentEnv);
    await set(production);
    await toggle(1);
    await check(production);
    const alerts = screen.getAllByRole('alert').map((el) => el.textContent).join(' ');
    expect(alerts).toContain('machine-2');
    expect(alerts).toContain('machine-4');
    await set(testEnv);
    await toggle(4);
    await check(testEnv);
    fireEvent.keyDown(field(), {key: 'Enter'});
    expect(screen.queryByRole('option', {name: unsetEnv})).toBeNull();
    fireEvent.click(await screen.findByRole('option', {name: developmentEnv}));
    await toggle(1);
    await check(developmentEnv);
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('CreateClusterDialog adopts discovered K8s Deployment cluster preserving workload_kind and image', async () => {
    const onSuccess = vi.fn();
    createKubernetesCluster.mockResolvedValue({
      cluster: {id: 55},
      proxy_status: {
        healthy: false,
        message: 'pod pending',
        pod_events: ['Pulling image'],
      },
    });

    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <CreateClusterDialog
          open
          onOpenChange={vi.fn()}
          onSuccess={onSuccess}
        />
      </NextIntlClientProvider>,
    );

    fireEvent.click(
      screen.getByRole('button', {name: zh.host.types.kubernetes}),
    );

    const candidate = await screen.findByTestId('k8s-discovered-card-0');
    fireEvent.click(candidate);

    expect(await screen.findByText(zh.configCheck.readOnly)).toBeVisible();
    expect(document.getElementById('k8s-adopt-name')).toHaveValue('st-deploy');
    expect(document.getElementById('k8s-adopt-master-svc')).toHaveValue(
      'st-deploy-master',
    );
    expect(document.getElementById('k8s-adopt-cluster-svc')).toHaveValue(
      'st-deploy',
    );

    fireEvent.click(
      screen.getByRole('button', {name: zh.cluster.registerCluster}),
    );

    await waitFor(() => {
      expect(createKubernetesCluster).toHaveBeenCalledTimes(1);
    });
    expect(createKubernetesCluster).toHaveBeenCalledWith(
      expect.objectContaining({
        name: 'st-deploy',
        environment: 'dev',
        host_id: 7,
        namespace: 'seatunnel',
        management_source: 'adopted',
        access_mode: 'in_cluster',
        master_replicas: 2,
        worker_replicas: 3,
        master_service_name: 'st-deploy-master',
        cluster_service_name: 'st-deploy',
        master_workload_name: 'st-deploy-master',
        worker_workload_name: 'st-deploy-worker',
        master_workload_kind: 'Deployment',
        worker_workload_kind: 'Deployment',
        configmap_name: 'st-deploy-config',
        label_selector: 'app=st-deploy',
        image: 'apache/seatunnel:3.1.0-custom',
      }),
    );
    expect(toastWarning).toHaveBeenCalled();
    expect(onSuccess).toHaveBeenCalledTimes(1);
  });

  it('CreateClusterDialog inherits external host access_mode, backfills NodePort/version/replicas, and aligns Scan button', async () => {
    const onSuccess = vi.fn();
    const externalHost: HostInfo = {
      ...K8S_HOST,
      id: 15,
      name: 'k8s-ext',
      k8s_namespace: 'seatunnel-e2e-session',
      k8s_access_mode: 'external',
    };
    getAllHostsByTypeSafe.mockImplementation(async (hostType?: HostType) => ({
      success: true,
      hosts: hostType === HostType.KUBERNETES ? [externalHost] : [],
    }));
    listK8sNamespaces.mockResolvedValue(['seatunnel-e2e-session', 'default']);
    discoverK8sClusters.mockResolvedValue([
      {
        base_name: 'e2esess',
        namespace: 'seatunnel-e2e-session',
        version: '3.1.0',
        master: {
          kind: 'StatefulSet',
          name: 'e2esess-master',
          replicas: 1,
          ready_replicas: 1,
          image: 'apache/seatunnel:3.1.0-e2e-upgrade',
        },
        worker: {
          kind: 'StatefulSet',
          name: 'e2esess-worker',
          replicas: 1,
          ready_replicas: 1,
          image: 'apache/seatunnel:3.1.0-e2e-upgrade',
        },
        services: ['e2esess', 'e2esess-master'],
        master_service_type: 'NodePort',
        master_node_port: 31398,
        configmap_name: 'e2esess-configs',
        label_selector: 'stx.seatunnel.apache.org/cluster-code=e2esess',
        master_http_port: 8080,
        hazelcast_port: 5801,
      },
    ]);
    createKubernetesCluster.mockResolvedValue({
      cluster: {id: 35},
      proxy_status: {healthy: true},
    });

    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <CreateClusterDialog
          open
          onOpenChange={vi.fn()}
          onSuccess={onSuccess}
        />
      </NextIntlClientProvider>,
    );

    fireEvent.click(
      screen.getByRole('button', {name: zh.host.types.kubernetes}),
    );

    const scanRow = await screen.findByTestId('k8s-adopt-scan-row');
    expect(scanRow.className).toContain('sm:items-end');
    expect(scanRow.innerHTML).not.toContain('sm:pt-5');
    const scanBtn = screen.getByTestId('k8s-adopt-scan-btn');
    expect(scanBtn.className).toMatch(/md/);

    const candidate = await screen.findByTestId('k8s-discovered-card-0');
    fireEvent.click(candidate);

    const nodePortHint = await screen.findByTestId('k8s-adopt-nodeport-hint');
    expect(nodePortHint.textContent).toContain('31398');
    expect(screen.queryByTestId('k8s-adopt-external-url')).not.toBeInTheDocument();

    fireEvent.click(
      screen.getByRole('button', {name: zh.cluster.registerCluster}),
    );

    await waitFor(() => {
      expect(createKubernetesCluster).toHaveBeenCalledTimes(1);
    });
    expect(createKubernetesCluster).toHaveBeenCalledWith(
      expect.objectContaining({
        name: 'e2esess',
        version: '3.1.0',
        host_id: 15,
        namespace: 'seatunnel-e2e-session',
        management_source: 'adopted',
        access_mode: 'external',
        master_node_port: 31398,
        master_replicas: 1,
        worker_replicas: 1,
        master_service_name: 'e2esess-master',
        cluster_service_name: 'e2esess',
        label_selector: 'stx.seatunnel.apache.org/cluster-code=e2esess',
        image: 'apache/seatunnel:3.1.0-e2e-upgrade',
      }),
    );
    expect(onSuccess).toHaveBeenCalledTimes(1);
  });

  it('CreateClusterDialog discloses required external_base_url when external host adopts non-NodePort service', async () => {
    const onSuccess = vi.fn();
    const externalHost: HostInfo = {
      ...K8S_HOST,
      id: 16,
      name: 'k8s-ext-clusterip',
      k8s_namespace: 'seatunnel',
      k8s_access_mode: 'external',
    };
    getAllHostsByTypeSafe.mockImplementation(async (hostType?: HostType) => ({
      success: true,
      hosts: hostType === HostType.KUBERNETES ? [externalHost] : [],
    }));
    discoverK8sClusters.mockResolvedValue([
      {
        base_name: 'st-cip',
        namespace: 'seatunnel',
        version: '3.1.0',
        master: {
          kind: 'StatefulSet',
          name: 'st-cip-master',
          replicas: 1,
          ready_replicas: 1,
          image: 'apache/seatunnel:3.1.0',
        },
        services: ['st-cip-master', 'st-cip'],
        master_service_type: 'ClusterIP',
        master_node_port: 0,
        master_http_port: 8080,
        hazelcast_port: 5801,
      },
    ]);
    createKubernetesCluster.mockResolvedValue({
      cluster: {id: 36},
      proxy_status: {healthy: true},
    });

    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <CreateClusterDialog
          open
          onOpenChange={vi.fn()}
          onSuccess={onSuccess}
        />
      </NextIntlClientProvider>,
    );

    fireEvent.click(
      screen.getByRole('button', {name: zh.host.types.kubernetes}),
    );

    const candidate = await screen.findByTestId('k8s-discovered-card-0');
    fireEvent.click(candidate);

    const externalUrlInput = await screen.findByTestId('k8s-adopt-external-url');
    expect(externalUrlInput).toBeInTheDocument();
    expect(screen.queryByTestId('k8s-adopt-nodeport-hint')).not.toBeInTheDocument();

    fireEvent.click(
      screen.getByRole('button', {name: zh.cluster.registerCluster}),
    );
    expect(createKubernetesCluster).not.toHaveBeenCalled();
    expect(
      await screen.findByText(zh.cluster.k8s.adoptExternalUrlRequired),
    ).toBeInTheDocument();

    fireEvent.change(externalUrlInput, {
      target: {value: 'http://10.0.0.1:30080'},
    });
    fireEvent.click(
      screen.getByRole('button', {name: zh.cluster.registerCluster}),
    );

    await waitFor(() => {
      expect(createKubernetesCluster).toHaveBeenCalledTimes(1);
    });
    expect(createKubernetesCluster).toHaveBeenCalledWith(
      expect.objectContaining({
        name: 'st-cip',
        access_mode: 'external',
        external_base_url: 'http://10.0.0.1:30080',
        master_replicas: 1,
      }),
    );
    expect(onSuccess).toHaveBeenCalledTimes(1);
  });

  it('CreateClusterDialog displays and adopts discovered Hybrid K8s cluster with hybrid_workload_name', async () => {
    const onSuccess = vi.fn();
    const externalHost: HostInfo = {
      ...K8S_HOST,
      id: 16,
      name: 'k8s-ext-hybrid',
      k8s_namespace: 'e2e-adopt-mix',
      k8s_access_mode: 'external',
    };
    getAllHostsByTypeSafe.mockImplementation(async (hostType?: HostType) => ({
      success: true,
      hosts: hostType === HostType.KUBERNETES ? [externalHost] : [],
    }));
    listK8sNamespaces.mockResolvedValue(['e2e-adopt-mix', 'default']);
    discoverK8sClusters.mockResolvedValue([
      {
        base_name: 'legacy-st',
        namespace: 'e2e-adopt-mix',
        deployment_mode: 'hybrid',
        version: '3.1.0',
        image: 'apache/seatunnel:3.1.0-e2e-adopt',
        hybrid: {
          kind: 'StatefulSet',
          name: 'legacy-st-hybrid',
          replicas: 2,
          ready_replicas: 2,
          image: 'apache/seatunnel:3.1.0-e2e-adopt',
        },
        hybrid_workload_name: 'legacy-st-hybrid',
        hybrid_workload_kind: 'StatefulSet',
        hybrid_replicas: 2,
        services: ['legacy-st-svc'],
        master_service_name: 'legacy-st-svc',
        master_service_type: 'ClusterIP',
        master_node_port: 0,
        label_selector: 'app=legacy-st',
        master_http_port: 8080,
        hazelcast_port: 5801,
      },
    ]);
    createKubernetesCluster.mockResolvedValue({
      cluster: {id: 40},
      proxy_status: {healthy: true},
    });

    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <CreateClusterDialog
          open
          onOpenChange={vi.fn()}
          onSuccess={onSuccess}
        />
      </NextIntlClientProvider>,
    );

    fireEvent.click(
      screen.getByRole('button', {name: zh.host.types.kubernetes}),
    );

    const candidate = await screen.findByTestId('k8s-discovered-card-0');
    expect(candidate.textContent).toContain(zh.cluster.k8s.modeHybrid);
    expect(candidate.textContent).toContain('H 2/2');
    expect(candidate.textContent).toContain('ClusterIP');
    fireEvent.click(candidate);

    const externalUrlInput = await screen.findByTestId('k8s-adopt-external-url');
    fireEvent.change(externalUrlInput, {
      target: {value: 'http://127.0.0.1:18089'},
    });

    fireEvent.click(
      screen.getByRole('button', {name: zh.cluster.registerCluster}),
    );

    await waitFor(() => {
      expect(createKubernetesCluster).toHaveBeenCalledTimes(1);
    });
    expect(createKubernetesCluster).toHaveBeenCalledWith(
      expect.objectContaining({
        name: 'legacy-st',
        host_id: 16,
        namespace: 'e2e-adopt-mix',
        management_source: 'adopted',
        deployment_mode: 'hybrid',
        hybrid_workload_name: 'legacy-st-hybrid',
        hybrid_replicas: 2,
        master_workload_kind: 'StatefulSet',
        master_service_name: 'legacy-st-svc',
        label_selector: 'app=legacy-st',
        external_base_url: 'http://127.0.0.1:18089',
        version: '3.1.0',
        image: 'apache/seatunnel:3.1.0-e2e-adopt',
      }),
    );
    expect(onSuccess).toHaveBeenCalledTimes(1);
  });

  it('ClusterDeployWizard walks the unified 6-step Kubernetes wizard and deploys stx_deployed cluster', async () => {
    const onComplete = vi.fn();
    const onOpenChange = vi.fn();
    createKubernetesCluster.mockResolvedValue({
      cluster: {id: 88},
      proxy_status: {healthy: true},
    });
    listContainerRegistries.mockResolvedValue([
      {id: 1, host: 'docker.io', is_system: true, probe_status: 'public'},
    ]);
    getAllHostsByTypeSafe.mockResolvedValue({success: true, hosts: [K8S_HOST]});
    apiClientPost.mockImplementation((url: string) => {
      if (url === '/clusters/k8s/precheck') {
        return Promise.resolve({
          data: {
            passed: true,
            items: [{name: 'api_connectivity', passed: true, level: 'info', message: 'ok'}],
          },
        });
      }
      return Promise.resolve({data: {}});
    });

    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <ClusterDeployWizard
          open
          onOpenChange={onOpenChange}
          onComplete={onComplete}
        />
      </NextIntlClientProvider>,
    );

    expect(screen.getByText('1 / 7')).toBeInTheDocument();
    fireEvent.click(
      screen.getByRole('button', {name: zh.host.types.kubernetes}),
    );
    expect(await screen.findByText('1 / 6')).toBeInTheDocument();

    fireEvent.change(await screen.findByTestId('k8s-name-input'), {
      target: {value: 'k8s-prod'},
    });
    expect(await screen.findByTestId('k8s-host-select')).toBeInTheDocument();
    fireEvent.change(screen.getByTestId('k8s-image-picker-tag-input'), {
      target: {value: '3.2.0'},
    });
    await waitFor(() => {
      expect(screen.getByTestId('k8s-version-input')).toHaveValue('3.2.0');
    });
    fireEvent.click(screen.getByRole('button', {name: zh.common.next}));

    expect(await screen.findByTestId('k8s-resources-step')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', {name: zh.common.next}));

    expect(await screen.findByTestId('k8s-config-step')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', {name: zh.common.next}));

    expect(await screen.findByTestId('k8s-precheck-item-api_connectivity')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', {name: zh.common.next}));

    await waitFor(() => {
      expect(createKubernetesCluster).toHaveBeenCalledTimes(1);
    });
    expect(createKubernetesCluster).toHaveBeenCalledWith(
      expect.objectContaining({
        name: 'k8s-prod',
        version: '3.2.0',
        host_id: 7,
        namespace: 'seatunnel',
        management_source: 'stx_deployed',
        image: 'apache/seatunnel:3.2.0',
        deployment_mode: 'separated',
        master_replicas: 1,
        worker_replicas: 2,
        master_http_port: 8080,
        hazelcast_port: 5801,
        java_proxy_mode: 'managed',
        enable_event_channel: true,
      }),
    );
  });

  it('K8s Session wizard links event report callback URL with loopback guard and passes stx_callback_url through precheck & deploy', async () => {
    const onOpenChange = vi.fn();
    const onComplete = vi.fn();
    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <ClusterDeployWizard
          open
          onOpenChange={onOpenChange}
          onComplete={onComplete}
        />
      </NextIntlClientProvider>,
    );

    fireEvent.click(
      screen.getByRole('button', {name: zh.host.types.kubernetes}),
    );
    fireEvent.change(await screen.findByTestId('k8s-name-input'), {
      target: {value: 'k8s-events-sess'},
    });
    expect(await screen.findByTestId('k8s-host-select')).toBeInTheDocument();
    fireEvent.change(screen.getByTestId('k8s-image-picker-tag-input'), {
      target: {value: '3.2.0'},
    });
    await waitFor(() => {
      expect(screen.getByTestId('k8s-version-input')).toHaveValue('3.2.0');
    });
    fireEvent.click(screen.getByRole('button', {name: zh.common.next}));
    expect(await screen.findByTestId('k8s-resources-step')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', {name: zh.common.next}));

    expect(await screen.findByTestId('k8s-config-step')).toBeInTheDocument();
    const callbackInput = await screen.findByTestId('k8s-stx-callback-url');
    expect(screen.getByTestId('k8s-stx-callback-inherit-hint')).toBeInTheDocument();

    fireEvent.change(callbackInput, {
      target: {value: 'http://127.0.0.1:17800'},
    });
    expect(
      screen.getByTestId('k8s-stx-callback-loopback-error'),
    ).toHaveTextContent(zh.cluster.k8s.stxCallbackUrlLoopbackError);
    expect(screen.getByRole('button', {name: zh.common.next})).toHaveAttribute(
      'aria-disabled',
      'true',
    );

    fireEvent.change(callbackInput, {
      target: {value: 'http://stx.stx-system.svc.cluster.local:17800'},
    });
    expect(
      screen.queryByTestId('k8s-stx-callback-loopback-error'),
    ).not.toBeInTheDocument();
    const nextBtn = screen.getByRole('button', {name: zh.common.next});
    expect(nextBtn).not.toHaveAttribute('aria-disabled', 'true');
    fireEvent.click(nextBtn);

    await waitFor(() => {
      expect(apiClientPost).toHaveBeenCalledWith(
        '/clusters/k8s/precheck',
        expect.objectContaining({
          enable_event_channel: true,
          stx_callback_url: 'http://stx.stx-system.svc.cluster.local:17800',
        }),
      );
    });
    fireEvent.click(screen.getByRole('button', {name: zh.common.next}));

    await waitFor(() => {
      expect(createKubernetesCluster).toHaveBeenCalledWith(
        expect.objectContaining({
          enable_event_channel: true,
          stx_callback_url: 'http://stx.stx-system.svc.cluster.local:17800',
        }),
      );
    });
  });

  it('K8sResourcesStep excludes control-plane stx-manager and keeps ServiceAccount optional without runner SA YAML guide', async () => {
    listK8sNamespaceObjects.mockImplementation(
      async (_hostId: number, _ns: string, kind: string) => {
        if (kind === 'serviceaccounts') {
          return ['stx-manager', 'default', 'custom-sa'];
        }
        return [];
      },
    );

    const onChange = vi.fn();
    const form: K8sWizardFormState = {
      ...INITIAL_K8S_WIZARD_FORM,
      name: 'st-k8s',
      cluster_code: 'stk8s',
      image: 'apache/seatunnel:3.2.0',
      version: '3.2.0',
      host_id: 7,
      namespace: 'seatunnel',
    };

    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <K8sResourcesStep form={form} onChange={onChange} />
      </NextIntlClientProvider>,
    );

    fireEvent.click(screen.getByTestId('k8s-advanced-toggle'));
    expect(screen.queryByTestId('k8s-checkpoint-pvc')).not.toBeInTheDocument();
    expect(screen.queryByTestId('k8s-engine-sa-template-toggle')).not.toBeInTheDocument();
    await waitFor(() => {
      expect(screen.getByTestId('k8s-service-account')).toHaveAttribute('role', 'combobox');
    });
    const saSelect = screen.getByTestId('k8s-service-account');
    fireEvent.keyDown(saSelect, {key: 'ArrowDown'});
    expect(await screen.findByRole('option', {name: 'custom-sa'})).toBeInTheDocument();
    expect(screen.queryByRole('option', {name: 'stx-manager'})).not.toBeInTheDocument();
  });

  it('deriveK8sSessionHeapMB mirrors backend 75% derivation and K8sResourcesStep supports editable heap with large-job 512MB hint', async () => {
    expect(deriveK8sSessionHeapMB('')).toBe(0);
    expect(deriveK8sSessionHeapMB('invalid')).toBe(0);
    expect(deriveK8sSessionHeapMB('256')).toBe(192);
    expect(deriveK8sSessionHeapMB('512')).toBe(384);
    expect(deriveK8sSessionHeapMB('1024')).toBe(768);
    expect(deriveK8sSessionHeapMB('2048')).toBe(1536);
    expect(deriveK8sSessionHeapMB('4096')).toBe(3072);
    expect(deriveK8sSessionHeapMB('8192')).toBe(6144);
    expect(deriveK8sSessionHeapMB('16384')).toBe(12288);
    expect(deriveK8sSessionHeapMB('32768')).toBe(24576);

    const onChange = vi.fn();
    const form: K8sWizardFormState = {
      ...INITIAL_K8S_WIZARD_FORM,
      host_id: 7,
      namespace: 'seatunnel',
      master_memory: '2048',
      worker_memory: '1024',
    };
    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <K8sResourcesStep form={form} onChange={onChange} />
      </NextIntlClientProvider>,
    );

    expect(screen.getByTestId('k8s-master-heap-hint').textContent).toContain(
      'Xms = Xmx = 1536 MB · 堆外 512 MB',
    );
    expect(screen.getByTestId('k8s-worker-heap-hint').textContent).toContain(
      '大任务不建议低于 512 MB',
    );
    fireEvent.change(screen.getByTestId('k8s-master-heap'), {target: {value: '1280'}});
    expect(onChange).toHaveBeenCalled();
    await waitFor(() => {
      expect(listK8sNamespaceObjects).toHaveBeenCalledWith(7, 'seatunnel', 'serviceaccounts');
    });
    expect(listK8sNamespaceObjects).not.toHaveBeenCalledWith(7, 'seatunnel', 'pvcs');
  });

  it('K8sImagePullSecretField hides on public docker.io, detects SA pullSecrets, and supports 3-state strategy + 1B linked proxy port', async () => {
    expect(deriveLinkedProxyNodePort('31808', 'external')).toBe(31808);
    expect(deriveLinkedProxyNodePort('18080', 'external')).toBe(0);
    expect(deriveLinkedProxyNodePort('18080', 'external', '31808')).toBe(31808);
    expect(deriveLinkedProxyNodePort('31808', 'in_cluster')).toBe(0);

    listContainerRegistries.mockResolvedValue([
      {id: 1, host: 'docker.io', is_system: true, has_auth: false},
      {id: 2, host: 'harbor.corp.com', has_auth: true},
    ]);
    listK8sNamespaceObjects.mockImplementation(
      async (_hostId: number, _ns: string, kind: string) => {
        if (kind === 'sa_pull_secrets') {
          return ['corp-harbor-secret'];
        }
        if (kind === 'secrets') {
          return ['corp-harbor-secret'];
        }
        return [];
      },
    );

    const onChange = vi.fn();
    const {rerender} = render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <K8sImagePullSecretField
          hostId={7}
          namespace='seatunnel'
          image='apache/seatunnel:3.1.0'
          strategy='auto'
          secretName=''
          onChange={onChange}
        />
      </NextIntlClientProvider>,
    );
    expect(screen.queryByTestId('k8s-pull-secret-section')).not.toBeInTheDocument();
    expect(screen.getByTestId('k8s-pull-secret-public-toggle')).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('k8s-pull-secret-public-toggle'));
    expect(screen.getByTestId('k8s-pull-secret-section')).toBeInTheDocument();
    expect(screen.queryByRole('button', {name: zh.cluster.k8s.pullStrategyClusterGlobal})).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', {name: zh.cluster.k8s.pullSecretCollapseAction}));
    expect(screen.queryByTestId('k8s-pull-secret-section')).not.toBeInTheDocument();

    rerender(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <K8sImagePullSecretField
          hostId={7}
          namespace='seatunnel'
          image='harbor.corp.com/team/seatunnel:3.1.0'
          serviceAccount='seatunnel-runner'
          strategy='auto'
          secretName=''
          onChange={onChange}
        />
      </NextIntlClientProvider>,
    );

    const detected = await screen.findByTestId('k8s-pull-secret-sa-detected');
    expect(detected.textContent).toContain('corp-harbor-secret');
    expect(listK8sNamespaceObjects).toHaveBeenCalledWith(
      7,
      'seatunnel',
      'sa_pull_secrets',
      {sa: 'seatunnel-runner'},
    );

    fireEvent.click(screen.getByTestId('k8s-pull-secret-override-btn'));
    expect(screen.getByTestId('k8s-pull-secret-section')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', {name: zh.cluster.k8s.pullStrategyManual}));
    expect(onChange).toHaveBeenCalledWith({strategy: 'manual', secretName: ''});

    onChange.mockClear();
    listK8sNamespaceObjects.mockImplementation(async () => []);
    rerender(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <K8sImagePullSecretField
          hostId={8}
          namespace='seatunnel-min'
          image='harbor.corp.com/team/seatunnel:3.1.0'
          serviceAccount='seatunnel-runner'
          strategy='auto'
          secretName=''
          onChange={onChange}
        />
      </NextIntlClientProvider>,
    );
    await waitFor(() => {
      expect(onChange).toHaveBeenCalledWith({strategy: 'cluster_global', secretName: ''});
    });
    expect(screen.getByTestId('k8s-pull-secret-hint').textContent).toContain('未开启自动代建 Secret');
  });

  it('K8sBasicContent and K8sAdoptClusterSection support searchable Namespace combobox and custom typing fallback', async () => {
    listK8sNamespaces.mockResolvedValue(['seatunnel', 'analytics']);
    listK8sNamespaceObjects.mockImplementation(
      async (_hostId: number, _ns: string, kind: string) =>
        kind === 'configmaps' ? ['adopt-cm-a', 'adopt-cm-b'] : [],
    );

    const {unmount} = render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <ClusterDeployWizard
          open
          onOpenChange={vi.fn()}
          onComplete={vi.fn()}
        />
      </NextIntlClientProvider>,
    );

    fireEvent.click(
      screen.getByRole('button', {name: zh.host.types.kubernetes}),
    );

    const nsInput = await screen.findByTestId('k8s-namespace-input');
    await waitFor(() => {
      expect(nsInput).toHaveAttribute('role', 'combobox');
    });
    fireEvent.focus(nsInput);
    expect(screen.getByRole('option', {name: 'analytics'})).toBeInTheDocument();

    fireEvent.change(nsInput, {target: {value: 'brand-new-ns'}});
    expect(
      await screen.findByText(`${zh.cluster.k8s.namespaceCreateNew}: brand-new-ns`),
    ).toBeInTheDocument();
    unmount();

    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <CreateClusterDialog
          open
          onOpenChange={vi.fn()}
          onSuccess={vi.fn()}
        />
      </NextIntlClientProvider>,
    );

    fireEvent.click(
      screen.getByRole('button', {name: zh.host.types.kubernetes}),
    );

    const adoptNsInput = await screen.findByTestId('k8s-adopt-namespace-input');
    await waitFor(() => {
      expect(adoptNsInput).toHaveAttribute('role', 'combobox');
    });
    fireEvent.focus(adoptNsInput);
    expect(screen.getByRole('option', {name: 'analytics'})).toBeInTheDocument();
    fireEvent.change(adoptNsInput, {target: {value: 'custom-adopt-ns'}});
    expect(adoptNsInput).toHaveValue('custom-adopt-ns');

    fireEvent.click(
      screen.getByRole('button', {name: zh.cluster.k8s.advancedWorkload}),
    );
    const adoptCmInput = screen.getByTestId('k8s-adopt-configmap');
    await waitFor(() => {
      expect(adoptCmInput).toHaveAttribute('role', 'combobox');
    });
    fireEvent.focus(adoptCmInput);
    expect(screen.getByRole('option', {name: 'adopt-cm-a'})).toBeInTheDocument();
  });

  it('K8sAdoptClusterSection disables already-adopted candidates and marks the adopting cluster', async () => {
    discoverK8sClusters.mockResolvedValue([
      {
        base_name: 'st-taken',
        namespace: 'seatunnel',
        already_adopted: true,
        adopted_cluster_id: 41,
        adopted_cluster_name: 'prod-existing',
        master: {kind: 'Deployment', name: 'st-taken-master', replicas: 1, ready_replicas: 1},
        worker: {kind: 'Deployment', name: 'st-taken-worker', replicas: 1, ready_replicas: 1},
      },
      {
        base_name: 'st-free',
        namespace: 'seatunnel',
        master: {kind: 'Deployment', name: 'st-free-master', replicas: 1, ready_replicas: 1},
        worker: {kind: 'Deployment', name: 'st-free-worker', replicas: 1, ready_replicas: 1},
      },
    ]);

    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <CreateClusterDialog
          open
          onOpenChange={vi.fn()}
          onSuccess={vi.fn()}
        />
      </NextIntlClientProvider>,
    );

    fireEvent.click(
      screen.getByRole('button', {name: zh.host.types.kubernetes}),
    );

    const adoptedCard = await screen.findByTestId('k8s-discovered-card-0');
    expect(adoptedCard).toBeDisabled();
    expect(adoptedCard).toHaveAttribute('aria-disabled', 'true');
    expect(screen.getByTestId('k8s-discovered-adopted-0')).toHaveTextContent(
      zh.cluster.k8s.alreadyAdopted.replace('{name}', 'prod-existing'),
    );

    fireEvent.click(adoptedCard);
    expect(document.getElementById('k8s-adopt-name')).not.toHaveValue('st-taken');

    const freeCard = screen.getByTestId('k8s-discovered-card-1');
    expect(freeCard).not.toBeDisabled();
    fireEvent.click(freeCard);
    expect(document.getElementById('k8s-adopt-name')).toHaveValue('st-free');
  });

  it('K8s precheck distinguishes passed, warning, and error items with colors and localized labels', async () => {
    getAllHostsByTypeSafe.mockResolvedValue({success: true, hosts: [K8S_HOST]});
    apiClientPost.mockImplementation((url: string) => {
      if (url === '/clusters/k8s/precheck') {
        return Promise.resolve({
          data: {
            passed: false,
            items: [
              {name: 'api_connectivity', passed: true, level: 'info', message: 'API reachable'},
              {name: 'sizing', passed: true, level: 'warning', message: 'heap below 512MB warning'},
              {name: 'rbac', passed: false, level: 'error', message: 'missing delete permission'},
            ],
          },
        });
      }
      return Promise.resolve({data: {}});
    });

    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <ClusterDeployWizard
          open
          onOpenChange={vi.fn()}
          onComplete={vi.fn()}
        />
      </NextIntlClientProvider>,
    );

    fireEvent.click(screen.getByRole('button', {name: zh.host.types.kubernetes}));
    fireEvent.change(await screen.findByTestId('k8s-name-input'), {
      target: {value: 'k8s-colors'},
    });
    fireEvent.change(screen.getByTestId('k8s-image-picker-tag-input'), {
      target: {value: '3.1.0'},
    });
    fireEvent.click(screen.getByRole('button', {name: zh.common.next}));
    expect(await screen.findByTestId('k8s-resources-step')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', {name: zh.common.next}));
    expect(await screen.findByTestId('k8s-config-step')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', {name: zh.common.next}));

    const apiItem = await screen.findByTestId('k8s-precheck-item-api_connectivity');
    const sizingItem = screen.getByTestId('k8s-precheck-item-sizing');
    const rbacItem = screen.getByTestId('k8s-precheck-item-rbac');

    expect(apiItem).toHaveAttribute('data-status', 'passed');
    expect(apiItem).toHaveClass('bg-emerald-500/10');
    expect(apiItem).toHaveTextContent(zh.cluster.k8s.precheckItems.api_connectivity);

    expect(sizingItem).toHaveAttribute('data-status', 'warning');
    expect(sizingItem).toHaveClass('bg-amber-500/10');
    expect(sizingItem).toHaveTextContent(zh.cluster.k8s.precheckStatusWarning);

    expect(rbacItem).toHaveAttribute('data-status', 'error');
    expect(rbacItem).toHaveClass('bg-destructive/10');
    expect(rbacItem).toHaveTextContent(zh.cluster.k8s.precheckStatusFailed);
  });

  it('requires production confirmation dialog on K8s deploy initial and retry when host is production', async () => {
    getAllHostsByTypeSafe.mockResolvedValue({
      success: true,
      hosts: [{...K8S_HOST, id: 9, name: 'k8s-prod-alias', environment: 'production'}],
    });
    listK8sNamespaces.mockResolvedValue(['seatunnel']);
    apiClientPost.mockImplementation((url: string) => {
      if (url === '/clusters/k8s/precheck') {
        return Promise.resolve({
          data: {
            passed: true,
            items: [{name: 'api_connectivity', passed: true, level: 'info', message: 'ok'}],
          },
        });
      }
      return Promise.resolve({data: {}});
    });
    createKubernetesCluster
      .mockRejectedValueOnce(new Error('transient error'))
      .mockResolvedValueOnce({cluster: {id: 55}, proxy_status: {healthy: true}});

    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <ClusterDeployWizard open onOpenChange={vi.fn()} />
      </NextIntlClientProvider>,
    );

    fireEvent.click(screen.getByRole('button', {name: zh.host.types.kubernetes}));
    fireEvent.change(await screen.findByTestId('k8s-name-input'), {
      target: {value: 'k8s-prod-cluster'},
    });
    fireEvent.change(screen.getByTestId('k8s-image-picker-tag-input'), {
      target: {value: '3.1.0'},
    });
    fireEvent.click(screen.getByRole('button', {name: zh.common.next}));
    expect(await screen.findByTestId('k8s-resources-step')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', {name: zh.common.next}));
    expect(await screen.findByTestId('k8s-config-step')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', {name: zh.common.next}));
    await screen.findByTestId('k8s-precheck-item-api_connectivity');

    fireEvent.click(screen.getByRole('button', {name: zh.common.next}));
    const dialog = await screen.findByRole('alertdialog');
    expect(dialog).toHaveTextContent('k8s-prod-alias (#9)');
    expect(createKubernetesCluster).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole('button', {name: zh.cluster.wizard.startDeploy}));
    await waitFor(() => expect(createKubernetesCluster).toHaveBeenCalledTimes(1));

    const retryBtn = await screen.findByRole('button', {
      name: zh.cluster.wizard.retryDeploy,
    });
    fireEvent.click(retryBtn);
    const retryDialog = await screen.findByRole('alertdialog');
    expect(retryDialog).toHaveTextContent('k8s-prod-alias (#9)');
    expect(createKubernetesCluster).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByRole('button', {name: zh.cluster.wizard.startDeploy}));
    await waitFor(() => expect(createKubernetesCluster).toHaveBeenCalledTimes(2));
  });
});
