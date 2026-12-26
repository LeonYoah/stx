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

import {useState} from 'react';
import {useTranslations} from 'next-intl';
import {ConfirmDialog} from '@/components/common/layout/ConfirmDialog';
import services from '@/lib/services';
import type {SyncJobSummary} from '@/lib/services/sync/types';
import {toast} from '@/lib/toast';
import type {JobRowAction} from './job-table/types';
import {isProduction} from './environment';

type Action = Exclude<JobRowAction, 'delete'> | 'run';
type Target = {cluster: string; version: number; id: number};
type Pending = {
  action: Action;
  targets: Target[];
  resolve: (ok: boolean) => void;
};
export function useProductionConfirmation() {
  const t = useTranslations('workbenchStudio');
  const [pending, setPending] = useState<Pending>();
  function confirm(action: Action, targets: Target[]) {
    if (!targets.length) {
      return Promise.resolve(true);
    }
    return new Promise<boolean>((resolve) =>
      setPending({action, targets, resolve}),
    );
  }
  async function confirmJobs(action: JobRowAction, jobs: SyncJobSummary[]) {
    if (action === 'delete') {
      return true;
    }
    const targets: Target[] = [];
    const clusters = new Map<
      number,
      Awaited<ReturnType<typeof services.cluster.getCluster>>
    >();
    try {
      for (const job of jobs) {
        const task =
          action === 'recover'
            ? await services.sync.getTask(job.task_id)
            : null;
        const id =
          [task?.cluster_id, job.cluster_id, job.submit_spec?.cluster_id]
            .map((value) => Number(value))
            .find((value) => Number.isFinite(value) && value > 0) ?? 0;
        if (!id) {
          continue;
        }
        const cluster =
          clusters.get(id) ?? (await services.cluster.getCluster(id));
        clusters.set(id, cluster);
        if (!isProduction(cluster)) {
          continue;
        }
        if (
          task &&
          (task.status !== 'published' ||
            !task.current_version ||
            task.unpublished_changes)
        ) {
          toast.error(t('publishBeforeRun'));
          return false;
        }
        targets.push({
          cluster: cluster.name,
          id: job.id,
          version: task?.current_version || job.task_version,
        });
      }
      return confirm(action, targets);
    } catch {
      toast.error(t('targetCheckFailed'));
      return false;
    }
  }
  function settle(ok: boolean) {
    pending?.resolve(ok);
    setPending(undefined);
  }
  const dialog = pending && (
    <ConfirmDialog
      open
      title={t('productionConfirm', {
        action: t(`production_${pending.action}`),
      })}
      description={t('productionReview')}
      cancelLabel={t('cancel')}
      confirmLabel={t(`production_${pending.action}`)}
      confirmVariant='danger'
      onOpenChange={(v) => {
        if (!v) {
          settle(false);
        }
      }}
      onConfirm={() => settle(true)}
    >
      <ul className='max-h-[40dvh] divide-y divide-border/40 overflow-auto font-sans text-sm tabular-nums'>
        {pending.targets.map((target) => (
          <li key={target.id} className='py-1 [overflow-wrap:anywhere]'>
            {target.cluster} · {t('production')} · #{target.id} ·{' '}
            {target.version ? `v${target.version}` : t('versionUnknown')}
          </li>
        ))}
      </ul>
    </ConfirmDialog>
  );
  return {dialog, confirm, confirmJobs};
}
