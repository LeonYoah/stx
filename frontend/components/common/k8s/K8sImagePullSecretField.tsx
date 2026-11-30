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

import {useEffect, useMemo, useRef, useState} from 'react';
import {useTranslations} from 'next-intl';
import {CheckCircle2, ChevronRight} from 'lucide-react';
import {Input} from '@/components/arc/input/input';
import {Select} from '@/components/arc/select/select';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {
  listContainerRegistries,
  parseImageRef,
  type ContainerRegistry,
} from '@/lib/services/installer/registry.service';
import services from '@/lib/services';

export type K8sImagePullStrategy = 'auto' | 'cluster_global' | 'manual';

export interface K8sImagePullSecretFieldProps {
  hostId: number;
  namespace: string;
  image: string;
  serviceAccount?: string;
  strategy: K8sImagePullStrategy;
  secretName: string;
  onChange: (next: {strategy: K8sImagePullStrategy; secretName: string}) => void;
  testIdPrefix?: string;
}

const DOCKER_HUB_HOST = 'docker.io';

export function K8sImagePullSecretField({
  hostId,
  namespace,
  image,
  serviceAccount,
  strategy,
  secretName,
  onChange,
  testIdPrefix = 'k8s-pull-secret',
}: K8sImagePullSecretFieldProps) {
  const t = useTranslations();
  const [registries, setRegistries] = useState<ContainerRegistry[]>([]);
  const [saPullSecrets, setSaPullSecrets] = useState<string[]>([]);
  const [namespaceSecrets, setNamespaceSecrets] = useState<string[]>([]);
  const [hostCanManageSecrets, setHostCanManageSecrets] = useState<boolean | null>(null);
  const [manualExpanded, setManualExpanded] = useState(false);

  const onChangeRef = useRef(onChange);
  onChangeRef.current = onChange;

  useEffect(() => {
    let active = true;
    listContainerRegistries()
      .then((items) => {
        if (active && Array.isArray(items)) {
          setRegistries(items);
        }
      })
      .catch(() => {
        if (active) {
          setRegistries([]);
        }
      });
    return () => {
      active = false;
    };
  }, []);

  const parsedImage = useMemo(() => parseImageRef(image), [image]);
  const imageHost = parsedImage?.host?.toLowerCase() || '';
  const matchedRegistry = useMemo(
    () => registries.find((item) => item.host.toLowerCase() === imageHost) || null,
    [imageHost, registries],
  );

  const isPrivateOrCredentialed = useMemo(() => {
    if (!image.trim() || !imageHost) {
      return false;
    }
    if (matchedRegistry?.has_auth) {
      return true;
    }
    if (imageHost === DOCKER_HUB_HOST) {
      return false;
    }
    return true;
  }, [image, imageHost, matchedRegistry]);

  const isManualMode = strategy === 'manual' || secretName.trim().length > 0;
  const isExpanded = isPrivateOrCredentialed || manualExpanded || isManualMode;
  const effectiveSA = (serviceAccount || '').trim() || 'default';

  useEffect(() => {
    if (!isExpanded || !hostId || !namespace.trim()) {
      setSaPullSecrets([]);
      setNamespaceSecrets([]);
      setHostCanManageSecrets(null);
      return;
    }
    let active = true;
    const ns = namespace.trim();
    services.host
      .listK8sNamespaceObjects(hostId, ns, 'sa_pull_secrets', {sa: effectiveSA})
      .then((list) => {
        if (active && Array.isArray(list)) {
          setSaPullSecrets(list);
        }
      })
      .catch(() => {
        if (active) {
          setSaPullSecrets([]);
        }
      });
    services.host
      .listK8sNamespaceObjects(hostId, ns, 'secrets')
      .then((list) => {
        if (active && Array.isArray(list)) {
          setNamespaceSecrets(list);
        }
      })
      .catch(() => {
        if (active) {
          setNamespaceSecrets([]);
        }
      });
    services.host
      .listK8sNamespaceObjects(hostId, ns, 'rbac_capabilities')
      .then((caps) => {
        if (active) {
          setHostCanManageSecrets(Array.isArray(caps) && caps.includes('manage_secrets'));
        }
      })
      .catch(() => {
        if (active) {
          setHostCanManageSecrets(null);
        }
      });
    return () => {
      active = false;
    };
  }, [effectiveSA, hostId, namespace, isExpanded]);

  const saHasBoundSecrets = saPullSecrets.length > 0;

  const desiredAutoStrategy: K8sImagePullStrategy =
    isPrivateOrCredentialed && !saHasBoundSecrets && hostCanManageSecrets === false
      ? 'cluster_global'
      : 'auto';

  useEffect(() => {
    if (strategy === 'manual' || secretName.trim()) {
      return;
    }
    if (strategy !== desiredAutoStrategy) {
      onChangeRef.current({strategy: desiredAutoStrategy, secretName: ''});
    }
  }, [desiredAutoStrategy, secretName, strategy]);

  if (!isExpanded) {
    return (
      <div className='pt-0.5'>
        <button
          type='button'
          className='inline-flex items-center gap-1 text-xs text-muted-foreground transition-colors hover:text-foreground'
          onClick={() => setManualExpanded(true)}
          data-testid={`${testIdPrefix}-public-toggle`}
        >
          <ChevronRight className='size-3.5 shrink-0' aria-hidden />
          <span>{t('cluster.k8s.pullSecretPublicCollapsed')}</span>
        </button>
      </div>
    );
  }

  const showCompactSADetected =
    saHasBoundSecrets &&
    !isManualMode &&
    !manualExpanded;

  if (showCompactSADetected) {
    return (
      <div
        className='flex flex-wrap items-center justify-between gap-2 rounded-[var(--radius-control)] border border-emerald-500/25 bg-emerald-500/5 px-3 py-2 text-xs'
        data-testid={`${testIdPrefix}-sa-detected`}
      >
        <div className='flex min-w-0 items-center gap-1.5 text-emerald-700 dark:text-emerald-300'>
          <CheckCircle2 className='size-3.5 shrink-0' aria-hidden />
          <span className='truncate'>
            {t('cluster.k8s.pullSecretSaDetected', {
              sa: effectiveSA,
              secrets: saPullSecrets.join(', '),
            })}
          </span>
        </div>
        <button
          type='button'
          className='shrink-0 text-[11px] font-medium text-muted-foreground underline-offset-2 hover:text-foreground hover:underline'
          onClick={() => setManualExpanded(true)}
          data-testid={`${testIdPrefix}-override-btn`}
        >
          {t('cluster.k8s.pullSecretOverrideAction')}
        </button>
      </div>
    );
  }

  const uiMode: 'auto' | 'manual' = isManualMode ? 'manual' : 'auto';
  const autoHint = saHasBoundSecrets
    ? t('cluster.k8s.pullSecretSaDetected', {
        sa: effectiveSA,
        secrets: saPullSecrets.join(', '),
      })
    : !isPrivateOrCredentialed
      ? t('cluster.k8s.pullStrategyAutoPublicHint')
      : matchedRegistry?.has_auth
        ? hostCanManageSecrets === false
          ? t('cluster.k8s.pullStrategyAutoNoSecretRbacHint', {host: matchedRegistry.host})
          : t('cluster.k8s.pullStrategyAutoRegistryHint', {host: matchedRegistry.host})
        : hostCanManageSecrets === false
          ? t('cluster.k8s.pullStrategyClusterGlobalHint')
          : t('cluster.k8s.pullStrategyAutoDefaultHint');

  const canCollapse =
    uiMode === 'auto' &&
    manualExpanded &&
    (saHasBoundSecrets || !isPrivateOrCredentialed);

  return (
    <div
      className='space-y-2 border-t-[0.5px] border-border/80 pt-3'
      data-testid={`${testIdPrefix}-section`}
    >
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <span className='text-xs font-medium text-foreground'>
          {t('cluster.k8s.pullCredentialTitle')}
        </span>
        {canCollapse ? (
          <button
            type='button'
            className='text-[11px] text-muted-foreground hover:text-foreground'
            onClick={() => setManualExpanded(false)}
          >
            {saHasBoundSecrets
              ? t('cluster.k8s.pullSecretUseSaDefault')
              : t('cluster.k8s.pullSecretCollapseAction')}
          </button>
        ) : null}
      </div>

      <SegmentedControl
        label={t('cluster.k8s.pullCredentialTitle')}
        value={uiMode}
        onValueChange={(next) => {
          if (next === 'manual') {
            onChange({strategy: 'manual', secretName});
          } else {
            onChange({strategy: desiredAutoStrategy, secretName: ''});
          }
        }}
        options={[
          {value: 'auto', label: t('cluster.k8s.pullStrategyAuto')},
          {value: 'manual', label: t('cluster.k8s.pullStrategyManual')},
        ]}
        data-testid={`${testIdPrefix}-strategy`}
      />

      {uiMode === 'auto' ? (
        <p className='text-[11px] text-muted-foreground' data-testid={`${testIdPrefix}-hint`}>
          {autoHint}
        </p>
      ) : namespaceSecrets.length > 0 &&
        (!secretName.trim() || namespaceSecrets.includes(secretName.trim())) ? (
        <Select
          label={t('cluster.k8s.imagePullSecrets')}
          value={secretName}
          onValueChange={(next) => onChange({strategy: 'manual', secretName: next})}
          placeholder={t('cluster.k8s.pullSecretPlaceholder')}
          options={namespaceSecrets.map((name) => ({value: name, label: name}))}
          data-testid={`${testIdPrefix}-select`}
        />
      ) : (
        <Input
          label={t('cluster.k8s.imagePullSecrets')}
          value={secretName}
          onChange={(event) =>
            onChange({strategy: 'manual', secretName: event.target.value})
          }
          placeholder={t('cluster.k8s.pullSecretPlaceholder')}
          className='font-mono text-xs'
          data-testid={`${testIdPrefix}-input`}
        />
      )}
    </div>
  );
}
