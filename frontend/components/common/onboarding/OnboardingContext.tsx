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
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from 'react';
import {usePathname} from 'next/navigation';
import {useAuth} from '@/hooks/use-auth';
import {isK8sInfra} from '@/lib/infra';
import services from '@/lib/services';
import {NodeStatus, type ClusterInfo} from '@/lib/services/cluster/types';
import {getSyncJobClusterId} from '@/components/common/sync/sync-studio-utils';
import {
  completedIdsFromResults,
  evaluateAllSteps,
  isHostAgentReady,
  isK8sOnboardingContext,
  isPathFullyComplete,
  resolveOnboardingTargetCluster,
  shouldBindOnboardingTargetCluster,
  shouldEvaluateOnboardingProgress,
  stepsForPath,
  type ClusterRef,
  type JobSnapshot,
} from '@/lib/onboarding/completion';
import {
  classifyOnboardingFetchError,
  fetchAllPages,
} from '@/lib/onboarding/fetch-all';
import {ONBOARDING_RESOURCES_CHANGED_EVENT} from '@/lib/onboarding/events';
import {
  loadOnboardingState,
  saveOnboardingState,
} from '@/lib/onboarding/storage';
import {
  DEFAULT_ONBOARDING_STATE,
  type OnboardingDisplayMode,
  type OnboardingPath,
  type OnboardingPersistedState,
  type StepCheckResult,
} from '@/lib/onboarding/types';

const POLL_MS = 5000;

function extractClusterK8sHostId(cluster: ClusterInfo): number | null {
  if (typeof cluster.k8s_host_id === 'number' && cluster.k8s_host_id > 0) {
    return cluster.k8s_host_id;
  }
  const k8sCfg = cluster.config?.kubernetes as {host_id?: unknown} | undefined;
  const raw = Number(k8sCfg?.host_id);
  return Number.isFinite(raw) && raw > 0 ? raw : null;
}

type OnboardingContextValue = {
  ready: boolean;
  state: OnboardingPersistedState;
  stepResults: StepCheckResult[];
  completedIds: string[];
  checking: boolean;
  lastError: string | null;
  selectPath: (path: OnboardingPath) => void;
  setDisplayMode: (mode: OnboardingDisplayMode) => void;
  resumeGuide: () => void;
  bindTargetCluster: (clusterId: number) => void;
  clearTargetCluster: () => void;
  refresh: () => Promise<void>;
};

const OnboardingContext = createContext<OnboardingContextValue | null>(null);

