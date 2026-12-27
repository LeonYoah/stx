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

import {useCallback, useEffect, useMemo, useState} from 'react';
import {useTranslations} from 'next-intl';
import {AnimatedRefreshCwIcon as RefreshCw} from '@/components/icons/animated';
import {
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
} from '@/components/arc/tabs/tabs';
import {WorkspaceHeader} from '@/components/common/layout';
import {ArcDateRangePicker} from '@/components/common/layout/ArcDateRangePicker';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {Combobox} from '@/components/arc/combobox/combobox';
import {Button} from '@/components/arc/button/button';
import {EmptyState} from '@/components/arc/empty-state/empty-state';
import {CircleAlert} from 'lucide-react';
import services from '@/lib/services';
import {getClusterCapabilitiesFromCluster} from '@/lib/cluster-capabilities';
import {HomeService, type HomeAttentionItem} from '@/lib/services/dashboard';
import {formatTimeTz} from '@/lib/timezone';
import {cn} from '@/lib/utils';
import {
  EnvironmentBadge,
  EnvironmentFilterSelect,
  environmentFilterToParam,
  normalizeEnvironment,
  type EnvironmentFilterValue,
} from '../cluster/ClusterEnvironment';
import {AttentionStrip} from './AttentionStrip';
import {ClusterTab} from './ClusterTab';
import {DashboardKpiRow} from './DashboardKpiRow';
import {HostsTab} from './HostsTab';
import {JobListTab} from './JobListTab';
import {JobsTab} from './JobsTab';
import {PlatformTab} from './PlatformTab';
import {jobWorkbenchHref} from '@/components/common/sync/job-table';
import {
  HOME_RANGES,
  MAX_CUSTOM_WINDOW_MS,
  type DashboardQuery,
  type HomeTab,
  useDashboardQuery,
} from './use-dashboard-query';
import {usePolledResource} from './use-polled-resource';

const SUMMARY_POLL_MS = 30_000;

interface DashboardClusterOption {
  id: number;
  name: string;
  environment?: string;
}

function matchesEnvironmentFilter(
  environment: string | undefined,
  filter: EnvironmentFilterValue,
): boolean {
  if (filter === 'all') {
    return true;
  }
  return (normalizeEnvironment(environment) || 'unset') === filter;
}

