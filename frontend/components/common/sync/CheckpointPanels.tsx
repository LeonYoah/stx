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

import {MonacoEditor} from '@/components/common/monaco';
import Link from 'next/link';
import {useCallback, useEffect, useMemo, useState, type ReactNode} from 'react';
import {useLocale, useTranslations} from 'next-intl';
import {SourceMetadataPanel} from './job-detail/SourceMetadataPanel';
import {jobWorkbenchHref} from './job-table/job-table-format';
import {
  CheckCheck,
  ChevronRight,
  Database,
  FileCode,
  HardDrive,
  Loader2,
  Minus,
  Plus,
  TriangleAlert,
  Zap,
} from 'lucide-react';
import {
  AnimatedActivityIcon as Activity,
  AnimatedClock3Icon as Clock3,
  AnimatedEyeIcon as Eye,
  AnimatedLayersIcon as Layers,
  AnimatedRefreshCwIcon as RefreshCw,
  AnimatedRotateCcwIcon as RotateCcw,
  AnimatedSparklesIcon as Sparkles,
  AnimatedTerminalIcon as Terminal,
} from '@/components/icons/animated';
import {Badge} from '@/components/ui/badge';
import {Button} from '@/components/ui/button';
import {Input} from '@/components/ui/input';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import {toast} from '@/lib/toast';
import services from '@/lib/services';
import {
  Dialog,
  DialogContent,
} from '@/components/arc/dialog/dialog';
import {ScrollArea} from '@/components/ui/scroll-area';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import {Tabs, TabsContent, TabsList, TabsTrigger} from '@/components/arc/tabs/tabs';
import {Tooltip, TooltipContent, TooltipTrigger} from '@/components/ui/tooltip';
import {PreviewDataTable} from './PreviewDataTable';
import {
  HelpPopover,
  TableLoadingBar,
  TruncatedText,
} from '@/components/common/layout';
import {
  ResizablePanel,
  ResizablePanels,
} from '@/components/arc/resizable-panels/resizable-panels';
import {cn} from '@/lib/utils';
import {
  StudioTable,
  StudioTableEmpty,
  StudioTableFooter,
} from './StudioDataTable';
import type {
  RuntimeStorageCheckpointInspectResult,
  RuntimeStorageListItem,
} from '@/lib/services/cluster/types';
import type {
  SyncCheckpointSnapshot,
  SyncJobSummary,
  SyncPreviewDataset,
  SyncPreviewSchemaChange,
  SyncPreviewSnapshot,
} from '@/lib/services/sync';
import {
  buildCheckpointActionViewModels,
  buildCheckpointInspectSummary,
  buildCheckpointSubtaskRows,
  extractCheckpointFileIdentity,
  formatCellValue,
  formatCheckpointFieldValue,
  formatSizeBytes,
  getCheckpointEnumBadgeClass,
  summarizeCheckpointSourceState,
  summarizeCheckpointSubtaskMetrics,
} from './sync-studio-utils';
import {formatDateTimeTz} from '@/lib/timezone';
import {CopyButton} from '@/components/arc/copy-button/copy-button';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {supportsAppMasterHttpV2} from '@/lib/seatunnel-version';
import {isCheckpointTerminalStatus} from '@/lib/sync-snapshots';
import {checkpointStatusLabelKey, engineEventLabelKey} from './event-copy';

export function renderCheckpointFieldValue(
  key: string,
  value: unknown,
  formatStatus?: (value: string) => string,
): ReactNode {
  if (typeof value === 'string') {
    if (/status/i.test(key)) {
      const isCompleted = /completed/i.test(value);
      const isFailed = /failed/i.test(value);
      const isInProgress = /progress|saving/i.test(value);

      return (
        <Badge
          variant='outline'
          className={cn(
            'inline-flex items-center gap-1.5 rounded-sm border px-2 py-0.5 text-[11px] font-medium tracking-tight',
            getCheckpointEnumBadgeClass(value, 'status'),
          )}
        >
          <span
            className={cn(
              'size-1.5 rounded-full',
              isCompleted && 'bg-emerald-500 shadow-xs shadow-emerald-500/50',
              isFailed && 'bg-destructive shadow-xs shadow-destructive/50',
              isInProgress && 'bg-blue-500 animate-pulse',
              !isCompleted &&
                !isFailed &&
                !isInProgress &&
                'bg-muted-foreground',
            )}
          />
          <span>{formatStatus ? formatStatus(value) : value}</span>
        </Badge>
      );
    }
    if (/checkpointType/i.test(key)) {
      return (
        <Badge
          variant='outline'
          className={cn(
            'rounded-sm border px-2 py-0.5 text-[11px] font-mono',
            getCheckpointEnumBadgeClass(value, 'checkpointType'),
          )}
        >
          {value}
        </Badge>
      );
    }
  }
  if (typeof value === 'boolean') {
    return (
      <Badge
        variant='outline'
        className={cn(
          'rounded-sm border px-2 py-0.5 text-[11px] font-mono',
          getCheckpointEnumBadgeClass(value, 'boolean'),
        )}
      >
        {value ? 'true' : 'false'}
      </Badge>
    );
  }
  return (
    <span className='break-all font-mono text-xs'>
      {formatCheckpointFieldValue(key, value)}
    </span>
  );
}

const PREVIEW_DATASET_SHARE_KEY = 'stx.studio.preview.datasetsShare';

function readPreviewDatasetShare(): number {
  if (typeof window === 'undefined') {
    return 24;
  }
  const raw = Number(window.sessionStorage.getItem(PREVIEW_DATASET_SHARE_KEY));
  if (!Number.isFinite(raw) || raw < 12 || raw > 60) {
    return 24;
  }
  return raw;
}

function rememberPreviewDatasetShare(sizes: number[]) {
  const share = sizes[0];
  if (typeof window === 'undefined' || share === undefined || share < 12 || share > 60) {
    return;
  }
  window.sessionStorage.setItem(PREVIEW_DATASET_SHARE_KEY, String(Math.round(share)));
}

function diffPreviewSchemaColumns(change: SyncPreviewSchemaChange) {
  const before = Array.isArray(change.before_columns) ? change.before_columns : [];
  const after = Array.isArray(change.after_columns) ? change.after_columns : [];
  if (before.length === 0 && after.length === 0) {
    return {added: [] as string[], dropped: [] as string[]};
  }
  const beforeSet = new Set(before);
  const afterSet = new Set(after);
  return {
    added: before.length > 0 ? after.filter((col) => !beforeSet.has(col)) : [],
    dropped: after.length > 0 ? before.filter((col) => !afterSet.has(col)) : [],
  };
}

