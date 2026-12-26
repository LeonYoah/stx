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
import {useTranslations} from 'next-intl';
import {Select} from '@/components/arc/select/select';
import {DisabledReasonTooltip} from '@/components/common/DisabledReasonTooltip';
import {SoftChip} from '@/components/common/layout';
import {cn} from '@/lib/utils';
import {isProduction} from '../sync/environment';

export const variableEnvironments = ['dev', 'test', 'prod'] as const;
export type NormalizedEnvironment = '' | (typeof variableEnvironments)[number];
export type EnvironmentFilterValue = 'all' | 'prod' | 'test' | 'dev' | 'unset';

export function environmentFilterToParam(
  value?: EnvironmentFilterValue | '',
): 'prod' | 'test' | 'dev' | 'unset' | undefined {
  if (!value || value === 'all') {
    return undefined;
  }
  return value;
}

export function normalizeEnvironment(
  environment?: string | null,
): NormalizedEnvironment {
  const trimmed = environment?.trim().toLowerCase() ?? '';
  if (!trimmed) {
    return '';
  }
  if (isProduction({environment: trimmed})) {
    return 'prod';
  }
  if (['dev', 'development', '开发', '开发环境'].includes(trimmed)) {
    return 'dev';
  }
  if (['test', 'testing', '测试', '测试环境'].includes(trimmed)) {
    return 'test';
  }
  return '';
}

export function environmentLabelKey(environment?: string) {
  const normalized = normalizeEnvironment(environment);
  if (normalized === 'prod') {
    return 'production';
  }
  if (normalized === 'dev') {
    return 'developmentEnv';
  }
  if (normalized === 'test') {
    return 'testEnv';
  }
  return 'unsetEnv';
}

export interface EnvironmentPickerProps {
  host?: boolean;
  label?: string;
  value?: string;
  onChange: (value: string) => void;
  disabled?: boolean;
  disabledReason?: string;
  allowProduction?: boolean;
  description?: string;
  className?: string;
  'data-testid'?: string;
}

export function EnvironmentPicker({
  value,
  onChange,
  host = false,
  label,
  disabled = false,
  disabledReason,
  allowProduction = true,
  description,
  className,
  'data-testid': dataTestId,
}: EnvironmentPickerProps) {
  const t = useTranslations('workbenchStudio');
  const normalized = normalizeEnvironment(value);
  const effectiveDescription =
    description ?? (!allowProduction && !disabled ? t('onlyAdminCanSetProd') : undefined);
  const effectiveReason = disabled
    ? (disabledReason ?? t('onlyAdminCanManageEnv'))
    : undefined;

  const picker = (
    <Select
      label={label ?? (host ? t('hostEnvironment') : t('clusterEnvironment'))}
      description={effectiveDescription}
      disabled={disabled}
      className={className}
      data-testid={dataTestId}
      options={['', ...variableEnvironments].map((env) => ({
        value: env || 'none',
        label: t(environmentLabelKey(env)),
        disabled: !allowProduction && env === 'prod',
      }))}
      value={normalized || 'none'}
      onValueChange={(v) => onChange(v === 'none' ? '' : v)}
    />
  );

  if (disabled && effectiveReason) {
    return (
      <DisabledReasonTooltip reason={effectiveReason}>
        <div className='block' tabIndex={0}>
          {picker}
        </div>
      </DisabledReasonTooltip>
    );
  }

  return picker;
}

export interface EnvironmentFilterSelectProps {
  value: EnvironmentFilterValue;
  onValueChange: (value: EnvironmentFilterValue) => void;
  className?: string;
  ariaLabel?: string;
  dataTestId?: string;
  includeUnset?: boolean;
  disabled?: boolean;
}

export function EnvironmentFilterSelect({
  value,
  onValueChange,
  className,
  ariaLabel,
  dataTestId,
  includeUnset = true,
  disabled = false,
}: EnvironmentFilterSelectProps) {
  const t = useTranslations('workbenchStudio');
  const envs: EnvironmentFilterValue[] = includeUnset
    ? ['all', 'prod', 'test', 'dev', 'unset']
    : ['all', 'prod', 'test', 'dev'];
  const optionLabel = (env: EnvironmentFilterValue) => {
    if (env === 'all') {
      return t('allEnvs');
    }
    if (env === 'prod') {
      return t('production');
    }
    if (env === 'test') {
      return t('testEnv');
    }
    if (env === 'dev') {
      return t('developmentEnv');
    }
    return t('unsetEnv');
  };
  return (
    <Select
      aria-label={ariaLabel ?? t('variableEnv')}
      disabled={disabled}
      data-testid={dataTestId}
      className={cn('w-[180px] min-w-[172px] shrink-0', className)}
      options={envs.map((env) => ({
        value: env,
        label: optionLabel(env),
      }))}
      value={value || 'all'}
      onValueChange={(next) => onValueChange(next as EnvironmentFilterValue)}
    />
  );
}

export function EnvironmentBadge({
  environment,
  className,
}: {
  environment?: string;
  className?: string;
}) {
  const t = useTranslations('workbenchStudio');
  const normalized = normalizeEnvironment(environment);
  const trimmed = environment?.trim() ?? '';
  const isCustom = !normalized && Boolean(trimmed);
  const label =
    normalized || !trimmed ? t(environmentLabelKey(normalized)) : trimmed;
  return (
    <SoftChip
      tone={
        normalized === 'prod'
          ? 'rose'
          : normalized || trimmed
            ? 'blue'
            : 'muted'
      }
      truncate={isCustom}
      className={cn(
        'whitespace-nowrap',
        isCustom && 'max-w-[104px]',
        className,
      )}
    >
      {label}
    </SoftChip>
  );
}
