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
  type ReactNode,
} from 'react';
import {useTranslations} from 'next-intl';
import {AlertCircle} from 'lucide-react';
import {Button as ArcButton} from '@/components/arc/button/button';
import {CopyButton} from '@/components/arc/copy-button/copy-button';
import {SearchField} from '@/components/arc/search-field/search-field';
import {Skeleton} from '@/components/arc/skeleton/skeleton';
import {TableLoadingBar} from '@/components/common/layout/TableLoadingBar';
import {getLogLineClass, splitLogLines} from '@/lib/log-utils';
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
  searchPlaceholder?: string;
  clearSearchLabel?: string;
  noSearchMatchText?: string;
  wrapToggle?: boolean;
  defaultWrap?: boolean;
  wrapLabel?: string;
  copyable?: boolean;
  copyText?: string;
  copyLabel?: string;
  headerExtra?: ReactNode;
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
  searchPlaceholder,
  clearSearchLabel,
  noSearchMatchText,
  wrapToggle = false,
  defaultWrap = false,
  wrapLabel,
  copyable = false,
  copyText,
  copyLabel,
  headerExtra,
  className,
  viewerClassName,
  'data-testid': testId,
}: VirtualizedLogViewerProps) {
  const tCommon = useTranslations('common');
  const [scrollTop, setScrollTop] = useState(0);
  const [searchQuery, setSearchQuery] = useState('');
  const [wrap, setWrap] = useState(defaultWrap);
  const containerRef = useRef<HTMLDivElement | null>(null);
  const [viewportSize, setViewportSize] = useState({width: 900, height: 600});

  const allLines = useMemo(() => {
    if (linesProp !== undefined) {
      return linesProp;
    }
    return splitLogLines(content ?? '');
  }, [linesProp, content]);

  const rawTextForCopy = useMemo(() => {
    if (copyText !== undefined) {
      return copyText;
    }
    if (typeof content === 'string' && content.length > 0) {
      return content;
    }
    return allLines.join('\n');
  }, [allLines, content, copyText]);

  const normalizedQuery = searchQuery.trim().toLowerCase();
  const filteredLines = useMemo(() => {
    if (!searchable || !normalizedQuery) {
      return allLines;
    }
    return allLines.filter((line) =>
      line.toLowerCase().includes(normalizedQuery),
    );
  }, [allLines, normalizedQuery, searchable]);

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

  const handleSearchChange = useCallback((next: string) => {
    setSearchQuery(next);
    setScrollTop(0);
    if (containerRef.current) {
      containerRef.current.scrollTop = 0;
    }
  }, []);

  const handleToggleWrap = useCallback(() => {
    setWrap((prev) => !prev);
    setScrollTop(0);
    if (containerRef.current) {
      containerRef.current.scrollTop = 0;
    }
  }, []);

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
      const visualRows = Math.max(
        1,
        Math.ceil(Math.max(1, filteredLines[i].length) / charsPerLine),
      );
      offsets[i + 1] = offsets[i] + visualRows * ROW_HEIGHT;
    }
    return offsets;
  }, [filteredLines, viewportSize.width, wrap]);

  let startIndex = 0;
  let endIndex = 0;
  let topPadding = 0;
  let bottomPadding = 0;

  if (filteredLines.length > 0) {
    if (wrap && wrappedMetrics) {
      const firstVisible = findFirstVisibleWrappedIndex(
        wrappedMetrics,
        scrollTop,
      );
      startIndex = Math.max(0, firstVisible - OVERSCAN);
      const bottomEdge = scrollTop + viewportHeight;
      let cursor = firstVisible;
      while (
        cursor < filteredLines.length &&
        wrappedMetrics[cursor] < bottomEdge
      ) {
        cursor += 1;
      }
      endIndex = Math.min(filteredLines.length, cursor + OVERSCAN);
      topPadding = wrappedMetrics[startIndex];
      bottomPadding =
        wrappedMetrics[filteredLines.length] - wrappedMetrics[endIndex];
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
    searchable || wrapToggle || copyable || headerExtra,
  );

  const renderBody = () => {
    if (loading && allLines.length === 0) {
      return (
        <div
          className='flex h-full min-h-0 flex-col justify-start gap-2.5 overflow-hidden rounded-lg border border-border/60 bg-background/80 p-4'
          data-testid='virtualized-log-skeleton'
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
          className='flex h-full min-h-0 flex-col items-center justify-center gap-3 rounded-lg border border-destructive/30 bg-destructive/5 p-6 text-center'
          role='alert'
          data-testid='virtualized-log-error'
        >
          <div className='flex items-center gap-2 text-sm font-medium text-destructive'>
            <AlertCircle className='size-4 shrink-0' aria-hidden />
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
        return <>{emptyNode}</>;
      }
      return (
        <div className='rounded-lg border border-border/60 bg-background/80 p-4 text-sm text-muted-foreground'>
          {emptyText}
        </div>
      );
    }

    if (filteredLines.length === 0) {
      return (
        <div className='flex h-full min-h-0 items-center justify-center rounded-lg border border-border/60 bg-background/80 p-6 text-sm text-muted-foreground'>
          {noSearchMatchText || emptyText}
        </div>
      );
    }

    return (
      <div className='relative flex min-h-0 flex-1 flex-col overflow-hidden rounded-lg border border-border/60 bg-background/80'>
        <TableLoadingBar loading={loading && allLines.length > 0} />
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
                  (wrappedMetrics?.[filteredLines.length] ?? 0) +
                  WRAPPED_PADDING_Y,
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
      </div>
    );
  };

  if (!showToolbar) {
    return renderBody();
  }

  return (
    <div
      className={cn('flex h-full min-h-0 flex-col gap-3', className)}
      data-testid={testId}
    >
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <div className='flex min-w-0 flex-1 flex-wrap items-center gap-2'>
          {searchable ? (
            <div className='w-full max-w-[320px] [&_label]:sr-only'>
              <SearchField
                label={searchPlaceholder || tCommon('search')}
                placeholder={searchPlaceholder || tCommon('search')}
                clearLabel={clearSearchLabel}
                value={searchQuery}
                onValueChange={handleSearchChange}
                data-testid='virtualized-log-search'
              />
            </div>
          ) : null}
          {allLines.length > 0 ? (
            <span
              className='text-xs text-muted-foreground tabular-nums'
              data-testid='virtualized-log-line-count'
            >
              {normalizedQuery
                ? `${filteredLines.length} / ${allLines.length}`
                : String(allLines.length)}
            </span>
          ) : null}
        </div>
        <div className='flex shrink-0 items-center gap-2'>
          {wrapToggle ? (
            <ArcButton
              type='button'
              size='sm'
              variant={wrap ? 'primary' : 'secondary'}
              aria-pressed={wrap}
              onClick={handleToggleWrap}
              data-testid='virtualized-log-wrap-toggle'
            >
              {wrapLabel || 'Wrap'}
            </ArcButton>
          ) : null}
          {copyable && rawTextForCopy ? (
            <CopyButton
              value={rawTextForCopy}
              label={copyLabel}
              variant='outline'
              className='h-7.5 px-2.5 text-xs'
            />
          ) : null}
          {headerExtra}
        </div>
      </div>
      <div className='flex min-h-0 flex-1 flex-col'>{renderBody()}</div>
    </div>
  );
}
