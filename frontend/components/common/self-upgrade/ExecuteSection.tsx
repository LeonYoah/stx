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
import {ChevronDown} from 'lucide-react';
import {Alert as ArcAlert} from '@/components/arc/alert/alert';
import {Button} from '@/components/arc/button/button';
import {CollapsiblePanel} from '@/components/common/layout/CollapsiblePanel';
import {TruncatedText} from '@/components/common/layout/TruncatedText';
import {Badge} from '@/components/ui/badge';
import type {ExecutionMode, StatusResponse} from '@/lib/services/self-upgrade';
import {cn} from '@/lib/utils';
import {AgentNodeList, AgentVersionsPanel} from './AgentNodesPanel';
import {ExecuteActions} from './ExecuteActions';
import {
  ExecutionModeBadge,
  normalizeVersion,
  ProcessRestartList,
  type SelfUpgradeAction,
} from './shared';

export interface ExecuteSectionProps {
  status: StatusResponse | null;
  stagedVersion?: string;
  newerThanStaged: boolean;
  canStage: boolean;
  canUpgrade: boolean;
  executeBlockedReason: string | null;
  canRolloutAgents: boolean;
  rolloutBlockedReason: string | null;
  activeAction: SelfUpgradeAction;
  onExecute: (mode: ExecutionMode, simulate?: string) => void | Promise<void>;
  onRolloutAgents: () => void | Promise<void>;
  onSimulateCheck: (simulate: string) => void | Promise<void>;
  onSimulateDownload: (simulate: string) => void | Promise<void>;
  onSimulateBadImport: () => void | Promise<void>;
}

