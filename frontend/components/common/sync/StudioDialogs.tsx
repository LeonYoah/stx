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

import dynamic from 'next/dynamic';
import {useEffect, useMemo, useState, type CSSProperties, type ReactNode} from 'react';
import {useTranslations} from 'next-intl';
import {
  ArrowRight,
  ChevronDown,
  ChevronRight,
  CircleAlert,
  CircleCheck,
  CircleHelp,
  Lightbulb,
  Search,
  TriangleAlert,
} from 'lucide-react';
import {AnimatedExternalLinkIcon as ExternalLink} from '@/components/icons/animated';
import {Badge} from '@/components/ui/badge';
import {Button} from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
} from '@/components/arc/dialog/dialog';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {Input} from '@/components/ui/input';
import {SankeyChart} from '@/components/charts/sankey-chart';
import {Sparkline} from '@/components/charts/sparkline';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import {Popover, PopoverContent, PopoverTrigger} from '@/components/ui/popover';
import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
} from '@/components/ui/tooltip';
import {cn} from '@/lib/utils';
import {ExpandableTextPanel, HelpPopover} from '@/components/common/layout';
import type {SyncJobInstance, SyncValidateResult} from '@/lib/services/sync';
import {
  buildMetricGroups,
  buildMetricFlowBar,
  buildMetricFlowSankey,
  buildPairedMetricRows,
  buildPerTableMetricRows,
  formatByteParts,
  formatByteRateCompact,
  formatByteRateParts,
  formatBytesCompact,
  formatMetricCompactValue,
  formatMetricDisplayValue,
  formatMetricWithUnit,
  formatRateDisplay,
  getJobSubmittedScript,
  getMetricValue,
  isZeroMetricValue,
  resolveMetricByteTotals,
  summarizeMetricFlow,
  toObject,
  type MetricFlowBarSegmentKey,
  type MetricFlowTone,
  type MetricUnitMode,
  type UserFacingErrorState,
} from './sync-studio-utils';
import {useWriteRateSparkline} from './job-detail/metric-timeseries';
import {TREND_COLORS, colorByTable} from './job-detail/metrics-trend-data';
import {buildMetricTableAlignment, extractAlignmentVerticesFromJobDag} from './metric-table-alignment';
import {CopyButton} from '@/components/arc/copy-button/copy-button';

const MonacoEditor = dynamic(() => import('@monaco-editor/react'), {
  ssr: false,
});

export function StudioErrorDiagnosticsView({
  error,
  className,
}: {
  error: UserFacingErrorState | null;
  className?: string;
}) {
  const t = useTranslations('workbenchStudio');
  const [rawExpanded, setRawExpanded] = useState(false);

  if (!error) {
    return null;
  }

  const copyText = error.raw
    ? `${error.title}\n${error.description}\n\n[Details]\n${error.raw}`
    : `${error.title}\n${error.description}`;

  const getCategoryBadge = () => {
    switch (error.category) {
      case 'connector':
        return <Badge variant='outline' className='border-amber-500/30 bg-amber-500/10 text-amber-600 dark:text-amber-400'>{t('connectorMissingBadge')}</Badge>;
      case 'syntax':
        return <Badge variant='outline' className='border-amber-500/30 bg-amber-500/10 text-amber-600 dark:text-amber-400'>语法解析异常</Badge>;
      case 'schema':
        return <Badge variant='outline' className='border-rose-500/30 bg-rose-500/10 text-rose-600 dark:text-rose-400'>库表结构不匹配</Badge>;
      case 'network':
        return <Badge variant='outline' className='border-orange-500/30 bg-orange-500/10 text-orange-600 dark:text-orange-400'>网络连接超时</Badge>;
      case 'auth':
        return <Badge variant='outline' className='border-red-500/30 bg-red-500/10 text-red-600 dark:text-red-400'>认证授权失败</Badge>;
      case 'runtime':
        return <Badge variant='outline' className='border-destructive/30 bg-destructive/10 text-destructive'>运行时错误</Badge>;
      default:
        return <Badge variant='outline' className='border-destructive/30 bg-destructive/10 text-destructive'>执行未通过</Badge>;
    }
  };

  return (
    <div className={cn('flex flex-col gap-3 rounded-lg border border-destructive/20 bg-destructive/[0.03] p-4', className)}>
      <div className='flex items-center justify-between gap-3'>
        <div className='flex items-center gap-2'>
          <CircleAlert className='size-4 text-destructive shrink-0' />
          <span className='text-sm font-semibold text-foreground'>{error.title}</span>
          {getCategoryBadge()}
        </div>
        <CopyButton
          value={copyText}
          label={t('copyError')}
          variant='plain'
          className='h-7 px-2 text-xs'
        />
      </div>

      <div className='max-h-[40vh] overflow-auto rounded-md border border-destructive/15 bg-background/60 p-3 text-xs leading-relaxed text-foreground font-mono whitespace-pre-wrap break-all'>
        {error.description}
      </div>

      {error.suggestion ? (
        <div className='flex items-start gap-2 rounded-md border border-amber-500/20 bg-amber-500/[0.06] p-3 text-xs text-amber-700 dark:text-amber-300'>
          <Lightbulb className='size-4 shrink-0 text-amber-600 dark:text-amber-400 mt-0.5' />
          <div className='flex-1 leading-relaxed'>
            <span className='font-medium'>排查建议：</span>
            {error.suggestion}
          </div>
        </div>
      ) : null}

      {error.action ? (
        <div className='flex justify-end'>
          <Button asChild size='sm' className='h-8 gap-1.5'>
            <a href={error.action.href} target='_blank' rel='noopener noreferrer'>
              {error.action.label}
              <ExternalLink className='size-3.5' />
            </a>
          </Button>
        </div>
      ) : null}

      {error.raw && error.raw !== error.description ? (
        <div className='mt-1 space-y-1.5'>
          <button
            type='button'
            className='flex items-center gap-1 text-[11px] font-medium text-muted-foreground hover:text-foreground transition-colors'
            onClick={() => setRawExpanded((prev) => !prev)}
          >
            {rawExpanded ? <ChevronDown className='size-3.5' /> : <ChevronRight className='size-3.5' />}
            <span>{rawExpanded ? '收起完整调用堆栈' : '查看完整调用堆栈 (Stacktrace)'}</span>
          </button>
          {rawExpanded ? (
            <ExpandableTextPanel
              title='Stacktrace'
              content={error.raw}
              height={240}
              tone='plain'
              wrap={false}
            />
          ) : null}
        </div>
      ) : null}
    </div>
  );
}

export function StudioActionErrorDialog({
  error,
  onOpenChange,
}: {
  error: UserFacingErrorState | null;
  onOpenChange: (open: boolean) => void;
}) {
  return (
    <Dialog open={error !== null} onOpenChange={onOpenChange}>
      <DialogContent
        aria-describedby={undefined}
        data-testid='studio-action-error-dialog'
        title={error?.title ?? ''}
        className='arc-compact flex h-auto max-h-[85vh]! w-[min(94vw,672px)]! flex-col overflow-hidden'
        bodyClassName='flex min-h-0 flex-1 flex-col overflow-hidden'
      >
        <div className='min-h-0 flex-1 overflow-auto pr-1'>
          <StudioErrorDiagnosticsView error={error} />
        </div>
      </DialogContent>
    </Dialog>
  );
}

