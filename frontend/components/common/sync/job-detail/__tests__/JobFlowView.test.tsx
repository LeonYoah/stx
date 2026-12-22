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

import {fireEvent, render, screen} from '@testing-library/react';
import {NextIntlClientProvider} from 'next-intl';
import type {ReactNode} from 'react';
import {describe, expect, it, vi} from 'vitest';
import zh from '@/lib/i18n/locales/zh.json';
import type {SyncEngineEvent} from '@/lib/services/sync';
import {buildMetricIndex, type DagVertex} from '../dag-model';
import {
  flowStatusTone,
  summarizeFlowMetrics,
  type FlowContext,
  type Stage,
} from '../JobFlowView';
import {
  persistTopologyViewPreference,
  readTopologyViewPreference,
} from '../JobTopology';
import {
  extractSchemaDdl,
  FlowTrack,
  isFailedFlowEvent,
  resolveFlowFallback,
  resolveFlowTrackMode,
} from '../FlowTrack';
import {shouldAnimateFlow, shouldRequestFlowFrame} from '../migration-ledger';
import {useJobEvents} from '../../use-job-events';
import {
  schemaChangeSummary,
  buildTimelineRows,
} from '../../JobEventTimelineDialog';

vi.mock('../../use-job-events', () => ({useJobEvents: vi.fn()}));

const mockedUseJobEvents = vi.mocked(useJobEvents);

const event = (
  id: number,
  eventType: string,
  extra: Partial<SyncEngineEvent> = {},
): SyncEngineEvent => ({
  id,
  cluster_id: 1,
  engine_job_id: '1001',
  event_type: eventType,
  event_time_ms: id * 1000,
  payload: {},
  received_at: '',
  ...extra,
});

const wrap = (node: ReactNode) => (
  <NextIntlClientProvider locale='zh' messages={zh} timeZone='Asia/Shanghai'>
    {node}
  </NextIntlClientProvider>
);

const stages: Stage[] = [
  {type: 'source', label: 'Postgres', onClick: vi.fn(), count: 12},
  {type: 'sink', label: 'Jdbc-MultiTableSink', onClick: vi.fn(), count: 12},
];

