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
import {ShieldCheck} from 'lucide-react';
import {AnimatedCircleArrowUpIcon as CircleArrowUp} from '@/components/icons/animated';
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
import {Button} from '@/components/ui/button';
import {
  agentNodeTone,
  summarizeAgentNodes,
  type AgentNodeTone,
  type AgentNodeUpgrade,
  type AgentVersionInfo,
} from '@/lib/services/self-upgrade';
import {cn} from '@/lib/utils';

const toneClass: Record<AgentNodeTone, string> = {
  success:
    'bg-emerald-500/10 text-emerald-700 dark:text-emerald-400 border-emerald-500/20',
  warning:
    'bg-amber-500/10 text-amber-700 dark:text-amber-400 border-amber-500/20',
  danger: 'bg-destructive/10 text-destructive border-destructive/20',
  progress:
    'bg-blue-500/10 text-blue-700 dark:text-blue-400 border-blue-500/20',
  muted: 'text-muted-foreground',
};

function useNodeStatusLabel() {
  const t = useTranslations('selfUpgrade');
  return (status: string): string => {
    const map: Record<string, string> = {
      pending: t('nodePending'),
      upgrading: t('nodeUpgrading'),
      succeeded: t('nodeSucceeded'),
      failed: t('nodeFailed'),
      rolled_back: t('nodeRolledBack'),
      offline: t('nodeOffline'),
      skipped: t('nodeSkipped'),
      updated: t('proxyUpdated'),
    };
    return map[status] ?? status;
  };
}

export function AgentNodeList({nodes}: {nodes: AgentNodeUpgrade[]}) {
  const t = useTranslations('selfUpgrade');
  const label = useNodeStatusLabel();
  const summary = summarizeAgentNodes(nodes);
  const proxyRestartLabel = (status: string): string => {
    const map: Record<string, string> = {
      restarted: t('proxyRestartRestarted'),
      not_running: t('proxyRestartNotRunning'),
      rolled_back: t('proxyRestartRolledBack'),
      failed: t('proxyRestartFailed'),
      skipped: t('proxyRestartSkipped'),
    };
    return map[status] ?? status;
  };
  return (
    <div className='space-y-2' data-testid='agent-node-list'>
      <div className='text-xs text-muted-foreground'>
        {t('agentNodesSummary', {
          succeeded: summary.succeeded,
          total: summary.total,
          failed: summary.failed + summary.rolledBack,
          offline: summary.offline,
        })}
      </div>
      <div className='divide-y rounded-md border text-xs'>
        {nodes.map((node) => (
          <div
            key={node.host_id}
            className='flex flex-wrap items-center gap-2 px-3 py-2'
          >
            <div className='min-w-0 flex-1'>
              <div className='font-medium truncate'>
                {node.host_name}
                {node.ip_address ? (
                  <span className='ml-1.5 font-mono text-muted-foreground'>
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
                  Proxy: {node.proxy_message}
                </div>
              ) : null}
              {node.proxy_restart_message ? (
                <div className='text-muted-foreground break-words'>
                  {t('proxyRestartPrefix')}: {node.proxy_restart_message}
                </div>
              ) : null}
            </div>
            <span className='font-mono tabular-nums text-muted-foreground shrink-0'>
              {node.from_version || '—'} → {node.current_version || '—'}
            </span>
            {node.proxy_status ? (
              <Badge
                variant='outline'
                className={cn(
                  'text-[10px] shrink-0',
                  toneClass[agentNodeTone(node.proxy_status)],
                )}
              >
                Proxy {label(node.proxy_status)}
              </Badge>
            ) : null}
            {node.proxy_restart ? (
              <Badge
                variant='outline'
                data-testid='proxy-restart-badge'
                className={cn(
                  'text-[10px] shrink-0',
                  toneClass[agentNodeTone(node.proxy_restart)],
                )}
              >
                {proxyRestartLabel(node.proxy_restart)}
              </Badge>
            ) : null}
            <Badge
              variant='outline'
              className={cn(
                'text-[10px] shrink-0',
                toneClass[agentNodeTone(node.status)],
              )}
            >
              {label(node.status)}
            </Badge>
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
  busy = false,
  onRolloutAgents,
}: {
  agents: AgentVersionInfo[];
  outdated: number;
  controlPlaneVersion: string;
  canRollout?: boolean;
  busy?: boolean;
  onRolloutAgents?: () => void | Promise<void>;
}) {
  const t = useTranslations('selfUpgrade');
  const [confirmOpen, setConfirmOpen] = useState(false);

  if (agents.length === 0) {
    return null;
  }

  const onlineOutdated = agents.filter((a) => !a.up_to_date && a.online).length;
  const offlineOutdated = agents.filter((a) => !a.up_to_date && !a.online).length;

  return (
    <div className='space-y-2' data-testid='agent-versions-panel'>
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <div className='text-xs font-medium'>{t('agentVersionsTitle')}</div>
        <div className='flex flex-wrap items-center gap-2'>
          {outdated > 0 ? (
            <Badge
              variant='outline'
              className={cn('text-[10px]', toneClass.warning)}
            >
              {t('agentsOutdated', {
                count: outdated,
                version: controlPlaneVersion,
              })}
            </Badge>
          ) : (
            <Badge
              variant='outline'
              className={cn('text-[10px]', toneClass.success)}
            >
              {t('agentsAllCurrent')}
            </Badge>
          )}
          {outdated > 0 && onRolloutAgents ? (
            <Button
              size='sm'
              variant='outline'
              className='h-7 px-2.5 text-xs active:scale-[0.98]'
              data-testid='self-upgrade-rollout-agents'
              disabled={!canRollout || busy}
              onClick={() => setConfirmOpen(true)}
            >
              <CircleArrowUp className='h-3.5 w-3.5 mr-1' />
              {t('rolloutAgentsButton')}
            </Button>
          ) : null}
        </div>
      </div>
      <div className='grid gap-1.5 sm:grid-cols-2 lg:grid-cols-3 text-xs'>
        {agents.map((a) => (
          <div
            key={a.host_id}
            className={cn(
              'rounded border px-2.5 py-1.5 flex items-center justify-between gap-2',
              !a.up_to_date && 'border-amber-500/30 bg-amber-500/5',
            )}
          >
            <span className='truncate'>
              {a.host_name}
              {!a.online ? (
                <span className='ml-1 text-muted-foreground'>
                  ({t('nodeOffline')})
                </span>
              ) : null}
            </span>
            <span className='font-mono tabular-nums shrink-0'>
              {a.version || '—'}
            </span>
          </div>
        ))}
      </div>

      <AlertDialog open={confirmOpen} onOpenChange={setConfirmOpen}>
        <AlertDialogContent data-testid='self-upgrade-rollout-confirm'>
          <AlertDialogHeader>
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
          <div className='rounded-md border border-emerald-500/30 bg-emerald-500/5 px-3 py-2 text-xs flex gap-2'>
            <ShieldCheck className='h-4 w-4 text-emerald-600 shrink-0' />
            <span>{t('confirmSeaTunnelSafe')}</span>
          </div>
          <AlertDialogFooter>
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
