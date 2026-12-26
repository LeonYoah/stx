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
  ProductionHosts,
} from '@/components/common/host/HostEnvironment';
import {normalizeEnvironment} from './ClusterEnvironment';
import {isProduction} from '@/components/common/sync/environment';
import type {HostInfo} from '@/lib/services/host/types';
import React, {useState, useCallback, useEffect, useMemo, useRef} from 'react';
import {useTranslations} from 'next-intl';
import {Dialog, DialogContent} from '@/components/arc/dialog/dialog';
import {Button} from '@/components/arc/button/button';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {
  ConfirmDialog,
  DirtyCloseDialog,
  NeutralChip,
  useBeforeUnload,
} from '@/components/common/layout';
import {DisabledReasonTooltip} from '@/components/common/DisabledReasonTooltip';
import {motion, useReducedMotion} from 'motion/react';
import {ChevronLeft, ChevronRight, PlayCircle} from 'lucide-react';
import {AnimatedLayersIcon as Layers, AnimatedXIcon as X} from '@/components/icons/animated';
import {toast} from '@/lib/toast';
import services from '@/lib/services';
import {loadSelectableHosts} from './host-selection';
import {usePackages} from '@/hooks/use-installer';
import {
  buildSeatunnelInstallDir,
  isSeatunnelVersionAtLeast,
  nextEventChannelEnabled,
  resolveSeatunnelVersion,
  resolveSeatunnelVersionCapabilities,
  supportsSeatunnelEventChannel,
} from '@/lib/seatunnel-version';
import {isLoopbackCallbackUrl} from '@/lib/backend-base-url';
import {mapCheckpointNamespaceToImap} from '@/lib/runtime-storage-namespace';
import {isValidClusterCode} from '@/lib/cluster-code';
import {HostType, HostStatus} from '@/lib/services/host/types';
import {DeploymentMode, NodeRole} from '@/lib/services/cluster/types';
import {
  heapNextDisabledKey,
  validateHeapSizeMB,
} from '@/lib/services/installer/heap';

import {
  WIZARD_STEPS,
  HostWithRole,
  HostPrecheckResult,
  DeployStepItem,
  ClusterDeployConfig,
  defaultClusterDeployConfig,
} from './wizard/types';
import {ClusterWizardStepper} from './wizard/ClusterWizardStepper';
import {ClusterBasicStep} from './wizard/ClusterBasicStep';
import {ClusterHostsStep} from './wizard/ClusterHostsStep';
import {ClusterConfigStep} from './wizard/ClusterConfigStep';
import {ClusterPrecheckStep} from './wizard/ClusterPrecheckStep';
import {ClusterPluginsStep} from './wizard/ClusterPluginsStep';
import {ClusterDeployStep} from './wizard/ClusterDeployStep';
import {ClusterCompleteStep} from './wizard/ClusterCompleteStep';
import {
  INITIAL_K8S_WIZARD_FORM,
  K8S_WIZARD_STEPS,
  type K8sWizardFormState,
} from './wizard/types';
import {
  K8sBasicContent,
  K8sConfigContent,
  K8sPrecheckContent,
  buildK8sCreatePayload,
} from './wizard/K8sWizardSteps';
import {K8sResourcesStep} from './wizard/K8sResourcesStep';
import {parseNodeSelectorPairs} from '@/components/common/k8s/k8s-node-scheduling-utils';
import {
  bareMetalPrecheckSignature,
  buildDeployMemberAddresses,
  buildDeployNodes,
  completedInstallKey,
  deploymentConfigSignature,
  isInactiveUninstalledNode,
  needsStopBeforeReinstall,
  precheckPortsForHost,
} from './wizard/deploy-plan';

type DeployInfraTarget = 'bare_metal' | 'kubernetes';

const INITIAL_K8S_WIZARD_STATE: K8sWizardFormState = {
  ...INITIAL_K8S_WIZARD_FORM,
  environment: 'dev',
};

export interface ClusterDeployWizardProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onComplete?: (clusterId: number) => void;
}

