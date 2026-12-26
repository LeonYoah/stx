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
import {Check} from 'lucide-react';
import {
  AnimatedCalendarClockIcon as CalendarClock,
  AnimatedPlayIcon as Play,
  AnimatedRefreshCwIcon as RefreshCw,
  AnimatedTrash2Icon as Trash2,
  AnimatedXIcon as X,
} from '@/components/icons/animated';
import {toast} from '@/lib/toast';
import {SearchField} from '@/components/arc/search-field/search-field';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {Button} from '@/components/arc/button/button';
import {useDrawerItem} from '@/components/arc/drawer/drawer';
import {Checkbox} from '@/components/arc/checkbox/checkbox';
import {EmptyState} from '@/components/arc/empty-state/empty-state';
import {Select} from '@/components/arc/select/select';
import {Tooltip} from '@/components/arc/tooltip/tooltip';
import {ConfirmDialog} from '@/components/common/layout/ConfirmDialog';
import {TableCard} from '@/components/common/layout/TableCard';
import services from '@/lib/services';
import type {
  DiagnosticsClusterOption,
  DiagnosticsInspectionFinding,
  DiagnosticsInspectionReport,
  DiagnosticsTask,
} from '@/lib/services/diagnostics';
import {cn} from '@/lib/utils';
import {
  EnvironmentBadge,
  environmentFilterToParam,
  type EnvironmentFilterValue,
} from '@/components/common/cluster/ClusterEnvironment';
import {DiagnosticsEnvClusterFilter} from '../DiagnosticsClusterFilter';
import {resolveClusterEnvironment} from '../diagnostics-env-utils';
import {PoliciesPanel} from '../policies/PoliciesPanel';
import {InspectionReportDetail} from './InspectionReportDetail';
import {InspectionCleanupSettingsDialog} from './InspectionCleanupSettingsDialog';
import {StartInspectionDialog} from './StartInspectionDialog';
import {
  inspectionStatusTone,
  isLiveInspectionStatus,
  type InspectionSeverityFilter,
  type InspectionStatusFilter,
} from './inspection-utils';
import {formatErrorDateTime} from '../errors/error-utils';
import {localizeDiagnosticsText} from '../text-utils';
import {DetailHost, useDetailNarrow} from '@/components/common/layout';
import {DirtyCloseDialog} from '@/components/common/layout';
import {NeutralChip, SoftChip, TruncatedText} from '@/components/common/layout';
import {BatchBar, usePagedSelection} from '@/components/common/layout';
import layout from '@/components/common/layout/list-detail.module.css';

const PAGE_SIZE = 10;
const AUTO_REFRESH_MS = 5000;
const AUTO_POLICIES_FETCH_SIZE = 100;

export type InspectionsView = 'records' | 'auto';

export interface InspectionsPanelProps {
  environment?: EnvironmentFilterValue;
  onEnvironmentChange?: (environment: EnvironmentFilterValue) => void;
  clusterId?: number;
  clusterOptions: DiagnosticsClusterOption[];
  reportId?: number;
  onSelectReport?: (reportId: number | null) => void;
  onClusterChange?: (clusterId: number | undefined) => void;
  view?: InspectionsView;
  onViewChange?: (view: InspectionsView) => void;
  policyId?: number;
  onSelectPolicy?: (policyId: number | null) => void;
  autoPolicyId?: number;
  onAutoPolicyFilter?: (policyId: number | null) => void;
  onOpenPolicy?: (policyId: number) => void;
  onViewPolicyRecords?: (policyId: number) => void;
  onDirtyChange?: (dirty: boolean) => void;
}

