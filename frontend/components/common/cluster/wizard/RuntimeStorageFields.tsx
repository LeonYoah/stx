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

'use client';

import {useEffect, useState} from 'react';
import {useTranslations} from 'next-intl';
import {Database} from 'lucide-react';
import {AnimatedCopyIcon as Copy} from '@/components/icons/animated';
import {Alert} from '@/components/arc/alert/alert';
import {Button} from '@/components/arc/button/button';
import {Checkbox} from '@/components/arc/checkbox/checkbox';
import {Input} from '@/components/arc/input/input';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {S3PathStyleField, type S3PathStyleChoice} from '@/components/common/cluster/S3PathStyleField';
import {HelpPopover, NeutralChip, SoftChip} from '@/components/common/layout';
import {needsImapCheckpointMonitorWorkaround} from '@/lib/seatunnel-version';
import type {
  CheckpointConfig,
  CheckpointStorageType,
  IMAPConfig,
  IMAPStorageType,
} from '@/lib/services/installer/types';

const DEFAULT_IMAP_STORAGE: Exclude<IMAPStorageType, 'DISABLED'> = 'LOCAL_FILE';
const REMOTE_STORAGE_OPTIONS = ['LOCAL_FILE', 'HDFS', 'OSS', 'S3'] as const;

type StorageFieldsValue = CheckpointConfig | IMAPConfig;

export interface K8sSessionStoragePayload {
  enabled: boolean;
  storage_type: string;
  namespace?: string;
  endpoint?: string;
  bucket?: string;
  access_key?: string;
  secret_key?: string;
  extra?: Record<string, string>;
}

export function toK8sSessionStoragePayload(
  store: StorageFieldsValue,
  enabled: boolean,
): K8sSessionStoragePayload | undefined {
  if (!enabled || store.storage_type === 'DISABLED') {
    return undefined;
  }
  const extra: Record<string, string> = {};
  let endpoint = (store.storage_endpoint || '').trim();
  let bucket = (store.storage_bucket || '').trim();
  let accessKey = (store.storage_access_key || '').trim();
  let secretKey = (store.storage_secret_key || '').trim();

  if (store.storage_type === 'HDFS') {
    bucket = '';
    accessKey = '';
    secretKey = '';
    if (store.hdfs_ha_enabled) {
      const ns = (store.hdfs_name_services || '').trim();
      if (ns) {
        endpoint = `hdfs://${ns}`;
        extra['dfs.nameservices'] = ns;
        const nns = (store.hdfs_ha_namenodes || '').trim();
        if (nns) {
          extra[`dfs.ha.namenodes.${ns}`] = nns;
          const nnParts = nns.split(',').map((s) => s.trim()).filter(Boolean);
          if (nnParts[0] && store.hdfs_namenode_rpc_address_1?.trim()) {
            extra[`dfs.namenode.rpc-address.${ns}.${nnParts[0]}`] =
              store.hdfs_namenode_rpc_address_1.trim();
          }
          if (nnParts[1] && store.hdfs_namenode_rpc_address_2?.trim()) {
            extra[`dfs.namenode.rpc-address.${ns}.${nnParts[1]}`] =
              store.hdfs_namenode_rpc_address_2.trim();
          }
        }
      }
    } else if (store.hdfs_namenode_host?.trim()) {
      const host = store.hdfs_namenode_host.trim();
      endpoint = host.startsWith('hdfs://')
        ? host
        : `hdfs://${host}:${store.hdfs_namenode_port || 8020}`;
    }
    if (store.hdfs_site_path?.trim()) {
      extra['hdfs_site_path'] = store.hdfs_site_path.trim();
    }
    if (store.kerberos_principal?.trim()) {
      extra['kerberos_principal'] = store.kerberos_principal.trim();
    }
    if (store.kerberos_keytab_file_path?.trim()) {
      extra['kerberos_keytab_file_path'] = store.kerberos_keytab_file_path.trim();
    }
  } else if (store.storage_type === 'S3') {
    const provider =
      store.s3_credentials_provider ||
      'org.apache.hadoop.fs.s3a.SimpleAWSCredentialsProvider';
    extra['fs.s3a.aws.credentials.provider'] = provider;
    if (store.s3_path_style_access !== undefined) {
      extra['fs.s3a.path.style.access'] = String(store.s3_path_style_access);
    }
    if (store.s3_ssl_enabled !== undefined) {
      extra['fs.s3a.connection.ssl.enabled'] = String(store.s3_ssl_enabled);
    }
    if (provider === 'org.apache.hadoop.fs.s3a.InstanceProfileCredentialsProvider') {
      accessKey = '';
      secretKey = '';
    }
  }

  return {
    enabled: true,
    storage_type: store.storage_type,
    namespace: store.namespace?.trim() || undefined,
    endpoint: endpoint || undefined,
    bucket: bucket || undefined,
    access_key: accessKey || undefined,
    secret_key: secretKey || undefined,
    extra: Object.keys(extra).length > 0 ? extra : undefined,
  };
}

