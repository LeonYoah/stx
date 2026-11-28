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

import {useCallback, useEffect, useRef, useState} from 'react';
import {useTranslations} from 'next-intl';
import {
  Cpu,
  FileText,
  HelpCircle,
  Play,
  RefreshCw,
  RotateCcw,
  SlidersHorizontal,
  Square,
} from 'lucide-react';
import {Button as ArcButton} from '@/components/arc/button/button';
import {Checkbox as ArcCheckbox} from '@/components/arc/checkbox/checkbox';
import {
  Dialog as ArcDialog,
  DialogContent as ArcDialogContent,
} from '@/components/arc/dialog/dialog';
import {Input as ArcInput} from '@/components/arc/input/input';
import {Skeleton} from '@/components/arc/skeleton/skeleton';
import {Tooltip} from '@/components/arc/tooltip/tooltip';
import {
  SoftChip,
  TableLoadingBar,
  VirtualizedLogViewer,
} from '@/components/common/layout';
import {deriveProxyContainerMemory} from '@/lib/k8s-proxy-memory';
import services from '@/lib/services';
import type {
  StxJavaProxyLogPreviewResult,
  StxJavaProxyStatus,
} from '@/lib/services/cluster/types';
import {toast} from '@/lib/toast';

function getRoleTranslationKey(role: string): string {
  if (!role || typeof role !== 'string') {
    return 'undefined';
  }
  if (role === 'master/worker') {
    return 'masterWorker';
  }
  if (role === 'master' || role === 'worker') {
    return role;
  }
  return 'undefined';
}

export type JvmPreset = '512m' | '1024m' | '2048m' | '4096m' | 'custom';

export interface StxJavaProxyPanelProps {
  clusterId: number;
  status: StxJavaProxyStatus | null;
  loading: boolean;
  isKubernetes?: boolean;
  insideOverlay?: boolean;
  onRefresh: () => Promise<StxJavaProxyStatus | null>;
  onStatusChange: (status: StxJavaProxyStatus | null) => void;
  variant?: 'card' | 'section';
  title?: string;
  showHeaderRefresh?: boolean;
}

