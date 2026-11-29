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
  getClusterAppConfigSource,
  getClusterCapabilities,
  getClusterCapabilitiesFromCluster,
  getClusterConfigMapName,
  getClusterK8sImage,
  getClusterK8sNamespace,
  getClusterMasterHttpPort,
  supportsClusterRuntimeStorageQuery,
  supportsClusterWebUI,
} from '../cluster-capabilities';

describe('getClusterCapabilities', () => {
  it('derives capabilities for bare_metal clusters', () => {
    const caps = getClusterCapabilities('bare_metal');
    expect(caps.isBareMetal).toBe(true);
    expect(caps.isKubernetes).toBe(false);
    expect(caps.isK8sSession).toBe(false);
    expect(caps.isK8sAppTemplate).toBe(false);
    expect(caps.isK8sAppInstance).toBe(false);
    expect(caps.hasPersistentNodes).toBe(true);
    expect(caps.hasRuntimePods).toBe(false);
    expect(caps.supportsWebUI).toBe(true);
    expect(caps.supportsPreview).toBe(true);
    expect(caps.supportsScale).toBe(false);
    expect(caps.supportsUpgradeImage).toBe(false);
    expect(caps.supportsRuntimeStorage).toBe(true);
    expect(caps.supportsCompanionProxy).toBe(true);
    expect(caps.supportsAppRuns).toBe(false);
    expect(caps.supportsEventChannel).toBe(true);
    expect(caps.supportsLifecycleOps).toBe(true);
    expect(caps.supportsAgentMonitorConfig).toBe(true);
    expect(caps.canEdit).toBe(true);
  });

  it('derives capabilities for kubernetes_session clusters', () => {
    const caps = getClusterCapabilities('kubernetes_session');
    expect(caps.isBareMetal).toBe(false);
    expect(caps.isKubernetes).toBe(true);
    expect(caps.isK8sSession).toBe(true);
    expect(caps.isK8sAppTemplate).toBe(false);
    expect(caps.isK8sAppInstance).toBe(false);
    expect(caps.hasPersistentNodes).toBe(true);
    expect(caps.hasRuntimePods).toBe(true);
    expect(caps.supportsWebUI).toBe(true);
    expect(caps.supportsPreview).toBe(true);
    expect(caps.supportsScale).toBe(true);
    expect(caps.supportsUpgradeImage).toBe(true);
    expect(caps.supportsRuntimeStorage).toBe(true);
    expect(caps.supportsCompanionProxy).toBe(true);
    expect(caps.supportsAppRuns).toBe(false);
    expect(caps.supportsEventChannel).toBe(true);
    expect(caps.supportsLifecycleOps).toBe(true);
    expect(caps.supportsAgentMonitorConfig).toBe(false);
  });

  it('derives capabilities for kubernetes_application_template clusters', () => {
    const caps = getClusterCapabilities('kubernetes_application_template');
    expect(caps.isKubernetes).toBe(true);
    expect(caps.isK8sSession).toBe(false);
    expect(caps.isK8sAppTemplate).toBe(true);
    expect(caps.isK8sAppInstance).toBe(false);
    expect(caps.hasPersistentNodes).toBe(false);
    expect(caps.hasRuntimePods).toBe(false);
    expect(caps.supportsWebUI).toBe(false);
    expect(caps.supportsPreview).toBe(false);
    expect(caps.supportsScale).toBe(false);
    expect(caps.supportsUpgradeImage).toBe(false);
    expect(caps.supportsRuntimeStorage).toBe(false);
    expect(caps.supportsCompanionProxy).toBe(true);
    expect(caps.supportsAppRuns).toBe(true);
    expect(caps.supportsEventChannel).toBe(true);
    expect(caps.supportsLifecycleOps).toBe(false);
    expect(caps.canEdit).toBe(true);
    expect(caps.canEditConfigs).toBe(true);

    const extCaps = getClusterCapabilities(
      'kubernetes_application_template',
      false,
      'external_ref',
    );
    expect(extCaps.canEdit).toBe(true);
    expect(extCaps.canEditConfigs).toBe(false);

    const extFromCluster = getClusterCapabilitiesFromCluster({
      infra_type: 'kubernetes_application_template',
      config: {
        kubernetes_application: {
          config_source: {
            mode: 'external_ref',
            configmap_name: 'ext-cm',
          },
        },
      },
    });
    expect(extFromCluster.canEdit).toBe(true);
    expect(extFromCluster.canEditConfigs).toBe(false);
  });

  it('derives capabilities for kubernetes_application_instance clusters', () => {
    const caps = getClusterCapabilities('kubernetes_application_instance');
    expect(caps.isKubernetes).toBe(true);
    expect(caps.isK8sSession).toBe(false);
    expect(caps.isK8sAppTemplate).toBe(false);
    expect(caps.isK8sAppInstance).toBe(true);
    expect(caps.hasPersistentNodes).toBe(false);
    expect(caps.hasRuntimePods).toBe(true);
    expect(caps.supportsWebUI).toBe(false);
    expect(caps.supportsPreview).toBe(false);
    expect(caps.supportsScale).toBe(false);
    expect(caps.supportsUpgradeImage).toBe(false);
    expect(caps.supportsRuntimeStorage).toBe(false);
    expect(caps.supportsCompanionProxy).toBe(false);
    expect(caps.supportsAppRuns).toBe(false);
    expect(caps.supportsEventChannel).toBe(false);
    expect(caps.supportsLifecycleOps).toBe(false);
    expect(caps.canEdit).toBe(false);
  });

  it('treats auto_registered legacy clusters as non-persistent ephemeral apps', () => {
    const caps = getClusterCapabilitiesFromCluster({
      infra_type: 'kubernetes_session',
      auto_registered: true,
    });
    expect(caps.isEphemeralApp).toBe(true);
    expect(caps.hasPersistentNodes).toBe(false);
    expect(caps.supportsWebUI).toBe(false);
    expect(caps.supportsPreview).toBe(false);
  });
});

