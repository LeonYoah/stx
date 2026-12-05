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
import {ClusterDeployWizard} from '../../ClusterDeployWizard';
import {NodeRole} from '@/lib/services/cluster/types';
import {HostStatus, HostType} from '@/lib/services/host/types';
import type {PrecheckResult} from '@/lib/services/installer/types';
import type {ClusterDeployConfig, HostWithRole} from '../types';

const getHostsSafeMock = vi.fn();
const runPrecheckMock = vi.fn();

vi.mock('next-intl', () => ({
  useTranslations: () => (key: string) => key,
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
  default: () => <div />,
}));

vi.mock('@/components/common/layout', () => ({
  ConfirmDialog: () => null,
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

const mockPackages = {
  versions: ['3.1.0'],
  recommended_version: '3.1.0',
  local_packages: [],
  version_capabilities: {
    '3.1.0': {
      supports_http_service: true,
      supports_event_channel: true,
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
    },
  },
}));

vi.mock('../ClusterWizardStepper', () => ({
  ClusterWizardStepper: () => <div />,
}));

vi.mock('../ClusterBasicStep', () => ({
  ClusterBasicStep: ({
    config,
    updateConfig,
  }: {
    config: ClusterDeployConfig;
    updateConfig: (u: Partial<ClusterDeployConfig>) => void;
  }) => (
    <div>
      <input
        data-testid='cluster-name-input'
        value={config.name}
        onChange={(e) => updateConfig({name: e.target.value})}
      />
    </div>
  ),
}));

vi.mock('../ClusterHostsStep', () => ({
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
            data-testid={`add-master-${item.host.id}`}
            onClick={() => toggleHostRole(item.host.id, NodeRole.MASTER)}
          >
            master
          </button>
        </div>
      ))}
    </div>
  ),
}));

vi.mock('../ClusterConfigStep', () => ({
  ClusterConfigStep: ({
    config,
    updateConfig,
  }: {
    config: ClusterDeployConfig;
    updateConfig: (u: Partial<ClusterDeployConfig>) => void;
  }) => (
    <div>
      <input
        data-testid='install-dir-input'
        value={config.installDir}
        onChange={(e) => updateConfig({installDir: e.target.value})}
      />
      <input
        data-testid='cluster-port-input'
        value={String(config.clusterPort)}
        onChange={(e) => updateConfig({clusterPort: Number(e.target.value)})}
      />
    </div>
  ),
}));

vi.mock('../ClusterPluginsStep', () => ({
  ClusterPluginsStep: () => <div data-testid='plugins-step' />,
}));

vi.mock('../ClusterDeployStep', () => ({
  ClusterDeployStep: () => <div />,
}));

vi.mock('../ClusterCompleteStep', () => ({
  ClusterCompleteStep: () => <div />,
}));

vi.mock('../K8sWizardSteps', () => ({
  K8sBasicContent: () => null,
  K8sConfigContent: () => null,
  K8sPrecheckContent: () => null,
  buildK8sCreatePayload: () => ({}),
}));

vi.mock('../K8sResourcesStep', () => ({
  K8sResourcesStep: () => null,
}));

const passedResult: PrecheckResult = {
  overall_status: 'passed',
  summary: 'passed',
  items: [{name: 'disk', status: 'passed', message: 'ok'}],
};

const failedDirResult: PrecheckResult = {
  overall_status: 'failed',
  summary: 'failed',
  items: [{name: 'disk', status: 'failed', message: 'permission denied'}],
};

