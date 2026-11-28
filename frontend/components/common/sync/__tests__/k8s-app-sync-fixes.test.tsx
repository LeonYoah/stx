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

import {act, render, screen} from '@testing-library/react';
import {NextIntlClientProvider} from 'next-intl';
import {afterEach, beforeEach, describe, expect, it, vi} from 'vitest';
import zh from '@/lib/i18n/locales/zh.json';
import {
  ClusterStatus,
  DeploymentMode,
  type ClusterInfo,
} from '@/lib/services/cluster/types';
import type {SyncJobInstance} from '@/lib/services/sync';
import {useJobCheckpoint} from '../job-table/use-job-checkpoint';
import {JobDetailDialog} from '../job-detail/JobDetailDialog';
import {SettingsSidebarPanel} from '../SettingsSidebarPanel';

const getJobCheckpoint = vi.hoisted(() => vi.fn());
const getJobK8sEvents = vi.hoisted(() => vi.fn());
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
    },
    cluster: {
      getRuntimeStorageSafe,
      listRuntimeStorageSafe,
    },
  },
}));

vi.mock('../job-detail/JobTopology', () => ({
  default: () => <div data-testid='job-topology-stub' />,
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
      `ui-e2e-app · seatunnel-app · v2.3.13 · ${zh.cluster.defaultBadge}`,
    );
    expect(
      screen.getByLabelText(zh.workbenchStudio.targetAppTemplate),
    ).not.toHaveAttribute(
      'value',
      expect.stringContaining(zh.cluster.k8s.deployModeShortApp),
    );
  });
});
