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

import {useLayoutEffect, useMemo, useRef, useState, type MouseEvent} from 'react';
import {useTranslations} from 'next-intl';
import {Check} from 'lucide-react';
import {AnimatedCopyIcon as Copy} from '@/components/icons/animated';
import {toast} from '@/lib/toast';
import {Badge} from '@/components/ui/badge';
import {Tooltip, TooltipContent, TooltipTrigger} from '@/components/ui/tooltip';
import {Table, type TableColumn} from '@/components/motion/table';
import {cn} from '@/lib/utils';
import {formatCellValue, getPreviewRowKindBadgeClass} from './sync-studio-utils';
import {writeClipboard} from '@/components/arc/lib/use-copy-feedback';

type PreviewRow = Record<string, unknown>;

const PREVIEW_ROW_HEIGHT = 32;

const PREVIEW_FALLBACK_HEIGHT = 320;

const PREVIEW_COLUMN_WIDTH = '160px';

function useElementHeight<T extends HTMLElement>() {
  const ref = useRef<T>(null);
  const [height, setHeight] = useState(0);

  useLayoutEffect(() => {
    const element = ref.current;
    if (!element) {
      return;
    }
    const update = () => setHeight(Math.floor(element.clientHeight));
    update();
    if (typeof ResizeObserver === 'undefined') {
      return;
    }
    const observer = new ResizeObserver(update);
    observer.observe(element);
    return () => observer.disconnect();
  }, []);
  return {ref, height};
}

function previewSortValue(value: unknown): string | number {
  if (typeof value === 'number' && Number.isFinite(value)) {
    return value;
  }
  if (value === null || value === undefined) {
    return '';
  }
  return formatCellValue(value);
}

function PreviewCell({column, value}: {column: string; value: unknown}) {
  const t = useTranslations('workbenchStudio');
  const [copied, setCopied] = useState(false);

  if (value === null || value === undefined) {
    return <span className='font-mono text-xs italic text-muted-foreground/70'>NULL</span>;
  }
  const text = formatCellValue(value);
  if (text === '') {
    return <span className='text-xs text-muted-foreground/70'>{t('previewEmptyString')}</span>;
  }
  if (column === 'RowKind') {
    return (
      <Badge
        variant='outline'
        className={cn('max-w-full truncate rounded-sm', getPreviewRowKindBadgeClass(text))}
      >
        {text}
      </Badge>
    );
  }

  const handleCopy = async (event: MouseEvent) => {

    event.stopPropagation();
    try {
      await writeClipboard(text);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1500);
    } catch {
      toast.error(t('copyFailed'));
    }
  };

  return (
    <div className='group/cell flex min-w-0 items-center gap-1'>
      <Tooltip>
        <TooltipTrigger asChild>
          <span className='min-w-0 flex-1 truncate'>{text}</span>
        </TooltipTrigger>
        <TooltipContent className='max-w-[480px] whitespace-pre-wrap break-all'>
          {text}
        </TooltipContent>
      </Tooltip>
      <button
        type='button'
        aria-label={t('copyCellValue', {column})}
        className='inline-flex size-5 shrink-0 items-center justify-center rounded text-muted-foreground opacity-0 transition-opacity hover:bg-muted hover:text-foreground focus-visible:opacity-100 group-hover/cell:opacity-100'
        onClick={handleCopy}
      >
        {copied ? <Check className='size-3.5 text-emerald-500' /> : <Copy className='size-3.5' />}
      </button>
    </div>
  );
}

export function PreviewDataTable({
  columns,
  rows,
  loading,
  emptyMessage,
}: {
  columns: string[];
  rows: PreviewRow[];
  loading?: boolean;
  emptyMessage: string;
}) {
  const t = useTranslations('workbenchStudio');
  const {ref, height} = useElementHeight<HTMLDivElement>();

  const tableColumns = useMemo<TableColumn<PreviewRow>[]>(
    () =>
      columns.map((column) => ({
        key: column,
        header: column,
        sortable: true,
        width: PREVIEW_COLUMN_WIDTH,
        cell: (row) => <PreviewCell column={column} value={row[column]} />,
        sortValue: (row) => previewSortValue(row[column]),
      })),
    [columns],
  );

  const labels = useMemo(
    () => ({
      empty: emptyMessage,
      resizeColumn: String(t.raw('previewResizeColumn')),
      reorderColumn: String(t.raw('previewReorderColumn')),
    }),
    [emptyMessage, t],
  );

  return (
    <div ref={ref} className='studio-preview-table min-h-0 flex-1'>
      <Table<PreviewRow>
          data={rows}
          columns={tableColumns}
          rowHeight={PREVIEW_ROW_HEIGHT}
          height={height > 0 ? height : PREVIEW_FALLBACK_HEIGHT}
          resizable
          reorderable
          minColumnWidth={72}
          loading={Boolean(loading) && rows.length === 0}
          skeletonRows={6}
          labels={labels}
          className='border-0 text-xs'
        />
    </div>
  );
}
