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
import {RefreshCw} from 'lucide-react';
import {
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
} from '@/components/arc/tabs/tabs';
import {STXMark} from '@/components/icons/logo';
import {WorkspaceHeader} from '@/components/common/layout';
import {ArcDateRangePicker} from '@/components/common/layout/ArcDateRangePicker';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {Combobox} from '@/components/arc/combobox/combobox';
import {Button} from '@/components/ui/button';
import services from '@/lib/services';
import {getClusterCapabilitiesFromCluster} from '@/lib/cluster-capabilities';
import {HomeService, type HomeAttentionItem} from '@/lib/services/dashboard';
import {HostType} from '@/lib/services/host/types';
import {formatTimeTz} from '@/lib/timezone';
import {cn} from '@/lib/utils';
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

export function HomeDashboard() {
  const t = useTranslations('dashboard.home');
  const {query, update} = useDashboardQuery();
  const [clusters, setClusters] = useState<{id: number; name: string}[]>([]);
  const [hasBareMetalHosts, setHasBareMetalHosts] = useState<boolean | null>(
    null,
  );
  const [rangeTrimmed, setRangeTrimmed] = useState(false);

  useEffect(() => {
    let disposed = false;
    services.cluster.getClustersSafe({current: 1, size: 100}).then((result) => {
      if (!disposed && result.success && result.data) {
        setClusters(
          result.data.clusters
            .filter(
              (item) =>
                !getClusterCapabilitiesFromCluster(item).isEphemeralApp,
            )
            .map((item) => ({id: item.id, name: item.name})),
        );
      }
    });
    const fetchHosts = services.host?.getHostsSafe;
    if (typeof fetchHosts === 'function') {
      fetchHosts.call(services.host, {current: 1, size: 100}).then((result) => {
        if (disposed) {
          return;
        }
        if (!result.success) {
          setHasBareMetalHosts(true);
          return;
        }
        const hostList = result.data?.hosts ?? [];
        setHasBareMetalHosts(
          hostList.length === 0 ||
            hostList.some((item) => item.host_type !== HostType.KUBERNETES),
        );
      });
    } else {
      setHasBareMetalHosts(true);
    }
    return () => {
      disposed = true;
    };
  }, []);

  useEffect(() => {
    if (hasBareMetalHosts === false && query.tab === 'hosts') {
      update({tab: 'cluster'});
    }
  }, [hasBareMetalHosts, query.tab, update]);

  const showHostsTab =
    hasBareMetalHosts === true ||
    (hasBareMetalHosts === null && query.tab === 'hosts');
  const clusterNames = useMemo(
    () => new Map(clusters.map((item) => [item.id, item.name])),
    [clusters],
  );

  const summary = usePolledResource(
    String(query.clusterId ?? 'all'),
    () => HomeService.getSummary({cluster_id: query.clusterId}),
    SUMMARY_POLL_MS,
  );

  const volume = usePolledResource(
    JSON.stringify([
      'volume',
      query.clusterId ?? 'all',
      query.range,
      query.start,
      query.end,
    ]),
    () =>
      HomeService.getVolume({
        cluster_id: query.clusterId,
        ...(query.start && query.end
          ? {start: query.start, end: query.end}
          : {range: query.range}),
      }),
    query.start ? 0 : SUMMARY_POLL_MS,
  );

  const buildHref = useCallback(
    (patch: Record<string, string>) => {
      const next = new URLSearchParams();
      if (query.clusterId) {
        next.set('cluster', String(query.clusterId));
      }
      for (const [key, value] of Object.entries(patch)) {
        next.set(key, value);
      }
      return `/dashboard?${next.toString()}`;
    },
    [query.clusterId],
  );

  const partial = summary.data?.partial_errors ?? [];
  const scopeValue = query.clusterId ? String(query.clusterId) : 'all';

  return (
    <div className='flex flex-col gap-4 pb-28' data-testid='home-dashboard'>
      <WorkspaceHeader
        icon={<STXMark className='size-8 object-contain' />}
        iconTint={false}
        title={t('title')}
        actions={
          <div className='flex flex-wrap items-center gap-2'>
            {summary.updatedAt ? (
              <span className='hidden whitespace-nowrap text-xs text-muted-foreground sm:inline'>
                {t('updatedAt', {time: formatTimeTz(summary.updatedAt)})}
              </span>
            ) : null}
            {(() => {
              const isListTab = query.tab === 'list';
              return (
                <>
                  <SegmentedControl
                    label={t('clusterTab.range.label')}
                    value={
                      query.start ? '' : isListTab ? query.listRange : query.range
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
                    options={[
                      ...(isListTab
                        ? [{value: 'all', label: t('clusterTab.range.all')}]
                        : []),
                      ...HOME_RANGES.map((value) => ({
                        value,
                        label: t(`clusterTab.range.${value}`),
                      })),
                    ]}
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
                  {rangeTrimmed ? (
                    <span className='whitespace-nowrap text-xs text-warning'>
                      {t('clusterTab.range.trimmed')}
                    </span>
                  ) : null}
                </>
              );
            })()}
            <div className='[&_label]:sr-only'>
              <Combobox
                label={t('scope.label')}
                placeholder={t('scope.label')}
                emptyMessage={t('scope.empty')}
                className='min-w-52'
                options={[
                  {value: 'all', label: t('scope.all')},
                  ...clusters.map((item) => ({
                    value: String(item.id),
                    label: item.name,
                  })),
                  ...(query.clusterId && !clusterNames.has(query.clusterId)
                    ? [
                        {
                          value: String(query.clusterId),
                          label: t('scope.clusterFallback', {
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
            <Button
              variant='outline'
              size='sm'
              onClick={summary.reload}
              disabled={summary.refreshing}
              className='h-8.5 text-xs active:scale-[0.98]'
            >
              <RefreshCw
                className={cn(
                  'mr-1.5 size-3.5',
                  summary.refreshing && 'animate-spin',
                )}
              />
              {t('refresh')}
            </Button>
          </div>
        }
      />

      {summary.error && !summary.data ? (
        <p
          className='rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-2 text-xs text-destructive'
          role='alert'
        >
          {t('loadError')}: {summary.error}
        </p>
      ) : null}
      {partial.length > 0 ? (
        <p
          className='rounded-lg border border-amber-500/30 bg-amber-500/5 px-3 py-1.5 text-xs text-amber-600 dark:text-amber-400'
          role='status'
        >
          {t('partial', {
            blocks: partial.map((block) => t(`blocks.${block}`)).join(' / '),
          })}
        </p>
      ) : null}

      <DashboardKpiRow
        summary={summary.data}
        volume={volume.data}
        loading={summary.loading}
        buildHref={buildHref}
      />
      <AttentionStrip
        items={summary.data?.attention ?? []}
        jobHref={(item: HomeAttentionItem) =>
          jobWorkbenchHref({task_id: item.task_id, job_id: item.job_id})
        }
      />

      <Tabs
        value={query.tab}
        onValueChange={(value) => update({tab: value as HomeTab})}
        className='flex flex-col gap-3'
      >
        <div className='flex'>
          <TabsList aria-label={t('title')}>
            <TabsTrigger value='cluster'>{t('tabs.cluster')}</TabsTrigger>
            <TabsTrigger value='jobs'>{t('tabs.jobs')}</TabsTrigger>
            {showHostsTab ? (
              <TabsTrigger value='hosts'>{t('tabs.hosts')}</TabsTrigger>
            ) : null}
            <TabsTrigger value='platform'>{t('tabs.platform')}</TabsTrigger>
            <TabsTrigger value='list'>{t('tabs.list')}</TabsTrigger>
          </TabsList>
        </div>
        <TabsContent value='cluster'>
          <ClusterTab query={query} update={update} />
        </TabsContent>
        <TabsContent value='jobs'>
          <JobsTab query={query} />
        </TabsContent>
        {showHostsTab ? (
          <TabsContent value='hosts'>
            <HostsTab query={query} />
          </TabsContent>
        ) : null}
        <TabsContent value='platform'>
          <PlatformTab />
        </TabsContent>
        <TabsContent value='list'>
          <JobListTab
            query={query}
            update={update}
            clusterNames={clusterNames}
          />
        </TabsContent>
      </Tabs>
    </div>
  );
}