export function PreviewWorkspacePanel({
  job,
  previewSnapshot,
  datasets,
  selectedDatasetName,
  loading,
  monacoTheme,
  onSelectDataset,
}: {
  job: SyncJobSummary | null;
  previewSnapshot: SyncPreviewSnapshot | null;
  datasets: SyncPreviewDataset[];
  selectedDatasetName: string;
  loading?: boolean;
  monacoTheme: string;
  onSelectDataset: (name: string) => void;
}) {
  const t = useTranslations('workbenchStudio');
  const [previewScriptOpen, setPreviewScriptOpen] = useState(false);
  const [warningsExpandedJobId, setWarningsExpandedJobId] = useState<number | null>(null);
  const [viewOverride, setViewOverride] = useState<{
    jobId: number;
    dataset: string;
    view: 'data' | 'ddl';
  } | null>(null);
  const [datasetShare] = useState(readPreviewDatasetShare);

  if (!job) {
    return (
      <StudioTable label={t('preview')}>
        <StudioTableEmpty>{t('noPreviewJobs')}</StudioTableEmpty>
      </StudioTable>
    );
  }
  const activeDataset =
    datasets.find((dataset) => dataset.name === selectedDatasetName) ||
    datasets[0] ||
    null;
  const columns = activeDataset?.columns || [];
  const rows = (activeDataset?.rows || []) as Array<Record<string, unknown>>;
  const activeRowCount = activeDataset?.total ?? rows.length;
  const schemaChanges = activeDataset?.schema_changes || [];
  const schemaChangeCount =
    activeDataset?.schema_change_count ?? schemaChanges.length;
  const schemaMismatchCount = activeDataset?.schema_mismatch_count ?? 0;
  const hasSchemaChanges = schemaChangeCount > 0 || schemaChanges.length > 0;
  const isLoadingDdl =
    Boolean(loading) && schemaChangeCount > 0 && schemaChanges.length === 0;
  const activeDatasetName = activeDataset?.name || '';
  const warningsExpanded = warningsExpandedJobId === job.id;
  const resolvedView: 'data' | 'ddl' = !hasSchemaChanges
    ? 'data'
    : viewOverride &&
        viewOverride.jobId === job.id &&
        viewOverride.dataset === activeDatasetName
      ? viewOverride.view
      : activeRowCount === 0 && hasSchemaChanges
        ? 'ddl'
        : 'data';
  const warnings = (previewSnapshot?.warnings || []).filter(
    (item) => typeof item === 'string' && item.trim().length > 0,
  );
  const previewContent =
    typeof previewSnapshot?.injected_script === 'string' &&
    previewSnapshot.injected_script
      ? previewSnapshot.injected_script
      : '';
  const previewContentFormat =
    typeof previewSnapshot?.content_format === 'string' &&
    previewSnapshot.content_format
      ? previewSnapshot.content_format
      : 'hocon';
  const previewEmptyMessage =
    previewSnapshot?.empty_reason === 'preview_not_ready'
      ? t('preparingPreview')
      : hasSchemaChanges
        ? t('previewDdlEmptyDataFallback')
        : t('noPreviewDataFallback');

  return (
    <div className='studio-preview-split'>
      <ResizablePanels
        label={t('preview')}
        onLayoutChange={rememberPreviewDatasetShare}
      >
      <ResizablePanel
        id='preview-datasets'
        label={t('tableTabs')}
        defaultSize={datasetShare}
        minSize={148}
        maxSize={420}
        collapsible
      >
      <div className='studio-preview-split__datasets h-full px-2 py-2'>
        <div className='mb-2 shrink-0 px-1 text-xs font-medium text-muted-foreground'>
          {t('tableTabs')}
        </div>
        <ScrollArea className='min-h-0 flex-1'>
          <div className='space-y-0.5 pr-1'>
            {datasets.length > 0 ? (
              datasets.map((dataset) => {
                const datasetDdlCount =
                  dataset.schema_change_count ??
                  (dataset.schema_changes || []).length;
                const datasetMismatchCount = dataset.schema_mismatch_count ?? 0;
                return (
                  <Tooltip key={dataset.name}>
                    <TooltipTrigger asChild>
                      <button
                        type='button'
                        className='studio-preview-split__dataset'
                        data-selected={
                          dataset.name === activeDataset?.name ? 'true' : undefined
                        }
                        onClick={() => onSelectDataset(dataset.name)}
                      >
                        <span className='w-0 flex-1 truncate'>{dataset.name}</span>
                        <span className='flex shrink-0 items-center gap-1'>
                          {datasetMismatchCount > 0 ? (
                            <TriangleAlert
                              className='h-3 w-3 shrink-0 text-amber-600 dark:text-amber-400'
                              aria-label={t('previewSchemaMismatchBadge', {
                                count: datasetMismatchCount,
                              })}
                            />
                          ) : null}
                          {datasetDdlCount > 0 ? (
                            <span className='rounded bg-amber-500/15 px-1 py-0.5 font-sans text-xs leading-4 text-amber-700 tabular-nums dark:text-amber-300'>
                              {t('previewDdlBadgeCount', {
                                count: datasetDdlCount,
                              })}
                            </span>
                          ) : null}
                          <span className='min-w-5 text-right font-sans text-xs text-foreground/80 tabular-nums'>
                            {dataset.total ?? (dataset.rows || []).length}
                          </span>
                        </span>
                      </button>
                    </TooltipTrigger>
                    <TooltipContent
                      side='right'
                      className='max-w-[480px] break-all'
                    >
                      {dataset.name}
                    </TooltipContent>
                  </Tooltip>
                );
              })
            ) : (
              <div className='px-2 py-2 text-xs text-muted-foreground'>
                {t('noDatasets')}
              </div>
            )}
          </div>
        </ScrollArea>
      </div>
      </ResizablePanel>
      <ResizablePanel
        id='preview-table'
        label={t('dataTable')}
        defaultSize={Math.max(100 - datasetShare, 40)}
        minSize={240}
      >
      <StudioTable label={t('dataTable')} busy={Boolean(loading)}>
        <div className='flex min-h-8 shrink-0 flex-wrap items-center justify-between gap-2 border-b border-border/60 px-3 py-1'>
          <div className='flex min-w-0 flex-wrap items-center gap-2'>
            <span className='min-w-0 truncate text-xs font-medium'>
              {activeDataset?.name || t('dataTable')}
            </span>
            {hasSchemaChanges ? (
              <SegmentedControl
                className='shrink-0'
                label={t('previewViewSwitch')}
                value={resolvedView}
                onValueChange={(next) =>
                  setViewOverride({
                    jobId: job.id,
                    dataset: activeDatasetName,
                    view: next === 'ddl' ? 'ddl' : 'data',
                  })
                }
                options={[
                  {
                    value: 'data',
                    label: t('previewTabData'),
                    testId: 'preview-view-data',
                    accessory: (
                      <span className='ml-1 min-w-4 font-sans text-xs text-foreground/80 tabular-nums'>
                        {activeRowCount}
                      </span>
                    ),
                  },
                  {
                    value: 'ddl',
                    label: t('previewTabDdl'),
                    testId: 'preview-view-ddl',
                    accessory: (
                      <span className='ml-1 min-w-4 font-sans text-xs text-foreground/80 tabular-nums'>
                        {schemaChangeCount}
                      </span>
                    ),
                  },
                ]}
              />
            ) : null}
          </div>
          <div className='flex shrink-0 items-center gap-1'>
            {warnings.length > 0 ? (
              <Button
                size='sm'
                variant='ghost'
                aria-expanded={warningsExpanded}
                className='h-7 gap-1 px-2 text-xs text-amber-700 hover:text-amber-800 dark:text-amber-300 dark:hover:text-amber-200'
                onClick={() =>
                  setWarningsExpandedJobId((prev) =>
                    prev === job.id ? null : job.id,
                  )
                }
              >
                <TriangleAlert className='h-3.5 w-3.5 shrink-0' />
                <span>{t('previewWarningsButton', {count: warnings.length})}</span>
              </Button>
            ) : null}
            {previewContent ? (
              <Button
                size='sm'
                variant='ghost'
                className='h-7 px-2 text-xs text-muted-foreground hover:text-foreground'
                onClick={() => setPreviewScriptOpen(true)}
              >
                {t('injectedScript')}
              </Button>
            ) : null}
          </div>
        </div>
        {warningsExpanded && warnings.length > 0 ? (
          <div className='shrink-0 space-y-1 border-b border-amber-500/20 bg-amber-500/5 px-3 py-2 text-xs text-amber-800 dark:text-amber-300'>
            {warnings.map((warning, index) => (
              <div key={`${warning}-${index}`} className='flex items-start gap-1.5'>
                <TriangleAlert className='mt-0.5 h-3.5 w-3.5 shrink-0' />
                <span className='min-w-0 break-words'>{warning}</span>
              </div>
            ))}
          </div>
        ) : null}
        <TableLoadingBar loading={Boolean(loading)} />
        {resolvedView === 'data' && schemaMismatchCount > 0 ? (
          <div className='shrink-0 flex items-start gap-1.5 border-b border-amber-500/20 bg-amber-500/5 px-3 py-1.5 text-xs text-amber-800 dark:text-amber-300'>
            <TriangleAlert className='mt-0.5 h-3.5 w-3.5 shrink-0' aria-hidden='true' />
            <span className='min-w-0 break-words'>
              {t('previewSchemaMismatchBanner', {count: schemaMismatchCount})}
            </span>
          </div>
        ) : null}
        {resolvedView === 'ddl' ? (
          schemaChanges.length > 0 ? (
            <div className='min-h-0 flex-1 overflow-auto'>
              <div className='divide-y divide-border/60'>
                {schemaChanges.map((change) => {
                  const diff = diffPreviewSchemaColumns(change);
                  return (
                    <div
                      key={`${change.id}-${change.event_index}`}
                      className='space-y-2 px-3 py-2.5'
                    >
                      <div className='flex flex-wrap items-center justify-between gap-2'>
                        <div className='flex flex-wrap items-center gap-1.5'>
                          <span className='font-mono text-[11px] text-muted-foreground tabular-nums'>
                            #{change.event_index}
                          </span>
                          <Badge
                            variant='outline'
                            className='h-5 px-1.5 font-mono text-[11px] font-medium'
                          >
                            {t(`previewDdlEvent.${engineEventLabelKey(change.event_type)}`)}
                          </Badge>
                          {change.is_restore ? (
                            <Badge
                              variant='secondary'
                              className='h-5 px-1.5 text-[10px]'
                            >
                              {t('previewDdlRestoreBadge')}
                            </Badge>
                          ) : null}
                          <span className='font-mono text-[11px] text-muted-foreground tabular-nums'>
                            {t('previewDdlSchemaVersion', {
                              version: change.schema_version,
                            })}
                          </span>
                          <span className='text-[11px] text-muted-foreground tabular-nums'>
                            {change.after_row_index > 0
                              ? t('previewDdlAfterRow', {
                                  row: change.after_row_index,
                                })
                              : t('previewDdlBeforeFirstRow')}
                          </span>
                        </div>
                        {change.occurred_at ? (
                          <span className='font-mono text-[11px] text-muted-foreground tabular-nums'>
                            {formatDateTimeTz(change.occurred_at)}
                          </span>
                        ) : null}
                      </div>
                      {diff.added.length > 0 || diff.dropped.length > 0 ? (
                        <div className='flex flex-wrap items-center gap-1.5'>
                          {diff.added.map((col) => (
                            <span
                              key={`add-${col}`}
                              className='inline-flex items-center gap-1 rounded border border-emerald-500/20 bg-emerald-500/10 px-1.5 py-0.5 font-mono text-[11px] text-emerald-700 dark:text-emerald-300'
                            >
                              <Plus className='h-3 w-3 shrink-0' aria-hidden='true' />
                              <span className='sr-only'>{`${t('previewDdlAddedColumns')}: `}</span>
                              <span>{col}</span>
                            </span>
                          ))}
                          {diff.dropped.map((col) => (
                            <span
                              key={`drop-${col}`}
                              className='inline-flex items-center gap-1 rounded border border-rose-500/20 bg-rose-500/10 px-1.5 py-0.5 font-mono text-[11px] text-rose-700 dark:text-rose-300'
                            >
                              <Minus className='h-3 w-3 shrink-0' aria-hidden='true' />
                              <span className='sr-only'>{`${t('previewDdlDroppedColumns')}: `}</span>
                              <span>{col}</span>
                            </span>
                          ))}
                        </div>
                      ) : null}
                      {change.statement ? (
                        <div className='flex items-start justify-between gap-2 rounded-md border border-border/50 bg-muted/40 px-2.5 py-1.5'>
                          <pre className='min-w-0 flex-1 overflow-x-auto whitespace-pre font-mono text-xs leading-relaxed text-foreground'>
                            {change.statement}
                          </pre>
                          <CopyButton
                            value={change.statement}
                            iconOnly
                            size='sm'
                            variant='plain'
                            label={t('previewDdlCopyStatement')}
                          />
                        </div>
                      ) : null}
                    </div>
                  );
                })}
              </div>
            </div>
          ) : isLoadingDdl ? (
            <StudioTableEmpty>{t('preparingPreview')}</StudioTableEmpty>
          ) : (
            <StudioTableEmpty>{t('previewNoSchemaChanges')}</StudioTableEmpty>
          )
        ) : columns.length > 0 ? (
          <PreviewDataTable
            key={activeDataset?.name || ''}
            columns={columns}
            rows={rows}
            loading={loading}
            emptyMessage={previewEmptyMessage}
          />
        ) : loading ? (
          <StudioTableEmpty>{t('preparingPreview')}</StudioTableEmpty>
        ) : (
          <StudioTableEmpty>{previewEmptyMessage}</StudioTableEmpty>
        )}
        <StudioTableFooter>
          <div className='flex flex-wrap items-center gap-3 font-sans tabular-nums'>
            <span>{t('previewRowCount', {count: activeRowCount})}</span>
            {schemaChangeCount > 0 ? (
              <span className='text-muted-foreground'>
                {t('previewSchemaChangeCount', {count: schemaChangeCount})}
              </span>
            ) : null}
            {schemaMismatchCount > 0 ? (
              <span className='text-amber-700 dark:text-amber-300'>
                {t('previewSchemaMismatchCount', {count: schemaMismatchCount})}
              </span>
            ) : null}
          </div>
          {previewSnapshot?.truncated ? (
            <span className='text-muted-foreground'>
              {t('previewRowLimitReached', {limit: previewSnapshot.row_limit})}
            </span>
          ) : null}
        </StudioTableFooter>
      </StudioTable>
      </ResizablePanel>
      </ResizablePanels>
      <Dialog open={previewScriptOpen} onOpenChange={setPreviewScriptOpen}>
        <DialogContent
          className='arc-compact h-[86vh]! w-[min(94vw,1380px)]!'
          bodyClassName='flex min-h-0 flex-1 flex-col overflow-hidden'
          title={t('injectedScript')}
          description={previewContentFormat.toUpperCase()}
        >
          <div className='min-h-0 flex-1 overflow-hidden rounded-md border border-border/50'>
            <MonacoEditor
              height='100%'
              language={previewContentFormat === 'json' ? 'json' : 'ini'}
              theme={monacoTheme}
              value={previewContent}
              options={{
                readOnly: true,
                minimap: {enabled: false},
                automaticLayout: true,
                wordWrap: 'on',
                scrollBeyondLastLine: false,
                fontSize: 13,
                renderLineHighlight: 'all',
                padding: {top: 14, bottom: 14},
              }}
            />
          </div>
        </DialogContent>
      </Dialog>
    </div>
  );
}

