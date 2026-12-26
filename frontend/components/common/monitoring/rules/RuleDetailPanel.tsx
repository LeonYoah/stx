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

import {useCallback, useEffect, useMemo, useState} from 'react';
import {useLocale, useTranslations} from 'next-intl';
import {ArrowLeft} from 'lucide-react';
import {AnimatedPlusIcon as Plus} from '@/components/icons/animated';
import {SeverityChip} from '../status-chips';
import {
  EnvironmentBadge,
  environmentLabelKey,
} from '@/components/common/cluster/ClusterEnvironment';
import {isProduction} from '@/components/common/sync/environment';
import {DisabledReasonTooltip} from '@/components/common/DisabledReasonTooltip';
import {useAuth} from '@/hooks/use-auth';
import {NeutralChip, TruncatedText} from '@/components/common/layout';
import {Combobox} from '@/components/arc/combobox/combobox';
import ConfirmMorph from '@/components/arc/confirm-morph/confirm-morph';
import {MultiSelect} from '@/components/arc/multi-select/multi-select';
import {NumberField} from '@/components/arc/number-field/number-field';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {Select} from '@/components/arc/select/select';
import {Switch} from '@/components/arc/switch/switch';
import {Button} from '@/components/arc/button/button';
import services from '@/lib/services';
import type {
  AlertNotificationDefaults,
  ClusterRule,
  ClusterRuleEnvironment,
  ClusterRuleEnvironmentOverride,
  ClusterRuleLayer,
  ClusterRuleLayerRequest,
  ClusterRuleNotifyMode,
  ClusterRuleOverride,
  NotificationChannel,
  NotificationRecipientUser,
} from '@/lib/services/monitoring';
import type {ClusterInfo} from '@/lib/services/cluster';
import {cn} from '@/lib/utils';
import {
  RULE_ENVIRONMENTS,
  findEnvOverride,
  formatForDuration,
  formatLayerDiffSummary,
  formatOverrideDiffSummary,
  formatThresholdValue,
  isEmptyOverrideDraft,
  thresholdUnitLabel,
} from '../monitoring-utils';
import styles from '../monitoring.module.css';
import layout from '@/components/common/layout/list-detail.module.css';
import {DirtyCloseDialog, useBeforeUnload} from '@/components/common/layout';
import {layerBody} from './RulesPanel';

const FOR_OPTIONS_SECONDS = [0, 60, 120, 300, 600, 900, 1800] as const;

interface RuleDetailPanelProps {
  rule: ClusterRule;

  contextClusterId?: number | null;

  contextEnvironment?: ClusterRuleEnvironment | null;

  clusters?: ClusterInfo[];
  isAdmin?: boolean;
  onClose: () => void;
  onSaved: (rule: ClusterRule) => void;
  onToggleEnabled: (rule: ClusterRule, on: boolean) => void;
  onConfigureNotify?: () => void;
  onSwitchToGlobal?: () => void;

  onDirtyChange?: (dirty: boolean) => void;
}

interface GlobalDraft {
  threshold: number | null;
  for_seconds: number | null;
  severity: 'warning' | 'critical' | null;
  notify_mode: ClusterRuleNotifyMode | null;
  channel_ids: number[];
  receiver_user_ids: number[];
}

function buildGlobalDraft(rule: ClusterRule): GlobalDraft {
  return {
    threshold: rule.global.threshold,
    for_seconds: rule.global.for_seconds,
    severity: (rule.global.severity as GlobalDraft['severity']) ?? rule.severity,
    notify_mode:
      rule.global.notify_mode === 'none'
        ? 'default'
        : (rule.global.notify_mode ?? 'default'),
    channel_ids: rule.global.channel_ids ?? [],
    receiver_user_ids: rule.global.receiver_user_ids ?? [],
  };
}

function buildOverrideDraft(
  ov: (ClusterRuleLayer & {environment?: ClusterRuleEnvironment}) | null,
): ClusterRuleLayerRequest {
  if (!ov) {
    return {
      enabled: null,
      threshold: null,
      for_seconds: null,
      severity: null,
      notify_mode: null,
      channel_ids: null,
      receiver_user_ids: null,
    };
  }
  return {
    enabled: ov.enabled,
    threshold: ov.threshold,
    for_seconds: ov.for_seconds,
    severity: (ov.severity as ClusterRuleLayerRequest['severity']) ?? null,
    notify_mode:
      ov.notify_mode === 'none'
        ? null
        : ((ov.notify_mode as ClusterRuleLayerRequest['notify_mode']) ?? null),
    channel_ids: ov.channel_ids?.length ? ov.channel_ids : null,
    receiver_user_ids: ov.receiver_user_ids?.length
      ? ov.receiver_user_ids
      : null,
  };
}

