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

import {MetricGuidance} from '@/components/common/cluster/ConfigChecks';

import {RetentionToolbarButton} from '@/components/common/admin/retention/RetentionToolbarButton';
import {useCallback, useEffect, useMemo, useRef, useState} from 'react';
import {usePathname, useRouter, useSearchParams} from 'next/navigation';
import {useLocale, useTranslations} from 'next-intl';
import {
  ArrowUpRight,
  BellOff,
  CheckCheck,
  ChevronRight,
  CircleCheck,
  CircleX,
  Lightbulb,
  Send,
  Zap,
} from 'lucide-react';
import {
  buildAlertTimeWindow,
  buildClusterDashboardHref,
  buildClusterDetailHref,
  buildHostDashboardHref,
  parsePositiveIntId,
} from '@/lib/observability-links';
import {
  AnimatedActivityIcon as Activity,
  AnimatedExternalLinkIcon as ExternalLink,
  AnimatedMoreHorizontalIcon as MoreHorizontal,
  AnimatedXIcon as X,
} from '@/components/icons/animated';
import {AlertStatusChip, DeliveryChip, SeverityChip} from '../status-chips';
import {
  EnvironmentBadge,
  EnvironmentFilterSelect,
  environmentFilterToParam,
  normalizeEnvironment,
  type EnvironmentFilterValue,
} from '@/components/common/cluster/ClusterEnvironment';
import {isProduction} from '@/components/common/sync/environment';
import {NeutralChip, TruncatedText} from '@/components/common/layout';
import {Button} from '@/components/arc/button/button';
import {Checkbox} from '@/components/arc/checkbox/checkbox';
import {Combobox} from '@/components/arc/combobox/combobox';
import {CopyButton} from '@/components/arc/copy-button/copy-button';
import {useDrawerItem} from '@/components/arc/drawer/drawer';
import {DropdownMenu} from '@/components/arc/dropdown-menu/dropdown-menu';
import {EmptyState} from '@/components/arc/empty-state/empty-state';
import {SearchField} from '@/components/arc/search-field/search-field';
import {Select} from '@/components/arc/select/select';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {
  CompactTimeFilter,
  formatToDateTimeLocal,
} from '@/components/common/layout/CompactTimeFilter';
import {TableCard} from '@/components/common/layout/TableCard';
import {
  Timeline,
  type TimelineEvent,
} from '@/components/arc/timeline/timeline';
import {TroubleshootingMemoryCard} from '@/components/common/troubleshooting/TroubleshootingMemoryCard';
import {SaveMemoryDialog} from '@/components/common/troubleshooting/SaveMemoryDialog';
import {syncAutoCloseReason} from '@/components/common/sync/task-alert-utils';
import services from '@/lib/services';
import {
  formatDateTimeMinuteTz,
  resolveDisplayTimezone,
  wallTimeToRFC3339,
} from '@/lib/timezone';
import type {TroubleshootingMemoryEntry} from '@/lib/services/troubleshooting';
import type {
  AlertInstance,
  AlertInstanceFilterParams,
  AlertInstanceStats,
  ClusterRule,
  NotificationDelivery,
} from '@/lib/services/monitoring';
import {cn} from '@/lib/utils';
import {
  alertRowStatus,
  alertScopeOf,
  findEnvOverride,
  formatAgo,
  formatRuleThreshold,
  isCritical,
  minutesAgo,
  type AlertRowStatus,
  type MonitoringTranslator,
} from '../monitoring-utils';
import {DetailHost, useDetailNarrow} from '@/components/common/layout';
import {BatchBar, usePagedSelection} from '@/components/common/layout';
import {ConfirmDialog} from '@/components/common/layout/ConfirmDialog';
import styles from '../monitoring.module.css';
import layout from '@/components/common/layout/list-detail.module.css';

const PAGE_SIZE = 10;
const SILENCE_MINUTES = 30;

const LIFECYCLE_TONE: Record<string, TimelineEvent['tone']> = {
  triggered: 'danger',
  resolved: 'success',
};
const LIFECYCLE_ICON: Record<string, React.ReactNode> = {
  triggered: <Zap className='size-3.5' aria-hidden />,
  notified: <Send className='size-3.5' aria-hidden />,
  acknowledged: <CheckCheck className='size-3.5' aria-hidden />,
  resolved: <CircleCheck className='size-3.5' aria-hidden />,
  closed: <CircleX className='size-3.5' aria-hidden />,
};
const ALL_VALUE = '__all__';

const FILTER_KEYS = [
  'scope',
  'status',
  'severity',
  'environment',
  'cluster_id',
  'q',
  'page',
  'start_time',
  'end_time',
] as const;

function toRFC3339(value: string): string | undefined {
  if (!value) {
    return undefined;
  }
  return wallTimeToRFC3339(value);
}

function StatusCell({
  status,
  t,
}: {
  status: AlertRowStatus;
  t: MonitoringTranslator;
}) {
  return <AlertStatusChip status={status} label={t(`status.${status}`)} />;
}

export interface AlertFilters {
  scope: string;
  status: string;
  severity: string;
  environment: EnvironmentFilterValue;
  clusterId: string;
  query: string;
  page: number;
  startTime: string;
  endTime: string;
}

function readEnvironmentFilter(raw: string | null): EnvironmentFilterValue {
  if (raw === 'prod' || raw === 'test' || raw === 'dev' || raw === 'unset') {
    return raw;
  }
  return 'all';
}

function matchesEnvironmentFilter(
  clusterEnvironment: string | undefined,
  filter: EnvironmentFilterValue,
): boolean {
  if (filter === 'all') {
    return true;
  }
  return (normalizeEnvironment(clusterEnvironment) || 'unset') === filter;
}

function readFilters(
  sp: URLSearchParams,
  initialClusterId?: string | null,
): AlertFilters {
  return {
    scope: sp.get('scope') ?? 'all',
    status: sp.get('status') ?? '',
    severity: sp.get('severity') ?? '',
    environment: readEnvironmentFilter(sp.get('environment')),
    clusterId: sp.get('cluster_id') ?? initialClusterId ?? '',
    query: sp.get('q') ?? '',
    page: Math.max(1, Number(sp.get('page')) || 1),
    startTime: sp.get('start_time') ?? '',
    endTime: sp.get('end_time') ?? '',
  };
}

export function applyAlertFilterChange(
  filters: AlertFilters,
  patch: Partial<AlertFilters>,
  resetPage: boolean,
): AlertFilters {
  const next: AlertFilters = {...filters, ...patch};
  if (resetPage) {
    next.page = 1;
  }
  return next;
}

export function buildAlertInstanceParams(
  f: AlertFilters,
): AlertInstanceFilterParams {
  const params: AlertInstanceFilterParams = {
    page: f.page,
    page_size: PAGE_SIZE,
  };
  if (f.scope === 'cluster' || f.scope === 'job') {
    params.scope = f.scope;
  }
  if (f.status === 'acknowledged' || f.status === 'silenced') {
    params.handling_status = f.status;
    params.status = 'firing';
  } else if (
    f.status === 'firing' ||
    f.status === 'resolved' ||
    f.status === 'closed'
  ) {
    params.status = f.status;
  }
  if (f.severity === 'warning' || f.severity === 'critical') {
    params.severity = f.severity;
  }
  const envParam = environmentFilterToParam(f.environment);
  if (envParam) {
    params.environment = envParam;
  }
  if (f.clusterId) {
    params.cluster_id = f.clusterId;
  }
  const startTime = toRFC3339(f.startTime);
  const endTime = toRFC3339(f.endTime);
  if (startTime) {
    params.start_time = startTime;
  }
  if (endTime) {
    params.end_time = endTime;
  }
  return params;
}