export function ValidationResultPanel({result}: {result: SyncValidateResult | null}) {
  const t = useTranslations('workbenchStudio');
  if (!result) {
    return (
      <div className='text-sm text-muted-foreground'>
        {t('noValidationResults')}
      </div>
    );
  }
  const errors = result.errors ?? [];
  const warnings = result.warnings ?? [];
  const checks = result.checks ?? [];
  const hasChecks = checks.length > 0;

  const cleanSummary = (result.summary || '').replace(/^sync:\s*/, '').trim();
  const filteredErrors = errors.filter((item) => {
    const cleanItem = item.replace(/^sync:\s*/, '').trim();
    return cleanItem !== cleanSummary;
  });

  return (
    <div
      className={cn(
        'max-h-[70vh] overflow-auto pr-1',
        hasChecks
          ? 'grid gap-4 lg:grid-cols-[minmax(0,1fr)_360px]'
          : 'flex flex-col gap-4 max-w-3xl mx-auto w-full',
      )}
    >
      <div className='space-y-4'>
        <div className='rounded-lg border border-border/60 bg-background/80 p-4'>
          <div className='flex items-center justify-between gap-3'>
            <div className='flex items-center gap-2'>
              {result.valid ? (
                <CircleCheck className='size-4 text-emerald-500' />
              ) : (
                <CircleAlert className='size-4 text-destructive' />
              )}
              <span className='text-sm font-medium'>{t('conclusion')}</span>
            </div>
            <Badge
              variant='outline'
              className={cn(
                'rounded-sm border px-2 py-0.5 text-[11px]',
                result.valid
                  ? 'border-emerald-200 bg-emerald-50 text-emerald-700 dark:border-emerald-500/30 dark:bg-emerald-500/10 dark:text-emerald-300'
                  : 'border-red-200 bg-red-50 text-red-700 dark:border-red-500/30 dark:bg-red-500/10 dark:text-red-300',
              )}
            >
              {result.valid ? t('passed') : t('notPassed')}
            </Badge>
          </div>
          {cleanSummary ? (
            <div className='mt-2.5 rounded-md bg-muted/30 p-2.5 font-mono text-xs leading-relaxed text-foreground break-all'>
              {cleanSummary}
            </div>
          ) : null}
        </div>

        <div
          className={cn(
            'grid gap-4',
            hasChecks ? 'lg:grid-cols-2' : 'grid-cols-1',
          )}
        >
          {errors.length > 0 ? (
            <div className='rounded-lg border border-border/60 bg-background/80 p-4'>
              <div className='mb-3 flex items-center justify-between'>
                <div className='text-sm font-medium flex items-center gap-1.5'>
                  <CircleAlert className='size-3.5 text-destructive' />
                  <span>{t('errors')}</span>
                </div>
                <Badge variant='outline' className='text-[10px] text-destructive'>
                  {errors.length}
                </Badge>
              </div>
              <div className='space-y-2'>
                {(filteredErrors.length > 0 ? filteredErrors : errors).map((item, index) => (
                  <div
                    key={`${item}-${index}`}
                    className='rounded-md border border-destructive/20 bg-destructive/5 px-3 py-2 text-xs leading-relaxed text-destructive break-all font-mono'
                  >
                    {item.replace(/^sync:\s*/, '')}
                  </div>
                ))}
              </div>
            </div>
          ) : null}

          {warnings.length > 0 ? (
            <div className='rounded-lg border border-border/60 bg-background/80 p-4'>
              <div className='mb-3 flex items-center justify-between'>
                <div className='text-sm font-medium flex items-center gap-1.5'>
                  <TriangleAlert className='size-3.5 text-amber-500' />
                  <span>{t('warnings')}</span>
                </div>
                <Badge variant='outline' className='text-[10px] text-amber-600 dark:text-amber-400'>
                  {warnings.length}
                </Badge>
              </div>
              <div className='space-y-2'>
                {warnings.map((item, index) => (
                  <div
                    key={`${item}-${index}`}
                    className='rounded-md border border-amber-200 bg-amber-50 px-3 py-2 text-xs leading-relaxed text-amber-700 dark:border-amber-500/30 dark:bg-amber-500/10 dark:text-amber-300 break-all'
                  >
                    {item}
                  </div>
                ))}
              </div>
            </div>
          ) : null}
        </div>
      </div>

      {hasChecks ? (
        <div className='rounded-lg border border-border/60 bg-background/80 p-4'>
          <div className='mb-3 flex items-center justify-between'>
            <div className='text-sm font-medium'>{t('connectionChecks')}</div>
            <Badge variant='outline' className='text-[10px]'>
              {checks.length}
            </Badge>
          </div>
          <div className='space-y-3'>
            {checks.map((check, index) => (
              <div
                key={`${check.node_id}-${check.connector_type}-${index}`}
                className='rounded-lg border border-border/50 bg-muted/15 p-3'
              >
                <div className='flex items-start justify-between gap-3'>
                  <div className='space-y-1'>
                    <div className='flex items-center gap-2'>
                      <span className='text-sm font-medium'>
                        {check.connector_type}
                      </span>
                      {check.probe_method ? (
                        <span className='inline-flex items-center rounded px-1.5 py-0.2 text-[10px] font-mono text-muted-foreground bg-muted/60 border border-border/40'>
                          {check.probe_method}
                        </span>
                      ) : null}
                    </div>
                    <div className='text-xs text-muted-foreground'>
                      {check.node_id}
                    </div>
                  </div>
                  <Badge
                    variant='outline'
                    className={cn(
                      'rounded-sm capitalize',
                      check.status === 'success'
                        ? 'border-emerald-200 bg-emerald-50 text-emerald-700 dark:border-emerald-500/30 dark:bg-emerald-500/10 dark:text-emerald-300'
                        : check.status === 'failed'
                          ? 'border-red-200 bg-red-50 text-red-700 dark:border-red-500/30 dark:bg-red-500/10 dark:text-red-300'
                          : check.status === 'incomplete' ||
                              check.severity === 'warning'
                            ? 'border-amber-200 bg-amber-50 text-amber-700 dark:border-amber-500/30 dark:bg-amber-500/10 dark:text-amber-300'
                            : 'border-slate-200 bg-slate-50 text-slate-700 dark:border-slate-500/30 dark:bg-slate-500/10 dark:text-slate-300',
                    )}
                  >
                    {check.status}
                  </Badge>
                </div>
                {check.target ? (
                  <div className='mt-2 break-all rounded-md bg-muted/30 px-2 py-1 font-mono text-[11px] text-muted-foreground'>
                    {check.target}
                  </div>
                ) : null}
                <div className='mt-2 text-xs text-muted-foreground'>
                  {check.message}
                </div>
                {check.table_total || check.duration_ms ? (
                  <div className='mt-1 flex flex-wrap gap-x-3 text-[11px] tabular-nums text-muted-foreground'>
                    {check.table_total ? (
                      <span className='whitespace-nowrap'>
                        {t('connectionTestTables', {
                          checked: check.table_verified ?? 0,
                          total: check.table_total,
                        })}
                      </span>
                    ) : null}
                    {check.duration_ms ? (
                      <span className='whitespace-nowrap'>
                        {t('connectionTestDuration', {
                          seconds: (check.duration_ms / 1000).toFixed(1),
                        })}
                      </span>
                    ) : null}
                  </div>
                ) : null}
              </div>
            ))}
          </div>
        </div>
      ) : null}
    </div>
  );
}

const FLOW_TONE_COLOR: Record<MetricFlowTone, string> = {
  neutral: 'var(--muted-foreground)',
  warning: 'var(--warning)',
  danger: 'var(--danger)',
};

const FLOW_BAR_STYLE: Record<MetricFlowBarSegmentKey, CSSProperties> = {
  committed: {background: 'var(--success)'},
  written: {background: 'var(--success)'},
  pendingCommit: {background: 'var(--info)'},
  backlog: {
    backgroundImage:
      'repeating-linear-gradient(-45deg, color-mix(in oklab, var(--warning) 65%, transparent) 0 4px, color-mix(in oklab, var(--warning) 18%, transparent) 4px 8px)',
  },
};

function formatSharePercent(part: number, total: number): string {
  if (!Number.isFinite(part) || !Number.isFinite(total) || total <= 0 || part <= 0) {
    return '0%';
  }
  const value = (part / total) * 100;
  if (value >= 99.95) {
    return '100%';
  }
  if (value < 0.1) {
    return '<0.1%';
  }
  return `${value.toFixed(1)}%`;
}

