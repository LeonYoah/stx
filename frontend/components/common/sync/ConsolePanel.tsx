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

import {useCallback, useState} from 'react';
import {useTranslations} from 'next-intl';
import {
  AlertTriangle,
  Download,
  ExternalLink,
  FileText,
  History,
  Maximize2,
} from 'lucide-react';
import {Button as ArcButton} from '@/components/arc/button/button';
import {
  Dialog as ArcDialog,
  DialogContent as ArcDialogContent,
} from '@/components/arc/dialog/dialog';
import {SearchField} from '@/components/arc/search-field/search-field';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {Select} from '@/components/arc/select/select';
import {Tooltip} from '@/components/arc/tooltip/tooltip';
import {Badge} from '@/components/ui/badge';
import {Button} from '@/components/ui/button';
import {Skeleton} from '@/components/ui/skeleton';
import {TableLoadingBar, VirtualizedLogViewer} from '@/components/common/layout';
import {splitLogLines} from '@/lib/log-utils';
import services from '@/lib/services';
import type {SyncJobLogsResult, SyncJobSummary} from '@/lib/services/sync';
import {
  extractFinalLogsSnapshot,
  filterArchivedLogLines,
} from '@/lib/sync-snapshots';
import {formatTimeTz} from '@/lib/timezone';
import {toast} from '@/lib/toast';
import {cn} from '@/lib/utils';
import {JobOutcomeHints} from './JobOutcomeHints';
import {
  DEFAULT_JOB_LOG_TAIL_LINES,
  JOB_LOG_TAIL_PRESETS,
  buildDisplayLogLines,
  formatJobSyncLagHint,
  getDisplayJobLifecycleStatus,
  getEngineEndpointLabel,
  getExecutionChannelLabel,
  getJobStatusBadgeClass,
  getJobStatusLabel,
  getLogLineClass,
  getSyncJobClusterId,
  type LogFilterMode,
} from './sync-studio-utils';

export function MixedLogModeBanner({
  clusterId,
}: {
  clusterId?: number | null;
  onSwitched?: () => void;
}) {
  const t = useTranslations('workbenchStudio');

  return (
    <div className='flex h-full min-h-0 flex-col items-center justify-center overflow-auto p-4 text-center'>
      <div className='max-w-lg space-y-3 rounded-xl border border-amber-500/30 bg-amber-500/5 p-5 text-left shadow-sm'>
        <div className='flex items-center justify-between gap-2'>
          <div className='flex items-center gap-2 font-medium text-amber-600 dark:text-amber-400 text-sm'>
            <AlertTriangle className='size-4 shrink-0' />
            <span>{t('mixedLogModeTitle')}</span>
          </div>
          <Badge
            variant='outline'
            className='border-amber-500/30 bg-amber-500/10 text-[11px] text-amber-600 dark:text-amber-400'
          >
            {t('mixedLogModeBadge')}
          </Badge>
        </div>
        <p className='text-xs text-muted-foreground leading-relaxed'>
          {t('mixedLogModeDescription')}
        </p>
        {clusterId ? (
          <div className='pt-1'>
            <Button size='sm' variant='outline' className='h-8 text-xs' asChild>
              <a
                href={`/clusters/${clusterId}`}
                target='_blank'
                rel='noreferrer'
              >
                <ExternalLink className='mr-1.5 size-3.5' />
                {t('viewClusterDetail')}
              </a>
            </Button>
          </div>
        ) : null}
      </div>
    </div>
  );
}

export function K8sPodLogsEmptyBanner({
  onOpenK8sEvents,
}: {
  onOpenK8sEvents?: () => void;
}) {
  const t = useTranslations('workbenchStudio');

  return (
    <div
      className='flex h-full min-h-0 flex-col items-center justify-center overflow-auto p-4 text-center'
      data-testid='k8s-pod-logs-empty-banner'
    >
      <div className='max-w-lg space-y-3 rounded-xl border border-border/60 bg-muted/20 p-5 text-left shadow-sm'>
        <div className='flex items-center justify-between gap-2'>
          <div className='flex items-center gap-2 font-medium text-foreground text-sm'>
            <FileText className='size-4 shrink-0 text-muted-foreground' />
            <span>{t('k8sPodLogsEmptyTitle')}</span>
          </div>
          <Badge
            variant='outline'
            className='border-border/60 bg-background/50 text-[11px] text-muted-foreground'
          >
            {t('k8sPodLogsEmptyBadge')}
          </Badge>
        </div>
        <p className='text-xs text-muted-foreground leading-relaxed'>
          {t('k8sPodLogsEmptyHint')}
        </p>
        {onOpenK8sEvents ? (
          <div className='pt-1 flex items-center gap-2'>
            <ArcButton
              type='button'
              size='sm'
              variant='secondary'
              onClick={onOpenK8sEvents}
            >
              {t('switchToK8sEvents')}
            </ArcButton>
          </div>
        ) : null}
      </div>
    </div>
  );
}

