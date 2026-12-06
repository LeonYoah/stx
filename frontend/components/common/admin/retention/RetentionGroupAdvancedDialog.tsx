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
import {AnimatedSaveIcon as Save} from '@/components/icons/animated';
import {toast} from '@/lib/toast';
import {cn} from '@/lib/utils';
import {formatDateTimeMinuteTz} from '@/lib/timezone';
import {Button} from '@/components/arc/button/button';
import {Dialog, DialogContent} from '@/components/arc/dialog/dialog';
import {NumberField} from '@/components/arc/number-field/number-field';
import services from '@/lib/services';
import type {
  RetentionDomainInfo,
  RetentionDomainKey,
} from '@/lib/services/admin/retention.service';
import type {DiagnosticsInspectionCleanupSettings} from '@/lib/services/diagnostics/types';
import {
  RetentionRuleEditor,
  effectiveRetentionDays,
  isRetentionRuleValid,
  type RetentionRule,
} from './RetentionRuleEditor';
import {
  DEFAULT_RETENTION_DAYS,
  getRetentionGroup,
  inspectionRuleOf,
  sameRetentionRule,
  type RetentionAdvancedGroupKey,
} from './retention-groups';

type DomainRuleMap = Partial<Record<RetentionDomainKey, RetentionRule>>;
type DomainInfoMap = Partial<Record<RetentionDomainKey, RetentionDomainInfo>>;

export interface RetentionGroupAdvancedDialogProps {
  group: RetentionAdvancedGroupKey | null;
  onOpenChange: (open: boolean) => void;
  onSaved?: (group: RetentionAdvancedGroupKey) => void;
}

