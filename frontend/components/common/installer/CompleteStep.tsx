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
import {useRouter} from 'next/navigation';
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card';
import {Button} from '@/components/ui/button';
import {Badge} from '@/components/ui/badge';
import {Separator} from '@/components/ui/separator';
import {cn} from '@/lib/utils';
import {ArrowRight, PartyPopper, TriangleAlert} from 'lucide-react';
import {
  AnimatedClock3Icon as Clock3,
  AnimatedPackageIcon as Package,
  AnimatedPlayIcon as Play,
  AnimatedServerIcon as Server,
} from '@/components/icons/animated';
import type {InstallationStatus} from '@/lib/services/installer/types';

interface CompleteStepProps {

  status: InstallationStatus | null;

  hostId: number | string;

  hostName?: string;

  clusterId?: number | string;

  selectedPlugins: string[];

  onClose: () => void;
}

function formatDuration(startTime?: string, endTime?: string): string {
  if (!startTime || !endTime) {
    return '-';
  }

  const start = new Date(startTime).getTime();
  const end = new Date(endTime).getTime();
  const duration = Math.floor((end - start) / 1000);

  if (duration < 60) {
    return `${duration} seconds`;
  }
  if (duration < 3600) {
    return `${Math.floor(duration / 60)} minutes ${duration % 60} seconds`;
  }
  return `${Math.floor(duration / 3600)} hours ${Math.floor((duration % 3600) / 60)} minutes`;
}

export function CompleteStep({
  status,
  hostId,
  hostName,
  clusterId,
  selectedPlugins,
  onClose,
}: CompleteStepProps) {
  const t = useTranslations();
  const router = useRouter();

  const isSuccess = status?.status === 'success';
  const isFailed = status?.status === 'failed';

  const handleViewHost = () => {
    onClose();
    router.push(`/hosts?id=${hostId}`);
  };

  const handleViewCluster = () => {
    if (clusterId) {
      onClose();
      router.push(`/clusters/${clusterId}`);
    }
  };

  const handleGoToPlugins = () => {
    onClose();
    router.push('/plugins');
  };

  const successfulSteps =
    status?.steps.filter((s) => s.status === 'success').length || 0;
  const totalSteps = status?.steps.length || 0;

  return (
    <div className='space-y-6'>

      <Card
        className={cn(
          'border-2',
          isSuccess && 'border-green-500/50',
          isFailed && 'border-red-500/50',
        )}
        data-testid='install-complete-result'
      >
        <CardContent className='pt-8 pb-6'>
          <div className='text-center'>

            <div
              className={cn(
                'mx-auto w-20 h-20 rounded-full flex items-center justify-center mb-4',
                isSuccess && 'bg-green-100 dark:bg-green-900/30',
                isFailed && 'bg-red-100 dark:bg-red-900/30',
              )}
            >
              {isSuccess ? (
                <PartyPopper className='h-10 w-10 text-green-600 dark:text-green-400' />
              ) : (
                <TriangleAlert className='h-10 w-10 text-red-600 dark:text-red-400' />
              )}
            </div>

            <h2
              className={cn(
                'text-2xl font-bold mb-2',
                isSuccess && 'text-green-600 dark:text-green-400',
                isFailed && 'text-red-600 dark:text-red-400',
              )}
            >
              {isSuccess
                ? t('installer.installationSuccess')
                : t('installer.installationFailed')}
            </h2>

            <p className='text-muted-foreground'>
              {isSuccess
                ? t('installer.installationComplete')
                : status?.error ||
                  t('installer.installationFailedDesc') ||
                  'Installation encountered an error'}
            </p>
          </div>
        </CardContent>
      </Card>

      <Card>
        <CardHeader className='pb-3'>
          <CardTitle className='text-base'>
            {t('installer.installationSummary') || 'Installation Summary'}
          </CardTitle>
        </CardHeader>
        <CardContent className='space-y-4'>

          <div className='flex items-center justify-between'>
            <span className='text-sm text-muted-foreground'>
              {t('host.name')}
            </span>
            <span className='font-medium'>{hostName || `Host #${hostId}`}</span>
          </div>

          <div className='flex items-center justify-between'>
            <span className='text-sm text-muted-foreground'>
              {t('installer.duration')}
            </span>
            <div className='flex items-center gap-1'>
              <Clock3 className='h-4 w-4 text-muted-foreground' />
              <span className='font-medium'>
                {formatDuration(
                  status?.start_time,
                  status?.end_time ?? undefined,
                )}
              </span>
            </div>
          </div>

          <div className='flex items-center justify-between'>
            <span className='text-sm text-muted-foreground'>
              {t('installer.stepsCompleted') || 'Steps Completed'}
            </span>
            <Badge variant={isSuccess ? 'default' : 'secondary'}>
              {successfulSteps}/{totalSteps}
            </Badge>
          </div>

          <Separator />

          {selectedPlugins.length > 0 && (
            <div>
              <h4 className='text-sm font-medium mb-2'>
                {t('installer.installedPlugins') || 'Installed Connectors'}
              </h4>
              <div className='flex flex-wrap gap-2'>
                {selectedPlugins.map((plugin) => (
                  <Badge key={plugin} variant='outline' className='gap-1'>
                    <Package className='size-3.5' />
                    {plugin}
                  </Badge>
                ))}
              </div>
            </div>
          )}

          {selectedPlugins.length === 0 && (
            <div className='flex items-center justify-between'>
              <span className='text-sm text-muted-foreground'>
                {t('installer.installedPlugins') || 'Installed Connectors'}
              </span>
              <span className='text-sm text-muted-foreground'>
                {t('installer.noPluginsInstalled') || 'No connectors installed'}
              </span>
            </div>
          )}
        </CardContent>
      </Card>

      <Card>
        <CardHeader className='pb-3'>
          <CardTitle className='text-base'>
            {t('installer.nextSteps') || 'Next Steps'}
          </CardTitle>
          <CardDescription>
            {t('installer.nextStepsDesc') || 'What would you like to do next?'}
          </CardDescription>
        </CardHeader>
        <CardContent>
          <div className='grid grid-cols-1 md:grid-cols-3 gap-4'>

            <Button
              variant='outline'
              className='h-auto py-4 flex flex-col items-center gap-2'
              onClick={handleViewHost}
            >
              <Server className='h-6 w-6' />
              <span>{t('installer.viewHost')}</span>
            </Button>

            {clusterId && (
              <Button
                variant='outline'
                className='h-auto py-4 flex flex-col items-center gap-2'
                onClick={handleViewCluster}
                disabled={!isSuccess}
              >
                <Play className='h-6 w-6' />
                <span>{t('installer.startCluster')}</span>
              </Button>
            )}

            <Button
              variant='outline'
              className='h-auto py-4 flex flex-col items-center gap-2'
              onClick={handleGoToPlugins}
            >
              <Package className='h-6 w-6' />
              <span>{t('installer.goToPlugins') || 'Plugin Marketplace'}</span>
            </Button>
          </div>
        </CardContent>
      </Card>

      <div className='flex justify-center'>
        <Button onClick={onClose} className='gap-2'>
          {t('common.close')}
          <ArrowRight className='h-4 w-4' />
        </Button>
      </div>
    </div>
  );
}

export default CompleteStep;
