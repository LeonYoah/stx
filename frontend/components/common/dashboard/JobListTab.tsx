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
import {useTheme} from 'next-themes';
import {useSearchParams} from 'next/navigation';
import {useTranslations} from 'next-intl';
import {CircleAlert, X} from 'lucide-react';
import {toast} from '@/lib/toast';
import {useAuth} from '@/hooks/use-auth';
import {AnimatedCalendarClockIcon as CalendarClock} from '@/components/icons/animated';
import {Button} from '@/components/arc/button/button';
import {Checkbox} from '@/components/arc/checkbox/checkbox';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {Tooltip} from '@/components/arc/tooltip/tooltip';
import {
  BatchBar,
  ConfirmDialog,
  usePagedSelection,
} from '@/components/common/layout';
import services from '@/lib/services';
import type {
  SyncJobListSort,
  SyncJobStatus,
  SyncJobStatusGroup,
  SyncJobSummary,
  SyncRestoreMode,
} from '@/lib/services/sync';
import {
  JobCleanupSettingsDialog,
  JobDeleteConfirmDialog,
  JobBulkPreviewSummary,
  JobDetailHost,
  JobTable,
  JobTableToolbar,
  RECOVERABLE_JOB_STATUSES,
  buildRecoverRequest,
  canApplyJobBulkAction,
  getJobBulkSkipReason,
  mergeKnownJobs,
  summarizeJobBulkSelection,
  useJobBulkActions,
  useJobList,
  useJobSparklines,
  useNotifiableUsers,
  JOB_STATUS_GROUPS,
  type JobActorContext,
  type JobBulkAction,
  type JobBulkRunOptions,
  type JobListQuery,
  type JobRowAction,
} from '@/components/common/sync/job-table';
import {restoreModeRestriction} from '@/components/common/sync/job-table/job-recovery';
import type {JobDetailTab} from '@/components/common/sync/job-detail/types';
import {
  EnvironmentBadge,
  environmentFilterToParam,
} from '../cluster/ClusterEnvironment';
import {isProduction} from '../sync/environment';
import type {DashboardQuery} from './use-dashboard-query';

const PAGE_SIZE = 50;
const LIST_POLL_MS = 30_000;
const DEFAULT_SORT: SyncJobListSort = 'started_at';
const VALID_SORTS: readonly string[] = [
  'attention',
  'started_at',
  'created_at',
  'rate',
  'read_rate',
  'write_rate',
  'read_total',
  'write_total',
];

const RECOVERY_MODES: SyncRestoreMode[] = ['auto', 'checkpoint', 'savepoint'];

interface PendingJobConfirm {
  action: JobRowAction;
  jobs: SyncJobSummary[];
  bulk: boolean;
}

interface ProdTarget {
  cluster: string;
  environment?: string;
  version: number;
  id: number;
}

interface ProdCheckState {
  loading: boolean;
  targets: ProdTarget[];
  blockedReason: string | null;
  error: string | null;
}

const EMPTY_PROD_CHECK: ProdCheckState = {
  loading: false,
  targets: [],
  blockedReason: null,
  error: null,
};

