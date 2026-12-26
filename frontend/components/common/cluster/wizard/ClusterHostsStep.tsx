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
import {EnvironmentBadge, EnvironmentPicker} from '../ClusterEnvironment';
import {useAuth} from '@/hooks/use-auth';
import React from 'react';
import {useRouter} from 'next/navigation';
import {useTranslations} from 'next-intl';
import {Checkbox} from '@/components/arc/checkbox/checkbox';
import {Button} from '@/components/arc/button/button';
import {Skeleton} from '@/components/arc/skeleton/skeleton';
import {EmptyState} from '@/components/arc/empty-state/empty-state';
import {NeutralChip, SoftChip, TruncatedText} from '@/components/common/layout';
import {Cpu, Crown, HardDrive, Wrench} from 'lucide-react';
import {AnimatedServerIcon as Server} from '@/components/icons/animated';
import {cn} from '@/lib/utils';
import {DeploymentMode, NodeRole} from '@/lib/services/cluster/types';
import {HostWithRole} from './types';

interface ClusterHostsStepProps {
  environment?: string;
  onEnvironmentChange: (environment: string) => void;

  hostsWithRole: HostWithRole[];

  loadingHosts: boolean;

  deploymentMode: DeploymentMode;

  toggleHostSelection: (hostId: number) => void;

  toggleHostRole: (hostId: number, role: NodeRole) => void;

  selectedHosts: HostWithRole[];
}