export function OnboardingProvider({children}: {children: ReactNode}) {
  const {user, isAuthenticated, isLoading} = useAuth();
  const userId = user?.id;
  const pathname = usePathname();
  const [state, setState] = useState<OnboardingPersistedState>({
    ...DEFAULT_ONBOARDING_STATE,
  });
  const [ready, setReady] = useState(false);
  const [stepResults, setStepResults] = useState<StepCheckResult[]>([]);
  const [checking, setChecking] = useState(false);
  const [lastError, setLastError] = useState<string | null>(null);
  const stateRef = useRef(state);
  stateRef.current = state;
  const refreshGenRef = useRef(0);
  const refreshInFlightRef = useRef<Promise<void> | null>(null);

  useEffect(() => {
    if (isLoading) {
      return;
    }
    if (!isAuthenticated || !userId) {
      setState({...DEFAULT_ONBOARDING_STATE});
      setReady(false);
      return;
    }
    setState(loadOnboardingState(userId));
    setReady(true);
  }, [isAuthenticated, isLoading, userId]);

  const persist = useCallback(
    (next: OnboardingPersistedState) => {
      const cleaned: OnboardingPersistedState = {
        version: 2,
        path: next.path,
        displayMode: next.displayMode,
        targetClusterId: next.targetClusterId,
        finished: next.finished,
        completedStepIds: next.completedStepIds.filter((id) => id !== 'proxy'),
      };
      setState(cleaned);
      stateRef.current = cleaned;
      if (userId) {
        saveOnboardingState(userId, cleaned);
      }
    },
    [userId],
  );

  const patch = useCallback(
    (partial: Partial<OnboardingPersistedState>) => {
      const current = stateRef.current;
      persist({...current, ...partial, version: 2});
    },
    [persist],
  );

  const bindTargetCluster = useCallback(
    (clusterId: number) => {
      if (
        !shouldBindOnboardingTargetCluster(
          stateRef.current.targetClusterId,
          clusterId,
        )
      ) {
        return;
      }
      patch({targetClusterId: clusterId});
    },
    [patch],
  );

  const refresh = useCallback(() => {
    if (refreshInFlightRef.current) {
      return refreshInFlightRef.current;
    }
    const promise = (async () => {
    const current = stateRef.current;
    if (!ready || !shouldEvaluateOnboardingProgress(current)) {
      setStepResults([]);
      return;
    }
    const gen = ++refreshGenRef.current;
    setChecking(true);
    setLastError(null);
    try {
      let hostsFetchFailed = false;
      let clusterStatusFailed = false;
      let packagesFetchFailed = false;
      let pluginsFetchFailed = false;

      const [packagesResult, localPluginsResult, hostsResult, clustersResult] =
        await Promise.all([
          services.installer
            .listPackages()
            .then((data) => ({ok: true as const, data}))
            .catch((error: unknown) => ({
              ok: false as const,
              error: classifyOnboardingFetchError(
                error,
                'packages_fetch_failed',
              ),
            })),
          services.plugin
            .listLocalPlugins()
            .then((data) => ({ok: true as const, data}))
            .catch((error: unknown) => ({
              ok: false as const,
              error: classifyOnboardingFetchError(
                error,
                'plugins_fetch_failed',
              ),
              data: [] as Awaited<
                ReturnType<typeof services.plugin.listLocalPlugins>
              >,
            })),
          fetchAllPages((page) =>
            services.host
              .getHosts({current: page.current, size: page.size})
              .then((data) => ({
                total: data.total ?? 0,
                items: data.hosts || [],
              })),
          )
            .then((items) => ({ok: true as const, items}))
            .catch((error: unknown) => ({
              ok: false as const,
              error: classifyOnboardingFetchError(error, 'hosts_fetch_failed'),
              items: [] as Awaited<
                ReturnType<typeof services.host.getHosts>
              >['hosts'],
            })),
          fetchAllPages((page) =>
            services.cluster
              .getClusters({current: page.current, size: page.size})
              .then((data) => ({
                total: data.total ?? 0,
                items: data.clusters || [],
              })),
          )
            .then((items) => ({ok: true as const, items}))
            .catch((error: unknown) => ({
              ok: false as const,
              error: classifyOnboardingFetchError(
                error,
                'clusters_fetch_failed',
              ),
              items: [] as ClusterInfo[],
            })),
        ]);

      if (gen !== refreshGenRef.current) {
        return;
      }

      const packages = packagesResult.ok
        ? packagesResult.data
        : {local_packages: []};
      const localPlugins = localPluginsResult.ok ? localPluginsResult.data : [];
      const hosts = (hostsResult.ok ? hostsResult.items : []).map((h) => ({
        id: h.id,
        name: h.name,
        hostType: h.host_type,
        isOnline: !!h.is_online,
        agentReady: isHostAgentReady(h),
      }));
      const clusters: ClusterRef[] = (
        clustersResult.ok ? clustersResult.items : []
      ).map((c) => ({
        id: c.id,
        name: c.name,
        infraType: c.infra_type ?? null,
        k8sHostId: extractClusterK8sHostId(c),
      }));

      const resolved = resolveOnboardingTargetCluster(current, clusters);
      const resolvedCluster =
        resolved.clusterId != null
          ? (clusters.find((c) => c.id === resolved.clusterId) ?? null)
          : null;
      const k8sMode = isK8sOnboardingContext({
        hosts,
        clusters,
        resolvedTargetClusterId: resolved.clusterId,
      });

      if (!packagesResult.ok) {
        packagesFetchFailed = true;
        if (!k8sMode) {
          setLastError(packagesResult.error);
        }
      }
      if (!localPluginsResult.ok) {
        pluginsFetchFailed = true;
        if (!k8sMode) {
          setLastError(localPluginsResult.error);
        }
      }
      if (!hostsResult.ok) {
        hostsFetchFailed = true;
        setLastError(hostsResult.error);
      }
      if (!clustersResult.ok) {
        setLastError(clustersResult.error);
      }

      if (resolved.clearStaleBinding && current.targetClusterId != null) {
        patch({
          targetClusterId:
            resolved.clusterId != null && clusters.length === 1
              ? resolved.clusterId
              : null,
        });
      }

      let targetNodes: {
        hostId: number;
        hostName: string;
        isOnline: boolean;
        processRunning: boolean;
      }[] = [];
      let clusterHealthyEnough = false;
      let jobs: JobSnapshot[] = [];

      if (resolved.clusterId != null) {
        const [statusResult, jobListResult] = await Promise.all([
          services.cluster
            .getClusterStatus(resolved.clusterId)
            .then((status) => ({ok: true as const, status}))
            .catch((error: unknown) => ({
              ok: false as const,
              error: classifyOnboardingFetchError(
                error,
                'cluster_status_failed',
              ),
            })),
          services.sync
            .listJobs({current: 1, size: 50})
            .then((jobList) => ({ok: true as const, jobList}))
            .catch(() => ({ok: false as const})),
        ]);
        if (gen !== refreshGenRef.current) {
          return;
        }
        if (statusResult.ok) {
          const status = statusResult.status;
          targetNodes = (status.nodes || []).map((n) => ({
            hostId: n.host_id,
            hostName: n.host_name,
            isOnline: !!n.is_online,
            processRunning: n.status === NodeStatus.RUNNING,
          }));
          const healthy = String(status.health_status) === 'healthy';
          const allRunning =
            targetNodes.length > 0 &&
            targetNodes.every((n) => n.processRunning && n.isOnline);
          clusterHealthyEnough = isK8sInfra(resolvedCluster?.infraType)
            ? healthy
            : healthy || allRunning;
        } else {
          clusterStatusFailed = true;
          targetNodes = [];
          clusterHealthyEnough = false;
          setLastError(statusResult.error);
        }
        if (jobListResult.ok) {
          jobs = (jobListResult.jobList.items || []).map((job) => ({
            id: job.id,
            clusterId: getSyncJobClusterId(job),
            status: String(job.status || ''),
          }));
        } else {
          jobs = [];
        }
      }

      if (gen !== refreshGenRef.current) {
        return;
      }

      const localPackages = (packages.local_packages || []).map((p) => ({
        version: p.version,
        isLocal: !!p.is_local,
      }));

      const latest = stateRef.current;
      const path = latest.path || current.path;
      if (!path) {
        setStepResults([]);
        return;
      }
      const results = evaluateAllSteps({
        path,
        state: latest,
        localPackages,
        localPlugins: (localPlugins || []).map((p) => ({
          name: p.name,
          version: p.version,
          selectedProfileKeys: p.selected_profile_keys,
        })),
        hosts,
        clusters,
        targetNodes,
        resolvedTargetClusterId: resolved.clusterId,
        targetAmbiguous: resolved.ambiguous,
        clusterHealthyEnough,
        jobs,
        hostsFetchFailed,
        clusterStatusFailed,
        packagesFetchFailed,
        pluginsFetchFailed,
      });

      setStepResults(results);
      const completed = completedIdsFromResults(results);

      if (isPathFullyComplete(results) && !latest.finished) {
        persist({
          ...latest,
          finished: true,
          displayMode: 'hidden',
          completedStepIds: completed,
          targetClusterId:
            latest.targetClusterId ?? resolved.clusterId ?? null,
        });
      } else if (
        !latest.finished &&
        latest.completedStepIds.join('|') !== completed.join('|')
      ) {
        persist({
          ...latest,
          completedStepIds: completed,
        });
      }
    } catch (error) {
      if (gen === refreshGenRef.current) {
        setLastError(classifyOnboardingFetchError(error, 'generic'));
      }
    } finally {
      if (gen === refreshGenRef.current) {
        setChecking(false);
      }
    }
    })().finally(() => {
      if (refreshInFlightRef.current === promise) {
        refreshInFlightRef.current = null;
      }
    });
    refreshInFlightRef.current = promise;
    return promise;
  }, [persist, patch, ready]);

  useEffect(() => {
    if (
      !ready ||
      !shouldEvaluateOnboardingProgress({
        path: state.path,
        finished: state.finished,
      })
    ) {
      return;
    }
    void refresh();
    const timer = window.setInterval(() => {
      if (document.visibilityState === 'visible') {
        void refresh();
      }
    }, POLL_MS);
    const onVisible = () => {
      if (document.visibilityState === 'visible') {
        void refresh();
      }
    };
    const onFocus = () => {
      void refresh();
    };
    const onResourcesChanged = () => {
      void refresh();
    };
    document.addEventListener('visibilitychange', onVisible);
    window.addEventListener('focus', onFocus);
    window.addEventListener(
      ONBOARDING_RESOURCES_CHANGED_EVENT,
      onResourcesChanged,
    );
    return () => {
      window.clearInterval(timer);
      document.removeEventListener('visibilitychange', onVisible);
      window.removeEventListener('focus', onFocus);
      window.removeEventListener(
        ONBOARDING_RESOURCES_CHANGED_EVENT,
        onResourcesChanged,
      );
    };
  }, [ready, state.path, state.finished, state.targetClusterId, pathname, refresh]);

  const value = useMemo<OnboardingContextValue>(
    () => ({
      ready,
      state,
      stepResults,
      completedIds: completedIdsFromResults(stepResults),
      checking,
      lastError,
      selectPath: (path) =>
        patch({
          path,
          displayMode: 'expanded',
          finished: false,
          completedStepIds: [],
          targetClusterId: null,
        }),
      setDisplayMode: (mode) => {
        patch({displayMode: mode});
      },
      resumeGuide: () => {
        patch({displayMode: 'expanded'});
      },
      bindTargetCluster,
      clearTargetCluster: () => patch({targetClusterId: null}),
      refresh,
    }),
    [
      ready,
      state,
      stepResults,
      checking,
      lastError,
      patch,
      bindTargetCluster,
      refresh,
    ],
  );

  return (
    <OnboardingContext.Provider value={value}>
      {children}
    </OnboardingContext.Provider>
  );
}

export function useOnboarding(): OnboardingContextValue {
  const ctx = useContext(OnboardingContext);
  if (!ctx) {
    throw new Error('useOnboarding must be used within OnboardingProvider');
  }
  return ctx;
}

export function useOnboardingOptional(): OnboardingContextValue | null {
  return useContext(OnboardingContext);
}

export function useOnboardingStepOrder(path: OnboardingPath | null) {
  return useMemo(() => (path ? stepsForPath(path) : []), [path]);
}
