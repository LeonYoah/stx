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

import {act, fireEvent, render, screen} from '@testing-library/react';
import {NextIntlClientProvider} from 'next-intl';
import {afterEach, beforeEach, describe, expect, it, vi} from 'vitest';
import zh from '@/lib/i18n/locales/zh.json';
import {
  ClusterStatus,
  DeploymentMode,
  type ClusterInfo,
} from '@/lib/services/cluster/types';
import type {SyncJobInstance, SyncJobSummary} from '@/lib/services/sync';
import {useJobCheckpoint} from '../job-table/use-job-checkpoint';
import {JobDetailDialog} from '../job-detail/JobDetailDialog';
import {CheckpointWorkspacePanel} from '../CheckpointPanels';
import {SettingsSidebarPanel} from '../SettingsSidebarPanel';
import {ConsolePanel} from '../ConsolePanel';
import {RunModeCell} from '../job-table/job-table-columns';
import type {JobTableContext} from '../job-table/types';

const getJobCheckpoint = vi.hoisted(() => vi.fn());
const getJobK8sEvents = vi.hoisted(() => vi.fn());
const getJobPlanDag = vi.hoisted(() => vi.fn());
const getRuntimeStorageSafe = vi.hoisted(() => vi.fn());
const listRuntimeStorageSafe = vi.hoisted(() => vi.fn());

vi.mock('next/navigation', () => ({
  useRouter: () => ({push: vi.fn(), replace: vi.fn()}),
}));

vi.mock('@/lib/services', () => ({
  default: {
    sync: {
      getJobCheckpoint,
      getJobK8sEvents,
      getJobPlanDag,
    },
    cluster: {
      getRuntimeStorageSafe,
      listRuntimeStorageSafe,
    },
  },
}));

vi.mock('../job-detail/JobTopology', () => ({
  default: ({mode}: {mode?: string}) => (
    <div data-testid='job-topology-stub' data-mode={mode || ''} />
  ),
}));

vi.mock('../JobEventTimelineDialog', () => ({
  JobEventTimelineContent: () => <div data-testid='job-events-stub' />,
}));

vi.mock('../ConnectorMissingHint', () => ({
  ConnectorMissingHint: () => null,
}));

vi.mock('../JobOutcomeHints', () => ({
  JobOutcomeHints: () => null,
}));

vi.mock('../StudioDialogs', () => ({
  JobScriptDialogContent: () => <div data-testid='job-script-stub' />,
}));

vi.mock('../job-detail/JobMetricsPanel', () => ({
  JobMetricsPanel: () => <div data-testid='job-metrics-stub' />,
}));

vi.mock('../TaskAlertSection', () => ({
  TaskAlertSection: () => null,
}));

vi.mock('../CustomVariables', () => ({
  TaskCustomVariablesSection: () => null,
}));

vi.mock('../GlobalVariables', () => ({
  GlobalVariablesHint: () => null,
}));

vi.mock('@/components/common/cluster/SeaTunnelObserveMenu', () => ({
  SeaTunnelObserveMenu: () => (
    <button type='button' data-testid='seatunnel-observe-trigger'>
      observe
    </button>
  ),
}));

function makeJob(overrides: Partial<SyncJobInstance> = {}): SyncJobInstance {
  return {
    id: 1,
    task_id: 2,
    task_version: 1,
    run_type: 'run',
    source: 'stx',
    platform_job_id: 'plat-1',
    engine_job_id: 'eng-1',
    status: 'running',
    submit_spec: {
      cluster_id: 10,
      execution_mode: 'cluster',
    },
    result_preview: {},
    error_message: '',
    created_by: 1,
    created_at: '2026-11-28T00:00:00Z',
    updated_at: '2026-11-28T00:00:00Z',
    started_at: '2026-11-28T00:00:00Z',
    ...overrides,
  } as SyncJobInstance;
}

function CheckpointHarness({
  job,
  enabled,
}: {
  job: SyncJobInstance;
  enabled: boolean;
}) {
  const result = useJobCheckpoint({job, enabled});
  return <div data-testid='ckpt-files'>{result.files.length}</div>;
}

