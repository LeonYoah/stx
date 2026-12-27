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
  type Dispatch,
  type ReactNode,
  type SetStateAction,
} from 'react';
import {ChevronDown, ChevronRight} from 'lucide-react';

import ChipGroup from '@/components/arc/chip-group/chip-group';
import {Input} from '@/components/arc/input/input';
import {Input as CompactInput} from '@/components/ui/input';
import {TruncatedText} from '@/components/common/layout';

import {
  cronToText,
  expressionFromParts,
  getNextRuns,
  parseExpressionToParts,
  type CronTranslator,
} from '@/components/common/sync/task-schedule-cron';
import {formatDateTimeTz, resolveCronTimezone} from '@/lib/timezone';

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
  showAllRuns?: string;
  showFewerRuns?: string;
  segmentsAndTimezone?: string;
}

const COMPACT_PRIMARY_PRESET_COUNT = 4;
const COMPACT_DEFAULT_RUN_COUNT = 3;

function formatDate(date: Date, timeZone?: string) {
  return formatDateTimeTz(date, {timeZone: resolveCronTimezone(timeZone)});
}

function BuilderFields({
  parts,
  setParts,
  labels,
}: {
  parts: Record<string, string>;
  setParts: Dispatch<SetStateAction<Record<string, string>>>;
  labels: CronExpressionEditorLabels;
}) {
  return (
    <div className='grid grid-cols-5 gap-1.5'>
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
                value={parts[key]}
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
  const [showAllRuns, setShowAllRuns] = useState(false);
  const [showSegments, setShowSegments] = useState(false);

  useEffect(() => {
    try {
      setParts(parseExpressionToParts(expression || '0 0 * * *'));
    } catch {
      return;
    }
  }, [expression]);

  const derivedExpression = useMemo(() => expressionFromParts(parts), [parts]);
  const nextRunsState = useMemo(() => {
    try {
      return {
        ok: true,
        nextRuns: getNextRuns(
          expression || derivedExpression,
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
  }, [derivedExpression, expression, labels.invalidCronExpression, timezone]);
  const previewText = nextRunsState.ok
    ? cronToText(expression || derivedExpression, translator)
    : '';

  const selectedPreset = presets.find(
    (preset) => (expression || derivedExpression) === preset.expr,
  );

  const visiblePresets =
    compact && !showAllPresets && presets.length > COMPACT_PRIMARY_PRESET_COUNT
      ? presets.slice(0, COMPACT_PRIMARY_PRESET_COUNT)
      : presets;
  const hasMorePresets =
    compact && presets.length > COMPACT_PRIMARY_PRESET_COUNT;

  const visibleRuns = nextRunsState.ok
    ? compact && !showAllRuns
      ? nextRunsState.nextRuns.slice(0, COMPACT_DEFAULT_RUN_COUNT)
      : nextRunsState.nextRuns
    : [];
  const hasMoreRuns =
    compact &&
    nextRunsState.ok &&
    nextRunsState.nextRuns.length > COMPACT_DEFAULT_RUN_COUNT;

  const applyParts = (
    next:
      | Record<string, string>
      | ((prev: Record<string, string>) => Record<string, string>),
  ) => {
    const resolved = typeof next === 'function' ? next(parts) : next;
    setParts(resolved);
    onExpressionChange(expressionFromParts(resolved));
  };

  if (compact) {
    return (
      <div className='space-y-3' data-testid='cron-editor-compact'>
        <Input
          label={labels.cronExpression}
          value={expression}
          onChange={(e) => {
            const nextExpr = e.target.value;
            try {
              setParts(parseExpressionToParts(nextExpr));
            } catch {
              onExpressionChange(nextExpr);
              return;
            }
            onExpressionChange(nextExpr);
          }}
          className='font-mono'
          placeholder={labels.cronExpressionPlaceholder}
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
          <div className='flex items-center justify-between gap-2'>
            <span className='text-xs font-medium text-foreground'>
              {labels.schedulePreview}
            </span>
            {footer}
          </div>
          {nextRunsState.ok ? (
            <div className='space-y-1.5 text-xs'>
              <div className='leading-relaxed text-muted-foreground'>
                {previewText}
              </div>
              <div className='min-w-0 space-y-0.5'>
                {visibleRuns.map((run, index) => (
                  <div
                    key={`${run.toISOString()}-${index}`}
                    className='overflow-x-auto whitespace-nowrap font-mono text-[11px] tabular-nums text-foreground/90'
                  >
                    {formatDate(run, timezone)}
                  </div>
                ))}
              </div>
              {hasMoreRuns ? (
                <button
                  type='button'
                  data-testid='cron-runs-toggle'
                  onClick={() => setShowAllRuns((prev) => !prev)}
                  className='inline-flex items-center gap-1 text-[11px] font-medium text-muted-foreground transition-colors hover:text-foreground'
                >
                  {showAllRuns
                    ? labels.showFewerRuns
                    : labels.showAllRuns}
                </button>
              ) : null}
            </div>
          ) : (
            <div className='text-xs text-destructive'>
              {nextRunsState.error}
            </div>
          )}
        </div>

        <div className='border-t border-border/50 pt-2'>
          <button
            type='button'
            data-testid='cron-segments-toggle'
            aria-expanded={showSegments}
            onClick={() => setShowSegments((prev) => !prev)}
            className='flex w-full items-center justify-between gap-2 py-0.5 text-left text-xs font-medium text-muted-foreground transition-colors hover:text-foreground'
          >
            <span className='inline-flex items-center gap-1'>
              {showSegments ? (
                <ChevronDown className='size-3.5 shrink-0' />
              ) : (
                <ChevronRight className='size-3.5 shrink-0' />
              )}
              <span>{labels.segmentsAndTimezone ?? labels.cronFiveField}</span>
            </span>
            {timezone ? (
              <span className='truncate font-mono text-[11px] font-normal text-muted-foreground'>
                {timezone}
              </span>
            ) : null}
          </button>
          {showSegments ? (
            <div
              className='mt-2.5 space-y-3'
              data-testid='cron-segments-panel'
            >
              <BuilderFields
                parts={parts}
                setParts={applyParts}
                labels={labels}
              />
              {onTimezoneChange ? (
                <Input
                  label={labels.timezone}
                  value={timezone || ''}
                  onChange={(e) => onTimezoneChange(e.target.value)}
                  placeholder={labels.cronTimezonePlaceholder}
                />
              ) : null}
            </div>
          ) : null}
        </div>
      </div>
    );
  }

  return (
    <div className='space-y-3'>
      {onTimezoneChange ? (
        <Input
          label={labels.timezone}
          value={timezone || ''}
          onChange={(e) => onTimezoneChange(e.target.value)}
          placeholder={labels.cronTimezonePlaceholder}
        />
      ) : null}

      <Input
        label={labels.cronExpression}
        description={labels.cronFiveField}
        value={expression}
        onChange={(e) => {
          const nextExpr = e.target.value;
          try {
            setParts(parseExpressionToParts(nextExpr));
          } catch {
            onExpressionChange(nextExpr);
            return;
          }
          onExpressionChange(nextExpr);
        }}
        className='font-mono'
        placeholder={labels.cronExpressionPlaceholder}
      />
      {helper ? (
        <div className='text-xs text-muted-foreground'>{helper}</div>
      ) : null}

      <BuilderFields parts={parts} setParts={applyParts} labels={labels} />

      {presets.length > 0 ? (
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
          options={presets.map((preset) => ({
            value: preset.key,
            label: renderPresetLabel(preset.key),
          }))}
        />
      ) : null}

      <div className='space-y-2'>
        <div className='flex items-center justify-between gap-2'>
          <span className='text-xs font-medium text-foreground'>
            {labels.schedulePreview}
          </span>
          {footer}
        </div>
        {nextRunsState.ok ? (
          <div className='space-y-2 text-xs'>
            <div>
              <div className='font-mono text-xs text-foreground'>
                {expression || derivedExpression}
              </div>
              <div className='mt-1 leading-relaxed text-muted-foreground'>
                {previewText}
              </div>
            </div>
            <div className='min-w-0 space-y-1'>
              <div className='text-[11px] font-medium text-muted-foreground'>
                {labels.nextRuns}
              </div>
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
