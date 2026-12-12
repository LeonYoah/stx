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

import type {CSSProperties, ReactNode} from 'react';
import {cn} from '@/lib/utils';

export function DashboardPanel({
  title,
  hint,
  actions,
  variant = 'secondary',
  flush = false,
  empty = false,
  emptyLabel,
  testId,
  focusMetric,
  className,
  style,
  children,
}: {
  title?: string;
  hint?: string;
  actions?: ReactNode;
  variant?: 'primary' | 'secondary';
  flush?: boolean;
  empty?: boolean;
  emptyLabel?: string;
  testId?: string;
  focusMetric?: string;
  className?: string;
  style?: CSSProperties;
  children?: ReactNode;
}) {
  if (empty) {
    return (
      <section
        className={cn(
          'flex h-11 items-center gap-3 rounded-xl border border-dashed border-border/60 px-4 text-xs',
          className,
        )}
        style={style}
        data-testid={testId}
        data-focus-metric={focusMetric}
      >
        {title ? <h3 className='text-foreground/80'>{title}</h3> : null}
        {emptyLabel ? (
          <span className='truncate text-muted-foreground'>{emptyLabel}</span>
        ) : null}
      </section>
    );
  }

  return (
    <section
      className={cn(
        'rounded-xl',
        variant === 'primary'
          ? 'border border-border/70 bg-card'
          : 'border border-border/50 bg-card/30',
        !flush && 'p-4',
        className,
      )}
      style={style}
      data-testid={testId}
      data-focus-metric={focusMetric}
    >
      {title || hint || actions ? (
        <div
          className={cn(
            'flex flex-wrap items-center gap-2',
            flush ? 'px-4 pt-3 pb-2' : 'mb-2',
          )}
        >
          {title ? <h3 className='text-sm font-medium text-balance'>{title}</h3> : null}
          {hint ? (
            <span className='text-xs text-muted-foreground'>{hint}</span>
          ) : null}
          {actions ? (
            <div className='w-full max-w-full overflow-x-auto sm:ml-auto sm:w-auto'>
              {actions}
            </div>
          ) : null}
        </div>
      ) : null}
      {children}
    </section>
  );
}
