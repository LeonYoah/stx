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

import React from 'react';
import {afterEach, beforeEach, describe, expect, it, vi} from 'vitest';
import {cleanup, fireEvent, render, screen, waitFor} from '@testing-library/react';
import {ClusterDeployWizard} from '../ClusterDeployWizard';
import {
  DeploymentMode,
  NodeRole,
  NodeStatus,
  type NodeInfo,
} from '@/lib/services/cluster/types';
import {
  AgentStatus,
  HostStatus,
  HostType,
  type HostInfo,
} from '@/lib/services/host/types';
import type {PrecheckResult} from '@/lib/services/installer/types';
import {
  bareMetalPrecheckSignature,
  buildDeployMemberAddresses,
  buildDeployNodes,
  completedInstallKey,
  deploymentConfigSignature,
  isInactiveUninstalledNode,
  needsStopBeforeReinstall,
  precheckPortsForHost,
} from '../wizard/deploy-plan';
import {
  defaultClusterDeployConfig,
  type ClusterDeployConfig,
  type HostWithRole,
} from '../wizard/types';

const getHostsSafeMock = vi.fn();
const runPrecheckMock = vi.fn();
const createClusterSafeMock = vi.fn();
const updateClusterSafeMock = vi.fn();
const getNodesSafeMock = vi.fn();
const addNodeSafeMock = vi.fn();
const updateNodeSafeMock = vi.fn();
const removeNodeSafeMock = vi.fn();
const stopNodeSafeMock = vi.fn();
const startInstallationMock = vi.fn();

const mockPackages = {
  versions: ['2.3.13'],
  recommended_version: '2.3.13',
  local_packages: [],
  version_capabilities: {
    '2.3.13': {
      supports_http_service: true,
      supports_event_channel: false,
      supports_job_log_mode: true,
      default_job_log_mode: 'per_job',
    },
  },
};
const mockRefreshPackages = vi.fn();
const mockPackagesState = {
  packages: mockPackages,
  loading: false,
  refresh: mockRefreshPackages,
};

vi.mock('next-intl', () => ({
  useTranslations: () => (key: string, args?: {hosts?: string}) =>
    args?.hosts ?? key,
}));

vi.mock('motion/react', () => ({
  motion: {
    div: ({children, ...props}: React.HTMLAttributes<HTMLDivElement>) => (
      <div {...props}>{children}</div>
    ),
  },
  useReducedMotion: () => true,
}));

vi.mock('@/components/arc/dialog/dialog', () => ({
  Dialog: ({open, children}: {open: boolean; children: React.ReactNode}) =>
    open ? <div>{children}</div> : null,
  DialogContent: ({children}: {children: React.ReactNode}) => <div>{children}</div>,
}));

vi.mock('@/components/arc/button/button', () => ({
  Button: ({
    children,
    loading: _loading,
    variant: _variant,
    size: _size,
    ...props
  }: React.ButtonHTMLAttributes<HTMLButtonElement> & {
    loading?: boolean;
    variant?: string;
    size?: string;
  }) => <button {...props}>{children}</button>,
}));

vi.mock('@/components/arc/segmented-control/segmented-control', () => ({
  default: () => <div data-testid='infra-target-control' />,
}));

vi.mock('@/components/common/layout', () => ({
  ConfirmDialog: ({
    open,
    description,
    onOpenChange,
    onConfirm,
  }: {
    open: boolean;
    description: React.ReactNode;
    onOpenChange: (open: boolean) => void;
    onConfirm: () => void;
  }) =>
    open ? (
      <div role='alertdialog'>
        {description}
        <button type='button' onClick={() => onOpenChange(false)}>
          cancel-deploy
        </button>
        <button type='button' onClick={onConfirm}>
          confirm-deploy
        </button>
      </div>
    ) : null,
  DirtyCloseDialog: () => null,
  NeutralChip: ({children}: {children: React.ReactNode}) => <span>{children}</span>,
  SoftChip: ({children}: {children: React.ReactNode}) => <span>{children}</span>,
  TruncatedText: ({text}: {text: string}) => <span>{text}</span>,
  useBeforeUnload: () => {},
}));

