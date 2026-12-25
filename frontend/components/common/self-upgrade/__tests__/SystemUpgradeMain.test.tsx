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
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react';
import type {StatusResponse} from '@/lib/services/self-upgrade';

vi.mock('next-intl', () => ({
  useTranslations: () => (key: string, values?: Record<string, unknown>) =>
    values ? `${key}:${JSON.stringify(values)}` : key,
}));

vi.mock('@/components/common/layout/WorkspaceHeader', () => ({
  WorkspaceHeader: ({
    title,
    actions,
  }: {
    title: React.ReactNode;
    actions?: React.ReactNode;
  }) => (
    <div>
      {title}
      {actions}
    </div>
  ),
}));

vi.mock('@/lib/toast', () => ({
  toast: {message: vi.fn(), success: vi.fn(), error: vi.fn()},
}));

const {selfUpgrade} = vi.hoisted(() => ({
  selfUpgrade: {
    getStatus: vi.fn(),
    getHistory: vi.fn(),
    execute: vi.fn(),
    rolloutAgents: vi.fn(),
    check: vi.fn(),
    startDownload: vi.fn(),
    importOffline: vi.fn(),
    cancelStage: vi.fn(),
  },
}));
vi.mock('@/lib/services', () => ({default: {selfUpgrade}}));

import {SystemUpgradeMain, stageBlockKind} from '../SystemUpgradeMain';

function stagedStatus(extra: Partial<StatusResponse> = {}): StatusResponse {
  return {
    current_version: '1.0.0',
    latest_version: '1.0.1',
    update_available: true,
    checked: true,
    overall_status: 'staged',
    stage: {
      status: 'staged',
      progress: 100,
      target_version: '1.0.1',
      assets: [],
      cancellable: false,
    },
    mock_mode: false,
    deployment_type: 'host',
    agents: [
      {
        host_id: 1,
        host_name: 'w1',
        version: '1.0.0',
        online: true,
        up_to_date: false,
      },
      {
        host_id: 2,
        host_name: 'w2',
        version: '1.0.0',
        online: false,
        up_to_date: false,
      },
    ],
    agents_outdated: 2,
    restart_plan: {
      control_plane_strategy: 'standalone',
      frontend_detected: false,
      restarts_agents: true,
      restarts_proxies: true,
      seatunnel_affected: false,
    },
    ...extra,
  };
}

beforeEach(() => {
  if (!window.matchMedia) {
    window.matchMedia = ((query: string) => ({
      matches: false,
      media: query,
      onchange: null,
      addListener: () => {},
      removeListener: () => {},
      addEventListener: () => {},
      removeEventListener: () => {},
      dispatchEvent: () => false,
    })) as unknown as typeof window.matchMedia;
  }
  Object.values(selfUpgrade).forEach((fn) => fn.mockReset());
  selfUpgrade.getStatus.mockResolvedValue(stagedStatus());
  selfUpgrade.getHistory.mockResolvedValue([]);
  selfUpgrade.execute.mockResolvedValue({
    id: 't1',
    kind: 'execute',
    status: 'upgrading',
    cancellable: false,
  });
  selfUpgrade.rolloutAgents.mockResolvedValue({
    id: 'r1',
    kind: 'agent_rollout',
    status: 'upgrading',
    cancellable: false,
  });
});
afterEach(cleanup);

