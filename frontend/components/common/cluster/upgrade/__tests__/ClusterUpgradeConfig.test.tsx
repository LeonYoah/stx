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
import {toast} from '@/lib/toast';
import type {
  ConfigMergeFile,
  ConfigMergePlan,
} from '@/lib/services/st-upgrade';
import {ClusterUpgradeConfig} from '../ClusterUpgradeConfig';

const mockPush = vi.hoisted(() => vi.fn());
const patchSession = vi.hoisted(() => vi.fn());
let currentSession: unknown = null;

vi.mock('next/navigation', () => ({
  useRouter: () => ({push: mockPush}),
}));

vi.mock('@/lib/toast', () => ({
  toast: {error: vi.fn(), success: vi.fn(), warning: vi.fn()},
}));

vi.mock('@/lib/st-upgrade-session', () => ({
  loadStUpgradeSession: () => currentSession,
  patchStUpgradeSession: patchSession,
}));

vi.mock('@/lib/services', () => ({
  default: {
    stUpgrade: {
      createPlanSafe: vi.fn(),
    },
  },
}));

function makeVariantFile(overrides: Partial<ConfigMergeFile>): ConfigMergeFile {
  return {
    config_type: 'jvm_worker_options',
    target_path: 'config/jvm_worker_options',
    base_content: '',
    local_content: '-Xms1g\n-Xmx16g',
    target_content: '-Xms1g\n-Xmx32g',
    merged_content: '',
    conflict_count: 0,
    resolved: false,
    conflicts: [],
    ...overrides,
  };
}

function makeVariantPlan(): ConfigMergePlan {
  return {
    ready: false,
    has_conflicts: true,
    conflict_count: 2,
    generated_at: '2026-01-01T00:00:00Z',
    files: [
      makeVariantFile({
        variant_key: 'default',
        host_ids: [101, 102],
        host_names: ['host-a', 'host-b'],
        is_default: true,
      }),
      makeVariantFile({
        variant_key: 'variant-2',
        host_ids: [103],
        host_names: ['host-c'],
        local_content: '-Xms1g\n-Xmx8g',
      }),
      makeVariantFile({
        config_type: 'seatunnel.yaml',
        target_path: 'config/seatunnel.yaml',
        local_content: 'a: 1',
        target_content: 'a: 1',
      }),
    ],
  };
}

function makeSession(plan: ConfigMergePlan) {
  return {
    clusterId: 1,
    request: {
      cluster_id: 1,
      target_version: '2.3.12',
      target_install_dir: '/opt/seatunnel-2.3.12',
      connector_names: [],
      node_java_homes: {},
    },
    precheck: {
      cluster_id: 1,
      target_version: '2.3.12',
      ready: true,
      issues: [],
      node_targets: [],
      config_merge_plan: plan,
      generated_at: '2026-01-01T00:00:00Z',
    },
    plan: undefined,
    task: undefined,
  };
}

function renderConfig() {
  return render(
    <NextIntlClientProvider locale='zh' messages={zh}>
      <ClusterUpgradeConfig clusterId={1} />
    </NextIntlClientProvider>,
  );
}

function lastPatchedFiles(): ConfigMergeFile[] {
  const calls = patchSession.mock.calls;
  expect(calls.length).toBeGreaterThan(0);
  return calls[calls.length - 1][1].precheck.config_merge_plan.files;
}

describe('ClusterUpgradeConfig variants', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    patchSession.mockClear();
    currentSession = makeSession(makeVariantPlan());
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

  it('renders one file tab with a variant badge and edits variants independently', async () => {
    renderConfig();

    const variantBar = await screen.findByTestId('upgrade-config-variant-bar');
    expect(variantBar).toBeInTheDocument();

    const tabs = screen.getAllByRole('tab');
    expect(tabs).toHaveLength(2);
    expect(tabs[0].textContent).toContain('jvm_worker_options');
    expect(tabs[0].textContent).toContain('2 个变体');
    expect(tabs[1].textContent).toContain('seatunnel.yaml');

    expect(
      screen.getByTestId('upgrade-config-variant-default'),
    ).toHaveAttribute('aria-pressed', 'true');
    expect(
      screen.getByTestId('upgrade-config-variant-variant-2'),
    ).toBeInTheDocument();
    expect(variantBar.textContent).toContain('host-a');
    expect(variantBar.textContent).toContain('host-b');

    fireEvent.click(screen.getByText(zh.stUpgrade.applyOldFile));
    expect(toast.success).toHaveBeenCalledWith(
      zh.stUpgrade.fileAppliedFromOld,
    );

    await waitFor(() => {
      const files = lastPatchedFiles();
      const defaultFile = files.find(
        (file) => file.variant_key === 'default',
      );
      const variant2 = files.find(
        (file) => file.variant_key === 'variant-2',
      );
      expect(defaultFile?.merged_content).toBe('-Xms1g\n-Xmx16g');
      expect(variant2?.merged_content).toBe('-Xms1g');
      expect(variant2?.conflict_count).toBe(1);
    });

    fireEvent.click(screen.getByTestId('upgrade-config-variant-variant-2'));
    await waitFor(() => {
      expect(
        screen.getByTestId('upgrade-config-variant-variant-2'),
      ).toHaveAttribute('aria-pressed', 'true');
    });
    expect(
      screen.getByTestId('upgrade-config-variant-bar').textContent,
    ).toContain('host-c');
  });

  it('unifies variants into a single cluster-wide file via confirm dialog', async () => {
    renderConfig();

    fireEvent.click(
      await screen.findByTestId('upgrade-config-unify-variants'),
    );

    const confirm = await screen.findByTestId('upgrade-config-unify-confirm');
    expect(
      screen.getByText('将 jvm_worker_options 统一为单份配置？'),
    ).toBeInTheDocument();
    fireEvent.click(confirm);

    await waitFor(() => {
      expect(
        screen.queryByTestId('upgrade-config-variant-bar'),
      ).not.toBeInTheDocument();
    });

    const files = lastPatchedFiles();
    const jvmFiles = files.filter(
      (file) => file.config_type === 'jvm_worker_options',
    );
    expect(jvmFiles).toHaveLength(1);
    expect(jvmFiles[0].variant_key).toBeUndefined();
    expect(jvmFiles[0].host_ids).toBeUndefined();
    expect(jvmFiles[0].host_names).toBeUndefined();
    expect(toast.success).toHaveBeenCalledWith(
      '已将 jvm_worker_options 统一为单份配置',
    );
  });
});
