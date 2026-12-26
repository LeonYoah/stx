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
import {useRouter} from 'next/navigation';
import {isK8sInfra} from '@/lib/infra';
import {Layers3} from 'lucide-react';
import {
  AnimatedEyeIcon as Eye,
  AnimatedMoreHorizontalIcon as MoreHorizontal,
  AnimatedPackageIcon as Package,
  AnimatedPlusIcon as Plus,
  AnimatedPuzzleIcon as Puzzle,
  AnimatedRefreshCwIcon as RefreshCw,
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
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {
  BatchBar,
  ConfirmDialog,
  DetailHost,
  NeutralChip,
  SoftChip,
  TableCard,
  TruncatedText,
  useDetailNarrow,
  type DetailNav,
} from '@/components/common/layout';
import {EnvironmentBadge} from '@/components/common/cluster/ClusterEnvironment';
import {isProduction} from '@/components/common/sync/environment';
import layout from '@/components/common/layout/list-detail.module.css';
import {toast} from '@/lib/toast';
import {cn} from '@/lib/utils';
import services from '@/lib/services';
import {
  InstalledPlugin,
  PluginDependency,
  formatPluginNodeStatuses,
} from '@/lib/services/plugin/types';
import {formatDateTimeMinuteTz, formatDateTimeTz} from '@/lib/timezone';

interface ClusterPluginsProps {
  clusterId: number;
  clusterName?: string;
  clusterEnvironment?: string;
  compact?: boolean;
  readOnly?: boolean;
}

function getPluginKey(plugin: InstalledPlugin): string {
  return `${plugin.id}:${plugin.plugin_name}:${plugin.version}`;
}

export function ClusterPlugins({
  clusterId,
  clusterName,
  clusterEnvironment,
  compact = false,
  readOnly = false,
}: ClusterPluginsProps) {
  const t = useTranslations();
  const router = useRouter();
  const narrow = useDetailNarrow() || compact;

  const [plugins, setPlugins] = useState<InstalledPlugin[]>([]);
  const [isK8sCluster, setIsK8sCluster] = useState(false);
  const [loadedClusterMeta, setLoadedClusterMeta] = useState<{
    name?: string;
    environment?: string;
  }>({});
  const [loading, setLoading] = useState(true);
  const [hasLoaded, setHasLoaded] = useState(false);
  const [operating, setOperating] = useState(false);
  const [searchKeyword, setSearchKeyword] = useState('');
  const [statusFilter, setStatusFilter] = useState<'all' | 'partial'>('all');

  const [activeKey, setActiveKey] = useState<string | null>(null);
  const [drawerPlugin, setDrawerPlugin] = useState<InstalledPlugin | null>(
    null,
  );
  const flyOriginRef = useRef<HTMLElement | null>(null);

  const [selectedNames, setSelectedNames] = useState<Set<string>>(new Set());
  const [pendingUninstallNames, setPendingUninstallNames] = useState<string[]>(
    [],
  );
  const reqSeqRef = useRef(0);

  const loadPlugins = useCallback(async () => {
    const seq = ++reqSeqRef.current;
    setLoading(true);
    try {
      const data = await services.plugin.listInstalledPlugins(clusterId);
      try {
        const info = await services.cluster.getCluster(clusterId);
        if (seq === reqSeqRef.current) {
          setIsK8sCluster(isK8sInfra(info.infra_type));
          setLoadedClusterMeta({
            name: info.name,
            environment: info.environment,
          });
        }
      } catch {
        if (seq === reqSeqRef.current) {
          setIsK8sCluster(false);
        }
      }
      if (seq !== reqSeqRef.current) {
        return;
      }
      const list = data || [];
      setPlugins(list);
      const existingNames = new Set(
        list.filter((p) => !p.bundled).map((p) => p.plugin_name),
      );
      setSelectedNames((prev) => {
        const next = new Set<string>();
        prev.forEach((name) => {
          if (existingNames.has(name)) {
            next.add(name);
          }
        });
        return next;
      });
    } catch (error) {
      if (seq === reqSeqRef.current) {
        toast.error(
          error instanceof Error ? error.message : t('plugin.loadError'),
        );
      }
    } finally {
      if (seq === reqSeqRef.current) {
        setHasLoaded(true);
        setLoading(false);
      }
    }
  }, [clusterId, t]);

  useEffect(() => {
    void loadPlugins();
  }, [loadPlugins]);

  const partialCount = useMemo(
    () => plugins.filter((item) => item.status === 'partial').length,
    [plugins],
  );

  const filteredPlugins = useMemo(() => {
    const kw = searchKeyword.trim().toLowerCase();
    return plugins.filter((item) => {
      if (statusFilter === 'partial' && item.status !== 'partial') {
        return false;
      }
      if (!kw) {
        return true;
      }
      return (
        item.plugin_name.toLowerCase().includes(kw) ||
        (item.category || '').toLowerCase().includes(kw) ||
        (item.version || '').toLowerCase().includes(kw)
      );
    });
  }, [plugins, searchKeyword, statusFilter]);

  const activeIndex = useMemo(
    () =>
      activeKey
        ? filteredPlugins.findIndex((p) => getPluginKey(p) === activeKey)
        : -1,
    [activeKey, filteredPlugins],
  );
  const activePlugin = activeIndex >= 0 ? filteredPlugins[activeIndex] : null;

  useEffect(() => {
    if (activePlugin) {
      setDrawerPlugin(activePlugin);
    }
  }, [activePlugin]);

  const openPluginDetail = useCallback(
    (plugin: InstalledPlugin | null, origin?: HTMLElement | null) => {
      flyOriginRef.current = origin ?? null;
      if (!plugin) {
        setActiveKey(null);
        return;
      }
      setDrawerPlugin(plugin);
      setActiveKey(getPluginKey(plugin));
    },
    [],
  );

  const detailNav: DetailNav | undefined = useMemo(() => {
    if (activeIndex < 0 || filteredPlugins.length <= 1) {
      return undefined;
    }
    return {
      index: activeIndex,
      total: filteredPlugins.length,
      onPrev: () => {
        if (activeIndex > 0) {
          openPluginDetail(filteredPlugins[activeIndex - 1]);
        }
      },
      onNext: () => {
        if (activeIndex < filteredPlugins.length - 1) {
          openPluginDetail(filteredPlugins[activeIndex + 1]);
        }
      },
    };
  }, [activeIndex, filteredPlugins, openPluginDetail]);

  const selectablePlugins = useMemo(
    () => filteredPlugins.filter((p) => !p.bundled),
    [filteredPlugins],
  );
  const selectedInViewCount = useMemo(
    () =>
      selectablePlugins.filter((p) => selectedNames.has(p.plugin_name)).length,
    [selectablePlugins, selectedNames],
  );
  const headerCheckState: boolean | 'indeterminate' =
    selectablePlugins.length > 0 &&
    selectedInViewCount === selectablePlugins.length
      ? true
      : selectedInViewCount > 0
        ? 'indeterminate'
        : false;

  const toggleSelectAll = () => {
    setSelectedNames((prev) => {
      const next = new Set(prev);
      if (selectedInViewCount === selectablePlugins.length) {
        selectablePlugins.forEach((p) => next.delete(p.plugin_name));
      } else {
        selectablePlugins.forEach((p) => next.add(p.plugin_name));
      }
      return next;
    });
  };

  const toggleSelectOne = (pluginName: string) => {
    setSelectedNames((prev) => {
      const next = new Set(prev);
      if (next.has(pluginName)) {
        next.delete(pluginName);
      } else {
        next.add(pluginName);
      }
      return next;
    });
  };

  const hasActiveFilter = Boolean(searchKeyword.trim()) || statusFilter !== 'all';

  const handleConfirmUninstall = async () => {
    if (pendingUninstallNames.length === 0) {
      return;
    }
    const targets = [...pendingUninstallNames];
    setOperating(true);
    let succeeded = 0;
    let lastError = '';
    try {
      for (const name of targets) {
        try {
          await services.plugin.uninstallPlugin(clusterId, name);
          succeeded += 1;
        } catch (error) {
          lastError =
            error instanceof Error ? error.message : t('plugin.uninstallError');
        }
      }
      if (succeeded === targets.length) {
        toast.success(t('plugin.uninstallSuccess'));
      } else if (succeeded > 0) {
        toast.warning(`${succeeded}/${targets.length}: ${lastError}`);
      } else {
        toast.error(lastError || t('plugin.uninstallError'));
      }
      setSelectedNames((prev) => {
        const next = new Set(prev);
        targets.forEach((name) => next.delete(name));
        return next;
      });
      if (activePlugin && targets.includes(activePlugin.plugin_name)) {
        setActiveKey(null);
      }
      await loadPlugins();
    } finally {
      setOperating(false);
      setPendingUninstallNames([]);
    }
  };

  const goToPluginsPage = () => {
    router.push('/plugins');
  };

  const effectiveClusterName = clusterName ?? loadedClusterMeta.name;
  const effectiveClusterEnvironment =
    clusterEnvironment ?? loadedClusterMeta.environment;
  const isProd = isProduction({environment: effectiveClusterEnvironment});
  const displayClusterName = effectiveClusterName || `#${clusterId}`;

  const railOpen = activePlugin !== null;

  return (
    <div className='space-y-4'>
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <div className='flex flex-wrap items-center gap-2'>
          {isProd ? (
            <EnvironmentBadge environment={effectiveClusterEnvironment} />
          ) : null}
          <div className={layout.toolbarSearch}>
            <SearchField
              label={t('plugin.searchPlaceholder')}
              value={searchKeyword}
              onValueChange={setSearchKeyword}
              placeholder={t('plugin.searchPlaceholder')}
              clearLabel={t('common.clearFilters')}
            />
          </div>
          {partialCount > 0 ? (
            <SegmentedControl
              label={t('plugin.installedPlugins')}
              value={statusFilter}
              onValueChange={(v) => setStatusFilter(v as 'all' | 'partial')}
              options={[
                {value: 'all', label: t('config.filterAll')},
                {value: 'partial', label: t('plugin.partialInstalled')},
              ]}
            />
          ) : null}
          {hasLoaded ? (
            <span className='text-xs text-muted-foreground tabular-nums'>
              {filteredPlugins.length} / {plugins.length}
            </span>
          ) : null}
        </div>

        <div className='flex items-center gap-2'>
          <Button
            type='button'
            variant='secondary'
            size='sm'
            iconOnly
            onClick={() => void loadPlugins()}
            disabled={loading}
            aria-label={t('common.refresh')}
            title={t('common.refresh')}
          >
            <RefreshCw
              className={`size-3.5 ${loading ? 'animate-spin' : ''}`}
              aria-hidden
            />
          </Button>
          {!isK8sCluster && !readOnly ? (
            <Button type='button' size='sm' onClick={goToPluginsPage}>
              <Plus className='size-3.5' aria-hidden />
              {t('plugin.addPlugin')}
            </Button>
          ) : null}
        </div>
      </div>

      <div className={layout.split}>
        <div
            className={layout.listCol}
            data-mcols={isK8sCluster || readOnly ? 'cluster-plugins-k8s' : 'cluster-plugins'}
          >
          {isK8sCluster ? (
            <p className='mb-2 rounded-md border border-border/60 bg-muted/40 px-3 py-2 text-xs text-muted-foreground'>
              {t('cluster.k8s.immutablePluginHint')}
            </p>
          ) : null}
          <TableCard
            loading={loading}
            hasData={filteredPlugins.length > 0}
            skeletonColumns={5}
            skeletonRows={5}
            empty={
              hasActiveFilter ? (
                <EmptyState
                  icon={<Puzzle />}
                  title={t('plugin.noMatchingPlugins')}
                  description={t('plugin.noMatchingPluginsDesc')}
                  action={
                    <Button
                      type='button'
                      variant='secondary'
                      size='sm'
                      onClick={() => {
                        setSearchKeyword('');
                        setStatusFilter('all');
                      }}
                    >
                      {t('common.clearFilters')}
                    </Button>
                  }
                />
              ) : (
                <EmptyState
                  icon={<Puzzle />}
                  title={t('plugin.noInstalledPlugins')}
                  description={
                    !isK8sCluster && !readOnly ? t('plugin.browsePlugins') : ''
                  }
                  action={
                    !isK8sCluster && !readOnly ? (
                      <Button type='button' size='sm' onClick={goToPluginsPage}>
                        <Plus className='size-3.5' aria-hidden />
                        {t('plugin.browsePlugins')}
                      </Button>
                    ) : undefined
                  }
                />
              )
            }
          >
            <div className={layout.rowHead}>
              {!isK8sCluster && !readOnly ? (
                <div className='flex items-center'>
                  <Checkbox
                    checked={headerCheckState}
                    disabled={selectablePlugins.length === 0 || operating}
                    onCheckedChange={toggleSelectAll}
                    aria-label={t('config.filterAll')}
                  />
                </div>
              ) : null}
              <span>{t('plugin.name')}</span>
              <span>{t('plugin.category.label')}</span>
              <span>{t('plugin.version')}</span>
              <span>{t('plugin.installedAt')}</span>
              <span className='sr-only'>{t('plugin.actions')}</span>
            </div>

            <div className={cn(railOpen && layout.listDimmed)}>
              {filteredPlugins.map((plugin) => {
                const rowKey = getPluginKey(plugin);
                const isActive = activeKey === rowKey;
                const isSelected = selectedNames.has(plugin.plugin_name);
                const menuItems: DropdownItem[] = [
                  {
                    label: t('plugin.viewDetails'),
                    icon: <Eye className='size-3.5' aria-hidden />,
                    onSelect: () => openPluginDetail(plugin),
                  },
                  ...(!plugin.bundled && !isK8sCluster && !readOnly
                    ? [
                        {
                          label: t('plugin.uninstall'),
                          icon: <Trash2 className='size-3.5' aria-hidden />,
                          destructive: true,
                          disabled: operating,
                          onSelect: () =>
                            setPendingUninstallNames([plugin.plugin_name]),
                        },
                      ]
                    : []),
                ];

                return (
                  <div
                    key={rowKey}
                    role='row'
                    tabIndex={0}
                    data-testid={`cluster-plugin-row-${plugin.plugin_name}-${plugin.version}`}
                    className={cn(
                      layout.row,
                      'cursor-pointer',
                      isActive && layout.rowActive,
                    )}
                    onClick={(event) => {
                      const nameEl = event.currentTarget.querySelector<HTMLElement>(
                        '[data-detail-name]',
                      );
                      openPluginDetail(plugin, nameEl);
                    }}
                    onKeyDown={(event) => {
                      if (event.key === 'Enter' || event.key === ' ') {
                        event.preventDefault();
                        openPluginDetail(plugin);
                      }
                    }}
                  >
                    {!isK8sCluster && !readOnly ? (
                      <div
                        className='flex items-center'
                        onClick={(event) => event.stopPropagation()}
                      >
                        <Checkbox
                          checked={isSelected}
                          disabled={Boolean(plugin.bundled) || operating}
                          onCheckedChange={() =>
                            toggleSelectOne(plugin.plugin_name)
                          }
                          aria-label={plugin.plugin_name}
                          title={
                            plugin.bundled ? t('plugin.bundled') : undefined
                          }
                        />
                      </div>
                    ) : null}

                    <div className='flex min-w-0 items-center gap-1.5'>
                      <button
                        type='button'
                        data-detail-name
                        data-testid={`cluster-plugin-view-${plugin.plugin_name}-${plugin.version}`}
                        className='truncate text-left font-mono text-sm font-medium text-foreground hover:underline'
                        onClick={(event) => {
                          event.stopPropagation();
                          openPluginDetail(plugin, event.currentTarget);
                        }}
                      >
                        {plugin.plugin_name}
                      </button>
                      {plugin.bundled ? (
                        <NeutralChip
                          className='shrink-0'
                          data-testid={`cluster-plugin-bundled-${plugin.plugin_name}`}
                        >
                          {t('plugin.bundled')}
                        </NeutralChip>
                      ) : null}
                      {plugin.status === 'partial' ? (
                        <span
                          className='shrink-0'
                          title={`${t('plugin.partialInstallTip')} ${formatPluginNodeStatuses(plugin, t)}`}
                          data-testid={`cluster-plugin-partial-${plugin.plugin_name}`}
                        >
                          <SoftChip tone='rose'>
                            {t('plugin.partialInstalled')}
                          </SoftChip>
                        </span>
                      ) : null}
                    </div>

                    <div className='min-w-0'>
                      {plugin.category ? (
                        <NeutralChip>
                          {t(`plugin.category.${plugin.category}`)}
                        </NeutralChip>
                      ) : (
                        <span className='text-xs text-muted-foreground'>—</span>
                      )}
                    </div>

                    <span className='truncate font-mono text-xs tabular-nums text-foreground'>
                      {plugin.version || '—'}
                    </span>

                    <span className='truncate font-mono text-xs tabular-nums text-muted-foreground'>
                      {formatDateTimeMinuteTz(plugin.installed_at)}
                    </span>

                    <div
                      className='flex justify-end'
                      onClick={(event) => event.stopPropagation()}
                    >
                      <DropdownMenu
                        trigger={
                          <Button
                            type='button'
                            variant='ghost'
                            size='sm'
                            iconOnly
                            aria-label={t('plugin.actions')}
                          >
                            <MoreHorizontal
                              className='size-4'
                              aria-hidden
                            />
                          </Button>
                        }
                        items={menuItems}
                      />
                    </div>
                  </div>
                );
              })}
            </div>
          </TableCard>

          {selectedNames.size > 0 && !isK8sCluster && !readOnly ? (
            <div
              className={layout.batchBarWrap}
              data-testid='cluster-plugins-batch-bar'
            >
              <BatchBar
                selectedCount={selectedNames.size}
                busy={operating}
                onClear={() => setSelectedNames(new Set())}
              >
                <Button
                  type='button'
                  size='sm'
                  variant='danger'
                  disabled={operating}
                  onClick={() =>
                    setPendingUninstallNames(Array.from(selectedNames))
                  }
                >
                  <Trash2 className='size-3.5' aria-hidden />
                  {t('plugin.uninstall')}
                </Button>
              </BatchBar>
            </div>
          ) : null}
        </div>

        <DetailHost
          open={railOpen}
          hasContent={drawerPlugin !== null}
          onOpenChange={(open) => {
            if (!open) {
              flyOriginRef.current = null;
              setActiveKey(null);
            }
          }}
          narrow={narrow}
          title={drawerPlugin?.plugin_name ?? ''}
          nav={detailNav}
          flyOrigin={flyOriginRef}
        >
          {drawerPlugin ? (
            <InstalledPluginRailDetail
              plugin={drawerPlugin}
              operating={operating}
              onUninstall={
                !isK8sCluster && !readOnly
                  ? (name) => setPendingUninstallNames([name])
                  : undefined
              }
            />
          ) : null}
        </DetailHost>
      </div>

      <ConfirmDialog
        open={pendingUninstallNames.length > 0}
        onOpenChange={(open) => {
          if (!open && !operating) {
            setPendingUninstallNames([]);
          }
        }}
        title={
          isProd
            ? t('plugin.prodConfirmUninstallTitle')
            : t('plugin.uninstallPlugin')
        }
        description={
          isProd
            ? t('plugin.prodConfirmUninstallDesc', {
                cluster: displayClusterName,
                name: pendingUninstallNames.join(', '),
              })
            : t('plugin.uninstallConfirm', {
                name: pendingUninstallNames.join(', '),
              })
        }
        cancelLabel={t('common.cancel')}
        confirmLabel={t('plugin.uninstall')}
        confirmVariant='danger'
        loading={operating}
        dialogTestId='cluster-plugins-uninstall-confirm-dialog'
        confirmTestId='cluster-plugins-uninstall-confirm-submit'
        onConfirm={handleConfirmUninstall}
      >
        {isProd ? (
          <EnvironmentBadge environment={effectiveClusterEnvironment} />
        ) : null}
      </ConfirmDialog>
    </div>
  );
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

function splitDependencies(items: PluginDependency[]) {
  const attachedConnectors = dedupeStrings(
    items
      .filter((item) => item.target_dir === 'connectors')
      .map((item) => item.artifact_id),
  );
  const extraDependencies = items.filter(
    (item) => item.target_dir !== 'connectors',
  );
  return {attachedConnectors, extraDependencies};
}

function InstalledPluginRailDetail({
  plugin,
  operating,
  onUninstall,
}: {
  plugin: InstalledPlugin;
  operating: boolean;
  onUninstall?: (pluginName: string) => void;
}) {
  const t = useTranslations();

  const selectedProfiles = plugin.selected_profile_keys || [];
  const rawDependencies = plugin.dependencies || [];
  const metadataAttachedConnectors = plugin.attached_connectors || [];
  const {attachedConnectors: attachedConnectorsFromDeps, extraDependencies} =
    splitDependencies(rawDependencies);
  const attachedConnectors = dedupeStrings([
    ...metadataAttachedConnectors,
    ...attachedConnectorsFromDeps,
  ]);

  return (
    <div
      data-testid={`cluster-plugin-detail-dialog-${plugin.plugin_name}`}
      className='space-y-0 px-5 pb-6'
    >
      <div className='flex flex-wrap items-center justify-between gap-2 pb-4'>
        <div className='flex flex-wrap items-center gap-1.5'>
          <NeutralChip className='font-mono tabular-nums'>
            v{plugin.version}
          </NeutralChip>
          {plugin.category ? (
            <NeutralChip>{t(`plugin.category.${plugin.category}`)}</NeutralChip>
          ) : null}
          {plugin.bundled ? (
            <NeutralChip>{t('plugin.bundled')}</NeutralChip>
          ) : null}
          {plugin.status === 'partial' ? (
            <SoftChip tone='rose'>{t('plugin.partialInstalled')}</SoftChip>
          ) : null}
        </div>
        {!plugin.bundled && onUninstall ? (
          <Button
            type='button'
            variant='secondary'
            size='sm'
            disabled={operating}
            onClick={() => onUninstall(plugin.plugin_name)}
          >
            <Trash2 className='size-3.5 text-destructive' aria-hidden />
            {t('plugin.uninstall')}
          </Button>
        ) : null}
      </div>

      <dl className='grid grid-cols-1 gap-y-3 border-t-[0.5px] border-border/80 py-4 text-xs'>
        <div className='min-w-0 space-y-0.5'>
          <dt className='text-muted-foreground'>{t('plugin.installedAt')}</dt>
          <dd className='font-mono text-foreground tabular-nums'>
            {formatDateTimeTz(plugin.installed_at)}
          </dd>
        </div>
        <div className='min-w-0 space-y-0.5'>
          <dt className='text-muted-foreground'>{t('plugin.installPath')}</dt>
          <dd className='text-foreground'>
            <TruncatedText
              text={plugin.install_path}
              fallback='—'
              mode='path'
              mono
              copyable
            />
          </dd>
        </div>
      </dl>

      <section className='space-y-2 border-t-[0.5px] border-border/80 py-4'>
        <h4 className='flex items-center gap-1.5 text-xs font-semibold text-foreground'>
          <Layers3 className='size-3.5 text-muted-foreground' aria-hidden />
          {t('plugin.selectedProfiles')}
        </h4>
        {selectedProfiles.length === 0 ? (
          <p className='text-xs text-muted-foreground'>
            {t('plugin.noSelectedProfiles')}
          </p>
        ) : (
          <div className='flex flex-wrap gap-1.5'>
            {selectedProfiles.map((profileKey) => (
              <NeutralChip key={profileKey} className='font-mono'>
                {profileKey}
              </NeutralChip>
            ))}
          </div>
        )}
      </section>

      <section className='space-y-2 border-t-[0.5px] border-border/80 py-4'>
        <h4 className='flex items-center gap-1.5 text-xs font-semibold text-foreground'>
          <Package className='size-3.5 text-muted-foreground' aria-hidden />
          {t('plugin.attachedConnectors')}
        </h4>
        {attachedConnectors.length === 0 ? (
          <p className='text-xs text-muted-foreground'>
            {t('plugin.noAttachedConnectors')}
          </p>
        ) : (
          <div className='flex flex-wrap gap-1.5'>
            {attachedConnectors.map((artifactId) => (
              <NeutralChip key={artifactId} className='font-mono'>
                {artifactId}
              </NeutralChip>
            ))}
          </div>
        )}
      </section>

      <section className='space-y-2 border-t-[0.5px] border-border/80 pt-4'>
        <h4 className='text-xs font-semibold text-foreground'>
          {t('plugin.extraDependencies')}
        </h4>
        {extraDependencies.length === 0 ? (
          <p className='text-xs text-muted-foreground'>
            {t('plugin.noExtraDependencies')}
          </p>
        ) : (
          <ul className='divide-y-[0.5px] divide-border/70 text-xs'>
            {extraDependencies.map((dep, idx) => {
              const fileName = getDependencyFileName(dep);
              return (
                <li
                  key={`${dep.group_id}:${dep.artifact_id}:${dep.version}:${dep.target_dir}:${idx}`}
                  className='space-y-1 py-2.5 first:pt-0 last:pb-0'
                >
                  <div className='flex items-baseline justify-between gap-2'>
                    <span className='truncate font-mono font-medium text-foreground'>
                      {dep.artifact_id}
                    </span>
                    <span className='shrink-0 font-mono text-[11px] text-muted-foreground tabular-nums'>
                      {dep.version}
                    </span>
                  </div>
                  <TruncatedText
                    text={`${dep.group_id} · ${fileName}`}
                    mono
                    textClassName='text-[11px] text-muted-foreground'
                  />
                  <TruncatedText
                    text={dep.target_dir}
                    mode='path'
                    mono
                    textClassName='text-[11px] text-muted-foreground'
                  />
                </li>
              );
            })}
          </ul>
        )}
      </section>
    </div>
  );
}
