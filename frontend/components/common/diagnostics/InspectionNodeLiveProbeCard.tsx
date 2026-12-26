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

import {useCallback, useEffect, useMemo, useRef, useState} from 'react';
import {Activity, Loader2} from 'lucide-react';
import {useTranslations} from 'next-intl';
import {isK8sInfra} from '@/lib/infra';
import services from '@/lib/services';
import {cn} from '@/lib/utils';
import {toast} from '@/lib/toast';
import type {
  DiagnosticsInspectionFinding,
  DiagnosticsResourceCode,
  DiagnosticsTask,
} from '@/lib/services/diagnostics';
import {Button} from '@/components/arc/button/button';
import {Checkbox} from '@/components/arc/checkbox/checkbox';
import {Select} from '@/components/arc/select/select';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {ConfirmDialog} from '@/components/common/layout/ConfirmDialog';
import {isProduction} from '@/components/common/sync/environment';
import {DiagnosticsTaskArtifacts} from './DiagnosticsTaskArtifacts';
import {formatStwRiskResourceLabels} from './diagnostics-env-utils';

type LiveProbeCode = Extract<
  DiagnosticsResourceCode,
  'thread_cpu' | 'gc_stat' | 'vm_info'
>;

type ProbeTargetOption = {
  key: string;
  label: string;
  nodeId?: number;
  podName?: string;
  fromFinding: boolean;
};

export type InspectionNodeLiveProbeCardProps = {
  clusterId: number;
  clusterEnvironment?: string;
  findings: DiagnosticsInspectionFinding[];
  autoOpen?: boolean;
  className?: string;
};

function isTaskTerminal(status?: string): boolean {
  return (
    status === 'succeeded' || status === 'failed' || status === 'cancelled'
  );
}

