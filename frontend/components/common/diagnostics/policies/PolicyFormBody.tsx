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

import {useCallback, useEffect, useMemo, useState} from 'react';
import {useTranslations} from 'next-intl';
import {AnimatedTrash2Icon as Trash2, AnimatedXIcon as X} from '@/components/icons/animated';
import {toast} from '@/lib/toast';
import {useAuth} from '@/hooks/use-auth';
import services from '@/lib/services';
import {cn} from '@/lib/utils';
import {
  isSoleDefaultCluster,
  rememberPreferredClusterId,
} from '@/lib/cluster-preference';
import type {
  InspectionAutoPolicy,
  InspectionConditionItem,
  InspectionConditionTemplate,
  DiagnosticsClusterOption,
  DiagnosticsResourceCode,
  DiagnosticsTaskOptions,
} from '@/lib/services/diagnostics';
import type {AlertRuleCatalogItem} from '@/lib/services/monitoring/types';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {Badge} from '@/components/arc/badge/badge';
import {Button} from '@/components/arc/button/button';
import {Checkbox} from '@/components/arc/checkbox/checkbox';
import {Combobox} from '@/components/arc/combobox/combobox';
import ConfirmMorph from '@/components/arc/confirm-morph/confirm-morph';
import {Input} from '@/components/arc/input/input';
import {NumberField} from '@/components/arc/number-field/number-field';
import {SearchField} from '@/components/arc/search-field/search-field';
import {
  EnvironmentBadge,
  EnvironmentPicker,
  environmentLabelKey,
  normalizeEnvironment,
} from '@/components/common/cluster/ClusterEnvironment';
import {DisabledReasonTooltip} from '@/components/common/DisabledReasonTooltip';
import {NeutralChip} from '@/components/common/layout';
import {isProduction} from '@/components/common/sync/environment';
import {
  CronExpressionEditor,
  type CronPresetOption,
} from '@/components/common/schedule/CronExpressionEditor';
import {HelpHint} from '@/components/common/HelpHint';
import {DiagnosticResourceSelector} from '../DiagnosticResourceSelector';
import {pruneResourceParams} from '../ResourceAdvancedFields';
import {
  isPolicyAdminLocked,
  isPolicyScopeAdminLocked,
  resolveClusterEnvironment,
  type PolicyScopeMode,
} from '../diagnostics-env-utils';
import {
  applyConditionTextOverride,
  normalizeAutoPolicyTaskOptions,
  normalizeConditionItemsForSave,
  shouldRenderCronExprInput,
} from './policy-form-utils';
import layout from '@/components/common/layout/list-detail.module.css';

const DEFAULT_TASK_OPTIONS: DiagnosticsTaskOptions = {
  include_thread_dump: false,
  include_jvm_dump: false,
  jvm_dump_min_free_mb: 2048,
  selected_resources: [],
};

const CRON_PRESETS: CronPresetOption[] = [
  {key: 'cronPresetEveryDayMidnight', expr: '0 0 * * *'},
  {key: 'cronPresetEveryHour', expr: '0 * * * *'},
  {key: 'cronPresetWeekdaysNine', expr: '0 9 * * MON-FRI'},
  {key: 'cronPresetEveryFifteenMinutes', expr: '*/15 * * * *'},
  {key: 'cronPresetEveryThirtyMinutes', expr: '*/30 * * * *'},
];

interface PolicyFormState {
  name: string;
  scopeMode: PolicyScopeMode;
  environment: string;
  clusterId: number;
  enabled: boolean;
  cooldownMinutes: number;
  conditions: InspectionConditionItem[];
  autoStartTask: boolean;
  taskOptions: DiagnosticsTaskOptions;
}

