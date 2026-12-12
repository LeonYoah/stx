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
import {
  K8sAppTemplateDrawer,
  mapClusterDetailTabToTemplatePanel,
  type K8sTemplatePanel,
} from '../K8sAppTemplateDrawer';

const mockPush = vi.hoisted(() => vi.fn());

vi.mock('next/navigation', () => ({
  useRouter: () => ({push: mockPush}),
}));

vi.mock('@/lib/toast', () => ({
  toast: {
    success: vi.fn(),
    error: vi.fn(),
    warning: vi.fn(),
    info: vi.fn(),
  },
}));

vi.mock('../K8sAppRunsPanel', () => ({
  K8sAppRunsPanel: ({clusterId}: {clusterId: number}) => (
    <div data-testid='k8s-app-runs-panel-stub'>runs:{clusterId}</div>
  ),
}));

vi.mock('../ClusterConfigs', () => ({
  ClusterConfigs: ({
    clusterId,
    isKubernetes,
    isK8sAppTemplate,
    k8sConfigMapName,
    readOnly,
    appConfigSourceMode,
  }: {
    clusterId: number;
    isKubernetes?: boolean;
    isK8sAppTemplate?: boolean;
    k8sConfigMapName?: string;
    readOnly?: boolean;
    appConfigSourceMode?: string;
  }) => (
    <div
      data-testid='cluster-configs-stub'
      data-readonly={String(Boolean(readOnly))}
      data-source-mode={appConfigSourceMode || ''}
    >
      configs:{clusterId}:k8s={String(isKubernetes)}:tpl=
      {String(isK8sAppTemplate)}:cm={k8sConfigMapName || ''}
    </div>
  ),
}));

vi.mock('../ClusterPlugins', () => ({
  ClusterPlugins: ({
    clusterId,
    compact,
  }: {
    clusterId: number;
    compact?: boolean;
  }) => (
    <div data-testid='cluster-plugins-stub'>
      plugins:{clusterId}:compact={String(compact)}
    </div>
  ),
}));

const getClusterSafe = vi.hoisted(() => vi.fn());
const getStxJavaProxyStatusSafe = vi.hoisted(() => vi.fn());
const restartStxJavaProxySafe = vi.hoisted(() => vi.fn());
const previewStxJavaProxyServiceLogSafe = vi.hoisted(() => vi.fn());
const getEventChannel = vi.hoisted(() => vi.fn());
const updateEventChannel = vi.hoisted(() => vi.fn());

vi.mock('@/lib/services', () => ({
  default: {
    cluster: {
      getClusterSafe,
      listK8sApplications: vi.fn().mockResolvedValue([]),
      getStxJavaProxyStatusSafe,
      startStxJavaProxySafe: vi.fn(),
      stopStxJavaProxySafe: vi.fn(),
      restartStxJavaProxySafe,
      previewStxJavaProxyServiceLogSafe,
      updateStxJavaProxyConfigSafe: vi.fn(),
    },
    sync: {
      getEventChannel,
      updateEventChannel,
    },
  },
}));

function makeTemplate(): ClusterInfo {
  return {
    id: 18,
    name: 'k8s-app-sync',
    cluster_code: 'k8s-app-sync',
    description: 'Sync template',
    infra_type: 'kubernetes_application_template',
    deployment_mode: DeploymentMode.SEPARATED,
    version: '2.3.13',
    status: ClusterStatus.STOPPED,
    k8s_host_id: 5,
    k8s_namespace: 'seatunnel-app-ns',
    install_dir: '',
    config: {
      kubernetes_application: {
        image: 'apache/seatunnel:2.3.13',
        namespace: 'seatunnel-app-ns',
        service_account: 'seatunnel-app',
        master_cpu_cores: 1,
        master_memory_mb: 2048,
        master_port: 5801,
        master_http_port: 8080,
        worker_count: 2,
        worker_cpu_cores: 2,
        worker_memory_mb: 4096,
        worker_slots: 4,
        active_deadline_seconds: 0,
        retention_seconds: 3600,
        ephemeral_retention_hours: 24,
        config_source: {
          mode: 'stx_managed',
          configmap_name: 'k8s-app-sync-cfg',
        },
        java_proxy: {
          mode: 'managed',
          port: 18080,
        },
      },
    },
    node_count: 0,
    online_nodes: 0,
    health_status: 'healthy',
    created_at: '2026-11-28T00:00:00Z',
    updated_at: '2026-11-28T00:00:00Z',
  };
}

