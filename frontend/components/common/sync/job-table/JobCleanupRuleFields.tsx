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

import {useState, type ReactNode} from 'react';
import {useTranslations} from 'next-intl';
import {Collapsible as CollapsiblePrimitive} from 'radix-ui';
import {ChevronRight} from 'lucide-react';
import {Checkbox} from '@/components/arc/checkbox/checkbox';
import {NumberField} from '@/components/arc/number-field/number-field';
import {HelpHint} from '@/components/common/HelpHint';
import type {SyncJobCleanupRules} from '@/lib/services/sync';
import {cn} from '@/lib/utils';

const STATUS_KEYS = ['success', 'canceled', 'failed'] as const;
type CleanupStatus = (typeof STATUS_KEYS)[number];
type StatusDaysKey = `${CleanupStatus}_retention_days`;

const MAX_DAYS = 3650;
const MAX_INSTANCES = 100000;
const DEFAULT_MIN_KEEP = 10;

function hasAdvancedRules(rules: SyncJobCleanupRules): boolean {
  return (
    STATUS_KEYS.some((status) => rules[`${status}_retention_days`] !== null) ||
    rules.max_instances_per_task > 0 ||
    rules.min_keep_per_task !== DEFAULT_MIN_KEEP
  );
}

export function isJobCleanupMinKeepValid(rules: SyncJobCleanupRules): boolean {
  return (
    rules.max_instances_per_task === 0 ||
    rules.min_keep_per_task <= rules.max_instances_per_task
  );
}

/**
 * 全局清理策略弹窗和工作台任务级自定义共用的规则表单：默认只露出通用保留天数，状态、数量等收进「高级设置」。
 * Shared rule form for the global cleanup dialog and the task-level override: only the general retention days
 * show by default, while per-status and count rules live under "Advanced".
 */
