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

import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from 'react';
import {useTranslations} from 'next-intl';
import {
  AnimatedHistoryIcon as History,
  AnimatedPlusIcon as Plus,
} from '@/components/icons/animated';
import {toast} from '@/lib/toast';
import {useAuth} from '@/hooks/use-auth';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {Badge} from '@/components/arc/badge/badge';
import {Button} from '@/components/arc/button/button';
import {useDrawerItem} from '@/components/arc/drawer/drawer';
import {EmptyState} from '@/components/arc/empty-state/empty-state';
import {SearchField} from '@/components/arc/search-field/search-field';
import {Switch} from '@/components/arc/switch/switch';
import {
  EnvironmentBadge,
  environmentFilterToParam,
  normalizeEnvironment,
  type EnvironmentFilterValue,
} from '@/components/common/cluster/ClusterEnvironment';
import {DisabledReasonTooltip} from '@/components/common/DisabledReasonTooltip';
import {TableCard} from '@/components/common/layout/TableCard';
import {Dialog, DialogContent} from '@/components/arc/dialog/dialog';
import services from '@/lib/services';
import {useLocale} from '@/lib/i18n';
import {resolvePreferredClusterId} from '@/lib/cluster-preference';
import type {
  InspectionAutoPolicy,
  InspectionConditionTemplate,
  DiagnosticsClusterOption,
} from '@/lib/services/diagnostics';
import type {AlertRuleCatalogItem} from '@/lib/services/monitoring/types';
import {cn} from '@/lib/utils';
import {DiagnosticsEnvClusterFilter} from '../DiagnosticsClusterFilter';
import {
  clusterMatchesEnvironment,
  isPolicyAdminLocked,
  resolveClusterEnvironment,
} from '../diagnostics-env-utils';
import {PolicyFormBody} from './PolicyFormBody';
import {INVALID_REASON_CODES} from './policy-form-utils';
import {describePolicySentence} from './policy-describe';
import {minutesAgo, formatAgo} from '../../monitoring/monitoring-utils';
import {DirtyCloseDialog, useBeforeUnload} from '@/components/common/layout';
import {DetailHost, useDetailNarrow} from '@/components/common/layout';
import {NeutralChip, TruncatedText} from '@/components/common/layout';
import layout from '@/components/common/layout/list-detail.module.css';

const PAGE_SIZE = 10;
type PolicyStatusFilter = 'all' | 'enabled' | 'invalid';

type DiscardTarget = number | '__new__' | 'close' | {recordsFor: number};

export interface PoliciesPanelProps {
  environment?: EnvironmentFilterValue;
  onEnvironmentChange?: (environment: EnvironmentFilterValue) => void;
  clusterId?: number;
  clusterOptions: DiagnosticsClusterOption[];

  onDirtyChange?: (dirty: boolean) => void;

  viewSwitch?: ReactNode;

  focusPolicyId?: number;

  onSelectPolicy?: (policyId: number | null) => void;

  onViewRecords?: (policyId: number) => void;

  onClusterChange?: (clusterId: number | undefined) => void;
}

