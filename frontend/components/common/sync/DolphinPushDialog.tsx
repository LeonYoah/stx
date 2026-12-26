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

import {useEffect, useMemo, useState} from 'react';
import {useTranslations} from 'next-intl';
import {toast} from '@/lib/toast';
import {Pencil, Trash2, TriangleAlert} from 'lucide-react';

import {Button} from '@/components/arc/button/button';
import {Checkbox} from '@/components/arc/checkbox/checkbox';
import {Dialog, DialogContent} from '@/components/arc/dialog/dialog';
import {Input} from '@/components/arc/input/input';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {Select} from '@/components/arc/select/select';
import {Switch} from '@/components/arc/switch/switch';
import {ScrollArea} from '@/components/ui/scroll-area';
import {DisabledReasonTooltip} from '@/components/common/DisabledReasonTooltip';
import {ConfirmDialog} from '@/components/common/layout/ConfirmDialog';
import {HelpPopover} from '@/components/common/layout/HelpPopover';
import {
  EnvironmentBadge,
  EnvironmentPicker,
  environmentLabelKey,
  normalizeEnvironment,
} from '@/components/common/cluster/ClusterEnvironment';
import {useAuth} from '@/hooks/use-auth';
import {SyncService} from '@/lib/services/sync/sync.service';
import type {
  DolphinProject,
  DolphinTaskStatus,
  DolphinWorkflowDetail,
  DolphinWorkflowSummary,
  SchedulerConnection,
} from '@/lib/services/sync/types';
import {dolphinPushBlockedReason} from '@/components/common/sync/sync-studio-utils';
import {DolphinScheduleNotice} from '@/components/common/sync/DolphinScheduleNotice';
import {isProduction} from '@/components/common/sync/environment';

type ConnectionEnvFilter = 'all' | 'dev' | 'test' | 'prod' | 'unset';