export function CheckpointWorkspacePanel({
  job,
  checkpointSnapshot,
  loading,
  checkpointFiles,
  checkpointFilesLoading,
  onInspectCheckpointFile,
  inspectLoadingPath,
  onRefresh,
}: {
  job: SyncJobSummary | null;
  checkpointSnapshot: SyncCheckpointSnapshot | null;
  loading?: boolean;
  checkpointFiles: RuntimeStorageListItem[];
  checkpointFilesLoading?: boolean;
  onInspectCheckpointFile?: (path: string) => void;
  inspectLoadingPath?: string | null;
  onRefresh: () => void;
}) {
  const t = useTranslations('workbenchStudio');
  const locale = useLocale();
  const [selectedPipelineId, setSelectedPipelineId] = useState<number | null>(
    null,
  );

  const checkpointFilesByID = useMemo(() => {
    const mapping = new Map<string, RuntimeStorageListItem>();
    checkpointFiles.forEach((item: RuntimeStorageListItem) => {
      const identity = extractCheckpointFileIdentity(item.name || item.path);
      if (!identity) {
        return;
      }
      const key = `${identity.pipelineId}:${identity.checkpointId}`;
      if (!mapping.has(key)) {
        mapping.set(key, item);
      }
    });
    return mapping;
  }, [checkpointFiles]);

  const pipelines = useMemo(
    () => checkpointSnapshot?.overview?.pipelines || [],
    [checkpointSnapshot?.overview?.pipelines],
  );
  const history = useMemo(
    () => checkpointSnapshot?.history || [],
    [checkpointSnapshot?.history],
  );

  const [statusFilter, setStatusFilter] = useState<
    'ALL' | 'COMPLETED' | 'FAILED'
  >('ALL');

  const filteredHistory = useMemo(() => {
    if (statusFilter === 'ALL') {
      return history;
    }
    return history.filter((item) => item.checkpoint?.status === statusFilter);
  }, [history, statusFilter]);

  const failedCount = useMemo(
    () => history.filter((item) => item.checkpoint?.status === 'FAILED').length,
    [history],
  );
  const completedCount = useMemo(
    () =>
      history.filter((item) => item.checkpoint?.status === 'COMPLETED').length,
    [history],
  );

  const recentHistory = useMemo(() => {
    const sorted = [...history].reverse().slice(-24);
    const maxDur = Math.max(
      ...sorted.map((h) => h.checkpoint?.durationMillis ?? 0),
      10,
    );
    const validDurs = sorted.filter(
      (h) => typeof h.checkpoint?.durationMillis === 'number',
    );
    const avgDur =
      validDurs.length > 0
        ? Math.round(
            validDurs.reduce(
              (acc, h) => acc + (h.checkpoint?.durationMillis || 0),
              0,
            ) / validDurs.length,
          )
        : 0;
    return {list: sorted, maxDur, avgDur};
  }, [history]);

  if (!job) {
    return (
      <div className='flex h-full items-center justify-center text-sm text-muted-foreground'>
        {t('noCheckpointJob')}
      </div>
    );
  }

  const activePipeline =
    selectedPipelineId !== null
      ? pipelines.find((p) => p.pipelineId === selectedPipelineId) ||
        pipelines[0]
      : pipelines[0];

  const submitSpecObj = (job.submit_spec ?? {}) as Record<string, unknown>;
  const isK8sApp =
    submitSpecObj['execution_backend'] === 'kubernetes_application';
  const engineApiMode = String(submitSpecObj['engine_api_mode'] || '')
    .trim()
    .toLowerCase();
  const engineVersion = String(submitSpecObj['engine_version'] || '').trim();
  const emptyReason = String(checkpointSnapshot?.empty_reason || '')
    .trim()
    .toLowerCase();
  const effectiveStatus = String(
    checkpointSnapshot?.status || job.status || '',
  ).trim();
  const isAppV1Or31 =
    isK8sApp &&
    (engineApiMode === 'v1' ||
      emptyReason === 'checkpoint_v1_unsupported' ||
      emptyReason === 'checkpoint_endpoint_unreachable' ||
      (Boolean(engineVersion) && !supportsAppMasterHttpV2(engineVersion)));
  const isFinishedUnavailable =
    emptyReason === 'checkpoint_job_finished' ||
    (checkpointSnapshot?.available === false &&
      isCheckpointTerminalStatus(effectiveStatus) &&
      !isAppV1Or31);
  const emptyTitleText =
    checkpointSnapshot?.message ||
    (isAppV1Or31
      ? t('checkpointK8sAppV1Title')
      : isFinishedUnavailable
        ? t('checkpointFinishedTitle')
        : checkpointSnapshot?.available === false
          ? t('checkpointUnavailableTitle')
          : t('checkpointEmpty'));
  const emptyGuideText = isAppV1Or31
    ? t('checkpointK8sAppV1Guide')
    : isFinishedUnavailable
      ? t('checkpointFinishedGuide')
      : t('checkpointEmptyGuide');

  return (
    <div className='flex h-full min-h-0 flex-col gap-2.5 overflow-hidden'>
      {loading ? (
        <div className='flex min-h-0 flex-1 items-center justify-center text-sm text-muted-foreground'>
          <Loader2 className='mr-2 size-4 animate-spin' />
          {t('loadingCheckpoint')}
        </div>
      ) : checkpointSnapshot?.empty_reason ||
        checkpointSnapshot?.available === false ||
        (pipelines.length === 0 && history.length === 0) ? (
        <div
          className='flex min-h-0 flex-1 flex-col items-center justify-center p-6 text-center'
          data-testid='checkpoint-empty-state'
        >
          <div className='max-w-md space-y-3 rounded-xl border border-dashed border-border/60 bg-muted/20 p-5 text-left'>
            <div className='flex items-center justify-between gap-2'>
              <span className='font-medium text-foreground text-sm flex items-center gap-1.5'>
                <Clock3 className='size-4 text-muted-foreground' />
                {emptyTitleText}
              </span>
              <Button
                size='icon'
                variant='ghost'
                className='size-7'
                disabled={loading || checkpointFilesLoading}
                onClick={onRefresh}
              >
                <RefreshCw
                  className={cn(
                    'size-3.5',
                    (loading || checkpointFilesLoading) && 'animate-spin',
                  )}
                />
              </Button>
            </div>
            <p className='text-xs text-muted-foreground leading-relaxed'>
              {emptyGuideText}
            </p>
          </div>
        </div>
      ) : (
        <div className='flex min-h-0 flex-1 flex-col gap-2 overflow-hidden'>
          <div className='flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border/50 bg-background/80 px-3 py-1.5 shrink-0 shadow-xs'>
            <div className='flex min-w-0 flex-1 flex-wrap items-center gap-2'>
              {pipelines.length > 1 ? (
                <div className='flex items-center gap-1 pr-1 border-r border-border/40'>
                  {pipelines.map((p) => (
                    <Button
                      key={p.pipelineId}
                      size='sm'
                      variant={
                        activePipeline?.pipelineId === p.pipelineId
                          ? 'secondary'
                          : 'ghost'
                      }
                      className='h-6 px-2 text-xs font-mono font-medium'
                      onClick={() => setSelectedPipelineId(p.pipelineId)}
                    >
                      Pipeline #{p.pipelineId}
                    </Button>
                  ))}
                </div>
              ) : (
                <div className='flex items-center gap-1 font-mono text-xs font-semibold text-foreground/90 pr-1 border-r border-border/40'>
                  Pipeline #{activePipeline?.pipelineId ?? 1}
                </div>
              )}

              <div className='flex flex-wrap items-center gap-x-2 gap-y-1 font-sans text-xs whitespace-nowrap tabular-nums'>
                <span className='text-muted-foreground'>
                  {t('triggered')}:{' '}
                  <strong className='font-medium text-foreground'>
                    {activePipeline?.counts?.triggered ?? '-'}
                  </strong>
                </span>
                <span className='hidden text-muted-foreground/40 sm:inline'>·</span>
                <span className='flex items-center gap-1 text-emerald-600 dark:text-emerald-400'>
                  <span className='size-1.5 rounded-full bg-emerald-500 animate-pulse' />
                  {t('completed')}:{' '}
                  <strong className='font-semibold'>
                    {activePipeline?.counts?.completed ?? 0}
                  </strong>
                </span>
                <span className='hidden text-muted-foreground/40 sm:inline'>·</span>
                <span
                  className={cn(
                    'flex items-center gap-1',
                    (activePipeline?.counts?.failed ?? 0) > 0
                      ? 'text-destructive font-semibold'
                      : 'text-muted-foreground',
                  )}
                >
                  {t('failed')}:{' '}
                  <strong className='font-medium'>
                    {activePipeline?.counts?.failed ?? 0}
                  </strong>
                </span>
                <span className='hidden text-muted-foreground/40 sm:inline'>·</span>
                <span
                  className={cn(
                    'flex items-center gap-1',
                    (activePipeline?.counts?.inProgress ?? 0) > 0
                      ? 'text-blue-500 font-semibold'
                      : 'text-muted-foreground',
                  )}
                >
                  {t('inProgress')}:{' '}
                  <strong className='font-medium'>
                    {activePipeline?.counts?.inProgress ?? 0}
                  </strong>
                </span>
                {activePipeline?.latestCompleted?.checkpointId ? (
                  <>
                    <span className='hidden text-muted-foreground/40 sm:inline'>·</span>
                    <span className='text-muted-foreground flex items-center gap-1'>
                      {t('latestCompleted')}:
                      <Badge
                        variant='outline'
                        className='rounded-sm text-xs px-1.5 py-0 border-emerald-500/30 bg-emerald-500/10 text-emerald-600 dark:text-emerald-400 font-mono font-medium'
                      >
                        #{activePipeline.latestCompleted.checkpointId}
                      </Badge>
                    </span>
                  </>
                ) : null}
              </div>
            </div>

            <Button
              size='icon'
              variant='ghost'
              className='size-7 shrink-0'
              disabled={loading || checkpointFilesLoading}
              onClick={onRefresh}
            >
              <RefreshCw
                className={cn(
                  'size-3.5',
                  (loading || checkpointFilesLoading) && 'animate-spin',
                )}
              />
            </Button>
          </div>

          {recentHistory.list.length > 0 ? (
            <div className='flex flex-wrap items-center justify-between gap-x-3 gap-y-1 rounded-lg border border-border/40 bg-muted/15 px-3 py-1.5 shrink-0'>
              <div className='flex items-center gap-2'>
                <span className='text-[11px] font-medium text-muted-foreground'>
                  {t('checkpointPulseTitle')}
                </span>
                <div className='flex items-end gap-1 h-5 pl-1'>
                  {recentHistory.list.map((item, idx) => {
                    const dur = item.checkpoint?.durationMillis ?? 0;
                    const height = Math.max(
                      Math.round((dur / recentHistory.maxDur) * 18),
                      4,
                    );
                    const isSuccess = item.checkpoint?.status === 'COMPLETED';
                    const isFailed = item.checkpoint?.status === 'FAILED';
                    const colorClass = isSuccess
                      ? 'bg-emerald-500/80 hover:bg-emerald-400'
                      : isFailed
                        ? 'bg-rose-500 hover:bg-rose-400'
                        : 'bg-blue-500 hover:bg-blue-400';
                    const checkpointId = item.checkpoint?.checkpointId;
                    const checkpointKey =
                      checkpointId !== undefined
                        ? `${item.pipelineId}:${checkpointId}`
                        : '';
                    const matchedFile =
                      checkpointKey !== ''
                        ? checkpointFilesByID.get(checkpointKey)
                        : undefined;
                    const canInspect = Boolean(
                      matchedFile?.path && onInspectCheckpointFile,
                    );
                    return (
                      <Tooltip key={idx}>
                        <TooltipTrigger asChild>
                          <div
                            style={{height: `${height}px`}}
                            onClick={() => {
                              if (matchedFile?.path) {
                                onInspectCheckpointFile?.(matchedFile.path);
                              }
                            }}
                            className={cn(
                              'w-1.5 rounded-t-xs transition-all',
                              colorClass,
                              canInspect
                                ? 'cursor-pointer hover:scale-y-115 hover:ring-1 hover:ring-primary/60 active:scale-95'
                                : 'cursor-default',
                            )}
                          />
                        </TooltipTrigger>
                        <TooltipContent
                          side='top'
                          className='text-xs font-mono'
                        >
                          #{item.checkpoint?.checkpointId || '-'} · {dur}ms ·{' '}
                          {item.checkpoint?.status ? t(`checkpointStatusValues.${checkpointStatusLabelKey(item.checkpoint.status)}`) : t('checkpointStatusValues.other')}
                          {canInspect && ` (${t('clickToInspect')})`}
                        </TooltipContent>
                      </Tooltip>
                    );
                  })}
                </div>
              </div>
              <div className='flex items-center gap-2.5 font-sans text-xs whitespace-nowrap text-muted-foreground tabular-nums'>
                <span>
                  avg:{' '}
                  <strong className='font-medium text-foreground'>
                    {recentHistory.avgDur}ms
                  </strong>
                </span>
                <span className='text-muted-foreground/40'>·</span>
                <span>
                  max:{' '}
                  <strong className='font-medium text-foreground'>
                    {recentHistory.maxDur}ms
                  </strong>
                </span>
              </div>
            </div>
          ) : null}

          <div className='flex min-h-0 flex-1 flex-col overflow-hidden rounded-lg border border-border/50 bg-background/70 shadow-xs'>
            <div className='border-b border-border/50 px-3 py-1.5 text-xs font-semibold text-foreground/80 flex flex-wrap items-center justify-between gap-2'>
              <div className='flex items-center gap-2'>
                <span>{t('checkpointHistory')}</span>
                <span className='font-sans text-xs font-normal text-foreground/80 tabular-nums'>
                  {filteredHistory.length !== history.length
                    ? `${filteredHistory.length} / ${history.length} ${t('records') || '条快照'}`
                    : `${history.length} ${t('records') || '条快照'}`}
                </span>
              </div>
              <div className='flex items-center gap-1'>
                <Button
                  size='sm'
                  variant={statusFilter === 'ALL' ? 'secondary' : 'ghost'}
                  className='h-5.5 px-2 text-[11px] font-medium'
                  onClick={() => setStatusFilter('ALL')}
                >
                  全部
                </Button>
                <Button
                  size='sm'
                  variant={statusFilter === 'COMPLETED' ? 'secondary' : 'ghost'}
                  className={cn(
                    'h-5.5 px-2 text-[11px] font-medium',
                    statusFilter === 'COMPLETED' &&
                      'text-emerald-600 dark:text-emerald-400',
                  )}
                  onClick={() => setStatusFilter('COMPLETED')}
                >
                  已完成 ({completedCount})
                </Button>
                {failedCount > 0 && (
                  <Button
                    size='sm'
                    variant={
                      statusFilter === 'FAILED' ? 'destructive' : 'ghost'
                    }
                    className='h-5.5 px-2 text-[11px] font-medium text-rose-500'
                    onClick={() => setStatusFilter('FAILED')}
                  >
                    失败 ({failedCount})
                  </Button>
                )}
              </div>
            </div>
            <div className='min-h-0 flex-1 overflow-auto'>
              <Table>
                <TableHeader className='sticky top-0 z-10 bg-background/95 backdrop-blur-xs'>
                  <TableRow className='hover:bg-transparent border-border/50'>
                    <TableHead className='h-7.5 py-1 px-2.5 text-xs font-medium'>
                      {t('pipeline')}
                    </TableHead>
                    <TableHead className='h-7.5 py-1 px-2.5 text-xs font-medium'>
                      {t('checkpointId')}
                    </TableHead>
                    <TableHead className='h-7.5 py-1 px-2.5 text-xs font-medium'>
                      {t('checkpointStatus')}
                    </TableHead>
                    <TableHead className='h-7.5 py-1 px-2.5 text-xs font-medium'>
                      {t('durationMillis')}
                    </TableHead>
                    <TableHead className='h-7.5 py-1 px-2.5 text-xs font-medium'>
                      {t('stateSize')}
                    </TableHead>
                    <TableHead className='h-7.5 py-1 px-2.5 text-right text-xs font-medium'>
                      {t('actions')}
                    </TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {filteredHistory.length > 0 ? (
                    filteredHistory.map((item, index) => {
                      const checkpointId = item.checkpoint?.checkpointId;
                      const checkpointKey =
                        checkpointId !== undefined
                          ? `${item.pipelineId}:${checkpointId}`
                          : '';
                      const matchedFile =
                        checkpointKey !== ''
                          ? checkpointFilesByID.get(checkpointKey)
                          : undefined;
                      const durationStr =
                        item.checkpoint?.durationMillis !== undefined
                          ? `${item.checkpoint.durationMillis}ms`
                          : '-';
                      const sizeStr =
                        typeof matchedFile?.size_bytes === 'number' &&
                        matchedFile.size_bytes > 0
                          ? formatSizeBytes(matchedFile.size_bytes)
                          : typeof item.checkpoint?.stateSize === 'number'
                            ? formatSizeBytes(item.checkpoint.stateSize)
                            : item.checkpoint?.stateSize !== undefined
                              ? String(item.checkpoint.stateSize)
                              : '-';

                      const isViewDisabled =
                        !matchedFile?.path ||
                        inspectLoadingPath === matchedFile.path;

                      const actionButton = (
                        <Button
                          size='sm'
                          variant='ghost'
                          className='h-6 px-2 text-xs hover:bg-muted font-normal'
                          disabled={isViewDisabled}
                          onClick={() =>
                            matchedFile?.path &&
                            onInspectCheckpointFile?.(matchedFile.path)
                          }
                        >
                          {inspectLoadingPath === matchedFile?.path ? (
                            <Loader2 className='mr-1 size-3.5 animate-spin' />
                          ) : (
                            <Eye className='mr-1 size-3.5 text-muted-foreground' />
                          )}
                          {t('viewDetails')}
                        </Button>
                      );

                      return (
                        <TableRow
                          key={`${item.pipelineId}-${item.checkpoint?.checkpointId || index}`}
                          className='h-8.5 border-border/40 hover:bg-muted/40 transition-colors'
                        >
                          <TableCell className='py-1 px-2.5 font-mono text-xs text-muted-foreground'>
                            #{item.pipelineId}
                          </TableCell>
                          <TableCell className='py-1 px-2.5 font-mono text-xs font-semibold text-foreground'>
                            {checkpointId ? `#${checkpointId}` : '-'}
                          </TableCell>
                          <TableCell className='py-1 px-2.5'>
                            {item.checkpoint?.status
                              ? renderCheckpointFieldValue(
                                  'status',
                                  item.checkpoint.status,
                                  (value) => t(`checkpointStatusValues.${checkpointStatusLabelKey(value)}`),
                                )
                              : '-'}
                          </TableCell>
                          <TableCell className='py-1 px-2.5 font-sans text-xs text-muted-foreground tabular-nums'>
                            {durationStr}
                          </TableCell>
                          <TableCell className='py-1 px-2.5 font-sans text-xs font-medium text-foreground/90 tabular-nums'>
                            {sizeStr}
                          </TableCell>
                          <TableCell className='py-1 px-2.5 text-right'>
                            {!onInspectCheckpointFile ? (
                              job ? (
                                <Button
                                  size='sm'
                                  variant='ghost'
                                  className='h-6 px-2 text-xs hover:bg-muted font-normal'
                                  asChild
                                >
                                  <Link href={jobWorkbenchHref(job)}>
                                    {locale === 'zh'
                                      ? '在工作台中检查'
                                      : 'Inspect in workbench'}
                                  </Link>
                                </Button>
                              ) : null
                            ) : !matchedFile?.path ? (
                              <Tooltip>
                                <TooltipTrigger asChild>
                                  <span className='inline-block'>
                                    {actionButton}
                                  </span>
                                </TooltipTrigger>
                                <TooltipContent side='left' className='text-xs'>
                                  {t('checkpointFileNotFound')}
                                </TooltipContent>
                              </Tooltip>
                            ) : (
                              actionButton
                            )}
                          </TableCell>
                        </TableRow>
                      );
                    })
                  ) : (
                    <TableRow>
                      <TableCell
                        colSpan={6}
                        className='text-center text-muted-foreground py-8 text-xs'
                      >
                        {statusFilter === 'ALL'
                          ? t('checkpointHistoryEmpty')
                          : `无匹配状态为 ${statusFilter} 的检查点记录`}
                      </TableCell>
                    </TableRow>
                  )}
                </TableBody>
              </Table>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}

export function CheckpointDetailsSummary({
  children,
  className,
}: {
  children: ReactNode;
  className?: string;
}) {
  return (
    <summary
      className={cn(
        'flex cursor-pointer list-none items-center gap-2 px-3 py-2 marker:hidden',
        className,
      )}
    >
      <span className='inline-flex size-4 shrink-0 items-center justify-center rounded-sm border border-border/60 text-muted-foreground'>
        <Plus className='size-3.5 group-open:hidden' />
        <Minus className='hidden size-3.5 group-open:block' />
      </span>
      <div className='min-w-0 flex-1'>{children}</div>
    </summary>
  );
}

export const PRESET_STREAMING_CONNECTORS = [
  { value: 'MySQL-CDC', label: 'MySQL-CDC (MySQL CDC 实时捕获)' },
  { value: 'PostgreSQL-CDC', label: 'PostgreSQL-CDC (PostgreSQL CDC 逻辑复制)' },
  { value: 'Oracle-CDC', label: 'Oracle-CDC (Oracle CDC 实时捕获)' },
  { value: 'SqlServer-CDC', label: 'SqlServer-CDC (SQL Server CDC)' },
  { value: 'MongoDB-CDC', label: 'MongoDB-CDC (MongoDB Change Streams)' },
  { value: 'TiDB-CDC', label: 'TiDB-CDC (TiDB CDC 实时捕获)' },
  { value: 'Kafka', label: 'Kafka (Kafka 流式消息消费)' },
  { value: 'custom', label: 'custom' },
] as const;

function CheckpointInspectSectionShell({
  title,
  children,
  collapsible = false,
  defaultOpen = true,
  action,
}: {
  title: string;
  children: ReactNode;
  collapsible?: boolean;
  defaultOpen?: boolean;
  action?: ReactNode;
}) {
  if (collapsible) {
    return (
      <details
        open={defaultOpen}
        className='group rounded-lg border border-border/50 bg-background/80'
      >
        <CheckpointDetailsSummary className='border-b border-border/50 text-sm font-medium'>
          <span>{title}</span>
          {action ? (
            <div
              className='ml-auto pr-2'
              onClick={(e) => e.stopPropagation()}
            >
              {action}
            </div>
          ) : null}
        </CheckpointDetailsSummary>
        <div className='p-3'>{children}</div>
      </details>
    );
  }
  return (
    <div className='rounded-lg border border-border/50 bg-background/80'>
      <div className='flex items-center justify-between border-b border-border/50 px-3 py-2 text-sm font-medium'>
        <span>{title}</span>
        {action}
      </div>
      <div className='p-3'>{children}</div>
    </div>
  );
}

function CheckpointInspectObjectSection({
  title,
  value,
  defaultOpen = false,
}: {
  title: string;
  value?: Record<string, unknown> | null;
  defaultOpen?: boolean;
}) {
  const entries = value ? Object.entries(value) : [];
  return (
    <CheckpointInspectSectionShell
      title={title}
      collapsible
      defaultOpen={defaultOpen}
    >
      {entries.length > 0 ? (
        <Table>
          <TableBody>
            {entries.map(([key, entryValue]) => (
              <TableRow key={key}>
                <TableCell className='w-[220px] font-medium'>{key}</TableCell>
                <TableCell>
                  {renderCheckpointFieldValue(key, entryValue)}
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      ) : (
        <div className='text-sm text-muted-foreground'>-</div>
      )}
    </CheckpointInspectSectionShell>
  );
}

function QuickCopyButton({text}: {text: string}) {
  const t = useTranslations('workbenchStudio');
  if (!text) {
    return null;
  }
  return (
    <CopyButton
      value={text}
      label={t('copyCheckpoint')}
      variant='plain'
      iconOnly
      className='size-6 min-h-0'
    />
  );
}

function formatFriendlyInspectError(raw?: string): {
  summary: string;
  detail?: string;
} {
  if (!raw) {
    return {summary: ''};
  }
  const trimmed = raw.trim();
  if (
    trimmed.includes('ClassNotFoundException') ||
    trimmed.includes('连接器未安装') ||
    trimmed.includes('缺少连接器类') ||
    trimmed.includes('Plugin not found') ||
    trimmed.includes('NoClassDefFoundError')
  ) {
    return {
      summary:
        '未检测到对应连接器插件 JAR。请将连接器 JAR 放置在集群的 connectors/ 目录下，或通过 STX 集群插件管理安装该连接器。',
      detail: trimmed,
    };
  }
  if (
    trimmed.includes('jobConfig parse failed') ||
    trimmed.includes('ConfigException')
  ) {
    const match = trimmed.match(/jobConfig parse failed:\s*([^"]+)/);
    const reason = match ? match[1].trim() : '任务脚本存在未闭合引号或保留字符';
    return {
      summary: `数据源位点深度解析已跳过：任务脚本配置解析受阻（${reason.slice(0, 120)}）。快照基础元数据与算子状态已成功加载。`,
      detail: trimmed,
    };
  }
  if (trimmed.includes('status 400') || trimmed.includes('stx-java-proxy')) {
    return {
      summary:
        '数据源位点解析服务返回状态提示，已跳过位点深度解析。底层快照元数据与算子状态已正常加载。',
      detail: trimmed,
    };
  }
  return {
    summary: trimmed,
  };
}

export function CheckpointInspectSourceHighlightsSection({
  title,
  result,
  decodeStrategyLabel,
  splitCountLabel,
  warningsLabel,
  unsupportedLabel,
  currentOffsetLabel,
  targetLabel,
  progressLabel,
  onToggleManual,
  isManualOpen,
  reSpecifyLabel,
}: {
  title: string;
  result: RuntimeStorageCheckpointInspectResult | null;
  decodeStrategyLabel: string;
  splitCountLabel: string;
  warningsLabel: string;
  unsupportedLabel: string;
  currentOffsetLabel: string;
  targetLabel: string;
  progressLabel: string;
  onToggleManual?: () => void;
  isManualOpen?: boolean;
  reSpecifyLabel?: string;
}) {
  const t = useTranslations('workbenchStudio');
  const sourceStates = Array.isArray(result?.source_state_inspect?.sources)
    ? result.source_state_inspect.sources
    : [];
  const sinks = Array.isArray(result?.source_state_inspect?.sinks)
    ? result.source_state_inspect.sinks
    : [];
  const unsupportedSources = Array.isArray(
    result?.source_state_inspect?.unsupported_sources,
  )
    ? result.source_state_inspect.unsupported_sources
    : [];
  const warnings = Array.isArray(result?.source_state_inspect?.warnings)
    ? result.source_state_inspect.warnings
    : [];
  const errorMessage = result?.source_state_inspect?.error_message?.trim();

  if (
    !errorMessage &&
    sourceStates.length === 0 &&
    sinks.length === 0 &&
    unsupportedSources.length === 0
  ) {
    return null;
  }

  return (
    <CheckpointInspectSectionShell
      title={title}
      action={
        onToggleManual ? (
          <Button
            variant='ghost'
            size='sm'
            className='h-6.5 gap-1 px-2 text-[11px] text-muted-foreground hover:text-foreground'
            onClick={onToggleManual}
          >
            <RotateCcw className='size-3.5 text-muted-foreground' />
            <span>
              {reSpecifyLabel ||
                (isManualOpen ? '收起配置' : '重新指定连接器')}
            </span>
          </Button>
        ) : null
      }
    >
      <div className='space-y-4'>
        {errorMessage
          ? (() => {
              const friendly = formatFriendlyInspectError(errorMessage);
              return (
                <div className='rounded-lg border border-amber-500/30 bg-amber-500/10 p-3 text-sm text-amber-700 dark:text-amber-300'>
                  <div className='flex items-start gap-2.5'>
                    <TriangleAlert className='mt-0.5 size-4 shrink-0 text-amber-600 dark:text-amber-400' />
                    <div className='min-w-0 flex-1 space-y-1.5'>
                      <div className='text-xs font-medium leading-relaxed'>
                        {friendly.summary}
                      </div>
                      {friendly.detail ? (
                        <details className='text-[11px] text-muted-foreground'>
                          <summary className='cursor-pointer text-amber-700/80 hover:underline dark:text-amber-300/80'>
                            {t('checkpointTechnicalDetails')}
                          </summary>
                          <pre className='mt-1.5 max-h-28 overflow-auto rounded bg-background/60 p-2 font-mono text-[10px] whitespace-pre-wrap break-all text-foreground'>
                            {friendly.detail}
                          </pre>
                        </details>
                      ) : null}
                    </div>
                  </div>
                </div>
              );
            })()
          : null}

        {warnings.length > 0 ? (
          <div className='rounded-lg border border-border/60 bg-muted/20 p-3'>
            <div className='mb-2 text-xs font-medium text-muted-foreground'>
              {warningsLabel}
            </div>
            <ul className='list-disc space-y-1 pl-5 text-sm'>
              {warnings.map((warning, index) => (
                <li key={`${warning}-${index}`}>{warning}</li>
              ))}
            </ul>
          </div>
        ) : null}

        {sourceStates.length > 0 ? (
          <div className='space-y-4'>
            <div className='flex items-center gap-2 text-xs font-semibold uppercase tracking-wider text-muted-foreground'>
              <Activity className='size-3.5 text-primary' />
              <span>
                数据源位点 (Sources / Offsets) ({sourceStates.length})
              </span>
            </div>
            {sourceStates.map((item, index) => {
              const norm = item.normalizedProgress;
              if (norm) {
                const categoryStyle = (() => {
                  switch (norm.category) {
                    case 'LOG_STREAM':
                      return {
                        label: '增量日志流 (CDC / Log Stream)',
                        icon: Terminal,
                        border:
                          'border-emerald-500/30 dark:border-emerald-500/20',
                        bg: 'bg-emerald-500/5',
                        badge:
                          'border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300',
                      };
                    case 'PARTITION_QUEUE':
                      return {
                        label: '分区队列 (Partition Queue)',
                        icon: Layers,
                        border: 'border-blue-500/30 dark:border-blue-500/20',
                        bg: 'bg-blue-500/5',
                        badge:
                          'border-blue-500/30 bg-blue-500/10 text-blue-700 dark:text-blue-300',
                      };
                    case 'LAKE_SPLIT':
                      return {
                        label: '湖仓分片 (Lakehouse Split)',
                        icon: Database,
                        border:
                          'border-purple-500/30 dark:border-purple-500/20',
                        bg: 'bg-purple-500/5',
                        badge:
                          'border-purple-500/30 bg-purple-500/10 text-purple-700 dark:text-purple-300',
                      };
                    default:
                      return {
                        label: '通用数据源 (Generic Source)',
                        icon: Activity,
                        border: 'border-border/60',
                        bg: 'bg-background/80',
                        badge: 'border-border/60 bg-muted/20 text-foreground',
                      };
                  }
                })();
                const CategoryIcon = categoryStyle.icon;

                return (
                  <div
                    key={`${item.actionName || item.pluginName || index}`}
                    className={cn(
                      'space-y-3.5 rounded-lg border p-4 shadow-xs',
                      categoryStyle.border,
                      categoryStyle.bg,
                    )}
                  >
                    <div className='flex flex-wrap items-center justify-between gap-2 border-b border-border/50 pb-3'>
                      <div className='flex items-center gap-2.5'>
                        <div className='flex size-8 items-center justify-center rounded-md bg-primary/10 text-primary'>
                          <CategoryIcon className='size-4' />
                        </div>
                        <div>
                          <div className='flex items-center gap-2'>
                            <span className='font-semibold text-sm text-foreground'>
                              {item.actionName || `Source[${index}]`}
                            </span>
                            <Badge
                              variant='outline'
                              className={cn(
                                'font-mono text-[11px]',
                                categoryStyle.badge,
                              )}
                            >
                              {item.pluginName || 'Source'}
                            </Badge>
                          </div>
                          <div className='text-[11px] text-muted-foreground'>
                            {categoryStyle.label}
                          </div>
                        </div>
                      </div>

                      {norm.phaseBadge === 'INCREMENTAL' ? (
                        <Badge
                          variant='outline'
                          className='inline-flex items-center gap-1.5 border-emerald-500/40 bg-emerald-500/10 px-2 py-0.5 text-xs text-emerald-700 dark:text-emerald-300'
                        >
                          <span className='size-2 rounded-full bg-emerald-500 animate-pulse' />
                          <span>增量实时 (Incremental)</span>
                        </Badge>
                      ) : norm.phaseBadge === 'SNAPSHOT' ? (
                        <Badge
                          variant='outline'
                          className='inline-flex items-center gap-1.5 border-blue-500/40 bg-blue-500/10 px-2 py-0.5 text-xs text-blue-700 dark:text-blue-300'
                        >
                          <span className='size-2 rounded-full bg-blue-500 animate-ping' />
                          <span>全量快照中 (Snapshot)</span>
                        </Badge>
                      ) : (
                        <Badge variant='outline' className='text-xs'>
                          {norm.phaseBadge || 'RUNNING'}
                        </Badge>
                      )}
                    </div>

                    {item.sourceMetadata ? <SourceMetadataPanel snapshot={item.sourceMetadata} /> : null}
                    <div className='grid grid-cols-1 gap-3 sm:grid-cols-3'>
                      <div className='rounded-lg border border-border/60 bg-background/90 p-3 shadow-xs'>
                        <div className='flex items-center justify-between text-xs text-muted-foreground'>
                          <span className='font-medium'>
                            {norm.primaryLabel}
                          </span>
                          <QuickCopyButton text={norm.primaryValue} />
                        </div>
                        <div
                          className='mt-1.5 font-mono text-base font-bold text-foreground break-all select-all leading-snug'
                          title={norm.primaryValue}
                        >
                          {norm.primaryValue}
                        </div>
                      </div>

                      <div className='rounded-lg border border-border/60 bg-background/80 p-3 shadow-xs'>
                        <div className='text-xs text-muted-foreground'>
                          {norm.secondaryLabel || '运行阶段'}
                        </div>
                        <div className='mt-1.5 text-sm font-semibold text-foreground'>
                          {norm.secondaryValue || '-'}
                        </div>
                      </div>

                      <div className='rounded-lg border border-border/60 bg-background/80 p-3 shadow-xs'>
                        <div className='flex items-center justify-between text-xs text-muted-foreground'>
                          <span>业务延迟 / 事件时间</span>
                          {norm.lagSeconds !== undefined &&
                            (norm.lagSeconds <= 5 ? (
                              <span className='inline-flex items-center gap-1 text-[11px] font-medium text-emerald-600 dark:text-emerald-400'>
                                <span className='size-1.5 rounded-full bg-emerald-500 animate-pulse' />
                                实时
                              </span>
                            ) : norm.lagSeconds <= 60 ? (
                              <span className='inline-flex items-center gap-1 text-[11px] font-medium text-sky-600 dark:text-sky-400'>
                                <span className='size-1.5 rounded-full bg-sky-500' />
                                微延迟
                              </span>
                            ) : norm.lagSeconds <= 300 ? (
                              <span className='inline-flex items-center gap-1 text-[11px] font-medium text-amber-600 dark:text-amber-400'>
                                <span className='size-1.5 rounded-full bg-amber-500' />
                                轻度积压
                              </span>
                            ) : (
                              <span className='inline-flex items-center gap-1 text-[11px] font-medium text-rose-600 dark:text-rose-400'>
                                <span className='size-1.5 rounded-full bg-rose-500 animate-ping' />
                                严重滞后
                              </span>
                            ))}
                        </div>
                        <div
                          className={cn(
                            'mt-1.5 text-sm font-semibold',
                            norm.lagSeconds !== undefined &&
                              norm.lagSeconds > 300
                              ? 'text-rose-600 dark:text-rose-400'
                              : norm.lagSeconds !== undefined &&
                                  norm.lagSeconds > 60
                                ? 'text-amber-600 dark:text-amber-400'
                                : 'text-foreground',
                          )}
                        >
                          {norm.lagSeconds !== undefined
                            ? norm.lagSeconds <= 0
                              ? '0 秒 (实时无延迟)'
                              : norm.lagSeconds < 60
                                ? `${Math.round(norm.lagSeconds)} 秒延迟`
                                : `${Math.floor(norm.lagSeconds / 60)} 分 ${Math.round(norm.lagSeconds % 60)} 秒延迟`
                            : '-'}
                        </div>
                        {norm.eventTime !== undefined && norm.eventTime > 0 && (
                          <TruncatedText
                            text={formatDateTimeTz(norm.eventTime)}
                            mono
                            className='mt-1 text-[11px] text-muted-foreground'
                          />
                        )}
                      </div>
                    </div>

                    {Array.isArray(norm.targetTables) &&
                      norm.targetTables.length > 0 && (
                        <div className='flex flex-wrap items-center gap-1.5 text-xs pt-0.5'>
                          <span className='text-muted-foreground font-medium'>
                            同步目标:
                          </span>
                          {norm.targetTables.map((tbl) => (
                            <Badge
                              key={tbl}
                              variant='secondary'
                              className='font-mono text-[11px] bg-background/90 border border-border/50'
                            >
                              {tbl}
                            </Badge>
                          ))}
                        </div>
                      )}

                    {Array.isArray(norm.subtaskProgress) &&
                      norm.subtaskProgress.length > 0 &&
                      (() => {
                        const subtaskItems = norm.subtaskProgress;
                        const hasLag = subtaskItems.some(
                          (s) => s.lag !== undefined,
                        );
                        return (
                          <div className='overflow-hidden rounded-md border border-border/50 bg-background/70 shadow-xs'>
                            <div className='border-b border-border/50 bg-muted/20 px-3 py-1.5 text-xs font-medium text-muted-foreground flex items-center justify-between'>
                              <span>{t('checkpointSubtaskProgress')}</span>
                              <span className='font-sans text-xs tabular-nums'>
                                {t('checkpointSubtaskCount', {
                                  count: subtaskItems.length,
                                })}
                              </span>
                            </div>
                            <Table>
                              <TableHeader className='bg-muted/10'>
                                <TableRow>
                                  <TableHead className='h-7 py-1 text-xs'>
                                    Subtask
                                  </TableHead>
                                  <TableHead className='h-7 py-1 text-xs'>
                                    目标 / 分区
                                  </TableHead>
                                  <TableHead className='h-7 py-1 text-xs'>
                                    当前位点 (Current Offset)
                                  </TableHead>
                                  {hasLag && (
                                    <TableHead className='h-7 py-1 text-xs'>
                                      延迟 (Lag)
                                    </TableHead>
                                  )}
                                  <TableHead className='h-7 py-1 text-xs'>
                                    状态
                                  </TableHead>
                                </TableRow>
                              </TableHeader>
                              <TableBody>
                                {subtaskItems.map((sub, sIdx) => {
                                  const splitKey =
                                    (sub as {splitId?: string}).splitId || sIdx;
                                  return (
                                    <TableRow
                                      key={`${sub.subtaskIndex}-${splitKey}`}
                                      className='hover:bg-muted/20'
                                    >
                                      <TableCell className='py-1.5 font-mono text-xs font-medium whitespace-nowrap'>
                                        Subtask #{sub.subtaskIndex}
                                      </TableCell>
                                      <TableCell className='py-1.5 font-mono text-xs text-muted-foreground'>
                                        {sub.target || '-'}
                                      </TableCell>
                                      <TableCell className='py-1.5 font-mono text-xs font-semibold text-foreground'>
                                        <div className='flex items-center gap-1.5'>
                                          <span
                                            className='break-all'
                                            title={sub.currentOffset}
                                          >
                                            {sub.currentOffset || '-'}
                                          </span>
                                          {sub.currentOffset &&
                                            sub.currentOffset !== '-' && (
                                              <QuickCopyButton
                                                text={sub.currentOffset}
                                              />
                                            )}
                                        </div>
                                      </TableCell>
                                      {hasLag && (
                                        <TableCell className='py-1.5 font-mono text-xs'>
                                          {sub.lag !== undefined
                                            ? `${sub.lag}`
                                            : '-'}
                                        </TableCell>
                                      )}
                                      <TableCell className='py-1.5 text-xs whitespace-nowrap'>
                                        <Badge
                                          variant='outline'
                                          className='border-emerald-500/40 bg-emerald-500/10 px-1.5 py-0 text-[10px] text-emerald-700 dark:text-emerald-300'
                                        >
                                          {sub.status || 'NORMAL'}
                                        </Badge>
                                      </TableCell>
                                    </TableRow>
                                  );
                                })}
                              </TableBody>
                            </Table>
                          </div>
                        );
                      })()}
                  </div>
                );
              }

              const summary = summarizeCheckpointSourceState(item);
              return (
                <div
                  key={`${item.actionName || item.pluginName || index}`}
                  className='rounded-md border border-border/50 bg-background/70 p-3'
                >
                  <div className='flex items-center justify-between'>
                    <span className='font-semibold text-sm'>
                      {String(item.actionName || item.pluginName || '-')}
                    </span>
                    <Badge variant='outline'>
                      {formatCellValue(item.pluginName)}
                    </Badge>
                  </div>
                  <div className='mt-2 grid grid-cols-2 gap-2 text-xs sm:grid-cols-5'>
                    <div>
                      <div className='text-muted-foreground'>
                        {currentOffsetLabel}
                      </div>
                      <div className='mt-0.5 font-mono font-medium'>
                        {summary.offset}
                      </div>
                    </div>
                    <div>
                      <div className='text-muted-foreground'>{targetLabel}</div>
                      <div className='mt-0.5 font-mono font-medium'>
                        {summary.target}
                      </div>
                    </div>
                    <div>
                      <div className='text-muted-foreground'>
                        {splitCountLabel}
                      </div>
                      <div className='mt-0.5 font-mono font-medium'>
                        {summary.splitCount}
                      </div>
                    </div>
                    <div>
                      <div className='text-muted-foreground'>
                        {progressLabel}
                      </div>
                      <div className='mt-0.5 font-mono font-medium'>
                        {summary.progress}
                      </div>
                    </div>
                    <div>
                      <div className='text-muted-foreground'>
                        {decodeStrategyLabel}
                      </div>
                      <div className='mt-0.5 font-mono font-medium'>
                        {formatCellValue(item.decodeStrategy)}
                      </div>
                    </div>
                  </div>
                </div>
              );
            })}
          </div>
        ) : null}

        {sinks.length > 0 ? (
          <div className='space-y-4 pt-2'>
            <div className='flex items-center gap-2 text-xs font-semibold uppercase tracking-wider text-muted-foreground'>
              <CheckCheck className='size-3.5 text-emerald-500' />
              <span>下游提交状态 / 2PC 事务保证 (Sinks) ({sinks.length})</span>
            </div>
            {sinks.map((sink, sIdx) => {
              const sinkNorm = sink.normalizedProgress;
              return (
                <div
                  key={sink.actionName || sIdx}
                  className='space-y-3.5 rounded-lg border border-emerald-500/30 bg-emerald-500/5 p-4 shadow-xs'
                >
                  <div className='flex flex-wrap items-center justify-between gap-2 border-b border-border/50 pb-3'>
                    <div className='flex items-center gap-2.5'>
                      <div className='flex size-8 items-center justify-center rounded-md bg-emerald-500/10 text-emerald-600 dark:text-emerald-400'>
                        <CheckCheck className='size-4' />
                      </div>
                      <div>
                        <div className='flex items-center gap-2'>
                          <span className='text-sm font-semibold text-foreground'>
                            {sink.actionName || `Sink[${sIdx}]`}
                          </span>
                          <Badge
                            variant='outline'
                            className='font-mono text-[11px] border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300'
                          >
                            {sink.pluginName || 'Sink'}
                          </Badge>
                        </div>
                        <div className='text-[11px] text-muted-foreground'>
                          {t('checkpointTwoPhaseCommit')}
                        </div>
                      </div>
                    </div>
                    <Badge
                      variant='outline'
                      className='gap-1.5 border-emerald-500/40 bg-emerald-500/10 px-2 py-0.5 text-xs text-emerald-700 dark:text-emerald-300'
                    >
                      <span className='size-1.5 rounded-full bg-emerald-500' />
                      <span>已预提交 (Prepared)</span>
                    </Badge>
                  </div>

                  <div className='grid grid-cols-1 gap-3 sm:grid-cols-3'>
                    <div className='rounded-lg border border-border/60 bg-background/80 p-3 shadow-xs'>
                      <div className='text-xs text-muted-foreground'>
                        提交机制
                      </div>
                      <div className='mt-1 text-sm font-semibold text-foreground'>
                        {sinkNorm?.primaryValue ||
                          '两阶段提交 (2PC / Checkpoint)'}
                      </div>
                    </div>
                    <div className='rounded-lg border border-border/60 bg-background/80 p-3 shadow-xs'>
                      <div className='text-xs text-muted-foreground'>
                        写入阶段
                      </div>
                      <div className='mt-1 text-sm font-semibold text-foreground'>
                        {sinkNorm?.secondaryValue || '已完成预提交 (Prepared)'}
                      </div>
                    </div>
                    <div className='rounded-lg border border-border/60 bg-background/80 p-3 shadow-xs'>
                      <div className='text-xs text-muted-foreground'>
                        待提交数据分块
                      </div>
                      <div className='mt-1 text-sm font-semibold text-foreground'>
                        {sink.chunksTotal ?? 1} 个分块 (
                        {formatSizeBytes(sink.stateBytesTotal ?? 0)})
                      </div>
                    </div>
                  </div>

                  {Array.isArray(sinkNorm?.subtaskProgress) &&
                    sinkNorm.subtaskProgress.length > 0 && (
                      <div className='overflow-hidden rounded-md border border-border/50 bg-background/70 shadow-xs'>
                        <Table>
                          <TableHeader className='bg-muted/10'>
                            <TableRow>
                              <TableHead className='h-7 py-1 text-xs'>
                                Subtask
                              </TableHead>
                              <TableHead className='h-7 py-1 text-xs'>
                                写入目标
                              </TableHead>
                              <TableHead className='h-7 py-1 text-xs'>
                                Prepared 分块
                              </TableHead>
                              <TableHead className='h-7 py-1 text-xs'>
                                状态大小
                              </TableHead>
                              <TableHead className='h-7 py-1 text-xs'>
                                事务状态
                              </TableHead>
                            </TableRow>
                          </TableHeader>
                          <TableBody>
                            {sinkNorm.subtaskProgress.map((sub) => (
                              <TableRow
                                key={sub.subtaskIndex}
                                className='hover:bg-muted/20'
                              >
                                <TableCell className='py-1.5 font-mono text-xs font-medium'>
                                  Subtask #{sub.subtaskIndex}
                                </TableCell>
                                <TableCell className='py-1.5 font-mono text-xs text-muted-foreground'>
                                  {sub.target ||
                                    `${sink.pluginName}-${sub.subtaskIndex}`}
                                </TableCell>
                                <TableCell className='py-1.5 font-mono text-xs font-semibold text-foreground'>
                                  {sub.chunks ?? 1}
                                </TableCell>
                                <TableCell className='py-1.5 font-mono text-xs'>
                                  {formatSizeBytes(sub.bytes ?? 0)}
                                </TableCell>
                                <TableCell className='py-1.5 text-xs'>
                                  <Badge
                                    variant='outline'
                                    className='border-emerald-500/40 bg-emerald-500/10 px-1.5 py-0 text-[10px] text-emerald-700 dark:text-emerald-300'
                                  >
                                    {sub.status || 'PREPARED'}
                                  </Badge>
                                </TableCell>
                              </TableRow>
                            ))}
                          </TableBody>
                        </Table>
                      </div>
                    )}
                </div>
              );
            })}
          </div>
        ) : null}

        {unsupportedSources.length > 0 ? (
          <details className='group rounded-lg border border-border/60 bg-background/60'>
            <CheckpointDetailsSummary className='py-3 text-sm font-medium'>
              <span>
                {unsupportedLabel} ({unsupportedSources.length})
              </span>
            </CheckpointDetailsSummary>
            <div className='border-t border-border/50 p-3'>
              <div className='space-y-3'>
                {unsupportedSources.map((item, index) => (
                  <CheckpointInspectMiniObject
                    key={`${item.actionName || index}`}
                    title={String(item.actionName || unsupportedLabel)}
                    value={item}
                  />
                ))}
              </div>
            </div>
          </details>
        ) : null}
      </div>
    </CheckpointInspectSectionShell>
  );
}

export function CheckpointInspectOverviewSection({
  result,
  t,
}: {
  result: RuntimeStorageCheckpointInspectResult | null;
  t: (key: string) => string;
}) {
  const summary = buildCheckpointInspectSummary(result);
  const completed = result?.completed_checkpoint;
  const pipeline = result?.pipeline_state;

  return (
    <div className='rounded-lg border border-border/50 bg-background/70 px-4 py-2.5 text-xs shadow-2xs'>
      <div className='flex flex-wrap items-center justify-between gap-3'>
        <div className='flex flex-wrap items-center gap-x-5 gap-y-1.5 text-muted-foreground'>
          <div className='flex items-center gap-1.5'>
            <span className='text-muted-foreground/80'>{t('pipeline')}:</span>
            <span className='font-mono font-semibold text-foreground'>
              #{String(completed?.pipelineId ?? pipeline?.pipelineId ?? 1)}
            </span>
          </div>
          <span className='text-border/60'>·</span>
          <div className='flex items-center gap-1.5'>
            <span className='text-muted-foreground/80'>{t('jobId') || '作业 ID'}:</span>
            <span className='font-mono font-medium text-foreground'>
              {String(completed?.jobId || pipeline?.jobId || '-')}
            </span>
          </div>
          <span className='text-border/60'>·</span>
          <div className='flex items-center gap-1.5'>
            <span className='text-muted-foreground/80'>{t('triggered') || '触发'}:</span>
            <span className='font-mono text-foreground'>
              {renderCheckpointFieldValue('triggerTimestamp', completed?.triggerTimestamp)}
            </span>
          </div>
          <span className='text-border/60'>·</span>
          <div className='flex items-center gap-1.5'>
            <span className='text-muted-foreground/80'>{t('completed') || '完成'}:</span>
            <span className='font-mono text-foreground'>
              {renderCheckpointFieldValue('completedTimestamp', completed?.completedTimestamp)}
            </span>
          </div>
        </div>

        <details className='group text-xs'>
          <summary className='flex cursor-pointer list-none items-center gap-1 text-muted-foreground transition-colors hover:text-foreground'>
            <span>{t('rawDetails') || '更多元数据'}</span>
            <ChevronRight className='size-3.5 transition-transform duration-200 group-open:rotate-90' />
          </summary>
          <div className='mt-2.5 overflow-hidden rounded-md border border-border/50 bg-background'>
            <Table>
              <TableHeader className='bg-muted/30'>
                <TableRow>
                  {summary.map((item) => (
                    <TableHead key={item.label} className='h-7 py-1 text-[11px] font-medium'>
                      {item.label}
                    </TableHead>
                  ))}
                </TableRow>
              </TableHeader>
              <TableBody>
                <TableRow className='hover:bg-transparent'>
                  {summary.map((item) => (
                    <TableCell key={item.label} className='py-1.5 font-mono text-[11px]'>
                      {renderCheckpointFieldValue(item.key, item.value)}
                    </TableCell>
                  ))}
                </TableRow>
              </TableBody>
            </Table>
          </div>
        </details>
      </div>
    </div>
  );
}

export function CheckpointInspectRawDetailsSection({
  result,
  t,
}: {
  result: RuntimeStorageCheckpointInspectResult | null;
  t: (key: string) => string;
}) {
  return (
    <details className='group rounded-lg border border-border/60 bg-background/60'>
      <CheckpointDetailsSummary className='px-4 py-3 text-sm font-medium'>
        <span>{t('rawDetails')}</span>
      </CheckpointDetailsSummary>
      <div className='space-y-4 border-t border-border/50 p-4'>
        <CheckpointInspectObjectSection
          title={t('completedCheckpoint')}
          value={result?.completed_checkpoint}
          defaultOpen={false}
        />
        <CheckpointInspectObjectSection
          title={t('pipelineState')}
          value={result?.pipeline_state}
          defaultOpen={false}
        />
      </div>
    </details>
  );
}

export function CheckpointInspectPrimaryTableSection({
  title,
  result,
  sourceStateTitle,
  decodeStrategyLabel,
  coordinatorLabel,
  rawDetailsLabel,
  unsupportedLabel,
}: {
  title: string;
  result: RuntimeStorageCheckpointInspectResult | null;
  sourceStateTitle: string;
  decodeStrategyLabel: string;
  coordinatorLabel: string;
  rawDetailsLabel: string;
  unsupportedLabel: string;
}) {
  const rows = buildCheckpointActionViewModels(result);
  return (
    <CheckpointInspectSectionShell title={title}>
      {rows.length > 0 ? (
        <div className='space-y-4'>
          <div className='hidden rounded-md border border-border/50 bg-muted/10 px-3 py-2 text-xs font-medium text-muted-foreground xl:grid xl:grid-cols-[minmax(0,2fr)_100px_100px_110px_100px_160px_160px] xl:gap-3'>
            <div>Action</div>
            <div>Parallelism</div>
            <div>Subtasks</div>
            <div>Chunks</div>
            <div>Acked</div>
            <div>Latest Ack</div>
            <div>{decodeStrategyLabel}</div>
          </div>
          {rows.map((row) => {
            const actionState = row.actionState || {};
            const statistics = row.taskStatistics || {};
            const sourceSubtasks = Array.isArray(row.sourceState?.subtasks)
              ? (row.sourceState?.subtasks as Record<string, unknown>[])
              : [];
            const subtaskRows = buildCheckpointSubtaskRows(row);
            const subtaskSummaryRows =
              summarizeCheckpointSubtaskMetrics(subtaskRows);

            return (
              <details
                key={row.key}
                className='group rounded-lg border border-border/60 bg-background/60'
              >
                <CheckpointDetailsSummary className='py-3'>
                  <div className='grid gap-2 text-sm xl:grid-cols-[minmax(0,2fr)_100px_100px_110px_100px_160px_160px] xl:items-center xl:gap-3'>
                    <div className='min-w-0 font-medium'>
                      <span className='break-all'>{row.actionName || '-'}</span>
                    </div>
                    <div>{formatCellValue(actionState.parallelism)}</div>
                    <div>{formatCellValue(actionState.subtaskCount)}</div>
                    <div>
                      {formatCellValue(actionState.coordinatorStateChunks)}
                    </div>
                    <div>
                      {formatCellValue(statistics.acknowledgedSubtasks)}
                    </div>
                    <div>
                      {renderCheckpointFieldValue(
                        'latestAckTimestamp',
                        statistics.latestAckTimestamp,
                      )}
                    </div>
                    <div>
                      {formatCellValue(row.sourceState?.decodeStrategy)}
                    </div>
                  </div>
                </CheckpointDetailsSummary>
                <div className='space-y-4 border-t border-border/50 p-3'>
                  <CheckpointInspectInlineTable
                    title='Subtasks Summary'
                    columns={[
                      {key: 'metric', label: 'Metric'},
                      {key: 'Splits', label: 'Splits'},
                      {key: 'Bytes', label: 'Bytes'},
                      {key: 'Chunks', label: 'Chunks'},
                      {key: 'State Size', label: 'State Size'},
                    ]}
                    rows={subtaskSummaryRows}
                  />

                  <CheckpointInspectInlineTable
                    title='Subtasks'
                    columns={[
                      {key: 'subtaskIndex', label: 'Subtask'},
                      {key: 'splitCount', label: 'Splits'},
                      {key: 'bytes', label: 'Bytes'},
                      {key: 'chunks', label: 'Chunks'},
                      {key: 'stateSize', label: 'State Size'},
                      {key: 'status', label: 'Status'},
                      {key: 'ackTimestamp', label: 'Ack Timestamp'},
                    ]}
                    rows={subtaskRows as unknown as Record<string, unknown>[]}
                  />

                  {row.sourceState ? (
                    <details className='group rounded-md border border-border/50 bg-muted/5'>
                      <CheckpointDetailsSummary className='py-3 text-sm font-medium'>
                        <span>
                          {sourceStateTitle} / {rawDetailsLabel}
                        </span>
                      </CheckpointDetailsSummary>
                      <div className='space-y-3 border-t border-border/50 p-3'>
                        <CheckpointInspectMiniObject
                          title={coordinatorLabel}
                          value={
                            row.sourceState.coordinator as
                              | Record<string, unknown>
                              | undefined
                          }
                        />
                        {sourceSubtasks.map((subtask, subtaskIndex) => {
                          const splits = Array.isArray(subtask.splits)
                            ? (subtask.splits as Record<string, unknown>[])
                            : [];
                          return (
                            <div
                              key={`${row.key}-split-group-${subtaskIndex}`}
                              className='rounded-md border border-border/50 p-3'
                            >
                              <div className='mb-3 text-sm font-medium'>
                                Subtask {formatCellValue(subtask.subtaskIndex)}
                              </div>
                              <div className='space-y-2'>
                                {splits.length > 0 ? (
                                  splits.map((split, splitIndex) => (
                                    <CheckpointInspectMiniObject
                                      key={`${row.key}-split-${subtaskIndex}-${splitIndex}`}
                                      title={`Split ${splitIndex + 1}`}
                                      value={split}
                                    />
                                  ))
                                ) : (
                                  <div className='text-sm text-muted-foreground'>
                                    -
                                  </div>
                                )}
                              </div>
                            </div>
                          );
                        })}
                      </div>
                    </details>
                  ) : row.unsupportedSource ? (
                    <CheckpointInspectMiniObject
                      title={unsupportedLabel}
                      value={row.unsupportedSource}
                    />
                  ) : null}
                </div>
              </details>
            );
          })}
        </div>
      ) : (
        <div className='text-sm text-muted-foreground'>-</div>
      )}
    </CheckpointInspectSectionShell>
  );
}

export function CheckpointInspectMetricCard({
  label,
  value,
  valueKey,
}: {
  label: string;
  value: unknown;
  valueKey?: string;
}) {
  return (
    <div className='rounded-lg border border-border/60 bg-muted/10 p-3'>
      <div className='text-xs text-muted-foreground'>{label}</div>
      <div className='mt-1 break-all text-sm font-medium'>
        {renderCheckpointFieldValue(valueKey || label, value)}
      </div>
    </div>
  );
}

function CheckpointInspectInlineTable({
  title,
  columns,
  rows,
}: {
  title: string;
  columns: Array<{key: string; label: string}>;
  rows: Record<string, unknown>[];
}) {
  return (
    <div className='rounded-md border border-border/50'>
      <div className='border-b border-border/50 px-3 py-2 text-xs font-medium text-muted-foreground'>
        {title}
      </div>
      <Table>
        <TableHeader>
          <TableRow>
            {columns.map((column) => (
              <TableHead key={column.key}>{column.label}</TableHead>
            ))}
          </TableRow>
        </TableHeader>
        <TableBody>
          {rows.length > 0 ? (
            rows.map((row, rowIndex) => (
              <TableRow key={`${title}-${rowIndex}`}>
                {columns.map((column) => (
                  <TableCell key={column.key}>
                    {renderCheckpointFieldValue(column.key, row[column.key])}
                  </TableCell>
                ))}
              </TableRow>
            ))
          ) : (
            <TableRow>
              <TableCell
                colSpan={columns.length}
                className='text-center text-muted-foreground'
              >
                -
              </TableCell>
            </TableRow>
          )}
        </TableBody>
      </Table>
    </div>
  );
}

function CheckpointInspectMiniObject({
  title,
  value,
}: {
  title: string;
  value?: Record<string, unknown> | null;
}) {
  const entries = value ? Object.entries(value) : [];
  return (
    <div className='rounded-md border border-border/50 p-3'>
      <div className='mb-2 text-xs font-medium text-muted-foreground'>
        {title}
      </div>
      {entries.length > 0 ? (
        <div className='grid gap-2 md:grid-cols-2'>
          {entries.map(([key, entryValue]) => (
            <div
              key={key}
              className='rounded border border-border/40 bg-muted/10 p-2'
            >
              <div className='text-[11px] text-muted-foreground'>{key}</div>
              <div className='mt-1 break-all text-sm'>
                {renderCheckpointFieldValue(key, entryValue)}
              </div>
            </div>
          ))}
        </div>
      ) : (
        <div className='text-sm text-muted-foreground'>-</div>
      )}
    </div>
  );
}

export function CheckpointInspectDialog({
  open,
  onOpenChange,
  result,
  t,
  onResultUpdate,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  result: RuntimeStorageCheckpointInspectResult | null;
  t: (key: string) => string;
  onResultUpdate?: (newResult: RuntimeStorageCheckpointInspectResult) => void;
}) {
  const [activeTab, setActiveTab] = useState('overview');

  const [activeResult, setActiveResult] =
    useState<RuntimeStorageCheckpointInspectResult | null>(result);
  useEffect(() => {
    setActiveResult(result);
  }, [result]);

  const [selectedConnector, setSelectedConnector] =
    useState<string>('MySQL-CDC');
  const [customConnector, setCustomConnector] = useState<string>('');
  const [isDecoding, setIsDecoding] = useState<boolean>(false);
  const [showManualConnector, setShowManualConnector] =
    useState<boolean>(false);

  const completed = activeResult?.completed_checkpoint;
  const pipeline = activeResult?.pipeline_state;
  const checkpointId =
    completed?.checkpointId !== undefined && completed?.checkpointId !== null
      ? String(completed.checkpointId)
      : pipeline?.checkpointId !== undefined
        ? String(pipeline.checkpointId)
        : '-';
  const status =
    typeof completed?.status === 'string'
      ? completed.status
      : typeof pipeline?.status === 'string'
        ? pipeline.status
        : 'COMPLETED';

  const hasSourceStates =
    Array.isArray(activeResult?.source_state_inspect?.sources) &&
    activeResult.source_state_inspect.sources.length > 0;

  const handleManualDecode = useCallback(async () => {
    const clusterId = activeResult?.cluster_id;
    const path = activeResult?.path;
    if (!clusterId || !path) {
      toast.error(t('checkpointInspectUnavailable') || '当前快照路径不可用');
      return;
    }
    const targetConnector =
      selectedConnector === 'custom'
        ? customConnector.trim()
        : selectedConnector.trim();
    if (!targetConnector) {
      toast.error(t('selectOrInputConnector') || '请选择或输入源端连接器');
      return;
    }
    setIsDecoding(true);
    try {
      const res = await services.cluster.inspectCheckpointRuntimeStorageSafe(
        clusterId,
        {
          path,
          source_connector: targetConnector,
        },
      );
      if (!res.success || !res.data) {
        toast.error(
          res.error || t('checkpointInspectFailed') || '位点解析失败',
        );
        return;
      }
      setActiveResult(res.data);
      onResultUpdate?.(res.data);
      const decodedCount = res.data.source_state_inspect?.sources?.length ?? 0;
      if (decodedCount > 0) {
        toast.success(
          t('checkpointSourceStateDecoded') || '源端位点解析成功',
        );
        setShowManualConnector(false);
      } else {
        const warning = res.data.source_state_inspect?.warnings?.[0];
        toast.warning(
          warning ||
            t('checkpointSourceStateEmpty') ||
            '未能通过所选连接器匹配到快照算子',
        );
      }
    } finally {
      setIsDecoding(false);
    }
  }, [
    activeResult?.cluster_id,
    activeResult?.path,
    customConnector,
    onResultUpdate,
    selectedConnector,
    t,
  ]);

  const triggerTs =
    typeof completed?.triggerTimestamp === 'number'
      ? completed.triggerTimestamp
      : typeof completed?.triggerTimestamp === 'string'
        ? Number(completed.triggerTimestamp)
        : undefined;
  const completedTs =
    typeof completed?.completedTimestamp === 'number'
      ? completed.completedTimestamp
      : typeof completed?.completedTimestamp === 'string'
        ? Number(completed.completedTimestamp)
        : undefined;
  const durationMs =
    typeof completed?.durationMillis === 'number'
      ? completed.durationMillis
      : triggerTs !== undefined &&
          completedTs !== undefined &&
          !Number.isNaN(triggerTs) &&
          !Number.isNaN(completedTs)
        ? Math.max(0, completedTs - triggerTs)
        : undefined;
  const duration = durationMs !== undefined ? `${durationMs} ms` : '-';

  const stateSizeBytes =
    typeof completed?.stateSize === 'number'
      ? completed.stateSize
      : typeof pipeline?.stateBytes === 'number'
        ? pipeline.stateBytes
        : undefined;
  const stateSizeFormatted =
    stateSizeBytes !== undefined
      ? formatSizeBytes(stateSizeBytes)
      : completed?.stateSize !== undefined && completed?.stateSize !== null
        ? String(completed.stateSize)
        : '-';

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        aria-describedby={undefined}
        className='arc-compact h-[85vh]! w-[min(94vw,1200px)]!'
        bodyClassName='flex min-h-0 flex-1 flex-col p-0! overflow-hidden'
        title={
          <span className='flex flex-wrap items-center gap-2.5 pr-4'>
            <span className='flex size-7 shrink-0 items-center justify-center rounded-lg bg-primary/10 text-primary'>
              <Activity className='size-4' />
            </span>
            <span>{t('checkpointFileDetails')}</span>
            <Badge
              variant='outline'
              className='font-mono text-xs px-2 py-0'
            >
              #{checkpointId}
            </Badge>
            {renderCheckpointFieldValue('status', status, (value) => t(`checkpointStatusValues.${checkpointStatusLabelKey(value)}`))}
            <span className='ml-auto flex items-center gap-2'>
              <span className='inline-flex items-center gap-1.5 rounded-md border border-border/60 bg-background/80 px-2.5 py-1 text-xs font-normal text-muted-foreground shadow-xs'>
                <Clock3 className='size-3.5 text-primary' />
                <span className='font-mono font-medium text-foreground'>
                  {duration}
                </span>
              </span>
              <span className='inline-flex items-center gap-1.5 rounded-md border border-border/60 bg-background/80 px-2.5 py-1 text-xs font-normal text-muted-foreground shadow-xs'>
                <HardDrive className='size-3.5 text-emerald-500' />
                <span className='font-mono font-medium text-foreground'>
                  {stateSizeFormatted}
                </span>
              </span>
            </span>
          </span>
        }
      >
        <div className='border-b border-border/60 bg-muted/15 px-5 py-2.5 shrink-0'>
          <div className='flex items-center justify-between gap-2 rounded-md border border-border/50 bg-background/60 px-3 py-1.5 text-xs'>
            <div className='flex min-w-0 items-center gap-2'>
              <FileCode className='size-3.5 shrink-0 text-muted-foreground' />
              <TruncatedText
                text={activeResult?.path}
                mode='path'
                mono
                className='min-w-0 text-[11px] text-muted-foreground'
              />
            </div>
            <div className='flex shrink-0 items-center gap-1'>
              <CopyButton
                value={activeResult?.path ?? ''}
                label={t('copyPath')}
                variant='plain'
                className='h-6 px-2 text-[11px]'
                disabled={!activeResult?.path}
              />
              <CopyButton
                value={activeResult ? JSON.stringify(activeResult, null, 2) : ''}
                label={t('copyJson')}
                variant='plain'
                className='h-6 px-2 text-[11px]'
                disabled={!activeResult}
              />
            </div>
          </div>
        </div>

        <Tabs
          value={activeTab}
          onValueChange={setActiveTab}
          className='flex min-h-0 flex-1 flex-col'
        >
          <div className='border-b border-border/60 bg-background px-6 py-2 shrink-0'>
            <TabsList>
              <TabsTrigger value='overview'>
                <span className='inline-flex items-center gap-1.5'>
                  <Activity className='size-3.5 text-primary' />
                  {t('tabOverviewAndSources')}
                </span>
              </TabsTrigger>
              <TabsTrigger value='actions'>
                <span className='inline-flex items-center gap-1.5'>
                  <Layers className='size-3.5 text-indigo-500' />
                  {t('tabActionsAndSubtasks')}
                </span>
              </TabsTrigger>
            </TabsList>
          </div>

          <div className='min-h-0 flex-1 overflow-y-auto overflow-x-clip bg-muted/10 p-6'>
            <TabsContent
              value='overview'
              className='mt-0! space-y-4 outline-hidden'
            >
              <CheckpointInspectOverviewSection result={activeResult} t={t} />

              {(!hasSourceStates || showManualConnector) && (
                <div className='rounded-xl border border-primary/20 bg-primary/5 p-4 shadow-2xs space-y-3 dark:border-primary/25 dark:bg-primary/10'>
                  <div className='flex items-start gap-2.5'>
                    <div className='mt-0.5 flex size-6 shrink-0 items-center justify-center rounded-md bg-primary/15 text-primary'>
                      <Sparkles className='size-3.5' />
                    </div>
                    <div className='min-w-0 flex-1'>
                      <div className='flex items-center justify-between gap-2'>
                        <div className='flex items-center gap-2'>
                          <span className='text-xs font-semibold text-foreground'>
                            {t('manualSpecifyConnector')}
                          </span>
                          <HelpPopover
                            label={t('manualSpecifyConnector')}
                            content={t('manualSpecifyConnectorDesc')}
                            data-testid='checkpoint-manual-connector-hint'
                          />
                        </div>
                        {hasSourceStates && (
                          <Button
                            variant='ghost'
                            size='sm'
                            className='h-6 px-2 text-[11px] text-muted-foreground hover:text-foreground'
                            onClick={() => setShowManualConnector(false)}
                          >
                            收起 / Close
                          </Button>
                        )}
                      </div>
                    </div>
                  </div>

                  <div className='flex flex-wrap items-center gap-2 pt-1'>
                    <Select
                      value={selectedConnector}
                      onValueChange={setSelectedConnector}
                    >
                      <SelectTrigger className='h-8.5 w-[280px] bg-background text-xs'>
                        <SelectValue
                          placeholder={
                            t('selectOrInputConnector') || '选择源端连接器'
                          }
                        />
                      </SelectTrigger>
                      <SelectContent>
                        {PRESET_STREAMING_CONNECTORS.map((c) => (
                          <SelectItem
                            key={c.value}
                            value={c.value}
                            className='text-xs'
                          >
                            {c.value === 'custom'
                              ? t('presetCustomConnector')
                              : c.label}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>

                    {selectedConnector === 'custom' && (
                      <Input
                        value={customConnector}
                        onChange={(e) => setCustomConnector(e.target.value)}
                        placeholder={
                          t('customConnectorPlaceholder') ||
                          '例如: MySQL-CDC 或 Kafka'
                        }
                        className='h-8.5 w-[200px] bg-background text-xs font-mono'
                      />
                    )}

                    <Button
                      size='sm'
                      className='h-8.5 gap-1.5 px-3 text-xs shadow-xs'
                      onClick={handleManualDecode}
                      disabled={isDecoding}
                    >
                      {isDecoding ? (
                        <Loader2 className='size-3.5 animate-spin' />
                      ) : (
                        <Zap className='size-3.5' />
                      )}
                      <span>
                        {isDecoding
                          ? t('decodingOffset') || '正在解析...'
                          : t('decodeOffsetAction') || '解析位点'}
                      </span>
                    </Button>
                  </div>
                </div>
              )}

              <CheckpointInspectSourceHighlightsSection
                title={t('checkpointSourceState')}
                result={activeResult}
                decodeStrategyLabel={t('decodeStrategy')}
                splitCountLabel={t('splitCount')}
                warningsLabel={t('warnings')}
                unsupportedLabel={t('unsupportedSources')}
                currentOffsetLabel={t('currentOffset')}
                targetLabel={t('sourceTarget')}
                progressLabel={t('sourceProgress')}
                onToggleManual={() => setShowManualConnector((prev) => !prev)}
                isManualOpen={showManualConnector}
                reSpecifyLabel={t('reSpecifyConnector')}
              />
            </TabsContent>

            <TabsContent
              value='actions'
              className='mt-0! space-y-4 outline-hidden'
            >
              <CheckpointInspectPrimaryTableSection
                title={t('operatorActions') || t('actions')}
                result={activeResult}
                sourceStateTitle={t('checkpointSourceState')}
                decodeStrategyLabel={t('decodeStrategy')}
                coordinatorLabel={t('coordinator')}
                unsupportedLabel={t('unsupportedSources')}
                rawDetailsLabel={t('rawDetails')}
              />
            </TabsContent>
          </div>
        </Tabs>
      </DialogContent>
    </Dialog>
  );
}