vi.mock('@/components/common/DisabledReasonTooltip', () => ({
  DisabledReasonTooltip: ({children}: {children: React.ReactNode}) => <>{children}</>,
}));

vi.mock('@/lib/toast', () => ({
  toast: {
    success: vi.fn(),
    error: vi.fn(),
  },
}));

vi.mock('@/hooks/use-installer', () => ({
  usePackages: () => mockPackagesState,
}));

vi.mock('@/lib/services', () => ({
  default: {
    host: {
      getHostsSafe: (...args: unknown[]) => getHostsSafeMock(...args),
    },
    installer: {
      runPrecheck: (...args: unknown[]) => runPrecheckMock(...args),
      startInstallation: (...args: unknown[]) => startInstallationMock(...args),
    },
    cluster: {
      createClusterSafe: (...args: unknown[]) => createClusterSafeMock(...args),
      updateClusterSafe: (...args: unknown[]) => updateClusterSafeMock(...args),
      getNodesSafe: (...args: unknown[]) => getNodesSafeMock(...args),
      addNodeSafe: (...args: unknown[]) => addNodeSafeMock(...args),
      updateNodeSafe: (...args: unknown[]) => updateNodeSafeMock(...args),
      removeNodeSafe: (...args: unknown[]) => removeNodeSafeMock(...args),
      stopNodeSafe: (...args: unknown[]) => stopNodeSafeMock(...args),
    },
  },
}));

vi.mock('../wizard/ClusterWizardStepper', () => ({
  ClusterWizardStepper: () => <div />,
}));

vi.mock('../wizard/ClusterBasicStep', () => ({
  ClusterBasicStep: ({
    config,
    updateConfig,
    deploymentModeLocked,
  }: {
    config: ClusterDeployConfig;
    updateConfig: (u: Partial<ClusterDeployConfig>) => void;
    deploymentModeLocked?: boolean;
  }) => (
    <div>
      <input
        data-testid='cluster-name-input'
        value={config.name}
        onChange={(e) => updateConfig({name: e.target.value})}
      />
      <input
        data-testid='install-dir-input'
        value={config.installDir}
        onChange={(e) => updateConfig({installDir: e.target.value})}
      />
      <button
        type='button'
        data-testid='switch-hybrid-btn'
        disabled={deploymentModeLocked}
        onClick={() => updateConfig({deploymentMode: DeploymentMode.HYBRID})}
      >
        hybrid
      </button>
    </div>
  ),
}));

vi.mock('../wizard/ClusterHostsStep', () => ({
  ClusterHostsStep: ({
    hostsWithRole,
    toggleHostSelection,
    toggleHostRole,
  }: {
    hostsWithRole: HostWithRole[];
    toggleHostSelection: (id: number) => void;
    toggleHostRole: (id: number, role: NodeRole) => void;
  }) => (
    <div>
      {hostsWithRole.map((item) => (
        <div key={item.host.id}>
          <button
            type='button'
            data-testid={`select-host-${item.host.id}`}
            onClick={() => toggleHostSelection(item.host.id)}
          >
            {item.host.name}
          </button>
          <button
            type='button'
            data-testid={`toggle-master-${item.host.id}`}
            onClick={() => toggleHostRole(item.host.id, NodeRole.MASTER)}
          >
            master
          </button>
          <button
            type='button'
            data-testid={`toggle-worker-${item.host.id}`}
            onClick={() => toggleHostRole(item.host.id, NodeRole.WORKER)}
          >
            worker
          </button>
        </div>
      ))}
    </div>
  ),
}));

vi.mock('../wizard/ClusterConfigStep', () => ({
  ClusterConfigStep: ({
    selectedHosts,
    setHostJavaHome,
  }: {
    selectedHosts: HostWithRole[];
    setHostJavaHome: (hostId: number, javaHome: string) => void;
  }) => (
    <div>
      {selectedHosts.map((item) => (
        <input
          key={item.host.id}
          data-testid={`java-home-${item.host.id}`}
          value={item.javaHome || ''}
          onChange={(e) => setHostJavaHome(item.host.id, e.target.value)}
        />
      ))}
    </div>
  ),
}));

vi.mock('../wizard/ClusterPluginsStep', () => ({
  ClusterPluginsStep: () => <div data-testid='plugins-step' />,
}));

