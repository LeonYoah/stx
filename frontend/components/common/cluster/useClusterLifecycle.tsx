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

import {ClusterProductionHosts} from '@/components/common/host/HostEnvironment';
import {useCallback, useState, type ReactNode} from 'react';
import {useTranslations} from 'next-intl';
import {Checkbox} from '@/components/arc/checkbox/checkbox';
import {ConfirmDialog} from '@/components/common/layout';
import {toast} from '@/lib/toast';
import {
  isApplicationInfra,
  isK8sAppInstanceInfra,
  isK8sAppTemplateInfra,
  isK8sInfra,
} from '@/lib/infra';
import services from '@/lib/services';
import {
  ClusterStatus,
  OperationType,
  type ClusterInfo,
} from '@/lib/services/cluster/types';

export interface ClusterActionFlags {
  canStart: boolean;
  canStop: boolean;
  canRestart: boolean;
  canDelete: boolean;
}

export type ClusterDeleteK8sKind =
  | 'app_template'
  | 'app_instance'
  | 'stx_deployed'
  | 'adopted'
  | null;

export function getClusterDeleteK8sKind(
  cluster: Pick<ClusterInfo, 'infra_type' | 'config'>,
): ClusterDeleteK8sKind {
  if (!isK8sInfra(cluster.infra_type)) {
    return null;
  }
  if (isK8sAppTemplateInfra(cluster.infra_type)) {
    return 'app_template';
  }
  if (isK8sAppInstanceInfra(cluster.infra_type)) {
    return 'app_instance';
  }
  const cfg = (cluster.config as Record<string, unknown> | undefined)?.[
    'kubernetes'
  ] as Record<string, unknown> | undefined;
  const source = cfg?.['management_source'];
  return source === 'stx_deployed' ? 'stx_deployed' : 'adopted';
}

export function getK8sAdoptedCleanupTargets(
  cluster: Pick<ClusterInfo, 'infra_type' | 'config'>,
): {namespace: string; targets: string[]} {
  if (getClusterDeleteK8sKind(cluster) !== 'adopted') {
    return {namespace: '', targets: []};
  }
  const cfg = (cluster.config as Record<string, unknown> | undefined)?.[
    'kubernetes'
  ] as Record<string, unknown> | undefined;
  if (!cfg) {
    return {namespace: '', targets: []};
  }
  const namespace =
    typeof cfg['namespace'] === 'string' ? cfg['namespace'].trim() : '';
  const seen = new Set<string>();
  const targets: string[] = [];
  const addWorkload = (kindRaw: unknown, nameRaw: unknown) => {
    const name = typeof nameRaw === 'string' ? nameRaw.trim() : '';
    if (!name) {
      return;
    }
    const kind =
      typeof kindRaw === 'string' &&
      kindRaw.trim().toLowerCase() === 'deployment'
        ? 'deployment'
        : 'statefulset';
    const ref = `${kind}/${name}`;
    if (!seen.has(ref)) {
      seen.add(ref);
      targets.push(ref);
    }
  };
  const isHybrid = cfg['deployment_mode'] === 'hybrid';
  if (isHybrid) {
    addWorkload(cfg['master_workload_kind'], cfg['hybrid_workload_name']);
    if (targets.length === 0) {
      addWorkload(cfg['master_workload_kind'], cfg['master_workload_name']);
    }
  } else {
    addWorkload(cfg['master_workload_kind'], cfg['master_workload_name']);
    addWorkload(cfg['worker_workload_kind'], cfg['worker_workload_name']);
  }
  const masterService =
    typeof cfg['master_service_name'] === 'string'
      ? cfg['master_service_name'].trim()
      : '';
  if (masterService) {
    const ref = `service/${masterService}`;
    if (!seen.has(ref)) {
      seen.add(ref);
      targets.push(ref);
    }
  }
  return {namespace, targets};
}

export function resolveClusterDeleteForce(
  cluster: Pick<ClusterInfo, 'infra_type' | 'config'>,
  forceDelete: boolean,
): boolean {
  const k8sKind = getClusterDeleteK8sKind(cluster);
  if (k8sKind === 'app_instance') {
    return true;
  }
  if (k8sKind === 'app_template') {
    return false;
  }
  return forceDelete;
}

export interface ClusterDeleteDialogMeta {
  title: string;
  description: string;
  confirmLabel: string;
  confirmVariant: 'primary' | 'danger';
}

export type ClusterDeleteTranslator = ReturnType<typeof useTranslations>;