describe('cluster config extraction helpers', () => {
  it('reads app template metadata from kubernetes_application without kubernetes fallback duplication', () => {
    const tpl = {
      infra_type: 'kubernetes_application_template' as const,
      k8s_namespace: 'seatunnel-app',
      config: {
        kubernetes_application: {
          image: 'apache/seatunnel:3.1.0-app',
          namespace: 'fallback-ns',
          master_http_port: 8080,
          config_source: {
            mode: 'image_default',
            configmap_name: '',
            files: [],
          },
        },
      },
    };
    expect(getClusterK8sImage(tpl)).toBe('apache/seatunnel:3.1.0-app');
    expect(getClusterK8sNamespace(tpl)).toBe('seatunnel-app');
    expect(getClusterMasterHttpPort(tpl)).toBe(8080);
    expect(getClusterAppConfigSource(tpl).mode).toBe('image_default');
    expect(supportsClusterWebUI(tpl, true)).toBe(false);
    expect(supportsClusterRuntimeStorageQuery(tpl)).toBe(false);
  });

  it('allows WebUI only on bare_metal or kubernetes_session with configured port', () => {
    expect(
      supportsClusterWebUI(
        {
          infra_type: 'kubernetes_session',
          config: {kubernetes: {master_http_port: 8080}},
        },
        false,
      ),
    ).toBe(true);
    expect(
      supportsClusterWebUI(
        {
          infra_type: 'kubernetes_session',
          config: {kubernetes: {master_http_port: 0}},
        },
        true,
      ),
    ).toBe(false);
    expect(supportsClusterWebUI({infra_type: 'bare_metal'}, true)).toBe(true);
    expect(supportsClusterWebUI({infra_type: 'bare_metal'}, false)).toBe(false);
  });

  it('allows runtime-storage queries on stx_managed app templates with configmap_name', () => {
    const managedTpl = {
      infra_type: 'kubernetes_application_template' as const,
      config: {
        kubernetes_application: {
          config_source: {
            mode: 'stx_managed',
            configmap_name: 'stx-app-cm',
            files: ['seatunnel.yaml'],
          },
        },
      },
    };
    expect(getClusterConfigMapName(managedTpl)).toBe('stx-app-cm');
    expect(supportsClusterRuntimeStorageQuery(managedTpl)).toBe(true);
  });

  it('derives <application_id>-runtime ConfigMap name for kubernetes_application_instance', () => {
    expect(
      getClusterConfigMapName({
        infra_type: 'kubernetes_application_instance',
        config: {
          kubernetes_application_instance: {
            application_id: 'st-app-1042',
            namespace: 'seatunnel-app',
          },
        },
      }),
    ).toBe('st-app-1042-runtime');
    expect(
      getClusterConfigMapName({
        infra_type: 'kubernetes_application_instance',
        config: {
          kubernetes_application_instance: {
            namespace: 'seatunnel-app',
          },
        },
      }),
    ).toBe('');
  });
});
