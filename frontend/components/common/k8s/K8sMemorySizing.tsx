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
import {Input} from '@/components/arc/input/input';
import {memoryToMi} from '@/components/common/cluster/wizard/K8sWizardSteps';

export const MIN_K8S_MEMORY_MB = 256;
export const RECOMMENDED_LARGE_JOB_FLOOR_MB = 512;

export function deriveK8sHeapMB(memory: string): number {
  const mi = memoryToMi(memory);
  if (mi <= 0) {
    return 0;
  }
  const aligned = Math.floor(Math.floor((mi * 3) / 4) / 64) * 64;
  if (aligned >= 64) {
    return aligned;
  }
  return Math.max(1, Math.floor((mi * 3) / 4));
}

export interface K8sMemoryMBFieldProps {
  label: string;
  value: string;
  onChange: (next: string) => void;
  testId?: string;
}

export function K8sMemoryMBField({
  label,
  value,
  onChange,
  testId,
}: K8sMemoryMBFieldProps) {
  const numericValue = memoryToMi(value);
  const displayValue = /^\d+$/.test(value.trim())
    ? value
    : numericValue > 0
      ? String(numericValue)
      : value;

  return (
    <Input
      label={label}
      type='number'
      min={MIN_K8S_MEMORY_MB}
      step={256}
      value={displayValue}
      onChange={(event) => onChange(event.target.value)}
      placeholder='2048'
      className='font-mono tabular-nums'
      data-testid={testId}
    />
  );
}

export interface K8sRoleMemoryFeedbackProps {
  memory: string;
  heapRaw?: string;
  testId?: string;
}

export function K8sRoleMemoryFeedback({
  memory,
  heapRaw,
  testId,
}: K8sRoleMemoryFeedbackProps) {
  const t = useTranslations();
  const mi = memoryToMi(memory);
  if (mi <= 0) {
    return null;
  }
  if (mi < MIN_K8S_MEMORY_MB) {
    return (
      <p className='text-[11px] text-destructive tabular-nums' data-testid={testId}>
        {t('cluster.k8s.memoryFloorWarning', {min: MIN_K8S_MEMORY_MB})}
      </p>
    );
  }
  const derived = deriveK8sHeapMB(memory);
  const manualHeap = parseInt(heapRaw || '', 10);
  const effectiveHeap = manualHeap > 0 ? manualHeap : derived;
  const maxSafeHeap = Math.floor((mi * 4) / 5);
  if (effectiveHeap > maxSafeHeap) {
    return (
      <p className='text-[11px] text-destructive tabular-nums' data-testid={testId}>
        {t('cluster.k8s.heapRedlineError', {
          heap: effectiveHeap,
          memory: mi,
          limit: maxSafeHeap,
        })}
      </p>
    );
  }
  const offHeap = Math.max(0, mi - effectiveHeap);
  if (
    effectiveHeap < RECOMMENDED_LARGE_JOB_FLOOR_MB ||
    offHeap < RECOMMENDED_LARGE_JOB_FLOOR_MB
  ) {
    return (
      <p
        className='text-[11px] text-amber-600 dark:text-amber-400 tabular-nums'
        data-testid={testId}
      >
        {t('cluster.k8s.heapLargeJobWarning', {heap: effectiveHeap, offHeap})}
      </p>
    );
  }
  return (
    <p className='text-[11px] text-muted-foreground tabular-nums' data-testid={testId}>
      {t('cluster.k8s.heapDerivationHint', {heap: effectiveHeap, offHeap})}
    </p>
  );
}