export function RetentionGroupAdvancedDialog({
  group,
  onOpenChange,
  onSaved,
}: RetentionGroupAdvancedDialogProps) {
  const t = useTranslations('admin.retention');
  const inspectionT = useTranslations(
    'diagnosticsCenter.inspections.cleanupSettings',
  );
  const commonT = useTranslations('common');
  const open = group !== null;
  const config = group ? getRetentionGroup(group) : null;

  const [defaultDays, setDefaultDays] = useState(DEFAULT_RETENTION_DAYS);
  const [domainInfo, setDomainInfo] = useState<DomainInfoMap>({});
  const [initialRules, setInitialRules] = useState<DomainRuleMap>({});
  const [rules, setRules] = useState<DomainRuleMap>({});
  const [inspectionSettings, setInspectionSettings] =
    useState<DiagnosticsInspectionCleanupSettings | null>(null);
  const [inspectionRule, setInspectionRule] = useState<RetentionRule | null>(
    null,
  );
  const [maxReports, setMaxReports] = useState(0);
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [loadError, setLoadError] = useState<string | null>(null);

  useEffect(() => {
    if (!group || !config) {
      return;
    }
    let active = true;
    setLoading(true);
    setLoadError(null);
    const loadAll = async () => {
      const [retentionRes, inspectionRes] = await Promise.all([
        services.adminRetention.getSettingsSafe(),
        config.includesInspections
          ? services.diagnostics.getInspectionCleanupSettingsSafe()
          : Promise.resolve(null),
      ]);
      if (!active) {
        return;
      }
      if (!retentionRes.success) {
        setLoadError(retentionRes.error || t('loadError'));
        return;
      }
      if (inspectionRes && !inspectionRes.success) {
        setLoadError(inspectionRes.error || t('loadError'));
        return;
      }
      setDefaultDays(retentionRes.data.default_days);
      const nextInfo: DomainInfoMap = {};
      const nextRules: DomainRuleMap = {};
      for (const key of config.domains) {
        const entry = retentionRes.data.domains.find((item) => item.key === key);
        if (entry) {
          nextInfo[key] = entry;
          nextRules[key] = {mode: entry.mode, days: entry.days};
        } else {
          nextRules[key] = {mode: 'inherit', days: 0};
        }
      }
      setDomainInfo(nextInfo);
      setInitialRules(nextRules);
      setRules(nextRules);

      if (inspectionRes?.success && inspectionRes.data) {
        setInspectionSettings(inspectionRes.data);
        setInspectionRule(inspectionRuleOf(inspectionRes.data));
        setMaxReports(inspectionRes.data.max_reports ?? 0);
      } else {
        setInspectionSettings(null);
        setInspectionRule(null);
        setMaxReports(0);
      }
    };
    void loadAll().finally(() => {
      if (active) {
        setLoading(false);
      }
    });
    return () => {
      active = false;
    };
  }, [config, group, t]);

  const inspectionDirty = useMemo(() => {
    if (!config?.includesInspections || !inspectionSettings || !inspectionRule) {
      return false;
    }
    const baseRule = inspectionRuleOf(inspectionSettings);
    const effectiveMaxReports = inspectionRule.mode === 'never' ? 0 : maxReports;
    return (
      !sameRetentionRule(inspectionRule, baseRule) ||
      effectiveMaxReports !== (inspectionSettings.max_reports ?? 0)
    );
  }, [config, inspectionRule, inspectionSettings, maxReports]);

  const dirtyDomains = useMemo(() => {
    if (!config) {
      return [];
    }
    return config.domains.filter((key) => {
      const current = rules[key];
      const base = initialRules[key];
      return !!current && !!base && !sameRetentionRule(current, base);
    });
  }, [config, initialRules, rules]);

  const dirty = dirtyDomains.length > 0 || inspectionDirty;

  const valid = useMemo(() => {
    if (!config) {
      return false;
    }
    const domainsValid = config.domains.every((key) => {
      const rule = rules[key];
      return !!rule && isRetentionRuleValid(rule);
    });
    const inspectionValid =
      !config.includesInspections ||
      (!!inspectionRule &&
        isRetentionRuleValid(inspectionRule, 0) &&
        maxReports >= 0 &&
        maxReports <= 100000);
    return domainsValid && inspectionValid;
  }, [config, inspectionRule, maxReports, rules]);

  const handleSave = useCallback(async () => {
    if (!group || !config || !dirty || !valid) {
      return;
    }
    setSaving(true);
    try {
      if (dirtyDomains.length > 0) {
        const result = await services.adminRetention.updateSettingsSafe({
          domains: dirtyDomains.map((key) => ({
            key,
            mode: rules[key]!.mode,
            days: rules[key]!.days,
          })),
        });
        if (!result.success) {
          toast.error(result.error || t('saveError'));
          return;
        }
      }
      if (inspectionDirty && inspectionRule && inspectionSettings) {
        const never = inspectionRule.mode === 'never';
        const result =
          await services.diagnostics.updateInspectionCleanupSettingsSafe({
            retention_days: never
              ? 0
              : inspectionRule.mode === 'custom'
                ? inspectionRule.days
                : inspectionSettings.retention_days,
            max_reports: never ? 0 : maxReports,
            follow_default_days: inspectionRule.mode === 'inherit',
          });
        if (!result.success) {
          toast.error(result.error || t('saveError'));
          return;
        }
      }
      toast.success(t('saveSuccess'));
      onSaved?.(group);
      onOpenChange(false);
    } finally {
      setSaving(false);
    }
  }, [
    config,
    dirty,
    dirtyDomains,
    group,
    inspectionDirty,
    inspectionRule,
    inspectionSettings,
    maxReports,
    onOpenChange,
    onSaved,
    rules,
    t,
    valid,
  ]);

  const title = group ? t(`groups.${group}.advancedTitle`) : '';
  const description = group ? t(`groups.${group}.hint`) : undefined;

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        title={title}
        description={description}
        className='arc-compact w-[min(calc(100vw-2rem),560px)]!'
        bodyClassName='max-h-[min(70dvh,540px)] overflow-y-auto'
      >
        {loading ? (
          <div
            className='divide-y divide-border/70'
            role='status'
            aria-label={commonT('loading')}
          >
            {(config?.domains.length ? config.domains : ['a', 'b']).map(
              (key) => (
                <div
                  key={key}
                  className='space-y-3 py-4 first:pt-0 last:pb-0'
                >
                  <div className='space-y-2'>
                    <div className='h-4 w-24 animate-pulse rounded bg-muted/60' />
                    <div className='h-3 w-48 animate-pulse rounded bg-muted/40' />
                  </div>
                  <div className='h-8 w-52 animate-pulse rounded-[var(--radius-control)] bg-muted/50' />
                </div>
              ),
            )}
          </div>
        ) : loadError || !config ? (
          <div className='py-6 text-sm text-destructive' role='alert'>
            {loadError || t('loadError')}
          </div>
        ) : (
          <div className='divide-y divide-border/70'>
            {config.domains.map((key) => {
              const rule = rules[key] ?? {mode: 'inherit', days: 0};
              const info = domainInfo[key];
              const effective = effectiveRetentionDays(rule, defaultDays);
              const ruleValid = isRetentionRuleValid(rule);
              return (
                <div
                  key={key}
                  className='space-y-3 py-4 first:pt-0 last:pb-0'
                  data-testid={`retention-advanced-item-${key}`}
                >
                  <div className='flex flex-wrap items-start justify-between gap-2'>
                    <div className='min-w-0'>
                      <div className='text-sm font-medium'>
                        {t(`domains.${key}.label`)}
                      </div>
                      <div className='text-xs text-muted-foreground'>
                        {t(`domains.${key}.hint`)}
                      </div>
                    </div>
                    <div className='shrink-0 text-right text-xs tabular-nums text-muted-foreground'>
                      <div
                        className={cn(
                          'font-medium',
                          effective > 0 ? 'text-foreground' : undefined,
                        )}
                      >
                        {ruleValid
                          ? effective > 0
                            ? t('effectiveDays', {count: effective})
                            : t('effectiveOff')
                          : t('customDaysInvalid')}
                      </div>
                      {info?.last_run_at ? (
                        <div>
                          {t('lastRun', {
                            time: formatDateTimeMinuteTz(info.last_run_at),
                            count: info.last_deleted,
                          })}
                        </div>
                      ) : null}
                    </div>
                  </div>
                  <RetentionRuleEditor
                    rule={rule}
                    label={t(`domains.${key}.label`)}
                    disabled={saving}
                    onChange={(next) =>
                      setRules((prev) => ({...prev, [key]: next}))
                    }
                  />
                </div>
              );
            })}

            {config.includesInspections && inspectionRule ? (
              <div
                className='space-y-3 py-4 first:pt-0 last:pb-0'
                data-testid='retention-advanced-item-inspections'
              >
                <div className='flex flex-wrap items-start justify-between gap-2'>
                  <div className='min-w-0'>
                    <div className='text-sm font-medium'>{t('inspections')}</div>
                    <div className='text-xs text-muted-foreground'>
                      {t('inspectionsHint')}
                    </div>
                  </div>
                  <div className='shrink-0 text-right text-xs tabular-nums text-muted-foreground'>
                    <div
                      className={cn(
                        'font-medium',
                        effectiveRetentionDays(inspectionRule, defaultDays) > 0
                          ? 'text-foreground'
                          : undefined,
                      )}
                    >
                      {inspectionRule.mode === 'never'
                        ? t('effectiveOff')
                        : effectiveRetentionDays(inspectionRule, defaultDays) > 0
                          ? t('effectiveDays', {
                              count: effectiveRetentionDays(
                                inspectionRule,
                                defaultDays,
                              ),
                            })
                          : t('effectiveNoTime')}
                    </div>
                  </div>
                </div>
                <RetentionRuleEditor
                  rule={inspectionRule}
                  label={t('inspections')}
                  disabled={saving}
                  minDays={0}
                  onChange={setInspectionRule}
                />
                {inspectionRule.mode !== 'never' ? (
                  <div className='max-w-xs pt-1'>
                    <NumberField
                      label={inspectionT('maxReports')}
                      description={
                        maxReports > 0
                          ? inspectionT('maxReportsActive', {count: maxReports})
                          : inspectionT('maxReportsDisabled')
                      }
                      value={maxReports}
                      onValueChange={setMaxReports}
                      min={0}
                      max={100000}
                      disabled={saving}
                    />
                  </div>
                ) : null}
              </div>
            ) : null}
          </div>
        )}
        <div className='mt-5 flex items-center justify-end gap-2 border-t-[0.5px] border-border/80 pt-4'>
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
            disabled={loading || loadError != null || saving || !dirty || !valid}
            data-testid='retention-group-advanced-save'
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
