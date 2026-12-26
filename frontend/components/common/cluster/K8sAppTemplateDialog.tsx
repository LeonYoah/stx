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
  HostEnvironmentSummary,
  useHostFilter,
} from '@/components/common/host/HostEnvironment';
import {
  EnvironmentPicker,
  normalizeEnvironment,
} from '@/components/common/cluster/ClusterEnvironment';
import {useAuth} from '@/hooks/use-auth';
import {withAppBasePath} from '@/lib/app-path';
import {useCallback, useEffect, useId, useMemo, useRef, useState} from 'react';
import {useTranslations} from 'next-intl';
import {
  ChevronDown,
  ChevronRight,
  CircleCheck,
  CircleX,
  ShieldCheck,
  TriangleAlert,
} from 'lucide-react';
import {AnimatedExternalLinkIcon as ExternalLink} from '@/components/icons/animated';
import {Alert} from '@/components/arc/alert/alert';
import {Button} from '@/components/arc/button/button';
import {Checkbox} from '@/components/arc/checkbox/checkbox';
import {CopyButton} from '@/components/arc/copy-button/copy-button';
import {Drawer, DrawerContent} from '@/components/arc/drawer/drawer';
import {Input} from '@/components/arc/input/input';
import {Select} from '@/components/arc/select/select';
import {DisabledReasonTooltip} from '@/components/common/DisabledReasonTooltip';
import {
  DirtyCloseDialog,
  HelpPopover,
  NeutralChip,
} from '@/components/common/layout';
import {K8sImagePicker} from '@/components/common/k8s/K8sImagePicker';
import {K8sResourceCombobox} from '@/components/common/k8s/K8sResourceCombobox';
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
import type {K8sNodeSchedulingValue} from '@/components/common/k8s/K8sNodeSchedulingSection';
import {
  areNodeSelectorMapsEqual,
  areTolerationListsEqual,
  nodeSelectorMapToPairs,
  normalizeTolerationSpecs,
  parseNodeSelectorPairs,
} from '@/components/common/k8s/k8s-node-scheduling-utils';
import {
  DEFAULT_SEATUNNEL_APP_SA,
  DEFAULT_STX_MANAGER_SA,
  renderKubectlApplyHeredocCommand,
  renderNamespaceGrantYAML,
  renderSeaTunnelAppRunnerK8sRbacYaml,
} from '@/lib/k8s-rbac-templates';
import {LocalClusterGrantSection} from '@/components/common/host/LocalClusterGrantSection';
import {isLocalK8sHost} from '@/components/common/host/host-status';
import {isLoopbackCallbackUrl} from '@/lib/backend-base-url';
import {recommendClusterCode} from '@/lib/cluster-code';
import {
  defaultAppEnableHazelcastRestV1,
  isSeatunnelVersionAtLeast,
  nextEventChannelEnabled,
  resolveSeatunnelVersion,
  supportsAppMasterHttpV2,
  supportsSeatunnelEventChannel,
} from '@/lib/seatunnel-version';
import services from '@/lib/services';
import {loadSelectableHosts} from './host-selection';
import type {
  ClusterInfo,
  K8sAppConfigSourceMode,
  K8sAppPrecheckResult,
  K8sAppTemplateRequest,
} from '@/lib/services/cluster/types';
import {
  HostType,
  type HostInfo,
  type K8sTolerationSpec,
  type LocalClusterInfo,
} from '@/lib/services/host/types';
import {toast} from '@/lib/toast';
import {cn} from '@/lib/utils';
import {
  CONFIGMAP_ENTRY_DNS_LABEL_RE,
  INITIAL_APP_MOUNT_OVERRIDES,
  K8sAppTemplateAdvancedSection,
  RESERVED_CONFIGMAP_ENTRIES,
  extractEnvFromPair,
  formatKeyValueLines,
  mergeImagePullSecrets,
  parseKeyValueLines,
  serializeAppEnvVars,
  serializeEnvFrom,
  serializeExtraConfigMaps,
  toAppEnvVarDrafts,
  toConfigMapEntryDrafts,
  type AppConfigMapEntryDraft,
  type AppEnvVarDraft,
  type AppMountOverridesState,
  type AppSecretMountMode,
} from './K8sAppTemplateAdvancedSection';

const EMPTY_APP_NODE_SCHEDULING: K8sNodeSchedulingValue = {
  split_node_scheduling: false,
  node_selector_pairs: [],
  master_node_selector_pairs: [],
  worker_node_selector_pairs: [],
  tolerations: [],
  master_tolerations: [],
  worker_tolerations: [],
};

function toTolerationSpecs(list: unknown): K8sTolerationSpec[] {
  if (!Array.isArray(list)) {
    return [];
  }
  const out: K8sTolerationSpec[] = [];
  for (const item of list) {
    if (!item || typeof item !== 'object') {
      continue;
    }
    const rec = item as Record<string, unknown>;
    const key = String(rec['key'] || '').trim();
    if (!key) {
      continue;
    }
    const opRaw = String(rec['operator'] || 'Equal').trim();
    const operator: 'Equal' | 'Exists' = opRaw === 'Exists' ? 'Exists' : 'Equal';
    const effectRaw = String(rec['effect'] || '').trim();
    const effect: K8sTolerationSpec['effect'] =
      effectRaw === 'NoSchedule' ||
      effectRaw === 'PreferNoSchedule' ||
      effectRaw === 'NoExecute'
        ? effectRaw
        : '';
    out.push({
      key,
      operator,
      ...(operator !== 'Exists' && String(rec['value'] || '').trim()
        ? {value: String(rec['value'] || '').trim()}
        : {}),
      ...(effect ? {effect} : {}),
    });
  }
  return normalizeTolerationSpecs(out);
}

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

function isControlPlaneOrDefaultSA(name: string): boolean {
  const lower = name.trim().toLowerCase();
  return (
    lower === 'default' ||
    lower === 'stx' ||
    lower.startsWith('stx-') ||
    lower.startsWith('stx_') ||
    lower.includes('stx-manager')
  );
}

const CONTROL_PLANE_PRECHECK_NAMES = new Set([
  'rbac_app_submit',
  'rbac_rest_nodeport_cleanup',
  'control_plane_rbac',
]);

const ENGINE_PRECHECK_NAMES = new Set([
  'service_account',
  'service_account_rbac',
]);

function isSystemConfigMap(name: string): boolean {
  const lower = name.trim().toLowerCase();
  return (
    lower === 'kube-root-ca.crt' ||
    lower.startsWith('stx-java-proxy-jar-') ||
    lower.startsWith('istio-ca-root-cert') ||
    lower.startsWith('stx-app-cfg-') ||
    lower.startsWith('stx-app-runtime-') ||
    lower.endsWith('-runtime')
  );
}

export interface K8sAppTemplateDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  template?: ClusterInfo | null;
  onSuccess?: (cluster: ClusterInfo) => void;
}

function readNum(v: unknown, fallback: number): number {
  const n = Number(v);
  return Number.isFinite(n) && n >= 0 ? n : fallback;
}

function HelpBadge({label, content}: {label: string; content: string}) {
  return <HelpPopover label={label} content={content} />;
}

