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
  SyncJSON,
  SyncSourceMetadata,
  SyncJobRealtime,
  SyncRealtimeVertex,
  SyncSinkSaveModePreviewTable,
} from '@/lib/services/sync';
import type {SourceTables} from './source-tables';
import {buildMetricTableAlignment} from '../metric-table-alignment';

export type DagVertexType = 'source' | 'transform' | 'sink' | string;

export interface DagVertex {
  vertexId: number;
  type: DagVertexType;
  displayName: string;
  connector: string;
  rawName: string;
  pipeline?: number;
  metricPrefix?: string;
  tablePaths: string[];
  sourceMetadata?: SyncSourceMetadata;
  sourceTables?: SourceTables;
  tableColumns?: Record<string, string[]>;
  tableSchemas?: Record<string, SyncJSON>;
  saveModePreviews?: Record<string, SyncSinkSaveModePreviewTable>;
  saveModeWarnings?: string[];
  planMatched?: boolean;
}

export interface DagEdge {
  id: string;
  source: number;
  target: number;
}

export interface DagGraph {
  vertices: DagVertex[];
  edges: DagEdge[];
  envOptions: Record<string, string>;
}

export interface TableStats {
  readCount?: number;
  readBytes?: number;
  readQps?: number;
  writeCount?: number;
  writeBytes?: number;
  writeQps?: number;
  committedCount?: number;
}

export interface MetricIndex {
  tables: Map<string, Map<string, TableStats>>;
  vertices: Map<string, TableStats>;
}

export interface RealtimeOverlay {
  busy: Map<number, number>;
  backpressured: Map<number, number>;
  edgeBackpressure: Map<string, number>;
}

const PIPELINE_WRAPPER = /^pipeline-(\d+)\s*\[(.*)\]\s*$/i;
const METRIC_PREFIX = /^((?:Source|Sink|Transform)\[\d+\])/i;
const TABLE_METRIC_KEY = /^((?:Source|Sink|Transform)\[\d+\])\.(.+)$/i;

function toObject(value: unknown): Record<string, unknown> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) {
    return {};
  }
  return value as Record<string, unknown>;
}

function toNumber(value: unknown): number | undefined {
  if (typeof value === 'number') {
    return Number.isFinite(value) ? value : undefined;
  }
  if (typeof value === 'string' && value.trim() !== '') {
    const parsed = Number(value);
    return Number.isFinite(parsed) ? parsed : undefined;
  }
  return undefined;
}

export function parseVertexName(raw: string): {
  displayName: string;
  connector: string;
  pipeline?: number;
  metricPrefix?: string;
} {
  const trimmed = raw.trim();
  const wrapped = PIPELINE_WRAPPER.exec(trimmed);
  const displayName = (wrapped ? wrapped[2].trim() : trimmed) || trimmed;
  const pipeline = wrapped ? Number(wrapped[1]) : undefined;
  const prefix = METRIC_PREFIX.exec(displayName);
  const connector = prefix ? displayName.slice(prefix[1].length).replace(/^[-\s]+/, '') : displayName;
  return {
    displayName,
    connector: connector || displayName,
    pipeline: Number.isFinite(pipeline) ? pipeline : undefined,
    metricPrefix: prefix ? prefix[1] : undefined,
  };
}

