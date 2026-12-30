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

import {useState} from 'react';
import {useFormatter, useTranslations} from 'next-intl';
import {ChevronRight} from 'lucide-react';
import {CopyButton} from '@/components/arc/copy-button/copy-button';
import {Button} from '@/components/ui/button';
import {Input} from '@/components/ui/input';
import type {SyncSourceMetadata} from '@/lib/services/sync';

export function useReason() {
  const t = useTranslations('workbenchStudio.jobDetail.sourceInfo');
  return (reason?: string) => {
    switch (reason) {
      case 'forbidden':
        return t('forbidden');
      case 'budget':
        return t('budget');
      case 'busy':
        return t('busy');
      case 'timeout':
        return t('timeout');
      case 'file_missing':
        return t('fileMissing');
      case 'no_checkpoint':
        return t('noCheckpoint');
      case 'unsupported':
        return t('unsupported');
      case 'no_submitted_content':
        return t('noScript');
      case 'schema_conflict':
        return t('conflict');
      case 'missing_schema':
        return t('missingSchema');
      case 'ambiguous_action':
      case 'action_missing':
      case 'invalid_identity':
      case 'identity_mismatch':
      case 'ambiguous_checkpoint':
      case 'ambiguous_file':
      case 'ambiguous_run':
      case 'ambiguous_pipeline':
        return t('ambiguous');
      default:
        return t('unavailable');
    }
  };
}

function Scope({data, query}: {data: SyncSourceMetadata; query: string}) {
  const t = useTranslations('workbenchStudio.jobDetail.sourceInfo');
  const format = useFormatter();
  const reason = useReason();
  const [limit, setLimit] = useState(100);
  const objects = (data.objects ?? []).filter((item) =>
    item.fullName.toLowerCase().includes(query.trim().toLowerCase()),
  );
  const time = Date.parse(data.origin === 'checkpoint' ? data.completedAt ?? '' : data.observedAt);
  const rules = data.configured;
  const names = rules?.['table-names'] ?? [];
  const scope = data.origin === 'configuration' ? 'configured' : data.scope;
  return (
    <section className='min-w-0 space-y-1.5 border-t border-border/60 pt-2 text-xs'>
      <div className='flex flex-wrap items-center justify-between gap-1.5 font-medium'>
        <span>{t(scope)}</span>
        <span className='tabular-nums'>
          {data.coverage === 'complete' && data.totalCount != null
            ? t('complete', {count: data.totalCount})
            : data.knownCount
              ? t('partial', {count: data.knownCount})
              : t('unknown')}
        </span>
      </div>
      <div className='break-words text-muted-foreground'>
        {data.origin === 'checkpoint' && data.checkpointId && data.pipelineId
          ? t('checkpoint', {pipeline: data.pipelineId, id: data.checkpointId})
          : data.origin === 'catalog'
            ? t('catalog')
            : null}
        {Number.isFinite(time) && data.origin !== 'configuration' ? (
          <time className='ml-1 inline-block'>
            {format.dateTime(time, {dateStyle: 'short', timeStyle: 'medium'})}
          </time>
        ) : null}
      </div>
      {rules?.['database-pattern'] ? (
        <div className='break-all'>
          {t('databasePattern')} <code>{rules['database-pattern']}</code>
        </div>
      ) : null}
      {rules?.['table-pattern'] ? (
        <div className='break-all'>
          {t('tablePattern')} <code>{rules['table-pattern']}</code>
        </div>
      ) : null}
      {names.length ? (
        <details>
          <summary className='cursor-pointer'>{t('configured')}</summary>
          <pre className='whitespace-pre-wrap break-all'>
            {names.join('\n')}
          </pre>
        </details>
      ) : null}
      {data.truncated || rules?.truncated ? (
        <p className='text-muted-foreground'>{t('budget')}</p>
      ) : data.coverage === 'unknown' ? (
        <p className='text-muted-foreground'>{reason(data.reason)}</p>
      ) : null}
      {objects.slice(0, limit).map(({kind, fullName, schema}, index) => (
        <div
          key={`${fullName}:${index}`}
          className='flex min-w-0 items-start gap-1'
        >
          <details className='min-w-0 flex-1'>
            <summary className='cursor-pointer break-all py-1 font-mono'>
              {kind === 'topic' ? t('topic') : null} {fullName}
              <span className='ml-2 inline-block font-sans text-muted-foreground'>
                {schema.columns?.length
                  ? t('columns', {count: schema.columns.length})
                  : kind === 'table'
                    ? reason(schema.reason)
                    : null}
              </span>
            </summary>
            {schema.columns?.length ? (
              <div className='space-y-1 rounded-md bg-muted/50 p-2'>
                <p className='break-all'>
                  {schema.keyOrigin === 'configuration'
                    ? t('configuredKey')
                    : t('primaryKey')}{' '}
                  {schema.primaryKey == null
                    ? t('unknown')
                    : schema.primaryKey.join(', ') || t('none')}
                </p>
                {schema.coverage !== 'complete' ? (
                  <p>{t('partialSchema')}</p>
                ) : null}
                <ol className='divide-y divide-border/50 font-mono'>
                  {schema.columns.map((column) => (
                    <li
                      key={`${column.position}:${column.name}`}
                      className='flex flex-wrap justify-between gap-x-2 break-all py-1'
                    >
                      <span>
                        {column.position}. {column.name}
                      </span>
                      <span className='text-muted-foreground'>
                        {column.nativeType || column.seaTunnelType}{' '}
                        {column.nullable === false ? t('required') : null}
                      </span>
                    </li>
                  ))}
                </ol>
              </div>
            ) : null}
            {kind === 'topic'
              ? data.positions
                  ?.filter((p) => p.object === fullName && p.partition != null)
                  .map((p, i) => (
                    <p key={i} className='break-all text-muted-foreground'>
                      {t('partition', {
                        partition: p.partition ?? 0,
                        offset: p.startOffset ?? t('unknown'),
                      })}
                    </p>
                  ))
              : null}
          </details>
          <CopyButton
            value={fullName}
            label={t('copy')}
            iconOnly
            variant='plain'
          />
        </div>
      ))}
      {objects.length > limit ? (
        <Button size='sm' variant='ghost' onClick={() => setLimit(limit + 100)}>
          {t('more')}
        </Button>
      ) : null}
      {objects.length === 0 && query && data.knownCount > 0 ? (
        <p className='text-muted-foreground'>{t('noMatches')}</p>
      ) : null}
    </section>
  );
}

