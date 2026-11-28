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

import {useState, useEffect, useCallback, useMemo, useRef} from 'react';
import {usePathname, useRouter, useSearchParams} from 'next/navigation';
import {useTranslations} from 'next-intl';
import {Button as ArcButton} from '@/components/arc/button/button';
import {Alert as ArcAlert} from '@/components/arc/alert/alert';
import {Checkbox as ArcCheckbox} from '@/components/arc/checkbox/checkbox';
import {
  Dialog as ArcDialog,
  DialogContent as ArcDialogContent,
} from '@/components/arc/dialog/dialog';
import {DropdownMenu as ArcDropdownMenu} from '@/components/arc/dropdown-menu/dropdown-menu';
import {Input as ArcInput} from '@/components/arc/input/input';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {
  Tabs as ArcTabs,
  TabsContent as ArcTabsContent,
  TabsList as ArcTabsList,
  TabsTrigger as ArcTabsTrigger,
} from '@/components/arc/tabs/tabs';
import {toast} from '@/lib/toast';
import {
  getClusterAppConfigSource,
  getClusterCapabilitiesFromCluster,
  getClusterConfigBlocks,
  getClusterConfigMapName,
  getClusterK8sImage,
  getClusterK8sNamespace,
  getClusterMasterHttpPort,
  supportsClusterRuntimeStorageQuery,
  supportsClusterWebUI,
} from '@/lib/cluster-capabilities';
import {
  ArrowLeft,
  Play,
  Square,
  RotateCcw,
  Pencil,
  Trash2,
  RefreshCw,
  Activity,
  Bug,
  File,
  FileText,
  MonitorSmartphone,
  Database,
  Layers,
  MoreHorizontal,
  Cpu,
  SlidersHorizontal,
  HelpCircle,
} from 'lucide-react';
import {Tooltip} from '@/components/arc/tooltip/tooltip';
import {
  ConfirmDialog,
  DirtyCloseDialog,
  ExpandableTextPanel,
  NeutralChip,
  SoftChip,
  WorkspaceHeader,
  TableLoadingBar,
} from '@/components/common/layout';
import {ClusterStatusChip} from './ClusterStatusChip';
import type {SyncEventChannelStatus} from '@/lib/services/sync/types';
import {
  CLUSTER_DETAIL_TABS,
  getLegacyClusterRouteRewrite,
  resolveClusterDetailRoute,
  shouldAutoLoadRuntimeStorageList,
  type OpsSubView,
  type ClusterDetailTab,
  type RuntimeSubView,
} from './detail/cluster-detail-tabs';
import {ClusterOverviewTab} from './detail/ClusterOverviewTab';
import {ClusterNodesTab} from './detail/ClusterNodesTab';
import {ClusterOpsTab} from './detail/ClusterOpsTab';
import {CheckpointInspectDialog} from '@/components/common/sync/CheckpointPanels';
import {Skeleton} from '@/components/arc/skeleton/skeleton';
import services from '@/lib/services';
import {
  ClusterInfo,
  ClusterStatus,
  ClusterStatusInfo,
  K8sPodInfo,
  NodeInfo,
  OperationType,
  RuntimeStorageDetails,
  RuntimeStorageSpec,
  RuntimeStorageValidationResult,
  RuntimeStorageListResult,
  RuntimeStoragePreviewResult,
  RuntimeStorageCheckpointInspectResult,
  RuntimeStorageIMAPInspectResult,
  StxJavaProxyLogPreviewResult,
  StxJavaProxyStatus,
} from '@/lib/services/cluster/types';
import type {UpgradeTaskSummary} from '@/lib/services/st-upgrade';
import type {DiagnosticsErrorGroup} from '@/lib/services/diagnostics';
import type {ClusterMonitoringOverviewData} from '@/lib/services/monitoring';
import {EditClusterDialog} from './EditClusterDialog';
import {AddNodeDialog} from './AddNodeDialog';
import type {NodeJavaRuntimeView} from '@/components/common/java/NodeJavaHomeCell';
import {RemoveNodeDialog} from './RemoveNodeDialog';
import {ScaleOperationProgress} from './scale/ScaleOperationProgress';
import type {ScaleOperationInfo} from '@/lib/services/cluster/scale.types';
import {EditNodeDialog} from './EditNodeDialog';
import {ClusterPlugins} from './ClusterPlugins';
import {ClusterConfigs} from './ClusterConfigs';
import {deriveProxyContainerMemory} from '@/lib/k8s-proxy-memory';
import {EngineEventChannelCard} from './EngineEventChannelCard';
import {SeaTunnelObserveMenu} from './SeaTunnelObserveMenu';
import {RuntimeStorageEditor} from './RuntimeStorageEditor';
import {RuntimeStorageFileExplorer} from './RuntimeStorageFileExplorer';
import {ClusterActions} from './ClusterActions';
import {ClusterDetailSkeleton} from './ClusterDetailSkeleton';
import {K8sNodesPanel} from './K8sNodesPanel';
import {K8sAppRunsPanel} from './K8sAppRunsPanel';
import {K8sAppTemplateDialog} from './K8sAppTemplateDialog';
import {K8sUpgradeImageDialog} from './K8sUpgradeImageDialog';
import {ClusterNodeLogDialog} from './ClusterNodeLogDialog';
import {
  baselinePidsFromNodes,
  isRestartLifecycleOperation,
  LIFECYCLE_POLL_TIMEOUT_MS,
  lifecycleTargetForOperation,
} from './lifecycle-status-poll';
import {
  normalizeLoadClusterDataOptions,
  refreshNodeJavaRuntimes,
  shouldClearClusterLoading,
  shouldCommitClusterLoadResult,
  type LoadClusterDataOptions,
} from './node-java-runtime-refresh';
import {useLifecycleStatusPoll} from './useLifecycleStatusPoll';
import {isSeatunnelVersionAtLeast} from '@/lib/seatunnel-version';
import {useOnboardingOptional} from '@/components/common/onboarding/OnboardingContext';
import {CopyButton} from '@/components/arc/copy-button/copy-button';

interface ClusterDetailProps {
  clusterId: number;
}

function getRoleTranslationKey(role: string): string {
  if (!role || typeof role !== 'string') {
    return 'undefined';
  }
  if (role === 'master/worker') {
    return 'masterWorker';
  }
  if (role === 'master' || role === 'worker') {
    return role;
  }
  return 'undefined';
}

function formatBytes(bytes?: number): string {
  if (bytes === undefined || bytes === null || Number.isNaN(bytes)) {
    return '-';
  }
  if (bytes <= 0) {
    return '0 B';
  }
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let value = bytes;
  let index = 0;
  while (value >= 1024 && index < units.length - 1) {
    value /= 1024;
    index += 1;
  }
  return `${value.toFixed(index === 0 ? 0 : 1)} ${units[index]}`;
}

interface ClusterRuntimeConfigView {
  enableHTTP?: boolean;
  jobLogMode?: string;
}

function extractClusterRuntimeConfig(
  config?: ClusterInfo['config'] | null,
): ClusterRuntimeConfigView {
  if (!config || typeof config !== 'object') {
    return {};
  }
  const runtime =
    'runtime' in config && config.runtime && typeof config.runtime === 'object'
      ? (config.runtime as Record<string, unknown>)
      : null;
  if (!runtime) {
    return {};
  }
  return {
    enableHTTP:
      typeof runtime.enable_http === 'boolean'
        ? runtime.enable_http
        : undefined,
    jobLogMode:
      typeof runtime.job_log_mode === 'string'
        ? runtime.job_log_mode
        : undefined,
  };
}

function pickWebUINode(
  nodes: NodeInfo[],
  clusterVersion?: string,
  enableHTTP?: boolean,
): NodeInfo | null {
  if (!isSeatunnelVersionAtLeast(clusterVersion || '', '2.3.9')) {
    return null;
  }
  if (enableHTTP === false) {
    return null;
  }

  const candidates = nodes.filter(
    (node) =>
      node.api_port > 0 &&
      (node.role === 'master' || node.role === 'master/worker'),
  );
  return (
    candidates.find((node) => node.is_online !== false) || candidates[0] || null
  );
}

