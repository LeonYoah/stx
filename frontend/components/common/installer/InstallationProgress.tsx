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

import { useEffect } from 'react';
import { useInstallation } from '@/hooks/use-installer';
import { StepStatusBadge } from './StepStatusBadge';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Button } from '@/components/ui/button';
import { Progress } from '@/components/ui/progress';
import { Separator } from '@/components/ui/separator';
import { ScrollArea } from '@/components/ui/scroll-area';
import {CircleAlert, CircleCheck, CircleX, Loader2} from 'lucide-react';
import {
  AnimatedClock3Icon as Clock3,
  AnimatedRefreshCwIcon as RefreshCw,
  AnimatedRotateCcwIcon as RotateCcw,
} from '@/components/icons/animated';
import { cn } from '@/lib/utils';
import { useTranslations } from 'next-intl';
import type { InstallationStatus, StepInfo, StepStatus } from '@/lib/services/installer/types';

interface InstallationProgressProps {

  hostId: number | string;

  pollInterval?: number;

  compact?: boolean;

  onComplete?: (status: InstallationStatus) => void;

  onFailed?: (status: InstallationStatus) => void;

  className?: string;
}

const stepNames: Record<string, { en: string; zh: string }> = {
  download: { en: 'Download Package', zh: '下载安装包' },
  verify: { en: 'Verify Checksum', zh: '校验文件' },
  extract: { en: 'Extract Package', zh: '解压安装包' },
  configure_cluster: { en: 'Configure Cluster', zh: '配置集群' },
  configure_checkpoint: { en: 'Configure Checkpoint', zh: '配置检查点' },
  configure_jvm: { en: 'Configure JVM', zh: '配置 JVM' },
  install_plugins: { en: 'Install Plugins', zh: '安装插件' },
  register_cluster: { en: 'Register Cluster', zh: '注册集群' },
  complete: { en: 'Complete', zh: '完成' },
};

function formatDuration(startTime?: string, endTime?: string): string {
  if (!startTime) {return '-';}

  const start = new Date(startTime).getTime();
  const end = endTime ? new Date(endTime).getTime() : Date.now();
  const duration = Math.floor((end - start) / 1000);

  if (duration < 60) {return `${duration}s`;}
  if (duration < 3600) {return `${Math.floor(duration / 60)}m ${duration % 60}s`;}
  return `${Math.floor(duration / 3600)}h ${Math.floor((duration % 3600) / 60)}m`;
}

function getOverallStatusIcon(status: StepStatus) {
  switch (status) {
    case 'success':
      return <CircleCheck className="h-6 w-6 text-green-500" />;
    case 'failed':
      return <CircleX className="h-6 w-6 text-red-500" />;
    case 'running':
      return <Loader2 className="h-6 w-6 text-blue-500 animate-spin" />;
    default:
      return <Clock3 className="h-6 w-6 text-muted-foreground" />;
  }
}

export function InstallationProgress({
  hostId,
  pollInterval = 2000,
  compact = false,
  onComplete,
  onFailed,
  className,
}: InstallationProgressProps) {
  const t = useTranslations();
  const {
    status,
    loading,
    error,
    retryStep,
    cancelInstallation,
    refresh,
  } = useInstallation(hostId, pollInterval);

  useEffect(() => {
    if (status?.status === 'success' && onComplete) {
      onComplete(status);
    } else if (status?.status === 'failed' && onFailed) {
      onFailed(status);
    }
  }, [status?.status, status, onComplete, onFailed]);

  if (!status && !loading) {
    return null;
  }

  if (loading && !status) {
    return (
      <Card className={cn('animate-pulse', className)}>
        <CardContent className="py-6">
          <div className="flex items-center justify-center gap-2 text-muted-foreground">
            <Loader2 className="h-4 w-4 animate-spin" />
            <span>{t('common.loading')}</span>
          </div>
        </CardContent>
      </Card>
    );
  }

  if (!status) {return null;}

  const failedStep = status.steps.find(s => s.status === 'failed');

  if (compact) {
    return (
      <div className={cn('space-y-3', className)}>

        <div className="space-y-1">
          <div className="flex items-center justify-between text-sm">
            <span className="text-muted-foreground">
              {stepNames[status.current_step]?.en || status.current_step}
            </span>
            <span className="font-medium">{status.progress}%</span>
          </div>
          <Progress value={status.progress} className="h-2" />
        </div>

        <div className="flex items-center justify-between">
          <StepStatusBadge status={status.status} size="sm" />
          {status.status === 'failed' && failedStep?.retryable && (
            <Button
              variant="outline"
              size="sm"
              onClick={() => retryStep(failedStep.step)}
              disabled={loading}
            >
              <RotateCcw className="size-3.5 mr-1" />
              {t('common.retry')}
            </Button>
          )}
        </div>

        {status.error && (
          <p className="text-xs text-destructive">{status.error}</p>
        )}
      </div>
    );
  }

  return (
    <Card className={className}>
      <CardHeader className="pb-3">
        <div className="flex items-center justify-between">
          <div className="flex items-center gap-3">
            {getOverallStatusIcon(status.status)}
            <div>
              <CardTitle className="text-lg">
                {t('installer.installationProgress')}
              </CardTitle>
              <CardDescription>
                {status.message || t('installer.installingSeaTunnel')}
              </CardDescription>
            </div>
          </div>
          <div className="flex items-center gap-2">
            <Button
              variant="ghost"
              size="icon"
              onClick={() => refresh()}
              disabled={loading}
            >
              <RefreshCw className={cn('h-4 w-4', loading && 'animate-spin')} />
            </Button>
            {status.status === 'running' && (
              <Button
                variant="outline"
                size="sm"
                onClick={() => cancelInstallation()}
                disabled={loading}
              >
                <CircleX className="h-4 w-4 mr-1" />
                {t('common.cancel')}
              </Button>
            )}
          </div>
        </div>
      </CardHeader>

      <CardContent className="space-y-4">

        <div className="space-y-2">
          <div className="flex items-center justify-between text-sm">
            <span className="text-muted-foreground">
              {t('installer.overallProgress')}
            </span>
            <span className="font-medium">{status.progress}%</span>
          </div>
          <Progress value={status.progress} className="h-3" />
        </div>

        <div className="flex items-center gap-4 text-sm text-muted-foreground">
          <div className="flex items-center gap-1">
            <Clock3 className="h-4 w-4" />
            <span>{t('installer.duration')}: {formatDuration(status.start_time, status.end_time ?? undefined)}</span>
          </div>
        </div>

        <Separator />

        <ScrollArea className="h-[300px] pr-4">
          <div className="space-y-3">
            {status.steps.map((step, index) => (
              <StepItem
                key={step.step}
                step={step}
                index={index}
                isCurrentStep={step.step === status.current_step}
                onRetry={step.retryable && step.status === 'failed' ? () => retryStep(step.step) : undefined}
                loading={loading}
              />
            ))}
          </div>
        </ScrollArea>

        {(error || status.error) && (
          <>
            <Separator />
            <div className="flex items-start gap-2 p-3 rounded-md bg-destructive/10 text-destructive">
              <CircleAlert className="h-5 w-5 mt-0.5 flex-shrink-0" />
              <div className="text-sm">
                <p className="font-medium">{t('installer.installationFailed')}</p>
                <p className="mt-1">{error || status.error}</p>
              </div>
            </div>
          </>
        )}
      </CardContent>
    </Card>
  );
}

