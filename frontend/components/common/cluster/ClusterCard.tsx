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

import {EnvironmentBadge} from '@/components/common/cluster/ClusterEnvironment';
import type {RefObject} from 'react';
import {useRouter} from 'next/navigation';
import {useTranslations} from 'next-intl';
import {motion} from 'motion/react';
import {
  AnimatedArrowUpRightIcon as ArrowUpRight,
  AnimatedCircleArrowUpIcon as CircleArrowUp,
  AnimatedMoreHorizontalIcon as MoreHorizontal,
  AnimatedPencilIcon as Pencil,
  AnimatedPlayIcon as Play,
  AnimatedRotateCcwIcon as RotateCcw,
  AnimatedServerIcon as Server,
  AnimatedSquareIcon as Square,
  AnimatedTrash2Icon as Trash2,
} from '@/components/icons/animated';
import {Button} from '@/components/arc/button/button';
import {Checkbox} from '@/components/arc/checkbox/checkbox';
import {
  DropdownMenu,
  type DropdownItem,
} from '@/components/arc/dropdown-menu/dropdown-menu';
import {NeutralChip, SoftChip, TruncatedText} from '@/components/common/layout';
import {useViewMorph, type ViewMorph} from '@/lib/animations/view-morph';
import {
  getClusterCapabilitiesFromCluster,
  getClusterK8sImage,
  getClusterK8sNamespace,
} from '@/lib/cluster-capabilities';
import {
  OperationType,
  type ClusterInfo,
} from '@/lib/services/cluster/types';
import {cn} from '@/lib/utils';
import {ClusterStatusChip} from './ClusterStatusChip';
import {getClusterActionFlags} from './useClusterLifecycle';

export interface ClusterCardProps {
  cluster: ClusterInfo;
  active?: boolean;
  selected?: boolean;
  isDefault?: boolean;
  operating?: boolean;
  morph?: ViewMorph;
  flyOrigin?: RefObject<HTMLElement | null>;
  onSelect: (cluster: ClusterInfo) => void;
  onToggleSelect?: (cluster: ClusterInfo, selected: boolean) => void;
  onEdit: (cluster: ClusterInfo) => void;
  onUpgrade?: (cluster: ClusterInfo) => void;
  onLifecycle: (cluster: ClusterInfo, operation: OperationType) => void;
  onDelete: (cluster: ClusterInfo) => void;
}