export function findAlertMemories(
  alert: AlertInstance,
  title?: string,
): TroubleshootingMemoryEntry[] {
  const matches = services.troubleshooting.findMatchingMemories({
    fingerprint: alert.rule_key || alert.alert_name,
    title: title || alert.alert_name || alert.rule_key,
    target_type: 'alert',
  });
  const original = alert.source_ref?.original_alert_name?.trim();
  if (matches.length > 0 || !original) {
    return matches;
  }
  return services.troubleshooting.findMatchingMemories({
    fingerprint: original,
    title: original,
    target_type: 'alert',
  });
}

interface AlertsPanelProps {
  initialClusterId?: string | null;
  onOpenRule?: (ruleKey: string) => void;
  onGoRules?: () => void;
}

export function AlertsPanel({
  initialClusterId,
  onOpenRule,
  onGoRules,
}: AlertsPanelProps) {
  const t = useTranslations('monitoring');
  const locale = useLocale();
  const router = useRouter();
  const pathname = usePathname();
  const searchParams = useSearchParams();
  const narrow = useDetailNarrow();
  const ago = useCallback(
    (iso?: string | null) => formatAgo(minutesAgo(iso), t),
    [t],
  );
  const displayName = useCallback(
    (a: AlertInstance) =>
      locale === 'en' ? a.alert_name_en || a.alert_name : a.alert_name,
    [locale],
  );

  const filters = useMemo(
    () =>
      readFilters(
        new URLSearchParams(searchParams.toString()),
        initialClusterId,
      ),
    [searchParams, initialClusterId],
  );
  const {
    scope,
    status,
    severity,
    environment,
    clusterId,
    query,
    page,
    startTime,
    endTime,
  } = filters;

  const [rows, setRows] = useState<AlertInstance[]>([]);
  const [total, setTotal] = useState(0);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [fetchNonce, setFetchNonce] = useState(0);
  const [segStats, setSegStats] = useState<{
    total: number | null;
    stats: AlertInstanceStats | null;
  }>({
    total: null,
    stats: null,
  });
  const [clusterOptions, setClusterOptions] = useState<
    {value: string; label: string; environment?: string}[]
  >([]);
  const [clustersLoaded, setClustersLoaded] = useState(false);
  const [prodConfirm, setProdConfirm] = useState<
    | {kind: 'silence' | 'close'; mode: 'single'; alert: AlertInstance}
    | {kind: 'silence' | 'close'; mode: 'batch'; clusterLabel: string}
    | null
  >(null);
  const [active, setActive] = useState<AlertInstance | null>(null);
  const [actionBusy, setActionBusy] = useState(false);
  const [memoriesVersion, setMemoriesVersion] = useState(0);
  const searchRef = useRef<HTMLInputElement>(null);
  const flyOriginRef = useRef<HTMLElement | null>(null);

  const writeFilters = useCallback(
    (patch: Partial<AlertFilters>, resetPage: boolean) => {
      const params = new URLSearchParams(searchParams.toString());
      for (const k of FILTER_KEYS) {
        params.delete(k);
      }
      const next = applyAlertFilterChange(filters, patch, resetPage);
      if (next.scope !== 'all') {
        params.set('scope', next.scope);
      }
      if (next.status) {
        params.set('status', next.status);
      }
      if (next.severity) {
        params.set('severity', next.severity);
      }
      if (next.environment && next.environment !== 'all') {
        params.set('environment', next.environment);
      }
      if (next.clusterId) {
        params.set('cluster_id', next.clusterId);
      }
      if (next.query) {
        params.set('q', next.query);
      }
      if (next.startTime) {
        params.set('start_time', next.startTime);
      }
      if (next.endTime) {
        params.set('end_time', next.endTime);
      }
      if (next.page > 1) {
        params.set('page', String(next.page));
      }
      router.replace(`${pathname}?${params.toString()}`, {scroll: false});
    },
    [filters, pathname, router, searchParams],
  );

  useEffect(() => {
    let alive = true;
    setLoading(true);
    setError(null);
    services.monitoring
      .getAlertInstances(buildAlertInstanceParams(filters))
      .then((data) => {
        if (!alive) {
          return;
        }
        setRows(Array.isArray(data?.alerts) ? data.alerts : []);
        setTotal(data?.total ?? 0);
        setLoading(false);
      })
      .catch((err) => {
        if (!alive) {
          return;
        }
        setError(err instanceof Error ? err.message : String(err));
        setLoading(false);
      });
    return () => {
      alive = false;
    };
  }, [filters, fetchNonce]);

  useEffect(() => {
    let alive = true;
    Promise.all([
      services.monitoring
        .getAlertInstances({page: 1, page_size: 1})
        .catch(() => null),
      services.cluster.getClusters({current: 1, size: 100}).catch(() => null),
    ])
      .then(([unfiltered, clusters]) => {
        if (!alive) {
          return;
        }
        setSegStats({
          total: unfiltered?.total ?? 0,
          stats: unfiltered?.stats ?? null,
        });
        if (clusters) {
          const items = clusters.clusters ?? [];
          setClusterOptions(
            items.map(
              (c: {id: number; name: string; environment?: string}) => ({
                value: String(c.id),
                label: c.name,
                environment: c.environment,
              }),
            ),
          );
          setClustersLoaded(true);
        }
      })
      .catch(() => undefined);
    return () => {
      alive = false;
    };
  }, [fetchNonce]);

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

  const patchInstance = useCallback(
    (alertId: string, result: Partial<AlertInstance>) => {
      setRows((prev) =>
        prev.map((a) => (a.alert_id === alertId ? {...a, ...result} : a)),
      );
      setActive((prev) =>
        prev?.alert_id === alertId ? {...prev, ...result} : prev,
      );
    },
    [],
  );

  const filteredClusterOptions = useMemo(
    () =>
      clusterOptions.filter((c) =>
        matchesEnvironmentFilter(c.environment, environment),
      ),
    [clusterOptions, environment],
  );

  const handleEnvironmentChange = useCallback(
    (nextEnv: EnvironmentFilterValue) => {
      const keepCluster =
        Boolean(clusterId) &&
        (nextEnv === 'all' ||
          !clustersLoaded ||
          clusterOptions.some(
            (c) =>
              c.value === clusterId &&
              matchesEnvironmentFilter(c.environment, nextEnv),
          ));
      writeFilters(
        {
          environment: nextEnv,
          ...(clusterId && !keepCluster ? {clusterId: ''} : {}),
        },
        true,
      );
    },
    [clusterId, clusterOptions, clustersLoaded, writeFilters],
  );

  const clusterEnvMap = useMemo(() => {
    const map = new Map<string, string>();
    for (const c of clusterOptions) {
      if (c.environment) {
        map.set(c.value, c.environment);
      }
    }
    return map;
  }, [clusterOptions]);

  const alertEnvironment = useCallback(
    (alert: AlertInstance) =>
      alert.environment || clusterEnvMap.get(alert.cluster_id) || undefined,
    [clusterEnvMap],
  );

  const isProdAlert = useCallback(
    (alert: AlertInstance) =>
      isProduction({environment: alertEnvironment(alert)}),
    [alertEnvironment],
  );

  const runAction = useCallback(
    async (alert: AlertInstance, kind: 'ack' | 'silence' | 'close') => {
      setActionBusy(true);
      try {
        const result =
          kind === 'ack'
            ? await services.monitoring.acknowledgeAlertInstance(alert.alert_id)
            : kind === 'silence'
              ? await services.monitoring.silenceAlertInstance(alert.alert_id, {
                  duration_minutes: SILENCE_MINUTES,
                })
              : await services.monitoring.closeAlertInstance(alert.alert_id);
        patchInstance(alert.alert_id, result as Partial<AlertInstance>);
      } catch (err) {
        setError(err instanceof Error ? err.message : String(err));
      } finally {
        setActionBusy(false);
      }
    },
    [patchInstance],
  );

  const requestAction = useCallback(
    (alert: AlertInstance, kind: 'ack' | 'silence' | 'close') => {
      if ((kind === 'silence' || kind === 'close') && isProdAlert(alert)) {
        setProdConfirm({kind, mode: 'single', alert});
        return;
      }
      void runAction(alert, kind);
    },
    [isProdAlert, runAction],
  );

  const pageItems = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) {
      return rows;
    }
    return rows.filter(
      (a) =>
        a.alert_name.toLowerCase().includes(q) ||
        (a.alert_name_en ?? '').toLowerCase().includes(q) ||
        a.rule_key.toLowerCase().includes(q) ||
        a.cluster_name.toLowerCase().includes(q),
    );
  }, [rows, query]);

  const pageAlertIds = useMemo(
    () => pageItems.map((a) => a.alert_id),
    [pageItems],
  );
  const {
    ids: selected,
    setIds: setSelected,
    toggle: toggleSelect,
    togglePage: toggleSelectAllPage,
    pageAllSelected,
    pageSomeSelected,
  } = usePagedSelection(pageAlertIds);
  const [batchBusy, setBatchBusy] = useState(false);
  const [batchResult, setBatchResult] = useState<{
    ok: number;
    skipped: number;
    failed: number;
  } | null>(null);

  const runBatch = useCallback(
    async (kind: 'ack' | 'silence' | 'close') => {
      const targets = rows.filter((a) => selected.has(a.alert_id));
      if (targets.length === 0) {
        return;
      }
      setBatchBusy(true);
      setBatchResult(null);
      const outcome = {ok: 0, skipped: 0, failed: 0};
      try {
        for (const alert of targets) {
          const eligible =
            kind === 'close'
              ? alert.status !== 'closed'
              : alertRowStatus(alert) === 'firing';
          if (!eligible) {
            outcome.skipped += 1;
            continue;
          }
          try {
            const result =
              kind === 'ack'
                ? await services.monitoring.acknowledgeAlertInstance(
                    alert.alert_id,
                  )
                : kind === 'silence'
                  ? await services.monitoring.silenceAlertInstance(
                      alert.alert_id,
                      {
                        duration_minutes: SILENCE_MINUTES,
                      },
                    )
                  : await services.monitoring.closeAlertInstance(alert.alert_id);
            patchInstance(alert.alert_id, result as Partial<AlertInstance>);
            outcome.ok += 1;
          } catch {
            outcome.failed += 1;
          }
        }
      } finally {
        setBatchBusy(false);
        setBatchResult(outcome);
      }
    },
    [rows, selected, patchInstance],
  );

  const requestBatch = useCallback(
    (kind: 'ack' | 'silence' | 'close') => {
      if (kind === 'silence' || kind === 'close') {
        const prodTargets = rows.filter((a) => {
          if (!selected.has(a.alert_id)) {
            return false;
          }
          const eligible =
            kind === 'close'
              ? a.status !== 'closed'
              : alertRowStatus(a) === 'firing';
          return eligible && isProdAlert(a);
        });
        if (prodTargets.length > 0) {
          const names = Array.from(
            new Set(
              prodTargets.map((a) => a.cluster_name || a.cluster_id || '-'),
            ),
          );
          setProdConfirm({kind, mode: 'batch', clusterLabel: names.join('、')});
          return;
        }
      }
      void runBatch(kind);
    },
    [isProdAlert, rows, runBatch, selected],
  );

  useEffect(() => {
    setSelected(new Set());
  }, [scope, environment, clusterId, setSelected]);

  const [deleteOpen, setDeleteOpen] = useState(false);
  const runDelete = useCallback(async () => {
    const targetIds = Array.from(selected);
    if (targetIds.length === 0) {
      return;
    }
    setBatchBusy(true);
    setBatchResult(null);
    try {
      const data =
        await services.monitoring.batchDeleteAlertInstances(targetIds);
      const deletedIds = new Set(
        data.results.filter((r) => r.result === 'deleted').map((r) => r.id),
      );
      setFetchNonce((n) => n + 1);
      setSelected(new Set());
      setActive((prev) => (prev && deletedIds.has(prev.alert_id) ? null : prev));
      setBatchResult({ok: data.deleted, skipped: data.skipped, failed: 0});
    } catch {
      setBatchResult({ok: 0, skipped: 0, failed: targetIds.length});
    } finally {
      setBatchBusy(false);
    }
  }, [selected, setSelected]);

  const hasActiveFilter = Boolean(
    status || severity || environment !== 'all' || clusterId || scope !== 'all',
  );
  const anyFilterActive = Boolean(
    status ||
      severity ||
      environment !== 'all' ||
      clusterId ||
      query.trim() ||
      startTime ||
      endTime ||
      scope !== 'all',
  );
  const clearAllFilters = useCallback(
    () =>
      writeFilters(
        {
          status: '',
          severity: '',
          environment: 'all',
          clusterId: '',
          query: '',
          startTime: '',
          endTime: '',
          scope: 'all',
        },
        true,
      ),
    [writeFilters],
  );

  const [activePreset, setActivePreset] = useState<number | null>(null);
  const applyTimePreset = useCallback(
    (minutes: number) => {
      setActivePreset(minutes);
      const now = new Date();
      writeFilters(
        {
          startTime: formatToDateTimeLocal(
            new Date(now.getTime() - minutes * 60_000),
          ),
          endTime: formatToDateTimeLocal(now),
        },
        true,
      );
    },
    [writeFilters],
  );

  const alertMemoryMap = useMemo(() => {
    const map = new Map<string, boolean>();
    for (const a of rows) {
      if (findAlertMemories(a, displayName(a)).length > 0) {
        map.set(a.alert_id, true);
      }
    }
    return map;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [rows, memoriesVersion]);

  const navigateToDiagnostics = useCallback(
    (alert: AlertInstance) => {
      const params = new URLSearchParams();
      if (alert.cluster_id) {
        params.set('cluster_id', alert.cluster_id);
      }
      params.set('source', 'alerts');
      params.set('alert_id', alert.alert_id);
      router.push(`/diagnostics?${params.toString()}`);
    },
    [router],
  );

  const totalPages = Math.max(1, Math.ceil(total / PAGE_SIZE));

  const drawerAlert = useDrawerItem(active);

  const activeIndex = active
    ? pageItems.findIndex((a) => a.alert_id === active.alert_id)
    : -1;
  const detailNav =
    active && activeIndex >= 0
      ? {
          index: activeIndex,
          total: pageItems.length,
          onPrev: () =>
            activeIndex > 0 && setActive(pageItems[activeIndex - 1]),
          onNext: () =>
            activeIndex < pageItems.length - 1 &&
            setActive(pageItems[activeIndex + 1]),
        }
      : undefined;

  const onRowKeyDown = (
    e: React.KeyboardEvent<HTMLElement>,
    alert: AlertInstance,
  ) => {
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
      if (active?.alert_id !== alert.alert_id) {
        flyOriginRef.current = e.currentTarget;
      }
      setActive(alert);
    }
  };

  const segCount = (n?: number) =>
    n == null ? undefined : <span className={layout.count}>{n}</span>;

  const retry = useCallback(() => {
    setError(null);
    setFetchNonce((n) => n + 1);
  }, []);

  const statsCells: {
    label: string;
    value: number | null;
    active: boolean;
    onClick: () => void;
  }[] = [
    {
      label: t('chipAll'),
      value: segStats.total,
      active: !status,
      onClick: () => writeFilters({status: ''}, true),
    },
    {
      label: t('status.firing'),
      value: segStats.stats?.firing ?? null,
      active: status === 'firing',
      onClick: () => writeFilters({status: 'firing'}, true),
    },
    {
      label: t('status.resolved'),
      value: segStats.stats?.resolved ?? null,
      active: status === 'resolved',
      onClick: () => writeFilters({status: 'resolved'}, true),
    },
  ];

  return (
    <div className={cn(layout.page, layout.pageViewport)}>
      <div
        className={styles.statsBar}
        role='group'
        aria-label={t('alertStatusLabel')}
      >
        {statsCells.map((m) => (
          <button
            key={m.label}
            type='button'
            aria-pressed={m.active}
            onClick={m.onClick}
            className={cn(styles.statCell, m.active && styles.statCellActive)}
          >
            <span className={styles.statLabel}>{m.label}</span>
            <span className={styles.statValue}>{m.value ?? '–'}</span>
          </button>
        ))}
      </div>

      <div className={layout.toolbar}>
        <SegmentedControl
          label={t('alertStatusLabel')}
          value={status || 'all'}
          onValueChange={(v) =>
            writeFilters({status: v === 'all' ? '' : v}, true)
          }
          options={[
            {
              value: 'all',
              label: t('chipAll'),
              accessory: segCount(segStats.total ?? undefined),
            },
            {
              value: 'firing',
              label: t('status.firing'),
              accessory: segCount(segStats.stats?.firing),
            },
            {value: 'acknowledged', label: t('status.acknowledged')},
            {value: 'silenced', label: t('status.silenced')},
            {
              value: 'resolved',
              label: t('status.resolved'),
              accessory: segCount(segStats.stats?.resolved),
            },
          ]}
        />
        <div className={layout.toolbarSearch}>
          <SearchField
            ref={searchRef}
            label={t('alertSearchLabel')}
            value={query}
            onValueChange={(v) => writeFilters({query: v}, true)}
            placeholder={t('alertSearchPlaceholder')}
            clearLabel={t('searchClear')}
            onKeyDown={(e) => {
              if (e.key === 'Escape' && query) {
                writeFilters({query: ''}, true);
              }
            }}
          />
        </div>
        <div className={cn(layout.filterCtrl, layout.filterWsm)}>
          <Select
            label={t('alertScopeLabel')}
            value={scope}
            onValueChange={(v) => writeFilters({scope: v}, true)}
            displayValue={scope === 'all' ? t('alertScopeLabel') : undefined}
            options={[
              {value: 'all', label: t('scopeAll')},
              {value: 'cluster', label: t('scopeCluster')},
              {value: 'job', label: t('scopeJob')},
            ]}
          />
        </div>
        <div className={cn(layout.filterCtrl, layout.filterWsm)}>
          <Select
            label={t('fieldSeverity')}
            value={severity || ALL_VALUE}
            onValueChange={(v) =>
              writeFilters({severity: v === ALL_VALUE ? '' : v}, true)
            }
            displayValue={!severity ? t('fieldSeverity') : undefined}
            options={[
              {value: ALL_VALUE, label: t('scopeAll')},
              {value: 'warning', label: t('severityWarning')},
              {value: 'critical', label: t('severityCritical')},
            ]}
          />
        </div>
        <div className={cn(layout.filterCtrl, styles.envFilterW)}>
          <EnvironmentFilterSelect
            value={environment}
            onValueChange={handleEnvironmentChange}
            ariaLabel={t('envFilter')}
            dataTestId='alerts-env-filter'
            className='w-full min-w-[172px]'
          />
        </div>
        <div className={cn(layout.filterCtrl, styles.filterW)}>
          <Combobox
            label={t('colCluster')}
            value={clusterId || ALL_VALUE}
            onValueChange={(v) =>
              writeFilters(
                {clusterId: v === ALL_VALUE || v === '' ? '' : v},
                true,
              )
            }
            displayValue={!clusterId ? t('colCluster') : undefined}
            placeholder={t('colCluster')}
            options={[
              {value: ALL_VALUE, label: t('scopeAll')},
              ...filteredClusterOptions,
            ]}
          />
        </div>
        <CompactTimeFilter
          className='border-t-0 pt-0'
          startTime={startTime}
          endTime={endTime}
          activePreset={activePreset}
          onApplyPreset={applyTimePreset}
          onStartTimeChange={(v) => {
            setActivePreset(null);
            writeFilters({startTime: v}, true);
          }}
          onEndTimeChange={(v) => {
            setActivePreset(null);
            writeFilters({endTime: v}, true);
          }}
          onClear={() => {
            setActivePreset(null);
            writeFilters({startTime: '', endTime: ''}, true);
          }}
        />
        {hasActiveFilter ? (
          <Button
            type='button'
            variant='ghost'
            size='sm'
            onClick={clearAllFilters}
          >
            {t('clearFilters')}
          </Button>
        ) : null}
        <div className={layout.toolbarRight}>
          <RetentionToolbarButton domain='alert_history' />
        </div>
      </div>

      <div className={layout.split}>
        <div className={layout.listCol} data-mcols='alerts'>
          <TableCard
            loading={loading}
            hasData={pageItems.length > 0}
            skeletonColumns={7}
            skeletonRows={8}
            error={error}
            onRetry={retry}
            empty={
              <EmptyState
                title={
                  anyFilterActive
                    ? t('emptyFilteredTitle')
                    : t('emptyAlertsTitle')
                }
                description={
                  anyFilterActive
                    ? (segStats.stats?.firing ?? 0) > 0
                      ? t('emptyFilteredWithFiring', {
                          count: segStats.stats?.firing ?? 0,
                        })
                      : environment !== 'all'
                        ? t('alertsEnvEmptyDesc')
                        : t('emptyFilteredDesc')
                    : t('emptyAlertsDesc')
                }
                action={
                  anyFilterActive ? (
                    <Button
                      type='button'
                      variant='secondary'
                      size='sm'
                      onClick={clearAllFilters}
                    >
                      {t('clearFilters')}
                    </Button>
                  ) : (
                    <Button type='button' size='sm' onClick={onGoRules}>
                      {t('emptyAlertsAction')}
                    </Button>
                  )
                }
              />
            }
            pagination={{
              currentPage: page,
              totalPages,
              pageSize: PAGE_SIZE,
              totalItems: total,
              onPageChange: (p) => writeFilters({page: p}, false),
            }}
          >
            <div className={cn(layout.rowHead, styles.tableArea)}>
              <Checkbox
                checked={
                  pageAllSelected ? true : pageSomeSelected ? 'indeterminate' : false
                }
                onCheckedChange={(v) => toggleSelectAllPage(v === true)}
                aria-label={t('selectAll')}
              />
              <span>{t('colStatus')}</span>
              <span>{t('colAlert')}</span>
              <span>{t('fieldSeverity')}</span>
              <span>{t('colScope')}</span>
              <span>{t('colCluster')}</span>
              <span>{t('colTime')}</span>
              <span />
            </div>
            <div className={cn(layout.tableScroll, styles.tableArea)}>
              {pageItems.map((alert) => {
                const rowStatus = alertRowStatus(alert);
                return (
                  <div
                    key={alert.alert_id}
                    data-testid={`alert-row-${alert.alert_id}`}
                    data-mrow={alert.alert_id}
                    role='button'
                    tabIndex={0}
                    onClick={(e) => {
                      if (
                        (e.target as HTMLElement).closest(
                          'button, a, input, select, [role="menu"], [role="checkbox"]',
                        )
                      ) {
                        return;
                      }
                      if (active?.alert_id !== alert.alert_id) {
                        flyOriginRef.current = e.currentTarget;
                      }
                      setActive(alert);
                    }}
                    onKeyDown={(e) => onRowKeyDown(e, alert)}
                    className={cn(
                      layout.row,
                      active?.alert_id === alert.alert_id && layout.rowActive,
                    )}
                  >
                    <Checkbox
                      checked={selected.has(alert.alert_id)}
                      onCheckedChange={(v) =>
                        toggleSelect(alert.alert_id, v === true)
                      }
                      aria-label={t('selectAlert', {name: displayName(alert)})}
                    />
                    <StatusCell status={rowStatus} t={t} />
                    <div className={layout.rowName}>
                      <span className={layout.rowNameInline}>
                        <TruncatedText
                          text={displayName(alert)}
                          className={layout.name}
                          detailName
                        />
                        {alertMemoryMap.get(alert.alert_id) ? (
                          <Lightbulb
                            className={cn(
                              'size-3.5 shrink-0',
                              styles.accentText,
                            )}
                            aria-hidden
                          />
                        ) : null}
                      </span>
                      <TruncatedText
                        text={alert.rule_key}
                        className={cn(layout.sub, styles.mono)}
                      />
                    </div>
                    <SeverityChip
                      severity={alert.severity}
                      label={
                        isCritical(alert)
                          ? t('severityCritical')
                          : t('severityWarning')
                      }
                    />
                    <NeutralChip>
                      {alertScopeOf(alert) === 'cluster'
                        ? t('scopeCluster')
                        : t('scopeJob')}
                    </NeutralChip>
                    <div className={styles.clusterInline}>
                      <EnvironmentBadge
                        environment={alertEnvironment(alert)}
                        className='shrink-0'
                      />
                      <TruncatedText
                        text={alert.cluster_name}
                        className={layout.sub}
                      />
                    </div>
                    <span className={cn(layout.sub, styles.num, styles.nowrap)}>
                      {ago(alert.firing_at || alert.created_at)}
                    </span>
                    <div className={layout.rowActions}>
                      <DropdownMenu
                        trigger={
                          <Button
                            type='button'
                            variant='ghost'
                            size='sm'
                            iconOnly
                            aria-label={t('moreActions')}
                          >
                            <MoreHorizontal className='size-4' aria-hidden />
                          </Button>
                        }
                        items={[
                          {
                            label: t('actionAck'),
                            icon: <CheckCheck className='size-4' aria-hidden />,
                            disabled: rowStatus !== 'firing' || actionBusy,
                            onSelect: () => void runAction(alert, 'ack'),
                          },
                          {
                            label: t('actionSilence'),
                            icon: <BellOff className='size-4' aria-hidden />,
                            disabled: rowStatus !== 'firing' || actionBusy,
                            onSelect: () => requestAction(alert, 'silence'),
                          },
                          {
                            label: t('actionClose'),
                            icon: <X className='size-4' aria-hidden />,
                            destructive: true,
                            separatorBefore: true,
                            disabled: alert.status === 'closed' || actionBusy,
                            onSelect: () => requestAction(alert, 'close'),
                          },
                        ]}
                      />
                    </div>
                  </div>
                );
              })}
            </div>
            <div className={styles.mobileList}>
              {pageItems.map((alert) => (
                <MobileAlertCard
                  key={alert.alert_id}
                  alert={alert}
                  environment={alertEnvironment(alert)}
                  ago={ago}
                  hasMemory={alertMemoryMap.get(alert.alert_id) ?? false}
                  onOpen={() => setActive(alert)}
                />
              ))}
            </div>
          </TableCard>

          <BatchBar
            selectedCount={selected.size}
            busy={batchBusy}
            result={
              batchResult
                ? t('batchResult', {
                    ok: batchResult.ok,
                    failed: batchResult.failed,
                    skipped: batchResult.skipped,
                  })
                : null
            }
            onClear={() => {
              setSelected(new Set());
              setBatchResult(null);
            }}
          >
            <Button
              type='button'
              size='sm'
              variant='secondary'
              disabled={batchBusy}
              onClick={() => void runBatch('ack')}
            >
              {t('actionAck')}
            </Button>
            <Button
              type='button'
              size='sm'
              variant='secondary'
              disabled={batchBusy}
              onClick={() => requestBatch('silence')}
            >
              {t('actionSilence')}
            </Button>
            <Button
              type='button'
              size='sm'
              variant='secondary'
              disabled={batchBusy}
              onClick={() => requestBatch('close')}
            >
              {t('actionClose')}
            </Button>
            <Button
              type='button'
              size='sm'
              variant='danger'
              disabled={batchBusy}
              onClick={() => setDeleteOpen(true)}
              data-testid='alert-batch-delete'
            >
              {t('actionDelete')}
            </Button>
          </BatchBar>
          <ConfirmDialog
            open={deleteOpen}
            onOpenChange={setDeleteOpen}
            title={t('deleteConfirmTitle', {count: selected.size})}
            description={t('deleteConfirmDesc')}
            cancelLabel={t('deleteConfirmCancel')}
            confirmLabel={t('deleteConfirmAction')}
            confirmVariant='danger'
            onConfirm={() => {
              setDeleteOpen(false);
              void runDelete();
            }}
            dialogTestId='alert-delete-confirm'
            confirmTestId='alert-delete-confirm-action'
          />
          <ConfirmDialog
            open={prodConfirm != null}
            onOpenChange={(open) => {
              if (!open) {
                setProdConfirm(null);
              }
            }}
            title={
              prodConfirm?.kind === 'close'
                ? t('prodAlertCloseConfirmTitle')
                : t('prodAlertSilenceConfirmTitle')
            }
            description={
              prodConfirm
                ? t(
                    prodConfirm.kind === 'close'
                      ? 'prodAlertCloseConfirmDesc'
                      : 'prodAlertSilenceConfirmDesc',
                    {
                      cluster:
                        prodConfirm.mode === 'single'
                          ? prodConfirm.alert.cluster_name ||
                            prodConfirm.alert.cluster_id ||
                            '-'
                          : prodConfirm.clusterLabel,
                    },
                  )
                : undefined
            }
            cancelLabel={t('deleteConfirmCancel')}
            confirmLabel={
              prodConfirm?.kind === 'close'
                ? t('actionClose')
                : t('actionSilence')
            }
            confirmVariant={prodConfirm?.kind === 'close' ? 'danger' : 'primary'}
            onConfirm={() => {
              const pending = prodConfirm;
              setProdConfirm(null);
              if (!pending) {
                return;
              }
              if (pending.mode === 'single') {
                void runAction(pending.alert, pending.kind);
              } else {
                void runBatch(pending.kind);
              }
            }}
            dialogTestId='prod-alert-confirm'
            confirmTestId='prod-alert-confirm-action'
          />
        </div>

        <DetailHost
          open={active != null}
          hasContent={drawerAlert != null}
          onOpenChange={(o) => !o && setActive(null)}
          narrow={narrow}
          title={drawerAlert ? displayName(drawerAlert) : ''}
          meta={drawerAlert?.cluster_name}
          nav={detailNav}
          flyOrigin={flyOriginRef}
          nameSlot='title'
        >
          {drawerAlert ? (
            <AlertDetailBody
              key={drawerAlert.alert_id}
              alert={drawerAlert}
              environment={alertEnvironment(drawerAlert)}
              ago={ago}
              memoriesVersion={memoriesVersion}
              onMemorySaved={() => setMemoriesVersion((v) => v + 1)}
              onNavigateDiagnostics={navigateToDiagnostics}
              onOpenRule={onOpenRule}
              onAck={() => void runAction(drawerAlert, 'ack')}
              onSilence={() => requestAction(drawerAlert, 'silence')}
            />
          ) : null}
        </DetailHost>
      </div>
    </div>
  );
}

