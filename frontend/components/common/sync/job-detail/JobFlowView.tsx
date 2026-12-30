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

'use client';

import {useMemo, useState} from 'react';
import {useLocale, useTranslations} from 'next-intl';
import type {SyncJobCDCDelay, SyncJobRealtime} from '@/lib/services/sync';
import {jobStatusLabelKey} from '../event-copy';
import {parseMetricNumber, toObject} from '../sync-studio-utils';
import {
  formatPercent,
  type DagVertex,
  type DagEdge,
  type MetricIndex,
  type RealtimeOverlay,
} from './dag-model';
import {
  FAIL,
  FlowScene,
  RollingCount,
  StatusGlyph,
  NEUTRAL,
  UP,
  WARN,
  useFlowMotion,
} from './migration-ledger';
import {FlowTrack, isFailedFlowEvent, useFlowEvents} from './FlowTrack';
import {
  flowTables,
  displayTableLabel,
  flowBranches,
  highlightedVertices,
  sourceFill,
  sinkFill,
  hasBackpressure,
  indexFlowEvents,
  failedVertices,
  groupEndpoints,
  metric,
} from './flow-model';

export interface FlowContext {
  active: boolean;
  eventsSupported: boolean;
  clusterId?: number;
  status: string;
  duration?: string;
  delay?: SyncJobCDCDelay;
  errorMessage?: string;
}

export interface Stage {
  ids?: number[];
  failed?: boolean;
  fill?: number;
  stacked?: boolean;
  highlighted?: boolean;
  dimmed?: boolean;

  type: 'source' | 'transform' | 'sink';
  label: string;
  tooltip?: string;
  onClick: () => void;
  count: number | null;
  activity?: string;
  tableLabel?: string;
  tableTooltip?: string;
}

interface FlowProps {
  jobId: number;
  context: FlowContext;
  running: boolean;
  vertices: DagVertex[];
  edges: DagEdge[];
  jobDag: unknown;
  metrics: unknown;
  metricIndex: MetricIndex;
  overlay?: RealtimeOverlay;
  realtime: SyncJobRealtime | null;
  onSelect: (id: number) => void;
}

function sum(values: (number | undefined)[]) {
  let total = 0;
  for (const value of values) {
    if (value == null || !Number.isFinite(value)) {
      return null;
    }
    total += value;
  }
  return values.length ? total : null;
}

export function flowStatusTone(status: string) {
  const key = jobStatusLabelKey(status);
  if (key === 'failed' || key === 'savepointFailed') {
    return FAIL;
  }
  if (key === 'failing') {
    return WARN;
  }
  if (key === 'canceled') {
    return NEUTRAL;
  }
  if (key === 'finished' || key === 'savepointDone') {
    return UP;
  }
  return undefined;
}

export function isUnlocatedFlowFailure(input: {
  failed: boolean;
  sourceCount: number;
  sinkCount: number;
  failureCount: number;
}) {
  return (
    input.failed &&
    (input.sourceCount > 1 || input.sinkCount > 1) &&
    input.failureCount === 0
  );
}

export interface FlowMetricSummary {
  read: number | null;
  written: number | null;
  qps: number | null;
  transform: number | null;
}

