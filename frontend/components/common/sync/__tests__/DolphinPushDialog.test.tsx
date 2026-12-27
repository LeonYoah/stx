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

import {act, fireEvent, render, screen, waitFor} from '@testing-library/react';
import {NextIntlClientProvider} from 'next-intl';
import {beforeEach, describe, expect, it, vi} from 'vitest';
import zh from '@/lib/i18n/locales/zh.json';
import {TooltipProvider} from '@/components/ui/tooltip';
import {DolphinPushDialog} from '../DolphinPushDialog';

const listSchedulerConnections = vi.fn();
const createSchedulerConnection = vi.fn();
const testSchedulerConnection = vi.fn();
const listDolphinProjects = vi.fn();
const listDolphinTenants = vi.fn();
const listDolphinWorkflows = vi.fn();
const getDolphinWorkflow = vi.fn();
const pushDolphin = vi.fn();

globalThis.ResizeObserver ??= class {
  observe() {}
  unobserve() {}
  disconnect() {}
} as unknown as typeof ResizeObserver;

vi.mock('@/lib/services/sync/sync.service', () => ({
  SyncService: {
    listSchedulerConnections: (...args: unknown[]) =>
      listSchedulerConnections(...args),
    createSchedulerConnection: (...args: unknown[]) =>
      createSchedulerConnection(...args),
    testSchedulerConnection: (...args: unknown[]) =>
      testSchedulerConnection(...args),
    listDolphinProjects: (...args: unknown[]) => listDolphinProjects(...args),
    listDolphinTenants: (...args: unknown[]) => listDolphinTenants(...args),
    listDolphinWorkflows: (...args: unknown[]) => listDolphinWorkflows(...args),
    getDolphinWorkflow: (...args: unknown[]) => getDolphinWorkflow(...args),
    pushDolphin: (...args: unknown[]) => pushDolphin(...args),
  },
}));

vi.mock('@/lib/toast', () => ({
  toast: {
    success: vi.fn(),
    warning: vi.fn(),
    error: vi.fn(),
  },
}));

function renderDialog(
  status?: {
    published_version?: number;
    pushed_version?: number;
    binding?: {
      id: number;
      connection_id?: number;
      project_code?: number;
      workflow_code?: number;
      task_code?: number;
      workflow_name?: string;
    } | null;
    connection?: {id: number; name: string; environment?: string};
    script?: {
      script: string;
      env_notes: string;
      worker_group: string;
      environment: string;
    };
    builtin_schedule?: {
      cron_expr: string;
      timezone: string;
      enabled: boolean;
    } | null;
  },
  extra?: {taskName?: string; open?: boolean; taskId?: number},
) {
  return render(
    <NextIntlClientProvider locale='zh' messages={zh}>
      <TooltipProvider>
        <DolphinPushDialog
          open={extra?.open ?? true}
          taskId={extra?.taskId ?? 2}
          taskName={extra?.taskName}
          onOpenChange={vi.fn()}
          status={status as never}
        />
      </TooltipProvider>
    </NextIntlClientProvider>,
  );
}

