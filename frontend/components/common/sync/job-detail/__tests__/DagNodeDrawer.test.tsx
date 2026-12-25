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

import {act, fireEvent, render, screen} from '@testing-library/react';
import {NextIntlClientProvider} from 'next-intl';
import type {ReactNode} from 'react';
import {describe, expect, it, vi} from 'vitest';
import zh from '@/lib/i18n/locales/zh.json';
import {buildMetricIndex, normalizeJobDag, type DagVertex} from '../dag-model';
import {DagNodeDrawer} from '../DagNodeDrawer';

vi.mock('@/lib/toast', () => ({toast: {success: vi.fn()}}));

globalThis.ResizeObserver ??= class {
  observe() {}
  unobserve() {}
  disconnect() {}
} as unknown as typeof ResizeObserver;

function sourceVertex(): DagVertex {
  return normalizeJobDag({
    vertexInfoMap: [
      {
        vertexId: 1,
        type: 'source',
        vertexName: 'pipeline-1 [Source[0]-Postgres-CDC]',
        tablePaths: ['db.public.mt_customers', 'db.public.mt_orders'],
        tableColumns: {'db.public.mt_customers': ['id', 'name'], 'db.public.mt_orders': ['id', 'channel']},
      },
    ],
  }).vertices[0];
}

const wrap = (node: ReactNode) => (
  <NextIntlClientProvider locale='zh' messages={zh} timeZone='Asia/Shanghai'>
    {node}
  </NextIntlClientProvider>
);

