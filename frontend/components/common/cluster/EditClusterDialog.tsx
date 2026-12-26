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
import {useCallback, useEffect, useMemo, useState} from 'react';
import {useTranslations} from 'next-intl';
import {Info, RefreshCw} from 'lucide-react';
import {Button} from '@/components/arc/button/button';
import {Dialog, DialogContent} from '@/components/arc/dialog/dialog';
import {Input} from '@/components/arc/input/input';
import {Select} from '@/components/arc/select/select';
import {Tabs, TabsContent, TabsList, TabsTrigger} from '@/components/arc/tabs/tabs';
import {DirtyCloseDialog, NeutralChip} from '@/components/common/layout';
import {
  deriveK8sHeapMB,
  K8sMemoryMBField,
  K8sRoleMemoryFeedback,
  MIN_K8S_MEMORY_MB,
} from '@/components/common/k8s/K8sMemorySizing';
import {
  K8sNodeSchedulingSection,
  type K8sNodeSchedulingValue,
} from '@/components/common/k8s/K8sNodeSchedulingSection';
import {
  areNodeSelectorMapsEqual,
  areTolerationListsEqual,
  nodeSelectorMapToPairs,
  normalizeTolerationSpecs,
  parseNodeSelectorPairs,
} from '@/components/common/k8s/k8s-node-scheduling-utils';
import {
  memoryToMi,
  normalizeK8sMemoryQuantity,
} from '@/components/common/cluster/wizard/K8sWizardSteps';
import {Textarea} from '@/components/ui/textarea';
import {isK8sSessionInfra} from '@/lib/infra';
import {DEFAULT_STX_MANAGER_SA} from '@/lib/k8s-rbac-templates';
import services from '@/lib/services';
import type {
  ClusterInfo,
  K8sSessionRoleWorkloadUpdate,
  K8sSessionWorkloadSpec,
  K8sSessionWorkloadSpecUpdate,
  UpdateClusterRequest,
} from '@/lib/services/cluster/types';
import {toast} from '@/lib/toast';

interface EditClusterDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  cluster: ClusterInfo;
  onSuccess: () => void;
}

interface RoleDraft {
  replicas: string;
  cpu: string;
  memory: string;
  heap_mb: string;
}

interface WorkloadDraft extends K8sNodeSchedulingValue {
  service_account: string;
  master: RoleDraft;
  worker: RoleDraft;
  hybrid: RoleDraft;
}

const EMPTY_ROLE_DRAFT: RoleDraft = {
  replicas: '1',
  cpu: '',
  memory: '',
  heap_mb: '',
};

const EMPTY_WORKLOAD_DRAFT: WorkloadDraft = {
  service_account: '',
  master: EMPTY_ROLE_DRAFT,
  worker: EMPTY_ROLE_DRAFT,
  hybrid: EMPTY_ROLE_DRAFT,
  split_node_scheduling: false,
  node_selector_pairs: [],
  master_node_selector_pairs: [],
  worker_node_selector_pairs: [],
  tolerations: [],
  master_tolerations: [],
  worker_tolerations: [],
};

