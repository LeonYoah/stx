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

import {fireEvent, render, screen} from '@testing-library/react';
import {describe, expect, it, vi} from 'vitest';
import zh from '@/lib/i18n/locales/zh.json';
import {
  CronExpressionEditor,
  type CronPresetOption,
} from '../CronExpressionEditor';

if (typeof globalThis.ResizeObserver === 'undefined') {
  globalThis.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  } as unknown as typeof ResizeObserver;
}

const ws = zh.workbenchStudio as unknown as Record<string, string>;

const PRESETS: CronPresetOption[] = [
  {key: 'cronPresetEveryFifteenMinutes', expr: '*/15 * * * *'},
  {key: 'cronPresetEveryHour', expr: '0 * * * *'},
  {key: 'cronPresetEveryDayMidnight', expr: '0 0 * * *'},
  {key: 'cronPresetWeekdaysNine', expr: '0 9 * * MON-FRI'},
  {key: 'cronPresetEveryThirtyMinutes', expr: '*/30 * * * *'},
  {key: 'cronPresetMonthlyFirstNine', expr: '0 9 1 * *'},
];

const LABELS = {
  cronExpression: ws.cronExpression,
  cronPresets: ws.cronPresets,
  timezone: ws.timezone,
  cronFiveField: ws.cronFiveField,
  cronTimezonePlaceholder: ws.cronTimezonePlaceholder,
  cronExpressionPlaceholder: ws.cronExpressionPlaceholder,
  cronMinute: ws.cronMinute,
  cronHour: ws.cronHour,
  cronDayOfMonth: ws.cronDayOfMonth,
  cronMonth: ws.cronMonth,
  cronDayOfWeek: ws.cronDayOfWeek,
  schedulePreview: ws.schedulePreview,
  nextRuns: ws.nextRuns,
  invalidCronExpression: ws.invalidCronExpression,
  morePresets: ws.cronMorePresets,
  lessPresets: ws.cronLessPresets,
  timezoneSearchPlaceholder: ws.cronTimezoneSearchPlaceholder,
  timezoneEmpty: ws.cronTimezoneEmpty,
};

const translator = (key: string, values?: Record<string, string | number>) => {
  let text = ws[key] ?? key;
  if (values) {
    for (const [k, v] of Object.entries(values)) {
      text = text.replace(`{${k}}`, String(v));
    }
  }
  return text;
};

describe('CronExpressionEditor', () => {
  it('uses 5-field segments directly, supports smart paste of full 5-field cron, and shows all 5 runs without collapsing', () => {
    const onExpressionChange = vi.fn();
    render(
      <CronExpressionEditor
        compact
        expression='0 0 * * *'
        onExpressionChange={onExpressionChange}
        timezone='Asia/Shanghai'
        onTimezoneChange={vi.fn()}
        translator={translator}
        labels={LABELS}
        presets={PRESETS}
        renderPresetLabel={(key) => ws[key]}
      />,
    );

    expect(screen.getByTestId('cron-five-fields')).toBeInTheDocument();
    expect(screen.getByTestId('cron-timezone-select')).toBeInTheDocument();
    expect(screen.queryByPlaceholderText(ws.cronExpressionPlaceholder)).toBeNull();
    expect(screen.queryByTestId('cron-runs-toggle')).toBeNull();
    expect(screen.queryByTestId('cron-segments-toggle')).toBeNull();

    const runsContainer = screen.getByTestId('cron-next-runs');
    expect(runsContainer.children.length).toBe(5);
    expect(screen.getByTestId('cron-combined-expression')).toHaveTextContent(
      '0 0 * * *',
    );

    const minuteInput = screen.getByTestId('cron-field-minute');
    fireEvent.paste(minuteInput, {
      clipboardData: {
        getData: () => '0 9 * * MON-FRI',
      },
    });
    expect(onExpressionChange).toHaveBeenCalledWith('0 9 * * MON-FRI');
    expect((screen.getByTestId('cron-field-hour') as HTMLInputElement).value).toBe('9');
    expect((screen.getByTestId('cron-field-dayOfWeek') as HTMLInputElement).value).toBe('MON-FRI');
  });

  it('filters standard IANA timezones via searchable combobox and keeps more presets collapsible', () => {
    const onTimezoneChange = vi.fn();
    render(
      <CronExpressionEditor
        compact
        expression='0 0 * * *'
        onExpressionChange={vi.fn()}
        timezone='Asia/Shanghai'
        onTimezoneChange={onTimezoneChange}
        translator={translator}
        labels={LABELS}
        presets={PRESETS}
        renderPresetLabel={(key) => ws[key]}
      />,
    );

    expect(screen.queryByText(ws.cronPresetMonthlyFirstNine)).toBeNull();
    fireEvent.click(screen.getByTestId('cron-more-presets-toggle'));
    expect(screen.getByText(ws.cronPresetMonthlyFirstNine)).toBeInTheDocument();

    const tzInput = screen.getByTestId('cron-timezone-select');
    fireEvent.focus(tzInput);
    fireEvent.change(tzInput, {target: {value: 'Tokyo'}});
    fireEvent.click(screen.getByRole('option', {name: 'Asia/Tokyo'}));
    expect(onTimezoneChange).toHaveBeenCalledWith('Asia/Tokyo');
  });
});
