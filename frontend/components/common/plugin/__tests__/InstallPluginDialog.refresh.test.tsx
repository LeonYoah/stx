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

import {act, fireEvent, render, screen, waitFor} from '@testing-library/react';
import {NextIntlClientProvider} from 'next-intl';
import {afterEach, beforeEach, describe, expect, it, vi} from 'vitest';
import zh from '@/lib/i18n/locales/zh.json';
import type {Plugin} from '@/lib/services/plugin';
import {InstallPluginDialog} from '../InstallPluginDialog';

const getDownloadStatus = vi.fn();
const listLocalPlugins = vi.fn();
const getClusters = vi.fn();
const listInstalledPlugins = vi.fn();
const getOfficialDependencies = vi.fn();

globalThis.ResizeObserver ??= class {
  observe() {}
  unobserve() {}
  disconnect() {}
} as unknown as typeof ResizeObserver;

const installPluginAndWait = vi.fn();
const restartClusterSafe = vi.fn();

vi.mock('@/lib/services/plugin', async () => {
  const actual = await vi.importActual<typeof import('@/lib/services/plugin')>(
    '@/lib/services/plugin',
  );
  return {
    ...actual,
    PluginService: {
      ...actual.PluginService,
      getDownloadStatus: (...args: unknown[]) => getDownloadStatus(...args),
      listLocalPlugins: (...args: unknown[]) => listLocalPlugins(...args),
      listInstalledPlugins: (...args: unknown[]) =>
        listInstalledPlugins(...args),
      getOfficialDependencies: (...args: unknown[]) =>
        getOfficialDependencies(...args),
      downloadPlugin: vi.fn(),
      installPluginAndWait: (...args: unknown[]) =>
        installPluginAndWait(...args),
      uninstallPlugin: vi.fn(),
    },
  };
});

vi.mock('@/lib/services/cluster', async () => {
  const actual = await vi.importActual<typeof import('@/lib/services/cluster')>(
    '@/lib/services/cluster',
  );
  return {
    ...actual,
    ClusterService: {
      ...actual.ClusterService,
      getClusters: (...args: unknown[]) => getClusters(...args),
      restartClusterSafe: (...args: unknown[]) => restartClusterSafe(...args),
    },
  };
});

vi.mock('@/lib/toast', () => ({
  toast: {
    success: vi.fn(),
    error: vi.fn(),
    info: vi.fn(),
  },
}));

const samplePlugin: Plugin = {
  name: 'jdbc',
  display_name: 'JDBC',
  category: 'source',
  version: '2.3.12',
  description: '',
  group_id: 'org.apache.seatunnel',
  artifact_id: 'connector-jdbc',
  requires_profile_selection: true,
  dependencies: [],
};

function renderManageDialog(
  onDownloadComplete: () => void,
  open = true,
) {
  return render(
    <NextIntlClientProvider locale='zh' messages={zh}>
      <InstallPluginDialog
        open={open}
        onOpenChange={vi.fn()}
        plugin={samplePlugin}
        version='2.3.12'
        selectedProfileKeys={[]}
        onDownloadComplete={onDownloadComplete}
      />
    </NextIntlClientProvider>,
  );
}

