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
import {useTranslations} from 'next-intl';
import {useSearchParams} from 'next/navigation';
import {Button} from '@/components/ui/button';
import {Input} from '@/components/ui/input';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import {
  Card,
  CardContent,
} from '@/components/ui/card';
import {Tabs, TabsContent, TabsList, TabsTrigger} from '@/components/arc/tabs/tabs';
import {OfflineManualGuide} from '@/components/common/layout/OfflineManualGuide';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import {Checkbox} from '@/components/ui/checkbox';
import {toast} from '@/lib/toast';
import {CheckSquare, DownloadCloud, HardDrive, Search, TriangleAlert} from 'lucide-react';
import {
  AnimatedDownloadIcon as Download,
  AnimatedPackageIcon as Package,
  AnimatedRefreshCwIcon as RefreshCw,
  AnimatedServerIcon as Server,
  AnimatedTrash2Icon as Trash2,
  AnimatedUploadIcon as Upload,
} from '@/components/icons/animated';
import {AnimatePresence, motion, useReducedMotion} from 'motion/react';
import {motionTokens} from '@/components/arc/lib/motion-tokens';
import {
  WorkspaceHeader,
  StatPillsBar,
  SegmentedPanelTransition,
  ModuleNavTabs,
  type StatPillItem,
} from '@/components/common/layout';
import {PluginService} from '@/lib/services/plugin';
import {usePackages} from '@/hooks/use-installer';
import {
  resolveSeatunnelVersion,
  resolveSelectableSeatunnelVersions,
} from '@/lib/seatunnel-version';
import {resolvePreferredClusterId} from '@/lib/cluster-preference';
import {ClusterService} from '@/lib/services/cluster';
import type {
  Plugin,
  MirrorSource,
  AvailablePluginsResponse,
  LocalPlugin,
  PluginDownloadProgress,
  InstalledPlugin,
  PluginDependency,
  OfficialDependenciesResponse,
  PluginListSource,
} from '@/lib/services/plugin';
import type {ClusterInfo} from '@/lib/services/cluster';
import {
  matchesConnectorProcessingMode,
  getConnectorSemanticIcon,
} from './connector-quick-helper';
import {PluginGrid} from './PluginGrid';
import {PluginDetailDialog} from './PluginDetailDialog';
import {InstallPluginDialog} from './InstallPluginDialog';
import {BatchInstallDialog} from './BatchInstallDialog';
import {InstalledClusterStack} from './InstalledClusterStack';
import {resolvePluginDownloadFailureMessage} from './plugin-download-status';
import {buildPluginPageVariants} from './plugin-motion';
import {
  mergeArtifactProfilesIntoMemory,
  normalizeProfileKeys,
  pluginRequiresProfileSelection,
  resolveInstallProfileKeys,
} from './plugin-profile-selection';
import {shouldRefreshAfterInstallDialogClose} from './install-dialog-session';
import {shouldShowSeedCatalogNotice} from './plugin-catalog-notice';
import {Pagination} from '@/components/ui/pagination';
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog';
import {DropdownMenuItem} from '@/components/ui/dropdown-menu';
import {formatDateTimeTz} from '@/lib/timezone';
import {
  MarketplaceViewToggle,
  MarketplaceMorphCatalog,
  runWithConcurrency,
  useMarketplaceViewMode,
  type MarketplaceCatalogItem,
  type MarketplaceSelectionState,
} from '@/components/common/marketplace';

interface InstallDialogContext {
  plugin: Plugin;
  version: string;
  selectedProfileKeys: string[];
  attachedConnectors: string[];
  dependencies: PluginDependency[];
}

function splitAutomaticAttachments(dependencies?: PluginDependency[]) {
  const items = dependencies || [];
  return {
    attachedConnectors: Array.from(
      new Set(
        items
          .filter((item) => item.target_dir === 'connectors')
          .map((item) => item.artifact_id),
      ),
    ),
    dependencies: items,
  };
}

function pluginDownloadKey(name: string, version: string): string {
  return `${name}:${version}`;
}

function pluginClusterInstallKey(name: string, version: string): string {
  return `${name}:${version}`;
}

const PLUGIN_TAB_ORDER = ['available', 'local', 'custom'] as const;