function MetricFlowKpi({
  label,
  labelAction,
  value,
  unit,
  tooltip,
  children,
}: {
  label: string;
  labelAction?: ReactNode;
  value: string;
  unit?: string;
  tooltip?: ReactNode;
  children?: ReactNode;
}) {
  const headline = (
    <span className='text-2xl font-medium leading-none tracking-tight tabular-nums text-foreground'>
      {value}
      {unit ? (
        <small className='ml-1 text-xs font-normal text-muted-foreground'>
          {unit}
        </small>
      ) : null}
    </span>
  );
  return (
    <div className='flex flex-col gap-1'>
      <div className='flex items-center gap-2'>
        <span className='text-xs text-muted-foreground'>{label}</span>
        {labelAction}
      </div>
      <span className='inline-flex flex-wrap items-end gap-x-3 gap-y-1.5'>
        {tooltip ? (
          <Tooltip>
            <TooltipTrigger asChild>
              <span className='cursor-default'>{headline}</span>
            </TooltipTrigger>
            <TooltipContent side='bottom' className='text-xs'>
              {tooltip}
            </TooltipContent>
          </Tooltip>
        ) : (
          headline
        )}
        {children}
      </span>
    </div>
  );
}

function MetricFoldRow({
  title,
  hint,
  expanded,
  onToggle,
  trailing,
  children,
}: {
  title: string;
  hint?: string;
  expanded: boolean;
  onToggle: () => void;
  trailing?: ReactNode;
  children: ReactNode;
}) {
  return (
    <div className='border-t-[0.5px] border-border/80 pt-4'>
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <button
          type='button'
          onClick={onToggle}
          aria-expanded={expanded}
          className='flex min-w-0 items-center gap-2 py-1 text-left'
        >
          {expanded ? (
            <ChevronDown className='size-3.5 shrink-0 text-muted-foreground' />
          ) : (
            <ChevronRight className='size-3.5 shrink-0 text-muted-foreground' />
          )}
          <span className='text-sm font-medium text-foreground'>{title}</span>
          {hint ? (
            <span className='truncate text-xs text-muted-foreground'>{hint}</span>
          ) : null}
        </button>
        {expanded && trailing ? (
          <div className='flex flex-wrap items-center gap-2'>{trailing}</div>
        ) : null}
      </div>
      {expanded ? <div className='mt-3'>{children}</div> : null}
    </div>
  );
}

