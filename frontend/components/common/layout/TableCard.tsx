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

import {useEffect, useRef, useState, type ReactNode} from 'react';
import {motion, useReducedMotion} from 'motion/react';
import {useTranslations} from 'next-intl';
import {Button} from '@/components/arc/button/button';
import {Pagination} from '@/components/ui/pagination';
import {cn} from '@/lib/utils';
import {TableLoadingBar} from './TableLoadingBar';
import {TableSkeletonRows} from './TableSkeletonRows';
import {TruncatedText} from './TruncatedText';

const SKELETON_DELAY_MS = 300;
const SKELETON_MIN_STAY_MS = 500;
const TABLE_SLOT_FADE_TRANSITION = {
  type: 'tween' as const,
  duration: 0.16,
  ease: [0.22, 1, 0.36, 1] as const,
};
const TABLE_SLOT_INSTANT_TRANSITION = {duration: 0.01};

function useSkeletonVisible(loading: boolean, hasData: boolean): boolean {
  const wantSkeleton = loading && !hasData;
  const [visible, setVisible] = useState(false);
  const shownAt = useRef(0);
  useEffect(() => {
    if (wantSkeleton && !visible) {
      const timer = setTimeout(() => {
        shownAt.current = Date.now();
        setVisible(true);
      }, SKELETON_DELAY_MS);
      return () => clearTimeout(timer);
    }
    if (!wantSkeleton && visible) {
      const remain = SKELETON_MIN_STAY_MS - (Date.now() - shownAt.current);
      const timer = setTimeout(() => setVisible(false), Math.max(0, remain));
      return () => clearTimeout(timer);
    }
    return undefined;
  }, [wantSkeleton, visible]);
  return visible;
}

export interface TableCardPagination {
  currentPage: number;
  totalPages: number;
  pageSize: number;
  totalItems: number;
  onPageChange: (page: number) => void;
  onPageSizeChange?: (pageSize: number) => void;
  pageSizeOptions?: number[];
}

export interface TableCardProps {
  loading?: boolean;
  hasData: boolean;
  skeletonColumns?: number;
  skeletonRows?: number;
  error?: string | null;
  onRetry?: () => void;
  empty?: ReactNode;
  pagination?: TableCardPagination;
  className?: string;
  bodyClassName?: string;
  children?: ReactNode;
}

export function TableCard({
  loading = false,
  hasData,
  skeletonColumns = 5,
  skeletonRows = 6,
  error,
  onRetry,
  empty,
  pagination,
  className,
  bodyClassName,
  children,
}: TableCardProps) {
  const t = useTranslations('monitoring');
  const reduceMotion = useReducedMotion() ?? false;
  const skeletonVisible = useSkeletonVisible(loading, hasData);
  const slotKey = skeletonVisible
    ? 'skeleton'
    : hasData
      ? 'data'
      : error
        ? 'error'
        : 'empty';
  const [prevSlotKey, setPrevSlotKey] = useState(slotKey);
  const [hasSlotChanged, setHasSlotChanged] = useState(false);

  if (slotKey !== prevSlotKey) {
    setPrevSlotKey(slotKey);
    if (!hasSlotChanged) {
      setHasSlotChanged(true);
    }
  }

  const slotInitial =
    hasSlotChanged && !reduceMotion ? {opacity: 0} : false;
  const slotTransition = reduceMotion
    ? TABLE_SLOT_INSTANT_TRANSITION
    : TABLE_SLOT_FADE_TRANSITION;

  return (
    <div
      className={cn(
        'flex min-h-0 flex-1 flex-col overflow-hidden border border-(--border) bg-card',
        className,
      )}
      style={{borderRadius: 'var(--radius-panel)'}}
      aria-busy={loading || undefined}
      data-slot='table-card'
    >
      <TableLoadingBar loading={loading && hasData} />
      {skeletonVisible ? (
        <motion.div
          key='skeleton'
          initial={slotInitial}
          animate={{opacity: 1}}
          transition={slotTransition}
          className='min-h-0 flex-1 overflow-hidden px-3 py-2'
        >
          <table className='w-full table-fixed'>
            <tbody>
              <TableSkeletonRows
                columns={skeletonColumns}
                rows={skeletonRows}
              />
            </tbody>
          </table>
        </motion.div>
      ) : hasData ? (
        <motion.div
          key='data'
          initial={slotInitial}
          animate={{opacity: 1}}
          transition={slotTransition}
          className={cn('flex min-h-0 flex-1 flex-col', bodyClassName)}
        >
          {error ? (
            <div
              className='flex items-center gap-2 border-b border-(--border) px-4 py-2 text-xs text-destructive'
              role='alert'
            >
              <TruncatedText text={error} className='min-w-0 flex-1' />
              {onRetry ? (
                <Button
                  type='button'
                  variant='ghost'
                  size='sm'
                  onClick={onRetry}
                >
                  {t('retry')}
                </Button>
              ) : null}
            </div>
          ) : null}
          {children}
        </motion.div>
      ) : error ? (
        <motion.div
          key='error'
          initial={slotInitial}
          animate={{opacity: 1}}
          transition={slotTransition}
          className='flex min-h-0 flex-1 flex-col items-center justify-center gap-3 p-6'
          role='alert'
        >
          <span className='max-w-md text-center text-sm text-destructive'>
            {error}
          </span>
          {onRetry ? (
            <Button
              type='button'
              variant='secondary'
              size='sm'
              onClick={onRetry}
            >
              {t('retry')}
            </Button>
          ) : null}
        </motion.div>
      ) : (
        <motion.div
          key='empty'
          initial={slotInitial}
          animate={{opacity: 1}}
          transition={slotTransition}
          className='flex min-h-0 flex-1 items-center justify-center'
        >
          {empty}
        </motion.div>
      )}
      {pagination ? (
        <div
          className='shrink-0 border-t bg-muted/10 px-3 py-2'
          data-slot='table-card-footer'
        >
          <Pagination
            currentPage={pagination.currentPage}
            totalPages={pagination.totalPages}
            pageSize={pagination.pageSize}
            totalItems={pagination.totalItems}
            onPageChange={pagination.onPageChange}
            onPageSizeChange={pagination.onPageSizeChange}
            pageSizeOptions={pagination.pageSizeOptions}
          />
        </div>
      ) : null}
    </div>
  );
}
