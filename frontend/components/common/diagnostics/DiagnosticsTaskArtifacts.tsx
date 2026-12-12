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

import {startTransition, useEffect, useState} from 'react';
import {AlertTriangle} from 'lucide-react';
import {useTranslations} from 'next-intl';
import services from '@/lib/services';
import {cn} from '@/lib/utils';
import type {
  DiagnosticsArtifact,
  DiagnosticsArtifactListData,
  DiagnosticsLiveResult,
  DiagnosticsResourceCode,
} from '@/lib/services/diagnostics';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import {TruncatedText} from '@/components/common/layout';

type LiveArtifactResource = Extract<
  DiagnosticsResourceCode,
  'thread_cpu' | 'gc_stat' | 'vm_info'
>;

type LoadedLiveArtifact = {
  path: string;
  resource: LiveArtifactResource;
  result: DiagnosticsLiveResult;
};

type DiagnosticsTaskArtifactsProps = {
  taskId: number;
  className?: string;
};

function artifactResource(path: string): LiveArtifactResource | null {
  if (!path.startsWith('jvm-live/')) {
    return null;
  }
  const base = path.split('/').pop() || '';
  if (base.startsWith('thread-cpu-')) {
    return 'thread_cpu';
  }
  if (base.startsWith('gc-stat-')) {
    return 'gc_stat';
  }
  if (base.startsWith('vm-info-')) {
    return 'vm_info';
  }
  return null;
}

function numericValue(value: unknown): number {
  const parsed = Number(value);
  return Number.isFinite(parsed) ? parsed : 0;
}

function textValue(value: unknown): string {
  return typeof value === 'string' ? value : '';
}

function formatJvmBytesFlag(raw: string): string {
  const trimmed = raw.trim();
  if (!/^\d+$/.test(trimmed)) {
    return trimmed;
  }
  const bytes = Number(trimmed);
  if (!Number.isFinite(bytes) || bytes <= 0) {
    return trimmed;
  }
  const gib = 1024 * 1024 * 1024;
  const mib = 1024 * 1024;
  const kib = 1024;
  if (bytes % gib === 0) {
    return `${bytes / gib}g`;
  }
  if (bytes % mib === 0) {
    return `${bytes / mib}m`;
  }
  if (bytes % kib === 0) {
    return `${bytes / kib}k`;
  }
  return trimmed;
}

function heapSummary(flags: string): string {
  const tokens = flags.split(/\s+/).filter(Boolean);
  let xms = '';
  let xmx = '';
  let gc = '';
  for (const token of tokens) {
    if (token.startsWith('-Xms')) {
      xms = token;
    } else if (token.startsWith('-Xmx')) {
      xmx = token;
    } else if (token.startsWith('-XX:InitialHeapSize=') && !xms) {
      xms = `-Xms${formatJvmBytesFlag(token.slice('-XX:InitialHeapSize='.length))}`;
    } else if (token.startsWith('-XX:MaxHeapSize=') && !xmx) {
      xmx = `-Xmx${formatJvmBytesFlag(token.slice('-XX:MaxHeapSize='.length))}`;
    } else if (token.startsWith('-XX:+Use') && token.endsWith('GC')) {
      gc = token.replace('-XX:+Use', '');
    }
  }
  const heap = [xms, xmx].filter(Boolean);
  if (heap.length === 0) {
    return gc;
  }
  return `${heap.join(' ')}${gc ? ` · ${gc}` : ''}`;
}

function artifactTarget(result: DiagnosticsLiveResult): string {
  return result.pod_name || result.host_name || result.role || '';
}

function formatArtifactSize(size: number): string {
  if (!Number.isFinite(size) || size < 0) {
    return '-';
  }
  if (size >= 1024 * 1024) {
    return `${(size / 1024 / 1024).toFixed(1)} MiB`;
  }
  if (size >= 1024) {
    return `${(size / 1024).toFixed(1)} KiB`;
  }
  return `${size} B`;
}

const artifactListCache = new Map<number, Promise<DiagnosticsArtifactListData>>();
const artifactTextCache = new Map<string, Promise<string>>();