describe('SystemUpgradeMain execute buttons', () => {
  it('dry-run button posts mode=dry_run', async () => {
    render(<SystemUpgradeMain />);
    const btn = await screen.findByTestId('self-upgrade-dry-run');
    await waitFor(() =>
      expect((btn as HTMLButtonElement).disabled).toBe(false),
    );
    fireEvent.click(btn);
    await waitFor(() => expect(selfUpgrade.execute).toHaveBeenCalledTimes(1));
    expect(selfUpgrade.execute).toHaveBeenCalledWith({mode: 'dry_run'});
  });

  it('start upgrade posts mode=apply only after the confirm dialog', async () => {
    render(<SystemUpgradeMain />);
    const btn = await screen.findByTestId('self-upgrade-start');
    await waitFor(() =>
      expect((btn as HTMLButtonElement).disabled).toBe(false),
    );
    fireEvent.click(btn);
    expect(selfUpgrade.execute).not.toHaveBeenCalled();
    const dialog = screen.getByTestId('self-upgrade-confirm');
    expect(within(dialog).getByTestId('confirm-nodes').textContent).toContain(
      'confirmNodesValue:{"total":2,"toUpgrade":2,"online":1,"offline":1}',
    );
    fireEvent.click(within(dialog).getByTestId('self-upgrade-confirm-apply'));
    await waitFor(() => expect(selfUpgrade.execute).toHaveBeenCalledTimes(1));
    expect(selfUpgrade.execute).toHaveBeenCalledWith({mode: 'apply'});
  });

  it('shows the dry-run result clearly as not applied and keeps the upgrade available', async () => {
    selfUpgrade.getStatus.mockResolvedValue(
      stagedStatus({
        active_task: {
          id: 't1',
          kind: 'execute',
          status: 'succeeded',
          execution_mode: 'dry_run',
          dry_run: true,
          cancellable: false,
          restarts: [
            {
              component: 'control_plane',
              strategy: 'standalone',
              status: 'planned',
            },
          ],
        },
      }),
    );
    render(<SystemUpgradeMain />);
    expect(await screen.findByTestId('dry-run-result')).toBeTruthy();
    expect(screen.getByText('dryRunDoneTitle')).toBeTruthy();
    expect(screen.getAllByTestId('execution-mode-badge')[0].textContent).toBe(
      'modeDryRun',
    );
    expect(screen.getByText('restartPlanned')).toBeTruthy();
    await waitFor(() =>
      expect(
        (screen.getByTestId('self-upgrade-start') as HTMLButtonElement)
          .disabled,
      ).toBe(false),
    );
  });

  it('labels history records as apply or dry run', async () => {
    selfUpgrade.getHistory.mockResolvedValue([
      {
        id: 'a',
        started_at: '',
        completed_at: '',
        duration_ms: 1000,
        from_version: '1.0.0',
        target_version: '1.0.1',
        mode: 'offline',
        deployment_type: 'host',
        status: 'succeeded',
        execution_mode: 'apply',
      },
      {
        id: 'b',
        started_at: '',
        completed_at: '',
        duration_ms: 1000,
        from_version: '1.0.0',
        target_version: '1.0.1',
        mode: 'offline',
        deployment_type: 'host',
        status: 'succeeded',
        execution_mode: 'dry_run',
        dry_run: true,
      },
    ]);
    render(<SystemUpgradeMain />);
    await waitFor(() =>
      expect(screen.getAllByTestId('execution-mode-badge').length).toBe(2),
    );
    const badges = screen
      .getAllByTestId('execution-mode-badge')
      .map((b) => b.textContent);
    expect(badges).toEqual(['modeApply', 'modeDryRun']);
    expect(screen.getByText('historyDryRunDone')).toBeTruthy();
  });
});

describe('SystemUpgradeMain check for updates', () => {
  it('shows an inline check entry while unchecked and both entries call check', async () => {
    selfUpgrade.getStatus.mockResolvedValue(
      stagedStatus({
        checked: false,
        latest_version: '',
        update_available: false,
        overall_status: 'idle',
        stage: {status: 'idle', progress: 0, assets: [], cancellable: false},
      }),
    );
    selfUpgrade.check.mockResolvedValue({
      current_version: '1.0.0',
      latest_version: '1.0.1',
      update_available: true,
      checked_at: '2026-10-26T00:00:00Z',
    });
    render(<SystemUpgradeMain />);
    const inline = await screen.findByTestId('self-upgrade-check-inline');
    expect(inline.textContent).toBe('checkUpdate');
    fireEvent.click(inline);
    await waitFor(() => expect(selfUpgrade.check).toHaveBeenCalledTimes(1));

    const header = screen.getByTestId('self-upgrade-check');
    expect(header.textContent).toBe('checkUpdate');
    await waitFor(() =>
      expect((header as HTMLButtonElement).disabled).toBe(false),
    );
    fireEvent.click(header);
    await waitFor(() => expect(selfUpgrade.check).toHaveBeenCalledTimes(2));
  });

  it('shows the latest version once checked', async () => {
    render(<SystemUpgradeMain />);
    await screen.findByText('v1.0.1');
    expect(screen.queryByTestId('self-upgrade-check-inline')).toBeNull();
  });
});

