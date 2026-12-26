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

import {RetentionToolbarButton} from '@/components/common/admin/retention/RetentionToolbarButton';
import {memo, useCallback, useEffect, useMemo, useRef, useState} from 'react';
import {useTranslations} from 'next-intl';
import {Lightbulb} from 'lucide-react';
import {AnimatedRefreshCwIcon as RefreshCw} from '@/components/icons/animated';
import {toast} from '@/lib/toast';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {Button} from '@/components/arc/button/button';
import {Checkbox} from '@/components/arc/checkbox/checkbox';
import {ConfirmDialog} from '@/components/common/layout/ConfirmDialog';
import {useDrawerItem} from '@/components/arc/drawer/drawer';
import {EmptyState} from '@/components/arc/empty-state/empty-state';
import {SearchField} from '@/components/arc/search-field/search-field';
import {TableCard} from '@/components/common/layout/TableCard';
import services from '@/lib/services';
import type {
  DiagnosticsClusterOption,
  DiagnosticsErrorGroup,
  DiagnosticsErrorEvent,
} from '@/lib/services/diagnostics';
import {cn} from '@/lib/utils';
import {
  EnvironmentBadge,
  environmentFilterToParam,
  type EnvironmentFilterValue,
} from '@/components/common/cluster/ClusterEnvironment';
import {DiagnosticsEnvClusterFilter} from '../DiagnosticsClusterFilter';
import {resolveClusterEnvironment} from '../diagnostics-env-utils';
import {ErrorGroupDetail} from './ErrorGroupDetail';
import {
  formatErrorDateTime,
  formatNodeOrigin,
  heatFilterToOccurrenceRange,
  occurrenceHeatTone,
  type ErrorHeatFilter,
} from './error-utils';
import {
  BatchBar,
  DetailHost,
  useDetailNarrow,
  usePagedSelection,
} from '@/components/common/layout';
import {SoftChip, NeutralChip, TruncatedText} from '@/components/common/layout';
import layout from '@/components/common/layout/list-detail.module.css';

const PAGE_SIZE = 20;
const EVENT_LIMIT = 20;

export interface ErrorsPanelProps {
  environment?: EnvironmentFilterValue;
  onEnvironmentChange?: (environment: EnvironmentFilterValue) => void;
  clusterId?: number;
  clusterOptions: DiagnosticsClusterOption[];
  groupId?: number;
  onSelectGroup?: (groupId: number | null) => void;
  onClusterChange?: (clusterId: number | undefined) => void;
}

interface ErrorGroupRowProps {
  group: DiagnosticsErrorGroup;
  clusterEnvironment?: string;
  selected: boolean;
  checked: boolean;
  hasMemory: boolean;
  onOpen: (group: DiagnosticsErrorGroup, origin: HTMLElement) => void;
  onToggle: (id: number, checked: boolean) => void;
  onRowKeyDown: (e: React.KeyboardEvent<HTMLElement>, id: number) => void;
  selectLabel: string;
  occurrencesLabel: string;
  solutionLabel: string;
}

const ErrorGroupRow = memo(function ErrorGroupRow({
  group,
  clusterEnvironment,
  selected,
  checked,
  hasMemory,
  onOpen,
  onToggle,
  onRowKeyDown,
  selectLabel,
  occurrencesLabel,
  solutionLabel,
}: ErrorGroupRowProps) {
  return (
    <div
      data-mrow={group.id}
      data-testid={`error-row-${group.id}`}
      role='button'
      tabIndex={0}
      onClick={(e) => {
        if ((e.target as HTMLElement).closest('[role="checkbox"]')) {
          return;
        }
        onOpen(group, e.currentTarget);
      }}
      onKeyDown={(e) => onRowKeyDown(e, group.id)}
      className={cn(layout.row, selected && layout.rowActive)}
    >
      <Checkbox
        checked={checked}
        onCheckedChange={(v) => onToggle(group.id, v === true)}
        aria-label={selectLabel}
      />
      <div className={layout.rowName}>
        <div className={layout.rowNameInline}>
          <TruncatedText text={group.title} className={layout.name} detailName />
          {clusterEnvironment || group.last_cluster_id > 0 ? (
            <EnvironmentBadge environment={clusterEnvironment} />
          ) : null}
          {hasMemory ? (
            <SoftChip tone='emerald'>
              <Lightbulb className='size-3.5' aria-hidden />
              {solutionLabel}
            </SoftChip>
          ) : null}
        </div>
        <TruncatedText
          text={group.sample_message || group.fingerprint}
          className={layout.sub}
        />
      </div>
      <NeutralChip>{group.exception_class || '-'}</NeutralChip>
      <TruncatedText
        text={formatNodeOrigin({
          nodeId: group.last_node_id,
          hostId: group.last_host_id,
          hostName: group.last_host_name,
          hostIp: group.last_host_ip,
        })}
        className={layout.sub}
      />
      <SoftChip tone={occurrenceHeatTone(group.occurrence_count)}>
        {occurrencesLabel}
      </SoftChip>
      <span className={cn(layout.sub, 'whitespace-nowrap tabular-nums')}>
        {formatErrorDateTime(group.last_seen_at)}
      </span>
    </div>
  );
});

