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

import {useCallback, useEffect, useMemo, useRef, useState, type ReactNode} from 'react';
import dynamic from 'next/dynamic';
import {useRouter} from 'next/navigation';
import {ArrowUpRight, TriangleAlert} from 'lucide-react';
import {
  buildClusterDashboardHref,
  buildJobTimeWindow,
} from '@/lib/observability-links';
import {
  AnimatedExternalLinkIcon as ExternalLink,
  AnimatedRefreshCwIcon as RefreshCw,
} from '@/components/icons/animated';
import {useTranslations} from 'next-intl';
import {Badge, type BadgeTone} from '@/components/arc/badge/badge';
import {Button} from '@/components/arc/button/button';
import {Select} from '@/components/arc/select/select';
import {CopyButton} from '@/components/arc/copy-button/copy-button';
import {EmptyState} from '@/components/arc/empty-state/empty-state';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {Tabs, TabsContent, TabsList, TabsTrigger} from '@/components/arc/tabs/tabs';
import {HelpHint} from '@/components/common/HelpHint';
import {Dialog, DialogContent} from '@/components/arc/dialog/dialog';
import {Skeleton} from '@/components/ui/skeleton';
import {Tooltip, TooltipContent, TooltipTrigger} from '@/components/ui/tooltip';
import {ExpandableTextPanel, TruncatedText} from '@/components/common/layout';
import {SeaTunnelObserveMenu} from '@/components/common/cluster/SeaTunnelObserveMenu';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import services from '@/lib/services';
import type {SyncJobInstance, SyncJobK8sEvent} from '@/lib/services/sync';
import {ConnectorMissingHint} from '../ConnectorMissingHint';
import {JobEventTimelineContent} from '../JobEventTimelineDialog';
import {JobOutcomeHints} from '../JobOutcomeHints';
import {JobScriptDialogContent} from '../StudioDialogs';
import {JobMetricsPanel} from './JobMetricsPanel';
import {
  formatJobDateTime,
  formatJobDuration,
  getDisplayJobLifecycleStatus,
  getExecutionChannelLabel,
  getJobActionState,
  getJobStatusLabel,
  getRealtimeEntry,
  getRunModeLabel,
  getSyncJobClusterId,
  hasMetricByteData,
  submitSpecExecutionMode,
  toObject,
  type MetricUnitMode,
} from '../sync-studio-utils';
import {cn} from '@/lib/utils';
import {normalizeJobDag} from './dag-model';
import {useJobPlanDag} from './use-job-realtime';
import {extractK8sEventsSnapshot} from '@/lib/sync-snapshots';
import type {JobDetailTab} from './types';
import {jobDisplayName, jobWorkbenchHref} from '../job-table/job-table-format';

const TOPOLOGY_VIEW_KEY = 'stx.jobTopology.view';
const HIDDEN_CONFIG_KEYS = ['engine.observability', 'external_url', 'preview_sink_jar'];

function isHiddenConfigKey(key: string): boolean {
  const normalized = key.trim().toLowerCase();
  return HIDDEN_CONFIG_KEYS.some((item) => normalized === item || normalized.endsWith(`.${item}`));
}

const JobTopology = dynamic(() => import('./JobTopology'), {
  ssr: false,
  loading: () => <Skeleton className='h-full w-full rounded-lg' />,
});

const SUBMIT_SPEC_FIELDS = [
  {key: 'job_name', label: 'jobName'},
  {key: 'format', label: 'format'},
  {key: 'cluster_id', label: 'cluster'},
  {key: 'execution_backend', label: 'executionBackend'},
  {key: 'application_id', label: 'applicationId'},
  {key: 'namespace', label: 'namespace'},
  {key: 'service_account', label: 'serviceAccount'},
  {key: 'ephemeral_cluster_id', label: 'ephemeralCluster'},
  {key: 'engine_api_mode', label: 'engineApiMode'},
  {key: 'engine_base_url', label: 'engineBaseUrl'},
  {key: 'engine_version', label: 'engineVersion'},
  {key: 'trigger_source', label: 'triggerSource'},
  {key: 'start_with_savepoint', label: 'startWithSavepoint'},
  {key: 'restore_mode', label: 'restoreMode'},
  {key: 'restore_source_job_id', label: 'restoreSourceJob'},
  {key: 'stop_timeout_seconds', label: 'stopTimeout'},
  {key: 'target_host_id', label: 'targetHost'},
] as const;

