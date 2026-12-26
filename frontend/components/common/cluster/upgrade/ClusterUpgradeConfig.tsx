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

import {type ReactNode, useEffect, useMemo, useState} from 'react';
import {useRouter} from 'next/navigation';
import {useTranslations} from 'next-intl';
import {toast} from '@/lib/toast';
import {ArrowLeft, CircleCheck, FileDiff, Merge, TriangleAlert} from 'lucide-react';
import {AnimatedSaveIcon as Save} from '@/components/icons/animated';
import {Alert as ArcAlert} from '@/components/arc/alert/alert';
import {Button} from '@/components/arc/button/button';
import {Badge} from '@/components/arc/badge/badge';
import {EmptyState} from '@/components/arc/empty-state/empty-state';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {Select} from '@/components/arc/select/select';
import {
  HelpPopover,
  TruncatedText,
  WorkspaceHeader,
} from '@/components/common/layout';
import {Textarea} from '@/components/ui/textarea';
import {Skeleton} from '@/components/ui/skeleton';
import {Tabs, TabsList, TabsTrigger} from '@/components/arc/tabs/tabs';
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
import services from '@/lib/services';
import {
  loadStUpgradeSession,
  patchStUpgradeSession,
} from '@/lib/st-upgrade-session';
import type {
  BlockingIssue,
  ConfigMergeFile,
  ConfigMergePlan,
  CreatePlanRequest,
} from '@/lib/services/st-upgrade';
import {cn} from '@/lib/utils';
import {UpgradeSteps} from './UpgradeSteps';
import {HelpHint} from '@/components/common/HelpHint';
import {DisabledReasonTooltip} from '@/components/common/DisabledReasonTooltip';
import {EnvironmentBadge} from '@/components/common/cluster/ClusterEnvironment';
import type {ClusterInfo} from '@/lib/services/cluster/types';
import {
  buildMergeEditorRows,
  getIssueCategoryLabel,
  getMergeFileKey,
  normalizeMergePlan,
  rebuildMergeFileFromRows,
  unifyConfigVariants,
} from './utils';

interface ClusterUpgradeConfigProps {
  clusterId: number;
  clusterEnvironment?: string;
}

type ConflictSource = 'old' | 'new';
type MergeFileState = 'manual_pending' | 'manual_resolved' | 'no_difference';

type TranslateFn = (
  key: string,
  values?: Record<string, string | number>,
) => string;

interface MergeFileSummary {
  state: MergeFileState;
  badgeKey: string;
  titleKey: string;
}