export function ErrorsPanel({
  environment = 'all',
  onEnvironmentChange,
  clusterId,
  clusterOptions,
  groupId,
  onSelectGroup,
  onClusterChange,
}: ErrorsPanelProps) {
  const t = useTranslations('diagnosticsCenter.errors');
  const tsT = useTranslations('troubleshooting');
  const commonT = useTranslations('common');
  const narrow = useDetailNarrow();
  const environmentParam = environmentFilterToParam(environment);

  const [keywordInput, setKeywordInput] = useState('');
  const [keyword, setKeyword] = useState('');
  const [heatFilter, setHeatFilter] = useState<ErrorHeatFilter>('all');
  const [page, setPage] = useState(1);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [groups, setGroups] = useState<DiagnosticsErrorGroup[]>([]);
  const [groupTotal, setGroupTotal] = useState(0);

  const [selectedGroupId, setSelectedGroupId] = useState<number | null>(
    groupId ?? null,
  );
  const [loadingDetail, setLoadingDetail] = useState(false);
  const [selectedGroup, setSelectedGroup] =
    useState<DiagnosticsErrorGroup | null>(null);
  const [groupEvents, setGroupEvents] = useState<DiagnosticsErrorEvent[]>([]);
  const groupsRequestIdRef = useRef(0);
  const detailRequestIdRef = useRef(0);
  const searchRef = useRef<HTMLInputElement>(null);
  const flyOriginRef = useRef<HTMLElement | null>(null);
  const [memoriesVersion, setMemoriesVersion] = useState(0);

  const drawerOpen = selectedGroupId !== null;
  const drawerGroup = useDrawerItem(selectedGroup);

  const clearSelectedGroupDetail = useCallback(() => {
    detailRequestIdRef.current += 1;
    setLoadingDetail(false);
    setSelectedGroup(null);
    setGroupEvents([]);
  }, []);

  const loadGroups = useCallback(async () => {
    const requestId = groupsRequestIdRef.current + 1;
    groupsRequestIdRef.current = requestId;
    setLoading(true);
    try {
      const result = await services.diagnostics.getErrorGroupsSafe({
        cluster_id: clusterId,
        environment: environmentParam,
        keyword: keyword || undefined,
        page,
        page_size: PAGE_SIZE,
        ...heatFilterToOccurrenceRange(heatFilter),
      });
      if (groupsRequestIdRef.current !== requestId) {
        return;
      }
      if (!result.success || !result.data) {
        setError(result.error || t('loadGroupsError'));
        setGroups([]);
        setGroupTotal(0);
        return;
      }
      setError(null);
      setGroups(result.data.items || []);
      setGroupTotal(result.data.total || 0);
    } finally {
      if (groupsRequestIdRef.current === requestId) {
        setLoading(false);
      }
    }
  }, [clusterId, environmentParam, keyword, heatFilter, page, t]);

  const loadGroupDetail = useCallback(
    async (targetGroupId: number) => {
      const requestId = detailRequestIdRef.current + 1;
      detailRequestIdRef.current = requestId;
      setLoadingDetail(true);
      try {
        const result = await services.diagnostics.getErrorGroupDetailSafe(
          targetGroupId,
          EVENT_LIMIT,
          {cluster_id: clusterId},
        );
        if (detailRequestIdRef.current !== requestId) {
          return;
        }
        if (!result.success || !result.data) {
          toast.error(result.error || t('loadDetailError'));
          return;
        }
        setSelectedGroup(result.data.group);
        setGroupEvents(result.data.events || []);
      } finally {
        if (detailRequestIdRef.current === requestId) {
          setLoadingDetail(false);
        }
      }
    },
    [clusterId, t],
  );

  useEffect(() => {
    void loadGroups();
  }, [loadGroups]);

  useEffect(() => {
    if (groupId) {
      setSelectedGroupId(groupId);
      void loadGroupDetail(groupId);
    }
  }, [groupId, loadGroupDetail]);

  const openGroupDetail = useCallback(
    (targetGroup: DiagnosticsErrorGroup) => {
      setSelectedGroupId(targetGroup.id);
      setSelectedGroup(targetGroup);
      onSelectGroup?.(targetGroup.id);
      void loadGroupDetail(targetGroup.id);
    },
    [loadGroupDetail, onSelectGroup],
  );

  const handleCloseDetail = useCallback(() => {
    setSelectedGroupId(null);
    clearSelectedGroupDetail();
    onSelectGroup?.(null);
  }, [clearSelectedGroupDetail, onSelectGroup]);

  const pageGroupIds = useMemo(() => groups.map((g) => g.id), [groups]);
  const {
    ids: checkedIds,
    setIds: setCheckedIds,
    toggle: toggleChecked,
    togglePage: toggleCheckedPage,
    pageAllSelected,
    pageSomeSelected,
  } = usePagedSelection(pageGroupIds);
  useEffect(() => {
    setPage(1);
    setCheckedIds(new Set());
  }, [clusterId, environmentParam, setCheckedIds]);
  const [deleteOpen, setDeleteOpen] = useState(false);
  const [deleteBusy, setDeleteBusy] = useState(false);
  const [deleteResult, setDeleteResult] = useState<string | null>(null);

  const runDelete = useCallback(async () => {
    const targetIds = Array.from(checkedIds);
    if (targetIds.length === 0) {
      return;
    }
    setDeleteBusy(true);
    setDeleteResult(null);
    try {
      const data = await services.diagnostics.batchDeleteErrorGroups(targetIds);
      setCheckedIds(new Set());
      if (selectedGroupId != null && targetIds.includes(selectedGroupId)) {
        handleCloseDetail();
      }
      setDeleteResult(
        t('batchDeleteResult', {deleted: data.deleted, skipped: data.skipped}),
      );
      const lastPage = Math.max(
        1,
        Math.ceil((groupTotal - data.deleted) / PAGE_SIZE),
      );
      if (page > lastPage) {
        setPage(lastPage);
      } else {
        await loadGroups();
      }
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t('deleteError'));
    } finally {
      setDeleteBusy(false);
    }
  }, [
    checkedIds,
    groupTotal,
    handleCloseDetail,
    loadGroups,
    page,
    selectedGroupId,
    setCheckedIds,
    t,
  ]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const el = e.target as HTMLElement | null;
      if (
        e.key === '/' &&
        !el?.closest('input, textarea, select, [contenteditable="true"]')
      ) {
        e.preventDefault();
        searchRef.current?.focus();
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, []);

  const commitKeyword = useCallback(() => {
    setKeyword(keywordInput.trim());
    setPage(1);
  }, [keywordInput]);

  const groupMemoryMap = useMemo(() => {
    const map = new Map<number, boolean>();
    groups.forEach((group) => {
      const matches = services.troubleshooting.findMatchingMemories({
        fingerprint: group.fingerprint,
        exception_class: group.exception_class,
        title: group.title,
        target_type: 'error',
      });
      if (matches.length > 0) {
        map.set(group.id, true);
      }
    });
    return map;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [groups, memoriesVersion]);

  const totalPages = Math.max(1, Math.ceil(groupTotal / PAGE_SIZE));
  const safePage = Math.min(page, totalPages);

  const activeIndex = selectedGroup
    ? groups.findIndex((g) => g.id === selectedGroup.id)
    : -1;
  const detailNav =
    selectedGroup && activeIndex >= 0
      ? {
          index: activeIndex,
          total: groups.length,
          onPrev: () =>
            activeIndex > 0 && openGroupDetail(groups[activeIndex - 1]),
          onNext: () =>
            activeIndex < groups.length - 1 &&
            openGroupDetail(groups[activeIndex + 1]),
        }
      : undefined;

  const onRowKeyDown = useCallback((e: React.KeyboardEvent<HTMLElement>, id: number) => {
    if (e.target !== e.currentTarget) {
      return;
    }
    const rows = Array.from(
      e.currentTarget.parentElement?.querySelectorAll<HTMLElement>(
        '[data-mrow]',
      ) ?? [],
    );
    const i = rows.indexOf(e.currentTarget);
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      rows[i + (e.key === 'ArrowDown' ? 1 : -1)]?.focus();
    } else if (e.key === 'Enter' || e.key === ' ') {
      e.preventDefault();
      const target = groups.find((g) => g.id === id);
      if (target) {
        if (selectedGroupId !== target.id) {
          flyOriginRef.current = e.currentTarget;
        }
        openGroupDetail(target);
      }
    }
  }, [groups, selectedGroupId, openGroupDetail]);

  const handleRowOpen = useCallback(
    (targetGroup: DiagnosticsErrorGroup, origin: HTMLElement) => {
      if (selectedGroupId !== targetGroup.id) {
        flyOriginRef.current = origin;
      }
      openGroupDetail(targetGroup);
    },
    [openGroupDetail, selectedGroupId],
  );

  const handleRowToggle = useCallback(
    (id: number, checked: boolean) => {
      toggleChecked(id, checked);
    },
    [toggleChecked],
  );

  const filtersActive = keyword !== '' || heatFilter !== 'all';
  const seg = (key: ErrorHeatFilter, label: string) => ({value: key, label});

  return (
    <div className={cn(layout.page, layout.pageViewport)}>
      <div className={layout.toolbar}>
        <SegmentedControl
          label={t('freqLabel')}
          value={heatFilter}
          onValueChange={(v) => {
            setHeatFilter(v as ErrorHeatFilter);
            setPage(1);
          }}
          options={[
            seg('all', t('freqAll')),
            seg('high', t('freqHigh')),
            seg('mid', t('freqMid')),
            seg('low', t('freqLow')),
          ]}
        />
        <div className={layout.toolbarSearch}>
          <SearchField
            ref={searchRef}
            label={t('searchLabel')}
            value={keywordInput}
            onValueChange={(v) => {
              setKeywordInput(v);
              if (v === '' && keyword !== '') {
                setKeyword('');
                setPage(1);
              }
            }}
            placeholder={t('keywordPlaceholder')}
            clearLabel={t('searchClear')}
            onKeyDown={(e) => {
              if (e.key === 'Enter') {
                e.preventDefault();
                commitKeyword();
              } else if (e.key === 'Escape' && keywordInput) {
                setKeywordInput('');
                if (keyword !== '') {
                  setKeyword('');
                  setPage(1);
                }
              }
            }}
          />
        </div>
        <DiagnosticsEnvClusterFilter
          environment={environment}
          onEnvironmentChange={onEnvironmentChange}
          clusterId={clusterId}
          clusterOptions={clusterOptions}
          onClusterChange={onClusterChange}
        />
        <div className={layout.toolbarRight}>
          <RetentionToolbarButton domain='error_diagnostics' />
          <Button
            type='button'
            size='sm'
            variant='secondary'
            onClick={() => void loadGroups()}
            disabled={loading}
            data-testid='errors-refresh'
          >
            <RefreshCw
              className={cn('size-3.5', loading && 'animate-spin')}
              aria-hidden
            />
            {commonT('refresh')}
          </Button>
        </div>
      </div>

      <div className={layout.split}>
        <div className={layout.listCol} data-mcols='errors'>
          <TableCard
            loading={loading}
            hasData={groups.length > 0}
            skeletonColumns={6}
            skeletonRows={6}
            error={error}
            onRetry={() => void loadGroups()}
            pagination={{
              currentPage: safePage,
              totalPages,
              pageSize: PAGE_SIZE,
              totalItems: groupTotal,
              onPageChange: setPage,
            }}
            empty={
              <EmptyState
                title={filtersActive ? t('empty') : t('emptyAll')}
                description={filtersActive ? t('emptyDesc') : t('emptyAllDesc')}
                action={
                  filtersActive ? (
                    <Button
                      type='button'
                      size='sm'
                      variant='secondary'
                      onClick={() => {
                        setKeywordInput('');
                        setKeyword('');
                        setHeatFilter('all');
                        setPage(1);
                      }}
                    >
                      {commonT('clearFilters')}
                    </Button>
                  ) : undefined
                }
              />
            }
          >
            <div className={layout.rowHead}>
              <Checkbox
                checked={
                  pageAllSelected
                    ? true
                    : pageSomeSelected
                      ? 'indeterminate'
                      : false
                }
                onCheckedChange={(v) => toggleCheckedPage(v === true)}
                aria-label={t('selectAll')}
              />
              <span>{t('columns.group')}</span>
              <span>{t('columns.exception')}</span>
              <span>{t('columns.node')}</span>
              <span>{t('columns.occurrences')}</span>
              <span>{t('columns.lastSeen')}</span>
            </div>
            <div className={layout.tableScroll}>
              {groups.map((group) => (
                <ErrorGroupRow
                  key={group.id}
                  group={group}
                  clusterEnvironment={resolveClusterEnvironment(
                    clusterOptions,
                    group.last_cluster_id,
                    group.cluster_environment,
                  )}
                  selected={selectedGroupId === group.id}
                  checked={checkedIds.has(group.id)}
                  hasMemory={groupMemoryMap.get(group.id) === true}
                  onOpen={handleRowOpen}
                  onToggle={handleRowToggle}
                  onRowKeyDown={onRowKeyDown}
                  selectLabel={t('selectGroup', {name: group.title})}
                  occurrencesLabel={t('occurrencesShort', {
                    count: group.occurrence_count,
                  })}
                  solutionLabel={tsT('hasSolution')}
                />
              ))}
            </div>
          </TableCard>

          <BatchBar
            selectedCount={checkedIds.size}
            result={deleteResult}
            onClear={() => {
              setCheckedIds(new Set());
              setDeleteResult(null);
            }}
          >
            <Button
              type='button'
              size='sm'
              variant='danger'
              disabled={deleteBusy}
              onClick={() => setDeleteOpen(true)}
              data-testid='error-group-batch-delete'
            >
              {t('actionDelete')}
            </Button>
          </BatchBar>
          <ConfirmDialog
            open={deleteOpen}
            onOpenChange={setDeleteOpen}
            title={t('deleteConfirmTitle', {count: checkedIds.size})}
            description={t('deleteConfirmDesc')}
            cancelLabel={commonT('cancel')}
            confirmLabel={t('deleteConfirmAction')}
            confirmVariant='danger'
            onConfirm={() => {
              setDeleteOpen(false);
              void runDelete();
            }}
            dialogTestId='error-group-delete-confirm'
            confirmTestId='error-group-delete-confirm-action'
          />
        </div>

        <DetailHost
          open={drawerOpen}
          hasContent={drawerGroup != null || loadingDetail}
          onOpenChange={(o) => !o && handleCloseDetail()}
          narrow={narrow}
          title={t('detailTitle')}
          meta={drawerGroup?.title}
          nav={detailNav}
          wide
          drawerWidth='w-[min(92vw,560px)]'
          flyOrigin={flyOriginRef}
          nameSlot='meta'
        >
          <ErrorGroupDetail
            key={drawerGroup?.id ?? 'pending'}
            group={drawerGroup ?? null}
            events={groupEvents}
            loading={loadingDetail}
            clusterOptions={clusterOptions}
            memoriesVersion={memoriesVersion}
            onMemoriesChanged={() => setMemoriesVersion((v) => v + 1)}
            onClose={handleCloseDetail}
          />
        </DetailHost>
      </div>
    </div>
  );
}
