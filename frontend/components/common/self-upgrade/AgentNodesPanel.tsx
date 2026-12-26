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

import {ProductionNodes} from '@/components/common/host/HostEnvironment';
import {useState} from 'react';
import {useTranslations} from 'next-intl';
import {ShieldCheck} from 'lucide-react';
import {AnimatedCircleArrowUpIcon as CircleArrowUp} from '@/components/icons/animated';
import {Button} from '@/components/arc/button/button';
import {DisabledReasonTooltip} from '@/components/common/DisabledReasonTooltip';
import {TruncatedText} from '@/components/common/layout/TruncatedText';
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog';
import {Badge} from '@/components/ui/badge';
import {
  agentNodeTone,
  summarizeAgentNodes,
  type AgentNodeTone,
  type AgentNodeUpgrade,
  type AgentVersionInfo,
} from '@/lib/services/self-upgrade';
import {cn} from '@/lib/utils';
import {translateSafe} from './shared';

const toneClass: Record<AgentNodeTone, string> = {
  success:
    'bg-[color-mix(in_oklab,var(--success)_10%,transparent)] text-[var(--success)] border-[color-mix(in_oklab,var(--success)_25%,transparent)]',
  warning:
    'bg-[color-mix(in_oklab,var(--warning)_10%,transparent)] text-[var(--warning)] border-[color-mix(in_oklab,var(--warning)_25%,transparent)]',
  danger:
    'bg-[color-mix(in_oklab,var(--danger)_10%,transparent)] text-[var(--danger)] border-[color-mix(in_oklab,var(--danger)_25%,transparent)]',
  progress:
    'bg-[color-mix(in_oklab,var(--info)_10%,transparent)] text-[var(--info)] border-[color-mix(in_oklab,var(--info)_25%,transparent)]',
  muted: 'text-muted-foreground',
};

const NODE_STATUS_KEYS: Record<string, string> = {
  pending: 'nodePending',
  upgrading: 'nodeUpgrading',
  succeeded: 'nodeSucceeded',
  failed: 'nodeFailed',
  rolled_back: 'nodeRolledBack',
  offline: 'nodeOffline',
  skipped: 'nodeSkipped',
  updated: 'proxyUpdated',
};

const PROXY_RESTART_KEYS: Record<string, string> = {
  restarted: 'proxyRestartRestarted',
  not_running: 'proxyRestartNotRunning',
  rolled_back: 'proxyRestartRolledBack',
  failed: 'proxyRestartFailed',
  skipped: 'proxyRestartSkipped',
};

function useNodeStatusLabel() {
  const t = useTranslations('selfUpgrade');
  return (status: string): string => {
    const key = NODE_STATUS_KEYS[status];
    return key ? translateSafe(t, key, status) : status;
  };
}

