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

import {render, screen, fireEvent} from '@testing-library/react';
import {NextIntlClientProvider} from 'next-intl';
import {describe, expect, it, vi} from 'vitest';
import zhMessages from '@/lib/i18n/locales/zh.json';
import enMessages from '@/lib/i18n/locales/en.json';
import {
  ClusterStatus,
  DeploymentMode,
  HealthStatus,
  NodeRole,
  NodeStatus,
  type ClusterInfo,
  type NodeInfo,
} from '@/lib/services/cluster/types';
import {ClusterOverviewTab} from '../ClusterOverviewTab';

vi.mock('@/lib/services/dashboard', () => ({
  HomeService: {
    getClusters: vi.fn().mockResolvedValue({nodes: [], series: []}),
  },
}));

vi.mock('@/lib/services', () => ({
  default: {
    cluster: {
      listK8sApplications: vi.fn().mockResolvedValue([]),
    },
    monitoring: {
      getClusterK8sResources: vi.fn().mockResolvedValue(null),
    },
    sync: {
      getJob: vi.fn().mockResolvedValue(null),
    },
  },
}));

const baseCluster: ClusterInfo = {
  id: 12,
  name: 'stx22',
  cluster_code: 'stx22',
  description: '',
  deployment_mode: DeploymentMode.HYBRID,
  version: '3.1.0',
  status: ClusterStatus.RUNNING,
  install_dir: '/tmp/seatunnel-3.1.0',
  config: {},
  node_count: 1,
  online_nodes: 1,
  health_status: HealthStatus.UNHEALTHY,
  created_at: '2026-11-22T08:24:00Z',
  updated_at: '2026-11-22T09:03:00Z',
};

const baseNode: NodeInfo = {
  id: 13,
  cluster_id: 12,
  host_id: 10,
  host_name: 'ada',
  host_ip: '192.168.0.105',
  role: NodeRole.MASTER_WORKER,
  install_dir: '/tmp/seatunnel-3.1.0',
  hazelcast_port: 35801,
  api_port: 38080,
  worker_port: 0,
  status: NodeStatus.RUNNING,
  is_online: true,
  process_pid: 1733,
  process_status: 'running',
  created_at: '2026-11-22T08:24:00Z',
  updated_at: '2026-11-22T09:03:00Z',
};

const baseTabProps = {
  nodes: [baseNode],
  webUINode: baseNode,
  logModeSwitching: false,
  runtimeStorage: null,
  stxJavaProxy: null,
  onSwitchJobLogMode: vi.fn(),
  onGoNodes: vi.fn(),
  onGoRuntime: vi.fn(),
};

const baseStatus = {
  cluster_id: 12,
  cluster_name: 'stx22',
  status: ClusterStatus.RUNNING,
  health_status: HealthStatus.UNHEALTHY,
  total_nodes: 1,
  online_nodes: 1,
  offline_nodes: 0,
  running_nodes: 1,
  nodes: [],
};

const CJK_RE = /[\u3400-\u9fff\uf900-\ufaff]/;

