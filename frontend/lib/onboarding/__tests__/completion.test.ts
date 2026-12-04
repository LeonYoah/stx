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
  evaluateAllSteps,
  evaluateCluster,
  evaluateFirstScript,
  evaluateHostsAgents,
  evaluateResources,
  findReadyInventoryCombo,
  isHostAgentReady,
  isK8sOnboardingContext,
  normalizeInventoryVersion,
  resolveOnboardingTargetCluster,
  shouldBindOnboardingTargetCluster,
  shouldEvaluateOnboardingProgress,
  stepsForPath,
} from '../completion';
import {DEFAULT_ONBOARDING_STATE, ONBOARDING_STEP_IDS} from '../types';

describe('stepsForPath (#109 simplified)', () => {
  it('new path has 4 steps without proxy; existing has 3', () => {
    expect(stepsForPath('new')).toEqual([
      ONBOARDING_STEP_IDS.resources,
      ONBOARDING_STEP_IDS.hostsAgents,
      ONBOARDING_STEP_IDS.cluster,
      ONBOARDING_STEP_IDS.firstScript,
    ]);
    expect(stepsForPath('existing')).toEqual([
      ONBOARDING_STEP_IDS.hostsAgents,
      ONBOARDING_STEP_IDS.cluster,
      ONBOARDING_STEP_IDS.firstScript,
    ]);
    expect(stepsForPath('new')).not.toContain('proxy' as never);
  });
});

describe('findReadyInventoryCombo AC6', () => {
  it('completes when local 3.0.0 package and jdbc plugin match (t3 case)', () => {
    const combo = findReadyInventoryCombo(
      [{version: '3.0.0', isLocal: true}],
      [{name: 'jdbc', version: '3.0.0'}],
    );
    expect(combo.ok).toBe(true);
    if (combo.ok) {
      expect(combo.version).toBe('3.0.0');
      expect(combo.pluginNames).toContain('jdbc');
    }
  });

  it('allows jdbc without profile keys', () => {
    const result = evaluateResources(
      [{version: '3.0.0', isLocal: true}],
      [{name: 'jdbc', version: '3.0.0', selectedProfileKeys: []}],
    );
    expect(result.status).toBe('complete');
  });

  it('reports package_missing when no local package', () => {
    expect(
      findReadyInventoryCombo([], [{name: 'jdbc', version: '3.0.0'}]).ok,
    ).toBe(false);
    expect(
      evaluateResources([], [{name: 'jdbc', version: '3.0.0'}]).errorMessage,
    ).toBe('package_missing');
  });

  it('reports plugin_missing when package exists but only other-version plugins', () => {
    const combo = findReadyInventoryCombo(
      [{version: '3.0.0', isLocal: true}],
      [{name: 'jdbc', version: '2.3.12'}],
    );
    expect(combo).toEqual({ok: false, reason: 'plugin_missing'});
  });

  it('does not mix package 3.0.0 with plugin 2.3.12', () => {
    const result = evaluateResources(
      [
        {version: '3.0.0', isLocal: true},
        {version: '2.3.12', isLocal: false},
      ],
      [{name: 'jdbc', version: '2.3.12'}],
    );
    expect(result.status).toBe('incomplete');
    expect(result.errorMessage).toBe('plugin_missing');
  });

  it('normalizes leading v for matching', () => {
    expect(normalizeInventoryVersion('v3.0.0')).toBe('3.0.0');
    const combo = findReadyInventoryCombo(
      [{version: 'v3.0.0', isLocal: true}],
      [{name: 'jdbc', version: '3.0.0'}],
    );
    expect(combo.ok).toBe(true);
  });

  it('ignores remote-only catalog packages', () => {
    const result = evaluateResources(
      [{version: '3.0.0', isLocal: false}],
      [{name: 'jdbc', version: '3.0.0'}],
    );
    expect(result.errorMessage).toBe('package_missing');
  });

  it('auto-completes resources in Kubernetes image mode without local packages', () => {
    const result = evaluateResources([], [], {
      k8sImageMode: true,
      packagesFetchFailed: true,
      pluginsFetchFailed: true,
    });
    expect(result.status).toBe('complete');
    expect(result.meta?.k8sImageReady).toBe(true);
  });
});

