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

import { useState, useEffect, useCallback } from 'react';
import { useTranslations } from 'next-intl';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/arc/tabs/tabs';
import { EmptyState } from '@/components/arc/empty-state/empty-state';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import { Separator } from '@/components/ui/separator';
import { Badge } from '@/components/ui/badge';
import { toast } from '@/lib/toast';
import {Check, TriangleAlert} from 'lucide-react';
import {
  AnimatedFileTextIcon as FileText,
  AnimatedRefreshCwIcon as RefreshCw,
  AnimatedServerIcon as Server,
} from '@/components/icons/animated';
import {
  ConfirmDialog,
  WorkspaceHeader,
} from '@/components/common/layout';
import { EnvironmentBadge } from '@/components/common/cluster/ClusterEnvironment';
import { isProduction } from '@/components/common/sync/environment';
import { motion } from 'motion/react';
import services from '@/lib/services';
import type { ConfigInfo, ConfigVersionInfo } from '@/lib/services/config';
import { ConfigType, ConfigTypeNames } from '@/lib/services/config';
import { ConfigEditor } from './ConfigEditor';
import { ConfigVersionHistory } from './ConfigVersionHistory';

interface ConfigMainProps {
  clusterId: number;
  clusterName?: string;
  clusterEnvironment?: string;
}

type PendingProdAction =
  | { kind: 'save'; config: ConfigInfo; comment?: string }
  | { kind: 'promote'; config: ConfigInfo }
  | { kind: 'sync'; config: ConfigInfo }
  | { kind: 'rollback'; config: ConfigInfo; version: number };

type PendingSwitchAction =
  | { kind: 'type'; type: ConfigType }
  | { kind: 'tab'; tab: 'template' | 'nodes' };

