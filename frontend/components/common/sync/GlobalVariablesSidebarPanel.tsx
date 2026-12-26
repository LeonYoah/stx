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

import React, {useEffect, useMemo, useState} from 'react';
import {useTranslations} from 'next-intl';
import {
  environmentLabelKey,
  normalizeEnvironment,
  variableEnvironments,
} from '@/components/common/cluster/ClusterEnvironment';
import ChipGroup from '@/components/arc/chip-group/chip-group';
import {SearchField} from '@/components/arc/search-field/search-field';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {Select} from '@/components/arc/select/select';
import {ConfirmDialog} from '@/components/common/layout/ConfirmDialog';
import {TruncatedText} from '@/components/common/layout';
import {Badge} from '@/components/ui/badge';
import {Button} from '@/components/ui/button';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip';
import {SyncGlobalVariable} from '@/lib/services/sync/types';
import {
  AlertTriangle,
  CalendarDays,
  CircleHelp,
  Code2,
  ShieldCheck,
} from 'lucide-react';
import {
  AnimatedClock3Icon as Clock3,
  AnimatedCopyIcon as Copy,
  AnimatedGlobeIcon as Globe,
  AnimatedKeyRoundIcon as KeyRound,
  AnimatedLockIcon as Lock,
  AnimatedMoreHorizontalIcon as MoreHorizontal,
  AnimatedPencilIcon as Pencil,
  AnimatedPlusIcon as Plus,
  AnimatedTrash2Icon as Trash2,
} from '@/components/icons/animated';
import {
  BUILTIN_TIME_VARIABLE_ITEMS,
  BuiltinTimeVariableItem,
  resolveBuiltinPreviewExpression,
} from './builtin-time-variables';

export type GlobalVariableTabType = 'all' | 'string' | 'time' | 'secret';

export interface GlobalVariablesSidebarPanelProps {
  envFilter?: string;
  onEnvChange?: (env: string) => void;
  variables: SyncGlobalVariable[];
  total: number;
  page: number;
  pageSize: number;
  isAdmin?: boolean;
  currentUserId?: number;
  defaultTab?: GlobalVariableTabType | 'vars';
  onPageChange: (page: number) => void;
  onOpenCreate: () => void;
  onOpenEdit: (item: SyncGlobalVariable) => void;
  onDelete: (id: number) => void;
  onCopyValue: (value: string) => void;
  onCopyReference: (key: string) => void;
}

function isLegacyVariable(item: SyncGlobalVariable): boolean {
  const rows = item.rows ?? [item];
  return Boolean(
    item.needs_resolution ||
      rows.some(
        (row) => row.needs_resolution || !normalizeEnvironment(row.env),
      ),
  );
}

function SimplePagination({
  total,
  page,
  pageSize,
  onPageChange,
}: {
  total: number;
  page: number;
  pageSize: number;
  onPageChange: (page: number) => void;
}) {
  const t = useTranslations('workbenchStudio');
  const totalPages = Math.max(1, Math.ceil(total / pageSize));

  if (totalPages <= 1) {
    return null;
  }

  return (
    <div className='flex items-center justify-between border-t border-border/40 pt-2 text-[11px] text-muted-foreground'>
      <span className='min-w-[4ch] tabular-nums'>
        {page} / {totalPages}
      </span>
      <div className='flex items-center gap-1'>
        <Button
          size='sm'
          variant='ghost'
          className='h-6 px-2 text-[11px]'
          disabled={page <= 1}
          onClick={() => onPageChange(Math.max(1, page - 1))}
        >
          {t('prevPage')}
        </Button>
        <Button
          size='sm'
          variant='ghost'
          className='h-6 px-2 text-[11px]'
          disabled={page >= totalPages}
          onClick={() => onPageChange(Math.min(totalPages, page + 1))}
        >
          {t('nextPage')}
        </Button>
      </div>
    </div>
  );
}

