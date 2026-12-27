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

import {fireEvent, render, screen, waitFor} from '@testing-library/react';
import {NextIntlClientProvider} from 'next-intl';
import {describe, expect, it} from 'vitest';
import zh from '@/lib/i18n/locales/zh.json';
import type {DolphinWorkflowDetail} from '@/lib/services/sync/types';
import {DolphinScheduleNotice} from '../DolphinScheduleNotice';

if (typeof globalThis.ResizeObserver === 'undefined') {
  globalThis.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  } as unknown as typeof ResizeObserver;
}

function workflow(
  overrides: Partial<DolphinWorkflowDetail> = {},
): DolphinWorkflowDetail {
  return {
    code: 9,
    name: 'wf',
    version: 3,
    release_state: 'ONLINE',
    tasks: [],
    relations: [],
    schedules: [],
    ...overrides,
  };
}

function renderNotice(ui: React.ReactElement) {
  return render(
    <NextIntlClientProvider locale='zh' messages={zh}>
      {ui}
    </NextIntlClientProvider>,
  );
}

describe('DolphinScheduleNotice', () => {
  it('renders compact online status pill with HelpPopover, inline schedules, and builtin cron notice', async () => {
    renderNotice(
      <DolphinScheduleNotice
        workflow={workflow({
          schedules: [
            {
              id: 11,
              crontab: '0 0 2 * * ? *',
              timezone: 'Asia/Shanghai',
              release_state: 'ONLINE',
            },
            {
              id: 12,
              crontab: '0 30 3 * * ? *',
              timezone: 'Asia/Shanghai',
              release_state: 'OFFLINE',
            },
          ],
        })}
        builtinSchedule={{
          cron_expr: '0 1 * * *',
          timezone: 'Asia/Shanghai',
          enabled: true,
        }}
      />,
    );

    expect(screen.getByText('工作流在线')).toBeInTheDocument();
    expect(screen.getByText('0 0 2 * * ? *')).toBeInTheDocument();
    expect(screen.getByText('启用')).toBeInTheDocument();
    expect(screen.getByText('已暂停')).toBeInTheDocument();
    expect(
      screen.getByText(/STX 内置定时（0 1 \* \* \*）不会沿用/),
    ).toBeInTheDocument();
    expect(
      screen.queryByText(/推送后任务不会自动运行/),
    ).not.toBeInTheDocument();

    fireEvent.click(screen.getByTestId('dolphin-workflow-state-help'));
    await waitFor(() => {
      expect(
        screen.getByText(/推送时会先下线、写入后再上线/),
      ).toBeInTheDocument();
    });
  });

  it('renders offline pill and explains offline behavior in HelpPopover', async () => {
    renderNotice(
      <DolphinScheduleNotice workflow={workflow({release_state: 'OFFLINE'})} />,
    );
    expect(screen.getByText('工作流下线')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('dolphin-workflow-state-help'));
    await waitFor(() => {
      expect(
        screen.getByText(/推送后保持下线，不会自动上线/),
      ).toBeInTheDocument();
    });
  });

  it('shows a single concise inline warning when no schedule is configured', () => {
    renderNotice(
      <DolphinScheduleNotice workflow={workflow({schedules: []})} />,
    );
    expect(screen.getByText(/推送后任务不会自动运行/)).toBeInTheDocument();
    expect(screen.queryByText('该工作流没有配置定时')).not.toBeInTheDocument();
  });

  it('renders schedule error instead of empty warning', () => {
    renderNotice(
      <DolphinScheduleNotice
        workflow={workflow({schedules: [], schedule_error: 'timeout'})}
      />,
    );
    expect(screen.getByText(/无法读取工作流定时：timeout/)).toBeInTheDocument();
    expect(
      screen.queryByText(/推送后任务不会自动运行/),
    ).not.toBeInTheDocument();
  });
});
