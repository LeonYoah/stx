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
import {Loader2} from 'lucide-react';
import {
  AnimatedSaveIcon as Save,
  AnimatedSlidersHorizontalIcon as SlidersHorizontal,
} from '@/components/icons/animated';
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
import type {SyncJobCleanupSettings} from '@/lib/services/sync';
import type {DiagnosticsInspectionCleanupSettings} from '@/lib/services/diagnostics/types';
import {AccountsNavTabs} from '../AccountsNavTabs';
import {
  RETENTION_MAX_DAYS,
  RetentionRuleEditor,
  effectiveRetentionDays,
  isRetentionRuleValid,
  type RetentionRule,
} from './RetentionRuleEditor';

type RuleMap = Record<RetentionDomainKey, RetentionRule>;

function jobRuleOf(settings: SyncJobCleanupSettings): RetentionRule {
  if (!settings.enabled) {
    return {mode: 'never', days: settings.retention_days};
  }
  return {
    mode: settings.follow_default_days ? 'inherit' : 'custom',
    days: settings.retention_days,
  };
}

function inspectionRuleOf(
  settings: DiagnosticsInspectionCleanupSettings,
): RetentionRule {
  if (settings.follow_default_days) {
    return {mode: 'inherit', days: settings.retention_days};
  }
  if (settings.retention_days === 0 && settings.max_reports === 0) {
    return {mode: 'never', days: 0};
  }
  return {mode: 'custom', days: settings.retention_days};
}

