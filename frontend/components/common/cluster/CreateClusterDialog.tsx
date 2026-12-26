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
  inferredEnvironment,
  HostEnvironmentSummary,
  useHostFilter,
} from '@/components/common/host/HostEnvironment';
import {
  EnvironmentPicker,
  EnvironmentBadge,
} from '@/components/common/cluster/ClusterEnvironment';
import {isProduction} from '@/components/common/sync/environment';
import {useAuth} from '@/hooks/use-auth';
import {ConfigChecks, RegistrationHint, type CheckRow} from './ConfigChecks';
import {useState, useEffect, useRef} from 'react';
import {useRouter} from 'next/navigation';
import {useTranslations} from 'next-intl';
import {Button} from '@/components/arc/button/button';
import {Checkbox} from '@/components/arc/checkbox/checkbox';
import {Dialog, DialogContent} from '@/components/arc/dialog/dialog';
import {EmptyState} from '@/components/arc/empty-state/empty-state';
import {Input} from '@/components/arc/input/input';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {Skeleton} from '@/components/arc/skeleton/skeleton';
import {Alert} from '@/components/arc/alert/alert';
import {JavaHomePicker} from '@/components/common/java/JavaHomePicker';
import {Textarea} from '@/components/ui/textarea';
import {
  HelpPopover,
  DirtyCloseDialog,
  NeutralChip,
  SoftChip,
  TruncatedText,
  useBeforeUnload,
} from '@/components/common/layout';
import {ChevronDown, ChevronRight, Cpu, Search} from 'lucide-react';
import {
  AnimatedServerIcon as Server,
  AnimatedSlidersHorizontalIcon as SlidersHorizontal,
} from '@/components/icons/animated';
import {toast} from '@/lib/toast';
import services from '@/lib/services';
import {loadSelectableHosts} from './host-selection';
import {DeploymentMode, CreateClusterRequest} from '@/lib/services/cluster/types';
import {HostInfo, AgentStatus} from '@/lib/services/host/types';
import {DiscoveredProcess} from '@/lib/services/discovery/discovery.service';
import {
  INITIAL_K8S_ADOPT_FORM,
  K8sAdoptClusterSection,
  type K8sAdoptFormErrors,
  type K8sAdoptFormState,
} from './K8sAdoptClusterSection';

type RegisterInfraTarget = 'bare_metal' | 'kubernetes';

interface CreateClusterDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onSuccess: () => void;
  initialInfraTarget?: RegisterInfraTarget;
  initialK8sHostId?: number;
  initialK8sNamespace?: string;
}

