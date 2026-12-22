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

'use client';

import type {ConfigFocus} from '@/lib/observability-links';
import {MetricGuidance} from '../ConfigChecks';
import {useState} from 'react';
import {useLocale, useTranslations} from 'next-intl';
import {ArrowRight} from 'lucide-react';
import {AnimatedActivityIcon as Activity} from '@/components/icons/animated';
import {Alert as ArcAlert} from '@/components/arc/alert/alert';
import {Button} from '@/components/arc/button/button';
import {Select} from '@/components/arc/select/select';
import {
  ConfirmDialog,
  NeutralChip,
  SoftChip,
  TruncatedText,
  type ChipTone,
} from '@/components/common/layout';
import type {NodeJavaRuntimeView} from '@/components/common/java/NodeJavaHomeCell';
import {isSeatunnelVersionAtLeast} from '@/lib/seatunnel-version';
import {
  getClusterAppConfigSource,
  getClusterCapabilitiesFromCluster,
  getClusterConfigBlocks,
  getClusterConfigMapName,
  getClusterK8sImage,
  getClusterK8sNamespace,
  getClusterMasterHttpPort,
  supportsClusterWebUI,
} from '@/lib/cluster-capabilities';
import {
  HealthStatus,
  NodeRole,
  type ClusterHealthReason,
  type ClusterInfo,
  type ClusterStatusInfo,
  type K8sPodInfo,
  type NodeInfo,
  type RuntimeStorageDetails,
  type StxJavaProxyStatus,
} from '@/lib/services/cluster/types';
import type {ClusterMonitoringOverviewData} from '@/lib/services/monitoring/types';
import type {
  SyncEventChannelState,
  SyncEventChannelStatus,
} from '@/lib/services/sync/types';
import {formatDateTimeMinuteTz} from '@/lib/timezone';
import {NodeStatusChip} from '../ClusterStatusChip';
import {
  getK8sPodBadgeTone,
  isK8sPodReadyHealthy,
} from '@/lib/k8s-pod-status';
import type {RuntimeSubView} from './cluster-detail-tabs';
import {CopyButton} from '@/components/arc/copy-button/copy-button';
import type {ObservabilitySheetTarget} from '@/components/common/observability/ObjectObservabilitySheet';
import {ClusterEmbeddedMonitoring} from './ClusterEmbeddedMonitoring';

export interface ClusterOverviewTabProps {
  cluster: ClusterInfo;
  clusterStatus?: ClusterStatusInfo | null;
  nodes: NodeInfo[];
  nodeJavaRuntimes?: Record<number, NodeJavaRuntimeView>;
  webUINode: NodeInfo | null;
  enableHTTP?: boolean;
  jobLogMode?: string;
  logModeSwitching: boolean;
  runtimeStorage: RuntimeStorageDetails | null;
  stxJavaProxy: StxJavaProxyStatus | null;
  eventChannel?: SyncEventChannelStatus | null;
  monitoringOverview?: ClusterMonitoringOverviewData | null;
  k8sPods?: K8sPodInfo[];
  k8sPodsError?: string | null;
  onRetryK8sPods?: () => void;
  diagnosticsGroupTotal?: number;
  inspectionStarting?: boolean;
  isReadOnly?: boolean;
  onSwitchJobLogMode: (mode: 'per_job' | 'mixed') => Promise<void> | void;
  onGoNodes: () => void;
  onGoConfigs?: (focus?: ConfigFocus) => void;
  onGoRuntime: (view: RuntimeSubView) => void;
  onGoOps?: () => void;
  onOpenMonitoring?: () => void;
  onOpenObservabilitySheet?: (target: ObservabilitySheetTarget) => void;
  onOpenDiagnostics?: () => void;
  onStartInspection?: () => void;
}

function getRoleKey(role: string): string {
  return role === 'master/worker' ? 'masterWorker' : role;
}

function eventChannelTone(state?: SyncEventChannelState): ChipTone {
  switch (state) {
    case 'healthy':
      return 'emerald';
    case 'degraded':
      return 'rose';
    case 'pending_restart':
      return 'amber';
    case 'waiting_events':
      return 'blue';
    default:
      return 'muted';
  }
}

function healthChipTone(health?: string): ChipTone {
  switch (health) {
    case HealthStatus.HEALTHY:
      return 'emerald';
    case HealthStatus.UNHEALTHY:
      return 'rose';
    default:
      return 'muted';
  }
}

const CJK_RE = /[\u3400-\u9fff\uf900-\ufaff]/;

function localizeLegacyHealthReason(reason: string, locale: string): string {
  const idx = reason.indexOf(' / ');
  if (idx < 0) {
    return reason;
  }
  const right = reason.slice(idx + 3);
  if (!CJK_RE.test(right)) {
    return reason;
  }
  const left = reason.slice(0, idx);
  return locale.startsWith('zh') ? right.trim() : left.trim();
}

