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

import {useEffect, useMemo} from 'react';
import {useFormatter, useTranslations} from 'next-intl';
import {EmptyState} from '@/components/arc/empty-state/empty-state';
import {TableLoadingBar} from '@/components/common/layout';
import {Pagination} from '@/components/ui/pagination';
import type {NotificationRecipientUser} from '@/lib/services/monitoring';
import type {
  SyncJobListSort,
  SyncJobSparklines,
  SyncJobSummary,
} from '@/lib/services/sync';
import {cn} from '@/lib/utils';
import {
  StudioSortableColumnHeader,
  StudioTable,
  StudioTableBody,
  StudioTableCell,
  StudioTableColumn,
  StudioTableContent,
  StudioTableEmptyRow,
  StudioTableFooter,
  StudioTableHeader,
  StudioTableRow,
  StudioTableScroll,
} from '../StudioDataTable';
import type {JobDetailTab} from '../job-detail/types';
import {JOB_COLUMNS} from './job-table-columns';
import type {
  JobActorContext,
  JobListQuery,
  JobRowAction,
  JobTableContext,
  JobTablePreset,
} from './types';
import type {UseJobListResult} from './use-job-list';

const SKELETON_ROWS = 8;

export interface JobTableProps {
  preset: JobTablePreset;
  data: Pick<
    UseJobListResult,
    'items' | 'total' | 'loading' | 'refreshing' | 'error' | 'updatedAt'
  >;
  query: JobListQuery;
  onQueryChange: (patch: Partial<JobListQuery>) => void;
  pageSize: number;
  sparklines?: SyncJobSparklines | null;
  clusterNames?: Map<number, string>;
  actor: JobActorContext | ((job: SyncJobSummary) => JobActorContext);
  initiatorUsers?: NotificationRecipientUser[];
  currentUserId?: number;
  currentUsername?: string;
  selection?: {ids: Set<number>; onChange: (ids: Set<number>) => void};
  bulkBar?: React.ReactNode;
  activeJobId?: number | null;
  onRowActivate: (job: SyncJobSummary) => void;
  onOpenDetail: (job: SyncJobSummary, tab?: JobDetailTab) => void;
  onAction: (action: JobRowAction, job: SyncJobSummary) => void;
  testIdPrefix: string;
  className?: string;
}

