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
  type RefObject,
} from 'react';
import {usePathname, useRouter, useSearchParams} from 'next/navigation';
import {useLocale, useTranslations} from 'next-intl';
import {ArrowDownWideNarrow, Check, Undo2} from 'lucide-react';
import {AnimatedLayoutGridIcon, AnimatedTable2Icon} from '@/components/icons/animated';
import {LayoutGroup, motion} from 'motion/react';
import {Alert} from '@/components/arc/alert/alert';
import {SeverityChip} from '../status-chips';
import {
  EnvironmentBadge,
  environmentLabelKey,
} from '@/components/common/cluster/ClusterEnvironment';
import {isProduction} from '@/components/common/sync/environment';
import {DisabledReasonTooltip} from '@/components/common/DisabledReasonTooltip';
import {useAuth} from '@/hooks/use-auth';
import {
  NeutralChip,
  SegmentedPanelTransition,
  TruncatedText,
  useOverflowTooltip,
} from '@/components/common/layout';
import {Button} from '@/components/arc/button/button';
import {Checkbox} from '@/components/arc/checkbox/checkbox';
import {Combobox} from '@/components/arc/combobox/combobox';
import {useDrawerItem} from '@/components/arc/drawer/drawer';
import {DropdownMenu} from '@/components/arc/dropdown-menu/dropdown-menu';
import {EmptyState} from '@/components/arc/empty-state/empty-state';
import {SearchField} from '@/components/arc/search-field/search-field';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {Switch} from '@/components/arc/switch/switch';
import {TableCard} from '@/components/common/layout/TableCard';
import {ViewToggle} from '@/components/common/ViewToggle';
import services from '@/lib/services';
import type {ClusterInfo} from '@/lib/services/cluster';
import type {
  AlertNotificationDefaults,
  ClusterRule,
  ClusterRuleEnvironment,
  ClusterRuleLayerRequest,
} from '@/lib/services/monitoring';
import {cn} from '@/lib/utils';
import {
  RULE_ENVIRONMENTS,
  formatRuleThreshold,
  resolveRuleForCluster,
  resolveRuleForEnvironment,
} from '../monitoring-utils';
import {useViewMorph, type ViewMorph} from '@/lib/animations/view-morph';
import {DetailHost, useDetailNarrow} from '@/components/common/layout';
import {DirtyCloseDialog} from '@/components/common/layout';
import {BatchBar, usePagedSelection} from '@/components/common/layout';
import styles from '../monitoring.module.css';
import layout from '@/components/common/layout/list-detail.module.css';
import {RuleDetailPanel} from './RuleDetailPanel';
import {
  JobRulesPanel,
  type JobSegCounts,
  type JobStatusFilter,
} from './JobRulesPanel';

export interface RulesPanelProps {
  initialActiveKey?: string;
  onConfigureNotify?: () => void;
}

type RuleStatusFilter = 'all' | 'enabled' | 'disabled' | 'exceptions';
type RuleSort = 'default' | 'name' | 'severity';
type PendingNav =
  | {type: 'key'; key: string | null}
  | {
      type: 'context';
      clusterId: number | null;
      environment: ClusterRuleEnvironment | null;
    };

const PAGE_SIZE = 10;
const RULE_SCOPE_ORDER = ['cluster', 'job'] as const;

export function layerBody(
  raw: {
    enabled: boolean | null;
    threshold: number | null;
    for_seconds: number | null;
    severity: string | null;
    notify_mode: string | null;
    channel_ids: number[];
    receiver_user_ids: number[];
  },
  patch: Partial<ClusterRuleLayerRequest>,
): ClusterRuleLayerRequest {
  return {
    enabled: raw.enabled,
    threshold: raw.threshold,
    for_seconds: raw.for_seconds,
    severity: (raw.severity as ClusterRuleLayerRequest['severity']) ?? null,
    notify_mode:
      (raw.notify_mode as ClusterRuleLayerRequest['notify_mode']) ?? null,
    channel_ids: raw.channel_ids?.length ? raw.channel_ids : null,
    receiver_user_ids: raw.receiver_user_ids?.length
      ? raw.receiver_user_ids
      : null,
    ...patch,
  };
}

