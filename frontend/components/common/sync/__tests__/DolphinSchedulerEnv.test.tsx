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

import {act, fireEvent, render, screen, waitFor, within} from '@testing-library/react';
import {NextIntlClientProvider} from 'next-intl';
import {beforeEach, describe, expect, it, vi} from 'vitest';
import zh from '@/lib/i18n/locales/zh.json';
import {TooltipProvider} from '@/components/ui/tooltip';
import {DolphinPushDialog} from '../DolphinPushDialog';
import {SidebarIconTab, StudioSidebarShell} from '../StudioSidebarShell';

const authState = vi.hoisted(() => ({isAdmin: false}));
const listSchedulerConnections = vi.fn();
const createSchedulerConnection = vi.fn();
const updateSchedulerConnection = vi.fn();
const deleteSchedulerConnection = vi.fn();
const listDolphinProjects = vi.fn();
const listDolphinTenants = vi.fn();
const pushDolphin = vi.fn();

globalThis.ResizeObserver ??= class {
  observe() {}
  unobserve() {}
  disconnect() {}
} as unknown as typeof ResizeObserver;

vi.mock('@/hooks/use-auth', () => ({
  useAuth: () => ({
    user: {id: 1, username: 'tester', is_admin: authState.isAdmin},
    isAuthenticated: true,
    isLoading: false,
  }),
}));

