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
import {CreateHostDialog} from '../CreateHostDialog';
import {HostDetail} from '../HostDetail';
import {HostTable} from '../HostTable';
import {K8sConnectGuideContent} from '../K8sConnectGuideContent';
import {K8sRBACTemplateSection} from '../K8sRBACTemplateSection';
import {LocalClusterGrantSection} from '../LocalClusterGrantSection';

const mockIsAdmin = vi.hoisted(() => ({value: true}));
vi.mock('@/hooks/use-auth', () => ({
  useAuth: () => ({
    user: {id: 1, username: 'tester', is_admin: mockIsAdmin.value},
    isAuthenticated: true,
    isLoading: false,
    error: null,
  }),
}));

const createHostSafe = vi.hoisted(() => vi.fn());
const updateHostSafe = vi.hoisted(() => vi.fn());
const getHostSafe = vi.hoisted(() => vi.fn());
const testK8sConnection = vi.hoisted(() => vi.fn());
const testK8sDraftConnection = vi.hoisted(() => vi.fn());
const inspectK8sKubeconfig = vi.hoisted(() => vi.fn());
const listK8sNamespaceObjects = vi.hoisted(() => vi.fn());
const getLocalClusterSafe = vi.hoisted(() => vi.fn());
const registerLocalClusterSafe = vi.hoisted(() => vi.fn());
const toastSuccess = vi.hoisted(() => vi.fn());
const toastError = vi.hoisted(() => vi.fn());

vi.mock('@/lib/services', () => ({
  default: {
    host: {
      getInstallCommandSafe: async () => ({
        success: true,
        data: {command: 'install'},
      }),
      createHostSafe,
      updateHostSafe,
      getHostSafe,
      testK8sConnection,
      testK8sDraftConnection,
      inspectK8sKubeconfig,
      listK8sNamespaceObjects,
      getLocalClusterSafe,
      registerLocalClusterSafe,
    },
    cluster: {
      getClustersSafe: vi
        .fn()
        .mockResolvedValue({success: true, data: {clusters: [], total: 0}}),
    },
    monitoring: {
      getAlertInstances: vi.fn().mockResolvedValue({alerts: [], total: 0}),
    },
  },
}));

vi.mock('@/lib/services/dashboard', () => ({
  HomeService: {
    getHosts: vi.fn().mockResolvedValue({hosts: [], summary: {}}),
    getClusters: vi.fn().mockResolvedValue({nodes: [], summary: {}}),
  },
}));

vi.mock('@/lib/toast', () => ({
  toast: {
    success: toastSuccess,
    warning: vi.fn(),
    error: toastError,
    message: vi.fn(),
  },
}));

const SAMPLE_KUBECONFIG = `apiVersion: v1
kind: Config
clusters:
- name: dev
  cluster:
    server: https://127.0.0.1:6443
- name: prod
  cluster:
    server: https://10.0.0.10:6443
contexts:
- name: dev
  context:
    cluster: dev
    user: admin
    namespace: seatunnel-dev
- name: prod
  context:
    cluster: prod
    user: admin
    namespace: seatunnel-prod
current-context: dev
users:
- name: admin
  user:
    token: kube-token
`;

const SAMPLE_VALID_JWT = `${'a'.repeat(40)}.${'b'.repeat(80)}.${'c'.repeat(60)}`;

async function chooseEnvironment(label: string) {
  HTMLElement.prototype.hasPointerCapture ??= () => false;
  HTMLElement.prototype.scrollIntoView ??= () => {};
  const field = screen.getByRole('combobox', {
    name: zh.workbenchStudio.hostEnvironment,
  });
  fireEvent.keyDown(field, {key: 'Enter'});
  fireEvent.click(await screen.findByRole('option', {name: label}));
}

function makeK8sHost(overrides: Partial<HostInfo> = {}): HostInfo {
  return {
    id: 42,
    name: 'k8s-prod',
    host_type: HostType.KUBERNETES,
    description: 'Production cluster',
    status: HostStatus.CONNECTED,
    agent_status: AgentStatus.NOT_INSTALLED,
    k8s_api_url: 'https://10.0.0.10:6443',
    k8s_namespace: 'seatunnel',
    k8s_auth_mode: 'kubeconfig',
    k8s_access_mode: 'in_cluster',
    has_k8s_kubeconfig: true,
    has_k8s_token: false,
    k8s_insecure_skip_tls: false,
    cpu_usage: 0,
    memory_usage: 0,
    disk_usage: 0,
    last_check: null,
    is_online: true,
    created_at: '2026-11-20T08:00:00Z',
    updated_at: '2026-11-20T08:00:00Z',
    ...overrides,
  };
}

