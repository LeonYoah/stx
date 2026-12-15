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

import {useEffect, useMemo, useRef, useState} from 'react';
import services from '@/lib/services';
import type {
  SyncJobInstance,
  SyncJobListData,
  SyncJobListParams,
  SyncJobListSort,
  SyncJobStatusGroup,
  SyncJobSummary,
} from '@/lib/services/sync';
import {usePolledResource} from '../../dashboard/use-polled-resource';
import {
  getDisplayJobLifecycleStatus,
  isJobLifecycleActive,
} from '../sync-studio-utils';
import type {JobListQuery, JobTableScope} from './types';

export function resolveJobListSort(
  query: Pick<JobListQuery, 'sort' | 'statusGroup'>,
): SyncJobListSort {
  if (query.sort === 'cdc_delay' && query.statusGroup !== 'running') {
    return 'started_at';
  }
  return query.sort;
}

export function buildJobListParams(
  scope: JobTableScope,
  query: JobListQuery,
  pageSize: number,
): SyncJobListParams {
  const params: SyncJobListParams = {
    current: query.page,
    size: pageSize,
    status_group: query.statusGroup || undefined,
    keyword: query.keyword || undefined,
    sort: resolveJobListSort(query),
    order: query.order,
    with_counts: 1,
    with_live: 1,
  };
  if (query.activeFrom && query.activeTo) {
    params.start = query.activeFrom;
    params.end = query.activeTo;
  } else if (query.activeRange) {
    params.range = query.activeRange;
  }
  if (scope.kind === 'all') {
    params.mode = query.mode || undefined;
    params.source = query.source || undefined;
    params.cluster_id = query.clusterId;
  } else {
    params.task_id = scope.taskId;
  }
  return params;
}

export interface UseJobListOptions {
  scope: JobTableScope;
  query: JobListQuery;
  pageSize: number;
  pollMs: number;
  activePollMs?: number;
  refreshKey?: number | string;
  pinnedJobId?: number;
  overlay?: SyncJobSummary[];
  enabled?: boolean;
}

export interface UseJobListResult {
  items: SyncJobSummary[];
  total: number;
  statusCounts: Partial<Record<SyncJobStatusGroup, number>>;
  loading: boolean;
  refreshing: boolean;
  error: string | null;
  updatedAt: number | null;
  reload: () => void;
}

export function useJobList({
  scope,
  query,
  pageSize,
  pollMs,
  activePollMs,
  refreshKey,
  pinnedJobId,
  overlay,
  enabled = true,
}: UseJobListOptions): UseJobListResult {
  const params = buildJobListParams(scope, query, pageSize);
  const listKey = `${scope.kind}:${scope.kind === 'task' ? scope.taskId : 0}:${JSON.stringify(params)}`;
  const paramsRef = useRef(params);
  paramsRef.current = params;

  const itemsRef = useRef<SyncJobSummary[]>([]);
  const hasActive = itemsRef.current.some((job) =>
    isJobLifecycleActive(getDisplayJobLifecycleStatus(job)),
  );
  const intervalMs =
    hasActive && activePollMs !== undefined ? activePollMs : pollMs;

  const list = usePolledResource<SyncJobListData>(
    listKey,
    () => services.sync.listJobs(paramsRef.current),
    intervalMs,
    enabled,
  );
  const items = useMemo(() => list.data?.items ?? [], [list.data]);
  itemsRef.current = items;

  const {reload: reloadList} = list;
  const refreshKeyRef = useRef(refreshKey);
  useEffect(() => {
    if (refreshKeyRef.current === refreshKey) {
      return;
    }
    refreshKeyRef.current = refreshKey;
    reloadList();
  }, [refreshKey, reloadList]);

  const [pinned, setPinned] = useState<SyncJobInstance | null>(null);
  const wantPinned = Boolean(
    pinnedJobId &&
    query.page === 1 &&
    query.statusGroup === '' &&
    query.keyword === '' &&
    list.data !== null &&
    !items.some((job) => job.id === pinnedJobId),
  );
  useEffect(() => {
    if (!wantPinned || pinnedJobId === undefined) {
      setPinned(null);
      return;
    }
    let disposed = false;
    services.sync
      .getJob(pinnedJobId)
      .then((job) => {
        if (!disposed) {
          setPinned(job);
        }
      })
      .catch(() => {
        if (!disposed) {
          setPinned(null);
        }
      });
    return () => {
      disposed = true;
    };
  }, [wantPinned, pinnedJobId]);

  const merged = useMemo(() => {
    const base = pinned
      ? [pinned, ...items.filter((job) => job.id !== pinned.id)]
      : items;
    if (!overlay || overlay.length === 0) {
      return base;
    }
    const overlayById = new Map(overlay.map((job) => [job.id, job]));
    return base.map((row) => {
      const fresh = overlayById.get(row.id);
      if (!fresh) {
        return row;
      }
      const rowMs = Date.parse(row.updated_at ?? '');
      const freshMs = Date.parse(fresh.updated_at ?? '');
      if (
        Number.isFinite(freshMs) &&
        (!Number.isFinite(rowMs) || freshMs > rowMs)
      ) {
        return {...fresh, live: row.live, task_name: row.task_name};
      }
      return row;
    });
  }, [items, pinned, overlay]);

  return {
    items: enabled ? merged : [],
    total: enabled ? (list.data?.total ?? 0) : 0,
    statusCounts: enabled ? (list.data?.status_counts ?? {}) : {},
    loading: enabled ? list.loading : false,
    refreshing: enabled ? list.refreshing : false,
    error: enabled ? list.error : null,
    updatedAt: enabled ? list.updatedAt : null,
    reload: reloadList,
  };
}