export function RuleDetailPanel({
  rule,
  contextClusterId = null,
  contextEnvironment = null,
  clusters: propClusters,
  isAdmin: isAdminProp,
  onClose,
  onSaved,
  onToggleEnabled,
  onConfigureNotify,
  onSwitchToGlobal,
  onDirtyChange,
}: RuleDetailPanelProps) {
  const t = useTranslations('monitoring');
  const tStudio = useTranslations('workbenchStudio');
  const locale = useLocale();
  const {user} = useAuth();
  const isAdmin = isAdminProp ?? Boolean(user?.is_admin);
  const globalLockReason = isAdmin ? undefined : t('adminOnlyGlobalRule');

  const [draft, setDraft] = useState<GlobalDraft>(() => buildGlobalDraft(rule));
  const [saving, setSaving] = useState(false);
  const [saved, setSaved] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const [snapshot, setSnapshot] = useState(() => JSON.stringify(draft));
  const [channels, setChannels] = useState<NotificationChannel[]>([]);
  const [users, setUsers] = useState<NotificationRecipientUser[]>([]);
  const [fetchedClusters, setFetchedClusters] = useState<ClusterInfo[]>([]);
  const [defaults, setDefaults] = useState<AlertNotificationDefaults | null>(null);
  const [addingCluster, setAddingCluster] = useState(false);
  const [addingEnv, setAddingEnv] = useState(false);

  const [subviewClusterId, setSubviewClusterId] = useState<number | null>(null);
  const [subviewEnv, setSubviewEnv] = useState<ClusterRuleEnvironment | null>(
    null,
  );
  const [overrideDirty, setOverrideDirty] = useState(false);
  const [confirmBackOpen, setConfirmBackOpen] = useState(false);

  const clusters = propClusters ?? fetchedClusters;
  const activeEnv = contextEnvironment ?? subviewEnv;
  const activeOverrideClusterId =
    activeEnv != null ? null : (contextClusterId ?? subviewClusterId);
  const envDisplayName = useCallback(
    (env: ClusterRuleEnvironment) => tStudio(environmentLabelKey(env)),
    [tStudio],
  );

  useEffect(() => {
    Promise.all([
      services.monitoring.listNotificationChannels().catch(() => ({channels: []})),
      services.monitoring.listNotifiableUsers().catch(() => ({users: []})),
      services.monitoring.getAlertNotificationDefaults().catch(() => null),
      propClusters
        ? Promise.resolve(null)
        :

          services.cluster.getClusters({current: 1, size: 100}).catch(() => null),
    ]).then(([ch, us, def, cl]) => {
      setChannels(ch.channels ?? []);
      setUsers(us.users ?? []);
      setDefaults(def);
      if (cl) {
        setFetchedClusters((cl?.clusters ?? []) as ClusterInfo[]);
      }
    });
  }, [propClusters]);

  const severity = draft.severity ?? rule.severity;
  const notifyMode = draft.notify_mode ?? 'default';

  const enabledChannels = useMemo(
    () => channels.filter((c) => c.enabled),
    [channels],
  );
  const customMissingChannel =
    severity === 'critical' &&
    notifyMode === 'custom' &&
    draft.channel_ids.filter((id) => enabledChannels.some((c) => c.id === id))
      .length === 0 &&
    draft.receiver_user_ids.length === 0;
  const saveDisabled = saving || customMissingChannel || !isAdmin;
  const saveDisabledReason =
    globalLockReason ??
    (customMissingChannel ? t('notifyMissingForCritical') : undefined);

  const channelOptions = useMemo(
    () => channels.map((c) => ({value: String(c.id), label: c.name})),
    [channels],
  );
  const userOptions = useMemo(
    () => users.map((u) => ({value: String(u.id), label: u.nickname || u.username})),
    [users],
  );

  const globalDirty = JSON.stringify(draft) !== snapshot;
  const dirty =
    activeEnv != null || activeOverrideClusterId != null
      ? overrideDirty
      : globalDirty;
  useEffect(() => {
    onDirtyChange?.(dirty);
  }, [dirty, onDirtyChange]);
  useBeforeUnload(dirty);

  const defaultsTargets = useMemo(() => {
    if (!defaults?.configured) {
      return null;
    }
    const names = [
      ...(defaults.channel_ids ?? []).map(
        (id) => channels.find((c) => c.id === id)?.name,
      ),
      ...(defaults.receiver_user_ids ?? []).map(
        (id) =>
          users.find((u) => u.id === id)?.nickname ??
          users.find((u) => u.id === id)?.username,
      ),
    ].filter(Boolean);
    return names.length ? names.join('、') : null;
  }, [defaults, channels, users]);

  const saveGlobal = async () => {
    if (!isAdmin) {
      return;
    }
    setSaving(true);
    setError(null);
    try {
      const updated = await services.monitoring.updateClusterRule(
        rule.key,
        layerBody(rule.global, {
          threshold: draft.threshold,
          for_seconds: draft.for_seconds,
          severity: draft.severity,
          notify_mode: draft.notify_mode,
          channel_ids: draft.channel_ids.length ? draft.channel_ids : null,
          receiver_user_ids: draft.receiver_user_ids.length
            ? draft.receiver_user_ids
            : null,
        }),
      );
      onSaved(updated);
      setSnapshot(JSON.stringify(draft));
      setSaved(true);
      setTimeout(() => setSaved(false), 1600);
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setSaving(false);
    }
  };

  const restoreDefault = async () => {
    if (!isAdmin) {
      return;
    }
    await services.monitoring.deleteClusterRule(rule.key);
    const fresh = await services.monitoring.getClusterRule(rule.key);
    onSaved(fresh);
    onClose();
  };

  const saveEnvOverride = async (
    env: ClusterRuleEnvironment,
    layer: ClusterRuleLayerRequest,
  ) => {
    const updated =
      await services.monitoring.updateClusterRuleEnvironmentOverride(
        rule.key,
        env,
        layer,
      );
    onSaved(updated);
  };

  const deleteEnvOverride = async (env: ClusterRuleEnvironment) => {
    await services.monitoring.deleteClusterRuleEnvironmentOverride(
      rule.key,
      env,
    );
    const fresh = await services.monitoring.getClusterRule(rule.key);
    onSaved(fresh);
    if (contextEnvironment == null) {
      setSubviewEnv(null);
      setOverrideDirty(false);
    }
  };

  const saveOverride = async (
    clusterId: number,
    layer: ClusterRuleLayerRequest,
  ) => {
    const updated = await services.monitoring.updateClusterRuleOverride(
      rule.key,
      clusterId,
      layer,
    );
    onSaved(updated);
  };

  const deleteOverride = async (clusterId: number) => {
    await services.monitoring.deleteClusterRuleOverride(rule.key, clusterId);
    const fresh = await services.monitoring.getClusterRule(rule.key);
    onSaved(fresh);
    if (contextClusterId == null) {
      setSubviewClusterId(null);
      setOverrideDirty(false);
    }
  };

  const requestBackToGlobal = useCallback(() => {
    if (overrideDirty) {
      setConfirmBackOpen(true);
      return;
    }
    setSubviewClusterId(null);
    setSubviewEnv(null);
    setOverrideDirty(false);
  }, [overrideDirty]);

  const forOptions = useMemo(
    () =>
      FOR_OPTIONS_SECONDS.filter(
        (sec) => !rule.for_editable || sec > 0 || sec === rule.for_seconds,
      ),
    [rule.for_editable, rule.for_seconds],
  );

  const envOverrides = useMemo(() => {
    const list = rule.environment_overrides ?? [];
    return [...list].sort(
      (a, b) =>
        RULE_ENVIRONMENTS.indexOf(a.environment) -
        RULE_ENVIRONMENTS.indexOf(b.environment),
    );
  }, [rule.environment_overrides]);
  const overriddenEnvs = new Set(envOverrides.map((o) => o.environment));
  const addableEnvs = RULE_ENVIRONMENTS.filter((e) => !overriddenEnvs.has(e));
  const canAddAnyEnv = addableEnvs.some((e) => isAdmin || e !== 'prod');

  const overriddenClusterIds = new Set(rule.overrides.map((o) => o.cluster_id));
  const addableClusters = clusters.filter(
    (c) => !overriddenClusterIds.has(c.id),
  );
  const canAddAnyCluster = addableClusters.some(
    (c) => isAdmin || !isProduction({environment: c.environment}),
  );

  if (activeEnv != null) {
    const existingEnvOverride =
      envOverrides.find((o) => o.environment === activeEnv) ?? null;
    const envName = envDisplayName(activeEnv);
    const effSeverity = existingEnvOverride?.effective.severity ?? rule.severity;
    const envLockReason =
      !isAdmin && activeEnv === 'prod' ? t('adminOnlyProdEnvRule') : undefined;

    return (
      <div data-testid='rule-detail-panel' className={layout.detailCol}>
        <div className={styles.metaBand}>
          <SeverityChip
            severity={effSeverity}
            label={
              effSeverity === 'critical'
                ? t('severityCritical')
                : t('severityWarning')
            }
          />
          <span className={cn(layout.sub, styles.mono)}>{rule.key}</span>
          <div className={cn(styles.clusterInline, 'ml-auto')}>
            <NeutralChip>{t('layerEnv')}</NeutralChip>
            <EnvironmentBadge environment={activeEnv} className='shrink-0' />
          </div>
        </div>

        {contextEnvironment == null ? (
          <div className={styles.subviewBar}>
            <button
              type='button'
              className={styles.subviewBack}
              onClick={requestBackToGlobal}
            >
              <ArrowLeft className='size-3.5' aria-hidden />
              {t('backToGlobal')}
            </button>
            <span className={layout.xsText}>
              {t('envOverrideSubtitle', {env: envName})}
            </span>
          </div>
        ) : onSwitchToGlobal ? (
          <div className={styles.subviewBar}>
            <span className={cn(layout.xsText, layout.muted)}>
              {t('envOverrideSubtitle', {env: envName})}
            </span>
            <button
              type='button'
              className={styles.subviewBack}
              onClick={onSwitchToGlobal}
            >
              {t('switchToGlobalView')}
            </button>
          </div>
        ) : null}

        <LayerOverrideSubview
          key={`${rule.key}-env-${activeEnv}`}
          rule={rule}
          mode='env'
          targetName={envName}
          override={existingEnvOverride}
          parentEnvOverride={null}
          parentEnvName={null}
          lockReason={envLockReason}
          channels={channels}
          users={users}
          defaults={defaults}
          defaultsTargets={defaultsTargets}
          forOptions={forOptions}
          onSave={(layer) => saveEnvOverride(activeEnv, layer)}
          onDelete={
            existingEnvOverride ? () => deleteEnvOverride(activeEnv) : undefined
          }
          onDirtyChange={setOverrideDirty}
          onConfigureNotify={onConfigureNotify}
        />

        <DirtyCloseDialog
          open={confirmBackOpen}
          onDiscard={() => {
            setConfirmBackOpen(false);
            setSubviewEnv(null);
            setSubviewClusterId(null);
            setOverrideDirty(false);
          }}
          onKeepEditing={() => setConfirmBackOpen(false)}
        />
      </div>
    );
  }

  if (activeOverrideClusterId != null) {
    const existingOverride =
      rule.overrides.find((o) => o.cluster_id === activeOverrideClusterId) ??
      null;
    const matchedCluster = clusters.find(
      (c) => c.id === activeOverrideClusterId,
    );
    const clusterName =
      existingOverride?.cluster_name ||
      matchedCluster?.name ||
      `#${activeOverrideClusterId}`;
    const clusterEnv =
      existingOverride?.cluster_environment || matchedCluster?.environment || '';
    const parentEnvOverride = findEnvOverride(rule, clusterEnv);
    const parentEnvName = parentEnvOverride
      ? envDisplayName(parentEnvOverride.environment)
      : null;
    const clusterLockReason =
      !isAdmin && isProduction({environment: clusterEnv})
        ? t('adminOnlyProdClusterRule')
        : undefined;
    const effSeverity =
      existingOverride?.effective.severity ??
      parentEnvOverride?.effective.severity ??
      rule.severity;

    return (
      <div data-testid='rule-detail-panel' className={layout.detailCol}>
        <div className={styles.metaBand}>
          <SeverityChip
            severity={effSeverity}
            label={
              effSeverity === 'critical'
                ? t('severityCritical')
                : t('severityWarning')
            }
          />
          <span className={cn(layout.sub, styles.mono)}>{rule.key}</span>
          <div className={cn(styles.clusterInline, 'ml-auto')}>
            <NeutralChip>{t('layerCluster')}</NeutralChip>
            <EnvironmentBadge environment={clusterEnv} className='shrink-0' />
            <NeutralChip>{clusterName}</NeutralChip>
          </div>
        </div>

        {contextClusterId == null ? (
          <div className={styles.subviewBar}>
            <button
              type='button'
              className={styles.subviewBack}
              onClick={requestBackToGlobal}
            >
              <ArrowLeft className='size-3.5' aria-hidden />
              {t('backToGlobal')}
            </button>
            <span className={layout.xsText}>
              {t('exceptionFor', {cluster: clusterName})}
            </span>
          </div>
        ) : onSwitchToGlobal ? (
          <div className={styles.subviewBar}>
            <span className={cn(layout.xsText, layout.muted)}>
              {t('exceptionFor', {cluster: clusterName})}
            </span>
            <button
              type='button'
              className={styles.subviewBack}
              onClick={onSwitchToGlobal}
            >
              {t('switchToGlobalView')}
            </button>
          </div>
        ) : null}

        <LayerOverrideSubview
          key={`${rule.key}-${activeOverrideClusterId}`}
          rule={rule}
          mode='cluster'
          targetName={clusterName}
          override={existingOverride}
          parentEnvOverride={parentEnvOverride}
          parentEnvName={parentEnvName}
          lockReason={clusterLockReason}
          channels={channels}
          users={users}
          defaults={defaults}
          defaultsTargets={defaultsTargets}
          forOptions={forOptions}
          onSave={(layer) => saveOverride(activeOverrideClusterId, layer)}
          onDelete={
            existingOverride
              ? () => deleteOverride(activeOverrideClusterId)
              : undefined
          }
          onDirtyChange={setOverrideDirty}
          onConfigureNotify={onConfigureNotify}
        />

        <DirtyCloseDialog
          open={confirmBackOpen}
          onDiscard={() => {
            setConfirmBackOpen(false);
            setSubviewClusterId(null);
            setSubviewEnv(null);
            setOverrideDirty(false);
          }}
          onKeepEditing={() => setConfirmBackOpen(false)}
        />
      </div>
    );
  }

  return (
    <div data-testid='rule-detail-panel' className={layout.detailCol}>

      <div className={styles.metaBand}>
        <SeverityChip
          severity={severity}
          label={
            severity === 'critical'
              ? t('severityCritical')
              : t('severityWarning')
          }
        />
        <span className={cn(layout.sub, styles.mono)}>{rule.key}</span>
        <NeutralChip className='ml-auto'>{t('layerGlobal')}</NeutralChip>
      </div>

      <div className={layout.detailScroll}>
        <p className={styles.descText}>
          {locale === 'en'
            ? rule.description_en || rule.description
            : rule.description}
        </p>

        <div className={styles.groupInner}>
          <div className={styles.groupRow}>
            <div className={styles.rowLabel}>
              <span className={styles.rowLabelText}>{t('fieldEnabled')}</span>
            </div>
            {globalLockReason ? (
              <DisabledReasonTooltip reason={globalLockReason}>
                <span className='inline-flex' tabIndex={0}>
                  <Switch
                    checked={rule.enabled}
                    disabled
                    aria-label={t('fieldEnabled')}
                  />
                </span>
              </DisabledReasonTooltip>
            ) : (
              <Switch
                checked={rule.enabled}
                onCheckedChange={(on) => void onToggleEnabled(rule, on)}
                aria-label={t('fieldEnabled')}
              />
            )}
          </div>

          <div className={cn(styles.groupRow, styles.groupRowStack)}>
            <div
              className={
                rule.threshold
                  ? styles.fieldRow
                  : cn(styles.fieldRow, 'grid-cols-1 sm:grid-cols-2')
              }
            >
              {rule.threshold ? (
                rule.threshold.value == null && draft.threshold == null ? (
                  <div className={layout.field}>
                    <span className={layout.fieldLabel}>
                      {t('fieldThreshold')}
                    </span>
                    <span className={styles.fieldDesc}>
                      {t('thresholdDeployedHint')}{' '}
                      <button
                        type='button'
                        disabled={!isAdmin}
                        className={cn(styles.linkBtn, 'disabled:opacity-50')}
                        onClick={() =>
                          setDraft((d) => ({
                            ...d,
                            threshold: rule.threshold?.min ?? 1,
                          }))
                        }
                      >
                        {t('thresholdSetFixed')}
                      </button>
                    </span>
                  </div>
                ) : (
                  <div className={layout.field}>
                    <NumberField
                      label={t('fieldThreshold')}
                      disabled={!isAdmin}
                      value={
                        draft.threshold ?? rule.threshold.value ?? undefined
                      }
                      onValueChange={(v) =>
                        setDraft((d) => ({...d, threshold: v}))
                      }
                      min={rule.threshold.min}
                      max={rule.threshold.max}
                      prefix={rule.threshold.operator}
                      suffix={
                        thresholdUnitLabel(rule.threshold.unit, t) || undefined
                      }
                    />
                    <span className={styles.fieldDesc}>
                      {t('thresholdRange', {
                        min: rule.threshold.min,
                        max: rule.threshold.max,
                      })}
                    </span>
                  </div>
                )
              ) : null}
              <div className={layout.field}>
                <Select
                  label={t('fieldFor')}
                  value={String(draft.for_seconds ?? rule.for_seconds)}
                  onValueChange={(v) =>
                    setDraft((d) => ({...d, for_seconds: Number(v)}))
                  }
                  disabled={!rule.for_editable || !isAdmin}
                  options={forOptions.map((sec) => ({
                    value: String(sec),
                    label:
                      sec === 0
                        ? t('realtime')
                        : t('durationMinutes', {minutes: sec / 60}),
                  }))}
                />
              </div>
            </div>
          </div>

          <div className={cn(styles.groupRow, styles.groupRowStack)}>
            <span className={layout.fieldLabel}>{t('fieldSeverity')}</span>
            <div>
                <SegmentedControl
                  label={t('fieldSeverity')}
                  disabled={!isAdmin}
                  value={severity}
                  onValueChange={(v) => {
                    if (!isAdmin) {
                      return;
                    }
                    setDraft((d) => ({
                      ...d,
                      severity: v as GlobalDraft['severity'],
                    }));
                  }}
                  options={[
                    {
                      value: 'warning',
                      label: t('severityWarning'),
                    },
                    {
                      value: 'critical',
                      label: t('severityCritical'),
                    },
                  ]}
                />
            </div>
            <span className={styles.fieldDesc}>
              {severity === 'critical'
                ? t('severityCriticalDesc')
                : t('severityWarningDesc')}
            </span>
          </div>

          {severity === 'critical' ? (
            <>
              <div className={cn(styles.groupRow, styles.groupRowStack)}>
                <span className={layout.fieldLabel}>{t('fieldNotify')}</span>
                <div>
                  <SegmentedControl
                    label={t('fieldNotify')}
                    disabled={!isAdmin}
                    value={notifyMode}
                    onValueChange={(v) => {
                      if (!isAdmin) {
                        return;
                      }
                      setDraft((d) => ({
                        ...d,
                        notify_mode: v as ClusterRuleNotifyMode,
                      }));
                    }}
                    options={[
                      {
                        value: 'default',
                        label: t('notifyDefault'),
                      },
                      {
                        value: 'custom',
                        label: t('notifyCustom'),
                      },
                    ]}
                  />
                </div>
                <span className={styles.fieldDesc}>
                  {notifyMode === 'custom'
                    ? t('notifyCustomDesc')
                    : defaultsTargets
                      ? t('notifyDefaultSummary', {targets: defaultsTargets})
                      : defaults?.configured
                        ? t('notifyDefaultDesc')
                        : t('notifyDefaultUnset')}
                  {notifyMode === 'default' &&
                  !defaults?.configured &&
                  onConfigureNotify ? (
                    <>
                      {' '}
                      <button
                        type='button'
                        className={styles.linkBtn}
                        onClick={onConfigureNotify}
                      >
                        {t('goConfigureNotify')}
                      </button>
                    </>
                  ) : null}
                </span>
              </div>
              {notifyMode === 'custom' ? (
                <div className={cn(styles.groupRow, styles.groupRowStack)}>
                  <MultiSelect
                    label={t('notifyChannels')}
                    disabled={!isAdmin}
                    options={channelOptions}
                    value={draft.channel_ids.map(String)}
                    onValueChange={(v) =>
                      setDraft((d) => ({...d, channel_ids: v.map(Number)}))
                    }
                    placeholder={t('notifyChannelsPlaceholder')}
                    emptyMessage={t('selectEmpty')}
                    searchPlaceholder={t('selectSearchPlaceholder')}
                    noMatchMessage={t('comboboxEmpty')}
                  />
                  <MultiSelect
                    label={t('notifyReceivers')}
                    disabled={!isAdmin}
                    options={userOptions}
                    value={draft.receiver_user_ids.map(String)}
                    onValueChange={(v) =>
                      setDraft((d) => ({
                        ...d,
                        receiver_user_ids: v.map(Number),
                      }))
                    }
                    placeholder={t('notifyReceiversPlaceholder')}
                    emptyMessage={t('selectEmpty')}
                    searchPlaceholder={t('selectSearchPlaceholder')}
                    noMatchMessage={t('comboboxEmpty')}
                  />
                  {customMissingChannel ? (
                    <p className={cn(styles.rowHint, layout.dangerText)}>
                      {t('notifyMissingForCritical')}
                      {onConfigureNotify ? (
                        <>
                          {' '}
                          <button
                            type='button'
                            className={styles.linkBtn}
                            onClick={onConfigureNotify}
                          >
                            {t('goConfigureNotify')}
                          </button>
                        </>
                      ) : null}
                    </p>
                  ) : null}
                </div>
              ) : null}
            </>
          ) : null}
        </div>

        <div className={layout.sectionStack} style={{gap: 8}}>
          <div className={styles.sectionHead}>
            <span className={layout.sectionTitle}>{t('envOverrideTitle')}</span>
            {addableEnvs.length === 0 ? (
              <Button type='button' variant='ghost' size='sm' disabled>
                <Plus className='size-3.5' aria-hidden />
                {t('envOverrideAdd')}
              </Button>
            ) : !canAddAnyEnv ? (
              <DisabledReasonTooltip reason={t('adminOnlyProdEnvRule')}>
                <span className='inline-flex' tabIndex={0}>
                  <Button type='button' variant='ghost' size='sm' disabled>
                    <Plus className='size-3.5' aria-hidden />
                    {t('envOverrideAdd')}
                  </Button>
                </span>
              </DisabledReasonTooltip>
            ) : (
              <Button
                type='button'
                variant='ghost'
                size='sm'
                onClick={() => setAddingEnv((open) => !open)}
              >
                <Plus className='size-3.5' aria-hidden />
                {t('envOverrideAdd')}
              </Button>
            )}
          </div>
          {addingEnv ? (
            <Select
              label={t('envFilter')}
              placeholder={t('envFilter')}
              value=''
              options={addableEnvs.map((env) => ({
                value: env,
                label: envDisplayName(env),
                disabled: !isAdmin && env === 'prod',
              }))}
              onValueChange={(v) => {
                if (RULE_ENVIRONMENTS.includes(v as ClusterRuleEnvironment)) {
                  setAddingEnv(false);
                  setOverrideDirty(false);
                  setSubviewEnv(v as ClusterRuleEnvironment);
                }
              }}
            />
          ) : null}
          {envOverrides.length > 0 ? (
            <div>
              {envOverrides.map((ov) => {
                const envName = envDisplayName(ov.environment);
                const rowLockReason =
                  !isAdmin && ov.environment === 'prod'
                    ? t('adminOnlyProdEnvRule')
                    : undefined;
                return (
                  <div
                    key={ov.environment}
                    data-testid={`env-override-row-${ov.environment}`}
                    className={styles.overrideRow}
                  >
                    <div className={styles.overrideMeta}>
                      <span className={styles.clusterInline}>
                        <EnvironmentBadge
                          environment={ov.environment}
                          className='shrink-0'
                        />
                        <span className={styles.overrideTitle}>{envName}</span>
                      </span>
                      <span className={styles.overrideDiff}>
                        {formatLayerDiffSummary(rule, ov, channels, t)}
                      </span>
                    </div>
                    <div className={styles.overrideActions}>
                      <Button
                        type='button'
                        variant='ghost'
                        size='sm'
                        onClick={() => {
                          setAddingEnv(false);
                          setOverrideDirty(false);
                          setSubviewEnv(ov.environment);
                        }}
                      >
                        {t('overrideEdit')}
                      </Button>
                      {rowLockReason ? (
                        <DisabledReasonTooltip reason={rowLockReason}>
                          <span className='inline-flex' tabIndex={0}>
                            <Button
                              type='button'
                              variant='ghost'
                              size='sm'
                              disabled
                              data-testid={`env-override-delete-${ov.environment}`}
                            >
                              {t('deleteException')}
                            </Button>
                          </span>
                        </DisabledReasonTooltip>
                      ) : (
                        <ConfirmMorph
                          label={t('deleteException')}
                          prompt={t('envOverrideDeletePrompt', {env: envName})}
                          confirmLabel={t('deleteConfirm')}
                          cancelLabel={t('deleteCancel')}
                          pendingLabel={t('saving')}
                          onConfirm={() => deleteEnvOverride(ov.environment)}
                        />
                      )}
                    </div>
                  </div>
                );
              })}
            </div>
          ) : (
            <p className={styles.hintBox}>{t('envOverrideEmpty')}</p>
          )}
        </div>

        <div className={layout.sectionStack} style={{gap: 8}}>
          <div className={styles.sectionHead}>
            <span className={layout.sectionTitle}>{t('detailExceptions')}</span>
            {addableClusters.length === 0 ? (
              <Button type='button' variant='ghost' size='sm' disabled>
                <Plus className='size-3.5' aria-hidden />
                {t('detailAddException')}
              </Button>
            ) : !canAddAnyCluster ? (
              <DisabledReasonTooltip reason={t('adminOnlyProdClusterRule')}>
                <span className='inline-flex' tabIndex={0}>
                  <Button type='button' variant='ghost' size='sm' disabled>
                    <Plus className='size-3.5' aria-hidden />
                    {t('detailAddException')}
                  </Button>
                </span>
              </DisabledReasonTooltip>
            ) : (
              <Button
                type='button'
                variant='ghost'
                size='sm'
                onClick={() => setAddingCluster((open) => !open)}
              >
                <Plus className='size-3.5' aria-hidden />
                {t('detailAddException')}
              </Button>
            )}
          </div>
          {addingCluster ? (
            <Combobox
              label={t('colCluster')}
              options={addableClusters.map((c) => ({
                value: String(c.id),
                label: c.name,
                disabled: !isAdmin && isProduction({environment: c.environment}),
              }))}
              onValueChange={(v) => {
                const id = Number(v);
                if (id) {
                  setAddingCluster(false);
                  setOverrideDirty(false);
                  setSubviewClusterId(id);
                }
              }}
              placeholder={t('searchPlaceholder')}
              emptyMessage={t('comboboxEmpty')}
            />
          ) : null}
          {rule.overrides.length > 0 ? (
            <div>
              {rule.overrides.map((ov) => {
                const ovEnv =
                  ov.cluster_environment ||
                  clusters.find((c) => c.id === ov.cluster_id)?.environment ||
                  '';
                const rowLockReason =
                  !isAdmin && isProduction({environment: ovEnv})
                    ? t('adminOnlyProdClusterRule')
                    : undefined;
                return (
                  <div
                    key={ov.cluster_id}
                    data-testid={`override-row-${ov.cluster_id}`}
                    className={styles.overrideRow}
                  >
                    <div className={styles.overrideMeta}>
                      <span className={styles.clusterInline}>
                        <EnvironmentBadge
                          environment={ovEnv}
                          className='shrink-0'
                        />
                        <span className={styles.overrideTitle}>
                          {ov.cluster_name || `#${ov.cluster_id}`}
                        </span>
                      </span>
                      <span className={styles.overrideDiff}>
                        {formatOverrideDiffSummary(rule, ov, channels, t)}
                      </span>
                    </div>
                    <div className={styles.overrideActions}>
                      <Button
                        type='button'
                        variant='ghost'
                        size='sm'
                        onClick={() => {
                          setAddingCluster(false);
                          setOverrideDirty(false);
                          setSubviewClusterId(ov.cluster_id);
                        }}
                      >
                        {t('overrideEdit')}
                      </Button>
                      {rowLockReason ? (
                        <DisabledReasonTooltip reason={rowLockReason}>
                          <span className='inline-flex' tabIndex={0}>
                            <Button
                              type='button'
                              variant='ghost'
                              size='sm'
                              disabled
                              data-testid={`override-delete-${ov.cluster_id}`}
                            >
                              {t('deleteException')}
                            </Button>
                          </span>
                        </DisabledReasonTooltip>
                      ) : (
                        <ConfirmMorph
                          label={t('deleteException')}
                          prompt={t('deleteExceptionPrompt', {
                            name: ov.cluster_name || `#${ov.cluster_id}`,
                          })}
                          confirmLabel={t('deleteConfirm')}
                          cancelLabel={t('deleteCancel')}
                          pendingLabel={t('saving')}
                          onConfirm={() => deleteOverride(ov.cluster_id)}
                        />
                      )}
                    </div>
                  </div>
                );
              })}
            </div>
          ) : (
            <p className={styles.hintBox}>{t('exceptionsEmpty')}</p>
          )}
        </div>
      </div>

      <div className={layout.detailFoot}>
        <DisabledReasonTooltip
          reason={saveDisabled ? saveDisabledReason : undefined}
        >
          <span
            className='inline-flex'
            tabIndex={saveDisabled && saveDisabledReason ? 0 : undefined}
          >
            <Button
              type='button'
              size='sm'
              loading={saving}
              disabled={saveDisabled}
              data-testid='rule-global-save'
              onClick={() => void saveGlobal()}
            >
              {t('save')}
            </Button>
          </span>
        </DisabledReasonTooltip>
        {saving ? (
          <span className={cn(layout.xsText, layout.muted)}>{t('saving')}</span>
        ) : null}
        {!saving && saved ? (
          <span className={cn(layout.xsText, layout.muted)}>{t('saved')}</span>
        ) : null}
        {error ? (
          <TruncatedText
            text={error}
            className={cn(layout.xsText, layout.dangerText, 'min-w-0')}
          />
        ) : null}
        <span className={layout.detailFootGrow} />
        {globalLockReason ? (
          <DisabledReasonTooltip reason={globalLockReason}>
            <span className='inline-flex' tabIndex={0}>
              <Button
                type='button'
                variant='ghost'
                size='sm'
                disabled
                data-testid='rule-global-reset'
              >
                {t('restoreDefault')}
              </Button>
            </span>
          </DisabledReasonTooltip>
        ) : (
          <ConfirmMorph
            label={t('restoreDefault')}
            prompt={t('restoreDefaultConfirm')}
            confirmLabel={t('restoreDefault')}
            cancelLabel={t('deleteCancel')}
            pendingLabel={t('saving')}
            tone='neutral'
            onConfirm={restoreDefault}
          />
        )}
      </div>
    </div>
  );
}

