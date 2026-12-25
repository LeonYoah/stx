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
import {SyncGlobalVariable} from '@/lib/services/sync/types';

globalThis.ResizeObserver ??= class {
  observe() {}
  unobserve() {}
  disconnect() {}
} as unknown as typeof ResizeObserver;

vi.mock('next-intl', () => ({
  useTranslations:
    () => (key: string, params?: Record<string, string | number>) => {
      if (params) {
        return `${key}:${JSON.stringify(params)}`;
      }
      return key;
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

  it('renders create dialog in string mode by default', () => {
    render(
      <GlobalVariableDialog
        open={true}
        onOpenChange={vi.fn()}
        variable={null}
        onSave={vi.fn()}
      />,
    );

    expect(screen.getByText('newGlobalVariable')).toBeDefined();
    expect(screen.getByText('typeString')).toBeDefined();
    expect(screen.getByText('typeSecret')).toBeDefined();
    expect(screen.getByPlaceholderText('variableKeyPlaceholder')).toBeDefined();
  });

  it('switches to secret mode and moves the security notice into a help popover', async () => {
    render(
      <GlobalVariableDialog
        open={true}
        onOpenChange={vi.fn()}
        variable={null}
        onSave={vi.fn()}
      />,
    );

    const secretButton = screen.getByText('typeSecret');
    fireEvent.click(secretButton);

    expect(screen.queryByText('secretProtectionNotice')).toBeNull();
    const hint = screen.getByTestId('variable-value-secret-hint');
    await act(async () => {
      fireEvent.click(hint);
    });
    expect(await screen.findByText('secretProtectionNotice')).toBeTruthy();
    expect(
      screen.getByPlaceholderText('secretValueCreatePlaceholder'),
    ).toBeDefined();
  });

  it('handles edit mode for an existing secret variable with empty input for retention', () => {
    const secretVar: SyncGlobalVariable = {
      id: 1,
      key: 'DB_PASSWORD',
      value: '******',
      value_type: 'secret',
      description: 'Production DB password',
      created_by: 1,
      created_by_name: 'Alice Name',
      created_at: '2026-09-13T12:00:00Z',
      updated_at: '2026-09-13T12:00:00Z',
    };

    render(
      <GlobalVariableDialog
        open={true}
        onOpenChange={vi.fn()}
        variable={secretVar}
        onSave={vi.fn()}
      />,
    );

    expect(screen.getByText('editGlobalVariable')).toBeDefined();
    expect(screen.getByText('secretEditNotice')).toBeDefined();
    const input = screen.getByPlaceholderText(
      'secretValueEditPlaceholder',
    ) as HTMLInputElement;
    expect(input.value).toBe('');
  });

  it('retains unchanged secret values when editing environments together', async () => {
    const onSave = vi.fn();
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
        onOpenChange={vi.fn()}
        variable={variable}
        onSave={onSave}
      />,
    );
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

  it('submits form with correct payload on save', async () => {
    const handleSave = vi.fn().mockResolvedValue(undefined);
    const handleOpenChange = vi.fn();

    render(
      <GlobalVariableDialog
        open={true}
        onOpenChange={handleOpenChange}
        variable={null}
        onSave={handleSave}
      />,
    );

    const keyInput = screen.getByPlaceholderText('variableKeyPlaceholder');
    fireEvent.change(keyInput, {target: {value: 'API_KEY'}});

    const valueInput = screen.getByPlaceholderText('variableValuePlaceholder');
    fireEvent.change(valueInput, {target: {value: 'xyz-token-789'}});

    const saveButton = screen.getByText('save');
    fireEvent.click(saveButton);

    await waitFor(() => {
      expect(handleSave).toHaveBeenCalledWith(null, {
        key: 'API_KEY',
        values: [{env: '', value: 'xyz-token-789'}],
        convert: false,
        value_type: 'string',
        description: '',
      });
      expect(handleOpenChange).toHaveBeenCalledWith(false);
    });
  });
});

describe('GlobalVariablesSidebarPanel', () => {
  const mockVariables: SyncGlobalVariable[] = [
    {
      id: 1,
      key: 'JDBC_URL',
      value: 'jdbc:mysql://localhost:3306/db',
      value_type: 'string',
      description: 'MySQL database address',
      created_by: 1,
      created_by_name: 'Alice Name',
      created_at: '2026-09-13T12:00:00Z',
      updated_at: '2026-09-13T12:00:00Z',
    },
    {
      id: 2,
      key: 'DB_PASS',
      value: '******',
      value_type: 'secret',
      description: 'MySQL password',
      created_by: 1,
      created_at: '2026-09-13T12:00:00Z',
      updated_at: '2026-09-13T12:00:00Z',
    },
  ];

  it('defaults to cancellation and deletes only after confirmation', async () => {
    const remove = vi.fn();
    render(
      <GlobalVariablesSidebarPanel
        variables={mockVariables}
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
      const buttons = await screen.findAllByRole('button', {name: 'moreActions'});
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

  it('renders variables and distinguishes between plain text and secret masking', () => {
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
  });

  it('filters variables by type (secret)', () => {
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

    const secretFilterButton = screen.getByText('filterSecret');
    fireEvent.click(secretFilterButton);

    expect(screen.queryByText('{{JDBC_URL}}')).toBeNull();
    expect(screen.getByText('{{DB_PASS}}')).toBeDefined();
  });

  it('filters variables by search query', () => {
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

    const searchInput = screen.getByPlaceholderText('searchVariables');
    fireEvent.change(searchInput, {target: {value: 'JDBC'}});

    expect(screen.getByText('{{JDBC_URL}}')).toBeDefined();
    expect(screen.queryByText('{{DB_PASS}}')).toBeNull();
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

    const refButton = screen.getByText('{{JDBC_URL}}');
    fireEvent.click(refButton);

    expect(onCopyReference).toHaveBeenCalledWith('JDBC_URL');
  });

  it('switches to time tab and displays built-in time variables', () => {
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

    const timeTabButton = screen.getByText('filterTime');
    fireEvent.click(timeTabButton);

    expect(screen.getByText('{{system.biz.curdate}}')).toBeDefined();
    expect(screen.getByText('builtinSystemBizCurdateDesc')).toBeDefined();

    const timeRefButton = screen.getByText('{{system.biz.curdate}}');
    fireEvent.click(timeRefButton);
    expect(onCopyReference).toHaveBeenCalledWith('system.biz.curdate');
  });

  it('filters built-in time variables by search query', () => {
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
        onCopyReference={vi.fn()}
      />,
    );

    expect(screen.getByText('{{system.biz.curdate}}')).toBeDefined();

    const timeSearchInput = screen.getByPlaceholderText('searchTimeVariables');
    fireEvent.change(timeSearchInput, {target: {value: 'month_first_day'}});

    expect(screen.getByText('{{month_first_day(yyyy-MM-dd,0)}}')).toBeDefined();
    expect(screen.queryByText('{{system.biz.curdate}}')).toBeNull();
  });
});