export function JobLogsEmptyBanner({
  clusterId,
}: {
  clusterId?: number | null;
}) {
  const t = useTranslations('workbenchStudio');

  return (
    <div className='flex h-full min-h-0 flex-col items-center justify-center overflow-auto p-4 text-center'>
      <div className='max-w-lg space-y-3 rounded-xl border border-border/60 bg-muted/20 p-5 text-left shadow-sm'>
        <div className='flex items-center justify-between gap-2'>
          <div className='flex items-center gap-2 font-medium text-foreground text-sm'>
            <FileText className='size-4 shrink-0 text-muted-foreground' />
            <span>{t('noLogsTitle')}</span>
          </div>
          <Badge
            variant='outline'
            className='border-border/60 bg-background/50 text-[11px] text-muted-foreground'
          >
            {t('noLogsBadge')}
          </Badge>
        </div>
        <p className='text-xs text-muted-foreground leading-relaxed'>
          {t('noLogsGuideHint')}
        </p>
        <div className='pt-1 flex items-center gap-2'>
          <Button size='sm' variant='outline' className='h-8 text-xs' asChild>
            <a
              href={clusterId ? `/clusters/${clusterId}` : '/clusters'}
              target='_blank'
              rel='noreferrer'
            >
              <ExternalLink className='mr-1.5 size-3.5' />
              {t('switchLogModeInCluster')}
            </a>
          </Button>
        </div>
      </div>
    </div>
  );
}

function resolveJobLogsViewState({
  job,
  logsResult,
  loading,
  filterMode,
  logRole,
}: {
  job: SyncJobSummary | null;
  logsResult: SyncJobLogsResult | null;
  loading: boolean;
  filterMode: LogFilterMode;
  logRole: 'master' | 'worker';
}) {
  const submitSpec = (job?.submit_spec ?? {}) as Record<string, unknown>;
  const isK8sAppJob =
    submitSpec['execution_backend'] === 'kubernetes_application';
  const podOptions = (logsResult?.pods || []).filter(
    (p) => !logRole || p.role === logRole,
  );
  const combinedLogs = [logsResult?.logs || '', logsResult?.metrics_log || '']
    .filter((part) => part.trim() !== '')
    .join('\n');
  const archivedSnapshot = extractFinalLogsSnapshot(
    job?.result_preview,
    isK8sAppJob ? logRole : undefined,
  );
  const usingArchivedLogs =
    combinedLogs.trim() === '' &&
    (logsResult !== null || !loading) &&
    Boolean(archivedSnapshot?.logs.trim());
  const effectiveLogs = usingArchivedLogs
    ? filterArchivedLogLines(archivedSnapshot!.logs, filterMode)
    : combinedLogs;
  const effectiveUpdatedAt =
    logsResult?.updated_at ||
    (usingArchivedLogs ? archivedSnapshot?.updatedAt : '') ||
    '';
  const isK8sPodLogs = logsResult?.source === 'k8s-pod' || isK8sAppJob;
  const isMixedLogMode =
    !isK8sPodLogs &&
    (logsResult?.empty_reason === 'mixed_log_mode' ||
      logsResult?.cluster_job_log_mode === 'mixed');
  const clusterId = logsResult?.cluster_id || getSyncJobClusterId(job);

  return {
    isK8sAppJob,
    podOptions,
    usingArchivedLogs,
    effectiveLogs,
    effectiveUpdatedAt,
    isK8sPodLogs,
    isMixedLogMode,
    clusterId,
  };
}

