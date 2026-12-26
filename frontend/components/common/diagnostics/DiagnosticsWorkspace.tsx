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
import {usePathname, useRouter, useSearchParams} from 'next/navigation';
import {useTranslations} from 'next-intl';

import {toast} from '@/lib/toast';
import services from '@/lib/services';
import {rememberPreferredClusterId} from '@/lib/cluster-preference';
import type {
  DiagnosticsTabKey,
  DiagnosticsWorkspaceBootstrapData,
} from '@/lib/services/diagnostics';
import {Skeleton} from '@/components/ui/skeleton';
import {
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
} from '@/components/arc/tabs/tabs';
import {
  environmentFilterToParam,
  type EnvironmentFilterValue,
} from '@/components/common/cluster/ClusterEnvironment';
import {WorkspaceHeader, ModuleNavTabs} from '@/components/common/layout';
import {TroubleshootingMemoryCenter} from '@/components/common/troubleshooting';
import {DiagnosticsEnvClusterFilter} from './DiagnosticsClusterFilter';
import {
  clusterMatchesEnvironment,
  parseEnvironmentFilter,
} from './diagnostics-env-utils';
import {ErrorsPanel} from './errors/ErrorsPanel';
import {InspectionsPanel} from './inspections/InspectionsPanel';
import type {InspectionsView} from './inspections/InspectionsPanel';
import {DirtyCloseDialog} from '@/components/common/layout';

function resolveTab(
  tab: string | null,
  fallback: DiagnosticsTabKey = 'errors',
): DiagnosticsTabKey {
  if (tab === 'policies') {
    return 'inspections';
  }
  if (tab === 'errors' || tab === 'inspections' || tab === 'memories') {
    return tab;
  }
  return fallback;
}

const DIAGNOSTICS_TABS: DiagnosticsTabKey[] = [
  'errors',
  'inspections',
  'memories',
];

function resolveInspectionsView(view: string | null): InspectionsView {
  return view === 'auto' ? 'auto' : 'records';
}

