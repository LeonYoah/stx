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

import type {ChipTone} from '@/components/common/layout';
import type {K8sPodInfo} from '@/lib/services/cluster/types';

export function resolveK8sPhaseTone(phase?: string | null): ChipTone {
  const upper = (typeof phase === 'string' ? phase : '').trim().toUpperCase();
  if (
    upper === 'RUNNING' ||
    upper === 'SUCCEEDED' ||
    upper === 'FINISHED' ||
    upper === 'SUCCESS'
  ) {
    return 'emerald';
  }
  if (
    upper === 'FAILED' ||
    upper === 'ERROR' ||
    upper === 'CRASHLOOPBACKOFF' ||
    upper === 'IMAGEPULLBACKOFF' ||
    upper === 'ERRIMAGEPULL' ||
    upper === 'OOMKILLED' ||
    upper === 'EVICTED' ||
    upper === 'UNKNOWN'
  ) {
    return 'rose';
  }
  if (
    upper === 'DEPLOYING' ||
    upper === 'PENDING' ||
    upper === 'SUBMITTING' ||
    upper === 'CONTAINERCREATING' ||
    upper === 'PODINITIALIZING' ||
    upper === 'TERMINATING'
  ) {
    return 'amber';
  }
  return 'muted';
}

export function isK8sPodSucceeded(pod: Pick<K8sPodInfo, 'phase'>): boolean {
  const upper = String(pod.phase || '').trim().toUpperCase();
  return upper === 'SUCCEEDED' || upper === 'FINISHED' || upper === 'SUCCESS';
}

export function isK8sPodReadyHealthy(
  pod: Pick<K8sPodInfo, 'ready' | 'phase'>,
): boolean {
  return (
    Boolean(pod.ready) && String(pod.phase || '').trim().toUpperCase() === 'RUNNING'
  );
}

export function isK8sPodAbnormal(
  pod: Pick<K8sPodInfo, 'ready' | 'phase'>,
): boolean {
  if (isK8sPodReadyHealthy(pod) || isK8sPodSucceeded(pod)) {
    return false;
  }
  return true;
}

export function getK8sPodBadgeTone(
  pod: Pick<K8sPodInfo, 'ready' | 'phase'>,
): ChipTone {
  const upper = String(pod.phase || '').trim().toUpperCase();
  if (isK8sPodSucceeded(pod)) {
    return 'emerald';
  }
  if (upper === 'RUNNING') {
    return pod.ready ? 'emerald' : 'amber';
  }
  const phaseTone = resolveK8sPhaseTone(pod.phase);
  if (phaseTone !== 'muted') {
    return phaseTone;
  }
  return pod.ready ? 'emerald' : 'muted';
}