export function ClusterOverviewTab({
  cluster,
  clusterStatus,
  nodes,
  nodeJavaRuntimes,
  webUINode,
  enableHTTP,
  jobLogMode,
  logModeSwitching,
  runtimeStorage,
  stxJavaProxy,
  eventChannel,
  monitoringOverview,
  k8sPods,
  k8sPodsError,
  onRetryK8sPods,
  diagnosticsGroupTotal = 0,
  inspectionStarting = false,
  isReadOnly = false,
  onSwitchJobLogMode,
  onGoNodes,
  onGoConfigs,
  onGoRuntime,
  onGoOps,
  onOpenMonitoring,
  onOpenObservabilitySheet,
  onOpenDiagnostics,
  onStartInspection,
}: ClusterOverviewTabProps) {
  const t = useTranslations();
  const locale = useLocale();
  const [pendingLogMode, setPendingLogMode] = useState<
    'per_job' | 'mixed' | null
  >(null);
  const currentLogMode: 'per_job' | 'mixed' =
    jobLogMode === 'per_job' ? 'per_job' : 'mixed';

  const caps = getClusterCapabilitiesFromCluster(cluster);
  const {primaryCfg} = getClusterConfigBlocks(cluster);
  const k8sImage = caps.isKubernetes ? getClusterK8sImage(cluster) : '';
  const k8sNamespace = caps.isKubernetes
    ? getClusterK8sNamespace(cluster)
    : '';
  const k8sMasterHttpPort = caps.isKubernetes
    ? getClusterMasterHttpPort(cluster)
    : 0;
  const appConfigSource = caps.isK8sAppTemplate
    ? getClusterAppConfigSource(cluster)
    : null;
  const configMapName = caps.isKubernetes
    ? getClusterConfigMapName(cluster)
    : '';
  const hasWebUI = supportsClusterWebUI(cluster, Boolean(webUINode));
  const hazelcastPort = caps.isKubernetes
    ? Number(primaryCfg['hazelcast_port']) || '-'
    : nodes.find((node) => node.hazelcast_port > 0)?.hazelcast_port || '-';
  const httpPortLabel = caps.isKubernetes
    ? k8sMasterHttpPort || '-'
    : enableHTTP === false
      ? t('cluster.httpDisabled')
      : webUINode?.api_port || '-';
  const masterCount = caps.isKubernetes
    ? (k8sPods || []).filter((pod) => pod.role === 'master').length
    : nodes.filter(
        (n) => n.role === NodeRole.MASTER || n.role === NodeRole.MASTER_WORKER,
      ).length;
  const workerCount = caps.isKubernetes
    ? (k8sPods || []).filter((pod) => pod.role === 'worker').length
    : nodes.filter(
        (n) => n.role === NodeRole.WORKER || n.role === NodeRole.MASTER_WORKER,
      ).length;
  const modeKey = `cluster.modes.${cluster.deployment_mode}`;
  const modeLabel = t.has(modeKey) ? t(modeKey) : cluster.deployment_mode;

  const effectiveHealth =
    clusterStatus?.health_status ?? cluster.health_status ?? HealthStatus.UNKNOWN;
  const healthReasons = (clusterStatus?.health_reasons ?? []).filter(
    (reason) => Boolean(reason?.trim()),
  );
  const healthReasonDetails = clusterStatus?.health_reason_details ?? [];

  const formatHealthReasonDetail = (
    detail: ClusterHealthReason,
    legacyReason?: string,
  ): string => {
    const node = detail.node?.trim() ?? '';
    switch (detail.code) {
      case 'node_offline':
        return t('cluster.overview.healthReasons.nodeOffline', {node});
      case 'process_not_running':
        return node
          ? t('cluster.overview.healthReasons.processNotRunning', {
              node,
              status: detail.status ?? '',
            })
          : t('cluster.overview.healthReasons.processNotRunningGeneric', {
              status: detail.status ?? '',
            });
      case 'member_split_brain':
        return t('cluster.overview.healthReasons.memberSplitBrain', {
          node,
          observed: detail.observed_members ?? 0,
          expected: detail.expected_members ?? 0,
        });
      case 'metrics_endpoint_down':
        return t('monitoringCenter.alerts.payloadReasons.metrics_endpoint_down');
      case 'engine_not_ready':
        return node
          ? t('cluster.overview.healthReasons.engineNotReady', {
              node,
              detail: detail.detail ?? '',
            })
          : t('cluster.overview.healthReasons.engineNotReadyGeneric', {
              detail: detail.detail ?? detail.status ?? '',
            });
      case 'k8s_pods_starting':
        return t('cluster.overview.healthReasons.k8sPodsStarting', {
          status: detail.status ?? '',
        });
      case 'k8s_pods_not_ready':
        return t('cluster.overview.healthReasons.k8sPodsNotReady', {
          status: detail.status ?? '',
        });
      case 'k8s_boot_failed':
        return t('cluster.overview.healthReasons.k8sBootFailed', {
          detail: detail.detail ?? '',
        });
      case 'proxy_unhealthy':
        return t('cluster.overview.healthReasons.proxyUnhealthy', {
          detail: detail.detail ?? '',
        });
      default:
        return localizeLegacyHealthReason(
          legacyReason ?? detail.detail ?? detail.code,
          locale,
        );
    }
  };

  const healthItems: string[] =
    healthReasonDetails.length > 0
      ? healthReasonDetails.map((detail, idx) =>
          formatHealthReasonDetail(detail, healthReasons[idx]),
        )
      : healthReasons.map((reason) =>
          localizeLegacyHealthReason(reason, locale),
        );
  const isHealthStarting =
    effectiveHealth === HealthStatus.UNKNOWN &&
    healthReasonDetails.length > 0 &&
    healthReasonDetails.every((detail) => detail.code === 'k8s_pods_starting');
  const onlineNodes = clusterStatus?.online_nodes ?? cluster.online_nodes ?? 0;
  const totalNodes = clusterStatus?.total_nodes ?? nodes.length;
  const activeAlerts1h = monitoringOverview?.stats.active_alerts_1h ?? 0;
  const crashed24h = monitoringOverview?.stats.crashed_events_24h ?? 0;
  const restartFailed24h =
    monitoringOverview?.stats.restart_failed_events_24h ?? 0;
  const autoMonitorEnabled = monitoringOverview?.monitor_config?.auto_monitor;

  const healthLabelKey = `cluster.healthStatuses.${effectiveHealth}`;
  const healthLabel = t.has(healthLabelKey)
    ? t(healthLabelKey)
    : effectiveHealth;

  const eventChannelStateLabel = eventChannel
    ? t(`cluster.eventChannel.state.${eventChannel.state}`)
    : t('cluster.overview.eventChannelNotConfigured');
  const eventChannelSubtext = !eventChannel
    ? '-'
    : !eventChannel.supported
      ? t('cluster.overview.eventChannelUnsupportedShort')
      : eventChannel.last_event_at
        ? t('cluster.eventChannel.lastEvent', {
            time: formatDateTimeMinuteTz(eventChannel.last_event_at),
          })
        : eventChannel.enabled
          ? eventChannel.report_non_terminal
            ? t('cluster.eventChannel.modeFull')
            : t('cluster.eventChannel.modeTerminal')
          : t('cluster.eventChannel.state.disabled');

  return (
    <div className='space-y-4' data-testid='cluster-overview-panel'>
      {healthItems.length > 0 ? (
        <ArcAlert
          tone={isHealthStarting ? 'info' : 'danger'}
          title={
            isHealthStarting
              ? t('cluster.overview.healthStartingTitle')
              : t('cluster.overview.healthAlertTitle')
          }
          data-testid='cluster-overview-health-alert'
        >
          <ul className='mt-1.5 list-disc space-y-1 pl-4 text-xs'>
            {healthItems.map((item, idx) => {
              const reason = healthReasonDetails[idx];
              const matches = nodes.filter((n) =>
                reason?.node_id
                  ? n.id === reason.node_id
                  : reason?.node &&
                    [n.host_name, n.host_ip, `#${n.id}`].includes(reason.node),
              );
              const node = matches.length === 1
                ? matches[0]
                : !reason?.node_id && nodes.length === 1 ? nodes[0] : undefined;
              return (
                <li key={idx} className='break-words'>
                  {item}
                  {reason && ['engine_not_ready', 'metrics_endpoint_down'].includes(reason.code) && (
                    <MetricGuidance
                      reason={reason.code}
                      host={node?.host_ip}
                      nodeId={reason.node_id || node?.id}
                      role={node?.role}
                      port={reason.metrics_port || node?.hazelcast_port || node?.worker_port}
                      path={reason.metrics_path}
                      onConfigs={onGoConfigs}
                    />
                  )}
                </li>
              );
            })}
          </ul>
        </ArcAlert>
      ) : null}

      <div className='rounded-(--radius-panel) border border-(--border) bg-card px-6 py-5'>
        <section className='space-y-4 pb-5'>
          <div className='space-y-1'>
            <h3 className='text-sm font-semibold text-foreground'>
              {t('cluster.clusterInfo')}
            </h3>
            {cluster.description ? (
              <p className='text-xs text-muted-foreground'>
                {cluster.description}
              </p>
            ) : null}
          </div>

          <div
            className={
              caps.isKubernetes
                ? 'grid gap-3 md:grid-cols-3'
                : 'grid gap-3 md:grid-cols-[minmax(0,2fr)_minmax(0,1fr)]'
            }
          >
            <div className='min-w-0 space-y-1'>
              <div className='text-xs text-muted-foreground'>
                {caps.isKubernetes
                  ? t('cluster.k8s.namespace')
                  : t('cluster.installDir')}
              </div>
              <div className='flex items-center gap-2 rounded-md bg-muted/50 px-3 py-2 font-mono text-xs'>
                <TruncatedText
                  text={caps.isKubernetes ? k8sNamespace : cluster.install_dir}
                  fallback='-'
                  mono
                  alwaysTooltip
                  className='min-w-0 flex-1 text-foreground'
                />
                {(caps.isKubernetes ? k8sNamespace : cluster.install_dir) ? (
                  <CopyButton
                    value={
                      caps.isKubernetes ? k8sNamespace : cluster.install_dir
                    }
                    label={t('common.copy')}
                    variant='plain'
                    iconOnly
                    className='h-5 w-5 min-h-0 shrink-0'
                  />
                ) : null}
              </div>
            </div>

            {caps.isKubernetes ? (
              <div className='min-w-0 space-y-1'>
                <div className='text-xs text-muted-foreground'>
                  {t('cluster.k8s.upgradeCurrentImage')}
                </div>
                <div
                  className='flex items-center gap-2 rounded-md bg-muted/50 px-3 py-2 font-mono text-xs'
                  data-testid='cluster-overview-k8s-image'
                >
                  <TruncatedText
                    text={k8sImage}
                    fallback='-'
                    mono
                    alwaysTooltip
                    className='min-w-0 flex-1 text-foreground'
                  />
                  {k8sImage ? (
                    <CopyButton
                      value={k8sImage}
                      label={t('common.copy')}
                      variant='plain'
                      iconOnly
                      className='h-5 w-5 min-h-0 shrink-0'
                    />
                  ) : null}
                </div>
              </div>
            ) : null}

            <div className='min-w-0 space-y-1'>
              <div className='text-xs text-muted-foreground'>
                {t('cluster.clusterCode')}
              </div>
              <div className='flex items-center gap-2 rounded-md bg-muted/50 px-3 py-2 font-mono text-xs'>
                <TruncatedText
                  text={cluster.cluster_code}
                  fallback='-'
                  mono
                  alwaysTooltip
                  className='min-w-0 flex-1 text-foreground'
                />
                {cluster.cluster_code ? (
                  <CopyButton
                    value={cluster.cluster_code}
                    label={t('common.copy')}
                    variant='plain'
                    iconOnly
                    className='h-5 w-5 min-h-0 shrink-0'
                  />
                ) : null}
              </div>
            </div>
          </div>

          <dl className='grid grid-cols-2 gap-x-6 gap-y-4 pt-1 text-xs md:grid-cols-4'>
            <div className='min-w-0 space-y-1'>
              <dt className='text-muted-foreground'>{t('cluster.version')}</dt>
              <dd className='flex flex-wrap items-center gap-1.5 font-mono text-sm font-medium tabular-nums'>
                <span>{cluster.version || '-'}</span>
                <NeutralChip>{caps.deployModeLabel}</NeutralChip>
                {caps.isK8sAppTemplate ? (
                  <SoftChip tone='blue'>
                    {t('cluster.k8s.appTemplateBadge')}
                  </SoftChip>
                ) : caps.isK8sAppInstance ? (
                  <SoftChip tone='amber'>
                    {t('cluster.k8s.appInstanceBadge')}
                  </SoftChip>
                ) : (
                  <NeutralChip>{modeLabel}</NeutralChip>
                )}
              </dd>
            </div>

            {caps.isK8sAppTemplate ? (
              <div className='min-w-0 space-y-1'>
                <dt className='text-muted-foreground'>
                  {t('cluster.k8s.configSourceLabel')}
                </dt>
                <dd className='flex flex-wrap items-center gap-1.5'>
                  <NeutralChip>
                    {appConfigSource?.mode
                      ? t(`cluster.k8s.configSource_${appConfigSource.mode}`)
                      : t('cluster.k8s.configSource_image_default')}
                  </NeutralChip>
                  {configMapName ? (
                    <span className='truncate font-mono text-[11px] text-muted-foreground'>
                      {configMapName}
                    </span>
                  ) : null}
                </dd>
              </div>
            ) : null}

            <div className='min-w-0 space-y-1'>
              <dt className='text-muted-foreground'>
                {t('cluster.hazelcastPort')}
              </dt>
              <dd className='font-mono text-sm font-medium tabular-nums'>
                {hazelcastPort}
              </dd>
            </div>

            <div className='min-w-0 space-y-1'>
              <dt className='text-muted-foreground'>{t('cluster.httpPort')}</dt>
              <dd className='font-mono text-sm font-medium tabular-nums'>
                {httpPortLabel}
              </dd>
            </div>

            {caps.supportsWebUI ? (
              <div className='min-w-0 space-y-1'>
                <dt className='text-muted-foreground'>
                  {t('cluster.webUiStatus')}
                </dt>
                <dd
                  className='text-sm font-medium'
                  data-testid='cluster-overview-webui-status'
                >
                  {hasWebUI
                    ? t('common.enabled')
                    : isSeatunnelVersionAtLeast(cluster.version, '2.3.9')
                      ? t('cluster.httpDisabled')
                      : t('cluster.versionUnsupported')}
                </dd>
              </div>
            ) : null}

            {!caps.isKubernetes && !isReadOnly ? (
            <div className='col-span-2 min-w-0 space-y-1.5'>
              <dt className='text-muted-foreground'>
                {t('cluster.logOutputMode')}
              </dt>
              <dd className='max-w-[280px]'>
                <Select
                  aria-label={t('cluster.logOutputMode')}
                  data-testid='cluster-overview-log-mode-select'
                  value={currentLogMode}
                  disabled={logModeSwitching}
                  onValueChange={(val) => {
                    if (
                      !logModeSwitching &&
                      (val === 'per_job' || val === 'mixed') &&
                      val !== currentLogMode
                    ) {
                      setPendingLogMode(val);
                    }
                  }}
                  options={[
                    {
                      value: 'per_job',
                      label: t('config.jobLogModePerJobBadge'),
                    },
                    {
                      value: 'mixed',
                      label: t('config.jobLogModeMixedBadge'),
                    },
                  ]}
                />
              </dd>
            </div>
            ) : null}

            <div className='min-w-0 space-y-1'>
              <dt className='text-muted-foreground'>
                {t('cluster.createdAt')}
              </dt>
              <dd className='font-mono text-xs text-muted-foreground tabular-nums'>
                {formatDateTimeMinuteTz(cluster.created_at)}
              </dd>
            </div>

            <div className='min-w-0 space-y-1'>
              <dt className='text-muted-foreground'>
                {t('cluster.updatedAt')}
              </dt>
              <dd className='font-mono text-xs text-muted-foreground tabular-nums'>
                {formatDateTimeMinuteTz(cluster.updated_at)}
              </dd>
            </div>
          </dl>
        </section>

        <section className='space-y-3 border-t-[0.5px] border-border/80 pt-5'>
          <div className='flex flex-wrap items-center justify-between gap-2'>
            <div className='flex flex-wrap items-baseline gap-2'>
              <h3 className='text-sm font-semibold text-foreground'>
                {caps.isK8sAppTemplate
                  ? t('cluster.k8s.appTemplateSummaryTitle')
                  : t('cluster.topologyPreview')}
              </h3>
              {caps.hasPersistentNodes ? (
                <span className='text-xs text-muted-foreground tabular-nums'>
                  {t('cluster.roles.master')}: {masterCount} ·{' '}
                  {t('cluster.roles.worker')}: {workerCount}
                </span>
              ) : null}
            </div>
            <Button
              type='button'
              variant='ghost'
              size='sm'
              onClick={onGoNodes}
            >
              {caps.isK8sAppTemplate
                ? t('cluster.k8s.appRunsTitle')
                : t('cluster.viewAllNodes')}
              <ArrowRight className='size-3.5' aria-hidden />
            </Button>
          </div>

          {caps.isK8sAppTemplate ? (
            <div
              className='rounded-lg bg-muted/35 px-4 py-3 text-xs text-muted-foreground'
              data-testid='cluster-overview-template-summary'
            >
              {t('cluster.k8s.appTemplateNoPersistentNodesHint')}
            </div>
          ) : caps.isKubernetes ? (
            k8sPodsError ? (
              <div className='flex items-center gap-2 py-4'>
                <p className='text-xs text-destructive'>{k8sPodsError}</p>
                {onRetryK8sPods ? (
                  <button
                    type='button'
                    className='text-xs text-primary underline-offset-2 hover:underline'
                    onClick={onRetryK8sPods}
                    data-testid='k8s-pods-retry'
                  >
                    {t('common.retry')}
                  </button>
                ) : null}
              </div>
            ) : (k8sPods || []).length === 0 ? (
              <p className='py-4 text-xs text-muted-foreground'>
                {caps.isK8sAppInstance
                  ? t('cluster.k8s.appInstanceNoRuntimePodsHint')
                  : t('cluster.noNodes')}
              </p>
            ) : (
              <div className='divide-y-[0.5px] divide-border/70'>
                {(k8sPods || []).map((pod) => (
                  <div
                    key={pod.name}
                    className='grid grid-cols-1 items-center gap-2 py-2.5 text-xs md:grid-cols-[minmax(0,1.2fr)_minmax(0,1.4fr)_auto]'
                  >
                    <div className='flex min-w-0 items-center gap-2.5'>
                      <span className='truncate font-mono font-medium text-foreground'>
                        {pod.name}
                      </span>
                      <span className='truncate font-mono text-muted-foreground tabular-nums'>
                        {pod.pod_ip || '-'}
                      </span>
                    </div>
                    <div className='flex min-w-0 items-center gap-2 font-mono text-[11px] text-muted-foreground'>
                      {pod.role ? (
                        <span className='whitespace-nowrap'>{pod.role}</span>
                      ) : null}
                    </div>
                    <span className='justify-self-end'>
                      {isK8sPodReadyHealthy(pod) ? (
                        <SoftChip tone='emerald'>
                          {t('cluster.k8s.filterReady')}
                        </SoftChip>
                      ) : (
                        <SoftChip tone={getK8sPodBadgeTone(pod)}>
                          {pod.phase || t('cluster.k8s.filterAbnormal')}
                        </SoftChip>
                      )}
                    </span>
                  </div>
                ))}
              </div>
            )
          ) : nodes.length === 0 ? (
            <p className='py-4 text-xs text-muted-foreground'>
              {t('cluster.noNodes')}
            </p>
          ) : (
            <div className='divide-y-[0.5px] divide-border/70'>
              {nodes.map((node) => {
                const roleKey = `cluster.roles.${getRoleKey(node.role)}`;
                const roleLabel = t.has(roleKey) ? t(roleKey) : node.role;
                const runtime = nodeJavaRuntimes?.[node.id];
                const jdkLabel =
                  runtime?.status === 'ok' && runtime.version
                    ? t('cluster.overview.jdkMajor', {version: runtime.version})
                    : null;
                const portParts: string[] = [];
                if (node.hazelcast_port > 0) {
                  portParts.push(`HZ:${node.hazelcast_port}`);
                }
                if (node.api_port > 0) {
                  portParts.push(`HTTP:${node.api_port}`);
                }
                return (
                  <div
                    key={node.id}
                    className='grid grid-cols-1 items-center gap-2 py-2.5 text-xs md:grid-cols-[minmax(0,1.2fr)_minmax(0,1.4fr)_auto]'
                  >
                    <div className='flex min-w-0 items-center gap-2.5'>
                      <span className='truncate font-medium text-foreground'>
                        {node.host_name || `#${node.id}`}
                      </span>
                      <span className='truncate font-mono text-muted-foreground tabular-nums'>
                        {node.host_ip || '-'}
                      </span>
                    </div>

                    <div className='flex min-w-0 flex-wrap items-center gap-x-4 gap-y-1 font-mono text-[11px] text-muted-foreground tabular-nums'>
                      {portParts.length > 0 ? (
                        <span className='whitespace-nowrap'>
                          {portParts.join(' · ')}
                        </span>
                      ) : null}
                      {jdkLabel ? (
                        <span
                          className='whitespace-nowrap'
                          title={
                            runtime?.status === 'ok'
                              ? runtime.java_home || node.java_home
                              : node.java_home
                          }
                        >
                          {jdkLabel}
                        </span>
                      ) : null}
                    </div>

                    <div className='flex shrink-0 items-center gap-2.5 md:justify-end'>
                      <NeutralChip>{roleLabel}</NeutralChip>
                      <span className='w-20 text-right font-mono text-[11px] text-muted-foreground tabular-nums'>
                        PID {node.process_pid || '-'}
                      </span>
                      <NodeStatusChip status={node.status} />
                    </div>
                  </div>
                );
              })}
            </div>
          )}
        </section>
      </div>

      <ClusterEmbeddedMonitoring
        cluster={cluster}
        nodes={nodes}
        k8sPods={k8sPods}
        onOpenSheet={onOpenObservabilitySheet}
      />

      <div className='rounded-(--radius-panel) border border-(--border) bg-card px-6 py-5'>
        <section className='space-y-3 pb-5'>
          <div className='flex flex-wrap items-center justify-between gap-2'>
            <h3 className='text-sm font-semibold text-foreground'>
              {t('cluster.overview.runtimeAndOps')}
            </h3>
            <Button
              type='button'
              variant='ghost'
              size='sm'
              onClick={() => onGoRuntime('checkpoint')}
            >
              {t('cluster.manageStorage')}
              <ArrowRight className='size-3.5' aria-hidden />
            </Button>
          </div>

          <div className='grid gap-3 md:grid-cols-2'>
            <button
              type='button'
              onClick={() => onGoRuntime('checkpoint')}
              className='min-w-0 space-y-1.5 rounded-lg bg-muted/35 px-4 py-3 text-left transition-colors hover:bg-muted/55'
            >
              <div className='flex items-center justify-between gap-2'>
                <span className='text-xs font-medium text-foreground'>
                  {t('installer.checkpointConfig')}
                </span>
                <NeutralChip className='font-mono uppercase'>
                  {runtimeStorage?.checkpoint?.storage_type ||
                    (caps.isK8sAppTemplate &&
                    (!appConfigSource?.mode ||
                      appConfigSource.mode === 'image_default')
                      ? t('cluster.k8s.configSource_image_default')
                      : 'Local')}
                </NeutralChip>
              </div>
              <TruncatedText
                text={runtimeStorage?.checkpoint?.namespace || configMapName}
                mode='path'
                mono
                className='text-xs text-muted-foreground'
              />
            </button>

            <button
              type='button'
              onClick={() => onGoRuntime('imap')}
              className='min-w-0 space-y-1.5 rounded-lg bg-muted/35 px-4 py-3 text-left transition-colors hover:bg-muted/55'
            >
              <div className='flex items-center justify-between gap-2'>
                <span className='text-xs font-medium text-foreground'>
                  {t('installer.runtimeStorage.imapTitle')}
                </span>
                <NeutralChip className='font-mono uppercase'>
                  {runtimeStorage?.imap?.storage_type ||
                    (caps.isK8sAppTemplate &&
                    (!appConfigSource?.mode ||
                      appConfigSource.mode === 'image_default')
                      ? t('cluster.k8s.configSource_image_default')
                      : 'Local')}
                </NeutralChip>
              </div>
              <TruncatedText
                text={runtimeStorage?.imap?.namespace || configMapName}
                mode='path'
                mono
                className='text-xs text-muted-foreground'
              />
            </button>

            {caps.supportsCompanionProxy ? (
              <button
                type='button'
                onClick={() => onGoRuntime('proxy')}
                data-testid='cluster-overview-proxy-summary'
                className='min-w-0 space-y-1.5 rounded-lg bg-muted/35 px-4 py-3 text-left transition-colors hover:bg-muted/55'
              >
                <div className='flex items-center justify-between gap-2'>
                  <span className='text-xs font-medium text-foreground'>
                    {t('cluster.stxJavaProxy.title')}
                  </span>
                  <SoftChip
                    tone={
                      stxJavaProxy?.healthy
                        ? 'emerald'
                        : stxJavaProxy?.running
                          ? 'amber'
                          : 'muted'
                    }
                    className='font-medium'
                  >
                    {stxJavaProxy?.healthy
                      ? t('cluster.stxJavaProxy.healthy')
                      : stxJavaProxy?.running
                        ? t('cluster.stxJavaProxy.unhealthy')
                        : t('cluster.stxJavaProxy.stopped')}
                  </SoftChip>
                </div>
                <TruncatedText
                  text={stxJavaProxy?.endpoint}
                  mono
                  className='text-xs text-muted-foreground tabular-nums'
                />
              </button>
            ) : null}

            {caps.supportsEventChannel ? (
              <button
                type='button'
                onClick={() => onGoConfigs?.()}
                data-testid='cluster-overview-event-channel-summary'
                className='min-w-0 space-y-1.5 rounded-lg bg-muted/35 px-4 py-3 text-left transition-colors hover:bg-muted/55'
              >
                <div className='flex items-center justify-between gap-2'>
                  <span className='text-xs font-medium text-foreground'>
                    {t('cluster.eventChannel.title')}
                  </span>
                  <SoftChip tone={eventChannelTone(eventChannel?.state)}>
                    {eventChannelStateLabel}
                  </SoftChip>
                </div>
                <TruncatedText
                  text={eventChannelSubtext}
                  mono
                  className='text-xs text-muted-foreground tabular-nums'
                />
              </button>
            ) : null}
          </div>
        </section>

        <section className='space-y-3 border-t-[0.5px] border-border/80 pt-5'>
          <div className='flex flex-wrap items-center justify-between gap-2'>
            <h3 className='text-sm font-semibold text-foreground'>
              {t('cluster.overview.opsStatus')}
            </h3>
            <div className='flex flex-wrap items-center gap-1.5'>
              {onStartInspection ? (
                <Button
                  type='button'
                  variant='secondary'
                  size='sm'
                  loading={inspectionStarting}
                  onClick={onStartInspection}
                >
                  <Activity className='size-3.5' aria-hidden />
                  {t('cluster.overview.startInspection')}
                </Button>
              ) : null}
              {onGoOps ? (
                <Button
                  type='button'
                  variant='ghost'
                  size='sm'
                  onClick={onGoOps}
                >
                  {t('cluster.overview.openOpsTab')}
                  <ArrowRight className='size-3.5' aria-hidden />
                </Button>
              ) : null}
            </div>
          </div>

          <dl className='grid grid-cols-2 gap-x-6 gap-y-4 text-xs md:grid-cols-4'>
            <div className='min-w-0 space-y-1'>
              <dt className='text-muted-foreground'>
                {t('cluster.overview.healthSummary')}
              </dt>
              <dd className='flex flex-wrap items-center gap-2'>
                <SoftChip
                  tone={
                    caps.isK8sAppTemplate &&
                    effectiveHealth !== HealthStatus.UNHEALTHY &&
                    String(effectiveHealth) !== 'degraded'
                      ? 'emerald'
                      : healthChipTone(effectiveHealth)
                  }
                >
                  {caps.isK8sAppTemplate &&
                  effectiveHealth !== HealthStatus.UNHEALTHY &&
                  String(effectiveHealth) !== 'degraded'
                    ? t('cluster.k8s.appTemplateReadyStatus')
                    : healthLabel}
                </SoftChip>
                {caps.hasPersistentNodes ? (
                  <span className='font-mono text-[11px] text-muted-foreground tabular-nums'>
                    {t('cluster.overview.nodesOnlineRatio', {
                      online: onlineNodes,
                      total: totalNodes,
                    })}
                  </span>
                ) : caps.isK8sAppTemplate ? (
                  <span className='text-[11px] text-muted-foreground'>
                    {t('cluster.k8s.appTemplateNoNodesShort')}
                  </span>
                ) : (
                  <span className='font-mono text-[11px] text-muted-foreground tabular-nums'>
                    {(k8sPods || []).length > 0
                      ? `${(k8sPods || []).filter((pod) => pod.ready).length} / ${(k8sPods || []).length} Pods`
                      : t('cluster.k8s.ephemeralLabel')}
                  </span>
                )}
              </dd>
            </div>

            <div className='min-w-0 space-y-1'>
              <dt className='text-muted-foreground'>
                {t('cluster.overview.activeAlerts1h')}
              </dt>
              <dd className='flex items-baseline gap-2 tabular-nums'>
                <span
                  className={`font-mono text-sm font-semibold ${
                    activeAlerts1h > 0
                      ? 'text-rose-500 dark:text-rose-400'
                      : 'text-foreground'
                  }`}
                >
                  {activeAlerts1h}
                </span>
                {onOpenMonitoring ? (
                  <button
                    type='button'
                    onClick={onOpenMonitoring}
                    className='text-[11px] text-muted-foreground transition-colors hover:text-foreground'
                  >
                    {t('cluster.overview.viewAlerts')}
                  </button>
                ) : null}
              </dd>
            </div>

            <div className='min-w-0 space-y-1'>
              <dt className='text-muted-foreground'>
                {t('cluster.overview.errorGroups')}
              </dt>
              <dd className='flex items-baseline gap-2 tabular-nums'>
                <span className='font-mono text-sm font-semibold text-foreground'>
                  {diagnosticsGroupTotal}
                </span>
                {onOpenDiagnostics ? (
                  <button
                    type='button'
                    onClick={onOpenDiagnostics}
                    className='text-[11px] text-muted-foreground transition-colors hover:text-foreground'
                  >
                    {t('cluster.overview.viewErrors')}
                  </button>
                ) : null}
              </dd>
            </div>

            <div className='min-w-0 space-y-1'>
              <dt className='text-muted-foreground'>
                {t('cluster.overview.autoMonitor')}
              </dt>
              <dd className='space-y-0.5'>
                <div className='flex items-center gap-1.5'>
                  <SoftChip tone={autoMonitorEnabled ? 'emerald' : 'muted'}>
                    {autoMonitorEnabled
                      ? t('cluster.overview.autoMonitorEnabled')
                      : t('cluster.overview.autoMonitorDisabled')}
                  </SoftChip>
                </div>
                <div className='font-mono text-[11px] text-muted-foreground tabular-nums'>
                  {t('cluster.overview.events24h', {
                    crashed: crashed24h,
                    failed: restartFailed24h,
                  })}
                </div>
              </dd>
            </div>
          </dl>
        </section>
      </div>

      <ConfirmDialog
        open={pendingLogMode !== null}
        onOpenChange={(open) => {
          if (!open) {
            setPendingLogMode(null);
          }
        }}
        title={t('config.switchLogModeConfirmTitle')}
        description={
          pendingLogMode
            ? t('config.switchLogModeConfirmDesc', {
                mode:
                  pendingLogMode === 'per_job'
                    ? t('config.jobLogModePerJobBadge')
                    : t('config.jobLogModeMixedBadge'),
              })
            : ''
        }
        cancelLabel={t('common.cancel')}
        confirmLabel={t('config.switchLogModeConfirmAction')}
        loading={logModeSwitching}
        onConfirm={async () => {
          if (!pendingLogMode) {
            return;
          }
          await onSwitchJobLogMode(pendingLogMode);
          setPendingLogMode(null);
        }}
      />
    </div>
  );
}