vi.mock('../wizard/ClusterDeployStep', () => ({
  ClusterDeployStep: ({
    deployStatus,
    onRetry,
    onBackToPlugins,
  }: {
    deployStatus: string;
    onRetry: () => void;
    onBackToPlugins: () => void;
  }) => (
    <div>
      <span data-testid='deploy-status'>{deployStatus}</span>
      <button type='button' data-testid='retry-deploy-btn' onClick={onRetry}>
        retry
      </button>
      <button
        type='button'
        data-testid='back-to-plugins-btn'
        onClick={onBackToPlugins}
      >
        back
      </button>
    </div>
  ),
}));

vi.mock('../wizard/ClusterCompleteStep', () => ({
  ClusterCompleteStep: () => <div data-testid='complete-step' />,
}));

vi.mock('../wizard/K8sWizardSteps', () => ({
  K8sBasicContent: () => null,
  K8sConfigContent: () => null,
  K8sPrecheckContent: () => null,
  buildK8sCreatePayload: () => ({}),
}));

vi.mock('../wizard/K8sResourcesStep', () => ({
  K8sResourcesStep: () => null,
}));

function host(id: number): HostInfo {
  return {
    id,
    name: `host-${id}`,
    host_type: HostType.BARE_METAL,
    description: '',
    status: HostStatus.CONNECTED,
    agent_status: AgentStatus.INSTALLED,
    ip_address: `10.0.0.${id}`,
    cpu_usage: 0,
    memory_usage: 0,
    disk_usage: 0,
    cpu_cores: 8,
    total_memory: 16 * 1024 * 1024 * 1024,
    last_check: null,
    is_online: true,
    created_at: '2026-12-01T00:00:00Z',
    updated_at: '2026-12-01T00:00:00Z',
  };
}

function selectedHost(
  id: number,
  roles: NodeRole[],
  javaHome?: string,
): HostWithRole {
  return {host: host(id), selected: true, roles, javaHome};
}

const passedPrecheck: PrecheckResult = {
  overall_status: 'passed',
  summary: 'passed',
  items: [{name: 'disk', status: 'passed', message: 'ok'}],
};

const failedPrecheck: PrecheckResult = {
  overall_status: 'failed',
  summary: 'failed',
  items: [{name: 'disk', status: 'failed', message: 'permission denied'}],
};

