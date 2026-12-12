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

import {useMemo} from 'react';
import {useTranslations} from 'next-intl';
import type {
  DiagnosticsResourceCode,
  DiagnosticsResourceParams,
} from '@/lib/services/diagnostics';
import {Checkbox} from '@/components/arc/checkbox/checkbox';
import {NumberField} from '@/components/arc/number-field/number-field';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {HelpPopover} from '@/components/common/layout';

const DEFAULT_RESOURCE_PARAMS = {
  duration_seconds: 2,
  top: 20,
  with_thread_dump: false,
  sort_by: 'cpu_percent',
  interval_ms: 1000,
  count: 5,
  include_system_properties: false,
} satisfies Required<DiagnosticsResourceParams>;

export const RESOURCES_WITH_INLINE_PARAMS = new Set<DiagnosticsResourceCode>([
  'thread_cpu',
  'gc_stat',
  'vm_info',
]);

type DiagnosticResourceInlineFieldsProps = {
  code: DiagnosticsResourceCode;
  value?: DiagnosticsResourceParams;
  onChange: (value: DiagnosticsResourceParams) => void;
  disabled?: boolean;
};

export function DiagnosticResourceInlineFields({
  code,
  value,
  onChange,
  disabled = false,
}: DiagnosticResourceInlineFieldsProps) {
  const t = useTranslations('diagnosticsCenter.resourceParams');
  const liveT = useTranslations('diagnosticsCenter.live');
  const params = useMemo(
    () => ({...DEFAULT_RESOURCE_PARAMS, ...(value || {})}),
    [value],
  );
  const gcMaxIntervalMS = Math.floor(60000 / Math.max(1, params.count));
  const gcMaxCount = Math.min(
    30,
    Math.floor(60000 / Math.max(500, params.interval_ms)),
  );

  const update = (patch: DiagnosticsResourceParams) => {
    onChange({...params, ...patch});
  };

  if (code === 'thread_cpu') {
    return (
      <div
        className='space-y-3'
        data-testid='diagnostics-resource-inline-thread_cpu'
      >
        <div className='grid gap-3 sm:grid-cols-2'>
          <NumberField
            label={liveT('durationSeconds')}
            labelAddon={
              <HelpPopover
                label={liveT('durationSeconds')}
                content={t('durationLimitHint')}
              />
            }
            value={params.duration_seconds}
            onValueChange={(next) => update({duration_seconds: next})}
            min={0.1}
            max={10}
            step={0.1}
            disabled={disabled}
          />
          <NumberField
            label={liveT('top')}
            value={params.top}
            onValueChange={(next) => update({top: next})}
            min={1}
            max={100}
            step={1}
            disabled={disabled}
          />
        </div>
        <div className='space-y-1.5'>
          <div className='text-xs text-muted-foreground'>
            {t('sortByLabel')}
          </div>
          <SegmentedControl
            value={params.sort_by}
            onValueChange={(sortBy) =>
              update({sort_by: sortBy as 'cpu_percent' | 'cpu_time'})
            }
            options={[
              {value: 'cpu_percent', label: t('sortByCpuPercent')},
              {value: 'cpu_time', label: t('sortByCpuTime')},
            ]}
            disabled={disabled}
          />
        </div>
        <Checkbox
          label={liveT('withThreadDump')}
          description={liveT('withThreadDumpHint')}
          checked={params.with_thread_dump}
          onCheckedChange={(checked) =>
            update({with_thread_dump: checked === true})
          }
          disabled={disabled}
        />
      </div>
    );
  }

  if (code === 'gc_stat') {
    return (
      <div
        className='grid gap-3 sm:grid-cols-2'
        data-testid='diagnostics-resource-inline-gc_stat'
      >
        <NumberField
          label={liveT('intervalMS')}
          labelAddon={
            <HelpPopover
              label={liveT('intervalMS')}
              content={t('intervalLimitHint')}
            />
          }
          value={params.interval_ms}
          onValueChange={(next) =>
            update({
              interval_ms: next,
              count: Math.min(
                params.count,
                Math.floor(60000 / Math.max(500, next)),
              ),
            })
          }
          min={500}
          max={gcMaxIntervalMS}
          step={100}
          disabled={disabled}
        />
        <NumberField
          label={liveT('count')}
          labelAddon={
            <HelpPopover
              label={liveT('count')}
              content={t('countLimitHint')}
            />
          }
          value={params.count}
          onValueChange={(next) =>
            update({
              count: next,
              interval_ms: Math.min(
                params.interval_ms,
                Math.floor(60000 / Math.max(1, next)),
              ),
            })
          }
          min={1}
          max={gcMaxCount}
          step={1}
          disabled={disabled}
        />
      </div>
    );
  }

  if (code === 'vm_info') {
    return (
      <div data-testid='diagnostics-resource-inline-vm_info'>
        <Checkbox
          label={liveT('includeSystemProperties')}
          description={liveT('includeSystemPropertiesHint')}
          checked={params.include_system_properties}
          onCheckedChange={(checked) =>
            update({include_system_properties: checked === true})
          }
          disabled={disabled}
        />
      </div>
    );
  }

  return null;
}
