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
import {ConfirmDialog} from '@/components/common/layout';
import {TruncatedText} from '@/components/common/layout/TruncatedText';
import {isProduction} from '@/components/common/sync/environment';
import {DisabledReasonTooltip} from '@/components/common/DisabledReasonTooltip';
import {EmptyState} from '@/components/arc/empty-state/empty-state';
import {useState, useEffect, useCallback, useMemo, useRef} from 'react';
import {useTranslations} from 'next-intl';
import {isBareMetalInfra} from '@/lib/infra';
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import {Button} from '@/components/ui/button';
import {Badge} from '@/components/ui/badge';
import {Checkbox} from '@/components/ui/checkbox';
import {Progress} from '@/components/ui/progress';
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
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import {CircleAlert, CloudDownload, Info, Layers3, Loader2} from 'lucide-react';
import {
  AnimatedDownloadIcon as Download,
  AnimatedServerIcon as Server,
  AnimatedTrash2Icon as Trash2,
} from '@/components/icons/animated';
import {toast} from '@/lib/toast';
import type {
  InstalledPlugin,
  OfficialDependenciesResponse,
  Plugin,
  PluginDependency,
  PluginDownloadProgress,
} from '@/lib/services/plugin';
import {PluginService, formatPluginNodeStatuses} from '@/lib/services/plugin';
import {ClusterService} from '@/lib/services/cluster';
import {ClusterStatus} from '@/lib/services/cluster';
import type {ClusterInfo} from '@/lib/services/cluster';
import {
  normalizeProfileKeys,
  pluginRequiresProfileSelection,
} from './plugin-profile-selection';

export function shouldNotifyParentDownloadComplete(
  observedDownloadingInSession: boolean,
): boolean {
  return observedDownloadingInSession;
}

interface InstallPluginDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  plugin: Plugin;
  version: string;
  selectedProfileKeys?: string[];
  attachedConnectors?: string[];
  dependencies?: PluginDependency[];
  onDownloadComplete?: () => void;
  onSessionMutated?: () => void;
}

interface ClusterPluginStatus {
  cluster: ClusterInfo;
  installedPlugin: InstalledPlugin | null;
  versionMismatchPlugin: InstalledPlugin | null;
  loading: boolean;
}

interface PendingRestartCluster {
  production_hosts?: ClusterInfo['production_hosts'];
  id: number;
  name: string;
}

export function isClusterRuntimeAvailable(cluster: ClusterInfo): boolean {
  if (cluster.status !== ClusterStatus.RUNNING) {
    return cluster.status === ClusterStatus.STOPPED;
  }
  return !(cluster.online_nodes === 0 || cluster.health_status === 'unhealthy');
}

export function getClusterDisplayState(cluster: ClusterInfo): {
  variant: 'default' | 'secondary' | 'destructive';
  labelKey: string;
} {
  if (
    cluster.status === ClusterStatus.RUNNING &&
    !isClusterRuntimeAvailable(cluster)
  ) {
    return {
      variant: 'destructive',
      labelKey: 'cluster.healthStatuses.unhealthy',
    };
  }
  return {
    variant: cluster.status === ClusterStatus.RUNNING ? 'default' : 'secondary',
    labelKey: `cluster.statuses.${cluster.status}`,
  };
}

function dedupeStrings(values: string[]): string[] {
  return Array.from(new Set(values.filter(Boolean)));
}

function getDependencyFileName(dep: PluginDependency): string {
  if (dep.original_file_name?.trim()) {
    return dep.original_file_name.trim();
  }
  const artifact = dep.artifact_id?.trim() || 'dependency';
  const version = dep.version?.trim();
  return version ? `${artifact}-${version}.jar` : `${artifact}.jar`;
}