describe('流转视图状态', () => {
  it('只接受本地保存的流转视图值，其他值回到拓扑图', () => {
    expect(readTopologyViewPreference('flow')).toBe('flow');
    expect(readTopologyViewPreference('topology')).toBe('topology');
    expect(readTopologyViewPreference('invalid')).toBe('topology');
    expect(readTopologyViewPreference(null)).toBe('topology');
  });

  it('默认使用拓扑图并持久化流转视图偏好，存储异常不影响界面', () => {
    expect(readTopologyViewPreference(null)).toBe('topology');
    const storage = {setItem: vi.fn()};
    persistTopologyViewPreference('flow', storage);
    expect(storage.setItem).toHaveBeenCalledWith(
      'stx.jobTopology.view',
      'flow',
    );
    expect(() =>
      persistTopologyViewPreference('flow', {
        setItem: () => {
          throw new Error('storage unavailable');
        },
      }),
    ).not.toThrow();
  });

  it('有事件时显示事件轨，无事件或读取失败时显示算子指标轨', () => {
    expect(
      resolveFlowTrackMode({
        enabled: true,
        eventCount: 2,
        loading: false,
        error: null,
      }),
    ).toBe('events');
    expect(
      resolveFlowTrackMode({
        enabled: true,
        eventCount: 0,
        loading: false,
        error: null,
      }),
    ).toBe('operators');
    expect(
      resolveFlowTrackMode({
        enabled: false,
        eventCount: 2,
        loading: false,
        error: null,
      }),
    ).toBe('operators');
    expect(
      resolveFlowTrackMode({
        enabled: true,
        eventCount: 2,
        loading: false,
        error: 'network',
      }),
    ).toBe('operators');
  });

  it('底栏降级态提供说明和集群事件通道入口', () => {
    expect(
      resolveFlowFallback({
        eventsSupported: false,
        disabled: false,
        error: null,
        clusterId: 9,
      }),
    ).toEqual({reason: 'unsupported', canConfigure: true});
    expect(
      resolveFlowFallback({
        eventsSupported: true,
        disabled: true,
        error: null,
        clusterId: 9,
      }),
    ).toEqual({reason: 'disabled', canConfigure: true});
    expect(
      resolveFlowFallback({
        eventsSupported: true,
        disabled: false,
        error: null,
      }),
    ).toEqual({reason: 'empty', canConfigure: false});
    expect(
      resolveFlowFallback({
        eventsSupported: true,
        disabled: false,
        error: 'network',
        clusterId: 9,
      }),
    ).toEqual({reason: 'error', canConfigure: false});

    mockedUseJobEvents.mockReturnValue({
      jobId: 7,
      events: [],
      total: 0,
      loading: false,
      refreshing: false,
      error: null,
    });
    const context: FlowContext = {
      active: true,
      eventsSupported: false,
      clusterId: 9,
      status: 'RUNNING',
    };
    render(
      wrap(
        <FlowTrack
          jobId={7}
          context={context}
          running={false}
          moving={false}
          failed={false}
          canceled={false}
          stages={stages}
        />,
      ),
    );
    expect(
      screen.getByText(zh.workbenchStudio.jobDetail.flow.unsupported),
    ).toBeTruthy();
    expect(screen.getByRole('link')).toHaveAttribute(
      'href',
      '/clusters/9?tab=configs',
    );
  });

  it('事件轨支持生命周期折叠、DDL 展开和失败详情展开', () => {
    mockedUseJobEvents.mockReturnValue({
      jobId: 7,
      events: [
        event(1, 'JOB_STATUS', {job_status: 'RUNNING'}),
        event(2, 'LIFECYCLE_STARTED'),
        event(3, 'LIFECYCLE_RUNNING'),
        event(4, 'SCHEMA_CHANGE_ADD_COLUMN', {
          payload: {
            tableIdentifier: {databaseName: 'shop', tableName: 'orders'},
            ddl: 'ALTER TABLE shop.orders ADD remark VARCHAR(64)',
          },
        }),
        event(5, 'FAILED', {payload: {message: 'source connection lost'}}),
      ],
      total: 5,
      loading: false,
      refreshing: false,
      error: null,
    });
    render(
      wrap(
        <FlowTrack
          jobId={7}
          context={{
            active: true,
            eventsSupported: true,
            status: 'RUNNING',
          }}
          running={false}
          moving={false}
          failed={false}
          canceled={false}
          stages={stages}
        />,
      ),
    );

    const lifecycle = screen.getByRole('button', {
      name: /2 条生命周期事件/,
    });
    fireEvent.click(lifecycle);
    expect(screen.getByText(/生命周期变化 · 已开始/)).toBeTruthy();

    const schema = screen.getByText(/shop\.orders/).closest('button');
    expect(schema).toBeTruthy();
    fireEvent.click(schema as HTMLElement);
    expect(screen.getAllByText(/ALTER/).length).toBeGreaterThanOrEqual(2);

    fireEvent.click(screen.getByRole('button', {name: /作业失败/}));
    expect(screen.getByText('source connection lost')).toBeTruthy();
    expect(screen.getByText(/"event_type": "FAILED"/)).toBeTruthy();
  });

  it('按节点汇总多来源、多目标与 Transform 的运行指标', () => {
    const vertices: DagVertex[] = [
      {
        vertexId: 1,
        type: 'source',
        displayName: 'Source[0]-A',
        connector: 'A',
        rawName: 'Source[0]-A',
        metricPrefix: 'Source[0]',
        tablePaths: ['db.a'],
      },
      {
        vertexId: 2,
        type: 'source',
        displayName: 'Source[1]-B',
        connector: 'B',
        rawName: 'Source[1]-B',
        metricPrefix: 'Source[1]',
        tablePaths: ['db.b'],
      },
      {
        vertexId: 3,
        type: 'transform',
        displayName: 'Transform[0]-SQL',
        connector: 'SQL',
        rawName: 'Transform[0]-SQL',
        metricPrefix: 'Transform[0]',
        tablePaths: [],
      },
      {
        vertexId: 4,
        type: 'sink',
        displayName: 'Sink[0]-A',
        connector: 'A',
        rawName: 'Sink[0]-A',
        metricPrefix: 'Sink[0]',
        tablePaths: ['db.a'],
      },
      {
        vertexId: 5,
        type: 'sink',
        displayName: 'Sink[1]-B',
        connector: 'B',
        rawName: 'Sink[1]-B',
        metricPrefix: 'Sink[1]',
        tablePaths: ['db.b'],
      },
    ];
    const metrics = {
      TableSourceReceivedCount: {'Source[0].db.a': 10, 'Source[1].db.b': 12},
      TableSinkWriteCount: {'Sink[0].db.a': 8, 'Sink[1].db.b': 9},
      TableSinkWriteQPS: {'Sink[0].db.a': 2, 'Sink[1].db.b': 3},
    };
    const realtime = {
      available: true,
      vertices: [{vertex_id: 3, points: [{transformRecordsIn: 17}]}],
    } as never;
    const summary = summarizeFlowMetrics(
      metrics,
      buildMetricIndex(metrics, vertices),
      vertices,
      realtime,
    );
    expect(summary).toEqual({read: 22, written: 17, qps: 5, transform: 17});
  });

  it('按状态选择失败、完成和取消的颜色', () => {
    expect(flowStatusTone('FAILED')).toBe('#ef4444');
    expect(flowStatusTone('FINISHED')).toBe('#10b981');
    expect(flowStatusTone('CANCELED')).toBe('var(--muted-foreground)');
    expect(flowStatusTone('RUNNING')).toBeUndefined();
  });

  it('识别失败事件并提取 schema DDL', () => {
    expect(
      isFailedFlowEvent(event(1, 'JOB_STATUS', {job_status: 'FAILED'})),
    ).toBe(true);
    expect(isFailedFlowEvent(event(2, 'FAILED'))).toBe(true);
    expect(isFailedFlowEvent(event(3, 'JOB_FAILED'))).toBe(true);
    expect(
      isFailedFlowEvent(event(4, 'JOB_STATUS', {job_status: 'RUNNING'})),
    ).toBe(false);
    expect(extractSchemaDdl({ddl: 'ALTER TABLE a ADD c INT'})).toBe(
      'ALTER TABLE a ADD c INT',
    );
    expect(extractSchemaDdl({ddl: '', sql: 'ALTER TABLE a DROP c'})).toBe(
      'ALTER TABLE a DROP c',
    );
    expect(extractSchemaDdl({ddlSql: 'ALTER TABLE a UPDATE c'})).toBe(
      'ALTER TABLE a UPDATE c',
    );
  });

  it('折叠连续生命周期事件并保留 schema 变更摘要', () => {
    const rows = buildTimelineRows([
      event(1, 'JOB_STATUS'),
      event(2, 'LIFECYCLE_STARTED'),
      event(3, 'LIFECYCLE_RUNNING'),
      event(4, 'SCHEMA_CHANGE_ADD_COLUMN'),
    ]);
    expect(rows).toHaveLength(3);
    expect(rows[1]).toMatchObject({kind: 'lifecycle'});
    expect(rows[1].kind === 'lifecycle' ? rows[1].events : []).toHaveLength(2);
    expect(
      schemaChangeSummary({
        tableIdentifier: {databaseName: 'shop', tableName: 'orders'},
        events: [
          {eventType: 'SCHEMA_CHANGE_ADD_COLUMN', column: 'remark'},
          {eventType: 'SCHEMA_CHANGE_DROP_COLUMN', columnName: 'old'},
        ],
      }),
    ).toBe('shop.orders · +remark, -old');
  });

  it('只在运行中、有吞吐、页面可见且用户未减少动效时运行动画', () => {
    expect(
      shouldAnimateFlow({enabled: true, visible: true, reduced: false, qps: 1}),
    ).toBe(true);
    expect(
      shouldAnimateFlow({
        enabled: false,
        visible: true,
        reduced: false,
        qps: 1,
      }),
    ).toBe(false);
    expect(
      shouldAnimateFlow({
        enabled: true,
        visible: false,
        reduced: false,
        qps: 1,
      }),
    ).toBe(false);
    expect(
      shouldAnimateFlow({enabled: true, visible: true, reduced: true, qps: 1}),
    ).toBe(false);
    expect(
      shouldAnimateFlow({enabled: true, visible: true, reduced: false, qps: 0}),
    ).toBe(false);
    expect(
      shouldRequestFlowFrame({
        moving: true,
        failed: false,
        canceled: false,
        qps: 1,
      }),
    ).toBe(true);
    expect(
      shouldRequestFlowFrame({
        moving: true,
        failed: true,
        canceled: false,
        qps: 1,
      }),
    ).toBe(false);
    expect(
      shouldRequestFlowFrame({
        moving: true,
        failed: false,
        canceled: true,
        qps: 1,
      }),
    ).toBe(false);
    expect(
      shouldRequestFlowFrame({
        moving: false,
        failed: false,
        canceled: false,
        qps: 1,
      }),
    ).toBe(false);
  });
});
