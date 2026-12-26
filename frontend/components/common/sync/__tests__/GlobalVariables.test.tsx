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

import React from 'react';
import {describe, it, expect, vi, beforeEach} from 'vitest';
import {act, render, screen, fireEvent, waitFor} from '@testing-library/react';
import {GlobalVariableDialog} from '../GlobalVariableDialog';
import {GlobalVariablesSidebarPanel} from '../GlobalVariablesSidebarPanel';
import {useProductionConfirmation} from '../use-production-confirmation';
import {SyncGlobalVariable, SyncJobSummary} from '@/lib/services/sync/types';
import {toast} from '@/lib/toast';

globalThis.ResizeObserver ??= class {
  observe() {}
  unobserve() {}
  disconnect() {}
} as unknown as typeof ResizeObserver;

const {
  createGlobalVariable,
  updateGlobalVariable,
  deleteGlobalVariable,
  getTask,
  getCluster,
} = vi.hoisted(() => ({
  createGlobalVariable: vi.fn(),
  updateGlobalVariable: vi.fn(),
  deleteGlobalVariable: vi.fn(),
  getTask: vi.fn(),
  getCluster: vi.fn(),
}));

vi.mock('next-intl', () => ({
  useTranslations:
    () => (key: string, params?: Record<string, string | number>) => {
      if (params) {
        return `${key}:${JSON.stringify(params)}`;
      }
      return key;
    },
}));

vi.mock('@/hooks/use-auth', () => ({
  useAuth: () => ({user: {id: 1, is_admin: false}}),
}));

vi.mock('@/lib/services', () => ({
  default: {
    sync: {
      createGlobalVariable,
      updateGlobalVariable,
      deleteGlobalVariable,
      getTask,
    },
    cluster: {
      getCluster,
    },
  },
}));

vi.mock('@/lib/toast', () => ({
  toast: {
    success: vi.fn(),
    error: vi.fn(),
  },
}));