function RemoteStorageFields({
  store,
  onPatch,
  testIdPrefix,
}: {
  store: StorageFieldsValue;
  onPatch: (updates: Partial<StorageFieldsValue>) => void;
  testIdPrefix: string;
}) {
  const t = useTranslations();
  const hasKerberosValues =
    Boolean(store.kerberos_principal) ||
    Boolean(store.kerberos_keytab_file_path);
  const [kerberosOpen, setKerberosOpen] = useState(hasKerberosValues);

  useEffect(() => {
    if (hasKerberosValues) {
      setKerberosOpen(true);
    }
  }, [hasKerberosValues]);

  useEffect(() => {
    if (store.storage_type !== 'HDFS') {
      setKerberosOpen(false);
    }
  }, [store.storage_type]);

  if (store.storage_type === 'HDFS') {
    const haEnabled = Boolean(store.hdfs_ha_enabled);
    const kerberosEnabled = kerberosOpen || hasKerberosValues;

    return (
      <div className='space-y-2.5' data-testid={`${testIdPrefix}-hdfs-fields`}>
        <Checkbox
          data-testid={`${testIdPrefix}-hdfs-ha`}
          checked={haEnabled}
          onCheckedChange={(checked) =>
            onPatch({hdfs_ha_enabled: checked === true})
          }
          label={t('installer.hdfsHAMode')}
        />

        {!haEnabled ? (
          <div className='grid grid-cols-2 gap-2.5'>
            <Input
              data-testid={`${testIdPrefix}-hdfs-host`}
              label={t('installer.hdfsNameNodeHost')}
              value={store.hdfs_namenode_host || ''}
              onChange={(e) => onPatch({hdfs_namenode_host: e.target.value})}
              placeholder='namenode.example.com'
              className='font-mono text-xs'
            />
            <Input
              data-testid={`${testIdPrefix}-hdfs-port`}
              label={t('installer.hdfsNameNodePort')}
              type='number'
              value={store.hdfs_namenode_port || ''}
              onChange={(e) =>
                onPatch({hdfs_namenode_port: parseInt(e.target.value, 10) || 0})
              }
              placeholder='8020'
              className='font-mono text-xs tabular-nums'
            />
          </div>
        ) : (
          <div className='space-y-2.5'>
            <div className='grid grid-cols-2 gap-2.5'>
              <Input
                data-testid={`${testIdPrefix}-hdfs-nameservices`}
                label={t('installer.hdfsNameServices')}
                value={store.hdfs_name_services || ''}
                onChange={(e) => onPatch({hdfs_name_services: e.target.value})}
                placeholder='mycluster'
                className='font-mono text-xs'
              />
              <Input
                data-testid={`${testIdPrefix}-hdfs-ha-namenodes`}
                label={t('installer.hdfsHANamenodes')}
                value={store.hdfs_ha_namenodes || ''}
                onChange={(e) => onPatch({hdfs_ha_namenodes: e.target.value})}
                placeholder='nn1,nn2'
                className='font-mono text-xs'
              />
            </div>
            <div className='grid grid-cols-2 gap-2.5'>
              <Input
                data-testid={`${testIdPrefix}-hdfs-rpc-1`}
                label={t('installer.hdfsNamenodeRPCAddress1')}
                value={store.hdfs_namenode_rpc_address_1 || ''}
                onChange={(e) =>
                  onPatch({hdfs_namenode_rpc_address_1: e.target.value})
                }
                placeholder='nn1-host:8020'
                className='font-mono text-xs'
              />
              <Input
                data-testid={`${testIdPrefix}-hdfs-rpc-2`}
                label={t('installer.hdfsNamenodeRPCAddress2')}
                value={store.hdfs_namenode_rpc_address_2 || ''}
                onChange={(e) =>
                  onPatch({hdfs_namenode_rpc_address_2: e.target.value})
                }
                placeholder='nn2-host:8020'
                className='font-mono text-xs'
              />
            </div>
          </div>
        )}

        <Input
          data-testid={`${testIdPrefix}-hdfs-site-path`}
          label={t('installer.hdfsSitePath')}
          value={store.hdfs_site_path || ''}
          onChange={(e) => onPatch({hdfs_site_path: e.target.value})}
          placeholder='/etc/hadoop/conf/hdfs-site.xml'
          className='font-mono text-xs'
        />

        <Checkbox
          checked={kerberosEnabled}
          onCheckedChange={(checked) => {
            if (checked === true) {
              setKerberosOpen(true);
              onPatch({
                kerberos_principal: store.kerberos_principal || '',
                kerberos_keytab_file_path: store.kerberos_keytab_file_path || '',
              });
              return;
            }
            setKerberosOpen(false);
            onPatch({
              kerberos_principal: '',
              kerberos_keytab_file_path: '',
            });
          }}
          label={t('installer.hdfsKerberos')}
        />

        {kerberosEnabled ? (
          <div className='grid grid-cols-2 gap-2.5'>
            <Input
              label={t('installer.kerberosPrincipal')}
              value={store.kerberos_principal || ''}
              onChange={(e) => onPatch({kerberos_principal: e.target.value})}
              placeholder='hdfs/namenode@EXAMPLE.COM'
              className='font-mono text-xs'
            />
            <Input
              label={t('installer.kerberosKeytabPath')}
              value={store.kerberos_keytab_file_path || ''}
              onChange={(e) =>
                onPatch({kerberos_keytab_file_path: e.target.value})
              }
              placeholder='/etc/security/keytabs/hdfs.keytab'
              className='font-mono text-xs'
            />
          </div>
        ) : null}
      </div>
    );
  }

  if (store.storage_type === 'OSS') {
    return (
      <div className='grid grid-cols-2 gap-2.5'>
        <Input
          label={t('installer.endpoint')}
          value={store.storage_endpoint || ''}
          onChange={(e) => onPatch({storage_endpoint: e.target.value})}
          placeholder='oss-cn-hangzhou.aliyuncs.com'
          className='font-mono text-xs'
        />
        <Input
          label={t('installer.bucket')}
          value={store.storage_bucket || ''}
          onChange={(e) => onPatch({storage_bucket: e.target.value})}
          placeholder='your-bucket'
          className='font-mono text-xs'
        />
        <Input
          label='fs.oss.accessKeyId'
          type='password'
          value={store.storage_access_key || ''}
          onChange={(e) => onPatch({storage_access_key: e.target.value})}
          className='font-mono text-xs'
        />
        <Input
          label='fs.oss.accessKeySecret'
          type='password'
          value={store.storage_secret_key || ''}
          onChange={(e) => onPatch({storage_secret_key: e.target.value})}
          className='font-mono text-xs'
        />
      </div>
    );
  }

  if (store.storage_type === 'S3') {
    const provider =
      store.s3_credentials_provider ||
      'org.apache.hadoop.fs.s3a.SimpleAWSCredentialsProvider';
    const instanceProfile =
      provider === 'org.apache.hadoop.fs.s3a.InstanceProfileCredentialsProvider';
    return (
      <div className='space-y-2.5'>
        <div className='space-y-1'>
          <span className='block text-xs font-medium text-foreground'>
            {t('installer.s3CredentialsProvider')}
          </span>
          <SegmentedControl
            label={t('installer.s3CredentialsProvider')}
            value={provider}
            onValueChange={(value) => onPatch({s3_credentials_provider: value})}
            options={[
              {
                value: 'org.apache.hadoop.fs.s3a.SimpleAWSCredentialsProvider',
                label: t('installer.s3ProviderSimple'),
              },
              {
                value: 'org.apache.hadoop.fs.s3a.InstanceProfileCredentialsProvider',
                label: t('installer.s3ProviderInstance'),
              },
            ]}
          />
        </div>
        <div className='grid grid-cols-2 gap-2.5'>
          <Input
            label={t('installer.bucket')}
            value={store.storage_bucket || ''}
            onChange={(e) => onPatch({storage_bucket: e.target.value})}
            placeholder='s3a://bucket'
            className='font-mono text-xs'
          />
          <Input
            label={t('installer.endpoint')}
            value={store.storage_endpoint || ''}
            onChange={(e) => onPatch({storage_endpoint: e.target.value})}
            placeholder='http://127.0.0.1:9000'
            className='font-mono text-xs'
          />
        </div>
        <S3PathStyleField
          value={
            store.s3_path_style_access === true
              ? 'path'
              : store.s3_path_style_access === false
                ? 'virtual'
                : 'auto'
          }
          onChange={(value: S3PathStyleChoice) =>
            onPatch({
              s3_path_style_access:
                value === 'auto' ? undefined : value === 'path',
            })
          }
          testIdPrefix={`${testIdPrefix}-s3-path`}
        />
        {!instanceProfile ? (
          <div className='grid grid-cols-2 gap-2.5'>
            <Input
              label='fs.s3a.access.key'
              type='password'
              value={store.storage_access_key || ''}
              onChange={(e) => onPatch({storage_access_key: e.target.value})}
              className='font-mono text-xs'
            />
            <Input
              label='fs.s3a.secret.key'
              type='password'
              value={store.storage_secret_key || ''}
              onChange={(e) => onPatch({storage_secret_key: e.target.value})}
              className='font-mono text-xs'
            />
          </div>
        ) : null}
      </div>
    );
  }

  return null;
}

