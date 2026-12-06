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
import {CircleAlert, WrapText} from 'lucide-react';
import {
  AnimatedDownloadIcon as Download,
  AnimatedRefreshCwIcon as RefreshCw,
} from '@/components/icons/animated';
import {Button as ArcButton} from '@/components/arc/button/button';
import {CopyButton} from '@/components/arc/copy-button/copy-button';
import {SearchField} from '@/components/arc/search-field/search-field';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {Skeleton} from '@/components/arc/skeleton/skeleton';
import {Tooltip} from '@/components/arc/tooltip/tooltip';
import {TableLoadingBar} from '@/components/common/layout/TableLoadingBar';
import {
  filterLogLines,
  getLogLineClass,
  splitLogLines,
  type LogLevelFilter,
} from '@/lib/log-utils';
import {cn} from '@/lib/utils';

export interface VirtualizedLogViewerProps {
  lines?: string[];
  content?: string | null;
  height?: number;
  emptyText: string;
  emptyNode?: ReactNode;
  loading?: boolean;
  error?: string | null;
  onRetry?: () => void;
  searchable?: boolean;
  searchQuery?: string;
  onSearchChange?: (query: string) => void;
  onSearchSubmit?: (query: string) => void;
  clientFilterKeyword?: boolean;
  searchPlaceholder?: string;
  searchTestId?: string;
  clearSearchLabel?: string;
  noSearchMatchText?: string;
  levelFilterable?: boolean;
  level?: LogLevelFilter;
  onLevelChange?: (level: LogLevelFilter) => void;
  clientFilterLevel?: boolean;
  wrapToggle?: boolean;
  defaultWrap?: boolean;
  wrapLabel?: string;
  copyable?: boolean;
  copyText?: string;
  copyLabel?: string;
  onDownload?: () => Promise<void> | void;
  downloading?: boolean;
  downloadLabel?: string;
  downloadTestId?: string;
  onRefresh?: () => void;
  refreshing?: boolean;
  refreshLabel?: string;
  refreshTestId?: string;
  toolbarLeftExtra?: ReactNode;
  headerExtra?: ReactNode;
  footerLeft?: ReactNode;
  footerRight?: ReactNode;
  showFooter?: boolean;
  className?: string;
  viewerClassName?: string;
  'data-testid'?: string;
}

const ROW_HEIGHT = 20;
const OVERSCAN = 24;
const WRAPPED_PADDING_Y = 24;
const ESTIMATED_CHAR_PX = 7.2;
const SKELETON_WIDTH_CLASSES = [
  'w-11/12',
  'w-4/5',
  'w-3/4',
  'w-5/6',
  'w-2/3',
  'w-3/5',
] as const;

function findFirstVisibleWrappedIndex(
  offsets: number[],
  targetScrollTop: number,
): number {
  let low = 0;
  let high = Math.max(0, offsets.length - 2);
  while (low < high) {
    const mid = Math.floor((low + high + 1) / 2);
    if (offsets[mid] <= targetScrollTop) {
      low = mid;
    } else {
      high = mid - 1;
    }
  }
  return low;
}