describe('GlobalVariableDialog', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('defaults admin create to all 3 environments checked and submits same value cleanly', async () => {
    const onSave = vi.fn().mockResolvedValue(undefined);
    const onOpenChange = vi.fn();

    render(
      <GlobalVariableDialog
        open
        isAdmin
        onOpenChange={onOpenChange}
        variable={null}
        onSave={onSave}
      />,
    );

    expect(screen.getByText('newGlobalVariable')).toBeDefined();
    expect(screen.getByRole('checkbox', {name: 'developmentEnv'})).toBeChecked();
    expect(screen.getByRole('checkbox', {name: 'testEnv'})).toBeChecked();
    expect(screen.getByRole('checkbox', {name: 'production'})).toBeChecked();
    expect(screen.getByText('prodVarWriteNotice')).toBeDefined();
    expect(screen.queryByText('adminOnlyProdVar')).toBeNull();

    fireEvent.change(screen.getByPlaceholderText('variableKeyPlaceholder'), {
      target: {value: 'API_KEY'},
    });
    fireEvent.change(screen.getByPlaceholderText('variableValuePlaceholder'), {
      target: {value: 'xyz-token-789'},
    });
    fireEvent.click(screen.getByText('save'));

    await waitFor(() => {
      expect(onSave).toHaveBeenCalledWith(null, {
        revision: undefined,
        key: 'API_KEY',
        values: [
          {env: 'dev', value: 'xyz-token-789'},
          {env: 'test', value: 'xyz-token-789'},
          {env: 'prod', value: 'xyz-token-789'},
        ],
        convert: false,
        value_type: 'string',
        description: '',
      });
      expect(onOpenChange).toHaveBeenCalledWith(false);
    });
  });

  it('defaults non-admin create to dev + test checked with prod locked and submits only dev/test', async () => {
    const onSave = vi.fn().mockResolvedValue(undefined);

    render(
      <GlobalVariableDialog
        open
        isAdmin={false}
        onOpenChange={vi.fn()}
        variable={null}
        onSave={onSave}
      />,
    );

    expect(screen.getByRole('checkbox', {name: 'developmentEnv'})).toBeChecked();
    expect(screen.getByRole('checkbox', {name: 'testEnv'})).toBeChecked();
    const prodCheckbox = screen.getByRole('checkbox', {name: 'production'});
    expect(prodCheckbox).not.toBeChecked();
    expect(prodCheckbox).toBeDisabled();
    expect(screen.getByText('adminOnlyProdVar')).toBeDefined();

    fireEvent.change(screen.getByPlaceholderText('variableKeyPlaceholder'), {
      target: {value: 'DB_HOST'},
    });
    fireEvent.change(screen.getByPlaceholderText('variableValuePlaceholder'), {
      target: {value: 'db.local'},
    });
    fireEvent.click(screen.getByText('save'));

    await waitFor(() => {
      expect(onSave).toHaveBeenCalledWith(null, {
        revision: undefined,
        key: 'DB_HOST',
        values: [
          {env: 'dev', value: 'db.local'},
          {env: 'test', value: 'db.local'},
        ],
        convert: false,
        value_type: 'string',
        description: '',
      });
    });
  });

  it('switches to secret mode with localized showValue/hideValue toggle and help popover', async () => {
    render(
      <GlobalVariableDialog
        open
        isAdmin
        onOpenChange={vi.fn()}
        variable={null}
        onSave={vi.fn()}
      />,
    );

    fireEvent.click(screen.getByText('typeSecret'));

    expect(screen.queryByText('secretProtectionNotice')).toBeNull();
    const hint = screen.getByTestId('variable-value-secret-hint');
    await act(async () => {
      fireEvent.click(hint);
    });
    expect(await screen.findByText('secretProtectionNotice')).toBeTruthy();

    const secretInput = screen.getByPlaceholderText(
      'secretValueCreatePlaceholder',
    ) as HTMLInputElement;
    expect(secretInput.type).toBe('password');

    const toggle = screen.getByRole('button', {name: 'showValue'});
    expect(toggle.getAttribute('tabindex')).toBeNull();
    fireEvent.click(toggle);
    expect(secretInput.type).toBe('text');
    expect(screen.getByRole('button', {name: 'hideValue'})).toBeDefined();
  });

  it('renders inline validation error instead of toast and guards close while submitting', async () => {
    let resolveSave!: () => void;
    const onSave = vi.fn(
      () =>
        new Promise<void>((resolve) => {
          resolveSave = resolve;
        }),
    );
    const onOpenChange = vi.fn();

    render(
      <GlobalVariableDialog
        open
        isAdmin
        onOpenChange={onOpenChange}
        variable={null}
        onSave={onSave}
      />,
    );

    fireEvent.click(screen.getByText('save'));
    expect(screen.getByRole('alert')).toHaveTextContent('variableKeyRequired');
    expect(toast.error).not.toHaveBeenCalled();

    fireEvent.change(screen.getByPlaceholderText('variableKeyPlaceholder'), {
      target: {value: 'SLOW_KEY'},
    });
    fireEvent.change(screen.getByPlaceholderText('variableValuePlaceholder'), {
      target: {value: 'val'},
    });
    fireEvent.click(screen.getByText('save'));

    await waitFor(() => expect(onSave).toHaveBeenCalledTimes(1));
    fireEvent.click(screen.getByRole('button', {name: 'cancel'}));
    expect(onOpenChange).not.toHaveBeenCalled();

    await act(async () => {
      resolveSave();
    });
    await waitFor(() => expect(onOpenChange).toHaveBeenCalledWith(false));
  });

  it('retains unchanged secret values when admin edits environments together', async () => {
    const onSave = vi.fn().mockResolvedValue(undefined);
    const row: SyncGlobalVariable = {
      id: 1,
      key: 'PASS',
      env: 'dev',
      value: '******',
      value_type: 'secret',
      revision: '1',
      created_by: 1,
      description: '',
      created_at: '',
      updated_at: '',
    };
    const variable = {...row, rows: [row, {...row, id: 2, env: 'prod'}]};

    render(
      <GlobalVariableDialog
        open
        isAdmin
        onOpenChange={vi.fn()}
        variable={variable}
        onSave={onSave}
      />,
    );

    expect(screen.getByText('secretEditNotice')).toBeDefined();
    const inputs = screen.getAllByPlaceholderText('secretValueEditPlaceholder');
    expect(inputs).toHaveLength(2);
    fireEvent.change(inputs[0], {target: {value: 'changed'}});
    fireEvent.click(screen.getByText('save'));

    await waitFor(() =>
      expect(onSave).toHaveBeenCalledWith(
        variable,
        expect.objectContaining({
          revision: '1',
          convert: false,
          values: [{env: 'dev', value: 'changed'}, {env: 'prod'}],
        }),
      ),
    );
  });

  it('routes non-admin dev/test edits through single-row endpoints when key already has a prod row', async () => {
    const onSave = vi.fn();
    const onSaved = vi.fn();
    const onOpenChange = vi.fn();
    createGlobalVariable.mockResolvedValue({id: 3, key: 'DB_URL', env: 'test'});
    updateGlobalVariable.mockResolvedValue({id: 1, key: 'DB_URL', env: 'dev'});

    const devRow: SyncGlobalVariable = {
      id: 1,
      key: 'DB_URL',
      env: 'dev',
      value: 'jdbc:dev',
      value_type: 'string',
      revision: '1-1.2-1.',
      created_by: 99,
      description: 'Shared DB',
      created_at: '',
      updated_at: '',
    };
    const prodRow: SyncGlobalVariable = {
      ...devRow,
      id: 2,
      env: 'prod',
      value: 'jdbc:prod',
      created_by: 1,
    };
    const variable = {...devRow, rows: [devRow, prodRow]};

    render(
      <GlobalVariableDialog
        open
        isAdmin={false}
        onOpenChange={onOpenChange}
        onSaved={onSaved}
        variable={variable}
        onSave={onSave}
      />,
    );

    expect(screen.getByRole('checkbox', {name: 'production'})).toBeChecked();
    expect(screen.getByRole('checkbox', {name: 'production'})).toBeDisabled();

    fireEvent.change(screen.getByRole('textbox', {name: 'developmentEnv'}), {
      target: {value: 'jdbc:dev-v2'},
    });
    fireEvent.click(screen.getByRole('checkbox', {name: 'testEnv'}));
    fireEvent.change(screen.getByRole('textbox', {name: 'testEnv'}), {
      target: {value: 'jdbc:test'},
    });
    fireEvent.click(screen.getByText('save'));

    await waitFor(() => {
      expect(updateGlobalVariable).toHaveBeenCalledWith(1, {
        env: 'dev',
        key: 'DB_URL',
        value: 'jdbc:dev-v2',
        value_type: 'string',
        description: 'Shared DB',
      });
      expect(createGlobalVariable).toHaveBeenCalledWith({
        env: 'test',
        key: 'DB_URL',
        value: 'jdbc:test',
        value_type: 'string',
        description: 'Shared DB',
      });
      expect(onSave).not.toHaveBeenCalled();
      expect(onSaved).toHaveBeenCalledTimes(1);
      expect(onOpenChange).toHaveBeenCalledWith(false);
    });
  });

  it('deletes unchecked dev row via single-row endpoint when non-admin edits key with prod row', async () => {
    const onSave = vi.fn();
    deleteGlobalVariable.mockResolvedValue({deleted: true});

    const devRow: SyncGlobalVariable = {
      id: 10,
      key: 'REDIS_HOST',
      env: 'dev',
      value: 'dev.redis',
      value_type: 'string',
      created_by: 2,
      description: '',
      created_at: '',
      updated_at: '',
    };
    const prodRow: SyncGlobalVariable = {
      ...devRow,
      id: 11,
      env: 'prod',
      value: 'prod.redis',
    };
    const variable = {...devRow, rows: [devRow, prodRow]};

    render(
      <GlobalVariableDialog
        open
        isAdmin={false}
        onOpenChange={vi.fn()}
        variable={variable}
        onSave={onSave}
      />,
    );

    fireEvent.click(screen.getByRole('checkbox', {name: 'developmentEnv'}));
    fireEvent.click(screen.getByText('save'));
    expect(screen.getByRole('alert')).toHaveTextContent('confirmValues');

    fireEvent.click(screen.getByRole('checkbox', {name: 'confirmReplace'}));
    fireEvent.click(screen.getByText('save'));

    await waitFor(() => {
      expect(deleteGlobalVariable).toHaveBeenCalledWith(10);
      expect(onSave).not.toHaveBeenCalled();
    });
  });

  it('allows admin to resolve legacy needs_resolution rows into explicit envs with convert=true', async () => {
    const onSave = vi.fn().mockResolvedValue(undefined);
    const legacy: SyncGlobalVariable = {
      id: 7,
      key: 'LEGACY_HOST',
      env: '',
      needs_resolution: true,
      value: 'legacy.host',
      value_type: 'string',
      revision: '7-1.',
      created_by: 1,
      created_by_name: 'Admin',
      description: '',
      created_at: '',
      updated_at: '',
    };

    render(
      <GlobalVariableDialog
        open
        isAdmin
        onOpenChange={vi.fn()}
        variable={legacy}
        onSave={onSave}
      />,
    );

    expect(screen.getByText('needsResolutionHint')).toBeDefined();
    fireEvent.click(screen.getByRole('checkbox', {name: 'confirmReplace'}));
    fireEvent.click(screen.getByText('save'));

    await waitFor(() => {
      expect(onSave).toHaveBeenCalledWith(
        legacy,
        expect.objectContaining({
          key: 'LEGACY_HOST',
          convert: true,
          values: [
            {env: 'dev', value: 'legacy.host'},
            {env: 'test', value: 'legacy.host'},
            {env: 'prod', value: 'legacy.host'},
          ],
        }),
      );
    });
  });
});

