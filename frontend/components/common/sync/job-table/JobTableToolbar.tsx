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

import {useEffect, useState} from 'react';
import {useTranslations} from 'next-intl';
import {ArrowDownWideNarrow, Check, Search} from 'lucide-react';
import {DropdownMenu} from '@/components/arc/dropdown-menu/dropdown-menu';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {StatPillsBar, type StatPillItem} from '@/components/common/layout';
import {Button} from '@/components/ui/button';
import {SearchField} from '@/components/arc/search-field/search-field';
import type {SyncJobStatusGroup} from '@/lib/services/sync';
import {TIME_SORT_KEYS} from './job-table-columns';
import {
  JOB_STATUS_GROUPS,
  type JobListQuery,
  type JobTablePreset,
} from './types';

const PILL_VARIANT: Partial<
  Record<SyncJobStatusGroup, StatPillItem['variant']>
> = {
  failed: 'danger',
  running: 'info',
  pending: 'warning',
  finished: 'success',
};

export interface JobTableToolbarProps {
  preset: JobTablePreset;
  query: JobListQuery;
  onQueryChange: (patch: Partial<JobListQuery>) => void;
  statusCounts: Partial<Record<SyncJobStatusGroup, number>>;
  testIdPrefix: string;
}

export function JobTableToolbar({
  preset,
  query,
  onQueryChange,
  statusCounts,
  testIdPrefix,
}: JobTableToolbarProps) {
  const t = useTranslations('jobTable');
  const common = useTranslations('common');
  const [keyword, setKeyword] = useState(query.keyword);
  const [searchOpen, setSearchOpen] = useState(Boolean(query.keyword));
  useEffect(() => setKeyword(query.keyword), [query.keyword]);
  useEffect(() => {
    if (query.keyword) {
      setSearchOpen(true);
    }
  }, [query.keyword]);

  const [composing, setComposing] = useState(false);
  useEffect(() => {
    const search = keyword.trim();
    if (!search || search === query.keyword || composing) {
      return;
    }
    const timer = window.setTimeout(
      () => onQueryChange({keyword: search, page: 1}),
      300,
    );
    return () => window.clearTimeout(timer);
  }, [keyword, query.keyword, composing, onQueryChange]);

  const counts = statusCounts;
  const totalAll = JOB_STATUS_GROUPS.reduce(
    (sum, group) => sum + (counts[group] ?? 0),
    0,
  );
  const pills: StatPillItem[] = [
    {
      key: 'all',
      label: t('groups.all'),
      count: totalAll,
      dataTestId: `${testIdPrefix}-pill-all`,
    },
    ...JOB_STATUS_GROUPS.map((group) => ({
      key: group,
      label: t(`groups.${group}`),
      count: counts[group] ?? 0,
      variant: PILL_VARIANT[group],
      pulse: group === 'failed' && (counts.failed ?? 0) > 0,
      dataTestId: `${testIdPrefix}-pill-${group}`,
    })),
  ];

  const handleStatusGroup = (key: string) =>
    onQueryChange({
      statusGroup: key === 'all' ? '' : (key as SyncJobStatusGroup),
      page: 1,
    });

  const searchForm = (
    <form
      className={
        preset === 'task'
          ? 'studio-search-field w-36 shrink-0 sm:w-44 [--control-height-md:2rem]'
          : 'studio-search-field min-w-[160px] max-w-sm flex-1 [--control-height-md:2rem]'
      }
      onSubmit={(event) => {
        event.preventDefault();
        onQueryChange({keyword: keyword.trim(), page: 1});
      }}
    >
      <SearchField
        label={t('searchPlaceholder')}
        clearLabel={common('searchClear')}
        value={keyword}
        onValueChange={(value) => {
          setKeyword(value);
          if (!value.trim()) {
            onQueryChange({keyword: '', page: 1});
          }
        }}
        onCompositionStart={() => setComposing(true)}
        onCompositionEnd={() => setComposing(false)}
        placeholder={t('searchPlaceholder')}
        className='text-xs'
        data-testid={`${testIdPrefix}-search`}
        autoFocus={preset === 'task' && searchOpen}
      />
    </form>
  );

  const searchControl =
    preset === 'task' && !searchOpen ? (
      <Button
        type='button'
        variant='outline'
        size='sm'
        className='h-8 w-8 px-0'
        aria-label={t('searchPlaceholder')}
        data-testid={`${testIdPrefix}-search-toggle`}
        onClick={() => setSearchOpen(true)}
      >
        <Search className='size-3.5' />
      </Button>
    ) : (
      searchForm
    );

  const typeControl =
    preset === 'global' ? (
      <>
        <SegmentedControl
          label={t('columns.mode')}
          value={query.mode || 'all'}
          onValueChange={(value) =>
            onQueryChange({
              mode: value === 'streaming' || value === 'batch' ? value : '',
              page: 1,
            })
          }
          options={[
            {value: 'all', label: t('mode.all')},
            {value: 'streaming', label: t('mode.streaming')},
            {value: 'batch', label: t('mode.batch')},
          ]}
        />
        <SegmentedControl
          label={t('source.label')}
          value={query.source || 'all'}
          onValueChange={(value) =>
            onQueryChange({
              source: value === 'stx' || value === 'external' ? value : '',
              page: 1,
            })
          }
          options={[
            {value: 'all', label: t('source.all')},
            {value: 'stx', label: t('source.stx')},
            {value: 'external', label: t('source.external')},
          ]}
        />
      </>
    ) : null;

  const sortKeyLabels: Record<(typeof TIME_SORT_KEYS)[number], string> = {
    started_at: t('startedAt'),
    finished_at: t('finishedAt'),
    duration: t('duration'),
  };
  const sortMenu = (
    <DropdownMenu
      label={t('sortMenu.label')}
      icon={<ArrowDownWideNarrow className='size-4' aria-hidden />}
      items={TIME_SORT_KEYS.map((key) => ({
        label: sortKeyLabels[key],
        icon:
          query.sort === key ? (
            <Check className='size-4' aria-hidden />
          ) : (
            <span className='size-4' />
          ),
        onSelect: () => onQueryChange({sort: key, order: query.order, page: 1}),
      }))}
    />
  );

  if (preset === 'task') {
    return (
      <StatPillsBar
        items={pills}
        activeKey={query.statusGroup || 'all'}
        onChange={handleStatusGroup}
        label={t('columns.status')}
        singleRow
        className='min-h-10 shrink-0 gap-2 border-b border-border/60 px-2 py-1'
        actions={
          <>
            {typeControl}
            {searchControl}
            {sortMenu}
          </>
        }
      />
    );
  }

  return (
    <>
      <StatPillsBar
        items={pills}
        activeKey={query.statusGroup || 'all'}
        onChange={handleStatusGroup}
      />

      <div className='flex flex-wrap items-center gap-2'>
        {searchControl}
        {typeControl}
        {sortMenu}
      </div>
    </>
  );
}