export function ClusterDetail({clusterId}: ClusterDetailProps) {
  const t = useTranslations();
  const tCheckpoint = useTranslations('workbenchStudio');
  const router = useRouter();
  const pathname = usePathname();
  const onboarding = useOnboardingOptional();
  const bindTargetCluster = onboarding?.bindTargetCluster;
  const onboardingReady = onboarding?.ready;
  const onboardingFinished = onboarding?.state.finished;

  useEffect(() => {
    if (!onboardingReady || onboardingFinished || !(clusterId > 0)) {
      return;
    }
    bindTargetCluster?.(clusterId);
  }, [
    clusterId,
    onboardingReady,
    onboardingFinished,
    bindTargetCluster,
  ]);

  const [cluster, setCluster] = useState<ClusterInfo | null>(null);
  const [nodes, setNodes] = useState<NodeInfo[]>([]);
  const [clusterStatus, setClusterStatus] = useState<ClusterStatusInfo | null>(
    null,
  );
  const [upgradeTasks, setUpgradeTasks] = useState<UpgradeTaskSummary[]>([]);
  const [upgradeTasksLoading, setUpgradeTasksLoading] = useState(false);
  const [upgradeTasksTotal, setUpgradeTasksTotal] = useState(0);
  const [upgradeTasksPage, setUpgradeTasksPage] = useState(1);
  const [upgradeTasksPageSize] = useState(10);
  const [diagnosticsGroups, setDiagnosticsGroups] = useState<
    DiagnosticsErrorGroup[]
  >([]);
  const [diagnosticsGroupTotal, setDiagnosticsGroupTotal] = useState(0);
  const [diagnosticsLoading, setDiagnosticsLoading] = useState(false);
  const [monitoringOverview, setMonitoringOverview] =
    useState<ClusterMonitoringOverviewData | null>(null);
  const [dismissedAlertCount, setDismissedAlertCount] = useState<
    number | null
  >(null);
  const [runtimeStorage, setRuntimeStorage] =
    useState<RuntimeStorageDetails | null>(null);
  const [stxJavaProxy, setStxJavaProxy] = useState<StxJavaProxyStatus | null>(
    null,
  );
  const [eventChannel, setEventChannel] =
    useState<SyncEventChannelStatus | null>(null);
  const [stxJavaProxyLoading, setStxJavaProxyLoading] = useState(false);
  const [stxJavaProxyLogLoading, setStxJavaProxyLogLoading] = useState(false);
  const [stxJavaProxyLogOpen, setStxJavaProxyLogOpen] = useState(false);
  const [stxJavaProxyLogResult, setStxJavaProxyLogResult] =
    useState<StxJavaProxyLogPreviewResult | null>(null);
  const [stxJavaProxyOperating, setStxJavaProxyOperating] = useState<
    'start' | 'stop' | 'restart' | null
  >(null);
  const [stxJavaProxyConfigOpen, setStxJavaProxyConfigOpen] = useState(false);
  const [stxJavaProxyJvmPreset, setStxJavaProxyJvmPreset] = useState<
    '512m' | '1024m' | '2048m' | '4096m' | 'custom'
  >('512m');
  const [stxJavaProxyJvmOptsInput, setStxJavaProxyJvmOptsInput] = useState('');
  const [stxJavaProxyRestartOnSave, setStxJavaProxyRestartOnSave] =
    useState(true);
  const [stxJavaProxySaving, setStxJavaProxySaving] = useState(false);
  const proxyPollTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const clearProxyPollTimer = useCallback(() => {
    if (proxyPollTimerRef.current !== null) {
      clearTimeout(proxyPollTimerRef.current);
      proxyPollTimerRef.current = null;
    }
  }, []);
  useEffect(() => clearProxyPollTimer, [clearProxyPollTimer]);
  const [runtimeStorageLoading, setRuntimeStorageLoading] = useState(false);
  const [runtimeStorageValidationLoading, setRuntimeStorageValidationLoading] =
    useState<'checkpoint' | 'imap' | null>(null);
  const [runtimeStorageValidation, setRuntimeStorageValidation] = useState<
    Partial<Record<'checkpoint' | 'imap', RuntimeStorageValidationResult>>
  >({});
  const [runtimeStorageListingLoading, setRuntimeStorageListingLoading] =
    useState<'checkpoint' | 'imap' | null>(null);
  const [runtimeStorageListing, setRuntimeStorageListing] = useState<
    Partial<Record<'checkpoint' | 'imap', RuntimeStorageListResult>>
  >({});
  const runtimeStorageListCacheRef = useRef<Map<string, RuntimeStorageListResult>>(
    new Map(),
  );
  const [runtimeStorageBrowsePath, setRuntimeStorageBrowsePath] = useState<
    Partial<Record<'checkpoint' | 'imap', string>>
  >({});
  const [runtimeStoragePreviewLoading, setRuntimeStoragePreviewLoading] =
    useState<string | null>(null);
  const [runtimeStoragePreview, setRuntimeStoragePreview] =
    useState<RuntimeStoragePreviewResult | null>(null);
  const [runtimeStoragePreviewOpen, setRuntimeStoragePreviewOpen] =
    useState(false);
  const [checkpointInspectLoading, setCheckpointInspectLoading] = useState<
    string | null
  >(null);
  const [checkpointInspectResult, setCheckpointInspectResult] =
    useState<RuntimeStorageCheckpointInspectResult | null>(null);
  const [checkpointInspectOpen, setCheckpointInspectOpen] = useState(false);
  const [imapInspectLoading, setImapInspectLoading] = useState<string | null>(
    null,
  );
  const [imapInspectResult, setImapInspectResult] =
    useState<RuntimeStorageIMAPInspectResult | null>(null);
  const [imapInspectOpen, setImapInspectOpen] = useState(false);
  const [imapCleanupOpen, setImapCleanupOpen] = useState(false);
  const [imapCleanupRunning, setImapCleanupRunning] = useState(false);
  const [inspectionStarting, setInspectionStarting] = useState(false);
  const [loading, setLoading] = useState(true);
  const [isOperating, setIsOperating] = useState(false);

  const [isEditDialogOpen, setIsEditDialogOpen] = useState(false);
  const [isAddNodeDialogOpen, setIsAddNodeDialogOpen] = useState(false);
  const [isEditNodeDialogOpen, setIsEditNodeDialogOpen] = useState(false);
  const [nodeToEdit, setNodeToEdit] = useState<NodeInfo | null>(null);
  const [isDeleteDialogOpen, setIsDeleteDialogOpen] = useState(false);
  const [forceDelete, setForceDelete] = useState(false);
  const [nodeToRemove, setNodeToRemove] = useState<NodeInfo | null>(null);
  const searchParams = useSearchParams();
  const [guardDirty, setGuardDirty] = useState(false);
  const [pendingRoute, setPendingRoute] = useState<{
    tab: ClusterDetailTab;
    view?: string | null;
  } | null>(null);

  const rawTabParam = searchParams?.get('tab') ?? null;
  const rawViewParam = searchParams?.get('view') ?? null;

  const updateRouteQuery = useCallback(
    (tab: ClusterDetailTab, view?: string | null) => {
      const next = new URLSearchParams(searchParams?.toString() ?? '');
      if (tab === 'overview') {
        next.delete('tab');
      } else {
        next.set('tab', tab);
      }
      if (view) {
        next.set('view', view);
      } else {
        next.delete('view');
      }
      const qs = next.toString();
      router.replace(qs ? `${pathname}?${qs}` : pathname, {scroll: false});
    },
    [pathname, router, searchParams],
  );

  const runtimeConfig = useMemo(
    () => extractClusterRuntimeConfig(cluster?.config),
    [cluster?.config],
  );
  const webUINode = useMemo(
    () => pickWebUINode(nodes, cluster?.version, runtimeConfig.enableHTTP),
    [cluster?.version, nodes, runtimeConfig.enableHTTP],
  );
  const clusterCaps = useMemo(
    () => getClusterCapabilitiesFromCluster(cluster),
    [cluster],
  );
  const clusterCapsRef = useRef(clusterCaps);
  clusterCapsRef.current = clusterCaps;
  const clusterRef = useRef(cluster);
  clusterRef.current = cluster;
  const clusterIsK8s = clusterCaps.isKubernetes;
  const hasWebUI = supportsClusterWebUI(cluster, Boolean(webUINode));
  const resolvedRoute = useMemo(
    () => resolveClusterDetailRoute(rawTabParam, rawViewParam, hasWebUI),
    [rawTabParam, rawViewParam, hasWebUI],
  );
  const activeTab = resolvedRoute.tab;
  const runtimeView = resolvedRoute.runtimeView;
  const opsView: OpsSubView =
    !clusterCaps.supportsAgentMonitorConfig && resolvedRoute.opsView === 'guard'
      ? 'diagnostics'
      : resolvedRoute.opsView;

  useEffect(() => {
    const rewrite = getLegacyClusterRouteRewrite(rawTabParam, resolvedRoute, {
      clusterDataReady: !loading,
    });
    if (!rewrite) {
      return;
    }
    updateRouteQuery(rewrite.tab, rewrite.view);
  }, [loading, rawTabParam, resolvedRoute, updateRouteQuery]);

  const requestRouteChange = useCallback(
    (tab: ClusterDetailTab, view?: string | null) => {
      const leavingGuard =
        activeTab === 'ops' &&
        opsView === 'guard' &&
        guardDirty &&
        (tab !== 'ops' || (view ?? 'guard') !== 'guard');
      if (leavingGuard) {
        setPendingRoute({tab, view});
        return;
      }
      updateRouteQuery(tab, view);
    },
    [activeTab, guardDirty, opsView, updateRouteQuery],
  );

  const commitPendingRoute = useCallback(() => {
    const target = pendingRoute;
    setPendingRoute(null);
    setGuardDirty(false);
    if (target) {
      updateRouteQuery(target.tab, target.view);
    }
  }, [pendingRoute, updateRouteQuery]);

  const [selectedNodeIds, setSelectedNodeIds] = useState<Set<number>>(
    new Set(),
  );
  const [nodeOperating, setNodeOperating] = useState<number | null>(null);
  const [nodeJavaRuntimes, setNodeJavaRuntimes] = useState<
    Record<number, NodeJavaRuntimeView>
  >({});
  const [confirmBatchOp, setConfirmBatchOp] = useState<
    'start' | 'stop' | 'restart' | null
  >(null);
  const [confirmNodeOp, setConfirmNodeOp] = useState<{
    op: 'start' | 'stop' | 'restart';
    node: NodeInfo;
  } | null>(null);
  const [isLogDialogOpen, setIsLogDialogOpen] = useState(false);
  const [logNodeInfo, setLogNodeInfo] = useState<NodeInfo | null>(null);

  const [refreshing, setRefreshing] = useState(false);
  const [logModeSwitching, setLogModeSwitching] = useState(false);

  const nodesRef = useRef<NodeInfo[]>([]);
  const nodeJavaRuntimesRef = useRef<Record<number, NodeJavaRuntimeView>>({});
  const runtimePidRef = useRef<Record<number, number>>({});
  const clusterLoadSeqRef = useRef(0);
  const clusterIdRef = useRef(clusterId);
  clusterIdRef.current = clusterId;

  const loadNodeJavaRuntimes = useCallback(
    async (
      nodeList: NodeInfo[],
      mode: 'full' | 'incremental' = 'full',
    ) => {
      const result = await refreshNodeJavaRuntimes({
        nodeList,
        mode,
        previousRuntimes: nodeJavaRuntimesRef.current,
        runtimePidByNodeId: runtimePidRef.current,
        fetchRuntime: (nodeId) =>
          services.cluster.getNodeJavaRuntime(clusterId, nodeId),
      });
      nodeJavaRuntimesRef.current = result.views;
      runtimePidRef.current = result.runtimePidByNodeId;
      setNodeJavaRuntimes(result.views);
    },
    [clusterId],
  );

  const loadClusterData = useCallback(
    async (options?: LoadClusterDataOptions) => {
      const {silent, notifyError, javaRuntimeMode} =
        normalizeLoadClusterDataOptions(options);
      const seq = ++clusterLoadSeqRef.current;
      if (!silent) {
        setLoading(true);
      }
      try {
        const [clusterResult, nodesResult, statusResult] = await Promise.all([
          services.cluster.getClusterSafe(clusterId),
          services.cluster.getNodesSafe(clusterId),
          services.cluster.getClusterStatusSafe(clusterId),
        ]);
        if (!shouldCommitClusterLoadResult(seq, clusterLoadSeqRef.current)) {
          return null;
        }

        let nextCluster: ClusterInfo | null = null;
        let nextNodes: NodeInfo[] | null = null;

        if (clusterResult.success && clusterResult.data) {
          nextCluster = clusterResult.data;
          setCluster(clusterResult.data);
        } else if (notifyError) {
          toast.error(clusterResult.error || t('cluster.loadError'));
        }

        if (nodesResult.success && nodesResult.data) {
          nextNodes = nodesResult.data;
          setNodes(nodesResult.data);
          nodesRef.current = nodesResult.data;
          if (javaRuntimeMode !== 'skip') {
            void loadNodeJavaRuntimes(nodesResult.data, javaRuntimeMode);
          }
        }

        if (statusResult.success && statusResult.data) {
          setClusterStatus(statusResult.data);
        }

        if (nextCluster && nextNodes) {
          return {
            clusterStatus: nextCluster.status,
            nodes: nextNodes,
          };
        }
        return null;
      } catch (error) {
        if (!shouldCommitClusterLoadResult(seq, clusterLoadSeqRef.current)) {
          return null;
        }
        if (notifyError) {
          toast.error(
            error instanceof Error ? error.message : t('cluster.loadError'),
          );
        }
        return null;
      } finally {
        if (shouldClearClusterLoading(silent)) {
          setLoading(false);
        }
      }
    },
    [clusterId, t, loadNodeJavaRuntimes],
  );

  const pendingRestartSuccessToastRef = useRef<
    'cluster' | 'node' | 'batch' | null
  >(null);

  const {startLifecyclePoll, stopLifecyclePoll} = useLifecycleStatusPoll({
    loadSnapshot: () =>
      loadClusterData({
        silent: true,
        notifyError: false,
        javaRuntimeMode: 'skip',
      }),
    onSatisfied: () => {
      void loadNodeJavaRuntimes(nodesRef.current, 'incremental');
      const pending = pendingRestartSuccessToastRef.current;
      if (pending) {
        pendingRestartSuccessToastRef.current = null;
        const successKey =
          pending === 'node'
            ? 'cluster.nodeRestartSuccess'
            : pending === 'batch'
              ? 'cluster.batchRestartSuccess'
              : 'cluster.restartSuccess';
        toast.success(t(successKey));
      }
    },
    onTimeout: () => {
      if (pendingRestartSuccessToastRef.current) {
        pendingRestartSuccessToastRef.current = null;
        toast.warning(
          t('cluster.restartPollTimeout', {
            seconds: Math.round(LIFECYCLE_POLL_TIMEOUT_MS / 1000),
          }),
        );
      }
    },
  });

  useEffect(() => {
    pendingRestartSuccessToastRef.current = null;
    stopLifecyclePoll();
  }, [clusterId, stopLifecyclePoll]);

  const [lifecyclePollEpoch, setLifecyclePollEpoch] = useState(0);
  const [k8sUpgradeOpen, setK8sUpgradeOpen] = useState(false);
  const [k8sPods, setK8sPods] = useState<K8sPodInfo[]>([]);

  const refreshMainStatusAfterLifecycle = useCallback(
    async (
      operation: OperationType | 'start' | 'stop' | 'restart',
      scopeNodeIds?: number[],
    ) => {
      const startedForClusterId = clusterIdRef.current;
      const baselinePids = isRestartLifecycleOperation(operation)
        ? baselinePidsFromNodes(nodesRef.current, scopeNodeIds)
        : undefined;
      await loadClusterData({
        silent: true,
        notifyError: false,
        javaRuntimeMode: 'skip',
      });
      if (startedForClusterId !== clusterIdRef.current) {
        return;
      }
      setLifecyclePollEpoch((prev) => prev + 1);
      startLifecyclePoll(lifecycleTargetForOperation(operation), {
        scopeNodeIds,
        baselinePids,
      });
    },
    [loadClusterData, startLifecyclePoll],
  );

  const refreshMainStatusFromEvents = useCallback(() => {
    void loadClusterData({
      silent: true,
      notifyError: false,
      javaRuntimeMode: 'incremental',
    });
  }, [loadClusterData]);

  const [runningScaleOperation, setRunningScaleOperation] =
    useState<ScaleOperationInfo | null>(null);
  const [scaleProgressOpen, setScaleProgressOpen] = useState(false);

  const loadRunningScaleOperation = useCallback(async () => {
    try {
      const running = await services.clusterScale.listOperations(
        clusterId,
        'running',
        1,
      );
      setRunningScaleOperation(running[0] ?? null);
    } catch {
      setRunningScaleOperation(null);
    }
  }, [clusterId]);

  useEffect(() => {
    void loadRunningScaleOperation();
  }, [loadRunningScaleOperation]);

  const handleRunningScaleFinished = (operation: ScaleOperationInfo) => {
    void loadClusterData({
      silent: true,
      notifyError: true,
      javaRuntimeMode: 'incremental',
    });
    if (operation.status !== 'running') {
      setRunningScaleOperation(operation.status === 'failed' ? operation : null);
    }
  };

  const loadDiagnosticsSummary = useCallback(async () => {
    setDiagnosticsLoading(true);
    try {
      const result = await services.diagnostics.getErrorGroupsSafe({
        cluster_id: clusterId,
        page: 1,
        page_size: 5,
      });
      if (!result.success || !result.data) {
        setDiagnosticsGroups([]);
        setDiagnosticsGroupTotal(0);
        return;
      }
      setDiagnosticsGroups(result.data.items || []);
      setDiagnosticsGroupTotal(result.data.total || 0);
    } finally {
      setDiagnosticsLoading(false);
    }
  }, [clusterId]);

  const loadMonitoringOverview = useCallback(async () => {
    const result = await services.monitoring.getClusterOverviewSafe(clusterId);
    if (!result.success || !result.data) {
      setMonitoringOverview(null);
      return;
    }
    setMonitoringOverview(result.data);
  }, [clusterId]);

  const loadEventChannel = useCallback(async () => {
    try {
      const data = await services.sync.getEventChannel(clusterId);
      setEventChannel(data);
    } catch {
      setEventChannel(null);
    }
  }, [clusterId]);

  const alertsBannerStorageKey = `stx:cluster-alerts-banner:${clusterId}`;
  useEffect(() => {
    setDismissedAlertCount(
      Number(window.localStorage.getItem(alertsBannerStorageKey) ?? -1),
    );
  }, [alertsBannerStorageKey]);

  const dismissAlertsBanner = useCallback(() => {
    const count = monitoringOverview?.stats.active_alerts_1h ?? 0;
    setDismissedAlertCount(count);
    window.localStorage.setItem(alertsBannerStorageKey, String(count));
  }, [monitoringOverview, alertsBannerStorageKey]);

  const loadRuntimeStorageList = useCallback(
    async (
      kind: 'checkpoint' | 'imap',
      path?: string,
      forceRefresh = false,
    ) => {
      const cacheKey = `${clusterId}:${kind}:${path ?? ''}`;
      if (!forceRefresh && runtimeStorageListCacheRef.current.has(cacheKey)) {
        const cached = runtimeStorageListCacheRef.current.get(cacheKey);
        if (cached) {
          if (path !== undefined) {
            setRuntimeStorageBrowsePath((prev) => ({...prev, [kind]: path}));
          }
          setRuntimeStorageListing((prev) => ({...prev, [kind]: cached}));
          return;
        }
      }

      setRuntimeStorageListingLoading(kind);
      try {
        if (path !== undefined) {
          setRuntimeStorageBrowsePath((prev) => ({...prev, [kind]: path}));
        }
        const result = await services.cluster.listRuntimeStorageSafe(
          clusterId,
          kind,
          {
            path,
            limit: 200,
          },
        );
        if (!result.success || !result.data) {
          setRuntimeStorageListing((prev) => ({...prev, [kind]: undefined}));
          return;
        }
        runtimeStorageListCacheRef.current.set(cacheKey, result.data);
        setRuntimeStorageListing((prev) => ({...prev, [kind]: result.data}));
      } finally {
        setRuntimeStorageListingLoading(null);
      }
    },
    [clusterId],
  );

  const loadRuntimeStorage = useCallback(
    async (forceRefresh = false) => {
      if (clusterRef.current && !supportsClusterRuntimeStorageQuery(clusterRef.current)) {
        setRuntimeStorage(null);
        setRuntimeStorageListing({});
        return;
      }
      if (forceRefresh) {
        runtimeStorageListCacheRef.current.clear();
      }
      setRuntimeStorageLoading(true);
      try {
        const result = await services.cluster.getRuntimeStorageSafe(clusterId);
        if (!result.success || !result.data) {
          setRuntimeStorage(null);
          return;
        }
        setRuntimeStorage(result.data);
        setRuntimeStorageBrowsePath({
          checkpoint: result.data.checkpoint?.namespace || '',
          imap: result.data.imap?.namespace || '',
        });
        const isK8sRuntime =
          clusterCapsRef.current.isKubernetes ||
          result.data.config_source === 'k8s_configmap';
        const allowListAutoLoad = !clusterCapsRef.current.isApplication;
        if (
          allowListAutoLoad &&
          shouldAutoLoadRuntimeStorageList(
            isK8sRuntime,
            result.data.checkpoint,
          )
        ) {
          void loadRuntimeStorageList(
            'checkpoint',
            result.data.checkpoint?.namespace,
            forceRefresh,
          );
        } else {
          setRuntimeStorageListing((prev) => ({
            ...prev,
            checkpoint: undefined,
          }));
        }
        if (
          allowListAutoLoad &&
          shouldAutoLoadRuntimeStorageList(isK8sRuntime, result.data.imap)
        ) {
          void loadRuntimeStorageList(
            'imap',
            result.data.imap?.namespace,
            forceRefresh,
          );
        } else {
          setRuntimeStorageListing((prev) => ({...prev, imap: undefined}));
        }
      } finally {
        setRuntimeStorageLoading(false);
      }
    },
    [clusterId, loadRuntimeStorageList],
  );

  const handlePreviewRuntimeStorage = useCallback(
    async (kind: 'checkpoint' | 'imap', path: string) => {
      setRuntimeStoragePreviewLoading(`${kind}:${path}`);
      try {
        const result = await services.cluster.previewRuntimeStorageSafe(
          clusterId,
          kind,
          {
            path,
            max_bytes: 64 * 1024,
          },
        );
        if (!result.success || !result.data) {
          toast.error(
            result.error || t('cluster.runtimeStorage.previewFailed'),
          );
          return;
        }
        setRuntimeStoragePreview(result.data);
        setRuntimeStoragePreviewOpen(true);
      } finally {
        setRuntimeStoragePreviewLoading(null);
      }
    },
    [clusterId, t],
  );

  const handleInspectCheckpoint = useCallback(
    async (path: string) => {
      setCheckpointInspectLoading(path);
      try {
        const result =
          await services.cluster.inspectCheckpointRuntimeStorageSafe(
            clusterId,
            {path},
          );
        if (!result.success || !result.data) {
          toast.error(
            result.error || t('cluster.runtimeStorage.inspectFailed'),
          );
          return;
        }
        setCheckpointInspectResult(result.data);
        setCheckpointInspectOpen(true);
      } finally {
        setCheckpointInspectLoading(null);
      }
    },
    [clusterId, t],
  );

  const handleInspectIMAPWAL = useCallback(
    async (path: string) => {
      setImapInspectLoading(path);
      try {
        const result = await services.cluster.inspectIMAPRuntimeStorageSafe(
          clusterId,
          path,
        );
        if (!result.success || !result.data) {
          toast.error(
            result.error || t('cluster.runtimeStorage.inspectWalFailed'),
          );
          return;
        }
        setImapInspectResult(result.data);
        setImapInspectOpen(true);
      } finally {
        setImapInspectLoading(null);
      }
    },
    [clusterId, t],
  );

  const loadStxJavaProxyStatus = useCallback(async () => {
    if (clusterRef.current && !clusterCapsRef.current.supportsCompanionProxy) {
      setStxJavaProxy(null);
      return null;
    }
    setStxJavaProxyLoading(true);
    try {
      const result =
        await services.cluster.getStxJavaProxyStatusSafe(clusterId);
      if (!result.success || !result.data) {
        setStxJavaProxy(null);
        return null;
      }
      setStxJavaProxy(result.data);
      return result.data;
    } finally {
      setStxJavaProxyLoading(false);
    }
  }, [clusterId]);

  const handleStxJavaProxyOperation = useCallback(
    async (operation: 'start' | 'stop' | 'restart') => {
      setStxJavaProxyOperating(operation);
      try {
        const result =
          operation === 'start'
            ? await services.cluster.startStxJavaProxySafe(clusterId)
            : operation === 'stop'
              ? await services.cluster.stopStxJavaProxySafe(clusterId)
              : await services.cluster.restartStxJavaProxySafe(clusterId);
        if (!result.success || !result.data) {
          toast.error(
            result.error || t(`cluster.stxJavaProxy.${operation}Error`),
          );
          return;
        }
        setStxJavaProxy(result.data);
        toast.success(
          result.data.message || t(`cluster.stxJavaProxy.${operation}Success`),
        );
      } finally {
        setStxJavaProxyOperating(null);
      }
    },
    [clusterId, t],
  );

  const handlePreviewStxJavaProxyLog = useCallback(async () => {
    setStxJavaProxyLogLoading(true);
    try {
      const result = await services.cluster.previewStxJavaProxyServiceLogSafe(
        clusterId,
        {
          lines: 300,
        },
      );
      if (!result.success || !result.data) {
        toast.error(
          result.error || t('cluster.stxJavaProxy.viewRuntimeLogError'),
        );
        return;
      }
      setStxJavaProxyLogResult(result.data);
      setStxJavaProxyLogOpen(true);
    } finally {
      setStxJavaProxyLogLoading(false);
    }
  }, [clusterId, t]);

  const handleOpenStxJavaProxyConfig = useCallback(() => {
    const currentOpts = (stxJavaProxy?.jvm_opts || '').trim();
    setStxJavaProxyJvmOptsInput(currentOpts);
    setStxJavaProxyRestartOnSave(true);
    if (!currentOpts || currentOpts.includes('-Xmx512m')) {
      setStxJavaProxyJvmPreset('512m');
    } else if (
      currentOpts.includes('-Xmx1024m') ||
      currentOpts.includes('-Xmx1g') ||
      currentOpts.includes('-Xmx1G')
    ) {
      setStxJavaProxyJvmPreset('1024m');
    } else if (
      currentOpts.includes('-Xmx2048m') ||
      currentOpts.includes('-Xmx2g') ||
      currentOpts.includes('-Xmx2G')
    ) {
      setStxJavaProxyJvmPreset('2048m');
    } else if (
      currentOpts.includes('-Xmx4096m') ||
      currentOpts.includes('-Xmx4g') ||
      currentOpts.includes('-Xmx4G')
    ) {
      setStxJavaProxyJvmPreset('4096m');
    } else {
      setStxJavaProxyJvmPreset('custom');
    }
    setStxJavaProxyConfigOpen(true);
  }, [stxJavaProxy?.jvm_opts]);

  const handleSelectJvmPreset = useCallback(
    (preset: '512m' | '1024m' | '2048m' | '4096m' | 'custom') => {
      setStxJavaProxyJvmPreset(preset);
      switch (preset) {
        case '512m':
          setStxJavaProxyJvmOptsInput('-Xms64m -Xmx512m');
          break;
        case '1024m':
          setStxJavaProxyJvmOptsInput('-Xms128m -Xmx1024m');
          break;
        case '2048m':
          setStxJavaProxyJvmOptsInput('-Xms256m -Xmx2048m');
          break;
        case '4096m':
          setStxJavaProxyJvmOptsInput('-Xms512m -Xmx4096m');
          break;
        case 'custom':
          break;
      }
    },
    [],
  );

  const handleSaveStxJavaProxyConfig = useCallback(async () => {
    setStxJavaProxySaving(true);
    try {
      const result = await services.cluster.updateStxJavaProxyConfigSafe(
        clusterId,
        {
          jvm_opts: stxJavaProxyJvmOptsInput.trim(),
          restart: stxJavaProxyRestartOnSave,
        },
      );
      if (!result.success || !result.data) {
        toast.error(
          result.error || t('cluster.stxJavaProxy.configFailed'),
        );
        return;
      }
      setStxJavaProxy(result.data);
      toast.success(
        result.data.message || t('cluster.stxJavaProxy.configSuccess'),
      );
      setStxJavaProxyConfigOpen(false);
      void loadStxJavaProxyStatus();
      if (stxJavaProxyRestartOnSave) {
        clearProxyPollTimer();
        let attempt = 0;
        const chain = async () => {
          attempt += 1;
          const status = await loadStxJavaProxyStatus();
          const healthy = Boolean(
            status &&
            typeof status === 'object' &&
            ((status as {healthy?: boolean}).healthy || (status as {status?: string}).status === 'running'),
          );
          if (!healthy && attempt < 12) {
            proxyPollTimerRef.current = setTimeout(() => {
              void chain();
            }, 5000);
          } else {
            proxyPollTimerRef.current = null;
          }
        };
        proxyPollTimerRef.current = setTimeout(() => {
          void chain();
        }, 5000);
      }
    } finally {
      setStxJavaProxySaving(false);
    }
  }, [
    clusterId,
    stxJavaProxyJvmOptsInput,
    stxJavaProxyRestartOnSave,
    t,
    loadStxJavaProxyStatus,
    clearProxyPollTimer,
  ]);

  const handleStartInspection = useCallback(async () => {
    setInspectionStarting(true);
    try {
      const result = await services.diagnostics.startInspectionSafe({
        cluster_id: clusterId,
        trigger_source: 'cluster_detail',
      });
      if (!result.success || !result.data?.report) {
        toast.error(
          result.error || t('diagnosticsCenter.inspections.startError'),
        );
        return;
      }
      toast.success(t('diagnosticsCenter.inspections.startSuccess'));
      router.push(
        `/diagnostics?tab=inspections&cluster_id=${clusterId}&report_id=${result.data.report.id}&source=cluster-detail`,
      );
    } finally {
      setInspectionStarting(false);
    }
  }, [clusterId, router, t]);

  const loadUpgradeTasks = useCallback(
    async (page: number, pageSize: number) => {
      setUpgradeTasksLoading(true);
      try {
        const result = await services.stUpgrade.listTasksSafe({
          cluster_id: clusterId,
          page,
          page_size: pageSize,
        });
        if (!result.success || !result.data) {
          toast.error(result.error || t('stUpgrade.loadUpgradeRecordsFailed'));
          return;
        }
        setUpgradeTasks(result.data.items);
        setUpgradeTasksTotal(result.data.total);
      } catch (error) {
        toast.error(
          error instanceof Error
            ? error.message
            : t('stUpgrade.loadUpgradeRecordsFailed'),
        );
      } finally {
        setUpgradeTasksLoading(false);
      }
    },
    [clusterId, t],
  );

  useEffect(() => {
    void loadClusterData();
    void loadDiagnosticsSummary();
    void loadMonitoringOverview();
  }, [loadClusterData, loadDiagnosticsSummary, loadMonitoringOverview]);

  const loadedClusterKey = cluster
    ? `${cluster.id}:${cluster.infra_type ?? ''}:${getClusterConfigMapName(cluster)}:${getClusterAppConfigSource(cluster).mode}`
    : '';

  useEffect(() => {
    if (!loadedClusterKey || !clusterRef.current) {
      return;
    }
    if (supportsClusterRuntimeStorageQuery(clusterRef.current)) {
      void loadRuntimeStorage();
    } else {
      setRuntimeStorage(null);
    }
    if (clusterCapsRef.current.supportsCompanionProxy) {
      void loadStxJavaProxyStatus();
    } else {
      setStxJavaProxy(null);
    }
    if (clusterCapsRef.current.supportsEventChannel) {
      void loadEventChannel();
    } else {
      setEventChannel(null);
    }
  }, [
    loadedClusterKey,
    loadRuntimeStorage,
    loadStxJavaProxyStatus,
    loadEventChannel,
  ]);

  useEffect(() => {
    void loadUpgradeTasks(upgradeTasksPage, upgradeTasksPageSize);
  }, [loadUpgradeTasks, upgradeTasksPage, upgradeTasksPageSize]);

  useEffect(() => {
    if (!clusterRef.current) {
      return;
    }
    if (
      activeTab === 'runtime' &&
      (runtimeView === 'checkpoint' || runtimeView === 'imap')
    ) {
      if (supportsClusterRuntimeStorageQuery(clusterRef.current)) {
        void loadRuntimeStorage();
      }
      return;
    }
    if (
      activeTab === 'runtime' &&
      runtimeView === 'proxy' &&
      clusterCapsRef.current.supportsCompanionProxy
    ) {
      void loadStxJavaProxyStatus();
    }
  }, [activeTab, runtimeView, loadRuntimeStorage, loadStxJavaProxyStatus]);

  const openUpgradeTaskDetail = useCallback(
    (task: UpgradeTaskSummary) => {
      router.push(
        `/clusters/${clusterId}/upgrade/execute?planId=${task.plan_id}&taskId=${task.id}`,
      );
    },
    [clusterId, router],
  );

  const handleRefresh = useCallback(async () => {
    setRefreshing(true);
    try {
      await Promise.all([
        loadClusterData({
          silent: true,
          notifyError: true,
          javaRuntimeMode: 'full',
        }),
        loadDiagnosticsSummary(),
        loadMonitoringOverview(),
        loadRuntimeStorage(),
        loadStxJavaProxyStatus(),
        loadEventChannel(),
        loadUpgradeTasks(upgradeTasksPage, upgradeTasksPageSize),
      ]);
    } finally {
      setRefreshing(false);
    }
  }, [
    loadClusterData,
    loadDiagnosticsSummary,
    loadMonitoringOverview,
    loadRuntimeStorage,
    loadStxJavaProxyStatus,
    loadEventChannel,
    loadUpgradeTasks,
    upgradeTasksPage,
    upgradeTasksPageSize,
  ]);

  const handleConfigChanged = useCallback(() => {
    void loadRuntimeStorage();
    void loadEventChannel();
  }, [loadRuntimeStorage, loadEventChannel]);

  const handleCleanupIMAP = useCallback(async () => {
    setImapCleanupRunning(true);
    try {
      const result = await services.cluster.cleanupIMAPStorageSafe(clusterId);
      if (!result.success || !result.data) {
        toast.error(result.error || t('cluster.runtimeStorage.cleanupFailed'));
        return;
      }
      toast.success(
        result.data.success
          ? t('cluster.runtimeStorage.cleanupSuccess')
          : t('cluster.runtimeStorage.cleanupWarning'),
      );
      void loadRuntimeStorage();
    } finally {
      setImapCleanupRunning(false);
      setImapCleanupOpen(false);
    }
  }, [clusterId, loadRuntimeStorage, t]);

  const handleValidateRuntimeStorage = useCallback(
    async (kind: 'checkpoint' | 'imap') => {
      setRuntimeStorageValidationLoading(kind);
      try {
        const result = await services.cluster.validateRuntimeStorageSafe(
          clusterId,
          kind,
        );
        if (!result.success || !result.data) {
          toast.error(
            result.error || t('cluster.runtimeStorage.validateFailed'),
          );
          return;
        }
        setRuntimeStorageValidation((prev) => ({...prev, [kind]: result.data}));
        toast.success(
          result.data.success
            ? t('cluster.runtimeStorage.validateSuccess')
            : t('cluster.runtimeStorage.validateWarning'),
        );
      } finally {
        setRuntimeStorageValidationLoading(null);
      }
    },
    [clusterId, t],
  );

  const handleDelete = async () => {
    const result = await services.cluster.deleteClusterSafe(clusterId, {
      forceDelete,
    });
    if (result.success) {
      toast.success(t('cluster.deleteSuccess'));
      router.push('/clusters');
    } else {
      toast.error(result.error || t('cluster.deleteError'));
    }
    setIsDeleteDialogOpen(false);
    setForceDelete(false);
  };

  const handleNodeRemoved = () => {
    loadClusterData();
    void loadRunningScaleOperation();
  };

  const handleClusterUpdated = () => {
    setIsEditDialogOpen(false);
    loadClusterData();
    toast.success(t('cluster.updateSuccess'));
  };

  const handleNodeAdded = () => {
    loadClusterData();
    void loadRunningScaleOperation();
    toast.success(t('cluster.addNodeSuccess'));
  };

  const handleNodeEdited = () => {
    setIsEditNodeDialogOpen(false);
    setNodeToEdit(null);
    loadClusterData();
    toast.success(t('cluster.editNodeSuccess'));
  };

  const handleSwitchJobLogMode = async (targetMode: 'per_job' | 'mixed') => {
    if (logModeSwitching) {return;}
    setLogModeSwitching(true);
    try {
      const res = await services.cluster.switchJobLogModeSafe(clusterId, targetMode);
      if (!res.success) {
        toast.error(res.error || t('config.switchLogModeError'));
        return;
      }
      toast.success(
        targetMode === 'per_job'
          ? t('config.switchToPerJobSuccess')
          : t('config.switchToMixedSuccess'),
      );
      await loadClusterData({
        silent: true,
        notifyError: true,
        javaRuntimeMode: 'full',
      });
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : t('config.switchLogModeError'),
      );
    } finally {
      setLogModeSwitching(false);
    }
  };

  const openEditNodeDialog = (node: NodeInfo) => {
    setNodeToEdit(node);
    setIsEditNodeDialogOpen(true);
  };

  const toggleNodeSelection = (nodeId: number) => {
    setSelectedNodeIds((prev) => {
      const newSet = new Set(prev);
      if (newSet.has(nodeId)) {
        newSet.delete(nodeId);
      } else {
        newSet.add(nodeId);
      }
      return newSet;
    });
  };

  const toggleAllNodes = (targetNodes: NodeInfo[], checked: boolean) => {
    setSelectedNodeIds((prev) => {
      const next = new Set(prev);
      if (checked) {
        targetNodes.forEach((n) => next.add(n.id));
      } else {
        targetNodes.forEach((n) => next.delete(n.id));
      }
      return next;
    });
  };

  const handleNodeStart = async (node: NodeInfo) => {
    setNodeOperating(node.id);
    toast.info(t('cluster.startAccepted'));
    void refreshMainStatusAfterLifecycle(OperationType.START, [node.id]);
    try {
      const result = await services.cluster.startNodeSafe(clusterId, node.id);
      if (result.success) {
        const isAutoRestart =
          result.data?.message?.includes('auto-restart') ||
          result.data?.message?.includes('auto-start') ||
          result.data?.node_results?.some(
            (nr) =>
              nr.message?.includes('auto-restart') ||
              nr.message?.includes('auto-start'),
          );
        toast.success(
          isAutoRestart
            ? t('cluster.nodeStartSuccessAutoRestart')
            : t('cluster.nodeStartSuccess'),
        );
      } else {
        toast.error(result.error || t('cluster.nodeStartError'));
      }
    } finally {
      setNodeOperating(null);
    }
  };

  const handleNodeStop = async (node: NodeInfo) => {
    setNodeOperating(node.id);
    toast.info(t('cluster.stopAccepted'));
    void refreshMainStatusAfterLifecycle(OperationType.STOP, [node.id]);
    try {
      const result = await services.cluster.stopNodeSafe(clusterId, node.id);
      if (result.success) {
        toast.success(t('cluster.nodeStopSuccess'));
      } else {
        toast.error(result.error || t('cluster.nodeStopError'));
      }
    } finally {
      setNodeOperating(null);
    }
  };

  const handleNodeRestart = async (node: NodeInfo) => {
    setNodeOperating(node.id);
    pendingRestartSuccessToastRef.current = 'node';
    toast.info(t('cluster.restartAccepted'));
    void refreshMainStatusAfterLifecycle(OperationType.RESTART, [node.id]);
    try {
      const result = await services.cluster.restartNodeSafe(clusterId, node.id);
      if (result.success) {
        const isAutoRestart =
          result.data?.message?.includes('auto-restart') ||
          result.data?.message?.includes('auto-start') ||
          result.data?.node_results?.some(
            (nr) =>
              nr.message?.includes('auto-restart') ||
              nr.message?.includes('auto-start'),
          );
        if (isAutoRestart) {
          toast.info(t('cluster.nodeRestartSuccessAutoRestart'));
        }
      } else {
        toast.error(result.error || t('cluster.nodeRestartError'));
      }
    } finally {
      setNodeOperating(null);
    }
  };

  const handleViewLogs = (node: NodeInfo) => {
    setLogNodeInfo(node);
    setIsLogDialogOpen(true);
  };

  const handleBatchStart = async () => {
    if (selectedNodeIds.size === 0) {
      toast.warning(t('cluster.selectNodesFirst'));
      return;
    }
    setIsOperating(true);
    const scopeNodeIds = Array.from(selectedNodeIds);
    toast.info(t('cluster.startAccepted'));
    void refreshMainStatusAfterLifecycle(OperationType.START, scopeNodeIds);
    try {
      let hasAutoRestart = false;
      for (const nodeId of scopeNodeIds) {
        const result = await services.cluster.startNodeSafe(clusterId, nodeId);
        if (
          result.data?.message?.includes('auto-restart') ||
          result.data?.message?.includes('auto-start') ||
          result.data?.node_results?.some(
            (nr) =>
              nr.message?.includes('auto-restart') ||
              nr.message?.includes('auto-start'),
          )
        ) {
          hasAutoRestart = true;
        }
      }
      toast.success(
        hasAutoRestart
          ? t('cluster.batchStartSuccessAutoRestart')
          : t('cluster.batchStartSuccess'),
      );
    } finally {
      setIsOperating(false);
    }
  };

  const handleBatchStop = async () => {
    if (selectedNodeIds.size === 0) {
      toast.warning(t('cluster.selectNodesFirst'));
      return;
    }
    setIsOperating(true);
    const scopeNodeIds = Array.from(selectedNodeIds);
    toast.info(t('cluster.stopAccepted'));
    void refreshMainStatusAfterLifecycle(OperationType.STOP, scopeNodeIds);
    try {
      for (const nodeId of scopeNodeIds) {
        await services.cluster.stopNodeSafe(clusterId, nodeId);
      }
      toast.success(t('cluster.batchStopSuccess'));
    } finally {
      setIsOperating(false);
    }
  };

  const handleBatchRestart = async () => {
    if (selectedNodeIds.size === 0) {
      toast.warning(t('cluster.selectNodesFirst'));
      return;
    }
    setIsOperating(true);
    const scopeNodeIds = Array.from(selectedNodeIds);
    pendingRestartSuccessToastRef.current = 'batch';
    toast.info(t('cluster.restartAccepted'));
    void refreshMainStatusAfterLifecycle(OperationType.RESTART, scopeNodeIds);
    try {
      let hasAutoRestart = false;
      let successCount = 0;
      let failedCount = 0;
      for (const nodeId of scopeNodeIds) {
        const result = await services.cluster.restartNodeSafe(
          clusterId,
          nodeId,
        );
        if (!result.success) {
          failedCount += 1;
        } else {
          successCount += 1;
        }
        if (
          result.data?.message?.includes('auto-restart') ||
          result.data?.message?.includes('auto-start') ||
          result.data?.node_results?.some(
            (nr) =>
              nr.message?.includes('auto-restart') ||
              nr.message?.includes('auto-start'),
          )
        ) {
          hasAutoRestart = true;
        }
      }
      if (failedCount > 0) {
        pendingRestartSuccessToastRef.current = null;
        toast.warning(
          t('cluster.batchRestartPartial', {
            success: successCount,
            failed: failedCount,
          }),
        );
      } else if (hasAutoRestart) {
        toast.info(t('cluster.batchRestartSuccessAutoRestart'));
      }
    } finally {
      setIsOperating(false);
    }
  };

  const [k8sPodsError, setK8sPodsError] = useState<string | null>(null);
  const loadK8sPods = useCallback(() => {
    if (!clusterCaps.hasRuntimePods) {
      setK8sPods([]);
      setK8sPodsError(null);
      return;
    }
    setK8sPodsError(null);
    services.cluster
      .getK8sPods(clusterId)
      .then((pods) => {
        setK8sPods(pods);
      })
      .catch((err) => {
        setK8sPodsError(err instanceof Error ? err.message : String(err));
      });
  }, [clusterCaps.hasRuntimePods, clusterId]);

  useEffect(() => {
    loadK8sPods();
  }, [loadK8sPods, lifecyclePollEpoch]);

  if (loading && !cluster) {
    return <ClusterDetailSkeleton />;
  }

  if (!cluster) {
    return (
      <div className='arc-compact flex flex-col items-center gap-4 py-12 text-center'>
        <p className='text-sm text-muted-foreground'>{t('cluster.notFound')}</p>
        <ArcButton
          type='button'
          variant='secondary'
          size='sm'
          onClick={() => router.push('/clusters')}
        >
          <ArrowLeft className='size-3.5' aria-hidden />
          {t('cluster.backToList')}
        </ArcButton>
      </div>
    );
  }

  const canDelete = clusterCaps.isKubernetes
    ? cluster.status !== ClusterStatus.DEPLOYING
    : cluster.status !== ClusterStatus.RUNNING &&
      cluster.status !== ClusterStatus.DEPLOYING;
  const webUIProxyURL = hasWebUI ? `/api/v1/clusters/${clusterId}/webui/` : '';
  const k8sNs = getClusterK8sNamespace(cluster);
  const k8sImage = getClusterK8sImage(cluster);
  const k8sConfigMapName = getClusterConfigMapName(cluster);
  const k8sMasterHttpPort = getClusterMasterHttpPort(cluster);
  const {primaryCfg: k8sPrimaryCfg} = getClusterConfigBlocks(cluster);
  const webUIMasterAddress = clusterCaps.isKubernetes
    ? `${k8sNs || '-'}/${((k8sPrimaryCfg['master_service_name'] || k8sPrimaryCfg['cluster_service_name']) as string | undefined) ?? 'master'}:${k8sMasterHttpPort}`
    : webUINode
      ? `${webUINode.host_ip || webUINode.host_name || '-'}:${webUINode.api_port}`
      : '';

  const renderRuntimeStorageSpec = (
    spec: RuntimeStorageSpec | undefined,
    label: string,
  ) => {
    if (!spec) {
      return (
        <div className='border-t-[0.5px] border-border/80 py-6 text-center text-xs text-muted-foreground'>
          {t('cluster.runtimeStorage.unavailable')}
        </div>
      );
    }
    const kind = spec.kind as 'checkpoint' | 'imap';
    const listing = runtimeStorageListing[kind];
    return (
      <div className='space-y-4 border-t-[0.5px] border-border/80 pt-5 text-sm'>
        <div className='flex flex-wrap items-start justify-between gap-3'>
          <div className='min-w-0 space-y-0.5'>
            <h4 className='text-sm font-semibold text-foreground'>{label}</h4>
            <p className='text-xs text-muted-foreground'>
              {spec.enabled
                ? t('cluster.runtimeStorage.mode', {
                    type: spec.storage_type || '-',
                  })
                : t('cluster.runtimeStorage.disabled')}
            </p>
          </div>
          <div className='flex shrink-0 items-center gap-2'>
            <ArcButton
              type='button'
              variant='secondary'
              size='sm'
              onClick={() => void handleValidateRuntimeStorage(kind)}
              loading={runtimeStorageValidationLoading === kind}
            >
              <Activity className='size-3.5' aria-hidden />
              {t('cluster.runtimeStorage.validate')}
            </ArcButton>
            {spec.kind === 'imap' && spec.cleanup_supported ? (
              <ArcButton
                type='button'
                variant='secondary'
                size='sm'
                onClick={() => setImapCleanupOpen(true)}
                loading={imapCleanupRunning}
              >
                <Trash2 className='size-3.5' aria-hidden />
                {t('cluster.runtimeStorage.cleanupImap')}
              </ArcButton>
            ) : null}
          </div>
        </div>

        <dl className='grid grid-cols-2 gap-x-6 gap-y-3 text-xs xl:grid-cols-4'>
          <div className='min-w-0 space-y-1'>
            <dt className='text-muted-foreground'>
              {t('cluster.runtimeStorage.path')}
            </dt>
            <dd
              className='truncate font-mono font-medium text-foreground'
              title={spec.namespace || '-'}
            >
              {spec.namespace || '-'}
            </dd>
          </div>
          <div className='min-w-0 space-y-1'>
            <dt className='text-muted-foreground'>
              {t('cluster.runtimeStorage.endpoint')}
            </dt>
            <dd
              className='truncate font-mono font-medium text-foreground'
              title={spec.endpoint || '-'}
            >
              {spec.endpoint || '-'}
            </dd>
          </div>
          <div className='min-w-0 space-y-1'>
            <dt className='text-muted-foreground'>
              {t('cluster.runtimeStorage.bucket')}
            </dt>
            <dd
              className='truncate font-mono font-medium text-foreground'
              title={spec.bucket || '-'}
            >
              {spec.bucket || '-'}
            </dd>
          </div>
          <div className='min-w-0 space-y-1'>
            <dt className='text-muted-foreground'>
              {t('cluster.runtimeStorage.size')}
            </dt>
            <dd className='font-mono font-medium tabular-nums'>
              {spec.size_available
                ? formatBytes(spec.total_size_bytes)
                : t('cluster.runtimeStorage.remoteSizeUnavailable')}
            </dd>
          </div>
        </dl>

        {spec.warning ? (
          <ArcAlert tone='warning' title={spec.warning} />
        ) : null}

        {runtimeStorageValidation[kind] ? (
          <div className='space-y-2 border-t-[0.5px] border-border/80 pt-4'>
            <div className='flex items-center justify-between gap-2'>
              <span className='text-xs font-semibold text-foreground'>
                {t('cluster.runtimeStorage.validateResult')}
              </span>
              <SoftChip
                tone={
                  runtimeStorageValidation[kind]?.success ? 'emerald' : 'rose'
                }
              >
                {runtimeStorageValidation[kind]?.success
                  ? t('cluster.runtimeStorage.passed')
                  : t('cluster.runtimeStorage.failed')}
              </SoftChip>
            </div>
            {runtimeStorageValidation[kind]?.warning ? (
              <p className='text-xs text-muted-foreground'>
                {runtimeStorageValidation[kind]?.warning}
              </p>
            ) : null}
            <div className='divide-y-[0.5px] divide-border/70'>
              {runtimeStorageValidation[kind]?.hosts?.map((host) => (
                <div
                  key={`${spec.kind}-validate-${host.host_id}`}
                  className='flex items-start justify-between gap-3 py-2 text-xs'
                >
                  <div className='min-w-0'>
                    <div className='font-medium text-foreground'>
                      {host.host_name || host.host_id}
                    </div>
                    <div
                      className='truncate text-muted-foreground'
                      title={host.message}
                    >
                      {host.message}
                    </div>
                  </div>
                  <SoftChip tone={host.success ? 'emerald' : 'rose'}>
                    {host.success
                      ? t('cluster.runtimeStorage.passed')
                      : t('cluster.runtimeStorage.failed')}
                  </SoftChip>
                </div>
              ))}
            </div>
          </div>
        ) : null}

        {spec.nodes && spec.nodes.length > 0 ? (
          <div className='divide-y-[0.5px] divide-border/70 border-t-[0.5px] border-border/80 pt-2'>
            {spec.nodes.map((node) => (
              <div
                key={`${spec.kind}-${node.host_id}-${node.node_id}`}
                className='flex items-center justify-between gap-4 py-2 text-xs'
              >
                <div className='min-w-0 flex-1'>
                  <div className='font-medium text-foreground'>
                    {node.host_name}
                  </div>
                  <div
                    className='truncate font-mono text-muted-foreground'
                    title={node.path || '-'}
                  >
                    {node.path || '-'}
                  </div>
                </div>
                <div className='shrink-0 text-right tabular-nums'>
                  <div className='font-mono font-medium'>
                    {formatBytes(node.size_bytes)}
                  </div>
                  <div className='text-muted-foreground'>
                    {node.message ||
                      (node.exists
                        ? t('cluster.runtimeStorage.pathExists')
                        : t('cluster.runtimeStorage.pathMissing'))}
                  </div>
                </div>
              </div>
            ))}
          </div>
        ) : null}

        {!(clusterIsK8s && !spec.external) ? (
        <div className='border-t-[0.5px] border-border/80 pt-4'>
          <RuntimeStorageFileExplorer
            flat
            clusterId={clusterId}
            kind={kind}
            spec={spec}
            listing={listing}
            loading={runtimeStorageListingLoading === kind}
            currentPath={runtimeStorageBrowsePath[kind]}
            onNavigate={(path) => void loadRuntimeStorageList(kind, path)}
            onRefresh={() =>
              void loadRuntimeStorageList(
                kind,
                runtimeStorageBrowsePath[kind] || spec.namespace,
                true,
              )
            }
            onPreviewFile={(path) =>
              void handlePreviewRuntimeStorage(kind, path)
            }
            previewLoadingKey={runtimeStoragePreviewLoading}
            onInspectCheckpoint={
              kind === 'checkpoint'
                ? (path) => void handleInspectCheckpoint(path)
                : undefined
            }
            inspectCheckpointLoadingPath={checkpointInspectLoading}
            onInspectIMAPWAL={
              kind === 'imap'
                ? (path) => void handleInspectIMAPWAL(path)
                : undefined
            }
            inspectIMAPWALLoadingPath={imapInspectLoading}
          />
        </div> ) : null}
      </div>
    );
  };

  const runtimeViewOptions: Array<{value: RuntimeSubView; label: string}> = [
    {value: 'checkpoint', label: t('cluster.list.runtimeViews.checkpoint')},
    {value: 'imap', label: t('cluster.list.runtimeViews.imap')},
    ...(clusterCaps.supportsCompanionProxy
      ? [{value: 'proxy' as const, label: t('cluster.list.runtimeViews.proxy')}]
      : []),
    ...(hasWebUI
      ? [{value: 'webui' as const, label: t('cluster.list.runtimeViews.webui')}]
      : []),
  ];

  const headerMoreItems = [
    {
      label: t('cluster.openDiagnostics'),
      icon: <Bug className='size-3.5' aria-hidden />,
      onSelect: () =>
        router.push(
          `/diagnostics?tab=errors&cluster_id=${clusterId}&source=cluster-detail`,
        ),
    },
    ...(clusterCaps.supportsLifecycleOps
      ? [
          {
            label: t('stUpgrade.entry'),
            icon: <Activity className='size-3.5' aria-hidden />,
            onSelect: () => {
              if (clusterCaps.isKubernetes) {
                setK8sUpgradeOpen(true);
              } else {
                router.push(`/clusters/${clusterId}/upgrade/prepare`);
              }
            },
          },
        ]
      : []),
    ...(clusterCaps.canEdit
      ? [
          {
            label: t('common.edit'),
            icon: <Pencil className='size-3.5' aria-hidden />,
            onSelect: () => setIsEditDialogOpen(true),
          },
        ]
      : []),
    {
      label: t('common.delete'),
      icon: <Trash2 className='size-3.5' aria-hidden />,
      disabled: !canDelete,
      destructive: true,
      separatorBefore: true,
      onSelect: () => setIsDeleteDialogOpen(true),
    },
  ];

  return (
    <div className='arc-compact space-y-4' data-testid='cluster-detail-page'>
      <TableLoadingBar loading={refreshing} />

      <WorkspaceHeader
        breadcrumbs={[
          {label: t('cluster.title'), href: '/clusters'},
          {label: cluster.name},
        ]}
        icon={<Layers />}
        title={cluster.name}
        badge={
          <div className='flex flex-wrap items-center gap-1.5'>
            <ClusterStatusChip
              cluster={{
                infra_type: cluster.infra_type,
                auto_registered: cluster.auto_registered,
                status: cluster.status,
                online_nodes:
                  clusterStatus?.online_nodes ?? cluster.online_nodes,
                health_status:
                  clusterStatus?.health_status ?? cluster.health_status,
              }}
            />
            {cluster.version ? (
              <NeutralChip className='font-mono tabular-nums'>
                v{cluster.version}
              </NeutralChip>
            ) : null}
          </div>
        }
        actions={
          <div className='flex flex-wrap items-center gap-1.5'>
            <ClusterActions
              cluster={cluster}
              onRestartConfirmed={() => {
                pendingRestartSuccessToastRef.current = 'cluster';
                void refreshMainStatusAfterLifecycle(OperationType.RESTART);
              }}
              onOperationComplete={(operation) => {
                if (operation === OperationType.RESTART) {
                  return;
                }
                void refreshMainStatusAfterLifecycle(operation);
              }}
            />
            <ArcButton
              type='button'
              variant='secondary'
              size='sm'
              iconOnly
              onClick={() => void handleRefresh()}
              disabled={refreshing}
              aria-label={t('common.refresh')}
              title={t('common.refresh')}
            >
              <RefreshCw
                className={`size-3.5 ${refreshing ? 'animate-spin' : ''}`}
                aria-hidden
              />
            </ArcButton>
            <ArcDropdownMenu
              items={headerMoreItems}
              trigger={
                <ArcButton
                  type='button'
                  variant='secondary'
                  size='sm'
                  iconOnly
                  aria-label={t('common.moreActions')}
                  title={t('common.moreActions')}
                >
                  <MoreHorizontal className='size-4' aria-hidden />
                </ArcButton>
              }
            />
          </div>
        }
      />

      {clusterCaps.isK8sAppInstance &&
      (cluster.parent_cluster_id || cluster.source_job_instance_id) ? (
        <div
          className='flex flex-wrap items-center gap-2 rounded-[var(--radius-control)] border-[0.5px] border-border/80 bg-muted/30 px-3 py-2 text-xs'
          data-testid='k8s-app-instance-provenance'
        >
          <SoftChip tone='amber'>{t('cluster.k8s.appInstanceBadge')}</SoftChip>
          {cluster.parent_cluster_id ? (
            <ArcButton
              type='button'
              size='sm'
              variant='secondary'
              onClick={() =>
                router.push(`/clusters/${cluster.parent_cluster_id}`)
              }
            >
              {t('cluster.k8s.appParentTemplate')} #{cluster.parent_cluster_id}
            </ArcButton>
          ) : null}
          {cluster.source_job_instance_id ? (
            <ArcButton
              type='button'
              size='sm'
              variant='secondary'
              onClick={() =>
                router.push(`/sync?job=${cluster.source_job_instance_id}`)
              }
            >
              {t('cluster.k8s.appOpenSourceJob')} #
              {cluster.source_job_instance_id}
            </ArcButton>
          ) : null}
        </div>
      ) : null}

      {monitoringOverview &&
      monitoringOverview.stats.active_alerts_1h > 0 &&
      dismissedAlertCount !== monitoringOverview.stats.active_alerts_1h ? (
        <ArcAlert
          tone='danger'
          title={t('cluster.activeAlertsBanner.title', {
            count: monitoringOverview.stats.active_alerts_1h,
          })}
          onDismiss={dismissAlertsBanner}
        >
          <div className='mt-1 flex flex-wrap items-center justify-between gap-2'>
            <span className='text-xs text-muted-foreground'>
              {monitoringOverview.stats.restart_failed_events_24h > 0
                ? t('cluster.activeAlertsBanner.description', {
                    restartFailed:
                      monitoringOverview.stats.restart_failed_events_24h,
                  })
                : t('cluster.activeAlertsBanner.descriptionGeneric', {
                    count: monitoringOverview.stats.active_alerts_1h,
                  })}
            </span>
            <ArcButton
              type='button'
              variant='secondary'
              size='sm'
              onClick={() =>
                router.push(`/monitoring?tab=alerts&cluster_id=${clusterId}`)
              }
            >
              {t('cluster.activeAlertsBanner.action')}
            </ArcButton>
          </div>
        </ArcAlert>
      ) : null}

      <ArcTabs
        value={activeTab}
        onValueChange={(value) => requestRouteChange(value as ClusterDetailTab)}
        className='space-y-4'
      >
        <ArcTabsList>
          {CLUSTER_DETAIL_TABS.map((tabKey) => (
            <ArcTabsTrigger
              key={tabKey}
              value={tabKey}
              data-testid={`cluster-detail-tab-${tabKey}`}
            >
              {t(`cluster.detailTabs.${tabKey}`)}
            </ArcTabsTrigger>
          ))}
        </ArcTabsList>

        <ArcTabsContent value='overview'>
          {activeTab === 'overview' ? (
            <ClusterOverviewTab
              cluster={cluster}
              clusterStatus={clusterStatus}
              k8sPods={k8sPods}
              k8sPodsError={k8sPodsError}
              onRetryK8sPods={loadK8sPods}
              nodes={nodes}
              nodeJavaRuntimes={nodeJavaRuntimes}
              webUINode={webUINode}
              enableHTTP={runtimeConfig.enableHTTP}
              jobLogMode={runtimeConfig.jobLogMode}
              logModeSwitching={logModeSwitching}
              runtimeStorage={runtimeStorage}
              stxJavaProxy={stxJavaProxy}
              eventChannel={eventChannel}
              monitoringOverview={monitoringOverview}
              diagnosticsGroupTotal={diagnosticsGroupTotal}
              inspectionStarting={inspectionStarting}
              onSwitchJobLogMode={handleSwitchJobLogMode}
              onGoNodes={() => requestRouteChange('nodes')}
              onGoConfigs={() => requestRouteChange('configs')}
              onGoRuntime={(view) => requestRouteChange('runtime', view)}
              onGoOps={() => requestRouteChange('ops')}
              onOpenMonitoring={() =>
                router.push(`/monitoring?tab=alerts&cluster_id=${clusterId}`)
              }
              onOpenDiagnostics={() =>
                router.push(`/diagnostics?tab=errors&cluster_id=${clusterId}`)
              }
              onStartInspection={() => void handleStartInspection()}
            />
          ) : null}
        </ArcTabsContent>

        <ArcTabsContent value='nodes'>
          {activeTab === 'nodes' && clusterCaps.supportsAppRuns ? (
            <div className='px-1 py-2'>
              <K8sAppRunsPanel clusterId={clusterId} />
            </div>
          ) : null}
          {activeTab === 'nodes' && clusterCaps.hasRuntimePods ? (
            <div className='px-1 py-2'>
              <K8sNodesPanel
                clusterId={clusterId}
                cluster={cluster}
                refreshTrigger={lifecyclePollEpoch}
                onAfterMutate={() => void loadClusterData({silent: true})}
              />
            </div>
          ) : null}
          {activeTab === 'nodes' && clusterCaps.isBareMetal ? (
            <ClusterNodesTab
              clusterId={clusterId}
              nodes={nodes}
              refreshing={refreshing}
              isOperating={isOperating}
              nodeOperating={nodeOperating}
              selectedNodeIds={selectedNodeIds}
              nodeJavaRuntimes={nodeJavaRuntimes}
              runningScaleOperation={runningScaleOperation}
              onToggleNodeSelection={toggleNodeSelection}
              onToggleAllNodes={toggleAllNodes}
              onClearSelection={() => setSelectedNodeIds(new Set())}
              onAddNode={() => setIsAddNodeDialogOpen(true)}
              onOpenScaleProgress={() => setScaleProgressOpen(true)}
              onBatchOp={(op) => setConfirmBatchOp(op)}
              onNodeOp={(op, node) => setConfirmNodeOp({op, node})}
              onViewLogs={handleViewLogs}
              onEditNode={openEditNodeDialog}
              onRemoveNode={(node) => setNodeToRemove(node)}
              onMainStatusRefresh={refreshMainStatusFromEvents}
              lifecyclePollEpoch={lifecyclePollEpoch}
            />
          ) : null}
        </ArcTabsContent>

        <ArcTabsContent value='configs' className='space-y-4'>
          {activeTab === 'configs' ? (
            <>
              <ClusterConfigs
                clusterId={clusterId}
                deploymentMode={cluster.deployment_mode}
                onConfigChanged={handleConfigChanged}
                isKubernetes={clusterCaps.isKubernetes}
                isK8sAppTemplate={clusterCaps.isK8sAppTemplate}
                k8sConfigMapName={k8sConfigMapName || undefined}
              />
              {clusterCaps.supportsEventChannel ? (
                <EngineEventChannelCard
                  clusterId={clusterId}
                  onConfigChanged={handleConfigChanged}
                />
              ) : null}
            </>
          ) : null}
        </ArcTabsContent>

        <ArcTabsContent value='plugins'>
          {activeTab === 'plugins' ? (
            <ClusterPlugins clusterId={clusterId} />
          ) : null}
        </ArcTabsContent>

        <ArcTabsContent value='runtime' className='space-y-4'>
          {activeTab === 'runtime' ? (
            <div className='space-y-4' data-testid='cluster-runtime-panel'>
              <div className='flex flex-wrap items-center justify-between gap-2'>
                <SegmentedControl
                  label={t('cluster.list.runtimeViews.label')}
                  value={runtimeView}
                  onValueChange={(v) =>
                    requestRouteChange('runtime', v as RuntimeSubView)
                  }
                  options={runtimeViewOptions}
                />

                {runtimeView === 'checkpoint' || runtimeView === 'imap' ? (
                  <ArcButton
                    type='button'
                    variant='secondary'
                    size='sm'
                    iconOnly
                    onClick={() => void loadRuntimeStorage(true)}
                    disabled={runtimeStorageLoading}
                    aria-label={t('common.refresh')}
                    title={t('common.refresh')}
                  >
                    <RefreshCw
                      className={`size-3.5 ${runtimeStorageLoading ? 'animate-spin' : ''}`}
                      aria-hidden
                    />
                  </ArcButton>
                ) : runtimeView === 'proxy' ? (
                  <ArcButton
                    type='button'
                    variant='secondary'
                    size='sm'
                    iconOnly
                    onClick={() => void loadStxJavaProxyStatus()}
                    disabled={stxJavaProxyLoading}
                    aria-label={t('common.refresh')}
                    title={t('common.refresh')}
                    data-testid='stx-java-proxy-refresh'
                  >
                    <RefreshCw
                      className={`size-3.5 ${stxJavaProxyLoading ? 'animate-spin' : ''}`}
                      aria-hidden
                    />
                  </ArcButton>
                ) : null}
              </div>

              {runtimeView === 'checkpoint' || runtimeView === 'imap' ? (
                <div className='overflow-hidden rounded-(--radius-panel) border border-(--border) bg-card'>
                  <TableLoadingBar
                    loading={
                      runtimeStorageLoading ||
                      runtimeStorageListingLoading !== null
                    }
                  />
                  <div className='space-y-5 px-6 py-5'>
                    <div className='space-y-1'>
                      <h3 className='text-sm font-semibold text-foreground'>
                        {t('cluster.runtimeStorage.title')}
                      </h3>
                      <p className='truncate text-xs text-muted-foreground'>
                        {t('cluster.runtimeStorage.configSource', {
                          source:
                            runtimeStorage?.config_source ||
                            (clusterCaps.isK8sAppTemplate
                              ? t(
                                  `cluster.k8s.configSource_${getClusterAppConfigSource(cluster).mode || 'image_default'}`,
                                )
                              : '-'),
                        })}
                      </p>
                    </div>

                    {!supportsClusterRuntimeStorageQuery(cluster) ||
                    (clusterCaps.isApplication &&
                      !runtimeStorageLoading &&
                      !runtimeStorage) ? (
                      <div
                        className='space-y-3 border-t-[0.5px] border-border/80 pt-5'
                        data-testid='runtime-storage-app-notice'
                      >
                        <ArcAlert
                          tone='info'
                          title={t('cluster.k8s.appRuntimeStorageNoticeTitle')}
                        >
                          {clusterCaps.isK8sAppTemplate
                            ? t('cluster.k8s.appRuntimeStorageImageDefaultHint')
                            : t('cluster.k8s.appInstanceRuntimeStorageHint')}
                        </ArcAlert>
                        {clusterCaps.isK8sAppTemplate ? (
                          <div>
                            <ArcButton
                              type='button'
                              variant='secondary'
                              size='sm'
                              onClick={() => requestRouteChange('configs')}
                            >
                              {t('cluster.detailTabs.configs')}
                            </ArcButton>
                          </div>
                        ) : null}
                      </div>
                    ) : runtimeStorageLoading && !runtimeStorage ? (
                      <div className='space-y-3 border-t-[0.5px] border-border/80 pt-5'>
                        <Skeleton className='h-8 w-full' />
                        <Skeleton className='h-40 w-full' />
                      </div>
                    ) : (
                      <div className='space-y-5 border-t-[0.5px] border-border/80 pt-5'>
                        <RuntimeStorageEditor
                          clusterId={clusterId}
                          kind={runtimeView}
                          spec={
                            runtimeView === 'checkpoint'
                              ? runtimeStorage?.configured_checkpoint ||
                                runtimeStorage?.checkpoint
                              : runtimeStorage?.configured_imap ||
                                runtimeStorage?.imap
                          }
                          onApplied={() => void loadRuntimeStorage()}
                        />
                        {runtimeView === 'checkpoint'
                          ? renderRuntimeStorageSpec(
                              runtimeStorage?.checkpoint,
                              t('installer.checkpointConfig'),
                            )
                          : renderRuntimeStorageSpec(
                              runtimeStorage?.imap,
                              t('installer.runtimeStorage.imapTitle'),
                            )}
                      </div>
                    )}
                  </div>
                </div>
              ) : null}

              {runtimeView === 'proxy' ? (
                <div
                  className='overflow-hidden rounded-(--radius-panel) border border-(--border) bg-card'
                  data-testid='stx-java-proxy-card'
                >
                  <TableLoadingBar loading={stxJavaProxyLoading} />
                  <div className='px-6 py-5'>
                    <div className='flex flex-wrap items-center justify-between gap-3 pb-4'>
                      <div className='flex items-center gap-1.5'>
                        <h3 className='text-sm font-semibold text-foreground'>
                          {t('cluster.stxJavaProxy.title')}
                        </h3>
                        <Tooltip content={t('cluster.stxJavaProxy.description')} side='top'>
                          <button
                              type='button'
                              className='text-muted-foreground/70 hover:text-foreground'
                              aria-label={t('cluster.stxJavaProxy.description')}
                            >
                              <HelpCircle className='size-3.5' />
                            </button>
                        </Tooltip>
                      </div>
                      <SoftChip
                        tone={
                          stxJavaProxy?.healthy
                            ? 'emerald'
                            : stxJavaProxy?.running
                              ? 'amber'
                              : 'muted'
                        }
                      >
                        {stxJavaProxy?.healthy
                          ? t('cluster.stxJavaProxy.healthy')
                          : stxJavaProxy?.running
                            ? t('cluster.stxJavaProxy.unhealthy')
                            : t('cluster.stxJavaProxy.stopped')}
                      </SoftChip>
                    </div>

                    {stxJavaProxyLoading && !stxJavaProxy ? (
                      <div className='space-y-3 border-t-[0.5px] border-border/80 pt-4'>
                        <Skeleton className='h-20 w-full' />
                        <Skeleton className='h-9 w-64' />
                      </div>
                    ) : (
                      <>
                        <dl className='grid grid-cols-2 gap-x-6 gap-y-4 border-t-[0.5px] border-border/80 py-5 text-xs xl:grid-cols-4'>
                          <div className='min-w-0 space-y-1'>
                            <dt className='text-muted-foreground'>
                              {t('cluster.stxJavaProxy.deploymentNode')}
                            </dt>
                            <dd className='truncate font-medium text-foreground'>
                              {stxJavaProxy?.host_name || '-'}
                              {stxJavaProxy?.role
                                ? ` (${t(`cluster.roles.${getRoleTranslationKey(stxJavaProxy.role)}`)})`
                                : ''}
                            </dd>
                          </div>
                          <div className='min-w-0 space-y-1'>
                            <dt className='text-muted-foreground'>
                              {t('cluster.stxJavaProxy.endpoint')}
                            </dt>
                            <dd
                              className='truncate font-mono font-medium tabular-nums'
                              title={stxJavaProxy?.endpoint || '-'}
                            >
                              {stxJavaProxy?.endpoint || '-'}
                            </dd>
                          </div>
                          <div className='min-w-0 space-y-1'>
                            <dt className='text-muted-foreground'>
                              {t('cluster.stxJavaProxy.pid')}
                            </dt>
                            <dd className='font-mono font-medium tabular-nums'>
                              {stxJavaProxy?.pid ?? '-'}
                            </dd>
                          </div>
                          <div className='min-w-0 space-y-1'>
                            <dt className='text-muted-foreground'>
                              {t('cluster.stxJavaProxy.logPath')}
                            </dt>
                            <dd
                              className='truncate font-mono font-medium'
                              title={stxJavaProxy?.log_path || '-'}
                            >
                              {stxJavaProxy?.log_path?.trim()
                                ? stxJavaProxy.log_path
                                : '-'}
                            </dd>
                          </div>
                          <div className='min-w-0 space-y-1'>
                            <dt className='text-muted-foreground'>
                              {t('cluster.stxJavaProxy.jvmMemoryMax')}
                            </dt>
                            <dd className='font-mono font-medium tabular-nums'>
                              {stxJavaProxy?.jvm_memory?.maxMemoryMb
                                ? `${stxJavaProxy.jvm_memory.maxMemoryMb} MB`
                                : '512 MB'}
                            </dd>
                          </div>
                          <div className='min-w-0 space-y-1'>
                            <dt className='text-muted-foreground'>
                              {t('cluster.stxJavaProxy.jvmMemoryUsage')}
                            </dt>
                            <dd className='font-mono font-medium tabular-nums'>
                              {stxJavaProxy?.jvm_memory?.usedMemoryBytes != null
                                ? `${Math.round(stxJavaProxy.jvm_memory.usedMemoryBytes / (1024 * 1024))} MB / ${Math.round((stxJavaProxy.jvm_memory.totalMemoryBytes || 0) / (1024 * 1024))} MB`
                                : '-'}
                            </dd>
                          </div>
                          <div className='col-span-2 min-w-0 space-y-1'>
                            <dt className='text-muted-foreground'>
                              {t('cluster.stxJavaProxy.jvmOpts')}
                            </dt>
                            <dd
                              className='truncate font-mono font-medium'
                              title={
                                stxJavaProxy?.jvm_opts ||
                                t('cluster.stxJavaProxy.jvmOptsDefault')
                              }
                            >
                              {stxJavaProxy?.jvm_opts?.trim()
                                ? stxJavaProxy.jvm_opts
                                : t('cluster.stxJavaProxy.jvmOptsDefault')}
                            </dd>
                          </div>
                        </dl>

                        <div
                          className='border-t-[0.5px] border-border/80 py-4 text-xs text-muted-foreground'
                          data-testid='stx-java-proxy-status-message'
                        >
                          {!stxJavaProxy
                            ? t('cluster.stxJavaProxy.noStatus')
                            : stxJavaProxy.message?.trim()
                              ? stxJavaProxy.message
                              : stxJavaProxy.healthy
                                ? t('cluster.stxJavaProxy.healthyReadyHint')
                                : stxJavaProxy.running
                                  ? t('cluster.stxJavaProxy.unhealthy')
                                  : t('cluster.stxJavaProxy.stopped')}
                        </div>

                        <div className='flex flex-wrap gap-2 border-t-[0.5px] border-border/80 pt-4'>
                          <ArcButton
                            type='button'
                            variant='secondary'
                            size='sm'
                            onClick={handleOpenStxJavaProxyConfig}
                            disabled={
                              stxJavaProxyLoading ||
                              stxJavaProxyOperating !== null
                            }
                            data-testid='stx-java-proxy-config-btn'
                          >
                            <SlidersHorizontal className='size-3.5' aria-hidden />
                            {t('cluster.stxJavaProxy.configureMemory')}
                          </ArcButton>
                          <ArcButton
                            type='button'
                            variant='secondary'
                            size='sm'
                            onClick={() => void handlePreviewStxJavaProxyLog()}
                            disabled={stxJavaProxyLoading}
                            loading={stxJavaProxyLogLoading}
                            data-testid='stx-java-proxy-view-log'
                          >
                            <FileText className='size-3.5' aria-hidden />
                            {t('cluster.stxJavaProxy.viewRuntimeLog')}
                          </ArcButton>
                          <ArcButton
                            type='button'
                            variant='secondary'
                            size='sm'
                            onClick={() =>
                              void handleStxJavaProxyOperation('start')
                            }
                            disabled={stxJavaProxyOperating !== null}
                            loading={stxJavaProxyOperating === 'start'}
                            data-testid='stx-java-proxy-start'
                          >
                            <Play className='size-3.5' aria-hidden />
                            {t('cluster.stxJavaProxy.start')}
                          </ArcButton>
                          <ArcButton
                            type='button'
                            variant='secondary'
                            size='sm'
                            onClick={() =>
                              void handleStxJavaProxyOperation('restart')
                            }
                            disabled={stxJavaProxyOperating !== null}
                            loading={stxJavaProxyOperating === 'restart'}
                            data-testid='stx-java-proxy-restart'
                          >
                            <RotateCcw className='size-3.5' aria-hidden />
                            {t('cluster.stxJavaProxy.restart')}
                          </ArcButton>
                          <ArcButton
                            type='button'
                            variant='secondary'
                            size='sm'
                            onClick={() =>
                              void handleStxJavaProxyOperation('stop')
                            }
                            disabled={stxJavaProxyOperating !== null}
                            loading={stxJavaProxyOperating === 'stop'}
                            data-testid='stx-java-proxy-stop'
                          >
                            <Square className='size-3.5' aria-hidden />
                            {t('cluster.stxJavaProxy.stop')}
                          </ArcButton>
                        </div>
                      </>
                    )}
                  </div>
                </div>
              ) : null}

              {runtimeView === 'webui' && hasWebUI ? (
                <div className='overflow-hidden rounded-(--radius-panel) border border-(--border) bg-card'>
                  <div className='flex flex-wrap items-center justify-between gap-3 border-b-[0.5px] border-border/80 px-5 py-3.5'>
                    <div className='flex min-w-0 items-center gap-2'>
                      <MonitorSmartphone
                        className='size-4 shrink-0 text-primary'
                        aria-hidden
                      />
                      <span className='text-sm font-semibold whitespace-nowrap'>
                        {t('cluster.webUiTitle')}
                      </span>
                      <Tooltip content={<>{t('cluster.webUiMasterAddressTip', {
                            address: webUIMasterAddress,
                          })}</>} side='top'>
                          <button
                            type='button'
                            className='min-w-0 rounded-md focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring'
                            aria-label={t('cluster.webUiMasterAddressTip', {
                              address: webUIMasterAddress,
                            })}
                            data-testid='cluster-webui-master-address-trigger'
                          >
                            <span
                              className='block max-w-[260px] cursor-help truncate rounded-md bg-muted/50 px-2 py-0.5 font-mono text-[11px] tabular-nums'
                              data-testid='cluster-webui-master-address'
                            >
                              {webUIMasterAddress}
                            </span>
                          </button>
                        </Tooltip>
                    </div>
                    <SeaTunnelObserveMenu
                      clusterId={clusterId}
                      variant='button'
                      className='shrink-0'
                      triggerHint={t('cluster.webUiHint')}
                    />
                  </div>
                  <iframe
                    key={webUIProxyURL}
                    title='SeaTunnel Web UI'
                    src={webUIProxyURL}
                    className='h-[860px] w-full border-0 bg-background'
                    sandbox='allow-scripts allow-same-origin allow-forms allow-popups allow-downloads'
                    referrerPolicy='strict-origin-when-cross-origin'
                  />
                </div>
              ) : null}
            </div>
          ) : null}
        </ArcTabsContent>

        <ArcTabsContent value='ops'>
          {activeTab === 'ops' ? (
            <ClusterOpsTab
              clusterId={clusterId}
              clusterName={cluster.name}
              view={opsView}
              onViewChange={(view) => requestRouteChange('ops', view)}
              onGuardDirtyChange={setGuardDirty}
              diagnosticsGroups={diagnosticsGroups}
              diagnosticsGroupTotal={diagnosticsGroupTotal}
              diagnosticsLoading={diagnosticsLoading}
              inspectionStarting={inspectionStarting}
              onStartInspection={() => void handleStartInspection()}
              upgradeTasks={upgradeTasks}
              upgradeTasksLoading={upgradeTasksLoading}
              upgradeTasksPage={upgradeTasksPage}
              upgradeTasksPageSize={upgradeTasksPageSize}
              upgradeTasksTotal={upgradeTasksTotal}
              onUpgradeTasksPageChange={setUpgradeTasksPage}
              onOpenUpgradeTask={openUpgradeTaskDetail}
              isKubernetes={clusterCaps.isKubernetes}
              supportsUpgradeImage={
                clusterCaps.supportsUpgradeImage || clusterCaps.isBareMetal
              }
              supportsAgentMonitorConfig={clusterCaps.supportsAgentMonitorConfig}
              onOpenK8sUpgrade={() => setK8sUpgradeOpen(true)}
            />
          ) : null}
        </ArcTabsContent>
      </ArcTabs>

      {clusterCaps.supportsUpgradeImage ? (
        <K8sUpgradeImageDialog
          open={k8sUpgradeOpen}
          onOpenChange={setK8sUpgradeOpen}
          clusterId={clusterId}
          currentImage={k8sImage}
          onUpgraded={() => {
            void loadClusterData({silent: true});
            setLifecyclePollEpoch((n) => n + 1);
          }}
        />
      ) : null}

      <DirtyCloseDialog
        open={pendingRoute !== null}
        onDiscard={commitPendingRoute}
        onKeepEditing={() => setPendingRoute(null)}
      />

      {clusterCaps.isK8sAppTemplate ? (
        <K8sAppTemplateDialog
          open={isEditDialogOpen}
          onOpenChange={setIsEditDialogOpen}
          template={cluster}
          onSuccess={handleClusterUpdated}
        />
      ) : (
        <EditClusterDialog
          open={isEditDialogOpen}
          onOpenChange={setIsEditDialogOpen}
          cluster={cluster}
          onSuccess={handleClusterUpdated}
        />
      )}

      <AddNodeDialog
        open={isAddNodeDialogOpen}
        onOpenChange={(next) => {
          setIsAddNodeDialogOpen(next);
          if (!next) {
            void loadRunningScaleOperation();
          }
        }}
        clusterId={clusterId}
        deploymentMode={cluster.deployment_mode}
        clusterConfig={cluster.config}
        clusterInstallDir={cluster.install_dir}
        existingNodes={nodes}
        onSuccess={handleNodeAdded}
      />

      <EditNodeDialog
        open={isEditNodeDialogOpen}
        onOpenChange={setIsEditNodeDialogOpen}
        node={nodeToEdit}
        deploymentMode={cluster.deployment_mode}
        clusterConfig={cluster.config}
        clusterInstallDir={cluster.install_dir}
        onSuccess={handleNodeEdited}
      />

      <ConfirmDialog
        open={isDeleteDialogOpen}
        onOpenChange={(open) => {
          setIsDeleteDialogOpen(open);
          if (!open) {
            setForceDelete(false);
          }
        }}
        title={t('cluster.deleteCluster')}
        description={t('cluster.deleteConfirm', {name: cluster.name})}
        cancelLabel={t('common.cancel')}
        confirmLabel={t('common.delete')}
        confirmVariant='danger'
        onConfirm={handleDelete}
      >
        <p className='text-sm text-muted-foreground'>
          {t('cluster.deleteConfirmWarning')}
        </p>
        <ArcCheckbox
          checked={forceDelete}
          onCheckedChange={(v) => setForceDelete(v === true)}
          label={t('cluster.forceDeleteOption')}
        />
      </ConfirmDialog>

      <RemoveNodeDialog
        clusterId={clusterId}
        node={nodeToRemove}
        onOpenChange={(next) => {
          if (!next) {
            setNodeToRemove(null);
            void loadRunningScaleOperation();
          }
        }}
        onRemoved={handleNodeRemoved}
      />

      <ArcDialog
        open={scaleProgressOpen && runningScaleOperation !== null}
        onOpenChange={setScaleProgressOpen}
      >
        <ArcDialogContent
          title={
            runningScaleOperation
              ? t(`cluster.scale.kind.${runningScaleOperation.kind}`)
              : ''
          }
          className='arc-compact w-[min(92vw,680px)]!'
        >
          {runningScaleOperation ? (
            <div className='max-h-[64vh] overflow-y-auto pr-1'>
              <ScaleOperationProgress
                clusterId={clusterId}
                operationId={runningScaleOperation.id}
                initial={runningScaleOperation}
                onFinished={handleRunningScaleFinished}
              />
            </div>
          ) : null}
        </ArcDialogContent>
      </ArcDialog>

      <ConfirmDialog
        open={!!confirmBatchOp}
        onOpenChange={(open) => {
          if (!open) {
            setConfirmBatchOp(null);
          }
        }}
        title={
          confirmBatchOp === 'start'
            ? t('cluster.batchStartConfirmTitle')
            : confirmBatchOp === 'stop'
              ? t('cluster.batchStopConfirmTitle')
              : confirmBatchOp === 'restart'
                ? t('cluster.batchRestartConfirmTitle')
                : ''
        }
        description={
          confirmBatchOp === 'start'
            ? t('cluster.batchStartConfirmMessage', {
                count: selectedNodeIds.size,
              })
            : confirmBatchOp === 'stop'
              ? t('cluster.batchStopConfirmMessage', {
                  count: selectedNodeIds.size,
                })
              : confirmBatchOp === 'restart'
                ? t('cluster.batchRestartConfirmMessage', {
                    count: selectedNodeIds.size,
                  })
                : ''
        }
        cancelLabel={t('common.cancel')}
        confirmLabel={
          confirmBatchOp === 'start'
            ? t('cluster.start')
            : confirmBatchOp === 'stop'
              ? t('cluster.stop')
              : t('cluster.restart')
        }
        confirmVariant={confirmBatchOp === 'stop' ? 'danger' : 'primary'}
        onConfirm={() => {
          const op = confirmBatchOp;
          setConfirmBatchOp(null);
          if (op === 'start') {
            void handleBatchStart();
          } else if (op === 'stop') {
            void handleBatchStop();
          } else if (op === 'restart') {
            void handleBatchRestart();
          }
        }}
      />

      <ConfirmDialog
        open={!!confirmNodeOp}
        onOpenChange={(open) => {
          if (!open) {
            setConfirmNodeOp(null);
          }
        }}
        title={
          confirmNodeOp?.op === 'start'
            ? t('cluster.nodeStartConfirmTitle')
            : confirmNodeOp?.op === 'stop'
              ? t('cluster.nodeStopConfirmTitle')
              : confirmNodeOp?.op === 'restart'
                ? t('cluster.nodeRestartConfirmTitle')
                : ''
        }
        description={
          confirmNodeOp
            ? confirmNodeOp.op === 'start'
              ? t('cluster.nodeStartConfirmMessage', {
                  name:
                    confirmNodeOp.node.host_name ||
                    confirmNodeOp.node.host_ip ||
                    `#${confirmNodeOp.node.id}`,
                })
              : confirmNodeOp.op === 'stop'
                ? t('cluster.nodeStopConfirmMessage', {
                    name:
                      confirmNodeOp.node.host_name ||
                      confirmNodeOp.node.host_ip ||
                      `#${confirmNodeOp.node.id}`,
                  })
                : t('cluster.nodeRestartConfirmMessage', {
                    name:
                      confirmNodeOp.node.host_name ||
                      confirmNodeOp.node.host_ip ||
                      `#${confirmNodeOp.node.id}`,
                  })
            : ''
        }
        cancelLabel={t('common.cancel')}
        confirmLabel={
          confirmNodeOp?.op === 'start'
            ? t('cluster.start')
            : confirmNodeOp?.op === 'stop'
              ? t('cluster.stop')
              : t('cluster.restart')
        }
        confirmVariant={confirmNodeOp?.op === 'stop' ? 'danger' : 'primary'}
        onConfirm={() => {
          if (!confirmNodeOp) {
            return;
          }
          const {op, node} = confirmNodeOp;
          setConfirmNodeOp(null);
          if (op === 'start') {
            void handleNodeStart(node);
          } else if (op === 'stop') {
            void handleNodeStop(node);
          } else {
            void handleNodeRestart(node);
          }
        }}
      />

      <ConfirmDialog
        open={imapCleanupOpen}
        onOpenChange={setImapCleanupOpen}
        title={t('cluster.runtimeStorage.cleanupConfirmTitle')}
        description={t('cluster.runtimeStorage.cleanupConfirmDesc')}
        cancelLabel={t('common.cancel')}
        confirmLabel={t('cluster.runtimeStorage.cleanupImap')}
        confirmVariant='danger'
        loading={imapCleanupRunning}
        onConfirm={handleCleanupIMAP}
      />

      <ArcDialog
        open={runtimeStoragePreviewOpen}
        onOpenChange={setRuntimeStoragePreviewOpen}
      >
        <ArcDialogContent
          className='arc-compact w-[min(94vw,960px)]!'
          title={
            <span className='flex items-center gap-2'>
              {runtimeStoragePreview?.file_name?.endsWith('.ser') ? (
                <Database className='size-4 shrink-0 text-purple-400' />
              ) : runtimeStoragePreview?.binary ? (
                <File className='size-4 shrink-0 text-muted-foreground' />
              ) : (
                <FileText className='size-4 shrink-0 text-sky-400' />
              )}
              <span className='truncate font-mono'>
                {runtimeStoragePreview?.file_name ||
                  t('cluster.runtimeStorage.preview')}
              </span>
            </span>
          }
          description={
            <span className='flex items-center gap-1.5 font-mono text-xs'>
              <span
                className='truncate'
                title={runtimeStoragePreview?.path || '-'}
              >
                {runtimeStoragePreview?.path || '-'}
              </span>
              {runtimeStoragePreview?.path ? (
                <CopyButton
                  value={runtimeStoragePreview.path}
                  label={t('cluster.runtimeStorage.copyPath')}
                  variant='plain'
                  iconOnly
                  className='h-5 w-5 min-h-0'
                />
              ) : null}
            </span>
          }
        >
          <div className='space-y-4'>
            {runtimeStoragePreview?.path?.endsWith('.ser') ? (
              <div className='flex justify-end'>
                <ArcButton
                  type='button'
                  size='sm'
                  onClick={() => {
                    const p = runtimeStoragePreview?.path;
                    if (p) {
                      setRuntimeStoragePreviewOpen(false);
                      void handleInspectCheckpoint(p);
                    }
                  }}
                >
                  <Database className='size-3.5' aria-hidden />
                  {t('cluster.runtimeStorage.deserializeCheckpoint')}
                </ArcButton>
              </div>
            ) : null}

            <dl className='grid gap-x-6 gap-y-3 border-b-[0.5px] border-border/80 pb-3.5 text-xs md:grid-cols-4'>
              <div className='min-w-0 space-y-0.5'>
                <dt className='text-muted-foreground'>
                  {t('cluster.runtimeStorage.fileName')}
                </dt>
                <dd
                  className='truncate font-mono font-medium text-foreground'
                  title={runtimeStoragePreview?.file_name || '-'}
                >
                  {runtimeStoragePreview?.file_name || '-'}
                </dd>
              </div>
              <div className='min-w-0 space-y-0.5'>
                <dt className='text-muted-foreground'>
                  {t('cluster.runtimeStorage.size')}
                </dt>
                <dd className='font-mono font-medium tabular-nums text-foreground'>
                  {formatBytes(runtimeStoragePreview?.size_bytes)}
                </dd>
              </div>
              <div className='min-w-0 space-y-0.5'>
                <dt className='text-muted-foreground'>
                  {t('cluster.runtimeStorage.encoding')}
                </dt>
                <dd className='flex items-center gap-1.5 font-mono font-medium text-foreground'>
                  <span>{runtimeStoragePreview?.encoding || '-'}</span>
                  <NeutralChip>
                    {runtimeStoragePreview?.binary ? 'Binary' : 'Text'}
                  </NeutralChip>
                </dd>
              </div>
              <div className='min-w-0 space-y-0.5'>
                <dt className='text-muted-foreground'>
                  {t('cluster.runtimeStorage.truncated')}
                </dt>
                <dd className='font-mono font-medium text-foreground'>
                  {runtimeStoragePreview?.truncated ? 'Yes (64KB max)' : 'No'}
                </dd>
              </div>
            </dl>

            <ExpandableTextPanel
              title={t('cluster.runtimeStorage.fileName')}
              subtitle={runtimeStoragePreview?.file_name || '-'}
              content={
                runtimeStoragePreview?.binary
                  ? runtimeStoragePreview?.hex_preview || '-'
                  : runtimeStoragePreview?.text_preview || '-'
              }
              height='50vh'
              tone='plain'
              wrap
            />
          </div>
        </ArcDialogContent>
      </ArcDialog>

      <ArcDialog
        open={stxJavaProxyLogOpen}
        onOpenChange={setStxJavaProxyLogOpen}
      >
        <ArcDialogContent
          className='arc-compact w-[min(96vw,1480px)]! h-[86vh]!'
          bodyClassName='flex min-h-0 flex-1 flex-col overflow-hidden p-4!'
          title={t('cluster.stxJavaProxy.viewRuntimeLog')}
          description={
            <span
              className='block truncate font-mono text-xs'
              title={
                stxJavaProxyLogResult?.log_path || stxJavaProxy?.log_path || '-'
              }
            >
              {stxJavaProxyLogResult?.log_path || stxJavaProxy?.log_path || '-'}
            </span>
          }
        >
          <ExpandableTextPanel
            content={stxJavaProxyLogResult?.logs || '-'}
            height='flex'
            className='h-full min-h-0'
            tone='plain'
            wrap
            showExpand={false}
          />
        </ArcDialogContent>
      </ArcDialog>

      <ArcDialog
        open={stxJavaProxyConfigOpen}
        onOpenChange={setStxJavaProxyConfigOpen}
      >
        <ArcDialogContent
          className='arc-compact w-[min(92vw,580px)]!'
          title={
            <span className='flex items-center gap-2'>
              <Cpu className='size-4 text-primary' aria-hidden />
              {t('cluster.stxJavaProxy.configDialogTitle')}
            </span>
          }
        >
          <div className='space-y-5 text-sm'>
            <div className='space-y-2'>
              <div className='text-xs font-medium text-foreground'>
                {t('cluster.stxJavaProxy.presetLabel')}
              </div>
              <div className='grid grid-cols-2 gap-2 sm:grid-cols-3'>
                {[
                  {id: '512m', label: t('cluster.stxJavaProxy.preset512m')},
                  {id: '1024m', label: t('cluster.stxJavaProxy.preset1g')},
                  {id: '2048m', label: t('cluster.stxJavaProxy.preset2g')},
                  {id: '4096m', label: t('cluster.stxJavaProxy.preset4g')},
                  {id: 'custom', label: t('cluster.stxJavaProxy.presetCustom')},
                ].map((preset) => (
                  <ArcButton
                    key={preset.id}
                    type='button'
                    variant={
                      stxJavaProxyJvmPreset === preset.id
                        ? 'primary'
                        : 'secondary'
                    }
                    size='sm'
                    onClick={() =>
                      handleSelectJvmPreset(
                        preset.id as
                          | '512m'
                          | '1024m'
                          | '2048m'
                          | '4096m'
                          | 'custom',
                      )
                    }
                  >
                    {preset.label}
                  </ArcButton>
                ))}
              </div>
            </div>

            <div className='border-t-[0.5px] border-border/80 pt-4'>
              <ArcInput
                id='stx-java-proxy-jvm-opts'
                label={t('cluster.stxJavaProxy.jvmOptsField')}
                description={t('cluster.stxJavaProxy.jvmOptsHelp')}
                value={stxJavaProxyJvmOptsInput}
                onChange={(e) => {
                  setStxJavaProxyJvmOptsInput(e.target.value);
                  setStxJavaProxyJvmPreset('custom');
                }}
                placeholder={t('cluster.stxJavaProxy.jvmOptsPlaceholder')}
                className='font-mono text-xs'
                data-testid='stx-java-proxy-jvm-opts-input'
              />
            </div>

            {clusterIsK8s ? (
              <p className='text-xs text-muted-foreground' data-testid='k8s-proxy-memory-hint'>
                {t('cluster.stxJavaProxy.k8sMemorySyncHint', {
                  memory: deriveProxyContainerMemory(stxJavaProxyJvmOptsInput).limitDisplay,
                })}
              </p>
            ) : null}

            <div className='border-t-[0.5px] border-border/80 pt-4'>
              <ArcCheckbox
                id='stx-java-proxy-restart-save'
                label={t('cluster.stxJavaProxy.restartImmediately')}
                checked={stxJavaProxyRestartOnSave}
                onCheckedChange={(checked) =>
                  setStxJavaProxyRestartOnSave(checked === true)
                }
              />
            </div>

            <div className='flex items-center justify-end gap-2 border-t-[0.5px] border-border/80 pt-4'>
              <ArcButton
                type='button'
                variant='secondary'
                size='sm'
                onClick={() => setStxJavaProxyConfigOpen(false)}
                disabled={stxJavaProxySaving}
              >
                {t('common.cancel')}
              </ArcButton>
              <ArcButton
                type='button'
                size='sm'
                onClick={() => void handleSaveStxJavaProxyConfig()}
                loading={stxJavaProxySaving}
                data-testid='stx-java-proxy-save-config-btn'
              >
                {stxJavaProxySaving
                  ? t('cluster.stxJavaProxy.saving')
                  : t('cluster.stxJavaProxy.saveAndApply')}
              </ArcButton>
            </div>
          </div>
        </ArcDialogContent>
      </ArcDialog>

      <CheckpointInspectDialog
        open={checkpointInspectOpen}
        onOpenChange={setCheckpointInspectOpen}
        result={checkpointInspectResult}
        t={tCheckpoint}
        onResultUpdate={setCheckpointInspectResult}
      />

      <ArcDialog open={imapInspectOpen} onOpenChange={setImapInspectOpen}>
        <ArcDialogContent
          className='arc-compact w-[min(94vw,1080px)]!'
          title={t('cluster.runtimeStorage.inspectWal')}
          description={
            <span
              className='block truncate font-mono text-xs'
              title={imapInspectResult?.path || '-'}
            >
              {imapInspectResult?.path || '-'}
            </span>
          }
        >
          <div className='space-y-4'>
            <dl className='grid gap-x-6 gap-y-3 border-b-[0.5px] border-border/80 pb-3.5 text-xs md:grid-cols-5'>
              <div className='min-w-0 space-y-0.5'>
                <dt className='text-muted-foreground'>
                  {t('cluster.runtimeStorage.fileName')}
                </dt>
                <dd
                  className='truncate font-mono font-medium'
                  title={imapInspectResult?.file_name || '-'}
                >
                  {imapInspectResult?.file_name || '-'}
                </dd>
              </div>
              <div className='min-w-0 space-y-0.5'>
                <dt className='text-muted-foreground'>
                  {t('cluster.runtimeStorage.size')}
                </dt>
                <dd className='font-mono font-medium tabular-nums'>
                  {formatBytes(imapInspectResult?.size_bytes)}
                </dd>
              </div>
              <div className='min-w-0 space-y-0.5'>
                <dt className='text-muted-foreground'>
                  {t('cluster.runtimeStorage.encoding')}
                </dt>
                <dd className='font-mono font-medium'>
                  {imapInspectResult?.encoding || '-'}
                </dd>
              </div>
              <div className='min-w-0 space-y-0.5'>
                <dt className='text-muted-foreground'>
                  {t('cluster.runtimeStorage.storageType')}
                </dt>
                <dd className='font-mono font-medium'>
                  {imapInspectResult?.storage_type || '-'}
                </dd>
              </div>
              <div className='min-w-0 space-y-0.5'>
                <dt className='text-muted-foreground'>
                  {t('cluster.runtimeStorage.entryCount')}
                </dt>
                <dd className='font-mono font-medium tabular-nums'>
                  {imapInspectResult?.entry_count ?? 0}
                </dd>
              </div>
            </dl>
            <ExpandableTextPanel
              title={t('cluster.runtimeStorage.inspectWal')}
              subtitle={imapInspectResult?.path || '-'}
              content={JSON.stringify(
                {
                  entries: imapInspectResult?.entries,
                },
                null,
                2,
              )}
              height='55vh'
              tone='plain'
              wrap
            />
          </div>
        </ArcDialogContent>
      </ArcDialog>

      <ClusterNodeLogDialog
        open={isLogDialogOpen}
        onOpenChange={setIsLogDialogOpen}
        node={logNodeInfo}
        clusterId={clusterId}
      />
    </div>
  );
}