function SourceScopes({snapshot}: {snapshot: SyncSourceMetadata}) {
  const t = useTranslations('workbenchStudio.jobDetail.sourceInfo');
  const [query, setQuery] = useState('');
  const scopes = [snapshot, ...(snapshot.relatedScopes ?? [])];
  return (
    <div className='min-w-0 space-y-2 pt-2'>
      {scopes.some((s) => s.knownCount > 1) ? (
        <Input
          value={query}
          aria-label={t('search')}
          placeholder={t('search')}
          onChange={(event) => setQuery(event.target.value)}
        />
      ) : null}
      {scopes.map((data) => (
        <Scope
          key={`${data.scope}:${data.checkpointId ?? data.observedAt}`}
          data={data}
          query={query}
        />
      ))}
    </div>
  );
}

export function SourceMetadataPanel({snapshot}: {snapshot: SyncSourceMetadata}) {
  const t = useTranslations('workbenchStudio.jobDetail.sourceInfo');
  const [open, setOpen] = useState(false);
  return (
    <div
      className='mt-3 min-w-0 rounded-md border border-border/60 p-2'
      data-testid='source-metadata'
    >
      <button
        type='button'
        aria-expanded={open}
        onClick={() => setOpen(!open)}
        className='flex w-full min-w-0 items-center gap-1.5 py-1 text-left text-xs font-medium'
      >
        <ChevronRight
          className={`size-3.5 shrink-0 transition-transform motion-reduce:transition-none ${open ? 'rotate-90' : ''}`}
        />
        {t('title')}
      </button>
      {open ? <SourceScopes key={snapshot.checkpointId} snapshot={snapshot} /> : null}
    </div>
  );
}