export interface JobDetailActionContext {
  isAdmin: boolean;
  isOwner: boolean;
  canRun: boolean;
  currentUserId?: number;
  disableRecover: boolean;
}

function jobStatusTone(status: string): BadgeTone {
  switch (status.trim().toUpperCase()) {
    case 'SUCCESS':
    case 'FINISHED':
    case 'SAVEPOINT_DONE':
      return 'success';
    case 'RUNNING':
      return 'info';
    case 'FAILED':
    case 'SAVEPOINT_FAILED':
      return 'danger';
    case 'CANCELED':
    case 'CANCELLED':
      return 'neutral';
    default:
      return 'warning';
  }
}

function stringifyValue(value: unknown): string {
  if (value === null || value === undefined || value === '') {
    return '-';
  }
  return typeof value === 'string' ? value : JSON.stringify(value);
}

export function JobDetailDialog({
  job,
  open,
  onOpenChange,
  onSelectRun,
  tab,
  onTabChange,
  actionContext,
  onRecover,
  onCancel,
  onForceStop,
  showOpenInWorkbench = false,
  onSavepointStop,
  logsSlot,
  checkpointSlot,
  monacoTheme,
}: {
  job: SyncJobInstance | null;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onSelectRun?: (next: SyncJobInstance) => void;
  tab: JobDetailTab;
  onTabChange: (tab: JobDetailTab) => void;
  actionContext: JobDetailActionContext;
  onRecover: (jobId: number) => void;
  onCancel: (jobId: number) => void;
  onForceStop?: (job: SyncJobInstance) => void;
  showOpenInWorkbench?: boolean;
  onSavepointStop: (jobId: number) => void;
  logsSlot: ReactNode;
  checkpointSlot: ReactNode;
  monacoTheme: string;
}) {
  const t = useTranslations('workbenchStudio.jobDetail');
  const tJob = useTranslations('jobTable');
  const tCommon = useTranslations('common');
  const tMetrics = useTranslations('workbenchStudio.jobDetail.metricsView');
  const tStudio = useTranslations('workbenchStudio');
  const tObs = useTranslations('observability');
  const router = useRouter();
  const [topologyView, setTopologyView] = useState<'topology' | 'flow'>('topology');
  useEffect(() => {
    try {
      if (window.localStorage.getItem(TOPOLOGY_VIEW_KEY) === 'flow') {
        setTopologyView('flow');
      }
    } catch {
      setTopologyView('topology');
    }
  }, []);
  const changeTopologyView = (value: string) => {
    const next = value === 'flow' ? 'flow' : 'topology';
    setTopologyView(next);
    try {
      window.localStorage.setItem(TOPOLOGY_VIEW_KEY, next);
    } catch {
      return;
    }
  };
  const [errorExpanded, setErrorExpanded] = useState(false);
  const [metricsView, setMetricsView] = useState<'snapshot' | 'trend'>('snapshot');
  const [k8sEvents, setK8sEvents] = useState<SyncJobK8sEvent[]>([]);
  const [k8sEventsLoading, setK8sEventsLoading] = useState(false);
  const [k8sEventsError, setK8sEventsError] = useState<string | null>(null);
  const [metricsUnit, setMetricsUnit] = useState<MetricUnitMode>('rows');

  const submitSpecObj = (job?.submit_spec ?? {}) as Record<string, unknown>;
  const external = job?.source === 'external';
  const hasSubmittedContent = typeof submitSpecObj.submitted_content === 'string' && submitSpecObj.submitted_content.trim() !== '';
  const runtimeJobDag = job?.result_preview?.job_dag;
  const runtimeGraph = useMemo(() => normalizeJobDag(runtimeJobDag), [runtimeJobDag]);
  const hasRuntimeDag = runtimeGraph.vertices.length > 0;
  const canSwitchView =
    tab === 'topology' &&
    runtimeGraph.vertices.some((v) => v.type === 'source') &&
    runtimeGraph.vertices.some((v) => v.type === 'sink');
  const showFlow = canSwitchView && topologyView === 'flow';
  const planDag = useJobPlanDag(
    job?.id ?? null,
    open &&
      Boolean(job?.id) &&
      !hasRuntimeDag &&
      (tab === 'topology' || tab === 'config') &&
      (!external || hasSubmittedContent),
  );
  const planFailure = planDag.error ? 'inspect_failed' : planDag.data?.reason;
  const retryPlan = planDag.delayed || Boolean(planFailure && !['no_submitted_content', 'local_mode'].includes(planFailure));
  const planFallbackDag =
    planDag.data?.available && planDag.data.webui_job?.jobDag
      ? planDag.data.webui_job.jobDag
      : null;
  const hasPlanFallbackDag = useMemo(
    () =>
      Boolean(planFallbackDag) &&
      normalizeJobDag(planFallbackDag).vertices.length > 0,
    [planFallbackDag],
  );
  const envOptions = useMemo(
    () =>
      normalizeJobDag(
        hasRuntimeDag
          ? runtimeJobDag
          : hasPlanFallbackDag
            ? planFallbackDag
            : null,
      ).envOptions,
    [hasRuntimeDag, hasPlanFallbackDag, runtimeJobDag, planFallbackDag],
  );
  const visibleEnvOptions = useMemo(
    () => Object.entries(envOptions).filter(([key]) => !isHiddenConfigKey(key)),
    [envOptions],
  );
  const eventsSnapshot = useMemo(
    () => extractK8sEventsSnapshot(job?.result_preview),
    [job?.result_preview],
  );
  const isK8sAppJob =
    submitSpecObj['execution_backend'] === 'kubernetes_application';
  const statusLower = String(job?.status || '').trim().toLowerCase();
  const isTerminalJobStatus =
    statusLower === 'success' ||
    statusLower === 'finished' ||
    statusLower === 'failed' ||
    statusLower === 'canceled' ||
    statusLower === 'cancelled' ||
    statusLower === 'ended_unknown' ||
    statusLower === 'savepoint_done' ||
    statusLower === 'savepoint_failed';

  const loadK8sEvents = useCallback(async () => {
    if (!job || !isK8sAppJob) {
      return;
    }
    setK8sEventsLoading(true);
    setK8sEventsError(null);
    try {
      const items = await services.sync.getJobK8sEvents(job.id);
      setK8sEvents(items);
    } catch (err) {
      setK8sEventsError(
        err instanceof Error ? err.message : t('k8sEventsLoadError'),
      );
    } finally {
      setK8sEventsLoading(false);
    }
  }, [isK8sAppJob, job, t]);

  useEffect(() => {
    if (open && tab === 'k8s-events' && isK8sAppJob && job) {
      void loadK8sEvents();
    }
  }, [open, tab, isK8sAppJob, job, loadK8sEvents]);
  const rawMetrics = job?.result_preview?.metrics;
  const canSwitchMetricsUnit = useMemo(
    () => hasMetricByteData(toObject(rawMetrics)),
    [rawMetrics],
  );
  const effectiveMetricsUnit: MetricUnitMode = canSwitchMetricsUnit ? metricsUnit : 'rows';

  const runRequest = useRef<symbol | null>(null);
  const [runLoadFailed, setRunLoadFailed] = useState(false);
  useEffect(() => {
    setRunLoadFailed(false);
    return () => {
      runRequest.current = null;
    };
  }, [job?.id, open]);

  async function selectRun(id: number) {
    const request = Symbol();
    runRequest.current = request;
    setRunLoadFailed(false);
    try {
      const next = await services.sync.getJob(id);
      if (request === runRequest.current && next.id === id) {
        onSelectRun?.(next);
      }
    } catch {
      if (request === runRequest.current) {
        setRunLoadFailed(true);
      }
    }
  }

  if (!job) {
    return null;
  }

  const displayStatus = getDisplayJobLifecycleStatus(job);
  const realtimeEntry = getRealtimeEntry(job);
  const actions = getJobActionState(job, actionContext);
  const clusterId = getSyncJobClusterId(job);
  const engineJobId = String(job.engine_job_id || '').trim();
  const local = submitSpecExecutionMode(job.submit_spec) === 'local';
  const eventsSupported = !local;
  const submitSpec = submitSpecObj;
  const applicationId = String(submitSpec['application_id'] || '').trim();
  const ephemeralClusterId = Number(submitSpec['ephemeral_cluster_id']) || 0;
  const errorMessage = String(job.error_message || '').trim();

  const usingArchivedK8sEvents =
    k8sEvents.length === 0 && (eventsSnapshot?.events.length ?? 0) > 0;
  const displayedK8sEvents = usingArchivedK8sEvents
    ? eventsSnapshot!.events
    : k8sEvents;

  const duration = job.status === 'ended_unknown' ? '-' : formatJobDuration(job.started_at, job.finished_at);
  const runs = job.external_runs ?? [];
  const historical = runs.length > 0 && runs[0].id !== job.id;
  const runLabel = (status: string) => status === 'ended_unknown' ? t('endedUnknown') : getJobStatusLabel(status);
  const meta: Array<{label: string; value: string; mono?: boolean; copy?: boolean}> = [
    ...(job.platform_job_id ? [{label: t('meta.platformJobId'), value: job.platform_job_id, mono: true, copy: true}] : []),
    ...(applicationId
      ? [{label: t('meta.applicationId'), value: applicationId, mono: true, copy: true}]
      : []),
    {label: t('meta.engineJobId'), value: engineJobId || '-', mono: true, copy: Boolean(engineJobId)},
    {label: t('meta.mode'), value: `${getRunModeLabel(job, tStudio)}${job.task_version > 0 ? ` · v${job.task_version}` : ''}`},
    {label: t('meta.channel'), value: getExecutionChannelLabel(job, 'detail')},
    {label: t('meta.startTime'), value: formatJobDateTime(job.started_at), mono: true},
    ...(job.finished_at ? [{label: t('meta.endTime'), value: formatJobDateTime(job.finished_at), mono: true}] : []),
    {label: t('meta.duration'), value: duration, mono: true},
  ];

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        aria-describedby={undefined}
        className='arc-compact h-[88vh]! w-[min(92vw,1400px)]!'
        bodyClassName='flex min-h-0 flex-1 flex-col p-0! overflow-hidden'
        data-testid='sync-job-detail'
        title={
          <span className='flex flex-wrap items-center gap-2 pr-4'>
            <span>{jobDisplayName(job)}</span>
            <Badge tone={jobStatusTone(displayStatus)} size='sm' dot outline>
              {job.status === 'cancelling' || job.status === 'cancel_requested' ? tJob('groups.stopping') : runLabel(job.status === 'ended_unknown' ? job.status : displayStatus)}
            </Badge>
            <JobOutcomeHints job={job} />
            {onSelectRun && runs.length > 1 ? (
              <span className='min-w-0 max-w-full tabular-nums'>
                <Select
                  aria-label={t('runHistory')}
                  value={String(job.id)}
                  options={runs.map((run) => ({
                    value: String(run.id),
                    label: `#${run.id} · ${formatJobDateTime(run.started_at)} · ${runLabel(run.status)}`,
                  }))}
                  onValueChange={(id) => void selectRun(Number(id))}
                />
              </span>
            ) : null}
            {runLoadFailed ? <span role='alert'>{t('runLoadFailed')}</span> : null}
            <span className='ml-auto flex flex-wrap items-center gap-1.5'>
              {clusterId && engineJobId && !historical && !job.external_run_pending && !local && !isK8sAppJob ? (
                <SeaTunnelObserveMenu clusterId={clusterId} engineJobId={engineJobId} variant='button' />
              ) : null}
              {showOpenInWorkbench && job.source !== 'external' && Number(job.task_id) > 0 ? (
                <Button
                  size='sm'
                  variant='secondary'
                  onClick={() => {
                    onOpenChange(false);
                    router.push(jobWorkbenchHref(job));
                  }}
                >
                  <ExternalLink className='size-3.5' aria-hidden />
                  {tJob('openInWorkbench')}
                </Button>
              ) : null}
              {actions.showRecover ? (
                <Tooltip>
                  <TooltipTrigger asChild>
                    <span>
                      <Button size='sm' variant='secondary' disabled={!actions.canRecover} onClick={() => onRecover(job.id)}>
                        {tStudio('recover')}
                      </Button>
                    </span>
                  </TooltipTrigger>
                  <TooltipContent>
                    {!actionContext.canRun
                      ? tStudio('readOnlyRecoverTooltip')
                      : tStudio('historyRecoverTooltip')}
                  </TooltipContent>
                </Tooltip>
              ) : null}
              {actions.showStop ? (
                <>
                  <Button size='sm' variant='secondary' disabled={!actions.canStop} onClick={() => onSavepointStop(job.id)}>
                    {tStudio('savepointStop')}
                  </Button>
                  <Button size='sm' variant='danger' disabled={!actions.canStop} onClick={() => onCancel(job.id)}>
                    {tStudio('stop')}
                  </Button>
                </>
              ) : null}
              {onForceStop && actions.showForceStop && actions.canForceStop ? (
                <Button size='sm' variant='danger' onClick={() => onForceStop(job)}>
                  {tJob('forceStop')}
                </Button>
              ) : null}
            </span>
          </span>
        }
      >
        <div className='space-y-2 border-b border-border/60 px-5 py-2.5 text-left'>
          <dl className='flex flex-wrap gap-x-5 gap-y-1 text-xs'>
            {meta.map((item) => (
              <div key={item.label} className='flex min-w-0 items-center gap-1.5'>
                <dt className='whitespace-nowrap text-muted-foreground'>{item.label}</dt>
                <dd className='min-w-0 max-w-[260px]'>
                  <TruncatedText
                    text={item.value}
                    mono={item.mono}
                    className='text-foreground'
                  />
                </dd>
                {item.copy ? (
                  <CopyButton
                    value={item.value}
                    label={t('copy')}
                    iconOnly
                    variant='plain'
                  />
                ) : null}
              </div>
            ))}
            {ephemeralClusterId > 0 ? (
              <div className='flex min-w-0 items-center gap-1.5'>
                <dt className='whitespace-nowrap text-muted-foreground'>
                  {t('meta.ephemeralCluster')}
                </dt>
                <dd>
                  <button
                    type='button'
                    data-testid='job-detail-ephemeral-cluster-link'
                    className='inline-flex items-center gap-1 font-mono text-xs text-primary hover:underline'
                    onClick={() => {
                      onOpenChange(false);
                      router.push(`/clusters/${ephemeralClusterId}`);
                    }}
                  >
                    #{ephemeralClusterId}
                    <ExternalLink className='size-3.5' aria-hidden />
                  </button>
                </dd>
              </div>
            ) : null}
          </dl>
          {errorMessage ? (
            <div className='rounded-md border border-destructive/30 bg-destructive/5 px-2.5 py-1.5 text-xs'>
              <div className='flex items-start gap-2'>
                <TriangleAlert className='mt-0.5 size-3.5 shrink-0 text-destructive' />
                {errorExpanded ? (
                  <span className='min-w-0 flex-1 text-destructive'>
                    {t('errorTitle')}
                  </span>
                ) : (
                  <TruncatedText
                    text={errorMessage}
                    className='min-w-0 flex-1 text-destructive'
                  />
                )}
                <button type='button' className='shrink-0 text-muted-foreground hover:text-foreground' onClick={() => setErrorExpanded((value) => !value)}>
                  {errorExpanded ? t('collapse') : t('expand')}
                </button>
              </div>
              <ConnectorMissingHint
                message={errorMessage}
                preview={job.run_type === 'preview'}
                className='mt-1.5'
              />
              {errorExpanded ? (
                <ExpandableTextPanel content={errorMessage} height={180} wrap className='mt-1.5' />
              ) : null}
            </div>
          ) : null}
        </div>

        <Tabs value={tab} onValueChange={(value) => onTabChange(value as JobDetailTab)} className='flex min-h-0 flex-1 flex-col'>
          <div className='studio-detail-tabs flex min-w-0 flex-wrap items-center gap-x-3 gap-y-2 px-5 pt-2.5'>
          <div className={cn('min-w-0 max-w-full overflow-x-auto', canSwitchView && 'flex-[1_1_230px]')}>
          <TabsList aria-label={t('title', {id: job.id})}>
            <TabsTrigger value='topology'>{t('tabs.topology')}</TabsTrigger>
            <TabsTrigger value='metrics'>{t('tabs.metrics')}</TabsTrigger>
            <TabsTrigger value='checkpoint'>{t('tabs.checkpoint')}</TabsTrigger>
            <TabsTrigger value='logs'>{t('tabs.logs')}</TabsTrigger>
            <Tooltip>
              <TooltipTrigger asChild>
                <span>
                  <TabsTrigger value='events' disabled={!eventsSupported}>
                    {t('tabs.events')}
                  </TabsTrigger>
                </span>
              </TooltipTrigger>
              {!eventsSupported ? <TooltipContent>{t('eventsUnsupported')}</TooltipContent> : null}
            </Tooltip>
            {isK8sAppJob ? (
              <TabsTrigger
                value='k8s-events'
                data-testid='job-detail-tab-k8s-events'
              >
                {t('tabs.k8sEvents')}
              </TabsTrigger>
            ) : null}
            <TabsTrigger value='config'>{t('tabs.config')}</TabsTrigger>
            <TabsTrigger value='script'>{t('tabs.script')}</TabsTrigger>
          </TabsList>
          </div>
          {canSwitchView && (
            <SegmentedControl
              className='ml-auto max-w-full'
              label={t('flow.view')}
              value={topologyView}
              options={[
                {value: 'topology', label: t('flow.topology')},
                {value: 'flow', label: t('flow.title')},
              ]}
              onValueChange={changeTopologyView}
            />
          )}
          {tab === 'metrics' ? (
            <div className='ml-auto flex max-w-full flex-wrap items-center gap-1.5'>
              {clusterId && !local ? (
                <Button
                  type='button'
                  size='sm'
                  variant='secondary'
                  data-testid='job-detail-open-cluster-dashboard'
                  onClick={() => {
                    onOpenChange(false);
                    router.push(
                      buildClusterDashboardHref({
                        clusterId:
                          isK8sAppJob && ephemeralClusterId > 0
                            ? ephemeralClusterId
                            : clusterId,
                        ...buildJobTimeWindow(job.started_at, job.finished_at),
                      }),
                    );
                  }}
                >
                  <ArrowUpRight className='size-3.5' aria-hidden />
                  {tObs('clusterDashboard')}
                </Button>
              ) : null}
              {canSwitchMetricsUnit ? (
                <SegmentedControl
                  label={tMetrics('unitMode')}
                  value={effectiveMetricsUnit}
                  onValueChange={(value) => setMetricsUnit(value as MetricUnitMode)}
                  options={[
                    {value: 'rows', label: tMetrics('unitRows')},
                    {value: 'bytes', label: tMetrics('unitBytes')},
                  ]}
                />
              ) : null}
              <SegmentedControl
                label={t('tabs.metrics')}
                value={metricsView}
                onValueChange={(value) => setMetricsView(value as 'snapshot' | 'trend')}
                options={[
                  {value: 'snapshot', label: tMetrics('snapshot')},
                  {value: 'trend', label: tMetrics('trend')},
                ]}
              />
              <HelpHint
                label={t('tabs.metrics')}
                content={metricsView === 'snapshot' ? tMetrics('snapshotHint') : tMetrics('trendHint')}
              />
            </div>
          ) : null}
          </div>

          <div className={showFlow ? 'min-h-0 flex-1' : 'min-h-0 flex-1 px-5 pb-4'}>
            <TabsContent value='topology' className='mt-0! h-full min-h-0 overflow-hidden'>
              {hasRuntimeDag ? (
                <JobTopology
                  mode='runtime'
                  jobDag={runtimeJobDag}
                  metrics={job.result_preview?.metrics}
                  flow={showFlow ? {
                    active: open && tab === 'topology',
                    eventsSupported,
                    clusterId: clusterId ?? job.cluster_id,
                    status: job.status,
                    duration: job.finished_at && duration !== '-' ? duration : undefined,
                    delay: job.cdc_delay,
                    errorMessage,
                  } : undefined}
                  key={`${job.id}:${engineJobId}:${job.execution_id}`}
                  jobId={job.id}
                  engineJobId={open && tab === 'topology' ? engineJobId : undefined}
                  executionId={job.execution_id}
                  planDagEnabled={!external || hasSubmittedContent}
                  realtimeEnabled={tab === 'topology' && realtimeEntry.supported && realtimeEntry.running}
                  running={showFlow ? statusLower === 'running' : realtimeEntry.running}
                  k8sAppTerminalSnapshot={isK8sAppJob && isTerminalJobStatus}
                />
              ) : planDag.loading && !planDag.delayed ? (
                <Skeleton className='h-full w-full rounded-lg' data-testid='job-detail-plan-dag-loading' />
              ) : hasPlanFallbackDag ? (
                <div className='flex h-full min-h-0 flex-col gap-2'>
                  <div
                    className='flex shrink-0 flex-wrap items-center gap-2'
                    data-testid='job-detail-plan-dag-badge'
                  >
                    <Badge size='sm' tone='info' outline>
                      {t('planDagFallbackBadge')}
                    </Badge>
                  </div>
                  <div className='min-h-0 flex-1'>
                    <JobTopology
                      mode='plan'
                      jobDag={planFallbackDag}
                      key={`${job.id}:${engineJobId}:${job.execution_id}`}
                      jobId={job.id}
                      engineJobId={open && tab === 'topology' && !isK8sAppJob ? engineJobId : undefined}
                      executionId={job.execution_id}
                      planDagEnabled={!external || hasSubmittedContent}
                      warnings={planDag.data?.warnings}
                    />
                  </div>
                </div>
              ) : (
                <div className='flex h-full flex-col items-center justify-center gap-2 overflow-auto text-center text-sm text-muted-foreground'>
                  <div role='status'>
                    <p>{t('noRuntimeDag')}</p>
                    {planDag.delayed ? (
                      <p>{t('planLoading')}</p>
                    ) : planFailure && t.has(`planReason.${planFailure}`) ? (
                      <p>{t(`planReason.${planFailure}`)}</p>
                    ) : null}
                  </div>
                  {retryPlan ? (
                    <Button
                      type='button'
                      size='sm'
                      variant='secondary'
                      onClick={planDag.refresh}
                      data-testid='job-detail-plan-dag-retry'
                    >
                      <RefreshCw className='size-3.5' aria-hidden />
                      {tCommon('retry')}
                    </Button>
                  ) : null}
                </div>
              )}
            </TabsContent>
            <TabsContent value='metrics' className='mt-0! flex h-full min-h-0 flex-col overflow-hidden'>
              {tab === 'metrics' ? (
                <JobMetricsPanel
                  job={job}
                  active={tab === 'metrics'}
                  view={metricsView}
                  unit={effectiveMetricsUnit}
                  onViewChange={setMetricsView}
                  onOpenCheckpoint={() => onTabChange('checkpoint')}
                />
              ) : null}
            </TabsContent>
            <TabsContent value='checkpoint' className='mt-0! h-full min-h-0 overflow-auto'>
              {tab === 'checkpoint' ? checkpointSlot : null}
            </TabsContent>
            <TabsContent value='logs' className='mt-0! h-full min-h-0 overflow-hidden'>
              {tab === 'logs' ? logsSlot : null}
            </TabsContent>
            <TabsContent value='events' className='mt-0! h-full min-h-0'>
              <JobEventTimelineContent job={job} active={tab === 'events' && eventsSupported} />
            </TabsContent>
            {isK8sAppJob ? (
              <TabsContent
                value='k8s-events'
                className='mt-0! flex h-full min-h-0 flex-col overflow-hidden'
                data-testid='job-detail-k8s-events-panel'
              >
                <div className='flex items-center justify-between gap-2 pb-2'>
                  <div className='flex flex-wrap items-center gap-2'>
                    <span className='text-xs text-muted-foreground'>
                      {applicationId || job.platform_job_id}
                    </span>
                    {usingArchivedK8sEvents && !k8sEventsLoading ? (
                      <Badge
                        size='sm'
                        tone='neutral'
                        outline
                        data-testid='job-detail-k8s-events-archived-badge'
                      >
                        {t('archivedSnapshotBadge')}
                      </Badge>
                    ) : null}
                  </div>
                  <Button
                    type='button'
                    size='sm'
                    variant='secondary'
                    iconOnly
                    loading={k8sEventsLoading}
                    aria-label={tCommon('refresh')}
                    title={tCommon('refresh')}
                    onClick={() => void loadK8sEvents()}
                  >
                    <RefreshCw className='size-3.5' aria-hidden />
                  </Button>
                </div>
                {k8sEventsLoading && displayedK8sEvents.length === 0 ? (
                  <div className='space-y-2'>
                    <Skeleton className='h-8 w-full' />
                    <Skeleton className='h-8 w-full' />
                  </div>
                ) : k8sEventsError && displayedK8sEvents.length === 0 ? (
                  <div className='rounded-[var(--radius-control)] border border-destructive/30 bg-destructive/5 px-3 py-2 text-xs text-destructive'>
                    {k8sEventsError}
                  </div>
                ) : displayedK8sEvents.length === 0 ? (
                  <div className='flex h-full items-center justify-center'>
                    <EmptyState
                      title={t('tabs.k8sEvents')}
                      description={t('k8sEventsEmpty')}
                    />
                  </div>
                ) : (
                  <div className='min-h-0 flex-1 overflow-auto rounded-[var(--radius-control)] border-[0.5px] border-border/80'>
                    <Table className='table-fixed min-w-[760px]'>
                      <TableHeader>
                        <TableRow>
                          <TableHead className='w-[76px]'>{t('k8sEventsType')}</TableHead>
                          <TableHead className='w-[120px]'>{t('k8sEventsReason')}</TableHead>
                          <TableHead className='w-[140px]'>{t('k8sEventsObject')}</TableHead>
                          <TableHead>{t('k8sEventsMessage')}</TableHead>
                          <TableHead className='w-[52px] text-right'>{t('k8sEventsCount')}</TableHead>
                          <TableHead className='w-[142px]'>{t('k8sEventsTime')}</TableHead>
                        </TableRow>
                      </TableHeader>
                      <TableBody>
                        {displayedK8sEvents.map((ev, idx) => {
                          const objectText = `${ev.object_kind ? `${ev.object_kind}/` : ''}${ev.object_name || '-'}`;
                          return (
                            <TableRow key={`${ev.object_name}-${ev.reason}-${idx}`}>
                              <TableCell>
                                <Badge
                                  size='sm'
                                  tone={ev.type === 'Warning' ? 'warning' : 'neutral'}
                                >
                                  {ev.type || 'Normal'}
                                </Badge>
                              </TableCell>
                              <TableCell className='overflow-hidden font-mono text-xs'>
                                <TruncatedText text={ev.reason} mono />
                              </TableCell>
                              <TableCell className='overflow-hidden font-mono text-xs text-muted-foreground'>
                                <TruncatedText text={objectText} mono />
                              </TableCell>
                              <TableCell className='overflow-hidden text-xs'>
                                <TruncatedText text={ev.message} />
                              </TableCell>
                              <TableCell className='text-right font-mono text-xs whitespace-nowrap tabular-nums'>
                                {ev.count || 1}
                              </TableCell>
                              <TableCell className='font-mono text-xs text-muted-foreground whitespace-nowrap tabular-nums'>
                                {ev.last_seen ? formatJobDateTime(ev.last_seen) : '-'}
                              </TableCell>
                            </TableRow>
                          );
                        })}
                      </TableBody>
                    </Table>
                  </div>
                )}
              </TabsContent>
            ) : null}
            <TabsContent value='config' className='mt-0! h-full min-h-0 overflow-auto'>
              <div className='grid gap-4 lg:grid-cols-2'>
                <section>
                  <h3 className='mb-1.5 text-xs font-semibold'>{t('config.env')}</h3>
                  <dl className='divide-y divide-border/50 rounded-md border border-border/60 text-xs'>
                    {visibleEnvOptions.length === 0 ? (
                      <div className='px-2.5 py-2 text-muted-foreground'>{t('config.empty')}</div>
                    ) : (
                      visibleEnvOptions.map(([key, value]) => (
                        <div key={key} className='grid grid-cols-[minmax(140px,40%)_1fr] gap-2 px-2.5 py-1.5'>
                          <dt className='break-all font-mono text-muted-foreground'>{key}</dt>
                          <dd className='break-all font-mono'>{value}</dd>
                        </div>
                      ))
                    )}
                  </dl>
                </section>
                <section>
                  <h3 className='mb-1.5 text-xs font-semibold'>{t('config.submit')}</h3>
                  <dl className='divide-y divide-border/50 rounded-md border border-border/60 text-xs'>
                    {SUBMIT_SPEC_FIELDS.filter((field) => submitSpec[field.key] !== undefined).map((field) => (
                      <div key={field.key} className='grid grid-cols-[minmax(140px,40%)_1fr] gap-2 px-2.5 py-1.5'>
                        <dt className='min-w-0 text-muted-foreground'>{t(`config.fields.${field.label}`)}</dt>
                        <dd className='min-w-0 break-words font-mono'>{stringifyValue(submitSpec[field.key])}</dd>
                      </div>
                    ))}
                  </dl>
                </section>
              </div>
            </TabsContent>
            <TabsContent value='script' className='mt-0! flex h-full min-h-0 flex-col overflow-hidden'>
              {tab === 'script' ? <JobScriptDialogContent job={job} monacoTheme={monacoTheme} /> : null}
            </TabsContent>
          </div>
        </Tabs>
      </DialogContent>
    </Dialog>
  );
}
