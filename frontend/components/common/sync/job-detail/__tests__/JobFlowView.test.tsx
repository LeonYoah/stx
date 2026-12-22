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

import {describe, expect, it} from 'vitest';
import {buildMetricIndex, type DagVertex} from '../dag-model';
import {summarizeFlowMetrics} from '../JobFlowView';
import {readTopologyViewPreference} from '../JobTopology';
import {resolveFlowTrackMode} from '../FlowTrack';
import {shouldAnimateFlow} from '../migration-ledger';

describe('流转视图状态', () => {
  it('只接受本地保存的流转视图值，其他值回到拓扑图', () => {
    expect(readTopologyViewPreference('flow')).toBe('flow');
    expect(readTopologyViewPreference('topology')).toBe('topology');
    expect(readTopologyViewPreference('invalid')).toBe('topology');
    expect(readTopologyViewPreference(null)).toBe('topology');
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
  });
});
