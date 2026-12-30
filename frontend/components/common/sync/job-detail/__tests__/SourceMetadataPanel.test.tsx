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
import {afterEach, describe, expect, it, vi} from 'vitest';
import zh from '@/lib/i18n/locales/zh.json';
import type {
  SyncSourceMetadata,
  SyncJobSourceMetadata,
} from '@/lib/services/sync';
import {
  buildMetricIndex,
  mergeRuntimeWithPlan,
  normalizeJobDag,
} from '../dag-model';
import {SourceMetadataPanel} from '../SourceMetadataPanel';
import {DagNodeDrawer} from '../DagNodeDrawer';
import {displaySchema, withSourceTables} from '../source-tables';
import {useSourceTables} from '../use-source-tables';

globalThis.ResizeObserver ??= class {
  observe() {}
  unobserve() {}
  disconnect() {}
} as unknown as typeof ResizeObserver;

const getMetadata = vi.hoisted(() => vi.fn());
vi.mock('@/lib/services', () => ({
  default: {sync: {getJobSourceMetadata: getMetadata}},
}));

const plan = (index: number, fullName: string): SyncSourceMetadata => ({
  source: {
    actionName: `Source[${index}]-MySQL-CDC`,
    configIndex: index,
    plugin: 'MySQL-CDC',
  },
  origin: 'catalog',
  observedAt: '2026-11-03T11:00:00Z',
  scope: 'selected',
  coverage: 'complete',
  totalCount: 1,
  knownCount: 1,
  objects: [
    {
      kind: 'table',
      name: fullName,
      fullName,
      schema: {coverage: 'unknown', primaryKey: null, columns: []},
    },
  ],
});

function graph(
  metadata = plan(0, 'app.current'),
  paths = ['default.default.default'],
) {
  return normalizeJobDag({
    vertexInfoMap: [
      {
        type: 'source',
        vertexId: 1,
        vertexName: 'pipeline-2 [Source[0]-MySQL-CDC]',
        tablePaths: paths,
        sourceMetadata: metadata,
        tableColumns: {'default.default.default': ['topic', 'key', 'value']},
      },
    ],
  });
}

function Tables({jobId}: {jobId?: number}) {
  const checkpoint = useSourceTables(jobId, '9007199254740993', 'r');
  const vertex = withSourceTables(graph(), checkpoint.data, true).vertices[0];
  return (
    <DagNodeDrawer
      vertex={vertex}
      checkpoint={checkpoint}
      mode={jobId ? 'runtime' : 'plan'}
      full={false}
      onToggleFull={vi.fn()}
      onClose={vi.fn()}
    />
  );
}

function panel(jobId?: number) {
  return (
    <NextIntlClientProvider locale='zh' messages={zh} timeZone='UTC'>
      <Tables jobId={jobId} />
    </NextIntlClientProvider>
  );
}

function runtime(jobId: string, name: string): SyncJobSourceMetadata {
  return {
    jobId,
    engineJobId: '9007199254740993',
    executionId: 'r',
    pipelines: [
      {
        pipelineId: 2,
        checkpointId: '44',
        sources: [
          {
            ...plan(0, name),
            engineJobId: '9007199254740993',
            origin: 'checkpoint',
            completedAt: '2026-11-01T11:10:00Z',
            scope: 'assigned',
            checkpointId: '44',
            pipelineId: 2,
          },
        ],
      },
    ],
  };
}

