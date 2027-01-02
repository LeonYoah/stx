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
import {Loader2, TriangleAlert} from 'lucide-react';
import {Button} from '@/components/arc/button/button';
import {Checkbox} from '@/components/arc/checkbox/checkbox';
import {Dialog, DialogContent} from '@/components/arc/dialog/dialog';
import {EmptyState} from '@/components/arc/empty-state/empty-state';
import {SearchField} from '@/components/arc/search-field/search-field';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {Select} from '@/components/arc/select/select';
import {
  BatchBar,
  TableCard,
  TruncatedText,
  usePagedSelection,
} from '@/components/common/layout';
import {
  EnvironmentBadge,
  EnvironmentFilterSelect,
  environmentFilterToParam,
  environmentLabelKey,
  type EnvironmentFilterValue,
} from '@/components/common/cluster/ClusterEnvironment';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import services from '@/lib/services';
import type {ClusterInfo} from '@/lib/services/cluster';
import type {
  SyncJobStatus,
  SyncTask,
  SyncTaskBatchAction,
  SyncTaskBatchRequest,
  SyncTaskBatchResult,
  SyncTaskListParams,
  SyncTaskPublishBucket,
  SyncTaskScheduleFilter,
  SyncTaskTreeNode,
} from '@/lib/services/sync/types';
import {formatTimeTz} from '@/lib/timezone';
import {toast} from '@/lib/toast';
import {cn} from '@/lib/utils';

import {
  DEFAULT_JOB_PAGE_SIZE,
  JOB_PAGE_SIZE_OPTIONS,
  parseJobPageSize,
} from './job-table';

const BATCH_START_MAX_ITEMS = 50;

export interface TaskManageViewProps {
  clusters: ClusterInfo[];
  tree: SyncTaskTreeNode[];
  refreshToken: number;
  pageSize?: number;
  onPageSizeChange?: (pageSize: number) => void;
  envFilter?: EnvironmentFilterValue;
  onEnvFilterChange?: (value: EnvironmentFilterValue) => void;
  clusterId?: string;
  onClusterIdChange?: (value: string) => void;
  onOpenTask: (taskId: number) => void;
  onViewTaskRuns?: (task: SyncTask) => void;
  onExportTasks: (taskIds: number[]) => void;
  onCreateTask: () => void;
  onImportBundle: () => void;
  onMutated: () => void;
}

interface FolderOption {
  id: number;
  label: string;
}

function collectManageFolders(
  nodes: SyncTaskTreeNode[],
  prefix = '',
): FolderOption[] {
  return nodes.flatMap((node) => {
    if (node.node_type !== 'folder') {
      return [];
    }
    const label = prefix ? `${prefix}/${node.name}` : node.name;
    return [
      {id: node.id, label},
      ...collectManageFolders(node.children ?? [], label),
    ];
  });
}

function publishBucketOf(task: SyncTask): Exclude<SyncTaskPublishBucket, 'all'> {
  if (task.status !== 'published') {
    return 'draft';
  }
  return task.unpublished_changes ? 'dirty' : 'published';
}

function jobStatusTone(status?: SyncJobStatus): string {
  switch (status) {
    case 'running':
    case 'pending':
    case 'doing_savepoint':
      return 'bg-sky-500/12 text-sky-700 dark:text-sky-300';
    case 'success':
    case 'savepoint_done':
      return 'bg-emerald-500/12 text-emerald-700 dark:text-emerald-300';
    case 'failed':
    case 'failing':
      return 'bg-rose-500/12 text-rose-700 dark:text-rose-300';
    default:
      return 'bg-muted text-muted-foreground';
  }
}

