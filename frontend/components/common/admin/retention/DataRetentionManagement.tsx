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
import {RetentionGroupAdvancedDialog} from './RetentionGroupAdvancedDialog';
import {
  DEFAULT_RETENTION_DAYS,
  RETENTION_GROUPS,
  getRetentionGroup,
  inspectionRuleOf,
  jobRuleOf,
  resolveUnifiedRule,
  sameRetentionRule,
  summarizeDomainRuns,
  type RetentionAdvancedGroupKey,
  type RetentionGroupConfig,
} from './retention-groups';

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
  const [defaultDays, setDefaultDays] = useState(DEFAULT_RETENTION_DAYS);
  const [rules, setRules] = useState<RuleMap | null>(null);
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [jobCleanupOpen, setJobCleanupOpen] = useState(false);
  const [advancedGroup, setAdvancedGroup] =
    useState<RetentionAdvancedGroupKey | null>(null);
  const [jobSettings, setJobSettings] = useState<SyncJobCleanupSettings | null>(
    null,
  );
  const [jobRule, setJobRule] = useState<RetentionRule | null>(null);
  const [inspectionSettings, setInspectionSettings] =
    useState<DiagnosticsInspectionCleanupSettings | null>(null);
  const [inspectionRule, setInspectionRule] = useState<RetentionRule | null>(
    null,
  );

  const applySettings = useCallback((data: RetentionSettings) => {
    setSettings(data);
    setDefaultDays(data.default_days);
    setRules(toRuleMap(data.domains));
  }, []);

  const loadAll = useCallback(async () => {
    const [retentionRes, jobRes, inspectionRes] = await Promise.all([
      services.adminRetention.getSettingsSafe(),
      services.sync.getJobCleanupSettings().catch(() => null),
      services.diagnostics.getInspectionCleanupSettingsSafe(),
    ]);
    return {retentionRes, jobRes, inspectionRes};
  }, []);

  useEffect(() => {
    let active = true;
    void loadAll()
      .then(({retentionRes, jobRes, inspectionRes}) => {
        if (!active) {
          return;
        }
        if (!retentionRes.success) {
          setLoadError(retentionRes.error || t('loadError'));
          return;
        }
        applySettings(retentionRes.data);
        setJobSettings(jobRes);
        setJobRule(jobRes ? jobRuleOf(jobRes) : null);
        const inspectionData =
          inspectionRes.success && inspectionRes.data
            ? inspectionRes.data
            : null;
        setInspectionSettings(inspectionData);
        setInspectionRule(
          inspectionData ? inspectionRuleOf(inspectionData) : null,
        );
      })
      .finally(() => {
        if (active) {
          setLoading(false);
        }
      });
    return () => {
      active = false;
    };
  }, [applySettings, loadAll, t]);

  const reloadJobSettings = useCallback(async (keepDraft: boolean) => {
    const job = await services.sync.getJobCleanupSettings().catch(() => null);
    setJobSettings(job);
    if (!keepDraft) {
      setJobRule(job ? jobRuleOf(job) : null);
    }
  }, []);

  const reloadGroupAfterAdvancedSave = useCallback(
    async (groupKey: RetentionAdvancedGroupKey) => {
      const group = getRetentionGroup(groupKey);
      const [retentionRes, inspectionRes] = await Promise.all([
        services.adminRetention.getSettingsSafe(),
        group.includesInspections
          ? services.diagnostics.getInspectionCleanupSettingsSafe()
          : Promise.resolve(null),
      ]);
      if (retentionRes.success) {
        const latestMap = toRuleMap(retentionRes.data.domains);
        setSettings((prev) => {
          const defaultDirty =
            prev !== null && prev.default_days !== defaultDays;
          if (!defaultDirty) {
            setDefaultDays(retentionRes.data.default_days);
          }
          return retentionRes.data;
        });
        setRules((prev) => {
          if (!prev) {
            return latestMap;
          }
          const next = {...prev};
          for (const key of group.domains) {
            next[key] = latestMap[key];
          }
          return next;
        });
      }
      if (inspectionRes?.success && inspectionRes.data) {
        setInspectionSettings(inspectionRes.data);
        setInspectionRule(inspectionRuleOf(inspectionRes.data));
      }
    },
    [defaultDays],
  );

  const jobDirty =
    !!jobSettings &&
    !!jobRule &&
    !sameRetentionRule(jobRule, jobRuleOf(jobSettings));
  const inspectionDirty =
    !!inspectionSettings &&
    !!inspectionRule &&
    !sameRetentionRule(inspectionRule, inspectionRuleOf(inspectionSettings));

  const dirty = useMemo(() => {
    if (!settings || !rules) {
      return false;
    }
    if (settings.default_days !== defaultDays || jobDirty || inspectionDirty) {
      return true;
    }
    return settings.domains.some(
      (item) =>
        !sameRetentionRule(rules[item.key], {mode: item.mode, days: item.days}),
    );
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
      .filter(
        (item) =>
          !sameRetentionRule(rules[item.key], {
            mode: item.mode,
            days: item.days,
          }),
      )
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
      const {jobRes, inspectionRes} = await loadAll();
      setJobSettings(jobRes);
      setJobRule(jobRes ? jobRuleOf(jobRes) : null);
      const inspectionData =
        inspectionRes.success && inspectionRes.data ? inspectionRes.data : null;
      setInspectionSettings(inspectionData);
      setInspectionRule(
        inspectionData ? inspectionRuleOf(inspectionData) : null,
      );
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
  }, [applySettings, defaultDays, loadAll, rules, saveCleanupRules, settings, t]);

  const formatRuleShort = useCallback(
    (rule: RetentionRule, allowNoTime = false): string => {
      if (rule.mode === 'never') {
        return t('effectiveOff');
      }
      const effective = effectiveRetentionDays(rule, defaultDays);
      if (effective > 0) {
        return t('effectiveDays', {count: effective});
      }
      return allowNoTime ? t('effectiveNoTime') : t('effectiveOff');
    },
    [defaultDays, t],
  );

  const handleGroupRuleChange = useCallback(
    (group: RetentionGroupConfig, next: RetentionRule) => {
      if (group.includesJobs) {
        setJobRule(next);
        return;
      }
      if (group.domains.length > 0) {
        setRules((prev) => {
          if (!prev) {
            return prev;
          }
          const updated = {...prev};
          for (const key of group.domains) {
            updated[key] = next;
          }
          return updated;
        });
      }
      if (group.includesInspections) {
        setInspectionRule(next);
      }
    },
    [],
  );

  const handleUnifyGroup = useCallback(
    (group: RetentionGroupConfig) => {
      if (!rules) {
        return;
      }
      const primaryKey = group.domains[0];
      const primaryRule =
        primaryKey && rules[primaryKey] && isRetentionRuleValid(rules[primaryKey])
          ? rules[primaryKey]
          : ({mode: 'inherit', days: 0} satisfies RetentionRule);
      handleGroupRuleChange(group, primaryRule);
    },
    [handleGroupRuleChange, rules],
  );

  const domainInfoByKey = useMemo(() => {
    const map = new Map<RetentionDomainKey, RetentionDomainInfo>();
    for (const item of settings?.domains ?? []) {
      map.set(item.key, item);
    }
    return map;
  }, [settings]);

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
            className='w-full rounded-[var(--radius-panel)] border border-border/70 bg-card'
            role='status'
            aria-label={commonT('loading')}
            data-testid='data-retention-skeleton'
          >
            <div className='p-4 md:px-5'>
              <div className='h-4 w-28 animate-pulse rounded bg-muted/60' />
              <div className='mt-2 h-8 w-56 animate-pulse rounded-[var(--radius-control)] bg-muted/50' />
            </div>
            <div className='divide-y divide-border/70 border-t-[0.5px] border-border/80'>
              {RETENTION_GROUPS.map((group) => (
                <div
                  key={group.key}
                  className='grid gap-3 p-4 md:grid-cols-[minmax(0,14rem)_minmax(0,1fr)_minmax(0,20rem)] md:items-center md:px-5 lg:grid-cols-[minmax(0,16rem)_minmax(0,1fr)_minmax(0,22rem)]'
                >
                  <div className='space-y-2'>
                    <div className='h-4 w-24 animate-pulse rounded bg-muted/60' />
                    <div className='h-3 w-40 animate-pulse rounded bg-muted/40' />
                  </div>
                  <div className='h-8 w-52 animate-pulse rounded-[var(--radius-control)] bg-muted/50' />
                  <div className='space-y-2 md:ml-auto'>
                    <div className='h-4 w-20 animate-pulse rounded bg-muted/60' />
                    <div className='h-3 w-28 animate-pulse rounded bg-muted/40' />
                  </div>
                </div>
              ))}
            </div>
          </div>
        ) : loadError || !settings || !rules ? (
          <div className='py-8 text-sm text-destructive' role='alert'>
            {loadError || t('loadError')}
          </div>
        ) : (
          <div
            className='flex w-full flex-col pb-6'
            data-testid='data-retention-content'
          >
            <section className='rounded-[var(--radius-panel)] border border-border/70 bg-card'>
              <div className='p-4 md:px-5'>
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
              </div>
              <div className='divide-y divide-border/70 border-t-[0.5px] border-border/80'>
                {RETENTION_GROUPS.map((group) => {
                  const groupLabel = t(`groups.${group.key}.label`);
                  const groupHint = t(`groups.${group.key}.hint`);

                  const memberRules: RetentionRule[] = [];
                  for (const key of group.domains) {
                    if (rules[key]) {
                      memberRules.push(rules[key]);
                    }
                  }
                  if (group.includesInspections && inspectionRule) {
                    memberRules.push(inspectionRule);
                  }
                  if (group.includesJobs && jobRule) {
                    memberRules.push(jobRule);
                  }

                  const unifiedRule = resolveUnifiedRule(memberRules);
                  const isMixed =
                    memberRules.length > 1 && unifiedRule === null;
                  const effective = unifiedRule
                    ? effectiveRetentionDays(unifiedRule, defaultDays)
                    : 0;
                  const minDays = group.includesJobs ? 0 : 1;
                  const unifiedValid =
                    unifiedRule !== null &&
                    isRetentionRuleValid(unifiedRule, minDays);

                  const groupDomainItems = group.domains
                    .map((key) => domainInfoByKey.get(key))
                    .filter((item): item is RetentionDomainInfo => !!item);
                  const runSummary = group.includesJobs
                    ? {
                        lastRunAt: jobSettings?.last_run_at ?? null,
                        lastDeleted: jobSettings?.last_run_deleted ?? 0,
                      }
                    : summarizeDomainRuns(groupDomainItems);

                  const previewDays = group.includesJobs
                    ? (jobSettings?.preview_retention_days ?? 0)
                    : 0;
                  const maxReports = group.includesInspections
                    ? (inspectionSettings?.max_reports ?? 0)
                    : 0;

                  const mixedItems: Array<{label: string; value: string}> = [];
                  if (isMixed) {
                    for (const key of group.domains) {
                      if (rules[key]) {
                        mixedItems.push({
                          label: t(`domains.${key}.label`),
                          value: formatRuleShort(rules[key]),
                        });
                      }
                    }
                    if (group.includesInspections && inspectionRule) {
                      mixedItems.push({
                        label: t('inspections'),
                        value: formatRuleShort(inspectionRule, true),
                      });
                    }
                  }

                  const effectiveLabel = isMixed
                    ? t('mixedStatus')
                    : !unifiedRule
                      ? t('effectiveOff')
                      : !unifiedValid
                        ? t('customDaysInvalid')
                        : unifiedRule.mode === 'never'
                          ? t('effectiveOff')
                          : effective > 0
                            ? t('effectiveDays', {count: effective})
                            : previewDays > 0
                              ? t('effectivePreviewOnly', {count: previewDays})
                              : group.includesJobs
                                ? t('effectiveNoTime')
                                : t('effectiveOff');

                  return (
                    <div
                      key={group.key}
                      className='grid gap-3 p-4 md:grid-cols-[minmax(0,14rem)_minmax(0,1fr)_minmax(0,20rem)] md:items-center md:px-5 lg:grid-cols-[minmax(0,16rem)_minmax(0,1fr)_minmax(0,22rem)]'
                      data-testid={`retention-row-${group.key}`}
                    >
                      <div className='min-w-0'>
                        <div className='text-sm font-medium'>{groupLabel}</div>
                        <div className='text-xs text-muted-foreground'>
                          {groupHint}
                        </div>
                      </div>
                      {isMixed ? (
                        <div className='flex flex-wrap items-center gap-x-3 gap-y-2'>
                          <div className='text-xs leading-relaxed text-muted-foreground tabular-nums'>
                            {mixedItems
                              .map((entry) =>
                                t('mixedItem', {
                                  label: entry.label,
                                  value: entry.value,
                                }),
                              )
                              .join(' · ')}
                          </div>
                          <Button
                            type='button'
                            size='sm'
                            variant='secondary'
                            disabled={saving}
                            onClick={() => handleUnifyGroup(group)}
                            data-testid={`retention-unify-${group.key}`}
                          >
                            {t('unifyGroup')}
                          </Button>
                        </div>
                      ) : unifiedRule ? (
                        <RetentionRuleEditor
                          rule={unifiedRule}
                          label={groupLabel}
                          disabled={saving}
                          minDays={minDays}
                          onChange={(next) => handleGroupRuleChange(group, next)}
                        />
                      ) : (
                        <div />
                      )}
                      <div className='min-w-0 text-xs tabular-nums text-muted-foreground md:text-right'>
                        <div
                          className={cn(
                            'font-medium',
                            isMixed || effective > 0
                              ? 'text-foreground'
                              : undefined,
                          )}
                        >
                          {effectiveLabel}
                        </div>
                        {group.includesInspections && maxReports > 0 ? (
                          <div className='leading-relaxed'>
                            {t('inspectionMaxReportsSummary', {
                              count: maxReports,
                            })}
                          </div>
                        ) : null}
                        <div
                          className='leading-relaxed'
                          data-testid={`retention-last-run-${group.key}`}
                        >
                          {runSummary.lastRunAt
                            ? t('lastRun', {
                                time: formatDateTimeMinuteTz(
                                  runSummary.lastRunAt,
                                ),
                                count: runSummary.lastDeleted,
                              })
                            : t('neverRun')}
                        </div>
                        <Button
                          type='button'
                          size='sm'
                          variant='ghost'
                          className='mt-1 md:-mr-2'
                          onClick={() => {
                            if (group.key === 'jobs') {
                              setJobCleanupOpen(true);
                            } else {
                              setAdvancedGroup(group.key);
                            }
                          }}
                          disabled={saving}
                          data-testid={`retention-advanced-${group.key}`}
                        >
                          <SlidersHorizontal className='size-3.5' aria-hidden />
                          {t('advanced')}
                        </Button>
                      </div>
                    </div>
                  );
                })}
              </div>
            </section>
          </div>
        )}
      </div>
      <RetentionGroupAdvancedDialog
        group={advancedGroup}
        onOpenChange={(open) => {
          if (!open) {
            setAdvancedGroup(null);
          }
        }}
        onSaved={(groupKey) => {
          void reloadGroupAfterAdvancedSave(groupKey);
        }}
      />
      <JobCleanupSettingsDialog
        open={jobCleanupOpen}
        advancedOnly
        onOpenChange={(open) => {
          setJobCleanupOpen(open);
          if (!open) {
            void reloadJobSettings(jobDirty);
          }
        }}
      />
    </div>
  );
}
