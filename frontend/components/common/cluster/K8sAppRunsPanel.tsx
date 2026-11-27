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

/**
 * Kubernetes Application 模板实时运行列表面板：展示当前模板下在 K8s 中运行中与近期保留的
 * STIP-41 Application Job 状态、Master Pod 与 Worker 就绪数。
 * Live Kubernetes Application runs panel for an Application template cluster: shows active and
 * recently retained STIP-41 Application Jobs, Master Pod phase, and ready Worker counts.
 */

import {useCallback, useEffect, useState} from 'react';
import {useTranslations} from 'next-intl';
import {RefreshCw} from 'lucide-react';
import {Button} from '@/components/arc/button/button';
import {EmptyState} from '@/components/arc/empty-state/empty-state';
import {SoftChip, TableCard} from '@/components/common/layout';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import services from '@/lib/services';
import type {K8sAppRunInfo} from '@/lib/services/cluster/types';
import {formatDateTimeMinuteTz} from '@/lib/timezone';

function phaseTone(
  phase: string,
): 'emerald' | 'rose' | 'amber' | 'muted' {
  const upper = phase.trim().toUpperCase();
  if (upper === 'RUNNING' || upper === 'SUCCEEDED' || upper === 'FINISHED') {
    return 'emerald';
  }
  if (upper === 'FAILED') {
    return 'rose';
  }
  if (upper === 'PENDING' || upper === 'SUBMITTING') {
    return 'amber';
  }
  return 'muted';
}

export function K8sAppRunsPanel({clusterId}: {clusterId: number}) {
  const t = useTranslations();
  const [runs, setRuns] = useState<K8sAppRunInfo[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const loadRuns = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const items = await services.cluster.listK8sApplications(clusterId);
      setRuns(items);
    } catch (err) {
      // 加载失败由 TableCard 就地展示并提供重试，不额外弹消失型 toast（016 Toast or notification）。
      // Load failures stay inline inside TableCard with Retry instead of also firing a transient toast.
      setError((err as Error).message);
    } finally {
      setLoading(false);
    }
  }, [clusterId]);

  useEffect(() => {
    void loadRuns();
  }, [loadRuns]);

  return (
    <div className='space-y-3' data-testid='k8s-app-runs-panel'>
      <div className='flex items-center justify-between gap-2'>
        <h3 className='text-sm font-medium text-foreground'>
          {t('cluster.k8s.appRunsTitle')}
        </h3>
        <Button
          type='button'
          size='sm'
          variant='secondary'
          loading={loading}
          onClick={() => void loadRuns()}
        >
          <RefreshCw className='size-3.5' aria-hidden />
          {t('common.refresh')}
        </Button>
      </div>

      <TableCard
        loading={loading}
        hasData={runs.length > 0}
        skeletonColumns={5}
        skeletonRows={3}
        error={error}
        onRetry={() => void loadRuns()}
        empty={
          <EmptyState
            title={t('cluster.k8s.appRunsTitle')}
            description={t('cluster.k8s.appRunsEmpty')}
          />
        }
      >
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>{t('cluster.k8s.appRunId')}</TableHead>
              <TableHead>{t('cluster.k8s.appRunJobName')}</TableHead>
              <TableHead>{t('cluster.k8s.appRunPhase')}</TableHead>
              <TableHead>{t('cluster.k8s.appRunMaster')}</TableHead>
              <TableHead>{t('cluster.k8s.appRunWorkers')}</TableHead>
              <TableHead>{t('cluster.updatedAt')}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {runs.map((run) => (
              <TableRow key={run.application_id}>
                <TableCell className='font-mono text-xs'>
                  {run.application_id}
                </TableCell>
                <TableCell className='font-mono text-xs text-muted-foreground'>
                  {run.job_name}
                </TableCell>
                <TableCell>
                  <SoftChip tone={phaseTone(run.phase)}>{run.phase}</SoftChip>
                </TableCell>
                <TableCell className='font-mono text-xs'>
                  {run.master_pod || '-'}
                  {run.master_phase ? ` (${run.master_phase})` : ''}
                </TableCell>
                <TableCell className='font-mono text-xs tabular-nums'>
                  {run.worker_ready ?? 0} / {run.worker_pods ?? 0}
                </TableCell>
                <TableCell className='text-xs text-muted-foreground tabular-nums'>
                  {run.started_at ? formatDateTimeMinuteTz(run.started_at) : '-'}
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      </TableCard>
    </div>
  );
}
