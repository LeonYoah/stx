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

import {useState, useEffect, useCallback, useRef, useId} from 'react';
import {useTranslations} from 'next-intl';
import {Button} from '@/components/ui/button';
import {Badge} from '@/components/ui/badge';
import {toast} from '@/lib/toast';
import {Check, ChevronDown, Cpu, MemoryStick, ShieldCheck} from 'lucide-react';
import {
  AnimatedExternalLinkIcon as ExternalLink,
  AnimatedRefreshCwIcon as RefreshCw,
  AnimatedServerIcon as Server,
  AnimatedSparklesIcon as Sparkles,
  AnimatedTerminalIcon as Terminal,
} from '@/components/icons/animated';
import services from '@/lib/services';
import {
  AgentEndpointStatus,
  AgentStatus,
  HostInfo,
  HostStatus,
} from '@/lib/services/host/types';
import {formatTimeTz} from '@/lib/timezone';
import {CopyButton} from '@/components/arc/copy-button/copy-button';
import {Input} from '@/components/arc/input/input';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {cn} from '@/lib/utils';

interface HostInstallGuideContentProps {
  host: HostInfo;
  onConnected?: (updatedHost: HostInfo) => void;
  onViewDetail?: (host: HostInfo) => void;
  onClose?: () => void;
}

function isHostAgentConnected(h: HostInfo): boolean {
  if (h.is_online) {
    return true;
  }
  if (h.status === HostStatus.CONNECTED) {
    return true;
  }
  return (
    h.agent_status === AgentStatus.INSTALLED && Boolean(h.last_heartbeat)
  );
}

function formatBytes(bytes?: number): string {
  if (!bytes) {return '-';}
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let val = bytes;
  let idx = 0;
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024;
    idx++;
  }
  return `${val.toFixed(1)} ${units[idx]}`;
}

function detectBrowserOrigin(): string {
  if (typeof window === 'undefined' || !window.location) {
    return '';
  }
  const {protocol, hostname, origin} = window.location;
  if (protocol !== 'http:' && protocol !== 'https:') {
    return '';
  }
  const lower = hostname.toLowerCase();
  if (
    !lower ||
    lower === 'localhost' ||
    lower === '127.0.0.1' ||
    lower === '::1' ||
    lower === '[::1]' ||
    lower.endsWith('.svc') ||
    lower.endsWith('.svc.cluster.local')
  ) {
    return '';
  }
  return origin;
}

