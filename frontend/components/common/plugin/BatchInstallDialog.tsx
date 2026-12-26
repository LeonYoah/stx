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
import {
  resolvePreferredClusterId,
  rememberPreferredClusterId,
  isSoleDefaultCluster,
} from '@/lib/cluster-preference';
import {isBareMetalInfra} from '@/lib/infra';
import {
  EnvironmentBadge,
  environmentLabelKey,
  normalizeEnvironment,
} from '@/components/common/cluster/ClusterEnvironment';
import {ConfirmDialog} from '@/components/common/layout';
import {isProduction} from '@/components/common/sync/environment';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import { Button } from '@/components/ui/button';
import { Badge } from '@/components/ui/badge';
import { Progress } from '@/components/ui/progress';
import { ScrollArea } from '@/components/ui/scroll-area';
import { toast } from '@/lib/toast';
import { Loader2, CircleCheck, CircleX, CircleAlert } from 'lucide-react';
import services from '@/lib/services';
import type { Plugin } from '@/lib/services/plugin/types';

interface Cluster {
  id: number;
  name: string;
  version: string;
  infra_type?: string;
  environment?: string;
}

interface BatchInstallDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  plugins: Plugin[];
  version: string;
}

interface InstallStatus {
  pluginName: string;
  status: 'pending' | 'installing' | 'success' | 'error';
  message?: string;
}

