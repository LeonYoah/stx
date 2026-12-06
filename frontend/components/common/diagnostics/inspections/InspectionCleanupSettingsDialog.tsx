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
import {Loader2} from 'lucide-react';
import {AnimatedSaveIcon as Save} from '@/components/icons/animated';
import {toast} from '@/lib/toast';
import {Button} from '@/components/arc/button/button';
import {Dialog, DialogContent} from '@/components/arc/dialog/dialog';
import {NumberField} from '@/components/arc/number-field/number-field';
import services from '@/lib/services';

export interface InspectionCleanupSettingsDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  advancedOnly?: boolean;
}

export function InspectionCleanupSettingsDialog({
  open,
  onOpenChange,
  advancedOnly = false,
}: InspectionCleanupSettingsDialogProps) {
  const t = useTranslations('diagnosticsCenter.inspections.cleanupSettings');
  const commonT = useTranslations('common');
  const [retentionDays, setRetentionDays] = useState(0);
  const [maxReports, setMaxReports] = useState(0);
  const [followDefault, setFollowDefault] = useState(false);
  const [defaultDays, setDefaultDays] = useState(0);
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [loadError, setLoadError] = useState<string | null>(null);

  useEffect(() => {
    if (!open) {
      return;
    }
    let active = true;
    setLoading(true);
    setLoadError(null);
    void services.diagnostics
      .getInspectionCleanupSettingsSafe()
      .then((result) => {
        if (!active) {
          return;
        }
        if (!result.success || !result.data) {
          setLoadError(result.error || t('loadError'));
          return;
        }
        setRetentionDays(result.data.retention_days ?? 0);
        setMaxReports(result.data.max_reports ?? 0);
        setFollowDefault(result.data.follow_default_days ?? false);
        setDefaultDays(result.data.default_days ?? 0);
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

  const handleSave = useCallback(async () => {
    if (saving) {
      return;
    }
    setSaving(true);
    try {
      const result =
        await services.diagnostics.updateInspectionCleanupSettingsSafe({
          retention_days: retentionDays,
          max_reports: maxReports,
          follow_default_days: followDefault,
        });
      if (!result.success) {
        toast.error(result.error || t('saveError'));
        return;
      }
      toast.success(t('saveSuccess'));
      onOpenChange(false);
    } finally {
      setSaving(false);
    }
  }, [followDefault, maxReports, onOpenChange, retentionDays, saving, t]);

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        title={advancedOnly ? t('advancedTitle') : t('title')}
        className='w-[min(calc(100vw-2rem),520px)]!'
        bodyClassName='max-h-[min(70dvh,480px)] overflow-y-auto'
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
            {followDefault && !advancedOnly ? (
              <p className='text-xs leading-relaxed text-muted-foreground'>
                {t('followsDefault', {count: defaultDays})}
              </p>
            ) : null}
            {advancedOnly ? null : (
              <NumberField
                label={t('retentionDays')}
                description={
                  retentionDays > 0
                    ? t('retentionDaysActive', {count: retentionDays})
                    : t('retentionDaysDisabled')
                }
                value={retentionDays}
                onValueChange={(value) => {
                  setRetentionDays(value);
                  setFollowDefault(false);
                }}
                min={0}
                max={3650}
                suffix={t('daysSuffix')}
                disabled={saving}
              />
            )}
            <NumberField
              label={t('maxReports')}
              description={
                maxReports > 0
                  ? t('maxReportsActive', {count: maxReports})
                  : t('maxReportsDisabled')
              }
              value={maxReports}
              onValueChange={setMaxReports}
              min={0}
              max={100000}
              disabled={saving}
            />
            <p className='text-xs leading-relaxed text-muted-foreground'>
              {t('runningNeverCleaned')}
            </p>
          </div>
        )}
        <div className='mt-5 flex items-center justify-end gap-2 border-t border-border/70 pt-4'>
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
            disabled={loading || loadError != null || saving}
            data-testid='cleanup-settings-save'
          >
            {saving ? (
              <Loader2 className='size-3.5 animate-spin' aria-hidden />
            ) : (
              <Save className='size-3.5' aria-hidden />
            )}
            {commonT('save')}
          </Button>
        </div>
      </DialogContent>
    </Dialog>
  );
}