export function summarizeFlowMetrics(
  metrics: unknown,
  metricIndex: MetricIndex,
  vertices: DagVertex[],
  realtime: SyncJobRealtime | null,
): FlowMetricSummary {
  const root = toObject(metrics);
  const groups = {
    source: vertices.filter((v) => v.type === 'source'),
    transform: vertices.filter((v) => v.type === 'transform'),
    sink: vertices.filter((v) => v.type === 'sink'),
  };
  const totals = (
    key: string,
    field: 'readCount' | 'writeCount' | 'writeQps' | 'readQps',
    group: DagVertex[],
  ) => {
    const value = parseMetricNumber(root[key]);
    if (value !== null) {
      return Math.max(0, value);
    }
    const prefixes = new Set(group.map((v) => v.metricPrefix));
    return sum(
      Array.from(prefixes, (prefix) =>
        prefix ? metricIndex.vertices.get(prefix)?.[field] : undefined,
      ),
    );
  };
  const read = totals('SourceReceivedCount', 'readCount', groups.source);
  const written = totals('SinkWriteCount', 'writeCount', groups.sink);
  const qps =
    totals('SinkWriteQPS', 'writeQps', groups.sink) ??
    totals('SourceReceivedQPS', 'readQps', groups.source);
  const samples = new Map(
    realtime?.available
      ? realtime.vertices.map((v) => [
          v.vertex_id,
          v.points.at(-1)?.transformRecordsIn,
        ])
      : [],
  );
  return {
    read,
    written,
    qps,
    transform: groups.transform.length
      ? sum(groups.transform.map((v) => samples.get(v.vertexId)))
      : null,
  };
}

function transformLabel(
  connector: string,
  countLabel: (count: number) => string,
) {
  const names = Array.from(
    connector.matchAll(/Transform\[\d+\]\s*-\s*([^,\]]+)/gi),
    (match) => match[1].trim(),
  );
  if (names.length > 1) {
    return countLabel(names.length);
  }
  const name = names[0] ?? connector;
  return /^sql$/i.test(name) ? 'SqlTransform' : name;
}