function formFromPolicy(
  policy: InspectionAutoPolicy | null,
  templates: InspectionConditionTemplate[],
  defaultClusterId: number,
  clusterOptions: DiagnosticsClusterOption[],
  isAdmin: boolean,
): PolicyFormState {
  if (!policy) {
    const defaultCluster = clusterOptions.find(
      (item) => item.cluster_id === defaultClusterId,
    );
    const canUseDefaultCluster =
      defaultClusterId > 0 &&
      (isAdmin || !isProduction({environment: defaultCluster?.environment}));
    const initialScopeMode: PolicyScopeMode = canUseDefaultCluster
      ? 'cluster'
      : isAdmin
        ? 'all'
        : 'env';
    return {
      name: '',
      scopeMode: initialScopeMode,
      environment: initialScopeMode === 'env' ? 'dev' : '',
      clusterId: initialScopeMode === 'cluster' ? defaultClusterId : 0,
      enabled: true,
      cooldownMinutes: 30,
      conditions: [],
      autoStartTask: false,
      taskOptions: {...DEFAULT_TASK_OPTIONS},
    };
  }
  const supported = new Set(templates.map((tpl) => tpl.code));
  const normalizedPolicyEnv = normalizeEnvironment(policy.environment);
  const scopeMode: PolicyScopeMode =
    policy.cluster_id > 0
      ? 'cluster'
      : normalizedPolicyEnv
        ? 'env'
        : 'all';
  return {
    name: policy.name,
    scopeMode,
    environment: scopeMode === 'env' ? normalizedPolicyEnv : '',
    clusterId: scopeMode === 'cluster' ? policy.cluster_id : 0,
    enabled: policy.enabled,
    cooldownMinutes: policy.cooldown_minutes,
    conditions: (policy.conditions || []).filter((condition) =>
      supported.has(condition.template_code),
    ),
    autoStartTask: policy.auto_start_task,
    taskOptions: normalizeAutoPolicyTaskOptions(policy.task_options),
  };
}

export interface PolicyFormBodyProps {
  policy: InspectionAutoPolicy | null;
  templates: InspectionConditionTemplate[];
  ruleCatalog: AlertRuleCatalogItem[];
  clusterOptions: DiagnosticsClusterOption[];
  defaultClusterId: number;
  onSaved: () => void;
  onCancel: () => void;
  onDelete?: () => Promise<void>;
  onDirtyChange?: (dirty: boolean) => void;
}