describe('isHostAgentReady AC7 & Kubernetes hosts', () => {
  it('requires installed AND online together for bare metal', () => {
    expect(
      isHostAgentReady({is_online: true, agent_status: 'installed'}),
    ).toBe(true);
    expect(
      isHostAgentReady({is_online: false, agent_status: 'installed'}),
    ).toBe(false);
    expect(
      isHostAgentReady({is_online: true, agent_status: 'not_installed'}),
    ).toBe(false);
    expect(
      isHostAgentReady({status: 'connected', agent_status: 'installed'}),
    ).toBe(true);
    expect(
      isHostAgentReady({
        host_type: 'bare_metal',
        is_online: true,
        agent_status: 'not_installed',
      }),
    ).toBe(false);
  });

  it('treats online Kubernetes and Docker hosts as ready without an Agent', () => {
    expect(
      isHostAgentReady({
        host_type: 'kubernetes',
        is_online: true,
        status: 'connected',
      }),
    ).toBe(true);
    expect(
      isHostAgentReady({
        host_type: 'kubernetes',
        status: 'connected',
      }),
    ).toBe(true);
    expect(
      isHostAgentReady({
        host_type: 'kubernetes',
        is_online: false,
        status: 'error',
      }),
    ).toBe(false);
    expect(
      isHostAgentReady({
        host_type: 'kubernetes',
        is_online: false,
        status: 'connected',
      }),
    ).toBe(false);
    expect(
      isHostAgentReady({
        host_type: 'docker',
        is_online: true,
        status: 'connected',
      }),
    ).toBe(true);
    expect(
      isHostAgentReady({
        host_type: 'docker',
        is_online: false,
        status: 'offline',
      }),
    ).toBe(false);
  });
});

describe('isK8sOnboardingContext', () => {
  it('detects K8s mode from target cluster, all-K8s clusters, or all-K8s hosts', () => {
    expect(
      isK8sOnboardingContext({
        hosts: [],
        clusters: [],
        resolvedTargetClusterId: null,
      }),
    ).toBe(false);
    expect(
      isK8sOnboardingContext({
        hosts: [
          {
            id: 1,
            name: 'local',
            hostType: 'kubernetes',
            isOnline: true,
            agentReady: true,
          },
        ],
        clusters: [],
        resolvedTargetClusterId: null,
      }),
    ).toBe(true);
    expect(
      isK8sOnboardingContext({
        hosts: [
          {
            id: 1,
            name: 'local',
            hostType: 'kubernetes',
            isOnline: true,
            agentReady: true,
          },
          {
            id: 2,
            name: 'bm-1',
            hostType: 'bare_metal',
            isOnline: true,
            agentReady: true,
          },
        ],
        clusters: [],
        resolvedTargetClusterId: null,
      }),
    ).toBe(false);
    expect(
      isK8sOnboardingContext({
        hosts: [
          {
            id: 1,
            name: 'local',
            hostType: 'kubernetes',
            isOnline: true,
            agentReady: true,
          },
          {
            id: 2,
            name: 'bm-1',
            hostType: 'bare_metal',
            isOnline: true,
            agentReady: true,
          },
        ],
        clusters: [
          {id: 11, infraType: 'bare_metal'},
          {id: 14, infraType: 'kubernetes_session', k8sHostId: 1},
        ],
        resolvedTargetClusterId: 14,
      }),
    ).toBe(true);
    expect(
      isK8sOnboardingContext({
        hosts: [
          {
            id: 1,
            name: 'local',
            hostType: 'kubernetes',
            isOnline: true,
            agentReady: true,
          },
          {
            id: 2,
            name: 'bm-1',
            hostType: 'bare_metal',
            isOnline: true,
            agentReady: true,
          },
        ],
        clusters: [
          {id: 11, infraType: 'bare_metal'},
          {id: 14, infraType: 'kubernetes_session', k8sHostId: 1},
        ],
        resolvedTargetClusterId: 11,
      }),
    ).toBe(false);
    expect(
      isK8sOnboardingContext({
        hosts: [
          {
            id: 2,
            name: 'bm-1',
            hostType: 'bare_metal',
            isOnline: true,
            agentReady: true,
          },
        ],
        clusters: [
          {id: 14, infraType: 'kubernetes_session', k8sHostId: 1},
          {id: 18, infraType: 'kubernetes_application_template', k8sHostId: 1},
        ],
        resolvedTargetClusterId: null,
      }),
    ).toBe(true);
  });
});

