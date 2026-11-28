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

import {useCallback, useEffect, useState} from 'react';
import {useTranslations} from 'next-intl';
import {Input} from '@/components/arc/input/input';
import {Select} from '@/components/arc/select/select';
import {
  deriveK8sHeapMB,
  K8sMemoryMBField,
  K8sRoleMemoryFeedback,
  MIN_K8S_MEMORY_MB,
} from '@/components/common/k8s/K8sMemorySizing';
import {DEFAULT_STX_MANAGER_SA} from '@/lib/k8s-rbac-templates';
import {K8sEngineSATemplateSection} from '@/components/common/host/K8sEngineSATemplateSection';
import services from '@/lib/services';
import type {K8sWizardFormState} from './types';

interface K8sResourcesStepProps {
  form: K8sWizardFormState;
  onChange: (updater: (prev: K8sWizardFormState) => K8sWizardFormState) => void;
}

export const MIN_K8S_SESSION_MEMORY_MB = MIN_K8S_MEMORY_MB;
export const deriveK8sSessionHeapMB = deriveK8sHeapMB;

function NamespaceObjectField({
  label,
  value,
  onChange,
  placeholder,
  objects,
  allowAutoLabel,
  testId,
}: {
  label: string;
  value: string;
  onChange: (next: string) => void;
  placeholder: string;
  objects: string[];
  allowAutoLabel?: string;
  testId?: string;
}) {
  if (objects.length > 0) {
    const options = allowAutoLabel
      ? [{value: '__auto__', label: allowAutoLabel}, ...objects.map((name) => ({value: name, label: name}))]
      : objects.map((name) => ({value: name, label: name}));
    const selectValue = allowAutoLabel ? (value || '__auto__') : value;
    return (
      <div className='space-y-1.5'>
        <Select
          label={label}
          value={selectValue}
          onValueChange={(next) => onChange(allowAutoLabel && next === '__auto__' ? '' : next)}
          options={options}
          placeholder={placeholder}
          data-testid={testId}
        />
      </div>
    );
  }
  return (
    <div className='space-y-1.5'>
      <Input
        label={label}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        placeholder={placeholder}
        data-testid={testId}
      />
    </div>
  );
}