export function InspectionsPanel({
  environment = 'all',
  onEnvironmentChange,
  clusterId,
  clusterOptions,
  reportId,
  onSelectReport,
  onClusterChange,
  view = 'records',
  onViewChange,
  policyId,
  onSelectPolicy,
  autoPolicyId,
  onAutoPolicyFilter,
  onOpenPolicy,
  onViewPolicyRecords,
  onDirtyChange,
}: InspectionsPanelProps) {
  const t = useTranslations('diagnosticsCenter.inspections');
  const commonT = useTranslations('common');
  const narrow = useDetailNarrow();
  const environmentParam = environmentFilterToParam(environment);

  const [statusFilter, setStatusFilter] =
    useState<InspectionStatusFilter>('all');
  const [severityFilter, setSeverityFilter] =
    useState<InspectionSeverityFilter>('all');
  const [keywordInput, setKeywordInput] = useState('');
  const [keyword, setKeyword] = useState('');
  const searchRef = useRef<HTMLInputElement>(null);
  const [page, setPage] = useState(1);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [reports, setReports] = useState<DiagnosticsInspectionReport[]>([]);
  const [reportTotal, setReportTotal] = useState(0);
  const [policyNames, setPolicyNames] = useState<Map<number, string>>(
    new Map(),
  );
  const [policiesDirty, setPoliciesDirty] = useState(false);
  const [pendingView, setPendingView] = useState<InspectionsView | null>(null);

  const [selectedReportId, setSelectedReportId] = useState<number | null>(
    reportId ?? null,
  );
  const [loadingDetail, setLoadingDetail] = useState(false);
  const [selectedReport, setSelectedReport] =
    useState<DiagnosticsInspectionReport | null>(null);
  const [findings, setFindings] = useState<DiagnosticsInspectionFinding[]>([]);
  const [bundleTask, setBundleTask] = useState<DiagnosticsTask | null>(null);
  const [startDialogOpen, setStartDialogOpen] = useState(false);
  const [cleanupSettingsOpen, setCleanupSettingsOpen] = useState(false);
  const pageIds = useMemo(() => reports.map((r) => r.id), [reports]);
  const {
    ids: selectedIds,
    setIds: setSelectedIds,
    toggle: toggleSelect,
    togglePage: toggleSelectAllPage,
    pageAllSelected,
    pageSomeSelected,
  } = usePagedSelection(pageIds);
  const [batchBusy, setBatchBusy] = useState(false);
  const [deleteConfirmOpen, setDeleteConfirmOpen] = useState(false);
  const [batchResult, setBatchResult] = useState<{
    deleted: number;
    skipped: number;
  } | null>(null);
  const reportsRequestIdRef = useRef(0);
  const detailRequestIdRef = useRef(0);

  const drawerOpen = selectedReportId !== null;
  const drawerReport = useDrawerItem(selectedReport);

  const clearSelectedReportDetail = useCallback(() => {
    detailRequestIdRef.current += 1;
    setLoadingDetail(false);
    setSelectedReport(null);
    setFindings([]);
    setBundleTask(null);
  }, []);

  const loadReports = useCallback(
    async (options?: {silent?: boolean}) => {
      const requestId = reportsRequestIdRef.current + 1;
      reportsRequestIdRef.current = requestId;
      if (!options?.silent) {
        setLoading(true);
      }
      try {
        const result = await services.diagnostics.getInspectionReportsSafe({
          cluster_id: clusterId,
          environment: environmentParam,
          status: statusFilter !== 'all' ? statusFilter : undefined,
          severity: severityFilter !== 'all' ? severityFilter : undefined,
          auto_policy_id: autoPolicyId,
          keyword: keyword || undefined,
          page,
          page_size: PAGE_SIZE,
        });
        if (reportsRequestIdRef.current !== requestId) {
          return;
        }
        if (!result.success || !result.data) {
          if (options?.silent) {
            return;
          }
          setError(result.error || t('loadReportsError'));
          setReports([]);
          setReportTotal(0);
          return;
        }
        setError(null);
        setReports(result.data.items || []);
        setReportTotal(result.data.total || 0);
      } finally {
        if (reportsRequestIdRef.current === requestId) {
          setLoading(false);
        }
      }
    },
    [
      autoPolicyId,
      clusterId,
      environmentParam,
      keyword,
      page,
      severityFilter,
      statusFilter,
      t,
    ],
  );

  const loadReportDetail = useCallback(
    async (targetReportId: number, options?: {silent?: boolean}) => {
      const requestId = detailRequestIdRef.current + 1;
      detailRequestIdRef.current = requestId;
      if (!options?.silent) {
        setLoadingDetail(true);
      }
      try {
        const result =
          await services.diagnostics.getInspectionReportDetailSafe(
            targetReportId,
          );
        if (detailRequestIdRef.current !== requestId) {
          return;
        }
        if (!result.success || !result.data) {
          toast.error(result.error || t('loadDetailError'));
          return;
        }
        setSelectedReport(result.data.report);
        setFindings(result.data.findings || []);
        setBundleTask(result.data.related_diagnostic_task || null);
      } finally {
        if (detailRequestIdRef.current === requestId) {
          setLoadingDetail(false);
        }
      }
    },
    [t],
  );

  useEffect(() => {
    void loadReports();
  }, [loadReports]);

  useEffect(() => {
    setPage(1);
  }, [clusterId, environmentParam]);

  useEffect(() => {
    let active = true;
    void services.diagnostics
      .listAutoPoliciesSafe({
        page_size: AUTO_POLICIES_FETCH_SIZE,
        environment: environmentParam,
      })
      .then((result) => {
        if (!active || !result.success || !result.data) {
          return;
        }
        setPolicyNames(
          new Map(
            (result.data.items || []).map((policy) => [
              policy.id,
              policy.name,
            ]),
          ),
        );
      });
    return () => {
      active = false;
    };
  }, [environmentParam]);

  useEffect(() => {
    onDirtyChange?.(policiesDirty);
  }, [policiesDirty, onDirtyChange]);

  const reportPoliciesDirty = useCallback((dirty: boolean) => {
    setPoliciesDirty(dirty);
  }, []);

  const requestView = useCallback(
    (next: InspectionsView) => {
      if (next === view) {
        return;
      }
      if (policiesDirty) {
        setPendingView(next);
        return;
      }
      onViewChange?.(next);
    },
    [view, policiesDirty, onViewChange],
  );

  const commitPendingView = useCallback(() => {
    const target = pendingView;
    setPendingView(null);
    setPoliciesDirty(false);
    if (target) {
      onViewChange?.(target);
    }
  }, [pendingView, onViewChange]);

  useEffect(() => {
    if (reportId) {
      setSelectedReportId(reportId);
      if (selectedReport?.id !== reportId) {
        void loadReportDetail(reportId);
      }
    }
  }, [reportId, selectedReport?.id, loadReportDetail]);

  const hasLiveReports = useMemo(
    () => reports.some((r) => isLiveInspectionStatus(r.status)),
    [reports],
  );
  useEffect(() => {
    if (!hasLiveReports) {
      return;
    }
    const timer = setInterval(() => {
      void loadReports({silent: true});
    }, AUTO_REFRESH_MS);
    return () => clearInterval(timer);
  }, [hasLiveReports, loadReports]);

  const detailIsLive = selectedReport
    ? isLiveInspectionStatus(selectedReport.status)
    : false;
  useEffect(() => {
    if (!detailIsLive || selectedReportId == null) {
      return;
    }
    const id = selectedReportId;
    const timer = setInterval(() => {
      void loadReportDetail(id, {silent: true});
    }, AUTO_REFRESH_MS);
    return () => clearInterval(timer);
  }, [detailIsLive, selectedReportId, loadReportDetail]);

  const openReportDetail = useCallback(
    (report: DiagnosticsInspectionReport) => {
      setSelectedReportId(report.id);
      setSelectedReport(report);
      onSelectReport?.(report.id);
      void loadReportDetail(report.id);
    },
    [loadReportDetail, onSelectReport],
  );

  const handleCloseDetail = useCallback(() => {
    setSelectedReportId(null);
    clearSelectedReportDetail();
    onSelectReport?.(null);
  }, [clearSelectedReportDetail, onSelectReport]);

  const handleInspectionStarted = useCallback(
    (result: {
      report: DiagnosticsInspectionReport;
      findings: DiagnosticsInspectionFinding[];
      task: DiagnosticsTask | null;
    }) => {
      setPage(1);
      void loadReports();
      setSelectedReportId(result.report.id);
      setSelectedReport(result.report);
      setFindings(result.findings);
      setBundleTask(result.task);
      onSelectReport?.(result.report.id);
    },
    [loadReports, onSelectReport],
  );

  const runBatchDelete = useCallback(async () => {
    const ids = Array.from(selectedIds);
    if (ids.length === 0 || batchBusy) {
      return;
    }
    setBatchBusy(true);
    try {
      const result =
        await services.diagnostics.batchDeleteInspectionReportsSafe(ids);
      if (!result.success || !result.data) {
        toast.error(result.error || t('batchDeleteError'));
        return;
      }
      const {deleted, skipped, results} = result.data;
      const deletedIds = new Set(
        (results || [])
          .filter((item) => item.result === 'deleted')
          .map((item) => item.id),
      );
      if (selectedReportId != null && deletedIds.has(selectedReportId)) {
        handleCloseDetail();
      }
      setSelectedIds(new Set());
      setBatchResult({deleted, skipped});
      if (skipped > 0) {
        toast.warning(
          t('batchDeletePartial', {deleted, skipped}),
        );
      } else {
        toast.success(t('batchDeleteSuccess', {count: deleted}));
      }
      setPage(1);
      void loadReports();
    } finally {
      setBatchBusy(false);
    }
  }, [
    batchBusy,
    handleCloseDetail,
    loadReports,
    selectedIds,
    selectedReportId,
    t,
  ]);

  const totalPages = Math.max(1, Math.ceil(reportTotal / PAGE_SIZE));
  const safePage = Math.min(page, totalPages);

  const activeIndex = selectedReport
    ? reports.findIndex((r) => r.id === selectedReport.id)
    : -1;
  const detailNav =
    selectedReport && activeIndex >= 0
      ? {
          index: activeIndex,
          total: reports.length,
          onPrev: () =>
            activeIndex > 0 && openReportDetail(reports[activeIndex - 1]),
          onNext: () =>
            activeIndex < reports.length - 1 &&
            openReportDetail(reports[activeIndex + 1]),
        }
      : undefined;

  const onRowKeyDown = (
    e: React.KeyboardEvent<HTMLElement>,
    id: number,
  ) => {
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
      const target = reports.find((r) => r.id === id);
      if (target) {
        openReportDetail(target);
      }
    }
  };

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

  const filtersActive =
    statusFilter !== 'all' ||
    severityFilter !== 'all' ||
    autoPolicyId != null ||
    keyword !== '';
  const resetAllFilters = useCallback(() => {
    setStatusFilter('all');
    setSeverityFilter('all');
    setKeywordInput('');
    setKeyword('');
    onAutoPolicyFilter?.(null);
    setPage(1);
  }, [onAutoPolicyFilter]);

  const policyLabel = useCallback(
    (id: number) => policyNames.get(id) ?? `#${id}`,
    [policyNames],
  );

  const viewSwitch = (
    <SegmentedControl
      label={t('viewLabel')}
      value={view}
      onValueChange={(v) => requestView(v as InspectionsView)}
      layoutGroup='diagnostics-view'
      options={[
        {value: 'records', label: t('viewRecords')},
        {value: 'auto', label: t('viewAuto')},
      ]}
    />
  );

  const startButton = (
    <Button
      type='button'
      size='sm'
      onClick={() => setStartDialogOpen(true)}
      disabled={!clusterId}
      data-testid='inspection-start'
    >
      <Play className='size-3.5 fill-current' aria-hidden />
      {t('startInspection')}
    </Button>
  );

  if (view === 'auto') {
    return (
      <>
        <PoliciesPanel
          environment={environment}
          onEnvironmentChange={onEnvironmentChange}
          clusterId={clusterId}
          clusterOptions={clusterOptions}
          onDirtyChange={reportPoliciesDirty}
          viewSwitch={viewSwitch}
          focusPolicyId={policyId}
          onSelectPolicy={onSelectPolicy}
          onViewRecords={onViewPolicyRecords}
          onClusterChange={onClusterChange}
        />
        <DirtyCloseDialog
          open={pendingView !== null}
          onDiscard={commitPendingView}
          onKeepEditing={() => setPendingView(null)}
        />
      </>
    );
  }

  return (
    <div className={cn(layout.page, layout.pageViewport)}>
      <div className={layout.toolbar}>
        {viewSwitch}
        <div className={cn(layout.filterCtrl, layout.filterWsm)}>
          <Select
            label={t('filters.status')}
            value={statusFilter}
            onValueChange={(v) => {
              setStatusFilter(v as InspectionStatusFilter);
              setPage(1);
            }}
            displayValue={
              statusFilter === 'all' ? t('filters.status') : undefined
            }
            options={[
              {value: 'all', label: t('statusAll')},
              {value: 'failed', label: t('status.failed')},
              {value: 'completed', label: t('status.completed')},
              {value: 'running', label: t('status.running')},
              {value: 'pending', label: t('status.pending')},
            ]}
          />
        </div>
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
        <div className={cn(layout.filterCtrl, layout.filterWsm)}>
          <Select
            label={t('filters.severity')}
            value={severityFilter}
            onValueChange={(v) => {
              setSeverityFilter(v as InspectionSeverityFilter);
              setPage(1);
            }}
            displayValue={
              severityFilter === 'all' ? t('filters.severity') : undefined
            }
            options={[
              {value: 'all', label: t('filters.allSeverities')},
              {value: 'critical', label: t('severity.critical')},
              {value: 'warning', label: t('severity.warning')},
              {value: 'info', label: t('severity.info')},
            ]}
          />
        </div>
        <DiagnosticsEnvClusterFilter
          environment={environment}
          onEnvironmentChange={onEnvironmentChange}
          clusterId={clusterId}
          clusterOptions={clusterOptions}
          onClusterChange={onClusterChange}
        />
        {autoPolicyId ? (
          <SoftChip tone='blue' className='gap-1'>
            {t('policyFilterChip', {name: policyLabel(autoPolicyId)})}
            <button
              type='button'
              aria-label={commonT('clearFilters')}
              className='inline-flex items-center'
              onClick={() => onAutoPolicyFilter?.(null)}
              data-testid='inspection-policy-filter-clear'
            >
              <X className='size-3.5' aria-hidden />
            </button>
          </SoftChip>
        ) : null}
        {filtersActive ? (
          <Button
            type='button'
            size='sm'
            variant='ghost'
            onClick={resetAllFilters}
          >
            <X className='size-3.5' aria-hidden />
            {t('resetFilters')}
          </Button>
        ) : null}
        <div className={layout.toolbarRight}>
          {clusterId ? (
            startButton
          ) : (
            <Tooltip content={t('selectClusterFirst')}>
              <span className='inline-flex'>{startButton}</span>
            </Tooltip>
          )}
          <Tooltip content={t('cleanupSettings.title')}>
            <Button
              type='button'
              size='sm'
              variant='secondary'
              iconOnly
              aria-label={t('cleanupSettings.title')}
              onClick={() => setCleanupSettingsOpen(true)}
              data-testid='inspection-cleanup-settings'
            >
              <CalendarClock className='size-3.5' aria-hidden />
            </Button>
          </Tooltip>
          <Button
            type='button'
            size='sm'
            variant='secondary'
            onClick={() => void loadReports()}
            disabled={loading}
            data-testid='inspections-refresh'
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
        <div className={layout.listCol} data-mcols='inspections'>
          <TableCard
            loading={loading}
            hasData={reports.length > 0}
            skeletonColumns={6}
            skeletonRows={6}
            error={error}
            onRetry={() => void loadReports()}
            pagination={{
              currentPage: safePage,
              totalPages,
              pageSize: PAGE_SIZE,
              totalItems: reportTotal,
              onPageChange: setPage,
            }}
            empty={
              <EmptyState
                title={filtersActive ? t('empty') : t('emptyAll')}
                description={
                  filtersActive ? t('emptyDesc') : t('emptyAllDesc')
                }
                action={
                  filtersActive ? (
                    <Button
                      type='button'
                      size='sm'
                      variant='secondary'
                      onClick={resetAllFilters}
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
                onCheckedChange={(v) => toggleSelectAllPage(v === true)}
                aria-label={t('selectAll')}
              />
              <span>{t('columns.id')}</span>
              <span>{t('columns.trigger')}</span>
              <span>{t('columns.status')}</span>
              <span>{t('columns.findings')}</span>
              <span>{t('columns.lookback')}</span>
              <span>{t('columns.finishedAt')}</span>
            </div>
            <div className={layout.tableScroll}>
              {reports.map((report) => (
                <div
                  key={report.id}
                  data-mrow={report.id}
                  data-testid={`inspection-row-${report.id}`}
                  role='button'
                  tabIndex={0}
                  onClick={(e) => {
                    if (
                      (e.target as HTMLElement).closest(
                        'button, a, input, select, [role="menu"], [role="checkbox"]',
                      )
                    ) {
                      return;
                    }
                    openReportDetail(report);
                  }}
                  onKeyDown={(e) => onRowKeyDown(e, report.id)}
                  className={cn(
                    layout.row,
                    selectedReportId === report.id && layout.rowActive,
                  )}
                >
                  <Checkbox
                    checked={selectedIds.has(report.id)}
                    onCheckedChange={(v) =>
                      toggleSelect(report.id, v === true)
                    }
                    aria-label={t('selectRow', {id: report.id})}
                    data-testid={`inspection-select-${report.id}`}
                  />
                  <span className={cn(layout.sub, 'font-mono')}>
                    #{report.id}
                  </span>
                  {report.trigger_source === 'auto' && report.auto_policy_id ? (
                    <button
                      type='button'
                      className={cn(layout.chipBtn, 'min-w-0 max-w-full')}
                      onClick={(e) => {
                        e.stopPropagation();
                        onOpenPolicy?.(report.auto_policy_id as number);
                      }}
                      data-testid={`inspection-auto-chip-${report.id}`}
                    >
                      <SoftChip tone='blue' truncate>
                        {t('trigger.autoChip', {
                          name: policyLabel(report.auto_policy_id),
                        })}
                      </SoftChip>
                    </button>
                  ) : (
                    <NeutralChip>
                      {t(`trigger.${report.trigger_source}`)}
                    </NeutralChip>
                  )}
                  <SoftChip tone={inspectionStatusTone(report.status)}>
                    {t(`status.${report.status}`)}
                  </SoftChip>
                  <div className={layout.rowName}>
                    <div className={layout.rowNameInline}>
                      <TruncatedText
                        text={
                          report.status === 'completed' &&
                          report.finding_total === 0
                            ? t('evidence.zeroShort')
                            : localizeDiagnosticsText(report.summary) ||
                              t('summaryFallback')
                        }
                        className={layout.name}
                      />
                      <EnvironmentBadge
                        environment={resolveClusterEnvironment(
                          clusterOptions,
                          report.cluster_id,
                          report.cluster_environment,
                        )}
                      />
                    </div>
                    <span className={layout.sub}>
                      <span className='inline-flex flex-wrap items-center gap-1.5'>
                        {report.critical_count > 0 ? (
                          <SoftChip tone='rose'>
                            {t('findingCount.critical', {
                              count: report.critical_count,
                            })}
                          </SoftChip>
                        ) : null}
                        {report.warning_count > 0 ? (
                          <SoftChip tone='amber'>
                            {t('findingCount.warning', {
                              count: report.warning_count,
                            })}
                          </SoftChip>
                        ) : null}
                        {report.info_count > 0 ? (
                          <SoftChip tone='blue'>
                            {t('findingCount.info', {
                              count: report.info_count,
                            })}
                          </SoftChip>
                        ) : null}
                        {report.status === 'completed' &&
                        report.finding_total === 0 ? (
                          <span className='inline-flex items-center gap-1 text-muted-foreground'>
                            <Check className='size-3.5' aria-hidden />
                            {t('evidence.zeroShort')}
                          </span>
                        ) : null}
                      </span>
                    </span>
                  </div>
                  <span
                    className={cn(layout.sub, 'whitespace-nowrap font-mono')}
                  >
                    {t('lookbackValue', {
                      minutes: report.lookback_minutes || 30,
                    })}
                  </span>
                  <span
                    className={cn(layout.sub, 'whitespace-nowrap font-mono')}
                  >
                    {formatErrorDateTime(
                      report.finished_at || report.created_at,
                    )}
                  </span>
                </div>
              ))}
            </div>
          </TableCard>

          <BatchBar
            selectedCount={selectedIds.size}
            busy={batchBusy}
            result={
              batchResult
                ? t('batchDeleteResult', {
                    deleted: batchResult.deleted,
                    skipped: batchResult.skipped,
                  })
                : null
            }
            onClear={() => {
              setSelectedIds(new Set());
              setBatchResult(null);
            }}
          >
            <Button
              type='button'
              size='sm'
              variant='secondary'
              disabled={batchBusy}
              onClick={() => setDeleteConfirmOpen(true)}
              data-testid='inspection-batch-delete'
            >
              <Trash2 className='size-3.5' aria-hidden />
              {commonT('delete')}
            </Button>
          </BatchBar>
        </div>

        <DetailHost
          open={drawerOpen}
          hasContent={drawerReport != null || loadingDetail}
          onOpenChange={(o) => !o && handleCloseDetail()}
          narrow={narrow}
          title={t('detailTitle')}
          meta={
            drawerReport
              ? t('evidence.reportNumber', {id: drawerReport.id})
              : undefined
          }
          nav={detailNav}
          wide
          drawerWidth='w-[min(92vw,640px)]'
        >
          <InspectionReportDetail
            key={drawerReport?.id ?? 'pending'}
            report={drawerReport ?? null}
            findings={findings}
            bundleTask={bundleTask}
            loading={loadingDetail}
            clusterOptions={clusterOptions}
            onBundleTaskChange={setBundleTask}
          />
        </DetailHost>
      </div>

      <StartInspectionDialog
        clusterId={clusterId}
        clusterOption={
          clusterId
            ? clusterOptions.find((item) => item.cluster_id === clusterId) ??
              null
            : null
        }
        open={startDialogOpen}
        onOpenChange={setStartDialogOpen}
        onStarted={handleInspectionStarted}
      />

      <InspectionCleanupSettingsDialog
        open={cleanupSettingsOpen}
        onOpenChange={setCleanupSettingsOpen}
      />

      <ConfirmDialog
        open={deleteConfirmOpen}
        onOpenChange={setDeleteConfirmOpen}
        title={t('batchDeleteConfirmTitle')}
        description={t('batchDeleteConfirmDesc', {count: selectedIds.size})}
        cancelLabel={commonT('cancel')}
        confirmLabel={commonT('delete')}
        confirmVariant='danger'
        loading={batchBusy}
        confirmTestId='inspection-batch-delete-confirm'
        onConfirm={async () => {
          setDeleteConfirmOpen(false);
          await runBatchDelete();
        }}
      />

      <DirtyCloseDialog
        open={pendingView !== null}
        onDiscard={commitPendingView}
        onKeepEditing={() => setPendingView(null)}
      />
    </div>
  );
}
