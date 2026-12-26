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

import {fireEvent, render, screen, waitFor} from '@testing-library/react';
import {NextIntlClientProvider} from 'next-intl';
import {beforeEach, describe, expect, it, vi} from 'vitest';
import zhMessages from '@/lib/i18n/locales/zh.json';
import {ConfigType, ConfigTypeNames, type ConfigInfo} from '@/lib/services/config/types';
import {ClusterConfigs} from '../ClusterConfigs';

const getClusterConfigs = vi.hoisted(() => vi.fn());
const updateConfig = vi.hoisted(() => vi.fn());
const syncTemplateToAllNodes = vi.hoisted(() => vi.fn());
const syncFromTemplate = vi.hoisted(() => vi.fn());
const promoteConfig = vi.hoisted(() => vi.fn());
const getConfigVersions = vi.hoisted(() => vi.fn());
const rollbackConfig = vi.hoisted(() => vi.fn());
const getNodesSafe = vi.hoisted(() => vi.fn());
const getK8sConfigDefaults = vi.hoisted(() => vi.fn());
const updateK8sConfigMapFile = vi.hoisted(() => vi.fn());
const resetK8sAppConfigMapFile = vi.hoisted(() => vi.fn());

vi.mock('@/lib/services/config', async () => {
  const actual = await vi.importActual<typeof import('@/lib/services/config')>(
    '@/lib/services/config',
  );
  return {
    ...actual,
    ConfigService: {
      ...actual.ConfigService,
      getClusterConfigs,
      updateConfig,
      syncTemplateToAllNodes,
      syncFromTemplate,
      promoteConfig,
      getConfigVersions,
      rollbackConfig,
    },
  };
});

vi.mock('@/lib/services', () => ({
  default: {
    cluster: {
      getNodesSafe,
      switchJobLogModeSafe: vi.fn(),
      getK8sConfigDefaults,
      updateK8sConfigMapFile,
      resetK8sAppConfigMapFile,
    },
  },
}));

vi.mock('@/lib/toast', () => ({
  toast: {
    success: vi.fn(),
    error: vi.fn(),
    warning: vi.fn(),
    info: vi.fn(),
  },
}));

const log4j2Template: ConfigInfo = {
  id: 0,
  cluster_id: 14,
  host_id: null,
  config_type: ConfigType.LOG4J2,
  file_path: 'log4j2.properties',
  content: 'rootLogger.appenderRef.file.ref = routingAppender',
  version: 1,
  is_template: true,
  match_template: true,
  updated_at: '2026-11-28T00:00:00Z',
  updated_by: 1,
};

const STANDARD_APP_DEFAULTS: Record<string, string> = {
  'seatunnel.yaml': 'seatunnel:\n  engine:\n    checkpoint:\n      interval: 10000',
  'log4j2_client.properties': 'rootLogger.level = info',
  'log4j2.properties': 'rootLogger.level = info',
  jvm_options: '-Xms2g\n-Xmx2g',
  jvm_master_options: '-Xms2g\n-Xmx2g',
  jvm_worker_options: '-Xms4g\n-Xmx4g',
  'hazelcast-master.yaml': 'hazelcast:\n  network:\n    port:\n      port: 5801',
  'hazelcast-worker.yaml': 'hazelcast:\n  network:\n    port:\n      port: 5802',
  'hazelcast.yaml': 'hazelcast:\n  cluster-name: seatunnel',
};

function makeTemplateConfig(fileName: string, content: string): ConfigInfo {
  return {
    id: 0,
    cluster_id: 31,
    host_id: null,
    config_type: fileName as ConfigType,
    file_path: fileName,
    content,
    version: 1,
    is_template: true,
    match_template: true,
    updated_at: '2026-11-28T00:00:00Z',
    updated_by: 1,
  };
}

