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

import {useCallback, useEffect, useState} from 'react';
import {useTranslations} from 'next-intl';
import {CircleHelp} from 'lucide-react';
import {AnimatedBellRingIcon as BellRing} from '@/components/icons/animated';
import {toast} from '@/lib/toast';
import {Badge} from '@/components/ui/badge';
import {Button} from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
} from '@/components/arc/dialog/dialog';
import {Label} from '@/components/ui/label';
import {Skeleton} from '@/components/ui/skeleton';
import {Tooltip, TooltipContent, TooltipTrigger} from '@/components/ui/tooltip';
import services from '@/lib/services';
import type {
  NotificationChannel,
  NotificationRecipientUser,
} from '@/lib/services/monitoring';
import type {SyncTaskAlertConfig, SyncTaskAlertRequest} from '@/lib/services/sync';
import {TaskAlertForm} from './TaskAlertForm';
import {summarizeTaskAlert} from './task-alert-utils';

export function TaskAlertDialog({
  open,
  taskId,
  taskName,
  clusterId,
  config,
  channels,
  users,
  readOnly,
  onOpenChange,
  onSaved,
}: {
  open: boolean;
  taskId: number;
  taskName?: string;
  clusterId?: number | null;
  config: SyncTaskAlertConfig | null;
  channels: NotificationChannel[];
  users: NotificationRecipientUser[];
  readOnly?: boolean;
  onOpenChange: (open: boolean) => void;
  onSaved: (config: SyncTaskAlertConfig) => void;
}) {
  const t = useTranslations('syncAlert');
  const [saving, setSaving] = useState(false);

  const save = async (request: SyncTaskAlertRequest) => {
    setSaving(true);
    try {
      const saved = await services.sync.updateTaskAlert(taskId, request);
      toast.success(t('saved'));
      onSaved(saved);
      onOpenChange(false);
    } catch (error) {
      toast.error(error instanceof Error ? error.message : String(error));
    } finally {
      setSaving(false);
    }
  };

  const remove = async () => {
    setSaving(true);
    try {
      const cleared = await services.sync.deleteTaskAlert(taskId);
      toast.success(t('deleted'));
      onSaved(cleared);
      onOpenChange(false);
    } catch (error) {

      throw error instanceof Error ? error : new Error(String(error));
    } finally {
      setSaving(false);
    }
  };

  return (
    <Dialog open={open} onOpenChange={(next) => !saving && onOpenChange(next)}>
      <DialogContent
        className='arc-compact max-h-[88vh]! w-[min(calc(100vw-2rem),640px)]!'
        aria-describedby={undefined}
        title={
          <span className='flex items-center gap-2'>
            <BellRing className='size-4 text-primary shrink-0' />
            <span>{t('dialogTitle')}</span>
            {taskName ? (
              <span className='truncate text-sm font-normal text-muted-foreground'>
                · {taskName}
              </span>
            ) : null}
          </span>
        }
      >
        <TaskAlertForm
          initial={config}
          clusterId={clusterId}
          channels={channels}
          users={users}
          saving={saving}
          readOnly={readOnly}
          onSubmit={(request) => void save(request)}
          onCancel={() => onOpenChange(false)}
          onDelete={() => void remove()}
        />
      </DialogContent>
    </Dialog>
  );
}

export function TaskAlertSection({
  taskId,
  taskName,
  clusterId,
  canEdit,
  users,
}: {
  taskId: number | null;
  taskName?: string;
  clusterId?: number | null;
  canEdit: boolean;
  users: NotificationRecipientUser[];
}) {
  const t = useTranslations('syncAlert');
  const [config, setConfig] = useState<SyncTaskAlertConfig | null>(null);
  const [channels, setChannels] = useState<NotificationChannel[]>([]);
  const [loading, setLoading] = useState(false);
  const [unavailable, setUnavailable] = useState(false);
  const [open, setOpen] = useState(false);

  const load = useCallback(async (id: number) => {
    setLoading(true);
    setUnavailable(false);
    try {
      const [loaded, channelData] = await Promise.all([
        services.sync.getTaskAlert(id),
        services.monitoring.listNotificationChannels().catch(() => ({channels: [] as NotificationChannel[]})),
      ]);
      setConfig(loaded);
      setChannels(channelData.channels ?? []);
    } catch (error) {

      const status = (error as {status?: number})?.status;
      setConfig(null);
      setUnavailable(status === 503);
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    setConfig(null);
    if (taskId) {
      void load(taskId);
    }
  }, [taskId, load]);

  if (!taskId) {
    return null;
  }

  const summary = config?.configured
    ? summarizeTaskAlert(config, channels, (rule) => t(`rule_${rule}`), t('listSeparator'))
    : null;

  return (
    <div className='space-y-1.5' data-testid='task-alert-section'>
      <div className='flex items-center gap-1'>
        <Label className='text-[11px] text-muted-foreground'>{t('sectionTitle')}</Label>
        <Tooltip>
          <TooltipTrigger asChild>
            <CircleHelp className='size-3.5 cursor-help text-muted-foreground/70' />
          </TooltipTrigger>
          <TooltipContent side='top' className='max-w-[260px] text-xs'>
            {t('sectionHint')}
          </TooltipContent>
        </Tooltip>
      </div>
      {loading && !config ? (
        <Skeleton className='h-8 w-full' />
      ) : unavailable ? (
        <p className='text-xs text-muted-foreground'>{t('unavailable')}</p>
      ) : (
        <div className='flex min-w-0 items-center gap-2 rounded-md border border-border/50 bg-background/60 px-2 py-1.5'>

          <div className='w-0 min-w-0 flex-1'>
            {summary ? (
              <Tooltip>
                <TooltipTrigger asChild>
                  <p className='truncate text-xs' data-testid='task-alert-summary'>
                    {config?.cooldown_minutes
                      ? t('summary', {rules: summary.rules, channels: summary.channels, cooldown: summary.cooldown})
                      : t('summaryNoReminder', {rules: summary.rules, channels: summary.channels})}
                  </p>
                </TooltipTrigger>
                <TooltipContent side='top' className='max-w-[300px] text-xs'>
                  {config?.cooldown_minutes
                    ? t('summary', {rules: summary.rules, channels: summary.channels, cooldown: summary.cooldown})
                    : t('summaryNoReminder', {rules: summary.rules, channels: summary.channels})}
                </TooltipContent>
              </Tooltip>
            ) : (
              <p className='truncate text-xs text-muted-foreground' data-testid='task-alert-empty'>
                {t('notConfigured')}
              </p>
            )}
          </div>
          {config?.configured && !config.enabled ? (
            <Badge variant='outline' className='shrink-0 whitespace-nowrap text-[10px]'>
              {t('disabledBadge')}
            </Badge>
          ) : null}
          <Button
            type='button'
            variant='ghost'
            size='sm'
            className='h-6 shrink-0 px-2 text-xs'
            data-testid='task-alert-open'
            disabled={!config?.configured && !canEdit}
            onClick={() => setOpen(true)}
          >
            {config?.configured ? t('edit') : t('configure')}
          </Button>
        </div>
      )}
      <TaskAlertDialog
        open={open}
        taskId={taskId}
        taskName={taskName}
        clusterId={clusterId}
        config={config}
        channels={channels}
        users={users}
        readOnly={!canEdit}
        onOpenChange={setOpen}
        onSaved={setConfig}
      />
    </div>
  );
}