export function JobTable({
  preset,
  data,
  query,
  onQueryChange,
  pageSize,
  sparklines = null,
  clusterNames,
  actor,
  initiatorUsers = [],
  currentUserId,
  currentUsername,
  selection,
  bulkBar,
  activeJobId,
  onRowActivate,
  onOpenDetail,
  onAction,
  testIdPrefix,
  className,
}: JobTableProps) {
  const t = useTranslations('jobTable');
  const format = useFormatter();
  const items = data.items;

  const sort = query.sort === 'rate' ? 'write_rate' : query.sort;
  const toggleSort = (key: SyncJobListSort) => {
    const nextOrder = sort === key && query.order === 'desc' ? 'asc' : 'desc';
    onQueryChange({sort: key, order: nextOrder, page: 1});
  };

  const ctx = useMemo<JobTableContext>(
    () => ({
      preset,
      query,
      items,
      updatedAt: data.updatedAt,
      sparklines,
      clusterNames,
      actorOf: typeof actor === 'function' ? actor : () => actor,
      initiatorUsers,
      currentUserId,
      currentUsername,
      selection,
      t,
      format,
      onRowActivate,
      onOpenDetail,
      onAction,
      testIdPrefix,
    }),
    [
      preset,
      query,
      items,
      data.updatedAt,
      sparklines,
      clusterNames,
      actor,
      initiatorUsers,
      currentUserId,
      currentUsername,
      selection,
      t,
      format,
      onRowActivate,
      onOpenDetail,
      onAction,
      testIdPrefix,
    ],
  );

  const columns = useMemo(
    () =>
      JOB_COLUMNS.filter(
        (column) =>
          column.presets.includes(preset) &&
          (column.visibleWhen?.(items, ctx) ?? true),
      ),
    [preset, items, ctx],
  );
  const colSpan = Math.max(1, columns.length);
  const totalPages = Math.max(1, Math.ceil(data.total / pageSize));
  const pageOverflow =
    !data.loading && data.items.length === 0 && query.page > totalPages;
  useEffect(() => {
    if (pageOverflow) {
      onQueryChange({page: totalPages});
    }
  }, [pageOverflow, totalPages, onQueryChange]);

  return (
    <div
      className={cn(
        'relative flex flex-col overflow-hidden',
        preset === 'task'
          ? 'min-h-0 flex-1'
          : 'min-h-[480px] rounded-lg border border-border/70 bg-card/40 sm:min-h-[calc(100vh-420px)]',
        className,
      )}
    >
      <TableLoadingBar loading={data.refreshing} />
      <StudioTable
        label={t('columns.job')}
        busy={data.refreshing}
        className='flex-1'
      >
        <StudioTableScroll>
          <StudioTableContent minWidth={preset === 'task' ? 1000 : 1180}>
            <StudioTableHeader>
              {columns.map((column) => {
                const headerNode = column.header(ctx);
                const sortKeys =
                  column.sortKeys ?? (column.sortKey ? [column.sortKey] : []);
                const sortable = Boolean(
                  sortKeys.length > 0 && (column.sortableWhen?.(query) ?? true),
                );
                const activeSortKey = sortKeys.includes(sort)
                  ? sort
                  : sortKeys[0];
                const sortedHere = sortable && sortKeys.includes(sort);
                return (
                  <StudioTableColumn
                    key={column.id}
                    align={column.align}
                    allowsSorting={sortable}
                    sortDirection={sortedHere ? query.order : undefined}
                    title={
                      !sortable && sortKeys.length > 0
                        ? t('sortNeedsRunning')
                        : undefined
                    }
                    style={{
                      minWidth: column.minWidth ?? 0,
                      width: column.width,
                    }}
                  >
                    {sortable &&
                    (column.id === 'rates' || column.id === 'totals') ? (
                      <span className='inline-flex items-center gap-1 whitespace-nowrap'>
                        {sortKeys.map((key, index) => {
                          const label = t(`columns.${key}`);
                          return (
                            <span
                              key={key}
                              className='inline-flex items-center gap-1'
                            >
                              {index > 0 && <span aria-hidden='true'>/</span>}
                              <StudioSortableColumnHeader
                                label={label}
                                sortDirection={
                                  sort === key ? query.order : undefined
                                }
                                aria-label={t('sortColumn', {column: label})}
                                aria-pressed={sort === key}
                                onSort={() => toggleSort(key)}
                              />
                            </span>
                          );
                        })}
                      </span>
                    ) : sortable && typeof headerNode === 'string' ? (
                      <StudioSortableColumnHeader
                        label={headerNode}
                        sortDirection={sortedHere ? query.order : undefined}
                        aria-label={t('sortColumn', {column: headerNode})}
                        onSort={() => toggleSort(activeSortKey)}
                      />
                    ) : (
                      headerNode
                    )}
                  </StudioTableColumn>
                );
              })}
            </StudioTableHeader>
            <StudioTableBody dimmed={data.refreshing}>
              {data.loading ? (
                Array.from({length: SKELETON_ROWS}).map((_, index) => (
                  <StudioTableRow key={index}>
                    <StudioTableCell colSpan={colSpan}>
                      <div className='h-8 animate-pulse rounded bg-muted/40' />
                    </StudioTableCell>
                  </StudioTableRow>
                ))
              ) : data.error && items.length === 0 ? (
                <StudioTableEmptyRow colSpan={colSpan}>
                  <span className='text-destructive'>{t('loadError')}</span>
                </StudioTableEmptyRow>
              ) : items.length === 0 ? (
                <StudioTableEmptyRow colSpan={colSpan}>
                  <EmptyState title={t('empty')} description={t('emptyHint')} />
                </StudioTableEmptyRow>
              ) : (
                items.map((job) => (
                  <StudioTableRow
                    key={job.id}
                    selected={
                      selection
                        ? selection.ids.has(job.id)
                        : job.id === activeJobId
                    }
                    className='cursor-pointer'
                    onClick={() => onRowActivate(job)}
                    data-testid={`${testIdPrefix}-row-${job.id}`}
                  >
                    {columns.map((column) => (
                      <StudioTableCell key={column.id} align={column.align}>
                        {column.cell(job, ctx)}
                      </StudioTableCell>
                    ))}
                  </StudioTableRow>
                ))
              )}
            </StudioTableBody>
          </StudioTableContent>
        </StudioTableScroll>
        <StudioTableFooter className='mt-auto'>
          <span>{t('total', {count: data.total})}</span>
          {totalPages > 1 ? (
            <Pagination
              currentPage={query.page}
              totalPages={totalPages}
              pageSize={pageSize}
              totalItems={data.total}
              onPageChange={(page) => onQueryChange({page})}
              showPageSizeSelector={false}
              showTotalItems={false}
            />
          ) : null}
        </StudioTableFooter>
      </StudioTable>
      {bulkBar}
    </div>
  );
}
