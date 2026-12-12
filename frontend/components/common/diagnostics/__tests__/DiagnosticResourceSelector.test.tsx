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

import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react';
import {NextIntlClientProvider} from 'next-intl';
import {beforeEach, describe, expect, it, vi} from 'vitest';
import zh from '@/lib/i18n/locales/zh.json';
import type {
  DiagnosticsClusterOption,
  DiagnosticsInspectionReport,
  DiagnosticsResourceDefinition,
} from '@/lib/services/diagnostics';
import {
  DiagnosticResourceSelector,
  resolveSupportedDiagnosticsResourceSet,
} from '../DiagnosticResourceSelector';
import {InspectionReportDetail} from '../inspections/InspectionReportDetail';

const listResourcesSafe = vi.hoisted(() => vi.fn());
const createTaskSafe = vi.hoisted(() => vi.fn());
const getTaskSafe = vi.hoisted(() => vi.fn());

vi.mock('@/lib/services', () => ({
  default: {
    diagnostics: {
      listResourcesSafe,
      createTaskSafe,
      getTaskSafe,
    },
  },
}));

vi.mock('@/hooks/use-auth', () => ({
  useAuth: () => ({user: {is_admin: true}}),
}));

vi.mock('@/lib/timezone', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/timezone')>();
  return {
    ...actual,
    formatDateTimeMinuteTz: (value: string) => value,
  };
});

const appClusterOption: DiagnosticsClusterOption = {
  cluster_id: 21,
  cluster_name: 'ui-e2e-app',
  infra_type: 'kubernetes_application_template',
};

const bareMetalOption: DiagnosticsClusterOption = {
  cluster_id: 1,
  cluster_name: 'prod-bm',
  infra_type: 'bare_metal',
};

