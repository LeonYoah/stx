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

import {useEffect, useRef, useState} from 'react';
import {useTranslations} from 'next-intl';
import {Alert as ArcAlert} from '@/components/arc/alert/alert';
import {Button} from '@/components/arc/button/button';
import {Checkbox} from '@/components/arc/checkbox/checkbox';
import {Input} from '@/components/arc/input/input';
import {Select} from '@/components/arc/select/select';
import {Switch} from '@/components/arc/switch/switch';
import {toast} from '@/lib/toast';
import {needsImapCheckpointMonitorWorkaround} from '@/lib/seatunnel-version';
import services from '@/lib/services';
import {S3PathStyleField, type S3PathStyleChoice} from '@/components/common/cluster/S3PathStyleField';
import {EnvironmentBadge} from '@/components/common/cluster/ClusterEnvironment';
import {ConfirmDialog} from '@/components/common/layout';
import {isProduction} from '@/components/common/sync/environment';
import type {RuntimeStorageSpec} from '@/lib/services/cluster/types';

interface RuntimeStorageEditorProps {
  clusterId: number;
  clusterName?: string;
  clusterEnvironment?: string;
  clusterVersion?: string;
  kind: 'checkpoint' | 'imap';
  spec?: RuntimeStorageSpec;
  readOnly?: boolean;
  onApplied?: () => void;
}

const STORAGE_TYPE_OPTIONS = [
  {value: 'LOCAL_FILE', label: 'LOCAL_FILE'},
  {value: 'HDFS', label: 'HDFS'},
  {value: 'OSS', label: 'OSS'},
  {value: 'S3', label: 'S3'},
];
const S3_SIMPLE = 'org.apache.hadoop.fs.s3a.SimpleAWSCredentialsProvider';
const S3_INSTANCE = 'org.apache.hadoop.fs.s3a.InstanceProfileCredentialsProvider';