export function ConfigMain({ clusterId, clusterName, clusterEnvironment }: ConfigMainProps) {
  const t = useTranslations();
  const isProd = isProduction({ environment: clusterEnvironment });
  const displayClusterName = clusterName || `#${clusterId}`;

  const [configs, setConfigs] = useState<ConfigInfo[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const [selectedConfigType, setSelectedConfigType] = useState<ConfigType>(ConfigType.SEATUNNEL);
  const [selectedConfig, setSelectedConfig] = useState<ConfigInfo | null>(null);
  const [activeTab, setActiveTab] = useState<'template' | 'nodes'>('template');

  const [isEditing, setIsEditing] = useState(false);
  const [editContent, setEditContent] = useState('');

  const [versions, setVersions] = useState<ConfigVersionInfo[]>([]);
  const [showVersions, setShowVersions] = useState(false);
  const [pendingProdAction, setPendingProdAction] = useState<PendingProdAction | null>(null);
  const [prodActionRunning, setProdActionRunning] = useState(false);
  const [pendingSwitch, setPendingSwitch] = useState<PendingSwitchAction | null>(null);

  const loadConfigs = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const result = await services.config.getClusterConfigs(clusterId);
      setConfigs(result || []);
    } catch (err) {
      const errorMsg = err instanceof Error ? err.message : t('config.loadError');
      setError(errorMsg);
      toast.error(errorMsg);
    } finally {
      setLoading(false);
    }
  }, [clusterId, t]);

  useEffect(() => {
    loadConfigs();
  }, [loadConfigs]);

  const getTemplateConfig = useCallback(() => {
    return configs.find(c => c.config_type === selectedConfigType && c.is_template);
  }, [configs, selectedConfigType]);

  const getNodeConfigs = useCallback(() => {
    return configs.filter(c => c.config_type === selectedConfigType && !c.is_template);
  }, [configs, selectedConfigType]);

  const hasUnsavedChanges =
    isEditing && selectedConfig !== null && editContent !== selectedConfig.content;

  const applyConfigTypeChange = (type: ConfigType) => {
    setSelectedConfigType(type);
    setSelectedConfig(null);
    setIsEditing(false);
    setShowVersions(false);
  };

  const applyTabChange = (tab: 'template' | 'nodes') => {
    setActiveTab(tab);
    setSelectedConfig(null);
    setIsEditing(false);
    setShowVersions(false);
  };

  const handleConfigTypeChange = (type: ConfigType) => {
    if (type === selectedConfigType) {
      return;
    }
    if (hasUnsavedChanges) {
      setPendingSwitch({ kind: 'type', type });
      return;
    }
    applyConfigTypeChange(type);
  };

  const handleTabChange = (tab: 'template' | 'nodes') => {
    if (tab === activeTab) {
      return;
    }
    if (hasUnsavedChanges) {
      setPendingSwitch({ kind: 'tab', tab });
      return;
    }
    applyTabChange(tab);
  };

  const commitPendingSwitch = () => {
    if (!pendingSwitch) {
      return;
    }
    const next = pendingSwitch;
    setPendingSwitch(null);
    if (next.kind === 'type') {
      applyConfigTypeChange(next.type);
    } else {
      applyTabChange(next.tab);
    }
  };

  const handleSelectConfig = (config: ConfigInfo) => {
    setSelectedConfig(config);
    setEditContent(config.content);
    setIsEditing(false);
    setShowVersions(false);
  };

  const executeSaveConfig = async (config: ConfigInfo, comment?: string) => {
    try {
      await services.config.updateConfig(config.id, {
        content: editContent,
        comment: comment || '',
      });
      toast.success(t('config.saveSuccess'));
      setIsEditing(false);
      loadConfigs();
    } catch (err) {
      const errorMsg = err instanceof Error ? err.message : t('config.saveFailed');
      toast.error(errorMsg);
    }
  };

  const handleSaveConfig = async (comment?: string) => {
    if (!selectedConfig) {return;}
    if (isProd) {
      setPendingProdAction({ kind: 'save', config: selectedConfig, comment });
      return;
    }
    await executeSaveConfig(selectedConfig, comment);
  };

  const executePromote = async (config: ConfigInfo) => {
    try {
      await services.config.promoteConfig(config.id, {
        comment: t('config.promoteComment'),
      });
      toast.success(t('config.promoteSuccess'));
      loadConfigs();
    } catch (err) {
      const errorMsg = err instanceof Error ? err.message : t('config.promoteFailed');
      toast.error(errorMsg);
    }
  };

  const handlePromote = async (config: ConfigInfo) => {
    if (isProd) {
      setPendingProdAction({ kind: 'promote', config });
      return;
    }
    await executePromote(config);
  };

  const executeSyncFromTemplate = async (config: ConfigInfo) => {
    try {
      await services.config.syncFromTemplate(config.id, {
        comment: t('config.syncComment'),
      });
      toast.success(t('config.syncSuccess'));
      loadConfigs();
    } catch (err) {
      const errorMsg = err instanceof Error ? err.message : t('config.syncFailed');
      toast.error(errorMsg);
    }
  };

  const handleSyncFromTemplate = async (config: ConfigInfo) => {
    if (isProd) {
      setPendingProdAction({ kind: 'sync', config });
      return;
    }
    await executeSyncFromTemplate(config);
  };

  const handleViewVersions = async (config: ConfigInfo) => {
    try {
      const result = await services.config.getConfigVersions(config.id);
      setVersions(result || []);
      setSelectedConfig(config);
      setShowVersions(true);
    } catch (err) {
      const errorMsg = err instanceof Error ? err.message : t('config.loadVersionsFailed');
      toast.error(errorMsg);
    }
  };

  const executeRollback = async (config: ConfigInfo, version: number) => {
    try {
      await services.config.rollbackConfig(config.id, {
        version,
        comment: t('config.rollbackComment', { version }),
      });
      toast.success(t('config.rollbackSuccess'));
      setShowVersions(false);
      loadConfigs();
    } catch (err) {
      const errorMsg = err instanceof Error ? err.message : t('config.rollbackFailed');
      toast.error(errorMsg);
    }
  };

  const handleRollback = async (version: number, confirmed?: boolean) => {
    if (!selectedConfig) {return;}
    if (isProd && !confirmed) {
      setPendingProdAction({ kind: 'rollback', config: selectedConfig, version });
      return;
    }
    await executeRollback(selectedConfig, version);
  };

  const handleConfirmProdAction = async () => {
    if (!pendingProdAction) {
      return;
    }
    setProdActionRunning(true);
    try {
      if (pendingProdAction.kind === 'save') {
        await executeSaveConfig(pendingProdAction.config, pendingProdAction.comment);
      } else if (pendingProdAction.kind === 'promote') {
        await executePromote(pendingProdAction.config);
      } else if (pendingProdAction.kind === 'sync') {
        await executeSyncFromTemplate(pendingProdAction.config);
      } else {
        await executeRollback(pendingProdAction.config, pendingProdAction.version);
      }
      setPendingProdAction(null);
    } finally {
      setProdActionRunning(false);
    }
  };

  const prodConfirmMeta = pendingProdAction
    ? (() => {
        const file = ConfigTypeNames[pendingProdAction.config.config_type] || pendingProdAction.config.config_type;
        if (pendingProdAction.kind === 'save') {
          return {
            title: t('config.prodConfirmSaveTitle'),
            description: t('config.prodConfirmSaveDesc', {
              cluster: displayClusterName,
              file,
              version: `v${pendingProdAction.config.version}`,
            }),
            confirmLabel: t('common.save'),
            variant: 'primary' as const,
          };
        }
        if (pendingProdAction.kind === 'promote') {
          return {
            title: t('config.prodConfirmPromoteTitle'),
            description: t('config.prodConfirmPromoteDesc', {
              cluster: displayClusterName,
              file,
            }),
            confirmLabel: t('config.promoteToCluster'),
            variant: 'primary' as const,
          };
        }
        if (pendingProdAction.kind === 'sync') {
          return {
            title: t('config.prodConfirmSyncTitle'),
            description: t('config.prodConfirmSyncDesc', {
              cluster: displayClusterName,
              file,
            }),
            confirmLabel: t('config.syncFromTemplate'),
            variant: 'primary' as const,
          };
        }
        return {
          title: t('config.prodConfirmRollbackTitle'),
          description: t('config.prodConfirmRollbackDesc', {
            cluster: displayClusterName,
            file,
            version: `v${pendingProdAction.version}`,
          }),
          confirmLabel: t('config.rollback'),
          variant: 'danger' as const,
        };
      })()
    : null;

  const containerVariants = {
    hidden: { opacity: 0 },
    visible: {
      opacity: 1,
      transition: { duration: 0.5, staggerChildren: 0.1 },
    },
  };

  const itemVariants = {
    hidden: { opacity: 0, y: 20 },
    visible: { opacity: 1, y: 0, transition: { duration: 0.6 } },
  };

  const templateConfig = getTemplateConfig();
  const nodeConfigs = getNodeConfigs();

  return (
    <motion.div
      className="space-y-6"
      initial="hidden"
      animate="visible"
      variants={containerVariants}
    >
      <motion.div variants={itemVariants}>
        <WorkspaceHeader
          iconKey='config'
          title={t('config.title')}
          badge={<EnvironmentBadge environment={clusterEnvironment} />}
          subtitle={
            clusterName ? t('config.clusterConfigDesc', { name: clusterName }) : t('config.desc')
          }
          actions={
            <Button variant="outline" onClick={loadConfigs} disabled={loading}>
              <RefreshCw className={`h-4 w-4 mr-2 ${loading ? 'animate-spin' : ''}`} />
              {t('common.refresh')}
            </Button>
          }
        />
      </motion.div>

      <Separator />

      {error && (
        <Card className="border-destructive">
          <CardContent className="pt-6">
            <p className="text-destructive">{error}</p>
          </CardContent>
        </Card>
      )}

      <motion.div variants={itemVariants}>
        <Select
          value={selectedConfigType}
          onValueChange={(v) => handleConfigTypeChange(v as ConfigType)}
        >
          <SelectTrigger className="w-[250px]">
            <SelectValue placeholder={t('config.selectType')} />
          </SelectTrigger>
          <SelectContent>
            {Object.values(ConfigType).map((type) => (
              <SelectItem key={type} value={type}>
                <div className="flex items-center gap-2">
                  <FileText className="h-4 w-4" />
                  {ConfigTypeNames[type]}
                </div>
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </motion.div>

      <Tabs
        value={activeTab}
        onValueChange={(v) => handleTabChange(v as 'template' | 'nodes')}
        className="arc-compact overflow-x-clip"
      >
        <TabsList>
          <TabsTrigger value="template">
            <span className="inline-flex items-center gap-2">
              <FileText className="h-4 w-4" />
              {t('config.clusterTemplate')}
            </span>
          </TabsTrigger>
          <TabsTrigger value="nodes">
            <span className="inline-flex items-center gap-2">
              <Server className="h-4 w-4" />
              {t('config.nodeConfigs')}
              {nodeConfigs.length > 0 && (
                <Badge variant="secondary" className="ml-1 tabular-nums">
                  {nodeConfigs.length}
                </Badge>
              )}
            </span>
          </TabsTrigger>
        </TabsList>

        <TabsContent value="template">
          <Card>
            <CardHeader>
              <CardTitle className="flex items-center gap-2">
                {t('config.clusterTemplate')}
                <Badge variant="outline">{ConfigTypeNames[selectedConfigType]}</Badge>
              </CardTitle>
              <CardDescription>
                {t('config.templateDesc')}
              </CardDescription>
            </CardHeader>
            <CardContent>
              {loading ? (
                <div className="text-center py-8 text-muted-foreground">
                  <RefreshCw className="h-8 w-8 mx-auto animate-spin mb-4" />
                  <p>{t('common.loading')}</p>
                </div>
              ) : templateConfig ? (
                <ConfigEditor
                  config={templateConfig}
                  content={selectedConfig?.id === templateConfig.id ? editContent : templateConfig.content}
                  isEditing={selectedConfig?.id === templateConfig.id && isEditing}
                  onEdit={() => {
                    handleSelectConfig(templateConfig);
                    setIsEditing(true);
                  }}
                  onSave={handleSaveConfig}
                  onCancel={() => {
                    setIsEditing(false);
                    setEditContent(templateConfig.content);
                  }}
                  onChange={setEditContent}
                  onViewVersions={() => handleViewVersions(templateConfig)}
                />
              ) : (
                <EmptyState
                  icon={<FileText className="h-6 w-6" />}
                  title={t('config.noTemplate')}
                  description=""
                />
              )}
            </CardContent>
          </Card>
        </TabsContent>

        <TabsContent value="nodes">
          <Card>
            <CardHeader>
              <CardTitle className="flex items-center gap-2">
                {t('config.nodeConfigs')}
                <Badge variant="secondary" className="tabular-nums">{nodeConfigs.length}</Badge>
              </CardTitle>
              <CardDescription>
                {t('config.nodeConfigsDesc')}
              </CardDescription>
            </CardHeader>
            <CardContent>
              {loading ? (
                <div className="text-center py-8 text-muted-foreground">
                  <RefreshCw className="h-8 w-8 mx-auto animate-spin mb-4" />
                  <p>{t('common.loading')}</p>
                </div>
              ) : nodeConfigs.length === 0 ? (
                <EmptyState
                  icon={<Server className="h-6 w-6" />}
                  title={t('config.noNodeConfigs')}
                  description=""
                />
              ) : (
                <div className="divide-y divide-border/80 rounded-lg bg-muted/20">
                  {nodeConfigs.map((config) => (
                    <div key={config.id} className="space-y-3 p-4">
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <div className="flex min-w-0 flex-wrap items-center gap-2">
                          <Server className="h-4 w-4 shrink-0" />
                          <span className="font-medium">
                            {config.host_name || t('config.fallbackNodeName', { id: config.host_id ?? config.id })}
                          </span>
                          {config.host_ip && (
                            <span className="text-muted-foreground text-sm tabular-nums">
                              ({config.host_ip})
                            </span>
                          )}
                        </div>
                        <div className="flex flex-wrap items-center gap-2">
                          {config.match_template ? (
                            <Badge variant="outline" className="whitespace-nowrap text-green-600">
                              <Check className="size-3.5 mr-1" />
                              {t('config.matchTemplate')}
                            </Badge>
                          ) : (
                            <Badge variant="outline" className="whitespace-nowrap text-yellow-600">
                              <TriangleAlert className="size-3.5 mr-1" />
                              {t('config.customized')}
                            </Badge>
                          )}
                          <Badge variant="secondary" className="tabular-nums">v{config.version}</Badge>
                        </div>
                      </div>
                      <ConfigEditor
                        config={config}
                        content={selectedConfig?.id === config.id ? editContent : config.content}
                        isEditing={selectedConfig?.id === config.id && isEditing}
                        onEdit={() => {
                          handleSelectConfig(config);
                          setIsEditing(true);
                        }}
                        onSave={handleSaveConfig}
                        onCancel={() => {
                          setIsEditing(false);
                          setEditContent(config.content);
                        }}
                        onChange={setEditContent}
                        onViewVersions={() => handleViewVersions(config)}
                        onPromote={() => handlePromote(config)}
                        onSyncFromTemplate={() => handleSyncFromTemplate(config)}
                        showPromote={!config.match_template}
                        showSync={!config.match_template}
                      />
                    </div>
                  ))}
                </div>
              )}
            </CardContent>
          </Card>
        </TabsContent>
      </Tabs>

      {showVersions && selectedConfig && (
        <ConfigVersionHistory
          config={selectedConfig}
          versions={versions}
          clusterName={displayClusterName}
          clusterEnvironment={clusterEnvironment}
          onClose={() => setShowVersions(false)}
          onRollback={handleRollback}
        />
      )}

      <ConfirmDialog
        open={pendingProdAction !== null && prodConfirmMeta !== null}
        onOpenChange={(open) => {
          if (!open) {
            setPendingProdAction(null);
          }
        }}
        title={prodConfirmMeta?.title ?? ''}
        description={prodConfirmMeta?.description}
        cancelLabel={t('common.cancel')}
        confirmLabel={prodConfirmMeta?.confirmLabel ?? t('common.confirm')}
        confirmVariant={prodConfirmMeta?.variant ?? 'primary'}
        loading={prodActionRunning}
        onConfirm={handleConfirmProdAction}
        dialogTestId="config-prod-confirm-dialog"
        confirmTestId="config-prod-confirm-submit"
      >
        <EnvironmentBadge environment={clusterEnvironment} />
      </ConfirmDialog>

      <ConfirmDialog
        open={pendingSwitch !== null}
        onOpenChange={(open) => {
          if (!open) {
            setPendingSwitch(null);
          }
        }}
        title={t('config.unsavedSwitchTitle')}
        description={t('config.unsavedSwitchDesc')}
        cancelLabel={t('common.cancel')}
        confirmLabel={t('common.confirm')}
        confirmVariant="danger"
        onConfirm={commitPendingSwitch}
      />
    </motion.div>
  );
}
