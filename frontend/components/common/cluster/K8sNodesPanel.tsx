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

import {ClusterProductionHosts} from '@/components/common/host/HostEnvironment';
import {EnvironmentBadge} from '@/components/common/cluster/ClusterEnvironment';
import {isProduction} from '@/components/common/sync/environment';
import {useCallback, useEffect, useMemo, useState} from 'react';
import {useTranslations} from 'next-intl';
import {
  AnimatedFileTextIcon as FileText,
  AnimatedRefreshCwIcon as RefreshCw,
} from '@/components/icons/animated';
import {Button} from '@/components/arc/button/button';
import {CopyButton} from '@/components/arc/copy-button/copy-button';
import {Dialog, DialogContent} from '@/components/arc/dialog/dialog';
import {Input} from '@/components/arc/input/input';
import {EmptyState} from '@/components/arc/empty-state/empty-state';
import {SearchField} from '@/components/arc/search-field/search-field';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {
  ConfirmDialog,
  NeutralChip,
  SoftChip,
  TableCard,
  TruncatedText,
} from '@/components/common/layout';
import {LogViewerDialog} from './LogViewerDialog';
import layout from '@/components/common/layout/list-detail.module.css';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import {toast} from '@/lib/toast';
import {isK8sAppInstanceInfra} from '@/lib/infra';
import {
  getK8sPodBadgeTone,
  isK8sPodAbnormal,
  isK8sPodReadyHealthy,
} from '@/lib/k8s-pod-status';
import services from '@/lib/services';
import type {K8sPodInfo, ClusterInfo} from '@/lib/services/cluster/types';
import type {K8sContainerResource, K8sResourceSnapshot} from '@/lib/services/monitoring/types';
import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
} from '@/components/ui/tooltip';
import type {ObservabilitySheetTarget} from '@/components/common/observability/ObjectObservabilitySheet';
import {formatBytes} from '@/components/common/dashboard/dashboard-format';

interface K8sNodesPanelProps {
  clusterId: number;
  cluster?: ClusterInfo | null;
  clusterName?: string;
  clusterEnvironment?: string;
  readOnly?: boolean;
  refreshTrigger?: number;
  onAfterMutate?: () => void;
  onOpenObservabilitySheet?: (target: ObservabilitySheetTarget) => void;
}