function sameRule(a: RetentionRule, b: RetentionRule): boolean {
  return a.mode === b.mode && (a.mode !== 'custom' || a.days === b.days);
}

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
  const [jobSettings, setJobSettings] = useState<SyncJobCleanupSettings | null>(
    null,
  );
  const [jobRule, setJobRule] = useState<RetentionRule | null>(null);
  const [inspectionSettings, setInspectionSettings] =
    useState<DiagnosticsInspectionCleanupSettings | null>(null);
  const [inspectionRule, setInspectionRule] = useState<RetentionRule | null>(
    null,
  );

  const loadCleanupSettings = useCallback(
    async (keep?: {job?: boolean; inspection?: boolean}) => {
      const [job, inspection] = await Promise.all([
        services.sync.getJobCleanupSettings().catch(() => null),
        services.diagnostics.getInspectionCleanupSettingsSafe(),
      ]);
      setJobSettings(job);
      if (!keep?.job) {
        setJobRule(job ? jobRuleOf(job) : null);
      }
      const inspectionData =
        inspection.success && inspection.data ? inspection.data : null;
      setInspectionSettings(inspectionData);
      if (!keep?.inspection) {
        setInspectionRule(
          inspectionData ? inspectionRuleOf(inspectionData) : null,
        );
      }
    },
    [],
  );

  useEffect(() => {
    void loadCleanupSettings();
  }, [loadCleanupSettings]);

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

  const jobDirty =
    !!jobSettings && !!jobRule && !sameRule(jobRule, jobRuleOf(jobSettings));
  const inspectionDirty =
    !!inspectionSettings &&
    !!inspectionRule &&
    !sameRule(inspectionRule, inspectionRuleOf(inspectionSettings));

  const dirty = useMemo(() => {
    if (!settings || !rules) {
      return false;
    }
    if (settings.default_days !== defaultDays || jobDirty || inspectionDirty) {
      return true;
    }
    return settings.domains.some((item) => {
      const rule = rules[item.key];
      return (
        rule.mode !== item.mode ||
        (rule.mode === 'custom' && rule.days !== item.days)
      );
    });
  }, [defaultDays, inspectionDirty, jobDirty, rules, settings]);

  const valid = useMemo(
    () =>
      !!rules &&
      Object.values(rules).every((rule) => isRetentionRuleValid(rule)) &&
      (!jobRule || isRetentionRuleValid(jobRule, 0)) &&
      (!inspectionRule || isRetentionRuleValid(inspectionRule, 0)),
    [inspectionRule, jobRule, rules],
  );

  const saveCleanupRules = useCallback(async () => {
    if (jobDirty && jobRule) {
      const latest = await services.sync.getJobCleanupSettings();
      const {
        last_run_at: _lastRunAt,
        last_run_deleted: _lastRunDeleted,
        updated_at: _updatedAt,
        default_days: _defaultDays,
        ...base
      } = latest;
      await services.sync.updateJobCleanupSettings({
        ...base,
        enabled: jobRule.mode !== 'never',
        follow_default_days: jobRule.mode === 'inherit',
        retention_days:
          jobRule.mode === 'custom' ? jobRule.days : latest.retention_days,
      });
    }
    if (inspectionDirty && inspectionRule) {
      const latest =
        await services.diagnostics.getInspectionCleanupSettingsSafe();
      if (!latest.success || !latest.data) {
        throw new Error(latest.error || t('saveError'));
      }
      const never = inspectionRule.mode === 'never';
      const result =
        await services.diagnostics.updateInspectionCleanupSettingsSafe({
          retention_days: never
            ? 0
            : inspectionRule.mode === 'custom'
              ? inspectionRule.days
              : latest.data.retention_days,
          max_reports: never ? 0 : latest.data.max_reports,
          follow_default_days: inspectionRule.mode === 'inherit',
        });
      if (!result.success) {
        throw new Error(result.error || t('saveError'));
      }
    }
  }, [inspectionDirty, inspectionRule, jobDirty, jobRule, t]);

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
      await saveCleanupRules();
      if (settings.default_days !== defaultDays || changedDomains.length > 0) {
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
      }
      await loadCleanupSettings();
      toast.success(t('saveSuccess'));
    } catch (error) {
      toast.error(
        error instanceof Error && error.message
          ? error.message
          : t('saveError'),
      );
    } finally {
      setSaving(false);
    }
  }, [
    applySettings,
    defaultDays,
    loadCleanupSettings,
    rules,
    saveCleanupRules,
    settings,
    t,
  ]);

  return (
    <div className={cn(layout.page, layout.pageViewport)}>
      <WorkspaceHeader
        iconKey='retention'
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
                  rule: jobRule,
                  setRule: setJobRule,
                  lastRunAt: jobSettings?.last_run_at,
                  lastDeleted: jobSettings?.last_run_deleted ?? 0,
                  previewDays: jobSettings?.preview_retention_days ?? 0,
                  onAdvanced: () => setJobCleanupOpen(true),
                },
                {
                  key: 'inspections',
                  label: t('inspections'),
                  hint: t('inspectionsHint'),
                  rule: inspectionRule,
                  setRule: setInspectionRule,
                  lastRunAt: undefined,
                  lastDeleted: 0,
                  previewDays: 0,
                  onAdvanced: () => setInspectionCleanupOpen(true),
                },
              ].map((row) => {
                const effective = row.rule
                  ? effectiveRetentionDays(row.rule, defaultDays)
                  : 0;
                return (
                  <div
                    key={row.key}
                    className='grid gap-3 p-4 md:grid-cols-[minmax(0,12rem)_minmax(0,1fr)_minmax(0,12rem)] md:items-center'
                    data-testid={`retention-row-${row.key}`}
                  >
                    <div className='min-w-0'>
                      <div className='text-sm font-medium'>{row.label}</div>
                      <div className='text-xs text-muted-foreground'>
                        {row.hint}
                      </div>
                    </div>
                    {row.rule ? (
                      <RetentionRuleEditor
                        rule={row.rule}
                        label={row.label}
                        disabled={saving}
                        minDays={0}
                        onChange={row.setRule}
                      />
                    ) : (
                      <div />
                    )}
                    <div className='min-w-0 text-xs text-muted-foreground md:text-right'>
                      <div
                        className={cn(
                          'font-medium',
                          effective > 0 ? 'text-foreground' : undefined,
                        )}
                      >
                        {!row.rule || row.rule.mode === 'never'
                          ? t('effectiveOff')
                          : effective > 0
                            ? t('effectiveDays', {count: effective})
                            : row.previewDays > 0
                              ? t('effectivePreviewOnly', {
                                  count: row.previewDays,
                                })
                              : t('effectiveNoTime')}
                      </div>
                      {row.key === 'jobs' ? (
                        <div className='truncate'>
                          {row.lastRunAt
                            ? t('lastRun', {
                                time: formatDateTimeMinuteTz(row.lastRunAt),
                                count: row.lastDeleted,
                              })
                            : t('neverRun')}
                        </div>
                      ) : null}
                      <Button
                        type='button'
                        size='sm'
                        variant='ghost'
                        className='mt-1 md:-mr-2'
                        onClick={row.onAdvanced}
                        disabled={saving}
                        data-testid={`retention-advanced-${row.key}`}
                      >
                        <SlidersHorizontal className='size-3.5' aria-hidden />
                        {t('advanced')}
                      </Button>
                    </div>
                  </div>
                );
              })}
            </section>
          </div>
        )}
      </div>
      <JobCleanupSettingsDialog
        open={jobCleanupOpen}
        advancedOnly
        onOpenChange={(open) => {
          setJobCleanupOpen(open);
          if (!open) {
            void loadCleanupSettings({job: jobDirty, inspection: true});
          }
        }}
      />
      <InspectionCleanupSettingsDialog
        open={inspectionCleanupOpen}
        advancedOnly
        onOpenChange={(open) => {
          setInspectionCleanupOpen(open);
          if (!open) {
            void loadCleanupSettings({job: true, inspection: inspectionDirty});
          }
        }}
      />
    </div>
  );
}