export function PluginMain() {
  const t = useTranslations();
  const reduceMotion = useReducedMotion() ?? false;
  const {container: containerVariants, item: itemVariants} = useMemo(
    () => buildPluginPageVariants(reduceMotion),
    [reduceMotion],
  );
  const [availableViewMode, setAvailableViewMode] = useMarketplaceViewMode(
    'stx.marketplace.plugins.available.view',
    'card',
  );
  const [localViewMode, setLocalViewMode] = useMarketplaceViewMode(
    'stx.marketplace.plugins.local.view',
    'table',
  );

  const [plugins, setPlugins] = useState<Plugin[]>([]);
  const [total, setTotal] = useState(0);
  const [loading, setLoading] = useState(true);
  const [refreshingConnectors, setRefreshingConnectors] = useState(false);
  const [catalogRefreshedAt, setCatalogRefreshedAt] = useState<string>('');
  const [pluginsDir, setPluginsDir] = useState('');
  const [catalogSource, setCatalogSource] = useState<PluginListSource | null>(
    null,
  );
  const [error, setError] = useState<string | null>(null);

  const searchParams = useSearchParams();
  const [searchKeyword, setSearchKeyword] = useState(
    () => searchParams?.get('q')?.trim() ?? '',
  );
  const [filterCategory, setFilterCategory] = useState<string>('all');
  const [selectedMirror, setSelectedMirror] = useState<MirrorSource>('aliyun');
  const [selectedVersion, setSelectedVersion] = useState<string>('');
  const [activeTab, setActiveTab] = useState<'available' | 'local' | 'custom'>(
    'available',
  );
  const userOverrideVersionRef = useRef(false);
  const {packages, loading: packagesLoading} = usePackages();
  const defaultPackageVersion = useMemo(
    () => resolveSeatunnelVersion(packages),
    [packages],
  );
  const [preferenceClusters, setPreferenceClusters] = useState<ClusterInfo[]>(
    [],
  );
  const [preferenceClustersLoaded, setPreferenceClustersLoaded] =
    useState(false);

  const [localPlugins, setLocalPlugins] = useState<LocalPlugin[]>([]);
  const [localPluginsLoading, setLocalPluginsLoading] = useState(false);
  const [deleteDialogOpen, setDeleteDialogOpen] = useState(false);
  const [pluginToDelete, setPluginToDelete] = useState<LocalPlugin | null>(
    null,
  );
  const [deleteUninstallClusterIds, setDeleteUninstallClusterIds] = useState<
    Set<number>
  >(new Set());
  const [isDeletingLocalPlugin, setIsDeletingLocalPlugin] = useState(false);

  const [localPluginsPage, setLocalPluginsPage] = useState(1);
  const [localPluginsPageSize, setLocalPluginsPageSize] = useState(10);

  const [selectedPlugin, setSelectedPlugin] = useState<Plugin | null>(null);
  const [isDetailOpen, setIsDetailOpen] = useState(false);
  const [isInstallOpen, setIsInstallOpen] = useState(false);
  const [installContext, setInstallContext] = useState<InstallDialogContext | null>(null);
  const installDialogMutatedRef = useRef(false);
  const [selectedProfileKeysByPlugin, setSelectedProfileKeysByPlugin] = useState<Record<string, string[]>>({});
  const [isBatchProfileDialogOpen, setIsBatchProfileDialogOpen] = useState(false);
  const [batchProfilePlugins, setBatchProfilePlugins] = useState<Plugin[]>([]);
  const [batchProfileOfficialDeps, setBatchProfileOfficialDeps] = useState<
    Record<string, OfficialDependenciesResponse | null>
  >({});
  const [batchProfileLoading, setBatchProfileLoading] = useState(false);
  const [activeBatchProfileTab, setActiveBatchProfileTab] = useState('');
  const [batchProfilePurpose, setBatchProfilePurpose] = useState<'all' | 'selected'>(
    'all',
  );
  const [pendingSelectedDownloads, setPendingSelectedDownloads] = useState<
    Plugin[] | null
  >(null);
  const [batchFailedKind, setBatchFailedKind] = useState<
    'download-available' | 'delete-local' | 'uninstall-local' | null
  >(null);
  const [selectedAvailablePlugins, setSelectedAvailablePlugins] = useState<
    Set<string>
  >(new Set());
  const [batchFailedIds, setBatchFailedIds] = useState<Set<string>>(new Set());
  const [batchConfirm, setBatchConfirm] = useState<null | {
    kind: 'delete-local' | 'uninstall-local';
    ids: string[];
    names: string[];
  }>(null);

  const [downloadingPlugins, setDownloadingPlugins] = useState<Set<string>>(
    new Set(),
  );
  const [downloadedPlugins, setDownloadedPlugins] = useState<Set<string>>(
    new Set(),
  );
  const [isDownloadingAll, setIsDownloadingAll] = useState(false);

  const [activeDownloads, setActiveDownloads] = useState<
    PluginDownloadProgress[]
  >([]);

  const [selectedLocalPlugins, setSelectedLocalPlugins] = useState<Set<string>>(
    new Set(),
  );
  const [isBatchInstallOpen, setIsBatchInstallOpen] = useState(false);

  const lastLoadedAvailableQueryRef = useRef<string | null>(null);
  const notifiedFailedDownloadsRef = useRef<Set<string>>(new Set());
  const notifiedDependencyFailuresRef = useRef<Set<string>>(new Set());

  const [pluginClusterStatus, setPluginClusterStatus] = useState<
    Map<string, Map<number, InstalledPlugin>>
  >(new Map());
  const [clusters, setClusters] = useState<ClusterInfo[]>([]);

  const preferredClusterVersion = useMemo(() => {
    const preferredId = resolvePreferredClusterId(preferenceClusters);
    if (preferredId == null) {
      return '';
    }
    const cluster = preferenceClusters.find((item) => item.id === preferredId);
    return String(cluster?.version || '').trim();
  }, [preferenceClusters]);

  const resolvedDefaultVersion =
    preferredClusterVersion || defaultPackageVersion || '';

  const versionOptions = useMemo(
    () =>
      resolveSelectableSeatunnelVersions(packages, [
        selectedVersion,
        preferredClusterVersion,
      ]),
    [packages, selectedVersion, preferredClusterVersion],
  );

  const buildAvailableQueryKey = useCallback(
    (version: string) => `${version || 'default'}`,
    [],
  );

  const filteredAvailablePlugins = useMemo(() => {
    let filtered = plugins;

    if (filterCategory !== 'all') {
      filtered = filtered.filter(
        (plugin) =>
          matchesConnectorProcessingMode(
            plugin.name,
            filterCategory,
            plugin.category,
          ),
      );
    }

    if (searchKeyword) {
      const keyword = searchKeyword.toLowerCase();
      filtered = filtered.filter(
        (plugin) =>
          plugin.name.toLowerCase().includes(keyword) ||
          plugin.display_name.toLowerCase().includes(keyword) ||
          plugin.description.toLowerCase().includes(keyword),
      );
    }

    return filtered;
  }, [filterCategory, plugins, searchKeyword]);

  const downloadProgressMap = useMemo(() => {
    const map = new Map<string, number>();
    for (const d of activeDownloads) {
      if (d.progress !== undefined && d.progress !== null) {
        map.set(pluginDownloadKey(d.plugin_name, d.version), d.progress);
      }
    }
    return map;
  }, [activeDownloads]);

  const loadPlugins = useCallback(
    async (options?: {force?: boolean}) => {
      const requestVersion =
        selectedVersion || resolvedDefaultVersion || '';
      if (!requestVersion) {
        setLoading(false);
        return;
      }
      const queryKey = buildAvailableQueryKey(requestVersion);

      if (!options?.force && lastLoadedAvailableQueryRef.current === queryKey) {
        return;
      }

      setLoading(true);
      setError(null);

      try {
        const result: AvailablePluginsResponse =
          await PluginService.listAvailablePlugins(
            requestVersion,
            selectedMirror,
          );

        setPlugins(result.plugins || []);
        setTotal(result.total || (result.plugins || []).length);
        setCatalogRefreshedAt(result.catalog_refreshed_at || '');
        setPluginsDir(result.plugins_dir || '');
        setCatalogSource(result.source || null);
        lastLoadedAvailableQueryRef.current = buildAvailableQueryKey(
          result.version || requestVersion,
        );

        if (
          shouldShowSeedCatalogNotice(result.source) &&
          (result.total || 0) > 0
        ) {
          toast.warning(t('plugin.catalogFromSeedTitle'), {
            id: `plugin-catalog-seed-${requestVersion}-${selectedMirror}`,
            description: t('plugin.catalogFromSeedDesc'),
            duration: 8000,
          });
        } else if (
          result.source === 'remote' &&
          !result.cache_hit &&
          (result.total || 0) > 0
        ) {
          toast.info(t('plugin.loadedFromMaven'), {
            description: t('plugin.loadedFromMavenDesc'),
          });
        }
      } catch (err) {
        const errorMsg =
          err instanceof Error ? err.message : t('plugin.loadError');
        setError(errorMsg);
        toast.error(errorMsg);
        setPlugins([]);
        setTotal(0);
        setCatalogSource(null);
        lastLoadedAvailableQueryRef.current = null;
      } finally {
        setLoading(false);
      }
    },
    [
      buildAvailableQueryKey,
      resolvedDefaultVersion,
      selectedMirror,
      selectedVersion,
      t,
    ],
  );

  const mergeDownloadingPlugins = useCallback(
    (
      prev: Set<string>,
      downloadsResult: PluginDownloadProgress[] | null | undefined,
      downloadedKeys: Set<string>,
    ) => {
      const downloading = new Set(
        downloadsResult
          ?.filter((d) => d.status === 'downloading')
          .map((d) => pluginDownloadKey(d.plugin_name, d.version)) || [],
      );
      const next = new Set<string>();
      for (const key of downloading) {
        if (!downloadedKeys.has(key)) {
          next.add(key);
        }
      }
      for (const key of prev) {
        if (downloadedKeys.has(key)) {
          continue;
        }
        const listed = (downloadsResult || []).find(
          (d) => pluginDownloadKey(d.plugin_name, d.version) === key,
        );
        if (listed) {
          if (listed.status === 'downloading') {
            next.add(key);
          }
          continue;
        }
        if (!notifiedFailedDownloadsRef.current.has(key)) {
          next.add(key);
        }
      }
      if (next.size === prev.size && [...next].every((key) => prev.has(key))) {
        return prev;
      }
      return next;
    },
    [],
  );

  const notifyDependencyFailures = useCallback(
    (items: LocalPlugin[]) => {
      for (const item of items) {
        const failures = item.dependency_failures || [];
        if (failures.length === 0) {
          continue;
        }
        const fingerprint = `${item.name}:${item.version}:${failures
          .map((failure) => `${failure.artifact_id}:${failure.version}`)
          .sort()
          .join('|')}`;
        if (notifiedDependencyFailuresRef.current.has(fingerprint)) {
          continue;
        }
        notifiedDependencyFailuresRef.current.add(fingerprint);
        const artifacts = failures
          .map((failure) => failure.artifact_id)
          .slice(0, 3)
          .join(', ');
        toast.warning(
          t('plugin.dependencyDownloadPartialFailed', {
            name: item.name,
            version: item.version,
            count: failures.length,
          }),
          {
            description: t('plugin.dependencyDownloadPartialFailedDesc', {
              artifacts,
            }),
            duration: 10000,
          },
        );
      }
    },
    [t],
  );

  const pollActiveDownloads = useCallback(async () => {
    try {
      const [localResult, downloadsResult] = await Promise.all([
        PluginService.listLocalPlugins(),
        PluginService.listActiveDownloads(),
      ]);

      const downloadedKeys = new Set(
        (localResult || []).map((item) =>
          pluginDownloadKey(item.name, item.version),
        ),
      );
      setDownloadedPlugins((prev) => {
        if (
          prev.size === downloadedKeys.size &&
          [...downloadedKeys].every((key) => prev.has(key))
        ) {
          return prev;
        }
        return downloadedKeys;
      });
      notifyDependencyFailures(localResult || []);
      setLocalPlugins((prev) => {
        const next = localResult || [];
        if (
          prev.length === next.length &&
          prev.every(
            (item, index) =>
              item.name === next[index]?.name &&
              item.version === next[index]?.version &&
              item.size === next[index]?.size,
          )
        ) {
          return prev;
        }
        return next;
      });
      setActiveDownloads((prev) => {
        const next = downloadsResult || [];
        if (
          prev.length === next.length &&
          prev.every(
            (item, index) =>
              item.plugin_name === next[index]?.plugin_name &&
              item.version === next[index]?.version &&
              item.status === next[index]?.status &&
              item.progress === next[index]?.progress &&
              item.error === next[index]?.error &&
              item.message === next[index]?.message,
          )
        ) {
          return prev;
        }
        return next;
      });

      for (const item of downloadsResult || []) {
        if (item.status !== 'failed') {
          continue;
        }
        const failKey = pluginDownloadKey(item.plugin_name, item.version);
        if (notifiedFailedDownloadsRef.current.has(failKey)) {
          continue;
        }
        notifiedFailedDownloadsRef.current.add(failKey);
        toast.error(
          t('plugin.downloadFailedNamed', {
            name: item.plugin_name,
            version: item.version,
          }),
          {
            description:
              item.error || item.message || t('plugin.downloadFailedHint'),
            duration: 10000,
          },
        );
      }

      setDownloadingPlugins((prev) =>
        mergeDownloadingPlugins(prev, downloadsResult, downloadedKeys),
      );
    } catch (err) {
      console.error('Failed to poll active downloads:', err);
    }
  }, [mergeDownloadingPlugins, notifyDependencyFailures, t]);

  const loadLocalPlugins = useCallback(async () => {
    setLocalPluginsLoading(true);
    try {
      const [localResult, downloadsResult, clustersResult] = await Promise.all([
        PluginService.listLocalPlugins(),
        PluginService.listActiveDownloads(),
        ClusterService.getClusters({current: 1, size: 100}),
      ]);

      setLocalPlugins(localResult || []);
      notifyDependencyFailures(localResult || []);
      setSelectedProfileKeysByPlugin((prev) =>
        mergeArtifactProfilesIntoMemory(prev, localResult || []),
      );
      const downloadedKeys = new Set(
        (localResult || []).map((item) => pluginDownloadKey(item.name, item.version)),
      );
      setDownloadedPlugins(downloadedKeys);
      setActiveDownloads(downloadsResult || []);
      setPreferenceClusters(clustersResult?.clusters ?? []);
      setPreferenceClustersLoaded(true);

      const availableClusters = (clustersResult?.clusters || []).filter(
        (c: ClusterInfo) => c.status === 'running' || c.status === 'stopped',
      );
      setClusters(availableClusters);

      for (const item of downloadsResult || []) {
        if (item.status !== 'failed') {
          continue;
        }
        const failKey = pluginDownloadKey(item.plugin_name, item.version);
        if (notifiedFailedDownloadsRef.current.has(failKey)) {
          continue;
        }
        notifiedFailedDownloadsRef.current.add(failKey);
        toast.error(
          t('plugin.downloadFailedNamed', {
            name: item.plugin_name,
            version: item.version,
          }),
          {
            description:
              item.error || item.message || t('plugin.downloadFailedHint'),
            duration: 10000,
          },
        );
      }

      setDownloadingPlugins((prev) =>
        mergeDownloadingPlugins(prev, downloadsResult, downloadedKeys),
      );

      const statusMap = new Map<string, Map<number, InstalledPlugin>>();
      await Promise.all(
        availableClusters.map(async (cluster: ClusterInfo) => {
          try {
            const installedPlugins = await PluginService.listInstalledPlugins(
              cluster.id,
            );
            for (const plugin of installedPlugins) {
              const statusKey = pluginClusterInstallKey(
                plugin.plugin_name,
                plugin.version,
              );
              if (!statusMap.has(statusKey)) {
                statusMap.set(statusKey, new Map());
              }
              statusMap.get(statusKey)!.set(cluster.id, plugin);
            }
          } catch {
          }
        }),
      );
      setPluginClusterStatus(statusMap);
    } catch (err) {
      console.error('Failed to load local plugins:', err);
      setLocalPlugins([]);
    } finally {
      setLocalPluginsLoading(false);
    }
  }, [mergeDownloadingPlugins, notifyDependencyFailures, t]);

  const getSelectedProfileKeysForPlugin = useCallback(
    (pluginName: string) => selectedProfileKeysByPlugin[pluginName] || [],
    [selectedProfileKeysByPlugin],
  );

  const setSelectedProfileKeysForPlugin = useCallback(
    (pluginName: string, keys: string[]) => {
      setSelectedProfileKeysByPlugin((prev) => ({
        ...prev,
        [pluginName]: normalizeProfileKeys(keys),
      }));
    },
    [],
  );

  const requiresProfileSelection = useCallback(
    (plugin: Plugin) => pluginRequiresProfileSelection(plugin),
    [],
  );

  const applyDefaultBatchProfiles = useCallback(
    (requiredPlugins: Plugin[], officialDepsMap: Record<string, OfficialDependenciesResponse | null>) => {
      setSelectedProfileKeysByPlugin((prev) => {
        const next = {...prev};
        requiredPlugins.forEach((plugin) => {
          if ((next[plugin.name] || []).length > 0) {
            return;
          }
          const profiles = officialDepsMap[plugin.name]?.profiles || [];
          next[plugin.name] = normalizeProfileKeys(
            profiles.map((profile) => profile.profile_key),
          );
        });
        return next;
      });
    },
    [],
  );

  const openBatchProfileDialog = useCallback(
    async (requiredPlugins: Plugin[], purpose: 'all' | 'selected' = 'all') => {
      if (requiredPlugins.length === 0) {
        return false;
      }

      const uiPlugins =
        purpose === 'selected' ? [requiredPlugins[0]] : requiredPlugins;

      setBatchProfilePurpose(purpose);
      setBatchProfilePlugins(uiPlugins);
      setActiveBatchProfileTab(uiPlugins[0]?.name || '');
      setBatchProfileOfficialDeps({});
      setBatchProfileLoading(true);
      setIsBatchProfileDialogOpen(true);

      try {
        const version = selectedVersion || resolvedDefaultVersion || '';
        const entries = await Promise.all(
          uiPlugins.map(async (plugin) => {
            const data = await PluginService.getOfficialDependencies(
              plugin.name,
              version || plugin.version,
            );
            return [plugin.name, data] as const;
          }),
        );
        const nextMap = Object.fromEntries(entries);
        setBatchProfileOfficialDeps(nextMap);
        applyDefaultBatchProfiles(uiPlugins, nextMap);
        return true;
      } catch (err) {
        const errorMsg =
          err instanceof Error ? err.message : t('plugin.loadError');
        toast.error(errorMsg);
        setIsBatchProfileDialogOpen(false);
        setPendingSelectedDownloads(null);
        return false;
      } finally {
        setBatchProfileLoading(false);
      }
    },
    [
      applyDefaultBatchProfiles,
      resolvedDefaultVersion,
      selectedVersion,
      t,
    ],
  );

  const executeDownloadAllPlugins = useCallback(
    async (selectedProfiles?: Record<string, string[]>) => {
      try {
        setIsDownloadingAll(true);
        if (shouldShowSeedCatalogNotice(catalogSource)) {
          toast.warning(t('plugin.downloadOnSeedWarning'), {
            description: t('plugin.downloadOnSeedWarningDesc'),
            duration: 6000,
          });
        }
        toast.info(t('plugin.downloadAllStarted', {count: total}));

        const result = await PluginService.downloadAllPlugins(
          selectedVersion,
          selectedMirror,
          selectedProfiles,
        );

        if ((result.failed || 0) > 0) {
          toast.error(
            t('plugin.downloadAllPartialFailed', {
              failed: result.failed,
              downloaded: result.downloaded,
              total: result.total,
            }),
            {duration: 10000},
          );
        } else {
          toast.success(
            t('plugin.downloadAllSuccess', {
              total: result.total,
              downloaded: result.downloaded,
              skipped: result.skipped,
            }),
          );
        }
        void loadLocalPlugins();
      } catch (err) {
        const errorMsg =
          err instanceof Error ? err.message : t('plugin.downloadAllFailed');
        toast.error(errorMsg);
      } finally {
        setIsDownloadingAll(false);
      }
    },
    [
      catalogSource,
      loadLocalPlugins,
      selectedMirror,
      selectedVersion,
      t,
      total,
    ],
  );

  const runBatchDownloadAvailable = useCallback(
    async (
      toProcess: Plugin[],
      profileOverride?: Record<string, string[]>,
    ) => {
      if (toProcess.length === 0) {
        toast.info(t('marketplaceUi.batchAllSkipped'));
        return;
      }
      const failed: string[] = [];
      const succeeded: string[] = [];
      await runWithConcurrency(toProcess, async (plugin) => {
        const pluginVersion = selectedVersion || plugin.version;
        const key = pluginDownloadKey(plugin.name, pluginVersion);
        const profileKeys =
          profileOverride?.[plugin.name] ??
          getSelectedProfileKeysForPlugin(plugin.name);
        try {
          setDownloadingPlugins((prev) => new Set(prev).add(key));
          await PluginService.downloadPlugin(
            plugin.name,
            pluginVersion,
            selectedMirror,
            profileKeys,
          );
          succeeded.push(`${plugin.name}:${plugin.version}`);
        } catch {
          setDownloadingPlugins((prev) => {
            const next = new Set(prev);
            next.delete(key);
            return next;
          });
          failed.push(`${plugin.name}:${plugin.version}`);
        }
      });
      setSelectedAvailablePlugins((prev) => {
        const next = new Set(prev);
        for (const id of succeeded) {
          next.delete(id);
        }
        return next;
      });
      setBatchFailedIds(new Set(failed));
      setBatchFailedKind(failed.length > 0 ? 'download-available' : null);
      if (failed.length === 0) {
        toast.success(
          t('marketplaceUi.batchSummary', {
            success: succeeded.length,
            failed: 0,
          }),
        );
      } else {
        toast.error(
          t('marketplaceUi.batchSummary', {
            success: succeeded.length,
            failed: failed.length,
          }),
        );
        setSelectedAvailablePlugins(new Set(failed));
      }
      void loadLocalPlugins();
    },
    [
      getSelectedProfileKeysForPlugin,
      loadLocalPlugins,
      selectedMirror,
      selectedVersion,
      t,
    ],
  );

  const handleConfirmBatchProfileDownload = useCallback(async () => {
    if (batchProfilePurpose === 'selected' && pendingSelectedDownloads) {
      const sourceName = batchProfilePlugins[0]?.name;
      const sharedKeys = normalizeProfileKeys(
        sourceName ? selectedProfileKeysByPlugin[sourceName] : [],
      );
      const profileOverride: Record<string, string[]> = {};
      for (const plugin of pendingSelectedDownloads) {
        if (requiresProfileSelection(plugin)) {
          profileOverride[plugin.name] = sharedKeys;
          setSelectedProfileKeysForPlugin(plugin.name, sharedKeys);
        }
      }
      const pending = pendingSelectedDownloads;
      setPendingSelectedDownloads(null);
      setIsBatchProfileDialogOpen(false);
      await runBatchDownloadAvailable(pending, profileOverride);
      return;
    }

    const selectedProfiles = batchProfilePlugins.reduce<Record<string, string[]>>(
      (acc, plugin) => {
        const keys = normalizeProfileKeys(selectedProfileKeysByPlugin[plugin.name]);
        if (keys.length > 0) {
          acc[plugin.name] = keys;
        }
        return acc;
      },
      {},
    );
    setIsBatchProfileDialogOpen(false);
    await executeDownloadAllPlugins(selectedProfiles);
  }, [
    batchProfilePlugins,
    batchProfilePurpose,
    executeDownloadAllPlugins,
    pendingSelectedDownloads,
    requiresProfileSelection,
    runBatchDownloadAvailable,
    selectedProfileKeysByPlugin,
    setSelectedProfileKeysForPlugin,
  ]);

  const batchProfileDialogIncomplete = useMemo(
    () =>
      batchProfilePlugins.some(
        (plugin) => normalizeProfileKeys(selectedProfileKeysByPlugin[plugin.name]).length === 0,
      ),
    [batchProfilePlugins, selectedProfileKeysByPlugin],
  );

  const openInstallDialog = useCallback(
    (
      plugin: Plugin,
      version: string,
      selectedProfileKeys: string[],
      dependencies: PluginDependency[],
      attachedConnectors: string[],
    ) => {
      installDialogMutatedRef.current = false;
      setInstallContext({
        plugin,
        version,
        selectedProfileKeys: normalizeProfileKeys(selectedProfileKeys),
        dependencies,
        attachedConnectors,
      });
      setIsInstallOpen(true);
    },
    [],
  );

  const handleInstallDownloadComplete = useCallback(() => {
    installDialogMutatedRef.current = true;
    void loadLocalPlugins();
  }, [loadLocalPlugins]);

  const handleInstallSessionMutated = useCallback(() => {
    installDialogMutatedRef.current = true;
  }, []);

  useEffect(() => {
    void ClusterService.getClusters({current: 1, size: 100})
      .then((result) => {
        setPreferenceClusters(result?.clusters ?? []);
      })
      .catch(() => {
        setPreferenceClusters([]);
      })
      .finally(() => {
        setPreferenceClustersLoaded(true);
      });
  }, []);

  useEffect(() => {
    if (userOverrideVersionRef.current) {
      return;
    }
    if (!preferenceClustersLoaded) {
      return;
    }
    if (!preferredClusterVersion && packagesLoading) {
      return;
    }
    if (!resolvedDefaultVersion) {
      return;
    }
    if (selectedVersion !== resolvedDefaultVersion) {
      setSelectedVersion(resolvedDefaultVersion);
    }
  }, [
    packagesLoading,
    preferenceClustersLoaded,
    preferredClusterVersion,
    resolvedDefaultVersion,
    selectedVersion,
  ]);

  useEffect(() => {
    if (activeTab !== 'available') {
      return;
    }
    if (!preferenceClustersLoaded) {
      return;
    }
    if (!preferredClusterVersion && packagesLoading) {
      return;
    }
    if (!selectedVersion && !resolvedDefaultVersion) {
      setLoading(false);
      return;
    }
    void loadPlugins();
  }, [
    activeTab,
    loadPlugins,
    packagesLoading,
    preferenceClustersLoaded,
    preferredClusterVersion,
    resolvedDefaultVersion,
    selectedVersion,
  ]);

  useEffect(() => {
    if (!selectedVersion) {
      return;
    }
    void loadLocalPlugins();
  }, [selectedVersion, loadLocalPlugins]);

  useEffect(() => {
    if (activeTab === 'local') {
      loadLocalPlugins();
    }
  }, [activeTab, loadLocalPlugins]);

  useEffect(() => {
    const hasDownloading =
      activeDownloads.some((d) => d.status === 'downloading') ||
      downloadingPlugins.size > 0;
    if (!hasDownloading) {
      return;
    }

    const interval = setInterval(() => {
      void pollActiveDownloads();
    }, 2000);

    return () => clearInterval(interval);
  }, [activeDownloads, downloadingPlugins, pollActiveDownloads]);

  const handleSearch = () => {
    if (activeTab === 'local') {
      setLocalPluginsPage(1);
    }
  };

  const handleRefresh = () => {
    if (activeTab === 'local') {
      loadLocalPlugins();
    } else {
      const requestVersion = selectedVersion || resolvedDefaultVersion || '';
      if (!requestVersion) {
        return;
      }
      setRefreshingConnectors(true);
      setError(null);
      void PluginService.refreshAvailablePlugins(
        requestVersion,
        selectedMirror,
      )
        .then((result) => {
          setPlugins(result.plugins || []);
          setTotal(result.total || (result.plugins || []).length);
          setCatalogRefreshedAt(result.catalog_refreshed_at || '');
          setCatalogSource(result.source || null);
          lastLoadedAvailableQueryRef.current = buildAvailableQueryKey(
            result.version || requestVersion,
          );
          if (shouldShowSeedCatalogNotice(result.source)) {
            toast.warning(t('plugin.catalogFromSeedTitle'), {
              id: `plugin-catalog-seed-${requestVersion}-${selectedMirror}`,
              description: t('plugin.catalogFromSeedDesc'),
              duration: 8000,
            });
          } else {
            toast.success(t('plugin.refreshConnectorsSuccess'));
          }
        })
        .catch((err) => {
          const errorMsg =
            err instanceof Error ? err.message : t('plugin.refreshConnectorsFailed');
          setError(errorMsg);
          toast.error(errorMsg);
        })
        .finally(() => {
          setRefreshingConnectors(false);
        });
    }
  };

  const getInstalledClustersForLocalPlugin = useCallback(
    (plugin: LocalPlugin) => {
      const clusterStatusMap = pluginClusterStatus.get(
        pluginClusterInstallKey(plugin.name, plugin.version),
      );

      if (!clusterStatusMap) {
        return [];
      }

      return clusters.filter((cluster) => clusterStatusMap.has(cluster.id));
    },
    [clusters, pluginClusterStatus],
  );

  const deleteDialogInstalledClusters = useMemo(
    () =>
      pluginToDelete ? getInstalledClustersForLocalPlugin(pluginToDelete) : [],
    [getInstalledClustersForLocalPlugin, pluginToDelete],
  );

  const openDeleteLocalPluginDialog = useCallback((plugin: LocalPlugin) => {
    setPluginToDelete(plugin);
    setDeleteUninstallClusterIds(new Set());
    setDeleteDialogOpen(true);
  }, []);

  const handleDeleteDialogOpenChange = useCallback(
    (open: boolean) => {
      if (isDeletingLocalPlugin && !open) {
        return;
      }
      setDeleteDialogOpen(open);
      if (!open) {
        setPluginToDelete(null);
        setDeleteUninstallClusterIds(new Set());
      }
    },
    [isDeletingLocalPlugin],
  );

  const handleToggleDeleteUninstallCluster = useCallback(
    (clusterId: number, checked: boolean) => {
      setDeleteUninstallClusterIds((prev) => {
        const next = new Set(prev);
        if (checked) {
          next.add(clusterId);
        } else {
          next.delete(clusterId);
        }
        return next;
      });
    },
    [],
  );

  const handleToggleAllDeleteUninstallClusters = useCallback(
    (checked: boolean) => {
      if (!checked) {
        setDeleteUninstallClusterIds(new Set());
        return;
      }

      setDeleteUninstallClusterIds(
        new Set(deleteDialogInstalledClusters.map((cluster) => cluster.id)),
      );
    },
    [deleteDialogInstalledClusters],
  );

  const handleDeleteLocalPlugin = async () => {
    if (!pluginToDelete) {
      return;
    }

    setIsDeletingLocalPlugin(true);
    try {
      const selectedClusterIds = Array.from(deleteUninstallClusterIds);
      if (selectedClusterIds.length > 0) {
        await Promise.all(
          selectedClusterIds.map((clusterId) =>
            PluginService.uninstallPlugin(clusterId, pluginToDelete.name),
          ),
        );
      }

      await PluginService.deleteLocalPlugin(
        pluginToDelete.name,
        pluginToDelete.version,
      );
      toast.success(
        selectedClusterIds.length > 0
          ? t('plugin.deleteWithUninstallSuccess', {
              count: selectedClusterIds.length,
            })
          : t('plugin.deleteSuccess'),
      );
      await loadLocalPlugins();
      setDownloadedPlugins((prev) => {
        const next = new Set(prev);
        next.delete(pluginDownloadKey(pluginToDelete.name, pluginToDelete.version));
        return next;
      });
      setDeleteDialogOpen(false);
      setPluginToDelete(null);
      setDeleteUninstallClusterIds(new Set());
    } catch (err) {
      const errorMsg =
        err instanceof Error ? err.message : t('plugin.deleteFailed');
      toast.error(errorMsg);
    } finally {
      setIsDeletingLocalPlugin(false);
    }
  };

  const formatFileSize = (bytes: number): string => {
    if (bytes === 0) {
      return '0 B';
    }
    const k = 1024;
    const sizes = ['B', 'KB', 'MB', 'GB'];
    const i = Math.floor(Math.log(bytes) / Math.log(k));
    return parseFloat((bytes / Math.pow(k, i)).toFixed(2)) + ' ' + sizes[i];
  };

  const getFilteredLocalPlugins = useCallback(() => {
    return localPlugins.filter((plugin) => {
      if (searchKeyword) {
        const keyword = searchKeyword.toLowerCase();
        if (!plugin.name.toLowerCase().includes(keyword)) {
          return false;
        }
      }
      if (
        filterCategory !== 'all' &&
        !matchesConnectorProcessingMode(
          plugin.name,
          filterCategory,
          plugin.category,
        )
      ) {
        return false;
      }
      if (selectedVersion && plugin.version !== selectedVersion) {
        return false;
      }
      return true;
    });
  }, [localPlugins, searchKeyword, filterCategory, selectedVersion]);

  const getPaginatedLocalPlugins = useCallback(() => {
    const filtered = getFilteredLocalPlugins();
    const startIndex = (localPluginsPage - 1) * localPluginsPageSize;
    const endIndex = startIndex + localPluginsPageSize;
    return filtered.slice(startIndex, endIndex);
  }, [getFilteredLocalPlugins, localPluginsPage, localPluginsPageSize]);

  const getLocalPluginsTotalPages = useCallback(() => {
    const filtered = getFilteredLocalPlugins();
    return Math.ceil(filtered.length / localPluginsPageSize);
  }, [getFilteredLocalPlugins, localPluginsPageSize]);

  useEffect(() => {
    setLocalPluginsPage(1);
  }, [searchKeyword, filterCategory, selectedVersion]);

  const handleSelectAllLocalPlugins = (checked: boolean) => {
    if (checked) {
      const filteredPlugins = getFilteredLocalPlugins();
      const allKeys = new Set(
        filteredPlugins.map((p) => `${p.name}:${p.version}`),
      );
      setSelectedLocalPlugins(allKeys);
    } else {
      setSelectedLocalPlugins(new Set());
    }
  };

  const availableSelection: MarketplaceSelectionState = useMemo(
    () => ({
      selectedIds: selectedAvailablePlugins,
      onToggle: (id, selected) => {
        setSelectedAvailablePlugins((prev) => {
          const next = new Set(prev);
          if (selected) {
            next.add(id);
          } else {
            next.delete(id);
          }
          return next;
        });
      },
      onToggleAll: (selected) => {
        const pageIds = filteredAvailablePlugins.map(
          (p) => `${p.name}:${p.version}`,
        );
        setSelectedAvailablePlugins((prev) => {
          if (!selected) {
            const next = new Set(prev);
            for (const id of pageIds) {
              next.delete(id);
            }
            return next;
          }
          const next = new Set(prev);
          for (const id of pageIds) {
            next.add(id);
          }
          return next;
        });
      },
      onClear: () => {
        setSelectedAvailablePlugins(new Set());
        setBatchFailedIds(new Set());
        setBatchFailedKind(null);
      },
      isItemSelectable: () => true,
    }),
    [filteredAvailablePlugins, selectedAvailablePlugins],
  );

  const localSelection: MarketplaceSelectionState = useMemo(
    () => ({
      selectedIds: selectedLocalPlugins,
      onToggle: (id, selected) => {
        setSelectedLocalPlugins((prev) => {
          const next = new Set(prev);
          if (selected) {
            next.add(id);
          } else {
            next.delete(id);
          }
          return next;
        });
      },
      onToggleAll: (selected) => {
        handleSelectAllLocalPlugins(selected);
      },
      onClear: () => {
        setSelectedLocalPlugins(new Set());
        setBatchFailedIds(new Set());
        setBatchFailedKind(null);
      },
      isItemSelectable: (item) => !item.id.startsWith('download-'),
    }),
    // eslint-disable-next-line react-hooks/exhaustive-deps -- select-all closes over latest filtered locals
    [selectedLocalPlugins],
  );

  const formatBatchNames = useCallback(
    (names: string[]) => {
      const head = names.slice(0, 5);
      const rest = names.length - head.length;
      return (
        <>
          {head.map((name) => (
            <div key={name} className='truncate'>
              {name}
            </div>
          ))}
          {rest > 0 ? (
            <div className='text-muted-foreground'>
              {t('marketplaceUi.batchAndMore', {count: rest})}
            </div>
          ) : null}
        </>
      );
    },
    [t],
  );

  const handleBatchDownloadAvailable = useCallback(
    async (idsOverride?: ReadonlySet<string>) => {
      const selectedIds = idsOverride ?? selectedAvailablePlugins;
      const selected = filteredAvailablePlugins.filter((p) =>
        selectedIds.has(`${p.name}:${p.version}`),
      );
      const toProcess = selected.filter((p) => {
        const key = `${p.name}:${p.version}`;
        return !downloadedPlugins.has(key) && !downloadingPlugins.has(key);
      });
      const skip = selected.length - toProcess.length;
      if (toProcess.length === 0) {
        toast.info(t('marketplaceUi.batchAllSkipped'));
        return;
      }
      if (skip > 0) {
        toast.info(
          t('marketplaceUi.batchSkipHint', {
            process: toProcess.length,
            skip,
          }),
        );
      }

      const needingProfile = toProcess.filter(requiresProfileSelection);
      if (needingProfile.length > 0) {
        setPendingSelectedDownloads(toProcess);
        const opened = await openBatchProfileDialog(needingProfile, 'selected');
        if (!opened) {
          setPendingSelectedDownloads(null);
        }
        return;
      }

      await runBatchDownloadAvailable(toProcess);
    },
    [
      downloadedPlugins,
      downloadingPlugins,
      filteredAvailablePlugins,
      openBatchProfileDialog,
      requiresProfileSelection,
      runBatchDownloadAvailable,
      selectedAvailablePlugins,
      t,
    ],
  );

  const handleRetryFailedAvailableDownloads = useCallback(async () => {
    if (batchFailedKind !== 'download-available' || batchFailedIds.size === 0) {
      return;
    }
    const failedIds = new Set(batchFailedIds);
    setSelectedAvailablePlugins(failedIds);
    await handleBatchDownloadAvailable(failedIds);
  }, [
    batchFailedIds,
    batchFailedKind,
    handleBatchDownloadAvailable,
  ]);

  const handleBatchInstallAvailable = useCallback(() => {
    const selected = filteredAvailablePlugins.filter((p) =>
      selectedAvailablePlugins.has(`${p.name}:${p.version}`),
    );
    const ready = selected.filter((p) =>
      downloadedPlugins.has(`${p.name}:${p.version}`),
    );
    if (ready.length === 0) {
      toast.info(t('marketplaceUi.batchAllSkipped'));
      return;
    }
    const keys = new Set(ready.map((p) => `${p.name}:${p.version}`));
    setSelectedLocalPlugins(keys);
    setIsBatchInstallOpen(true);
  }, [downloadedPlugins, filteredAvailablePlugins, selectedAvailablePlugins, t]);

  const handleBatchDeleteLocal = useCallback(async () => {
    if (!batchConfirm || batchConfirm.kind !== 'delete-local') {
      return;
    }
    const ids = batchConfirm.ids;
    const failed: string[] = [];
    const succeeded: string[] = [];
    await runWithConcurrency(ids, async (key) => {
      const [name, version] = key.split(':');
      try {
        await PluginService.deleteLocalPlugin(name, version);
        succeeded.push(key);
      } catch {
        failed.push(key);
      }
    });
    setBatchConfirm(null);
    setBatchFailedIds(new Set(failed));
    setBatchFailedKind(failed.length > 0 ? 'delete-local' : null);
    if (failed.length === 0) {
      setSelectedLocalPlugins(new Set());
      toast.success(
        t('marketplaceUi.batchSummary', {
          success: succeeded.length,
          failed: 0,
        }),
      );
    } else {
      setSelectedLocalPlugins(new Set(failed));
      toast.error(
        t('marketplaceUi.batchSummary', {
          success: succeeded.length,
          failed: failed.length,
        }),
      );
    }
    void loadLocalPlugins();
  }, [batchConfirm, loadLocalPlugins, t]);

  const handleBatchUninstallLocal = useCallback(async () => {
    if (!batchConfirm || batchConfirm.kind !== 'uninstall-local') {
      return;
    }
    const ids = batchConfirm.ids;
    const failed: string[] = [];
    const succeeded: string[] = [];
    await runWithConcurrency(ids, async (key) => {
      const clusterMap = pluginClusterStatus.get(key);
      if (!clusterMap || clusterMap.size === 0) {
        succeeded.push(key);
        return;
      }
      try {
        await Promise.all(
          Array.from(clusterMap.keys()).map((clusterId) =>
            PluginService.uninstallPlugin(clusterId, key.split(':')[0]),
          ),
        );
        succeeded.push(key);
      } catch {
        failed.push(key);
      }
    });
    setBatchConfirm(null);
    setBatchFailedIds(new Set(failed));
    setBatchFailedKind(failed.length > 0 ? 'uninstall-local' : null);
    if (failed.length === 0) {
      setSelectedLocalPlugins(new Set());
      toast.success(
        t('marketplaceUi.batchSummary', {
          success: succeeded.length,
          failed: 0,
        }),
      );
    } else {
      setSelectedLocalPlugins(new Set(failed));
      toast.error(
        t('marketplaceUi.batchSummary', {
          success: succeeded.length,
          failed: failed.length,
        }),
      );
    }
    void loadLocalPlugins();
  }, [batchConfirm, loadLocalPlugins, pluginClusterStatus, t]);

  const handleRetryFailedLocalBatch = useCallback(() => {
    if (
      (batchFailedKind !== 'delete-local' &&
        batchFailedKind !== 'uninstall-local') ||
      batchFailedIds.size === 0
    ) {
      return;
    }
    const ids = Array.from(batchFailedIds);
    const names = ids.map((id) => id.split(':')[0]);
    setSelectedLocalPlugins(new Set(ids));
    setBatchConfirm({
      kind: batchFailedKind,
      ids,
      names,
    });
  }, [batchFailedIds, batchFailedKind]);

  const getSelectedPluginsForBatchInstall = (): Plugin[] => {
    return localPlugins
      .filter((p) => selectedLocalPlugins.has(`${p.name}:${p.version}`))
      .map((p) => {
        const catalogPlugin = plugins.find((item) => item.name === p.name);
        return {
          name: p.name,
          display_name: p.name,
          category: p.category,
          version: p.version,
          description: '',
          group_id: 'org.apache.seatunnel',
          artifact_id: p.artifact_id || `connector-${p.name}`,
          dependencies: p.dependencies || [],
          requires_profile_selection:
            p.requires_profile_selection ??
            catalogPlugin?.requires_profile_selection,
        };
      });
  };

  const handleViewDetail = useCallback((plugin: Plugin) => {
    setSelectedPlugin(plugin);
    setIsDetailOpen(true);
  }, []);

  const handleClearFilters = () => {
    setSearchKeyword('');
    setFilterCategory('all');
  };

  const handleInstallPlugin = (plugin: Plugin) => {
    const pluginVersion = selectedVersion || plugin.version;
    const localArtifact = localPlugins.find(
      (item) => item.name === plugin.name && item.version === pluginVersion,
    );
    const selectedProfileKeys = resolveInstallProfileKeys({
      artifactKeys: localArtifact?.selected_profile_keys,
      memoryKeys: getSelectedProfileKeysForPlugin(plugin.name),
    });
    if (requiresProfileSelection(plugin) && selectedProfileKeys.length === 0) {
      if (!localArtifact) {
        setSelectedPlugin(plugin);
        setIsDetailOpen(true);
        toast.info(t('plugin.selectScenarioFirst'));
        return;
      }
      toast.info(t('plugin.confirmProfilesBeforeInstall'));
    }

    const {attachedConnectors, dependencies} = splitAutomaticAttachments(
      localArtifact?.dependencies || plugin.dependencies || [],
    );
    openInstallDialog(
      plugin,
      pluginVersion,
      selectedProfileKeys,
      dependencies,
      localArtifact?.attached_connectors || attachedConnectors,
    );
  };

  const handleDownloadPlugin = async (plugin: Plugin, profileKeys?: string[]) => {
    const pluginVersion = selectedVersion || plugin.version;
    const downloadKey = pluginDownloadKey(plugin.name, pluginVersion);
    const selectedProfileKeys = normalizeProfileKeys(
      profileKeys ?? getSelectedProfileKeysForPlugin(plugin.name),
    );

    if (requiresProfileSelection(plugin) && selectedProfileKeys.length === 0) {
      setSelectedPlugin(plugin);
      setIsDetailOpen(true);
      toast.info(t('plugin.selectScenarioFirst'));
      return;
    }

    setSelectedProfileKeysForPlugin(plugin.name, selectedProfileKeys);

    if (shouldShowSeedCatalogNotice(catalogSource)) {
      toast.warning(t('plugin.downloadOnSeedWarning'), {
        description: t('plugin.downloadOnSeedWarningDesc'),
        duration: 6000,
      });
    }

    try {
      setDownloadingPlugins((prev) => new Set(prev).add(downloadKey));
      notifiedFailedDownloadsRef.current.delete(downloadKey);

      await PluginService.downloadPlugin(
        plugin.name,
        pluginVersion,
        selectedMirror,
        selectedProfileKeys,
      );

      toast.success(t('plugin.downloadStarted'));
      void loadLocalPlugins();
    } catch (err) {
      setDownloadingPlugins((prev) => {
        const next = new Set(prev);
        next.delete(downloadKey);
        return next;
      });

      const errorMsg =
        err instanceof Error ? err.message : t('plugin.downloadFailed');
      toast.error(errorMsg);
    }
  };

  const handleDownloadAllPlugins = async () => {
    const requiredPlugins = plugins.filter(requiresProfileSelection);
    if (requiredPlugins.length > 0) {
      await openBatchProfileDialog(requiredPlugins, 'all');
      return;
    }
    await executeDownloadAllPlugins();
  };

  const failedDownloadMap = useMemo(() => {
    const map = new Map<string, string>();
    for (const item of activeDownloads) {
      if (item.status !== 'failed') {
        continue;
      }
      map.set(
        pluginDownloadKey(item.plugin_name, item.version),
        resolvePluginDownloadFailureMessage(
          item.error,
          item.message,
          t('plugin.downloadFailedHint'),
        ),
      );
    }
    return map;
  }, [activeDownloads, t]);

  const installedClusterCountMap = useMemo(() => {
    const map = new Map<string, number>();
    for (const [key, clusterMap] of pluginClusterStatus.entries()) {
      map.set(key, clusterMap.size);
    }
    return map;
  }, [pluginClusterStatus]);

  const formatCatalogRefreshedAt = useCallback((value: string) => {
    if (!value) {
      return '-';
    }
    const date = new Date(value);
    if (Number.isNaN(date.getTime())) {
      return value;
    }
    return formatDateTimeTz(date);
  }, []);

  const statItems: StatPillItem[] = useMemo(() => {
    const downloadingCount = activeDownloads.filter(
      (d) => d.status === 'downloading',
    ).length;
    const localCount = getFilteredLocalPlugins().length;
    const localCountDisplay =
      downloadingCount > 0 ? `${localCount}+${downloadingCount}` : localCount;

    return [
      {
        key: 'available',
        label: t('plugin.available'),
        count: total,
        icon: <Package className='h-3.5 w-3.5' />,
        variant: 'default',
        dataTestId: 'plugin-tab-available',
      },
      {
        key: 'local',
        label: t('plugin.localPlugins'),
        count: localCountDisplay,
        icon: <HardDrive className='h-3.5 w-3.5' />,
        variant: downloadingCount > 0 ? 'info' : 'default',
        pulse: downloadingCount > 0,
        dataTestId: 'plugin-tab-local',
      },
      {
        key: 'custom',
        label: t('plugin.custom'),
        icon: <Upload className='h-3.5 w-3.5' />,
        variant: 'default',
        dataTestId: 'plugin-tab-custom',
      },
    ];
  }, [activeDownloads, getFilteredLocalPlugins, t, total]);

  const localCatalogItems: MarketplaceCatalogItem[] = useMemo(() => {
    const downloadRows: MarketplaceCatalogItem[] = activeDownloads
      .filter((d) => d.status === 'downloading' || d.status === 'failed')
      .map((download) => {
        const id = `download-${download.plugin_name}-${download.version}-${download.status}`;
        const failed = download.status === 'failed';
        return {
          id,
          title: download.plugin_name,
          subtitle: `v${download.version}`,
          icon: (
            <span
              className={`inline-flex size-9 items-center justify-center rounded-full ${
                failed
                  ? 'bg-destructive/10 text-destructive'
                  : 'bg-primary/15 text-primary'
              }`}
            >
              {failed ? (
                <TriangleAlert className='size-4' />
              ) : (
                <RefreshCw className='size-4 animate-spin motion-reduce:animate-none' />
              )}
            </span>
          ),
          badges: [
            {
              label: failed
                ? t('marketplaceUi.statusFailed')
                : t('marketplaceUi.statusDownloading'),
              highlight: failed,
            },
          ],
          status: {
            label: failed
              ? t('marketplaceUi.statusFailed')
              : t('marketplaceUi.statusDownloading'),
            tone: failed ? 'error' : 'info',
          },
          fields: [
            {
              label: t('marketplaceUi.fieldVersion'),
              value: `v${download.version}`,
            },
            ...(failed
              ? [
                  {
                    label: t('marketplaceUi.statusFailed'),
                    value:
                      download.error ||
                      download.message ||
                      t('plugin.downloadFailedHint'),
                  },
                ]
              : []),
          ],
          progress: failed
            ? null
            : {
                label: t('marketplaceUi.progressDownload'),
                value: download.progress || 0,
                display: `${download.progress || 0}%`,
              },
        };
      });

    const pluginRows: MarketplaceCatalogItem[] = getPaginatedLocalPlugins().map(
      (plugin) => {
        const key = `${plugin.name}:${plugin.version}`;
        const installedClusters = getInstalledClustersForLocalPlugin(plugin);
        const semanticIcon = getConnectorSemanticIcon(
          plugin.name,
          plugin.category,
        );
        const IconComponent = semanticIcon.icon;
        const catalogPlugin = plugins.find((item) => item.name === plugin.name);
        const pluginForDetail: Plugin = {
          name: plugin.name,
          display_name: plugin.name,
          category: plugin.category,
          version: plugin.version,
          description: '',
          group_id: 'org.apache.seatunnel',
          artifact_id: plugin.artifact_id || `connector-${plugin.name}`,
          dependencies: plugin.dependencies || [],
          requires_profile_selection:
            plugin.requires_profile_selection ??
            catalogPlugin?.requires_profile_selection,
        };
        return {
          id: key,
          title: plugin.name,
          subtitle: `v${plugin.version}`,
          onOpen: () => handleViewDetail(pluginForDetail),
          testIds: {
            row: `plugin-local-row-${plugin.name}-${plugin.version}`,
            card: `plugin-local-row-${plugin.name}-${plugin.version}`,
            open: `plugin-local-open-${plugin.name}-${plugin.version}`,
          },
          icon: (
            <span
              className={`inline-flex size-9 items-center justify-center rounded-full ${semanticIcon.bgColor} ${semanticIcon.textColor}`}
            >
              <IconComponent className='size-4' />
            </span>
          ),
          badges: [
            {
              label:
                plugin.category === 'connector'
                  ? t('plugin.category.connector')
                  : plugin.category,
            },
            ...(installedClusters.length > 0
              ? [
                  {
                    label: `${t('plugin.installed')} · ${installedClusters.length}`,
                    highlight: true,
                  },
                ]
              : []),
          ],
          status: {
            label:
              installedClusters.length > 0
                ? t('plugin.installed')
                : t('plugin.notInstalled'),
            tone: installedClusters.length > 0 ? 'ok' : 'muted',
          },
          aside:
            installedClusters.length > 0 ? (
              <InstalledClusterStack
                clusters={installedClusters.map((cluster) => ({
                  id: cluster.id,
                  name: cluster.name,
                }))}
              />
            ) : undefined,
          fields: [
            {
              label: t('marketplaceUi.fieldSize'),
              value: formatFileSize(plugin.size),
            },
            {
              label: t('marketplaceUi.fieldClusters'),
              value:
                installedClusters.length > 0
                  ? String(installedClusters.length)
                  : t('plugin.notInstalled'),
            },
            ...((plugin.selected_profile_keys || []).length > 0
              ? [
                  {
                    label: t('plugin.selectedProfiles'),
                    value: (plugin.selected_profile_keys || []).join(', '),
                  },
                ]
              : []),
          ],
          meta: formatFileSize(plugin.size),
          primaryActions: (
            <Button
              type='button'
              size='sm'
              className='h-8 rounded-md text-xs'
              onClick={(e) => {
                e.stopPropagation();
                openInstallDialog(
                  pluginForDetail,
                  plugin.version,
                  normalizeProfileKeys(plugin.selected_profile_keys),
                  plugin.dependencies || [],
                  plugin.attached_connectors || [],
                );
              }}
            >
              <Server className='mr-1.5 size-3.5' />
              {t('plugin.managePlugin')}
            </Button>
          ),
          menuActions: (
            <DropdownMenuItem
              className='text-destructive'
              data-testid={`plugin-local-delete-${plugin.name}-${plugin.version}`}
              onClick={(e) => {
                e.stopPropagation();
                openDeleteLocalPluginDialog(plugin);
              }}
            >
              <Trash2 className='mr-2 size-4' />
              {t('common.delete')}
            </DropdownMenuItem>
          ),
        };
      },
    );

    return [...downloadRows, ...pluginRows];
  }, [
    activeDownloads,
    getInstalledClustersForLocalPlugin,
    getPaginatedLocalPlugins,
    handleViewDetail,
    openDeleteLocalPluginDialog,
    openInstallDialog,
    plugins,
    t,
  ]);

  return (
    <motion.div
      data-testid='plugin-marketplace-root'
      className='space-y-4'
      initial='hidden'
      animate='visible'
      variants={containerVariants}
    >
      <motion.div variants={itemVariants}>
        <WorkspaceHeader
          iconKey='plugins'
          title={t('plugin.marketplace')}
          subtitle={t('plugin.marketplaceDesc')}
          tabs={
            <ModuleNavTabs
              reorderGroupId='packages-plugins'
              items={[
                {
                  key: 'packages',
                  label: t('installer.packageManagement'),
                  href: '/packages',
                  iconKey: 'packages',
                },
                {
                  key: 'plugins',
                  label: t('dock.pluginMarketplace'),
                  href: '/plugins',
                  iconKey: 'plugins',
                },
              ]}
              activeKey='plugins'
            />
          }
          actions={
            <div className='flex items-center gap-2'>
              <Button
                variant='default'
                size='sm'
                onClick={handleDownloadAllPlugins}
                disabled={loading || refreshingConnectors || isDownloadingAll || total === 0}
              >
                <DownloadCloud
                  className={`h-4 w-4 mr-1.5 ${isDownloadingAll ? 'animate-pulse' : ''}`}
                />
                {isDownloadingAll
                  ? t('plugin.downloadingAll')
                  : t('plugin.downloadAll')}
              </Button>
              <Button
                variant='outline'
                size='sm'
                onClick={handleRefresh}
                disabled={loading || refreshingConnectors || localPluginsLoading}
              >
                <RefreshCw
                  className={`h-4 w-4 mr-1.5 ${(activeTab === 'available' ? refreshingConnectors : localPluginsLoading) ? 'animate-spin' : ''}`}
                />
                {activeTab === 'available'
                  ? t('plugin.refreshConnectors')
                  : t('common.refresh')}
              </Button>
            </div>
          }
        />
      </motion.div>

      {error && (
        <Card className='border-destructive bg-destructive/5'>
          <CardContent className='p-3 text-sm text-destructive'>
            {error}
          </CardContent>
        </Card>
      )}

      <Card className='gap-0 overflow-hidden rounded-xl border-border/60 py-0 shadow-xs'>
        <div className='flex flex-wrap items-center justify-between gap-2.5 border-b bg-muted/20 p-3 sm:p-3.5'>
          <StatPillsBar
            items={statItems}
            activeKey={activeTab}
            onChange={(key) =>
              setActiveTab(key as 'available' | 'local' | 'custom')
            }
          />

          <div className='relative flex flex-wrap items-center gap-2'>
            <AnimatePresence initial={false} mode='popLayout'>
              {activeTab === 'available' && catalogRefreshedAt ? (
                <motion.span
                  key='catalog-refreshed-at'
                  initial={{opacity: 0, x: reduceMotion ? 0 : 4}}
                  animate={{opacity: 1, x: 0}}
                  exit={{opacity: 0, x: reduceMotion ? 0 : 4}}
                  transition={{
                    duration: 0.12,
                    ease: [...motionTokens.ease.standard],
                  }}
                  className='hidden text-xs text-muted-foreground sm:inline-block'
                >
                  {t('plugin.catalogRefreshedAt')}:{' '}
                  {formatCatalogRefreshedAt(catalogRefreshedAt)}
                </motion.span>
              ) : null}
            </AnimatePresence>
          </div>
        </div>

        <div className='p-3 sm:p-3.5 border-b bg-muted/5 flex flex-wrap items-center gap-2.5'>
          <div className='flex-1 min-w-[180px] max-w-sm'>
            <Input
              data-testid='plugin-search-input'
              placeholder={t('plugin.searchPlaceholder')}
              value={searchKeyword}
              onChange={(e) => setSearchKeyword(e.target.value)}
              onKeyDown={(e) => e.key === 'Enter' && handleSearch()}
              className='h-8 text-xs'
            />
          </div>

          <Select
            value={selectedVersion}
            onValueChange={(value) => {
              userOverrideVersionRef.current = true;
              setSelectedVersion(value);
            }}
          >
            <SelectTrigger className='w-[130px] h-8 text-xs' data-testid='plugin-version-select'>
              <SelectValue placeholder={t('plugin.version')} />
            </SelectTrigger>
            <SelectContent>
              {versionOptions.map((version) => (
                <SelectItem key={version} value={version} className='text-xs'>
                  v{version}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>

          <Select value={filterCategory} onValueChange={setFilterCategory}>
            <SelectTrigger className='w-[140px] h-8 text-xs' data-testid='plugin-category-select'>
              <SelectValue placeholder={t('plugin.category.all')} />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value='all' className='text-xs'>
                {t('plugin.category.all')}
              </SelectItem>
              <SelectItem value='realtime' className='text-xs'>
                {t('plugin.category.realtime')}
              </SelectItem>
              <SelectItem value='offline' className='text-xs'>
                {t('plugin.category.offline')}
              </SelectItem>
            </SelectContent>
          </Select>

          {activeTab === 'available' && (
            <Select
              value={selectedMirror}
              onValueChange={(v) => setSelectedMirror(v as MirrorSource)}
            >
              <SelectTrigger className='w-[140px] h-8 text-xs' data-testid='plugin-mirror-select'>
                <SelectValue placeholder={t('plugin.mirror')} />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value='aliyun' className='text-xs'>
                  {t('installer.mirrors.aliyun')}
                </SelectItem>
                <SelectItem value='huaweicloud' className='text-xs'>
                  {t('installer.mirrors.huaweicloud')}
                </SelectItem>
                <SelectItem value='apache' className='text-xs'>
                  {t('installer.mirrors.apache')}
                </SelectItem>
              </SelectContent>
            </Select>
          )}

          <Button variant='outline' size='sm' className='h-8 text-xs' onClick={handleSearch}>
            <Search className='h-3.5 w-3.5 mr-1.5' />
            {t('common.search')}
          </Button>

          {(searchKeyword || filterCategory !== 'all') && (
            <Button variant='ghost' size='sm' className='h-8 text-xs' onClick={handleClearFilters}>
              {t('common.clearFilters')}
            </Button>
          )}

          <div className='relative ml-auto flex items-center gap-2.5'>
            <AnimatePresence initial={false} mode='popLayout'>
              {activeTab !== 'custom' ? (
                <motion.span
                  key='plugin-item-count'
                  initial={{opacity: 0, x: reduceMotion ? 0 : 4}}
                  animate={{opacity: 1, x: 0}}
                  exit={{opacity: 0, x: reduceMotion ? 0 : 4}}
                  transition={{
                    duration: 0.12,
                    ease: [...motionTokens.ease.standard],
                  }}
                  className='text-xs text-muted-foreground'
                >
                  {t('marketplaceUi.itemCount', {
                    count:
                      activeTab === 'available'
                        ? filteredAvailablePlugins.length
                        : getFilteredLocalPlugins().length,
                  })}
                </motion.span>
              ) : null}
            </AnimatePresence>
            <MarketplaceViewToggle
              viewMode={
                activeTab === 'local' ? localViewMode : availableViewMode
              }
              onViewModeChange={
                activeTab === 'local' ? setLocalViewMode : setAvailableViewMode
              }
            />
          </div>
        </div>

        <CardContent className='p-4'>
          <SegmentedPanelTransition
            activeKey={activeTab}
            order={PLUGIN_TAB_ORDER}
            panelClassName='space-y-4'
          >
            {activeTab === 'available' ? (
              <PluginGrid
                key='available'
                plugins={filteredAvailablePlugins}
                loading={loading}
                error={error}
                viewMode={availableViewMode}
                onViewDetail={handleViewDetail}
                showInstallButton={true}
                onInstall={handleInstallPlugin}
                onDownload={handleDownloadPlugin}
                downloadingPlugins={downloadingPlugins}
                downloadedPlugins={downloadedPlugins}
                downloadProgressMap={downloadProgressMap}
                failedDownloadMap={failedDownloadMap}
                installedClusterCountMap={installedClusterCountMap}
                selection={availableSelection}
                bulkHint={
                  batchFailedIds.size > 0
                    ? t('marketplaceUi.batchSummary', {
                        success: 0,
                        failed: batchFailedIds.size,
                      })
                    : undefined
                }
                bulkActions={
                  <>
                    <Button
                      type='button'
                      size='sm'
                      className='h-8 rounded-md text-xs'
                      data-testid='plugin-batch-download'
                      onClick={() => void handleBatchDownloadAvailable()}
                    >
                      <Download className='mr-1.5 size-3.5' />
                      {t('marketplaceUi.batchDownload')}
                    </Button>
                    <Button
                      type='button'
                      size='sm'
                      variant='outline'
                      className='h-8 rounded-md text-xs'
                      data-testid='plugin-batch-install'
                      onClick={handleBatchInstallAvailable}
                    >
                      <CheckSquare className='mr-1.5 size-3.5' />
                      {t('marketplaceUi.batchInstall')}
                    </Button>
                    {batchFailedIds.size > 0 &&
                    batchFailedKind === 'download-available' ? (
                      <Button
                        type='button'
                        size='sm'
                        variant='secondary'
                        className='h-8 rounded-md text-xs'
                        data-testid='plugin-batch-retry'
                        onClick={() => {
                          void handleRetryFailedAvailableDownloads();
                        }}
                      >
                        {t('marketplaceUi.batchRetryFailed')}
                      </Button>
                    ) : null}
                  </>
                }
              />
            ) : activeTab === 'local' ? (
              <>
                <OfflineManualGuide
                  serverPath={pluginsDir || undefined}
                  examples={[
                    '{plugins_dir}/{version}/connectors/{artifactId}-{version}.jar',
                    '{plugins_dir}/{version}/lib/',
                    '{plugins_dir}/{version}/plugins/{plugin-mapping}/',
                  ]}
                  cliCommand='stx package offline-bundle import --local <file_name> --confirm'
                />
                <MarketplaceMorphCatalog
                  key='local'
                  items={localCatalogItems}
                  viewMode={localViewMode}
                  loading={
                    localPluginsLoading &&
                    localPlugins.length === 0 &&
                    activeDownloads.length === 0
                  }
                  selection={localSelection}
                  bulkActions={
                    <>
                      <Button
                        type='button'
                        size='sm'
                        className='h-8 rounded-md text-xs'
                        data-testid='plugin-local-batch-install'
                        onClick={() => setIsBatchInstallOpen(true)}
                      >
                        <CheckSquare className='mr-1.5 size-3.5' />
                        {t('marketplaceUi.batchInstall')}
                      </Button>
                      <Button
                        type='button'
                        size='sm'
                        variant='outline'
                        className='h-8 rounded-md text-xs'
                        data-testid='plugin-local-batch-uninstall'
                        onClick={() => {
                          const ids = Array.from(selectedLocalPlugins);
                          const names = ids.map((id) => id.split(':')[0]);
                          setBatchConfirm({
                            kind: 'uninstall-local',
                            ids,
                            names,
                          });
                        }}
                      >
                        {t('marketplaceUi.batchUninstall')}
                      </Button>
                      <Button
                        type='button'
                        size='sm'
                        variant='destructive'
                        className='h-8 rounded-md text-xs'
                        data-testid='plugin-local-batch-delete'
                        onClick={() => {
                          const ids = Array.from(selectedLocalPlugins);
                          const names = ids.map((id) => id.split(':')[0]);
                          setBatchConfirm({
                            kind: 'delete-local',
                            ids,
                            names,
                          });
                        }}
                      >
                        <Trash2 className='mr-1.5 size-3.5' />
                        {t('marketplaceUi.batchDelete')}
                      </Button>
                      {batchFailedIds.size > 0 &&
                      (batchFailedKind === 'delete-local' ||
                        batchFailedKind === 'uninstall-local') ? (
                        <Button
                          type='button'
                          size='sm'
                          variant='secondary'
                          className='h-8 rounded-md text-xs'
                          data-testid='plugin-local-batch-retry'
                          onClick={handleRetryFailedLocalBatch}
                        >
                          {t('marketplaceUi.batchRetryFailed')}
                        </Button>
                      ) : null}
                    </>
                  }
                  empty={
                    <div className='space-y-1 text-center'>
                      <HardDrive className='mx-auto mb-2 size-10 opacity-50' />
                      <p>{t('plugin.noDownloadedPlugins')}</p>
                      <p className='text-xs'>{t('plugin.downloadFromAvailable')}</p>
                    </div>
                  }
                  data-testid='plugin-local-catalog'
                />
                {getFilteredLocalPlugins().length > 0 && (
                  <Pagination
                    currentPage={localPluginsPage}
                    totalPages={getLocalPluginsTotalPages()}
                    pageSize={localPluginsPageSize}
                    totalItems={getFilteredLocalPlugins().length}
                    onPageChange={setLocalPluginsPage}
                    onPageSizeChange={(size) => {
                      setLocalPluginsPageSize(size);
                      setLocalPluginsPage(1);
                    }}
                    pageSizeOptions={[10, 20, 50, 100]}
                  />
                )}
              </>
            ) : (
              <div className='space-y-4'>
                <div className='rounded-xl border border-dashed border-border/60 py-12 text-center'>
                  <Upload className='mx-auto mb-4 size-12 text-muted-foreground opacity-60' />
                  <p className='text-sm text-muted-foreground'>
                    {t('marketplaceUi.customComingSoon')}
                  </p>
                </div>
              </div>
            )}
          </SegmentedPanelTransition>
        </CardContent>
      </Card>

      {selectedPlugin && (
        <PluginDetailDialog
          open={isDetailOpen}
          onOpenChange={setIsDetailOpen}
          plugin={selectedPlugin}
          seatunnelVersion={selectedVersion}
          pluginsDir={pluginsDir || undefined}
          selectedProfileKeys={getSelectedProfileKeysForPlugin(selectedPlugin.name)}
          onSelectedProfileKeysChange={(keys) =>
            setSelectedProfileKeysForPlugin(selectedPlugin.name, keys)
          }
          onDownload={handleDownloadPlugin}
        />
      )}

      {installContext && (
        <InstallPluginDialog
          open={isInstallOpen}
          onOpenChange={(next) => {
            setIsInstallOpen(next);
            if (!next) {
              setInstallContext(null);
              if (
                shouldRefreshAfterInstallDialogClose(
                  installDialogMutatedRef.current,
                )
              ) {
                void loadLocalPlugins();
              }
              installDialogMutatedRef.current = false;
            }
          }}
          onDownloadComplete={handleInstallDownloadComplete}
          onSessionMutated={handleInstallSessionMutated}
          plugin={installContext.plugin}
          version={installContext.version}
          selectedProfileKeys={installContext.selectedProfileKeys}
          attachedConnectors={installContext.attachedConnectors}
          dependencies={installContext.dependencies}
        />
      )}

      <Dialog
        open={isBatchProfileDialogOpen}
        onOpenChange={(next) => {
          if (batchProfileLoading || isDownloadingAll) {
            return;
          }
          setIsBatchProfileDialogOpen(next);
          if (!next) {
            setPendingSelectedDownloads(null);
          }
        }}
      >
        <DialogContent className='flex max-h-[85vh] flex-col gap-0 overflow-hidden p-0 sm:max-w-3xl'>
          <DialogHeader className='shrink-0 border-b-[0.5px] border-border/80 bg-muted/10 px-6 pt-5 pb-4'>
            <DialogTitle>
              {batchProfilePurpose === 'selected'
                ? t('plugin.downloadSelectedProfileDialogTitle')
                : t('plugin.downloadAllProfileDialogTitle')}
            </DialogTitle>
            <DialogDescription>
              {batchProfilePurpose === 'selected'
                ? t('plugin.downloadSelectedProfileDialogDescription', {
                    count: pendingSelectedDownloads?.length ?? 0,
                  })
                : t('plugin.downloadAllProfileDialogDescription')}
            </DialogDescription>
          </DialogHeader>

          <div className='min-h-0 flex-1 overflow-y-auto px-6 py-5'>
            {batchProfileLoading ? (
              <div className='py-8 text-sm text-muted-foreground'>
                {t('plugin.downloadAllProfileLoading')}
              </div>
            ) : batchProfilePlugins.length === 0 ? (
              <div className='py-8 text-sm text-muted-foreground'>
                {t('plugin.downloadAllProfileEmpty')}
              </div>
            ) : batchProfilePurpose === 'selected' ? (
              (() => {
                const plugin = batchProfilePlugins[0];
                const officialDeps = batchProfileOfficialDeps[plugin.name];
                const profiles = officialDeps?.profiles || [];
                const selectedKeys = normalizeProfileKeys(
                  selectedProfileKeysByPlugin[plugin.name],
                );
                return (
                  <div className='space-y-4' data-testid='plugin-batch-shared-profile'>
                    <div className='flex items-center justify-between gap-3'>
                      <div>
                        <h3 className='text-sm font-semibold'>
                          {t('plugin.downloadSelectedProfileSharedHeading')}
                        </h3>
                        <p className='text-xs text-muted-foreground'>
                          {t('plugin.downloadSelectedProfileApplyHint', {
                            count: pendingSelectedDownloads?.length ?? 0,
                          })}
                        </p>
                      </div>
                      <div className='flex items-center gap-2'>
                        <Button
                          type='button'
                          variant='ghost'
                          size='sm'
                          className='h-7 px-2 text-xs'
                          onClick={() =>
                            setSelectedProfileKeysForPlugin(
                              plugin.name,
                              profiles.map((profile) => profile.profile_key),
                            )
                          }
                        >
                          {t('plugin.selectAllProfiles')}
                        </Button>
                        <Button
                          type='button'
                          variant='ghost'
                          size='sm'
                          className='h-7 px-2 text-xs text-muted-foreground'
                          onClick={() =>
                            setSelectedProfileKeysForPlugin(plugin.name, [])
                          }
                        >
                          {t('plugin.clearAllProfiles')}
                        </Button>
                      </div>
                    </div>
                    {profiles.length === 0 ? (
                      <div className='border-t-[0.5px] border-border/80 py-6 text-center text-sm text-muted-foreground'>
                        {t('plugin.downloadAllProfileEmpty')}
                      </div>
                    ) : (
                      <div className='space-y-2 border-t-[0.5px] border-border/80 pt-4'>
                        {profiles.map((profile) => {
                          const checked = selectedKeys.includes(
                            profile.profile_key,
                          );
                          return (
                            <label
                              key={profile.profile_key}
                              className={`flex cursor-pointer items-start gap-3 rounded-md border-[0.5px] px-3 py-2.5 transition-colors ${
                                checked
                                  ? 'border-primary/35 bg-primary/8'
                                  : 'border-transparent bg-muted/40 hover:bg-muted/70'
                              }`}
                            >
                              <Checkbox
                                checked={checked}
                                onCheckedChange={(nextChecked) => {
                                  const next = new Set(selectedKeys);
                                  if (nextChecked) {
                                    next.add(profile.profile_key);
                                  } else {
                                    next.delete(profile.profile_key);
                                  }
                                  setSelectedProfileKeysForPlugin(
                                    plugin.name,
                                    Array.from(next),
                                  );
                                }}
                                className='mt-0.5'
                              />
                              <div className='space-y-0.5'>
                                <div className='text-sm font-medium'>
                                  {profile.profile_name || profile.profile_key}
                                </div>
                                <div className='text-xs text-muted-foreground'>
                                  {profile.profile_key}
                                </div>
                              </div>
                            </label>
                          );
                        })}
                      </div>
                    )}
                  </div>
                );
              })()
            ) : (
              <Tabs
                value={activeBatchProfileTab}
                onValueChange={setActiveBatchProfileTab}
                className='arc-compact w-full overflow-x-clip'
              >
                <TabsList>
                  {batchProfilePlugins.map((plugin) => (
                    <TabsTrigger key={plugin.name} value={plugin.name}>
                      {plugin.display_name || plugin.name}
                    </TabsTrigger>
                  ))}
                </TabsList>

                {batchProfilePlugins.map((plugin) => {
                  const officialDeps = batchProfileOfficialDeps[plugin.name];
                  const profiles = officialDeps?.profiles || [];
                  const selectedKeys = normalizeProfileKeys(
                    selectedProfileKeysByPlugin[plugin.name],
                  );

                  return (
                    <TabsContent
                      key={plugin.name}
                      value={plugin.name}
                      className='mt-4 space-y-4'
                    >
                      <div className='flex items-center justify-between gap-3'>
                        <div>
                          <h3 className='text-sm font-semibold'>
                            {plugin.display_name || plugin.name}
                          </h3>
                          <p className='text-xs text-muted-foreground'>
                            {t('plugin.downloadAllProfilePluginHint')}
                          </p>
                        </div>
                        <div className='flex items-center gap-2'>
                          <Button
                            type='button'
                            variant='ghost'
                            size='sm'
                            className='h-7 px-2 text-xs'
                            onClick={() =>
                              setSelectedProfileKeysForPlugin(
                                plugin.name,
                                profiles.map((profile) => profile.profile_key),
                              )
                            }
                          >
                            {t('plugin.selectAllProfiles')}
                          </Button>
                          <Button
                            type='button'
                            variant='ghost'
                            size='sm'
                            className='h-7 px-2 text-xs text-muted-foreground'
                            onClick={() => setSelectedProfileKeysForPlugin(plugin.name, [])}
                          >
                            {t('plugin.clearAllProfiles')}
                          </Button>
                        </div>
                      </div>

                      {profiles.length === 0 ? (
                        <div className='border-t-[0.5px] border-border/80 py-6 text-center text-sm text-muted-foreground'>
                          {t('plugin.downloadAllProfileEmpty')}
                        </div>
                      ) : (
                        <div className='space-y-2 border-t-[0.5px] border-border/80 pt-4'>
                          {profiles.map((profile) => {
                            const checked = selectedKeys.includes(profile.profile_key);
                            return (
                              <label
                                key={profile.profile_key}
                                className={`flex cursor-pointer items-start gap-3 rounded-md border-[0.5px] px-3 py-2.5 transition-colors ${
                                  checked
                                    ? 'border-primary/35 bg-primary/8'
                                    : 'border-transparent bg-muted/40 hover:bg-muted/70'
                                }`}
                              >
                                <Checkbox
                                  checked={checked}
                                  onCheckedChange={(nextChecked) => {
                                    const next = new Set(selectedKeys);
                                    if (nextChecked) {
                                      next.add(profile.profile_key);
                                    } else {
                                      next.delete(profile.profile_key);
                                    }
                                    setSelectedProfileKeysForPlugin(
                                      plugin.name,
                                      Array.from(next),
                                    );
                                  }}
                                  className='mt-0.5'
                                />
                                <div className='space-y-0.5'>
                                  <div className='text-sm font-medium'>
                                    {profile.profile_name || profile.profile_key}
                                  </div>
                                  <div className='text-xs text-muted-foreground'>
                                    {profile.profile_key}
                                  </div>
                                </div>
                              </label>
                            );
                          })}
                        </div>
                      )}
                    </TabsContent>
                  );
                })}
              </Tabs>
            )}
          </div>

          <DialogFooter className='shrink-0 border-t-[0.5px] border-border/80 bg-muted/10 px-6 py-3.5'>
            <Button
              type='button'
              variant='outline'
              onClick={() => {
                setIsBatchProfileDialogOpen(false);
                setPendingSelectedDownloads(null);
              }}
              disabled={batchProfileLoading || isDownloadingAll}
            >
              {t('common.cancel')}
            </Button>
            <Button
              type='button'
              onClick={() => void handleConfirmBatchProfileDownload()}
              disabled={batchProfileLoading || batchProfileDialogIncomplete || isDownloadingAll}
            >
              {t('plugin.downloadAllProfileConfirm')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <AlertDialog
        open={deleteDialogOpen}
        onOpenChange={handleDeleteDialogOpenChange}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {t('plugin.deleteConfirmTitle')}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {t('plugin.deleteConfirmDesc', {
                name: pluginToDelete?.name || '',
              })}
            </AlertDialogDescription>
          </AlertDialogHeader>

          {deleteDialogInstalledClusters.length > 0 && (
            <div className='space-y-3 rounded-md border p-3'>
              <div className='space-y-1'>
                <div className='text-sm font-medium'>
                  {t('plugin.deleteInstalledClustersTitle')}
                </div>
                <p className='text-xs text-muted-foreground'>
                  {t('plugin.deleteInstalledClustersDesc')}
                </p>
              </div>
              <label className='flex items-center gap-2 rounded-md border bg-muted/40 px-3 py-2 text-sm'>
                <Checkbox
                  checked={
                    deleteUninstallClusterIds.size ===
                    deleteDialogInstalledClusters.length
                  }
                  disabled={isDeletingLocalPlugin}
                  onCheckedChange={(checked) =>
                    handleToggleAllDeleteUninstallClusters(checked === true)
                  }
                />
                <span>{t('plugin.deleteSelectAllClusters')}</span>
              </label>
              <div className='max-h-48 space-y-2 overflow-y-auto pr-1'>
                {deleteDialogInstalledClusters.map((cluster) => (
                  <label
                    key={cluster.id}
                    className='flex items-center justify-between gap-3 rounded-md border px-3 py-2 text-sm'
                    data-testid={`plugin-delete-uninstall-cluster-${cluster.id}`}
                  >
                    <span className='min-w-0'>
                      <span className='block truncate font-medium'>
                        {cluster.name}
                      </span>
                      <span className='block text-xs text-muted-foreground'>
                        v{cluster.version}
                      </span>
                    </span>
                    <Checkbox
                      checked={deleteUninstallClusterIds.has(cluster.id)}
                      disabled={isDeletingLocalPlugin}
                      onCheckedChange={(checked) =>
                        handleToggleDeleteUninstallCluster(
                          cluster.id,
                          checked === true,
                        )
                      }
                    />
                  </label>
                ))}
              </div>
            </div>
          )}

          <AlertDialogFooter>
            <AlertDialogCancel disabled={isDeletingLocalPlugin}>
              {t('common.cancel')}
            </AlertDialogCancel>
            <Button
              type='button'
              onClick={handleDeleteLocalPlugin}
              disabled={isDeletingLocalPlugin}
              className='bg-destructive text-destructive-foreground hover:bg-destructive/90'
            >
              {isDeletingLocalPlugin
                ? t('common.processing')
                : deleteUninstallClusterIds.size > 0
                  ? t('plugin.deleteAndUninstallSelected', {
                      count: deleteUninstallClusterIds.size,
                    })
                  : t('plugin.deleteLocalOnly')}
            </Button>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <AlertDialog
        open={batchConfirm != null}
        onOpenChange={(open) => {
          if (!open) {
            setBatchConfirm(null);
          }
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {t('marketplaceUi.batchConfirmTitle')}
            </AlertDialogTitle>
            <AlertDialogDescription asChild>
              <div className='space-y-2 text-sm text-muted-foreground'>
                <p>
                  {batchConfirm?.kind === 'uninstall-local'
                    ? t('marketplaceUi.batchConfirmUninstall', {
                        count: batchConfirm.ids.length,
                      })
                    : t('marketplaceUi.batchConfirmDelete', {
                        count: batchConfirm?.ids.length || 0,
                      })}
                </p>
                <div className='rounded-md border bg-muted/30 p-2 text-foreground'>
                  {formatBatchNames(batchConfirm?.names || [])}
                </div>
              </div>
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction
              className={
                batchConfirm?.kind === 'delete-local'
                  ? 'bg-destructive text-destructive-foreground hover:bg-destructive/90'
                  : undefined
              }
              onClick={() => {
                if (batchConfirm?.kind === 'delete-local') {
                  void handleBatchDeleteLocal();
                } else {
                  void handleBatchUninstallLocal();
                }
              }}
            >
              {t('common.confirm')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <BatchInstallDialog
        open={isBatchInstallOpen}
        onOpenChange={(open: boolean) => {
          setIsBatchInstallOpen(open);
          if (!open) {
            setSelectedLocalPlugins(new Set());
          }
        }}
        plugins={getSelectedPluginsForBatchInstall()}
        version={selectedVersion}
      />

    </motion.div>
  );
}
