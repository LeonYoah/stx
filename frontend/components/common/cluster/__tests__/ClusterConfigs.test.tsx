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
const getNodesSafe = vi.hoisted(() => vi.fn());

vi.mock('@/lib/services/config', async () => {
  const actual = await vi.importActual<typeof import('@/lib/services/config')>(
    '@/lib/services/config',
  );
  return {
    ...actual,
    ConfigService: {
      ...actual.ConfigService,
      getClusterConfigs,
    },
  };
});

vi.mock('@/lib/services', () => ({
  default: {
    cluster: {
      getNodesSafe,
      switchJobLogModeSafe: vi.fn(),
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

describe('ClusterConfigs', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    getClusterConfigs.mockResolvedValue([log4j2Template]);
    getNodesSafe.mockResolvedValue({success: true, data: []});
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
      zhMessages.cluster.k8s.appConfigsPartialHint,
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
});
