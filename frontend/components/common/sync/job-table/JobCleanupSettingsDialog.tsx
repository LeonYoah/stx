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
import {Eraser, Loader2} from 'lucide-react';
import {AnimatedSaveIcon as Save} from '@/components/icons/animated';
import {toast} from '@/lib/toast';
import {Button} from '@/components/arc/button/button';
import {Dialog, DialogContent} from '@/components/arc/dialog/dialog';
import {Switch} from '@/components/arc/switch/switch';
import {HelpPopover} from '@/components/common/layout/HelpPopover';
import {NumberField} from '@/components/arc/number-field/number-field';
import {ConfirmDialog} from '@/components/common/layout/ConfirmDialog';
import {formatDateTimeMinuteTz} from '@/lib/timezone';
import services from '@/lib/services';
import type {
  SyncJobCleanupReason,
  SyncJobCleanupRunResult,
  UpdateSyncJobCleanupSettingsRequest,
} from '@/lib/services/sync';
import {
  isJobCleanupMinKeepValid,
  JobCleanupRuleFields,
} from './JobCleanupRuleFields';

const EMPTY_FORM: UpdateSyncJobCleanupSettingsRequest = {
  enabled: false,
  retention_days: 0,
  success_retention_days: null,
  canceled_retention_days: null,
  failed_retention_days: null,
  preview_retention_days: 0,
  max_instances_per_task: 0,
  min_keep_per_task: 0,
  follow_default_days: false,
};

const REASONS: SyncJobCleanupReason[] = [
  'success',
  'canceled',
  'failed',
  'preview',
  'max_instances',
];

function errorMessage(error: unknown, fallback: string): string {
  return error instanceof Error && error.message ? error.message : fallback;
}

export interface JobCleanupSettingsDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onCleaned?: () => void;
  advancedOnly?: boolean;
}