export function JobCleanupRuleFields({
  value,
  onChange,
  disabled,
  testIdPrefix,
  stacked = false,
  advancedExtra,
  previewDays,
  className,
}: {
  value: SyncJobCleanupRules;
  onChange: (patch: Partial<SyncJobCleanupRules>) => void;
  disabled?: boolean;
  testIdPrefix: string;
  /** 窄侧栏中单列排布。/ Single-column layout for narrow sidebars. */
  stacked?: boolean;
  /** 追加到高级设置末尾的字段。/ Extra fields appended to the advanced section. */
  advancedExtra?: ReactNode;
  /** 全局预览保留天数；预览不受通用天数约束，需在摘要中单独说明。/ Global preview retention; previews ignore the general days, so the summary states it separately. */
  previewDays?: number;
  className?: string;
}) {
  const t = useTranslations('jobTable.cleanup');
  const general = value.retention_days;
  const minKeepValid = isJobCleanupMinKeepValid(value);
  const customized = hasAdvancedRules(value);
  const [advancedOpen, setAdvancedOpen] = useState(
    () => customized || !minKeepValid,
  );
  const basicSummary =
    general > 0
      ? value.min_keep_per_task > 0
        ? t('basicSummary', {days: general, count: value.min_keep_per_task})
        : t('basicSummaryNoMinKeep', {days: general})
      : t('basicSummaryOff');

  const summary = [
    ...STATUS_KEYS.map((status) => {
      const days =
        value[`${status}_retention_days` as StatusDaysKey] ?? general;
      const label = t(`status.${status}`);
      return days > 0
        ? t('summaryDays', {status: label, days})
        : t('summaryNoTime', {status: label});
    }),
    value.min_keep_per_task > 0
      ? t('summaryMinKeep', {count: value.min_keep_per_task})
      : null,
    value.max_instances_per_task > 0
      ? t('summaryMax', {count: value.max_instances_per_task})
      : null,
    t('summaryActive'),
  ].filter((line): line is string => line !== null);

  return (
    <div className={cn('space-y-3', className)}>
      <NumberField
        label={t('retentionDays')}
        labelAddon={
          <HelpHint
            label={t('retentionDays')}
            content={t('retentionDaysHint')}
          />
        }
        value={general}
        onValueChange={(next) => onChange({retention_days: next})}
        min={0}
        max={MAX_DAYS}
        suffix={t('daysSuffix')}
        disabled={disabled}
        data-testid={`${testIdPrefix}-retention_days`}
      />
      <p
        className='-mt-1 text-xs text-muted-foreground'
        data-testid={`${testIdPrefix}-basic-summary`}
      >
        {basicSummary}
        {previewDays && previewDays > 0
          ? ` ${t('basicSummaryPreview', {days: previewDays})}`
          : null}
        {customized ? ` ${t('basicSummaryAdjusted')}` : null}
      </p>
      <CollapsiblePrimitive.Root
        open={advancedOpen}
        onOpenChange={setAdvancedOpen}
        className='border-t-[0.5px] border-border/70 pt-2'
      >
        <CollapsiblePrimitive.Trigger
          type='button'
          data-testid={`${testIdPrefix}-advanced-trigger`}
          className='flex w-full min-w-0 items-center gap-1 rounded-md px-0.5 py-0.5 text-left text-xs text-muted-foreground hover:bg-muted/40'
        >
          <ChevronRight
            className={cn(
              'size-3.5 shrink-0 transition-transform duration-200',
              advancedOpen && 'rotate-90',
            )}
          />
          <span className='min-w-0 flex-1 truncate'>{t('advanced')}</span>
          {customized ? (
            <span className='shrink-0 text-[11px] text-primary'>
              {t('advancedCustomized')}
            </span>
          ) : null}
        </CollapsiblePrimitive.Trigger>
        <CollapsiblePrimitive.Content className='space-y-3 pt-3'>
          <p className='text-xs text-muted-foreground'>{t('statusSection')}</p>
          <div
            className={cn(
              '-mt-1 grid grid-cols-1 gap-3',
              !stacked && 'sm:grid-cols-3',
            )}
          >
            {STATUS_KEYS.map((status) => {
              const key = `${status}_retention_days` as StatusDaysKey;
              const override = value[key];
              const statusLabel = t(`status.${status}`);
              const label = t('statusDays', {status: statusLabel});
              return (
                <NumberField
                  key={status}
                  label={label}
                  labelAddon={
                    <Checkbox
                      aria-label={t('statusOverride', {status: statusLabel})}
                      checked={override !== null}
                      disabled={disabled}
                      onCheckedChange={(checked) =>
                        onChange({[key]: checked === true ? general : null})
                      }
                      data-testid={`${testIdPrefix}-${key}-override`}
                    />
                  }
                  value={override ?? general}
                  onValueChange={(next) => onChange({[key]: next})}
                  min={0}
                  max={MAX_DAYS}
                  suffix={t('daysSuffix')}
                  description={
                    override === null ? t('followGeneral') : undefined
                  }
                  disabled={disabled || override === null}
                  data-testid={`${testIdPrefix}-${key}`}
                />
              );
            })}
          </div>
          <div
            className={cn(
              'grid grid-cols-1 gap-3',
              !stacked && 'sm:grid-cols-2',
            )}
          >
            <NumberField
              label={t('maxInstances')}
              labelAddon={
                <HelpHint
                  label={t('maxInstances')}
                  content={t('maxInstancesHint')}
                />
              }
              value={value.max_instances_per_task}
              onValueChange={(next) => onChange({max_instances_per_task: next})}
              min={0}
              max={MAX_INSTANCES}
              suffix={t('countSuffix')}
              disabled={disabled}
              data-testid={`${testIdPrefix}-max_instances_per_task`}
            />
            <NumberField
              label={t('minKeep')}
              labelAddon={
                <HelpHint label={t('minKeep')} content={t('minKeepHint')} />
              }
              value={value.min_keep_per_task}
              onValueChange={(next) => onChange({min_keep_per_task: next})}
              min={0}
              max={MAX_INSTANCES}
              suffix={t('countSuffix')}
              disabled={disabled}
              data-testid={`${testIdPrefix}-min_keep_per_task`}
            />
          </div>
          {minKeepValid ? null : (
            <p className='text-xs text-destructive' role='alert'>
              {t('minKeepExceedsMax')}
            </p>
          )}
          <div
            className='rounded-[var(--radius-control)] bg-muted/50 px-3 py-2'
            data-testid={`${testIdPrefix}-summary`}
          >
            <p className='text-xs font-medium text-foreground'>
              {t('summaryTitle')}
            </p>
            <ul className='mt-1 space-y-0.5 text-xs text-muted-foreground tabular-nums'>
              {summary.map((line) => (
                <li key={line}>{line}</li>
              ))}
            </ul>
          </div>
          {advancedExtra}
        </CollapsiblePrimitive.Content>
      </CollapsiblePrimitive.Root>
    </div>
  );
}
