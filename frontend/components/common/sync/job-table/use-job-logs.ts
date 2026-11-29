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

import {useCallback, useEffect, useRef, useState} from 'react';
import services from '@/lib/services';
import type {SyncJobLogsResult} from '@/lib/services/sync';
import {
  DEFAULT_JOB_LOG_TAIL_LINES,
  EXPANDED_LOG_CHUNK_BASE_BYTES,
  EXPANDED_LOG_CHUNK_MAX_BYTES,
  LOG_CHUNK_BASE_BYTES,
  LOG_CHUNK_MAX_BYTES,
  MAX_JOB_LOG_TAIL_LINES,
  nextJobLogTailLines,
  nextLogChunkSize,
  type LogFilterMode,
} from '../sync-studio-utils';

const JOB_LOGS_POLL_MS = 3000;

export interface UseJobLogsOptions {
  jobId: number | null;
  enabled: boolean;
  keyword: string;
  level: LogFilterMode;
  role?: 'master' | 'worker';
  pod?: string;
  expanded?: boolean;
}

export interface UseJobLogsResult {
  result: SyncJobLogsResult | null;
  loading: boolean;
  offset: string;
  tailLines: number;
  hasMoreLogs: boolean;
  loadingEarlier: boolean;
  loadEarlierLogs: () => void;
  setTailLinesWindow: (tailLines: number) => void;
  reload: () => void;
  reset: () => void;
}

