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

import {describe, expect, it} from 'vitest';
import {
  DeploymentMode,
  NodeRole,
  NodeStatus,
  type NodeInfo,
} from '@/lib/services/cluster/types';
import {
  AgentStatus,
  HostStatus,
  HostType,
  type HostInfo,
} from '@/lib/services/host/types';
import {
  buildDeployNodes,
  completedInstallKey,
  deploymentConfigSignature,
  isInactiveUninstalledNode,
  precheckPortsForHost,
} from '../wizard/deploy-plan';
import {defaultClusterDeployConfig, type HostWithRole} from '../wizard/types';

function host(id: number): HostInfo {
  return {
    id,
    name: `host-${id}`,
    host_type: HostType.BARE_METAL,
    description: '',
    status: HostStatus.CONNECTED,
    agent_status: AgentStatus.INSTALLED,
    ip_address: `10.0.0.${id}`,
    cpu_usage: 0,
    memory_usage: 0,
    disk_usage: 0,
    cpu_cores: 8,
    total_memory: 16 * 1024 * 1024 * 1024,
    last_check: null,
    is_online: true,
    created_at: '2026-12-01T00:00:00Z',
    updated_at: '2026-12-01T00:00:00Z',
  };
}

function selectedHost(id: number, roles: NodeRole[]): HostWithRole {
  return {host: host(id), selected: true, roles};
}

describe('separated deployment planning', () => {
  it('orders every master before workers for cross-host and same-host roles', () => {
    const nodes = buildDeployNodes(
      [
        selectedHost(1, [NodeRole.WORKER]),
        selectedHost(2, [NodeRole.WORKER, NodeRole.MASTER]),
        selectedHost(3, [NodeRole.WORKER]),
      ],
      DeploymentMode.SEPARATED,
    );

    expect(nodes.map(({host: item, role}) => [item.id, role])).toEqual([
      [2, NodeRole.MASTER],
      [1, NodeRole.WORKER],
      [2, NodeRole.WORKER],
      [3, NodeRole.WORKER],
    ]);
  });

  it('checks only the ports required by each host role', () => {
    const config = {
      ...defaultClusterDeployConfig,
      deploymentMode: DeploymentMode.SEPARATED,
      clusterPort: 5801,
      workerPort: 5802,
      javaProxyPort: 18080,
      httpPort: 8080,
    };

    expect(precheckPortsForHost([NodeRole.MASTER], config, true)).toEqual([
      5801, 8080, 18080,
    ]);
    expect(precheckPortsForHost([NodeRole.WORKER], config, true)).toEqual([
      5802, 18080,
    ]);
    expect(
      precheckPortsForHost([NodeRole.MASTER, NodeRole.WORKER], config, true),
    ).toEqual([5801, 8080, 5802, 18080]);
  });

  it('scopes completed install retries to the unchanged deployment fingerprint', () => {
    const config = {
      ...defaultClusterDeployConfig,
      version: '2.3.13',
      installDir: '/opt/seatunnel-2.3.13',
    };
    const signature = deploymentConfigSignature(config);
    const changedSignature = deploymentConfigSignature({
      ...config,
      workerPort: 15802,
    });

    expect(completedInstallKey(signature, 7, NodeRole.MASTER)).toBe(
      completedInstallKey(signature, 7, NodeRole.MASTER),
    );
    expect(completedInstallKey(signature, 7, NodeRole.MASTER)).not.toBe(
      completedInstallKey(changedSignature, 7, NodeRole.MASTER),
    );
  });

  it('removes only inactive nodes that never completed installation', () => {
    const base: NodeInfo = {
      id: 1,
      cluster_id: 2,
      host_id: 3,
      host_name: 'host-3',
      host_ip: '10.0.0.3',
      role: NodeRole.WORKER,
      install_dir: '/opt/seatunnel',
      hazelcast_port: 5802,
      api_port: 0,
      worker_port: 5802,
      status: NodeStatus.PENDING,
      process_pid: 0,
      process_status: '',
      created_at: '2026-12-01T00:00:00Z',
      updated_at: '2026-12-01T00:00:00Z',
    };

    expect(isInactiveUninstalledNode(base)).toBe(true);
    expect(isInactiveUninstalledNode({...base, status: NodeStatus.ERROR})).toBe(
      false,
    );
    expect(
      isInactiveUninstalledNode({...base, status: NodeStatus.RUNNING}),
    ).toBe(false);
    expect(
      isInactiveUninstalledNode({...base, status: NodeStatus.STOPPED}),
    ).toBe(false);
    expect(isInactiveUninstalledNode({...base, process_pid: 123})).toBe(false);
  });
});