export function DolphinPushDialog({
  open,
  onOpenChange,
  taskId,
  taskClusterEnv,
  status,
  onPushed,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  taskId: number;
  taskClusterEnv?: string;
  status?: DolphinTaskStatus | null;
  onPushed?: () => void;
}) {
  const t = useTranslations('workbenchStudio');
  const {user} = useAuth();
  const isAdmin = Boolean(user?.is_admin);
  const bound = Boolean(status?.binding);
  const pushBlocked = dolphinPushBlockedReason(status);
  const [mode, setMode] = useState<'new' | 'reuse'>('new');
  const [connections, setConnections] = useState<SchedulerConnection[]>([]);
  const [envFilter, setEnvFilter] = useState<ConnectionEnvFilter>('all');
  const [connectionId, setConnectionId] = useState<string>('');
  const [projects, setProjects] = useState<DolphinProject[]>([]);
  const [projectCode, setProjectCode] = useState<string>('');
  const [workflows, setWorkflows] = useState<DolphinWorkflowSummary[]>([]);
  const [workflowCode, setWorkflowCode] = useState<string>('');
  const [workflowName, setWorkflowName] = useState('');
  const [runtimeEnv, setRuntimeEnv] = useState('');
  const [workflow, setWorkflow] = useState<DolphinWorkflowDetail | null>(null);
  const [upstreams, setUpstreams] = useState<number[]>([]);
  const [downstreams, setDownstreams] = useState<number[]>([]);
  const [useBuiltinSchedule, setUseBuiltinSchedule] = useState(false);
  const [creating, setCreating] = useState(false);
  const [connectionsLoaded, setConnectionsLoaded] = useState(false);
  const [connName, setConnName] = useState('');
  const [connURL, setConnURL] = useState('');
  const [connToken, setConnToken] = useState('');
  const [connVersion, setConnVersion] = useState('');
  const [connEnv, setConnEnv] = useState('');
  const [editingConnId, setEditingConnId] = useState<number | null>(null);
  const [editName, setEditName] = useState('');
  const [editURL, setEditURL] = useState('');
  const [editToken, setEditToken] = useState('');
  const [editVersion, setEditVersion] = useState('');
  const [editEnv, setEditEnv] = useState('');
  const [savingEdit, setSavingEdit] = useState(false);
  const [deleteTarget, setDeleteTarget] = useState<SchedulerConnection | null>(
    null,
  );
  const [deletingConn, setDeletingConn] = useState(false);
  const [busy, setBusy] = useState(false);
  const [cycle, setCycle] = useState(false);
  const [pushWarning, setPushWarning] = useState('');
  const [pushError, setPushError] = useState('');

  const filteredConnections = useMemo(() => {
    if (envFilter === 'all') {
      return connections;
    }
    return connections.filter((item) => {
      const normalized = normalizeEnvironment(item.environment);
      if (envFilter === 'unset') {
        return normalized === '';
      }
      return normalized === envFilter;
    });
  }, [connections, envFilter]);

  const selectedConnection = useMemo(
    () => connections.find((item) => String(item.id) === connectionId),
    [connections, connectionId],
  );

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
      setEditingConnId(null);
      setDeleteTarget(null);
      setPushWarning('');
      setPushError('');
      return;
    }
    setMode('new');
    setCycle(false);
    setEnvFilter('all');
    setPushWarning('');
    setPushError('');
    setRuntimeEnv(status?.script?.environment ?? '');
    setConnectionsLoaded(false);
    void SyncService.listSchedulerConnections()
      .then((result) => {
        const items = result.items ?? [];
        setConnections(items);
        const initial =
          status?.binding?.connection_id ||
          status?.connection?.id ||
          items[0]?.id;
        if (initial) {
          setConnectionId(String(initial));
        } else {
          setConnectionId('');
        }
        setConnectionsLoaded(true);
      })
      .catch(() => {
        setConnections([]);
        setConnectionId('');
        setConnectionsLoaded(true);
      });
  }, [
    open,
    status?.binding?.connection_id,
    status?.connection?.id,
    status?.script?.environment,
  ]);

  useEffect(() => {
    setPushWarning('');
    setPushError('');
  }, [connectionId]);

  useEffect(() => {
    if (!connectionId) {
      setProjects([]);
      return;
    }
    void SyncService.listDolphinProjects(Number(connectionId))
      .then((items) => {
        setProjects(items ?? []);
        const preferred = status?.binding?.project_code || items[0]?.code;
        if (preferred) {
          setProjectCode(String(preferred));
        }
      })
      .catch(() => setProjects([]));
  }, [connectionId, status?.binding?.project_code]);

  useEffect(() => {
    if (!connectionId || !projectCode || mode !== 'reuse') {
      setWorkflows([]);
      return;
    }
    void SyncService.listDolphinWorkflows(
      Number(connectionId),
      Number(projectCode),
    )
      .then((items) => setWorkflows(items ?? []))
      .catch(() => setWorkflows([]));
  }, [connectionId, projectCode, mode]);

  useEffect(() => {
    if (!open) {
      return;
    }
    if (
      bound &&
      status?.binding?.connection_id &&
      status.binding.project_code &&
      status.binding.workflow_code
    ) {
      void SyncService.getDolphinWorkflow(
        status.binding.connection_id,
        status.binding.project_code,
        status.binding.workflow_code,
      )
        .then((item) => setWorkflow(item))
        .catch(() => setWorkflow(null));
      return;
    }
    if (!connectionId || !projectCode || !workflowCode || mode !== 'reuse') {
      setWorkflow(null);
      return;
    }
    void SyncService.getDolphinWorkflow(
      Number(connectionId),
      Number(projectCode),
      Number(workflowCode),
    )
      .then((item) => setWorkflow(item))
      .catch(() => setWorkflow(null));
  }, [
    bound,
    connectionId,
    mode,
    open,
    projectCode,
    status?.binding?.connection_id,
    status?.binding?.project_code,
    status?.binding?.workflow_code,
    workflowCode,
  ]);

  const tasks = workflow?.tasks ?? [];
  const boundRemoteScript = tasks.find(
    (item) => item.code === status?.binding?.task_code,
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

  const submit = async (dryRun: boolean) => {
    if (!connectionId) {
      toast.error(t('dolphinConnectionRequired'));
      return;
    }
    setBusy(true);
    setPushWarning('');
    setPushError('');
    try {
      const trimmedRuntimeEnv = runtimeEnv.trim();
      const result = await SyncService.pushDolphin(taskId, {
        mode: bound ? 'update' : mode,
        connection_id: Number(connectionId),
        project_code: Number(projectCode || 0),
        workflow_name: workflowName,
        workflow_code: Number(workflowCode || 0),
        upstreams,
        downstreams,
        use_builtin_schedule: useBuiltinSchedule,
        ...(trimmedRuntimeEnv ? {environment: trimmedRuntimeEnv} : {}),
        dry_run: dryRun,
        expected_version: workflow?.version || undefined,
      });
      if (result.cycle) {
        setCycle(true);
        toast.error(t('dolphinCycleBlocked'));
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
        if (backendMismatchWarning) {
          setPushWarning(backendMismatchWarning);
          if (typeof toast.warning === 'function') {
            toast.warning(backendMismatchWarning);
          }
        }
        toast.success(result.message || t('dolphinDryRunOk'));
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
        toast.error(t('dolphinCycleBlocked'));
        return;
      }
      if (errorCode === 'PRODUCTION_PUBLISH_REQUIRED') {
        setPushError(message);
      }
      toast.error(message);
    } finally {
      setBusy(false);
    }
  };

  const createConnection = async () => {
    if (!connName.trim() || !connURL.trim()) {
      toast.error(t('dolphinConnectionRequired'));
      return;
    }
    if (!connToken.trim()) {
      toast.error(t('dolphinTokenMissing'));
      return;
    }
    setCreating(true);
    try {
      const created = await SyncService.createSchedulerConnection({
        name: connName.trim(),
        base_url: connURL.trim(),
        token: connToken.trim(),
        dolphin_version: connVersion.trim() || undefined,
        ...(connEnv ? {environment: connEnv} : {}),
      });
      setConnections((items) => [...items, created]);
      setConnectionId(String(created.id));
      setConnName('');
      setConnURL('');
      setConnToken('');
      setConnVersion('');
      setConnEnv('');
      toast.success(t('dolphinConnectionSaved'));
    } catch (error) {
      toast.error(
        error instanceof Error ? error.message : t('dolphinPushFailed'),
      );
    } finally {
      setCreating(false);
    }
  };

  const startEditConnection = (conn: SchedulerConnection) => {
    setEditingConnId(conn.id);
    setEditName(conn.name);
    setEditURL(conn.base_url);
    setEditToken('');
    setEditVersion(conn.dolphin_version ?? '');
    setEditEnv(normalizeEnvironment(conn.environment));
  };

  const saveEditConnection = async () => {
    if (editingConnId === null) {
      return;
    }
    if (!editName.trim() || !editURL.trim()) {
      toast.error(t('dolphinConnectionRequired'));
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
          ...(isAdmin ? {environment: editEnv} : {}),
        },
      );
      setConnections((items) =>
        items.map((item) => (item.id === updated.id ? updated : item)),
      );
      setEditingConnId(null);
      setEditToken('');
      toast.success(t('dolphinConnectionSaved'));
    } catch (error) {
      toast.error(
        error instanceof Error ? error.message : t('dolphinPushFailed'),
      );
    } finally {
      setSavingEdit(false);
    }
  };

  const confirmDeleteConnection = async () => {
    if (!deleteTarget) {
      return;
    }
    setDeletingConn(true);
    try {
      await SyncService.deleteSchedulerConnection(deleteTarget.id);
      const remaining = connections.filter(
        (item) => item.id !== deleteTarget.id,
      );
      setConnections(remaining);
      if (String(deleteTarget.id) === connectionId) {
        setConnectionId(remaining[0] ? String(remaining[0].id) : '');
      }
      if (editingConnId === deleteTarget.id) {
        setEditingConnId(null);
      }
      setDeleteTarget(null);
      toast.success(t('connectionDeleted'));
    } catch (error) {
      toast.error(
        error instanceof Error ? error.message : t('connectionDeleteFailed'),
      );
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

  return (
    <>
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
          className='arc-compact max-h-[88vh]! w-[min(94vw,896px)]!'
          bodyClassName='flex min-h-0 flex-1 flex-col p-0! overflow-hidden'
        >
          <ScrollArea constrainContent className='min-h-0 flex-1 px-5 py-4'>
            <div className='space-y-4'>
              {!connectionsLoaded ? null : connections.length === 0 ? (
                <div
                  className='space-y-3 rounded-[var(--radius-control)] border border-border/60 bg-muted/15 p-3.5'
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
                    isAdmin={isAdmin}
                    creating={creating}
                    onNameChange={setConnName}
                    onURLChange={setConnURL}
                    onTokenChange={setConnToken}
                    onVersionChange={setConnVersion}
                    onEnvChange={setConnEnv}
                    onSave={() => void createConnection()}
                  />
                </div>
              ) : (
                <>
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
                              setConnectionId(nextId);
                              setEditingConnId(null);
                            }}
                            options={filteredConnections.map((item) => ({
                              value: String(item.id),
                              label: `${item.name} · ${t(environmentLabelKey(item.environment))}`,
                            }))}
                          />
                        </div>
                        <div className='w-[120px] shrink-0'>
                          <Select
                            aria-label={t('schedulerConnectionEnv')}
                            data-testid='dolphin-connection-env-filter'
                            value={envFilter}
                            onValueChange={(next) => {
                              const nextFilter = next as ConnectionEnvFilter;
                              setEnvFilter(nextFilter);
                              setEditingConnId(null);
                              const matching =
                                nextFilter === 'all'
                                  ? connections
                                  : connections.filter((item) => {
                                      const normalized = normalizeEnvironment(
                                        item.environment,
                                      );
                                      return nextFilter === 'unset'
                                        ? normalized === ''
                                        : normalized === nextFilter;
                                    });
                              if (
                                !matching.some(
                                  (item) => String(item.id) === connectionId,
                                )
                              ) {
                                setConnectionId(
                                  matching[0] ? String(matching[0].id) : '',
                                );
                              }
                            }}
                            options={[
                              {value: 'all', label: t('allEnvs')},
                              {value: 'dev', label: t('developmentEnv')},
                              {value: 'test', label: t('testEnv')},
                              {value: 'prod', label: t('production')},
                              {value: 'unset', label: t('unsetEnv')},
                            ]}
                          />
                        </div>
                      </div>
                      {selectedConnection ? (
                        <div className='flex flex-wrap items-center justify-between gap-2 pt-0.5'>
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
                          <div className='flex shrink-0 items-center gap-1'>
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
                                aria-label={t('deleteConnection')}
                                data-testid='dolphin-delete-connection-btn'
                                aria-disabled={
                                  canManageSelected ? undefined : 'true'
                                }
                                onClick={() => {
                                  if (!canManageSelected) {
                                    return;
                                  }
                                  setDeleteTarget(selectedConnection);
                                }}
                              >
                                <Trash2 className='size-3.5 text-destructive' />
                              </Button>
                            </DisabledReasonTooltip>
                          </div>
                        </div>
                      ) : null}
                    </div>
                    <div className='min-w-0 space-y-1.5'>
                      <Select
                        label={t('dolphinProject')}
                        placeholder={t('dolphinSelectProject')}
                        value={projectCode}
                        onValueChange={setProjectCode}
                        options={projects.map((item) => ({
                          value: String(item.code),
                          label: `${item.name} (${item.code})`,
                        }))}
                      />
                    </div>
                  </div>

                  {editingConnId !== null && selectedConnection ? (
                    <div
                      className='space-y-3 rounded-[var(--radius-control)] border border-border/60 bg-muted/15 p-3.5'
                      data-testid='dolphin-edit-connection-form'
                    >
                      <div className='grid gap-3 sm:grid-cols-2'>
                        <Input
                          id='dolphin-edit-connection-name'
                          label={t('dolphinConnectionName')}
                          value={editName}
                          onChange={(event) => setEditName(event.target.value)}
                        />
                        <Input
                          id='dolphin-edit-connection-url'
                          label={`${t('dolphinBaseURL')} *`}
                          value={editURL}
                          onChange={(event) => setEditURL(event.target.value)}
                          autoComplete='off'
                        />
                        <div className='min-w-0'>
                          <EnvironmentPicker
                            label={t('schedulerConnectionEnv')}
                            description={
                              isAdmin ? t('schedulerConnectionEnvHint') : undefined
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

                  <details
                    className='rounded-[var(--radius-control)] border border-border/60 bg-muted/15 p-3.5'
                    data-testid='dolphin-new-connection-details'
                  >
                    <summary className='cursor-pointer text-xs font-medium'>
                      {t('dolphinNewConnection')}
                    </summary>
                    <div
                      className='mt-3'
                      data-testid='dolphin-new-connection-form'
                    >
                      <ConnectionCreateFields
                        connName={connName}
                        connURL={connURL}
                        connToken={connToken}
                        connVersion={connVersion}
                        connEnv={connEnv}
                        isAdmin={isAdmin}
                        creating={creating}
                        onNameChange={setConnName}
                        onURLChange={setConnURL}
                        onTokenChange={setConnToken}
                        onVersionChange={setConnVersion}
                        onEnvChange={setConnEnv}
                        onSave={() => void createConnection()}
                      />
                    </div>
                  </details>
                </>
              )}

              {envMismatch ? (
                <div
                  role='alert'
                  data-testid='dolphin-env-mismatch-warning'
                  className='flex items-start gap-2 rounded-lg border border-amber-500/40 bg-amber-500/10 p-3 text-xs text-amber-700 dark:text-amber-300'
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

              {bound ? (
                <div className='space-y-3 rounded-[var(--radius-control)] border border-border/60 bg-muted/15 p-3.5 text-xs'>
                  <div
                    className='flex items-center gap-2 font-medium'
                    data-testid='dolphin-bound-status'
                  >
                    <span>{t('dolphinBound')}</span>
                    <HelpPopover
                      label={t('dolphinBound')}
                      content={t('dolphinBoundHint')}
                      data-testid='dolphin-bound-hint'
                    />
                  </div>
                  {boundRemoteScript ? (
                    <div className='min-w-0'>
                      <div className='mb-1 text-[11px] text-muted-foreground'>
                        {t('dolphinRemoteScript')}
                      </div>
                      <pre className='max-h-32 overflow-auto break-all whitespace-pre-wrap font-mono text-[11px]'>
                        {boundRemoteScript}
                      </pre>
                    </div>
                  ) : null}
                  <div className='min-w-0'>
                    <div className='mb-1 text-[11px] text-muted-foreground'>
                      {t('dolphinGeneratedScript')}
                    </div>
                    <pre className='max-h-40 overflow-auto break-all whitespace-pre-wrap font-mono text-[11px]'>
                      {status?.script?.script}
                    </pre>
                  </div>
                </div>
              ) : (
                <>
                  <SegmentedControl
                    label={t('dolphinPushTitle')}
                    value={mode}
                    onValueChange={(value) => setMode(value as 'new' | 'reuse')}
                    options={[
                      {value: 'new', label: t('dolphinModeNew')},
                      {value: 'reuse', label: t('dolphinModeReuse')},
                    ]}
                  />
                  {mode === 'new' ? (
                    <div className='space-y-3'>
                      <Input
                        id='dolphin-workflow-name'
                        label={t('dolphinWorkflowName')}
                        value={workflowName}
                        onChange={(event) =>
                          setWorkflowName(event.target.value)
                        }
                      />
                      <div className='flex items-center gap-2 text-xs'>
                        <Switch
                          checked={useBuiltinSchedule}
                          onCheckedChange={setUseBuiltinSchedule}
                          label={t('dolphinUseBuiltinSchedule')}
                        />
                        {status?.builtin_schedule?.cron_expr ? (
                          <code className='whitespace-nowrap font-mono text-[11px] text-muted-foreground'>
                            {status.builtin_schedule.cron_expr}
                          </code>
                        ) : (
                          <span className='text-muted-foreground'>
                            {t('dolphinNoBuiltinCron')}
                          </span>
                        )}
                      </div>
                    </div>
                  ) : (
                    <div className='space-y-3'>
                      <Select
                        label={t('dolphinWorkflow')}
                        placeholder={t('dolphinSelectWorkflow')}
                        value={workflowCode}
                        onValueChange={setWorkflowCode}
                        options={workflows.map((item) => ({
                          value: String(item.code),
                          label: item.name,
                        }))}
                      />
                      <div className='grid gap-3 sm:grid-cols-2'>
                        <NodeChecks
                          title={t('dolphinUpstreams')}
                          tasks={tasks}
                          selected={upstreams}
                          onChange={setUpstreams}
                        />
                        <NodeChecks
                          title={t('dolphinDownstreams')}
                          tasks={tasks}
                          selected={downstreams}
                          onChange={setDownstreams}
                        />
                      </div>
                    </div>
                  )}
                </>
              )}

              <Input
                id='dolphin-runtime-env'
                label={t('dolphinRuntimeEnv')}
                description={t('dolphinRuntimeEnvHint')}
                data-testid='dolphin-runtime-env-input'
                value={runtimeEnv}
                onChange={(event) => setRuntimeEnv(event.target.value)}
              />

              {workflow && (bound || mode === 'reuse') ? (
                <DolphinScheduleNotice
                  workflow={workflow}
                  builtinSchedule={status?.builtin_schedule}
                />
              ) : null}
              {pushWarning ? (
                <div
                  role='alert'
                  data-testid='dolphin-backend-warning'
                  className='flex items-start gap-2 rounded-lg border border-amber-500/40 bg-amber-500/10 p-3 text-xs text-amber-700 dark:text-amber-300'
                >
                  <TriangleAlert className='mt-0.5 size-3.5 shrink-0 text-amber-600 dark:text-amber-400' />
                  <span>{pushWarning}</span>
                </div>
              ) : null}
              {pushError ? (
                <div
                  role='alert'
                  data-testid='dolphin-push-error'
                  className='flex items-start gap-2 rounded-lg border border-destructive/40 bg-destructive/10 p-3 text-xs text-destructive'
                >
                  <TriangleAlert className='mt-0.5 size-3.5 shrink-0' />
                  <span>{pushError}</span>
                </div>
              ) : null}
              {cycle ? (
                <div className='flex items-start gap-2 rounded-lg border border-destructive/40 bg-destructive/10 p-3 text-xs text-destructive'>
                  <TriangleAlert className='mt-0.5 size-3.5 shrink-0' />
                  <span>{t('dolphinCycleBlocked')}</span>
                </div>
              ) : null}
              {pushBlocked === 'unpublished' ? (
                <div className='flex items-start gap-2 rounded-lg border border-amber-500/40 bg-amber-500/10 p-3 text-xs text-amber-700 dark:text-amber-400'>
                  <TriangleAlert className='mt-0.5 size-3.5 shrink-0' />
                  <span>{t('dolphinNeedPublish')}</span>
                </div>
              ) : null}
              {pushBlocked === 'no_new_version' ? (
                <div className='flex items-start gap-2 rounded-lg border border-amber-500/40 bg-amber-500/10 p-3 text-xs text-amber-700 dark:text-amber-400'>
                  <TriangleAlert className='mt-0.5 size-3.5 shrink-0' />
                  <span>
                    {t('dolphinNeedNewVersion', {
                      pushed: status?.pushed_version || 0,
                    })}
                  </span>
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
                disabled={busy}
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
                loading={busy}
                disabled={busy}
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
        </DialogContent>
      </Dialog>

      <ConfirmDialog
        open={deleteTarget !== null}
        onOpenChange={(next) => {
          if (!next && !deletingConn) {
            setDeleteTarget(null);
          }
        }}
        title={t('deleteConnection')}
        description={
          deleteTarget
            ? t('deleteConnectionConfirm', {name: deleteTarget.name})
            : undefined
        }
        cancelLabel={t('cancel')}
        confirmLabel={t('delete')}
        confirmVariant='danger'
        loading={deletingConn}
        onConfirm={() => void confirmDeleteConnection()}
        dialogTestId='dolphin-delete-connection-confirm'
      />
    </>
  );
}

function ConnectionCreateFields({
  connName,
  connURL,
  connToken,
  connVersion,
  connEnv,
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
          onChange={(event) => onNameChange(event.target.value)}
          placeholder={t('dolphinConnectionName')}
        />
        <Input
          id='dolphin-connection-url'
          label={`${t('dolphinBaseURL')} *`}
          value={connURL}
          onChange={(event) => onURLChange(event.target.value)}
          placeholder='http://dolphin:12345/dolphinscheduler'
          autoComplete='off'
        />
        <div className='sm:col-span-2'>
          <Input
            id='dolphin-open-api-token'
            label={`${t('dolphinOpenApiToken')} *`}
            description={t('dolphinOpenApiTokenHint')}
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
}: {
  title: string;
  tasks: {code: number; name: string}[];
  selected: number[];
  onChange: (values: number[]) => void;
}) {
  return (
    <div className='rounded-[var(--radius-control)] border border-border/50 p-3'>
      <div className='mb-2 text-xs font-medium'>{title}</div>
      <div className='flex max-h-40 flex-col gap-1.5 overflow-auto'>
        {tasks.map((task) => {
          const checked = selected.includes(task.code);
          return (
            <Checkbox
              key={task.code}
              checked={checked}
              label={`${task.name} #${task.code}`}
              onCheckedChange={(value) => {
                if (value) {
                  onChange([...selected, task.code]);
                  return;
                }
                onChange(selected.filter((code) => code !== task.code));
              }}
            />
          );
        })}
      </div>
    </div>
  );
}