function specToDraft(spec: K8sSessionWorkloadSpec): WorkloadDraft {
  return {
    service_account: spec.service_account || '',
    master: spec.master
      ? {
          replicas: String(spec.master.replicas),
          cpu: spec.master.cpu || '',
          memory: spec.master.memory || '',
          heap_mb: spec.master.heap_mb ? String(spec.master.heap_mb) : '',
        }
      : EMPTY_ROLE_DRAFT,
    worker: spec.worker
      ? {
          replicas: String(spec.worker.replicas),
          cpu: spec.worker.cpu || '',
          memory: spec.worker.memory || '',
          heap_mb: spec.worker.heap_mb ? String(spec.worker.heap_mb) : '',
        }
      : EMPTY_ROLE_DRAFT,
    hybrid: spec.hybrid
      ? {
          replicas: String(spec.hybrid.replicas),
          cpu: spec.hybrid.cpu || '',
          memory: spec.hybrid.memory || '',
          heap_mb: spec.hybrid.heap_mb ? String(spec.hybrid.heap_mb) : '',
        }
      : EMPTY_ROLE_DRAFT,
    split_node_scheduling: Boolean(spec.split_node_scheduling),
    node_selector_pairs: nodeSelectorMapToPairs(spec.node_selector),
    master_node_selector_pairs: nodeSelectorMapToPairs(spec.master_node_selector),
    worker_node_selector_pairs: nodeSelectorMapToPairs(spec.worker_node_selector),
    tolerations: spec.tolerations ? [...spec.tolerations] : [],
    master_tolerations: spec.master_tolerations ? [...spec.master_tolerations] : [],
    worker_tolerations: spec.worker_tolerations ? [...spec.worker_tolerations] : [],
  };
}

function isRoleDirty(
  draft: RoleDraft,
  initial: RoleDraft,
  jvmEditable: boolean,
): boolean {
  if (draft.replicas.trim() !== initial.replicas.trim()) {
    return true;
  }
  if (draft.cpu.trim() !== initial.cpu.trim()) {
    return true;
  }
  const draftMemMi = memoryToMi(draft.memory);
  const initMemMi = memoryToMi(initial.memory);
  if (draftMemMi !== initMemMi || (!draftMemMi && draft.memory.trim() !== initial.memory.trim())) {
    return true;
  }
  if (jvmEditable && draft.heap_mb.trim() !== initial.heap_mb.trim()) {
    return true;
  }
  return false;
}

function isSchedulingDirty(
  draft: WorkloadDraft,
  initial: WorkloadDraft,
  separated: boolean,
): boolean {
  if (separated && draft.split_node_scheduling !== initial.split_node_scheduling) {
    return true;
  }
  const pairsEqual = (a: string[], b: string[]) => {
    const pa = parseNodeSelectorPairs(a);
    const pb = parseNodeSelectorPairs(b);
    if (pa.invalid.length > 0 || pb.invalid.length > 0) {
      return a.join('\n') === b.join('\n');
    }
    return areNodeSelectorMapsEqual(pa.map, pb.map);
  };
  if (separated && draft.split_node_scheduling) {
    return (
      !pairsEqual(draft.master_node_selector_pairs, initial.master_node_selector_pairs) ||
      !pairsEqual(draft.worker_node_selector_pairs, initial.worker_node_selector_pairs) ||
      !areTolerationListsEqual(draft.master_tolerations, initial.master_tolerations) ||
      !areTolerationListsEqual(draft.worker_tolerations, initial.worker_tolerations)
    );
  }
  return (
    !pairsEqual(draft.node_selector_pairs, initial.node_selector_pairs) ||
    !areTolerationListsEqual(draft.tolerations, initial.tolerations)
  );
}

function buildRoleUpdate(
  draft: RoleDraft,
  initial: RoleDraft,
  jvmEditable: boolean,
): K8sSessionRoleWorkloadUpdate | undefined {
  const out: K8sSessionRoleWorkloadUpdate = {};
  if (draft.replicas.trim() !== initial.replicas.trim()) {
    const parsed = Number.parseInt(draft.replicas, 10);
    if (Number.isFinite(parsed) && parsed >= 0) {
      out.replicas = parsed;
    }
  }
  if (draft.cpu.trim() !== initial.cpu.trim()) {
    out.cpu = draft.cpu.trim();
  }
  const draftMemMi = memoryToMi(draft.memory);
  const initMemMi = memoryToMi(initial.memory);
  if (draftMemMi !== initMemMi) {
    out.memory = draft.memory.trim()
      ? normalizeK8sMemoryQuantity(draft.memory)
      : '';
  }
  if (jvmEditable && draft.heap_mb.trim() !== initial.heap_mb.trim()) {
    const parsedHeap = Number.parseInt(draft.heap_mb.trim(), 10);
    out.heap_mb = Number.isFinite(parsedHeap) && parsedHeap > 0 ? parsedHeap : 0;
  }
  return Object.keys(out).length > 0 ? out : undefined;
}