export function K8sAppTemplateDialog({
  open,
  onOpenChange,
  template,
  onSuccess,
}: K8sAppTemplateDialogProps) {
  const t = useTranslations();
  const isEdit = Boolean(template);
  const saFieldId = useId();

  const [step, setStep] = useState<1 | 2>(1);
  const [k8sHosts, setK8sHosts] = useState<HostInfo[]>([]);
  const [namespaces, setNamespaces] = useState<string[]>([]);
  const [serviceAccounts, setServiceAccounts] = useState<string[]>([]);
  const [configMaps, setConfigMaps] = useState<string[]>([]);
  const [pullSecrets, setPullSecrets] = useState<string[]>([]);
  const [allSecrets, setAllSecrets] = useState<string[]>([]);
  const [pvcs, setPvcs] = useState<string[]>([]);

  const [name, setName] = useState('');
  const [clusterCode, setClusterCode] = useState('');
  const [codeTouched, setCodeTouched] = useState(false);
  const [manualEnvironment, setEnvironment] = useState<string>();
  const {user} = useAuth();
  const isAdmin = Boolean(user?.is_admin);
  const hostFilter = useHostFilter();
  const {reset: resetHostFilter} = hostFilter;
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

  const [showRbacYaml, setShowRbacYaml] = useState(false);
  const [showAdvanced, setShowAdvanced] = useState(false);
  const [checkpointPvc, setCheckpointPvc] = useState('');
  const [checkpointDirectory, setCheckpointDirectory] = useState('');
  const [enableEventChannel, setEnableEventChannel] = useState(true);
  const [stxCallbackUrl, setStxCallbackUrl] = useState('');
  const [enableHazelcastRestV1, setEnableHazelcastRestV1] = useState(true);
  const [exposeMasterNodePort, setExposeMasterNodePort] = useState(false);
  const [startupTimeoutMillis, setStartupTimeoutMillis] = useState('120000');
  const [imagePullPolicy, setImagePullPolicy] = useState('IfNotPresent');
  const [extraPullSecretsText, setExtraPullSecretsText] = useState('');
  const [nodeScheduling, setNodeScheduling] = useState<K8sNodeSchedulingValue>(
    EMPTY_APP_NODE_SCHEDULING,
  );
  const [masterLabelsText, setMasterLabelsText] = useState('');
  const [workerLabelsText, setWorkerLabelsText] = useState('');
  const [masterAnnotationsText, setMasterAnnotationsText] = useState('');
  const [workerAnnotationsText, setWorkerAnnotationsText] = useState('');
  const [envRows, setEnvRows] = useState<AppEnvVarDraft[]>([]);
  const [envFromConfigMap, setEnvFromConfigMap] = useState('');
  const [envFromSecret, setEnvFromSecret] = useState('');
  const [extraConfigMaps, setExtraConfigMaps] = useState<
    AppConfigMapEntryDraft[]
  >([]);
  const [secretMountMode, setSecretMountMode] =
    useState<AppSecretMountMode>('none');
  const [secretRef, setSecretRef] = useState('');
  const [extraSecretDataText, setExtraSecretDataText] = useState('');
  const [mountOverrides, setMountOverrides] = useState<AppMountOverridesState>(
    INITIAL_APP_MOUNT_OVERRIDES,
  );
  const [activeDeadlineSec, setActiveDeadlineSec] = useState('0');
  const [retentionSec, setRetentionSec] = useState('86400');
  const [ephemeralRetentionHours, setEphemeralRetentionHours] = useState('24');
  const [javaProxyPort, setJavaProxyPort] = useState('18080');
  const [javaProxyHeap, setJavaProxyHeap] = useState('512m');
  const [javaProxyNodePort, setJavaProxyNodePort] = useState('');
  const [javaProxyExternalUrl, setJavaProxyExternalUrl] = useState('');

  const [precheckLoading, setPrecheckLoading] = useState(false);
  const [precheckResult, setPrecheckResult] =
    useState<K8sAppPrecheckResult | null>(null);
  const [precheckError, setPrecheckError] = useState<string | null>(null);
  const [precheckStale, setPrecheckStale] = useState(false);
  const [hostStaleNotice, setHostStaleNotice] = useState(false);
  const [showControlPlaneFix, setShowControlPlaneFix] = useState(false);
  const [localClusterInfo, setLocalClusterInfo] =
    useState<LocalClusterInfo | null>(null);
  const [submitError, setSubmitError] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);
  const [dirtyCloseOpen, setDirtyCloseOpen] = useState(false);
  const [saTouched, setSaTouched] = useState(false);

  const initialSnapshotRef = useRef<string>('');
  const imageAutoSeededRef = useRef(false);
  const hostAutoSeededRef = useRef(false);
  const masterHttpPortTouchedRef = useRef(false);
  const eventChannelUserSetRef = useRef(false);
  const restV1UserSetRef = useRef(false);
  const exposeNodePortUserSetRef = useRef(false);

  const selectedHost = useMemo(
    () => k8sHosts.find((h) => h.id === hostId) ?? null,
    [hostId, k8sHosts],
  );
  const environment =
    normalizeEnvironment(manualEnvironment) ||
    normalizeEnvironment(
      template ? template.environment : selectedHost?.environment,
    ) ||
    'dev';
  const effectiveAccessMode: 'in_cluster' | 'external' =
    selectedHost?.k8s_access_mode === 'external' ? 'external' : 'in_cluster';

  const currentSnapshot = useMemo(
    () =>
      JSON.stringify({
        name,
        clusterCode,
        environment,
        description,
        namespace,
        image,
        version,
        imagePullStrategy,
        imagePullSecret,
        extraPullSecretsText,
        imagePullPolicy,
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
        checkpointPvc,
        checkpointDirectory,
        enableEventChannel,
        stxCallbackUrl,
        enableHazelcastRestV1,
        exposeMasterNodePort,
        startupTimeoutMillis,
        nodeScheduling,
        masterLabelsText,
        workerLabelsText,
        masterAnnotationsText,
        workerAnnotationsText,
        env: serializeAppEnvVars(envRows),
        envFromConfigMap,
        envFromSecret,
        extraConfigMaps: serializeExtraConfigMaps(extraConfigMaps),
        secretMountMode,
        secretRef,
        extraSecretDataText,
        mountOverrides,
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
      checkpointDirectory,
      checkpointPvc,
      clusterCode,
      environment,
      description,
      enableEventChannel,
      enableHazelcastRestV1,
      exposeMasterNodePort,
      envFromConfigMap,
      envFromSecret,
      envRows,
      ephemeralRetentionHours,
      externalConfigMap,
      extraConfigMaps,
      extraPullSecretsText,
      extraSecretDataText,
      image,
      imagePullPolicy,
      imagePullSecret,
      imagePullStrategy,
      javaProxyExternalUrl,
      javaProxyHeap,
      javaProxyNodePort,
      javaProxyPort,
      masterAnnotationsText,
      masterCpu,
      masterHttpPort,
      masterLabelsText,
      masterMem,
      masterPort,
      mountOverrides,
      name,
      namespace,
      nodeScheduling,
      retentionSec,
      secretMountMode,
      secretRef,
      serviceAccount,
      startupTimeoutMillis,
      stxCallbackUrl,
      version,
      workerAnnotationsText,
      workerCount,
      workerCpu,
      workerLabelsText,
      workerMem,
      workerSlots,
    ],
  );

  useEffect(() => {
    if (!open) {
      resetHostFilter();
      return;
    }
    resetHostFilter();
    setStep(1);
    setPrecheckResult(null);
    setPrecheckError(null);
    setPrecheckStale(false);
    setHostStaleNotice(false);
    setShowControlPlaneFix(false);
    setSubmitError(null);
    setShowRbacYaml(false);
    setShowAdvanced(false);
    setDirtyCloseOpen(false);
    setSaTouched(false);
    imageAutoSeededRef.current = false;
    hostAutoSeededRef.current = false;
    masterHttpPortTouchedRef.current = false;
    eventChannelUserSetRef.current = false;
    restV1UserSetRef.current = false;
    exposeNodePortUserSetRef.current = false;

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
      const initExtraPullSecrets = rawPullSecrets.slice(1).join(', ');
      const initPullPolicy = String(appCfg['image_pull_policy'] || 'IfNotPresent').trim() || 'IfNotPresent';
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
      const hasExplicitHttpPort = appCfg['master_http_port'] !== undefined;
      masterHttpPortTouchedRef.current = hasExplicitHttpPort;
      const initMasterHttpPort = hasExplicitHttpPort
        ? String(readNum(appCfg['master_http_port'], 0))
        : supportsAppMasterHttpV2(initVer)
          ? '8080'
          : '0';
      const initWorkerCount = String(readNum(appCfg['worker_count'], 1) || 1);
      const initWorkerCpu = String(readNum(appCfg['worker_cpu_cores'], 1) || 1);
      const initWorkerMem = String(readNum(appCfg['worker_memory_mb'], 2048) || 2048);
      const initWorkerSlots = String(readNum(appCfg['worker_slots'], 2) || 2);
      const initCheckpointPvc = String(appCfg['checkpoint_pvc'] || '');
      const initCheckpointDirectory = String(appCfg['checkpoint_directory'] || '');
      const initStxCallbackUrl = String(appCfg['stx_callback_url'] || '');
      const initEnableEventChannel =
        Boolean(appCfg['enable_event_channel']) || Boolean(initStxCallbackUrl.trim());
      const hasExplicitRestV1 = appCfg['enable_hazelcast_rest_v1'] !== undefined;
      restV1UserSetRef.current = hasExplicitRestV1;
      const initEnableRestV1 = hasExplicitRestV1
        ? Boolean(appCfg['enable_hazelcast_rest_v1'])
        : defaultAppEnableHazelcastRestV1(initVer);
      exposeNodePortUserSetRef.current = true;
      const initAccessMode = String(
        appCfg['access_mode'] || k8sCfg['access_mode'] || '',
      ).trim();
      const initExposeMasterNodePort =
        appCfg['expose_master_node_port'] !== undefined
          ? Boolean(appCfg['expose_master_node_port'])
          : initAccessMode === 'external';
      const initStartupTimeoutMillis = String(
        readNum(appCfg['startup_timeout_millis'], 120000) || 120000,
      );
      const rawMode = String(cs['mode'] || 'image_default') as K8sAppConfigSourceMode;
      const initMode: K8sAppConfigSourceMode =
        rawMode === 'external_ref' || rawMode === 'stx_managed'
          ? rawMode
          : 'image_default';
      const initExtCm =
        initMode === 'external_ref' ? String(cs['configmap_name'] || '') : '';
      const masterSelMap = appCfg['master_node_selector'] as Record<string, string> | undefined;
      const workerSelMap = appCfg['worker_node_selector'] as Record<string, string> | undefined;
      const fallbackSelMap = appCfg['node_selector'] as Record<string, string> | undefined;
      const initMasterTols = toTolerationSpecs(appCfg['master_tolerations']);
      const initWorkerTols = toTolerationSpecs(appCfg['worker_tolerations']);
      const sameSel = areNodeSelectorMapsEqual(masterSelMap, workerSelMap);
      const sameTols = areTolerationListsEqual(initMasterTols, initWorkerTols);
      const initSplitScheduling = !(sameSel && sameTols);
      const initNodeScheduling: K8sNodeSchedulingValue = initSplitScheduling
        ? {
            split_node_scheduling: true,
            node_selector_pairs: [],
            master_node_selector_pairs: nodeSelectorMapToPairs(masterSelMap),
            worker_node_selector_pairs: nodeSelectorMapToPairs(workerSelMap),
            tolerations: [],
            master_tolerations: initMasterTols,
            worker_tolerations: initWorkerTols,
          }
        : {
            split_node_scheduling: false,
            node_selector_pairs: nodeSelectorMapToPairs(
              masterSelMap || workerSelMap || fallbackSelMap,
            ),
            master_node_selector_pairs: [],
            worker_node_selector_pairs: [],
            tolerations:
              initMasterTols.length > 0 ? initMasterTols : initWorkerTols,
            master_tolerations: [],
            worker_tolerations: [],
          };
      const initMasterLabelsText = formatKeyValueLines(
        appCfg['master_labels'] as Record<string, string> | undefined,
      );
      const initWorkerLabelsText = formatKeyValueLines(
        appCfg['worker_labels'] as Record<string, string> | undefined,
      );
      const initMasterAnnText = formatKeyValueLines(
        appCfg['master_annotations'] as Record<string, string> | undefined,
      );
      const initWorkerAnnText = formatKeyValueLines(
        appCfg['worker_annotations'] as Record<string, string> | undefined,
      );
      const initEnvRows = toAppEnvVarDrafts(appCfg['env']);
      const initEnvFrom = extractEnvFromPair(appCfg['env_from']);
      const initExtraCms = toConfigMapEntryDrafts(appCfg['extra_configmaps']);
      const initSecretRef = String(appCfg['secret_ref'] || '');
      const initExtraSecretDataText = formatKeyValueLines(
        appCfg['extra_secret_data'] as Record<string, string> | undefined,
      );
      const initSecretMode: AppSecretMountMode = initSecretRef.trim()
        ? 'secret_ref'
        : initExtraSecretDataText.trim()
          ? 'extra_secret_data'
          : 'none';
      const initMountOverrides: AppMountOverridesState = {
        seatunnelHome: String(appCfg['seatunnel_home'] || ''),
        secretDirectory: String(appCfg['secret_directory'] || ''),
        seatunnelConfigFile: String(appCfg['seatunnel_config_file'] || ''),
        log4jConfigFile: String(appCfg['log4j_config_file'] || ''),
        masterHazelcastConfig: String(appCfg['master_hazelcast_config'] || ''),
        workerHazelcastConfig: String(appCfg['worker_hazelcast_config'] || ''),
        jvmOptionsFile: String(appCfg['jvm_options_file'] || ''),
        masterJvmOptionsFile: String(appCfg['master_jvm_options_file'] || ''),
        workerJvmOptionsFile: String(appCfg['worker_jvm_options_file'] || ''),
      };
      const initDeadline = String(readNum(appCfg['active_deadline_seconds'], 0));
      const initRetention = String(readNum(appCfg['retention_seconds'], 86400));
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

      const initEnv = normalizeEnvironment(template.environment) || 'dev';
      setName(initName);
      setClusterCode(initCode);
      setCodeTouched(true);
      setEnvironment(initEnv);
      setDescription(initDesc);
      setHostId(template.k8s_host_id || 0);
      setNamespace(initNs);
      setImage(initImg);
      setVersion(initVer);
      setImagePullStrategy(initPullStrategy);
      setImagePullSecret(initPullSecret);
      setExtraPullSecretsText(initExtraPullSecrets);
      setImagePullPolicy(initPullPolicy);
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
      setCheckpointPvc(initCheckpointPvc);
      setCheckpointDirectory(initCheckpointDirectory);
      setEnableEventChannel(initEnableEventChannel);
      setStxCallbackUrl(initStxCallbackUrl);
      setEnableHazelcastRestV1(initEnableRestV1);
      setExposeMasterNodePort(initExposeMasterNodePort);
      setStartupTimeoutMillis(initStartupTimeoutMillis);
      setNodeScheduling(initNodeScheduling);
      setMasterLabelsText(initMasterLabelsText);
      setWorkerLabelsText(initWorkerLabelsText);
      setMasterAnnotationsText(initMasterAnnText);
      setWorkerAnnotationsText(initWorkerAnnText);
      setEnvRows(initEnvRows);
      setEnvFromConfigMap(initEnvFrom.configMap);
      setEnvFromSecret(initEnvFrom.secret);
      setExtraConfigMaps(initExtraCms);
      setSecretMountMode(initSecretMode);
      setSecretRef(initSecretRef);
      setExtraSecretDataText(initExtraSecretDataText);
      setMountOverrides(initMountOverrides);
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
        environment: initEnv,
        description: initDesc,
        namespace: initNs,
        image: initImg,
        version: initVer,
        imagePullStrategy: initPullStrategy,
        imagePullSecret: initPullSecret,
        extraPullSecretsText: initExtraPullSecrets,
        imagePullPolicy: initPullPolicy,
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
        checkpointPvc: initCheckpointPvc,
        checkpointDirectory: initCheckpointDirectory,
        enableEventChannel: initEnableEventChannel,
        stxCallbackUrl: initStxCallbackUrl,
        enableHazelcastRestV1: initEnableRestV1,
        exposeMasterNodePort: initExposeMasterNodePort,
        startupTimeoutMillis: initStartupTimeoutMillis,
        nodeScheduling: initNodeScheduling,
        masterLabelsText: initMasterLabelsText,
        workerLabelsText: initWorkerLabelsText,
        masterAnnotationsText: initMasterAnnText,
        workerAnnotationsText: initWorkerAnnText,
        env: serializeAppEnvVars(initEnvRows),
        envFromConfigMap: initEnvFrom.configMap,
        envFromSecret: initEnvFrom.secret,
        extraConfigMaps: serializeExtraConfigMaps(initExtraCms),
        secretMountMode: initSecretMode,
        secretRef: initSecretRef,
        extraSecretDataText: initExtraSecretDataText,
        mountOverrides: initMountOverrides,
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

    setName('');
    setClusterCode('');
    setCodeTouched(false);
    setEnvironment(undefined);
    setDescription('');
    setHostId(0);
    setNamespace('seatunnel');
    setImage('');
    setVersion('');
    setImagePullStrategy('auto');
    setImagePullSecret('');
    setExtraPullSecretsText('');
    setImagePullPolicy('IfNotPresent');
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
    setCheckpointPvc('');
    setCheckpointDirectory('');
    setEnableEventChannel(true);
    setStxCallbackUrl('');
    setEnableHazelcastRestV1(true);
    setExposeMasterNodePort(false);
    setStartupTimeoutMillis('120000');
    setNodeScheduling(EMPTY_APP_NODE_SCHEDULING);
    setMasterLabelsText('');
    setWorkerLabelsText('');
    setMasterAnnotationsText('');
    setWorkerAnnotationsText('');
    setEnvRows([]);
    setEnvFromConfigMap('');
    setEnvFromSecret('');
    setExtraConfigMaps([]);
    setSecretMountMode('none');
    setSecretRef('');
    setExtraSecretDataText('');
    setMountOverrides(INITIAL_APP_MOUNT_OVERRIDES);
    setActiveDeadlineSec('0');
    setRetentionSec('86400');
    setEphemeralRetentionHours('24');
    setJavaProxyPort('18080');
    setJavaProxyHeap('512m');
    setJavaProxyNodePort('');
    setJavaProxyExternalUrl('');

    initialSnapshotRef.current = JSON.stringify({
      name: '',
      clusterCode: '',
      environment: 'dev',
      description: '',
      namespace: 'seatunnel',
      image: '',
      version: '',
      imagePullStrategy: 'auto',
      imagePullSecret: '',
      extraPullSecretsText: '',
      imagePullPolicy: 'IfNotPresent',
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
      checkpointPvc: '',
      checkpointDirectory: '',
      enableEventChannel: true,
      stxCallbackUrl: '',
      enableHazelcastRestV1: true,
      exposeMasterNodePort: false,
      startupTimeoutMillis: '120000',
      nodeScheduling: EMPTY_APP_NODE_SCHEDULING,
      masterLabelsText: '',
      workerLabelsText: '',
      masterAnnotationsText: '',
      workerAnnotationsText: '',
      env: [],
      envFromConfigMap: '',
      envFromSecret: '',
      extraConfigMaps: [],
      secretMountMode: 'none',
      secretRef: '',
      extraSecretDataText: '',
      mountOverrides: INITIAL_APP_MOUNT_OVERRIDES,
      activeDeadlineSec: '0',
      retentionSec: '86400',
      ephemeralRetentionHours: '24',
      javaProxyPort: '18080',
      javaProxyHeap: '512m',
      javaProxyNodePort: '',
      javaProxyExternalUrl: '',
    });
  }, [open, template, resetHostFilter]);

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

  const refreshK8sHosts = useCallback(
    async (forceReselect = false) => {
      const res = await loadSelectableHosts();
      if (!res.success || !res.data) {
        return;
      }
      const list = (res.data.hosts || []).filter(
        (h) => h.host_type === HostType.KUBERNETES,
      );
      setK8sHosts(list);
      if (!template) {
        if (list.length === 0) {
          setHostId(0);
          return;
        }
        let nextHost = list[0];
        setHostId((prev) => {
          const existing =
            !forceReselect && prev > 0
              ? list.find((h) => h.id === prev)
              : undefined;
          if (existing) {
            nextHost = existing;
            return prev;
          }
          return list[0].id;
        });
        if (nextHost.k8s_namespace) {
          setNamespace((prev) =>
            forceReselect || !prev
              ? nextHost.k8s_namespace || 'seatunnel'
              : prev,
          );
        }
      }
    },
    [template],
  );

  useEffect(() => {
    if (!open) {
      return;
    }
    let cancelled = false;
    void loadSelectableHosts().then((res) => {
      if (cancelled || !res.success || !res.data) {
        return;
      }
      const list = (res.data.hosts || []).filter(
        (h) => h.host_type === HostType.KUBERNETES,
      );
      setK8sHosts(list);
      if (!template) {
        if (list.length === 0) {
          setHostId(0);
          return;
        }
        setHostId((prev) =>
          prev > 0 && list.some((h) => h.id === prev) ? prev : list[0].id,
        );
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

  const isSelectedLocalHost = Boolean(
    selectedHost && isLocalK8sHost(selectedHost),
  );

  useEffect(() => {
    if (!open || !isSelectedLocalHost) {
      return;
    }
    if (typeof services.host?.getLocalClusterSafe !== 'function') {
      return;
    }
    let cancelled = false;
    void services.host
      .getLocalClusterSafe()
      .then((res) => {
        if (!cancelled) {
          setLocalClusterInfo(res);
        }
      })
      .catch(() => {
        return;
      });
    return () => {
      cancelled = true;
    };
  }, [open, isSelectedLocalHost]);

  const k8sHostsRef = useRef<HostInfo[]>([]);
  useEffect(() => {
    k8sHostsRef.current = k8sHosts;
  }, [k8sHosts]);

  useEffect(() => {
    if (!open || template || exposeNodePortUserSetRef.current || !selectedHost) {
      return;
    }
    const defaultExpose = effectiveAccessMode === 'external';
    setExposeMasterNodePort(defaultExpose);
    if (!hostAutoSeededRef.current) {
      hostAutoSeededRef.current = true;
      try {
        const snap = JSON.parse(initialSnapshotRef.current || '{}');
        snap.exposeMasterNodePort = defaultExpose;
        initialSnapshotRef.current = JSON.stringify(snap);
      } catch {
      }
    }
  }, [open, template, selectedHost, effectiveAccessMode]);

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
      setPullSecrets([]);
      setAllSecrets([]);
      setPvcs([]);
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
        services.host
          .listK8sNamespaceObjects(hostId, ns, 'secrets')
          .catch(() => []),
        services.host
          .listK8sNamespaceObjects(hostId, ns, 'all_secrets')
          .catch(() => []),
        services.host
          .listK8sNamespaceObjects(hostId, ns, 'pvcs')
          .catch(() => []),
      ]).then(([sas, cms, secretsList, allSecretsList, pvcsList]) => {
        if (cancelled) {
          return;
        }
        setServiceAccounts(sas);
        setConfigMaps(cms);
        setPullSecrets(secretsList);
        setAllSecrets(allSecretsList);
        setPvcs(pvcsList);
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

  const appRbacHeredocCmd = useMemo(
    () => renderKubectlApplyHeredocCommand(appRbacYaml),
    [appRbacYaml],
  );

  const controlPlaneIdentity = useMemo(() => {
    if (isSelectedLocalHost) {
      return {
        ns:
          precheckResult?.control_plane_ns?.trim() ||
          localClusterInfo?.namespace?.trim() ||
          'stx',
        sa:
          precheckResult?.control_plane_sa?.trim() ||
          localClusterInfo?.service_account?.trim() ||
          'stx',
      };
    }
    return {
      ns:
        precheckResult?.control_plane_ns?.trim() ||
        selectedHost?.k8s_namespace?.trim() ||
        namespace.trim() ||
        'seatunnel',
      sa:
        precheckResult?.control_plane_sa?.trim() || DEFAULT_STX_MANAGER_SA,
    };
  }, [
    isSelectedLocalHost,
    localClusterInfo,
    namespace,
    precheckResult,
    selectedHost,
  ]);

  const externalControlPlaneGrantYaml = useMemo(
    () =>
      renderNamespaceGrantYAML(
        namespace || 'seatunnel',
        controlPlaneIdentity.ns,
        controlPlaneIdentity.sa,
        {
          includeDeleteRules: true,
          includeAppSubmitRules: true,
        },
      ),
    [controlPlaneIdentity.ns, controlPlaneIdentity.sa, namespace],
  );

  const externalControlPlaneGrantCmd = useMemo(
    () => renderKubectlApplyHeredocCommand(externalControlPlaneGrantYaml),
    [externalControlPlaneGrantYaml],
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
  const step2ValidationError = useMemo(() => {
    if (enableEventChannel && isLoopbackCallbackUrl(stxCallbackUrl)) {
      return t('cluster.k8s.stxCallbackUrlLoopbackError');
    }
    if (
      extraConfigMaps.some((cm) =>
        RESERVED_CONFIGMAP_ENTRIES.has(cm.entry.trim().toLowerCase()),
      )
    ) {
      return t('cluster.k8s.appExtraCmReservedError');
    }
    if (
      extraConfigMaps.some((cm) => {
        const trimmed = cm.entry.trim();
        return (
          trimmed !== '' &&
          (trimmed.length > 63 || !CONFIGMAP_ENTRY_DNS_LABEL_RE.test(trimmed))
        );
      })
    ) {
      return t('cluster.k8s.appExtraCmInvalidEntryError');
    }
    return undefined;
  }, [enableEventChannel, extraConfigMaps, stxCallbackUrl, t]);
  const submitDisabledReason = canAdvanceStep1
    ? step === 2 || isEdit
      ? step2ValidationError
      : undefined
    : t('cluster.k8s.appSubmitDisabledReason', {
        fields: missingFields.join('、'),
      });
  const canSubmit = canAdvanceStep1 && !step2ValidationError;

  const handleRunPrecheck = useCallback(async () => {
    setSaTouched(true);
    setPrecheckError(null);
    setSubmitError(null);
    setHostStaleNotice(false);
    setPrecheckStale(false);
    if (!hostId || !serviceAccount.trim()) {
      return;
    }
    setPrecheckLoading(true);
    try {
      const extCm = externalConfigMap.trim();
      const combinedPullSecrets = mergeImagePullSecrets(
        imagePullStrategy !== 'cluster_global' ? imagePullSecret : '',
        extraPullSecretsText,
      );
      const res = await services.cluster.k8sApplicationPrecheck({
        host_id: hostId,
        name: name.trim() || undefined,
        namespace: namespace.trim() || 'default',
        image: image.trim() || undefined,
        image_pull_strategy: imagePullStrategy,
        image_pull_secrets:
          combinedPullSecrets.length > 0 ? combinedPullSecrets : undefined,
        service_account: serviceAccount.trim(),
        checkpoint_pvc: checkpointPvc.trim() || undefined,
        config_source: extCm
          ? {mode: 'external_ref', configmap_name: extCm}
          : undefined,
        expose_master_node_port:
          effectiveAccessMode === 'external' ? exposeMasterNodePort : false,
        template_cluster_id: isEdit ? template?.id : undefined,
      });
      setPrecheckResult(res);
      if (res.items.some((item) => item.name === 'host_not_found')) {
        setHostStaleNotice(true);
        void refreshK8sHosts(true);
      }
      const cpFailed = res.items.some(
        (item) => CONTROL_PLANE_PRECHECK_NAMES.has(item.name) && !item.passed,
      );
      setShowControlPlaneFix(cpFailed);
      const engineFailed = res.items.some(
        (item) => ENGINE_PRECHECK_NAMES.has(item.name) && !item.passed,
      );
      if (engineFailed) {
        setShowRbacYaml(true);
      }
    } catch (err) {
      setPrecheckError((err as Error).message);
    } finally {
      setPrecheckLoading(false);
    }
  }, [
    checkpointPvc,
    effectiveAccessMode,
    exposeMasterNodePort,
    externalConfigMap,
    extraPullSecretsText,
    hostId,
    image,
    imagePullSecret,
    imagePullStrategy,
    isEdit,
    name,
    namespace,
    refreshK8sHosts,
    serviceAccount,
    template?.id,
  ]);

  const buildPayload = (): K8sAppTemplateRequest => {
    const env = serializeAppEnvVars(envRows);
    const envFrom = serializeEnvFrom(envFromConfigMap, envFromSecret);
    const serializedExtraCms = serializeExtraConfigMaps(extraConfigMaps);
    const unifiedNodeSelector = parseNodeSelectorPairs(
      nodeScheduling.node_selector_pairs,
    ).map;
    const masterNodeSelector = nodeScheduling.split_node_scheduling
      ? parseNodeSelectorPairs(nodeScheduling.master_node_selector_pairs).map
      : unifiedNodeSelector;
    const workerNodeSelector = nodeScheduling.split_node_scheduling
      ? parseNodeSelectorPairs(nodeScheduling.worker_node_selector_pairs).map
      : unifiedNodeSelector;
    const unifiedTols = normalizeTolerationSpecs(nodeScheduling.tolerations);
    const serializedMasterTols = nodeScheduling.split_node_scheduling
      ? normalizeTolerationSpecs(nodeScheduling.master_tolerations)
      : unifiedTols;
    const serializedWorkerTols = nodeScheduling.split_node_scheduling
      ? normalizeTolerationSpecs(nodeScheduling.worker_tolerations)
      : unifiedTols;
    const masterLabels = parseKeyValueLines(masterLabelsText);
    const workerLabels = parseKeyValueLines(workerLabelsText);
    const masterAnnotations = parseKeyValueLines(masterAnnotationsText);
    const workerAnnotations = parseKeyValueLines(workerAnnotationsText);
    const combinedPullSecrets = mergeImagePullSecrets(
      imagePullStrategy !== 'cluster_global' ? imagePullSecret : '',
      extraPullSecretsText,
    );
    const extraSecretData =
      secretMountMode === 'extra_secret_data'
        ? parseKeyValueLines(extraSecretDataText)
        : {};
    const eventChannelSupported =
      !version.trim() || supportsSeatunnelEventChannel(version);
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
      ...(!template || environment !== (template.environment || '')
        ? {environment}
        : {}),
      description: description.trim() || undefined,
      host_id: hostId,
      namespace: namespace.trim() || 'default',
      access_mode: effectiveAccessMode,
      image: image.trim(),
      version: version.trim() || undefined,
      image_pull_policy: imagePullPolicy || 'IfNotPresent',
      image_pull_strategy: imagePullStrategy,
      ...(combinedPullSecrets.length > 0
        ? {image_pull_secrets: combinedPullSecrets}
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
      checkpoint_pvc: checkpointPvc.trim() || undefined,
      checkpoint_directory: checkpointDirectory.trim() || undefined,
      startup_timeout_millis: Math.max(
        1000,
        Number(startupTimeoutMillis) || 120000,
      ),
      enable_event_channel: eventChannelSupported ? enableEventChannel : false,
      ...(eventChannelSupported && enableEventChannel && stxCallbackUrl.trim()
        ? {stx_callback_url: stxCallbackUrl.trim()}
        : {}),
      enable_hazelcast_rest_v1: enableHazelcastRestV1,
      expose_master_node_port:
        effectiveAccessMode === 'external' ? exposeMasterNodePort : false,
      config_source: {
        mode: resolvedConfigMode,
        configmap_name:
          resolvedConfigMode === 'external_ref' ? extCm : undefined,
      },
      ...(mountOverrides.seatunnelHome.trim()
        ? {seatunnel_home: mountOverrides.seatunnelHome.trim()}
        : {}),
      ...(mountOverrides.secretDirectory.trim()
        ? {secret_directory: mountOverrides.secretDirectory.trim()}
        : {}),
      ...(mountOverrides.seatunnelConfigFile.trim()
        ? {seatunnel_config_file: mountOverrides.seatunnelConfigFile.trim()}
        : {}),
      ...(mountOverrides.log4jConfigFile.trim()
        ? {log4j_config_file: mountOverrides.log4jConfigFile.trim()}
        : {}),
      ...(mountOverrides.masterHazelcastConfig.trim()
        ? {
            master_hazelcast_config:
              mountOverrides.masterHazelcastConfig.trim(),
          }
        : {}),
      ...(mountOverrides.workerHazelcastConfig.trim()
        ? {
            worker_hazelcast_config:
              mountOverrides.workerHazelcastConfig.trim(),
          }
        : {}),
      ...(mountOverrides.jvmOptionsFile.trim()
        ? {jvm_options_file: mountOverrides.jvmOptionsFile.trim()}
        : {}),
      ...(mountOverrides.masterJvmOptionsFile.trim()
        ? {
            master_jvm_options_file:
              mountOverrides.masterJvmOptionsFile.trim(),
          }
        : {}),
      ...(mountOverrides.workerJvmOptionsFile.trim()
        ? {
            worker_jvm_options_file:
              mountOverrides.workerJvmOptionsFile.trim(),
          }
        : {}),
      master_node_selector:
        Object.keys(masterNodeSelector).length > 0
          ? masterNodeSelector
          : undefined,
      worker_node_selector:
        Object.keys(workerNodeSelector).length > 0
          ? workerNodeSelector
          : undefined,
      master_tolerations:
        serializedMasterTols.length > 0 ? serializedMasterTols : undefined,
      worker_tolerations:
        serializedWorkerTols.length > 0 ? serializedWorkerTols : undefined,
      master_labels:
        Object.keys(masterLabels).length > 0 ? masterLabels : undefined,
      worker_labels:
        Object.keys(workerLabels).length > 0 ? workerLabels : undefined,
      master_annotations:
        Object.keys(masterAnnotations).length > 0
          ? masterAnnotations
          : undefined,
      worker_annotations:
        Object.keys(workerAnnotations).length > 0
          ? workerAnnotations
          : undefined,
      env: env.length > 0 ? env : undefined,
      env_from: envFrom.length > 0 ? envFrom : undefined,
      extra_configmaps:
        serializedExtraCms.length > 0 ? serializedExtraCms : undefined,
      ...(secretMountMode === 'secret_ref' && secretRef.trim()
        ? {secret_ref: secretRef.trim()}
        : {}),
      ...(secretMountMode === 'extra_secret_data' &&
      Object.keys(extraSecretData).length > 0
        ? {extra_secret_data: extraSecretData}
        : {}),
      active_deadline_seconds: deadlineSec > 0 ? deadlineSec : undefined,
      retention_seconds: Math.max(1, Number(retentionSec) || 86400),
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
    if (!canSubmit) {
      return;
    }
    const selectorGroups = nodeScheduling.split_node_scheduling
      ? [
          nodeScheduling.master_node_selector_pairs,
          nodeScheduling.worker_node_selector_pairs,
        ]
      : [nodeScheduling.node_selector_pairs];
    for (const pairs of selectorGroups) {
      const parsed = parseNodeSelectorPairs(pairs);
      if (parsed.invalid.length > 0) {
        setSubmitError(
          t('cluster.k8s.nodeSelectorInvalidFormat', {
            values: parsed.invalid.join(', '),
          }),
        );
        return;
      }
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

  const precheckBuckets = useMemo(() => {
    const items = precheckResult?.items || [];
    const controlPlane = items.filter((item) =>
      CONTROL_PLANE_PRECHECK_NAMES.has(item.name),
    );
    const engine = items.filter((item) => ENGINE_PRECHECK_NAMES.has(item.name));
    const general = items.filter(
      (item) =>
        !CONTROL_PLANE_PRECHECK_NAMES.has(item.name) &&
        !ENGINE_PRECHECK_NAMES.has(item.name),
    );
    const hasFatalConnectivity = general.some(
      (item) =>
        (item.name === 'host_not_found' || item.name === 'api_connectivity') &&
        !item.passed,
    );
    return {controlPlane, engine, general, hasFatalConnectivity};
  }, [precheckResult]);

  const hasControlPlaneRbacWarning = useMemo(
    () => precheckBuckets.controlPlane.some((item) => !item.passed),
    [precheckBuckets.controlPlane],
  );

  const hasEngineRbacFailure = useMemo(
    () => precheckBuckets.engine.some((item) => !item.passed),
    [precheckBuckets.engine],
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
                  !isEdit && !canAdvanceStep1 && 'opacity-45',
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
                  <EnvironmentPicker
                    value={environment}
                    disabled={isEdit && !isAdmin}
                    disabledReason={t('workbenchStudio.onlyAdminCanManageEnv')}
                    allowProduction={isAdmin}
                    onChange={setEnvironment}
                  />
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

                    <div className='space-y-2'>
                      {!isEdit ? hostFilter.control : null}
                      <div className='grid grid-cols-1 gap-3 sm:grid-cols-2 sm:items-start'>
                        <div className='min-w-0 space-y-1'>
                          <Select
                            label={t('cluster.k8s.targetHost')}
                            value={hostId ? String(hostId) : ''}
                            disabled={isEdit || k8sHosts.length === 0}
                            onValueChange={(v) => {
                              setHostId(Number(v) || 0);
                              setSubmitError(null);
                              setHostStaleNotice(false);
                              if (precheckResult) {
                                setPrecheckStale(true);
                              }
                            }}
                            placeholder={t('cluster.k8s.selectHost')}
                            empty={hostFilter.empty}
                            {...hostFilter.select(k8sHosts, hostId, (h) =>
                              h.k8s_namespace
                                ? `${h.name} (${h.k8s_namespace})`
                                : h.name,
                            )}
                          />
                          <HostEnvironmentSummary
                            hosts={selectedHost ? [selectedHost] : []}
                            environment={environment}
                            badge
                          />
                          {k8sHosts.length === 0 ? (
                            <p className='text-xs text-destructive'>
                              {t('cluster.k8s.appHostRequired')}
                            </p>
                          ) : null}
                        </div>
                        <K8sResourceCombobox
                          mode='single'
                          label={t('cluster.k8s.namespace')}
                          value={namespace}
                          disabled={isEdit}
                          onChange={(nextNs) => {
                            setNamespace(nextNs);
                            setSubmitError(null);
                            if (precheckResult) {
                              setPrecheckStale(true);
                            }
                          }}
                          options={namespaces}
                          placeholder='seatunnel'
                          inputClassName='font-mono text-xs'
                          data-testid='k8s-app-namespace-input'
                        />
                      </div>
                    </div>

                    <K8sImagePicker
                      value={image}
                      version={version}
                      autoSelectLatestTag={!isEdit}
                      fallbackVersion={recommendedVersion}
                      onChange={(next) => {
                        const nextVer = next.seatunnelVersion;
                        const derivedHttpPort =
                          !isEdit &&
                          !masterHttpPortTouchedRef.current &&
                          nextVer.trim()
                            ? supportsAppMasterHttpV2(nextVer)
                              ? '8080'
                              : '0'
                            : null;
                        const derivedEventChannel =
                          !isEdit && nextVer.trim()
                            ? supportsSeatunnelEventChannel(nextVer)
                              ? isSeatunnelVersionAtLeast(nextVer, '3.0.0')
                                ? nextEventChannelEnabled(
                                    true,
                                    enableEventChannel,
                                    eventChannelUserSetRef.current,
                                  )
                                : eventChannelUserSetRef.current
                                  ? enableEventChannel
                                  : false
                              : false
                            : null;
                        const derivedRestV1 =
                          !isEdit && !restV1UserSetRef.current && nextVer.trim()
                            ? defaultAppEnableHazelcastRestV1(nextVer)
                            : null;
                        if (!isEdit && !imageAutoSeededRef.current && !image && next.image) {
                          imageAutoSeededRef.current = true;
                          try {
                            const snap = JSON.parse(initialSnapshotRef.current || '{}');
                            snap.image = next.image;
                            snap.version = next.seatunnelVersion;
                            if (derivedHttpPort !== null) {
                              snap.masterHttpPort = derivedHttpPort;
                            }
                            if (derivedEventChannel !== null) {
                              snap.enableEventChannel = derivedEventChannel;
                            }
                            if (derivedRestV1 !== null) {
                              snap.enableHazelcastRestV1 = derivedRestV1;
                            }
                            initialSnapshotRef.current = JSON.stringify(snap);
                          } catch {
                          }
                        }
                        if (derivedHttpPort !== null) {
                          setMasterHttpPort(derivedHttpPort);
                        }
                        if (derivedEventChannel !== null) {
                          setEnableEventChannel(derivedEventChannel);
                        }
                        if (derivedRestV1 !== null) {
                          setEnableHazelcastRestV1(derivedRestV1);
                        }
                        setImage(next.image);
                        setVersion(nextVer);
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
                        <label
                          htmlFor={saFieldId}
                          className='text-sm font-medium leading-[var(--leading-body)] text-foreground'
                        >
                          {t('cluster.k8s.appServiceAccountLabel')}
                        </label>
                        <HelpBadge
                          label={t('cluster.k8s.appServiceAccountLabel')}
                          content={t('cluster.k8s.appServiceAccountHint')}
                        />
                      </div>
                      <div className='grid grid-cols-1 gap-3 sm:grid-cols-[1fr_auto] sm:items-center'>
                        <K8sResourceCombobox
                          id={saFieldId}
                          mode='single'
                          aria-label={t('cluster.k8s.appServiceAccountLabel')}
                          value={serviceAccount}
                          onChange={(val) => {
                            setSaTouched(true);
                            setServiceAccount(val);
                            setSubmitError(null);
                            if (precheckResult) {
                              setPrecheckStale(true);
                            }
                          }}
                          options={suggestedAppSAs}
                          placeholder={DEFAULT_SEATUNNEL_APP_SA}
                          inputClassName='font-mono text-xs'
                          data-testid='k8s-app-sa-input'
                        />
                        <Button
                          type='button'
                          variant='secondary'
                          size='md'
                          loading={precheckLoading}
                          disabled={!hostId || !serviceAccount.trim()}
                          onClick={() => void handleRunPrecheck()}
                          data-testid='k8s-app-precheck-btn'
                        >
                          <ShieldCheck className='size-3.5' aria-hidden />
                          {precheckResult
                            ? t('cluster.k8s.appPrecheckReRun')
                            : t('cluster.k8s.appPrecheckAction')}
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
                              setSubmitError(null);
                              if (precheckResult) {
                                setPrecheckStale(true);
                              }
                            }}
                          >
                            {sa}
                          </button>
                        ))}
                      </div>
                    ) : null}

                    {hostStaleNotice ? (
                      <Alert
                        tone='warning'
                        title={t('cluster.k8s.appPrecheckHostStaleNotice')}
                      />
                    ) : null}

                    {precheckError ? (
                      <Alert tone='danger' title={precheckError} />
                    ) : null}

                    {precheckResult ? (
                      <div
                        className='space-y-3 border-t-[0.5px] border-border/80 pt-3 text-xs'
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
                          {precheckStale ? (
                            <span
                              className='text-[11px] text-amber-600 dark:text-amber-400'
                              data-testid='k8s-app-precheck-stale'
                            >
                              {t('cluster.k8s.appPrecheckStaleHint')}
                            </span>
                          ) : null}
                        </div>

                        {precheckBuckets.general.length > 0 ? (
                          <div className='space-y-1.5 rounded-[var(--radius-control)] bg-muted/35 px-3 py-2 dark:bg-muted/25'>
                            {precheckBuckets.general.map((item) => (
                              <div
                                key={item.name}
                                className='flex items-start gap-2 leading-relaxed'
                              >
                                {!item.passed || item.level === 'error' ? (
                                  <CircleX className='mt-0.5 size-3.5 shrink-0 text-destructive' />
                                ) : item.level === 'warning' ? (
                                  <TriangleAlert className='mt-0.5 size-3.5 shrink-0 text-amber-500 dark:text-amber-400' />
                                ) : (
                                  <CircleCheck className='mt-0.5 size-3.5 shrink-0 text-emerald-600 dark:text-emerald-400' />
                                )}
                                <span className='min-w-0 flex-1 text-foreground'>
                                  {item.message}
                                </span>
                              </div>
                            ))}
                          </div>
                        ) : null}

                        {!precheckBuckets.hasFatalConnectivity ? (
                          <div className='grid grid-cols-1 gap-3 sm:grid-cols-2'>
                            <div
                              className='space-y-2 rounded-[var(--radius-control)] border-[0.5px] border-border/80 bg-muted/25 p-3'
                              data-testid='k8s-app-precheck-control-plane'
                            >
                              <div className='flex flex-wrap items-start justify-between gap-1.5'>
                                <div className='min-w-0'>
                                  <p className='font-medium text-foreground'>
                                    {t('cluster.k8s.appPrecheckControlPlaneTitle')}
                                  </p>
                                  <p className='text-[11px] text-muted-foreground'>
                                    {t('cluster.k8s.appPrecheckControlPlaneSub')}
                                  </p>
                                </div>
                                <span
                                  className='inline-flex max-w-full'
                                  data-testid='k8s-app-control-plane-identity'
                                >
                                  <NeutralChip className='max-w-full font-mono text-[11px]'>
                                    {isSelectedLocalHost
                                      ? t('cluster.k8s.appPrecheckIdentityLocal', {
                                          ns: controlPlaneIdentity.ns,
                                          sa: controlPlaneIdentity.sa,
                                        })
                                      : `${controlPlaneIdentity.ns} / ${controlPlaneIdentity.sa}`}
                                  </NeutralChip>
                                </span>
                              </div>

                              <div className='space-y-1.5 border-t-[0.5px] border-border/70 pt-2'>
                                {precheckBuckets.controlPlane.length > 0 ? (
                                  precheckBuckets.controlPlane.map((item) => (
                                    <div
                                      key={item.name}
                                      className='flex items-start gap-2 leading-relaxed'
                                    >
                                      {!item.passed || item.level === 'error' ? (
                                        <CircleX className='mt-0.5 size-3.5 shrink-0 text-destructive' />
                                      ) : item.level === 'warning' ? (
                                        <TriangleAlert className='mt-0.5 size-3.5 shrink-0 text-amber-500 dark:text-amber-400' />
                                      ) : (
                                        <CircleCheck className='mt-0.5 size-3.5 shrink-0 text-emerald-600 dark:text-emerald-400' />
                                      )}
                                      <span className='min-w-0 flex-1 text-foreground'>
                                        {item.message}
                                      </span>
                                    </div>
                                  ))
                                ) : (
                                  <div className='flex items-start gap-2 leading-relaxed'>
                                    <CircleCheck className='mt-0.5 size-3.5 shrink-0 text-emerald-600 dark:text-emerald-400' />
                                    <span className='min-w-0 flex-1 text-foreground'>
                                      {t('cluster.k8s.appPrecheckControlPlaneReady')}
                                    </span>
                                  </div>
                                )}
                              </div>

                              {hasControlPlaneRbacWarning ? (
                                <div className='border-t-[0.5px] border-border/70 pt-2'>
                                  <button
                                    type='button'
                                    className='inline-flex items-center gap-1 text-xs font-medium text-foreground hover:underline'
                                    onClick={() =>
                                      setShowControlPlaneFix((prev) => !prev)
                                    }
                                    aria-expanded={showControlPlaneFix}
                                    data-testid='k8s-app-control-plane-fix-toggle'
                                  >
                                    {showControlPlaneFix ? (
                                      <ChevronDown
                                        className='size-3.5'
                                        aria-hidden
                                      />
                                    ) : (
                                      <ChevronRight
                                        className='size-3.5'
                                        aria-hidden
                                      />
                                    )}
                                    {t('cluster.k8s.appPrecheckControlPlaneFixToggle')}
                                  </button>
                                </div>
                              ) : null}
                            </div>

                            <div
                              className='space-y-2 rounded-[var(--radius-control)] border-[0.5px] border-border/80 bg-muted/25 p-3'
                              data-testid='k8s-app-precheck-engine'
                            >
                              <div className='flex flex-wrap items-start justify-between gap-1.5'>
                                <div className='min-w-0'>
                                  <p className='font-medium text-foreground'>
                                    {t('cluster.k8s.appPrecheckEngineTitle')}
                                  </p>
                                  <p className='text-[11px] text-muted-foreground'>
                                    {t('cluster.k8s.appPrecheckEngineSub')}
                                  </p>
                                </div>
                                <span
                                  className='inline-flex max-w-full'
                                  data-testid='k8s-app-engine-identity'
                                >
                                  <NeutralChip className='max-w-full font-mono text-[11px]'>
                                    {`${namespace || 'seatunnel'} / ${serviceAccount || DEFAULT_SEATUNNEL_APP_SA}`}
                                  </NeutralChip>
                                </span>
                              </div>

                              <div className='space-y-1.5 border-t-[0.5px] border-border/70 pt-2'>
                                {precheckBuckets.engine.length > 0 ? (
                                  precheckBuckets.engine.map((item) => (
                                    <div
                                      key={item.name}
                                      className='flex items-start gap-2 leading-relaxed'
                                    >
                                      {!item.passed || item.level === 'error' ? (
                                        <CircleX className='mt-0.5 size-3.5 shrink-0 text-destructive' />
                                      ) : item.level === 'warning' ? (
                                        <TriangleAlert className='mt-0.5 size-3.5 shrink-0 text-amber-500 dark:text-amber-400' />
                                      ) : (
                                        <CircleCheck className='mt-0.5 size-3.5 shrink-0 text-emerald-600 dark:text-emerald-400' />
                                      )}
                                      <span className='min-w-0 flex-1 text-foreground'>
                                        {item.message}
                                      </span>
                                    </div>
                                  ))
                                ) : (
                                  <div className='flex items-start gap-2 leading-relaxed'>
                                    <CircleCheck className='mt-0.5 size-3.5 shrink-0 text-emerald-600 dark:text-emerald-400' />
                                    <span className='min-w-0 flex-1 text-foreground'>
                                      {t('cluster.k8s.appPrecheckEngineReady')}
                                    </span>
                                  </div>
                                )}
                              </div>

                              {hasEngineRbacFailure ? (
                                <div
                                  className='flex flex-wrap items-center justify-between gap-2 border-t-[0.5px] border-border/70 pt-2'
                                  data-testid='k8s-app-engine-fix-copy-apply'
                                >
                                  <CopyButton
                                    value={appRbacHeredocCmd}
                                    label={t('cluster.k8s.appCopyApplyHeredoc')}
                                    variant='plain'
                                    className='h-7 px-2 text-xs'
                                  />
                                </div>
                              ) : null}
                            </div>
                          </div>
                        ) : null}

                        {hasControlPlaneRbacWarning && showControlPlaneFix ? (
                          <div
                            className='space-y-2.5 rounded-[var(--radius-control)] border-[0.5px] border-border/80 bg-muted/25 p-3'
                            data-testid='k8s-app-control-plane-remediation'
                          >
                            {isSelectedLocalHost ? (
                              <LocalClusterGrantSection
                                defaultTargetNamespace={namespace || 'seatunnel'}
                                defaultIncludeDelete
                                defaultIncludeAppSubmit
                                fallbackSubjectNamespace={controlPlaneIdentity.ns}
                                fallbackSubjectServiceAccount={
                                  controlPlaneIdentity.sa
                                }
                                compact
                                showTitle={false}
                              />
                            ) : (
                              <div className='space-y-2'>
                                <div className='flex flex-wrap items-center justify-between gap-2'>
                                  <span className='font-medium text-foreground'>
                                    {t(
                                      'cluster.k8s.appPrecheckControlPlaneFixCmdLabel',
                                      {
                                        ns: controlPlaneIdentity.ns,
                                        sa: controlPlaneIdentity.sa,
                                      },
                                    )}
                                  </span>
                                  <div className='flex flex-wrap items-center gap-1'>
                                    <CopyButton
                                      value={externalControlPlaneGrantCmd}
                                      label={t('cluster.k8s.appCopyApplyHeredoc')}
                                      variant='plain'
                                      className='h-7 px-2 text-xs'
                                      data-testid='k8s-app-cp-fix-copy-apply'
                                    />
                                    <CopyButton
                                      value={externalControlPlaneGrantYaml}
                                      label={t('cluster.k8s.appCopyRbacYaml')}
                                      variant='plain'
                                      className='h-7 px-2 text-xs'
                                      data-testid='k8s-app-cp-fix-copy-yaml'
                                    />
                                    {hostId > 0 ? (
                                      <Button
                                        type='button'
                                        variant='ghost'
                                        size='sm'
                                        className='h-7 px-2 text-xs'
                                        onClick={() =>
                                          window.open(withAppBasePath(`/hosts/${hostId}`), '_blank')
                                        }
                                        data-testid='k8s-app-host-detail-link'
                                      >
                                        {t('cluster.k8s.appPrecheckHostDetailLink')}
                                        <ExternalLink
                                          className='size-3.5'
                                          aria-hidden
                                        />
                                      </Button>
                                    ) : null}
                                  </div>
                                </div>
                                <pre
                                  data-testid='k8s-app-cp-fix-yaml'
                                  className='m-0 max-h-48 overflow-auto whitespace-pre-wrap break-words rounded-[var(--radius-control)] bg-muted/50 px-3 py-2.5 font-mono text-[11px] leading-relaxed text-foreground'
                                >
                                  {externalControlPlaneGrantYaml}
                                </pre>
                              </div>
                            )}
                          </div>
                        ) : null}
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
                            <span>{t('cluster.k8s.appRbacYamlLabel')}</span>
                            <div className='flex items-center gap-1'>
                              <CopyButton
                                value={appRbacHeredocCmd}
                                label={t('cluster.k8s.appCopyApplyHeredoc')}
                                variant='plain'
                                className='h-7 px-2 text-xs'
                              />
                              <CopyButton
                                value={appRbacYaml}
                                label={t('cluster.k8s.appCopyRbacYaml')}
                                variant='plain'
                                className='h-7 px-2 text-xs'
                              />
                            </div>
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
                            onChange={(e) => {
                              masterHttpPortTouchedRef.current = true;
                              setMasterHttpPort(e.target.value);
                            }}
                            className='font-mono tabular-nums'
                            data-testid='k8s-app-master-http-port-input'
                          />
                        </div>
                        {Boolean(version.trim()) &&
                        !supportsAppMasterHttpV2(version) ? (
                          <p
                            className='text-[11px] leading-relaxed text-muted-foreground'
                            data-testid='k8s-app-master-http-31-hint'
                          >
                            {t('cluster.k8s.appMasterHttpPort31Hint')}
                          </p>
                        ) : null}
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

                  {effectiveAccessMode === 'external' ? (
                    <section
                      className='space-y-1.5 border-b-[0.5px] border-border/80 pb-4'
                      data-testid='k8s-app-expose-nodeport-section'
                    >
                      <div className='flex items-center gap-1.5'>
                        <Checkbox
                          label={t('cluster.k8s.appExposeMasterNodePortLabel')}
                          checked={exposeMasterNodePort}
                          onCheckedChange={(checked) => {
                            exposeNodePortUserSetRef.current = true;
                            setExposeMasterNodePort(checked === true);
                          }}
                          data-testid='k8s-app-expose-nodeport-toggle'
                        />
                        <HelpBadge
                          label={t('cluster.k8s.appExposeMasterNodePortLabel')}
                          content={t('cluster.k8s.appExposeMasterNodePortTooltip')}
                        />
                      </div>
                      <p className='text-[11px] leading-relaxed text-muted-foreground'>
                        {t('cluster.k8s.appExposeMasterNodePortSummary')}
                      </p>
                    </section>
                  ) : null}

                  {!version.trim() || supportsSeatunnelEventChannel(version) ? (
                    <section
                      className='space-y-2.5 border-b-[0.5px] border-border/80 pb-4'
                      data-testid='k8s-app-event-channel-section'
                    >
                      <div className='space-y-1'>
                        <Checkbox
                          label={t('cluster.k8s.eventReport')}
                          checked={enableEventChannel}
                          onCheckedChange={(checked) => {
                            eventChannelUserSetRef.current = true;
                            setEnableEventChannel(checked === true);
                          }}
                          data-testid='k8s-app-event-channel-toggle'
                        />
                        <p className='text-[11px] leading-relaxed text-muted-foreground'>
                          {t('cluster.eventChannel.purposeLine')}
                        </p>
                      </div>
                      {enableEventChannel ? (
                        <div className='space-y-1.5 rounded-md border border-border/60 bg-muted/20 p-2.5'>
                          <Input
                            label={t('cluster.k8s.stxCallbackUrl')}
                            value={stxCallbackUrl}
                            onChange={(e) => setStxCallbackUrl(e.target.value)}
                            placeholder='http://stx.stx-system.svc.cluster.local:17800'
                            className='font-mono text-xs'
                            data-testid='k8s-app-stx-callback-url'
                          />
                          {isLoopbackCallbackUrl(stxCallbackUrl) ? (
                            <p
                              className='text-[11px] text-destructive'
                              data-testid='k8s-app-stx-callback-loopback-error'
                            >
                              {t('cluster.k8s.stxCallbackUrlLoopbackError')}
                            </p>
                          ) : (
                            <p className='text-[11px] text-muted-foreground'>
                              {t('cluster.k8s.stxCallbackUrlHint')}
                            </p>
                          )}
                        </div>
                      ) : null}
                    </section>
                  ) : null}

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
                        <div className='grid grid-cols-1 gap-3 sm:grid-cols-2 sm:items-start'>
                          <Input
                            label={t('cluster.descriptionLabel')}
                            value={description}
                            onChange={(e) => setDescription(e.target.value)}
                            placeholder={t('cluster.descriptionPlaceholder')}
                          />
                          <div className='space-y-1'>
                            <K8sResourceCombobox
                              mode='single'
                              label={t('cluster.k8s.appExternalCmOptionalLabel')}
                              labelExtra={
                                <HelpPopover
                                  label={t('cluster.k8s.appExternalCmOptionalLabel')}
                                  content={t('cluster.k8s.appExternalCmDetail')}
                                  data-testid='k8s-app-external-cm-help'
                                />
                              }
                              value={externalConfigMap}
                              onChange={setExternalConfigMap}
                              options={userConfigMaps}
                              emptyOption={{
                                value: '',
                                label: t('cluster.k8s.appExternalCmAutoFallback'),
                              }}
                              placeholder={t('cluster.k8s.appExternalCmAutoFallback')}
                              inputClassName='font-mono text-xs'
                              data-testid='k8s-app-external-cm-input'
                            />
                            <p className='text-[11px] leading-relaxed text-muted-foreground'>
                              {t('cluster.k8s.appExternalCmHint')}
                            </p>
                          </div>
                        </div>

                        <K8sAppTemplateAdvancedSection
                          hostId={hostId}
                          version={version}
                          checkpointPvc={checkpointPvc}
                          onChangeCheckpointPvc={setCheckpointPvc}
                          checkpointDirectory={checkpointDirectory}
                          onChangeCheckpointDirectory={setCheckpointDirectory}
                          enableHazelcastRestV1={enableHazelcastRestV1}
                          onChangeEnableHazelcastRestV1={(checked) => {
                            restV1UserSetRef.current = true;
                            setEnableHazelcastRestV1(checked);
                          }}
                          startupTimeoutMillis={startupTimeoutMillis}
                          onChangeStartupTimeoutMillis={setStartupTimeoutMillis}
                          activeDeadlineSec={activeDeadlineSec}
                          onChangeActiveDeadlineSec={setActiveDeadlineSec}
                          retentionSec={retentionSec}
                          onChangeRetentionSec={setRetentionSec}
                          ephemeralRetentionHours={ephemeralRetentionHours}
                          onChangeEphemeralRetentionHours={setEphemeralRetentionHours}
                          imagePullPolicy={imagePullPolicy}
                          onChangeImagePullPolicy={setImagePullPolicy}
                          extraPullSecretsText={extraPullSecretsText}
                          onChangeExtraPullSecretsText={setExtraPullSecretsText}
                          nodeScheduling={nodeScheduling}
                          onChangeNodeScheduling={(patch) =>
                            setNodeScheduling((prev) => ({...prev, ...patch}))
                          }
                          masterLabelsText={masterLabelsText}
                          onChangeMasterLabelsText={setMasterLabelsText}
                          workerLabelsText={workerLabelsText}
                          onChangeWorkerLabelsText={setWorkerLabelsText}
                          masterAnnotationsText={masterAnnotationsText}
                          onChangeMasterAnnotationsText={setMasterAnnotationsText}
                          workerAnnotationsText={workerAnnotationsText}
                          onChangeWorkerAnnotationsText={setWorkerAnnotationsText}
                          envRows={envRows}
                          onChangeEnvRows={setEnvRows}
                          envFromConfigMap={envFromConfigMap}
                          onChangeEnvFromConfigMap={setEnvFromConfigMap}
                          envFromSecret={envFromSecret}
                          onChangeEnvFromSecret={setEnvFromSecret}
                          extraConfigMaps={extraConfigMaps}
                          onChangeExtraConfigMaps={setExtraConfigMaps}
                          secretMountMode={secretMountMode}
                          onChangeSecretMountMode={setSecretMountMode}
                          secretRef={secretRef}
                          onChangeSecretRef={setSecretRef}
                          extraSecretDataText={extraSecretDataText}
                          onChangeExtraSecretDataText={setExtraSecretDataText}
                          mountOverrides={mountOverrides}
                          onChangeMountOverrides={setMountOverrides}
                          configMapOptions={userConfigMaps}
                          pullSecretOptions={pullSecrets}
                          allSecretOptions={allSecrets}
                          pvcOptions={pvcs}
                        />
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
                      disabled={!canSubmit}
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
