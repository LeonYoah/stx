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

import {useTranslations} from 'next-intl';
import {HelpCircle} from 'lucide-react';
import {Input} from '@/components/arc/input/input';
import {Select} from '@/components/arc/select/select';
import {Tooltip} from '@/components/arc/tooltip/tooltip';
import {NeutralChip, SoftChip} from '@/components/common/layout';
import {deriveProxyContainerMemory} from '@/lib/k8s-proxy-memory';

export const PROXY_HEAP_CHOICES = [
  {value: '512m', label: '512 MB'},
  {value: '1024m', label: '1024 MB'},
  {value: '2048m', label: '2048 MB'},
  {value: '4096m', label: '4096 MB'},
] as const;

export const K8S_NODEPORT_MIN = 30000;
export const K8S_NODEPORT_MAX = 32767;

export function deriveLinkedProxyNodePort(
  portRaw: string,
  accessMode: 'in_cluster' | 'external',
  preservedNodePort?: string,
): number {
  if (accessMode !== 'external') {
    return 0;
  }
  const port = parseInt(portRaw, 10);
  if (port >= K8S_NODEPORT_MIN && port <= K8S_NODEPORT_MAX) {
    return port;
  }
  const legacy = parseInt(preservedNodePort || '', 10);
  if (legacy >= K8S_NODEPORT_MIN && legacy <= K8S_NODEPORT_MAX) {
    return legacy;
  }
  return 0;
}

export interface K8sJavaProxySectionProps {
  accessMode: 'in_cluster' | 'external';
  port: string;
  nodePort?: string;
  heap: string;
  externalUrl: string;
  onChangePort: (nextPort: string, linkedNodePort: string) => void;
  onChangeHeap: (nextHeap: string) => void;
  onChangeExternalUrl: (nextUrl: string) => void;
  sectionTestId?: string;
  portTestId?: string;
  heapTestId?: string;
  externalUrlTestId?: string;
  derivedMemoryTestId?: string;
  linkageHintTestId?: string;
  className?: string;
}

export function K8sJavaProxySection({
  accessMode,
  port,
  nodePort,
  heap,
  externalUrl,
  onChangePort,
  onChangeHeap,
  onChangeExternalUrl,
  sectionTestId = 'k8s-proxy-section',
  portTestId = 'k8s-proxy-port',
  heapTestId = 'k8s-proxy-heap',
  externalUrlTestId = 'k8s-proxy-external-url',
  derivedMemoryTestId = 'k8s-proxy-derived-memory',
  linkageHintTestId = 'k8s-proxy-port-linkage-hint',
  className,
}: K8sJavaProxySectionProps) {
  const t = useTranslations();
  const proxyMem = deriveProxyContainerMemory(`-Xmx${heap}`);
  const portNum = parseInt(port, 10) || 18080;
  const inNodePortRange = portNum >= K8S_NODEPORT_MIN && portNum <= K8S_NODEPORT_MAX;
  const legacyNodePortNum = parseInt(nodePort || '', 10);
  const hasLegacyNodePort =
    !inNodePortRange &&
    legacyNodePortNum >= K8S_NODEPORT_MIN &&
    legacyNodePortNum <= K8S_NODEPORT_MAX;

  const handlePortChange = (raw: string) => {
    const parsed = parseInt(raw, 10);
    const linked =
      accessMode === 'external' && parsed >= K8S_NODEPORT_MIN && parsed <= K8S_NODEPORT_MAX
        ? String(parsed)
        : '';
    onChangePort(raw, linked);
  };

  return (
    <section className={className || 'space-y-2.5 border-t-[0.5px] border-border/80 pt-3'} data-testid={sectionTestId}>
      <div className='flex flex-wrap items-center gap-1.5'>
        <h3 className='text-xs font-semibold text-foreground'>{t('cluster.k8s.proxyTitle')}</h3>
        <NeutralChip>{t('cluster.k8s.appJavaProxyRequiredBadge')}</NeutralChip>
        {accessMode === 'external' ? (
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
          value={port}
          onChange={(event) => handlePortChange(event.target.value)}
          placeholder='18080'
          className='font-mono tabular-nums'
          data-testid={portTestId}
        />
        <Select
          label={t('cluster.k8s.proxyHeap')}
          value={heap}
          onValueChange={onChangeHeap}
          options={[...PROXY_HEAP_CHOICES]}
          data-testid={heapTestId}
        />
      </div>

      {accessMode === 'external' ? (
        <div className='space-y-1.5'>
          <p
            className='text-[11px] text-muted-foreground tabular-nums'
            data-testid={linkageHintTestId}
          >
            {inNodePortRange
              ? t('cluster.k8s.proxyPortLinkedHint', {port: portNum})
              : hasLegacyNodePort
                ? t('cluster.k8s.proxyPortLegacyNodePortHint', {
                    port: portNum,
                    nodePort: legacyNodePortNum,
                  })
                : t('cluster.k8s.proxyPortAutoNodePortHint', {port: portNum})}
          </p>
          <Input
            label={t('cluster.k8s.proxyExternalUrlOverride')}
            value={externalUrl}
            onChange={(event) => onChangeExternalUrl(event.target.value)}
            placeholder={t('cluster.k8s.proxyExternalUrlOverridePlaceholder')}
            data-testid={externalUrlTestId}
          />
        </div>
      ) : null}

      <p
        className='text-[11px] text-muted-foreground tabular-nums'
        data-testid={derivedMemoryTestId}
      >
        {t('cluster.k8s.proxyDerivedMemory', {
          limit: `${proxyMem.limitMi} MB`,
          request: `${proxyMem.requestMi} MB`,
        })}
      </p>
    </section>
  );
}
