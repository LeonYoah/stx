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

function renderProgress(
  snapshot: SyncAnalysisSnapshot | null,
  onCancel = vi.fn(),
  cancelRequested = false,
) {
  render(
    <NextIntlClientProvider locale='zh' messages={zh}>
      <StudioAnalysisProgress
        cancelRequested={cancelRequested}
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
      tableTotal: 80,
      tableChecked: 55,
      tablePhase: 'schema',
    });
  });

  it('switches table progress to the SaveMode phase instead of adding both phases', () => {
    const nodes: SyncValidationCheck[] = [
      {
        node_id: 'source-0',
        kind: 'source',
        connector_type: 'Source[0]-Jdbc',
        status: 'success',
        message: '',
        table_total: 45,
        table_checked: 45,
      },
      {
        node_id: 'sink-0',
        kind: 'sink',
        connector_type: 'Sink[0]-Jdbc',
        status: 'success',
        message: '',
      },
      {
        node_id: 'savemode-0',
        kind: 'savemode',
        connector_type: 'Sink[0]-Jdbc',
        status: 'running',
        message: '',
        table_total: 45,
        table_checked: 40,
      },
    ];
    expect(summarizeAnalysisNodes(nodes)).toEqual({
      done: 2,
      total: 3,
      tableTotal: 45,
      tableChecked: 40,
      tablePhase: 'savemode',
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
    expect(within(bar).getByText('55/80 张表')).toBeTruthy();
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

  it('keeps cancel available before the task starts and shows cancelling after click', () => {
    const onCancel = renderProgress(null);
    expect(screen.getByText('正在解析节点')).toBeTruthy();
    const cancel = screen.getByRole('button', {name: '取消'}) as HTMLButtonElement;
    expect(cancel.disabled).toBe(false);
    fireEvent.click(cancel);
    expect(onCancel).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole('button', {name: /详情/})).toBeNull();
  });

  it('disables cancel immediately when cancellation was requested before startup finished', () => {
    renderProgress(null, vi.fn(), true);
    const cancelling = screen.getByRole('button', {
      name: '正在取消',
    }) as HTMLButtonElement;
    expect(cancelling.disabled).toBe(true);
  });
});
