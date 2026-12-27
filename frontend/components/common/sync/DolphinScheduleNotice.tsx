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
import {TriangleAlert} from 'lucide-react';
import {AnimatedCalendarClockIcon as CalendarClock} from '@/components/icons/animated';
import {Badge} from '@/components/arc/badge/badge';
import {HelpPopover} from '@/components/common/layout/HelpPopover';

import type {
  DolphinBuiltinSchedule,
  DolphinWorkflowDetail,
} from '@/lib/services/sync/types';

export function DolphinScheduleNotice({
  workflow,
  builtinSchedule,
}: {
  workflow: DolphinWorkflowDetail;
  builtinSchedule?: DolphinBuiltinSchedule | null;
}) {
  const t = useTranslations('workbenchStudio');
  const online = (workflow.release_state ?? '').toUpperCase() === 'ONLINE';
  const schedules = workflow.schedules ?? [];
  const noSchedule = !workflow.schedule_error && schedules.length === 0;
  const builtinCron = builtinSchedule?.cron_expr?.trim() || '';
  const statePillLabel = online
    ? t('dolphinWorkflowOnlinePill')
    : t('dolphinWorkflowOfflinePill');
  const stateHelpContent = online
    ? t('dolphinWorkflowOnlineCycle')
    : t('dolphinWorkflowOfflineKept');

  return (
    <div
      className='space-y-2 rounded-[var(--radius-panel)] bg-muted/30 px-3.5 py-2.5 text-xs'
      data-testid='dolphin-schedule-notice'
    >
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <div className='flex items-center gap-1.5 font-medium text-foreground'>
          <CalendarClock className='size-3.5 shrink-0 text-muted-foreground' />
          <span>{t('dolphinWorkflowSchedules')}</span>
        </div>
        <div className='flex items-center gap-1.5'>
          <Badge tone={online ? 'success' : 'neutral'} size='sm' dot pill>
            {statePillLabel}
          </Badge>
          <HelpPopover
            label={statePillLabel}
            content={stateHelpContent}
            data-testid='dolphin-workflow-state-help'
          />
        </div>
      </div>

      {workflow.schedule_error ? (
        <p className='break-words text-amber-700 dark:text-amber-400'>
          {t('dolphinScheduleReadFailed', {error: workflow.schedule_error})}
        </p>
      ) : noSchedule ? (
        <div className='flex items-start gap-1.5 text-amber-800 dark:text-amber-300'>
          <TriangleAlert className='mt-0.5 size-3.5 shrink-0' />
          <span className='leading-relaxed'>
            {t('dolphinNoScheduleNeverRuns')}
            {builtinCron
              ? ` ${t('dolphinBuiltinCronNotCarried', {cron: builtinCron})}`
              : ''}
          </span>
        </div>
      ) : (
        <div className='space-y-1.5'>
          <ul className='flex flex-wrap gap-1.5'>
            {schedules.map((item) => {
              const scheduleOnline =
                item.release_state.toUpperCase() === 'ONLINE';
              return (
                <li
                  key={item.id}
                  className='flex items-center gap-1.5 rounded-md bg-background/80 px-2 py-0.5 tabular-nums'
                >
                  <code className='whitespace-nowrap font-mono text-[11px] text-foreground'>
                    {item.crontab}
                  </code>
                  {item.timezone ? (
                    <span className='whitespace-nowrap text-[11px] text-muted-foreground'>
                      {item.timezone}
                    </span>
                  ) : null}
                  <span
                    className={
                      scheduleOnline
                        ? 'whitespace-nowrap text-[11px] font-medium text-green-700 dark:text-green-400'
                        : 'whitespace-nowrap text-[11px] text-muted-foreground'
                    }
                  >
                    {scheduleOnline
                      ? t('dolphinScheduleOnline')
                      : t('dolphinSchedulePaused')}
                  </span>
                </li>
              );
            })}
          </ul>
          {builtinCron ? (
            <p className='text-[11px] leading-relaxed text-muted-foreground'>
              {t('dolphinBuiltinCronNotCarried', {cron: builtinCron})}
            </p>
          ) : null}
        </div>
      )}
    </div>
  );
}
