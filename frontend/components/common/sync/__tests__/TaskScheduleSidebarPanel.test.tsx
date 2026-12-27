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
import {beforeEach, describe, expect, it, vi} from 'vitest';
import zh from '@/lib/i18n/locales/zh.json';
import {TooltipProvider} from '@/components/ui/tooltip';
import {TaskScheduleSidebarPanel} from '../TaskScheduleSidebarPanel';

if (typeof globalThis.ResizeObserver === 'undefined') {
  globalThis.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  } as unknown as typeof ResizeObserver;
}

const getDolphinTaskStatus = vi.fn();

vi.mock('@/lib/services/sync/sync.service', () => ({
  SyncService: {
    getDolphinTaskStatus: (...args: unknown[]) => getDolphinTaskStatus(...args),
    getDolphinScript: vi.fn(),
    unbindDolphin: vi.fn(),
  },
}));

vi.mock('@/components/common/sync/DolphinPushDialog', () => ({
  DolphinPushDialog: () => null,
}));

vi.mock('@/lib/toast', () => ({
  toast: {
    success: vi.fn(),
    error: vi.fn(),
  },
}));

function renderPanel(
  props: Partial<React.ComponentProps<typeof TaskScheduleSidebarPanel>> = {},
) {
  return render(
    <NextIntlClientProvider locale='zh' messages={zh}>
      <TooltipProvider>
        <TaskScheduleSidebarPanel
          value={{
            enabled: false,
            cron_expr: '0 0 * * *',
            timezone: 'Asia/Shanghai',
          }}
          onChange={vi.fn()}
          taskId={42}
          canEdit
          {...props}
        />
      </TooltipProvider>
    </NextIntlClientProvider>,
  );
}

