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

import {useEffect, useRef, useState} from 'react';
import services from '@/lib/services';
import type {SyncJobPlanDag, SyncJobRealtime} from '@/lib/services/sync';

export const REALTIME_POLL_MS = 5000;

export interface JobRealtimeState {
  data: SyncJobRealtime | null;
  loading: boolean;
  refreshing: boolean;
  error: string | null;
}

export function useJobRealtime(jobId: number | null, enabled: boolean, running: boolean): JobRealtimeState {
  const [state, setState] = useState<JobRealtimeState>({data: null, loading: true, refreshing: false, error: null});
  const loadedRef = useRef(false);

  useEffect(() => {
    loadedRef.current = false;
    setState({data: null, loading: true, refreshing: false, error: null});
  }, [jobId]);

  useEffect(() => {
    if (!jobId || !enabled) {
      return;
    }
    let controller: AbortController | null = null;
    let timer: number | null = null;
    let disposed = false;

    const load = async () => {
      if (disposed || document.visibilityState !== 'visible') {
        return;
      }
      controller?.abort();
      controller = new AbortController();
      if (loadedRef.current) {
        setState((prev) => ({...prev, refreshing: true}));
      }
      try {
        const data = await services.sync.getJobRealtime(jobId, {signal: controller.signal});
        if (!disposed) {
          setState({data, loading: false, refreshing: false, error: null});
        }
      } catch (err) {
        if (!disposed && !(err instanceof DOMException && err.name === 'AbortError')) {
          setState((prev) => ({
            ...prev,
            loading: false,
            refreshing: false,
            error: err instanceof Error ? err.message : String(err),
          }));
        }
      } finally {
        loadedRef.current = true;
      }
    };

    void load();
    if (running) {
      timer = window.setInterval(() => void load(), REALTIME_POLL_MS);
    }
    const onVisibility = () => {
      if (document.visibilityState === 'visible') {
        void load();
      }
    };
    document.addEventListener('visibilitychange', onVisibility);
    return () => {
      disposed = true;
      controller?.abort();
      if (timer !== null) {
        window.clearInterval(timer);
      }
      document.removeEventListener('visibilitychange', onVisibility);
    };
  }, [jobId, enabled, running]);

  return state;
}

const PLAN_DAG_PLACEHOLDER_MS = 2500;
const PLAN_DAG_REQUEST_MS = 35000;
const planDagCache = new Map<number, SyncJobPlanDag>();

export interface JobPlanDagState {
  data: SyncJobPlanDag | null;
  delayed: boolean;
  loading: boolean;
  error: string | null;
  refresh: () => void;
}

export function useJobPlanDag(jobId: number | null, enabled: boolean): JobPlanDagState {
  const [data, setData] = useState<SyncJobPlanDag | null>(() => (jobId ? planDagCache.get(jobId) ?? null : null));
  const [loading, setLoading] = useState(false);
  const [delayed, setDelayed] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [nonce, setNonce] = useState(0);

  useEffect(() => {
    const cached = jobId ? planDagCache.get(jobId) : undefined;
    setData((previous) => cached ?? (previous?.job_id === jobId && previous.available ? previous : null));
    setDelayed(false);
    setError(null);
    if (!jobId || !enabled || cached || typeof services.sync?.getJobPlanDag !== 'function') {
      setLoading(false);
      return;
    }
    const controller = new AbortController();
    setLoading(true);
    const placeholder = window.setTimeout(() => setDelayed(true), PLAN_DAG_PLACEHOLDER_MS);
    const deadline = window.setTimeout(() => {
      controller.abort();
      setData({job_id: jobId, available: false, reason: 'timeout', warnings: []});
      setLoading(false);
    }, PLAN_DAG_REQUEST_MS);
    const clearTimers = () => {
      window.clearTimeout(placeholder);
      window.clearTimeout(deadline);
    };
    services.sync
      .getJobPlanDag(jobId, {signal: controller.signal})
      .then((result) => {
        if (controller.signal.aborted || result.job_id !== jobId) {
          return;
        }
        if (result.available && result.webui_job?.jobDag) {
          planDagCache.set(jobId, result);
        }
        setData(result);
      })
      .catch((err) => {
        if (!controller.signal.aborted) {
          setError(err instanceof Error ? err.message : String(err));
        }
      })
      .finally(() => {
        clearTimers();
        if (!controller.signal.aborted) {
          setLoading(false);
        }
      });
    return () => {
      clearTimers();
      controller.abort();
    };
  }, [jobId, enabled, nonce]);

  return {
    data: data?.job_id === jobId ? data : null,
    delayed: loading && delayed,
    loading,
    error,
    refresh: () => {
      if (jobId) {
        planDagCache.delete(jobId);
      }
      setNonce((value) => value + 1);
    },
  };
}