export function normalizeJobDag(jobDag: unknown): DagGraph {
  const root = toObject(jobDag);
  const rawMap = root.vertexInfoMap;
  const rawList = Array.isArray(rawMap) ? rawMap : Object.values(toObject(rawMap));
  const vertices: DagVertex[] = [];
  const seen = new Set<number>();
  for (const item of rawList) {
    const entry = toObject(item);
    const vertexId = Number(entry.vertexId);
    if (!Number.isFinite(vertexId) || seen.has(vertexId)) {
      continue;
    }
    seen.add(vertexId);
    const sourceName = String(entry.type).toLowerCase() === 'source' && /^pipeline-\d+\s+\[Source\[/i.test(String(entry.vertexName)) ? entry.vertexName : undefined;
    const rawName = String(sourceName || entry.connectorType || entry.vertexName || entry.name || `#${vertexId}`);
    const parsed = parseVertexName(rawName);
    const tablePaths = Array.isArray(entry.tablePaths)
      ? Array.from(new Set(entry.tablePaths.map((path) => String(path)).filter(Boolean)))
      : [];
    vertices.push({
      vertexId,
      type: String(entry.type || 'transform').toLowerCase(),
      displayName: parsed.displayName,
      connector: parsed.connector,
      rawName,
      pipeline: parsed.pipeline,
      metricPrefix: parsed.metricPrefix,
      tablePaths,
      sourceMetadata: entry.sourceMetadata as SyncSourceMetadata | undefined,
      tableColumns: entry.tableColumns ? (toObject(entry.tableColumns) as Record<string, string[]>) : undefined,
      tableSchemas: entry.tableSchemas ? (toObject(entry.tableSchemas) as Record<string, SyncJSON>) : undefined,
      saveModePreviews: entry.saveModePreviews
        ? (toObject(entry.saveModePreviews) as Record<string, SyncSinkSaveModePreviewTable>)
        : undefined,
      saveModeWarnings: Array.isArray(entry.saveModeWarnings)
        ? entry.saveModeWarnings.map((warning) => String(warning))
        : undefined,
    });
  }
  vertices.sort((left, right) => left.vertexId - right.vertexId);

  const edges: DagEdge[] = [];
  const edgeIds = new Set<string>();
  const pipelines = Object.entries(toObject(root.pipelineEdges)).sort(
    ([left], [right]) => Number(left) - Number(right),
  );
  const membership = new Map<number, Set<number>>();
  for (const [pipelineId, list] of pipelines) {
    if (!Array.isArray(list)) {
      continue;
    }
    for (const rawEdge of list) {
      const edge = toObject(rawEdge);
      const source = Number(edge.inputVertexId);
      const target = Number(edge.targetVertexId);
      if (!seen.has(source) || !seen.has(target)) {
        continue;
      }
      if (Number(pipelineId) > 0) {
        const ids = membership.get(source) ?? new Set<number>();
        ids.add(Number(pipelineId));
        membership.set(source, ids);
      }
      const id = `${source}->${target}`;
      if (edgeIds.has(id)) {
        continue;
      }
      edgeIds.add(id);
      edges.push({id, source, target});
    }
  }

  for (const vertex of vertices) {
    const ids = membership.get(vertex.vertexId);
    if (vertex.type === 'source' && !vertex.pipeline && ids?.size === 1) {
      vertex.pipeline = [...ids][0];
    }
  }
  const envOptions: Record<string, string> = {};
  for (const [key, value] of Object.entries(toObject(root.envOptions))) {
    envOptions[key] = typeof value === 'string' ? value : JSON.stringify(value);
  }
  return {vertices, edges, envOptions};
}

function sameTables(left: string[], right: string[]): boolean {
  if (left.length !== right.length || left.length === 0) {
    return false;
  }
  const set = new Set(left);
  return right.every((path) => set.has(path));
}

export function mergeRuntimeWithPlan(runtime: DagGraph, plan: DagGraph | null | undefined): DagGraph {
  if (!plan || plan.vertices.length === 0) {
    return runtime;
  }
  const used = new Set<number>();
  const pick = (predicate: (candidate: DagVertex) => boolean) =>
    plan.vertices.find((candidate) => !used.has(candidate.vertexId) && predicate(candidate));

  const vertices = runtime.vertices.map((vertex) => {
    const isSource = vertex.type === 'source';
    const sources = isSource ? plan.vertices.filter(item => item.type === 'source' && item.displayName === vertex.displayName) : [];
    const sourceMatch = sources.length === 1 && runtime.vertices.filter(v => v.type === 'source' && v.displayName === vertex.displayName).length === 1 &&
      (!sources[0].sourceMetadata || sources[0].sourceMetadata.source?.actionName === vertex.displayName) ? sources[0] : undefined;
    if (isSource && !sourceMatch && (vertex.metricPrefix || plan.vertices.some(item => item.type === 'source' && item.sourceMetadata))) {
      return {...vertex, sourceMetadata: undefined, planMatched: false};
    }
    const match = sourceMatch ??
      pick((candidate) => candidate.vertexId === vertex.vertexId && candidate.type === vertex.type) ??
      pick((candidate) => candidate.type === vertex.type && sameTables(candidate.tablePaths, vertex.tablePaths)) ??
      pick(
        (candidate) =>
          candidate.type === vertex.type &&
          Boolean(candidate.metricPrefix) &&
          candidate.metricPrefix === vertex.metricPrefix,
      );
    if (!match) {
      return {...vertex, planMatched: false};
    }
    used.add(match.vertexId);
    return {
      ...vertex,
      metricPrefix: vertex.metricPrefix ?? match.metricPrefix,
      tablePaths: vertex.tablePaths.length > 0 ? vertex.tablePaths : match.tablePaths,
      sourceMetadata: sourceMatch?.sourceMetadata,
      tableColumns: match.tableColumns,
      tableSchemas: match.tableSchemas,
      saveModePreviews: match.saveModePreviews,
      saveModeWarnings: match.saveModeWarnings,
      planMatched: true,
    };
  });
  return {...runtime, vertices};
}

const TABLE_METRIC_FIELDS: Array<[string, keyof TableStats]> = [
  ['TableSourceReceivedCount', 'readCount'],
  ['TableSourceReceivedBytes', 'readBytes'],
  ['TableSourceReceivedQPS', 'readQps'],
  ['TableSinkWriteCount', 'writeCount'],
  ['TableSinkWriteBytes', 'writeBytes'],
  ['TableSinkWriteQPS', 'writeQps'],
  ['TableSinkCommittedCount', 'committedCount'],
];

const JOB_METRIC_FIELDS: Array<[string, keyof TableStats]> = [
  ['SourceReceivedCount', 'readCount'],
  ['SourceReceivedBytes', 'readBytes'],
  ['SourceReceivedQPS', 'readQps'],
  ['SinkWriteCount', 'writeCount'],
  ['SinkWriteBytes', 'writeBytes'],
  ['SinkWriteQPS', 'writeQps'],
  ['SinkCommittedCount', 'committedCount'],
];

function addStat(target: TableStats, field: keyof TableStats, value: number) {
  target[field] = (target[field] ?? 0) + value;
}

export function buildMetricIndex(metrics: unknown, vertices: DagVertex[] = []): MetricIndex {
  const root = toObject(metrics);
  const tables = new Map<string, Map<string, TableStats>>();
  const totals = new Map<string, TableStats>();
  const alignment = buildMetricTableAlignment(vertices, root);
  for (const [metricKey, field] of TABLE_METRIC_FIELDS) {
    const endpoint = metricKey.startsWith('TableSource') ? alignment.source : alignment.sink;
    for (const [rawKey, rawValue] of Object.entries(toObject(root[metricKey]))) {
      const match = TABLE_METRIC_KEY.exec(rawKey);
      const value = toNumber(rawValue);
      if (!match && !endpoint?.metricPrefix) {
        continue;
      }
      if (value === undefined) {
        continue;
      }
      const prefix = endpoint?.metricPrefix || (match?.[1] as string);
      const table = endpoint?.tablePath || (match?.[2] as string);
      let byTable = tables.get(prefix);
      if (!byTable) {
        byTable = new Map();
        tables.set(prefix, byTable);
      }
      const stats = byTable.get(table) ?? {};
      addStat(stats, field, value);
      byTable.set(table, stats);
      const total = totals.get(prefix) ?? {};
      addStat(total, field, value);
      totals.set(prefix, total);
    }
  }

  for (const type of ['source', 'sink'] as const) {
    const ofType = vertices.filter((vertex) => vertex.type === type);
    if (ofType.length !== 1 || !ofType[0].metricPrefix) {
      continue;
    }
    const fallback: TableStats = {};
    for (const [metricKey, field] of JOB_METRIC_FIELDS) {
      const isSourceField = metricKey.startsWith('Source');
      if (isSourceField !== (type === 'source')) {
        continue;
      }
      const value = toNumber(root[metricKey]);
      if (value !== undefined) {
        fallback[field] = value;
      }
    }
    if (Object.keys(fallback).length === 0) {
      continue;
    }
    const prefix = ofType[0].metricPrefix as string;
    const existing = totals.get(prefix);
    if (!existing) {
      totals.set(prefix, fallback);
      if (ofType[0].tablePaths.length === 1) {
        let byTable = tables.get(prefix);
        if (!byTable) {
          byTable = new Map();
          tables.set(prefix, byTable);
        }
        byTable.set(ofType[0].tablePaths[0], {...fallback});
      }
      continue;
    }
    const countField = type === 'source' ? 'readCount' : 'writeCount';
    if ((fallback[countField] ?? 0) > (existing[countField] ?? 0)) {
      totals.set(prefix, {...existing, ...fallback});
      const byTable = tables.get(prefix);
      if (ofType[0].tablePaths.length === 1 && byTable?.size === 1) {
        const [table, tableStats] = [...byTable.entries()][0];
        if ((fallback[countField] ?? 0) > (tableStats[countField] ?? 0)) {
          byTable.set(table, {...tableStats, ...fallback});
        }
      }
    }
  }
  return {tables, vertices: totals};
}

export function latestVertexBusy(vertex: SyncRealtimeVertex): number | null {
  const point = vertex.points[vertex.points.length - 1];
  if (!point) {
    return null;
  }
  switch (vertex.type) {
    case 'source':
      return point.sourceReadRatio ?? null;
    case 'transform':
      return point.transformBusyRatio ?? null;
    case 'sink':
      return point.sinkBusyRatio ?? null;
    default:
      return null;
  }
}

export function buildRealtimeOverlay(realtime: SyncJobRealtime | null | undefined, edges: DagEdge[]): RealtimeOverlay {
  const busy = new Map<number, number>();
  const backpressured = new Map<number, number>();
  const edgeBackpressure = new Map<string, number>();
  if (!realtime?.available) {
    return {busy, backpressured, edgeBackpressure};
  }
  for (const vertex of realtime.vertices) {
    const value = latestVertexBusy(vertex);
    if (typeof value === 'number' && Number.isFinite(value)) {
      busy.set(vertex.vertex_id, value);
    }
  }
  const byTarget = new Map<number, number>();
  for (const edge of realtime.edges) {
    const point = edge.points[edge.points.length - 1];
    const value = point?.bpRatio;
    if (typeof value !== 'number' || !Number.isFinite(value)) {
      continue;
    }
    const clamped = Math.min(1, Math.max(0, value));
    byTarget.set(edge.target_vertex_id, Math.max(byTarget.get(edge.target_vertex_id) ?? 0, clamped));
  }
  for (const edge of edges) {
    const value = byTarget.get(edge.target);
    if (value === undefined) {
      continue;
    }
    edgeBackpressure.set(edge.id, value);
    backpressured.set(edge.source, Math.max(backpressured.get(edge.source) ?? 0, value));
  }
  return {busy, backpressured, edgeBackpressure};
}

type RGB = [number, number, number];

function hexToRgb(hex: string): RGB {
  const value = parseInt(hex.slice(1), 16);
  return [(value >> 16) & 255, (value >> 8) & 255, value & 255];
}

function blendRgb(from: RGB, to: RGB, ratio: number): RGB {
  const p = Math.min(1, Math.max(0, ratio));
  return [0, 1, 2].map((index) => Math.round(from[index] + (to[index] - from[index]) * p)) as RGB;
}

const FLINK_DEFAULT = hexToRgb('#1890ff');
const FLINK_BUSY = hexToRgb('#ee2222');
const FLINK_BACKPRESSURED = hexToRgb('#888888');

export function nodeColors(
  busy?: number | null,
  backpressured?: number | null,
): {border: string; background: string; intensity: number} | null {
  const hue = blendNodeHue(busy, backpressured);
  if (!hue) {
    return null;
  }
  const [r, g, b] = hue.rgb;
  const alpha = 0.03 + 0.25 * hue.intensity;
  return {border: `rgb(${r}, ${g}, ${b})`, background: `rgba(${r}, ${g}, ${b}, ${alpha.toFixed(3)})`, intensity: hue.intensity};
}

function blendNodeHue(busy?: number | null, backpressured?: number | null): {rgb: RGB; intensity: number} | null {
  const hasBusy = typeof busy === 'number' && Number.isFinite(busy);
  const hasBp = typeof backpressured === 'number' && Number.isFinite(backpressured);
  if (!hasBusy && !hasBp) {
    return null;
  }
  let color = FLINK_DEFAULT;
  if (hasBusy) {
    color = blendRgb(color, FLINK_BUSY, busy as number);
  }
  if (hasBp) {
    color = blendRgb(color, FLINK_BACKPRESSURED, backpressured as number);
  }
  const intensity = Math.min(1, Math.max(0, hasBusy ? (busy as number) : 0, hasBp ? (backpressured as number) : 0));
  return {rgb: color, intensity};
}

export type DagTheme = 'light' | 'dark';

const WHITE: RGB = [255, 255, 255];
const DARK_CARD: RGB = [24, 24, 27];

export function nodeSurface(
  busy: number | null | undefined,
  backpressured: number | null | undefined,
  theme: DagTheme,
): {border: string; background: string} {
  const hue = blendNodeHue(busy, backpressured);
  const intensity = hue?.intensity ?? 0;
  const color = hue?.rgb ?? FLINK_DEFAULT;
  const dark = theme === 'dark';
  const base = dark ? DARK_CARD : WHITE;
  const fill = blendRgb(base, color, dark ? 0.12 + 0.16 * intensity : 0.08 + 0.12 * intensity);
  const border = blendRgb(base, color, 0.45 + 0.4 * intensity);
  return {background: `rgb(${fill.join(', ')})`, border: `rgb(${border.join(', ')})`};
}

export function backpressureTone(ratio: number): string {
  if (ratio <= 0) {
    return 'text-muted-foreground';
  }
  if (ratio < 0.05) {
    return 'text-emerald-600 dark:text-emerald-400';
  }
  if (ratio < 0.2) {
    return 'text-yellow-600 dark:text-yellow-400';
  }
  if (ratio < 0.5) {
    return 'text-orange-600 dark:text-orange-400';
  }
  return 'text-red-600 dark:text-red-400';
}

export function backpressureStroke(ratio: number | undefined): string | undefined {
  if (ratio === undefined || ratio <= 0) {
    return undefined;
  }
  if (ratio < 0.05) {
    return '#10b981';
  }
  if (ratio < 0.2) {
    return '#eab308';
  }
  if (ratio < 0.5) {
    return '#f97316';
  }
  return '#ef4444';
}

export function middleEllipsis(text: string, maxChars: number): string {
  if (maxChars < 5 || text.length <= maxChars) {
    return text;
  }
  const head = Math.ceil((maxChars - 1) * 0.4);
  const tail = maxChars - 1 - head;
  return `${text.slice(0, head)}…${text.slice(text.length - tail)}`;
}

export function shortTablePath(path: string, maxChars: number): string {
  const parts = path.split('.');
  const short = parts.length >= 3 ? parts.slice(1).join('.') : path;
  return middleEllipsis(short, maxChars);
}

export function formatPercent(value: number | null | undefined): string {
  if (typeof value !== 'number' || !Number.isFinite(value)) {
    return 'N/A';
  }
  return `${Math.round(value * 100)}%`;
}

export function formatCount(value: number | null | undefined): string {
  if (typeof value !== 'number' || !Number.isFinite(value)) {
    return '-';
  }
  const abs = Math.abs(value);
  if (abs >= 1e9) {
    return `${(value / 1e9).toFixed(1)}B`;
  }
  if (abs >= 1e6) {
    return `${(value / 1e6).toFixed(1)}M`;
  }
  if (abs >= 1e4) {
    return `${(value / 1e3).toFixed(1)}k`;
  }
  return abs >= 100 || Number.isInteger(value) ? String(Math.round(value)) : value.toFixed(1);
}

export function formatBytes(value: number | null | undefined): string {
  if (typeof value !== 'number' || !Number.isFinite(value)) {
    return '-';
  }
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let size = value;
  let unit = 0;
  while (Math.abs(size) >= 1024 && unit < units.length - 1) {
    size /= 1024;
    unit += 1;
  }
  return `${unit === 0 ? Math.round(size) : size.toFixed(1)} ${units[unit]}`;
}

export function structureKey(graph: DagGraph): string {
  return `${graph.vertices.map((vertex) => `${vertex.vertexId}:${vertex.type}`).join(',')}|${graph.edges
    .map((edge) => edge.id)
    .join(',')}`;
}

export function filterTables(paths: string[], query: string): string[] {
  const keyword = query.trim().toLowerCase();
  if (!keyword) {
    return paths;
  }
  return paths.filter((path) => path.toLowerCase().includes(keyword));
}
