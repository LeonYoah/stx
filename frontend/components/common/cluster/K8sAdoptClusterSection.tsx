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
import {ConfigChecks, type CheckRow} from './ConfigChecks';

import {useCallback, useEffect, useRef, useState} from 'react';
import {useTranslations} from 'next-intl';
import {ChevronDown, ChevronRight, Cloud, Search} from 'lucide-react';
import {AnimatedSlidersHorizontalIcon as SlidersHorizontal} from '@/components/icons/animated';
import {Alert} from '@/components/arc/alert/alert';
import {Button} from '@/components/arc/button/button';
import {EmptyState} from '@/components/arc/empty-state/empty-state';
import {Input} from '@/components/arc/input/input';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {Select} from '@/components/arc/select/select';
import {Skeleton} from '@/components/arc/skeleton/skeleton';
import {NeutralChip, SoftChip, TruncatedText} from '@/components/common/layout';
import {K8sResourceCombobox} from '@/components/common/k8s/K8sResourceCombobox';
import {Textarea} from '@/components/ui/textarea';
import services from '@/lib/services';
import type {DiscoveredK8sCluster} from '@/lib/services/cluster/types';
import {HostInfo, HostType, K8sAccessMode} from '@/lib/services/host/types';
import {cn} from '@/lib/utils';

export type {DiscoveredK8sCluster} from '@/lib/services/cluster/types';

export interface K8sAdoptFormState {
  hostEnvironment?: string;
  host_id: number;
  namespace: string;
  name: string;
  description: string;
  version: string;
  deployment_mode: 'separated' | 'hybrid';
  access_mode: K8sAccessMode;
  external_base_url: string;
  master_service_name: string;
  master_service_type: string;
  master_node_port: number;
  cluster_service_name: string;
  hybrid_workload_name: string;
  hybrid_replicas: number;
  master_workload_name: string;
  worker_workload_name: string;
  master_workload_kind: string;
  worker_workload_kind: string;
  master_replicas: number;
  worker_replicas: number;
  configmap_name: string;
  label_selector: string;
  image: string;
  master_http_port: number;
  hazelcast_port: number;
  metrics_port: number;
  worker_metrics_port: number;
  metrics_path: string;
}

export const INITIAL_K8S_ADOPT_FORM: K8sAdoptFormState = {
  host_id: 0,
  namespace: 'default',
  name: '',
  description: '',
  version: '',
  deployment_mode: 'separated',
  access_mode: 'in_cluster',
  external_base_url: '',
  master_service_name: '',
  master_service_type: '',
  master_node_port: 0,
  cluster_service_name: '',
  hybrid_workload_name: '',
  hybrid_replicas: 0,
  master_workload_name: '',
  worker_workload_name: '',
  master_workload_kind: '',
  worker_workload_kind: '',
  master_replicas: 0,
  worker_replicas: 0,
  configmap_name: '',
  label_selector: '',
  image: '',
  master_http_port: 8080,
  hazelcast_port: 5801,
  metrics_port: 0,
  worker_metrics_port: 0,
  metrics_path: '',
};

export interface K8sAdoptFormErrors {
  host?: string;
  namespace?: string;
  name?: string;
  external_base_url?: string;
}

interface K8sAdoptClusterSectionProps {
  environment?: string;
  active: boolean;
  form: K8sAdoptFormState;
  errors: K8sAdoptFormErrors;
  initialHostId?: number;
  initialNamespace?: string;
  onChange: (updater: (prev: K8sAdoptFormState) => K8sAdoptFormState) => void;
  onClearError: (field: keyof K8sAdoptFormErrors) => void;
  onNavigateToHosts: () => void;
  onCheckRowsChange: (rows: CheckRow[]) => void;
}

function isHybridDiscovered(item: DiscoveredK8sCluster): boolean {
  return (
    item.deployment_mode === 'hybrid' ||
    Boolean(item.hybrid_workload_name || item.hybrid?.name)
  );
}

function workloadChecks(item: DiscoveredK8sCluster): CheckRow[] {
  const rows = (['master', 'worker', 'hybrid'] as const).flatMap(role => {
    const workload = item[role];
    return workload ? [{label: workload.name || role, role, checks: workload.config_checks}] : [];
  });
  return rows.length
    ? rows
    : [{label: item.hybrid_workload_name || item.base_name || item.namespace || 'Kubernetes'}];
}