export function ClusterUpgradeConfig({
  clusterId,
  clusterEnvironment,
}: ClusterUpgradeConfigProps) {
  const t = useTranslations('stUpgrade');
  const router = useRouter();
  const [cluster, setCluster] = useState<ClusterInfo | null>(null);

  const [request, setRequest] = useState<CreatePlanRequest | null>(null);
  const [mergePlan, setMergePlan] = useState<ConfigMergePlan | null>(null);
  const [selectedConfigType, setSelectedConfigType] = useState('');
  const [selectedFileKey, setSelectedFileKey] = useState('');
  const [unifyDialogOpen, setUnifyDialogOpen] = useState(false);
  const [creatingPlan, setCreatingPlan] = useState(false);
  const [highlightedRowId, setHighlightedRowId] = useState<string | null>(null);

  const [hydrated, setHydrated] = useState(false);

  const [blockedIssues, setBlockedIssues] = useState<BlockingIssue[]>([]);

  useEffect(() => {
    const session = loadStUpgradeSession(clusterId);
    if (!session?.request || !session.precheck?.config_merge_plan) {
      setHydrated(true);
      return;
    }

    const initialPlan =
      session.plan?.snapshot.config_merge_plan ||
      session.precheck.config_merge_plan;

    setRequest(session.request);
    setMergePlan(normalizeMergePlan(initialPlan));
    const initialFile =
      preferredFileForType(
        initialPlan.files,
        initialPlan.files[0]?.config_type || '',
      ) || initialPlan.files[0];
    setSelectedConfigType(initialFile?.config_type || '');
    setSelectedFileKey(initialFile ? getMergeFileKey(initialFile) : '');

    const sessionIssues = (session.precheck.issues || []).filter(
      (issue) => issue.blocking,
    );
    setBlockedIssues(sessionIssues);
    setHydrated(true);
  }, [clusterId]);

  useEffect(() => {
    if (clusterEnvironment !== undefined || !services.cluster?.getClusterSafe) {
      return;
    }
    let cancelled = false;
    void services.cluster
      .getClusterSafe(clusterId)
      .then((res) => {
        if (!cancelled && res?.success && res.data) {
          setCluster(res.data);
        }
      })
      .catch(() => undefined);
    return () => {
      cancelled = true;
    };
  }, [clusterEnvironment, clusterId]);

  const effectiveEnvironment = clusterEnvironment ?? cluster?.environment;

  useEffect(() => {
    if (!request || !mergePlan) {
      return;
    }

    const session = loadStUpgradeSession(clusterId);
    if (!session?.precheck) {
      return;
    }

    patchStUpgradeSession(clusterId, {
      request,
      precheck: {
        ...session.precheck,
        config_merge_plan: mergePlan,
      },
    });
  }, [clusterId, mergePlan, request]);

  useEffect(() => {
    if (!mergePlan?.files.length) {
      return;
    }

    const hasSelectedFile = mergePlan.files.some(
      (file) => getMergeFileKey(file) === selectedFileKey,
    );
    if (!hasSelectedFile) {
      const fallback =
        preferredFileForType(mergePlan.files, selectedConfigType) ||
        mergePlan.files[0];
      setSelectedConfigType(fallback.config_type);
      setSelectedFileKey(getMergeFileKey(fallback));
    }
  }, [mergePlan, selectedConfigType, selectedFileKey]);

  const configTypeGroups = useMemo(
    () => groupMergeFilesByType(mergePlan?.files || []),
    [mergePlan],
  );

  const selectedFile = useMemo(() => {
    const files = mergePlan?.files || [];
    return (
      files.find((file) => getMergeFileKey(file) === selectedFileKey) ||
      files.find((file) => file.config_type === selectedConfigType) ||
      files[0] ||
      null
    );
  }, [mergePlan, selectedConfigType, selectedFileKey]);

  const selectedTypeVariants = useMemo(
    () =>
      selectedFile
        ? mergePlan?.files.filter(
            (file) => file.config_type === selectedFile.config_type,
          ) || []
        : [],
    [mergePlan, selectedFile],
  );

  const selectedFileSummary = useMemo(
    () => (selectedFile ? getMergeFileSummary(selectedFile) : null),
    [selectedFile],
  );
  const selectedRows = useMemo(
    () => (selectedFile ? buildMergeEditorRows(selectedFile) : []),
    [selectedFile],
  );

  const unresolvedCount = mergePlan?.conflict_count || 0;

  const createPlanBlockedReason =
    unresolvedCount > 0 ? t('createPlanBlockedHint') : null;

  const handleSelectConfigType = (configType: string) => {
    setSelectedConfigType(configType);
    const preferred = mergePlan
      ? preferredFileForType(mergePlan.files, configType)
      : undefined;
    setSelectedFileKey(preferred ? getMergeFileKey(preferred) : '');
  };

  const updateMergeFile = (
    fileKey: string,
    updater: (current: ConfigMergeFile) => ConfigMergeFile,
  ) => {
    setMergePlan((currentPlan) => {
      if (!currentPlan) {
        return currentPlan;
      }

      const nextPlan = {
        ...currentPlan,
        files: currentPlan.files.map((file) =>
          getMergeFileKey(file) === fileKey ? updater(file) : file,
        ),
      };

      return normalizeMergePlan(nextPlan);
    });
  };

  useEffect(() => {
    if (!highlightedRowId) {
      return undefined;
    }

    const timer = window.setTimeout(() => {
      setHighlightedRowId(null);
    }, 1200);

    return () => {
      window.clearTimeout(timer);
    };
  }, [highlightedRowId]);

  const updateMergeRows = (
    fileKey: string,
    updater: (
      rows: ReturnType<typeof buildMergeEditorRows>,
    ) => ReturnType<typeof buildMergeEditorRows>,
  ) => {
    updateMergeFile(fileKey, (file) =>
      rebuildMergeFileFromRows(file, updater(buildMergeEditorRows(file))),
    );
  };

  const handleUseRowSource = (rowId: string, source: ConflictSource) => {
    if (!selectedFile) {
      return;
    }

    updateMergeRows(getMergeFileKey(selectedFile), (rows) =>
      rows.map((row) => {
        if (row.id !== rowId) {
          return row;
        }

        const nextValue = source === 'old' ? row.oldValue : row.newValue;
        const nextPresent =
          source === 'old'
            ? row.oldLineNumber !== null
            : row.newLineNumber !== null;

        return {
          ...row,
          resultValue: nextValue,
          resultPresent: nextPresent,
          resolved: true,
        };
      }),
    );
    setHighlightedRowId(rowId);
  };

  const handleApplyFileSource = (source: ConflictSource) => {
    if (!selectedFile) {
      return;
    }

    updateMergeRows(getMergeFileKey(selectedFile), (rows) =>
      rows.map((row) =>
        row.changed
          ? {
              ...row,
              resultValue: source === 'old' ? row.oldValue : row.newValue,
              resultPresent:
                source === 'old'
                  ? row.oldLineNumber !== null
                  : row.newLineNumber !== null,
              resolved: true,
            }
          : row,
      ),
    );

    toast.success(
      source === 'old' ? t('fileAppliedFromOld') : t('fileAppliedFromNew'),
    );
  };

  const handleEditRowValue = (rowId: string, value: string) => {
    if (!selectedFile) {
      return;
    }

    updateMergeRows(getMergeFileKey(selectedFile), (rows) =>
      rows.map((row) =>
        row.id === rowId
          ? {
              ...row,
              resultValue: value,
              resultPresent: true,
              resolved: true,
            }
          : row,
      ),
    );
  };

  const handleConfirmUnifyVariants = () => {
    if (!selectedFile) {
      return;
    }

    const configType = selectedFile.config_type;
    setMergePlan((currentPlan) =>
      currentPlan
        ? unifyConfigVariants(
            currentPlan,
            configType,
            getMergeFileKey(selectedFile),
          )
        : currentPlan,
    );
    setSelectedFileKey(configType);
    setUnifyDialogOpen(false);
    toast.success(t('unifyVariantsSuccess', {configType}));
  };

  const handleCreatePlan = async () => {
    if (!request || !mergePlan) {
      toast.error(t('missingDraft'));
      return;
    }
    if (unresolvedCount > 0) {
      toast.error(t('resolveConflictsBeforeCreatePlan'));
      return;
    }

    setCreatingPlan(true);
    try {
      const normalizedPlan = normalizeMergePlan(mergePlan);
      const result = await services.stUpgrade.createPlanSafe({
        ...request,
        config_merge_plan: normalizedPlan,
      });
      if (!result.success || !result.data) {
        toast.error(result.error || t('planCreateFailed'));
        return;
      }
      if (!result.data.plan) {
        const issues = (result.data.precheck?.issues || []).filter(
          (issue) => issue.blocking,
        );
        setBlockedIssues(issues);
        toast.warning(
          issues.length > 0
            ? t('planBlockedWithCount', {count: issues.length})
            : t('planBlocked'),
        );
        patchStUpgradeSession(clusterId, {
          clusterId,
          request,
          precheck: result.data.precheck,
          plan: undefined,
          task: undefined,
        });
        return;
      }

      setBlockedIssues([]);
      patchStUpgradeSession(clusterId, {
        clusterId,
        request,
        precheck: result.data.precheck,
        plan: result.data.plan,
        task: undefined,
      });
      toast.success(t('planCreated'));
      router.push(
        `/clusters/${clusterId}/upgrade/execute?planId=${result.data.plan.id}`,
      );
    } finally {
      setCreatingPlan(false);
    }
  };

  if (!hydrated) {
    return (
      <div
        className='upgrade-page arc-compact'
        data-testid='upgrade-config-page'
      >
        <WorkspaceHeader
          breadcrumbs={[
            {
              label: t('clusterDetailBreadcrumb'),
              href: `/clusters/${clusterId}`,
            },
            {
              label: t('prepareTitle'),
              href: `/clusters/${clusterId}/upgrade/prepare`,
            },
            {
              label: t('configTitle'),
            },
          ]}
          icon={<FileDiff />}
          title={t('configTitle')}
          subtitle={
            <span className='inline-flex flex-wrap items-center gap-1.5'>
              {effectiveEnvironment !== undefined ? (
                <EnvironmentBadge environment={effectiveEnvironment} />
              ) : null}
              <span>{t('configDescription')}</span>
            </span>
          }
        />
        <UpgradeSteps current='config' clusterId={clusterId} />
        <div className='rounded-(--radius-panel) border border-(--border) bg-card p-5 space-y-4'>
          <Skeleton className='h-9 w-80' />
          <div className='grid grid-cols-1 gap-4 border-t-[0.5px] border-border/80 pt-4 xl:grid-cols-3'>
            <Skeleton className='h-80 w-full' />
            <Skeleton className='h-80 w-full' />
            <Skeleton className='h-80 w-full' />
          </div>
        </div>
      </div>
    );
  }

  if (!request || !mergePlan) {
    return (
      <div
        className='upgrade-page arc-compact'
        data-testid='upgrade-config-page'
      >
        <WorkspaceHeader
          breadcrumbs={[
            {
              label: t('clusterDetailBreadcrumb'),
              href: `/clusters/${clusterId}`,
            },
            {
              label: t('prepareTitle'),
              href: `/clusters/${clusterId}/upgrade/prepare`,
            },
            {
              label: t('configTitle'),
            },
          ]}
          icon={<FileDiff />}
          title={t('configTitle')}
          subtitle={
            <span className='inline-flex flex-wrap items-center gap-1.5'>
              {effectiveEnvironment !== undefined ? (
                <EnvironmentBadge environment={effectiveEnvironment} />
              ) : null}
              <span>{t('configDescription')}</span>
            </span>
          }
        />
        <UpgradeSteps current='config' clusterId={clusterId} />
        <div className='rounded-(--radius-panel) border border-(--border) bg-card px-6 py-10'>
          <EmptyState
            icon={<FileDiff />}
            title={t('configTitle')}
            description={t('missingDraft')}
            action={
              <Button
                size='sm'
                onClick={() =>
                  router.push(`/clusters/${clusterId}/upgrade/prepare`)
                }
              >
                <ArrowLeft className='size-3.5' aria-hidden />
                {t('startFromPrepare')}
              </Button>
            }
          />
        </div>
      </div>
    );
  }

  return (
    <div
      className='upgrade-page arc-compact'
      data-testid='upgrade-config-page'
    >
      <WorkspaceHeader
        breadcrumbs={[
          {
            label: t('clusterDetailBreadcrumb'),
            href: `/clusters/${clusterId}`,
          },
          {
            label: t('prepareTitle'),
            href: `/clusters/${clusterId}/upgrade/prepare`,
          },
          {
            label: t('configTitle'),
          },
        ]}
        icon={<FileDiff />}
        title={t('configTitle')}
        subtitle={
          <span className='inline-flex flex-wrap items-center gap-1.5 tabular-nums'>
            <EnvironmentBadge environment={effectiveEnvironment} />
            <span>
              {t('targetVersion')}: {request.target_version}
            </span>
            <span>·</span>
            <span>
              {t('unresolvedConflicts')}: {unresolvedCount}
            </span>
            <Badge
              tone={unresolvedCount === 0 ? 'success' : 'warning'}
              outline
              dot
              size='sm'
            >
              {unresolvedCount === 0
                ? t('allConflictsResolved')
                : t('manualResolutionRequired')}
            </Badge>
            <HelpHint label={t('configTitle')} content={t('configDescription')} />
          </span>
        }
        actions={
          <div className='flex flex-wrap items-center gap-2'>
            <Button
              variant='secondary'
              size='sm'
              onClick={() =>
                router.push(`/clusters/${clusterId}/upgrade/prepare`)
              }
            >
              <ArrowLeft className='size-3.5' aria-hidden />
              {t('backToPrepare')}
            </Button>

            <DisabledReasonTooltip reason={createPlanBlockedReason}>
              <Button
                size='sm'
                data-testid='upgrade-config-create-plan'
                aria-disabled={createPlanBlockedReason ? 'true' : undefined}
                loading={!createPlanBlockedReason && creatingPlan}
                onClick={(event) => {
                  if (createPlanBlockedReason) {
                    event.preventDefault();
                    return;
                  }
                  void handleCreatePlan();
                }}
              >
                <Save className='size-3.5' aria-hidden />
                {creatingPlan ? t('creatingPlan') : t('createPlan')}
              </Button>
            </DisabledReasonTooltip>
          </div>
        }
      />

      <UpgradeSteps current='config' clusterId={clusterId} />

      {blockedIssues.length > 0 ? (
        <section
          className='overflow-hidden rounded-(--radius-panel) border border-amber-500/40 bg-card px-5 py-4'
          data-testid='upgrade-config-blocked-issues'
        >
          <div className='flex flex-wrap items-start justify-between gap-3 pb-3'>
            <div className='space-y-0.5'>
              <h2 className='flex items-center gap-2 text-sm font-semibold text-foreground'>
                <TriangleAlert className='size-4 text-amber-600' aria-hidden />
                {t('planBlockedIssuesTitle')}
              </h2>
              <p className='text-xs text-muted-foreground'>
                {t('planBlockedIssuesDescription')}
              </p>
            </div>
            <Button
              variant='secondary'
              size='sm'
              onClick={() =>
                router.push(`/clusters/${clusterId}/upgrade/prepare`)
              }
            >
              <ArrowLeft className='size-3.5' aria-hidden />
              {t('backToPrepare')}
            </Button>
          </div>
          <div className='divide-y-[0.5px] divide-border/70 border-t-[0.5px] border-border/80'>
            {blockedIssues.map((issue) => (
              <div
                key={`${issue.category}-${issue.code}-${issue.message}`}
                className='py-2.5 text-xs'
              >
                <div className='flex flex-wrap items-center gap-2'>
                  <Badge tone='danger' outline size='sm'>
                    {getIssueCategoryLabel(issue.category)}
                  </Badge>
                  <span className='font-mono font-medium text-foreground'>
                    {issue.code}
                  </span>
                </div>
                <div className='mt-1 text-muted-foreground'>{issue.message}</div>
              </div>
            ))}
          </div>
        </section>
      ) : null}

      <ArcAlert
        tone={unresolvedCount === 0 ? 'success' : 'warning'}
        title={
          unresolvedCount === 0
            ? t('configReadyToPlan')
            : t('configManualResolutionNotice')
        }
      />

      <section className='overflow-hidden rounded-(--radius-panel) border border-(--border) bg-card'>
        <div className='space-y-3 px-5 py-4'>
          <div className='flex flex-wrap items-center justify-between gap-2'>
            <h2 className='flex items-center gap-1.5 text-sm font-semibold text-foreground'>
              {t('mergePlanFiles')}
              <HelpPopover
                label={t('mergePlanFiles')}
                content={t('mergeGuide')}
                data-testid='upgrade-config-merge-guide-hint'
              />
            </h2>
            {selectedFile ? (
              <div className='flex items-center gap-2 text-xs text-muted-foreground'>
                {selectedFile.variant_key ? (
                  <Badge tone='neutral' outline size='sm'>
                    {variantLabel(
                      selectedFile,
                      Math.max(
                        0,
                        selectedTypeVariants.findIndex(
                          (file) =>
                            getMergeFileKey(file) ===
                            getMergeFileKey(selectedFile),
                        ),
                      ),
                      t,
                    )}
                  </Badge>
                ) : null}
                <TruncatedText
                  text={selectedFile.target_path}
                  mode='path'
                  mono
                  className='max-w-[360px]'
                />
                <Badge
                  tone={selectedFile.conflict_count > 0 ? 'danger' : 'success'}
                  outline
                  dot
                  size='sm'
                >
                  {getFileBadgeLabel(selectedFile, t)}
                </Badge>
              </div>
            ) : null}
          </div>

          {mergePlan.files.length === 0 ? (
            <EmptyState
              icon={<FileDiff />}
              title={t('noConfigFiles')}
              description={t('mergeGuide')}
            />
          ) : (
            <Tabs
              value={selectedConfigType}
              onValueChange={handleSelectConfigType}
            >
              <TabsList aria-label={t('mergePlanFiles')}>
                {configTypeGroups.map((variants) => {
                  const configType = variants[0].config_type;
                  const totalConflicts = variants.reduce(
                    (sum, file) => sum + file.conflict_count,
                    0,
                  );
                  return (
                    <TabsTrigger key={configType} value={configType}>
                      <span>{configType}</span>
                      {variants.length > 1 ? (
                        <Badge
                          tone={totalConflicts > 0 ? 'warning' : 'neutral'}
                          outline
                          size='sm'
                        >
                          {t('variantCountBadge', {count: variants.length})}
                        </Badge>
                      ) : null}

                      {totalConflicts > 0 ? (
                        <Badge
                          tone='danger'
                          outline
                          size='sm'
                          title={`${totalConflicts} ${t('pendingResolution')}`}
                        >
                          {totalConflicts}
                        </Badge>
                      ) : (
                        <Badge tone='success' outline size='sm'>
                          {getTypeGroupBadgeLabel(variants, t)}
                        </Badge>
                      )}
                    </TabsTrigger>
                  );
                })}
              </TabsList>
            </Tabs>
          )}
        </div>

        {selectedFile && selectedTypeVariants.length > 1 ? (
          <div
            className='flex flex-wrap items-center justify-between gap-3 border-t-[0.5px] border-border/80 bg-muted/15 px-5 py-3'
            data-testid='upgrade-config-variant-bar'
          >
            <div className='flex flex-wrap items-center gap-x-3 gap-y-2'>
              {selectedTypeVariants.length <= 5 ? (
                <SegmentedControl
                  value={getMergeFileKey(selectedFile)}
                  onValueChange={setSelectedFileKey}
                  label={t('variantTargetNodes')}
                  options={selectedTypeVariants.map((variant, index) => ({
                    value: getMergeFileKey(variant),
                    label: variantLabel(variant, index, t),
                    accessory: (
                      <VariantSegmentAccessory variant={variant} t={t} />
                    ),
                    testId: `upgrade-config-variant-${variant.variant_key || index}`,
                  }))}
                />
              ) : (
                <Select
                  aria-label={t('variantTargetNodes')}
                  value={getMergeFileKey(selectedFile)}
                  onValueChange={setSelectedFileKey}
                  options={selectedTypeVariants.map((variant, index) => ({
                    value: getMergeFileKey(variant),
                    label: `${variantLabel(variant, index, t)} · ${t('variantNodesCount', {count: variant.host_ids?.length || 0})}`,
                  }))}
                />
              )}
              <span className='inline-flex flex-wrap items-center gap-1.5 text-xs text-muted-foreground'>
                <span>{t('variantTargetNodes')}</span>
                {variantTargetLabels(selectedFile).map((label) => (
                  <span
                    key={label}
                    className='rounded-md bg-muted/50 px-2 py-0.5 font-mono text-[11px] whitespace-nowrap text-foreground'
                  >
                    {label}
                  </span>
                ))}
              </span>
            </div>
            <Button
              variant='secondary'
              size='sm'
              data-testid='upgrade-config-unify-variants'
              onClick={() => setUnifyDialogOpen(true)}
            >
              <Merge className='size-3.5' aria-hidden />
              {t('unifyVariantsAction')}
            </Button>
          </div>
        ) : null}

        {selectedFile ? (
          <div className='border-t-[0.5px] border-border/80'>
            {selectedFileSummary &&
            selectedFileSummary.state !== 'manual_pending' ? (
              <div className='flex items-center gap-2 border-b-[0.5px] border-border/80 bg-emerald-500/5 px-5 py-2.5 text-xs font-medium text-emerald-700 dark:text-emerald-300'>
                <CircleCheck className='size-3.5 shrink-0' aria-hidden />
                <span>{t(selectedFileSummary.titleKey)}</span>
              </div>
            ) : null}

            {selectedRows.length === 0 ? (
              <div className='px-6 py-8'>
                <EmptyState
                  icon={<FileDiff />}
                  title={t('noConflicts')}
                  description={t('noConfigFiles')}
                />
              </div>
            ) : (
              <div className='overflow-x-auto'>
                <div className='min-w-[1180px]'>
                  <div className='grid grid-cols-[minmax(0,1fr)_7.5rem_minmax(0,1fr)_7.5rem_minmax(0,1fr)] border-b-[0.5px] border-border/80 bg-muted/20'>
                    <PaneHeader
                      title={t('localConfig')}
                      action={
                        <Button
                          size='sm'
                          variant='secondary'
                          onClick={() => handleApplyFileSource('old')}
                        >
                          {t('applyOldFile')}
                        </Button>
                      }
                    />
                    <div className='border-x-[0.5px] border-border/70' />
                    <PaneHeader
                      title={t('mergedResult')}
                      hint={t('mergedResultDescription')}
                    />
                    <div className='border-x-[0.5px] border-border/70' />
                    <PaneHeader
                      title={t('targetConfig')}
                      action={
                        <Button
                          size='sm'
                          variant='secondary'
                          onClick={() => handleApplyFileSource('new')}
                        >
                          {t('applyNewFile')}
                        </Button>
                      }
                    />
                  </div>
                  {selectedRows.map((row) => (
                    <MergeEditorRowItem
                      key={row.id}
                      row={row}
                      highlighted={highlightedRowId === row.id}
                      t={t}
                      onUseOld={() => handleUseRowSource(row.id, 'old')}
                      onUseNew={() => handleUseRowSource(row.id, 'new')}
                      onChangeResult={(value) =>
                        handleEditRowValue(row.id, value)
                      }
                    />
                  ))}
                </div>
              </div>
            )}
          </div>
        ) : null}
      </section>

      <AlertDialog open={unifyDialogOpen} onOpenChange={setUnifyDialogOpen}>
        <AlertDialogContent className='sm:max-w-lg'>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {t('unifyVariantsConfirmTitle', {
                configType: selectedFile?.config_type || '',
              })}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {t('unifyVariantsConfirmDescription', {
                configType: selectedFile?.config_type || '',
                count: selectedTypeVariants.length,
              })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t('unifyVariantsCancel')}</AlertDialogCancel>
            <AlertDialogAction
              data-testid='upgrade-config-unify-confirm'
              onClick={handleConfirmUnifyVariants}
            >
              {t('unifyVariantsConfirmAction')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}

interface PaneHeaderProps {
  title: string;
  hint?: string;
  action?: ReactNode;
}

function PaneHeader({title, hint, action}: PaneHeaderProps) {
  return (
    <div className='flex min-h-11 items-center justify-between gap-2 px-3 py-2'>
      <div className='flex items-center gap-1.5 text-xs font-semibold text-foreground'>
        {title}
        {hint ? (
          <HelpHint
            label={title}
            content={hint}
            data-testid='upgrade-config-pane-hint'
          />
        ) : null}
      </div>
      {action}
    </div>
  );
}

interface MergeEditorRowItemProps {
  row: ReturnType<typeof buildMergeEditorRows>[number];
  highlighted: boolean;
  t: TranslateFn;
  onUseOld: () => void;
  onUseNew: () => void;
  onChangeResult: (value: string) => void;
}

function MergeEditorRowItem({
  row,
  highlighted,
  t,
  onUseOld,
  onUseNew,
  onChangeResult,
}: MergeEditorRowItemProps) {
  return (
    <div
      className={cn(
        'grid grid-cols-[minmax(0,1fr)_7.5rem_minmax(0,1fr)_7.5rem_minmax(0,1fr)] items-stretch border-b-[0.5px] border-border/70 last:border-b-0',
        row.changed ? 'bg-amber-500/[0.03]' : 'bg-background',
      )}
    >
      <CodeLineCell
        lineNumber={row.oldLineNumber}
        value={row.oldValue}
        variant={row.changed ? 'old' : 'neutral'}
      />
      <RowActionCell
        visible={row.changed}
        label={t('acceptOld')}
        onClick={onUseOld}
      />
      <ResultLineCell
        row={row}
        highlighted={highlighted}
        pendingLabel={t('pendingResolution')}
        removedLabel={t('removedLineLabel')}
        onChange={onChangeResult}
      />
      <RowActionCell
        visible={row.changed}
        label={t('acceptNew')}
        onClick={onUseNew}
      />
      <CodeLineCell
        lineNumber={row.newLineNumber}
        value={row.newValue}
        variant={row.changed ? 'new' : 'neutral'}
      />
    </div>
  );
}

interface RowActionCellProps {
  visible: boolean;
  label: string;
  onClick: () => void;
}

function RowActionCell({visible, label, onClick}: RowActionCellProps) {
  return (
    <div className='flex items-stretch justify-center border-x-[0.5px] border-border/70 bg-muted/15 p-2'>
      {visible ? (
        <Button size='sm' variant='secondary' onClick={onClick}>
          {label}
        </Button>
      ) : (
        <div className='w-full' />
      )}
    </div>
  );
}

interface CodeLineCellProps {
  lineNumber: number | null;
  value: string;
  variant: 'old' | 'new' | 'neutral';
}

function CodeLineCell({lineNumber, value, variant}: CodeLineCellProps) {
  return (
    <div
      className={cn(
        'grid grid-cols-[52px_minmax(0,1fr)] font-mono text-xs',
        variant === 'old' && 'bg-rose-500/10',
        variant === 'new' && 'bg-emerald-500/10',
      )}
    >
      <div className='border-r-[0.5px] border-border/70 px-2 py-2 text-right text-[11px] leading-5 text-muted-foreground tabular-nums'>
        {lineNumber || ''}
      </div>
      <div className='overflow-x-auto px-3 py-2 whitespace-pre-wrap break-words leading-5'>
        {value || ' '}
      </div>
    </div>
  );
}

interface ResultLineCellProps {
  row: ReturnType<typeof buildMergeEditorRows>[number];
  highlighted: boolean;
  pendingLabel: string;
  removedLabel: string;
  onChange: (value: string) => void;
}

function ResultLineCell({
  row,
  highlighted,
  pendingLabel,
  removedLabel,
  onChange,
}: ResultLineCellProps) {
  return (
    <div
      className={cn(
        'grid grid-cols-[52px_minmax(0,1fr)] font-mono text-xs',
        !row.changed && 'bg-muted/10',
        row.changed && !row.resolved && 'bg-amber-500/10',
        highlighted && 'bg-primary/10 transition-colors',
      )}
    >
      <div className='border-r-[0.5px] border-border/70 px-2 py-2 text-right text-[11px] leading-5 text-muted-foreground tabular-nums'>
        {row.resultLineNumber}
      </div>
      <div className='px-3 py-1.5'>
        {!row.resultPresent && row.resolved ? (
          <div className='py-1 text-xs italic text-muted-foreground'>
            {removedLabel}
          </div>
        ) : (
          <Textarea
            value={row.resultPresent ? row.resultValue : ''}
            onChange={(event) => onChange(event.target.value)}
            placeholder={row.changed ? pendingLabel : ''}
            className='min-h-[44px] resize-none border-0 bg-transparent px-0 py-1 font-mono text-xs leading-5 shadow-none focus-visible:ring-0'
          />
        )}
      </div>
    </div>
  );
}

function preferredFileForType(
  files: ConfigMergeFile[],
  configType: string,
): ConfigMergeFile | undefined {
  const typeFiles = files.filter((file) => file.config_type === configType);
  return typeFiles.find((file) => file.conflict_count > 0) || typeFiles[0];
}

function groupMergeFilesByType(files: ConfigMergeFile[]): ConfigMergeFile[][] {
  const groups: ConfigMergeFile[][] = [];
  const indexByType = new Map<string, number>();
  files.forEach((file) => {
    const existing = indexByType.get(file.config_type);
    if (existing === undefined) {
      indexByType.set(file.config_type, groups.length);
      groups.push([file]);
      return;
    }
    groups[existing].push(file);
  });
  return groups;
}

function variantLabel(
  file: ConfigMergeFile,
  index: number,
  t: TranslateFn,
): string {
  return file.is_default || file.variant_key === 'default'
    ? t('variantDefaultLabel')
    : t('variantNumberLabel', {index: index + 1});
}

function variantTargetLabels(file: ConfigMergeFile): string[] {
  if (file.host_names?.length) {
    return file.host_names;
  }
  return (file.host_ids || []).map((id) => String(id));
}

function VariantSegmentAccessory({
  variant,
  t,
}: {
  variant: ConfigMergeFile;
  t: TranslateFn;
}) {
  return (
    <span className='inline-flex items-center gap-1.5 tabular-nums'>
      <span className='text-muted-foreground'>
        {t('variantNodesCount', {count: variant.host_ids?.length || 0})}
      </span>
      {variant.conflict_count > 0 ? (
        <Badge tone='danger' outline size='sm'>
          {variant.conflict_count}
        </Badge>
      ) : null}
    </span>
  );
}

function getTypeGroupBadgeLabel(
  variants: ConfigMergeFile[],
  t: TranslateFn,
): string {
  const allNoDifference = variants.every(
    (file) => getMergeFileSummary(file).state === 'no_difference',
  );
  return allNoDifference ? t('noConflict') : t('resolved');
}

function getFileBadgeLabel(file: ConfigMergeFile, t: TranslateFn): string {
  if (file.conflict_count > 0) {
    return `${file.conflict_count} ${t('pendingResolution')}`;
  }

  const summary = getMergeFileSummary(file);
  return t(summary.badgeKey);
}

function getMergeFileSummary(file: ConfigMergeFile): MergeFileSummary {
  if (file.conflict_count > 0) {
    return {
      state: 'manual_pending',
      badgeKey: 'pendingResolution',
      titleKey: 'configManualResolutionNotice',
    };
  }

  if (buildMergeEditorRows(file).some((row) => row.changed)) {
    return {
      state: 'manual_resolved',
      badgeKey: 'resolved',
      titleKey: 'manualMergeResolvedTitle',
    };
  }

  return {
    state: 'no_difference',
    badgeKey: 'noConflict',
    titleKey: 'noDifferenceTitle',
  };
}