export function K8sNodesPanel({
  clusterId,
  cluster,
  clusterName,
  clusterEnvironment,
  readOnly = false,
  refreshTrigger,
  onAfterMutate,
  onOpenObservabilitySheet,
}: K8sNodesPanelProps) {
  const t = useTranslations();
  const effectiveClusterName = clusterName ?? cluster?.name;
  const effectiveClusterEnvironment = clusterEnvironment ?? cluster?.environment;
  const isProd = isProduction({environment: effectiveClusterEnvironment});
  const displayClusterName = effectiveClusterName || `#${clusterId}`;
  const [pods, setPods] = useState<K8sPodInfo[]>([]);
  const [loading, setLoading] = useState(false);
  const [operating, setOperating] = useState(false);
  const [statusFilter, setStatusFilter] = useState<'all' | 'ready' | 'abnormal'>('all');
  const [roleFilter, setRoleFilter] = useState<'all' | 'master' | 'worker' | 'hybrid'>('all');
  const [search, setSearch] = useState('');
  const [scaleOpen, setScaleOpen] = useState(false);
  const [scaleMaster, setScaleMaster] = useState('1');
  const [scaleWorker, setScaleWorker] = useState('1');
  const [logPod, setLogPod] = useState<string | null>(null);
  const [restartOpen, setRestartOpen] = useState(false);
  const [restartRole, setRestartRole] = useState<'master' | 'worker' | 'hybrid'>('worker');
  const [deletePodConfirm, setDeletePodConfirm] = useState<string | null>(null);
  const [prodConfirmAction, setProdConfirmAction] = useState<'scale' | 'restart' | null>(null);
  const [resources, setResources] = useState<K8sResourceSnapshot | null>(null);

  const isAppInstance = isK8sAppInstanceInfra(cluster?.infra_type);
  const allowRuntimeMutations = !isAppInstance && !readOnly;
  const k8sCfg = useMemo(() => {
    const raw = (cluster?.config as Record<string, unknown> | undefined)?.['kubernetes'];
    return (raw || {}) as Record<string, unknown>;
  }, [cluster]);
  const currentImage =
    typeof k8sCfg['image'] === 'string' ? k8sCfg['image'].trim() : '';
  const hasMasterWorkload = Boolean(k8sCfg['master_workload_name']);
  const hasWorkerWorkload = Boolean(k8sCfg['worker_workload_name']);
  const isHybrid = String(k8sCfg['deployment_mode'] || '').toLowerCase() === 'hybrid' || Boolean(k8sCfg['hybrid_workload_name']);
  const hasHybridWorkload = Boolean(k8sCfg['hybrid_workload_name']);
  const expectedMaster = Number(k8sCfg['master_replicas']) || 1;
  const expectedWorker = Number(k8sCfg['worker_replicas']) || 1;
  const expectedHybrid = Number(k8sCfg['hybrid_replicas']) || 1;

  const loadPods = useCallback(
    async (options?: {silent?: boolean}) => {
      const silent = options?.silent === true;
      if (!silent) {
        setLoading(true);
      }
      try {
        const list = await services.cluster.getK8sPods(clusterId);
        setPods(list);
      } catch (e) {
        if (!silent) {
          toast.error((e as Error).message);
        }
      } finally {
        if (!silent) {
          setLoading(false);
        }
      }
    },
    [clusterId],
  );

  useEffect(() => {
    void loadPods();
    const timer = setInterval(() => {
      void loadPods({silent: true});
    }, 10000);
    return () => clearInterval(timer);
  }, [loadPods]);

  const loadResources = useCallback(async () => {
    try {
      const snapshot = await services.monitoring.getClusterK8sResources(clusterId);
      setResources(snapshot);
    } catch {
      setResources(null);
    }
  }, [clusterId]);

  useEffect(() => {
    void loadResources();
    const timer = setInterval(() => {
      void loadResources();
    }, 30000);
    return () => clearInterval(timer);
  }, [loadResources]);

  useEffect(() => {
    if (refreshTrigger && refreshTrigger > 0) {
      void loadPods();
    }
  }, [refreshTrigger, loadPods]);

  const filtered = useMemo(() => {
    const keyword = search.trim().toLowerCase();
    return pods.filter((pod) => {
      if (statusFilter === 'ready' && !isK8sPodReadyHealthy(pod)) {return false;}
      if (statusFilter === 'abnormal' && !isK8sPodAbnormal(pod)) {return false;}
      if (roleFilter !== 'all' && pod.role !== roleFilter) {return false;}
      if (keyword) {
        const hay = `${pod.name} ${pod.pod_ip} ${pod.node_name}`.toLowerCase();
        if (!hay.includes(keyword)) {return false;}
      }
      return true;
    });
  }, [pods, statusFilter, roleFilter, search]);

  const hasActiveFilter = statusFilter !== 'all' || roleFilter !== 'all' || search.trim() !== '';

  const resourceResult = resources?.result;
  const l1Available = Boolean(resourceResult?.l1?.available);
  const l2Available = Boolean(resourceResult?.l2?.available);
  const podResources = useMemo(() => {
    const map = new Map<string, K8sContainerResource>();
    for (const item of resourceResult?.containers ?? []) {
      map.set(item.pod_name, item);
    }
    return map;
  }, [resourceResult]);
  const pvcResources = useMemo(() => {
    const map = new Map<string, {used: number; capacity: number}>();
    for (const item of resourceResult?.pvcs ?? []) {
      const existing = map.get(item.pod_name) ?? {used: 0, capacity: 0};
      existing.used += item.used_bytes;
      existing.capacity += item.capacity_bytes;
      map.set(item.pod_name, existing);
    }
    return map;
  }, [resourceResult]);
  const pressureNodes = useMemo(() => {
    const active = new Map<string, string[]>();
    for (const item of resourceResult?.conditions ?? []) {
      if (!item.active) {continue;}
      const list = active.get(item.node_name) ?? [];
      list.push(item.condition);
      active.set(item.node_name, list);
    }
    return active;
  }, [resourceResult]);
  const l1HintKey = resourceResult && !l1Available
    ? resourceResult.l1?.reason === 'metrics_server_not_installed'
      ? 'cluster.k8s.metricsServerMissing'
      : resourceResult.l1?.reason === 'forbidden'
        ? 'cluster.k8s.metricsServerForbidden'
        : null
    : null;
  const l2HintKey = resourceResult && !l2Available
    ? resourceResult.l2?.reason === 'forbidden'
      ? 'cluster.k8s.nodeStatsForbidden'
      : resourceResult.l2?.reason === 'unreachable'
        ? 'cluster.k8s.nodeStatsUnreachable'
        : null
    : null;
  const pendingHint = resources != null && resourceResult == null && Boolean(resources.error);

  const openScale = () => {
    setScaleMaster(String(isHybrid ? expectedHybrid : expectedMaster));
    setScaleWorker(String(expectedWorker));
    setScaleOpen(true);
  };

  const hasScaleChanges = () => {
    if (isHybrid) {
      return hasHybridWorkload && Number(scaleMaster) !== expectedHybrid;
    }
    return (
      (hasMasterWorkload && Number(scaleMaster) !== expectedMaster) ||
      (hasWorkerWorkload && Number(scaleWorker) !== expectedWorker)
    );
  };

  const executeScale = async () => {
    setOperating(true);
    try {
      const jobs: Promise<unknown>[] = [];
      if (isHybrid) {
        if (hasHybridWorkload && Number(scaleMaster) !== expectedHybrid) {
          jobs.push(services.cluster.scaleK8s(clusterId, 'hybrid', Number(scaleMaster)));
        }
      } else {
        if (hasMasterWorkload && Number(scaleMaster) !== expectedMaster) {
          jobs.push(services.cluster.scaleK8s(clusterId, 'master', Number(scaleMaster)));
        }
        if (hasWorkerWorkload && Number(scaleWorker) !== expectedWorker) {
          jobs.push(services.cluster.scaleK8s(clusterId, 'worker', Number(scaleWorker)));
        }
      }
      if (jobs.length === 0) {
        setScaleOpen(false);
        return;
      }
      await Promise.all(jobs);
      toast.success(t('common.success'));
      setScaleOpen(false);
      await loadPods();
      onAfterMutate?.();
    } catch (e) {
      toast.error((e as Error).message);
    } finally {
      setOperating(false);
    }
  };

  const submitScale = () => {
    if (!hasScaleChanges()) {
      setScaleOpen(false);
      return;
    }
    if (isProd) {
      setProdConfirmAction('scale');
      return;
    }
    void executeScale();
  };

  const executeRestart = async () => {
    setOperating(true);
    try {
      await services.cluster.rolloutRestartK8s(clusterId, restartRole);
      toast.success(t('common.success'));
      setRestartOpen(false);
      await loadPods();
      onAfterMutate?.();
    } catch (e) {
      toast.error((e as Error).message);
    } finally {
      setOperating(false);
    }
  };

  const doRestart = () => {
    if (isProd) {
      setProdConfirmAction('restart');
      return;
    }
    void executeRestart();
  };

  const doDeletePod = async (podName: string) => {
    setOperating(true);
    try {
      await services.cluster.deleteK8sPod(clusterId, podName);
      toast.success(t('common.success'));
      setDeletePodConfirm(null);
      await loadPods();
      onAfterMutate?.();
    } catch (e) {
      toast.error((e as Error).message);
    } finally {
      setOperating(false);
    }
  };

  const openPodLogs = (podName: string) => {
    setLogPod(podName);
  };

  const logFetcher = useCallback(
    async (params: {lines: number; mode: string}) => {
      if (!logPod) {
        return {error: t('cluster.getLogsError')};
      }
      try {
        const mode = params.mode === 'head' ? 'head' : 'tail';
        const content = await services.cluster.getK8sPodLogs(
          clusterId,
          logPod,
          params.lines,
          mode,
        );
        return {logs: content};
      } catch (e) {
        return {error: (e as Error).message};
      }
    },
    [clusterId, logPod, t],
  );

  const renderUsage = (used: number, limit: number, format: (v: number) => string) => {
    if (!Number.isFinite(used) || used <= 0) {
      return <span className='text-xs text-muted-foreground'>—</span>;
    }
    if (limit > 0) {
      const ratio = used / limit;
      const pct = Math.round(ratio * 100);
      const tone = ratio >= 0.9 ? 'text-red-600 dark:text-red-400' : ratio >= 0.75 ? 'text-amber-600 dark:text-amber-400' : 'text-foreground';
      return (
        <span className={`text-xs tabular-nums ${tone}`} title={`${format(used)} / ${format(limit)}`}>
          {pct}%
        </span>
      );
    }
    return <span className='text-xs tabular-nums'>{format(used)}</span>;
  };

  const renderPvcUsage = (podName: string) => {
    const pvc = pvcResources.get(podName);
    if (!pvc || pvc.capacity <= 0) {
      return <span className='text-xs text-muted-foreground'>—</span>;
    }
    const ratio = pvc.used / pvc.capacity;
    const pct = Math.round(ratio * 100);
    const tone = ratio >= 0.9 ? 'text-red-600 dark:text-red-400' : ratio >= 0.75 ? 'text-amber-600 dark:text-amber-400' : 'text-foreground';
    return (
      <span className={`text-xs tabular-nums ${tone}`} title={`${formatBytes(pvc.used)} / ${formatBytes(pvc.capacity)}`}>
        {pct}%
      </span>
    );
  };

  return (
    <div className='space-y-3' data-testid='k8s-nodes-panel'>
      <div className={layout.toolbar}>
        <SegmentedControl
          label={t('cluster.k8s.filterStatus')}
          value={statusFilter}
          onValueChange={(v) => setStatusFilter(v as typeof statusFilter)}
          options={[
            {value: 'all', label: t('cluster.k8s.filterAll')},
            {value: 'ready', label: t('cluster.k8s.filterReady')},
            {value: 'abnormal', label: t('cluster.k8s.filterAbnormal')},
          ]}
        />
        <SegmentedControl
          label={t('cluster.k8s.podRole')}
          value={roleFilter}
          onValueChange={(v) => setRoleFilter(v as typeof roleFilter)}
          options={[
            {value: 'all', label: t('cluster.k8s.filterAll')},
            ...(isHybrid
              ? [{value: 'hybrid', label: t('cluster.roles.hybrid')}]
              : [
                  {value: 'master', label: t('cluster.roles.master')},
                  {value: 'worker', label: t('cluster.roles.worker')},
                ]),
          ]}
        />
        <div className={layout.toolbarSearch}>
          <SearchField
            label={t('cluster.k8s.searchPods')}
            value={search}
            onValueChange={setSearch}
            placeholder={t('cluster.k8s.searchPods')}
            clearLabel={t('cluster.list.searchClear')}
          />
        </div>
        <div className={layout.toolbarRight}>
          {hasActiveFilter ? (
            <Button
              type='button'
              variant='ghost'
              size='sm'
              onClick={() => {
                setStatusFilter('all');
                setRoleFilter('all');
                setSearch('');
              }}
            >
              {t('common.clearFilters')}
            </Button>
          ) : null}
          {allowRuntimeMutations && (hasMasterWorkload || hasWorkerWorkload) ? (
            <Button
              type='button'
              variant='ghost'
              size='sm'
              disabled={operating}
              data-testid='k8s-rollout-open'
              onClick={() => {
                setRestartRole(isHybrid ? 'hybrid' : hasWorkerWorkload ? 'worker' : 'master');
                setRestartOpen(true);
              }}
            >
              {t('cluster.k8s.rolloutRestart')}
            </Button>
          ) : null}
          {allowRuntimeMutations ? (
            <Button type='button' size='sm' onClick={openScale} disabled={operating} data-testid='k8s-scale-open'>
              {t('cluster.k8s.adjustReplicas')}
            </Button>
          ) : null}
        </div>
      </div>

      {cluster ? (
        <div
          className='flex items-center gap-2 rounded-md bg-muted/40 px-3 py-1.5 text-xs'
          data-testid='k8s-nodes-current-image'
        >
          <span className='shrink-0 text-muted-foreground'>
            {t('cluster.k8s.upgradeCurrentImage')}
          </span>
          <TruncatedText
            text={currentImage}
            fallback='-'
            mono
            alwaysTooltip
            className='min-w-0 flex-1 font-medium text-foreground'
          />
          {currentImage ? (
            <CopyButton
              value={currentImage}
              label={t('common.copy')}
              variant='plain'
              iconOnly
              className='h-5 w-5 min-h-0 shrink-0'
            />
          ) : null}
        </div>
      ) : null}

      {l1HintKey ? (
        <div className='rounded-md bg-muted/40 px-3 py-1.5 text-xs text-muted-foreground' data-testid='k8s-resource-l1-hint'>
          {t(l1HintKey)}
        </div>
      ) : null}
      {l2HintKey ? (
        <div className='rounded-md bg-muted/40 px-3 py-1.5 text-xs text-muted-foreground' data-testid='k8s-resource-l2-hint'>
          {t(l2HintKey)}
        </div>
      ) : null}
      {pendingHint ? (
        <div className='rounded-md bg-muted/40 px-3 py-1.5 text-xs text-muted-foreground' data-testid='k8s-resource-pending-hint'>
          {t('cluster.k8s.resourcesPending')}
        </div>
      ) : null}

      <TableCard
        loading={loading}
        hasData={filtered.length > 0}
        skeletonColumns={6}
        skeletonRows={4}
              empty={
                <EmptyState
                  title={
                    hasActiveFilter
                      ? search.trim()
                        ? `${t('common.noMatchingData')} ("${search.trim()}")`
                        : t('common.noMatchingData')
                      : t('common.noData')
                  }
                  description={
                    hasActiveFilter
                      ? t('workbenchStudio.pickerEmptyFiltered')
                      : t('cluster.k8s.appInstanceNoRuntimePodsHint')
                  }
                  action={
                    hasActiveFilter ? (
                      <Button
                        type='button'
                        variant='secondary'
                        size='sm'
                        onClick={() => {
                          setStatusFilter('all');
                          setRoleFilter('all');
                          setSearch('');
                        }}
                      >
                        {t('common.clearFilters')}
                      </Button>
                    ) : undefined
                  }
                />
              }
      >
        <TooltipProvider delayDuration={350} skipDelayDuration={300}>
        <div className='overflow-x-auto'>
          <Table className='[&_tr]:border-b-[0.5px] [&_tr]:border-border/70'>
            <TableHeader>
              <TableRow>
                <TableHead className='pl-4'>{t('cluster.k8s.podName')}</TableHead>
                <TableHead>{t('cluster.k8s.podRole')}</TableHead>
                <TableHead>{t('cluster.k8s.podNode')}</TableHead>
                <TableHead>{t('cluster.k8s.podIP')}</TableHead>
                <TableHead>{t('cluster.k8s.podPhase')}</TableHead>
                <TableHead className='text-right'>{t('cluster.k8s.podRestarts')}</TableHead>
                {l1Available ? <TableHead className='text-right'>{t('cluster.k8s.colCpu')}</TableHead> : null}
                {l1Available ? <TableHead className='text-right'>{t('cluster.k8s.colMemory')}</TableHead> : null}
                {l2Available ? <TableHead className='text-right'>{t('cluster.k8s.colPvc')}</TableHead> : null}
                <TableHead className='pr-4 text-right'>{t('plugin.actions')}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
            {filtered.map((pod) => {
              const podRes = podResources.get(pod.name) ?? null;
              const openPodSheet = (metric: 'mem' | 'cpu') => {
                onOpenObservabilitySheet?.({
                  view: 'node',
                  clusterId,
                  clusterName: cluster?.name,
                  node: pod.name,
                  isKubernetes: true,
                  podName: pod.name,
                  restarts: pod.restarts,
                  k8sResource: podRes,
                  metric,
                });
              };
              return (
              <TableRow key={pod.name} data-testid={`k8s-pod-row-${pod.name}`}>
                <TableCell className='max-w-[260px] overflow-hidden pl-4 font-mono text-xs'>
                  <TruncatedText
                    text={pod.name}
                    mode='path'
                    mono
                    copyable
                    className='min-w-0 max-w-full'
                  />
                </TableCell>
                <TableCell>
                  {pod.role ? <NeutralChip>{t(`cluster.roles.${pod.role}`)}</NeutralChip> : <span className='text-xs text-muted-foreground'>—</span>}
                </TableCell>
                <TableCell className='text-xs'>
                  <span className='inline-flex flex-wrap items-center gap-1'>
                    <span>{pod.node_name || '-'}</span>
                    {l2Available && pod.node_name && pressureNodes.has(pod.node_name)
                      ? pressureNodes.get(pod.node_name)!.map((condition) => (
                        <span key={condition} data-testid={`k8s-node-pressure-${pod.node_name}-${condition}`}>
                          <SoftChip tone='amber'>
                            {condition === 'MemoryPressure'
                              ? t('cluster.k8s.pressureMemory')
                              : condition === 'DiskPressure'
                                ? t('cluster.k8s.pressureDisk')
                                : t('cluster.k8s.pressurePid')}
                          </SoftChip>
                        </span>
                      ))
                      : null}
                  </span>
                </TableCell>
                <TableCell className='font-mono text-xs tabular-nums'>{pod.pod_ip || '-'}</TableCell>
                <TableCell>
                  <SoftChip tone={getK8sPodBadgeTone(pod)}>
                    {isK8sPodReadyHealthy(pod) ? t('cluster.k8s.filterReady') : pod.phase || t('cluster.k8s.filterAbnormal')}
                  </SoftChip>
                </TableCell>
                <TableCell className='text-right text-xs tabular-nums'>
                  {pod.restarts > 0 ? (
                    <Tooltip>
                      <TooltipTrigger asChild>
                        <button
                          type='button'
                          data-testid={`k8s-pod-restarts-trigger-${pod.name}`}
                          onClick={() => openPodLogs(pod.name)}
                          className='font-mono font-medium text-amber-600 underline decoration-amber-500/40 underline-offset-2 transition-colors hover:text-amber-500 dark:text-amber-400'
                        >
                          {pod.restarts}
                        </button>
                      </TooltipTrigger>
                      <TooltipContent>{t('observability.inspectLogsTooltip')}</TooltipContent>
                    </Tooltip>
                  ) : (
                    pod.restarts
                  )}
                </TableCell>
                {l1Available ? (
                  <TableCell className='text-right tabular-nums'>
                    {!podRes ? (
                      <span className='text-xs text-muted-foreground'>—</span>
                    ) : onOpenObservabilitySheet ? (
                      <Tooltip>
                        <TooltipTrigger asChild>
                          <button
                            type='button'
                            data-testid={`k8s-pod-cpu-trigger-${pod.name}`}
                            onClick={() => openPodSheet('cpu')}
                            className='rounded-sm transition-opacity hover:opacity-80'
                          >
                            {renderUsage(podRes.cpu_usage_cores, podRes.cpu_limit_cores, (v) => `${v.toFixed(2)}c`)}
                          </button>
                        </TooltipTrigger>
                        <TooltipContent>{t('observability.inspectCpuTooltip')}</TooltipContent>
                      </Tooltip>
                    ) : (
                      renderUsage(podRes.cpu_usage_cores, podRes.cpu_limit_cores, (v) => `${v.toFixed(2)}c`)
                    )}
                  </TableCell>
                ) : null}
                {l1Available ? (
                  <TableCell className='text-right tabular-nums'>
                    {!podRes ? (
                      <span className='text-xs text-muted-foreground'>—</span>
                    ) : onOpenObservabilitySheet ? (
                      <Tooltip>
                        <TooltipTrigger asChild>
                          <button
                            type='button'
                            data-testid={`k8s-pod-mem-trigger-${pod.name}`}
                            onClick={() => openPodSheet('mem')}
                            className='rounded-sm transition-opacity hover:opacity-80'
                          >
                            {renderUsage(podRes.memory_working_set_bytes, podRes.memory_limit_bytes, formatBytes)}
                          </button>
                        </TooltipTrigger>
                        <TooltipContent>{t('observability.inspectMemTooltip')}</TooltipContent>
                      </Tooltip>
                    ) : (
                      renderUsage(podRes.memory_working_set_bytes, podRes.memory_limit_bytes, formatBytes)
                    )}
                  </TableCell>
                ) : null}
                {l2Available ? <TableCell className='text-right tabular-nums'>{renderPvcUsage(pod.name)}</TableCell> : null}
                <TableCell className='pr-4'>
                  <div className='flex justify-end gap-1'>
                    <Button
                      type='button'
                      variant='ghost'
                      size='sm'
                      iconOnly
                      aria-label={t('cluster.k8s.podLogs')}
                      title={t('cluster.k8s.podLogs')}
                      onClick={() => openPodLogs(pod.name)}
                    >
                      <FileText className='size-3.5' aria-hidden />
                    </Button>
                    {allowRuntimeMutations && (pod.role === 'master' || pod.role === 'worker' || pod.role === 'hybrid') ? (
                      <Button
                        type='button'
                        variant='ghost'
                        size='sm'
                        iconOnly
                        aria-label={t('cluster.k8s.recreatePod')}
                        title={t('cluster.k8s.recreatePod')}
                        disabled={operating}
                        onClick={() => setDeletePodConfirm(pod.name)}
                      >
                        <RefreshCw className='size-3.5' aria-hidden />
                      </Button>
                    ) : null}
                  </div>
                </TableCell>
              </TableRow>
              );
            })}
            </TableBody>
          </Table>
        </div>
        </TooltipProvider>
      </TableCard>

      {scaleOpen ? (
        <Dialog open onOpenChange={() => setScaleOpen(false)}>
          <DialogContent title={t('cluster.k8s.adjustReplicas')} className='arc-compact w-[min(94vw,480px)]!'>
            {isProd ? <EnvironmentBadge environment={effectiveClusterEnvironment} /> : null}
            <ClusterProductionHosts hosts={cluster?.production_hosts} />
            <div className='space-y-3'>
              {isHybrid && hasHybridWorkload ? (
                <Input type='number' min={0} max={50} label={t('cluster.roles.hybrid')} value={scaleMaster} onChange={(e) => setScaleMaster(e.target.value)} />
              ) : null}
              {!isHybrid && hasMasterWorkload ? (
                <Input type='number' min={0} max={50} label={t('cluster.roles.master')} value={scaleMaster} onChange={(e) => setScaleMaster(e.target.value)} />
              ) : null}
              {hasWorkerWorkload ? (
                <Input type='number' min={0} max={50} label={t('cluster.roles.worker')} value={scaleWorker} onChange={(e) => setScaleWorker(e.target.value)} />
              ) : null}
              <p className='text-xs text-muted-foreground'>{t('cluster.k8s.scaleHint')}</p>
            </div>
            <div className='mt-4 flex justify-end gap-2'>
              <Button size='sm' variant='secondary' onClick={() => setScaleOpen(false)}>{t('common.cancel')}</Button>
              <Button size='sm' disabled={operating} onClick={submitScale} data-testid='k8s-scale-submit'>{t('cluster.k8s.adjustReplicas')}</Button>
            </div>
          </DialogContent>
        </Dialog>
      ) : null}

      {restartOpen ? (
        <Dialog open onOpenChange={() => setRestartOpen(false)}>
          <DialogContent title={t('cluster.k8s.rolloutRestart')} className='arc-compact w-[min(94vw,440px)]!'>
            {isProd ? <EnvironmentBadge environment={effectiveClusterEnvironment} /> : null}
            <ClusterProductionHosts hosts={cluster?.production_hosts} />
            <div className='space-y-3'>
              <SegmentedControl
                label={t('cluster.k8s.podRole')}
                value={restartRole}
                onValueChange={(v) => setRestartRole(v as typeof restartRole)}
                options={[
                  ...(hasMasterWorkload ? [{value: 'master', label: t('cluster.roles.master')}] : []),
                  ...(hasWorkerWorkload ? [{value: 'worker', label: t('cluster.roles.worker')}] : []),
                ]}
              />
              <p className='text-xs text-muted-foreground'>
                {t('cluster.k8s.rolloutRestartConfirm', {role: t(`cluster.roles.${restartRole}`)})}
              </p>
            </div>
            <div className='mt-4 flex justify-end gap-2'>
              <Button size='sm' variant='secondary' onClick={() => setRestartOpen(false)}>{t('common.cancel')}</Button>
              <Button size='sm' disabled={operating} onClick={doRestart} data-testid='k8s-rollout-submit'>{t('cluster.k8s.rolloutRestart')}</Button>
            </div>
          </DialogContent>
        </Dialog>
      ) : null}

      {prodConfirmAction ? (
        <ConfirmDialog
          open
          onOpenChange={(open) => {
            if (!open && !operating) {
              setProdConfirmAction(null);
            }
          }}
          title={t('cluster.k8s.prodConfirmOpTitle')}
          description={t('cluster.k8s.prodConfirmOpDesc', {
            cluster: displayClusterName,
            action:
              prodConfirmAction === 'scale'
                ? t('cluster.k8s.adjustReplicas')
                : t('cluster.k8s.rolloutRestart'),
          })}
          confirmVariant='danger'
          confirmLabel={
            prodConfirmAction === 'scale'
              ? t('cluster.k8s.adjustReplicas')
              : t('cluster.k8s.rolloutRestart')
          }
          cancelLabel={t('common.cancel')}
          loading={operating}
          dialogTestId='k8s-prod-confirm-dialog'
          confirmTestId='k8s-prod-confirm-submit'
          onConfirm={async () => {
            const action = prodConfirmAction;
            if (action === 'scale') {
              await executeScale();
            } else {
              await executeRestart();
            }
            setProdConfirmAction(null);
          }}
        >
          <EnvironmentBadge environment={effectiveClusterEnvironment} />
        </ConfirmDialog>
      ) : null}

      {deletePodConfirm ? (
        <ConfirmDialog
          open
          onOpenChange={(open) => {
            if (!open) {setDeletePodConfirm(null);}
          }}
          title={
            isProd
              ? t('cluster.k8s.prodConfirmOpTitle')
              : t('cluster.k8s.recreatePod')
          }
          description={
            <>
              {isProd
                ? t('cluster.k8s.prodConfirmOpDesc', {
                    cluster: displayClusterName,
                    action: `${t('cluster.k8s.recreatePod')} ${deletePodConfirm}`,
                  })
                : t('cluster.k8s.recreatePodConfirm', {name: deletePodConfirm})}
              <ClusterProductionHosts hosts={cluster?.production_hosts} />
            </>
          }
          confirmVariant='danger'
          confirmLabel={t('cluster.k8s.recreatePod')}
          cancelLabel={t('common.cancel')}
          loading={operating}
          dialogTestId='k8s-delete-pod-confirm-dialog'
          confirmTestId='k8s-delete-pod-confirm-submit'
          onConfirm={() => void doDeletePod(deletePodConfirm)}
        >
          {isProd ? (
            <EnvironmentBadge environment={effectiveClusterEnvironment} />
          ) : null}
        </ConfirmDialog>
      ) : null}

      {logPod ? (
        <LogViewerDialog
          open
          onOpenChange={(open) => {
            if (!open) {setLogPod(null);}
          }}
          title={
            <span className='flex flex-wrap items-center gap-2'>
              <FileText className='size-4 shrink-0 text-primary' aria-hidden />
              <span>{t('cluster.k8s.podLogs')}</span>
              <NeutralChip className='font-mono tabular-nums'>{logPod}</NeutralChip>
            </span>
          }
          fetcher={logFetcher}
          onDownload={async () => {
            await services.cluster.downloadK8sPodLogs(clusterId, logPod);
          }}
          capabilities={{modes: true, filter: false, date: false}}
        />
      ) : null}
    </div>
  );
}
