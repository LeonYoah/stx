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
import zh from '@/lib/i18n/locales/zh.json';
import {ConfigType, type ConfigInfo, type ConfigVersionInfo} from '@/lib/services/config';
import {ConfigMain} from '../ConfigMain';

const getClusterConfigs = vi.hoisted(() => vi.fn());
const updateConfig = vi.hoisted(() => vi.fn());
const promoteConfig = vi.hoisted(() => vi.fn());
const syncFromTemplate = vi.hoisted(() => vi.fn());
const getConfigVersions = vi.hoisted(() => vi.fn());
const rollbackConfig = vi.hoisted(() => vi.fn());

vi.mock('@/lib/toast', () => ({
  toast: {error: vi.fn(), success: vi.fn(), warning: vi.fn()},
}));

vi.mock('@/lib/services', () => ({
  default: {
    config: {
      getClusterConfigs,
      updateConfig,
      promoteConfig,
      syncFromTemplate,
      getConfigVersions,
      rollbackConfig,
    },
  },
}));

function makeConfig(overrides: Partial<ConfigInfo> = {}): ConfigInfo {
  return {
    id: 10,
    cluster_id: 1,
    host_id: 0,
    config_type: ConfigType.SEATUNNEL,
    file_path: 'config/seatunnel.yaml',
    content: 'seatunnel: {}\n',
    version: 3,
    is_template: true,
    match_template: true,
    updated_at: '2026-12-26T00:00:00Z',
    updated_by: 1,
    ...overrides,
  };
}

function makeVersions(): ConfigVersionInfo[] {
  return [
    {
      id: 1,
      config_id: 10,
      version: 3,
      content: 'seatunnel: {}\n',
      comment: 'current',
      created_by: 1,
      created_at: '2026-12-26T00:00:00Z',
    },
    {
      id: 2,
      config_id: 10,
      version: 2,
      content: 'seatunnel: { old: true }\n',
      comment: 'prev',
      created_by: 1,
      created_at: '2026-12-25T00:00:00Z',
    },
  ];
}

function renderConfigMain(environment?: string) {
  return render(
    <NextIntlClientProvider locale='zh' messages={zh}>
      <ConfigMain
        clusterId={1}
        clusterName='orders-cluster'
        clusterEnvironment={environment}
      />
    </NextIntlClientProvider>,
  );
}

describe('ConfigMain production confirmation', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    Object.defineProperty(window, 'matchMedia', {
      writable: true,
      value: vi.fn().mockImplementation((query: string) => ({
        matches: false,
        media: query,
        addEventListener: vi.fn(),
        removeEventListener: vi.fn(),
      })),
    });
    getClusterConfigs.mockResolvedValue([makeConfig()]);
    updateConfig.mockResolvedValue({});
    promoteConfig.mockResolvedValue({});
    syncFromTemplate.mockResolvedValue({});
    getConfigVersions.mockResolvedValue(makeVersions());
    rollbackConfig.mockResolvedValue({});
  });

  it('requires prod confirm dialog before saving on a prod cluster', async () => {
    renderConfigMain('prod');

    await waitFor(() => {
      expect(screen.getByText(zh.workbenchStudio.production)).toBeInTheDocument();
    });

    fireEvent.click(screen.getByRole('button', {name: zh.common.edit}));
    fireEvent.click(screen.getByRole('button', {name: zh.common.save}));

    const saveButtons = await screen.findAllByRole('button', {name: zh.common.save});
    fireEvent.click(saveButtons[saveButtons.length - 1]);

    await waitFor(() => {
      expect(screen.getByTestId('config-prod-confirm-dialog')).toBeInTheDocument();
    });
    expect(updateConfig).not.toHaveBeenCalled();

    fireEvent.click(screen.getByTestId('config-prod-confirm-submit'));
    await waitFor(() => {
      expect(updateConfig).toHaveBeenCalledTimes(1);
    });
  });

  it('saves directly on dev cluster without prod confirm dialog', async () => {
    renderConfigMain('dev');

    await waitFor(() => {
      expect(screen.getByText(zh.workbenchStudio.developmentEnv)).toBeInTheDocument();
    });

    fireEvent.click(screen.getByRole('button', {name: zh.common.edit}));
    fireEvent.click(screen.getByRole('button', {name: zh.common.save}));

    const saveButtons = await screen.findAllByRole('button', {name: zh.common.save});
    fireEvent.click(saveButtons[saveButtons.length - 1]);

    await waitFor(() => {
      expect(updateConfig).toHaveBeenCalledTimes(1);
    });
    expect(screen.queryByTestId('config-prod-confirm-dialog')).not.toBeInTheDocument();
  });

  it('uses a single prod confirm dialog for version rollback on prod', async () => {
    renderConfigMain('prod');

    await waitFor(() => {
      expect(screen.getByRole('button', {name: zh.config.history})).toBeInTheDocument();
    });

    fireEvent.click(screen.getByRole('button', {name: zh.config.history}));
    await waitFor(() => {
      expect(screen.getByRole('button', {name: zh.config.rollback})).toBeInTheDocument();
    });

    fireEvent.click(screen.getByRole('button', {name: zh.config.rollback}));
    await waitFor(() => {
      expect(screen.getByTestId('config-rollback-prod-confirm-dialog')).toBeInTheDocument();
    });
    expect(rollbackConfig).not.toHaveBeenCalled();

    fireEvent.click(screen.getByTestId('config-rollback-prod-confirm-submit'));
    await waitFor(() => {
      expect(rollbackConfig).toHaveBeenCalledTimes(1);
    });
    expect(screen.queryByTestId('config-prod-confirm-dialog')).not.toBeInTheDocument();
  });
});
