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

import {fireEvent, render, screen, waitFor, within} from '@testing-library/react';
import {NextIntlClientProvider} from 'next-intl';
import {beforeEach, describe, expect, it, vi} from 'vitest';
import zh from '@/lib/i18n/locales/zh.json';
import type {
  DiagnosticsClusterOption,
  DiagnosticsInspectionReport,
  DiagnosticsResourceDefinition,
} from '@/lib/services/diagnostics';
import {DiagnosticsEnvClusterFilter} from '../DiagnosticsClusterFilter';
import {DiagnosticsWorkspace} from '../DiagnosticsWorkspace';
import {
  clusterMatchesEnvironment,
  formatStwRiskResourceLabels,
  hasStwRisk,
  isPolicyAdminLocked,
  isPolicyScopeAdminLocked,
  parseEnvironmentFilter,
} from '../diagnostics-env-utils';
import {InspectionReportDetail} from '../inspections/InspectionReportDetail';
import {StartInspectionDialog} from '../inspections/StartInspectionDialog';
import {PolicyFormBody} from '../policies/PolicyFormBody';

const mockUseAuth = vi.hoisted(() => vi.fn());
const mockReplace = vi.hoisted(() => vi.fn());
const mockSearchParams = vi.hoisted(() => ({value: new URLSearchParams()}));

const getWorkspaceBootstrapSafe = vi.hoisted(() => vi.fn());
const getErrorGroupsSafe = vi.hoisted(() => vi.fn());
const getInspectionReportsSafe = vi.hoisted(() => vi.fn());
const listAutoPoliciesSafe = vi.hoisted(() => vi.fn());
const listResourcesSafe = vi.hoisted(() => vi.fn());
const startInspectionSafe = vi.hoisted(() => vi.fn());
const createTaskSafe = vi.hoisted(() => vi.fn());
const createAutoPolicySafe = vi.hoisted(() => vi.fn());
const getTaskSafe = vi.hoisted(() => vi.fn());

vi.mock('next/navigation', () => ({
  useRouter: () => ({replace: mockReplace}),
  usePathname: () => '/diagnostics',
  useSearchParams: () => mockSearchParams.value,
}));

vi.mock('@/hooks/use-auth', () => ({
  useAuth: () => mockUseAuth(),
}));

vi.mock('@/lib/i18n', () => ({useLocale: () => ({locale: 'zh-CN'})}));

vi.mock('@/lib/services', () => ({
  default: {
    diagnostics: {
      getWorkspaceBootstrapSafe,
      getErrorGroupsSafe,
      getInspectionReportsSafe,
      listAutoPoliciesSafe,
      listResourcesSafe,
      startInspectionSafe,
      createTaskSafe,
      createAutoPolicySafe,
      getTaskSafe,
      getTaskHTMLUrl: (id: number) => `/tasks/${id}/html`,
      getTaskBundleUrl: (id: number) => `/tasks/${id}/bundle`,
    },
    troubleshooting: {
      findMatchingMemories: () => [],
    },
    monitoring: {
      getAlertRuleCatalogSafe: async () => ({success: true, data: []}),
    },
  },
}));

const clusterOptions: DiagnosticsClusterOption[] = [
  {cluster_id: 1, cluster_name: 'prod-main', environment: 'prod'},
  {cluster_id: 2, cluster_name: 'dev-sandbox', environment: 'dev'},
  {cluster_id: 3, cluster_name: 'test-qa', environment: 'test'},
];

const resourceDefs: DiagnosticsResourceDefinition[] = [
  {
    code: 'config_snapshot',
    title: '配置快照',
    description: '只读配置',
    step_code: 'COLLECT_CONFIG_SNAPSHOT',
    risk: 'R0',
    impact: 'low',
    timeout_seconds: 30,
    execution_location: 'control_plane',
    result_type: 'file',
    bundle_allowed: true,
    admin_only: false,
    default_selected: false,
  },
  {
    code: 'thread_dump',
    title: '线程转储',
    description: '采集线程栈',
    step_code: 'COLLECT_THREAD_DUMP',
    risk: 'R1',
    impact: 'brief pause',
    timeout_seconds: 60,
    execution_location: 'agent',
    result_type: 'file',
    bundle_allowed: true,
    admin_only: false,
    default_selected: false,
  },
  {
    code: 'jvm_dump',
    title: 'JVM 转储',
    description: '采集堆转储',
    step_code: 'COLLECT_JVM_DUMP',
    risk: 'R3',
    impact: 'high',
    timeout_seconds: 120,
    execution_location: 'agent',
    result_type: 'file',
    bundle_allowed: true,
    admin_only: true,
    default_selected: false,
  },
];

