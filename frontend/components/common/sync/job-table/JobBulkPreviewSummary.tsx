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

import {useTranslations} from 'next-intl';
import type {SyncJobSummary} from '@/lib/services/sync';
import {
  summarizeJobBulkSelection,
  type JobBulkAction,
  type JobBulkRunOptions,
} from './use-job-bulk-actions';

export function JobBulkPreviewSummary({
  action,
  jobs,
  options,
}: {
  action: JobBulkAction;
  jobs: SyncJobSummary[];
  options?: JobBulkRunOptions;
}) {
  const t = useTranslations('jobTable.bulk');
  const summary = summarizeJobBulkSelection(action, jobs, options);
  const reasons = Object.entries(summary.reasons).filter(
    ([, count]) => (count ?? 0) > 0,
  );
  return (
    <div className='space-y-2 border-t-[0.5px] border-border/80 pt-3 text-sm'>
      <div className='flex items-center justify-between gap-3'>
        <span>{t('previewSummary')}</span>
        <span className='tabular-nums'>
          {t('previewCounts', {
            eligible: summary.eligible,
            skipped: summary.skipped,
          })}
        </span>
      </div>
      {reasons.length > 0 ? (
        <div className='flex flex-wrap gap-x-3 gap-y-1 text-xs text-muted-foreground'>
          {reasons.map(([reason, count]) => (
            <span key={reason} className='tabular-nums'>
              {t(`skipReasons.${reason}`)} {count}
            </span>
          ))}
        </div>
      ) : null}
    </div>
  );
}