describe('evaluateHostsAgents AC7', () => {
  it('incomplete with no hosts before cluster', () => {
    expect(evaluateHostsAgents([], [], null).errorMessage).toBe(
      'hosts_missing',
    );
  });

  it('completes when every managed host is online and ready', () => {
    const hosts = [
      {
        id: 1,
        name: 'alpha',
        isOnline: true,
        agentReady: isHostAgentReady({
          is_online: true,
          agent_status: 'installed',
        }),
      },
      {
        id: 2,
        name: 'beta',
        isOnline: true,
        agentReady: isHostAgentReady({
          is_online: true,
          agent_status: 'installed',
        }),
      },
    ];
    const result = evaluateHostsAgents(hosts, [], null);
    expect(result.status).toBe('complete');
    expect(result.missing).toBeUndefined();
  });

  it('stays incomplete and names the offline host when one of many is down', () => {
    const hosts = [
      {
        id: 1,
        name: 'alpha',
        isOnline: true,
        agentReady: isHostAgentReady({
          is_online: true,
          agent_status: 'installed',
        }),
      },
      {
        id: 2,
        name: 'beta',
        isOnline: false,
        agentReady: isHostAgentReady({
          is_online: false,
          agent_status: 'installed',
        }),
      },
    ];
    const result = evaluateHostsAgents(hosts, [], null);
    expect(result.status).toBe('incomplete');
    expect(result.errorMessage).toBe('hosts_not_connected');
    expect(result.missing).toEqual(['beta']);
  });

  it('lists every host name when all managed hosts are offline', () => {
    const hosts = [
      {
        id: 1,
        name: 'alpha',
        isOnline: false,
        agentReady: isHostAgentReady({
          is_online: false,
          agent_status: 'installed',
        }),
      },
      {
        id: 2,
        name: 'beta',
        isOnline: false,
        agentReady: isHostAgentReady({
          is_online: false,
          agent_status: 'installed',
        }),
      },
    ];
    const result = evaluateHostsAgents(hosts, [], null);
    expect(result.status).toBe('incomplete');
    expect(result.errorMessage).toBe('hosts_not_connected');
    expect(result.missing).toEqual(['alpha', 'beta']);
  });

  it('after bind checks all node hosts, not unrelated hosts', () => {
    const result = evaluateHostsAgents(
      [
        {id: 1, name: 'a', isOnline: true, agentReady: true},
        {id: 2, name: 'b', isOnline: true, agentReady: true},
        {id: 9, name: 'unrelated', isOnline: false, agentReady: false},
      ],
      [
        {hostId: 1, hostName: 'a', isOnline: true, processRunning: true},
        {hostId: 2, hostName: 'b', isOnline: true, processRunning: true},
      ],
      7,
    );
    expect(result.status).toBe('complete');
  });

  it('two-node cluster with one agent missing stays incomplete', () => {
    const result = evaluateHostsAgents(
      [
        {id: 1, name: 'a', isOnline: true, agentReady: true},
        {id: 2, name: 'b', isOnline: false, agentReady: false},
      ],
      [
        {hostId: 1, hostName: 'a', isOnline: true, processRunning: true},
        {hostId: 2, hostName: 'b', isOnline: false, processRunning: false},
      ],
      7,
    );
    expect(result.status).toBe('incomplete');
    expect(result.missing).toContain('b');
  });

  it('falls back to k8sHostId when K8s target has empty targetNodes', () => {
    const onlineK8sHost = {
      id: 10,
      name: 'k8s-prod',
      hostType: 'kubernetes',
      isOnline: true,
      agentReady: isHostAgentReady({
        host_type: 'kubernetes',
        is_online: true,
        status: 'connected',
      }),
    };
    const templateRef = {
      id: 18,
      name: 'app-tpl',
      infraType: 'kubernetes_application_template',
      k8sHostId: 10,
    };
    expect(
      evaluateHostsAgents([onlineK8sHost], [], 18, {targetCluster: templateRef})
        .status,
    ).toBe('complete');

    const offlineK8sHost = {
      ...onlineK8sHost,
      isOnline: false,
      agentReady: false,
    };
    const offlineResult = evaluateHostsAgents([offlineK8sHost], [], 18, {
      targetCluster: templateRef,
    });
    expect(offlineResult.status).toBe('incomplete');
    expect(offlineResult.errorMessage).toBe('hosts_not_connected');
    expect(offlineResult.missing).toEqual(['k8s-prod']);
  });
});

