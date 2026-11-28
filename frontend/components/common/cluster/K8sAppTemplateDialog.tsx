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

import {useCallback, useEffect, useMemo, useRef, useState} from 'react';
import {useTranslations} from 'next-intl';
import {
  AlertTriangle,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  ExternalLink,
  HelpCircle,
  ShieldCheck,
  XCircle,
} from 'lucide-react';
import {Alert} from '@/components/arc/alert/alert';
import {Button} from '@/components/arc/button/button';
import {CopyButton} from '@/components/arc/copy-button/copy-button';
import {Drawer, DrawerContent} from '@/components/arc/drawer/drawer';
import {Input} from '@/components/arc/input/input';
import {Select} from '@/components/arc/select/select';
import {Tooltip} from '@/components/arc/tooltip/tooltip';
import {DisabledReasonTooltip} from '@/components/common/DisabledReasonTooltip';
import {DirtyCloseDialog, NeutralChip} from '@/components/common/layout';
import {K8sImagePicker} from '@/components/common/k8s/K8sImagePicker';
import {
  K8sImagePullSecretField,
  type K8sImagePullStrategy,
} from '@/components/common/k8s/K8sImagePullSecretField';
import {
  deriveLinkedProxyNodePort,
  K8sJavaProxySection,
  PROXY_HEAP_CHOICES,
} from '@/components/common/k8s/K8sJavaProxySection';
import {
  K8sMemoryMBField,
  K8sRoleMemoryFeedback,
} from '@/components/common/k8s/K8sMemorySizing';
import {Textarea} from '@/components/ui/textarea';
import {
  DEFAULT_SEATUNNEL_APP_SA,
  renderSeaTunnelAppRunnerK8sRbacYaml,
} from '@/lib/k8s-rbac-templates';
import {recommendClusterCode} from '@/lib/cluster-code';
import {resolveSeatunnelVersion} from '@/lib/seatunnel-version';
import services from '@/lib/services';
import type {
  ClusterInfo,
  K8sAppConfigSourceMode,
  K8sAppPrecheckResult,
  K8sAppTemplateRequest,
} from '@/lib/services/cluster/types';
import {HostType, type HostInfo} from '@/lib/services/host/types';
import {toast} from '@/lib/toast';
import {cn} from '@/lib/utils';

const APPLY_APP_RBAC_CMD = 'kubectl apply -f seatunnel-app-rbac.yaml';
const NONE_CONFIGMAP_VALUE = '__none__';

function parseProxyHeap(jvmOpts: unknown): string {
  const raw = String(jvmOpts || '');
  const match = raw.match(/-Xmx(\d+[mg])/i);
  if (match) {
    const normalized = match[1].toLowerCase();
    if (PROXY_HEAP_CHOICES.some((opt) => opt.value === normalized)) {
      return normalized;
    }
  }
  return '512m';
}

// 过滤 default 与 STX 控制面账号（stx-manager*），避免误将控制面高权账号赋给引擎 Pod。
// Filter out default and STX control-plane SAs so engine Pods never inherit manager privileges.
function isControlPlaneOrDefaultSA(name: string): boolean {
  const lower = name.trim().toLowerCase();
  return (
    lower === 'default' ||
    lower.startsWith('stx-') ||
    lower.startsWith('stx_') ||
    lower.includes('stx-manager')
  );
}

// 过滤系统证书与 STX 内部代理 jar ConfigMap，避免混入用户配置下拉。
// Filter out K8s system CA ConfigMaps and STX internal proxy jar ConfigMaps.
function isSystemConfigMap(name: string): boolean {
  const lower = name.trim().toLowerCase();
  return (
    lower === 'kube-root-ca.crt' ||
    lower.startsWith('stx-java-proxy-jar-') ||
    lower.startsWith('istio-ca-root-cert')
  );
}

export interface K8sAppTemplateDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  template?: ClusterInfo | null;
  onSuccess?: (cluster: ClusterInfo) => void;
}

function parseKeyValueLines(raw: string): Record<string, string> {
  const out: Record<string, string> = {};
  for (const line of raw.split(/\r?\n/)) {
    const trimmed = line.trim();
    if (!trimmed || trimmed.startsWith('#')) {
      continue;
    }
    const eq = trimmed.indexOf('=');
    if (eq <= 0) {
      continue;
    }
    const key = trimmed.slice(0, eq).trim();
    const val = trimmed.slice(eq + 1).trim();
    if (key) {
      out[key] = val;
    }
  }
  return out;
}

function formatKeyValueLines(map?: Record<string, string> | null): string {
  if (!map) {
    return '';
  }
  return Object.entries(map)
    .map(([k, v]) => `${k}=${v}`)
    .join('\n');
}

function readNum(v: unknown, fallback: number): number {
  const n = Number(v);
  return Number.isFinite(n) && n >= 0 ? n : fallback;
}

function HelpBadge({label, content}: {label: string; content: string}) {
  return (
    <Tooltip content={content}>
      <button
        type='button'
        aria-label={label}
        className='inline-flex size-4 items-center justify-center rounded-full text-muted-foreground transition-colors hover:text-foreground'
      >
        <HelpCircle className='size-3.5' aria-hidden />
      </button>
    </Tooltip>
  );
}