describe('ClusterOverviewTab', () => {
  it('展示健康异常原因、节点端口与 JDK、事件通道状态及运维态势', () => {
    const onGoConfigs = vi.fn();
    const onGoOps = vi.fn();
    const onOpenMonitoring = vi.fn();
    const onOpenDiagnostics = vi.fn();
    const onStartInspection = vi.fn();

    render(
      <NextIntlClientProvider locale='zh' messages={zhMessages}>
        <ClusterOverviewTab
          cluster={baseCluster}
          clusterStatus={{
            cluster_id: 12,
            cluster_name: 'stx22',
            status: ClusterStatus.RUNNING,
            health_status: HealthStatus.UNHEALTHY,
            total_nodes: 1,
            online_nodes: 1,
            offline_nodes: 0,
            running_nodes: 1,
            health_reasons: ['节点 ada 的 SeaTunnel 引擎未就绪：coordinatorService is null'],
            nodes: [],
          }}
          nodes={[baseNode]}
          nodeJavaRuntimes={{
            13: {
              status: 'ok',
              version: 21,
              java_home: '/Library/Java/JavaVirtualMachines/jdk-21.jdk/Contents/Home',
            },
          }}
          webUINode={baseNode}
          enableHTTP={true}
          jobLogMode='per_job'
          logModeSwitching={false}
          runtimeStorage={null}
          stxJavaProxy={null}
          eventChannel={{
            cluster_id: 12,
            enabled: true,
            state: 'waiting_events',
            supported: true,
            url: 'http://127.0.0.1:17800/api/v1/sync/engine-events/12',
            version: '3.1.0',
            token_set: true,
            report_non_terminal: true,
            restart_required: false,
            received_count: 0,
            duplicate_count: 0,
            dropped_count: 0,
            parse_error_count: 0,
            auth_fail_count: 0,
          }}
          monitoringOverview={{
            generated_at: '2026-11-22T09:03:00Z',
            cluster: {
              cluster_id: 12,
              cluster_name: 'stx22',
              status: 'running',
              health_status: 'unhealthy',
            },
            stats: {
              total_nodes: 1,
              online_nodes: 1,
              offline_nodes: 0,
              crashed_events_24h: 0,
              restart_failed_events_24h: 0,
              active_alerts_1h: 2,
            },
            event_stats_24h: {} as never,
            event_stats_1h: {} as never,
            monitor_config: {
              id: 12,
              cluster_id: 12,
              auto_monitor: true,
              auto_restart: true,
              monitor_interval: 5,
              restart_delay: 10,
              max_restarts: 3,
              time_window: 300,
              cooldown_period: 1800,
              config_version: 1,
              last_sync_at: null,
              created_at: '',
              updated_at: '',
            },
            nodes: [],
            recent_events: [],
          }}
          diagnosticsGroupTotal={3}
          onSwitchJobLogMode={vi.fn()}
          onGoNodes={vi.fn()}
          onGoConfigs={onGoConfigs}
          onGoRuntime={vi.fn()}
          onGoOps={onGoOps}
          onOpenMonitoring={onOpenMonitoring}
          onOpenDiagnostics={onOpenDiagnostics}
          onStartInspection={onStartInspection}
        />
      </NextIntlClientProvider>,
    );

    expect(screen.getByTestId('cluster-overview-health-alert')).toHaveTextContent(
      'coordinatorService is null',
    );
    expect(screen.getByText('HZ:35801 · HTTP:38080')).toBeInTheDocument();
    expect(screen.getByText('JDK 21')).toBeInTheDocument();
    expect(
      screen.getByTestId('cluster-overview-event-channel-summary'),
    ).toHaveTextContent('等待事件');

    fireEvent.click(screen.getByTestId('cluster-overview-event-channel-summary'));
    expect(onGoConfigs).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByText('进入运维中心'));
    expect(onGoOps).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByText('查看告警'));
    expect(onOpenMonitoring).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByText('查看错误'));
    expect(onOpenDiagnostics).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByText('发起巡检'));
    expect(onStartInspection).toHaveBeenCalledTimes(1);
  });

  it('健康集群不渲染健康异常提示条', () => {
    render(
      <NextIntlClientProvider locale='zh' messages={zhMessages}>
        <ClusterOverviewTab
          cluster={{...baseCluster, health_status: HealthStatus.HEALTHY}}
          clusterStatus={{
            cluster_id: 12,
            cluster_name: 'stx22',
            status: ClusterStatus.RUNNING,
            health_status: HealthStatus.HEALTHY,
            total_nodes: 1,
            online_nodes: 1,
            offline_nodes: 0,
            running_nodes: 1,
            health_reasons: [],
            nodes: [],
          }}
          nodes={[baseNode]}
          webUINode={baseNode}
          logModeSwitching={false}
          runtimeStorage={null}
          stxJavaProxy={null}
          onSwitchJobLogMode={vi.fn()}
          onGoNodes={vi.fn()}
          onGoRuntime={vi.fn()}
        />
      </NextIntlClientProvider>,
    );

    expect(
      screen.queryByTestId('cluster-overview-health-alert'),
    ).not.toBeInTheDocument();
  });

  it('结构化健康原因在中文环境渲染纯中文', () => {
    const viewConfigs = vi.fn();
    render(
      <NextIntlClientProvider locale='zh' messages={zhMessages}>
        <ClusterOverviewTab
          cluster={baseCluster}
          clusterStatus={{
            ...baseStatus,
            health_reasons: [
              'SeaTunnel engine on node ada is not ready: coordinatorService is null / 节点 ada 的 SeaTunnel 引擎未就绪：coordinatorService is null',
              'node worker-b is offline / 节点 worker-b 离线',
            ],
            health_reason_details: [
              {
                code: 'engine_not_ready',
                node: 'ada',
                node_id: 13,
                metrics_port: 28080,
                metrics_path: '/metrics',
                detail: 'coordinatorService is null',
              },
              {code: 'node_offline', node: 'worker-b'},
            ],
          }}
          onGoConfigs={viewConfigs}
          {...baseTabProps}
        />
      </NextIntlClientProvider>,
    );

    const alert = screen.getByTestId('cluster-overview-health-alert');
    expect(alert).toHaveTextContent(
      '节点 ada 的 SeaTunnel 引擎未就绪：coordinatorService is null',
    );
    expect(alert).toHaveTextContent('节点 worker-b 离线');
    fireEvent.click(screen.getByText(zhMessages.configCheck.view));
    expect(viewConfigs).toHaveBeenCalledWith(expect.objectContaining({
      file: 'seatunnel.yaml', nodeId: 13, role: baseNode.role,
    }));
    expect(alert).toHaveTextContent('192.168.0.105:28080/metrics');
    expect(alert).not.toHaveTextContent(':35801/hazelcast');
    expect(alert.textContent).not.toContain('engine on node');
    expect(alert.textContent).not.toContain('is offline');
  });

  it('结构化健康原因在英文环境渲染纯英文', () => {
    render(
      <NextIntlClientProvider locale='en' messages={enMessages}>
        <ClusterOverviewTab
          cluster={baseCluster}
          clusterStatus={{
            ...baseStatus,
            health_reasons: [
              'node worker-b is offline / 节点 worker-b 离线',
              'node ada sees only 1/2 cluster members (possible split brain) / 节点 ada 只看到 1/2 个集群成员（可能脑裂）',
            ],
            health_reason_details: [
              {code: 'node_offline', node: 'worker-b'},
              {
                code: 'member_split_brain',
                node: 'ada',
                observed_members: 1,
                expected_members: 2,
              },
            ],
          }}
          {...baseTabProps}
        />
      </NextIntlClientProvider>,
    );

    const alert = screen.getByTestId('cluster-overview-health-alert');
    expect(alert).toHaveTextContent('Node worker-b is offline');
    expect(alert).toHaveTextContent(
      'Node ada sees only 1/2 cluster members (possible split brain)',
    );
    expect(alert.textContent ?? '').not.toMatch(CJK_RE);
  });

  it('无结构化明细时历史双语原因按当前语言裁剪', () => {
    const bilingual =
      'SeaTunnel process on node ada is not running (status: stopped) / 节点 ada 的 SeaTunnel 进程未运行（状态：stopped）';

    const {unmount} = render(
      <NextIntlClientProvider locale='zh' messages={zhMessages}>
        <ClusterOverviewTab
          cluster={baseCluster}
          clusterStatus={{...baseStatus, health_reasons: [bilingual]}}
          {...baseTabProps}
        />
      </NextIntlClientProvider>,
    );
    let alert = screen.getByTestId('cluster-overview-health-alert');
    expect(alert).toHaveTextContent(
      '节点 ada 的 SeaTunnel 进程未运行（状态：stopped）',
    );
    expect(alert.textContent).not.toContain('SeaTunnel process on node');
    unmount();

    render(
      <NextIntlClientProvider locale='en' messages={enMessages}>
        <ClusterOverviewTab
          cluster={baseCluster}
          clusterStatus={{...baseStatus, health_reasons: [bilingual]}}
          {...baseTabProps}
        />
      </NextIntlClientProvider>,
    );
    alert = screen.getByTestId('cluster-overview-health-alert');
    expect(alert).toHaveTextContent(
      'SeaTunnel process on node ada is not running (status: stopped)',
    );
    expect(alert.textContent ?? '').not.toMatch(CJK_RE);
  });

  it('K8s Session 集群展示当前镜像并按 master_http_port 判断 Web UI 状态', () => {
    const k8sCluster: ClusterInfo = {
      ...baseCluster,
      id: 14,
      name: 'e2e-session',
      cluster_code: 'e2e-session',
      infra_type: 'kubernetes_session',
      deployment_mode: DeploymentMode.SEPARATED,
      config: {
        kubernetes: {
          image: 'apache/seatunnel:3.1.0-e2e-upgrade',
          namespace: 'seatunnel-e2e-session',
          master_service_name: 'e2esess-master',
          master_http_port: 8080,
          hazelcast_port: 5801,
        },
      },
    };

    const {unmount} = render(
      <NextIntlClientProvider locale='zh' messages={zhMessages}>
        <ClusterOverviewTab
          cluster={k8sCluster}
          clusterStatus={{...baseStatus, cluster_id: 14}}
          {...baseTabProps}
          nodes={[]}
          webUINode={null}
          k8sPods={[]}
        />
      </NextIntlClientProvider>,
    );

    expect(
      screen.getByTestId('cluster-overview-k8s-image').textContent,
    ).toContain('apache/seatunnel:3.1.0-e2e-upgrade');
    expect(
      screen.getByTestId('cluster-overview-webui-status').textContent,
    ).toBe(zhMessages.common.enabled);
    unmount();

    const k8sHttpDisabledCluster: ClusterInfo = {
      ...k8sCluster,
      config: {
        kubernetes: {
          image: 'apache/seatunnel:3.1.0',
          namespace: 'seatunnel-e2e-session',
          master_http_port: 0,
          hazelcast_port: 5801,
        },
      },
    };

    render(
      <NextIntlClientProvider locale='zh' messages={zhMessages}>
        <ClusterOverviewTab
          cluster={k8sHttpDisabledCluster}
          clusterStatus={{...baseStatus, cluster_id: 14}}
          {...baseTabProps}
          nodes={[]}
          webUINode={null}
          k8sPods={[]}
        />
      </NextIntlClientProvider>,
    );

    expect(
      screen.getByTestId('cluster-overview-webui-status').textContent,
    ).toBe(zhMessages.cluster.httpDisabled);
  });

  it('K8s App Template 隐藏 Web UI 行、展示就绪与镜像默认配置且不显示 0/0 节点', () => {
    const appTemplate: ClusterInfo = {
      ...baseCluster,
      id: 21,
      name: 'ui-e2e-app',
      cluster_code: 'ui-e2e-app',
      infra_type: 'kubernetes_application_template',
      deployment_mode: DeploymentMode.SEPARATED,
      node_count: 0,
      online_nodes: 0,
      health_status: 'healthy',
      config: {
        kubernetes_application: {
          image: 'apache/seatunnel:2.3.13',
          namespace: 'seatunnel-app-ns',
          config_source: {mode: 'image_default'},
        },
      },
    };

    render(
      <NextIntlClientProvider locale='zh' messages={zhMessages}>
        <ClusterOverviewTab
          cluster={appTemplate}
          clusterStatus={{
            cluster_id: 21,
            cluster_name: 'ui-e2e-app',
            status: ClusterStatus.STOPPED,
            health_status: HealthStatus.HEALTHY,
            total_nodes: 0,
            online_nodes: 0,
            offline_nodes: 0,
            running_nodes: 0,
            health_reasons: [],
            nodes: [],
          }}
          {...baseTabProps}
          nodes={[]}
          webUINode={null}
          k8sPods={[]}
          stxJavaProxy={{
            cluster_id: 21,
            managed: true,
            running: true,
            healthy: true,
            message: '',
          }}
        />
      </NextIntlClientProvider>,
    );

    expect(
      screen.queryByTestId('cluster-overview-webui-status'),
    ).not.toBeInTheDocument();
    expect(
      screen.getByText(zhMessages.cluster.k8s.appTemplateReadyStatus),
    ).toBeInTheDocument();
    expect(
      screen.getByText(zhMessages.cluster.k8s.appTemplateNoNodesShort),
    ).toBeInTheDocument();
    expect(
      screen.getAllByText(zhMessages.cluster.k8s.configSource_image_default)
        .length,
    ).toBeGreaterThanOrEqual(1);
    expect(screen.queryByText(zhMessages.cluster.noNodes)).not.toBeInTheDocument();
  });

  it('shows ephemeral App runtime pods hint instead of template hint and uses real health status on terminal app instance', () => {
    render(
      <NextIntlClientProvider locale='zh' messages={zhMessages}>
        <ClusterOverviewTab
          cluster={{
            ...baseCluster,
            id: 23,
            name: 'app-run-finished',
            cluster_code: 'app-run-finished',
            infra_type: 'kubernetes_application_instance',
            status: ClusterStatus.ERROR,
            health_status: HealthStatus.UNHEALTHY,
            config: {
              kubernetes_application: {
                image: 'apache/seatunnel:3.1.0',
                namespace: 'seatunnel-app-ns',
              },
            },
          }}
          clusterStatus={{
            cluster_id: 23,
            cluster_name: 'app-run-finished',
            status: ClusterStatus.ERROR,
            health_status: HealthStatus.UNHEALTHY,
            total_nodes: 0,
            online_nodes: 0,
            offline_nodes: 0,
            nodes: [],
          }}
          {...baseTabProps}
          nodes={[]}
          webUINode={null}
          k8sPods={[]}
          isReadOnly={true}
        />
      </NextIntlClientProvider>,
    );

    expect(
      screen.getByText(zhMessages.cluster.k8s.appInstanceNoRuntimePodsHint),
    ).toBeInTheDocument();
    expect(
      screen.queryByText(zhMessages.cluster.k8s.appTemplateNoPersistentNodesHint),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByText(zhMessages.cluster.k8s.appTemplateReadyStatus),
    ).not.toBeInTheDocument();
  });

  it('renders Succeeded K8s pods as emerald and Running not-ready pods as amber in overview list', () => {
    render(
      <NextIntlClientProvider locale='zh' messages={zhMessages}>
        <ClusterOverviewTab
          cluster={{
            ...baseCluster,
            id: 24,
            name: 'app-run-pods',
            cluster_code: 'app-run-pods',
            infra_type: 'kubernetes_application_instance',
            status: ClusterStatus.RUNNING,
            health_status: HealthStatus.HEALTHY,
            config: {
              kubernetes_application: {
                image: 'apache/seatunnel:3.1.0',
                namespace: 'seatunnel-app-ns',
              },
            },
          }}
          clusterStatus={{
            cluster_id: 24,
            cluster_name: 'app-run-pods',
            status: ClusterStatus.RUNNING,
            health_status: HealthStatus.HEALTHY,
            total_nodes: 0,
            online_nodes: 0,
            offline_nodes: 0,
            nodes: [],
          }}
          {...baseTabProps}
          nodes={[]}
          webUINode={null}
          k8sPods={[
            {
              name: 'pod-succeeded',
              role: 'master',
              ready: false,
              phase: 'Succeeded',
              pod_ip: '10.244.0.10',
              node_name: 'k8s-node-1',
              restarts: 0,
              workload_kind: 'Job',
              workload_name: 'pod-succeeded',
            },
            {
              name: 'pod-running-ready',
              role: 'worker',
              ready: true,
              phase: 'Running',
              pod_ip: '10.244.0.11',
              node_name: 'k8s-node-1',
              restarts: 0,
              workload_kind: 'Job',
              workload_name: 'pod-running-ready',
            },
            {
              name: 'pod-running-not-ready',
              role: 'worker',
              ready: false,
              phase: 'Running',
              pod_ip: '10.244.0.12',
              node_name: 'k8s-node-1',
              restarts: 0,
              workload_kind: 'Job',
              workload_name: 'pod-running-not-ready',
            },
            {
              name: 'pod-failed',
              role: 'worker',
              ready: false,
              phase: 'Failed',
              pod_ip: '10.244.0.13',
              node_name: 'k8s-node-1',
              restarts: 1,
              workload_kind: 'Job',
              workload_name: 'pod-failed',
            },
          ]}
        />
      </NextIntlClientProvider>,
    );

    expect(screen.getByText('Succeeded')).toHaveClass('bg-emerald-500/10');
    expect(screen.getByText('Succeeded')).not.toHaveClass('bg-rose-500/10');
    expect(screen.getByText(zhMessages.cluster.k8s.filterReady)).toHaveClass(
      'bg-emerald-500/10',
    );
    expect(screen.getByText('Running')).toHaveClass('bg-amber-500/10');
    expect(screen.getByText('Failed')).toHaveClass('bg-rose-500/10');
  });

  it('K8s 启动阶段渲染中性提示而非健康异常，且不出现空节点名', () => {
    const {rerender} = render(
      <NextIntlClientProvider locale='zh' messages={zhMessages}>
        <ClusterOverviewTab
          {...baseTabProps}
          cluster={{
            ...baseCluster,
            infra_type: 'kubernetes_session',
            status: ClusterStatus.DEPLOYING,
            health_status: HealthStatus.UNKNOWN,
          }}
          clusterStatus={{
            ...baseStatus,
            status: ClusterStatus.DEPLOYING,
            health_status: HealthStatus.UNKNOWN,
            health_reason_details: [{code: 'k8s_pods_starting', status: '0/3'}],
          }}
        />
      </NextIntlClientProvider>,
    );

    const startingAlert = screen.getByTestId('cluster-overview-health-alert');
    expect(startingAlert).toHaveTextContent(zhMessages.cluster.overview.healthStartingTitle);
    expect(startingAlert).toHaveTextContent('0/3');
    expect(startingAlert).not.toHaveTextContent('节点  的');

    rerender(
      <NextIntlClientProvider locale='zh' messages={zhMessages}>
        <ClusterOverviewTab
          {...baseTabProps}
          cluster={{
            ...baseCluster,
            infra_type: 'kubernetes_session',
            status: ClusterStatus.RUNNING,
            health_status: HealthStatus.UNHEALTHY,
          }}
          clusterStatus={{
            ...baseStatus,
            status: ClusterStatus.RUNNING,
            health_status: HealthStatus.UNHEALTHY,
            health_reason_details: [{code: 'k8s_pods_not_ready', status: '1/3'}],
          }}
        />
      </NextIntlClientProvider>,
    );

    const unhealthyAlert = screen.getByTestId('cluster-overview-health-alert');
    expect(unhealthyAlert).toHaveTextContent(zhMessages.cluster.overview.healthAlertTitle);
    expect(unhealthyAlert).toHaveTextContent('1/3');
    expect(unhealthyAlert).not.toHaveTextContent('节点  的');
  });
});