export function useJobLogs({
  jobId,
  enabled,
  keyword,
  level,
  role,
  pod,
  expanded = false,
}: UseJobLogsOptions): UseJobLogsResult {
  const [result, setResult] = useState<SyncJobLogsResult | null>(null);
  const [loading, setLoading] = useState(false);
  const [loadingEarlier, setLoadingEarlier] = useState(false);
  const [offset, setOffset] = useState('');
  const [tailLines, setTailLines] = useState<number>(DEFAULT_JOB_LOG_TAIL_LINES);
  const offsetRef = useRef('');
  const tailLinesRef = useRef<number>(DEFAULT_JOB_LOG_TAIL_LINES);
  const pendingTailRollbackRef = useRef<number | null>(null);
  const loadingEarlierRef = useRef(false);
  const baseChunkSize = expanded
    ? EXPANDED_LOG_CHUNK_BASE_BYTES
    : LOG_CHUNK_BASE_BYTES;
  const maxChunkSize = expanded
    ? EXPANDED_LOG_CHUNK_MAX_BYTES
    : LOG_CHUNK_MAX_BYTES;
  const chunkSizeRef = useRef(baseChunkSize);
  const abortRef = useRef<AbortController | null>(null);
  const requestVersionRef = useRef(0);

  const reset = useCallback(() => {
    abortRef.current?.abort();
    abortRef.current = null;
    requestVersionRef.current += 1;
    setResult(null);
    setOffset('');
    offsetRef.current = '';
    tailLinesRef.current = DEFAULT_JOB_LOG_TAIL_LINES;
    setTailLines(DEFAULT_JOB_LOG_TAIL_LINES);
    pendingTailRollbackRef.current = null;
    chunkSizeRef.current = baseChunkSize;
    loadingEarlierRef.current = false;
    setLoadingEarlier(false);
    setLoading(false);
  }, [baseChunkSize]);

  useEffect(() => {
    reset();
  }, [jobId, keyword, level, role, pod, reset]);

  const load = useCallback(async () => {
    if (!jobId || !enabled) {
      return;
    }
    const requestVersion = requestVersionRef.current;
    abortRef.current?.abort();
    const controller = new AbortController();
    abortRef.current = controller;
    setLoading(true);
    try {
      const currentOffset = offsetRef.current;
      const data = await services.sync.getJobLogs(jobId, {
        offset: currentOffset || undefined,
        limit_bytes: chunkSizeRef.current,
        keyword: keyword.trim() || undefined,
        level: level === 'all' ? undefined : level,
        tail_lines: tailLinesRef.current,
        ...(role ? {role} : {}),
        ...(pod ? {pod} : {}),
        signal: controller.signal,
      });
      if (
        controller.signal.aborted ||
        requestVersionRef.current !== requestVersion
      ) {
        return;
      }
      pendingTailRollbackRef.current = null;
      const shouldAppend = Boolean(currentOffset) && data.cursor_reset !== true;
      const mergedLogs = (previousLogs?: string) =>
        shouldAppend
          ? {
              ...data,
              logs: data.logs
                ? [previousLogs || '', data.logs].filter(Boolean).join('\n')
                : previousLogs || '',
            }
          : data;
      const nextOffset = data.cursor_reset
        ? (data.next_offset ?? '')
        : data.next_offset || currentOffset;
      offsetRef.current = nextOffset;
      chunkSizeRef.current = nextLogChunkSize(
        chunkSizeRef.current,
        data.logs,
        baseChunkSize,
        maxChunkSize,
      );
      setResult((previous) => mergedLogs(previous?.logs));
      setOffset(nextOffset);
    } catch (error) {
      if (
        error instanceof Error &&
        (error.name === 'CanceledError' || error.name === 'AbortError')
      ) {
        return;
      }
      if (requestVersionRef.current !== requestVersion) {
        return;
      }
      if (pendingTailRollbackRef.current !== null) {
        tailLinesRef.current = pendingTailRollbackRef.current;
        setTailLines(pendingTailRollbackRef.current);
        pendingTailRollbackRef.current = null;
      }
      setResult(
        (previous) => previous ?? {mode: '', source: '', logs: '', updated_at: ''},
      );
      setOffset('');
      offsetRef.current = '';
      chunkSizeRef.current = baseChunkSize;
      console.warn(
        error instanceof Error ? error.message : 'Failed to load job logs',
      );
    } finally {
      if (abortRef.current === controller) {
        abortRef.current = null;
        setLoading(false);
        loadingEarlierRef.current = false;
        setLoadingEarlier(false);
      }
    }
  }, [jobId, enabled, keyword, level, role, pod, baseChunkSize, maxChunkSize]);

  useEffect(() => {
    if (!jobId || !enabled) {
      abortRef.current?.abort();
      return;
    }
    void load();
  }, [jobId, enabled, load]);

  useEffect(() => {
    if (!jobId || !enabled) {
      return;
    }
    const timer = window.setInterval(() => {
      void load();
    }, JOB_LOGS_POLL_MS);
    return () => window.clearInterval(timer);
  }, [jobId, enabled, load]);

  useEffect(
    () => () => {
      abortRef.current?.abort();
    },
    [],
  );

  const reload = useCallback(() => {
    void load();
  }, [load]);

  const setTailLinesWindow = useCallback(
    (rawTailLines: number) => {
      if (!jobId || !enabled) {
        return;
      }
      const nextTail = Math.max(
        1,
        Math.min(MAX_JOB_LOG_TAIL_LINES, Math.floor(rawTailLines)),
      );
      if (!Number.isFinite(nextTail) || nextTail === tailLinesRef.current) {
        return;
      }
      pendingTailRollbackRef.current = tailLinesRef.current;
      tailLinesRef.current = nextTail;
      setTailLines(nextTail);
      offsetRef.current = '';
      setOffset('');
      chunkSizeRef.current =
        nextTail > DEFAULT_JOB_LOG_TAIL_LINES ? maxChunkSize : baseChunkSize;
      loadingEarlierRef.current = true;
      setLoadingEarlier(true);
      void load();
    },
    [baseChunkSize, enabled, jobId, load, maxChunkSize],
  );

  const loadEarlierLogs = useCallback(() => {
    if (!jobId || !enabled || loadingEarlierRef.current) {
      return;
    }
    const nextTail = nextJobLogTailLines(tailLinesRef.current);
    if (nextTail === null) {
      return;
    }
    setTailLinesWindow(nextTail);
  }, [enabled, jobId, setTailLinesWindow]);

  const hasMoreLogs =
    Boolean(result?.has_more) && tailLines < MAX_JOB_LOG_TAIL_LINES;

  return {
    result,
    loading,
    offset,
    tailLines,
    hasMoreLogs,
    loadingEarlier,
    loadEarlierLogs,
    setTailLinesWindow,
    reload,
    reset,
  };
}
