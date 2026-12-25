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
import {toast} from '@/lib/toast';
import {useAuth} from '@/hooks/use-auth';
import {AnimatedCalendarClockIcon as CalendarClock} from '@/components/icons/animated';
import {Button} from '@/components/arc/button/button';
import {Tooltip} from '@/components/arc/tooltip/tooltip';
import {
  BatchBar,
  ConfirmDialog,
  usePagedSelection,
} from '@/components/common/layout';
import services from '@/lib/services';
import type {
  SyncJobListSort,
  SyncJobStatusGroup,
  SyncJobSummary,
  SyncRestoreMode,
} from '@/lib/services/sync';
import {
  JobCleanupSettingsDialog,
  JobDeleteConfirmDialog,
  JobRecoverConfirmDialog,
  JobBulkPreviewSummary,
  JobDetailHost,
  JobTable,
  JobTableToolbar,
  buildRecoverRequest,
  canApplyJobBulkAction,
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
import type {JobDetailTab} from '@/components/common/sync/job-detail/types';
import {useProductionConfirmation} from '../sync/use-production-confirmation';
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

interface PendingJobConfirm {
  action: JobRowAction;
  jobs: SyncJobSummary[];
  bulk: boolean;
}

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
  const production = useProductionConfirmation();
  const t = useTranslations('jobTable');
  const tAlert = useTranslations('syncAlert');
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
          setDetail({job: job as SyncJobSummary, tab: 'topology'});
        } else {
          toast.warning(tAlert('deepLinkJobNotFound', {id: jobId}));
        }
      })
      .catch(() => {
        if (!cancelled) {
          appliedDeepLinkRef.current = jobId;
          toast.warning(tAlert('deepLinkJobNotFound', {id: jobId}));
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

  const runRowAction = useCallback(
    async (
      action: JobRowAction,
      job: SyncJobSummary,
      restoreMode?: SyncRestoreMode,
    ) => {
      try {
        if (action === 'delete') {
          const res = await services.sync.deleteJobs([job.id]);
          if (res.deleted.includes(job.id)) {
            toast.success(t('action.deleteOk', {id: job.id}));
            setDetail((prev) => (prev?.job.id === job.id ? null : prev));
          } else if (res.failed.length > 0) {
            toast.error(res.failed[0].message);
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
            buildRecoverRequest(restoreMode),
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
        toast.error(err instanceof Error ? err.message : t('action.failed'));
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
  const savepointSummary =
    confirm?.action === 'savepointStop'
      ? summarizeJobBulkSelection('savepointStop', confirm.jobs)
      : null;

  const handleConfirm = async (options?: JobBulkRunOptions) => {
    const pending = confirm;
    setConfirm(null);
    if (!pending || pending.jobs.length === 0) {
      return;
    }
    if (
      !(await production.confirmJobs(
        pending.action,
        pending.bulk
          ? pending.jobs.filter((job) =>
              canApplyJobBulkAction(pending.action, job, options),
            )
          : pending.jobs,
      ))
    ) {
      return;
    }
    if (pending.bulk) {
      void bulk
        .run(pending.action as JobBulkAction, pending.jobs, options)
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
      void runRowAction(pending.action, pending.jobs[0], options?.restoreMode);
    }
  };

  return (
    <div className='flex flex-col gap-3' data-testid='home-job-list'>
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
              className='shrink-0'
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
                <>
                  {t('bulk.result', {
                    ok: bulk.result.ok,
                    failed: bulk.result.failures.length,
                    skipped: bulk.result.skipped,
                  })}
                  {bulk.result.failures.slice(0, 3).map((item) => (
                    <span key={item.id} className='ml-2 text-destructive'>
                      {t('bulk.itemFailed', {
                        id: item.id,
                        message: item.message,
                      })}
                    </span>
                  ))}
                </>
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

      {production.dialog}
      <JobDeleteConfirmDialog
        open={confirm?.action === 'delete'}
        count={confirm?.jobs.length ?? 0}
        onOpenChange={(open) => !open && setConfirm(null)}
        onConfirm={handleConfirm}
      />

      <JobRecoverConfirmDialog
        open={confirm?.action === 'recover'}
        jobs={confirm?.jobs ?? []}
        bulk={confirm?.bulk ?? false}
        onOpenChange={(open) => !open && setConfirm(null)}
        onConfirm={handleConfirm}
        dialogTestId='home-job-action-confirm'
      />

      <ConfirmDialog
        open={
          confirm !== null &&
          confirm.action !== 'delete' &&
          confirm.action !== 'recover'
        }
        onOpenChange={(open) => !open && setConfirm(null)}
        title={
          confirm
            ? t(`confirm.${confirm.action}Title`, {count: confirm.jobs.length})
            : ''
        }
        description={confirm ? t(`confirm.${confirm.action}Desc`) : ''}
        cancelLabel={t('confirm.cancel')}
        confirmLabel={confirm ? t(`confirm.${confirm.action}Confirm`) : ''}
        confirmVariant='danger'
        disabled={savepointSummary ? savepointSummary.eligible === 0 : false}
        onConfirm={handleConfirm}
        dialogTestId='home-job-action-confirm'
      >
        {confirm?.action === 'savepointStop' &&
        (confirm.bulk || (savepointSummary?.eligible ?? 0) === 0) ? (
          <JobBulkPreviewSummary action='savepointStop' jobs={confirm.jobs} />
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
