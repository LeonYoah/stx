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

import {useTranslations} from 'next-intl';
import {HelpPopover} from '@/components/common/layout/HelpPopover';
import type {
  NodeScrapeStatus,
  ScrapeFailure,
} from '@/lib/services/dashboard/home.service';
import {formatDateTimeTz} from '@/lib/timezone';
import {cn} from '@/lib/utils';

function displayAddress(raw: string) {
  try {
    const url = new URL(raw);
    if (url.protocol !== 'http:' && url.protocol !== 'https:') {
      return null;
    }
    return {
      address: (
        <div className='overflow-x-auto font-mono'>
          {url.origin}
          <wbr />
          {url.pathname}
        </div>
      ),
      port: url.port || (url.protocol === 'https:' ? '443' : '80'),
    };
  } catch {
    return null;
  }
}

export function NodeScrapeHint({
  name,
  status,
}: {
  name: string;
  status?: NodeScrapeStatus;
}) {
  const t = useTranslations('dashboard.home.clusterTab.availability.scrape');
  if (!status?.last_scrape_at || !['up', 'down'].includes(status.state)) {
    return null;
  }
  const failed = status.state === 'down';
  const endpoint = displayAddress(status.url);
  if (!failed && (!endpoint || !['http', 'hazelcast'].includes(status.kind))) {
    return null;
  }
  const summary = failed
    ? t('failed')
    : t('current', {endpoint: t(status.kind), port: endpoint?.port ?? ''});

  const reason = ({code, status_code: http}: ScrapeFailure) => {
    switch (code) {
      case 'http':
        if (http === 401 || http === 403) {
          return t('auth', {code: http});
        }
        if (http === 404 || http === 410) {
          return t('notFound', {code: http});
        }
        return t('status', {code: http ?? 0});
      case 'connection':
      case 'timeout':
      case 'cancelled':
        return t(code);
      case 'invalid_url':
        return t('invalidUrl');
      case 'invalid_metrics':
        return t('invalidMetrics');
      case 'sample_limit':
        return t('sampleLimit');
      default:
        return t('write');
    }
  };

  return (
    <HelpPopover
      trigger={<span className='truncate'>{summary}</span>}
      ariaLabel={t('details', {name, summary})}
      align='start'
      className={cn(
        'h-auto min-h-5 w-auto max-w-full justify-start rounded-sm text-xs tabular-nums hover:underline focus-visible:underline pointer-coarse:min-h-8',
        failed && 'text-[var(--danger)] hover:text-[var(--danger)]',
      )}
      title={t('title')}
      content={
        <div className='space-y-2'>
          {!failed && endpoint?.address}
          {failed &&
            status.failures?.map((failure) => (
              <div key={failure.kind}>
                <div className='text-[var(--danger)]'>
                  {t(failure.kind)} · {reason(failure)}
                </div>
                {displayAddress(failure.url)?.address ?? t('invalidUrl')}
              </div>
            ))}
          <div className='flex flex-wrap justify-between gap-x-2 text-muted-foreground'>
            <span>{t('lastSuccess')}</span>
            <span className='whitespace-nowrap tabular-nums'>
              {status.last_success_at
                ? formatDateTimeTz(status.last_success_at)
                : t('never')}
            </span>
          </div>
          {!failed && status.switched_from && (
            <div>
              <div className='text-muted-foreground'>{t('switched')}</div>
              {t(status.switched_from.kind)} · {reason(status.switched_from)}
            </div>
          )}
        </div>
      }
    />
  );
}
