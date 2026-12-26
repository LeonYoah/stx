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
  ProductionNodes,
  ClusterProductionHosts,
} from '@/components/common/host/HostEnvironment';
import {EnvironmentBadge} from '@/components/common/cluster/ClusterEnvironment';
import {isProduction} from '@/components/common/sync/environment';
import {buildClusterDetailHref, clearConfigFocus, readConfigFocus} from '@/lib/observability-links';
import {withAppBasePath} from '@/lib/app-path';
import {useState, useEffect, useCallback, useMemo, useRef} from 'react';
import {usePathname, useRouter, useSearchParams} from 'next/navigation';
import {useTranslations} from 'next-intl';
import {Button as ArcButton} from '@/components/arc/button/button';
import {Alert as ArcAlert} from '@/components/arc/alert/alert';
import {
  ClusterDeleteConfirmBody,
  getClusterActionFlags,
  getClusterDeleteDialogMeta,
  resolveClusterDeleteForce,
} from './useClusterLifecycle';
import {
  Dialog as ArcDialog,
  DialogContent as ArcDialogContent,
} from '@/components/arc/dialog/dialog';
import {DropdownMenu as ArcDropdownMenu} from '@/components/arc/dropdown-menu/dropdown-menu';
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
  isTerminalK8sAppInstance,
  supportsClusterRuntimeStorageQuery,
  supportsClusterWebUI,
} from '@/lib/cluster-capabilities';
import {ArrowLeft, Database, File, MonitorSmartphone} from 'lucide-react';
import {
  AnimatedActivityIcon as Activity,
  AnimatedCircleArrowUpIcon as CircleArrowUp,
  AnimatedFileTextIcon as FileText,
  AnimatedLayersIcon as Layers,
  AnimatedMoreHorizontalIcon as MoreHorizontal,
  AnimatedPencilIcon as Pencil,
  AnimatedRefreshCwIcon as RefreshCw,
  AnimatedTrash2Icon as Trash2,
} from '@/components/icons/animated';
import {Tooltip} from '@/components/arc/tooltip/tooltip';
import {
  ConfirmDialog,
  DirtyCloseDialog,
  ExpandableTextPanel,
  NeutralChip,
  SegmentedPanelTransition,
  SoftChip,
  TruncatedText,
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
import {EngineEventChannelCard} from './EngineEventChannelCard';
import {SeaTunnelObserveMenu} from './SeaTunnelObserveMenu';
import {RuntimeStorageEditor} from './RuntimeStorageEditor';
import {RuntimeStorageFileExplorer} from './RuntimeStorageFileExplorer';
import {ClusterActions} from './ClusterActions';
import {ClusterDetailSkeleton} from './ClusterDetailSkeleton';
import {K8sNodesPanel} from './K8sNodesPanel';
import {K8sAppRunsPanel} from './K8sAppRunsPanel';
import {K8sAppTemplateDialog} from './K8sAppTemplateDialog';
import {mapClusterDetailTabToTemplatePanel} from './K8sAppTemplateDrawer';
import {K8sUpgradeImageDialog} from './K8sUpgradeImageDialog';
import {StxJavaProxyPanel} from './StxJavaProxyPanel';
import {ClusterNodeLogDialog} from './ClusterNodeLogDialog';
import {
  ObjectObservabilitySheet,
  type ObservabilitySheetTarget,
} from '@/components/common/observability/ObjectObservabilitySheet';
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
  const [obsSheetTarget, setObsSheetTarget] =
    useState<ObservabilitySheetTarget | null>(null);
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
      clearConfigFocus(next);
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
  const isTerminalAppInstance = useMemo(
    () => isTerminalK8sAppInstance(cluster, clusterStatus?.status),
    [cluster, clusterStatus?.status],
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
    if (!cluster || !clusterCaps.isK8sAppTemplate) {
      return;
    }
    const targetPanel = mapClusterDetailTabToTemplatePanel(rawTabParam);
    router.replace(
      `/clusters?scope=app_templates&template=${cluster.id}&panel=${targetPanel}`,
    );
  }, [cluster, clusterCaps.isK8sAppTemplate, rawTabParam, router]);

  useEffect(() => {
    if (clusterCaps.isK8sAppTemplate) {
      return;
    }
    const rewrite = getLegacyClusterRouteRewrite(rawTabParam, resolvedRoute, {
      clusterDataReady: !loading,
    });
    if (!rewrite) {
      return;
    }
    updateRouteQuery(rewrite.tab, rewrite.view);
  }, [
    clusterCaps.isK8sAppTemplate,
    loading,
    rawTabParam,
    resolvedRoute,
    updateRouteQuery,
  ]);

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
    if (
      clusterRef.current &&
      (clusterCapsRef.current.isK8sAppTemplate ||
        !clusterCapsRef.current.supportsCompanionProxy)
    ) {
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
    if (clusterCapsRef.current.isK8sAppTemplate) {
      setRuntimeStorage(null);
      setStxJavaProxy(null);
      setEventChannel(null);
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
    if (!cluster || clusterCaps.isK8sAppTemplate) {
      return;
    }
    void loadUpgradeTasks(upgradeTasksPage, upgradeTasksPageSize);
  }, [
    cluster,
    clusterCaps.isK8sAppTemplate,
    loadUpgradeTasks,
    upgradeTasksPage,
    upgradeTasksPageSize,
  ]);

  useEffect(() => {
    if (!clusterRef.current || clusterCapsRef.current.isK8sAppTemplate) {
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
    const effectiveForce = cluster
      ? resolveClusterDeleteForce(cluster, forceDelete)
      : forceDelete;
    const result = await services.cluster.deleteClusterSafe(clusterId, {
      forceDelete: effectiveForce,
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

  if (clusterCaps.isK8sAppTemplate) {
    return <ClusterDetailSkeleton />;
  }

  const {canDelete} = getClusterActionFlags(cluster);
  const webUIProxyURL = hasWebUI
    ? withAppBasePath(`/api/v1/clusters/${clusterId}/webui/`)
    : '';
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
            <p
              className='text-xs text-muted-foreground'
              data-testid={`cluster-runtime-storage-${kind}-mode`}
            >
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
              data-testid={`cluster-runtime-storage-${kind}-validate`}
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
                data-testid='cluster-runtime-storage-imap-cleanup'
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
              className='min-w-0'
              data-testid={`cluster-runtime-storage-${kind}-path`}
            >
              <TruncatedText
                text={spec.namespace}
                mode='path'
                mono
                className='font-medium text-foreground'
              />
            </dd>
          </div>
          <div className='min-w-0 space-y-1'>
            <dt className='text-muted-foreground'>
              {t('cluster.runtimeStorage.endpoint')}
            </dt>
            <dd className='min-w-0'>
              <TruncatedText
                text={spec.endpoint}
                mono
                className='font-medium text-foreground'
              />
            </dd>
          </div>
          <div className='min-w-0 space-y-1'>
            <dt className='text-muted-foreground'>
              {t('cluster.runtimeStorage.bucket')}
            </dt>
            <dd className='min-w-0'>
              <TruncatedText
                text={spec.bucket}
                mono
                className='font-medium text-foreground'
              />
            </dd>
          </div>
          <div className='min-w-0 space-y-1'>
            <dt className='text-muted-foreground'>
              {t('cluster.runtimeStorage.size')}
            </dt>
            <dd
              className='font-mono font-medium tabular-nums'
              data-testid={`cluster-runtime-storage-${kind}-size`}
            >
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
          <div
            className='space-y-2 border-t-[0.5px] border-border/80 pt-4'
            data-testid={`cluster-runtime-storage-${kind}-validate-result`}
          >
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
                    <TruncatedText
                      text={host.message}
                      fallback=''
                      className='text-muted-foreground'
                    />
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
                  <TruncatedText
                    text={node.path}
                    mode='path'
                    mono
                    className='text-muted-foreground'
                  />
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
        <div
          className='border-t-[0.5px] border-border/80 pt-4'
          data-testid={`runtime-storage-explorer-${kind}`}
        >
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
        </div>
        ) : null}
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
    ...(clusterCaps.supportsLifecycleOps
      ? [
          {
            label: t('stUpgrade.entry'),
            icon: <CircleArrowUp className='size-3.5' aria-hidden />,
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
            <EnvironmentBadge environment={cluster.environment} />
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
            {(monitoringOverview?.stats.active_alerts_1h ?? 0) > 0 ? (
              <button
                type='button'
                data-testid='cluster-header-alerts-badge'
                onClick={() =>
                  setObsSheetTarget({
                    view: 'alerts',
                    clusterId,
                    clusterName: cluster.name,
                  })
                }
                className='transition-opacity hover:opacity-85'
              >
                <SoftChip tone='rose' className='tabular-nums'>
                  {t('observability.alertBadge', {
                    count: monitoringOverview!.stats.active_alerts_1h,
                  })}
                </SoftChip>
              </button>
            ) : null}
          </div>
        }
        actions={
          <div className='flex flex-wrap items-center gap-1.5'>
            {!isTerminalAppInstance ? (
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
            ) : null}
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
                router.push(
                  `/clusters?scope=app_templates&template=${cluster.parent_cluster_id}&panel=overview`,
                )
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
                router.push(`/workbench?job=${cluster.source_job_instance_id}`)
              }
            >
              {t('cluster.k8s.appOpenSourceJob')} #
              {cluster.source_job_instance_id}
            </ArcButton>
          ) : null}
        </div>
      ) : null}

      {isTerminalAppInstance ? (
        <div data-testid='k8s-app-instance-readonly-banner'>
          <ArcAlert
            tone='info'
            title={t('cluster.k8s.appInstanceTerminalBannerTitle')}
          >
            <p className='text-xs text-muted-foreground'>
              {t('cluster.k8s.appInstanceTerminalBannerDesc')}
            </p>
          </ArcAlert>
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
              isReadOnly={isTerminalAppInstance}
              onSwitchJobLogMode={handleSwitchJobLogMode}
              onGoNodes={() => requestRouteChange('nodes')}
              onGoConfigs={(focus) => focus
                ? router.push(buildClusterDetailHref(clusterId, 'configs', focus), {scroll: false})
                : requestRouteChange('configs')}
              onGoRuntime={(view) => requestRouteChange('runtime', view)}
              onGoOps={() => requestRouteChange('ops')}
              onOpenMonitoring={() =>
                router.push(
                  `/monitoring?tab=alerts&cluster_id=${clusterId}&status=firing`,
                )
              }
              onOpenObservabilitySheet={setObsSheetTarget}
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
                clusterName={cluster.name}
                clusterEnvironment={cluster.environment}
                readOnly={isTerminalAppInstance}
                refreshTrigger={lifecyclePollEpoch}
                onAfterMutate={() => void loadClusterData({silent: true})}
                onOpenObservabilitySheet={setObsSheetTarget}
              />
            </div>
          ) : null}
          {activeTab === 'nodes' && clusterCaps.isBareMetal ? (
            <ClusterNodesTab
              clusterId={clusterId}
              clusterName={cluster.name}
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
              onOpenObservabilitySheet={setObsSheetTarget}
            />
          ) : null}
        </ArcTabsContent>

        <ArcTabsContent value='configs' className='space-y-4'>
          {activeTab === 'configs' ? (
            <>
              <ClusterConfigs
                clusterId={clusterId}
                clusterName={cluster.name}
                clusterEnvironment={cluster.environment}
                focus={readConfigFocus(searchParams)}
                onClearFocus={() => updateRouteQuery('configs')}
                deploymentMode={cluster.deployment_mode}
                onConfigChanged={handleConfigChanged}
                isKubernetes={clusterCaps.isKubernetes}
                isK8sAppTemplate={clusterCaps.isK8sAppTemplate}
                isK8sAppInstance={clusterCaps.isK8sAppInstance}
                readOnly={!clusterCaps.canEditConfigs || isTerminalAppInstance}
                appConfigSourceMode={getClusterAppConfigSource(cluster).mode}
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
            <ClusterPlugins
              clusterId={clusterId}
              clusterName={cluster.name}
              clusterEnvironment={cluster.environment}
              readOnly={!clusterCaps.canEdit || isTerminalAppInstance}
            />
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

              <SegmentedPanelTransition
                activeKey={runtimeView}
                order={runtimeViewOptions.map((item) => item.value)}
              >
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
                          clusterName={cluster.name}
                          clusterEnvironment={cluster.environment}
                          clusterVersion={cluster.version}
                          kind={runtimeView}
                          readOnly={!clusterCaps.canEditConfigs || isTerminalAppInstance}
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
                ) : runtimeView === 'proxy' ? (
                  <StxJavaProxyPanel
                    clusterId={clusterId}
                    status={stxJavaProxy}
                    loading={stxJavaProxyLoading}
                    isKubernetes={clusterIsK8s}
                    onRefresh={loadStxJavaProxyStatus}
                    onStatusChange={setStxJavaProxy}
                  />
                ) : runtimeView === 'webui' && hasWebUI ? (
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
              </SegmentedPanelTransition>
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
              readOnly={isTerminalAppInstance}
              onOpenK8sUpgrade={() => setK8sUpgradeOpen(true)}
            />
          ) : null}
        </ArcTabsContent>
      </ArcTabs>

      {clusterCaps.supportsUpgradeImage ? (
        <K8sUpgradeImageDialog
          productionHosts={cluster.production_hosts}
          clusterName={cluster.name}
          clusterEnvironment={cluster.environment}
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
        clusterName={cluster.name}
        clusterEnvironment={cluster.environment}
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
        {...getClusterDeleteDialogMeta(cluster, forceDelete, t)}
        cancelLabel={t('common.cancel')}
        onConfirm={handleDelete}
      >
        <ClusterProductionHosts hosts={cluster.production_hosts} />
        <ClusterDeleteConfirmBody
          cluster={cluster}
          forceDelete={forceDelete}
          onForceDeleteChange={setForceDelete}
        />
      </ConfirmDialog>

      <RemoveNodeDialog
        clusterId={clusterId}
        clusterName={cluster.name}
        clusterEnvironment={cluster.environment}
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
                clusterName={cluster.name}
                clusterEnvironment={cluster.environment}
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
        confirmVariant={confirmBatchOp !== 'start' ? 'danger' : 'primary'}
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
      >
        {confirmBatchOp !== 'start' ? (
          <ProductionNodes
            nodes={nodes.filter((n) => selectedNodeIds.has(n.id))}
          />
        ) : null}
      </ConfirmDialog>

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
        confirmVariant={confirmNodeOp?.op !== 'start' ? 'danger' : 'primary'}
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
      >
        {confirmNodeOp && confirmNodeOp.op !== 'start' ? (
          <ProductionNodes nodes={[confirmNodeOp.node]} />
        ) : null}
      </ConfirmDialog>

      <ConfirmDialog
        open={imapCleanupOpen}
        onOpenChange={setImapCleanupOpen}
        title={
          isProduction(cluster)
            ? t('cluster.runtimeStorage.prodConfirmClearTitle')
            : t('cluster.runtimeStorage.cleanupConfirmTitle')
        }
        description={
          isProduction(cluster)
            ? t('cluster.runtimeStorage.prodConfirmClearDesc', {
                cluster: cluster.name,
              })
            : t('cluster.runtimeStorage.cleanupConfirmDesc')
        }
        cancelLabel={t('common.cancel')}
        confirmLabel={t('cluster.runtimeStorage.cleanupImap')}
        confirmVariant='danger'
        loading={imapCleanupRunning}
        onConfirm={handleCleanupIMAP}
        dialogTestId='imap-cleanup-confirm-dialog'
        confirmTestId='imap-cleanup-confirm-submit'
      >
        {isProduction(cluster) ? (
          <EnvironmentBadge environment={cluster.environment} />
        ) : null}
      </ConfirmDialog>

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
            <span className='flex min-w-0 items-center gap-1.5 font-mono text-xs'>
              <TruncatedText
                text={runtimeStoragePreview?.path}
                mode='path'
                mono
                className='min-w-0'
              />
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
                <dd className='min-w-0'>
                  <TruncatedText
                    text={runtimeStoragePreview?.file_name}
                    mono
                    className='font-medium text-foreground'
                  />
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
            <TruncatedText
              text={imapInspectResult?.path}
              mode='path'
              mono
              className='text-xs'
            />
          }
        >
          <div className='space-y-4'>
            <dl className='grid gap-x-6 gap-y-3 border-b-[0.5px] border-border/80 pb-3.5 text-xs md:grid-cols-5'>
              <div className='min-w-0 space-y-0.5'>
                <dt className='text-muted-foreground'>
                  {t('cluster.runtimeStorage.fileName')}
                </dt>
                <dd className='min-w-0'>
                  <TruncatedText
                    text={imapInspectResult?.file_name}
                    mono
                    className='font-medium'
                  />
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

      <ObjectObservabilitySheet
        open={obsSheetTarget !== null}
        target={obsSheetTarget}
        onOpenChange={(open) => {
          if (!open) {
            setObsSheetTarget(null);
          }
        }}
      />
    </div>
  );
}
