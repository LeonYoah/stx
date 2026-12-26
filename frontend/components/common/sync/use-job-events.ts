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

import {useEffect, useState} from 'react';
import services from '@/lib/services';
import type {SyncJobEventList} from '@/lib/services/sync';

const pending = new Map<number, Promise<SyncJobEventList>>();

function fetchEvents(jobId: number) {
  const request = pending.get(jobId);
  if (request) {return request;}
  const next = services.sync.listJobEvents(jobId, {page_size: 200}).finally(() => pending.delete(jobId));
  pending.set(jobId, next);
  return next;
}

interface EventState extends SyncJobEventList {
  jobId: number;
  loading: boolean;
  refreshing: boolean;
  error: string | null;
}

function initialState(jobId: number): EventState {
  return {jobId, events: [], total: 0, loading: true, refreshing: false, error: null};
}

export function useJobEvents(jobId: number, active: boolean, running: boolean) {
  const [state, setState] = useState(() => initialState(jobId));
  useEffect(() => {
    if (!active || !jobId) {return;}
    let disposed = false;
    let loading = false;
    const load = async () => {
      if (loading || document.visibilityState !== 'visible') {return;}
      loading = true;
      setState((prev) => (prev.jobId === jobId ? {...prev, refreshing: !prev.loading} : initialState(jobId)));
      try {
        const result = await fetchEvents(jobId);
        if (!disposed) {setState({...result, jobId, loading: false, refreshing: false, error: null});}
      } catch (err) {
        if (!disposed)
          {setState((prev) => ({
            ...prev,
            loading: false,
            refreshing: false,
            error: err instanceof Error ? err.message : String(err),
          }));}
      } finally {
        loading = false;
      }
    };
    void load();
    const timer = running ? window.setInterval(load, 10000) : null;
    document.addEventListener('visibilitychange', load);
    return () => {
      disposed = true;
      if (timer !== null) {window.clearInterval(timer);}
      document.removeEventListener('visibilitychange', load);
    };
  }, [active, jobId, running]);
  return state.jobId === jobId ? state : initialState(jobId);
}
