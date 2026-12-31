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

import {
  EnvironmentBadge,
  environmentLabelKey,
} from '@/components/common/cluster/ClusterEnvironment';
import {useEffect, useMemo, useState} from 'react';
import {useTranslations} from 'next-intl';
import {Collapsible as CollapsiblePrimitive} from 'radix-ui';
import {ChevronRight} from 'lucide-react';
import {AnimatedPlusIcon as Plus} from '@/components/icons/animated';
import {Combobox} from '@/components/arc/combobox/combobox';
import {Select} from '@/components/arc/select/select';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {Badge} from '@/components/ui/badge';
import {Button} from '@/components/ui/button';
import {Input} from '@/components/ui/input';
import {Checkbox} from '@/components/arc/checkbox/checkbox';
import {Label} from '@/components/ui/label';
import {Tooltip, TooltipContent, TooltipTrigger} from '@/components/ui/tooltip';
import {getK8sAppTemplateDefaults} from '@/lib/cluster-capabilities';
import {
  buildSyncTargetClusterOptions,
  filterClustersByExecutionMode,
  getSelectableSyncClusters,
  getSyncExecutionModeDescriptor,
  pickDefaultClusterForMode,
  resolveSyncExecutionMode,
  SYNC_EXECUTION_MODE_ORDER,
  type SyncExecutionModeKey,
} from '@/lib/sync-execution-modes';
import type {ClusterInfo} from '@/lib/services/cluster';
import type {NotificationRecipientUser} from '@/lib/services/monitoring';
import type {
  SyncJobCleanupRules,
  SyncTaskJobCleanup,
  SyncTaskJobCleanupMode,
  SyncTaskTimeoutDefaults,
} from '@/lib/services/sync';
import {cn} from '@/lib/utils';
import {CustomVariablesSection} from './CustomVariablesSection';
import {TaskAlertSection} from './TaskAlertSection';
import {JobCleanupRuleFields} from './job-table/JobCleanupRuleFields';
import {resolveBuiltinPreviewExpression} from './builtin-time-variables';
import {
  DEFAULT_TASK_JOB_CLEANUP,
  parseTaskTimeoutInput,
} from './sync-studio-utils';
import type {
  ExecutionMode,
  ObservabilityMode,
  TaskTimeoutKey,
  VariableRow,
} from './sync-studio-utils';
import {HelpPopover} from '@/components/common/layout/HelpPopover';

function TaskTimeoutInput({
  label,
  value,
  defaultSeconds,
  testId,
  onChange,
  onInvalidChange,
}: {
  label: string;
  value: string;
  defaultSeconds?: number;
  testId: string;
  onChange: (minutes: number | null) => void;
  onInvalidChange?: (invalid: boolean) => void;
}) {
  const t = useTranslations('workbenchStudio');
  const [draft, setDraft] = useState(value);
  useEffect(() => {
    setDraft(value);
  }, [value]);
  const parsed = parseTaskTimeoutInput(draft);
  const invalid = parsed === undefined;
  useEffect(() => {
    onInvalidChange?.(invalid);
  }, [invalid, onInvalidChange]);
  const defaultMinutes =
    defaultSeconds && defaultSeconds > 0
      ? Math.max(1, Math.round(defaultSeconds / 60))
      : 5;
  return (
    <div className='min-w-0 space-y-1'>
      <Label className='whitespace-nowrap text-[11px] text-muted-foreground'>
        {label}
      </Label>
      <Input
        value={draft}
        inputMode='numeric'
        data-testid={testId}
        aria-invalid={invalid}
        placeholder={t('timeoutDefaultPlaceholder', {minutes: defaultMinutes})}
        className={
          invalid
            ? 'h-9 rounded-[var(--radius-control)] border-destructive text-xs focus-visible:ring-destructive/40'
            : 'h-9 rounded-[var(--radius-control)] text-xs'
        }
        onChange={(event) => {
          const next = event.target.value;
          setDraft(next);
          const minutes = parseTaskTimeoutInput(next);
          if (minutes !== undefined) {
            onChange(minutes);
          }
        }}
      />
      <p
        className={cn(
          'min-h-3.5 text-[10px]',
          invalid ? 'text-destructive' : 'invisible',
        )}
        aria-hidden={!invalid || undefined}
      >
        {invalid ? t('timeoutInvalid') : '\u00a0'}
      </p>
    </div>
  );
}

