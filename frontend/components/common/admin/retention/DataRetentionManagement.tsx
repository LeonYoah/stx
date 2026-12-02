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

import {useCallback, useEffect, useMemo, useState} from 'react';
import {useTranslations} from 'next-intl';
import {CalendarClock, Loader2, Save} from 'lucide-react';
import {toast} from '@/lib/toast';
import {cn} from '@/lib/utils';
import {formatDateTimeMinuteTz} from '@/lib/timezone';
import {Button} from '@/components/arc/button/button';
import {NumberField} from '@/components/arc/number-field/number-field';
import {WorkspaceHeader} from '@/components/common/layout';
import layout from '@/components/common/layout/list-detail.module.css';
import {JobCleanupSettingsDialog} from '@/components/common/sync/job-table';
import {InspectionCleanupSettingsDialog} from '@/components/common/diagnostics/inspections/InspectionCleanupSettingsDialog';
import services from '@/lib/services';
import type {
  RetentionDomainInfo,
  RetentionDomainKey,
  RetentionSettings,
} from '@/lib/services/admin/retention.service';
import {AccountsNavTabs} from '../AccountsNavTabs';
import {
  RETENTION_MAX_DAYS,
  RetentionRuleEditor,
  effectiveRetentionDays,
  isRetentionRuleValid,
  type RetentionRule,
} from './RetentionRuleEditor';

type RuleMap = Record<RetentionDomainKey, RetentionRule>;

function toRuleMap(domains: RetentionDomainInfo[]): RuleMap {
  return Object.fromEntries(
    domains.map((item) => [item.key, {mode: item.mode, days: item.days}]),
  ) as RuleMap;
}