function MobileAlertCard({
  alert,
  environment,
  ago,
  hasMemory,
  onOpen,
}: {
  alert: AlertInstance;
  environment?: string;
  ago: (iso?: string | null) => string;
  hasMemory: boolean;
  onOpen: () => void;
}) {
  const t = useTranslations('monitoring');
  const locale = useLocale();
  return (
    <button type='button' className={styles.mobileCard} onClick={onOpen}>
      <span className={layout.rowNameInline}>
        <StatusCell status={alertRowStatus(alert)} t={t} />
        <span className={cn(layout.name, 'min-w-0 flex-1')}>
          {locale === 'en'
            ? alert.alert_name_en || alert.alert_name
            : alert.alert_name}
        </span>
        {hasMemory ? (
          <Lightbulb
            className={cn('size-3.5 shrink-0', styles.accentText)}
            aria-hidden
          />
        ) : null}
        <ChevronRight
          className={cn('size-4 shrink-0', layout.muted)}
          aria-hidden
        />
      </span>
      <span className={styles.mobileCardMeta}>
        <SeverityChip
          severity={alert.severity}
          label={
            isCritical(alert) ? t('severityCritical') : t('severityWarning')
          }
        />
        <NeutralChip>
          {alertScopeOf(alert) === 'cluster'
            ? t('scopeCluster')
            : t('scopeJob')}
        </NeutralChip>
        <span className={styles.clusterInline}>
          <EnvironmentBadge environment={environment} className='shrink-0' />
          <span className={styles.truncate}>{alert.cluster_name}</span>
        </span>
        <span className={cn(styles.nowrap, styles.num)}>
          {ago(alert.firing_at || alert.created_at)}
        </span>
      </span>
    </button>
  );
}

