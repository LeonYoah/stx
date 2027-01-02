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

import type {ReactNode} from 'react';
import type {useFormatter, useTranslations} from 'next-intl';
import type {NotificationRecipientUser} from '@/lib/services/monitoring';
import type {
  SyncJobListSort,
  SyncJobSparklines,
  SyncJobStatusGroup,
  SyncJobSummary,
} from '@/lib/services/sync';
import type {JobDetailTab} from '../job-detail/types';

export type JobTablePreset = 'global' | 'task';

export type JobColumnId =
  | 'select'
  | 'job'
  | 'cluster'
  | 'run'
  | 'status'
  | 'initiator'
  | 'rates'
  | 'totals'
  | 'cdc'
  | 'timeline'
  | 'actions';

export type JobTableScope =
  | {kind: 'all'}
  | {kind: 'task'; taskId: number};

export interface JobListQuery {
  statusGroup: SyncJobStatusGroup | '';
  mode: 'streaming' | 'batch' | '';
  source?: 'stx' | 'external' | '';
  keyword: string;
  environment?: string;
  clusterId?: number;
  taskId?: number;
  sort: SyncJobListSort;
  order: 'asc' | 'desc';
  activeRange?: string;
  activeFrom?: number;
  activeTo?: number;
  page: number;
  pageSize?: number;
}

export type JobRowAction =
  | 'stop'
  | 'savepointStop'
  | 'forceStop'
  | 'recover'
  | 'delete';

export interface JobActorContext {
  isAdmin: boolean;
  isOwner: boolean;
  canRun: boolean;
  currentUserId?: number;
  disableRecover: boolean;
}

export type JobTableTranslator = ReturnType<typeof useTranslations>;

export interface JobTableContext {
  preset: JobTablePreset;
  query: JobListQuery;
  items: SyncJobSummary[];
  updatedAt: number | null;
  sparklines: SyncJobSparklines | null;
  clusterNames?: Map<number, string>;
  actorOf: (job: SyncJobSummary) => JobActorContext;
  initiatorUsers: NotificationRecipientUser[];
  currentUserId?: number;
  currentUsername?: string;
  selection?: {ids: Set<number>; onChange: (ids: Set<number>) => void};
  t: JobTableTranslator;
  format: ReturnType<typeof useFormatter>;
  onRowActivate: (job: SyncJobSummary) => void;
  onOpenDetail: (job: SyncJobSummary, tab?: JobDetailTab) => void;
  onAction: (action: JobRowAction, job: SyncJobSummary) => void;
  testIdPrefix: string;
}

export interface JobColumnDef {
  id: JobColumnId;
  header: (ctx: JobTableContext) => ReactNode;
  sortKey?: SyncJobListSort;
  sortKeys?: SyncJobListSort[];
  align?: 'start' | 'end';
  minWidth?: number;
  width?: number;
  presets: JobTablePreset[];
  visibleWhen?: (items: SyncJobSummary[], ctx: JobTableContext) => boolean;
  cell: (job: SyncJobSummary, ctx: JobTableContext) => ReactNode;
}

export const JOB_STATUS_GROUPS: SyncJobStatusGroup[] = [
  'failed',
  'running',
  'pending',
  'stopping',
  'canceled',
  'finished',
];

export const DEFAULT_JOB_PAGE_SIZE = 50;
export const JOB_PAGE_SIZE_OPTIONS = [10, 20, 50, 100] as const;

export function parseJobPageSize(
  raw: string | number | null | undefined,
): number {
  const value = typeof raw === 'number' ? raw : Number(raw);
  return (JOB_PAGE_SIZE_OPTIONS as readonly number[]).includes(value)
    ? value
    : DEFAULT_JOB_PAGE_SIZE;
}

export const DEFAULT_JOB_LIST_QUERY: JobListQuery = {
  statusGroup: '',
  mode: '',
  keyword: '',
  clusterId: undefined,
  sort: 'started_at',
  order: 'desc',
  page: 1,
  pageSize: DEFAULT_JOB_PAGE_SIZE,
};
