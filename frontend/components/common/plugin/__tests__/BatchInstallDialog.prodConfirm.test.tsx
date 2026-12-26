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
import type {Plugin} from '@/lib/services/plugin/types';
import {BatchInstallDialog} from '../BatchInstallDialog';

const getClustersSafe = vi.hoisted(() => vi.fn());
const installPluginAndWait = vi.hoisted(() => vi.fn());

vi.mock('@/lib/services', () => ({
  default: {
    cluster: {
      getClustersSafe,
    },
    plugin: {
      installPluginAndWait,
    },
  },
}));

vi.mock('@/lib/toast', () => ({
  toast: {
    success: vi.fn(),
    warning: vi.fn(),
    error: vi.fn(),
    info: vi.fn(),
  },
}));

const samplePlugins: Plugin[] = [
  {
    name: 'jdbc',
    display_name: 'JDBC',
    category: 'source',
    version: '2.3.12',
    description: '',
    group_id: 'org.apache.seatunnel',
    artifact_id: 'connector-jdbc',
    dependencies: [],
  },
];

describe('BatchInstallDialog production confirm', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    window.localStorage.clear();
    installPluginAndWait.mockResolvedValue(undefined);
    getClustersSafe.mockResolvedValue({
      success: true,
      data: {
        clusters: [
          {
            id: 101,
            name: 'orders-prod',
            version: '2.3.12',
            infra_type: 'bare_metal',
            environment: 'prod',
          },
          {
            id: 102,
            name: 'orders-dev',
            version: '2.3.12',
            infra_type: 'bare_metal',
            environment: 'dev',
          },
        ],
      },
    });
  });

  it('shows env text in options, shows EnvironmentBadge, and gates prod batch install behind ConfirmDialog', async () => {
    render(
      <NextIntlClientProvider locale='zh' messages={zhMessages}>
        <BatchInstallDialog
          open
          onOpenChange={vi.fn()}
          plugins={samplePlugins}
          version='2.3.12'
        />
      </NextIntlClientProvider>,
    );

    const trigger = await screen.findByRole('combobox');
    fireEvent.click(trigger);

    const prodOption = await screen.findByRole('option', {
      name: new RegExp(`orders-prod.*${zhMessages.workbenchStudio.production}`),
    });
    expect(prodOption).toBeInTheDocument();
    fireEvent.click(prodOption);

    expect(screen.getByText(zhMessages.workbenchStudio.production)).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('plugin-batch-install-submit'));
    const confirmDialog = await screen.findByTestId(
      'plugin-batch-install-prod-confirm-dialog',
    );
    expect(confirmDialog.textContent).toContain('orders-prod');
    expect(installPluginAndWait).not.toHaveBeenCalled();

    fireEvent.click(screen.getByTestId('plugin-batch-install-prod-confirm-submit'));
    await waitFor(() => {
      expect(installPluginAndWait).toHaveBeenCalledWith(101, 'jdbc', '2.3.12');
    });
  });

  it('installs directly on dev clusters without prod confirm', async () => {
    render(
      <NextIntlClientProvider locale='zh' messages={zhMessages}>
        <BatchInstallDialog
          open
          onOpenChange={vi.fn()}
          plugins={samplePlugins}
          version='2.3.12'
        />
      </NextIntlClientProvider>,
    );

    fireEvent.click(await screen.findByRole('combobox'));
    const devOption = await screen.findByRole('option', {
      name: new RegExp(`orders-dev.*${zhMessages.workbenchStudio.developmentEnv}`),
    });
    fireEvent.click(devOption);

    fireEvent.click(screen.getByTestId('plugin-batch-install-submit'));
    await waitFor(() => {
      expect(installPluginAndWait).toHaveBeenCalledWith(102, 'jdbc', '2.3.12');
    });
    expect(screen.queryByTestId('plugin-batch-install-prod-confirm-dialog')).toBeNull();
  });
});