export function ClusterCard({
  cluster,
  active = false,
  selected = false,
  isDefault = false,
  operating = false,
  morph: morphProp,
  flyOrigin,
  onSelect,
  onToggleSelect,
  onEdit,
  onUpgrade,
  onLifecycle,
  onDelete,
}: ClusterCardProps) {
  const t = useTranslations();
  const router = useRouter();
  const fallbackMorph = useViewMorph('clusters');
  const morph = morphProp ?? fallbackMorph;

  const {canStart, canStop, canRestart, canDelete} =
    getClusterActionFlags(cluster);
  const caps = getClusterCapabilitiesFromCluster(cluster);
  const modeKey = `cluster.modes.${cluster.deployment_mode}`;
  const modeLabel = t.has(modeKey) ? t(modeKey) : cluster.deployment_mode;
  const k8sImage = caps.isKubernetes ? getClusterK8sImage(cluster) : '';
  const k8sNamespace = caps.isKubernetes ? getClusterK8sNamespace(cluster) : '';
  const totalNodes = cluster.node_count ?? 0;
  const onlineNodes = cluster.online_nodes ?? 0;
  const hasOfflineNodes =
    caps.hasPersistentNodes && totalNodes > 0 && onlineNodes < totalNodes;

  const openPrimaryEntry = () => {
    if (caps.isK8sAppTemplate) {
      onSelect(cluster);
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
            onSelect: () => {
              if (onUpgrade) {
                onUpgrade(cluster);
                return;
              }
              if (caps.isKubernetes) {
                router.push(`/clusters/${cluster.id}?tab=ops&view=upgrades`);
                return;
              }
              router.push(`/clusters/${cluster.id}/upgrade/prepare`);
            },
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

  const handleOpen = (el: HTMLElement | null) => {
    if (flyOrigin) {
      flyOrigin.current = el;
    }
    onSelect(cluster);
  };

  return (
    <motion.div
      layout={morph.layout}
      layoutId={morph.id(String(cluster.id))}
      layoutDependency={morph.layoutDependency}
      transition={morph.transition}
      role='button'
      tabIndex={0}
      aria-pressed={active}
      data-testid={`cluster-card-${cluster.id}`}
      onClick={(e) => {
        if (
          (e.target as HTMLElement).closest(
            'button, a, input, select, [role="menu"], [role="menuitem"], [role="checkbox"], [data-card-select]',
          )
        ) {
          return;
        }
        handleOpen(e.currentTarget);
      }}
      onKeyDown={(e) => {
        if (
          (e.target as HTMLElement).closest(
            '[role="checkbox"], [data-card-select]',
          )
        ) {
          return;
        }
        if (e.key === 'Enter' || e.key === ' ') {
          e.preventDefault();
          handleOpen(e.currentTarget);
        }
      }}
      className={cn(
        'group flex min-w-0 cursor-pointer flex-col rounded-(--radius-panel) border bg-card text-left transition-colors duration-150 focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-(--accent)',
        active
          ? 'border-(--accent) bg-(--accent-subtle)/40 shadow-[inset_0_0_0_1px_var(--accent)]'
          : 'border-(--border) hover:bg-muted/30',
      )}
    >
      <div className='flex flex-1 flex-col gap-3 px-4 pt-4 pb-3.5'>
        <div className='flex items-start justify-between gap-2'>
          {onToggleSelect ? (
            <div
              data-card-select
              className='shrink-0 pt-0.5'
              onClick={(e) => e.stopPropagation()}
              onKeyDown={(e) => e.stopPropagation()}
            >
              <Checkbox
                checked={selected}
                onCheckedChange={(v) => onToggleSelect(cluster, v === true)}
                aria-label={t('cluster.selectRow', {name: cluster.name})}
              />
            </div>
          ) : null}
          <div className='min-w-0 flex-1 space-y-1'>
            <div className='flex min-w-0 flex-wrap items-center gap-1.5'>
              <motion.span
                layout={morph.positionLayout}
                layoutId={morph.id(String(cluster.id), 'title')}
                layoutDependency={morph.layoutDependency}
                transition={morph.transition}
                className='block min-w-0 max-w-full flex-1'
              >
                <TruncatedText
                  text={cluster.name}
                  className='text-sm font-semibold text-foreground'
                  detailName
                />
              </motion.span>
              <span className='shrink-0'>
                <EnvironmentBadge environment={cluster.environment} />
              </span>
              {isDefault ? (
                <NeutralChip>{t('cluster.defaultBadge')}</NeutralChip>
              ) : null}
              {cluster.config_error ? (
                <span data-testid={`cluster-config-error-${cluster.id}`}>
                  <SoftChip tone='amber'>
                    {t('cluster.list.configReadFailed')}
                  </SoftChip>
                </span>
              ) : null}
            </div>
            <TruncatedText
              text={
                cluster.description ||
                (caps.isK8sAppTemplate ? k8sImage : '') ||
                cluster.cluster_code ||
                `#${cluster.id}`
              }
              mode={
                !cluster.description && caps.isK8sAppTemplate && k8sImage
                  ? 'image'
                  : 'end'
              }
              className='text-xs text-muted-foreground'
            />
          </div>
          <div
            className='shrink-0'
            onClick={(e) => e.stopPropagation()}
            onKeyDown={(e) => e.stopPropagation()}
          >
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
        </div>

        <div className='flex flex-wrap items-center gap-2 pt-0.5'>
          <motion.span
            layout={morph.positionLayout}
            layoutId={morph.id(String(cluster.id), 'status')}
            layoutDependency={morph.layoutDependency}
            transition={morph.transition}
            className='inline-flex'
          >
            <ClusterStatusChip cluster={cluster} />
          </motion.span>
          <NeutralChip>{caps.deployModeLabel}</NeutralChip>
          {caps.isK8sAppTemplate ? (
            <SoftChip tone='blue'>{t('cluster.k8s.appTemplateBadge')}</SoftChip>
          ) : caps.isK8sAppInstance ? (
            <>
              <SoftChip tone='amber'>
                {t('cluster.k8s.appInstanceBadge')}
              </SoftChip>
              {cluster.source_job_instance_id ? (
                <button
                  type='button'
                  data-testid={`cluster-card-instance-job-${cluster.id}`}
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
          ) : (
            <motion.span
              layout={morph.positionLayout}
              layoutId={morph.id(String(cluster.id), 'mode')}
              layoutDependency={morph.layoutDependency}
              transition={morph.transition}
              className='inline-flex'
            >
              <NeutralChip>{modeLabel}</NeutralChip>
            </motion.span>
          )}
          {cluster.version ? (
            <span className='font-mono text-xs text-muted-foreground tabular-nums'>
              v{cluster.version}
            </span>
          ) : null}
        </div>
      </div>

      <motion.div
        initial={morph.morphing ? {opacity: 0} : false}
        animate={{opacity: 1}}
        transition={morph.fadeTransition}
        className='flex items-center justify-between gap-2 border-t-[0.5px] border-border/80 px-4 py-2.5'
        onClick={(e) => e.stopPropagation()}
        onKeyDown={(e) => e.stopPropagation()}
      >
        <div className='flex min-w-0 items-center gap-1.5 text-xs tabular-nums'>
          <Server
            className='size-3.5 shrink-0 text-muted-foreground'
            aria-hidden
          />
          {caps.hasPersistentNodes ? (
            <>
              <span
                className={cn(
                  'font-medium',
                  hasOfflineNodes
                    ? 'text-rose-600 dark:text-rose-400'
                    : 'text-foreground',
                )}
              >
                {onlineNodes}
              </span>
              <span className='text-muted-foreground'>
                / {totalNodes} {t('cluster.nodes')}
              </span>
            </>
          ) : (
            <TruncatedText
              text={
                k8sNamespace ||
                (caps.isK8sAppTemplate
                  ? t('cluster.k8s.appTemplateNoNodesShort')
                  : '')
              }
              mono
              className='min-w-0 text-muted-foreground'
            />
          )}
        </div>

        <Button
          type='button'
          variant='ghost'
          size='sm'
          onClick={openPrimaryEntry}
        >
          {caps.isK8sAppTemplate
            ? t('cluster.k8s.manageTemplate')
            : t('cluster.list.openConsole')}
          <ArrowUpRight className='size-3.5' aria-hidden />
        </Button>
      </motion.div>
    </motion.div>
  );
}
