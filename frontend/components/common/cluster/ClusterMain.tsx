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
import {EnvironmentBadge} from '@/components/common/cluster/ClusterEnvironment';
import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type RefObject,
} from 'react';
import {usePathname, useRouter, useSearchParams} from 'next/navigation';
import {useTranslations} from 'next-intl';
import {LayoutGroup, motion} from 'motion/react';
import {ChevronDown} from 'lucide-react';
import {
  AnimatedArrowUpRightIcon as ArrowUpRight,
  AnimatedCircleArrowUpIcon as CircleArrowUp,
  AnimatedLayersIcon as Layers,
  AnimatedLayoutGridIcon,
  AnimatedMoreHorizontalIcon as MoreHorizontal,
  AnimatedPencilIcon as Pencil,
  AnimatedPlayIcon as Play,
  AnimatedPlusIcon as Plus,
  AnimatedRefreshCwIcon as RefreshCw,
  AnimatedRotateCcwIcon as RotateCcw,
  AnimatedServerIcon as Server,
  AnimatedSquareIcon as Square,
  AnimatedTable2Icon,
  AnimatedTrash2Icon as Trash2,
} from '@/components/icons/animated';
import {Button} from '@/components/arc/button/button';
import {Checkbox} from '@/components/arc/checkbox/checkbox';
import {
  DropdownMenu,
  type DropdownItem,
} from '@/components/arc/dropdown-menu/dropdown-menu';
import {EmptyState} from '@/components/arc/empty-state/empty-state';
import {SearchField} from '@/components/arc/search-field/search-field';
import {Select} from '@/components/arc/select/select';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {
  BatchBar,
  DetailHost,
  ConfirmDialog,
  ModuleNavTabs,
  NeutralChip,
  SegmentedPanelTransition,
  SoftChip,
  TableCard,
  TruncatedText,
  WorkspaceHeader,
  useDetailNarrow,
  usePagedSelection,
  type DetailNav,
} from '@/components/common/layout';
import layout from '@/components/common/layout/list-detail.module.css';
import {ViewToggle} from '@/components/common/ViewToggle';
import {useOnboardingOptional} from '@/components/common/onboarding/OnboardingContext';
import {
  getClusterCapabilitiesFromCluster,
  getClusterK8sImage,
  getClusterK8sNamespace,
} from '@/lib/cluster-capabilities';
import {
  isBareMetalInfra,
  isEphemeralAppCluster,
} from '@/lib/infra';
import {notifyOnboardingResourcesChanged} from '@/lib/onboarding/events';
import {useViewMorph, type ViewMorph} from '@/lib/animations/view-morph';
import services from '@/lib/services';
import {
  ClusterStatus,
  DeploymentMode,
  OperationType,
  type ClusterInfo,
  type DiscoveredK8sCluster,
  type ListClustersRequest,
} from '@/lib/services/cluster/types';
import {toast} from '@/lib/toast';
import {cn} from '@/lib/utils';
import {ClusterCard} from './ClusterCard';
import {ClusterDeployWizard} from './ClusterDeployWizard';
import {ClusterQuickDetail} from './ClusterQuickDetail';
import {ClusterStatusChip} from './ClusterStatusChip';
import {CreateClusterDialog} from './CreateClusterDialog';
import {EditClusterDialog} from './EditClusterDialog';
import {K8sAppTemplateDialog} from './K8sAppTemplateDialog';
import {
  K8sAppTemplateDrawer,
  parseK8sTemplatePanel,
  type K8sTemplatePanel,
} from './K8sAppTemplateDrawer';
import {K8sUpgradeImageDialog} from './K8sUpgradeImageDialog';
import {
  getClusterActionFlags,
  getClusterDeleteK8sKind,
  resolveClusterDeleteForce,
  useClusterLifecycle,
} from './useClusterLifecycle';

const PAGE_SIZE = 12;

type StatusFilter = 'all' | ClusterStatus;
type ModeFilter = 'all' | DeploymentMode;
type ScopeFilter = 'persistent' | 'app_instances' | 'app_templates';
type ViewMode = 'list' | 'grid';

const CLUSTER_SCOPE_ORDER: readonly ScopeFilter[] = [
  'persistent',
  'app_instances',
  'app_templates',
];

function parseScopeFilter(raw: string | null): ScopeFilter {
  if (raw === 'app_instances') {
    return 'app_instances';
  }
  if (raw === 'app_templates') {
    return 'app_templates';
  }
  return 'persistent';
}

function parseStatusFilter(raw: string | null): StatusFilter {
  if (
    raw === ClusterStatus.RUNNING ||
    raw === ClusterStatus.DEPLOYING ||
    raw === ClusterStatus.STOPPED ||
    raw === ClusterStatus.ERROR
  ) {
    return raw;
  }
  return 'all';
}

function parseModeFilter(raw: string | null): ModeFilter {
  if (raw === DeploymentMode.HYBRID || raw === DeploymentMode.SEPARATED) {
    return raw;
  }
  return 'all';
}

function parseViewMode(raw: string | null): ViewMode {
  return raw === 'grid' ? 'grid' : 'list';
}

function ClusterEmptyIllustration() {
  return (
    <svg
      width='40'
      height='32'
      viewBox='0 0 40 32'
      fill='none'
      aria-hidden='true'
    >
      <rect
        x='3'
        y='4'
        width='15'
        height='10'
        rx='3'
        stroke='currentColor'
        strokeWidth='1.4'
      />
      <rect
        x='22'
        y='4'
        width='15'
        height='10'
        rx='3'
        stroke='currentColor'
        strokeWidth='1.4'
        strokeOpacity='0.55'
      />
      <rect
        x='12'
        y='19'
        width='16'
        height='9'
        rx='3'
        stroke='currentColor'
        strokeWidth='1.4'
        strokeDasharray='2.5 2'
      />
      <path
        d='M10.5 14V16.5H29.5V14M20 16.5V19'
        stroke='currentColor'
        strokeWidth='1.3'
        strokeLinecap='round'
        strokeOpacity='0.6'
      />
    </svg>
  );
}

function AppInstancesEmptyIllustration() {
  return (
    <svg
      width='40'
      height='32'
      viewBox='0 0 40 32'
      fill='none'
      aria-hidden='true'
    >
      <rect
        x='12'
        y='3'
        width='16'
        height='8'
        rx='3'
        stroke='currentColor'
        strokeWidth='1.4'
      />
      <rect
        x='3'
        y='19'
        width='14'
        height='9'
        rx='3'
        stroke='currentColor'
        strokeWidth='1.4'
        strokeDasharray='2.5 2'
      />
      <rect
        x='23'
        y='19'
        width='14'
        height='9'
        rx='3'
        stroke='currentColor'
        strokeWidth='1.4'
        strokeDasharray='2.5 2'
        strokeOpacity='0.65'
      />
      <path
        d='M20 11V15.5M10 15.5H30M10 15.5V19M30 15.5V19'
        stroke='currentColor'
        strokeWidth='1.3'
        strokeLinecap='round'
        strokeOpacity='0.6'
      />
    </svg>
  );
}