export function StxJavaProxyPanel({
  clusterId,
  status,
  loading,
  isKubernetes = false,
  insideOverlay = false,
  onRefresh,
  onStatusChange,
  variant = 'card',
  title,
  showHeaderRefresh = false,
}: StxJavaProxyPanelProps) {
  const t = useTranslations();

  const [operating, setOperating] = useState<'start' | 'stop' | 'restart' | null>(
    null,
  );
  const [logLoading, setLogLoading] = useState(false);
  const [logOpen, setLogOpen] = useState(false);
  const [logError, setLogError] = useState<string | null>(null);
  const [logResult, setLogResult] =
    useState<StxJavaProxyLogPreviewResult | null>(null);
  const [configOpen, setConfigOpen] = useState(false);
  const [jvmPreset, setJvmPreset] = useState<JvmPreset>('512m');
  const [jvmOptsInput, setJvmOptsInput] = useState('');
  const [restartOnSave, setRestartOnSave] = useState(true);
  const [saving, setSaving] = useState(false);

  const pollTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const logReqSeqRef = useRef(0);
  const clearPollTimer = useCallback(() => {
    if (pollTimerRef.current !== null) {
      clearTimeout(pollTimerRef.current);
      pollTimerRef.current = null;
    }
  }, []);
  useEffect(() => clearPollTimer, [clearPollTimer]);

  const handleOperation = useCallback(
    async (operation: 'start' | 'stop' | 'restart') => {
      setOperating(operation);
      try {
        const result =
          operation === 'start'
            ? await services.cluster.startStxJavaProxySafe(clusterId)
            : operation === 'stop'
              ? await services.cluster.stopStxJavaProxySafe(clusterId)
              : await services.cluster.restartStxJavaProxySafe(clusterId);
        if (!result.success || !result.data) {
          toast.error(
            result.error || t(`cluster.stxJavaProxy.${operation}Error`),
          );
          return;
        }
        onStatusChange(result.data);
        toast.success(
          result.data.message || t(`cluster.stxJavaProxy.${operation}Success`),
        );
      } finally {
        setOperating(null);
      }
    },
    [clusterId, onStatusChange, t],
  );

  const handlePreviewLog = useCallback(async () => {
    const seq = ++logReqSeqRef.current;
    setLogOpen(true);
    setLogError(null);
    setLogLoading(true);
    try {
      const result = await services.cluster.previewStxJavaProxyServiceLogSafe(
        clusterId,
        {lines: 300},
      );
      if (seq !== logReqSeqRef.current) {
        return;
      }
      if (!result.success || !result.data) {
        const message =
          result.error || t('cluster.stxJavaProxy.viewRuntimeLogError');
        setLogError(message);
        if (logResult) {
          toast.error(message);
        }
        return;
      }
      setLogResult(result.data);
    } finally {
      if (seq === logReqSeqRef.current) {
        setLogLoading(false);
      }
    }
  }, [clusterId, logResult, t]);

  const handleOpenConfig = useCallback(() => {
    const currentOpts = (status?.jvm_opts || '').trim();
    setJvmOptsInput(currentOpts);
    setRestartOnSave(true);
    if (!currentOpts || currentOpts.includes('-Xmx512m')) {
      setJvmPreset('512m');
    } else if (
      currentOpts.includes('-Xmx1024m') ||
      currentOpts.includes('-Xmx1g') ||
      currentOpts.includes('-Xmx1G')
    ) {
      setJvmPreset('1024m');
    } else if (
      currentOpts.includes('-Xmx2048m') ||
      currentOpts.includes('-Xmx2g') ||
      currentOpts.includes('-Xmx2G')
    ) {
      setJvmPreset('2048m');
    } else if (
      currentOpts.includes('-Xmx4096m') ||
      currentOpts.includes('-Xmx4g') ||
      currentOpts.includes('-Xmx4G')
    ) {
      setJvmPreset('4096m');
    } else {
      setJvmPreset('custom');
    }
    setConfigOpen(true);
  }, [status?.jvm_opts]);

  const handleSelectPreset = useCallback((preset: JvmPreset) => {
    setJvmPreset(preset);
    switch (preset) {
      case '512m':
        setJvmOptsInput('-Xms64m -Xmx512m');
        break;
      case '1024m':
        setJvmOptsInput('-Xms128m -Xmx1024m');
        break;
      case '2048m':
        setJvmOptsInput('-Xms256m -Xmx2048m');
        break;
      case '4096m':
        setJvmOptsInput('-Xms512m -Xmx4096m');
        break;
      case 'custom':
        break;
    }
  }, []);

  const handleSaveConfig = useCallback(async () => {
    setSaving(true);
    try {
      const result = await services.cluster.updateStxJavaProxyConfigSafe(
        clusterId,
        {
          jvm_opts: jvmOptsInput.trim(),
          restart: restartOnSave,
        },
      );
      if (!result.success || !result.data) {
        toast.error(result.error || t('cluster.stxJavaProxy.configFailed'));
        return;
      }
      onStatusChange(result.data);
      toast.success(
        result.data.message || t('cluster.stxJavaProxy.configSuccess'),
      );
      setConfigOpen(false);
      void onRefresh();
      if (restartOnSave) {
        clearPollTimer();
        let attempt = 0;
        const chain = async () => {
          attempt += 1;
          const next = await onRefresh();
          const healthy = Boolean(
            next &&
            typeof next === 'object' &&
            ((next as {healthy?: boolean}).healthy ||
              (next as {status?: string}).status === 'running'),
          );
          if (!healthy && attempt < 12) {
            pollTimerRef.current = setTimeout(() => {
              void chain();
            }, 5000);
          } else {
            pollTimerRef.current = null;
          }
        };
        pollTimerRef.current = setTimeout(() => {
          void chain();
        }, 5000);
      }
    } finally {
      setSaving(false);
    }
  }, [
    clearPollTimer,
    clusterId,
    jvmOptsInput,
    onRefresh,
    onStatusChange,
    restartOnSave,
    t,
  ]);

  const statusTone = status?.healthy
    ? 'emerald'
    : status?.running
      ? 'amber'
      : 'muted';
  const statusLabel = status?.healthy
    ? t('cluster.stxJavaProxy.healthy')
    : status?.running
      ? t('cluster.stxJavaProxy.unhealthy')
      : t('cluster.stxJavaProxy.stopped');

  const innerContent = (
    <>
      <div className='flex flex-wrap items-center justify-between gap-3 pb-4'>
        <div className='flex items-center gap-1.5'>
          <h3 className='text-sm font-semibold text-foreground'>
            {title || t('cluster.stxJavaProxy.title')}
          </h3>
          <Tooltip content={t('cluster.stxJavaProxy.description')} side='top'>
            <button
              type='button'
              className='text-muted-foreground/70 hover:text-foreground'
              aria-label={t('cluster.stxJavaProxy.description')}
            >
              <HelpCircle className='size-3.5' />
            </button>
          </Tooltip>
        </div>
        <div className='flex items-center gap-2'>
          <SoftChip tone={statusTone}>{statusLabel}</SoftChip>
          {showHeaderRefresh ? (
            <ArcButton
              type='button'
              variant='secondary'
              size='sm'
              iconOnly
              onClick={() => void onRefresh()}
              disabled={loading}
              aria-label={t('common.refresh')}
              title={t('common.refresh')}
              data-testid='stx-java-proxy-refresh'
            >
              <RefreshCw
                className={`size-3.5 ${loading ? 'animate-spin' : ''}`}
                aria-hidden
              />
            </ArcButton>
          ) : null}
        </div>
      </div>

      {loading && !status ? (
        <div className='space-y-3 border-t-[0.5px] border-border/80 pt-4'>
          <Skeleton className='h-20 w-full' />
          <Skeleton className='h-9 w-64' />
        </div>
      ) : (
        <>
          <dl className='grid grid-cols-2 gap-x-6 gap-y-4 border-t-[0.5px] border-border/80 py-5 text-xs xl:grid-cols-4'>
            <div className='min-w-0 space-y-1'>
              <dt className='text-muted-foreground'>
                {t('cluster.stxJavaProxy.deploymentNode')}
              </dt>
              <dd className='truncate font-medium text-foreground'>
                {status?.host_name || '-'}
                {status?.role
                  ? ` (${t(`cluster.roles.${getRoleTranslationKey(status.role)}`)})`
                  : ''}
              </dd>
            </div>
            <div className='min-w-0 space-y-1'>
              <dt className='text-muted-foreground'>
                {t('cluster.stxJavaProxy.endpoint')}
              </dt>
              <dd
                className='truncate font-mono font-medium tabular-nums'
                title={status?.endpoint || '-'}
              >
                {status?.endpoint || '-'}
              </dd>
            </div>
            <div className='min-w-0 space-y-1'>
              <dt className='text-muted-foreground'>
                {t('cluster.stxJavaProxy.pid')}
              </dt>
              <dd className='font-mono font-medium tabular-nums'>
                {status?.pid ?? '-'}
              </dd>
            </div>
            <div className='min-w-0 space-y-1'>
              <dt className='text-muted-foreground'>
                {t('cluster.stxJavaProxy.logPath')}
              </dt>
              <dd
                className='truncate font-mono font-medium'
                title={status?.log_path || '-'}
              >
                {status?.log_path?.trim() ? status.log_path : '-'}
              </dd>
            </div>
            <div className='min-w-0 space-y-1'>
              <dt className='text-muted-foreground'>
                {t('cluster.stxJavaProxy.jvmMemoryMax')}
              </dt>
              <dd className='font-mono font-medium tabular-nums'>
                {status?.jvm_memory?.maxMemoryMb
                  ? `${status.jvm_memory.maxMemoryMb} MB`
                  : '512 MB'}
              </dd>
            </div>
            <div className='min-w-0 space-y-1'>
              <dt className='text-muted-foreground'>
                {t('cluster.stxJavaProxy.jvmMemoryUsage')}
              </dt>
              <dd className='font-mono font-medium tabular-nums'>
                {status?.jvm_memory?.usedMemoryBytes != null
                  ? `${Math.round(status.jvm_memory.usedMemoryBytes / (1024 * 1024))} MB / ${Math.round((status.jvm_memory.totalMemoryBytes || 0) / (1024 * 1024))} MB`
                  : '-'}
              </dd>
            </div>
            <div className='col-span-2 min-w-0 space-y-1'>
              <dt className='text-muted-foreground'>
                {t('cluster.stxJavaProxy.jvmOpts')}
              </dt>
              <dd
                className='truncate font-mono font-medium'
                title={
                  status?.jvm_opts || t('cluster.stxJavaProxy.jvmOptsDefault')
                }
              >
                {status?.jvm_opts?.trim()
                  ? status.jvm_opts
                  : t('cluster.stxJavaProxy.jvmOptsDefault')}
              </dd>
            </div>
          </dl>

          <div
            className='border-t-[0.5px] border-border/80 py-4 text-xs text-muted-foreground'
            data-testid='stx-java-proxy-status-message'
          >
            {!status
              ? t('cluster.stxJavaProxy.noStatus')
              : status.message?.trim()
                ? status.message
                : status.healthy
                  ? t('cluster.stxJavaProxy.healthyReadyHint')
                  : status.running
                    ? t('cluster.stxJavaProxy.unhealthy')
                    : t('cluster.stxJavaProxy.stopped')}
          </div>

          <div className='flex flex-wrap gap-2 border-t-[0.5px] border-border/80 pt-4'>
            <ArcButton
              type='button'
              variant='secondary'
              size='sm'
              onClick={handleOpenConfig}
              disabled={loading || operating !== null}
              data-testid='stx-java-proxy-config-btn'
            >
              <SlidersHorizontal className='size-3.5' aria-hidden />
              {t('cluster.stxJavaProxy.configureMemory')}
            </ArcButton>
            <ArcButton
              type='button'
              variant='secondary'
              size='sm'
              onClick={() => void handlePreviewLog()}
              disabled={loading}
              data-testid='stx-java-proxy-view-log'
            >
              <FileText className='size-3.5' aria-hidden />
              {t('cluster.stxJavaProxy.viewRuntimeLog')}
            </ArcButton>
            <ArcButton
              type='button'
              variant='secondary'
              size='sm'
              onClick={() => void handleOperation('start')}
              disabled={operating !== null}
              loading={operating === 'start'}
              data-testid='stx-java-proxy-start'
            >
              <Play className='size-3.5' aria-hidden />
              {t('cluster.stxJavaProxy.start')}
            </ArcButton>
            <ArcButton
              type='button'
              variant='secondary'
              size='sm'
              onClick={() => void handleOperation('restart')}
              disabled={operating !== null}
              loading={operating === 'restart'}
              data-testid='stx-java-proxy-restart'
            >
              <RotateCcw className='size-3.5' aria-hidden />
              {t('cluster.stxJavaProxy.restart')}
            </ArcButton>
            <ArcButton
              type='button'
              variant='secondary'
              size='sm'
              onClick={() => void handleOperation('stop')}
              disabled={operating !== null}
              loading={operating === 'stop'}
              data-testid='stx-java-proxy-stop'
            >
              <Square className='size-3.5' aria-hidden />
              {t('cluster.stxJavaProxy.stop')}
            </ArcButton>
          </div>
        </>
      )}
    </>
  );

  return (
    <>
      {variant === 'card' ? (
        <div
          className='overflow-hidden rounded-(--radius-panel) border border-(--border) bg-card'
          data-testid='stx-java-proxy-card'
        >
          <TableLoadingBar loading={loading} />
          <div className='px-6 py-5'>{innerContent}</div>
        </div>
      ) : (
        <section
          className='space-y-2'
          data-testid='stx-java-proxy-card'
        >
          {innerContent}
        </section>
      )}

      <ArcDialog open={logOpen} onOpenChange={setLogOpen}>
        <ArcDialogContent
          blurOverlay={false}
          className='arc-compact w-[min(96vw,1480px)]! h-[86vh]!'
          bodyClassName='flex min-h-0 flex-1 flex-col overflow-hidden p-4!'
          title={t('cluster.stxJavaProxy.viewRuntimeLog')}
          description={
            <span
              className='block truncate font-mono text-xs'
              title={logResult?.log_path || status?.log_path || '-'}
            >
              {logResult?.log_path || status?.log_path || '-'}
            </span>
          }
          data-testid='stx-java-proxy-log-dialog'
        >
          <VirtualizedLogViewer
            content={logResult?.logs ?? ''}
            loading={logLoading}
            error={logError}
            onRetry={() => void handlePreviewLog()}
            emptyText={t('common.noContent')}
            searchable
            searchPlaceholder={t('cluster.stxJavaProxy.logSearchPlaceholder')}
            clearSearchLabel={t('workbenchStudio.clearSearch')}
            noSearchMatchText={t('cluster.stxJavaProxy.logSearchEmpty')}
            wrapToggle
            wrapLabel={t('cluster.stxJavaProxy.logWrap')}
            copyable
            copyLabel={t('common.copyFullText')}
            headerExtra={
              <ArcButton
                type='button'
                size='sm'
                variant='secondary'
                onClick={() => void handlePreviewLog()}
                disabled={logLoading}
                data-testid='stx-java-proxy-log-refresh'
              >
                <RefreshCw
                  className={`size-3.5 ${logLoading ? 'animate-spin' : ''}`}
                  aria-hidden
                />
                {t('common.refresh')}
              </ArcButton>
            }
          />
        </ArcDialogContent>
      </ArcDialog>

      <ArcDialog open={configOpen} onOpenChange={setConfigOpen}>
        <ArcDialogContent
          blurOverlay={!insideOverlay}
          className='arc-compact w-[min(92vw,580px)]!'
          title={
            <span className='flex items-center gap-2'>
              <Cpu className='size-4 text-primary' aria-hidden />
              {t('cluster.stxJavaProxy.configDialogTitle')}
            </span>
          }
        >
          <div className='space-y-5 text-sm'>
            <div className='space-y-2'>
              <div className='text-xs font-medium text-foreground'>
                {t('cluster.stxJavaProxy.presetLabel')}
              </div>
              <div className='grid grid-cols-2 gap-2 sm:grid-cols-3'>
                {[
                  {id: '512m', label: t('cluster.stxJavaProxy.preset512m')},
                  {id: '1024m', label: t('cluster.stxJavaProxy.preset1g')},
                  {id: '2048m', label: t('cluster.stxJavaProxy.preset2g')},
                  {id: '4096m', label: t('cluster.stxJavaProxy.preset4g')},
                  {id: 'custom', label: t('cluster.stxJavaProxy.presetCustom')},
                ].map((preset) => (
                  <ArcButton
                    key={preset.id}
                    type='button'
                    variant={jvmPreset === preset.id ? 'primary' : 'secondary'}
                    size='sm'
                    onClick={() => handleSelectPreset(preset.id as JvmPreset)}
                  >
                    {preset.label}
                  </ArcButton>
                ))}
              </div>
            </div>

            <div className='border-t-[0.5px] border-border/80 pt-4'>
              <ArcInput
                id='stx-java-proxy-jvm-opts'
                label={t('cluster.stxJavaProxy.jvmOptsField')}
                description={t('cluster.stxJavaProxy.jvmOptsHelp')}
                value={jvmOptsInput}
                onChange={(e) => {
                  setJvmOptsInput(e.target.value);
                  setJvmPreset('custom');
                }}
                placeholder={t('cluster.stxJavaProxy.jvmOptsPlaceholder')}
                className='font-mono text-xs'
                data-testid='stx-java-proxy-jvm-opts-input'
              />
            </div>

            {isKubernetes ? (
              <p
                className='text-xs text-muted-foreground'
                data-testid='k8s-proxy-memory-hint'
              >
                {t('cluster.stxJavaProxy.k8sMemorySyncHint', {
                  memory:
                    deriveProxyContainerMemory(jvmOptsInput).limitDisplay,
                })}
              </p>
            ) : null}

            <div className='border-t-[0.5px] border-border/80 pt-4'>
              <ArcCheckbox
                id='stx-java-proxy-restart-save'
                label={t('cluster.stxJavaProxy.restartImmediately')}
                checked={restartOnSave}
                onCheckedChange={(checked) =>
                  setRestartOnSave(checked === true)
                }
              />
            </div>

            <div className='flex items-center justify-end gap-2 border-t-[0.5px] border-border/80 pt-4'>
              <ArcButton
                type='button'
                variant='secondary'
                size='sm'
                onClick={() => setConfigOpen(false)}
                disabled={saving}
              >
                {t('common.cancel')}
              </ArcButton>
              <ArcButton
                type='button'
                size='sm'
                onClick={() => void handleSaveConfig()}
                loading={saving}
                data-testid='stx-java-proxy-save-config-btn'
              >
                {saving
                  ? t('cluster.stxJavaProxy.saving')
                  : t('cluster.stxJavaProxy.saveAndApply')}
              </ArcButton>
            </div>
          </div>
        </ArcDialogContent>
      </ArcDialog>
    </>
  );
}