describe('DolphinPushDialog', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    listDolphinProjects.mockResolvedValue([]);
    listDolphinTenants.mockResolvedValue([
      {id: 1, tenant_code: 'default', description: 'default tenant'},
    ]);
    listDolphinWorkflows.mockResolvedValue([]);
    getDolphinWorkflow.mockResolvedValue(null);
    createSchedulerConnection.mockResolvedValue({
      id: 9,
      name: 'ds-live',
      base_url: 'http://127.0.0.1:12345/dolphinscheduler',
      token_set: true,
    });
    testSchedulerConnection.mockResolvedValue({
      ok: true,
      latency_ms: 28,
      project_count: 2,
      tenant_count: 2,
      api_style: 'process',
    });
  });

  it('shows a skeleton placeholder while scheduler connections are loading', () => {
    listSchedulerConnections.mockReturnValue(new Promise(() => {}));
    renderDialog();
    expect(screen.getByTestId('dolphin-connections-skeleton')).toBeTruthy();
  });

  it('defaults directly into the create-conn subview when no connection exists', async () => {
    listSchedulerConnections.mockResolvedValue({items: []});
    renderDialog();

    expect(
      await screen.findByLabelText(/DolphinScheduler API Token/),
    ).toBeTruthy();
    expect(screen.getByTestId('dolphin-open-api-token')).toHaveAttribute(
      'type',
      'password',
    );
    expect(screen.getByText(/调用 DolphinScheduler Open API 必填/)).toBeTruthy();
    expect(screen.queryByTestId('dolphin-confirm-push')).toBeNull();
    expect(screen.queryByTestId('dolphin-back-to-push')).toBeNull();
    expect(screen.getByTestId('dolphin-test-connection-btn')).toBeTruthy();
  });

  it('shows inline field validation error when Open API token is missing', async () => {
    const {toast} = await import('@/lib/toast');
    listSchedulerConnections.mockResolvedValue({items: []});
    renderDialog();

    fireEvent.change(await screen.findByLabelText('连接名称'), {
      target: {value: 'ds-live'},
    });
    fireEvent.change(screen.getByLabelText(/Open API 地址/), {
      target: {value: 'http://127.0.0.1:12345/dolphinscheduler'},
    });
    await act(async () => {
      fireEvent.click(screen.getByTestId('dolphin-save-create-connection'));
    });

    expect(createSchedulerConnection).not.toHaveBeenCalled();
    expect(toast.error).not.toHaveBeenCalled();
    expect(
      await screen.findByText('请填写 DolphinScheduler API Token'),
    ).toBeTruthy();
  });

  it('tests connection inline without firing toasts for both success and 401 failure', async () => {
    const {toast} = await import('@/lib/toast');
    listSchedulerConnections.mockResolvedValue({
      items: [{id: 1, name: 'ds-319', base_url: 'http://ds', token_set: true}],
    });
    listDolphinProjects.mockResolvedValue([{code: 10, name: 'Demo'}]);
    testSchedulerConnection
      .mockResolvedValueOnce({
        ok: true,
        latency_ms: 28,
        project_count: 2,
        tenant_count: 2,
        api_style: 'process',
      })
      .mockResolvedValueOnce({
        ok: false,
        latency_ms: 19,
        project_count: 0,
        tenant_count: 0,
        message: 'HTTP 401: invalid token',
      });

    renderDialog({published_version: 1});

    fireEvent.click(await screen.findByTestId('dolphin-toggle-new-connection'));
    expect(screen.getByTestId('dolphin-back-to-push')).toBeTruthy();
    expect(screen.queryByTestId('dolphin-confirm-push')).toBeNull();

    fireEvent.change(screen.getByLabelText(/Open API 地址/), {
      target: {value: 'http://127.0.0.1:12345/dolphinscheduler'},
    });
    fireEvent.change(screen.getByTestId('dolphin-open-api-token'), {
      target: {value: 'good-token'},
    });

    await act(async () => {
      fireEvent.click(screen.getByTestId('dolphin-test-connection-btn'));
    });
    expect(
      await screen.findByTestId('dolphin-test-conn-result'),
    ).toHaveTextContent('连接成功 · 28 ms · 检测到 2 个项目、2 个租户');
    expect(toast.success).not.toHaveBeenCalled();
    expect(toast.error).not.toHaveBeenCalled();

    fireEvent.change(screen.getByTestId('dolphin-open-api-token'), {
      target: {value: 'bad-token'},
    });
    await act(async () => {
      fireEvent.click(screen.getByTestId('dolphin-test-connection-btn'));
    });
    expect(
      await screen.findByTestId('dolphin-test-conn-result'),
    ).toHaveTextContent('HTTP 401: invalid token');
    expect(toast.error).not.toHaveBeenCalled();

    fireEvent.click(screen.getByTestId('dolphin-back-to-push'));
    expect(screen.getByTestId('dolphin-confirm-push')).toBeTruthy();
  });

  it('submits the Open API token when creating a connection and switches back to push view', async () => {
    listSchedulerConnections.mockResolvedValue({items: []});
    renderDialog({published_version: 1});

    fireEvent.change(await screen.findByLabelText('连接名称'), {
      target: {value: 'ds-live'},
    });
    fireEvent.change(screen.getByLabelText(/Open API 地址/), {
      target: {value: 'http://127.0.0.1:12345/dolphinscheduler'},
    });
    fireEvent.change(screen.getByTestId('dolphin-open-api-token'), {
      target: {value: 'ds-open-api-token'},
    });
    await act(async () => {
      fireEvent.click(screen.getByTestId('dolphin-save-create-connection'));
    });

    await waitFor(() => {
      expect(createSchedulerConnection).toHaveBeenCalledWith({
        name: 'ds-live',
        base_url: 'http://127.0.0.1:12345/dolphinscheduler',
        token: 'ds-open-api-token',
        dolphin_version: undefined,
        environment: 'dev',
      });
    });
    expect(await screen.findByTestId('dolphin-confirm-push')).toBeTruthy();
  });

  it('prefills workflow name from taskName, renders tenant select for multiple tenants, and hides builtin schedule option when task has no cron', async () => {
    listSchedulerConnections.mockResolvedValue({
      items: [{id: 1, name: 'ds-319', base_url: 'http://ds', token_set: true}],
    });
    listDolphinProjects.mockResolvedValue([{code: 10, name: 'Demo'}]);
    listDolphinTenants.mockResolvedValue([
      {id: 1, tenant_code: 'default', description: 'default tenant'},
      {id: 2, tenant_code: 'biz_team', description: 'business'},
    ]);

    renderDialog(
      {published_version: 1, builtin_schedule: null},
      {taskName: 'orders_sync'},
    );

    const wfInput = (await screen.findByLabelText(
      '工作流名称',
    )) as HTMLInputElement;
    expect(wfInput.value).toBe('orders_sync');
    expect(await screen.findByTestId('dolphin-tenant-select')).toBeTruthy();
    expect(screen.getByTestId('dolphin-sched-mode-none')).toHaveAttribute(
      'aria-pressed',
      'true',
    );
    expect(screen.getByTestId('dolphin-sched-mode-custom')).toBeTruthy();
    expect(screen.queryByTestId('dolphin-sched-mode-builtin')).toBeNull();
    expect(document.querySelector('details')).toBeNull();
    expect(screen.getByTestId('dolphin-toggle-new-connection')).toBeTruthy();
  });

  it('supports custom schedule with live Quartz preview and sends schedule_cron, schedule_timezone, and schedule_online on push', async () => {
    listSchedulerConnections.mockResolvedValue({
      items: [{id: 1, name: 'ds-319', base_url: 'http://ds', token_set: true}],
    });
    listDolphinProjects.mockResolvedValue([{code: 10, name: 'Demo'}]);
    pushDolphin.mockResolvedValue({
      dry_run: true,
      mode: 'new',
      cycle: false,
      message: '预演通过：将新建单节点 SHELL 工作流，并创建且上线定时',
    });

    renderDialog(
      {published_version: 1, builtin_schedule: null},
      {taskName: 'orders_sync'},
    );

    fireEvent.click(await screen.findByTestId('dolphin-sched-mode-custom'));
    expect(screen.getByTestId('dolphin-custom-schedule-panel')).toBeTruthy();
    expect(screen.getByTestId('dolphin-quartz-preview')).toHaveTextContent(
      '将写入 DolphinScheduler：0 0 9 ? * MON-FRI',
    );
    expect(
      screen.getByRole('checkbox', {name: '创建后立即上线定时'}),
    ).toBeChecked();

    await act(async () => {
      fireEvent.click(screen.getByTestId('dolphin-dry-run'));
    });

    await waitFor(() => {
      expect(pushDolphin).toHaveBeenCalledWith(
        2,
        expect.objectContaining({
          mode: 'new',
          use_builtin_schedule: false,
          schedule_cron: '0 9 * * MON-FRI',
          schedule_online: true,
          dry_run: true,
        }),
      );
    });
  });

  it('defaults to reusing built-in schedule when task has a built-in cron', async () => {
    listSchedulerConnections.mockResolvedValue({
      items: [{id: 1, name: 'ds-319', base_url: 'http://ds', token_set: true}],
    });
    listDolphinProjects.mockResolvedValue([{code: 10, name: 'Demo'}]);

    renderDialog(
      {
        published_version: 1,
        builtin_schedule: {
          cron_expr: '0 8 * * *',
          timezone: 'Asia/Shanghai',
          enabled: true,
        },
      },
      {taskName: 'orders_sync'},
    );

    const builtinBtn = await screen.findByTestId('dolphin-sched-mode-builtin');
    expect(builtinBtn).toHaveAttribute('aria-pressed', 'true');
    expect(screen.getByTestId('dolphin-quartz-preview')).toHaveTextContent(
      '将写入 DolphinScheduler：0 0 8 ? * *',
    );
  });

  it('warns inline when Dolphin has no tenants and supports retry on project load failure', async () => {
    listSchedulerConnections.mockResolvedValue({
      items: [{id: 1, name: 'ds-319', base_url: 'http://ds', token_set: true}],
    });
    listDolphinProjects
      .mockRejectedValueOnce(new Error('invalid token'))
      .mockResolvedValueOnce([{code: 10, name: 'Demo'}]);
    listDolphinTenants.mockResolvedValue([]);

    renderDialog({published_version: 1});

    expect(await screen.findByText('invalid token')).toBeTruthy();
    expect(
      await screen.findByTestId('dolphin-no-tenant-warning'),
    ).toBeTruthy();

    await act(async () => {
      fireEvent.click(screen.getByRole('button', {name: '重试'}));
    });
    await waitFor(() => {
      expect(listDolphinProjects).toHaveBeenCalledTimes(2);
    });
  });

  it('shows dry-run result inline without firing toast notifications and separates pending action', async () => {
    const {toast} = await import('@/lib/toast');
    listSchedulerConnections.mockResolvedValue({
      items: [{id: 1, name: 'ds-319', base_url: 'http://ds', token_set: true}],
    });
    listDolphinProjects.mockResolvedValue([{code: 10, name: 'Demo'}]);
    pushDolphin.mockResolvedValue({
      dry_run: true,
      mode: 'new',
      cycle: false,
      message: 'create a one-node SHELL workflow',
    });

    renderDialog({published_version: 1}, {taskName: 'orders_sync'});

    await screen.findByLabelText('工作流名称');
    await act(async () => {
      fireEvent.click(screen.getByTestId('dolphin-dry-run'));
    });

    expect(
      await screen.findByTestId('dolphin-dry-run-result'),
    ).toHaveTextContent('create a one-node SHELL workflow');
    expect(toast.success).not.toHaveBeenCalled();
    expect(toast.warning).not.toHaveBeenCalled();
  });

  it('collapses identical bound scripts by default and expands a single non-break-all script preview on toggle', async () => {
    listSchedulerConnections.mockResolvedValue({
      items: [
        {
          id: 3,
          name: 'ds-prod',
          environment: 'prod',
          base_url: 'http://ds',
          token_set: true,
        },
      ],
    });
    getDolphinWorkflow.mockResolvedValue({
      code: 200,
      name: 'wf_orders',
      version: 2,
      release_state: 'ONLINE',
      tasks: [
        {
          code: 300,
          name: 'orders',
          raw_script:
            'exec stx sync task submit 2 --wait --log-mode on-failure --confirm',
        },
      ],
      relations: [],
      schedules: [],
    });

    renderDialog({
      published_version: 2,
      pushed_version: 1,
      binding: {
        id: 4,
        connection_id: 3,
        project_code: 100,
        workflow_code: 200,
        task_code: 300,
        workflow_name: 'wf_orders',
      },
      script: {
        script:
          'exec stx sync task submit 2 --wait --log-mode on-failure --confirm',
        env_notes: '',
        worker_group: 'default',
        environment: '',
      },
    });

    const summary = await screen.findByTestId('dolphin-bound-summary');
    expect(summary).toHaveTextContent('ds-prod');
    expect(summary).toHaveTextContent('100');
    expect(summary).toHaveTextContent('wf_orders');
    expect(summary).toHaveTextContent('#300');
    expect(screen.queryByTestId('dolphin-toggle-new-connection')).toBeNull();
    expect(screen.queryByTestId('dolphin-connection-env-filter')).toBeNull();

    const previewBar = await screen.findByTestId('dolphin-script-preview-bar');
    expect(previewBar).toHaveTextContent('远端节点已是最新');
    expect(previewBar).toHaveTextContent(
      zh.workbenchStudio.dolphinUpToDateSubnote,
    );
    expect(screen.getByTestId('dolphin-relocate-guide')).toHaveTextContent(
      zh.workbenchStudio.dolphinRelocateGuide,
    );
    expect(summary.querySelectorAll('pre').length).toBe(0);

    fireEvent.click(screen.getByTestId('dolphin-script-toggle'));
    const pres = summary.querySelectorAll('pre');
    expect(pres.length).toBe(1);
    expect(pres[0].className).toContain('whitespace-pre');
    expect(pres[0].className).not.toContain('break-all');
  });

  it('shows diff state and expands both remote and generated scripts when bound script changed', async () => {
    listSchedulerConnections.mockResolvedValue({
      items: [
        {
          id: 3,
          name: 'ds-prod',
          environment: 'prod',
          base_url: 'http://ds',
          token_set: true,
        },
      ],
    });
    getDolphinWorkflow.mockResolvedValue({
      code: 200,
      name: 'wf_orders',
      version: 2,
      release_state: 'ONLINE',
      tasks: [
        {
          code: 300,
          name: 'orders',
          raw_script: 'old script',
        },
      ],
      relations: [],
      schedules: [],
    });

    renderDialog({
      published_version: 2,
      pushed_version: 1,
      binding: {
        id: 4,
        connection_id: 3,
        project_code: 100,
        workflow_code: 200,
        task_code: 300,
        workflow_name: 'wf_orders',
      },
      script: {
        script: 'new script',
        env_notes: '',
        worker_group: 'default',
        environment: '',
      },
    });

    const previewBar = await screen.findByTestId('dolphin-script-preview-bar');
    await waitFor(() => {
      expect(previewBar).toHaveTextContent('检测到远端脚本或配置存在差异');
    });
    const toggle = screen.getByTestId('dolphin-script-toggle');
    expect(toggle).toHaveTextContent('展开对比');

    fireEvent.click(toggle);
    const summary = screen.getByTestId('dolphin-bound-summary');
    expect(summary.querySelectorAll('pre').length).toBe(2);
  });

  it('blocks push only when unpublished and allows updating a bound node on the same published version', async () => {
    listSchedulerConnections.mockResolvedValue({items: []});
    const unpublished = renderDialog({
      published_version: 0,
      pushed_version: 0,
      binding: {id: 4},
    });

    expect(
      await screen.findByText(zh.workbenchStudio.dolphinNeedPublish),
    ).toBeTruthy();
    const dryRun = screen.getByRole('button', {name: '预演'});
    const confirm = screen.getByRole('button', {name: '确认推送'});
    expect(dryRun).toHaveAttribute('aria-disabled', 'true');
    expect(confirm).toHaveAttribute('aria-disabled', 'true');
    expect(confirm).not.toBeDisabled();
    fireEvent.click(confirm);
    fireEvent.click(dryRun);
    expect(pushDolphin).not.toHaveBeenCalled();
    await act(async () => {
      confirm.focus();
      fireEvent.focus(confirm);
    });
    expect(await screen.findByRole('tooltip')).toHaveTextContent(
      zh.workbenchStudio.dolphinNeedPublish,
    );
    unpublished.unmount();

    renderDialog({
      published_version: 1,
      pushed_version: 1,
      binding: {id: 4},
    });
    const sameVersionConfirm = await screen.findByRole('button', {
      name: '确认推送',
    });
    expect(sameVersionConfirm).not.toHaveAttribute('aria-disabled');
  });

  it('keeps an enabled confirm button tooltip-free and exposes the bound hint via HelpPopover', async () => {
    listSchedulerConnections.mockResolvedValue({items: []});
    renderDialog({
      published_version: 2,
      pushed_version: 1,
      binding: {id: 4},
    });

    const confirm = await screen.findByRole('button', {name: '确认推送'});
    expect(confirm).not.toHaveAttribute('aria-disabled');
    await act(async () => {
      confirm.focus();
      fireEvent.focus(confirm);
    });
    expect(screen.queryByRole('tooltip')).toBeNull();
    expect(confirm).not.toHaveAttribute('aria-describedby');

    expect(screen.getByTestId('dolphin-bound-status')).toHaveTextContent(
      zh.workbenchStudio.dolphinBound,
    );
    const hint = screen.getByTestId('dolphin-bound-hint');
    await act(async () => {
      fireEvent.click(hint);
    });
    expect(
      await screen.findByText(zh.workbenchStudio.dolphinBoundHint),
    ).toBeTruthy();
  });

  it('shows accurate operation impact notes across new (none/online/paused), reuse (unselected/online/offline), and bound update modes', async () => {
    listSchedulerConnections.mockResolvedValue({
      items: [{id: 1, name: 'ds-319', base_url: 'http://ds', token_set: true}],
    });
    listDolphinProjects.mockResolvedValue([{code: 10, name: 'Demo'}]);
    listDolphinWorkflows.mockResolvedValue([
      {code: 201, name: 'wf_online', release_state: 'ONLINE'},
    ]);
    getDolphinWorkflow.mockResolvedValue({
      code: 201,
      name: 'wf_online',
      version: 2,
      release_state: 'ONLINE',
      tasks: [{code: 301, name: 'step1', raw_script: 'echo 1'}],
      relations: [],
      schedules: [],
    });

    const first = renderDialog(
      {published_version: 1, builtin_schedule: null},
      {taskName: 'orders_sync'},
    );

    expect(
      await screen.findByTestId('dolphin-operation-impact'),
    ).toHaveTextContent(zh.workbenchStudio.dolphinImpactNewNone);

    fireEvent.click(screen.getByTestId('dolphin-sched-mode-custom'));
    expect(screen.getByTestId('dolphin-operation-impact')).toHaveTextContent(
      zh.workbenchStudio.dolphinImpactNewScheduledOnline,
    );

    fireEvent.click(screen.getByRole('checkbox', {name: '创建后立即上线定时'}));
    expect(screen.getByTestId('dolphin-operation-impact')).toHaveTextContent(
      zh.workbenchStudio.dolphinImpactNewScheduledPaused,
    );

    fireEvent.click(screen.getByRole('button', {name: '复用已有工作流'}));
    expect(screen.getByTestId('dolphin-operation-impact')).toHaveTextContent(
      zh.workbenchStudio.dolphinImpactReuseUnselected,
    );
    first.unmount();

    const boundOnline = renderDialog({
      published_version: 2,
      pushed_version: 1,
      binding: {
        id: 4,
        connection_id: 1,
        project_code: 10,
        workflow_code: 201,
        task_code: 301,
        workflow_name: 'wf_online',
      },
    });
    await waitFor(() => {
      expect(screen.getByTestId('dolphin-operation-impact')).toHaveTextContent(
        zh.workbenchStudio.dolphinImpactUpdateOnline.replace('{version}', '2'),
      );
    });
    boundOnline.unmount();

    getDolphinWorkflow.mockResolvedValue({
      code: 201,
      name: 'wf_offline',
      version: 2,
      release_state: 'OFFLINE',
      tasks: [{code: 301, name: 'step1', raw_script: 'echo 1'}],
      relations: [],
      schedules: [],
    });
    renderDialog({
      published_version: 2,
      pushed_version: 1,
      binding: {
        id: 4,
        connection_id: 1,
        project_code: 10,
        workflow_code: 201,
        task_code: 301,
        workflow_name: 'wf_offline',
      },
    });
    await waitFor(() => {
      expect(screen.getByTestId('dolphin-operation-impact')).toHaveTextContent(
        zh.workbenchStudio.dolphinImpactUpdateOffline.replace('{version}', '2'),
      );
    });
  });
});
