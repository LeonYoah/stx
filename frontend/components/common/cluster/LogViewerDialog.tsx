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
  useMemo,
  useRef,
  useState,
  type KeyboardEvent,
  type ReactNode,
} from 'react';
import {useTranslations} from 'next-intl';
import {SlidersHorizontal, X} from 'lucide-react';
import {toast} from '@/lib/toast';
import {Button} from '@/components/arc/button/button';
import {Dialog, DialogContent} from '@/components/arc/dialog/dialog';
import {Input} from '@/components/arc/input/input';
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/arc/popover/popover';
import {Select} from '@/components/arc/select/select';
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
  allMode?: boolean;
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
  allMode: true,
  filter: true,
  date: true,
};

const TAIL_RANGE_PRESETS = [200, 1000, 2000, 5000, 10000] as const;
const HEAD_RANGE_PRESETS = [200, 1000, 5000] as const;

function parseRangeKey(rangeKey: string): {mode: string; lines: number} {
  if (rangeKey === 'all') {
    return {mode: 'all', lines: 2000};
  }
  const [modePart, linesPart] = rangeKey.split(':');
  const parsedLines = Number(linesPart);
  return {
    mode: modePart === 'head' ? 'head' : 'tail',
    lines: Number.isFinite(parsedLines) && parsedLines > 0 ? parsedLines : 200,
  };
}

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
  const hasAdvancedPopover = Boolean(caps.date || caps.filter);

  const [rangeKey, setRangeKey] = useState<string>('tail:200');
  const [serverFilter, setServerFilter] = useState<string>('');
  const [logDate, setLogDate] = useState<string>('');
  const [draftServerFilter, setDraftServerFilter] = useState<string>('');
  const [draftLogDate, setDraftLogDate] = useState<string>('');
  const [advancedOpen, setAdvancedOpen] = useState(false);

  const [logContent, setLogContent] = useState<string>('');
  const [logLoading, setLogLoading] = useState(false);
  const [downloading, setDownloading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const reqSeqRef = useRef(0);

  const {mode: logMode, lines: logLines} = useMemo(
    () => parseRangeKey(rangeKey),
    [rangeKey],
  );

  const rangeOptions = useMemo(() => {
    const options: {value: string; label: string}[] = TAIL_RANGE_PRESETS.map(
      (count) => ({
        value: `tail:${count}`,
        label: t('common.logRangeTail', {count}),
      }),
    );
    if (caps.modes) {
      for (const count of HEAD_RANGE_PRESETS) {
        options.push({
          value: `head:${count}`,
          label: t('common.logRangeHead', {count}),
        });
      }
    }
    if (caps.modes && caps.allMode) {
      options.push({
        value: 'all',
        label: t('common.logRangeAll'),
      });
    }
    return options;
  }, [caps.allMode, caps.modes, t]);

  const buildCurrentParams = useCallback(
    (): LogFetchParams => ({
      lines: logLines,
      mode: logMode,
      filter: serverFilter.trim() || undefined,
      date: logDate.trim() || undefined,
    }),
    [logDate, logLines, logMode, serverFilter],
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
      setAdvancedOpen(false);
    }
  }, [open, fetchLogs]);

  const handleAdvancedOpenChange = (nextOpen: boolean) => {
    if (nextOpen) {
      setDraftServerFilter(serverFilter);
      setDraftLogDate(logDate);
    }
    setAdvancedOpen(nextOpen);
  };

  const applyAdvancedOptions = () => {
    setServerFilter(draftServerFilter.trim());
    setLogDate(draftLogDate.trim());
    setAdvancedOpen(false);
  };

  const handleAdvancedKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === 'Enter') {
      e.preventDefault();
      applyAdvancedOptions();
    }
  };

  const activeAdvancedCount =
    (logDate.trim() ? 1 : 0) + (serverFilter.trim() ? 1 : 0);

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        title={title}
        description={description}
        className='arc-compact flex! h-[min(88vh,800px)]! w-[min(95vw,1180px)]! sm:max-w-none! flex-col! overflow-hidden!'
        bodyClassName='flex min-h-0 flex-1 flex-col gap-0 overflow-hidden p-4!'
      >
        <VirtualizedLogViewer
          content={logContent}
          loading={logLoading}
          error={error}
          onRetry={() => void fetchLogs()}
          emptyText={t('cluster.noLogs')}
          searchable
          levelFilterable
          wrapToggle
          copyable
          copyLabel={t('cluster.copyLog')}
          onDownload={onDownload ? () => handleDownload() : undefined}
          downloading={downloading}
          downloadLabel={t('cluster.downloadFullLogs')}
          downloadTestId='cluster-log-download-btn'
          onRefresh={() => void fetchLogs()}
          refreshing={logLoading}
          refreshTestId='cluster-log-refresh-btn'
          toolbarLeftExtra={
            <>
              <div className='w-[132px]'>
                <Select
                  aria-label={t('common.logRangeSelect')}
                  data-testid='log-range-select'
                  value={rangeKey}
                  onValueChange={setRangeKey}
                  options={rangeOptions}
                />
              </div>
              {hasAdvancedPopover ? (
                <Popover
                  open={advancedOpen}
                  onOpenChange={handleAdvancedOpenChange}
                >
                  <Tooltip content={t('common.logAdvancedOptions')}>
                    <PopoverTrigger asChild>
                      <Button
                        type='button'
                        variant={activeAdvancedCount > 0 ? 'primary' : 'secondary'}
                        size='md'
                        iconOnly
                        aria-label={t('common.logAdvancedOptions')}
                        data-testid='log-advanced-options-btn'
                        className='relative'
                      >
                        <SlidersHorizontal className='size-3.5' aria-hidden />
                        {activeAdvancedCount > 0 ? (
                          <span
                            className='absolute top-1.5 right-1.5 size-1.5 rounded-full bg-current'
                            aria-hidden
                          />
                        ) : null}
                      </Button>
                    </PopoverTrigger>
                  </Tooltip>
                  <PopoverContent
                    align='start'
                    className='arc-compact w-72 space-y-3 p-3.5'
                    data-testid='log-advanced-options-popover'
                  >
                    {caps.date ? (
                      <Input
                        type='text'
                        label={t('cluster.logDate')}
                        value={draftLogDate}
                        onChange={(e) => setDraftLogDate(e.target.value)}
                        onKeyDown={handleAdvancedKeyDown}
                        placeholder='2026-11-22-1'
                        className='font-mono tabular-nums'
                        data-testid='log-date-input'
                      />
                    ) : null}
                    {caps.filter ? (
                      <Input
                        type='text'
                        label={t('common.logServerFilter')}
                        description={t('common.logServerFilterHint')}
                        value={draftServerFilter}
                        onChange={(e) => setDraftServerFilter(e.target.value)}
                        onKeyDown={handleAdvancedKeyDown}
                        placeholder='grep pattern'
                        data-testid='log-server-filter-input'
                      />
                    ) : null}
                    <div className='flex items-center justify-between pt-1'>
                      <Button
                        type='button'
                        variant='ghost'
                        size='sm'
                        disabled={
                          !draftLogDate &&
                          !draftServerFilter &&
                          activeAdvancedCount === 0
                        }
                        onClick={() => {
                          setDraftLogDate('');
                          setDraftServerFilter('');
                          setLogDate('');
                          setServerFilter('');
                          setAdvancedOpen(false);
                        }}
                      >
                        {t('common.reset')}
                      </Button>
                      <Button
                        type='button'
                        variant='primary'
                        size='sm'
                        onClick={applyAdvancedOptions}
                        data-testid='log-advanced-apply-btn'
                      >
                        {t('common.logApply')}
                      </Button>
                    </div>
                  </PopoverContent>
                </Popover>
              ) : null}
            </>
          }
          footerLeft={
            activeAdvancedCount > 0 ? (
              <div className='flex flex-wrap items-center gap-1.5'>
                {logDate.trim() ? (
                  <span
                    className='inline-flex items-center gap-1 rounded-md border-[0.5px] border-border/80 bg-background/80 px-2 py-0.5 font-mono text-[11px] text-foreground tabular-nums'
                    data-testid='log-active-date-chip'
                  >
                    {t('cluster.logDate')}: {logDate.trim()}
                    <button
                      type='button'
                      aria-label={t('common.clearFilters')}
                      onClick={() => setLogDate('')}
                      className={cn(
                        'rounded p-0.5 text-muted-foreground transition-colors hover:text-foreground',
                      )}
                    >
                      <X className='size-3' aria-hidden />
                    </button>
                  </span>
                ) : null}
                {serverFilter.trim() ? (
                  <span
                    className='inline-flex items-center gap-1 rounded-md border-[0.5px] border-border/80 bg-background/80 px-2 py-0.5 font-mono text-[11px] text-foreground'
                    data-testid='log-active-server-filter-chip'
                  >
                    grep: {serverFilter.trim()}
                    <button
                      type='button'
                      aria-label={t('common.clearFilters')}
                      onClick={() => setServerFilter('')}
                      className={cn(
                        'rounded p-0.5 text-muted-foreground transition-colors hover:text-foreground',
                      )}
                    >
                      <X className='size-3' aria-hidden />
                    </button>
                  </span>
                ) : null}
              </div>
            ) : null
          }
          className='min-h-0 flex-1'
          data-testid='cluster-log-viewer'
        />
      </DialogContent>
    </Dialog>
  );
}
