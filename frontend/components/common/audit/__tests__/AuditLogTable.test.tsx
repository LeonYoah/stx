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

import {render, screen, within} from '@testing-library/react';
import {NextIntlClientProvider} from 'next-intl';
import {describe, expect, it, vi} from 'vitest';
import zh from '@/lib/i18n/locales/zh.json';
import type {AuditLogInfo} from '@/lib/services/audit/types';
import {AuditLogTable} from '../AuditLogTable';

vi.mock('@/components/common/layout', () => ({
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
  TruncatedText: ({
    text,
    tooltip,
  }: {
    text: string;
    tooltip?: React.ReactNode;
  }) => (
    <span data-testid='truncated-text'>
      <span>{text}</span>
      {tooltip ? <span data-testid='tooltip-preview'>{tooltip}</span> : null}
    </span>
  ),
}));

const sampleLogs: AuditLogInfo[] = [
  {
    id: 1,
    user_id: 10,
    username: 'alice',
    action: 'update',
    resource_type: 'cluster',
    resource_id: '42',
    resource_name: 'prod-east',
    environment: 'prod',
    details: null,
    ip_address: '10.0.0.1',
    user_agent: 'Mozilla',
    created_at: '2026-12-20T08:00:00Z',
  },
  {
    id: 2,
    user_id: 10,
    username: 'alice',
    action: 'create',
    resource_type: 'user',
    resource_id: '7',
    resource_name: 'bob',
    details: null,
    ip_address: '10.0.0.2',
    user_agent: 'Mozilla',
    created_at: '2026-12-20T08:05:00Z',
  },
];

describe('AuditLogTable', () => {
  it('keeps 9 header columns, renders EnvironmentBadge inline beside resourceName, and localizes tooltips', () => {
    const {container} = render(
      <NextIntlClientProvider locale='zh' messages={zh} timeZone='UTC'>
        <AuditLogTable logs={sampleLogs} />
      </NextIntlClientProvider>,
    );

    const header = container.querySelector('[aria-hidden]');
    expect(header?.querySelectorAll('span')).toHaveLength(9);

    const prodRow = screen.getByTestId('audit-row-1');
    expect(within(prodRow).getByText('prod-east')).toBeInTheDocument();
    expect(within(prodRow).getByTestId('soft-chip')).toHaveTextContent('生产');

    const tooltip = within(prodRow).getByTestId('tooltip-preview');
    expect(tooltip.textContent).toContain('ID：42');
    expect(tooltip.textContent).toContain('名称：prod-east');
    expect(tooltip.textContent).not.toContain('Name:');

    const userRow = screen.getByTestId('audit-row-2');
    expect(within(userRow).queryByTestId('soft-chip')).toBeNull();
  });
});
