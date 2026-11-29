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

import {
  useCallback,
  useEffect,
  useRef,
  useState,
  type KeyboardEvent,
  type ReactNode,
} from 'react';
import {useTranslations} from 'next-intl';
import {Download, RefreshCw} from 'lucide-react';
import {toast} from '@/lib/toast';
import {CopyButton} from '@/components/arc/copy-button/copy-button';
import {Button} from '@/components/arc/button/button';
import {Dialog, DialogContent} from '@/components/arc/dialog/dialog';
import {Input} from '@/components/arc/input/input';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {Tooltip} from '@/components/arc/tooltip/tooltip';
import {VirtualizedLogViewer} from '@/components/common/layout';
import {cn} from '@/lib/utils';

export interface LogFetchParams {
  lines: number;
  mode: string;
  filter?: string;
  date?: string;
}

export interface LogFetchResult {
  logs?: string;
  error?: string;
}

export interface LogViewerCapabilities {
  modes?: boolean;
  filter?: boolean;
  date?: boolean;
}

interface LogViewerDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: ReactNode;
  description?: ReactNode;
  fetcher: (params: LogFetchParams) => Promise<LogFetchResult>;
  onDownload?: (params: LogFetchParams) => Promise<void>;
  capabilities?: LogViewerCapabilities;
}

const ALL_CAPABILITIES: Required<LogViewerCapabilities> = {
  modes: true,
  filter: true,
  date: true,
};

const LOG_LINE_PRESETS = [200, 1000, 5000] as const;