export function HostInstallGuideContent({
  host,
  onConnected,
  onViewDetail,
  onClose,
}: HostInstallGuideContentProps) {
  const t = useTranslations();
  const httpInputId = useId();
  const grpcInputId = useId();
  const [installCommand, setInstallCommand] = useState<string>('');
  const [endpointStatus, setEndpointStatus] =
    useState<AgentEndpointStatus | null>(null);
  const [loadingCommand, setLoadingCommand] = useState<boolean>(true);
  const [redetecting, setRedetecting] = useState<boolean>(false);
  const [exposeMethod, setExposeMethod] = useState<'node_port' | 'load_balancer'>('node_port');
  const [manualOpen, setManualOpen] = useState<boolean>(false);
  const [manualHTTP, setManualHTTP] = useState<string>('');
  const [manualGRPC, setManualGRPC] = useState<string>('');
  const [savingEndpoint, setSavingEndpoint] = useState<boolean>(false);
  const [currentHost, setCurrentHost] = useState<HostInfo>(host);
  const [checkingHeartbeat, setCheckingHeartbeat] = useState<boolean>(false);
  const isMountedRef = useRef<boolean>(true);
  const pollingTimerRef = useRef<NodeJS.Timeout | null>(null);
  const wasConnectedRef = useRef<boolean>(isHostAgentConnected(host));

  const loadInstallCommand = useCallback(async (opts?: {silent?: boolean}) => {
    if (!opts?.silent) {
      setLoadingCommand(true);
    }
    try {
      const result = await services.host.getInstallCommandSafe(host.id);
      if (result.success && result.data && isMountedRef.current) {
        setInstallCommand(result.data.command);
        const ep = result.data.endpoint ?? null;
        setEndpointStatus(ep);
        if (ep) {
          setManualHTTP(ep.override_http_url || '');
          setManualGRPC(ep.override_grpc_addr || '');
          if (ep.service_node_port && !ep.grpc_exposed && !ep.override_grpc_addr) {
            setManualOpen(true);
          }
        }
      }
    } catch (err) {
      console.error('Failed to load install command:', err);
    } finally {
      if (isMountedRef.current) {
        setLoadingCommand(false);
        setRedetecting(false);
      }
    }
  }, [host.id]);

  const checkHeartbeat = useCallback(
    async (silent = false) => {
      if (!silent) {
        setCheckingHeartbeat(true);
      }
      try {
        const result = await services.host.getHostSafe(host.id);
        if (result.success && result.data && isMountedRef.current) {
          const updated = result.data;
          setCurrentHost(updated);
          const connected = isHostAgentConnected(updated);
          if (connected && !wasConnectedRef.current) {
            wasConnectedRef.current = true;
            toast.success(t('host.installGuide.connectedSuccess'));
            onConnected?.(updated);
          }
        }
      } catch (err) {
        console.error('Failed to check heartbeat:', err);
      } finally {
        if (!silent && isMountedRef.current) {
          setCheckingHeartbeat(false);
        }
      }
    },
    [host.id, onConnected, t],
  );

  useEffect(() => {
    isMountedRef.current = true;
    void loadInstallCommand();
    return () => {
      isMountedRef.current = false;
    };
  }, [loadInstallCommand]);

  const isConnected = isHostAgentConnected(currentHost);

  useEffect(() => {
    if (isConnected) {
      if (pollingTimerRef.current) {
        clearInterval(pollingTimerRef.current);
        pollingTimerRef.current = null;
      }
      return;
    }

    void checkHeartbeat(true);
    pollingTimerRef.current = setInterval(() => {
      void checkHeartbeat(true);
    }, 3000);

    return () => {
      if (pollingTimerRef.current) {
        clearInterval(pollingTimerRef.current);
        pollingTimerRef.current = null;
      }
    };
  }, [checkHeartbeat, isConnected]);

  const handleRedetectEndpoint = async () => {
    setRedetecting(true);
    await loadInstallCommand({silent: true});
  };

  const handleSaveEndpoint = async (externalURL: string, grpcAddr: string) => {
    setSavingEndpoint(true);
    try {
      const result = await services.host.updateAgentEndpointSafe({
        external_url: externalURL.trim(),
        grpc_addr: grpcAddr.trim(),
      });
      if (!result.success) {
        toast.error(result.error || t('host.installGuide.k8sEndpointSaveFailed'));
        return;
      }
      toast.success(t('host.installGuide.k8sEndpointSaved'));
      await loadInstallCommand({silent: true});
    } finally {
      if (isMountedRef.current) {
        setSavingEndpoint(false);
      }
    }
  };

  const suggestedOrigin =
    endpointStatus?.suggested_http_url || detectBrowserOrigin();
  const exposeCmd =
    exposeMethod === 'load_balancer'
      ? endpointStatus?.expose_commands?.load_balancer || ''
      : endpointStatus?.expose_commands?.node_port || '';
  const hasManualOverride = Boolean(
    endpointStatus?.override_http_url || endpointStatus?.override_grpc_addr,
  );

  const renderManualOverrideForm = () => (
    <div
      className='space-y-2.5 pt-2.5 border-t-[0.5px] border-border/70'
      data-testid='k8s-endpoint-manual-form'
    >
      <div className='grid grid-cols-1 sm:grid-cols-2 gap-2.5'>
        <div className='space-y-1'>
          <label
            htmlFor={httpInputId}
            className='block text-[11px] font-medium text-foreground'
          >
            {t('host.installGuide.k8sHttpInputLabel')}
          </label>
          <Input
            id={httpInputId}
            value={manualHTTP}
            onChange={(e) => setManualHTTP(e.target.value)}
            placeholder={suggestedOrigin || 'https://stx.example.com'}
            className='font-mono text-xs h-8'
            data-testid='k8s-endpoint-http-input'
          />
        </div>
        <div className='space-y-1'>
          <label
            htmlFor={grpcInputId}
            className='block text-[11px] font-medium text-foreground'
          >
            {t('host.installGuide.k8sGrpcInputLabel')}
          </label>
          <Input
            id={grpcInputId}
            value={manualGRPC}
            onChange={(e) => setManualGRPC(e.target.value)}
            placeholder={
              endpointStatus?.service_node_port
                ? `<k8s-node-ip>:${endpointStatus.service_node_port}`
                : '10.0.0.10:30890'
            }
            className='font-mono text-xs h-8'
            data-testid='k8s-endpoint-grpc-input'
          />
        </div>
      </div>
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <span className='text-[11px] text-muted-foreground'>
          {t('host.installGuide.k8sManualHint')}
        </span>
        <div className='flex items-center gap-2'>
          {hasManualOverride ? (
            <Button
              type='button'
              variant='ghost'
              size='sm'
              disabled={savingEndpoint}
              onClick={() => void handleSaveEndpoint('', '')}
              className='h-7 px-2 text-xs text-muted-foreground'
              data-testid='k8s-endpoint-clear'
            >
              {t('host.installGuide.k8sEndpointReset')}
            </Button>
          ) : null}
          <Button
            type='button'
            size='sm'
            disabled={savingEndpoint}
            onClick={() => void handleSaveEndpoint(manualHTTP, manualGRPC)}
            className='h-7 px-3 text-xs'
            data-testid='k8s-endpoint-save'
          >
            {t('common.save')}
          </Button>
        </div>
      </div>
    </div>
  );

  return (
    <div className='space-y-4'>
      <div className='flex items-center justify-between p-3 rounded-lg border bg-muted/20 text-xs'>
        <div className='flex items-center gap-2'>
          <Server className='h-4 w-4 text-primary shrink-0' />
          <span className='font-medium text-foreground'>{currentHost.name}</span>
          <span className='text-muted-foreground font-mono'>
            ({currentHost.ip_address || '-'})
          </span>
        </div>
        <div className='flex items-center gap-1.5'>
          {isConnected ? (
            <Badge
              variant='default'
              className='bg-emerald-500/15 text-emerald-600 dark:text-emerald-400 border-emerald-500/30 gap-1 font-medium'
            >
              <span className='relative flex h-2 w-2'>
                <span className='animate-ping absolute inline-flex h-full w-full rounded-full bg-emerald-400 opacity-75' />
                <span className='relative inline-flex rounded-full h-2 w-2 bg-emerald-500' />
              </span>
              {t('host.statuses.connected')}
            </Badge>
          ) : (
            <Badge
              variant='outline'
              className='border-amber-500/30 bg-amber-500/10 text-amber-600 dark:text-amber-400 gap-1'
            >
              <span className='h-1.5 w-1.5 rounded-full bg-amber-500 animate-pulse' />
              {t('host.statuses.pending')}
            </Badge>
          )}
        </div>
      </div>

      {endpointStatus?.in_kubernetes && endpointStatus.needs_setup ? (
        <div
          className='rounded-[var(--radius-control)] border-y-[0.5px] border-amber-500/35 bg-amber-500/5 px-3.5 py-3 space-y-3 text-xs'
          data-testid='k8s-agent-endpoint-setup'
        >
          <div className='flex flex-wrap items-center justify-between gap-2'>
            <div className='flex items-center gap-2 font-medium text-amber-800 dark:text-amber-300'>
              <span className='h-1.5 w-1.5 rounded-full bg-amber-500 shrink-0' />
              <span>{t('host.installGuide.k8sSetupTitle')}</span>
            </div>
            <Button
              type='button'
              variant='ghost'
              size='sm'
              disabled={redetecting || loadingCommand}
              onClick={() => void handleRedetectEndpoint()}
              className='h-7 px-2 text-xs text-muted-foreground hover:text-foreground'
              data-testid='k8s-endpoint-redetect'
            >
              <RefreshCw
                className={cn(
                  'h-3.5 w-3.5 mr-1',
                  (redetecting || loadingCommand) && 'animate-spin',
                )}
              />
              {t('host.installGuide.k8sRedetect')}
            </Button>
          </div>

          {endpointStatus.http_cluster_internal ? (
            <div className='space-y-1.5'>
              <p className='text-[11px] text-muted-foreground leading-relaxed'>
                {t('host.installGuide.k8sHttpHint')}
              </p>
              {suggestedOrigin ? (
                <Button
                  type='button'
                  variant='outline'
                  size='sm'
                  disabled={savingEndpoint}
                  onClick={() =>
                    void handleSaveEndpoint(
                      suggestedOrigin,
                      endpointStatus.override_grpc_addr || '',
                    )
                  }
                  className='h-7 px-2.5 text-xs'
                  data-testid='k8s-endpoint-apply-origin'
                >
                  {t('host.installGuide.k8sUseCurrentOrigin', {
                    origin: suggestedOrigin,
                  })}
                </Button>
              ) : null}
            </div>
          ) : null}

          {!endpointStatus.grpc_exposed ? (
            <div className='space-y-2'>
              <p className='text-[11px] text-muted-foreground leading-relaxed'>
                {endpointStatus.service_node_port
                  ? t('host.installGuide.k8sNodePortDetectedHint', {
                      port: endpointStatus.service_node_port,
                    })
                  : t('host.installGuide.k8sGrpcHint')}
              </p>
              {!endpointStatus.service_node_port && exposeCmd ? (
                <>
                  <SegmentedControl
                    value={exposeMethod}
                    onValueChange={(v) =>
                      setExposeMethod(v as 'node_port' | 'load_balancer')
                    }
                    label={t('host.installGuide.k8sExposeModeLabel')}
                    options={[
                      {
                        value: 'node_port',
                        label: 'NodePort',
                        testId: 'k8s-expose-nodeport',
                      },
                      {
                        value: 'load_balancer',
                        label: 'LoadBalancer',
                        testId: 'k8s-expose-lb',
                      },
                    ]}
                  />
                  <div className='flex items-center justify-between gap-2 rounded-[var(--radius-control)] bg-muted/60 px-3 py-2 font-mono text-[11px]'>
                    <code
                      className='overflow-x-auto whitespace-nowrap text-foreground select-all'
                      data-testid='k8s-expose-command'
                    >
                      {exposeCmd}
                    </code>
                    <CopyButton
                      value={exposeCmd}
                      label={t('common.copy')}
                      variant='plain'
                      className='h-6 shrink-0 px-2 text-[11px]'
                    />
                  </div>
                  {exposeMethod === 'node_port' ? (
                    <p className='text-[11px] text-muted-foreground'>
                      {t('host.installGuide.k8sNodePortFollowup')}
                    </p>
                  ) : null}
                </>
              ) : null}
            </div>
          ) : null}

          <div>
            <button
              type='button'
              onClick={() => setManualOpen((prev) => !prev)}
              className='inline-flex items-center gap-1 text-[11px] font-medium text-primary hover:underline'
              data-testid='k8s-endpoint-manual-toggle'
            >
              <span>{t('host.installGuide.k8sManualToggle')}</span>
              <ChevronDown
                className={cn(
                  'size-3.5 transition-transform',
                  manualOpen && 'rotate-180',
                )}
              />
            </button>
            {manualOpen ? renderManualOverrideForm() : null}
          </div>
        </div>
      ) : endpointStatus?.in_kubernetes ? (
        <div
          className='border-y-[0.5px] border-border/70 py-2 space-y-2 text-xs'
          data-testid='k8s-agent-endpoint-ready'
        >
          <div className='flex flex-wrap items-center justify-between gap-2'>
            <div className='flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px] text-muted-foreground font-mono tabular-nums'>
              <span>HTTP: {endpointStatus.http_url}</span>
              <span>gRPC: {endpointStatus.grpc_addr}</span>
            </div>
            <button
              type='button'
              onClick={() => setManualOpen((prev) => !prev)}
              className='inline-flex items-center gap-1 text-[11px] font-medium text-primary hover:underline'
              data-testid='k8s-endpoint-manual-toggle'
            >
              <span>{t('host.installGuide.k8sManualToggle')}</span>
              <ChevronDown
                className={cn(
                  'size-3.5 transition-transform',
                  manualOpen && 'rotate-180',
                )}
              />
            </button>
          </div>
          {manualOpen ? renderManualOverrideForm() : null}
        </div>
      ) : endpointStatus &&
        (endpointStatus.http_loopback || endpointStatus.needs_setup) ? (
        <div
          className='rounded-[var(--radius-control)] border-y-[0.5px] border-amber-500/35 bg-amber-500/5 px-3.5 py-3 space-y-2.5 text-xs'
          data-testid='host-agent-endpoint-setup'
        >
          <div className='flex flex-wrap items-center justify-between gap-2'>
            <div className='flex items-center gap-2 font-medium text-amber-800 dark:text-amber-300'>
              <span className='h-1.5 w-1.5 rounded-full bg-amber-500 shrink-0' />
              <span>{t('host.installGuide.hostLoopbackTitle')}</span>
            </div>
            <button
              type='button'
              onClick={() => setManualOpen((prev) => !prev)}
              className='inline-flex items-center gap-1 text-[11px] font-medium text-primary hover:underline'
              data-testid='host-endpoint-manual-toggle'
            >
              <span>{t('host.installGuide.k8sManualToggle')}</span>
              <ChevronDown
                className={cn(
                  'size-3.5 transition-transform',
                  manualOpen && 'rotate-180',
                )}
              />
            </button>
          </div>
          <p className='text-[11px] text-muted-foreground leading-relaxed'>
            {t('host.installGuide.hostLoopbackHint')}
          </p>
          {suggestedOrigin ? (
            <Button
              type='button'
              variant='outline'
              size='sm'
              disabled={savingEndpoint}
              onClick={() =>
                void handleSaveEndpoint(
                  suggestedOrigin,
                  endpointStatus.override_grpc_addr || '',
                )
              }
              className='h-7 px-2.5 text-xs'
              data-testid='host-endpoint-apply-origin'
            >
              {t('host.installGuide.k8sUseCurrentOrigin', {
                origin: suggestedOrigin,
              })}
            </Button>
          ) : null}
          {manualOpen ? renderManualOverrideForm() : null}
        </div>
      ) : endpointStatus &&
        !endpointStatus.override_http_url &&
        (endpointStatus.http_source === 'request' ||
          endpointStatus.http_source === 'public_env') &&
        suggestedOrigin ? (
        <div
          className='border-y-[0.5px] border-border/70 py-2.5 space-y-2 text-xs'
          data-testid='host-agent-endpoint-confirm'
        >
          <div className='flex flex-wrap items-center justify-between gap-2'>
            <div className='flex flex-wrap items-center gap-x-2 gap-y-1 text-[11px] text-muted-foreground'>
              <span>{t('host.installGuide.hostConfirmDetected')}</span>
              <span className='font-mono tabular-nums text-foreground'>
                {suggestedOrigin}
              </span>
            </div>
            <div className='flex items-center gap-2'>
              <Button
                type='button'
                variant='outline'
                size='sm'
                disabled={savingEndpoint}
                onClick={() => void handleSaveEndpoint(suggestedOrigin, '')}
                className='h-7 px-2.5 text-xs'
                data-testid='host-endpoint-confirm-save'
              >
                {t('host.installGuide.hostConfirmSave')}
              </Button>
              <button
                type='button'
                onClick={() => setManualOpen((prev) => !prev)}
                className='inline-flex items-center gap-1 text-[11px] font-medium text-primary hover:underline'
                data-testid='host-endpoint-manual-toggle'
              >
                <span>{t('host.installGuide.k8sManualToggle')}</span>
                <ChevronDown
                  className={cn(
                    'size-3.5 transition-transform',
                    manualOpen && 'rotate-180',
                  )}
                />
              </button>
            </div>
          </div>
          {manualOpen ? renderManualOverrideForm() : null}
        </div>
      ) : endpointStatus && hasManualOverride ? (
        <div
          className='border-y-[0.5px] border-border/70 py-2 space-y-2 text-xs'
          data-testid='host-agent-endpoint-ready'
        >
          <div className='flex flex-wrap items-center justify-between gap-2'>
            <div className='flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px] text-muted-foreground font-mono tabular-nums'>
              <span>HTTP: {endpointStatus.http_url}</span>
              <span>gRPC: {endpointStatus.grpc_addr}</span>
            </div>
            <button
              type='button'
              onClick={() => setManualOpen((prev) => !prev)}
              className='inline-flex items-center gap-1 text-[11px] font-medium text-primary hover:underline'
              data-testid='host-endpoint-manual-toggle'
            >
              <span>{t('host.installGuide.k8sManualToggle')}</span>
              <ChevronDown
                className={cn(
                  'size-3.5 transition-transform',
                  manualOpen && 'rotate-180',
                )}
              />
            </button>
          </div>
          {manualOpen ? renderManualOverrideForm() : null}
        </div>
      ) : null}

      <div className='rounded-lg border border-primary/20 bg-primary/5 p-3.5 space-y-2.5'>
        <div className='flex items-center gap-1.5 text-xs font-semibold text-primary'>
          <Sparkles className='h-3.5 w-3.5' />
          <span>{t('host.installGuide.stepsTitle')}</span>
        </div>
        <div className='grid grid-cols-1 md:grid-cols-3 gap-2 text-[11px] text-muted-foreground'>
          <div className='flex items-start gap-1.5 bg-background/60 p-2 rounded-md border border-border/60'>
            <span className='font-bold text-primary font-mono shrink-0'>1.</span>
            <span>
              {t('host.installGuide.step1Text', {
                ip: currentHost.ip_address || 'IP',
              })}
            </span>
          </div>
          <div className='flex items-start gap-1.5 bg-background/60 p-2 rounded-md border border-border/60'>
            <span className='font-bold text-primary font-mono shrink-0'>2.</span>
            <span>{t('host.installGuide.step2Text')}</span>
          </div>
          <div className='flex items-start gap-1.5 bg-background/60 p-2 rounded-md border border-border/60'>
            <span className='font-bold text-primary font-mono shrink-0'>3.</span>
            <span>{t('host.installGuide.step3Text')}</span>
          </div>
        </div>
      </div>

      <div className='space-y-1.5'>
        <div className='flex items-center justify-between text-xs text-muted-foreground'>
          <span className='flex items-center gap-1 font-medium'>
            <Terminal className='h-3.5 w-3.5 text-primary' />
            {t('host.installGuide.terminalHint')}
          </span>
          <span className='text-[10px] font-mono text-muted-foreground/70'>
            bash -s -- --install-dir
          </span>
        </div>

        <div className='rounded-lg border border-zinc-800 bg-zinc-950 overflow-hidden shadow-xs'>
          <div className='flex items-center justify-between px-3 py-1.5 bg-zinc-900/90 border-b border-zinc-800'>
            <div className='flex items-center gap-1.5'>
              <span className='h-2.5 w-2.5 rounded-full bg-rose-500/80 inline-block' />
              <span className='h-2.5 w-2.5 rounded-full bg-amber-500/80 inline-block' />
              <span className='h-2.5 w-2.5 rounded-full bg-emerald-500/80 inline-block' />
              <span className='ml-2 text-[11px] font-mono text-zinc-400'>
                stx-agent-install.sh
              </span>
            </div>
            <CopyButton
              value={installCommand}
              label={t('common.copy')}
              variant='plain'
              disabled={loadingCommand || !installCommand}
              className='h-6 px-2 text-[11px] text-zinc-300 hover:text-white hover:bg-zinc-800'
            />
          </div>

          <div
            className='p-3 font-mono text-xs text-emerald-400 overflow-x-auto leading-relaxed select-all whitespace-nowrap'
            data-testid='host-install-command-text'
          >
            {loadingCommand ? (
              <span className='text-zinc-500'>{t('common.loading')}...</span>
            ) : (
              installCommand || t('host.noInstallCommand')
            )}
          </div>
        </div>

        <div className='flex items-start gap-2 rounded-md bg-amber-500/10 px-3 py-2 text-[11px] leading-relaxed text-amber-700 dark:text-amber-300'>
          <span className='mt-1.5 h-1.5 w-1.5 shrink-0 rounded-full bg-amber-500' />
          <span>{t('host.installGuide.systemdUserHint')}</span>
        </div>
      </div>

      <div className='rounded-lg border p-3.5 transition-all bg-card/60 shadow-2xs'>
        {isConnected ? (
          <div className='space-y-2.5'>
            <div className='flex items-center justify-between'>
              <div className='flex items-center gap-2 text-xs font-semibold text-emerald-600 dark:text-emerald-400'>
                <ShieldCheck className='h-4 w-4 shrink-0' />
                <span>{t('host.installGuide.connectedSuccess')}</span>
              </div>
              <Badge variant='outline' className='text-[10px] font-mono text-muted-foreground tabular-nums'>
                v{currentHost.agent_version || '1.0.0'}
              </Badge>
            </div>

            <div className='grid grid-cols-2 sm:grid-cols-4 gap-2 pt-1'>
              <div className='p-2 rounded bg-background/80 border text-xs'>
                <span className='text-muted-foreground block text-[10px]'>
                  {t('host.osType')}
                </span>
                <span className='font-medium truncate block'>
                  {currentHost.os_type || 'Linux'} ({currentHost.arch || 'x86_64'})
                </span>
              </div>
              <div className='p-2 rounded bg-background/80 border text-xs'>
                <span className='text-muted-foreground block text-[10px] flex items-center gap-1'>
                  <Cpu className='size-3.5 text-blue-500' />
                  CPU
                </span>
                <span className='font-medium font-mono tabular-nums block'>
                  {currentHost.cpu_cores ? `${currentHost.cpu_cores} ${t('host.cores')}` : '-'}
                </span>
              </div>
              <div className='p-2 rounded bg-background/80 border text-xs'>
                <span className='text-muted-foreground block text-[10px] flex items-center gap-1'>
                  <MemoryStick className='size-3.5 text-emerald-500' />
                  {t('host.memory')}
                </span>
                <span className='font-medium font-mono tabular-nums block'>
                  {formatBytes(currentHost.total_memory)}
                </span>
              </div>
              <div className='p-2 rounded bg-background/80 border text-xs'>
                <span className='text-muted-foreground block text-[10px]'>
                  {t('host.lastHeartbeat')}
                </span>
                <span className='font-medium font-mono tabular-nums text-[11px] truncate block'>
                  {currentHost.last_heartbeat
                    ? formatTimeTz(currentHost.last_heartbeat)
                    : '-'}
                </span>
              </div>
            </div>
          </div>
        ) : (
          <div className='flex flex-col sm:flex-row items-center justify-between gap-3'>
            <div className='flex items-center gap-3 w-full sm:w-auto'>
              <div className='relative flex h-3 w-3 shrink-0'>
                <span className='animate-ping absolute inline-flex h-full w-full rounded-full bg-amber-400 opacity-75' />
                <span className='relative inline-flex rounded-full h-3 w-3 bg-amber-500' />
              </div>
              <div className='space-y-0.5'>
                <div className='text-xs font-medium text-foreground'>
                  {t('host.installGuide.waitingHeartbeat')}
                </div>
                <div className='text-[11px] text-muted-foreground'>
                  {t('host.installGuide.pollingHint')}
                </div>
              </div>
            </div>

            <Button
              type='button'
              variant='outline'
              size='sm'
              disabled={checkingHeartbeat}
              onClick={() => void checkHeartbeat(false)}
              className='h-7.5 px-2.5 text-xs shrink-0 w-full sm:w-auto'
            >
              <RefreshCw
                className={`h-3.5 w-3.5 mr-1.5 ${checkingHeartbeat ? 'animate-spin' : ''}`}
              />
              {t('host.installGuide.detectNow')}
            </Button>
          </div>
        )}
      </div>

      <div className='flex items-center justify-between pt-2 border-t'>
        <Button
          type='button'
          variant='ghost'
          size='sm'
          onClick={onClose}
          className='h-8 text-xs text-muted-foreground hover:text-foreground'
        >
          {isConnected ? t('common.close') : t('host.installGuide.installLater')}
        </Button>

        <div className='flex items-center gap-2'>
          {onViewDetail && (
            <Button
              type='button'
              variant='outline'
              size='sm'
              onClick={() => onViewDetail(currentHost)}
              className='h-8 text-xs'
            >
              <ExternalLink className='h-3.5 w-3.5 mr-1.5' />
              {t('host.installGuide.viewHostDetail')}
            </Button>
          )}

          {isConnected ? (
            <Button
              type='button'
              size='sm'
              onClick={onClose}
              className='h-8 text-xs bg-emerald-600 hover:bg-emerald-500 text-white font-medium'
            >
              <Check className='h-3.5 w-3.5 mr-1.5' />
              {t('host.installGuide.done')}
            </Button>
          ) : (
            <CopyButton
              value={installCommand}
              label={t('host.installGuide.copyInstallCommand')}
              disabled={loadingCommand || !installCommand}
              className='h-8 text-xs'
            />
          )}
        </div>
      </div>
    </div>
  );
}