function useJobLogDownload({
  jobId,
  role,
  pod,
  onDownloadLogs,
  downloading,
}: {
  jobId: number | null | undefined;
  role?: 'master' | 'worker';
  pod?: string;
  onDownloadLogs?: () => Promise<void> | void;
  downloading?: boolean;
}) {
  const t = useTranslations('workbenchStudio');
  const [internalDownloading, setInternalDownloading] = useState(false);
  const isDownloading = downloading ?? internalDownloading;

  const handleDownload = useCallback(async () => {
    if (!jobId || isDownloading) {
      return;
    }
    if (onDownloadLogs) {
      await onDownloadLogs();
      return;
    }
    setInternalDownloading(true);
    try {
      await services.sync.downloadJobLogs(jobId, {
        ...(role ? {role} : {}),
        ...(pod ? {pod} : {}),
      });
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t('downloadLogsFailed'));
    } finally {
      setInternalDownloading(false);
    }
  }, [isDownloading, jobId, onDownloadLogs, pod, role, t]);

  return {isDownloading, handleDownload};
}

export interface ConsolePanelProps {
  job: SyncJobSummary | null;
  logsResult: SyncJobLogsResult | null;
  loading: boolean;
  filterMode: LogFilterMode;
  onFilterChange: (mode: LogFilterMode) => void;
  logRole?: 'master' | 'worker';
  onLogRoleChange?: (role: 'master' | 'worker') => void;
  logPod?: string;
  onLogPodChange?: (pod: string) => void;
  tailLines?: number;
  onTailLinesChange?: (tailLines: number) => void;
  hasMoreLogs?: boolean;
  loadingEarlier?: boolean;
  onLoadEarlier?: () => void;
  onDownloadLogs?: () => Promise<void> | void;
  downloading?: boolean;
  onOpenK8sEvents?: () => void;
  onExpand?: () => void;
}

