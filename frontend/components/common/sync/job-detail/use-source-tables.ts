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

import {useEffect, useState} from 'react';
import services from '@/lib/services';
import type {SyncJobSourceMetadata} from '@/lib/services/sync';

export function useSourceTables(
  jobId?: number,
  engineJobId?: string,
  executionId?: string,
) {
  const key =
    jobId && engineJobId
      ? JSON.stringify([jobId, engineJobId, executionId])
      : '';
  const [revision, setRevision] = useState(0);
  const [result, setResult] = useState<{
    key: string;
    data?: SyncJobSourceMetadata;
    reason?: string;
    loading?: boolean;
  }>();
  useEffect(() => {
    if (!key || !jobId) {
      return;
    }
    const controller = new AbortController();
    const {signal} = controller;
    setResult((previous) => ({
      key,
      loading: true,
      data: previous?.key === key ? previous.data : undefined,
    }));
    const timer = window.setTimeout(() => {
      controller.abort();
      setResult({key, reason: 'timeout'});
    }, 5500);
    async function load(id: number) {
      try {
        const data = await services.sync.getJobSourceMetadata(id, {signal});
        if (signal.aborted) {
          return;
        }
        if (data.reason) {
          setResult({key, reason: data.reason});
        } else if (
          data.jobId !== String(id) ||
          data.engineJobId !== engineJobId ||
          (executionId != null && data.executionId !== executionId)
        ) {
          setResult({key, reason: 'identity_mismatch'});
        } else {
          setResult({key, data});
        }
      } catch {
        if (!signal.aborted) {
          setResult({key, reason: 'inspect_failed'});
        }
      } finally {
        window.clearTimeout(timer);
      }
    }
    void load(jobId);
    return () => {
      window.clearTimeout(timer);
      controller.abort();
    };
  }, [key, jobId, engineJobId, executionId, revision]);
  const current = result?.key === key ? result : undefined;
  return {
    data: current?.data,
    reason: current?.reason,
    loading: Boolean(key && (!current || current.loading)),
    refresh: key ? () => setRevision((value) => value + 1) : undefined,
  };
}