export function HomeDashboard() {
  const t = useTranslations('dashboard.home');
  const {query, update} = useDashboardQuery();
  const [clusters, setClusters] = useState<DashboardClusterOption[]>([]);
  const [clustersLoaded, setClustersLoaded] = useState(false);
  const [rangeTrimmed, setRangeTrimmed] = useState(false);

  useEffect(() => {
    let disposed = false;
    services.cluster.getClustersSafe({current: 1, size: 100}).then((result) => {
      if (!disposed) {
        if (result.success && result.data) {
          setClusters(
            result.data.clusters
              .filter(
                (item) =>
                  !getClusterCapabilitiesFromCluster(item).isEphemeralApp,
              )
              .map((item) => ({
                id: item.id,
                name: item.name,
                environment: item.environment,
              })),
          );
          setClustersLoaded(true);
        }
      }
    });
    return () => {
      disposed = true;
    };
  }, []);

  const envFilter = query.environment ?? 'all';
  const envParam = environmentFilterToParam(envFilter);

  const filteredClusters = useMemo(
    () =>
      clusters.filter((item) =>
        matchesEnvironmentFilter(item.environment, envFilter),
      ),
    [clusters, envFilter],
  );

  const clusterNames = useMemo(
    () => new Map(clusters.map((item) => [item.id, item.name])),
    [clusters],
  );

  const selectedCluster = useMemo(
    () =>
      query.clusterId
        ? clusters.find((item) => item.id === query.clusterId)
        : undefined,
    [clusters, query.clusterId],
  );

  const envMismatch =
    clustersLoaded &&
    envFilter !== 'all' &&
    query.clusterId !== undefined &&
    !filteredClusters.some((item) => item.id === query.clusterId);

  const envEmpty =
    clustersLoaded &&
    envFilter !== 'all' &&
    query.clusterId === undefined &&
    filteredClusters.length === 0;

  const summary = usePolledResource(
    JSON.stringify([
      'summary',
      envParam ?? 'all',
      query.clusterId ?? 'all',
    ]),
    () =>
      HomeService.getSummary({
        cluster_id: query.clusterId,
        environment: envParam,
      }),
    SUMMARY_POLL_MS,
  );

  const volume = usePolledResource(
    JSON.stringify([
      'volume',
      envParam ?? 'all',
      query.clusterId ?? 'all',
      query.range,
      query.start,
      query.end,
    ]),
    () =>
      HomeService.getVolume({
        cluster_id: query.clusterId,
        environment: envParam,
        ...(query.start && query.end
          ? {start: query.start, end: query.end}
          : {range: query.range}),
      }),
    query.start ? 0 : SUMMARY_POLL_MS,
  );

  const buildHref = useCallback(
    (patch: Record<string, string>) => {
      const next = new URLSearchParams();
      if (envParam) {
        next.set('env', envParam);
      }
      if (query.clusterId) {
        next.set('cluster', String(query.clusterId));
      }
      for (const [key, value] of Object.entries(patch)) {
        next.set(key, value);
      }
      return `/dashboard?${next.toString()}`;
    },
    [envParam, query.clusterId],
  );

  const handleEnvironmentChange = useCallback(
    (nextEnv: EnvironmentFilterValue) => {
      const nextParam = environmentFilterToParam(nextEnv);
      const keepCluster =
        query.clusterId !== undefined &&
        (!clustersLoaded ||
          clusters.some(
            (item) =>
              item.id === query.clusterId &&
              matchesEnvironmentFilter(item.environment, nextEnv),
          ));
      update({
        environment: nextParam,
        ...(query.clusterId !== undefined && !keepCluster
          ? {clusterId: undefined}
          : {}),
        page: 1,
      });
    },
    [clusters, clustersLoaded, query.clusterId, update],
  );

  const partial = summary.data?.partial_errors ?? [];
  const scopeValue = query.clusterId ? String(query.clusterId) : 'all';
  const isListTab = query.tab === 'list';
  const filteredClusterIds = useMemo(
    () => new Set(filteredClusters.map((item) => item.id)),
    [filteredClusters],
  );

  return (
    <div className='flex flex-col gap-4 pb-28' data-testid='home-dashboard'>
      <WorkspaceHeader
        iconKey='dashboard'
        title={t('title')}
        actions={
          <div className='flex flex-wrap items-center gap-2'>
            {summary.updatedAt ? (
              <span className='hidden whitespace-nowrap text-xs tabular-nums text-muted-foreground xl:inline'>
                {t('updatedAt', {time: formatTimeTz(summary.updatedAt)})}
              </span>
            ) : null}
            <SegmentedControl
              label={t('clusterTab.range.label')}
              value={
                query.start
                  ? ''
                  : isListTab
                    ? query.listRange === 'all'
                      ? ''
                      : query.listRange
                    : query.range
              }
              onValueChange={(value) => {
                setRangeTrimmed(false);
                if (isListTab) {
                  update({
                    listRange: value as DashboardQuery['listRange'],
                    start: undefined,
                    end: undefined,
                  });
                } else {
                  update({
                    range: value === '1h' ? undefined : value,
                    start: undefined,
                    end: undefined,
                  });
                }
              }}
              options={HOME_RANGES.map((value) => ({
                value,
                label: t(`clusterTab.range.${value}`),
              }))}
            />
            <ArcDateRangePicker
              value={
                query.start && query.end
                  ? {start: new Date(query.start), end: new Date(query.end)}
                  : null
              }
              onChange={(picked) => {
                const end = picked.end.getTime();
                const start = picked.start.getTime();
                setRangeTrimmed(start < end - MAX_CUSTOM_WINDOW_MS);
                update({
                  start: Math.max(start, end - MAX_CUSTOM_WINDOW_MS),
                  end,
                });
              }}
              label={t('clusterTab.range.custom')}
              placeholder={t('clusterTab.range.custom')}
              withTime
            />
            <Button
              type='button'
              variant='secondary'
              size='sm'
              onClick={summary.reload}
              disabled={summary.refreshing}
            >
              <RefreshCw
                className={cn(
                  'size-3.5',
                  summary.refreshing && 'animate-spin',
                )}
                aria-hidden
              />
              {t('refresh')}
            </Button>
          </div>
        }
      />

      <div className='flex flex-wrap items-center gap-2'>
        <EnvironmentFilterSelect
          value={envFilter}
          onValueChange={handleEnvironmentChange}
          ariaLabel={t('envFilter')}
          dataTestId='home-env-filter'
        />
        <div className='[&_label]:sr-only'>
          <Combobox
            label={t('scope.label')}
            placeholder={t('scope.label')}
            emptyMessage={t('scope.empty')}
            className='min-w-52'
            options={[
              {value: 'all', label: t('scope.all')},
              ...filteredClusters.map((item) => ({
                value: String(item.id),
                label: item.name,
              })),
              ...(query.clusterId && !filteredClusterIds.has(query.clusterId)
                ? [
                    {
                      value: String(query.clusterId),
                      label:
                        clusterNames.get(query.clusterId) ??
                        t('scope.clusterFallback', {
                          id: query.clusterId,
                        }),
                    },
                  ]
                : []),
            ]}
            value={scopeValue}
            onValueChange={(value) =>
              update({
                clusterId:
                  value === 'all' || value === '' ? undefined : value,
                page: 1,
              })
            }
            data-testid='home-scope'
          />
        </div>
        {selectedCluster ? (
          <EnvironmentBadge
            environment={selectedCluster.environment}
            className='shrink-0'
          />
        ) : null}
        {envFilter !== 'all' ? (
          <Button
            type='button'
            variant='ghost'
            size='sm'
            onClick={() => update({environment: undefined, page: 1})}
            data-testid='home-clear-env'
          >
            {t('clearEnvFilter')}
          </Button>
        ) : null}
      </div>

      {rangeTrimmed ? (
        <p
          className='text-xs text-[var(--warning)]'
          role='status'
          aria-live='polite'
          data-testid='home-range-trimmed'
        >
          {t('clusterTab.range.trimmed')}
        </p>
      ) : null}

      {envMismatch ? (
        <div
          className='rounded-xl border border-border/70 bg-card px-4 py-10'
          data-testid='home-env-mismatch'
        >
          <EmptyState
            title={t('envMismatchTitle')}
            description={t('envMismatchDesc')}
            action={
              <div className='flex flex-wrap items-center justify-center gap-2'>
                <Button
                  type='button'
                  size='sm'
                  variant='secondary'
                  onClick={() => update({environment: undefined, page: 1})}
                >
                  {t('clearEnvFilter')}
                </Button>
                <Button
                  type='button'
                  size='sm'
                  variant='ghost'
                  onClick={() => update({clusterId: undefined, page: 1})}
                >
                  {t('scope.all')}
                </Button>
              </div>
            }
          />
        </div>
      ) : (
        <>
          {summary.error && !summary.data ? (
            <div
              className='flex flex-col gap-3 rounded-lg border border-destructive/30 bg-destructive/5 px-4 py-3 sm:flex-row sm:items-center sm:justify-between'
              role='alert'
              data-testid='home-summary-error'
            >
              <div className='flex min-w-0 items-start gap-2.5'>
                <CircleAlert
                  className='mt-0.5 size-4 shrink-0 text-destructive'
                  aria-hidden
                />
                <div className='min-w-0 space-y-0.5'>
                  <p className='text-sm font-medium text-destructive'>
                    {t('loadError')}
                  </p>
                  <p className='text-xs text-muted-foreground'>
                    {t('loadErrorHint')}
                  </p>
                </div>
              </div>
              <Button
                type='button'
                variant='secondary'
                size='sm'
                onClick={summary.reload}
                disabled={summary.loading || summary.refreshing}
                className='shrink-0'
                data-testid='home-summary-retry'
              >
                <RefreshCw
                  className={cn(
                    'size-3.5',
                    (summary.loading || summary.refreshing) && 'animate-spin',
                  )}
                  aria-hidden
                />
                {t('retry')}
              </Button>
            </div>
          ) : null}
          {partial.length > 0 ? (
            <p
              className='rounded-lg border border-[color-mix(in_oklab,var(--warning)_30%,transparent)] bg-[color-mix(in_oklab,var(--warning)_8%,transparent)] px-3 py-1.5 text-xs text-[var(--warning)]'
              role='status'
            >
              {t('partial', {
                blocks: partial.map((block) => t(`blocks.${block}`)).join(' / '),
              })}
            </p>
          ) : null}

          {envEmpty ? (
            <div
              className='rounded-xl border border-border/70 bg-card px-4 py-10'
              data-testid='home-env-empty'
            >
              <EmptyState
                title={t('envEmptyTitle')}
                description={t('envEmptyDesc')}
                action={
                  <Button
                    type='button'
                    size='sm'
                    variant='secondary'
                    onClick={() => update({environment: undefined, page: 1})}
                  >
                    {t('clearEnvFilter')}
                  </Button>
                }
              />
            </div>
          ) : null}

          <DashboardKpiRow
            summary={summary.data}
            volume={volume.data}
            loading={summary.loading}
            buildHref={buildHref}
          />
          <AttentionStrip
            items={summary.data?.attention ?? []}
            clusterId={query.clusterId}
            jobHref={(item: HomeAttentionItem) =>
              item.task_id === 0
                ? `/dashboard?tab=list&job=${item.job_id}`
                : jobWorkbenchHref({task_id: item.task_id, job_id: item.job_id})
            }
          />

          <Tabs
            value={query.tab}
            onValueChange={(value) => update({tab: value as HomeTab})}
            className='flex flex-col gap-3'
          >
            <div className='flex min-w-0 items-center justify-between gap-2'>
              <div className='flex min-w-0 flex-1 overflow-x-auto [mask-image:linear-gradient(to_right,black_calc(100%-24px),transparent)] sm:[mask-image:none]'>
                <TabsList aria-label={t('title')} className='shrink-0'>
                  <TabsTrigger value='cluster'>{t('tabs.cluster')}</TabsTrigger>
                  <TabsTrigger value='jobs'>{t('tabs.jobs')}</TabsTrigger>
                  <TabsTrigger value='hosts'>{t('tabs.hosts')}</TabsTrigger>
                  <TabsTrigger value='platform'>{t('tabs.platform')}</TabsTrigger>
                  <TabsTrigger value='list'>{t('tabs.list')}</TabsTrigger>
                </TabsList>
              </div>
              {isListTab && (query.listRange !== 'all' || query.start) ? (
                <Button
                  type='button'
                  variant='ghost'
                  size='sm'
                  className='shrink-0'
                  onClick={() => {
                    setRangeTrimmed(false);
                    update({
                      listRange: 'all',
                      start: undefined,
                      end: undefined,
                    });
                  }}
                  data-testid='home-list-range-all'
                >
                  {t('clusterTab.range.all')}
                </Button>
              ) : null}
            </div>
            <TabsContent value='cluster'>
              <ClusterTab query={query} update={update} />
            </TabsContent>
            <TabsContent value='jobs'>
              <JobsTab query={query} />
            </TabsContent>
            <TabsContent value='hosts'>
              <HostsTab query={query} update={update} />
            </TabsContent>
            <TabsContent value='platform'>
              <PlatformTab query={query} />
            </TabsContent>
            <TabsContent value='list'>
              <JobListTab
                query={query}
                update={update}
                clusterNames={clusterNames}
              />
            </TabsContent>
          </Tabs>
        </>
      )}
    </div>
  );
}
