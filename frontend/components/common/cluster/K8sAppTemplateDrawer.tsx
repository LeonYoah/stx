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

import {useCallback, useEffect, useMemo, useRef, useState} from 'react';
import {useRouter} from 'next/navigation';
import {useTranslations} from 'next-intl';
import {ArrowRight, Bug} from 'lucide-react';
import {
  AnimatedMoreHorizontalIcon as MoreHorizontal,
  AnimatedPencilIcon as Pencil,
  AnimatedRefreshCwIcon as RefreshCw,
  AnimatedTrash2Icon as Trash2,
} from '@/components/icons/animated';
import {Alert} from '@/components/arc/alert/alert';
import {Button} from '@/components/arc/button/button';
import {Drawer, DrawerContent} from '@/components/arc/drawer/drawer';
import {
  DropdownMenu,
  type DropdownItem,
} from '@/components/arc/dropdown-menu/dropdown-menu';
import {EmptyState} from '@/components/arc/empty-state/empty-state';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {Skeleton} from '@/components/arc/skeleton/skeleton';
import {deriveK8sHeapMB} from '@/components/common/k8s/K8sMemorySizing';
import {
  NeutralChip,
  SegmentedPanelTransition,
  SoftChip,
  TruncatedText,
} from '@/components/common/layout';
import {
  getClusterAppConfigSource,
  getClusterCapabilitiesFromCluster,
  getClusterConfigBlocks,
  getClusterConfigMapName,
  getClusterK8sImage,
  getClusterK8sNamespace,
  getClusterMasterPort,
  getK8sAppTemplateDefaults,
} from '@/lib/cluster-capabilities';
import {
  defaultAppEnableHazelcastRestV1,
  supportsAppMasterHttpV2,
} from '@/lib/seatunnel-version';
import {useOnboardingOptional} from '@/components/common/onboarding/OnboardingContext';
import {EngineEventChannelCard} from './EngineEventChannelCard';
import services from '@/lib/services';
import type {
  ClusterInfo,
  StxJavaProxyStatus,
} from '@/lib/services/cluster/types';
import {ClusterConfigs} from './ClusterConfigs';
import {ClusterPlugins} from './ClusterPlugins';
import {ClusterStatusChip} from './ClusterStatusChip';
import {ClusterEmbeddedMonitoring} from './detail/ClusterEmbeddedMonitoring';
import {K8sAppRunsPanel} from './K8sAppRunsPanel';
import {StxJavaProxyPanel} from './StxJavaProxyPanel';

export type K8sTemplatePanel = 'overview' | 'runs' | 'configs' | 'proxy';

const K8S_TEMPLATE_PANEL_ORDER: readonly K8sTemplatePanel[] = [
  'overview',
  'runs',
  'configs',
  'proxy',
];

export function parseK8sTemplatePanel(raw?: string | null): K8sTemplatePanel {
  switch (raw) {
    case 'runs':
    case 'configs':
    case 'proxy':
      return raw;
    default:
      return 'overview';
  }
}

export function mapClusterDetailTabToTemplatePanel(
  tab?: string | null,
): K8sTemplatePanel {
  switch (tab) {
    case 'nodes':
      return 'runs';
    case 'configs':
      return 'configs';
    case 'plugins':
    case 'runtime':
    case 'storage':
    case 'proxy':
    case 'webui':
      return 'proxy';
    default:
      return 'overview';
  }
}

function readNum(value: unknown, fallback: number): number {
  const n = Number(value);
  return Number.isFinite(n) && n >= 0 ? n : fallback;
}

function readPositiveNum(value: unknown, fallback: number): number {
  const n = Number(value);
  return Number.isFinite(n) && n > 0 ? n : fallback;
}

