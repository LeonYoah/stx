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

import React from 'react';
import {cn} from '@/lib/utils';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';

export type StatPillVariant =
  | 'default'
  | 'danger'
  | 'warning'
  | 'success'
  | 'info';

export interface StatPillItem {
  key: string;
  label: string;
  count?: number | string;
  icon?: React.ReactNode;
  variant?: StatPillVariant;
  pulse?: boolean;
  dataTestId?: string;
}

export interface StatPillsBarProps {
  items: StatPillItem[];
  activeKey: string;
  onChange: (key: string) => void;
  actions?: React.ReactNode;
  className?: string;
  label?: string;
  singleRow?: boolean;
}

const COUNT_TONE: Record<StatPillVariant, string> = {
  danger: 'text-destructive',
  warning: 'text-amber-600 dark:text-amber-400',
  success: 'text-emerald-600 dark:text-emerald-400',
  info: 'text-blue-600 dark:text-blue-400',
  default: 'text-foreground/80',
};

function CountAccessory({item}: {item: StatPillItem}) {
  const count = item.count ?? 0;
  const nonzero = typeof count === 'number' ? count > 0 : Boolean(count);
  return (
    <span className='ml-1 inline-flex items-center gap-1 align-middle'>
      {item.pulse ? (
        <span className='relative flex h-1.5 w-1.5'>
          <span className='absolute inline-flex h-full w-full animate-ping rounded-full bg-rose-400 opacity-75' />
          <span className='relative inline-flex h-1.5 w-1.5 rounded-full bg-rose-500' />
        </span>
      ) : null}
      {item.count !== undefined ? (
        <span
          className={cn(
            'min-w-5 rounded-full bg-muted/70 px-1.5 text-center font-sans text-xs leading-5 tabular-nums',
            COUNT_TONE[nonzero ? (item.variant ?? 'default') : 'default'],
          )}
        >
          {item.count}
        </span>
      ) : null}
    </span>
  );
}

export function StatPillsBar({
  items,
  activeKey,
  onChange,
  actions,
  className,
  label,
  singleRow = false,
}: StatPillsBarProps) {
  return (
    <div
      className={cn(
        'flex min-w-0 items-center justify-between gap-2.5',
        singleRow ? 'flex-nowrap overflow-hidden' : 'flex-wrap',
        className,
      )}
    >
      <div
        className={cn(
          'min-w-0 overflow-x-auto scrollbar-none',
          singleRow ? 'flex-1' : 'max-w-full',
        )}
      >
        <SegmentedControl
          label={label}
          value={activeKey}
          onValueChange={onChange}
          className='w-max min-w-0'
          options={items.map((item) => ({
            value: item.key,
            label: item.icon ? (
              <span className='inline-flex items-center gap-1'>
                {item.icon}
                {item.label}
              </span>
            ) : (
              item.label
            ),
            accessory:
              item.count !== undefined || item.pulse ? (
                <CountAccessory item={item} />
              ) : undefined,
            testId: item.dataTestId,
          }))}
        />
      </div>

      {actions && (
        <div
          className={cn(
            'flex shrink-0 items-center gap-1.5',
            singleRow ? 'flex-nowrap' : 'flex-wrap',
          )}
        >
          {actions}
        </div>
      )}
    </div>
  );
}