describe('ClusterConfigs', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    getClusterConfigs.mockResolvedValue([log4j2Template]);
    getNodesSafe.mockResolvedValue({success: true, data: []});
    getK8sConfigDefaults.mockResolvedValue({});
    updateK8sConfigMapFile.mockResolvedValue(undefined);
    resetK8sAppConfigMapFile.mockResolvedValue({
      cluster_id: 31,
      file_name: 'seatunnel.yaml',
      mode: 'image_default',
      configmap_name: '',
      files: [],
    });
  });

  it('focuses the file and host for a unique worker without opening an editor', async () => {
    const file = ConfigType.HAZELCAST_WORKER;
    const host = '192.0.2.23';
    const node = {id: 8, host_id: 102, host_ip: host, role: 'worker'};
    const template = makeTemplateConfig(file, 'hazelcast: {}');
    getNodesSafe.mockResolvedValue({success: true, data: [node, {...node, id: 7, role: 'master'}]});
    getClusterConfigs.mockResolvedValue([
      template,
      {...template, id: 4, host_id: 101, is_template: false},
      {...template, id: 5, host_id: 102, host_ip: host, is_template: false},
    ]);
    const clear = vi.fn();
    render(
      <NextIntlClientProvider locale='zh' messages={zhMessages}>
        <ClusterConfigs clusterId={31} deploymentMode='separated' readOnly
          focus={{file, role: 'worker', host}} onClearFocus={clear} />
      </NextIntlClientProvider>,
    );
    const row = (await screen.findByText(host)).closest('tr');
    expect(row).toHaveFocus();
    expect(row).toHaveTextContent('worker');
    expect(row).toHaveTextContent(file);
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(screen.getByTestId(`cluster-configs-file-${file}`)).toHaveAttribute('aria-current', 'page');
    fireEvent.click(screen.getByTestId('cluster-configs-file-seatunnel.yaml'));
    expect(clear).toHaveBeenCalledOnce();
  });

  it('avoids guessing the host when an alert is ambiguous and honors an explicit node ID', async () => {
    const file = ConfigType.SEATUNNEL;
    const host = '192.0.2.24';
    const node = {id: 8, host_id: 102, host_ip: host, role: 'worker'};
    const template = makeTemplateConfig(file, 'seatunnel: {}');
    getNodesSafe.mockResolvedValue({success: true, data: [node, {...node, id: 9, host_id: 103}]});
    getClusterConfigs.mockResolvedValue([template, {...template, id: 5, host_id: 102, host_ip: host, is_template: false}]);
    const page = (nodeId?: number) => (
      <NextIntlClientProvider locale='zh' messages={zhMessages}>
        <ClusterConfigs clusterId={31} deploymentMode='separated' readOnly
          focus={{file, host, nodeId, role: 'worker'}} />
      </NextIntlClientProvider>
    );
    const {rerender} = render(page());
    expect(await screen.findByText(zhMessages.configCheck.nodeUnavailable)).toBeVisible();
    expect(screen.getByText(host).closest('tr')).not.toHaveFocus();
    rerender(page(8));
    expect(screen.getByText(host).closest('tr')).toHaveFocus();
    rerender(page(999));
    expect(screen.getByText(zhMessages.configCheck.nodeUnavailable)).toBeVisible();
  });

  it('reports a missing mounted file without opening a write action', async () => {
    render(
      <NextIntlClientProvider locale='zh' messages={zhMessages}>
        <ClusterConfigs clusterId={31} deploymentMode='separated' isKubernetes readOnly
          focus={{file: ConfigType.HAZELCAST_WORKER, pod: 'session-1', role: 'worker'}} />
      </NextIntlClientProvider>,
    );
    const notice = await screen.findByText(zhMessages.configCheck.fileUnavailable);
    expect(notice).toHaveTextContent('session-1');
    expect(updateK8sConfigMapFile).not.toHaveBeenCalled();
  });

  it('hides the bare-metal log4j2 job log mode switcher on Kubernetes clusters', async () => {
    render(
      <NextIntlClientProvider locale='zh' messages={zhMessages}>
        <ClusterConfigs
          clusterId={14}
          deploymentMode='separated'
          isKubernetes={true}
          k8sConfigMapName='e2esess-config'
        />
      </NextIntlClientProvider>,
    );

    const preview = await screen.findByTestId('cluster-configs-template-content');
    expect(preview.textContent).toContain('routingAppender');
    expect(screen.queryByTestId('cluster-configs-log-mode-select')).toBeNull();
    expect(screen.queryByTestId('cluster-configs-log-mode-badge')).toBeNull();
  });

  it('keeps the log4j2 job log mode switcher on bare-metal clusters', async () => {
    render(
      <NextIntlClientProvider locale='zh' messages={zhMessages}>
        <ClusterConfigs
          clusterId={2}
          deploymentMode='hybrid'
          isKubernetes={false}
        />
      </NextIntlClientProvider>,
    );

    await waitFor(() => {
      expect(getClusterConfigs).toHaveBeenCalledWith(2);
    });

    fireEvent.click(
      screen.getByRole('button', {
        name: ConfigTypeNames[ConfigType.LOG4J2],
      }),
    );

    expect(
      await screen.findByTestId('cluster-configs-log-mode-select'),
    ).toBeInTheDocument();
  });

  it('hides edit, init, sync, and rollback controls when readOnly is true', async () => {
    const mismatchedNodeConfig: ConfigInfo = {
      ...log4j2Template,
      id: 9,
      host_id: 101,
      host_name: 'node-01',
      host_ip: '10.0.0.11',
      is_template: false,
      match_template: false,
    };
    getClusterConfigs.mockResolvedValue([log4j2Template, mismatchedNodeConfig]);
    getNodesSafe.mockResolvedValue({
      success: true,
      data: [{id: 1, host_id: 101, host_name: 'node-01', host_ip: '10.0.0.11'}],
    });

    render(
      <NextIntlClientProvider locale='zh' messages={zhMessages}>
        <ClusterConfigs
          clusterId={2}
          deploymentMode='hybrid'
          isKubernetes={false}
          readOnly={true}
        />
      </NextIntlClientProvider>,
    );

    await waitFor(() => {
      expect(getClusterConfigs).toHaveBeenCalledWith(2);
    });

    fireEvent.click(
      screen.getByRole('button', {
        name: ConfigTypeNames[ConfigType.LOG4J2],
      }),
    );

    const preview = await screen.findByTestId('cluster-configs-template-content');
    expect(preview.textContent).toContain('routingAppender');
    expect(screen.queryByTestId('cluster-configs-template-edit')).toBeNull();
    expect(screen.queryByTestId('cluster-configs-template-sync-all')).toBeNull();
    expect(screen.queryByTestId('cluster-configs-pending-sync')).toBeNull();
    expect(screen.queryByTestId('cluster-configs-init-button')).toBeNull();
    expect(screen.queryByTestId('cluster-configs-log-mode-select')).toBeNull();
    expect(screen.queryByTestId('cluster-configs-node-sync-9')).toBeNull();
    expect(screen.queryByTestId('cluster-configs-node-promote-9')).toBeNull();
    expect(screen.queryByTestId('cluster-configs-app-partial-hint')).toBeNull();
  });

  it('shows partial override hint for K8s application template and instance when configs exist', async () => {
    const firstRender = render(
      <NextIntlClientProvider locale='zh' messages={zhMessages}>
        <ClusterConfigs
          clusterId={31}
          deploymentMode='separated'
          isKubernetes={true}
          isK8sAppTemplate={true}
          k8sConfigMapName='stx-app-cm'
        />
      </NextIntlClientProvider>,
    );

    const tplHint = await screen.findByTestId('cluster-configs-app-partial-hint');
    expect(tplHint.textContent).toContain(
      zhMessages.cluster.k8s.appConfigsManagedShortHint,
    );
    firstRender.unmount();

    const secondRender = render(
      <NextIntlClientProvider locale='zh' messages={zhMessages}>
        <ClusterConfigs
          clusterId={32}
          deploymentMode='separated'
          isKubernetes={true}
          isK8sAppInstance={true}
          readOnly={true}
          k8sConfigMapName='run-app-01-runtime'
        />
      </NextIntlClientProvider>,
    );

    const instHint = await screen.findByTestId(
      'cluster-configs-app-partial-hint',
    );
    expect(instHint.textContent).toContain(
      zhMessages.cluster.k8s.appConfigsPartialHint,
    );
    secondRender.unmount();

    render(
      <NextIntlClientProvider locale='zh' messages={zhMessages}>
        <ClusterConfigs
          clusterId={14}
          deploymentMode='separated'
          isKubernetes={true}
          k8sConfigMapName='e2esess-config'
        />
      </NextIntlClientProvider>,
    );

    await waitFor(() => {
      expect(getClusterConfigs).toHaveBeenCalledWith(14);
    });
    expect(screen.queryByTestId('cluster-configs-app-partial-hint')).toBeNull();
  });

  it('lists all 9 standard files on K8s App template, previews image defaults, and saves single-file overrides', async () => {
    getClusterConfigs.mockResolvedValue([]);
    getK8sConfigDefaults.mockResolvedValue(STANDARD_APP_DEFAULTS);
    const onConfigChanged = vi.fn();

    render(
      <NextIntlClientProvider locale='zh' messages={zhMessages}>
        <ClusterConfigs
          clusterId={31}
          deploymentMode='separated'
          isKubernetes={true}
          isK8sAppTemplate={true}
          appConfigSourceMode='image_default'
          onConfigChanged={onConfigChanged}
        />
      </NextIntlClientProvider>,
    );

    await waitFor(() => {
      expect(getK8sConfigDefaults).toHaveBeenCalledWith(31);
    });

    for (const fileName of Object.keys(STANDARD_APP_DEFAULTS)) {
      const btn = screen.getByTestId(`cluster-configs-file-${fileName}`);
      expect(btn).toBeInTheDocument();
      expect(btn).toHaveTextContent(
        zhMessages.cluster.k8s.appConfigImageDefaultBadge,
      );
    }
    expect(
      screen.getByTestId('cluster-configs-file-log4j2_client.properties'),
    ).toHaveTextContent(ConfigTypeNames[ConfigType.LOG4J2_CLIENT]);

    fireEvent.click(screen.getByTestId('cluster-configs-file-jvm_master_options'));
    expect(screen.getByTestId('cluster-configs-template-content')).toHaveTextContent(
      '-Xms2g',
    );
    expect(screen.queryByTestId('cluster-configs-app-reset-file')).toBeNull();
    expect(screen.queryByTestId('cluster-configs-app-diff-toggle')).toBeNull();

    const customizeBtn = screen.getByTestId('cluster-configs-template-edit');
    expect(customizeBtn).toHaveTextContent(
      zhMessages.cluster.k8s.appConfigCustomizeAction,
    );
    fireEvent.click(customizeBtn);

    const textarea = await screen.findByTestId('cluster-configs-edit-content');
    fireEvent.change(textarea, {target: {value: '-Xms3g\n-Xmx3g'}});

    getClusterConfigs.mockResolvedValue([
      makeTemplateConfig('jvm_master_options', '-Xms3g\n-Xmx3g'),
    ]);
    fireEvent.click(screen.getByTestId('cluster-configs-save-primary'));

    await waitFor(() => {
      expect(updateK8sConfigMapFile).toHaveBeenCalledTimes(1);
    });
    expect(updateK8sConfigMapFile).toHaveBeenCalledWith(
      31,
      'jvm_master_options',
      '-Xms3g\n-Xmx3g',
      false,
    );
    await waitFor(() => {
      expect(onConfigChanged).toHaveBeenCalled();
    });
    expect(
      screen.getByTestId('cluster-configs-file-jvm_master_options'),
    ).toHaveTextContent(zhMessages.cluster.k8s.appConfigCustomizedBadge);
    expect(
      screen.getByTestId('cluster-configs-file-seatunnel.yaml'),
    ).toHaveTextContent(zhMessages.cluster.k8s.appConfigImageDefaultBadge);
  });

  it('supports comparing with image default and resetting a single customized standard file', async () => {
    const customSeatunnel =
      'seatunnel:\n  engine:\n    checkpoint:\n      interval: 30000';
    getClusterConfigs.mockResolvedValue([
      makeTemplateConfig('seatunnel.yaml', customSeatunnel),
    ]);
    getK8sConfigDefaults.mockResolvedValue(STANDARD_APP_DEFAULTS);

    render(
      <NextIntlClientProvider locale='zh' messages={zhMessages}>
        <ClusterConfigs
          clusterId={31}
          deploymentMode='separated'
          isKubernetes={true}
          isK8sAppTemplate={true}
          appConfigSourceMode='stx_managed'
          k8sConfigMapName='stx-app-cfg-demo'
        />
      </NextIntlClientProvider>,
    );

    const diffToggle = await screen.findByTestId('cluster-configs-app-diff-toggle');
    fireEvent.click(diffToggle);
    const diffView = await screen.findByTestId('cluster-configs-app-diff-view');
    expect(diffView).toHaveTextContent('interval: 10000');
    expect(diffView).toHaveTextContent('interval: 30000');
    expect(diffView).toHaveTextContent('1 行有差异');

    fireEvent.click(screen.getByTestId('cluster-configs-app-reset-file'));
    const confirmBtn = await screen.findByRole('button', {
      name: zhMessages.cluster.k8s.appConfigResetAction,
    });
    getClusterConfigs.mockResolvedValue([]);
    fireEvent.click(confirmBtn);

    await waitFor(() => {
      expect(resetK8sAppConfigMapFile).toHaveBeenCalledWith(
        31,
        'seatunnel.yaml',
      );
    });
    await waitFor(() => {
      expect(
        screen.getByTestId('cluster-configs-file-seatunnel.yaml'),
      ).toHaveTextContent(zhMessages.cluster.k8s.appConfigImageDefaultBadge);
    });
  });

  it('supports adding custom non-default files with validation and removing them via reset', async () => {
    getClusterConfigs.mockResolvedValue([
      makeTemplateConfig('krb5.conf', '[libdefaults]\n  default_realm = EXAMPLE.COM'),
    ]);
    getK8sConfigDefaults.mockResolvedValue(STANDARD_APP_DEFAULTS);

    render(
      <NextIntlClientProvider locale='zh' messages={zhMessages}>
        <ClusterConfigs
          clusterId={31}
          deploymentMode='separated'
          isKubernetes={true}
          isK8sAppTemplate={true}
          appConfigSourceMode='stx_managed'
          k8sConfigMapName='stx-app-cfg-demo'
        />
      </NextIntlClientProvider>,
    );

    await screen.findByTestId('cluster-configs-file-krb5.conf');
    fireEvent.click(screen.getByTestId('cluster-configs-add-custom-file'));

    const nameInput = await screen.findByTestId('cluster-configs-custom-file-input');
    fireEvent.change(nameInput, {target: {value: '../bad/path'}});
    fireEvent.click(screen.getByTestId('cluster-configs-custom-file-confirm'));
    expect(
      screen.getAllByText(zhMessages.cluster.k8s.appConfigInvalidFileName).length,
    ).toBeGreaterThan(0);

    fireEvent.change(nameInput, {target: {value: 'core-site.xml'}});
    fireEvent.click(screen.getByTestId('cluster-configs-custom-file-confirm'));

    const editTextarea = await screen.findByTestId('cluster-configs-edit-content');
    fireEvent.change(editTextarea, {target: {value: '<configuration/>'}});
    getClusterConfigs.mockResolvedValue([
      makeTemplateConfig('krb5.conf', '[libdefaults]'),
      makeTemplateConfig('core-site.xml', '<configuration/>'),
    ]);
    fireEvent.click(screen.getByTestId('cluster-configs-save-primary'));

    await waitFor(() => {
      expect(updateK8sConfigMapFile).toHaveBeenCalledWith(
        31,
        'core-site.xml',
        '<configuration/>',
        false,
      );
    });

    await waitFor(() => {
      expect(screen.getByTestId('cluster-configs-template-content')).toHaveTextContent(
        '<configuration/>',
      );
    });
    expect(screen.queryByTestId('cluster-configs-app-diff-toggle')).toBeNull();
    fireEvent.click(screen.getByTestId('cluster-configs-app-remove-file'));
    const removeBtn = await screen.findByRole('button', {
      name: zhMessages.cluster.k8s.appConfigRemoveAction,
    });
    getClusterConfigs.mockResolvedValue([makeTemplateConfig('krb5.conf', '[libdefaults]')]);
    fireEvent.click(removeBtn);

    await waitFor(() => {
      expect(resetK8sAppConfigMapFile).toHaveBeenCalledWith(31, 'core-site.xml');
    });
  });

  it('enforces readOnly UI and skips config-defaults for external_ref templates', async () => {
    getClusterConfigs.mockResolvedValue([
      makeTemplateConfig('seatunnel.yaml', 'seatunnel:\n  engine: {}'),
    ]);

    render(
      <NextIntlClientProvider locale='zh' messages={zhMessages}>
        <ClusterConfigs
          clusterId={31}
          deploymentMode='separated'
          isKubernetes={true}
          isK8sAppTemplate={true}
          readOnly={true}
          appConfigSourceMode='external_ref'
          k8sConfigMapName='team-external-cm'
        />
      </NextIntlClientProvider>,
    );

    const hint = await screen.findByTestId('cluster-configs-external-readonly-hint');
    expect(hint).toHaveTextContent(
      zhMessages.cluster.k8s.appConfigsExternalReadOnlyHint,
    );
    expect(getK8sConfigDefaults).not.toHaveBeenCalled();
    expect(screen.queryByTestId('cluster-configs-template-edit')).toBeNull();
    expect(screen.queryByTestId('cluster-configs-add-custom-file')).toBeNull();
    expect(screen.queryByTestId('cluster-configs-app-reset-file')).toBeNull();
    expect(screen.queryByTestId('cluster-configs-app-diff-toggle')).toBeNull();
  });

  it('degrades gracefully when config-defaults fails and still allows editing managed files', async () => {
    getClusterConfigs.mockResolvedValue([
      makeTemplateConfig('seatunnel.yaml', 'seatunnel:\n  engine: {}'),
    ]);
    getK8sConfigDefaults.mockRejectedValue(new Error('proxy stopped'));

    render(
      <NextIntlClientProvider locale='zh' messages={zhMessages}>
        <ClusterConfigs
          clusterId={31}
          deploymentMode='separated'
          isKubernetes={true}
          isK8sAppTemplate={true}
          appConfigSourceMode='stx_managed'
          k8sConfigMapName='stx-app-cfg-demo'
        />
      </NextIntlClientProvider>,
    );

    const hint = await screen.findByTestId('cluster-configs-app-partial-hint');
    expect(hint).toHaveTextContent(
      zhMessages.cluster.k8s.appConfigsDefaultsUnavailableHint,
    );
    expect(screen.getByTestId('cluster-configs-template-edit')).toBeInTheDocument();
    expect(screen.getByTestId('cluster-configs-template-content')).toHaveTextContent(
      'seatunnel:',
    );
  });

  it('safely unwraps nested {files} config-defaults shape without rendering a files entry', async () => {
    getClusterConfigs.mockResolvedValue([
      makeTemplateConfig(
        'seatunnel.yaml',
        'seatunnel:\n  engine:\n    checkpoint:\n      interval: 30000',
      ),
    ]);
    getK8sConfigDefaults.mockResolvedValue({
      files: {
        'seatunnel.yaml':
          'seatunnel:\n  engine:\n    checkpoint:\n      interval: 10000',
        jvm_master_options: '-Xms2g\n-Xmx2g',
        'log4j2_client.properties': 'rootLogger.level = info',
      },
    });

    render(
      <NextIntlClientProvider locale='zh' messages={zhMessages}>
        <ClusterConfigs
          clusterId={18}
          deploymentMode='separated'
          isKubernetes={true}
          isK8sAppTemplate={true}
          appConfigSourceMode='stx_managed'
          k8sConfigMapName='stx-app-cfg-clie2eapph14'
        />
      </NextIntlClientProvider>,
    );

    await waitFor(() => {
      expect(getK8sConfigDefaults).toHaveBeenCalledWith(18);
    });

    expect(screen.queryByTestId('cluster-configs-file-files')).toBeNull();
    expect(
      screen.getByTestId('cluster-configs-file-seatunnel.yaml'),
    ).toHaveTextContent(zhMessages.cluster.k8s.appConfigCustomizedBadge);
    expect(
      screen.getByTestId('cluster-configs-file-jvm_master_options'),
    ).toHaveTextContent(zhMessages.cluster.k8s.appConfigImageDefaultBadge);
    expect(
      screen.getByTestId('cluster-configs-file-log4j2_client.properties'),
    ).toHaveTextContent(zhMessages.cluster.k8s.appConfigImageDefaultBadge);

    const diffToggle = await screen.findByTestId('cluster-configs-app-diff-toggle');
    fireEvent.click(diffToggle);
    const diffView = await screen.findByTestId('cluster-configs-app-diff-view');
    expect(diffView).toHaveTextContent('interval: 10000');
    expect(diffView).toHaveTextContent('interval: 30000');
  });

  it('gates save, sync, promote, and rollback behind prod confirm on prod bare-metal clusters', async () => {
    const templateCfg: ConfigInfo = {
      id: 1,
      cluster_id: 50,
      host_id: null,
      config_type: ConfigType.SEATUNNEL,
      file_path: 'seatunnel.yaml',
      content: 'seatunnel:\n  engine:\n    backup-count: 1',
      version: 2,
      is_template: true,
      match_template: true,
      updated_at: '2026-12-20T00:00:00Z',
      updated_by: 1,
    };
    const nodeCfg: ConfigInfo = {
      ...templateCfg,
      id: 10,
      host_id: 201,
      host_name: 'prod-node-1',
      host_ip: '10.0.0.1',
      content: 'seatunnel:\n  engine:\n    backup-count: 2',
      is_template: false,
      match_template: false,
    };
    getClusterConfigs.mockResolvedValue([templateCfg, nodeCfg]);
    getNodesSafe.mockResolvedValue({
      success: true,
      data: [{id: 1, host_id: 201, host_name: 'prod-node-1', host_ip: '10.0.0.1'}],
    });
    updateConfig.mockResolvedValue({push_error: ''});
    syncTemplateToAllNodes.mockResolvedValue({synced_count: 1});
    syncFromTemplate.mockResolvedValue({push_error: ''});
    promoteConfig.mockResolvedValue({synced_count: 1});
    getConfigVersions.mockResolvedValue([
      {id: 101, config_id: 1, version: 2, content: templateCfg.content, comment: 'current', created_at: '2026-12-20T00:00:00Z', created_by: 1},
      {id: 100, config_id: 1, version: 1, content: 'seatunnel:\n  engine: {}', comment: 'init', created_at: '2026-12-19T00:00:00Z', created_by: 1},
    ]);
    rollbackConfig.mockResolvedValue({push_error: ''});

    render(
      <NextIntlClientProvider locale='zh' messages={zhMessages}>
        <ClusterConfigs
          clusterId={50}
          clusterName='orders-prod'
          clusterEnvironment='prod'
          deploymentMode='hybrid'
        />
      </NextIntlClientProvider>,
    );

    await screen.findByTestId('cluster-configs-template-edit');
    expect(screen.getByText(zhMessages.workbenchStudio.production)).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('cluster-configs-template-edit'));
    fireEvent.click(screen.getByTestId('cluster-configs-save-only'));
    const saveConfirm = await screen.findByTestId('cluster-configs-prod-confirm-dialog');
    expect(saveConfirm.textContent).toContain('orders-prod');
    expect(updateConfig).not.toHaveBeenCalled();
    fireEvent.click(screen.getByTestId('cluster-configs-prod-confirm-submit'));
    await waitFor(() => {
      expect(updateConfig).toHaveBeenCalledTimes(1);
    });

    fireEvent.click(screen.getByTestId('cluster-configs-template-edit'));
    fireEvent.click(screen.getByTestId('cluster-configs-save-primary'));
    await screen.findByTestId('cluster-configs-prod-confirm-dialog');
    expect(updateConfig).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByTestId('cluster-configs-prod-confirm-submit'));
    await waitFor(() => {
      expect(updateConfig).toHaveBeenCalledTimes(2);
      expect(syncTemplateToAllNodes).toHaveBeenCalledWith(50, ConfigType.SEATUNNEL);
    });

    fireEvent.click(screen.getByTestId('cluster-configs-node-sync-10'));
    await screen.findByTestId('cluster-configs-prod-confirm-dialog');
    expect(syncFromTemplate).not.toHaveBeenCalled();
    fireEvent.click(screen.getByTestId('cluster-configs-prod-confirm-submit'));
    await waitFor(() => {
      expect(syncFromTemplate).toHaveBeenCalledWith(10, expect.any(Object));
    });

    fireEvent.click(screen.getByTestId('cluster-configs-node-promote-10'));
    await screen.findByTestId('cluster-configs-prod-confirm-dialog');
    expect(promoteConfig).not.toHaveBeenCalled();
    fireEvent.click(screen.getByTestId('cluster-configs-prod-confirm-submit'));
    await waitFor(() => {
      expect(promoteConfig).toHaveBeenCalledWith(10, expect.any(Object));
    });

    fireEvent.click(screen.getByTestId('cluster-configs-template-sync-all'));
    await screen.findByTestId('cluster-configs-prod-confirm-dialog');
    expect(syncTemplateToAllNodes).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByTestId('cluster-configs-prod-confirm-submit'));
    await waitFor(() => {
      expect(syncTemplateToAllNodes).toHaveBeenCalledTimes(2);
    });

    fireEvent.click(screen.getByTestId('cluster-configs-template-versions'));
    fireEvent.click(await screen.findByTestId('cluster-configs-version-preview-100'));
    fireEvent.click(await screen.findByTestId('cluster-configs-version-rollback-100'));
    await screen.findByTestId('cluster-configs-prod-confirm-dialog');
    expect(rollbackConfig).not.toHaveBeenCalled();
    fireEvent.click(screen.getByTestId('cluster-configs-prod-confirm-submit'));
    await waitFor(() => {
      expect(rollbackConfig).toHaveBeenCalledWith(1, expect.objectContaining({version: 1}));
    });
  });

  it('upgrades reset confirm dialog on prod K8s app template without double confirmation and skips prod confirm on dev', async () => {
    const customSeatunnel =
      'seatunnel:\n  engine:\n    checkpoint:\n      interval: 30000';
    getClusterConfigs.mockResolvedValue([
      makeTemplateConfig('seatunnel.yaml', customSeatunnel),
    ]);
    getK8sConfigDefaults.mockResolvedValue(STANDARD_APP_DEFAULTS);

    const view = render(
      <NextIntlClientProvider locale='zh' messages={zhMessages}>
        <ClusterConfigs
          clusterId={31}
          clusterName='app-prod'
          clusterEnvironment='prod'
          deploymentMode='separated'
          isKubernetes={true}
          isK8sAppTemplate={true}
          appConfigSourceMode='stx_managed'
        />
      </NextIntlClientProvider>,
    );

    await screen.findByTestId('cluster-configs-app-reset-file');
    fireEvent.click(screen.getByTestId('cluster-configs-app-reset-file'));
    const resetDialog = await screen.findByTestId('cluster-configs-reset-confirm-dialog');
    expect(resetDialog.textContent).toContain(zhMessages.config.prodConfirmSaveTitle);
    expect(resetDialog.textContent).toContain('app-prod');
    expect(resetK8sAppConfigMapFile).not.toHaveBeenCalled();
    fireEvent.click(screen.getByTestId('cluster-configs-reset-confirm-submit'));
    await waitFor(() => {
      expect(resetK8sAppConfigMapFile).toHaveBeenCalledWith(31, 'seatunnel.yaml');
    });
    expect(screen.queryByTestId('cluster-configs-prod-confirm-dialog')).toBeNull();
    view.unmount();

    getClusterConfigs.mockResolvedValue([
      {
        id: 2,
        cluster_id: 51,
        host_id: null,
        config_type: ConfigType.SEATUNNEL,
        file_path: 'seatunnel.yaml',
        content: 'seatunnel:\n  engine: {}',
        version: 1,
        is_template: true,
        match_template: true,
        updated_at: '2026-12-20T00:00:00Z',
        updated_by: 1,
      },
    ]);
    updateConfig.mockClear();
    updateConfig.mockResolvedValue({push_error: ''});

    render(
      <NextIntlClientProvider locale='zh' messages={zhMessages}>
        <ClusterConfigs
          clusterId={51}
          clusterName='orders-dev'
          clusterEnvironment='dev'
          deploymentMode='hybrid'
        />
      </NextIntlClientProvider>,
    );

    fireEvent.click(await screen.findByTestId('cluster-configs-template-edit'));
    fireEvent.click(screen.getByTestId('cluster-configs-save-only'));
    await waitFor(() => {
      expect(updateConfig).toHaveBeenCalledTimes(1);
    });
    expect(screen.queryByTestId('cluster-configs-prod-confirm-dialog')).toBeNull();
  });
});
