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

import {useLocale, useTranslations} from 'next-intl';
import type {SyncJobCDCDelay, SyncJobRealtime} from '@/lib/services/sync';
import {jobStatusLabelKey} from '../event-copy';
import {parseMetricNumber, toObject} from '../sync-studio-utils';
import {
  formatPercent,
  type DagVertex,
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
  useFlowMotion,
} from './migration-ledger';
import {FlowTrack} from './FlowTrack';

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
  if (key === 'failed') {
    return FAIL;
  }
  if (key === 'canceled') {
    return NEUTRAL;
  }
  if (key === 'finished') {
    return UP;
  }
  return undefined;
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

function concreteTablePaths(vertex: DagVertex) {
  return Array.from(
    new Set(
      vertex.tablePaths
        .map((path) => path.trim())
        .filter((path) => path.length > 0 && !/[*?\[\]]/.test(path)),
    ),
  );
}

function tableLabelForGroup(
  group: DagVertex[],
  countLabel: (count: number) => string,
) {
  if (group.length !== 1) {
    return undefined;
  }
  const tables = concreteTablePaths(group[0]);
  if (tables.length === 1) {
    return {label: tables[0], tooltip: tables[0]};
  }
  if (tables.length > 1) {
    return {label: countLabel(tables.length), tooltip: tables.join('\n')};
  }
  return undefined;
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
  metrics,
  metricIndex,
  overlay,
  realtime,
  onSelect,
}: FlowProps) {
  const t = useTranslations('workbenchStudio');
  const locale = useLocale();
  const status = jobStatusLabelKey(context.status);
  const statusLabel = t(`jobEvents.status.${status}`);
  const failed = status === 'failed';
  const canceled = status === 'canceled';
  const live = running && status === 'running';
  const terminal = failed || canceled || status === 'finished';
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
  const moving = useFlowMotion(context.active && live, qps ?? 0);
  const stage = (
    type: Stage['type'],
    group: DagVertex[],
    count: number | null,
  ): Stage => {
    const first = group[0];
    const busy = overlay?.busy.get(first.vertexId);
    const grouped = (size: number) =>
      t(`jobDetail.flow.${type}`, {count: size});
    return {
      type,
      count,
      label:
        group.length > 1
          ? grouped(group.length)
          : type === 'transform'
            ? transformLabel(first.connector, grouped)
            : first.connector,
      tooltip:
        type === 'transform'
          ? group.map((v) => v.rawName).join('\n')
          : undefined,
      ...(() => {
        const table = tableLabelForGroup(group, (count) =>
          t('jobDetail.flow.tables', {count}),
        );
        return table
          ? {tableLabel: table.label, tableTooltip: table.tooltip}
          : {};
      })(),
      onClick: () => onSelect(first.vertexId),
      activity:
        group.length === 1 && busy != null
          ? `${t('jobDetail.col.busy')} ${formatPercent(busy)}`
          : undefined,
    };
  };
  const source = stage('source', sources, read);
  const sink = stage('sink', sinks, written);
  const transform = transforms.length
    ? stage('transform', transforms, summary.transform)
    : undefined;
  const delay = context.delay?.fresh ? context.delay.latest_ms : undefined;
  const glyph = failed
    ? 'failed'
    : status === 'finished'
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
        source={source}
        sink={sink}
        transform={transform}
        moving={moving}
        failed={failed}
        canceled={canceled}
        qps={qps ?? 0}
        read={read ?? 0}
        written={written ?? 0}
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
        jobId={jobId}
        context={context}
        running={live}
        moving={moving}
        failed={failed}
        canceled={canceled}
        stages={transform ? [source, transform, sink] : [source, sink]}
      />
    </div>
  );
}
