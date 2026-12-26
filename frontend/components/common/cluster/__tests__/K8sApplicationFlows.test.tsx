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

import {useState} from 'react';
import {fireEvent, render, screen, waitFor} from '@testing-library/react';
import {NextIntlClientProvider} from 'next-intl';
import {beforeEach, describe, expect, it, vi} from 'vitest';
import zh from '@/lib/i18n/locales/zh.json';
import {
  ClusterStatus,
  DeploymentMode,
  type ClusterInfo,
} from '@/lib/services/cluster/types';
import {HostStatus, HostType} from '@/lib/services/host/types';
import type {SyncJobInstance} from '@/lib/services/sync';
import {K8sAppTemplateDialog} from '../K8sAppTemplateDialog';
import {SettingsSidebarPanel} from '@/components/common/sync/SettingsSidebarPanel';
import {JobDetailDialog} from '@/components/common/sync/job-detail/JobDetailDialog';

const mockPush = vi.hoisted(() => vi.fn());
vi.mock('next/navigation', () => ({
  useRouter: () => ({push: mockPush}),
  usePathname: () => '/clusters',
  useSearchParams: () => new URLSearchParams(),
}));

const getHostsSafe = vi.hoisted(() => vi.fn());
const getLocalClusterSafe = vi.hoisted(() => vi.fn());
const listK8sNamespaces = vi.hoisted(() => vi.fn());
const listK8sNamespaceObjects = vi.hoisted(() => vi.fn());
const getK8sNodeSchedulingSafe = vi.hoisted(() => vi.fn());
const createK8sApplicationTemplate = vi.hoisted(() => vi.fn());
const updateK8sApplicationTemplate = vi.hoisted(() => vi.fn());
const k8sApplicationPrecheck = vi.hoisted(() => vi.fn());
const getK8sConfigDefaults = vi.hoisted(() => vi.fn());
const getK8sConfigMap = vi.hoisted(() => vi.fn());
const getJobK8sEvents = vi.hoisted(() => vi.fn());
const listContainerRegistries = vi.hoisted(() => vi.fn());

vi.mock('@/lib/services/installer/registry.service', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/services/installer/registry.service')>();
  return {...actual, listContainerRegistries};
});

vi.mock('@/lib/services', () => ({
  default: {
    host: {
      getHostsSafe,
      getLocalClusterSafe,
      listK8sNamespaces,
      listK8sNamespaceObjects,
      getK8sNodeSchedulingSafe,
    },
    cluster: {
      createK8sApplicationTemplate,
      updateK8sApplicationTemplate,
      k8sApplicationPrecheck,
      getK8sConfigDefaults,
      getK8sConfigMap,
    },
    sync: {
      getJobK8sEvents,
    },
  },
}));

vi.mock('@/components/common/k8s/K8sImagePicker', () => ({
  K8sImagePicker: ({
    value,
    onChange,
  }: {
    value: string;
    onChange: (next: {image: string; seatunnelVersion: string}) => void;
  }) => (
    <input
      data-testid='mock-k8s-image-input'
      value={value}
      onChange={(e) => {
        const val = e.target.value;
        const tag = val.includes(':') ? val.split(':').pop() || '3.1.0' : '3.1.0';
        onChange({image: val, seatunnelVersion: tag});
      }}
    />
  ),
}));

vi.mock('@/components/common/sync/TaskAlertSection', () => ({
  TaskAlertSection: () => null,
}));

vi.mock('@/components/common/sync/JobEventTimelineDialog', () => ({
  JobEventTimelineContent: () => null,
}));

vi.mock('@/components/common/sync/StudioDialogs', () => ({
  JobScriptDialogContent: () => null,
}));

function wrap(ui: React.ReactElement) {
  return render(
    <NextIntlClientProvider locale='zh' messages={zh}>
      {ui}
    </NextIntlClientProvider>,
  );
}