export function DataRetentionManagement() {
  const t = useTranslations('admin.retention');
  const commonT = useTranslations('common');
  const [settings, setSettings] = useState<RetentionSettings | null>(null);
  const [defaultDays, setDefaultDays] = useState(0);
  const [rules, setRules] = useState<RuleMap | null>(null);
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [jobCleanupOpen, setJobCleanupOpen] = useState(false);
  const [inspectionCleanupOpen, setInspectionCleanupOpen] = useState(false);

  const applySettings = useCallback((data: RetentionSettings) => {
    setSettings(data);
    setDefaultDays(data.default_days);
    setRules(toRuleMap(data.domains));
  }, []);

  useEffect(() => {
    let active = true;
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
        applySettings(result.data);
      })
      .finally(() => {
        if (active) {
          setLoading(false);
        }
      });
    return () => {
      active = false;
    };
  }, [applySettings, t]);

  const dirty = useMemo(() => {
    if (!settings || !rules) {
      return false;
    }
    if (settings.default_days !== defaultDays) {
      return true;
    }
    return settings.domains.some((item) => {
      const rule = rules[item.key];
      return (
        rule.mode !== item.mode ||
        (rule.mode === 'custom' && rule.days !== item.days)
      );
    });
  }, [defaultDays, rules, settings]);

  const valid = useMemo(
    () => !!rules && Object.values(rules).every(isRetentionRuleValid),
    [rules],
  );

  const handleSave = useCallback(async () => {
    if (!rules || !settings) {
      return;
    }
    const changedDomains = settings.domains
      .filter((item) => {
        const rule = rules[item.key];
        return (
          rule.mode !== item.mode ||
          (rule.mode === 'custom' && rule.days !== item.days)
        );
      })
      .map((item) => ({
        key: item.key,
        mode: rules[item.key].mode,
        days: rules[item.key].days,
      }));
    setSaving(true);
    try {
      const result = await services.adminRetention.updateSettingsSafe({
        ...(settings.default_days !== defaultDays
          ? {default_days: defaultDays}
          : {}),
        ...(changedDomains.length > 0 ? {domains: changedDomains} : {}),
      });
      if (!result.success) {
        toast.error(result.error || t('saveError'));
        return;
      }
      applySettings(result.data);
      toast.success(t('saveSuccess'));
    } finally {
      setSaving(false);
    }
  }, [applySettings, defaultDays, rules, settings, t]);

  return (
    <div className={cn(layout.page, layout.pageViewport)}>
      <WorkspaceHeader
        icon={<CalendarClock />}
        title={t('title')}
        subtitle={t('subtitle')}
        tabs={<AccountsNavTabs activeKey='retention' />}
        actions={
          <Button
            type='button'
            size='sm'
            onClick={() => void handleSave()}
            disabled={!dirty || !valid || saving}
            data-testid='data-retention-save'
          >
            {saving ? (
              <Loader2 className='size-3.5 animate-spin' aria-hidden />
            ) : (
              <Save className='size-3.5' aria-hidden />
            )}
            {commonT('save')}
          </Button>
        }
      />
      <div className='min-h-0 flex-1 overflow-y-auto'>
        {loading ? (
          <div
            className='flex items-center justify-center py-16 text-muted-foreground'
            role='status'
          >
            <Loader2 className='size-4 animate-spin' aria-hidden />
            <span className='ml-2 text-sm'>{commonT('loading')}</span>
          </div>
        ) : loadError || !settings || !rules ? (
          <div className='py-8 text-sm text-destructive' role='alert'>
            {loadError || t('loadError')}
          </div>
        ) : (
          <div className='mx-auto flex max-w-4xl flex-col gap-4 pb-6'>
            <section className='rounded-xl border border-border/70 bg-card p-4'>
              <div className='max-w-xs'>
                <NumberField
                  label={t('defaultDays')}
                  value={defaultDays}
                  onValueChange={setDefaultDays}
                  min={0}
                  max={RETENTION_MAX_DAYS}
                  suffix={t('daysSuffix')}
                  disabled={saving}
                  description={
                    defaultDays > 0
                      ? t('defaultDaysOn', {count: defaultDays})
                      : t('defaultDaysOff')
                  }
                />
              </div>
            </section>
            <section className='divide-y divide-border/70 rounded-xl border border-border/70 bg-card'>
              {settings.domains.map((item) => {
                const rule = rules[item.key];
                const effective = effectiveRetentionDays(rule, defaultDays);
                return (
                  <div
                    key={item.key}
                    className='grid gap-3 p-4 md:grid-cols-[minmax(0,12rem)_minmax(0,1fr)_minmax(0,12rem)] md:items-center'
                    data-testid={`retention-row-${item.key}`}
                  >
                    <div className='min-w-0'>
                      <div className='text-sm font-medium'>
                        {t(`domains.${item.key}.label`)}
                      </div>
                      <div className='text-xs text-muted-foreground'>
                        {t(`domains.${item.key}.hint`)}
                      </div>
                    </div>
                    <RetentionRuleEditor
                      rule={rule}
                      label={t(`domains.${item.key}.label`)}
                      disabled={saving}
                      onChange={(next) =>
                        setRules((prev) =>
                          prev ? {...prev, [item.key]: next} : prev,
                        )
                      }
                    />
                    <div className='min-w-0 text-xs text-muted-foreground md:text-right'>
                      <div
                        className={cn(
                          'font-medium',
                          effective > 0 ? 'text-foreground' : undefined,
                        )}
                      >
                        {isRetentionRuleValid(rule)
                          ? effective > 0
                            ? t('effectiveDays', {count: effective})
                            : t('effectiveOff')
                          : t('customDaysInvalid')}
                      </div>
                      <div className='truncate'>
                        {item.last_run_at
                          ? t('lastRun', {
                              time: formatDateTimeMinuteTz(item.last_run_at),
                              count: item.last_deleted,
                            })
                          : t('neverRun')}
                      </div>
                    </div>
                  </div>
                );
              })}
            </section>
            <section className='divide-y divide-border/70 rounded-xl border border-border/70 bg-card'>
              {[
                {
                  key: 'jobs',
                  label: t('jobInstances'),
                  hint: t('jobInstancesHint'),
                  onEdit: () => setJobCleanupOpen(true),
                },
                {
                  key: 'inspections',
                  label: t('inspections'),
                  hint: t('inspectionsHint'),
                  onEdit: () => setInspectionCleanupOpen(true),
                },
              ].map((row) => (
                <div
                  key={row.key}
                  className='flex items-center justify-between gap-3 p-4'
                >
                  <div className='min-w-0'>
                    <div className='text-sm font-medium'>{row.label}</div>
                    <div className='text-xs text-muted-foreground'>
                      {row.hint}
                    </div>
                  </div>
                  <Button
                    type='button'
                    size='sm'
                    variant='secondary'
                    onClick={row.onEdit}
                    data-testid={`retention-edit-${row.key}`}
                  >
                    {t('edit')}
                  </Button>
                </div>
              ))}
            </section>
          </div>
        )}
      </div>
      <JobCleanupSettingsDialog
        open={jobCleanupOpen}
        onOpenChange={setJobCleanupOpen}
      />
      <InspectionCleanupSettingsDialog
        open={inspectionCleanupOpen}
        onOpenChange={setInspectionCleanupOpen}
      />
    </div>
  );
}
