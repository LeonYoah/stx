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
import {useTranslations} from 'next-intl';
import {ArrowUpRight, Clock3, Database, TriangleAlert} from 'lucide-react';
import {Button} from '@/components/arc/button/button';
import {buildPlatformMonitoringHref} from '@/lib/observability-links';
import {cn} from '@/lib/utils';

export type ObservabilityEmptyKind =
  | 'tsdb_unavailable'
  | 'waiting_samples'
  | 'error'
  | 'no_runs'
  | 'unsupported'
  | 'agent_not_installed';

export function ObservabilityEmptyCard({
  kind,
  errorDetail,
  onRetry,
  heightClass = 'h-[180px]',
  className,
}: {
  kind: ObservabilityEmptyKind;
  errorDetail?: string | null;
  onRetry?: () => void;
  heightClass?: string;
  className?: string;
}) {
  const t = useTranslations('observability.empty');

  const Icon =
    kind === 'tsdb_unavailable'
      ? Database
      : kind === 'error'
        ? TriangleAlert
        : Clock3;

  const title =
    kind === 'tsdb_unavailable'
      ? t('tsdbUnavailableTitle')
      : kind === 'error'
        ? t('queryFailedTitle')
        : kind === 'no_runs'
          ? t('noRunsTitle')
          : kind === 'agent_not_installed'
            ? t('agentNotInstalled')
            : kind === 'unsupported'
              ? t('hostMetricsUnsupported')
              : t('waitingSamplesTitle');

  const description =
    kind === 'tsdb_unavailable'
      ? t('tsdbUnavailableDesc')
      : kind === 'error'
        ? errorDetail || undefined
        : kind === 'no_runs'
          ? t('noRunsDesc')
          : kind === 'unsupported' || kind === 'agent_not_installed'
            ? undefined
            : t('waitingSamplesDesc');

  return (
    <div
      data-testid={`obs-empty-${kind}`}
      className={cn(
        'flex flex-col items-center justify-center gap-2 rounded-lg bg-muted/30 px-4 text-center',
        heightClass,
        className,
      )}
    >
      <Icon
        className={cn(
          'size-4 shrink-0',
          kind === 'error' ? 'text-destructive' : 'text-muted-foreground',
        )}
        aria-hidden
      />
      <div className='max-w-sm space-y-1'>
        <p className='text-xs font-medium text-foreground text-balance'>{title}</p>
        {description ? (
          <p className='text-[11px] leading-relaxed text-muted-foreground'>
            {description}
          </p>
        ) : null}
      </div>
      {kind === 'tsdb_unavailable' ? (
        <Link
          href={buildPlatformMonitoringHref()}
          data-testid='obs-empty-platform-link'
          className='inline-flex items-center gap-1 rounded-md border border-border/70 bg-background px-2.5 py-1 text-xs font-medium text-foreground transition-colors hover:bg-muted/60'
        >
          <span>{t('viewPlatformStatus')}</span>
          <ArrowUpRight className='size-3.5' aria-hidden />
        </Link>
      ) : null}
      {kind === 'error' && onRetry ? (
        <Button
          type='button'
          size='sm'
          variant='secondary'
          onClick={onRetry}
          data-testid='obs-empty-retry'
        >
          {t('retry')}
        </Button>
      ) : null}
    </div>
  );
}