function DrawerHarness({
  initialPanel = 'overview',
  onEdit = vi.fn(),
  onDelete = vi.fn(),
}: {
  initialPanel?: K8sTemplatePanel;
  onEdit?: (tpl: ClusterInfo) => void;
  onDelete?: (tpl: ClusterInfo) => void;
}) {
  const [panel, setPanel] = useState<K8sTemplatePanel>(initialPanel);
  return (
    <NextIntlClientProvider locale='zh' messages={zh}>
      <K8sAppTemplateDrawer
        open
        templateId={18}
        panel={panel}
        onPanelChange={setPanel}
        onOpenChange={vi.fn()}
        onEdit={onEdit}
        onDelete={onDelete}
      />
    </NextIntlClientProvider>
  );
}

describe('K8sAppTemplateDrawer', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    Object.defineProperty(window, 'matchMedia', {
      writable: true,
      value: (query: string) => ({
        matches: false,
        media: query,
        addEventListener: () => undefined,
        removeEventListener: () => undefined,
      }),
    });
    getClusterSafe.mockResolvedValue({success: true, data: makeTemplate()});
    getStxJavaProxyStatusSafe.mockResolvedValue({
      success: true,
      data: {
        cluster_id: 18,
        managed: true,
        running: true,
        healthy: true,
        endpoint: 'http://stx-proxy-18.seatunnel-app-ns.svc:18080',
        message: '',
      },
    });
    getEventChannel.mockResolvedValue({
      cluster_id: 18,
      enabled: false,
      supported: true,
      state: 'disabled',
      is_kubernetes: true,
      version: '3.1.0',
      url: '',
      default_url: 'http://stx.example.com:17800/api/v1/sync/engine-events/18',
      stx_callback_url: '',
      received_count: 0,
      duplicate_count: 0,
      dropped_count: 0,
      auth_fail_count: 0,
      report_non_terminal: true,
    });
    updateEventChannel.mockResolvedValue({
      cluster_id: 18,
      enabled: true,
      supported: true,
      state: 'waiting_events',
      is_kubernetes: true,
    });
  });

  it('maps legacy ClusterDetail tab parameters to template panels consistently', () => {
    expect(mapClusterDetailTabToTemplatePanel('nodes')).toBe('runs');
    expect(mapClusterDetailTabToTemplatePanel('configs')).toBe('configs');
    expect(mapClusterDetailTabToTemplatePanel('plugins')).toBe('proxy');
    expect(mapClusterDetailTabToTemplatePanel('runtime')).toBe('proxy');
    expect(mapClusterDetailTabToTemplatePanel('storage')).toBe('proxy');
    expect(mapClusterDetailTabToTemplatePanel('proxy')).toBe('proxy');
    expect(mapClusterDetailTabToTemplatePanel('webui')).toBe('proxy');
    expect(mapClusterDetailTabToTemplatePanel(null)).toBe('overview');
  });

  it('renders overview panel with derived 75% JVM heap, config source, and zero 0/0 nodes', async () => {
    render(<DrawerHarness />);

    const overview = await screen.findByTestId('template-drawer-panel-overview');
    expect(overview).toBeInTheDocument();
    expect(screen.getByText('seatunnel-app-ns')).toBeInTheDocument();
    expect(screen.getByText('apache/seatunnel:2.3.13')).toBeInTheDocument();
    expect(screen.getByText('k8s-app-sync-cfg')).toBeInTheDocument();
    expect(screen.getByText(/1536 MB/)).toBeInTheDocument();
    expect(screen.getByText(/3072 MB/)).toBeInTheDocument();
    expect(screen.getByText(zh.cluster.k8s.appNoRestartNotice)).toBeInTheDocument();
    expect(screen.queryByText('0 / 0')).not.toBeInTheDocument();
    expect(screen.queryByTitle('SeaTunnel Web UI')).not.toBeInTheDocument();

    fireEvent.click(screen.getByTestId('template-overview-go-proxy'));
    expect(
      await screen.findByTestId('template-drawer-panel-proxy'),
    ).toBeInTheDocument();
  });

  it('switches cleanly across runs, configs, and proxy panels and triggers header actions', async () => {
    const onEdit = vi.fn();
    render(<DrawerHarness onEdit={onEdit} />);

    await screen.findByTestId('template-drawer-panel-overview');

    fireEvent.click(
      screen.getByRole('button', {name: zh.cluster.k8s.templatePanelRuns}),
    );
    expect(
      await screen.findByTestId('k8s-app-runs-panel-stub'),
    ).toHaveTextContent('runs:18');
    expect(screen.getByTestId('template-drawer-scroll-body')).toHaveClass(
      'min-w-0',
    );
    expect(screen.getByTestId('template-drawer-panel-runs')).toHaveClass(
      'min-w-0',
    );

    fireEvent.click(
      screen.getByRole('button', {name: zh.cluster.k8s.templatePanelConfigs}),
    );
    expect(
      await screen.findByTestId('cluster-configs-stub'),
    ).toHaveTextContent('configs:18:k8s=true:tpl=true:cm=k8s-app-sync-cfg');
    expect(
      await screen.findByTestId('cluster-event-channel-card'),
    ).toBeInTheDocument();
    await waitFor(() => {
      expect(getEventChannel).toHaveBeenCalledWith(18);
    });

    fireEvent.click(
      screen.getByRole('button', {name: zh.cluster.k8s.templatePanelProxy}),
    );
    expect(
      await screen.findByText(zh.cluster.stxJavaProxy.healthyReadyHint),
    ).toBeInTheDocument();
    expect(screen.getByTestId('cluster-plugins-stub')).toHaveTextContent(
      'plugins:18:compact=true',
    );
    expect(screen.queryByTitle('SeaTunnel Web UI')).not.toBeInTheDocument();

    fireEvent.click(screen.getByTestId('template-drawer-edit-btn'));
    expect(onEdit).toHaveBeenCalledWith(expect.objectContaining({id: 18}));

    fireEvent.click(screen.getByTestId('template-drawer-refresh-btn'));
    await waitFor(() => {
      expect(getClusterSafe).toHaveBeenCalledTimes(2);
    });
  });

  it('opens proxy runtime log dialog immediately with skeleton and virtualized search/wrap/refresh', async () => {
    let resolveFirstLog!: (value: {
      success: boolean;
      data?: {log_path: string; logs: string};
      error?: string;
    }) => void;
    previewStxJavaProxyServiceLogSafe.mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          resolveFirstLog = resolve;
        }),
    );

    render(<DrawerHarness initialPanel='proxy' />);

    const viewLogBtn = await screen.findByTestId('stx-java-proxy-view-log');
    fireEvent.click(viewLogBtn);

    expect(
      await screen.findByTestId('stx-java-proxy-log-dialog'),
    ).toBeInTheDocument();
    expect(screen.getByTestId('virtualized-log-skeleton')).toBeInTheDocument();

    const longLogLines = Array.from({length: 340}, (_, idx) =>
      idx === 12
        ? '2026-11-28 ERROR java.lang.IllegalStateException: synthetic deep stack trace ' +
          'at org.apache.seatunnel.engine.Proxy(Proxy.java:100) '.repeat(6)
        : `2026-11-28 INFO line-${idx} proxy heartbeat ok`,
    ).join('\n');

    resolveFirstLog({
      success: true,
      data: {
        log_path: '/var/log/stx-java-proxy.log',
        logs: longLogLines,
      },
    });

    const scrollRegion = await screen.findByTestId('virtualized-log-scroll');
    expect(scrollRegion).toBeInTheDocument();
    expect(screen.getByTestId('virtualized-log-line-count')).toHaveTextContent(
      '340',
    );
    expect(scrollRegion.querySelectorAll('div.h-5').length).toBeLessThan(120);

    fireEvent.change(screen.getByTestId('virtualized-log-search'), {
      target: {value: 'IllegalStateException'},
    });
    expect(screen.getByTestId('virtualized-log-line-count')).toHaveTextContent(
      '1 / 340',
    );

    const wrapBtn = screen.getByTestId('virtualized-log-wrap-toggle');
    expect(wrapBtn).toHaveAttribute('aria-pressed', 'false');
    fireEvent.click(wrapBtn);
    expect(wrapBtn).toHaveAttribute('aria-pressed', 'true');

    previewStxJavaProxyServiceLogSafe.mockResolvedValueOnce({
      success: true,
      data: {
        log_path: '/var/log/stx-java-proxy.log',
        logs: '2026-11-28 INFO refreshed line 1\n2026-11-28 INFO refreshed line 2',
      },
    });
    fireEvent.click(screen.getByTestId('stx-java-proxy-log-refresh'));
    await waitFor(() => {
      expect(previewStxJavaProxyServiceLogSafe).toHaveBeenCalledTimes(2);
      expect(
        screen.getByTestId('virtualized-log-line-count'),
      ).toHaveTextContent('0 / 2');
    });
  });

  it('shows inline retry error inside proxy log dialog when log preview fails', async () => {
    previewStxJavaProxyServiceLogSafe
      .mockResolvedValueOnce({
        success: false,
        error: 'proxy pod not found',
      })
      .mockResolvedValueOnce({
        success: true,
        data: {
          log_path: '/var/log/stx-java-proxy.log',
          logs: '2026-11-28 INFO recovered log',
        },
      });

    render(<DrawerHarness initialPanel='proxy' />);

    fireEvent.click(await screen.findByTestId('stx-java-proxy-view-log'));
    const errorBox = await screen.findByTestId('virtualized-log-error');
    expect(errorBox).toHaveTextContent('proxy pod not found');

    fireEvent.click(
      errorBox.querySelector('button') ??
        screen.getByRole('button', {name: zh.common.retry}),
    );
    expect(await screen.findByTestId('virtualized-log-scroll')).toBeInTheDocument();
  });

  it('displays disabled HTTP port tag and 86400s default retention on 3.1.x template without retention override', async () => {
    const base = makeTemplate();
    const tpl31: ClusterInfo = {
      ...base,
      version: '3.1.0',
      config: {
        kubernetes_application: {
          ...(base.config?.kubernetes_application as Record<string, unknown>),
          master_http_port: 0,
          retention_seconds: undefined,
        },
      },
    };
    getClusterSafe.mockResolvedValue({success: true, data: tpl31});
    render(<DrawerHarness initialPanel='overview' />);

    await screen.findByTestId('template-drawer-panel-overview');
    expect(screen.getByText(/5801 \(HTTP 已关闭\)/)).toBeInTheDocument();
    expect(screen.getByTestId('template-drawer-rest-v1-status')).toHaveTextContent(
      zh.cluster.k8s.appRestV1EnabledTag,
    );
    expect(screen.getByTestId('template-drawer-rest-v1-status')).toHaveTextContent(
      zh.cluster.k8s.appRestV1SecurityNote,
    );
    expect(screen.getByText(/86400 秒/)).toBeInTheDocument();
  });

  it('displays disabled 5801 REST V1 status when explicitly disabled on 3.1.0 template', async () => {
    const base = makeTemplate();
    const tpl31Disabled: ClusterInfo = {
      ...base,
      version: '3.1.0',
      config: {
        kubernetes_application: {
          ...(base.config?.kubernetes_application as Record<string, unknown>),
          master_http_port: 0,
          enable_hazelcast_rest_v1: false,
        },
      },
    };
    getClusterSafe.mockResolvedValue({success: true, data: tpl31Disabled});
    render(<DrawerHarness initialPanel='overview' />);

    await screen.findByTestId('template-drawer-panel-overview');
    expect(screen.getByTestId('template-drawer-rest-v1-status')).toHaveTextContent(
      zh.cluster.k8s.appRestV1DisabledTag,
    );
    expect(
      screen.getByText(/完成后 Master Pod 保留时长（秒）/),
    ).toBeInTheDocument();
  });

  it('displays temporary NodePort status in overview only for external templates', async () => {
    const base = makeTemplate();
    const externalOff: ClusterInfo = {
      ...base,
      version: '3.1.0',
      config: {
        kubernetes_application: {
          ...(base.config?.kubernetes_application as Record<string, unknown>),
          access_mode: 'external',
          expose_master_node_port: false,
        },
      },
    };
    getClusterSafe.mockResolvedValueOnce({success: true, data: externalOff});
    const {unmount} = render(<DrawerHarness initialPanel='overview' />);

    await screen.findByTestId('template-drawer-panel-overview');
    expect(
      screen.getByTestId('template-drawer-expose-nodeport-status'),
    ).toHaveTextContent(zh.cluster.k8s.appExposeMasterNodePortDisabledTag);
    unmount();

    const externalOn: ClusterInfo = {
      ...base,
      version: '3.1.0',
      config: {
        kubernetes_application: {
          ...(base.config?.kubernetes_application as Record<string, unknown>),
          access_mode: 'external',
          expose_master_node_port: true,
        },
      },
    };
    getClusterSafe.mockResolvedValueOnce({success: true, data: externalOn});
    const {unmount: unmountOn} = render(<DrawerHarness initialPanel='overview' />);

    await screen.findByTestId('template-drawer-panel-overview');
    expect(
      screen.getByTestId('template-drawer-expose-nodeport-status'),
    ).toHaveTextContent(zh.cluster.k8s.appExposeMasterNodePortEnabledTag);
    unmountOn();

    const inCluster: ClusterInfo = {
      ...base,
      version: '3.1.0',
      config: {
        kubernetes_application: {
          ...(base.config?.kubernetes_application as Record<string, unknown>),
          access_mode: 'in_cluster',
        },
      },
    };
    getClusterSafe.mockResolvedValueOnce({success: true, data: inCluster});
    render(<DrawerHarness initialPanel='overview' />);

    await screen.findByTestId('template-drawer-panel-overview');
    expect(
      screen.queryByTestId('template-drawer-expose-nodeport-status'),
    ).toBeNull();
  });

  it('passes readOnly=true and appConfigSourceMode=external_ref to ClusterConfigs for external_ref templates', async () => {
    const base = makeTemplate();
    const externalTpl: ClusterInfo = {
      ...base,
      config: {
        kubernetes_application: {
          ...(base.config?.kubernetes_application as Record<string, unknown>),
          config_source: {
            mode: 'external_ref',
            configmap_name: 'team-ext-cfg',
          },
        },
      },
    };
    getClusterSafe.mockResolvedValue({success: true, data: externalTpl});
    render(<DrawerHarness initialPanel='configs' />);

    const stub = await screen.findByTestId('cluster-configs-stub');
    expect(stub).toHaveAttribute('data-readonly', 'true');
    expect(stub).toHaveAttribute('data-source-mode', 'external_ref');
    expect(stub).toHaveTextContent('cm=team-ext-cfg');
  });
});
