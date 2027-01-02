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

import {useCallback, useMemo, useState} from 'react';
import {useTranslations} from 'next-intl';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {Select} from '@/components/arc/select/select';
import {
  EnvironmentFilterSelect,
  environmentFilterToParam,
  type EnvironmentFilterValue,
} from '@/components/common/cluster/ClusterEnvironment';
import type {ClusterInfo} from '@/lib/services/cluster';
import type {SyncTask, SyncTaskTreeNode} from '@/lib/services/sync/types';
import {
  DEFAULT_JOB_PAGE_SIZE,
  GlobalJobListHost,
  parseJobPageSize,
  type JobListQuery,
} from './job-table';
import {TaskManageView} from './TaskManageView';

export type WorkbenchManageTab = 'tasks' | 'runs';

const RUN_TIME_RANGES = ['all', '1h', '6h', '24h', '7d'] as const;
type RunTimeRange = (typeof RUN_TIME_RANGES)[number];

export interface WorkbenchManagePanelProps {
  activeTab: WorkbenchManageTab;
  onTabChange: (tab: WorkbenchManageTab) => void;
  pageSize?: number;
  onPageSizeChange?: (pageSize: number) => void;
  clusters: ClusterInfo[];
  tree: SyncTaskTreeNode[];
  refreshToken: number;
  onOpenTask: (taskId: number) => void;
  onExportTasks: (taskIds: number[]) => void;
  onCreateTask: () => void;
  onImportBundle: () => void;
  onMutated: () => void;
}

