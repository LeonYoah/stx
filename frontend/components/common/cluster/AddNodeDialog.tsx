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

import {
  HostEnvironmentSummary,
  ProductionHosts,
  useHostFilter,
} from '@/components/common/host/HostEnvironment';
import {useEffect, useState} from 'react';
import {useTranslations} from 'next-intl';
import {toast} from '@/lib/toast';
import {Loader2} from 'lucide-react';
import {AnimatedRefreshCwIcon as RefreshCw} from '@/components/icons/animated';

import services from '@/lib/services';
import {loadSelectableHosts} from './host-selection';
import {Alert as ArcAlert} from '@/components/arc/alert/alert';
import {Button} from '@/components/arc/button/button';
import {Checkbox} from '@/components/arc/checkbox/checkbox';
import {Dialog, DialogContent} from '@/components/arc/dialog/dialog';
import {Input} from '@/components/arc/input/input';
import {Select} from '@/components/arc/select/select';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {HelpPopover, TableLoadingBar} from '@/components/common/layout';
import {DisabledReasonTooltip} from '@/components/common/DisabledReasonTooltip';
import {JavaHomePicker} from '@/components/common/java/JavaHomePicker';
import {HelpHint} from '@/components/common/HelpHint';
import {AgentStatus, HostInfo} from '@/lib/services/host/types';
import {
  ClusterConfig,
  DeploymentMode,
  NodeInfo,
  NodeRole,
  ScaleMode,
  ScaleNodePorts,
  ScaleOperationInfo,
  ScaleOutRequest,
  ScalePlan,
  getScaleInProgressDetail,
} from '@/lib/services/cluster';
import {isProduction} from '@/components/common/sync/environment';
import {ScalePlanView, ScaleProdConfirmDialog} from './scale/ScalePlanView';
import {ScaleOperationProgress} from './scale/ScaleOperationProgress';

interface AddNodeDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  clusterId: number;
  clusterName?: string;
  clusterEnvironment?: string;
  deploymentMode: DeploymentMode;

  clusterConfig?: ClusterConfig;
  clusterInstallDir?: string;
  existingNodes?: NodeInfo[];

  onSuccess: () => void;
}

type WizardStep = 'host' | 'plan' | 'execute';

const WIZARD_STEPS: WizardStep[] = ['host', 'plan', 'execute'];

const EMPTY_PORTS: ScaleNodePorts = {
  hazelcast_port: 0,
  api_port: 0,
  worker_port: 0,
};

function parsePort(value: string): number {
  const port = Number.parseInt(value, 10);
  return Number.isFinite(port) && port > 0 ? port : 0;
}