export function JobFlowView({
  jobId,
  context,
  running,
  vertices,
  edges,
  jobDag,
  metrics,
  metricIndex,
  overlay,
  realtime,
  onSelect,
}: FlowProps) {
  const t = useTranslations('workbenchStudio');
  const locale = useLocale();
  const status = jobStatusLabelKey(context.status);
  const tJob = useTranslations('jobTable');
  const statusLabel = /^(cancel_requested|cancelling|canceling)$/i.test(
    context.status,
  )
    ? tJob('groups.stopping')
    : t(`jobEvents.status.${status}`);
  const failed = status === 'failed' || status === 'savepointFailed';
  const canceled = status === 'canceled';
  const live = running && status === 'running';
  const terminal = failed || canceled || status === 'finished' || status === 'savepointDone';
  const summary = summarizeFlowMetrics(
    metrics,
    metricIndex,
    vertices,
    realtime,
  );
  const {read, written, qps} = summary;
  const sources = vertices.filter((v) => v.type === 'source');
  const transforms = vertices.filter((v) => v.type === 'transform');
  const sinks = vertices.filter((v) => v.type === 'sink');
  const visiblePaths = (vertex: DagVertex) => vertex.sourceTables?.objects.size
    ? vertex.sourceTables.paths
    : flowTables(vertex, metricIndex);
  const allTablePaths = [...sources, ...sinks].flatMap(visiblePaths);
  const root = toObject(metrics);
  const sourceRate =
    metric(root.SourceReceivedQPS) ??
    sum(
      sources.map(
        (v) => metricIndex.vertices.get(v.metricPrefix ?? '')?.readQps,
      ),
    );
  const throughput = Math.max(qps ?? 0, sourceRate ?? 0);
  const moving = useFlowMotion(context.active && live, throughput);
  const pressure =
    live && hasBackpressure(read, written, root.IntermediateQueueSize);
  const data = useFlowEvents(jobId, context, live);
  const [highlight, setHighlight] = useState<number[]>([]);
  const [focus, setFocus] = useState<{ids: number[]; label: string}>();
  const targets = useMemo(
    () => indexFlowEvents(data.events, vertices, metricIndex),
    [data.events, vertices, metricIndex],
  );
  const failures =
    canceled || status === 'finished' || status === 'savepointDone'
      ? new Set<number>()
      : failedVertices(jobDag);
  for (const event of data.events) {
    const ids = targets.get(event.id)?.ids;
    if ((live || failed) && isFailedFlowEvent(event) && ids?.length) {
      const destinations = sinks.filter((v) => ids.includes(v.vertexId));
      if (ids.length === 1) {
        failures.add(ids[0]);
      } else if (destinations.length === 1) {
        failures.add(destinations[0].vertexId);
      }
    }
  }
  if (failed && sinks.length === 1 && !failures.size) {
    failures.add(sinks[0].vertexId);
  }
  const unlocatedFailure = isUnlocatedFlowFailure({
    failed,
    sourceCount: sources.length,
    sinkCount: sinks.length,
    failureCount: failures.size,
  });
  const left = groupEndpoints(sources, metricIndex, failures);
  const right = groupEndpoints(sinks, metricIndex, failures);
  const branches = flowBranches(left, right, edges, failures);
  const highlightedIds = highlightedVertices(highlight, transforms, edges);
  const matches = (v: DagVertex) => highlightedIds.has(v.vertexId);
  const hasHighlight = [...sources, ...sinks].some(matches);
  const stats = (v: DagVertex) =>
    metricIndex.vertices.get(v.metricPrefix ?? '');
  const volume = (group: DagVertex[], source: boolean) =>
    sum(
      group.map((v) => (source ? stats(v)?.readCount : stats(v)?.writeCount)),
    );
  const volumes = right.map((group) =>
    sinks.length === 1 ? written : volume(group, false),
  );
  const maximum =
    sinks.length > 1 ? Math.max(0, ...volumes.map((v) => v ?? 0)) : undefined;
  const levels = volumes.map((value) => sinkFill(value, read, maximum));
  const stage = (
    type: Stage['type'],
    group: DagVertex[],
    count: number | null,
    multiple = false,
  ): Stage => {
    const first = group[0];
    const ids = group.map((v) => v.vertexId);
    const busy = overlay?.busy.get(first.vertexId);
    const grouped = (size: number) =>
      t(`jobDetail.flow.${type}`, {count: size});
    const stacked = group.length > 1 && type !== 'transform';
    const tables =
      group.length === 1 && type !== 'transform'
        ? visiblePaths(first)
        : [];
    const tableLabel =
      first.sourceTables?.objects.size && tables[0]
        ? `${displayTableLabel(tables[0], allTablePaths)}${(first.sourceTables.count ?? 0) > 1 ? ` +${tables.length - 1}` : ''}`
        : tables.length > 1
          ? t('jobDetail.flow.tables', {count: tables.length})
          : tables[0]
            ? displayTableLabel(tables[0], allTablePaths)
            : undefined;
    const connector = multiple
      ? first.connector.replace(/-?MultiTable(?:Sink|Source)$/i, '') ||
        first.connector
      : first.connector;
    const label = stacked
      ? `+${grouped(group.length)}`
      : group.length > 1
        ? grouped(group.length)
        : type === 'transform'
          ? transformLabel(first.connector, grouped)
          : multiple && tableLabel
            ? tables.length === 1
              ? tableLabel
              : `${connector} · ${tableLabel}`
            : first.connector;
    const highlighted = group.some(matches);
    return {
      type,
      ids,
      count,
      stacked,
      label,
      highlighted,
      dimmed: hasHighlight && !highlighted,
      failed: group.some((v) => failures.has(v.vertexId)),
      tooltip:
        type === 'transform' || stacked
          ? group.map((v) => v.rawName).join('\n')
          : multiple
            ? tables.join('\n') || first.rawName
            : undefined,
      tableLabel: multiple ? undefined : tableLabel,
      tableTooltip: tables.join('\n'),
      onClick: () => {
        setFocus({ids, label});
        setHighlight(ids);
        onSelect(first.vertexId);
      },
      activity:
        group.length === 1 && busy != null
          ? `${t('jobDetail.col.busy')} ${formatPercent(busy)}`
          : undefined,
    };
  };
  const sourceStages = left.map((group, i) => {
    const rate =
      sources.length === 1
        ? (sourceRate ?? metric(stats(group[0])?.readQps))
        : sum(group.map((v) => stats(v)?.readQps));
    const target = Math.max(
      0,
      ...branches.filter((b) => b.from === i).map((b) => levels[b.to]),
    );
    return {
      ...stage(
        'source',
        group,
        sources.length === 1 ? read : volume(group, true),
        sources.length > 1,
      ),
      fill: sourceFill(
        rate,
        status === 'finished' || status === 'savepointDone',
        pressure,
        target,
      ),
    };
  });
  const sinkStages = right.map((group, i) => {
    const incoming = branches.filter((b) => b.to === i);
    return {
      ...stage('sink', group, volumes[i], sinks.length > 1),
      fill: levels[i],
      failed:
        group.some((v) => failures.has(v.vertexId)) ||
        (incoming.length > 0 && incoming.every((b) => b.failed)),
    };
  });
  const transform = transforms.length
    ? stage('transform', transforms, summary.transform)
    : undefined;
  const delay = context.delay?.fresh ? context.delay.latest_ms : undefined;
  const glyph = failed
    ? 'failed'
    : status === 'finished' || status === 'savepointDone'
      ? 'done'
      : status === 'canceled'
        ? 'canceled'
        : live
          ? 'up'
          : 'pending';
  return (
    <div
      className='@container flex min-h-full w-full @[560px]:h-full @[560px]:min-h-[424px] flex-col text-foreground'
      data-testid='job-flow'
    >
      <FlowScene
        sources={sourceStages}
        sinks={sinkStages}
        branches={branches}
        transform={transform}
        moving={moving}
        finished={status === 'finished' || status === 'savepointDone'}
        failed={failed}
        canceled={canceled}
        unlocatedFailure={unlocatedFailure}
        qps={throughput}
      >
        <header className='pointer-events-none relative z-[1] flex min-h-[76px] items-start justify-between gap-3 px-4 pt-3 @[720px]:px-6 @[720px]:pt-4'>
          <div className='min-w-0 text-xs text-muted-foreground @[850px]:max-w-[39%]'>
            <span>{t('jobDetail.flow.written')}</span>
            <div className='mt-1 flex flex-wrap items-center gap-x-3 font-mono tabular-nums'>
              <RollingCount
                text={written === null ? '–' : written.toLocaleString(locale)}
                moving={moving}
              />
              {live ? (
                <span className='flex flex-wrap gap-x-3'>
                  {qps !== null && (
                    <span className='whitespace-nowrap'>
                      {qps.toLocaleString(locale, {maximumFractionDigits: 2})}{' '}
                      {t('metricFlowRowsPerSecondUnit')}
                    </span>
                  )}
                  {pressure && (
                    <span className='whitespace-nowrap text-(--warning)'>
                      {t('jobDetail.flow.pressure')}
                    </span>
                  )}
                  {delay != null && (
                    <span className='whitespace-nowrap'>
                      {t('jobEvents.delayValue', {
                        value: `${delay.toLocaleString(locale)} ms`,
                      })}
                    </span>
                  )}
                </span>
              ) : (
                <span>
                  {terminal && context.duration
                    ? t('jobDetail.flow.terminal', {
                        status: statusLabel,
                        duration: context.duration,
                      })
                    : statusLabel}
                </span>
              )}
            </div>
          </div>
          <StatusGlyph
            label={statusLabel}
            name={glyph}
            tone={live ? UP : flowStatusTone(context.status)}
            reduceMotion={!moving}
          />
        </header>
      </FlowScene>
      <FlowTrack
        context={context}
        data={data}
        linkage={{targets, highlight: setHighlight}}
        focus={focus}
        clear={() => {
          setFocus(undefined);
          setHighlight([]);
        }}
        moving={moving}
        failed={failed}
        canceled={canceled}
        unlocatedFailure={unlocatedFailure}
        stages={[
          ...sourceStages,
          ...(transform ? [transform] : []),
          ...sinkStages,
        ]}
      />
    </div>
  );
}