export function ClusterMain() {
  const t = useTranslations();
  const router = useRouter();
  const pathname = usePathname();
  const searchParams = useSearchParams();
  const narrow = useDetailNarrow();

  const rawScopeParam = searchParams.get('scope');
  const activeTemplateIdParam = Number(searchParams.get('template')) || null;
  const activeTemplatePanel = parseK8sTemplatePanel(searchParams.get('panel'));
  const filterScope: ScopeFilter =
    activeTemplateIdParam !== null && !rawScopeParam
      ? 'app_templates'
      : parseScopeFilter(rawScopeParam);
  const filterStatus = parseStatusFilter(searchParams.get('status'));
  const filterMode = parseModeFilter(searchParams.get('mode'));
  const urlQuery = searchParams.get('q') ?? '';
  const currentPage = Math.max(1, Number(searchParams.get('page')) || 1);
  const viewMode = parseViewMode(searchParams.get('view'));
  const morph = useViewMorph('clusters', viewMode);
  const activeClusterIdParam = Number(searchParams.get('cluster')) || null;

  const [searchInput, setSearchInput] = useState(urlQuery);
  useEffect(() => {
    setSearchInput(urlQuery);
  }, [urlQuery]);

  const scopeQueryKey = useMemo(
    () =>
      JSON.stringify([
        filterStatus,
        filterScope === 'persistent' ? filterMode : 'all',
        urlQuery,
        currentPage,
      ]),
    [currentPage, filterMode, filterScope, filterStatus, urlQuery],
  );
  const [clusters, setClusters] = useState<ClusterInfo[]>([]);
  const [total, setTotal] = useState(0);
  const [loadedScope, setLoadedScope] = useState<ScopeFilter | null>(null);
  const [scopeCache, setScopeCache] = useState<
    Partial<
      Record<
        ScopeFilter,
        {
          queryKey: string;
          clusters: ClusterInfo[];
          total: number;
          warnings: string[];
        }
      >
    >
  >({});
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [warnings, setWarnings] = useState<string[]>([]);
  const [refreshTick, setRefreshTick] = useState(0);
  const reqSeqRef = useRef(0);
  const searchRef = useRef<HTMLInputElement>(null);
  const flyOriginRef = useRef<HTMLElement | null>(null);

  const [isCreateDialogOpen, setIsCreateDialogOpen] = useState(false);
  const [adoptPreset, setAdoptPreset] = useState<{
    hostId: number;
    namespace: string;
  } | null>(null);
  const [localAdoptHint, setLocalAdoptHint] = useState<{
    hostId: number;
    hostName: string;
    namespace: string;
    count: number;
  } | null>(null);
  const [isDeployWizardOpen, setIsDeployWizardOpen] = useState(false);
  const [isAppTemplateDialogOpen, setIsAppTemplateDialogOpen] = useState(false);
  const [editingAppTemplate, setEditingAppTemplate] =
    useState<ClusterInfo | null>(null);
  const [cleanupDialogOpen, setCleanupDialogOpen] = useState(false);
  const [cleaningUp, setCleaningUp] = useState(false);
  const [editingCluster, setEditingCluster] = useState<ClusterInfo | null>(
    null,
  );
  const [upgradingK8sCluster, setUpgradingK8sCluster] =
    useState<ClusterInfo | null>(null);
  const [quickDetailRefreshTick, setQuickDetailRefreshTick] = useState(0);
  const [templateDrawerRefreshTick, setTemplateDrawerRefreshTick] =
    useState(0);
  const [lastDrawerCluster, setLastDrawerCluster] =
    useState<ClusterInfo | null>(null);
  const [batchBusy, setBatchBusy] = useState(false);
  const [batchDeleteOpen, setBatchDeleteOpen] = useState(false);
  const [batchForceDelete, setBatchForceDelete] = useState(false);
  const [batchResult, setBatchResult] = useState<{
    ok: number;
    skipped: number;
    failed: number;
  } | null>(null);
  const selectedClustersMapRef = useRef<Map<number, ClusterInfo>>(new Map());

  const cachedScopeData =
    scopeCache[filterScope]?.queryKey === scopeQueryKey
      ? scopeCache[filterScope]
      : undefined;
  const isCurrentScopeLoaded = loadedScope === filterScope;
  const displayClusters = useMemo(
    () =>
      isCurrentScopeLoaded
        ? clusters
        : (cachedScopeData?.clusters ?? []),
    [cachedScopeData, clusters, isCurrentScopeLoaded],
  );
  const displayTotal = isCurrentScopeLoaded
    ? total
    : (cachedScopeData?.total ?? 0);
  const displayWarnings = isCurrentScopeLoaded
    ? warnings
    : (cachedScopeData?.warnings ?? []);
  const scopePendingFirstLoad =
    loading && !isCurrentScopeLoaded && !cachedScopeData;

  const pageIds = useMemo(
    () => displayClusters.map((c) => c.id),
    [displayClusters],
  );
  const {
    ids: selectedIds,
    setIds: setSelectedIds,
    toggle: toggleSelect,
    togglePage: toggleSelectPage,
    clear: clearSelection,
    pageAllSelected,
    pageSomeSelected,
  } = usePagedSelection(pageIds);

  useEffect(() => {
    for (const c of clusters) {
      selectedClustersMapRef.current.set(c.id, c);
    }
  }, [clusters]);

  useEffect(() => {
    let cancelled = false;
    const loadLocalAdoptHint = async () => {
      const info = await services.host.getLocalClusterSafe?.();
      if (cancelled || !info?.available || !info.host_id) {
        return;
      }
      const namespaces = (info.target_namespaces || [])
        .map((ns) => ns.trim())
        .filter(Boolean);
      let firstPendingNs = '';
      let pendingCount = 0;
      for (const ns of namespaces) {
        try {
          const list = (await services.host.discoverK8sClusters(
            info.host_id,
            ns,
          )) as DiscoveredK8sCluster[];
          if (cancelled) {
            return;
          }
          const pending = (Array.isArray(list) ? list : []).filter(
            (item) => !item.already_adopted,
          );
          if (pending.length > 0 && !firstPendingNs) {
            firstPendingNs = ns;
          }
          pendingCount += pending.length;
        } catch {
        }
      }
      if (!cancelled && pendingCount > 0 && firstPendingNs) {
        setLocalAdoptHint({
          hostId: info.host_id,
          hostName: info.host_name || 'local',
          namespace: firstPendingNs,
          count: pendingCount,
        });
      }
    };
    void loadLocalAdoptHint();
    return () => {
      cancelled = true;
    };
  }, []);

  useEffect(() => {
    clearSelection();
    setBatchResult(null);
  }, [filterScope, clearSelection]);

  const updateQuery = useCallback(
    (updates: Record<string, string | null>, resetPage = false) => {
      const next = new URLSearchParams(searchParams.toString());
      Object.entries(updates).forEach(([key, value]) => {
        if (!value || value === 'all') {
          next.delete(key);
        } else {
          next.set(key, value);
        }
      });
      if (resetPage) {
        next.delete('page');
      }
      const qs = next.toString();
      router.replace(qs ? `${pathname}?${qs}` : pathname, {scroll: false});
    },
    [pathname, router, searchParams],
  );

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const el = e.target as HTMLElement | null;
      if (
        e.key === '/' &&
        !el?.closest('input, textarea, select, [contenteditable="true"]')
      ) {
        e.preventDefault();
        searchRef.current?.focus();
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, []);

  useEffect(() => {
    if (searchInput === urlQuery) {
      return undefined;
    }
    const timer = window.setTimeout(() => {
      updateQuery({q: searchInput.trim() || null}, true);
    }, 300);
    return () => window.clearTimeout(timer);
  }, [searchInput, updateQuery, urlQuery]);

  const loadClusters = useCallback(async () => {
    const seq = ++reqSeqRef.current;
    setLoading(true);
    try {
      const params: ListClustersRequest = {
        current: currentPage,
        size: PAGE_SIZE,
        name: urlQuery || undefined,
        status: filterStatus !== 'all' ? filterStatus : undefined,
        deployment_mode:
          filterScope === 'persistent' && filterMode !== 'all'
            ? filterMode
            : undefined,
        scope: filterScope,
      };
      const result = await services.cluster.getClustersSafe(params);
      if (seq !== reqSeqRef.current) {
        return;
      }
      if (result.success && result.data) {
        const nextClusters = result.data.clusters ?? [];
        const nextTotal = result.data.total ?? 0;
        const nextWarnings = result.data.warnings ?? [];
        setClusters(nextClusters);
        setTotal(nextTotal);
        setWarnings(nextWarnings);
        setLoadedScope(filterScope);
        setScopeCache((prev) => ({
          ...prev,
          [filterScope]: {
            queryKey: scopeQueryKey,
            clusters: nextClusters,
            total: nextTotal,
            warnings: nextWarnings,
          },
        }));
        setError(null);
      } else {
        setLoadedScope(filterScope);
        setError(result.error || t('cluster.loadError'));
      }
    } catch (err) {
      if (seq !== reqSeqRef.current) {
        return;
      }
      setLoadedScope(filterScope);
      setError(err instanceof Error ? err.message : t('cluster.loadError'));
    } finally {
      if (seq === reqSeqRef.current) {
        setLoading(false);
      }
    }
  }, [
    currentPage,
    filterMode,
    filterScope,
    filterStatus,
    scopeQueryKey,
    t,
    urlQuery,
  ]);

  const handleEditCluster = useCallback((cluster: ClusterInfo) => {
    if (getClusterCapabilitiesFromCluster(cluster).isK8sAppTemplate) {
      setEditingAppTemplate(cluster);
      return;
    }
    setEditingCluster(cluster);
  }, []);

  const handleUpgradeCluster = useCallback(
    (cluster: ClusterInfo) => {
      if (getClusterCapabilitiesFromCluster(cluster).isKubernetes) {
        setUpgradingK8sCluster(cluster);
        return;
      }
      router.push(`/clusters/${cluster.id}/upgrade/prepare`);
    },
    [router],
  );

  const handleCleanupEphemeral = useCallback(async () => {
    setCleaningUp(true);
    try {
      const res = await services.cluster.cleanupEphemeralAppClusters();
      toast.success(
        t('cluster.k8s.cleanupEphemeralSuccess', {
          deleted: res.deleted_count ?? 0,
          skipped: res.skipped_count ?? 0,
        }),
      );
      setCleanupDialogOpen(false);
      void loadClusters();
    } catch (err) {
      toast.error((err as Error).message);
    } finally {
      setCleaningUp(false);
    }
  }, [loadClusters, t]);

  useEffect(() => {
    void loadClusters();
  }, [loadClusters]);

  useEffect(() => {
    if (
      activeTemplateIdParam !== null &&
      rawScopeParam !== 'app_templates'
    ) {
      updateQuery({scope: 'app_templates'});
    }
  }, [activeTemplateIdParam, rawScopeParam, updateQuery]);

  const matchedClusterParam = useMemo(
    () =>
      activeClusterIdParam
        ? (displayClusters.find((c) => c.id === activeClusterIdParam) ?? null)
        : null,
    [activeClusterIdParam, displayClusters],
  );

  const activeCluster = useMemo(
    () =>
      matchedClusterParam &&
      !getClusterCapabilitiesFromCluster(matchedClusterParam).isK8sAppTemplate
        ? matchedClusterParam
        : null,
    [matchedClusterParam],
  );

  useEffect(() => {
    if (
      matchedClusterParam &&
      getClusterCapabilitiesFromCluster(matchedClusterParam).isK8sAppTemplate
    ) {
      updateQuery({
        cluster: null,
        template: String(matchedClusterParam.id),
        panel: 'overview',
      });
    }
  }, [matchedClusterParam, updateQuery]);

  const onboarding = useOnboardingOptional();
  const bindTargetCluster = onboarding?.bindTargetCluster;
  const onboardingReady = onboarding?.ready;
  const onboardingFinished = onboarding?.state.finished;

  useEffect(() => {
    if (
      activeCluster &&
      !getClusterCapabilitiesFromCluster(activeCluster).isK8sAppTemplate
    ) {
      setLastDrawerCluster(activeCluster);
    }
  }, [activeCluster]);

  useEffect(() => {
    if (
      !onboardingReady ||
      onboardingFinished ||
      !activeCluster ||
      isEphemeralAppCluster(activeCluster)
    ) {
      return;
    }
    bindTargetCluster?.(activeCluster.id);
  }, [
    activeCluster,
    onboardingReady,
    onboardingFinished,
    bindTargetCluster,
  ]);

  const drawerCluster = activeCluster ?? lastDrawerCluster;

  const activeTemplateInitialCluster = useMemo(
    () =>
      activeTemplateIdParam
        ? (displayClusters.find((c) => c.id === activeTemplateIdParam) ?? null)
        : null,
    [activeTemplateIdParam, displayClusters],
  );

  const {
    operatingClusterId,
    operatingAction,
    requestLifecycle,
    requestDelete,
    dialogs: lifecycleDialogs,
  } = useClusterLifecycle({
    onComplete: (cluster, action) => {
      if (action === 'delete') {
        toggleSelect(cluster.id, false);
        if (activeClusterIdParam === cluster.id) {
          updateQuery({cluster: null});
        }
        if (activeTemplateIdParam === cluster.id) {
          updateQuery({template: null, panel: null});
        }
      }
      void loadClusters();
    },
  });

  const selectedClusters = useMemo(
    () =>
      Array.from(selectedIds).map(
        (id) =>
          clusters.find((c) => c.id === id) ??
          selectedClustersMapRef.current.get(id) ??
          ({id, name: `#${id}`, status: ClusterStatus.STOPPED} as ClusterInfo),
      ),
    [clusters, selectedIds],
  );
  const batchHasBareMetal = useMemo(
    () => selectedClusters.some((c) => isBareMetalInfra(c.infra_type)),
    [selectedClusters],
  );
  const batchHasK8sSession = useMemo(
    () =>
      selectedClusters.some((c) => {
        const kind = getClusterDeleteK8sKind(c);
        return kind === 'stx_deployed' || kind === 'adopted';
      }),
    [selectedClusters],
  );
  const batchAllAppInstances = useMemo(
    () =>
      selectedClusters.length > 0 &&
      selectedClusters.every(
        (c) => getClusterDeleteK8sKind(c) === 'app_instance',
      ),
    [selectedClusters],
  );
  const batchAllAppTemplates = useMemo(
    () =>
      selectedClusters.length > 0 &&
      selectedClusters.every(
        (c) => getClusterDeleteK8sKind(c) === 'app_template',
      ),
    [selectedClusters],
  );
  const batchHasOptionalForce = batchHasBareMetal || batchHasK8sSession;
  const batchDeleteMeta = batchHasOptionalForce
    ? batchForceDelete
      ? {
          title: t('cluster.batchDeleteConfirmTitle'),
          description: t('cluster.batchForceDeleteConfirmDesc', {
            count: selectedIds.size,
          }),
          confirmLabel:
            batchHasK8sSession && !batchHasBareMetal
              ? t('cluster.k8s.confirmForceDeleteAction')
              : t('cluster.list.confirmForceDeleteAction'),
          confirmVariant: 'danger' as const,
        }
      : {
          title: t('cluster.batchRemoveConfirmTitle'),
          description: t('cluster.batchDeleteConfirmDesc', {
            count: selectedIds.size,
          }),
          confirmLabel: t('cluster.list.confirmRemoveAction'),
          confirmVariant: 'primary' as const,
        }
    : batchAllAppInstances
      ? {
          title: t('cluster.batchDeleteConfirmTitle'),
          description: t('cluster.k8s.batchDeleteEphemeralDesc', {
            count: selectedIds.size,
          }),
          confirmLabel: t('cluster.k8s.confirmDeleteEphemeralAction'),
          confirmVariant: 'danger' as const,
        }
      : batchAllAppTemplates
        ? {
            title: t('cluster.batchDeleteConfirmTitle'),
            description: t('cluster.k8s.batchDeleteAppTemplatesDesc', {
              count: selectedIds.size,
            }),
            confirmLabel: t('cluster.k8s.confirmDeleteAppTemplateAction'),
            confirmVariant: 'danger' as const,
          }
        : {
            title: t('cluster.batchDeleteConfirmTitle'),
            description: t('cluster.batchDeleteConfirmDesc', {
              count: selectedIds.size,
            }),
            confirmLabel: t('common.delete'),
            confirmVariant: 'danger' as const,
          };

  const runBatchDelete = useCallback(async () => {
    const ids = Array.from(selectedIds);
    if (ids.length === 0 || batchBusy) {
      return;
    }
    setBatchBusy(true);
    setBatchResult(null);
    const outcome = {ok: 0, skipped: 0, failed: 0};
    const failedIds: number[] = [];
    for (const id of ids) {
      const target =
        clusters.find((c) => c.id === id) ??
        selectedClustersMapRef.current.get(id);
      const force = target
        ? resolveClusterDeleteForce(target, batchForceDelete)
        : batchForceDelete;
      const result = await services.cluster.deleteClusterSafe(id, {
        forceDelete: force,
      });
      if (result.success) {
        outcome.ok += 1;
        if (activeClusterIdParam === id) {
          updateQuery({cluster: null});
        }
        if (activeTemplateIdParam === id) {
          updateQuery({template: null, panel: null});
        }
      } else {
        outcome.failed += 1;
        failedIds.push(id);
      }
    }
    setBatchResult(outcome);
    setBatchBusy(false);
    setBatchDeleteOpen(false);
    setBatchForceDelete(false);
    setSelectedIds(new Set(failedIds));
    void loadClusters();
    const summary = t('cluster.batchResult', {
      ok: outcome.ok,
      skipped: outcome.skipped,
      failed: outcome.failed,
    });
    if (outcome.failed > 0 && outcome.ok === 0 && outcome.skipped === 0) {
      toast.error(summary);
    } else if (outcome.failed > 0 || outcome.skipped > 0) {
      toast.warning(summary);
    } else {
      toast.success(summary);
    }
  }, [
    activeClusterIdParam,
    activeTemplateIdParam,
    batchBusy,
    batchForceDelete,
    clusters,
    loadClusters,
    selectedIds,
    setSelectedIds,
    t,
    updateQuery,
  ]);

  const handleOpenTemplate = useCallback(
    (cluster: ClusterInfo, panel: K8sTemplatePanel = 'overview') => {
      flyOriginRef.current = null;
      updateQuery({
        scope: 'app_templates',
        cluster: null,
        template: String(cluster.id),
        panel,
      });
    },
    [updateQuery],
  );

  const handleOpenCluster = useCallback(
    (cluster: ClusterInfo | null) => {
      if (
        cluster &&
        getClusterCapabilitiesFromCluster(cluster).isK8sAppTemplate
      ) {
        handleOpenTemplate(cluster, 'overview');
        return;
      }
      updateQuery({
        cluster: cluster ? String(cluster.id) : null,
        template: null,
        panel: null,
      });
    },
    [handleOpenTemplate, updateQuery],
  );

  const nonTemplateClusters = useMemo(
    () =>
      displayClusters.filter(
        (c) => !getClusterCapabilitiesFromCluster(c).isK8sAppTemplate,
      ),
    [displayClusters],
  );

  const activeIndex = activeCluster
    ? nonTemplateClusters.findIndex((c) => c.id === activeCluster.id)
    : -1;

  const detailNav: DetailNav | undefined =
    activeIndex >= 0
      ? {
          index: activeIndex,
          total: nonTemplateClusters.length,
          onPrev: () => {
            if (activeIndex > 0) {
              flyOriginRef.current = null;
              handleOpenCluster(nonTemplateClusters[activeIndex - 1]);
            }
          },
          onNext: () => {
            if (activeIndex < nonTemplateClusters.length - 1) {
              flyOriginRef.current = null;
              handleOpenCluster(nonTemplateClusters[activeIndex + 1]);
            }
          },
        }
      : undefined;

  const hasActiveFilters =
    Boolean(urlQuery) ||
    filterStatus !== 'all' ||
    (filterScope === 'persistent' && filterMode !== 'all');

  const handleClearFilters = useCallback(() => {
    setSearchInput('');
    updateQuery({q: null, status: null, mode: null}, true);
  }, [updateQuery]);

  const handleRefresh = () => {
    setRefreshTick((n) => n + 1);
    void loadClusters();
  };

  const totalPages = Math.max(1, Math.ceil(displayTotal / PAGE_SIZE));
  const isSoleDefaultCluster = displayTotal === 1 && !hasActiveFilters;
  const listMcols =
    filterScope === 'app_templates'
      ? 'clusters-app-templates'
      : filterScope === 'app_instances'
        ? 'clusters-app-instances'
        : 'clusters';

  return (
    <div
      className={cn('arc-compact', layout.page, layout.pageViewport)}
      data-testid='cluster-main-page'
    >
      <WorkspaceHeader
        iconKey='clusters'
        title={t('cluster.title')}
        subtitle={t('cluster.description')}
        tabs={
          <ModuleNavTabs
            reorderGroupId='clusters-hosts'
            items={[
              {
                key: 'clusters',
                label: t('cluster.title'),
                href: '/clusters',
                iconKey: 'clusters',
              },
              {
                key: 'hosts',
                label: t('host.title'),
                href: '/hosts',
                iconKey: 'hosts',
              },
            ]}
            activeKey='clusters'
          />
        }
        actions={
          <div className='flex items-center gap-2'>
            <Button
              type='button'
              variant='secondary'
              size='sm'
              onClick={() => setIsCreateDialogOpen(true)}
            >
              <Plus className='size-3.5' aria-hidden />
              {t('cluster.registerCluster')}
            </Button>
            <DropdownMenu
              items={[
                {
                  label: t('cluster.k8s.createDropdownSession'),
                  icon: <Server className='size-3.5' aria-hidden />,
                  onSelect: () => setIsDeployWizardOpen(true),
                },
                {
                  label: t('cluster.k8s.createDropdownApp'),
                  icon: <Layers className='size-3.5' aria-hidden />,
                  onSelect: () => setIsAppTemplateDialogOpen(true),
                },
              ]}
              trigger={
                <Button
                  type='button'
                  size='sm'
                  data-testid='cluster-create-menu-btn'
                >
                  <Plus className='size-3.5' aria-hidden />
                  {t('cluster.createCluster')}
                  <ChevronDown className='size-3.5 opacity-80' aria-hidden />
                </Button>
              }
            />
          </div>
        }
      />

      <div className={layout.toolbar}>
        <SegmentedControl
          label={t('cluster.k8s.scopeFilterLabel')}
          value={filterScope}
          onValueChange={(v) => {
            clearSelection();
            setBatchResult(null);
            updateQuery(
              {
                scope: v === 'persistent' ? null : v,
                mode: v === 'persistent' ? filterMode : null,
                cluster: null,
                template: null,
                panel: null,
              },
              true,
            );
          }}
          options={[
            {value: 'persistent', label: t('cluster.k8s.scopePersistent')},
            {
              value: 'app_instances',
              label: t('cluster.k8s.scopeAppInstances'),
            },
            {
              value: 'app_templates',
              label: t('cluster.k8s.scopeAppTemplates'),
            },
          ]}
        />

        <div className='min-w-[126px] max-w-[180px] shrink-0'>
          <Select
            aria-label={t('cluster.list.statusFilterLabel')}
            value={filterStatus}
            onValueChange={(v) => updateQuery({status: v}, true)}
            data-testid='cluster-status-filter'
            options={[
              {value: 'all', label: t('cluster.allStatuses')},
              {value: ClusterStatus.RUNNING, label: t('cluster.statuses.running')},
              {
                value: ClusterStatus.DEPLOYING,
                label: t('cluster.statuses.deploying'),
              },
              {value: ClusterStatus.STOPPED, label: t('cluster.statuses.stopped')},
              {value: ClusterStatus.ERROR, label: t('cluster.statuses.error')},
            ]}
          />
        </div>

        <div className={layout.toolbarSearch}>
          <SearchField
            ref={searchRef}
            label={t('cluster.list.searchLabel')}
            value={searchInput}
            onValueChange={setSearchInput}
            placeholder={t('cluster.searchPlaceholder')}
            clearLabel={t('cluster.list.searchClear')}
            onKeyDown={(e) => {
              if (e.key === 'Enter') {
                updateQuery({q: searchInput.trim() || null}, true);
              } else if (e.key === 'Escape' && searchInput) {
                setSearchInput('');
                updateQuery({q: null}, true);
              }
            }}
          />
        </div>

        {filterScope === 'persistent' ? (
          <motion.div
            key='cluster-mode-filter'
            initial={{opacity: 0}}
            animate={{opacity: 1}}
            transition={{duration: 0.12}}
            className='min-w-[124px] max-w-[180px] shrink-0'
          >
            <Select
              aria-label={t('cluster.list.modeFilterLabel')}
              value={filterMode}
              onValueChange={(v) => updateQuery({mode: v}, true)}
              data-testid='cluster-mode-filter'
              options={[
                {value: 'all', label: t('cluster.allModes')},
                {value: DeploymentMode.HYBRID, label: t('cluster.modes.hybrid')},
                {
                  value: DeploymentMode.SEPARATED,
                  label: t('cluster.modes.separated'),
                },
              ]}
            />
          </motion.div>
        ) : null}

        <div className={layout.toolbarRight}>
          {filterScope === 'app_instances' && displayClusters.length > 0 ? (
            <motion.div
              key='cluster-cleanup-ephemeral'
              initial={{opacity: 0}}
              animate={{opacity: 1}}
              transition={{duration: 0.12}}
            >
              <Button
                type='button'
                variant='secondary'
                size='sm'
                onClick={() => setCleanupDialogOpen(true)}
                data-testid='cluster-cleanup-ephemeral-btn'
              >
                <Trash2 className='size-3.5' aria-hidden />
                {t('cluster.k8s.cleanupEphemeral')}
              </Button>
            </motion.div>
          ) : null}
          {hasActiveFilters ? (
            <Button
              type='button'
              variant='ghost'
              size='sm'
              onClick={handleClearFilters}
            >
              {t('common.clearFilters')}
            </Button>
          ) : null}
          <ViewToggle
            label={t('cluster.list.viewModeLabel')}
            value={viewMode}
            onValueChange={(v) =>
              updateQuery({view: v === 'list' ? null : v})
            }
            options={[
              {
                value: 'list',
                icon: AnimatedTable2Icon,
                ariaLabel: t('cluster.list.viewList'),
              },
              {
                value: 'grid',
                icon: AnimatedLayoutGridIcon,
                ariaLabel: t('cluster.list.viewGrid'),
              },
            ]}
          />
          <Button
            type='button'
            variant='secondary'
            size='sm'
            iconOnly
            aria-label={t('common.refresh')}
            title={t('common.refresh')}
            onClick={handleRefresh}
          >
            <motion.span
              key={refreshTick}
              initial={refreshTick > 0 ? {rotate: 0} : false}
              animate={{rotate: refreshTick > 0 ? 360 : 0}}
              transition={{duration: 0.6, ease: [0.22, 1, 0.36, 1]}}
              className='inline-flex'
            >
              <RefreshCw
                className={cn('size-3.5', loading && 'animate-spin')}
                aria-hidden
              />
            </motion.span>
          </Button>
        </div>
      </div>

      <div className={layout.split}>
        <div className='relative flex min-h-0 min-w-0 flex-1 flex-col'>
          <SegmentedPanelTransition
            activeKey={filterScope}
            order={CLUSTER_SCOPE_ORDER}
            className={cn(
              'flex min-h-0 flex-1 flex-col',
              activeCluster && 'overflow-visible!',
            )}
            panelClassName='flex min-h-0 flex-1 flex-col'
          >
            <div className={layout.listCol} data-mcols={listMcols}>
              <TableCard
              loading={loading || !isCurrentScopeLoaded}
              hasData={displayClusters.length > 0}
              skeletonColumns={filterScope === 'persistent' ? 7 : 6}
              skeletonRows={6}
              error={isCurrentScopeLoaded ? error : null}
              onRetry={() => void loadClusters()}
              pagination={
                displayTotal > 0
                  ? {
                      currentPage,
                      totalPages,
                      pageSize: PAGE_SIZE,
                      totalItems: displayTotal,
                      onPageChange: (page) =>
                        updateQuery({page: page > 1 ? String(page) : null}),
                    }
                  : undefined
              }
              empty={
                scopePendingFirstLoad ? null : hasActiveFilters ? (
                <EmptyState
                  title={
                    urlQuery
                      ? `${t('cluster.list.emptyFilteredTitle')} ("${urlQuery}")`
                      : t('cluster.list.emptyFilteredTitle')
                  }
                  description={t('cluster.list.emptyFilteredDesc')}
                  action={
                    <Button
                      type='button'
                      size='sm'
                      variant='secondary'
                      onClick={handleClearFilters}
                    >
                      {t('common.clearFilters')}
                    </Button>
                  }
                />
              ) : filterScope === 'app_instances' ? (
                <EmptyState
                  icon={<AppInstancesEmptyIllustration />}
                  title={t('cluster.k8s.appEmptyInstancesTitle')}
                  description={t('cluster.k8s.appEmptyInstancesDesc')}
                  action={
                    <div className='flex flex-wrap items-center justify-center gap-2'>
                      <Button
                        type='button'
                        size='sm'
                        onClick={() => router.push('/workbench')}
                      >
                        <ArrowUpRight className='size-3.5' aria-hidden />
                        {t('cluster.k8s.appOpenWorkbench')}
                      </Button>
                      <Button
                        type='button'
                        size='sm'
                        variant='secondary'
                        onClick={() => setIsAppTemplateDialogOpen(true)}
                      >
                        <Plus className='size-3.5' aria-hidden />
                        {t('cluster.k8s.createAppTemplate')}
                      </Button>
                    </div>
                  }
                />
              ) : filterScope === 'app_templates' ? (
                <EmptyState
                  icon={<AppInstancesEmptyIllustration />}
                  title={t('cluster.k8s.appEmptyTemplatesTitle')}
                  description={t('cluster.k8s.appEmptyTemplatesDesc')}
                  action={
                    <Button
                      type='button'
                      size='sm'
                      onClick={() => setIsAppTemplateDialogOpen(true)}
                    >
                      <Plus className='size-3.5' aria-hidden />
                      {t('cluster.k8s.createAppTemplate')}
                    </Button>
                  }
                />
              ) : (
                <EmptyState
                  icon={<ClusterEmptyIllustration />}
                  title={t('cluster.list.emptyFirstTitle')}
                  description={t('cluster.list.emptyFirstDesc')}
                  action={
                    <div className='flex flex-wrap items-center justify-center gap-2'>
                      <Button
                        type='button'
                        size='sm'
                        onClick={() => setIsDeployWizardOpen(true)}
                      >
                        <Plus className='size-3.5' aria-hidden />
                        {t('cluster.createCluster')}
                      </Button>
                      <Button
                        type='button'
                        size='sm'
                        variant='secondary'
                        onClick={() => setIsCreateDialogOpen(true)}
                      >
                        <Plus className='size-3.5' aria-hidden />
                        {t('cluster.registerCluster')}
                      </Button>
                    </div>
                  }
                />
              )
            }
          >
            {!error && displayWarnings.length > 0 ? (
              <div
                className='border-b border-(--border) bg-amber-500/5 px-4 py-2 text-xs text-amber-800 dark:text-amber-200'
                role='status'
                data-testid='cluster-list-warnings'
              >
                {t('cluster.list.configWarnings', {count: displayWarnings.length})}
              </div>
            ) : null}
            {!error && localAdoptHint ? (
              <div
                className='flex flex-wrap items-center justify-between gap-2 border-b border-(--border) bg-sky-500/5 px-4 py-2 text-xs'
                role='status'
                data-testid='local-cluster-adopt-banner'
              >
                <span className='text-sky-800 dark:text-sky-200'>
                  {t('cluster.list.localClusterAdoptHint', {
                    count: localAdoptHint.count,
                    name: localAdoptHint.hostName,
                  })}
                </span>
                <Button
                  type='button'
                  size='sm'
                  variant='secondary'
                  onClick={() => {
                    setAdoptPreset({
                      hostId: localAdoptHint.hostId,
                      namespace: localAdoptHint.namespace,
                    });
                    setIsCreateDialogOpen(true);
                  }}
                  data-testid='local-cluster-adopt-action'
                >
                  {t('cluster.list.localClusterAdoptAction')}
                </Button>
              </div>
            ) : null}
            <LayoutGroup id='clusters-view'>
              {viewMode === 'grid' ? (
                <div
                  className='grid min-h-0 flex-1 content-start grid-cols-[repeat(auto-fill,minmax(320px,1fr))] gap-4 overflow-y-auto p-4'
                  data-testid='cluster-grid-view'
                >
                  {displayClusters.map((cluster) => (
                    <ClusterCard
                      key={cluster.id}
                      cluster={cluster}
                      active={
                        getClusterCapabilitiesFromCluster(cluster)
                          .isK8sAppTemplate
                          ? activeTemplateIdParam === cluster.id
                          : activeCluster?.id === cluster.id
                      }
                      selected={selectedIds.has(cluster.id)}
                      isDefault={isSoleDefaultCluster}
                      operating={operatingClusterId === cluster.id}
                      morph={morph}
                      flyOrigin={flyOriginRef}
                      onSelect={handleOpenCluster}
                      onToggleSelect={(target, checked) =>
                        toggleSelect(target.id, checked)
                      }
                      onEdit={handleEditCluster}
                      onUpgrade={handleUpgradeCluster}
                      onLifecycle={requestLifecycle}
                      onDelete={requestDelete}
                    />
                  ))}
                </div>
              ) : (
                <ClusterListTable
                  scope={filterScope}
                  clusters={displayClusters}
                  activeClusterId={activeCluster?.id ?? null}
                  activeTemplateId={activeTemplateIdParam}
                  selectedIds={selectedIds}
                  pageAllSelected={pageAllSelected}
                  pageSomeSelected={pageSomeSelected}
                  onToggleSelect={toggleSelect}
                  onToggleSelectPage={toggleSelectPage}
                  isSoleDefaultCluster={isSoleDefaultCluster}
                  operatingClusterId={operatingClusterId}
                  morph={morph}
                  flyOrigin={flyOriginRef}
                  onOpen={handleOpenCluster}
                  onEdit={handleEditCluster}
                  onUpgrade={handleUpgradeCluster}
                  onLifecycle={requestLifecycle}
                  onDelete={requestDelete}
                />
              )}
            </LayoutGroup>
          </TableCard>
            </div>
          </SegmentedPanelTransition>

          <BatchBar
            selectedCount={selectedIds.size}
            busy={batchBusy}
            testId='cluster-batch-bar'
            result={
              batchResult
                ? t('cluster.batchResult', {
                    ok: batchResult.ok,
                    skipped: batchResult.skipped,
                    failed: batchResult.failed,
                  })
                : null
            }
            onClear={() => {
              clearSelection();
              setBatchResult(null);
            }}
          >
            <Button
              type='button'
              size='sm'
              variant='secondary'
              disabled={batchBusy || selectedIds.size === 0}
              onClick={() => {
                setBatchForceDelete(false);
                setBatchDeleteOpen(true);
              }}
            >
              <Trash2 className='size-3.5' aria-hidden />
              {t('cluster.batchDelete')}
            </Button>
          </BatchBar>
        </div>

        <DetailHost
          open={activeCluster != null}
          hasContent={drawerCluster != null}
          onOpenChange={(open) => {
            if (!open) {
              flyOriginRef.current = null;
              handleOpenCluster(null);
            }
          }}
          narrow={narrow}
          title={drawerCluster?.name ?? ''}
          meta={
            drawerCluster
              ? drawerCluster.cluster_code || `#${drawerCluster.id}`
              : undefined
          }
          nav={detailNav}
          drawerWidth='w-[min(92vw,480px)]'
          flyOrigin={flyOriginRef}
          nameSlot='title'
        >
          {drawerCluster ? (
            <ClusterQuickDetail
              key={drawerCluster.id}
              cluster={drawerCluster}
              operatingAction={
                operatingClusterId === drawerCluster.id ? operatingAction : null
              }
              refreshTick={quickDetailRefreshTick}
              onEdit={handleEditCluster}
              onUpgrade={handleUpgradeCluster}
              onLifecycle={requestLifecycle}
              onDelete={requestDelete}
              onManageTemplate={handleOpenTemplate}
            />
            ) : null}
          </DetailHost>
      </div>

      <K8sAppTemplateDrawer
        open={activeTemplateIdParam !== null && editingAppTemplate === null}
        templateId={activeTemplateIdParam}
        initialCluster={activeTemplateInitialCluster}
        panel={activeTemplatePanel}
        onPanelChange={(nextPanel) =>
          updateQuery({panel: nextPanel === 'overview' ? null : nextPanel})
        }
        onOpenChange={(open) => {
          if (!open) {
            updateQuery({template: null, panel: null});
          }
        }}
        onEdit={(template) => setEditingAppTemplate(template)}
        onDelete={requestDelete}
        onRedirectNonTemplate={(nonTemplateCluster) =>
          updateQuery({
            template: null,
            panel: null,
            cluster: String(nonTemplateCluster.id),
          })
        }
        refreshTick={templateDrawerRefreshTick}
      />

      {lifecycleDialogs}

      <ConfirmDialog
        open={batchDeleteOpen}
        onOpenChange={(open) => {
          if (!open) {
            setBatchDeleteOpen(false);
            setBatchForceDelete(false);
          }
        }}
        title={batchDeleteMeta.title}
        description={batchDeleteMeta.description}
        cancelLabel={t('common.cancel')}
        confirmLabel={batchDeleteMeta.confirmLabel}
        confirmVariant={batchDeleteMeta.confirmVariant}
        loading={batchBusy}
        dialogTestId='cluster-batch-delete-dialog'
        onConfirm={() => void runBatchDelete()}
      >
        <ClusterProductionHosts
          hosts={selectedClusters.flatMap((c) => c.production_hosts ?? [])}
        />
        {batchHasOptionalForce ? (
          <div className='space-y-2.5'>
            <Checkbox
              checked={batchForceDelete}
              onCheckedChange={(v) => setBatchForceDelete(v === true)}
              label={
                batchHasBareMetal && batchHasK8sSession
                  ? t('cluster.batchForceDeleteMixedOption')
                  : batchHasK8sSession
                    ? t('cluster.batchForceDeleteK8sOption')
                    : t('cluster.forceDeleteOption')
              }
            />
          </div>
        ) : null}
      </ConfirmDialog>

      <ConfirmDialog
        open={cleanupDialogOpen}
        onOpenChange={setCleanupDialogOpen}
        title={t('cluster.k8s.cleanupEphemeralTitle')}
        description={t('cluster.k8s.cleanupEphemeralDesc')}
        cancelLabel={t('common.cancel')}
        confirmLabel={t('cluster.k8s.cleanupEphemeral')}
        confirmVariant='danger'
        loading={cleaningUp}
        onConfirm={() => void handleCleanupEphemeral()}
      />

      <K8sAppTemplateDialog
        open={isAppTemplateDialogOpen || editingAppTemplate !== null}
        onOpenChange={(open) => {
          if (!open) {
            setIsAppTemplateDialogOpen(false);
            setEditingAppTemplate(null);
          }
        }}
        template={editingAppTemplate}
        onSuccess={() => {
          const wasEditing = editingAppTemplate !== null;
          setIsAppTemplateDialogOpen(false);
          setEditingAppTemplate(null);
          notifyOnboardingResourcesChanged();
          if (wasEditing) {
            setTemplateDrawerRefreshTick((v) => v + 1);
            setQuickDetailRefreshTick((v) => v + 1);
          }
          if (
            !wasEditing &&
            (filterScope !== 'app_templates' ||
              filterStatus !== 'all' ||
              filterMode !== 'all' ||
              urlQuery !== '' ||
              currentPage !== 1)
          ) {
            updateQuery(
              {
                scope: 'app_templates',
                status: null,
                mode: null,
                q: null,
                page: null,
                cluster: null,
                template: null,
                panel: null,
              },
              true,
            );
            return;
          }
          void loadClusters();
        }}
      />

      <CreateClusterDialog
        open={isCreateDialogOpen}
        onOpenChange={(nextOpen) => {
          setIsCreateDialogOpen(nextOpen);
          if (!nextOpen) {
            setAdoptPreset(null);
          }
        }}
        initialInfraTarget={adoptPreset ? 'kubernetes' : undefined}
        initialK8sHostId={adoptPreset?.hostId}
        initialK8sNamespace={adoptPreset?.namespace}
        onSuccess={() => {
          setIsCreateDialogOpen(false);
          setAdoptPreset(null);
          setLocalAdoptHint(null);
          notifyOnboardingResourcesChanged();
          void loadClusters();
        }}
      />

      <ClusterDeployWizard
        open={isDeployWizardOpen}
        onOpenChange={setIsDeployWizardOpen}
        onComplete={() => {
          notifyOnboardingResourcesChanged();
          void loadClusters();
        }}
      />

      {editingCluster ? (
        <EditClusterDialog
          open={editingCluster !== null}
          onOpenChange={(open) => {
            if (!open) {
              setEditingCluster(null);
            }
          }}
          cluster={editingCluster}
          onSuccess={() => {
            setEditingCluster(null);
            void loadClusters();
            toast.success(t('cluster.updateSuccess'));
          }}
        />
      ) : null}

      {upgradingK8sCluster ? (
        <K8sUpgradeImageDialog
          productionHosts={upgradingK8sCluster.production_hosts}
          open
          onOpenChange={(open) => {
            if (!open) {
              setUpgradingK8sCluster(null);
            }
          }}
          clusterId={upgradingK8sCluster.id}
          currentImage={getClusterK8sImage(upgradingK8sCluster)}
          onUpgraded={() => {
            setUpgradingK8sCluster(null);
            setQuickDetailRefreshTick((n) => n + 1);
            void loadClusters();
          }}
        />
      ) : null}
    </div>
  );
}