describe('Kubernetes Application UI flows', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    getHostsSafe.mockResolvedValue({
      success: true,
      data: {
        total: 1,
        hosts: [
          {
            id: 7,
            name: 'k8s-prod-host',
            host_type: HostType.KUBERNETES,
            status: HostStatus.CONNECTED,
            k8s_namespace: 'seatunnel',
            k8s_access_mode: 'external',
          },
        ],
      },
    });
    getLocalClusterSafe.mockResolvedValue(null);
    listK8sNamespaces.mockResolvedValue(['seatunnel', 'analytics']);
    getK8sNodeSchedulingSafe.mockResolvedValue({
      success: true,
      data: {
        available: true,
        node_count: 2,
        labels: [
          {key: 'role', value: 'master', pair: 'role=master', node_count: 1},
          {key: 'role', value: 'worker', pair: 'role=worker', node_count: 1},
        ],
        taints: [],
        nodes: [
          {name: 'node-m', ready: true, labels: {role: 'master'}, taints: []},
          {name: 'node-w', ready: true, labels: {role: 'worker'}, taints: []},
        ],
      },
    });
    listContainerRegistries.mockResolvedValue([
      {id: 1, host: 'docker.io', is_system: true, has_auth: false},
      {id: 2, host: 'harbor.corp.com', has_auth: true},
    ]);
    listK8sNamespaceObjects.mockImplementation(
      async (_hostId: number, _ns: string, kind: string) => {
        if (kind === 'serviceaccounts') {
          return ['default', 'stx-manager1', 'seatunnel-application'];
        }
        if (kind === 'configmaps') {
          return [
            'kube-root-ca.crt',
            'stx-java-proxy-jar-old',
            'stx-app-cfg-app-tpl-1',
            'stx-app-runtime-app-tpl-1',
            'legacy-job-runtime',
            'team-seatunnel-cfg',
          ];
        }
        return [];
      },
    );
    k8sApplicationPrecheck.mockResolvedValue({
      passed: true,
      items: [
        {name: 'control_plane_rbac', passed: true, message: 'batch/jobs OK'},
        {name: 'service_account', passed: true, message: 'SA exists'},
      ],
    });
    createK8sApplicationTemplate.mockResolvedValue({
      cluster: {id: 101, name: 'app-tpl-1'},
    });
    getJobK8sEvents.mockResolvedValue([
      {
        type: 'Normal',
        reason: 'Scheduled',
        object_kind: 'Pod',
        object_name: 'seatunnel-app-1-master',
        message: 'Successfully assigned pod',
        count: 1,
        last_seen: '2026-11-27T12:00:00Z',
      },
    ]);
  });

  it('K8sAppTemplateDialog enforces mandatory ServiceAccount, runs precheck, renders Application RBAC YAML, and submits template', async () => {
    const onSuccess = vi.fn();
    wrap(
      <K8sAppTemplateDialog
        open
        onOpenChange={() => undefined}
        onSuccess={onSuccess}
      />,
    );

    await waitFor(() => {
      expect(getHostsSafe).toHaveBeenCalled();
      expect(screen.getByTestId('k8s-app-sa-suggestions')).toBeTruthy();
    });

    expect(screen.queryByText('stx-manager1')).toBeNull();
    expect(
      screen.getByTestId('k8s-app-sa-suggestions').textContent,
    ).toContain('seatunnel-application');

    const nameInput = screen.getByTestId('k8s-app-name-input');
    const imageInput = screen.getByTestId('mock-k8s-image-input');
    const saInput = screen.getByTestId('k8s-app-sa-input');
    const nextStepBtn = screen.getByTestId('k8s-app-next-step-btn');

    fireEvent.change(nameInput, {target: {value: 'app-tpl-1'}});
    fireEvent.change(imageInput, {target: {value: 'apache/seatunnel:3.1.0'}});
    fireEvent.change(saInput, {target: {value: ''}});
    expect(nextStepBtn).toBeDisabled();

    fireEvent.change(saInput, {target: {value: 'seatunnel-application'}});
    expect(nextStepBtn).not.toBeDisabled();

    fireEvent.click(screen.getByTestId('k8s-app-rbac-toggle'));
    expect(screen.getByTestId('k8s-app-rbac-yaml').textContent).toContain(
      'name: seatunnel-application',
    );

    fireEvent.click(screen.getByTestId('k8s-app-precheck-btn'));
    await waitFor(() => {
      expect(k8sApplicationPrecheck).toHaveBeenCalledWith(
        expect.objectContaining({
          host_id: 7,
          service_account: 'seatunnel-application',
        }),
      );
    });
    expect(screen.getByTestId('k8s-app-precheck-result').textContent).toContain(
      'batch/jobs OK',
    );

    fireEvent.click(nextStepBtn);
    expect(screen.getByTestId('k8s-app-step-2')).toBeTruthy();

    expect(screen.getByText('Master 固定单 Pod')).toBeTruthy();
    expect(screen.queryByText('Checkpoint PVC')).toBeNull();
    expect(screen.getByTestId('k8s-app-event-channel-section')).toBeTruthy();
    expect(screen.getByTestId('k8s-app-event-channel-toggle')).toBeChecked();
    expect(screen.getByTestId('k8s-app-stx-callback-url')).toBeTruthy();
    expect(screen.getByTestId('k8s-app-expose-nodeport-section')).toBeTruthy();
    expect(
      screen.getByTestId('k8s-app-expose-nodeport-toggle'),
    ).toBeChecked();
    expect(
      screen.getByText(zh.cluster.k8s.appExposeMasterNodePortSummary),
    ).toBeInTheDocument();
    const nodePortHelpBtn = screen.getByRole('button', {
      name: `${zh.cluster.k8s.appExposeMasterNodePortLabel} 说明`,
    });
    fireEvent.click(nodePortHelpBtn);
    expect(await screen.findByText(/不开启时：/)).toBeInTheDocument();
    expect(screen.getByText(/开启后：/)).toBeInTheDocument();
    expect(screen.getByText('外部模式 · 自动发布 NodePort')).toBeTruthy();
    expect(screen.getByTestId('k8s-app-proxy-derived-memory').textContent).toContain('MB');
    expect(screen.getByTestId('k8s-app-master-heap-hint').textContent).toContain(
      'Xms = Xmx = 1536 MB · 堆外 512 MB',
    );
    expect(screen.getByTestId('k8s-app-worker-heap-hint').textContent).toContain(
      'Xms = Xmx = 1536 MB · 堆外 512 MB',
    );

    fireEvent.change(screen.getByTestId('k8s-app-proxy-port'), {
      target: {value: '31808'},
    });
    expect(
      screen.getByTestId('k8s-app-proxy-port-linkage-hint').textContent,
    ).toContain('31808');

    fireEvent.click(screen.getByTestId('k8s-app-advanced-toggle'));
    expect(
      screen.getByText(zh.cluster.k8s.appExternalCmOptionalLabel),
    ).toBeInTheDocument();
    expect(
      screen.getByText(zh.cluster.k8s.appExternalCmHint),
    ).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('k8s-app-external-cm-help'));
    expect(
      await screen.findByText(/hazelcast-worker\.yaml/),
    ).toBeInTheDocument();

    const extCmInput = screen.getByTestId('k8s-app-external-cm-input');
    expect(extCmInput).toHaveAttribute('role', 'combobox');
    fireEvent.focus(extCmInput);
    expect(
      screen.getByRole('option', {
        name: zh.cluster.k8s.appExternalCmAutoFallback,
      }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('option', {name: 'team-seatunnel-cfg'}),
    ).toBeInTheDocument();
    expect(screen.queryByRole('option', {name: 'kube-root-ca.crt'})).toBeNull();
    expect(
      screen.queryByRole('option', {name: 'stx-app-cfg-app-tpl-1'}),
    ).toBeNull();
    expect(
      screen.queryByRole('option', {name: 'stx-app-runtime-app-tpl-1'}),
    ).toBeNull();
    expect(
      screen.queryByRole('option', {name: 'legacy-job-runtime'}),
    ).toBeNull();
    fireEvent.keyDown(extCmInput, {key: 'Escape'});

    const submitBtn = screen.getByTestId('k8s-app-submit-btn');
    fireEvent.click(submitBtn);
    await waitFor(() => {
      expect(createK8sApplicationTemplate).toHaveBeenCalledWith(
        expect.objectContaining({
          name: 'app-tpl-1',
          host_id: 7,
          access_mode: 'external',
          service_account: 'seatunnel-application',
          image: 'apache/seatunnel:3.1.0',
          image_pull_strategy: 'auto',
          java_proxy_mode: 'managed',
          java_proxy_port: 31808,
          java_proxy_node_port: 31808,
          java_proxy_jvm_opts: '-Xmx512m',
          active_deadline_seconds: undefined,
          retention_seconds: 86400,
          startup_timeout_millis: 120000,
          master_http_port: 0,
          image_pull_policy: 'IfNotPresent',
          enable_event_channel: true,
          enable_hazelcast_rest_v1: true,
          expose_master_node_port: true,
        }),
      );
      expect(onSuccess).toHaveBeenCalled();
    });
  });

  it('SettingsSidebarPanel supports two-level execution mode cascade, direct template defaults without pollution, and single unified scroll container', async () => {
    const onAppOverridesChange = vi.fn();
    const onExecutionModeChange = vi.fn();
    const onClusterChange = vi.fn();
    const clusters: ClusterInfo[] = [
      {
        id: 10,
        name: 'app-template-prod',
        description: '',
        deployment_mode: DeploymentMode.SEPARATED,
        infra_type: 'kubernetes_application_template',
        k8s_namespace: 'seatunnel-app',
        version: '3.0.0',
        status: ClusterStatus.RUNNING,
        install_dir: '',
        config: {
          kubernetes_application: {
            worker_count: 3,
            worker_slots: 4,
            worker_memory_mb: 4096,
            worker_cpu_cores: 2,
            master_memory_mb: 2048,
            active_deadline_seconds: 0,
          },
        },
        node_count: 0,
        created_at: '',
        updated_at: '',
      },
      {
        id: 14,
        name: 'k8s-session-prod',
        description: '',
        deployment_mode: DeploymentMode.SEPARATED,
        infra_type: 'kubernetes_session',
        k8s_namespace: 'seatunnel-sess',
        version: '2.3.13',
        status: ClusterStatus.RUNNING,
        install_dir: '',
        config: {},
        node_count: 2,
        created_at: '',
        updated_at: '',
      },
      {
        id: 99,
        name: 'ephemeral-run-1',
        description: '',
        deployment_mode: DeploymentMode.SEPARATED,
        infra_type: 'kubernetes_application_instance',
        auto_registered: true,
        parent_cluster_id: 10,
        version: '3.0.0',
        status: ClusterStatus.RUNNING,
        install_dir: '',
        config: {},
        node_count: 1,
        created_at: '',
        updated_at: '',
      },
    ];

    function Harness() {
      const [mode, setMode] = useState<'cluster' | 'local'>('cluster');
      const [clusterId, setClusterId] = useState('10');
      const [overrides, setOverrides] = useState<Record<string, unknown> | null>(
        null,
      );
      return (
        <SettingsSidebarPanel
          executionMode={mode}
          clusterId={clusterId}
          clusters={clusters}
          detectedVariables={[]}
          customVariableRows={[]}
          appOverrides={overrides}
          onAppOverridesChange={(next) => {
            onAppOverridesChange(next);
            setOverrides(next);
          }}
          onExecutionModeChange={(next) => {
            onExecutionModeChange(next);
            setMode(next);
          }}
          onClusterChange={(next) => {
            onClusterChange(next);
            setClusterId(next);
          }}
          onOpenCreateCustomVariable={() => undefined}
          onOpenEditCustomVariable={() => undefined}
          onDeleteCustomVariable={() => undefined}
          onCopyCustomVariableReference={() => undefined}
          onCopyCustomVariableValue={() => undefined}
        />
      );
    }

    wrap(<Harness />);

    const scrollContainer = screen.getByTestId('sync-settings-scroll-container');
    expect(scrollContainer).toHaveClass('overflow-y-auto');
    expect(screen.getByRole('region', {name: '任务高级属性'})).toHaveClass(
      'shrink-0',
    );
    expect(screen.getByRole('region', {name: '运行高级属性'})).toHaveClass(
      'shrink-0',
    );
    expect(screen.queryByText('ephemeral-run-1')).toBeNull();
    expect(
      screen.getByLabelText(zh.workbenchStudio.targetAppTemplate),
    ).toHaveValue(
      `app-template-prod · seatunnel-app · v3.0.0 · ${zh.cluster.defaultBadge} · ${zh.workbenchStudio.unsetEnv}`,
    );

    expect(screen.getByTestId('sync-app-overrides-section')).toBeTruthy();
    fireEvent.click(screen.getByTestId('sync-app-overrides-trigger'));

    const workerCountInput = screen.getByTestId('sync-app-override-worker-count');
    const workerSlotsInput = screen.getByTestId('sync-app-override-worker-slots');
    const workerMemInput = screen.getByTestId('sync-app-override-worker-memory');
    const workerCpuInput = screen.getByTestId('sync-app-override-worker-cpu');
    const masterMemInput = screen.getByTestId('sync-app-override-master-memory');
    const deadlineInput = screen.getByTestId('sync-app-override-deadline');

    expect(workerCountInput).toHaveValue(3);
    expect(workerSlotsInput).toHaveValue(4);
    expect(workerMemInput).toHaveValue(4096);
    expect(workerCpuInput).toHaveValue(2);
    expect(masterMemInput).toHaveValue(2048);
    expect(deadlineInput).toHaveValue(null);
    expect(deadlineInput).toHaveAttribute(
      'placeholder',
      zh.workbenchStudio.appOverrideUnlimited,
    );
    expect(workerSlotsInput).toHaveAttribute('data-overridden', 'false');
    expect(onAppOverridesChange).not.toHaveBeenCalled();

    fireEvent.change(workerSlotsInput, {target: {value: '8'}});
    expect(onAppOverridesChange).toHaveBeenLastCalledWith({worker_slots: 8});
    expect(workerSlotsInput).toHaveAttribute('data-overridden', 'true');
    expect(screen.getByTestId('sync-app-overrides-reset')).toBeInTheDocument();

    fireEvent.change(workerSlotsInput, {target: {value: '4'}});
    expect(onAppOverridesChange).toHaveBeenLastCalledWith(null);
    expect(workerSlotsInput).toHaveAttribute('data-overridden', 'false');
    expect(screen.queryByTestId('sync-app-overrides-reset')).toBeNull();

    fireEvent.change(workerMemInput, {target: {value: '8192'}});
    fireEvent.click(screen.getByTestId('sync-app-overrides-reset'));
    expect(onAppOverridesChange).toHaveBeenLastCalledWith(null);
    expect(workerMemInput).toHaveValue(4096);

    fireEvent.change(workerCountInput, {target: {value: '5'}});
    const modeTrigger = screen.getByTestId('sync-execution-mode-select');
    fireEvent.keyDown(modeTrigger, {key: 'ArrowDown'});
    fireEvent.click(
      await screen.findByRole('option', {
        name: `${zh.workbenchStudio.modeK8sSession} · 1`,
      }),
    );
    expect(onClusterChange).toHaveBeenLastCalledWith('14');
    expect(onAppOverridesChange).toHaveBeenLastCalledWith(null);
    expect(
      screen.getByLabelText(zh.workbenchStudio.targetK8sSessionCluster),
    ).toHaveValue(
      `k8s-session-prod · seatunnel-sess · v2.3.13 · ${zh.cluster.defaultBadge} · ${zh.workbenchStudio.unsetEnv}`,
    );
    expect(screen.queryByTestId('sync-app-overrides-section')).toBeNull();

    fireEvent.keyDown(screen.getByTestId('sync-execution-mode-select'), {
      key: 'ArrowDown',
    });
    fireEvent.click(
      await screen.findByRole('option', {name: zh.workbenchStudio.localMode}),
    );
    expect(onExecutionModeChange).toHaveBeenLastCalledWith('local');
    expect(
      screen.queryByLabelText(zh.workbenchStudio.targetK8sSessionCluster),
    ).toBeNull();
  });

  it('JobDetailDialog displays Application metadata, ephemeral cluster link, and K8s events tab', async () => {
    const job = {
      id: 501,
      task_id: 12,
      task_version: 1,
      run_type: 'run',
      platform_job_id: 'stx-501',
      engine_job_id: '9001',
      status: 'running',
      submit_spec: {
        execution_backend: 'kubernetes_application',
        application_id: 'seatunnel-app-501',
        ephemeral_cluster_id: 88,
        cluster_id: 10,
        namespace: 'seatunnel',
      },
      result_preview: {},
      error_message: '',
      created_by: 1,
      created_at: '2026-11-27T12:00:00Z',
      updated_at: '2026-11-27T12:00:00Z',
    } as unknown as SyncJobInstance;

    const onOpenChange = vi.fn();
    wrap(
      <JobDetailDialog
        job={job}
        open
        onOpenChange={onOpenChange}
        tab='k8s-events'
        onTabChange={() => undefined}
        actionContext={{
          isAdmin: true,
          isOwner: true,
          canRun: true,
          disableRecover: false,
        }}
        onRecover={() => undefined}
        onCancel={() => undefined}
        onSavepointStop={() => undefined}
        logsSlot={null}
        checkpointSlot={null}
        monacoTheme='vs'
      />,
    );

    expect(screen.getByTestId('job-detail-tab-k8s-events')).toBeTruthy();
    expect(
      screen.getByTestId('job-detail-ephemeral-cluster-link'),
    ).toHaveTextContent('#88');

    await waitFor(() => {
      expect(getJobK8sEvents).toHaveBeenCalledWith(501);
      expect(screen.getByText('Successfully assigned pod')).toBeTruthy();
    });

    fireEvent.click(screen.getByTestId('job-detail-ephemeral-cluster-link'));
    expect(mockPush).toHaveBeenCalledWith('/clusters/88');
  });

  it('derives version-aware master_http_port (3.1.0->0 vs >3.1.0->8080) and serializes official K8s Application advanced groups', async () => {
    const onSuccess = vi.fn();
    wrap(
      <K8sAppTemplateDialog
        open
        onOpenChange={() => undefined}
        onSuccess={onSuccess}
      />,
    );

    await waitFor(() => {
      expect(getHostsSafe).toHaveBeenCalled();
    });

    fireEvent.change(screen.getByTestId('k8s-app-name-input'), {
      target: {value: 'app-tpl-adv'},
    });
    const imageInput = screen.getByTestId('mock-k8s-image-input');
    fireEvent.change(imageInput, {target: {value: 'apache/seatunnel:3.1.1'}});
    fireEvent.click(screen.getByTestId('k8s-app-next-step-btn'));

    expect(screen.getByTestId('k8s-app-master-http-port-input')).toHaveValue(8080);

    fireEvent.click(screen.getByTestId('k8s-app-prev-step-btn'));
    fireEvent.change(screen.getByTestId('mock-k8s-image-input'), {
      target: {value: 'apache/seatunnel:3.2.0'},
    });
    fireEvent.click(screen.getByTestId('k8s-app-next-step-btn'));

    expect(screen.getByTestId('k8s-app-master-http-port-input')).toHaveValue(8080);

    fireEvent.click(screen.getByTestId('k8s-app-prev-step-btn'));
    fireEvent.change(screen.getByTestId('mock-k8s-image-input'), {
      target: {value: 'apache/seatunnel:3.1.0'},
    });
    fireEvent.click(screen.getByTestId('k8s-app-next-step-btn'));

    expect(screen.getByTestId('k8s-app-master-http-port-input')).toHaveValue(0);
    expect(screen.getByTestId('k8s-app-master-http-31-hint')).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('k8s-app-advanced-toggle'));

    const restV1Toggle = screen.getByTestId('k8s-app-rest-v1-toggle');
    expect(restV1Toggle).toBeChecked();
    expect(screen.getByText(zh.cluster.k8s.appEnableRestV1Hint)).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('k8s-app-rest-v1-help'));
    expect(
      await screen.findByText(/hazelcast-master\.yaml/),
    ).toBeInTheDocument();
    expect(
      screen.getByText(/仅限集群内 Headless Service 访问/),
    ).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('k8s-app-prev-step-btn'));
    fireEvent.change(screen.getByTestId('mock-k8s-image-input'), {
      target: {value: 'apache/seatunnel:3.1.1'},
    });
    fireEvent.click(screen.getByTestId('k8s-app-next-step-btn'));
    expect(screen.getByTestId('k8s-app-master-http-port-input')).toHaveValue(8080);
    expect(screen.queryByTestId('k8s-app-rest-v1-toggle')).toBeNull();

    fireEvent.click(screen.getByTestId('k8s-app-prev-step-btn'));
    fireEvent.change(screen.getByTestId('mock-k8s-image-input'), {
      target: {value: 'apache/seatunnel:3.1.0'},
    });
    fireEvent.click(screen.getByTestId('k8s-app-next-step-btn'));
    expect(screen.getByTestId('k8s-app-rest-v1-toggle')).toBeChecked();

    expect(screen.getByTestId('k8s-app-retention-input')).toHaveValue(86400);
    expect(
      screen.getByText(zh.cluster.k8s.appRetentionLabel),
    ).toBeInTheDocument();
    expect(screen.getByTestId('k8s-app-startup-timeout-input')).toHaveValue(120000);

    fireEvent.change(screen.getByTestId('k8s-app-checkpoint-pvc-input'), {
      target: {value: 'seatunnel-ckpt-pvc'},
    });
    fireEvent.change(screen.getByTestId('k8s-app-stx-callback-url'), {
      target: {value: 'http://stx.stx-system.svc.cluster.local:17800'},
    });
    fireEvent.click(screen.getByTestId('k8s-app-rest-v1-toggle'));
    expect(screen.getByTestId('k8s-app-rest-v1-toggle')).not.toBeChecked();
    fireEvent.click(screen.getByTestId('k8s-app-rest-v1-toggle'));
    expect(screen.getByTestId('k8s-app-rest-v1-toggle')).toBeChecked();

    fireEvent.click(screen.getByTestId('k8s-app-adv-scheduling-toggle'));
    fireEvent.click(screen.getByRole('button', {name: 'Always'}));
    const extraPullSecretsInput = screen.getByTestId(
      'k8s-app-extra-pull-secrets',
    );
    fireEvent.change(extraPullSecretsInput, {
      target: {value: 'reg-a'},
    });
    fireEvent.keyDown(extraPullSecretsInput, {key: 'Enter'});
    fireEvent.change(extraPullSecretsInput, {
      target: {value: 'reg-b'},
    });
    fireEvent.keyDown(extraPullSecretsInput, {key: 'Enter'});
    expect(
      screen.getByTestId('k8s-app-extra-pull-secrets-chip-reg-a'),
    ).toBeInTheDocument();
    expect(
      screen.getByTestId('k8s-app-extra-pull-secrets-chip-reg-b'),
    ).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('k8s-split-node-scheduling-toggle'));
    const masterSelInput = screen.getByTestId('k8s-master-node-selector');
    fireEvent.change(masterSelInput, {target: {value: 'role=master'}});
    fireEvent.keyDown(masterSelInput, {key: 'Enter'});
    const workerSelInput = screen.getByTestId('k8s-worker-node-selector');
    fireEvent.change(workerSelInput, {target: {value: 'role=worker'}});
    fireEvent.keyDown(workerSelInput, {key: 'Enter'});
    fireEvent.click(screen.getByTestId('k8s-tolerations-toggle'));
    fireEvent.click(screen.getByTestId('k8s-master-tolerations-add'));
    fireEvent.change(screen.getByTestId('k8s-master-tolerations-key-0'), {
      target: {value: 'dedicated'},
    });
    fireEvent.change(screen.getByTestId('k8s-master-tolerations-value-0'), {
      target: {value: 'seatunnel'},
    });
    fireEvent.change(screen.getByTestId('k8s-app-master-labels'), {
      target: {value: 'team=platform'},
    });

    fireEvent.click(screen.getByTestId('k8s-app-adv-mounts-toggle'));
    expect(
      screen.getByText(zh.cluster.k8s.appExtraConfigMapsLabel),
    ).toBeInTheDocument();
    expect(
      screen.getByText(zh.cluster.k8s.appExtraConfigMapsHint),
    ).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('k8s-app-extra-configmaps-help'));
    expect(await screen.findByText(/core-site\.xml/)).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('k8s-app-env-add'));
    fireEvent.change(screen.getByTestId('k8s-app-env-name-0'), {
      target: {value: 'DB_PASS'},
    });
    fireEvent.click(
      screen.getByRole('button', {name: zh.cluster.k8s.appEnvTypeSecret}),
    );
    fireEvent.change(screen.getByTestId('k8s-app-env-ref-0'), {
      target: {value: 'db-creds'},
    });
    fireEvent.change(screen.getByTestId('k8s-app-env-key-0'), {
      target: {value: 'password'},
    });
    fireEvent.change(screen.getByTestId('k8s-app-env-from-configmap'), {
      target: {value: 'global-env-cm'},
    });
    fireEvent.click(screen.getByTestId('k8s-app-extra-cm-add'));
    fireEvent.change(screen.getByTestId('k8s-app-extra-cm-entry-0'), {
      target: {value: 'bad_entry'},
    });
    expect(screen.getByTestId('k8s-app-extra-cm-invalid-0')).toBeInTheDocument();
    expect(screen.getByTestId('k8s-app-submit-btn')).toBeDisabled();

    fireEvent.change(screen.getByTestId('k8s-app-extra-cm-entry-0'), {
      target: {value: 'custom-props'},
    });
    expect(screen.queryByTestId('k8s-app-extra-cm-invalid-0')).toBeNull();
    fireEvent.change(screen.getByTestId('k8s-app-extra-cm-ref-0'), {
      target: {value: 'custom-props-cm'},
    });
    fireEvent.change(screen.getByTestId('k8s-app-extra-cm-mounts-0'), {
      target: {value: 'app.properties=/opt/seatunnel/config/app.properties'},
    });
    fireEvent.click(
      screen.getByRole('button', {name: zh.cluster.k8s.appSecretModeExtraData}),
    );
    fireEvent.change(screen.getByTestId('k8s-app-extra-secret-data'), {
      target: {value: 'api.key=s3cr3t'},
    });

    fireEvent.click(screen.getByTestId('k8s-app-submit-btn'));
    await waitFor(() => {
      expect(createK8sApplicationTemplate).toHaveBeenCalledWith(
        expect.objectContaining({
          name: 'app-tpl-adv',
          master_http_port: 0,
          enable_hazelcast_rest_v1: true,
          retention_seconds: 86400,
          startup_timeout_millis: 120000,
          checkpoint_pvc: 'seatunnel-ckpt-pvc',
          enable_event_channel: true,
          stx_callback_url: 'http://stx.stx-system.svc.cluster.local:17800',
          image_pull_policy: 'Always',
          image_pull_secrets: ['reg-a', 'reg-b'],
          master_node_selector: {role: 'master'},
          worker_node_selector: {role: 'worker'},
          master_tolerations: [
            {key: 'dedicated', operator: 'Equal', value: 'seatunnel', effect: 'NoSchedule'},
          ],
          master_labels: {team: 'platform'},
          env: [{name: 'DB_PASS', secret_ref: 'db-creds', key: 'password'}],
          env_from: [{source: 'configmap', name: 'global-env-cm'}],
          extra_configmaps: [
            {
              entry: 'custom-props',
              ref: 'custom-props-cm',
              mount_paths: {
                'app.properties': '/opt/seatunnel/config/app.properties',
              },
            },
          ],
          extra_secret_data: {'api.key': 's3cr3t'},
        }),
      );
      expect(onSuccess).toHaveBeenCalled();
    });
  });

  it('K8sAppTemplateDialog preserves explicit false enable_hazelcast_rest_v1 when editing 3.1.0 template', async () => {
    const onSuccess = vi.fn();
    wrap(
      <K8sAppTemplateDialog
        open
        template={{
          id: 91,
          name: 'app-edit-31',
          cluster_code: 'appedit31',
          description: '',
          deployment_mode: DeploymentMode.SEPARATED,
          status: ClusterStatus.RUNNING,
          infra_type: 'kubernetes_application_template',
          k8s_host_id: 7,
          k8s_namespace: 'seatunnel',
          version: '3.1.0',
          install_dir: '',
          node_count: 0,
          created_at: '',
          updated_at: '',
          config: {
            kubernetes_application: {
              host_id: 7,
              namespace: 'seatunnel',
              image: 'apache/seatunnel:3.1.0',
              service_account: 'seatunnel-application',
              master_http_port: 0,
              enable_hazelcast_rest_v1: false,
            },
          },
        }}
        onOpenChange={() => undefined}
        onSuccess={onSuccess}
      />,
    );

    await waitFor(() => {
      expect(getHostsSafe).toHaveBeenCalled();
    });
    fireEvent.click(screen.getByTestId('k8s-app-step-tab-2'));
    fireEvent.click(screen.getByTestId('k8s-app-advanced-toggle'));
    expect(screen.getByTestId('k8s-app-rest-v1-toggle')).not.toBeChecked();
  });

  it('K8sAppTemplateDialog defaults temporary NodePort to checked in external mode, allows unchecking, and syncs on host switch until manually changed', async () => {
    const onSuccess = vi.fn();
    getHostsSafe.mockResolvedValueOnce({
      success: true,
      data: {
        total: 2,
        hosts: [
          {
            id: 7,
            name: 'k8s-prod-host',
            host_type: HostType.KUBERNETES,
            status: HostStatus.CONNECTED,
            k8s_namespace: 'seatunnel',
            k8s_access_mode: 'external',
          },
          {
            id: 8,
            name: 'k8s-incluster-host',
            host_type: HostType.KUBERNETES,
            status: HostStatus.CONNECTED,
            k8s_namespace: 'seatunnel',
            k8s_access_mode: 'in_cluster',
          },
        ],
      },
    });
    const {unmount} = wrap(
      <K8sAppTemplateDialog
        open
        onOpenChange={() => undefined}
        onSuccess={onSuccess}
      />,
    );

    await waitFor(() => {
      expect(getHostsSafe).toHaveBeenCalled();
      expect(screen.getByTestId('k8s-app-sa-suggestions')).toBeTruthy();
    });
    fireEvent.change(screen.getByTestId('k8s-app-name-input'), {
      target: {value: 'app-ext-np'},
    });
    fireEvent.change(screen.getByTestId('mock-k8s-image-input'), {
      target: {value: 'apache/seatunnel:3.1.0'},
    });
    fireEvent.change(screen.getByTestId('k8s-app-sa-input'), {
      target: {value: 'seatunnel-application'},
    });
    fireEvent.click(screen.getByTestId('k8s-app-next-step-btn'));

    const toggle = screen.getByTestId('k8s-app-expose-nodeport-toggle');
    expect(toggle).toBeChecked();
    fireEvent.click(toggle);
    expect(toggle).not.toBeChecked();

    fireEvent.click(screen.getByTestId('k8s-app-submit-btn'));
    await waitFor(() => {
      expect(createK8sApplicationTemplate).toHaveBeenCalledWith(
        expect.objectContaining({
          name: 'app-ext-np',
          access_mode: 'external',
          expose_master_node_port: false,
        }),
      );
    });
    unmount();

    createK8sApplicationTemplate.mockClear();
    getHostsSafe.mockResolvedValueOnce({
      success: true,
      data: {
        total: 1,
        hosts: [
          {
            id: 8,
            name: 'k8s-incluster-host',
            host_type: HostType.KUBERNETES,
            status: HostStatus.CONNECTED,
            k8s_namespace: 'seatunnel',
            k8s_access_mode: 'in_cluster',
          },
        ],
      },
    });
    wrap(
      <K8sAppTemplateDialog
        open
        onOpenChange={() => undefined}
        onSuccess={onSuccess}
      />,
    );
    await waitFor(() => {
      expect(screen.getByTestId('k8s-app-name-input')).toBeTruthy();
      expect(screen.getByTestId('k8s-app-sa-suggestions')).toBeTruthy();
    });
    fireEvent.change(screen.getByTestId('k8s-app-name-input'), {
      target: {value: 'app-incluster-np'},
    });
    fireEvent.change(screen.getByTestId('mock-k8s-image-input'), {
      target: {value: 'apache/seatunnel:3.1.0'},
    });
    fireEvent.change(screen.getByTestId('k8s-app-sa-input'), {
      target: {value: 'seatunnel-application'},
    });
    fireEvent.click(screen.getByTestId('k8s-app-next-step-btn'));
    expect(screen.queryByTestId('k8s-app-expose-nodeport-section')).toBeNull();
    fireEvent.click(screen.getByTestId('k8s-app-submit-btn'));
    await waitFor(() => {
      expect(createK8sApplicationTemplate).toHaveBeenCalledWith(
        expect.objectContaining({
          name: 'app-incluster-np',
          access_mode: 'in_cluster',
          expose_master_node_port: false,
        }),
      );
    });
  });

  it('K8sAppTemplateDialog syncs default NodePort on host switch until user manually edits', async () => {
    getHostsSafe.mockResolvedValueOnce({
      success: true,
      data: {
        total: 2,
        hosts: [
          {
            id: 7,
            name: 'k8s-prod-host',
            environment: 'prod',
            host_type: HostType.KUBERNETES,
            status: HostStatus.CONNECTED,
            k8s_namespace: 'seatunnel',
            k8s_access_mode: 'external',
          },
          {
            id: 8,
            name: 'k8s-incluster-host',
            environment: 'test',
            host_type: HostType.KUBERNETES,
            status: HostStatus.CONNECTED,
            k8s_namespace: 'seatunnel',
            k8s_access_mode: 'in_cluster',
          },
        ],
      },
    });
    wrap(
      <K8sAppTemplateDialog
        open
        onOpenChange={() => undefined}
        onSuccess={() => undefined}
      />,
    );

    await waitFor(() => {
      expect(screen.getByTestId('k8s-app-sa-suggestions')).toBeTruthy();
    });
    fireEvent.change(screen.getByTestId('k8s-app-name-input'), {
      target: {value: 'app-host-switch'},
    });
    fireEvent.change(screen.getByTestId('mock-k8s-image-input'), {
      target: {value: 'apache/seatunnel:3.1.0'},
    });
    fireEvent.change(screen.getByTestId('k8s-app-sa-input'), {
      target: {value: 'seatunnel-application'},
    });

    const hostTrigger = screen.getByRole('combobox', {
      name: zh.cluster.k8s.targetHost,
    });
    expect(
      screen.getByRole('combobox', {
        name: zh.workbenchStudio.clusterEnvironment,
      }),
    ).toHaveTextContent(zh.workbenchStudio.production);
    fireEvent.click(hostTrigger);
    fireEvent.click(
      await screen.findByRole('option', {
        name: `${zh.workbenchStudio.testEnv} · k8s-incluster-host (seatunnel)`,
      }),
    );

    expect(
      screen.getByRole('combobox', {
        name: zh.workbenchStudio.clusterEnvironment,
      }),
    ).toHaveTextContent(zh.workbenchStudio.testEnv);
    fireEvent.click(screen.getByTestId('k8s-app-next-step-btn'));
    expect(screen.queryByTestId('k8s-app-expose-nodeport-section')).toBeNull();

    fireEvent.click(screen.getByTestId('k8s-app-prev-step-btn'));
    fireEvent.click(
      screen.getByRole('combobox', {name: zh.cluster.k8s.targetHost}),
    );
    fireEvent.click(
      await screen.findByRole('option', {
        name: `${zh.workbenchStudio.production} · k8s-prod-host (seatunnel)`,
      }),
    );

    fireEvent.click(screen.getByTestId('k8s-app-next-step-btn'));
    const toggle = screen.getByTestId('k8s-app-expose-nodeport-toggle');
    expect(toggle).toBeChecked();

    fireEvent.click(toggle);
    expect(toggle).not.toBeChecked();

    fireEvent.click(screen.getByTestId('k8s-app-prev-step-btn'));
    fireEvent.click(
      screen.getByRole('combobox', {name: zh.cluster.k8s.targetHost}),
    );
    fireEvent.click(
      await screen.findByRole('option', {
        name: `${zh.workbenchStudio.testEnv} · k8s-incluster-host (seatunnel)`,
      }),
    );
    fireEvent.click(
      screen.getByRole('combobox', {name: zh.cluster.k8s.targetHost}),
    );
    fireEvent.click(
      await screen.findByRole('option', {
        name: `${zh.workbenchStudio.production} · k8s-prod-host (seatunnel)`,
      }),
    );

    fireEvent.click(screen.getByTestId('k8s-app-next-step-btn'));
    expect(screen.getByTestId('k8s-app-expose-nodeport-toggle')).not.toBeChecked();
  });

  it('K8sAppTemplateDialog wires K8sResourceCombobox across all 6 resource fields and falls back on minimal RBAC rejection', async () => {
    listK8sNamespaceObjects.mockImplementation(
      async (_hostId: number, _ns: string, kind: string) => {
        if (kind === 'serviceaccounts') {
          return ['seatunnel-application', 'team-runner'];
        }
        if (kind === 'configmaps') {
          return ['team-engine-cm', 'hadoop-conf-cm'];
        }
        if (kind === 'secrets') {
          return ['harbor-pull-secret'];
        }
        if (kind === 'all_secrets') {
          return ['db-password-secret', 'kafka-sasl-secret'];
        }
        if (kind === 'pvcs') {
          return ['shared-ckpt-pvc'];
        }
        return [];
      },
    );

    const {unmount} = wrap(
      <K8sAppTemplateDialog
        open
        onOpenChange={() => undefined}
        onSuccess={() => undefined}
      />,
    );

    await waitFor(() => {
      expect(screen.getByTestId('k8s-app-sa-suggestions')).toBeTruthy();
    });

    const nsCombo = screen.getByTestId('k8s-app-namespace-input');
    expect(nsCombo).toHaveAttribute('role', 'combobox');
    fireEvent.focus(nsCombo);
    expect(screen.getByRole('option', {name: 'analytics'})).toBeInTheDocument();
    fireEvent.change(nsCombo, {target: {value: 'seatunnel-custom'}});
    expect(
      screen.getByRole('option', {name: '使用自定义值: seatunnel-custom'}),
    ).toBeInTheDocument();
    fireEvent.click(
      screen.getByRole('option', {name: '使用自定义值: seatunnel-custom'}),
    );
    expect(nsCombo).toHaveValue('seatunnel-custom');
    fireEvent.change(nsCombo, {target: {value: 'seatunnel'}});
    fireEvent.click(screen.getByRole('option', {name: 'seatunnel'}));

    const saCombo = screen.getByTestId('k8s-app-sa-input');
    expect(saCombo).toHaveAttribute('role', 'combobox');
    fireEvent.focus(saCombo);
    expect(screen.getByRole('option', {name: 'team-runner'})).toBeInTheDocument();
    fireEvent.click(screen.getByRole('option', {name: 'team-runner'}));
    expect(saCombo).toHaveValue('team-runner');

    fireEvent.change(screen.getByTestId('k8s-app-name-input'), {
      target: {value: 'combo-tpl'},
    });
    fireEvent.change(screen.getByTestId('mock-k8s-image-input'), {
      target: {value: 'apache/seatunnel:3.1.0'},
    });
    fireEvent.click(screen.getByTestId('k8s-app-next-step-btn'));
    fireEvent.click(screen.getByTestId('k8s-app-advanced-toggle'));

    const pvcCombo = screen.getByTestId('k8s-app-checkpoint-pvc-input');
    expect(pvcCombo).toHaveAttribute('role', 'combobox');
    fireEvent.focus(pvcCombo);
    fireEvent.click(screen.getByRole('option', {name: 'shared-ckpt-pvc'}));
    expect(pvcCombo).toHaveValue('shared-ckpt-pvc');

    fireEvent.click(screen.getByTestId('k8s-app-adv-scheduling-toggle'));
    const pullInput = screen.getByTestId('k8s-app-extra-pull-secrets');
    fireEvent.focus(pullInput);
    fireEvent.click(screen.getByRole('option', {name: 'harbor-pull-secret'}));
    expect(
      screen.getByTestId('k8s-app-extra-pull-secrets-chip-harbor-pull-secret'),
    ).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('k8s-app-adv-mounts-toggle'));
    fireEvent.click(screen.getByTestId('k8s-app-env-add'));
    fireEvent.click(
      screen.getByRole('button', {name: zh.cluster.k8s.appEnvTypeSecret}),
    );
    const envRefCombo = screen.getByTestId('k8s-app-env-ref-0');
    expect(envRefCombo).toHaveAttribute('role', 'combobox');
    fireEvent.focus(envRefCombo);
    fireEvent.click(screen.getByRole('option', {name: 'db-password-secret'}));
    expect(envRefCombo).toHaveValue('db-password-secret');

    fireEvent.click(screen.getByTestId('k8s-app-extra-cm-add'));
    const extraCmCombo = screen.getByTestId('k8s-app-extra-cm-ref-0');
    expect(extraCmCombo).toHaveAttribute('role', 'combobox');
    fireEvent.focus(extraCmCombo);
    fireEvent.click(screen.getByRole('option', {name: 'hadoop-conf-cm'}));
    expect(extraCmCombo).toHaveValue('hadoop-conf-cm');
    unmount();

    listK8sNamespaces.mockRejectedValueOnce(new Error('403 forbidden'));
    listK8sNamespaceObjects.mockRejectedValue(new Error('403 forbidden'));
    wrap(
      <K8sAppTemplateDialog
        open
        onOpenChange={() => undefined}
        onSuccess={() => undefined}
      />,
    );

    await waitFor(() => {
      expect(getHostsSafe).toHaveBeenCalled();
    });
    const fallbackNs = screen.getByTestId('k8s-app-namespace-input');
    expect(fallbackNs).not.toHaveAttribute('role', 'combobox');
    fireEvent.change(fallbackNs, {target: {value: 'manual-ns'}});
    expect(fallbackNs).toHaveValue('manual-ns');
  });

  it('K8sAppTemplateDialog splits precheck into control-plane & engine columns with in-place remediation, clears stale submitError, and recovers from host_not_found', async () => {
    getHostsSafe.mockResolvedValue({
      success: true,
      data: {
        total: 1,
        hosts: [
          {
            id: 9,
            name: 'local',
            host_type: HostType.KUBERNETES,
            status: HostStatus.CONNECTED,
            k8s_auth_mode: 'in_cluster',
            k8s_access_mode: 'in_cluster',
            k8s_namespace: 'seatunnel-dev',
          },
        ],
      },
    });
    getLocalClusterSafe.mockResolvedValue({
      available: true,
      namespace: 'stx',
      service_account: 'stx',
      target_namespaces: ['seatunnel-dev'],
      host_id: 9,
      host_name: 'local',
      dismissed: false,
    });
    listK8sNamespaces.mockResolvedValue(['seatunnel-dev']);
    listK8sNamespaceObjects.mockImplementation(
      async (_hostId: number, _ns: string, kind: string) => {
        if (kind === 'serviceaccounts') {
          return ['default', 'stx', 'stx-manager', 'seatunnel-application'];
        }
        return [];
      },
    );
    k8sApplicationPrecheck.mockResolvedValueOnce({
      passed: false,
      control_plane_ns: 'stx',
      control_plane_sa: 'stx',
      items: [
        {name: 'api_connectivity', level: 'info', passed: true, message: 'API reachable'},
        {
          name: 'rbac_app_submit',
          level: 'warning',
          passed: false,
          message: 'STX control-plane lacks batch/jobs',
        },
        {
          name: 'service_account',
          level: 'error',
          passed: false,
          message: 'ServiceAccount seatunnel-application not found',
        },
      ],
    });
    createK8sApplicationTemplate.mockRejectedValueOnce(new Error('old submit failure'));

    const {unmount} = wrap(
      <K8sAppTemplateDialog
        open
        onOpenChange={() => undefined}
        onSuccess={() => undefined}
      />,
    );

    await waitFor(() => {
      expect(screen.getByTestId('k8s-app-sa-suggestions')).toBeInTheDocument();
    });
    expect(screen.getByTestId('k8s-app-sa-suggestions').textContent).not.toContain('stx');

    fireEvent.change(screen.getByTestId('k8s-app-name-input'), {
      target: {value: 'app-local'},
    });
    fireEvent.change(screen.getByTestId('mock-k8s-image-input'), {
      target: {value: 'apache/seatunnel:3.1.0'},
    });
    fireEvent.click(screen.getByTestId('k8s-app-next-step-btn'));
    fireEvent.click(screen.getByTestId('k8s-app-submit-btn'));
    expect(await screen.findByText('old submit failure')).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('k8s-app-prev-step-btn'));
    fireEvent.click(screen.getByTestId('k8s-app-precheck-btn'));

    await waitFor(() => {
      expect(screen.getByTestId('k8s-app-precheck-control-plane')).toBeInTheDocument();
    });
    expect(screen.queryByText('old submit failure')).not.toBeInTheDocument();
    expect(screen.getByTestId('k8s-app-control-plane-identity')).toHaveTextContent('stx / stx');
    expect(screen.getByTestId('k8s-app-engine-identity')).toHaveTextContent(
      'seatunnel-dev / seatunnel-application',
    );
    const cpFix = screen.getByTestId('k8s-app-control-plane-remediation');
    const helmCmd = screen.getByTestId('local-cluster-grant-helm-cmd');
    expect(helmCmd).toHaveTextContent('helm upgrade stx');
    expect(helmCmd).toHaveTextContent('--set rbac.allowApplication=true');
    expect(helmCmd.textContent).not.toContain('stx-manager');
    expect(cpFix).toContainElement(helmCmd);
    expect(screen.queryByTestId('k8s-app-cp-fix-yaml')).not.toBeInTheDocument();
    expect(screen.queryByTestId('k8s-app-host-detail-link')).not.toBeInTheDocument();
    expect(screen.getByTestId('k8s-app-rbac-yaml')).toBeInTheDocument();
    expect(screen.getByTestId('k8s-app-engine-fix-copy-apply')).toBeInTheDocument();

    k8sApplicationPrecheck.mockResolvedValueOnce({
      passed: false,
      items: [
        {
          name: 'host_not_found',
          level: 'error',
          passed: false,
          message: '目标 K8s 主机不存在或已被删除，请刷新后重新选择',
        },
      ],
    });
    getHostsSafe.mockResolvedValueOnce({
      success: true,
      data: {
        total: 1,
        hosts: [
          {
            id: 12,
            name: 'k8s-new',
            host_type: HostType.KUBERNETES,
            status: HostStatus.CONNECTED,
            k8s_auth_mode: 'kubeconfig',
            k8s_access_mode: 'external',
            k8s_namespace: 'seatunnel-new',
          },
        ],
      },
    });
    fireEvent.click(screen.getByTestId('k8s-app-precheck-btn'));
    expect(
      await screen.findByText(zh.cluster.k8s.appPrecheckHostStaleNotice),
    ).toBeInTheDocument();
    unmount();

    getHostsSafe.mockResolvedValueOnce({
      success: true,
      data: {
        total: 1,
        hosts: [
          {
            id: 12,
            name: 'k8s-ext',
            host_type: HostType.KUBERNETES,
            status: HostStatus.CONNECTED,
            k8s_auth_mode: 'kubeconfig',
            k8s_access_mode: 'external',
            k8s_namespace: 'seatunnel-ext',
          },
        ],
      },
    });
    k8sApplicationPrecheck.mockResolvedValueOnce({
      passed: false,
      control_plane_ns: 'seatunnel-ext',
      control_plane_sa: 'ops-stx-mgr',
      items: [
        {name: 'api_connectivity', level: 'info', passed: true, message: 'API reachable'},
        {
          name: 'rbac_app_submit',
          level: 'warning',
          passed: false,
          message: 'lacks batch/jobs',
        },
        {name: 'service_account', level: 'info', passed: true, message: 'SA exists'},
      ],
    });
    wrap(
      <K8sAppTemplateDialog
        open
        onOpenChange={() => undefined}
        onSuccess={() => undefined}
      />,
    );
    await waitFor(() => {
      expect(screen.getByTestId('k8s-app-precheck-btn')).not.toBeDisabled();
    });
    fireEvent.click(screen.getByTestId('k8s-app-precheck-btn'));
    const extFix = await screen.findByTestId('k8s-app-control-plane-remediation');
    expect(screen.getByTestId('k8s-app-control-plane-identity')).toHaveTextContent(
      'seatunnel-ext / ops-stx-mgr',
    );
    expect(extFix).toHaveTextContent('name: ops-stx-mgr-role');
    expect(screen.getByTestId('k8s-app-host-detail-link')).toBeInTheDocument();
  });

  it('passes template_cluster_id when re-running precheck in edit mode so own template name does not conflict', async () => {
    k8sApplicationPrecheck.mockClear();
    wrap(
      <K8sAppTemplateDialog
        open
        onOpenChange={() => undefined}
        template={{
          id: 91,
          name: 'st-dataops-dev',
          cluster_code: 'stdataopsdev',
          description: '',
          deployment_mode: DeploymentMode.SEPARATED,
          status: ClusterStatus.RUNNING,
          infra_type: 'kubernetes_application_template',
          k8s_host_id: 7,
          k8s_namespace: 'seatunnel',
          version: '3.1.0',
          install_dir: '',
          node_count: 0,
          created_at: '',
          updated_at: '',
          config: {
            kubernetes_application: {
              host_id: 7,
              namespace: 'seatunnel',
              image: 'apache/seatunnel:3.1.0',
              service_account: 'seatunnel-application',
              master_http_port: 0,
              enable_hazelcast_rest_v1: false,
            },
          },
        }}
      />,
    );

    await waitFor(() => {
      expect(screen.getByTestId('k8s-app-precheck-btn')).not.toBeDisabled();
    });
    fireEvent.click(screen.getByTestId('k8s-app-precheck-btn'));

    await waitFor(() => {
      expect(k8sApplicationPrecheck).toHaveBeenCalledWith(
        expect.objectContaining({
          host_id: 7,
          name: 'st-dataops-dev',
          template_cluster_id: 91,
        }),
      );
    });
  });

  it('resets host environment filter when K8sAppTemplateDialog closes and reopens', async () => {
    const {rerender} = wrap(
      <K8sAppTemplateDialog
        open
        onOpenChange={() => undefined}
        onSuccess={() => undefined}
      />,
    );

    const filter = await screen.findByRole('combobox', {
      name: zh.workbenchStudio.hostEnvironment,
    });
    expect(filter).toHaveTextContent(zh.workbenchStudio.allHostEnvironments);
    fireEvent.keyDown(filter, {key: 'Enter'});
    fireEvent.click(
      await screen.findByRole('option', {name: zh.workbenchStudio.production}),
    );
    expect(filter).toHaveTextContent(zh.workbenchStudio.production);

    rerender(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <K8sAppTemplateDialog
          open={false}
          onOpenChange={() => undefined}
          onSuccess={() => undefined}
        />
      </NextIntlClientProvider>,
    );
    rerender(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <K8sAppTemplateDialog
          open
          onOpenChange={() => undefined}
          onSuccess={() => undefined}
        />
      </NextIntlClientProvider>,
    );

    const reopenedFilter = await screen.findByRole('combobox', {
      name: zh.workbenchStudio.hostEnvironment,
    });
    expect(reopenedFilter).toHaveTextContent(
      zh.workbenchStudio.allHostEnvironments,
    );
  });
});
