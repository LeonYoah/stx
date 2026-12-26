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

import {
  HostEnvironmentSummary,
  useHostFilter,
} from '@/components/common/host/HostEnvironment';
import {EnvironmentPicker} from '@/components/common/cluster/ClusterEnvironment';
import {useAuth} from '@/hooks/use-auth';
import {useCallback, useEffect, useState} from 'react';
import {useTranslations} from 'next-intl';
import {CircleCheck, CircleX, TriangleAlert} from 'lucide-react';
import {
  AnimatedLayersIcon as Layers,
  AnimatedServerIcon as Server,
} from '@/components/icons/animated';
import {Input} from '@/components/arc/input/input';
import {Checkbox} from '@/components/arc/checkbox/checkbox';
import {Button} from '@/components/arc/button/button';
import {Select} from '@/components/arc/select/select';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {RadioCards} from '@/components/arc/radio-cards/radio-cards';
import {HelpPopover, SoftChip} from '@/components/common/layout';
import {K8sImagePicker} from '@/components/common/k8s/K8sImagePicker';
import {K8sResourceCombobox} from '@/components/common/k8s/K8sResourceCombobox';
import {K8sImagePullSecretField} from '@/components/common/k8s/K8sImagePullSecretField';
import {
  deriveLinkedProxyNodePort,
  K8sJavaProxySection,
} from '@/components/common/k8s/K8sJavaProxySection';
import {
  normalizeTolerationSpecs,
  parseNodeSelectorPairs,
} from '@/components/common/k8s/k8s-node-scheduling-utils';
import {RuntimeAdvancedConfigCard} from '@/components/common/installer/RuntimeAdvancedConfigCard';
import {isValidClusterCode, recommendClusterCode} from '@/lib/cluster-code';
import {isLoopbackCallbackUrl} from '@/lib/backend-base-url';
import {
  isSeatunnelVersionAtLeast,
  supportsSeatunnelEventChannel,
} from '@/lib/seatunnel-version';
import services from '@/lib/services';
import apiClient from '@/lib/services/core/api-client';
import type {HostInfo} from '@/lib/services/host/types';
import type {RuntimeEngineConfig, SeaTunnelVersionCapabilities} from '@/lib/services/installer/types';
import {RuntimeStorageSections, toK8sSessionStoragePayload} from './RuntimeStorageFields';
import type {K8sWizardFormState} from './types';

type Patch = (partial: Partial<K8sWizardFormState>) => void;

