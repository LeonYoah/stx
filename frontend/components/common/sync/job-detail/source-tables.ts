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

import type {
  SyncJobSourceMetadata,
  SyncSourceMetadata,
} from '@/lib/services/sync';
import type {DagGraph, DagVertex} from './dag-model';
import {summarizeTableSchema, type TableSchemaSummary} from './table-schema';

type SourceObject = SyncSourceMetadata['objects'][number];

export interface SourceTables {
  paths: string[];
  count: number | null;
  objects: Map<string, SourceObject>;
  checkpoint?: SyncSourceMetadata;
  reason?: string;
  different: boolean;
  logicalOutput: boolean;
  topics: boolean;
}

function matches(source: SyncSourceMetadata, action: string) {
  const identity = source.source;
  return (
    identity?.actionName === action &&
    Number.isSafeInteger(identity.configIndex) &&
    identity.configIndex >= 0 &&
    Boolean(identity.plugin) &&
    `Source[${identity.configIndex}]-${identity.plugin}` === action
  );
}

function checkpointFor(
  vertex: DagVertex,
  data: SyncJobSourceMetadata | undefined,
  runtime: boolean,
) {
  if (!data || data.reason) {
    return {reason: data?.reason};
  }
  const groups = runtime
    ? data.pipelines.filter((p) => p.pipelineId === vertex.pipeline)
    : data.pipelines;
  if (!groups.length || (runtime && groups.length !== 1)) {
    return {reason: 'ambiguous_pipeline'};
  }
  const candidates = groups.flatMap((group) =>
    group.sources
      .filter((source) => source.source?.actionName === vertex.displayName)
      .map((source) => ({source, group})),
  );
  if (candidates.length !== 1) {
    return {
      reason: (groups.length === 1 && groups[0].reason) || 'ambiguous_action',
    };
  }
  const {source, group} = candidates[0];
  if (
    !Number.isSafeInteger(group.pipelineId) ||
    group.pipelineId < 1 ||
    !group.checkpointId ||
    !matches(source, vertex.displayName) ||
    (group.completedAt &&
      Date.parse(group.completedAt) !== Date.parse(source.completedAt ?? '')) ||
    source.origin !== 'checkpoint' ||
    source.engineJobId !== data.engineJobId ||
    source.pipelineId !== group.pipelineId ||
    source.checkpointId !== group.checkpointId ||
    data.pipelines.filter((p) => p.pipelineId === group.pipelineId).length !== 1
  ) {
    return {reason: group.reason || 'identity_mismatch'};
  }
  return {checkpoint: source, reason: source.reason};
}

function realPath(path: string) {
  return (
    typeof path === 'string' &&
    path.trim() &&
    path.trim() !== 'default.default.default' &&
    !path.includes('${')
  );
}

function originalPaths(vertex: DagVertex) {
  return vertex.tablePaths.filter(
    (path) => realPath(path) && !/[*?\[\]{}()|^$\\]/.test(path),
  );
}

function objectsOf(scope?: SyncSourceMetadata) {
  return new Map(
    (scope?.objects ?? [])
      .filter((item) => realPath(item.fullName))
      .map((item) => [item.fullName, item]),
  );
}

function complete(scope: SyncSourceMetadata, size: number) {
  return (
    scope.coverage === 'complete' &&
    !scope.truncated &&
    scope.totalCount === size &&
    scope.knownCount === size &&
    scope.objects?.length === size
  );
}

function samePaths(paths: string[], objects: Map<string, SourceObject>) {
  return (
    paths.length === objects.size && paths.every((path) => objects.has(path))
  );
}

function differentColumns(
  vertex: DagVertex,
  objects: Map<string, SourceObject>,
) {
  for (const [path, item] of objects) {
    const columns = item.schema?.columns;
    const output = vertex.tableColumns?.[path];
    if (
      columns?.length &&
      output?.length &&
      (columns.length !== output.length ||
        columns.some((col, i) => col.name !== output[i]))
    ) {
      return true;
    }
  }
  return false;
}