describe('K8s Application Sync Studio fixes', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    Object.defineProperty(window, 'matchMedia', {
      writable: true,
      value: () => ({
        matches: false,
        media: '',
        addEventListener: () => undefined,
        removeEventListener: () => undefined,
      }),
    });
    getJobCheckpoint.mockResolvedValue({
      job_id: 1,
      engine_job_id: 'eng-1',
      pipeline_id: 1,
      available: false,
      reason: 'none',
      checkpoints: [],
    });
    getJobK8sEvents.mockResolvedValue([]);
    getJobPlanDag.mockResolvedValue({
      job_id: 1,
      available: false,
      reason: 'no_submitted_content',
      warnings: [],
    });
    getRuntimeStorageSafe.mockResolvedValue({
      success: true,
      data: {
        checkpoint: {namespace: '/tmp/ckpt'},
      },
    });
    listRuntimeStorageSafe.mockResolvedValue({
      success: true,
      data: {items: []},
    });
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it('never polls /runtime-storage on interval ticks and skips it for kubernetes_application jobs', async () => {
    vi.useFakeTimers();

    const sessionJob = makeJob();
    const {rerender} = render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <CheckpointHarness job={sessionJob} enabled />
      </NextIntlClientProvider>,
    );

    await act(async () => {
      await Promise.resolve();
    });
    expect(getJobCheckpoint).toHaveBeenCalledTimes(1);
    expect(getRuntimeStorageSafe).toHaveBeenCalledTimes(1);
    expect(listRuntimeStorageSafe).toHaveBeenCalledTimes(1);

    await act(async () => {
      vi.advanceTimersByTime(6500);
      await Promise.resolve();
    });
    expect(getJobCheckpoint.mock.calls.length).toBeGreaterThanOrEqual(3);
    expect(getRuntimeStorageSafe).toHaveBeenCalledTimes(1);
    expect(listRuntimeStorageSafe).toHaveBeenCalledTimes(1);

    vi.clearAllMocks();
    const k8sAppJob = makeJob({
      id: 2,
      submit_spec: {
        cluster_id: 21,
        execution_mode: 'cluster',
        execution_backend: 'kubernetes_application',
      },
    });
    rerender(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <CheckpointHarness job={k8sAppJob} enabled />
      </NextIntlClientProvider>,
    );
    await act(async () => {
      await Promise.resolve();
    });
    expect(getRuntimeStorageSafe).not.toHaveBeenCalled();
    expect(listRuntimeStorageSafe).not.toHaveBeenCalled();
  });

  it('hides SeaTunnelObserveMenu in JobDetailDialog for kubernetes_application jobs and keeps it for session jobs', () => {
    const appJob = makeJob({
      id: 50,
      submit_spec: {
        cluster_id: 21,
        execution_mode: 'cluster',
        execution_backend: 'kubernetes_application',
        application_id: 'app-run-50',
      },
    });
    const {rerender} = render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <JobDetailDialog
          job={appJob}
          open
          onOpenChange={vi.fn()}
          tab='topology'
          onTabChange={vi.fn()}
          actionContext={{
            isAdmin: true,
            isOwner: true,
            canRun: true,
            disableRecover: false,
          }}
          onRecover={vi.fn()}
          onCancel={vi.fn()}
          onSavepointStop={vi.fn()}
          logsSlot={null}
          checkpointSlot={null}
          monacoTheme='vs'
        />
      </NextIntlClientProvider>,
    );
    expect(
      screen.queryByTestId('seatunnel-observe-trigger'),
    ).not.toBeInTheDocument();

    rerender(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <JobDetailDialog
          job={makeJob({id: 51})}
          open
          onOpenChange={vi.fn()}
          tab='topology'
          onTabChange={vi.fn()}
          actionContext={{
            isAdmin: true,
            isOwner: true,
            canRun: true,
            disableRecover: false,
          }}
          onRecover={vi.fn()}
          onCancel={vi.fn()}
          onSavepointStop={vi.fn()}
          logsSlot={null}
          checkpointSlot={null}
          monacoTheme='vs'
        />
      </NextIntlClientProvider>,
    );
    expect(screen.getByTestId('seatunnel-observe-trigger')).toBeInTheDocument();
  });

  it('renders two-level execution mode select and mode-filtered cluster combobox without legacy badge row', () => {
    const makeCluster = (
      id: number,
      name: string,
      infraType: ClusterInfo['infra_type'],
      extra?: Partial<ClusterInfo>,
    ): ClusterInfo => ({
      id,
      name,
      cluster_code: name,
      description: '',
      deployment_mode: DeploymentMode.SEPARATED,
      infra_type: infraType,
      version: '2.3.13',
      status: ClusterStatus.RUNNING,
      install_dir: '',
      config: {},
      node_count: 1,
      online_nodes: 1,
      health_status: 'healthy',
      created_at: '2026-11-28T00:00:00Z',
      updated_at: '2026-11-28T00:00:00Z',
      ...extra,
    });

    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <SettingsSidebarPanel
          executionMode='cluster'
          clusterId='21'
          clusters={[
            makeCluster(21, 'ui-e2e-app', 'kubernetes_application_template', {
              k8s_namespace: 'seatunnel-app',
            }),
            makeCluster(14, 'k8s-session-1', 'kubernetes_session', {
              k8s_namespace: 'seatunnel-sess',
            }),
            makeCluster(1, 'bm-prod-1', 'bare_metal'),
          ]}
          detectedVariables={[]}
          customVariableRows={[]}
          onExecutionModeChange={vi.fn()}
          onClusterChange={vi.fn()}
          onOpenCreateCustomVariable={vi.fn()}
          onOpenEditCustomVariable={vi.fn()}
          onDeleteCustomVariable={vi.fn()}
          onCopyCustomVariableReference={vi.fn()}
          onCopyCustomVariableValue={vi.fn()}
        />
      </NextIntlClientProvider>,
    );

    expect(
      screen.queryByTestId('sync-selected-cluster-mode-badge'),
    ).toBeNull();
    expect(screen.getByTestId('sync-execution-mode-select')).toHaveTextContent(
      `${zh.workbenchStudio.modeK8sApplication} · 1`,
    );
    expect(
      screen.getByLabelText(zh.workbenchStudio.targetAppTemplate),
    ).toHaveValue(
      `ui-e2e-app · seatunnel-app · v2.3.13 · ${zh.cluster.defaultBadge} · ${zh.workbenchStudio.unsetEnv}`,
    );
    expect(
      screen.getByLabelText(zh.workbenchStudio.targetAppTemplate),
    ).not.toHaveAttribute(
      'value',
      expect.stringContaining(zh.cluster.k8s.deployModeShortApp),
    );
  });

  it('falls back to /plan-dag in JobDetailDialog when runtime job_dag is absent and displays archived k8s events', async () => {
    getJobPlanDag.mockResolvedValue({
      job_id: 60,
      available: true,
      reason: '',
      warnings: [],
      webui_job: {
        jobDag: {
          jobId: '60',
          envOptions: {'job.mode': 'BATCH'},
          vertexInfoMap: {
            1: {vertexId: 1, type: 'source', connectorType: 'FakeSource', tablePaths: ['fake']},
            2: {vertexId: 2, type: 'sink', connectorType: 'Assert', tablePaths: ['fake']},
          },
          pipelineEdges: {0: [{inputVertexId: 1, targetVertexId: 2}]},
        },
      },
    });
    getJobK8sEvents.mockResolvedValue([]);

    const finishedAppJob = makeJob({
      id: 60,
      status: 'success',
      submit_spec: {
        cluster_id: 21,
        execution_mode: 'cluster',
        execution_backend: 'kubernetes_application',
        application_id: 'stx-app-60',
      },
      result_preview: {
        job_status: 'FINISHED',
        k8s_events_snapshot: [
          {
            type: 'Normal',
            reason: 'Completed',
            involved_kind: 'Job',
            involved_name: 'stx-app-60',
            message: 'Job reached state Complete',
            count: 1,
            last_timestamp: '2026-11-28T10:00:00Z',
          },
        ],
      },
    });

    const {rerender} = render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <JobDetailDialog
          job={finishedAppJob}
          open
          onOpenChange={vi.fn()}
          tab='topology'
          onTabChange={vi.fn()}
          actionContext={{
            isAdmin: true,
            isOwner: true,
            canRun: true,
            disableRecover: false,
          }}
          onRecover={vi.fn()}
          onCancel={vi.fn()}
          onSavepointStop={vi.fn()}
          logsSlot={null}
          checkpointSlot={null}
          monacoTheme='vs'
        />
      </NextIntlClientProvider>,
    );

    expect(
      await screen.findByTestId('job-detail-plan-dag-badge'),
    ).toHaveTextContent(zh.workbenchStudio.jobDetail.planDagFallbackBadge);
    expect(await screen.findByTestId('job-topology-stub')).toHaveAttribute(
      'data-mode',
      'plan',
    );
    expect(getJobPlanDag).toHaveBeenCalledWith(60, expect.any(Object));

    rerender(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <JobDetailDialog
          job={finishedAppJob}
          open
          onOpenChange={vi.fn()}
          tab='k8s-events'
          onTabChange={vi.fn()}
          actionContext={{
            isAdmin: true,
            isOwner: true,
            canRun: true,
            disableRecover: false,
          }}
          onRecover={vi.fn()}
          onCancel={vi.fn()}
          onSavepointStop={vi.fn()}
          logsSlot={null}
          checkpointSlot={null}
          monacoTheme='vs'
        />
      </NextIntlClientProvider>,
    );

    expect(
      await screen.findByTestId('job-detail-k8s-events-archived-badge'),
    ).toHaveTextContent(zh.workbenchStudio.jobDetail.archivedSnapshotBadge);
    const eventMessageText = screen.getByText('Job reached state Complete');
    const eventReasonText = screen.getByText('Completed');
    const eventObjectText = screen.getByText('Job/stx-app-60');
    const eventMessageCell = eventMessageText.closest('td');
    const eventReasonCell = eventReasonText.closest('td');
    const eventObjectCell = eventObjectText.closest('td');
    const eventTable = eventMessageCell?.closest('table');
    expect(eventTable?.className).toContain('table-fixed');
    expect(eventTable?.className).toContain('min-w-[760px]');
    const headerCells = Array.from(
      eventTable?.querySelectorAll('thead th') ?? [],
    );
    expect(headerCells[0]?.className).toContain('w-[76px]');
    expect(headerCells[1]?.className).toContain('w-[120px]');
    expect(headerCells[2]?.className).toContain('w-[140px]');
    expect(headerCells[4]?.className).toContain('w-[52px]');
    expect(headerCells[5]?.className).toContain('w-[142px]');
    expect(eventReasonCell?.className).toContain('overflow-hidden');
    expect(eventObjectCell?.className).toContain('overflow-hidden');
    expect(eventMessageCell?.className).toContain('overflow-hidden');
    expect(eventReasonText.className).toContain('truncate');
    expect(eventObjectText.className).toContain('truncate');
    expect(eventMessageText.className).toContain('truncate');

    Object.defineProperty(eventMessageText, 'scrollWidth', {
      configurable: true,
      value: 420,
    });
    Object.defineProperty(eventMessageText, 'clientWidth', {
      configurable: true,
      value: 160,
    });
    fireEvent.focus(eventMessageText);
    const overflowTooltip = document.querySelector(
      '[data-slot="overflow-tooltip"]',
    );
    expect(overflowTooltip).not.toBeNull();
    expect(overflowTooltip).toHaveTextContent('Job reached state Complete');
    fireEvent.blur(eventMessageText);
  });

  it('shows distinct Checkpoint empty guidance for 3.1.x App V1 vs finished jobs', () => {
    const app31Job = makeJob({
      id: 70,
      status: 'running',
      submit_spec: {
        cluster_id: 21,
        execution_mode: 'cluster',
        execution_backend: 'kubernetes_application',
        engine_version: '3.1.0',
        engine_api_mode: 'v1',
      },
    });
    const {rerender} = render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <CheckpointWorkspacePanel
          job={app31Job}
          checkpointSnapshot={{
            job_instance_id: 70,
            platform_job_id: 'plat-70',
            engine_job_id: 'eng-70',
            status: 'running',
            available: false,
            empty_reason: 'checkpoint_v1_unsupported',
          }}
          checkpointFiles={[]}
          onRefresh={vi.fn()}
        />
      </NextIntlClientProvider>,
    );
    expect(
      screen.getByText(zh.workbenchStudio.checkpointK8sAppV1Title),
    ).toBeInTheDocument();
    expect(
      screen.getByText(zh.workbenchStudio.checkpointK8sAppV1Guide),
    ).toBeInTheDocument();

    const finishedJob = makeJob({
      id: 71,
      status: 'success',
      submit_spec: {
        cluster_id: 21,
        execution_mode: 'cluster',
        execution_backend: 'kubernetes_application',
        engine_version: '3.2.0',
        engine_api_mode: 'v2',
      },
    });
    rerender(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <CheckpointWorkspacePanel
          job={finishedJob}
          checkpointSnapshot={{
            job_instance_id: 71,
            platform_job_id: 'plat-71',
            engine_job_id: 'eng-71',
            status: 'success',
            available: false,
          }}
          checkpointFiles={[]}
          onRefresh={vi.fn()}
        />
      </NextIntlClientProvider>,
    );
    expect(
      screen.getByText(zh.workbenchStudio.checkpointFinishedTitle),
    ).toBeInTheDocument();
    expect(
      screen.getByText(zh.workbenchStudio.checkpointFinishedGuide),
    ).toBeInTheDocument();
  });
});

