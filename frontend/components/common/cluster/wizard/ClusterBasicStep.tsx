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

import {EnvironmentPicker} from '@/components/common/cluster/ClusterEnvironment';
import {useAuth} from '@/hooks/use-auth';
import React from 'react';
import {useTranslations} from 'next-intl';
import {Input} from '@/components/arc/input/input';
import {Select} from '@/components/arc/select/select';
import {RadioCards} from '@/components/arc/radio-cards/radio-cards';
import {HelpPopover, NeutralChip, SoftChip} from '@/components/common/layout';
import {
  AnimatedDownloadIcon as Download,
  AnimatedLayersIcon as Layers,
  AnimatedServerIcon as Server,
} from '@/components/icons/animated';
import {DeploymentMode} from '@/lib/services/cluster/types';
import {ClusterDeployConfig} from './types';
import {resolveSelectableSeatunnelVersions} from '@/lib/seatunnel-version';
import {isValidClusterCode, recommendClusterCode} from '@/lib/cluster-code';
import type {PackageInfo, AvailableVersions} from '@/lib/services/installer/types';

interface ClusterBasicStepProps {
  config: ClusterDeployConfig;
  updateConfig: (updates: Partial<ClusterDeployConfig>) => void;
  packages?: AvailableVersions | null;
  localPackages: PackageInfo[];
  packagesLoading: boolean;
  defaultVersion: string;
  deploymentModeLocked?: boolean;
}

export function ClusterBasicStep({
  config,
  updateConfig,
  packages,
  localPackages,
  packagesLoading,
  defaultVersion,
  deploymentModeLocked = false,
}: ClusterBasicStepProps) {
  const t = useTranslations();
  const {user} = useAuth();
  const isAdmin = Boolean(user?.is_admin);
  const [codeTouched, setCodeTouched] = React.useState(Boolean(config.clusterCode));

  const clusterCodeInvalid =
    config.clusterCode.length > 0 && !isValidClusterCode(config.clusterCode);

  const localVersionSet = React.useMemo(
    () => new Set(localPackages.map((pkg) => pkg.version)),
    [localPackages],
  );
  const selectableVersions = React.useMemo(
    () =>
      resolveSelectableSeatunnelVersions(packages, [
        config.version,
        defaultVersion,
      ]),
    [packages, config.version, defaultVersion],
  );
  const selectedVersionIsLocal = localVersionSet.has(config.version);

  return (
    <div className='h-full flex flex-col overflow-hidden'>
      <div className='flex-1 min-h-0 overflow-y-auto pr-4'>
        <div className='space-y-5 max-w-3xl mx-auto py-2'>
          <div className='grid grid-cols-1 items-start md:grid-cols-2 gap-4'>
            <Input
              id='cluster-name'
              label={t('cluster.name')}
              required
              value={config.name}
              onChange={(e) => {
                const newName = e.target.value;
                const updates: Partial<ClusterDeployConfig> = {name: newName};
                if (!codeTouched) {
                  updates.clusterCode = recommendClusterCode(newName);
                }
                updateConfig(updates);
              }}
              placeholder={t('cluster.namePlaceholder')}
              autoFocus
            />

            <div className='space-y-1'>
              <div className='flex items-center justify-between gap-2'>
                <label
                  htmlFor='cluster-code'
                  className='text-xs font-medium text-foreground'
                >
                  {`${t('cluster.clusterCode')} · ${t('common.optional')}`}
                </label>
                <HelpPopover
                  label={t('cluster.clusterCode')}
                  content={t('cluster.clusterCodeHint')}
                  data-testid='cluster-wizard-cluster-code-hint'
                />
              </div>
              <Input
                id='cluster-code'
                value={config.clusterCode}
                onChange={(e) => {
                  setCodeTouched(true);
                  updateConfig({
                    clusterCode: e.target.value.toLowerCase().trim(),
                  });
                }}
                placeholder={t('cluster.clusterCodePlaceholder')}
                className='font-mono text-xs'
                error={
                  clusterCodeInvalid
                    ? t('cluster.clusterCodeInvalid')
                    : undefined
                }
                description={
                  clusterCodeInvalid
                    ? undefined
                    : t('cluster.clusterCodeShortHint')
                }
              />
            </div>
          </div>

          <EnvironmentPicker
            value={config.environment}
            allowProduction={isAdmin}
            onChange={(environment) => updateConfig({environment})}
          />
          <Input
            id='cluster-desc'
            label={t('cluster.descriptionLabel')}
            value={config.description}
            onChange={(e) => updateConfig({description: e.target.value})}
            placeholder={t('cluster.descriptionPlaceholder')}
          />

          <div className='space-y-2'>
            <span className='block text-xs font-medium text-foreground'>
              {t('cluster.deploymentMode')}
            </span>
            <RadioCards
              layout='grid'
              disabled={deploymentModeLocked}
              value={config.deploymentMode}
              onValueChange={(value) => {
                if (deploymentModeLocked) {
                  return;
                }
                updateConfig({deploymentMode: value as DeploymentMode});
              }}
              options={[
                {
                  value: DeploymentMode.HYBRID,
                  label: t('cluster.modes.hybrid'),
                  description: t('cluster.hybridDescription'),
                  icon: <Layers className='h-4 w-4' aria-hidden />,
                  meta: (
                    <NeutralChip>
                      {t('cluster.wizard.modeBadgeLightweight')}
                    </NeutralChip>
                  ),
                },
                {
                  value: DeploymentMode.SEPARATED,
                  label: t('cluster.modes.separated'),
                  description: t('cluster.separatedDescription'),
                  icon: <Server className='h-4 w-4' aria-hidden />,
                  meta: (
                    <SoftChip tone='blue'>
                      {t('cluster.wizard.modeBadgeProduction')}
                    </SoftChip>
                  ),
                },
              ]}
            />
          </div>

          <div className='grid grid-cols-1 items-start md:grid-cols-2 gap-4 pt-4 border-t-[0.5px] border-border/80'>
            <div className='space-y-1.5'>
              <Select
                data-testid='cluster-wizard-version-select'
                label={t('installer.version')}
                value={config.version}
                displayValue={config.version || undefined}
                onValueChange={(value) => updateConfig({version: value})}
                disabled={packagesLoading}
                options={selectableVersions.map((version: string) => ({
                  value: version,
                  label: localVersionSet.has(version)
                    ? `${version} · ${t('cluster.wizard.localReady')}`
                    : version,
                }))}
              />
              <div className='flex min-h-5 flex-wrap items-center gap-1.5'>
                {selectedVersionIsLocal ? (
                  <SoftChip tone='emerald'>
                    <Download className='size-3.5' aria-hidden />
                    {t('cluster.wizard.localReady')}
                  </SoftChip>
                ) : null}
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>
  );
}

export default ClusterBasicStep;
