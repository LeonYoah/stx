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

import type {SyncEngineEvent} from '@/lib/services/sync';
import {parseMetricNumber, toObject} from '../sync-studio-utils';
import type {DagEdge, DagVertex, MetricIndex} from './dag-model';

export function metric(value: unknown) {
  if (typeof value === 'string' && !value.trim()) {
    return null;
  }
  const number = parseMetricNumber(value);
  return number !== null && number >= 0 ? number : null;
}

export function hasBackpressure(
  read: number | null,
  written: number | null,
  queue: unknown,
) {
  return (
    (read !== null && written !== null && read > written) ||
    [queue, ...Object.values(toObject(queue))].some(
      (value) => (metric(value) ?? 0) > 0,
    )
  );
}

export function sinkFill(
  written: unknown,
  read: number | null,
  maximum?: number,
) {
  const rows = metric(written);
  if (rows === null) {
    return 0.42;
  }
  const scale =
    maximum === undefined
      ? Math.log10(1 + rows) / 7
      : rows / Math.max(1, maximum);
  const lag = maximum === undefined && read && read > rows ? rows / read : 1;
  return Math.min(0.88, 0.1 + 0.78 * Math.min(1, scale) * lag);
}

export function sourceFill(
  qps: unknown,
  finished: boolean,
  pressure: boolean,
  target: number,
) {
  if (finished) {
    return 0.24;
  }
  const rate = metric(qps);
  const normal =
    rate === null ? 0.42 : 0.26 + Math.min(0.5, Math.log10(1 + rate) / 10);
  return pressure
    ? Math.min(0.92, Math.max(normal + 0.08, target + 0.08))
    : normal;
}

export function flowTables(vertex: DagVertex, index: MetricIndex) {
  const paths = vertex.tablePaths.length
    ? vertex.tablePaths
    : Array.from(index.tables.get(vertex.metricPrefix ?? '')?.keys() ?? []);
  return Array.from(
    new Set(
      paths
        .map((path) => path.trim())
        .filter(
          (path) =>
            path &&
            path !== 'default.default.default' &&
            !/[*?\[\]{}()|^$\\]/.test(path),
        ),
    ),
  );
}

export function displayTableLabel(path: string, allPaths: string[]) {
  const short = path.split('.').at(-1) ?? path;
  const collision = allPaths.some(
    (candidate) =>
      candidate !== path && (candidate.split('.').at(-1) ?? candidate) === short,
  );
  return collision ? path : short;
}

export function groupEndpoints(
  vertices: DagVertex[],
  index: MetricIndex,
  failures: Set<number>,
) {
  if (vertices.length <= 3) {
    return vertices.map((vertex) => [vertex]);
  }
  const rank = (vertex: DagVertex, rate: boolean) => {
    const stats = index.vertices.get(vertex.metricPrefix ?? '');
    const source = vertex.type === 'source';
    return (
      metric(
        rate
          ? source
            ? stats?.readQps
            : stats?.writeQps
          : source
            ? stats?.readCount
            : stats?.writeCount,
      ) ?? 0
    );
  };
  const ordered = [...vertices].sort(
    (a, b) =>
      Number(failures.has(b.vertexId)) - Number(failures.has(a.vertexId)) ||
      rank(b, true) - rank(a, true) ||
      rank(b, false) - rank(a, false),
  );
  return [[ordered[0]], [ordered[1]], ordered.slice(2)];
}

export function indexFlowEvents(
  events: SyncEngineEvent[],
  vertices: DagVertex[],
  index: MetricIndex,
) {
  const tables = new Map(
    vertices.map((v) => [v.vertexId, flowTables(v, index)]),
  );
  return new Map(
    events.map((event) => [event.id, eventTarget(event, vertices, tables)]),
  );
}
function eventTarget(
  event: SyncEngineEvent,
  vertices: DagVertex[],
  tables: Map<number, string[]>,
) {
  const data = event.payload ?? {};
  const table = toObject(
    data.tableIdentifier ?? data.table_identifier ?? data.tablePath,
  );
  const path =
    [table.databaseName, table.schemaName, table.tableName]
      .filter(Boolean)
      .join('.') ||
    String(
      (typeof data.tablePath === 'string' ? data.tablePath : undefined) ??
        data.table_path ??
        data.tableName ??
        data.table_name ??
        (typeof data.tableIdentifier === 'string' ? data.tableIdentifier : ''),
    ).trim();
  const operator = String(
    data.operatorName ??
      data.operator_name ??
      data.vertexName ??
      data.vertex_name ??
      data.connectorType ??
      '',
  ).trim();
  const id = data.vertexId ?? data.vertex_id;
  const explicit = vertices.find((v) => String(v.vertexId) === String(id));
  const named = operator
    ? vertices.filter((v) =>
        [v.rawName, v.displayName, v.connector, v.metricPrefix].includes(
          operator,
        ),
      )
    : [];
  const byTable = path
    ? vertices.filter((v) =>
        tables
          .get(v.vertexId)
          ?.some(
            (name) =>
              name === path ||
              name.endsWith(`.${path}`) ||
              path.endsWith(`.${name}`),
          ),
      )
    : [];
  const common = named.filter((v) => byTable.includes(v));
  const targets = explicit
    ? [explicit]
    : common.length
      ? common
      : named.length
        ? named
        : byTable;
  return {
    ids: targets.map((v) => v.vertexId),
    label: path || operator || explicit?.displayName || '',
  };
}

export type EventTarget = ReturnType<typeof eventTarget>;

export function failedVertices(jobDag: unknown) {
  const failed = new Set<number>();
  for (const raw of Object.values(toObject(jobDag).vertexInfoMap ?? {})) {
    const v = toObject(raw);
    if (/^failed$/i.test(String(v.status ?? v.vertexStatus ?? v.state))) {
      failed.add(Number(v.vertexId));
    }
  }
  return failed;
}

function reachable(initial: number[], edges: DagEdge[], reverse = false) {
  const next = new Map<number, number[]>();
  for (const edge of edges) {
    const from = reverse ? edge.target : edge.source;
    const to = reverse ? edge.source : edge.target;
    if (!next.has(from)) {
      next.set(from, []);
    }
    next.get(from)?.push(to);
  }
  const visited = new Set(initial);
  for (const id of visited) {
    for (const target of next.get(id) ?? []) {
      visited.add(target);
    }
  }
  return visited;
}

export function highlightedVertices(
  ids: number[],
  transforms: DagVertex[],
  edges: DagEdge[],
) {
  const middle = transforms
    .filter((v) => ids.includes(v.vertexId))
    .map((v) => v.vertexId);
  if (!middle.length) {
    return new Set(ids);
  }
  return new Set([
    ...ids,
    ...reachable(middle, edges),
    ...reachable(middle, edges, true),
  ]);
}

export function flowBranches(
  sources: DagVertex[][],
  sinks: DagVertex[][],
  edges: DagEdge[],
  failures: Set<number>,
) {
  return sources.flatMap((group, from) => {
    const visited = reachable(
      group.map((v) => v.vertexId),
      edges,
    );
    const failedIds = [...failures].filter((id) => visited.has(id));
    const broken = failedIds.length
      ? reachable(failedIds, edges)
      : new Set<number>();
    return sinks.flatMap((targets, to) => {
      const linked = targets.filter((v) => visited.has(v.vertexId));
      if (edges.length && !linked.length) {
        return [];
      }
      const failed = linked.length
        ? linked.some((v) => broken.has(v.vertexId))
        : failedIds.length > 0 || targets.some((v) => failures.has(v.vertexId));
      return [{from, to, failed}];
    });
  });
}