describe('stage (download / import) blocked reasons', () => {
  const idle = {status: 'idle', progress: 0, assets: [], cancellable: false};

  it.each([
    [
      'unchecked',
      stagedStatus({checked: false, update_available: false, overall_status: 'idle', stage: idle}),
      false,
      'checkFirst',
    ],
    [
      'checked without an update',
      stagedStatus({update_available: false, overall_status: 'up_to_date', stage: idle}),
      false,
      'checkFirst',
    ],
    ['same version already staged', stagedStatus(), false, 'alreadyStaged'],
    ['a newer version than the staged one', stagedStatus(), true, null],
    ['update available', stagedStatus({overall_status: 'available', stage: idle}), false, null],
    [
      'staging',
      stagedStatus({overall_status: 'staging', stage: {...idle, status: 'staging', progress: 40}}),
      false,
      'staging',
    ],
    ['upgrading', stagedStatus({overall_status: 'upgrading'}), false, 'upgrading'],
    [
      'succeeded',
      stagedStatus({overall_status: 'succeeded', update_available: false, stage: idle}),
      false,
      'completed',
    ],
    [
      'agent rollout succeeded with a newer release',
      stagedStatus({
        overall_status: 'succeeded',
        stage: idle,
        active_task: {id: 'r1', kind: 'agent_rollout', status: 'succeeded', cancellable: false},
      }),
      false,
      null,
    ],
    ['docker', stagedStatus({deployment_type: 'docker'}), false, 'docker'],
    ['kubernetes', stagedStatus({deployment_type: 'kubernetes'}), false, 'kubernetes'],
  ] as const)('%s', (_name, status, newer, expected) => {
    expect(stageBlockKind(status as StatusResponse, newer)).toBe(expected);
  });

  it('gives the download button a state-specific reason', async () => {
    globalThis.ResizeObserver ??= class {
      observe() {}
      unobserve() {}
      disconnect() {}
    } as unknown as typeof ResizeObserver;
    render(<SystemUpgradeMain />);
    const download = await screen.findByTestId('self-upgrade-download');
    await waitFor(() =>
      expect(download).toHaveAttribute('aria-disabled', 'true'),
    );
    expect((download as HTMLButtonElement).disabled).toBe(false);
    fireEvent.focus(download);
    expect(await screen.findByRole('tooltip')).toHaveTextContent(
      'blockedAlreadyStaged',
    );
    fireEvent.click(download);
    expect(selfUpgrade.startDownload).not.toHaveBeenCalled();
  });

  it('keeps the download button a native disabled while staging', async () => {
    selfUpgrade.getStatus.mockResolvedValue(
      stagedStatus({
        overall_status: 'staging',
        stage: {status: 'staging', progress: 40, assets: [], cancellable: false},
      }),
    );
    render(<SystemUpgradeMain />);
    const staging = await screen.findByTestId('self-upgrade-download');
    await waitFor(() =>
      expect((staging as HTMLButtonElement).disabled).toBe(true),
    );
    expect(staging).not.toHaveAttribute('aria-disabled');
  });

  it('explains why start upgrade is unavailable while an upgrade is running', async () => {
    selfUpgrade.getStatus.mockResolvedValue(
      stagedStatus({overall_status: 'upgrading'}),
    );
    render(<SystemUpgradeMain />);
    const start = await screen.findByTestId('self-upgrade-start');
    await waitFor(() => expect(start).toHaveAttribute('aria-disabled', 'true'));
    expect(screen.getByTestId('self-upgrade-download')).toHaveAttribute(
      'aria-disabled',
      'true',
    );
  });
});