describe('shouldBindOnboardingTargetCluster AC1 loop guard', () => {
  it('binds a new positive id once and no-ops when already bound', () => {
    expect(shouldBindOnboardingTargetCluster(null, 7)).toBe(true);
    expect(shouldBindOnboardingTargetCluster(7, 7)).toBe(false);
    expect(shouldBindOnboardingTargetCluster(7, 9)).toBe(true);
    expect(shouldBindOnboardingTargetCluster(null, 0)).toBe(false);
    expect(shouldBindOnboardingTargetCluster(null, Number.NaN)).toBe(false);
  });
});

describe('finished latch AC4 vs AC7 offline', () => {
  it('does not re-evaluate progress after finished even if Agents go offline', () => {
    const finishedState = {
      ...DEFAULT_ONBOARDING_STATE,
      path: 'existing' as const,
      finished: true,
      displayMode: 'hidden' as const,
      completedStepIds: [
        ONBOARDING_STEP_IDS.hostsAgents,
        ONBOARDING_STEP_IDS.cluster,
        ONBOARDING_STEP_IDS.firstScript,
      ],
    };
    const offlineEval = evaluateHostsAgents(
      [
        {
          id: 1,
          name: 'alpha',
          isOnline: false,
          agentReady: isHostAgentReady({
            is_online: false,
            agent_status: 'installed',
          }),
        },
      ],
      [],
      null,
    );
    expect(offlineEval.status).toBe('incomplete');
    expect(shouldEvaluateOnboardingProgress(finishedState)).toBe(false);
    expect(
      shouldEvaluateOnboardingProgress({
        ...finishedState,
        finished: false,
      }),
    ).toBe(true);
  });
});

describe('resolveOnboardingTargetCluster AC1', () => {
  it('uses user-bound target when still present', () => {
    const r = resolveOnboardingTargetCluster(
      {...DEFAULT_ONBOARDING_STATE, targetClusterId: 5},
      [
        {id: 5, name: 'a'},
        {id: 9, name: 'b'},
      ],
    );
    expect(r).toEqual({
      clusterId: 5,
      ambiguous: false,
      clearStaleBinding: false,
    });
  });

  it('marks ambiguous when multiple clusters and no binding', () => {
    const r = resolveOnboardingTargetCluster(DEFAULT_ONBOARDING_STATE, [
      {id: 1},
      {id: 2},
    ]);
    expect(r.ambiguous).toBe(true);
    expect(r.clusterId).toBeNull();
  });

  it('uses the sole cluster for evaluation without multi-pick', () => {
    const r = resolveOnboardingTargetCluster(DEFAULT_ONBOARDING_STATE, [
      {id: 42, name: 'only'},
    ]);
    expect(r.clusterId).toBe(42);
    expect(r.ambiguous).toBe(false);
  });
});