export function CreateClusterDialog({open, onOpenChange, onSuccess, initialInfraTarget, initialK8sHostId, initialK8sNamespace}: CreateClusterDialogProps) {
  const t = useTranslations();
  const {user} = useAuth();
  const isAdmin = Boolean(user?.is_admin);
  const router = useRouter();
  const [loading, setLoading] = useState(false);
  const [loadingHosts, setLoadingHosts] = useState(false);
  const [infraTarget, setInfraTarget] =
    useState<RegisterInfraTarget>('bare_metal');
  const [k8sForm, setK8sForm] = useState<K8sAdoptFormState>(() => ({
    ...INITIAL_K8S_ADOPT_FORM,
  }));
  const [k8sChecks, setK8sChecks] = useState<CheckRow[]>([]);
  const [k8sErrors, setK8sErrors] = useState<K8sAdoptFormErrors>({});

  const [name, setName] = useState('');
  const [manualEnvironment, setEnvironment] = useState<string>();
  const [description, setDescription] = useState('');
  const [deploymentMode, setDeploymentMode] = useState<DeploymentMode>(DeploymentMode.HYBRID);
  const [version, setVersion] = useState('');

  const [availableHosts, setAvailableHosts] = useState<HostInfo[]>([]);
  const [selectedHostIds, setSelectedHostIds] = useState<Set<number>>(new Set());
  const hostFilter = useHostFilter();
  const filteredHosts = availableHosts.filter(hostFilter.matches);
  const selectedHosts = availableHosts.filter((host) =>
    selectedHostIds.has(host.id),
  );
  const environment =
    manualEnvironment ??
    (infraTarget === 'kubernetes'
      ? k8sForm.hostEnvironment || ''
      : selectedHosts.length === selectedHostIds.size
        ? inferredEnvironment(selectedHosts)
        : '');
  const [discoveryLoading, setDiscoveryLoading] = useState(false);
  const [discoveredProcessesByHost, setDiscoveredProcessesByHost] = useState<
    Map<number, DiscoveredProcess[]>
  >(new Map());
  const [selectedProcesses, setSelectedProcesses] = useState<Set<string>>(new Set());
  const [failedHostCount, setFailedHostCount] = useState(0);
  const [hasDiscovered, setHasDiscovered] = useState(false);
  const [javaHomesByKey, setJavaHomesByKey] = useState<Record<string, string>>({});

  const [showAdvanced, setShowAdvanced] = useState(false);
  const [autoStartProxy, setAutoStartProxy] = useState(true);
  const [proxyPort, setProxyPort] = useState<number>(18080);
  const [proxyJvmOpts, setProxyJvmOpts] = useState<string>('-Xms128m -Xmx512m');
  const [proxyJvmPreset, setProxyJvmPreset] = useState<string>('512m');

  const [formErrors, setFormErrors] = useState<{name?: string; version?: string; nodes?: string}>({});
  const [dirtyCloseOpen, setDirtyCloseOpen] = useState(false);
  const nodesSectionRef = useRef<HTMLDivElement>(null);
  const nameInputRef = useRef<HTMLInputElement>(null);
  const versionInputRef = useRef<HTMLInputElement>(null);

  const dirty = Boolean(environment) || (
    infraTarget === 'kubernetes'
      ? k8sForm.name.trim().length > 0 ||
        k8sForm.description.trim().length > 0 ||
        k8sForm.external_base_url.trim().length > 0 ||
        k8sForm.master_service_name.trim().length > 0 ||
        k8sForm.cluster_service_name.trim().length > 0 ||
        k8sForm.master_workload_name.trim().length > 0 ||
        k8sForm.hybrid_workload_name.trim().length > 0
      : name.trim().length > 0 ||
        description.trim().length > 0 ||
        version.trim().length > 0 ||
        selectedHostIds.size > 0 ||
        selectedProcesses.size > 0);
  useBeforeUnload(open && dirty);

  useEffect(() => {
    if (open) {
      loadAvailableHosts();
      if (initialInfraTarget) {
        setInfraTarget(initialInfraTarget);
      }
      if (initialK8sHostId || initialK8sNamespace?.trim()) {
        setK8sForm((prev) => ({
          ...prev,
          host_id: initialK8sHostId ?? prev.host_id,
          namespace: initialK8sNamespace?.trim() || prev.namespace,
        }));
      }
    }
  }, [open, initialInfraTarget, initialK8sHostId, initialK8sNamespace]);

  const loadAvailableHosts = async () => {
    setLoadingHosts(true);
    try {
      const result = await loadSelectableHosts({
        agent_status: AgentStatus.INSTALLED,
      });

      if (result.success && result.data) {
        setAvailableHosts(result.data.hosts || []);
      } else {
        setAvailableHosts([]);
      }
    } finally {
      setLoadingHosts(false);
    }
  };

  const resetForm = () => {
    setInfraTarget('bare_metal');
    setK8sForm({...INITIAL_K8S_ADOPT_FORM});
    setK8sChecks([]);
    setK8sErrors({});
    setName('');
    setEnvironment(undefined);
    hostFilter.reset();
    setDescription('');
    setDeploymentMode(DeploymentMode.HYBRID);
    setVersion('');
    setSelectedHostIds(new Set());
    setDiscoveredProcessesByHost(new Map());
    setSelectedProcesses(new Set());
    setFailedHostCount(0);
    setHasDiscovered(false);
    setJavaHomesByKey({});
    setFormErrors({});
    setShowAdvanced(false);
    setAutoStartProxy(true);
    setProxyPort(18080);
    setProxyJvmOpts('-Xms128m -Xmx512m');
    setProxyJvmPreset('512m');
  };

  const toggleHostSelection = (hostId: number) => {
    const newSelected = new Set(selectedHostIds);
    if (newSelected.has(hostId)) {
      newSelected.delete(hostId);
      const newProcesses = new Map(discoveredProcessesByHost);
      newProcesses.delete(hostId);
      setDiscoveredProcessesByHost(newProcesses);
      const prefix = `${hostId}-`;
      setSelectedProcesses((prev) => {
        const next = new Set<string>();
        prev.forEach((key) => {
          if (!key.startsWith(prefix)) {
            next.add(key);
          }
        });
        return next;
      });
      setJavaHomesByKey((prev) =>
        Object.fromEntries(
          Object.entries(prev).filter(([key]) => !key.startsWith(prefix)),
        ),
      );
    } else {
      newSelected.add(hostId);
    }
    setSelectedHostIds(newSelected);
  };

  const selectAllHosts = () => {
    setSelectedHostIds(
      new Set([...selectedHostIds, ...filteredHosts.map((h) => h.id)]),
    );
  };

  const deselectAllHosts = () => {
    setSelectedHostIds(new Set());
    setDiscoveredProcessesByHost(new Map());
    setSelectedProcesses(new Set());
    setFailedHostCount(0);
    setHasDiscovered(false);
  };

  const handleDiscoverProcesses = async () => {
    if (selectedHostIds.size === 0) {
      return;
    }

    setDiscoveryLoading(true);
    setDiscoveredProcessesByHost(new Map());
    setSelectedProcesses(new Set());
    setFailedHostCount(0);

    const newProcessesByHost = new Map<number, DiscoveredProcess[]>();
    let totalProcesses = 0;
    let failedHosts = 0;

    try {
      const hostIds = Array.from(selectedHostIds);
      const results = await Promise.allSettled(
        hostIds.map((hostId) => services.discovery.discoverProcesses(hostId))
      );

      results.forEach((result, index) => {
        const hostId = hostIds[index];
        if (result.status === 'fulfilled' && result.value.success && result.value.processes) {
          newProcessesByHost.set(hostId, result.value.processes);
          totalProcesses += result.value.processes.length;
        } else {
          failedHosts++;
        }
      });

      setDiscoveredProcessesByHost(newProcessesByHost);
      setFailedHostCount(failedHosts);
      setHasDiscovered(true);

      if (totalProcesses > 0) {
        const allKeys = new Set<string>();
        newProcessesByHost.forEach((procs, hId) => {
          procs.forEach((p) => allKeys.add(getProcessKey(hId, p)));
        });
        setSelectedProcesses(allKeys);
        setFormErrors((prev) => ({...prev, nodes: undefined}));
        const seeded: Record<string, string> = {};
        newProcessesByHost.forEach((procs, hId) => {
          procs.forEach((proc) => {
            const key = getProcessKey(hId, proc);
            if (proc.java_home) {
              seeded[key] = proc.java_home;
            }
          });
        });
        setJavaHomesByKey(seeded);

        const allProcesses = Array.from(newProcessesByHost.values()).flat();
        autoDetectDeploymentMode(allProcesses);
      }
    } catch (err) {
      toast.error(
        err instanceof Error && err.message
          ? err.message
          : t('discovery.discoverError'),
      );
    } finally {
      setDiscoveryLoading(false);
    }
  };

  const autoDetectDeploymentMode = (processes: DiscoveredProcess[]) => {
    const hasMaster = processes.some((p) => p.role === 'master');
    const hasWorker = processes.some((p) => p.role === 'worker');
    const hasHybrid = processes.some((p) => p.role === 'hybrid');

    if (hasMaster || hasWorker) {
      setDeploymentMode(DeploymentMode.SEPARATED);
    } else if (hasHybrid) {
      setDeploymentMode(DeploymentMode.HYBRID);
    }

    const processWithVersion = processes.find((p) => p.version && p.version !== 'unknown');
    if (processWithVersion) {
      setVersion(processWithVersion.version);
      setFormErrors((prev) => ({...prev, version: undefined}));
    }
  };

  const toggleProcessSelection = (processKey: string) => {
    const newSelected = new Set(selectedProcesses);
    if (newSelected.has(processKey)) {
      newSelected.delete(processKey);
    } else {
      newSelected.add(processKey);
    }
    setSelectedProcesses(newSelected);
    setFormErrors((prev) => ({...prev, nodes: undefined}));
  };

  const selectAllProcesses = () => {
    const allKeys = new Set<string>();
    discoveredProcessesByHost.forEach((procs, hId) => {
      procs.forEach((p) => allKeys.add(getProcessKey(hId, p)));
    });
    setSelectedProcesses(allKeys);
    setFormErrors((prev) => ({...prev, nodes: undefined}));
  };

  const deselectAllProcesses = () => {
    setSelectedProcesses(new Set());
  };

  const toggleHostProcesses = (hostId: number) => {
    const hostProcs = discoveredProcessesByHost.get(hostId) || [];
    const hostKeys = hostProcs.map((p) => getProcessKey(hostId, p));
    const allSelected = hostKeys.every((k) => selectedProcesses.has(k));
    const next = new Set(selectedProcesses);
    if (allSelected) {
      hostKeys.forEach((k) => next.delete(k));
    } else {
      hostKeys.forEach((k) => next.add(k));
    }
    setSelectedProcesses(next);
    setFormErrors((prev) => ({...prev, nodes: undefined}));
  };

  const parseProcessKey = (key: string) => {
    const parts = key.split('-');
    const hostId = parseInt(parts[0], 10);
    const pid = parseInt(parts[1], 10);
    const installDir = parts.slice(2).join('-');
    return {hostId, pid, installDir};
  };

  const getSelectedProcessesWithHost = () => {
    const result: Array<{
      hostId: number;
      pid: number;
      role: string;
      installDir: string;
      hazelcastPort: number;
      apiPort: number;
      clusterName?: string;
      processKey: string;
      javaHome?: string;
    }> = [];

    selectedProcesses.forEach((key) => {
      const {hostId, pid, installDir} = parseProcessKey(key);
      const processes = discoveredProcessesByHost.get(hostId);
      if (processes) {
        const proc = processes.find((p) => p.pid === pid && p.install_dir === installDir);
        if (proc) {
          result.push({
            hostId,
            pid: proc.pid,
            role: proc.role,
            installDir: proc.install_dir,
            hazelcastPort: proc.hazelcast_port || 0,
            apiPort: proc.api_port || 0,
            clusterName: proc.cluster_name,
            processKey: key,
            javaHome: javaHomesByKey[key] || proc.java_home || '',
          });
        }
      }
    });

    return result;
  };

  const validateForm = (selectedCount: number) => {
    const errors: {name?: string; version?: string; nodes?: string} = {};
    if (!name.trim()) {
      errors.name = t('cluster.nameRequired');
    }
    if (!version.trim()) {
      errors.version = t('cluster.versionRequired');
    }
    if (selectedCount === 0) {
      errors.nodes = t('cluster.selectAtLeastOneNode');
    } else if (deploymentMode === DeploymentMode.SEPARATED) {
      const selectedInfo = getSelectedProcessesWithHost();
      const hasMaster = selectedInfo.some((p) => p.role === 'master');
      const hasWorker = selectedInfo.some((p) => p.role === 'worker');
      if (!hasMaster || !hasWorker) {
        errors.nodes = t('cluster.separatedRequiresMasterAndWorker');
      }
    }
    return errors;
  };

  const handleSubmit = async () => {
    if (!isAdmin && isProduction({environment})) {
      toast.error(t('workbenchStudio.onlyAdminCanSetProd'));
      return;
    }
    if (infraTarget === 'kubernetes') {
      const nextErrors: K8sAdoptFormErrors = {};
      if (!k8sForm.host_id) {
        nextErrors.host = t('cluster.k8s.hostRequired');
      }
      if (!k8sForm.namespace.trim()) {
        nextErrors.namespace = t('cluster.k8s.namespaceRequired');
      }
      if (!k8sForm.name.trim()) {
        nextErrors.name = t('cluster.nameRequired');
      }
      const needsExternalUrl =
        k8sForm.access_mode === 'external' &&
        k8sForm.master_node_port <= 0 &&
        Boolean(k8sForm.master_service_type) &&
        k8sForm.master_service_type !== 'NodePort';
      if (needsExternalUrl && !k8sForm.external_base_url.trim()) {
        nextErrors.external_base_url = t('cluster.k8s.adoptExternalUrlRequired');
      }
      setK8sErrors(nextErrors);
      if (
        nextErrors.host ||
        nextErrors.namespace ||
        nextErrors.name ||
        nextErrors.external_base_url
      ) {
        return;
      }

      setLoading(true);
      try {
        const isHybridAdopt = k8sForm.deployment_mode === 'hybrid';
        const payload: Record<string, unknown> = {
          name: k8sForm.name.trim(),
          environment,
          description: k8sForm.description.trim() || undefined,
          host_id: k8sForm.host_id,
          namespace: k8sForm.namespace.trim(),
          management_source: 'adopted',
          deployment_mode: k8sForm.deployment_mode,
          access_mode: k8sForm.access_mode || 'in_cluster',
          master_service_name: k8sForm.master_service_name.trim(),
          cluster_service_name: k8sForm.cluster_service_name.trim(),
          configmap_name: k8sForm.configmap_name.trim(),
          label_selector: k8sForm.label_selector.trim(),
          master_http_port: k8sForm.master_http_port,
          hazelcast_port: k8sForm.hazelcast_port,
        };
        if (k8sForm.metrics_port > 0) {
          payload.metrics_port = k8sForm.metrics_port;
        }
        if (k8sForm.worker_metrics_port > 0) {
          payload.worker_metrics_port = k8sForm.worker_metrics_port;
        }
        if (k8sForm.metrics_path.trim()) {
          payload.metrics_path = k8sForm.metrics_path.trim();
        }
        if (isHybridAdopt) {
          payload.hybrid_workload_name = k8sForm.hybrid_workload_name.trim();
          if (k8sForm.hybrid_replicas > 0) {
            payload.hybrid_replicas = k8sForm.hybrid_replicas;
          }
          if (k8sForm.master_workload_kind) {
            payload.master_workload_kind = k8sForm.master_workload_kind;
          }
        } else {
          payload.master_workload_name = k8sForm.master_workload_name.trim();
          payload.worker_workload_name = k8sForm.worker_workload_name.trim();
          if (k8sForm.master_replicas > 0) {
            payload.master_replicas = k8sForm.master_replicas;
          }
          if (k8sForm.worker_replicas > 0) {
            payload.worker_replicas = k8sForm.worker_replicas;
          }
          if (k8sForm.master_workload_kind) {
            payload.master_workload_kind = k8sForm.master_workload_kind;
          }
          if (k8sForm.worker_workload_kind) {
            payload.worker_workload_kind = k8sForm.worker_workload_kind;
          }
        }
        if (k8sForm.version.trim()) {
          payload.version = k8sForm.version.trim();
        }
        if (k8sForm.external_base_url.trim()) {
          payload.external_base_url = k8sForm.external_base_url.trim();
        }
        if (k8sForm.master_node_port > 0) {
          payload.master_node_port = k8sForm.master_node_port;
        }
        if (k8sForm.image.trim()) {
          payload.image = k8sForm.image.trim();
        }
        const created = (await services.cluster.createKubernetesCluster(
          payload,
        )) as
          | {
              cluster?: {id?: number};
              proxy_status?: {
                healthy?: boolean;
                message?: string;
                pod_events?: string[];
              };
            }
          | undefined;
        const proxyStatus = created?.proxy_status;
        if (proxyStatus && !proxyStatus.healthy) {
          const events = (proxyStatus.pod_events || []).slice(0, 3).join(' · ');
          toast.warning(
            `${t('cluster.k8s.proxyUnhealthy')}: ${proxyStatus.message || ''}${events ? ` · ${events}` : ''}`,
          );
        } else {
          toast.success(t('cluster.createSuccess'));
        }
        resetForm();
        onSuccess();
      } catch (err) {
        toast.error(
          err instanceof Error ? err.message : t('cluster.createError'),
        );
      } finally {
        setLoading(false);
      }
      return;
    }

    const selectedProcessInfo = getSelectedProcessesWithHost();
    const errors = validateForm(selectedProcessInfo.length);
    setFormErrors(errors);
    if (errors.nodes || errors.name || errors.version) {
      if (errors.nodes) {
        nodesSectionRef.current?.scrollIntoView({block: 'start'});
      } else if (errors.name) {
        nameInputRef.current?.focus();
      } else {
        versionInputRef.current?.focus();
      }
      return;
    }

    setLoading(true);
    try {
      const nodeMap = new Map<
        string,
        {
          hostId: number;
          installDir: string;
          role: string;
          pids: number[];
          hazelcastPort: number;
          apiPort: number;
          clusterName?: string;
          javaHome?: string;
        }
      >();

      selectedProcessInfo.forEach((proc) => {
        const nodeKey = `${proc.hostId}-${proc.installDir}-${proc.role}`;
        const existing = nodeMap.get(nodeKey);
        if (existing) {
          existing.pids.push(proc.pid);
          if (proc.hazelcastPort > 0) {
            existing.hazelcastPort = proc.hazelcastPort;
          }
          if (proc.apiPort > 0) {
            existing.apiPort = proc.apiPort;
          }
          if (!existing.clusterName && proc.clusterName) {
            existing.clusterName = proc.clusterName;
          }
          if (!existing.javaHome && proc.javaHome) {
            existing.javaHome = proc.javaHome;
          }
        } else {
          nodeMap.set(nodeKey, {
            hostId: proc.hostId,
            installDir: proc.installDir,
            role: proc.role,
            pids: [proc.pid],
            hazelcastPort: proc.hazelcastPort,
            apiPort: proc.apiPort,
            clusterName: proc.clusterName,
            javaHome: proc.javaHome,
          });
        }
      });

      const nodes = Array.from(nodeMap.values()).map((node) => ({
        host_id: node.hostId,
        install_dir: node.installDir,
        role: node.role,
        pid: node.pids[0] || undefined,
        hazelcast_port: node.hazelcastPort > 0 ? node.hazelcastPort : undefined,
        api_port: node.apiPort > 0 ? node.apiPort : undefined,
        cluster_name: node.clusterName,
        java_home: node.javaHome || undefined,
      }));

      const effectivePort = Number(proxyPort) > 0 ? Number(proxyPort) : 18080;
      const effectiveJvmOpts = proxyJvmOpts.trim() || '-Xms128m -Xmx512m';

      const data: CreateClusterRequest = {
        name: name.trim(),
        environment,
        description: description.trim() || undefined,
        deployment_mode: deploymentMode,
        version: version.trim() || undefined,
        install_dir: selectedProcessInfo[0]?.installDir || undefined,
        config: {
          stx_java_proxy: {
            port: effectivePort,
            jvm_opts: effectiveJvmOpts,
            auto_start: autoStartProxy,
          },
          ports: {
            java_proxy_port: effectivePort,
          },
        },
        nodes: nodes.length > 0 ? nodes : undefined,
      };

      const result = await services.cluster.createClusterSafe(data);

      if (result.success) {
        toast.success(t('cluster.createSuccess'));
        if (result.data?.id) {
          const createdClusterId = result.data.id;
          const targetNode =
            selectedProcessInfo.find((p) => p.role === 'master' || p.role === 'hybrid') ||
            selectedProcessInfo[0];
          if (targetNode) {
            services.config
              .initClusterConfigsSafe(createdClusterId, targetNode.hostId, targetNode.installDir)
              .catch(() => {});
          }

          if (autoStartProxy) {
            services.cluster.startStxJavaProxySafe(createdClusterId).catch(() => {});
          }
        }
        resetForm();
        onSuccess();
        if (result.data?.id && selectedProcessInfo.length > 0) {
          router.push(`/clusters/${result.data.id}?tab=configs`);
        }
      } else {
        toast.error(result.error || t('cluster.createError'));
      }
    } finally {
      setLoading(false);
    }
  };

  const handleClose = (nextOpen: boolean) => {
    if (!nextOpen) {
      if (loading) {
        return;
      }
      if (dirty) {
        setDirtyCloseOpen(true);
        return;
      }
      resetForm();
    }
    onOpenChange(nextOpen);
  };

  const discardAndClose = () => {
    setDirtyCloseOpen(false);
    resetForm();
    onOpenChange(false);
  };

  const getProcessKey = (hostId: number, proc: DiscoveredProcess) =>
    `${hostId}-${proc.pid}-${proc.install_dir}`;

  const getHostName = (hostId: number) => {
    const host = availableHosts.find((h) => h.id === hostId);
    return host ? `${host.name} (${host.ip_address})` : `Host ${hostId}`;
  };

  const processChecks = (hostId: number, proc: DiscoveredProcess): CheckRow => ({
    label: `${getHostName(hostId)} · ${proc.role} · PID ${proc.pid}`,
    role: proc.role,
    checks: proc.config_checks,
  });

  const totalDiscoveredProcesses = Array.from(
    discoveredProcessesByHost.values(),
  ).reduce((sum, list) => sum + list.length, 0);

  return (
    <>
      <Dialog open={open} onOpenChange={handleClose}>
      <DialogContent
        className='arc-compact w-[min(94vw,860px)]!'
        title={t('cluster.registerCluster')}
        bodyClassName='flex flex-col'
      >
        <div className='flex min-h-0 flex-col gap-4'>
          <div className='flex flex-wrap items-center justify-between gap-2 border-b-[0.5px] border-border/80 pb-3'>
            <span className='text-xs font-medium text-foreground'>
              {t('cluster.k8s.targetEnvironment')}
            </span>
            <SegmentedControl
              label={t('cluster.k8s.targetEnvironment')}
              value={infraTarget}
              onValueChange={(value) => {
                setInfraTarget(value as RegisterInfraTarget);
                setFormErrors({});
                setK8sErrors({});
              }}
              options={[
                {value: 'bare_metal', label: t('host.types.bareMetal')},
                {value: 'kubernetes', label: t('host.types.kubernetes')},
              ]}
            />
          </div>

          <div className='min-h-0 max-h-[64dvh] space-y-5 overflow-y-auto pr-1 sm:scroll-pt-14'>
            <EnvironmentPicker
              value={environment}
              onChange={setEnvironment}
              allowProduction={isAdmin}
            />
            {!isAdmin && isProduction({environment}) ? (
              <Alert
                tone='warning'
                title={t('workbenchStudio.onlyAdminCanSetProd')}
              />
            ) : null}
            {infraTarget === 'kubernetes' ? (
              <K8sAdoptClusterSection
                environment={environment}
                active={open && infraTarget === 'kubernetes'}
                form={k8sForm}
                errors={k8sErrors}
                initialHostId={initialK8sHostId}
                initialNamespace={initialK8sNamespace}
                onChange={setK8sForm}
                onCheckRowsChange={setK8sChecks}
                onClearError={(field) =>
                  setK8sErrors((prev) => ({...prev, [field]: undefined}))
                }
                onNavigateToHosts={() => {
                  resetForm();
                  onOpenChange(false);
                  router.push('/hosts');
                }}
              />
            ) : (
              <>
            <section ref={nodesSectionRef} className='space-y-3'>
              <div className='flex flex-wrap items-center justify-between gap-1'>
                <span className='text-sm font-medium text-foreground'>
                  {t('discovery.missedNodesReminderTitle')}
                </span>
                {availableHosts.length > 1 && (
                  <div className='flex items-center gap-1'>
                    <Button
                      type='button'
                      variant='ghost'
                      size='sm'
                      onClick={selectAllHosts}
                    >
                      {t('discovery.selectAllHosts')}
                    </Button>
                    <Button
                      type='button'
                      variant='ghost'
                      size='sm'
                      onClick={deselectAllHosts}
                    >
                      {t('discovery.deselectAllHosts')}
                    </Button>
                  </div>
                )}
              </div>

              <p className='text-sm text-muted-foreground'>
                {t('discovery.missedNodesReminderDesc')}
              </p>

              {hostFilter.control}
              <HostEnvironmentSummary hosts={selectedHosts} environment={environment} />
              {formErrors.nodes ? (
                <Alert tone='danger' title={formErrors.nodes} />
              ) : null}

              {loadingHosts ? (
                <Skeleton lines={4} label={t('common.loading')} />
              ) : availableHosts.length === 0 ? (
                <EmptyState
                  icon={<Server className='size-5' aria-hidden />}
                  title={t('cluster.noAvailableHosts')}
                  description={t('cluster.noAvailableHostsDesc')}
                  className='py-6'
                  action={
                    <Button
                      type='button'
                      variant='secondary'
                      size='sm'
                      onClick={() => {
                        resetForm();
                        onOpenChange(false);
                        router.push('/hosts');
                      }}
                    >
                      {t('cluster.goToHostsManagement')}
                    </Button>
                  }
                />
              ) : (
                <div className='space-y-2'>
                  <div className='max-h-[200px] divide-y-[0.5px] divide-border/80 overflow-y-auto rounded-md border border-border/80'>
                    {!filteredHosts.length ? hostFilter.empty : null}
                    {filteredHosts.map((host) => {
                      const isSelected = selectedHostIds.has(host.id);
                      return (
                        <div
                          key={host.id}
                          className={`flex cursor-pointer items-center gap-3 p-2 transition-colors hover:bg-muted/50 ${
                            isSelected ? 'bg-primary/10' : ''
                          }`}
                          onClick={() => toggleHostSelection(host.id)}
                        >
                          <Checkbox
                            checked={isSelected}
                            onCheckedChange={() => toggleHostSelection(host.id)}
                            onClick={(e) => e.stopPropagation()}
                            aria-label={host.name}
                          />
                          <Server className='h-4 w-4 text-muted-foreground' />
                          <span className='min-w-0 font-medium [overflow-wrap:anywhere]'>{host.name}</span>
                          <EnvironmentBadge environment={host.environment} />
                          {host.ip_address && (
                            <span className='min-w-0 font-mono text-sm text-muted-foreground tabular-nums [overflow-wrap:anywhere]'>
                              ({host.ip_address})
                            </span>
                          )}
                        </div>
                      );
                    })}
                  </div>
                  <Button
                    type='button'
                    variant='secondary'
                    size='sm'
                    onClick={handleDiscoverProcesses}
                    disabled={selectedHostIds.size === 0 || discoveryLoading}
                    loading={discoveryLoading}
                    className='w-full'
                  >
                    <Search className='size-3.5' aria-hidden />
                    {t('discovery.discoverProcessesOnHosts', {
                      count: selectedHostIds.size,
                    })}
                  </Button>
                </div>
              )}

              {failedHostCount > 0 ? (
                <Alert
                  tone='warning'
                  title={t('discovery.someHostsFailed', {count: failedHostCount})}
                />
              ) : null}

              {hasDiscovered &&
              !discoveryLoading &&
              totalDiscoveredProcesses === 0 &&
              failedHostCount === 0 ? (
                <Alert tone='info' title={t('discovery.noProcessesFound')} />
              ) : null}

              {totalDiscoveredProcesses > 0 && (
                <div className='space-y-2'>
                  <div className='flex flex-wrap items-center justify-between gap-1'>
                    <span className='text-sm font-medium text-foreground'>
                      {t('discovery.discoveredProcesses')}
                    </span>
                    {totalDiscoveredProcesses > 1 && (
                      <div className='flex items-center gap-1'>
                        <Button
                          type='button'
                          variant='ghost'
                          size='sm'
                          onClick={selectAllProcesses}
                        >
                          {t('discovery.selectAllProcesses')}
                        </Button>
                        <Button
                          type='button'
                          variant='ghost'
                          size='sm'
                          onClick={deselectAllProcesses}
                        >
                          {t('discovery.deselectAllProcesses')}
                        </Button>
                      </div>
                    )}
                  </div>
                  <div className='rounded-md border border-border/80'>
                    {Array.from(discoveredProcessesByHost.entries()).map(
                      ([hostId, processes]) => (
                        <div key={hostId} className='border-b last:border-b-0'>
                          <div className='sm:sticky sm:top-0 sm:z-10 flex flex-wrap items-center justify-between gap-1 bg-muted px-3 py-2'>
                            <div className='flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1'>
                              <Server className='h-4 w-4 shrink-0 text-muted-foreground' />
                              <span className='min-w-0 text-sm font-medium [overflow-wrap:anywhere]'>
                                {getHostName(hostId)}
                              </span>
                              <span className='text-xs text-muted-foreground tabular-nums'>
                                ({processes.length} {t('discovery.processes')})
                              </span>
                            </div>
                            {discoveredProcessesByHost.size > 1 && processes.length > 1 && (
                              <Button
                                type='button'
                                variant='ghost'
                                size='sm'
                                onClick={(e) => {
                                  e.stopPropagation();
                                  toggleHostProcesses(hostId);
                                }}
                              >
                                {t('discovery.selectAllOnHost')}
                              </Button>
                            )}
                          </div>
                          <div className='divide-y-[0.5px] divide-border/80'>
                            {processes.map((proc) => {
                              const key = getProcessKey(hostId, proc);
                              const isSelected = selectedProcesses.has(key);
                              return (
                                <div
                                  key={key}
                                  className={`flex cursor-pointer items-start gap-3 p-3 transition-colors hover:bg-muted/50 ${
                                    isSelected ? 'bg-primary/10' : ''
                                  }`}
                                  onClick={() => toggleProcessSelection(key)}
                                >
                                  <Checkbox
                                    checked={isSelected}
                                    onCheckedChange={() => toggleProcessSelection(key)}
                                    onClick={(e) => e.stopPropagation()}
                                    aria-label={`${getHostName(hostId)} PID ${proc.pid}`}
                                  />
                                  <Cpu className='mt-1 hidden h-4 w-4 shrink-0 text-muted-foreground sm:block' />
                                  <div className='min-w-0 flex-1'>
                                    <div className='flex flex-wrap items-center gap-2'>
                                      <span className='whitespace-nowrap font-medium tabular-nums'>
                                        PID: {proc.pid}
                                      </span>
                                      <SoftChip
                                        tone={
                                          proc.role === 'master'
                                            ? 'blue'
                                            : proc.role === 'worker'
                                              ? 'emerald'
                                              : 'muted'
                                        }
                                      >
                                        {proc.role}
                                      </SoftChip>
                                      {proc.version &&
                                        proc.version !== 'unknown' && (
                                          <NeutralChip className='font-mono tabular-nums'>
                                            v{proc.version}
                                          </NeutralChip>
                                        )}
                                      <ConfigChecks rows={[processChecks(hostId, proc)]} />
                                    </div>
                                    <TruncatedText
                                      text={proc.install_dir}
                                      mode='path'
                                      mono
                                      copyable
                                      className='mt-1 text-xs text-muted-foreground'
                                    />
                                    <div className='mt-1 flex flex-wrap items-center gap-3 font-mono text-xs text-muted-foreground tabular-nums'>
                                      {proc.hazelcast_port > 0 && (
                                        <span>
                                          Hazelcast: {proc.hazelcast_port}
                                        </span>
                                      )}
                                      {proc.role !== 'worker' &&
                                        proc.api_port > 0 && (
                                          <span>API: {proc.api_port}</span>
                                        )}
                                    </div>
                                    {isSelected && (
                                      <div
                                        className='mt-2'
                                        onClick={(e) => e.stopPropagation()}
                                      >
                                        <JavaHomePicker
                                          hostId={hostId}
                                          seatunnelVersion={version}
                                          value={
                                            javaHomesByKey[key] ||
                                            proc.java_home ||
                                            ''
                                          }
                                          preferredJavaHome={proc.java_home}
                                          onChange={({javaHome}) =>
                                            setJavaHomesByKey((prev) => ({
                                              ...prev,
                                              [key]: javaHome,
                                            }))
                                          }
                                        />
                                      </div>
                                    )}
                                  </div>
                                </div>
                              );
                            })}
                          </div>
                        </div>
                      ),
                    )}
                  </div>
                  <p className='text-xs text-muted-foreground tabular-nums'>
                    {t('discovery.selectedCount', {
                      count: selectedProcesses.size,
                    })}
                  </p>
                </div>
              )}
            </section>

            <section className='space-y-4 border-t-[0.5px] border-border/80 pt-4'>
              <Input
                ref={nameInputRef}
                id='name'
                label={t('cluster.name')}
                required
                value={name}
                onChange={(e) => {
                  setName(e.target.value);
                  setFormErrors((prev) => ({...prev, name: undefined}));
                }}
                placeholder={t('cluster.namePlaceholder')}
                error={formErrors.name}
              />

              <div className='space-y-1.5'>
                <label
                  htmlFor='description'
                  className='block text-xs font-medium text-foreground'
                >
                  {t('cluster.descriptionLabel')}
                </label>
                <Textarea
                  id='description'
                  value={description}
                  onChange={(e) => setDescription(e.target.value)}
                  placeholder={t('cluster.descriptionPlaceholder')}
                  rows={2}
                />
              </div>

              <div className='space-y-2'>
                <span className='block text-xs font-medium text-foreground'>
                  {t('cluster.deploymentMode')}{' '}
                  <span className='text-destructive'>*</span>
                </span>
                <SegmentedControl
                  label={t('cluster.deploymentMode')}
                  value={deploymentMode}
                  onValueChange={(value) =>
                    setDeploymentMode(value as DeploymentMode)
                  }
                  options={[
                    {
                      value: DeploymentMode.HYBRID,
                      label: t('cluster.modes.hybrid'),
                    },
                    {
                      value: DeploymentMode.SEPARATED,
                      label: t('cluster.modes.separated'),
                    },
                  ]}
                />
                <p className='text-xs text-muted-foreground'>
                  {deploymentMode === DeploymentMode.HYBRID
                    ? t('cluster.hybridDescription')
                    : t('cluster.separatedDescription')}
                </p>
              </div>

              <Input
                ref={versionInputRef}
                id='version'
                label={t('cluster.version')}
                required
                value={version}
                onChange={(e) => {
                  setVersion(e.target.value);
                  setFormErrors((prev) => ({...prev, version: undefined}));
                }}
                placeholder={t('cluster.versionPlaceholder')}
                className='font-mono tabular-nums'
                error={formErrors.version}
              />

              <div className='border-t-[0.5px] border-border/80 pt-3'>
                <button
                  type='button'
                  className='flex w-full items-center justify-between py-1.5 text-left text-xs font-medium text-foreground hover:text-primary'
                  onClick={() => setShowAdvanced(!showAdvanced)}
                  aria-expanded={showAdvanced}
                >
                  <div className='flex items-center gap-2'>
                    <SlidersHorizontal className='h-3.5 w-3.5 text-muted-foreground' />
                    <span>{t('cluster.advancedSettings')}</span>
                    <span className='font-mono text-[10px] text-muted-foreground'>
                      (STX Java Proxy)
                    </span>
                  </div>
                  {showAdvanced ? (
                    <ChevronDown className='h-3.5 w-3.5 text-muted-foreground' />
                  ) : (
                    <ChevronRight className='h-3.5 w-3.5 text-muted-foreground' />
                  )}
                </button>

                <div
                  className={`grid transition-all duration-200 ease-[cubic-bezier(0.22,1,0.36,1)] ${
                    showAdvanced
                      ? 'grid-rows-[1fr] opacity-100'
                      : 'grid-rows-[0fr] opacity-0'
                  }`}
                >
                  <div
                    className={
                      showAdvanced ? 'overflow-visible' : 'overflow-hidden'
                    }
                  >
                    <div className='space-y-4 pt-3'>
                      <div className='space-y-2'>
                        <div className='flex items-center gap-2'>
                          <span className='text-xs font-semibold text-foreground'>
                            {t('cluster.stxJavaProxy.title')}
                          </span>
                          <HelpPopover
                            label={t('cluster.stxJavaProxy.title')}
                            content={t('cluster.stxJavaProxyDesc')}
                            data-testid='register-cluster-java-proxy-hint'
                          />
                          <NeutralChip>
                            {t('cluster.wizard.modeBadgeProduction')}
                          </NeutralChip>
                        </div>
                        <div className='pt-1'>
                          <Checkbox
                            id='auto-start-proxy'
                            checked={autoStartProxy}
                            onCheckedChange={(checked) =>
                              setAutoStartProxy(checked === true)
                            }
                            label={t('cluster.autoStartProxy')}
                            description={t('cluster.autoStartProxyHelp')}
                          />
                        </div>
                      </div>

                      <Input
                        id='proxy-port'
                        type='number'
                        label={t('cluster.proxyPort')}
                        description={t('cluster.proxyPortHelp')}
                        value={proxyPort}
                        onChange={(e) =>
                          setProxyPort(parseInt(e.target.value, 10) || 0)
                        }
                        min={1024}
                        max={65535}
                        placeholder={t('cluster.proxyPortPlaceholder') || '18080'}
                        className='font-mono tabular-nums'
                      />

                      <div className='space-y-2'>
                        <span className='block text-xs font-medium text-foreground'>
                          {t('cluster.stxJavaProxy.presetLabel')}
                        </span>
                        <SegmentedControl
                          label={t('cluster.stxJavaProxy.presetLabel')}
                          value={proxyJvmPreset}
                          onValueChange={(value) => {
                            setProxyJvmPreset(value);
                            const presetOpts: Record<string, string> = {
                              '512m': '-Xms128m -Xmx512m',
                              '1024m': '-Xms256m -Xmx1024m',
                              '2048m': '-Xms512m -Xmx2048m',
                            };
                            if (presetOpts[value]) {
                              setProxyJvmOpts(presetOpts[value]);
                            }
                          }}
                          options={[
                            {value: '512m', label: '512M'},
                            {value: '1024m', label: '1024M'},
                            {value: '2048m', label: '2048M'},
                            {
                              value: 'custom',
                              label: t('cluster.stxJavaProxy.presetCustom'),
                            },
                          ]}
                        />
                        <Input
                          id='proxy-jvm-opts'
                          label={t('cluster.proxyJvmOpts')}
                          value={proxyJvmOpts}
                          onChange={(e) => {
                            setProxyJvmOpts(e.target.value);
                            setProxyJvmPreset('custom');
                          }}
                          placeholder='-Xms128m -Xmx512m'
                          className='font-mono text-xs'
                        />
                      </div>
                    </div>
                  </div>
                </div>
              </div>
            </section>
              </>
            )}
          </div>

          <div className='flex flex-wrap items-center justify-end gap-2 border-t-[0.5px] border-border/80 pt-4'>
            <RegistrationHint
              kubernetes={infraTarget === 'kubernetes'}
              rows={infraTarget === 'kubernetes' ? k8sChecks :
                Array.from(discoveredProcessesByHost).flatMap(([hostId, processes]) =>
                  processes.filter(proc => selectedProcesses.has(getProcessKey(hostId, proc)))
                    .map(proc => processChecks(hostId, proc)),
                )}
            />
            <div className='flex shrink-0 items-center gap-2'>
              <Button
                type='button'
                variant='secondary'
                size='sm'
                onClick={() => handleClose(false)}
                disabled={loading}
              >
                {t('common.cancel')}
              </Button>
              <Button
                type='button'
                size='sm'
                onClick={handleSubmit}
                loading={loading}
              >
                {t('cluster.registerCluster')}
              </Button>
            </div>
          </div>
        </div>
      </DialogContent>
    </Dialog>
    <DirtyCloseDialog
      open={dirtyCloseOpen}
      onDiscard={discardAndClose}
      onKeepEditing={() => setDirtyCloseOpen(false)}
    />
    </>
  );
}
