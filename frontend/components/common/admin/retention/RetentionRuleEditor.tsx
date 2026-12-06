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

import {useTranslations} from 'next-intl';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {NumberField} from '@/components/arc/number-field/number-field';
import type {RetentionMode} from '@/lib/services/admin/retention.service';

export const RETENTION_MAX_DAYS = 3650;

export interface RetentionRule {
  mode: RetentionMode;
  days: number;
}

export function isRetentionRuleValid(
  rule: RetentionRule,
  minDays = 1,
): boolean {
  return (
    rule.mode !== 'custom' ||
    (rule.days >= minDays && rule.days <= RETENTION_MAX_DAYS)
  );
}

export function effectiveRetentionDays(
  rule: RetentionRule,
  defaultDays: number,
): number {
  if (rule.mode === 'custom') {
    return rule.days;
  }
  if (rule.mode === 'never') {
    return 0;
  }
  return defaultDays;
}

export function RetentionRuleEditor({
  rule,
  onChange,
  label,
  disabled,
  minDays = 1,
}: {
  rule: RetentionRule;
  onChange: (rule: RetentionRule) => void;
  label: string;
  disabled?: boolean;
  minDays?: number;
}) {
  const t = useTranslations('admin.retention');
  return (
    <div className='flex flex-wrap items-end gap-3'>
      <SegmentedControl
        label={label}
        value={rule.mode}
        disabled={disabled}
        onValueChange={(value) =>
          onChange({
            mode: value as RetentionMode,
            days: value === 'custom' && rule.days < minDays ? 90 : rule.days,
          })
        }
        options={[
          {value: 'inherit', label: t('modeInherit')},
          {value: 'custom', label: t('modeCustom')},
          {value: 'never', label: t('modeNever')},
        ]}
      />
      {rule.mode === 'custom' ? (
        <div className='w-36'>
          <NumberField
            label={t('days')}
            value={rule.days}
            onValueChange={(days) => onChange({mode: 'custom', days})}
            min={minDays}
            max={RETENTION_MAX_DAYS}
            suffix={t('daysSuffix')}
            disabled={disabled}
          />
        </div>
      ) : null}
    </div>
  );
}
