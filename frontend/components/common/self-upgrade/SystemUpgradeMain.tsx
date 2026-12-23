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
import {useTranslations} from 'next-intl';
import {Check, Loader2} from 'lucide-react';
import {AnimatedRefreshCwIcon as RefreshCw} from '@/components/icons/animated';
import {Alert as ArcAlert} from '@/components/arc/alert/alert';
import {Button} from '@/components/arc/button/button';
import {CopyButton} from '@/components/arc/copy-button/copy-button';
import {DisabledReasonTooltip} from '@/components/common/DisabledReasonTooltip';
import {TableLoadingBar} from '@/components/common/layout/TableLoadingBar';
import {WorkspaceHeader} from '@/components/common/layout/WorkspaceHeader';
import {Badge} from '@/components/ui/badge';
import type {FileUploadHandle} from '@/components/ui/file-upload';
import {Skeleton} from '@/components/ui/skeleton';
import services from '@/lib/services';
import {
  SelfUpgradeApiError,
  buildExecutePayload,
  type ExecutionMode,
  type StatusResponse,
  type UpgradeHistoryRecord,
} from '@/lib/services/self-upgrade';
import {toast} from '@/lib/toast';
import {cn} from '@/lib/utils';
import {AgentNodeList, AgentVersionsPanel} from './AgentNodesPanel';
import {ExecuteSection} from './ExecuteSection';
import {HistorySection} from './HistorySection';
import {
  normalizeVersion,
  STAGE_BLOCK_REASON_KEY,
  isHostUpgradeSucceeded,
  stageBlockKind,
  offlineStageBlockKind,
  statusPillClass,
  translateSafe,
  type SelfUpgradeAction,
  type StageBlockKind,
} from './shared';
import {StageSection} from './StageSection';

export {stageBlockKind, type StageBlockKind};

const SKELETON_DELAY_MS = 300;
const SKELETON_MIN_STAY_MS = 500;

function useSkeletonVisible(loading: boolean, hasData: boolean): boolean {
  const wantSkeleton = loading && !hasData;
  const [visible, setVisible] = useState(false);
  const shownAt = useRef(0);

  useEffect(() => {
    if (wantSkeleton && !visible) {
      const timer = setTimeout(() => {
        shownAt.current = Date.now();
        setVisible(true);
      }, SKELETON_DELAY_MS);
      return () => clearTimeout(timer);
    }
    if (!wantSkeleton && visible) {
      const remain = SKELETON_MIN_STAY_MS - (Date.now() - shownAt.current);
      const timer = setTimeout(() => setVisible(false), Math.max(0, remain));
      return () => clearTimeout(timer);
    }
    return undefined;
  }, [wantSkeleton, visible]);

  return visible;
}

const OVERALL_STATUS_KEYS: Record<string, string> = {
  idle: 'statusIdle',
  checking: 'statusChecking',
  available: 'statusAvailable',
  up_to_date: 'statusUpToDate',
  staging: 'statusStaging',
  staged: 'statusStaged',
  upgrading: 'statusUpgrading',
  succeeded: 'statusSucceeded',
  failed: 'statusFailed',
  cancelled: 'statusCancelled',
};

const TERMINAL_TASK_STATUSES = new Set([
  'succeeded',
  'failed',
  'cancelled',
  'rolled_back',
]);

