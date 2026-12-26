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

import {cn} from '@/lib/utils';
import {useTranslations} from 'next-intl';

import {Badge} from '@/components/arc/badge/badge';
import {Button} from '@/components/arc/button/button';
import {ConfirmMorph} from '@/components/arc/confirm-morph/confirm-morph';
import {Switch} from '@/components/arc/switch/switch';
import {Tooltip, TooltipContent, TooltipTrigger} from '@/components/ui/tooltip';
import {
  AnimatedCalendarClockIcon as CalendarClock,
  AnimatedCopyIcon as Copy,
  AnimatedExternalLinkIcon as ExternalLink,
  AnimatedHistoryIcon as History,
  AnimatedMaximize2Icon as Maximize2,
  AnimatedUnplugIcon as Unplug,
  AnimatedUploadIcon as Upload,
} from '@/components/icons/animated';
import {toast} from '@/lib/toast';

import {DolphinPushDialog} from '@/components/common/sync/DolphinPushDialog';
import {EnvironmentBadge} from '@/components/common/cluster/ClusterEnvironment';
import {SyncService} from '@/lib/services/sync/sync.service';
import type {DolphinTaskStatus} from '@/lib/services/sync/types';

import {
  CronExpressionEditor,
  type CronPresetOption,
} from '@/components/common/schedule/CronExpressionEditor';
import {
  dolphinPushBlockedReason,
  getRunModeLabel,
} from '@/components/common/sync/sync-studio-utils';
import {writeClipboard} from '@/components/arc/lib/use-copy-feedback';
import {HelpPopover} from '@/components/common/layout/HelpPopover';
import {TruncatedText} from '@/components/common/layout/TruncatedText';

export interface TaskScheduleValue {
  enabled: boolean;
  cron_expr: string;
  timezone: string;
}