describe('GlobalVariablesSidebarPanel', () => {
  const devVar: SyncGlobalVariable = {
    id: 1,
    key: 'JDBC_URL',
    env: 'dev',
    value: 'jdbc:mysql://localhost:3306/db',
    value_type: 'string',
    description: 'MySQL database address',
    created_by: 99,
    created_by_name: 'Alice Name',
    created_at: '2026-09-13T12:00:00Z',
    updated_at: '2026-09-13T12:00:00Z',
  };
  const secretVar: SyncGlobalVariable = {
    id: 2,
    key: 'DB_PASS',
    env: 'test',
    value: '******',
    value_type: 'secret',
    description: 'MySQL password',
    created_by: 1,
    created_at: '2026-09-13T12:00:00Z',
    updated_at: '2026-09-13T12:00:00Z',
  };
  const mockVariables: SyncGlobalVariable[] = [devVar, secretVar];

  it('defaults to cancellation and deletes single dev/test row only after confirmation', async () => {
    const remove = vi.fn();
    render(
      <GlobalVariablesSidebarPanel
        variables={mockVariables}
        isAdmin={false}
        currentUserId={1}
        total={2}
        page={1}
        pageSize={8}
        onPageChange={vi.fn()}
        onOpenCreate={vi.fn()}
        onOpenEdit={vi.fn()}
        onDelete={remove}
        onCopyValue={vi.fn()}
        onCopyReference={vi.fn()}
      />,
    );

    const openDelete = async () => {
      const buttons = await screen.findAllByRole('button', {
        name: 'moreActions',
      });
      fireEvent.keyDown(buttons[0], {key: 'Enter'});
      fireEvent.click(await screen.findByRole('menuitem', {name: 'delete'}));
      return screen.findByRole('alertdialog');
    };

    expect(await openDelete()).toHaveTextContent('JDBC_URL');
    const cancel = screen.getByRole('button', {name: 'cancel'});
    await waitFor(() => expect(cancel).toHaveFocus());
    fireEvent.click(cancel);
    expect(remove).not.toHaveBeenCalled();

    await openDelete();
    fireEvent.click(screen.getByRole('button', {name: 'deleteSharedAction'}));
    expect(remove).toHaveBeenCalledExactlyOnceWith(1);
  });

  it('renders 3-env pills, masks secrets, and exposes accessible labels on icon buttons', () => {
    render(
      <GlobalVariablesSidebarPanel
        variables={mockVariables}
        total={2}
        page={1}
        pageSize={8}
        onPageChange={vi.fn()}
        onOpenCreate={vi.fn()}
        onOpenEdit={vi.fn()}
        onDelete={vi.fn()}
        onCopyValue={vi.fn()}
        onCopyReference={vi.fn()}
      />,
    );

    expect(screen.getByText('{{JDBC_URL}}')).toBeDefined();
    expect(screen.getByText('jdbc:mysql://localhost:3306/db')).toBeDefined();
    expect(screen.getByText('stringTypeBadge')).toBeDefined();

    expect(screen.getByText('{{DB_PASS}}')).toBeDefined();
    expect(screen.getByText('••••••••')).toBeDefined();
    expect(screen.getByText('secretMaskedBadge')).toBeDefined();
    expect(screen.getByText('Alice Name')).toBeDefined();
    expect(screen.getAllByText('creatorNotRecorded').length).toBeGreaterThan(0);

    expect(screen.getAllByRole('button', {name: 'edit'})).toHaveLength(2);
    expect(screen.getAllByRole('button', {name: 'delete'})).toHaveLength(2);
    expect(screen.getByRole('button', {name: 'copyValue'})).toBeDefined();
    expect(screen.getByRole('button', {name: 'copyReference'})).toBeDefined();
    expect(screen.queryByRole('button', {name: 'needsResolutionFilter'})).toBeNull();
  });

  it('applies Scheme A locks for prod-only, mixed dev+prod, and legacy needs_resolution rows', () => {
    const onOpenEdit = vi.fn();
    const prodOnly: SyncGlobalVariable = {
      id: 10,
      key: 'PROD_ONLY',
      env: 'prod',
      value: 'prod-val',
      value_type: 'string',
      created_by: 1,
      description: '',
      created_at: '',
      updated_at: '',
    };
    const devAndProd: SyncGlobalVariable = {
      id: 11,
      key: 'MIXED_KEY',
      env: 'dev',
      value: 'dev-val',
      value_type: 'string',
      created_by: 1,
      description: '',
      created_at: '',
      updated_at: '',
      rows: [
        {
          id: 11,
          key: 'MIXED_KEY',
          env: 'dev',
          value: 'dev-val',
          value_type: 'string',
          created_by: 1,
          description: '',
          created_at: '',
          updated_at: '',
        },
        {
          id: 12,
          key: 'MIXED_KEY',
          env: 'prod',
          value: 'prod-val',
          value_type: 'string',
          created_by: 1,
          description: '',
          created_at: '',
          updated_at: '',
        },
      ],
    };
    const legacyRow: SyncGlobalVariable = {
      id: 13,
      key: 'OLD_COMMON',
      env: '',
      needs_resolution: true,
      value: 'old',
      value_type: 'string',
      created_by: 1,
      description: '',
      created_at: '',
      updated_at: '',
    };

    render(
      <GlobalVariablesSidebarPanel
        variables={[prodOnly, devAndProd, legacyRow]}
        isAdmin={false}
        total={3}
        page={1}
        pageSize={8}
        onPageChange={vi.fn()}
        onOpenCreate={vi.fn()}
        onOpenEdit={onOpenEdit}
        onDelete={vi.fn()}
        onCopyValue={vi.fn()}
        onCopyReference={vi.fn()}
      />,
    );

    const needsPill = screen.getByRole('button', {
      name: 'needsResolutionFilter',
    });
    expect(needsPill).toBeDefined();

    const prodLockedBtn = screen.getByRole('button', {
      name: 'adminOnlyProdVar',
    });
    expect(prodLockedBtn).toBeDisabled();
    expect(prodLockedBtn.parentElement?.getAttribute('tabindex')).toBe('0');

    const legacyLockedBtn = screen.getByRole('button', {
      name: 'needsResolutionHint',
    });
    expect(legacyLockedBtn).toBeDisabled();
    expect(legacyLockedBtn.parentElement?.getAttribute('tabindex')).toBe('0');

    const editBtn = screen.getByRole('button', {name: 'edit'});
    fireEvent.click(editBtn);
    expect(onOpenEdit).toHaveBeenCalledWith(devAndProd);

    fireEvent.click(needsPill);
    expect(screen.getByText('{{OLD_COMMON}}')).toBeDefined();
    expect(screen.queryByText('{{PROD_ONLY}}')).toBeNull();
    expect(screen.queryByText('{{MIXED_KEY}}')).toBeNull();
  });

  it('filters by env segment and search query, and resets via clearFilters', () => {
    render(
      <GlobalVariablesSidebarPanel
        variables={mockVariables}
        total={2}
        page={1}
        pageSize={8}
        onPageChange={vi.fn()}
        onOpenCreate={vi.fn()}
        onOpenEdit={vi.fn()}
        onDelete={vi.fn()}
        onCopyValue={vi.fn()}
        onCopyReference={vi.fn()}
      />,
    );

    fireEvent.click(screen.getByRole('button', {name: 'production'}));
    expect(screen.getByText('noMatchingVariables')).toBeDefined();
    fireEvent.click(screen.getByRole('button', {name: 'clearFilters'}));

    expect(screen.getByText('{{JDBC_URL}}')).toBeDefined();
    expect(screen.getByText('{{DB_PASS}}')).toBeDefined();

    const searchInput = screen.getByPlaceholderText('searchVariables');
    fireEvent.change(searchInput, {target: {value: 'NO_SUCH_KEY'}});
    expect(screen.getByText('noMatchingVariables')).toBeDefined();

    fireEvent.click(screen.getByRole('button', {name: 'clearFilters'}));
    expect(screen.getByText('{{JDBC_URL}}')).toBeDefined();
  });

  it('triggers onCopyReference when clicking reference badge', () => {
    const onCopyReference = vi.fn();

    render(
      <GlobalVariablesSidebarPanel
        variables={mockVariables}
        total={2}
        page={1}
        pageSize={8}
        onPageChange={vi.fn()}
        onOpenCreate={vi.fn()}
        onOpenEdit={vi.fn()}
        onDelete={vi.fn()}
        onCopyValue={vi.fn()}
        onCopyReference={onCopyReference}
      />,
    );

    fireEvent.click(screen.getByText('{{JDBC_URL}}'));
    expect(onCopyReference).toHaveBeenCalledWith('JDBC_URL');
  });

  it('displays and filters built-in time variables with accessible icon labels', () => {
    const onCopyReference = vi.fn();
    render(
      <GlobalVariablesSidebarPanel
        variables={mockVariables}
        total={2}
        page={1}
        pageSize={8}
        defaultTab='time'
        onPageChange={vi.fn()}
        onOpenCreate={vi.fn()}
        onOpenEdit={vi.fn()}
        onDelete={vi.fn()}
        onCopyValue={vi.fn()}
        onCopyReference={onCopyReference}
      />,
    );

    expect(screen.getByText('{{system.biz.curdate}}')).toBeDefined();
    expect(screen.getAllByRole('button', {name: 'copySyntax'}).length).toBeGreaterThan(0);

    fireEvent.click(screen.getByText('{{system.biz.curdate}}'));
    expect(onCopyReference).toHaveBeenCalledWith('system.biz.curdate');

    const timeSearchInput = screen.getByPlaceholderText('searchTimeVariables');
    fireEvent.change(timeSearchInput, {target: {value: 'month_first_day'}});

    expect(screen.getByText('{{month_first_day(yyyy-MM-dd,0)}}')).toBeDefined();
    expect(screen.queryByText('{{system.biz.curdate}}')).toBeNull();
  });
});