export function SystemUpgradeMain() {
  const t = useTranslations('selfUpgrade');
  const [status, setStatus] = useState<StatusResponse | null>(null);
  const [initialLoading, setInitialLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [activeAction, setActiveAction] = useState<SelfUpgradeAction>(null);
  const [errorBanner, setErrorBanner] = useState<string | null>(null);
  const [stageTab, setStageTab] = useState<'online' | 'offline'>('online');
  const [reconnecting, setReconnecting] = useState(false);
  const [history, setHistory] = useState<UpgradeHistoryRecord[]>([]);
  const [historyError, setHistoryError] = useState<string | null>(null);
  const [retryingHistory, setRetryingHistory] = useState(false);

  const fileUploadRef = useRef<FileUploadHandle>(null);
  const pollRef = useRef<ReturnType<typeof setInterval> | null>(null);
  const statusRef = useRef<StatusResponse | null>(null);
  const actionRef = useRef<SelfUpgradeAction>(null);
  const tRef = useRef(t);
  const settledTaskKeyRef = useRef<string | null | undefined>(undefined);

  statusRef.current = status;
  actionRef.current = activeAction;
  tRef.current = t;

  const skeletonVisible = useSkeletonVisible(initialLoading, Boolean(status));

  const loadHistory = useCallback(async (opts?: {showRetrying?: boolean}) => {
    if (opts?.showRetrying) {
      setRetryingHistory(true);
    }
    try {
      const list = await services.selfUpgrade.getHistory();
      setHistory(list ?? []);
      setHistoryError(null);
    } catch (err) {
      const msg =
        err instanceof Error ? err.message : tRef.current('historyLoadFailed');
      setHistoryError(msg);
    } finally {
      if (opts?.showRetrying) {
        setRetryingHistory(false);
      }
    }
  }, []);

  const loadStatus = useCallback(
    async (opts?: {background?: boolean; preserveErrorBanner?: boolean}) => {
      if (!opts?.background) {
        setRefreshing(true);
      }
      try {
        const data = await services.selfUpgrade.getStatus();
        setStatus(data);
        if (!opts?.preserveErrorBanner) {
          setErrorBanner(null);
        }
        setReconnecting(false);
        const task = data.active_task;
        const taskKey = task ? `${task.id}:${task.status}` : null;
        const taskJustSettled =
          settledTaskKeyRef.current !== undefined &&
          taskKey !== settledTaskKeyRef.current &&
          Boolean(task && TERMINAL_TASK_STATUSES.has(task.status));
        settledTaskKeyRef.current = taskKey;
        if (
          data.overall_status === 'succeeded' ||
          data.overall_status === 'failed' ||
          taskJustSettled
        ) {
          void loadHistory();
        }
      } catch (err) {
        if (
          statusRef.current?.overall_status === 'upgrading' ||
          actionRef.current === 'apply'
        ) {
          setReconnecting(true);
        } else {
          const msg =
            err instanceof Error ? err.message : tRef.current('loadFailed');
          setErrorBanner(msg);
        }
      } finally {
        setInitialLoading(false);
        setRefreshing(false);
      }
    },
    [loadHistory],
  );

  useEffect(() => {
    void loadStatus();
    void loadHistory();
  }, [loadStatus, loadHistory]);

  useEffect(() => {
    const active =
      status?.overall_status === 'staging' ||
      status?.overall_status === 'upgrading' ||
      status?.stage?.status === 'staging' ||
      status?.active_task?.status === 'staging' ||
      status?.active_task?.status === 'upgrading';
    if (pollRef.current) {
      clearInterval(pollRef.current);
      pollRef.current = null;
    }
    if (active) {
      pollRef.current = setInterval(() => {
        void loadStatus({background: true});
      }, 800);
    }
    return () => {
      if (pollRef.current) {
        clearInterval(pollRef.current);
      }
    };
  }, [
    status?.overall_status,
    status?.stage?.status,
    status?.active_task?.status,
    loadStatus,
  ]);

  const overallLabel = useMemo(() => {
    if (!status) {
      return t('statusIdle');
    }
    const key = OVERALL_STATUS_KEYS[status.overall_status];
    return key
      ? translateSafe(t, key, status.overall_status)
      : status.overall_status;
  }, [status, t]);

  const isDocker = status?.deployment_type === 'docker';
  const isKubernetes = status?.deployment_type === 'kubernetes';
  const isContainerManaged = isDocker || isKubernetes;

  const stagedVersion =
    status?.stage?.status === 'staged'
      ? status.stage.target_version
      : undefined;
  const newerThanStaged =
    Boolean(stagedVersion) &&
    Boolean(status?.latest_version) &&
    normalizeVersion(stagedVersion ?? '') !==
      normalizeVersion(status?.latest_version ?? '');

  const stageBlock = stageBlockKind(status, newerThanStaged);
  const canStage = stageBlock === null;
  const stageBlockedReason =
    stageBlock === null || stageBlock === 'staging'
      ? null
      : t(STAGE_BLOCK_REASON_KEY[stageBlock]);
  const offlineStageBlock = offlineStageBlockKind(status);
  const offlineStageBlockedReason =
    offlineStageBlock === null || offlineStageBlock === 'staging'
      ? null
      : t(STAGE_BLOCK_REASON_KEY[offlineStageBlock]);

  const hostUpgradeSucceeded = isHostUpgradeSucceeded(status);
  const canUpgrade =
    !isContainerManaged &&
    status?.stage.status === 'staged' &&
    status.overall_status !== 'upgrading' &&
    !hostUpgradeSucceeded;

  const executeBlockedReason = canUpgrade
    ? null
    : isDocker
      ? t('dockerExecuteDisabled')
      : isKubernetes
        ? t('kubernetesExecuteDisabled')
        : status?.overall_status === 'upgrading'
          ? t('blockedUpgrading')
          : hostUpgradeSucceeded
            ? t('blockedCompleted')
            : status?.stage.status === 'staging'
              ? null
              : t('executeHintBlocked');

  const isUpgrading =
    status?.overall_status === 'upgrading' ||
    status?.active_task?.status === 'upgrading';
  const canRolloutAgents = (status?.agents_outdated ?? 0) > 0 && !isUpgrading;
  const rolloutBlockedReason = isUpgrading
    ? t('rolloutBlockedUpgrading')
    : null;
  const checkBlockedReason =
    status?.overall_status === 'upgrading'
      ? t('checkBlockedUpgrading')
      : null;

  const handleCheck = async (simulate?: string) => {
    setActiveAction('check');
    setErrorBanner(null);
    try {
      const result = await services.selfUpgrade.check(
        simulate ? {simulate_failure: simulate} : {},
      );
      let checkErrored = false;
      if (result.error_code === 'network_unreachable') {
        setErrorBanner(t('errNetworkUnreachable'));
        setStageTab('offline');
        checkErrored = true;
      } else if (result.error_code === 'check_fail') {
        setErrorBanner(t('errCheckFail'));
        checkErrored = true;
      } else if (result.stage_preserved && result.staged_version) {
        if (
          normalizeVersion(result.staged_version) ===
          normalizeVersion(result.latest_version)
        ) {
          toast.success(
            t('stagedKept', {version: normalizeVersion(result.staged_version)}),
          );
        } else {
          toast.success(t('updateFound', {version: result.latest_version}));
        }
      } else if (!result.update_available) {
        toast.success(t('alreadyLatest'));
      } else {
        toast.success(t('updateFound', {version: result.latest_version}));
      }
      await loadStatus({background: true, preserveErrorBanner: checkErrored});
    } catch (err) {
      const apiErr = err as SelfUpgradeApiError;
      if (apiErr.errorCode === 'network_unreachable') {
        setErrorBanner(t('errNetworkUnreachable'));
        setStageTab('offline');
      } else if (apiErr.errorCode === 'check_fail') {
        setErrorBanner(t('errCheckFail'));
      } else if (apiErr.errorCode === 'forbidden_non_admin') {
        setErrorBanner(t('errForbidden'));
      } else {
        setErrorBanner(apiErr.message || t('errCheckFail'));
      }
      await loadStatus({background: true, preserveErrorBanner: true});
    } finally {
      setActiveAction(null);
    }
  };

  const handleDownload = async (simulate?: string) => {
    setActiveAction('download');
    setErrorBanner(null);
    try {
      await services.selfUpgrade.startDownload(
        simulate ? {simulate_failure: simulate} : {},
      );
      await loadStatus({background: true});
    } catch (err) {
      const apiErr = err as SelfUpgradeApiError;
      const code = apiErr.errorCode;
      if (code === 'network_unreachable') {
        setErrorBanner(t('errNetworkUnreachable'));
        setStageTab('offline');
      } else if (code === 'disk_full') {
        setErrorBanner(t('errDiskFull'));
      } else if (code === 'concurrent_upgrade') {
        setErrorBanner(t('errConcurrent'));
      } else if (code === 'already_latest') {
        setErrorBanner(t('alreadyLatest'));
      } else {
        setErrorBanner(apiErr.message || t('errDownload'));
      }
    } finally {
      setActiveAction(null);
    }
  };

  const handleImport = async (file: File, simulate?: string, targetVersion?: string) => {
    setActiveAction('import');
    setErrorBanner(null);
    try {
      await services.selfUpgrade.importOffline(file, simulate, targetVersion);
      toast.success(t('importDone'));
      await loadStatus({background: true});
    } catch (err) {
      const apiErr = err as SelfUpgradeApiError;
      if (apiErr.errorCode === 'bad_offline_import') {
        setErrorBanner(apiErr.message && apiErr.message !== apiErr.errorCode ? apiErr.message : t('errBadImport'));
      } else if (apiErr.errorCode === 'disk_full') {
        setErrorBanner(t('errDiskFull'));
      } else if (apiErr.errorCode === 'concurrent_upgrade') {
        setErrorBanner(t('errConcurrent'));
      } else {
        setErrorBanner(apiErr.message || t('errBadImport'));
      }
    } finally {
      setActiveAction(null);
    }
  };

  const handleExecute = async (mode: ExecutionMode, simulate?: string) => {
    setActiveAction(mode);
    setErrorBanner(null);
    try {
      await services.selfUpgrade.execute(buildExecutePayload(mode, simulate));
      await loadStatus({background: true});
    } catch (err) {
      const apiErr = err as SelfUpgradeApiError;
      if (apiErr.errorCode === 'not_staged') {
        setErrorBanner(t('errNotStaged'));
      } else if (apiErr.errorCode === 'concurrent_upgrade') {
        setErrorBanner(t('errConcurrent'));
      } else {
        setErrorBanner(apiErr.message || t('errExecute'));
      }
    } finally {
      setActiveAction(null);
    }
  };

  const handleRolloutAgents = async () => {
    setActiveAction('rollout');
    setErrorBanner(null);
    try {
      await services.selfUpgrade.rolloutAgents({mode: 'apply'});
      await loadStatus({background: true});
    } catch (err) {
      const apiErr = err as SelfUpgradeApiError;
      if (apiErr.errorCode === 'concurrent_upgrade') {
        setErrorBanner(t('errConcurrent'));
      } else {
        setErrorBanner(apiErr.message || t('errRollout'));
      }
    } finally {
      setActiveAction(null);
    }
  };

  const handleSyncCompanion = async () => {
    setActiveAction('rollout');
    setErrorBanner(null);
    try {
      await services.selfUpgrade.rolloutAgents({mode: 'apply', sync_jars_only: true});
      await loadStatus({background: true});
    } catch (err) {
      const apiErr = err as SelfUpgradeApiError;
      setErrorBanner(apiErr.message || t('errRollout'));
    } finally {
      setActiveAction(null);
    }
  };

  const handleScanOfflineStage = async (fileName?: string, targetVersion?: string) => {
    try {
      await services.selfUpgrade.scanOfflineStage(fileName, targetVersion);
      await loadStatus({background: true});
      toast.success(t('scanDone'));
    } catch (err) {
      const apiErr = err as SelfUpgradeApiError;
      setErrorBanner(apiErr.message || t('errBadImport'));
    }
  };

  const handleCancelStage = async () => {
    setActiveAction('cancel');
    setErrorBanner(null);
    try {
      await services.selfUpgrade.cancelStage();
      toast.message(t('cancelled'));
      await loadStatus({background: true});
    } catch (err) {
      setErrorBanner(err instanceof Error ? err.message : t('cancelFailed'));
    } finally {
      setActiveAction(null);
    }
  };

  const failureCode =
    status?.active_task?.error_code || status?.stage?.error_code || null;
  const containerUpgradeCmd =
    status?.docker_compose_upgrade_cmd ||
    (isKubernetes
      ? 'helm upgrade stx oci://ghcr.io/leonyoah/charts/stx --reuse-values'
      : 'docker compose pull && docker compose up -d');

  const checkLoading = activeAction === 'check';
  const checkOtherBusy = activeAction !== null && !checkLoading;
  const rollingOut = activeAction === 'rollout';
  const rolloutOtherBusy = activeAction !== null && !rollingOut;

  return (
    <div className='arc-compact space-y-4'>
      <WorkspaceHeader
        iconKey='selfUpgrade'
        title={t('title')}
        subtitle={t('subtitle')}
        actions={
          <div className='flex flex-wrap items-center gap-2'>
            <DisabledReasonTooltip reason={checkBlockedReason}>
              <Button
                type='button'
                size='sm'
                variant='primary'
                loading={checkLoading}
                data-testid='self-upgrade-check'
                aria-disabled={checkBlockedReason ? 'true' : undefined}
                disabled={checkBlockedReason ? false : checkOtherBusy}
                onClick={() => {
                  if (checkBlockedReason) {
                    return;
                  }
                  void handleCheck();
                }}
              >
                <RefreshCw className='size-3.5' />
                {t('checkUpdate')}
              </Button>
            </DisabledReasonTooltip>
            {status?.mock_mode ? (
              <Badge variant='outline' className='text-xs font-normal'>
                {t('mockMode')}
              </Badge>
            ) : null}
          </div>
        }
      />

      {reconnecting ? (
        <ArcAlert
          tone='warning'
          title={
            status?.active_task?.current_step === 'restart'
              ? t('reconnectingRestart')
              : t('reconnecting')
          }
        >
          {t('reconnectingHint')}
        </ArcAlert>
      ) : null}

      {errorBanner ? (
        <ArcAlert
          tone='danger'
          title={t('errorTitle')}
          onDismiss={status ? () => setErrorBanner(null) : undefined}
        >
          <div className='flex flex-wrap items-center justify-between gap-2'>
            <span>{errorBanner}</span>
            {!status ? (
              <Button
                type='button'
                size='sm'
                variant='secondary'
                loading={refreshing}
                onClick={() => void loadStatus()}
              >
                <RefreshCw className='size-3.5' />
                {t('retry')}
              </Button>
            ) : null}
          </div>
        </ArcAlert>
      ) : failureCode ? (
        <ArcAlert tone='danger' title={t('failureCode', {code: failureCode})}>
          {status?.active_task?.failure_reason || status?.stage?.message}
        </ArcAlert>
      ) : null}

      {(initialLoading && !status) || skeletonVisible ? (
        <div
          className='overflow-hidden border border-border bg-card'
          style={{borderRadius: 'var(--radius-panel)'}}
          aria-busy='true'
        >
          {skeletonVisible ? (
            <div className='divide-y-[0.5px] divide-border/80'>
              <div className='px-5 py-4 space-y-4'>
                <div className='flex flex-wrap items-center gap-6'>
                  <div className='space-y-2'>
                    <Skeleton className='h-3 w-16' />
                    <Skeleton className='h-6 w-24' />
                  </div>
                  <div className='space-y-2'>
                    <Skeleton className='h-3 w-16' />
                    <Skeleton className='h-6 w-24' />
                  </div>
                  <div className='ml-auto flex gap-2'>
                    <Skeleton className='h-6 w-24 rounded-full' />
                    <Skeleton className='h-6 w-16 rounded-full' />
                  </div>
                </div>
                <div className='grid grid-cols-2 md:grid-cols-4 gap-2'>
                  <Skeleton className='h-9 w-full rounded-lg' />
                  <Skeleton className='h-9 w-full rounded-lg' />
                  <Skeleton className='h-9 w-full rounded-lg' />
                  <Skeleton className='h-9 w-full rounded-lg' />
                </div>
              </div>
              <div className='px-5 py-4 space-y-3'>
                <Skeleton className='h-4 w-24' />
                <Skeleton className='h-9 w-56 rounded-lg' />
                <Skeleton className='h-9 w-36 rounded-lg' />
              </div>
              <div className='px-5 py-4 space-y-3'>
                <Skeleton className='h-4 w-24' />
                <div className='grid gap-2 sm:grid-cols-2'>
                  <Skeleton className='h-12 w-full rounded-lg' />
                  <Skeleton className='h-12 w-full rounded-lg' />
                  <Skeleton className='h-12 w-full rounded-lg' />
                  <Skeleton className='h-12 w-full rounded-lg' />
                </div>
              </div>
            </div>
          ) : (
            <div className='min-h-[260px]' />
          )}
        </div>
      ) : status ? (
        <div
          className='relative overflow-hidden border border-border bg-card'
          style={{borderRadius: 'var(--radius-panel)'}}
        >
          <TableLoadingBar
            loading={refreshing && !initialLoading}
            className='absolute inset-x-0 top-0 z-10'
          />

          <section className='px-5 py-4 space-y-4'>
            <div className='flex flex-wrap items-center gap-6'>
              <div>
                <div className='text-xs text-muted-foreground'>
                  {t('currentVersion')}
                </div>
                <div className='font-mono text-lg font-semibold tabular-nums'>
                  v{status.current_version || '—'}
                </div>
              </div>
              <div>
                <div className='text-xs text-muted-foreground'>
                  {t('latestVersion')}
                </div>
                {!status.checked && !status.latest_version ? (
                  <Button
                    type='button'
                    variant='ghost'
                    size='sm'
                    loading={checkLoading}
                    className='-ml-2 mt-0.5 text-primary'
                    data-testid='self-upgrade-check-inline'
                    disabled={
                      checkOtherBusy || status.overall_status === 'upgrading'
                    }
                    onClick={() => void handleCheck()}
                  >
                    {t('checkUpdate')}
                  </Button>
                ) : (
                  <div className='font-mono text-lg font-semibold tabular-nums'>
                    {status.latest_version ? `v${status.latest_version}` : '—'}
                  </div>
                )}
              </div>
              {status.architecture ? (
                <div>
                  <div className='text-xs text-muted-foreground'>
                    {t('architecture')}
                  </div>
                  <div className='font-mono text-xs font-medium tabular-nums mt-1.5 text-muted-foreground'>
                    {status.architecture}
                  </div>
                </div>
              ) : null}
              <div className='ml-auto flex flex-wrap items-center gap-2'>
                <Badge
                  variant='outline'
                  className='text-xs font-normal'
                  data-testid='self-upgrade-deployment-mode'
                >
                  {isKubernetes
                    ? t('kubernetesMode')
                    : isDocker
                      ? t('dockerMode')
                      : t('hostMode')}
                </Badge>
                <Badge
                  variant='outline'
                  className={cn(
                    'text-xs font-medium',
                    statusPillClass(status.overall_status || 'idle'),
                  )}
                >
                  {overallLabel}
                </Badge>
              </div>
            </div>

            {!isContainerManaged ? (
              <div className='grid grid-cols-2 md:grid-cols-4 gap-2'>
                {[
                  {
                    key: 'check',
                    label: t('step1Check'),
                    active: true,
                    done: Boolean(status.checked) || hostUpgradeSucceeded,
                  },
                  {
                    key: 'stage',
                    label: t('step2Stage'),
                    active:
                      Boolean(status.checked) &&
                      Boolean(status.update_available),
                    done:
                      status.stage?.status === 'staged' ||
                      status.overall_status === 'upgrading' ||
                      hostUpgradeSucceeded,
                    running: status.stage?.status === 'staging',
                  },
                  {
                    key: 'execute',
                    label: t('step3Execute'),
                    active:
                      status.stage?.status === 'staged' ||
                      status.overall_status === 'upgrading',
                    done: hostUpgradeSucceeded,
                    running: status.overall_status === 'upgrading',
                  },
                  {
                    key: 'verify',
                    label: t('step4Verify'),
                    active: hostUpgradeSucceeded,
                    done: hostUpgradeSucceeded,
                  },
                ].map((step) => (
                  <div
                    key={step.key}
                    className={cn(
                      'rounded-lg px-3 py-2 text-xs flex items-center justify-between gap-2 transition-colors',
                      step.done
                        ? 'bg-emerald-500/10 text-foreground'
                        : step.running
                          ? 'bg-amber-500/10 text-amber-800 dark:text-amber-300 font-medium'
                          : step.active
                            ? 'bg-primary/10 text-foreground font-medium'
                            : 'bg-muted/35 text-muted-foreground',
                    )}
                  >
                    <span className='truncate'>{step.label}</span>
                    {step.done ? (
                      <Check
                        className='size-3.5 text-emerald-600 dark:text-emerald-400 shrink-0'
                        aria-hidden
                      />
                    ) : step.running ? (
                      <Loader2
                        className='size-3.5 animate-spin motion-reduce:animate-none text-amber-600 dark:text-amber-400 shrink-0'
                        aria-hidden
                      />
                    ) : null}
                  </div>
                ))}
              </div>
            ) : null}
          </section>

          {isContainerManaged ? (
            <>
              <section
                className='border-t-[0.5px] border-border/80 px-5 py-4 space-y-3'
                data-testid='container-upgrade-guidance'
              >
                <div className='flex flex-wrap items-center gap-2'>
                  <Badge
                    variant='outline'
                    className='bg-blue-500/10 text-blue-700 dark:text-blue-400 border-blue-500/25 text-xs font-medium'
                  >
                    {isKubernetes ? t('kubernetesMode') : t('dockerMode')}
                  </Badge>
                  <span className='font-semibold text-sm text-foreground'>
                    {isKubernetes
                      ? t('kubernetesNoticeTitle')
                      : t('dockerNoticeTitle')}
                  </span>
                </div>
                <p className='text-xs text-muted-foreground leading-relaxed'>
                  {isKubernetes
                    ? t('kubernetesNoticeDesc')
                    : t('dockerNoticeDesc')}
                </p>
                <div className='flex items-center justify-between gap-2 rounded-lg bg-muted/60 px-3 py-2 text-xs'>
                  <code className='min-w-0 flex-1 overflow-x-auto whitespace-nowrap font-mono text-foreground select-all'>
                    {containerUpgradeCmd}
                  </code>
                  <CopyButton
                    value={containerUpgradeCmd}
                    label={t('dockerNoticeCopy')}
                    variant='plain'
                    size='sm'
                    className='shrink-0 font-sans'
                  />
                </div>
              </section>

              {(status.active_task?.agent_nodes?.length ?? 0) > 0 ||
              (status.agents?.length ?? 0) > 0 ? (
                <section className='border-t-[0.5px] border-border/80 px-5 py-4 space-y-4'>
                  {status.active_task?.agent_nodes?.length ? (
                    <AgentNodeList nodes={status.active_task.agent_nodes} />
                  ) : null}
                  <AgentVersionsPanel
                    agents={status.agents ?? []}
                    outdated={status.agents_outdated ?? 0}
                    controlPlaneVersion={status.current_version ?? ''}
                    canRollout={canRolloutAgents}
                    rolloutBlockedReason={rolloutBlockedReason}
                    rollingOut={rollingOut}
                    otherBusy={rolloutOtherBusy}
                    onRolloutAgents={handleRolloutAgents}
                    onSyncCompanion={handleSyncCompanion}
                  />
                </section>
              ) : null}
            </>
          ) : (
            <>
              <StageSection
                stageTab={stageTab}
                onStageTabChange={setStageTab}
                stage={status.stage}
                status={status}
                canStage={canStage}
                stageBlockedReason={stageBlockedReason}
                offlineStageBlockedReason={offlineStageBlockedReason}
                activeAction={activeAction}
                fileUploadRef={fileUploadRef}
                onDownload={() => handleDownload()}
                onImport={(file, targetVersion) => handleImport(file, undefined, targetVersion)}
                onScan={handleScanOfflineStage}
                onRefreshCandidates={() => loadStatus({background: true})}
                onCancelStage={handleCancelStage}
              />

              <ExecuteSection
                status={status}
                stagedVersion={stagedVersion}
                newerThanStaged={newerThanStaged}
                canStage={canStage}
                canUpgrade={canUpgrade}
                executeBlockedReason={executeBlockedReason}
                canRolloutAgents={canRolloutAgents}
                rolloutBlockedReason={rolloutBlockedReason}
                activeAction={activeAction}
                onExecute={handleExecute}
                onRolloutAgents={handleRolloutAgents}
                onSimulateCheck={(sim) => handleCheck(sim)}
                onSimulateDownload={(sim) => handleDownload(sim)}
                onSimulateBadImport={() => {
                  const blob = new Blob(['x'], {type: 'application/gzip'});
                  const file = new File([blob], 'bad.bin', {
                    type: 'application/gzip',
                  });
                  return handleImport(file, 'bad_offline_import');
                }}
              />
            </>
          )}
        </div>
      ) : null}

      <HistorySection
        history={history}
        historyError={historyError}
        retryingHistory={retryingHistory}
        onRetryHistory={() => loadHistory({showRetrying: true})}
      />
    </div>
  );
}