describe('InstallPluginDialog ready-on-open stability', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    getClusters.mockResolvedValue({clusters: []});
    listInstalledPlugins.mockResolvedValue([]);
    getOfficialDependencies.mockResolvedValue({
      profiles: [
        {id: 1, profile_key: 'mysql', profile_name: 'MySQL', items: []},
        {id: 2, profile_key: 'postgresql', profile_name: 'PostgreSQL', items: []},
      ],
      effective_dependencies: [],
      disabled_dependencies: [],
      dependency_status: 'profile_required',
    });
    getDownloadStatus.mockResolvedValue({
      plugin_name: 'jdbc',
      version: '2.3.12',
      status: 'not_started',
      progress: 0,
    });
    listLocalPlugins.mockResolvedValue([
      {name: 'jdbc', version: '2.3.12', size: 1, category: 'source'},
    ]);
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it('does not notify parent or keep requesting when plugin is already local', async () => {
    const onDownloadComplete = vi.fn();
    renderManageDialog(onDownloadComplete);

    await waitFor(() => {
      expect(getDownloadStatus).toHaveBeenCalled();
      expect(listLocalPlugins).toHaveBeenCalled();
      expect(getClusters).toHaveBeenCalledTimes(1);
    });

    const statusCallsAfterSettle = getDownloadStatus.mock.calls.length;

    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 50));
    });

    expect(onDownloadComplete).not.toHaveBeenCalled();
    expect(getDownloadStatus.mock.calls.length).toBe(statusCallsAfterSettle);
    expect(getDownloadStatus.mock.calls.length).toBeLessThanOrEqual(2);
    expect(getClusters).toHaveBeenCalledTimes(1);
  });

  it('prefills install profile confirm from download-time selection and keeps AC11 idle', async () => {
    const onDownloadComplete = vi.fn();
    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <InstallPluginDialog
          open
          onOpenChange={vi.fn()}
          plugin={samplePlugin}
          version='2.3.12'
          selectedProfileKeys={['mysql']}
          onDownloadComplete={onDownloadComplete}
        />
      </NextIntlClientProvider>,
    );

    await waitFor(() => {
      expect(getOfficialDependencies).toHaveBeenCalled();
      expect(
        document.querySelector('[data-testid="install-profile-confirm"]'),
      ).toBeTruthy();
      expect(
        document.querySelector('[data-testid="install-profile-mysql"]'),
      ).toBeTruthy();
    });

    const statusCallsAfterSettle = getDownloadStatus.mock.calls.length;
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 50));
    });
    expect(onDownloadComplete).not.toHaveBeenCalled();
    expect(getDownloadStatus.mock.calls.length).toBe(statusCallsAfterSettle);
    expect(getClusters).toHaveBeenCalledTimes(1);
  });

  it('idle 60s without download: clusters list stays at open-once', async () => {
    vi.useFakeTimers({shouldAdvanceTime: true});
    const onDownloadComplete = vi.fn();
    renderManageDialog(onDownloadComplete);

    await waitFor(() => {
      expect(getClusters).toHaveBeenCalledTimes(1);
    });

    await act(async () => {
      await vi.advanceTimersByTimeAsync(60_000);
    });

    expect(getClusters).toHaveBeenCalledTimes(1);
    expect(listInstalledPlugins.mock.calls.length).toBeLessThanOrEqual(2);
    expect(onDownloadComplete).not.toHaveBeenCalled();
  });

  it('stops all dialog-owned requests within 15s after close', async () => {
    vi.useFakeTimers({shouldAdvanceTime: true});
    const onDownloadComplete = vi.fn();
    const view = renderManageDialog(onDownloadComplete);

    await waitFor(() => {
      expect(getClusters).toHaveBeenCalledTimes(1);
    });

    const clustersAtOpen = getClusters.mock.calls.length;
    const installedAtOpen = listInstalledPlugins.mock.calls.length;
    const statusAtOpen = getDownloadStatus.mock.calls.length;

    view.rerender(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <InstallPluginDialog
          open={false}
          onOpenChange={vi.fn()}
          plugin={samplePlugin}
          version='2.3.12'
          selectedProfileKeys={[]}
          onDownloadComplete={onDownloadComplete}
        />
      </NextIntlClientProvider>,
    );

    await act(async () => {
      await vi.advanceTimersByTimeAsync(15_000);
    });

    expect(getClusters.mock.calls.length).toBe(clustersAtOpen);
    expect(listInstalledPlugins.mock.calls.length).toBe(installedAtOpen);
    expect(getDownloadStatus.mock.calls.length).toBe(statusAtOpen);
  });

  it('notifies parent once when in-flight download reaches completed', async () => {
    getDownloadStatus
      .mockResolvedValueOnce({
        plugin_name: 'jdbc',
        version: '2.3.12',
        status: 'downloading',
        progress: 10,
      })
      .mockResolvedValue({
        plugin_name: 'jdbc',
        version: '2.3.12',
        status: 'completed',
        progress: 100,
      });
    listLocalPlugins.mockResolvedValue([]);

    const onDownloadComplete = vi.fn();
    renderManageDialog(onDownloadComplete);

    await waitFor(() => {
      expect(getDownloadStatus.mock.calls.length).toBeGreaterThanOrEqual(1);
    });

    await waitFor(
      () => {
        expect(onDownloadComplete).toHaveBeenCalledTimes(1);
      },
      {timeout: 2500},
    );

    const callsAfterComplete = getDownloadStatus.mock.calls.length;

    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 1200));
    });

    expect(getDownloadStatus.mock.calls.length).toBe(callsAfterComplete);
    expect(onDownloadComplete).toHaveBeenCalledTimes(1);
  });

  it('requires profile confirmation from loaded official profiles even when plugin omits requires_profile_selection', async () => {
    const pluginWithoutFlag: Plugin = {
      ...samplePlugin,
      requires_profile_selection: undefined,
    };
    const {findByText} = render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <InstallPluginDialog
          open={true}
          onOpenChange={vi.fn()}
          plugin={pluginWithoutFlag}
          version='2.3.12'
          selectedProfileKeys={[]}
          onDownloadComplete={vi.fn()}
        />
      </NextIntlClientProvider>,
    );

    expect(
      await findByText(zh.plugin.confirmProfilesBeforeInstall),
    ).toBeTruthy();
  });

  it('uses 88dvh, pins close footer outside scroll region, and renders EmptyState with retry when no clusters exist', async () => {
    renderManageDialog(vi.fn());

    const dialog = await screen.findByRole('dialog');
    expect(dialog.className).toContain('max-h-[88dvh]');
    const closeBtn = screen.getByRole('button', {name: zh.common.close});
    expect(closeBtn.closest('.overflow-y-auto')).toBeNull();
    expect(screen.getByText(zh.plugin.noClustersAvailable)).toBeTruthy();
    const retryBtn = screen.getByRole('button', {name: zh.common.retry});
    fireEvent.click(retryBtn);
    await waitFor(() => expect(getClusters).toHaveBeenCalledTimes(2));
  });

  it('wraps version-mismatch Install button in DisabledReasonTooltip with aria-disabled', async () => {
    getClusters.mockResolvedValue({
      clusters: [
        {
          id: 9,
          name: 'cluster-old',
          status: 'running',
          infra_type: 'bare_metal',
          version: '2.3.10',
          online_nodes: 1,
          health_status: 'healthy',
        },
      ],
    });
    renderManageDialog(vi.fn());

    const mismatchBtn = await screen.findByTestId('install-mismatch-9');
    expect(mismatchBtn).toHaveAttribute('aria-disabled', 'true');
    expect((mismatchBtn as HTMLButtonElement).disabled).toBe(false);
    await act(async () => {
      mismatchBtn.focus();
      fireEvent.focus(mismatchBtn);
    });
    const tip = await screen.findByRole('tooltip');
    expect(tip.textContent).toContain('2.3.10');
  });

  it('renders ClusterProductionHosts outside AlertDialogDescription and keeps restart error inline', async () => {
    getClusters.mockResolvedValue({
      clusters: [
        {
          id: 5,
          name: 'prod-cluster',
          status: 'running',
          infra_type: 'bare_metal',
          version: '2.3.12',
          online_nodes: 1,
          health_status: 'healthy',
          production_hosts: [{id: 11, name: 'prod-host-1'}],
        },
      ],
    });
    installPluginAndWait.mockResolvedValue(undefined);
    restartClusterSafe.mockResolvedValue({
      success: false,
      error: 'node unreachable',
    });

    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <InstallPluginDialog
          open
          onOpenChange={vi.fn()}
          plugin={samplePlugin}
          version='2.3.12'
          selectedProfileKeys={['mysql']}
          dependencies={[
            {
              group_id: 'com.mysql',
              artifact_id: 'mysql-connector-j',
              version: '8.0.33',
              target_dir: 'lib',
              source_type: 'maven',
            },
          ]}
        />
      </NextIntlClientProvider>,
    );

    const installBtn = await screen.findByRole('button', {
      name: zh.plugin.install,
    });
    await waitFor(() => expect(installBtn).not.toBeDisabled());
    fireEvent.click(installBtn);

    const alertDialog = await screen.findByRole('alertdialog');
    const prodAlert = alertDialog.querySelector('[role="alert"]');
    expect(prodAlert).toBeTruthy();
    expect(prodAlert?.closest('p')).toBeNull();

    fireEvent.click(
      screen.getByRole('button', {
        name: zh.plugin.restartClusterAfterInstallAction,
      }),
    );
    const restartErr = await screen.findByTestId('plugin-restart-error');
    expect(restartErr).toHaveTextContent('node unreachable');
  });

  it('requires prod confirm before installing onto a prod cluster and installs directly on dev', async () => {
    getClusters.mockResolvedValue({
      clusters: [
        {
          id: 5,
          name: 'orders-prod',
          environment: 'prod',
          status: 'running',
          infra_type: 'bare_metal',
          version: '2.3.12',
          online_nodes: 1,
          health_status: 'healthy',
        },
        {
          id: 6,
          name: 'orders-dev',
          environment: 'dev',
          status: 'running',
          infra_type: 'bare_metal',
          version: '2.3.12',
          online_nodes: 1,
          health_status: 'healthy',
        },
      ],
    });
    installPluginAndWait.mockResolvedValue(undefined);

    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <InstallPluginDialog
          open
          onOpenChange={vi.fn()}
          plugin={samplePlugin}
          version='2.3.12'
          selectedProfileKeys={['mysql']}
        />
      </NextIntlClientProvider>,
    );

    await screen.findByText('orders-prod');
    expect(screen.getByText(zh.workbenchStudio.production)).toBeInTheDocument();
    expect(screen.getByText(zh.workbenchStudio.developmentEnv)).toBeInTheDocument();

    const installBtns = await screen.findAllByRole('button', {
      name: zh.plugin.install,
    });
    await waitFor(() => expect(installBtns[0]).not.toBeDisabled());

    fireEvent.click(installBtns[0]);
    const confirmDialog = await screen.findByTestId(
      'plugin-install-prod-confirm-dialog',
    );
    expect(confirmDialog.textContent).toContain('orders-prod');
    expect(installPluginAndWait).not.toHaveBeenCalled();

    fireEvent.click(screen.getByTestId('plugin-install-prod-confirm-submit'));
    await waitFor(() => {
      expect(installPluginAndWait).toHaveBeenCalledWith(
        5,
        'jdbc',
        '2.3.12',
        undefined,
        ['mysql'],
      );
    });
    await waitFor(() => {
      expect(
        screen.queryByTestId('plugin-install-prod-confirm-dialog'),
      ).toBeNull();
    });

    fireEvent.click(installBtns[1]);
    await waitFor(() => {
      expect(installPluginAndWait).toHaveBeenCalledWith(
        6,
        'jdbc',
        '2.3.12',
        undefined,
        ['mysql'],
      );
    });
    expect(screen.queryByTestId('plugin-install-prod-confirm-dialog')).toBeNull();
  });
});
