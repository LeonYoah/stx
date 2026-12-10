/**
 * Licensed to the Apache Software Foundation (ASF) under one or more
 * contributor license agreements.  See the NOTICE file distributed with
 * this work for additional information regarding copyright ownership.
 * The ASF licenses this file to You under the Apache License, Version 2.0
 * (the "License"); you may not use this file except in compliance with
 * the License.  You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

'use client';

import {useEffect, useMemo, useState} from 'react';
import {
  ChevronRight,
  CircleAlert,
  CircleCheck,
  CircleDashed,
  CircleX,
  Loader2,
  LocateFixed,
  SearchX,
  TriangleAlert,
} from 'lucide-react';
import {useTranslations} from 'next-intl';
import {AnimatedRefreshCwIcon} from '@/components/icons/animated';
import {Button} from '@/components/arc/button/button';
import {EmptyState} from '@/components/arc/empty-state/empty-state';
import {SearchField} from '@/components/arc/search-field/search-field';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {Tooltip} from '@/components/arc/tooltip/tooltip';
import {
  SoftChip,
  TruncatedText,
  type ChipTone,
} from '@/components/common/layout';
import {cn} from '@/lib/utils';
import type {
  SyncValidateResult,
  SyncValidationCheck,
} from '@/lib/services/sync';
import {
  classifyCheckBucket,
  formatCheckDuration,
  groupChecksByTarget,
  hasSharedTargets,
  shouldDefaultGroupByTarget,
  sortChecksBySeverity,
  type CheckBucket,
  type CheckFilterStatus,
  type CheckViewMode,
  type IndexedValidationCheck,
} from './validation-result-utils';

export interface ValidationResultPanelProps {
  result: SyncValidateResult | null;
  retesting?: boolean;
  onRetest?: () => void;
  resolveEditorLine?: (check: SyncValidationCheck) => number | null;
  onLocateCheck?: (check: SyncValidationCheck, lineNumber: number) => void;
}

const STATUS_LABEL_KEYS: Record<string, string> = {
  pending: 'connectionTestStatusPending',
  running: 'connectionTestStatusRunning',
  success: 'connectionTestStatusSuccess',
  failed: 'connectionTestStatusFailed',
  incomplete: 'connectionTestStatusIncomplete',
  warning: 'connectionTestStatusIncomplete',
  cancelled: 'connectionTestStatusCancelled',
  skipped: 'connectionTestStatusSkipped',
};

const BUCKET_CHIP_TONE: Record<CheckBucket, ChipTone> = {
  success: 'emerald',
  failed: 'rose',
  warning: 'amber',
  other: 'muted',
};

function CheckStatusIcon({bucket}: {bucket: CheckBucket}) {
  switch (bucket) {
    case 'success':
      return (
        <CircleCheck
          className='size-3.5 shrink-0 text-emerald-600 dark:text-emerald-400'
          aria-hidden
        />
      );
    case 'failed':
      return (
        <CircleX
          className='size-3.5 shrink-0 text-rose-600 dark:text-rose-400'
          aria-hidden
        />
      );
    case 'warning':
      return (
        <CircleAlert
          className='size-3.5 shrink-0 text-amber-600 dark:text-amber-400'
          aria-hidden
        />
      );
    default:
      return (
        <CircleDashed
          className='size-3.5 shrink-0 text-muted-foreground'
          aria-hidden
        />
      );
  }
}

function getLocalizedCheckStatus(
  check: SyncValidationCheck,
  t: ReturnType<typeof useTranslations<'workbenchStudio'>>,
): string {
  const status = (check.status || '').toLowerCase();
  const key = STATUS_LABEL_KEYS[status];
  if (key && t.has(key)) {
    return t(key);
  }
  return check.status || t('connectionTestStatusPending');
}

function CheckDetailRow({
  item,
  expanded,
  onToggle,
  hideTargetInDetail,
  indented,
  onLocateCheck,
}: {
  item: IndexedValidationCheck;
  expanded: boolean;
  onToggle: () => void;
  hideTargetInDetail?: boolean;
  indented?: boolean;
  onLocateCheck?: (check: SyncValidationCheck, lineNumber: number) => void;
}) {
  const t = useTranslations('workbenchStudio');
  const {check, bucket, editorLine} = item;
  const primaryName = check.connector_type || check.node_id;
  const showNodeId = Boolean(check.node_id && check.node_id !== primaryName);
  const statusLabel = getLocalizedCheckStatus(check, t);
  const durationText = formatCheckDuration(check.duration_ms, (seconds) =>
    t('connectionTestDuration', {seconds}),
  );
  const tableTotal = check.table_total ?? 0;
  const tableVerified = check.table_verified ?? check.table_checked ?? 0;

  return (
    <div
      className={cn(
        'transition-colors',
        indented ? 'pl-9 pr-5' : 'px-5',
        bucket === 'failed' ? 'bg-rose-500/[0.03]' : undefined,
      )}
      data-testid={`validation-check-row-${item.index}`}
    >
      <div className='flex min-w-0 items-center gap-2 py-2.5'>
        <button
          type='button'
          className='flex min-w-0 flex-1 items-center gap-2 text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring rounded-sm'
          aria-expanded={expanded}
          onClick={onToggle}
        >
          <ChevronRight
            className={cn(
              'size-3.5 shrink-0 text-muted-foreground transition-transform duration-150',
              expanded ? 'rotate-90' : undefined,
            )}
            aria-hidden
          />
          <CheckStatusIcon bucket={bucket} />
          <div className='flex min-w-0 flex-1 items-baseline gap-2'>
            <TruncatedText
              text={primaryName}
              className='text-sm font-medium text-foreground'
            />
            {showNodeId ? (
              <span className='hidden shrink-0 font-mono text-xs text-muted-foreground sm:inline'>
                {check.node_id}
              </span>
            ) : null}
          </div>
        </button>

        <div className='flex shrink-0 items-center gap-2 tabular-nums'>
          {tableTotal > 0 ? (
            <span className='hidden whitespace-nowrap text-xs text-muted-foreground sm:inline'>
              {t('connectionTestTables', {
                checked: Math.min(tableVerified, tableTotal),
                total: tableTotal,
              })}
            </span>
          ) : null}
          {durationText ? (
            <span className='whitespace-nowrap text-xs text-muted-foreground'>
              {durationText}
            </span>
          ) : null}
          <SoftChip tone={BUCKET_CHIP_TONE[bucket]} className='whitespace-nowrap'>
            {statusLabel}
          </SoftChip>
          {editorLine !== null && onLocateCheck ? (
            <Tooltip content={t('locateInEditorLine', {line: editorLine})}>
              <Button
                type='button'
                variant='ghost'
                size='sm'
                iconOnly
                aria-label={t('locateInEditorLine', {line: editorLine})}
                data-testid={`validation-locate-${item.index}`}
                onClick={(event) => {
                  event.stopPropagation();
                  onLocateCheck(check, editorLine);
                }}
              >
                <LocateFixed className='size-3.5' aria-hidden />
              </Button>
            </Tooltip>
          ) : null}
        </div>
      </div>

      {expanded ? (
        <div className='mb-3 ml-6 space-y-2 text-xs'>
          {check.target && !hideTargetInDetail ? (
            <div className='rounded-md bg-muted/40 px-2.5 py-1.5'>
              <TruncatedText
                text={check.target}
                mono
                copyable
                className='text-[11px] text-foreground'
              />
            </div>
          ) : null}
          {check.message ? (
            <div
              className={cn(
                'whitespace-pre-wrap leading-relaxed [overflow-wrap:anywhere]',
                bucket === 'failed'
                  ? 'rounded-md bg-rose-500/8 px-2.5 py-2 font-mono text-rose-600 dark:text-rose-400'
                  : bucket === 'warning'
                    ? 'rounded-md bg-amber-500/8 px-2.5 py-2 text-amber-700 dark:text-amber-300'
                    : 'text-muted-foreground',
              )}
            >
              {check.message}
            </div>
          ) : null}
          <div className='flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px] tabular-nums text-muted-foreground'>
            {showNodeId ? (
              <span className='font-mono sm:hidden'>{check.node_id}</span>
            ) : null}
            {check.probe_method ? (
              <span className='font-mono'>
                {t('connectionCheckProbeMethod', {method: check.probe_method})}
              </span>
            ) : null}
            {tableTotal > 0 ? (
              <span className='sm:hidden'>
                {t('connectionTestTables', {
                  checked: Math.min(tableVerified, tableTotal),
                  total: tableTotal,
                })}
              </span>
            ) : null}
            {editorLine !== null ? (
              <span>{t('connectionCheckLineRef', {line: editorLine})}</span>
            ) : null}
          </div>
        </div>
      ) : null}
    </div>
  );
}

export function ValidationResultPanel({
  result,
  retesting = false,
  onRetest,
  resolveEditorLine,
  onLocateCheck,
}: ValidationResultPanelProps) {
  const t = useTranslations('workbenchStudio');
  const [statusFilter, setStatusFilter] = useState<CheckFilterStatus>('all');
  const [searchQuery, setSearchQuery] = useState('');
  const [viewMode, setViewMode] = useState<CheckViewMode>('flat');
  const [expandedRows, setExpandedRows] = useState<Record<number, boolean>>({});
  const [expandedGroups, setExpandedGroups] = useState<Record<string, boolean>>(
    {},
  );

  const errors = useMemo(() => result?.errors ?? [], [result]);
  const warnings = useMemo(() => result?.warnings ?? [], [result]);
  const checks = useMemo(() => result?.checks ?? [], [result]);

  const indexedChecks = useMemo<IndexedValidationCheck[]>(() => {
    return checks.map((check, index) => ({
      check,
      index,
      bucket: classifyCheckBucket(check),
      editorLine: resolveEditorLine ? resolveEditorLine(check) : null,
    }));
  }, [checks, resolveEditorLine]);

  const counts = useMemo(() => {
    let failed = 0;
    let warning = 0;
    let success = 0;
    let other = 0;
    let totalDurationMs = 0;
    for (const item of indexedChecks) {
      if (item.bucket === 'failed') {
        failed += 1;
      } else if (item.bucket === 'warning') {
        warning += 1;
      } else if (item.bucket === 'success') {
        success += 1;
      } else {
        other += 1;
      }
      if (
        typeof item.check.duration_ms === 'number' &&
        item.check.duration_ms > 0
      ) {
        totalDurationMs += item.check.duration_ms;
      }
    }
    const distinctBuckets = [failed, warning, success, other].filter(
      (count) => count > 0,
    ).length;
    return {
      total: indexedChecks.length,
      failed,
      warning,
      success,
      other,
      distinctBuckets,
      totalDurationMs,
    };
  }, [indexedChecks]);

  const canGroup = useMemo(() => hasSharedTargets(checks), [checks]);

  useEffect(() => {
    setStatusFilter('all');
    setSearchQuery('');
    const defaultGrouped = shouldDefaultGroupByTarget(checks);
    setViewMode(defaultGrouped ? 'grouped' : 'flat');

    const initialRows: Record<number, boolean> = {};
    for (const item of indexedChecks) {
      if (item.bucket === 'failed' || item.bucket === 'warning') {
        initialRows[item.index] = true;
      }
    }
    setExpandedRows(initialRows);

    const initialGroups: Record<string, boolean> = {};
    if (defaultGrouped) {
      const grouped = groupChecksByTarget(indexedChecks);
      for (const group of grouped) {
        if (
          group.hasIssues ||
          (grouped.length === 1 && group.items.length <= 12)
        ) {
          initialGroups[group.key] = true;
        }
      }
    }
    setExpandedGroups(initialGroups);
  }, [result, checks, indexedChecks]);

  const filteredChecks = useMemo(() => {
    const keyword = searchQuery.trim().toLowerCase();
    const matched = indexedChecks.filter((item) => {
      if (statusFilter !== 'all' && item.bucket !== statusFilter) {
        return false;
      }
      if (!keyword) {
        return true;
      }
      const haystack = [
        item.check.connector_type,
        item.check.node_id,
        item.check.target,
        item.check.message,
        item.check.probe_method,
      ]
        .filter(Boolean)
        .join(' ')
        .toLowerCase();
      return haystack.includes(keyword);
    });
    return sortChecksBySeverity(matched);
  }, [indexedChecks, searchQuery, statusFilter]);

  const effectiveViewMode: CheckViewMode =
    canGroup && !searchQuery.trim() ? viewMode : 'flat';

  const groupedChecks = useMemo(() => {
    if (effectiveViewMode !== 'grouped') {
      return [];
    }
    return groupChecksByTarget(filteredChecks);
  }, [effectiveViewMode, filteredChecks]);

  if (!result) {
    return (
      <div className='flex flex-1 items-center justify-center px-5 py-12'>
        <EmptyState
          icon={<CircleDashed className='size-5' />}
          title={t('noValidationResults')}
          description={t('noValidationResultsHint')}
        />
      </div>
    );
  }

  const cleanSummary = (result.summary || '').replace(/^sync:\s*/, '').trim();
  const failedChecks = indexedChecks.filter((item) => item.bucket === 'failed');
  const filteredErrors = errors.filter((item) => {
    const cleanItem = item.replace(/^sync:\s*/, '').trim();
    if (!cleanItem || cleanItem === cleanSummary) {
      return false;
    }
    return !failedChecks.some(({check}) => {
      const connector = (check.connector_type || '').trim();
      const message = (check.message || '').trim();
      if (!connector || !cleanItem.includes(connector)) {
        return false;
      }
      return !message || cleanItem.includes(message);
    });
  });
  const displayErrors =
    filteredErrors.length > 0
      ? filteredErrors
      : failedChecks.length > 0
        ? []
        : errors;
  const showSummaryText =
    Boolean(cleanSummary) &&
    ((checks.length === 0 && displayErrors.length === 0) ||
      (!result.valid && displayErrors.length === 0 && counts.failed === 0));

  const hasIssues = !result.valid || counts.failed > 0 || errors.length > 0;
  const hasWarnings = counts.warning > 0 || warnings.length > 0;
  const verdictTone: ChipTone = hasIssues
    ? 'rose'
    : hasWarnings
      ? 'amber'
      : 'emerald';
  const verdictLabel = hasIssues
    ? t('notPassed')
    : hasWarnings
      ? t('passedWithWarnings')
      : t('passed');
  const totalDurationText = formatCheckDuration(
    counts.totalDurationMs,
    (seconds) => t('connectionTestDuration', {seconds}),
  );

  const showStatusFilter = counts.distinctBuckets >= 2;
  const showSearch = checks.length >= 4 || showStatusFilter;
  const showToolbar = checks.length > 0 && (showStatusFilter || showSearch || canGroup);

  const statusOptions = [
    {
      value: 'all',
      label: `${t('connectionFilterAll')} ${counts.total}`,
    },
    ...(counts.failed > 0
      ? [
          {
            value: 'failed',
            label: `${t('connectionTestStatusFailed')} ${counts.failed}`,
          },
        ]
      : []),
    ...(counts.warning > 0
      ? [
          {
            value: 'warning',
            label: `${t('warnings')} ${counts.warning}`,
          },
        ]
      : []),
    ...(counts.success > 0
      ? [
          {
            value: 'success',
            label: `${t('connectionTestStatusSuccess')} ${counts.success}`,
          },
        ]
      : []),
    ...(counts.other > 0
      ? [
          {
            value: 'other',
            label: `${t('connectionTestStatusSkipped')} ${counts.other}`,
          },
        ]
      : []),
  ];

  const hasActiveFilters = statusFilter !== 'all' || searchQuery.trim() !== '';

  const toggleRow = (index: number) => {
    setExpandedRows((prev) => ({...prev, [index]: !prev[index]}));
  };

  const toggleGroup = (key: string) => {
    setExpandedGroups((prev) => ({...prev, [key]: !prev[key]}));
  };

  const clearFilters = () => {
    setStatusFilter('all');
    setSearchQuery('');
  };

  return (
    <div
      className='flex min-h-0 flex-1 flex-col overflow-hidden'
      data-testid='validation-result-panel'
    >
      {retesting ? (
        <div
          className='h-0.5 w-full shrink-0 animate-pulse bg-primary/80'
          role='progressbar'
          aria-label={t('testingConnections')}
        />
      ) : null}

      <div className='shrink-0 border-b-[0.5px] border-border/80 px-5 py-3.5'>
        <div className='flex flex-wrap items-center justify-between gap-2'>
          <div className='flex min-w-0 flex-wrap items-center gap-2'>
            {hasIssues ? (
              <CircleAlert
                className='size-4 shrink-0 text-rose-600 dark:text-rose-400'
                aria-hidden
              />
            ) : hasWarnings ? (
              <TriangleAlert
                className='size-4 shrink-0 text-amber-600 dark:text-amber-400'
                aria-hidden
              />
            ) : (
              <CircleCheck
                className='size-4 shrink-0 text-emerald-600 dark:text-emerald-400'
                aria-hidden
              />
            )}
            <SoftChip tone={verdictTone} className='whitespace-nowrap'>
              {verdictLabel}
            </SoftChip>
            {checks.length > 0 ? (
              <div className='flex flex-wrap items-center gap-x-2 gap-y-0.5 text-xs tabular-nums text-muted-foreground'>
                <span>
                  {counts.success > 0
                    ? t('connectionChecksSummary', {
                        passed: counts.success,
                        total: counts.total,
                      })
                    : t('connectionChecksTotalCount', {total: counts.total})}
                </span>
                {counts.failed > 0 ? (
                  <span className='font-medium text-rose-600 dark:text-rose-400'>
                    {t('connectionChecksFailedCount', {count: counts.failed})}
                  </span>
                ) : null}
                {counts.warning > 0 ? (
                  <span className='font-medium text-amber-600 dark:text-amber-400'>
                    {t('connectionChecksWarningCount', {count: counts.warning})}
                  </span>
                ) : null}
                {counts.other > 0 ? (
                  <span>
                    {t('connectionChecksSkippedCount', {count: counts.other})}
                  </span>
                ) : null}
                {totalDurationText ? <span>· {totalDurationText}</span> : null}
              </div>
            ) : null}
          </div>
          {onRetest ? (
            <Button
              type='button'
              variant='secondary'
              size='sm'
              disabled={retesting}
              onClick={onRetest}
              data-testid='validation-retest-btn'
            >
              {retesting ? (
                <Loader2 className='size-3.5 animate-spin' aria-hidden />
              ) : (
                <AnimatedRefreshCwIcon className='size-3.5' aria-hidden />
              )}
              {retesting ? t('retestingConnections') : t('retestConnections')}
            </Button>
          ) : null}
        </div>

        {showSummaryText ? (
          <p className='mt-2 text-xs leading-relaxed text-muted-foreground [overflow-wrap:anywhere]'>
            {cleanSummary}
          </p>
        ) : null}
      </div>

      {showToolbar ? (
        <div className='flex shrink-0 flex-wrap items-center gap-2 border-b-[0.5px] border-border/80 px-5 py-2.5'>
          {showStatusFilter ? (
            <div className='max-w-full overflow-x-auto'>
              <SegmentedControl
                label={t('connectionChecks')}
                value={statusFilter}
                onValueChange={(value) =>
                  setStatusFilter(value as CheckFilterStatus)
                }
                options={statusOptions}
              />
            </div>
          ) : null}
          {showSearch ? (
            <div className='min-w-[136px] flex-1 [&_label]:sr-only'>
              <SearchField
                label={t('connectionSearchPlaceholder')}
                value={searchQuery}
                onValueChange={setSearchQuery}
                placeholder={t('connectionSearchPlaceholder')}
                clearLabel={t('clearSearch')}
              />
            </div>
          ) : null}
          {canGroup ? (
            <SegmentedControl
              label={t('connectionViewModeLabel')}
              value={viewMode}
              onValueChange={(value) => setViewMode(value as CheckViewMode)}
              options={[
                {value: 'grouped', label: t('connectionViewByTarget')},
                {value: 'flat', label: t('connectionViewByNode')},
              ]}
            />
          ) : null}
        </div>
      ) : null}

      <div className='min-h-0 flex-1 overflow-y-auto'>
        {displayErrors.length > 0 ? (
          <section className='border-b-[0.5px] border-border/80 px-5 py-3.5'>
            <div className='mb-2 flex items-center justify-between gap-2'>
              <div className='flex items-center gap-1.5 text-xs font-medium text-rose-600 dark:text-rose-400'>
                <CircleAlert className='size-3.5 shrink-0' aria-hidden />
                <span>{t('errors')}</span>
              </div>
              <span className='text-xs tabular-nums text-muted-foreground'>
                {displayErrors.length}
              </span>
            </div>
            <div className='space-y-2'>
              {displayErrors.map((item, index) => (
                <div
                  key={`${item}-${index}`}
                  className='rounded-md bg-rose-500/8 px-3 py-2 font-mono text-xs leading-relaxed text-rose-600 [overflow-wrap:anywhere] dark:text-rose-400'
                >
                  {item.replace(/^sync:\s*/, '')}
                </div>
              ))}
            </div>
          </section>
        ) : null}

        {warnings.length > 0 ? (
          <section className='border-b-[0.5px] border-border/80 px-5 py-3.5'>
            <div className='mb-2 flex items-center justify-between gap-2'>
              <div className='flex items-center gap-1.5 text-xs font-medium text-amber-600 dark:text-amber-400'>
                <TriangleAlert className='size-3.5 shrink-0' aria-hidden />
                <span>{t('warnings')}</span>
              </div>
              <span className='text-xs tabular-nums text-muted-foreground'>
                {warnings.length}
              </span>
            </div>
            <div className='space-y-2'>
              {warnings.map((item, index) => (
                <div
                  key={`${item}-${index}`}
                  className='rounded-md bg-amber-500/8 px-3 py-2 text-xs leading-relaxed text-amber-700 [overflow-wrap:anywhere] dark:text-amber-300'
                >
                  {item}
                </div>
              ))}
            </div>
          </section>
        ) : null}

        {checks.length > 0 ? (
          filteredChecks.length === 0 ? (
            <div className='px-5 py-10' aria-live='polite'>
              <EmptyState
                icon={<SearchX className='size-5' />}
                title={t('connectionChecksNoMatchTitle')}
                description={t('connectionChecksNoMatchDesc')}
                action={
                  hasActiveFilters ? (
                    <Button
                      type='button'
                      variant='secondary'
                      size='sm'
                      onClick={clearFilters}
                    >
                      {t('clearFilter')}
                    </Button>
                  ) : undefined
                }
              />
            </div>
          ) : effectiveViewMode === 'grouped' ? (
            <div
              className='divide-y divide-border/70'
              data-testid='validation-grouped-list'
            >
              {groupedChecks.map((group) => {
                const isGroupExpanded = Boolean(expandedGroups[group.key]);
                const groupBucket: CheckBucket =
                  group.failedCount > 0
                    ? 'failed'
                    : group.warningCount > 0
                      ? 'warning'
                      : group.successCount === group.items.length
                        ? 'success'
                        : 'other';
                const groupDurationText = formatCheckDuration(
                  group.totalDurationMs,
                  (seconds) => t('connectionTestDuration', {seconds}),
                );
                const groupSummaryLabel =
                  group.failedCount > 0
                    ? t('connectionGroupFailedSummary', {
                        failed: group.failedCount,
                        total: group.items.length,
                      })
                    : group.warningCount > 0
                      ? t('connectionGroupWarningSummary', {
                          warning: group.warningCount,
                          total: group.items.length,
                        })
                      : group.successCount === 0
                        ? t('connectionGroupSkippedSummary', {
                            total: group.items.length,
                          })
                        : t('connectionGroupPassedSummary', {
                            passed: group.successCount,
                            total: group.items.length,
                          });
                return (
                  <div
                    key={group.key}
                    data-testid={`validation-target-group-${group.key}`}
                  >
                    <div className='flex min-w-0 items-center gap-2 px-5 py-3 transition-colors hover:bg-muted/25'>
                      <button
                        type='button'
                        className='flex shrink-0 items-center gap-2 rounded-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring'
                        aria-expanded={isGroupExpanded}
                        aria-label={group.target || t('connectionCheckNoTarget')}
                        onClick={() => toggleGroup(group.key)}
                      >
                        <ChevronRight
                          className={cn(
                            'size-3.5 shrink-0 text-muted-foreground transition-transform duration-150',
                            isGroupExpanded ? 'rotate-90' : undefined,
                          )}
                          aria-hidden
                        />
                        <CheckStatusIcon bucket={groupBucket} />
                      </button>
                      <div
                        className='min-w-0 flex-1 cursor-pointer'
                        onClick={() => toggleGroup(group.key)}
                      >
                        <TruncatedText
                          text={group.target || t('connectionCheckNoTarget')}
                          mono={Boolean(group.target)}
                          copyable={Boolean(group.target)}
                          className='text-xs font-medium text-foreground'
                        />
                      </div>
                      <div className='flex shrink-0 items-center gap-2 tabular-nums'>
                        {groupDurationText ? (
                          <span className='whitespace-nowrap text-xs text-muted-foreground'>
                            {groupDurationText}
                          </span>
                        ) : null}
                        <SoftChip
                          tone={BUCKET_CHIP_TONE[groupBucket]}
                          className='whitespace-nowrap'
                        >
                          {groupSummaryLabel}
                        </SoftChip>
                      </div>
                    </div>
                    {isGroupExpanded ? (
                      <div className='divide-y divide-border/50 border-t-[0.5px] border-border/60 bg-muted/10'>
                        {group.items.map((item) => (
                          <CheckDetailRow
                            key={`${item.check.node_id}-${item.check.connector_type}-${item.index}`}
                            item={item}
                            expanded={Boolean(expandedRows[item.index])}
                            onToggle={() => toggleRow(item.index)}
                            hideTargetInDetail={Boolean(group.target)}
                            indented
                            onLocateCheck={onLocateCheck}
                          />
                        ))}
                      </div>
                    ) : null}
                  </div>
                );
              })}
            </div>
          ) : (
            <div
              className='divide-y divide-border/70'
              data-testid='validation-flat-list'
            >
              {filteredChecks.map((item) => (
                <CheckDetailRow
                  key={`${item.check.node_id}-${item.check.connector_type}-${item.index}`}
                  item={item}
                  expanded={Boolean(expandedRows[item.index])}
                  onToggle={() => toggleRow(item.index)}
                  onLocateCheck={onLocateCheck}
                />
              ))}
            </div>
          )
        ) : null}
      </div>
    </div>
  );
}