interface ClusterListTableProps {
  scope: ScopeFilter;
  clusters: ClusterInfo[];
  activeClusterId: number | null;
  activeTemplateId: number | null;
  selectedIds: Set<number>;
  pageAllSelected: boolean;
  pageSomeSelected: boolean;
  onToggleSelect: (id: number, on: boolean) => void;
  onToggleSelectPage: (on: boolean) => void;
  isSoleDefaultCluster: boolean;
  operatingClusterId: number | null;
  morph: ViewMorph;
  flyOrigin: RefObject<HTMLElement | null>;
  onOpen: (cluster: ClusterInfo) => void;
  onEdit: (cluster: ClusterInfo) => void;
  onUpgrade: (cluster: ClusterInfo) => void;
  onLifecycle: (cluster: ClusterInfo, operation: OperationType) => void;
  onDelete: (cluster: ClusterInfo) => void;
}

function ClusterListTable({
  scope,
  clusters,
  activeClusterId,
  activeTemplateId,
  selectedIds,
  pageAllSelected,
  pageSomeSelected,
  onToggleSelect,
  onToggleSelectPage,
  isSoleDefaultCluster,
  operatingClusterId,
  morph,
  flyOrigin,
  onOpen,
  onEdit,
  onUpgrade,
  onLifecycle,
  onDelete,
}: ClusterListTableProps) {
  const t = useTranslations();
  const router = useRouter();

  return (
    <>
      <motion.div
        className={layout.rowHead}
        role='row'
        initial={morph.morphing ? {opacity: 0} : false}
        animate={{opacity: 1}}
        transition={morph.fadeTransition}
      >
        <Checkbox
          checked={
            pageAllSelected ? true : pageSomeSelected ? 'indeterminate' : false
          }
          onCheckedChange={(v) => onToggleSelectPage(v === true)}
          aria-label={t('cluster.selectAll')}
        />
        {scope === 'app_templates' ? (
          <>
            <span>{t('cluster.k8s.templateName')}</span>
            <span>{t('cluster.status')}</span>
            <span>{t('cluster.k8s.namespace')}</span>
            <span>{t('cluster.k8s.imageOrVersion')}</span>
            <span className='text-right'>{t('cluster.actions')}</span>
          </>
        ) : scope === 'app_instances' ? (
          <>
            <span>{t('cluster.k8s.instanceName')}</span>
            <span>{t('cluster.status')}</span>
            <span>{t('cluster.k8s.namespace')}</span>
            <span>{t('cluster.version')}</span>
            <span className='text-right'>{t('cluster.actions')}</span>
          </>
        ) : (
          <>
            <span>{t('cluster.name')}</span>
            <span>{t('cluster.status')}</span>
            <span>{t('cluster.deploymentMode')}</span>
            <span>{t('cluster.version')}</span>
            <span>{t('cluster.list.onlineNodes')}</span>
            <span className='text-right'>{t('cluster.actions')}</span>
          </>
        )}
      </motion.div>
      <div className={layout.tableScroll} data-testid='cluster-list-view'>
        {clusters.map((cluster) => {
          const operating = operatingClusterId === cluster.id;
          const {canStart, canStop, canRestart, canDelete} =
            getClusterActionFlags(cluster);
          const caps = getClusterCapabilitiesFromCluster(cluster);
          const isActive = caps.isK8sAppTemplate
            ? activeTemplateId === cluster.id
            : activeClusterId === cluster.id;
          const modeKey = `cluster.modes.${cluster.deployment_mode}`;
          const modeLabel = t.has(modeKey)
            ? t(modeKey)
            : cluster.deployment_mode;
          const k8sImage = caps.isKubernetes ? getClusterK8sImage(cluster) : '';
          const k8sNamespace = caps.isKubernetes
            ? getClusterK8sNamespace(cluster)
            : '';
          const totalNodes = cluster.node_count ?? 0;
          const onlineNodes = cluster.online_nodes ?? 0;
          const hasOffline =
            caps.hasPersistentNodes &&
            totalNodes > 0 &&
            onlineNodes < totalNodes;
          const subText =
            cluster.description ||
            (caps.isK8sAppTemplate && scope !== 'app_templates'
              ? k8sImage
              : '') ||
            cluster.cluster_code ||
            `#${cluster.id}`;

          const openPrimaryEntry = () => {
            if (caps.isK8sAppTemplate) {
              onOpen(cluster);
              return;
            }
            router.push(`/clusters/${cluster.id}`);
          };

          const menuItems: DropdownItem[] = [
            {
              label: caps.isK8sAppTemplate
                ? t('cluster.k8s.manageTemplate')
                : t('cluster.list.openConsole'),
              icon: <ArrowUpRight className='size-3.5' aria-hidden />,
              onSelect: openPrimaryEntry,
            },
            ...(caps.canEdit
              ? [
                  {
                    label: t('common.edit'),
                    icon: <Pencil className='size-3.5' aria-hidden />,
                    onSelect: () => onEdit(cluster),
                  },
                ]
              : []),
            ...(caps.supportsLifecycleOps
              ? [
                  {
                    label: t('stUpgrade.entry'),
                    icon: <CircleArrowUp className='size-3.5' aria-hidden />,
                    onSelect: () => onUpgrade(cluster),
                  },
                  {
                    label: t('cluster.start'),
                    icon: <Play className='size-3.5' aria-hidden />,
                    disabled: !canStart || operating,
                    separatorBefore: true,
                    onSelect: () => onLifecycle(cluster, OperationType.START),
                  },
                  {
                    label: t('cluster.stop'),
                    icon: <Square className='size-3.5' aria-hidden />,
                    disabled: !canStop || operating,
                    onSelect: () => onLifecycle(cluster, OperationType.STOP),
                  },
                  {
                    label: t('cluster.restart'),
                    icon: <RotateCcw className='size-3.5' aria-hidden />,
                    disabled: !canRestart || operating,
                    onSelect: () => onLifecycle(cluster, OperationType.RESTART),
                  },
                ]
              : []),
            {
              label: t('common.delete'),
              icon: <Trash2 className='size-3.5' aria-hidden />,
              disabled: !canDelete || operating,
              destructive: true,
              separatorBefore: true,
              onSelect: () => onDelete(cluster),
            },
          ];

          const triggerOpen = (el: HTMLElement | null) => {
            flyOrigin.current = el;
            onOpen(cluster);
          };

          return (
            <motion.div
              key={cluster.id}
              layout={morph.layout}
              layoutId={morph.id(String(cluster.id))}
              layoutDependency={morph.layoutDependency}
              transition={morph.transition}
              data-morphing={morph.morphing ? 'true' : undefined}
              data-cluster-row
              aria-current={isActive ? 'true' : undefined}
              data-testid={`cluster-row-${cluster.id}`}
              className={cn(layout.row, isActive && layout.rowActive)}
              onClick={(e) => {
                if (
                  (e.target as HTMLElement).closest(
                    '[data-row-actions], button, a, input, [role="menuitem"], [role="checkbox"]',
                  )
                ) {
                  return;
                }
                triggerOpen(e.currentTarget);
              }}
            >
              <Checkbox
                checked={selectedIds.has(cluster.id)}
                onCheckedChange={(v) => onToggleSelect(cluster.id, v === true)}
                aria-label={t('cluster.selectRow', {name: cluster.name})}
              />
              <div className={layout.rowName}>
                <div className={cn(layout.rowNameInline, 'flex-wrap gap-y-1')}>
                  <button
                    type='button'
                    onClick={(e) => {
                      e.stopPropagation();
                      const rowEl =
                        e.currentTarget.closest<HTMLElement>(
                          '[data-cluster-row]',
                        );
                      triggerOpen(rowEl ?? e.currentTarget);
                    }}
                    className='min-w-[6rem] max-w-full cursor-pointer rounded-sm text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/60'
                  >
                    <motion.span
                      layout={morph.positionLayout}
                      layoutId={morph.id(String(cluster.id), 'title')}
                      layoutDependency={morph.layoutDependency}
                      transition={morph.transition}
                      className='block min-w-0 max-w-full'
                    >
                      <TruncatedText
                        text={cluster.name}
                        className={layout.name}
                        detailName
                      />
                    </motion.span>
                  </button>
                  <span className='shrink-0'>
                    <EnvironmentBadge environment={cluster.environment} />
                  </span>
                  {isSoleDefaultCluster ? (
                    <NeutralChip>{t('cluster.defaultBadge')}</NeutralChip>
                  ) : null}
                  <NeutralChip>{caps.deployModeLabel}</NeutralChip>
                  {caps.isK8sAppTemplate ? (
                    <SoftChip tone='blue'>
                      {t('cluster.k8s.appTemplateBadge')}
                    </SoftChip>
                  ) : caps.isK8sAppInstance ? (
                    <>
                      <SoftChip tone='amber'>
                        {t('cluster.k8s.appInstanceBadge')}
                      </SoftChip>
                      {cluster.source_job_instance_id ? (
                        <button
                          type='button'
                          data-testid={`cluster-instance-job-${cluster.id}`}
                          title={`${t('cluster.k8s.linkedJob')} #${cluster.source_job_instance_id}`}
                          aria-label={`${t('cluster.k8s.linkedJob')} #${cluster.source_job_instance_id}`}
                          onClick={(e) => {
                            e.stopPropagation();
                            router.push(
                              `/workbench?job=${cluster.source_job_instance_id}`,
                            );
                          }}
                          className='cursor-pointer rounded-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/60'
                        >
                          <NeutralChip className='font-mono tabular-nums transition-colors hover:bg-muted'>
                            #{cluster.source_job_instance_id}
                          </NeutralChip>
                        </button>
                      ) : null}
                    </>
                  ) : null}
                  {cluster.config_error ? (
                    <span data-testid={`cluster-config-error-${cluster.id}`}>
                      <SoftChip tone='amber'>
                        {t('cluster.list.configReadFailed')}
                      </SoftChip>
                    </span>
                  ) : null}
                </div>
                <TruncatedText text={subText} className={layout.sub} />
              </div>

              <div className='flex min-w-0 items-center'>
                <motion.span
                  layout={morph.positionLayout}
                  layoutId={morph.id(String(cluster.id), 'status')}
                  layoutDependency={morph.layoutDependency}
                  transition={morph.transition}
                  className='inline-flex min-w-0'
                >
                  <ClusterStatusChip cluster={cluster} />
                </motion.span>
              </div>

              {scope === 'app_templates' ? (
                <>
                  <TruncatedText
                    text={k8sNamespace}
                    mono
                    className='text-xs text-muted-foreground'
                  />
                  <TruncatedText
                    text={
                      k8sImage || (cluster.version ? `v${cluster.version}` : '')
                    }
                    mode={k8sImage ? 'image' : 'end'}
                    mono
                    className='text-xs text-muted-foreground tabular-nums'
                  />
                </>
              ) : scope === 'app_instances' ? (
                <>
                  <TruncatedText
                    text={k8sNamespace}
                    mono
                    className='text-xs text-muted-foreground'
                  />
                  <span className='truncate font-mono text-xs text-muted-foreground tabular-nums'>
                    {cluster.version ? `v${cluster.version}` : '-'}
                  </span>
                </>
              ) : (
                <>
                  <div className='flex min-w-0 items-center'>
                    <motion.span
                      layout={morph.positionLayout}
                      layoutId={morph.id(String(cluster.id), 'mode')}
                      layoutDependency={morph.layoutDependency}
                      transition={morph.transition}
                      className='inline-flex min-w-0 max-w-full'
                    >
                      <NeutralChip title={modeLabel}>{modeLabel}</NeutralChip>
                    </motion.span>
                  </div>

                  <TruncatedText
                    text={cluster.version ? `v${cluster.version}` : '-'}
                    mono
                    className='text-xs text-muted-foreground tabular-nums'
                  />

                  {caps.hasPersistentNodes ? (
                    <span className='truncate text-xs tabular-nums'>
                      <span
                        className={cn(
                          'font-medium',
                          hasOffline
                            ? 'text-rose-600 dark:text-rose-400'
                            : 'text-foreground',
                        )}
                      >
                        {onlineNodes}
                      </span>
                      <span className='text-muted-foreground'> / {totalNodes}</span>
                    </span>
                  ) : (
                    <TruncatedText
                      text={k8sNamespace}
                      mono
                      className='text-xs text-muted-foreground'
                    />
                  )}
                </>
              )}

              <div
                data-row-actions
                className={layout.rowActions}
                onClick={(e) => e.stopPropagation()}
                onPointerDown={(e) => e.stopPropagation()}
                onKeyDown={(e) => e.stopPropagation()}
              >
                <Button
                  type='button'
                  variant='ghost'
                  size='sm'
                  iconOnly
                  aria-label={
                    caps.isK8sAppTemplate
                      ? t('cluster.k8s.manageTemplate')
                      : t('cluster.list.openConsole')
                  }
                  title={
                    caps.isK8sAppTemplate
                      ? t('cluster.k8s.manageTemplate')
                      : t('cluster.list.openConsole')
                  }
                  onClick={() => {
                    if (caps.isK8sAppTemplate) {
                      triggerOpen(null);
                      return;
                    }
                    router.push(`/clusters/${cluster.id}`);
                  }}
                >
                  <ArrowUpRight className='size-3.5' aria-hidden />
                </Button>
                <DropdownMenu
                  items={menuItems}
                  trigger={
                    <Button
                      type='button'
                      variant='ghost'
                      size='sm'
                      iconOnly
                      aria-label={t('common.moreActions')}
                    >
                      <MoreHorizontal className='size-4' aria-hidden />
                    </Button>
                  }
                />
              </div>
            </motion.div>
          );
        })}
      </div>
    </>
  );
}