describe('Diagnostics environment utilities', () => {
  it('parses environment filter values and matches clusters', () => {
    expect(parseEnvironmentFilter('prod')).toBe('prod');
    expect(parseEnvironmentFilter('DEV')).toBe('dev');
    expect(parseEnvironmentFilter('unset')).toBe('all');
    expect(parseEnvironmentFilter('invalid')).toBe('all');
    expect(clusterMatchesEnvironment({environment: 'prod'}, 'prod')).toBe(true);
    expect(clusterMatchesEnvironment({environment: 'dev'}, 'prod')).toBe(false);
    expect(clusterMatchesEnvironment({environment: ''}, 'unset')).toBe(true);
  });

  it('computes Scheme A admin locks and STW risk detection', () => {
    expect(
      isPolicyAdminLocked({cluster_id: 0, environment: ''}, clusterOptions),
    ).toBe(true);
    expect(
      isPolicyAdminLocked({cluster_id: 0, environment: 'prod'}, clusterOptions),
    ).toBe(true);
    expect(
      isPolicyAdminLocked({cluster_id: 0, environment: 'dev'}, clusterOptions),
    ).toBe(false);
    expect(
      isPolicyAdminLocked({cluster_id: 1}, clusterOptions),
    ).toBe(true);
    expect(
      isPolicyAdminLocked({cluster_id: 2}, clusterOptions),
    ).toBe(false);

    expect(
      isPolicyScopeAdminLocked('all', '', 0, clusterOptions),
    ).toBe(true);
    expect(
      isPolicyScopeAdminLocked('env', 'test', 0, clusterOptions),
    ).toBe(false);
    expect(
      isPolicyScopeAdminLocked('env', 'prod', 0, clusterOptions),
    ).toBe(true);

    expect(hasStwRisk(['config_snapshot'])).toBe(false);
    expect(hasStwRisk(['thread_dump'])).toBe(true);
    expect(hasStwRisk(['jvm_dump'])).toBe(true);
    expect(hasStwRisk(['config_snapshot'], {withThreadDump: true})).toBe(true);
    expect(
      formatStwRiskResourceLabels(['thread_dump', 'jvm_dump'], {
        thread_dump: zh.diagnosticsCenter.tasks.includeThreadDump,
        jvm_dump: zh.diagnosticsCenter.tasks.includeJVMDump,
      }),
    ).toBe(
      `${zh.diagnosticsCenter.tasks.includeThreadDump}, ${zh.diagnosticsCenter.tasks.includeJVMDump}`,
    );
  });
});