export function TaskManageView({
  clusters,
  tree,
  refreshToken,
  pageSize: controlledPageSize,
  onPageSizeChange,
  envFilter: controlledEnvFilter,
  onEnvFilterChange,
  clusterId: controlledClusterId,
  onClusterIdChange,
  onOpenTask,
  onViewTaskRuns,
  onExportTasks,
  onCreateTask,
  onImportBundle,
  onMutated,
}: TaskManageViewProps) {
  const t = useTranslations('workbenchStudio');
  const common = useTranslations('common');

  const [publishBucket, setPublishBucket] =
    useState<SyncTaskPublishBucket>('all');
  const [folderId, setFolderId] = useState<string>('all');
  const [internalEnvFilter, setInternalEnvFilter] =
    useState<EnvironmentFilterValue>('all');
  const [internalClusterId, setInternalClusterId] = useState<string>('all');
  const envFilter = controlledEnvFilter ?? internalEnvFilter;
  const clusterId = controlledClusterId ?? internalClusterId;
  const setEnvFilter = useCallback(
    (value: EnvironmentFilterValue) => {
      if (onEnvFilterChange) {
        onEnvFilterChange(value);
      } else {
        setInternalEnvFilter(value);
      }
    },
    [onEnvFilterChange],
  );
  const setClusterId = useCallback(
    (value: string) => {
      if (onClusterIdChange) {
        onClusterIdChange(value);
      } else {
        setInternalClusterId(value);
      }
    },
    [onClusterIdChange],
  );
  const [scheduleFilter, setScheduleFilter] =
    useState<SyncTaskScheduleFilter>('all');
  const [keyword, setKeyword] = useState('');
  const [appliedKeyword, setAppliedKeyword] = useState('');
  const [composing, setComposing] = useState(false);
  const [page, setPage] = useState(1);
  const [internalPageSize, setInternalPageSize] = useState(
    DEFAULT_JOB_PAGE_SIZE,
  );
  const pageSize = parseJobPageSize(controlledPageSize ?? internalPageSize);
  const prevPageSizeRef = useRef(pageSize);

  useEffect(() => {
    if (prevPageSizeRef.current !== pageSize) {
      prevPageSizeRef.current = pageSize;
      setPage(1);
    }
  }, [pageSize]);

  const handlePageSizeChange = useCallback(
    (nextSize: number) => {
      const normalized = parseJobPageSize(nextSize);
      setPage(1);
      if (onPageSizeChange) {
        onPageSizeChange(normalized);
      } else {
        setInternalPageSize(normalized);
      }
    },
    [onPageSizeChange],
  );

  const [items, setItems] = useState<SyncTask[]>([]);
  const [total, setTotal] = useState(0);
  const [publishCounts, setPublishCounts] = useState<
    Partial<Record<SyncTaskPublishBucket, number>>
  >({});
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [reloadTick, setReloadTick] = useState(0);
  const reqSeqRef = useRef(0);

  const [batchModal, setBatchModal] = useState<{
    action: SyncTaskBatchAction;
    taskIds: number[];
    targetClusterId: string;
    targetFolderId: string;
    preview: SyncTaskBatchResult | null;
    previewLoading: boolean;
    previewError: string | null;
    prodConfirmed: boolean;
    executing: boolean;
  } | null>(null);
  const [lastBatchResult, setLastBatchResult] =
    useState<SyncTaskBatchResult | null>(null);

  const folderOptions = useMemo(() => collectManageFolders(tree), [tree]);
  const pageIds = useMemo(() => items.map((item) => item.id), [items]);
  const selection = usePagedSelection<number>(pageIds);

  useEffect(() => {
    if (composing) {
      return;
    }
    const trimmed = keyword.trim();
    if (trimmed === appliedKeyword) {
      return;
    }
    const timer = window.setTimeout(() => {
      setAppliedKeyword(trimmed);
      setPage(1);
    }, 280);
    return () => window.clearTimeout(timer);
  }, [keyword, appliedKeyword, composing]);

  const loadList = useCallback(async () => {
    const seq = ++reqSeqRef.current;
    setLoading(true);
    setError(null);
    const params: SyncTaskListParams = {
      type: 'file',
      lite: 1,
      with_counts: 1,
      page,
      page_size: pageSize,
    };
    if (publishBucket !== 'all') {
      params.publish_status = publishBucket;
    }
    if (folderId !== 'all') {
      params.folder_id = Number(folderId);
    }
    const envParam = environmentFilterToParam(envFilter);
    if (envParam) {
      params.environment = envParam;
    }
    if (clusterId !== 'all') {
      params.cluster_id = Number(clusterId);
    }
    if (scheduleFilter !== 'all') {
      params.schedule_state = scheduleFilter;
    }
    if (appliedKeyword) {
      params.keyword = appliedKeyword;
    }
    try {
      const data = await services.sync.listTasks(params);
      if (seq !== reqSeqRef.current) {
        return;
      }
      setItems(data.items);
      setTotal(data.total);
      if (data.publish_counts) {
        setPublishCounts(data.publish_counts);
      }
    } catch (err: unknown) {
      if (seq !== reqSeqRef.current) {
        return;
      }
      setError(
        err instanceof Error && err.message.trim()
          ? err.message
          : t('taskManageLoadFailed'),
      );
    } finally {
      if (seq === reqSeqRef.current) {
        setLoading(false);
      }
    }
  }, [
    page,
    pageSize,
    publishBucket,
    folderId,
    envFilter,
    clusterId,
    scheduleFilter,
    appliedKeyword,
    t,
  ]);

  useEffect(() => {
    void loadList();
  }, [loadList, refreshToken, reloadTick]);

  const hasActiveFilters =
    publishBucket !== 'all' ||
    folderId !== 'all' ||
    envFilter !== 'all' ||
    clusterId !== 'all' ||
    scheduleFilter !== 'all' ||
    appliedKeyword.length > 0;

  const clearFilters = () => {
    setPublishBucket('all');
    setFolderId('all');
    setEnvFilter('all');
    setClusterId('all');
    setScheduleFilter('all');
    setKeyword('');
    setAppliedKeyword('');
    setPage(1);
  };

  const runBatchPreview = useCallback(
    async (
      action: SyncTaskBatchAction,
      taskIds: number[],
      targetClusterId: string,
      targetFolderId: string,
    ) => {
      if (action === 'set_cluster' && !Number(targetClusterId)) {
        setBatchModal((prev) =>
          prev
            ? {
                ...prev,
                preview: null,
                previewLoading: false,
                previewError: null,
              }
            : null,
        );
        return;
      }
      if (action === 'move' && !Number(targetFolderId)) {
        setBatchModal((prev) =>
          prev
            ? {
                ...prev,
                preview: null,
                previewLoading: false,
                previewError: null,
              }
            : null,
        );
        return;
      }
      setBatchModal((prev) =>
        prev
          ? {
              ...prev,
              previewLoading: true,
              previewError: null,
              prodConfirmed: false,
            }
          : null,
      );
      const req: SyncTaskBatchRequest = {
        action,
        task_ids: taskIds,
        dry_run: true,
      };
      if (action === 'set_cluster') {
        req.cluster_id = Number(targetClusterId);
      }
      if (action === 'move') {
        req.parent_id = Number(targetFolderId);
      }
      try {
        const preview = await services.sync.batchTasks(req);
        setBatchModal((prev) =>
          prev
            ? {
                ...prev,
                preview,
                previewLoading: false,
                previewError: null,
              }
            : null,
        );
      } catch (err: unknown) {
        setBatchModal((prev) =>
          prev
            ? {
                ...prev,
                preview: null,
                previewLoading: false,
                previewError:
                  err instanceof Error && err.message.trim()
                    ? err.message
                    : t('taskManageBatchFailed'),
              }
            : null,
        );
      }
    },
    [t],
  );

  const openBatchAction = (action: SyncTaskBatchAction) => {
    const taskIds = Array.from(selection.ids);
    if (taskIds.length === 0) {
      return;
    }
    const defaultClusterId = '';
    const defaultFolderId = '';
    const needsTargetChoice = action === 'set_cluster' || action === 'move';
    const exceedsStartLimit =
      action === 'start' && taskIds.length > BATCH_START_MAX_ITEMS;
    setBatchModal({
      action,
      taskIds,
      targetClusterId: defaultClusterId,
      targetFolderId: defaultFolderId,
      preview: null,
      previewLoading: !needsTargetChoice && !exceedsStartLimit,
      previewError: exceedsStartLimit
        ? t('taskManageStartLimitHint', {max: BATCH_START_MAX_ITEMS})
        : null,
      prodConfirmed: false,
      executing: false,
    });
    if (!needsTargetChoice && !exceedsStartLimit) {
      void runBatchPreview(action, taskIds, defaultClusterId, defaultFolderId);
    }
  };

  const executeBatchModal = async () => {
    if (!batchModal || batchModal.executing || !batchModal.preview) {
      return;
    }
    setBatchModal((prev) => (prev ? {...prev, executing: true} : null));
    const req: SyncTaskBatchRequest = {
      action: batchModal.action,
      task_ids: batchModal.taskIds,
      dry_run: false,
      confirm_production:
        !batchModal.preview.requires_prod_confirm || batchModal.prodConfirmed,
    };
    if (batchModal.action === 'set_cluster') {
      req.cluster_id = Number(batchModal.targetClusterId);
    }
    if (batchModal.action === 'move') {
      req.parent_id = Number(batchModal.targetFolderId);
    }
    try {
      const res = await services.sync.batchTasks(req);
      setLastBatchResult(res);
      setBatchModal(null);
      if (res.failures.length > 0) {
        selection.setIds(new Set(res.failures.map((item) => item.id)));
        toast.warning(
          t('taskManageBatchResult', {
            ok: res.succeeded_count,
            skipped: res.skipped_count,
            failed: res.failed_count,
          }),
        );
      } else {
        selection.clear();
        toast.success(
          t('taskManageBatchResult', {
            ok: res.succeeded_count,
            skipped: res.skipped_count,
            failed: res.failed_count,
          }),
        );
      }
      setReloadTick((v) => v + 1);
      onMutated();
    } catch (err: unknown) {
      setBatchModal((prev) =>
        prev
          ? {
              ...prev,
              executing: false,
              previewError:
                err instanceof Error && err.message.trim()
                  ? err.message
                  : t('taskManageBatchFailed'),
            }
          : null,
      );
    }
  };

  const totalPages = Math.max(1, Math.ceil(total / pageSize));
  const publishOptions = useMemo(
    () =>
      (['all', 'draft', 'dirty', 'published'] as const).map((bucket) => ({
        value: bucket,
        label: t(`taskManagePublish_${bucket}`),
        accessory:
          typeof publishCounts[bucket] === 'number' ? (
            <span className='min-w-[1.25rem] text-center text-[11px] tabular-nums opacity-75'>
              {publishCounts[bucket]}
            </span>
          ) : undefined,
        testId: `task-manage-bucket-${bucket}`,
      })),
    [publishCounts, t],
  );

  const skipReasonEntries = batchModal?.preview
    ? Object.entries(batchModal.preview.skip_reasons).filter(
        ([, count]) => count > 0,
      )
    : [];

  return (
    <div
      data-testid='workbench-manage-view'
      className='flex min-h-0 flex-1 flex-col gap-3 pb-16'
    >
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <div className='max-w-full overflow-x-auto'>
          <SegmentedControl
            label={t('taskManagePublishFilter')}
            value={publishBucket}
            onValueChange={(value) => {
              setPublishBucket(value as SyncTaskPublishBucket);
              setPage(1);
            }}
            options={publishOptions}
          />
        </div>
        <div className='flex flex-wrap items-center gap-2'>
          <div className='w-36'>
            <Select
              aria-label={t('taskManageFolderFilter')}
              data-testid='task-manage-folder-filter'
              value={folderId}
              onValueChange={(value) => {
                setFolderId(value);
                setPage(1);
              }}
              options={[
                {value: 'all', label: t('taskManageAllFolders')},
                ...folderOptions.map((item) => ({
                  value: String(item.id),
                  label: `${item.label}/`,
                })),
              ]}
            />
          </div>
          <EnvironmentFilterSelect
            value={envFilter}
            onValueChange={(value) => {
              setEnvFilter(value);
              setPage(1);
            }}
            includeUnset
            ariaLabel={t('clusterEnvironment')}
            dataTestId='task-manage-env-filter'
          />
          <div className='w-40'>
            <Select
              aria-label={t('executionCluster')}
              data-testid='task-manage-cluster-filter'
              value={clusterId}
              onValueChange={(value) => {
                setClusterId(value);
                setPage(1);
              }}
              options={[
                {value: 'all', label: t('taskManageAllClusters')},
                {value: '0', label: t('unassignedCluster')},
                ...clusters.map((cluster) => ({
                  value: String(cluster.id),
                  label: cluster.name,
                })),
              ]}
            />
          </div>
          <div className='w-40'>
            <Select
              aria-label={t('taskManageScheduleFilter')}
              data-testid='task-manage-schedule-filter'
              value={scheduleFilter}
              onValueChange={(value) => {
                setScheduleFilter(value as SyncTaskScheduleFilter);
                setPage(1);
              }}
              options={[
                {value: 'all', label: t('taskManageSchedule_all')},
                {value: 'builtin_on', label: t('taskManageSchedule_builtin_on')},
                {
                  value: 'builtin_off',
                  label: t('taskManageSchedule_builtin_off'),
                },
                {value: 'dolphin', label: t('taskManageSchedule_dolphin')},
                {value: 'none', label: t('taskManageSchedule_none')},
              ]}
            />
          </div>
          <form
            className='studio-search-field w-48'
            onSubmit={(event) => {
              event.preventDefault();
              setAppliedKeyword(keyword.trim());
              setPage(1);
            }}
          >
            <SearchField
              label={t('taskManageSearchPlaceholder')}
              clearLabel={common('searchClear')}
              value={keyword}
              onValueChange={(value) => {
                setKeyword(value);
                if (!value.trim()) {
                  setAppliedKeyword('');
                  setPage(1);
                }
              }}
              onCompositionStart={() => setComposing(true)}
              onCompositionEnd={() => setComposing(false)}
              placeholder={t('taskManageSearchPlaceholder')}
              className='text-xs'
              data-testid='task-manage-search'
            />
          </form>
          {hasActiveFilters ? (
            <Button
              type='button'
              size='sm'
              variant='ghost'
              onClick={clearFilters}
              data-testid='task-manage-clear-filters'
            >
              {t('clearFilters')}
            </Button>
          ) : null}
        </div>
      </div>

      <TableCard
        loading={loading}
        hasData={items.length > 0}
        skeletonColumns={7}
        skeletonRows={8}
        error={error}
        onRetry={() => setReloadTick((v) => v + 1)}
        empty={
          hasActiveFilters ? (
            <EmptyState
              title={t('taskManageEmptyFilteredTitle')}
              description={t('taskManageEmptyFilteredDesc')}
              action={
                <Button size='sm' variant='secondary' onClick={clearFilters}>
                  {t('clearFilters')}
                </Button>
              }
            />
          ) : (
            <EmptyState
              title={t('taskManageEmptyTitle')}
              description={t('taskManageEmptyDesc')}
              action={
                <div className='flex flex-wrap items-center justify-center gap-2'>
                  <Button size='sm' variant='primary' onClick={onCreateTask}>
                    {t('newFile')}
                  </Button>
                  <Button size='sm' variant='secondary' onClick={onImportBundle}>
                    {t('bundleImport')}
                  </Button>
                </div>
              }
            />
          )
        }
        pagination={
          total > 0
            ? {
                currentPage: page,
                totalPages,
                pageSize,
                totalItems: total,
                onPageChange: setPage,
                onPageSizeChange: handlePageSizeChange,
                pageSizeOptions: [...JOB_PAGE_SIZE_OPTIONS],
              }
            : undefined
        }
      >
        <div className='min-h-0 flex-1 overflow-auto [&>[data-slot=table-container]]:overflow-visible'>
          <Table className='min-w-[920px] table-fixed'>
            <TableHeader className='sticky top-0 z-10 bg-muted/40 backdrop-blur-xs'>
              <TableRow className='border-b-[0.5px] border-border/80'>
                <TableHead className='w-10 px-3'>
                  <Checkbox
                    checked={
                      selection.pageAllSelected
                        ? true
                        : selection.pageSomeSelected
                          ? 'indeterminate'
                          : false
                    }
                    aria-label={t('bundleSelectAll')}
                    containerClassName='w-auto'
                    onCheckedChange={(checked) =>
                      selection.togglePage(checked === true)
                    }
                  />
                </TableHead>
                <TableHead className='w-[26%]'>
                  {t('taskManageColTask')}
                </TableHead>
                <TableHead className='w-[17%]'>
                  {t('taskManageColCluster')}
                </TableHead>
                <TableHead className='w-[13%]'>
                  {t('taskManageColPublish')}
                </TableHead>
                <TableHead className='w-[20%]'>
                  {t('taskManageColSchedule')}
                </TableHead>
                <TableHead className='w-[10%]'>
                  {t('taskManageColOwner')}
                </TableHead>
                <TableHead className='w-[14%]'>
                  {t('taskManageColLastRun')}
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {items.map((task) => {
                const selected = selection.ids.has(task.id);
                const bucket = publishBucketOf(task);
                return (
                  <TableRow
                    key={task.id}
                    data-testid={`task-manage-row-${task.id}`}
                    className={cn(
                      'border-b-[0.5px] border-border/70 transition-colors',
                      selected && 'bg-primary/5',
                    )}
                  >
                    <TableCell className='px-3'>
                      <Checkbox
                        checked={selected}
                        aria-label={task.name}
                        containerClassName='w-auto'
                        onCheckedChange={(checked) =>
                          selection.toggle(task.id, checked === true)
                        }
                      />
                    </TableCell>
                    <TableCell className='overflow-hidden'>
                      <div className='flex min-w-0 flex-col gap-0.5'>
                        <button
                          type='button'
                          onClick={() => onOpenTask(task.id)}
                          className='w-fit max-w-full text-left font-mono text-xs font-semibold text-foreground hover:underline'
                          data-testid={`task-manage-open-${task.id}`}
                        >
                          <TruncatedText
                            text={task.name}
                            mono
                            className='max-w-full'
                          />
                        </button>
                        <div className='flex min-w-0 items-center gap-1.5 text-[11px] text-muted-foreground'>
                          <TruncatedText
                            text={
                              task.folder_path ? `${task.folder_path}/` : '/'
                            }
                            mono
                            mode='path'
                            className='min-w-0 flex-1'
                          />
                          <span className='shrink-0 rounded-full border border-border/80 bg-muted/40 px-1.5 py-0 text-[10px] leading-4'>
                            {task.mode === 'streaming'
                              ? t('modeStreamingShort')
                              : t('modeBatchShort')}
                          </span>
                        </div>
                      </div>
                    </TableCell>
                    <TableCell className='overflow-hidden'>
                      {task.cluster_id > 0 ? (
                        <div className='flex min-w-0 items-center gap-1.5'>
                          <EnvironmentBadge
                            environment={task.cluster_environment}
                            className='shrink-0'
                          />
                          <TruncatedText
                            text={task.cluster_name || `#${task.cluster_id}`}
                            className='min-w-0 flex-1 text-xs'
                          />
                        </div>
                      ) : (
                        <span className='text-xs text-muted-foreground'>
                          {t('unassignedCluster')}
                        </span>
                      )}
                    </TableCell>
                    <TableCell className='overflow-hidden'>
                      <span
                        className={cn(
                          'inline-flex items-center gap-1.5 rounded-full px-2 py-0.5 text-[11px] font-medium',
                          bucket === 'published'
                            ? 'bg-emerald-500/12 text-emerald-700 dark:text-emerald-300'
                            : bucket === 'dirty'
                              ? 'bg-amber-500/12 text-amber-700 dark:text-amber-300'
                              : 'bg-muted text-muted-foreground',
                        )}
                      >
                        <span
                          className={cn(
                            'size-1.5 rounded-full',
                            bucket === 'published'
                              ? 'bg-emerald-500'
                              : bucket === 'dirty'
                                ? 'bg-amber-500'
                                : 'bg-muted-foreground/60',
                          )}
                        />
                        <span>{t(`taskManagePublish_${bucket}`)}</span>
                      </span>
                    </TableCell>
                    <TableCell className='overflow-hidden'>
                      {task.dolphin_bound ? (
                        <div className='flex min-w-0 flex-col gap-0.5'>
                          <span className='inline-flex w-fit items-center rounded-full bg-violet-500/12 px-2 py-0.5 text-[11px] font-medium text-violet-700 dark:text-violet-300'>
                            {t('taskManageScheduleDolphin')}
                          </span>
                          {task.dolphin_workflow_name ? (
                            <TruncatedText
                              text={task.dolphin_workflow_name}
                              mono
                              className='text-[11px] text-muted-foreground'
                            />
                          ) : null}
                        </div>
                      ) : task.schedule_cron_expr ? (
                        <div className='flex min-w-0 flex-col gap-0.5'>
                          <span
                            className={cn(
                              'inline-flex w-fit items-center gap-1 rounded-full px-2 py-0.5 text-[11px] font-medium',
                              task.schedule_enabled
                                ? 'bg-emerald-500/12 text-emerald-700 dark:text-emerald-300'
                                : 'bg-muted text-muted-foreground',
                            )}
                          >
                            <span
                              className={cn(
                                'size-1.5 rounded-full',
                                task.schedule_enabled
                                  ? 'bg-emerald-500'
                                  : 'bg-muted-foreground/60',
                              )}
                            />
                            {t(
                              task.schedule_enabled
                                ? 'taskManageScheduleBuiltinOn'
                                : 'taskManageScheduleBuiltinOff',
                            )}
                          </span>
                          <TruncatedText
                            text={
                              task.schedule_timezone
                                ? `${task.schedule_cron_expr} · ${task.schedule_timezone}`
                                : task.schedule_cron_expr
                            }
                            mono
                            className='text-[11px] text-muted-foreground'
                          />
                        </div>
                      ) : (
                        <span className='text-xs text-muted-foreground'>
                          {t('taskManageScheduleNone')}
                        </span>
                      )}
                    </TableCell>
                    <TableCell className='overflow-hidden'>
                      <TruncatedText
                        text={task.owner_name || (task.created_by ? `#${task.created_by}` : '—')}
                        className='text-xs text-muted-foreground'
                      />
                    </TableCell>
                    <TableCell className='overflow-hidden'>
                      {task.last_job_id ? (
                        onViewTaskRuns ? (
                          <button
                            type='button'
                            onClick={() => onViewTaskRuns(task)}
                            title={t('taskManageViewRunsTip')}
                            data-testid={`task-manage-last-run-${task.id}`}
                            className='flex min-w-0 max-w-full flex-col items-start gap-0.5 text-left tabular-nums transition-opacity hover:opacity-80'
                          >
                            <span
                              className={cn(
                                'inline-flex w-fit items-center rounded-full px-2 py-0.5 text-[11px] font-medium',
                                jobStatusTone(task.last_job_status),
                              )}
                            >
                              {task.last_job_status
                                ? t(`taskManageJobStatus_${task.last_job_status}`)
                                : '—'}
                            </span>
                            {task.last_job_started_at ? (
                              <span className='max-w-full truncate text-[11px] text-muted-foreground underline-offset-2 hover:underline'>
                                {formatTimeTz(task.last_job_started_at)}
                              </span>
                            ) : null}
                          </button>
                        ) : (
                          <div className='flex min-w-0 flex-col gap-0.5 tabular-nums'>
                            <span
                              className={cn(
                                'inline-flex w-fit items-center rounded-full px-2 py-0.5 text-[11px] font-medium',
                                jobStatusTone(task.last_job_status),
                              )}
                            >
                              {task.last_job_status
                                ? t(`taskManageJobStatus_${task.last_job_status}`)
                                : '—'}
                            </span>
                            {task.last_job_started_at ? (
                              <span className='truncate text-[11px] text-muted-foreground'>
                                {formatTimeTz(task.last_job_started_at)}
                              </span>
                            ) : null}
                          </div>
                        )
                      ) : (
                        <span className='text-xs text-muted-foreground'>
                          {t('taskManageNeverRan')}
                        </span>
                      )}
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        </div>
      </TableCard>

      <BatchBar
        placement='viewport'
        selectedCount={selection.ids.size}
        selectedText={t('taskManageSelectedCount', {count: selection.ids.size})}
        clearLabel={t('bundleClearSelection')}
        busy={Boolean(batchModal?.executing)}
        testId='task-manage-batch-bar'
        result={
          lastBatchResult ? (
            <span className='text-xs tabular-nums'>
              {t('taskManageBatchResult', {
                ok: lastBatchResult.succeeded_count,
                skipped: lastBatchResult.skipped_count,
                failed: lastBatchResult.failed_count,
              })}
            </span>
          ) : null
        }
        onClear={() => {
          selection.clear();
          setLastBatchResult(null);
        }}
      >
        <Button
          type='button'
          size='sm'
          variant='primary'
          data-testid='task-batch-start'
          onClick={() => openBatchAction('start')}
        >
          {t('taskManageActionStart')}
        </Button>
        <Button
          type='button'
          size='sm'
          variant='secondary'
          data-testid='task-batch-publish'
          onClick={() => openBatchAction('publish')}
        >
          {t('taskManageActionPublish')}
        </Button>
        <Button
          type='button'
          size='sm'
          variant='secondary'
          data-testid='task-batch-set-cluster'
          onClick={() => openBatchAction('set_cluster')}
        >
          {t('taskManageActionSetCluster')}
        </Button>
        <Button
          type='button'
          size='sm'
          variant='secondary'
          data-testid='task-batch-enable-schedule'
          onClick={() => openBatchAction('enable_schedule')}
        >
          {t('taskManageActionEnableSchedule')}
        </Button>
        <Button
          type='button'
          size='sm'
          variant='secondary'
          data-testid='task-batch-disable-schedule'
          onClick={() => openBatchAction('disable_schedule')}
        >
          {t('taskManageActionDisableSchedule')}
        </Button>
        <Button
          type='button'
          size='sm'
          variant='secondary'
          data-testid='task-batch-export'
          onClick={() => onExportTasks(Array.from(selection.ids))}
        >
          {t('bundleExport')}
        </Button>
        <Button
          type='button'
          size='sm'
          variant='secondary'
          data-testid='task-batch-move'
          onClick={() => openBatchAction('move')}
        >
          {t('taskManageActionMove')}
        </Button>
        <Button
          type='button'
          size='sm'
          variant='danger'
          data-testid='task-batch-delete'
          onClick={() => openBatchAction('delete')}
        >
          {t('delete')}
        </Button>
      </BatchBar>

      {batchModal ? (
        <Dialog
          open
          onOpenChange={(open) => {
            if (!open && !batchModal.executing) {
              setBatchModal(null);
            }
          }}
        >
          <DialogContent
            className='arc-compact w-[min(calc(100vw-2rem),480px)]!'
            bodyClassName='flex flex-col gap-3 p-0!'
            aria-describedby={undefined}
            title={t(`taskManageDialogTitle_${batchModal.action}`)}
          >
            <div className='space-y-3 px-5 py-4 text-sm'>
              {batchModal.action === 'set_cluster' ? (
                <Select
                  label={t('taskManageTargetCluster')}
                  placeholder={t('taskManageSelectClusterPlaceholder')}
                  value={batchModal.targetClusterId}
                  disabled={batchModal.executing}
                  onValueChange={(value) => {
                    setBatchModal((prev) =>
                      prev ? {...prev, targetClusterId: value} : null,
                    );
                    void runBatchPreview(
                      'set_cluster',
                      batchModal.taskIds,
                      value,
                      batchModal.targetFolderId,
                    );
                  }}
                  options={clusters.map((cluster) => ({
                    value: String(cluster.id),
                    label: `${cluster.name} · ${t(environmentLabelKey(cluster.environment))}`,
                  }))}
                />
              ) : null}

              {batchModal.action === 'move' ? (
                <Select
                  label={t('taskManageTargetFolder')}
                  placeholder={t('taskManageSelectFolderPlaceholder')}
                  value={batchModal.targetFolderId}
                  disabled={batchModal.executing}
                  onValueChange={(value) => {
                    setBatchModal((prev) =>
                      prev ? {...prev, targetFolderId: value} : null,
                    );
                    void runBatchPreview(
                      'move',
                      batchModal.taskIds,
                      batchModal.targetClusterId,
                      value,
                    );
                  }}
                  options={folderOptions.map((option) => ({
                    value: String(option.id),
                    label: `${option.label}/`,
                  }))}
                />
              ) : null}

              {batchModal.previewLoading ? (
                <div className='flex items-center gap-2 py-2 text-xs text-muted-foreground'>
                  <Loader2 className='size-3.5 animate-spin' />
                  <span>{t('loading')}</span>
                </div>
              ) : null}

              {batchModal.previewError ? (
                <p role='alert' className='text-xs text-destructive'>
                  {batchModal.previewError}
                </p>
              ) : null}

              {batchModal.preview ? (
                <div className='space-y-3 tabular-nums'>
                  <div className='flex flex-wrap items-center gap-2 text-xs'>
                    <span
                      data-testid='task-batch-eligible-count'
                      className='rounded-md border border-border/80 bg-muted/40 px-2.5 py-1 font-medium text-emerald-700 dark:text-emerald-300'
                    >
                      {t('taskManageEligibleCount', {
                        count: batchModal.preview.eligible_count,
                      })}
                    </span>
                    <span
                      data-testid='task-batch-skipped-count'
                      className='rounded-md border border-border/80 bg-muted/40 px-2.5 py-1 font-medium text-muted-foreground'
                    >
                      {t('taskManageSkippedCount', {
                        count: batchModal.preview.skipped_count,
                      })}
                    </span>
                  </div>

                  {skipReasonEntries.length > 0 ? (
                    <div className='space-y-1 border-t-[0.5px] border-border/80 pt-2.5 text-xs text-muted-foreground'>
                      <p className='font-medium text-foreground'>
                        {t('taskManageSkipReasonsTitle')}
                      </p>
                      {skipReasonEntries.map(([reason, count]) => {
                        const skipKey =
                          batchModal.action === 'start' &&
                          reason === 'unpublished_changes'
                            ? 'taskManageSkip_start_unpublished_changes'
                            : `taskManageSkip_${reason}`;
                        return <p key={reason}>· {t(skipKey, {count})}</p>;
                      })}
                    </div>
                  ) : null}

                  {batchModal.preview.drop_k8s_override_ids.length > 0 ? (
                    <p className='text-xs text-amber-600 dark:text-amber-400'>
                      {t('taskManageDropK8sHint', {
                        count: batchModal.preview.drop_k8s_override_ids.length,
                      })}
                    </p>
                  ) : null}

                  {batchModal.preview.published_version_start_ids.length > 0 ? (
                    <p
                      data-testid='task-batch-start-published-notice'
                      className='text-xs text-amber-600 dark:text-amber-400'
                    >
                      {t('taskManageStartPublishedNotice', {
                        count:
                          batchModal.preview.published_version_start_ids.length,
                      })}
                    </p>
                  ) : null}

                  {batchModal.preview.requires_prod_confirm &&
                  batchModal.preview.eligible_count > 0 ? (
                    <div
                      role='alert'
                      data-testid='task-batch-prod-confirm'
                      className='space-y-2 rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-2.5 text-xs text-destructive'
                    >
                      <div className='flex items-start gap-1.5 font-medium'>
                        <TriangleAlert className='mt-0.5 size-3.5 shrink-0' />
                        <span>
                          {t('taskManageProdWarning', {
                            clusters:
                              batchModal.preview.prod_cluster_names.join(', '),
                          })}
                        </span>
                      </div>
                      <Checkbox
                        checked={batchModal.prodConfirmed}
                        disabled={batchModal.executing}
                        onCheckedChange={(checked) =>
                          setBatchModal((prev) =>
                            prev
                              ? {...prev, prodConfirmed: checked === true}
                              : null,
                          )
                        }
                        label={t('taskManageProdConfirmCheck')}
                        containerClassName='w-auto text-foreground'
                      />
                    </div>
                  ) : null}
                </div>
              ) : null}
            </div>

            <div className='flex items-center justify-end gap-2 border-t-[0.5px] border-border/80 bg-muted/20 px-5 py-3'>
              <Button
                type='button'
                variant='secondary'
                disabled={batchModal.executing}
                onClick={() => setBatchModal(null)}
              >
                {t('cancel')}
              </Button>
              <Button
                type='button'
                variant={batchModal.action === 'delete' ? 'danger' : 'primary'}
                data-testid='task-batch-confirm-submit'
                loading={batchModal.executing}
                disabled={
                  batchModal.executing ||
                  batchModal.previewLoading ||
                  !batchModal.preview ||
                  batchModal.preview.eligible_count === 0 ||
                  (batchModal.preview.requires_prod_confirm &&
                    !batchModal.prodConfirmed)
                }
                onClick={() => void executeBatchModal()}
              >
                {t('taskManageConfirmExecute', {
                  count: batchModal.preview?.eligible_count ?? 0,
                })}
              </Button>
            </div>
          </DialogContent>
        </Dialog>
      ) : null}
    </div>
  );
}