export function ConsolePanel({
  job,
  logsResult,
  loading,
  filterMode,
  onFilterChange,
  logRole = 'master',
  onLogRoleChange,
  logPod = '',
  onLogPodChange,
  tailLines,
  onTailLinesChange,
  hasMoreLogs = false,
  loadingEarlier = false,
  onLoadEarlier,
  onDownloadLogs,
  downloading,
  onOpenK8sEvents,
  onExpand,
}: ConsolePanelProps) {
  const t = useTranslations('workbenchStudio');
  const {
    isK8sAppJob,
    podOptions,
    usingArchivedLogs,
    effectiveLogs,
    effectiveUpdatedAt,
    isK8sPodLogs,
    isMixedLogMode,
    clusterId,
  } = resolveJobLogsViewState({
    job,
    logsResult,
    loading,
    filterMode,
    logRole,
  });
  const {isDownloading, handleDownload} = useJobLogDownload({
    jobId: job?.id,
    role: isK8sAppJob ? logRole : undefined,
    pod: isK8sAppJob && logPod ? logPod : undefined,
    onDownloadLogs,
    downloading,
  });

  if (!job) {
    return <div className='text-sm text-muted-foreground'>{t('noLogs')}</div>;
  }

  const displayStatus = getDisplayJobLifecycleStatus(job);
  const displayLineLimit =
    tailLines && tailLines !== DEFAULT_JOB_LOG_TAIL_LINES ? tailLines : 800;
  const renderedLines = buildDisplayLogLines(effectiveLogs, displayLineLimit);
  const effectiveTailLines =
    tailLines ?? logsResult?.tail_lines ?? DEFAULT_JOB_LOG_TAIL_LINES;
  const showTailWindow =
    !usingArchivedLogs &&
    (hasMoreLogs ||
      (isK8sPodLogs && logsResult !== null && effectiveTailLines > 0));
  const showTruncatedHint =
    !hasMoreLogs && Boolean(logsResult?.truncated) && !usingArchivedLogs;

  return (
    <div className='studio-sidebar-chrome flex h-full min-h-0 min-w-0 flex-col gap-2'>
      <div className='flex flex-wrap items-center gap-2 rounded-lg border border-border/60 bg-background/70 px-3 py-2 text-xs'>
        <Badge variant='outline' className='tabular-nums'>
          #{job.id}
        </Badge>
        <Badge variant='outline'>{job.run_type}</Badge>
        <Badge
          variant='outline'
          className={cn(
            'rounded-sm border px-2 py-0.5 text-[11px]',
            getJobStatusBadgeClass(displayStatus),
          )}
        >
          {getJobStatusLabel(displayStatus)}
        </Badge>
        <JobOutcomeHints job={job} />
        {formatJobSyncLagHint(job) ? (
          <Badge
            variant='outline'
            className='text-amber-600 dark:text-amber-400'
          >
            {formatJobSyncLagHint(job)}
          </Badge>
        ) : null}
        <Badge variant='outline'>
          {getExecutionChannelLabel(job, 'console')}
        </Badge>
        <span className='min-w-0 flex-1 truncate text-muted-foreground'>
          {getEngineEndpointLabel(job)}
        </span>
        <span className='text-muted-foreground tabular-nums'>
          {effectiveUpdatedAt
            ? formatTimeTz(effectiveUpdatedAt)
            : loading
              ? t('loading')
              : '-'}
        </span>
      </div>
      <div className='relative flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden rounded-lg border border-border/60 bg-background/70'>
        <TableLoadingBar loading={loading && logsResult !== null} />
        <div className='sticky top-0 z-10 shrink-0 border-b border-border/60 bg-background/95 backdrop-blur supports-[backdrop-filter]:bg-background/85'>
          <div className='flex flex-wrap items-center justify-between gap-x-3 gap-y-1 px-3 py-2 text-xs text-muted-foreground'>
            <div className='flex min-w-0 items-center gap-2 overflow-hidden'>
              <span className='shrink-0'>{t('liveLogs')}</span>
              {usingArchivedLogs ? (
                <Badge
                  className='rounded-sm border-border/60 bg-muted/40 text-[10px] text-muted-foreground'
                  variant='outline'
                  data-testid='sync-job-logs-archived-badge'
                >
                  {t('archivedSnapshotBadge')}
                </Badge>
              ) : null}
              {job.error_message ? (
                <Badge
                  className='rounded-sm border-red-500/30 bg-red-500/10 text-[10px] text-red-600 dark:text-red-400'
                  variant='outline'
                >
                  {t('hasErrors')}
                </Badge>
              ) : null}
            </div>
            <div className='flex shrink-0 flex-wrap items-center gap-2 whitespace-nowrap'>
              {isK8sAppJob && onLogRoleChange ? (
                <SegmentedControl
                  label={t('appLogRoleLabel')}
                  value={logRole}
                  onValueChange={(value) => {
                    onLogRoleChange(value as 'master' | 'worker');
                    onLogPodChange?.('');
                  }}
                  options={[
                    {value: 'master', label: t('appLogRoleMaster')},
                    {value: 'worker', label: t('appLogRoleWorker')},
                  ]}
                />
              ) : null}
              {isK8sAppJob && onLogPodChange && podOptions.length > 1 ? (
                <div className='w-44'>
                  <Select
                    aria-label={t('appLogPodSelect')}
                    value={logPod || podOptions[0]?.name || ''}
                    onValueChange={onLogPodChange}
                    options={podOptions.map((p) => ({
                      value: p.name,
                      label: p.name,
                    }))}
                  />
                </div>
              ) : null}
              <SegmentedControl
                label={t('logs')}
                value={filterMode}
                onValueChange={(value) =>
                  onFilterChange(value as LogFilterMode)
                }
                options={[
                  {value: 'all', label: t('all')},
                  {value: 'warn', label: 'WARN'},
                  {value: 'error', label: 'ERROR'},
                ]}
              />
              <Tooltip content={t('downloadFullLogs')}>
                <ArcButton
                  type='button'
                  size='md'
                  variant='secondary'
                  iconOnly
                  loading={isDownloading}
                  disabled={isDownloading}
                  aria-label={t('downloadFullLogs')}
                  onClick={() => void handleDownload()}
                  data-testid='console-logs-download-btn'
                >
                  <Download className='size-3.5' aria-hidden />
                </ArcButton>
              </Tooltip>
              {onExpand ? (
                <ArcButton
                  type='button'
                  size='md'
                  variant='ghost'
                  onClick={onExpand}
                  data-testid='console-logs-expand-btn'
                >
                  <Maximize2 className='size-3.5' aria-hidden />
                  {t('expand')}
                </ArcButton>
              ) : null}
            </div>
          </div>
          <div className='flex flex-wrap items-center justify-between gap-x-3 gap-y-1 border-t border-border/60 px-3 py-1.5 text-[11px] text-muted-foreground'>
            <div className='flex min-w-0 items-center gap-3 overflow-hidden'>
              <span className='truncate tabular-nums'>
                {t('jobId')}: {job.platform_job_id || job.engine_job_id || '-'}
              </span>
              {job.engine_job_id &&
              job.platform_job_id &&
              job.engine_job_id !== job.platform_job_id ? (
                <span className='truncate tabular-nums'>
                  {t('engineJobId')}: {job.engine_job_id}
                </span>
              ) : null}
            </div>
            <div className='flex shrink-0 flex-wrap items-center gap-2'>
              {showTailWindow ? (
                onTailLinesChange ? (
                  <div className='w-32' data-testid='console-logs-tail-window'>
                    <Select
                      aria-label={t('logTailWindowSelect')}
                      value={String(effectiveTailLines)}
                      onValueChange={(value) => {
                        const parsed = Number(value);
                        if (Number.isFinite(parsed) && parsed > 0) {
                          onTailLinesChange(parsed);
                        }
                      }}
                      options={JOB_LOG_TAIL_PRESETS.map((count) => ({
                        value: String(count),
                        label: t('logTailWindow', {count}),
                      }))}
                    />
                  </div>
                ) : (
                  <span
                    className='whitespace-nowrap tabular-nums'
                    data-testid='console-logs-tail-window'
                  >
                    {t('logTailWindow', {count: effectiveTailLines})}
                  </span>
                )
              ) : null}
              {hasMoreLogs && onLoadEarlier ? (
                <ArcButton
                  type='button'
                  size='md'
                  variant='secondary'
                  loading={loadingEarlier}
                  disabled={loadingEarlier}
                  onClick={onLoadEarlier}
                  data-testid='console-logs-load-earlier-btn'
                >
                  <History className='size-3.5' aria-hidden />
                  {loadingEarlier
                    ? t('loadingEarlierLogs')
                    : t('loadEarlierLogs')}
                </ArcButton>
              ) : null}
              {showTruncatedHint ? (
                <span
                  className='whitespace-nowrap text-amber-600 dark:text-amber-400'
                  data-testid='console-logs-truncated-hint'
                >
                  {t('logTruncatedHint')}
                </span>
              ) : null}
              {onExpand ? (
                <span
                  className='shrink-0 whitespace-nowrap'
                  data-testid='console-logs-focus-hint'
                >
                  {t('logFocusHint')}
                </span>
              ) : null}
            </div>
          </div>
        </div>
        <div className='min-h-0 min-w-0 flex-1 overflow-auto p-3 font-mono text-xs'>
          {renderedLines.length > 0 ? (
            renderedLines.map((line, index) => (
              <div
                key={`${index}-${line.slice(0, 24)}`}
                className={cn(
                  'max-w-full whitespace-pre-wrap break-all',
                  getLogLineClass(line),
                )}
              >
                {line}
              </div>
            ))
          ) : logsResult === null && loading ? (
            <div className='space-y-2' data-testid='sync-job-logs-skeleton'>
              {Array.from({length: 8}).map((_, index) => (
                <Skeleton
                  key={index}
                  className='h-3.5'
                  style={{width: `${92 - ((index * 17) % 40)}%`}}
                />
              ))}
            </div>
          ) : logsResult === null && !usingArchivedLogs ? (
            <div className='space-y-2' data-testid='sync-job-logs-skeleton'>
              {Array.from({length: 8}).map((_, index) => (
                <Skeleton
                  key={index}
                  className='h-3.5'
                  style={{width: `${92 - ((index * 17) % 40)}%`}}
                />
              ))}
            </div>
          ) : isK8sPodLogs ? (
            <K8sPodLogsEmptyBanner
              onOpenK8sEvents={isK8sAppJob ? onOpenK8sEvents : undefined}
            />
          ) : isMixedLogMode ? (
            <MixedLogModeBanner clusterId={clusterId} />
          ) : (
            <JobLogsEmptyBanner clusterId={clusterId} />
          )}
        </div>
      </div>
    </div>
  );
}