function AlertDetailBody({
  alert,
  environment,
  ago,
  memoriesVersion,
  onMemorySaved,
  onNavigateDiagnostics,
  onOpenRule,
  onAck,
  onSilence,
}: {
  alert: AlertInstance;
  environment?: string;
  ago: (iso?: string | null) => string;
  memoriesVersion: number;
  onMemorySaved: () => void;
  onNavigateDiagnostics: (alert: AlertInstance) => void;
  onOpenRule?: (ruleKey: string) => void;
  onAck: () => void;
  onSilence: () => void;
}) {
  const t = useTranslations('monitoring');
  const tMc = useTranslations('monitoringCenter');
  const tAlert = useTranslations('syncAlert');
  const tObs = useTranslations('observability');
  const tsT = useTranslations('troubleshooting');
  const locale = useLocale();
  const alertDisplayName =
    locale === 'en'
      ? alert.alert_name_en || alert.alert_name
      : alert.alert_name;
  const router = useRouter();
  const rowStatus = alertRowStatus(alert);
  const [rule, setRule] = useState<ClusterRule | null>(null);
  const [deliveries, setDeliveries] = useState<NotificationDelivery[]>([]);
  const [memoryDialogOpen, setMemoryDialogOpen] = useState(false);

  const matchedMemories = useMemo(
    () => findAlertMemories(alert, alertDisplayName),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [alert, memoriesVersion],
  );
  const primaryMemory: TroubleshootingMemoryEntry | null =
    matchedMemories[0] ?? null;

  useEffect(() => {
    let alive = true;
    if (alertScopeOf(alert) === 'cluster' && alert.rule_key) {
      services.monitoring
        .getClusterRule(alert.rule_key)
        .then((r) => alive && setRule(r))
        .catch(() => undefined);
    }
    services.monitoring
      .listNotificationDeliveries({
        cluster_id: alert.cluster_id || undefined,
        page: 1,
        page_size: 50,
      })
      .then((d) => {
        if (!alive) {
          return;
        }
        setDeliveries(
          (d?.deliveries ?? [])
            .filter((x) => x.alert_id === alert.alert_id)
            .slice(0, 10),
        );
      })
      .catch(() => undefined);
    return () => {
      alive = false;
    };
  }, [alert]);

  const override = rule?.overrides?.find(
    (o) => String(o.cluster_id) === alert.cluster_id,
  );
  const envOverride = rule ? findEnvOverride(rule, environment) : null;
  const timelineEvents = useMemo<TimelineEvent[]>(() => {
    const evs: {key: string; at?: string | null; note?: string}[] = [
      {key: 'triggered', at: alert.firing_at || alert.created_at},
    ];
    for (const d of deliveries) {
      evs.push({
        key: 'notified',
        at: d.sent_at || d.created_at,
        note: d.channel_name,
      });
    }
    if (alert.acknowledged_at) {
      evs.push({
        key: 'acknowledged',
        at: alert.acknowledged_at,
        note: alert.acknowledged_by,
      });
    }
    if (alert.resolved_at) {
      evs.push({key: 'resolved', at: alert.resolved_at});
    }
    if (alert.closed_at) {
      evs.push({key: 'closed', at: alert.closed_at, note: alert.closed_by});
    }
    return evs
      .filter((ev): ev is {key: string; at: string; note?: string} =>
        Boolean(ev.at),
      )
      .map((ev, i) => ({
        id: `${ev.key}-${i}`,
        at: ev.at,
        title: t(`timelineKind.${ev.key}`),
        meta: ev.note,
        tone: LIFECYCLE_TONE[ev.key],
        icon: LIFECYCLE_ICON[ev.key],
      }));
  }, [alert, deliveries, t]);

  return (
    <div className={layout.detailCol}>
      <div className={styles.metaBand}>
        <SeverityChip
          severity={alert.severity}
          label={
            isCritical(alert) ? t('severityCritical') : t('severityWarning')
          }
        />
        <StatusCell status={rowStatus} t={t} />
        <EnvironmentBadge environment={environment} className='ml-auto shrink-0' />
      </div>

      <div className={layout.detailScroll}>
        {alert.summary || alert.description ? (
          <AlertPayload
            clusterId={parsePositiveIntId(alert.cluster_id)}
            text={alert.summary || alert.description || ''}
            textClass={styles.descText}
          />
        ) : null}
        {alert.description && alert.description !== alert.summary ? (
          <AlertPayload
            clusterId={parsePositiveIntId(alert.cluster_id)}
            text={alert.description}
            textClass={styles.hintBox}
          />
        ) : null}

        {alert.rule_key ? (
          <div className={styles.groupInner}>
            <div className={styles.kvRow}>
              <span className={styles.kvKey}>{t('hitRule')}</span>
              <span className={styles.kvVal}>
                <button
                  type='button'
                  className={styles.linkBtn}
                  style={{fontSize: 'inherit', fontWeight: 500}}
                  onClick={() => onOpenRule?.(alert.rule_key)}
                >
                  {alert.rule_key}
                </button>
                {rule ? (
                  <span className={layout.muted}>
                    {' · '}
                    {override
                      ? t('fromException')
                      : envOverride
                        ? t('sourceEnv')
                        : t('fromGlobal')}
                    {' · '}
                    <span className={styles.nowrap}>
                      {formatRuleThreshold(rule, t)}
                    </span>
                  </span>
                ) : null}
              </span>
            </div>
          </div>
        ) : null}

        <TroubleshootingMemoryCard
          matchedMemory={primaryMemory}
          totalMatches={matchedMemories.length}
          onAddOrEdit={() => setMemoryDialogOpen(true)}
        />

        <div className={layout.sectionStack} style={{gap: 8}}>
          <span className={layout.sectionTitle}>
            {tMc('alerts.contextAndTopology')}
          </span>
          <div className={styles.groupInner}>
            <div className={styles.kvRow}>
              <span className={styles.kvKey}>
                {tMc('alerts.belongCluster')}
              </span>
              <span className={cn(styles.kvVal, styles.clusterInline)}>
                <EnvironmentBadge environment={environment} className='shrink-0' />
                <span className={styles.truncate}>
                  {alert.cluster_name || alert.cluster_id || '-'}
                </span>
              </span>
            </div>
            {alert.source_ref?.hostname ? (
              <div className={styles.kvRow}>
                <span className={styles.kvKey}>
                  {tMc('alerts.affectedHost')}
                </span>
                <span className={cn(styles.kvVal, styles.mono)}>
                  {alert.source_ref.hostname}
                </span>
              </div>
            ) : null}
            {alert.source_ref?.process_name ? (
              <div className={styles.kvRow}>
                <span className={styles.kvKey}>
                  {tMc('alerts.associatedProcess')}
                </span>
                <span className={cn(styles.kvVal, styles.mono)}>
                  {alert.source_ref.process_name}
                </span>
              </div>
            ) : null}
            {alert.source_ref?.event_id ? (
              <div className={styles.kvRow}>
                <span className={styles.kvKey}>
                  {tMc('alerts.associatedEventId')}
                </span>
                <span className={cn(styles.kvVal, styles.mono)}>
                  #{alert.source_ref.event_id}
                </span>
              </div>
            ) : null}
            {alert.source_ref?.original_alert_name ? (
              <div className={styles.kvRow}>
                <span className={styles.kvKey}>{t('originalAlertName')}</span>
                <span className={cn(styles.kvVal, styles.mono)}>
                  {alert.source_ref.original_alert_name}
                </span>
              </div>
            ) : null}
            {alert.source_ref?.task_id ? (
              <div className={styles.kvRow}>
                <span className={styles.kvKey}>
                  {tAlert('policyTaskColumn')}
                </span>
                <span
                  className={styles.kvVal}
                  title={alert.source_ref.task_name}
                >
                  {alert.source_ref.task_name || `#${alert.source_ref.task_id}`}
                </span>
              </div>
            ) : null}
            {alert.source_ref?.job_id ? (
              <div className={styles.kvRow}>
                <span className={styles.kvKey}>{tAlert('jobLabel')}</span>
                <span className={cn(styles.kvVal, styles.mono, styles.nowrap)}>
                  #{alert.source_ref.job_id}
                  {alert.source_ref.engine_job_id
                    ? ` · ${alert.source_ref.engine_job_id}`
                    : ''}
                </span>
              </div>
            ) : null}
            {syncAutoCloseReason(alert.source_ref?.resolve_reason) ? (
              <div className={styles.kvRow}>
                <span className={styles.kvKey}>
                  {tAlert('closeReasonLabel')}
                </span>
                <span className={styles.kvVal}>
                  {tAlert(
                    `closeReason_${syncAutoCloseReason(alert.source_ref?.resolve_reason)}`,
                  )}
                </span>
              </div>
            ) : null}
            {alert.source_ref?.reminders_paused ? (
              <div className={styles.kvRow}>
                <span className={styles.warningText}>
                  {tAlert('remindersPausedHint')}
                </span>
              </div>
            ) : null}
            {(alert.source_ref?.occurrence_count ?? 0) > 0 ? (
              <div className={styles.kvRow}>
                <span className={styles.kvKey}>
                  {tAlert('occurrenceLabel')}
                </span>
                <span className={styles.kvVal}>
                  {tAlert('occurrences', {
                    count: alert.source_ref?.occurrence_count ?? 0,
                  })}
                </span>
              </div>
            ) : null}
            {alert.source_ref?.link ||
            parsePositiveIntId(alert.cluster_id) ||
            alert.source_ref?.hostname ? (
              <div className={cn(styles.kvRow, 'flex-wrap gap-1.5')}>
                <span className={layout.detailFootGrow} />
                {parsePositiveIntId(alert.cluster_id) ? (
                  <>
                    <Button
                      type='button'
                      variant='secondary'
                      size='sm'
                      data-testid='alert-open-cluster-dashboard'
                      onClick={() =>
                        router.push(
                          buildClusterDashboardHref({
                            clusterId: alert.cluster_id,
                            node: alert.source_ref?.hostname,
                            ...buildAlertTimeWindow(
                              alert.firing_at || alert.created_at,
                            ),
                          }),
                        )
                      }
                    >
                      <ArrowUpRight className='size-3.5' aria-hidden />
                      {tObs('clusterDashboard')}
                    </Button>
                    <Button
                      type='button'
                      variant='secondary'
                      size='sm'
                      data-testid='alert-open-cluster-nodes'
                      onClick={() =>
                        router.push(
                          buildClusterDetailHref(alert.cluster_id, 'nodes'),
                        )
                      }
                    >
                      <ArrowUpRight className='size-3.5' aria-hidden />
                      {tObs('clusterNodes')}
                    </Button>
                  </>
                ) : null}
                {alert.source_ref?.hostname ? (
                  <Button
                    type='button'
                    variant='secondary'
                    size='sm'
                    data-testid='alert-open-host-dashboard'
                    onClick={() =>
                      router.push(
                        buildHostDashboardHref({
                          host: alert.source_ref?.hostname,
                          clusterId: alert.cluster_id,
                          ...buildAlertTimeWindow(
                            alert.firing_at || alert.created_at,
                          ),
                        }),
                      )
                    }
                  >
                    <ArrowUpRight className='size-3.5' aria-hidden />
                    {tObs('hostDashboard')}
                  </Button>
                ) : null}
                {alert.source_ref?.link ? (
                  <Button
                    type='button'
                    variant='secondary'
                    size='sm'
                    data-testid='alert-open-job'
                    onClick={() =>
                      router.push(alert.source_ref?.link || '/workbench')
                    }
                  >
                    <ExternalLink className='size-3.5' aria-hidden />
                    {alert.source_ref.job_id
                      ? tAlert('openJob')
                      : tAlert('openTask')}
                  </Button>
                ) : null}
              </div>
            ) : null}
          </div>
        </div>

        {alert.silenced_until || alert.acknowledged_at || alert.latest_note ? (
          <div className={layout.sectionStack} style={{gap: 8}}>
            <span className={layout.sectionTitle}>
              {tMc('alerts.handlingNotes')}
            </span>
            <div className={styles.groupInner}>
              {alert.silenced_until ? (
                <div className={styles.kvRow}>
                  <span className={styles.kvKey}>
                    {tMc('alerts.silencedUntilLabel')}
                  </span>
                  <span className={cn(styles.kvVal, styles.mono)}>
                    {ago(alert.silenced_until)}
                  </span>
                </div>
              ) : null}
              {alert.acknowledged_at ? (
                <div className={styles.kvRow}>
                  <span className={styles.kvKey}>
                    {tMc('alerts.acknowledgedTimeLabel')}
                  </span>
                  <span className={cn(styles.kvVal, styles.mono)}>
                    {ago(alert.acknowledged_at)}
                    {alert.acknowledged_by ? ` · ${alert.acknowledged_by}` : ''}
                  </span>
                </div>
              ) : null}
              {alert.latest_note ? (
                <div
                  className={styles.kvRow}
                  style={{alignItems: 'flex-start'}}
                >
                  <span className={styles.kvKey}>
                    {tMc('alerts.latestNoteLabel')}
                  </span>
                  <span className={cn(styles.kvVal, 'whitespace-normal')}>
                    {alert.latest_note}
                  </span>
                </div>
              ) : null}
            </div>
          </div>
        ) : null}

        <div>
          <Button
            type='button'
            size='sm'
            variant='secondary'
            onClick={() => onNavigateDiagnostics(alert)}
          >
            <Activity className='size-3.5' aria-hidden />
            {tMc('alerts.navigateToDiagnostics')}
            <ExternalLink className='size-3.5' aria-hidden />
          </Button>
        </div>

        <div className={layout.sectionStack} style={{gap: 8}}>
          <span className={layout.sectionTitle}>{t('timeline')}</span>
          <Timeline
            events={timelineEvents}
            now={Date.now()}
            label={t('timeline')}
            timeZone={resolveDisplayTimezone()}
            locale={locale}
            headingLevel={4}
          />
        </div>

        <div className={layout.sectionStack} style={{gap: 8}}>
          <span className={layout.sectionTitle}>{t('deliveries')}</span>
          {deliveries.length === 0 ? (
            <p className={styles.hintBox}>{t('deliveriesEmpty')}</p>
          ) : (
            <ul className={styles.lineList}>
              {deliveries.map((d) => (
                <li key={d.id} className={styles.lineItem}>
                  <span
                    className={cn(styles.truncate, styles.mono, layout.xsText)}
                  >
                    {d.channel_name ?? d.channel_id}
                  </span>
                  <span className='flex shrink-0 items-center gap-2'>
                    <DeliveryChip
                      status={d.status}
                      label={t(`delivery.${d.status}`)}
                    />
                    <span className={cn(layout.sub, styles.num, styles.nowrap)}>
                      {ago(d.sent_at || d.created_at)}
                    </span>
                  </span>
                </li>
              ))}
            </ul>
          )}
        </div>

        <SaveMemoryDialog
          open={memoryDialogOpen}
          onOpenChange={setMemoryDialogOpen}
          initialData={{
            id: primaryMemory?.id,
            target_type: 'alert',
            fingerprint: alert.rule_key || alert.alert_name,
            title:
              primaryMemory?.title ||
              `${alertDisplayName || alert.rule_key} ${tsT('defaultTitleSuffix')}`,
            error_summary: alert.summary || alert.description,
            root_cause: primaryMemory?.root_cause,
            solution: primaryMemory?.solution || '',
            preventive_tips: primaryMemory?.preventive_tips,
            tags:
              primaryMemory?.tags ||
              ['alert', alert.source_type || 'metric'].filter(Boolean),
            cluster_id: alert.cluster_id,
            cluster_name: alert.cluster_name,
            author: primaryMemory?.author,
          }}
          onSaved={onMemorySaved}
        />
      </div>

      {rowStatus === 'firing' ? (
        <div className={layout.detailFoot}>
          <Button type='button' size='sm' onClick={onAck}>
            <CheckCheck className='size-3.5' aria-hidden />
            {t('actionAck')}
          </Button>
          <Button
            type='button'
            size='sm'
            variant='secondary'
            onClick={onSilence}
          >
            <BellOff className='size-3.5' aria-hidden />
            {t('actionSilence')}
          </Button>
        </div>
      ) : null}
    </div>
  );
}

