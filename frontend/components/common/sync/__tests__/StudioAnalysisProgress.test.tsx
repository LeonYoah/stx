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

import {fireEvent, render, screen, within} from '@testing-library/react';
import {NextIntlClientProvider} from 'next-intl';
import {describe, expect, it, vi} from 'vitest';
import zh from '@/lib/i18n/locales/zh.json';
import type {SyncAnalysisSnapshot, SyncValidationCheck} from '@/lib/services/sync';
import {
  StudioAnalysisProgress,
  summarizeAnalysisNodes,
} from '../StudioAnalysisProgress';

function buildNodes(): SyncValidationCheck[] {
  const nodes: SyncValidationCheck[] = [];
  for (let index = 0; index < 8; index++) {
    nodes.push({
      node_id: `source-${index}`,
      kind: 'source',
      connector_type: `Source[${index}]-Jdbc`,
      status: index < 3 ? 'success' : 'running',
      message: '',
      table_total: 10,
      table_checked: index < 3 ? 10 : 5,
    });
    nodes.push({
      node_id: `savemode-${index}`,
      kind: 'savemode',
      connector_type: `Sink[${index}]-Jdbc`,
      status: 'pending',
      message: '',
      table_total: 10,
    });
  }
  return nodes;
}

function renderProgress(snapshot: SyncAnalysisSnapshot | null, onCancel = vi.fn()) {
  render(
    <NextIntlClientProvider locale='zh' messages={zh}>
      <StudioAnalysisProgress
        elapsedSeconds={12}
        onCancel={onCancel}
        snapshot={snapshot}
        title='正在解析 DAG'
      />
    </NextIntlClientProvider>,
  );
  return onCancel;
}

describe('StudioAnalysisProgress', () => {
  it('summarizes finished nodes and table progress', () => {
    expect(summarizeAnalysisNodes(buildNodes())).toEqual({
      done: 3,
      total: 16,
      tableTotal: 160,
      tableChecked: 55,
    });
  });

  it('keeps many source and sink nodes out of the layout and inside a scrollable popover', () => {
    const onCancel = renderProgress({
      analysis_id: 'an-1',
      kind: 'dag',
      task_id: 7,
      status: 'running',
      started_at: '',
      nodes: buildNodes(),
    });

    const bar = screen.getByTestId('studio-analysis-progress');
    expect(bar.className).toContain('h-10');
    expect(within(bar).getByText('3/16 个节点')).toBeTruthy();
    expect(within(bar).getByText('55/160 张表')).toBeTruthy();
    expect(within(bar).getByText('已等待 12 秒')).toBeTruthy();
    expect(screen.queryByTestId('studio-analysis-progress-nodes')).toBeNull();

    fireEvent.click(within(bar).getByRole('button', {name: /详情/}));
    const list = screen.getByTestId('studio-analysis-progress-nodes');
    expect(bar.contains(list)).toBe(false);
    expect(list.className).toContain('max-h-72');
    expect(list.className).toContain('overflow-y-auto');
    expect(within(list).getAllByRole('listitem')).toHaveLength(16);
    expect(within(list).getByText('Sink[0]-Jdbc SaveMode 预览')).toBeTruthy();

    fireEvent.click(within(bar).getByRole('button', {name: '取消'}));
    expect(onCancel).toHaveBeenCalledTimes(1);
  });

  it('shows preparing state and disables cancel before the task starts', () => {
    renderProgress(null);
    expect(screen.getByText('正在解析节点')).toBeTruthy();
    expect(
      (screen.getByRole('button', {name: '取消'}) as HTMLButtonElement).disabled,
    ).toBe(true);
    expect(screen.queryByRole('button', {name: /详情/})).toBeNull();
  });
});
