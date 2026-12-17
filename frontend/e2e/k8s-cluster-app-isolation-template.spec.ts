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

import {expect, test, type Page} from './fixtures/offline-guard';
import {
  addInitScriptClearLocalStorageKeepOnboardingSkipped,
  dismissOnboardingPathChooserIfPresent,
} from './helpers/auth';

const NOW = '2026-12-01T08:00:00Z';

function ok<T>(data: T) {
  return {error_msg: '', data};
}

function makeK8sHost() {
  return {
    id: 7,
    name: 'local',
    host_type: 'kubernetes',
    description: 'In-cluster Kubernetes host',
    status: 'connected',
    agent_status: 'not_installed',
    k8s_api_url: 'https://kubernetes.default.svc',
    k8s_namespace: 'seatunnel',
    k8s_auth_mode: 'kubeconfig',
    k8s_access_mode: 'in_cluster',
    k8s_permission_mode: 'full',
    has_k8s_kubeconfig: true,
    has_k8s_token: false,
    k8s_insecure_skip_tls: false,
    cpu_usage: 0,
    memory_usage: 0,
    disk_usage: 0,
    last_check: null,
    is_online: true,
    created_at: NOW,
    updated_at: NOW,
  };
}

function makeClusterRecord(overrides: Record<string, unknown>) {
  return {
    id: 1,
    name: 'cluster-default',
    cluster_code: 'cluster-default',
    description: '',
    deployment_mode: 'separated',
    status: 'running',
    health_status: 'healthy',
    version: '3.1.0',
    install_dir: '',
    k8s_host_id: 7,
    k8s_namespace: 'seatunnel',
    auto_registered: false,
    node_count: 2,
    online_nodes: 2,
    config: {},
    created_at: NOW,
    updated_at: NOW,
    ...overrides,
  };
}

interface IsolationMockState {
  persistentClusters: Array<Record<string, unknown>>;
  appTemplates: Array<Record<string, unknown>>;
  appInstances: Array<Record<string, unknown>>;
  appRuns: Array<Record<string, unknown>>;
  templateConfigs: Array<Record<string, unknown>>;
  createTemplatePayloads: Array<Record<string, unknown>>;
  updateTemplatePayloads: Array<Record<string, unknown>>;
  discoveredClusters: Array<Record<string, unknown>>;
  localClusterAvailable: boolean;
}

function createMockState(): IsolationMockState {
  const sessionCluster = makeClusterRecord({
    id: 101,
    name: 'k8s-session-persistent',
    cluster_code: 'k8s-session-persistent',
    infra_type: 'kubernetes_session',
    k8s_namespace: 'seatunnel',
    config: {
      kubernetes: {
        namespace: 'seatunnel',
        image: 'apache/seatunnel:3.1.0',
      },
    },
  });

  const appTemplate = makeClusterRecord({
    id: 102,
    name: 'k8s-app-template-main',
    cluster_code: 'k8s-app-template-main',
    infra_type: 'kubernetes_application_template',
    status: 'stopped',
    node_count: 0,
    online_nodes: 0,
    config: {
      kubernetes_application: {
        namespace: 'seatunnel',
        image: 'apache/seatunnel:3.1.0',
        service_account: 'seatunnel-application',
        config_source: {mode: 'image_default'},
      },
    },
  });

  const ephemeralInstance = makeClusterRecord({
    id: 201,
    name: 'ephemeral-app-instance-hidden',
    cluster_code: 'ephemeral-app-instance-hidden',
    infra_type: 'kubernetes_application_instance',
    auto_registered: true,
    parent_cluster_id: 102,
    source_job_instance_id: 888,
    node_count: 0,
    online_nodes: 0,
    config: {
      kubernetes_application: {
        namespace: 'seatunnel',
        image: 'apache/seatunnel:3.1.0',
      },
      kubernetes_application_instance: {
        application_id: 'app-run-isolated-1',
      },
    },
  });

  return {
    persistentClusters: [sessionCluster],
    appTemplates: [appTemplate],
    appInstances: [ephemeralInstance],
    appRuns: [
      {
        cluster_id: 201,
        application_id: 'app-run-isolated-1',
        namespace: 'seatunnel',
        parent_cluster_id: 102,
        source_job_instance_id: 888,
        status: 'running',
        k8s_state: 'RUNNING',
        master_pod_name: 'app-run-isolated-1-master-0',
        running_workers: 1,
        total_workers: 1,
        created_at: NOW,
      },
    ],
    templateConfigs: [],
    createTemplatePayloads: [],
    updateTemplatePayloads: [],
    discoveredClusters: [
      {
        base_name: 'st-adopted-existing',
        namespace: 'seatunnel',
        deployment_mode: 'separated',
        version: '3.1.0',
        already_adopted: true,
        adopted_cluster_id: 41,
        adopted_cluster_name: 'prod-k8s-adopted',
        master: {
          kind: 'StatefulSet',
          name: 'st-adopted-existing-master',
          replicas: 1,
          ready_replicas: 1,
        },
        worker: {
          kind: 'StatefulSet',
          name: 'st-adopted-existing-worker',
          replicas: 2,
          ready_replicas: 2,
        },
      },
      {
        base_name: 'st-unadopted-candidate',
        namespace: 'seatunnel',
        deployment_mode: 'separated',
        version: '3.1.0',
        already_adopted: false,
        master_service_name: 'st-unadopted-master',
        services: ['st-unadopted-master', 'st-unadopted'],
        master: {
          kind: 'StatefulSet',
          name: 'st-unadopted-candidate-master',
          replicas: 1,
          ready_replicas: 1,
        },
        worker: {
          kind: 'StatefulSet',
          name: 'st-unadopted-candidate-worker',
          replicas: 1,
          ready_replicas: 1,
        },
      },
    ],
    localClusterAvailable: true,
  };
}

