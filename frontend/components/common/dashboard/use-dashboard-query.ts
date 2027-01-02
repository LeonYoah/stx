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

import {useCallback, useMemo} from 'react';
import {usePathname, useRouter, useSearchParams} from 'next/navigation';
import {
  normalizeFocusMetric,
  normalizeNodeParam,
  parsePositiveIntId,
  type DashboardFocusMetric,
} from '@/lib/observability-links';
import type {EnvironmentFilterValue} from '@/components/common/cluster/ClusterEnvironment';
import {
  DEFAULT_JOB_PAGE_SIZE,
  parseJobPageSize,
} from '@/components/common/sync/job-table';

export type HomeTab = 'cluster' | 'jobs' | 'hosts' | 'platform' | 'list';

export const HOME_RANGES = ['15m', '1h', '6h', '24h', '7d', '30d', '90d', '1y'] as const;
export type HomeRange = (typeof HOME_RANGES)[number];

const HOME_TABS: HomeTab[] = ['cluster', 'jobs', 'hosts', 'platform', 'list'];
const ENV_FILTERS: readonly EnvironmentFilterValue[] = ['prod', 'test', 'dev'];

export const DEFAULT_HOME_TAB: HomeTab = 'cluster';

export interface DashboardQuery {
  tab: HomeTab;
  environment?: EnvironmentFilterValue;
  clusterId: number | undefined;
  node?: string;
  host?: string;
  focus?: DashboardFocusMetric | '';
  status: string;
  mode: string;
  source: string;
  q: string;
  sort: string;
  order: 'asc' | 'desc' | '';
  page: number;
  pageSize?: number;
  range: HomeRange;
  listRange: 'all' | HomeRange;
  start: number | undefined;
  end: number | undefined;
}

function parseEnvironmentFilter(raw: string | null): EnvironmentFilterValue {
  const normalized = (raw ?? '').trim().toLowerCase();
  if ((ENV_FILTERS as readonly string[]).includes(normalized)) {
    return normalized as EnvironmentFilterValue;
  }
  return 'all';
}

export function useDashboardQuery() {
  const router = useRouter();
  const pathname = usePathname();
  const searchParams = useSearchParams();

  const query = useMemo<DashboardQuery>(() => {
    const tab = searchParams.get('tab') as HomeTab | null;
    const clusterId = parsePositiveIntId(
      searchParams.get('cluster') ?? searchParams.get('cluster_id'),
    );
    const page = Number(searchParams.get('page'));
    const order = searchParams.get('order');
    const rawRange = searchParams.get('range');
    const isPreset = (HOME_RANGES as readonly string[]).includes(
      rawRange ?? '',
    );
    return {
      tab: tab && HOME_TABS.includes(tab) ? tab : DEFAULT_HOME_TAB,
      environment: parseEnvironmentFilter(searchParams.get('env')),
      clusterId,
      node: normalizeNodeParam(searchParams.get('node')),
      host: (searchParams.get('host') ?? '').trim(),
      focus: normalizeFocusMetric(searchParams.get('focus')),
      status: searchParams.get('status') ?? '',
      mode: searchParams.get('mode') ?? '',
      source: searchParams.get('source') ?? '',
      q: searchParams.get('q') ?? '',
      sort: searchParams.get('sort') ?? '',
      order: order === 'asc' || order === 'desc' ? order : '',
      page: Number.isInteger(page) && page > 1 ? page : 1,
      pageSize: parseJobPageSize(searchParams.get('page_size')),
      range: isPreset ? (rawRange as HomeRange) : '1h',
      listRange: rawRange === 'all' ? 'all' : isPreset ? (rawRange as HomeRange) : 'all',
      ...customWindow(searchParams.get('start'), searchParams.get('end')),
    };
  }, [searchParams]);

  const update = useCallback(
    (
      patch: Partial<Record<keyof DashboardQuery, string | number | undefined>>,
    ) => {
      const next = new URLSearchParams(searchParams.toString());
      const keyMap: Record<keyof DashboardQuery, string> = {
        tab: 'tab',
        environment: 'env',
        clusterId: 'cluster',
        node: 'node',
        host: 'host',
        focus: 'focus',
        status: 'status',
        mode: 'mode',
        source: 'source',
        q: 'q',
        sort: 'sort',
        order: 'order',
        page: 'page',
        pageSize: 'page_size',
        range: 'range',
        listRange: 'range',
        start: 'start',
        end: 'end',
      };
      for (const [field, value] of Object.entries(patch)) {
        const name = keyMap[field as keyof DashboardQuery];
        if (field === 'clusterId') {
          next.delete('cluster_id');
        }
        if (
          value === undefined ||
          value === '' ||
          (field === 'environment' && value === 'all') ||
          (field === 'page' && Number(value) <= 1) ||
          (field === 'pageSize' &&
            parseJobPageSize(value) === DEFAULT_JOB_PAGE_SIZE) ||
          (field === 'node' && normalizeNodeParam(String(value)) === '')
        ) {
          next.delete(name);
        } else {
          next.set(name, String(value));
        }
      }
      const search = next.toString();
      router.replace(search ? `${pathname}?${search}` : pathname, {
        scroll: false,
      });
    },
    [pathname, router, searchParams],
  );

  return {query, update};
}

export {MAX_CUSTOM_WINDOW_MS} from '@/lib/time-window';

function customWindow(
  startRaw: string | null,
  endRaw: string | null,
): {start: number | undefined; end: number | undefined} {
  const start = Number(startRaw);
  const end = Number(endRaw);
  if (
    Number.isInteger(start) &&
    Number.isInteger(end) &&
    start > 0 &&
    end > start
  ) {
    return {start, end};
  }
  return {start: undefined, end: undefined};
}