export function JobListTab({
  query,
  update,
  clusterNames,
}: {
  query: DashboardQuery;
  update: (
    patch: Partial<Record<keyof DashboardQuery, string | number | undefined>>,
  ) => void;
  clusterNames: Map<number, string>;
}) {
  const t = useTranslations('jobTable');
  const tRecover = useTranslations('jobTable.recoverDialog');
  const tAlert = useTranslations('syncAlert');
  const tStudio = useTranslations('workbenchStudio');
  const tHome = useTranslations('dashboard.home');
  const tCommon = useTranslations('common');
  const {resolvedTheme} = useTheme();
  const monacoTheme = resolvedTheme === 'light' ? 'vs' : 'vs-dark';
  const {user: currentUser} = useAuth();
  const searchParams = useSearchParams();
  const initiatorUsers = useNotifiableUsers();

  const [detail, setDetail] = useState<{
    job: SyncJobSummary;
    tab: JobDetailTab;
  } | null>(null);
  const [confirm, setConfirm] = useState<PendingJobConfirm | null>(null);
  const [cleanupOpen, setCleanupOpen] = useState(false);
  const [restoreMode, setRestoreMode] = useState<SyncRestoreMode>('auto');
  const [selectedStatuses, setSelectedStatuses] = useState<Set<SyncJobStatus>>(
    () => new Set(RECOVERABLE_JOB_STATUSES),
  );
  const [prodCheck, setProdCheck] = useState<ProdCheckState>(EMPTY_PROD_CHECK);
  const [prodCheckRetry, setProdCheckRetry] = useState(0);
  const [actionError, setActionError] = useState<string | null>(null);
  const [deepLinkNotice, setDeepLinkNotice] = useState<string | null>(null);

  const jobQuery = useMemo<JobListQuery>(
    () => ({
      statusGroup: (JOB_STATUS_GROUPS as readonly string[]).includes(
        query.status,
      )
        ? (query.status as SyncJobStatusGroup)
        : '',
      mode:
        query.mode === 'streaming' || query.mode === 'batch' ? query.mode : '',
      source:
        query.source === 'stx' || query.source === 'external'
          ? query.source
          : '',
      keyword: query.q,
      environment: environmentFilterToParam(query.environment),
      clusterId: query.clusterId,
      sort: VALID_SORTS.includes(query.sort)
        ? (query.sort as SyncJobListSort)
        : DEFAULT_SORT,
      order:
        query.order === 'asc' || query.order === 'desc' ? query.order : 'desc',

      activeRange:
        query.start || query.listRange === 'all' ? '' : query.listRange,
      activeFrom: query.start,
      activeTo: query.end,
      page: query.page,
    }),
    [query],
  );

  const onQueryChange = useCallback(
    (patch: Partial<JobListQuery>) => {
      const urlPatch: Partial<
        Record<keyof DashboardQuery, string | number | undefined>
      > = {};
      if (patch.statusGroup !== undefined) {
        urlPatch.status = patch.statusGroup || undefined;
      }
      if (patch.mode !== undefined) {
        urlPatch.mode = patch.mode || undefined;
      }
      if (patch.source !== undefined) {
        urlPatch.source = patch.source || undefined;
      }
      if (patch.keyword !== undefined) {
        urlPatch.q = patch.keyword || undefined;
      }
      if (patch.clusterId !== undefined) {
        urlPatch.clusterId = patch.clusterId;
      }
      if (patch.sort !== undefined) {
        urlPatch.sort = patch.sort;
      }
      if (patch.order !== undefined) {
        urlPatch.order = patch.order;
      }
      if (patch.page !== undefined) {
        urlPatch.page = patch.page;
      }
      update(urlPatch);
    },
    [update],
  );

  const list = useJobList({
    scope: {kind: 'all'},
    query: jobQuery,
    pageSize: PAGE_SIZE,
    pollMs: LIST_POLL_MS,
  });
  useEffect(() => {
    const rawJob = searchParams?.get('job')?.trim() ?? '';
    if (!/^\d+$/.test(rawJob)) {
      return;
    }
    const jobId = Number(rawJob);
    if (
      !Number.isSafeInteger(jobId) ||
      jobId <= 0 ||
      appliedDeepLinkRef.current === jobId
    ) {
      return;
    }
    const current = list.items.find((item) => item.id === jobId);
    if (current) {
      appliedDeepLinkRef.current = jobId;
      setDetail({job: current, tab: 'topology'});
      return;
    }
    if (list.loading) {
      return;
    }
    let cancelled = false;
    void services.sync
      .getJob(jobId)
      .then((job) => {
        if (cancelled) {
          return;
        }
        appliedDeepLinkRef.current = jobId;
        if (job) {
          setDeepLinkNotice(null);
          setDetail({job: job as SyncJobSummary, tab: 'topology'});
        } else {
          setDeepLinkNotice(tAlert('deepLinkJobNotFound', {id: jobId}));
        }
      })
      .catch(() => {
        if (!cancelled) {
          appliedDeepLinkRef.current = jobId;
          setDeepLinkNotice(tAlert('deepLinkJobNotFound', {id: jobId}));
        }
      });
    return () => {
      cancelled = true;
    };
  }, [list.items, list.loading, searchParams, tAlert]);
  const sparklines = useJobSparklines(list.items, list.updatedAt);
  const reloadJobs = list.reload;
  const bulk = useJobBulkActions(reloadJobs);

  const pageJobIds = useMemo(
    () => list.items.map((job) => job.id),
    [list.items],
  );
  const {ids: selected, setIds: setSelected} = usePagedSelection(pageJobIds);
  const knownJobsRef = useRef<ReadonlyMap<number, SyncJobSummary>>(new Map());
  const appliedDeepLinkRef = useRef<number | null>(null);

  const actor = useCallback(
    (job: SyncJobSummary): JobActorContext => ({
      isAdmin: currentUser?.is_admin ?? false,
      isOwner:
        currentUser !== null &&
        currentUser !== undefined &&
        job.created_by === currentUser.id,
      canRun: true,
      currentUserId: currentUser?.id,
      disableRecover: false,
    }),
    [currentUser],
  );

  useEffect(() => {
    if (!confirm) {
      setProdCheck(EMPTY_PROD_CHECK);
      return;
    }
    if (confirm.action === 'recover') {
      setRestoreMode('auto');
      setSelectedStatuses(new Set(RECOVERABLE_JOB_STATUSES));
    }
    if (confirm.action === 'delete' || confirm.jobs.length === 0) {
      setProdCheck(EMPTY_PROD_CHECK);
      return;
    }

    let cancelled = false;
    setProdCheck({
      loading: true,
      targets: [],
      blockedReason: null,
      error: null,
    });

    const inspectTargets = async () => {
      const targets: ProdTarget[] = [];
      const clusters = new Map<
        number,
        Awaited<ReturnType<typeof services.cluster.getCluster>>
      >();
      let blockedReason: string | null = null;
      try {
        for (const job of confirm.jobs) {
          const task =
            confirm.action === 'recover'
              ? await services.sync.getTask(job.task_id)
              : null;
          const id = Number(
            task?.cluster_id ?? job.cluster_id ?? job.submit_spec?.cluster_id,
          );
          if (!id) {
            continue;
          }
          const cluster =
            clusters.get(id) ?? (await services.cluster.getCluster(id));
          clusters.set(id, cluster);
          if (!isProduction(cluster)) {
            continue;
          }
          if (
            task &&
            (task.status !== 'published' ||
              !task.current_version ||
              task.unpublished_changes)
          ) {
            blockedReason = tStudio('publishBeforeRun');
            continue;
          }
          targets.push({
            cluster: cluster.name,
            environment: cluster.environment,
            id: job.id,
            version: task?.current_version ?? job.task_version,
          });
        }
        if (!cancelled) {
          setProdCheck({
            loading: false,
            targets,
            blockedReason,
            error: null,
          });
        }
      } catch {
        if (!cancelled) {
          setProdCheck({
            loading: false,
            targets: [],
            blockedReason: null,
            error: tStudio('targetCheckFailed'),
          });
        }
      }
    };

    void inspectTargets();
    return () => {
      cancelled = true;
    };
  }, [confirm, prodCheckRetry, tStudio]);

  const runRowAction = useCallback(
    async (
      action: JobRowAction,
      job: SyncJobSummary,
      restoreModeArg?: SyncRestoreMode,
    ) => {
      setActionError(null);
      try {
        if (action === 'delete') {
          const res = await services.sync.deleteJobs([job.id]);
          if (res.deleted.includes(job.id)) {
            toast.success(t('action.deleteOk', {id: job.id}));
            setDetail((prev) => (prev?.job.id === job.id ? null : prev));
          } else if (res.failed.length > 0) {
            const message = res.failed[0].message;
            setActionError(message);
            toast.error(message);
          } else {
            toast.warning(t('action.deleteSkipped', {id: job.id}));
          }
        } else if (action === 'forceStop') {
          const stopped = await services.sync.forceStopJob(job.id);
          setDetail((prev) => prev?.job.id === job.id ? {...prev, job: stopped} : prev);
          toast.success(t('action.forceStopOk', {id: job.id}));
        } else if (action === 'recover') {
          await services.sync.recoverJob(
            job.id,
            buildRecoverRequest(restoreModeArg),
          );
          toast.success(t('action.recoverOk', {id: job.id}));
        } else {
          await services.sync.cancelJob(job.id, {
            stop_with_savepoint: action === 'savepointStop',
          });
          toast.success(
            t(
              action === 'savepointStop'
                ? 'action.savepointOk'
                : 'action.stopOk',
              {
                id: job.id,
              },
            ),
          );
        }
      } catch (err) {
        const message = err instanceof Error ? err.message : t('action.failed');
        setActionError(message);
        toast.error(message);
      } finally {
        reloadJobs();
      }
    },
    [reloadJobs, t],
  );

  const knownJobs = useMemo(() => {
    knownJobsRef.current = mergeKnownJobs([], list.items, knownJobsRef.current);
    return knownJobsRef.current;
  }, [list.items]);
  const selectedJobs = useMemo(
    () =>
      [...selected]
        .map((id) => knownJobs.get(id))
        .filter((job): job is SyncJobSummary => job != null),
    [selected, knownJobs],
  );
  const selectedJobsByAction = useMemo(
    () => ({
      stop: selectedJobs.filter((job) => canApplyJobBulkAction('stop', job)),
      recover: selectedJobs.filter((job) =>
        canApplyJobBulkAction('recover', job),
      ),
      forceStop: selectedJobs.filter((job) =>
        canApplyJobBulkAction('forceStop', job),
      ),
      delete: selectedJobs.filter((job) =>
        canApplyJobBulkAction('delete', job),
      ),
    }),
    [selectedJobs],
  );
  const isRecover = confirm?.action === 'recover';
  const allowedRecoverStatuses = useMemo(
    () =>
      RECOVERABLE_JOB_STATUSES.filter((status) => selectedStatuses.has(status)),
    [selectedStatuses],
  );
  const recoverOptions = useMemo<JobBulkRunOptions>(
    () =>
      confirm?.bulk
        ? {restoreMode, allowedRecoverStatuses}
        : {restoreMode},
    [allowedRecoverStatuses, confirm?.bulk, restoreMode],
  );
  const recoverCandidates = useMemo(() => {
    if (!confirm || confirm.action !== 'recover') {
      return [];
    }
    return confirm.bulk
      ? confirm.jobs.filter(
          (job) => getJobBulkSkipReason('recover', job) === null,
        )
      : confirm.jobs.slice(0, 1);
  }, [confirm]);
  const availableRecoverModes = useMemo(
    () =>
      RECOVERY_MODES.filter(
        (mode) =>
          mode === 'auto' ||
          recoverCandidates.some((job) => !restoreModeRestriction(job, mode)),
      ),
    [recoverCandidates],
  );
  const recoverCanConfirm =
    !isRecover ||
    (availableRecoverModes.includes(restoreMode) &&
      (confirm?.bulk
        ? summarizeJobBulkSelection('recover', confirm.jobs, recoverOptions)
            .eligible > 0
        : (confirm?.jobs.length ?? 0) === 1));
  const savepointSummary =
    confirm?.action === 'savepointStop'
      ? summarizeJobBulkSelection('savepointStop', confirm.jobs)
      : null;

  const eligibleProdTargetIds = useMemo(() => {
    if (!confirm || prodCheck.targets.length === 0) {
      return new Set<number>();
    }
    const eligibleJobs = confirm.bulk
      ? confirm.jobs.filter((job) =>
          canApplyJobBulkAction(
            confirm.action,
            job,
            isRecover ? recoverOptions : undefined,
          ),
        )
      : confirm.jobs;
    return new Set(eligibleJobs.map((job) => job.id));
  }, [confirm, isRecover, prodCheck.targets.length, recoverOptions]);

  const visibleProdTargets = useMemo(
    () => prodCheck.targets.filter((target) => eligibleProdTargetIds.has(target.id)),
    [eligibleProdTargetIds, prodCheck.targets],
  );
  const hasProdTargets = visibleProdTargets.length > 0;
  const prodBlocked = Boolean(prodCheck.blockedReason || prodCheck.error);
  const recoverModeDescKey =
    restoreMode === 'checkpoint'
      ? 'checkpointDescription'
      : restoreMode === 'savepoint'
        ? 'savepointDescription'
        : 'autoDescription';

  const handleConfirm = async (options?: JobBulkRunOptions) => {
    const pending = confirm;
    if (!pending || pending.jobs.length === 0) {
      setConfirm(null);
      return;
    }
    if (pending.action !== 'delete' && (prodCheck.loading || prodBlocked)) {
      return;
    }
    setConfirm(null);
    const effectiveOptions =
      pending.action === 'recover' ? (options ?? recoverOptions) : options;
    if (pending.bulk) {
      void bulk
        .run(pending.action as JobBulkAction, pending.jobs, effectiveOptions)
        .then((outcome) => {
          setSelected(new Set());
          const deleted = new Set(outcome.deletedIds ?? []);
          if (deleted.size > 0) {
            setDetail((prev) =>
              prev && deleted.has(prev.job.id) ? null : prev,
            );
          }
        });
    } else {
      void runRowAction(
        pending.action,
        pending.jobs[0],
        effectiveOptions?.restoreMode,
      );
    }
  };

  return (
    <div className='flex flex-col gap-3' data-testid='home-job-list'>
      {deepLinkNotice ? (
        <div
          className='flex items-center justify-between gap-2 rounded-lg border border-[color-mix(in_oklab,var(--warning)_30%,transparent)] bg-[color-mix(in_oklab,var(--warning)_8%,transparent)] px-3 py-2 text-xs text-[var(--warning)]'
          role='status'
          data-testid='home-job-deeplink-notice'
        >
          <span className='min-w-0 [overflow-wrap:anywhere]'>
            {deepLinkNotice}
          </span>
          <Button
            type='button'
            size='sm'
            variant='ghost'
            iconOnly
            aria-label={tCommon('close')}
            onClick={() => setDeepLinkNotice(null)}
          >
            <X className='size-3.5' aria-hidden />
          </Button>
        </div>
      ) : null}
      {actionError ? (
        <div
          className='flex items-center justify-between gap-2 rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-2 text-xs text-destructive'
          role='alert'
          data-testid='home-job-action-error'
        >
          <div className='flex min-w-0 items-center gap-2'>
            <CircleAlert className='size-4 shrink-0' aria-hidden />
            <span className='min-w-0 [overflow-wrap:anywhere]'>
              {actionError}
            </span>
          </div>
          <Button
            type='button'
            size='sm'
            variant='ghost'
            iconOnly
            aria-label={tCommon('close')}
            onClick={() => setActionError(null)}
          >
            <X className='size-3.5' aria-hidden />
          </Button>
        </div>
      ) : null}
      <div className='flex items-start gap-2'>
        <div className='flex min-w-0 flex-1 flex-col gap-3'>
          <JobTableToolbar
            preset='global'
            query={jobQuery}
            onQueryChange={onQueryChange}
            statusCounts={list.statusCounts}
            testIdPrefix='home-job'
          />
        </div>
        {currentUser?.is_admin ? (
          <Tooltip content={t('cleanup.title')}>
            <Button
              type='button'
              size='sm'
              variant='secondary'
              iconOnly
              className='shrink-0 [@media(pointer:coarse)]:min-h-11 [@media(pointer:coarse)]:min-w-11'
              aria-label={t('cleanup.title')}
              onClick={() => setCleanupOpen(true)}
              data-testid='home-job-cleanup-settings'
            >
              <CalendarClock className='size-3.5' aria-hidden />
            </Button>
          </Tooltip>
        ) : null}
      </div>
      <JobCleanupSettingsDialog
        open={cleanupOpen}
        onOpenChange={setCleanupOpen}
        onCleaned={list.reload}
      />

      <JobTable
        preset='global'
        data={list}
        query={jobQuery}
        onQueryChange={onQueryChange}
        pageSize={PAGE_SIZE}
        sparklines={sparklines}
        clusterNames={clusterNames}
        actor={actor}
        initiatorUsers={initiatorUsers}
        currentUserId={currentUser?.id}
        currentUsername={currentUser?.username || currentUser?.nickname}
        selection={{ids: selected, onChange: setSelected}}
        bulkBar={
          <BatchBar
            placement='viewport'
            selectedCount={selected.size}
            selectedText={t('selected', {count: selected.size})}
            clearLabel={t('clearSelection')}
            busy={Boolean(bulk.running)}
            testId='home-job-bulk'
            result={
              bulk.result ? (
                <div className='flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 tabular-nums'>
                  <span className='shrink-0'>
                    {t('bulk.result', {
                      ok: bulk.result.ok,
                      failed: bulk.result.failures.length,
                      skipped: bulk.result.skipped,
                    })}
                  </span>
                  {bulk.result.failures.slice(0, 3).map((item) => (
                    <span
                      key={item.id}
                      className='min-w-0 max-w-full text-destructive [overflow-wrap:anywhere]'
                    >
                      {t('bulk.itemFailed', {
                        id: item.id,
                        message: item.message,
                      })}
                    </span>
                  ))}
                  {bulk.result.failures.length > 3 ? (
                    <span className='shrink-0 font-medium text-destructive'>
                      +{bulk.result.failures.length - 3}
                    </span>
                  ) : null}
                </div>
              ) : null
            }
            onClear={() => {
              setSelected(new Set());
              bulk.clearResult();
            }}
          >
            <Button
              type='button'
              size='sm'
              variant='secondary'
              disabled={
                Boolean(bulk.running) || selectedJobsByAction.stop.length === 0
              }
              onClick={() =>
                setConfirm({
                  action: 'stop',
                  jobs: selectedJobsByAction.stop,
                  bulk: true,
                })
              }
            >
              {t('stop')}
            </Button>
            <Button
              type='button'
              size='sm'
              variant='secondary'
              disabled={Boolean(bulk.running)}
              data-testid='home-job-bulk-savepoint-stop'
              onClick={() =>
                setConfirm({
                  action: 'savepointStop',
                  jobs: selectedJobs,
                  bulk: true,
                })
              }
            >
              {t('savepointStop')}
            </Button>
            <Button
              type='button'
              size='sm'
              variant='secondary'
              disabled={
                Boolean(bulk.running) ||
                selectedJobsByAction.recover.length === 0
              }
              onClick={() =>
                setConfirm({
                  action: 'recover',
                  jobs: selectedJobs,
                  bulk: true,
                })
              }
            >
              {t('recover')}
            </Button>
            <Button
              type='button'
              size='sm'
              variant='danger'
              disabled={
                Boolean(bulk.running) ||
                selectedJobsByAction.forceStop.length === 0
              }
              data-testid='home-job-bulk-force-stop'
              onClick={() =>
                setConfirm({
                  action: 'forceStop',
                  jobs: selectedJobsByAction.forceStop,
                  bulk: true,
                })
              }
            >
              {t('forceStop')}
            </Button>
            <Button
              type='button'
              size='sm'
              variant='danger'
              disabled={
                Boolean(bulk.running) ||
                selectedJobsByAction.delete.length === 0
              }
              data-testid='home-job-bulk-delete'
              onClick={() =>
                setConfirm({
                  action: 'delete',
                  jobs: selectedJobsByAction.delete,
                  bulk: true,
                })
              }
            >
              {t('delete')}
            </Button>
          </BatchBar>
        }
        onRowActivate={(job) => setDetail({job, tab: 'topology'})}
        onOpenDetail={(job, tab) => setDetail({job, tab: tab ?? 'topology'})}
        onAction={(action, job) =>
          setConfirm({action, jobs: [job], bulk: false})
        }
        testIdPrefix='home-job'
      />

      <JobDeleteConfirmDialog
        open={confirm?.action === 'delete'}
        count={confirm?.jobs.length ?? 0}
        onOpenChange={(open) => !open && setConfirm(null)}
        onConfirm={handleConfirm}
      />

      <ConfirmDialog
        open={confirm !== null && confirm.action !== 'delete'}
        onOpenChange={(open) => !open && setConfirm(null)}
        title={
          confirm
            ? hasProdTargets
              ? tStudio('productionConfirm', {
                  action: tStudio(`production_${confirm.action}`),
                })
              : confirm.action === 'recover'
                ? confirm.bulk || !confirm.jobs[0]
                  ? tRecover('title', {count: confirm.jobs.length})
                  : tRecover('singleTitle', {id: confirm.jobs[0].id})
                : t(`confirm.${confirm.action}Title`, {
                    count: confirm.jobs.length,
                  })
            : ''
        }
        description={
          confirm
            ? confirm.action === 'recover'
              ? availableRecoverModes.length === 1
                ? tRecover('autoOnly')
                : tRecover(recoverModeDescKey)
              : t(`confirm.${confirm.action}Desc`)
            : ''
        }
        cancelLabel={
          confirm?.action === 'recover' ? tRecover('cancel') : t('confirm.cancel')
        }
        confirmLabel={
          confirm
            ? hasProdTargets
              ? tStudio(`production_${confirm.action}`)
              : confirm.action === 'recover'
                ? tRecover('confirm')
                : t(`confirm.${confirm.action}Confirm`)
            : ''
        }
        confirmVariant={
          confirm?.action === 'recover' && !hasProdTargets ? 'primary' : 'danger'
        }
        loading={prodCheck.loading}
        disabled={
          prodBlocked ||
          (isRecover
            ? !recoverCanConfirm
            : savepointSummary
              ? savepointSummary.eligible === 0
              : false)
        }
        onConfirm={() => void handleConfirm(isRecover ? recoverOptions : undefined)}
        dialogTestId='home-job-action-confirm'
        confirmTestId={isRecover ? 'job-recover-confirm-action' : undefined}
      >
        {isRecover && confirm ? (
          <div className='space-y-4'>
            {availableRecoverModes.length > 1 ? (
              <SegmentedControl
                label={tRecover('modeLabel')}
                value={restoreMode}
                onValueChange={(value) =>
                  setRestoreMode(value as SyncRestoreMode)
                }
                options={availableRecoverModes.map((mode) => ({
                  value: mode,
                  label: tRecover(`modes.${mode}`),
                  testId: `recover-mode-${mode}`,
                }))}
                className='w-full'
              />
            ) : null}
            {confirm.bulk ? (
              <div className='space-y-2 border-t-[0.5px] border-border/80 pt-3'>
                <div className='text-sm font-medium'>
                  {tRecover('statusLabel')}
                </div>
                <div className='flex flex-wrap items-center gap-x-4 gap-y-2'>
                  {RECOVERABLE_JOB_STATUSES.map((status) => (
                    <Checkbox
                      key={status}
                      label={`${tRecover(`statuses.${status}`)} (${recoverCandidates.filter((job) => job.status === status).length})`}
                      checked={selectedStatuses.has(status)}
                      onCheckedChange={(checked) => {
                        setSelectedStatuses((current) => {
                          const next = new Set(current);
                          if (checked === true) {
                            next.add(status);
                          } else {
                            next.delete(status);
                          }
                          return next;
                        });
                      }}
                      data-testid={`recover-status-${status}`}
                    />
                  ))}
                </div>
              </div>
            ) : null}
            {confirm.bulk ? (
              <JobBulkPreviewSummary
                action='recover'
                jobs={confirm.jobs}
                options={recoverOptions}
              />
            ) : null}
          </div>
        ) : null}
        {confirm?.action === 'savepointStop' &&
        (confirm.bulk || (savepointSummary?.eligible ?? 0) === 0) ? (
          <JobBulkPreviewSummary action='savepointStop' jobs={confirm.jobs} />
        ) : null}
        {hasProdTargets ? (
          <div
            className='space-y-1.5 rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-2.5 text-sm'
            role='alert'
            data-testid='home-job-prod-warning'
          >
            <p className='font-medium text-destructive'>
              {tStudio('productionReview')}
            </p>
            <ul className='max-h-[40dvh] space-y-0.5 overflow-auto font-sans text-xs tabular-nums text-foreground'>
              {visibleProdTargets.map((target) => (
                <li
                  key={target.id}
                  className='flex flex-wrap items-center gap-1.5 [overflow-wrap:anywhere]'
                >
                  <span>{target.cluster}</span>
                  <EnvironmentBadge
                    environment={target.environment}
                    className='shrink-0 px-1.5 py-0 text-[10px]'
                  />
                  <span>
                    #{target.id} ·{' '}
                    {target.version
                      ? `v${target.version}`
                      : tStudio('versionUnknown')}
                  </span>
                </li>
              ))}
            </ul>
          </div>
        ) : null}
        {prodCheck.blockedReason ? (
          <p
            className='rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-2 text-xs text-destructive'
            role='alert'
            data-testid='home-job-prod-blocked'
          >
            {prodCheck.blockedReason}
          </p>
        ) : null}
        {prodCheck.error ? (
          <div
            className='flex items-center justify-between gap-2 rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-2 text-xs text-destructive'
            role='alert'
            data-testid='home-job-prod-error'
          >
            <span className='min-w-0 [overflow-wrap:anywhere]'>
              {prodCheck.error}
            </span>
            <Button
              type='button'
              size='sm'
              variant='secondary'
              className='shrink-0'
              onClick={() => setProdCheckRetry((value) => value + 1)}
              data-testid='home-job-prod-retry'
            >
              {tHome('retry')}
            </Button>
          </div>
        ) : null}
      </ConfirmDialog>

      <JobDetailHost
        job={detail?.job ?? null}
        open={detail !== null}
        onOpenChange={(open) => !open && setDetail(null)}
        tab={detail?.tab ?? 'topology'}
        onTabChange={(tab) =>
          setDetail((prev) => (prev ? {...prev, tab} : prev))
        }
        actor={
          detail
            ? actor(detail.job)
            : {
                isAdmin: false,
                isOwner: false,
                canRun: false,
                disableRecover: false,
              }
        }
        onAction={(action, job) =>
          setConfirm({action, jobs: [job], bulk: false})
        }
        monacoTheme={monacoTheme}
      />
    </div>
  );
}