async function installIsolationRoutes(
  page: Page,
  state: IsolationMockState,
): Promise<void> {
  const k8sHost = makeK8sHost();

  await page.route('**/api/v1/**', async (route) => {
    const req = route.request();
    const url = new URL(req.url());
    const pathname = url.pathname;
    const method = req.method();

    if (pathname === '/api/v1/hosts/k8s/local' && method === 'GET') {
      await route.fulfill({
        json: ok(
          state.localClusterAvailable
            ? {
                available: true,
                namespace: 'stx-system',
                service_account: 'stx',
                api_url: 'https://kubernetes.default.svc',
                target_namespaces: ['seatunnel'],
                host_id: 7,
                host_name: 'local',
                dismissed: false,
              }
            : {available: false},
        ),
      });
      return;
    }

    if (pathname === '/api/v1/hosts' && method === 'GET') {
      await route.fulfill({json: ok({hosts: [k8sHost], total: 1})});
      return;
    }

    if (pathname === '/api/v1/hosts/7/k8s/namespaces' && method === 'GET') {
      await route.fulfill({json: ok(['seatunnel', 'analytics'])});
      return;
    }

    if (
      /^\/api\/v1\/hosts\/7\/k8s\/namespaces\/[^/]+\/objects$/.test(pathname) &&
      method === 'GET'
    ) {
      const kind = url.searchParams.get('kind');
      if (kind === 'serviceaccounts') {
        await route.fulfill({
          json: ok(['default', 'seatunnel-application']),
        });
        return;
      }
      if (kind === 'configmaps') {
        await route.fulfill({
          json: ok(['kube-root-ca.crt', 'team-custom-cm']),
        });
        return;
      }
      await route.fulfill({json: ok([])});
      return;
    }

    if (pathname === '/api/v1/hosts/7/k8s/discover' && method === 'GET') {
      await route.fulfill({json: ok(state.discoveredClusters)});
      return;
    }

    if (pathname === '/api/v1/packages' && method === 'GET') {
      await route.fulfill({
        json: ok({versions: ['3.1.0'], local_packages: []}),
      });
      return;
    }

    if (pathname === '/api/v1/packages/registries' && method === 'GET') {
      await route.fulfill({
        json: ok({
          items: [
            {
              id: 1,
              host: 'docker.io',
              default_repo: 'apache/seatunnel',
              is_system: true,
              has_auth: false,
            },
          ],
        }),
      });
      return;
    }

    if (pathname === '/api/v1/packages/registries/1/tags' && method === 'GET') {
      await route.fulfill({json: ok({items: ['3.1.0']})});
      return;
    }

    if (pathname === '/api/v1/plugins/local' && method === 'GET') {
      await route.fulfill({json: ok([])});
      return;
    }

    if (pathname === '/api/v1/version' && method === 'GET') {
      await route.fulfill({
        json: ok({
          version: '1.6.0',
          git_commit: 'ci',
          build_time: NOW,
          min_cli_version: '1.0.0',
        }),
      });
      return;
    }

    if (pathname === '/api/v1/clusters' && method === 'GET') {
      const scope = url.searchParams.get('scope');
      let list: Array<Record<string, unknown>>;
      if (scope === 'persistent') {
        list = state.persistentClusters;
      } else if (scope === 'app_instances') {
        list = state.appInstances;
      } else if (scope === 'app_templates') {
        list = state.appTemplates;
      } else {
        list = [
          ...state.persistentClusters,
          ...state.appTemplates,
          ...state.appInstances,
        ];
      }
      await route.fulfill({
        json: ok({clusters: list, total: list.length, warnings: []}),
      });
      return;
    }

    if (
      pathname === '/api/v1/clusters/kubernetes/application-templates' &&
      method === 'POST'
    ) {
      const body = req.postDataJSON() as Record<string, unknown>;
      state.createTemplatePayloads.push(body);
      const createdId = 301;
      const created = makeClusterRecord({
        id: createdId,
        name: String(body.name || 'app-tpl-isolation'),
        cluster_code: String(
          body.cluster_code || body.name || 'app-tpl-isolation',
        ),
        infra_type: 'kubernetes_application_template',
        status: 'stopped',
        node_count: 0,
        online_nodes: 0,
        config: {kubernetes_application: body},
      });
      state.appTemplates = [created, ...state.appTemplates];
      await route.fulfill({json: ok({cluster: created, warnings: []})});
      return;
    }

    const updateTplMatch = pathname.match(
      /^\/api\/v1\/clusters\/(\d+)\/k8s\/application-template$/,
    );
    if (updateTplMatch && method === 'PUT') {
      const id = Number(updateTplMatch[1]);
      const body = req.postDataJSON() as Record<string, unknown>;
      state.updateTemplatePayloads.push(body);
      const existing = state.appTemplates.find((c) => c.id === id);
      const updated = {
        ...(existing || {}),
        id,
        name: String(body.name || existing?.name || 'app-tpl-isolation'),
        config: {kubernetes_application: body},
      };
      state.appTemplates = state.appTemplates.map((c) =>
        c.id === id ? updated : c,
      );
      await route.fulfill({json: ok({cluster: updated, warnings: []})});
      return;
    }

    const clusterDetailMatch = pathname.match(/^\/api\/v1\/clusters\/(\d+)$/);
    if (clusterDetailMatch && method === 'GET') {
      const id = Number(clusterDetailMatch[1]);
      const found = [
        ...state.persistentClusters,
        ...state.appTemplates,
        ...state.appInstances,
      ].find((c) => c.id === id);
      if (found) {
        await route.fulfill({json: ok(found)});
        return;
      }
    }

    const proxyStatusMatch = pathname.match(
      /^\/api\/v1\/clusters\/(\d+)\/stx-java-proxy\/status$/,
    );
    if (proxyStatusMatch && method === 'GET') {
      await route.fulfill({
        json: ok({
          cluster_id: Number(proxyStatusMatch[1]),
          managed: true,
          running: true,
          healthy: true,
          endpoint: 'http://stx-proxy:18080',
        }),
      });
      return;
    }

    const configsMatch = pathname.match(
      /^\/api\/v1\/clusters\/(\d+)\/configs$/,
    );
    if (configsMatch && method === 'GET') {
      await route.fulfill({json: ok(state.templateConfigs)});
      return;
    }

    const defaultsMatch = pathname.match(
      /^\/api\/v1\/clusters\/(\d+)\/k8s\/config-defaults$/,
    );
    if (defaultsMatch && method === 'GET') {
      await route.fulfill({
        json: ok({
          files: {
            'seatunnel.yaml':
              'seatunnel:\n  engine:\n    checkpoint:\n      interval: 10000\n',
          },
        }),
      });
      return;
    }

    const nodesMatch = pathname.match(/^\/api\/v1\/clusters\/(\d+)\/nodes$/);
    if (nodesMatch && method === 'GET') {
      await route.fulfill({json: ok([])});
      return;
    }

    const cmUpdateMatch = pathname.match(
      /^\/api\/v1\/clusters\/(\d+)\/k8s\/configmap\/([^/]+)$/,
    );
    if (cmUpdateMatch && method === 'PUT') {
      const id = Number(cmUpdateMatch[1]);
      const fileName = decodeURIComponent(cmUpdateMatch[2]);
      const body = req.postDataJSON() as {content?: string};
      state.templateConfigs = [
        {
          id: 901,
          cluster_id: id,
          config_type: fileName,
          file_path: fileName,
          content: body.content || '',
          is_template: true,
          match_template: true,
          version: 1,
          updated_at: NOW,
        },
      ];
      state.appTemplates = state.appTemplates.map((tpl) => {
        if (tpl.id !== id) {
          return tpl;
        }
        const cfg = (tpl.config || {}) as Record<string, unknown>;
        const appCfg = (cfg.kubernetes_application || {}) as Record<
          string,
          unknown
        >;
        return {
          ...tpl,
          config: {
            ...cfg,
            kubernetes_application: {
              ...appCfg,
              config_source: {
                mode: 'stx_managed',
                configmap_name: 'stx-app-cfg-app-tpl-isolation',
                files: [fileName],
              },
            },
          },
        };
      });
      await route.fulfill({json: ok(null)});
      return;
    }

    const appsMatch = pathname.match(
      /^\/api\/v1\/clusters\/(\d+)\/k8s\/applications$/,
    );
    if (appsMatch && method === 'GET') {
      await route.fulfill({json: ok(state.appRuns)});
      return;
    }

    const eventChannelMatch = pathname.match(
      /^\/api\/v1\/sync\/event-channels\/(\d+)$/,
    );
    if (eventChannelMatch && method === 'GET') {
      await route.fulfill({
        json: ok({
          cluster_id: Number(eventChannelMatch[1]),
          is_kubernetes: true,
          enabled: true,
          stx_callback_url: 'http://stx-api:17800',
        }),
      });
      return;
    }

    if (pathname === '/api/v1/sync/tree' && method === 'GET') {
      await route.fulfill({json: ok({items: []})});
      return;
    }

    if (pathname === '/api/v1/sync/global-variables' && method === 'GET') {
      await route.fulfill({json: ok({items: [], total: 0})});
      return;
    }

    if (pathname === '/api/v1/sync/plugins/list' && method === 'POST') {
      await route.fulfill({json: ok({plugins: []})});
      return;
    }

    if (pathname === '/api/v1/sync/plugins/enum-catalog' && method === 'POST') {
      await route.fulfill({json: ok({plugins: [], env_options: []})});
      return;
    }

    if (
      pathname === '/api/v1/monitoring/notifiable-users' &&
      method === 'GET'
    ) {
      await route.fulfill({
        json: ok({users: [], default_receiver_user_ids: []}),
      });
      return;
    }

    await route.continue();
  });
}