export function VirtualizedLogViewer({
  lines: linesProp,
  content,
  height,
  emptyText,
  emptyNode,
  loading = false,
  error = null,
  onRetry,
  searchable = false,
  searchQuery: controlledSearchQuery,
  onSearchChange,
  onSearchSubmit,
  clientFilterKeyword,
  searchPlaceholder,
  searchTestId,
  clearSearchLabel,
  noSearchMatchText,
  levelFilterable = false,
  level: controlledLevel,
  onLevelChange,
  clientFilterLevel,
  wrapToggle = false,
  defaultWrap = false,
  wrapLabel,
  copyable = false,
  copyText,
  copyLabel,
  onDownload,
  downloading = false,
  downloadLabel,
  downloadTestId,
  onRefresh,
  refreshing = false,
  refreshLabel,
  refreshTestId,
  toolbarLeftExtra,
  headerExtra,
  footerLeft,
  footerRight,
  showFooter,
  className,
  viewerClassName,
  'data-testid': testId,
}: VirtualizedLogViewerProps) {
  const tCommon = useTranslations('common');
  const [scrollTop, setScrollTop] = useState(0);
  const [internalSearchQuery, setInternalSearchQuery] = useState('');
  const [internalLevel, setInternalLevel] = useState<LogLevelFilter>('all');
  const [wrap, setWrap] = useState(defaultWrap);
  const containerRef = useRef<HTMLDivElement | null>(null);
  const [viewportSize, setViewportSize] = useState({width: 900, height: 600});

  const activeSearchQuery =
    controlledSearchQuery !== undefined
      ? controlledSearchQuery
      : internalSearchQuery;
  const activeLevel =
    controlledLevel !== undefined ? controlledLevel : internalLevel;

  const shouldClientFilterKeyword =
    clientFilterKeyword ?? (searchable && onSearchChange === undefined);
  const shouldClientFilterLevel =
    clientFilterLevel ?? (levelFilterable && onLevelChange === undefined);

  const allLines = useMemo(() => {
    if (linesProp !== undefined) {
      return linesProp;
    }
    return splitLogLines(content ?? '');
  }, [linesProp, content]);

  const filteredLines = useMemo(() => {
    const levelToApply: LogLevelFilter = shouldClientFilterLevel
      ? activeLevel
      : 'all';
    const keywordToApply = shouldClientFilterKeyword ? activeSearchQuery : '';
    if (levelToApply === 'all' && !keywordToApply.trim()) {
      return allLines;
    }
    return filterLogLines(allLines, {
      level: levelToApply,
      keyword: keywordToApply,
    });
  }, [
    activeLevel,
    activeSearchQuery,
    allLines,
    shouldClientFilterKeyword,
    shouldClientFilterLevel,
  ]);

  const hasActiveClientFilter = Boolean(
    (shouldClientFilterKeyword && activeSearchQuery.trim()) ||
      (shouldClientFilterLevel && activeLevel !== 'all'),
  );

  const hasAnyActiveFilter = Boolean(
    (searchable && activeSearchQuery.trim()) ||
      (levelFilterable && activeLevel !== 'all'),
  );

  const rawTextForCopy = useMemo(() => {
    if (copyText !== undefined) {
      return copyText;
    }
    if (hasActiveClientFilter) {
      return filteredLines.join('\n');
    }
    if (typeof content === 'string' && content.length > 0) {
      return content;
    }
    return allLines.join('\n');
  }, [allLines, content, copyText, filteredLines, hasActiveClientFilter]);

  const hasLines = filteredLines.length > 0;

  useEffect(() => {
    const element = containerRef.current;
    if (!element || typeof ResizeObserver === 'undefined') {
      return;
    }
    const updateSize = () => {
      const nextWidth = Math.max(240, element.clientWidth || 900);
      const nextHeight = Math.max(120, element.clientHeight || 600);
      setViewportSize((prev) =>
        prev.width === nextWidth && prev.height === nextHeight
          ? prev
          : {width: nextWidth, height: nextHeight},
      );
    };
    updateSize();
    const observer = new ResizeObserver(([entry]) => {
      const nextWidth = Math.max(
        240,
        Math.round(entry.contentRect.width) || 900,
      );
      const nextHeight = Math.max(
        120,
        Math.round(entry.contentRect.height) || 600,
      );
      setViewportSize((prev) =>
        prev.width === nextWidth && prev.height === nextHeight
          ? prev
          : {width: nextWidth, height: nextHeight},
      );
    });
    observer.observe(element);
    return () => observer.disconnect();
  }, [height, hasLines, wrap]);

  const resetScroll = useCallback(() => {
    setScrollTop(0);
    if (containerRef.current) {
      containerRef.current.scrollTop = 0;
    }
  }, []);

  const handleSearchChange = useCallback(
    (next: string) => {
      if (controlledSearchQuery === undefined) {
        setInternalSearchQuery(next);
      }
      onSearchChange?.(next);
      resetScroll();
    },
    [controlledSearchQuery, onSearchChange, resetScroll],
  );

  const handleSearchKeyDown = useCallback(
    (event: KeyboardEvent<HTMLInputElement>) => {
      if (event.key === 'Enter' && onSearchSubmit) {
        event.preventDefault();
        onSearchSubmit(activeSearchQuery);
      }
    },
    [activeSearchQuery, onSearchSubmit],
  );

  const handleLevelChange = useCallback(
    (next: LogLevelFilter) => {
      if (controlledLevel === undefined) {
        setInternalLevel(next);
      }
      onLevelChange?.(next);
      resetScroll();
    },
    [controlledLevel, onLevelChange, resetScroll],
  );

  const handleClearFilters = useCallback(() => {
    if (searchable && activeSearchQuery) {
      handleSearchChange('');
    }
    if (levelFilterable && activeLevel !== 'all') {
      handleLevelChange('all');
    }
  }, [
    activeLevel,
    activeSearchQuery,
    handleLevelChange,
    handleSearchChange,
    levelFilterable,
    searchable,
  ]);

  const handleToggleWrap = useCallback(() => {
    setWrap((prev) => !prev);
    resetScroll();
  }, [resetScroll]);

  const viewportHeight = height ?? viewportSize.height;

  const wrappedMetrics = useMemo(() => {
    if (!wrap) {
      return null;
    }
    const charsPerLine = Math.max(
      40,
      Math.floor((viewportSize.width - 32) / ESTIMATED_CHAR_PX),
    );
    const offsets = new Array<number>(filteredLines.length + 1);
    offsets[0] = 0;
    for (let i = 0; i < filteredLines.length; i += 1) {
      const len = Math.max(1, filteredLines[i].length);
      const rows = Math.max(1, Math.ceil(len / charsPerLine));
      offsets[i + 1] = offsets[i] + rows * ROW_HEIGHT;
    }
    return offsets;
  }, [filteredLines, viewportSize.width, wrap]);

  let startIndex = 0;
  let endIndex = filteredLines.length;
  let topPadding = 0;
  let bottomPadding = 0;

  if (filteredLines.length > 0) {
    if (wrap && wrappedMetrics) {
      const totalHeight = wrappedMetrics[filteredLines.length];
      const firstVisible = findFirstVisibleWrappedIndex(
        wrappedMetrics,
        scrollTop,
      );
      startIndex = Math.max(0, firstVisible - OVERSCAN);
      const bottomTarget = scrollTop + viewportHeight;
      let lastVisible = firstVisible;
      while (
        lastVisible < filteredLines.length &&
        wrappedMetrics[lastVisible] < bottomTarget
      ) {
        lastVisible += 1;
      }
      endIndex = Math.min(filteredLines.length, lastVisible + OVERSCAN);
      topPadding = wrappedMetrics[startIndex];
      bottomPadding = Math.max(0, totalHeight - wrappedMetrics[endIndex]);
    } else {
      startIndex = Math.max(Math.floor(scrollTop / ROW_HEIGHT) - OVERSCAN, 0);
      const visibleCount = Math.ceil(viewportHeight / ROW_HEIGHT) + OVERSCAN * 2;
      endIndex = Math.min(startIndex + visibleCount, filteredLines.length);
      topPadding = startIndex * ROW_HEIGHT;
      bottomPadding = (filteredLines.length - endIndex) * ROW_HEIGHT;
    }
  }

  const visibleLines = filteredLines.slice(startIndex, endIndex);
  const showToolbar = Boolean(
    searchable ||
      levelFilterable ||
      toolbarLeftExtra ||
      wrapToggle ||
      copyable ||
      onDownload ||
      onRefresh ||
      headerExtra,
  );
  const shouldShowFooter = showFooter ?? Boolean(showToolbar || footerLeft || footerRight);
  const resolvedWrapTooltip = wrap
    ? tCommon('logUnwrap')
    : wrapLabel || tCommon('logWrap');
  const resolvedCopyTooltip = copyLabel || tCommon('copy');
  const resolvedDownloadTooltip = downloadLabel || tCommon('logDownload');
  const resolvedRefreshTooltip = refreshLabel || tCommon('refresh');

  const renderBody = () => {
    if (loading && allLines.length === 0) {
      return (
        <div
          className='flex h-full min-h-0 flex-col justify-start gap-2.5 overflow-hidden p-4'
          data-testid='virtualized-log-skeleton'
          aria-busy='true'
        >
          {Array.from({length: 12}).map((_, index) => (
            <Skeleton
              key={index}
              className={cn(
                'h-3.5',
                SKELETON_WIDTH_CLASSES[index % SKELETON_WIDTH_CLASSES.length],
              )}
            />
          ))}
        </div>
      );
    }

    if (error && allLines.length === 0) {
      return (
        <div
          className='flex h-full min-h-0 flex-col items-center justify-center gap-3 bg-destructive/5 p-6 text-center'
          role='alert'
          data-testid='virtualized-log-error'
        >
          <div className='flex items-center gap-2 text-sm font-medium text-destructive'>
            <CircleAlert className='size-4 shrink-0' aria-hidden />
            <span>{error}</span>
          </div>
          {onRetry ? (
            <ArcButton
              type='button'
              size='sm'
              variant='secondary'
              onClick={onRetry}
            >
              {tCommon('retry')}
            </ArcButton>
          ) : null}
        </div>
      );
    }

    if (allLines.length === 0) {
      if (emptyNode) {
        return <div className='flex h-full min-h-0 flex-col p-4'>{emptyNode}</div>;
      }
      return (
        <div className='flex h-full min-h-0 items-center justify-center p-6 text-sm text-muted-foreground'>
          {emptyText}
        </div>
      );
    }

    if (filteredLines.length === 0) {
      return (
        <div
          className='flex h-full min-h-0 flex-col items-center justify-center gap-3 p-6 text-center text-sm text-muted-foreground'
          role='status'
          aria-live='polite'
          data-testid='virtualized-log-no-matches'
        >
          <span>{noSearchMatchText || tCommon('logNoMatches')}</span>
          {hasAnyActiveFilter ? (
            <ArcButton
              type='button'
              size='sm'
              variant='secondary'
              onClick={handleClearFilters}
            >
              {tCommon('clearFilters')}
            </ArcButton>
          ) : null}
        </div>
      );
    }

    return (
      <div
        ref={containerRef}
        data-testid='virtualized-log-scroll'
        className={cn(
          'overflow-auto p-0 font-mono text-xs',
          height === undefined && 'min-h-0 flex-1',
          viewerClassName,
        )}
        style={height !== undefined ? {height} : undefined}
        onScroll={(event) => setScrollTop(event.currentTarget.scrollTop)}
      >
        {wrap ? (
          <div
            className='px-4 py-3'
            style={{
              minHeight:
                (wrappedMetrics?.[filteredLines.length] ?? 0) + WRAPPED_PADDING_Y,
            }}
          >
            {topPadding > 0 ? (
              <div style={{height: topPadding}} aria-hidden />
            ) : null}
            {visibleLines.map((line, index) => (
              <div
                key={`${startIndex + index}-${line.slice(0, 24)}`}
                className={cn(
                  'min-h-5 leading-5 whitespace-pre-wrap break-all',
                  getLogLineClass(line),
                )}
              >
                {line || ' '}
              </div>
            ))}
            {bottomPadding > 0 ? (
              <div style={{height: bottomPadding}} aria-hidden />
            ) : null}
          </div>
        ) : (
          <div
            style={{
              height: filteredLines.length * ROW_HEIGHT + WRAPPED_PADDING_Y,
              position: 'relative',
            }}
          >
            <div
              style={{
                position: 'absolute',
                top: startIndex * ROW_HEIGHT,
                left: 0,
                right: 0,
              }}
              className='min-w-max px-4 py-3'
            >
              {visibleLines.map((line, index) => (
                <div
                  key={`${startIndex + index}-${line.slice(0, 24)}`}
                  className={cn('h-5 leading-5 whitespace-pre', getLogLineClass(line))}
                >
                  {line || ' '}
                </div>
              ))}
            </div>
          </div>
        )}
      </div>
    );
  };

  if (!showToolbar && !shouldShowFooter) {
    return (
      <div
        className={cn(
          'relative flex h-full min-h-0 flex-col overflow-hidden rounded-lg border-[0.5px] border-border/80 bg-background/80',
          className,
        )}
        data-testid={testId}
      >
        <TableLoadingBar loading={loading && allLines.length > 0} />
        {renderBody()}
      </div>
    );
  }

  return (
    <div
      className={cn('flex h-full min-h-0 flex-col gap-2.5', className)}
      data-testid={testId}
    >
      {showToolbar ? (
        <div className='flex flex-wrap items-start justify-between gap-2'>
          <div className='flex min-w-0 flex-1 flex-wrap items-center gap-2'>
            {searchable ? (
              <div className='w-full max-w-[200px] xl:max-w-[240px] [&_label]:sr-only'>
                <SearchField
                  label={searchPlaceholder || tCommon('logSearchPlaceholder')}
                  placeholder={searchPlaceholder || tCommon('logSearchPlaceholder')}
                  clearLabel={clearSearchLabel || tCommon('clearFilters')}
                  value={activeSearchQuery}
                  onValueChange={handleSearchChange}
                  onKeyDown={handleSearchKeyDown}
                  data-testid={searchTestId || 'virtualized-log-search'}
                />
              </div>
            ) : null}
            {levelFilterable ? (
              <SegmentedControl
                label={tCommon('logLevel')}
                value={activeLevel}
                onValueChange={(value) => handleLevelChange(value as LogLevelFilter)}
                options={[
                  {value: 'all', label: tCommon('logLevelAll')},
                  {value: 'warn', label: 'WARN'},
                  {value: 'error', label: 'ERROR'},
                ]}
              />
            ) : null}
            {toolbarLeftExtra}
          </div>
          <div className='flex shrink-0 items-center gap-1.5 pt-0.5'>
            {wrapToggle ? (
              <Tooltip content={resolvedWrapTooltip}>
                <ArcButton
                  type='button'
                  size='md'
                  iconOnly
                  variant={wrap ? 'primary' : 'secondary'}
                  aria-pressed={wrap}
                  aria-label={resolvedWrapTooltip}
                  onClick={handleToggleWrap}
                  data-testid='virtualized-log-wrap-toggle'
                >
                  <WrapText className='size-3.5' aria-hidden />
                </ArcButton>
              </Tooltip>
            ) : null}
            {copyable ? (
              <Tooltip content={resolvedCopyTooltip}>
                <CopyButton
                  value={rawTextForCopy}
                  label={resolvedCopyTooltip}
                  size='md'
                  iconOnly
                  disabled={!rawTextForCopy}
                />
              </Tooltip>
            ) : null}
            {onDownload ? (
              <Tooltip content={resolvedDownloadTooltip}>
                <ArcButton
                  type='button'
                  size='md'
                  iconOnly
                  variant='secondary'
                  loading={downloading}
                  disabled={downloading}
                  aria-label={resolvedDownloadTooltip}
                  onClick={() => void onDownload()}
                  data-testid={downloadTestId || 'virtualized-log-download-btn'}
                >
                  <Download className='size-3.5' aria-hidden />
                </ArcButton>
              </Tooltip>
            ) : null}
            {onRefresh ? (
              <Tooltip content={resolvedRefreshTooltip}>
                <ArcButton
                  type='button'
                  size='md'
                  iconOnly
                  variant='secondary'
                  disabled={refreshing}
                  aria-label={resolvedRefreshTooltip}
                  onClick={onRefresh}
                  data-testid={refreshTestId || 'virtualized-log-refresh-btn'}
                >
                  <RefreshCw
                    className={cn('size-3.5', refreshing && 'animate-spin')}
                    aria-hidden
                  />
                </ArcButton>
              </Tooltip>
            ) : null}
            {headerExtra}
          </div>
        </div>
      ) : null}

      <div className='relative flex min-h-0 flex-1 flex-col overflow-hidden rounded-lg border-[0.5px] border-border/80 bg-background/80'>
        <TableLoadingBar loading={loading && allLines.length > 0} />
        {error && allLines.length > 0 ? (
          <div className='flex shrink-0 items-center justify-between gap-2 border-b-[0.5px] border-border/80 bg-destructive/5 px-3.5 py-1.5 text-xs text-destructive'>
            <span className='min-w-0 truncate'>{error}</span>
            {onRetry ? (
              <ArcButton
                type='button'
                variant='ghost'
                size='sm'
                onClick={onRetry}
              >
                {tCommon('retry')}
              </ArcButton>
            ) : null}
          </div>
        ) : null}
        <div className='flex min-h-0 flex-1 flex-col'>{renderBody()}</div>
        {shouldShowFooter ? (
          <div className='flex shrink-0 flex-wrap items-center justify-between gap-2 border-t-[0.5px] border-border/80 bg-muted/20 px-3.5 py-1.5 text-xs text-muted-foreground'>
            <div className='flex flex-wrap items-center gap-2'>
              {allLines.length > 0 ? (
                <span
                  className='tabular-nums'
                  data-testid='virtualized-log-line-count'
                >
                  {hasActiveClientFilter
                    ? tCommon('logFilteredLineCount', {
                        matched: filteredLines.length,
                        total: allLines.length,
                      })
                    : tCommon('logLineCount', {count: allLines.length})}
                </span>
              ) : null}
              {hasActiveClientFilter ? (
                <button
                  type='button'
                  onClick={handleClearFilters}
                  data-testid='virtualized-log-clear-filters'
                  className='text-xs text-primary hover:underline'
                >
                  {tCommon('clearFilters')}
                </button>
              ) : null}
              {footerLeft}
            </div>
            {footerRight ? (
              <div className='flex flex-wrap items-center gap-2'>
                {footerRight}
              </div>
            ) : null}
          </div>
        ) : null}
      </div>
    </div>
  );
}
