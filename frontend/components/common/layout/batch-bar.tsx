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

import {useCallback, useMemo, useState} from 'react';
import type {ReactNode} from 'react';
import {useTranslations} from 'next-intl';
import {AnimatedXIcon} from '@/components/icons/animated';
import {cn} from '@/lib/utils';
import {Button} from '@/components/arc/button/button';
import layout from './list-detail.module.css';

export function mergeIdsIntoSelection<T>(
  current: ReadonlySet<T>,
  ids: readonly T[],
  on: boolean,
): Set<T> {
  const next = new Set(current);
  for (const id of ids) {
    if (on) {
      next.add(id);
    } else {
      next.delete(id);
    }
  }
  return next;
}

export interface PagedSelection<T> {
  ids: Set<T>;
  setIds: (next: Set<T>) => void;
  toggle: (id: T, on: boolean) => void;
  togglePage: (on: boolean) => void;
  clear: () => void;
  pageAllSelected: boolean;
  pageSomeSelected: boolean;
}

export function usePagedSelection<T>(pageIds: readonly T[]): PagedSelection<T> {
  const [ids, setIds] = useState<Set<T>>(new Set());

  const toggle = useCallback((id: T, on: boolean) => {
    setIds((prev) => mergeIdsIntoSelection(prev, [id], on));
  }, []);

  const togglePage = useCallback(
    (on: boolean) => {
      setIds((prev) => mergeIdsIntoSelection(prev, pageIds, on));
    },
    [pageIds],
  );

  const clear = useCallback(() => setIds(new Set()), []);

  const {pageAllSelected, pageSomeSelected} = useMemo(() => {
    const all = pageIds.length > 0 && pageIds.every((id) => ids.has(id));
    return {
      pageAllSelected: all,
      pageSomeSelected: !all && pageIds.some((id) => ids.has(id)),
    };
  }, [ids, pageIds]);

  return {
    ids,
    setIds,
    toggle,
    togglePage,
    clear,
    pageAllSelected,
    pageSomeSelected,
  };
}

export interface BatchBarProps {
  selectedCount: number;
  result?: ReactNode;
  children?: ReactNode;
  busy?: boolean;
  onClear: () => void;
  selectedText?: ReactNode;
  clearLabel?: string;
  testId?: string;
  placement?: 'footer' | 'center' | 'viewport';
}

export function BatchBar({
  selectedCount,
  result,
  children,
  onClear,
  selectedText,
  clearLabel,
  testId,
  placement = 'footer',
}: BatchBarProps) {
  const t = useTranslations('common');
  if (selectedCount <= 0 && !result) {
    return null;
  }
  return (
    <div
      className={cn(
        layout.batchBarWrap,
        placement === 'center' && layout.batchBarWrapCenter,
        placement === 'viewport' && layout.batchBarWrapViewport,
      )}
    >
      <div
        className={cn(layout.batchBar, layout.batchBarEnter)}
        role='status'
        data-testid={testId}
      >
        {selectedCount > 0 ? (
          <span>
            {selectedText ?? t('selectedCount', {count: selectedCount})}
          </span>
        ) : null}
        {result ? <span className={layout.sub}>{result}</span> : null}
        {children ? (
          <span className={layout.batchActions}>{children}</span>
        ) : null}
        <Button
          type='button'
          variant='ghost'
          size='sm'
          iconOnly
          aria-label={clearLabel ?? t('clearSelection')}
          onClick={onClear}
        >
          <AnimatedXIcon className='size-4' aria-hidden />
        </Button>
      </div>
    </div>
  );
}
