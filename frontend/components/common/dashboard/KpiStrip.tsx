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

import Link from 'next/link';
import type {CSSProperties} from 'react';
import {ArrowDownRight} from 'lucide-react';
import {AnimatedArrowUpRightIcon as ArrowUpRight} from '@/components/icons/animated';
import {AnimatedCounter} from '@/components/arc/animated-counter/animated-counter';
import {TruncatedText} from '@/components/common/layout';
import {Skeleton} from '@/components/ui/skeleton';
import {cn} from '@/lib/utils';

export type KpiTone = 'danger' | 'warning';

export interface KpiStripItem {

  key: string;

  href: string;
  label: string;

  value: number;
  decimals?: number;

  scale?: string;

  unit?: string;

  context: string;

  change?: {percent: number; good: boolean};

  tone?: KpiTone;
}

export const DASHBOARD_CELL_DIVIDER =
  'shadow-[inset_-1px_-1px_0_var(--border)]';

const KPI_NUMBER_STYLE = {'--text-3xl': '1.5rem'} as CSSProperties;
const TONE_FOREGROUND: Record<KpiTone, CSSProperties> = {
  danger: {'--foreground': 'var(--danger)'} as CSSProperties,
  warning: {'--foreground': 'var(--warning)'} as CSSProperties,
};

export function KpiStrip({
  items,
  label,
}: {
  items: KpiStripItem[];

  label: string;
}) {
  return (
    <nav aria-label={label} data-testid='home-kpi-row'>
      <div className='overflow-hidden rounded-xl border border-border/70 bg-card'>
        <ul className='-mr-px -mb-px grid grid-cols-1 min-[480px]:grid-cols-2 lg:grid-cols-4 xl:grid-cols-7'>
          {items.map((item) => (
            <li
              key={item.key}
              className={DASHBOARD_CELL_DIVIDER}
              data-tone={item.tone}
            >
              <Link
                href={item.href}
                data-testid={`home-kpi-${item.key}`}
                className='block h-full px-4 py-3 transition-colors hover:bg-muted/40'

                style={
                  {'--focus-outline-offset': '-2px'} as CSSProperties
                }
              >
                <span className='block truncate text-xs text-muted-foreground'>
                  {item.label}
                </span>
                <span
                  className='mt-1.5 flex items-baseline gap-0.5'
                  style={
                    item.tone
                      ? {...KPI_NUMBER_STYLE, ...TONE_FOREGROUND[item.tone]}
                      : KPI_NUMBER_STYLE
                  }
                >
                  <AnimatedCounter
                    value={item.value}
                    decimals={item.decimals ?? 0}
                    suffix={item.scale ?? ''}
                    animateOnView
                  />
                  {item.unit ? (
                    <span className='text-xs text-muted-foreground'>
                      {item.unit}
                    </span>
                  ) : null}
                </span>
                <span className='mt-1 flex items-center gap-1 text-xs text-muted-foreground'>
                  {item.change ? (
                    <span
                      className={cn(
                        'inline-flex shrink-0 items-center gap-0.5 tabular-nums',
                        item.change.good
                          ? 'text-[var(--success)]'
                          : 'text-destructive',
                      )}
                    >
                      {item.change.good ? (
                        <ArrowUpRight className='size-3.5' aria-hidden='true' />
                      ) : (
                        <ArrowDownRight
                          className='size-3.5'
                          aria-hidden='true'
                        />
                      )}
                      {`${item.change.percent >= 0 ? '+' : '−'}${Math.abs(item.change.percent)}%`}
                    </span>
                  ) : null}
                  <TruncatedText text={item.context} fallback='' />
                </span>
              </Link>
            </li>
          ))}
        </ul>
      </div>
    </nav>
  );
}

export function KpiStripSkeleton({count}: {count: number}) {
  return (
    <div
      className='overflow-hidden rounded-xl border border-border/70 bg-card'
      data-testid='home-kpi-loading'
    >
      <ul className='-mr-px -mb-px grid grid-cols-1 min-[480px]:grid-cols-2 lg:grid-cols-4 xl:grid-cols-7'>
        {Array.from({length: count}).map((_, index) => (
          <li
            key={index}
            className={cn(DASHBOARD_CELL_DIVIDER, 'px-4 py-3')}
          >
            <Skeleton className='h-3 w-16' />
            <Skeleton className='mt-1.5 h-6 w-20' />
            <Skeleton className='mt-1 h-3 w-24' />
          </li>
        ))}
      </ul>
    </div>
  );
}
