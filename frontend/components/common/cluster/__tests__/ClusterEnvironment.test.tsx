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
import {afterEach, describe, expect, it, vi} from 'vitest';
import {cleanup, fireEvent, render, screen} from '@testing-library/react';
import {
  EnvironmentBadge,
  EnvironmentFilterSelect,
  EnvironmentPicker,
  environmentLabelKey,
  normalizeEnvironment,
} from '../ClusterEnvironment';

vi.mock('next-intl', () => ({
  useTranslations: () => (key: string) => key,
}));

vi.mock('@/components/arc/select/select', () => ({
  Select: ({
    label,
    'aria-label': ariaLabel,
    description,
    value,
    disabled,
    onValueChange,
    options,
  }: {
    label?: string;
    'aria-label'?: string;
    description?: string;
    value?: string;
    disabled?: boolean;
    onValueChange?: (next: string) => void;
    options: Array<{value: string; label: string; disabled?: boolean}>;
  }) => (
    <div>
      <label>
        <span>{label}</span>
        <select
          aria-label={ariaLabel}
          value={value}
          disabled={disabled}
          onChange={(event) => onValueChange?.(event.target.value)}
        >
          {options.map((option) => (
            <option
              key={option.value}
              value={option.value}
              disabled={option.disabled}
            >
              {option.label}
            </option>
          ))}
        </select>
      </label>
      {description ? <span data-testid='env-desc'>{description}</span> : null}
    </div>
  ),
}));

vi.mock('@/components/common/DisabledReasonTooltip', () => ({
  DisabledReasonTooltip: ({
    reason,
    children,
  }: {
    reason?: string | null;
    children: React.ReactElement;
  }) => (
    <div data-testid='disabled-reason-tooltip' data-reason={reason ?? ''}>
      {children}
    </div>
  ),
}));

afterEach(() => {
  cleanup();
});

describe('ClusterEnvironment helpers and primitives', () => {
  it('normalizes environment aliases, casing, and whitespace', () => {
    expect(normalizeEnvironment(' DEV ')).toBe('dev');
    expect(normalizeEnvironment('development')).toBe('dev');
    expect(normalizeEnvironment('开发')).toBe('dev');
    expect(normalizeEnvironment('Testing')).toBe('test');
    expect(normalizeEnvironment('测试环境')).toBe('test');
    expect(normalizeEnvironment('PRODUCTION')).toBe('prod');
    expect(normalizeEnvironment('prd')).toBe('prod');
    expect(normalizeEnvironment('生产')).toBe('prod');
    expect(normalizeEnvironment('')).toBe('');
    expect(normalizeEnvironment('staging')).toBe('');

    expect(environmentLabelKey('development')).toBe('developmentEnv');
    expect(environmentLabelKey('testing')).toBe('testEnv');
    expect(environmentLabelKey('production')).toBe('production');
    expect(environmentLabelKey('')).toBe('unsetEnv');
  });

  it('renders normalized and unknown non-empty values in EnvironmentBadge', () => {
    const {rerender} = render(<EnvironmentBadge environment='production' />);
    expect(screen.getByText('production')).toBeInTheDocument();

    rerender(<EnvironmentBadge environment='custom-env' />);
    expect(screen.getByText('custom-env')).toBeInTheDocument();

    rerender(<EnvironmentBadge environment='' />);
    expect(screen.getByText('unsetEnv')).toBeInTheDocument();
  });

  it('normalizes initial value, defaults empty to dev, omits unset, and enforces Scheme A allowProduction=false', () => {
    const onChange = vi.fn();
    const {rerender} = render(
      <EnvironmentPicker
        value='DEVELOPMENT'
        onChange={onChange}
        allowProduction={false}
      />,
    );

    const select = screen.getByLabelText(
      /clusterEnvironment/,
    ) as HTMLSelectElement;
    expect(Array.from(select.options).map((opt) => opt.value)).toEqual([
      'dev',
      'test',
      'prod',
    ]);
    expect(select.value).toBe('dev');
    const prodOption = Array.from(select.options).find(
      (opt) => opt.value === 'prod',
    );
    expect(prodOption?.disabled).toBe(true);
    expect(screen.getByTestId('env-desc')).toHaveTextContent(
      'onlyAdminCanSetProd',
    );

    fireEvent.change(select, {target: {value: 'test'}});
    expect(onChange).toHaveBeenCalledWith('test');

    rerender(
      <EnvironmentPicker
        value=''
        onChange={onChange}
        allowProduction
      />,
    );
    expect(
      (screen.getByLabelText(/clusterEnvironment/) as HTMLSelectElement).value,
    ).toBe('dev');

    rerender(
      <EnvironmentPicker
        value='staging'
        onChange={onChange}
        allowProduction
      />,
    );
    expect(
      (screen.getByLabelText(/clusterEnvironment/) as HTMLSelectElement).value,
    ).toBe('dev');
  });

  it('defaults EnvironmentFilterSelect includeUnset to false with 4 clean options', () => {
    render(
      <EnvironmentFilterSelect value='all' onValueChange={vi.fn()} />,
    );

    const select = screen.getByLabelText(/variableEnv/) as HTMLSelectElement;
    expect(Array.from(select.options).map((opt) => opt.value)).toEqual([
      'all',
      'prod',
      'test',
      'dev',
    ]);
  });

  it('wraps disabled EnvironmentPicker with DisabledReasonTooltip', () => {
    render(
      <EnvironmentPicker
        value='prod'
        onChange={vi.fn()}
        disabled
        disabledReason='admin only'
      />,
    );

    const wrapper = screen.getByTestId('disabled-reason-tooltip');
    expect(wrapper).toHaveAttribute('data-reason', 'admin only');
    const select = screen.getByLabelText(
      /clusterEnvironment/,
    ) as HTMLSelectElement;
    expect(select).toBeDisabled();
  });
});
