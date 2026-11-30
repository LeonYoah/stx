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

import {render, screen, waitFor} from '@testing-library/react';
import {NextIntlClientProvider} from 'next-intl';
import {beforeEach, describe, expect, it, vi} from 'vitest';
import zh from '@/lib/i18n/locales/zh.json';
import type {
  BlockingIssue,
  PrecheckResult,
} from '@/lib/services/st-upgrade';
import {ClusterUpgradePrepare} from '../ClusterUpgradePrepare';

const mockPush = vi.hoisted(() => vi.fn());
let currentSession: unknown = null;

vi.mock('next/navigation', () => ({
  useRouter: () => ({push: mockPush}),
}));

vi.mock('@/lib/toast', () => ({
  toast: {error: vi.fn(), success: vi.fn(), warning: vi.fn()},
}));

vi.mock('@/lib/st-upgrade-session', () => ({
  loadStUpgradeSession: () => currentSession,
  patchStUpgradeSession: vi.fn(),
  clearStUpgradeSession: vi.fn(),
}));

vi.mock('@/components/common/java/JavaHomePicker', () => ({
  JavaHomePicker: () => <div data-testid='java-home-picker' />,
}));

vi.mock('@/lib/services', () => ({
  default: {
    cluster: {
      getClusterSafe: vi.fn().mockResolvedValue({
        success: true,
        data: {
          id: 1,
          name: 'cluster-a',
          version: '2.3.11',
          install_dir: '/opt/seatunnel-2.3.11',
        },
      }),
    },
    installer: {
      listPackages: vi.fn().mockResolvedValue({local_packages: []}),
    },
    stUpgrade: {
      runPrecheckSafe: vi.fn(),
    },
    config: {
      initClusterConfigsSafe: vi.fn(),
    },
  },
}));

function makeIssue(overrides: Partial<BlockingIssue>): BlockingIssue {
  return {
    category: 'config',
    code: 'config_missing',
    message: 'issue',
    blocking: true,
    ...overrides,
  };
}

function makePrecheck(overrides: Partial<PrecheckResult>): PrecheckResult {
  return {
    cluster_id: 1,
    target_version: '2.3.12',
    ready: true,
    issues: [],
    node_targets: [
      {
        cluster_node_id: 11,
        host_id: 101,
        host_name: 'host-a',
        host_ip: '10.0.0.1',
        role: 'master',
        arch: 'x86_64',
        source_version: '2.3.11',
        target_version: '2.3.12',
        source_install_dir: '/opt/seatunnel-2.3.11',
        target_install_dir: '/opt/seatunnel-2.3.12',
      },
    ],
    generated_at: '2026-01-01T00:00:00Z',
    ...overrides,
  };
}

function makeSession(precheck: PrecheckResult) {
  return {
    clusterId: 1,
    request: {
      cluster_id: 1,
      target_version: '2.3.12',
      target_install_dir: '/opt/seatunnel-2.3.12',
      node_java_homes: {'11': '/usr/lib/jvm/java-21'},
    },
    precheck,
    plan: undefined,
    task: undefined,
  };
}

function renderPrepare() {
  return render(
    <NextIntlClientProvider locale='zh' messages={zh}>
      <ClusterUpgradePrepare clusterId={1} />
    </NextIntlClientProvider>,
  );
}

describe('ClusterUpgradePrepare', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    currentSession = null;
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

  it('shows the non-blocking variants warning, keeps continue enabled', async () => {
    currentSession = makeSession(
      makePrecheck({
        issues: [
          makeIssue({
            code: 'config_node_variants',
            blocking: false,
            message: 'config differs across nodes',
            metadata: {
              config_type: 'jvm_worker_options',
              variant_count: '2',
              host_ids: '101,102',
              host_names: 'host-a,host-b',
              variants: 'default: host-a,host-b; variant-2: host-c',
            },
          }),
        ],
      }),
    );
    renderPrepare();

    const summary = await screen.findByTestId('upgrade-prepare-summary');
    expect(summary.textContent).toContain(
      `${zh.stUpgrade.issueCount}: 0`,
    );
    expect(summary.textContent).toContain(
      `${zh.stUpgrade.warningCount}: 1`,
    );

    const issues = screen.getByTestId('upgrade-prepare-issues');
    expect(issues.textContent).toContain(zh.stUpgrade.warningsTitle);
    expect(issues.textContent).toContain(zh.stUpgrade.issueLevelWarning);
    expect(issues.textContent).toContain('config_node_variants');
    expect(issues.textContent).toContain('default: host-a,host-b');
    expect(issues.textContent).toContain('variant-2: host-c');

    expect(
      screen.getByTestId('upgrade-prepare-go-configs'),
    ).toBeInTheDocument();

    const continueButton = screen.getByTestId('upgrade-prepare-continue');
    expect(continueButton).not.toHaveAttribute('aria-disabled');
    continueButton.click();
    expect(mockPush).toHaveBeenCalledWith('/clusters/1/upgrade/config');
  });

  it('blocks continuing on a non-resolvable blocking config issue', async () => {
    currentSession = makeSession(
      makePrecheck({
        ready: false,
        issues: [
          makeIssue({
            code: 'package_config_missing',
            blocking: true,
            message: 'package config missing',
          }),
        ],
      }),
    );
    renderPrepare();

    const summary = await screen.findByTestId('upgrade-prepare-summary');
    expect(summary.textContent).toContain(
      `${zh.stUpgrade.issueCount}: 1`,
    );
    expect(summary.textContent).not.toContain(
      `${zh.stUpgrade.warningCount}:`,
    );

    const issues = screen.getByTestId('upgrade-prepare-issues');
    expect(issues.textContent).toContain(zh.stUpgrade.issueLevelBlocking);
    expect(issues.textContent).toContain('package_config_missing');
    expect(
      screen.getByTestId('upgrade-prepare-go-configs'),
    ).toBeInTheDocument();

    const continueButton = screen.getByTestId('upgrade-prepare-continue');
    await waitFor(() =>
      expect(continueButton).toHaveAttribute('aria-disabled', 'true'),
    );
    continueButton.click();
    expect(mockPush).not.toHaveBeenCalledWith(
      '/clusters/1/upgrade/config',
    );
  });
});