describe('SystemUpgradeMain container modes and standalone Agent rollout', () => {
  it('renders Docker Compose guidance in Docker mode, hides host-only stage/execute controls, and triggers outdated Agent rollout after confirm', async () => {
    selfUpgrade.getStatus.mockResolvedValue(
      stagedStatus({
        deployment_type: 'docker',
        overall_status: 'up_to_date',
        update_available: false,
        stage: {status: 'idle', progress: 0, assets: [], cancellable: false},
        agents: [
          {
            host_id: 81,
            host_name: 'prod-81',
            host_environment: 'prod',
            online: true,
            version: '0.1.0',
            up_to_date: false,
          },
        ],
        docker_compose_upgrade_cmd:
          'docker compose pull && docker compose up -d',
      }),
    );

    render(<SystemUpgradeMain />);
    const guidance = await screen.findByTestId('container-upgrade-guidance');
    expect(guidance.textContent).toContain('dockerMode');
    expect(guidance.textContent).toContain('docker compose pull && docker compose up -d');
    expect(screen.getByTestId('self-upgrade-deployment-mode').textContent).toBe(
      'dockerMode',
    );
    expect(screen.queryByTestId('self-upgrade-download')).toBeNull();
    expect(screen.queryByTestId('self-upgrade-start')).toBeNull();

    const rolloutBtn = screen.getByTestId('self-upgrade-rollout-agents');
    fireEvent.click(rolloutBtn);
    expect(selfUpgrade.rolloutAgents).not.toHaveBeenCalled();

    const opened = screen.getByTestId('self-upgrade-rollout-confirm');
    expect(within(opened).getByRole('alert').textContent).toContain(
      'prod-81 (#81)',
    );
    fireEvent.click(within(opened).getByText('confirmCancel'));
    expect(selfUpgrade.rolloutAgents).not.toHaveBeenCalled();
    fireEvent.click(rolloutBtn);
    const dialog = screen.getByTestId('self-upgrade-rollout-confirm');
    fireEvent.click(
      within(dialog).getByTestId('self-upgrade-rollout-confirm-apply'),
    );
    await waitFor(() =>
      expect(selfUpgrade.rolloutAgents).toHaveBeenCalledWith({mode: 'apply'}),
    );
  });

  it('renders Helm upgrade guidance in Kubernetes mode, hides host-only stage/execute controls, and triggers outdated Agent rollout after confirm', async () => {
    selfUpgrade.getStatus.mockResolvedValue(
      stagedStatus({
        deployment_type: 'kubernetes',
        overall_status: 'available',
        stage: {status: 'idle', progress: 0, assets: [], cancellable: false},
        docker_compose_upgrade_cmd:
          'helm upgrade stx oci://ghcr.io/leonyoah/charts/stx --version 1.0.1 -n ops --reuse-values',
      }),
    );

    render(<SystemUpgradeMain />);
    const guidance = await screen.findByTestId('container-upgrade-guidance');
    expect(guidance.textContent).toContain('kubernetesMode');
    expect(guidance.textContent).toContain(
      'helm upgrade stx oci://ghcr.io/leonyoah/charts/stx --version 1.0.1 -n ops --reuse-values',
    );
    expect(screen.getByTestId('self-upgrade-deployment-mode').textContent).toBe(
      'kubernetesMode',
    );
    expect(screen.queryByTestId('self-upgrade-download')).toBeNull();
    expect(screen.queryByTestId('self-upgrade-start')).toBeNull();

    const rolloutBtn = screen.getByTestId('self-upgrade-rollout-agents');
    fireEvent.click(rolloutBtn);
    expect(selfUpgrade.rolloutAgents).not.toHaveBeenCalled();

    const dialog = screen.getByTestId('self-upgrade-rollout-confirm');
    fireEvent.click(
      within(dialog).getByTestId('self-upgrade-rollout-confirm-apply'),
    );
    await waitFor(() =>
      expect(selfUpgrade.rolloutAgents).toHaveBeenCalledWith({mode: 'apply'}),
    );
  });

  it('shows history load failure with retry instead of empty state', async () => {
    selfUpgrade.getHistory.mockRejectedValueOnce(new Error('network down'));
    render(<SystemUpgradeMain />);
    expect(await screen.findByText('historyLoadFailed')).toBeTruthy();

    selfUpgrade.getHistory.mockResolvedValueOnce([]);
    fireEvent.click(screen.getByRole('button', {name: 'retry'}));
    expect(await screen.findByText('historyEmpty')).toBeTruthy();
  });

  it('marks rollout agents button aria-disabled with reason while upgrading', async () => {
    globalThis.ResizeObserver ??= class {
      observe() {}
      unobserve() {}
      disconnect() {}
    } as unknown as typeof ResizeObserver;
    selfUpgrade.getStatus.mockResolvedValue(
      stagedStatus({overall_status: 'upgrading'}),
    );
    render(<SystemUpgradeMain />);
    const rolloutBtn = await screen.findByTestId('self-upgrade-rollout-agents');
    expect(rolloutBtn).toHaveAttribute('aria-disabled', 'true');
    fireEvent.focus(rolloutBtn);
    expect(await screen.findByRole('tooltip')).toHaveTextContent(
      'rolloutBlockedUpgrading',
    );
  });

  it('keeps offline dropzone available before an online version check', async () => {
    render(<SystemUpgradeMain />);
    await screen.findByTestId('self-upgrade-download');
    const offlineTab = screen.getByRole('tab', {name: 'tabOffline'});
    fireEvent.mouseDown(offlineTab, {button: 0});
    fireEvent.click(offlineTab);
    const dropzone = await screen.findByTestId('self-upgrade-offline-upload');
    expect(dropzone).not.toHaveAttribute('aria-disabled');
    expect(dropzone.querySelector('input[type="file"]')).toBeTruthy();
  });
});

