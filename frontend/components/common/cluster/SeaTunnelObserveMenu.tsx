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

import {useState} from 'react';
import {useTranslations} from 'next-intl';
import {ChevronDown, Telescope} from 'lucide-react';
import {Button} from '@/components/arc/button/button';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import {Tooltip, TooltipContent, TooltipTrigger} from '@/components/ui/tooltip';
import {withAppBasePath} from '@/lib/app-path';
import {cn} from '@/lib/utils';
import services from '@/lib/services';
import type {ClusterWebUIEndpoints} from '@/lib/services/cluster';

const ENDPOINTS_TTL_MS = 60_000;
const endpointsCache = new Map<number, {at: number; data: ClusterWebUIEndpoints}>();

export function buildObserveURL(
  baseURL: string,
  jobPathTemplate: string,
  engineJobId?: string,
): string {
  if (!baseURL) {
    return '';
  }
  const base = withAppBasePath(baseURL.endsWith('/') ? baseURL : `${baseURL}/`);
  const jobId = String(engineJobId ?? '').trim();
  if (!jobId) {
    return base;
  }
  return base + (jobPathTemplate || '#/jobs/{job_id}').replace('{job_id}', encodeURIComponent(jobId));
}

async function loadEndpoints(clusterId: number): Promise<ClusterWebUIEndpoints> {
  const cached = endpointsCache.get(clusterId);
  if (cached && Date.now() - cached.at < ENDPOINTS_TTL_MS) {
    return cached.data;
  }
  const data = await services.cluster.getWebUIEndpoints(clusterId);
  endpointsCache.set(clusterId, {at: Date.now(), data});
  return data;
}

export function SeaTunnelObserveMenu({
  clusterId,
  engineJobId,
  variant = 'icon',
  align = 'end',
  className,
  triggerHint,
}: {
  clusterId: number;
  engineJobId?: string;
  variant?: 'icon' | 'button';
  align?: 'start' | 'end';
  className?: string;
  triggerHint?: string;
}) {
  const t = useTranslations('cluster.observe');
  const [endpoints, setEndpoints] = useState<ClusterWebUIEndpoints | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const handleOpenChange = (open: boolean) => {
    if (!open || loading || !clusterId) {
      return;
    }
    setLoading(true);
    loadEndpoints(clusterId)
      .then((data) => {
        setEndpoints(data);
        setError(null);
      })
      .catch((err) => setError(err instanceof Error ? err.message : String(err)))
      .finally(() => setLoading(false));
  };

  const open = (url: string) => {
    if (url) {
      window.open(url, '_blank', 'noopener,noreferrer');
    }
  };

  const proxyURL = endpoints
    ? buildObserveURL(endpoints.proxy_base_url, endpoints.job_path_template, engineJobId)
    : '';
  const nativeURL = endpoints
    ? buildObserveURL(endpoints.native_base_url, endpoints.job_path_template, engineJobId)
    : '';

  const trigger =
    variant === 'icon' ? (
      <Button
        type='button'
        size='sm'
        variant='ghost'
        iconOnly
        className={cn('text-muted-foreground hover:text-foreground', className)}
        aria-label={t('open')}
        data-testid='seatunnel-observe-trigger'
        onClick={(event) => event.stopPropagation()}
      >
        <Telescope className='size-3.5' aria-hidden />
      </Button>
    ) : (
      <Button
        type='button'
        size='sm'
        variant='secondary'
        className={className}
        data-testid='seatunnel-observe-trigger'
        onClick={(event) => event.stopPropagation()}
      >
        <Telescope className='size-3.5' aria-hidden />
        {t('open')}
        <ChevronDown className='size-3.5 opacity-70' aria-hidden />
      </Button>
    );

  return (
    <DropdownMenu onOpenChange={handleOpenChange}>
      {variant === 'icon' ? (
        <Tooltip>
          <TooltipTrigger asChild>
            <DropdownMenuTrigger asChild>{trigger}</DropdownMenuTrigger>
          </TooltipTrigger>
          <TooltipContent side='top' className='max-w-xs space-y-1 text-xs leading-relaxed'>
            <p>{t('open')}</p>
            <p className='opacity-80'>{t('webUiFeaturesHint')}</p>
          </TooltipContent>
        </Tooltip>
      ) : (
        <Tooltip>
          <TooltipTrigger asChild>
            <DropdownMenuTrigger asChild>{trigger}</DropdownMenuTrigger>
          </TooltipTrigger>
          <TooltipContent side='top' className='max-w-xs space-y-1 text-xs leading-relaxed'>
            {triggerHint ? <p>{triggerHint}</p> : null}
            <p>{t('webUiFeaturesHint')}</p>
          </TooltipContent>
        </Tooltip>
      )}
      <DropdownMenuContent
        align={align}
        className='min-w-[260px] max-w-[360px]'
        onClick={(event) => event.stopPropagation()}
      >
        <DropdownMenuLabel className='truncate text-xs'>
          {engineJobId ? t('jobTitle', {id: engineJobId}) : t('clusterTitle')}
        </DropdownMenuLabel>
        <DropdownMenuSeparator />
        {loading && !endpoints ? (
          <DropdownMenuItem disabled className='text-xs'>
            {t('loading')}
          </DropdownMenuItem>
        ) : error ? (
          <DropdownMenuItem disabled className='whitespace-normal text-xs text-destructive'>
            {error}
          </DropdownMenuItem>
        ) : endpoints && !endpoints.available ? (
          <DropdownMenuItem disabled className='whitespace-normal text-xs'>
            {t(`reason.${endpoints.reason || 'no_webui_node'}`)}
          </DropdownMenuItem>
        ) : endpoints ? (
          <>
            <Tooltip>
              <TooltipTrigger asChild>
                <DropdownMenuItem onClick={() => open(proxyURL)} data-testid='seatunnel-observe-proxy'>
                  <div className='flex min-w-0 flex-col gap-0.5'>
                    <span>{t('viaProxy')}</span>
                    <span className='truncate font-mono text-[11px] text-muted-foreground'>{proxyURL}</span>
                  </div>
                </DropdownMenuItem>
              </TooltipTrigger>
              <TooltipContent side='left' className='max-w-[240px] text-xs'>
                {t('viaProxyHint')}
              </TooltipContent>
            </Tooltip>
            <Tooltip>
              <TooltipTrigger asChild>
                <DropdownMenuItem
                  aria-disabled={!nativeURL || undefined}
                  className={cn(!nativeURL && 'opacity-50')}
                  onSelect={(event) => {
                    if (!nativeURL) {
                      event.preventDefault();
                      return;
                    }
                    open(nativeURL);
                  }}
                  data-testid='seatunnel-observe-native'
                >
                  <div className='flex min-w-0 flex-col gap-0.5'>
                    <span>{t('native')}</span>
                    <span className='truncate font-mono text-[11px] text-muted-foreground'>{nativeURL || '-'}</span>
                  </div>
                </DropdownMenuItem>
              </TooltipTrigger>
              <TooltipContent side='left' className='max-w-[240px] text-xs'>
                {nativeURL ? t('nativeHint') : t('nativeUnavailableHint')}
              </TooltipContent>
            </Tooltip>
          </>
        ) : null}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