export function DiagnosticsWorkspace() {
  const t = useTranslations('diagnosticsCenter');
  const tDock = useTranslations('dock');
  const searchParams = useSearchParams();
  const router = useRouter();
  const pathname = usePathname();

  const [loading, setLoading] = useState(true);
  const [bootstrap, setBootstrap] =
    useState<DiagnosticsWorkspaceBootstrapData | null>(null);

  const [policiesDirty, setPoliciesDirty] = useState(false);
  const [pendingTab, setPendingTab] = useState<DiagnosticsTabKey | null>(null);

  const rawTab = searchParams.get('tab');
  const activeTab = useMemo(
    () =>
      resolveTab(
        rawTab,
        bootstrap?.default_tab ? resolveTab(bootstrap.default_tab) : 'errors',
      ),
    [bootstrap?.default_tab, rawTab],
  );

  const selectedClusterId = searchParams.get('cluster_id') || 'all';
  const environmentFilter = parseEnvironmentFilter(
    searchParams.get('environment'),
  );
  const environmentParam = environmentFilterToParam(environmentFilter);
  const source = searchParams.get('source') || '';
  const alertId = searchParams.get('alert_id') || '';
  const groupId = searchParams.get('group_id') || '';
  const reportId = searchParams.get('report_id') || '';

  const policyId = searchParams.get('policy_id') || '';
  const autoPolicyId = searchParams.get('auto_policy_id') || '';
  const inspectionsView = resolveInspectionsView(searchParams.get('view'));

  const updateQuery = useCallback(
    (updates: Record<string, string | null>) => {
      const next = new URLSearchParams(searchParams.toString());
      Object.entries(updates).forEach(([key, value]) => {
        if (!value || value === 'all') {
          next.delete(key);
          return;
        }
        next.set(key, value);
      });

      const queryString = next.toString();
      router.replace(queryString ? `${pathname}?${queryString}` : pathname);
    },
    [pathname, router, searchParams],
  );

  useEffect(() => {
    if (rawTab === 'policies') {
      updateQuery({tab: 'inspections', view: 'auto'});
    }
  }, [rawTab, updateQuery]);

  const loadBootstrap = useCallback(async () => {
    setLoading(true);
    try {
      const clusterIDValue =
        selectedClusterId !== 'all'
          ? Number.parseInt(selectedClusterId, 10)
          : 0;
      const result = await services.diagnostics.getWorkspaceBootstrapSafe({
        cluster_id: clusterIDValue > 0 ? clusterIDValue : undefined,
        environment: environmentParam,
        source: source || undefined,
        alert_id: alertId || undefined,
      });

      if (!result.success || !result.data) {
        toast.error(result.error || t('loadError'));
        setBootstrap(null);
        return;
      }
      setBootstrap(result.data);
    } finally {
      setLoading(false);
    }
  }, [alertId, environmentParam, selectedClusterId, source, t]);

  useEffect(() => {
    void loadBootstrap();
  }, [loadBootstrap]);

  const rawClusterOptions = useMemo(
    () => bootstrap?.cluster_options || [],
    [bootstrap?.cluster_options],
  );

  const clusterOptions = useMemo(
    () =>
      rawClusterOptions.filter((item) =>
        clusterMatchesEnvironment(item, environmentFilter),
      ),
    [environmentFilter, rawClusterOptions],
  );

  useEffect(() => {
    if (!bootstrap) {
      return;
    }
    if (selectedClusterId !== 'all' && environmentParam) {
      const parsed = Number.parseInt(selectedClusterId, 10);
      const stillValid = clusterOptions.some(
        (item) => item.cluster_id === parsed,
      );
      if (!stillValid) {
        updateQuery({
          cluster_id: null,
          source: null,
          alert_id: null,
          group_id: null,
          report_id: null,
          finding_id: null,
          task_id: null,
          policy_id: null,
          auto_policy_id: null,
        });
        return;
      }
    }
    if (environmentParam || searchParams.get('cluster_id')) {
      return;
    }
    if (clusterOptions.length !== 1) {
      return;
    }
    const soleId = String(clusterOptions[0].cluster_id);
    rememberPreferredClusterId(soleId);
    updateQuery({cluster_id: soleId});
  }, [
    bootstrap,
    clusterOptions,
    environmentParam,
    searchParams,
    selectedClusterId,
    updateQuery,
  ]);

  const handleTabChange = useCallback(
    (value: string) => {
      const next = resolveTab(value);
      if (next === activeTab) {
        return;
      }
      if (activeTab === 'inspections' && policiesDirty) {
        setPendingTab(next);
        return;
      }
      updateQuery({tab: next});
    },
    [activeTab, policiesDirty, updateQuery],
  );

  const commitPendingTab = useCallback(() => {
    const target = pendingTab;
    setPendingTab(null);
    setPoliciesDirty(false);
    if (target) {
      updateQuery({tab: target});
    }
  }, [pendingTab, updateQuery]);

  const handleEnvironmentChange = useCallback(
    (nextEnv: EnvironmentFilterValue) => {
      const nextParam = environmentFilterToParam(nextEnv);
      const currentClusterId =
        selectedClusterId !== 'all'
          ? Number.parseInt(selectedClusterId, 10)
          : undefined;
      const currentCluster = currentClusterId
        ? rawClusterOptions.find((item) => item.cluster_id === currentClusterId)
        : undefined;
      const mismatch =
        Boolean(currentClusterId) &&
        Boolean(nextParam) &&
        (!currentCluster ||
          !clusterMatchesEnvironment(currentCluster, nextEnv));
      updateQuery({
        environment: nextParam ?? null,
        ...(mismatch
          ? {
              cluster_id: null,
              source: null,
              alert_id: null,
              group_id: null,
              report_id: null,
              finding_id: null,
              task_id: null,
              policy_id: null,
              auto_policy_id: null,
            }
          : {
              group_id: null,
              report_id: null,
              finding_id: null,
              task_id: null,
              policy_id: null,
              auto_policy_id: null,
            }),
      });
    },
    [rawClusterOptions, selectedClusterId, updateQuery],
  );

  const handleClusterChange = useCallback(
    (clusterId: number | undefined) => {
      if (clusterId) {
        rememberPreferredClusterId(String(clusterId));
      }
      updateQuery({
        cluster_id: clusterId ? String(clusterId) : null,
        source: null,
        alert_id: null,
        group_id: null,
        report_id: null,
        finding_id: null,
        task_id: null,
        policy_id: null,
        auto_policy_id: null,
      });
    },
    [updateQuery],
  );

  const handleViewChange = useCallback(
    (view: InspectionsView) => {
      updateQuery({view: view === 'auto' ? 'auto' : null});
    },
    [updateQuery],
  );

  const handleOpenPolicy = useCallback(
    (id: number) => {
      updateQuery({view: 'auto', policy_id: String(id)});
    },
    [updateQuery],
  );

  const handleViewPolicyRecords = useCallback(
    (id: number) => {
      updateQuery({
        view: null,
        policy_id: null,
        report_id: null,
        auto_policy_id: String(id),
      });
    },
    [updateQuery],
  );

  const clusterIdNumber =
    selectedClusterId !== 'all'
      ? Number.parseInt(selectedClusterId, 10)
      : undefined;

  return (
    <div className='arc-compact flex min-h-0 flex-1 flex-col gap-3.5'>
      <Tabs
        value={activeTab}
        onValueChange={handleTabChange}
        className='flex min-h-0 flex-1 flex-col'
      >

        <WorkspaceHeader
          iconKey='diagnostics'
          title={t('title')}
          subtitle={t('subtitle')}
          tabs={
            <ModuleNavTabs
              reorderGroupId='monitoring-diagnostics'
              items={[
                {
                  key: 'monitoring',
                  label: tDock('monitoringCenter'),
                  href: '/monitoring',
                  iconKey: 'monitoring',
                },
                {
                  key: 'diagnostics',
                  label: t('title'),
                  href: '/diagnostics',
                  iconKey: 'diagnostics',
                },
              ]}
              activeKey='diagnostics'
            />
          }
          actions={
            <TabsList>
              {DIAGNOSTICS_TABS.map((key) => (
                <TabsTrigger
                  key={key}
                  value={key}
                  data-testid={`diagnostics-tab-${key}`}
                >
                  {t(`tabs.${key}`)}
                </TabsTrigger>
              ))}
            </TabsList>
          }
        />

        {loading && !bootstrap ? (
          <div className='space-y-3' aria-busy='true' aria-label={t('loading')}>
            <div className='flex flex-wrap items-center gap-2'>
              <Skeleton className='h-8 w-52' />
              <Skeleton className='h-8 w-[180px]' />
              <Skeleton className='h-8 w-[200px]' />
            </div>
            <Skeleton className='h-[420px] w-full rounded-lg' />
          </div>
        ) : null}

        <TabsContent value='errors' className='min-h-0 flex-1 flex flex-col'>
          {activeTab === 'errors' ? (
            <ErrorsPanel
              environment={environmentFilter}
              onEnvironmentChange={handleEnvironmentChange}
              clusterId={clusterIdNumber}
              clusterOptions={clusterOptions}
              groupId={groupId ? Number.parseInt(groupId, 10) : undefined}
              onSelectGroup={(value) =>
                updateQuery({group_id: value ? String(value) : null})
              }
              onClusterChange={handleClusterChange}
            />
          ) : null}
        </TabsContent>
        <TabsContent value='inspections' className='min-h-0 flex-1'>
          {activeTab === 'inspections' ? (
            <InspectionsPanel
              environment={environmentFilter}
              onEnvironmentChange={handleEnvironmentChange}
              clusterId={clusterIdNumber}
              clusterOptions={clusterOptions}
              reportId={reportId ? Number.parseInt(reportId, 10) : undefined}
              onSelectReport={(value) =>
                updateQuery({report_id: value ? String(value) : null})
              }
              onClusterChange={handleClusterChange}
              view={inspectionsView}
              onViewChange={handleViewChange}
              policyId={
                policyId ? Number.parseInt(policyId, 10) : undefined
              }
              onSelectPolicy={(value) =>
                updateQuery({policy_id: value ? String(value) : null})
              }
              autoPolicyId={
                autoPolicyId ? Number.parseInt(autoPolicyId, 10) : undefined
              }
              onAutoPolicyFilter={(value) =>
                updateQuery({auto_policy_id: value ? String(value) : null})
              }
              onOpenPolicy={handleOpenPolicy}
              onViewPolicyRecords={handleViewPolicyRecords}
              onDirtyChange={setPoliciesDirty}
            />
          ) : null}
        </TabsContent>
        <TabsContent value='memories' className='min-h-0 flex-1'>
          {activeTab === 'memories' ? (
            <TroubleshootingMemoryCenter
              clusterId={clusterIdNumber}
              clusterFilter={
                <DiagnosticsEnvClusterFilter
                  environment={environmentFilter}
                  onEnvironmentChange={handleEnvironmentChange}
                  clusterId={clusterIdNumber}
                  clusterOptions={clusterOptions}
                  onClusterChange={handleClusterChange}
                />
              }
            />
          ) : null}
        </TabsContent>
      </Tabs>

      <DirtyCloseDialog
        open={pendingTab !== null}
        onDiscard={commitPendingTab}
        onKeepEditing={() => setPendingTab(null)}
      />
    </div>
  );
}