export function MetricsDialogContent({
  job,
  unit = 'rows',
  onOpenTrend,
  onOpenCheckpoint,
}: {
  job: SyncJobInstance | null;
  unit?: MetricUnitMode;
  onOpenTrend?: () => void;
  onOpenCheckpoint?: () => void;
}) {
  const t = useTranslations('workbenchStudio');
  const tMetrics = useTranslations('workbenchStudio.jobDetail.metricsView');
  const rawMetrics = toObject(job?.result_preview?.metrics);
  const isBytes = unit === 'bytes';
  const allMetricGroups = buildMetricGroups(rawMetrics, t).filter(
    (group) => group.key !== 'read' && group.key !== 'write',
  );
  const metricGroups = allMetricGroups
    .map((group) => ({...group, items: group.items.filter((item) => !isZeroMetricValue(item.value))}))
    .filter((group) => group.items.length > 0);
  const zeroMetricItems = allMetricGroups.flatMap((group) =>
    group.items.filter((item) => isZeroMetricValue(item.value)),
  );
  const perTableRows = buildPerTableMetricRows(rawMetrics);
  const metricTableAlignment = useMemo(
    () =>
      buildMetricTableAlignment(
        extractAlignmentVerticesFromJobDag(job?.result_preview?.job_dag),
        rawMetrics,
      ),
    [job?.result_preview?.job_dag, rawMetrics],
  );
  const pairedMetricRows = useMemo(
    () => buildPairedMetricRows(rawMetrics, metricTableAlignment),
    [rawMetrics, metricTableAlignment],
  );
  const [detailsExpanded, setDetailsExpanded] = useState(true);
  const [moreExpanded, setMoreExpanded] = useState(false);
  const [tableSearch, setTableSearch] = useState('');
  const [detailView, setDetailView] = useState<'table' | 'sankey'>('table');
  const [sortByVolume, setSortByVolume] = useState(true);
  const [onlyAnomaly, setOnlyAnomaly] = useState(false);
  const [guideOpen, setGuideOpen] = useState(false);
  const [activeSegment, setActiveSegment] = useState<MetricFlowBarSegmentKey | null>(null);
  const sparklinePoints = useWriteRateSparkline(job, unit);

  useEffect(() => {
    setDetailsExpanded(true);
    setMoreExpanded(false);
    setTableSearch('');
    setDetailView('table');
    setOnlyAnomaly(false);
    setGuideOpen(false);
    setActiveSegment(null);
  }, [job?.id]);

  useEffect(() => {
    setActiveSegment(null);
  }, [unit]);

  const tableCommitAvailable = useMemo(
    () => !isBytes || pairedMetricRows.some((row) => row.hasCommittedBytes),
    [isBytes, pairedMetricRows],
  );
  const showTableBps = useMemo(
    () =>
      isBytes &&
      pairedMetricRows.some(
        (row) => row.sinkBpsNum !== null || row.sourceBpsNum !== null,
      ),
    [isBytes, pairedMetricRows],
  );

  const enrichedPairedRows = useMemo(
    () =>
      pairedMetricRows.map((row) => {
        const readVal = Math.max(0, isBytes ? row.sourceBytesNum : row.sourceCountNum);
        const writeVal = Math.max(0, isBytes ? row.sinkBytesNum : row.sinkCountNum);
        const committedVal = isBytes
          ? tableCommitAvailable
            ? Math.max(0, Math.min(row.committedBytesNum, writeVal))
            : writeVal
          : Math.max(0, Math.min(row.committedCountNum, writeVal));
        const pendingVal = tableCommitAvailable
          ? Math.max(0, writeVal - committedVal)
          : 0;
        const backlogVal = Math.max(0, readVal - writeVal);
        return {
          ...row,
          readVal,
          writeVal,
          committedVal,
          pendingVal,
          backlogVal,
          scaleVal: Math.max(readVal, writeVal),
          hasAnomaly: pendingVal > 0 || backlogVal > 0,
        };
      }),
    [isBytes, pairedMetricRows, tableCommitAvailable],
  );

  const anomalyCount = useMemo(
    () => enrichedPairedRows.filter((row) => row.hasAnomaly).length,
    [enrichedPairedRows],
  );

  const filteredPairedRows = useMemo(() => {
    let list = enrichedPairedRows;
    if (onlyAnomaly && anomalyCount > 0) {
      list = list.filter((row) => row.hasAnomaly);
    }
    if (tableSearch.trim()) {
      const q = tableSearch.trim().toLowerCase();
      list = list.filter(
        (r) =>
          r.sourceTable.toLowerCase().includes(q) ||
          r.sinkTable.toLowerCase().includes(q) ||
          r.sourceNode.toLowerCase().includes(q) ||
          r.sinkNode.toLowerCase().includes(q),
      );
    }
    if (sortByVolume) {
      return [...list].sort((a, b) => b.scaleVal - a.scaleVal);
    }
    return list;
  }, [anomalyCount, enrichedPairedRows, onlyAnomaly, sortByVolume, tableSearch]);

  const flowSankey = useMemo(() => {
    const tableColors = colorByTable(
      pairedMetricRows.map((row) => row.sinkTable || row.sinkNode),
    );
    return buildMetricFlowSankey(rawMetrics, {
      unit,
      labels: {
        committed: tMetrics('pipeline.committed'),
        written: tMetrics('flow.written'),
        pendingCommit: tMetrics('flow.pendingCommit'),
        backlog: tMetrics('flow.backlog'),
        otherSources: (count) => tMetrics('flow.otherSources', {count}),
        otherSink: tMetrics('flow.otherSink'),
      },
      colors: {
        table: ({sinkLabel, srcLabel}) =>
          tableColors.get(sinkLabel) ?? tableColors.get(srcLabel) ?? 'var(--muted-foreground)',
        outcome: TREND_COLORS.committed,
        pending: 'var(--info)',
        warning: 'var(--warning)',
      },
      maxLinks: 8,
    });
  }, [pairedMetricRows, rawMetrics, tMetrics, unit]);

  const sankeyLabels = useMemo(
    () => ({
      label: tMetrics.raw('sankey.label'),
      tableCaption: tMetrics.raw('sankey.tableCaption'),
      flow: tMetrics.raw('sankey.flow'),
      value: isBytes ? tMetrics.raw('sankey.valueBytes') : tMetrics.raw('sankey.value'),
      shareOfSource: tMetrics.raw('sankey.shareOfSource'),
      flowRow: tMetrics.raw('sankey.flowRow'),
      nodes: tMetrics.raw('sankey.nodes'),
      nodeFlows: tMetrics.raw('sankey.nodeFlows'),
      tooltipFlows: tMetrics.raw('sankey.tooltipFlows'),
      from: tMetrics.raw('sankey.from'),
      to: tMetrics.raw('sankey.to'),
      more: tMetrics.raw('sankey.more'),
      linkShare: tMetrics.raw('sankey.linkShare'),
      noFlows: tMetrics.raw('sankey.noFlows'),
      empty: tMetrics.raw('sankey.empty'),
    }),
    [isBytes, tMetrics],
  );

  if (!job) {
    return (
      <div className='flex items-center justify-center p-8 text-sm text-muted-foreground'>
        {t('noMetrics')}
      </div>
    );
  }
  const submitSpecObj = (job.submit_spec ?? {}) as Record<string, unknown>;
  const isK8sApp =
    submitSpecObj['execution_backend'] === 'kubernetes_application';
  const statusLower = String(job.status || '').toLowerCase();
  const isTerminalStatus =
    statusLower === 'success' ||
    statusLower === 'finished' ||
    statusLower === 'failed' ||
    statusLower === 'canceled' ||
    statusLower === 'cancelled' ||
    statusLower === 'savepoint_done';

  if (Object.keys(rawMetrics).length === 0) {
    return (
      <div className='flex flex-col items-center justify-center gap-2 p-8 text-center text-sm text-muted-foreground'>
        <span>{t('noMetricsOutput')}</span>
        {isK8sApp ? (
          <div
            data-testid='metrics-k8s-app-hint'
            className='inline-flex items-center gap-1.5 text-xs text-muted-foreground'
          >
            <span>{t('noMetricsK8sAppCompact')}</span>
            <HelpPopover
              side='bottom'
              align='center'
              title={t('noMetricsK8sAppIncompleteTitle')}
              content={t('noMetricsK8sAppHint')}
              label={t('k8sAppPreExitSnapshotBadge')}
              data-testid='metrics-k8s-app-hint-help'
            />
          </div>
        ) : null}
      </div>
    );
  }

  const status = String(job.status || '').toUpperCase();
  const flow = summarizeMetricFlow(rawMetrics, {
    failed: /FAILED|FAILING/.test(status),
    unit,
  });
  const barHasCommitSplit = !isBytes || flow.hasCommitMetric;
  const bar = buildMetricFlowBar(
    flow.readCount,
    flow.writeCount,
    flow.committedCount,
    {hasCommitMetric: barHasCommitSplit},
  );
  const formatAmount = (value: number) =>
    isBytes ? formatBytesCompact(value) : formatMetricDisplayValue(value);
  const formatAmountWithUnit = (value: number) =>
    isBytes
      ? formatBytesCompact(value)
      : `${formatMetricDisplayValue(value)} ${t('metricFlowRowsUnit')}`;
  const incompleteK8sAppMetrics =
    isK8sApp &&
    isTerminalStatus &&
    (bar.total === 0 ||
      rawMetrics['SourceReceivedCount'] == null ||
      rawMetrics['SinkWriteCount'] == null ||
      (status === 'SUCCESS' && flow.readCount > 0 && flow.writeCount === 0));
  const conclusion = flow.segments
    .map((segment) => t(segment.key, segment.values))
    .join(' · ');
  const isHealthyNeutral =
    flow.tone === 'neutral' &&
    flow.countState === 'balanced' &&
    flow.pendingCommitCount === 0 &&
    flow.readCount > 0;
  const isPendingCommitOnly =
    flow.tone === 'warning' &&
    flow.pendingCommitCount > 0 &&
    flow.backlogCount === 0 &&
    flow.countState !== 'behind' &&
    flow.countState !== 'writeZero' &&
    flow.speedState !== 'lag';
  const toneColor = isHealthyNeutral
    ? 'var(--success)'
    : isPendingCommitOnly
      ? 'var(--info)'
      : FLOW_TONE_COLOR[flow.tone];
  const hasAnyTableBacklog = enrichedPairedRows.some((row) => row.backlogVal > 0);
  const anomalyChipColor = hasAnyTableBacklog ? 'var(--warning)' : 'var(--info)';
  const barAria = bar.segments
    .filter((segment) => segment.value > 0)
    .map(
      (segment) =>
        `${t(`metricFlowBar_${segment.key}`)} ${formatAmount(segment.value)}`,
    )
    .join(' · ');

  const byteTotals = resolveMetricByteTotals(rawMetrics);
  const readRowsRaw = formatMetricDisplayValue(
    getMetricValue(rawMetrics, 'SourceReceivedCount'),
  );
  const writeRowsRaw = formatMetricDisplayValue(
    getMetricValue(rawMetrics, 'SinkWriteCount'),
  );
  const committedRowsRaw = formatMetricDisplayValue(
    getMetricValue(rawMetrics, 'SinkCommittedCount'),
  );
  const readSpeed = formatMetricWithUnit(
    getMetricValue(rawMetrics, 'SourceReceivedBytesPerSeconds'),
    'bps',
  );
  const writeSpeed = formatMetricWithUnit(
    getMetricValue(rawMetrics, 'SinkWriteBytesPerSeconds'),
    'bps',
  );
  const readQps = formatMetricWithUnit(
    getMetricValue(rawMetrics, 'SourceReceivedQPS'),
    'qps',
  );
  const writeQpsRaw = formatMetricDisplayValue(
    getMetricValue(rawMetrics, 'SinkWriteQPS'),
  );

  const readKpi = isBytes
    ? formatByteParts(flow.readCount)
    : {
        value: formatMetricDisplayValue(flow.readCount),
        unit: t('metricFlowRowsUnit'),
      };
  const writeKpi = isBytes
    ? formatByteParts(flow.writeCount)
    : {
        value: formatMetricDisplayValue(flow.writeCount),
        unit: t('metricFlowRowsUnit'),
      };
  const writeRateKpi = isBytes
    ? byteTotals.writeBps !== null
      ? formatByteRateParts(byteTotals.writeBps)
      : {value: '-', unit: ''}
    : {
        value: formatRateDisplay(
          getMetricValue(rawMetrics, 'SinkWriteQPS') as
            | number
            | string
            | null
            | undefined,
        ),
        unit: t('metricFlowRowsPerSecondUnit'),
      };

  const maxTableScale = Math.max(
    1,
    ...enrichedPairedRows.map((row) => row.scaleVal),
  );
  const totalTableScale = Math.max(
    flow.readCount,
    enrichedPairedRows.reduce((sum, row) => sum + row.scaleVal, 0),
  );

  const moreHintParts: string[] = [];
  if (perTableRows.length > 0) {
    moreHintParts.push(t('metricFlowEndpoints', {count: perTableRows.length}));
  }
  if (metricGroups.length > 0) {
    moreHintParts.push(t('metricFlowMoreGroups', {count: metricGroups.length}));
  }
  if (zeroMetricItems.length > 0) {
    moreHintParts.push(
      t('metricFlowMoreZero', {count: zeroMetricItems.length}),
    );
  }

  return (
    <TooltipProvider delayDuration={500} skipDelayDuration={400}>
    <div className='space-y-4 overflow-auto pr-1 pt-3'>
      <div className='flex flex-wrap items-end gap-x-8 gap-y-3'>
        <MetricFlowKpi
          label={isBytes ? t('metricFlowKpiReadBytes') : t('metricFlowKpiRead')}
          value={readKpi.value}
          unit={readKpi.unit}
          tooltip={
            isBytes ? (
              <>
                {t('metricFlowExact')}: {formatMetricDisplayValue(flow.readCount)} B · {t('metricFlowKpiRead')}: {readRowsRaw} · {t('pipelineReadRate')}: {readSpeed}
              </>
            ) : (
              <>
                {t('metricFlowExact')}: {readRowsRaw}
                {byteTotals.readBytes !== null ? ` · ${t('metricFlowKpiReadBytes')}: ${formatBytesCompact(byteTotals.readBytes)}` : ''}
                {' · '}
                {t('pipelineReadRate')}: {readSpeed} · QPS: {readQps}
              </>
            )
          }
        />
        <MetricFlowKpi
          label={isBytes ? t('metricFlowKpiWriteBytes') : t('metricFlowKpiWrite')}
          value={writeKpi.value}
          unit={writeKpi.unit}
          tooltip={
            isBytes ? (
              <>
                {t('metricFlowExact')}: {formatMetricDisplayValue(flow.writeCount)} B · {t('metricFlowKpiWrite')}: {writeRowsRaw} · {t('pipelineWriteRate')}: {writeSpeed}
              </>
            ) : (
              <>
                {t('metricFlowExact')}: {writeRowsRaw}
                {byteTotals.writeBytes !== null ? ` · ${t('metricFlowKpiWriteBytes')}: ${formatBytesCompact(byteTotals.writeBytes)}` : ''}
                {' · '}
                {t('pipelineWriteRate')}: {writeSpeed} · {t('metricFlowCommitted')}: {committedRowsRaw}
              </>
            )
          }
        />
        <MetricFlowKpi
          label={isBytes ? t('metricFlowKpiWriteThroughput') : t('pipelineWriteRate')}
          labelAction={
            onOpenTrend ? (
              <button
                type='button'
                onClick={onOpenTrend}
                className='text-xs font-medium text-muted-foreground transition-colors hover:text-foreground'
              >
                {tMetrics('viewTrend')} →
              </button>
            ) : null
          }
          value={writeRateKpi.value}
          unit={writeRateKpi.unit}
          tooltip={
            isBytes ? (
              <>
                {t('pipelineWriteRate')}: {writeSpeed} · QPS: {writeQpsRaw}
              </>
            ) : (
              <>
                {t('metricFlowExact')}: {writeQpsRaw} · {t('pipelineWriteRate')}: {writeSpeed}
              </>
            )
          }
        >
          {sparklinePoints ? (
            <Sparkline
              className='mb-0.5 w-32 shrink-0 text-foreground/80'
              data={sparklinePoints.map((point) => point[1])}
              labels={sparklinePoints.map((point) =>
                new Date(point[0]).toLocaleTimeString(),
              )}
              label={isBytes ? t('metricFlowKpiWriteThroughput') : t('pipelineWriteRate')}
              variant='area'
              color='var(--series-2)'
              height={30}
              interactive
              formatValue={(value) =>
                isBytes
                  ? formatByteRateCompact(value)
                  : `${formatRateDisplay(value)} ${t('metricFlowRowsPerSecondUnit')}`
              }
            />
          ) : null}
        </MetricFlowKpi>
        <div className='ml-auto flex min-w-0 flex-col items-end justify-between gap-1.5 self-stretch pb-0.5'>
          {isK8sApp && isTerminalStatus ? (
            <span
              data-testid='metrics-k8s-app-snapshot-badge'
              className='inline-flex items-center gap-1 rounded-md border border-border/70 bg-muted/50 px-2 py-0.5 text-[11px] font-medium text-muted-foreground'
            >
              <span>{t('k8sAppPreExitSnapshotBadge')}</span>
              <HelpPopover
                side='bottom'
                align='end'
                title={
                  incompleteK8sAppMetrics
                    ? t('noMetricsK8sAppIncompleteTitle')
                    : t('k8sAppTerminalMetricsSnapshotTitle')
                }
                content={t('k8sAppTerminalMetricsSnapshotHint')}
                label={t('k8sAppPreExitSnapshotBadge')}
                data-testid='metrics-k8s-app-snapshot-help'
              />
            </span>
          ) : null}
          <div
            className='mt-auto inline-flex min-w-0 max-w-full items-center gap-2 rounded-full px-2.5 py-1 text-xs font-medium'
            style={{
              background: `color-mix(in oklab, ${toneColor} 12%, transparent)`,
              color: toneColor,
            }}
          >
            <span
              aria-hidden
              className='size-1.5 shrink-0 rounded-full'
              style={{background: toneColor}}
            />
            <span className='truncate'>{conclusion}</span>
          </div>
        </div>
      </div>

      <div className='space-y-2.5 border-t-[0.5px] border-border/80 pt-4'>
        <div className='flex flex-wrap items-center justify-between gap-2 text-xs'>
          <div className='inline-flex items-center gap-1.5'>
            <span className='font-medium text-foreground'>{t('metricFlowBarTitle')}</span>
            <Popover open={guideOpen} onOpenChange={setGuideOpen}>
              <PopoverTrigger asChild>
                <button
                  type='button'
                  aria-label={t('metricFlowGuideTrigger')}
                  className='-m-1 inline-flex items-center rounded-sm p-1 text-muted-foreground/75 transition-colors hover:text-foreground'
                >
                  <CircleHelp className='size-3.5' />
                </button>
              </PopoverTrigger>
              <PopoverContent
                align='start'
                sideOffset={6}
                className='arc-compact w-[min(20rem,calc(100vw-2rem))] space-y-3 rounded-[var(--radius-popover)] p-3.5 text-xs'
              >
                <div className='font-medium text-foreground'>
                  {t('metricFlowGuideTitle')}
                </div>
                <ol className='space-y-2 text-muted-foreground'>
                  <li className='flex items-start gap-2'>
                    <span
                      aria-hidden
                      className='mt-1 size-2.5 shrink-0 rounded-[3px]'
                      style={FLOW_BAR_STYLE.backlog}
                    />
                    <div className='min-w-0 leading-relaxed'>
                      <span className='font-medium text-foreground'>
                        {t('metricFlowBar_backlog')}
                      </span>
                      <span className='mx-1 text-muted-foreground/70'>
                        ({t('metricFlowGuideFormulaBacklog')})
                      </span>
                      <p className='mt-0.5 text-muted-foreground'>
                        {t('metricFlowBarDesc_backlog')}
                      </p>
                    </div>
                  </li>
                  <li className='flex items-start gap-2'>
                    <span
                      aria-hidden
                      className='mt-1 size-2.5 shrink-0 rounded-[3px]'
                      style={FLOW_BAR_STYLE.pendingCommit}
                    />
                    <div className='min-w-0 leading-relaxed'>
                      <span className='font-medium text-foreground'>
                        {t('metricFlowBar_pendingCommit')}
                      </span>
                      <span className='mx-1 text-muted-foreground/70'>
                        ({t('metricFlowGuideFormulaPending')})
                      </span>
                      <p className='mt-0.5 text-muted-foreground'>
                        {t('metricFlowBarDesc_pendingCommit')}
                      </p>
                    </div>
                  </li>
                  <li className='flex items-start gap-2'>
                    <span
                      aria-hidden
                      className='mt-1 size-2.5 shrink-0 rounded-[3px]'
                      style={FLOW_BAR_STYLE.committed}
                    />
                    <div className='min-w-0 leading-relaxed'>
                      <span className='font-medium text-foreground'>
                        {t('metricFlowBar_committed')}
                      </span>
                      <p className='mt-0.5 text-muted-foreground'>
                        {t('metricFlowBarDesc_committed')}
                      </p>
                    </div>
                  </li>
                </ol>
                {onOpenCheckpoint ? (
                  <div className='flex items-center justify-between gap-2 border-t-[0.5px] border-border/80 pt-2.5'>
                    <span className='text-muted-foreground'>
                      {t('metricFlowGuideCheckpointHint')}
                    </span>
                    <button
                      type='button'
                      onClick={() => {
                        setGuideOpen(false);
                        onOpenCheckpoint();
                      }}
                      className='shrink-0 font-medium text-foreground hover:underline'
                    >
                      {t('metricFlowGuideOpenCheckpoint')} →
                    </button>
                  </div>
                ) : null}
              </PopoverContent>
            </Popover>
          </div>
          {bar.total > 0 ? (
            <span className='tabular-nums text-muted-foreground'>
              {barHasCommitSplit
                ? t('metricFlowBarCommitRate', {
                    percent: formatSharePercent(flow.committedCount, bar.total),
                  })
                : t('metricFlowBarWriteRate', {
                    percent: formatSharePercent(flow.writeCount, bar.total),
                  })}
              {' · '}
              {t('metricFlowBarTotal', {value: formatAmountWithUnit(bar.total)})}
            </span>
          ) : null}
        </div>
        <div
          role='img'
          aria-label={barAria}
          className='flex h-3.5 w-full gap-[2px] overflow-hidden rounded-full bg-muted/60 p-[1px]'
        >
          {bar.segments.map((segment) => {
            if (segment.value <= 0) {
              return null;
            }
            const dimmed = activeSegment !== null && activeSegment !== segment.key;
            const shareText = formatSharePercent(segment.value, bar.total);
            return (
              <Tooltip key={segment.key}>
                <TooltipTrigger asChild>
                  <div
                    onClick={() =>
                      setActiveSegment((current) =>
                        current === segment.key ? null : segment.key,
                      )
                    }
                    className={cn(
                      'h-full min-w-[4px] cursor-pointer first:rounded-l-full last:rounded-r-full transition-[width,opacity] duration-300',
                      dimmed ? 'opacity-25' : 'opacity-100',
                    )}
                    style={{
                      width: `${segment.share * 100}%`,
                      ...FLOW_BAR_STYLE[segment.key],
                    }}
                  />
                </TooltipTrigger>
                <TooltipContent side='bottom' className='max-w-xs space-y-0.5 text-xs'>
                  <div className='font-medium tabular-nums'>
                    {t(`metricFlowBar_${segment.key}`)} · {formatAmountWithUnit(segment.value)} ({shareText})
                  </div>
                  <div className='opacity-85 leading-relaxed'>
                    {t(`metricFlowBarDesc_${segment.key}`)}
                  </div>
                </TooltipContent>
              </Tooltip>
            );
          })}
        </div>
        <div className='flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted-foreground'>
          {bar.segments.map((segment) => {
            if (segment.value <= 0) {
              return null;
            }
            const selected = activeSegment === segment.key;
            const shareText = formatSharePercent(segment.value, bar.total);
            return (
              <Tooltip key={segment.key}>
                <TooltipTrigger asChild>
                  <button
                    type='button'
                    aria-pressed={selected}
                    onClick={() =>
                      setActiveSegment((current) =>
                        current === segment.key ? null : segment.key,
                      )
                    }
                    className={cn(
                      'inline-flex items-center gap-1.5 rounded-md px-1.5 py-0.5 transition-colors',
                      selected
                        ? 'bg-muted text-foreground'
                        : 'hover:bg-muted/50 hover:text-foreground',
                    )}
                  >
                    <span
                      aria-hidden
                      className='size-2.5 shrink-0 rounded-[3px]'
                      style={FLOW_BAR_STYLE[segment.key]}
                    />
                    <span>{t(`metricFlowBar_${segment.key}`)}</span>
                    <span className='font-medium tabular-nums text-foreground'>
                      {formatAmount(segment.value)}
                    </span>
                    <span className='tabular-nums text-muted-foreground'>
                      ({shareText})
                    </span>
                  </button>
                </TooltipTrigger>
                <TooltipContent side='bottom' className='max-w-xs text-xs leading-relaxed'>
                  {t(`metricFlowBarDesc_${segment.key}`)}
                </TooltipContent>
              </Tooltip>
            );
          })}
          {bar.overWriteCount > 0 ? (
            <span>
              {isBytes
                ? t('metricFlowExtraWriteBytes', {
                    value: formatBytesCompact(bar.overWriteCount),
                  })
                : t('pipelineExtraWrite', {
                    count: formatMetricCompactValue(bar.overWriteCount),
                  })}
            </span>
          ) : null}
          {bar.total === 0 ? <span>{t('metricFlowEmpty')}</span> : null}
        </div>
      </div>

      {pairedMetricRows.length > 0 ? (
        <MetricFoldRow
          title={t('metricFlowPerTable')}
          hint={t('pipelineLinkCount', {count: pairedMetricRows.length})}
          expanded={detailsExpanded}
          onToggle={() => setDetailsExpanded((value) => !value)}
          trailing={
            <>
              {anomalyCount > 0 && detailView === 'table' ? (
                <button
                  type='button'
                  aria-pressed={onlyAnomaly}
                  onClick={() => setOnlyAnomaly((value) => !value)}
                  className='inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-xs font-medium transition-colors'
                  style={{
                    background: `color-mix(in oklab, ${anomalyChipColor} ${onlyAnomaly ? '22%' : '12%'}, transparent)`,
                    color: anomalyChipColor,
                  }}
                >
                  {onlyAnomaly
                    ? t('metricFlowOnlyAnomaly')
                    : t('metricFlowAnomalyCount', {count: anomalyCount})}
                </button>
              ) : null}
              {pairedMetricRows.length > 1 && detailView === 'table' ? (
                <button
                  type='button'
                  aria-pressed={sortByVolume}
                  onClick={() => setSortByVolume((value) => !value)}
                  className='rounded-md px-2 py-1 text-xs text-muted-foreground transition-colors hover:bg-muted/60 hover:text-foreground'
                >
                  {sortByVolume
                    ? t('metricFlowSortByVolume')
                    : t('metricFlowSortDefault')}
                </button>
              ) : null}
              {flowSankey.totalLinks >= 2 ? (
                <SegmentedControl
                  label={t('metricFlowDetailView')}
                  value={detailView}
                  onValueChange={(value) => setDetailView(value as 'table' | 'sankey')}
                  options={[
                    {value: 'table', label: t('metricFlowDetailTable')},
                    {value: 'sankey', label: t('metricFlowDetailFlow')},
                  ]}
                />
              ) : null}
            </>
          }
        >
          {detailView === 'sankey' && flowSankey.totalLinks >= 2 ? (
            <div className='pt-1'>
              <SankeyChart
                nodes={flowSankey.nodes}
                links={flowSankey.links}
                label={tMetrics('charts.flow')}
                formatValue={(value) =>
                  isBytes
                    ? formatBytesCompact(value)
                    : Math.round(value).toLocaleString()
                }
                labels={sankeyLabels}
              />
            </div>
          ) : (
            <>
              {pairedMetricRows.length > 5 ? (
                <div className='relative mb-2 w-56 max-w-full'>
                  <Search className='absolute left-2 top-1/2 -translate-y-1/2 size-3.5 text-muted-foreground' />
                  <Input
                    value={tableSearch}
                    onChange={(event) => setTableSearch(event.target.value)}
                    placeholder={t('pipelineSearchTable')}
                    className='h-7 pl-7 text-xs bg-background'
                  />
                </div>
              ) : null}
              <div className='max-h-[320px] overflow-auto [&>[data-slot=table-container]]:overflow-visible'>
                <Table className='min-w-[740px] table-fixed [&_tr]:border-b-[0.5px] [&_tr]:border-border/70'>
                  <TableHeader className='sticky top-0 z-10 bg-background/95 backdrop-blur supports-[backdrop-filter]:bg-background/90'>
                    <TableRow className='hover:bg-transparent'>
                      <TableHead className='h-8 py-1 px-2 text-xs font-medium text-muted-foreground'>
                        {t('metricFlowLink')}
                      </TableHead>
                      <TableHead className='h-8 w-[216px] py-1 px-2 text-xs font-medium text-muted-foreground'>
                        {t('metricFlowShareCol')}
                      </TableHead>
                      <TableHead className='h-8 w-[92px] py-1 px-2 text-right text-xs font-medium text-muted-foreground'>
                        {isBytes ? t('metricFlowReadBytes') : t('metricFlowReadRows')}
                      </TableHead>
                      <TableHead className='h-8 w-[92px] py-1 px-2 text-right text-xs font-medium text-muted-foreground'>
                        {isBytes ? t('metricFlowWriteBytes') : t('metricFlowWriteRows')}
                      </TableHead>
                      <TableHead className='h-8 w-[84px] py-1 px-2 text-right text-xs font-medium text-muted-foreground'>
                        {showTableBps ? t('metricFlowThroughputCol') : 'QPS'}
                      </TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {filteredPairedRows.length > 0 ? (
                      filteredPairedRows.map((row) => {
                        const barWidthPct =
                          row.scaleVal > 0
                            ? Math.max(4, (row.scaleVal / maxTableScale) * 100)
                            : 0;
                        const rowScale = Math.max(1, row.scaleVal);
                        const committedPct = (row.committedVal / rowScale) * 100;
                        const pendingPct = (row.pendingVal / rowScale) * 100;
                        const backlogPct = (row.backlogVal / rowScale) * 100;
                        const shareText = formatSharePercent(
                          row.scaleVal,
                          totalTableScale,
                        );
                        const rateCell = showTableBps
                          ? row.sinkBpsNum !== null
                            ? formatByteRateCompact(row.sinkBpsNum)
                            : row.sourceBpsNum !== null
                              ? formatByteRateCompact(row.sourceBpsNum)
                              : '-'
                          : formatRateDisplay(
                              row.sinkQps !== '-' ? row.sinkQps : row.sourceQps,
                            );
                        return (
                          <TableRow key={row.key} className='hover:bg-muted/40'>
                            <TableCell className='overflow-hidden py-1.5 px-2'>
                              <Tooltip>
                                <TooltipTrigger asChild>
                                  <div className='flex min-w-0 cursor-default items-center gap-1.5 text-xs'>
                                    <span className='shrink-0 text-muted-foreground'>
                                      {row.sourceNode}
                                    </span>
                                    <span className='min-w-0 truncate font-mono text-foreground'>
                                      {row.sourceTable}
                                    </span>
                                    <ArrowRight className='size-3.5 shrink-0 text-muted-foreground/60' />
                                    <span className='shrink-0 text-muted-foreground'>
                                      {row.sinkNode}
                                    </span>
                                    <span className='min-w-0 truncate font-mono text-foreground'>
                                      {row.sinkTable}
                                    </span>
                                  </div>
                                </TooltipTrigger>
                                <TooltipContent className='max-w-[420px] text-xs'>
                                  <div className='space-y-1'>
                                    <div className='font-mono'>
                                      {row.sourceNode} · {row.sourceTable} → {row.sinkNode} · {row.sinkTable}
                                    </div>
                                    <div className='tabular-nums'>
                                      {t('metricFlowReadRows')}: {row.sourceCount} · {t('metricFlowWriteRows')}: {row.sinkCount} · {t('metricFlowCommitted')}: {row.committedCount}
                                    </div>
                                    <div className='tabular-nums'>
                                      {t('metricSourceBytes')}: {row.sourceBytesNum > 0 ? formatBytesCompact(row.sourceBytesNum) : row.sourceBytes} · {t('metricSinkBytes')}: {row.sinkBytesNum > 0 ? formatBytesCompact(row.sinkBytesNum) : row.sinkBytes}
                                      {row.hasCommittedBytes
                                        ? ` · ${t('metricFlowCommitted')}: ${formatBytesCompact(row.committedBytesNum)}`
                                        : ''}
                                      {row.countDiff !== null
                                        ? ` · ${t('metricCountDiff')}: ${row.countDiff.toLocaleString()}`
                                        : ''}
                                    </div>
                                  </div>
                                </TooltipContent>
                              </Tooltip>
                            </TableCell>
                            <TableCell className='whitespace-normal py-1.5 px-2'>
                              <div className='flex items-center gap-2'>
                                <div
                                  aria-hidden='true'
                                  className='h-2 min-w-0 flex-1 overflow-hidden rounded-full bg-muted/60'
                                >
                                  {barWidthPct > 0 ? (
                                    <div
                                      className='flex h-full gap-[1px]'
                                      style={{width: `${barWidthPct}%`}}
                                    >
                                      {row.committedVal > 0 ? (
                                        <div
                                          className='h-full first:rounded-l-full last:rounded-r-full'
                                          style={{
                                            width: `${committedPct}%`,
                                            ...FLOW_BAR_STYLE.committed,
                                          }}
                                        />
                                      ) : null}
                                      {row.pendingVal > 0 ? (
                                        <div
                                          className='h-full first:rounded-l-full last:rounded-r-full'
                                          style={{
                                            width: `${pendingPct}%`,
                                            ...FLOW_BAR_STYLE.pendingCommit,
                                          }}
                                        />
                                      ) : null}
                                      {row.backlogVal > 0 ? (
                                        <div
                                          className='h-full first:rounded-l-full last:rounded-r-full'
                                          style={{
                                            width: `${backlogPct}%`,
                                            ...FLOW_BAR_STYLE.backlog,
                                          }}
                                        />
                                      ) : null}
                                    </div>
                                  ) : null}
                                </div>
                                <span className='w-11 shrink-0 text-right font-mono text-xs tabular-nums text-muted-foreground'>
                                  {shareText}
                                </span>
                              </div>
                              {row.pendingVal > 0 || row.backlogVal > 0 ? (
                                <div className='mt-1 flex flex-wrap items-center gap-1'>
                                  {row.pendingVal > 0 ? (
                                    <span
                                      className='rounded-full px-1.5 py-0.5 text-[11px] leading-none font-medium tabular-nums'
                                      style={{
                                        background:
                                          'color-mix(in oklab, var(--info) 16%, transparent)',
                                        color: 'var(--info)',
                                      }}
                                    >
                                      {t('metricFlowPendingBadge', {
                                        value: formatAmount(row.pendingVal),
                                      })}
                                    </span>
                                  ) : null}
                                  {row.backlogVal > 0 ? (
                                    <span
                                      className='rounded-full px-1.5 py-0.5 text-[11px] leading-none font-medium tabular-nums'
                                      style={{
                                        background:
                                          'color-mix(in oklab, var(--warning) 16%, transparent)',
                                        color: 'var(--warning)',
                                      }}
                                    >
                                      {t('metricFlowBacklogBadge', {
                                        value: formatAmount(row.backlogVal),
                                      })}
                                    </span>
                                  ) : null}
                                </div>
                              ) : null}
                            </TableCell>
                            <TableCell className='py-1.5 px-2 text-right font-mono text-xs tabular-nums text-foreground'>
                              {isBytes
                                ? row.sourceBytes !== '-'
                                  ? formatBytesCompact(row.sourceBytesNum)
                                  : '-'
                                : row.sourceCount}
                            </TableCell>
                            <TableCell className='py-1.5 px-2 text-right font-mono text-xs tabular-nums text-foreground'>
                              {isBytes
                                ? row.sinkBytes !== '-'
                                  ? formatBytesCompact(row.sinkBytesNum)
                                  : '-'
                                : row.sinkCount}
                            </TableCell>
                            <TableCell className='py-1.5 px-2 text-right font-mono text-xs tabular-nums text-foreground'>
                              {rateCell}
                            </TableCell>
                          </TableRow>
                        );
                      })
                    ) : (
                      <TableRow>
                        <TableCell colSpan={5} className='py-6 text-center text-xs text-muted-foreground'>
                          {t('metricFlowSearchEmpty', {query: tableSearch})}
                        </TableCell>
                      </TableRow>
                    )}
                  </TableBody>
                </Table>
              </div>
            </>
          )}
        </MetricFoldRow>
      ) : null}

      {perTableRows.length > 0 || metricGroups.length > 0 || zeroMetricItems.length > 0 ? (
        <MetricFoldRow
          title={t('metricFlowMore')}
          hint={moreHintParts.join(' · ')}
          expanded={moreExpanded}
          onToggle={() => setMoreExpanded((value) => !value)}
        >
          <div className='space-y-5'>
            {perTableRows.length > 0 ? (
              <section>
                <div className='mb-1.5 flex items-center justify-between'>
                  <h4 className='text-xs font-medium text-muted-foreground'>
                    {t('metricPerTable')}
                  </h4>
                  <span className='text-xs text-muted-foreground'>
                    {t('metricFlowEndpoints', {count: perTableRows.length})}
                  </span>
                </div>
                <div className='max-h-[280px] overflow-auto [&>[data-slot=table-container]]:overflow-visible'>
                  <Table className='min-w-[520px] table-fixed'>
                    <TableHeader className='sticky top-0 z-10 bg-background/95 backdrop-blur supports-[backdrop-filter]:bg-background/90'>
                      <TableRow className='hover:bg-transparent border-border/50'>
                        <TableHead className='h-8 py-1 px-2 text-xs font-medium text-muted-foreground'>
                          {t('metricFlowLink')}
                        </TableHead>
                        <TableHead className='h-8 w-[88px] py-1 px-2 text-right text-xs font-medium text-muted-foreground'>
                          {t('metricFlowReadRows')}
                        </TableHead>
                        <TableHead className='h-8 w-[88px] py-1 px-2 text-right text-xs font-medium text-muted-foreground'>
                          {t('metricFlowWriteRows')}
                        </TableHead>
                        <TableHead className='h-8 w-[68px] py-1 px-2 text-right text-xs font-medium text-muted-foreground'>
                          QPS
                        </TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {perTableRows.map((row) => (
                        <TableRow key={row.rawTable} className='border-border/40 hover:bg-muted/40'>
                          <TableCell className='overflow-hidden py-1.5 px-2'>
                            <Tooltip>
                              <TooltipTrigger asChild>
                                <div className='flex min-w-0 cursor-default items-center gap-1.5 text-xs'>
                                  <span className='shrink-0 text-muted-foreground'>
                                    {row.nodeLabel}
                                  </span>
                                  <span className='min-w-0 truncate font-mono text-foreground'>
                                    {row.tablePath}
                                  </span>
                                </div>
                              </TooltipTrigger>
                              <TooltipContent className='max-w-[420px] text-xs'>
                                <div className='space-y-1'>
                                  <div className='font-mono break-all'>
                                    {row.nodeLabel} · {row.tablePath}
                                  </div>
                                  <div>
                                    {t('metricSourceBytes')}: {row.sourceBytes} · {t('metricSinkBytes')}: {row.sinkBytes}
                                  </div>
                                  <div>
                                    {t('metricFlowCommitted')}: {row.committedCount} ({row.committedBytes})
                                  </div>
                                </div>
                              </TooltipContent>
                            </Tooltip>
                          </TableCell>
                          <TableCell className='py-1.5 px-2 text-right font-mono text-xs tabular-nums text-foreground'>
                            {row.sourceCount}
                          </TableCell>
                          <TableCell className='py-1.5 px-2 text-right font-mono text-xs tabular-nums text-foreground'>
                            {row.sinkCount}
                          </TableCell>
                          <TableCell className='py-1.5 px-2 text-right font-mono text-xs tabular-nums text-foreground'>
                            {formatRateDisplay(
                              row.sinkQps !== '-' ? row.sinkQps : row.sourceQps,
                            )}
                          </TableCell>
                        </TableRow>
                      ))}
                    </TableBody>
                  </Table>
                </div>
              </section>
            ) : null}

            {metricGroups.map((group) => (
              <section key={group.key}>
                <div className='mb-1.5 flex items-center justify-between'>
                  <h4 className='text-xs font-medium text-muted-foreground'>
                    {group.title}
                  </h4>
                  <span className='text-xs text-muted-foreground'>
                    {t('metricFlowItemCount', {count: group.items.length})}
                  </span>
                </div>
                <div className='max-h-[280px] overflow-y-auto'>
                  <Table>
                    <TableHeader className='sticky top-0 z-10 bg-background/95 backdrop-blur supports-[backdrop-filter]:bg-background/90'>
                      <TableRow className='hover:bg-transparent border-border/50'>
                        <TableHead className='h-7 py-1 px-2 text-xs font-medium text-muted-foreground'>
                          {t('metric')}
                        </TableHead>
                        <TableHead className='h-7 w-[140px] py-1 px-2 text-right text-xs font-medium text-muted-foreground'>
                          {t('value')}
                        </TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {group.items.map((item) => (
                        <TableRow key={item.key} className='border-border/40 hover:bg-muted/30'>
                          <TableCell className='py-1.5 px-2 font-mono text-xs text-muted-foreground whitespace-normal break-all'>
                            {item.key}
                          </TableCell>
                          <TableCell className='py-1.5 px-2 text-right font-mono text-xs font-medium tabular-nums text-foreground'>
                            {formatMetricDisplayValue(item.value)}
                          </TableCell>
                        </TableRow>
                      ))}
                    </TableBody>
                  </Table>
                </div>
              </section>
            ))}

            {zeroMetricItems.length > 0 ? (
              <section>
                <h4 className='mb-1.5 text-xs font-medium text-muted-foreground'>
                  {t('metricFlowZeroTitle', {count: zeroMetricItems.length})}
                </h4>
                <p className='font-mono text-xs leading-6 text-muted-foreground break-all'>
                  {zeroMetricItems.map((item) => item.key).join(' · ')}
                </p>
              </section>
            ) : null}
          </div>
        </MetricFoldRow>
      ) : null}
    </div>
    </TooltipProvider>
  );
}

