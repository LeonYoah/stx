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
import {useTranslations} from 'next-intl';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import {Badge} from '@/components/ui/badge';
import {Button} from '@/components/ui/button';
import {Checkbox} from '@/components/ui/checkbox';
import {Input} from '@/components/ui/input';
import {Tabs, TabsList, TabsTrigger} from '@/components/arc/tabs/tabs';
import {toast} from '@/lib/toast';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import {ArrowRight, Ban, BookOpen, FolderOpen, Layers3, Search} from 'lucide-react';
import {
  AnimatedDownloadIcon as Download,
  AnimatedExternalLinkIcon as ExternalLink,
  AnimatedPackageIcon as Package,
  AnimatedRefreshCwIcon as RefreshCw,
  AnimatedRotateCcwIcon as RotateCcw,
  AnimatedSparklesIcon as Sparkles,
} from '@/components/icons/animated';
import type {
  OfficialDependenciesResponse,
  Plugin,
  PluginDependency,
  PluginDependencyDisable,
} from '@/lib/services/plugin';
import {useLocale} from '@/lib/i18n';
import {PluginService} from '@/lib/services/plugin';
import {openSeaTunnelAskAi, isKapaAskAiAllowed} from '@/lib/services/kapa-ai';
import {PluginDependencyConfigSection} from './DependencyConfigDialog';
import {
  HELP_HINT_DELAY_MS,
} from '@/components/common/HelpHint';
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip';
import {getPluginDependencyStatusMeta} from './dependency-status';
import {
  generateConnectorDocUrls,
  getConnectorSemanticIcon,
} from './connector-quick-helper';
import {CopyButton} from '@/components/arc/copy-button/copy-button';
import {HelpPopover} from '@/components/common/layout/HelpPopover';
import {SegmentedPanelTransition} from '@/components/common/layout/SegmentedPanelTransition';

const PLUGIN_DETAIL_TAB_ORDER = ['overview', 'dependencies', 'custom'] as const;

interface PluginDetailDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  plugin: Plugin;
  seatunnelVersion?: string;
  pluginsDir?: string;
  selectedProfileKeys?: string[];
  onSelectedProfileKeysChange?: (keys: string[]) => void;
  onDownload?: (plugin: Plugin, profileKeys: string[]) => void;
  initialTab?: 'overview' | 'dependencies' | 'custom';
}

function supportsIsolatedDependency(version?: string): boolean {
  if (!version) {
    return false;
  }
  const parse = (input: string) =>
    input
      .split('.')
      .map((part) => Number.parseInt(part.split('-')[0] || '0', 10) || 0);
  const current = parse(version);
  const baseline = [2, 3, 12];
  for (let index = 0; index < baseline.length; index += 1) {
    const left = current[index] ?? 0;
    const right = baseline[index];
    if (left !== right) {
      return left > right;
    }
  }
  return true;
}

function dedupeStrings(values: string[]): string[] {
  return Array.from(new Set(values.filter(Boolean)));
}

function buildDependencyActionId(prefix: string, artifactId: string): string {
  return `${prefix}-${artifactId.replace(/[^a-z0-9]+/gi, '-').replace(/^-+|-+$/g, '')}`.toLowerCase();
}