export function PolicyFormBody({
  policy,
  templates,
  ruleCatalog,
  clusterOptions,
  defaultClusterId,
  onSaved,
  onCancel,
  onDelete,
  onDirtyChange,
}: PolicyFormBodyProps) {
  const t = useTranslations('diagnosticsCenter.autoPolicies');
  const tFilters = useTranslations('diagnosticsCenter.filters');
  const tMonitoring = useTranslations('monitoring');
  const tCluster = useTranslations('cluster');
  const tStudio = useTranslations('workbenchStudio');
  const commonT = useTranslations('common');
  const scheduleT = useTranslations('workbenchStudio');
  const {user} = useAuth();
  const isAdmin = Boolean(user?.is_admin);

  const base = useMemo(
    () =>
      formFromPolicy(
        policy,
        templates,
        defaultClusterId,
        clusterOptions,
        isAdmin,
      ),
    [policy, templates, defaultClusterId, clusterOptions, isAdmin],
  );
  const [form, setForm] = useState<PolicyFormState>(() =>
    formFromPolicy(policy, templates, defaultClusterId, clusterOptions, isAdmin),
  );
  const [saving, setSaving] = useState(false);
  const [ruleSearch, setRuleSearch] = useState('');

  const isAdminLocked = useMemo(() => {
    if (isAdmin) {
      return false;
    }
    if (policy) {
      return isPolicyAdminLocked(policy, clusterOptions);
    }
    return isPolicyScopeAdminLocked(
      form.scopeMode,
      form.environment,
      form.clusterId,
      clusterOptions,
    );
  }, [
    clusterOptions,
    form.clusterId,
    form.environment,
    form.scopeMode,
    isAdmin,
    policy,
  ]);
  const formDisabled = saving || isAdminLocked;

  const dirty = JSON.stringify(form) !== JSON.stringify(base);
  useEffect(() => {
    onDirtyChange?.(dirty);
    return () => onDirtyChange?.(false);
  }, [dirty, onDirtyChange]);

  const setField = useCallback(
    <K extends keyof PolicyFormState>(key: K, value: PolicyFormState[K]) => {
      setForm((f) => ({...f, [key]: value}));
    },
    [],
  );

  const handleToggleCondition = useCallback(
    (templateCode: string, checked: boolean) => {
      setForm((f) => {
        if (checked) {
          if (f.conditions.some((c) => c.template_code === templateCode)) {
            return {
              ...f,
              conditions: f.conditions.map((c) =>
                c.template_code === templateCode ? {...c, enabled: true} : c,
              ),
            };
          }
          return {
            ...f,
            conditions: [
              ...f.conditions,
              {template_code: templateCode, enabled: true},
            ],
          };
        }
        return {
          ...f,
          conditions: f.conditions.filter(
            (c) => c.template_code !== templateCode,
          ),
        };
      });
    },
    [],
  );

  const handleConditionOverride = useCallback(
    (
      templateCode: string,
      field: 'threshold_override' | 'window_minutes_override',
      value: number | null,
    ) => {
      setForm((f) => ({
        ...f,
        conditions: f.conditions.map((c) =>
          c.template_code === templateCode ? {...c, [field]: value} : c,
        ),
      }));
    },
    [],
  );

  const handleConditionTextOverride = useCallback(
    (templateCode: string, field: 'cron_expr_override', value: string) => {
      setForm((f) => ({
        ...f,
        conditions: applyConditionTextOverride(
          f.conditions,
          templateCode,
          field,
          value,
        ),
      }));
    },
    [],
  );

  const handleConditionKeywordsOverride = useCallback(
    (templateCode: string, value: string) => {
      const parsed = value
        .split(',')
        .map((item) => item.trim())
        .filter(Boolean);
      setForm((f) => ({
        ...f,
        conditions: f.conditions.map((condition) =>
          condition.template_code === templateCode
            ? {
                ...condition,
                extra_keywords: parsed.length > 0 ? parsed : undefined,
              }
            : condition,
        ),
      }));
    },
    [],
  );

  const handleConditionRuleKeyToggle = useCallback(
    (templateCode: string, ruleKey: string, checked: boolean) => {
      setForm((f) => ({
        ...f,
        conditions: f.conditions.map((condition) => {
          if (condition.template_code !== templateCode) {
            return condition;
          }
          const current = new Set(condition.rule_keys || []);
          if (checked) {
            current.add(ruleKey);
          } else {
            current.delete(ruleKey);
          }
          return {...condition, rule_keys: [...current]};
        }),
      }));
    },
    [],
  );

  const filteredRuleCatalog = useMemo(() => {
    const query = ruleSearch.trim().toLowerCase();
    if (!query) {
      return ruleCatalog;
    }
    return ruleCatalog.filter(
      (item) =>
        item.name.toLowerCase().includes(query) ||
        item.rule_key.toLowerCase().includes(query),
    );
  }, [ruleCatalog, ruleSearch]);

  const ruleCatalogByKey = useMemo(() => {
    const map = new Map<string, AlertRuleCatalogItem>();
    for (const item of ruleCatalog) {
      map.set(item.rule_key, item);
    }
    return map;
  }, [ruleCatalog]);

  const triggerGroupLabel = useCallback(
    (group: 'rule' | 'schedule') => t(`triggerGroups.${group}`),
    [t],
  );

  const policyDisplayEnv = useMemo(() => {
    if (!policy) {
      return form.scopeMode === 'env'
        ? form.environment
        : form.scopeMode === 'cluster'
          ? resolveClusterEnvironment(clusterOptions, form.clusterId)
          : '';
    }
    if (policy.cluster_id > 0) {
      return resolveClusterEnvironment(
        clusterOptions,
        policy.cluster_id,
        policy.cluster_environment,
      );
    }
    return normalizeEnvironment(policy.environment);
  }, [clusterOptions, form.clusterId, form.environment, form.scopeMode, policy]);

  const scopeLabel = useMemo(() => {
    if (policy) {
      if (policy.cluster_id > 0) {
        const found = clusterOptions.find(
          (c) => c.cluster_id === policy.cluster_id,
        );
        return found?.cluster_name ?? t('scopeCluster', {id: policy.cluster_id});
      }
      const env = normalizeEnvironment(policy.environment);
      if (env) {
        return t('scopeEnvBadge', {env: tStudio(environmentLabelKey(env))});
      }
      return t('scopeGlobal');
    }
    if (form.scopeMode === 'all') {
      return t('scopeGlobal');
    }
    if (form.scopeMode === 'env') {
      return form.environment
        ? t('scopeEnvBadge', {
            env: tStudio(environmentLabelKey(form.environment)),
          })
        : t('scopeEnv');
    }
    const found = clusterOptions.find((c) => c.cluster_id === form.clusterId);
    return found?.cluster_name ?? t('scopeCluster', {id: form.clusterId});
  }, [
    clusterOptions,
    form.clusterId,
    form.environment,
    form.scopeMode,
    policy,
    t,
    tStudio,
  ]);

  const clusterSelectOptions = useMemo(
    () =>
      clusterOptions.map((cluster) => {
        const envText = cluster.environment?.trim()
          ? ` · ${tStudio(environmentLabelKey(cluster.environment))}`
          : '';
        return {
          value: String(cluster.cluster_id),
          label: `${t('clusterOption', {
            name: cluster.cluster_name,
            id: cluster.cluster_id,
          })}${envText}${
            isSoleDefaultCluster(
              clusterOptions.map((item) => ({id: item.cluster_id})),
              cluster.cluster_id,
            )
              ? ` · ${tCluster('defaultBadge')}`
              : ''
          }`,
          disabled: !isAdmin && isProduction({environment: cluster.environment}),
        };
      }),
    [clusterOptions, isAdmin, t, tCluster, tStudio],
  );

  const handleScopeModeChange = useCallback(
    (nextMode: PolicyScopeMode) => {
      setForm((prev) => {
        if (nextMode === 'all') {
          return {...prev, scopeMode: 'all', environment: '', clusterId: 0};
        }
        if (nextMode === 'env') {
          const nextEnv =
            normalizeEnvironment(prev.environment) || 'dev';
          return {
            ...prev,
            scopeMode: 'env',
            environment: !isAdmin && nextEnv === 'prod' ? 'dev' : nextEnv,
            clusterId: 0,
          };
        }
        const preferred =
          prev.clusterId > 0
            ? prev.clusterId
            : (clusterOptions.find((item) =>
                isAdmin ? true : !isProduction({environment: item.environment}),
              )?.cluster_id ?? 0);
        return {
          ...prev,
          scopeMode: 'cluster',
          environment: '',
          clusterId: preferred,
        };
      });
    },
    [clusterOptions, isAdmin],
  );

  const handleSave = useCallback(async () => {
    if (isAdminLocked) {
      toast.error(t('adminOnlyProdOrGlobalPolicy'));
      return;
    }
    if (!form.name.trim()) {
      toast.error(t('nameRequired'));
      return;
    }
    if (!policy) {
      if (form.scopeMode === 'env' && !normalizeEnvironment(form.environment)) {
        toast.error(t('scopeAllRequired'));
        return;
      }
      if (form.scopeMode === 'cluster' && form.clusterId <= 0) {
        toast.error(t('scopeAllRequired'));
        return;
      }
    }
    setSaving(true);
    try {
      const taskOptions = {
        ...form.taskOptions,
        resource_params: pruneResourceParams(
          form.taskOptions.selected_resources || [],
          form.taskOptions.resource_params,
        ),
      };
      if (policy) {
        const result = await services.diagnostics.updateAutoPolicySafe(
          policy.id,
          {
            name: form.name,
            enabled: form.enabled,
            conditions: normalizeConditionItemsForSave(form.conditions),
            cooldown_minutes: form.cooldownMinutes,
            auto_create_task: true,
            auto_start_task: form.autoStartTask,
            task_options: taskOptions,
          },
        );
        if (!result.success) {
          toast.error(result.error || t('updateError'));
          return;
        }
        toast.success(t('updateSuccess'));
      } else {
        const payloadClusterId =
          form.scopeMode === 'cluster' ? form.clusterId : 0;
        const payloadEnvironment =
          form.scopeMode === 'env' ? normalizeEnvironment(form.environment) : '';
        const result = await services.diagnostics.createAutoPolicySafe({
          cluster_id: payloadClusterId,
          environment: payloadEnvironment || undefined,
          name: form.name,
          enabled: form.enabled,
          conditions: normalizeConditionItemsForSave(form.conditions),
          cooldown_minutes: form.cooldownMinutes,
          auto_create_task: true,
          auto_start_task: form.autoStartTask,
          task_options: taskOptions,
        });
        if (!result.success) {
          toast.error(result.error || t('createError'));
          return;
        }
        toast.success(t('createSuccess'));
      }
      onSaved();
    } finally {
      setSaving(false);
    }
  }, [form, isAdminLocked, onSaved, policy, t]);

  const groupedTemplates = useMemo(() => {
    const groups: Record<'rule' | 'schedule', InspectionConditionTemplate[]> = {
      rule: [],
      schedule: [],
    };
    for (const tpl of templates) {
      groups[tpl.category === 'schedule' ? 'schedule' : 'rule'].push(tpl);
    }
    return (Object.entries(groups) as Array<
      ['rule' | 'schedule', InspectionConditionTemplate[]]
    >).filter(([, items]) => items.length > 0);
  }, [templates]);

  return (
    <div className={layout.detailCol} data-testid='policy-form-body'>
      <div className={layout.detailScroll}>
        <div className={layout.field}>
          <Input
            label={t('nameLabel')}
            value={form.name}
            onChange={(e) => setField('name', e.target.value)}
            placeholder={t('namePlaceholder')}
            autoComplete='off'
            disabled={formDisabled}
          />
        </div>

        <div className={layout.field}>
          {policy ? (
            <>
              <span className={layout.fieldLabel}>{t('scopeLabel')}</span>
              <div className='flex flex-wrap items-center gap-2'>
                {policy.cluster_id > 0 ? (
                  <>
                    <NeutralChip>{scopeLabel}</NeutralChip>
                    <EnvironmentBadge environment={policyDisplayEnv} />
                  </>
                ) : policyDisplayEnv ? (
                  <EnvironmentBadge environment={policyDisplayEnv} />
                ) : (
                  <NeutralChip>{t('scopeGlobal')}</NeutralChip>
                )}
              </div>
            </>
          ) : (
            <div className='space-y-2.5'>
              <SegmentedControl
                label={t('scopeLabel')}
                value={form.scopeMode}
                onValueChange={(next) =>
                  handleScopeModeChange(next as PolicyScopeMode)
                }
                options={[
                  {
                    value: 'all',
                    label: t('scopeAll'),
                    testId: 'policy-scope-all',
                  },
                  {
                    value: 'env',
                    label: t('scopeEnv'),
                    testId: 'policy-scope-env',
                  },
                  {
                    value: 'cluster',
                    label: t('scopeSpecificCluster'),
                    testId: 'policy-scope-cluster',
                  },
                ]}
              />
              {form.scopeMode === 'env' ? (
                <EnvironmentPicker
                  label={t('scopeEnv')}
                  value={form.environment}
                  allowProduction={isAdmin}
                  onChange={(value) => setField('environment', value)}
                  data-testid='policy-scope-env-picker'
                />
              ) : null}
              {form.scopeMode === 'cluster' ? (
                <Combobox
                  label={t('clusterLabel')}
                  value={form.clusterId > 0 ? String(form.clusterId) : ''}
                  onValueChange={(value) => {
                    const next = Number.parseInt(value, 10) || 0;
                    setField('clusterId', next);
                    if (next > 0) {
                      rememberPreferredClusterId(next);
                    }
                  }}
                  options={clusterSelectOptions}
                  placeholder={t('clusterPlaceholder')}
                  emptyMessage={tFilters('noClusterMatch')}
                  data-testid='policy-scope-cluster-select'
                />
              ) : null}
            </div>
          )}
          {isAdminLocked ? (
            <p
              className='text-xs text-muted-foreground'
              data-testid='policy-admin-lock-hint'
            >
              {t('adminOnlyProdOrGlobalPolicy')}
            </p>
          ) : null}
        </div>

        <div className='grid grid-cols-[minmax(0,1fr)_auto] items-end gap-4'>
          <div className={layout.field}>
            <NumberField
              label={t('cooldownLabel')}
              value={form.cooldownMinutes}
              onValueChange={(v) => setField('cooldownMinutes', v)}
              min={1}
              max={1440}
              disabled={formDisabled}
            />
          </div>
          <div className={layout.field}>
            <Checkbox
              id='auto-policy-enabled'
              label={t('enabledLabel')}
              checked={form.enabled}
              disabled={formDisabled}
              onCheckedChange={(v) => setField('enabled', v === true)}
            />
          </div>
        </div>

        <div className={layout.sectionStack} style={{gap: 10}}>
          <div className={layout.fieldHeadRow}>
            <span className={layout.sectionTitle}>{t('conditionsLabel')}</span>
            <span className={cn(layout.xsText, layout.muted)}>
              {t('selectedConditionsCount', {
                count: form.conditions.filter((c) => c.enabled).length,
              })}
            </span>
          </div>
          {templates.length === 0 ? (
            <span className={cn(layout.xsText, layout.muted)}>
              {t('noTemplates')}
            </span>
          ) : (
            groupedTemplates.map(
              ([group, categoryTemplates]) => (
                <div
                  key={group}
                  className='rounded-lg bg-muted/30 p-3 space-y-2.5'
                >
                  <div className='flex items-center justify-between pb-1'>
                    <span className='text-xs font-medium text-foreground'>
                      {triggerGroupLabel(group)}
                    </span>
                    <Badge tone='neutral' className='text-[10px]'>
                      {categoryTemplates.length}
                    </Badge>
                  </div>
                  <div className='space-y-2.5'>
                    {categoryTemplates.map((tpl) => {
                      const isChecked = form.conditions.some(
                        (c) => c.template_code === tpl.code && c.enabled,
                      );
                      const condition = form.conditions.find(
                        (c) => c.template_code === tpl.code,
                      );
                      return (
                        <div
                          key={tpl.code}
                          className={cn(
                            'space-y-2 rounded-md border p-3 transition-colors cursor-pointer',
                            isChecked
                              ? 'border-primary/40 bg-primary/5'
                              : 'bg-muted/20 border-border/60',
                          )}
                          onClick={(e) => {
                            if (
                              (e.target as HTMLElement).closest(
                                'input, button, a, textarea, select, [role="combobox"]',
                              )
                            ) {
                              return;
                            }
                            handleToggleCondition(tpl.code, !isChecked);
                          }}
                        >
                          <Checkbox
                            id={`chk-${tpl.code}`}
                            label={tpl.name}
                            description={tpl.description}
                            checked={isChecked}
                            onCheckedChange={(checked) =>
                              handleToggleCondition(tpl.code, checked === true)
                            }
                          />

                          {isChecked && !tpl.immediate_on_match ? (
                            <div
                              className='mt-2.5 pl-6 space-y-2 border-t border-border/40 pt-2 cursor-default'
                              onClick={(e) => e.stopPropagation()}
                            >
                              {shouldRenderCronExprInput(tpl) ? (
                                <div className='space-y-2 w-full'>
                                  <CronExpressionEditor
                                    expression={
                                      condition?.cron_expr_override ??
                                      tpl.default_cron_expr ??
                                      ''
                                    }
                                    onExpressionChange={(nextExpr) =>
                                      handleConditionTextOverride(
                                        tpl.code,
                                        'cron_expr_override',
                                        nextExpr,
                                      )
                                    }
                                    translator={(key, values) =>
                                      scheduleT(key as never, values as never)
                                    }
                                    labels={{
                                      cronExpression: t('cronExprLabel'),
                                      timezone: commonT('timezone'),
                                      cronFiveField: scheduleT('cronFiveField'),
                                      cronTimezonePlaceholder: scheduleT(
                                        'cronTimezonePlaceholder',
                                      ),
                                      cronExpressionPlaceholder:
                                        tpl.default_cron_expr ?? '',
                                      cronMinute: scheduleT('cronMinute'),
                                      cronHour: scheduleT('cronHour'),
                                      cronDayOfMonth:
                                        scheduleT('cronDayOfMonth'),
                                      cronMonth: scheduleT('cronMonth'),
                                      cronDayOfWeek: scheduleT('cronDayOfWeek'),
                                      schedulePreview:
                                        scheduleT('schedulePreview'),
                                      nextRuns: scheduleT('nextRuns'),
                                      invalidCronExpression: scheduleT(
                                        'invalidCronExpression',
                                      ),
                                    }}
                                    presets={CRON_PRESETS}
                                    renderPresetLabel={(key) =>
                                      scheduleT(key as never)
                                    }
                                    helper={t('cronExprHint', {
                                      defaultExpr: tpl.default_cron_expr,
                                    })}
                                    footer={
                                      <Button
                                        type='button'
                                        variant='secondary'
                                        size='sm'
                                        onClick={() =>
                                          handleConditionTextOverride(
                                            tpl.code,
                                            'cron_expr_override',
                                            '',
                                          )
                                        }
                                      >
                                        {t('cronUseDefault')}
                                      </Button>
                                    }
                                  />
                                </div>
                              ) : null}

                              <div className='grid grid-cols-2 gap-2'>
                                {tpl.default_threshold > 0 ? (
                                  <Input
                                    type='number'
                                    label={
                                      tpl.code === 'ALERT_FIRING'
                                        ? t('alertFiringThresholdLabel')
                                        : t('thresholdLabel', {
                                            value: tpl.default_threshold,
                                          })
                                    }
                                    placeholder={String(tpl.default_threshold)}
                                    value={condition?.threshold_override ?? ''}
                                    onChange={(e) =>
                                      handleConditionOverride(
                                        tpl.code,
                                        'threshold_override',
                                        e.target.value
                                          ? Number(e.target.value)
                                          : null,
                                      )
                                    }
                                  />
                                ) : null}

                                {tpl.default_window_minutes > 0 ||
                                tpl.code === 'ALERT_FIRING' ? (
                                  <Input
                                    type='number'
                                    label={
                                      tpl.code === 'ALERT_FIRING'
                                        ? t('alertFiringWindowLabel')
                                        : t('windowLabel', {
                                            minutes: tpl.default_window_minutes,
                                          })
                                    }
                                    placeholder={String(
                                      tpl.default_window_minutes,
                                    )}
                                    value={
                                      condition?.window_minutes_override ?? ''
                                    }
                                    onChange={(e) =>
                                      handleConditionOverride(
                                        tpl.code,
                                        'window_minutes_override',
                                        e.target.value
                                          ? Number(e.target.value)
                                          : null,
                                      )
                                    }
                                  />
                                ) : null}
                              </div>

                              {tpl.category === 'error_rate' ? (
                                <Input
                                  label={t('keywordsLabel')}
                                  description={t('keywordsHint')}
                                  placeholder={t('keywordsPlaceholder')}
                                  value={(condition?.extra_keywords || []).join(
                                    ', ',
                                  )}
                                  onChange={(e) =>
                                    handleConditionKeywordsOverride(
                                      tpl.code,
                                      e.target.value,
                                    )
                                  }
                                />
                              ) : null}

                              {tpl.category === 'alert_firing' ? (
                                <div className='space-y-1.5'>
                                  <SearchField
                                    label={t('ruleKeysLabel')}
                                    value={ruleSearch}
                                    onValueChange={setRuleSearch}
                                    placeholder={t('ruleKeysSearchPlaceholder')}
                                    autoComplete='off'
                                  />
                                  {(condition?.rule_keys || []).length > 0 ? (
                                    <div className='flex flex-wrap gap-1'>
                                      {(condition?.rule_keys || []).map(
                                        (ruleKey) => {
                                          const catalogItem =
                                            ruleCatalogByKey.get(ruleKey);
                                          if (
                                            !catalogItem &&
                                            ruleCatalog.length > 0
                                          ) {
                                            return (
                                              <Badge
                                                key={ruleKey}
                                                tone='danger'
                                                className='text-[10px] font-mono gap-0.5'
                                              >
                                                {ruleKey}
                                                <button
                                                  type='button'
                                                  aria-label={t(
                                                    'ruleKeyRemove',
                                                    {key: ruleKey},
                                                  )}
                                                  className='inline-flex items-center hover:opacity-70'
                                                  onClick={() =>
                                                    handleConditionRuleKeyToggle(
                                                      tpl.code,
                                                      ruleKey,
                                                      false,
                                                    )
                                                  }
                                                >
                                                  <X className='size-3.5' />
                                                </button>
                                              </Badge>
                                            );
                                          }
                                          return (
                                            <Badge
                                              key={ruleKey}
                                              tone='neutral'
                                              title={ruleKey}
                                              className='text-[10px]'
                                            >
                                              {catalogItem?.name ?? ruleKey}
                                            </Badge>
                                          );
                                        },
                                      )}
                                    </div>
                                  ) : null}
                                  <div className='max-h-40 overflow-y-auto rounded border border-border/60 divide-y divide-border/40'>
                                    {ruleCatalog.length === 0 ? (
                                      <div className='px-2.5 py-2 text-[11px] text-muted-foreground'>
                                        {t('ruleCatalogEmpty')}
                                      </div>
                                    ) : filteredRuleCatalog.length === 0 ? (
                                      <div className='px-2.5 py-2 text-[11px] text-muted-foreground'>
                                        {t('ruleKeysNoMatch', {
                                          query: ruleSearch.trim(),
                                        })}
                                      </div>
                                    ) : (
                                      (['cluster', 'job'] as const).map(
                                        (scope) => {
                                          const items =
                                            filteredRuleCatalog.filter(
                                              (item) => item.scope === scope,
                                            );
                                          if (items.length === 0) {
                                            return null;
                                          }
                                          return (
                                            <div key={scope}>
                                              <div className='px-2.5 py-1 text-[10px] font-medium text-muted-foreground bg-muted/40'>
                                                {scope === 'cluster'
                                                  ? tMonitoring('scopeCluster')
                                                  : tMonitoring('scopeJob')}
                                              </div>
                                              {items.map((item) => {
                                                const checked = (
                                                  condition?.rule_keys || []
                                                ).includes(item.rule_key);
                                                return (
                                                  <div
                                                    key={item.rule_key}
                                                    className='flex items-center gap-2 px-2.5 py-1.5 text-xs cursor-pointer hover:bg-muted/30'
                                                  >
                                                    <Checkbox
                                                      label={item.name}
                                                      checked={checked}
                                                      onCheckedChange={(
                                                        value,
                                                      ) =>
                                                        handleConditionRuleKeyToggle(
                                                          tpl.code,
                                                          item.rule_key,
                                                          value === true,
                                                        )
                                                      }
                                                    />
                                                    <span className='ml-auto shrink-0 text-[10px] text-muted-foreground font-mono'>
                                                      {item.rule_key}
                                                    </span>
                                                  </div>
                                                );
                                              })}
                                            </div>
                                          );
                                        },
                                      )
                                    )}
                                  </div>
                                </div>
                              ) : null}
                            </div>
                          ) : null}
                        </div>
                      );
                    })}
                  </div>
                </div>
              ),
            )
          )}
        </div>

        <div className='rounded-lg bg-muted/30 p-3 space-y-2.5'>
          <div className='flex items-center gap-2'>
            <span className='text-xs font-medium'>{t('autoBundleTitle')}</span>
            <HelpHint
              label={t('autoBundleTitle')}
              content={t('autoBundleHint')}
              data-testid='auto-policy-auto-bundle-hint'
            />
          </div>

          <div className='space-y-3 pt-1'>
            <DiagnosticResourceSelector
              selectedResources={form.taskOptions.selected_resources || []}
              clusterOption={
                policy
                  ? policy.cluster_id > 0
                    ? clusterOptions.find(
                        (item) => item.cluster_id === policy.cluster_id,
                      ) ?? null
                    : policyDisplayEnv
                      ? {
                          cluster_id: 0,
                          cluster_name: scopeLabel,
                          environment: policyDisplayEnv,
                        }
                      : null
                  : form.scopeMode === 'cluster'
                    ? clusterOptions.find(
                        (item) => item.cluster_id === form.clusterId,
                      ) ?? null
                    : form.scopeMode === 'env' && form.environment
                      ? {
                          cluster_id: 0,
                          cluster_name: scopeLabel,
                          environment: form.environment,
                        }
                      : null
              }
              onChange={(resources: DiagnosticsResourceCode[]) =>
                setForm((f) => ({
                  ...f,
                  taskOptions: {
                    ...f.taskOptions,
                    selected_resources: resources,
                    include_thread_dump: resources.includes('thread_dump'),
                    include_jvm_dump: resources.includes('jvm_dump'),
                    resource_params: pruneResourceParams(
                      resources,
                      f.taskOptions.resource_params,
                    ),
                  },
                }))
              }
              resourceParams={form.taskOptions.resource_params}
              onResourceParamsChange={(resourceParams) =>
                setForm((f) => ({
                  ...f,
                  taskOptions: {
                    ...f.taskOptions,
                    resource_params: resourceParams,
                  },
                }))
              }
              disabled={formDisabled}
            />

            {(form.taskOptions.selected_resources || []).includes(
              'jvm_dump',
            ) ? (
              <div className='rounded-md bg-muted/40 p-3'>
                <NumberField
                  label={t('jvmMinFreeMBLabel')}
                  value={form.taskOptions.jvm_dump_min_free_mb ?? 2048}
                  disabled={formDisabled}
                  onValueChange={(v) =>
                    setForm((f) => ({
                      ...f,
                      taskOptions: {
                        ...f.taskOptions,
                        jvm_dump_min_free_mb: v,
                      },
                    }))
                  }
                  min={256}
                  step={256}
                />
              </div>
            ) : null}

            <div className='flex items-center gap-2'>
              <Checkbox
                id='auto-policy-auto-start-task'
                label={t('autoStartTaskLabel')}
                checked={form.autoStartTask}
                disabled={formDisabled}
                onCheckedChange={(v) =>
                  setField('autoStartTask', v === true)
                }
              />
              <HelpHint
                label={t('autoStartTaskLabel')}
                content={t('autoStartTaskHint')}
                data-testid='auto-policy-auto-start-hint'
              />
            </div>
          </div>
        </div>
      </div>

      <div className={layout.detailFoot}>
        {isAdminLocked ? (
          <DisabledReasonTooltip reason={t('adminOnlyProdOrGlobalPolicy')}>
            <span className='inline-flex' tabIndex={0}>
              <Button
                type='button'
                size='sm'
                disabled
                data-testid='policy-form-save'
              >
                {policy ? t('saveEdit') : t('createConfirm')}
              </Button>
            </span>
          </DisabledReasonTooltip>
        ) : (
          <Button
            type='button'
            size='sm'
            loading={saving}
            onClick={() => void handleSave()}
            data-testid='policy-form-save'
          >
            {policy ? t('saveEdit') : t('createConfirm')}
          </Button>
        )}
        <Button type='button' size='sm' variant='ghost' onClick={onCancel}>
          {commonT('cancel')}
        </Button>
        {policy && onDelete ? (
          <>
            <span className={layout.detailFootGrow} />
            {isAdminLocked ? (
              <DisabledReasonTooltip reason={t('adminOnlyProdOrGlobalPolicy')}>
                <span className='inline-flex' tabIndex={0}>
                  <Button type='button' size='sm' variant='ghost' disabled>
                    <Trash2 className='size-3.5' aria-hidden />
                    {t('deletePolicy')}
                  </Button>
                </span>
              </DisabledReasonTooltip>
            ) : (
              <ConfirmMorph
                label={t('deletePolicy')}
                icon={<Trash2 className='size-3.5' aria-hidden />}
                prompt={t('deletePolicyPrompt')}
                confirmLabel={t('deleteConfirm')}
                cancelLabel={commonT('cancel')}
                pendingLabel={t('deleting')}
                onConfirm={onDelete}
              />
            )}
          </>
        ) : null}
      </div>
    </div>
  );
}
