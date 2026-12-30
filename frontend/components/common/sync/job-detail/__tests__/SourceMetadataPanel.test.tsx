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
import {mergeRuntimeWithPlan, normalizeJobDag} from '../dag-model';
import {SourceMetadataPanel} from '../SourceMetadataPanel';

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

function panel(jobId?: number) {
  return (
    <NextIntlClientProvider locale='zh' messages={zh} timeZone='UTC'>
      <SourceMetadataPanel
        jobId={jobId}
        pipelineId={2}
        actionName='Source[0]-MySQL-CDC'
        plan={plan(0, 'app.current')}
      />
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
    fireEvent.click(screen.getByRole('button', {name: /源对象与结构/}));
    expect(screen.getByText('app.current')).toBeTruthy();
    expect(getMetadata).not.toHaveBeenCalled();
  });
  it('never blocks plan data on a hung request and stops waiting', async () => {
    vi.useFakeTimers();
    getMetadata.mockReturnValue(new Promise(() => {}));
    const {rerender} = render(panel(1));
    expect(getMetadata).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole('button', {name: /源对象与结构/}));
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
    fireEvent.click(screen.getByRole('button', {name: /源对象与结构/}));
    rerender(panel(2));
    expect(await screen.findByText('db.new')).toBeTruthy();
    await act(async () => resolve(runtime('1', 'db.old')));
    expect(getMetadata.mock.calls[0][1].signal.aborted).toBe(true);
    expect(screen.queryByText('db.old')).toBeNull();
    expect(screen.getByText('db.new')).toBeTruthy();
  });
});
