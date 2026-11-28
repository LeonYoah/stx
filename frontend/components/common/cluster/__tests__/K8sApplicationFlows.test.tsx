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
const listK8sNamespaces = vi.hoisted(() => vi.fn());
const listK8sNamespaceObjects = vi.hoisted(() => vi.fn());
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
      listK8sNamespaces,
      listK8sNamespaceObjects,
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
      onChange={(e) =>
        onChange({image: e.target.value, seatunnelVersion: '3.1.0'})
      }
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
    listK8sNamespaces.mockResolvedValue(['seatunnel', 'analytics']);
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
          return ['kube-root-ca.crt', 'stx-java-proxy-jar-old', 'team-seatunnel-cfg'];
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

    // Security guard: control-plane SA (stx-manager1) and default must NEVER be suggested for engine Pods
    expect(screen.queryByText('stx-manager1')).toBeNull();
    expect(
      screen.getByTestId('k8s-app-sa-suggestions').textContent,
    ).toContain('seatunnel-application');

    // Step 1: fill name and image, clear required SA -> next step must remain disabled
    const nameInput = screen.getByTestId('k8s-app-name-input');
    const imageInput = screen.getByTestId('mock-k8s-image-input');
    const saInput = screen.getByTestId('k8s-app-sa-input');
    const nextStepBtn = screen.getByTestId('k8s-app-next-step-btn');

    fireEvent.change(nameInput, {target: {value: 'app-tpl-1'}});
    fireEvent.change(imageInput, {target: {value: 'apache/seatunnel:3.1.0'}});
    fireEvent.change(saInput, {target: {value: ''}});
    expect(nextStepBtn).toBeDisabled();

    // Restore required SA -> precheck & RBAC preview & advance to Step 2 all work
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

    // Advance to Step 2 (Resources & Proxy)
    fireEvent.click(nextStepBtn);
    expect(screen.getByTestId('k8s-app-step-2')).toBeTruthy();

    // Step 2 assertions: single-Master badge present, Checkpoint PVC omitted, external auto-NodePort shown, MB units, shared 75% heap hint
    expect(screen.getByText('Master 固定单 Pod')).toBeTruthy();
    expect(screen.queryByText('Checkpoint PVC')).toBeNull();
    expect(screen.getByText('外部模式 · 自动发布 NodePort')).toBeTruthy();
    expect(screen.getByTestId('k8s-app-proxy-derived-memory').textContent).toContain('MB');
    expect(screen.getByTestId('k8s-app-master-heap-hint').textContent).toContain(
      'Xms = Xmx = 1536 MB · 堆外 512 MB',
    );
    expect(screen.getByTestId('k8s-app-worker-heap-hint').textContent).toContain(
      'Xms = Xmx = 1536 MB · 堆外 512 MB',
    );

    // 1B 单端口联动：填 30000-32767 自动联动 NodePort = 31808
    fireEvent.change(screen.getByTestId('k8s-app-proxy-port'), {
      target: {value: '31808'},
    });
    expect(
      screen.getByTestId('k8s-app-proxy-port-linkage-hint').textContent,
    ).toContain('31808');

    // Advanced section filters out kube-root-ca.crt and stx-java-proxy-jar-* from ConfigMap choices
    fireEvent.click(screen.getByTestId('k8s-app-advanced-toggle'));
    expect(screen.queryByText('kube-root-ca.crt')).toBeNull();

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
        }),
      );
      expect(onSuccess).toHaveBeenCalled();
    });
  });

  it('SettingsSidebarPanel strips ephemeral Application instances and renders overrides for Application templates', () => {
    const onAppOverridesChange = vi.fn();
    const clusters: ClusterInfo[] = [
      {
        id: 10,
        name: 'app-template-prod',
        description: '',
        deployment_mode: DeploymentMode.SEPARATED,
        infra_type: 'kubernetes_application_template',
        version: '3.0.0',
        status: ClusterStatus.RUNNING,
        install_dir: '',
        config: {},
        node_count: 0,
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

    wrap(
      <SettingsSidebarPanel
        executionMode='cluster'
        clusterId='10'
        clusters={clusters}
        detectedVariables={[]}
        customVariableRows={[]}
        appOverrides={{worker_count: 2}}
        onAppOverridesChange={onAppOverridesChange}
        onExecutionModeChange={() => undefined}
        onClusterChange={() => undefined}
        onOpenCreateCustomVariable={() => undefined}
        onOpenEditCustomVariable={() => undefined}
        onDeleteCustomVariable={() => undefined}
        onCopyCustomVariableReference={() => undefined}
        onCopyCustomVariableValue={() => undefined}
      />,
    );

    // Ephemeral instance must NEVER be offered as selectable target
    expect(screen.queryByText('ephemeral-run-1')).toBeNull();
    // Local mode must be hidden when Application template is selected
    expect(screen.queryByText(zh.workbenchStudio.localMode)).toBeNull();
    // Application overrides section must appear and emit updates
    expect(screen.getByTestId('sync-app-overrides-section')).toBeTruthy();
    fireEvent.click(screen.getByTestId('sync-app-overrides-trigger'));
    fireEvent.change(screen.getByTestId('sync-app-override-worker-slots'), {
      target: {value: '4'},
    });
    expect(onAppOverridesChange).toHaveBeenCalledWith({
      worker_count: 2,
      worker_slots: 4,
    });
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
});
