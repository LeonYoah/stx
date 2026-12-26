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

import {fireEvent, render, screen, waitFor, within} from '@testing-library/react';
import {NextIntlClientProvider} from 'next-intl';
import {beforeEach, describe, expect, it, vi} from 'vitest';
import zh from '@/lib/i18n/locales/zh.json';
import {CommandStatus, type CommandLogInfo} from '@/lib/services/audit/types';
import {CommandMain} from '../CommandMain';

const getCommandLogsSafe = vi.hoisted(() => vi.fn());
const mockReplace = vi.hoisted(() => vi.fn());
const mockSearchParams = vi.hoisted(() => ({
  current: new URLSearchParams(),
}));

vi.mock('next/navigation', () => ({
  useRouter: () => ({replace: mockReplace}),
  usePathname: () => '/audit/commands',
  useSearchParams: () => mockSearchParams.current,
}));

vi.mock('@/lib/services', () => ({
  default: {
    audit: {
      getCommandLogsSafe,
      getCommandLogSafe: vi.fn(),
    },
  },
}));

vi.mock('@/components/common/admin/retention/RetentionToolbarButton', () => ({
  RetentionToolbarButton: () => null,
}));

vi.mock('@/components/arc/select/select', () => ({
  Select: ({
    'aria-label': ariaLabel,
    'data-testid': dataTestId,
    value,
    onValueChange,
    options,
  }: {
    'aria-label'?: string;
    'data-testid'?: string;
    value?: string;
    onValueChange?: (v: string) => void;
    options: {value: string; label: string}[];
  }) => (
    <select
      aria-label={ariaLabel}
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
  SoftChip: ({
    children,
    className,
  }: {
    children: React.ReactNode;
    className?: string;
  }) => (
    <span data-testid='soft-chip' className={className}>
      {children}
    </span>
  ),
}));

const sampleCommand: CommandLogInfo = {
  id: 101,
  command_id: 'cmd-abc-101',
  agent_id: 'agent-1',
  host_id: 5,
  host_environment: 'prod',
  command_type: 'START',
  parameters: null,
  status: CommandStatus.SUCCESS,
  progress: 100,
  output: '',
  error: '',
  started_at: '2026-12-20T08:00:00Z',
  finished_at: '2026-12-20T08:00:12Z',
  created_at: '2026-12-20T08:00:00Z',
  created_by: 1,
};

describe('CommandMain', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockSearchParams.current = new URLSearchParams();
    getCommandLogsSafe.mockResolvedValue({
      success: true,
      data: {commands: [sampleCommand], total: 1},
    });
  });

  it('wires URL environment param, renders EnvironmentBadge and accessible view button, and clears env filter', async () => {
    mockSearchParams.current = new URLSearchParams('environment=prod');

    render(
      <NextIntlClientProvider locale='zh' messages={zh} timeZone='UTC'>
        <CommandMain />
      </NextIntlClientProvider>,
    );

    await waitFor(() =>
      expect(getCommandLogsSafe).toHaveBeenCalledWith(
        expect.objectContaining({current: 1, environment: 'prod'}),
      ),
    );

    const row = await screen.findByTestId('command-row-101');
    expect(within(row).getByTestId('soft-chip')).toHaveTextContent('生产');
    expect(
      within(row).getByRole('button', {name: zh.common.view}),
    ).toBeInTheDocument();

    fireEvent.change(screen.getByTestId('command-env-filter'), {
      target: {value: 'dev'},
    });
    expect(mockReplace).toHaveBeenCalledWith('/audit/commands?environment=dev', {
      scroll: false,
    });
    await waitFor(() =>
      expect(getCommandLogsSafe).toHaveBeenLastCalledWith(
        expect.objectContaining({current: 1, environment: 'dev'}),
      ),
    );

    getCommandLogsSafe.mockResolvedValueOnce({
      success: true,
      data: {commands: [], total: 0},
    });
    fireEvent.click(screen.getByRole('button', {name: zh.common.clearFilters}));
    expect(mockReplace).toHaveBeenCalledWith('/audit/commands', {
      scroll: false,
    });
  });

  it('shows env-specific empty copy when filtered command list is empty', async () => {
    mockSearchParams.current = new URLSearchParams('environment=test');
    getCommandLogsSafe.mockResolvedValue({
      success: true,
      data: {commands: [], total: 0},
    });

    render(
      <NextIntlClientProvider locale='zh' messages={zh} timeZone='UTC'>
        <CommandMain />
      </NextIntlClientProvider>,
    );

    expect(
      await screen.findByText(zh.audit.noCommandsInEnv),
    ).toBeInTheDocument();
  });
});
