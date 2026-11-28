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

import {useEffect, useMemo, useState} from 'react';
import {useTranslations} from 'next-intl';
import {Collapsible as CollapsiblePrimitive} from 'radix-ui';
import {isSoleDefaultCluster} from '@/lib/cluster-preference';
import {getClusterCapabilitiesFromCluster} from '@/lib/cluster-capabilities';
import {ChevronRight, Plus} from 'lucide-react';
import {Combobox} from '@/components/arc/combobox/combobox';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {Badge} from '@/components/ui/badge';
import {cn} from '@/lib/utils';
import {Button} from '@/components/ui/button';
import {Input} from '@/components/ui/input';
import {Label} from '@/components/ui/label';
import {Tooltip, TooltipContent, TooltipTrigger} from '@/components/ui/tooltip';
import {HelpHint} from '@/components/common/HelpHint';
import type {ClusterInfo} from '@/lib/services/cluster';
import type {NotificationRecipientUser} from '@/lib/services/monitoring';
import type {SyncTaskTimeoutDefaults} from '@/lib/services/sync';
import {CustomVariablesSection} from './CustomVariablesSection';
import {TaskAlertSection} from './TaskAlertSection';
import {resolveBuiltinPreviewExpression} from './builtin-time-variables';
import {parseTaskTimeoutInput} from './sync-studio-utils';
import type {
  ExecutionMode,
  ObservabilityMode,
  TaskTimeoutKey,
  VariableRow,
} from './sync-studio-utils';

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
            ? 'h-9 rounded-[var(--radius-control)] text-xs border-destructive focus-visible:ring-destructive/40'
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
      {invalid ? (
        <p className='text-[10px] text-destructive'>{t('timeoutInvalid')}</p>
      ) : null}
    </div>
  );
}

