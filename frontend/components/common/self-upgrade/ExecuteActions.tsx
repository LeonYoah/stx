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
import {FlaskConical, ShieldCheck, TriangleAlert} from 'lucide-react';
import {AnimatedCircleArrowUpIcon as CircleArrowUp} from '@/components/icons/animated';
import {Button} from '@/components/arc/button/button';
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
import {DisabledReasonTooltip} from '@/components/common/DisabledReasonTooltip';
import {
  countUpgradeNodes,
  restartingProcesses,
  type AgentVersionInfo,
  type ExecutionMode,
  type RestartPlanInfo,
} from '@/lib/services/self-upgrade';
import type {SelfUpgradeAction} from './shared';

export interface ExecuteActionsProps {
  targetVersion?: string;
  canUpgrade: boolean;
  disabledReason?: string | null;
  activeAction: SelfUpgradeAction;
  restartPlan?: RestartPlanInfo | null;
  agents?: AgentVersionInfo[];
  onExecute: (mode: ExecutionMode) => void | Promise<void>;
}

export function ExecuteActions({
  targetVersion,
  canUpgrade,
  disabledReason,
  activeAction,
  restartPlan,
  agents,
  onExecute,
}: ExecuteActionsProps) {
  const t = useTranslations('selfUpgrade');
  const [confirmOpen, setConfirmOpen] = useState(false);
  const counts = countUpgradeNodes(agents, targetVersion);
  const processes = restartingProcesses(restartPlan);
  const version = targetVersion
    ? targetVersion.replace(/^[vV](?=\d)/, '')
    : '—';
  const strategy = restartPlan?.control_plane_strategy || 'standalone';

  const processLabel = (p: string): string => {
    switch (p) {
      case 'controlPlane':
        return t('restartControlPlane', {strategy});
      case 'frontend':
        return t('restartFrontend');
      case 'agents':
        return t('restartAgents');
      default:
        return t('restartProxies');
    }
  };

  const dryRunLoading = activeAction === 'dry_run';
  const applyLoading = activeAction === 'apply';
  const otherBusy = activeAction !== null && !dryRunLoading && !applyLoading;
  const blockedReason = !canUpgrade && disabledReason ? disabledReason : null;
  const dryRunDisabled = blockedReason ? false : !canUpgrade || otherBusy || applyLoading;
  const applyDisabled = blockedReason ? false : !canUpgrade || otherBusy || dryRunLoading;

  return (
    <div className='flex flex-wrap items-center gap-2'>
      <DisabledReasonTooltip reason={blockedReason}>
        <Button
          type='button'
          size='sm'
          variant='secondary'
          loading={dryRunLoading}
          aria-disabled={blockedReason ? 'true' : undefined}
          disabled={dryRunDisabled}
          onClick={() => {
            if (blockedReason) {
              return;
            }
            void onExecute('dry_run');
          }}
          data-testid='self-upgrade-dry-run'
        >
          <FlaskConical className='size-3.5' aria-hidden />
          {t('dryRunButton')}
        </Button>
      </DisabledReasonTooltip>
      <DisabledReasonTooltip reason={blockedReason}>
        <Button
          type='button'
          size='sm'
          variant='primary'
          loading={applyLoading}
          aria-disabled={blockedReason ? 'true' : undefined}
          disabled={applyDisabled}
          onClick={() => {
            if (blockedReason) {
              return;
            }
            setConfirmOpen(true);
          }}
          data-testid='self-upgrade-start'
        >
          <CircleArrowUp className='size-3.5' />
          {t('startUpgrade')}
        </Button>
      </DisabledReasonTooltip>

      <AlertDialog open={confirmOpen} onOpenChange={setConfirmOpen}>
        <AlertDialogContent
          className='arc-compact flex max-h-[calc(100dvh-2rem)] flex-col'
          data-testid='self-upgrade-confirm'
        >
          <AlertDialogHeader className='shrink-0'>
            <AlertDialogTitle>{t('confirmTitle', {version})}</AlertDialogTitle>
            <AlertDialogDescription>{t('confirmDesc')}</AlertDialogDescription>
          </AlertDialogHeader>

          <div className='min-h-0 flex-1 space-y-3 overflow-y-auto'>
            {processes.includes('agents') ? (
              <ProductionNodes nodes={agents ?? []} />
            ) : null}

            <dl className='grid grid-cols-[auto_1fr] gap-x-4 gap-y-2 border-t-[0.5px] border-border/80 pt-3 text-sm'>
              <dt className='text-muted-foreground'>{t('confirmTarget')}</dt>
              <dd
                className='font-mono font-semibold tabular-nums'
                data-testid='confirm-target'
              >
                v{version}
              </dd>
              <dt className='text-muted-foreground'>{t('confirmComponents')}</dt>
              <dd data-testid='confirm-components'>
                {[
                  t('componentControlPlane'),
                  t('componentAgent'),
                  t('componentProxy'),
                  ...(restartPlan?.frontend_detected
                    ? [t('componentFrontend')]
                    : []),
                ].join(' · ')}
              </dd>
              <dt className='text-muted-foreground'>{t('confirmNodes')}</dt>
              <dd className='tabular-nums' data-testid='confirm-nodes'>
                {t('confirmNodesValue', {
                  total: counts.total,
                  toUpgrade: counts.toUpgrade,
                  online: counts.online,
                  offline: counts.offline,
                })}
                {counts.offlineToUpgrade > 0 ? (
                  <div className='mt-0.5 text-xs text-[var(--warning)]'>
                    {t('confirmOfflineNote', {count: counts.offlineToUpgrade})}
                  </div>
                ) : null}
              </dd>
              <dt className='text-muted-foreground'>{t('confirmRestarts')}</dt>
              <dd>
                <ul
                  className='list-disc pl-4 space-y-0.5'
                  data-testid='confirm-restarts'
                >
                  {processes.map((p) => (
                    <li key={p}>{processLabel(p)}</li>
                  ))}
                </ul>
              </dd>
            </dl>

            <div className='space-y-2 border-t-[0.5px] border-border/80 pt-3'>
              <div className='rounded-lg bg-[color-mix(in_oklab,var(--warning)_10%,transparent)] px-3 py-2 text-xs flex gap-2 text-foreground'>
                <TriangleAlert className='size-4 text-[var(--warning)] shrink-0 mt-0.5' aria-hidden />
                <span>{t('confirmRestartWarning')}</span>
              </div>
              <div
                className='rounded-lg bg-[color-mix(in_oklab,var(--success)_10%,transparent)] px-3 py-2 text-xs flex gap-2 text-foreground'
                data-testid='confirm-seatunnel-safe'
              >
                <ShieldCheck className='size-4 text-[var(--success)] shrink-0 mt-0.5' aria-hidden />
                <span>{t('confirmSeaTunnelSafe')}</span>
              </div>
            </div>
          </div>

          <AlertDialogFooter className='shrink-0'>
            <AlertDialogCancel>{t('confirmCancel')}</AlertDialogCancel>
            <AlertDialogAction
              data-testid='self-upgrade-confirm-apply'
              onClick={() => void onExecute('apply')}
            >
              {t('confirmApply')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}
