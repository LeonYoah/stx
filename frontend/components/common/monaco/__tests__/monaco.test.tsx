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

import {render, screen} from '@testing-library/react';
import {beforeEach, describe, expect, it, vi} from 'vitest';

const loaderConfigSpy = vi.fn();
const useBaseMonacoSpy = vi.fn();

vi.mock('@monaco-editor/react', () => ({
  __esModule: true,
  default: ({value}: {value?: string}) => (
    <div data-testid='mock-monaco-editor'>{value}</div>
  ),
  DiffEditor: ({
    original,
    modified,
  }: {
    original?: string;
    modified?: string;
  }) => (
    <div data-testid='mock-monaco-diff-editor'>
      {original}|{modified}
    </div>
  ),
  loader: {
    config: loaderConfigSpy,
  },
  useMonaco: () => {
    useBaseMonacoSpy();
    return {editor: {}};
  },
}));

describe('shared monaco wrapper', () => {
  beforeEach(() => {
    vi.resetModules();
    loaderConfigSpy.mockClear();
    useBaseMonacoSpy.mockClear();
  });

  it('configures local /monaco/vs loader path once on load', async () => {
    await import('../index');
    await import('../monaco-client');
    expect(loaderConfigSpy).toHaveBeenCalledTimes(1);
    expect(loaderConfigSpy).toHaveBeenCalledWith({
      paths: {
        vs: '/monaco/vs',
      },
    });
  });

  it('configures local loader before delegating useMonaco', async () => {
    const callOrder: string[] = [];
    loaderConfigSpy.mockImplementation(() => {
      callOrder.push('config');
    });
    useBaseMonacoSpy.mockImplementation(() => {
      callOrder.push('useMonaco');
    });

    const {useMonaco} = await import('../index');

    function Probe() {
      const monaco = useMonaco();
      return <div data-testid='has-monaco'>{String(Boolean(monaco))}</div>;
    }

    render(<Probe />);

    expect(screen.getByTestId('has-monaco')).toHaveTextContent('true');
    expect(callOrder).toEqual(['config', 'useMonaco']);
  });

  it('exports MonacoEditor and MonacoDiffEditor backed by monaco-client', async () => {
    const {default: ClientEditor, DiffEditor: ClientDiffEditor} =
      await import('../monaco-client');
    const {MonacoEditor, MonacoDiffEditor} = await import('../index');

    expect(MonacoEditor).toBeDefined();
    expect(MonacoDiffEditor).toBeDefined();
    expect(loaderConfigSpy).toHaveBeenCalledWith({
      paths: {
        vs: '/monaco/vs',
      },
    });

    render(
      <div>
        <ClientEditor value='source {}' />
        <ClientDiffEditor original='old' modified='new' />
      </div>,
    );

    expect(screen.getByTestId('mock-monaco-editor')).toHaveTextContent(
      'source {}',
    );
    expect(screen.getByTestId('mock-monaco-diff-editor')).toHaveTextContent(
      'old|new',
    );
  });
});
