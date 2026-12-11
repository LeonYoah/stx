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

import {useState} from 'react';
import {fireEvent, render, screen, waitFor} from '@testing-library/react';
import {NextIntlClientProvider} from 'next-intl';
import {beforeEach, describe, expect, it, vi} from 'vitest';
import zh from '@/lib/i18n/locales/zh.json';
import services from '@/lib/services';
import type {CheckpointConfig, IMAPConfig} from '@/lib/services/installer/types';
import {ConfigStep} from '@/components/common/installer/ConfigStep';
import {RuntimeStorageEditor} from '../RuntimeStorageEditor';
import {RuntimeStorageSections} from '../wizard/RuntimeStorageFields';

vi.mock('@/hooks/use-installer', () => ({
  usePackages: () => ({
    packages: {
      versions: ['2.3.13'],
      local_packages: [],
      recommended_version: '2.3.13',
      version_capabilities: {},
    },
    loading: false,
  }),
}));

vi.mock('@/lib/services/installer', () => ({
  installerService: {
    validateRuntimeStorage: vi.fn(),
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

vi.mock('@/lib/services', () => ({
  default: {
    cluster: {
      applyRuntimeStorageSafe: vi.fn(),
    },
  },
}));

describe('HDFS Kerberos checkbox interaction', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('toggles Kerberos checkbox, expands inputs, and clears fields in RuntimeStorageSections', () => {
    let latestCheckpoint: CheckpointConfig = {
      storage_type: 'HDFS',
      namespace: '/seatunnel/checkpoint',
    };
    let latestImap: IMAPConfig = {
      storage_type: 'HDFS',
      namespace: '/seatunnel/imap',
    };

    function Harness() {
      const [checkpoint, setCheckpoint] = useState<CheckpointConfig>(latestCheckpoint);
      const [imap, setImap] = useState<IMAPConfig>(latestImap);
      return (
        <NextIntlClientProvider locale='zh' messages={zh}>
          <RuntimeStorageSections
            checkpoint={checkpoint}
            imap={imap}
            onChangeCheckpoint={(next) => {
              latestCheckpoint = next;
              setCheckpoint(next);
            }}
            onChangeImap={(next) => {
              latestImap = next;
              setImap(next);
            }}
            onApplyCheckpointToImap={vi.fn()}
            showLocalFileWarning={false}
          />
        </NextIntlClientProvider>
      );
    }

    render(<Harness />);

    const checkboxes = screen.getAllByRole('checkbox', {
      name: zh.installer.hdfsKerberos,
    });
    expect(checkboxes).toHaveLength(2);
    expect(checkboxes[0]).toHaveAttribute('aria-checked', 'false');
    expect(checkboxes[1]).toHaveAttribute('aria-checked', 'false');
    expect(screen.queryByText(zh.installer.kerberosPrincipal)).toBeNull();

    fireEvent.click(checkboxes[0]);
    expect(checkboxes[0]).toHaveAttribute('aria-checked', 'true');
    const principalInputs = screen.getAllByPlaceholderText(
      'hdfs/namenode@EXAMPLE.COM',
    );
    const keytabInputs = screen.getAllByPlaceholderText(
      '/etc/security/keytabs/hdfs.keytab',
    );
    expect(principalInputs).toHaveLength(1);
    expect(keytabInputs).toHaveLength(1);

    fireEvent.change(principalInputs[0], {
      target: {value: 'hdfs/nn@REALM.COM'},
    });
    fireEvent.change(keytabInputs[0], {
      target: {value: '/etc/krb5/hdfs.keytab'},
    });
    expect(latestCheckpoint.kerberos_principal).toBe('hdfs/nn@REALM.COM');
    expect(latestCheckpoint.kerberos_keytab_file_path).toBe(
      '/etc/krb5/hdfs.keytab',
    );

    fireEvent.click(checkboxes[0]);
    expect(checkboxes[0]).toHaveAttribute('aria-checked', 'false');
    expect(
      screen.queryByPlaceholderText('hdfs/namenode@EXAMPLE.COM'),
    ).toBeNull();
    expect(latestCheckpoint.kerberos_principal).toBe('');
    expect(latestCheckpoint.kerberos_keytab_file_path).toBe('');

    fireEvent.click(checkboxes[1]);
    expect(checkboxes[1]).toHaveAttribute('aria-checked', 'true');
    expect(
      screen.getByPlaceholderText('hdfs/namenode@EXAMPLE.COM'),
    ).toBeInTheDocument();

    fireEvent.click(checkboxes[1]);
    expect(checkboxes[1]).toHaveAttribute('aria-checked', 'false');
    expect(latestImap.kerberos_principal).toBe('');
    expect(latestImap.kerberos_keytab_file_path).toBe('');
  });

  it('preserves checked Kerberos toggle across spec reference updates in RuntimeStorageEditor', () => {
    const {rerender} = render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <RuntimeStorageEditor
          clusterId={1}
          kind='checkpoint'
          spec={{
            kind: 'checkpoint',
            enabled: true,
            external: true,
            storage_type: 'HDFS',
            namespace: '/seatunnel/checkpoint',
            size_available: false,
            total_size_bytes: 0,
            cleanup_supported: false,
          }}
        />
      </NextIntlClientProvider>,
    );

    const checkbox = screen.getByRole('checkbox', {
      name: zh.installer.hdfsKerberos,
    });
    expect(checkbox).toHaveAttribute('aria-checked', 'false');

    fireEvent.click(checkbox);
    expect(checkbox).toHaveAttribute('aria-checked', 'true');
    expect(
      screen.getByPlaceholderText('hdfs/nn@EXAMPLE.COM'),
    ).toBeInTheDocument();

    rerender(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <RuntimeStorageEditor
          clusterId={1}
          kind='checkpoint'
          spec={{
            kind: 'checkpoint',
            enabled: true,
            external: true,
            storage_type: 'HDFS',
            namespace: '/seatunnel/checkpoint',
            size_available: false,
            total_size_bytes: 0,
            cleanup_supported: false,
          }}
        />
      </NextIntlClientProvider>,
    );

    expect(checkbox).toHaveAttribute('aria-checked', 'true');
    expect(
      screen.getByPlaceholderText('hdfs/nn@EXAMPLE.COM'),
    ).toBeInTheDocument();

    fireEvent.click(checkbox);
    expect(checkbox).toHaveAttribute('aria-checked', 'false');
    expect(screen.queryByPlaceholderText('hdfs/nn@EXAMPLE.COM')).toBeNull();
  });


  it('submits effective S3 SSL and path-style settings in RuntimeStorageEditor', async () => {
    const applyMock = vi.mocked(services.cluster.applyRuntimeStorageSafe);
    applyMock.mockResolvedValue({
      success: true,
      data: {saved: true, restart_required: true, message: 'ok'},
    });
    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <RuntimeStorageEditor
          clusterId={1}
          kind='checkpoint'
          spec={{
            kind: 'checkpoint',
            enabled: true,
            external: true,
            storage_type: 'S3',
            namespace: '/seatunnel/checkpoint',
            endpoint: 'minio.local:9000',
            bucket: 's3a://bucket',
            s3_path_style_access: true,
            s3_ssl_enabled: false,
            size_available: false,
            total_size_bytes: 0,
            cleanup_supported: false,
          }}
        />
      </NextIntlClientProvider>,
    );

    fireEvent.click(screen.getByTestId('runtime-storage-checkpoint-save'));
    await waitFor(() => expect(applyMock).toHaveBeenCalled());
    const request = applyMock.mock.calls[0][2];
    expect(request.s3_path_style_access).toBe(true);
    expect(request.s3_ssl_enabled).toBe(false);
  });

  it('derives S3 SSL from an explicit endpoint scheme in RuntimeStorageEditor', async () => {
    const applyMock = vi.mocked(services.cluster.applyRuntimeStorageSafe);
    applyMock.mockResolvedValue({
      success: true,
      data: {saved: true, restart_required: true, message: 'ok'},
    });
    render(
      <NextIntlClientProvider locale='zh' messages={zh}>
        <RuntimeStorageEditor
          clusterId={1}
          kind='checkpoint'
          spec={{
            kind: 'checkpoint',
            enabled: true,
            external: true,
            storage_type: 'S3',
            namespace: '/seatunnel/checkpoint',
            endpoint: 'http://minio.local:9000',
            bucket: 's3a://bucket',
            s3_ssl_enabled: true,
            size_available: false,
            total_size_bytes: 0,
            cleanup_supported: false,
          }}
        />
      </NextIntlClientProvider>,
    );

    fireEvent.click(screen.getByTestId('runtime-storage-checkpoint-save'));
    await waitFor(() => expect(applyMock).toHaveBeenCalled());
    expect(applyMock.mock.calls[0][2].s3_ssl_enabled).toBe(false);
  });

  it('toggles Checkpoint and IMAP Kerberos checkboxes cleanly in ConfigStep', () => {
    type ConfigArg = Parameters<typeof ConfigStep>[0]['config'];
    let latestConfig: ConfigArg = {
      version: '2.3.13',
      installDir: '/opt/seatunnel',
      installMode: 'online',
      mirror: 'aliyun',
      packagePath: '',
      deploymentMode: 'hybrid',
      nodeRole: 'master/worker',
      clusterId: '1',
      clusterPort: 5801,
      httpPort: 8080,
      javaProxyPort: 18080,
      runtime: {
        dynamic_slot: true,
        slot_num: 2,
        slot_allocation_strategy: 'SYSTEM_LOAD',
        job_schedule_strategy: 'REJECT',
        history_job_expire_minutes: 1440,
        scheduled_deletion_enable: true,
        job_log_mode: 'mixed',
        enable_http: false,
        enable_event_channel: false,
      },
      jvm: {
        hybrid_heap_size: 2,
        master_heap_size: 2,
        worker_heap_size: 2,
      },
      checkpoint: {
        storage_type: 'HDFS',
        namespace: '/seatunnel/checkpoint',
      },
      imap: {
        storage_type: 'HDFS',
        namespace: '/seatunnel/imap',
      },
      connector: {
        install_connectors: false,
        connectors: [],
        plugin_repo: 'aliyun',
      },
    };

    function Harness() {
      const [cfg, setCfg] = useState<ConfigArg>(latestConfig);
      return (
        <NextIntlClientProvider locale='zh' messages={zh}>
          <ConfigStep
            config={cfg}
            onConfigChange={(updates) => {
              setCfg((prev) => {
                const next = {...prev, ...updates};
                latestConfig = next;
                return next;
              });
            }}
          />
        </NextIntlClientProvider>
      );
    }

    render(<Harness />);

    const cpCheckbox = document.getElementById('checkpoint-hdfs-kerberos');
    const imapCheckbox = document.getElementById('imap-hdfs-kerberos');
    expect(cpCheckbox).not.toBeNull();
    expect(imapCheckbox).not.toBeNull();
    expect(cpCheckbox).toHaveAttribute('aria-checked', 'false');
    expect(imapCheckbox).toHaveAttribute('aria-checked', 'false');

    fireEvent.click(cpCheckbox!);
    expect(cpCheckbox).toHaveAttribute('aria-checked', 'true');
    expect(
      screen.getAllByPlaceholderText('hdfs/namenode@EXAMPLE.COM'),
    ).toHaveLength(1);

    fireEvent.click(imapCheckbox!);
    expect(imapCheckbox).toHaveAttribute('aria-checked', 'true');
    expect(
      screen.getAllByPlaceholderText('hdfs/namenode@EXAMPLE.COM'),
    ).toHaveLength(2);

    const principalInputs = screen.getAllByPlaceholderText(
      'hdfs/namenode@EXAMPLE.COM',
    );
    fireEvent.change(principalInputs[0], {target: {value: 'cp@EXAMPLE.COM'}});
    fireEvent.change(principalInputs[1], {target: {value: 'imap@EXAMPLE.COM'}});
    expect(latestConfig.checkpoint.kerberos_principal).toBe('cp@EXAMPLE.COM');
    expect(latestConfig.imap.kerberos_principal).toBe('imap@EXAMPLE.COM');

    fireEvent.click(cpCheckbox!);
    expect(cpCheckbox).toHaveAttribute('aria-checked', 'false');
    expect(latestConfig.checkpoint.kerberos_principal).toBe('');
    expect(latestConfig.checkpoint.kerberos_keytab_file_path).toBe('');
    expect(
      screen.getAllByPlaceholderText('hdfs/namenode@EXAMPLE.COM'),
    ).toHaveLength(1);

    fireEvent.click(imapCheckbox!);
    expect(imapCheckbox).toHaveAttribute('aria-checked', 'false');
    expect(latestConfig.imap.kerberos_principal).toBe('');
    expect(latestConfig.imap.kerberos_keytab_file_path).toBe('');
    expect(
      screen.queryByPlaceholderText('hdfs/namenode@EXAMPLE.COM'),
    ).toBeNull();
  });
});