function candidateKey(item: DiscoveredK8sCluster, idx: number): string {
  return (
    item.base_name ||
    item.hybrid_workload_name ||
    item.hybrid?.name ||
    item.master?.name ||
    item.worker?.name ||
    `candidate-${idx}`
  );
}

export function K8sAdoptClusterSection({
  environment,
  active,
  form,
  errors,
  initialHostId,
  initialNamespace,
  onChange,
  onClearError,
  onNavigateToHosts,
  onCheckRowsChange,
}: K8sAdoptClusterSectionProps) {
  const t = useTranslations();
  const [loadingHosts, setLoadingHosts] = useState(false);
  const hostFilter = useHostFilter();
  const [k8sHosts, setK8sHosts] = useState<HostInfo[]>([]);
  const [namespaces, setNamespaces] = useState<string[]>([]);
  const [configMaps, setConfigMaps] = useState<string[]>([]);
  const [discovering, setDiscovering] = useState(false);
  const [hasScanned, setHasScanned] = useState(false);
  const [scanError, setScanError] = useState<string | null>(null);
  const [discovered, setDiscovered] = useState<DiscoveredK8sCluster[]>([]);
  const [selectedCandidate, setSelectedCandidate] = useState<string | null>(
    null,
  );
  const [showAdvanced, setShowAdvanced] = useState(false);

  useEffect(() => {
    const candidate = discovered.find((item, idx) => candidateKey(item, idx) === selectedCandidate);
    onCheckRowsChange(candidate ? workloadChecks(candidate) : []);
  }, [discovered, selectedCandidate, onCheckRowsChange]);

  const nsSeqRef = useRef(0);
  const scanSeqRef = useRef(0);
  const autoFilledNameRef = useRef<string>('');

  useEffect(() => {
    if (!active) {
      return;
    }
    const initNs = initialNamespace?.trim();
    if (!initialHostId && !initNs) {
      return;
    }
    onChange((prev) => ({
      ...prev,
      host_id: prev.host_id > 0 ? prev.host_id : (initialHostId ?? prev.host_id),
      namespace: initNs || prev.namespace,
    }));
  }, [active, initialHostId, initialNamespace, onChange]);

  useEffect(() => {
    if (!active) {
      return;
    }
    let cancelled = false;
    setLoadingHosts(true);
    void services.host
      .getAllHostsByTypeSafe(HostType.KUBERNETES)
      .then((res) => {
        if (cancelled) {
          return;
        }
        const items = res.hosts.filter((h) => h.host_type === HostType.KUBERNETES);
        setK8sHosts(items);
        if (items.length > 0) {
          onChange((prev) => {
            const matched =
              prev.host_id > 0
                ? items.find((h) => h.id === prev.host_id)
                : undefined;
            if (matched) {
              const nextAccessMode: K8sAccessMode =
                matched.k8s_access_mode || 'in_cluster';
              if (
                prev.access_mode === nextAccessMode &&
                prev.hostEnvironment === matched.environment
              ) {
                return prev;
              }
              return {
                ...prev,
                hostEnvironment: matched.environment,
                access_mode: nextAccessMode,
              };
            }
            const first = items[0];
            return {
              ...prev,
              host_id: first.id,
              hostEnvironment: first.environment,
              namespace: first.k8s_namespace?.trim() || prev.namespace || 'default',
              access_mode: first.k8s_access_mode || 'in_cluster',
            };
          });
        }
      })
      .finally(() => {
        if (!cancelled) {
          setLoadingHosts(false);
        }
      });
    return () => {
      cancelled = true;
    };
  }, [active, onChange]);

  useEffect(() => {
    if (!active || !showAdvanced || !form.host_id || !form.namespace.trim()) {
      setConfigMaps([]);
      return;
    }
    let cancelled = false;
    void services.host
      .listK8sNamespaceObjects(form.host_id, form.namespace.trim(), 'configmaps')
      .then((list) => {
        if (!cancelled && Array.isArray(list)) {
          setConfigMaps(list);
        }
      })
      .catch(() => {
        if (!cancelled) {
          setConfigMaps([]);
        }
      });
    return () => {
      cancelled = true;
    };
  }, [active, showAdvanced, form.host_id, form.namespace]);

  useEffect(() => {
    if (!active || !form.host_id) {
      setNamespaces([]);
      return;
    }
    const seq = ++nsSeqRef.current;
    void services.host
      .listK8sNamespaces(form.host_id)
      .then((list) => {
        if (seq !== nsSeqRef.current) {
          return;
        }
        setNamespaces(list);
      })
      .catch(() => {
        if (seq === nsSeqRef.current) {
          setNamespaces([]);
        }
      });
  }, [active, form.host_id]);

  const runDiscovery = useCallback(async (hostId: number, namespace: string) => {
    const ns = namespace.trim();
    if (!hostId || !ns) {
      return;
    }
    const seq = ++scanSeqRef.current;
    setDiscovering(true);
    setScanError(null);
    try {
      const list = (await services.host.discoverK8sClusters(
        hostId,
        ns,
      )) as DiscoveredK8sCluster[];
      if (seq !== scanSeqRef.current) {
        return;
      }
      setDiscovered(Array.isArray(list) ? list : []);
      setHasScanned(true);
    } catch (err) {
      if (seq !== scanSeqRef.current) {
        return;
      }
      setDiscovered([]);
      setHasScanned(true);
      setScanError(err instanceof Error ? err.message : t('discovery.discoverError'));
    } finally {
      if (seq === scanSeqRef.current) {
        setDiscovering(false);
      }
    }
  }, [t]);

  useEffect(() => {
    if (!active || !form.host_id || !form.namespace.trim()) {
      return;
    }
    setSelectedCandidate(null);
    const timer = window.setTimeout(() => {
      void runDiscovery(form.host_id, form.namespace);
    }, 200);
    return () => window.clearTimeout(timer);
  }, [active, form.host_id, form.namespace, runDiscovery]);

  const pickDiscovered = (d: DiscoveredK8sCluster, key: string) => {
    const hybridMode = isHybridDiscovered(d);
    const svcs = d.services || [];
    const masterSvc =
      d.master_service_name ||
      svcs.find((s) => s.toLowerCase().includes('master')) ||
      (hybridMode
        ? svcs.find((s) => !s.toLowerCase().includes('proxy')) || ''
        : '');
    const clusterSvc =
      svcs.find((s) => s !== masterSvc && !s.toLowerCase().includes('proxy')) ||
      '';
    const hybridWorkloadName =
      d.hybrid_workload_name || d.hybrid?.name || '';
    const hybridWorkloadKind =
      d.hybrid_workload_kind || d.hybrid?.kind || '';
    const hybridReplicas = d.hybrid_replicas ?? d.hybrid?.replicas ?? 0;
    const suggestedName =
      d.base_name || hybridWorkloadName || d.master?.name || '';
    setSelectedCandidate(key);
    onClearError('name');
    onClearError('external_base_url');
    onChange((prev) => {
      const shouldReplaceName =
        !prev.name.trim() || prev.name === autoFilledNameRef.current;
      if (shouldReplaceName && suggestedName) {
        autoFilledNameRef.current = suggestedName;
      }
      return {
        ...prev,
        name: shouldReplaceName ? suggestedName : prev.name,
        version: d.version || '',
        deployment_mode: hybridMode ? 'hybrid' : 'separated',
        master_service_name: masterSvc,
        master_service_type: d.master_service_type || '',
        master_node_port: d.master_node_port || 0,
        cluster_service_name: clusterSvc,
        hybrid_workload_name: hybridMode ? hybridWorkloadName : '',
        hybrid_replicas: hybridMode ? hybridReplicas : 0,
        master_workload_name: hybridMode ? '' : d.master?.name || '',
        worker_workload_name: hybridMode ? '' : d.worker?.name || '',
        master_workload_kind: hybridMode
          ? hybridWorkloadKind
          : d.master?.kind || '',
        worker_workload_kind: hybridMode ? '' : d.worker?.kind || '',
        master_replicas: hybridMode ? hybridReplicas : d.master?.replicas ?? 0,
        worker_replicas: hybridMode ? 0 : d.worker?.replicas ?? 0,
        configmap_name: d.configmap_name || '',
        label_selector: d.label_selector || '',
        master_http_port: d.master_http_port || prev.master_http_port || 8080,
        hazelcast_port: d.hazelcast_port || prev.hazelcast_port || 5801,
        metrics_port: d.metrics_port || 0,
        worker_metrics_port: d.worker_metrics_port || 0,
        metrics_path: d.metrics_path || '',
        image:
          d.image ||
          d.hybrid?.image ||
          d.master?.image ||
          d.worker?.image ||
          '',
      };
    });
  };

  if (loadingHosts) {
    return <Skeleton lines={5} label={t('common.loading')} />;
  }

  if (k8sHosts.length === 0) {
    return (
      <EmptyState
        icon={<Cloud className='size-5' aria-hidden />}
        title={t('cluster.k8s.noK8sHosts')}
        description={t('cluster.k8s.noK8sHostsDesc')}
        className='py-8'
        action={
          <Button
            type='button'
            variant='secondary'
            size='sm'
            onClick={onNavigateToHosts}
          >
            {t('cluster.goToHostsManagement')}
          </Button>
        }
      />
    );
  }

  const isExternalMode = form.access_mode === 'external';
  const hasDetectedNodePort =
    form.master_node_port > 0 || form.master_service_type === 'NodePort';
  const requiresExternalBaseUrl =
    isExternalMode &&
    !hasDetectedNodePort &&
    Boolean(form.master_service_type);

  return (
    <div className='space-y-5' data-testid='k8s-adopt-section'>
      <section className='space-y-3'>
        <div className='space-y-1.5'>
          {hostFilter.control}
          <div
            className='grid grid-cols-1 gap-3 sm:grid-cols-[1fr_1fr_auto] sm:items-end'
            data-testid='k8s-adopt-scan-row'
          >
            <Select
              id='k8s-adopt-host'
              label={`${t('cluster.k8s.host')} *`}
              value={form.host_id ? String(form.host_id) : ''}
              placeholder={t('common.pleaseSelect')}
              empty={hostFilter.empty}
              {...hostFilter.select(k8sHosts, form.host_id, (h) =>
                h.k8s_api_url ? `${h.name} (${h.k8s_api_url})` : h.name,
              )}
              onValueChange={(v) => {
                const id = Number(v) || 0;
                const picked = k8sHosts.find((h) => h.id === id);
                onClearError('host');
                onClearError('external_base_url');
                onChange((prev) => ({
                  ...prev,
                  host_id: id,
                  hostEnvironment: picked?.environment,
                  namespace: picked?.k8s_namespace?.trim() || prev.namespace || 'default',
                  access_mode: picked?.k8s_access_mode || 'in_cluster',
                  master_service_type: '',
                  master_node_port: 0,
                }));
              }}
            />

            <K8sResourceCombobox
              id='k8s-adopt-namespace'
              mode='single'
              label={`${t('host.namespace')} *`}
              required
              aria-invalid={Boolean(errors.namespace) || undefined}
              value={form.namespace}
              options={namespaces}
              placeholder='default'
              inputClassName='font-mono text-xs'
              data-testid='k8s-adopt-namespace-input'
              onChange={(v) => {
                onClearError('namespace');
                onChange((prev) => ({
                  ...prev,
                  namespace: v,
                  master_service_type: '',
                  master_node_port: 0,
                }));
              }}
            />

            <Button
              type='button'
              variant='secondary'
              size='md'
              data-testid='k8s-adopt-scan-btn'
              loading={discovering}
              disabled={!form.host_id || !form.namespace.trim() || discovering}
              onClick={() => void runDiscovery(form.host_id, form.namespace)}
            >
              <Search className='size-3.5' aria-hidden />
              {t('cluster.k8s.scanNamespace')}
            </Button>
          </div>
          <HostEnvironmentSummary
            hosts={k8sHosts.filter((h) => h.id === form.host_id)}
            environment={environment}
            badge
          />

          {errors.host || errors.namespace ? (
            <div className='grid grid-cols-1 gap-3 sm:grid-cols-[1fr_1fr_auto]'>
              <div>
                {errors.host ? (
                  <p className='text-xs text-destructive' role='alert'>
                    {errors.host}
                  </p>
                ) : null}
              </div>
              <div>
                {errors.namespace ? (
                  <p className='text-xs text-destructive' role='alert'>
                    {errors.namespace}
                  </p>
                ) : null}
              </div>
              <div aria-hidden />
            </div>
          ) : null}
        </div>

        {scanError ? <Alert tone='warning' title={scanError} /> : null}

        {discovering ? (
          <Skeleton lines={2} label={t('common.loading')} />
        ) : discovered.length > 0 ? (
          <div className='space-y-2'>
            <div className='flex flex-wrap items-center justify-between gap-x-2 gap-y-1'>
              <span className='text-sm font-medium text-foreground'>
                {t('cluster.k8s.discovered')}
              </span>
              <span className='text-sm text-muted-foreground'>
                {t('cluster.k8s.discoveredHint')}
              </span>
            </div>
            <div className='grid grid-cols-1 gap-2 sm:grid-cols-2'>
              {discovered.map((item, idx) => {
                const key = candidateKey(item, idx);
                const selected = selectedCandidate === key;
                const adopted = Boolean(item.already_adopted);
                const hybridMode = isHybridDiscovered(item);
                const displayKind =
                  (hybridMode
                    ? item.hybrid_workload_kind || item.hybrid?.kind
                    : item.master?.kind) || '';
                const displayImage =
                  item.image ||
                  item.hybrid?.image ||
                  item.master?.image ||
                  item.worker?.image ||
                  '';
                const hybridDesired =
                  item.hybrid?.replicas ?? item.hybrid_replicas ?? 0;
                const hybridReady =
                  item.hybrid?.ready_replicas ?? hybridDesired;
                return (
                  <div
                    key={key}
                    className={cn(
                      'relative flex min-w-0 flex-wrap items-center gap-x-3 gap-y-2 rounded-md border px-3 py-2.5 transition-colors only:col-span-full',
                      adopted
                        ? 'border-border/60'
                        : selected
                          ? 'border-primary bg-primary/8'
                          : 'border-border/80 hover:border-foreground/30 hover:bg-muted/40',
                    )}
                  >
                    <button
                      type='button'
                      data-testid={`k8s-discovered-card-${idx}`}
                      disabled={adopted}
                      aria-disabled={adopted || undefined}
                      aria-pressed={selected}
                      onClick={() => pickDiscovered(item, key)}
                      className='flex min-w-0 flex-[1_1_16rem] cursor-pointer flex-col gap-1.5 text-left disabled:cursor-default disabled:opacity-60'
                    >
                      <div className='flex min-w-0 flex-wrap items-center gap-2'>
                        <span className='truncate text-sm font-medium text-foreground'>
                          {item.base_name ||
                            item.hybrid_workload_name ||
                            item.master?.name ||
                            `cluster-${idx + 1}`}
                        </span>
                        <div className='flex min-w-0 flex-wrap items-center gap-1'>
                          {hybridMode ? (
                            <NeutralChip className='text-[10px]'>
                              {t('cluster.k8s.modeHybrid')}
                            </NeutralChip>
                          ) : null}
                          {item.version ? (
                            <NeutralChip className='font-mono text-[10px] tabular-nums'>
                              v{item.version}
                            </NeutralChip>
                          ) : null}
                          {displayKind ? (
                            <NeutralChip className='font-mono text-[10px]'>
                              {displayKind}
                            </NeutralChip>
                          ) : null}
                          {adopted ? (
                            <span data-testid={`k8s-discovered-adopted-${idx}`}>
                              <NeutralChip className='text-[10px]'>
                                {t('cluster.k8s.alreadyAdopted', {
                                  name: item.adopted_cluster_name || '',
                                })}
                              </NeutralChip>
                            </span>
                          ) : null}
                        </div>
                      </div>
                      <div className='flex flex-wrap items-center gap-1.5 font-mono text-[11px] text-muted-foreground tabular-nums'>
                        {hybridMode ? (
                          <SoftChip tone='blue'>
                            H {hybridReady}/{hybridDesired}
                          </SoftChip>
                        ) : (
                          <>
                            {item.master ? (
                              <SoftChip tone='blue'>
                                M {item.master.ready_replicas ?? 0}/{item.master.replicas ?? 0}
                              </SoftChip>
                            ) : null}
                            {item.worker ? (
                              <SoftChip tone='emerald'>
                                W {item.worker.ready_replicas ?? 0}/{item.worker.replicas ?? 0}
                              </SoftChip>
                            ) : null}
                          </>
                        )}
                        {item.master_http_port ? (
                          <span>HTTP {item.master_http_port}</span>
                        ) : null}
                        {item.master_node_port ? (
                          <span>NodePort {item.master_node_port}</span>
                        ) : item.master_service_type ? (
                          <span>{item.master_service_type}</span>
                        ) : null}
                      </div>
                      {displayImage ? (
                        <TruncatedText
                          text={displayImage}
                          mode='image'
                          mono
                          className='text-[11px] text-muted-foreground'
                        />
                      ) : null}
                    </button>
                    <div className='relative min-w-0'>
                      <ConfigChecks kubernetes rows={workloadChecks(item)} />
                    </div>
                  </div>
                );
              })}
            </div>
          </div>
        ) : hasScanned && !scanError ? (
          <Alert tone='info' title={t('cluster.k8s.noDiscoveredClusters')} />
        ) : null}
      </section>

      <section className='space-y-4 border-t-[0.5px] border-border/80 pt-4'>
        <Input
          id='k8s-adopt-name'
          label={t('cluster.name')}
          required
          value={form.name}
          error={errors.name}
          onChange={(e) => {
            onClearError('name');
            onChange((prev) => ({...prev, name: e.target.value}));
          }}
          placeholder={t('cluster.namePlaceholder')}
        />

        <div className='space-y-1.5'>
          <label
            htmlFor='k8s-adopt-desc'
            className='block text-xs font-medium text-foreground'
          >
            {t('cluster.descriptionLabel')}
          </label>
          <Textarea
            id='k8s-adopt-desc'
            value={form.description}
            onChange={(e) =>
              onChange((prev) => ({...prev, description: e.target.value}))
            }
            placeholder={t('cluster.descriptionPlaceholder')}
            rows={2}
          />
        </div>

        <div className='grid grid-cols-1 gap-3 sm:grid-cols-2'>
          <Input
            id='k8s-adopt-master-svc'
            label={t('cluster.k8s.masterService')}
            value={form.master_service_name}
            onChange={(e) =>
              onChange((prev) => ({
                ...prev,
                master_service_name: e.target.value,
                master_service_type: '',
                master_node_port: 0,
              }))
            }
            placeholder='seatunnel-master'
            className='font-mono text-xs'
          />
          <Input
            id='k8s-adopt-cluster-svc'
            label={t('cluster.k8s.clusterService')}
            value={form.cluster_service_name}
            onChange={(e) =>
              onChange((prev) => ({
                ...prev,
                cluster_service_name: e.target.value,
              }))
            }
            placeholder='seatunnel'
            className='font-mono text-xs'
          />
          <Input
            id='k8s-adopt-http-port'
            type='number'
            label={t('cluster.k8s.masterHttpPort')}
            value={String(form.master_http_port)}
            onChange={(e) =>
              onChange((prev) => ({
                ...prev,
                master_http_port: Number(e.target.value) || 8080,
              }))
            }
            min={1}
            max={65535}
            className='font-mono tabular-nums'
          />
          <Input
            id='k8s-adopt-hz-port'
            type='number'
            label={t('cluster.k8s.hazelcastPort')}
            value={String(form.hazelcast_port)}
            onChange={(e) =>
              onChange((prev) => ({
                ...prev,
                hazelcast_port: Number(e.target.value) || 5801,
              }))
            }
            min={1}
            max={65535}
            className='font-mono tabular-nums'
          />
        </div>

        {isExternalMode ? (
          hasDetectedNodePort ? (
            <Alert
              tone='info'
              data-testid='k8s-adopt-nodeport-hint'
              title={
                form.master_node_port > 0
                  ? t('cluster.k8s.adoptExternalNodePortHint', {
                      port: form.master_node_port,
                    })
                  : t('cluster.k8s.adoptExternalNodePortAutoHint')
              }
            />
          ) : (
            <Input
              id='k8s-adopt-external-url'
              data-testid='k8s-adopt-external-url'
              label={
                requiresExternalBaseUrl
                  ? `${t('cluster.k8s.externalBaseUrl')} *`
                  : t('cluster.k8s.externalBaseUrl')
              }
              required={requiresExternalBaseUrl}
              description={
                form.master_service_type
                  ? t('cluster.k8s.adoptExternalUrlRequiredHint', {
                      type: form.master_service_type,
                    })
                  : t('cluster.k8s.adoptExternalUrlManualHint')
              }
              value={form.external_base_url}
              error={errors.external_base_url}
              onChange={(e) => {
                onClearError('external_base_url');
                onChange((prev) => ({
                  ...prev,
                  external_base_url: e.target.value,
                }));
              }}
              placeholder='http://192.168.1.10:30080'
              className='font-mono text-xs'
            />
          )
        ) : null}

        <div className='border-t-[0.5px] border-border/80 pt-3'>
          <button
            type='button'
            className='flex w-full items-center justify-between py-1.5 text-left text-xs font-medium text-foreground hover:text-primary'
            onClick={() => setShowAdvanced((v) => !v)}
            aria-expanded={showAdvanced}
          >
            <div className='flex items-center gap-2'>
              <SlidersHorizontal className='size-3.5 text-muted-foreground' />
              <span>{t('cluster.k8s.advancedWorkload')}</span>
            </div>
            {showAdvanced ? (
              <ChevronDown className='size-3.5 text-muted-foreground' />
            ) : (
              <ChevronRight className='size-3.5 text-muted-foreground' />
            )}
          </button>

          <div
            className={cn(
              'grid transition-all duration-200 ease-[cubic-bezier(0.22,1,0.36,1)]',
              showAdvanced
                ? 'grid-rows-[1fr] opacity-100'
                : 'grid-rows-[0fr] opacity-0',
            )}
          >
            <div className={showAdvanced ? 'overflow-visible' : 'overflow-hidden'}>
              <div className='space-y-3 pt-3'>
                <div className='flex flex-wrap items-center justify-between gap-2'>
                  <span className='text-xs font-medium text-foreground'>
                    {t('cluster.k8s.deploymentMode')}
                  </span>
                  <SegmentedControl
                    label={t('cluster.k8s.deploymentMode')}
                    value={form.deployment_mode}
                    onValueChange={(v) =>
                      onChange((prev) => ({
                        ...prev,
                        deployment_mode: v as 'separated' | 'hybrid',
                      }))
                    }
                    options={[
                      {value: 'separated', label: t('cluster.k8s.modeSeparated')},
                      {value: 'hybrid', label: t('cluster.k8s.modeHybrid')},
                    ]}
                  />
                </div>
                <div className='grid grid-cols-1 gap-3 sm:grid-cols-2'>
                  {form.deployment_mode === 'hybrid' ? (
                    <>
                      <Input
                        id='k8s-adopt-hybrid-wl'
                        data-testid='k8s-adopt-hybrid-wl'
                        label={t('cluster.k8s.hybridWorkloadName')}
                        value={form.hybrid_workload_name}
                        onChange={(e) =>
                          onChange((prev) => ({
                            ...prev,
                            hybrid_workload_name: e.target.value,
                          }))
                        }
                        className='font-mono text-xs'
                      />
                      <Select
                        id='k8s-adopt-hybrid-kind'
                        label={t('cluster.k8s.hybridWorkloadKind')}
                        value={form.master_workload_kind || 'StatefulSet'}
                        options={[
                          {value: 'StatefulSet', label: 'StatefulSet'},
                          {value: 'Deployment', label: 'Deployment'},
                        ]}
                        onValueChange={(v) =>
                          onChange((prev) => ({...prev, master_workload_kind: v}))
                        }
                      />
                    </>
                  ) : (
                    <>
                      <Input
                        id='k8s-adopt-master-wl'
                        label={t('cluster.k8s.masterWorkloadName')}
                        value={form.master_workload_name}
                        onChange={(e) =>
                          onChange((prev) => ({
                            ...prev,
                            master_workload_name: e.target.value,
                          }))
                        }
                        className='font-mono text-xs'
                      />
                      <Select
                        id='k8s-adopt-master-kind'
                        label={t('cluster.k8s.masterWorkloadKind')}
                        value={form.master_workload_kind || 'StatefulSet'}
                        options={[
                          {value: 'StatefulSet', label: 'StatefulSet'},
                          {value: 'Deployment', label: 'Deployment'},
                        ]}
                        onValueChange={(v) =>
                          onChange((prev) => ({...prev, master_workload_kind: v}))
                        }
                      />
                      <Input
                        id='k8s-adopt-worker-wl'
                        label={t('cluster.k8s.workerWorkloadName')}
                        value={form.worker_workload_name}
                        onChange={(e) =>
                          onChange((prev) => ({
                            ...prev,
                            worker_workload_name: e.target.value,
                          }))
                        }
                        className='font-mono text-xs'
                      />
                      <Select
                        id='k8s-adopt-worker-kind'
                        label={t('cluster.k8s.workerWorkloadKind')}
                        value={form.worker_workload_kind || 'StatefulSet'}
                        options={[
                          {value: 'StatefulSet', label: 'StatefulSet'},
                          {value: 'Deployment', label: 'Deployment'},
                        ]}
                        onValueChange={(v) =>
                          onChange((prev) => ({...prev, worker_workload_kind: v}))
                        }
                      />
                    </>
                  )}
                  <K8sResourceCombobox
                    id='k8s-adopt-configmap'
                    mode='single'
                    label={t('cluster.k8s.configmapName')}
                    value={form.configmap_name}
                    options={configMaps}
                    inputClassName='font-mono text-xs'
                    data-testid='k8s-adopt-configmap'
                    onChange={(v) =>
                      onChange((prev) => ({
                        ...prev,
                        configmap_name: v,
                      }))
                    }
                  />
                  <Input
                    id='k8s-adopt-label-selector'
                    label={t('cluster.k8s.labelSelector')}
                    value={form.label_selector}
                    onChange={(e) =>
                      onChange((prev) => ({
                        ...prev,
                        label_selector: e.target.value,
                      }))
                    }
                    placeholder='app=seatunnel'
                    className='font-mono text-xs'
                  />
                  <Input
                    id='k8s-adopt-image'
                    label={t('cluster.k8s.image')}
                    description={t('cluster.k8s.optionalImageHint')}
                    value={form.image}
                    onChange={(e) =>
                      onChange((prev) => ({...prev, image: e.target.value}))
                    }
                    placeholder='apache/seatunnel:3.1.0'
                    className='font-mono text-xs'
                  />
                  <Input
                    id='k8s-adopt-version'
                    data-testid='k8s-adopt-version'
                    label={t('cluster.k8s.version')}
                    description={t('cluster.k8s.versionAutoHint')}
                    value={form.version}
                    onChange={(e) =>
                      onChange((prev) => ({...prev, version: e.target.value}))
                    }
                    placeholder='3.1.0'
                    className='font-mono text-xs tabular-nums'
                  />
                  <Input
                    id='k8s-adopt-metrics-port'
                    type='number'
                    label={t('cluster.k8s.metricsPort')}
                    value={form.metrics_port > 0 ? String(form.metrics_port) : ''}
                    onChange={(e) =>
                      onChange((prev) => ({
                        ...prev,
                        metrics_port: Number(e.target.value) || 0,
                      }))
                    }
                    min={1}
                    max={65535}
                    placeholder={String(form.master_http_port || 8080)}
                    className='font-mono text-xs tabular-nums'
                  />
                  {form.deployment_mode !== 'hybrid' ? (
                    <Input
                      id='k8s-adopt-worker-metrics-port'
                      type='number'
                      label={t('cluster.k8s.workerMetricsPort')}
                      value={
                        form.worker_metrics_port > 0
                          ? String(form.worker_metrics_port)
                          : ''
                      }
                      onChange={(e) =>
                        onChange((prev) => ({
                          ...prev,
                          worker_metrics_port: Number(e.target.value) || 0,
                        }))
                      }
                      min={1}
                      max={65535}
                      placeholder={String(
                        form.metrics_port || form.master_http_port || 8080,
                      )}
                      className='font-mono text-xs tabular-nums'
                    />
                  ) : null}
                  <Input
                    id='k8s-adopt-metrics-path'
                    label={t('cluster.k8s.metricsPath')}
                    value={form.metrics_path}
                    onChange={(e) =>
                      onChange((prev) => ({
                        ...prev,
                        metrics_path: e.target.value,
                      }))
                    }
                    placeholder='/metrics'
                    className='font-mono text-xs'
                  />
                </div>
                {isExternalMode && hasDetectedNodePort ? (
                  <Input
                    id='k8s-adopt-external-url-override'
                    label={t('cluster.k8s.externalBaseUrlOverride')}
                    value={form.external_base_url}
                    onChange={(e) =>
                      onChange((prev) => ({
                        ...prev,
                        external_base_url: e.target.value,
                      }))
                    }
                    placeholder={t('cluster.k8s.externalBaseUrlOverridePlaceholder')}
                    className='font-mono text-xs'
                  />
                ) : null}
              </div>
            </div>
          </div>
        </div>
      </section>
    </div>
  );
}
