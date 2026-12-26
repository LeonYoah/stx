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

import {useEffect, useId, useMemo, useState} from 'react';
import {useTranslations} from 'next-intl';
import {toast} from '@/lib/toast';
import {
  CheckCircle2,
  Loader2,
  Pencil,
  Plus,
  RotateCw,
  Search,
  Trash2,
  TriangleAlert,
  X,
} from 'lucide-react';

import {Button} from '@/components/arc/button/button';
import {Checkbox} from '@/components/arc/checkbox/checkbox';
import {ConfirmMorph} from '@/components/arc/confirm-morph/confirm-morph';
import {Dialog, DialogContent} from '@/components/arc/dialog/dialog';
import {Input} from '@/components/arc/input/input';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {Select} from '@/components/arc/select/select';
import {Skeleton} from '@/components/arc/skeleton/skeleton';
import {ScrollArea} from '@/components/ui/scroll-area';
import {DisabledReasonTooltip} from '@/components/common/DisabledReasonTooltip';
import {HelpPopover} from '@/components/common/layout/HelpPopover';
import {TruncatedText} from '@/components/common/layout/TruncatedText';
import {
  EnvironmentBadge,
  EnvironmentPicker,
  environmentLabelKey,
  normalizeEnvironment,
} from '@/components/common/cluster/ClusterEnvironment';
import {useAuth} from '@/hooks/use-auth';
import {useDelayedBusy} from '@/hooks/use-delayed-busy';
import {SyncService} from '@/lib/services/sync/sync.service';
import type {
  DolphinProject,
  DolphinTaskStatus,
  DolphinTenant,
  DolphinWorkflowDetail,
  DolphinWorkflowSummary,
  SchedulerConnection,
} from '@/lib/services/sync/types';
import {dolphinPushBlockedReason} from '@/components/common/sync/sync-studio-utils';
import {DolphinScheduleNotice} from '@/components/common/sync/DolphinScheduleNotice';
import {isProduction} from '@/components/common/sync/environment';

type ConnectionEnvFilter = 'all' | 'dev' | 'test' | 'prod';
type PendingAction = 'dry_run' | 'push' | null;

interface ConnectionFieldErrors {
  name?: string;
  url?: string;
  token?: string;
}

interface DryRunFeedback {
  message: string;
  warning?: string;
}

function errorMessageOf(error: unknown, fallback: string): string {
  if (error instanceof Error && error.message.trim()) {
    return error.message.trim();
  }
  return fallback;
}

function pickDefaultTenantCode(items: DolphinTenant[]): string {
  const defaultTenant = items.find(
    (item) => item.tenant_code.toLowerCase() === 'default',
  );
  if (defaultTenant) {
    return defaultTenant.tenant_code;
  }
  return items[0]?.tenant_code ?? '';
}

