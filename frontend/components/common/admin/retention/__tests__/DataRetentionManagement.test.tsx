/**
 * Licensed to the Apache Software Foundation (ASF) under one or more
 * contributor license agreements.  See the NOTICE file distributed with
 * this work for additional information regarding copyright ownership.
 * The ASF licenses this file to You under the Apache License, Version 2.0
 * (the "License"); you may not use this file except in compliance with
 * the License.  You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

import {fireEvent, render, screen, waitFor, within} from '@testing-library/react';
import {NextIntlClientProvider} from 'next-intl';
import {beforeEach, describe, expect, it, vi} from 'vitest';
import zh from '@/lib/i18n/locales/zh.json';
import type {RetentionSettings} from '@/lib/services/admin/retention.service';
import type {DiagnosticsInspectionCleanupSettings} from '@/lib/services/diagnostics/types';
import type {SyncJobCleanupSettings} from '@/lib/services/sync';
import {DataRetentionManagement} from '../DataRetentionManagement';

const getSettingsSafe = vi.fn();
const updateSettingsSafe = vi.fn();
const getJobCleanupSettings = vi.fn();
const updateJobCleanupSettings = vi.fn();
const getInspectionCleanupSettingsSafe = vi.fn();
const updateInspectionCleanupSettingsSafe = vi.fn();

vi.mock('next/navigation', () => ({
  useRouter: () => ({push: vi.fn(), replace: vi.fn()}),
  usePathname: () => '/admin/users',
  useSearchParams: () => new URLSearchParams('tab=retention'),
}));

vi.mock('@/hooks/use-auth', () => ({
  useAuth: () => ({user: {id: 1, username: 'admin', is_admin: true}}),
}));

vi.mock('@/lib/toast', () => ({
  toast: {success: vi.fn(), error: vi.fn()},
}));

vi.mock('@/lib/services', () => ({
  default: {
    adminRetention: {
      getSettingsSafe: (...args: unknown[]) => getSettingsSafe(...args),
      updateSettingsSafe: (...args: unknown[]) => updateSettingsSafe(...args),
    },
    sync: {
      getJobCleanupSettings: (...args: unknown[]) =>
        getJobCleanupSettings(...args),
      updateJobCleanupSettings: (...args: unknown[]) =>
        updateJobCleanupSettings(...args),
    },
    diagnostics: {
      getInspectionCleanupSettingsSafe: (...args: unknown[]) =>
        getInspectionCleanupSettingsSafe(...args),
      updateInspectionCleanupSettingsSafe: (...args: unknown[]) =>
        updateInspectionCleanupSettingsSafe(...args),
    },
  },
}));

function makeDefaultRetentionSettings(): RetentionSettings {
  return {
    default_days: 90,
    domains: [
      {
        key: 'audit_logs',
        mode: 'inherit',
        days: 0,
        effective_days: 90,
        last_deleted: 0,
      },
      {
        key: 'command_logs',
        mode: 'inherit',
        days: 0,
        effective_days: 90,
        last_deleted: 0,
      },
      {
        key: 'alert_history',
        mode: 'inherit',
        days: 0,
        effective_days: 90,
        last_deleted: 0,
      },
      {
        key: 'notification_deliveries',
        mode: 'inherit',
        days: 0,
        effective_days: 90,
        last_deleted: 0,
      },
      {
        key: 'error_diagnostics',
        mode: 'inherit',
        days: 0,
        effective_days: 90,
        last_deleted: 0,
      },
      {
        key: 'process_events',
        mode: 'inherit',
        days: 0,
        effective_days: 90,
        last_deleted: 0,
      },
    ],
  };
}

function makeDefaultJobSettings(): SyncJobCleanupSettings {
  return {
    enabled: false,
    retention_days: 30,
    success_retention_days: null,
    canceled_retention_days: null,
    failed_retention_days: null,
    preview_retention_days: 1,
    max_instances_per_task: 0,
    min_keep_per_task: 10,
    follow_default_days: false,
    default_days: 90,
    last_run_at: undefined,
    last_run_deleted: 0,
  };
}

function makeDefaultInspectionSettings(): DiagnosticsInspectionCleanupSettings {
  return {
    retention_days: 90,
    max_reports: 0,
    follow_default_days: true,
    default_days: 90,
  };
}

function renderPage() {
  return render(
    <NextIntlClientProvider locale='zh' messages={zh}>
      <DataRetentionManagement />
    </NextIntlClientProvider>,
  );
}

describe('DataRetentionManagement', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    Object.defineProperty(window, 'matchMedia', {
      writable: true,
      value: vi.fn().mockImplementation((query: string) => ({
        matches: false,
        media: query,
        onchange: null,
        addListener: vi.fn(),
        removeListener: vi.fn(),
        addEventListener: vi.fn(),
        removeEventListener: vi.fn(),
        dispatchEvent: vi.fn(),
      })),
    });
    getSettingsSafe.mockResolvedValue({
      success: true,
      data: makeDefaultRetentionSettings(),
    });
    getJobCleanupSettings.mockResolvedValue(makeDefaultJobSettings());
    getInspectionCleanupSettingsSafe.mockResolvedValue({
      success: true,
      data: makeDefaultInspectionSettings(),
    });
    updateSettingsSafe.mockImplementation(
      async (payload: {
        default_days?: number;
        domains?: Array<{key: string; mode: string; days: number}>;
      }) => {
        const base = makeDefaultRetentionSettings();
        if (typeof payload.default_days === 'number') {
          base.default_days = payload.default_days;
        }
        for (const item of payload.domains ?? []) {
          const target = base.domains.find((entry) => entry.key === item.key);
          if (target) {
            target.mode = item.mode as RetentionSettings['domains'][number]['mode'];
            target.days = item.days;
            target.effective_days =
              item.mode === 'custom'
                ? item.days
                : item.mode === 'never'
                  ? 0
                  : base.default_days;
          }
        }
        return {success: true, data: base};
      },
    );
    updateInspectionCleanupSettingsSafe.mockResolvedValue({
      success: true,
      data: makeDefaultInspectionSettings(),
    });
    updateJobCleanupSettings.mockResolvedValue(makeDefaultJobSettings());
  });

  it('renders 4 converged product groups with 90-day defaults and jobs disabled', async () => {
    renderPage();
    const auditRow = await screen.findByTestId('retention-row-audit');
    const monitoringRow = screen.getByTestId('retention-row-monitoring');
    const diagnosticsRow = screen.getByTestId('retention-row-diagnostics');
    const jobsRow = screen.getByTestId('retention-row-jobs');

    expect(within(auditRow).getByText('保留 90 天')).toBeInTheDocument();
    expect(within(monitoringRow).getByText('保留 90 天')).toBeInTheDocument();
    expect(within(diagnosticsRow).getByText('保留 90 天')).toBeInTheDocument();
    expect(within(jobsRow).getAllByText('不清理').length).toBeGreaterThan(0);

    expect(screen.queryByTestId('retention-row-audit_logs')).toBeNull();
    expect(screen.queryByTestId('retention-row-command_logs')).toBeNull();
    expect(screen.queryByTestId('retention-row-process_events')).toBeNull();
    expect(
      screen.queryByTestId('retention-row-notification_deliveries'),
    ).toBeNull();
  });

  it('updates all underlying domains and inspection cleanup when saving converged groups', async () => {
    renderPage();
    const auditRow = await screen.findByTestId('retention-row-audit');
    const diagnosticsRow = screen.getByTestId('retention-row-diagnostics');

    fireEvent.click(within(auditRow).getByRole('button', {name: '不清理'}));
    fireEvent.click(within(diagnosticsRow).getByRole('button', {name: '不清理'}));
    fireEvent.click(screen.getByTestId('data-retention-save'));

    await waitFor(() => {
      expect(updateSettingsSafe).toHaveBeenCalledWith({
        domains: [
          {key: 'audit_logs', mode: 'never', days: 0},
          {key: 'command_logs', mode: 'never', days: 0},
          {key: 'error_diagnostics', mode: 'never', days: 0},
        ],
      });
    });
    expect(updateInspectionCleanupSettingsSafe).toHaveBeenCalledWith({
      retention_days: 0,
      max_reports: 0,
      follow_default_days: false,
    });
  });

  it('surfaces split sub-item rules without clobbering and allows unifying them', async () => {
    const splitSettings = makeDefaultRetentionSettings();
    splitSettings.domains[0] = {
      key: 'audit_logs',
      mode: 'custom',
      days: 180,
      effective_days: 180,
      last_deleted: 0,
    };
    splitSettings.domains[1] = {
      key: 'command_logs',
      mode: 'custom',
      days: 30,
      effective_days: 30,
      last_deleted: 0,
    };
    getSettingsSafe.mockResolvedValue({success: true, data: splitSettings});

    renderPage();
    const auditRow = await screen.findByTestId('retention-row-audit');
    expect(within(auditRow).getByText('已分项设置')).toBeInTheDocument();
    expect(
      within(auditRow).getByText('审计日志：保留 180 天 · 命令输出：保留 30 天'),
    ).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('retention-unify-audit'));
    fireEvent.click(screen.getByTestId('data-retention-save'));

    await waitFor(() => {
      expect(updateSettingsSafe).toHaveBeenCalledWith({
        domains: [{key: 'command_logs', mode: 'custom', days: 180}],
      });
    });
  });

  it('lets administrators tune sub-items separately inside the group advanced dialog', async () => {
    renderPage();
    await screen.findByTestId('retention-row-audit');
    fireEvent.click(screen.getByTestId('retention-advanced-audit'));

    const commandItem = await screen.findByTestId(
      'retention-advanced-item-command_logs',
    );
    expect(
      screen.getByTestId('retention-advanced-item-audit_logs'),
    ).toBeInTheDocument();
    fireEvent.click(within(commandItem).getByRole('button', {name: '不清理'}));
    fireEvent.click(screen.getByTestId('retention-group-advanced-save'));

    await waitFor(() => {
      expect(updateSettingsSafe).toHaveBeenCalledWith({
        domains: [{key: 'command_logs', mode: 'never', days: 0}],
      });
    });
  });

  it('saves both error diagnostics and inspection cap inside the diagnostics advanced dialog', async () => {
    renderPage();
    await screen.findByTestId('retention-row-diagnostics');
    fireEvent.click(screen.getByTestId('retention-advanced-diagnostics'));

    const inspectionItem = await screen.findByTestId(
      'retention-advanced-item-inspections',
    );
    expect(
      screen.getByTestId('retention-advanced-item-error_diagnostics'),
    ).toBeInTheDocument();

    const maxReportsInput = within(inspectionItem).getByRole('spinbutton');
    fireEvent.change(maxReportsInput, {target: {value: '50'}});
    fireEvent.blur(maxReportsInput);
    fireEvent.click(screen.getByTestId('retention-group-advanced-save'));

    await waitFor(() => {
      expect(updateInspectionCleanupSettingsSafe).toHaveBeenCalledWith({
        retention_days: 90,
        max_reports: 50,
        follow_default_days: true,
      });
    });
    expect(updateSettingsSafe).not.toHaveBeenCalled();
  });

  it('uses full width on skeleton and content without max-w-4xl and avoids truncating long last-run status', async () => {
    let resolveSettings!: (value: {success: true; data: RetentionSettings}) => void;
    getSettingsSafe.mockReturnValue(
      new Promise((resolve) => {
        resolveSettings = resolve;
      }),
    );

    renderPage();
    const skeleton = screen.getByTestId('data-retention-skeleton');
    expect(skeleton.className).toContain('w-full');
    expect(skeleton.className).not.toContain('max-w-4xl');
    expect(skeleton.className).not.toContain('mx-auto');

    const withRun = makeDefaultRetentionSettings();
    withRun.domains[0] = {
      ...withRun.domains[0],
      last_run_at: '2026-12-26T15:09:00Z',
      last_deleted: 12345,
    };
    resolveSettings({success: true, data: withRun});

    const content = await screen.findByTestId('data-retention-content');
    expect(content.className).toContain('w-full');
    expect(content.className).not.toContain('max-w-4xl');
    expect(content.className).not.toContain('mx-auto');

    const auditRow = screen.getByTestId('retention-row-audit');
    expect(auditRow.className).not.toContain('13.5rem');
    const lastRunEl = screen.getByTestId('retention-last-run-audit');
    expect(lastRunEl.className).not.toContain('truncate');
    expect(lastRunEl.textContent).toContain('删除 12345 条');
  });
});