export function RuntimeStorageEditor({
  clusterId,
  clusterName,
  clusterEnvironment,
  clusterVersion,
  kind,
  spec,
  readOnly = false,
  onApplied,
}: RuntimeStorageEditorProps) {
  const t = useTranslations();
  const isProd = isProduction({environment: clusterEnvironment});
  const displayClusterName = clusterName || `#${clusterId}`;
  const [prodConfirmOpen, setProdConfirmOpen] = useState(false);
  const [enabled, setEnabled] = useState(true);
  const [storageType, setStorageType] = useState('LOCAL_FILE');
  const [namespace, setNamespace] = useState('');
  const [endpoint, setEndpoint] = useState('');
  const [bucket, setBucket] = useState('');
  const [accessKey, setAccessKey] = useState('');
  const [secretKey, setSecretKey] = useState('');
  const [haEnabled, setHaEnabled] = useState(false);
  const [nameNodeHost, setNameNodeHost] = useState('');
  const [nameNodePort, setNameNodePort] = useState('8020');
  const [nameServices, setNameServices] = useState('');
  const [haNamenodes, setHaNamenodes] = useState('nn1,nn2');
  const [rpc1, setRpc1] = useState('');
  const [rpc2, setRpc2] = useState('');
  const [failoverProxyProvider, setFailoverProxyProvider] = useState('');
  const [kerberos, setKerberos] = useState(false);
  const [principal, setPrincipal] = useState('');
  const [keytab, setKeytab] = useState('');
  const [hdfsSitePath, setHdfsSitePath] = useState('');
  const [disableCache, setDisableCache] = useState<boolean | undefined>(
    undefined,
  );
  const [s3Provider, setS3Provider] = useState(S3_SIMPLE);
  const [s3PathStyle, setS3PathStyle] = useState<S3PathStyleChoice>('auto');
  const [s3SSLEnabled, setS3SSLEnabled] = useState<boolean | undefined>(undefined);
  const [saving, setSaving] = useState(false);
  const [notice, setNotice] = useState('');
  const [error, setError] = useState('');
  const preserveNoticeRef = useRef(false);
  const prevKindRef = useRef(kind);
  const prevSpecKerberosRef = useRef(
    Boolean(spec?.kerberos_principal || spec?.kerberos_keytab_file_path),
  );

  useEffect(() => {
    const kindChanged = prevKindRef.current !== kind;
    prevKindRef.current = kind;
    const nextSpecKerberos = Boolean(
      spec?.kerberos_principal || spec?.kerberos_keytab_file_path,
    );
    const specKerberosChanged = prevSpecKerberosRef.current !== nextSpecKerberos;
    prevSpecKerberosRef.current = nextSpecKerberos;

    const type = (
      spec?.storage_type ||
      (kind === 'imap' && spec && !spec.enabled ? 'DISABLED' : 'LOCAL_FILE')
    ).toUpperCase();
    setEnabled(
      kind === 'checkpoint' ? true : Boolean(spec?.enabled ?? type !== 'DISABLED'),
    );
    setStorageType(type === 'DISABLED' ? 'LOCAL_FILE' : type);
    setNamespace(spec?.namespace || '');
    setEndpoint(spec?.endpoint || '');
    setBucket(spec?.bucket || '');
    setAccessKey('');
    setSecretKey('');
    setHaEnabled(Boolean(spec?.hdfs_ha_enabled));
    setNameNodeHost(spec?.hdfs_namenode_host || '');
    setNameNodePort(
      spec?.hdfs_namenode_port ? String(spec.hdfs_namenode_port) : '8020',
    );
    setNameServices(spec?.hdfs_name_services || '');
    setHaNamenodes(spec?.hdfs_ha_namenodes || 'nn1,nn2');
    setRpc1(spec?.hdfs_namenode_rpc_address_1 || '');
    setRpc2(spec?.hdfs_namenode_rpc_address_2 || '');
    setFailoverProxyProvider(spec?.hdfs_failover_proxy_provider || '');
    setKerberos((prev) => {
      if (nextSpecKerberos) {
        return true;
      }
      if (kindChanged || specKerberosChanged) {
        return false;
      }
      return prev;
    });
    setPrincipal(spec?.kerberos_principal || '');
    setKeytab(spec?.kerberos_keytab_file_path || '');
    setHdfsSitePath(spec?.hdfs_site_path || '');
    setDisableCache(spec?.disable_cache);
    setS3Provider(spec?.s3_credentials_provider || S3_SIMPLE);
    setS3PathStyle(
      spec?.s3_path_style_access === true
        ? 'path'
        : spec?.s3_path_style_access === false
          ? 'virtual'
          : 'auto',
    );
    setS3SSLEnabled(spec?.s3_ssl_enabled);
    if (preserveNoticeRef.current) {
      preserveNoticeRef.current = false;
    } else {
      setNotice('');
    }
    setError('');
  }, [kind, spec]);

  useEffect(() => {
    preserveNoticeRef.current = false;
    setNotice('');
    setError('');
  }, [kind]);

  const executeSave = async () => {
    if (readOnly) {
      return;
    }
    setSaving(true);
    setError('');
    setNotice('');
    const endpointScheme = endpoint.trim().toLowerCase();
    const effectiveS3SSLEnabled = endpointScheme.startsWith('http://')
      ? false
      : endpointScheme.startsWith('https://')
        ? true
        : s3SSLEnabled;
    const result = await services.cluster.applyRuntimeStorageSafe(
      clusterId,
      kind,
      {
        enabled: kind === 'imap' ? enabled : true,
        storage_type: kind === 'imap' && !enabled ? 'DISABLED' : storageType,
        namespace,
        endpoint:
          storageType === 'OSS' || storageType === 'S3' ? endpoint : undefined,
        bucket:
          storageType === 'OSS' || storageType === 'S3' ? bucket : undefined,
        access_key: accessKey,
        secret_key: secretKey,
        hdfs_namenode_host:
          storageType === 'HDFS' && !haEnabled ? nameNodeHost : undefined,
        hdfs_namenode_port:
          storageType === 'HDFS' && !haEnabled
            ? Number(nameNodePort) || 0
            : undefined,
        hdfs_ha_enabled: storageType === 'HDFS' ? haEnabled : undefined,
        hdfs_name_services:
          storageType === 'HDFS' && haEnabled ? nameServices : undefined,
        hdfs_ha_namenodes:
          storageType === 'HDFS' && haEnabled ? haNamenodes : undefined,
        hdfs_namenode_rpc_address_1:
          storageType === 'HDFS' && haEnabled ? rpc1 : undefined,
        hdfs_namenode_rpc_address_2:
          storageType === 'HDFS' && haEnabled ? rpc2 : undefined,
        hdfs_failover_proxy_provider:
          storageType === 'HDFS' && haEnabled
            ? failoverProxyProvider
            : undefined,
        kerberos_principal:
          storageType === 'HDFS' && kerberos ? principal : undefined,
        kerberos_keytab_file_path:
          storageType === 'HDFS' && kerberos ? keytab : undefined,
        hdfs_site_path: storageType === 'HDFS' ? hdfsSitePath : undefined,
        disable_cache: storageType === 'HDFS' ? disableCache : undefined,
        s3_credentials_provider:
          storageType === 'S3' ? s3Provider : undefined,
        s3_path_style_access:
          storageType === 'S3' && s3PathStyle !== 'auto'
            ? s3PathStyle === 'path'
            : undefined,
        s3_ssl_enabled: storageType === 'S3' ? effectiveS3SSLEnabled : undefined,
      },
    );
    setSaving(false);
    if (!result.success || !result.data) {
      const msg = result.error || t('cluster.runtimeStorage.saveFailed');
      setError(msg);
      toast.error(msg);
      return;
    }
    if (!result.data.saved) {
      const hostMessage = result.data.validation?.hosts?.find(
        (host) => !host.success,
      )?.message;
      const msg =
        hostMessage ||
        result.data.message ||
        t('cluster.runtimeStorage.testFailed');
      setError(msg);
      toast.error(msg);
      return;
    }
    const versions = (result.data.versions || [])
      .map((item) => `${item.config_type} v${item.version}`)
      .join(', ');
    const successMessage = t('cluster.runtimeStorage.savedRestart', {
      versions: versions || '-',
    });
    preserveNoticeRef.current = true;
    setNotice(successMessage);
    toast.success(successMessage);
    setAccessKey('');
    setSecretKey('');
    onApplied?.();
  };

  const handleSave = () => {
    if (readOnly) {
      return;
    }
    if (isProd) {
      setProdConfirmOpen(true);
      return;
    }
    void executeSave();
  };

  const handleConfirmProdSave = async () => {
    await executeSave();
    setProdConfirmOpen(false);
  };

  const isDisablingImap = kind === 'imap' && !enabled;

  return (
    <fieldset disabled={readOnly} className='space-y-4' data-testid={`runtime-storage-${kind}-editor`}>
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <div>
          <div className='flex flex-wrap items-center gap-2 text-sm font-semibold text-foreground'>
            <span>{t('cluster.runtimeStorage.editTitle')}</span>
            {clusterEnvironment !== undefined ? (
              <EnvironmentBadge environment={clusterEnvironment} />
            ) : null}
          </div>
          <p className='text-xs text-muted-foreground'>
            {t('cluster.runtimeStorage.editHint')}
          </p>
        </div>
        {kind === 'imap' ? (
          <Switch
            id={`${kind}-enabled`}
            data-testid={`runtime-storage-${kind}-enabled`}
            label={t('cluster.runtimeStorage.enabled')}
            checked={enabled}
            onCheckedChange={setEnabled}
          />
        ) : null}
      </div>

      {kind === 'imap' &&
      enabled &&
      needsImapCheckpointMonitorWorkaround(clusterVersion) ? (
        <div data-testid='runtime-storage-imap-2313-workaround'>
          <ArcAlert
            tone='warning'
            title={t(
              'cluster.runtimeStorage.imapCheckpointMonitorWorkaroundNotice',
            )}
          />
        </div>
      ) : null}

      {kind === 'checkpoint' || enabled ? (
        <div className='grid gap-4 md:grid-cols-2'>
          <Select
            label={t('cluster.runtimeStorage.storageType')}
            data-testid={`runtime-storage-${kind}-storage-type`}
            value={storageType}
            onValueChange={setStorageType}
            options={STORAGE_TYPE_OPTIONS}
          />
          <Input
            label={t('cluster.runtimeStorage.path')}
            data-testid={`runtime-storage-${kind}-namespace`}
            value={namespace}
            onChange={(event) => setNamespace(event.target.value)}
            className='font-mono text-xs'
          />

          {storageType === 'HDFS' ? (
            <div className='space-y-3 md:col-span-2'>
              <Checkbox
                data-testid={`runtime-storage-${kind}-hdfs-ha`}
                label={t('installer.hdfsHAMode')}
                checked={haEnabled}
                onCheckedChange={(checked) => setHaEnabled(checked === true)}
              />
              {!haEnabled ? (
                <div className='grid gap-4 md:grid-cols-2'>
                  <Field
                    label={t('installer.hdfsNameNodeHost')}
                    testId={`runtime-storage-${kind}-hdfs-host`}
                    value={nameNodeHost}
                    onChange={setNameNodeHost}
                    placeholder='namenode.example.com'
                  />
                  <Field
                    label={t('installer.hdfsNameNodePort')}
                    testId={`runtime-storage-${kind}-hdfs-port`}
                    value={nameNodePort}
                    onChange={setNameNodePort}
                    placeholder='8020'
                  />
                </div>
              ) : (
                <div className='grid gap-4 md:grid-cols-2'>
                  <Field
                    label={t('installer.hdfsNameServices')}
                    testId={`runtime-storage-${kind}-hdfs-nameservices`}
                    value={nameServices}
                    onChange={setNameServices}
                    placeholder='usdp-bing'
                  />
                  <Field
                    label={t('installer.hdfsHANamenodes')}
                    testId={`runtime-storage-${kind}-hdfs-ha-namenodes`}
                    value={haNamenodes}
                    onChange={setHaNamenodes}
                    placeholder='nn1,nn2'
                  />
                  <Field
                    label={t('installer.hdfsNamenodeRPCAddress1')}
                    testId={`runtime-storage-${kind}-hdfs-rpc-1`}
                    value={rpc1}
                    onChange={setRpc1}
                    placeholder='nn1-host:8020'
                  />
                  <Field
                    label={t('installer.hdfsNamenodeRPCAddress2')}
                    testId={`runtime-storage-${kind}-hdfs-rpc-2`}
                    value={rpc2}
                    onChange={setRpc2}
                    placeholder='nn2-host:8020'
                  />
                  <div className='md:col-span-2'>
                    <Field
                      label={t('installer.hdfsFailoverProxyProvider')}
                      testId={`runtime-storage-${kind}-hdfs-failover-provider`}
                      value={failoverProxyProvider}
                      onChange={setFailoverProxyProvider}
                      placeholder='org.apache.hadoop.hdfs.server.namenode.ha.ConfiguredFailoverProxyProvider'
                    />
                  </div>
                </div>
              )}
              <Checkbox
                data-testid={`runtime-storage-${kind}-hdfs-kerberos`}
                label={t('installer.hdfsKerberos')}
                checked={kerberos}
                onCheckedChange={(checked) => {
                  const next = checked === true;
                  setKerberos(next);
                  if (!next) {
                    setPrincipal('');
                    setKeytab('');
                  }
                }}
              />
              {kerberos ? (
                <div className='grid gap-4 md:grid-cols-2'>
                  <Field
                    label={t('installer.kerberosPrincipal')}
                    testId={`runtime-storage-${kind}-hdfs-principal`}
                    value={principal}
                    onChange={setPrincipal}
                    placeholder='hdfs/nn@EXAMPLE.COM'
                  />
                  <Field
                    label={t('installer.kerberosKeytabPath')}
                    testId={`runtime-storage-${kind}-hdfs-keytab`}
                    value={keytab}
                    onChange={setKeytab}
                    placeholder='/etc/security/keytabs/hdfs.keytab'
                  />
                </div>
              ) : null}
              <Field
                label={t('installer.hdfsSitePath')}
                testId={`runtime-storage-${kind}-hdfs-site-path`}
                value={hdfsSitePath}
                onChange={setHdfsSitePath}
                placeholder='/etc/hadoop/conf/hdfs-site.xml'
              />
              <Checkbox
                data-testid={`runtime-storage-${kind}-hdfs-disable-cache`}
                label={t('installer.disableCache')}
                checked={Boolean(disableCache)}
                onCheckedChange={(checked) =>
                  setDisableCache(
                    checked === true
                      ? true
                      : disableCache !== undefined
                        ? false
                        : undefined,
                  )
                }
              />
            </div>
          ) : null}

          {storageType === 'OSS' ? (
            <>
              <Field
                label={t('installer.endpoint')}
                testId={`runtime-storage-${kind}-oss-endpoint`}
                value={endpoint}
                onChange={setEndpoint}
                placeholder='oss-cn-hangzhou.aliyuncs.com'
              />
              <Field
                label={t('installer.bucket')}
                testId={`runtime-storage-${kind}-oss-bucket`}
                value={bucket}
                onChange={setBucket}
                placeholder='your-bucket'
              />
              <Field
                label='fs.oss.accessKeyId'
                testId={`runtime-storage-${kind}-oss-access-key`}
                value={accessKey}
                onChange={setAccessKey}
                placeholder={t('cluster.runtimeStorage.keepSecret')}
                secret
              />
              <Field
                label='fs.oss.accessKeySecret'
                testId={`runtime-storage-${kind}-oss-secret-key`}
                value={secretKey}
                onChange={setSecretKey}
                placeholder={t('cluster.runtimeStorage.keepSecret')}
                secret
              />
            </>
          ) : null}

          {storageType === 'S3' ? (
            <>
              <Select
                label={t('installer.s3CredentialsProvider')}
                data-testid={`runtime-storage-${kind}-s3-credentials-provider`}
                value={s3Provider}
                onValueChange={setS3Provider}
                options={[
                  {value: S3_SIMPLE, label: t('installer.s3ProviderSimple')},
                  {value: S3_INSTANCE, label: t('installer.s3ProviderInstance')},
                ]}
              />
              <Field
                label={t('installer.bucket')}
                testId={`runtime-storage-${kind}-s3-bucket`}
                value={bucket}
                onChange={setBucket}
                placeholder='s3a://bucket'
              />
              <Field
                label={t('installer.endpoint')}
                testId={`runtime-storage-${kind}-s3-endpoint`}
                value={endpoint}
                onChange={setEndpoint}
                placeholder='http://127.0.0.1:9000'
              />
              <div className='md:col-span-2'>
                <S3PathStyleField
                  value={s3PathStyle}
                  onChange={setS3PathStyle}
                  testIdPrefix={`runtime-storage-${kind}-s3-path`}
                />
              </div>
              {s3Provider !== S3_INSTANCE ? (
                <>
                  <Field
                    label='fs.s3a.access.key'
                    testId={`runtime-storage-${kind}-s3-access-key`}
                    value={accessKey}
                    onChange={setAccessKey}
                    placeholder={t('cluster.runtimeStorage.keepSecret')}
                    secret
                  />
                  <Field
                    label='fs.s3a.secret.key'
                    testId={`runtime-storage-${kind}-s3-secret-key`}
                    value={secretKey}
                    onChange={setSecretKey}
                    placeholder={t('cluster.runtimeStorage.keepSecret')}
                    secret
                  />
                </>
              ) : null}
            </>
          ) : null}
        </div>
      ) : null}

      {error ? (
        <div data-testid={`runtime-storage-${kind}-error`}>
          <ArcAlert tone='danger' title={error} />
        </div>
      ) : null}
      {notice ? (
        <div data-testid={`runtime-storage-${kind}-notice`}>
          <ArcAlert tone='success' title={notice} />
        </div>
      ) : null}
      {!readOnly ? (
        <div className='flex justify-end'>
          <Button
            type='button'
            size='sm'
            data-testid={`runtime-storage-${kind}-save`}
            onClick={handleSave}
            loading={saving}
          >
            {t('cluster.runtimeStorage.saveAndTest')}
          </Button>
        </div>
      ) : null}

      <ConfirmDialog
        open={prodConfirmOpen}
        onOpenChange={setProdConfirmOpen}
        title={
          isDisablingImap
            ? t('cluster.runtimeStorage.prodConfirmClearTitle')
            : t('cluster.runtimeStorage.prodConfirmSaveTitle')
        }
        description={
          isDisablingImap
            ? t('cluster.runtimeStorage.prodConfirmClearDesc', {
                cluster: displayClusterName,
              })
            : t('cluster.runtimeStorage.prodConfirmSaveDesc', {
                cluster: displayClusterName,
              })
        }
        cancelLabel={t('common.cancel')}
        confirmLabel={t('cluster.runtimeStorage.saveAndTest')}
        confirmVariant={isDisablingImap ? 'danger' : 'primary'}
        loading={saving}
        onConfirm={handleConfirmProdSave}
        dialogTestId={`runtime-storage-${kind}-prod-confirm-dialog`}
        confirmTestId={`runtime-storage-${kind}-prod-confirm-submit`}
      >
        <EnvironmentBadge environment={clusterEnvironment} />
      </ConfirmDialog>
    </fieldset>
  );
}

function Field({
  label,
  testId,
  value,
  onChange,
  placeholder,
  secret,
}: {
  label: string;
  testId?: string;
  value: string;
  onChange: (value: string) => void;
  placeholder?: string;
  secret?: boolean;
}) {
  return (
    <Input
      type={secret ? 'password' : 'text'}
      label={label}
      data-testid={testId}
      value={value}
      onChange={(event) => onChange(event.target.value)}
      placeholder={placeholder}
      className='font-mono text-xs'
    />
  );
}