export function AgentNodeList({nodes}: {nodes: AgentNodeUpgrade[]}) {
  const t = useTranslations('selfUpgrade');
  const label = useNodeStatusLabel();
  const summary = summarizeAgentNodes(nodes);
  const proxyRestartLabel = (status: string): string => {
    const key = PROXY_RESTART_KEYS[status];
    return key ? translateSafe(t, key, status) : status;
  };
  return (
    <div className='space-y-2' data-testid='agent-node-list'>
      <div className='text-xs text-muted-foreground tabular-nums'>
        {t('agentNodesSummary', {
          succeeded: summary.succeeded,
          total: summary.total,
          failed: summary.failed + summary.rolledBack,
          offline: summary.offline,
        })}
      </div>
      <div className='divide-y-[0.5px] divide-border/70 rounded-lg bg-muted/30 text-xs'>
        {nodes.map((node) => (
          <div
            key={node.host_id}
            className='flex flex-col sm:flex-row sm:flex-wrap sm:items-center gap-2 px-3 py-2'
          >
            <div className='min-w-0 sm:flex-1 space-y-0.5'>
              <div className='flex min-w-0 items-center gap-1.5 font-medium'>
                <TruncatedText
                  text={node.host_name}
                  className='min-w-0'
                />
                {node.ip_address ? (
                  <span className='font-mono tabular-nums text-muted-foreground shrink-0'>
                    {node.ip_address}
                  </span>
                ) : null}
              </div>
              {node.message ? (
                <div className='text-muted-foreground break-words'>
                  {node.message}
                </div>
              ) : null}
              {node.proxy_message ? (
                <div className='text-muted-foreground break-words'>
                  {t('proxyMessagePrefix', {message: node.proxy_message})}
                </div>
              ) : null}
              {node.proxy_restart_message ? (
                <div className='text-muted-foreground break-words'>
                  {t('proxyRestartPrefix')}: {node.proxy_restart_message}
                </div>
              ) : null}
            </div>
            <div className='flex flex-wrap items-center gap-1.5 shrink-0'>
              <span className='font-mono tabular-nums text-muted-foreground shrink-0'>
                {node.from_version || '—'} → {node.current_version || '—'}
              </span>
              {node.proxy_status ? (
                <Badge
                  variant='outline'
                  className={cn(
                    'text-xs font-normal shrink-0',
                    toneClass[agentNodeTone(node.proxy_status)],
                  )}
                >
                  {t('proxyStatusBadge', {status: label(node.proxy_status)})}
                </Badge>
              ) : null}
              {node.proxy_restart ? (
                <Badge
                  variant='outline'
                  data-testid='proxy-restart-badge'
                  className={cn(
                    'text-xs font-normal shrink-0',
                    toneClass[agentNodeTone(node.proxy_restart)],
                  )}
                >
                  {proxyRestartLabel(node.proxy_restart)}
                </Badge>
              ) : null}
              <Badge
                variant='outline'
                className={cn(
                  'text-xs font-normal shrink-0',
                  toneClass[agentNodeTone(node.status)],
                )}
              >
                {label(node.status)}
              </Badge>
            </div>
          </div>
        ))}
      </div>
    </div>
  );
}

