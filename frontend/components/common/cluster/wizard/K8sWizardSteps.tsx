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
import {HelpCircle, Layers, Server} from 'lucide-react';
import {Input} from '@/components/arc/input/input';
import {Checkbox} from '@/components/arc/checkbox/checkbox';
import {Button} from '@/components/arc/button/button';
import {Select} from '@/components/arc/select/select';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {RadioCards} from '@/components/arc/radio-cards/radio-cards';
import {Tooltip} from '@/components/arc/tooltip/tooltip';
import {NeutralChip, SoftChip} from '@/components/common/layout';
import {K8sImagePicker} from '@/components/common/k8s/K8sImagePicker';
import {RuntimeAdvancedConfigCard} from '@/components/common/installer/RuntimeAdvancedConfigCard';
import {isValidClusterCode, recommendClusterCode} from '@/lib/cluster-code';
import {deriveProxyContainerMemory} from '@/lib/k8s-proxy-memory';
import apiClient from '@/lib/services/core/api-client';
import type {RuntimeEngineConfig, SeaTunnelVersionCapabilities} from '@/lib/services/installer/types';
import {RuntimeStorageSections, toK8sSessionStoragePayload} from './RuntimeStorageFields';
import type {K8sWizardFormState} from './types';

type Patch = (partial: Partial<K8sWizardFormState>) => void;

interface StepProps {
  form: K8sWizardFormState;
  patch: Patch;
}

const PROXY_HEAP_CHOICES = [
  {value: '512m', label: '512 MB'},
  {value: '1024m', label: '1024 MB'},
  {value: '2048m', label: '2048 MB'},
  {value: '4096m', label: '4096 MB'},
] as const;

export function memoryToMi(input: string): number {
  const match = input.trim().match(/^(\d+(?:\.\d+)?)(Mi|Gi|MB|GB|M|G)?$/i);
  if (!match) {
    return 0;
  }
  const value = parseFloat(match[1]);
  const unit = (match[2] || 'mi').toLowerCase();
  if (unit === 'gi' || unit === 'g' || unit === 'gb') {
    return Math.round(value * 1024);
  }
  if (unit === 'm') {
    return Math.round((value * 1000 * 1000) / 1048576);
  }
  return Math.round(value);
}

export function normalizeK8sMemoryQuantity(input: string, fallbackMB = 2048): string {
  const trimmed = input.trim();
  if (/^\d+(?:\.\d+)?(Mi|Gi)$/i.test(trimmed)) {
    return trimmed;
  }
  const mb = memoryToMi(trimmed);
  return `${mb > 0 ? mb : fallbackMB}Mi`;
}

export function jvmHeapToMi(input: string): number {
  const match = input.trim().match(/^(\d+)(m|g)?$/i);
  if (!match) {
    return 0;
  }
  const value = parseInt(match[1], 10);
  return (match[2] || 'm').toLowerCase() === 'g' ? value * 1024 : value;
}

export function k8sVersionCapabilities(version: string): SeaTunnelVersionCapabilities | null {
  const trimmed = version.trim().replace(/^v/, '');
  const major = parseInt(trimmed.split('.')[0] || '0', 10);
  if (!Number.isFinite(major) || major <= 0) {
    return null;
  }
  const is3x = major >= 3;
  return {
    supports_dynamic_slot: true,
    supports_slot_num: true,
    supports_history_job_expire_minutes: true,
    supports_scheduled_deletion_enable: is3x,
    supports_job_schedule_strategy: is3x,
    supports_slot_allocation_strategy: is3x,
    supports_http_service: true,
    supports_job_log_mode: is3x,
    supports_event_channel: is3x,
    default_event_channel_enabled: is3x,
    default_dynamic_slot: true,
    default_static_slot_num: 4,
    default_history_job_expire_minutes: 1440,
    default_scheduled_deletion_enable: true,
    default_job_schedule_strategy: 'WAIT',
    default_slot_allocation_strategy: 'RANDOM',
    default_http_enabled: true,
    default_job_log_mode: 'mixed',
    min_java_version: is3x ? 11 : 8,
    recommended_java_versions: is3x ? [11, 17] : [8],
    max_recommended_java_version: is3x ? 17 : 8,
    dynamic_slot: true,
  } as SeaTunnelVersionCapabilities;
}