const TIMEOUT_OPEN_STORAGE_KEY = 'stx_studio_sidebar_timeout_open';

function JobCleanupSection({
  value,
  onChange,
}: {
  value: SyncTaskJobCleanup;
  onChange: (value: SyncTaskJobCleanup | null) => void;
}) {
  const t = useTranslations('workbenchStudio');
  const handleMode = (mode: SyncTaskJobCleanupMode) => {
    if (mode === 'inherit') {
      onChange(null);
    } else if (mode === 'never') {
      onChange({mode: 'never'});
    } else {
      onChange({...DEFAULT_TASK_JOB_CLEANUP});
    }
  };
  const rules: SyncJobCleanupRules = {
    retention_days: value.retention_days ?? 0,
    success_retention_days: value.success_retention_days ?? null,
    canceled_retention_days: value.canceled_retention_days ?? null,
    failed_retention_days: value.failed_retention_days ?? null,
    max_instances_per_task: value.max_instances_per_task ?? 0,
    min_keep_per_task:
      value.min_keep_per_task ?? DEFAULT_TASK_JOB_CLEANUP.min_keep_per_task,
  };
  return (
    <div className='space-y-1.5'>
      <div className='flex items-center gap-2'>
        <Label className='text-[11px] text-muted-foreground'>
          {t('jobCleanupSettings')}
        </Label>
        <HelpPopover
          side='top'
          label={t('jobCleanupSettings')}
          content={t('jobCleanupSettingsHint')}
          data-testid='sync-job-cleanup-hint'
        />
      </div>
      <div data-testid='sync-job-cleanup-mode'>
        <SegmentedControl
          className='w-full'
          label={t('jobCleanupSettings')}
          value={value.mode}
          onValueChange={(next) => handleMode(next as SyncTaskJobCleanupMode)}
          options={[
            {value: 'inherit', label: t('jobCleanupInherit')},
            {value: 'custom', label: t('jobCleanupCustom')},
            {value: 'never', label: t('jobCleanupNever')},
          ]}
        />
      </div>
      {value.mode === 'custom' ? (
        <JobCleanupRuleFields
          value={rules}
          onChange={(patch) => onChange({...value, ...patch})}
          testIdPrefix='sync-job-cleanup'
          stacked
          className='pt-1'
        />
      ) : null}
    </div>
  );
}

function defaultTimeoutMinutes(defaultSeconds?: number): number {
  return defaultSeconds && defaultSeconds > 0
    ? Math.max(1, Math.round(defaultSeconds / 60))
    : 5;
}