describe('Execution channel badges in RunModeCell and ConsolePanel', () => {
  const tableCtx = {
    t: ((key: string) => key) as unknown as JobTableContext['t'],
  } as unknown as JobTableContext;

  const makeSummary = (submitSpec: Record<string, unknown>): SyncJobSummary =>
    ({
      id: 36,
      task_id: 12,
      task_version: 1,
      run_type: 'run',
      source: 'stx',
      platform_job_id: 'plat-36',
      engine_job_id: 'eng-36',
      status: 'success',
      mode: 'batch',
      error_message: '',
      created_at: '2026-11-28T00:00:00Z',
      submit_spec: submitSpec,
      result_preview: {},
    }) as unknown as SyncJobSummary;

  it('renders K8s App in RunModeCell without duplicate V1 and exposes protocol tooltip on hover', async () => {
    const cases = [
      {
        spec: {
          execution_backend: 'kubernetes_application',
          engine_version: '3.1.0',
          engine_api_mode: 'none',
        },
        expected: 'K8s App',
        tooltip: null,
      },
      {
        spec: {
          execution_backend: 'kubernetes_application',
          engine_version: '3.1.0',
          engine_api_mode: 'v1',
        },
        expected: 'K8s App',
        tooltip: 'REST V1 · 5801',
      },
      {
        spec: {
          execution_backend: 'kubernetes_application',
          engine_version: '3.1.1',
          engine_api_mode: 'v2',
        },
        expected: 'K8s App',
        tooltip: 'REST V2 · 8080',
      },
      {
        spec: {
          execution_backend: 'kubernetes_application',
          engine_version: '3.1.0',
          enable_hazelcast_rest_v1: true,
        },
        expected: 'K8s App',
        tooltip: 'REST V1 · 5801',
      },
      {
        spec: {
          execution_mode: 'local',
        },
        expected: 'Local',
        tooltip: null,
      },
      {
        spec: {
          engine_api_mode: 'v1',
        },
        expected: 'V1',
        tooltip: null,
      },
      {
        spec: {
          engine_api_mode: 'v2',
        },
        expected: 'REST V2',
        tooltip: null,
      },
    ];

    for (const tc of cases) {
      const {unmount} = render(
        <RunModeCell job={makeSummary(tc.spec)} ctx={tableCtx} />,
      );
      const cell = screen.getByText(tc.expected);
      expect(cell).toBeInTheDocument();
      expect(screen.queryByText('K8s App · V1')).toBeNull();
      expect(screen.queryByText('K8s App · V2')).toBeNull();
      if (tc.tooltip) {
        fireEvent.focus(cell);
        expect(await screen.findByRole('tooltip')).toHaveTextContent(tc.tooltip);
      }
      unmount();
    }
  });

  it('renders clear protocol channel labels in JobDetailDialog meta bar', () => {
    const cases = [
      {
        spec: {
          execution_backend: 'kubernetes_application',
          engine_version: '3.1.0',
          engine_api_mode: 'v1',
        },
        expected: 'K8s App (REST V1 · 5801)',
      },
      {
        spec: {
          execution_backend: 'kubernetes_application',
          engine_version: '3.1.1',
          engine_api_mode: 'v2',
        },
        expected: 'K8s App (REST V2 · 8080)',
      },
      {
        spec: {
          execution_backend: 'kubernetes_application',
          engine_version: '3.1.0',
          engine_api_mode: 'none',
        },
        expected: 'K8s App',
      },
    ];

    for (const tc of cases) {
      const {unmount} = render(
        <NextIntlClientProvider locale='zh' messages={zh}>
          <JobDetailDialog
            job={makeJob({id: 88, submit_spec: tc.spec})}
            open
            onOpenChange={vi.fn()}
            tab='topology'
            onTabChange={vi.fn()}
            actionContext={{
              isAdmin: true,
              isOwner: true,
              canRun: true,
              disableRecover: false,
            }}
            onRecover={vi.fn()}
            onCancel={vi.fn()}
            onSavepointStop={vi.fn()}
            logsSlot={null}
            checkpointSlot={null}
            monacoTheme='vs'
          />
        </NextIntlClientProvider>,
      );
      expect(screen.getByText(tc.expected)).toBeInTheDocument();
      unmount();
    }
  });

  it('renders K8s App channel labels instead of REST V2 in ConsolePanel', () => {
    const cases = [
      {
        spec: {
          execution_backend: 'kubernetes_application',
          engine_version: '3.1.0',
          engine_api_mode: 'none',
        },
        expected: 'K8s App',
      },
      {
        spec: {
          execution_backend: 'kubernetes_application',
          engine_version: '3.1.0',
          engine_api_mode: 'v1',
        },
        expected: 'K8s App · V1',
      },
      {
        spec: {
          execution_backend: 'kubernetes_application',
          engine_version: '3.1.1',
          engine_api_mode: 'v2',
        },
        expected: 'K8s App · V2',
      },
      {
        spec: {
          execution_mode: 'local',
        },
        expected: 'Local Agent',
      },
      {
        spec: {
          engine_api_mode: 'v1',
        },
        expected: 'Legacy REST V1',
      },
    ];

    for (const tc of cases) {
      const {unmount} = render(
        <NextIntlClientProvider locale='zh' messages={zh}>
          <ConsolePanel
            job={makeSummary(tc.spec)}
            logsResult={null}
            loading={false}
            filterMode='all'
            onFilterChange={vi.fn()}
          />
        </NextIntlClientProvider>,
      );
      expect(screen.getByText(tc.expected)).toBeInTheDocument();
      unmount();
    }
  });

  it('enables the engine events tab for kubernetes_application jobs even when realtimeEntry.supported is false', () => {
    const job = {
      id: 44,
      task_id: 20,
      task_version: 1,
      run_type: 'run' as const,
      platform_job_id: '179674644642500000',
      engine_job_id: '179674644642500000',
      status: 'running',
      started_at: '2026-12-08T16:14:06Z',
      submit_spec: {
        cluster_id: 2,
        execution_backend: 'kubernetes_application',
        application_id: 'k8sapp-stream-2-5f72d4f3db30',
        ephemeral_cluster_id: 29,
      },
      result_preview: {},
      logs: '',
    };

    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <JobDetailDialog
          job={job as never}
          open={true}
          onOpenChange={vi.fn()}
          tab='events'
          onTabChange={vi.fn()}
          actionContext={{
            isAdmin: true,
            isOwner: true,
            canRun: true,
            disableRecover: false,
          }}
          onRecover={vi.fn()}
          onCancel={vi.fn()}
          onSavepointStop={vi.fn()}
          logsSlot={null}
          checkpointSlot={null}
          monacoTheme='vs-dark'
        />
      </NextIntlClientProvider>,
    );

    const eventsTab = screen.getByRole('tab', {
      name: zh.workbenchStudio.jobDetail.tabs.events,
    });
    expect(eventsTab).not.toBeDisabled();
  });
});