export function PoliciesPanel({
  environment = 'all',
  onEnvironmentChange,
  clusterId,
  clusterOptions,
  onDirtyChange,
  viewSwitch,
  focusPolicyId,
  onSelectPolicy,
  onViewRecords,
  onClusterChange,
}: PoliciesPanelProps) {
  const t = useTranslations('diagnosticsCenter.autoPolicies');
  const commonT = useTranslations('common');
  const tMonitoring = useTranslations('monitoring');
  const {locale} = useLocale();
  const {user} = useAuth();
  const isAdmin = Boolean(user?.is_admin);
  const narrow = useDetailNarrow();
  const environmentParam = environmentFilterToParam(environment);

  const [policies, setPolicies] = useState<InspectionAutoPolicy[]>([]);
  const [templates, setTemplates] = useState<InspectionConditionTemplate[]>([]);
  const [ruleCatalog, setRuleCatalog] = useState<AlertRuleCatalogItem[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [editKey, setEditKey] = useState<number | '__new__' | null>(null);
  const [formDirty, setFormDirty] = useState(false);
  const [discardTarget, setDiscardTarget] = useState<DiscardTarget | null>(
    null,
  );
  const [query, setQuery] = useState('');
  const [statusFilter, setStatusFilter] = useState<PolicyStatusFilter>('all');
  const searchRef = useRef<HTMLInputElement>(null);

  const flyOriginRef = useRef<HTMLElement | null>(null);

  useBeforeUnload(formDirty && editKey !== null);
  useEffect(() => {
    onDirtyChange?.(formDirty && editKey !== null);
  }, [formDirty, editKey, onDirtyChange]);

  const editingPolicy = policies.find((p) => p.id === editKey) ?? null;
  const drawerOpen = editKey !== null && editKey !== '__new__';
  const drawerPolicy = useDrawerItem(editingPolicy);

  const syncPolicySelection = useCallback(
    (key: number | '__new__' | null) => {
      onSelectPolicy?.(typeof key === 'number' ? key : null);
    },
    [onSelectPolicy],
  );

  const requestEdit = useCallback(
    (key: number | '__new__' | null) => {
      if (key === editKey) {
        return;
      }
      if (formDirty && editKey !== null) {
        setDiscardTarget(key ?? 'close');
        return;
      }
      setEditKey(key);
      setDiscardTarget(null);
      syncPolicySelection(key);
    },
    [formDirty, editKey, syncPolicySelection],
  );

  const discardAndCommit = useCallback(() => {
    const target = discardTarget;
    setDiscardTarget(null);
    setFormDirty(false);
    if (target && typeof target === 'object') {
      onViewRecords?.(target.recordsFor);
      return;
    }
    const next = target && target !== 'close' ? target : null;
    setEditKey(next);
    syncPolicySelection(next);
  }, [discardTarget, onViewRecords, syncPolicySelection]);

  useEffect(() => {
    if (!formDirty) {
      setDiscardTarget(null);
    }
  }, [formDirty]);

  const load = useCallback(async () => {
    const [policiesResult, templatesResult, catalogResult] = await Promise.all([
      services.diagnostics.listAutoPoliciesSafe({
        page_size: 100,
        environment: environmentParam,
      }),
      services.diagnostics.listBuiltinConditionTemplatesSafe(),
      services.monitoring.getAlertRuleCatalogSafe(locale),
    ]);
    if (policiesResult.success && policiesResult.data) {
      setPolicies(policiesResult.data.items || []);
      setError(null);
    } else {
      setError(policiesResult.error || t('loadPoliciesError'));
    }
    if (templatesResult.success && templatesResult.data) {
      setTemplates(templatesResult.data);
    }
    if (catalogResult.success && catalogResult.data) {
      setRuleCatalog(catalogResult.data);
    }
    setLoading(false);
  }, [environmentParam, t, locale]);

  useEffect(() => {
    void load();
  }, [load]);

  const retryLoad = useCallback(() => {
    setError(null);
    setLoading(true);
    void load();
  }, [load]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const el = e.target as HTMLElement | null;
      if (
        e.key === '/' &&
        !el?.closest('input, textarea, select, [contenteditable="true"]')
      ) {
        e.preventDefault();
        searchRef.current?.focus();
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, []);

  const focusedRef = useRef<number | null>(null);
  useEffect(() => {
    if (loading || !focusPolicyId || focusPolicyId === focusedRef.current) {
      return;
    }
    if (policies.some((p) => p.id === focusPolicyId)) {
      focusedRef.current = focusPolicyId;
      requestEdit(focusPolicyId);
    }
  }, [loading, focusPolicyId, policies, requestEdit]);

  const requestViewRecords = useCallback(
    (policyId: number) => {
      if (formDirty && editKey !== null) {
        setDiscardTarget({recordsFor: policyId});
        return;
      }
      onViewRecords?.(policyId);
    },
    [formDirty, editKey, onViewRecords],
  );

  const scopeLabel = useCallback(
    (policy: InspectionAutoPolicy) =>
      policy.cluster_id === 0
        ? t('scopeGlobal')
        : (clusterOptions.find((c) => c.cluster_id === policy.cluster_id)
            ?.cluster_name ?? t('scopeCluster', {id: policy.cluster_id})),
    [clusterOptions, t],
  );

  const invalidReasonText = useCallback(
    (policy: InspectionAutoPolicy) =>
      t(
        `invalidReasons.${INVALID_REASON_CODES.has(policy.invalid_reason) ? policy.invalid_reason : 'unknown'}`,
        {detail: policy.invalid_detail ?? ''},
      ),
    [t],
  );

  const scoped = useMemo(() => {
    const selectedClusterEnv = clusterId
      ? normalizeEnvironment(resolveClusterEnvironment(clusterOptions, clusterId))
      : '';
    return policies.filter((p) => {
      const policyEnv = normalizeEnvironment(p.environment);
      const isGlobal = p.cluster_id === 0 && !policyEnv;
      if (environmentParam) {
        if (isGlobal) {
          return true;
        }
        if (p.cluster_id === 0) {
          if (environmentParam === 'unset') {
            return !policyEnv;
          }
          return policyEnv === environmentParam;
        }
        const clusterEnv = resolveClusterEnvironment(
          clusterOptions,
          p.cluster_id,
          p.cluster_environment,
        );
        if (!clusterMatchesEnvironment({environment: clusterEnv}, environment)) {
          return false;
        }
      }
      if (clusterId != null) {
        if (isGlobal) {
          return true;
        }
        if (p.cluster_id === 0 && policyEnv) {
          return policyEnv === selectedClusterEnv;
        }
        return p.cluster_id === clusterId;
      }
      return true;
    });
  }, [clusterId, clusterOptions, environment, environmentParam, policies]);

  const statusCounts = useMemo(
    () => ({
      all: scoped.length,
      enabled: scoped.filter((p) => p.enabled).length,
      invalid: scoped.filter((p) => Boolean(p.invalid_reason)).length,
    }),
    [scoped],
  );

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    return scoped.filter((p) => {
      if (statusFilter === 'enabled' && !p.enabled) {
        return false;
      }
      if (statusFilter === 'invalid' && !p.invalid_reason) {
        return false;
      }
      if (!q) {
        return true;
      }
      return p.name.toLowerCase().includes(q);
    });
  }, [scoped, query, statusFilter]);

  const [page, setPage] = useState(1);

  useEffect(() => {
    setPage(1);
  }, [query, statusFilter, clusterId, environmentParam]);
  const totalPages = Math.max(1, Math.ceil(filtered.length / PAGE_SIZE));
  const safePage = Math.min(page, totalPages);
  const pageItems = filtered.slice(
    (safePage - 1) * PAGE_SIZE,
    safePage * PAGE_SIZE,
  );

  const activeIndex = editingPolicy
    ? pageItems.findIndex((p) => p.id === editingPolicy.id)
    : -1;
  const detailNav =
    editingPolicy && activeIndex >= 0
      ? {
          index: activeIndex,
          total: pageItems.length,
          onPrev: () =>
            activeIndex > 0 && requestEdit(pageItems[activeIndex - 1].id),
          onNext: () =>
            activeIndex < pageItems.length - 1 &&
            requestEdit(pageItems[activeIndex + 1].id),
        }
      : undefined;

  const onRowKeyDown = (e: React.KeyboardEvent<HTMLElement>, id: number) => {
    if (e.target !== e.currentTarget) {
      return;
    }
    const rows = Array.from(
      e.currentTarget.parentElement?.querySelectorAll<HTMLElement>(
        '[data-mrow]',
      ) ?? [],
    );
    const i = rows.indexOf(e.currentTarget);
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      rows[i + (e.key === 'ArrowDown' ? 1 : -1)]?.focus();
    } else if (e.key === 'Enter' || e.key === ' ') {
      e.preventDefault();
      if (editKey !== id) {
        flyOriginRef.current = e.currentTarget;
      }
      requestEdit(id);
    }
  };

  const togglePolicy = useCallback(
    async (policy: InspectionAutoPolicy, enabled: boolean) => {
      if (!isAdmin && isPolicyAdminLocked(policy, clusterOptions)) {
        toast.error(t('adminOnlyProdOrGlobalPolicy'));
        return;
      }
      setPolicies((ps) =>
        ps.map((p) => (p.id === policy.id ? {...p, enabled} : p)),
      );
      const result = await services.diagnostics.updateAutoPolicySafe(
        policy.id,
        {enabled},
      );
      if (!result.success) {
        setPolicies((ps) =>
          ps.map((p) => (p.id === policy.id ? {...p, enabled: !enabled} : p)),
        );
        toast.error(result.error || t('updateError'));
      }
    },
    [clusterOptions, isAdmin, t],
  );

  const deletePolicy = useCallback(
    async (id: number) => {
      const target = policies.find((item) => item.id === id);
      if (target && !isAdmin && isPolicyAdminLocked(target, clusterOptions)) {
        toast.error(t('adminOnlyProdOrGlobalPolicy'));
        throw new Error(t('adminOnlyProdOrGlobalPolicy'));
      }
      const result = await services.diagnostics.deleteAutoPolicySafe(id);
      if (!result.success) {
        toast.error(result.error || t('deleteError'));
        throw new Error(result.error || t('deleteError'));
      }
      toast.success(t('deleteSuccess'));
      setEditKey(null);
      setFormDirty(false);
      syncPolicySelection(null);
      await load();
    },
    [clusterOptions, isAdmin, load, policies, t, syncPolicySelection],
  );

  const defaultClusterId =
    clusterId ??
    resolvePreferredClusterId(
      clusterOptions.map((item) => ({id: item.cluster_id})),
    ) ??
    0;

  const seg = (key: PolicyStatusFilter, label: string, count: number) => ({
    value: key,
    label,
    accessory: <span className={layout.count}>{count}</span>,
  });

  return (
    <div className={cn(layout.page, layout.pageViewport)}>
      <div className={layout.toolbar}>
        {viewSwitch}
        <SegmentedControl
          label={t('statusLabel')}
          value={statusFilter}
          onValueChange={(v) => setStatusFilter(v as PolicyStatusFilter)}
          options={[
            seg('all', t('statusAll'), statusCounts.all),
            seg('enabled', t('statusEnabled'), statusCounts.enabled),
            seg('invalid', t('invalidBadge'), statusCounts.invalid),
          ]}
        />
        <div className={layout.toolbarSearch}>
          <SearchField
            ref={searchRef}
            label={t('searchLabel')}
            value={query}
            onValueChange={setQuery}
            placeholder={t('searchPlaceholder')}
            clearLabel={t('searchClear')}
            onKeyDown={(e) => {
              if (e.key === 'Escape' && query) {
                setQuery('');
              }
            }}
          />
        </div>
        <DiagnosticsEnvClusterFilter
          environment={environment}
          onEnvironmentChange={onEnvironmentChange}
          clusterId={clusterId}
          clusterOptions={clusterOptions}
          onClusterChange={onClusterChange}
        />
        <div className={layout.toolbarRight}>
          <Button
            type='button'
            size='sm'
            variant='secondary'
            onClick={() => requestEdit('__new__')}
            data-testid='policy-create'
          >
            <Plus className='size-3.5' aria-hidden />
            {t('create')}
          </Button>
        </div>
      </div>

      <div className={layout.split}>
        <div className={layout.listCol} data-mcols='policies'>

          <TableCard
            loading={loading}
            hasData={filtered.length > 0}
            skeletonColumns={5}
            skeletonRows={5}
            error={error}
            onRetry={retryLoad}
            pagination={{
              currentPage: safePage,
              totalPages,
              pageSize: PAGE_SIZE,
              totalItems: filtered.length,
              onPageChange: setPage,
            }}
            empty={
              <EmptyState
                title={scoped.length === 0 ? t('empty') : t('filteredEmpty')}
                description={
                  scoped.length === 0 ? t('emptyDesc') : t('filteredEmptyDesc')
                }
                action={
                  scoped.length === 0 ? (
                    <Button
                      type='button'
                      size='sm'
                      onClick={() => requestEdit('__new__')}
                    >
                      {t('create')}
                    </Button>
                  ) : query || statusFilter !== 'all' ? (
                    <Button
                      type='button'
                      size='sm'
                      variant='secondary'
                      onClick={() => {
                        setQuery('');
                        setStatusFilter('all');
                      }}
                    >
                      {commonT('clearFilters')}
                    </Button>
                  ) : undefined
                }
              />
            }
          >
            <div className={layout.rowHead} aria-hidden>
              <span>{t('nameLabel')}</span>
              <span>{t('clusterLabel')}</span>
              <span>{t('lastTriggeredColumn')}</span>
              <span className={layout.right}>{t('triggers7dColumn')}</span>
              <span className={layout.right}>{t('enabledLabel')}</span>
            </div>
            <div className={layout.tableScroll}>
              {pageItems.map((p) => (
                <div
                  key={p.id}
                  data-mrow={p.id}
                  data-testid={`policy-row-${p.id}`}
                  role='button'
                  tabIndex={0}
                  onClick={(e) => {
                    if (
                      (e.target as HTMLElement).closest(
                        'button, input, [role="switch"], [role="checkbox"]',
                      )
                    ) {
                      return;
                    }
                    if (editKey !== p.id) {
                      flyOriginRef.current = e.currentTarget;
                    }
                    requestEdit(p.id);
                  }}
                  onKeyDown={(e) => onRowKeyDown(e, p.id)}
                  className={cn(
                    layout.row,
                    editKey === p.id && layout.rowActive,
                    !p.enabled && layout.rowMuted,
                  )}
                >
                  <div className={layout.rowName}>
                    <div className={layout.rowNameInline}>
                      <TruncatedText
                        text={p.name}
                        className={layout.name}
                        detailName
                      />

                      {p.invalid_reason ? (
                        <Badge tone='danger' size='sm'>
                          <TruncatedText text={t('invalidBadge')} />
                        </Badge>
                      ) : null}
                    </div>

                    {p.invalid_reason ? (
                      <TruncatedText
                        text={invalidReasonText(p)}
                        className={cn(layout.sub, layout.dangerText)}
                      />
                    ) : (
                      <TruncatedText
                        text={describePolicySentence(p, {
                          templates,
                          ruleCatalog,
                          clusterOptions,
                          t,
                        })}
                        className={layout.sub}
                      />
                    )}
                  </div>
                  <div className='flex min-w-0 flex-wrap items-center gap-1.5'>
                    {p.cluster_id > 0 ? (
                      <>
                        <NeutralChip>{scopeLabel(p)}</NeutralChip>
                        <EnvironmentBadge
                          environment={resolveClusterEnvironment(
                            clusterOptions,
                            p.cluster_id,
                            p.cluster_environment,
                          )}
                        />
                      </>
                    ) : normalizeEnvironment(p.environment) ? (
                      <EnvironmentBadge environment={p.environment} />
                    ) : (
                      <NeutralChip>{t('scopeGlobal')}</NeutralChip>
                    )}
                  </div>

                  <span className={layout.sub}>
                    {p.last_triggered_at
                      ? formatAgo(
                          minutesAgo(p.last_triggered_at),
                          tMonitoring,
                        )
                      : '—'}
                  </span>
                  <span className={cn(layout.sub, layout.right)}>
                    {(p.trigger_count_7d ?? 0) > 0
                      ? t('triggers7dValue', {count: p.trigger_count_7d ?? 0})
                      : '—'}
                  </span>
                  <div className={layout.rowActions}>

                    <Button
                      type='button'
                      variant='ghost'
                      size='sm'
                      iconOnly
                      aria-label={t('viewRecords')}
                      title={t('viewRecords')}
                      data-testid={`policy-view-records-${p.id}`}
                      onClick={() => requestViewRecords(p.id)}
                    >
                      <History className='size-3.5' aria-hidden />
                    </Button>
                    {!isAdmin && isPolicyAdminLocked(p, clusterOptions) ? (
                      <DisabledReasonTooltip
                        reason={t('adminOnlyProdOrGlobalPolicy')}
                      >
                        <span className='inline-flex' tabIndex={0}>
                          <Switch
                            checked={p.enabled}
                            disabled
                            onCheckedChange={() => {}}
                            aria-label={t('enabledLabel')}
                          />
                        </span>
                      </DisabledReasonTooltip>
                    ) : (
                      <Switch
                        checked={p.enabled}
                        onCheckedChange={(v) => void togglePolicy(p, v)}
                        aria-label={t('enabledLabel')}
                      />
                    )}
                  </div>
                </div>
              ))}
            </div>
          </TableCard>
        </div>

        {editKey === '__new__' ? (
          <Dialog open onOpenChange={(o) => !o && requestEdit(null)}>
            <DialogContent
              className='w-[min(calc(100vw-2rem),560px)]!'
              title={t('createTitle')}
              bodyClassName='flex! min-h-0! flex-col! overflow-hidden! p-0! h-[min(80dvh,720px)]!'
            >
              <PolicyFormBody
                key='__new__'
                policy={null}
                templates={templates}
                ruleCatalog={ruleCatalog}
                clusterOptions={clusterOptions}
                defaultClusterId={defaultClusterId}
                onSaved={() => {
                  setEditKey(null);
                  setFormDirty(false);
                  void load();
                }}
                onCancel={() => requestEdit(null)}
                onDirtyChange={setFormDirty}
              />
            </DialogContent>
          </Dialog>
        ) : (
          <DetailHost
            open={drawerOpen}
            hasContent={drawerPolicy != null}
            onOpenChange={(o) => !o && requestEdit(null)}
            narrow={narrow}
            title={t('editTitle')}
            meta={drawerPolicy?.name}
            nav={detailNav}
            wide
            drawerWidth='w-[min(92vw,520px)]'
            flyOrigin={flyOriginRef}
            nameSlot='meta'
          >
            {drawerPolicy ? (
              <PolicyFormBody
                key={`${drawerPolicy.id}:${drawerPolicy.updated_at}`}
                policy={drawerPolicy}
                templates={templates}
                ruleCatalog={ruleCatalog}
                clusterOptions={clusterOptions}
                defaultClusterId={defaultClusterId}
                onDelete={
                  editingPolicy
                    ? () => deletePolicy(editingPolicy.id)
                    : undefined
                }
                onSaved={() => {
                  setFormDirty(false);
                  void load();
                }}
                onCancel={() => requestEdit(null)}
                onDirtyChange={setFormDirty}
              />
            ) : null}
          </DetailHost>
        )}
        <DirtyCloseDialog
          open={discardTarget !== null}
          onDiscard={discardAndCommit}
          onKeepEditing={() => setDiscardTarget(null)}
        />
      </div>
    </div>
  );
}