vi.mock('@/lib/services/sync/sync.service', () => ({
  SyncService: {
    listSchedulerConnections: (...args: unknown[]) =>
      listSchedulerConnections(...args),
    createSchedulerConnection: (...args: unknown[]) =>
      createSchedulerConnection(...args),
    updateSchedulerConnection: (...args: unknown[]) =>
      updateSchedulerConnection(...args),
    deleteSchedulerConnection: (...args: unknown[]) =>
      deleteSchedulerConnection(...args),
    listDolphinProjects: (...args: unknown[]) => listDolphinProjects(...args),
    listDolphinTenants: (...args: unknown[]) => listDolphinTenants(...args),
    listDolphinWorkflows: vi.fn().mockResolvedValue([]),
    getDolphinWorkflow: vi.fn().mockResolvedValue(null),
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

function renderDolphinDialog(props?: {
  taskClusterEnv?: string;
  onOpenChange?: (open: boolean) => void;
}) {
  return render(
    <NextIntlClientProvider locale='zh' messages={zh}>
      <TooltipProvider>
        <DolphinPushDialog
          open
          taskId={7}
          taskClusterEnv={props?.taskClusterEnv}
          onOpenChange={props?.onOpenChange ?? vi.fn()}
          status={{published_version: 2, pushed_version: 1} as never}
        />
      </TooltipProvider>
    </NextIntlClientProvider>,
  );
}

describe('DolphinPushDialog environment governance & mismatch warnings', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    authState.isAdmin = false;
    listDolphinProjects.mockResolvedValue([{code: 10, name: 'Demo'}]);
    listDolphinTenants.mockResolvedValue([
      {id: 1, tenant_code: 'default', description: 'default tenant'},
    ]);
    listSchedulerConnections.mockResolvedValue({
      items: [
        {
          id: 1,
          name: 'ds-prod',
          kind: 'dolphin',
          environment: 'prod',
          base_url: 'http://dolphin-prod:12345',
          token_set: true,
        },
        {
          id: 2,
          name: 'ds-test',
          kind: 'dolphin',
          environment: 'test',
          base_url: 'http://dolphin-test:12345',
          token_set: true,
        },
      ],
    });
  });

  it('shows non-blocking environment mismatch warning, runtime env field, and surfaces backend mismatch & PRODUCTION_PUBLISH_REQUIRED', async () => {
    pushDolphin
      .mockResolvedValueOnce({
        dry_run: true,
        mode: 'new',
        cycle: false,
        environment_mismatch: true,
        task_environment: 'test',
        connection_environment: 'prod',
        warning: 'Backend mismatch warning',
      })
      .mockRejectedValueOnce(
        Object.assign(new Error('请先发布当前修改'), {
          status: 409,
          errorCode: 'PRODUCTION_PUBLISH_REQUIRED',
        }),
      );

    renderDolphinDialog({taskClusterEnv: 'test'});

    const mismatch = await screen.findByTestId('dolphin-env-mismatch-warning');
    expect(mismatch).toHaveTextContent(
      zh.workbenchStudio.environmentMismatchWarning
        .replace('{taskEnv}', zh.workbenchStudio.testEnv)
        .replace('{connectionEnv}', zh.workbenchStudio.production),
    );

    const runtimeEnvInput = screen.getByTestId('dolphin-runtime-env-input');
    fireEvent.click(screen.getByTestId('dolphin-runtime-env-help'));
    expect(
      await screen.findByText(zh.workbenchStudio.dolphinRuntimeEnvHint),
    ).toBeInTheDocument();
    fireEvent.change(runtimeEnvInput, {target: {value: 'spark-shell-env'}});

    const dryRun = screen.getByTestId('dolphin-dry-run');
    expect(dryRun).not.toHaveAttribute('aria-disabled');
    await act(async () => {
      fireEvent.click(dryRun);
    });

    await waitFor(() =>
      expect(pushDolphin).toHaveBeenCalledWith(
        7,
        expect.objectContaining({
          connection_id: 1,
          environment: 'spark-shell-env',
          dry_run: true,
        }),
      ),
    );
    expect(
      await screen.findByTestId('dolphin-backend-warning'),
    ).toHaveTextContent('Backend mismatch warning');

    await act(async () => {
      fireEvent.click(screen.getByTestId('dolphin-confirm-push'));
    });
    expect(await screen.findByTestId('dolphin-push-error')).toHaveTextContent(
      '请先发布当前修改',
    );
  });

  it('enforces Scheme A admin guard on prod edit/delete and non-admin edit environment, and allows admin edit/deletion', async () => {
    deleteSchedulerConnection.mockResolvedValue({deleted: true});
    updateSchedulerConnection.mockResolvedValue({
      id: 1,
      name: 'ds-prod-renamed',
      kind: 'dolphin',
      environment: 'prod',
      base_url: 'http://dolphin-prod:12345',
      token_set: true,
    });

    const {unmount} = renderDolphinDialog({taskClusterEnv: 'prod'});

    const editBtn = await screen.findByTestId('dolphin-edit-connection-btn');
    const deleteBtn = await screen.findByTestId(
      'dolphin-delete-connection-btn',
    );
    expect(editBtn).toHaveAttribute('aria-disabled', 'true');
    expect(deleteBtn).toHaveAttribute('aria-disabled', 'true');
    fireEvent.click(editBtn);
    expect(screen.queryByTestId('dolphin-edit-connection-form')).toBeNull();
    fireEvent.click(deleteBtn);
    expect(screen.queryByTestId('dolphin-delete-connection-confirm')).toBeNull();
    unmount();

    listSchedulerConnections.mockResolvedValueOnce({
      items: [
        {
          id: 2,
          name: 'ds-test',
          kind: 'dolphin',
          environment: 'test',
          base_url: 'http://dolphin-test:12345',
          token_set: true,
        },
      ],
    });
    updateSchedulerConnection.mockResolvedValueOnce({
      id: 2,
      name: 'ds-test-renamed',
      kind: 'dolphin',
      environment: 'test',
      base_url: 'http://dolphin-test:12345',
      token_set: true,
    });
    const nonAdminTestView = renderDolphinDialog({taskClusterEnv: 'test'});
    const testEditBtn = await screen.findByTestId(
      'dolphin-edit-connection-btn',
    );
    expect(testEditBtn).not.toHaveAttribute('aria-disabled');
    fireEvent.click(testEditBtn);
    const editForm = screen.getByTestId('dolphin-edit-connection-form');
    const editEnvPicker = within(editForm).getByTestId(
      'dolphin-edit-connection-env',
    );
    expect(editEnvPicker).toBeDisabled();

    fireEvent.change(
      within(editForm).getByLabelText(zh.workbenchStudio.dolphinConnectionName),
      {
        target: {value: 'ds-test-renamed'},
      },
    );
    await act(async () => {
      fireEvent.click(screen.getByTestId('dolphin-save-edit-connection'));
    });
    await waitFor(() =>
      expect(updateSchedulerConnection).toHaveBeenCalledWith(
        2,
        expect.not.objectContaining({environment: expect.anything()}),
      ),
    );
    nonAdminTestView.unmount();

    authState.isAdmin = true;
    renderDolphinDialog({taskClusterEnv: 'prod'});
    const adminEditBtn = await screen.findByTestId(
      'dolphin-edit-connection-btn',
    );
    const deleteMorphHost = screen.getByTestId(
      'dolphin-delete-connection-confirm',
    );
    const adminDeleteBtn = within(deleteMorphHost).getByRole('button', {
      name: zh.workbenchStudio.deleteConnection,
    });
    expect(adminEditBtn).not.toHaveAttribute('aria-disabled');
    expect(adminDeleteBtn).not.toHaveAttribute('aria-disabled');

    fireEvent.click(adminEditBtn);
    const adminEditForm = screen.getByTestId('dolphin-edit-connection-form');
    fireEvent.change(
      within(adminEditForm).getByLabelText(
        zh.workbenchStudio.dolphinConnectionName,
      ),
      {
        target: {value: 'ds-prod-renamed'},
      },
    );
    await act(async () => {
      fireEvent.click(screen.getByTestId('dolphin-save-edit-connection'));
    });
    await waitFor(() =>
      expect(updateSchedulerConnection).toHaveBeenCalledWith(
        1,
        expect.objectContaining({name: 'ds-prod-renamed', environment: 'prod'}),
      ),
    );

    const refreshedDeleteHost = await screen.findByTestId(
      'dolphin-delete-connection-confirm',
    );
    const refreshedDeleteBtn = within(refreshedDeleteHost).getByRole('button', {
      name: zh.workbenchStudio.deleteConnection,
    });
    fireEvent.click(refreshedDeleteBtn);
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 320));
    });
    await act(async () => {
      fireEvent.click(
        within(refreshedDeleteHost).getByRole('button', {
          name: zh.workbenchStudio.delete,
        }),
      );
    });
    await waitFor(() =>
      expect(deleteSchedulerConnection).toHaveBeenCalledWith(1),
    );
  });

  it('guards onOpenChange while push is busy', async () => {
    let resolvePush!: (value: unknown) => void;
    pushDolphin.mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          resolvePush = resolve;
        }),
    );
    const onOpenChange = vi.fn();
    renderDolphinDialog({taskClusterEnv: 'prod', onOpenChange});

    await screen.findByTestId('dolphin-confirm-push');
    fireEvent.click(screen.getByTestId('dolphin-confirm-push'));
    expect(
      screen.getByRole('button', {name: zh.workbenchStudio.cancel}),
    ).toBeDisabled();
    fireEvent.keyDown(document.body, {key: 'Escape'});
    expect(onOpenChange).not.toHaveBeenCalledWith(false);

    await act(async () => {
      resolvePush({dry_run: false, mode: 'new', cycle: false});
    });
    await waitFor(() => expect(onOpenChange).toHaveBeenCalledWith(false));
  });
});

describe('StudioSidebarShell accessibility', () => {
  it('sets aria-pressed on SidebarIconTab', () => {
    render(
      <TooltipProvider>
        <StudioSidebarShell
          rail={
            <SidebarIconTab
              active
              icon={<span />}
              label='Settings'
              onClick={vi.fn()}
            />
          }
        >
          <div>body</div>
        </StudioSidebarShell>
      </TooltipProvider>,
    );
    expect(screen.getByRole('button', {name: 'Settings'})).toHaveAttribute(
      'aria-pressed',
      'true',
    );
  });
});