export function K8sAppTemplateDialog({
  open,
  onOpenChange,
  template,
  onSuccess,
}: K8sAppTemplateDialogProps) {
  const t = useTranslations();
  const isEdit = Boolean(template);

  const [step, setStep] = useState<1 | 2>(1);
  const [k8sHosts, setK8sHosts] = useState<HostInfo[]>([]);
  const [namespaces, setNamespaces] = useState<string[]>([]);
  const [serviceAccounts, setServiceAccounts] = useState<string[]>([]);
  const [configMaps, setConfigMaps] = useState<string[]>([]);

  const [name, setName] = useState('');
  const [clusterCode, setClusterCode] = useState('');
  const [codeTouched, setCodeTouched] = useState(false);
  const [description, setDescription] = useState('');
  const [hostId, setHostId] = useState<number>(0);
  const [namespace, setNamespace] = useState('seatunnel');
  const [image, setImage] = useState('');
  const [version, setVersion] = useState('');
  const [imagePullStrategy, setImagePullStrategy] =
    useState<K8sImagePullStrategy>('auto');
  const [imagePullSecret, setImagePullSecret] = useState('');
  const [recommendedVersion, setRecommendedVersion] = useState('');
  const [serviceAccount, setServiceAccount] = useState(DEFAULT_SEATUNNEL_APP_SA);

  const [masterCpu, setMasterCpu] = useState('1');
  const [masterMem, setMasterMem] = useState('2048');
  const [masterPort, setMasterPort] = useState('5801');
  const [masterHttpPort, setMasterHttpPort] = useState('8080');
  const [workerCount, setWorkerCount] = useState('1');
  const [workerCpu, setWorkerCpu] = useState('1');
  const [workerMem, setWorkerMem] = useState('2048');
  const [workerSlots, setWorkerSlots] = useState('2');

  const [existingConfigMode, setExistingConfigMode] =
    useState<K8sAppConfigSourceMode>('image_default');
  const [externalConfigMap, setExternalConfigMap] = useState('');
  const preservedCheckpointPvcRef = useRef('');

  const [showRbacYaml, setShowRbacYaml] = useState(false);
  const [showAdvanced, setShowAdvanced] = useState(false);
  const [nodeSelectorText, setNodeSelectorText] = useState('');
  const [envText, setEnvText] = useState('');
  const [activeDeadlineSec, setActiveDeadlineSec] = useState('0');
  const [retentionSec, setRetentionSec] = useState('3600');
  const [ephemeralRetentionHours, setEphemeralRetentionHours] = useState('24');
  const [javaProxyPort, setJavaProxyPort] = useState('18080');
  const [javaProxyHeap, setJavaProxyHeap] = useState('512m');
  const [javaProxyNodePort, setJavaProxyNodePort] = useState('');
  const [javaProxyExternalUrl, setJavaProxyExternalUrl] = useState('');

  const [precheckLoading, setPrecheckLoading] = useState(false);
  const [precheckResult, setPrecheckResult] =
    useState<K8sAppPrecheckResult | null>(null);
  const [precheckError, setPrecheckError] = useState<string | null>(null);
  const [submitError, setSubmitError] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);
  const [dirtyCloseOpen, setDirtyCloseOpen] = useState(false);
  const [saTouched, setSaTouched] = useState(false);

  const initialSnapshotRef = useRef<string>('');
  const imageAutoSeededRef = useRef(false);

  const selectedHost = useMemo(
    () => k8sHosts.find((h) => h.id === hostId) ?? null,
    [hostId, k8sHosts],
  );
  const effectiveAccessMode: 'in_cluster' | 'external' =
    selectedHost?.k8s_access_mode === 'external' ? 'external' : 'in_cluster';

  const currentSnapshot = useMemo(
    () =>
      JSON.stringify({
        name,
        clusterCode,
        description,
        namespace,
        image,
        version,
        imagePullStrategy,
        imagePullSecret,
        serviceAccount,
        masterCpu,
        masterMem,
        masterPort,
        masterHttpPort,
        workerCount,
        workerCpu,
        workerMem,
        workerSlots,
        externalConfigMap,
        nodeSelectorText,
        envText,
        activeDeadlineSec,
        retentionSec,
        ephemeralRetentionHours,
        javaProxyPort,
        javaProxyHeap,
        javaProxyNodePort,
        javaProxyExternalUrl,
      }),
    [
      activeDeadlineSec,
      clusterCode,
      description,
      envText,
      ephemeralRetentionHours,
      externalConfigMap,
      image,
      imagePullSecret,
      imagePullStrategy,
      javaProxyExternalUrl,
      javaProxyHeap,
      javaProxyNodePort,
      javaProxyPort,
      masterCpu,
      masterHttpPort,
      masterMem,
      masterPort,
      name,
      namespace,
      nodeSelectorText,
      retentionSec,
      serviceAccount,
      version,
      workerCount,
      workerCpu,
      workerMem,
      workerSlots,
    ],
  );

  useEffect(() => {
    if (!open) {
      return;
    }
    setStep(1);
    setPrecheckResult(null);
    setPrecheckError(null);
    setSubmitError(null);
    setShowRbacYaml(false);
    setShowAdvanced(false);
    setDirtyCloseOpen(false);
    setSaTouched(false);
    imageAutoSeededRef.current = false;

    if (template) {
      const cfg = (template.config || {}) as Record<string, unknown>;
      const appCfg = (cfg['kubernetes_application'] || {}) as Record<string, unknown>;
      const k8sCfg = (cfg['kubernetes'] || {}) as Record<string, unknown>;
      const cs = (appCfg['config_source'] || {}) as Record<string, unknown>;

      const initName = template.name || '';
      const initCode = template.cluster_code || '';
      const initDesc = template.description || '';
      const initNs = String(appCfg['namespace'] || template.k8s_namespace || 'seatunnel');
      const initImg = String(appCfg['image'] || k8sCfg['image'] || '');
      const initVer = template.version || '';
      const rawPullSecrets = Array.isArray(appCfg['image_pull_secrets'])
        ? (appCfg['image_pull_secrets'] as unknown[])
            .map((s) => String(s || '').trim())
            .filter(Boolean)
        : [];
      const initPullSecret = rawPullSecrets[0] || '';
      const rawPullStrategy = String(appCfg['image_pull_strategy'] || '').trim();
      const initPullStrategy: K8sImagePullStrategy =
        rawPullStrategy === 'cluster_global' || rawPullStrategy === 'manual'
          ? rawPullStrategy
          : initPullSecret
            ? 'manual'
            : 'auto';
      const initSA = String(appCfg['service_account'] || DEFAULT_SEATUNNEL_APP_SA);
      const initMasterCpu = String(readNum(appCfg['master_cpu_cores'], 1) || 1);
      const initMasterMem = String(readNum(appCfg['master_memory_mb'], 2048) || 2048);
      const initMasterPort = String(readNum(appCfg['master_port'], 5801) || 5801);
      const initMasterHttpPort = String(readNum(appCfg['master_http_port'], 8080));
      const initWorkerCount = String(readNum(appCfg['worker_count'], 1) || 1);
      const initWorkerCpu = String(readNum(appCfg['worker_cpu_cores'], 1) || 1);
      const initWorkerMem = String(readNum(appCfg['worker_memory_mb'], 2048) || 2048);
      const initWorkerSlots = String(readNum(appCfg['worker_slots'], 2) || 2);
      preservedCheckpointPvcRef.current = String(appCfg['checkpoint_pvc'] || '');
      const rawMode = String(cs['mode'] || 'image_default') as K8sAppConfigSourceMode;
      const initMode: K8sAppConfigSourceMode =
        rawMode === 'external_ref' || rawMode === 'stx_managed'
          ? rawMode
          : 'image_default';
      const initExtCm =
        initMode === 'external_ref' ? String(cs['configmap_name'] || '') : '';
      const initNodeSel = formatKeyValueLines(
        (appCfg['master_node_selector'] ||
          appCfg['worker_node_selector'] ||
          appCfg['node_selector']) as Record<string, string> | undefined,
      );
      const envList = Array.isArray(appCfg['env'])
        ? (appCfg['env'] as Array<{name?: string; value?: string}>)
        : [];
      const initEnv = envList
        .filter((item) => item?.name && item.value !== undefined)
        .map((item) => `${item.name}=${item.value ?? ''}`)
        .join('\n');
      const initDeadline = String(readNum(appCfg['active_deadline_seconds'], 0));
      const initRetention = String(readNum(appCfg['retention_seconds'], 3600));
      const initEphHours = String(readNum(appCfg['ephemeral_retention_hours'], 24));
      const jpCfg = (appCfg['java_proxy'] || k8sCfg['java_proxy'] || {}) as Record<
        string,
        unknown
      >;
      const initProxyPort = String(readNum(jpCfg['port'], 18080) || 18080);
      const initProxyHeap = parseProxyHeap(jpCfg['jvm_opts']);
      const rawNodePort = readNum(jpCfg['node_port'], 0);
      const initProxyNodePort = rawNodePort > 0 ? String(rawNodePort) : '';
      const initProxyExtUrl = String(jpCfg['external_url'] || '');

      setName(initName);
      setClusterCode(initCode);
      setCodeTouched(true);
      setDescription(initDesc);
      setHostId(template.k8s_host_id || 0);
      setNamespace(initNs);
      setImage(initImg);
      setVersion(initVer);
      setImagePullStrategy(initPullStrategy);
      setImagePullSecret(initPullSecret);
      setServiceAccount(initSA);
      setMasterCpu(initMasterCpu);
      setMasterMem(initMasterMem);
      setMasterPort(initMasterPort);
      setMasterHttpPort(initMasterHttpPort);
      setWorkerCount(initWorkerCount);
      setWorkerCpu(initWorkerCpu);
      setWorkerMem(initWorkerMem);
      setWorkerSlots(initWorkerSlots);
      setExistingConfigMode(initMode);
      setExternalConfigMap(initExtCm);
      setNodeSelectorText(initNodeSel);
      setEnvText(initEnv);
      setActiveDeadlineSec(initDeadline);
      setRetentionSec(initRetention);
      setEphemeralRetentionHours(initEphHours);
      setJavaProxyPort(initProxyPort);
      setJavaProxyHeap(initProxyHeap);
      setJavaProxyNodePort(initProxyNodePort);
      setJavaProxyExternalUrl(initProxyExtUrl);

      initialSnapshotRef.current = JSON.stringify({
        name: initName,
        clusterCode: initCode,
        description: initDesc,
        namespace: initNs,
        image: initImg,
        version: initVer,
        imagePullStrategy: initPullStrategy,
        imagePullSecret: initPullSecret,
        serviceAccount: initSA,
        masterCpu: initMasterCpu,
        masterMem: initMasterMem,
        masterPort: initMasterPort,
        masterHttpPort: initMasterHttpPort,
        workerCount: initWorkerCount,
        workerCpu: initWorkerCpu,
        workerMem: initWorkerMem,
        workerSlots: initWorkerSlots,
        externalConfigMap: initExtCm,
        nodeSelectorText: initNodeSel,
        envText: initEnv,
        activeDeadlineSec: initDeadline,
        retentionSec: initRetention,
        ephemeralRetentionHours: initEphHours,
        javaProxyPort: initProxyPort,
        javaProxyHeap: initProxyHeap,
        javaProxyNodePort: initProxyNodePort,
        javaProxyExternalUrl: initProxyExtUrl,
      });
      return;
    }

    preservedCheckpointPvcRef.current = '';
    setName('');
    setClusterCode('');
    setCodeTouched(false);
    setDescription('');
    setNamespace('seatunnel');
    setImage('');
    setVersion('');
    setImagePullStrategy('auto');
    setImagePullSecret('');
    setServiceAccount(DEFAULT_SEATUNNEL_APP_SA);
    setMasterCpu('1');
    setMasterMem('2048');
    setMasterPort('5801');
    setMasterHttpPort('8080');
    setWorkerCount('1');
    setWorkerCpu('1');
    setWorkerMem('2048');
    setWorkerSlots('2');
    setExistingConfigMode('image_default');
    setExternalConfigMap('');
    setNodeSelectorText('');
    setEnvText('');
    setActiveDeadlineSec('0');
    setRetentionSec('3600');
    setEphemeralRetentionHours('24');
    setJavaProxyPort('18080');
    setJavaProxyHeap('512m');
    setJavaProxyNodePort('');
    setJavaProxyExternalUrl('');

    initialSnapshotRef.current = JSON.stringify({
      name: '',
      clusterCode: '',
      description: '',
      namespace: 'seatunnel',
      image: '',
      version: '',
      imagePullStrategy: 'auto',
      imagePullSecret: '',
      serviceAccount: DEFAULT_SEATUNNEL_APP_SA,
      masterCpu: '1',
      masterMem: '2048',
      masterPort: '5801',
      masterHttpPort: '8080',
      workerCount: '1',
      workerCpu: '1',
      workerMem: '2048',
      workerSlots: '2',
      externalConfigMap: '',
      nodeSelectorText: '',
      envText: '',
      activeDeadlineSec: '0',
      retentionSec: '3600',
      ephemeralRetentionHours: '24',
      javaProxyPort: '18080',
      javaProxyHeap: '512m',
      javaProxyNodePort: '',
      javaProxyExternalUrl: '',
    });
  }, [open, template]);

  const isDirty =
    open &&
    initialSnapshotRef.current !== '' &&
    currentSnapshot !== initialSnapshotRef.current;

  const requestClose = useCallback(() => {
    if (submitting) {
      return;
    }
    if (isDirty) {
      setDirtyCloseOpen(true);
      return;
    }
    onOpenChange(false);
  }, [isDirty, onOpenChange, submitting]);

  useEffect(() => {
    if (!open) {
      return;
    }
    let cancelled = false;
    void services.host.getHostsSafe({current: 1, size: 100}).then((res) => {
      if (cancelled || !res.success || !res.data) {
        return;
      }
      const list = (res.data.hosts || []).filter(
        (h) => h.host_type === HostType.KUBERNETES,
      );
      setK8sHosts(list);
      if (!template && list.length > 0) {
        setHostId((prev) => (prev > 0 ? prev : list[0].id));
        if (list[0].k8s_namespace) {
          setNamespace((prev) => prev || list[0].k8s_namespace || 'seatunnel');
        }
      }
    });
    if (!template && services.installer?.listPackages) {
      void services.installer
        .listPackages()
        .then((versions) => {
          if (cancelled) {
            return;
          }
          const resolved = resolveSeatunnelVersion(versions);
          if (resolved) {
            setRecommendedVersion(resolved);
          }
        })
        .catch(() => {});
    }
    return () => {
      cancelled = true;
    };
  }, [open, template]);

  const k8sHostsRef = useRef<HostInfo[]>([]);
  useEffect(() => {
    k8sHostsRef.current = k8sHosts;
  }, [k8sHosts]);

  useEffect(() => {
    if (!open || !hostId) {
      setNamespaces([]);
      return;
    }
    let cancelled = false;
    void services.host
      .listK8sNamespaces(hostId)
      .then((list) => {
        if (cancelled) {
          return;
        }
        setNamespaces(list);
        if (!template && list.length > 0) {
          const host = k8sHostsRef.current.find((h) => h.id === hostId);
          const preferred =
            host?.k8s_namespace && list.includes(host.k8s_namespace)
              ? host.k8s_namespace
              : list[0];
          setNamespace((prev) => (prev && list.includes(prev) ? prev : preferred));
        }
      })
      .catch(() => {
        if (!cancelled) {
          setNamespaces([]);
        }
      });
    return () => {
      cancelled = true;
    };
  }, [open, hostId, template]);

  useEffect(() => {
    if (!open || !hostId || !namespace.trim()) {
      setServiceAccounts([]);
      setConfigMaps([]);
      return;
    }
    let cancelled = false;
    const ns = namespace.trim();
    const delay = namespaces.includes(ns) ? 0 : 250;
    const timer = window.setTimeout(() => {
      void Promise.all([
        services.host
          .listK8sNamespaceObjects(hostId, ns, 'serviceaccounts')
          .catch(() => []),
        services.host
          .listK8sNamespaceObjects(hostId, ns, 'configmaps')
          .catch(() => []),
      ]).then(([sas, cms]) => {
        if (cancelled) {
          return;
        }
        setServiceAccounts(sas);
        setConfigMaps(cms);
      });
    }, delay);
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [open, hostId, namespace, namespaces]);

  const suggestedAppSAs = useMemo(
    () => serviceAccounts.filter((sa) => !isControlPlaneOrDefaultSA(sa)),
    [serviceAccounts],
  );
  const userConfigMaps = useMemo(
    () => configMaps.filter((cm) => !isSystemConfigMap(cm)),
    [configMaps],
  );

  const appRbacYaml = useMemo(
    () =>
      renderSeaTunnelAppRunnerK8sRbacYaml(
        namespace || 'seatunnel',
        serviceAccount || DEFAULT_SEATUNNEL_APP_SA,
      ),
    [namespace, serviceAccount],
  );

  const missingFields = useMemo(() => {
    const missing: string[] = [];
    if (!name.trim()) {
      missing.push(t('cluster.k8s.appTemplateName'));
    }
    if (!hostId) {
      missing.push(t('cluster.k8s.targetHost'));
    }
    if (!namespace.trim()) {
      missing.push(t('cluster.k8s.namespace'));
    }
    if (!image.trim()) {
      missing.push(t('cluster.k8s.image'));
    }
    if (imagePullStrategy === 'manual' && !imagePullSecret.trim()) {
      missing.push(t('cluster.k8s.imagePullSecrets'));
    }
    if (!serviceAccount.trim()) {
      missing.push(t('cluster.k8s.appServiceAccountLabel'));
    }
    return missing;
  }, [hostId, image, imagePullSecret, imagePullStrategy, name, namespace, serviceAccount, t]);

  const canAdvanceStep1 = missingFields.length === 0;
  const submitDisabledReason = canAdvanceStep1
    ? undefined
    : t('cluster.k8s.appSubmitDisabledReason', {
        fields: missingFields.join('、'),
      });

  const handleRunPrecheck = useCallback(async () => {
    setSaTouched(true);
    setPrecheckError(null);
    if (!hostId || !serviceAccount.trim()) {
      return;
    }
    setPrecheckLoading(true);
    try {
      const extCm = externalConfigMap.trim();
      const res = await services.cluster.k8sApplicationPrecheck({
        host_id: hostId,
        name: name.trim() || undefined,
        namespace: namespace.trim() || 'default',
        image: image.trim() || undefined,
        image_pull_strategy: imagePullStrategy,
        image_pull_secrets:
          imagePullStrategy !== 'cluster_global' && imagePullSecret.trim()
            ? [imagePullSecret.trim()]
            : undefined,
        service_account: serviceAccount.trim(),
        config_source: extCm
          ? {mode: 'external_ref', configmap_name: extCm}
          : undefined,
      });
      setPrecheckResult(res);
    } catch (err) {
      setPrecheckError((err as Error).message);
    } finally {
      setPrecheckLoading(false);
    }
  }, [
    externalConfigMap,
    hostId,
    image,
    imagePullSecret,
    imagePullStrategy,
    name,
    namespace,
    serviceAccount,
  ]);

  const buildPayload = (): K8sAppTemplateRequest => {
    const envPairs = parseKeyValueLines(envText);
    const env = Object.entries(envPairs).map(([k, v]) => ({name: k, value: v}));
    const nodeSelector = parseKeyValueLines(nodeSelectorText);
    const deadlineSec = Number(activeDeadlineSec) || 0;
    const proxyPortNum = Number(javaProxyPort) || 18080;
    const proxyNodePortNum = deriveLinkedProxyNodePort(
      javaProxyPort,
      effectiveAccessMode,
      javaProxyNodePort,
    );
    const extCm = externalConfigMap.trim();

    let resolvedConfigMode: K8sAppConfigSourceMode = 'image_default';
    if (extCm) {
      resolvedConfigMode = 'external_ref';
    } else if (isEdit && existingConfigMode === 'stx_managed') {
      resolvedConfigMode = 'stx_managed';
    }

    return {
      name: name.trim(),
      cluster_code: clusterCode.trim() || undefined,
      description: description.trim() || undefined,
      host_id: hostId,
      namespace: namespace.trim() || 'default',
      access_mode: effectiveAccessMode,
      image: image.trim(),
      version: version.trim() || undefined,
      image_pull_strategy: imagePullStrategy,
      ...(imagePullStrategy !== 'cluster_global' && imagePullSecret.trim()
        ? {image_pull_secrets: [imagePullSecret.trim()]}
        : {}),
      service_account: serviceAccount.trim(),
      master_cpu_cores: Math.max(1, Number(masterCpu) || 1),
      master_memory_mb: Math.max(256, Number(masterMem) || 2048),
      master_port: Math.max(1, Number(masterPort) || 5801),
      master_http_port: Math.max(0, Number(masterHttpPort) || 0),
      worker_count: Math.max(1, Number(workerCount) || 1),
      worker_cpu_cores: Math.max(1, Number(workerCpu) || 1),
      worker_memory_mb: Math.max(256, Number(workerMem) || 2048),
      worker_slots: Math.max(1, Number(workerSlots) || 2),
      checkpoint_pvc: preservedCheckpointPvcRef.current || undefined,
      config_source: {
        mode: resolvedConfigMode,
        configmap_name:
          resolvedConfigMode === 'external_ref' ? extCm : undefined,
      },
      master_node_selector:
        Object.keys(nodeSelector).length > 0 ? nodeSelector : undefined,
      worker_node_selector:
        Object.keys(nodeSelector).length > 0 ? nodeSelector : undefined,
      env: env.length > 0 ? env : undefined,
      active_deadline_seconds: deadlineSec > 0 ? deadlineSec : undefined,
      retention_seconds: Math.max(1, Number(retentionSec) || 3600),
      ephemeral_retention_hours: Math.max(
        1,
        Number(ephemeralRetentionHours) || 24,
      ),
      java_proxy_mode: 'managed',
      java_proxy_port: Math.min(65535, Math.max(1024, proxyPortNum)),
      java_proxy_jvm_opts: `-Xmx${javaProxyHeap}`,
      ...(effectiveAccessMode === 'external' &&
      proxyNodePortNum >= 30000 &&
      proxyNodePortNum <= 32767
        ? {java_proxy_node_port: proxyNodePortNum}
        : {}),
      ...(effectiveAccessMode === 'external' && javaProxyExternalUrl.trim()
        ? {java_proxy_external_url: javaProxyExternalUrl.trim()}
        : {}),
    };
  };

  const handleSubmit = async () => {
    setSaTouched(true);
    setSubmitError(null);
    if (!canAdvanceStep1) {
      return;
    }
    setSubmitting(true);
    try {
      const payload = buildPayload();
      const res = template
        ? await services.cluster.updateK8sApplicationTemplate(
            template.id,
            payload,
          )
        : await services.cluster.createK8sApplicationTemplate(payload);
      toast.success(
        template
          ? t('cluster.k8s.appTemplateUpdated')
          : t('cluster.k8s.appTemplateSaved'),
      );
      if (res.warnings && res.warnings.length > 0) {
        toast.warning(res.warnings[0]);
      }
      onOpenChange(false);
      onSuccess?.(res.cluster);
    } catch (err) {
      setSubmitError((err as Error).message);
    } finally {
      setSubmitting(false);
    }
  };

  const hasControlPlaneRbacWarning = Boolean(
    precheckResult?.items.some((item) => item.name === 'rbac_app_submit' && !item.passed),
  );

  return (
    <>
      <Drawer
        open={open}
        onOpenChange={(nextOpen) => {
          if (!nextOpen) {
            requestClose();
          } else {
            onOpenChange(true);
          }
        }}
      >
        <DrawerContent
          side='right'
          title={
            isEdit
              ? t('cluster.k8s.editAppTemplate')
              : t('cluster.k8s.createAppTemplate')
          }
          className='arc-compact w-[min(94vw,760px)]! max-w-none!'
          data-testid='k8s-app-template-dialog'
        >
          <div className='flex min-h-0 flex-1 flex-col overflow-hidden'>
            <div
              className='flex shrink-0 items-center gap-2 border-b-[0.5px] border-border/80 px-5 py-2.5'
              data-testid='k8s-app-stepper'
            >
              <button
                type='button'
                onClick={() => setStep(1)}
                className={cn(
                  'inline-flex items-center gap-1.5 rounded-[var(--radius-control)] px-2.5 py-1 text-xs font-medium transition-colors',
                  step === 1
                    ? 'bg-primary/12 text-foreground'
                    : 'text-muted-foreground hover:text-foreground',
                )}
                data-testid='k8s-app-step-tab-1'
              >
                <span className='inline-flex size-4 items-center justify-center rounded-full bg-foreground/10 font-mono text-[10px] tabular-nums'>
                  1
                </span>
                {t('cluster.k8s.appStep1Title')}
              </button>
              <ChevronRight className='size-3.5 text-muted-foreground/60' aria-hidden />
              <button
                type='button'
                disabled={!isEdit && !canAdvanceStep1}
                onClick={() => setStep(2)}
                className={cn(
                  'inline-flex items-center gap-1.5 rounded-[var(--radius-control)] px-2.5 py-1 text-xs font-medium transition-colors',
                  step === 2
                    ? 'bg-primary/12 text-foreground'
                    : 'text-muted-foreground hover:text-foreground',
                  !isEdit && !canAdvanceStep1 && 'cursor-not-allowed opacity-45',
                )}
                data-testid='k8s-app-step-tab-2'
              >
                <span className='inline-flex size-4 items-center justify-center rounded-full bg-foreground/10 font-mono text-[10px] tabular-nums'>
                  2
                </span>
                {t('cluster.k8s.appStep2Title')}
              </button>
            </div>

            <div className='min-h-0 flex-1 space-y-4 overflow-y-auto px-5 py-4'>
              {submitError ? <Alert tone='danger' title={submitError} /> : null}

              {step === 1 ? (
                <div className='space-y-4' data-testid='k8s-app-step-1'>
                  <section className='space-y-3 border-b-[0.5px] border-border/80 pb-4'>
                    <div className='grid grid-cols-1 gap-3 sm:grid-cols-2'>
                      <Input
                        label={t('cluster.k8s.appTemplateName')}
                        value={name}
                        onChange={(e) => {
                          const val = e.target.value;
                          setName(val);
                          if (!codeTouched && !isEdit) {
                            setClusterCode(recommendClusterCode(val));
                          }
                        }}
                        placeholder='st-app-prod'
                        data-testid='k8s-app-name-input'
                      />
                      <Input
                        label={t('cluster.k8s.appTemplateCode')}
                        value={clusterCode}
                        disabled={isEdit}
                        onChange={(e) => {
                          setCodeTouched(true);
                          setClusterCode(e.target.value.toLowerCase().trim());
                        }}
                        placeholder={t('common.optional')}
                        data-testid='k8s-app-code-input'
                      />
                    </div>

                    <div className='grid grid-cols-1 gap-3 sm:grid-cols-2'>
                      <div className='space-y-1'>
                        <Select
                          label={t('cluster.k8s.targetHost')}
                          value={hostId ? String(hostId) : ''}
                          disabled={isEdit || k8sHosts.length === 0}
                          onValueChange={(v) => setHostId(Number(v) || 0)}
                          placeholder={t('cluster.k8s.selectHost')}
                          options={k8sHosts.map((h) => ({
                            value: String(h.id),
                            label: `${h.name}${h.k8s_namespace ? ` (${h.k8s_namespace})` : ''}`,
                          }))}
                        />
                        {k8sHosts.length === 0 ? (
                          <p className='text-xs text-destructive'>
                            {t('cluster.k8s.appHostRequired')}
                          </p>
                        ) : null}
                      </div>
                      {namespaces.length > 0 && namespaces.includes(namespace) ? (
                        <Select
                          label={t('cluster.k8s.namespace')}
                          value={namespace}
                          disabled={isEdit}
                          onValueChange={setNamespace}
                          options={namespaces.map((ns) => ({value: ns, label: ns}))}
                        />
                      ) : (
                        <Input
                          label={t('cluster.k8s.namespace')}
                          value={namespace}
                          disabled={isEdit}
                          onChange={(e) => setNamespace(e.target.value)}
                          placeholder='seatunnel'
                          data-testid='k8s-app-namespace-input'
                        />
                      )}
                    </div>

                    <K8sImagePicker
                      value={image}
                      version={version}
                      autoSelectLatestTag={!isEdit}
                      fallbackVersion={recommendedVersion}
                      onChange={(next) => {
                        if (!isEdit && !imageAutoSeededRef.current && !image && next.image) {
                          imageAutoSeededRef.current = true;
                          try {
                            const snap = JSON.parse(initialSnapshotRef.current || '{}');
                            snap.image = next.image;
                            snap.version = next.seatunnelVersion;
                            initialSnapshotRef.current = JSON.stringify(snap);
                          } catch {
                            // ignore malformed snapshot
                          }
                        }
                        setImage(next.image);
                        setVersion(next.seatunnelVersion);
                      }}
                    />

                    <K8sImagePullSecretField
                      hostId={hostId}
                      namespace={namespace}
                      image={image}
                      serviceAccount={serviceAccount}
                      strategy={imagePullStrategy}
                      secretName={imagePullSecret}
                      onChange={(next) => {
                        setImagePullStrategy(next.strategy);
                        setImagePullSecret(next.secretName);
                      }}
                      testIdPrefix='k8s-app-pull-secret'
                    />
                  </section>

                  <section className='space-y-3'>
                    <div className='space-y-1.5'>
                      <div className='flex items-center gap-1.5'>
                        <span className='text-xs font-medium text-foreground'>
                          {t('cluster.k8s.appServiceAccountLabel')}
                        </span>
                        <HelpBadge
                          label={t('cluster.k8s.appServiceAccountLabel')}
                          content={t('cluster.k8s.appServiceAccountHint')}
                        />
                      </div>
                      <div className='grid grid-cols-1 gap-3 sm:grid-cols-[1fr_auto] sm:items-center'>
                        <Input
                          label=''
                          aria-label={t('cluster.k8s.appServiceAccountLabel')}
                          value={serviceAccount}
                          onChange={(e) => {
                            setSaTouched(true);
                            setServiceAccount(e.target.value);
                          }}
                          placeholder={DEFAULT_SEATUNNEL_APP_SA}
                          className='font-mono text-xs'
                          data-testid='k8s-app-sa-input'
                        />
                        <Button
                          type='button'
                          variant='secondary'
                          size='sm'
                          loading={precheckLoading}
                          disabled={!hostId || !serviceAccount.trim()}
                          onClick={() => void handleRunPrecheck()}
                          data-testid='k8s-app-precheck-btn'
                        >
                          <ShieldCheck className='size-3.5' aria-hidden />
                          {t('cluster.k8s.appPrecheckAction')}
                        </Button>
                      </div>
                    </div>

                    {saTouched && !serviceAccount.trim() ? (
                      <p className='text-xs text-destructive'>
                        {t('cluster.k8s.appServiceAccountRequired')}
                      </p>
                    ) : null}

                    {suggestedAppSAs.length > 0 ? (
                      <div
                        className='flex flex-wrap items-center gap-1.5'
                        data-testid='k8s-app-sa-suggestions'
                      >
                        {suggestedAppSAs.slice(0, 6).map((sa) => (
                          <button
                            key={sa}
                            type='button'
                            className={cn(
                              'rounded-[var(--radius-control)] px-2 py-0.5 font-mono text-[11px] transition-colors',
                              serviceAccount === sa
                                ? 'bg-primary/15 text-primary'
                                : 'bg-muted/60 text-muted-foreground hover:text-foreground',
                            )}
                            onClick={() => {
                              setSaTouched(true);
                              setServiceAccount(sa);
                            }}
                          >
                            {sa}
                          </button>
                        ))}
                      </div>
                    ) : null}

                    <div>
                      <button
                        type='button'
                        className='inline-flex items-center gap-1 text-xs font-medium text-muted-foreground hover:text-foreground'
                        onClick={() => setShowRbacYaml((v) => !v)}
                        aria-expanded={showRbacYaml}
                        data-testid='k8s-app-rbac-toggle'
                      >
                        {showRbacYaml ? (
                          <ChevronDown className='size-3.5' aria-hidden />
                        ) : (
                          <ChevronRight className='size-3.5' aria-hidden />
                        )}
                        {t('cluster.k8s.appRbacYamlToggle')}
                      </button>
                      {showRbacYaml ? (
                        <div className='mt-2 space-y-2'>
                          <div className='flex flex-wrap items-center justify-between gap-2 text-xs text-muted-foreground'>
                            <span className='inline-flex items-center gap-1.5'>
                              <code className='rounded-[var(--radius-control)] bg-muted/60 px-2 py-0.5 font-mono text-[11px] text-foreground'>
                                {APPLY_APP_RBAC_CMD}
                              </code>
                              <CopyButton
                                value={APPLY_APP_RBAC_CMD}
                                label={t('cluster.k8s.appCopyApplyCmd')}
                                variant='plain'
                                iconOnly
                                className='h-6 w-6 min-h-0'
                              />
                            </span>
                            <CopyButton
                              value={appRbacYaml}
                              label={t('cluster.k8s.appCopyRbacYaml')}
                              variant='outline'
                              className='h-7 px-2.5 text-xs'
                            />
                          </div>
                          <pre
                            data-testid='k8s-app-rbac-yaml'
                            className='m-0 max-h-56 overflow-auto whitespace-pre-wrap break-words rounded-[var(--radius-control)] bg-muted/50 px-3 py-2.5 font-mono text-[11px] leading-relaxed text-foreground'
                          >
                            {appRbacYaml}
                          </pre>
                        </div>
                      ) : null}
                    </div>

                    {precheckError ? (
                      <Alert tone='danger' title={precheckError} />
                    ) : null}

                    {precheckResult ? (
                      <div
                        className='space-y-1.5 rounded-[var(--radius-control)] border-[0.5px] border-border/80 bg-muted/40 p-3 text-xs'
                        data-testid='k8s-app-precheck-result'
                      >
                        <div className='flex flex-wrap items-center justify-between gap-2'>
                          <p
                            className={cn(
                              'font-medium',
                              precheckResult.passed &&
                                !precheckResult.items.some((item) => !item.passed)
                                ? 'text-emerald-600 dark:text-emerald-400'
                                : 'text-amber-600 dark:text-amber-400',
                            )}
                          >
                            {!precheckResult.passed
                              ? t('cluster.k8s.appPrecheckFailed')
                              : precheckResult.items.some((item) => !item.passed)
                                ? t('cluster.k8s.appPrecheckWarning')
                                : t('cluster.k8s.appPrecheckPassed')}
                          </p>
                          {hasControlPlaneRbacWarning ? (
                            <Button
                              type='button'
                              variant='ghost'
                              size='sm'
                              className='h-6 px-2 text-[11px]'
                              onClick={() => window.open('/hosts', '_blank')}
                            >
                              {t('cluster.k8s.appOpenHostRbacLink')}
                              <ExternalLink className='size-3' aria-hidden />
                            </Button>
                          ) : null}
                        </div>
                        {precheckResult.items.map((item) => (
                          <div
                            key={item.name}
                            className='flex items-start gap-2 leading-relaxed'
                          >
                            {item.passed ? (
                              <CheckCircle2 className='mt-0.5 size-3.5 shrink-0 text-emerald-600 dark:text-emerald-400' />
                            ) : item.level === 'warning' ? (
                              <AlertTriangle className='mt-0.5 size-3.5 shrink-0 text-amber-500 dark:text-amber-400' />
                            ) : (
                              <XCircle className='mt-0.5 size-3.5 shrink-0 text-destructive' />
                            )}
                            <span className='min-w-0 flex-1 text-foreground'>
                              {item.message}
                            </span>
                          </div>
                        ))}
                      </div>
                    ) : null}
                  </section>
                </div>
              ) : (
                <div className='space-y-4' data-testid='k8s-app-step-2'>
                  <section className='space-y-3 border-b-[0.5px] border-border/80 pb-4'>
                    <div className='flex flex-wrap items-center gap-1.5'>
                      <h3 className='text-xs font-semibold text-foreground'>
                        {t('cluster.k8s.appResourcesSection')}
                      </h3>
                      <NeutralChip>
                        {t('cluster.k8s.appMasterFixedSinglePod')}
                      </NeutralChip>
                    </div>
                    <div className='space-y-3'>
                      <div className='space-y-1.5'>
                        <div className='grid grid-cols-2 gap-3 sm:grid-cols-4'>
                          <Input
                            label={t('cluster.k8s.appMasterCpu')}
                            type='number'
                            min={1}
                            value={masterCpu}
                            onChange={(e) => setMasterCpu(e.target.value)}
                            className='font-mono tabular-nums'
                          />
                          <K8sMemoryMBField
                            label={t('cluster.k8s.appMasterMemory')}
                            value={masterMem}
                            onChange={setMasterMem}
                            testId='k8s-app-master-memory'
                          />
                          <Input
                            label={t('cluster.k8s.appMasterPort')}
                            type='number'
                            min={1}
                            value={masterPort}
                            onChange={(e) => setMasterPort(e.target.value)}
                            className='font-mono tabular-nums'
                          />
                          <Input
                            label={t('cluster.k8s.appMasterHttpPort')}
                            type='number'
                            min={0}
                            value={masterHttpPort}
                            onChange={(e) => setMasterHttpPort(e.target.value)}
                            className='font-mono tabular-nums'
                          />
                        </div>
                        <K8sRoleMemoryFeedback
                          memory={masterMem}
                          testId='k8s-app-master-heap-hint'
                        />
                      </div>

                      <div className='space-y-1.5'>
                        <div className='grid grid-cols-2 gap-3 sm:grid-cols-4'>
                          <Input
                            label={t('cluster.k8s.appWorkerCount')}
                            type='number'
                            min={1}
                            value={workerCount}
                            onChange={(e) => setWorkerCount(e.target.value)}
                            className='font-mono tabular-nums'
                            data-testid='k8s-app-worker-count-input'
                          />
                          <Input
                            label={t('cluster.k8s.appWorkerCpu')}
                            type='number'
                            min={1}
                            value={workerCpu}
                            onChange={(e) => setWorkerCpu(e.target.value)}
                            className='font-mono tabular-nums'
                          />
                          <K8sMemoryMBField
                            label={t('cluster.k8s.appWorkerMemory')}
                            value={workerMem}
                            onChange={setWorkerMem}
                            testId='k8s-app-worker-memory'
                          />
                          <Input
                            label={t('cluster.k8s.appWorkerSlots')}
                            type='number'
                            min={1}
                            value={workerSlots}
                            onChange={(e) => setWorkerSlots(e.target.value)}
                            className='font-mono tabular-nums'
                          />
                        </div>
                        <K8sRoleMemoryFeedback
                          memory={workerMem}
                          testId='k8s-app-worker-heap-hint'
                        />
                      </div>
                    </div>
                  </section>

                  <K8sJavaProxySection
                    accessMode={effectiveAccessMode}
                    port={javaProxyPort}
                    nodePort={javaProxyNodePort}
                    heap={javaProxyHeap}
                    externalUrl={javaProxyExternalUrl}
                    onChangePort={(nextPort, linkedNodePort) => {
                      setJavaProxyPort(nextPort);
                      setJavaProxyNodePort(linkedNodePort);
                    }}
                    onChangeHeap={setJavaProxyHeap}
                    onChangeExternalUrl={setJavaProxyExternalUrl}
                    sectionTestId='k8s-app-proxy-section'
                    portTestId='k8s-app-proxy-port'
                    heapTestId='k8s-app-proxy-heap'
                    externalUrlTestId='k8s-app-proxy-external-url'
                    derivedMemoryTestId='k8s-app-proxy-derived-memory'
                    linkageHintTestId='k8s-app-proxy-port-linkage-hint'
                    className='space-y-3 border-b-[0.5px] border-border/80 pb-4'
                  />

                  <section className='space-y-3'>
                    <button
                      type='button'
                      className='inline-flex items-center gap-1 text-xs font-medium text-muted-foreground hover:text-foreground'
                      onClick={() => setShowAdvanced((v) => !v)}
                      aria-expanded={showAdvanced}
                      data-testid='k8s-app-advanced-toggle'
                    >
                      {showAdvanced ? (
                        <ChevronDown className='size-3.5' aria-hidden />
                      ) : (
                        <ChevronRight className='size-3.5' aria-hidden />
                      )}
                      {t('cluster.k8s.appAdvancedToggle')}
                    </button>

                    {showAdvanced ? (
                      <div className='space-y-3 pt-1'>
                        <div className='grid grid-cols-1 gap-3 sm:grid-cols-2'>
                          <Input
                            label={t('cluster.descriptionLabel')}
                            value={description}
                            onChange={(e) => setDescription(e.target.value)}
                            placeholder={t('cluster.descriptionPlaceholder')}
                          />
                          {userConfigMaps.length > 0 ? (
                            <Select
                              label={t('cluster.k8s.appExternalCmOptionalLabel')}
                              value={externalConfigMap || NONE_CONFIGMAP_VALUE}
                              onValueChange={(v) =>
                                setExternalConfigMap(
                                  v === NONE_CONFIGMAP_VALUE ? '' : v,
                                )
                              }
                              options={[
                                {
                                  value: NONE_CONFIGMAP_VALUE,
                                  label: t('cluster.k8s.appExternalCmAutoFallback'),
                                },
                                ...userConfigMaps.map((cm) => ({
                                  value: cm,
                                  label: cm,
                                })),
                              ]}
                              data-testid='k8s-app-external-cm-select'
                            />
                          ) : (
                            <Input
                              label={t('cluster.k8s.appExternalCmOptionalLabel')}
                              value={externalConfigMap}
                              onChange={(e) => setExternalConfigMap(e.target.value)}
                              placeholder={t(
                                'cluster.k8s.appExternalCmAutoFallback',
                              )}
                              data-testid='k8s-app-external-cm-input'
                            />
                          )}
                        </div>

                        <div className='grid grid-cols-1 gap-3 sm:grid-cols-3'>
                          <div className='space-y-1'>
                            <div className='flex items-center gap-1'>
                              <span className='text-xs text-muted-foreground'>
                                {t('cluster.k8s.appActiveDeadlineLabel')}
                              </span>
                              <HelpBadge
                                label={t('cluster.k8s.appActiveDeadlineLabel')}
                                content={t('cluster.k8s.appActiveDeadlineTooltip')}
                              />
                            </div>
                            <Input
                              label=''
                              aria-label={t('cluster.k8s.appActiveDeadlineLabel')}
                              type='number'
                              min={0}
                              value={activeDeadlineSec}
                              onChange={(e) => setActiveDeadlineSec(e.target.value)}
                              placeholder='0'
                              className='font-mono tabular-nums'
                            />
                          </div>
                          <div className='space-y-1'>
                            <div className='flex items-center gap-1'>
                              <span className='text-xs text-muted-foreground'>
                                {t('cluster.k8s.appRetentionLabel')}
                              </span>
                              <HelpBadge
                                label={t('cluster.k8s.appRetentionLabel')}
                                content={t('cluster.k8s.appRetentionTooltip')}
                              />
                            </div>
                            <Input
                              label=''
                              aria-label={t('cluster.k8s.appRetentionLabel')}
                              type='number'
                              min={0}
                              value={retentionSec}
                              onChange={(e) => setRetentionSec(e.target.value)}
                              placeholder='3600'
                              className='font-mono tabular-nums'
                            />
                          </div>
                          <div className='space-y-1'>
                            <div className='flex items-center gap-1'>
                              <span className='text-xs text-muted-foreground'>
                                {t('cluster.k8s.appEphemeralRetentionLabel')}
                              </span>
                              <HelpBadge
                                label={t('cluster.k8s.appEphemeralRetentionLabel')}
                                content={t('cluster.k8s.appEphemeralRetentionTooltip')}
                              />
                            </div>
                            <Input
                              label=''
                              aria-label={t('cluster.k8s.appEphemeralRetentionLabel')}
                              type='number'
                              min={1}
                              value={ephemeralRetentionHours}
                              onChange={(e) =>
                                setEphemeralRetentionHours(e.target.value)
                              }
                              placeholder='24'
                              className='font-mono tabular-nums'
                            />
                          </div>
                        </div>

                        <div className='grid grid-cols-1 gap-3 sm:grid-cols-2'>
                          <div className='space-y-1'>
                            <label className='text-xs text-muted-foreground'>
                              {t('cluster.k8s.appNodeSelector')}
                            </label>
                            <Textarea
                              value={nodeSelectorText}
                              onChange={(e) => setNodeSelectorText(e.target.value)}
                              rows={3}
                              className='rounded-[var(--radius-control)] font-mono text-xs'
                              placeholder='workload=seatunnel'
                            />
                          </div>
                          <div className='space-y-1'>
                            <label className='text-xs text-muted-foreground'>
                              {t('cluster.k8s.appEnvVars')}
                            </label>
                            <Textarea
                              value={envText}
                              onChange={(e) => setEnvText(e.target.value)}
                              rows={3}
                              className='rounded-[var(--radius-control)] font-mono text-xs'
                              placeholder='TZ=Asia/Shanghai'
                            />
                          </div>
                        </div>
                      </div>
                    ) : null}
                  </section>

                  {isEdit ? (
                    <Alert tone='info' title={t('cluster.k8s.appNoRestartNotice')} />
                  ) : null}
                </div>
              )}
            </div>

            <div className='flex shrink-0 items-center justify-between gap-2 border-t-[0.5px] border-border/80 px-5 py-3'>
              <div>
                {step === 2 ? (
                  <Button
                    type='button'
                    variant='secondary'
                    size='sm'
                    onClick={() => setStep(1)}
                    data-testid='k8s-app-prev-step-btn'
                  >
                    {t('cluster.k8s.appPrevStep')}
                  </Button>
                ) : null}
              </div>
              <div className='flex items-center gap-2'>
                <Button
                  type='button'
                  variant='secondary'
                  size='sm'
                  onClick={requestClose}
                >
                  {t('common.cancel')}
                </Button>
                {step === 1 && !isEdit ? (
                  <DisabledReasonTooltip reason={submitDisabledReason}>
                    <Button
                      type='button'
                      size='sm'
                      disabled={!canAdvanceStep1}
                      onClick={() => {
                        setSaTouched(true);
                        if (canAdvanceStep1) {
                          setStep(2);
                        }
                      }}
                      data-testid='k8s-app-next-step-btn'
                    >
                      {t('cluster.k8s.appNextStep')}
                    </Button>
                  </DisabledReasonTooltip>
                ) : (
                  <DisabledReasonTooltip reason={submitDisabledReason}>
                    <Button
                      type='button'
                      size='sm'
                      loading={submitting}
                      disabled={!canAdvanceStep1}
                      onClick={() => void handleSubmit()}
                      data-testid='k8s-app-submit-btn'
                    >
                      {isEdit ? t('common.save') : t('common.create')}
                    </Button>
                  </DisabledReasonTooltip>
                )}
              </div>
            </div>
          </div>
        </DrawerContent>
      </Drawer>

      <DirtyCloseDialog
        open={dirtyCloseOpen}
        onDiscard={() => {
          setDirtyCloseOpen(false);
          onOpenChange(false);
        }}
        onKeepEditing={() => setDirtyCloseOpen(false)}
      />
    </>
  );
}