describe('TaskScheduleSidebarPanel', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    getDolphinTaskStatus.mockResolvedValue({
      binding: {
        id: 1,
        task_id: 42,
        kind: 'dolphin',
        connection_id: 3,
        project_code: 11,
        workflow_code: 22,
        task_code: 33,
        workflow_name: 'orders',
        console_url:
          'http://127.0.0.1:12345/dolphinscheduler/ui/projects/11/workflow/definitions/22',
      },
      connection: {
        id: 3,
        name: 'ds-prod',
        kind: 'dolphin',
        environment: 'prod',
        base_url: 'http://127.0.0.1:12345/dolphinscheduler',
      },
      published_version: 1,
      pushed_version: 1,
      recent_jobs: [
        {
          id: 7,
          task_id: 42,
          task_version: 1,
          run_type: 'schedule',
          platform_job_id: 'p7',
          engine_job_id: '',
          status: 'failed',
          submit_spec: {trigger_source: 'dolphin'},
          result_preview: {},
          error_message: 'cluster missing',
          created_by: 1,
          created_at: '',
          updated_at: '',
          external_ref: 'ds:1001:88',
        },
        {
          id: 6,
          task_id: 42,
          task_version: 1,
          run_type: 'schedule',
          platform_job_id: 'p6',
          engine_job_id: '',
          status: 'success',
          submit_spec: {trigger_source: 'dolphin'},
          result_preview: {},
          error_message: '',
          created_by: 1,
          created_at: '',
          updated_at: '',
          external_ref: 'ds:1000:87',
        },
        {
          id: 5,
          task_id: 42,
          task_version: 1,
          run_type: 'schedule',
          platform_job_id: 'p5',
          engine_job_id: '',
          status: 'success',
          submit_spec: {trigger_source: 'dolphin'},
          result_preview: {},
          error_message: '',
          created_by: 1,
          created_at: '',
          updated_at: '',
          external_ref: 'ds:999:86',
        },
      ],
      builtin_locked: true,
    });
  });

  it('defaults to DolphinScheduler tab when bound, caps recent jobs to 2, and exposes no token link', async () => {
    renderPanel();

    await waitFor(() => {
      expect(screen.getByRole('button', {name: /更新节点/})).toBeTruthy();
    });
    expect(screen.getByTestId('dolphin-bound-card')).toBeTruthy();
    expect(screen.getByRole('button', {name: /复制节点脚本/})).toBeTruthy();
    expect(screen.getByText(/自动运行最新已发布版本 \(v1\)/)).toBeTruthy();
    expect(screen.getByText(/ds:1001:88/)).toBeTruthy();
    expect(screen.getByText(/ds:1000:87/)).toBeTruthy();
    expect(screen.queryByText(/ds:999:86/)).toBeNull();
    expect(screen.getAllByText(/DolphinScheduler/).length).toBeGreaterThanOrEqual(2);
    expect(screen.queryByText(/请先发布新版本再更新节点/)).toBeNull();
    const ws = zh.workbenchStudio as unknown as Record<string, string>;
    expect(screen.getByTestId('dolphin-unbind-section')).toHaveTextContent(
      '仅断开 STX 关联，不会删除或下线 DolphinScheduler 远端工作流；内置定时也不会自动开启。',
    );
    expect(ws.dolphinUnbindPrompt).toBe('确认解绑？');
    expect(screen.queryByRole('button', {name: /打开令牌管理/})).toBeNull();
    expect(
      document.querySelector('a[href="/admin/users?tab=tokens"]'),
    ).toBeNull();
  });

  it('switches to built-in tab, collapses disabled form into summary, and keeps locked switch tooltip', async () => {
    renderPanel();

    await waitFor(() => {
      expect(screen.getByTestId('schedule-dolphin-panel')).toBeTruthy();
    });
    const ws = zh.workbenchStudio as unknown as Record<string, string>;

    fireEvent.click(screen.getByTestId('schedule-production-notice'));
    await waitFor(() => {
      expect(screen.getAllByText(ws.scheduleHelpCombined).length).toBeGreaterThan(
        0,
      );
    });

    fireEvent.click(screen.getByTestId('schedule-tab-builtin'));
    expect(
      screen.getByTestId('schedule-builtin-disabled-summary'),
    ).toBeTruthy();
    expect(screen.queryByTestId('cron-editor-compact')).toBeNull();

    const switchEl = screen.getByRole('switch');
    expect(switchEl.hasAttribute('disabled')).toBe(true);
    const switchWrapper = switchEl.parentElement as HTMLElement;
    expect(switchWrapper.getAttribute('tabindex')).toBe('0');
    fireEvent.focus(switchWrapper);
    await waitFor(() => {
      expect(screen.getAllByText(ws.dolphinBuiltinLocked).length).toBeGreaterThan(
        0,
      );
    });
  });

  it('shows compact CronExpressionEditor with always-visible 5-field segments, timezone combobox, and all 5 preview runs when enabled', async () => {
    getDolphinTaskStatus.mockResolvedValue({
      binding: null,
      published_version: 1,
      pushed_version: 0,
      recent_jobs: [],
      builtin_locked: false,
    });

    const {rerender} = renderPanel({
      value: {
        enabled: true,
        cron_expr: '0 0 * * *',
        timezone: 'Asia/Shanghai',
      },
      hasUnsavedChanges: false,
    });

    await waitFor(() => {
      expect(screen.getByTestId('cron-editor-compact')).toBeTruthy();
    });
    const ws = zh.workbenchStudio as unknown as Record<string, string>;
    expect(screen.queryByText(ws.scheduleUnsavedHint)).toBeNull();
    expect(screen.getByTestId('cron-compact-preview')).toBeTruthy();
    expect(screen.getByTestId('cron-five-fields')).toBeTruthy();
    expect(screen.getByTestId('cron-timezone-select')).toBeTruthy();
    expect(screen.getByTestId('cron-next-runs').children.length).toBe(5);
    expect(screen.queryByTestId('cron-runs-toggle')).toBeNull();
    expect(screen.queryByTestId('cron-segments-toggle')).toBeNull();

    fireEvent.click(screen.getByTestId('schedule-tab-dolphin'));
    expect(screen.getByTestId('dolphin-unbound-card')).toBeTruthy();
    expect(
      screen.getByRole('button', {name: /推送到 DolphinScheduler/}),
    ).toBeTruthy();

    rerender(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <TooltipProvider>
          <TaskScheduleSidebarPanel
            value={{
              enabled: true,
              cron_expr: '0 0 * * *',
              timezone: 'Asia/Shanghai',
            }}
            onChange={vi.fn()}
            taskId={42}
            canEdit
            hasUnsavedChanges
          />
        </TooltipProvider>
      </NextIntlClientProvider>,
    );
    const unsavedHint = screen.getByText(ws.scheduleUnsavedHint);
    expect(unsavedHint.className).not.toContain('truncate');
  });
});