export function withSourceTables(
  graph: DagGraph,
  data?: SyncJobSourceMetadata,
  runtime = false,
): DagGraph {
  const names = new Set<string>();
  const duplicate = new Set<string>();
  for (const v of graph.vertices) {
    if (v.type !== 'source') {
      continue;
    }
    if (names.has(v.displayName)) {
      duplicate.add(v.displayName);
    }
    names.add(v.displayName);
  }
  const vertices = graph.vertices.map((vertex) => {
    if (vertex.type !== 'source') {
      return vertex;
    }
    const unique = !duplicate.has(vertex.displayName);
    const plan =
      unique &&
      vertex.sourceMetadata &&
      vertex.sourceMetadata.origin !== 'checkpoint' &&
      matches(vertex.sourceMetadata, vertex.displayName)
        ? vertex.sourceMetadata
        : undefined;
    const {checkpoint, reason} = unique
      ? checkpointFor(vertex, data, runtime)
      : {reason: 'ambiguous_action'};
    const selected = objectsOf(plan?.origin === 'catalog' ? plan : undefined);
    const saved = objectsOf(checkpoint);
    const useCheckpoint =
      checkpoint &&
      saved.size > 0 &&
      (complete(checkpoint, saved.size) ||
        checkpoint.scope === 'assigned' ||
        !plan ||
        !complete(plan, selected.size) ||
        [...saved.keys()].some((path) => !selected.has(path)));
    const scope = useCheckpoint ? checkpoint : plan;
    const objects = useCheckpoint ? saved : selected;
    const known = [...objects.keys()];
    const unchanged = Boolean(useCheckpoint && samePaths(known, selected));
    const paths = unchanged
      ? [...selected.keys()]
      : objects.size
        ? known
        : originalPaths(vertex);
    const count =
      scope && objects.size
        ? complete(scope, paths.length)
          ? paths.length
          : null
        : paths.length || null;
    const sourceTables: SourceTables = {
      paths,
      count,
      objects,
      checkpoint: useCheckpoint ? checkpoint : undefined,
      reason: !useCheckpoint && checkpoint ? 'plan_range' : reason,
      different: Boolean(useCheckpoint && selected.size && !unchanged),
      logicalOutput:
        vertex.tablePaths.length > 0 &&
        (objects.size
          ? !samePaths(vertex.tablePaths, objects) ||
            differentColumns(vertex, objects)
          : paths.length !== vertex.tablePaths.length),
      topics: [...objects.values()].some((item) => item.kind === 'topic'),
    };
    return {...vertex, sourceMetadata: plan, sourceTables};
  });
  return {...graph, vertices};
}

export function displayPaths(vertex: DagVertex) {
  return (
    vertex.sourceTables?.paths ??
    (vertex.type === 'source' ? originalPaths(vertex) : vertex.tablePaths)
  );
}

export function displayCount(vertex: DagVertex) {
  if (vertex.sourceTables) {
    return vertex.sourceTables.topics ? null : vertex.sourceTables.count;
  }
  return vertex.type === 'source'
    ? displayPaths(vertex).length || null
    : vertex.tablePaths.length;
}

function columnType(column: SourceObject['schema']['columns'][number]) {
  const type = column.nativeType || column.seaTunnelType || '-';
  if (/^(decimal|numeric)$/i.test(type) && column.precision) {
    return `${type}(${column.precision}${column.scale == null ? '' : `,${column.scale}`})`;
  }
  if (/^(var)?(char|binary)$/i.test(type) && column.length) {
    return `${type}(${column.length})`;
  }
  return type;
}

export function displaySchema(vertex: DagVertex, path: string) {
  const tables = vertex.sourceTables;
  const saved = tables?.objects.get(path)?.schema;
  const historical = Boolean(tables?.checkpoint && saved?.columns?.length);
  const fallback = tables?.checkpoint && !historical;
  const detail = fallback
    ? vertex.sourceMetadata?.objects?.find(
        (item) => item.kind === 'table' && item.fullName === path,
      )?.schema
    : saved;
  const original =
    !historical && !tables?.topics
      ? summarizeTableSchema(vertex.tableSchemas?.[path])
      : null;
  if (!detail?.columns?.length) {
    return {
      schema: original,
      historical: false,
      fallback: Boolean(fallback && original),
    };
  }
  const primaryKey = detail.primaryKey ?? [];
  const matchingPlan =
    original?.columns.length === detail.columns.length &&
    original.columns.every(
      (column, i) => column.name === detail.columns[i].name,
    )
      ? original
      : null;
  const schema: TableSchemaSummary = {
    comment: matchingPlan?.comment ?? '',
    partitionKeys: matchingPlan?.partitionKeys ?? [],
    constraintTypes: matchingPlan?.constraintTypes ?? [],
    primaryKey,
    columns: detail.columns.map((column, i) => ({
      name: column.name,
      dataType: columnType(column),
      nullable: column.nullable ?? null,
      primaryKey: primaryKey.includes(column.name),
      uniqueKey: matchingPlan?.columns[i].uniqueKey ?? false,
      defaultValue: matchingPlan?.columns[i].defaultValue ?? '-',
      comment: matchingPlan?.columns[i].comment ?? '',
    })),
  };
  return {schema, historical, fallback, detail};
}
