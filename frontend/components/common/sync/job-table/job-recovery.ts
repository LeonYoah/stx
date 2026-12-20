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

import {isK8sAppTemplateInfra} from '@/lib/infra';
import {isSeatunnelVersionAtLeast} from '@/lib/seatunnel-version';
import type {ClusterInfo} from '@/lib/services/cluster';
import type {
  SyncJobSummary,
  SyncRecoverJobRequest,
  SyncRestoreMode,
} from '@/lib/services/sync';
import {isK8sApplicationJob} from '../sync-studio-utils';

function supportsManualRestore(version: unknown): boolean {
  if (typeof version !== 'string') {
    return false;
  }
  const normalized = version.trim().replace(/^v/i, '');
  return (
    /^\d+\.\d+\.\d+(?:[-+][\w.-]+)?$/.test(normalized) &&
    isSeatunnelVersionAtLeast(normalized, '3.0.0')
  );
}

export function restoreModeRestriction(
  job: SyncJobSummary,
  mode: SyncRestoreMode = 'auto',
  draftCluster?: Pick<ClusterInfo, 'version' | 'infra_type'> | null,
) {
  if (mode === 'auto') {
    return null;
  }
  if (
    !supportsManualRestore(job.submit_spec?.engine_version) ||
    (draftCluster && !supportsManualRestore(draftCluster.version))
  ) {
    return 'restore_version';
  }
  if (
    mode === 'savepoint' &&
    (isK8sApplicationJob(job.submit_spec) ||
      isK8sAppTemplateInfra(draftCluster?.infra_type))
  ) {
    return 'application_savepoint';
  }
  return null;
}

export function buildRecoverRequest(
  mode: SyncRestoreMode = 'auto',
  draft?: SyncRecoverJobRequest['draft'],
): SyncRecoverJobRequest | undefined {
  if (mode === 'auto') {
    return draft ? {draft} : undefined;
  }
  return draft ? {draft, restore_mode: mode} : {restore_mode: mode};
}