describe('evaluateCluster / firstScript', () => {
  it('does not complete bare-metal cluster on empty nodes', () => {
    expect(evaluateCluster(1, [], true).errorMessage).toBe('nodes_empty');
  });

  it('completes healthy K8s application template even with zero persistent nodes', () => {
    const templateRef = {
      id: 18,
      name: 'app-tpl',
      infraType: 'kubernetes_application_template',
      k8sHostId: 10,
    };
    const healthy = evaluateCluster(18, [], true, {targetCluster: templateRef});
    expect(healthy.status).toBe('complete');
    expect(healthy.meta?.k8sAppTemplate).toBe(true);

    const unhealthy = evaluateCluster(18, [], false, {
      targetCluster: templateRef,
    });
    expect(unhealthy.status).toBe('incomplete');
    expect(unhealthy.errorMessage).toBe('k8s_template_not_ready');
  });

  it('keeps K8s session incomplete when health is false even if listed pods are ready', () => {
    const res = evaluateCluster(
      14,
      [{hostId: 10, hostName: 'pod-0', isOnline: true, processRunning: true}],
      false,
      {
        targetCluster: {
          id: 14,
          infraType: 'kubernetes_session',
          k8sHostId: 10,
        },
      },
    );
    expect(res.status).toBe('incomplete');
    expect(res.errorMessage).toBe('nodes_not_ready');
    expect(res.missing).toBeUndefined();
  });

  it('rejects null and other-cluster jobs', () => {
    expect(
      evaluateFirstScript(3, [{id: 1, clusterId: null, status: 'success'}])
        .status,
    ).toBe('incomplete');
    expect(
      evaluateFirstScript(3, [{id: 1, clusterId: 99, status: 'running'}])
        .status,
    ).toBe('incomplete');
    expect(
      evaluateFirstScript(3, [{id: 1, clusterId: 3, status: 'running'}])
        .status,
    ).toBe('complete');
  });

  it('reports ambiguity instead of picking a cluster', () => {
    expect(
      evaluateCluster(null, [], false, {targetAmbiguous: true}).errorMessage,
    ).toBe('cluster_ambiguous');
    expect(
      evaluateFirstScript(null, [], {targetAmbiguous: true}).errorMessage,
    ).toBe('cluster_ambiguous');
  });
});