function cachedPromise<K, V>(
  cache: Map<K, Promise<V>>,
  key: K,
  factory: () => Promise<V>,
): Promise<V> {
  const hit = cache.get(key);
  if (hit) {
    return hit;
  }
  if (cache.size >= 100) {
    const oldest = cache.keys().next();
    if (!oldest.done) {
      cache.delete(oldest.value);
    }
  }
  const promise = factory().catch((error) => {
    cache.delete(key);
    throw error;
  });
  cache.set(key, promise);
  return promise;
}

function listTaskArtifactsCached(taskId: number) {
  return cachedPromise(artifactListCache, taskId, () =>
    services.diagnostics.listTaskArtifacts(taskId),
  );
}

function readTaskArtifactTextCached(taskId: number, path: string) {
  return cachedPromise(artifactTextCache, `${taskId}:${path}`, () =>
    services.diagnostics.readTaskArtifactText(taskId, path),
  );
}

export function DiagnosticsTaskArtifacts({
  taskId,
  className,
}: DiagnosticsTaskArtifactsProps) {
  const t = useTranslations('diagnosticsCenter.live');
  const ta = useTranslations('diagnosticsCenter.artifacts');
  const tp = useTranslations('diagnosticsCenter.resourceParams');
  const [files, setFiles] = useState<DiagnosticsArtifact[]>([]);
  const [artifacts, setArtifacts] = useState<LoadedLiveArtifact[]>([]);
  const [selectedStackKey, setSelectedStackKey] = useState('');
  const [loading, setLoading] = useState(false);
  const [loadError, setLoadError] = useState('');

  useEffect(() => {
    if (!taskId) {
      return;
    }
    let active = true;
    setLoading(true);
    setLoadError('');
    setFiles([]);
    setArtifacts([]);
    setSelectedStackKey('');
    const load = async () => {
      try {
        const list = await listTaskArtifactsCached(taskId);
        const items = Array.isArray(list.items) ? list.items : [];
        const liveItems = items
          .map((item) => ({item, resource: artifactResource(item.path)}))
          .filter(
            (
              item,
            ): item is {
              item: DiagnosticsArtifact;
              resource: LiveArtifactResource;
            } => item.resource !== null,
          );
        const loaded = (
          await Promise.all(
            liveItems.map(async ({item, resource}) => {
              try {
                const text = await readTaskArtifactTextCached(
                  taskId,
                  item.path,
                );
                return {
                  path: item.path,
                  resource,
                  result: JSON.parse(text) as DiagnosticsLiveResult,
                };
              } catch {
                return null;
              }
            }),
          )
        ).filter((item): item is LoadedLiveArtifact => item !== null);
        if (!active) {
          return;
        }
        const firstStack = loaded
          .flatMap((item) =>
            (item.result.rows || []).map((row) => ({row, source: item.path})),
          )
          .find((item) => item.row.stack);
        startTransition(() => {
          setFiles(items);
          setArtifacts(loaded);
          setSelectedStackKey(
            firstStack ? `${firstStack.source}:${firstStack.row.nid}` : '',
          );
          setLoading(false);
        });
      } catch (error) {
        if (active) {
          startTransition(() => {
            setLoadError(
              error instanceof Error ? error.message : ta('loadError'),
            );
            setLoading(false);
          });
        }
      }
    };
    void load();
    return () => {
      active = false;
    };
  }, [ta, taskId]);

  if (loading) {
    return (
      <div
        className='space-y-3 border-t border-border/70 pt-4'
        aria-label={ta('loading')}
      >
        <div className='h-4 w-32 animate-pulse rounded bg-muted' />
        <div className='h-24 animate-pulse rounded bg-muted/70' />
        <div className='h-16 animate-pulse rounded bg-muted/50' />
      </div>
    );
  }
  if (loadError) {
    return (
      <div className='rounded-lg border border-destructive/30 bg-destructive/5 p-3 text-xs text-destructive'>
        {loadError}
      </div>
    );
  }
  if (files.length === 0) {
    return null;
  }

  const threadArtifacts = artifacts.filter(
    (item) => item.resource === 'thread_cpu',
  );
  const gcArtifacts = artifacts.filter((item) => item.resource === 'gc_stat');
  const vmArtifacts = artifacts.filter((item) => item.resource === 'vm_info');
  const restricted = artifacts.filter(
    (item) => item.result.status === 'limited',
  );
  const threadSortBy = threadArtifacts[0]?.result.sort_by || 'cpu_percent';
  const threadRows = threadArtifacts.flatMap((item) =>
    (item.result.rows || []).map((row) => ({
      ...row,
      source: item.path,
      target: artifactTarget(item.result),
    })),
  );
  const gcSamples = gcArtifacts.flatMap((item) =>
    (item.result.samples || []).map((sample) => ({
      ...sample,
      source: item.path,
      target: artifactTarget(item.result),
    })),
  );
  const selectedStack =
    threadRows.find((row) => `${row.source}:${row.nid}` === selectedStackKey)
      ?.stack || '';

  return (
    <section
      className={cn('space-y-4 border-t border-border/70 pt-4', className)}
      data-testid='diagnostics-task-artifacts'
    >
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <div>
          <h3 className='text-sm font-medium'>{ta('title')}</h3>
          <p className='text-xs text-muted-foreground'>
            {ta('subtitle', {count: files.length})}
          </p>
        </div>
      </div>

      {restricted.map((item) => (
        <div
          key={item.path}
          className='rounded-lg border border-amber-500/30 bg-amber-500/10 p-3 text-sm'
        >
          <div className='flex items-center gap-2 font-medium text-amber-700 dark:text-amber-300'>
            <AlertTriangle className='size-4' />
            {item.result.reason_code || t('limited')}
            <span className='ml-auto text-xs text-muted-foreground'>
              {artifactTarget(item.result)}
            </span>
          </div>
          <p className='mt-1 text-xs leading-5 text-muted-foreground'>
            {item.result.reason_code === 'JDK_TOOL_MISSING'
              ? t('jdkToolMissing')
              : item.result.message}
          </p>
        </div>
      ))}

      {threadRows.length > 0 ? (
        <div className='space-y-3'>
          <div className='flex flex-wrap items-center gap-2'>
            <h4 className='text-xs font-medium text-muted-foreground'>
              {t('resources.thread_cpu.title')}
            </h4>
            <span className='text-[10px] text-muted-foreground'>
              {tp('sortByLabel')}:{' '}
              {threadSortBy === 'cpu_time'
                ? tp('sortByCpuTime')
                : tp('sortByCpuPercent')}
            </span>
          </div>
          <div className='overflow-x-auto'>
            <Table className='min-w-[720px] table-fixed'>
              <colgroup>
                <col className='w-36' />
                <col className='w-20' />
                <col className='w-24' />
                <col className='w-16' />
                <col className='w-24' />
                <col className='w-14' />
                <col />
              </colgroup>
              <TableHeader>
                <TableRow>
                  <TableHead>{t('node')}</TableHead>
                  <TableHead>TID</TableHead>
                  <TableHead>NID</TableHead>
                  <TableHead>CPU%</TableHead>
                  <TableHead>{t('totalCPU')}</TableHead>
                  <TableHead>{t('state')}</TableHead>
                  <TableHead>{t('thread')}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {threadRows.map((row) => (
                  <TableRow
                    key={`${row.source}-${row.tid}-${row.nid}`}
                    data-state={
                      selectedStackKey === `${row.source}:${row.nid}`
                        ? 'selected'
                        : undefined
                    }
                    className={cn(row.stack && 'cursor-pointer')}
                    onClick={() =>
                      row.stack &&
                      setSelectedStackKey(`${row.source}:${row.nid}`)
                    }
                  >
                    <TableCell className='max-w-36 overflow-hidden text-xs'>
                      <TruncatedText text={row.target || '-'} />
                    </TableCell>
                    <TableCell className='font-mono'>{row.tid}</TableCell>
                    <TableCell className='font-mono'>{row.nid}</TableCell>
                    <TableCell>{row.cpu_percent.toFixed(1)}%</TableCell>
                    <TableCell className='tabular-nums'>
                      {row.total_cpu_seconds.toFixed(2)}s
                    </TableCell>
                    <TableCell>{row.state}</TableCell>
                    <TableCell className='max-w-0 overflow-hidden font-mono text-xs'>
                      <TruncatedText text={row.name} mono />
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
          {selectedStack ? (
            <pre className='max-h-96 overflow-auto rounded-lg border bg-background p-3 text-xs leading-5'>
              {selectedStack}
            </pre>
          ) : null}
        </div>
      ) : null}

      {gcSamples.length > 0 ? (
        <div className='space-y-4'>
          <h4 className='text-xs font-medium text-muted-foreground'>
            {t('resources.gc_stat.title')}
          </h4>
          <GCUtilizationTrend
            samples={gcSamples}
            label={t('oldGenerationTrend')}
          />
          <div className='overflow-x-auto'>
            <Table className='min-w-[760px] table-fixed'>
              <colgroup>
                <col className='w-36' />
                <col className='w-10' />
                <col className='w-14' />
                <col className='w-14' />
                <col className='w-14' />
                <col className='w-14' />
                <col className='w-14' />
                <col className='w-16' />
                <col className='w-14' />
                <col className='w-16' />
                <col />
              </colgroup>
              <TableHeader>
                <TableRow>
                  <TableHead>{t('node')}</TableHead>
                  <TableHead>#</TableHead>
                  <TableHead>S0</TableHead>
                  <TableHead>S1</TableHead>
                  <TableHead>E</TableHead>
                  <TableHead>O</TableHead>
                  <TableHead>YGC</TableHead>
                  <TableHead>YGCT</TableHead>
                  <TableHead>FGC</TableHead>
                  <TableHead>FGCT</TableHead>
                  <TableHead>GCC</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {gcSamples.map((sample) => (
                  <TableRow key={`${sample.source}-${sample.index}`}>
                    <TableCell className='max-w-36 overflow-hidden text-xs'>
                      <TruncatedText text={sample.target || '-'} />
                    </TableCell>
                    <TableCell>{sample.index}</TableCell>
                    <TableCell>{sample.s0.toFixed(1)}%</TableCell>
                    <TableCell>{sample.s1.toFixed(1)}%</TableCell>
                    <TableCell>{sample.e.toFixed(1)}%</TableCell>
                    <TableCell
                      className={cn(
                        sample.o >= 90 && 'font-medium text-destructive',
                      )}
                    >
                      {sample.o.toFixed(1)}%
                    </TableCell>
                    <TableCell>{sample.ygc}</TableCell>
                    <TableCell>{sample.ygct.toFixed(2)}s</TableCell>
                    <TableCell>{sample.fgc}</TableCell>
                    <TableCell>{sample.fgct.toFixed(2)}s</TableCell>
                    <TableCell className='max-w-56 overflow-hidden'>
                      <TruncatedText text={sample.gcc} />
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
          {gcArtifacts.map((item) =>
            item.result.summary ? (
              <div
                key={item.path}
                className='grid gap-2 border-t border-border/60 py-3 text-xs sm:grid-cols-5'
              >
                <TruncatedText
                  text={artifactTarget(item.result) || '-'}
                  className='font-medium'
                />
                <span>
                  {t('oldUsage')}:{' '}
                  {numericValue(item.result.summary?.o).toFixed(1)}%
                </span>
                <span>
                  ΔYGC: {numericValue(item.result.summary?.ygc_delta)}
                </span>
                <span>
                  ΔFGC: {numericValue(item.result.summary?.fgc_delta)}
                </span>
                <TruncatedText
                  text={`${t('lastCause')}: ${textValue(item.result.summary?.last_gcc) || '-'}`}
                />
              </div>
            ) : null,
          )}
        </div>
      ) : null}

      {vmArtifacts.length > 0 ? (
        <div className='space-y-4'>
          <h4 className='text-xs font-medium text-muted-foreground'>
            {t('resources.vm_info.title')}
          </h4>
          {vmArtifacts.map((item) => {
            const result = item.result;
            const summary = result.summary || {};
            const heap = heapSummary(result.flags || '');
            return (
              <div
                key={item.path}
                className='space-y-3 border-t border-border/60 pt-3 first:border-t-0 first:pt-0'
              >
                <TruncatedText
                  text={artifactTarget(result) || '-'}
                  className='text-xs font-medium text-muted-foreground'
                />
                <div className='grid gap-2 text-xs sm:grid-cols-3'>
                  <div>
                    <div className='text-muted-foreground'>JDK</div>
                    <div className='mt-1 font-medium'>
                      {textValue(summary.java_version) || '-'}
                    </div>
                  </div>
                  <div>
                    <div className='text-muted-foreground'>{t('uptime')}</div>
                    <div className='mt-1 font-medium'>
                      {result.uptime || textValue(summary.uptime) || '-'}
                    </div>
                  </div>
                  <div>
                    <div className='text-muted-foreground'>{t('heap')}</div>
                    <TruncatedText
                      text={heap || '-'}
                      className='mt-1 font-medium'
                    />
                  </div>
                </div>
                <details className='border-t border-border/60 py-2'>
                  <summary className='cursor-pointer text-xs font-medium'>
                    {t('flags')}
                  </summary>
                  <pre className='mt-2 max-h-56 overflow-auto whitespace-pre-wrap text-xs leading-5'>
                    {result.flags}
                  </pre>
                </details>
                <details className='border-t border-border/60 py-2'>
                  <summary className='cursor-pointer text-xs font-medium'>
                    {t('commandLine')}
                  </summary>
                  <pre className='mt-2 max-h-40 overflow-auto whitespace-pre-wrap text-xs leading-5'>
                    {result.command_line}
                  </pre>
                </details>
              </div>
            );
          })}
        </div>
      ) : null}

      <details className='border-t border-border/60 pt-3'>
        <summary className='cursor-pointer text-xs font-medium'>
          {ta('files', {count: files.length})}
        </summary>
        <div className='mt-3 space-y-1.5'>
          {files.map((file) => (
            <div
              key={file.path}
              className='flex flex-wrap items-center gap-x-3 gap-y-1 text-xs'
            >
              <a
                href={services.diagnostics.getTaskFileUrl(taskId, file.path)}
                target='_blank'
                rel='noopener noreferrer'
                className='min-w-0 flex-1 truncate font-mono text-primary underline-offset-4 hover:underline'
              >
                {file.path}
              </a>
              <span className='shrink-0 text-muted-foreground'>
                {formatArtifactSize(file.size)}
              </span>
            </div>
          ))}
        </div>
      </details>
    </section>
  );
}

function GCUtilizationTrend({
  samples,
  label,
}: {
  samples: Array<{o: number; e: number}>;
  label: string;
}) {
  const width = 520;
  const height = 110;
  const padding = 12;
  const pointsFor = (key: 'o' | 'e') =>
    samples
      .map((sample, index) => {
        const x =
          padding +
          (samples.length <= 1
            ? 0
            : (index * (width - padding * 2)) / (samples.length - 1));
        const y =
          height -
          padding -
          (Math.max(0, Math.min(100, sample[key])) * (height - padding * 2)) /
            100;
        return `${x},${y}`;
      })
      .join(' ');
  return (
    <div className='border-t border-border/60 pt-3'>
      <div className='mb-2 flex items-center justify-between text-xs'>
        <span className='font-medium'>{label}</span>
        <span className='text-muted-foreground'>O/E %</span>
      </div>
      <svg viewBox={`0 0 ${width} ${height}`} className='h-28 w-full'>
        <line
          x1={padding}
          x2={width - padding}
          y1={height - padding}
          y2={height - padding}
          className='stroke-border'
        />
        <polyline
          points={pointsFor('o')}
          fill='none'
          className='stroke-destructive'
          strokeWidth='2.5'
        />
        <polyline
          points={pointsFor('e')}
          fill='none'
          className='stroke-primary'
          strokeWidth='2'
          opacity='0.75'
        />
      </svg>
    </div>
  );
}