export function K8sResourcesStep({form, onChange}: K8sResourcesStepProps) {
  const t = useTranslations();
  const [advancedOpen, setAdvancedOpen] = useState(false);
  const [serviceAccounts, setServiceAccounts] = useState<string[]>([]);
  const [refreshingSAs, setRefreshingSAs] = useState(false);

  const patch = (partial: Partial<K8sWizardFormState>) =>
    onChange((prev) => ({...prev, ...partial}));

  // 过滤控制面账号，避免引擎 Pod 误继承控制面权限。
  // Filter out the control-plane SA so engine pods never inherit manager privileges.
  const loadServiceAccounts = useCallback(
    async (hostId: number, namespace: string, preferredSA?: string) => {
      setRefreshingSAs(true);
      try {
        const list = await services.host.listK8sNamespaceObjects(
          hostId,
          namespace,
          'serviceaccounts',
        );
        if (Array.isArray(list)) {
          const filtered = list.filter((sa) => sa !== DEFAULT_STX_MANAGER_SA);
          setServiceAccounts(filtered);
          if (preferredSA && filtered.includes(preferredSA)) {
            onChange((prev) => ({...prev, service_account: preferredSA}));
          }
        }
      } catch {
        setServiceAccounts([]);
      } finally {
        setRefreshingSAs(false);
      }
    },
    [onChange],
  );

  useEffect(() => {
    if (!form.host_id || !form.namespace.trim()) {
      setServiceAccounts([]);
      return;
    }
    void loadServiceAccounts(form.host_id, form.namespace.trim());
  }, [form.host_id, form.namespace, loadServiceAccounts]);

  const refreshServiceAccounts = useCallback(
    async (preferredSA: string) => {
      if (!form.host_id || !form.namespace.trim()) {
        return;
      }
      await loadServiceAccounts(form.host_id, form.namespace.trim(), preferredSA);
    },
    [form.host_id, form.namespace, loadServiceAccounts],
  );

  const separated = form.deployment_mode !== 'hybrid';

  return (
    <div className='space-y-4' data-testid='k8s-resources-step'>
      {separated ? (
        <div className='space-y-4'>
          <div className='space-y-1.5'>
            <div className='grid grid-cols-2 gap-3 sm:grid-cols-4'>
              <Input
                label={t('cluster.k8s.masterReplicas')}
                type='number'
                min={1}
                value={form.master_replicas}
                onChange={(event) => patch({master_replicas: Number(event.target.value) || 1})}
                className='font-mono tabular-nums'
                data-testid='k8s-master-replicas'
              />
              <Input
                label={t('cluster.k8s.masterCpu')}
                value={form.master_cpu}
                onChange={(e) => patch({master_cpu: e.target.value})}
                placeholder='0.5'
                className='font-mono tabular-nums'
              />
              <K8sMemoryMBField
                label={t('cluster.k8s.masterMemory')}
                value={form.master_memory}
                onChange={(next) => patch({master_memory: next})}
                testId='k8s-master-memory'
              />
              <Input
                label={t('cluster.k8s.masterJvmHeap')}
                type='number'
                min={128}
                step={64}
                value={form.master_heap_mb}
                onChange={(e) => patch({master_heap_mb: e.target.value})}
                placeholder={t('cluster.k8s.heapAutoPlaceholder', {
                  heap: deriveK8sHeapMB(form.master_memory) || 1536,
                })}
                className='font-mono tabular-nums'
                data-testid='k8s-master-heap'
              />
            </div>
            <K8sRoleMemoryFeedback
              memory={form.master_memory}
              heapRaw={form.master_heap_mb}
              testId='k8s-master-heap-hint'
            />
          </div>

          <div className='space-y-1.5'>
            <div className='grid grid-cols-2 gap-3 sm:grid-cols-4'>
              <Input
                label={t('cluster.k8s.workerReplicas')}
                type='number'
                min={1}
                value={form.worker_replicas}
                onChange={(event) => patch({worker_replicas: Number(event.target.value) || 1})}
                className='font-mono tabular-nums'
                data-testid='k8s-worker-replicas'
              />
              <Input
                label={t('cluster.k8s.workerCpu')}
                value={form.worker_cpu}
                onChange={(e) => patch({worker_cpu: e.target.value})}
                placeholder='1'
                className='font-mono tabular-nums'
              />
              <K8sMemoryMBField
                label={t('cluster.k8s.workerMemory')}
                value={form.worker_memory}
                onChange={(next) => patch({worker_memory: next})}
                testId='k8s-worker-memory'
              />
              <Input
                label={t('cluster.k8s.workerJvmHeap')}
                type='number'
                min={128}
                step={64}
                value={form.worker_heap_mb}
                onChange={(e) => patch({worker_heap_mb: e.target.value})}
                placeholder={t('cluster.k8s.heapAutoPlaceholder', {
                  heap: deriveK8sHeapMB(form.worker_memory) || 1536,
                })}
                className='font-mono tabular-nums'
                data-testid='k8s-worker-heap'
              />
            </div>
            <K8sRoleMemoryFeedback
              memory={form.worker_memory}
              heapRaw={form.worker_heap_mb}
              testId='k8s-worker-heap-hint'
            />
          </div>
        </div>
      ) : (
        <div className='space-y-1.5'>
          <div className='grid grid-cols-2 gap-3 sm:grid-cols-4'>
            <Input
              label={t('cluster.k8s.hybridReplicas')}
              type='number'
              min={1}
              value={form.hybrid_replicas}
              onChange={(event) => patch({hybrid_replicas: Number(event.target.value) || 1})}
              className='font-mono tabular-nums'
              data-testid='k8s-hybrid-replicas'
            />
            <Input
              label={t('cluster.k8s.hybridCpu')}
              value={form.hybrid_cpu}
              onChange={(e) => patch({hybrid_cpu: e.target.value})}
              placeholder='1'
              className='font-mono tabular-nums'
            />
            <K8sMemoryMBField
              label={t('cluster.k8s.hybridMemory')}
              value={form.hybrid_memory}
              onChange={(next) => patch({hybrid_memory: next})}
              testId='k8s-hybrid-memory'
            />
            <Input
              label={t('cluster.k8s.hybridJvmHeap')}
              type='number'
              min={128}
              step={64}
              value={form.hybrid_heap_mb}
              onChange={(e) => patch({hybrid_heap_mb: e.target.value})}
              placeholder={t('cluster.k8s.heapAutoPlaceholder', {
                heap: deriveK8sHeapMB(form.hybrid_memory) || 3072,
              })}
              className='font-mono tabular-nums'
              data-testid='k8s-hybrid-heap'
            />
          </div>
          <K8sRoleMemoryFeedback
            memory={form.hybrid_memory}
            heapRaw={form.hybrid_heap_mb}
            testId='k8s-hybrid-heap-hint'
          />
        </div>
      )}

      <div className='border-t-[0.5px] border-border/80 pt-3'>
        <button
          type='button'
          className='text-xs text-muted-foreground hover:text-foreground'
          onClick={() => setAdvancedOpen((open) => !open)}
          data-testid='k8s-advanced-toggle'
        >
          {advancedOpen ? '▾' : '▸'} {t('cluster.k8s.advancedOptions')}
        </button>
        {advancedOpen ? (
          <div className='mt-3 space-y-2.5'>
            <NamespaceObjectField
              label={t('cluster.k8s.serviceAccount')}
              value={form.service_account}
              onChange={(next) => patch({service_account: next})}
              placeholder={t('cluster.k8s.optionalPlaceholder')}
              objects={serviceAccounts}
              allowAutoLabel={t('cluster.k8s.serviceAccountAuto')}
              testId='k8s-service-account'
            />
            <K8sEngineSATemplateSection
              namespace={form.namespace.trim() || 'seatunnel'}
              onRefreshAccounts={refreshServiceAccounts}
              refreshing={refreshingSAs}
            />
          </div>
        ) : null}
      </div>
    </div>
  );
}
