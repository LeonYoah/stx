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
  useEffect,
  useMemo,
  useState,
  type ClipboardEvent,
  type Dispatch,
  type ReactNode,
  type SetStateAction,
} from 'react';
import {ChevronDown, ChevronRight} from 'lucide-react';

import ChipGroup from '@/components/arc/chip-group/chip-group';
import {
  Combobox,
  type ComboboxOption,
} from '@/components/arc/combobox/combobox';
import {Input as CompactInput} from '@/components/ui/input';
import {TruncatedText} from '@/components/common/layout';

import {
  cronToText,
  expressionFromParts,
  getNextRuns,
  parseExpressionToParts,
  splitCron,
  type CronTranslator,
} from '@/components/common/sync/task-schedule-cron';
import {
  formatDateTimeTz,
  listTimezones,
  resolveCronTimezone,
} from '@/lib/timezone';

export interface CronPresetOption {
  key: string;
  expr: string;
}

export interface CronExpressionEditorLabels {
  cronExpression: string;
  timezone: string;
  cronFiveField: string;
  cronTimezonePlaceholder: string;
  cronExpressionPlaceholder: string;
  cronMinute: string;
  cronHour: string;
  cronDayOfMonth: string;
  cronMonth: string;
  cronDayOfWeek: string;
  schedulePreview: string;
  nextRuns: string;
  invalidCronExpression: string;
  cronPresets?: string;
  morePresets?: string;
  lessPresets?: string;
  timezoneSearchPlaceholder?: string;
  timezoneEmpty?: string;
}

const COMPACT_PRIMARY_PRESET_COUNT = 4;

const PINNED_IANA_TIMEZONES = [
  'Asia/Shanghai',
  'UTC',
  'Asia/Hong_Kong',
  'Asia/Singapore',
  'Asia/Tokyo',
  'Asia/Seoul',
  'America/New_York',
  'America/Los_Angeles',
  'Europe/London',
  'Europe/Berlin',
  'Australia/Sydney',
];