interface StepItemProps {
  step: StepInfo;
  index: number;
  isCurrentStep: boolean;
  onRetry?: () => void;
  loading?: boolean;
}

function StepItem({ step, index, isCurrentStep, onRetry, loading }: StepItemProps) {
  const t = useTranslations();
  const stepName = stepNames[step.step] || { en: step.name, zh: step.name };

  return (
    <div
      className={cn(
        'flex items-start gap-3 p-3 rounded-lg transition-colors',
        isCurrentStep && 'bg-muted/50',
        step.status === 'failed' && 'bg-destructive/5'
      )}
    >

      <div className="flex-shrink-0 mt-0.5">
        <div
          className={cn(
            'w-8 h-8 rounded-full flex items-center justify-center text-sm font-medium',
            step.status === 'success' && 'bg-green-100 text-green-700 dark:bg-green-900/30 dark:text-green-300',
            step.status === 'failed' && 'bg-red-100 text-red-700 dark:bg-red-900/30 dark:text-red-300',
            step.status === 'running' && 'bg-blue-100 text-blue-700 dark:bg-blue-900/30 dark:text-blue-300',
            step.status === 'pending' && 'bg-muted text-muted-foreground',
            step.status === 'skipped' && 'bg-gray-100 text-gray-500 dark:bg-gray-800 dark:text-gray-400'
          )}
        >
          {step.status === 'running' ? (
            <Loader2 className="h-4 w-4 animate-spin" />
          ) : step.status === 'success' ? (
            <CircleCheck className="h-4 w-4" />
          ) : step.status === 'failed' ? (
            <CircleX className="h-4 w-4" />
          ) : (
            index + 1
          )}
        </div>
      </div>

      <div className="flex-1 min-w-0">
        <div className="flex items-center justify-between gap-2">
          <div>
            <p className="font-medium text-sm">{stepName.en}</p>
            <p className="text-xs text-muted-foreground">{stepName.zh}</p>
          </div>
          <StepStatusBadge status={step.status} size="sm" showLabel={false} />
        </div>

        {step.status === 'running' && step.progress > 0 && (
          <div className="mt-2">
            <Progress value={step.progress} className="h-1.5" />
          </div>
        )}

        {step.message && (
          <p className="mt-1 text-xs text-muted-foreground truncate">
            {step.message}
          </p>
        )}

        {step.status === 'failed' && step.error && (
          <div className="mt-2 space-y-2">
            <p className="text-xs text-destructive">{step.error}</p>
            {onRetry && (
              <Button
                variant="outline"
                size="sm"
                onClick={onRetry}
                disabled={loading}
                className="h-7 text-xs"
              >
                <RotateCcw className="size-3.5 mr-1" />
                {t('common.retry')}
              </Button>
            )}
          </div>
        )}

        {(step.start_time || step.end_time) && (
          <p className="mt-1 text-xs text-muted-foreground">
            {formatDuration(step.start_time, step.end_time)}
          </p>
        )}
      </div>
    </div>
  );
}

export default InstallationProgress;