const PAYLOAD_HIDDEN_KEYS = new Set([
  'evaluation_mode',
  'reasons',
  'host_name',
  'grace_seconds',
]);
const PAYLOAD_FIELD_ORDER = [
  'reason',
  'node_status',
  'is_online',
  'process_pid',
  'host_ip',
  'nodes',
  'unhealthy_nodes',
  'deployed_masters',
  'healthy_masters',
  'deployed_workers',
  'healthy_workers',
  'threshold',
  'observed_since',
  'recovered_at',
  'firing_event_id',
  'offline_event_id',
];
const PAYLOAD_TIME_KEYS = new Set(['observed_since', 'recovered_at']);

export function AlertPayload({text, textClass, clusterId}: {text: string; textClass: string; clusterId?: number | null}) {
  const router = useRouter();
  const tMc = useTranslations('monitoringCenter');
  const tCluster = useTranslations('cluster');
  const tCommon = useTranslations('common');
  const parsed = useMemo(() => {
    try {
      const value: unknown = JSON.parse(text.trim());
      if (!value || typeof value !== 'object' || Array.isArray(value)) {
        return null;
      }
      const entries = Object.entries(value as Record<string, unknown>);
      if (
        entries.length === 0 ||
        !entries.every(([, v]) =>
          ['string', 'number', 'boolean'].includes(typeof v),
        )
      ) {
        return null;
      }
      return {
        pretty: JSON.stringify(value, null, 2),
        entries: entries.map(([key, v]) => ({key, raw: String(v)})),
      };
    } catch {
      return null;
    }
  }, [text]);

  const facts = useMemo(() => {
    if (!parsed) {
      return [];
    }
    const orderOf = (key: string) => {
      const index = PAYLOAD_FIELD_ORDER.indexOf(key);
      return index === -1 ? PAYLOAD_FIELD_ORDER.length : index;
    };
    return [...parsed.entries]
      .filter(({key}) => !PAYLOAD_HIDDEN_KEYS.has(key))
      .sort((a, b) => orderOf(a.key) - orderOf(b.key))
      .map(({key, raw}) => {
        const label = tMc.has(`alerts.payloadFields.${key}`)
          ? tMc(`alerts.payloadFields.${key}`)
          : key;
        let value = raw;
        if (key === 'reason') {
          value = raw
            .split(',')
            .map((code) => code.trim())
            .filter(Boolean)
            .map((code) =>
              tMc.has(`alerts.payloadReasons.${code}`)
                ? tMc(`alerts.payloadReasons.${code}`)
                : code,
            )
            .join('、');
        } else if (key === 'node_status') {
          value = tCluster.has(`nodeStatuses.${raw}`)
            ? tCluster(`nodeStatuses.${raw}`)
            : raw;
        } else if (key === 'is_online') {
          value =
            raw === 'true'
              ? tMc('alerts.payloadOnline')
              : raw === 'false'
                ? tMc('alerts.payloadOffline')
                : raw;
        } else if (PAYLOAD_TIME_KEYS.has(key)) {
          const at = new Date(raw);
          value = Number.isNaN(at.getTime()) ? raw : formatDateTimeMinuteTz(at);
        }
        return {key, label, value};
      });
  }, [parsed, tCluster, tMc]);

  if (!parsed) {
    const trimmed = text.trim();
    return /"[^"]*"\s*:/.test(trimmed) ? (
      <pre className={styles.codeBlock}>{trimmed}</pre>
    ) : (
      <p className={textClass}>{text}</p>
    );
  }

  const fields = Object.fromEntries(
    parsed.entries.map(({key, raw}) => [key, raw]),
  );
  const reasons = (fields.reasons || fields.reason || '')
    .split(',')
    .map((code) => code.trim());
  const stopped = reasons.some(
    (code) => code === 'process_missing' || code === 'process_stopped',
  );
  const diagnostic = !stopped && reasons.find(
    (code) => code === 'engine_not_ready' || code === 'metrics_endpoint_down',
  );
  return (
    <div className={styles.payload}>
      <div className={styles.groupInner}>
        {facts.map(({key, label, value}) => (
          <div key={key} className={styles.kvRow}>
            <span className={styles.kvKey}>{label}</span>
            <span className={cn(styles.kvVal, styles.mono)}>{value}</span>
          </div>
        ))}
      </div>
      {diagnostic && (
        <MetricGuidance
          reason={diagnostic}
          host={fields.pod_ip || fields.host_ip}
          nodeId={parsePositiveIntId(fields.node_id)}
          pod={fields.pod_name || fields.pod_ip}
          role={fields.role}
          port={Number(fields.metrics_port)}
          path={fields.metrics_path}
          onConfigs={clusterId
            ? (focus) => router.push(buildClusterDetailHref(clusterId, 'configs', focus))
            : undefined}
        />
      )}
      <details className={styles.rawPayload}>
        <summary className={styles.rawSummary}>
          <ChevronRight className={styles.rawChevron} aria-hidden />
          <span>{tMc('alerts.rawPayload')}</span>
          <span
            className={styles.rawCopy}
            onClick={(event) => event.preventDefault()}
          >
            <CopyButton
              value={parsed.pretty}
              iconOnly
              variant='plain'
              label={tCommon('copy')}
            />
          </span>
        </summary>
        <pre className={styles.codeBlock}>{parsed.pretty}</pre>
      </details>
    </div>
  );
}