export interface ExpandedJobLogsDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  job: SyncJobSummary | null;
  logsResult: SyncJobLogsResult | null;
  loading: boolean;
  filterMode: LogFilterMode;
  onFilterChange: (mode: LogFilterMode) => void;
  keyword: string;
  onKeywordChange: (keyword: string) => void;
  logRole?: 'master' | 'worker';
  onLogRoleChange?: (role: 'master' | 'worker') => void;
  logPod?: string;
  onLogPodChange?: (pod: string) => void;
  tailLines?: number;
  onTailLinesChange?: (tailLines: number) => void;
  hasMoreLogs?: boolean;
  loadingEarlier?: boolean;
  onLoadEarlier?: () => void;
  onDownloadLogs?: () => Promise<void> | void;
  downloading?: boolean;
  onOpenK8sEvents?: () => void;
}

export function ExpandedJobLogsDialog({
  open,
  onOpenChange,
  job,
  logsResult,
  loading,
  filterMode,
  onFilterChange,
  keyword,
  onKeywordChange,
  logRole = 'master',
  onLogRoleChange,
  logPod = '',
  onLogPodChange,
  tailLines,
  onTailLinesChange,
  hasMoreLogs = false,
  loadingEarlier = false,
  onLoadEarlier,
  onDownloadLogs,
  downloading,
  onOpenK8sEvents,
}: ExpandedJobLogsDialogProps) {
  const t = useTranslations('workbenchStudio');
  const {
    isK8sAppJob,
    podOptions,
    usingArchivedLogs,
    effectiveLogs,
    isK8sPodLogs,
    isMixedLogMode,
    clusterId,
  } = resolveJobLogsViewState({
    job,
    logsResult,
    loading,
    filterMode,
    logRole,
  });
  const {isDownloading, handleDownload} = useJobLogDownload({
    jobId: job?.id,
    role: isK8sAppJob ? logRole : undefined,
    pod: isK8sAppJob && logPod ? logPod : undefined,
    onDownloadLogs,
    downloading,
  });
  const lines = splitLogLines(effectiveLogs);
  const effectiveTailLines =
    tailLines ?? logsResult?.tail_lines ?? DEFAULT_JOB_LOG_TAIL_LINES;
  const showTailWindow =
    !usingArchivedLogs &&
    (hasMoreLogs ||
      (isK8sPodLogs && logsResult !== null && effectiveTailLines > 0));
  const showTruncatedHint =
    !hasMoreLogs && Boolean(logsResult?.truncated) && !usingArchivedLogs;

  return (
    <ArcDialog open={open} onOpenChange={onOpenChange}>
      <ArcDialogContent
        blurOverlay={false}
        className='arc-compact h-[88vh]! w-[min(96vw,1400px)]!'
        bodyClassName='flex min-h-0 flex-1 flex-col gap-3 overflow-hidden'
        aria-describedby={undefined}
        title={t('logViewer')}
        data-testid='sync-job-logs-expanded-dialog'
      >
        <div className='studio-sidebar-chrome flex flex-wrap items-center justify-between gap-2'>
          <div className='flex flex-wrap items-center gap-2'>
            <div className='w-[280px] [&_label]:sr-only'>
              <SearchField
                label={t('searchLogKeyword')}
                value={keyword}
                onValueChange={onKeywordChange}
                placeholder={t('searchLogKeyword')}
                clearLabel={t('clearSearch')}
                data-testid='expanded-logs-keyword-search'
              />
            </div>
            <SegmentedControl
              label={t('logs')}
              value={filterMode}
              onValueChange={(value) => onFilterChange(value as LogFilterMode)}
              options={[
                {value: 'all', label: t('all')},
                {value: 'warn', label: 'WARN'},
                {value: 'error', label: 'ERROR'},
              ]}
            />
            {isK8sAppJob && onLogRoleChange ? (
              <SegmentedControl
                label={t('appLogRoleLabel')}
                value={logRole}
                onValueChange={(value) => {
                  onLogRoleChange(value as 'master' | 'worker');
                  onLogPodChange?.('');
                }}
                options={[
                  {value: 'master', label: t('appLogRoleMaster')},
                  {value: 'worker', label: t('appLogRoleWorker')},
                ]}
              />
            ) : null}
            {isK8sAppJob && onLogPodChange && podOptions.length > 1 ? (
              <div className='w-44'>
                <Select
                  aria-label={t('appLogPodSelect')}
                  value={logPod || podOptions[0]?.name || ''}
                  onValueChange={onLogPodChange}
                  options={podOptions.map((p) => ({
                    value: p.name,
                    label: p.name,
                  }))}
                />
              </div>
            ) : null}
          </div>
          <div className='flex flex-wrap items-center gap-2 text-xs text-muted-foreground'>
            {usingArchivedLogs ? (
              <Badge
                variant='outline'
                className='border-border/60 bg-muted/40 text-[10px] text-muted-foreground'
              >
                {t('archivedSnapshotBadge')}
              </Badge>
            ) : null}
            {showTailWindow ? (
              onTailLinesChange ? (
                <div className='w-32' data-testid='expanded-logs-tail-window'>
                  <Select
                    aria-label={t('logTailWindowSelect')}
                    value={String(effectiveTailLines)}
                    onValueChange={(value) => {
                      const parsed = Number(value);
                      if (Number.isFinite(parsed) && parsed > 0) {
                        onTailLinesChange(parsed);
                      }
                    }}
                    options={JOB_LOG_TAIL_PRESETS.map((count) => ({
                      value: String(count),
                      label: t('logTailWindow', {count}),
                    }))}
                  />
                </div>
              ) : (
                <span
                  className='whitespace-nowrap tabular-nums'
                  data-testid='expanded-logs-tail-window'
                >
                  {t('logTailWindow', {count: effectiveTailLines})}
                </span>
              )
            ) : null}
            {showTruncatedHint ? (
              <span
                className='whitespace-nowrap text-amber-600 dark:text-amber-400'
                data-testid='expanded-logs-truncated-hint'
              >
                {t('logTruncatedHint')}
              </span>
            ) : null}
            <span
              className='whitespace-nowrap tabular-nums'
              data-testid='expanded-logs-total-lines'
            >
              {loading && lines.length === 0
                ? t('loadingAllLogs')
                : t('totalLines', {
                    count: lines.length,
                  })}
            </span>
            {hasMoreLogs && onLoadEarlier ? (
              <ArcButton
                type='button'
                size='md'
                variant='secondary'
                loading={loadingEarlier}
                disabled={loadingEarlier}
                onClick={onLoadEarlier}
                data-testid='expanded-logs-load-earlier-btn'
              >
                <History className='size-3.5' aria-hidden />
                {loadingEarlier ? t('loadingEarlierLogs') : t('loadEarlierLogs')}
              </ArcButton>
            ) : null}
            {job?.id ? (
              <Tooltip content={t('downloadFullLogs')}>
                <ArcButton
                  type='button'
                  size='md'
                  variant='secondary'
                  iconOnly
                  loading={isDownloading}
                  disabled={isDownloading}
                  aria-label={t('downloadFullLogs')}
                  onClick={() => void handleDownload()}
                  data-testid='expanded-logs-download-btn'
                >
                  <Download className='size-3.5' aria-hidden />
                </ArcButton>
              </Tooltip>
            ) : null}
          </div>
        </div>
        <div className='min-h-0 flex-1'>
          <VirtualizedLogViewer
            lines={lines}
            loading={loading}
            emptyText={t('noLogs')}
            emptyNode={
              !usingArchivedLogs &&
              isK8sPodLogs &&
              logsResult !== null ? (
                <K8sPodLogsEmptyBanner
                  onOpenK8sEvents={
                    isK8sAppJob && onOpenK8sEvents
                      ? () => {
                          onOpenChange(false);
                          onOpenK8sEvents();
                        }
                      : undefined
                  }
                />
              ) : !usingArchivedLogs && isMixedLogMode ? (
                <MixedLogModeBanner clusterId={clusterId} />
              ) : undefined
            }
            data-testid='expanded-virtualized-log-viewer'
          />
        </div>
      </ArcDialogContent>
    </ArcDialog>
  );
}
