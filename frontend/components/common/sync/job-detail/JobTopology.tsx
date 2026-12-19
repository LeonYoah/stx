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
import {GripHorizontal} from 'lucide-react';
import {useTranslations} from 'next-intl';
import {Badge} from '@/components/ui/badge';
import {cn} from '@/lib/utils';
import {
  buildMetricIndex,
  buildRealtimeOverlay,
  mergeRuntimeWithPlan,
  normalizeJobDag,
} from './dag-model';
import JobDagCanvas, {type DagMode} from './JobDagCanvas';
import {DagNodeDrawer} from './DagNodeDrawer';
import {OperatorList} from './OperatorList';
import {useJobPlanDag, useJobRealtime} from './use-job-realtime';

const GRAPH_RATIO = 0.62;
const GRAPH_MIN = 200;
const LIST_MIN = 120;

export interface JobTopologyProps {
  mode: DagMode;
  jobDag: unknown;
  metrics?: unknown;
  jobId?: number;
  realtimeEnabled?: boolean;
  planDagEnabled?: boolean;
  running?: boolean;
  k8sAppTerminalSnapshot?: boolean;
  warnings?: string[];
  className?: string;
}

export default function JobTopology({mode, jobDag, metrics, jobId, realtimeEnabled = false, planDagEnabled = true, running = false, k8sAppTerminalSnapshot = false, warnings, className}: JobTopologyProps) {
  const t = useTranslations('workbenchStudio.jobDetail');
  const runtime = mode === 'runtime';
  const [selectedVertexId, setSelectedVertexId] = useState<number | null>(null);
  const [drawerFull, setDrawerFull] = useState(false);

  const plan = useJobPlanDag(jobId ?? null, runtime && Boolean(jobId) && planDagEnabled);
  const realtime = useJobRealtime(jobId ?? null, runtime && realtimeEnabled, running);

  const baseGraph = useMemo(() => normalizeJobDag(jobDag), [jobDag]);
  const planGraph = useMemo(
    () => (plan.data?.available && plan.data.webui_job?.jobDag ? normalizeJobDag(plan.data.webui_job.jobDag) : null),
    [plan.data],
  );
  const graph = useMemo(() => (runtime ? mergeRuntimeWithPlan(baseGraph, planGraph) : baseGraph), [runtime, baseGraph, planGraph]);
  const metricIndex = useMemo(() => (runtime ? buildMetricIndex(metrics, graph.vertices) : undefined), [runtime, metrics, graph.vertices]);
  const overlay = useMemo(
    () => (runtime && realtimeEnabled ? buildRealtimeOverlay(realtime.data, graph.edges) : undefined),
    [runtime, realtimeEnabled, realtime.data, graph.edges],
  );
  const selectedVertex = selectedVertexId === null ? null : graph.vertices.find((vertex) => vertex.vertexId === selectedVertexId) ?? null;

  useEffect(() => {
    if (selectedVertexId !== null && !graph.vertices.some((vertex) => vertex.vertexId === selectedVertexId)) {
      setSelectedVertexId(null);
    }
  }, [graph.vertices, selectedVertexId]);

  const splitRef = useRef<HTMLDivElement | null>(null);
  const [graphHeight, setGraphHeight] = useState<number | null>(null);
  const draggedRef = useRef(false);
  useEffect(() => {
    const element = splitRef.current;
    if (!element) {
      return;
    }
    const observer = new ResizeObserver(([entry]) => {
      const total = entry.contentRect.height;
      setGraphHeight((prev) => {
        const wanted = draggedRef.current && prev !== null ? prev : Math.round(total * GRAPH_RATIO);
        return Math.max(GRAPH_MIN, Math.min(wanted, total - LIST_MIN));
      });
    });
    observer.observe(element);
    return () => observer.disconnect();
  }, []);

  const onResizeStart = useCallback((event: React.PointerEvent<HTMLDivElement>) => {
    const element = splitRef.current;
    if (!element) {
      return;
    }
    event.preventDefault();
    const top = element.getBoundingClientRect().top;
    const total = element.getBoundingClientRect().height;
    const onMove = (moveEvent: PointerEvent) => {
      draggedRef.current = true;
      setGraphHeight(Math.max(GRAPH_MIN, Math.min(moveEvent.clientY - top, total - LIST_MIN)));
    };
    const onUp = () => {
      window.removeEventListener('pointermove', onMove);
      window.removeEventListener('pointerup', onUp);
    };
    window.addEventListener('pointermove', onMove);
    window.addEventListener('pointerup', onUp);
  }, []);

  const selectVertex = useCallback((vertexId: number | null) => {
    setSelectedVertexId(vertexId);
    if (vertexId === null) {
      setDrawerFull(false);
    }
  }, []);

  if (graph.vertices.length === 0) {
    return <div className={cn('flex h-full items-center justify-center text-sm text-muted-foreground', className)}>{t('noTopology')}</div>;
  }

  return (
    <div className={cn('flex h-full min-h-0 flex-col gap-2', className)}>
      {warnings && warnings.length > 0 ? (
        <div className='flex flex-wrap gap-1.5'>
          {warnings.map((warning, index) => (
            <Badge key={`${warning}-${index}`} variant='outline' className='text-[11px] font-normal text-amber-700 dark:text-amber-300'>
              {warning}
            </Badge>
          ))}
        </div>
      ) : null}
      <div className='flex min-h-0 flex-1 flex-col overflow-hidden rounded-lg border border-border/60 sm:flex-row'>
        <div ref={splitRef} className={cn('flex min-w-0 flex-1 flex-col', drawerFull && selectedVertex && 'hidden')}>
          <div className='relative min-h-0 shrink-0' style={{height: graphHeight ?? '62%'}}>
            <JobDagCanvas
              graph={graph}
              mode={mode}
              metricIndex={metricIndex}
              overlay={overlay}
              selectedVertexId={selectedVertexId}
              onSelectVertex={selectVertex}
            />
          </div>
          <div
            role='separator'
            aria-orientation='horizontal'
            aria-label={t('resizeSplit')}
            className='flex h-2 shrink-0 cursor-row-resize items-center justify-center border-y border-border/60 bg-muted/30 hover:bg-muted'
            onPointerDown={onResizeStart}
          >
            <GripHorizontal className='size-3.5 text-muted-foreground' />
          </div>
          <div className='min-h-0 flex-1 overflow-hidden'>
            <OperatorList
              vertices={graph.vertices}
              mode={mode}
              metricIndex={metricIndex}
              overlay={overlay}
              selectedVertexId={selectedVertexId}
              onSelectVertex={selectVertex}
            />
          </div>
        </div>
        {selectedVertex ? (
          <div
            className={cn(
              'min-h-0 min-w-0 shrink-0',
              drawerFull
                ? 'flex-1'
                : 'h-1/2 w-full max-w-full sm:h-auto sm:w-[42%] sm:min-w-[340px] sm:max-w-[560px]',
            )}
          >
            <DagNodeDrawer
              vertex={selectedVertex}
              mode={mode}
              metricIndex={metricIndex}
              overlay={overlay}
              k8sAppTerminalSnapshot={k8sAppTerminalSnapshot}
              plan={
                runtime && planDagEnabled
                  ? {
                      loading: plan.loading,
                      available: Boolean(plan.data?.available),
                      reason: plan.data?.reason,
                      message: plan.data?.message,
                      error: plan.error,
                      onRefresh: plan.refresh,
                    }
                  : undefined
              }
              full={drawerFull}
              onToggleFull={() => setDrawerFull((value) => !value)}
              onClose={() => selectVertex(null)}
            />
          </div>
        ) : null}
      </div>
    </div>
  );
}