function LayerOverrideSubview({
  rule,
  mode,
  targetName,
  override,
  parentEnvOverride,
  parentEnvName,
  lockReason,
  channels,
  users,
  defaults,
  defaultsTargets,
  forOptions,
  onSave,
  onDelete,
  onDirtyChange,
  onConfigureNotify,
}: {
  rule: ClusterRule;
  mode: 'env' | 'cluster';
  targetName: string;
  override:
    | ClusterRuleOverride
    | ClusterRuleEnvironmentOverride
    | null;
  parentEnvOverride: ClusterRuleEnvironmentOverride | null;
  parentEnvName: string | null;
  lockReason?: string;
  channels: NotificationChannel[];
  users: NotificationRecipientUser[];
  defaults: AlertNotificationDefaults | null;
  defaultsTargets: string | null;
  forOptions: readonly number[];
  onSave: (layer: ClusterRuleLayerRequest) => Promise<void>;
  onDelete?: () => Promise<void>;
  onDirtyChange?: (dirty: boolean) => void;
  onConfigureNotify?: () => void;
}) {
  const t = useTranslations('monitoring');
  const locked = Boolean(lockReason);
  const [draft, setDraft] = useState<ClusterRuleLayerRequest>(() =>
    buildOverrideDraft(override),
  );
  const [snapshot, setSnapshot] = useState(() =>
    JSON.stringify(buildOverrideDraft(override)),
  );
  const [saving, setSaving] = useState(false);
  const [saved, setSaved] = useState(false);
  const [err, setErr] = useState<string | null>(null);

  const dirty = JSON.stringify(draft) !== snapshot;
  useEffect(() => {
    onDirtyChange?.(dirty);
  }, [dirty, onDirtyChange]);

  const externalKey = JSON.stringify(buildOverrideDraft(override));
  useEffect(() => {
    if (!dirty && externalKey !== snapshot) {
      const next = buildOverrideDraft(override);
      setDraft(next);
      setSnapshot(JSON.stringify(next));
    }
  }, [dirty, externalKey, override, snapshot]);

  const baseEnabled = parentEnvOverride?.effective.enabled ?? rule.enabled;
  const baseSeverity = parentEnvOverride?.effective.severity ?? rule.severity;
  const baseForSeconds =
    parentEnvOverride?.effective.for_seconds ?? rule.for_seconds;
  const baseThresholdValue =
    parentEnvOverride != null
      ? parentEnvOverride.effective.threshold
      : (rule.threshold?.value ?? null);
  const baseNotifyModeRaw =
    parentEnvOverride?.notify_mode ?? rule.notify_mode;
  const baseNotifyMode =
    baseNotifyModeRaw === 'none' ? 'default' : baseNotifyModeRaw;

  const enabledChannels = useMemo(
    () => channels.filter((c) => c.enabled),
    [channels],
  );
  const effSeverity = draft.severity ?? baseSeverity;
  const effNotify = draft.notify_mode ?? baseNotifyMode;
  const missingChannel =
    effSeverity === 'critical' &&
    draft.notify_mode === 'custom' &&
    (draft.channel_ids ?? []).filter((id) =>
      enabledChannels.some((c) => c.id === id),
    ).length === 0 &&
    (draft.receiver_user_ids ?? []).length === 0;

  const isAllInherited = isEmptyOverrideDraft(draft);
  const saveBlocked =
    locked || saving || missingChannel || (!override && isAllInherited);
  const saveBlockedReason =
    lockReason ??
    (missingChannel
      ? t('notifyMissingForCritical')
      : !override && isAllInherited
        ? t('overrideNoChangesHint')
        : undefined);

  const inheritHint = (
    isFromEnv: boolean,
    valueText: string,
  ): string => {
    if (isFromEnv && parentEnvName) {
      return `${t('inheritingEnvValue', {env: parentEnvName})} (${valueText})`;
    }
    if (parentEnvName) {
      return `${t('inheritingGlobalFallback')} (${valueText})`;
    }
    return t('inheritingGlobalValue', {value: valueText});
  };

  const restoreLabel = (isFromEnv: boolean): string =>
    isFromEnv ? t('restoreInheritEnv') : t('restoreInherit');

  const submit = async () => {
    if (locked) {
      return;
    }
    setSaving(true);
    setErr(null);
    try {
      await onSave(draft);
      setSnapshot(JSON.stringify(draft));
      setSaved(true);
      setTimeout(() => setSaved(false), 1600);
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    } finally {
      setSaving(false);
    }
  };

  const inheritedChannelsText = useMemo(() => {
    const channelIds =
      parentEnvOverride?.notify_mode != null
        ? (parentEnvOverride.channel_ids ?? [])
        : (rule.channel_ids ?? []);
    const receiverIds =
      parentEnvOverride?.notify_mode != null
        ? (parentEnvOverride.receiver_user_ids ?? [])
        : (rule.receiver_user_ids ?? []);
    const names = [
      ...channelIds.map((id) => channels.find((c) => c.id === id)?.name),
      ...receiverIds.map(
        (id) =>
          users.find((u) => u.id === id)?.nickname ??
          users.find((u) => u.id === id)?.username,
      ),
    ].filter(Boolean);
    return names.length ? names.join('、') : t('unset');
  }, [
    parentEnvOverride?.notify_mode,
    parentEnvOverride?.channel_ids,
    parentEnvOverride?.receiver_user_ids,
    rule.channel_ids,
    rule.receiver_user_ids,
    channels,
    users,
    t,
  ]);

  const baseNotifyLabel =
    baseNotifyMode === 'custom' ? t('notifyCustom') : t('notifyDefault');

  const enabledFromEnv = parentEnvOverride?.enabled != null;
  const thresholdFromEnv = parentEnvOverride?.threshold != null;
  const forFromEnv = parentEnvOverride?.for_seconds != null;
  const severityFromEnv = parentEnvOverride?.severity != null;
  const notifyFromEnv = parentEnvOverride?.notify_mode != null;

  return (
    <>
      <div className={layout.detailScroll}>
        <p className={styles.descText}>
          {mode === 'env'
            ? t('envOverrideSubtitle', {env: targetName})
            : t('clusterOverrideSubtitle')}
        </p>

        <div className={styles.groupInner}>
          <div className={styles.groupRow}>
            <div className={styles.rowLabel}>
              <span className={styles.rowLabelText}>{t('fieldEnabled')}</span>
              <span className={styles.rowHint}>
                {draft.enabled != null ? (
                  <>
                    {t('overriddenFieldHint')} ·{' '}
                    <button
                      type='button'
                      disabled={locked}
                      className={cn(styles.linkBtn, 'disabled:opacity-50')}
                      onClick={() => setDraft((d) => ({...d, enabled: null}))}
                    >
                      {restoreLabel(enabledFromEnv)}
                    </button>
                  </>
                ) : (
                  inheritHint(
                    enabledFromEnv,
                    baseEnabled ? t('diffEnabledOn') : t('diffEnabledOff'),
                  )
                )}
              </span>
            </div>
            {lockReason ? (
              <DisabledReasonTooltip reason={lockReason}>
                <span className='inline-flex' tabIndex={0}>
                  <Switch
                    checked={
                      draft.enabled ?? override?.effective.enabled ?? baseEnabled
                    }
                    disabled
                    aria-label={t('fieldEnabled')}
                  />
                </span>
              </DisabledReasonTooltip>
            ) : (
              <Switch
                checked={
                  draft.enabled ?? override?.effective.enabled ?? baseEnabled
                }
                onCheckedChange={(on) => setDraft((d) => ({...d, enabled: on}))}
                aria-label={t('fieldEnabled')}
              />
            )}
          </div>

          <div className={cn(styles.groupRow, styles.groupRowStack)}>
            <div
              className={
                rule.threshold
                  ? styles.fieldRow
                  : cn(styles.fieldRow, 'grid-cols-1 sm:grid-cols-2')
              }
            >
              {rule.threshold ? (
                draft.threshold != null ? (
                  <div className={layout.field}>
                    <NumberField
                      label={t('fieldThreshold')}
                      disabled={locked}
                      value={draft.threshold}
                      onValueChange={(v) =>
                        setDraft((d) => ({...d, threshold: v}))
                      }
                      min={rule.threshold.min}
                      max={rule.threshold.max}
                      prefix={rule.threshold.operator}
                      suffix={
                        thresholdUnitLabel(rule.threshold.unit, t) || undefined
                      }
                    />
                    <span className={styles.fieldDesc}>
                      {t('thresholdRange', {
                        min: rule.threshold.min,
                        max: rule.threshold.max,
                      })}{' '}
                      ·{' '}
                      <button
                        type='button'
                        disabled={locked}
                        className={cn(styles.linkBtn, 'disabled:opacity-50')}
                        onClick={() =>
                          setDraft((d) => ({...d, threshold: null}))
                        }
                      >
                        {restoreLabel(thresholdFromEnv)}
                      </button>
                    </span>
                  </div>
                ) : (
                  <div className={layout.field}>
                    <div className={layout.fieldHeadRow}>
                      <span className={layout.fieldLabel}>
                        {t('fieldThreshold')}
                      </span>
                      <button
                        type='button'
                        disabled={locked}
                        className={cn(styles.linkBtn, 'disabled:opacity-50')}
                        onClick={() =>
                          setDraft((d) => ({
                            ...d,
                            threshold:
                              override?.effective.threshold ??
                              baseThresholdValue ??
                              rule.threshold?.min ??
                              1,
                          }))
                        }
                      >
                        {t('overrideField')}
                      </button>
                    </div>
                    <span className={styles.fieldDesc}>
                      {inheritHint(
                        thresholdFromEnv,
                        formatThresholdValue(
                          {...rule.threshold, value: baseThresholdValue},
                          t,
                        ),
                      )}
                    </span>
                  </div>
                )
              ) : null}

              <div className={layout.field}>
                <Select
                  label={t('fieldFor')}
                  value={
                    draft.for_seconds != null
                      ? String(draft.for_seconds)
                      : 'inherit'
                  }
                  onValueChange={(v) =>
                    setDraft((d) => ({
                      ...d,
                      for_seconds: v === 'inherit' ? null : Number(v),
                    }))
                  }
                  disabled={!rule.for_editable || locked}
                  options={[
                    {
                      value: 'inherit',
                      label: inheritHint(
                        forFromEnv,
                        formatForDuration(baseForSeconds, t),
                      ),
                    },
                    ...forOptions.map((sec) => ({
                      value: String(sec),
                      label:
                        sec === 0
                          ? t('realtime')
                          : t('durationMinutes', {minutes: sec / 60}),
                    })),
                  ]}
                />
              </div>
            </div>
          </div>

          <div className={cn(styles.groupRow, styles.groupRowStack)}>
            <Select
              label={t('fieldSeverity')}
              disabled={locked}
              value={draft.severity ?? 'inherit'}
              onValueChange={(v) =>
                setDraft((d) => ({
                  ...d,
                  severity:
                    v === 'inherit' ? null : (v as 'warning' | 'critical'),
                }))
              }
              options={[
                {
                  value: 'inherit',
                  label: inheritHint(
                    severityFromEnv,
                    baseSeverity === 'critical'
                      ? t('severityCritical')
                      : t('severityWarning'),
                  ),
                },
                {value: 'warning', label: t('severityWarning')},
                {value: 'critical', label: t('severityCritical')},
              ]}
            />
          </div>

          {effSeverity === 'critical' ? (
            <>
              <div className={cn(styles.groupRow, styles.groupRowStack)}>
                <Select
                  label={t('fieldNotify')}
                  disabled={locked}
                  value={draft.notify_mode ?? 'inherit'}
                  onValueChange={(v) =>
                    setDraft((d) => ({
                      ...d,
                      notify_mode:
                        v === 'inherit' ? null : (v as ClusterRuleNotifyMode),
                    }))
                  }
                  options={[
                    {
                      value: 'inherit',
                      label: inheritHint(notifyFromEnv, baseNotifyLabel),
                    },
                    {value: 'default', label: t('notifyDefault')},
                    {value: 'custom', label: t('notifyCustom')},
                  ]}
                />
                {effNotify === 'default' ? (
                  <span className={styles.fieldDesc}>
                    {defaultsTargets
                      ? t('notifyDefaultSummary', {targets: defaultsTargets})
                      : defaults?.configured
                        ? t('notifyDefaultDesc')
                        : t('notifyDefaultUnset')}
                    {!defaults?.configured && onConfigureNotify ? (
                      <>
                        {' '}
                        <button
                          type='button'
                          className={styles.linkBtn}
                          onClick={onConfigureNotify}
                        >
                          {t('goConfigureNotify')}
                        </button>
                      </>
                    ) : null}
                  </span>
                ) : draft.notify_mode == null ? (
                  <span className={styles.fieldDesc}>
                    {t('globalChannelsSummary', {
                      targets: inheritedChannelsText,
                    })}
                  </span>
                ) : null}
              </div>

              {draft.notify_mode === 'custom' ? (
                <div className={cn(styles.groupRow, styles.groupRowStack)}>
                  <MultiSelect
                    label={t('notifyChannels')}
                    disabled={locked}
                    options={channels.map((c) => ({
                      value: String(c.id),
                      label: c.name,
                    }))}
                    value={(draft.channel_ids ?? []).map(String)}
                    onValueChange={(v) =>
                      setDraft((d) => ({...d, channel_ids: v.map(Number)}))
                    }
                    placeholder={t('notifyChannelsPlaceholder')}
                    emptyMessage={t('selectEmpty')}
                    searchPlaceholder={t('selectSearchPlaceholder')}
                    noMatchMessage={t('comboboxEmpty')}
                  />
                  <MultiSelect
                    label={t('notifyReceivers')}
                    disabled={locked}
                    options={users.map((u) => ({
                      value: String(u.id),
                      label: u.nickname || u.username,
                    }))}
                    value={(draft.receiver_user_ids ?? []).map(String)}
                    onValueChange={(v) =>
                      setDraft((d) => ({
                        ...d,
                        receiver_user_ids: v.map(Number),
                      }))
                    }
                    placeholder={t('notifyReceiversPlaceholder')}
                    emptyMessage={t('selectEmpty')}
                    searchPlaceholder={t('selectSearchPlaceholder')}
                    noMatchMessage={t('comboboxEmpty')}
                  />
                  {missingChannel ? (
                    <p className={cn(styles.rowHint, layout.dangerText)}>
                      {t('notifyMissingForCritical')}
                      {onConfigureNotify ? (
                        <>
                          {' '}
                          <button
                            type='button'
                            className={styles.linkBtn}
                            onClick={onConfigureNotify}
                          >
                            {t('goConfigureNotify')}
                          </button>
                        </>
                      ) : null}
                    </p>
                  ) : null}
                </div>
              ) : null}
            </>
          ) : null}
        </div>
      </div>

      <div className={layout.detailFoot}>
        <DisabledReasonTooltip
          reason={saveBlocked ? saveBlockedReason : undefined}
        >
          <span
            className='inline-flex'
            tabIndex={saveBlocked && saveBlockedReason ? 0 : undefined}
          >
            <Button
              type='button'
              size='sm'
              loading={saving}
              disabled={saveBlocked}
              data-testid='rule-override-save'
              onClick={() => void submit()}
            >
              {t('save')}
            </Button>
          </span>
        </DisabledReasonTooltip>
        {saving ? (
          <span className={cn(layout.xsText, layout.muted)}>{t('saving')}</span>
        ) : null}
        {!saving && saved ? (
          <span className={cn(layout.xsText, layout.muted)}>{t('saved')}</span>
        ) : null}
        {!saving && !saved && !locked && !override && isAllInherited ? (
          <span className={cn(layout.xsText, layout.muted)}>
            {t('overrideNoChangesHint')}
          </span>
        ) : null}
        {err ? (
          <TruncatedText
            text={err}
            className={cn(layout.xsText, layout.dangerText, 'min-w-0')}
          />
        ) : null}
        <span className={layout.detailFootGrow} />
        {onDelete ? (
          lockReason ? (
            <DisabledReasonTooltip reason={lockReason}>
              <span className='inline-flex' tabIndex={0}>
                <Button
                  type='button'
                  variant='ghost'
                  size='sm'
                  disabled
                  data-testid='rule-override-delete'
                >
                  {t('deleteException')}
                </Button>
              </span>
            </DisabledReasonTooltip>
          ) : (
            <ConfirmMorph
              label={t('deleteException')}
              prompt={
                mode === 'env'
                  ? t('envOverrideDeletePrompt', {env: targetName})
                  : t('deleteExceptionPrompt', {name: targetName})
              }
              confirmLabel={t('deleteConfirm')}
              cancelLabel={t('deleteCancel')}
              pendingLabel={t('saving')}
              onConfirm={onDelete}
            />
          )
        ) : null}
      </div>
    </>
  );
}