describe('ClusterDeployWizard bare-metal precheck invalidation', () => {
  beforeEach(() => {
    getHostsSafeMock.mockReset();
    runPrecheckMock.mockReset();
    getHostsSafeMock.mockResolvedValue({
      success: true,
      data: {
        hosts: [
          {
            id: 3,
            name: 'dataops-seatunnel-03',
            host_type: HostType.BARE_METAL,
            status: HostStatus.CONNECTED,
            ip_address: '10.0.0.3',
            total_memory: 16 * 1024 * 1024 * 1024,
          },
        ],
      },
    });
  });

  afterEach(() => {
    cleanup();
  });

  it('invalidates stale precheck results and re-runs precheck after installDir changes', async () => {
    runPrecheckMock.mockImplementation(
      async (_hostId: number, payload: {install_dir?: string}) =>
        payload.install_dir === '/home/stx/seatunnel'
          ? passedResult
          : failedDirResult,
    );

    render(<ClusterDeployWizard open onOpenChange={vi.fn()} />);

    fireEvent.change(screen.getByTestId('cluster-name-input'), {
      target: {value: 'cluster-a'},
    });
    fireEvent.click(screen.getByRole('button', {name: 'common.next'}));

    await screen.findByTestId('select-host-3');
    fireEvent.click(screen.getByTestId('select-host-3'));
    fireEvent.click(screen.getByTestId('add-master-3'));
    fireEvent.click(screen.getByRole('button', {name: 'common.next'}));

    fireEvent.change(screen.getByTestId('install-dir-input'), {
      target: {value: '/home/stx/seatunnel'},
    });
    fireEvent.click(screen.getByRole('button', {name: 'common.next'}));

    await waitFor(() => {
      expect(runPrecheckMock).toHaveBeenCalledTimes(1);
      expect(runPrecheckMock).toHaveBeenLastCalledWith(
        3,
        expect.objectContaining({install_dir: '/home/stx/seatunnel'}),
      );
    });
    await waitFor(() => {
      expect(
        screen.getByRole('button', {name: 'common.next'}),
      ).not.toHaveAttribute('aria-disabled', 'true');
    });

    fireEvent.click(screen.getByRole('button', {name: 'common.previous'}));
    fireEvent.change(screen.getByTestId('install-dir-input'), {
      target: {value: '/opt/seatunnel-3.1.0'},
    });
    fireEvent.click(screen.getByRole('button', {name: 'common.next'}));

    await waitFor(() => {
      expect(runPrecheckMock).toHaveBeenCalledTimes(2);
      expect(runPrecheckMock).toHaveBeenLastCalledWith(
        3,
        expect.objectContaining({install_dir: '/opt/seatunnel-3.1.0'}),
      );
    });
    await waitFor(() => {
      expect(
        screen.getByRole('button', {name: 'common.next'}),
      ).toHaveAttribute('aria-disabled', 'true');
    });
  });

  it('keeps precheck valid when only unrelated fields like cluster name change', async () => {
    runPrecheckMock.mockResolvedValue(passedResult);

    render(<ClusterDeployWizard open onOpenChange={vi.fn()} />);

    fireEvent.change(screen.getByTestId('cluster-name-input'), {
      target: {value: 'cluster-a'},
    });
    fireEvent.click(screen.getByRole('button', {name: 'common.next'}));

    await screen.findByTestId('select-host-3');
    fireEvent.click(screen.getByTestId('select-host-3'));
    fireEvent.click(screen.getByTestId('add-master-3'));
    fireEvent.click(screen.getByRole('button', {name: 'common.next'}));
    fireEvent.click(screen.getByRole('button', {name: 'common.next'}));

    await waitFor(() => {
      expect(runPrecheckMock).toHaveBeenCalledTimes(1);
    });
    await waitFor(() => {
      expect(
        screen.getByRole('button', {name: 'common.next'}),
      ).not.toHaveAttribute('aria-disabled', 'true');
    });

    fireEvent.click(screen.getByRole('button', {name: 'common.previous'}));
    fireEvent.click(screen.getByRole('button', {name: 'common.previous'}));
    fireEvent.click(screen.getByRole('button', {name: 'common.previous'}));

    fireEvent.change(screen.getByTestId('cluster-name-input'), {
      target: {value: 'cluster-renamed'},
    });

    fireEvent.click(screen.getByRole('button', {name: 'common.next'}));
    fireEvent.click(screen.getByRole('button', {name: 'common.next'}));
    fireEvent.click(screen.getByRole('button', {name: 'common.next'}));

    await waitFor(() => {
      expect(
        screen.getByRole('button', {name: 'common.next'}),
      ).not.toHaveAttribute('aria-disabled', 'true');
    });
    expect(runPrecheckMock).toHaveBeenCalledTimes(1);
  });

  it('ignores stale in-flight precheck response if config changes before it resolves', async () => {
    let resolveFirst: (value: PrecheckResult) => void = () => {};
    runPrecheckMock
      .mockImplementationOnce(
        () =>
          new Promise<PrecheckResult>((resolve) => {
            resolveFirst = resolve;
          }),
      )
      .mockResolvedValueOnce(failedDirResult);

    render(<ClusterDeployWizard open onOpenChange={vi.fn()} />);

    fireEvent.change(screen.getByTestId('cluster-name-input'), {
      target: {value: 'cluster-a'},
    });
    fireEvent.click(screen.getByRole('button', {name: 'common.next'}));

    await screen.findByTestId('select-host-3');
    fireEvent.click(screen.getByTestId('select-host-3'));
    fireEvent.click(screen.getByTestId('add-master-3'));
    fireEvent.click(screen.getByRole('button', {name: 'common.next'}));
    fireEvent.click(screen.getByRole('button', {name: 'common.next'}));

    await waitFor(() => {
      expect(runPrecheckMock).toHaveBeenCalledTimes(1);
    });

    fireEvent.click(screen.getByRole('button', {name: 'common.previous'}));
    fireEvent.change(screen.getByTestId('cluster-port-input'), {
      target: {value: '5901'},
    });

    resolveFirst(passedResult);

    fireEvent.click(screen.getByRole('button', {name: 'common.next'}));

    await waitFor(() => {
      expect(runPrecheckMock).toHaveBeenCalledTimes(2);
    });
    await waitFor(() => {
      expect(
        screen.getByRole('button', {name: 'common.next'}),
      ).toHaveAttribute('aria-disabled', 'true');
    });
  });
});