export function getClusterDeleteDialogMeta(
  cluster: Pick<ClusterInfo, 'name' | 'infra_type' | 'config'> | null,
  forceDelete: boolean,
  t: ClusterDeleteTranslator,
): ClusterDeleteDialogMeta {
  if (!cluster) {
    return {
      title: '',
      description: '',
      confirmLabel: '',
      confirmVariant: 'primary',
    };
  }
  const k8sKind = getClusterDeleteK8sKind(cluster);
  if (k8sKind === 'app_template') {
    return {
      title: t('cluster.k8s.deleteAppTemplateTitle'),
      description: t('cluster.k8s.deleteAppTemplateDesc', {
        name: cluster.name,
      }),
      confirmLabel: t('cluster.k8s.confirmDeleteAppTemplateAction'),
      confirmVariant: 'danger',
    };
  }
  if (k8sKind === 'app_instance') {
    return {
      title: t('cluster.k8s.deleteEphemeralTitle'),
      description: t('cluster.k8s.deleteEphemeralDesc', {
        name: cluster.name,
      }),
      confirmLabel: t('cluster.k8s.confirmDeleteEphemeralAction'),
      confirmVariant: 'danger',
    };
  }
  if (k8sKind === 'stx_deployed') {
    return forceDelete
      ? {
          title: t('cluster.deleteCluster'),
          description: t('cluster.k8s.deleteDeployedForceDesc', {
            name: cluster.name,
          }),
          confirmLabel: t('cluster.k8s.confirmForceDeleteAction'),
          confirmVariant: 'danger',
        }
      : {
          title: t('cluster.removeClusterTitle'),
          description: t('cluster.k8s.deleteDeployedDesc', {
            name: cluster.name,
          }),
          confirmLabel: t('cluster.list.confirmRemoveAction'),
          confirmVariant: 'primary',
        };
  }
  if (k8sKind === 'adopted') {
    return forceDelete
      ? {
          title: t('cluster.deleteCluster'),
          description: t('cluster.k8s.deleteAdoptedForceDesc', {
            name: cluster.name,
          }),
          confirmLabel: t('cluster.k8s.confirmForceDeleteAction'),
          confirmVariant: 'danger',
        }
      : {
          title: t('cluster.removeClusterTitle'),
          description: t('cluster.k8s.deleteAdoptedDesc', {
            name: cluster.name,
          }),
          confirmLabel: t('cluster.list.confirmRemoveAction'),
          confirmVariant: 'primary',
        };
  }
  return forceDelete
    ? {
        title: t('cluster.deleteCluster'),
        description: t('cluster.deleteClusterForceConfirmDesc', {
          name: cluster.name,
        }),
        confirmLabel: t('cluster.list.confirmForceDeleteAction'),
        confirmVariant: 'danger',
      }
    : {
        title: t('cluster.removeClusterTitle'),
        description: t('cluster.removeClusterConfirmDesc', {
          name: cluster.name,
        }),
        confirmLabel: t('cluster.list.confirmRemoveAction'),
        confirmVariant: 'primary',
      };
}

export interface ClusterDeleteConfirmBodyProps {
  cluster: Pick<ClusterInfo, 'infra_type' | 'config'> | null;
  forceDelete: boolean;
  onForceDeleteChange: (checked: boolean) => void;
}

export function ClusterDeleteConfirmBody({
  cluster,
  forceDelete,
  onForceDeleteChange,
}: ClusterDeleteConfirmBodyProps) {
  const t = useTranslations();
  const k8sKind = cluster ? getClusterDeleteK8sKind(cluster) : null;
  const adoptedCleanup = cluster
    ? getK8sAdoptedCleanupTargets(cluster)
    : {namespace: '', targets: []};

  const checkboxLabel =
    k8sKind === 'stx_deployed'
      ? t('cluster.k8s.forceDeleteDeployedOption')
      : k8sKind === 'adopted'
        ? t('cluster.k8s.forceDeleteAdoptedOption')
        : k8sKind === null
          ? t('cluster.forceDeleteOption')
          : null;

  if (!checkboxLabel) {
    return null;
  }

  return (
    <div className='space-y-2 pt-1'>
      <Checkbox
        checked={forceDelete}
        onCheckedChange={(v) => onForceDeleteChange(v === true)}
        label={checkboxLabel}
      />
      {k8sKind === 'adopted' &&
      forceDelete &&
      adoptedCleanup.targets.length > 0 ? (
        <div
          className='rounded-md bg-muted/50 px-3 py-2 text-xs text-muted-foreground space-y-1'
          data-testid='cluster-delete-adopted-targets'
        >
          <div>
            {t('cluster.k8s.forceDeleteAdoptedTargetsLabel', {
              namespace: adoptedCleanup.namespace || 'default',
            })}
          </div>
          <div className='font-mono text-foreground'>
            {adoptedCleanup.targets.join(', ')}
          </div>
        </div>
      ) : null}
    </div>
  );
}

