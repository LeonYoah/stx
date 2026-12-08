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

import {useMemo, useState} from 'react';
import {ChevronRight} from 'lucide-react';
import {useTranslations} from 'next-intl';
import type {
  DiagnosticsResourceCode,
  DiagnosticsResourceParams,
} from '@/lib/services/diagnostics';
import {cn} from '@/lib/utils';
import {Checkbox} from '@/components/arc/checkbox/checkbox';
import {NumberField} from '@/components/arc/number-field/number-field';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';

const DEFAULT_RESOURCE_PARAMS = {
  duration_seconds: 2,
  top: 20,
  with_thread_dump: false,
  sort_by: 'cpu_percent',
  interval_ms: 1000,
  count: 5,
  include_system_properties: false,
} satisfies Required<DiagnosticsResourceParams>;

type DiagnosticsResourceAdvancedFieldsProps = {
  selectedResources: DiagnosticsResourceCode[];
  value?: DiagnosticsResourceParams;
  onChange: (value: DiagnosticsResourceParams) => void;
  disabled?: boolean;
  className?: string;
};

export function DiagnosticsResourceAdvancedFields({
  selectedResources,
  value,
  onChange,
  disabled = false,
  className,
}: DiagnosticsResourceAdvancedFieldsProps) {
  const t = useTranslations('diagnosticsCenter.resourceParams');
  const liveT = useTranslations('diagnosticsCenter.live');
  const showThreadCPU = selectedResources.includes('thread_cpu');
  const showGCStat = selectedResources.includes('gc_stat');
  const showVMInfo = selectedResources.includes('vm_info');
  const visible = showThreadCPU || showGCStat || showVMInfo;
  const params = useMemo(
    () => ({...DEFAULT_RESOURCE_PARAMS, ...(value || {})}),
    [value],
  );
  const gcMaxIntervalMS = Math.floor(60000 / Math.max(1, params.count));
  const gcMaxCount = Math.min(
    30,
    Math.floor(60000 / Math.max(500, params.interval_ms)),
  );
  const customized = useMemo(
    () =>
      (showThreadCPU &&
        (params.duration_seconds !== DEFAULT_RESOURCE_PARAMS.duration_seconds ||
          params.top !== DEFAULT_RESOURCE_PARAMS.top ||
          params.with_thread_dump !==
            DEFAULT_RESOURCE_PARAMS.with_thread_dump ||
          params.sort_by !== DEFAULT_RESOURCE_PARAMS.sort_by)) ||
      (showGCStat &&
        (params.interval_ms !== DEFAULT_RESOURCE_PARAMS.interval_ms ||
          params.count !== DEFAULT_RESOURCE_PARAMS.count)) ||
      (showVMInfo &&
        params.include_system_properties !==
          DEFAULT_RESOURCE_PARAMS.include_system_properties),
    [params, showGCStat, showThreadCPU, showVMInfo],
  );
  const [open, setOpen] = useState(customized);

  if (!visible) {
    return null;
  }

  const update = (patch: DiagnosticsResourceParams) => {
    onChange({...params, ...patch});
  };

  return (
    <div className={cn('space-y-3 border-t border-border/70 pt-3', className)}>
      <button
        type='button'
        className='flex w-full items-center gap-2 text-left text-xs font-medium text-foreground'
        aria-expanded={open}
        onClick={() => setOpen((current) => !current)}
        data-testid='diagnostics-resource-advanced-toggle'
      >
        <ChevronRight
          className={cn('size-3.5 transition-transform', open && 'rotate-90')}
          aria-hidden
        />
        <span>{t('title')}</span>
        {customized ? (
          <span className='text-[10px] text-primary'>{t('customized')}</span>
        ) : null}
        <span className='ml-auto text-[10px] font-normal text-muted-foreground'>
          {t('summary')}
        </span>
      </button>

      {open ? (
        <div className='space-y-4'>
          {showThreadCPU ? (
            <section className='space-y-3' aria-label={t('threadCpuSection')}>
              <div className='text-xs font-medium text-foreground'>
                {t('threadCpuSection')}
              </div>
              <div className='grid gap-3 sm:grid-cols-2'>
                <NumberField
                  label={liveT('durationSeconds')}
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
            </section>
          ) : null}

          {showGCStat ? (
            <section className='space-y-3' aria-label={t('gcStatSection')}>
              <div className='text-xs font-medium text-foreground'>
                {t('gcStatSection')}
              </div>
              <div className='grid gap-3 sm:grid-cols-2'>
                <NumberField
                  label={liveT('intervalMS')}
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
            </section>
          ) : null}

          {showVMInfo ? (
            <section className='space-y-3' aria-label={t('vmInfoSection')}>
              <div className='text-xs font-medium text-foreground'>
                {t('vmInfoSection')}
              </div>
              <Checkbox
                label={liveT('includeSystemProperties')}
                description={liveT('includeSystemPropertiesHint')}
                checked={params.include_system_properties}
                onCheckedChange={(checked) =>
                  update({include_system_properties: checked === true})
                }
                disabled={disabled}
              />
            </section>
          ) : null}
        </div>
      ) : null}
    </div>
  );
}
