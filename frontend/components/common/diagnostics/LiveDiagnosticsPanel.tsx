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

import {useCallback, useEffect, useMemo, useRef, useState} from 'react';
import {Activity, AlertTriangle, Loader2, Play} from 'lucide-react';
import {useTranslations} from 'next-intl';

import services from '@/lib/services';
import {toast} from '@/lib/toast';
import type {
  DiagnosticsClusterOption,
  DiagnosticsLiveResult,
  DiagnosticsResourceCode,
  DiagnosticsTask,
} from '@/lib/services/diagnostics';
import type {K8sPodInfo, NodeInfo} from '@/lib/services/cluster/types';
import {Badge} from '@/components/ui/badge';
import {Button} from '@/components/ui/button';
import {Card, CardContent, CardHeader, CardTitle} from '@/components/ui/card';
import {Checkbox} from '@/components/ui/checkbox';
import {Input} from '@/components/ui/input';
import {Label} from '@/components/ui/label';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import {cn} from '@/lib/utils';

const LIVE_RESOURCES: Array<Extract<DiagnosticsResourceCode, 'thread_cpu' | 'gc_stat' | 'vm_info'>> = [
  'thread_cpu',
  'gc_stat',
  'vm_info',
];

type LiveDiagnosticsPanelProps = {
  clusterId?: number;
  clusterOptions: DiagnosticsClusterOption[];
  onClusterChange: (clusterId?: number) => void;
};

type LoadedLiveArtifact = {
  path: string;
  result: DiagnosticsLiveResult;
};

function isTerminalTaskStatus(status?: string): boolean {
  return status === 'succeeded' || status === 'failed' || status === 'cancelled' || status === 'skipped';
}