export function GlobalVariablesSidebarPanel({
  envFilter,
  onEnvChange,
  variables,
  total,
  page,
  pageSize,
  isAdmin = false,
  defaultTab = 'all',
  onPageChange,
  onOpenCreate,
  onOpenEdit,
  onDelete,
  onCopyValue,
  onCopyReference,
}: GlobalVariablesSidebarPanelProps) {
  const t = useTranslations('workbenchStudio');

  const resolveInitialTab = (
    tab?: GlobalVariableTabType | 'vars',
  ): GlobalVariableTabType => {
    if (tab === 'vars' || !tab) {
      return 'all';
    }
    return tab;
  };

  const [typeFilter, setTypeFilter] = useState<GlobalVariableTabType>(() =>
    resolveInitialTab(defaultTab),
  );
  const [localEnvFilter, setLocalEnvFilter] = useState<string>('*');
  const [needsResolutionOnly, setNeedsResolutionOnly] = useState(false);
  const [sawNeedsResolution, setSawNeedsResolution] = useState(false);
  const [deleting, setDeleting] = useState<SyncGlobalVariable | null>(null);
  const [searchQuery, setSearchQuery] = useState('');
  const [timeCategoryFilter, setTimeCategoryFilter] = useState<
    'all' | BuiltinTimeVariableItem['category']
  >('all');

  useEffect(() => {
    if (defaultTab) {
      setTypeFilter(resolveInitialTab(defaultTab));
    }
  }, [defaultTab]);

  const activeEnvFilter = needsResolutionOnly
    ? 'needs_resolution'
    : (envFilter ?? localEnvFilter);

  const normalizedSegmentEnv =
    activeEnvFilter === '*' || activeEnvFilter === 'all'
      ? 'all'
      : activeEnvFilter === 'dev' ||
          activeEnvFilter === 'test' ||
          activeEnvFilter === 'prod'
        ? activeEnvFilter
        : 'all';

  const currentHasLegacyRows = useMemo(
    () => variables.some(isLegacyVariable),
    [variables],
  );

  useEffect(() => {
    if (currentHasLegacyRows) {
      setSawNeedsResolution(true);
    } else if (
      !needsResolutionOnly &&
      (envFilter === undefined || envFilter === '*' || envFilter === 'all')
    ) {
      setSawNeedsResolution(false);
    }
  }, [currentHasLegacyRows, needsResolutionOnly, envFilter]);

  const showNeedsResolutionPill =
    currentHasLegacyRows ||
    sawNeedsResolution ||
    activeEnvFilter === 'needs_resolution';

  const now = useMemo(() => new Date(), []);

  const filteredVariables = useMemo(() => {
    return variables.filter((item) => {
      const rows = item.rows ?? [item];
      const legacy = isLegacyVariable(item);

      if (activeEnvFilter === 'needs_resolution') {
        if (!legacy) {
          return false;
        }
      } else if (
        activeEnvFilter === 'dev' ||
        activeEnvFilter === 'test' ||
        activeEnvFilter === 'prod'
      ) {
        if (
          !rows.some(
            (row) => normalizeEnvironment(row.env) === activeEnvFilter,
          )
        ) {
          return false;
        }
      }

      const isSecret = item.value_type === 'secret' || item.value === '******';
      if (typeFilter === 'string' && isSecret) {
        return false;
      }
      if (typeFilter === 'secret' && !isSecret) {
        return false;
      }
      if (!searchQuery.trim()) {
        return true;
      }
      const q = searchQuery.toLowerCase().trim();
      return (
        item.key.toLowerCase().includes(q) ||
        (item.description && item.description.toLowerCase().includes(q))
      );
    });
  }, [variables, activeEnvFilter, typeFilter, searchQuery]);

  const visiblePage = Math.min(
    page,
    Math.max(1, Math.ceil(filteredVariables.length / pageSize)),
  );

  const filteredTimeVariables = useMemo(() => {
    return BUILTIN_TIME_VARIABLE_ITEMS.filter((item) => {
      if (timeCategoryFilter !== 'all' && item.category !== timeCategoryFilter) {
        return false;
      }
      if (!searchQuery.trim()) {
        return true;
      }
      const q = searchQuery.toLowerCase().trim();
      const desc = t(item.descKey).toLowerCase();
      return item.expr.toLowerCase().includes(q) || desc.includes(q);
    });
  }, [timeCategoryFilter, searchQuery, t]);

  const isTimeMode = typeFilter === 'time';

  const hasActiveFilters = Boolean(
    searchQuery.trim() ||
      typeFilter !== 'all' ||
      (activeEnvFilter !== '*' && activeEnvFilter !== 'all'),
  );

  const handleSelectEnvSegment = (value: string) => {
    setNeedsResolutionOnly(false);
    const mapped = value === 'all' ? '*' : value;
    setLocalEnvFilter(mapped);
    onEnvChange?.(mapped);
  };

  const handleToggleNeedsResolution = () => {
    const next = !needsResolutionOnly;
    setNeedsResolutionOnly(next);
    setLocalEnvFilter(next ? 'needs_resolution' : '*');
    onEnvChange?.('*');
  };

  const handleClearFilters = () => {
    setSearchQuery('');
    setTypeFilter('all');
    setNeedsResolutionOnly(false);
    setLocalEnvFilter('*');
    onEnvChange?.('*');
  };

  const headerCount = isTimeMode
    ? BUILTIN_TIME_VARIABLE_ITEMS.length
    : hasActiveFilters
      ? filteredVariables.length
      : total;

  return (
    <div className='studio-sidebar-chrome min-w-0 w-full space-y-2.5'>
      <div className='space-y-2 border-b border-border/40 pb-2.5'>
        <div className='flex min-w-0 items-center justify-between gap-1.5'>
          <div className='flex min-w-0 flex-1 items-center gap-1.5'>
            <Globe className='size-4 shrink-0 text-primary' />
            <span className='truncate text-xs font-semibold tracking-tight text-foreground'>
              {t(isTimeMode ? 'builtinTimeVariables' : 'globalVariables')}
            </span>
            <Badge
              variant='secondary'
              className='h-5 min-w-5 shrink-0 px-1.5 py-0 font-sans text-xs text-foreground/80 tabular-nums'
            >
              {headerCount}
            </Badge>

            <Tooltip>
              <TooltipTrigger asChild>
                <button
                  type='button'
                  className='shrink-0 text-muted-foreground/60 transition-colors hover:text-foreground'
                  aria-label={
                    isTimeMode
                      ? t('timeVariablesTabDesc')
                      : t('globalVariablesDesc')
                  }
                >
                  <CircleHelp className='size-3.5' />
                </button>
              </TooltipTrigger>
              <TooltipContent side='top' className='max-w-[260px] text-xs'>
                {isTimeMode
                  ? t('timeVariablesTabDesc')
                  : t('globalVariablesDesc')}
              </TooltipContent>
            </Tooltip>
          </div>

          {!isTimeMode ? (
            <Button
              size='sm'
              className='h-7 shrink-0 gap-1 rounded-[var(--radius-control)] px-2 text-xs shadow-xs'
              onClick={onOpenCreate}
            >
              <Plus className='size-3.5' />
              <span>{t('newCreate')}</span>
            </Button>
          ) : null}
        </div>

        {!isTimeMode ? (
          <div className='flex min-w-0 items-center gap-1.5'>
            <div className='min-w-0 flex-1'>
              <SegmentedControl
                className='w-full'
                label={t('variableEnv')}
                value={needsResolutionOnly ? '' : normalizedSegmentEnv}
                onValueChange={handleSelectEnvSegment}
                options={[
                  {value: 'all', label: t('filterAll')},
                  {value: 'dev', label: t('developmentEnv')},
                  {value: 'test', label: t('testEnv')},
                  {value: 'prod', label: t('production')},
                ]}
              />
            </div>

            {showNeedsResolutionPill ? (
              <button
                type='button'
                aria-pressed={activeEnvFilter === 'needs_resolution'}
                onClick={handleToggleNeedsResolution}
                className={
                  activeEnvFilter === 'needs_resolution'
                    ? 'inline-flex h-7 shrink-0 items-center gap-1 rounded-[var(--radius-control)] border border-amber-500/60 bg-amber-500/15 px-2 text-[11px] font-medium text-amber-700 transition-colors dark:text-amber-300'
                    : 'inline-flex h-7 shrink-0 items-center gap-1 rounded-[var(--radius-control)] border border-amber-500/30 bg-amber-500/5 px-2 text-[11px] font-medium text-amber-700/90 transition-colors hover:bg-amber-500/15 dark:text-amber-300'
                }
              >
                <AlertTriangle className='size-3 shrink-0' />
                <span>{t('needsResolutionFilter')}</span>
              </button>
            ) : null}
          </div>
        ) : null}

        <div className='flex min-w-0 items-center gap-1.5'>
          <div className='studio-search-field min-w-0 flex-1'>
            <SearchField
              label={
                isTimeMode ? t('searchTimeVariables') : t('searchVariables')
              }
              value={searchQuery}
              onValueChange={setSearchQuery}
              placeholder={
                isTimeMode ? t('searchTimeVariables') : t('searchVariables')
              }
              clearLabel={t('clearSearch')}
            />
          </div>
          <div className='w-[92px] shrink-0'>
            <Select
              aria-label={t('variableType')}
              value={typeFilter}
              onValueChange={(value) =>
                setTypeFilter(value as GlobalVariableTabType)
              }
              options={[
                {value: 'all', label: t('filterAll')},
                {value: 'string', label: t('filterText')},
                {value: 'time', label: t('filterTime')},
                {value: 'secret', label: t('filterSecret')},
              ]}
            />
          </div>
        </div>

        {isTimeMode ? (
          <ChipGroup
            multiple={false}
            maxVisible={4}
            label={t('filterTime')}
            value={[timeCategoryFilter]}
            onValueChange={(next) =>
              setTimeCategoryFilter(
                (next[0] as BuiltinTimeVariableItem['category'] | 'all') ||
                  'all',
              )
            }
            options={[
              {value: 'all', label: t('filterAll')},
              {value: 'business', label: t('categoryBusiness')},
              {value: 'datetime', label: t('categoryDatetime')},
              {value: 'format', label: t('categoryFormat')},
              {value: 'offset', label: t('categoryOffset')},
              {value: 'calendar', label: t('categoryCalendar')},
            ]}
          />
        ) : null}
      </div>

      {isTimeMode ? (
        <div className='pb-1'>
          {filteredTimeVariables.length === 0 ? (
            <div
              role='status'
              aria-live='polite'
              className='flex flex-col items-center justify-center rounded-lg border border-dashed border-border/60 bg-muted/10 px-2 py-8 text-center'
            >
              <CalendarDays className='mb-2 size-8 text-muted-foreground/40' />
              <p className='text-xs font-medium text-muted-foreground'>
                {t('noMatchingTimeVariables')}
              </p>
              {searchQuery || timeCategoryFilter !== 'all' ? (
                <Button
                  variant='outline'
                  size='sm'
                  className='mt-3 h-7 text-xs'
                  onClick={() => {
                    setSearchQuery('');
                    setTimeCategoryFilter('all');
                  }}
                >
                  {t('reset')}
                </Button>
              ) : null}
            </div>
          ) : (
            <div className='divide-y divide-border/50 border-t border-border/50'>
              {filteredTimeVariables.map((item) => {
                const previewValue = resolveBuiltinPreviewExpression(
                  item.expr,
                  now,
                );

                return (
                  <div
                    key={item.expr}
                    className='group space-y-1.5 py-2.5 transition-colors duration-150 hover:bg-muted/25'
                  >
                    <div className='flex min-w-0 items-center justify-between gap-1.5'>
                      <div className='flex min-w-0 flex-1 items-center gap-1.5'>
                        <Tooltip>
                          <TooltipTrigger asChild>
                            <button
                              type='button'
                              onClick={() => onCopyReference(item.expr)}
                              className='inline-flex min-w-0 max-w-full cursor-pointer items-center gap-1 rounded px-1 py-0.5 text-left font-mono text-xs font-medium text-foreground transition-colors hover:bg-sky-500/10 hover:text-sky-600 dark:hover:text-sky-400'
                            >
                              <Code2 className='size-3.5 shrink-0 text-sky-500' />
                              <span className='min-w-0 truncate'>
                                {`{{${item.expr}}}`}
                              </span>
                            </button>
                          </TooltipTrigger>
                          <TooltipContent side='top' className='text-xs'>
                            {t('copyReference')}: {`{{${item.expr}}}`}
                          </TooltipContent>
                        </Tooltip>

                        <Badge
                          variant='secondary'
                          className='h-4 shrink-0 px-1.5 py-0 text-[10px] font-normal text-muted-foreground'
                        >
                          {item.category === 'business'
                            ? t('categoryBusiness')
                            : item.category === 'datetime'
                              ? t('categoryDatetime')
                              : item.category === 'format'
                                ? t('categoryFormat')
                                : item.category === 'offset'
                                  ? t('categoryOffset')
                                  : t('categoryCalendar')}
                        </Badge>
                      </div>

                      <div className='flex shrink-0 items-center gap-0.5 opacity-80 transition-opacity group-hover:opacity-100'>
                        <Tooltip>
                          <TooltipTrigger asChild>
                            <Button
                              size='icon'
                              variant='ghost'
                              aria-label={t('copySyntax')}
                              className='size-6 text-muted-foreground hover:text-sky-500'
                              onClick={() => onCopyReference(item.expr)}
                            >
                              <Code2 className='size-3.5' />
                            </Button>
                          </TooltipTrigger>
                          <TooltipContent side='top' className='text-xs'>
                            {t('copySyntax')}
                          </TooltipContent>
                        </Tooltip>

                        {previewValue ? (
                          <Tooltip>
                            <TooltipTrigger asChild>
                              <Button
                                size='icon'
                                variant='ghost'
                                aria-label={t('copyValue')}
                                className='size-6 text-muted-foreground hover:text-foreground'
                                onClick={() => onCopyValue(previewValue)}
                              >
                                <Copy className='size-3.5' />
                              </Button>
                            </TooltipTrigger>
                            <TooltipContent side='top' className='text-xs'>
                              {t('copyValue')}: {previewValue}
                            </TooltipContent>
                          </Tooltip>
                        ) : null}
                      </div>
                    </div>

                    <div className='flex items-center justify-between gap-2 rounded bg-muted/25 px-2 py-1 text-xs'>
                      <div className='flex items-center gap-1.5 text-muted-foreground'>
                        <Clock3 className='size-3.5 shrink-0 text-sky-500' />
                        <span className='text-[11px]'>
                          {t('currentCalculatedValue')}:
                        </span>
                      </div>
                      <span className='select-all font-mono text-xs font-medium text-sky-600 dark:text-sky-400'>
                        {previewValue || '-'}
                      </span>
                    </div>

                    <p className='text-[11px] leading-normal text-muted-foreground'>
                      {t(item.descKey)}
                    </p>
                  </div>
                );
              })}
            </div>
          )}
        </div>
      ) : (
        <>
          <div className='pb-1'>
            {filteredVariables.length === 0 ? (
              <div
                role='status'
                aria-live='polite'
                className='flex flex-col items-center justify-center rounded-lg border border-dashed border-border/60 bg-muted/10 px-2 py-8 text-center'
              >
                <KeyRound className='mb-2 size-8 text-muted-foreground/40' />
                <p className='text-xs font-medium text-muted-foreground'>
                  {hasActiveFilters
                    ? t('noMatchingVariables')
                    : t('noGlobalVariables')}
                </p>
                {hasActiveFilters ? (
                  <Button
                    variant='outline'
                    size='sm'
                    className='mt-3 h-7 text-xs'
                    onClick={handleClearFilters}
                  >
                    {t('clearFilters')}
                  </Button>
                ) : (
                  <Button
                    variant='outline'
                    size='sm'
                    className='mt-3 h-7 gap-1 text-xs'
                    onClick={onOpenCreate}
                  >
                    <Plus className='size-3.5' />
                    {t('newGlobalVariable')}
                  </Button>
                )}
              </div>
            ) : (
              <div className='divide-y divide-border/50 border-t border-border/50'>
                {filteredVariables
                  .slice((visiblePage - 1) * pageSize, visiblePage * pageSize)
                  .map((item) => {
                    const rows = item.rows ?? [item];
                    const legacy = isLegacyVariable(item);
                    const isSecret =
                      item.value_type === 'secret' || item.value === '******';

                    const rowByEnv = new Map<string, SyncGlobalVariable>();
                    for (const row of rows) {
                      const env = normalizeEnvironment(row.env);
                      if (env && !rowByEnv.has(env)) {
                        rowByEnv.set(env, row);
                      }
                    }

                    const hasProdRow = rowByEnv.has('prod');
                    const hasDevOrTestRow =
                      rowByEnv.has('dev') || rowByEnv.has('test');

                    const lockedEditReason = isAdmin
                      ? null
                      : legacy
                        ? t('needsResolutionHint')
                        : hasProdRow && !hasDevOrTestRow
                          ? t('adminOnlyProdVar')
                          : null;

                    const canEdit = lockedEditReason === null;
                    const showPartialLockIndicator =
                      !isAdmin && !legacy && hasProdRow && hasDevOrTestRow;
                    const canDeleteSingle =
                      rows.length === 1 &&
                      (isAdmin || (!legacy && !hasProdRow));

                    const previewRow =
                      !legacy && !isSecret
                        ? activeEnvFilter === 'dev' ||
                          activeEnvFilter === 'test' ||
                          activeEnvFilter === 'prod'
                          ? rowByEnv.get(activeEnvFilter) ?? null
                          : rows.length === 1
                            ? rows[0]
                            : new Set(rows.map((row) => row.value)).size === 1
                              ? rows[0]
                              : null
                        : null;

                    return (
                      <div
                        key={item.id}
                        className='group space-y-1.5 py-2.5 transition-colors duration-150 hover:bg-muted/25'
                      >
                        <div className='flex min-w-0 items-center justify-between gap-1.5'>
                          <div className='flex min-w-0 flex-1 items-center gap-1.5'>
                            <Tooltip>
                              <TooltipTrigger asChild>
                                <button
                                  type='button'
                                  onClick={() => onCopyReference(item.key)}
                                  className='inline-flex min-w-0 max-w-full cursor-pointer items-center gap-1 rounded px-1 py-0.5 text-left font-mono text-xs font-medium text-foreground transition-colors hover:bg-primary/10 hover:text-primary'
                                >
                                  <Code2 className='size-3.5 shrink-0 text-primary' />
                                  <span className='min-w-0 truncate'>
                                    {`{{${item.key}}}`}
                                  </span>
                                </button>
                              </TooltipTrigger>
                              <TooltipContent side='top' className='text-xs'>
                                {t('copyReference')}: {`{{${item.key}}}`}
                              </TooltipContent>
                            </Tooltip>

                            {isSecret ? (
                              <Badge
                                variant='outline'
                                className='h-4 shrink-0 gap-0.5 border-amber-500/40 bg-amber-500/10 px-1.5 py-0 text-[10px] font-normal text-amber-600 dark:text-amber-400'
                              >
                                <Lock className='size-3' />
                                {t('secretMaskedBadge')}
                              </Badge>
                            ) : (
                              <Badge
                                variant='secondary'
                                className='h-4 shrink-0 px-1.5 py-0 text-[10px] font-normal text-muted-foreground'
                              >
                                {t('stringTypeBadge')}
                              </Badge>
                            )}

                            {showPartialLockIndicator ? (
                              <Tooltip>
                                <TooltipTrigger asChild>
                                  <span
                                    tabIndex={0}
                                    aria-label={t('adminOnlyProdVar')}
                                    className='inline-flex shrink-0 items-center text-amber-500'
                                  >
                                    <Lock className='size-3' />
                                  </span>
                                </TooltipTrigger>
                                <TooltipContent side='top' className='text-xs'>
                                  {t('adminOnlyProdVar')}
                                </TooltipContent>
                              </Tooltip>
                            ) : null}
                          </div>

                          <div className='flex shrink-0 items-center gap-0.5 opacity-85 transition-opacity group-hover:opacity-100'>
                            {canEdit ? (
                              <Tooltip>
                                <TooltipTrigger asChild>
                                  <Button
                                    size='icon'
                                    variant='ghost'
                                    aria-label={t('edit')}
                                    className='size-6 text-muted-foreground hover:text-primary'
                                    onClick={() => onOpenEdit(item)}
                                  >
                                    <Pencil className='size-3.5' />
                                  </Button>
                                </TooltipTrigger>
                                <TooltipContent side='top' className='text-xs'>
                                  {t('edit')}
                                </TooltipContent>
                              </Tooltip>
                            ) : (
                              <Tooltip>
                                <TooltipTrigger asChild>
                                  <span
                                    tabIndex={0}
                                    className='inline-flex items-center'
                                  >
                                    <Button
                                      size='icon'
                                      variant='ghost'
                                      disabled
                                      aria-label={lockedEditReason}
                                      className='size-6 text-muted-foreground/40'
                                    >
                                      <Lock className='size-3.5' />
                                    </Button>
                                  </span>
                                </TooltipTrigger>
                                <TooltipContent
                                  side='top'
                                  className='max-w-[240px] text-xs'
                                >
                                  {lockedEditReason}
                                </TooltipContent>
                              </Tooltip>
                            )}

                            {canDeleteSingle ? (
                              <Tooltip>
                                <TooltipTrigger asChild>
                                  <Button
                                    size='icon'
                                    variant='ghost'
                                    aria-label={t('delete')}
                                    className='size-6 text-muted-foreground hover:text-destructive'
                                    onClick={() => setDeleting(rows[0])}
                                  >
                                    <Trash2 className='size-3.5' />
                                  </Button>
                                </TooltipTrigger>
                                <TooltipContent side='top' className='text-xs'>
                                  {t('delete')}
                                </TooltipContent>
                              </Tooltip>
                            ) : null}

                            <DropdownMenu>
                              <DropdownMenuTrigger asChild>
                                <Button
                                  aria-label={t('moreActions')}
                                  size='icon'
                                  variant='ghost'
                                  className='size-6 text-muted-foreground hover:text-foreground'
                                >
                                  <MoreHorizontal className='size-3.5' />
                                </Button>
                              </DropdownMenuTrigger>
                              <DropdownMenuContent
                                align='end'
                                className='text-xs'
                              >
                                <DropdownMenuItem
                                  onClick={() => onCopyReference(item.key)}
                                >
                                  <Code2 className='mr-2 size-3.5' />
                                  {t('copyReference')}
                                </DropdownMenuItem>
                                {previewRow ? (
                                  <DropdownMenuItem
                                    onClick={() =>
                                      onCopyValue(previewRow.value)
                                    }
                                  >
                                    <Copy className='mr-2 size-3.5' />
                                    {t('copyValue')}
                                  </DropdownMenuItem>
                                ) : null}
                                {canEdit ? (
                                  <DropdownMenuItem
                                    onClick={() => onOpenEdit(item)}
                                  >
                                    <Pencil className='mr-2 size-3.5' />
                                    {t('edit')}
                                  </DropdownMenuItem>
                                ) : null}
                                {canDeleteSingle ? (
                                  <DropdownMenuItem
                                    className='text-destructive focus:text-destructive'
                                    onClick={() => setDeleting(rows[0])}
                                  >
                                    <Trash2 className='mr-2 size-3.5' />
                                    {t('delete')}
                                  </DropdownMenuItem>
                                ) : null}
                              </DropdownMenuContent>
                            </DropdownMenu>
                          </div>
                        </div>

                        {legacy ? (
                          <div className='flex items-start gap-1.5 rounded bg-amber-500/10 px-2 py-1 text-[11px] text-amber-700 dark:text-amber-300'>
                            <AlertTriangle className='mt-0.5 size-3.5 shrink-0 text-amber-500' />
                            <span className='min-w-0 [overflow-wrap:anywhere]'>
                              {t('needsResolutionHint')}
                            </span>
                          </div>
                        ) : (
                          <div className='flex flex-wrap items-center gap-1'>
                            {variableEnvironments.map((env) => {
                              const envRow = rowByEnv.get(env);
                              const configured = Boolean(envRow);
                              const isProd = env === 'prod';
                              const envLabel = t(environmentLabelKey(env));
                              const statusLabel = t(
                                configured ? 'configuredValue' : 'missingValue',
                              );

                              return (
                                <Tooltip key={env}>
                                  <TooltipTrigger asChild>
                                    <span
                                      className={
                                        configured
                                          ? isProd
                                            ? 'inline-flex items-center gap-1 rounded-full bg-rose-500/10 px-1.5 py-0.5 text-[10px] font-medium text-rose-700 dark:text-rose-300'
                                            : 'inline-flex items-center gap-1 rounded-full bg-secondary px-1.5 py-0.5 text-[10px] font-medium text-foreground/85'
                                          : 'inline-flex items-center gap-1 rounded-full border border-dashed border-border/60 px-1.5 py-0.5 text-[10px] text-muted-foreground/60'
                                      }
                                    >
                                      <span
                                        className={
                                          configured
                                            ? isProd
                                              ? 'size-1.5 rounded-full bg-rose-500'
                                              : 'size-1.5 rounded-full bg-emerald-500'
                                            : 'size-1.5 rounded-full bg-muted-foreground/30'
                                        }
                                        aria-hidden='true'
                                      />
                                      <span>{envLabel}</span>
                                      <span className='sr-only'>
                                        {statusLabel}
                                      </span>
                                      {configured && isProd && !isAdmin ? (
                                        <Lock className='size-2.5 text-amber-500' />
                                      ) : null}
                                    </span>
                                  </TooltipTrigger>
                                  <TooltipContent
                                    side='top'
                                    className='max-w-[260px] break-all text-xs'
                                  >
                                    {envLabel} · {statusLabel}
                                    {configured && !isSecret && envRow?.value
                                      ? `: ${envRow.value}`
                                      : ''}
                                  </TooltipContent>
                                </Tooltip>
                              );
                            })}
                          </div>
                        )}

                        {!legacy && isSecret ? (
                          <div className='flex items-center justify-between gap-2 rounded bg-muted/25 px-2 py-1'>
                            <div className='flex min-w-0 items-center gap-1.5 font-mono text-xs text-amber-600/90 select-none dark:text-amber-400/90'>
                              <ShieldCheck className='size-3.5 shrink-0 text-amber-500' />
                              <span className='tracking-widest'>••••••••</span>
                            </div>
                            <Tooltip>
                              <TooltipTrigger asChild>
                                <Button
                                  size='icon'
                                  variant='ghost'
                                  aria-label={t('copyReference')}
                                  className='size-5 shrink-0 text-muted-foreground/70 hover:text-primary'
                                  onClick={() => onCopyReference(item.key)}
                                >
                                  <Code2 className='size-3.5' />
                                </Button>
                              </TooltipTrigger>
                              <TooltipContent side='left' className='text-xs'>
                                {t('copyReference')}
                              </TooltipContent>
                            </Tooltip>
                          </div>
                        ) : previewRow ? (
                          <div className='flex min-w-0 items-center justify-between gap-2 rounded bg-muted/25 px-2 py-1'>
                            <Tooltip>
                              <TooltipTrigger asChild>
                                <span className='min-w-0 flex-1 truncate text-left font-mono text-xs text-foreground/80'>
                                  {previewRow.value || '-'}
                                </span>
                              </TooltipTrigger>
                              <TooltipContent
                                side='bottom'
                                className='max-w-[280px] break-all font-mono text-xs'
                              >
                                {previewRow.value || '-'}
                              </TooltipContent>
                            </Tooltip>
                            <Tooltip>
                              <TooltipTrigger asChild>
                                <Button
                                  size='icon'
                                  variant='ghost'
                                  aria-label={t('copyValue')}
                                  className='size-5 shrink-0 text-muted-foreground hover:text-foreground'
                                  onClick={() => onCopyValue(previewRow.value)}
                                >
                                  <Copy className='size-3.5' />
                                </Button>
                              </TooltipTrigger>
                              <TooltipContent side='left' className='text-xs'>
                                {t('copyValue')}
                              </TooltipContent>
                            </Tooltip>
                          </div>
                        ) : null}

                        <div className='flex min-w-0 items-center gap-1.5 text-[11px] text-muted-foreground'>
                          <span className='shrink-0'>{t('createdBy')}</span>
                          <span className='min-w-0 flex-1'>
                            <TruncatedText
                              text={item.created_by_name}
                              fallback={t('creatorNotRecorded')}
                              className='max-w-full'
                            />
                          </span>
                        </div>

                        {item.description ? (
                          <p className='truncate text-[11px] leading-tight text-muted-foreground/85'>
                            {item.description}
                          </p>
                        ) : null}
                      </div>
                    );
                  })}
              </div>
            )}
          </div>

          <SimplePagination
            total={filteredVariables.length}
            page={visiblePage}
            pageSize={pageSize}
            onPageChange={onPageChange}
          />
        </>
      )}

      <ConfirmDialog
        open={deleting !== null}
        onOpenChange={(open) => {
          if (!open) {
            setDeleting(null);
          }
        }}
        title={t('deleteShared', {name: deleting?.key ?? ''})}
        description={t('deleteSharedImpact')}
        cancelLabel={t('cancel')}
        confirmLabel={t('deleteSharedAction')}
        confirmVariant='danger'
        onConfirm={() => {
          if (deleting) {
            onDelete(deleting.id);
            setDeleting(null);
          }
        }}
      />
    </div>
  );
}