describe('source metadata', () => {
  afterEach(() => {
    vi.useRealTimers();
    getMetadata.mockReset();
  });
  it('keeps plan and runtime identity separate when table paths and plugins match', () => {
    const vertex = (id: number, i: number, runtime: boolean) => ({
      type: 'source',
      vertexId: id,
      vertexName: runtime
        ? `pipeline-2 [Source[${i}]-MySQL-CDC]`
        : `Source[${i}]-MySQL-CDC`,
      tablePaths: ['default.default.default'],
      sourceMetadata: runtime ? undefined : plan(i, `db.t${i}`),
    });
    const graph = mergeRuntimeWithPlan(
      normalizeJobDag({
        vertexInfoMap: [vertex(1, 1, true), vertex(2, 0, true)],
      }),
      normalizeJobDag({
        vertexInfoMap: [vertex(1, 0, false), vertex(2, 1, false)],
      }),
    );
    expect(
      graph.vertices.map((v) => v.sourceMetadata?.objects[0].fullName),
    ).toEqual(['db.t1', 'db.t0']);
    expect(graph.vertices[0].tablePaths).toEqual(['default.default.default']);
    expect(graph.vertices[0].pipeline).toBe(2);
  });
  it('does not issue a checkpoint request in a draft', () => {
    render(panel());
    expect(screen.getByText('app.current')).toBeTruthy();
    expect(getMetadata).not.toHaveBeenCalled();
  });
  it('never blocks plan data on a hung request and stops waiting', async () => {
    vi.useFakeTimers();
    getMetadata.mockReturnValue(new Promise(() => {}));
    const {rerender} = render(panel(1));
    rerender(panel(1));
    expect(getMetadata).toHaveBeenCalledTimes(1);
    expect(screen.getByText('app.current')).toBeTruthy();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(5600);
    });
    expect(screen.getByText('读取检查点超时。')).toBeTruthy();
    expect(getMetadata.mock.calls[0][1].signal.aborted).toBe(true);
  });
  it('cancels old reads and rejects late responses', async () => {
    let resolve!: (data: SyncJobSourceMetadata) => void;
    getMetadata
      .mockReturnValueOnce(
        new Promise((done) => {
          resolve = done;
        }),
      )
      .mockResolvedValueOnce(runtime('2', 'db.new'));
    const {rerender} = render(panel(1));
    rerender(panel(2));
    expect(await screen.findByText('db.new')).toBeTruthy();
    await act(async () => resolve(runtime('1', 'db.old')));
    expect(getMetadata.mock.calls[0][1].signal.aborted).toBe(true);
    expect(screen.queryByText('db.old')).toBeNull();
    expect(screen.getByText('db.new')).toBeTruthy();
  });
  it('keeps file inspection independent of the job view', () => {
    const snapshot = runtime('1', 'db.file').pipelines[0].sources[0];
    render(
      <NextIntlClientProvider locale='zh' messages={zh} timeZone='UTC'>
        <SourceMetadataPanel snapshot={snapshot} />
      </NextIntlClientProvider>,
    );
    fireEvent.click(screen.getByRole('button', {name: /源对象与结构/}));
    expect(screen.getByText(/db.file/)).toBeTruthy();
    expect(getMetadata).not.toHaveBeenCalled();
  });
  it('shows one searchable table list, hides logical fields, and opens the checkpoint schema', async () => {
    const data = runtime('1', 'db.orders');
    const saved = data.pipelines[0].sources[0];
    saved.objects[0].schema = {
      coverage: 'complete',
      primaryKey: ['order_id'],
      columns: [
        {name: 'order_id', position: 1, nativeType: 'BIGINT', nullable: false},
        {
          name: 'amount',
          position: 2,
          nativeType: 'DECIMAL',
          precision: 12,
          scale: 2,
        },
      ],
    };
    saved.objects.push(plan(0, 'db.items').objects[0]);
    saved.knownCount = saved.totalCount = 2;
    getMetadata.mockResolvedValue(data);
    render(panel(1));
    expect(await screen.findByText('db.orders')).toBeTruthy();
    expect(screen.getByTestId('dag-node-table-count')).toHaveTextContent('2');
    expect(screen.queryByText('app.current')).toBeNull();
    expect(screen.queryByText('default.default.default')).toBeNull();
    expect(screen.getAllByRole('textbox')).toHaveLength(1);
    expect(
      screen.getAllByLabelText(zh.workbenchStudio.jobDetail.copyTableName),
    ).toHaveLength(2);
    fireEvent.click(screen.getByText(/高级信息/));
    expect(await screen.findByText('topic, key, value')).toBeTruthy();
    fireEvent.change(screen.getByRole('textbox'), {target: {value: 'orders'}});
    expect(screen.queryByText('db.items')).toBeNull();
    fireEvent.click(screen.getByText('db.orders'));
    expect(screen.getByText('PK')).toBeTruthy();
    expect(screen.getByText('DECIMAL(12,2)')).toBeTruthy();
    expect(screen.getByText('BIGINT')).toBeTruthy();
  });
  it.each([
    'pipeline',
    'action',
    'duplicate',
    'engine',
    'checkpoint',
    'index',
    'plugin',
  ])('rejects ambiguous or mismatched %s', (kind) => {
    const data = runtime('1', 'db.other');
    const group = data.pipelines[0];
    const saved = group.sources[0];
    if (kind === 'pipeline') {
      group.pipelineId = 1;
    }
    if (kind === 'action') {
      saved.source.actionName = 'Source[1]-MySQL-CDC';
    }
    if (kind === 'duplicate') {
      group.sources.push(saved);
    }
    if (kind === 'engine') {
      saved.engineJobId = '9007199254740992';
    }
    if (kind === 'checkpoint') {
      saved.checkpointId = '43';
    }
    if (kind === 'index') {
      saved.source.configIndex = 2;
    }
    if (kind === 'plugin') {
      saved.source.plugin = 'Jdbc';
    }
    expect(
      withSourceTables(graph(), data, true).vertices[0].sourceTables?.paths,
    ).toEqual(['app.current']);
  });
  it('never merges a partial range or marks the current schema historical', () => {
    const data = runtime('1', 'db.orders');
    const saved = data.pipelines[0].sources[0];
    saved.relatedScopes = [
      {
        ...saved,
        scope: 'snapshotTracked',
        objects: plan(0, 'db.other').objects,
      },
    ];
    saved.coverage = 'partial';
    saved.totalCount = null;
    const catalog = plan(0, 'db.orders');
    catalog.objects[0].schema = {
      coverage: 'complete',
      primaryKey: ['id'],
      columns: [{name: 'id', position: 1, nativeType: 'INT'}],
    };
    const current = withSourceTables(graph(catalog, ['db.orders']), data, true)
      .vertices[0];
    expect(current.sourceTables).toMatchObject({
      paths: ['db.orders'],
      count: null,
      logicalOutput: false,
    });
    expect(displaySchema(current, 'db.orders')).toMatchObject({
      historical: false,
      fallback: true,
      schema: {primaryKey: ['id']},
    });
    expect(displaySchema(current, 'db.other').schema).toBeNull();
  });
  it('discards a response from a different execution and refreshes without a new plan', async () => {
    getMetadata
      .mockResolvedValueOnce({
        ...runtime('1', 'db.other'),
        executionId: 'prior',
      })
      .mockResolvedValueOnce(runtime('1', 'db.correct'));
    render(panel(1));
    expect(
      await screen.findByText(
        zh.workbenchStudio.jobDetail.sourceInfo.ambiguous,
      ),
    ).toBeTruthy();
    expect(screen.getByText('app.current')).toBeTruthy();
    fireEvent.click(
      screen.getByLabelText(zh.workbenchStudio.jobDetail.sourceInfo.refresh),
    );
    expect(await screen.findByText('db.correct')).toBeTruthy();
    expect(getMetadata).toHaveBeenCalledTimes(2);
  });
  it.each([true, false])(
    'keeps the same catalog tables for explicit and pattern selection (compatible=%s)',
    (compatible) => {
      const paths = ['shop.orders', 'shop.items'];
      for (const configured of [
        {'table-names': paths},
        {'table-pattern': 'shop.*'},
      ]) {
        const selected = plan(0, paths[0]);
        selected.objects.push(plan(0, paths[1]).objects[0]);
        selected.totalCount = selected.knownCount = 2;
        selected.configured = configured;
        const logical = compatible ? ['default.default.default'] : paths;
        const draft = withSourceTables(graph(selected, logical));
        const vertex = draft.vertices[0];
        expect(vertex.sourceTables).toMatchObject({
          paths,
          count: 2,
          logicalOutput: compatible,
        });
        expect(vertex.tablePaths).toEqual(logical);
        if (compatible) {
          const metrics = buildMetricIndex(
            {SourceReceivedCount: 15},
            draft.vertices,
          );
          expect(metrics.vertices.get('Source[0]')?.readCount).toBe(15);
          expect(metrics.tables.get('Source[0]')?.has('shop.orders')).not.toBe(
            true,
          );
        }
      }
    },
  );
  it('keeps search, order and selection when a checkpoint arrives after the catalog', async () => {
    const selected = plan(0, 'shop.orders');
    selected.objects.push(plan(0, 'shop.items').objects[0]);
    selected.totalCount = selected.knownCount = 2;
    const base = graph(selected);
    const view = (data?: SyncJobSourceMetadata) => (
      <NextIntlClientProvider locale='zh' messages={zh} timeZone='UTC'>
        <DagNodeDrawer
          vertex={withSourceTables(base, data, true).vertices[0]}
          mode='runtime'
          full={false}
          onToggleFull={vi.fn()}
          onClose={vi.fn()}
        />
      </NextIntlClientProvider>
    );
    const {rerender} = render(view());
    fireEvent.change(screen.getByRole('textbox'), {target: {value: 'items'}});
    const data = runtime('1', 'shop.items');
    const group = data.pipelines[0];
    const saved = group.sources[0];
    group.completedAt = '2026-11-01T11:10:00.1Z';
    saved.completedAt = '2026-11-01T11:10:00.100Z';
    saved.objects.push(plan(0, 'shop.orders').objects[0]);
    saved.knownCount = saved.totalCount = 2;
    expect(
      withSourceTables(base, data, true).vertices[0].sourceTables?.paths,
    ).toEqual(['shop.orders', 'shop.items']);
    rerender(view(data));
    expect(screen.getByRole('textbox')).toHaveValue('items');
    expect(screen.queryByText('shop.orders')).toBeNull();
    fireEvent.click(screen.getByText('shop.items'));
    saved.objects[0].schema = {
      coverage: 'complete',
      primaryKey: ['item_id'],
      columns: [{name: 'item_id', position: 1, nativeType: 'BIGINT'}],
    };
    rerender(view(data));
    expect(await screen.findByText('BIGINT')).toBeTruthy();
  });
  it('does not count a placeholder, a topic or a pending subset as a complete source table set', () => {
    const empty = graph();
    empty.vertices[0].sourceMetadata = undefined;
    expect(withSourceTables(empty).vertices[0].sourceTables).toMatchObject({
      paths: [],
      count: null,
    });
    const data = runtime('1', 'shop.topic');
    const saved = data.pipelines[0].sources[0];
    saved.scope = 'tracked';
    saved.coverage = 'partial';
    saved.totalCount = null;
    saved.objects[0].kind = 'topic';
    expect(
      withSourceTables(empty, data, true).vertices[0].sourceTables,
    ).toMatchObject({topics: true, count: null});
    saved.scope = 'pending';
    saved.objects[0].kind = 'table';
    const range = withSourceTables(empty, data, true).vertices[0].sourceTables;
    expect(range).toMatchObject({
      paths: ['shop.topic'],
      count: null,
      topics: false,
    });
  });
  it('matches by unique action even without a runtime DAG but never invents a pipeline', () => {
    const data = runtime('1', 'shop.actual');
    const base = graph();
    base.vertices[0].pipeline = undefined;
    expect(
      withSourceTables(base, data).vertices[0].sourceTables?.paths,
    ).toEqual(['shop.actual']);
    expect(
      withSourceTables(base, data, true).vertices[0].sourceTables?.paths,
    ).toEqual(['app.current']);
    data.pipelines.push({...data.pipelines[0], pipelineId: 3});
    expect(
      withSourceTables(base, data).vertices[0].sourceTables?.paths,
    ).toEqual(['app.current']);
  });
});