export function LogViewerDialog({
  open,
  onOpenChange,
  title,
  description,
  fetcher,
  onDownload,
  capabilities,
}: LogViewerDialogProps) {
  const t = useTranslations();
  const caps = {...ALL_CAPABILITIES, ...capabilities};

  const [logLines, setLogLines] = useState<number>(200);
  const [logMode, setLogMode] = useState<string>('tail');
  const [logFilter, setLogFilter] = useState<string>('');
  const [logDate, setLogDate] = useState<string>('');

  const [logContent, setLogContent] = useState<string>('');
  const [logLoading, setLogLoading] = useState(false);
  const [downloading, setDownloading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const reqSeqRef = useRef(0);

  const buildCurrentParams = useCallback(
    (): LogFetchParams => ({
      lines: logLines,
      mode: logMode,
      filter: logFilter || undefined,
      date: logDate || undefined,
    }),
    [logDate, logFilter, logLines, logMode],
  );

  const fetchLogs = useCallback(async () => {
    const seq = ++reqSeqRef.current;
    setLogLoading(true);
    setError(null);
    try {
      const result = await fetcher(buildCurrentParams());
      if (seq !== reqSeqRef.current) {
        return;
      }
      if (result.error) {
        setError(result.error);
      } else {
        setLogContent(result.logs || '');
      }
    } catch (err) {
      if (seq !== reqSeqRef.current) {
        return;
      }
      setError(err instanceof Error ? err.message : t('cluster.getLogsError'));
    } finally {
      if (seq === reqSeqRef.current) {
        setLogLoading(false);
      }
    }
  }, [buildCurrentParams, fetcher, t]);

  const handleDownload = useCallback(async () => {
    if (!onDownload || downloading) {
      return;
    }
    setDownloading(true);
    try {
      await onDownload(buildCurrentParams());
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : t('cluster.downloadLogsFailed'),
      );
    } finally {
      setDownloading(false);
    }
  }, [buildCurrentParams, downloading, onDownload, t]);

  useEffect(() => {
    if (open) {
      void fetchLogs();
    } else {
      setLogContent('');
      setError(null);
    }
  }, [open, fetchLogs]);

  const handleKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === 'Enter') {
      e.preventDefault();
      void fetchLogs();
    }
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        title={title}
        description={description}
        className='arc-compact flex! h-[min(86vh,760px)]! w-[min(94vw,1040px)]! sm:max-w-none! flex-col! overflow-hidden!'
        bodyClassName='flex min-h-0 flex-1 flex-col gap-0 overflow-hidden p-0!'
      >
        <div className='flex flex-wrap items-end justify-between gap-2 border-b-[0.5px] border-border/80 px-5 py-3'>
          <div className='flex flex-wrap items-end gap-2'>
            {caps.modes ? (
              <SegmentedControl
                label={t('cluster.logMode')}
                value={logMode}
                onValueChange={setLogMode}
                options={[
                  {value: 'tail', label: t('cluster.logModeTail')},
                  {value: 'head', label: t('cluster.logModeHead')},
                  {value: 'all', label: t('cluster.logModeAll')},
                ]}
              />
            ) : null}
            <div className='flex items-end gap-1.5'>
              <div className='w-24'>
                <Input
                  type='number'
                  label={t('cluster.logLines')}
                  value={String(logLines)}
                  onChange={(e) => setLogLines(Number(e.target.value) || 100)}
                  onKeyDown={handleKeyDown}
                  min={10}
                  max={10000}
                  className='tabular-nums'
                />
              </div>
              <div
                className='inline-flex h-[34px] items-center rounded-md border-[0.5px] border-border/80 bg-muted/30 p-0.5'
                role='group'
                aria-label={t('cluster.logLines')}
              >
                {LOG_LINE_PRESETS.map((preset) => {
                  const active = logLines === preset;
                  return (
                    <button
                      key={preset}
                      type='button'
                      onClick={() => setLogLines(preset)}
                      data-testid={`log-lines-preset-${preset}`}
                      aria-pressed={active}
                      className={cn(
                        'h-full rounded px-2 text-xs font-medium tabular-nums transition-colors',
                        active
                          ? 'bg-background text-foreground shadow-xs'
                          : 'text-muted-foreground hover:text-foreground',
                      )}
                    >
                      {preset}
                    </button>
                  );
                })}
              </div>
            </div>
            {caps.filter ? (
              <div className='w-36'>
                <Input
                  type='text'
                  label={t('cluster.logFilter')}
                  value={logFilter}
                  onChange={(e) => setLogFilter(e.target.value)}
                  onKeyDown={handleKeyDown}
                  placeholder='grep pattern'
                />
              </div>
            ) : null}
            {caps.date ? (
              <div className='w-32'>
                <Input
                  type='text'
                  label={t('cluster.logDate')}
                  value={logDate}
                  onChange={(e) => setLogDate(e.target.value)}
                  onKeyDown={handleKeyDown}
                  placeholder='2026-11-22-1'
                  className='font-mono tabular-nums'
                />
              </div>
            ) : null}
          </div>
          <div className='flex shrink-0 items-center gap-1.5'>
            <CopyButton
              value={logContent}
              label={t('cluster.copyLog')}
              size='md'
              disabled={!logContent}
            />
            {onDownload ? (
              <Tooltip content={t('cluster.downloadFullLogs')}>
                <Button
                  type='button'
                  variant='secondary'
                  size='md'
                  iconOnly
                  loading={downloading}
                  disabled={downloading}
                  aria-label={t('cluster.downloadFullLogs')}
                  onClick={() => void handleDownload()}
                  data-testid='cluster-log-download-btn'
                >
                  <Download className='size-3.5' aria-hidden />
                </Button>
              </Tooltip>
            ) : null}
            <Tooltip content={t('common.refresh')}>
              <Button
                type='button'
                variant='secondary'
                size='md'
                iconOnly
                aria-label={t('common.refresh')}
                onClick={() => void fetchLogs()}
              >
                <RefreshCw
                  className={`size-3.5 ${logLoading ? 'animate-spin' : ''}`}
                  aria-hidden
                />
              </Button>
            </Tooltip>
          </div>
        </div>

        {error && logContent ? (
          <div className='flex items-center justify-between gap-2 border-b-[0.5px] border-border/80 px-5 py-2 text-xs text-destructive'>
            <span className='min-w-0 truncate' title={error}>
              {error}
            </span>
            <Button
              type='button'
              variant='ghost'
              size='sm'
              onClick={() => void fetchLogs()}
            >
              {t('monitoring.retry')}
            </Button>
          </div>
        ) : null}

        <div className='flex min-h-0 flex-1 flex-col px-5 py-3'>
          <VirtualizedLogViewer
            content={logContent}
            loading={logLoading}
            error={error}
            onRetry={() => void fetchLogs()}
            emptyText={t('cluster.noLogs')}
            className='min-h-0 flex-1'
            data-testid='cluster-log-viewer'
          />
        </div>

        <div className='flex shrink-0 items-center justify-end border-t-[0.5px] border-border/80 px-5 py-3'>
          <Button
            type='button'
            variant='secondary'
            size='sm'
            onClick={() => onOpenChange(false)}
          >
            {t('common.close')}
          </Button>
        </div>
      </DialogContent>
    </Dialog>
  );
}