export function ClusterDeployWizard({
  open,
  onOpenChange,
  onComplete,
}: ClusterDeployWizardProps) {
  const t = useTranslations();
  const reducedMotion = useReducedMotion() ?? false;
  const [infraTarget, setInfraTarget] =
    useState<DeployInfraTarget>('bare_metal');
  const [k8sForm, setK8sForm] = useState<K8sWizardFormState>(
    INITIAL_K8S_WIZARD_STATE,
  );
  const [k8sDeploying, setK8sDeploying] = useState(false);
  const [selectedK8sHost, setSelectedK8sHost] = useState<HostInfo | null>(null);
  const [currentStepIndex, setCurrentStepIndex] = useState(0);
  const prevStepRef = useRef(0);
  const stepDirection = currentStepIndex < prevStepRef.current ? 'back' : 'forward';
  useEffect(() => {
    prevStepRef.current = currentStepIndex;
  }, [currentStepIndex]);
  const [manualEnvironment, setManualEnvironment] = useState<string>();
  const [productionDeploy, setProductionDeploy] = useState<
    'initial' | 'retry' | null
  >(null);
  const [rawConfig, setConfig] = useState<ClusterDeployConfig>(
    defaultClusterDeployConfig,
  );
  const [hostsWithRole, setHostsWithRole] = useState<HostWithRole[]>([]);
  const config = useMemo(
    () => ({
      ...rawConfig,
      environment:
        normalizeEnvironment(manualEnvironment) ||
        inferredEnvironment(
          hostsWithRole.filter((h) => h.selected).map((h) => h.host),
        ) ||
        'dev',
    }),
    [manualEnvironment, rawConfig, hostsWithRole],
  );
  const [loadingHosts, setLoadingHosts] = useState(false);
  const [deploying, setDeploying] = useState(false);
  const [deployProgress, setDeployProgress] = useState(0);
  const [deployStatus, setDeployStatus] = useState<
    'idle' | 'running' | 'success' | 'failed'
  >('idle');
  const [deployError, setDeployError] = useState<string | null>(null);
  const [deployWarnings, setDeployWarnings] = useState<string[]>([]);
  const [createdClusterId, setCreatedClusterId] = useState<number | null>(null);
  const savedEnvironment = useRef<string | undefined>(undefined);
  const completedInstallKeysRef = useRef<Set<string>>(new Set());

  const [deployCancelOpen, setDeployCancelOpen] = useState(false);
  const [dirtyCloseOpen, setDirtyCloseOpen] = useState(false);

  const [deploySteps, setDeploySteps] = useState<DeployStepItem[]>([]);

  const {
    packages,
    loading: packagesLoading,
    refresh: refreshPackages,
  } = usePackages();

  const [precheckResults, setPrecheckResults] = useState<HostPrecheckResult[]>(
    [],
  );
  const [precheckRunning, setPrecheckRunning] = useState(false);
  const [precheckResultSignature, setPrecheckResultSignature] = useState('');
  const precheckRunIdRef = useRef(0);
  const invalidatePrecheck = useCallback(() => {
    precheckRunIdRef.current += 1;
    setPrecheckResults([]);
    setPrecheckRunning(false);
    setPrecheckResultSignature('');
  }, []);
  const [k8sPrecheckPassed, setK8sPrecheckPassed] = useState<boolean | null>(null);
  useEffect(() => {
    setK8sPrecheckPassed(null);
  }, [
    k8sForm.host_id,
    k8sForm.namespace,
    k8sForm.cluster_code,
    k8sForm.name,
    k8sForm.deployment_mode,
    k8sForm.master_memory,
    k8sForm.worker_memory,
    k8sForm.hybrid_memory,
    k8sForm.master_heap_mb,
    k8sForm.worker_heap_mb,
    k8sForm.hybrid_heap_mb,
    k8sForm.image,
    k8sForm.image_pull_strategy,
    k8sForm.image_pull_secrets,
    k8sForm.service_account,
    k8sForm.event_report_enabled,
    k8sForm.stx_callback_url,
  ]);

  const loadHosts = useCallback(async () => {
    setLoadingHosts(true);
    try {
      const result = await loadSelectableHosts();
      if (result.success && result.data) {
        const availableHosts = (result.data.hosts || []).filter(
          (h) =>
            h.host_type === HostType.BARE_METAL &&
            h.status === HostStatus.CONNECTED,
        );
        setHostsWithRole(
          availableHosts.map((host) => ({
            host,
            selected: false,
            roles:
              config.deploymentMode === DeploymentMode.HYBRID
                ? [NodeRole.MASTER_WORKER]
                : [NodeRole.WORKER],
          })),
        );
      }
    } catch (err) {
      console.error('Failed to load hosts:', err);
    } finally {
      setLoadingHosts(false);
    }
  }, [config.deploymentMode]);

  useEffect(() => {
    if (open) {
      loadHosts();
      void refreshPackages();
    }
  }, [open, loadHosts, refreshPackages]);

  const wizardSteps = infraTarget === 'kubernetes' ? K8S_WIZARD_STEPS : WIZARD_STEPS;
  const currentStep = wizardSteps[currentStepIndex];

  const selectedHosts = useMemo(
    () => hostsWithRole.filter((h) => h.selected),
    [hostsWithRole],
  );

  const deployNodes = useMemo(
    () => buildDeployNodes(selectedHosts, config.deploymentMode),
    [config.deploymentMode, selectedHosts],
  );
  const deployMembers = useMemo(
    () => buildDeployMemberAddresses(deployNodes, config.deploymentMode),
    [deployNodes, config.deploymentMode],
  );
  const deploymentSignature = useMemo(
    () => deploymentConfigSignature(config, deployMembers),
    [config, deployMembers],
  );

  const localPackages = useMemo(
    () => packages?.local_packages || [],
    [packages?.local_packages],
  );

  const resolvedDefaultVersion = useMemo(
    () => resolveSeatunnelVersion(packages),
    [packages],
  );
  const versionCapabilities = useMemo(
    () => resolveSeatunnelVersionCapabilities(packages, config.version),
    [packages, config.version],
  );
  const httpServiceSupported = Boolean(
    versionCapabilities?.supports_http_service,
  );
  const precheckPortConfig = useMemo(
    () => ({
      deploymentMode: config.deploymentMode,
      clusterPort: config.clusterPort,
      workerPort: config.workerPort,
      javaProxyPort: config.javaProxyPort,
      httpPort: config.httpPort,
    }),
    [
      config.deploymentMode,
      config.clusterPort,
      config.workerPort,
      config.javaProxyPort,
      config.httpPort,
    ],
  );
  const precheckSignature = useMemo(
    () =>
      bareMetalPrecheckSignature(
        selectedHosts,
        {
          ...precheckPortConfig,
          version: config.version,
          installDir: config.installDir,
        },
        httpServiceSupported && config.runtime.enable_http,
      ),
    [
      selectedHosts,
      precheckPortConfig,
      config.version,
      config.installDir,
      httpServiceSupported,
      config.runtime.enable_http,
    ],
  );
  useEffect(() => {
    invalidatePrecheck();
  }, [precheckSignature, invalidatePrecheck]);
  const eventChannelSupported = Boolean(
    versionCapabilities?.supports_event_channel,
  );
  const eventChannelUserSet = useRef(false);
  const k8sEventChannelUserSet = useRef(false);
  const httpServiceUserSet = useRef(false);
  const deployAbortRef = useRef(false);
  const activeInstallHostIdRef = useRef<number | null>(null);

  useEffect(() => {
    const trimmed = k8sForm.version.trim();
    if (!trimmed) {
      return;
    }
    const supported = supportsSeatunnelEventChannel(trimmed);
    const defaultOn = isSeatunnelVersionAtLeast(trimmed, '3.0.0');
    setK8sForm((prev) => {
      const nextEnabled = supported
        ? defaultOn
          ? nextEventChannelEnabled(
              true,
              prev.event_report_enabled,
              k8sEventChannelUserSet.current,
            )
          : k8sEventChannelUserSet.current
            ? prev.event_report_enabled
            : false
        : false;
      if (nextEnabled === prev.event_report_enabled) {
        return prev;
      }
      return {...prev, event_report_enabled: nextEnabled};
    });
  }, [k8sForm.version]);
  const versionUserTouchedRef = useRef(false);

  useEffect(() => {
    if (!open || !resolvedDefaultVersion || versionUserTouchedRef.current) {
      return;
    }

    setConfig((prev) => {
      if (prev.version === resolvedDefaultVersion) {
        return prev;
      }
      const defaultTemplate = buildSeatunnelInstallDir();
      const shouldResetInstallDir =
        !prev.installDir ||
        prev.installDir === defaultTemplate ||
        prev.installDir === buildSeatunnelInstallDir(prev.version);

      return {
        ...prev,
        version: resolvedDefaultVersion,
        installDir: shouldResetInstallDir
          ? buildSeatunnelInstallDir(resolvedDefaultVersion)
          : prev.installDir,
      };
    });
  }, [open, resolvedDefaultVersion]);

  useEffect(() => {
    if (!versionCapabilities) {
      return;
    }
    setConfig((prev) => ({
      ...prev,
      runtime: {
        ...prev.runtime,
        enable_http: nextEventChannelEnabled(
          versionCapabilities.supports_http_service,
          prev.runtime.enable_http,
          httpServiceUserSet.current,
        ),
        enable_event_channel: nextEventChannelEnabled(
          versionCapabilities.supports_event_channel,
          prev.runtime.enable_event_channel,
          eventChannelUserSet.current,
        ),
        job_log_mode: versionCapabilities.supports_job_log_mode
          ? prev.runtime.job_log_mode ||
            versionCapabilities.default_job_log_mode ||
            'per_job'
          : 'mixed',
      },
    }));
  }, [versionCapabilities]);

  const setHostJavaHome = useCallback(
    (hostId: number, javaHome: string, isAutoPrefill?: boolean) => {
      setHostsWithRole((prev) =>
        prev.map((h) =>
          h.host.id === hostId
            ? {...h, javaHome, javaHomeAutoPrefilled: Boolean(isAutoPrefill)}
            : h,
        ),
      );
    },
    [],
  );

  const fillAllJavaHome = useCallback((javaHome: string) => {
    setHostsWithRole((prev) =>
      prev.map((h) =>
        h.selected ? {...h, javaHome, javaHomeAutoPrefilled: false} : h,
      ),
    );
  }, []);

  const prevVersionRef = useRef<string>('');
  useEffect(() => {
    const currentVersion = config.version.trim();
    if (!currentVersion) {
      return;
    }
    if (prevVersionRef.current && prevVersionRef.current !== currentVersion) {
      setHostsWithRole((prev) =>
        prev.map((h) =>
          h.javaHomeAutoPrefilled
            ? {...h, javaHome: '', javaHomeAutoPrefilled: false}
            : h,
        ),
      );
    }
    prevVersionRef.current = currentVersion;
  }, [config.version]);

  const runPrecheck = useCallback(async () => {
    if (selectedHosts.length === 0) {
      return;
    }

    const runId = ++precheckRunIdRef.current;
    const runSignature = precheckSignature;
    setPrecheckRunning(true);
    setPrecheckResultSignature(runSignature);

    const initialResults: HostPrecheckResult[] = selectedHosts.map((h) => ({
      hostId: h.host.id,
      hostName: h.host.name,
      loading: true,
      result: null,
      error: null,
    }));
    setPrecheckResults(initialResults);

    const promises = selectedHosts.map(async (hostWithRole) => {
      try {
        const result = await services.installer.runPrecheck(
          hostWithRole.host.id,
          {
            cluster_id: createdClusterId || undefined,
            install_dir: config.installDir,
            ports: precheckPortsForHost(
              hostWithRole.roles,
              precheckPortConfig,
              httpServiceSupported && config.runtime.enable_http,
            ),
            java_home: hostWithRole.javaHome || undefined,
            target_version: config.version || undefined,
          },
        );
        return {
          hostId: hostWithRole.host.id,
          hostName: hostWithRole.host.name,
          loading: false,
          result,
          error: null,
        };
      } catch (err) {
        return {
          hostId: hostWithRole.host.id,
          hostName: hostWithRole.host.name,
          loading: false,
          result: null,
          error: err instanceof Error ? err.message : 'Precheck failed',
        };
      }
    });

    const results = await Promise.all(promises);
    if (runId !== precheckRunIdRef.current) {
      return;
    }
    setPrecheckResults(results);
    setPrecheckRunning(false);
  }, [
    createdClusterId,
    selectedHosts,
    config.installDir,
    precheckPortConfig,
    precheckSignature,
    config.runtime.enable_http,
    config.version,
    httpServiceSupported,
  ]);

  const precheckHasRun = useMemo(() => {
    return (
      precheckResults.length > 0 &&
      !precheckRunning &&
      precheckResultSignature === precheckSignature
    );
  }, [
    precheckResults,
    precheckRunning,
    precheckResultSignature,
    precheckSignature,
  ]);

  const allPrechecksPassed = useMemo(() => {
    if (!precheckHasRun) {
      return false;
    }
    return precheckResults.every(
      (r) =>
        r.result &&
        (r.result.overall_status === 'passed' ||
          r.result.overall_status === 'warning'),
    );
  }, [precheckHasRun, precheckResults]);

  const updateConfig = useCallback(
    (updates: Partial<ClusterDeployConfig>) => {
      if (updates.environment !== undefined) {
        setManualEnvironment(updates.environment);
      }
      if (updates.version !== undefined) {
        versionUserTouchedRef.current = true;
      }
      setConfig((prev) => {
        const effectiveUpdates =
          createdClusterId !== null && updates.deploymentMode !== undefined
            ? {...updates, deploymentMode: prev.deploymentMode}
            : updates;
        const next: ClusterDeployConfig = {...prev, ...effectiveUpdates};

        if (
          effectiveUpdates.version !== undefined &&
          effectiveUpdates.version !== prev.version &&
          effectiveUpdates.installDir === undefined
        ) {
          const previousDefaultDir = buildSeatunnelInstallDir(prev.version);
          const isDefaultInstallDir =
            !prev.installDir ||
            prev.installDir === previousDefaultDir ||
            prev.installDir === buildSeatunnelInstallDir();
          if (isDefaultInstallDir) {
            next.installDir = buildSeatunnelInstallDir(effectiveUpdates.version);
          } else if (prev.version && prev.installDir.includes(prev.version)) {
            next.installDir = prev.installDir.replace(
              prev.version,
              effectiveUpdates.version,
            );
          }
        }

        return next;
      });
    },
    [createdClusterId],
  );

  const applyCheckpointToImap = useCallback(() => {
    updateConfig({
      imap: {
        storage_type: config.checkpoint.storage_type,
        namespace: mapCheckpointNamespaceToImap(config.checkpoint.namespace),
        hdfs_namenode_host: config.checkpoint.hdfs_namenode_host,
        hdfs_namenode_port: config.checkpoint.hdfs_namenode_port,
        kerberos_principal: config.checkpoint.kerberos_principal,
        kerberos_keytab_file_path: config.checkpoint.kerberos_keytab_file_path,
        hdfs_ha_enabled: config.checkpoint.hdfs_ha_enabled,
        hdfs_name_services: config.checkpoint.hdfs_name_services,
        hdfs_ha_namenodes: config.checkpoint.hdfs_ha_namenodes,
        hdfs_namenode_rpc_address_1:
          config.checkpoint.hdfs_namenode_rpc_address_1,
        hdfs_namenode_rpc_address_2:
          config.checkpoint.hdfs_namenode_rpc_address_2,
        hdfs_failover_proxy_provider:
          config.checkpoint.hdfs_failover_proxy_provider,
        storage_endpoint: config.checkpoint.storage_endpoint,
        storage_access_key: config.checkpoint.storage_access_key,
        storage_secret_key: config.checkpoint.storage_secret_key,
        storage_bucket: config.checkpoint.storage_bucket,
        hdfs_site_path: config.checkpoint.hdfs_site_path,
        disable_cache: config.checkpoint.disable_cache,
        s3_credentials_provider: config.checkpoint.s3_credentials_provider,
      },
    });
    toast.success(t('installer.runtimeStorage.applyCheckpointToImapSuccess'));
  }, [config.checkpoint, t, updateConfig]);

  const toggleHostSelection = useCallback((hostId: number) => {
    setHostsWithRole((prev) =>
      prev.map((h) => (h.host.id === hostId ? {...h, selected: !h.selected} : h)),
    );
  }, []);

  const toggleHostRole = useCallback((hostId: number, role: NodeRole) => {
    setHostsWithRole((prev) =>
      prev.map((h) => {
        if (h.host.id !== hostId) {
          return h;
        }
        const hasRole = h.roles.includes(role);
        if (hasRole && h.roles.length <= 1) {
          return h;
        }
        if (hasRole) {
          return {...h, roles: h.roles.filter((r) => r !== role)};
        }
        return {...h, roles: [...h.roles, role]};
      }),
    );
  }, []);

  const proceedBlockReason = useCallback((): string | null => {
    if (infraTarget === 'kubernetes') {
      switch (currentStep.id) {
        case 'basic':
          if (
            k8sForm.cluster_code.length > 0 &&
            !isValidClusterCode(k8sForm.cluster_code)
          ) {
            return t('cluster.clusterCodeInvalid');
          }
          if (
            k8sForm.image_pull_strategy === 'manual' &&
            k8sForm.image_pull_secrets.trim().length === 0
          ) {
            return t('cluster.k8s.pullSecretManualRequired');
          }
          return k8sForm.name.trim().length > 0 &&
            k8sForm.host_id > 0 &&
            k8sForm.namespace.trim().length > 0 &&
            k8sForm.image.trim().length > 0
            ? null
            : t('cluster.k8s.nextDisabledK8s');
        case 'hosts': {
          if (!(k8sForm.host_id > 0 && k8sForm.namespace.trim().length > 0)) {
            return t('cluster.k8s.nextDisabledK8s');
          }
          const splitScheduling =
            k8sForm.deployment_mode !== 'hybrid' &&
            k8sForm.split_node_scheduling;
          const invalidPairs = splitScheduling
            ? [
                ...parseNodeSelectorPairs(k8sForm.master_node_selector_pairs)
                  .invalid,
                ...parseNodeSelectorPairs(k8sForm.worker_node_selector_pairs)
                  .invalid,
              ]
            : parseNodeSelectorPairs(k8sForm.node_selector_pairs).invalid;
          if (invalidPairs.length > 0) {
            return t('cluster.k8s.nextDisabledNodeScheduling');
          }
          return null;
        }
        case 'config':
          if (
            k8sForm.event_report_enabled &&
            isLoopbackCallbackUrl(k8sForm.stx_callback_url)
          ) {
            return t('cluster.k8s.stxCallbackUrlLoopbackError');
          }
          return null;
        case 'precheck':
          if (k8sPrecheckPassed === null) {
            return t('cluster.k8s.precheckRunning');
          }
          return k8sPrecheckPassed ? null : t('cluster.k8s.precheckBlocked');
        case 'deploy':
          return deployStatus === 'success' ? null : '';
        case 'complete':
          return null;
        default:
          return null;
      }
    }
    const hasPluginProfileSelectionIssue = config.selectedPlugins.some(
      (pluginName) =>
        pluginName === 'jdbc' &&
        (config.selectedPluginProfiles[pluginName] || []).length === 0,
    );

    switch (currentStep.id) {
      case 'basic':
        if (
          config.clusterCode.length > 0 &&
          !isValidClusterCode(config.clusterCode)
        ) {
          return t('cluster.clusterCodeInvalid');
        }
        return config.name.trim().length > 0 && config.version.length > 0
          ? null
          : t('cluster.wizard.nextDisabledBasic');
      case 'hosts':
        if (selectedHosts.length === 0) {
          return t('cluster.wizard.nextDisabledHosts');
        }
        if (config.deploymentMode === DeploymentMode.SEPARATED) {
          const hasMaster = selectedHosts.some((h) =>
            h.roles.includes(NodeRole.MASTER),
          );
          const hasWorker = selectedHosts.some((h) =>
            h.roles.includes(NodeRole.WORKER),
          );
          return hasMaster && hasWorker
            ? null
            : t('cluster.wizard.nextDisabledRoles');
        }
        return null;
      case 'config': {
        if (
          !(
            config.version.length > 0 &&
            config.installDir.trim().length > 0 &&
            Boolean(config.checkpoint.namespace?.trim())
          )
        ) {
          return t('cluster.wizard.nextDisabledConfig');
        }
        const heapValues =
          config.deploymentMode === DeploymentMode.HYBRID
            ? [config.jvm.hybrid_heap_size]
            : [config.jvm.master_heap_size, config.jvm.worker_heap_size];
        const hostMemoryBytes = selectedHosts
          .map((h) => h.host.total_memory)
          .filter((v): v is number => typeof v === 'number' && v > 0);
        const minHostMemory =
          hostMemoryBytes.length > 0 ? Math.min(...hostMemoryBytes) : undefined;
        for (const value of heapValues) {
          const heapCode = validateHeapSizeMB(value, minHostMemory);
          if (heapCode) {
            return t(heapNextDisabledKey(heapCode));
          }
        }
        return null;
      }
      case 'precheck':
        return allPrechecksPassed
          ? null
          : t('cluster.wizard.nextDisabledPrecheck');
      case 'plugins':
        return hasPluginProfileSelectionIssue
          ? t('cluster.wizard.nextDisabledJdbc')
          : null;
      case 'deploy':
        return deployStatus === 'success' ? null : '';
      case 'complete':
        return null;
      default:
        return '';
    }
  }, [
    currentStep.id,
    config,
    selectedHosts,
    deployStatus,
    allPrechecksPassed,
    infraTarget,
    k8sForm,
    t,
    k8sPrecheckPassed,
  ]);

  const canProceed = useCallback(
    () => proceedBlockReason() === null,
    [proceedBlockReason],
  );

  const handleDeploy = useCallback(async () => {
    deployAbortRef.current = false;
    activeInstallHostIdRef.current = null;
    setDeploying(true);
    setDeployStatus('running');
    setDeployProgress(0);
    setDeployError(null);
    setDeployWarnings([]);
    setDeploySteps([]);

    const updateStep = (
      step: string,
      status: 'pending' | 'running' | 'success' | 'failed',
      message: string,
      hostName?: string,
      progress?: number,
    ) => {
      setDeploySteps((prev) => {
        const existing = prev.find(
          (s) => s.step === step && s.hostName === hostName,
        );
        if (existing) {
          return prev.map((s) =>
            s.step === step && s.hostName === hostName
              ? {...s, status, message, progress}
              : s,
          );
        }
        return [...prev, {step, status, message, hostName, progress}];
      });
    };

    const mergeWarnings = (hostLabel: string, warnings?: string[]) => {
      if (!Array.isArray(warnings) || warnings.length === 0) {
        return;
      }
      setDeployWarnings((prev) => {
        const merged = new Set(prev);
        warnings.forEach((warning) => {
          const trimmed = warning.trim();
          if (trimmed) {
            merged.add(`${hostLabel}: ${trimmed}`);
          }
        });
        return Array.from(merged);
      });
    };

    try {
      let clusterId = createdClusterId;
      const clusterConfig = {
        runtime: config.runtime,
        jvm: config.jvm,
        checkpoint: config.checkpoint,
        imap: config.imap,
        ports: {
          master_hazelcast_port: config.clusterPort,
          master_api_port: config.httpPort,
          worker_port: config.workerPort,
          java_proxy_port: config.javaProxyPort,
        },
      };

      updateStep(
        'create_cluster',
        'running',
        t('cluster.wizard.steps.creatingCluster'),
      );
      setDeployProgress(10);
      if (!clusterId) {
        const clusterResult = await services.cluster.createClusterSafe({
          name: config.name,
          cluster_code: config.clusterCode
            ? config.clusterCode.trim()
            : undefined,
          environment: config.environment,
          description: config.description || undefined,
          deployment_mode: config.deploymentMode,
          version: config.version,
          install_dir: config.installDir,
          config: clusterConfig,
        });

        if (!clusterResult.success || !clusterResult.data) {
          updateStep(
            'create_cluster',
            'failed',
            clusterResult.error || 'Failed to create cluster',
          );
          throw new Error(clusterResult.error || 'Failed to create cluster');
        }

        clusterId = clusterResult.data.id;
        setCreatedClusterId(clusterId);
        savedEnvironment.current = config.environment;
        setManualEnvironment(config.environment);
      } else {
        const updateResult = await services.cluster.updateClusterSafe(
          clusterId,
          {
            name: config.name,
            ...(config.environment !== savedEnvironment.current
              ? {environment: config.environment}
              : {}),
            description: config.description || undefined,
            version: config.version,
            install_dir: config.installDir,
            config: clusterConfig,
          },
        );
        if (updateResult.success) {
          savedEnvironment.current = config.environment;
        }
        if (!updateResult.success) {
          updateStep(
            'create_cluster',
            'failed',
            updateResult.error || 'Failed to update cluster',
          );
          throw new Error(updateResult.error || 'Failed to update cluster');
        }
      }
      updateStep(
        'create_cluster',
        'success',
        t('cluster.wizard.steps.clusterCreated'),
      );
      setDeployProgress(20);

      updateStep('add_nodes', 'running', t('cluster.wizard.steps.addingNodes'));
      const nodesResult = await services.cluster.getNodesSafe(clusterId);
      if (!nodesResult.success) {
        updateStep(
          'add_nodes',
          'failed',
          nodesResult.error || 'Failed to load cluster nodes',
        );
        throw new Error(nodesResult.error || 'Failed to load cluster nodes');
      }
      const existingNodes = [...(nodesResult.data || [])];
      const desiredNodeKeys = new Set(
        deployNodes.map(({host, role}) => `${host.id}:${role}`),
      );

      for (let i = 0; i < deployNodes.length; i++) {
        const {host, role} = deployNodes[i];
        const label =
          deployNodes.length > selectedHosts.length
            ? `${host.name} (${role})`
            : host.name;
        updateStep(
          'add_node',
          'running',
          t('cluster.wizard.steps.addingNode'),
          label,
        );
        const hostJava =
          selectedHosts.find((h) => h.host.id === host.id)?.javaHome || '';
        const nodePayload = {
          install_dir: config.installDir,
          java_home: hostJava,
          hazelcast_port:
            role === NodeRole.WORKER &&
            config.deploymentMode === DeploymentMode.SEPARATED
              ? config.workerPort
              : config.clusterPort,
          api_port:
            role === NodeRole.MASTER || role === NodeRole.MASTER_WORKER
              ? config.httpPort
              : undefined,
          worker_port:
            config.deploymentMode === DeploymentMode.SEPARATED ||
            role === NodeRole.MASTER_WORKER
              ? config.workerPort
              : undefined,
        };
        const existingNodeIndex = existingNodes.findIndex(
          (node) => node.host_id === host.id && node.role === role,
        );
        const existingNode =
          existingNodeIndex >= 0 ? existingNodes[existingNodeIndex] : undefined;
        if (existingNode) {
          const updateResult = await services.cluster.updateNodeSafe(
            clusterId,
            existingNode.id,
            nodePayload,
          );
          if (!updateResult.success) {
            updateStep(
              'add_node',
              'failed',
              updateResult.error || 'Failed to update node',
              label,
            );
            throw new Error(updateResult.error || 'Failed to update node');
          }
          if (updateResult.data && typeof updateResult.data.id === 'number') {
            existingNodes[existingNodeIndex] = updateResult.data;
          }
        } else {
          const addResult = await services.cluster.addNodeSafe(clusterId, {
            host_id: host.id,
            role,
            ...nodePayload,
          });
          if (!addResult.success) {
            updateStep(
              'add_node',
              'failed',
              addResult.error || 'Failed to add node',
              label,
            );
            throw new Error(addResult.error || 'Failed to add node');
          }
          if (addResult.data) {
            existingNodes.push(addResult.data);
          }
        }
        updateStep(
          'add_node',
          'success',
          t('cluster.wizard.steps.nodeAdded'),
          label,
        );
        setDeployProgress(20 + ((i + 1) / deployNodes.length) * 30);
      }

      for (const node of existingNodes) {
        const nodeKey = `${node.host_id}:${node.role}`;
        if (desiredNodeKeys.has(nodeKey) || !isInactiveUninstalledNode(node)) {
          continue;
        }
        const removeResult = await services.cluster.removeNodeSafe(
          clusterId,
          node.id,
        );
        if (!removeResult.success) {
          updateStep(
            'add_nodes',
            'failed',
            removeResult.error || 'Failed to remove stale node',
          );
          throw new Error(removeResult.error || 'Failed to remove stale node');
        }
      }
      updateStep('add_nodes', 'success', t('cluster.wizard.steps.nodesAdded'));

      const {masterAddresses, workerAddresses} = deployMembers;

      for (let i = 0; i < deployNodes.length; i++) {
        if (deployAbortRef.current) {
          return;
        }
        const {host, role} = deployNodes[i];
        const label =
          deployNodes.length > selectedHosts.length
            ? `${host.name} (${role})`
            : host.name;
        const hostJavaHome =
          selectedHosts.find((h) => h.host.id === host.id)?.javaHome || '';

        const installKey = completedInstallKey(
          deploymentSignature,
          host.id,
          role,
          hostJavaHome,
        );
        if (completedInstallKeysRef.current.has(installKey)) {
          updateStep(
            'install',
            'success',
            t('cluster.wizard.steps.installComplete'),
            label,
            100,
          );
          setDeployProgress(50 + ((i + 1) / deployNodes.length) * 40);
          continue;
        }

        updateStep(
          'install',
          'running',
          t('cluster.wizard.steps.startingInstall'),
          label,
          0,
        );
        const currentNode = existingNodes.find(
          (node) => node.host_id === host.id && node.role === role,
        );
        if (needsStopBeforeReinstall(currentNode) && currentNode) {
          const stopResult = await services.cluster.stopNodeSafe(
            clusterId,
            currentNode.id,
          );
          if (!stopResult.success) {
            updateStep(
              'install',
              'failed',
              stopResult.error || 'Failed to stop running node before reinstall',
              label,
            );
            throw new Error(
              `Failed to stop running node ${label}: ${stopResult.error || 'unknown error'}`,
            );
          }
        }
        activeInstallHostIdRef.current = host.id;
        const installResult = await services.installer.startInstallation(
          host.id,
          {
            cluster_id: String(clusterId),
            version: config.version,
            install_dir: config.installDir,
            java_home: hostJavaHome || undefined,
            install_mode: 'online',
            mirror: config.mirror,
            deployment_mode: config.deploymentMode,
            node_role: role,
            master_addresses: masterAddresses,
            worker_addresses: workerAddresses,
            cluster_port: config.clusterPort,
            worker_port: config.workerPort,
            http_port: config.httpPort,
            java_proxy_port: config.javaProxyPort,
            enable_http: config.runtime.enable_http,
            enable_event_channel: eventChannelSupported
              ? config.runtime.enable_event_channel
              : false,
            dynamic_slot: config.runtime.dynamic_slot,
            slot_num: config.runtime.slot_num,
            slot_allocation_strategy: config.runtime.slot_allocation_strategy,
            job_schedule_strategy: config.runtime.job_schedule_strategy,
            history_job_expire_minutes:
              config.runtime.history_job_expire_minutes,
            scheduled_deletion_enable: config.runtime.scheduled_deletion_enable,
            job_log_mode: config.runtime.job_log_mode,
            jvm: config.jvm,
            checkpoint: config.checkpoint,
            imap: config.imap,
            connector:
              config.selectedPlugins.length > 0
                ? {
                    install_connectors: true,
                    connectors: [],
                    selected_plugins: config.selectedPlugins,
                    selected_plugin_profiles: config.selectedPluginProfiles,
                  }
                : undefined,
          },
        );

        let status = installResult;

        const updateStepsFromStatus = () => {
          mergeWarnings(label, status.warnings);
          if (status.steps && status.steps.length > 0) {
            for (const step of status.steps) {
              const stepKey = `${step.step}_${host.id}_${role}`;
              const stepStatus =
                step.status === 'success'
                  ? 'success'
                  : step.status === 'failed'
                    ? 'failed'
                    : step.status === 'running'
                      ? 'running'
                      : 'pending';
              const stepMessage = step.message || step.name || step.step;
              updateStep(
                stepKey,
                stepStatus,
                stepMessage,
                label,
                step.progress || 0,
              );
            }
          }
        };

        while (status.status === 'running') {
          if (deployAbortRef.current) {
            return;
          }
          await new Promise((resolve) => setTimeout(resolve, 1000));
          if (deployAbortRef.current) {
            return;
          }
          status = await services.installer.getInstallationStatus(host.id);
          updateStepsFromStatus();

          if (!status.steps || status.steps.length === 0) {
            const stepMessage =
              status.message ||
              status.current_step ||
              t('cluster.wizard.steps.installing');
            updateStep(
              'install',
              'running',
              stepMessage,
              label,
              status.progress || 0,
            );
          }
        }

        activeInstallHostIdRef.current = null;
        updateStepsFromStatus();

        if (status.status === 'failed') {
          updateStep(
            'install',
            'failed',
            status.error || t('cluster.wizard.steps.installFailed'),
            label,
          );
          throw new Error(`Installation failed on ${label}: ${status.error}`);
        }

        updateStep(
          'install',
          'success',
          t('cluster.wizard.steps.installComplete'),
          label,
          100,
        );
        completedInstallKeysRef.current.add(installKey);
        setDeployProgress(50 + ((i + 1) / deployNodes.length) * 40);
      }

      setDeployProgress(100);
      setDeployStatus('success');
      toast.success(t('cluster.wizard.deploySuccess'));

      await new Promise((resolve) => setTimeout(resolve, 800));
      setCurrentStepIndex(wizardSteps.length - 1);
    } catch (err) {
      if (deployAbortRef.current) {
        return;
      }
      setDeployStatus('failed');
      setDeployError(err instanceof Error ? err.message : 'Deployment failed');
      toast.error(t('cluster.wizard.deployFailed'));
    } finally {
      activeInstallHostIdRef.current = null;
      setDeploying(false);
    }
  }, [
    config,
    selectedHosts,
    deployNodes,
    deployMembers,
    deploymentSignature,
    t,
    createdClusterId,
    eventChannelSupported,
    wizardSteps.length,
  ]);

  const bareMetalProductionHosts = selectedHosts
    .map((item) => item.host)
    .filter((host) => isProduction(host));
  const k8sProductionHosts = useMemo(() => {
    if (infraTarget !== 'kubernetes') {
      return [];
    }
    const targets: Array<Pick<HostInfo, 'id' | 'name' | 'environment'>> = [];
    if (selectedK8sHost && isProduction(selectedK8sHost)) {
      targets.push({
        id: selectedK8sHost.id,
        name: selectedK8sHost.name,
        environment: selectedK8sHost.environment,
      });
    } else if (isProduction({environment: k8sForm.environment})) {
      targets.push({
        id: k8sForm.host_id || 0,
        name: selectedK8sHost?.name || k8sForm.name || 'Kubernetes',
        environment: k8sForm.environment,
      });
    }
    return targets;
  }, [infraTarget, selectedK8sHost, k8sForm.environment, k8sForm.host_id, k8sForm.name]);
  const productionHosts =
    infraTarget === 'kubernetes' ? k8sProductionHosts : bareMetalProductionHosts;
  const handleNext = useCallback(() => {
    if (currentStep.id === 'plugins') {
      setCurrentStepIndex(currentStepIndex + 1);
      handleDeploy();
    } else if (currentStep.id === 'precheck' && infraTarget === 'kubernetes') {
      setCurrentStepIndex(currentStepIndex + 1);
    } else if (currentStepIndex < wizardSteps.length - 1) {
      setCurrentStepIndex(currentStepIndex + 1);
    }
  }, [currentStep.id, currentStepIndex, handleDeploy, infraTarget, wizardSteps.length]);

  const handlePrevious = useCallback(() => {
    if (
      currentStepIndex > 0 &&
      currentStep.id !== 'deploy' &&
      currentStep.id !== 'complete'
    ) {
      setCurrentStepIndex(currentStepIndex - 1);
    }
  }, [currentStepIndex, currentStep.id]);

  const hasUserInput = useMemo(() => {
    if (infraTarget === 'kubernetes') {
      return (
        k8sForm.name.trim().length > 0 ||
        Boolean(k8sForm.environmentManual) ||
        k8sForm.description.trim().length > 0
      );
    }
    return (
      config.name.trim().length > 0 ||
      manualEnvironment !== undefined ||
      config.description.trim().length > 0 ||
      selectedHosts.length > 0 ||
      config.selectedPlugins.length > 0
    );
  }, [
    infraTarget,
    k8sForm.name,
    k8sForm.environmentManual,
    k8sForm.description,
    config.name,
    manualEnvironment,
    config.description,
    selectedHosts.length,
    config.selectedPlugins.length,
  ]);
  const dirtyGuardActive =
    open &&
    hasUserInput &&
    deployStatus !== 'success' &&
    (infraTarget === 'kubernetes'
      ? !k8sDeploying && currentStep.id !== 'complete'
      : currentStep.id !== 'deploy' &&
        currentStep.id !== 'complete' &&
        !deploying);
  useBeforeUnload(dirtyGuardActive);

  const closeNow = useCallback(() => {
    setInfraTarget('bare_metal');
    k8sEventChannelUserSet.current = false;
    setK8sForm(INITIAL_K8S_WIZARD_STATE);
    setSelectedK8sHost(null);
    setK8sDeploying(false);
    versionUserTouchedRef.current = false;
    setCurrentStepIndex(0);
    setConfig(defaultClusterDeployConfig);
    setManualEnvironment(undefined);
    setProductionDeploy(null);
    setHostsWithRole([]);
    setDeployStatus('idle');
    setDeployProgress(0);
    setDeployError(null);
    setDeployWarnings([]);
    setCreatedClusterId(null);
    completedInstallKeysRef.current.clear();
    invalidatePrecheck();
    setDeployCancelOpen(false);
    setDirtyCloseOpen(false);
    onOpenChange(false);
    if (createdClusterId) {
      onComplete?.(createdClusterId);
    }
  }, [onOpenChange, createdClusterId, onComplete, invalidatePrecheck]);

  const abortDeployAndClose = useCallback(() => {
    deployAbortRef.current = true;
    const activeHostId = activeInstallHostIdRef.current;
    activeInstallHostIdRef.current = null;
    if (activeHostId !== null) {
      void services.installer.cancelInstallation(activeHostId).catch(() => {});
    }
    closeNow();
  }, [closeNow]);

  const handleK8sDeploy = useCallback(async () => {
    if (k8sDeploying) {
      return;
    }
    setK8sDeploying(true);
    setDeployStatus('running');
    setDeployError(null);
    setDeployProgress(15);
    setDeploySteps([
      {step: 'submit', message: t('cluster.k8s.deployStepSubmit'), status: 'running'},
      {step: 'workloads', message: t('cluster.k8s.deployStepWorkloads'), status: 'pending'},
      {step: 'proxy', message: t('cluster.k8s.deployStepProxy'), status: 'pending'},
    ]);
    try {
      const payload = buildK8sCreatePayload(k8sForm);
      setDeployProgress(45);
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
      setDeploySteps((prev) =>
        prev.map((step) =>
          step.step === 'submit' ? {...step, status: 'success'} : step.step === 'workloads' ? {...step, status: 'success'} : step,
        ),
      );
      setDeployProgress(80);
      const proxyStatus = created?.proxy_status;
      setDeploySteps((prev) =>
        prev.map((step) =>
          step.step === 'proxy'
            ? {...step, status: proxyStatus && !proxyStatus.healthy ? 'failed' : 'success'}
            : step,
        ),
      );
      if (proxyStatus && !proxyStatus.healthy) {
        const events = (proxyStatus.pod_events || []).slice(0, 3).join(' · ');
        setDeployWarnings([
          `${t('cluster.k8s.proxyUnhealthy')}: ${proxyStatus.message || ''}${events ? ` · ${events}` : ''}`,
        ]);
      }
      setDeployProgress(100);
      setDeployStatus('success');
      if (created?.cluster?.id) {
        setCreatedClusterId(created.cluster.id);
      }
      await new Promise((resolve) => setTimeout(resolve, 800));
      setCurrentStepIndex(wizardSteps.length - 1);
    } catch (err) {
      setDeployStatus('failed');
      setDeployError(
        err instanceof Error ? err.message : t('cluster.wizard.deployFailed'),
      );
      setDeploySteps((prev) =>
        prev.map((step) =>
          step.status === 'running' || step.status === 'pending'
            ? {...step, status: 'failed'}
            : step,
        ),
      );
    } finally {
      setK8sDeploying(false);
    }
  }, [k8sDeploying, k8sForm, t, wizardSteps.length]);

  useEffect(() => {
    if (
      infraTarget === 'kubernetes' &&
      currentStep.id === 'deploy' &&
      deployStatus === 'idle' &&
      !k8sDeploying
    ) {
      void handleK8sDeploy();
    }
  }, [infraTarget, currentStep.id, deployStatus, k8sDeploying, handleK8sDeploy]);

  const handleClose = useCallback(() => {
    if (k8sDeploying) {
      return;
    }
    if (deploying) {
      setDeployCancelOpen(true);
      return;
    }
    if (dirtyGuardActive) {
      setDirtyCloseOpen(true);
      return;
    }
    closeNow();
  }, [k8sDeploying, deploying, dirtyGuardActive, closeNow]);

  const handleComplete = useCallback(() => {
    handleClose();
  }, [handleClose]);

  const renderStepContent = () => {
    if (infraTarget === 'kubernetes') {
      const patchK8s = (partial: Partial<K8sWizardFormState>) =>
        setK8sForm((prev) => {
          const next = {...prev, ...partial};
          if (partial.environment !== undefined && !partial.environmentManual) {
            next.environment =
              normalizeEnvironment(partial.environment) || 'dev';
          }
          return next;
        });
      switch (currentStep.id) {
        case 'basic':
          return (
            <K8sBasicContent
              form={k8sForm}
              patch={patchK8s}
              onSelectedHostChange={setSelectedK8sHost}
            />
          );
        case 'hosts':
          return (
            <K8sResourcesStep
              form={k8sForm}
              onChange={(updater) => setK8sForm(updater)}
            />
          );
        case 'config':
          return (
            <K8sConfigContent
              form={k8sForm}
              patch={patchK8s}
              onEventChannelUserSet={() => {
                k8sEventChannelUserSet.current = true;
              }}
            />
          );
        case 'precheck':
          return (
            <K8sPrecheckContent
              form={k8sForm}
              onResult={(result) => setK8sPrecheckPassed(result === null ? null : result.passed)}
            />
          );
        case 'deploy':
          return (
            <ClusterDeployStep
              deployStatus={deployStatus}
              deployProgress={deployProgress}
              deployError={deployError}
              deployWarnings={deployWarnings}
              deploySteps={deploySteps}
              deploying={k8sDeploying}
              onRetry={() =>
                productionHosts.length
                  ? setProductionDeploy('retry')
                  : void handleK8sDeploy()
              }
              onBackToPlugins={() => {
                setDeployStatus('idle');
                setDeployProgress(0);
                setDeployError(null);
                setDeployWarnings([]);
                setDeploySteps([]);
                setCurrentStepIndex(3);
              }}
            />
          );
        case 'complete':
          return (
            <ClusterCompleteStep
              config={config}
              selectedHosts={selectedHosts}
              deployWarnings={deployWarnings}
              k8sForm={k8sForm}
              onClose={handleClose}
              onComplete={handleComplete}
            />
          );
        default:
          return null;
      }
    }
    switch (currentStep.id) {
      case 'basic':
        return (
          <ClusterBasicStep
            config={config}
            updateConfig={updateConfig}
            packages={packages}
            localPackages={localPackages}
            packagesLoading={packagesLoading}
            defaultVersion={resolvedDefaultVersion}
            deploymentModeLocked={createdClusterId !== null}
          />
        );
      case 'hosts':
        return (
          <ClusterHostsStep
            environment={config.environment}
            onEnvironmentChange={setManualEnvironment}
            hostsWithRole={hostsWithRole}
            loadingHosts={loadingHosts}
            deploymentMode={config.deploymentMode}
            toggleHostSelection={toggleHostSelection}
            toggleHostRole={toggleHostRole}
            selectedHosts={selectedHosts}
          />
        );
      case 'config':
        return (
          <ClusterConfigStep
            config={config}
            updateConfig={updateConfig}
            selectedHosts={selectedHosts}
            localPackages={localPackages}
            versionCapabilities={versionCapabilities}
            httpServiceSupported={httpServiceSupported}
            eventChannelSupported={eventChannelSupported}
            onEventChannelUserSet={() => {
              eventChannelUserSet.current = true;
            }}
            onHttpServiceUserSet={() => {
              httpServiceUserSet.current = true;
            }}
            applyCheckpointToImap={applyCheckpointToImap}
            setHostJavaHome={setHostJavaHome}
            fillAllJavaHome={fillAllJavaHome}
          />
        );
      case 'precheck':
        return (
          <ClusterPrecheckStep
            precheckResults={precheckResults}
            precheckRunning={precheckRunning}
            precheckHasRun={precheckHasRun}
            allPrechecksPassed={allPrechecksPassed}
            runPrecheck={runPrecheck}
            selectedHosts={selectedHosts}
            onBackToConfig={() => setCurrentStepIndex(2)}
          />
        );
      case 'plugins':
        return (
          <ClusterPluginsStep config={config} updateConfig={updateConfig} />
        );
      case 'deploy':
        return (
          <ClusterDeployStep
            deployStatus={deployStatus}
            deployProgress={deployProgress}
            deployError={deployError}
            deployWarnings={deployWarnings}
            deploySteps={deploySteps}
            deploying={deploying}
            onRetry={() =>
              productionHosts.length
                ? setProductionDeploy('retry')
                : void handleDeploy()
            }
            onBackToPlugins={() => {
              setDeployStatus('idle');
              setDeployProgress(0);
              setDeployError(null);
              setDeployWarnings([]);
              setDeploySteps([]);
              setCurrentStepIndex(4);
            }}
          />
        );
      case 'complete':
        return (
                      <ClusterCompleteStep
            config={config}
            selectedHosts={selectedHosts}
            deployWarnings={deployWarnings}
            onClose={handleClose}
            onComplete={handleComplete}
          />
        );
      default:
        return null;
    }
  };

  return (
    <>
      <Dialog
        open={open}
        onOpenChange={(nextOpen) => {
          if (!nextOpen) {
            handleClose();
          }
        }}
      >
      <DialogContent
        className='arc-compact w-[min(95vw,1040px)]! h-[86dvh]! max-h-[850px]!'
        bodyClassName='p-0! flex min-h-0 flex-1 flex-col overflow-hidden'
        title={
          <span className='flex items-center gap-2.5'>
            <Layers className='size-4 shrink-0 text-primary' aria-hidden />
            <span>{t('cluster.wizard.title')}</span>
            <NeutralChip className='font-mono tabular-nums'>
              {currentStepIndex + 1} / {wizardSteps.length}
            </NeutralChip>
          </span>
        }
        description={t(currentStep.descKey)}
      >
        {!deploying &&
          !k8sDeploying &&
          createdClusterId === null &&
          (infraTarget === 'kubernetes' ||
            (currentStep.id !== 'deploy' && currentStep.id !== 'complete')) && (
            <div className='flex shrink-0 flex-wrap items-center justify-between gap-2 border-b-[0.5px] border-border/80 px-6 py-2.5'>
              <span className='text-xs font-medium text-foreground'>
                {t('cluster.k8s.targetEnvironment')}
              </span>
              <SegmentedControl
                label={t('cluster.k8s.targetEnvironment')}
                value={infraTarget}
                onValueChange={(value) =>
                  setInfraTarget(value as DeployInfraTarget)
                }
                options={[
                  {value: 'bare_metal', label: t('host.types.bareMetal')},
                  {value: 'kubernetes', label: t('host.types.kubernetes')},
                ]}
              />
            </div>
          )}

          <>
            <ClusterWizardStepper
              steps={wizardSteps}
              currentStepIndex={currentStepIndex}
              onStepClick={(index) => setCurrentStepIndex(index)}
              deploying={deploying}
              stepErrors={{
                ...(precheckHasRun && !allPrechecksPassed
                  ? {precheck: t('cluster.wizard.precheckFailed')}
                  : {}),
                ...(deployStatus === 'failed'
                  ? {deploy: t('cluster.wizard.deployFailed')}
                  : {}),
              }}
              allComplete={currentStep.id === 'complete'}
              readOnly={
                deploying ||
                currentStep.id === 'deploy' ||
                currentStep.id === 'complete'
              }
            />

            <div className='min-h-0 flex-1 overflow-y-auto overflow-x-hidden px-6 py-4'>
              <motion.div
                key={currentStepIndex}
                className='min-h-0'
                initial={
                  reducedMotion
                    ? {opacity: 0}
                    : {opacity: 0, x: stepDirection === 'back' ? -12 : 12}
                }
                animate={{opacity: 1, x: 0}}
                transition={{
                  duration: reducedMotion ? 0 : 0.15,
                  ease: [0.22, 1, 0.36, 1],
                }}
              >
                {renderStepContent()}
              </motion.div>
            </div>

            {currentStep.id !== 'complete' && (
              <div className='flex shrink-0 items-center justify-between border-t-[0.5px] border-border/80 px-6 py-3'>
                <Button
                  type='button'
                  variant='secondary'
                  size='sm'
                  onClick={handlePrevious}
                  disabled={currentStepIndex === 0 || currentStep.id === 'deploy'}
                >
                  <ChevronLeft className='size-3.5' aria-hidden />
                  {t('common.previous')}
                </Button>

                <div className='flex items-center gap-2'>
                  <Button
                    type='button'
                    variant='ghost'
                    size='sm'
                    onClick={handleClose}
                  >
                    <X className='size-3.5' aria-hidden />
                    {t('common.cancel')}
                  </Button>

                  {currentStep.id !== 'deploy' && (
                    <DisabledReasonTooltip reason={proceedBlockReason()}>
                      <Button
                        type='button'
                        size='sm'
                        onClick={() => {
                          if (!canProceed() || deploying) {
                            return;
                          }
                          if (
                            (currentStep.id === 'plugins' ||
                              (currentStep.id === 'precheck' &&
                                infraTarget === 'kubernetes')) &&
                            productionHosts.length
                          ) {
                            setProductionDeploy('initial');
                            return;
                          }
                          handleNext();
                        }}
                        aria-disabled={!canProceed() || deploying ? 'true' : undefined}
                        className={
                          !canProceed() || deploying ? 'opacity-60' : undefined
                        }
                      >
                        {currentStep.id === 'plugins' ? (
                          <>
                            {t('cluster.wizard.startDeploy')}
                            <PlayCircle className='size-3.5' aria-hidden />
                          </>
                        ) : (
                          <>
                            {t('common.next')}
                            <ChevronRight className='size-3.5' aria-hidden />
                          </>
                        )}
                      </Button>
                    </DisabledReasonTooltip>
                  )}
                </div>
              </div>
            )}
          </>

      </DialogContent>
    </Dialog>

    <ConfirmDialog
      open={productionDeploy !== null}
      onOpenChange={(open) => {
        if (!open) {
          setProductionDeploy(null);
        }
      }}
      title={t('cluster.wizard.startDeploy')}
      description={<ProductionHosts hosts={productionHosts} />}
      cancelLabel={t('common.cancel')}
      confirmLabel={t('cluster.wizard.startDeploy')}
      confirmVariant='danger'
      onConfirm={() => {
        const mode = productionDeploy;
        setProductionDeploy(null);
        if (mode === 'initial') {
          handleNext();
        } else if (mode === 'retry') {
          if (infraTarget === 'kubernetes') {
            void handleK8sDeploy();
          } else {
            void handleDeploy();
          }
        }
      }}
    />
    <ConfirmDialog
      open={deployCancelOpen}
      onOpenChange={setDeployCancelOpen}
      title={t('cluster.wizard.confirmCancelTitle')}
      description={t('cluster.wizard.confirmCancelDesc')}
      cancelLabel={t('cluster.wizard.continueDeploy')}
      confirmLabel={t('cluster.wizard.abortAndClose')}
      confirmVariant='danger'
      onConfirm={abortDeployAndClose}
    />

    <DirtyCloseDialog
      open={dirtyCloseOpen}
      onDiscard={closeNow}
      onKeepEditing={() => setDirtyCloseOpen(false)}
    />
    </>
  );
}

export default ClusterDeployWizard;
