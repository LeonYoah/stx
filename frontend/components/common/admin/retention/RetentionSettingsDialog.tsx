/**
 * Licensed to the Apache Software Foundation (ASF) under one or more
 * contributor license agreements.  See the NOTICE file distributed with
 * this work for additional information regarding copyright ownership.
 * The ASF licenses this file to You under the Apache License, Version 2.0
 * (the "License"); you may not use this file except in compliance with
 * the License.  You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

'use client';

import {useCallback, useEffect, useState} from 'react';
import Link from 'next/link';
import {useTranslations} from 'next-intl';
import {Loader2} from 'lucide-react';
import {AnimatedSaveIcon as Save} from '@/components/icons/animated';
import {toast} from '@/lib/toast';
import {Button} from '@/components/arc/button/button';
import {Dialog, DialogContent} from '@/components/arc/dialog/dialog';
import services from '@/lib/services';
import type {RetentionDomainKey} from '@/lib/services/admin/retention.service';
import {
  RetentionRuleEditor,
  effectiveRetentionDays,
  isRetentionRuleValid,
  type RetentionRule,
} from './RetentionRuleEditor';

import {DEFAULT_RETENTION_DAYS} from './retention-groups';

export const RETENTION_SETTINGS_HREF = '/admin/users?tab=retention';

export function RetentionSettingsDialog({
  domain,
  open,
  onOpenChange,
}: {
  domain: RetentionDomainKey;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const t = useTranslations('admin.retention');
  const commonT = useTranslations('common');
  const [rule, setRule] = useState<RetentionRule>({mode: 'inherit', days: 0});
  const [defaultDays, setDefaultDays] = useState(DEFAULT_RETENTION_DAYS);
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [loadError, setLoadError] = useState<string | null>(null);
  const name = t(`domains.${domain}.label`);

  useEffect(() => {
    if (!open) {
      return;
    }
    let active = true;
    setLoading(true);
    setLoadError(null);
    void services.adminRetention
      .getSettingsSafe()
      .then((result) => {
        if (!active) {
          return;
        }
        if (!result.success) {
          setLoadError(result.error || t('loadError'));
          return;
        }
        const item = result.data.domains.find((entry) => entry.key === domain);
        setDefaultDays(result.data.default_days);
        setRule({mode: item?.mode ?? 'inherit', days: item?.days ?? 0});
      })
      .finally(() => {
        if (active) {
          setLoading(false);
        }
      });
    return () => {
      active = false;
    };
  }, [domain, open, t]);

  const handleSave = useCallback(async () => {
    setSaving(true);
    try {
      const result = await services.adminRetention.updateSettingsSafe({
        domains: [{key: domain, mode: rule.mode, days: rule.days}],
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
  }, [domain, onOpenChange, rule, t]);

  const effective = effectiveRetentionDays(rule, defaultDays);
  const valid = isRetentionRuleValid(rule);
  const effectiveText =
    effective > 0
      ? `${t('effectiveDays', {count: effective})} · ${t(`domains.${domain}.hint`)}`
      : t('effectiveOff');
  const summary = !valid
    ? t('customDaysInvalid')
    : rule.mode === 'inherit'
      ? t('inheritSummary', {value: effectiveText})
      : effectiveText;

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        title={t('toolbarTitle', {name})}
        className='arc-compact w-[min(calc(100vw-2rem),480px)]!'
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
          <div className='space-y-3 text-sm'>
            <RetentionRuleEditor
              rule={rule}
              onChange={setRule}
              label={name}
              disabled={saving}
            />
            <p className='text-xs leading-relaxed text-muted-foreground'>
              {summary}
            </p>
          </div>
        )}
        <div className='mt-5 flex items-center justify-between gap-2 border-t border-border/70 pt-4'>
          <Link
            href={RETENTION_SETTINGS_HREF}
            className='text-xs text-muted-foreground underline-offset-4 hover:text-foreground hover:underline'
            onClick={() => onOpenChange(false)}
          >
            {t('viewAll')}
          </Link>
          <div className='flex items-center gap-2'>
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
              disabled={loading || loadError != null || saving || !valid}
              data-testid='retention-settings-save'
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
  );
}