export function ClusterHostsStep({
  environment,
  onEnvironmentChange,
  hostsWithRole,
  loadingHosts,
  deploymentMode,
  toggleHostSelection,
  toggleHostRole,
  selectedHosts,
}: ClusterHostsStepProps) {
  const t = useTranslations();
  const {user} = useAuth();
  const isAdmin = Boolean(user?.is_admin);
  const router = useRouter();
  const hostFilter = useHostFilter();
  const visible = hostsWithRole.filter((item) => hostFilter.matches(item.host));

  const masterCount = selectedHosts.filter((h) =>
    h.roles.includes(NodeRole.MASTER),
  ).length;
  const workerCount = selectedHosts.filter((h) =>
    h.roles.includes(NodeRole.WORKER),
  ).length;

  return (
    <div className='h-full flex flex-col overflow-hidden'>

      <div className='flex items-center justify-between pb-3 border-b-[0.5px] border-border/80'>
        <div className='flex items-center gap-2'>
          <span className='text-sm font-medium text-foreground'>
            {t('cluster.wizard.hostsPool')}
          </span>
          <NeutralChip className='font-mono tabular-nums'>
            {t('cluster.wizard.hostsSelectedShort', {
              selected: selectedHosts.length,
              total: hostsWithRole.length,
            })}
          </NeutralChip>
        </div>

        {deploymentMode === DeploymentMode.SEPARATED && (
          <div className='flex items-center gap-2 text-xs'>
            {masterCount > 0 ? (
              <SoftChip tone='amber' className='font-mono tabular-nums'>
                <Crown className='size-3.5' aria-hidden />
                Master: {masterCount}
              </SoftChip>
            ) : (
              <NeutralChip className='font-mono tabular-nums border-dashed'>
                <Crown className='size-3.5' aria-hidden />
                Master: 0
              </NeutralChip>
            )}
            {workerCount > 0 ? (
              <SoftChip tone='blue' className='font-mono tabular-nums'>
                <Wrench className='size-3.5' aria-hidden />
                Worker: {workerCount}
              </SoftChip>
            ) : (
              <NeutralChip className='font-mono tabular-nums border-dashed'>
                <Wrench className='size-3.5' aria-hidden />
                Worker: 0
              </NeutralChip>
            )}
          </div>
        )}
      </div>

      <div className='flex-1 min-h-0 overflow-y-auto pr-4 mt-3'>
        <div className='mb-3 grid grid-cols-1 gap-3 sm:grid-cols-2'>
          {hostFilter.control}
          <EnvironmentPicker
            value={environment}
            allowProduction={isAdmin}
            onChange={onEnvironmentChange}
          />
        </div>
        <HostEnvironmentSummary
          hosts={selectedHosts.map((item) => item.host)}
          environment={environment}
        />
        {loadingHosts ? (
          <Skeleton lines={5} label={t('cluster.wizard.loadingHosts')} />
        ) : hostsWithRole.length === 0 ? (
          <EmptyState
            icon={<Server className='size-5' aria-hidden />}
            title={t('cluster.wizard.noAvailableHosts')}
            description={t('cluster.wizard.noAvailableHostsDesc')}
            className='py-12'
            action={
              <Button
                type='button'
                variant='secondary'
                size='sm'
                onClick={() => router.push('/hosts')}
              >
                {t('cluster.goToHostsManagement')}
              </Button>
            }
          />
        ) : (
          <div className='divide-y-[0.5px] divide-border/80 border-[0.5px] border-border/80 rounded-md'>
            {visible.length ? null : hostFilter.empty}
            {visible.map((item) => {
              const memoryGb = (
                (item.host.total_memory || 0) /
                1024 /
                1024 /
                1024
              ).toFixed(1);
              const isMaster = item.roles.includes(NodeRole.MASTER);
              const isWorker = item.roles.includes(NodeRole.WORKER);

              return (
                <div
                  key={item.host.id}
                  onClick={() => toggleHostSelection(item.host.id)}
                  className={cn(
                    'group cursor-pointer p-3 transition-colors flex items-center gap-3.5',
                    item.selected
                      ? 'bg-primary/[0.04]'
                      : 'hover:bg-muted/30',
                  )}
                >
                  <Checkbox
                    checked={item.selected}
                    onCheckedChange={() => toggleHostSelection(item.host.id)}
                    onClick={(e) => e.stopPropagation()}
                    aria-label={item.host.name}
                    className='shrink-0'
                  />

                  <div className='flex-1 min-w-0 flex items-center justify-between gap-4'>
                    <div className='min-w-0'>
                      <div className='flex flex-wrap items-center gap-2'>
                        <TruncatedText
                          text={item.host.name}
                          className='min-w-0 text-sm font-semibold'
                        />
                        <span className='shrink-0'>
                          <EnvironmentBadge environment={item.host.environment} />
                        </span>
                        <NeutralChip className='font-mono tabular-nums'>
                          {item.host.ip_address}
                        </NeutralChip>
                      </div>

                      <div className='flex items-center gap-2.5 text-[11px] text-muted-foreground mt-1 tabular-nums'>
                        <span className='flex items-center gap-1'>
                          <Cpu className='size-3.5 opacity-70' />
                          {t('cluster.wizard.cpuCores', {
                            count: item.host.cpu_cores ?? 0,
                          })}
                        </span>
                        <span className='text-border'>•</span>
                        <span className='flex items-center gap-1'>
                          <HardDrive className='size-3.5 opacity-70' />
                          {memoryGb} GB
                        </span>
                      </div>
                    </div>

                    {item.selected &&
                      deploymentMode === DeploymentMode.SEPARATED && (
                        <div
                          className='flex items-center gap-3 shrink-0'
                          onClick={(e) => e.stopPropagation()}
                        >
                          <Checkbox
                            checked={isMaster}
                            onCheckedChange={() =>
                              toggleHostRole(item.host.id, NodeRole.MASTER)
                            }
                            label='Master'
                          />
                          <Checkbox
                            checked={isWorker}
                            onCheckedChange={() =>
                              toggleHostRole(item.host.id, NodeRole.WORKER)
                            }
                            label='Worker'
                          />
                        </div>
                      )}
                  </div>
                </div>
              );
            })}
          </div>
        )}
      </div>
    </div>
  );
}

export default ClusterHostsStep;