const sampleResources: DiagnosticsResourceDefinition[] = [
  {
    code: 'config_snapshot',
    title: '配置快照',
    description: '集群运行配置',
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
    code: 'log_sample',
    title: '日志采样',
    description: '采集近期错误日志',
    step_code: 'COLLECT_LOG_SAMPLE',
    risk: 'R1',
    impact: 'low',
    timeout_seconds: 30,
    execution_location: 'agent',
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
    risk: 'R2',
    impact: 'medium',
    timeout_seconds: 60,
    execution_location: 'agent',
    result_type: 'file',
    bundle_allowed: true,
    admin_only: true,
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

describe('Diagnostics capability gating', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    listResourcesSafe.mockResolvedValue({
      success: true,
      data: sampleResources,
    });
  });

  it('resolves supported resource sets from supported_resources or infra_type', () => {
    const appSet = resolveSupportedDiagnosticsResourceSet(appClusterOption);
    expect(appSet?.has('config_snapshot')).toBe(true);
    expect(appSet?.has('log_sample')).toBe(false);
    expect(appSet?.has('thread_dump')).toBe(false);
    expect(appSet?.has('jvm_dump')).toBe(false);

    const customSet = resolveSupportedDiagnosticsResourceSet({
      cluster_id: 22,
      cluster_name: 'custom',
      supported_resources: ['config_snapshot', 'alert_snapshot'],
    });
    expect(customSet?.has('config_snapshot')).toBe(true);
    expect(customSet?.has('process_events')).toBe(false);

    expect(resolveSupportedDiagnosticsResourceSet(bareMetalOption)).toBeNull();
  });

  it('renders thread_cpu parameters inside the selected resource card', async () => {
    listResourcesSafe.mockResolvedValueOnce({
      success: true,
      data: [
        ...sampleResources,
        {
          code: 'thread_cpu',
          title: '线程 CPU 热点',
          description: '采样热点线程',
          step_code: 'COLLECT_THREAD_CPU',
          risk: 'R0',
          impact: 'low',
          timeout_seconds: 30,
          execution_location: 'agent',
          result_type: 'json',
          bundle_allowed: true,
          admin_only: false,
          default_selected: false,
        },
      ],
    });

    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <DiagnosticResourceSelector
          selectedResources={['thread_cpu']}
          onChange={vi.fn()}
          resourceParams={{}}
          onResourceParamsChange={vi.fn()}
        />
      </NextIntlClientProvider>,
    );

    const title = await screen.findByText('线程 CPU 热点');
    const card = title.closest('div.rounded-lg');
    expect(card).not.toBeNull();
    expect(
      within(card as HTMLElement).queryByTestId(
        'diagnostics-resource-inline-thread_cpu',
      ),
    ).not.toBeInTheDocument();

    const toggle = within(card as HTMLElement).getByTestId(
      'diagnostics-resource-advanced-toggle-thread_cpu',
    );
    fireEvent.click(toggle);

    expect(
      within(card as HTMLElement).getByTestId(
        'diagnostics-resource-inline-thread_cpu',
      ),
    ).toBeInTheDocument();
    expect(
      within(card as HTMLElement).getByText('采样窗口（秒）'),
    ).toBeInTheDocument();
  });

  it('disables unsupported resources and strips them when cluster is a K8s App Template', async () => {
    const onChange = vi.fn();
    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <DiagnosticResourceSelector
          selectedResources={['config_snapshot', 'log_sample', 'thread_dump']}
          onChange={onChange}
          clusterOption={appClusterOption}
        />
      </NextIntlClientProvider>,
    );

    await waitFor(() => {
      expect(onChange).toHaveBeenCalledWith(['config_snapshot']);
    });

    const threadCheckbox = await screen.findByRole('checkbox', {
      name: /线程转储/,
    });
    const configCheckbox = screen.getByRole('checkbox', {name: /配置快照/});
    expect(threadCheckbox).toBeDisabled();
    expect(configCheckbox).not.toBeDisabled();
    expect(
      screen.getAllByText(
        zh.diagnosticsCenter.resourceSelector.unsupportedForCluster,
      ).length,
    ).toBeGreaterThanOrEqual(3);
  });

  it('disables thread and JVM dump bundle switches for K8s App Template inspection reports', async () => {
    const report: DiagnosticsInspectionReport = {
      id: 77,
      cluster_id: 21,
      cluster_name: 'ui-e2e-app',
      status: 'completed',
      trigger_source: 'manual',
      lookback_minutes: 30,
      error_threshold: 1,
      requested_by_user_id: 1,
      requested_by: 'admin',
      summary: '发现 1 个异常',
      error_message: '',
      finding_total: 1,
      critical_count: 1,
      warning_count: 0,
      info_count: 0,
      finished_at: '2026-11-28T10:00:00Z',
      created_at: '2026-11-28T09:30:00Z',
      updated_at: '2026-11-28T10:00:00Z',
    };

    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <InspectionReportDetail
          report={report}
          findings={[
            {
              id: 1,
              report_id: 77,
              cluster_id: 21,
              severity: 'critical',
              category: 'alert',
              check_code: 'ALERT_FIRING',
              check_name: '告警触发',
              summary: '节点告警',
              evidence_summary: '',
              recommendation: '',
              related_node_id: 0,
              related_host_id: 0,
              related_error_group_id: 0,
              related_alert_id: '',
              created_at: '2026-11-28T10:00:00Z',
              updated_at: '2026-11-28T10:00:00Z',
            },
          ]}
          bundleTask={null}
          loading={false}
          clusterOptions={[appClusterOption]}
          onBundleTaskChange={vi.fn()}
        />
      </NextIntlClientProvider>,
    );

    fireEvent.click(
      screen.getByRole('button', {
        name: zh.diagnosticsCenter.inspections.followUp.generateBundle,
      }),
    );

    const threadSwitch = await screen.findByRole('switch', {
      name: zh.diagnosticsCenter.inspections.detailPage.includeThreadDump,
    });
    const jvmSwitch = screen.getByRole('switch', {
      name: zh.diagnosticsCenter.inspections.detailPage.includeJVMDump,
    });
    expect(threadSwitch).toBeDisabled();
    expect(jvmSwitch).toBeDisabled();
    expect(
      screen.getAllByText(
        zh.diagnosticsCenter.inspections.detailPage.unsupportedBundleOptionHint,
      ),
    ).toHaveLength(2);
  });

  it('preserves existing JVM resources and resource_params when regenerating a bundle', async () => {
    createTaskSafe.mockResolvedValueOnce({
      success: true,
      data: {
        id: 102,
        cluster_id: 21,
        trigger_source: 'manual',
        source_ref: {},
        options: {
          include_thread_dump: false,
          include_jvm_dump: false,
          jvm_dump_min_free_mb: 2048,
          selected_resources: ['thread_cpu', 'gc_stat'],
          resource_params: {sort_by: 'cpu_time', duration_seconds: 5},
        },
        status: 'pending',
        lookback_minutes: 60,
        current_step: 'COLLECT_ERROR_CONTEXT',
        failure_step: 'COLLECT_ERROR_CONTEXT',
        failure_reason: '',
        selected_nodes: [],
        summary: '',
        bundle_dir: '',
        manifest_path: '',
        index_path: '',
        created_by: 1,
        created_by_name: 'admin',
        created_at: '2026-11-28T10:00:00Z',
        updated_at: '2026-11-28T10:00:00Z',
      },
    });

    const report: DiagnosticsInspectionReport = {
      id: 78,
      cluster_id: 21,
      cluster_name: 'host-cluster',
      status: 'completed',
      trigger_source: 'manual',
      lookback_minutes: 60,
      error_threshold: 1,
      requested_by_user_id: 1,
      requested_by: 'admin',
      error_message: '',
      summary: 'ok',
      finding_total: 0,
      critical_count: 0,
      warning_count: 0,
      info_count: 0,
      finished_at: '2026-11-28T10:00:00Z',
      created_at: '2026-11-28T09:30:00Z',
      updated_at: '2026-11-28T10:00:00Z',
    };

    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <InspectionReportDetail
          report={report}
          findings={[]}
          bundleTask={{
            id: 101,
            cluster_id: 21,
            trigger_source: 'manual',
            source_ref: {},
            options: {
              include_thread_dump: false,
              include_jvm_dump: true,
              jvm_dump_min_free_mb: 2048,
              selected_resources: ['thread_cpu', 'gc_stat', 'jvm_dump'],
              resource_params: {sort_by: 'cpu_time', duration_seconds: 5},
            },
            status: 'failed',
            lookback_minutes: 60,
            current_step: 'COLLECT_ERROR_CONTEXT',
            failure_step: 'COLLECT_ERROR_CONTEXT',
            failure_reason: 'timeout',
            selected_nodes: [],
            summary: '',
            bundle_dir: '',
            manifest_path: '',
            index_path: '',
            created_by: 1,
            created_by_name: 'admin',
            created_at: '2026-11-28T10:00:00Z',
            updated_at: '2026-11-28T10:00:00Z',
            steps: [],
            node_executions: [],
          }}
          loading={false}
          clusterOptions={[
            {
              ...appClusterOption,
              supported_resources: [
                'error_context',
                'thread_dump',
                'thread_cpu',
                'gc_stat',
              ],
            },
          ]}
          onBundleTaskChange={vi.fn()}
        />
      </NextIntlClientProvider>,
    );

    fireEvent.click(
      screen.getByRole('button', {
        name: zh.diagnosticsCenter.inspections.detailPage.regenerate,
      }),
    );

    fireEvent.click(
      await screen.findByRole('button', {
        name: zh.diagnosticsCenter.inspections.detailPage.confirmCreate,
      }),
    );

    await waitFor(() => {
      expect(createTaskSafe).toHaveBeenCalledWith(
        expect.objectContaining({
          lookback_minutes: 60,
          options: expect.objectContaining({
            include_jvm_dump: false,
            selected_resources: ['thread_cpu', 'gc_stat'],
            resource_params: {sort_by: 'cpu_time', duration_seconds: 5},
          }),
        }),
      );
    });
  });
});