export function K8sBasicContent({form, patch}: StepProps) {
  const t = useTranslations();
  const [codeTouched, setCodeTouched] = useState(Boolean(form.cluster_code));
  const codeInvalid = form.cluster_code.length > 0 && !isValidClusterCode(form.cluster_code);
  return (
    <div className='space-y-4' data-testid='k8s-basic-step'>
      <div className='grid grid-cols-2 gap-4'>
        <Input
          label={t('cluster.name')}
          value={form.name}
          onChange={(e) => {
            const next: Partial<K8sWizardFormState> = {name: e.target.value};
            if (!codeTouched) {
              next.cluster_code = recommendClusterCode(e.target.value);
            }
            patch(next);
          }}
          placeholder='seatunnel-prod'
          data-testid='k8s-name-input'
        />
        <div className='space-y-1.5'>
          <Input
            label={t('cluster.clusterCode')}
            value={form.cluster_code}
            onChange={(e) => {
              setCodeTouched(true);
              patch({cluster_code: e.target.value.toLowerCase().trim()});
            }}
            placeholder={t('common.optional')}
            data-testid='k8s-cluster-code-input'
          />
          {codeInvalid ? (
            <p className='text-xs font-medium text-destructive'>{t('cluster.clusterCodeInvalid')}</p>
          ) : null}
        </div>
      </div>

      <div className='space-y-1.5'>
        <p className='text-sm font-medium'>{t('cluster.k8s.deploymentMode')}</p>
        <RadioCards
          layout='grid'
          value={form.deployment_mode}
          onValueChange={(value) => patch({deployment_mode: value as 'separated' | 'hybrid'})}
          options={[
            {
              value: 'separated',
              label: t('cluster.k8s.modeSeparated'),
              description: t('cluster.k8s.modeSeparatedDesc'),
              icon: <Server className='h-4 w-4' aria-hidden />,
            },
            {
              value: 'hybrid',
              label: t('cluster.k8s.modeHybrid'),
              description: t('cluster.k8s.modeHybridDesc'),
              icon: <Layers className='h-4 w-4' aria-hidden />,
            },
          ]}
        />
      </div>

      <div className='space-y-1.5'>
        <p className='text-sm font-medium'>{t('cluster.k8s.image')}</p>
        <K8sImagePicker
          value={form.image}
          version={form.version}
          onChange={(next) =>
            patch({
              image: next.image,
              version: next.seatunnelVersion,
            })
          }
        />
      </div>

      <Input
        label={t('cluster.descriptionLabel')}
        value={form.description}
        onChange={(e) => patch({description: e.target.value})}
      />
    </div>
  );
}