describe('DagNodeDrawer', () => {
  it.each([
    ['SOURCE', 'arrow-right-from-line', 'text-blue-700'],
    ['Transform', 'shuffle', 'text-purple-700'],
    ['sink', 'arrow-right-to-line', 'text-cyan-800'],
    ['other', 'box', 'text-muted-foreground'],
  ])('keeps the %s role icon static in the drawer', (type, icon, tint) => {
    const vertex = {...sourceVertex(), type};
    render(wrap(<DagNodeDrawer vertex={vertex} mode='plan' full={false} onToggleFull={vi.fn()} onClose={vi.fn()} />));
    const svg = screen.getByTestId('dag-node-drawer').querySelector('svg');
    expect(svg).toHaveClass(`lucide-${icon}`);
    expect(svg?.closest('[data-icon-hover]')).toBeNull();
    expect(screen.getByText(type)).toHaveClass(tint);
  });

  it('keeps the picked table and search text when polling replaces the vertex object', () => {
    const props = {mode: 'plan' as const, full: false, onToggleFull: vi.fn(), onClose: vi.fn()};
    const {rerender} = render(wrap(<DagNodeDrawer vertex={sourceVertex()} {...props} />));
    const labels = zh.workbenchStudio.jobDetail;

    fireEvent.change(screen.getByPlaceholderText(labels.searchTables), {target: {value: 'orders'}});
    fireEvent.click(screen.getByText('db.public.mt_orders'));
    expect(screen.getByText('channel')).toBeTruthy();

    rerender(wrap(<DagNodeDrawer vertex={sourceVertex()} {...props} />));
    expect(screen.getByText('channel')).toBeTruthy();
    expect(screen.queryByText('name')).toBeNull();
  });

  it('keeps the plan-DAG refresh control visible when available=true', async () => {
    const onRefresh = vi.fn();
    const labels = zh.workbenchStudio.jobDetail;
    render(
      wrap(
        <DagNodeDrawer
          vertex={sourceVertex()}
          mode='runtime'
          full={false}
          onToggleFull={vi.fn()}
          onClose={vi.fn()}
          plan={{loading: false, available: true, onRefresh}}
        />,
      ),
    );

    fireEvent.click(screen.getByText('db.public.mt_customers'));
    expect(screen.getByTestId('dag-node-tab-schema')).toHaveAttribute('data-state', 'active');
    expect(screen.queryByText(labels.schemaLiveHint)).toBeNull();
    const hint = screen.getByTestId('dag-node-schema-hint');
    await act(async () => {
      fireEvent.click(hint);
    });
    expect(await screen.findByText(labels.schemaLiveHint)).toBeTruthy();
    const refresh = screen.getByTestId('plan-dag-refresh');
    expect(refresh).toBeTruthy();
    fireEvent.click(refresh);
    expect(onRefresh).toHaveBeenCalledTimes(1);
  });
  it('marks the selected schema / plan tab active and only renders hints that have content', async () => {
    const labels = zh.workbenchStudio.jobDetail;
    const sink = normalizeJobDag({
      vertexInfoMap: [
        {vertexId: 2, type: 'sink', vertexName: 'pipeline-1 [Sink[0]-Jdbc]', tablePaths: ['db.public.t1'], tableColumns: {'db.public.t1': ['id']}},
      ],
    }).vertices[0];
    render(wrap(<DagNodeDrawer vertex={sink} mode='plan' full={false} onToggleFull={vi.fn()} onClose={vi.fn()} />));

    const schemaTab = screen.getByTestId('dag-node-tab-schema');
    const planTab = screen.getByTestId('dag-node-tab-plan');
    fireEvent.mouseDown(schemaTab, {button: 0});
    expect(schemaTab).toHaveAttribute('data-state', 'active');
    expect(planTab).toHaveAttribute('data-state', 'inactive');
    expect(screen.queryByTestId('dag-node-schema-hint')).toBeNull();
    expect(schemaTab).not.toHaveAttribute('aria-describedby');

    fireEvent.mouseDown(planTab, {button: 0});
    expect(planTab).toHaveAttribute('data-state', 'active');
    expect(schemaTab).toHaveAttribute('data-state', 'inactive');
    const planHint = screen.getByTestId('dag-node-plan-hint');
    await act(async () => {
      fireEvent.click(planHint);
    });
    expect(await screen.findByText(labels.planPreviewHint)).toBeTruthy();
  });

  it('shows compact pre-exit snapshot badge with HelpPopover in metrics tab only when k8sAppTerminalSnapshot is true', async () => {
    const labels = zh.workbenchStudio.jobDetail;
    const {rerender} = render(
      wrap(
        <DagNodeDrawer
          vertex={sourceVertex()}
          mode='runtime'
          full={false}
          onToggleFull={vi.fn()}
          onClose={vi.fn()}
          k8sAppTerminalSnapshot
        />,
      ),
    );
    fireEvent.mouseDown(screen.getByRole('tab', {name: labels.tab.metrics}), {button: 0});
    const badge = screen.getByTestId('dag-node-k8s-app-snapshot-hint');
    expect(badge).toHaveTextContent(labels.k8sAppPreExitSnapshotBadge);
    expect(badge).not.toHaveTextContent(labels.k8sAppTerminalSnapshotHint);
    fireEvent.click(screen.getByTestId('dag-node-k8s-app-snapshot-help'));
    expect(await screen.findByText(labels.k8sAppTerminalSnapshotHint)).toBeInTheDocument();

    rerender(
      wrap(
        <DagNodeDrawer
          vertex={sourceVertex()}
          mode='runtime'
          full={false}
          onToggleFull={vi.fn()}
          onClose={vi.fn()}
          k8sAppTerminalSnapshot={false}
        />,
      ),
    );
    expect(screen.queryByTestId('dag-node-k8s-app-snapshot-hint')).toBeNull();
  });

  it('formats per-table QPS with localized rows-per-second unit', () => {
    const labels = zh.workbenchStudio.jobDetail;
    const vertex = sourceVertex();
    const metricIndex = buildMetricIndex(
      {
        TableSourceReceivedCount: {'Source[0].db.public.mt_orders': 1000},
        TableSourceReceivedQPS: {'Source[0].db.public.mt_orders': 120},
      },
      [vertex],
    );
    render(
      wrap(
        <DagNodeDrawer
          vertex={vertex}
          mode='runtime'
          metricIndex={metricIndex}
          full={false}
          onToggleFull={vi.fn()}
          onClose={vi.fn()}
        />,
      ),
    );
    fireEvent.mouseDown(screen.getByRole('tab', {name: labels.tab.metrics}), {button: 0});
    expect(screen.getByText('120 行/秒')).toBeInTheDocument();
    expect(screen.queryByText('120/s')).toBeNull();
  });
});