describe('Kubernetes Host Onboarding, Dual-SA Split, Rotation & Cleanup', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockIsAdmin.value = true;
    inspectK8sKubeconfig.mockImplementation(async (_raw: string, preferredCtx?: string) => ({
      valid: true,
      current_context: 'dev',
      selected_context: preferredCtx || 'dev',
      contexts: [
        {
          name: 'dev',
          cluster: 'dev',
          user: 'admin',
          namespace: 'seatunnel-dev',
          server: 'https://127.0.0.1:6443',
          has_external_files: false,
          has_exec_plugin: false,
          has_loopback_server: true,
          credential_kind: 'token',
        },
        {
          name: 'prod',
          cluster: 'prod',
          user: 'admin',
          namespace: 'seatunnel-prod',
          server: 'https://10.0.0.10:6443',
          has_external_files: false,
          has_exec_plugin: false,
          has_loopback_server: false,
          credential_expires_at: '2030-01-01T00:00:00Z',
          credential_kind: 'service_account_jwt',
        },
      ],
      warnings: preferredCtx === 'prod' ? [] : ['loopback_server'],
    }));
    testK8sDraftConnection.mockResolvedValue({
      connected: true,
      server_version: 'v1.33.9',
      permission_mode: 'minimal',
      control_plane_sa: 'stx-manager',
      can_manage_rbac: false,
      can_list_namespaces: false,
      credential_expires_at: '2030-01-01T00:00:00Z',
      rbac: [
        {group: '', resource: 'pods', verb: 'get', scope: 'required', allowed: true},
        {group: '', resource: 'secrets', verb: 'create', scope: 'optional', allowed: false},
        {group: '', resource: 'namespaces', verb: 'list', scope: 'extended', allowed: false},
      ],
      elapsed_ms: 14,
    });
    testK8sConnection.mockResolvedValue({
      connected: true,
      server_version: 'v1.33.9',
      permission_mode: 'minimal',
      control_plane_sa: 'stx-manager',
      can_manage_rbac: false,
      can_list_namespaces: false,
      rbac: [],
      elapsed_ms: 12,
    });
    getHostSafe.mockResolvedValue({
      success: true,
      data: makeK8sHost({
        id: 101,
        name: 'k8s-dev',
        k8s_namespace: 'seatunnel-dev',
        k8s_access_mode: 'external',
      }),
    });
    listK8sNamespaceObjects.mockResolvedValue(['default']);
    getLocalClusterSafe.mockResolvedValue(null);
    registerLocalClusterSafe.mockResolvedValue({
      success: true,
      data: makeK8sHost({id: 9, name: 'local', k8s_auth_mode: 'in_cluster'}),
    });
    Object.defineProperty(window, 'matchMedia', {
      writable: true,
      value: vi.fn().mockImplementation((query: string) => ({
        matches: false,
        media: query,
        addEventListener: vi.fn(),
        removeEventListener: vi.fn(),
      })),
    });
  });

  it.each([HostType.BARE_METAL, HostType.DOCKER])(
    'creates %s with an explicit environment',
    async (hostType) => {
      const docker = hostType === HostType.DOCKER;
      createHostSafe.mockResolvedValue({
        success: true,
        data: makeK8sHost({host_type: hostType, environment: 'test'}),
      });
      const onSuccess = vi.fn();
      render(
        <NextIntlClientProvider locale='zh' messages={zh}>
          <CreateHostDialog open onOpenChange={vi.fn()} onSuccess={onSuccess} />
        </NextIntlClientProvider>,
      );
      if (docker) {
        fireEvent.click(screen.getByTestId('host-type-docker'));
      }
      fireEvent.change(document.getElementById('name')!, {
        target: {value: 'test-host'},
      });
      fireEvent.change(
        document.getElementById(docker ? 'docker_api_url' : 'ip_address')!,
        {target: {value: docker ? 'tcp://192.0.2.4:2375' : '192.0.2.4'}},
      );
      await chooseEnvironment(zh.workbenchStudio.testEnv);
      fireEvent.click(
        screen.getByRole('button', {
          name: docker
            ? zh.host.createHost
            : zh.host.installGuide.nextStepAgent,
        }),
      );
      await waitFor(() => expect(onSuccess).toHaveBeenCalledTimes(1));
      expect(createHostSafe).toHaveBeenCalledWith(
        expect.objectContaining({
          host_type: hostType,
          environment: 'test',
          name: 'test-host',
        }),
      );
    },
  );

  it('warns only when production and TLS verification is disabled, and explicitly clears environment', async () => {
    const host = makeK8sHost({
      environment: 'prod',
      k8s_auth_mode: 'token',
      has_k8s_token: true,
      k8s_insecure_skip_tls: true,
    });
    updateHostSafe.mockResolvedValue({
      success: true,
      data: {...host, environment: 'dev'},
    });
    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <HostDetail
          host={host}
          editing
          onStartEdit={vi.fn()}
          onCancelEdit={vi.fn()}
        />
      </NextIntlClientProvider>,
    );
    const tlsNotice = screen.getByText(zh.workbenchStudio.prodSkipTLS);
    expect(tlsNotice).toBeVisible();
    expect(tlsNotice).toHaveAttribute('role', 'status');
    expect(tlsNotice).not.toHaveAttribute('role', 'alert');
    expect(tlsNotice.className).toContain('text-amber-600');
    expect(tlsNotice.className).not.toContain('text-destructive');
    const toggle = document.getElementById('edit-k8s_insecure_skip_tls')!;
    fireEvent.click(toggle);
    expect(screen.queryByText(zh.workbenchStudio.prodSkipTLS)).toBeNull();
    fireEvent.click(toggle);
    expect(screen.getByText(zh.workbenchStudio.prodSkipTLS)).toBeVisible();
    await chooseEnvironment(zh.workbenchStudio.developmentEnv);
    expect(screen.queryByText(zh.workbenchStudio.prodSkipTLS)).toBeNull();
    fireEvent.click(screen.getByRole('button', {name: zh.common.save}));
    await waitFor(() =>
      expect(updateHostSafe).toHaveBeenCalledWith(
        host.id,
        expect.objectContaining({environment: 'dev', k8s_insecure_skip_tls: true}),
      ),
    );
  });

  it('CreateHostDialog walks 3-step Drawer (Step 1 access/prep → Step 2 kubeconfig inspect → Step 3 4-stage probe & handoff)', async () => {
    const onSuccess = vi.fn();
    const onDeployCluster = vi.fn();
    createHostSafe.mockResolvedValue({
      success: true,
      data: makeK8sHost({
        id: 101,
        name: 'k8s-dev',
        k8s_access_mode: 'external',
      }),
    });

    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <CreateHostDialog
          open
          onOpenChange={vi.fn()}
          onSuccess={onSuccess}
          onDeployCluster={onDeployCluster}
        />
      </NextIntlClientProvider>,
    );

    fireEvent.click(screen.getByTestId('host-type-kubernetes'));
    expect(screen.getByTestId('k8s-step-1')).toBeInTheDocument();
    await chooseEnvironment(zh.workbenchStudio.developmentEnv);
    expect(document.getElementById('k8s_namespace')).toHaveValue('seatunnel');
    expect(document.getElementById('k8s_default_service_account')).not.toBeInTheDocument();

    fireEvent.click(screen.getByTestId('k8s-step1-optional-toggle'));
    fireEvent.click(screen.getByTestId('k8s-access-mode-external'));
    expect(screen.getByText(zh.host.k8sAccessFlowExternal)).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('k8s-step1-next'));
    expect(document.getElementById('name-error')).toHaveTextContent(zh.host.errors.nameRequired);
    expect(toastError).not.toHaveBeenCalled();

    fireEvent.change(document.getElementById('name')!, {
      target: {value: 'k8s-dev'},
    });
    fireEvent.click(screen.getByTestId('k8s-step1-next'));

    expect(screen.getByTestId('k8s-step-2')).toBeInTheDocument();
    const yamlPre = screen.getByTestId('k8s-rbac-template-yaml');
    expect(yamlPre.textContent).toContain('name: stx-manager');
    expect(yamlPre.textContent).not.toContain('ClusterRole');
    expect(yamlPre.textContent).not.toContain('seatunnel-runner');
    expect(yamlPre.textContent).not.toContain('services/proxy');
    expect(yamlPre.textContent).not.toContain('pods/proxy');

    fireEvent.change(document.getElementById('k8s_kubeconfig')!, {
      target: {value: SAMPLE_KUBECONFIG},
    });
    expect(await screen.findByTestId('create-kubeconfig-warnings')).toBeInTheDocument();
    fireEvent.change(screen.getByTestId('create-kubeconfig-server-override'), {
      target: {value: 'https://192.168.10.25:6443'},
    });
    expect(screen.queryByTestId('create-kubeconfig-warnings')).not.toBeInTheDocument();

    fireEvent.click(screen.getByTestId('k8s-step2-next'));
    await waitFor(() => {
      expect(testK8sDraftConnection).toHaveBeenCalledTimes(1);
    });
    expect(createHostSafe).not.toHaveBeenCalled();
    expect(screen.getByTestId('k8s-guide-draft-notice')).toBeInTheDocument();
    expect(screen.getByTestId('k8s-guide-stage-list')).toHaveTextContent(zh.host.k8sGuide.stageRbac);
    expect(await screen.findByText('stx-manager')).toBeInTheDocument();
    expect(screen.getByTestId('k8s-connect-guide')).toHaveTextContent('核心 1/1 · 扩展 0/2');
    expect(screen.getByTestId('k8s-guide-rbac-details-toggle')).toBeInTheDocument();

    const saveBtn = await screen.findByTestId('k8s-guide-save-host');
    await waitFor(() => expect(saveBtn).not.toBeDisabled());
    fireEvent.click(saveBtn);

    await waitFor(() => {
      expect(createHostSafe).toHaveBeenCalledWith({
        name: 'k8s-dev',
        environment: 'dev',
        host_type: HostType.KUBERNETES,
        description: '',
        k8s_auth_mode: 'kubeconfig',
        k8s_access_mode: 'external',
        k8s_namespace: 'seatunnel-dev',
        k8s_kubeconfig: SAMPLE_KUBECONFIG.trim(),
        k8s_context: 'dev',
        k8s_api_url: 'https://192.168.10.25:6443',
      });
    });

    const deployBtn = await screen.findByTestId('k8s-guide-deploy-cluster');
    expect(screen.queryByTestId('k8s-guide-engine-sa-card')).not.toBeInTheDocument();
    fireEvent.click(deployBtn);
    expect(onDeployCluster).toHaveBeenCalledTimes(1);
    expect(onSuccess).toHaveBeenCalledTimes(1);
  });

  it('CreateHostDialog Step 2 prep=existing collapses RBAC template, strips wrapped JWT, and warns on skip TLS', async () => {
    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <CreateHostDialog open onOpenChange={vi.fn()} onSuccess={vi.fn()} />
      </NextIntlClientProvider>,
    );

    fireEvent.click(screen.getByTestId('host-type-kubernetes'));
    fireEvent.change(document.getElementById('name')!, {target: {value: 'k8s-token'}});
    fireEvent.click(screen.getByTestId('k8s-prep-mode-existing'));
    fireEvent.click(screen.getByTestId('k8s-step1-next'));

    expect(screen.queryByTestId('k8s-rbac-template-panel')).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', {name: 'Token'}));
    fireEvent.click(document.getElementById('k8s_insecure_skip_tls')!);
    expect(screen.getByTestId('k8s-skip-tls-warning')).toBeInTheDocument();

    fireEvent.change(document.getElementById('k8s_token')!, {
      target: {value: 'only-signature-part'},
    });
    expect(screen.getByTestId('k8s-token-truncated-warning')).toBeInTheDocument();

    fireEvent.change(document.getElementById('k8s_api_url')!, {
      target: {value: 'https://10.0.0.20:6443'},
    });
    fireEvent.change(document.getElementById('k8s_token')!, {
      target: {value: `${SAMPLE_VALID_JWT.slice(0, 60)}\n${SAMPLE_VALID_JWT.slice(60)}`},
    });
    expect(screen.queryByTestId('k8s-token-truncated-warning')).not.toBeInTheDocument();

    fireEvent.click(screen.getByTestId('k8s-step2-next'));
    await waitFor(() => {
      expect(testK8sDraftConnection).toHaveBeenCalledWith(
        expect.objectContaining({
          k8s_auth_mode: 'token',
          k8s_api_url: 'https://10.0.0.20:6443',
          k8s_token: SAMPLE_VALID_JWT,
          k8s_insecure_skip_tls: true,
        }),
        expect.any(Object),
      );
    });
    expect(createHostSafe).not.toHaveBeenCalled();
  });

  it('HostDetail focuses on control-plane RBAC without runner SA guide, verifies before rotating credential, and keeps edit mode-exclusive', async () => {
    const updatedHost = makeK8sHost({
      k8s_auth_mode: 'token',
      has_k8s_token: true,
      k8s_access_mode: 'in_cluster',
      k8s_credential_expires_at: '2030-01-01T00:00:00Z',
    });
    updateHostSafe.mockResolvedValue({success: true, data: updatedHost});
    getHostSafe.mockResolvedValue({success: true, data: updatedHost});
    const onUpdated = vi.fn();

    const {rerender} = render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <HostDetail
          host={makeK8sHost({k8s_credential_expires_at: '2020-01-01T00:00:00Z'})}
          editing={false}
          onStartEdit={vi.fn()}
          onCancelEdit={vi.fn()}
          onUpdated={onUpdated}
        />
      </NextIntlClientProvider>,
    );

    expect(screen.getByTestId('host-detail-k8s-expiry')).toHaveTextContent(
      zh.host.k8sCredentialExpired,
    );
    expect(screen.queryByTestId('host-detail-engine-sa-section')).not.toBeInTheDocument();

    fireEvent.click(screen.getByTestId('k8s-rotate-credential-btn'));
    expect(await screen.findByTestId('k8s-rotate-dialog')).toBeInTheDocument();
    expect(screen.getByTestId('k8s-rotate-apply-btn')).toBeDisabled();

    fireEvent.click(screen.getByRole('button', {name: 'Token'}));
    fireEvent.change(document.getElementById('rotate_k8s_token')!, {
      target: {value: 'rotated-token'},
    });
    fireEvent.click(screen.getByTestId('k8s-rotate-test-btn'));
    await waitFor(() => {
      expect(screen.getByTestId('k8s-rotate-apply-btn')).not.toBeDisabled();
    });

    fireEvent.click(screen.getByTestId('k8s-rotate-apply-btn'));
    await waitFor(() => {
      expect(updateHostSafe).toHaveBeenCalledWith(42, {
        k8s_auth_mode: 'token',
        k8s_api_url: 'https://10.0.0.10:6443',
        k8s_token: 'rotated-token',
        k8s_insecure_skip_tls: false,
      });
    });

    vi.clearAllMocks();
    updateHostSafe.mockResolvedValue({success: true, data: updatedHost});

    rerender(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <HostDetail
          host={makeK8sHost()}
          editing
          onStartEdit={vi.fn()}
          onCancelEdit={vi.fn()}
          onUpdated={onUpdated}
        />
      </NextIntlClientProvider>,
    );
    fireEvent.click(screen.getByRole('button', {name: 'Token'}));
    fireEvent.change(document.getElementById('edit-k8s_token')!, {
      target: {value: 'new-sa-token'},
    });
    fireEvent.click(screen.getByRole('button', {name: zh.common.save}));
    await waitFor(() => {
      expect(updateHostSafe).toHaveBeenCalledWith(42, {
        name: 'k8s-prod',
        description: 'Production cluster',
        environment: 'dev',
        k8s_auth_mode: 'token',
        k8s_access_mode: 'in_cluster',
        k8s_api_url: 'https://10.0.0.10:6443',
        k8s_namespace: 'seatunnel',
        k8s_insecure_skip_tls: false,
        k8s_token: 'new-sa-token',
      });
    });
  });

  it('HostTable delete cleanup omits runner SA by default and includes it only when opted in', async () => {
    const k8sHost = makeK8sHost({
      k8s_namespace: 'seatunnel-full',
      k8s_permission_mode: 'full',
      k8s_default_service_account: 'seatunnel-runner',
    });

    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <HostTable
          hosts={[k8sHost]}
          selectedIds={new Set()}
          pageAllSelected={false}
          pageSomeSelected={false}
          onToggleSelect={vi.fn()}
          onToggleSelectPage={vi.fn()}
          onViewDetail={vi.fn()}
          onEdit={vi.fn()}
          onDelete={vi.fn()}
        />
      </NextIntlClientProvider>,
    );

    const row = screen.getByTestId('host-row-42');
    const menuTrigger = row.querySelector('button[aria-haspopup="menu"]');
    expect(menuTrigger).toBeTruthy();
    fireEvent.keyDown(menuTrigger!, {key: 'ArrowDown'});
    fireEvent.click(await screen.findByText(zh.common.delete));

    const cleanupPanel = await screen.findByTestId('k8s-delete-cleanup-panel');
    expect(cleanupPanel.textContent).toContain('kubectl -n seatunnel-full delete rolebinding stx-manager-binding');
    expect(cleanupPanel.textContent).toContain('kubectl delete clusterrolebinding stx-manager-cluster-binding');
    expect(cleanupPanel.textContent).not.toContain('seatunnel-runner');

    fireEvent.click(screen.getByTestId('k8s-delete-include-runner'));
    expect(cleanupPanel.textContent).toContain('kubectl -n seatunnel-full delete serviceaccount seatunnel-runner');
  });

  it('HostTable links K8s credential expiry to status badge and expiring-soon hint', () => {
    const expiringSoon = new Date(Date.now() + 7 * 24 * 60 * 60 * 1000).toISOString();
    const expiredHost = makeK8sHost({
      id: 51,
      name: 'k8s-expired',
      k8s_credential_expires_at: '2020-01-01T00:00:00Z',
    });
    const expiringHost = makeK8sHost({
      id: 52,
      name: 'k8s-expiring',
      k8s_credential_expires_at: expiringSoon,
    });

    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <HostTable
          hosts={[expiredHost, expiringHost]}
          selectedIds={new Set()}
          pageAllSelected={false}
          pageSomeSelected={false}
          onToggleSelect={vi.fn()}
          onToggleSelectPage={vi.fn()}
          onViewDetail={vi.fn()}
          onEdit={vi.fn()}
          onDelete={vi.fn()}
        />
      </NextIntlClientProvider>,
    );

    const expiredRow = screen.getByTestId('host-row-51');
    expect(expiredRow).toHaveTextContent(zh.host.statuses.credentialExpired);
    expect(expiredRow).not.toHaveTextContent(zh.host.statuses.connected);

    const expiringRow = screen.getByTestId('host-row-52');
    expect(expiringRow).toHaveTextContent(zh.host.statuses.connected);
    expect(expiringRow).toHaveTextContent(zh.host.k8sCredentialExpiringSoon);
  });

  it('CreateHostDialog shows the local-cluster card when the runtime is available and unregistered, and registers on click', async () => {
    const onSuccess = vi.fn();
    const onOpenChange = vi.fn();
    getLocalClusterSafe.mockResolvedValue({
      available: true,
      namespace: 'stx-system',
      service_account: 'stx',
      api_url: 'https://kubernetes.default.svc',
      target_namespaces: ['stx-system'],
      dismissed: false,
    });

    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <CreateHostDialog
          open
          onOpenChange={onOpenChange}
          onSuccess={onSuccess}
        />
      </NextIntlClientProvider>,
    );

    fireEvent.click(screen.getByTestId('host-type-kubernetes'));

    const card = await screen.findByTestId('local-cluster-card');
    expect(card).toHaveTextContent(zh.host.localClusterCardTitle);

    await chooseEnvironment(zh.workbenchStudio.testEnv);
    fireEvent.click(screen.getByTestId('local-cluster-register-btn'));

    await waitFor(() => {
      expect(registerLocalClusterSafe).toHaveBeenCalledTimes(1);
      expect(registerLocalClusterSafe).toHaveBeenCalledWith('test');
    });
    await waitFor(() => {
      expect(toastSuccess).toHaveBeenCalledWith(
        zh.host.localClusterRegisterSuccess,
      );
    });
    expect(onSuccess).toHaveBeenCalledTimes(1);
    expect(onOpenChange).toHaveBeenCalledWith(false);
  });

  it('CreateHostDialog hides the local-cluster card when unavailable or already registered, and defaults access mode to external', async () => {
    getLocalClusterSafe.mockResolvedValue({available: false, target_namespaces: [], dismissed: false});

    const {unmount} = render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <CreateHostDialog open onOpenChange={vi.fn()} onSuccess={vi.fn()} />
      </NextIntlClientProvider>,
    );

    fireEvent.click(screen.getByTestId('host-type-kubernetes'));
    await waitFor(() => {
      expect(getLocalClusterSafe).toHaveBeenCalled();
    });
    expect(screen.queryByTestId('local-cluster-card')).not.toBeInTheDocument();

    fireEvent.click(screen.getByTestId('k8s-step1-optional-toggle'));
    expect(screen.getByText(zh.host.k8sAccessFlowExternal)).toBeInTheDocument();
    unmount();

    getLocalClusterSafe.mockResolvedValue({
      available: true,
      namespace: 'stx-system',
      service_account: 'stx',
      target_namespaces: ['stx-system'],
      host_id: 9,
      host_name: 'local',
      dismissed: false,
    });
    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <CreateHostDialog open onOpenChange={vi.fn()} onSuccess={vi.fn()} />
      </NextIntlClientProvider>,
    );
    fireEvent.click(screen.getByTestId('host-type-kubernetes'));
    await waitFor(() => {
      expect(getLocalClusterSafe).toHaveBeenCalledTimes(2);
    });
    expect(screen.queryByTestId('local-cluster-card')).not.toBeInTheDocument();
  });

  it('in_cluster host isolates away stx-manager across HostDetail, insufficient probe guide, and HostTable delete', async () => {
    const localHost = makeK8sHost({
      id: 9,
      name: 'local',
      k8s_auth_mode: 'in_cluster',
      k8s_access_mode: 'in_cluster',
      k8s_namespace: 'seatunnel-dev',
    });
    getLocalClusterSafe.mockResolvedValue({
      available: true,
      namespace: 'stx',
      service_account: 'stx',
      api_url: 'https://kubernetes.default.svc',
      target_namespaces: ['seatunnel-dev'],
      host_id: 9,
      host_name: 'local',
      dismissed: false,
    });

    const {unmount} = render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <HostDetail
          host={localHost}
          editing={false}
          onStartEdit={vi.fn()}
          onCancelEdit={vi.fn()}
          onUpdated={vi.fn()}
        />
      </NextIntlClientProvider>,
    );

    const grantSection = await screen.findByTestId('local-cluster-grant-section');
    expect(grantSection).toHaveTextContent('stx / stx');
    expect(screen.getByTestId('local-cluster-grant-target-ns')).toHaveValue('seatunnel-dev');
    expect(screen.getByTestId('local-cluster-grant-helm-cmd')).toHaveTextContent(
      'helm upgrade stx oci://ghcr.io/leonyoah/charts/stx -n stx --reuse-values',
    );
    expect(screen.queryByTestId('k8s-rbac-template-toggle')).not.toBeInTheDocument();

    fireEvent.click(screen.getByTestId('local-cluster-grant-mode-kubectl'));
    const grantYaml = await screen.findByTestId('local-cluster-grant-yaml');
    expect(grantYaml).toHaveTextContent('name: stx');
    expect(grantYaml).toHaveTextContent('namespace: seatunnel-dev');
    expect(grantYaml.textContent).not.toContain('stx-manager');
    unmount();

    testK8sConnection.mockResolvedValueOnce({
      connected: true,
      server_version: 'v1.33.9',
      permission_mode: 'insufficient',
      control_plane_sa: 'stx',
      can_manage_rbac: false,
      can_list_namespaces: false,
      rbac: [
        {group: 'apps', resource: 'deployments', verb: 'create', scope: 'required', allowed: false},
      ],
      elapsed_ms: 8,
    });

    const guideRender = render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <K8sConnectGuideContent host={localHost} />
      </NextIntlClientProvider>,
    );
    expect(await screen.findByTestId('local-cluster-grant-section')).toBeInTheDocument();
    expect(screen.queryByTestId('k8s-rbac-template-panel')).not.toBeInTheDocument();
    guideRender.unmount();

    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <HostTable
          hosts={[localHost]}
          selectedIds={new Set()}
          pageAllSelected={false}
          pageSomeSelected={false}
          onToggleSelect={vi.fn()}
          onToggleSelectPage={vi.fn()}
          onViewDetail={vi.fn()}
          onEdit={vi.fn()}
          onDelete={vi.fn()}
        />
      </NextIntlClientProvider>,
    );
    const row = screen.getByTestId('host-row-9');
    const menuTrigger = row.querySelector('button[aria-haspopup="menu"]');
    fireEvent.keyDown(menuTrigger!, {key: 'ArrowDown'});
    fireEvent.click(await screen.findByText(zh.common.delete));
    expect(screen.queryByTestId('k8s-delete-cleanup-panel')).not.toBeInTheDocument();
  });

  it('K8sRBACTemplateSection and LocalClusterGrantSection share unified defaults (delete=true, secrets=false, appSubmit=false)', async () => {
    getLocalClusterSafe.mockResolvedValue({
      available: true,
      namespace: 'stx',
      service_account: 'stx',
      target_namespaces: ['stx'],
      host_id: 1,
      host_name: 'local',
      dismissed: false,
    });

    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <K8sRBACTemplateSection namespace='seatunnel-a' defaultOpen />
        <LocalClusterGrantSection />
      </NextIntlClientProvider>,
    );

    const extDelete = screen.getByTestId('k8s-rbac-opt-delete');
    const extSecret = screen.getByTestId('k8s-rbac-opt-secret');
    const extApp = screen.getByTestId('k8s-rbac-opt-app-submit');
    expect(extDelete).toHaveAttribute('aria-checked', 'true');
    expect(extSecret).toHaveAttribute('aria-checked', 'false');
    expect(extApp).toHaveAttribute('aria-checked', 'false');

    const extYaml = screen.getByTestId('k8s-rbac-template-yaml');
    expect(extYaml.textContent).toContain('resources: ["statefulsets", "deployments"]\n    verbs: ["delete"]');
    expect(extYaml.textContent).toContain('resources: ["services", "configmaps"]\n    verbs: ["delete"]');
    expect(extYaml.textContent).not.toContain('resources: ["secrets"]');
    expect(extYaml.textContent).not.toContain('resources: ["events"]');

    fireEvent.click(extDelete);
    expect(extDelete).toHaveAttribute('aria-checked', 'false');
    expect(extYaml.textContent).not.toContain('"delete"');

    const localDelete = await screen.findByTestId('local-cluster-grant-opt-delete');
    const localSecret = screen.getByTestId('local-cluster-grant-opt-secret');
    const localApp = screen.getByTestId('local-cluster-grant-opt-app-submit');
    expect(localDelete).toHaveAttribute('aria-checked', 'true');
    expect(localSecret).toHaveAttribute('aria-checked', 'false');
    expect(localApp).toHaveAttribute('aria-checked', 'false');

    fireEvent.click(screen.getByTestId('local-cluster-grant-mode-kubectl'));
    const localYaml = await screen.findByTestId('local-cluster-grant-yaml');
    expect(localYaml.textContent).toContain('resources: ["statefulsets", "deployments"]\n    verbs: ["delete"]');
    expect(localYaml.textContent).toContain('resources: ["services", "configmaps"]\n    verbs: ["delete"]');
    expect(localYaml.textContent).not.toContain('resources: ["secrets"]');
    expect(localYaml.textContent).not.toContain('resources: ["events"]');

    fireEvent.click(localDelete);
    expect(localDelete).toHaveAttribute('aria-checked', 'false');
    expect(localYaml.textContent).not.toContain('"delete"');
  });

  it('does not show ProductionTLSWarning in view mode for kubeconfig auth mode even if skip TLS flag is stale', () => {
    const host = makeK8sHost({
      environment: 'prod',
      k8s_auth_mode: 'kubeconfig',
      k8s_insecure_skip_tls: true,
    });
    const {rerender} = render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <HostDetail
          host={host}
          editing={false}
          onStartEdit={vi.fn()}
          onCancelEdit={vi.fn()}
        />
      </NextIntlClientProvider>,
    );
    expect(screen.queryByText(zh.workbenchStudio.prodSkipTLS)).toBeNull();

    rerender(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <HostDetail
          host={{...host, k8s_auth_mode: 'token'}}
          editing={false}
          onStartEdit={vi.fn()}
          onCancelEdit={vi.fn()}
        />
      </NextIntlClientProvider>,
    );
    const tlsNotice = screen.getByText(zh.workbenchStudio.prodSkipTLS);
    expect(tlsNotice).toBeVisible();
    expect(tlsNotice).toHaveAttribute('role', 'status');
    expect(tlsNotice).not.toHaveAttribute('role', 'alert');
    expect(tlsNotice.className).toContain('text-amber-600');
    expect(tlsNotice.className).not.toContain('text-destructive');
  });

  it('locks environment picker in HostDetail edit mode for non-admin users', () => {
    mockIsAdmin.value = false;
    const host = makeK8sHost({environment: 'dev'});
    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <HostDetail
          host={host}
          editing
          onStartEdit={vi.fn()}
          onCancelEdit={vi.fn()}
        />
      </NextIntlClientProvider>,
    );
    const picker = screen.getByRole('combobox', {
      name: zh.workbenchStudio.hostEnvironment,
    });
    expect(picker).toBeDisabled();
  });

  it('disables prod option in CreateHostDialog for non-admin users', async () => {
    mockIsAdmin.value = false;
    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <CreateHostDialog open onOpenChange={vi.fn()} onSuccess={vi.fn()} />
      </NextIntlClientProvider>,
    );
    const picker = screen.getByRole('combobox', {
      name: zh.workbenchStudio.hostEnvironment,
    });
    fireEvent.keyDown(picker, {key: 'Enter'});
    const prodOption = await screen.findByRole('option', {
      name: zh.workbenchStudio.production,
    });
    expect(prodOption).toHaveAttribute('data-disabled');
  });
});