export function K8sConfigContent({form, patch}: StepProps) {
  const t = useTranslations();
  const proxyMem = deriveProxyContainerMemory(`-Xmx${form.java_proxy_heap}`);

  const applyCheckpointToImap = () => {
    patch({
      imap: {
        ...form.checkpoint,
        namespace: form.imap.namespace || '/tmp/seatunnel/imap/',
      },
    });
  };

  return (
    <div className='space-y-4' data-testid='k8s-config-step'>
      <div className='grid grid-cols-2 gap-4'>
        <Input
          label={t('cluster.k8s.masterHttpPort')}
          type='number'
          value={form.master_http_port}
          onChange={(e) => patch({master_http_port: Number(e.target.value) || 8080})}
          className='font-mono tabular-nums'
          data-testid='k8s-http-port'
        />
        <Input
          label={t('cluster.k8s.hazelcastPort')}
          type='number'
          value={form.hazelcast_port}
          onChange={(e) => patch({hazelcast_port: Number(e.target.value) || 5801})}
          className='font-mono tabular-nums'
          data-testid='k8s-hazelcast-port'
        />
      </div>

      <div className='space-y-2 border-t-[0.5px] border-border/80 pt-3'>
        <div className='flex items-center gap-2 text-sm font-medium' data-testid='k8s-enable-http-locked'>
          <Checkbox checked disabled label={t('cluster.k8s.enableHttp')} />
          <Tooltip content={t('cluster.k8s.enableHttpLockedHint')}>
            <button
              type='button'
              aria-label={t('cluster.k8s.enableHttp')}
              className='inline-flex size-4 items-center justify-center rounded-full text-muted-foreground transition-colors hover:text-foreground'
            >
              <HelpCircle className='size-3.5' aria-hidden />
            </button>
          </Tooltip>
        </div>
        <div className='flex items-center gap-2'>
          <Checkbox
            label={t('cluster.k8s.eventReport')}
            checked={form.event_report_enabled}
            onCheckedChange={(checked) => patch({event_report_enabled: checked === true})}
            data-testid='k8s-event-report-toggle'
          />
          <Tooltip content={t('cluster.k8s.eventReportHint')}>
            <button
              type='button'
              aria-label={t('cluster.k8s.eventReport')}
              className='inline-flex size-4 items-center justify-center rounded-full text-muted-foreground transition-colors hover:text-foreground'
            >
              <HelpCircle className='size-3.5' aria-hidden />
            </button>
          </Tooltip>
        </div>
      </div>

      <div className='space-y-2.5 border-t-[0.5px] border-border/80 pt-3' data-testid='k8s-access-section'>
        <div className='flex flex-wrap items-center gap-1.5'>
          <p className='text-sm font-medium'>{t('cluster.k8s.accessMode')}</p>
          {form.access_mode === 'external' ? (
            <SoftChip tone='blue'>{t('cluster.k8s.proxyNodePortAutoBadge')}</SoftChip>
          ) : null}
          <Tooltip
            content={
              form.access_mode === 'external'
                ? t('host.k8sAccessModeExternalDesc')
                : t('host.k8sAccessModeInClusterDesc')
            }
          >
            <button
              type='button'
              aria-label={t('cluster.k8s.accessMode')}
              className='inline-flex size-4 items-center justify-center rounded-full text-muted-foreground transition-colors hover:text-foreground'
            >
              <HelpCircle className='size-3.5' aria-hidden />
            </button>
          </Tooltip>
        </div>
        <SegmentedControl
          label={t('cluster.k8s.accessMode')}
          value={form.access_mode}
          onValueChange={(value) => {
            patch({
              access_mode: value as K8sWizardFormState['access_mode'],
              java_proxy_mode: 'managed',
            });
          }}
          options={[
            {value: 'in_cluster', label: t('cluster.k8s.accessModeInCluster')},
            {value: 'external', label: t('cluster.k8s.accessModeExternal')},
          ]}
          data-testid='k8s-access-mode'
        />
        {form.access_mode === 'external' ? (
          <div className='grid grid-cols-1 gap-3 sm:grid-cols-2'>
            <Input
              label={t('cluster.k8s.masterNodePort')}
              type='number'
              min={30000}
              max={32767}
              value={form.master_node_port}
              onChange={(e) => patch({master_node_port: e.target.value})}
              placeholder={t('cluster.k8s.proxyNodePortPlaceholder')}
              className='font-mono tabular-nums'
              data-testid='k8s-master-node-port'
            />
            <Input
              label={t('cluster.k8s.externalBaseUrlOverride')}
              value={form.external_base_url}
              placeholder={t('cluster.k8s.externalBaseUrlOverridePlaceholder')}
              onChange={(e) => patch({external_base_url: e.target.value})}
              data-testid='k8s-external-base-url'
            />
          </div>
        ) : null}
      </div>

      <div className='space-y-2.5 border-t-[0.5px] border-border/80 pt-3' data-testid='k8s-proxy-section'>
        <div className='flex flex-wrap items-center gap-1.5'>
          <p className='text-sm font-medium'>{t('cluster.k8s.proxyTitle')}</p>
          <NeutralChip>{t('cluster.k8s.appJavaProxyRequiredBadge')}</NeutralChip>
          {form.access_mode === 'external' ? (
            <SoftChip tone='blue'>{t('cluster.k8s.proxyNodePortAutoBadge')}</SoftChip>
          ) : null}
          <Tooltip content={t('cluster.k8s.appJavaProxyTooltip')}>
            <button
              type='button'
              aria-label={t('cluster.k8s.proxyTitle')}
              className='inline-flex size-4 items-center justify-center rounded-full text-muted-foreground transition-colors hover:text-foreground'
            >
              <HelpCircle className='size-3.5' aria-hidden />
            </button>
          </Tooltip>
        </div>
        <div className='grid grid-cols-1 gap-3 sm:grid-cols-2'>
          <Input
            label={t('cluster.k8s.proxyPort')}
            type='number'
            min={1024}
            max={65535}
            value={form.java_proxy_port}
            onChange={(e) => patch({java_proxy_port: e.target.value})}
            placeholder='18080'
            className='font-mono tabular-nums'
            data-testid='k8s-proxy-port'
          />
          <Select
            label={t('cluster.k8s.proxyHeap')}
            value={form.java_proxy_heap}
            onValueChange={(value) => patch({java_proxy_heap: value})}
            options={[...PROXY_HEAP_CHOICES]}
            data-testid='k8s-proxy-heap'
          />
        </div>
        {form.access_mode === 'external' ? (
          <div className='grid grid-cols-1 gap-3 sm:grid-cols-2'>
            <Input
              label={t('cluster.k8s.proxyNodePort')}
              type='number'
              min={30000}
              max={32767}
              value={form.java_proxy_node_port}
              onChange={(e) => patch({java_proxy_node_port: e.target.value})}
              placeholder={t('cluster.k8s.proxyNodePortPlaceholder')}
              className='font-mono tabular-nums'
              data-testid='k8s-proxy-node-port'
            />
            <Input
              label={t('cluster.k8s.proxyExternalUrlOverride')}
              value={form.java_proxy_external_url}
              onChange={(e) => patch({java_proxy_external_url: e.target.value})}
              placeholder={t('cluster.k8s.proxyExternalUrlOverridePlaceholder')}
              data-testid='k8s-proxy-external-url'
            />
          </div>
        ) : null}
        <p className='text-[11px] text-muted-foreground' data-testid='k8s-proxy-derived-memory'>
          {t('cluster.k8s.proxyDerivedMemory', {
            limit: `${proxyMem.limitMi} MB`,
            request: `${proxyMem.requestMi} MB`,
          })}
        </p>
      </div>

      <RuntimeAdvancedConfigCard
        compact
        defaultCollapsed
        version={form.version}
        capabilities={k8sVersionCapabilities(form.version)}
        runtime={{
          dynamic_slot: form.runtime_dynamic_slot,
          slot_num: parseInt(form.runtime_slot_num, 10) || 0,
          slot_allocation_strategy: (form.runtime_slot_allocation_strategy || 'RANDOM') as RuntimeEngineConfig['slot_allocation_strategy'],
          job_schedule_strategy: (form.runtime_job_schedule_strategy || 'WAIT') as RuntimeEngineConfig['job_schedule_strategy'],
          history_job_expire_minutes: parseInt(form.runtime_history_job_expire_minutes, 10) || 1440,
          scheduled_deletion_enable: form.runtime_scheduled_deletion_enable,
          enable_http: true,
          enable_event_channel: form.event_report_enabled,
          job_log_mode: (form.runtime_job_log_mode || 'mixed') as RuntimeEngineConfig['job_log_mode'],
        }}
        onChange={(updates) => {
          const next: Partial<K8sWizardFormState> = {};
          if (updates.dynamic_slot !== undefined) {
            next.runtime_dynamic_slot = updates.dynamic_slot;
          }
          if (updates.slot_num !== undefined) {
            next.runtime_slot_num = String(updates.slot_num);
          }
          if (updates.slot_allocation_strategy !== undefined) {
            next.runtime_slot_allocation_strategy = updates.slot_allocation_strategy;
          }
          if (updates.job_schedule_strategy !== undefined) {
            next.runtime_job_schedule_strategy = updates.job_schedule_strategy;
          }
          if (updates.history_job_expire_minutes !== undefined) {
            next.runtime_history_job_expire_minutes = String(updates.history_job_expire_minutes);
          }
          if (updates.scheduled_deletion_enable !== undefined) {
            next.runtime_scheduled_deletion_enable = updates.scheduled_deletion_enable;
          }
          if (updates.job_log_mode !== undefined) {
            next.runtime_job_log_mode = updates.job_log_mode;
          }
          patch(next);
        }}
      />

      <RuntimeStorageSections
        checkpoint={form.checkpoint}
        imap={form.imap}
        onChangeCheckpoint={(next) => patch({checkpoint: next})}
        onChangeImap={(next) => patch({imap: next})}
        onApplyCheckpointToImap={applyCheckpointToImap}
        showLocalFileWarning
        localFileWarningText={t('cluster.k8s.localFileWarning')}
        checkpointTestIdPrefix='k8s-checkpoint'
        imapTestIdPrefix='k8s-imap'
      />
    </div>
  );
}