describe('evaluateAllSteps path denominator & Kubernetes flows', () => {
  it('existing path never includes resources or proxy', () => {
    const results = evaluateAllSteps({
      path: 'existing',
      state: DEFAULT_ONBOARDING_STATE,
      localPackages: [{version: '3.0.0', isLocal: true}],
      localPlugins: [{name: 'jdbc', version: '3.0.0'}],
      hosts: [{id: 1, name: 'h1', isOnline: true, agentReady: true}],
      clusters: [{id: 1}],
      targetNodes: [
        {hostId: 1, hostName: 'h1', isOnline: true, processRunning: true},
      ],
      resolvedTargetClusterId: 1,
      clusterHealthyEnough: true,
      jobs: [{id: 1, clusterId: 1, status: 'running'}],
    });
    expect(results.map((r) => r.id)).toEqual([
      ONBOARDING_STEP_IDS.hostsAgents,
      ONBOARDING_STEP_IDS.cluster,
      ONBOARDING_STEP_IDS.firstScript,
    ]);
    expect(results.every((r) => r.status === 'complete')).toBe(true);
  });

  it('new path completes resources from inventory without plan fields', () => {
    const results = evaluateAllSteps({
      path: 'new',
      state: DEFAULT_ONBOARDING_STATE,
      localPackages: [{version: '3.0.0', isLocal: true}],
      localPlugins: [{name: 'jdbc', version: '3.0.0'}],
      hosts: [{id: 1, name: 'h1', isOnline: true, agentReady: true}],
      clusters: [{id: 1}],
      targetNodes: [
        {hostId: 1, hostName: 'h1', isOnline: true, processRunning: true},
      ],
      resolvedTargetClusterId: 1,
      clusterHealthyEnough: true,
      jobs: [{id: 1, clusterId: 1, status: 'success'}],
    });
    expect(results).toHaveLength(4);
    expect(results.every((r) => r.status === 'complete')).toBe(true);
  });

  it('auto-completes resources and hosts on Helm K8s local host before any cluster exists', () => {
    const results = evaluateAllSteps({
      path: 'new',
      state: DEFAULT_ONBOARDING_STATE,
      localPackages: [],
      localPlugins: [],
      hosts: [
        {
          id: 1,
          name: 'local',
          hostType: 'kubernetes',
          isOnline: true,
          agentReady: isHostAgentReady({
            host_type: 'kubernetes',
            is_online: true,
            status: 'connected',
          }),
        },
      ],
      clusters: [],
      targetNodes: [],
      resolvedTargetClusterId: null,
      clusterHealthyEnough: false,
      jobs: [],
    });
    expect(results.map((r) => [r.id, r.status])).toEqual([
      [ONBOARDING_STEP_IDS.resources, 'complete'],
      [ONBOARDING_STEP_IDS.hostsAgents, 'complete'],
      [ONBOARDING_STEP_IDS.cluster, 'incomplete'],
      [ONBOARDING_STEP_IDS.firstScript, 'incomplete'],
    ]);
    expect(results[0]?.meta?.k8sImageReady).toBe(true);
  });

  it('completes all 4 steps for a Kubernetes Session cluster without local tarballs', () => {
    const results = evaluateAllSteps({
      path: 'new',
      state: {...DEFAULT_ONBOARDING_STATE, targetClusterId: 14},
      localPackages: [],
      localPlugins: [],
      hosts: [
        {
          id: 10,
          name: 'k8s-dev',
          hostType: 'kubernetes',
          isOnline: true,
          agentReady: true,
        },
      ],
      clusters: [
        {
          id: 14,
          name: 'e2e-sess',
          infraType: 'kubernetes_session',
          k8sHostId: 10,
        },
      ],
      targetNodes: [
        {
          hostId: 10,
          hostName: 'e2e-sess-master-0',
          isOnline: true,
          processRunning: true,
        },
      ],
      resolvedTargetClusterId: 14,
      clusterHealthyEnough: true,
      jobs: [{id: 101, clusterId: 14, status: 'success'}],
    });
    expect(results).toHaveLength(4);
    expect(results.every((r) => r.status === 'complete')).toBe(true);
    expect(results[0]?.meta?.k8sImageReady).toBe(true);
  });

  it('completes all 4 steps for a Kubernetes Application template with zero persistent nodes', () => {
    const results = evaluateAllSteps({
      path: 'new',
      state: {...DEFAULT_ONBOARDING_STATE, targetClusterId: 18},
      localPackages: [],
      localPlugins: [],
      hosts: [
        {
          id: 10,
          name: 'k8s-dev',
          hostType: 'kubernetes',
          isOnline: true,
          agentReady: true,
        },
        {
          id: 2,
          name: 'bm-offline',
          hostType: 'bare_metal',
          isOnline: false,
          agentReady: false,
        },
      ],
      clusters: [
        {id: 11, name: 'standalone', infraType: 'bare_metal'},
        {
          id: 18,
          name: 'k8s-app-tpl',
          infraType: 'kubernetes_application_template',
          k8sHostId: 10,
        },
      ],
      targetNodes: [],
      resolvedTargetClusterId: 18,
      clusterHealthyEnough: true,
      jobs: [{id: 202, clusterId: 18, status: 'running'}],
    });
    expect(results).toHaveLength(4);
    expect(results.every((r) => r.status === 'complete')).toBe(true);
    expect(results[0]?.meta?.k8sImageReady).toBe(true);
    expect(results[2]?.meta?.k8sAppTemplate).toBe(true);
  });

  it('completes existing path for an adopted Kubernetes Session cluster', () => {
    const results = evaluateAllSteps({
      path: 'existing',
      state: DEFAULT_ONBOARDING_STATE,
      localPackages: [],
      localPlugins: [],
      hosts: [
        {
          id: 10,
          name: 'k8s-prod',
          hostType: 'kubernetes',
          isOnline: true,
          agentReady: true,
        },
      ],
      clusters: [
        {
          id: 20,
          name: 'adopted-sess',
          infraType: 'kubernetes_session',
          k8sHostId: 10,
        },
      ],
      targetNodes: [
        {
          hostId: 10,
          hostName: 'adopted-master-0',
          isOnline: true,
          processRunning: true,
        },
      ],
      resolvedTargetClusterId: 20,
      clusterHealthyEnough: true,
      jobs: [{id: 303, clusterId: 20, status: 'success'}],
    });
    expect(results).toHaveLength(3);
    expect(results.every((r) => r.status === 'complete')).toBe(true);
  });
});