function TimeoutSettingsSection({
  submitTimeoutMinutes,
  stopTimeoutMinutes,
  timeoutDefaults,
  onTaskTimeoutChange,
}: {
  submitTimeoutMinutes: string;
  stopTimeoutMinutes: string;
  timeoutDefaults?: SyncTaskTimeoutDefaults | null;
  onTaskTimeoutChange: (key: TaskTimeoutKey, minutes: number | null) => void;
}) {
  const t = useTranslations('workbenchStudio');
  const [open, setOpen] = useState(false);
  const [hydrated, setHydrated] = useState(false);
  const [submitInvalid, setSubmitInvalid] = useState(false);
  const [stopInvalid, setStopInvalid] = useState(false);
  const invalid = submitInvalid || stopInvalid;

  useEffect(() => {
    try {
      const raw = window.localStorage.getItem(TIMEOUT_OPEN_STORAGE_KEY);
      if (raw === '1' || raw === 'true') {
        setOpen(true);
      } else if (raw === '0' || raw === 'false') {
        setOpen(false);
      }
    } catch {}
    setHydrated(true);
  }, []);

  useEffect(() => {
    if (!hydrated || invalid) {
      return;
    }
    try {
      window.localStorage.setItem(TIMEOUT_OPEN_STORAGE_KEY, open ? '1' : '0');
    } catch {}
  }, [open, hydrated, invalid]);

  const forcedOpen = invalid || open;
  const submitDefault = defaultTimeoutMinutes(
    timeoutDefaults?.submit_timeout_seconds,
  );
  const stopDefault = defaultTimeoutMinutes(
    timeoutDefaults?.stop_timeout_seconds,
  );
  const submitParsed = parseTaskTimeoutInput(submitTimeoutMinutes);
  const stopParsed = parseTaskTimeoutInput(stopTimeoutMinutes);
  const submitCustom = submitParsed !== null && submitParsed !== undefined;
  const stopCustom = stopParsed !== null && stopParsed !== undefined;
  const custom = submitCustom || stopCustom;
  const submitLabel = submitCustom
    ? String(submitParsed)
    : String(submitDefault);
  const stopLabel = stopCustom ? String(stopParsed) : String(stopDefault);
  const summary = t('timeoutSummary', {
    submit: submitLabel,
    stop: stopLabel,
  });

  return (
    <CollapsiblePrimitive.Root
      open={forcedOpen}
      onOpenChange={(next) => {
        if (invalid) {
          setOpen(true);
          return;
        }
        setOpen(next);
      }}
      className='space-y-1.5'
    >
      <div className='flex min-w-0 items-center gap-1'>
        <CollapsiblePrimitive.Trigger
          type='button'
          data-testid='sync-timeout-section-trigger'
          className='flex min-w-0 flex-1 items-center gap-1 rounded-md px-0.5 py-0.5 text-left hover:bg-muted/40'
        >
          <ChevronRight
            className={cn(
              'size-3.5 shrink-0 text-muted-foreground transition-transform duration-200',
              forcedOpen && 'rotate-90',
            )}
          />
          <span className='min-w-0 flex-1 text-[11px] leading-4 text-muted-foreground'>
            {t('timeoutSettings')}
            {'：'}
            {custom
              ? summary
              : t('timeoutSummaryDefault', {
                  submit: submitLabel,
                  stop: stopLabel,
                })}
          </span>
          {custom ? (
            <Badge
              variant='secondary'
              className='h-4 shrink-0 px-1 text-[10px]'
            >
              {t('timeoutCustomBadge')}
            </Badge>
          ) : null}
        </CollapsiblePrimitive.Trigger>
        <HelpPopover
          side='top'
          label={t('timeoutSettings')}
          content={t('timeoutSettingsHint')}
          data-testid='sync-timeout-settings-hint'
        />
      </div>
      <CollapsiblePrimitive.Content forceMount asChild>
        <div
          className={cn(
            'grid transition-[grid-template-rows] duration-200 ease-out',
            forcedOpen ? 'grid-rows-[1fr]' : 'grid-rows-[0fr]',
          )}
        >
          <div className='overflow-hidden'>
            <div className='grid grid-cols-2 gap-2 pt-1'>
              <TaskTimeoutInput
                label={t('submitTimeoutSetting')}
                value={submitTimeoutMinutes}
                defaultSeconds={timeoutDefaults?.submit_timeout_seconds}
                testId='sync-submit-timeout-minutes'
                onChange={(minutes) =>
                  onTaskTimeoutChange('submit_timeout_minutes', minutes)
                }
                onInvalidChange={setSubmitInvalid}
              />
              <TaskTimeoutInput
                label={t('stopTimeoutSetting')}
                value={stopTimeoutMinutes}
                defaultSeconds={timeoutDefaults?.stop_timeout_seconds}
                testId='sync-stop-timeout-minutes'
                onChange={(minutes) =>
                  onTaskTimeoutChange('stop_timeout_minutes', minutes)
                }
                onInvalidChange={setStopInvalid}
              />
            </div>
          </div>
        </div>
      </CollapsiblePrimitive.Content>
    </CollapsiblePrimitive.Root>
  );
}

interface AppOverrideFieldConfig {
  key:
    | 'worker_count'
    | 'worker_slots'
    | 'worker_memory_mb'
    | 'worker_cpu_cores'
    | 'master_memory_mb'
    | 'active_deadline_seconds';
  labelKey:
    | 'appWorkerCount'
    | 'appWorkerSlots'
    | 'appWorkerMemoryMb'
    | 'appWorkerCpuCores'
    | 'appMasterMemoryMb'
    | 'appActiveDeadlineSec';
  testId: string;
  min: number;
  step?: number;
}