describe('Diagnostics environment UI', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockUseAuth.mockReturnValue({user: {is_admin: true}});
    mockSearchParams.value = new URLSearchParams();
    Object.defineProperty(window, 'matchMedia', {
      writable: true,
      value: vi.fn().mockImplementation(() => ({
        matches: false,
        addEventListener: vi.fn(),
        removeEventListener: vi.fn(),
      })),
    });
    getWorkspaceBootstrapSafe.mockResolvedValue({
      success: true,
      data: {
        generated_at: '2026-12-26T09:00:00Z',
        default_tab: 'errors',
        tabs: [],
        cluster_options: clusterOptions,
        boundaries: [],
      },
    });
    getErrorGroupsSafe.mockResolvedValue({
      success: true,
      data: {items: [], total: 0, page: 1, page_size: 20},
    });
    getInspectionReportsSafe.mockResolvedValue({
      success: true,
      data: {items: [], total: 0, page: 1, page_size: 10},
    });
    listAutoPoliciesSafe.mockResolvedValue({
      success: true,
      data: {items: [], total: 0, page: 1, page_size: 100},
    });
    listResourcesSafe.mockResolvedValue({
      success: true,
      data: resourceDefs,
    });
    startInspectionSafe.mockResolvedValue({
      success: true,
      data: {
        report: {id: 88, cluster_id: 1, status: 'pending'},
        findings: [],
      },
    });
    createTaskSafe.mockResolvedValue({
      success: true,
      data: {id: 99, cluster_id: 1, status: 'pending'},
    });
    createAutoPolicySafe.mockResolvedValue({
      success: true,
      data: {id: 101},
    });
  });

  it('propagates ?environment= to bootstrap and clears stale mismatched cluster_id', async () => {
    mockSearchParams.value = new URLSearchParams(
      'tab=errors&environment=prod&cluster_id=2',
    );
    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <DiagnosticsWorkspace />
      </NextIntlClientProvider>,
    );

    await waitFor(() =>
      expect(getWorkspaceBootstrapSafe).toHaveBeenCalledWith(
        expect.objectContaining({
          environment: 'prod',
          cluster_id: 2,
        }),
      ),
    );
    await waitFor(() =>
      expect(getErrorGroupsSafe).toHaveBeenCalledWith(
        expect.objectContaining({
          environment: 'prod',
        }),
      ),
    );
    await waitFor(() =>
      expect(mockReplace).toHaveBeenCalledWith(
        expect.stringMatching(/environment=prod/),
      ),
    );
    const lastUrl = mockReplace.mock.calls.at(-1)?.[0] as string;
    expect(lastUrl).not.toContain('cluster_id=');
  });

  it('renders EnvironmentFilterSelect with min-w-[172px] and EnvironmentBadge for selected cluster', () => {
    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <DiagnosticsEnvClusterFilter
          environment='prod'
          onEnvironmentChange={vi.fn()}
          clusterId={1}
          clusterOptions={clusterOptions}
          onClusterChange={vi.fn()}
        />
      </NextIntlClientProvider>,
    );

    const envSelect = screen.getByTestId('diagnostics-env-filter');
    expect(envSelect.className).toContain('min-w-[172px]');
    expect(screen.getAllByText('生产').length).toBeGreaterThanOrEqual(1);
  });

  it('requires STW ConfirmDialog with acknowledgement for thread_dump on prod only', async () => {
    const onStarted = vi.fn();
    const {rerender} = render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <StartInspectionDialog
          clusterId={1}
          clusterOption={clusterOptions[0]}
          open
          onOpenChange={vi.fn()}
          onStarted={onStarted}
        />
      </NextIntlClientProvider>,
    );

    const readOnlyBox = await screen.findByRole('checkbox', {name: '配置快照'});
    fireEvent.click(readOnlyBox);
    expect(
      screen.queryByTestId('inspection-prod-stw-warning'),
    ).not.toBeInTheDocument();

    const threadDumpBox = screen.getByRole('checkbox', {name: '线程转储'});
    fireEvent.click(threadDumpBox);
    const warning = screen.getByTestId('inspection-prod-stw-warning');
    expect(warning).toBeInTheDocument();
    expect(warning).toHaveTextContent(
      zh.diagnosticsCenter.tasks.includeThreadDump,
    );
    expect(warning).not.toHaveTextContent('thread_dump');
    expect(warning).not.toHaveTextContent('jvm_dump');

    fireEvent.click(screen.getByTestId('inspection-start-submit'));
    const confirmDialog = await screen.findByTestId('prod-stw-confirm-dialog');
    expect(confirmDialog).toBeInTheDocument();
    expect(confirmDialog).toHaveTextContent(
      zh.diagnosticsCenter.tasks.includeThreadDump,
    );
    expect(confirmDialog).not.toHaveTextContent('thread_dump');
    expect(confirmDialog).not.toHaveTextContent('jvm_dump');
    const confirmBtn = screen.getByTestId('prod-stw-confirm-action');
    expect(confirmBtn).toBeDisabled();
    expect(startInspectionSafe).not.toHaveBeenCalled();

    fireEvent.click(screen.getByTestId('prod-stw-ack-checkbox'));
    expect(confirmBtn).not.toBeDisabled();
    fireEvent.click(confirmBtn);
    await waitFor(() => expect(startInspectionSafe).toHaveBeenCalledTimes(1));

    startInspectionSafe.mockClear();
    rerender(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <StartInspectionDialog
          clusterId={2}
          clusterOption={clusterOptions[1]}
          open
          onOpenChange={vi.fn()}
          onStarted={onStarted}
        />
      </NextIntlClientProvider>,
    );
    const devThreadDump = await screen.findByRole('checkbox', {
      name: '线程转储',
    });
    fireEvent.click(devThreadDump);
    fireEvent.click(screen.getByTestId('inspection-start-submit'));
    await waitFor(() => expect(startInspectionSafe).toHaveBeenCalledTimes(1));
    expect(
      screen.queryByTestId('prod-stw-confirm-dialog'),
    ).not.toBeInTheDocument();
  });

  it('gates prod diagnostic bundle creation with STW ConfirmDialog when dump is enabled', async () => {
    const report: DiagnosticsInspectionReport = {
      id: 77,
      cluster_id: 1,
      cluster_name: 'prod-main',
      cluster_environment: 'prod',
      status: 'completed',
      trigger_source: 'manual',
      lookback_minutes: 30,
      error_threshold: 1,
      requested_by_user_id: 1,
      requested_by: 'admin',
      summary: 'found issue',
      error_message: '',
      finding_total: 1,
      critical_count: 1,
      warning_count: 0,
      info_count: 0,
      finished_at: '2026-12-26T09:00:00Z',
      created_at: '2026-12-26T08:30:00Z',
      updated_at: '2026-12-26T09:00:00Z',
    };

    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <InspectionReportDetail
          report={report}
          findings={[
            {
              id: 1,
              report_id: 77,
              cluster_id: 1,
              severity: 'critical',
              category: 'alert',
              check_code: 'ALERT_FIRING',
              check_name: '告警触发',
              summary: 'node alert',
              evidence_summary: '',
              recommendation: '',
              related_node_id: 0,
              related_host_id: 0,
              related_error_group_id: 0,
              related_alert_id: '',
              created_at: '2026-12-26T09:00:00Z',
              updated_at: '2026-12-26T09:00:00Z',
            },
          ]}
          bundleTask={null}
          loading={false}
          clusterOptions={clusterOptions}
          onBundleTaskChange={vi.fn()}
        />
      </NextIntlClientProvider>,
    );

    expect(within(screen.getByTestId('inspection-report-detail')).getByText('生产')).toBeVisible();
    fireEvent.click(
      screen.getByRole('button', {
        name: zh.diagnosticsCenter.inspections.followUp.generateBundle,
      }),
    );
    const threadSwitch = await screen.findByRole('switch', {
      name: zh.diagnosticsCenter.inspections.detailPage.includeThreadDump,
    });
    fireEvent.click(threadSwitch);
    fireEvent.click(
      screen.getByRole('button', {
        name: zh.diagnosticsCenter.inspections.detailPage.confirmCreate,
      }),
    );

    const bundleConfirm = await screen.findByTestId(
      'bundle-prod-stw-confirm-dialog',
    );
    expect(bundleConfirm).toBeInTheDocument();
    expect(bundleConfirm).toHaveTextContent(
      zh.diagnosticsCenter.tasks.includeThreadDump,
    );
    expect(bundleConfirm).not.toHaveTextContent('thread_dump');
    expect(bundleConfirm).not.toHaveTextContent('jvm_dump');
    expect(createTaskSafe).not.toHaveBeenCalled();
    fireEvent.click(screen.getByTestId('bundle-prod-stw-ack-checkbox'));
    fireEvent.click(screen.getByTestId('bundle-prod-stw-confirm-action'));
    await waitFor(() => expect(createTaskSafe).toHaveBeenCalledTimes(1));
  });

  it('enforces mutually-exclusive 3-way policy scope and Scheme A locks on create', async () => {
    const onSaved = vi.fn();
    mockUseAuth.mockReturnValue({user: {is_admin: false}});

    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <PolicyFormBody
          policy={null}
          templates={[]}
          ruleCatalog={[]}
          clusterOptions={clusterOptions}
          defaultClusterId={0}
          onSaved={onSaved}
          onCancel={vi.fn()}
        />
      </NextIntlClientProvider>,
    );

    expect(screen.getByTestId('policy-scope-env-picker')).toBeVisible();
    fireEvent.click(screen.getByTestId('policy-scope-all'));
    expect(screen.getByTestId('policy-admin-lock-hint')).toBeVisible();
    expect(screen.getByTestId('policy-form-save')).toBeDisabled();

    fireEvent.click(screen.getByTestId('policy-scope-env'));
    expect(screen.queryByTestId('policy-admin-lock-hint')).not.toBeInTheDocument();
    fireEvent.change(screen.getByLabelText('自动巡检名称'), {
      target: {value: 'dev-auto-policy'},
    });
    fireEvent.click(screen.getByTestId('policy-form-save'));

    await waitFor(() =>
      expect(createAutoPolicySafe).toHaveBeenCalledWith(
        expect.objectContaining({
          cluster_id: 0,
          environment: 'dev',
          name: 'dev-auto-policy',
        }),
      ),
    );
  });

  it('sends mutually-exclusive payloads for all and specific cluster policy scopes', async () => {
    const onSaved = vi.fn();
    mockUseAuth.mockReturnValue({user: {is_admin: true}});

    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <PolicyFormBody
          policy={null}
          templates={[]}
          ruleCatalog={[]}
          clusterOptions={clusterOptions}
          defaultClusterId={0}
          onSaved={onSaved}
          onCancel={vi.fn()}
        />
      </NextIntlClientProvider>,
    );

    fireEvent.change(screen.getByLabelText('自动巡检名称'), {
      target: {value: 'global-policy'},
    });
    fireEvent.click(screen.getByTestId('policy-form-save'));
    await waitFor(() =>
      expect(createAutoPolicySafe).toHaveBeenCalledWith(
        expect.objectContaining({
          cluster_id: 0,
          environment: undefined,
          name: 'global-policy',
        }),
      ),
    );

    createAutoPolicySafe.mockClear();
    fireEvent.click(screen.getByTestId('policy-scope-cluster'));
    expect(
      screen.queryByTestId('policy-scope-env-picker'),
    ).not.toBeInTheDocument();
    expect(
      screen.getByTestId('policy-scope-cluster-select'),
    ).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('policy-form-save'));
    await waitFor(() =>
      expect(createAutoPolicySafe).toHaveBeenCalledWith(
        expect.objectContaining({
          cluster_id: 1,
          environment: undefined,
          name: 'global-policy',
        }),
      ),
    );
  });
});