export function WorkbenchManagePanel({
  activeTab,
  onTabChange,
  pageSize: controlledPageSize,
  onPageSizeChange,
  clusters,
  tree,
  refreshToken,
  onOpenTask,
  onExportTasks,
  onCreateTask,
  onImportBundle,
  onMutated,
}: WorkbenchManagePanelProps) {
  const t = useTranslations('workbenchStudio');

  const [envFilter, setEnvFilter] = useState<EnvironmentFilterValue>('all');
  const [clusterId, setClusterId] = useState<string>('all');
  const [runRange, setRunRange] = useState<RunTimeRange>('all');
  const [internalPageSize, setInternalPageSize] = useState(
    DEFAULT_JOB_PAGE_SIZE,
  );
  const pageSize = parseJobPageSize(controlledPageSize ?? internalPageSize);
  const [taskFilter, setTaskFilter] = useState<{
    id: number;
    name: string;
  } | null>(null);
  const [runsQuery, setRunsQuery] = useState<JobListQuery>({
    statusGroup: '',
    mode: '',
    source: '',
    keyword: '',
    sort: 'started_at',
    order: 'desc',
    activeRange: '',
    page: 1,
    pageSize,
  });

  const handlePageSizeChange = useCallback(
    (nextSize: number) => {
      const normalized = parseJobPageSize(nextSize);
      if (onPageSizeChange) {
        onPageSizeChange(normalized);
      } else {
        setInternalPageSize(normalized);
      }
      setRunsQuery((prev) => ({...prev, pageSize: normalized, page: 1}));
    },
    [onPageSizeChange],
  );

  const clusterNames = useMemo(
    () => new Map(clusters.map((item) => [item.id, item.name])),
    [clusters],
  );

  const effectiveRunsQuery = useMemo<JobListQuery>(() => {
    const parsedCluster =
      clusterId !== 'all' && Number(clusterId) > 0
        ? Number(clusterId)
        : undefined;
    return {
      ...runsQuery,
      pageSize,
      environment: environmentFilterToParam(envFilter),
      clusterId: parsedCluster,
      taskId: taskFilter?.id,
      activeRange: runRange === 'all' ? '' : runRange,
    };
  }, [clusterId, envFilter, pageSize, runRange, runsQuery, taskFilter]);

  const handleRunsQueryChange = useCallback(
    (patch: Partial<JobListQuery>) => {
      if (patch.clusterId !== undefined) {
        setClusterId(patch.clusterId > 0 ? String(patch.clusterId) : 'all');
      }
      if (patch.pageSize !== undefined) {
        const normalized = parseJobPageSize(patch.pageSize);
        if (onPageSizeChange) {
          onPageSizeChange(normalized);
        } else {
          setInternalPageSize(normalized);
        }
        setRunsQuery((prev) => ({...prev, ...patch, pageSize: normalized}));
        return;
      }
      setRunsQuery((prev) => ({...prev, ...patch}));
    },
    [onPageSizeChange],
  );

  const handleViewTaskRuns = useCallback(
    (task: SyncTask) => {
      setTaskFilter({id: task.id, name: task.name});
      setRunsQuery((prev) => ({...prev, page: 1}));
      onTabChange('runs');
    },
    [onTabChange],
  );

  const handleSharedEnvChange = useCallback((next: EnvironmentFilterValue) => {
    setEnvFilter(next);
    setRunsQuery((prev) => ({...prev, page: 1}));
  }, []);

  const handleSharedClusterChange = useCallback((next: string) => {
    setClusterId(next);
    setRunsQuery((prev) => ({...prev, page: 1}));
  }, []);

  return (
    <div
      data-testid='workbench-manage-panel'
      className='flex min-h-0 flex-1 flex-col gap-3'
    >
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <SegmentedControl
          label={t('taskManageTabSwitch')}
          value={activeTab}
          onValueChange={(value) => onTabChange(value as WorkbenchManageTab)}
          options={[
            {
              value: 'tasks',
              label: t('taskManageTabTasks'),
              testId: 'workbench-manage-tab-tasks',
            },
            {
              value: 'runs',
              label: t('taskManageTabRuns'),
              testId: 'workbench-manage-tab-runs',
            },
          ]}
        />
      </div>

      {activeTab === 'tasks' ? (
        <TaskManageView
          clusters={clusters}
          tree={tree}
          refreshToken={refreshToken}
          pageSize={pageSize}
          onPageSizeChange={handlePageSizeChange}
          envFilter={envFilter}
          onEnvFilterChange={handleSharedEnvChange}
          clusterId={clusterId}
          onClusterIdChange={handleSharedClusterChange}
          onOpenTask={onOpenTask}
          onViewTaskRuns={handleViewTaskRuns}
          onExportTasks={onExportTasks}
          onCreateTask={onCreateTask}
          onImportBundle={onImportBundle}
          onMutated={onMutated}
        />
      ) : (
        <div className='flex min-h-0 flex-1 flex-col pb-16'>
          <GlobalJobListHost
            query={effectiveRunsQuery}
            onQueryChange={handleRunsQueryChange}
            clusterNames={clusterNames}
            enabled={activeTab === 'runs'}
            testIdPrefix='workbench-run'
            containerTestId='workbench-run-list'
            taskFilterBadge={taskFilter}
            onClearTaskFilter={() => {
              setTaskFilter(null);
              setRunsQuery((prev) => ({...prev, page: 1}));
            }}
            toolbarExtra={
              <>
                <EnvironmentFilterSelect
                  value={envFilter}
                  onValueChange={handleSharedEnvChange}
                  includeUnset
                  ariaLabel={t('clusterEnvironment')}
                  dataTestId='workbench-run-env-filter'
                />
                <div className='w-40'>
                  <Select
                    aria-label={t('executionCluster')}
                    data-testid='workbench-run-cluster-filter'
                    value={clusterId === '0' ? 'all' : clusterId}
                    onValueChange={handleSharedClusterChange}
                    options={[
                      {value: 'all', label: t('taskManageAllClusters')},
                      ...clusters.map((cluster) => ({
                        value: String(cluster.id),
                        label: cluster.name,
                      })),
                    ]}
                  />
                </div>
                <div className='max-w-full overflow-x-auto'>
                  <SegmentedControl
                    label={t('taskManageRangeLabel')}
                    value={runRange}
                    onValueChange={(value) => {
                      setRunRange(value as RunTimeRange);
                      setRunsQuery((prev) => ({...prev, page: 1}));
                    }}
                    options={RUN_TIME_RANGES.map((range) => ({
                      value: range,
                      label: t(`taskManageRange_${range}`),
                      testId: `workbench-run-range-${range}`,
                    }))}
                  />
                </div>
              </>
            }
          />
        </div>
      )}
    </div>
  );
}