const APP_OVERRIDE_FIELDS: readonly AppOverrideFieldConfig[] = [
  {
    key: 'worker_count',
    labelKey: 'appWorkerCount',
    testId: 'sync-app-override-worker-count',
    min: 1,
  },
  {
    key: 'worker_slots',
    labelKey: 'appWorkerSlots',
    testId: 'sync-app-override-worker-slots',
    min: 1,
  },
  {
    key: 'worker_memory_mb',
    labelKey: 'appWorkerMemoryMb',
    testId: 'sync-app-override-worker-memory',
    min: 256,
    step: 256,
  },
  {
    key: 'worker_cpu_cores',
    labelKey: 'appWorkerCpuCores',
    testId: 'sync-app-override-worker-cpu',
    min: 1,
  },
  {
    key: 'master_memory_mb',
    labelKey: 'appMasterMemoryMb',
    testId: 'sync-app-override-master-memory',
    min: 256,
    step: 256,
  },
  {
    key: 'active_deadline_seconds',
    labelKey: 'appActiveDeadlineSec',
    testId: 'sync-app-override-deadline',
    min: 1,
  },
] as const;

function AppOverrideNumberInput({
  label,
  testId,
  min,
  step,
  templateDefault,
  overrideValue,
  placeholderWhenZero,
  onCommit,
}: {
  label: string;
  testId: string;
  min: number;
  step?: number;
  templateDefault: number;
  overrideValue: unknown;
  placeholderWhenZero?: string;
  onCommit: (next: number | null) => void;
}) {
  const numericOverride =
    overrideValue !== undefined &&
    overrideValue !== null &&
    overrideValue !== ''
      ? Number(overrideValue)
      : Number.NaN;
  const isOverridden =
    Number.isFinite(numericOverride) &&
    numericOverride > 0 &&
    numericOverride !== templateDefault;

  const inheritedDisplay = templateDefault > 0 ? String(templateDefault) : '';
  const externalValue = isOverridden
    ? String(Math.floor(numericOverride))
    : inheritedDisplay;

  const [focused, setFocused] = useState(false);
  const [draft, setDraft] = useState(externalValue);

  const displayedValue = focused ? draft : externalValue;

  return (
    <div className='min-w-0 space-y-1'>
      <Label className='flex items-center justify-between gap-1 whitespace-nowrap text-[11px] text-muted-foreground'>
        <span className='truncate'>{label}</span>
        {isOverridden ? (
          <span
            className='size-1.5 shrink-0 rounded-full bg-primary'
            aria-hidden
          />
        ) : null}
      </Label>
      <Input
        type='number'
        min={min}
        step={step}
        data-testid={testId}
        data-overridden={isOverridden ? 'true' : 'false'}
        placeholder={templateDefault === 0 ? placeholderWhenZero : undefined}
        className={cn(
          'h-8 rounded-[var(--radius-control)] text-xs tabular-nums',
          isOverridden
            ? 'border-primary/60 font-medium text-foreground'
            : 'text-muted-foreground',
        )}
        value={displayedValue}
        onFocus={() => {
          setFocused(true);
          setDraft(externalValue);
        }}
        onBlur={() => {
          setFocused(false);
          setDraft(externalValue);
        }}
        onChange={(event) => {
          const raw = event.target.value;
          if (focused) {
            setDraft(raw);
          }
          const trimmed = raw.trim();
          if (!trimmed) {
            onCommit(null);
            return;
          }
          const parsed = Number(trimmed);
          if (!Number.isFinite(parsed) || parsed <= 0) {
            return;
          }
          const nextInt = Math.floor(parsed);
          if (templateDefault > 0 && nextInt === templateDefault) {
            onCommit(null);
            return;
          }
          onCommit(nextInt);
        }}
      />
    </div>
  );
}