export function RulesPanel({
  initialActiveKey,
  onConfigureNotify,
}: RulesPanelProps) {
  const t = useTranslations('monitoring');
  const tStudio = useTranslations('workbenchStudio');
  const {user} = useAuth();
  const isAdmin = Boolean(user?.is_admin);
  const locale = useLocale();
  const router = useRouter();
  const pathname = usePathname();
  const searchParams = useSearchParams();
  const narrow = useDetailNarrow();
  const [scope, setScope] = useState('cluster');
  const [statusFilter, setStatusFilter] = useState<RuleStatusFilter>('all');
  const [sort, setSort] = useState<RuleSort>('default');
  const [query, setQuery] = useState('');
  const [jobStatusFilter, setJobStatusFilter] = useState<JobStatusFilter>('all');
  const [jobQuery, setJobQuery] = useState('');
  const [jobCounts, setJobCounts] = useState<JobSegCounts>({
    all: 0,
    enabled: 0,
    disabled: 0,
  });
  const [activeKey, setActiveKey] = useState<string | null>(
    initialActiveKey ?? null,
  );
  const [contextClusterId, setContextClusterId] = useState<number | null>(null);
  const [contextEnvironment, setContextEnvironment] =
    useState<ClusterRuleEnvironment | null>(null);
  const [ruleDirty, setRuleDirty] = useState(false);
  const [pendingNav, setPendingNav] = useState<PendingNav | null>(null);
  const view = searchParams.get('view') === 'grid' ? 'grid' : 'list';
  const morph = useViewMorph('monitoring-rules', view);
  const [rules, setRules] = useState<ClusterRule[]>([]);
  const [clusters, setClusters] = useState<ClusterInfo[]>([]);
  const [defaults, setDefaults] = useState<AlertNotificationDefaults | null>(
    null,
  );
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [toggling, setToggling] = useState<Set<string>>(new Set());
  const [undo, setUndo] = useState<{
    enabled: boolean;
    layers: {
      key: string;
      clusterId: number | null;
      environment: ClusterRuleEnvironment | null;
      existed: boolean;
      raw: ClusterRuleLayerRequest | null;
    }[];
  } | null>(null);
  const [batchBusy, setBatchBusy] = useState(false);
  const searchRef = useRef<HTMLInputElement>(null);
  const flyOriginRef = useRef<HTMLElement | null>(null);

  const load = useCallback(async () => {
    const [ruleData, defData, clusterData] = await Promise.all([
      services.monitoring.listClusterRules(),
      services.monitoring.getAlertNotificationDefaults().catch(() => null),
      services.cluster.getClusters({current: 1, size: 100}).catch(() => null),
    ]);
    setRules(Array.isArray(ruleData) ? ruleData : []);
    setDefaults(defData);
    setClusters((clusterData?.clusters ?? []) as ClusterInfo[]);
    setLoading(false);
  }, []);

  useEffect(() => {
    void load().catch((err) => {
      setError(err instanceof Error ? err.message : String(err));
      setLoading(false);
    });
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

  const clusterEnvMap = useMemo(() => {
    const map = new Map<number, string>();
    for (const c of clusters) {
      if (c.environment) {
        map.set(c.id, c.environment);
      }
    }
    for (const r of rules) {
      for (const ov of r.overrides) {
        if (ov.cluster_environment && !map.has(ov.cluster_id)) {
          map.set(ov.cluster_id, ov.cluster_environment);
        }
      }
    }
    return map;
  }, [clusters, rules]);

  const resolveForCurrentContext = useCallback(
    (rule: ClusterRule) => {
      if (contextEnvironment != null) {
        return resolveRuleForEnvironment(rule, contextEnvironment);
      }
      return resolveRuleForCluster(
        rule,
        contextClusterId,
        contextClusterId != null
          ? clusterEnvMap.get(contextClusterId)
          : undefined,
      );
    },
    [contextClusterId, contextEnvironment, clusterEnvMap],
  );

  const contextLockReason = useMemo(() => {
    if (isAdmin) {
      return undefined;
    }
    if (contextEnvironment != null) {
      return contextEnvironment === 'prod'
        ? t('adminOnlyProdEnvRule')
        : undefined;
    }
    if (contextClusterId != null) {
      return isProduction({environment: clusterEnvMap.get(contextClusterId)})
        ? t('adminOnlyProdClusterRule')
        : undefined;
    }
    return t('adminOnlyGlobalRule');
  }, [isAdmin, contextEnvironment, contextClusterId, clusterEnvMap, t]);

  const envOverrideCounts = useMemo(() => {
    const map = new Map<ClusterRuleEnvironment, number>();
    for (const r of rules) {
      for (const ov of r.environment_overrides ?? []) {
        map.set(ov.environment, (map.get(ov.environment) ?? 0) + 1);
      }
    }
    return map;
  }, [rules]);

  const clusterOverrideCounts = useMemo(() => {
    const map = new Map<number, number>();
    for (const r of rules) {
      for (const ov of r.overrides) {
        map.set(ov.cluster_id, (map.get(ov.cluster_id) ?? 0) + 1);
      }
    }
    return map;
  }, [rules]);

  const contextOptions = useMemo(() => {
    const base: {value: string; label: string; keywords?: string[]}[] = [
      {value: 'global', label: t('layerGlobal')},
    ];
    for (const env of RULE_ENVIRONMENTS) {
      const envName = tStudio(environmentLabelKey(env));
      const cnt = envOverrideCounts.get(env) ?? 0;
      base.push({
        value: `env:${env}`,
        label:
          cnt > 0
            ? `${t('layerEnv')} · ${envName} (${t('contextEnvCount', {count: cnt})})`
            : `${t('layerEnv')} · ${envName}`,
        keywords: [env, envName],
      });
    }
    const seen = new Set<number>();
    for (const c of clusters) {
      seen.add(c.id);
      const cnt = clusterOverrideCounts.get(c.id) ?? 0;
      const envName = c.environment
        ? tStudio(environmentLabelKey(c.environment))
        : '';
      base.push({
        value: String(c.id),
        label:
          cnt > 0
            ? t('contextClusterCount', {name: c.name, count: cnt})
            : envName
              ? `${c.name} · ${envName}`
              : c.name,
        keywords: envName ? [c.environment ?? '', envName] : undefined,
      });
    }
    for (const [id, cnt] of clusterOverrideCounts.entries()) {
      if (!seen.has(id)) {
        const ovName =
          rules
            .flatMap((r) => r.overrides)
            .find((o) => o.cluster_id === id)?.cluster_name || `#${id}`;
        base.push({
          value: String(id),
          label: t('contextClusterCount', {name: ovName, count: cnt}),
        });
      }
    }
    return base;
  }, [
    clusters,
    clusterOverrideCounts,
    envOverrideCounts,
    rules,
    t,
    tStudio,
  ]);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    const list = rules.filter((r) => {
      const resolved = resolveForCurrentContext(r);
      if (statusFilter === 'enabled' && !resolved.enabled) {
        return false;
      }
      if (statusFilter === 'disabled' && resolved.enabled) {
        return false;
      }
      if (statusFilter === 'exceptions' && !resolved.isOverridden) {
        return false;
      }
      const name = locale === 'en' ? r.name_en || r.name : r.name;
      if (
        q &&
        !name.toLowerCase().includes(q) &&
        !r.key.toLowerCase().includes(q)
      ) {
        return false;
      }
      return true;
    });
    if (sort === 'name') {
      return [...list].sort((a, b) => {
        const an = locale === 'en' ? a.name_en || a.name : a.name;
        const bn = locale === 'en' ? b.name_en || b.name : b.name;
        return an.localeCompare(bn, locale === 'en' ? 'en' : 'zh');
      });
    }
    if (sort === 'severity') {
      return [...list].sort(
        (a, b) =>
          Number(resolveForCurrentContext(b).severity === 'critical') -
          Number(resolveForCurrentContext(a).severity === 'critical'),
      );
    }
    return list;
  }, [rules, resolveForCurrentContext, statusFilter, query, locale, sort]);

  const segCounts = useMemo(() => {
    let enabled = 0;
    let disabled = 0;
    let exceptions = 0;
    for (const r of rules) {
      const resolved = resolveForCurrentContext(r);
      if (resolved.enabled) {
        enabled += 1;
      } else {
        disabled += 1;
      }
      if (resolved.isOverridden) {
        exceptions += 1;
      }
    }
    return {all: rules.length, enabled, disabled, exceptions};
  }, [rules, resolveForCurrentContext]);

  const [page, setPage] = useState(1);
  useEffect(() => {
    setPage(1);
  }, [statusFilter, query, sort, view, contextClusterId, contextEnvironment]);
  const totalPages = Math.max(1, Math.ceil(filtered.length / PAGE_SIZE));
  const safePage = Math.min(page, totalPages);
  const pageItems = filtered.slice(
    (safePage - 1) * PAGE_SIZE,
    safePage * PAGE_SIZE,
  );
  const pageKeys = useMemo(() => pageItems.map((r) => r.key), [pageItems]);
  const {
    ids: selected,
    setIds: setSelected,
    toggle: toggleSelect,
    togglePage: toggleSelectAllPage,
  } = usePagedSelection(pageKeys);

  const active = rules.find((r) => r.key === activeKey) ?? null;
  const drawerRule = useDrawerItem(active);

  const requestKey = useCallback(
    (key: string | null) => {
      if (key === activeKey) {
        return;
      }
      if (ruleDirty && activeKey != null) {
        setPendingNav({type: 'key', key});
        return;
      }
      setActiveKey(key);
      setRuleDirty(false);
      setPendingNav(null);
    },
    [activeKey, ruleDirty],
  );

  const requestContext = useCallback(
    (clusterId: number | null, environment: ClusterRuleEnvironment | null) => {
      if (
        clusterId === contextClusterId &&
        environment === contextEnvironment
      ) {
        return;
      }
      if (ruleDirty && activeKey != null) {
        setPendingNav({type: 'context', clusterId, environment});
        return;
      }
      setContextClusterId(clusterId);
      setContextEnvironment(environment);
      setUndo(null);
      setRuleDirty(false);
      setPendingNav(null);
    },
    [contextClusterId, contextEnvironment, ruleDirty, activeKey],
  );

  const commitPending = useCallback(() => {
    if (!pendingNav) {
      return;
    }
    if (pendingNav.type === 'key') {
      setActiveKey(pendingNav.key);
    } else {
      setContextClusterId(pendingNav.clusterId);
      setContextEnvironment(pendingNav.environment);
      setUndo(null);
    }
    setRuleDirty(false);
    setPendingNav(null);
  }, [pendingNav]);

  useEffect(() => {
    if (!ruleDirty) {
      setPendingNav(null);
    }
  }, [ruleDirty]);

  const setView = useCallback(
    (v: string) => {
      const params = new URLSearchParams(searchParams.toString());
      if (v === 'list') {
        params.delete('view');
      } else {
        params.set('view', v);
      }
      router.replace(`${pathname}?${params.toString()}`, {scroll: false});
    },
    [pathname, router, searchParams],
  );

  const toggleEnabled = useCallback(
    async (rule: ClusterRule, on: boolean) => {
      if (toggling.has(rule.key) || contextLockReason) {
        return;
      }
      setToggling((s) => new Set(s).add(rule.key));
      setError(null);
      const snapshotRule = rule;
      if (contextEnvironment != null) {
        const envOv =
          (rule.environment_overrides ?? []).find(
            (o) => o.environment === contextEnvironment,
          ) ?? null;
        setRules((rs) =>
          rs.map((r) => {
            if (r.key !== rule.key || !envOv) {
              return r;
            }
            return {
              ...r,
              environment_overrides: (r.environment_overrides ?? []).map((o) =>
                o.environment === contextEnvironment
                  ? {...o, enabled: on, effective: {...o.effective, enabled: on}}
                  : o,
              ),
            };
          }),
        );
        try {
          const body = envOv ? layerBody(envOv, {enabled: on}) : {enabled: on};
          const updated =
            await services.monitoring.updateClusterRuleEnvironmentOverride(
              rule.key,
              contextEnvironment,
              body,
            );
          setRules((rs) => rs.map((r) => (r.key === rule.key ? updated : r)));
        } catch (err) {
          setRules((rs) =>
            rs.map((r) => (r.key === rule.key ? snapshotRule : r)),
          );
          setError(err instanceof Error ? err.message : String(err));
        } finally {
          setToggling((s) => {
            const next = new Set(s);
            next.delete(rule.key);
            return next;
          });
        }
        return;
      }
      if (contextClusterId == null) {
        setRules((rs) =>
          rs.map((r) => (r.key === rule.key ? {...r, enabled: on} : r)),
        );
        try {
          const updated = await services.monitoring.updateClusterRule(
            rule.key,
            layerBody(rule.global, {enabled: on}),
          );
          setRules((rs) => rs.map((r) => (r.key === rule.key ? updated : r)));
        } catch (err) {
          setRules((rs) =>
            rs.map((r) => (r.key === rule.key ? snapshotRule : r)),
          );
          setError(err instanceof Error ? err.message : String(err));
        } finally {
          setToggling((s) => {
            const next = new Set(s);
            next.delete(rule.key);
            return next;
          });
        }
        return;
      }

      const ov =
        rule.overrides.find((o) => o.cluster_id === contextClusterId) ?? null;
      setRules((rs) =>
        rs.map((r) => {
          if (r.key !== rule.key) {
            return r;
          }
          if (ov) {
            return {
              ...r,
              overrides: r.overrides.map((o) =>
                o.cluster_id === contextClusterId
                  ? {...o, enabled: on, effective: {...o.effective, enabled: on}}
                  : o,
              ),
            };
          }
          return r;
        }),
      );
      try {
        const body = ov ? layerBody(ov, {enabled: on}) : {enabled: on};
        const updated = await services.monitoring.updateClusterRuleOverride(
          rule.key,
          contextClusterId,
          body,
        );
        setRules((rs) => rs.map((r) => (r.key === rule.key ? updated : r)));
      } catch (err) {
        setRules((rs) =>
          rs.map((r) => (r.key === rule.key ? snapshotRule : r)),
        );
        setError(err instanceof Error ? err.message : String(err));
      } finally {
        setToggling((s) => {
          const next = new Set(s);
          next.delete(rule.key);
          return next;
        });
      }
    },
    [toggling, contextClusterId, contextEnvironment, contextLockReason],
  );

  const batchSet = useCallback(
    async (enabled: boolean) => {
      if (contextLockReason) {
        return;
      }
      const targets = rules.filter(
        (r) =>
          selected.has(r.key) &&
          resolveForCurrentContext(r).enabled !== enabled,
      );
      if (targets.length === 0) {
        setSelected(new Set());
        return;
      }
      setBatchBusy(true);
      setError(null);
      const prevLayers = targets.map((r) => {
        if (contextEnvironment != null) {
          const envOv =
            (r.environment_overrides ?? []).find(
              (o) => o.environment === contextEnvironment,
            ) ?? null;
          return {
            key: r.key,
            clusterId: null,
            environment: contextEnvironment,
            existed: envOv != null,
            raw: envOv ? layerBody(envOv, {}) : null,
          };
        }
        if (contextClusterId == null) {
          return {
            key: r.key,
            clusterId: null,
            environment: null,
            existed: true,
            raw: layerBody(r.global, {}),
          };
        }
        const ov =
          r.overrides.find((o) => o.cluster_id === contextClusterId) ?? null;
        return {
          key: r.key,
          clusterId: contextClusterId,
          environment: null,
          existed: ov != null,
          raw: ov ? layerBody(ov, {}) : null,
        };
      });
      try {
        for (const r of targets) {
          if (contextEnvironment != null) {
            const envOv =
              (r.environment_overrides ?? []).find(
                (o) => o.environment === contextEnvironment,
              ) ?? null;
            const updated =
              await services.monitoring.updateClusterRuleEnvironmentOverride(
                r.key,
                contextEnvironment,
                envOv ? layerBody(envOv, {enabled}) : {enabled},
              );
            setRules((rs) => rs.map((x) => (x.key === r.key ? updated : x)));
          } else if (contextClusterId == null) {
            const updated = await services.monitoring.updateClusterRule(
              r.key,
              layerBody(r.global, {enabled}),
            );
            setRules((rs) => rs.map((x) => (x.key === r.key ? updated : x)));
          } else {
            const ov =
              r.overrides.find((o) => o.cluster_id === contextClusterId) ??
              null;
            const updated =
              await services.monitoring.updateClusterRuleOverride(
                r.key,
                contextClusterId,
                ov ? layerBody(ov, {enabled}) : {enabled},
              );
            setRules((rs) => rs.map((x) => (x.key === r.key ? updated : x)));
          }
        }
        setUndo({enabled, layers: prevLayers});
      } catch (err) {
        setError(err instanceof Error ? err.message : String(err));
        await load().catch(() => undefined);
      } finally {
        setBatchBusy(false);
        setSelected(new Set());
      }
    },
    [
      rules,
      selected,
      contextClusterId,
      contextEnvironment,
      contextLockReason,
      resolveForCurrentContext,
      load,
      setSelected,
    ],
  );

  const undoBatch = useCallback(async () => {
    if (!undo) {
      return;
    }
    const layers = undo.layers;
    setUndo(null);
    setBatchBusy(true);
    try {
      for (const {key, clusterId, environment, existed, raw} of layers) {
        if (environment != null) {
          if (existed && raw) {
            const updated =
              await services.monitoring.updateClusterRuleEnvironmentOverride(
                key,
                environment,
                raw,
              );
            setRules((rs) => rs.map((x) => (x.key === key ? updated : x)));
          } else {
            await services.monitoring.deleteClusterRuleEnvironmentOverride(
              key,
              environment,
            );
            const fresh = await services.monitoring.getClusterRule(key);
            setRules((rs) => rs.map((x) => (x.key === key ? fresh : x)));
          }
        } else if (clusterId == null) {
          if (raw) {
            const updated = await services.monitoring.updateClusterRule(
              key,
              raw,
            );
            setRules((rs) => rs.map((x) => (x.key === key ? updated : x)));
          }
        } else if (existed && raw) {
          const updated = await services.monitoring.updateClusterRuleOverride(
            key,
            clusterId,
            raw,
          );
          setRules((rs) => rs.map((x) => (x.key === key ? updated : x)));
        } else {
          await services.monitoring.deleteClusterRuleOverride(key, clusterId);
          const fresh = await services.monitoring.getClusterRule(key);
          setRules((rs) => rs.map((x) => (x.key === key ? fresh : x)));
        }
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBatchBusy(false);
    }
  }, [undo]);

  useEffect(() => {
    if (!undo) {
      return;
    }
    const timer = setTimeout(() => setUndo(null), 5000);
    return () => clearTimeout(timer);
  }, [undo]);

  const applySaved = useCallback((updated: ClusterRule) => {
    setRules((rs) => rs.map((r) => (r.key === updated.key ? updated : r)));
  }, []);

  const defaultsMissing = defaults != null && !defaults.configured;

  const retryLoad = useCallback(() => {
    setError(null);
    setLoading(true);
    void load().catch((err) => {
      setError(err instanceof Error ? err.message : String(err));
      setLoading(false);
    });
  }, [load]);

  const activeIndex = active
    ? pageItems.findIndex((r) => r.key === active.key)
    : -1;
  const detailNav =
    active && activeIndex >= 0
      ? {
          index: activeIndex,
          total: pageItems.length,
          onPrev: () =>
            activeIndex > 0 && requestKey(pageItems[activeIndex - 1].key),
          onNext: () =>
            activeIndex < pageItems.length - 1 &&
            requestKey(pageItems[activeIndex + 1].key),
        }
      : undefined;

  const statusSeg = (key: RuleStatusFilter, label: string, count: number) => ({
    value: key,
    label,
    accessory: <span className={layout.count}>{count}</span>,
  });

  return (
    <div className={cn(layout.page, layout.pageViewport)}>
      {defaultsMissing ? (
        <Alert tone='warning' title={t('bannerMissingDefaultNotify')}>
          <Button
            type='button'
            size='sm'
            variant='secondary'
            onClick={onConfigureNotify}
          >
            {t('bannerAction')}
          </Button>
        </Alert>
      ) : null}

      <div className={layout.toolbar}>
        <SegmentedControl
          label={t('panelTitle')}
          value={scope}
          onValueChange={setScope}
          options={[
            {value: 'cluster', label: t('scopeCluster')},
            {value: 'job', label: t('scopeJob')},
          ]}
        />
        {scope === 'cluster' ? (
          <>
            <div className={cn(layout.filterCtrl, styles.filterWlg)}>
              <Combobox
                label={t('contextLabel')}
                value={
                  contextClusterId != null
                    ? String(contextClusterId)
                    : contextEnvironment
                      ? `env:${contextEnvironment}`
                      : 'global'
                }
                onValueChange={(v) => {
                  if (!v || v === 'global') {
                    requestContext(null, null);
                    return;
                  }
                  if (v.startsWith('env:')) {
                    const env = v.slice(4) as ClusterRuleEnvironment;
                    if (RULE_ENVIRONMENTS.includes(env)) {
                      requestContext(null, env);
                    }
                    return;
                  }
                  const id = Number(v);
                  if (Number.isFinite(id) && id > 0) {
                    requestContext(id, null);
                  }
                }}
                options={contextOptions}
                placeholder={t('layerGlobal')}
                emptyMessage={t('comboboxEmpty')}
              />
            </div>
            <SegmentedControl
              label={t('alertStatusLabel')}
              value={statusFilter}
              onValueChange={(v) => setStatusFilter(v as RuleStatusFilter)}
              options={[
                statusSeg('all', t('chipAll'), segCounts.all),
                statusSeg('enabled', t('chipEnabled'), segCounts.enabled),
                statusSeg('disabled', t('chipDisabled'), segCounts.disabled),
                statusSeg(
                  'exceptions',
                  t('chipExceptions'),
                  segCounts.exceptions,
                ),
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
            <div className={layout.toolbarRight}>
              <DropdownMenu
                label={t('sortLabel')}
                icon={<ArrowDownWideNarrow className='size-4' aria-hidden />}
                items={(
                  [
                    ['default', t('sortDefault')],
                    ['name', t('sortNameAsc')],
                    ['severity', t('sortSeverityFirst')],
                  ] as const
                ).map(([v, label]) => ({
                  label,
                  icon:
                    sort === v ? (
                      <Check className='size-4' aria-hidden />
                    ) : (
                      <span className='size-4' />
                    ),
                  onSelect: () => setSort(v),
                }))}
              />
              <ViewToggle
                label={t('viewModeLabel')}
                value={view}
                onValueChange={setView}
                options={[
                  {
                    value: 'list',
                    icon: AnimatedTable2Icon,
                    ariaLabel: t('viewList'),
                  },
                  {
                    value: 'grid',
                    icon: AnimatedLayoutGridIcon,
                    ariaLabel: t('viewGrid'),
                  },
                ]}
              />
            </div>
          </>
        ) : (
          <>
            <SegmentedControl
              label={t('alertStatusLabel')}
              value={jobStatusFilter}
              onValueChange={(v) => setJobStatusFilter(v as JobStatusFilter)}
              options={[
                statusSeg('all', t('chipAll'), jobCounts.all),
                statusSeg('enabled', t('chipEnabled'), jobCounts.enabled),
                statusSeg('disabled', t('chipDisabled'), jobCounts.disabled),
              ]}
            />
            <div className={layout.toolbarSearch}>
              <SearchField
                ref={searchRef}
                label={t('searchLabel')}
                value={jobQuery}
                onValueChange={setJobQuery}
                placeholder={t('jobSearchPlaceholder')}
                clearLabel={t('searchClear')}
                onKeyDown={(e) => {
                  if (e.key === 'Escape' && jobQuery) {
                    setJobQuery('');
                  }
                }}
              />
            </div>
          </>
        )}
      </div>

      <SegmentedPanelTransition
        activeKey={scope}
        order={RULE_SCOPE_ORDER}
        className={cn(
          'flex min-h-0 flex-1 flex-col',
          scope === 'cluster' && active != null && 'overflow-visible!',
        )}
        panelClassName='flex min-h-0 flex-1 flex-col'
      >
        {scope === 'cluster' ? (
          <div className={layout.split}>
          <div className={layout.listCol} data-mcols='rules'>
            <TableCard
              loading={loading}
              hasData={filtered.length > 0}
              skeletonColumns={7}
              skeletonRows={8}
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
                  title={t('emptyFiltered')}
                  description={t('emptyFilteredDesc')}
                  action={
                    statusFilter !== 'all' || query ? (
                      <Button
                        type='button'
                        size='sm'
                        variant='secondary'
                        onClick={() => {
                          setStatusFilter('all');
                          setQuery('');
                        }}
                      >
                        {t('clearFilters')}
                      </Button>
                    ) : undefined
                  }
                />
              }
            >
              <LayoutGroup id='monitoring-rules-view'>
                {view === 'grid' ? (
                  <div className={styles.cardsGrid}>
                    {pageItems.map((rule) => (
                      <RuleCard
                        key={rule.key}
                        rule={rule}
                        contextClusterId={contextClusterId}
                        contextEnvironment={contextEnvironment}
                        clusterEnvironment={
                          contextClusterId != null
                            ? clusterEnvMap.get(contextClusterId)
                            : undefined
                        }
                        lockReason={contextLockReason}
                        active={activeKey === rule.key}
                        morph={morph}
                        flyOrigin={flyOriginRef}
                        onOpen={() => requestKey(rule.key)}
                        onToggleEnabled={(on) => void toggleEnabled(rule, on)}
                      />
                    ))}
                  </div>
                ) : (
                  <RuleListView
                    rules={pageItems}
                    contextClusterId={contextClusterId}
                    contextEnvironment={contextEnvironment}
                    clusterEnvMap={clusterEnvMap}
                    lockReason={contextLockReason}
                    activeKey={activeKey}
                    selected={selected}
                    toggling={toggling}
                    morph={morph}
                    flyOrigin={flyOriginRef}
                    onOpen={requestKey}
                    onSelect={toggleSelect}
                    onSelectAll={toggleSelectAllPage}
                    onToggleEnabled={toggleEnabled}
                  />
                )}
              </LayoutGroup>
            </TableCard>

            {selected.size > 0 ? (
              <BatchBar
                selectedCount={selected.size}
                busy={batchBusy}
                onClear={() => setSelected(new Set())}
              >
                {contextLockReason ? (
                  <>
                    <DisabledReasonTooltip reason={contextLockReason}>
                      <span className='inline-flex' tabIndex={0}>
                        <Button type='button' size='sm' variant='secondary' disabled>
                          {t('batchEnable')}
                        </Button>
                      </span>
                    </DisabledReasonTooltip>
                    <DisabledReasonTooltip reason={contextLockReason}>
                      <span className='inline-flex' tabIndex={0}>
                        <Button type='button' size='sm' variant='secondary' disabled>
                          {t('batchDisable')}
                        </Button>
                      </span>
                    </DisabledReasonTooltip>
                  </>
                ) : (
                  <>
                    <Button
                      type='button'
                      size='sm'
                      variant='secondary'
                      disabled={batchBusy}
                      onClick={() => void batchSet(true)}
                    >
                      {t('batchEnable')}
                    </Button>
                    <Button
                      type='button'
                      size='sm'
                      variant='secondary'
                      disabled={batchBusy}
                      onClick={() => void batchSet(false)}
                    >
                      {t('batchDisable')}
                    </Button>
                  </>
                )}
              </BatchBar>
            ) : undo ? (
              <BatchBar
                selectedCount={0}
                result={t(
                  undo.enabled
                    ? 'batchAppliedEnabled'
                    : 'batchAppliedDisabled',
                  {count: undo.layers.length},
                )}
                onClear={() => setUndo(null)}
              >
                <Button
                  type='button'
                  size='sm'
                  variant='ghost'
                  disabled={batchBusy}
                  onClick={() => void undoBatch()}
                >
                  <Undo2 className='size-4' aria-hidden />
                  {t('undo')}
                </Button>
              </BatchBar>
            ) : null}
          </div>

          <DetailHost
            open={active != null}
            hasContent={drawerRule != null}
            onOpenChange={(o) => !o && requestKey(null)}
            narrow={narrow}
            title={
              drawerRule
                ? locale === 'en'
                  ? drawerRule.name_en || drawerRule.name
                  : drawerRule.name
                : ''
            }
            meta={drawerRule?.key}
            nav={detailNav}
            drawerWidth='w-[min(92vw,480px)]'
            flyOrigin={flyOriginRef}
            nameSlot='title'
          >
            {drawerRule ? (
              <RuleDetailPanel
                key={`${drawerRule.key}:${contextEnvironment ?? contextClusterId ?? 'global'}`}
                rule={drawerRule}
                contextClusterId={contextClusterId}
                contextEnvironment={contextEnvironment}
                clusters={clusters}
                isAdmin={isAdmin}
                onClose={() => requestKey(null)}
                onSaved={applySaved}
                onToggleEnabled={toggleEnabled}
                onConfigureNotify={onConfigureNotify}
                onSwitchToGlobal={() => requestContext(null, null)}
                onDirtyChange={setRuleDirty}
              />
            ) : null}
          </DetailHost>
          <DirtyCloseDialog
            open={pendingNav !== null}
            onDiscard={commitPending}
            onKeepEditing={() => setPendingNav(null)}
          />
        </div>
        ) : (
          <JobRulesPanel
            statusFilter={jobStatusFilter}
            query={jobQuery}
            onStatusFilterChange={setJobStatusFilter}
            onQueryChange={setJobQuery}
            onCountsChange={setJobCounts}
          />
        )}
      </SegmentedPanelTransition>
    </div>
  );
}

function RuleListView({
  rules,
  contextClusterId,
  contextEnvironment,
  clusterEnvMap,
  lockReason,
  activeKey,
  selected,
  toggling,
  morph,
  flyOrigin,
  onOpen,
  onSelect,
  onSelectAll,
  onToggleEnabled,
}: {
  rules: ClusterRule[];
  contextClusterId: number | null;
  contextEnvironment: ClusterRuleEnvironment | null;
  clusterEnvMap: Map<number, string>;
  lockReason?: string;
  activeKey: string | null;
  selected: Set<string>;
  toggling: Set<string>;
  morph: ViewMorph;
  flyOrigin: RefObject<HTMLElement | null>;
  onOpen: (key: string) => void;
  onSelect: (key: string, on: boolean) => void;
  onSelectAll: (on: boolean) => void;
  onToggleEnabled: (rule: ClusterRule, on: boolean) => void;
}) {
  const t = useTranslations('monitoring');
  const locale = useLocale();
  const listRef = useRef<HTMLDivElement>(null);
  const allSelected = rules.length > 0 && rules.every((r) => selected.has(r.key));
  const someSelected = !allSelected && rules.some((r) => selected.has(r.key));

  const onRowKeyDown = (e: React.KeyboardEvent<HTMLElement>) => {
    if (e.target !== e.currentTarget) {
      return;
    }
    const rows = Array.from(
      listRef.current?.querySelectorAll<HTMLElement>('[data-mrow]') ?? [],
    );
    const i = rows.indexOf(e.currentTarget);
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      const next = rows[i + (e.key === 'ArrowDown' ? 1 : -1)];
      next?.focus();
    } else if (e.key === 'Enter' || e.key === ' ') {
      e.preventDefault();
      const key = e.currentTarget.dataset.mrow!;
      if (activeKey !== key) {
        flyOrigin.current = e.currentTarget;
      }
      onOpen(key);
    }
  };

  return (
    <>
      <motion.div
        className={layout.rowHead}
        initial={morph.morphing ? {opacity: 0} : false}
        animate={{opacity: 1}}
        transition={morph.fadeTransition}
      >
        <Checkbox
          checked={allSelected ? true : someSelected ? 'indeterminate' : false}
          onCheckedChange={(v) => onSelectAll(v === true)}
          aria-label={t('selectAll')}
        />
        <span>{t('colRule')}</span>
        <span>{t('fieldSeverity')}</span>
        <span>{t('colStatus')}</span>
        <span className='hidden lg:block'>{t('colThreshold')}</span>
        <span className={layout.right}>
          {contextClusterId != null || contextEnvironment != null
            ? t('colSource')
            : t('colExceptions')}
        </span>
        <span className={layout.right}>{t('fieldEnabled')}</span>
      </motion.div>
      <div className={layout.tableScroll} ref={listRef}>
        {rules.map((rule) => {
          const resolved =
            contextEnvironment != null
              ? resolveRuleForEnvironment(rule, contextEnvironment)
              : resolveRuleForCluster(
                  rule,
                  contextClusterId,
                  contextClusterId != null
                    ? clusterEnvMap.get(contextClusterId)
                    : undefined,
                );
          const totalOverrides =
            rule.override_count + (rule.environment_overrides?.length ?? 0);
          const name = locale === 'en' ? rule.name_en || rule.name : rule.name;
          const description =
            locale === 'en'
              ? rule.description_en || rule.description
              : rule.description;
          return (
            <motion.div
              key={rule.key}
              layout={morph.layout}
              layoutId={morph.id(rule.key)}
              layoutDependency={morph.layoutDependency}
              transition={morph.transition}
              data-morphing={morph.morphing ? 'true' : undefined}
              data-testid={`rule-row-${rule.key}`}
              data-mrow={rule.key}
              role='button'
              tabIndex={0}
              onClick={(e) => {
                if (
                  (e.target as HTMLElement).closest(
                    'button, input, [role="checkbox"], [role="switch"], [role="combobox"]',
                  )
                ) {
                  return;
                }
                if (activeKey !== rule.key) {
                  flyOrigin.current = e.currentTarget;
                }
                onOpen(rule.key);
              }}
              onKeyDown={onRowKeyDown}
              className={cn(
                layout.row,
                activeKey === rule.key && layout.rowActive,
                !resolved.enabled && layout.rowMuted,
              )}
            >
              <Checkbox
                checked={selected.has(rule.key)}
                onCheckedChange={(v) => onSelect(rule.key, v === true)}
                aria-label={t('selectRule', {name})}
              />
              <div className={layout.rowName}>
                <motion.span
                  layout={morph.positionLayout}
                  layoutId={morph.id(rule.key, 'title')}
                  layoutDependency={morph.layoutDependency}
                  transition={morph.transition}
                  className='min-w-0 max-w-full'
                  data-detail-name
                >
                  <TruncatedText text={name} className={layout.name} />
                </motion.span>
                <motion.span
                  layout={morph.positionLayout}
                  layoutId={morph.id(rule.key, 'desc')}
                  layoutDependency={morph.layoutDependency}
                  transition={morph.transition}
                  className='min-w-0 max-w-full'
                >
                  <TruncatedText text={description} className={layout.sub} />
                </motion.span>
                <TruncatedText
                  text={rule.key}
                  className={cn(layout.sub, styles.mono)}
                />
              </div>
              <motion.span
                layout={morph.positionLayout}
                layoutId={morph.id(rule.key, 'sev')}
                layoutDependency={morph.layoutDependency}
                transition={morph.transition}
                className='min-w-0'
              >
                <SeverityChip
                  severity={resolved.severity}
                  label={
                    resolved.severity === 'critical'
                      ? t('severityCritical')
                      : t('severityWarning')
                  }
                />
              </motion.span>
              <span className={cn(styles.statusCell, styles.statusIdle)}>
                {resolved.enabled ? (
                  resolved.externalChannelMissing ? (
                    <span className={styles.warningText}>
                      <span
                        className={cn(styles.dot, styles.dotSilenced)}
                        aria-hidden
                      />{' '}
                      {t('channelMissing')}
                    </span>
                  ) : (
                    t('statusHealthy')
                  )
                ) : (
                  t('firingNone')
                )}
              </span>
              <span className={cn(layout.sub, styles.num, 'hidden lg:block')}>
                {formatRuleThreshold(
                  {
                    threshold: resolved.threshold,
                    for_seconds: resolved.forSeconds,
                    key: rule.key,
                  },
                  t,
                )}
              </span>
              <span className={cn(layout.sub, styles.num, layout.right)}>
                {contextClusterId != null || contextEnvironment != null ? (
                  resolved.source === 'cluster' ? (
                    <NeutralChip>{t('layerCluster')}</NeutralChip>
                  ) : resolved.source === 'env' ? (
                    <span className={cn(styles.clusterInline, 'justify-end')}>
                      <EnvironmentBadge
                        environment={resolved.environment ?? undefined}
                        className='shrink-0'
                      />
                      <NeutralChip>{t('sourceEnv')}</NeutralChip>
                    </span>
                  ) : (
                    t('layerGlobal')
                  )
                ) : totalOverrides > 0 ? (
                  totalOverrides
                ) : (
                  '—'
                )}
              </span>
              <div className={layout.rowActions}>
                {lockReason ? (
                  <DisabledReasonTooltip reason={lockReason}>
                    <span
                      className='inline-flex'
                      tabIndex={0}
                      onClick={(e) => e.stopPropagation()}
                    >
                      <Switch
                        checked={resolved.enabled}
                        disabled
                        aria-label={t('fieldEnabled')}
                      />
                    </span>
                  </DisabledReasonTooltip>
                ) : (
                  <Switch
                    checked={resolved.enabled}
                    disabled={toggling.has(rule.key)}
                    onCheckedChange={(on) => void onToggleEnabled(rule, on)}
                    aria-label={t('fieldEnabled')}
                    onClick={(e) => e.stopPropagation()}
                  />
                )}
              </div>
            </motion.div>
          );
        })}
      </div>
    </>
  );
}

function RuleCard({
  rule,
  contextClusterId,
  contextEnvironment,
  clusterEnvironment,
  lockReason,
  active,
  morph,
  flyOrigin,
  onOpen,
  onToggleEnabled,
}: {
  rule: ClusterRule;
  contextClusterId: number | null;
  contextEnvironment: ClusterRuleEnvironment | null;
  clusterEnvironment?: string;
  lockReason?: string;
  active: boolean;
  morph: ViewMorph;
  flyOrigin: RefObject<HTMLElement | null>;
  onOpen: () => void;
  onToggleEnabled: (on: boolean) => void;
}) {
  const t = useTranslations('monitoring');
  const locale = useLocale();
  const resolved =
    contextEnvironment != null
      ? resolveRuleForEnvironment(rule, contextEnvironment)
      : resolveRuleForCluster(rule, contextClusterId, clusterEnvironment);
  const name = locale === 'en' ? rule.name_en || rule.name : rule.name;
  const description =
    locale === 'en'
      ? rule.description_en || rule.description
      : rule.description;
  const descRef = useRef<HTMLParagraphElement>(null);
  const {triggerProps: descTooltipProps, portal: descTooltipPortal} =
    useOverflowTooltip({
      targetRef: descRef,
      content: description,
    });
  const totalOverrides =
    rule.override_count + (rule.environment_overrides?.length ?? 0);
  const metaSuffix =
    contextClusterId != null || contextEnvironment != null
      ? resolved.source === 'cluster'
        ? ` · ${t('layerCluster')}`
        : resolved.source === 'env'
          ? ` · ${t('sourceEnv')}`
          : ''
      : totalOverrides > 0
        ? ` · ${t('exceptions', {count: totalOverrides})}`
        : '';
  return (
    <motion.div
      layout={morph.layout}
      layoutId={morph.id(rule.key)}
      layoutDependency={morph.layoutDependency}
      transition={morph.transition}
      role='button'
      tabIndex={0}
      data-testid={`rule-card-${rule.key}`}
      onClick={(e) => {
        if (
          (e.target as HTMLElement).closest('button, input, [role="switch"]')
        ) {
          return;
        }
        if (!active) {
          flyOrigin.current = e.currentTarget;
        }
        onOpen();
      }}
      onKeyDown={(e) => {
        if (e.target !== e.currentTarget) {
          return;
        }
        if (e.key === 'Enter' || e.key === ' ') {
          e.preventDefault();
          if (!active) {
            flyOrigin.current = e.currentTarget;
          }
          onOpen();
        }
      }}
      className={cn(
        styles.card,
        active && styles.cardActive,
        !resolved.enabled && layout.rowMuted,
      )}
    >
      <div className={styles.cardRow}>
        <motion.span
          layout={morph.positionLayout}
          layoutId={morph.id(rule.key, 'title')}
          layoutDependency={morph.layoutDependency}
          transition={morph.transition}
          className='min-w-0 flex-1'
          data-detail-name
        >
          <TruncatedText text={name} className={layout.name} />
        </motion.span>
        <motion.span
          layout={morph.positionLayout}
          layoutId={morph.id(rule.key, 'sev')}
          layoutDependency={morph.layoutDependency}
          transition={morph.transition}
          className='shrink-0'
        >
          <SeverityChip
            severity={resolved.severity}
            label={
              resolved.severity === 'critical'
                ? t('severityCritical')
                : t('severityWarning')
            }
          />
        </motion.span>
      </div>
      <motion.p
        ref={descRef}
        layout={morph.positionLayout}
        layoutId={morph.id(rule.key, 'desc')}
        layoutDependency={morph.layoutDependency}
        transition={morph.transition}
        className={cn(layout.sub, styles.clamp2)}
        {...descTooltipProps}
      >
        {description}
      </motion.p>
      {descTooltipPortal}
      <motion.div
        initial={morph.morphing ? {opacity: 0} : false}
        animate={{opacity: 1}}
        transition={morph.fadeTransition}
        className={styles.cardRow}
        style={{alignItems: 'center'}}
      >
        <span className={cn(layout.sub, styles.num, 'min-w-0 truncate')}>
          {formatRuleThreshold(
            {
              threshold: resolved.threshold,
              for_seconds: resolved.forSeconds,
              key: rule.key,
            },
            t,
          )}
          {metaSuffix}
        </span>
        {lockReason ? (
          <DisabledReasonTooltip reason={lockReason}>
            <span
              className='inline-flex shrink-0'
              tabIndex={0}
              onClick={(e) => e.stopPropagation()}
            >
              <Switch
                checked={resolved.enabled}
                disabled
                aria-label={t('fieldEnabled')}
              />
            </span>
          </DisabledReasonTooltip>
        ) : (
          <Switch
            checked={resolved.enabled}
            onCheckedChange={onToggleEnabled}
            onClick={(e) => e.stopPropagation()}
            aria-label={t('fieldEnabled')}
            className='shrink-0'
          />
        )}
      </motion.div>
    </motion.div>
  );
}
