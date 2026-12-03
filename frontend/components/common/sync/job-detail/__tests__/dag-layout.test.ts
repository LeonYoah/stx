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
import type {DagGraph, DagVertex} from '../dag-model';
import {dagreRanker, layoutDag} from '../dag-layout';

function vertex(id: number): DagVertex {
  return {
    vertexId: id,
    type: id === 0 ? 'sink' : 'source',
    displayName: `vertex-${id}`,
    connector: 'Jdbc',
    rawName: `vertex-${id}`,
    tablePaths: [],
  };
}

function fanInGraph(count: number): DagGraph {
  return {
    vertices: Array.from({length: count + 1}, (_, index) => vertex(index)),
    edges: Array.from({length: count}, (_, index) => ({
      id: `${index + 1}->0`,
      source: index + 1,
      target: 0,
    })),
    envOptions: {},
  };
}

describe('dagreRanker', () => {
  it('keeps the compact ranker for small graphs', () => {
    expect(dagreRanker(fanInGraph(20))).toBe('network-simplex');
  });

  it('uses the cheaper ranker for large fan-in graphs', () => {
    expect(dagreRanker(fanInGraph(100))).toBe('longest-path');
  });
});

describe('layoutDag', () => {
  it('lays large fan-in graphs out without overlapping nodes', () => {
    const graph = fanInGraph(100);
    const size = {width: 260, height: 86};
    const positions = layoutDag(graph, size);
    const boxes = graph.vertices.map((item) => positions.get(item.vertexId));
    expect(boxes.every(Boolean)).toBe(true);
    for (let left = 0; left < boxes.length; left++) {
      for (let right = left + 1; right < boxes.length; right++) {
        const overlapX =
          Math.abs((boxes[left]?.x ?? 0) - (boxes[right]?.x ?? 0)) < size.width;
        const overlapY =
          Math.abs((boxes[left]?.y ?? 0) - (boxes[right]?.y ?? 0)) <
          size.height;
        expect(overlapX && overlapY).toBe(false);
      }
    }
  });
});
