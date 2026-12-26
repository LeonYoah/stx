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

import {HostEnvironmentSummary} from '@/components/common/host/HostEnvironment';
import {
  EnvironmentPicker,
  normalizeEnvironment,
} from '@/components/common/cluster/ClusterEnvironment';
import {ConfigChecks, RegistrationHint} from '../cluster/ConfigChecks';
import {useAuth} from '@/hooks/use-auth';
import Link from 'next/link';
import { useState, useCallback } from 'react';
import { useTranslations } from 'next-intl';
import { Dialog, DialogContent } from '@/components/arc/dialog/dialog';
import { Button } from '@/components/arc/button/button';
import { Badge } from '@/components/ui/badge';
import { Checkbox } from '@/components/arc/checkbox/checkbox';
import { EmptyState } from '@/components/arc/empty-state/empty-state';
import { Skeleton } from '@/components/arc/skeleton/skeleton';
import {CircleAlert, CircleCheck, FolderOpen, Search, Tag} from 'lucide-react';
import {AnimatedServerIcon as Server} from '@/components/icons/animated';
import { JavaHomePicker } from '@/components/common/java/JavaHomePicker';
import { toast } from '@/lib/toast';
import {
  DiscoveredCluster,
  DiscoveryResult,
  triggerDiscovery,
  confirmDiscovery,
} from '@/lib/services/discovery';

interface DiscoverClusterDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  hostId: number;
  hostName: string;
  hostEnvironment?: string;
  onSuccess?: (clusterIds: number[]) => void;
}

type DiscoveryState = 'idle' | 'discovering' | 'discovered' | 'confirming' | 'confirmed' | 'error';