export interface K8sAppTemplateDrawerProps {
  open: boolean;
  templateId: number | null;
  initialCluster?: ClusterInfo | null;
  panel: K8sTemplatePanel;
  onPanelChange: (panel: K8sTemplatePanel) => void;
  onOpenChange: (open: boolean) => void;
  onEdit: (template: ClusterInfo) => void;
  onDelete: (template: ClusterInfo) => void;
  onRedirectNonTemplate?: (cluster: ClusterInfo) => void;
  refreshTick?: number;
}

export function K8sAppTemplateDrawer({
  open,
  templateId,
  initialCluster = null,
  panel,
  onPanelChange,
  onOpenChange,
  onEdit,
  onDelete,
  onRedirectNonTemplate,
  refreshTick = 0,
}: K8sAppTemplateDrawerProps) {
  const t = useTranslations();
  const router = useRouter();
  const onboarding = useOnboardingOptional();
  const bindTargetCluster = onboarding?.bindTargetCluster;
  const onboardingReady = onboarding?.ready;
  const onboardingFinished = onboarding?.state.finished;

  useEffect(() => {
    if (
      !open ||
      !onboardingReady ||
      onboardingFinished ||
      !(templateId && templateId > 0)
    ) {
      return;
    }
    bindTargetCluster?.(templateId);
  }, [
    open,
    templateId,
    onboardingReady,
    onboardingFinished,
    bindTargetCluster,
  ]);

  const [cluster, setCluster] = useState<ClusterInfo | null>(() =>
    initialCluster && templateId && initialCluster.id === templateId
      ? initialCluster
      : null,
  );
  const [loading, setLoading] = useState(false);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [proxyStatus, setProxyStatus] = useState<StxJavaProxyStatus | null>(
    null,
  );
  const [proxyLoading, setProxyLoading] = useState(false);
  const [localRefreshTick, setLocalRefreshTick] = useState(0);

  const reqSeqRef = useRef(0);
  const proxyReqSeqRef = useRef(0);
  const onRedirectRef = useRef(onRedirectNonTemplate);
  onRedirectRef.current = onRedirectNonTemplate;

  useEffect(() => {
    if (initialCluster && templateId && initialCluster.id === templateId) {
      setCluster(initialCluster);
    } else {
      setCluster(null);
      setLoadError(null);
      setProxyStatus(null);
    }
  }, [initialCluster, templateId]);

  const loadProxyStatus = useCallback(async () => {
    if (!templateId) {
      setProxyStatus(null);
      return null;
    }
    const seq = ++proxyReqSeqRef.current;
    setProxyLoading(true);
    try {
      const result =
        await services.cluster.getStxJavaProxyStatusSafe(templateId);
      if (seq !== proxyReqSeqRef.current) {
        return null;
      }
      if (!result.success || !result.data) {
        setProxyStatus(null);
        return null;
      }
      setProxyStatus(result.data);
      return result.data;
    } finally {
      if (seq === proxyReqSeqRef.current) {
        setProxyLoading(false);
      }
    }
  }, [templateId]);

  const loadTemplate = useCallback(
    async (options?: {silent?: boolean}) => {
      if (!templateId) {
        return;
      }
      const seq = ++reqSeqRef.current;
      if (!options?.silent) {
        setLoading(true);
      }
      setLoadError(null);
      try {
        const result = await services.cluster.getClusterSafe(templateId);
        if (seq !== reqSeqRef.current) {
          return;
        }
        if (!result.success || !result.data) {
          setCluster(null);
          setLoadError(result.error || t('cluster.k8s.templateNotFound'));
          return;
        }
        const loaded = result.data;
        const caps = getClusterCapabilitiesFromCluster(loaded);
        if (!caps.isK8sAppTemplate) {
          setCluster(null);
          if (onRedirectRef.current) {
            onRedirectRef.current(loaded);
            return;
          }
          setLoadError(
            t('cluster.k8s.templateNotTemplateError', {id: loaded.id}),
          );
          return;
        }
        setCluster(loaded);
        if (caps.supportsCompanionProxy) {
          void loadProxyStatus();
        }
      } finally {
        if (seq === reqSeqRef.current) {
          setLoading(false);
        }
      }
    },
    [loadProxyStatus, t, templateId],
  );

  useEffect(() => {
    if (!open || !templateId) {
      return;
    }
    void loadTemplate();
  }, [loadTemplate, open, refreshTick, templateId]);

  const handleHeaderRefresh = useCallback(() => {
    setLocalRefreshTick((prev) => prev + 1);
    void loadTemplate({silent: true});
    void loadProxyStatus();
  }, [loadProxyStatus, loadTemplate]);

  const caps = useMemo(
    () => getClusterCapabilitiesFromCluster(cluster),
    [cluster],
  );
  const {appCfg, k8sCfg} = useMemo(
    () => getClusterConfigBlocks(cluster),
    [cluster],
  );
  const k8sNamespace = getClusterK8sNamespace(cluster);
  const k8sImage = getClusterK8sImage(cluster);
  const k8sConfigMapName = getClusterConfigMapName(cluster);
  const appConfigSource = getClusterAppConfigSource(cluster);
  const masterPort = getClusterMasterPort(cluster) || 5801;
  const masterHttpPort =
    appCfg['master_http_port'] !== undefined
      ? readNum(appCfg['master_http_port'], 0)
      : supportsAppMasterHttpV2(cluster?.version)
        ? 8080
        : 0;
  const enableHazelcastRestV1 =
    appCfg['enable_hazelcast_rest_v1'] !== undefined
      ? Boolean(appCfg['enable_hazelcast_rest_v1'])
      : defaultAppEnableHazelcastRestV1(cluster?.version);

  const jpCfg = (appCfg['java_proxy'] ||
    k8sCfg['java_proxy'] ||
    {}) as Record<string, unknown>;
  const proxyModeRaw = String(
    jpCfg['mode'] || (jpCfg['enabled'] === false ? 'disabled' : 'managed'),
  ).trim();
  const proxyDisabled = proxyModeRaw === 'disabled';
  const proxyPort = readPositiveNum(jpCfg['port'], 18080);

  const templateDefaults = getK8sAppTemplateDefaults(cluster);
  const masterCpu = templateDefaults.master_cpu_cores;
  const masterMem = templateDefaults.master_memory_mb;
  const masterHeap =
    readPositiveNum(appCfg['master_jvm_heap_mb'], 0) ||
    deriveK8sHeapMB(`${masterMem}Mi`);

  const workerCount = templateDefaults.worker_count;
  const workerCpu = templateDefaults.worker_cpu_cores;
  const workerMem = templateDefaults.worker_memory_mb;
  const workerSlots = templateDefaults.worker_slots;
  const workerHeap =
    readPositiveNum(appCfg['worker_jvm_heap_mb'], 0) ||
    deriveK8sHeapMB(`${workerMem}Mi`);

  const activeDeadline = templateDefaults.active_deadline_seconds;
  const retentionSeconds = readNum(appCfg['retention_seconds'], 86400);
  const ephemeralRetentionHours = readNum(
    appCfg['ephemeral_retention_hours'],
    24,
  );
  const serviceAccount = String(appCfg['service_account'] || '-');
  const pullSecrets = Array.isArray(appCfg['image_pull_secrets'])
    ? (appCfg['image_pull_secrets'] as unknown[])
        .map((item) => String(item || '').trim())
        .filter(Boolean)
    : [];
  const rawPullStrategy = String(appCfg['image_pull_strategy'] || '').trim();
  const pullStrategyLabel =
    rawPullStrategy === 'cluster_global'
      ? t('cluster.k8s.pullStrategyClusterGlobal')
      : rawPullStrategy === 'manual' || pullSecrets.length > 0
        ? t('cluster.k8s.pullStrategyManual')
        : t('cluster.k8s.pullStrategyAuto');
  const accessModeRaw = String(
    appCfg['access_mode'] || k8sCfg['access_mode'] || '',
  ).trim();
  const exposeMasterNodePort = Boolean(appCfg['expose_master_node_port']);
  const externalBaseUrl = String(
    appCfg['external_base_url'] || k8sCfg['external_base_url'] || '',
  ).trim();

  const proxyBadgeTone = proxyDisabled
    ? 'muted'
    : proxyStatus?.healthy
      ? 'emerald'
      : proxyStatus?.running
        ? 'amber'
        : 'muted';
  const proxyBadgeLabel = proxyDisabled
    ? t('cluster.k8s.proxyModeDisabled')
    : proxyStatus?.healthy
      ? t('cluster.stxJavaProxy.healthy')
      : proxyStatus?.running
        ? t('cluster.stxJavaProxy.unhealthy')
        : t('cluster.stxJavaProxy.stopped');

  const moreMenuItems: DropdownItem[] = cluster
    ? [
        {
          label: t('cluster.openDiagnostics'),
          icon: <Bug className='size-3.5' aria-hidden />,
          onSelect: () => {
            onOpenChange(false);
            router.push(
              `/diagnostics?tab=errors&cluster_id=${cluster.id}&source=cluster-list`,
            );
          },
        },
        {
          label: t('common.delete'),
          icon: <Trash2 className='size-3.5' aria-hidden />,
          destructive: true,
          separatorBefore: true,
          onSelect: () => onDelete(cluster),
        },
      ]
    : [];

  const titleText =
    cluster?.name ||
    (templateId ? `${t('cluster.k8s.appTemplateBadge')} #${templateId}` : '');

  return (
    <Drawer open={open} onOpenChange={onOpenChange}>
      <DrawerContent
        side='right'
        title={titleText}
        description={cluster?.description || undefined}
        className='arc-compact w-full! sm:max-w-[820px]! xl:max-w-[920px]! [&>div[class*=body]]:flex [&>div[class*=body]]:min-h-0 [&>div[class*=body]]:flex-col [&>div[class*=body]]:overflow-hidden [&>div[class*=body]]:p-0!'
        data-testid='k8s-app-template-drawer'
      >
        <div className='flex min-h-0 flex-1 flex-col overflow-hidden'>
          <div className='shrink-0 space-y-3 border-b-[0.5px] border-border/80 bg-background px-6 py-3'>
            <div className='flex flex-wrap items-center justify-between gap-2'>
              <div className='flex flex-wrap items-center gap-1.5'>
                <SoftChip tone='blue'>
                  {t('cluster.k8s.appTemplateBadge')}
                </SoftChip>
                {cluster ? <ClusterStatusChip cluster={cluster} /> : null}
                {cluster ? (
                  <SoftChip
                    tone={proxyBadgeTone}
                    data-testid='template-drawer-proxy-badge'
                  >
                    {t('cluster.stxJavaProxy.title')} · {proxyBadgeLabel}
                  </SoftChip>
                ) : null}
                {cluster?.version ? (
                  <NeutralChip className='font-mono tabular-nums'>
                    v{cluster.version}
                  </NeutralChip>
                ) : null}
                {cluster ? (
                  <NeutralChip className='font-mono tabular-nums'>
                    {cluster.cluster_code || `#${cluster.id}`}
                  </NeutralChip>
                ) : null}
              </div>

              {cluster ? (
                <div className='flex items-center gap-1.5'>
                  {caps.canEdit ? (
                    <Button
                      type='button'
                      size='sm'
                      variant='secondary'
                      onClick={() => onEdit(cluster)}
                      data-testid='template-drawer-edit-btn'
                    >
                      <Pencil className='size-3.5' aria-hidden />
                      {t('common.edit')}
                    </Button>
                  ) : null}
                  <Button
                    type='button'
                    size='sm'
                    variant='secondary'
                    iconOnly
                    onClick={handleHeaderRefresh}
                    disabled={loading || proxyLoading}
                    aria-label={t('common.refresh')}
                    title={t('common.refresh')}
                    data-testid='template-drawer-refresh-btn'
                  >
                    <RefreshCw
                      className={`size-3.5 ${loading ? 'animate-spin' : ''}`}
                      aria-hidden
                    />
                  </Button>
                  <DropdownMenu
                    items={moreMenuItems}
                    trigger={
                      <Button
                        type='button'
                        size='sm'
                        variant='secondary'
                        iconOnly
                        aria-label={t('common.moreActions')}
                        data-testid='template-drawer-more-btn'
                      >
                        <MoreHorizontal className='size-3.5' aria-hidden />
                      </Button>
                    }
                  />
                </div>
              ) : null}
            </div>

            <SegmentedControl
              label={t('cluster.k8s.templatePanelLabel')}
              value={panel}
              onValueChange={(value) =>
                onPanelChange(parseK8sTemplatePanel(value))
              }
              options={[
                {
                  value: 'overview',
                  label: t('cluster.k8s.templatePanelOverview'),
                },
                {
                  value: 'runs',
                  label: t('cluster.k8s.templatePanelRuns'),
                },
                {
                  value: 'configs',
                  label: t('cluster.k8s.templatePanelConfigs'),
                },
                {
                  value: 'proxy',
                  label: t('cluster.k8s.templatePanelProxy'),
                },
              ]}
            />
          </div>

          <div
            className='min-h-0 min-w-0 flex-1 overflow-y-auto px-6 py-5'
            data-testid='template-drawer-scroll-body'
          >
            {loading && !cluster ? (
              <div
                className='space-y-4'
                data-testid='template-drawer-skeleton'
              >
                <Skeleton className='h-12 w-full' />
                <div className='grid grid-cols-1 gap-4 sm:grid-cols-2'>
                  <Skeleton className='h-14 w-full' />
                  <Skeleton className='h-14 w-full' />
                  <Skeleton className='h-14 w-full sm:col-span-2' />
                </div>
                <Skeleton className='h-28 w-full' />
              </div>
            ) : loadError || !cluster ? (
              <EmptyState
                title={t('cluster.k8s.templateNotFound')}
                description={loadError || t('cluster.k8s.templateLoadError')}
                action={
                  <Button
                    type='button'
                    size='sm'
                    variant='secondary'
                    onClick={() => onOpenChange(false)}
                  >
                    {t('cluster.backToList')}
                  </Button>
                }
              />
            ) : (
              <SegmentedPanelTransition
                activeKey={panel}
                order={K8S_TEMPLATE_PANEL_ORDER}
              >
                {panel === 'overview' ? (
                  <div
                    className='space-y-5'
                    data-testid='template-drawer-panel-overview'
                  >
                <Alert
                  tone='info'
                  title={t('cluster.k8s.appTemplateSummaryTitle')}
                >
                  {t('cluster.k8s.appNoRestartNotice')}
                </Alert>

                <ClusterEmbeddedMonitoring
                  cluster={cluster}
                  nodes={[]}
                  variant='section'
                />

                <section className='space-y-3 border-b-[0.5px] border-border/80 pb-5'>
                  <h4 className='text-xs font-medium text-muted-foreground'>
                    {t('cluster.k8s.templateOverviewConfigTitle')}
                  </h4>
                  <dl className='grid grid-cols-1 gap-x-6 gap-y-3 text-xs sm:grid-cols-2'>
                    <div className='min-w-0 space-y-1'>
                      <dt className='text-muted-foreground'>
                        {t('cluster.k8s.namespace')}
                      </dt>
                      <dd className='truncate font-mono font-medium text-foreground'>
                        {k8sNamespace || '-'}
                      </dd>
                    </div>
                    <div className='min-w-0 space-y-1'>
                      <dt className='text-muted-foreground'>
                        {t('cluster.k8s.targetHost')}
                      </dt>
                      <dd className='font-mono font-medium tabular-nums text-foreground'>
                        {cluster.k8s_host_id ? `#${cluster.k8s_host_id}` : '-'}
                      </dd>
                    </div>
                    <div className='min-w-0 space-y-1 sm:col-span-2'>
                      <dt className='text-muted-foreground'>
                        {t('cluster.k8s.image')}
                      </dt>
                      <dd className='min-w-0 font-medium text-foreground'>
                        <TruncatedText text={k8sImage} mono copyable />
                      </dd>
                    </div>
                    <div className='min-w-0 space-y-1'>
                      <dt className='text-muted-foreground'>
                        {t('cluster.k8s.version')}
                      </dt>
                      <dd className='font-mono font-medium tabular-nums text-foreground'>
                        {cluster.version || '-'}
                      </dd>
                    </div>
                    <div className='min-w-0 space-y-1'>
                      <dt className='text-muted-foreground'>
                        {t('cluster.k8s.serviceAccount')}
                      </dt>
                      <dd className='truncate font-mono font-medium text-foreground'>
                        {serviceAccount}
                      </dd>
                    </div>
                    <div className='min-w-0 space-y-1'>
                      <dt className='text-muted-foreground'>
                        {t('cluster.k8s.accessMode')}
                      </dt>
                      <dd className='space-y-0.5 font-medium text-foreground'>
                        <div>
                          {accessModeRaw === 'external'
                            ? t('cluster.k8s.accessModeExternal')
                            : t('cluster.k8s.accessModeInCluster')}
                        </div>
                        {externalBaseUrl ? (
                          <TruncatedText
                            text={externalBaseUrl}
                            mono
                            copyable
                            className='text-[11px] text-muted-foreground'
                          />
                        ) : null}
                      </dd>
                    </div>
                    {accessModeRaw === 'external' ? (
                      <div
                        className='min-w-0 space-y-1'
                        data-testid='template-drawer-expose-nodeport-status'
                      >
                        <dt className='text-muted-foreground'>
                          {t('cluster.k8s.appExposeMasterNodePortDrawerLabel')}
                        </dt>
                        <dd className='font-medium text-foreground'>
                          {exposeMasterNodePort
                            ? t('cluster.k8s.appExposeMasterNodePortEnabledTag')
                            : t('cluster.k8s.appExposeMasterNodePortDisabledTag')}
                        </dd>
                      </div>
                    ) : null}
                    <div className='min-w-0 space-y-1'>
                      <dt className='text-muted-foreground'>
                        {t('cluster.k8s.pullCredentialTitle')}
                      </dt>
                      <dd className='truncate font-medium text-foreground'>
                        {pullStrategyLabel}
                        {pullSecrets.length > 0
                          ? ` (${pullSecrets.join(', ')})`
                          : ''}
                      </dd>
                    </div>
                    <div className='min-w-0 space-y-1 sm:col-span-2'>
                      <dt className='text-muted-foreground'>
                        {t('cluster.k8s.configSourceLabel')}
                      </dt>
                      <dd className='flex flex-wrap items-center gap-2 font-medium text-foreground'>
                        <span>
                          {appConfigSource.mode
                            ? t(
                                `cluster.k8s.configSource_${appConfigSource.mode}`,
                              )
                            : t('cluster.k8s.configSource_image_default')}
                        </span>
                        {k8sConfigMapName ? (
                          <NeutralChip className='font-mono'>
                            {k8sConfigMapName}
                          </NeutralChip>
                        ) : null}
                      </dd>
                    </div>
                  </dl>
                </section>

                <section className='space-y-3 border-b-[0.5px] border-border/80 pb-5'>
                  <h4 className='text-xs font-medium text-muted-foreground'>
                    {t('cluster.k8s.templateOverviewResourcesTitle')}
                  </h4>
                  <dl className='grid grid-cols-1 gap-x-6 gap-y-3 text-xs sm:grid-cols-2'>
                    <div className='min-w-0 space-y-1'>
                      <dt className='text-muted-foreground'>
                        {t('cluster.k8s.appMasterFixedSinglePod')}
                      </dt>
                      <dd className='space-y-0.5 font-medium tabular-nums text-foreground'>
                        <div>
                          {t('cluster.k8s.templateMasterSpec', {
                            cpu: masterCpu,
                            memory: masterMem,
                          })}
                        </div>
                        <div className='text-[11px] text-muted-foreground'>
                          {t('cluster.k8s.templateJvmHeapDerived', {
                            heap: masterHeap,
                          })}{' '}
                          ·{' '}
                          {masterHttpPort > 0
                            ? `${masterPort}/${masterHttpPort}`
                            : `${masterPort} (${t('cluster.k8s.appHttpPortDisabledTag')})`}
                        </div>
                        {!supportsAppMasterHttpV2(cluster.version) ||
                        enableHazelcastRestV1 ? (
                          <div
                            className='space-y-0.5 pt-0.5 text-[11px] text-muted-foreground'
                            data-testid='template-drawer-rest-v1-status'
                          >
                            <div className='font-medium text-foreground'>
                              {enableHazelcastRestV1
                                ? t('cluster.k8s.appRestV1EnabledTag')
                                : t('cluster.k8s.appRestV1DisabledTag')}
                            </div>
                            {enableHazelcastRestV1 ? (
                              <p className='text-[11px] leading-relaxed text-muted-foreground'>
                                {t('cluster.k8s.appRestV1SecurityNote')}
                              </p>
                            ) : null}
                          </div>
                        ) : null}
                      </dd>
                    </div>
                    <div className='min-w-0 space-y-1'>
                      <dt className='text-muted-foreground'>
                        {t('cluster.k8s.appWorkerCount')}
                      </dt>
                      <dd className='space-y-0.5 font-medium tabular-nums text-foreground'>
                        <div>
                          {t('cluster.k8s.templateWorkerSpec', {
                            count: workerCount,
                            cpu: workerCpu,
                            memory: workerMem,
                            slots: workerSlots,
                          })}
                        </div>
                        <div className='text-[11px] text-muted-foreground'>
                          {t('cluster.k8s.templateJvmHeapDerived', {
                            heap: workerHeap,
                          })}
                        </div>
                      </dd>
                    </div>
                    <div className='min-w-0 space-y-1'>
                      <dt className='text-muted-foreground'>
                        {t('cluster.k8s.appActiveDeadlineLabel')}
                      </dt>
                      <dd className='font-medium tabular-nums text-foreground'>
                        {activeDeadline === 0
                          ? t('cluster.k8s.unlimitedSeconds')
                          : t('cluster.k8s.secondsValue', {
                              count: activeDeadline,
                            })}
                      </dd>
                    </div>
                    <div className='min-w-0 space-y-1'>
                      <dt className='text-muted-foreground'>
                        {t('cluster.k8s.appRetentionLabel')} /{' '}
                        {t('cluster.k8s.appEphemeralRetentionLabel')}
                      </dt>
                      <dd className='font-medium tabular-nums text-foreground'>
                        {t('cluster.k8s.secondsValue', {
                          count: retentionSeconds,
                        })}{' '}
                        ·{' '}
                        {t('cluster.k8s.hoursValue', {
                          count: ephemeralRetentionHours,
                        })}
                      </dd>
                    </div>
                  </dl>
                </section>

                <section className='space-y-3'>
                  <div className='flex items-center justify-between gap-2'>
                    <h4 className='text-xs font-medium text-muted-foreground'>
                      {t('cluster.k8s.templateOverviewProxyTitle')}
                    </h4>
                    <Button
                      type='button'
                      size='sm'
                      variant='ghost'
                      onClick={() => onPanelChange('proxy')}
                      data-testid='template-overview-go-proxy'
                    >
                      {t('cluster.k8s.templateGoProxy')}
                      <ArrowRight className='size-3.5' aria-hidden />
                    </Button>
                  </div>
                  <dl className='grid grid-cols-1 gap-x-6 gap-y-3 text-xs sm:grid-cols-3'>
                    <div className='min-w-0 space-y-1'>
                      <dt className='text-muted-foreground'>
                        {t('cluster.status')}
                      </dt>
                      <dd>
                        <SoftChip tone={proxyBadgeTone}>
                          {proxyBadgeLabel}
                        </SoftChip>
                      </dd>
                    </div>
                    <div className='min-w-0 space-y-1'>
                      <dt className='text-muted-foreground'>
                        {t('cluster.k8s.proxyPort')}
                      </dt>
                      <dd className='font-mono font-medium tabular-nums text-foreground'>
                        {proxyPort}
                      </dd>
                    </div>
                    <div className='min-w-0 space-y-1 sm:col-span-3'>
                      <dt className='text-muted-foreground'>
                        {t('cluster.stxJavaProxy.endpoint')}
                      </dt>
                      <dd className='min-w-0 font-medium text-foreground'>
                        <TruncatedText
                          text={proxyStatus?.endpoint || '-'}
                          mono
                          copyable={Boolean(proxyStatus?.endpoint)}
                        />
                      </dd>
                    </div>
                  </dl>
                </section>
              </div>
            ) : panel === 'runs' ? (
              <div className='min-w-0' data-testid='template-drawer-panel-runs'>
                <K8sAppRunsPanel
                  key={`runs-${cluster.id}-${localRefreshTick}`}
                  clusterId={cluster.id}
                />
              </div>
            ) : panel === 'configs' ? (
              <div
                className='space-y-6'
                data-testid='template-drawer-panel-configs'
              >
                {caps.supportsEventChannel ? (
                  <EngineEventChannelCard
                    clusterId={cluster.id}
                    onConfigChanged={() => void loadTemplate({silent: true})}
                  />
                ) : null}
                <ClusterConfigs
                  key={`configs-${cluster.id}-${localRefreshTick}`}
                  clusterId={cluster.id}
                  clusterName={cluster.name}
                  clusterEnvironment={cluster.environment}
                  deploymentMode={cluster.deployment_mode}
                  onConfigChanged={() => void loadTemplate({silent: true})}
                  isKubernetes={caps.isKubernetes}
                  isK8sAppTemplate={caps.isK8sAppTemplate}
                  readOnly={!caps.canEditConfigs}
                  appConfigSourceMode={appConfigSource.mode}
                  k8sConfigMapName={k8sConfigMapName || undefined}
                />
              </div>
            ) : (
              <div
                className='space-y-6'
                data-testid='template-drawer-panel-proxy'
              >
                <div className='border-b-[0.5px] border-border/80 pb-6'>
                  <StxJavaProxyPanel
                    clusterId={cluster.id}
                    status={proxyStatus}
                    loading={proxyLoading}
                    isKubernetes={caps.isKubernetes}
                    insideOverlay
                    onRefresh={loadProxyStatus}
                    onStatusChange={setProxyStatus}
                    variant='section'
                    title={t('cluster.k8s.templateDrawerProxySection')}
                    showHeaderRefresh
                  />
                </div>

                <section className='space-y-3'>
                  <h3 className='text-sm font-semibold text-foreground'>
                    {t('cluster.k8s.templateDrawerPluginsSection')}
                  </h3>
                    <ClusterPlugins
                      key={`plugins-${cluster.id}-${localRefreshTick}`}
                      clusterId={cluster.id}
                      clusterName={cluster.name}
                      clusterEnvironment={cluster.environment}
                      compact
                    />
                  </section>
                </div>
                )}
              </SegmentedPanelTransition>
            )}
          </div>
        </div>
      </DrawerContent>
    </Drawer>
  );
}