export function AgentVersionsPanel({
  agents,
  outdated,
  controlPlaneVersion,
  canRollout = false,
  rolloutBlockedReason = null,
  rollingOut = false,
  otherBusy = false,
  onRolloutAgents,
  onSyncCompanion,
}: {
  agents: AgentVersionInfo[];
  outdated: number;
  controlPlaneVersion: string;
  canRollout?: boolean;
  rolloutBlockedReason?: string | null;
  rollingOut?: boolean;
  otherBusy?: boolean;
  onRolloutAgents?: () => void | Promise<void>;
  onSyncCompanion?: () => void | Promise<void>;
}) {
  const t = useTranslations('selfUpgrade');
  const [confirmOpen, setConfirmOpen] = useState(false);
  const [syncConfirmOpen, setSyncConfirmOpen] = useState(false);

  if (agents.length === 0) {
    return null;
  }

  const onlineOutdated = agents.filter((a) => !a.up_to_date && a.online).length;
  const onlineAgents = agents.filter((a) => a.online).length;
  const offlineOutdated = agents.filter((a) => !a.up_to_date && !a.online).length;
  const effectiveBlockedReason =
    !canRollout && !rollingOut && rolloutBlockedReason
      ? rolloutBlockedReason
      : null;

  return (
    <div className='space-y-2.5' data-testid='agent-versions-panel'>
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <div className='text-sm font-medium text-foreground'>
          {t('agentVersionsTitle')}
        </div>
        <div className='flex flex-wrap items-center gap-2'>
          {outdated > 0 ? (
            <Badge
              variant='outline'
              className={cn('text-xs font-normal tabular-nums', toneClass.warning)}
            >
              {t('agentsOutdated', {
                count: outdated,
                version: controlPlaneVersion,
              })}
            </Badge>
          ) : (
            <Badge
              variant='outline'
              className={cn('text-xs font-normal', toneClass.success)}
            >
              {t('agentsAllCurrent')}
            </Badge>
          )}
          {outdated === 0 && onlineAgents > 0 && onSyncCompanion ? (
            <DisabledReasonTooltip
              reason={otherBusy && !rollingOut ? t('blockedUpgrading') : null}
            >
              <Button
                type='button'
                size='sm'
                variant='secondary'
                loading={rollingOut}
                aria-disabled={otherBusy && !rollingOut ? 'true' : undefined}
                onClick={() => {
                  if (otherBusy && !rollingOut) {
                    return;
                  }
                  setSyncConfirmOpen(true);
                }}
              >
                {t('syncCompanionButton')}
              </Button>
            </DisabledReasonTooltip>
          ) : null}
          {outdated > 0 && onRolloutAgents ? (
            <DisabledReasonTooltip reason={effectiveBlockedReason}>
              <Button
                type='button'
                size='sm'
                variant='secondary'
                loading={rollingOut}
                data-testid='self-upgrade-rollout-agents'
                aria-disabled={effectiveBlockedReason ? 'true' : undefined}
                disabled={
                  effectiveBlockedReason
                    ? false
                    : !canRollout || otherBusy
                }
                onClick={() => {
                  if (effectiveBlockedReason) {
                    return;
                  }
                  setConfirmOpen(true);
                }}
              >
                <CircleArrowUp className='size-3.5' />
                {t('rolloutAgentsButton')}
              </Button>
            </DisabledReasonTooltip>
          ) : null}
        </div>
      </div>
      <div className='grid gap-2 sm:grid-cols-2 lg:grid-cols-3 text-xs'>
        {agents.map((a) => (
          <div
            key={a.host_id}
            className={cn(
              'min-w-0 rounded-lg px-3 py-2 flex items-center justify-between gap-2',
              a.up_to_date
                ? 'bg-muted/35'
                : 'bg-[color-mix(in_oklab,var(--warning)_10%,transparent)] text-foreground',
            )}
          >
            <div className='flex min-w-0 items-center gap-1'>
              <TruncatedText text={a.host_name} className='min-w-0' />
              {!a.online ? (
                <span className='shrink-0 text-muted-foreground'>
                  ({t('nodeOffline')})
                </span>
              ) : null}
            </div>
            <span className='font-mono tabular-nums shrink-0 text-muted-foreground'>
              {a.version || '—'}
            </span>
          </div>
        ))}
      </div>

      <AlertDialog open={syncConfirmOpen} onOpenChange={setSyncConfirmOpen}>
        <AlertDialogContent className='arc-compact flex max-h-[calc(100dvh-2rem)] flex-col'>
          <AlertDialogHeader className='shrink-0'>
            <AlertDialogTitle>{t('syncCompanionTitle')}</AlertDialogTitle>
            <AlertDialogDescription>{t('syncCompanionDesc')}</AlertDialogDescription>
          </AlertDialogHeader>
          <div className='min-h-0 flex-1 overflow-y-auto'>
            <ProductionNodes nodes={agents.filter((a) => a.online)} />
          </div>
          <AlertDialogFooter className='shrink-0'>
            <AlertDialogCancel>{t('confirmCancel')}</AlertDialogCancel>
            <AlertDialogAction onClick={() => void onSyncCompanion?.()}>{t('syncCompanionButton')}</AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <AlertDialog open={confirmOpen} onOpenChange={setConfirmOpen}>
        <AlertDialogContent
          className='arc-compact flex max-h-[calc(100dvh-2rem)] flex-col'
          data-testid='self-upgrade-rollout-confirm'
        >
          <AlertDialogHeader className='shrink-0'>
            <AlertDialogTitle>
              {t('rolloutConfirmTitle', {
                count: outdated,
                version: controlPlaneVersion || '—',
              })}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {t('rolloutConfirmDesc', {
                online: onlineOutdated,
                offline: offlineOutdated,
              })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <div className='min-h-0 flex-1 space-y-3 overflow-y-auto'>
            <ProductionNodes nodes={agents.filter((a) => !a.up_to_date)} />
            <div className='rounded-lg bg-[color-mix(in_oklab,var(--success)_10%,transparent)] px-3 py-2 text-xs flex gap-2 text-foreground'>
              <ShieldCheck className='size-4 text-[var(--success)] shrink-0 mt-0.5' aria-hidden />
              <span>{t('confirmSeaTunnelSafe')}</span>
            </div>
          </div>
          <AlertDialogFooter className='shrink-0'>
            <AlertDialogCancel>{t('confirmCancel')}</AlertDialogCancel>
            <AlertDialogAction
              data-testid='self-upgrade-rollout-confirm-apply'
              onClick={() => void onRolloutAgents?.()}
            >
              {t('rolloutConfirmAction')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}