function artifactMatchesResource(path: string, resource: string): boolean {
  const normalized = resource.replaceAll('_', '-');
  const base = path.split('/').pop() || '';
  return path.startsWith('jvm-live/') && base.startsWith(`${normalized}-`);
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


function liveArtifactTarget(result: DiagnosticsLiveResult): string {
  return result.pod_name || result.host_name || result.role || '';
}

export function LiveDiagnosticsPanel({
  clusterId,
  clusterOptions,
  onClusterChange,
}: LiveDiagnosticsPanelProps) {
  const t = useTranslations('diagnosticsCenter.live');
  const [nodes, setNodes] = useState<NodeInfo[]>([]);
  const [pods, setPods] = useState<K8sPodInfo[]>([]);
  const [nodesLoading, setNodesLoading] = useState(false);
  const [nodeId, setNodeId] = useState('all');
  const [resource, setResource] = useState<(typeof LIVE_RESOURCES)[number]>('thread_cpu');
  const [durationSeconds, setDurationSeconds] = useState('2');
  const [top, setTop] = useState('20');
  const [withThreadDump, setWithThreadDump] = useState(false);
  const [intervalMS, setIntervalMS] = useState('1000');
  const [includeSystemProperties, setIncludeSystemProperties] = useState(false);
  const [count, setCount] = useState('5');
  const [running, setRunning] = useState(false);
  const [task, setTask] = useState<DiagnosticsTask | null>(null);
  const [artifacts, setArtifacts] = useState<LoadedLiveArtifact[]>([]);
  const [selectedStackNid, setSelectedStackNid] = useState('');
  const loadedTaskRef = useRef(0);

  const selectedClusterOption = useMemo(
    () => clusterOptions.find((option) => option.cluster_id === clusterId),
    [clusterId, clusterOptions],
  );
  const isK8sCluster = Boolean(
    selectedClusterOption?.infra_type === 'kubernetes' ||
      selectedClusterOption?.infra_type?.startsWith('kubernetes_'),
  );

  useEffect(() => {
    setNodeId('all');
    if (!clusterId) {
      setNodes([]);
      setPods([]);
      return;
    }
    let active = true;
    setNodesLoading(true);
    if (isK8sCluster) {
      setNodes([]);
      void services.cluster.getK8sPods(clusterId).then((items) => {
        if (!active) {
          return;
        }
        setPods(items);
        if (items.length > 0) {
          setNodeId(items[0].name);
        }
        setNodesLoading(false);
      }).catch((error) => {
        if (!active) {
          return;
        }
        setPods([]);
        toast.error(error instanceof Error ? error.message : t('loadNodesError'));
        setNodesLoading(false);
      });
    } else {
      setPods([]);
      void services.cluster.getNodesSafe(clusterId).then((result) => {
        if (!active) {
          return;
        }
        if (result.success && result.data) {
          setNodes(result.data);
          if (result.data.length > 0) {
            setNodeId(String(result.data[0].id));
          }
        } else {
          setNodes([]);
          toast.error(result.error || t('loadNodesError'));
        }
        setNodesLoading(false);
      });
    }
    return () => {
      active = false;
    };
  }, [clusterId, isK8sCluster, t]);

  const selectedNodeIDs = useMemo(() => {
    if (nodeId === 'all' || isK8sCluster) {
      return [];
    }
    const parsed = Number.parseInt(nodeId, 10);
    return Number.isFinite(parsed) && parsed > 0 ? [parsed] : [];
  }, [isK8sCluster, nodeId]);

  const targetCount = nodeId === 'all' ? (isK8sCluster ? pods.length : nodes.length) : 1;

  const loadArtifacts = useCallback(async (taskID: number) => {
    if (loadedTaskRef.current === taskID) {
      return;
    }
    loadedTaskRef.current = taskID;
    try {
      const list = await services.diagnostics.listTaskArtifacts(taskID);
      const matching = list.items.filter((item) => artifactMatchesResource(item.path, resource));
      const loaded = await Promise.all(
        matching.map(async (item) => {
          const text = await services.diagnostics.readTaskArtifactText(taskID, item.path);
          return {path: item.path, result: JSON.parse(text) as DiagnosticsLiveResult};
        }),
      );
      setArtifacts(loaded);
      const firstStack = loaded
        .flatMap((item) => (item.result.rows || []).map((row) => ({row, target: liveArtifactTarget(item.result)})))
        .find((item) => item.row.stack);
      setSelectedStackNid(firstStack ? `${firstStack.target}:${firstStack.row.nid}` : '');
    } catch (error) {
      toast.error(error instanceof Error ? error.message : t('loadResultError'));
    }
  }, [resource, t]);

  useEffect(() => {
    if (!task?.id || !isTerminalTaskStatus(task.status)) {
      return;
    }
    if (task.status === 'succeeded') {
      void loadArtifacts(task.id);
    }
  }, [loadArtifacts, task]);

  useEffect(() => {
    if (!task?.id || isTerminalTaskStatus(task.status)) {
      return;
    }
    const timer = window.setTimeout(async () => {
      const result = await services.diagnostics.getTaskSafe(task.id);
      if (result.success && result.data) {
        setTask(result.data);
      }
    }, 1000);
    return () => window.clearTimeout(timer);
  }, [task]);

  const handleRun = useCallback(async () => {
    if (!clusterId) {
      toast.error(t('selectCluster'));
      return;
    }
    if (targetCount === 0) {
      toast.error(t('selectNode'));
      return;
    }
    setRunning(true);
    setArtifacts([]);
    loadedTaskRef.current = 0;
    setTask(null);
    try {
      const result = await services.diagnostics.runResourceSafe(resource, {
        cluster_id: clusterId,
        node_scope: nodeId === 'all' ? 'all' : 'custom',
        selected_node_ids: nodeId === 'all' || isK8sCluster ? undefined : selectedNodeIDs,
        pod_names: nodeId === 'all' || !isK8sCluster ? undefined : [nodeId],
        duration_seconds: Number(durationSeconds),
        top: Number(top),
        with_thread_dump: resource === 'thread_cpu' ? withThreadDump : false,
        interval_ms: Number(intervalMS),
        count: Number(count),
        include_system_properties: resource === 'vm_info' && includeSystemProperties,
      }, {
        confirmed: resource === 'thread_cpu' && withThreadDump,
      });
      if (!result.success || !result.data) {
        toast.error(result.error || t('runError'));
        return;
      }
      setTask(result.data);
      toast.success(t('runStarted'));
    } finally {
      setRunning(false);
    }
  }, [clusterId, count, durationSeconds, includeSystemProperties, intervalMS, isK8sCluster, nodeId, resource, selectedNodeIDs, t, targetCount, top, withThreadDump]);

  const restricted = artifacts.filter((item) => item.result.status === 'limited');
  const threadRows = artifacts.flatMap((item) => (item.result.rows || []).map((row) => ({...row, target: liveArtifactTarget(item.result)})));
  const gcSamples = artifacts.flatMap((item) => (item.result.samples || []).map((sample) => ({...sample, target: liveArtifactTarget(item.result)})));
  const selectedStack = threadRows.find((row) => `${row.target}:${row.nid}` === selectedStackNid)?.stack || '';
  const taskRunning = Boolean(task && !isTerminalTaskStatus(task.status));

  return (
    <div className='grid min-h-0 flex-1 gap-3.5 xl:grid-cols-[390px_minmax(0,1fr)]'>
      <Card className='h-fit'>
        <CardHeader className='pb-3'>
          <CardTitle className='flex items-center gap-2 text-sm'>
            <Activity className='size-4' />
            {t('title')}
          </CardTitle>
          <p className='text-xs leading-5 text-muted-foreground'>{t('subtitle')}</p>
        </CardHeader>
        <CardContent className='space-y-4'>
          <div className='space-y-2'>
            <Label>{t('cluster')}</Label>
            <Select
              value={clusterId ? String(clusterId) : ''}
              onValueChange={(value) => onClusterChange(Number.parseInt(value, 10))}
            >
              <SelectTrigger className='w-full'>
                <SelectValue placeholder={t('selectCluster')} />
              </SelectTrigger>
              <SelectContent>
                {clusterOptions.map((option) => (
                  <SelectItem key={option.cluster_id} value={String(option.cluster_id)}>
                    {option.cluster_name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>

          <div className='space-y-2'>
            <Label>{t('node')}</Label>
            <Select value={nodeId} onValueChange={setNodeId} disabled={!clusterId || nodesLoading}>
              <SelectTrigger className='w-full'>
                <SelectValue placeholder={nodesLoading ? t('loadingNodes') : t('selectNode')} />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value='all'>{t('allNodes', {count: isK8sCluster ? pods.length : nodes.length})}</SelectItem>
                {isK8sCluster
                  ? pods.map((pod) => (
                      <SelectItem key={pod.name} value={pod.name}>
                        {pod.name} · {pod.role || pod.workload_kind}
                      </SelectItem>
                    ))
                  : nodes.map((node) => (
                      <SelectItem key={node.id} value={String(node.id)}>
                        {node.host_name} · {node.role}
                      </SelectItem>
                    ))}
              </SelectContent>
            </Select>
          </div>

          <div className='space-y-2'>
            <Label>{t('resource')}</Label>
            <div className='grid gap-2'>
              {LIVE_RESOURCES.map((code) => (
                <button
                  key={code}
                  type='button'
                  onClick={() => setResource(code)}
                  className={cn(
                    'rounded-lg border p-3 text-left transition-colors hover:bg-muted/40',
                    resource === code && 'border-primary bg-primary/5',
                  )}
                >
                  <span className='flex items-center justify-between gap-2'>
                    <span className='text-sm font-medium'>{t(`resources.${code}.title`)}</span>
                    <Badge variant={resource === 'thread_cpu' && withThreadDump && code === 'thread_cpu' ? 'secondary' : 'outline'}>
                      {code === 'thread_cpu' && withThreadDump ? 'R1' : 'R0'}
                    </Badge>
                  </span>
                  <span className='mt-1 block text-xs leading-5 text-muted-foreground'>
                    {t(`resources.${code}.description`)}
                  </span>
                </button>
              ))}
            </div>
          </div>

          {resource === 'thread_cpu' ? (
            <div className='grid gap-3 sm:grid-cols-2'>
              <div className='space-y-2'>
                <Label>{t('durationSeconds')}</Label>
                <Input type='number' min='0.1' max='10' step='0.1' value={durationSeconds} onChange={(event) => setDurationSeconds(event.target.value)} />
              </div>
              <div className='space-y-2'>
                <Label>{t('top')}</Label>
                <Input type='number' min='1' max='100' value={top} onChange={(event) => setTop(event.target.value)} />
              </div>
              <label className='col-span-2 flex items-start gap-2 rounded-lg border p-3 text-sm'>
                <Checkbox checked={withThreadDump} onCheckedChange={(value) => setWithThreadDump(value === true)} className='mt-0.5' />
                <span>
                  <span className='block font-medium'>{t('withThreadDump')}</span>
                  <span className='text-xs text-muted-foreground'>{t('withThreadDumpHint')}</span>
                </span>
              </label>
            </div>
          ) : null}

          {resource === 'gc_stat' ? (
            <div className='grid gap-3 sm:grid-cols-2'>
              <div className='space-y-2'>
                <Label>{t('intervalMS')}</Label>
                <Input type='number' min='500' step='100' value={intervalMS} onChange={(event) => setIntervalMS(event.target.value)} />
              </div>
              <div className='space-y-2'>
                <Label>{t('count')}</Label>
                <Input type='number' min='1' max='30' value={count} onChange={(event) => setCount(event.target.value)} />
              </div>
            </div>
          ) : null}

          {resource === 'vm_info' ? (
            <label className='flex items-start gap-2 rounded-lg border p-3 text-sm'>
              <Checkbox checked={includeSystemProperties} onCheckedChange={(value) => setIncludeSystemProperties(value === true)} className='mt-0.5' />
              <span>
                <span className='block font-medium'>{t('includeSystemProperties')}</span>
                <span className='text-xs text-muted-foreground'>{t('includeSystemPropertiesHint')}</span>
              </span>
            </label>
          ) : null}

          <Button onClick={handleRun} disabled={running || taskRunning || !clusterId} className='w-full'>
            {running || taskRunning ? <Loader2 className='size-4 animate-spin' /> : <Play className='size-4' />}
            {taskRunning ? t('collecting') : t('run')}
          </Button>
          {resource === 'thread_cpu' && withThreadDump ? (
            <p className='rounded-lg border border-amber-500/30 bg-amber-500/10 p-2.5 text-xs leading-5 text-amber-700 dark:text-amber-300'>
              {t('riskHint')}
            </p>
          ) : null}
        </CardContent>
      </Card>

      <Card className='min-h-0'>
        <CardHeader className='pb-3'>
          <CardTitle className='flex flex-wrap items-center gap-2 text-sm'>
            {t('resultTitle')}
            {task ? <Badge variant='outline'>{task.status}</Badge> : null}
            {task?.id ? <span className='text-xs text-muted-foreground'>#{task.id}</span> : null}
          </CardTitle>
        </CardHeader>
        <CardContent className='space-y-4'>
          {!task ? (
            <div className='flex min-h-64 flex-col items-center justify-center rounded-lg border border-dashed text-center text-sm text-muted-foreground'>
              <Activity className='mb-3 size-8 opacity-40' />
              {t('emptyResult')}
            </div>
          ) : null}

          {task?.status === 'failed' ? (
            <div className='rounded-lg border border-destructive/30 bg-destructive/5 p-3 text-sm text-destructive'>
              {task.failure_reason || t('runFailed')}
            </div>
          ) : null}

          {restricted.map((item) => (
            <div key={item.path} className='rounded-lg border border-amber-500/30 bg-amber-500/10 p-3 text-sm'>
              <div className='flex items-center gap-2 font-medium text-amber-700 dark:text-amber-300'>
                <AlertTriangle className='size-4' />
                {item.result.reason_code || t('limited')}
                <span className='ml-auto text-xs text-muted-foreground'>{liveArtifactTarget(item.result)}</span>
              </div>
              <p className='mt-1 text-xs leading-5 text-muted-foreground'>{item.result.reason_code === 'JDK_TOOL_MISSING' ? t('jdkToolMissing') : item.result.message}</p>
            </div>
          ))}

          {resource === 'thread_cpu' && threadRows.length > 0 ? (
            <div className='space-y-3'>
              <div className='overflow-x-auto'>
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>{t('node')}</TableHead>
                    <TableHead>TID</TableHead>
                    <TableHead>NID</TableHead>
                    <TableHead>CPU%</TableHead>
                    <TableHead>{t('state')}</TableHead>
                    <TableHead>{t('thread')}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {threadRows.map((row) => (
                    <TableRow
                      key={`${row.target}-${row.tid}-${row.nid}`}
                      data-state={selectedStackNid === `${row.target}:${row.nid}` ? 'selected' : undefined}
                      className={cn(row.stack && 'cursor-pointer')}
                      onClick={() => row.stack && setSelectedStackNid(`${row.target}:${row.nid}`)}
                    >
                      <TableCell className='max-w-36 truncate text-xs'>{row.target || '-'}</TableCell>
                      <TableCell className='font-mono'>{row.tid}</TableCell>
                      <TableCell className='font-mono'>{row.nid}</TableCell>
                      <TableCell>{row.cpu_percent.toFixed(1)}%</TableCell>
                      <TableCell>{row.state}</TableCell>
                      <TableCell className='max-w-0 truncate font-mono text-xs'>{row.name}</TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
              </div>
              {selectedStack ? (
                <pre className='max-h-96 overflow-auto rounded-lg border bg-muted/30 p-3 text-xs leading-5'>{selectedStack}</pre>
              ) : null}
            </div>
          ) : null}

          {resource === 'gc_stat' && gcSamples.length > 0 ? (
            <div className='space-y-4'>
              <GCUtilizationTrend samples={gcSamples} label={t('oldGenerationTrend')} />
              <div className='overflow-x-auto'>
              <Table>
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
                    <TableRow key={`${sample.target}-${sample.index}`}>
                      <TableCell className='max-w-36 truncate text-xs'>{sample.target || '-'}</TableCell>
                      <TableCell>{sample.index}</TableCell>
                      <TableCell>{sample.s0.toFixed(1)}%</TableCell>
                      <TableCell>{sample.s1.toFixed(1)}%</TableCell>
                      <TableCell>{sample.e.toFixed(1)}%</TableCell>
                      <TableCell className={cn(sample.o >= 90 && 'font-medium text-destructive')}>{sample.o.toFixed(1)}%</TableCell>
                      <TableCell>{sample.ygc}</TableCell>
                      <TableCell>{sample.ygct.toFixed(2)}s</TableCell>
                      <TableCell>{sample.fgc}</TableCell>
                      <TableCell>{sample.fgct.toFixed(2)}s</TableCell>
                      <TableCell className='max-w-56 truncate'>{sample.gcc}</TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
              </div>
              {artifacts.map((item) => item.result.summary ? (
                <div key={item.path} className='grid gap-2 rounded-lg border p-3 text-xs sm:grid-cols-5'>
                  <span className='truncate font-medium'>{liveArtifactTarget(item.result) || '-'}</span>
                  <span>{t('oldUsage')}: {numericValue(item.result.summary?.o).toFixed(1)}%</span>
                  <span>ΔYGC: {numericValue(item.result.summary?.ygc_delta)}</span>
                  <span>ΔFGC: {numericValue(item.result.summary?.fgc_delta)}</span>
                  <span className='truncate'>{t('lastCause')}: {textValue(item.result.summary?.last_gcc) || '-'}</span>
                </div>
              ) : null)}
            </div>
          ) : null}

          {resource === 'vm_info' && artifacts.length > 0 ? (
            <div className='space-y-4'>
              {artifacts.map((item) => {
                const result = item.result;
                const summary = result.summary || {};
                const heap = heapSummary(result.flags || '');
                return (
                  <div key={item.path} className='space-y-3 rounded-lg border p-3'>
                    <div className='truncate text-xs font-medium text-muted-foreground'>{liveArtifactTarget(result) || '-'}</div>
                    <div className='grid gap-2 text-xs sm:grid-cols-3'>
                      <div>
                        <div className='text-muted-foreground'>JDK</div>
                        <div className='mt-1 font-medium'>{textValue(summary.java_version) || '-'}</div>
                      </div>
                      <div>
                        <div className='text-muted-foreground'>{t('uptime')}</div>
                        <div className='mt-1 font-medium'>{result.uptime || textValue(summary.uptime) || '-'}</div>
                      </div>
                      <div>
                        <div className='text-muted-foreground'>{t('heap')}</div>
                        <div className='mt-1 truncate font-medium'>{heap || '-'}</div>
                      </div>
                    </div>
                    <details className='rounded-lg bg-muted/30 p-3'>
                      <summary className='cursor-pointer text-xs font-medium'>{t('flags')}</summary>
                      <pre className='mt-2 max-h-56 overflow-auto whitespace-pre-wrap text-xs leading-5'>{result.flags}</pre>
                    </details>
                    <details className='rounded-lg bg-muted/30 p-3'>
                      <summary className='cursor-pointer text-xs font-medium'>{t('commandLine')}</summary>
                      <pre className='mt-2 max-h-40 overflow-auto whitespace-pre-wrap text-xs leading-5'>{result.command_line}</pre>
                    </details>
                  </div>
                );
              })}
            </div>
          ) : null}
        </CardContent>
      </Card>
    </div>
  );
}

function GCUtilizationTrend({samples, label}: {samples: Array<{o: number; e: number}>; label: string}) {
  const width = 520;
  const height = 110;
  const padding = 12;
  const pointsFor = (key: 'o' | 'e') => samples.map((sample, index) => {
    const x = padding + (samples.length <= 1 ? 0 : index * (width - padding * 2) / (samples.length - 1));
    const y = height - padding - Math.max(0, Math.min(100, sample[key])) * (height - padding * 2) / 100;
    return `${x},${y}`;
  }).join(' ');
  return (
    <div className='rounded-lg border p-3'>
      <div className='mb-2 flex items-center justify-between text-xs'>
        <span className='font-medium'>{label}</span>
        <span className='text-muted-foreground'>O/E %</span>
      </div>
      <svg viewBox={`0 0 ${width} ${height}`} className='h-28 w-full'>
        <line x1={padding} x2={width - padding} y1={height - padding} y2={height - padding} className='stroke-border' />
        <polyline points={pointsFor('o')} fill='none' className='stroke-destructive' strokeWidth='2.5' />
        <polyline points={pointsFor('e')} fill='none' className='stroke-primary' strokeWidth='2' opacity='0.75' />
      </svg>
    </div>
  );
}