describe('useProductionConfirmation', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('falls through zero cluster_id to submit_spec.cluster_id instead of skipping production check', async () => {
    getCluster.mockResolvedValue({
      id: 55,
      name: 'ProdCluster',
      environment: 'prod',
    });

    function Harness({job}: {job: SyncJobSummary}) {
      const {dialog, confirmJobs} = useProductionConfirmation();
      return (
        <>
          <button
            type='button'
            onClick={() => {
              void confirmJobs('stop', [job]);
            }}
          >
            trigger
          </button>
          {dialog}
        </>
      );
    }

    const job: SyncJobSummary = {
      id: 99,
      task_id: 12,
      task_version: 4,
      cluster_id: 0,
      run_type: 'run',
      platform_job_id: '99',
      engine_job_id: 'engine-99',
      error_message: '',
      status: 'running',
      result_preview: {},
      submit_spec: {cluster_id: 55},
      created_by: 1,
      created_at: '',
      updated_at: '',
    };

    render(<Harness job={job} />);
    fireEvent.click(screen.getByRole('button', {name: 'trigger'}));

    const dialog = await screen.findByRole('alertdialog');
    expect(getCluster).toHaveBeenCalledWith(55);
    expect(dialog).toHaveTextContent('ProdCluster · production · #99 · v4');
  });
});