export function InstallPluginDialog({
  open,
  onOpenChange,
  plugin,
  version,
  selectedProfileKeys = [],
  attachedConnectors = [],
  dependencies = [],
  onDownloadComplete,
  onSessionMutated,
}: InstallPluginDialogProps) {
  const t = useTranslations();
  const [clusterStatuses, setClusterStatuses] = useState<ClusterPluginStatus[]>(
    [],
  );
  const [loadingClusters, setLoadingClusters] = useState(true);
  const [downloading, setDownloading] = useState(false);
  const [downloadProgress, setDownloadProgress] =
    useState<PluginDownloadProgress | null>(null);
  const [isDownloaded, setIsDownloaded] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [operatingClusterId, setOperatingClusterId] = useState<number | null>(
    null,
  );
  const [pendingRestartCluster, setPendingRestartCluster] =
    useState<PendingRestartCluster | null>(null);
  const [pendingInstallCluster, setPendingInstallCluster] =
    useState<ClusterInfo | null>(null);
  const [restartingClusterId, setRestartingClusterId] = useState<number | null>(
    null,
  );
  const [restartError, setRestartError] = useState<string | null>(null);
  const [confirmedProfileKeys, setConfirmedProfileKeys] = useState<string[]>(
    () => normalizeProfileKeys(selectedProfileKeys),
  );
  const [officialDeps, setOfficialDeps] =
    useState<OfficialDependenciesResponse | null>(null);
  const [officialDepsLoading, setOfficialDepsLoading] = useState(false);

  const onDownloadCompleteRef = useRef(onDownloadComplete);
  onDownloadCompleteRef.current = onDownloadComplete;
  const onSessionMutatedRef = useRef(onSessionMutated);
  onSessionMutatedRef.current = onSessionMutated;
  const downloadingRef = useRef(downloading);
  downloadingRef.current = downloading;
  const selectedProfileKeysRef = useRef(confirmedProfileKeys);
  selectedProfileKeysRef.current = confirmedProfileKeys;
  const selectedProfileKeysKey = confirmedProfileKeys.join('\u0001');
  const observedDownloadingInSessionRef = useRef(false);
  const openSessionRef = useRef(0);
  const openRef = useRef(open);
  openRef.current = open;

  const availableProfiles = officialDeps?.profiles || [];
  const hasMultiProfiles = availableProfiles.length > 1;
  const loadedProfilesRequireSelection =
    hasMultiProfiles && availableProfiles.every((profile) => !profile.is_default);
  const requiresProfiles =
    pluginRequiresProfileSelection(plugin) || loadedProfilesRequireSelection;
  const profilesMissingForInstall =
    requiresProfiles && hasMultiProfiles && confirmedProfileKeys.length === 0;

  const combinedAttachedConnectors = useMemo(
    () =>
      dedupeStrings([
        ...attachedConnectors,
        ...dependencies
          .filter((item) => item.target_dir === 'connectors')
          .map((item) => item.artifact_id),
      ]),
    [attachedConnectors, dependencies],
  );
  const extraDependencies = useMemo(
    () => dependencies.filter((item) => item.target_dir !== 'connectors'),
    [dependencies],
  );
  const dependencyTargetDirs = useMemo(
    () => dedupeStrings(extraDependencies.map((item) => item.target_dir)),
    [extraDependencies],
  );
  const dependencyNote = useMemo(() => {
    if (dependencyTargetDirs.length === 0) {
      return t('plugin.installNoteNoDependencies');
    }
    return t('plugin.installNoteDependencies', {
      dirs: dependencyTargetDirs.join(' / '),
    });
  }, [dependencyTargetDirs, t]);
  const requiresClusterRestart = useMemo(
    () => extraDependencies.some((item) => item.target_dir === 'lib'),
    [extraDependencies],
  );
  const downloadProgressTitle = useMemo(() => {
    if (downloadProgress?.current_artifact_kind === 'dependency') {
      return t('plugin.downloadingDependency');
    }
    if (downloadProgress?.current_artifact_kind === 'connector') {
      return t('plugin.downloadingConnector');
    }
    return t('plugin.downloading');
  }, [downloadProgress?.current_artifact_kind, t]);

  const notifyParentDownloadCompleteIfNeeded = useCallback(() => {
    if (
      !shouldNotifyParentDownloadComplete(
        observedDownloadingInSessionRef.current,
      )
    ) {
      return;
    }
    observedDownloadingInSessionRef.current = false;
    onSessionMutatedRef.current?.();
    onDownloadCompleteRef.current?.();
  }, []);

  const checkDownloadStatus = useCallback(async () => {
    if (!openRef.current) {
      return;
    }
    const session = openSessionRef.current;
    try {
      const status = await PluginService.getDownloadStatus(
        plugin.name,
        version,
        selectedProfileKeysRef.current,
      );
      if (!openRef.current || session !== openSessionRef.current) {
        return;
      }
      setDownloadProgress(status);
      if (status.status === 'completed') {
        setIsDownloaded(true);
        setDownloading(false);
        const shouldNotify =
          shouldNotifyParentDownloadComplete(
            observedDownloadingInSessionRef.current,
          );
        notifyParentDownloadCompleteIfNeeded();
        if (shouldNotify) {
          const {notifyOnboardingResourcesChanged} = await import(
            '@/lib/onboarding/events'
          );
          notifyOnboardingResourcesChanged();
        }
      } else if (status.status === 'downloading') {
        observedDownloadingInSessionRef.current = true;
        setDownloading(true);
      } else if (status.status === 'failed') {
        observedDownloadingInSessionRef.current = false;
        setDownloading(false);
        setError(status.error || t('plugin.downloadFailed'));
      } else {
        const localPlugins = await PluginService.listLocalPlugins().catch(
          () => [],
        );
        if (!openRef.current || session !== openSessionRef.current) {
          return;
        }
        const isLocal = (localPlugins || []).some(
          (p) => p.name === plugin.name && p.version === version,
        );
        if (isLocal) {
          setIsDownloaded(true);
          setDownloading(false);
          setDownloadProgress({
            ...status,
            status: 'completed',
            progress: 100,
          });
          const shouldNotify =
            shouldNotifyParentDownloadComplete(
              observedDownloadingInSessionRef.current,
            );
          notifyParentDownloadCompleteIfNeeded();
          if (shouldNotify) {
            const {notifyOnboardingResourcesChanged} = await import(
              '@/lib/onboarding/events'
            );
            notifyOnboardingResourcesChanged();
          }
        } else if (downloadingRef.current) {
          observedDownloadingInSessionRef.current = false;
          setDownloading(false);
        }
      }
    } catch {
      if (!openRef.current || session !== openSessionRef.current) {
        return;
      }
      setIsDownloaded(false);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps -- intentional content-signature dependency
  }, [
    notifyParentDownloadCompleteIfNeeded,
    plugin.name,
    selectedProfileKeysKey,
    t,
    version,
  ]);

  const loadClusters = useCallback(async () => {
    if (!openRef.current) {
      return;
    }
    const session = openSessionRef.current;
    setLoadingClusters(true);
    setError(null);
    try {
      const result = await ClusterService.getClusters({current: 1, size: 100});
      if (!openRef.current || session !== openSessionRef.current) {
        return;
      }
      const availableClusters = (result.clusters ?? []).filter(
        (c: ClusterInfo) =>
          (c.status === ClusterStatus.RUNNING ||
          c.status === ClusterStatus.STOPPED) &&
          isBareMetalInfra(c.infra_type),
      );

      const statuses: ClusterPluginStatus[] = availableClusters.map(
        (cluster: ClusterInfo) => ({
          cluster,
          installedPlugin: null,
          versionMismatchPlugin: null,
          loading: true,
        }),
      );
      setClusterStatuses(statuses);

      const updatedStatuses = await Promise.all(
        availableClusters.map(async (cluster: ClusterInfo) => {
          try {
            const installedPlugins = await PluginService.listInstalledPlugins(
              cluster.id,
            );
            const installedPlugin = installedPlugins.find(
              (item: InstalledPlugin) =>
                item.plugin_name === plugin.name && item.version === version,
            );
            const versionMismatchPlugin = installedPlugin
              ? null
              : installedPlugins.find(
                  (item: InstalledPlugin) => item.plugin_name === plugin.name,
                ) || null;
            return {
              cluster,
              installedPlugin: installedPlugin || null,
              versionMismatchPlugin,
              loading: false,
            };
          } catch {
            return {
              cluster,
              installedPlugin: null,
              versionMismatchPlugin: null,
              loading: false,
            };
          }
        }),
      );
      if (!openRef.current || session !== openSessionRef.current) {
        return;
      }
      setClusterStatuses(updatedStatuses);
    } catch (loadError) {
      if (!openRef.current || session !== openSessionRef.current) {
        return;
      }
      const errorMsg =
        loadError instanceof Error ? loadError.message : t('cluster.loadError');
      setError(errorMsg);
      setClusterStatuses([]);
    } finally {
      if (openRef.current && session === openSessionRef.current) {
        setLoadingClusters(false);
      }
    }
  }, [plugin.name, t, version]);

  useEffect(() => {
    if (!open) {
      observedDownloadingInSessionRef.current = false;
      openSessionRef.current += 1;
      setDownloading(false);
      setOfficialDeps(null);
      setOfficialDepsLoading(false);
      return;
    }
    openSessionRef.current += 1;
    setConfirmedProfileKeys(normalizeProfileKeys(selectedProfileKeys));
    void loadClusters();
    // eslint-disable-next-line react-hooks/exhaustive-deps -- intentional: prefill only when dialog opens
  }, [loadClusters, open]);

  const shouldLoadOfficialDeps = plugin.requires_profile_selection !== false;
  useEffect(() => {
    if (!open || !shouldLoadOfficialDeps) {
      return;
    }
    const session = openSessionRef.current;
    let cancelled = false;
    setOfficialDepsLoading(true);
    void PluginService.getOfficialDependencies(plugin.name, version)
      .then((data) => {
        if (cancelled || !openRef.current || session !== openSessionRef.current) {
          return;
        }
        setOfficialDeps(data);
      })
      .catch(() => {
        if (cancelled || !openRef.current || session !== openSessionRef.current) {
          return;
        }
        setOfficialDeps(null);
      })
      .finally(() => {
        if (cancelled || !openRef.current || session !== openSessionRef.current) {
          return;
        }
        setOfficialDepsLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [open, plugin.name, shouldLoadOfficialDeps, version]);

  useEffect(() => {
    if (!open) {
      return;
    }
    void checkDownloadStatus();
  }, [checkDownloadStatus, open]);

  useEffect(() => {
    if (!open || !downloading) {
      return undefined;
    }
    const interval = setInterval(() => {
      if (!openRef.current) {
        return;
      }
      void checkDownloadStatus();
    }, 1000);
    return () => clearInterval(interval);
  }, [checkDownloadStatus, downloading, open]);

  const handleToggleConfirmedProfile = (profileKey: string, checked: boolean) => {
    setConfirmedProfileKeys((prev) => {
      const next = new Set(prev);
      if (checked) {
        next.add(profileKey);
      } else {
        next.delete(profileKey);
      }
      return normalizeProfileKeys(Array.from(next));
    });
  };

  const handleDownload = async () => {
    if (profilesMissingForInstall) {
      toast.info(t('plugin.selectScenarioFirst'));
      return;
    }
    observedDownloadingInSessionRef.current = true;
    setDownloading(true);
    setError(null);
    try {
      await PluginService.downloadPlugin(
        plugin.name,
        version,
        undefined,
        confirmedProfileKeys,
      );
      toast.info(
        t('plugin.downloadStarted', {name: plugin.display_name || plugin.name}),
      );
    } catch (downloadError) {
      const errorMsg =
        downloadError instanceof Error
          ? downloadError.message
          : t('plugin.downloadFailed');
      setError(errorMsg);
      toast.error(errorMsg);
      observedDownloadingInSessionRef.current = false;
      setDownloading(false);
    }
  };

  const executeInstall = async (clusterId: number) => {
    setOperatingClusterId(clusterId);
    try {
      await PluginService.installPluginAndWait(
        clusterId,
        plugin.name,
        version,
        undefined,
        confirmedProfileKeys,
      );
      toast.success(
        t('plugin.installSuccess', {name: plugin.display_name || plugin.name}),
      );
      onSessionMutatedRef.current?.();
      await refreshClusterStatus(clusterId);

      const targetCluster = clusterStatuses.find(
        (item) => item.cluster.id === clusterId,
      )?.cluster;
      if (requiresClusterRestart && targetCluster) {
        if (targetCluster.status === ClusterStatus.RUNNING) {
          setPendingRestartCluster({
            id: targetCluster.id,
            name: targetCluster.name,
            production_hosts: targetCluster.production_hosts,
          });
        } else {
          toast.info(
            t('plugin.restartClusterOnNextStartHint', {
              cluster: targetCluster.name,
            }),
          );
        }
      }
    } catch (installError) {
      const errorMsg =
        installError instanceof Error
          ? installError.message
          : t('plugin.installFailed');
      toast.error(errorMsg);
    } finally {
      setOperatingClusterId(null);
    }
  };

  const handleInstall = (clusterId: number) => {
    if (!isDownloaded) {
      toast.error(t('plugin.downloadFirst'));
      return;
    }
    if (profilesMissingForInstall) {
      toast.info(t('plugin.confirmProfilesBeforeInstall'));
      return;
    }
    const targetCluster = clusterStatuses.find(
      (item) => item.cluster.id === clusterId,
    )?.cluster;
    if (targetCluster && isProduction(targetCluster)) {
      setPendingInstallCluster(targetCluster);
      return;
    }
    void executeInstall(clusterId);
  };

  const handleConfirmClusterRestart = async () => {
    if (!pendingRestartCluster) {
      return;
    }
    setRestartError(null);
    setRestartingClusterId(pendingRestartCluster.id);
    try {
      const result = await ClusterService.restartClusterSafe(
        pendingRestartCluster.id,
      );
      if (result.success) {
        toast.success(
          t('plugin.restartClusterAfterInstallSuccess', {
            cluster: pendingRestartCluster.name,
          }),
        );
        setPendingRestartCluster(null);
        setRestartError(null);
      } else {
        const message =
          result.error ||
          t('plugin.restartClusterAfterInstallFailed', {
            cluster: pendingRestartCluster.name,
          });
        setRestartError(message);
        toast.error(message);
      }
    } catch (restartErrorObj) {
      const errorMsg =
        restartErrorObj instanceof Error
          ? restartErrorObj.message
          : t('plugin.restartClusterAfterInstallFailed', {
              cluster: pendingRestartCluster.name,
            });
      setRestartError(errorMsg);
      toast.error(errorMsg);
    } finally {
      setRestartingClusterId(null);
    }
  };

  const handleUninstall = async (clusterId: number) => {
    setOperatingClusterId(clusterId);
    try {
      await PluginService.uninstallPlugin(clusterId, plugin.name);
      toast.success(t('plugin.uninstallSuccess'));
      onSessionMutatedRef.current?.();
      await refreshClusterStatus(clusterId);
    } catch (uninstallError) {
      const errorMsg =
        uninstallError instanceof Error
          ? uninstallError.message
          : t('plugin.uninstallFailed');
      toast.error(errorMsg);
    } finally {
      setOperatingClusterId(null);
    }
  };

  const refreshClusterStatus = async (clusterId: number) => {
    try {
      const installedPlugins =
        await PluginService.listInstalledPlugins(clusterId);
      const installedPlugin = installedPlugins.find(
        (item: InstalledPlugin) =>
          item.plugin_name === plugin.name && item.version === version,
      );
      const versionMismatchPlugin = installedPlugin
        ? null
        : installedPlugins.find(
            (item: InstalledPlugin) => item.plugin_name === plugin.name,
          ) || null;
      setClusterStatuses((prev) =>
        prev.map((status) =>
          status.cluster.id === clusterId
            ? {
                ...status,
                installedPlugin: installedPlugin || null,
                versionMismatchPlugin,
              }
            : status,
        ),
      );
    } catch {
    }
  };

  const handleClose = () => {
    if (!downloading && !operatingClusterId) {
      setError(null);
      setDownloadProgress(null);
      setPendingInstallCluster(null);
      setPendingRestartCluster(null);
      setRestartError(null);
      onOpenChange(false);
    }
  };

  const getStatusBadge = (
    installedPlugin: InstalledPlugin | null,
    hasVersionMismatch: boolean,
  ) => {
    if (!installedPlugin) {
      if (hasVersionMismatch) {
        return <Badge variant='secondary'>{t('plugin.versionMismatch')}</Badge>;
      }
      return (
        <Badge variant='outline' className='text-muted-foreground'>
          {t('plugin.notInstalled')}
        </Badge>
      );
    }
    if (installedPlugin.status === 'partial') {
      return (
        <Badge
          variant='destructive'
          title={formatPluginNodeStatuses(installedPlugin, t)}
        >
          {t('plugin.partialInstalled')}
        </Badge>
      );
    }
    return <Badge variant='default'>{t('plugin.installedLabel')}</Badge>;
  };

  return (
    <>
      <Dialog open={open} onOpenChange={handleClose}>
        <DialogContent
          className='flex max-h-[88dvh] w-[96vw] max-w-[96vw] flex-col gap-0 overflow-hidden p-0 sm:max-w-[920px]'
          aria-describedby={undefined}
        >
          <DialogHeader className='shrink-0 border-b-[0.5px] border-border/80 bg-muted/10 px-6 pt-5 pb-4'>
            <DialogTitle className='flex items-center gap-2'>
              <Download className='h-5 w-5' />
              {t('plugin.managePlugin')}
            </DialogTitle>
          </DialogHeader>

          <div className='min-h-0 flex-1 overflow-y-auto'>
            <div className='px-6 py-5'>
              <div className='flex items-center justify-between gap-4 pb-5'>
                <div className='min-w-0'>
                  <div className='text-sm font-semibold'>
                    {plugin.display_name || plugin.name}
                  </div>
                  <p className='mt-0.5 font-mono text-xs text-muted-foreground'>
                    {plugin.name}
                  </p>
                </div>
                <Badge variant='secondary' className='shrink-0 font-mono text-xs'>
                  v{version}
                </Badge>
              </div>

              {requiresProfiles && (
                <div
                  className='space-y-3 border-t-[0.5px] border-border/80 py-5'
                  data-testid='install-profile-confirm'
                >
                  <div className='flex items-start justify-between gap-2 flex-wrap'>
                    <div className='min-w-0 space-y-0.5'>
                      <div className='text-sm font-medium'>
                        {t('plugin.confirmProfilesTitle')}
                      </div>
                      <p className='text-xs text-muted-foreground'>
                        {t('plugin.confirmProfilesDesc')}
                      </p>
                    </div>
                    {hasMultiProfiles && (
                      <div className='flex items-center gap-1.5'>
                        <Button
                          type='button'
                          variant='ghost'
                          size='sm'
                          className='h-6 text-xs px-2'
                          onClick={() =>
                            setConfirmedProfileKeys(
                              normalizeProfileKeys(
                                availableProfiles.map((p) => p.profile_key),
                              ),
                            )
                          }
                        >
                          {t('plugin.selectAllProfiles')}
                        </Button>
                        <Button
                          type='button'
                          variant='ghost'
                          size='sm'
                          className='h-6 text-xs px-2 text-muted-foreground'
                          onClick={() => setConfirmedProfileKeys([])}
                        >
                          {t('plugin.clearAllProfiles')}
                        </Button>
                      </div>
                    )}
                  </div>

                  {officialDepsLoading ? (
                    <div className='flex items-center gap-2 text-xs text-muted-foreground'>
                      <Loader2 className='h-3.5 w-3.5 animate-spin' />
                      {t('plugin.downloadAllProfileLoading')}
                    </div>
                  ) : availableProfiles.length === 0 ? (
                    <p className='text-xs text-muted-foreground'>
                      {confirmedProfileKeys.length > 0
                        ? t('plugin.selectedProfilesFromDownload')
                        : t('plugin.noSelectedProfiles')}
                      {confirmedProfileKeys.length > 0 && (
                        <span className='mt-1.5 flex flex-wrap gap-1.5'>
                          {confirmedProfileKeys.map((key) => (
                            <Badge key={key} variant='outline'>
                              {key}
                            </Badge>
                          ))}
                        </span>
                      )}
                    </p>
                  ) : (
                    <div
                      className={`grid grid-cols-1 gap-2 sm:grid-cols-2 ${
                        availableProfiles.length > 6
                          ? 'max-h-[180px] overflow-y-auto pr-1'
                          : ''
                      }`}
                    >
                      {availableProfiles.map((profile) => {
                        const isChecked = confirmedProfileKeys.includes(
                          profile.profile_key,
                        );
                        return (
                          <label
                            key={profile.profile_key}
                            data-testid={`install-profile-${profile.profile_key}`}
                            className={`flex items-start gap-2.5 rounded-md border-[0.5px] px-3 py-2 cursor-pointer transition-colors ${
                              isChecked
                                ? 'border-primary/35 bg-primary/8'
                                : 'border-transparent bg-muted/40 hover:bg-muted/70'
                            }`}
                          >
                            <Checkbox
                              checked={isChecked}
                              onCheckedChange={(checked) =>
                                handleToggleConfirmedProfile(
                                  profile.profile_key,
                                  checked === true,
                                )
                              }
                              className='mt-0.5'
                            />
                            <span className='min-w-0 space-y-0.5'>
                              <span className='block text-sm font-medium leading-tight'>
                                {profile.profile_name || profile.profile_key}
                              </span>
                              <span className='block text-xs text-muted-foreground tabular-nums'>
                                {profile.profile_key}
                                {(profile.items || []).length > 0
                                  ? ` · ${t('plugin.profileDependencyCount', {
                                      count: (profile.items || []).length,
                                    })}`
                                  : ''}
                              </span>
                            </span>
                          </label>
                        );
                      })}
                    </div>
                  )}

                  {profilesMissingForInstall && (
                    <p className='text-xs text-[var(--warning)]'>
                      {t('plugin.confirmProfilesBeforeInstall')}
                    </p>
                  )}
                </div>
              )}

              {!isDownloaded && (
                <div className='border-t-[0.5px] border-border/80 py-5'>
                  <div className='space-y-3 rounded-md bg-[color-mix(in_oklab,var(--warning)_10%,transparent)] px-4 py-3'>
                    <div className='flex items-center justify-between gap-4'>
                      <div className='flex items-center gap-2 text-[var(--warning)]'>
                        <CircleAlert className='h-4 w-4 shrink-0' />
                        <span className='text-sm'>
                          {t('plugin.downloadFirst')}
                        </span>
                      </div>
                      <Button
                        size='sm'
                        onClick={handleDownload}
                        disabled={downloading || profilesMissingForInstall}
                      >
                        {downloading ? (
                          <Loader2 className='h-4 w-4 mr-2 animate-spin' />
                        ) : (
                          <CloudDownload className='h-4 w-4 mr-2' />
                        )}
                        {t('plugin.download')}
                      </Button>
                    </div>
                    {downloading && downloadProgress && (
                      <div className='space-y-2'>
                        <div className='flex items-center justify-between text-sm'>
                          <span>{downloadProgressTitle}</span>
                          <span className='tabular-nums'>
                            {downloadProgress.progress}%
                          </span>
                        </div>
                        {downloadProgress.current_artifact && (
                          <div className='text-xs text-muted-foreground'>
                            {downloadProgress.current_artifact_kind ===
                            'dependency'
                              ? t('plugin.currentDownloadingDependency', {
                                  artifact: downloadProgress.current_artifact,
                                })
                              : t('plugin.currentDownloadingConnector', {
                                  artifact: downloadProgress.current_artifact,
                                })}
                          </div>
                        )}
                        <Progress
                          value={downloadProgress.progress}
                          className='h-2'
                        />
                        <div className='flex flex-wrap gap-3 text-xs tabular-nums text-muted-foreground'>
                          <span>
                            {t('plugin.connectorProgress', {
                              completed:
                                downloadProgress.connector_completed || 0,
                              total: downloadProgress.connector_count || 0,
                            })}
                          </span>
                          <span>
                            {t('plugin.dependencyProgress', {
                              completed:
                                downloadProgress.dependency_completed || 0,
                              total: downloadProgress.dependency_count || 0,
                            })}
                          </span>
                        </div>
                      </div>
                    )}
                  </div>
                </div>
              )}

              {error && (
                <div className='border-t-[0.5px] border-border/80 py-4'>
                  <div
                    className='flex items-center justify-between gap-3 rounded-md bg-destructive/10 px-4 py-3 text-sm text-destructive'
                    role='alert'
                  >
                    <div className='flex min-w-0 items-center gap-2'>
                      <CircleAlert className='h-4 w-4 shrink-0' />
                      <span className='min-w-0 [overflow-wrap:anywhere]'>
                        {error}
                      </span>
                    </div>
                    <Button
                      type='button'
                      size='sm'
                      variant='outline'
                      className='shrink-0'
                      onClick={() => {
                        if (!isDownloaded) {
                          void handleDownload();
                        } else {
                          void loadClusters();
                        }
                      }}
                    >
                      {t('common.retry')}
                    </Button>
                  </div>
                </div>
              )}

              <div className='space-y-4 border-t-[0.5px] border-border/80 py-5'>
                <div className='flex items-center gap-2 text-sm font-semibold'>
                  <Layers3 className='h-4 w-4 text-primary' />
                  {t('plugin.automaticInstallContent')}
                </div>

                <div className='space-y-2'>
                  <div className='text-xs font-medium text-muted-foreground'>
                    {t('plugin.attachedConnectors')}
                  </div>
                  {combinedAttachedConnectors.length === 0 ? (
                    <p className='text-sm text-muted-foreground'>
                      {t('plugin.noAttachedConnectors')}
                    </p>
                  ) : (
                    <div className='flex flex-wrap gap-2'>
                      {combinedAttachedConnectors.map((artifact) => (
                        <Badge key={artifact} variant='secondary'>
                          {artifact}
                        </Badge>
                      ))}
                    </div>
                  )}
                </div>

                <div className='space-y-2'>
                  <div className='flex items-center justify-between gap-3 flex-wrap'>
                    <div className='text-xs font-medium text-muted-foreground'>
                      {t('plugin.extraDependencies')}
                    </div>
                    {dependencyTargetDirs.length > 0 && (
                      <div className='flex flex-wrap gap-1.5'>
                        {dependencyTargetDirs.map((targetDir) => (
                          <Badge
                            key={targetDir}
                            variant='outline'
                            className='max-w-[240px] whitespace-normal [overflow-wrap:anywhere] text-xs'
                          >
                            {targetDir}
                          </Badge>
                        ))}
                      </div>
                    )}
                  </div>
                  {extraDependencies.length === 0 ? (
                    <p className='text-sm text-muted-foreground'>
                      {t('plugin.noExtraDependencies')}
                    </p>
                  ) : (
                    <div className='overflow-x-auto [mask-image:linear-gradient(to_right,black_calc(100%-24px),transparent)] sm:[mask-image:none]'>
                      <Table className='min-w-[760px] [&_tr]:border-b-[0.5px] [&_tr]:border-border/70'>
                        <TableHeader>
                          <TableRow>
                            <TableHead>{t('plugin.source')}</TableHead>
                            <TableHead>{t('plugin.groupId')}</TableHead>
                            <TableHead>{t('plugin.artifactId')}</TableHead>
                            <TableHead>{t('plugin.version')}</TableHead>
                            <TableHead>{t('plugin.targetDir')}</TableHead>
                            <TableHead>{t('plugin.fileName')}</TableHead>
                          </TableRow>
                        </TableHeader>
                        <TableBody>
                          {extraDependencies.map((dep, index) => (
                            <TableRow
                              key={`${dep.group_id}:${dep.artifact_id}:${index}`}
                            >
                              <TableCell>
                                <Badge
                                  variant={
                                    dep.source_type === 'upload'
                                      ? 'default'
                                      : 'secondary'
                                  }
                                >
                                  {dep.source_type === 'upload'
                                    ? t('plugin.sourceUpload')
                                    : t('plugin.sourceMaven')}
                                </Badge>
                              </TableCell>
                              <TableCell className='font-mono text-xs whitespace-nowrap'>
                                {dep.group_id}
                              </TableCell>
                              <TableCell className='font-mono text-xs whitespace-nowrap'>
                                {dep.artifact_id}
                              </TableCell>
                              <TableCell className='font-mono text-xs whitespace-nowrap'>
                                {dep.version}
                              </TableCell>
                              <TableCell className='max-w-[260px] min-w-[180px] overflow-hidden align-top'>
                                <Badge
                                  variant='outline'
                                  className='max-w-full text-xs text-left'
                                >
                                  <TruncatedText
                                    text={dep.target_dir}
                                    mode='path'
                                    mono
                                  />
                                </Badge>
                              </TableCell>
                              <TableCell className='max-w-[240px] overflow-hidden text-xs [overflow-wrap:anywhere]'>
                                <TruncatedText
                                  text={getDependencyFileName(dep)}
                                  mode='path'
                                />
                              </TableCell>
                            </TableRow>
                          ))}
                        </TableBody>
                      </Table>
                    </div>
                  )}
                </div>
              </div>

              <div className='space-y-3 border-t-[0.5px] border-border/80 py-5'>
                <div className='text-sm font-semibold'>
                  {t('plugin.clusterList')}
                </div>
                {loadingClusters ? (
                  <div className='flex items-center justify-center py-8'>
                    <Loader2 className='h-6 w-6 animate-spin text-muted-foreground' />
                  </div>
                ) : clusterStatuses.length === 0 ? (
                  <EmptyState
                    title={t('plugin.clusterList')}
                    description={t('plugin.noClustersAvailable')}
                    action={
                      <Button
                        type='button'
                        size='sm'
                        variant='outline'
                        onClick={() => void loadClusters()}
                      >
                        {t('common.retry')}
                      </Button>
                    }
                  />
                ) : (
                  <Table className='[&_tr]:border-b-[0.5px] [&_tr]:border-border/70'>
                    <TableHeader>
                      <TableRow>
                        <TableHead>{t('cluster.name')}</TableHead>
                        <TableHead>{t('cluster.status')}</TableHead>
                        <TableHead>{t('plugin.installStatus')}</TableHead>
                        <TableHead className='text-right'>
                          {t('common.actions')}
                        </TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {clusterStatuses.map(
                        ({
                          cluster,
                          installedPlugin,
                          versionMismatchPlugin,
                          loading,
                        }) => {
                          const isOperating = operatingClusterId === cluster.id;
                          const partialInstall =
                            installedPlugin?.status === 'partial';
                          const installed =
                            Boolean(installedPlugin) && !partialInstall;
                          const clusterRuntimeAvailable =
                            isClusterRuntimeAvailable(cluster);
                          const clusterDisplayState =
                            getClusterDisplayState(cluster);
                          const clusterVersionMismatch =
                            Boolean(cluster.version) &&
                            cluster.version !== version;
                          const hasVersionMismatch =
                            clusterVersionMismatch ||
                            Boolean(versionMismatchPlugin);
                          return (
                            <TableRow key={cluster.id}>
                              <TableCell>
                                <div className='flex items-center gap-2'>
                                  <Server className='h-4 w-4 text-muted-foreground' />
                                  <span className='font-medium'>
                                    {cluster.name}
                                  </span>
                                  {cluster.environment ? (
                                    <EnvironmentBadge
                                      environment={cluster.environment}
                                    />
                                  ) : null}
                                </div>
                              </TableCell>
                              <TableCell>
                                <Badge variant={clusterDisplayState.variant}>
                                  {t(clusterDisplayState.labelKey)}
                                </Badge>
                              </TableCell>
                              <TableCell>
                                {loading ? (
                                  <Loader2 className='h-4 w-4 animate-spin' />
                                ) : (
                                  <div className='space-y-1'>
                                    {getStatusBadge(
                                      installedPlugin,
                                      hasVersionMismatch,
                                    )}
                                    {hasVersionMismatch && (
                                      <div className='text-xs text-muted-foreground'>
                                        {versionMismatchPlugin
                                          ? t(
                                              'plugin.versionMismatchInstalledHint',
                                              {
                                                clusterVersion:
                                                  cluster.version || '-',
                                                installedVersion:
                                                  versionMismatchPlugin.version,
                                              },
                                            )
                                          : t(
                                              'plugin.versionMismatchClusterHint',
                                              {
                                                clusterVersion:
                                                  cluster.version || '-',
                                                pluginVersion: version,
                                              },
                                            )}
                                      </div>
                                    )}
                                  </div>
                                )}
                              </TableCell>
                              <TableCell className='text-right'>
                                {loading ? (
                                  <Loader2 className='h-4 w-4 animate-spin' />
                                ) : hasVersionMismatch ? (
                                  <DisabledReasonTooltip
                                    reason={
                                      versionMismatchPlugin
                                        ? t(
                                            'plugin.versionMismatchInstalledHint',
                                            {
                                              clusterVersion:
                                                cluster.version || '-',
                                              installedVersion:
                                                versionMismatchPlugin.version,
                                            },
                                          )
                                        : t(
                                            'plugin.versionMismatchClusterHint',
                                            {
                                              clusterVersion:
                                                cluster.version || '-',
                                              pluginVersion: version,
                                            },
                                          )
                                    }
                                  >
                                    <Button
                                      type='button'
                                      size='sm'
                                      variant='outline'
                                      aria-disabled='true'
                                      data-testid={`install-mismatch-${cluster.id}`}
                                      onClick={(event) => event.preventDefault()}
                                    >
                                      {t('plugin.install')}
                                    </Button>
                                  </DisabledReasonTooltip>
                                ) : !installed ? (
                                  <div className='flex items-center justify-end gap-2'>
                                    <Button
                                      size='sm'
                                      variant='outline'
                                      onClick={() => handleInstall(cluster.id)}
                                      disabled={
                                        !isDownloaded ||
                                        isOperating ||
                                        !clusterRuntimeAvailable ||
                                        profilesMissingForInstall
                                      }
                                    >
                                      {isOperating ? (
                                        <Loader2 className='h-4 w-4 mr-1 animate-spin' />
                                      ) : (
                                        <Download className='h-4 w-4 mr-1' />
                                      )}
                                      {partialInstall
                                        ? t('plugin.retryInstall')
                                        : t('plugin.install')}
                                    </Button>
                                    {partialInstall && !installedPlugin?.bundled && (
                                      <Button
                                        size='sm'
                                        variant='outline'
                                        onClick={() => handleUninstall(cluster.id)}
                                        disabled={
                                          isOperating || !clusterRuntimeAvailable
                                        }
                                        className='text-destructive hover:text-destructive'
                                      >
                                        <Trash2 className='h-4 w-4 mr-1' />
                                        {t('plugin.uninstall')}
                                      </Button>
                                    )}
                                  </div>
                                ) : installedPlugin?.bundled ? (
                                  <Badge variant='outline'>{t('plugin.bundled')}</Badge>
                                ) : (
                                  <Button
                                    size='sm'
                                    variant='outline'
                                    onClick={() => handleUninstall(cluster.id)}
                                    disabled={
                                      isOperating || !clusterRuntimeAvailable
                                    }
                                    className='text-destructive hover:text-destructive'
                                  >
                                    {isOperating ? (
                                      <Loader2 className='h-4 w-4 mr-1 animate-spin' />
                                    ) : (
                                      <Trash2 className='h-4 w-4 mr-1' />
                                    )}
                                    {t('plugin.uninstall')}
                                  </Button>
                                )}
                              </TableCell>
                            </TableRow>
                          );
                        },
                      )}
                    </TableBody>
                  </Table>
                )}
              </div>

              <div className='flex items-start gap-2 border-t-[0.5px] border-border/80 pt-4 text-xs text-muted-foreground'>
                <Info className='mt-0.5 h-4 w-4 shrink-0 text-primary/80' />
                <p className='leading-relaxed'>
                  {t('plugin.installNoteDynamic', {
                    connectorDir: 'connectors/',
                    dependencyMessage: dependencyNote,
                  })}
                </p>
              </div>
            </div>
          </div>

          <DialogFooter className='shrink-0 border-t-[0.5px] border-border/80 bg-muted/10 px-6 py-3.5'>
            <Button
              type='button'
              variant='outline'
              size='sm'
              onClick={handleClose}
              disabled={downloading || operatingClusterId !== null}
            >
              {t('common.close')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <ConfirmDialog
        open={Boolean(pendingInstallCluster)}
        onOpenChange={(nextOpen) => {
          if (!nextOpen && operatingClusterId === null) {
            setPendingInstallCluster(null);
          }
        }}
        title={t('plugin.prodConfirmInstallTitle')}
        description={
          pendingInstallCluster
            ? t('plugin.prodConfirmInstallDesc', {
                cluster: pendingInstallCluster.name,
                plugin: plugin.display_name || plugin.name,
              })
            : ''
        }
        cancelLabel={t('common.cancel')}
        confirmLabel={t('plugin.install')}
        loading={
          pendingInstallCluster !== null &&
          operatingClusterId === pendingInstallCluster.id
        }
        dialogTestId='plugin-install-prod-confirm-dialog'
        confirmTestId='plugin-install-prod-confirm-submit'
        onConfirm={async () => {
          if (!pendingInstallCluster) {
            return;
          }
          const targetId = pendingInstallCluster.id;
          await executeInstall(targetId);
          setPendingInstallCluster(null);
        }}
      >
        <EnvironmentBadge environment={pendingInstallCluster?.environment} />
      </ConfirmDialog>

      <AlertDialog
        open={Boolean(pendingRestartCluster)}
        onOpenChange={(nextOpen) => {
          if (!nextOpen && restartingClusterId === null) {
            setPendingRestartCluster(null);
            setRestartError(null);
          }
        }}
      >
        <AlertDialogContent className='flex max-h-[calc(100dvh-2rem)] flex-col'>
          <AlertDialogHeader className='shrink-0'>
            <AlertDialogTitle>
              {t('plugin.restartClusterAfterInstallTitle')}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {pendingRestartCluster
                ? t('plugin.restartClusterAfterInstallPrompt', {
                    cluster: pendingRestartCluster.name,
                  })
                : ''}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <div className='min-h-0 flex-1 space-y-3 overflow-y-auto'>
            <ClusterProductionHosts
              hosts={pendingRestartCluster?.production_hosts}
            />
            {restartError ? (
              <p
                className='rounded-md bg-destructive/10 px-3 py-2 text-xs text-destructive'
                role='alert'
                data-testid='plugin-restart-error'
              >
                {restartError}
              </p>
            ) : null}
          </div>
          <AlertDialogFooter className='shrink-0'>
            <AlertDialogCancel disabled={restartingClusterId !== null}>
              {t('common.cancel')}
            </AlertDialogCancel>
            <AlertDialogAction
              onClick={(event) => {
                event.preventDefault();
                void handleConfirmClusterRestart();
              }}
              disabled={restartingClusterId !== null}
            >
              {restartingClusterId !== null ? (
                <Loader2 className='mr-2 h-4 w-4 animate-spin' />
              ) : null}
              {t('plugin.restartClusterAfterInstallAction')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  );
}