describe('SystemUpgradeMain edge states', () => {
  it('keeps offline import blocked while an online download is pending', async () => {
    globalThis.ResizeObserver ??= class {
      observe() {}
      unobserve() {}
      disconnect() {}
    } as unknown as typeof ResizeObserver;
    selfUpgrade.getStatus.mockResolvedValue(
      stagedStatus({
        overall_status: 'available',
        stage: {status: 'idle', progress: 0, assets: [], cancellable: false},
      }),
    );
    selfUpgrade.startDownload.mockReturnValue(new Promise(() => {}));
    render(<SystemUpgradeMain />);
    fireEvent.click(await screen.findByTestId('self-upgrade-download'));
    await waitFor(() => expect(selfUpgrade.startDownload).toHaveBeenCalled());
    const offlineTab = screen.getByRole('tab', {name: 'tabOffline'});
    fireEvent.mouseDown(offlineTab, {button: 0});
    fireEvent.click(offlineTab);
    const dropzone = await screen.findByTestId('self-upgrade-offline-upload');
    expect(dropzone.querySelector('input[type="file"]')).toBeDisabled();
    expect(screen.getByTestId('self-upgrade-import')).toBeDisabled();
  });

  it('shows a placeholder instead of NaN when history duration is missing', async () => {
    selfUpgrade.getHistory.mockResolvedValue([
      {
        id: 'a',
        started_at: '',
        completed_at: '',
        from_version: '1.0.0',
        target_version: '1.0.1',
        mode: 'offline',
        deployment_type: 'host',
        status: 'succeeded',
        execution_mode: 'apply',
      },
    ]);
    render(<SystemUpgradeMain />);
    await screen.findByTestId('execution-mode-badge');
    expect(screen.queryByText(/NaN/)).toBeNull();
  });

  it('keeps the skeleton for its minimum stay after a slow first response', async () => {
    vi.useFakeTimers();
    try {
      selfUpgrade.getStatus.mockImplementation(
        () =>
          new Promise((resolve) => setTimeout(() => resolve(stagedStatus()), 350)),
      );
      const {container} = render(<SystemUpgradeMain />);
      const skeletonCount = () =>
        container.querySelectorAll('[data-slot="skeleton"]').length;
      await act(async () => {
        await vi.advanceTimersByTimeAsync(320);
      });
      expect(skeletonCount()).toBeGreaterThan(0);
      await act(async () => {
        await vi.advanceTimersByTimeAsync(100);
      });
      expect(skeletonCount()).toBeGreaterThan(0);
      expect(screen.queryByTestId('self-upgrade-download')).toBeNull();
      await act(async () => {
        await vi.advanceTimersByTimeAsync(500);
      });
      expect(skeletonCount()).toBe(0);
      expect(screen.getByTestId('self-upgrade-download')).toBeTruthy();
    } finally {
      vi.useRealTimers();
    }
  });

  it('refreshes history once a dry run settles while the package stays staged', async () => {
    selfUpgrade.getStatus
      .mockResolvedValueOnce(
        stagedStatus({
          overall_status: 'upgrading',
          active_task: {id: 't1', kind: 'execute', status: 'upgrading', dry_run: true, cancellable: false},
        }),
      )
      .mockResolvedValue(
        stagedStatus({
          active_task: {id: 't1', kind: 'execute', status: 'succeeded', dry_run: true, cancellable: false},
        }),
      );
    render(<SystemUpgradeMain />);
    await waitFor(() => expect(selfUpgrade.getStatus).toHaveBeenCalledTimes(2), {
      timeout: 3000,
    });
    await waitFor(() => expect(selfUpgrade.getHistory).toHaveBeenCalledTimes(2));
  });

  it('shows step messages when the step has no error', async () => {
    selfUpgrade.getStatus.mockResolvedValue(
      stagedStatus({
        active_task: {
          id: 't1',
          kind: 'execute',
          status: 'succeeded',
          dry_run: true,
          cancellable: false,
          steps: [
            {code: 'control_plane', label: 'control', status: 'succeeded', message: 'would replace stx binary'},
          ],
        },
      }),
    );
    render(<SystemUpgradeMain />);
    expect(await screen.findByText('would replace stx binary')).toBeTruthy();
  });

  it('keeps check failure banner visible after background status refresh', async () => {
    selfUpgrade.getStatus.mockResolvedValue(
      stagedStatus({
        checked: false,
        update_available: false,
        overall_status: 'idle',
        stage: {mode: 'online', status: 'idle', progress: 0, assets: [], cancellable: false},
      }),
    );
    selfUpgrade.check.mockResolvedValue({
      current_version: '1.6.0',
      latest_version: '',
      update_available: false,
      error_code: 'check_fail',
      message: 'github api timeout',
    });
    render(<SystemUpgradeMain />);
    const checkBtn = await screen.findByTestId('self-upgrade-check');
    fireEvent.click(checkBtn);
    await waitFor(() => expect(selfUpgrade.check).toHaveBeenCalledTimes(1));
    expect(await screen.findByText('errCheckFail')).toBeTruthy();
  });

  it('allows resetting a failed stage when cancellable is false', async () => {
    selfUpgrade.getStatus.mockResolvedValue(
      stagedStatus({
        overall_status: 'failed',
        stage: {
          mode: 'online',
          status: 'failed',
          progress: 0,
          target_version: '1.6.1',
          assets: [{id: 'bundle', name: 'bundle', description: 'bundle', required: true, status: 'failed'}],
          cancellable: false,
          message: 'HTTP 404',
        },
      }),
    );
    selfUpgrade.cancelStage.mockResolvedValue({});
    render(<SystemUpgradeMain />);
    const resetBtn = await screen.findByRole('button', {name: 'resetStage'});
    fireEvent.click(resetBtn);
    await waitFor(() => expect(selfUpgrade.cancelStage).toHaveBeenCalledTimes(1));
  });

  it('localizes agent_rollout mode in upgrade history', async () => {
    selfUpgrade.getStatus.mockResolvedValue(stagedStatus());
    selfUpgrade.getHistory.mockResolvedValue([
      {
        id: 'h1',
        from_version: '1.6.0',
        to_version: '1.6.1',
        mode: 'agent_rollout',
        status: 'succeeded',
        started_at: '2026-12-08T10:00:00Z',
        finished_at: '2026-12-08T10:01:00Z',
      },
    ]);
    render(<SystemUpgradeMain />);
    expect(await screen.findByText('modeAgentRollout')).toBeTruthy();
    expect(screen.queryByText('agent_rollout')).toBeNull();
  });

  it('unlocks staging when a newer version is available after host upgrade succeeded', async () => {
    selfUpgrade.getStatus.mockResolvedValue(
      stagedStatus({
        overall_status: 'succeeded',
        checked: true,
        update_available: true,
        latest_version: '1.6.2',
        stage: {mode: 'online', status: 'idle', progress: 0, assets: [], cancellable: false},
      }),
    );
    render(<SystemUpgradeMain />);
    const dlBtn = await screen.findByTestId('self-upgrade-download');
    expect(dlBtn.getAttribute('aria-disabled')).not.toBe('true');
  });
});