interface StepProps {
  form: K8sWizardFormState;
  patch: Patch;
}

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
  const supportsEventChannel = supportsSeatunnelEventChannel(trimmed);
  const defaultEventChannelEnabled = isSeatunnelVersionAtLeast(trimmed, '3.0.0');
  return {
    supports_dynamic_slot: true,
    supports_slot_num: true,
    supports_history_job_expire_minutes: true,
    supports_scheduled_deletion_enable: is3x,
    supports_job_schedule_strategy: is3x,
    supports_slot_allocation_strategy: is3x,
    supports_http_service: true,
    supports_job_log_mode: is3x,
    supports_event_channel: supportsEventChannel,
    default_event_channel_enabled: defaultEventChannelEnabled,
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

export function K8sBasicContent({
  form,
  patch,
  onSelectedHostChange,
}: StepProps & {onSelectedHostChange?: (host: HostInfo | null) => void}) {
  const t = useTranslations();
  const {user} = useAuth();
  const isAdmin = Boolean(user?.is_admin);
  const [codeTouched, setCodeTouched] = useState(Boolean(form.cluster_code));
  const hostFilter = useHostFilter();
  const [hosts, setHosts] = useState<HostInfo[]>([]);
  const [hostsLoading, setHostsLoading] = useState(false);
  const [hostError, setHostError] = useState<string | null>(null);
  const [namespaces, setNamespaces] = useState<string[]>([]);
  const codeInvalid = form.cluster_code.length > 0 && !isValidClusterCode(form.cluster_code);

  const loadHosts = useCallback(() => {
    setHostsLoading(true);
    setHostError(null);
    services.host
      .getAllHostsByTypeSafe('kubernetes')
      .then((result) => {
        if (result?.hosts) {
          setHosts(result.hosts);
        }
      })
      .catch((err) => {
        setHostError(err instanceof Error ? err.message : String(err));
      })
      .finally(() => {
        setHostsLoading(false);
      });
  }, []);

  useEffect(() => {
    loadHosts();
  }, [loadHosts]);

  const applyHostDefaults = (host?: HostInfo) => {
    if (!host) {
      return;
    }
    onSelectedHostChange?.(host);
    const nextAccessMode = host.k8s_access_mode || 'in_cluster';
    patch({
      host_id: host.id,
      environment: form.environmentManual
        ? form.environment
        : host.environment || '',
      namespace: host.k8s_namespace?.trim() || 'default',
      service_account: host.k8s_default_service_account?.trim() || '',
      access_mode: nextAccessMode,
      java_proxy_mode: 'managed',
    });
  };

  useEffect(() => {
    if (!hostsLoading && hosts.length === 1 && !form.host_id) {
      applyHostDefaults(hosts[0]);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [hosts, hostsLoading]);

  useEffect(() => {
    if (!form.host_id) {
      onSelectedHostChange?.(null);
      setNamespaces([]);
      return;
    }
    const matched = hosts.find((h) => h.id === form.host_id) ?? null;
    if (matched) {
      onSelectedHostChange?.(matched);
    }
    services.host
      .listK8sNamespaces(form.host_id)
      .then((list) => {
        if (Array.isArray(list)) {
          setNamespaces(list);
          if (list.length === 1 && list[0]) {
            patch({namespace: list[0]});
          }
        }
      })
      .catch(() => {
        setNamespaces([]);
      });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [form.host_id]);

  return (
    <div className='space-y-4' data-testid='k8s-basic-step'>
      <div className='grid grid-cols-1 gap-4 sm:grid-cols-2'>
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

      <div className='space-y-2'>
        {hostFilter.control}
        <div className='grid grid-cols-1 gap-4 sm:grid-cols-2 sm:items-start'>
          <div className='min-w-0 space-y-1.5'>
            <Select
              label={t('cluster.k8s.targetHost')}
              value={form.host_id ? String(form.host_id) : ''}
              onValueChange={(value) => {
                const chosen = hosts.find((item) => String(item.id) === value);
                if (chosen) {
                  applyHostDefaults(chosen);
                } else {
                  onSelectedHostChange?.(null);
                  patch({
                    host_id: Number(value),
                    environment: form.environmentManual ? form.environment : '',
                  });
                }
              }}
              disabled={hostsLoading}
              placeholder={t('cluster.k8s.selectHost')}
              empty={hostFilter.empty}
              {...hostFilter.select(hosts, form.host_id, (h) =>
                h.k8s_namespace ? `${h.name} (${h.k8s_namespace})` : h.name,
              )}
              data-testid='k8s-host-select'
            />
            <HostEnvironmentSummary
              hosts={hosts.filter((h) => h.id === form.host_id)}
              environment={form.environment}
              badge
            />
            {hostError ? (
              <div className='flex items-center gap-2'>
                <p className='text-xs text-destructive'>{hostError}</p>
                <Button type='button' variant='secondary' size='sm' onClick={loadHosts}>
                  {t('common.retry')}
                </Button>
              </div>
            ) : null}
          </div>
          <div className='min-w-0 space-y-1.5'>
            <K8sResourceCombobox
              mode='single'
              label={t('cluster.k8s.namespace')}
              value={form.namespace}
              onChange={(value) => patch({namespace: value})}
              options={namespaces}
              placeholder='default'
              inputClassName='font-mono text-xs'
              data-testid='k8s-namespace-input'
            />
            {namespaces.length > 0 && !namespaces.includes(form.namespace) && form.namespace ? (
              <p className='text-xs text-muted-foreground'>
                {t('cluster.k8s.namespaceCreateNew')}: {form.namespace}
              </p>
            ) : null}
          </div>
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

      <div className='space-y-2.5'>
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
        <K8sImagePullSecretField
          hostId={form.host_id}
          namespace={form.namespace}
          image={form.image}
          serviceAccount={form.service_account}
          strategy={form.image_pull_strategy}
          secretName={form.image_pull_secrets}
          onChange={(next) =>
            patch({
              image_pull_strategy: next.strategy,
              image_pull_secrets: next.secretName,
            })
          }
          testIdPrefix='k8s-session-pull-secret'
        />
      </div>

      <EnvironmentPicker
        value={form.environment}
        allowProduction={isAdmin}
        onChange={(environment) =>
          patch({environment, environmentManual: true})
        }
      />
      <Input
        label={t('cluster.descriptionLabel')}
        value={form.description}
        onChange={(e) => patch({description: e.target.value})}
      />
    </div>
  );
}

export function K8sConfigContent({
  form,
  patch,
  onEventChannelUserSet,
}: StepProps & {onEventChannelUserSet?: () => void}) {
  const t = useTranslations();
  const versionCaps = k8sVersionCapabilities(form.version);
  const eventChannelSupported =
    !form.version.trim() || Boolean(versionCaps?.supports_event_channel);
  const stxCallbackLoopback =
    form.event_report_enabled && isLoopbackCallbackUrl(form.stx_callback_url);

  const applyCheckpointToImap = () => {
    patch({
      imap: {
        ...form.checkpoint,
        namespace: form.imap.namespace || '/opt/seatunnel/imap/',
      },
    });
  };

  return (
    <div className='space-y-4' data-testid='k8s-config-step'>
      <div className='grid grid-cols-1 gap-4 sm:grid-cols-2'>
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
          <HelpPopover
            label={t('cluster.k8s.enableHttp')}
            content={t('cluster.k8s.enableHttpLockedHint')}
          />
        </div>
        {eventChannelSupported ? (
          <div className='space-y-2.5'>
            <div className='flex items-center gap-2'>
              <Checkbox
                label={t('cluster.k8s.eventReport')}
                checked={form.event_report_enabled}
                onCheckedChange={(checked) => {
                  onEventChannelUserSet?.();
                  patch({event_report_enabled: checked === true});
                }}
                data-testid='k8s-event-report-toggle'
              />
              <HelpPopover
                label={t('cluster.k8s.eventReport')}
                content={t('cluster.k8s.eventReportHint')}
              />
            </div>
            {form.event_report_enabled ? (
              <div
                className='space-y-1.5 rounded-[var(--radius-panel)] border border-border/70 bg-muted/20 p-3'
                data-testid='k8s-event-callback-panel'
              >
                <Input
                  label={t('cluster.k8s.stxCallbackUrl')}
                  value={form.stx_callback_url}
                  onChange={(e) => patch({stx_callback_url: e.target.value})}
                  placeholder='http://stx.stx-system.svc.cluster.local:17800'
                  className='font-mono text-xs'
                  data-testid='k8s-stx-callback-url'
                />
                {stxCallbackLoopback ? (
                  <p
                    className='text-[11px] leading-relaxed text-destructive'
                    data-testid='k8s-stx-callback-loopback-error'
                  >
                    {t('cluster.k8s.stxCallbackUrlLoopbackError')}
                  </p>
                ) : (
                  <p
                    className='text-[11px] leading-relaxed text-muted-foreground'
                    data-testid='k8s-stx-callback-inherit-hint'
                  >
                    {t('cluster.k8s.stxCallbackUrlHint')}
                  </p>
                )}
              </div>
            ) : null}
          </div>
        ) : null}
      </div>

      <div className='space-y-2.5 border-t-[0.5px] border-border/80 pt-3' data-testid='k8s-access-section'>
        <div className='flex flex-wrap items-center gap-1.5'>
          <p className='text-sm font-medium'>{t('cluster.k8s.accessMode')}</p>
          {form.access_mode === 'external' ? (
            <SoftChip tone='blue'>{t('cluster.k8s.proxyNodePortAutoBadge')}</SoftChip>
          ) : null}
          <HelpPopover
            label={t('cluster.k8s.accessMode')}
            content={
              form.access_mode === 'external'
                ? t('host.k8sAccessModeExternalDesc')
                : t('host.k8sAccessModeInClusterDesc')
            }
          />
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

      <K8sJavaProxySection
        accessMode={form.access_mode}
        port={form.java_proxy_port}
        nodePort={form.java_proxy_node_port}
        heap={form.java_proxy_heap}
        externalUrl={form.java_proxy_external_url}
        onChangePort={(nextPort, linkedNodePort) =>
          patch({
            java_proxy_port: nextPort,
            java_proxy_node_port: linkedNodePort,
          })
        }
        onChangeHeap={(nextHeap) => patch({java_proxy_heap: nextHeap})}
        onChangeExternalUrl={(nextUrl) => patch({java_proxy_external_url: nextUrl})}
      />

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
        clusterVersion={form.version}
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
        image_pull_strategy: form.image_pull_strategy,
        image_pull_secrets:
          form.image_pull_strategy === 'cluster_global' ? '' : form.image_pull_secrets,
        service_account: form.service_account,
        checkpoint_pvc: form.checkpoint_pvc,
        master_memory: normalizeK8sMemoryQuantity(form.master_memory, 2048),
        worker_memory: normalizeK8sMemoryQuantity(form.worker_memory, 2048),
        hybrid_memory: normalizeK8sMemoryQuantity(form.hybrid_memory, 4096),
        ...(parseInt(form.master_heap_mb, 10) > 0
          ? {master_heap_mb: parseInt(form.master_heap_mb, 10)}
          : {}),
        ...(parseInt(form.worker_heap_mb, 10) > 0
          ? {worker_heap_mb: parseInt(form.worker_heap_mb, 10)}
          : {}),
        ...(parseInt(form.hybrid_heap_mb, 10) > 0
          ? {hybrid_heap_mb: parseInt(form.hybrid_heap_mb, 10)}
          : {}),
        enable_event_channel: form.event_report_enabled,
        ...(form.event_report_enabled && form.stx_callback_url.trim()
          ? {stx_callback_url: form.stx_callback_url.trim()}
          : {}),
        ...buildK8sSchedulingPayload(form),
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

  const items = result?.items || [];
  const failedCount = items.filter((item) => !item.passed || item.level === 'error').length;
  const warningCount = items.filter((item) => item.passed && item.level === 'warning').length;
  const passedCount = items.length - failedCount - warningCount;

  return (
    <div className='space-y-3' data-testid='k8s-precheck-step'>
      <div className='flex flex-wrap items-center justify-between gap-2'>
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
      {result && items.length > 0 ? (
        <div
          className='flex flex-wrap items-center gap-2 text-xs'
          data-testid='k8s-precheck-summary'
        >
          <SoftChip tone='emerald' className='tabular-nums'>
            {t('cluster.k8s.precheckSummaryPassed', {count: passedCount})}
          </SoftChip>
          {warningCount > 0 ? (
            <SoftChip tone='amber' className='tabular-nums'>
              {t('cluster.k8s.precheckSummaryWarning', {count: warningCount})}
            </SoftChip>
          ) : null}
          {failedCount > 0 ? (
            <SoftChip tone='rose' className='tabular-nums'>
              {t('cluster.k8s.precheckSummaryFailed', {count: failedCount})}
            </SoftChip>
          ) : null}
        </div>
      ) : null}
      {error ? <p className='text-xs text-destructive'>{error}</p> : null}
      <ul className='space-y-1.5'>
        {items.map((item) => {
          const state =
            !item.passed || item.level === 'error'
              ? 'error'
              : item.level === 'warning'
                ? 'warning'
                : 'passed';
          const itemLabelKey = `cluster.k8s.precheckItems.${item.name}`;
          const itemLabel = t.has(itemLabelKey) ? t(itemLabelKey) : item.name;
          const rowToneClass =
            state === 'error'
              ? 'border-destructive/40 bg-destructive/10'
              : state === 'warning'
                ? 'border-amber-500/40 bg-amber-500/10'
                : 'border-emerald-500/35 bg-emerald-500/10';
          const statusChipTone =
            state === 'error'
              ? 'rose'
              : state === 'warning'
                ? 'amber'
                : 'emerald';
          const statusLabel =
            state === 'error'
              ? t('cluster.k8s.precheckStatusFailed')
              : state === 'warning'
                ? t('cluster.k8s.precheckStatusWarning')
                : t('cluster.k8s.precheckStatusPassed');
          return (
            <li
              key={item.name}
              className={`flex items-start gap-2.5 rounded-md border px-3 py-2 text-xs ${rowToneClass}`}
              data-testid={`k8s-precheck-item-${item.name}`}
              data-status={state}
            >
              {state === 'error' ? (
                <CircleX className='mt-0.5 size-4 shrink-0 text-destructive' aria-hidden />
              ) : state === 'warning' ? (
                <TriangleAlert
                  className='mt-0.5 size-4 shrink-0 text-amber-600 dark:text-amber-400'
                  aria-hidden
                />
              ) : (
                <CircleCheck
                  className='mt-0.5 size-4 shrink-0 text-emerald-600 dark:text-emerald-400'
                  aria-hidden
                />
              )}
              <div className='min-w-0 flex-1 space-y-0.5'>
                <div className='flex flex-wrap items-center gap-1.5'>
                  <span className='font-medium text-foreground'>{itemLabel}</span>
                  <SoftChip tone={statusChipTone}>{statusLabel}</SoftChip>
                </div>
                <p className='text-muted-foreground leading-relaxed'>{item.message}</p>
              </div>
            </li>
          );
        })}
      </ul>
      {result && !result.passed ? (
        <p className='text-xs font-medium text-destructive' data-testid='k8s-precheck-blocked'>
          {t('cluster.k8s.precheckBlocked')}
        </p>
      ) : null}
    </div>
  );
}

export function buildK8sSchedulingPayload(
  form: K8sWizardFormState,
): Record<string, unknown> {
  const splitActive =
    form.deployment_mode !== 'hybrid' && form.split_node_scheduling;
  if (splitActive) {
    const masterSelector = parseNodeSelectorPairs(
      form.master_node_selector_pairs,
    ).map;
    const workerSelector = parseNodeSelectorPairs(
      form.worker_node_selector_pairs,
    ).map;
    const masterTols = normalizeTolerationSpecs(form.master_tolerations);
    const workerTols = normalizeTolerationSpecs(form.worker_tolerations);
    return {
      ...(Object.keys(masterSelector).length > 0
        ? {master_node_selector: masterSelector}
        : {}),
      ...(Object.keys(workerSelector).length > 0
        ? {worker_node_selector: workerSelector}
        : {}),
      ...(masterTols.length > 0 ? {master_tolerations: masterTols} : {}),
      ...(workerTols.length > 0 ? {worker_tolerations: workerTols} : {}),
    };
  }
  const nodeSelector = parseNodeSelectorPairs(form.node_selector_pairs).map;
  const tolerations = normalizeTolerationSpecs(form.tolerations);
  return {
    ...(Object.keys(nodeSelector).length > 0
      ? {node_selector: nodeSelector}
      : {}),
    ...(tolerations.length > 0 ? {tolerations} : {}),
  };
}

export function buildK8sCreatePayload(form: K8sWizardFormState): Record<string, unknown> {
  const masterNodePort = parseInt(form.master_node_port, 10);
  const proxyNodePort = deriveLinkedProxyNodePort(
    form.java_proxy_port,
    form.access_mode,
    form.java_proxy_node_port,
  );
  const checkpointPayload = toK8sSessionStoragePayload(form.checkpoint, true);
  const imapPayload = toK8sSessionStoragePayload(
    form.imap,
    form.imap.storage_type !== 'DISABLED',
  );

  return {
    name: form.name,
    cluster_code: form.cluster_code,
    environment: form.environment,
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
    image_pull_strategy: form.image_pull_strategy,
    image_pull_secrets:
      form.image_pull_strategy === 'cluster_global' ? '' : form.image_pull_secrets,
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
    ...(parseInt(form.master_heap_mb, 10) > 0 ||
    parseInt(form.worker_heap_mb, 10) > 0 ||
    parseInt(form.hybrid_heap_mb, 10) > 0
      ? {
          jvm: {
            ...(parseInt(form.master_heap_mb, 10) > 0
              ? {master_heap_mb: parseInt(form.master_heap_mb, 10)}
              : {}),
            ...(parseInt(form.worker_heap_mb, 10) > 0
              ? {worker_heap_mb: parseInt(form.worker_heap_mb, 10)}
              : {}),
            ...(parseInt(form.hybrid_heap_mb, 10) > 0
              ? {hybrid_heap_mb: parseInt(form.hybrid_heap_mb, 10)}
              : {}),
          },
        }
      : {}),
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
    ...(form.event_report_enabled && form.stx_callback_url.trim()
      ? {stx_callback_url: form.stx_callback_url.trim()}
      : {}),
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
    ...buildK8sSchedulingPayload(form),
  };
}
