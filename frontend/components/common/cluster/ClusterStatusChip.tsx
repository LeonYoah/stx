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

import {useTranslations} from 'next-intl';
import {SoftChip, type ChipTone} from '@/components/common/layout';
import {getClusterCapabilitiesFromCluster} from '@/lib/cluster-capabilities';
import {
  ClusterStatus,
  NodeStatus,
  type ClusterInfo,
} from '@/lib/services/cluster/types';
import {cn} from '@/lib/utils';

const DOT_TONES: Record<ChipTone, string> = {
  emerald: 'bg-emerald-500',
  blue: 'bg-blue-500',
  amber: 'bg-amber-500',
  rose: 'bg-rose-500',
  muted: 'bg-muted-foreground/60',
};

type ClusterStatusTarget = Pick<
  ClusterInfo,
  'status' | 'online_nodes' | 'health_status' | 'infra_type' | 'auto_registered'
>;

export function isClusterRunningUnhealthy(
  cluster: ClusterStatusTarget,
): boolean {
  const caps = getClusterCapabilitiesFromCluster(cluster);
  if (cluster.health_status === 'unhealthy') {
    return true;
  }
  return (
    caps.hasPersistentNodes &&
    cluster.status === ClusterStatus.RUNNING &&
    cluster.online_nodes === 0
  );
}

function resolveClusterTone(
  cluster: ClusterStatusTarget,
): {tone: ChipTone; pulse?: boolean} {
  if (isClusterRunningUnhealthy(cluster)) {
    return {tone: 'rose'};
  }
  if (cluster.health_status === 'degraded') {
    return {tone: 'amber'};
  }
  const caps = getClusterCapabilitiesFromCluster(cluster);
  if (caps.isK8sAppTemplate) {
    if (
      cluster.health_status === 'healthy' ||
      cluster.status === ClusterStatus.RUNNING
    ) {
      return {tone: 'emerald'};
    }
    return {tone: 'muted'};
  }
  switch (cluster.status) {
    case ClusterStatus.RUNNING:
      return {tone: 'emerald'};
    case ClusterStatus.DEPLOYING:
      return {tone: 'blue', pulse: true};
    case ClusterStatus.ERROR:
      return {tone: 'rose'};
    case ClusterStatus.CREATED:
    case ClusterStatus.STOPPED:
    default:
      return {tone: 'muted'};
  }
}

export function ClusterStatusChip({
  cluster,
  className,
}: {
  cluster: ClusterStatusTarget;
  className?: string;
}) {
  const t = useTranslations();
  const caps = getClusterCapabilitiesFromCluster(cluster);
  const unhealthy = isClusterRunningUnhealthy(cluster);
  const {tone, pulse} = resolveClusterTone(cluster);
  const key = unhealthy
    ? 'cluster.healthStatuses.unhealthy'
    : cluster.health_status === 'degraded'
      ? 'cluster.healthStatuses.degraded'
      : caps.isK8sAppTemplate &&
          (cluster.health_status === 'healthy' ||
            cluster.status === ClusterStatus.RUNNING)
        ? 'cluster.k8s.appTemplateReadyStatus'
        : `cluster.statuses.${cluster.status}`;
  const label = t.has(key) ? t(key) : cluster.status;

  return (
    <SoftChip tone={tone} className={cn('font-medium', className)}>
      <span
        className={cn(
          'size-1.5 shrink-0 rounded-full',
          DOT_TONES[tone],
          pulse && 'animate-pulse',
        )}
        aria-hidden
      />
      <span className='whitespace-nowrap'>{label}</span>
    </SoftChip>
  );
}

function resolveNodeTone(status: NodeStatus): {tone: ChipTone; pulse?: boolean} {
  switch (status) {
    case NodeStatus.RUNNING:
      return {tone: 'emerald'};
    case NodeStatus.INSTALLING:
    case NodeStatus.PENDING:
      return {tone: 'blue', pulse: status === NodeStatus.INSTALLING};
    case NodeStatus.ERROR:
    case NodeStatus.OFFLINE:
      return {tone: 'rose'};
    case NodeStatus.STOPPED:
    default:
      return {tone: 'muted'};
  }
}

export function NodeStatusChip({
  status,
  className,
}: {
  status: NodeStatus;
  className?: string;
}) {
  const t = useTranslations();
  const {tone, pulse} = resolveNodeTone(status);
  const key = `cluster.nodeStatuses.${status}`;
  const label = t.has(key) ? t(key) : status;

  return (
    <SoftChip tone={tone} className={cn('font-medium', className)}>
      <span
        className={cn(
          'size-1.5 shrink-0 rounded-full',
          DOT_TONES[tone],
          pulse && 'animate-pulse',
        )}
        aria-hidden
      />
      <span className='whitespace-nowrap'>{label}</span>
    </SoftChip>
  );
}