function buildTimezoneOptions(current?: string): ComboboxOption[] {
  const seen = new Set<string>();
  const ordered: string[] = [];
  for (const tz of PINNED_IANA_TIMEZONES) {
    if (!seen.has(tz)) {
      seen.add(tz);
      ordered.push(tz);
    }
  }
  for (const tz of listTimezones()) {
    if (!seen.has(tz)) {
      seen.add(tz);
      ordered.push(tz);
    }
  }
  const trimmedCurrent = current?.trim();
  if (trimmedCurrent && !seen.has(trimmedCurrent)) {
    ordered.unshift(trimmedCurrent);
  }
  return ordered.map((tz) => ({
    value: tz,
    label: tz,
    keywords: [tz.replace(/\//g, ' '), tz.replace(/_/g, ' ')],
  }));
}

function formatDate(date: Date, timeZone?: string) {
  return formatDateTimeTz(date, {timeZone: resolveCronTimezone(timeZone)});
}

function BuilderFields({
  parts,
  setParts,
  labels,
  onSmartPaste,
}: {
  parts: Record<string, string>;
  setParts: Dispatch<SetStateAction<Record<string, string>>>;
  labels: CronExpressionEditorLabels;
  onSmartPaste: (fields: string[]) => void;
}) {
  const handlePaste = (event: ClipboardEvent<HTMLInputElement>) => {
    const pasted = event.clipboardData?.getData('text') ?? '';
    const fields = splitCron(pasted);
    if (fields.length === 5) {
      event.preventDefault();
      onSmartPaste(fields);
    }
  };

  return (
    <div className='space-y-1.5'>
      <div className='flex items-center justify-between gap-2'>
        <span className='text-xs font-medium text-foreground'>
          {labels.cronExpression}
        </span>
        <span className='text-[11px] text-muted-foreground'>
          {labels.cronFiveField}
        </span>
      </div>
      <div className='grid grid-cols-5 gap-1.5' data-testid='cron-five-fields'>
        {(['minute', 'hour', 'dayOfMonth', 'month', 'dayOfWeek'] as const).map(
          (key) => {
            const fullLabel = labels[
              `cron${key.charAt(0).toUpperCase()}${key.slice(1)}` as keyof CronExpressionEditorLabels
            ] as string;
            return (
              <div key={key} className='min-w-0 space-y-1 text-center'>
                <TruncatedText
                  text={fullLabel}
                  className='whitespace-nowrap text-[10px] font-medium text-muted-foreground'
                />
                <CompactInput
                  aria-label={fullLabel}
                  data-testid={`cron-field-${key}`}
                  value={parts[key]}
                  onPaste={handlePaste}
                  onChange={(e) =>
                    setParts((prev) => ({...prev, [key]: e.target.value}))
                  }
                  className='h-9 rounded-[var(--radius-control)] px-1 text-center font-mono text-xs'
                />
              </div>
            );
          },
        )}
      </div>
    </div>
  );
}

export function CronExpressionEditor({
  expression,
  onExpressionChange,
  timezone,
  onTimezoneChange,
  translator,
  labels,
  presets,
  renderPresetLabel,
  footer,
  helper,
  compact = false,
}: {
  expression: string;
  onExpressionChange: (value: string) => void;
  timezone?: string;
  onTimezoneChange?: (value: string) => void;
  translator: CronTranslator;
  labels: CronExpressionEditorLabels;
  presets: CronPresetOption[];
  renderPresetLabel: (key: string) => string;
  footer?: ReactNode;
  helper?: ReactNode;
  compact?: boolean;
}) {
  const [parts, setParts] = useState<Record<string, string>>(() => {
    try {
      return parseExpressionToParts(expression || '0 0 * * *');
    } catch {
      return {
        minute: '0',
        hour: '0',
        dayOfMonth: '*',
        month: '*',
        dayOfWeek: '*',
      };
    }
  });
  const [showAllPresets, setShowAllPresets] = useState(false);

  useEffect(() => {
    try {
      setParts(parseExpressionToParts(expression || '0 0 * * *'));
    } catch {
      return;
    }
  }, [expression]);

  const timezoneOptions = useMemo(
    () => buildTimezoneOptions(timezone),
    [timezone],
  );

  const derivedExpression = useMemo(() => expressionFromParts(parts), [parts]);
  const effectiveExpression = expression?.trim()
    ? expression.trim()
    : derivedExpression;

  const nextRunsState = useMemo(() => {
    try {
      return {
        ok: true,
        nextRuns: getNextRuns(
          effectiveExpression,
          5,
          new Date(),
          resolveCronTimezone(timezone),
        ),
      } as const;
    } catch (error) {
      return {
        ok: false,
        error:
          error instanceof Error ? error.message : labels.invalidCronExpression,
      } as const;
    }
  }, [effectiveExpression, labels.invalidCronExpression, timezone]);

  const previewText = nextRunsState.ok
    ? cronToText(effectiveExpression, translator)
    : '';

  const selectedPreset = presets.find(
    (preset) => effectiveExpression === preset.expr,
  );

  const visiblePresets =
    compact && !showAllPresets && presets.length > COMPACT_PRIMARY_PRESET_COUNT
      ? presets.slice(0, COMPACT_PRIMARY_PRESET_COUNT)
      : presets;
  const hasMorePresets =
    compact && presets.length > COMPACT_PRIMARY_PRESET_COUNT;

  const applyParts = (
    next:
      | Record<string, string>
      | ((prev: Record<string, string>) => Record<string, string>),
  ) => {
    const resolved = typeof next === 'function' ? next(parts) : next;
    setParts(resolved);
    onExpressionChange(expressionFromParts(resolved));
  };

  const applySmartPaste = (fields: string[]) => {
    const nextParts = {
      minute: fields[0],
      hour: fields[1],
      dayOfMonth: fields[2],
      month: fields[3],
      dayOfWeek: fields[4],
    };
    setParts(nextParts);
    onExpressionChange(fields.join(' '));
  };

  return (
    <div
      className='space-y-3'
      data-testid={compact ? 'cron-editor-compact' : 'cron-editor'}
    >
      {onTimezoneChange ? (
        <Combobox
          label={labels.timezone}
          data-testid='cron-timezone-select'
          options={timezoneOptions}
          value={timezone || 'Asia/Shanghai'}
          onValueChange={(next) => {
            if (next) {
              onTimezoneChange(next);
            }
          }}
          placeholder={
            labels.timezoneSearchPlaceholder ?? labels.cronTimezonePlaceholder
          }
          emptyMessage={labels.timezoneEmpty}
        />
      ) : null}

      <BuilderFields
        parts={parts}
        setParts={applyParts}
        labels={labels}
        onSmartPaste={applySmartPaste}
      />

      {helper ? (
        <div className='text-xs text-muted-foreground'>{helper}</div>
      ) : null}

      {presets.length > 0 ? (
        <div className='space-y-1.5'>
          <ChipGroup
            multiple={false}
            label={labels.cronPresets ?? labels.cronExpression}
            value={selectedPreset ? [selectedPreset.key] : []}
            onValueChange={(next) => {
              const preset = presets.find((item) => item.key === next[0]);
              if (!preset) {
                return;
              }
              setParts(parseExpressionToParts(preset.expr));
              onExpressionChange(preset.expr);
            }}
            options={visiblePresets.map((preset) => ({
              value: preset.key,
              label: renderPresetLabel(preset.key),
            }))}
          />
          {hasMorePresets ? (
            <button
              type='button'
              data-testid='cron-more-presets-toggle'
              onClick={() => setShowAllPresets((prev) => !prev)}
              className='inline-flex items-center gap-1 text-[11px] font-medium text-muted-foreground transition-colors hover:text-foreground'
            >
              {showAllPresets ? (
                <ChevronDown className='size-3' />
              ) : (
                <ChevronRight className='size-3' />
              )}
              <span>
                {showAllPresets
                  ? (labels.lessPresets ?? labels.morePresets)
                  : labels.morePresets}
              </span>
            </button>
          ) : null}
        </div>
      ) : null}

      <div className='space-y-1.5' data-testid='cron-compact-preview'>
        <div className='flex flex-wrap items-center justify-between gap-2'>
          <div className='flex min-w-0 items-center gap-2'>
            <span className='text-xs font-medium text-foreground'>
              {labels.schedulePreview}
            </span>
            <code
              data-testid='cron-combined-expression'
              className='whitespace-nowrap rounded bg-muted/60 px-1.5 py-0.5 font-mono text-[11px] tabular-nums text-foreground/90'
            >
              {effectiveExpression}
            </code>
          </div>
          {footer}
        </div>
        {nextRunsState.ok ? (
          <div className='space-y-1.5 text-xs'>
            <div className='leading-relaxed text-muted-foreground'>
              {previewText}
            </div>
            <div className='min-w-0 space-y-0.5' data-testid='cron-next-runs'>
              {nextRunsState.nextRuns.map((run, index) => (
                <div
                  key={`${run.toISOString()}-${index}`}
                  className='overflow-x-auto whitespace-nowrap font-mono text-[11px] tabular-nums text-foreground/90'
                >
                  {formatDate(run, timezone)}
                </div>
              ))}
            </div>
          </div>
        ) : (
          <div className='text-xs text-destructive'>{nextRunsState.error}</div>
        )}
      </div>
    </div>
  );
}
