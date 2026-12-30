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
import {useTranslations} from 'next-intl';
import {toast} from '@/lib/toast';
import services from '@/lib/services';
import type {RuntimeStorageListItem} from '@/lib/services/cluster/types';
import type {
  SyncCheckpointSnapshot,
  SyncJobSummary,
} from '@/lib/services/sync';
import {
  getSyncJobClusterId,
  submitSpecExecutionMode,
} from '../sync-studio-utils';

const CHECKPOINT_SNAPSHOT_LIMIT = 20;
const CHECKPOINT_POLL_MS = 3000;

export interface UseJobCheckpointOptions {
  job: SyncJobSummary | null;
  enabled: boolean;
}

export interface UseJobCheckpointResult {
  snapshot: SyncCheckpointSnapshot | null;
  loading: boolean;
  files: RuntimeStorageListItem[];
  filesLoading: boolean;
  reload: () => void;
}

function unverifiedExternalRun(job: SyncJobSummary | null) {
  return job?.source === 'external' &&
    (job.external_run_pending || job.external_runs?.length !== 1 ||
      job.external_runs[0].id !== job.id);
}

export function useJobCheckpoint({
  job,
  enabled,
}: UseJobCheckpointOptions): UseJobCheckpointResult {
  const t = useTranslations('workbenchStudio');
  const [snapshot, setSnapshot] = useState<SyncCheckpointSnapshot | null>(null);
  const [loading, setLoading] = useState(false);
  const [files, setFiles] = useState<RuntimeStorageListItem[]>([]);
  const [filesLoading, setFilesLoading] = useState(false);
  const requestVersionRef = useRef(0);
  const jobId = job?.id ?? null;
  const isolated = unverifiedExternalRun(job);

  useEffect(() => {
    requestVersionRef.current += 1;
    setSnapshot(null);
    setFiles([]);
    setLoading(false);
    setFilesLoading(false);
  }, [jobId, isolated]);

  const loadSnapshot = useCallback(
    async (id: number | null, silent = false) => {
      if (!id) {
        setSnapshot(null);
        return;
      }
      const requestVersion = requestVersionRef.current;
      if (!silent) {
        setLoading(true);
      }
      try {
        const data = await services.sync.getJobCheckpoint(id, {
          limit: CHECKPOINT_SNAPSHOT_LIMIT,
        });
        if (requestVersionRef.current !== requestVersion) {
          return;
        }
        setSnapshot(data);
      } catch (error) {
        if (requestVersionRef.current !== requestVersion) {
          return;
        }
        if (!silent) {
          toast.error(
            error instanceof Error ? error.message : t('loadCheckpointFailed'),
          );
        }
        setSnapshot(null);
      } finally {
        if (!silent && requestVersionRef.current === requestVersion) {
          setLoading(false);
        }
      }
    },
    [t],
  );

  const loadFiles = useCallback(
    async (target: SyncJobSummary | null, silent = false) => {
      const clusterId = getSyncJobClusterId(target);
      const engineJobId = (
        target?.engine_job_id ||
        target?.platform_job_id ||
        ''
      ).trim();
      const submitSpec = (target?.submit_spec ?? {}) as Record<string, unknown>;
      const isK8sAppJob =
        submitSpec['execution_backend'] === 'kubernetes_application';
      if (
        !target ||
        unverifiedExternalRun(target) ||
        submitSpecExecutionMode(target.submit_spec) === 'local' ||
        isK8sAppJob ||
        !clusterId ||
        !engineJobId
      ) {
        setFiles([]);
        return;
      }
      const requestVersion = requestVersionRef.current;
      if (!silent) {
        setFilesLoading(true);
      }
      try {
        const runtimeStorageResult =
          await services.cluster.getRuntimeStorageSafe(clusterId);
        if (requestVersionRef.current !== requestVersion) {
          return;
        }
        const namespace = runtimeStorageResult.success
          ? runtimeStorageResult.data?.checkpoint?.namespace?.trim() || ''
          : '';
        if (!namespace) {
          setFiles([]);
          return;
        }
        const browsePath = `${namespace.replace(/\/+$/, '')}/${engineJobId}`;
        const listResult = await services.cluster.listRuntimeStorageSafe(
          clusterId,
          'checkpoint',
          {
            path: browsePath,
            recursive: true,
            limit: 200,
          },
        );
        if (requestVersionRef.current !== requestVersion) {
          return;
        }
        if (!listResult.success || !listResult.data) {
          setFiles([]);
          return;
        }
        const items = Array.isArray(listResult.data.items)
          ? listResult.data.items
              .filter((item) => {
                if (item.directory || !item.path) {
                  return false;
                }
                if (target.source !== 'external') {
                  return true;
                }
                const modified = Date.parse(item.modified_at ?? '');
                return modified >= Date.parse(target.started_at ?? '') &&
                  (!target.finished_at || modified < Date.parse(target.finished_at) + 1000);
              })
              .sort((left, right) =>
                (right.modified_at || '').localeCompare(left.modified_at || ''),
              )
          : [];
        setFiles(items);
      } finally {
        if (!silent && requestVersionRef.current === requestVersion) {
          setFilesLoading(false);
        }
      }
    },
    [],
  );

  useEffect(() => {
    if (!enabled) {
      return;
    }
    void loadSnapshot(jobId);
  }, [enabled, jobId, isolated, loadSnapshot]);

  useEffect(() => {
    if (!enabled) {
      return;
    }
    void loadFiles(job);
  }, [enabled, job, loadFiles]);

  useEffect(() => {
    if (
      !enabled ||
      !job ||
      (job.status !== 'pending' && job.status !== 'running')
    ) {
      return;
    }
    const timer = window.setInterval(() => {
      void loadSnapshot(job.id, true);
    }, CHECKPOINT_POLL_MS);
    return () => window.clearInterval(timer);
  }, [enabled, job, loadSnapshot]);

  const reload = useCallback(() => {
    void loadSnapshot(jobId);
    void loadFiles(job);
  }, [jobId, job, loadSnapshot, loadFiles]);

  const unavailable = isolated || snapshot?.empty_reason === 'checkpoint_run_unavailable';
  return {
    snapshot: isolated && snapshot?.available ? null : snapshot,
    loading,
    files: unavailable ? [] : files,
    filesLoading,
    reload,
  };
}