export function SettingsSidebarPanel({
  executionMode,
  observabilityMode = 'auto',
  onObservabilityModeChange,
  submitTimeoutMinutes = '',
  stopTimeoutMinutes = '',
  timeoutDefaults,
  onTaskTimeoutChange,
  jobCleanup,
  onJobCleanupChange,
  appOverrides = null,
  onAppOverridesChange,
  alertTaskId = null,
  alertTaskName,
  alertCanEdit = false,
  alertUsers = [],
  clusterId,
  clusters,
  detectedVariables,
  localConflicts,
  runtimeKeys = [],
  runtimeParameters = {},
  setRuntimeParameters,
  customVariableRows,
  onExecutionModeChange,
  clusterDisabled,
  onClusterChange,
  onOpenCreateCustomVariable,
  onOpenEditCustomVariable,
  onDeleteCustomVariable,
  onCopyCustomVariableReference,
  onCopyCustomVariableValue,
  onOpenTimeVariables,
}: {
  executionMode: ExecutionMode;
  observabilityMode?: ObservabilityMode;
  onObservabilityModeChange?: (value: ObservabilityMode) => void;
  submitTimeoutMinutes?: string;
  stopTimeoutMinutes?: string;
  timeoutDefaults?: SyncTaskTimeoutDefaults | null;
  onTaskTimeoutChange?: (key: TaskTimeoutKey, minutes: number | null) => void;
  jobCleanup?: SyncTaskJobCleanup;
  onJobCleanupChange?: (value: SyncTaskJobCleanup | null) => void;
  appOverrides?: Record<string, unknown> | null;
  onAppOverridesChange?: (next: Record<string, unknown> | null) => void;
  alertTaskId?: number | null;
  alertTaskName?: string;
  alertCanEdit?: boolean;
  alertUsers?: NotificationRecipientUser[];
  clusterId: string;
  clusters: ClusterInfo[];
  detectedVariables: string[];
  localConflicts?: string[];
  runtimeKeys?: string[];
  runtimeParameters?: Record<string, string>;
  setRuntimeParameters?: (values: Record<string, string>) => void;
  customVariableRows: VariableRow[];
  onExecutionModeChange: (value: ExecutionMode) => void;
  clusterDisabled?: boolean;
  onClusterChange: (value: string) => void;
  onOpenCreateCustomVariable: () => void;
  onOpenEditCustomVariable: (item: VariableRow) => void;
  onDeleteCustomVariable: (id: string) => void;
  onCopyCustomVariableReference: (key: string) => void;
  onCopyCustomVariableValue: (value: string) => void;
  onOpenTimeVariables?: () => void;
}) {
  const t = useTranslations('workbenchStudio');
  const tCluster = useTranslations('cluster');
  const builtinPreviewNow = useMemo(() => new Date(), []);

  const selectableClusters = useMemo(
    () => getSelectableSyncClusters(clusters),
    [clusters],
  );
  const selectedCluster = useMemo(
    () =>
      selectableClusters.find((c) => String(c.id) === String(clusterId)) ??
      null,
    [selectableClusters, clusterId],
  );
  const activeMode = useMemo(
    () =>
      resolveSyncExecutionMode(
        executionMode,
        selectedCluster,
        selectableClusters,
      ),
    [executionMode, selectedCluster, selectableClusters],
  );
  const activeModeMeta = getSyncExecutionModeDescriptor(activeMode);

  const modeCounts = useMemo(
    () => ({
      bare_metal: filterClustersByExecutionMode(
        selectableClusters,
        'bare_metal',
      ).length,
      kubernetes_session: filterClustersByExecutionMode(
        selectableClusters,
        'kubernetes_session',
      ).length,
      kubernetes_application: filterClustersByExecutionMode(
        selectableClusters,
        'kubernetes_application',
      ).length,
      local: 0,
    }),
    [selectableClusters],
  );

  const modeSelectOptions = useMemo(
    () =>
      SYNC_EXECUTION_MODE_ORDER.filter((key) => {
        if (key === 'local' || key === activeMode) {
          return true;
        }
        return modeCounts[key] > 0;
      }).map((key) => {
        const meta = getSyncExecutionModeDescriptor(key);
        const count = modeCounts[key];
        const baseLabel = t(meta.modeLabelKey);
        return {
          value: key,
          label: count > 0 ? `${baseLabel} · ${count}` : baseLabel,
        };
      }),
    [activeMode, modeCounts, t],
  );

  const clustersInActiveMode = useMemo(
    () => filterClustersByExecutionMode(selectableClusters, activeMode),
    [activeMode, selectableClusters],
  );

  const targetOptions = useMemo(
    () =>
      buildSyncTargetClusterOptions(
        clustersInActiveMode,
        tCluster('defaultBadge'),
      ).map((opt, i) => ({
        ...opt,
        label:
          opt.label +
          ' · ' +
          t(environmentLabelKey(clustersInActiveMode[i].environment)),
      })),
    [clustersInActiveMode, tCluster, t],
  );

  const activeTargetValue = useMemo(
    () =>
      clustersInActiveMode.some((c) => String(c.id) === String(clusterId))
        ? String(clusterId)
        : '__empty__',
    [clustersInActiveMode, clusterId],
  );

  const isAppTemplateSelected = activeMode === 'kubernetes_application';
  const templateDefaults = useMemo(
    () => getK8sAppTemplateDefaults(selectedCluster),
    [selectedCluster],
  );

  const [appOverridesOpen, setAppOverridesOpen] = useState(false);

  const hasAppOverrides = useMemo(
    () =>
      APP_OVERRIDE_FIELDS.some(({key}) => {
        const raw = appOverrides?.[key];
        if (raw === undefined || raw === null || raw === '') {
          return false;
        }
        const num = Number(raw);
        if (!Number.isFinite(num) || num <= 0) {
          return false;
        }
        return num !== templateDefaults[key];
      }),
    [appOverrides, templateDefaults],
  );

  const handleSyncModeChange = (rawMode: string) => {
    const nextMode = rawMode as SyncExecutionModeKey;
    const descriptor = getSyncExecutionModeDescriptor(nextMode);
    if (!descriptor.requiresTarget) {
      if (executionMode !== 'local') {
        onExecutionModeChange('local');
      }
      if (appOverrides && Object.keys(appOverrides).length > 0) {
        onAppOverridesChange?.(null);
      }
      return;
    }

    if (executionMode !== 'cluster') {
      onExecutionModeChange('cluster');
    }
    const defaultCluster = pickDefaultClusterForMode(
      selectableClusters,
      nextMode,
      clusterId,
    );
    const nextClusterId = defaultCluster ? String(defaultCluster.id) : '';
    if (nextClusterId !== String(clusterId)) {
      onClusterChange(nextClusterId);
    }
    if (
      !descriptor.supportsOverrides &&
      appOverrides &&
      Object.keys(appOverrides).length > 0
    ) {
      onAppOverridesChange?.(null);
    }
  };

  const commitAppOverrideField = (
    key: AppOverrideFieldConfig['key'],
    value: number | null,
  ) => {
    if (!onAppOverridesChange) {
      return;
    }
    const next: Record<string, unknown> = {...(appOverrides || {})};
    if (
      value === null ||
      (templateDefaults[key] > 0 && value === templateDefaults[key])
    ) {
      delete next[key];
    } else {
      next[key] = value;
    }
    for (const field of APP_OVERRIDE_FIELDS) {
      const raw = next[field.key];
      if (
        raw !== undefined &&
        Number(raw) === templateDefaults[field.key] &&
        templateDefaults[field.key] > 0
      ) {
        delete next[field.key];
      }
    }
    onAppOverridesChange(Object.keys(next).length > 0 ? next : null);
  };

  return (
    <div
      className='flex h-full min-h-0 w-full min-w-0 flex-col overflow-y-auto'
      data-testid='sync-settings-scroll-container'
    >
      <section aria-label={t('advancedPropertiesTask')} className='shrink-0'>
        <div className='flex items-center border-b border-border/60 px-3 py-2'>
          <h2 className='text-xs font-medium text-foreground'>
            {t('advancedPropertiesTask')}
          </h2>
        </div>
        <div className='space-y-4 px-3 py-3'>
          <div className='space-y-3'>
            <Select
              label={t('executionMode')}
              disabled={clusterDisabled}
              value={activeMode}
              options={modeSelectOptions}
              onValueChange={handleSyncModeChange}
              data-testid='sync-execution-mode-select'
            />

            {activeModeMeta.requiresTarget ? (
              <div className='flex items-end gap-2'>
                <div className='min-w-0 flex-1'>
                  <Combobox
                    label={t(activeModeMeta.targetLabelKey)}
                    placeholder={t(activeModeMeta.targetPlaceholderKey)}
                    emptyMessage={t('unselected')}
                    disabled={clusterDisabled}
                    value={activeTargetValue}
                    onValueChange={onClusterChange}
                    options={[
                      {value: '__empty__', label: t('unassignedCluster')},
                      ...targetOptions,
                    ]}
                    data-testid='sync-target-cluster-combobox'
                  />
                </div>
                {selectedCluster ? (
                  <div className='shrink-0 pb-1.5'>
                    <EnvironmentBadge
                      environment={selectedCluster.environment}
                    />
                  </div>
                ) : null}
              </div>
            ) : null}
            {isAppTemplateSelected && onAppOverridesChange ? (
              <CollapsiblePrimitive.Root
                open={appOverridesOpen}
                onOpenChange={setAppOverridesOpen}
                className='space-y-1.5 border-t-[0.5px] border-border/70 pt-2.5'
                data-testid='sync-app-overrides-section'
              >
                <div className='flex min-w-0 items-center gap-1'>
                  <CollapsiblePrimitive.Trigger
                    type='button'
                    data-testid='sync-app-overrides-trigger'
                    className='flex min-w-0 flex-1 items-center gap-1 rounded-md px-0.5 py-0.5 text-left hover:bg-muted/40'
                  >
                    <ChevronRight
                      className={cn(
                        'size-3.5 shrink-0 text-muted-foreground transition-transform duration-200',
                        appOverridesOpen && 'rotate-90',
                      )}
                    />
                    <span className='min-w-0 flex-1 truncate text-[11px] leading-4 text-muted-foreground'>
                      {t('appOverridesTitle')}
                      {'：'}
                      {hasAppOverrides
                        ? t('appOverridesCustom')
                        : t('appOverridesDefault')}
                    </span>
                    {hasAppOverrides ? (
                      <Badge
                        variant='secondary'
                        className='h-4 shrink-0 px-1 text-[10px]'
                      >
                        {t('appOverridesCustom')}
                      </Badge>
                    ) : null}
                  </CollapsiblePrimitive.Trigger>
                  {hasAppOverrides ? (
                    <button
                      type='button'
                      data-testid='sync-app-overrides-reset'
                      className='shrink-0 rounded px-1.5 py-0.5 text-[11px] text-primary hover:bg-muted/60'
                      onClick={() => onAppOverridesChange(null)}
                    >
                      {t('appOverridesReset')}
                    </button>
                  ) : null}
                  <HelpPopover
                    side='top'
                    label={t('appOverridesTitle')}
                    content={t('appOverridesHint')}
                  />
                </div>
                <CollapsiblePrimitive.Content>
                  <div className='grid grid-cols-2 gap-2 pt-1'>
                    {APP_OVERRIDE_FIELDS.map((field) => (
                      <AppOverrideNumberInput
                        key={`${clusterId}-${field.key}`}
                        label={t(field.labelKey)}
                        testId={field.testId}
                        min={field.min}
                        step={field.step}
                        templateDefault={templateDefaults[field.key]}
                        overrideValue={appOverrides?.[field.key]}
                        placeholderWhenZero={
                          field.key === 'active_deadline_seconds'
                            ? t('appOverrideUnlimited')
                            : undefined
                        }
                        onCommit={(val) =>
                          commitAppOverrideField(field.key, val)
                        }
                      />
                    ))}
                  </div>
                </CollapsiblePrimitive.Content>
              </CollapsiblePrimitive.Root>
            ) : null}
          </div>

          <div className='space-y-2.5'>
            <div className='flex items-center justify-between gap-2'>
              <div className='flex min-w-0 items-center gap-1.5'>
                <span className='text-xs font-medium text-foreground'>
                  {t('taskVariables')}
                </span>
                <HelpPopover
                  side='top'
                  label={t('taskVariables')}
                  content={t('taskVariablesHint')}
                  data-testid='sync-task-variables-hint'
                />
              </div>
              <Button
                type='button'
                size='sm'
                variant='outline'
                className='h-9 gap-1 rounded-[var(--radius-control)] px-2.5 text-xs'
                onClick={onOpenCreateCustomVariable}
              >
                <Plus className='size-3.5' />
                {t('add')}
              </Button>
            </div>

            <CustomVariablesSection
              embedded
              localConflicts={localConflicts}
              variables={customVariableRows}
              onOpenCreate={onOpenCreateCustomVariable}
              onOpenEdit={onOpenEditCustomVariable}
              onDelete={onDeleteCustomVariable}
              onCopyReference={onCopyCustomVariableReference}
              onCopyValue={onCopyCustomVariableValue}
            />

            {runtimeKeys.length > 0 && setRuntimeParameters && (
              <details className='space-y-2 border-t pt-2 text-xs'>
                <summary className='cursor-pointer font-medium'>
                  {t('runtimeParameters')} (
                  {
                    runtimeKeys.filter((key) =>
                      Object.hasOwn(runtimeParameters, key),
                    ).length
                  }
                  )
                </summary>
                <p className='text-muted-foreground'>{t('runtimeHint')}</p>
                {runtimeKeys.map((key) => (
                  <div key={key} className='space-y-1 [overflow-wrap:anywhere]'>
                    <Checkbox
                      label={key}
                      checked={Object.hasOwn(runtimeParameters, key)}
                      onCheckedChange={(enabled) => {
                        const next = {...runtimeParameters};
                        if (enabled) {
                          setRuntimeParameters({...next, [key]: ''});
                        } else {
                          delete next[key];
                          setRuntimeParameters(next);
                        }
                      }}
                    />
                    {Object.hasOwn(runtimeParameters, key) && (
                      <Input
                        type='password'
                        autoComplete='off'
                        aria-label={key}
                        value={runtimeParameters[key]}
                        onChange={(e) =>
                          setRuntimeParameters({
                            ...runtimeParameters,
                            [key]: e.target.value,
                          })
                        }
                      />
                    )}
                  </div>
                ))}
              </details>
            )}
            {detectedVariables.length > 0 ? (
              <div
                className='flex flex-wrap gap-1.5'
                aria-label={t('detectedVariables')}
              >
                {detectedVariables.map((variable) => (
                  <Tooltip key={variable}>
                    <TooltipTrigger asChild>
                      <Badge
                        variant='outline'
                        className='cursor-help bg-background/80 px-1.5 py-0 font-mono text-[10px]'
                      >
                        {`{{${variable}}}`}
                      </Badge>
                    </TooltipTrigger>
                    <TooltipContent className='max-w-[320px] break-all text-xs'>
                      <div>{`{{${variable}}}`}</div>
                      {resolveBuiltinPreviewExpression(
                        variable,
                        builtinPreviewNow,
                      ) ? (
                        <div className='mt-1 text-muted-foreground'>
                          {t('builtinPreviewResult', {
                            value:
                              resolveBuiltinPreviewExpression(
                                variable,
                                builtinPreviewNow,
                              ) || '-',
                          })}
                        </div>
                      ) : null}
                    </TooltipContent>
                  </Tooltip>
                ))}
              </div>
            ) : null}

            {onOpenTimeVariables ? (
              <button
                type='button'
                className='inline-flex items-center gap-0.5 text-[11px] text-muted-foreground hover:text-foreground'
                onClick={onOpenTimeVariables}
              >
                <span>{t('builtinTimeVariables')}</span>
                <ChevronRight className='size-3.5' />
              </button>
            ) : null}
          </div>
        </div>
      </section>

      <section
        aria-label={t('advancedPropertiesRuntime')}
        className='shrink-0 border-t border-border/70'
      >
        <div className='flex items-center border-b border-border/60 px-3 py-2'>
          <h2 className='text-xs font-medium text-foreground'>
            {t('advancedPropertiesRuntime')}
          </h2>
        </div>
        <div className='space-y-4 px-3 py-3'>
          {executionMode === 'cluster' && onObservabilityModeChange ? (
            <div className='space-y-1.5'>
              <div className='flex items-center gap-2'>
                <Label className='text-[11px] text-muted-foreground'>
                  {t('observabilitySetting')}
                </Label>
                <HelpPopover
                  side='top'
                  label={t('observabilitySetting')}
                  content={t('observabilityHint')}
                  data-testid='sync-observability-hint'
                />
              </div>
              <div data-testid='sync-observability-mode'>
                <SegmentedControl
                  className='w-full'
                  label={t('observabilitySetting')}
                  value={observabilityMode}
                  onValueChange={(value) =>
                    onObservabilityModeChange(value as ObservabilityMode)
                  }
                  options={[
                    {value: 'auto', label: t('observabilityAuto')},
                    {value: 'on', label: t('observabilityOn')},
                    {value: 'off', label: t('observabilityOff')},
                  ]}
                />
              </div>
            </div>
          ) : null}

          {executionMode === 'cluster' && onTaskTimeoutChange ? (
            <TimeoutSettingsSection
              submitTimeoutMinutes={submitTimeoutMinutes}
              stopTimeoutMinutes={stopTimeoutMinutes}
              timeoutDefaults={timeoutDefaults}
              onTaskTimeoutChange={onTaskTimeoutChange}
            />
          ) : null}
          {onJobCleanupChange ? (
            <JobCleanupSection
              value={jobCleanup ?? {mode: 'inherit'}}
              onChange={onJobCleanupChange}
            />
          ) : null}
          {alertTaskId ? (
            <TaskAlertSection
              taskId={alertTaskId}
              taskName={alertTaskName}
              clusterId={Number(clusterId) || null}
              canEdit={alertCanEdit}
              users={alertUsers}
            />
          ) : null}
        </div>
      </section>
    </div>
  );
}