const TIMEOUT_OPEN_STORAGE_KEY = 'stx_studio_sidebar_timeout_open';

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
    } catch {
    }
    setHydrated(true);
  }, []);

  useEffect(() => {
    if (!hydrated || invalid) {
      return;
    }
    try {
      window.localStorage.setItem(TIMEOUT_OPEN_STORAGE_KEY, open ? '1' : '0');
    } catch {
    }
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
        <HelpHint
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

export function SettingsSidebarPanel({
  executionMode,
  observabilityMode = 'auto',
  onObservabilityModeChange,
  submitTimeoutMinutes = '',
  stopTimeoutMinutes = '',
  timeoutDefaults,
  onTaskTimeoutChange,
  appOverrides = null,
  onAppOverridesChange,
  alertTaskId = null,
  alertTaskName,
  alertCanEdit = false,
  alertUsers = [],
  clusterId,
  clusters,
  detectedVariables,
  customVariableRows,
  onExecutionModeChange,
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
  appOverrides?: Record<string, unknown> | null;
  onAppOverridesChange?: (next: Record<string, unknown> | null) => void;
  alertTaskId?: number | null;
  alertTaskName?: string;
  alertCanEdit?: boolean;
  alertUsers?: NotificationRecipientUser[];
  clusterId: string;
  clusters: ClusterInfo[];
  detectedVariables: string[];
  customVariableRows: VariableRow[];
  onExecutionModeChange: (value: ExecutionMode) => void;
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
    () =>
      clusters.filter(
        (c) => !getClusterCapabilitiesFromCluster(c).isEphemeralApp,
      ),
    [clusters],
  );
  const selectedCluster = useMemo(
    () => selectableClusters.find((c) => String(c.id) === String(clusterId)),
    [selectableClusters, clusterId],
  );
  const selectedClusterCaps = useMemo(
    () => getClusterCapabilitiesFromCluster(selectedCluster),
    [selectedCluster],
  );
  const isAppTemplateSelected = selectedClusterCaps.isK8sAppTemplate;
  const formatClusterModeTag = (cluster: ClusterInfo) => {
    const caps = getClusterCapabilitiesFromCluster(cluster);
    if (caps.isK8sAppTemplate) {
      return tCluster('k8s.deployModeShortApp');
    }
    if (caps.isK8sSession) {
      return tCluster('k8s.deployModeShortSession');
    }
    return tCluster('k8s.deployModeShortBareMetal');
  };
  const [appOverridesOpen, setAppOverridesOpen] = useState(false);

  const updateAppOverrideNumber = (key: string, raw: string) => {
    if (!onAppOverridesChange) {
      return;
    }
    const next: Record<string, unknown> = {...(appOverrides || {})};
    const trimmed = raw.trim();
    if (!trimmed) {
      delete next[key];
    } else {
      const parsed = Number(trimmed);
      if (!Number.isFinite(parsed) || parsed <= 0) {
        return;
      }
      next[key] = Math.floor(parsed);
    }
    onAppOverridesChange(Object.keys(next).length > 0 ? next : null);
  };

  const hasAppOverrides = Boolean(
    appOverrides &&
      Object.values(appOverrides).some(
        (v) => v !== undefined && v !== null && v !== '',
      ),
  );
  return (
    <div className='flex h-full min-h-0 w-full min-w-0 flex-col'>
      <section
        aria-label={t('advancedPropertiesTask')}
        className='flex min-h-0 flex-1 flex-col'
      >
        <div className='flex shrink-0 items-center border-b border-border/60 px-3 py-2'>
          <h2 className='text-xs font-medium text-foreground'>
            {t('advancedPropertiesTask')}
          </h2>
        </div>
        <div className='min-h-0 flex-1 space-y-4 overflow-y-auto px-3 py-3'>
          <div className='space-y-3'>
            <div className='space-y-1.5'>
              <Label className='text-[11px] text-muted-foreground'>
                {t('executionMode')}
              </Label>
              <SegmentedControl
                className='w-full'
                label={t('executionMode')}
                value={executionMode}
                onValueChange={(value) =>
                  onExecutionModeChange(value as ExecutionMode)
                }
                options={(() => {
                  const supportsLocal =
                    !selectedCluster || selectedClusterCaps.isBareMetal;
                  const opts = [{value: 'cluster', label: t('clusterMode')}];
                  if (supportsLocal) {
                    opts.push({value: 'local', label: t('localMode')});
                  }
                  return opts;
                })()}
              />
            </div>

            {executionMode === 'cluster' ? (
              <div className='space-y-1.5'>
                <Combobox
                  label={t('zetaCluster')}
                  placeholder={t('selectCluster')}
                  emptyMessage={t('unselected')}
                  value={clusterId}
                  onValueChange={onClusterChange}
                  options={selectableClusters.map((cluster) => {
                    const modeTag = formatClusterModeTag(cluster);
                    const defaultSuffix = isSoleDefaultCluster(
                      selectableClusters,
                      cluster.id,
                    )
                      ? ` · ${tCluster('defaultBadge')}`
                      : '';
                    return {
                      value: String(cluster.id),
                      label: `${cluster.name} · ${modeTag}${defaultSuffix}`,
                      keywords: [
                        cluster.name,
                        modeTag,
                        getClusterCapabilitiesFromCluster(cluster)
                          .deployModeLabel,
                      ],
                    };
                  })}
                />
                {selectedCluster ? (
                  <div
                    className='flex items-center justify-between gap-2 px-0.5 text-[11px] text-muted-foreground'
                    data-testid='sync-selected-cluster-mode-badge'
                  >
                    <span>{tCluster('k8s.targetEnvironment')}</span>
                    <Badge variant='secondary' className='font-normal'>
                      {formatClusterModeTag(selectedCluster)}
                    </Badge>
                  </div>
                ) : null}
              </div>
            ) : null}

            {executionMode === 'cluster' &&
            isAppTemplateSelected &&
            onAppOverridesChange ? (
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
                  <HelpHint
                    side='top'
                    label={t('appOverridesTitle')}
                    content={t('appOverridesHint')}
                  />
                </div>
                <CollapsiblePrimitive.Content>
                  <div className='grid grid-cols-2 gap-2 pt-1'>
                    <div className='min-w-0 space-y-1'>
                      <Label className='whitespace-nowrap text-[11px] text-muted-foreground'>
                        {t('appWorkerCount')}
                      </Label>
                      <Input
                        type='number'
                        min={1}
                        data-testid='sync-app-override-worker-count'
                        className='h-8 rounded-[var(--radius-control)] text-xs tabular-nums'
                        value={
                          appOverrides?.['worker_count'] !== undefined
                            ? String(appOverrides['worker_count'])
                            : ''
                        }
                        onChange={(e) =>
                          updateAppOverrideNumber('worker_count', e.target.value)
                        }
                      />
                    </div>
                    <div className='min-w-0 space-y-1'>
                      <Label className='whitespace-nowrap text-[11px] text-muted-foreground'>
                        {t('appWorkerSlots')}
                      </Label>
                      <Input
                        type='number'
                        min={1}
                        data-testid='sync-app-override-worker-slots'
                        className='h-8 rounded-[var(--radius-control)] text-xs tabular-nums'
                        value={
                          appOverrides?.['worker_slots'] !== undefined
                            ? String(appOverrides['worker_slots'])
                            : ''
                        }
                        onChange={(e) =>
                          updateAppOverrideNumber('worker_slots', e.target.value)
                        }
                      />
                    </div>
                    <div className='min-w-0 space-y-1'>
                      <Label className='whitespace-nowrap text-[11px] text-muted-foreground'>
                        {t('appWorkerMemoryMb')}
                      </Label>
                      <Input
                        type='number'
                        min={512}
                        step={256}
                        data-testid='sync-app-override-worker-memory'
                        className='h-8 rounded-[var(--radius-control)] text-xs tabular-nums'
                        value={
                          appOverrides?.['worker_memory_mb'] !== undefined
                            ? String(appOverrides['worker_memory_mb'])
                            : ''
                        }
                        onChange={(e) =>
                          updateAppOverrideNumber(
                            'worker_memory_mb',
                            e.target.value,
                          )
                        }
                      />
                    </div>
                    <div className='min-w-0 space-y-1'>
                      <Label className='whitespace-nowrap text-[11px] text-muted-foreground'>
                        {t('appWorkerCpuCores')}
                      </Label>
                      <Input
                        type='number'
                        min={1}
                        data-testid='sync-app-override-worker-cpu'
                        className='h-8 rounded-[var(--radius-control)] text-xs tabular-nums'
                        value={
                          appOverrides?.['worker_cpu_cores'] !== undefined
                            ? String(appOverrides['worker_cpu_cores'])
                            : ''
                        }
                        onChange={(e) =>
                          updateAppOverrideNumber(
                            'worker_cpu_cores',
                            e.target.value,
                          )
                        }
                      />
                    </div>
                    <div className='min-w-0 space-y-1'>
                      <Label className='whitespace-nowrap text-[11px] text-muted-foreground'>
                        {t('appMasterMemoryMb')}
                      </Label>
                      <Input
                        type='number'
                        min={512}
                        step={256}
                        data-testid='sync-app-override-master-memory'
                        className='h-8 rounded-[var(--radius-control)] text-xs tabular-nums'
                        value={
                          appOverrides?.['master_memory_mb'] !== undefined
                            ? String(appOverrides['master_memory_mb'])
                            : ''
                        }
                        onChange={(e) =>
                          updateAppOverrideNumber(
                            'master_memory_mb',
                            e.target.value,
                          )
                        }
                      />
                    </div>
                    <div className='min-w-0 space-y-1'>
                      <Label className='whitespace-nowrap text-[11px] text-muted-foreground'>
                        {t('appActiveDeadlineSec')}
                      </Label>
                      <Input
                        type='number'
                        min={1}
                        data-testid='sync-app-override-deadline'
                        className='h-8 rounded-[var(--radius-control)] text-xs tabular-nums'
                        value={
                          appOverrides?.['active_deadline_seconds'] !== undefined
                            ? String(appOverrides['active_deadline_seconds'])
                            : ''
                        }
                        onChange={(e) =>
                          updateAppOverrideNumber(
                            'active_deadline_seconds',
                            e.target.value,
                          )
                        }
                      />
                    </div>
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
                <HelpHint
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
              variables={customVariableRows}
              onOpenCreate={onOpenCreateCustomVariable}
              onOpenEdit={onOpenEditCustomVariable}
              onDelete={onDeleteCustomVariable}
              onCopyReference={onCopyCustomVariableReference}
              onCopyValue={onCopyCustomVariableValue}
            />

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
                <ChevronRight className='size-3' />
              </button>
            ) : null}
          </div>
        </div>
      </section>

      <section
        aria-label={t('advancedPropertiesRuntime')}
        className='flex min-h-0 flex-1 flex-col border-t border-border/70'
      >
        <div className='flex shrink-0 items-center border-b border-border/60 px-3 py-2'>
          <h2 className='text-xs font-medium text-foreground'>
            {t('advancedPropertiesRuntime')}
          </h2>
        </div>
        <div className='min-h-0 flex-1 space-y-4 overflow-y-auto px-3 py-3'>
          {executionMode === 'cluster' && onObservabilityModeChange ? (
            <div className='space-y-1.5'>
              <div className='flex items-center gap-2'>
                <Label className='text-[11px] text-muted-foreground'>
                  {t('observabilitySetting')}
                </Label>
                <HelpHint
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