export function BatchInstallDialog({
  open,
  onOpenChange,
  plugins,
  version,
}: BatchInstallDialogProps) {
  const t = useTranslations();

  const [clusters, setClusters] = useState<Cluster[]>([]);
  const [selectedClusterId, setSelectedClusterId] = useState<string>('');
  const [loading, setLoading] = useState(false);
  const [installing, setInstalling] = useState(false);
  const [prodConfirmOpen, setProdConfirmOpen] = useState(false);
  const [installStatuses, setInstallStatuses] = useState<InstallStatus[]>([]);

  const loadClusters = useCallback(async () => {
    setLoading(true);
    try {

      const result = await services.cluster.getClustersSafe({
        current: 1,
        size: 100,
        name: undefined,
        status: undefined,
        deployment_mode: undefined,
      });

      if (result.success && result.data) {

        const matchingClusters = (result.data.clusters || []).filter(
          (c: Cluster) => c.version === version && isBareMetalInfra(c.infra_type),
        );
        setClusters(matchingClusters);

        const preferred = resolvePreferredClusterId(matchingClusters);
        setSelectedClusterId(preferred != null ? String(preferred) : '');
      } else {
        setClusters([]);
        setSelectedClusterId('');
      }
    } catch (error) {
      console.error('Failed to load clusters:', error);
      setClusters([]);
    } finally {
      setLoading(false);
    }
  }, [version]);

  useEffect(() => {
    if (open) {
      void loadClusters();

      setInstallStatuses([]);
      setProdConfirmOpen(false);
    }
  }, [open, loadClusters]);

  const selectedCluster = clusters.find(
    (cluster) => String(cluster.id) === selectedClusterId,
  );

  const executeBatchInstall = async () => {
    if (!selectedClusterId || plugins.length === 0) {return;}

    setInstalling(true);
    const clusterId = parseInt(selectedClusterId, 10);

    setInstallStatuses(
      plugins.map((p) => ({
        pluginName: p.name,
        status: 'pending',
      }))
    );

    let successCount = 0;
    let errorCount = 0;

    for (let i = 0; i < plugins.length; i++) {
      const plugin = plugins[i];

      setInstallStatuses((prev) =>
        prev.map((s) =>
          s.pluginName === plugin.name ? { ...s, status: 'installing' } : s
        )
      );

      try {
        await services.plugin.installPluginAndWait(clusterId, plugin.name, version);
        successCount++;

        setInstallStatuses((prev) =>
          prev.map((s) =>
            s.pluginName === plugin.name
              ? { ...s, status: 'success', message: t('plugin.installSuccess') }
              : s
          )
        );
      } catch (error) {
        errorCount++;
        const errorMsg =
          error instanceof Error ? error.message : t('plugin.installError');

        setInstallStatuses((prev) =>
          prev.map((s) =>
            s.pluginName === plugin.name
              ? { ...s, status: 'error', message: errorMsg }
              : s
          )
        );
      }
    }

    setInstalling(false);

    if (errorCount === 0) {
      toast.success(
        t('plugin.batchInstallComplete', { count: successCount })
      );
    } else {
      toast.warning(
        t('plugin.batchInstallPartial', {
          success: successCount,
          failed: errorCount,
        })
      );
    }
  };

  const handleBatchInstall = () => {
    if (!selectedClusterId || plugins.length === 0) {return;}
    if (selectedCluster && isProduction(selectedCluster)) {
      setProdConfirmOpen(true);
      return;
    }
    void executeBatchInstall();
  };

  const completedCount = installStatuses.filter(
    (s) => s.status === 'success' || s.status === 'error'
  ).length;
  const progress =
    plugins.length > 0 ? (completedCount / plugins.length) * 100 : 0;

  const getStatusIcon = (status: InstallStatus['status']) => {
    switch (status) {
      case 'installing':
        return <Loader2 className="h-4 w-4 animate-spin text-blue-500" />;
      case 'success':
        return <CircleCheck className="h-4 w-4 text-green-500" />;
      case 'error':
        return <CircleX className="h-4 w-4 text-red-500" />;
      default:
        return <CircleAlert className="h-4 w-4 text-muted-foreground" />;
    }
  };

  return (
    <>
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="gap-0 overflow-hidden p-0 sm:max-w-[500px]">
        <DialogHeader className="border-b-[0.5px] border-border/80 bg-muted/10 px-6 pt-5 pb-4">
          <DialogTitle>{t('plugin.batchInstall')}</DialogTitle>
          <DialogDescription>
            {t('plugin.batchInstallDesc', { count: plugins.length })}
          </DialogDescription>
        </DialogHeader>

        <div className="px-6 py-5">

          <div className="space-y-2 pb-5">
            <label className="text-sm font-medium">
              {t('plugin.selectCluster')}
            </label>
            <Select
              value={selectedClusterId}
              onValueChange={(value) => {
                setSelectedClusterId(value);
                rememberPreferredClusterId(value);
              }}
              disabled={installing}
            >
              <SelectTrigger>
                <SelectValue placeholder={t('plugin.selectClusterPlaceholder')} />
              </SelectTrigger>
              <SelectContent>
                {loading ? (
                  <SelectItem value="loading" disabled>
                    {t('common.loading')}
                  </SelectItem>
                ) : clusters.length === 0 ? (
                  <SelectItem value="none" disabled>
                    {t('plugin.noMatchingClusters', { version })}
                  </SelectItem>
                ) : (
                  clusters.map((cluster) => {
                    const normalizedEnv = normalizeEnvironment(cluster.environment);
                    const envText = cluster.environment
                      ? normalizedEnv
                        ? t(`workbenchStudio.${environmentLabelKey(normalizedEnv)}`)
                        : cluster.environment.trim()
                      : '';
                    return (
                      <SelectItem key={cluster.id} value={cluster.id.toString()}>
                        {cluster.name} (v{cluster.version})
                        {envText ? ` · ${envText}` : ''}
                        {isSoleDefaultCluster(clusters, cluster.id)
                          ? ` · ${t('cluster.defaultBadge')}`
                          : ''}
                      </SelectItem>
                    );
                  })
                )}
              </SelectContent>
            </Select>
            {selectedCluster && selectedCluster.environment ? (
              <div className="pt-1">
                <EnvironmentBadge environment={selectedCluster.environment} />
              </div>
            ) : null}
          </div>

          <div className="space-y-2.5 border-t-[0.5px] border-border/80 pt-5">
            <label className="text-sm font-medium">
              {t('plugin.pluginsToInstall')}
            </label>
            <ScrollArea className="h-[200px] pr-2">
              <div className="space-y-1.5">
                {plugins.map((plugin) => {
                  const status = installStatuses.find(
                    (s) => s.pluginName === plugin.name
                  );
                  return (
                    <div
                      key={plugin.name}
                      className="flex items-center justify-between rounded-md bg-muted/40 px-3 py-2"
                    >
                      <div className="flex items-center gap-2">
                        {status && getStatusIcon(status.status)}
                        <span className="text-sm font-medium">
                          {plugin.display_name || plugin.name}
                        </span>
                        <Badge variant="outline" className="text-xs">
                          {plugin.category}
                        </Badge>
                      </div>
                      {status?.message && status.status === 'error' && (
                        <span className="text-xs text-red-500 truncate max-w-[150px]">
                          {status.message}
                        </span>
                      )}
                    </div>
                  );
                })}
              </div>
            </ScrollArea>
          </div>

          {installing && (
            <div className="mt-5 space-y-2 border-t-[0.5px] border-border/80 pt-4">
              <div className="flex items-center justify-between text-sm">
                <span>{t('plugin.installing')}</span>
                <span>
                  {completedCount}/{plugins.length}
                </span>
              </div>
              <Progress value={progress} className="h-2" />
            </div>
          )}
        </div>

        <DialogFooter className="border-t-[0.5px] border-border/80 bg-muted/10 px-6 py-3.5">
          <Button
            variant="outline"
            onClick={() => onOpenChange(false)}
            disabled={installing}
          >
            {installing ? t('common.close') : t('common.cancel')}
          </Button>
          <Button
            onClick={handleBatchInstall}
            disabled={!selectedClusterId || installing || plugins.length === 0}
            data-testid="plugin-batch-install-submit"
          >
            {installing ? (
              <>
                <Loader2 className="h-4 w-4 mr-2 animate-spin" />
                {t('plugin.installing')}
              </>
            ) : (
              t('plugin.installToCluster')
            )}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>

    <ConfirmDialog
      open={prodConfirmOpen}
      onOpenChange={(nextOpen) => {
        if (!nextOpen && !installing) {
          setProdConfirmOpen(false);
        }
      }}
      title={t('plugin.prodConfirmInstallTitle')}
      description={t('plugin.prodConfirmInstallDesc', {
        cluster: selectedCluster?.name || '',
        plugin: plugins.map((item) => item.display_name || item.name).join(', '),
      })}
      cancelLabel={t('common.cancel')}
      confirmLabel={t('plugin.installToCluster')}
      loading={installing}
      dialogTestId="plugin-batch-install-prod-confirm-dialog"
      confirmTestId="plugin-batch-install-prod-confirm-submit"
      onConfirm={() => {
        setProdConfirmOpen(false);
        void executeBatchInstall();
      }}
    >
      <EnvironmentBadge environment={selectedCluster?.environment} />
    </ConfirmDialog>
    </>
  );
}