export function DiscoverClusterDialog({
  open,
  onOpenChange,
  hostId,
  hostName,
  hostEnvironment,
  onSuccess,
}: DiscoverClusterDialogProps) {
  const t = useTranslations();
  const {user} = useAuth();
  const isAdmin = Boolean(user?.is_admin);
  const [manualEnvironment, setEnvironment] = useState<string>();
  const environment =
    normalizeEnvironment(manualEnvironment) ||
    normalizeEnvironment(hostEnvironment) ||
    'dev';
  const [state, setState] = useState<DiscoveryState>('idle');
  const [registered, setRegistered] = useState<number[]>([]);
  const [result, setResult] = useState<DiscoveryResult | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [selectedDirs, setSelectedDirs] = useState<Set<string>>(new Set());
  const [javaHomes, setJavaHomes] = useState<Record<string, string>>({});

  const handleDiscover = useCallback(async () => {
    try {
      setState('discovering');
      setError(null);
      const discoveryResult = await triggerDiscovery(hostId);
      setResult(discoveryResult);

      const newDirs = new Set<string>();
      discoveryResult.clusters?.forEach((cluster) => {
        if (cluster.is_new) {
          newDirs.add(cluster.install_dir);
        }
      });
      setSelectedDirs(newDirs);
      const seeded: Record<string, string> = {};
      discoveryResult.clusters?.forEach((cluster) => {
        const fromNode = cluster.nodes?.find((n) => n.java_home)?.java_home;
        if (fromNode) {
          seeded[cluster.install_dir] = fromNode;
        }
      });
      setJavaHomes(seeded);
      setState('discovered');
    } catch (err) {
      setError(
        err instanceof Error && err.message
          ? err.message
          : t('discovery.discoverFailed'),
      );
      setState('error');
    }
  }, [hostId, t]);

  const handleConfirm = useCallback(async () => {
    if (selectedDirs.size === 0) {
      toast.error(t('discovery.selectAtLeastOne'));
      return;
    }

    try {
      setState('confirming');
      const homes: Record<string, string> = {};
      selectedDirs.forEach((dir) => {
        const v = (javaHomes[dir] || '').trim();
        if (v) {
          homes[dir] = v;
        }
      });
      const response = await confirmDiscovery(hostId, {
        install_dirs: Array.from(selectedDirs),
        environment,
        java_homes: Object.keys(homes).length > 0 ? homes : undefined,
      });

      setRegistered(response.cluster_ids || []);
      setState('confirmed');
      toast.success(t('discovery.importSuccess', {count: response.count}));

      if (onSuccess) {
        onSuccess(response.cluster_ids);
      }
    } catch (err) {
      setError(
        err instanceof Error && err.message
          ? err.message
          : t('discovery.confirmFailed'),
      );
      setState('error');
    }
  }, [hostId, selectedDirs, javaHomes, environment, t, onSuccess]);

  const resetState = () => {
    setEnvironment(undefined);
    setState('idle');
    setResult(null);
    setError(null);
    setSelectedDirs(new Set());
    setJavaHomes({});
  };

  const handleOpenChange = (newOpen: boolean) => {
    if (!newOpen) {
      resetState();
    }
    onOpenChange(newOpen);
  };

  const toggleCluster = (installDir: string) => {
    setSelectedDirs((prev) => {
      const next = new Set(prev);
      if (next.has(installDir)) {
        next.delete(installDir);
      } else {
        next.add(installDir);
      }
      return next;
    });
  };

  const clusterChecks = (cluster: DiscoveredCluster) => {
    const name = cluster.name || cluster.install_dir;
    return cluster.nodes?.length
      ? cluster.nodes.map(node => ({
          label: `${name} · ${node.role} · PID ${node.pid}`,
          role: node.role,
          checks: node.config_checks,
        }))
      : [{label: name}];
  };

  const renderClusterCard = (cluster: DiscoveredCluster) => {
    const isSelected = selectedDirs.has(cluster.install_dir);
    const isNew = cluster.is_new;

    return (
      <div
        key={cluster.install_dir}
        className={`rounded-lg border p-4 transition-colors ${
          isSelected ? 'border-primary bg-primary/5' : 'border-border'
        } ${!isNew ? 'opacity-60' : ''}`}
      >
        <div className="flex items-start gap-3">
          {isNew && (
            <Checkbox
              aria-label={cluster.name || cluster.install_dir}
              checked={isSelected}
              onCheckedChange={() => toggleCluster(cluster.install_dir)}
              className="mt-1"
            />
          )}
          <div className="min-w-0 flex-1 space-y-2">
            <div className="flex items-center justify-between">
              <div className="flex min-w-0 items-center gap-2">
                <Server className="h-4 w-4 shrink-0 text-muted-foreground" />
                <span className="font-medium [overflow-wrap:anywhere]">{cluster.name || t('discovery.unknownCluster')}</span>
              </div>
              {isNew ? (
                <Badge variant="default">{t('discovery.new')}</Badge>
              ) : (
                <Badge variant="secondary">{t('discovery.existing')}</Badge>
              )}
            </div>
            <div className="flex items-center gap-2 text-sm text-muted-foreground">
              <FolderOpen className="size-3.5" />
              <span className="min-w-0 font-mono [overflow-wrap:anywhere]">{cluster.install_dir}</span>
            </div>
            <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-sm">
              {cluster.version && (
                <div className="flex items-center gap-1">
                  <Tag className="size-3.5" />
                  <span>{cluster.version}</span>
                </div>
              )}
              {cluster.deployment_mode && (
                <span>{t.has(`cluster.modes.${cluster.deployment_mode}`)
                  ? t(`cluster.modes.${cluster.deployment_mode}`)
                  : cluster.deployment_mode}</span>
              )}
              {cluster.nodes && (
                <span className="text-muted-foreground">
                  {t('discovery.nodesCount', { count: cluster.nodes.length })}
                </span>
              )}
              <ConfigChecks rows={clusterChecks(cluster)} />
            </div>
            {!isNew && cluster.existing_id > 0 && (
              <p className="text-xs text-muted-foreground">
                {t('discovery.existingClusterId', { id: cluster.existing_id })}
              </p>
            )}
            {isNew && isSelected && (
              <div onClick={(e) => e.stopPropagation()}>
                <JavaHomePicker
                  hostId={hostId}
                  value={javaHomes[cluster.install_dir] || ''}
                  seatunnelVersion={cluster.version}
                  preferredJavaHome={
                    cluster.nodes?.find((n) => n.java_home)?.java_home
                  }
                  onChange={({ javaHome }) =>
                    setJavaHomes((prev) => ({
                      ...prev,
                      [cluster.install_dir]: javaHome,
                    }))
                  }
                />
              </div>
            )}
          </div>
        </div>
      </div>
    );
  };

  return (
    <Dialog open={open} onOpenChange={handleOpenChange}>
      <DialogContent
        title={t('discovery.title')}
        description={t('discovery.description', { host: hostName })}
        className="arc-compact w-[min(calc(100vw-2rem),760px)]!"
        bodyClassName="flex max-h-[min(85dvh,720px)] flex-col"
      >
        <div className="min-h-0 overflow-y-auto">
          {state === 'idle' && (
            <div className="flex flex-col items-center justify-center py-8 text-center">
              <Search className="h-12 w-12 text-muted-foreground mb-4" />
              <Button onClick={handleDiscover}>
                <Search className="mr-2 h-4 w-4" />
                {t('discovery.startDiscover')}
              </Button>
            </div>
          )}

          {state === 'discovering' && (
            <div className="space-y-3 py-4">
              <p className="text-sm text-muted-foreground">{t('discovery.discovering')}</p>
              <Skeleton lines={4} label={t('discovery.discovering')} />
            </div>
          )}

          {state === 'discovered' && result && (
            <div className="space-y-4">
              <HostEnvironmentSummary
                hosts={[{id: hostId, name: hostName, environment: hostEnvironment}]}
                environment={environment}
                badge
              />
              <EnvironmentPicker
                value={environment}
                onChange={setEnvironment}
                allowProduction={isAdmin}
              />
              <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1">
                <p className="text-sm text-muted-foreground">
                  {t('discovery.foundClusters', {
                    total: result.clusters?.length || 0,
                    new: result.new_count,
                  })}
                </p>
              </div>

              {result.clusters && result.clusters.length > 0 ? (
                <div className="space-y-3">
                  {result.clusters.map(renderClusterCard)}
                </div>
              ) : (
                <EmptyState
                  icon={<CircleAlert className="size-5" aria-hidden />}
                  title={t('discovery.noClustersFound')}
                  description=""
                  className="py-8"
                />
              )}
            </div>
          )}

          {state === 'confirming' && (
            <div className="space-y-3 py-4">
              <p className="text-sm text-muted-foreground">{t('discovery.importing')}</p>
              <Skeleton lines={3} label={t('discovery.importing')} />
            </div>
          )}

          {state === 'confirmed' && (
            <div className="flex flex-col items-center justify-center py-8">
              <CircleCheck className="h-12 w-12 text-emerald-500 mb-4" />
              <p className="text-emerald-600 dark:text-emerald-400">{t('discovery.importComplete')}</p>
              {registered.map(id => (
                <Link key={id} href={`/clusters/${id}?tab=configs`} className="mt-3 text-sm text-primary underline">
                  {t('configCheck.view')} #{id}
                </Link>
              ))}
            </div>
          )}

          {state === 'error' && (
            <div className="flex flex-col items-center justify-center py-8">
              <CircleAlert className="h-12 w-12 text-destructive mb-4" />
              <p className="text-destructive mb-4">{error}</p>
              <Button variant="secondary" onClick={() => setState('idle')}>
                {t('common.retry')}
              </Button>
            </div>
          )}
        </div>

        <div className="mt-5 flex flex-wrap items-center justify-end gap-2 border-t border-border/70 pt-4">
          {state === 'discovered' && result && result.new_count > 0 && (
            <>
              <RegistrationHint importing rows={(result.clusters ?? [])
                .filter(cluster => selectedDirs.has(cluster.install_dir))
                .flatMap(clusterChecks)} />
              <div className="flex shrink-0 items-center gap-2">
                <Button variant="secondary" onClick={() => handleOpenChange(false)}>
                  {t('common.cancel')}
                </Button>
                <Button onClick={handleConfirm} disabled={selectedDirs.size === 0}>
                  {t('discovery.importSelected', { count: selectedDirs.size })}
                </Button>
              </div>
            </>
          )}
          {(state === 'idle' || state === 'confirmed' ||
            state === 'error' ||
            (state === 'discovered' && result?.new_count === 0)) && (
            <Button variant="secondary" onClick={() => handleOpenChange(false)}>
              {t('common.close')}
            </Button>
          )}
        </div>
      </DialogContent>
    </Dialog>
  );
}