export function JobCleanupSettingsDialog({
  open,
  onOpenChange,
  onCleaned,
  advancedOnly = false,
}: JobCleanupSettingsDialogProps) {
  const t = useTranslations('jobTable.cleanup');
  const commonT = useTranslations('common');
  const [form, setForm] = useState(EMPTY_FORM);
  const [defaultDays, setDefaultDays] = useState(0);
  const [lastRun, setLastRun] = useState<{at: string; count: number} | null>(
    null,
  );
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [running, setRunning] = useState(false);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [preview, setPreview] = useState<SyncJobCleanupRunResult | null>(null);

  useEffect(() => {
    if (!open) {
      return;
    }
    let active = true;
    setLoading(true);
    setLoadError(null);
    services.sync
      .getJobCleanupSettings()
      .then((data) => {
        if (!active) {
          return;
        }
        setForm({
          enabled: data.enabled,
          retention_days: data.retention_days,
          success_retention_days: data.success_retention_days ?? null,
          canceled_retention_days: data.canceled_retention_days ?? null,
          failed_retention_days: data.failed_retention_days ?? null,
          preview_retention_days: data.preview_retention_days,
          max_instances_per_task: data.max_instances_per_task,
          min_keep_per_task: data.min_keep_per_task,
          follow_default_days: data.follow_default_days ?? false,
        });
        setDefaultDays(data.default_days ?? 0);
        setLastRun(
          data.last_run_at
            ? {at: data.last_run_at, count: data.last_run_deleted}
            : null,
        );
      })
      .catch((error: unknown) => {
        if (active) {
          setLoadError(errorMessage(error, t('loadError')));
        }
      })
      .finally(() => {
        if (active) {
          setLoading(false);
        }
      });
    return () => {
      active = false;
    };
  }, [open, t]);

  const patch = (next: Partial<UpdateSyncJobCleanupSettingsRequest>) =>
    setForm((prev) => ({
      ...prev,
      ...next,
      ...('retention_days' in next ? {follow_default_days: false} : {}),
    }));

  const handleSave = useCallback(async () => {
    setSaving(true);
    try {
      await services.sync.updateJobCleanupSettings(form);
      toast.success(t('saveSuccess'));
      onOpenChange(false);
    } catch (error) {
      toast.error(errorMessage(error, t('saveError')));
    } finally {
      setSaving(false);
    }
  }, [form, onOpenChange, t]);

  const handleDryRun = useCallback(async () => {
    setRunning(true);
    try {
      const result = await services.sync.runJobCleanup(true);
      if (result.matched === 0) {
        toast.info(t('nothingToClean'));
        return;
      }
      setPreview(result);
    } catch (error) {
      toast.error(errorMessage(error, t('dryRunError')));
    } finally {
      setRunning(false);
    }
  }, [t]);

  const handleRun = useCallback(async () => {
    setPreview(null);
    setRunning(true);
    try {
      const result = await services.sync.runJobCleanup(false);
      toast.success(t('runOk', {count: result.deleted}));
      setLastRun({at: new Date().toISOString(), count: result.deleted});
      onCleaned?.();
    } catch (error) {
      toast.error(errorMessage(error, t('runError')));
    } finally {
      setRunning(false);
    }
  }, [onCleaned, t]);

  const busy = saving || running;
  const breakdown = preview
    ? REASONS.filter((reason) => (preview.by_reason[reason] ?? 0) > 0)
        .map((reason) =>
          t(`reason.${reason}`, {count: preview.by_reason[reason] ?? 0}),
        )
        .join(' · ')
    : '';

  const formValid = isJobCleanupMinKeepValid(form);

  return (
    <>
      <Dialog open={open && preview === null} onOpenChange={onOpenChange}>
        <DialogContent
          title={advancedOnly ? t('advancedTitle') : t('title')}
          className='w-[min(calc(100vw-2rem),560px)]!'
          bodyClassName='max-h-[min(70dvh,560px)] overflow-y-auto'
        >
          {loading ? (
            <div
              className='flex items-center justify-center py-10 text-muted-foreground'
              role='status'
            >
              <Loader2 className='size-4 animate-spin' aria-hidden />
              <span className='ml-2 text-sm'>{commonT('loading')}</span>
            </div>
          ) : loadError ? (
            <div className='py-6 text-sm text-destructive' role='alert'>
              {loadError}
            </div>
          ) : (
            <div className='space-y-4 text-sm'>
              <p className='text-xs leading-relaxed text-muted-foreground'>
                {t('description')}
              </p>
              {form.follow_default_days && !advancedOnly ? (
                <p className='text-xs leading-relaxed text-muted-foreground'>
                  {t('followsDefault', {count: defaultDays})}
                </p>
              ) : null}
              <div
                className={advancedOnly ? 'hidden' : 'flex items-center gap-2'}
              >
                <Switch
                  label={t('enabled')}
                  checked={form.enabled}
                  onCheckedChange={(checked) => patch({enabled: checked})}
                  disabled={busy}
                  data-testid='job-cleanup-enabled'
                />
                <HelpPopover label={t('enabled')} content={t('enabledHint')} />
              </div>
              <JobCleanupRuleFields
                value={form}
                onChange={patch}
                disabled={busy}
                testIdPrefix='job-cleanup'
                advancedOnly={advancedOnly}
                previewDays={form.preview_retention_days}
                advancedExtra={
                  <NumberField
                    label={t('previewDays')}
                    value={form.preview_retention_days}
                    onValueChange={(value) =>
                      patch({preview_retention_days: value})
                    }
                    min={0}
                    max={3650}
                    suffix={t('daysSuffix')}
                    disabled={busy}
                    data-testid='job-cleanup-preview_retention_days'
                  />
                }
              />
              {lastRun ? (
                <p className='text-xs text-muted-foreground tabular-nums'>
                  {t('lastRun', {
                    time: formatDateTimeMinuteTz(lastRun.at),
                    count: lastRun.count,
                  })}
                </p>
              ) : null}
            </div>
          )}
          <div className='mt-5 flex items-center gap-2 border-t border-border/70 pt-4'>
            <Button
              type='button'
              variant='secondary'
              size='sm'
              onClick={() => void handleDryRun()}
              disabled={loading || loadError != null || busy}
              data-testid='job-cleanup-run'
            >
              {running ? (
                <Loader2 className='size-3.5 animate-spin' aria-hidden />
              ) : (
                <Eraser className='size-3.5' aria-hidden />
              )}
              {t('runNow')}
            </Button>
            <div className='ml-auto flex items-center gap-2'>
              <Button
                type='button'
                variant='ghost'
                size='sm'
                onClick={() => onOpenChange(false)}
              >
                {commonT('cancel')}
              </Button>
              <Button
                type='button'
                size='sm'
                onClick={() => void handleSave()}
                disabled={loading || loadError != null || busy || !formValid}
                data-testid='job-cleanup-save'
              >
                {saving ? (
                  <Loader2 className='size-3.5 animate-spin' aria-hidden />
                ) : (
                  <Save className='size-3.5' aria-hidden />
                )}
                {commonT('save')}
              </Button>
            </div>
          </div>
        </DialogContent>
      </Dialog>
      <ConfirmDialog
        open={preview !== null}
        onOpenChange={(next) => {
          if (!next) {
            setPreview(null);
          }
        }}
        title={t('confirmTitle')}
        description={`${t('confirmDesc', {count: preview?.matched ?? 0, breakdown})}${
          preview?.truncated
            ? ` ${t('confirmTruncated', {count: preview.matched})}`
            : ''
        }`}
        cancelLabel={commonT('cancel')}
        confirmLabel={t('confirmAction', {count: preview?.matched ?? 0})}
        confirmVariant='danger'
        onConfirm={() => void handleRun()}
        confirmTestId='job-cleanup-confirm'
      />
    </>
  );
}