export function TaskScheduleSidebarPanel({
  value,
  lastTriggeredAt,
  nextTriggeredAt,
  onChange,
  onOpenAdvanced,
  className,
  taskId,
  taskName,
  taskClusterEnv,
  canEdit = true,
  hasUnsavedChanges = false,
}: {
  value: TaskScheduleValue;
  lastTriggeredAt?: string;
  nextTriggeredAt?: string;
  onChange: (value: TaskScheduleValue) => void;
  onOpenAdvanced?: () => void;
  className?: string;
  taskId?: number;
  taskName?: string;
  taskClusterEnv?: string;
  canEdit?: boolean;

  hasUnsavedChanges?: boolean;
}) {
  const t = useTranslations('workbenchStudio');
  const [dolphin, setDolphin] = useState<DolphinTaskStatus | null>(null);
  const [pushOpen, setPushOpen] = useState(false);
  const [copyingScript, setCopyingScript] = useState(false);

  const reloadDolphin = async () => {
    if (!taskId) {
      setDolphin(null);
      return;
    }
    try {
      setDolphin(await SyncService.getDolphinTaskStatus(taskId));
    } catch {
      setDolphin(null);
    }
  };

  useEffect(() => {
    void reloadDolphin();
  }, [taskId]);
  const presets = useMemo<CronPresetOption[]>(
    () => [
      {key: 'cronPresetEveryDayMidnight', expr: '0 0 * * *'},
      {key: 'cronPresetEveryHour', expr: '0 * * * *'},
      {key: 'cronPresetWeekdaysNine', expr: '0 9 * * MON-FRI'},
      {key: 'cronPresetEveryFifteenMinutes', expr: '*/15 * * * *'},
      {key: 'cronPresetEveryThirtyMinutes', expr: '*/30 * * * *'},
      {key: 'cronPresetWeekdaysEightThirty', expr: '30 8 * * MON-FRI'},
      {key: 'cronPresetWeeklySundayMidnight', expr: '0 0 * * SUN'},
      {key: 'cronPresetMonthlyFirstNine', expr: '0 9 1 * *'},
      {key: 'cronPresetQuarterlyFirst', expr: '0 0 1 */3 *'},
    ],
    [],
  );

  const timezoneValue = value.timezone || 'Asia/Shanghai';
  const pushBlocked = dolphin == null ? null : dolphinPushBlockedReason(dolphin);

  const formatScheduleTime = (timeStr?: string) => {
    if (!timeStr) {
      return t('scheduleNoTriggerYet');
    }
    const parsed = new Date(timeStr);
    if (Number.isNaN(parsed.getTime())) {
      return timeStr;
    }
    return new Intl.DateTimeFormat(undefined, {
      year: 'numeric',
      month: '2-digit',
      day: '2-digit',
      hour: '2-digit',
      minute: '2-digit',
      second: '2-digit',
      hour12: false,
    }).format(parsed);
  };

  const scheduleSwitch = dolphin?.builtin_locked ? (

    <Tooltip>
      <TooltipTrigger asChild>
        <span className='inline-flex' tabIndex={0}>
          <Switch
            checked={value.enabled}
            disabled
            aria-label={t('scheduleEnable')}
            className='pointer-events-none'
          />
        </span>
      </TooltipTrigger>
      <TooltipContent side='left' className='max-w-[260px] text-xs'>
        {t('dolphinBuiltinLocked')}
      </TooltipContent>
    </Tooltip>
  ) : (
    <Switch
      checked={value.enabled}
      aria-label={t('scheduleEnable')}
      onCheckedChange={(checked) =>
        onChange({
          ...value,
          enabled: checked,
          cron_expr: value.cron_expr,
          timezone: timezoneValue,
        })
      }
    />
  );

  return (
    <div className={cn('studio-sidebar-chrome min-w-0 space-y-4', className)}>
      <div className='space-y-2'>
        <div className='flex flex-wrap items-center justify-between gap-2'>
          <div className='flex min-w-0 items-center gap-1.5'>
            <h2 className='truncate text-xs font-medium text-foreground'>
              {t('taskSchedule')}
            </h2>
            <HelpPopover
              side='bottom'
              label={t('taskSchedule')}
              content={t('scheduleLightweightBadgeHint')}
              data-testid='schedule-production-notice'
            />
            <Badge tone='warning' size='sm' outline>
              {t('scheduleLightweightBadge')}
            </Badge>
            <Badge
              tone={value.enabled ? 'success' : 'neutral'}
              size='sm'
              dot
              pill
            >
              {value.enabled ? t('activeSchedule') : t('suspendedSchedule')}
            </Badge>
          </div>
          <div className='flex shrink-0 items-center gap-1.5'>
            {onOpenAdvanced ? (
              <Tooltip>
                <TooltipTrigger asChild>
                  <Button
                    type='button'
                    variant='ghost'
                    size='sm'
                    aria-label={t('openAdvancedSchedule')}
                    onClick={onOpenAdvanced}
                  >
                    <Maximize2 className='size-3.5' />
                  </Button>
                </TooltipTrigger>
                <TooltipContent side='left'>
                  {t('openAdvancedSchedule')}
                </TooltipContent>
              </Tooltip>
            ) : null}
            {scheduleSwitch}
          </div>
        </div>
        {hasUnsavedChanges ? (
          <p className='break-words text-[11px] leading-4 text-amber-600 dark:text-amber-400'>
            {t('scheduleUnsavedHint')}
          </p>
        ) : null}
        <div className='grid grid-cols-2 gap-3'>
          <div className='min-w-0 space-y-1'>
            <div className='flex items-center gap-1 text-[11px] font-medium text-muted-foreground'>
              <History className='size-3.5 shrink-0' />
              <span className='truncate'>{t('scheduleLastTriggeredAt')}</span>
            </div>
            <div className='truncate font-mono text-xs tabular-nums text-foreground'>
              {formatScheduleTime(lastTriggeredAt)}
            </div>
          </div>
          <div className='min-w-0 space-y-1'>
            <div className='flex items-center gap-1 text-[11px] font-medium text-muted-foreground'>
              <CalendarClock className='size-3.5 shrink-0' />
              <span className='truncate'>{t('scheduleNextTriggeredAt')}</span>
            </div>
            <div className='truncate font-mono text-xs tabular-nums text-foreground'>
              {value.enabled
                ? formatScheduleTime(nextTriggeredAt)
                : t('scheduleDisabled')}
            </div>
          </div>
        </div>
      </div>

      <CronExpressionEditor
          expression={value.cron_expr}
          onExpressionChange={(cronExpr) =>
            onChange({...value, cron_expr: cronExpr, timezone: timezoneValue})
          }
          timezone={timezoneValue}
          onTimezoneChange={(timezone) =>
            onChange({...value, timezone, cron_expr: value.cron_expr})
          }
          translator={(key, values) => t(key, values as never)}
          labels={{
            cronExpression: t('cronExpression'),
            cronPresets: t('cronPresets'),
            timezone: t('timezone'),
            cronFiveField: t('cronFiveField'),
            cronTimezonePlaceholder: t('cronTimezonePlaceholder'),
            cronExpressionPlaceholder: t('cronExpressionPlaceholder'),
            cronMinute: t('cronMinute'),
            cronHour: t('cronHour'),
            cronDayOfMonth: t('cronDayOfMonth'),
            cronMonth: t('cronMonth'),
            cronDayOfWeek: t('cronDayOfWeek'),
            schedulePreview: t('schedulePreview'),
            nextRuns: t('nextRuns'),
            invalidCronExpression: t('invalidCronExpression'),
          }}
          presets={presets}
          renderPresetLabel={(key) => t(key)}
          footer={
            <Tooltip>
              <TooltipTrigger asChild>
                <button type='button' className='inline-flex cursor-help'>
                  <Badge tone='neutral' size='sm' outline>
                    {t('savedVersionOnly')}
                  </Badge>
                </button>
              </TooltipTrigger>
              <TooltipContent className='max-w-[320px] text-xs leading-5'>
                {t('scheduleSavedVersionHint')}
              </TooltipContent>
            </Tooltip>
          }
        />

      {taskId ? (
        <section className='space-y-2.5 border-t border-border/60 pt-3'>
          <div className='flex items-center justify-between gap-2'>
            <h3 className='text-xs font-medium text-foreground'>
              {t('dolphinExternalSchedule')}
            </h3>
            <div className='flex items-center gap-1.5'>
              {dolphin?.connection?.environment ? (
                <EnvironmentBadge environment={dolphin.connection.environment} />
              ) : null}
              {dolphin?.binding ? (
                <Badge tone='info' size='sm' outline>
                  {t('dolphinBound')}
                </Badge>
              ) : null}
            </div>
          </div>
          {dolphin?.binding ? (
            <div className='space-y-1.5 text-[11px] text-muted-foreground tabular-nums'>
              <TruncatedText
                mono
                text={`${dolphin.binding.workflow_name || dolphin.binding.workflow_code} / ${dolphin.binding.task_code}`}
              />
              <div className='truncate'>
                {t('dolphinPublishedPushed', {
                  published: dolphin.published_version || 0,
                  pushed: dolphin.pushed_version || 0,
                })}
              </div>
              {(dolphin.recent_jobs ?? []).slice(0, 3).map((job) => (
                <div
                  key={job.id}
                  className='flex min-w-0 items-center justify-between gap-2'
                  title={job.external_ref || undefined}
                >
                  <span className='min-w-0 truncate font-mono tabular-nums'>
                    #{job.id}
                    {job.task_version > 0 ? ` v${job.task_version}` : ''}
                    {job.external_ref ? ` ${job.external_ref}` : ''}
                  </span>
                  <span className='shrink-0'>
                    {getRunModeLabel(job, t)} · {job.status}
                  </span>
                </div>
              ))}
            </div>
          ) : null}
          {pushBlocked === 'unpublished' ? (
            <p className='text-[11px] text-amber-600 dark:text-amber-400'>
              {t('dolphinNeedPublish')}
            </p>
          ) : null}
          {pushBlocked === 'no_new_version' ? (
            <p className='text-[11px] text-amber-600 dark:text-amber-400'>
              {t('dolphinNeedNewVersion', {
                pushed: dolphin?.pushed_version || 0,
              })}
            </p>
          ) : null}
          <div className='flex flex-wrap items-center gap-1.5'>
            <Button
              type='button'
              size='sm'
              variant='secondary'
              loading={copyingScript}
              onClick={async () => {
                setCopyingScript(true);
                try {
                  const script = await SyncService.getDolphinScript(taskId);
                  await writeClipboard(
                    `${script.script}\n${script.env_notes}`,
                  );
                  toast.success(t('dolphinScriptCopied'));
                } catch (error) {
                  toast.error(
                    error instanceof Error ? error.message : t('dolphinPushFailed'),
                  );
                } finally {
                  setCopyingScript(false);
                }
              }}
            >
              <Copy className='size-3.5' />
              {t('dolphinCopyScript')}
            </Button>
            {canEdit ? (
              <Button
                type='button'
                size='sm'
                variant='secondary'
                onClick={() => setPushOpen(true)}
              >
                <Upload className='size-3.5' />
                {dolphin?.binding ? t('dolphinUpdateNode') : t('dolphinPushTo')}
              </Button>
            ) : null}
            {dolphin?.binding?.console_url ? (
              <Button
                type='button'
                size='sm'
                variant='ghost'
                onClick={() =>
                  window.open(
                    dolphin.binding?.console_url,
                    '_blank',
                    'noopener,noreferrer',
                  )
                }
              >
                <ExternalLink className='size-3.5' />
                {t('dolphinOpen')}
              </Button>
            ) : null}
          </div>
          {canEdit && dolphin?.binding ? (

            <ConfirmMorph
              tone='danger'
              confirmMode='press'
              icon={<Unplug className='size-3.5' />}
              label={t('dolphinUnbind')}
              prompt={t('dolphinUnbindPrompt')}
              confirmLabel={t('dolphinUnbind')}
              cancelLabel={t('cancel')}
              pendingLabel={t('dolphinUnbindPending')}
              doneLabel={t('dolphinUnbound')}
              errorLabel={t('dolphinPushFailed')}
              onConfirm={async () => {
                await SyncService.unbindDolphin(taskId);
                await reloadDolphin();
              }}
            />
          ) : null}
        </section>
      ) : null}

      {taskId ? (
        <DolphinPushDialog
          open={pushOpen}
          onOpenChange={setPushOpen}
          taskId={taskId}
          taskName={taskName}
          taskClusterEnv={taskClusterEnv}
          status={dolphin}
          onPushed={() => void reloadDolphin()}
        />
      ) : null}
    </div>
  );
}