test.describe('k8s cluster discovery & application isolation boundaries', () => {
  test.beforeEach(async ({page}) => {
    await addInitScriptClearLocalStorageKeepOnboardingSkipped(page);
  });

  test('shows local-cluster discovery banner and marks already_adopted workloads disabled in adopt dialog', async ({
    page,
  }) => {
    const state = createMockState();
    await installIsolationRoutes(page, state);

    await page.goto('/clusters');
    await dismissOnboardingPathChooserIfPresent(page);

    const banner = page.getByTestId('local-cluster-adopt-banner');
    await expect(banner).toBeVisible();
    await expect(banner).toContainText(/local/);
    await expect(banner).toContainText(/1/);

    await page.getByTestId('local-cluster-adopt-action').click();
    await expect(page.getByTestId('k8s-adopt-section')).toBeVisible();

    const adoptedCard = page.getByTestId('k8s-discovered-card-0');
    await expect(adoptedCard).toBeVisible();
    await expect(adoptedCard).toBeDisabled();
    await expect(adoptedCard).toHaveAttribute('aria-disabled', 'true');
    await expect(page.getByTestId('k8s-discovered-adopted-0')).toContainText(
      /已纳管（prod-k8s-adopted）|Adopted \(prod-k8s-adopted\)/,
    );
    await expect(page.locator('#k8s-adopt-name')).toHaveValue('');

    const candidateCard = page.getByTestId('k8s-discovered-card-1');
    await expect(candidateCard).toBeEnabled();
    await candidateCard.click();
    await expect(page.locator('#k8s-adopt-name')).toHaveValue(
      'st-unadopted-candidate',
    );
  });

  test('covers app template config_source transitions across image_default, stx_managed, and external_ref', async ({
    page,
  }) => {
    const state = createMockState();
    await installIsolationRoutes(page, state);

    await page.goto('/clusters');
    await dismissOnboardingPathChooserIfPresent(page);

    await page.getByTestId('cluster-create-menu-btn').click();
    await page
      .getByRole('menuitem', {
        name: /新建 Kubernetes Application 模板|New Kubernetes Application template/i,
      })
      .click();

    await expect(page.getByTestId('k8s-app-template-dialog')).toBeVisible();
    await page.getByTestId('k8s-app-name-input').fill('app-tpl-isolation');
    await expect(page.getByTestId('k8s-version-input')).toHaveValue('3.1.0');

    const nextStepBtn = page.getByTestId('k8s-app-next-step-btn');
    await expect(nextStepBtn).toBeEnabled();
    await nextStepBtn.click();

    await expect(page.getByTestId('k8s-app-step-2')).toBeVisible();
    await page.getByTestId('k8s-app-advanced-toggle').click();

    const extCmInput = page.getByTestId('k8s-app-external-cm-input');
    await expect(extCmInput).toHaveAttribute('role', 'combobox');
    await expect(extCmInput).toHaveValue('');
    await extCmInput.focus();
    await expect(
      page
        .getByTestId('k8s-app-external-cm-input-listbox')
        .getByRole('option', {name: 'team-custom-cm'}),
    ).toBeVisible();
    await page.getByTestId('k8s-app-external-cm-input-toggle').click();
    await expect(
      page.getByTestId('k8s-app-external-cm-input-listbox'),
    ).toHaveCount(0);

    await page.getByTestId('k8s-app-submit-btn').click();
    await expect(page.getByTestId('k8s-app-template-dialog')).toHaveCount(0);

    expect(state.createTemplatePayloads).toHaveLength(1);
    expect(state.createTemplatePayloads[0].config_source).toEqual({
      mode: 'image_default',
    });

    const createdRow = page.getByTestId('cluster-row-301');
    await expect(createdRow).toBeVisible();
    await createdRow.getByRole('button', {name: 'app-tpl-isolation'}).click();

    const drawer = page.getByTestId('k8s-app-template-drawer');
    await expect(drawer).toBeVisible();
    await expect(
      drawer.getByTestId('template-drawer-panel-overview'),
    ).toContainText(/镜像内置默认配置|Image built-in defaults/);

    await drawer.getByRole('button', {name: /^(默认配置|Configs)$/i}).click();
    await expect(
      drawer.getByTestId('template-drawer-panel-configs'),
    ).toBeVisible();
    await drawer.getByTestId('cluster-configs-template-edit').click();
    await page
      .getByTestId('cluster-configs-edit-content')
      .fill('seatunnel:\n  engine:\n    checkpoint:\n      interval: 30000\n');
    await page.getByTestId('cluster-configs-save-primary').click();
    await expect(page.getByTestId('cluster-configs-edit-content')).toHaveCount(0);

    await drawer.getByRole('button', {name: /^(概要|Overview)$/i}).click();
    await expect(
      drawer.getByTestId('template-drawer-panel-overview'),
    ).toContainText(/平台托管 ConfigMap|Managed ConfigMap/);
    await expect(
      drawer.getByTestId('template-drawer-panel-overview'),
    ).toContainText('stx-app-cfg-app-tpl-isolation');

    await drawer.getByTestId('template-drawer-edit-btn').click();
    await expect(page.getByTestId('k8s-app-template-dialog')).toBeVisible();
    await page.getByTestId('k8s-app-submit-btn').click();
    await expect(page.getByTestId('k8s-app-template-dialog')).toHaveCount(0);
    await expect(drawer).toBeVisible();

    expect(state.updateTemplatePayloads).toHaveLength(1);
    expect(state.updateTemplatePayloads[0].config_source).toEqual({
      mode: 'stx_managed',
    });

    await drawer.getByTestId('template-drawer-edit-btn').click();
    await expect(page.getByTestId('k8s-app-template-dialog')).toBeVisible();
    await page.getByTestId('k8s-app-step-tab-2').click();
    await page.getByTestId('k8s-app-advanced-toggle').click();
    const editExtCmInput = page.getByTestId('k8s-app-external-cm-input');
    await expect(editExtCmInput).toHaveAttribute('role', 'combobox');
    await editExtCmInput.focus();
    await page
      .getByTestId('k8s-app-external-cm-input-listbox')
      .getByRole('option', {name: 'team-custom-cm'})
      .click();
    await page.getByTestId('k8s-app-submit-btn').click();
    await expect(page.getByTestId('k8s-app-template-dialog')).toHaveCount(0);
    await expect(drawer).toBeVisible();

    expect(state.updateTemplatePayloads).toHaveLength(2);
    expect(state.updateTemplatePayloads[1].config_source).toEqual({
      mode: 'external_ref',
      configmap_name: 'team-custom-cm',
    });

    await expect(
      drawer.getByTestId('template-drawer-panel-overview'),
    ).toContainText(/外部 ConfigMap 引用|External ConfigMap ref/);
    await expect(
      drawer.getByTestId('template-drawer-panel-overview'),
    ).toContainText('team-custom-cm');

    await drawer.getByRole('button', {name: /^(默认配置|Configs)$/i}).click();
    await expect(
      drawer.getByTestId('cluster-configs-external-readonly-hint'),
    ).toBeVisible();
    await expect(
      drawer.getByTestId('cluster-configs-template-edit'),
    ).toHaveCount(0);
  });

  test('hides auto_registered ephemeral instances in /clusters persistent view and /workbench selector while showing them in app_instances', async ({
    page,
  }) => {
    const state = createMockState();
    await installIsolationRoutes(page, state);

    await page.goto('/clusters');
    await dismissOnboardingPathChooserIfPresent(page);

    await expect(page.getByTestId('cluster-row-101')).toBeVisible();
    await expect(page.getByTestId('cluster-row-201')).toHaveCount(0);
    await expect(page.getByText('ephemeral-app-instance-hidden')).toHaveCount(
      0,
    );

    await page
      .getByRole('button', {name: /^(临时 App 集群|Ephemeral App)$/i})
      .click();
    await expect(page).toHaveURL(/scope=app_instances/);
    await expect(page.getByTestId('cluster-row-201')).toBeVisible();
    await expect(page.getByTestId('cluster-row-201')).toContainText(
      'ephemeral-app-instance-hidden',
    );
    await expect(page.getByTestId('cluster-instance-job-201')).toContainText(
      '#888',
    );

    await page
      .getByRole('button', {name: /^(App 模板|App templates)$/i})
      .click();
    await expect(page.getByTestId('cluster-row-102')).toBeVisible();
    await page
      .getByTestId('cluster-row-102')
      .getByRole('button', {name: 'k8s-app-template-main'})
      .click();
    await expect(page.getByTestId('k8s-app-template-drawer')).toBeVisible();
    await page
      .getByTestId('k8s-app-template-drawer')
      .getByRole('button', {name: /^(运行实例|Instances)$/i})
      .click();
    await expect(page.getByTestId('k8s-app-runs-panel')).toContainText(
      'app-run-isolated-1',
    );

    await page.goto('/workbench');
    await dismissOnboardingPathChooserIfPresent(page);

    const toggleSidebarBtn = page.getByTestId('studio-toggle-right-sidebar');
    await expect(toggleSidebarBtn).toBeVisible();
    if ((await toggleSidebarBtn.getAttribute('aria-pressed')) !== 'true') {
      await toggleSidebarBtn.click();
    }

    const modeSelect = page.getByTestId('sync-execution-mode-select');
    await expect(modeSelect).toBeVisible();

    await modeSelect.click();
    await page.getByRole('option', {name: /K8s Application/i}).click();
    await page.getByTestId('sync-target-cluster-combobox').click();
    await expect(
      page.getByRole('option', {name: /k8s-app-template-main/}),
    ).toBeVisible();
    await expect(
      page.getByRole('option', {name: /ephemeral-app-instance-hidden/}),
    ).toHaveCount(0);
    await page.keyboard.press('Escape');

    await modeSelect.click();
    await page.getByRole('option', {name: /K8s Session/i}).click();
    await page.getByTestId('sync-target-cluster-combobox').click();
    await expect(
      page.getByRole('option', {name: /k8s-session-persistent/}),
    ).toBeVisible();
    await expect(
      page.getByRole('option', {name: /ephemeral-app-instance-hidden/}),
    ).toHaveCount(0);
    await expect(page.getByText('ephemeral-app-instance-hidden')).toHaveCount(
      0,
    );
  });
});
