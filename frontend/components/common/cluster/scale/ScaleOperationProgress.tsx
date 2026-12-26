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

import {useCallback, useEffect, useRef, useState} from 'react';
import {useTranslations} from 'next-intl';
import {toast} from '@/lib/toast';
import {Circle, CircleCheck, CircleX, Loader2, MinusCircle, TriangleAlert} from 'lucide-react';
import {AnimatedRotateCcwIcon as RotateCcw} from '@/components/icons/animated';

import services from '@/lib/services';
import {Button} from '@/components/arc/button/button';
import {EnvironmentBadge} from '@/components/common/cluster/ClusterEnvironment';
import {ConfirmDialog} from '@/components/common/layout';
import {isProduction} from '@/components/common/sync/environment';
import type {
  ScaleOperationInfo,
  ScaleStepState,
  ScaleStepStatus,
} from '@/lib/services/cluster';

const POLL_INTERVAL_MS = 2000;

export interface ScaleOperationProgressProps {
  clusterId: number;
  clusterName?: string;
  clusterEnvironment?: string;
  operationId: number;

  initial?: ScaleOperationInfo | null;

  onFinished?: (operation: ScaleOperationInfo) => void;
}

function StepIcon({status}: {status: ScaleStepStatus}) {
  switch (status) {
    case 'succeeded':
      return <CircleCheck className='h-4 w-4 shrink-0 text-green-600' />;
    case 'running':
      return <Loader2 className='h-4 w-4 shrink-0 animate-spin text-primary' />;
    case 'partial':
      return <TriangleAlert className='h-4 w-4 shrink-0 text-amber-500' />;
    case 'failed':
      return <CircleX className='h-4 w-4 shrink-0 text-red-600' />;
    case 'skipped':
      return <MinusCircle className='h-4 w-4 shrink-0 text-muted-foreground' />;
    default:
      return <Circle className='h-4 w-4 shrink-0 text-muted-foreground/60' />;
  }
}

