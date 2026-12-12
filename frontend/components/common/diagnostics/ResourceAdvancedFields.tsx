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

export const DEFAULT_RESOURCE_PARAMS = {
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

export function pruneResourceParams(
  selectedResources: DiagnosticsResourceCode[],
  params?: DiagnosticsResourceParams,
): DiagnosticsResourceParams | undefined {
  if (!params) {
    return undefined;
  }
  const selected = new Set(selectedResources);
  const next: DiagnosticsResourceParams = {};
  if (selected.has('thread_cpu')) {
    if (params.duration_seconds !== undefined) {
      next.duration_seconds = params.duration_seconds;
    }
    if (params.top !== undefined) {
      next.top = params.top;
    }
    if (params.with_thread_dump !== undefined) {
      next.with_thread_dump = params.with_thread_dump;
    }
    if (params.sort_by !== undefined) {
      next.sort_by = params.sort_by;
    }
  }
  if (selected.has('gc_stat')) {
    if (params.interval_ms !== undefined) {
      next.interval_ms = params.interval_ms;
    }
    if (params.count !== undefined) {
      next.count = params.count;
    }
  }
  if (selected.has('vm_info')) {
    if (params.include_system_properties !== undefined) {
      next.include_system_properties = params.include_system_properties;
    }
  }
  return Object.keys(next).length > 0 ? next : undefined;
}

export function hasCustomResourceParams(
  code: DiagnosticsResourceCode,
  params?: DiagnosticsResourceParams,
): boolean {
  if (!params) {
    return false;
  }
  if (code === 'thread_cpu') {
    return (
      (params.duration_seconds !== undefined &&
        params.duration_seconds !== DEFAULT_RESOURCE_PARAMS.duration_seconds) ||
      (params.top !== undefined &&
        params.top !== DEFAULT_RESOURCE_PARAMS.top) ||
      Boolean(params.with_thread_dump) ||
      (params.sort_by !== undefined &&
        params.sort_by !== DEFAULT_RESOURCE_PARAMS.sort_by)
    );
  }
  if (code === 'gc_stat') {
    return (
      (params.interval_ms !== undefined &&
        params.interval_ms !== DEFAULT_RESOURCE_PARAMS.interval_ms) ||
      (params.count !== undefined &&
        params.count !== DEFAULT_RESOURCE_PARAMS.count)
    );
  }
  if (code === 'vm_info') {
    return Boolean(params.include_system_properties);
  }
  return false;
}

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
        <SegmentedControl
          label={t('sortByLabel')}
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
          onValueChange={(next) => {
            const safeInterval = Math.max(500, Math.min(60000, next));
            update({
              interval_ms: safeInterval,
              count: Math.max(
                1,
                Math.min(30, params.count, Math.floor(60000 / safeInterval)),
              ),
            });
          }}
          min={500}
          max={60000}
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
          onValueChange={(next) => {
            const safeCount = Math.max(1, Math.min(30, next));
            update({
              count: safeCount,
              interval_ms: Math.max(
                500,
                Math.min(params.interval_ms, Math.floor(60000 / safeCount)),
              ),
            });
          }}
          min={1}
          max={30}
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
