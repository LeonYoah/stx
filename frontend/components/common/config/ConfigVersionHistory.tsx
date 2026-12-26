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

import { useState } from 'react';
import { useTranslations } from 'next-intl';
import { Button } from '@/components/ui/button';
import { Badge } from '@/components/ui/badge';
import { EmptyState } from '@/components/arc/empty-state/empty-state';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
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
import { ConfirmDialog } from '@/components/common/layout';
import { EnvironmentBadge } from '@/components/common/cluster/ClusterEnvironment';
import { isProduction } from '@/components/common/sync/environment';
import {
  AnimatedEyeIcon as Eye,
  AnimatedHistoryIcon as History,
  AnimatedRotateCcwIcon as RotateCcw,
} from '@/components/icons/animated';
import { ConfigTypeNames, type ConfigInfo, type ConfigVersionInfo } from '@/lib/services/config';
import {formatDateTimeTz} from '@/lib/timezone';

interface ConfigVersionHistoryProps {
  config: ConfigInfo;
  versions: ConfigVersionInfo[];
  clusterName?: string;
  clusterEnvironment?: string;
  onClose: () => void;
  onRollback: (version: number, confirmed?: boolean) => void;
}

export function ConfigVersionHistory({
  config,
  versions,
  clusterName,
  clusterEnvironment,
  onClose,
  onRollback,
}: ConfigVersionHistoryProps) {
  const t = useTranslations();
  const isProd = isProduction({ environment: clusterEnvironment });
  const fileLabel = ConfigTypeNames[config.config_type] || config.config_type;
  const displayClusterName = clusterName || `#${config.cluster_id}`;
  const [selectedVersion, setSelectedVersion] = useState<ConfigVersionInfo | null>(null);
  const [showContent, setShowContent] = useState(false);
  const [showRollbackConfirm, setShowRollbackConfirm] = useState(false);
  const [versionToRollback, setVersionToRollback] = useState<number | null>(null);

  const handleViewContent = (version: ConfigVersionInfo) => {
    setSelectedVersion(version);
    setShowContent(true);
  };

  const handleRollbackClick = (version: number) => {
    setVersionToRollback(version);
    setShowRollbackConfirm(true);
  };

  const handleConfirmRollback = () => {
    if (versionToRollback !== null) {
      onRollback(versionToRollback, isProd);
    }
    setShowRollbackConfirm(false);
    setVersionToRollback(null);
  };

  return (
    <>
      <Dialog open={true} onOpenChange={onClose}>
        <DialogContent className="flex max-h-[calc(100dvh-2rem)] flex-col overflow-hidden sm:max-w-2xl">
          <DialogHeader className="shrink-0 border-b border-border/80 pb-4">
            <DialogTitle className="flex flex-wrap items-center gap-2">
              <History className="h-5 w-5" />
              {t('config.versionHistory')}
              {clusterEnvironment !== undefined ? (
                <EnvironmentBadge environment={clusterEnvironment} />
              ) : null}
            </DialogTitle>
            <DialogDescription>
              {config.is_template
                ? t('config.templateVersionHistoryDesc')
                : t('config.nodeVersionHistoryDesc', {
                    node: config.host_name || t('config.fallbackNodeName', { id: config.host_id ?? config.id }),
                  })}
            </DialogDescription>
          </DialogHeader>

          <div className="min-h-0 flex-1 overflow-y-auto py-3">
            <div className="space-y-2">
              {versions.length === 0 ? (
                <EmptyState
                  icon={<History className="h-6 w-6" />}
                  title={t('config.noVersions')}
                  description=""
                />
              ) : (
                versions.map((version) => (
                  <div
                    key={version.id}
                    className="flex flex-wrap items-center justify-between gap-2 p-3 border rounded-lg hover:bg-muted/50"
                  >
                    <div className="flex min-w-0 items-center gap-3">
                      <Badge
                        className="shrink-0 tabular-nums"
                        variant={version.version === config.version ? 'default' : 'outline'}
                      >
                        v{version.version}
                      </Badge>
                      <div className="min-w-0">
                        <p className="truncate text-sm font-medium">
                          {version.comment || t('config.noComment')}
                        </p>
                        <p className="text-xs text-muted-foreground tabular-nums">
                          {formatDateTimeTz(version.created_at)}
                        </p>
                      </div>
                    </div>
                    <div className="flex shrink-0 items-center gap-2">
                      <Button
                        variant="ghost"
                        size="sm"
                        className="whitespace-nowrap"
                        onClick={() => handleViewContent(version)}
                      >
                        <Eye className="h-4 w-4 mr-1" />
                        {t('common.view')}
                      </Button>
                      {version.version !== config.version && (
                        <Button
                          variant="outline"
                          size="sm"
                          className="whitespace-nowrap"
                          onClick={() => handleRollbackClick(version.version)}
                        >
                          <RotateCcw className="h-4 w-4 mr-1" />
                          {t('config.rollback')}
                        </Button>
                      )}
                      {version.version === config.version && (
                        <Badge variant="secondary" className="whitespace-nowrap">{t('config.current')}</Badge>
                      )}
                    </div>
                  </div>
                ))
              )}
            </div>
          </div>

          <DialogFooter className="shrink-0 border-t border-border/80 pt-4">
            <Button variant="outline" onClick={onClose}>
              {t('common.close')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog open={showContent} onOpenChange={setShowContent}>
        <DialogContent className="flex max-h-[calc(100dvh-2rem)] flex-col overflow-hidden sm:max-w-3xl">
          <DialogHeader className="shrink-0 border-b border-border/80 pb-4">
            <DialogTitle className="tabular-nums">
              {t('config.versionContent', { version: selectedVersion?.version ?? '' })}
            </DialogTitle>
            <DialogDescription>
              {selectedVersion?.comment || t('config.noComment')}
            </DialogDescription>
          </DialogHeader>
          <div className="min-h-0 flex-1 overflow-y-auto py-3">
            <pre className="p-4 bg-muted rounded-lg text-sm font-mono whitespace-pre-wrap [overflow-wrap:anywhere]">
              {selectedVersion?.content}
            </pre>
          </div>
          <DialogFooter className="shrink-0 border-t border-border/80 pt-4">
            <Button variant="outline" onClick={() => setShowContent(false)}>
              {t('common.close')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      {isProd ? (
        <ConfirmDialog
          open={showRollbackConfirm}
          onOpenChange={setShowRollbackConfirm}
          title={t('config.prodConfirmRollbackTitle')}
          description={t('config.prodConfirmRollbackDesc', {
            cluster: displayClusterName,
            file: fileLabel,
            version: `v${versionToRollback ?? ''}`,
          })}
          cancelLabel={t('common.cancel')}
          confirmLabel={t('config.rollback')}
          confirmVariant="danger"
          onConfirm={handleConfirmRollback}
          dialogTestId="config-rollback-prod-confirm-dialog"
          confirmTestId="config-rollback-prod-confirm-submit"
        >
          <EnvironmentBadge environment={clusterEnvironment} />
        </ConfirmDialog>
      ) : (
        <AlertDialog open={showRollbackConfirm} onOpenChange={setShowRollbackConfirm}>
          <AlertDialogContent>
            <AlertDialogHeader>
              <AlertDialogTitle>{t('config.rollbackConfirmTitle')}</AlertDialogTitle>
              <AlertDialogDescription>
                {t('config.rollbackConfirmDesc', { version: versionToRollback ?? '' })}
              </AlertDialogDescription>
            </AlertDialogHeader>
            <AlertDialogFooter>
              <AlertDialogCancel>{t('common.cancel')}</AlertDialogCancel>
              <AlertDialogAction onClick={handleConfirmRollback}>
                {t('config.rollback')}
              </AlertDialogAction>
            </AlertDialogFooter>
          </AlertDialogContent>
        </AlertDialog>
      )}
    </>
  );
}