export function ScaleOperationProgress({
  clusterId,
  clusterName,
  clusterEnvironment,
  operationId,
  initial,
  onFinished,
}: ScaleOperationProgressProps) {
  const t = useTranslations('cluster.scale');
  const commonT = useTranslations('common');
  const isProd = isProduction({environment: clusterEnvironment});
  const displayClusterName = clusterName || `#${clusterId}`;
  const [operation, setOperation] = useState<ScaleOperationInfo | null>(
    initial ?? null,
  );
  const [retrying, setRetrying] = useState(false);
  const [prodRetryOpen, setProdRetryOpen] = useState(false);
  const finishedRef = useRef<string>('');
  const onFinishedRef = useRef(onFinished);
  useEffect(() => {
    onFinishedRef.current = onFinished;
  }, [onFinished]);

  const load = useCallback(async () => {
    try {
      const next = await services.clusterScale.getOperation(
        clusterId,
        operationId,
      );
      setOperation(next);
      return next;
    } catch {

      return null;
    }
  }, [clusterId, operationId]);

  useEffect(() => {
    let cancelled = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const tick = async () => {
      const next = await load();
      if (cancelled) {
        return;
      }
      if (!next || next.status === 'running') {
        timer = setTimeout(tick, POLL_INTERVAL_MS);
      }
    };
    void tick();
    return () => {
      cancelled = true;
      if (timer) {
        clearTimeout(timer);
      }
    };

  }, [load, retrying]);

  useEffect(() => {
    if (!operation || operation.status === 'running') {
      return;
    }
    const key = `${operation.status}-${operation.updated_at}`;
    if (finishedRef.current === key) {
      return;
    }
    finishedRef.current = key;
    onFinishedRef.current?.(operation);
  }, [operation]);

  const executeRetry = async () => {
    setRetrying(true);
    try {
      const result = await services.clusterScale.retryOperation(
        clusterId,
        operationId,
      );
      if (result.operation) {
        setOperation(result.operation);
      }
      toast.success(t('retrySubmitted'));
    } catch (error) {
      toast.error(error instanceof Error ? error.message : String(error));
    } finally {
      setRetrying(false);
    }
  };

  const handleRetry = () => {
    if (isProd) {
      setProdRetryOpen(true);
      return;
    }
    void executeRetry();
  };

  const handleConfirmProdRetry = async () => {
    await executeRetry();
    setProdRetryOpen(false);
  };

  const plannedSteps = operation?.plan?.steps ?? [];
  const steps: ScaleStepState[] =
    operation && operation.steps.length > 0
      ? operation.steps
      : plannedSteps.map((name) => ({name, status: 'pending', attempts: 0}));

  const status = operation?.status ?? 'running';

  return (
    <div className='space-y-3'>
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <div className='flex flex-wrap items-center gap-2'>
          <h4 className='text-sm font-semibold'>{t('progressTitle')}</h4>
          {clusterEnvironment !== undefined ? (
            <EnvironmentBadge environment={clusterEnvironment} />
          ) : null}
        </div>
        {status === 'failed' && operation?.retryable && (
          <Button
            type='button'
            size='sm'
            variant='secondary'
            data-testid='scale-operation-retry'
            onClick={handleRetry}
            loading={retrying}
          >
            <RotateCcw className='size-3.5' aria-hidden />
            {t('retry')}
          </Button>
        )}
      </div>

      <ol className='space-y-1.5'>
        {steps.map((step) => (
          <li
            key={step.name}
            className='flex items-start gap-2 rounded-md px-2 py-1.5 text-sm odd:bg-muted/30'
          >
            <StepIcon status={step.status} />
            <div className='min-w-0 flex-1'>
              <div className='flex flex-wrap items-center gap-x-2'>
                <span className='font-medium'>{t(`steps.${step.name}`)}</span>
                <span className='text-xs tabular-nums text-muted-foreground'>
                  {t(`stepStatus.${step.status}`)}
                  {step.attempts > 1 &&
                    ` · ${t('attempts', {count: step.attempts})}`}
                </span>
              </div>
              {step.error ? (
                <p className='break-words text-xs text-red-600'>{step.error}</p>
              ) : (
                step.message && (
                  <p className='break-words text-xs text-muted-foreground'>
                    {step.message}
                  </p>
                )
              )}
            </div>
          </li>
        ))}
      </ol>

      {status === 'running' && (
        <p className='text-xs text-muted-foreground'>{t('operationRunning')}</p>
      )}
      {status === 'succeeded' && (
        <p className='text-sm font-medium text-green-700 dark:text-green-400'>
          {operation && operation.warnings.length > 0
            ? t('operationSucceededWithWarnings', {
                count: operation.warnings.length,
              })
            : t('operationSucceeded')}
        </p>
      )}
      {status === 'succeeded' && operation && operation.warnings.length > 0 && (
        <ul className='list-disc space-y-0.5 pl-5 text-xs text-amber-700 dark:text-amber-400'>
          {operation.warnings.map((warning, index) => (
            <li key={index} className='break-words'>
              {warning}
            </li>
          ))}
        </ul>
      )}
      {status === 'failed' && (
        <p className='break-words text-sm font-medium text-destructive'>
          {t('operationFailed', {error: operation?.error || '-'})}
        </p>
      )}

      <ConfirmDialog
        open={prodRetryOpen}
        onOpenChange={setProdRetryOpen}
        title={t('prodConfirmTitle')}
        description={t('prodConfirmDesc', {
          cluster: displayClusterName,
          action: t(
            `kind.${operation?.kind === 'scale_in' ? 'scale_in' : 'scale_out'}`,
          ),
          count: 1,
        })}
        cancelLabel={commonT('cancel')}
        confirmLabel={t('retry')}
        confirmVariant={operation?.kind === 'scale_in' ? 'danger' : 'primary'}
        loading={retrying}
        onConfirm={handleConfirmProdRetry}
        dialogTestId='scale-retry-prod-confirm-dialog'
        confirmTestId='scale-retry-prod-confirm-submit'
      >
        <EnvironmentBadge environment={clusterEnvironment} />
      </ConfirmDialog>
    </div>
  );
}