export function DolphinPushDialog({
  open,
  onOpenChange,
  taskId,
  taskName,
  taskClusterEnv,
  status,
  onPushed,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  taskId: number;
  taskName?: string;
  taskClusterEnv?: string;
  status?: DolphinTaskStatus | null;
  onPushed?: () => void;
}) {
  const t = useTranslations('workbenchStudio');
  const {user} = useAuth();
  const isAdmin = Boolean(user?.is_admin);
  const binding = status?.binding ?? null;
  const bound = Boolean(binding);
  const pushBlocked = dolphinPushBlockedReason(status);
  const hasBuiltinCron = Boolean(status?.builtin_schedule?.cron_expr?.trim());

  const [mode, setMode] = useState<'new' | 'reuse'>('new');
  const [connections, setConnections] = useState<SchedulerConnection[]>([]);
  const [connectionsLoaded, setConnectionsLoaded] = useState(false);
  const [connectionsError, setConnectionsError] = useState('');
  const [connectionsAttempt, setConnectionsAttempt] = useState(0);
  const [envFilter, setEnvFilter] = useState<ConnectionEnvFilter>('all');
  const [connectionId, setConnectionId] = useState<string>('');

  const [projects, setProjects] = useState<DolphinProject[]>([]);
  const [projectsLoading, setProjectsLoading] = useState(false);
  const [projectsError, setProjectsError] = useState('');
  const [projectsAttempt, setProjectsAttempt] = useState(0);
  const [projectCode, setProjectCode] = useState<string>('');

  const [tenants, setTenants] = useState<DolphinTenant[]>([]);
  const [tenantsLoaded, setTenantsLoaded] = useState(false);
  const [tenantsLoading, setTenantsLoading] = useState(false);
  const [tenantsError, setTenantsError] = useState('');
  const [tenantsAttempt, setTenantsAttempt] = useState(0);
  const [tenantCode, setTenantCode] = useState<string>('');

  const [workflows, setWorkflows] = useState<DolphinWorkflowSummary[]>([]);
  const [workflowsLoading, setWorkflowsLoading] = useState(false);
  const [workflowsError, setWorkflowsError] = useState('');
  const [workflowsAttempt, setWorkflowsAttempt] = useState(0);
  const [workflowCode, setWorkflowCode] = useState<string>('');

  const [workflowName, setWorkflowName] = useState('');
  const [runtimeEnv, setRuntimeEnv] = useState('');
  const [workflow, setWorkflow] = useState<DolphinWorkflowDetail | null>(null);
  const [workflowLoading, setWorkflowLoading] = useState(false);
  const [workflowError, setWorkflowError] = useState('');
  const [workflowAttempt, setWorkflowAttempt] = useState(0);
  const [upstreams, setUpstreams] = useState<number[]>([]);
  const [downstreams, setDownstreams] = useState<number[]>([]);
  const [useBuiltinSchedule, setUseBuiltinSchedule] = useState(false);

  const [showCreateForm, setShowCreateForm] = useState(false);
  const [creating, setCreating] = useState(false);
  const [connName, setConnName] = useState('');
  const [connURL, setConnURL] = useState('');
  const [connToken, setConnToken] = useState('');
  const [connVersion, setConnVersion] = useState('');
  const [connEnv, setConnEnv] = useState('dev');
  const [createErrors, setCreateErrors] = useState<ConnectionFieldErrors>({});
  const [createSubmitError, setCreateSubmitError] = useState('');
  const [editingConnId, setEditingConnId] = useState<number | null>(null);
  const [editName, setEditName] = useState('');
  const [editURL, setEditURL] = useState('');
  const [editToken, setEditToken] = useState('');
  const [editVersion, setEditVersion] = useState('');
  const [editEnv, setEditEnv] = useState('');
  const [editErrors, setEditErrors] = useState<ConnectionFieldErrors>({});
  const [editSubmitError, setEditSubmitError] = useState('');
  const [savingEdit, setSavingEdit] = useState(false);
  const [deletingConn, setDeletingConn] = useState(false);

  const [pendingAction, setPendingAction] = useState<PendingAction>(null);
  const [cycle, setCycle] = useState(false);
  const [dryRunResult, setDryRunResult] = useState<DryRunFeedback | null>(null);
  const [pushError, setPushError] = useState('');

  const busy = pendingAction !== null;
  const showDryRunSpinner = useDelayedBusy(pendingAction === 'dry_run');
  const showPushSpinner = useDelayedBusy(pendingAction === 'push');

  const clearConnectionDependents = () => {
    setProjects([]);
    setProjectCode('');
    setProjectsError('');
    setTenants([]);
    setTenantsLoaded(false);
    setTenantCode('');
    setTenantsError('');
    setWorkflows([]);
    setWorkflowCode('');
    setWorkflowsError('');
    setWorkflow(null);
    setWorkflowError('');
    setUpstreams([]);
    setDownstreams([]);
    setCycle(false);
    setDryRunResult(null);
    setPushError('');
  };

  const clearProjectDependents = () => {
    setWorkflows([]);
    setWorkflowCode('');
    setWorkflowsError('');
    setWorkflow(null);
    setWorkflowError('');
    setUpstreams([]);
    setDownstreams([]);
    setCycle(false);
    setDryRunResult(null);
    setPushError('');
  };

  const filteredConnections = useMemo(() => {
    if (envFilter === 'all') {
      return connections;
    }
    return connections.filter(
      (item) => normalizeEnvironment(item.environment) === envFilter,
    );
  }, [connections, envFilter]);

  const selectedConnection = useMemo(() => {
    if (bound && binding) {
      return (
        connections.find((item) => item.id === binding.connection_id) ??
        status?.connection
      );
    }
    return connections.find((item) => String(item.id) === connectionId);
  }, [bound, binding, connections, connectionId, status?.connection]);

  const normalizedTaskEnv = normalizeEnvironment(taskClusterEnv);
  const normalizedConnEnv = normalizeEnvironment(
    selectedConnection?.environment,
  );
  const envMismatch = Boolean(
    normalizedTaskEnv &&
      normalizedConnEnv &&
      normalizedTaskEnv !== normalizedConnEnv,
  );

  const canManageSelected = Boolean(
    selectedConnection && (isAdmin || !isProduction(selectedConnection)),
  );

  useEffect(() => {
    if (!open) {
      setConnectionsLoaded(false);
      setConnectionsError('');
      setShowCreateForm(false);
      setEditingConnId(null);
      setCreateErrors({});
      setCreateSubmitError('');
      setEditErrors({});
      setEditSubmitError('');
      setDryRunResult(null);
      setPushError('');
      return;
    }
    setMode('new');
    setCycle(false);
    setEnvFilter('all');
    setWorkflowName(taskName?.trim() || '');
    setUseBuiltinSchedule(false);
    setWorkflowCode('');
    setWorkflow(null);
    setWorkflowError('');
    setUpstreams([]);
    setDownstreams([]);
    setProjects([]);
    setProjectCode(
      binding?.project_code ? String(binding.project_code) : '',
    );
    setProjectsError('');
    setTenants([]);
    setTenantsLoaded(false);
    setTenantCode('');
    setTenantsError('');
    setWorkflows([]);
    setWorkflowsError('');
    setShowCreateForm(false);
    setEditingConnId(null);
    setCreateErrors({});
    setCreateSubmitError('');
    setEditErrors({});
    setEditSubmitError('');
    setDryRunResult(null);
    setPushError('');
    setRuntimeEnv(status?.script?.environment ?? '');
  }, [
    open,
    taskId,
    taskName,
    binding?.project_code,
    status?.script?.environment,
  ]);

  useEffect(() => {
    if (!open) {
      return;
    }
    let cancelled = false;
    setConnectionsLoaded(false);
    setConnectionsError('');
    void SyncService.listSchedulerConnections()
      .then((result) => {
        if (cancelled) {
          return;
        }
        const items = result.items ?? [];
        setConnections(items);
        const initial =
          binding?.connection_id || status?.connection?.id || items[0]?.id;
        setConnectionId(initial ? String(initial) : '');
        setConnectionsLoaded(true);
      })
      .catch((error) => {
        if (cancelled) {
          return;
        }
        setConnections([]);
        setConnectionId(binding?.connection_id ? String(binding.connection_id) : '');
        setConnectionsError(errorMessageOf(error, t('dolphinLoadFailed')));
        setConnectionsLoaded(true);
      });
    return () => {
      cancelled = true;
    };
  }, [
    open,
    connectionsAttempt,
    binding?.connection_id,
    status?.connection?.id,
    t,
  ]);

  useEffect(() => {
    if (!open || bound) {
      return;
    }
    if (!connectionId) {
      setProjects([]);
      setProjectCode('');
      setProjectsLoading(false);
      setProjectsError('');
      return;
    }
    let cancelled = false;
    setProjectsLoading(true);
    setProjectsError('');
    void SyncService.listDolphinProjects(Number(connectionId))
      .then((items) => {
        if (cancelled) {
          return;
        }
        const nextItems = items ?? [];
        setProjects(nextItems);
        setProjectCode(nextItems[0] ? String(nextItems[0].code) : '');
        setProjectsLoading(false);
      })
      .catch((error) => {
        if (cancelled) {
          return;
        }
        setProjects([]);
        setProjectCode('');
        setProjectsError(errorMessageOf(error, t('dolphinLoadFailed')));
        setProjectsLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [open, bound, connectionId, projectsAttempt, t]);

  useEffect(() => {
    if (!open || bound || mode !== 'new') {
      return;
    }
    if (!connectionId) {
      setTenants([]);
      setTenantsLoaded(false);
      setTenantCode('');
      setTenantsLoading(false);
      setTenantsError('');
      return;
    }
    let cancelled = false;
    setTenantsLoading(true);
    setTenantsError('');
    void SyncService.listDolphinTenants(Number(connectionId))
      .then((items) => {
        if (cancelled) {
          return;
        }
        const nextItems = items ?? [];
        setTenants(nextItems);
        setTenantCode(pickDefaultTenantCode(nextItems));
        setTenantsLoaded(true);
        setTenantsLoading(false);
      })
      .catch((error) => {
        if (cancelled) {
          return;
        }
        setTenants([]);
        setTenantCode('');
        setTenantsLoaded(true);
        setTenantsError(errorMessageOf(error, t('dolphinLoadFailed')));
        setTenantsLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [open, bound, mode, connectionId, tenantsAttempt, t]);

  useEffect(() => {
    if (!open || bound || !connectionId || !projectCode || mode !== 'reuse') {
      setWorkflows([]);
      setWorkflowsLoading(false);
      setWorkflowsError('');
      return;
    }
    let cancelled = false;
    setWorkflowsLoading(true);
    setWorkflowsError('');
    void SyncService.listDolphinWorkflows(
      Number(connectionId),
      Number(projectCode),
    )
      .then((items) => {
        if (cancelled) {
          return;
        }
        setWorkflows(items ?? []);
        setWorkflowsLoading(false);
      })
      .catch((error) => {
        if (cancelled) {
          return;
        }
        setWorkflows([]);
        setWorkflowsError(errorMessageOf(error, t('dolphinLoadFailed')));
        setWorkflowsLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [open, bound, connectionId, projectCode, mode, workflowsAttempt, t]);

  useEffect(() => {
    if (!open) {
      return;
    }
    if (
      bound &&
      binding?.connection_id &&
      binding.project_code &&
      binding.workflow_code
    ) {
      let cancelled = false;
      setWorkflowLoading(true);
      setWorkflowError('');
      void SyncService.getDolphinWorkflow(
        binding.connection_id,
        binding.project_code,
        binding.workflow_code,
      )
        .then((item) => {
          if (cancelled) {
            return;
          }
          setWorkflow(item);
          setWorkflowLoading(false);
        })
        .catch((error) => {
          if (cancelled) {
            return;
          }
          setWorkflow(null);
          setWorkflowError(errorMessageOf(error, t('dolphinLoadFailed')));
          setWorkflowLoading(false);
        });
      return () => {
        cancelled = true;
      };
    }
    if (!connectionId || !projectCode || !workflowCode || mode !== 'reuse') {
      setWorkflow(null);
      setWorkflowLoading(false);
      setWorkflowError('');
      return;
    }
    let cancelled = false;
    setWorkflowLoading(true);
    setWorkflowError('');
    void SyncService.getDolphinWorkflow(
      Number(connectionId),
      Number(projectCode),
      Number(workflowCode),
    )
      .then((item) => {
        if (cancelled) {
          return;
        }
        setWorkflow(item);
        setWorkflowLoading(false);
      })
      .catch((error) => {
        if (cancelled) {
          return;
        }
        setWorkflow(null);
        setWorkflowError(errorMessageOf(error, t('dolphinLoadFailed')));
        setWorkflowLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [
    bound,
    binding?.connection_id,
    binding?.project_code,
    binding?.workflow_code,
    connectionId,
    mode,
    open,
    projectCode,
    workflowCode,
    workflowAttempt,
    t,
  ]);

  const tasks = workflow?.tasks ?? [];
  const boundRemoteScript = tasks.find(
    (item) => item.code === binding?.task_code,
  )?.raw_script;

  const cyclePreview = useMemo(() => {
    if (mode !== 'reuse' || bound || !workflow) {
      return false;
    }
    const relations = workflow.relations ?? [];
    const edges = new Map<number, number[]>();
    const add = (from: number, to: number) => {
      if (!to || !from) {
        return;
      }
      const next = edges.get(from) ?? [];
      next.push(to);
      edges.set(from, next);
    };
    for (const rel of relations) {
      add(rel.pre_task_code, rel.post_task_code);
    }
    for (const up of upstreams) {
      add(up, -1);
    }
    for (const down of downstreams) {
      add(-1, down);
    }
    const color = new Map<number, number>();
    const visit = (node: number): boolean => {
      color.set(node, 1);
      for (const next of edges.get(node) ?? []) {
        const state = color.get(next) ?? 0;
        if (state === 1 || (state === 0 && visit(next))) {
          return true;
        }
      }
      color.set(node, 2);
      return false;
    };
    for (const node of edges.keys()) {
      if ((color.get(node) ?? 0) === 0 && visit(node)) {
        return true;
      }
    }
    return false;
  }, [bound, downstreams, mode, upstreams, workflow]);

  useEffect(() => {
    setCycle(cyclePreview);
  }, [cyclePreview]);

  const effectiveConnectionId = bound
    ? binding?.connection_id ?? 0
    : Number(connectionId || 0);
  const effectiveProjectCode = bound
    ? binding?.project_code ?? 0
    : Number(projectCode || 0);

  const submit = async (dryRun: boolean) => {
    if (!effectiveConnectionId) {
      setPushError(t('dolphinConnectionRequired'));
      return;
    }
    setPendingAction(dryRun ? 'dry_run' : 'push');
    setDryRunResult(null);
    setPushError('');
    try {
      const trimmedRuntimeEnv = runtimeEnv.trim();
      const result = await SyncService.pushDolphin(taskId, {
        mode: bound ? 'update' : mode,
        connection_id: effectiveConnectionId,
        project_code: effectiveProjectCode,
        ...(mode === 'new' && !bound && tenantCode
          ? {tenant_code: tenantCode}
          : {}),
        workflow_name: workflowName,
        workflow_code: Number(workflowCode || 0),
        upstreams,
        downstreams,
        use_builtin_schedule: hasBuiltinCron ? useBuiltinSchedule : false,
        ...(trimmedRuntimeEnv ? {environment: trimmedRuntimeEnv} : {}),
        dry_run: dryRun,
        expected_version: workflow?.version || undefined,
      });
      if (result.cycle) {
        setCycle(true);
        return;
      }
      const backendMismatchWarning =
        result.warning ||
        (result.environment_mismatch
          ? t('environmentMismatchWarning', {
              taskEnv: t(environmentLabelKey(result.task_environment)),
              connectionEnv: t(
                environmentLabelKey(result.connection_environment),
              ),
            })
          : '');
      if (dryRun) {
        setDryRunResult({
          message: result.message || t('dolphinDryRunOk'),
          warning: backendMismatchWarning || undefined,
        });
        return;
      }
      toast.success(t('dolphinPushOk'));
      if (backendMismatchWarning && typeof toast.warning === 'function') {
        toast.warning(backendMismatchWarning);
      }
      onPushed?.();
      onOpenChange(false);
    } catch (error) {
      const errorCode =
        error && typeof error === 'object' && 'errorCode' in error
          ? String((error as {errorCode?: unknown}).errorCode ?? '')
          : '';
      const message =
        error instanceof Error && error.message.trim()
          ? error.message.trim()
          : errorCode === 'PRODUCTION_PUBLISH_REQUIRED'
            ? t('publishBeforeRun')
            : t('dolphinPushFailed');

      if (/cycle/i.test(message)) {
        setCycle(true);
        return;
      }
      setPushError(message);
    } finally {
      setPendingAction(null);
    }
  };

  const createConnection = async () => {
    const nextErrors: ConnectionFieldErrors = {};
    if (!connName.trim()) {
      nextErrors.name = t('dolphinConnectionNameRequired');
    }
    if (!connURL.trim()) {
      nextErrors.url = t('dolphinBaseURLRequired');
    }
    if (!connToken.trim()) {
      nextErrors.token = t('dolphinTokenMissing');
    }
    setCreateErrors(nextErrors);
    setCreateSubmitError('');
    if (nextErrors.name || nextErrors.url || nextErrors.token) {
      return;
    }
    setCreating(true);
    try {
      const created = await SyncService.createSchedulerConnection({
        name: connName.trim(),
        base_url: connURL.trim(),
        token: connToken.trim(),
        dolphin_version: connVersion.trim() || undefined,
        environment: connEnv || 'dev',
      });
      setConnections((items) => [...items, created]);
      clearConnectionDependents();
      setEnvFilter('all');
      setConnectionId(String(created.id));
      setConnName('');
      setConnURL('');
      setConnToken('');
      setConnVersion('');
      setConnEnv('dev');
      setCreateErrors({});
      setCreateSubmitError('');
      setShowCreateForm(false);
      toast.success(t('dolphinConnectionSaved'));
    } catch (error) {
      setCreateSubmitError(errorMessageOf(error, t('dolphinPushFailed')));
    } finally {
      setCreating(false);
    }
  };

  const startEditConnection = (conn: SchedulerConnection) => {
    setShowCreateForm(false);
    setEditingConnId(conn.id);
    setEditName(conn.name);
    setEditURL(conn.base_url);
    setEditToken('');
    setEditVersion(conn.dolphin_version ?? '');
    setEditEnv(normalizeEnvironment(conn.environment) || 'dev');
    setEditErrors({});
    setEditSubmitError('');
  };

  const saveEditConnection = async () => {
    if (editingConnId === null) {
      return;
    }
    const nextErrors: ConnectionFieldErrors = {};
    if (!editName.trim()) {
      nextErrors.name = t('dolphinConnectionNameRequired');
    }
    if (!editURL.trim()) {
      nextErrors.url = t('dolphinBaseURLRequired');
    }
    setEditErrors(nextErrors);
    setEditSubmitError('');
    if (nextErrors.name || nextErrors.url) {
      return;
    }
    setSavingEdit(true);
    try {
      const updated = await SyncService.updateSchedulerConnection(
        editingConnId,
        {
          name: editName.trim(),
          base_url: editURL.trim(),
          ...(editToken.trim() ? {token: editToken.trim()} : {}),
          dolphin_version: editVersion.trim() || undefined,
          ...(isAdmin ? {environment: editEnv || 'dev'} : {}),
        },
      );
      setConnections((items) =>
        items.map((item) => (item.id === updated.id ? updated : item)),
      );
      setEditingConnId(null);
      setEditToken('');
      setEditErrors({});
      setEditSubmitError('');
      toast.success(t('dolphinConnectionSaved'));
    } catch (error) {
      setEditSubmitError(errorMessageOf(error, t('dolphinPushFailed')));
    } finally {
      setSavingEdit(false);
    }
  };

  const deleteSelectedConnection = async (target: SchedulerConnection) => {
    setDeletingConn(true);
    try {
      await SyncService.deleteSchedulerConnection(target.id);
      const remaining = connections.filter((item) => item.id !== target.id);
      setConnections(remaining);
      if (String(target.id) === connectionId) {
        clearConnectionDependents();
        setConnectionId(remaining[0] ? String(remaining[0].id) : '');
      }
      if (editingConnId === target.id) {
        setEditingConnId(null);
      }
      toast.success(t('connectionDeleted'));
    } catch (error) {
      toast.error(errorMessageOf(error, t('connectionDeleteFailed')));
      throw error;
    } finally {
      setDeletingConn(false);
    }
  };

  const blockedReason = cycle
    ? t('dolphinCycleBlocked')
    : pushBlocked === 'unpublished'
      ? t('dolphinNeedPublish')
      : pushBlocked === 'no_new_version'
        ? t('dolphinNeedNewVersion', {pushed: status?.pushed_version || 0})
        : null;

  const isDialogLocked = busy || creating || savingEdit || deletingConn;

  const blockingMessages: string[] = [];
  if (pushError) {
    blockingMessages.push(pushError);
  }
  if (cycle) {
    blockingMessages.push(t('dolphinCycleBlocked'));
  }
  if (pushBlocked === 'unpublished') {
    blockingMessages.push(t('dolphinNeedPublish'));
  } else if (pushBlocked === 'no_new_version') {
    blockingMessages.push(
      t('dolphinNeedNewVersion', {pushed: status?.pushed_version || 0}),
    );
  }

  const showNoTenantWarning =
    !bound &&
    mode === 'new' &&
    Boolean(connectionId) &&
    tenantsLoaded &&
    !tenantsLoading &&
    !tenantsError &&
    tenants.length === 0;

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!isDialogLocked) {
          onOpenChange(next);
        }
      }}
    >
      <DialogContent
        aria-describedby={undefined}
        title={bound ? t('dolphinUpdateNode') : t('dolphinPushTitle')}
        className='arc-compact'
        style={{width: 'min(94vw, 896px)', maxHeight: '88vh'}}
        bodyClassName='flex min-h-0 flex-1 flex-col overflow-hidden'
      >
        <div
          className='flex min-h-0 flex-1 flex-col overflow-hidden'
          style={{margin: 'calc(var(--space-5) * -1)'}}
        >
          <ScrollArea constrainContent className='min-h-0 flex-1 px-5 py-4'>
            <div className='space-y-4'>
              {!connectionsLoaded ? (
                <div
                  className='space-y-4 py-1'
                  data-testid='dolphin-connections-skeleton'
                >
                  <div className='grid gap-3 sm:grid-cols-2'>
                    <Skeleton
                      label={t('dolphinLoadingConnections')}
                      lines={2}
                    />
                    <Skeleton
                      label={t('dolphinLoadingConnections')}
                      lines={2}
                    />
                  </div>
                  <Skeleton label={t('dolphinLoadingConnections')} lines={3} />
                  <Skeleton label={t('dolphinLoadingConnections')} lines={2} />
                </div>
              ) : bound && binding ? (
                <div
                  className='space-y-3 rounded-[var(--radius-panel)] bg-muted/30 p-3.5 text-xs'
                  data-testid='dolphin-bound-summary'
                >
                  <div className='flex flex-wrap items-center justify-between gap-2'>
                    <div
                      className='flex items-center gap-2 font-medium text-foreground'
                      data-testid='dolphin-bound-status'
                    >
                      <span>{t('dolphinBound')}</span>
                      <HelpPopover
                        label={t('dolphinBound')}
                        content={t('dolphinBoundHint')}
                        data-testid='dolphin-bound-hint'
                      />
                    </div>
                    {selectedConnection?.environment ? (
                      <EnvironmentBadge
                        environment={selectedConnection.environment}
                      />
                    ) : null}
                  </div>
                  <dl className='grid gap-x-4 gap-y-2 sm:grid-cols-2 tabular-nums'>
                    <div className='min-w-0'>
                      <dt className='text-[11px] text-muted-foreground'>
                        {t('dolphinConnection')}
                      </dt>
                      <dd className='min-w-0 font-medium text-foreground'>
                        <TruncatedText
                          text={
                            selectedConnection?.name ||
                            (binding.connection_id
                              ? `#${binding.connection_id}`
                              : '')
                          }
                          fallback='—'
                        />
                      </dd>
                    </div>
                    <div className='min-w-0'>
                      <dt className='text-[11px] text-muted-foreground'>
                        {t('dolphinBoundProject')}
                      </dt>
                      <dd className='truncate font-mono text-foreground'>
                        {binding.project_code ?? '—'}
                      </dd>
                    </div>
                    <div className='min-w-0'>
                      <dt className='text-[11px] text-muted-foreground'>
                        {t('dolphinBoundWorkflow')}
                      </dt>
                      <dd className='flex min-w-0 items-baseline gap-1.5'>
                        {binding.workflow_name ? (
                          <TruncatedText
                            text={binding.workflow_name}
                            className='min-w-0 font-medium text-foreground'
                          />
                        ) : null}
                        <span className='shrink-0 font-mono text-[11px] text-muted-foreground'>
                          {binding.workflow_code
                            ? `#${binding.workflow_code}`
                            : binding.workflow_name
                              ? ''
                              : '—'}
                        </span>
                      </dd>
                    </div>
                    <div className='min-w-0'>
                      <dt className='text-[11px] text-muted-foreground'>
                        {t('dolphinBoundTaskCode')}
                      </dt>
                      <dd className='truncate font-mono text-foreground'>
                        {binding.task_code ? `#${binding.task_code}` : '—'}
                      </dd>
                    </div>
                  </dl>
                  {workflowLoading ? (
                    <div className='flex items-center gap-1.5 text-[11px] text-muted-foreground'>
                      <Loader2 className='size-3 animate-spin' />
                      <span>{t('loading')}</span>
                    </div>
                  ) : workflowError ? (
                    <InlineLoadError
                      message={workflowError}
                      retryLabel={t('dolphinRetry')}
                      onRetry={() => setWorkflowAttempt((n) => n + 1)}
                    />
                  ) : boundRemoteScript ? (
                    <div className='min-w-0'>
                      <div className='mb-1 text-[11px] text-muted-foreground'>
                        {t('dolphinRemoteScript')}
                      </div>
                      <pre className='max-h-36 overflow-auto whitespace-pre rounded-lg bg-background/80 px-3 py-2 font-mono text-[11px] leading-relaxed'>
                        {boundRemoteScript}
                      </pre>
                    </div>
                  ) : null}
                  {status?.script?.script ? (
                    <div className='min-w-0'>
                      <div className='mb-1 text-[11px] text-muted-foreground'>
                        {t('dolphinGeneratedScript')}
                      </div>
                      <pre className='max-h-40 overflow-auto whitespace-pre rounded-lg bg-background/80 px-3 py-2 font-mono text-[11px] leading-relaxed'>
                        {status.script.script}
                      </pre>
                    </div>
                  ) : null}
                </div>
              ) : connectionsError ? (
                <div data-testid='dolphin-connections-error'>
                  <InlineLoadError
                    message={connectionsError}
                    retryLabel={t('dolphinRetry')}
                    onRetry={() => setConnectionsAttempt((n) => n + 1)}
                  />
                </div>
              ) : connections.length === 0 ? (
                <div
                  className='space-y-3 rounded-[var(--radius-panel)] bg-muted/25 p-3.5'
                  data-testid='dolphin-new-connection-form'
                >
                  <p className='text-xs leading-relaxed text-muted-foreground'>
                    {t('dolphinNoConnectionHint')}
                  </p>
                  <ConnectionCreateFields
                    connName={connName}
                    connURL={connURL}
                    connToken={connToken}
                    connVersion={connVersion}
                    connEnv={connEnv}
                    errors={createErrors}
                    submitError={createSubmitError}
                    isAdmin={isAdmin}
                    creating={creating}
                    onNameChange={(value) => {
                      setConnName(value);
                      setCreateErrors((prev) => ({...prev, name: undefined}));
                    }}
                    onURLChange={(value) => {
                      setConnURL(value);
                      setCreateErrors((prev) => ({...prev, url: undefined}));
                    }}
                    onTokenChange={(value) => {
                      setConnToken(value);
                      setCreateErrors((prev) => ({...prev, token: undefined}));
                    }}
                    onVersionChange={setConnVersion}
                    onEnvChange={setConnEnv}
                    onSave={() => void createConnection()}
                  />
                </div>
              ) : (
                <div className='space-y-3'>
                  <div className='flex flex-wrap items-center justify-between gap-2'>
                    <span className='text-xs font-medium text-foreground'>
                      {t('dolphinTargetSection')}
                    </span>
                    <Button
                      type='button'
                      variant='ghost'
                      size='sm'
                      data-testid='dolphin-toggle-new-connection'
                      onClick={() => {
                        setEditingConnId(null);
                        setCreateErrors({});
                        setCreateSubmitError('');
                        setShowCreateForm((prev) => !prev);
                      }}
                    >
                      {showCreateForm ? (
                        <>
                          <X className='size-3.5' />
                          {t('cancel')}
                        </>
                      ) : (
                        <>
                          <Plus className='size-3.5' />
                          {t('dolphinNewConnection')}
                        </>
                      )}
                    </Button>
                  </div>

                  {showCreateForm ? (
                    <div
                      className='space-y-3 rounded-[var(--radius-panel)] bg-muted/25 p-3.5'
                      data-testid='dolphin-new-connection-form'
                    >
                      <ConnectionCreateFields
                        connName={connName}
                        connURL={connURL}
                        connToken={connToken}
                        connVersion={connVersion}
                        connEnv={connEnv}
                        errors={createErrors}
                        submitError={createSubmitError}
                        isAdmin={isAdmin}
                        creating={creating}
                        onNameChange={(value) => {
                          setConnName(value);
                          setCreateErrors((prev) => ({
                            ...prev,
                            name: undefined,
                          }));
                        }}
                        onURLChange={(value) => {
                          setConnURL(value);
                          setCreateErrors((prev) => ({...prev, url: undefined}));
                        }}
                        onTokenChange={(value) => {
                          setConnToken(value);
                          setCreateErrors((prev) => ({
                            ...prev,
                            token: undefined,
                          }));
                        }}
                        onVersionChange={setConnVersion}
                        onEnvChange={setConnEnv}
                        onSave={() => void createConnection()}
                      />
                    </div>
                  ) : null}

                  <div className='grid gap-3 sm:grid-cols-2'>
                    <div className='min-w-0 space-y-1.5'>
                      <div className='flex items-end gap-2'>
                        <div className='min-w-0 flex-1'>
                          <Select
                            label={t('dolphinConnection')}
                            placeholder={t('dolphinSelectConnection')}
                            empty={t('pickerEmptyFiltered')}
                            value={
                              filteredConnections.some(
                                (item) => String(item.id) === connectionId,
                              )
                                ? connectionId
                                : ''
                            }
                            onValueChange={(nextId) => {
                              if (nextId !== connectionId) {
                                clearConnectionDependents();
                                setConnectionId(nextId);
                              }
                              setEditingConnId(null);
                            }}
                            options={filteredConnections.map((item) => ({
                              value: String(item.id),
                              label: item.name,
                            }))}
                          />
                        </div>
                        <div className='w-[124px] shrink-0'>
                          <Select
                            label={t('dolphinEnvFilterLabel')}
                            data-testid='dolphin-connection-env-filter'
                            value={envFilter}
                            onValueChange={(next) => {
                              const nextFilter = next as ConnectionEnvFilter;
                              setEnvFilter(nextFilter);
                              setEditingConnId(null);
                              const matching =
                                nextFilter === 'all'
                                  ? connections
                                  : connections.filter(
                                      (item) =>
                                        normalizeEnvironment(
                                          item.environment,
                                        ) === nextFilter,
                                    );
                              if (
                                !matching.some(
                                  (item) => String(item.id) === connectionId,
                                )
                              ) {
                                clearConnectionDependents();
                                setConnectionId(
                                  matching[0] ? String(matching[0].id) : '',
                                );
                              }
                            }}
                            options={[
                              {value: 'all', label: t('allEnvs')},
                              {value: 'prod', label: t('production')},
                              {value: 'test', label: t('testEnv')},
                              {value: 'dev', label: t('developmentEnv')},
                            ]}
                          />
                        </div>
                      </div>
                    </div>

                    <div className='min-w-0 space-y-1.5'>
                      <Select
                        label={t('dolphinProject')}
                        placeholder={
                          projectsLoading
                            ? t('loading')
                            : t('dolphinSelectProject')
                        }
                        disabled={projectsLoading || Boolean(projectsError)}
                        value={projectCode}
                        onValueChange={(nextCode) => {
                          if (nextCode !== projectCode) {
                            clearProjectDependents();
                            setProjectCode(nextCode);
                          }
                        }}
                        options={projects.map((item) => ({
                          value: String(item.code),
                          label: `${item.name} (${item.code})`,
                        }))}
                      />
                      {projectsLoading ? (
                        <div className='flex items-center gap-1.5 text-[11px] text-muted-foreground'>
                          <Loader2 className='size-3 animate-spin' />
                          <span>{t('loading')}</span>
                        </div>
                      ) : projectsError ? (
                        <InlineLoadError
                          message={projectsError}
                          retryLabel={t('dolphinRetry')}
                          onRetry={() => setProjectsAttempt((n) => n + 1)}
                        />
                      ) : null}
                    </div>
                  </div>

                  {selectedConnection ? (
                    <div className='flex flex-wrap items-center justify-between gap-2'>
                      <div className='flex min-w-0 items-center gap-2'>
                        <EnvironmentBadge
                          environment={selectedConnection.environment}
                        />
                        {selectedConnection.token_set ? (
                          <span className='truncate text-[11px] text-muted-foreground'>
                            {t('dolphinConnectionTokenSet')}
                          </span>
                        ) : (
                          <span className='truncate text-[11px] text-destructive'>
                            {t('dolphinConnectionTokenMissing')}
                          </span>
                        )}
                      </div>
                      <div className='flex shrink-0 flex-wrap items-center gap-1'>
                        <DisabledReasonTooltip
                          reason={
                            canManageSelected
                              ? null
                              : t('onlyAdminCanManageEnv')
                          }
                        >
                          <Button
                            type='button'
                            variant='ghost'
                            size='sm'
                            aria-label={t('edit')}
                            data-testid='dolphin-edit-connection-btn'
                            aria-disabled={
                              canManageSelected ? undefined : 'true'
                            }
                            onClick={() => {
                              if (!canManageSelected) {
                                return;
                              }
                              if (editingConnId === selectedConnection.id) {
                                setEditingConnId(null);
                              } else {
                                startEditConnection(selectedConnection);
                              }
                            }}
                          >
                            <Pencil className='size-3.5' />
                          </Button>
                        </DisabledReasonTooltip>
                        {canManageSelected ? (
                          <div data-testid='dolphin-delete-connection-confirm'>
                            <ConfirmMorph
                              key={selectedConnection.id}
                              tone='danger'
                              confirmMode='press'
                              icon={<Trash2 className='size-3.5' />}
                              label={t('deleteConnection')}
                              prompt={t('deleteConnectionConfirm', {
                                name: selectedConnection.name,
                              })}
                              confirmLabel={t('delete')}
                              cancelLabel={t('cancel')}
                              pendingLabel={t('dolphinDeleting')}
                              doneLabel={t('connectionDeleted')}
                              errorLabel={t('connectionDeleteFailed')}
                              disabled={busy || savingEdit}
                              onConfirm={() =>
                                deleteSelectedConnection(selectedConnection)
                              }
                            />
                          </div>
                        ) : (
                          <DisabledReasonTooltip
                            reason={t('onlyAdminCanManageEnv')}
                          >
                            <Button
                              type='button'
                              variant='ghost'
                              size='sm'
                              aria-label={t('deleteConnection')}
                              data-testid='dolphin-delete-connection-btn'
                              aria-disabled='true'
                            >
                              <Trash2 className='size-3.5 text-destructive' />
                            </Button>
                          </DisabledReasonTooltip>
                        )}
                      </div>
                    </div>
                  ) : null}

                  {editingConnId !== null && selectedConnection ? (
                    <div
                      className='space-y-3 rounded-[var(--radius-panel)] bg-muted/25 p-3.5'
                      data-testid='dolphin-edit-connection-form'
                    >
                      <div className='grid gap-3 sm:grid-cols-2'>
                        <Input
                          id='dolphin-edit-connection-name'
                          label={t('dolphinConnectionName')}
                          value={editName}
                          error={editErrors.name}
                          onChange={(event) => {
                            setEditName(event.target.value);
                            setEditErrors((prev) => ({
                              ...prev,
                              name: undefined,
                            }));
                          }}
                        />
                        <Input
                          id='dolphin-edit-connection-url'
                          label={`${t('dolphinBaseURL')} *`}
                          value={editURL}
                          error={editErrors.url}
                          onChange={(event) => {
                            setEditURL(event.target.value);
                            setEditErrors((prev) => ({
                              ...prev,
                              url: undefined,
                            }));
                          }}
                          autoComplete='off'
                        />
                        <div className='min-w-0'>
                          <EnvironmentPicker
                            label={t('schedulerConnectionEnv')}
                            description={
                              isAdmin
                                ? t('schedulerConnectionEnvHint')
                                : undefined
                            }
                            value={editEnv}
                            onChange={setEditEnv}
                            disabled={!isAdmin}
                            disabledReason={t('onlyAdminCanManageEnv')}
                            allowProduction={isAdmin}
                            data-testid='dolphin-edit-connection-env'
                          />
                        </div>
                        <Input
                          id='dolphin-edit-connection-version'
                          label={t('dolphinVersion')}
                          value={editVersion}
                          onChange={(event) =>
                            setEditVersion(event.target.value)
                          }
                          placeholder={t('dolphinVersionPlaceholder')}
                        />
                        <div className='sm:col-span-2'>
                          <Input
                            id='dolphin-edit-open-api-token'
                            label={t('dolphinOpenApiToken')}
                            description={t('dolphinOpenApiTokenHint')}
                            type='password'
                            value={editToken}
                            onChange={(event) =>
                              setEditToken(event.target.value)
                            }
                            placeholder={t('dolphinTokenPlaceholder')}
                            autoComplete='new-password'
                          />
                        </div>
                      </div>
                      {editSubmitError ? (
                        <p
                          role='alert'
                          className='text-xs text-destructive'
                        >
                          {editSubmitError}
                        </p>
                      ) : null}
                      <div className='flex items-center justify-end gap-2'>
                        <Button
                          type='button'
                          variant='secondary'
                          size='sm'
                          disabled={savingEdit}
                          onClick={() => setEditingConnId(null)}
                        >
                          {t('cancel')}
                        </Button>
                        <Button
                          type='button'
                          variant='primary'
                          size='sm'
                          loading={savingEdit}
                          disabled={savingEdit}
                          data-testid='dolphin-save-edit-connection'
                          onClick={() => void saveEditConnection()}
                        >
                          {t('dolphinSaveConnection')}
                        </Button>
                      </div>
                    </div>
                  ) : null}
                </div>
              )}

              {connectionsLoaded && !bound ? (
                <div className='space-y-3 border-t border-border/60 pt-4'>
                  <SegmentedControl
                    label={t('dolphinPushTitle')}
                    value={mode}
                    onValueChange={(value) => {
                      setMode(value as 'new' | 'reuse');
                      setDryRunResult(null);
                      setPushError('');
                    }}
                    options={[
                      {value: 'new', label: t('dolphinModeNew')},
                      {value: 'reuse', label: t('dolphinModeReuse')},
                    ]}
                  />
                  {mode === 'new' ? (
                    <div className='space-y-3'>
                      <div
                        className={
                          tenants.length > 1
                            ? 'grid gap-3 sm:grid-cols-2'
                            : 'space-y-3'
                        }
                      >
                        <Input
                          id='dolphin-workflow-name'
                          label={t('dolphinWorkflowName')}
                          value={workflowName}
                          placeholder={t('dolphinWorkflowNamePlaceholder')}
                          onChange={(event) =>
                            setWorkflowName(event.target.value)
                          }
                        />
                        {tenants.length > 1 ? (
                          <div className='min-w-0 space-y-1'>
                            <Select
                              label={t('dolphinTenant')}
                              placeholder={t('dolphinSelectTenant')}
                              data-testid='dolphin-tenant-select'
                              value={tenantCode}
                              onValueChange={setTenantCode}
                              options={tenants.map((item) => ({
                                value: item.tenant_code,
                                label: item.description
                                  ? `${item.tenant_code} · ${item.description}`
                                  : item.tenant_code,
                              }))}
                            />
                          </div>
                        ) : null}
                      </div>

                      {tenantsLoading ? (
                        <div className='flex items-center gap-1.5 text-[11px] text-muted-foreground'>
                          <Loader2 className='size-3 animate-spin' />
                          <span>{t('loading')}</span>
                        </div>
                      ) : tenantsError ? (
                        <InlineLoadError
                          message={tenantsError}
                          retryLabel={t('dolphinRetry')}
                          onRetry={() => setTenantsAttempt((n) => n + 1)}
                        />
                      ) : showNoTenantWarning ? (
                        <div
                          role='alert'
                          data-testid='dolphin-no-tenant-warning'
                          className='flex items-start gap-2 rounded-lg bg-amber-500/10 px-3 py-2 text-xs text-amber-800 dark:text-amber-300'
                        >
                          <TriangleAlert className='mt-0.5 size-3.5 shrink-0' />
                          <span>{t('dolphinNoTenantsWarning')}</span>
                        </div>
                      ) : tenants.length === 1 ? (
                        <div className='flex items-center gap-1.5 text-[11px] text-muted-foreground'>
                          <span>{t('dolphinTenant')}:</span>
                          <code className='rounded-md bg-muted/50 px-1.5 py-0.5 font-mono text-foreground'>
                            {tenants[0].tenant_code}
                          </code>
                        </div>
                      ) : null}

                      <div className='flex flex-wrap items-center gap-2 text-xs'>
                        <DisabledReasonTooltip
                          reason={
                            hasBuiltinCron
                              ? null
                              : t('dolphinNoBuiltinCronTooltip')
                          }
                        >
                          <span
                            className='inline-flex items-center'
                            tabIndex={hasBuiltinCron ? undefined : 0}
                          >
                            <Checkbox
                              checked={
                                hasBuiltinCron ? useBuiltinSchedule : false
                              }
                              disabled={!hasBuiltinCron}
                              label={t('dolphinUseBuiltinSchedule')}
                              onCheckedChange={(checked) => {
                                if (!hasBuiltinCron) {
                                  return;
                                }
                                setUseBuiltinSchedule(checked === true);
                              }}
                            />
                          </span>
                        </DisabledReasonTooltip>
                        {status?.builtin_schedule?.cron_expr ? (
                          <code className='whitespace-nowrap rounded-md bg-muted/50 px-1.5 py-0.5 font-mono text-[11px] text-muted-foreground tabular-nums'>
                            {status.builtin_schedule.cron_expr}
                          </code>
                        ) : (
                          <span className='text-[11px] text-muted-foreground'>
                            {t('dolphinNoBuiltinCron')}
                          </span>
                        )}
                      </div>
                    </div>
                  ) : (
                    <div className='space-y-3'>
                      <div className='space-y-1.5'>
                        <Select
                          label={t('dolphinWorkflow')}
                          placeholder={
                            workflowsLoading
                              ? t('loading')
                              : t('dolphinSelectWorkflow')
                          }
                          disabled={workflowsLoading || Boolean(workflowsError)}
                          value={workflowCode}
                          onValueChange={(nextCode) => {
                            setWorkflowCode(nextCode);
                            setUpstreams([]);
                            setDownstreams([]);
                            setWorkflow(null);
                            setWorkflowError('');
                            setDryRunResult(null);
                          }}
                          options={workflows.map((item) => ({
                            value: String(item.code),
                            label: item.name,
                          }))}
                        />
                        {workflowsLoading ? (
                          <div className='flex items-center gap-1.5 text-[11px] text-muted-foreground'>
                            <Loader2 className='size-3 animate-spin' />
                            <span>{t('loading')}</span>
                          </div>
                        ) : workflowsError ? (
                          <InlineLoadError
                            message={workflowsError}
                            retryLabel={t('dolphinRetry')}
                            onRetry={() => setWorkflowsAttempt((n) => n + 1)}
                          />
                        ) : null}
                      </div>

                      {!workflowCode ? (
                        <p
                          className='text-xs text-muted-foreground'
                          data-testid='dolphin-select-workflow-prompt'
                        >
                          {t('dolphinSelectWorkflowForNodes')}
                        </p>
                      ) : workflowLoading ? (
                        <div className='grid gap-3 sm:grid-cols-2'>
                          <Skeleton label={t('loading')} lines={3} />
                          <Skeleton label={t('loading')} lines={3} />
                        </div>
                      ) : workflowError ? (
                        <InlineLoadError
                          message={workflowError}
                          retryLabel={t('dolphinRetry')}
                          onRetry={() => setWorkflowAttempt((n) => n + 1)}
                        />
                      ) : tasks.length === 0 ? (
                        <p className='rounded-lg bg-muted/25 px-3 py-2.5 text-xs text-muted-foreground'>
                          {t('dolphinWorkflowNoNodes')}
                        </p>
                      ) : (
                        <div className='grid gap-3 sm:grid-cols-2'>
                          <NodeChecks
                            title={t('dolphinUpstreams')}
                            tasks={tasks}
                            selected={upstreams}
                            onChange={setUpstreams}
                            filterPlaceholder={t(
                              'dolphinFilterNodesPlaceholder',
                            )}
                            emptyFilterText={t('dolphinNoMatchingNodes')}
                          />
                          <NodeChecks
                            title={t('dolphinDownstreams')}
                            tasks={tasks}
                            selected={downstreams}
                            onChange={setDownstreams}
                            filterPlaceholder={t(
                              'dolphinFilterNodesPlaceholder',
                            )}
                            emptyFilterText={t('dolphinNoMatchingNodes')}
                          />
                        </div>
                      )}
                    </div>
                  )}
                </div>
              ) : null}

              {connectionsLoaded ? (
                <div className='border-t border-border/60 pt-4'>
                  <Input
                    id='dolphin-runtime-env'
                    label={t('dolphinRuntimeEnv')}
                    description={t('dolphinRuntimeEnvHint')}
                    data-testid='dolphin-runtime-env-input'
                    value={runtimeEnv}
                    onChange={(event) => setRuntimeEnv(event.target.value)}
                  />
                </div>
              ) : null}

              {workflow && (bound || mode === 'reuse') ? (
                <DolphinScheduleNotice
                  workflow={workflow}
                  builtinSchedule={status?.builtin_schedule}
                />
              ) : null}

              {envMismatch ? (
                <div
                  role='alert'
                  data-testid='dolphin-env-mismatch-warning'
                  className='flex items-start gap-2 rounded-lg bg-amber-500/10 px-3 py-2.5 text-xs text-amber-800 dark:text-amber-300'
                >
                  <TriangleAlert className='mt-0.5 size-3.5 shrink-0 text-amber-600 dark:text-amber-400' />
                  <span>
                    {t('environmentMismatchWarning', {
                      taskEnv: t(environmentLabelKey(normalizedTaskEnv)),
                      connectionEnv: t(environmentLabelKey(normalizedConnEnv)),
                    })}
                  </span>
                </div>
              ) : null}

              {dryRunResult ? (
                <div
                  role='status'
                  data-testid='dolphin-dry-run-result'
                  className='space-y-1.5 rounded-lg bg-emerald-500/10 px-3 py-2.5 text-xs text-emerald-800 dark:text-emerald-300'
                >
                  <div className='flex items-start gap-2 font-medium'>
                    <CheckCircle2 className='mt-0.5 size-3.5 shrink-0' />
                    <span>{dryRunResult.message}</span>
                  </div>
                  {dryRunResult.warning ? (
                    <div
                      role='alert'
                      data-testid='dolphin-backend-warning'
                      className='flex items-start gap-2 rounded-md bg-amber-500/15 px-2.5 py-1.5 text-amber-800 dark:text-amber-300'
                    >
                      <TriangleAlert className='mt-0.5 size-3.5 shrink-0' />
                      <span>{dryRunResult.warning}</span>
                    </div>
                  ) : null}
                </div>
              ) : null}

              {blockingMessages.length > 0 ? (
                <div
                  role='alert'
                  data-testid='dolphin-push-error'
                  className='flex items-start gap-2 rounded-lg bg-destructive/10 px-3 py-2.5 text-xs text-destructive'
                >
                  <TriangleAlert className='mt-0.5 size-3.5 shrink-0' />
                  {blockingMessages.length === 1 ? (
                    <span>{blockingMessages[0]}</span>
                  ) : (
                    <ul className='list-disc space-y-1 pl-4'>
                      {blockingMessages.map((msg) => (
                        <li key={msg}>{msg}</li>
                      ))}
                    </ul>
                  )}
                </div>
              ) : null}
            </div>
          </ScrollArea>
          <div className='flex flex-col-reverse gap-2 border-t border-border/60 bg-muted/20 px-5 py-3 sm:flex-row sm:justify-end'>
            <Button
              type='button'
              variant='secondary'
              size='sm'
              disabled={isDialogLocked}
              onClick={() => onOpenChange(false)}
            >
              {t('cancel')}
            </Button>
            <DisabledReasonTooltip reason={blockedReason}>
              <Button
                type='button'
                variant='secondary'
                size='sm'
                data-testid='dolphin-dry-run'
                aria-disabled={blockedReason ? 'true' : undefined}
                loading={showDryRunSpinner}
                disabled={busy || !connectionsLoaded}
                onClick={() => {
                  if (blockedReason) {
                    return;
                  }
                  void submit(true);
                }}
              >
                {t('dolphinDryRun')}
              </Button>
            </DisabledReasonTooltip>
            <DisabledReasonTooltip reason={blockedReason}>
              <Button
                type='button'
                variant='primary'
                size='sm'
                data-testid='dolphin-confirm-push'
                aria-disabled={blockedReason ? 'true' : undefined}
                loading={showPushSpinner}
                disabled={busy || !connectionsLoaded}
                onClick={() => {
                  if (blockedReason) {
                    return;
                  }
                  void submit(false);
                }}
              >
                {t('dolphinConfirmPush')}
              </Button>
            </DisabledReasonTooltip>
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}

function InlineLoadError({
  message,
  retryLabel,
  onRetry,
}: {
  message: string;
  retryLabel: string;
  onRetry: () => void;
}) {
  return (
    <div
      role='alert'
      className='flex items-center justify-between gap-2 rounded-lg bg-destructive/10 px-2.5 py-1.5 text-xs text-destructive'
    >
      <span className='min-w-0 break-words'>{message}</span>
      <Button
        type='button'
        variant='ghost'
        size='sm'
        className='shrink-0'
        onClick={onRetry}
      >
        <RotateCw className='size-3' />
        {retryLabel}
      </Button>
    </div>
  );
}

function ConnectionCreateFields({
  connName,
  connURL,
  connToken,
  connVersion,
  connEnv,
  errors,
  submitError,
  isAdmin,
  creating,
  onNameChange,
  onURLChange,
  onTokenChange,
  onVersionChange,
  onEnvChange,
  onSave,
}: {
  connName: string;
  connURL: string;
  connToken: string;
  connVersion: string;
  connEnv: string;
  errors: ConnectionFieldErrors;
  submitError: string;
  isAdmin: boolean;
  creating: boolean;
  onNameChange: (value: string) => void;
  onURLChange: (value: string) => void;
  onTokenChange: (value: string) => void;
  onVersionChange: (value: string) => void;
  onEnvChange: (value: string) => void;
  onSave: () => void;
}) {
  const t = useTranslations('workbenchStudio');
  return (
    <div className='space-y-3'>
      <div className='grid gap-3 sm:grid-cols-2'>
        <Input
          id='dolphin-connection-name'
          label={t('dolphinConnectionName')}
          value={connName}
          error={errors.name}
          onChange={(event) => onNameChange(event.target.value)}
          placeholder={t('dolphinConnectionName')}
        />
        <Input
          id='dolphin-connection-url'
          label={`${t('dolphinBaseURL')} *`}
          value={connURL}
          error={errors.url}
          onChange={(event) => onURLChange(event.target.value)}
          placeholder='http://dolphin:12345/dolphinscheduler'
          autoComplete='off'
        />
        <div className='sm:col-span-2'>
          <Input
            id='dolphin-open-api-token'
            label={`${t('dolphinOpenApiToken')} *`}
            description={t('dolphinOpenApiTokenHint')}
            error={errors.token}
            data-testid='dolphin-open-api-token'
            type='password'
            value={connToken}
            onChange={(event) => onTokenChange(event.target.value)}
            placeholder={t('dolphinTokenPlaceholder')}
            autoComplete='new-password'
            required
            aria-required='true'
          />
        </div>
        <div className='min-w-0'>
          <EnvironmentPicker
            label={t('schedulerConnectionEnv')}
            description={isAdmin ? t('schedulerConnectionEnvHint') : undefined}
            value={connEnv}
            onChange={onEnvChange}
            allowProduction={isAdmin}
            data-testid='dolphin-create-connection-env'
          />
        </div>
        <div className='min-w-0'>
          <Input
            id='dolphin-connection-version'
            label={t('dolphinVersion')}
            description={t('dolphinVersionHint')}
            value={connVersion}
            onChange={(event) => onVersionChange(event.target.value)}
            placeholder={t('dolphinVersionPlaceholder')}
          />
        </div>
      </div>

      {submitError ? (
        <p role='alert' className='text-xs text-destructive'>
          {submitError}
        </p>
      ) : null}

      <Button
        type='button'
        variant='secondary'
        size='sm'
        loading={creating}
        disabled={creating}
        onClick={onSave}
      >
        {t('dolphinSaveConnection')}
      </Button>
    </div>
  );
}

function NodeChecks({
  title,
  tasks,
  selected,
  onChange,
  filterPlaceholder,
  emptyFilterText,
}: {
  title: string;
  tasks: {code: number; name: string}[];
  selected: number[];
  onChange: (values: number[]) => void;
  filterPlaceholder: string;
  emptyFilterText: string;
}) {
  const [query, setQuery] = useState('');
  const listId = useId();
  const showSearch = tasks.length > 8;
  const filteredTasks = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) {
      return tasks;
    }
    return tasks.filter(
      (task) =>
        task.name.toLowerCase().includes(q) || String(task.code).includes(q),
    );
  }, [query, tasks]);

  return (
    <div className='space-y-2 rounded-[var(--radius-panel)] bg-muted/25 p-3'>
      <div className='flex items-center justify-between gap-2'>
        <span className='text-xs font-medium text-foreground'>{title}</span>
        {selected.length > 0 ? (
          <span className='font-mono text-[11px] text-muted-foreground tabular-nums'>
            {selected.length}
          </span>
        ) : null}
      </div>
      {showSearch ? (
        <div className='relative'>
          <Search className='pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-muted-foreground' />
          <input
            type='search'
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            placeholder={filterPlaceholder}
            aria-label={filterPlaceholder}
            className='h-7 w-full rounded-lg border border-border/60 bg-background/80 pr-2.5 pl-8 text-xs text-foreground placeholder:text-muted-foreground focus:outline-none focus:ring-1 focus:ring-ring'
          />
        </div>
      ) : null}
      <div className='flex max-h-40 flex-col gap-1 overflow-auto'>
        {filteredTasks.length === 0 ? (
          <p className='py-2 text-center text-[11px] text-muted-foreground'>
            {emptyFilterText}
          </p>
        ) : (
          filteredTasks.map((task) => {
            const checked = selected.includes(task.code);
            const checkboxId = `${listId}-${task.code}`;
            return (
              <div
                key={task.code}
                className='flex min-w-0 items-center gap-2 rounded-md px-1.5 py-1 transition-colors hover:bg-background/60'
              >
                <Checkbox
                  id={checkboxId}
                  checked={checked}
                  aria-label={`${task.name} #${task.code}`}
                  onCheckedChange={(value) => {
                    if (value === true) {
                      onChange([...selected, task.code]);
                      return;
                    }
                    onChange(selected.filter((code) => code !== task.code));
                  }}
                />
                <label
                  htmlFor={checkboxId}
                  className='flex min-w-0 flex-1 cursor-pointer items-baseline justify-between gap-2'
                >
                  <TruncatedText
                    text={task.name}
                    className='min-w-0 text-xs text-foreground'
                  />
                  <span className='shrink-0 font-mono text-[11px] text-muted-foreground tabular-nums'>
                    #{task.code}
                  </span>
                </label>
              </div>
            );
          })
        )}
      </div>
    </div>
  );
}
