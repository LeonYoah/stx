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

import {useEffect, useMemo, useState} from 'react';
import {useTranslations} from 'next-intl';
import {Checkbox} from '@/components/arc/checkbox/checkbox';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {ConfirmDialog} from '@/components/common/layout/ConfirmDialog';
import type {ClusterInfo} from '@/lib/services/cluster';
import type {
  SyncJobStatus,
  SyncJobSummary,
  SyncRestoreMode,
} from '@/lib/services/sync';
import {
  getJobBulkSkipReason,
  RECOVERABLE_JOB_STATUSES,
  summarizeJobBulkSelection,
  type JobBulkRunOptions,
} from './use-job-bulk-actions';
import {restoreModeRestriction} from './job-recovery';
import {JobBulkPreviewSummary} from './JobBulkPreviewSummary';

const RECOVERY_MODES: SyncRestoreMode[] = ['auto', 'checkpoint', 'savepoint'];

export function JobRecoverConfirmDialog({
  open,
  jobs,
  bulk,
  draft,
  onOpenChange,
  onConfirm,
  dialogTestId = 'job-recover-confirm',
}: {
  open: boolean;
  jobs: SyncJobSummary[];
  bulk: boolean;
  draft?: {cluster: ClusterInfo | null};
  onOpenChange: (open: boolean) => void;
  onConfirm: (options?: JobBulkRunOptions) => void;
  dialogTestId?: string;
}) {
  const t = useTranslations('jobTable.recoverDialog');
  const [restoreMode, setRestoreMode] = useState<SyncRestoreMode>('auto');
  const [selectedStatuses, setSelectedStatuses] = useState<Set<SyncJobStatus>>(
    new Set(RECOVERABLE_JOB_STATUSES),
  );

  useEffect(() => {
    if (!open) {
      return;
    }
    setRestoreMode('auto');
    setSelectedStatuses(new Set(RECOVERABLE_JOB_STATUSES));
  }, [open]);

  const allowedRecoverStatuses = useMemo(
    () =>
      RECOVERABLE_JOB_STATUSES.filter((status) => selectedStatuses.has(status)),
    [selectedStatuses],
  );
  const options = bulk ? {restoreMode, allowedRecoverStatuses} : {restoreMode};
  const modeDescription = {
    auto: 'autoDescription',
    checkpoint: 'checkpointDescription',
    savepoint: 'savepointDescription',
  } as const;
  const candidates = bulk
    ? jobs.filter((job) => getJobBulkSkipReason('recover', job) === null)
    : jobs.slice(0, 1);
  const availableModes = RECOVERY_MODES.filter(
    (mode) =>
      mode === 'auto' ||
      candidates.some(
        (job) => !restoreModeRestriction(job, mode, draft?.cluster),
      ),
  );
  const statusCount = (status: SyncJobStatus) =>
    candidates.filter((job) => job.status === status).length;
  const canConfirm =
    availableModes.includes(restoreMode) &&
    (bulk
      ? summarizeJobBulkSelection('recover', jobs, options).eligible > 0
      : jobs.length === 1);

  return (
    <ConfirmDialog
      open={open}
      onOpenChange={onOpenChange}
      title={
        bulk || !jobs[0]
          ? t('title', {count: jobs.length})
          : t('singleTitle', {id: jobs[0].id})
      }
      description={
        availableModes.length === 1
          ? t('autoOnly')
          : t(modeDescription[restoreMode])
      }
      cancelLabel={t('cancel')}
      confirmLabel={t('confirm')}
      confirmVariant='primary'
      disabled={!canConfirm}
      onConfirm={() => onConfirm(options)}
      dialogTestId={dialogTestId}
      confirmTestId='job-recover-confirm-action'
    >
      <div className='space-y-4'>
        {draft && <p className='text-sm'>{t('useDraft')}</p>}
        {availableModes.length > 1 && (
          <SegmentedControl
            label={t('modeLabel')}
            value={restoreMode}
            onValueChange={(value) => setRestoreMode(value as SyncRestoreMode)}
            options={availableModes.map((mode) => ({
              value: mode,
              label: t(`modes.${mode}`),
              testId: `recover-mode-${mode}`,
            }))}
            className='w-full'
          />
        )}
        {bulk ? (
          <div className='space-y-2 border-t-[0.5px] border-border/80 pt-3'>
            <div className='text-sm font-medium'>{t('statusLabel')}</div>
            <div className='flex flex-wrap items-center gap-x-4 gap-y-2'>
              {RECOVERABLE_JOB_STATUSES.map((status) => (
                <Checkbox
                  key={status}
                  label={`${t(`statuses.${status}`)} (${statusCount(status)})`}
                  checked={selectedStatuses.has(status)}
                  onCheckedChange={(checked) => {
                    setSelectedStatuses((current) => {
                      const next = new Set(current);
                      if (checked === true) {
                        next.add(status);
                      } else {
                        next.delete(status);
                      }
                      return next;
                    });
                  }}
                  data-testid={`recover-status-${status}`}
                />
              ))}
            </div>
          </div>
        ) : null}
        {bulk && (
          <JobBulkPreviewSummary
            action='recover'
            jobs={jobs}
            options={options}
          />
        )}
      </div>
    </ConfirmDialog>
  );
}