export function ExecuteSection({
  status,
  stagedVersion,
  newerThanStaged,
  canStage,
  canUpgrade,
  executeBlockedReason,
  canRolloutAgents,
  rolloutBlockedReason,
  activeAction,
  onExecute,
  onRolloutAgents,
  onSimulateCheck,
  onSimulateDownload,
  onSimulateBadImport,
}: ExecuteSectionProps) {
  const t = useTranslations('selfUpgrade');
  const [devToolsOpen, setDevToolsOpen] = useState(false);

  const steps = status?.active_task?.steps ?? [];
  const displaySteps = steps.length
    ? steps
    : [
        {code: 'control_plane', label: t('stepControlPlane'), status: 'pending'},
        {code: 'agent', label: t('stepAgent'), status: 'pending'},
        {code: 'proxy', label: t('stepProxy'), status: 'pending'},
        {code: 'restart', label: t('stepRestart'), status: 'pending'},
        {code: 'verify', label: t('stepVerify'), status: 'pending'},
      ];

  const rollingOut = activeAction === 'rollout';
  const otherBusy = activeAction !== null && !rollingOut;

  return (
    <section className='border-t-[0.5px] border-border/80 px-5 py-4 space-y-4'>
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <div className='flex flex-wrap items-center gap-2'>
          <span className='text-sm font-semibold text-foreground'>
            {t('executeCard')}
          </span>
          {canUpgrade ? (
            <Badge
              variant='outline'
              className='border-emerald-500/30 bg-emerald-500/10 text-xs font-normal text-emerald-700 dark:text-emerald-300'
              data-testid='self-upgrade-ready-badge'
            >
              {t('executeReadyBadge')}
            </Badge>
          ) : null}
        </div>
        <ExecuteActions
          targetVersion={stagedVersion}
          canUpgrade={canUpgrade}
          disabledReason={executeBlockedReason}
          activeAction={activeAction}
          restartPlan={status?.restart_plan}
          agents={status?.agents}
          onExecute={(mode) => onExecute(mode)}
        />
      </div>

      {status?.active_task?.kind === 'execute' ||
      status?.active_task?.kind === 'agent_rollout' ? (
        <div className='flex flex-wrap items-center gap-2 text-xs text-muted-foreground'>
          <span>{t('lastRunMode')}</span>
          <ExecutionModeBadge
            mode={status.active_task.execution_mode}
            dryRun={status.active_task.dry_run}
            t={t}
          />
        </div>
      ) : null}

      {status?.active_task?.dry_run &&
      status.active_task.status === 'succeeded' ? (
        <ArcAlert
          tone='info'
          title={t('dryRunDoneTitle')}
          data-testid='dry-run-result'
        >
          {t('dryRunDoneDesc')}
        </ArcAlert>
      ) : null}

      {newerThanStaged && stagedVersion && status?.latest_version ? (
        <ArcAlert tone='warning' title={t('stagedOlderTitle')}>
          {t('stagedOlderThanLatest', {
            staged: normalizeVersion(stagedVersion),
            latest: normalizeVersion(status.latest_version),
          })}
        </ArcAlert>
      ) : null}

      <div className='grid gap-2 sm:grid-cols-2'>
        {displaySteps.map((step) => {
          const detail =
            ('error' in step && step.error) ||
            ('message' in step ? step.message : undefined);
          return (
            <div
              key={step.code}
              className={cn(
                'min-w-0 rounded-lg px-3 py-2.5 flex items-center justify-between gap-2',
                step.status === 'succeeded' && 'bg-emerald-500/10',
                (step.status === 'running' || step.status === 'partial') &&
                  'bg-amber-500/10',
                step.status === 'failed' && 'bg-destructive/10',
                step.status !== 'succeeded' &&
                  step.status !== 'running' &&
                  step.status !== 'partial' &&
                  step.status !== 'failed' &&
                  'bg-muted/35',
              )}
            >
              <div className='min-w-0 flex-1 space-y-0.5'>
                <TruncatedText
                  text={step.label}
                  className='text-sm font-medium text-foreground'
                />
                {detail ? (
                  <TruncatedText
                    text={detail}
                    className='text-xs text-muted-foreground'
                  />
                ) : null}
              </div>
              <Badge variant='outline' className='shrink-0 text-xs font-normal'>
                {step.status === 'succeeded'
                  ? t('stepDone')
                  : step.status === 'running'
                    ? t('stepRunning')
                    : step.status === 'failed'
                      ? t('stepFailed')
                      : step.status === 'partial'
                        ? t('stepPartial')
                        : t('stepPending')}
              </Badge>
            </div>
          );
        })}
      </div>

      <ProcessRestartList restarts={status?.active_task?.restarts} t={t} />
      {status?.active_task?.agent_nodes?.length ? (
        <AgentNodeList nodes={status.active_task.agent_nodes} />
      ) : null}
      <AgentVersionsPanel
        agents={status?.agents ?? []}
        outdated={status?.agents_outdated ?? 0}
        controlPlaneVersion={status?.current_version ?? ''}
        canRollout={canRolloutAgents}
        rolloutBlockedReason={rolloutBlockedReason}
        rollingOut={rollingOut}
        otherBusy={otherBusy}
        onRolloutAgents={onRolloutAgents}
      />

      {status?.mock_mode ? (
        <div className='border-t-[0.5px] border-border/80 pt-3'>
          <Button
            type='button'
            size='sm'
            variant='ghost'
            aria-expanded={devToolsOpen}
            className='w-full justify-between px-2 text-xs text-muted-foreground'
            onClick={() => setDevToolsOpen((prev) => !prev)}
          >
            <span>{t('devToolsTitle')}</span>
            <ChevronDown
              className={cn(
                'size-3.5 transition-transform duration-200 ease-[cubic-bezier(0.22,1,0.36,1)] motion-reduce:transition-none',
                devToolsOpen && 'rotate-180',
              )}
              aria-hidden
            />
          </Button>
          <CollapsiblePanel open={devToolsOpen} className='pt-2'>
            <div className='flex flex-wrap gap-1.5'>
              <Button
                type='button'
                size='sm'
                variant='secondary'
                onClick={() => void onSimulateCheck('check_fail')}
              >
                {t('simCheckFail')}
              </Button>
              <Button
                type='button'
                size='sm'
                variant='secondary'
                onClick={() => void onSimulateCheck('already_latest')}
              >
                {t('simAlreadyLatest')}
              </Button>
              <Button
                type='button'
                size='sm'
                variant='secondary'
                disabled={!canStage}
                onClick={() => void onSimulateDownload('download_partial')}
              >
                {t('simDownloadPartial')}
              </Button>
              <Button
                type='button'
                size='sm'
                variant='secondary'
                disabled={!canStage}
                onClick={() => void onSimulateBadImport()}
              >
                {t('simBadImport')}
              </Button>
              <Button
                type='button'
                size='sm'
                variant='secondary'
                disabled={!canUpgrade}
                onClick={() => void onExecute('apply', 'step_fail_agent')}
              >
                {t('simStepFailAgent')}
              </Button>
              <Button
                type='button'
                size='sm'
                variant='secondary'
                disabled={!canUpgrade}
                onClick={() => void onExecute('apply', 'verify_fail')}
              >
                {t('simVerifyFail')}
              </Button>
            </div>
          </CollapsiblePanel>
        </div>
      ) : null}
    </section>
  );
}