export function JobScriptDialogContent({
  job,
  monacoTheme,
}: {
  job: SyncJobInstance | null;
  monacoTheme: string;
}) {
  const t = useTranslations('workbenchStudio');
  const script = getJobSubmittedScript(job);
  if (!job) {
    return (
      <div className='text-sm text-muted-foreground'>{t('noJobRuns')}</div>
    );
  }
  if (!script) {
    return (
      <div className='rounded-md border border-dashed border-border/60 bg-muted/20 px-4 py-6 text-sm text-muted-foreground'>
        {job.source === 'external'
          ? t('externalScriptEmpty')
          : t('noActualExecutedScript')}
      </div>
    );
  }
  return (
    <div className='flex min-h-0 flex-1 flex-col gap-3'>
      <div className='flex items-center gap-2 text-xs text-muted-foreground'>
        <Badge variant='outline'>#{job.id}</Badge>
        <Badge variant='outline'>{script.format || 'hocon'}</Badge>
        <span className='truncate'>
          {job.platform_job_id || job.engine_job_id || '-'}
        </span>
      </div>
      <div className='min-h-0 flex-1 overflow-hidden rounded-lg border border-border/60'>
        <MonacoEditor
          height='100%'
          theme={monacoTheme}
          language={script.format === 'json' ? 'json' : 'shell'}
          value={script.content}
          options={{
            readOnly: true,
            minimap: {enabled: false},
            automaticLayout: true,
            fontSize: 13,
            scrollBeyondLastLine: false,
            wordWrap: 'on',
          }}
        />
      </div>
    </div>
  );
}

export {VirtualizedLogViewer} from '@/components/common/layout';