export function AddNodeDialog({
  open,
  onOpenChange,
  clusterId,
  clusterName,
  clusterEnvironment,
  existingNodes = [],
  deploymentMode,
  onSuccess,
}: AddNodeDialogProps) {
  const t = useTranslations();
  const ts = useTranslations('cluster.scale');
  const isHybrid = deploymentMode === DeploymentMode.HYBRID;
  const isProd = isProduction({environment: clusterEnvironment});
  const displayClusterName = clusterName || `#${clusterId}`;

  const [step, setStep] = useState<WizardStep>('host');
  const hostFilter = useHostFilter();
  const [hosts, setHosts] = useState<HostInfo[]>([]);
  const [loadingHosts, setLoadingHosts] = useState(false);
  const [hostId, setHostId] = useState('');
  const [role, setRole] = useState<NodeRole | ''>('');

  const [plan, setPlan] = useState<ScalePlan | null>(null);
  const [planLoading, setPlanLoading] = useState(false);
  const [planError, setPlanError] = useState('');
  const [mode, setMode] = useState<ScaleMode | ''>('');
  const [modeTouched, setModeTouched] = useState(false);
  const [installDir, setInstallDir] = useState('');
  const [javaHome, setJavaHome] = useState('');
  const [ports, setPorts] = useState<ScaleNodePorts>(EMPTY_PORTS);
  const [dirty, setDirty] = useState(false);
  const [restartAck, setRestartAck] = useState(false);

  const [rollingRestart, setRollingRestart] = useState(false);

  const [submitting, setSubmitting] = useState(false);
  const [prodConfirmOpen, setProdConfirmOpen] = useState(false);
  const [operationId, setOperationId] = useState<number | null>(null);
  const [initialOperation, setInitialOperation] =
    useState<ScaleOperationInfo | null>(null);

  const resetState = () => {
    setStep('host');
    setHostId('');
    hostFilter.reset();
    setRole('');
    setPlan(null);
    setPlanLoading(false);
    setPlanError('');
    setMode('');
    setModeTouched(false);
    setInstallDir('');
    setJavaHome('');
    setPorts(EMPTY_PORTS);
    setDirty(false);
    setRestartAck(false);
    setRollingRestart(false);
    setSubmitting(false);
    setProdConfirmOpen(false);
    setOperationId(null);
    setInitialOperation(null);
  };

  useEffect(() => {
    if (!open) {
      return;
    }
    resetState();
    let cancelled = false;
    const loadHosts = async () => {
      setLoadingHosts(true);
      const result = await loadSelectableHosts({
        agent_status: AgentStatus.INSTALLED,
      });
      if (cancelled) {
        return;
      }
      if (result.success && result.data) {
        setHosts(result.data.hosts || []);
      } else {
        setHosts([]);
        toast.error(result.error || t('host.loadError'));
      }
      setLoadingHosts(false);
    };
    void loadHosts();
    return () => {
      cancelled = true;
    };

    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]);

  const buildRequest = (full: boolean): ScaleOutRequest => {
    const request: ScaleOutRequest = {host_id: Number(hostId)};
    if (!isHybrid && role) {
      request.role = role;
    }
    if (full) {
      if (modeTouched && mode) {
        request.mode = mode;
      }
      request.install_dir = installDir.trim() || undefined;
      request.ports = ports;
      request.java_home = javaHome.trim() || undefined;
    }
    return request;
  };

  const runPlan = async (full: boolean) => {
    setPlanLoading(true);
    setPlanError('');
    try {
      const next = await services.clusterScale.planScaleOut(
        clusterId,
        buildRequest(full),
      );
      setPlan(next);
      setMode(next.mode ?? next.detected_mode ?? 'install');
      setInstallDir(next.target.install_dir);
      setJavaHome(next.target.java_home || '');
      setPorts({
        hazelcast_port: next.target.hazelcast_port,
        api_port: next.target.api_port,
        worker_port: next.target.worker_port,
      });
      setDirty(false);
      setRestartAck(false);
      setRollingRestart(Boolean(next.rolling_restart?.recommended));
      setStep('plan');
    } catch (error) {
      setPlanError(error instanceof Error ? error.message : String(error));
    } finally {
      setPlanLoading(false);
    }
  };

  const markDirty = () => setDirty(true);

  const executeSubmit = async () => {
    if (!plan) {
      return;
    }
    setSubmitting(true);
    try {
      const result = await services.clusterScale.submitScaleOut(clusterId, {
        ...buildRequest(true),

        mode: plan.mode,
        plan_fingerprint: plan.fingerprint,
        loopback_restart_ack: restartAck,
        rolling_restart:
          rollingRestart && Boolean(plan.rolling_restart?.available),
      });
      setOperationId(result.operation_id);
      setInitialOperation(result.operation);
      setStep('execute');
    } catch (error) {
      const conflict = getScaleInProgressDetail(error);
      if (conflict) {
        toast.error(
          ts('inProgressConflict', {
            id: conflict.operation_id,
            kind: ts(`kind.${conflict.kind}`),
            user: conflict.created_by_name || `#${conflict.created_by}`,
          }),
        );
      } else {
        toast.error(error instanceof Error ? error.message : String(error));

        const code = (error as {status?: number}).status;
        if (code === 409) {
          void runPlan(true);
        }
      }
    } finally {
      setSubmitting(false);
    }
  };

  const handleSubmit = () => {
    if (!plan) {
      return;
    }
    if (isProd) {
      setProdConfirmOpen(true);
      return;
    }
    void executeSubmit();
  };

  const handleFinished = (operation: ScaleOperationInfo) => {
    if (operation.status === 'succeeded') {
      onSuccess();
    }
  };

  const handleOpenChange = (next: boolean) => {
    if (!next) {
      resetState();
    }
    onOpenChange(next);
  };

  const canGoNext =
    !!hostId && (isHybrid || !!role) && !planLoading && hosts.length > 0;
  const canSubmit =
    !!plan &&
    plan.can_submit &&
    !dirty &&
    !planLoading &&
    !submitting &&
    (!plan.requires_restart_ack || restartAck);

  const detectionText = () => {
    if (!plan) {
      return '';
    }
    if (plan.detected_mode === 'register') {
      return ts('detectedRunning', {
        dir: plan.target.install_dir,
        role: plan.target.role,
      });
    }
    return ts('detectedNone');
  };

  const renderStepIndicator = () => (
    <ol className='flex flex-wrap items-center gap-2 text-xs'>
      {WIZARD_STEPS.map((item, index) => {
        const active = item === step;
        const done = WIZARD_STEPS.indexOf(step) > index;
        return (
          <li key={item} className='flex items-center gap-2'>
            {index > 0 && <span className='h-px w-6 bg-border' />}
            <span
              className={`flex h-5 w-5 items-center justify-center rounded-full border text-[11px] ${
                active
                  ? 'border-primary bg-primary text-primary-foreground'
                  : done
                    ? 'border-primary text-primary'
                    : 'text-muted-foreground'
              }`}
            >
              {index + 1}
            </span>
            <span className={active ? 'font-medium' : 'text-muted-foreground'}>
              {ts(`wizardSteps.${item}`)}
            </span>
          </li>
        );
      })}
    </ol>
  );

  const renderHostStep = () => (
    <div className='space-y-4'>
      <div className='space-y-2'>
        <div className='flex items-center gap-2'>
          <span className='text-xs font-medium text-foreground'>
            {t('cluster.selectHost')} <span className='text-destructive'>*</span>
          </span>
          <HelpHint
            label={t('cluster.selectHost')}
            content={t('cluster.onlyAgentInstalledHosts')}
            data-testid='add-node-host-hint'
          />
        </div>
        {hostFilter.control}
        {loadingHosts ? (
          <div className='flex h-9 items-center gap-2 text-sm text-muted-foreground'>
            <Loader2 className='h-4 w-4 animate-spin' />
            {t('common.loading')}
          </div>
        ) : hosts.length === 0 ? (
          <div className='rounded-md border border-border/80 p-4 text-sm text-muted-foreground'>
            {t('cluster.noAvailableHosts')}
          </div>
        ) : (
          <Select
            aria-label={t('cluster.selectHost')}
            value={hostId}
            onValueChange={setHostId}
            placeholder={t('cluster.selectHostPlaceholder')}
            empty={hostFilter.empty}
            {...hostFilter.select(hosts, Number(hostId), (host) =>
              host.ip_address ? `${host.name} (${host.ip_address})` : host.name,
            )}
          />
        )}
        <HostEnvironmentSummary
          hosts={hosts.filter((h) => h.id === Number(hostId))}
          environment={clusterEnvironment}
          badge
        />
      </div>

      <div className='space-y-2'>
        <span className='block text-xs font-medium text-foreground'>
          {ts('roleLabel')}
        </span>
        {isHybrid ? (
          <p className='rounded-md bg-muted/50 px-3 py-2 text-sm'>
            {ts('roleHybridFixed')}
          </p>
        ) : (
          <SegmentedControl
            label={ts('roleLabel')}
            value={role}
            onValueChange={(value) => setRole(value as NodeRole)}
            options={[
              {value: NodeRole.MASTER, label: t('cluster.roles.master')},
              {value: NodeRole.WORKER, label: t('cluster.roles.worker')},
            ]}
          />
        )}
      </div>

      {planLoading && (
        <p className='flex items-center gap-2 text-sm text-muted-foreground'>
          <Loader2 className='h-4 w-4 animate-spin' />
          {ts('planLoading')}
        </p>
      )}
      {planError && (
        <ArcAlert tone='danger' title={`${ts('planFailed')}: ${planError}`} />
      )}
    </div>
  );

  const renderRollingRestart = () => {
    const restart = plan?.rolling_restart;
    if (!restart || restart.nodes.length === 0) {
      return null;
    }
    const names = restart.nodes.map((node) => node.host_name).join(', ');
    return (
      <section className='mt-4 space-y-1.5 border-t-[0.5px] border-border/80 pt-4'>
        <div className='flex items-start gap-2'>
          <Checkbox
            checked={rollingRestart && restart.available}
            disabled={!restart.available}
            onCheckedChange={(checked) => setRollingRestart(checked === true)}
            label={ts('rollingRestartLabel', {
              count: restart.nodes.length,
              names,
            })}
            description={ts('rollingRestartDesc')}
          />
          <HelpPopover
            className='mt-0.5 shrink-0'
            label={ts('rollingRestartHintLabel')}
            content={ts('rollingRestartWhyHint')}
            data-testid='add-node-rolling-restart-hint'
          />
        </div>
        {!restart.available && restart.blocked_reason && (
          <p className='pl-6 text-xs text-amber-700 dark:text-amber-400'>
            {restart.blocked_reason}
          </p>
        )}
        {restart.available && restart.note && (
          <p className='pl-6 text-xs text-amber-700 dark:text-amber-400'>
            {restart.note}
          </p>
        )}
      </section>
    );
  };

  const affectedHostIds = new Set([
    Number(hostId),
    ...(plan?.requires_restart_ack
      ? plan.loopback_nodes.map((n) => n.host_id)
      : []),
    ...(rollingRestart && plan?.rolling_restart?.available
      ? plan.rolling_restart.nodes.map((n) => n.host_id)
      : []),
  ]);
  const affectedHosts = [
    ...hosts.filter((h) => affectedHostIds.has(h.id)),
    ...existingNodes
      .filter((n) => affectedHostIds.has(n.host_id))
      .map((n) => ({
        id: n.host_id,
        name: n.host_name,
        environment: n.host_environment,
      })),
  ];

  const renderPlanStep = () =>
    plan && (
      <div className='space-y-4'>
        <TableLoadingBar loading={planLoading} />
        <section className='space-y-3 border-b-[0.5px] border-border/80 pb-4'>
          <p className='text-sm'>{detectionText()}</p>
          <div className='flex flex-wrap items-center gap-3'>
            <span className='text-xs font-medium text-muted-foreground'>
              {ts('modeLabel')}
            </span>
            <SegmentedControl
              label={ts('modeLabel')}
              value={mode}
              onValueChange={(value) => {
                setMode(value as ScaleMode);
                setModeTouched(true);
                markDirty();
              }}
              options={[
                {value: 'install', label: ts('modeInstall')},
                {value: 'register', label: ts('modeRegister')},
              ]}
            />
            {modeTouched && mode !== plan.detected_mode && (
              <span className='text-xs text-amber-600 dark:text-amber-400'>
                {ts('modeManual')}
              </span>
            )}
          </div>

          <div className='grid gap-3 md:grid-cols-[2fr_1fr_1fr_1fr]'>
            <Input
              label={ts('installDir')}
              className='font-mono'
              value={installDir}
              onChange={(e) => {
                setInstallDir(e.target.value);
                markDirty();
              }}
            />
            <Input
              type='number'
              label={ts('hazelcastPort')}
              className='font-mono tabular-nums'
              value={ports.hazelcast_port || ''}
              onChange={(e) => {
                setPorts((prev) => ({
                  ...prev,
                  hazelcast_port: parsePort(e.target.value),
                }));
                markDirty();
              }}
            />
            {plan.target.role !== NodeRole.WORKER && (
              <Input
                type='number'
                label={ts('apiPort')}
                className='font-mono tabular-nums'
                value={ports.api_port || ''}
                onChange={(e) => {
                  setPorts((prev) => ({
                    ...prev,
                    api_port: parsePort(e.target.value),
                  }));
                  markDirty();
                }}
              />
            )}
            {plan.target.role === NodeRole.MASTER_WORKER && (
              <Input
                type='number'
                label={ts('workerPort')}
                className='font-mono tabular-nums'
                value={ports.worker_port || ''}
                onChange={(e) => {
                  setPorts((prev) => ({
                    ...prev,
                    worker_port: parsePort(e.target.value),
                  }));
                  markDirty();
                }}
              />
            )}
          </div>
          <JavaHomePicker
            hostId={Number(hostId) || null}
            value={javaHome}
            preferredJavaHome={
              plan.detected_mode === 'register'
                ? plan.target.java_home || undefined
                : undefined
            }
            onChange={({javaHome: next, isAutoPrefill}) => {
              setJavaHome(next);

              if (!isAutoPrefill) {
                markDirty();
              }
            }}
          />
          <div className='space-y-0.5 text-xs text-muted-foreground'>
            <p>{ts('installDirHint')}</p>
            <p>{ts('portsHint')}</p>
          </div>
        </section>

        {planError && (
          <ArcAlert tone='danger' title={`${ts('planFailed')}: ${planError}`} />
        )}

        <div>
          <ScalePlanView
            plan={plan}
            clusterName={clusterName}
            clusterEnvironment={clusterEnvironment}
            restartAck={restartAck}
            onRestartAckChange={setRestartAck}
            extraSteps={
              rollingRestart && plan.rolling_restart?.available
                ? ['rolling_restart']
                : []
            }
          />
          {renderRollingRestart()}
          <ProductionHosts hosts={affectedHosts} />
        </div>
      </div>
    );

  return (
    <>
    <Dialog open={open} onOpenChange={handleOpenChange}>
      <DialogContent
        className='arc-compact w-[min(94vw,920px)]!'
        title={t('cluster.addNode')}
      >
        <div className='space-y-4'>
          {renderStepIndicator()}

          <div className='max-h-[60dvh] overflow-y-auto pr-1'>
            {step === 'host' && renderHostStep()}
            {step === 'plan' && renderPlanStep()}
            {step === 'execute' && operationId !== null && (
              <ScaleOperationProgress
                clusterId={clusterId}
                clusterName={clusterName}
                clusterEnvironment={clusterEnvironment}
                operationId={operationId}
                initial={initialOperation}
                onFinished={handleFinished}
              />
            )}
          </div>

          <div className='flex items-center justify-end gap-2 border-t-[0.5px] border-border/80 pt-4'>
            {step === 'host' && (
              <>
                <Button
                  type='button'
                  variant='secondary'
                  size='sm'
                  onClick={() => handleOpenChange(false)}
                >
                  {t('common.cancel')}
                </Button>
                <Button
                  type='button'
                  size='sm'
                  onClick={() => void runPlan(false)}
                  disabled={!canGoNext}
                  loading={planLoading}
                >
                  {ts('next')}
                </Button>
              </>
            )}
            {step === 'plan' && (
              <>
                <Button
                  type='button'
                  variant='secondary'
                  size='sm'
                  onClick={() => setStep('host')}
                  disabled={planLoading || submitting}
                >
                  {ts('back')}
                </Button>
                <Button
                  type='button'
                  variant='secondary'
                  size='sm'
                  onClick={() => void runPlan(true)}
                  disabled={submitting}
                  loading={planLoading}
                >
                  <RefreshCw className='size-3.5' aria-hidden />
                  {ts('recheck')}
                </Button>
                <DisabledReasonTooltip
                  reason={
                    plan && !plan.can_submit ? ts('cannotSubmit') : undefined
                  }
                >
                  <Button
                    type='button'
                    size='sm'
                    onClick={handleSubmit}
                    disabled={!canSubmit}
                    loading={submitting}
                  >
                    {ts('submitScaleOut')}
                  </Button>
                </DisabledReasonTooltip>
              </>
            )}
            {step === 'execute' && (
              <Button
                type='button'
                variant='secondary'
                size='sm'
                onClick={() => handleOpenChange(false)}
              >
                {ts('close')}
              </Button>
            )}
          </div>
        </div>
      </DialogContent>
    </Dialog>
    <ScaleProdConfirmDialog
      open={prodConfirmOpen}
      onOpenChange={setProdConfirmOpen}
      clusterName={displayClusterName}
      clusterEnvironment={clusterEnvironment}
      kind='scale_out'
      count={1}
      loading={submitting}
      onConfirm={async () => {
        await executeSubmit();
        setProdConfirmOpen(false);
      }}
    />
    </>
  );
}
