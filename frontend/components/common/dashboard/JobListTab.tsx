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
import type {
  SyncJobListSort,
  SyncJobStatusGroup,
} from '@/lib/services/sync';
import {
  DEFAULT_JOB_PAGE_SIZE,
  GlobalJobListHost,
  JOB_STATUS_GROUPS,
  type JobListQuery,
} from '@/components/common/sync/job-table';
import {environmentFilterToParam} from '../cluster/ClusterEnvironment';
import type {DashboardQuery} from './use-dashboard-query';

const DEFAULT_SORT: SyncJobListSort = 'started_at';
const VALID_SORTS: readonly string[] = [
  'attention',
  'started_at',
  'created_at',
  'rate',
  'read_rate',
  'write_rate',
  'read_total',
  'write_total',
];

export function JobListTab({
  query,
  update,
  clusterNames,
}: {
  query: DashboardQuery;
  update: (
    patch: Partial<Record<keyof DashboardQuery, string | number | undefined>>,
  ) => void;
  clusterNames: Map<number, string>;
}) {
  const jobQuery = useMemo<JobListQuery>(
    () => ({
      statusGroup: (JOB_STATUS_GROUPS as readonly string[]).includes(
        query.status,
      )
        ? (query.status as SyncJobStatusGroup)
        : '',
      mode:
        query.mode === 'streaming' || query.mode === 'batch' ? query.mode : '',
      source:
        query.source === 'stx' || query.source === 'external'
          ? query.source
          : '',
      keyword: query.q,
      environment: environmentFilterToParam(query.environment),
      clusterId: query.clusterId,
      sort: VALID_SORTS.includes(query.sort)
        ? (query.sort as SyncJobListSort)
        : DEFAULT_SORT,
      order:
        query.order === 'asc' || query.order === 'desc' ? query.order : 'desc',
      activeRange:
        query.start || query.listRange === 'all' ? '' : query.listRange,
      activeFrom: query.start,
      activeTo: query.end,
      page: query.page,
      pageSize: query.pageSize ?? DEFAULT_JOB_PAGE_SIZE,
    }),
    [query],
  );

  const onQueryChange = useCallback(
    (patch: Partial<JobListQuery>) => {
      const urlPatch: Partial<
        Record<keyof DashboardQuery, string | number | undefined>
      > = {};
      if (patch.statusGroup !== undefined) {
        urlPatch.status = patch.statusGroup || undefined;
      }
      if (patch.mode !== undefined) {
        urlPatch.mode = patch.mode || undefined;
      }
      if (patch.source !== undefined) {
        urlPatch.source = patch.source || undefined;
      }
      if (patch.keyword !== undefined) {
        urlPatch.q = patch.keyword || undefined;
      }
      if (patch.clusterId !== undefined) {
        urlPatch.clusterId = patch.clusterId;
      }
      if (patch.sort !== undefined) {
        urlPatch.sort = patch.sort;
      }
      if (patch.order !== undefined) {
        urlPatch.order = patch.order;
      }
      if (patch.page !== undefined) {
        urlPatch.page = patch.page;
      }
      if (patch.pageSize !== undefined) {
        urlPatch.pageSize = patch.pageSize;
      }
      update(urlPatch);
    },
    [update],
  );

  return (
    <GlobalJobListHost
      query={jobQuery}
      onQueryChange={onQueryChange}
      clusterNames={clusterNames}
      enableDeepLinkJob
      testIdPrefix='home-job'
      containerTestId='home-job-list'
    />
  );
}
