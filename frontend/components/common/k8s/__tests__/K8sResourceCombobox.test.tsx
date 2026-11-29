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

import {useState} from 'react';
import {fireEvent, render, screen} from '@testing-library/react';
import {NextIntlClientProvider} from 'next-intl';
import {describe, expect, it, vi} from 'vitest';
import zh from '@/lib/i18n/locales/zh.json';
import {K8sResourceCombobox} from '../K8sResourceCombobox';

function wrap(ui: React.ReactElement) {
  return render(
    <NextIntlClientProvider locale='zh' messages={zh}>
      {ui}
    </NextIntlClientProvider>,
  );
}

describe('K8sResourceCombobox', () => {
  it('supports single-select filtering, empty option selection, and free custom typing', () => {
    const onChange = vi.fn();
    function Harness() {
      const [val, setVal] = useState('team-cm-a');
      return (
        <K8sResourceCombobox
          mode='single'
          label='引擎核心配置'
          value={val}
          onChange={(next) => {
            setVal(next);
            onChange(next);
          }}
          options={['team-cm-a', 'team-cm-b', 'analytics-cm']}
          emptyOption={{value: '', label: '不引用（默认镜像配置）'}}
          data-testid='cm-combo'
        />
      );
    }

    wrap(<Harness />);
    const input = screen.getByTestId('cm-combo');
    expect(input).toHaveValue('team-cm-a');
    expect(input).toHaveAttribute('role', 'combobox');

    fireEvent.focus(input);
    expect(screen.getByTestId('cm-combo-listbox')).toBeInTheDocument();
    expect(screen.getByRole('option', {name: 'team-cm-a'})).toBeInTheDocument();
    expect(screen.getByRole('option', {name: 'team-cm-b'})).toBeInTheDocument();
    expect(screen.getByRole('option', {name: 'analytics-cm'})).toBeInTheDocument();

    fireEvent.change(input, {target: {value: 'analy'}});
    expect(onChange).toHaveBeenLastCalledWith('analy');
    expect(screen.queryByRole('option', {name: 'team-cm-a'})).toBeNull();
    expect(screen.getByRole('option', {name: 'analytics-cm'})).toBeInTheDocument();
    expect(
      screen.getByRole('option', {name: '使用自定义值: analy'}),
    ).toBeInTheDocument();

    fireEvent.click(screen.getByRole('option', {name: 'analytics-cm'}));
    expect(input).toHaveValue('analytics-cm');
    expect(screen.queryByTestId('cm-combo-listbox')).toBeNull();

    fireEvent.focus(input);
    fireEvent.change(input, {target: {value: 'brand-new-cm'}});
    fireEvent.click(
      screen.getByRole('option', {name: '使用自定义值: brand-new-cm'}),
    );
    expect(input).toHaveValue('brand-new-cm');
    expect(screen.queryByTestId('cm-combo-listbox')).toBeNull();

    fireEvent.focus(input);
    fireEvent.click(
      screen.getByRole('option', {name: '不引用（默认镜像配置）'}),
    );
    expect(input).toHaveValue('');
  });

  it('degrades silently to a plain text input when options are empty (e.g. minimal RBAC)', () => {
    function Harness() {
      const [val, setVal] = useState('');
      return (
        <K8sResourceCombobox
          mode='single'
          label='Checkpoint PVC'
          value={val}
          onChange={setVal}
          options={[]}
          placeholder='seatunnel-checkpoints-pvc'
          data-testid='pvc-combo'
        />
      );
    }

    wrap(<Harness />);
    const input = screen.getByTestId('pvc-combo');
    expect(input).not.toHaveAttribute('role', 'combobox');
    expect(screen.queryByTestId('pvc-combo-toggle')).toBeNull();

    fireEvent.focus(input);
    expect(screen.queryByTestId('pvc-combo-listbox')).toBeNull();

    fireEvent.change(input, {target: {value: 'manual-pvc'}});
    expect(input).toHaveValue('manual-pvc');
    fireEvent.click(screen.getByTestId('pvc-combo-clear'));
    expect(input).toHaveValue('');
  });

  it('supports multiple-select dropdown toggling, Enter custom chip creation, and chip removal', () => {
    const onChange = vi.fn();
    function Harness() {
      const [vals, setVals] = useState<string[]>(['existing-secret']);
      return (
        <K8sResourceCombobox
          mode='multiple'
          label='附加拉取 Secret'
          value={vals}
          onChange={(next) => {
            setVals(next);
            onChange(next);
          }}
          options={['existing-secret', 'harbor-pull', 'ghcr-pull']}
          placeholder='选择或输入 Secret'
          data-testid='multi-secret'
        />
      );
    }

    wrap(<Harness />);
    expect(
      screen.getByTestId('multi-secret-chip-existing-secret'),
    ).toBeInTheDocument();

    const input = screen.getByTestId('multi-secret');
    fireEvent.focus(input);
    fireEvent.change(input, {target: {value: 'harbor'}});
    fireEvent.click(screen.getByRole('option', {name: 'harbor-pull'}));
    expect(onChange).toHaveBeenLastCalledWith([
      'existing-secret',
      'harbor-pull',
    ]);
    expect(
      screen.getByTestId('multi-secret-chip-harbor-pull'),
    ).toBeInTheDocument();

    fireEvent.change(input, {target: {value: 'custom-reg-secret'}});
    fireEvent.keyDown(input, {key: 'Enter'});
    expect(onChange).toHaveBeenLastCalledWith([
      'existing-secret',
      'harbor-pull',
      'custom-reg-secret',
    ]);
    expect(input).toHaveValue('');

    fireEvent.click(screen.getByTestId('multi-secret-remove-harbor-pull'));
    expect(onChange).toHaveBeenLastCalledWith([
      'existing-secret',
      'custom-reg-secret',
    ]);
    expect(screen.queryByTestId('multi-secret-chip-harbor-pull')).toBeNull();
  });

  it('degrades multiple mode gracefully when options are empty and still allows Enter chips', () => {
    function Harness() {
      const [vals, setVals] = useState<string[]>([]);
      return (
        <K8sResourceCombobox
          mode='multiple'
          aria-label='附加拉取 Secret'
          value={vals}
          onChange={setVals}
          options={[]}
          data-testid='multi-empty'
        />
      );
    }

    wrap(<Harness />);
    const input = screen.getByTestId('multi-empty');
    expect(screen.queryByTestId('multi-empty-toggle')).toBeNull();

    fireEvent.change(input, {target: {value: 'reg-a, reg-b'}});
    fireEvent.keyDown(input, {key: 'Enter'});
    expect(screen.getByTestId('multi-empty-chip-reg-a')).toBeInTheDocument();
    expect(screen.getByTestId('multi-empty-chip-reg-b')).toBeInTheDocument();
  });

  it('supports keyboard ArrowDown/Enter/Escape in single mode and Backspace in multiple mode', () => {
    function SingleKeyHarness() {
      const [val, setVal] = useState('');
      return (
        <K8sResourceCombobox
          mode='single'
          label='ServiceAccount'
          value={val}
          onChange={setVal}
          options={['sa-alpha', 'sa-beta']}
          data-testid='key-single'
        />
      );
    }

    const {unmount} = wrap(<SingleKeyHarness />);
    const singleInput = screen.getByTestId('key-single');
    fireEvent.keyDown(singleInput, {key: 'ArrowDown'});
    expect(screen.getByTestId('key-single-listbox')).toBeInTheDocument();
    fireEvent.keyDown(singleInput, {key: 'ArrowDown'});
    fireEvent.keyDown(singleInput, {key: 'Enter'});
    expect(singleInput).toHaveValue('sa-beta');
    expect(screen.queryByTestId('key-single-listbox')).toBeNull();

    fireEvent.focus(singleInput);
    expect(screen.getByTestId('key-single-listbox')).toBeInTheDocument();
    fireEvent.keyDown(singleInput, {key: 'Escape'});
    expect(screen.queryByTestId('key-single-listbox')).toBeNull();
    unmount();

    function MultiKeyHarness() {
      const [vals, setVals] = useState(['pull-a', 'pull-b']);
      return (
        <K8sResourceCombobox
          mode='multiple'
          label='Secrets'
          value={vals}
          onChange={setVals}
          options={['pull-a', 'pull-b', 'pull-c']}
          data-testid='key-multi'
        />
      );
    }

    wrap(<MultiKeyHarness />);
    const multiInput = screen.getByTestId('key-multi');
    fireEvent.keyDown(multiInput, {key: 'Backspace'});
    expect(screen.queryByTestId('key-multi-chip-pull-b')).toBeNull();
    expect(screen.getByTestId('key-multi-chip-pull-a')).toBeInTheDocument();
  });
});