export function EditClusterDialog({
  open,
  onOpenChange,
  cluster,
  onSuccess,
}: EditClusterDialogProps) {
  const t = useTranslations();
  const {user} = useAuth();
  const isAdmin = Boolean(user?.is_admin);
  const isK8sSession = isK8sSessionInfra(cluster.infra_type);

  const [activeTab, setActiveTab] = useState<'basic' | 'workload'>('basic');
  const [loading, setLoading] = useState(false);
  const [confirmClose, setConfirmClose] = useState(false);

  const [name, setName] = useState('');
  const [environment, setEnvironment] = useState('');
  const [description, setDescription] = useState('');
  const [version, setVersion] = useState('');
  const [nameError, setNameError] = useState<string | undefined>(undefined);

  const [workloadSpec, setWorkloadSpec] =
    useState<K8sSessionWorkloadSpec | null>(null);
  const [workloadLoading, setWorkloadLoading] = useState(false);
  const [workloadError, setWorkloadError] = useState<string | null>(null);
  const [workloadDraft, setWorkloadDraft] =
    useState<WorkloadDraft>(EMPTY_WORKLOAD_DRAFT);
  const [initialWorkloadDraft, setInitialWorkloadDraft] =
    useState<WorkloadDraft>(EMPTY_WORKLOAD_DRAFT);
  const [serviceAccounts, setServiceAccounts] = useState<string[]>([]);

  const loadWorkloadSpec = useCallback(async (clusterId: number) => {
    setWorkloadLoading(true);
    setWorkloadError(null);
    try {
      const res = await services.cluster.getK8sWorkloadSpecSafe(clusterId);
      if (res.success && res.data) {
        const nextDraft = specToDraft(res.data);
        setWorkloadSpec(res.data);
        setWorkloadDraft(nextDraft);
        setInitialWorkloadDraft(nextDraft);
        if (res.data.host_id > 0 && res.data.namespace) {
          try {
            const list = await services.host.listK8sNamespaceObjects(
              res.data.host_id,
              res.data.namespace,
              'serviceaccounts',
            );
            if (Array.isArray(list)) {
              setServiceAccounts(
                list.filter((sa) => sa !== DEFAULT_STX_MANAGER_SA),
              );
            }
          } catch {
            setServiceAccounts([]);
          }
        }
      } else {
        setWorkloadSpec(null);
        setWorkloadError(res.error || t('cluster.k8s.workloadSpecLoadError'));
      }
    } finally {
      setWorkloadLoading(false);
    }
  }, [t]);

  useEffect(() => {
    if (open && cluster) {
      setActiveTab('basic');
      setName(cluster.name);
      setEnvironment(cluster.environment || '');
      setDescription(cluster.description || '');
      setVersion(cluster.version || '');
      setNameError(undefined);
      setConfirmClose(false);
      setWorkloadSpec(null);
      setWorkloadError(null);
      setWorkloadDraft(EMPTY_WORKLOAD_DRAFT);
      setInitialWorkloadDraft(EMPTY_WORKLOAD_DRAFT);
      setServiceAccounts([]);
      if (isK8sSession) {
        void loadWorkloadSpec(cluster.id);
      }
    }
  }, [open, cluster, isK8sSession, loadWorkloadSpec]);

  const separated = workloadSpec ? workloadSpec.deployment_mode !== 'hybrid' : cluster.deployment_mode !== 'hybrid';

  const metaDirty =
    name !== cluster.name ||
    environment !== (cluster.environment || '') ||
    description !== (cluster.description || '') ||
    version !== (cluster.version || '');

  const workloadDirty = useMemo(() => {
    if (!isK8sSession || !workloadSpec) {
      return false;
    }
    if (workloadDraft.service_account.trim() !== initialWorkloadDraft.service_account.trim()) {
      return true;
    }
    if (separated) {
      if (
        workloadSpec.master &&
        isRoleDirty(workloadDraft.master, initialWorkloadDraft.master, workloadSpec.jvm_editable)
      ) {
        return true;
      }
      if (
        workloadSpec.worker &&
        isRoleDirty(workloadDraft.worker, initialWorkloadDraft.worker, workloadSpec.jvm_editable)
      ) {
        return true;
      }
    } else if (
      workloadSpec.hybrid &&
      isRoleDirty(workloadDraft.hybrid, initialWorkloadDraft.hybrid, workloadSpec.jvm_editable)
    ) {
      return true;
    }
    return isSchedulingDirty(workloadDraft, initialWorkloadDraft, separated);
  }, [isK8sSession, workloadSpec, workloadDraft, initialWorkloadDraft, separated]);

  const isDirty = metaDirty || workloadDirty;

  const handleOpenChange = (next: boolean) => {
    if (!next && isDirty && !loading) {
      setConfirmClose(true);
      return;
    }
    onOpenChange(next);
  };

  const validateWorkloadDraft = (): string | null => {
    if (!workloadSpec) {
      return null;
    }
    const roleChecks: Array<{label: string; draft: RoleDraft}> = [];
    if (separated) {
      if (workloadSpec.master) {
        roleChecks.push({label: 'Master', draft: workloadDraft.master});
      }
      if (workloadSpec.worker) {
        roleChecks.push({label: 'Worker', draft: workloadDraft.worker});
      }
    } else if (workloadSpec.hybrid) {
      roleChecks.push({label: 'Hybrid', draft: workloadDraft.hybrid});
    }

    for (const item of roleChecks) {
      const replicas = Number.parseInt(item.draft.replicas, 10);
      if (!Number.isFinite(replicas) || replicas < 0 || replicas > 50) {
        return t('cluster.k8s.workloadSpecInvalidReplicas', {role: item.label});
      }
      if (item.draft.memory.trim()) {
        const memMi = memoryToMi(item.draft.memory);
        if (memMi < MIN_K8S_MEMORY_MB) {
          return t('cluster.k8s.memoryFloorWarning', {min: MIN_K8S_MEMORY_MB});
        }
        if (workloadSpec.jvm_editable && item.draft.heap_mb.trim()) {
          const heapMi = Number.parseInt(item.draft.heap_mb.trim(), 10);
          if (Number.isFinite(heapMi) && heapMi > Math.floor((memMi * 4) / 5)) {
            return t('cluster.k8s.heapRedlineError', {
              heap: heapMi,
              memory: memMi,
              limit: Math.floor((memMi * 4) / 5),
            });
          }
        }
      }
    }

    const pairGroups =
      separated && workloadDraft.split_node_scheduling
        ? [
            workloadDraft.master_node_selector_pairs,
            workloadDraft.worker_node_selector_pairs,
          ]
        : [workloadDraft.node_selector_pairs];
    for (const pairs of pairGroups) {
      const parsed = parseNodeSelectorPairs(pairs);
      if (parsed.invalid.length > 0) {
        return t('cluster.k8s.nodeSelectorInvalidFormat', {
          values: parsed.invalid.join(', '),
        });
      }
    }
    return null;
  };

  const handleSubmit = async () => {
    if (!name.trim()) {
      setNameError(t('cluster.nameRequired'));
      setActiveTab('basic');
      return;
    }
    if (!metaDirty && !workloadDirty) {
      onOpenChange(false);
      return;
    }
    if (workloadDirty) {
      const validationErr = validateWorkloadDraft();
      if (validationErr) {
        setActiveTab('workload');
        toast.error(validationErr);
        return;
      }
    }

    setLoading(true);
    try {
      if (metaDirty) {
        const data: UpdateClusterRequest = {
          name: name.trim(),
          ...(environment !== (cluster.environment || '') ? {environment} : {}),
          description: description.trim() || undefined,
          version: version.trim() || undefined,
        };
        const result = await services.cluster.updateClusterSafe(cluster.id, data);
        if (!result.success) {
          toast.error(result.error || t('cluster.updateError'));
          return;
        }
      }

      if (workloadDirty && workloadSpec) {
        const payload: K8sSessionWorkloadSpecUpdate = {};
        if (
          workloadDraft.service_account.trim() !==
          initialWorkloadDraft.service_account.trim()
        ) {
          payload.service_account = workloadDraft.service_account.trim();
        }
        if (separated) {
          if (workloadSpec.master) {
            const masterPatch = buildRoleUpdate(
              workloadDraft.master,
              initialWorkloadDraft.master,
              workloadSpec.jvm_editable,
            );
            if (masterPatch) {
              payload.master = masterPatch;
            }
          }
          if (workloadSpec.worker) {
            const workerPatch = buildRoleUpdate(
              workloadDraft.worker,
              initialWorkloadDraft.worker,
              workloadSpec.jvm_editable,
            );
            if (workerPatch) {
              payload.worker = workerPatch;
            }
          }
        } else if (workloadSpec.hybrid) {
          const hybridPatch = buildRoleUpdate(
            workloadDraft.hybrid,
            initialWorkloadDraft.hybrid,
            workloadSpec.jvm_editable,
          );
          if (hybridPatch) {
            payload.hybrid = hybridPatch;
          }
        }

        if (isSchedulingDirty(workloadDraft, initialWorkloadDraft, separated)) {
          if (separated && workloadDraft.split_node_scheduling) {
            payload.node_selector = {};
            payload.master_node_selector = parseNodeSelectorPairs(
              workloadDraft.master_node_selector_pairs,
            ).map;
            payload.worker_node_selector = parseNodeSelectorPairs(
              workloadDraft.worker_node_selector_pairs,
            ).map;
            payload.tolerations = [];
            payload.master_tolerations = normalizeTolerationSpecs(
              workloadDraft.master_tolerations,
            );
            payload.worker_tolerations = normalizeTolerationSpecs(
              workloadDraft.worker_tolerations,
            );
          } else {
            payload.node_selector = parseNodeSelectorPairs(
              workloadDraft.node_selector_pairs,
            ).map;
            payload.master_node_selector = {};
            payload.worker_node_selector = {};
            payload.tolerations = normalizeTolerationSpecs(
              workloadDraft.tolerations,
            );
            payload.master_tolerations = [];
            payload.worker_tolerations = [];
          }
        }

        const specRes = await services.cluster.updateK8sWorkloadSpecSafe(
          cluster.id,
          payload,
        );
        if (!specRes.success) {
          toast.error(specRes.error || t('cluster.k8s.workloadSpecUpdateError'));
          return;
        }
      }

      toast.success(
        workloadDirty
          ? t('cluster.k8s.workloadSpecUpdateSuccess')
          : t('cluster.updateSuccess'),
      );
      onSuccess();
    } finally {
      setLoading(false);
    }
  };

  const modeKey = `cluster.modes.${cluster.deployment_mode}`;
  const modeLabel = t.has(modeKey) ? t(modeKey) : cluster.deployment_mode;

  const serviceAccountOptions = useMemo(() => {
    const isSTXDeployed = workloadSpec?.management_source === 'stx_deployed';
    const currentSA = workloadDraft.service_account.trim();
    const names = [...serviceAccounts];
    if (currentSA && !names.includes(currentSA)) {
      names.unshift(currentSA);
    }
    if (names.length === 0) {
      return [];
    }
    const base = names.map((sa) => ({value: sa, label: sa}));
    if (isSTXDeployed) {
      return [
        {value: '__auto__', label: t('cluster.k8s.serviceAccountAuto')},
        ...base,
      ];
    }
    return base;
  }, [serviceAccounts, workloadDraft.service_account, workloadSpec?.management_source, t]);

  const basicFields = (
    <div className='space-y-4'>
      <Input
        id='edit-name'
        label={t('cluster.name')}
        value={name}
        onChange={(e) => {
          setName(e.target.value);
          if (nameError) {
            setNameError(undefined);
          }
        }}
        placeholder={t('cluster.namePlaceholder')}
        error={nameError}
        required
      />

      <EnvironmentPicker
        value={environment}
        onChange={setEnvironment}
        disabled={!isAdmin}
        disabledReason={t('workbenchStudio.onlyAdminCanManageEnv')}
      />
      <div className='space-y-1.5'>
        <label
          htmlFor='edit-description'
          className='block text-xs font-medium text-foreground'
        >
          {t('cluster.descriptionLabel')}
        </label>
        <Textarea
          id='edit-description'
          value={description}
          onChange={(e) => setDescription(e.target.value)}
          placeholder={t('cluster.descriptionPlaceholder')}
          rows={2}
        />
      </div>

      <Input
        id='edit-version'
        label={t('cluster.version')}
        value={version}
        onChange={(e) => setVersion(e.target.value)}
        placeholder={t('cluster.versionPlaceholder')}
        className='font-mono tabular-nums'
      />
    </div>
  );

  const renderRoleSizingRow = (
    role: 'master' | 'worker' | 'hybrid',
    draft: RoleDraft,
    labels: {replicas: string; cpu: string; memory: string; heap: string},
    cpuPlaceholder: string,
    defaultHeapFallback: number,
  ) => {
    const jvmEditable = Boolean(workloadSpec?.jvm_editable);
    const updateRole = (patch: Partial<RoleDraft>) =>
      setWorkloadDraft((prev) => ({
        ...prev,
        [role]: {...prev[role], ...patch},
      }));
    return (
      <div className='space-y-1.5'>
        <div
          className={
            jvmEditable
              ? 'grid grid-cols-2 gap-3 sm:grid-cols-4'
              : 'grid grid-cols-1 gap-3 sm:grid-cols-3'
          }
        >
          <Input
            label={labels.replicas}
            type='number'
            min={0}
            max={50}
            value={draft.replicas}
            onChange={(e) => updateRole({replicas: e.target.value})}
            className='font-mono tabular-nums'
            data-testid={`edit-k8s-${role}-replicas`}
          />
          <Input
            label={labels.cpu}
            value={draft.cpu}
            onChange={(e) => updateRole({cpu: e.target.value})}
            placeholder={cpuPlaceholder}
            className='font-mono tabular-nums'
            data-testid={`edit-k8s-${role}-cpu`}
          />
          <K8sMemoryMBField
            label={labels.memory}
            value={draft.memory}
            onChange={(next) => updateRole({memory: next})}
            testId={`edit-k8s-${role}-memory`}
          />
          {jvmEditable ? (
            <Input
              label={labels.heap}
              type='number'
              min={128}
              step={64}
              value={draft.heap_mb}
              onChange={(e) => updateRole({heap_mb: e.target.value})}
              placeholder={t('cluster.k8s.heapAutoPlaceholder', {
                heap: deriveK8sHeapMB(draft.memory) || defaultHeapFallback,
              })}
              className='font-mono tabular-nums'
              data-testid={`edit-k8s-${role}-heap`}
            />
          ) : null}
        </div>
        {jvmEditable ? (
          <K8sRoleMemoryFeedback
            memory={draft.memory}
            heapRaw={draft.heap_mb}
            testId={`edit-k8s-${role}-heap-hint`}
          />
        ) : null}
      </div>
    );
  };

  const workloadContent = (() => {
    if (workloadLoading) {
      return (
        <div className='space-y-4 py-2' data-testid='edit-k8s-workload-skeleton'>
          <div className='h-4 w-2/3 animate-pulse rounded bg-muted' />
          <div className='grid grid-cols-2 gap-3 sm:grid-cols-4'>
            {Array.from({length: 4}).map((_, i) => (
              <div key={`sk-m-${i}`} className='h-14 animate-pulse rounded bg-muted' />
            ))}
          </div>
          <div className='grid grid-cols-2 gap-3 sm:grid-cols-4'>
            {Array.from({length: 4}).map((_, i) => (
              <div key={`sk-w-${i}`} className='h-14 animate-pulse rounded bg-muted' />
            ))}
          </div>
          <div className='h-20 animate-pulse rounded bg-muted' />
        </div>
      );
    }

    if (workloadError || !workloadSpec) {
      return (
        <div
          className='flex flex-col items-start gap-3 py-4 text-xs text-muted-foreground'
          data-testid='edit-k8s-workload-error'
        >
          <p className='text-destructive'>
            {workloadError || t('cluster.k8s.workloadSpecLoadError')}
          </p>
          <Button
            type='button'
            size='sm'
            variant='secondary'
            onClick={() => void loadWorkloadSpec(cluster.id)}
          >
            <RefreshCw className='size-3.5' aria-hidden />
            {t('common.retry')}
          </Button>
        </div>
      );
    }

    return (
      <div className='space-y-4' data-testid='edit-k8s-workload-panel'>
        <div className='flex items-center gap-2 text-xs text-muted-foreground'>
          <Info className='size-3.5 shrink-0' aria-hidden />
          <span>{t('cluster.k8s.workloadSpecRollingHint')}</span>
        </div>

        {separated ? (
          <div className='space-y-4'>
            {workloadSpec.master
              ? renderRoleSizingRow(
                  'master',
                  workloadDraft.master,
                  {
                    replicas: t('cluster.k8s.masterReplicas'),
                    cpu: t('cluster.k8s.masterCpu'),
                    memory: t('cluster.k8s.masterMemory'),
                    heap: t('cluster.k8s.masterJvmHeap'),
                  },
                  '0.5',
                  1536,
                )
              : null}
            {workloadSpec.worker
              ? renderRoleSizingRow(
                  'worker',
                  workloadDraft.worker,
                  {
                    replicas: t('cluster.k8s.workerReplicas'),
                    cpu: t('cluster.k8s.workerCpu'),
                    memory: t('cluster.k8s.workerMemory'),
                    heap: t('cluster.k8s.workerJvmHeap'),
                  },
                  '1',
                  1536,
                )
              : null}
          </div>
        ) : workloadSpec.hybrid ? (
          renderRoleSizingRow(
            'hybrid',
            workloadDraft.hybrid,
            {
              replicas: t('cluster.k8s.hybridReplicas'),
              cpu: t('cluster.k8s.hybridCpu'),
              memory: t('cluster.k8s.hybridMemory'),
              heap: t('cluster.k8s.hybridJvmHeap'),
            },
            '1',
            3072,
          )
        ) : null}

        <K8sNodeSchedulingSection
          hostId={workloadSpec.host_id}
          separated={separated}
          value={{
            split_node_scheduling: workloadDraft.split_node_scheduling,
            node_selector_pairs: workloadDraft.node_selector_pairs,
            master_node_selector_pairs: workloadDraft.master_node_selector_pairs,
            worker_node_selector_pairs: workloadDraft.worker_node_selector_pairs,
            tolerations: workloadDraft.tolerations,
            master_tolerations: workloadDraft.master_tolerations,
            worker_tolerations: workloadDraft.worker_tolerations,
          }}
          onChange={(patch) =>
            setWorkloadDraft((prev) => ({...prev, ...patch}))
          }
        />

        <div className='border-t-[0.5px] border-border/80 pt-3'>
          {serviceAccountOptions.length > 0 ? (
            <Select
              label={t('cluster.k8s.serviceAccount')}
              value={
                workloadSpec.management_source === 'stx_deployed'
                  ? workloadDraft.service_account || '__auto__'
                  : workloadDraft.service_account
              }
              onValueChange={(next) =>
                setWorkloadDraft((prev) => ({
                  ...prev,
                  service_account: next === '__auto__' ? '' : next,
                }))
              }
              options={serviceAccountOptions}
              placeholder={t('cluster.k8s.optionalPlaceholder')}
              data-testid='edit-k8s-service-account'
            />
          ) : (
            <Input
              label={t('cluster.k8s.serviceAccount')}
              value={workloadDraft.service_account}
              onChange={(e) =>
                setWorkloadDraft((prev) => ({
                  ...prev,
                  service_account: e.target.value,
                }))
              }
              placeholder={t('cluster.k8s.optionalPlaceholder')}
              data-testid='edit-k8s-service-account'
            />
          )}
        </div>
      </div>
    );
  })();

  return (
    <>
      <Dialog open={open} onOpenChange={handleOpenChange}>
        <DialogContent
          title={t('cluster.editCluster')}
          description={t('cluster.editClusterDescription')}
          className={
            isK8sSession
              ? 'arc-compact w-[min(94vw,760px)]!'
              : 'arc-compact w-[min(92vw,520px)]!'
          }
        >
          <div className='space-y-4'>
            <div className='flex flex-wrap items-center gap-x-4 gap-y-2 border-b-[0.5px] border-border/80 pb-3 text-xs'>
              <div className='flex items-center gap-1.5'>
                <span className='text-muted-foreground'>
                  {t('cluster.clusterCode')}:
                </span>
                <span className='font-mono font-medium text-foreground'>
                  {cluster.cluster_code || '-'}
                </span>
              </div>
              <div className='flex items-center gap-1.5'>
                <span className='text-muted-foreground'>
                  {t('cluster.deploymentMode')}:
                </span>
                <NeutralChip>{modeLabel}</NeutralChip>
              </div>
              {workloadSpec?.namespace ? (
                <div className='flex items-center gap-1.5'>
                  <span className='text-muted-foreground'>
                    {t('cluster.k8s.namespace')}:
                  </span>
                  <span className='font-mono font-medium text-foreground'>
                    {workloadSpec.namespace}
                  </span>
                </div>
              ) : null}
            </div>

            {isK8sSession ? (
              <Tabs
                value={activeTab}
                onValueChange={(next) =>
                  setActiveTab(next === 'workload' ? 'workload' : 'basic')
                }
              >
                <TabsList className='mb-4'>
                  <TabsTrigger value='basic' data-testid='edit-cluster-tab-basic'>
                    {t('cluster.editTabBasic')}
                  </TabsTrigger>
                  <TabsTrigger
                    value='workload'
                    data-testid='edit-cluster-tab-workload'
                  >
                    {t('cluster.editTabWorkloadSpec')}
                  </TabsTrigger>
                </TabsList>
                <TabsContent value='basic' className='max-h-[65vh] overflow-y-auto pr-1'>
                  {basicFields}
                </TabsContent>
                <TabsContent value='workload' className='max-h-[65vh] overflow-y-auto pr-1'>
                  {workloadContent}
                </TabsContent>
              </Tabs>
            ) : (
              basicFields
            )}

            <div className='flex items-center justify-end gap-2 border-t-[0.5px] border-border/80 pt-4'>
              <Button
                type='button'
                variant='secondary'
                size='sm'
                onClick={() => handleOpenChange(false)}
                disabled={loading}
              >
                {t('common.cancel')}
              </Button>
              <Button
                type='button'
                size='sm'
                onClick={() => void handleSubmit()}
                disabled={loading}
                loading={loading}
                data-testid='edit-cluster-save'
              >
                {t('common.save')}
              </Button>
            </div>
          </div>
        </DialogContent>
      </Dialog>

      <DirtyCloseDialog
        open={confirmClose}
        onDiscard={() => {
          setConfirmClose(false);
          onOpenChange(false);
        }}
        onKeepEditing={() => setConfirmClose(false)}
      />
    </>
  );
}