interface K8sPrecheckItem {
  name: string;
  passed: boolean;
  level: string;
  message: string;
}

interface K8sPrecheckResult {
  passed: boolean;
  items: K8sPrecheckItem[];
}

export function K8sPrecheckContent({
  form,
  onResult,
}: {
  form: K8sWizardFormState;
  onResult?: (result: K8sPrecheckResult | null) => void;
}) {
  const t = useTranslations();
  const [result, setResult] = useState<K8sPrecheckResult | null>(null);
  const [running, setRunning] = useState(false);
  const [error, setError] = useState('');

  const run = async () => {
    setRunning(true);
    setError('');
    try {
      const response = await apiClient.post<K8sPrecheckResult>('/clusters/k8s/precheck', {
        host_id: form.host_id,
        namespace: form.namespace,
        cluster_name: form.name,
        cluster_code: form.cluster_code,
        deployment_mode: form.deployment_mode,
        access_mode: form.access_mode,
        version: form.version,
        image: form.image,
        image_pull_secrets: form.image_pull_secrets,
        service_account: form.service_account,
        checkpoint_pvc: form.checkpoint_pvc,
        master_memory: normalizeK8sMemoryQuantity(form.master_memory, 2048),
        worker_memory: normalizeK8sMemoryQuantity(form.worker_memory, 2048),
        hybrid_memory: normalizeK8sMemoryQuantity(form.hybrid_memory, 4096),
        enable_event_channel: form.event_report_enabled,
      });
      setResult(response.data);
      onResult?.(response.data);
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
      onResult?.(null);
    } finally {
      setRunning(false);
    }
  };

  useEffect(() => {
    void run();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  return (
    <div className='space-y-3' data-testid='k8s-precheck-step'>
      <div className='flex items-center justify-between'>
        <p className='text-sm text-muted-foreground'>{t('cluster.k8s.precheckDesc')}</p>
        <Button
          size='sm'
          variant='secondary'
          onClick={() => void run()}
          disabled={running}
          data-testid='k8s-precheck-rerun'
        >
          {running ? t('common.loading') : t('cluster.k8s.precheckRerun')}
        </Button>
      </div>
      {error ? <p className='text-xs text-destructive'>{error}</p> : null}
      <ul className='space-y-1.5'>
        {(result?.items || []).map((item) => (
          <li
            key={item.name}
            className={`rounded-md border px-3 py-2 text-xs ${
              item.passed ? 'border-success/30 bg-success/5' : 'border-destructive/30 bg-destructive/5'
            }`}
            data-testid={`k8s-precheck-item-${item.name}`}
          >
            <span className='font-medium'>{item.name}</span>
            <span className='ml-2 text-muted-foreground'>{item.message}</span>
          </li>
        ))}
      </ul>
      {result && !result.passed ? (
        <p className='text-xs font-medium text-destructive' data-testid='k8s-precheck-blocked'>
          {t('cluster.k8s.precheckBlocked')}
        </p>
      ) : null}
    </div>
  );
}

export function buildK8sCreatePayload(form: K8sWizardFormState): Record<string, unknown> {
  const masterNodePort = parseInt(form.master_node_port, 10);
  const proxyNodePort = parseInt(form.java_proxy_node_port, 10);
  const checkpointPayload = toK8sSessionStoragePayload(form.checkpoint, true);
  const imapPayload = toK8sSessionStoragePayload(
    form.imap,
    form.imap.storage_type !== 'DISABLED',
  );

  return {
    name: form.name,
    cluster_code: form.cluster_code,
    description: form.description,
    version: form.version,
    host_id: form.host_id,
    management_source: 'stx_deployed',
    namespace: form.namespace,
    access_mode: form.access_mode,
    ...(form.access_mode === 'external' &&
    masterNodePort >= 30000 &&
    masterNodePort <= 32767
      ? {master_node_port: masterNodePort}
      : {}),
    ...(form.access_mode === 'external' && form.external_base_url.trim()
      ? {external_base_url: form.external_base_url.trim()}
      : {}),
    image: form.image,
    image_pull_policy: form.image_pull_policy,
    image_pull_secrets: form.image_pull_secrets,
    service_account: form.service_account,
    deployment_mode: form.deployment_mode,
    master_replicas: form.master_replicas,
    worker_replicas: form.worker_replicas,
    hybrid_replicas: form.hybrid_replicas,
    master_http_port: form.master_http_port,
    hazelcast_port: form.hazelcast_port,
    master_cpu: form.master_cpu,
    master_memory: normalizeK8sMemoryQuantity(form.master_memory, 2048),
    worker_cpu: form.worker_cpu,
    worker_memory: normalizeK8sMemoryQuantity(form.worker_memory, 2048),
    hybrid_cpu: form.hybrid_cpu,
    hybrid_memory: normalizeK8sMemoryQuantity(form.hybrid_memory, 4096),
    checkpoint_pvc: form.checkpoint_pvc,
    data_storage_class: form.data_storage_class,
    data_size: form.data_size,
    java_proxy_mode: 'managed',
    java_proxy_port: parseInt(form.java_proxy_port, 10) || 18080,
    java_proxy_jvm_opts: `-Xmx${form.java_proxy_heap}`,
    ...(form.access_mode === 'external' &&
    proxyNodePort >= 30000 &&
    proxyNodePort <= 32767
      ? {java_proxy_node_port: proxyNodePort}
      : {}),
    ...(form.access_mode === 'external' && form.java_proxy_external_url.trim()
      ? {java_proxy_external_url: form.java_proxy_external_url.trim()}
      : {}),
    enable_event_channel: form.event_report_enabled,
    runtime: {
      dynamic_slot: form.runtime_dynamic_slot,
      ...(parseInt(form.runtime_slot_num, 10) > 0
        ? {slot_num: parseInt(form.runtime_slot_num, 10)}
        : {}),
      ...(form.runtime_slot_allocation_strategy
        ? {slot_allocation_strategy: form.runtime_slot_allocation_strategy}
        : {}),
      ...(form.runtime_job_schedule_strategy
        ? {job_schedule_strategy: form.runtime_job_schedule_strategy}
        : {}),
      ...(parseInt(form.runtime_history_job_expire_minutes, 10) > 0
        ? {history_job_expire_minutes: parseInt(form.runtime_history_job_expire_minutes, 10)}
        : {}),
      scheduled_deletion_enable: form.runtime_scheduled_deletion_enable,
      ...(form.runtime_job_log_mode ? {job_log_mode: form.runtime_job_log_mode} : {}),
    },
    checkpoint: checkpointPayload,
    imap: imapPayload,
  };
}
