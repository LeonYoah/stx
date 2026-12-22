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
  Ledger,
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
  delay?: SyncJobCDCDelay;
  errorMessage?: string;
}

export interface Stage {
  type: 'source' | 'transform' | 'sink';
  label: string;
  onClick: () => void;
  count: number | null;
  activity?: string;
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
  const failed = status === 'failed';
  const canceled = status === 'canceled';
  const live =
    running && !failed && status !== 'finished' && status !== 'canceled';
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
  const moving = useFlowMotion(
    context.active && live && qps !== null && qps > 0,
  );
  const stage = (
    type: Stage['type'],
    group: DagVertex[],
    count: number | null,
  ): Stage => {
    const first = group[0];
    const busy = overlay?.busy.get(first.vertexId);
    return {
      type,
      count,
      label:
        group.length === 1
          ? first.connector
          : t(`jobDetail.flow.${type}`, {count: group.length}),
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
    <Ledger>
      <header className='px-4 pt-3.5 pb-3'>
        <div className='flex items-center justify-between gap-3 text-sm text-muted-foreground'>
          <span>{t('jobDetail.flow.written')}</span>
          <StatusGlyph
            label={t(`jobEvents.status.${live ? 'running' : status}`)}
            name={glyph}
            tone={
              failed
                ? FAIL
                : canceled
                  ? NEUTRAL
                  : live || status === 'finished'
                    ? UP
                    : undefined
            }
            reduceMotion={!moving}
          />
        </div>
        <div className='mt-1.5 flex flex-wrap items-baseline gap-x-3 gap-y-1 font-mono tabular-nums'>
          <RollingCount
            text={written === null ? '–' : written.toLocaleString(locale)}
            moving={moving}
          />
          <span className='flex flex-wrap gap-x-3 text-xs text-muted-foreground'>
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
        </div>
      </header>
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
      />
      <FlowTrack
        jobId={jobId}
        context={context}
        running={live}
        moving={moving}
        failed={failed}
        canceled={canceled}
        stages={transform ? [source, transform, sink] : [source, sink]}
      />
    </Ledger>
  );
}