export function PluginDetailDialog({
  open,
  onOpenChange,
  plugin,
  seatunnelVersion,
  pluginsDir,
  selectedProfileKeys = [],
  onSelectedProfileKeysChange,
  onDownload,
  initialTab = 'overview',
}: PluginDetailDialogProps) {
  const t = useTranslations();
  const {locale} = useLocale();

  const [officialDeps, setOfficialDeps] =
    useState<OfficialDependenciesResponse | null>(null);
  const [loadingOfficialDeps, setLoadingOfficialDeps] = useState(false);
  const [operatingDependencyKey, setOperatingDependencyKey] = useState<
    string | null
  >(null);
  const [activeTab, setActiveTab] = useState<
    'overview' | 'dependencies' | 'custom'
  >(initialTab);
  const [profileFilter, setProfileFilter] = useState('');
  const bodyScrollRef = useRef<HTMLDivElement | null>(null);
  const loadedOfficialDepsKeyRef = useRef<string | null>(null);

  const effectiveVersion = seatunnelVersion || plugin.version;
  const semanticIcon = getConnectorSemanticIcon(plugin.name, plugin.category);
  const IconComponent = semanticIcon.icon;
  const dependencyStatusMeta = getPluginDependencyStatusMeta(plugin, t);
  const useIsolatedDeps = supportsIsolatedDependency(effectiveVersion);
  const officialDepsKey = `${plugin?.name || ''}@${effectiveVersion || ''}`;

  const loadOfficialDeps = useCallback(async () => {
    if (!plugin?.name) {
      return;
    }
    const requestKey = `${plugin.name}@${seatunnelVersion || plugin.version || ''}`;
    const silentRefresh = loadedOfficialDepsKeyRef.current === requestKey;
    if (!silentRefresh) {
      setLoadingOfficialDeps(true);
    }
    try {
      const data = await PluginService.getOfficialDependencies(
        plugin.name,
        seatunnelVersion || plugin.version,
      );
      setOfficialDeps(data);
      loadedOfficialDepsKeyRef.current = requestKey;
    } catch (error) {
      console.error('Failed to load official dependencies:', error);
      setOfficialDeps(null);
      loadedOfficialDepsKeyRef.current = null;
    } finally {
      setLoadingOfficialDeps(false);
    }
  }, [plugin?.name, plugin?.version, seatunnelVersion]);

  useEffect(() => {
    if (!open || !plugin?.name) {
      return;
    }
    setActiveTab(initialTab);
    if (loadedOfficialDepsKeyRef.current !== officialDepsKey) {
      setOfficialDeps(null);
    }
    void loadOfficialDeps();
  }, [initialTab, loadOfficialDeps, officialDepsKey, open, plugin?.name]);

  const availableProfiles = useMemo(
    () => officialDeps?.profiles || [],
    [officialDeps?.profiles],
  );
  const hasMultiProfiles = availableProfiles.length > 1;

  const filteredProfiles = useMemo(() => {
    const q = profileFilter.trim().toLowerCase();
    if (!q) {
      return availableProfiles;
    }
    return availableProfiles.filter(
      (p) =>
        (p.profile_name || '').toLowerCase().includes(q) ||
        (p.profile_key || '').toLowerCase().includes(q),
    );
  }, [availableProfiles, profileFilter]);

  const effectiveDependencies = useMemo(() => {
    if (!officialDeps) {
      return [];
    }
    if (!hasMultiProfiles) {
      return officialDeps.effective_dependencies || [];
    }
    if (selectedProfileKeys.length === 0) {
      return [];
    }
    const selected = new Set(selectedProfileKeys);
    const merged = new Map<string, PluginDependency>();
    availableProfiles.forEach((profile) => {
      if (!selected.has(profile.profile_key)) {
        return;
      }
      (profile.items || []).forEach((item) => {
        if (item.disabled) {
          return;
        }
        const key = `${item.group_id}:${item.artifact_id}:${item.version}:${item.target_dir}`;
        if (!merged.has(key)) {
          merged.set(key, {
            group_id: item.group_id,
            artifact_id: item.artifact_id,
            version: item.version,
            target_dir: item.target_dir,
            source_type: 'official',
          });
        }
      });
    });
    return Array.from(merged.values());
  }, [availableProfiles, hasMultiProfiles, officialDeps, selectedProfileKeys]);

  const disabledDependencies = useMemo(
    () => officialDeps?.disabled_dependencies || [],
    [officialDeps?.disabled_dependencies],
  );

  const dependencyTargetDirs = useMemo(
    () =>
      dedupeStrings(
        effectiveDependencies
          .filter((item) => item.target_dir !== 'connectors')
          .map((item) => item.target_dir),
      ),
    [effectiveDependencies],
  );

  const handleToggleProfile = (profileKey: string, checked: boolean) => {
    const next = new Set(selectedProfileKeys);
    if (checked) {
      next.add(profileKey);
    } else {
      next.delete(profileKey);
    }
    onSelectedProfileKeysChange?.(Array.from(next).sort());
  };

  const handleSelectAllProfiles = () => {
    onSelectedProfileKeysChange?.(
      availableProfiles.map((p) => p.profile_key).sort(),
    );
  };

  const handleClearAllProfiles = () => {
    onSelectedProfileKeysChange?.([]);
  };

  const handleDisableOfficialDependency = async (dep: PluginDependency) => {
    const actionKey = `${dep.group_id}:${dep.artifact_id}:${dep.version}:${dep.target_dir}:disable`;
    setOperatingDependencyKey(actionKey);
    try {
      await PluginService.disableOfficialDependency(plugin.name, {
        seatunnel_version: effectiveVersion,
        group_id: dep.group_id,
        artifact_id: dep.artifact_id,
        version: dep.version,
        target_dir: dep.target_dir,
      });
      toast.success(t('plugin.disableOfficialDependencySuccess'));
      await loadOfficialDeps();
    } catch (error) {
      const errorMsg =
        error instanceof Error
          ? error.message
          : t('plugin.disableOfficialDependencyFailed');
      toast.error(errorMsg);
    } finally {
      setOperatingDependencyKey(null);
    }
  };

  const handleEnableOfficialDependency = async (
    item: PluginDependencyDisable,
  ) => {
    const actionKey = `${item.id}:enable`;
    setOperatingDependencyKey(actionKey);
    try {
      await PluginService.enableOfficialDependency(plugin.name, item.id);
      toast.success(t('plugin.enableOfficialDependencySuccess'));
      await loadOfficialDeps();
    } catch (error) {
      const errorMsg =
        error instanceof Error
          ? error.message
          : t('plugin.enableOfficialDependencyFailed');
      toast.error(errorMsg);
    } finally {
      setOperatingDependencyKey(null);
    }
  };

  const handleOpenAskAi = async () => {
    const connectorName = plugin.display_name || plugin.name;
    const initialQuery = t('plugin.askAiQuestionTemplate', {
      connector: connectorName,
      version: effectiveVersion || plugin.version || '',
    });
    const success = await openSeaTunnelAskAi(initialQuery);
    if (!success) {
      toast.error(t('plugin.askAiUnavailable'), {
        description: t('plugin.askAiUnavailableDesc'),
      });
    }
  };

  const askAiAllowed = isKapaAskAiAllowed();

  const docUrls = useMemo(
    () =>
      generateConnectorDocUrls(
        plugin.name,
        effectiveVersion,
        locale,
        plugin.category,
      ),
    [effectiveVersion, locale, plugin.category, plugin.name],
  );

  const mavenCoordText = `${plugin.group_id}:${plugin.artifact_id}:${plugin.version}`;
  const mavenXmlText = `<dependency>\n  <groupId>${plugin.group_id}</groupId>\n  <artifactId>${plugin.artifact_id}</artifactId>\n  <version>${plugin.version}</version>\n</dependency>`;

  const downloadDisabled = hasMultiProfiles && selectedProfileKeys.length === 0;

  const shouldRenderOverview = activeTab === 'overview';
  const shouldRenderDependencies = activeTab === 'dependencies';
  const shouldRenderCustom = activeTab === 'custom';

  const handleTabChange = useCallback((val: string) => {
    setActiveTab(val as 'overview' | 'dependencies' | 'custom');
  }, []);

  useEffect(() => {
    const node = bodyScrollRef.current;
    if (node) {
      node.scrollTop = 0;
    }
  }, [activeTab]);

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        data-testid={`plugin-detail-dialog-${plugin.name}`}
        overlayClassName='z-[60]'
        className='arc-compact z-[60] flex h-[min(85vh,720px)] max-h-[min(85vh,720px)] w-[94vw] max-w-[94vw] flex-col gap-0 overflow-hidden p-0 sm:max-w-[760px] lg:max-w-[820px]'
      >
        <DialogHeader className='px-6 pt-5 pb-4 border-b-[0.5px] border-border/80 shrink-0 bg-muted/10'>
          <div className='flex items-start justify-between gap-4'>
            <div className='flex items-center gap-3.5 min-w-0'>
              <div
                className={`p-2.5 rounded-lg shrink-0 flex items-center justify-center w-11 h-11 ${semanticIcon.bgColor} ${semanticIcon.textColor}`}
              >
                {semanticIcon.iconUrl ? (
                  <img
                    src={semanticIcon.iconUrl}
                    alt={plugin.display_name || plugin.name}
                    className='h-6 w-6 object-contain'
                    onError={(e) => {
                      (e.target as HTMLElement).style.display = 'none';
                      const fallback = (e.target as HTMLElement)
                        .nextElementSibling;
                      if (fallback) {
                        (fallback as HTMLElement).style.display = 'block';
                      }
                    }}
                  />
                ) : null}
                <IconComponent
                  className={`h-6 w-6 ${semanticIcon.iconUrl ? 'hidden' : ''}`}
                />
              </div>
              <div className='min-w-0'>
                <div className='flex items-center gap-2 flex-wrap'>
                  <DialogTitle className='text-lg sm:text-xl font-bold truncate'>
                    {plugin.display_name || plugin.name}
                  </DialogTitle>
                  <Badge
                    variant='outline'
                    className={`${semanticIcon.bgColor} ${semanticIcon.textColor}`}
                  >
                    {t(`plugin.category.${plugin.category}`)}
                  </Badge>
                  {semanticIcon.tagLabel && (
                    <Badge variant='secondary' className='text-xs'>
                      {semanticIcon.tagLabel}
                    </Badge>
                  )}
                  <Badge variant='secondary' className='font-mono text-xs'>
                    v{effectiveVersion}
                  </Badge>
                  {dependencyStatusMeta && (
                    <Badge
                      variant='outline'
                      className={`text-xs ${dependencyStatusMeta.className}`}
                    >
                      {dependencyStatusMeta.label}
                    </Badge>
                  )}
                </div>
                <DialogDescription className='text-xs text-muted-foreground mt-1 font-mono truncate'>
                  {plugin.name}
                </DialogDescription>
              </div>
            </div>

            <div className='flex items-center gap-2 shrink-0 pr-8'>
              {(docUrls.sourceDocUrl || docUrls.sinkDocUrl) && (
                <Button
                  variant='outline'
                  size='sm'
                  className='h-7 text-xs hidden sm:inline-flex'
                  asChild
                >
                  <a
                    href={docUrls.sourceDocUrl || docUrls.sinkDocUrl}
                    target='_blank'
                    rel='noopener noreferrer'
                  >
                    <ExternalLink className='h-3.5 w-3.5 mr-1 text-primary' />
                    {t('plugin.officialDoc')}
                  </a>
                </Button>
              )}
            </div>
          </div>
        </DialogHeader>

        <div className='flex shrink-0 items-center justify-between gap-2 border-b-[0.5px] border-border/80 bg-muted/15 px-6 py-2.5'>
          <Tabs value={activeTab} onValueChange={handleTabChange}>
            <TabsList>
              <TabsTrigger
                value='overview'
                data-testid='plugin-detail-tab-overview'
              >
                {t('plugin.tabOverview')}
              </TabsTrigger>
              <TabsTrigger
                value='dependencies'
                data-testid='plugin-detail-tab-dependencies'
              >
                <span className='inline-flex items-center gap-1'>
                  {t('plugin.tabDependencies')}
                  {effectiveDependencies.length > 0 && (
                    <span className='rounded-full bg-primary/10 px-1.5 py-0.2 text-[10px] font-semibold text-primary tabular-nums'>
                      {effectiveDependencies.length}
                    </span>
                  )}
                </span>
              </TabsTrigger>
              <TabsTrigger
                value='custom'
                data-testid='plugin-detail-tab-custom'
              >
                {t('plugin.tabCustom')}
              </TabsTrigger>
            </TabsList>
          </Tabs>
        </div>

        <div
          ref={bodyScrollRef}
          data-testid='plugin-detail-body-scroll'
          className='min-h-0 flex-1 overflow-y-auto overflow-x-clip'
        >
          <div className='min-h-full px-6 py-5'>
            <SegmentedPanelTransition
              activeKey={activeTab}
              order={PLUGIN_DETAIL_TAB_ORDER}
              className='min-h-full flex flex-col'
              panelClassName='min-h-full flex flex-col'
            >
            {shouldRenderOverview && (
              <div
                data-testid='plugin-detail-overview-panel'
                className='flex min-h-full flex-col justify-start'
              >
                <div className='space-y-1.5 pb-5'>
                  <h4 className='text-sm font-semibold flex items-center gap-2'>
                    <Package className='h-4 w-4 text-primary' />
                    {plugin.display_name || plugin.name}
                  </h4>
                  <p className='text-sm text-muted-foreground leading-relaxed'>
                    {plugin.description || t('plugin.noDescription')}
                  </p>
                </div>

                <div className='space-y-2.5 border-t-[0.5px] border-border/80 py-5'>
                  <div className='flex items-center justify-between gap-2 flex-wrap'>
                    <span className='text-xs font-medium flex items-center gap-1.5 text-muted-foreground'>
                      <Package className='h-3.5 w-3.5' />
                      {t('plugin.mavenCoordinates')}
                    </span>
                    <div className='flex items-center gap-1.5'>
                      <CopyButton
                        value={mavenCoordText}
                        label={t('plugin.copyCoordinates')}
                        variant='plain'
                        className='h-6 text-xs px-2'
                      />
                      <CopyButton
                        value={mavenXmlText}
                        label={t('plugin.copyXml')}
                        variant='plain'
                        className='h-6 text-xs px-2'
                      />
                    </div>
                  </div>
                  <div className='flex items-center gap-2 overflow-x-auto rounded-md bg-muted/50 px-3 py-2 font-mono text-xs whitespace-nowrap scrollbar-none'>
                    <span className='text-muted-foreground select-none shrink-0'>Maven</span>
                    <span className='text-muted-foreground/40 select-none shrink-0'>|</span>
                    <span className='text-muted-foreground select-none shrink-0'>groupId:</span>
                    <span className='text-primary font-medium select-all'>{plugin.group_id}</span>
                    <span className='text-muted-foreground/40 select-none shrink-0'>|</span>
                    <span className='text-muted-foreground select-none shrink-0'>artifactId:</span>
                    <span className='font-medium text-foreground select-all'>{plugin.artifact_id}</span>
                    <span className='text-muted-foreground/40 select-none shrink-0'>|</span>
                    <span className='text-muted-foreground select-none shrink-0'>version:</span>
                    <span className='text-muted-foreground font-medium select-all'>{plugin.version}</span>
                  </div>
                </div>

                <div className='space-y-3 border-t-[0.5px] border-border/80 py-5'>
                  <h4 className='text-sm font-semibold flex items-center gap-2'>
                    <BookOpen className='h-4 w-4 text-primary' />
                    {t('plugin.officialDocGuide')}
                  </h4>

                  <div className='flex items-center gap-2.5 flex-wrap pt-0.5'>
                    {docUrls.sourceDocUrl && (
                      <Button
                        variant='outline'
                        size='sm'
                        className='h-8 text-xs font-medium'
                        asChild
                      >
                        <a
                          href={docUrls.sourceDocUrl}
                          target='_blank'
                          rel='noopener noreferrer'
                        >
                          <ExternalLink className='h-3.5 w-3.5 mr-1.5 text-primary' />
                          {t('plugin.sourceDoc')}
                        </a>
                      </Button>
                    )}
                    {docUrls.sinkDocUrl && (
                      <Button
                        variant='outline'
                        size='sm'
                        className='h-8 text-xs font-medium'
                        asChild
                      >
                        <a
                          href={docUrls.sinkDocUrl}
                          target='_blank'
                          rel='noopener noreferrer'
                        >
                          <ExternalLink className='h-3.5 w-3.5 mr-1.5 text-primary' />
                          {t('plugin.sinkDoc')}
                        </a>
                      </Button>
                    )}
                    {askAiAllowed && (
                      <Button
                        variant='outline'
                        size='sm'
                        className='h-8 text-xs font-medium'
                        onClick={handleOpenAskAi}
                        data-testid='plugin-ask-ai-btn'
                      >
                        <Sparkles className='h-3.5 w-3.5 mr-1.5 text-primary' />
                        {t('plugin.askAi')}
                      </Button>
                    )}
                  </div>
                </div>

                {effectiveDependencies.length > 0 && (
                  <div className='flex items-center justify-between gap-3 border-t-[0.5px] border-border/80 py-4 text-xs'>
                    <div className='flex items-center gap-2 text-foreground min-w-0'>
                      <Layers3 className='h-4 w-4 text-primary shrink-0' />
                      <span className='font-medium'>
                        {t('plugin.officialDependencies')}
                      </span>
                      <Badge
                        variant='secondary'
                        className='text-[10px]'
                        data-testid='plugin-dependency-snapshot-count'
                      >
                        {t('plugin.dependencySnapshotBadge', {
                          count: effectiveDependencies.length,
                        })}
                      </Badge>
                    </div>
                    <Button
                      variant='ghost'
                      size='sm'
                      className='h-7 text-xs font-medium text-primary hover:text-primary hover:bg-primary/10 shrink-0 gap-1 px-2'
                      onClick={() => handleTabChange('dependencies')}
                    >
                      {t('plugin.viewDependencyDetails')}
                      <ArrowRight className='h-3.5 w-3.5' />
                    </Button>
                  </div>
                )}

                <div className='space-y-2 border-t-[0.5px] border-border/80 pt-5'>
                  <div className='flex items-center gap-2'>
                    <h5 className='text-xs font-medium text-muted-foreground flex items-center gap-1.5'>
                      <FolderOpen className='h-3.5 w-3.5' />
                      {t('plugin.installPath')}
                    </h5>
                    {useIsolatedDeps ? (
                      <HelpPopover
                        label={t('plugin.installPath')}
                        content={t('plugin.installPathIsolatedDesc')}
                        data-testid='plugin-install-path-hint'
                      />
                    ) : null}
                  </div>
                  <div className='text-xs space-y-1.5'>
                    <div className='flex items-center gap-2'>
                      <Badge variant='outline' className='text-[10px]'>
                        {t('plugin.connectorPath')}
                      </Badge>
                      <code className='text-xs bg-muted px-2 py-0.5 rounded font-mono'>
                        connectors/
                      </code>
                    </div>
                    {useIsolatedDeps ? null : (
                      <p className='text-xs text-muted-foreground mt-1'>
                        {t('plugin.installPathLegacyDesc')}
                      </p>
                    )}
                  </div>
                </div>
              </div>
            )}

            {shouldRenderDependencies && (
              <div
                className='space-y-0'
                data-testid='plugin-official-dependencies'
              >
                <h4 className='flex items-center gap-2 pb-4 text-sm font-semibold'>
                  <Layers3 className='h-4 w-4 text-primary' />
                  {t('plugin.officialDependencies')}
                </h4>

                {loadingOfficialDeps ? (
                  <div className='border-t-[0.5px] border-border/80 py-10 text-center text-sm text-muted-foreground'>
                    <RefreshCw className='h-4 w-4 animate-spin inline mr-2' />
                    {t('common.loading')}
                  </div>
                ) : !officialDeps ? (
                  <div className='border-t-[0.5px] border-border/80 py-8 text-center text-sm text-muted-foreground'>
                    {t('plugin.officialDependenciesUnavailable')}
                  </div>
                ) : (
                  <div>
                    {hasMultiProfiles && (
                      <div className='space-y-3 border-t-[0.5px] border-border/80 py-5'>
                        <div className='flex items-center justify-between gap-2 flex-wrap'>
                          <div className='text-sm font-medium'>
                            {t('plugin.profileSelection')}
                          </div>
                          <div className='flex items-center gap-2'>
                            <Button
                              variant='ghost'
                              size='sm'
                              className='h-6 text-xs px-2'
                              onClick={handleSelectAllProfiles}
                            >
                              {t('plugin.selectAllProfiles')}
                            </Button>
                            <Button
                              variant='ghost'
                              size='sm'
                              className='h-6 text-xs px-2 text-muted-foreground'
                              onClick={handleClearAllProfiles}
                            >
                              {t('plugin.clearAllProfiles')}
                            </Button>
                          </div>
                        </div>

                        {availableProfiles.length > 5 && (
                          <div className='relative'>
                            <Search className='absolute left-2.5 top-2.5 h-3.5 w-3.5 text-muted-foreground' />
                            <Input
                              placeholder={t('plugin.profileFilterPlaceholder')}
                              value={profileFilter}
                              onChange={(e) => setProfileFilter(e.target.value)}
                              className='h-8 pl-8 text-xs bg-background'
                            />
                          </div>
                        )}

                        <div className='grid grid-cols-1 sm:grid-cols-2 gap-2 max-h-[220px] overflow-y-auto pr-1'>
                          {filteredProfiles.length === 0 ? (
                            <div className='col-span-2 text-xs text-muted-foreground text-center py-3'>
                              {t('plugin.noMatchingProfiles')}
                            </div>
                          ) : (
                            filteredProfiles.map((profile) => {
                              const itemCount = (profile.items || []).length;
                              const isChecked = selectedProfileKeys.includes(
                                profile.profile_key,
                              );
                              return (
                                <label
                                  key={profile.id}
                                  data-testid={`plugin-profile-${profile.profile_key}`}
                                  className={`flex items-start gap-2.5 rounded-md border-[0.5px] px-3 py-2 cursor-pointer transition-colors ${
                                    isChecked
                                      ? 'bg-primary/8 border-primary/35'
                                      : 'border-transparent bg-muted/40 hover:bg-muted/70'
                                  }`}
                                >
                                  <Checkbox
                                    checked={isChecked}
                                    onCheckedChange={(checked) =>
                                      handleToggleProfile(
                                        profile.profile_key,
                                        checked === true,
                                      )
                                    }
                                    className='mt-0.5'
                                  />
                                  <div className='flex min-w-0 flex-1 flex-col'>
                                    <span className='text-xs font-medium'>
                                      {profile.profile_name ||
                                        profile.profile_key}
                                    </span>
                                    <span className='text-[11px] text-muted-foreground mt-0.5'>
                                      {itemCount > 0
                                        ? t('plugin.profileDependencyCount', {
                                            count: itemCount,
                                          })
                                        : t('plugin.noExtraDependencies')}
                                    </span>
                                  </div>
                                </label>
                              );
                            })
                          )}
                        </div>
                      </div>
                    )}

                    {effectiveDependencies.length > 0 ? (
                      <div
                        className='space-y-3 border-t-[0.5px] border-border/80 py-5'
                        data-testid='plugin-active-official-dependencies'
                      >
                        <div className='flex items-center justify-between gap-2 flex-wrap'>
                          <h5 className='text-sm font-medium'>
                            {t('plugin.activeOfficialDependencies')} (
                            {effectiveDependencies.length})
                          </h5>
                          {dependencyTargetDirs.length > 0 && (
                            <div className='flex flex-wrap justify-end gap-1.5'>
                              {dependencyTargetDirs.map((targetDir) => (
                                <Badge
                                  key={targetDir}
                                  variant='outline'
                                  className='max-w-[260px] whitespace-normal break-all text-[10px]'
                                >
                                  {targetDir}
                                </Badge>
                              ))}
                            </div>
                          )}
                        </div>

                        <div className='overflow-x-auto'>
                          <Table className='min-w-[760px] [&_tr]:border-b-[0.5px] [&_tr]:border-border/70'>
                            <TableHeader>
                              <TableRow>
                                <TableHead className='w-[110px]'>
                                  {t('plugin.dependencyType')}
                                </TableHead>
                                <TableHead>{t('plugin.groupId')}</TableHead>
                                <TableHead>{t('plugin.artifactId')}</TableHead>
                                <TableHead className='w-[100px]'>
                                  {t('plugin.version')}
                                </TableHead>
                                <TableHead>{t('plugin.targetDir')}</TableHead>
                                <TableHead className='w-[80px] text-right'>
                                  {t('common.actions')}
                                </TableHead>
                              </TableRow>
                            </TableHeader>
                            <TableBody>
                              {effectiveDependencies.map((dep) => {
                                const isConnector =
                                  dep.target_dir === 'connectors';
                                const actionKey = `${dep.group_id}:${dep.artifact_id}:${dep.version}:${dep.target_dir}:disable`;
                                const busy =
                                  operatingDependencyKey === actionKey;
                                return (
                                  <TableRow
                                    key={`${dep.group_id}:${dep.artifact_id}:${dep.version}:${dep.target_dir}`}
                                  >
                                    <TableCell>
                                      <Badge
                                        variant={
                                          isConnector ? 'secondary' : 'outline'
                                        }
                                        className='text-[10px] whitespace-nowrap'
                                      >
                                        {isConnector
                                          ? t('plugin.typeConnector')
                                          : t('plugin.typeDriver')}
                                      </Badge>
                                    </TableCell>
                                    <TableCell className='font-mono text-xs whitespace-nowrap'>
                                      {dep.group_id}
                                    </TableCell>
                                    <TableCell className='font-mono text-xs whitespace-nowrap font-medium'>
                                      {dep.artifact_id}
                                    </TableCell>
                                    <TableCell className='font-mono text-xs whitespace-nowrap'>
                                      {dep.version}
                                    </TableCell>
                                    <TableCell className='text-xs'>
                                      <code className='bg-muted px-1.5 py-0.5 rounded text-[11px] font-mono break-all'>
                                        {dep.target_dir}
                                      </code>
                                    </TableCell>
                                    <TableCell className='text-right'>
                                      <Tooltip delayDuration={HELP_HINT_DELAY_MS}>
                                        <TooltipTrigger asChild>
                                          <Button
                                            variant='ghost'
                                            size='sm'
                                            aria-label={`${t('plugin.disable')} ${dep.artifact_id}`}
                                            data-testid={buildDependencyActionId(
                                              'plugin-disable-official',
                                              dep.artifact_id,
                                            )}
                                            className='text-amber-600 hover:text-amber-700 h-7 w-7 p-0'
                                            disabled={busy}
                                            onClick={() =>
                                              handleDisableOfficialDependency(dep)
                                            }
                                          >
                                            {busy ? (
                                              <RefreshCw className='h-3.5 w-3.5 animate-spin' />
                                            ) : (
                                              <Ban className='h-3.5 w-3.5' />
                                            )}
                                          </Button>
                                        </TooltipTrigger>
                                        <TooltipContent className='max-w-xs text-xs leading-relaxed'>
                                          {t('plugin.disableWithReason', {
                                            desc: t(
                                              'plugin.activeOfficialDependenciesDesc',
                                            ),
                                          })}
                                        </TooltipContent>
                                      </Tooltip>
                                    </TableCell>
                                  </TableRow>
                                );
                              })}
                            </TableBody>
                          </Table>
                        </div>
                      </div>
                    ) : officialDeps.dependency_status === 'not_required' ? (
                      <div className='border-t-[0.5px] border-border/80 py-8 text-center text-sm text-muted-foreground'>
                        {t('plugin.officialDependenciesNotRequired')}
                      </div>
                    ) : hasMultiProfiles && selectedProfileKeys.length === 0 ? (
                      <div className='border-t-[0.5px] border-border/80 py-8 text-center text-sm text-muted-foreground'>
                        {t('plugin.selectProfilesToPreview')}
                      </div>
                    ) : (
                      <div className='border-t-[0.5px] border-border/80 py-8 text-center text-sm text-muted-foreground'>
                        {t('plugin.officialDependenciesUnknown')}
                      </div>
                    )}

                    {disabledDependencies.length > 0 && (
                      <div
                        className='space-y-3 border-t-[0.5px] border-border/80 pt-5'
                        data-testid='plugin-disabled-official-dependencies'
                      >
                        <div>
                          <h5 className='text-sm font-medium text-muted-foreground'>
                            {t('plugin.disabledOfficialDependencies')} (
                            {disabledDependencies.length})
                          </h5>
                          <p className='mt-0.5 text-xs text-muted-foreground'>
                            {t('plugin.disabledOfficialDependenciesDesc')}
                          </p>
                        </div>
                        <div className='overflow-x-auto'>
                          <Table className='min-w-[760px] [&_tr]:border-b-[0.5px] [&_tr]:border-border/70'>
                            <TableHeader>
                              <TableRow>
                                <TableHead>{t('plugin.groupId')}</TableHead>
                                <TableHead>{t('plugin.artifactId')}</TableHead>
                                <TableHead className='w-[100px]'>
                                  {t('plugin.version')}
                                </TableHead>
                                <TableHead>{t('plugin.targetDir')}</TableHead>
                                <TableHead className='w-[80px] text-right'>
                                  {t('common.actions')}
                                </TableHead>
                              </TableRow>
                            </TableHeader>
                            <TableBody>
                              {disabledDependencies.map((item) => {
                                const actionKey = `${item.id}:enable`;
                                const busy =
                                  operatingDependencyKey === actionKey;
                                return (
                                  <TableRow key={item.id}>
                                    <TableCell className='font-mono text-xs text-muted-foreground whitespace-nowrap'>
                                      {item.group_id}
                                    </TableCell>
                                    <TableCell className='font-mono text-xs text-muted-foreground whitespace-nowrap line-through'>
                                      {item.artifact_id}
                                    </TableCell>
                                    <TableCell className='font-mono text-xs text-muted-foreground whitespace-nowrap'>
                                      {item.version}
                                    </TableCell>
                                    <TableCell className='text-xs'>
                                      <code className='bg-muted px-1.5 py-0.5 rounded text-[11px] font-mono break-all opacity-70'>
                                        {item.target_dir}
                                      </code>
                                    </TableCell>
                                    <TableCell className='text-right'>
                                      <Button
                                        variant='ghost'
                                        size='sm'
                                        aria-label={`${t('plugin.enable')} ${item.artifact_id}`}
                                        data-testid={buildDependencyActionId(
                                          'plugin-enable-official',
                                          item.artifact_id,
                                        )}
                                        className='text-emerald-600 hover:text-emerald-700 h-7 w-7 p-0'
                                        disabled={busy}
                                        onClick={() =>
                                          handleEnableOfficialDependency(item)
                                        }
                                      >
                                        {busy ? (
                                          <RefreshCw className='h-3.5 w-3.5 animate-spin' />
                                        ) : (
                                          <RotateCcw className='h-3.5 w-3.5' />
                                        )}
                                      </Button>
                                    </TableCell>
                                  </TableRow>
                                );
                              })}
                            </TableBody>
                          </Table>
                        </div>
                      </div>
                    )}
                  </div>
                )}
              </div>
            )}

            {shouldRenderCustom && (
              <PluginDependencyConfigSection
                pluginName={plugin.name}
                seatunnelVersion={effectiveVersion}
                pluginsDir={pluginsDir}
                compact
                onChanged={loadOfficialDeps}
              />
            )}
            </SegmentedPanelTransition>
          </div>
        </div>

        {onDownload && (
          <div className='px-6 py-3.5 border-t-[0.5px] border-border/80 bg-muted/10 shrink-0 flex items-center justify-between gap-3'>
            <div className='text-xs text-muted-foreground'>
              {downloadDisabled && t('plugin.selectScenarioFirst')}
            </div>
            <Button
              onClick={() => onDownload(plugin, selectedProfileKeys)}
              disabled={downloadDisabled}
              className='gap-2'
            >
              <Download className='h-4 w-4' />
              {t('plugin.download')}
            </Button>
          </div>
        )}
      </DialogContent>
    </Dialog>
  );
}