export function InspectionNodeLiveProbeCard({
  clusterId,
  clusterEnvironment,
  findings,
  autoOpen = false,
  className,
}: InspectionNodeLiveProbeCardProps) {
  const t = useTranslations('diagnosticsCenter.live');
  const ti = useTranslations('diagnosticsCenter.inspections');
  const tasksT = useTranslations('diagnosticsCenter.tasks');
  const tp = useTranslations('diagnosticsCenter.live.probe');
  const commonT = useTranslations('common');
  const [expanded, setExpanded] = useState(autoOpen);
  const [probeCode, setProbeCode] = useState<LiveProbeCode>('thread_cpu');
  const [withThreadDump, setWithThreadDump] = useState(false);
  const [selectedTargetKey, setSelectedTargetKey] = useState('');
  const [clusterTargets, setClusterTargets] = useState<ProbeTargetOption[]>([]);
  const [fetchedClusterEnv, setFetchedClusterEnv] = useState('');
  const [fetchedClusterName, setFetchedClusterName] = useState('');
  const [isKubernetes, setIsKubernetes] = useState(false);
  const [running, setRunning] = useState(false);
  const [confirmOpen, setConfirmOpen] = useState(false);
  const [prodStwAck, setProdStwAck] = useState(false);
  const [probeTask, setProbeTask] = useState<DiagnosticsTask | null>(null);
  const pollRef = useRef<ReturnType<typeof setInterval> | null>(null);
  const effectiveEnvironment = clusterEnvironment || fetchedClusterEnv;
  const isProdTarget = isProduction({environment: effectiveEnvironment});

  useEffect(() => {
    setExpanded(autoOpen);
    setProbeTask(null);
    setSelectedTargetKey('');
  }, [autoOpen, clusterId]);

  useEffect(() => {
    if (!expanded || !clusterId) {
      return;
    }
    const getClusterSafe = services.cluster?.getClusterSafe;
    const getStatusSafe = services.cluster?.getClusterStatusSafe;
    const getK8sPods = services.cluster?.getK8sPods;
    if (
      typeof getClusterSafe !== 'function' &&
      typeof getStatusSafe !== 'function' &&
      typeof getK8sPods !== 'function'
    ) {
      return;
    }
    let active = true;
    void Promise.all([
      typeof getClusterSafe === 'function'
        ? getClusterSafe.call(services.cluster, clusterId).catch(() => null)
        : Promise.resolve(null),
      typeof getStatusSafe === 'function'
        ? getStatusSafe.call(services.cluster, clusterId).catch(() => null)
        : Promise.resolve(null),
    ])
      .then(async ([clusterRes, statusRes]) => {
        if (!active) {
          return;
        }
        const statusData = (statusRes?.success ? statusRes.data : null) as {
          infra_type?: string;
          deployment_mode?: string;
          nodes?: Array<{
            node_id?: number;
            host_id?: number;
            host_name?: string;
            host_ip?: string;
            role?: string;
            status?: string;
            is_online?: boolean;
          }>;
        } | null;
        const clusterInfra = clusterRes?.success
          ? clusterRes.data?.infra_type
          : undefined;
        if (clusterRes?.success && clusterRes.data) {
          setFetchedClusterEnv(clusterRes.data.environment || '');
          setFetchedClusterName(clusterRes.data.name || '');
        }
        const k8s = isK8sInfra(clusterInfra || statusData?.infra_type);
        setIsKubernetes(k8s);

        if (k8s) {
          const options: ProbeTargetOption[] = [];
          const pods =
            typeof getK8sPods === 'function'
              ? await getK8sPods
                  .call(services.cluster, clusterId)
                  .catch(() => [])
              : [];
          if (!active) {
            return;
          }
          for (const pod of Array.isArray(pods) ? pods : []) {
            const podName = (pod.name || '').trim();
            if (!podName) {
              continue;
            }
            const role = (pod.role || '').trim();
            const unhealthy =
              !pod.ready ||
              (pod.phase && pod.phase.toLowerCase() !== 'running');
            const statusSuffix = unhealthy
              ? ` · ${pod.phase || 'NotReady'}`
              : '';
            options.push({
              key: `pod:${podName}`,
              label: role
                ? `${podName} (${role}${statusSuffix})`
                : `${podName}${statusSuffix}`,
              podName,
              fromFinding: false,
            });
          }
          if (options.length === 0) {
            const nodes = Array.isArray(statusData?.nodes)
              ? statusData.nodes
              : [];
            for (const node of nodes) {
              const name = (node.host_name || node.host_ip || '').trim();
              const role = (node.role || '').trim();
              if (!name) {
                continue;
              }
              options.push({
                key: `pod:${name}`,
                label: role ? `${name} (${role})` : name,
                podName: name,
                fromFinding: false,
              });
            }
          }
          setClusterTargets(options);
          return;
        }

        const nodes = Array.isArray(statusData?.nodes) ? statusData.nodes : [];
        const options: ProbeTargetOption[] = [];
        for (const node of nodes) {
          if (!node.node_id || node.node_id <= 0) {
            continue;
          }
          const name = (node.host_name || node.host_ip || '').trim();
          const role = (node.role || '').trim();
          const labelBase = name || `node-${node.node_id}`;
          const statusSuffix =
            node.status && node.status !== 'running'
              ? ` · ${node.status}`
              : '';
          options.push({
            key: `node:${node.node_id}`,
            label: role
              ? `${labelBase} (${role}${statusSuffix})`
              : `${labelBase}${statusSuffix}`,
            nodeId: node.node_id,
            fromFinding: false,
          });
        }
        setClusterTargets(options);
      })
      .catch(() => {});
    return () => {
      active = false;
    };
  }, [clusterId, expanded]);

  const targets = useMemo(() => {
    const merged = new Map<string, ProbeTargetOption>();
    for (const finding of findings) {
      if (finding.related_node_id && finding.related_node_id > 0) {
        const key = `node:${finding.related_node_id}`;
        if (!merged.has(key)) {
          const name = (
            finding.related_host_name ||
            finding.related_host_ip ||
            `node-${finding.related_node_id}`
          ).trim();
          merged.set(key, {
            key,
            label: name,
            nodeId: finding.related_node_id,
            fromFinding: true,
          });
        }
      }
    }
    for (const target of clusterTargets) {
      const existing = merged.get(target.key);
      if (existing) {
        merged.set(target.key, {...target, fromFinding: true});
      } else {
        merged.set(target.key, target);
      }
    }
    return Array.from(merged.values());
  }, [clusterTargets, findings]);

  useEffect(() => {
    if (targets.length === 0) {
      return;
    }
    if (
      !selectedTargetKey ||
      !targets.some((item) => item.key === selectedTargetKey)
    ) {
      setSelectedTargetKey(targets[0].key);
    }
  }, [selectedTargetKey, targets]);

  useEffect(() => {
    return () => {
      if (pollRef.current) {
        clearInterval(pollRef.current);
        pollRef.current = null;
      }
    };
  }, []);

  const pollProbeTask = useCallback((taskId: number) => {
    if (pollRef.current) {
      clearInterval(pollRef.current);
      pollRef.current = null;
    }
    const tick = async () => {
      const getTaskSafe = services.diagnostics?.getTaskSafe;
      if (typeof getTaskSafe !== 'function') {
        return;
      }
      const res = await getTaskSafe.call(services.diagnostics, taskId);
      if (!res.success || !res.data) {
        return;
      }
      setProbeTask(res.data);
      if (isTaskTerminal(res.data.status)) {
        if (pollRef.current) {
          clearInterval(pollRef.current);
          pollRef.current = null;
        }
      }
    };
    pollRef.current = setInterval(() => {
      void tick();
    }, 1500);
  }, []);

  const executeProbe = useCallback(
    async (confirmed: boolean) => {
      const target = targets.find((item) => item.key === selectedTargetKey);
      if (!target || !clusterId) {
        return;
      }
      const runResourceSafe = services.diagnostics?.runResourceSafe;
      if (typeof runResourceSafe !== 'function') {
        return;
      }
      setConfirmOpen(false);
      setRunning(true);
      try {
        const payload = {
          cluster_id: clusterId,
          node_scope: 'custom' as const,
          ...(isKubernetes && target.podName
            ? {pod_names: [target.podName]}
            : target.nodeId
              ? {selected_node_ids: [target.nodeId]}
              : {}),
          ...(probeCode === 'thread_cpu'
            ? {
                duration_seconds: 2,
                top: 20,
                sort_by: 'cpu_percent' as const,
                with_thread_dump: withThreadDump,
              }
            : probeCode === 'gc_stat'
              ? {interval_ms: 1000, count: 5}
              : {include_system_properties: false}),
        };
        const res = await runResourceSafe.call(
          services.diagnostics,
          probeCode,
          payload,
          confirmed ? {confirmed: true} : undefined,
        );
        if (!res.success || !res.data) {
          toast.error(res.error || tp('startError'));
          return;
        }
        setProbeTask(res.data);
        if (!isTaskTerminal(res.data.status)) {
          pollProbeTask(res.data.id);
        }
      } finally {
        setRunning(false);
      }
    },
    [
      clusterId,
      isKubernetes,
      pollProbeTask,
      probeCode,
      selectedTargetKey,
      targets,
      tp,
      withThreadDump,
    ],
  );

  const handleRunClick = () => {
    if (probeCode === 'thread_cpu' && withThreadDump) {
      setProdStwAck(false);
      setConfirmOpen(true);
      return;
    }
    void executeProbe(false);
  };

  if (!expanded) {
    return (
      <section className={cn('border-t-[0.5px] border-border/80 pt-4', className)}>
        <Button
          type='button'
          variant='secondary'
          size='sm'
          onClick={() => setExpanded(true)}
          data-testid='inspection-live-probe-expand'
        >
          <Activity className='mr-1.5 size-3.5' />
          {tp('expand')}
        </Button>
      </section>
    );
  }

  const probeInProgress =
    running || (probeTask !== null && !isTaskTerminal(probeTask.status));

  return (
    <section
      className={cn(
        'space-y-3 border-t-[0.5px] border-border/80 pt-5',
        className,
      )}
      data-testid='inspection-live-probe-panel'
    >
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <h3 className='text-sm font-medium text-foreground'>{tp('title')}</h3>
      </div>

      {targets.length === 0 ? (
        <p className='text-xs text-muted-foreground'>{tp('noTargets')}</p>
      ) : (
        <div className='space-y-3'>
          <div className='flex flex-wrap items-end gap-3'>
            <div className='min-w-52 flex-1'>
              <Select
                label={tp('targetLabel')}
                placeholder={tp('targetPlaceholder')}
                value={selectedTargetKey}
                onValueChange={setSelectedTargetKey}
                disabled={probeInProgress}
                options={targets.map((item) => ({
                  value: item.key,
                  label: item.label,
                }))}
                data-testid='inspection-live-probe-target'
              />
            </div>
            <div>
              <SegmentedControl
                label={tp('probeTypeLabel')}
                value={probeCode}
                onValueChange={(next) => setProbeCode(next as LiveProbeCode)}
                disabled={probeInProgress}
                options={[
                  {
                    value: 'thread_cpu',
                    label: t('resources.thread_cpu.title'),
                  },
                  {value: 'gc_stat', label: t('resources.gc_stat.title')},
                  {value: 'vm_info', label: t('resources.vm_info.title')},
                ]}
              />
            </div>
            <Button
              type='button'
              size='sm'
              onClick={handleRunClick}
              disabled={probeInProgress || !selectedTargetKey}
              data-testid='inspection-live-probe-run'
            >
              {probeInProgress ? (
                <Loader2 className='mr-1.5 size-3.5 animate-spin' />
              ) : (
                <Activity className='mr-1.5 size-3.5' />
              )}
              {tp('run')}
            </Button>
          </div>

          {probeCode === 'thread_cpu' ? (
            <Checkbox
              label={t('withThreadDump')}
              description={t('withThreadDumpHint')}
              checked={withThreadDump}
              onCheckedChange={(checked) => setWithThreadDump(checked === true)}
              disabled={probeInProgress}
            />
          ) : null}
        </div>
      )}

      {probeTask ? (
        <div className='space-y-2 pt-1'>
          {!isTaskTerminal(probeTask.status) ? (
            <p className='flex items-center gap-1.5 text-xs text-muted-foreground'>
              <Loader2 className='size-3.5 animate-spin' />
              {tp('running')}
            </p>
          ) : probeTask.status === 'failed' ? (
            <p className='text-xs text-destructive'>
              {probeTask.failure_reason || tp('startError')}
            </p>
          ) : (
            <DiagnosticsTaskArtifacts taskId={probeTask.id} />
          )}
        </div>
      ) : null}

      <ConfirmDialog
        open={confirmOpen}
        onOpenChange={(next) => {
          setConfirmOpen(next);
          if (!next) {
            setProdStwAck(false);
          }
        }}
        title={isProdTarget ? ti('prodStwConfirmTitle') : tp('confirmDumpTitle')}
        description={
          isProdTarget
            ? ti('prodStwConfirmDesc', {
                cluster: fetchedClusterName || `#${clusterId}`,
                resources: formatStwRiskResourceLabels(['thread_dump'], {
                  thread_dump: tasksT('includeThreadDump'),
                  jvm_dump: tasksT('includeJVMDump'),
                }),
              })
            : tp('confirmDumpDesc')
        }
        cancelLabel={commonT('cancel')}
        confirmLabel={tp('confirmDumpAction')}
        confirmVariant={isProdTarget ? 'danger' : 'primary'}
        disabled={isProdTarget && !prodStwAck}
        dialogTestId='live-probe-stw-confirm-dialog'
        confirmTestId='live-probe-stw-confirm-action'
        onConfirm={() => executeProbe(true)}
      >
        {isProdTarget ? (
          <Checkbox
            id='live-probe-prod-stw-ack'
            label={ti('prodStwAckLabel')}
            checked={prodStwAck}
            onCheckedChange={(checked) => setProdStwAck(checked === true)}
            data-testid='live-probe-prod-stw-ack-checkbox'
          />
        ) : null}
      </ConfirmDialog>
    </section>
  );
}