export interface RuntimeStorageSectionsProps {
  checkpoint: CheckpointConfig;
  imap: IMAPConfig;
  onChangeCheckpoint: (next: CheckpointConfig) => void;
  onChangeImap: (next: IMAPConfig) => void;
  onApplyCheckpointToImap: () => void;
  showLocalFileWarning: boolean;
  clusterVersion?: string;
  localFileWarningText?: string;
  checkpointTestIdPrefix?: string;
  imapTestIdPrefix?: string;
}

export function RuntimeStorageSections({
  checkpoint,
  imap,
  onChangeCheckpoint,
  onChangeImap,
  onApplyCheckpointToImap,
  showLocalFileWarning,
  clusterVersion,
  localFileWarningText,
  checkpointTestIdPrefix = 'cluster-wizard-checkpoint',
  imapTestIdPrefix = 'cluster-wizard-imap',
}: RuntimeStorageSectionsProps) {
  const t = useTranslations();
  const imapExternalEnabled = imap.storage_type !== 'DISABLED';

  const storageTypeLabel = (value: string) =>
    value === 'LOCAL_FILE'
      ? t('installer.runtimeStorage.localFile')
      : value === 'OSS'
        ? 'Aliyun OSS'
        : value === 'S3'
          ? 'AWS S3'
          : value;

  const warningCopy =
    localFileWarningText || t('installer.runtimeStorage.checkpointLocalWarning');
  const defaultImapIds = imapTestIdPrefix === 'cluster-wizard-imap';
  const imapToggleId = defaultImapIds
    ? 'imap-external-toggle'
    : `${imapTestIdPrefix}-external-toggle`;
  const applyCheckpointTestId = defaultImapIds
    ? 'cluster-wizard-apply-checkpoint-to-imap'
    : `${imapTestIdPrefix}-sync-from-checkpoint`;

  const handleImapExternalToggle = (enabled: boolean) => {
    if (!enabled) {
      onChangeImap({...imap, storage_type: 'DISABLED'});
      return;
    }
    onChangeImap({
      ...imap,
      storage_type:
        imap.storage_type === 'DISABLED'
          ? DEFAULT_IMAP_STORAGE
          : imap.storage_type,
      namespace: imap.namespace || '/opt/seatunnel/imap/',
    });
  };

  return (
    <>
      <section
        className='space-y-3 border-t-[0.5px] border-border/80 py-4'
        data-testid={`${checkpointTestIdPrefix}-editor`}
      >
        <h3 className='flex items-center gap-1.5 text-xs font-semibold text-foreground'>
          <Database className='h-3.5 w-3.5 text-muted-foreground' />
          {t('installer.checkpointConfig')}
        </h3>

        {showLocalFileWarning && checkpoint.storage_type === 'LOCAL_FILE' ? (
          <Alert
            tone='warning'
            title={warningCopy}
            data-testid={`${checkpointTestIdPrefix}-localfile-warning`}
          />
        ) : null}

        <div className='space-y-2'>
          <div className='flex items-center gap-2'>
            <span className='text-xs font-medium text-foreground'>
              {t('installer.storageType')}
            </span>
            {checkpoint.storage_type !== 'LOCAL_FILE' ? (
              <HelpPopover
                label={t('installer.storageType')}
                content={t('installer.runtimeStorage.remoteStorageInstallHint')}
                data-testid={`${checkpointTestIdPrefix}-remote-hint`}
              />
            ) : null}
          </div>
          <SegmentedControl
            label={t('installer.storageType')}
            value={checkpoint.storage_type}
            onValueChange={(value) =>
              onChangeCheckpoint({
                ...checkpoint,
                storage_type: value as CheckpointStorageType,
              })
            }
            options={REMOTE_STORAGE_OPTIONS.map((value) => ({
              value,
              label: storageTypeLabel(value),
            }))}
          />
        </div>

        <Input
          label={t('installer.namespace')}
          value={checkpoint.namespace}
          onChange={(e) =>
            onChangeCheckpoint({...checkpoint, namespace: e.target.value})
          }
          placeholder={
            checkpoint.storage_type === 'LOCAL_FILE'
              ? '/opt/seatunnel/checkpoint/'
              : '/seatunnel/checkpoint/'
          }
          className='font-mono text-xs'
        />

        {checkpoint.storage_type !== 'LOCAL_FILE' ? (
          <div className='space-y-2 border-t-[0.5px] border-border/80 pt-2'>
            <RemoteStorageFields
              store={checkpoint}
              onPatch={(updates) =>
                onChangeCheckpoint({...checkpoint, ...updates} as CheckpointConfig)
              }
              testIdPrefix={checkpointTestIdPrefix}
            />
          </div>
        ) : null}
      </section>

      <section
        className='space-y-3 border-t-[0.5px] border-border/80 py-4'
        data-testid={`${imapTestIdPrefix}-editor`}
      >
        <div className='flex items-center justify-between gap-3'>
          <div className='flex min-w-0 items-center gap-2'>
            <h3 className='flex items-center gap-1.5 text-xs font-semibold text-foreground'>
              <Database className='h-3.5 w-3.5 text-muted-foreground' />
              {t('installer.runtimeStorage.imapTitle')}
            </h3>
            <HelpPopover
              label={t('installer.runtimeStorage.imapTitle')}
              content={t('installer.runtimeStorage.imapGuidanceMeta')}
              data-testid={`${imapTestIdPrefix}-hint`}
            />
            <span className='hidden text-[11px] text-muted-foreground sm:inline'>
              ({t('installer.runtimeStorage.imapSubtitle')})
            </span>
          </div>
          <div className='flex shrink-0 items-center gap-2.5'>
            {imapExternalEnabled ? (
              <SoftChip tone='emerald'>
                {t('installer.runtimeStorage.imapExternalOn')}
              </SoftChip>
            ) : (
              <NeutralChip>
                {t('installer.runtimeStorage.imapInMemory')}
              </NeutralChip>
            )}
            <Checkbox
              id={imapToggleId}
              checked={imapExternalEnabled}
              onCheckedChange={(checked) =>
                handleImapExternalToggle(checked === true)
              }
              label={t('installer.runtimeStorage.imapEnableLabel')}
            />
          </div>
        </div>

        {!imapExternalEnabled ? (
          <Alert
            tone='info'
            title={t('installer.runtimeStorage.imapInMemoryTitle')}
          >
            <span data-testid={`${imapTestIdPrefix}-suggestion`}>
              {t('installer.runtimeStorage.imapStreamingSuggestion')}
            </span>
          </Alert>
        ) : (
          <>
            <Alert
              tone='info'
              title={t('installer.runtimeStorage.imapExternalOn')}
            >
              <div className='flex flex-wrap items-center justify-between gap-3'>
                <span data-testid={`${imapTestIdPrefix}-suggestion`}>
                  {t('installer.runtimeStorage.imapBatchSuggestion')}
                </span>
                <Button
                  type='button'
                  variant='secondary'
                  size='sm'
                  onClick={onApplyCheckpointToImap}
                  data-testid={applyCheckpointTestId}
                >
                  <Copy className='size-3.5' aria-hidden />
                  {t('installer.runtimeStorage.applyToImap')}
                </Button>
              </div>
            </Alert>

            {showLocalFileWarning && imap.storage_type === 'LOCAL_FILE' ? (
              <Alert
                tone='warning'
                title={warningCopy}
                data-testid={`${imapTestIdPrefix}-localfile-warning`}
              />
            ) : null}

            {needsImapCheckpointMonitorWorkaround(clusterVersion) ? (
              <div data-testid={`${imapTestIdPrefix}-2313-workaround`}>
                <Alert
                  tone='warning'
                  title={t('cluster.runtimeStorage.imapCheckpointMonitorWorkaroundNotice')}
                />
              </div>
            ) : null}

            <div className='space-y-2'>
              <div className='flex items-center gap-2'>
                <span className='text-xs font-medium text-foreground'>
                  {t('installer.storageType')}
                </span>
                {imap.storage_type !== 'LOCAL_FILE' ? (
                  <HelpPopover
                    label={t('installer.storageType')}
                    content={t('installer.runtimeStorage.remoteStorageInstallHint')}
                    data-testid={`${imapTestIdPrefix}-remote-hint`}
                  />
                ) : null}
              </div>
              <SegmentedControl
                label={t('installer.storageType')}
                value={imap.storage_type}
                onValueChange={(value) =>
                  onChangeImap({
                    ...imap,
                    storage_type: value as IMAPStorageType,
                  })
                }
                options={REMOTE_STORAGE_OPTIONS.map((value) => ({
                  value,
                  label: storageTypeLabel(value),
                }))}
              />
            </div>

            <Input
              label={t('installer.namespace')}
              value={imap.namespace}
              onChange={(e) => onChangeImap({...imap, namespace: e.target.value})}
              placeholder={
                imap.storage_type === 'LOCAL_FILE'
                  ? '/opt/seatunnel/imap/'
                  : '/seatunnel/imap/'
              }
              className='font-mono text-xs'
            />

            {imap.storage_type !== 'LOCAL_FILE' &&
            imap.storage_type !== 'DISABLED' ? (
              <div className='space-y-2 border-t-[0.5px] border-border/80 pt-2'>
                <RemoteStorageFields
                  store={imap}
                  onPatch={(updates) =>
                    onChangeImap({...imap, ...updates} as IMAPConfig)
                  }
                  testIdPrefix={imapTestIdPrefix}
                />
              </div>
            ) : null}
          </>
        )}
      </section>
    </>
  );
}
