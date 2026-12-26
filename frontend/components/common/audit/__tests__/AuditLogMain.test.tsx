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
import {AuditLogMain} from '../AuditLogMain';

const getAuditLogsSafe = vi.hoisted(() => vi.fn());
const mockPatchFilters = vi.hoisted(() => vi.fn());
const mockResetFilters = vi.hoisted(() => vi.fn());
const currentFilters = vi.hoisted(() => ({
  current: {
    username: '',
    source: 'all',
    actionGroup: 'all',
    resourceType: 'all',
    environment: 'all',
    startDate: '',
    endDate: '',
  },
}));

vi.mock('@/lib/services', () => ({
  default: {
    audit: {
      getAuditLogsSafe,
    },
  },
}));

vi.mock('@/components/common/admin/retention/RetentionToolbarButton', () => ({
  RetentionToolbarButton: () => null,
}));

vi.mock('@/lib/hooks/use-server-list-query', () => ({
  useServerListQuery: () => ({
    page: 1,
    pageSize: 20,
    filters: currentFilters.current,
    setPage: vi.fn(),
    setPageSize: vi.fn(),
    patchFilters: mockPatchFilters,
    resetFilters: mockResetFilters,
  }),
}));

vi.mock('@/components/arc/select/select', () => ({
  Select: ({
    label,
    'aria-label': ariaLabel,
    'data-testid': dataTestId,
    value,
    onValueChange,
    options,
  }: {
    label?: string;
    'aria-label'?: string;
    'data-testid'?: string;
    value?: string;
    onValueChange?: (v: string) => void;
    options: {value: string; label: string}[];
  }) => (
    <select
      aria-label={label ?? ariaLabel}
      data-testid={dataTestId}
      value={value}
      onChange={(e) => onValueChange?.(e.target.value)}
    >
      {options.map((opt) => (
        <option key={opt.value} value={opt.value}>
          {opt.label}
        </option>
      ))}
    </select>
  ),
}));

vi.mock('@/components/common/layout', () => ({
  ArcDateRangePicker: () => <div data-testid='date-picker-stub' />,
  WorkspaceHeader: ({
    title,
    actions,
  }: {
    title: string;
    actions?: React.ReactNode;
  }) => (
    <div>
      <h1>{title}</h1>
      <div>{actions}</div>
    </div>
  ),
  TableCard: ({
    hasData,
    empty,
    children,
  }: {
    hasData: boolean;
    empty: React.ReactNode;
    children: React.ReactNode;
  }) => <div data-testid='table-card'>{hasData ? children : empty}</div>,
}));

vi.mock('../AuditLogTable', () => ({
  AuditLogTable: () => <div data-testid='audit-table-stub' />,
}));

vi.mock('../AuditTraceSheet', () => ({
  AuditTraceSheet: () => null,
}));

describe('AuditLogMain', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    currentFilters.current = {
      username: '',
      source: 'all',
      actionGroup: 'all',
      resourceType: 'all',
      environment: 'all',
      startDate: '',
      endDate: '',
    };
    getAuditLogsSafe.mockResolvedValue({
      success: true,
      data: {logs: [], total: 0},
    });
  });

  it('includes sync_shared_variable and sync_scheduler_connection in the resource type filter', async () => {
    render(
      <NextIntlClientProvider locale='zh' messages={zh} timeZone='UTC'>
        <AuditLogMain />
      </NextIntlClientProvider>,
    );

    const select = await screen.findByLabelText(zh.audit.resourceType);
    const values = Array.from(select.querySelectorAll('option')).map(
      (opt) => opt.value,
    );
    expect(values).toContain('sync_shared_variable');
    expect(values).toContain('sync_scheduler_connection');

    fireEvent.change(select, {target: {value: 'sync_shared_variable'}});
    expect(mockPatchFilters).toHaveBeenCalledWith({
      resourceType: 'sync_shared_variable',
    });
  });

  it('shows the dedicated empty-state hint when no filters are active', async () => {
    render(
      <NextIntlClientProvider locale='zh' messages={zh} timeZone='UTC'>
        <AuditLogMain />
      </NextIntlClientProvider>,
    );

    await waitFor(() => expect(getAuditLogsSafe).toHaveBeenCalled());
    expect(screen.getByText(zh.audit.noAuditLogsHint)).toBeInTheDocument();
  });

  it('shows the active filter summary in an aria-live region when filtered results are empty', async () => {
    currentFilters.current = {
      username: 'alice',
      source: 'all',
      actionGroup: 'all',
      resourceType: 'sync_scheduler_connection',
      environment: 'all',
      startDate: '',
      endDate: '',
    };

    render(
      <NextIntlClientProvider locale='zh' messages={zh} timeZone='UTC'>
        <AuditLogMain />
      </NextIntlClientProvider>,
    );

    await waitFor(() => expect(getAuditLogsSafe).toHaveBeenCalled());
    const live = screen
      .getByText(/alice.*调度器连接/)
      .closest('[aria-live="polite"]');
    expect(live).toBeTruthy();
    expect(live?.textContent).toContain(zh.common.noMatchingData);
  });

  it('wires the environment filter to getAuditLogsSafe and shows env-specific empty copy', async () => {
    currentFilters.current = {
      username: '',
      source: 'all',
      actionGroup: 'all',
      resourceType: 'all',
      environment: 'prod',
      startDate: '',
      endDate: '',
    };

    render(
      <NextIntlClientProvider locale='zh' messages={zh} timeZone='UTC'>
        <AuditLogMain />
      </NextIntlClientProvider>,
    );

    await waitFor(() =>
      expect(getAuditLogsSafe).toHaveBeenCalledWith(
        expect.objectContaining({environment: 'prod'}),
      ),
    );
    expect(screen.getByText(/当前环境下没有匹配的审计日志/)).toBeInTheDocument();

    fireEvent.change(screen.getByTestId('audit-env-filter'), {
      target: {value: 'dev'},
    });
    expect(mockPatchFilters).toHaveBeenCalledWith({environment: 'dev'});
  });
});