describe('separated deployment planning', () => {
  it('orders every master before workers for cross-host and same-host roles', () => {
    const nodes = buildDeployNodes(
      [
        selectedHost(1, [NodeRole.WORKER]),
        selectedHost(2, [NodeRole.WORKER, NodeRole.MASTER]),
        selectedHost(3, [NodeRole.WORKER]),
      ],
      DeploymentMode.SEPARATED,
    );

    expect(nodes.map(({host: item, role}) => [item.id, role])).toEqual([
      [2, NodeRole.MASTER],
      [1, NodeRole.WORKER],
      [2, NodeRole.WORKER],
      [3, NodeRole.WORKER],
    ]);
  });

  it('checks only the ports required by each host role', () => {
    const config = {
      ...defaultClusterDeployConfig,
      deploymentMode: DeploymentMode.SEPARATED,
      clusterPort: 5801,
      workerPort: 5802,
      javaProxyPort: 18080,
      httpPort: 8080,
    };

    expect(precheckPortsForHost([NodeRole.MASTER], config, true)).toEqual([
      5801, 8080, 18080,
    ]);
    expect(precheckPortsForHost([NodeRole.WORKER], config, true)).toEqual([
      5802, 18080,
    ]);
    expect(
      precheckPortsForHost([NodeRole.MASTER, NodeRole.WORKER], config, true),
    ).toEqual([5801, 8080, 5802, 18080]);
  });

  it('invalidates precheck signature when host role, javaHome, or installDir changes', () => {
    const config = {
      ...defaultClusterDeployConfig,
      deploymentMode: DeploymentMode.SEPARATED,
      version: '2.3.13',
      installDir: '/opt/seatunnel-2.3.13',
    };
    const base = bareMetalPrecheckSignature(
      [selectedHost(1, [NodeRole.WORKER], '/opt/jdk11')],
      config,
      true,
    );

    expect(
      bareMetalPrecheckSignature(
        [selectedHost(1, [NodeRole.WORKER, NodeRole.MASTER], '/opt/jdk11')],
        config,
        true,
      ),
    ).not.toBe(base);
    expect(
      bareMetalPrecheckSignature(
        [selectedHost(1, [NodeRole.WORKER], '/opt/jdk17')],
        config,
        true,
      ),
    ).not.toBe(base);
    expect(
      bareMetalPrecheckSignature(
        [selectedHost(1, [NodeRole.WORKER], '/opt/jdk11')],
        {...config, installDir: '/data/seatunnel'},
        true,
      ),
    ).not.toBe(base);
  });

  it('scopes completed install retries to config, member topology, and per-host javaHome', () => {
    const config = {
      ...defaultClusterDeployConfig,
      version: '2.3.13',
      installDir: '/opt/seatunnel-2.3.13',
    };
    const membersA = buildDeployMemberAddresses(
      buildDeployNodes(
        [
          selectedHost(1, [NodeRole.MASTER]),
          selectedHost(2, [NodeRole.WORKER]),
        ],
        DeploymentMode.SEPARATED,
      ),
      DeploymentMode.SEPARATED,
    );
    const membersB = buildDeployMemberAddresses(
      buildDeployNodes(
        [
          selectedHost(1, [NodeRole.MASTER]),
          selectedHost(3, [NodeRole.WORKER]),
        ],
        DeploymentMode.SEPARATED,
      ),
      DeploymentMode.SEPARATED,
    );

    const signatureA = deploymentConfigSignature(config, membersA);
    const signatureB = deploymentConfigSignature(config, membersB);
    const changedPortSignature = deploymentConfigSignature(
      {...config, workerPort: 15802},
      membersA,
    );

    expect(completedInstallKey(signatureA, 1, NodeRole.MASTER, '/opt/jdk11')).toBe(
      completedInstallKey(signatureA, 1, NodeRole.MASTER, ' /opt/jdk11 '),
    );
    expect(
      completedInstallKey(signatureA, 1, NodeRole.MASTER, '/opt/jdk11'),
    ).not.toBe(completedInstallKey(signatureA, 1, NodeRole.MASTER, '/opt/jdk17'));
    expect(completedInstallKey(signatureA, 1, NodeRole.MASTER)).not.toBe(
      completedInstallKey(signatureB, 1, NodeRole.MASTER),
    );
    expect(completedInstallKey(signatureA, 1, NodeRole.MASTER)).not.toBe(
      completedInstallKey(changedPortSignature, 1, NodeRole.MASTER),
    );
  });

  it('removes inactive pending, stopped, and error nodes without active pid', () => {
    const base: NodeInfo = {
      id: 1,
      cluster_id: 2,
      host_id: 3,
      host_name: 'host-3',
      host_ip: '10.0.0.3',
      role: NodeRole.WORKER,
      install_dir: '/opt/seatunnel',
      hazelcast_port: 5802,
      api_port: 0,
      worker_port: 5802,
      status: NodeStatus.PENDING,
      process_pid: 0,
      process_status: '',
      created_at: '2026-12-01T00:00:00Z',
      updated_at: '2026-12-01T00:00:00Z',
    };

    expect(isInactiveUninstalledNode(base)).toBe(true);
    expect(isInactiveUninstalledNode({...base, status: NodeStatus.ERROR})).toBe(
      true,
    );
    expect(
      isInactiveUninstalledNode({...base, status: NodeStatus.RUNNING}),
    ).toBe(false);
    expect(
      isInactiveUninstalledNode({...base, status: NodeStatus.INSTALLING}),
    ).toBe(false);
    expect(
      isInactiveUninstalledNode({...base, status: NodeStatus.STOPPED}),
    ).toBe(true);
    expect(isInactiveUninstalledNode({...base, process_pid: 123})).toBe(false);
    expect(
      isInactiveUninstalledNode({
        ...base,
        status: NodeStatus.ERROR,
        process_pid: 456,
      }),
    ).toBe(false);
    expect(
      needsStopBeforeReinstall({
        ...base,
        status: NodeStatus.RUNNING,
        process_pid: 0,
      }),
    ).toBe(true);
    expect(
      needsStopBeforeReinstall({
        ...base,
        status: NodeStatus.ERROR,
        process_pid: 456,
      }),
    ).toBe(true);
    expect(
      needsStopBeforeReinstall({
        ...base,
        status: NodeStatus.ERROR,
        process_pid: 0,
      }),
    ).toBe(false);
    expect(needsStopBeforeReinstall(undefined)).toBe(false);
  });
});

