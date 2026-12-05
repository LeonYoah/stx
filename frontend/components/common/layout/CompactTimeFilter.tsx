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
import {AnimatedXIcon as X} from '@/components/icons/animated';
import type {DateRange} from '@/components/arc/date-range-picker/date-range-picker';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {Button} from '@/components/arc/button/button';
import {cn} from '@/lib/utils';
import {formatDateTimeLocalInput} from '@/lib/timezone';
import {dateTimeRangeToWallTimes, wallTimesToDateTimeRange} from '@/lib/date-range';
import {ArcDateRangePicker} from './ArcDateRangePicker';

export interface TimePresetOption {
  label: string;
  minutes: number;
}

export interface CompactTimeFilterProps {

  startTime: string;

  endTime: string;

  onStartTimeChange: (val: string) => void;

  onEndTimeChange: (val: string) => void;

  onClear: () => void;

  activePreset?: number | null;

  onApplyPreset?: (minutes: number) => void;

  presets?: TimePresetOption[];

  className?: string;
}

export function formatToDateTimeLocal(date: Date): string {
  return formatDateTimeLocalInput(date);
}

export function CompactTimeFilter({
  startTime,
  endTime,
  onStartTimeChange,
  onEndTimeChange,
  onClear,
  activePreset,
  onApplyPreset,
  presets,
  className,
}: CompactTimeFilterProps) {
  const t = useTranslations('monitoringCenter');
  const tRange = useTranslations('common.dateRange');

  const defaultPresets: TimePresetOption[] = presets || [
    {label: t('alerts.timePresets.last1h'), minutes: 60},
    {label: t('alerts.timePresets.last6h'), minutes: 360},
    {label: t('alerts.timePresets.last24h'), minutes: 1440},
    {label: t('alerts.timePresets.last7d'), minutes: 10080},
  ];

  const hasActiveTime = Boolean(startTime || endTime);

  const rangeValue = useMemo(
    () => wallTimesToDateTimeRange(startTime, endTime),
    [startTime, endTime],
  );

  const handleRangeChange = (range: DateRange) => {
    const next = dateTimeRangeToWallTimes(range);
    onStartTimeChange(next.startTime);
    onEndTimeChange(next.endTime);
  };

  return (
    <div
      className={cn(
        'flex flex-wrap items-center gap-2 pt-1 border-t border-dashed border-border/50',
        className,
      )}
    >
      <SegmentedControl
        label={t('alerts.timeRange')}
        value={activePreset != null ? String(activePreset) : ''}
        onValueChange={(value) => onApplyPreset?.(Number(value))}
        options={defaultPresets.map((preset) => ({
          value: String(preset.minutes),
          label: preset.label,
        }))}
      />
      <ArcDateRangePicker
        value={rangeValue}
        onChange={handleRangeChange}
        label={tRange('label')}
        placeholder={tRange('placeholder')}
        withTime
      />
      {hasActiveTime ? (
        <Button
          type='button'
          variant='ghost'
          size='sm'
          onClick={onClear}
          aria-label={t('alerts.clearTimeFilter')}
        >
          <X className='size-3.5' strokeWidth={1.75} aria-hidden='true' />
          {t('alerts.clearTimeFilter')}
        </Button>
      ) : null}
    </div>
  );
}