export function getClusterActionFlags(
  cluster: Pick<ClusterInfo, 'status' | 'infra_type'>,
): ClusterActionFlags {
  if (isApplicationInfra(cluster.infra_type)) {
    return {
      canStart: false,
      canStop: false,
      canRestart: false,
      canDelete: true,
    };
  }
  return {
    canStart:
      cluster.status === ClusterStatus.CREATED ||
      cluster.status === ClusterStatus.STOPPED,
    canStop: cluster.status === ClusterStatus.RUNNING,
    canRestart: cluster.status === ClusterStatus.RUNNING,
    canDelete: true,
  };
}

interface PendingLifecycle {
  cluster: ClusterInfo;
  operation: OperationType;
}

export interface UseClusterLifecycleOptions {
  onComplete?: (cluster: ClusterInfo, action: OperationType | 'delete') => void;
  onRestartConfirmed?: (cluster: ClusterInfo) => void;
}

export interface UseClusterLifecycleResult {
  operatingClusterId: number | null;
  operatingAction: OperationType | 'delete' | null;
  requestLifecycle: (cluster: ClusterInfo, operation: OperationType) => void;
  requestDelete: (cluster: ClusterInfo) => void;
  dialogs: ReactNode;
}

export function useClusterLifecycle(
  options: UseClusterLifecycleOptions = {},
): UseClusterLifecycleResult {
  const {onComplete, onRestartConfirmed} = options;
  const t = useTranslations();

  const [pendingLifecycle, setPendingLifecycle] =
    useState<PendingLifecycle | null>(null);
  const [pendingDelete, setPendingDelete] = useState<ClusterInfo | null>(null);
  const [forceDelete, setForceDelete] = useState(false);
  const [operatingClusterId, setOperatingClusterId] = useState<number | null>(
    null,
  );
  const [operatingAction, setOperatingAction] = useState<
    OperationType | 'delete' | null
  >(null);

  const executeLifecycle = useCallback(
    async (cluster: ClusterInfo, operation: OperationType) => {
      setOperatingClusterId(cluster.id);
      setOperatingAction(operation);
      setPendingLifecycle(null);

      if (operation === OperationType.RESTART) {
        onRestartConfirmed?.(cluster);
        toast.info(t('cluster.restartAccepted'));
      } else {
        toast.info(
          operation === OperationType.START
            ? t('cluster.startAccepted')
            : t('cluster.stopAccepted'),
        );
      }

      try {
        const result =
          operation === OperationType.START
            ? await services.cluster.startClusterSafe(cluster.id)
            : operation === OperationType.STOP
              ? await services.cluster.stopClusterSafe(cluster.id)
              : await services.cluster.restartClusterSafe(cluster.id);

        if (result.success) {
          const isAutoRestart =
            result.data?.message?.includes('auto-restart') ||
            result.data?.message?.includes('auto-start') ||
            result.data?.node_results?.some(
              (nr) =>
                nr.message?.includes('auto-restart') ||
                nr.message?.includes('auto-start'),
            );
          if (operation !== OperationType.RESTART) {
            const successMessage = {
              [OperationType.START]: isAutoRestart
                ? t('cluster.startSuccessAutoRestart')
                : t('cluster.startSuccess'),
              [OperationType.STOP]: t('cluster.stopSuccess'),
              [OperationType.RESTART]: t('cluster.restartSuccess'),
            }[operation];
            toast.success(successMessage);
          } else if (isAutoRestart) {
            toast.info(t('cluster.restartSuccessAutoRestart'));
          }
          onComplete?.(cluster, operation);
        } else {
          const fallbackError = {
            [OperationType.START]: t('cluster.startError'),
            [OperationType.STOP]: t('cluster.stopError'),
            [OperationType.RESTART]: t('cluster.restartError'),
          }[operation];
          toast.error(result.error || fallbackError);
          onComplete?.(cluster, operation);
        }
      } finally {
        setOperatingClusterId(null);
        setOperatingAction(null);
      }
    },
    [onComplete, onRestartConfirmed, t],
  );

  const executeDelete = useCallback(
    async (cluster: ClusterInfo, force: boolean) => {
      setOperatingClusterId(cluster.id);
      setOperatingAction('delete');
      setPendingDelete(null);
      setForceDelete(false);

      try {
        const result = await services.cluster.deleteClusterSafe(cluster.id, {
          forceDelete: force,
        });
        if (result.success) {
          toast.success(t('cluster.deleteSuccess'));
          onComplete?.(cluster, 'delete');
        } else {
          toast.error(result.error || t('cluster.deleteError'));
        }
      } finally {
        setOperatingClusterId(null);
        setOperatingAction(null);
      }
    },
    [onComplete, t],
  );

  const requestLifecycle = useCallback(
    (cluster: ClusterInfo, operation: OperationType) => {
      setPendingLifecycle({cluster, operation});
    },
    [],
  );

  const requestDelete = useCallback((cluster: ClusterInfo) => {
    setForceDelete(false);
    setPendingDelete(cluster);
  }, []);

  const lifecycleTitle = pendingLifecycle
    ? {
        [OperationType.START]: t('cluster.startConfirmTitle'),
        [OperationType.STOP]: t('cluster.stopConfirmTitle'),
        [OperationType.RESTART]: t('cluster.restartConfirmTitle'),
      }[pendingLifecycle.operation]
    : '';

  const lifecycleMessage = pendingLifecycle
    ? {
        [OperationType.START]: t('cluster.startConfirmMessage', {
          name: pendingLifecycle.cluster.name,
        }),
        [OperationType.STOP]: t('cluster.stopConfirmMessage', {
          name: pendingLifecycle.cluster.name,
        }),
        [OperationType.RESTART]: t('cluster.restartConfirmMessage', {
          name: pendingLifecycle.cluster.name,
        }),
      }[pendingLifecycle.operation]
    : '';

  const lifecycleActionLabel = pendingLifecycle
    ? {
        [OperationType.START]: t('cluster.list.confirmStartAction'),
        [OperationType.STOP]: t('cluster.list.confirmStopAction'),
        [OperationType.RESTART]: t('cluster.list.confirmRestartAction'),
      }[pendingLifecycle.operation]
    : '';

  const isDestructiveLifecycle =
    pendingLifecycle?.operation === OperationType.STOP ||
    pendingLifecycle?.operation === OperationType.RESTART;
  const deleteDialogMeta = getClusterDeleteDialogMeta(
    pendingDelete,
    forceDelete,
    t,
  );

  const dialogs = (
    <>
      <ConfirmDialog
        open={pendingLifecycle !== null}
        onOpenChange={(open) => {
          if (!open) {
            setPendingLifecycle(null);
          }
        }}
        title={lifecycleTitle}
        description={
          <>
            {lifecycleMessage}
            {isDestructiveLifecycle ? (
              <ClusterProductionHosts
                hosts={pendingLifecycle?.cluster.production_hosts}
              />
            ) : null}
          </>
        }
        cancelLabel={t('common.cancel')}
        confirmLabel={lifecycleActionLabel}
        confirmVariant={isDestructiveLifecycle ? 'danger' : 'primary'}
        onConfirm={() => {
          if (pendingLifecycle) {
            void executeLifecycle(
              pendingLifecycle.cluster,
              pendingLifecycle.operation,
            );
          }
        }}
      />

      <ConfirmDialog
        open={pendingDelete !== null}
        onOpenChange={(open) => {
          if (!open) {
            setPendingDelete(null);
            setForceDelete(false);
          }
        }}
        title={deleteDialogMeta.title}
        description={deleteDialogMeta.description}
        cancelLabel={t('common.cancel')}
        confirmLabel={deleteDialogMeta.confirmLabel}
        confirmVariant={deleteDialogMeta.confirmVariant}
        onConfirm={() => {
          if (pendingDelete) {
            const force = resolveClusterDeleteForce(
              pendingDelete,
              forceDelete,
            );
            void executeDelete(pendingDelete, force);
          }
        }}
      >
        <ClusterProductionHosts hosts={pendingDelete?.production_hosts} />
        <ClusterDeleteConfirmBody
          cluster={pendingDelete}
          forceDelete={forceDelete}
          onForceDeleteChange={setForceDelete}
        />
      </ConfirmDialog>
    </>
  );

  return {
    operatingClusterId,
    operatingAction,
    requestLifecycle,
    requestDelete,
    dialogs,
  };
}
