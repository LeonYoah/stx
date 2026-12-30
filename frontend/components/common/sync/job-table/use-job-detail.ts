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
import services from '@/lib/services';
import type {
  SyncJobInstance,
  SyncJobSummary,
} from '@/lib/services/sync';
import {
  getDisplayJobLifecycleStatus,
  isFullJobRecord,
  isJobLifecycleActive,
  mergeJobSummaryWithFull,
} from '../sync-studio-utils';

export interface UseJobDetailOptions {
  job: SyncJobSummary | null;
  enabled: boolean;
  activePollMs?: number;
}

export function useJobDetail({
  job,
  enabled,
  activePollMs = 0,
}: UseJobDetailOptions): SyncJobInstance | null {
  const jobId = job?.id ?? null;
  const [fullJob, setFullJob] = useState<SyncJobInstance | null>(null);
  const refetchedAtRef = useRef('');
  const adoptFull = useCallback(
    (next: SyncJobInstance | null | undefined) => {
      if (!next) {
        return;
      }
      setFullJob((prev) => {
        if (prev && prev.id === next.id) {
          const prevTs = Date.parse(prev.updated_at || '');
          const nextTs = Date.parse(next.updated_at || '');
          if (
            Number.isFinite(prevTs) &&
            Number.isFinite(nextTs) &&
            nextTs < prevTs
          ) {
            return prev;
          }
        }
        return next;
      });
    },
    [],
  );

  useEffect(() => {
    refetchedAtRef.current = '';
    setFullJob((prev) => (prev && prev.id === jobId ? prev : null));
  }, [jobId]);

  const detailJob = useMemo<SyncJobInstance | null>(
    () =>
      job
        ? mergeJobSummaryWithFull(
            job,
            fullJob && fullJob.id === job.id ? fullJob : null,
          )
        : null,
    [job, fullJob],
  );

  useEffect(() => {
    if (!job) {
      return;
    }
    if (isFullJobRecord(job)) {
      setFullJob((prev) => {
        if (prev && prev.id === job.id) {
          const prevTs = Date.parse(prev.updated_at || '');
          const nextTs = Date.parse(job.updated_at || '');
          if (
            Number.isFinite(prevTs) &&
            Number.isFinite(nextTs) &&
            prevTs >= nextTs
          ) {
            return prev;
          }
        }
        return job as SyncJobInstance;
      });
      return;
    }
    if (!enabled || !fullJob || fullJob.id !== job.id) {
      return;
    }
    const rowTs = Date.parse(job.updated_at || '');
    const fullTs = Date.parse(fullJob.updated_at || '');
    if (
      Number.isFinite(rowTs) &&
      Number.isFinite(fullTs) &&
      rowTs > fullTs &&
      job.updated_at !== refetchedAtRef.current
    ) {
      refetchedAtRef.current = job.updated_at || '';
      void services.sync
        .getJob(job.id)
        .then(adoptFull)
        .catch(() => {});
    }
  }, [adoptFull, job, enabled, fullJob]);

  const active = detailJob
    ? isJobLifecycleActive(getDisplayJobLifecycleStatus(detailJob))
    : false;
  const pollMs = active || activePollMs <= 0
    ? activePollMs
    : detailJob?.source === 'external'
      ? Math.max(30_000, activePollMs)
      : 0;

  const loadDetail = useCallback(
    async (id: number, cancelledRef: {current: boolean}) => {
      try {
        const next = await services.sync.getJob(id);
        if (!cancelledRef.current) {
          adoptFull(next);
        }
      } catch {
      }
    },
    [adoptFull],
  );

  useEffect(() => {
    if (!enabled || !jobId) {
      return;
    }
    const cancelledRef = {current: false};
    void loadDetail(jobId, cancelledRef);
    if (pollMs <= 0) {
      return () => {
        cancelledRef.current = true;
      };
    }
    const timer = window.setInterval(() => {
      void loadDetail(jobId, cancelledRef);
    }, pollMs);
    return () => {
      cancelledRef.current = true;
      window.clearInterval(timer);
    };
  }, [enabled, jobId, pollMs, loadDetail]);

  return detailJob;
}
