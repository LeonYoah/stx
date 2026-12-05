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

import {
  DeploymentMode,
  NodeRole,
  NodeStatus,
  type NodeInfo,
} from '@/lib/services/cluster/types';
import type {HostInfo} from '@/lib/services/host/types';
import type {ClusterDeployConfig, HostWithRole} from './types';

export interface DeployNodePlan {
  host: HostInfo;
  role: NodeRole;
}

export function buildDeployNodes(
  selectedHosts: HostWithRole[],
  deploymentMode: DeploymentMode,
): DeployNodePlan[] {
  if (deploymentMode === DeploymentMode.HYBRID) {
    return selectedHosts.map((item) => ({
      host: item.host,
      role: NodeRole.MASTER_WORKER,
    }));
  }

  return selectedHosts
    .flatMap((item) =>
      item.roles.map((role) => ({
        host: item.host,
        role,
      })),
    )
    .sort((a, b) => deployRoleOrder(a.role) - deployRoleOrder(b.role));
}

function deployRoleOrder(role: NodeRole): number {
  if (role === NodeRole.MASTER || role === NodeRole.MASTER_WORKER) {
    return 0;
  }
  return 1;
}

export function precheckPortsForHost(
  hostRoles: NodeRole[],
  config: Pick<
    ClusterDeployConfig,
    | 'deploymentMode'
    | 'clusterPort'
    | 'workerPort'
    | 'javaProxyPort'
    | 'httpPort'
  >,
  httpEnabled: boolean,
): number[] {
  const ports: number[] = [];
  const addPort = (port: number | undefined) => {
    if (port && !ports.includes(port)) {
      ports.push(port);
    }
  };

  if (config.deploymentMode === DeploymentMode.SEPARATED) {
    if (hostRoles.includes(NodeRole.MASTER)) {
      addPort(config.clusterPort);
      if (httpEnabled) {
        addPort(config.httpPort);
      }
    }
    if (hostRoles.includes(NodeRole.WORKER)) {
      addPort(config.workerPort);
    }
  } else {
    addPort(config.clusterPort);
    if (httpEnabled) {
      addPort(config.httpPort);
    }
  }
  addPort(config.javaProxyPort);
  return ports;
}

export interface DeployMemberAddresses {
  masterAddresses: string[];
  workerAddresses: string[];
}

export function buildDeployMemberAddresses(
  deployNodes: DeployNodePlan[],
  deploymentMode: DeploymentMode,
): DeployMemberAddresses {
  if (deploymentMode === DeploymentMode.HYBRID) {
    return {
      masterAddresses: Array.from(
        new Set(
          deployNodes
            .map((node) => (node.host.ip_address || '').trim())
            .filter(Boolean),
        ),
      ),
      workerAddresses: [],
    };
  }

  return {
    masterAddresses: Array.from(
      new Set(
        deployNodes
          .filter((node) => node.role === NodeRole.MASTER)
          .map((node) => (node.host.ip_address || '').trim())
          .filter(Boolean),
      ),
    ),
    workerAddresses: Array.from(
      new Set(
        deployNodes
          .filter((node) => node.role === NodeRole.WORKER)
          .map((node) => (node.host.ip_address || '').trim())
          .filter(Boolean),
      ),
    ),
  };
}

export function bareMetalPrecheckSignature(
  selectedHosts: HostWithRole[],
  config: Pick<
    ClusterDeployConfig,
    | 'deploymentMode'
    | 'version'
    | 'installDir'
    | 'clusterPort'
    | 'workerPort'
    | 'javaProxyPort'
    | 'httpPort'
  >,
  httpEnabled: boolean,
): string {
  return JSON.stringify({
    hosts: selectedHosts.map((item) => ({
      id: item.host.id,
      roles: [...item.roles].sort(),
      javaHome: (item.javaHome || '').trim(),
      ports: precheckPortsForHost(item.roles, config, httpEnabled),
    })),
    deploymentMode: config.deploymentMode,
    version: config.version.trim(),
    installDir: config.installDir.trim(),
  });
}

export function deploymentConfigSignature(
  config: ClusterDeployConfig,
  members?: DeployMemberAddresses,
): string {
  const normalizedProfiles = Object.fromEntries(
    Object.entries(config.selectedPluginProfiles || {})
      .sort(([a], [b]) => a.localeCompare(b))
      .map(([plugin, profiles]) => [plugin, [...profiles].sort()]),
  );

  return JSON.stringify({
    deploymentMode: config.deploymentMode,
    version: config.version.trim(),
    installDir: config.installDir.trim(),
    mirror: config.mirror,
    clusterPort: config.clusterPort,
    httpPort: config.httpPort,
    workerPort: config.workerPort,
    javaProxyPort: config.javaProxyPort,
    runtime: config.runtime,
    jvm: config.jvm,
    checkpoint: config.checkpoint,
    imap: config.imap,
    selectedPlugins: [...config.selectedPlugins].sort(),
    selectedPluginProfiles: normalizedProfiles,
    masterAddresses: [...(members?.masterAddresses || [])].sort(),
    workerAddresses: [...(members?.workerAddresses || [])].sort(),
  });
}

export function completedInstallKey(
  signature: string,
  hostId: number,
  role: NodeRole,
  javaHome = '',
): string {
  return `${signature}:${hostId}:${role}:${javaHome.trim()}`;
}

export function needsStopBeforeReinstall(node: NodeInfo | undefined): boolean {
  if (!node) {
    return false;
  }
  return node.status === NodeStatus.RUNNING || node.process_pid > 0;
}

export function isInactiveUninstalledNode(node: NodeInfo): boolean {
  if (
    node.status === NodeStatus.RUNNING ||
    node.status === NodeStatus.INSTALLING ||
    node.process_pid > 0
  ) {
    return false;
  }
  return (
    node.status === NodeStatus.PENDING ||
    node.status === NodeStatus.STOPPED ||
    node.status === NodeStatus.ERROR
  );
}