describe('ClusterDeployWizard multi-node precheck and retry interactions', () => {
  beforeEach(() => {
    getHostsSafeMock.mockReset();
    runPrecheckMock.mockReset();
    createClusterSafeMock.mockReset();
    updateClusterSafeMock.mockReset();
    getNodesSafeMock.mockReset();
    addNodeSafeMock.mockReset();
    updateNodeSafeMock.mockReset();
    removeNodeSafeMock.mockReset();
    stopNodeSafeMock.mockReset();
    startInstallationMock.mockReset();

    getHostsSafeMock.mockResolvedValue({
      success: true,
      data: {hosts: [host(1), host(2)]},
    });
  });

  afterEach(() => {
    cleanup();
  });

  it('checks role-specific ports, re-runs on role/dir change, and ignores stale in-flight precheck', async () => {
    let resolveSlowPrecheck: (result: PrecheckResult) => void = () => {};
    runPrecheckMock
      .mockImplementationOnce(
        () =>
          new Promise<PrecheckResult>((resolve) => {
            resolveSlowPrecheck = resolve;
          }),
      )
      .mockResolvedValue(failedPrecheck);

    render(<ClusterDeployWizard open onOpenChange={vi.fn()} />);

    fireEvent.change(screen.getByTestId('cluster-name-input'), {
      target: {value: 'cluster-a'},
    });
    fireEvent.click(screen.getByRole('button', {name: 'common.next'}));

    await screen.findByTestId('select-host-1');
    fireEvent.click(screen.getByTestId('select-host-1'));
    fireEvent.click(screen.getByTestId('toggle-master-1'));
    fireEvent.click(screen.getByTestId('select-host-2'));
    fireEvent.click(screen.getByRole('button', {name: 'common.next'}));
    fireEvent.click(screen.getByRole('button', {name: 'common.next'}));

    await waitFor(() => {
      expect(runPrecheckMock).toHaveBeenCalledTimes(2);
    });
    expect(runPrecheckMock).toHaveBeenCalledWith(
      1,
      expect.objectContaining({ports: [5801, 8080, 5802, 18080]}),
    );
    expect(runPrecheckMock).toHaveBeenCalledWith(
      2,
      expect.objectContaining({ports: [5802, 18080]}),
    );

    fireEvent.click(screen.getByRole('button', {name: 'common.previous'}));
    fireEvent.click(screen.getByRole('button', {name: 'common.previous'}));
    fireEvent.click(screen.getByRole('button', {name: 'common.previous'}));
    fireEvent.change(screen.getByTestId('install-dir-input'), {
      target: {value: '/opt/unwritable'},
    });

    resolveSlowPrecheck(passedPrecheck);

    fireEvent.click(screen.getByRole('button', {name: 'common.next'}));
    fireEvent.click(screen.getByRole('button', {name: 'common.next'}));
    fireEvent.click(screen.getByRole('button', {name: 'common.next'}));

    await waitFor(() => {
      expect(runPrecheckMock).toHaveBeenCalledTimes(4);
    });
    await waitFor(() => {
      expect(
        screen.getByRole('button', {name: 'common.next'}),
      ).toHaveAttribute('aria-disabled', 'true');
    });
  });

  it('locks deployment mode after cluster creation, removes deselected error node, and re-runs host whose javaHome changed', async () => {
    getHostsSafeMock.mockResolvedValue({
      success: true,
      data: {
        hosts: [
          {...host(1), environment: 'prod'},
          {...host(2), environment: 'prod'},
        ],
        total: 2,
      },
    });
    runPrecheckMock.mockResolvedValue(passedPrecheck);
    createClusterSafeMock.mockResolvedValue({
      success: true,
      data: {id: 99},
    });
    updateClusterSafeMock.mockResolvedValue({success: true, data: {id: 99}});
    getNodesSafeMock
      .mockResolvedValueOnce({success: true, data: []})
      .mockResolvedValueOnce({
        success: true,
        data: [
          {
            id: 101,
            cluster_id: 99,
            host_id: 1,
            host_name: 'host-1',
            host_ip: '10.0.0.1',
            role: NodeRole.MASTER,
            install_dir: '/opt/seatunnel-2.3.13',
            hazelcast_port: 5801,
            api_port: 8080,
            worker_port: 0,
            status: NodeStatus.RUNNING,
            process_pid: 4242,
            process_status: 'running',
            created_at: '2026-12-01T00:00:00Z',
            updated_at: '2026-12-01T00:00:00Z',
          },
          {
            id: 102,
            cluster_id: 99,
            host_id: 1,
            host_name: 'host-1',
            host_ip: '10.0.0.1',
            role: NodeRole.WORKER,
            install_dir: '/opt/seatunnel-2.3.13',
            hazelcast_port: 5802,
            api_port: 0,
            worker_port: 0,
            status: NodeStatus.RUNNING,
            process_pid: 4243,
            process_status: 'running',
            created_at: '2026-12-01T00:00:00Z',
            updated_at: '2026-12-01T00:00:00Z',
          },
          {
            id: 103,
            cluster_id: 99,
            host_id: 2,
            host_name: 'host-2',
            host_ip: '10.0.0.2',
            role: NodeRole.WORKER,
            install_dir: '/opt/seatunnel-2.3.13',
            hazelcast_port: 5802,
            api_port: 0,
            worker_port: 0,
            status: NodeStatus.ERROR,
            process_pid: 0,
            process_status: 'stopped',
            created_at: '2026-12-01T00:00:00Z',
            updated_at: '2026-12-01T00:00:00Z',
          },
        ],
      });
    addNodeSafeMock.mockImplementation(
      async (_clusterId: number, payload: {host_id: number; role: NodeRole}) => ({
        success: true,
        data: {id: payload.host_id * 10, ...payload},
      }),
    );
    updateNodeSafeMock.mockResolvedValue({success: true, data: {}});
    removeNodeSafeMock.mockResolvedValue({success: true});
    const events: string[] = [];
    stopNodeSafeMock.mockImplementation(async (clusterId: number, nodeId: number) => {
      events.push(`stop:${clusterId}:${nodeId}`);
      return {success: true, data: {success: true}};
    });
    startInstallationMock
      .mockImplementationOnce(async () => {
        events.push('install:1:master');
        return {status: 'success', steps: []};
      })
      .mockImplementationOnce(async () => {
        events.push('install:1:worker');
        return {status: 'success', steps: []};
      })
      .mockImplementationOnce(async () => {
        events.push('install:2:worker');
        return {
          status: 'failed',
          error: 'worker start failed',
          steps: [],
        };
      })
      .mockImplementationOnce(async () => {
        events.push('install:retry:1:master');
        return {status: 'success', steps: []};
      })
      .mockImplementationOnce(async () => {
        events.push('install:retry:1:worker');
        return {status: 'success', steps: []};
      });

    render(<ClusterDeployWizard open onOpenChange={vi.fn()} />);

    fireEvent.change(screen.getByTestId('cluster-name-input'), {
      target: {value: 'cluster-retry'},
    });
    fireEvent.click(screen.getByRole('button', {name: 'common.next'}));

    await screen.findByTestId('select-host-1');
    fireEvent.click(screen.getByTestId('select-host-1'));
    fireEvent.click(screen.getByTestId('toggle-master-1'));
    fireEvent.click(screen.getByTestId('select-host-2'));
    fireEvent.click(screen.getByRole('button', {name: 'common.next'}));
    fireEvent.click(screen.getByRole('button', {name: 'common.next'}));

    await waitFor(() => {
      expect(
        screen.getByRole('button', {name: 'common.next'}),
      ).not.toHaveAttribute('aria-disabled', 'true');
    });
    fireEvent.click(screen.getByRole('button', {name: 'common.next'}));
    fireEvent.click(screen.getByRole('button', {name: 'cluster.wizard.startDeploy'}));

    expect(screen.getByRole('alert')).toHaveTextContent(
      'host-1 (#1), host-2 (#2)',
    );
    expect(createClusterSafeMock).not.toHaveBeenCalled();
    fireEvent.click(screen.getByText('cancel-deploy'));
    expect(createClusterSafeMock).not.toHaveBeenCalled();
    fireEvent.click(
      screen.getByRole('button', {name: 'cluster.wizard.startDeploy'}),
    );
    fireEvent.click(screen.getByText('confirm-deploy'));
    expect(createClusterSafeMock).toHaveBeenCalledWith(
      expect.objectContaining({environment: 'prod'}),
    );
    await waitFor(() => {
      expect(screen.getByTestId('deploy-status')).toHaveTextContent('failed');
    });
    expect(startInstallationMock).toHaveBeenCalledTimes(3);

    fireEvent.click(screen.getByTestId('back-to-plugins-btn'));
    fireEvent.click(screen.getByRole('button', {name: 'common.previous'}));
    fireEvent.click(screen.getByRole('button', {name: 'common.previous'}));
    fireEvent.change(screen.getByTestId('java-home-1'), {
      target: {value: '/opt/jdk17'},
    });
    fireEvent.click(screen.getByRole('button', {name: 'common.previous'}));
    fireEvent.click(screen.getByTestId('select-host-2'));
    fireEvent.click(screen.getByRole('button', {name: 'common.previous'}));

    expect(screen.getByTestId('switch-hybrid-btn')).toBeDisabled();
    expect(screen.queryByTestId('infra-target-control')).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', {name: 'common.next'}));
    fireEvent.click(screen.getByRole('button', {name: 'common.next'}));
    fireEvent.click(screen.getByRole('button', {name: 'common.next'}));

    await waitFor(() => {
      expect(
        screen.getByRole('button', {name: 'common.next'}),
      ).not.toHaveAttribute('aria-disabled', 'true');
    });
    fireEvent.click(screen.getByRole('button', {name: 'common.next'}));
    fireEvent.click(screen.getByRole('button', {name: 'cluster.wizard.startDeploy'}));

    expect(screen.getByRole('alert')).toHaveTextContent('host-1');
    expect(screen.getByRole('alert')).not.toHaveTextContent('host-2');
    expect(stopNodeSafeMock).not.toHaveBeenCalled();
    fireEvent.click(screen.getByText('confirm-deploy'));
    await waitFor(() => {
      expect(removeNodeSafeMock).toHaveBeenCalledWith(99, 103);
    });
    await waitFor(() => {
      expect(startInstallationMock).toHaveBeenCalledTimes(5);
    });
    expect(runPrecheckMock).toHaveBeenNthCalledWith(
      1,
      1,
      expect.objectContaining({cluster_id: undefined}),
    );
    expect(runPrecheckMock).toHaveBeenLastCalledWith(
      1,
      expect.objectContaining({
        cluster_id: 99,
        java_home: '/opt/jdk17',
      }),
    );
    expect(updateClusterSafeMock.mock.calls[0][1]).not.toHaveProperty(
      'environment',
    );
    expect(stopNodeSafeMock).toHaveBeenNthCalledWith(1, 99, 101);
    expect(stopNodeSafeMock).toHaveBeenNthCalledWith(2, 99, 102);
    expect(stopNodeSafeMock).toHaveBeenCalledTimes(2);
    expect(events).toEqual([
      'install:1:master',
      'install:1:worker',
      'install:2:worker',
      'stop:99:101',
      'install:retry:1:master',
      'stop:99:102',
      'install:retry:1:worker',
    ]);
    expect(startInstallationMock).toHaveBeenNthCalledWith(
      4,
      1,
      expect.objectContaining({
        node_role: NodeRole.MASTER,
        java_home: '/opt/jdk17',
      }),
    );
  });

  it('skips stopping unchanged running nodes and does not stop inactive error nodes on retry', async () => {
    runPrecheckMock.mockResolvedValue(passedPrecheck);
    createClusterSafeMock.mockResolvedValue({success: true, data: {id: 99}});
    updateClusterSafeMock.mockResolvedValue({success: true, data: {id: 99}});
    getNodesSafeMock
      .mockResolvedValueOnce({success: true, data: []})
      .mockResolvedValueOnce({
        success: true,
        data: [
          {
            id: 101,
            cluster_id: 99,
            host_id: 1,
            host_name: 'host-1',
            host_ip: '10.0.0.1',
            role: NodeRole.MASTER,
            install_dir: '/opt/seatunnel-2.3.13',
            hazelcast_port: 5801,
            api_port: 8080,
            worker_port: 0,
            status: NodeStatus.RUNNING,
            process_pid: 4242,
            process_status: 'running',
            created_at: '2026-12-01T00:00:00Z',
            updated_at: '2026-12-01T00:00:00Z',
          },
          {
            id: 102,
            cluster_id: 99,
            host_id: 1,
            host_name: 'host-1',
            host_ip: '10.0.0.1',
            role: NodeRole.WORKER,
            install_dir: '/opt/seatunnel-2.3.13',
            hazelcast_port: 5802,
            api_port: 0,
            worker_port: 0,
            status: NodeStatus.RUNNING,
            process_pid: 4243,
            process_status: 'running',
            created_at: '2026-12-01T00:00:00Z',
            updated_at: '2026-12-01T00:00:00Z',
          },
          {
            id: 103,
            cluster_id: 99,
            host_id: 2,
            host_name: 'host-2',
            host_ip: '10.0.0.2',
            role: NodeRole.WORKER,
            install_dir: '/opt/seatunnel-2.3.13',
            hazelcast_port: 5802,
            api_port: 0,
            worker_port: 0,
            status: NodeStatus.ERROR,
            process_pid: 0,
            process_status: 'stopped',
            created_at: '2026-12-01T00:00:00Z',
            updated_at: '2026-12-01T00:00:00Z',
          },
        ],
      });
    addNodeSafeMock.mockImplementation(
      async (_clusterId: number, payload: {host_id: number; role: NodeRole}) => ({
        success: true,
        data: {id: payload.host_id * 10, ...payload},
      }),
    );
    updateNodeSafeMock.mockResolvedValue({success: true, data: {}});
    stopNodeSafeMock.mockResolvedValue({success: true, data: {success: true}});
    startInstallationMock
      .mockResolvedValueOnce({status: 'success', steps: []})
      .mockResolvedValueOnce({status: 'success', steps: []})
      .mockResolvedValueOnce({status: 'failed', error: 'worker failed', steps: []})
      .mockResolvedValueOnce({status: 'success', steps: []});

    render(<ClusterDeployWizard open onOpenChange={vi.fn()} />);

    fireEvent.change(screen.getByTestId('cluster-name-input'), {
      target: {value: 'cluster-retry-skip'},
    });
    fireEvent.click(screen.getByRole('button', {name: 'common.next'}));

    await screen.findByTestId('select-host-1');
    fireEvent.click(screen.getByTestId('select-host-1'));
    fireEvent.click(screen.getByTestId('toggle-master-1'));
    fireEvent.click(screen.getByTestId('select-host-2'));
    fireEvent.click(screen.getByRole('button', {name: 'common.next'}));
    fireEvent.click(screen.getByRole('button', {name: 'common.next'}));

    await waitFor(() => {
      expect(
        screen.getByRole('button', {name: 'common.next'}),
      ).not.toHaveAttribute('aria-disabled', 'true');
    });
    fireEvent.click(screen.getByRole('button', {name: 'common.next'}));
    fireEvent.click(screen.getByRole('button', {name: 'cluster.wizard.startDeploy'}));

    await waitFor(() => {
      expect(screen.getByTestId('deploy-status')).toHaveTextContent('failed');
    });

    fireEvent.click(screen.getByTestId('back-to-plugins-btn'));
    fireEvent.click(screen.getByRole('button', {name: 'cluster.wizard.startDeploy'}));

    await waitFor(() => {
      expect(startInstallationMock).toHaveBeenCalledTimes(4);
    });
    expect(stopNodeSafeMock).not.toHaveBeenCalled();
    expect(startInstallationMock).toHaveBeenNthCalledWith(
      4,
      2,
      expect.objectContaining({node_role: NodeRole.WORKER}),
    );
  });
});
