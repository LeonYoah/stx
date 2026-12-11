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

import {useId, useState} from 'react';
import {useTranslations} from 'next-intl';
import {ChevronDown, ChevronRight} from 'lucide-react';
import {AnimatedPlusIcon as Plus, AnimatedTrash2Icon as Trash2} from '@/components/icons/animated';
import {Button} from '@/components/arc/button/button';
import {Checkbox} from '@/components/arc/checkbox/checkbox';
import {Input} from '@/components/arc/input/input';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import {Select} from '@/components/arc/select/select';
import {HelpPopover, NeutralChip} from '@/components/common/layout';
import {K8sResourceCombobox} from '@/components/common/k8s/K8sResourceCombobox';
import {Textarea} from '@/components/ui/textarea';
import {supportsAppMasterHttpV2} from '@/lib/seatunnel-version';
import type {
  K8sAppConfigMapEntry,
  K8sAppEnvFrom,
  K8sAppEnvVar,
  K8sAppToleration,
} from '@/lib/services/cluster/types';

export type AppEnvVarSourceType = 'literal' | 'secret' | 'configmap';
export type AppConfigMapEntryMode = 'ref' | 'inline';
export type AppSecretMountMode = 'none' | 'secret_ref' | 'extra_secret_data';

export interface AppEnvVarDraft {
  id: string;
  name: string;
  sourceType: AppEnvVarSourceType;
  value: string;
  refName: string;
  refKey: string;
}

export interface AppTolerationDraft {
  id: string;
  key: string;
  operator: 'Equal' | 'Exists';
  value: string;
  effect: '' | 'NoSchedule' | 'PreferNoSchedule' | 'NoExecute';
}

export interface AppConfigMapEntryDraft {
  id: string;
  entry: string;
  mode: AppConfigMapEntryMode;
  ref: string;
  name: string;
  dataText: string;
  mountPathsText: string;
}

export interface AppMountOverridesState {
  seatunnelHome: string;
  secretDirectory: string;
  seatunnelConfigFile: string;
  log4jConfigFile: string;
  masterHazelcastConfig: string;
  workerHazelcastConfig: string;
  jvmOptionsFile: string;
  masterJvmOptionsFile: string;
  workerJvmOptionsFile: string;
}

export const INITIAL_APP_MOUNT_OVERRIDES: AppMountOverridesState = {
  seatunnelHome: '',
  secretDirectory: '',
  seatunnelConfigFile: '',
  log4jConfigFile: '',
  masterHazelcastConfig: '',
  workerHazelcastConfig: '',
  jvmOptionsFile: '',
  masterJvmOptionsFile: '',
  workerJvmOptionsFile: '',
};

export const RESERVED_CONFIGMAP_ENTRIES = new Set(['runtime', 'stx-runtime']);
export const CONFIGMAP_ENTRY_DNS_LABEL_RE = /^[a-z0-9]([-a-z0-9]*[a-z0-9])?$/;

export function parseKeyValueLines(raw: string): Record<string, string> {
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

export function formatKeyValueLines(map?: Record<string, string> | null): string {
  if (!map) {
    return '';
  }
  return Object.entries(map)
    .map(([k, v]) => `${k}=${v}`)
    .join('\n');
}

export function parseTagList(raw: string): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const part of raw.split(/[\s,]+/)) {
    const trimmed = part.trim();
    if (trimmed && !seen.has(trimmed)) {
      seen.add(trimmed);
      out.push(trimmed);
    }
  }
  return out;
}

export function mergeImagePullSecrets(
  primarySecret: string,
  extraSecretsText: string,
): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const item of [primarySecret.trim(), ...parseTagList(extraSecretsText)]) {
    if (item && !seen.has(item)) {
      seen.add(item);
      out.push(item);
    }
  }
  return out;
}

let draftCounter = 0;

function nextDraftId(prefix: string): string {
  draftCounter += 1;
  return `${prefix}-${draftCounter}`;
}

export function toAppEnvVarDrafts(list: unknown): AppEnvVarDraft[] {
  if (!Array.isArray(list)) {
    return [];
  }
  const out: AppEnvVarDraft[] = [];
  for (const item of list) {
    if (!item || typeof item !== 'object') {
      continue;
    }
    const rec = item as Record<string, unknown>;
    const name = String(rec['name'] || '').trim();
    if (!name) {
      continue;
    }
    const secretRef = String(rec['secret_ref'] || '').trim();
    const configMapRef = String(rec['configmap_ref'] || '').trim();
    const key = String(rec['key'] || '').trim();
    const value = rec['value'] !== undefined ? String(rec['value']) : '';
    if (secretRef) {
      out.push({
        id: nextDraftId('env'),
        name,
        sourceType: 'secret',
        value: '',
        refName: secretRef,
        refKey: key,
      });
    } else if (configMapRef) {
      out.push({
        id: nextDraftId('env'),
        name,
        sourceType: 'configmap',
        value: '',
        refName: configMapRef,
        refKey: key,
      });
    } else {
      out.push({
        id: nextDraftId('env'),
        name,
        sourceType: 'literal',
        value,
        refName: '',
        refKey: '',
      });
    }
  }
  return out;
}

export function serializeAppEnvVars(rows: AppEnvVarDraft[]): K8sAppEnvVar[] {
  const out: K8sAppEnvVar[] = [];
  for (const row of rows) {
    const name = row.name.trim();
    if (!name) {
      continue;
    }
    if (row.sourceType === 'secret') {
      if (!row.refName.trim() || !row.refKey.trim()) {
        continue;
      }
      out.push({
        name,
        secret_ref: row.refName.trim(),
        key: row.refKey.trim(),
      });
    } else if (row.sourceType === 'configmap') {
      if (!row.refName.trim() || !row.refKey.trim()) {
        continue;
      }
      out.push({
        name,
        configmap_ref: row.refName.trim(),
        key: row.refKey.trim(),
      });
    } else {
      out.push({name, value: row.value});
    }
  }
  return out;
}

export function toTolerationDrafts(list: unknown): AppTolerationDraft[] {
  if (!Array.isArray(list)) {
    return [];
  }
  const out: AppTolerationDraft[] = [];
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
    const operator: AppTolerationDraft['operator'] =
      opRaw === 'Exists' ? 'Exists' : 'Equal';
    const effectRaw = String(rec['effect'] || '').trim();
    const effect: AppTolerationDraft['effect'] =
      effectRaw === 'NoSchedule' ||
      effectRaw === 'PreferNoSchedule' ||
      effectRaw === 'NoExecute'
        ? effectRaw
        : '';
    out.push({
      id: nextDraftId('tol'),
      key,
      operator,
      value: operator === 'Exists' ? '' : String(rec['value'] || ''),
      effect,
    });
  }
  return out;
}

export function serializeTolerations(
  rows: AppTolerationDraft[],
): K8sAppToleration[] {
  const out: K8sAppToleration[] = [];
  for (const row of rows) {
    const key = row.key.trim();
    if (!key) {
      continue;
    }
    out.push({
      key,
      operator: row.operator,
      ...(row.operator !== 'Exists' && row.value.trim()
        ? {value: row.value.trim()}
        : {}),
      ...(row.effect ? {effect: row.effect} : {}),
    });
  }
  return out;
}

export function toConfigMapEntryDrafts(list: unknown): AppConfigMapEntryDraft[] {
  if (!Array.isArray(list)) {
    return [];
  }
  const out: AppConfigMapEntryDraft[] = [];
  for (const item of list) {
    if (!item || typeof item !== 'object') {
      continue;
    }
    const rec = item as Record<string, unknown>;
    const entry = String(rec['entry'] || rec['entry_name'] || '').trim();
    if (!entry) {
      continue;
    }
    const ref = String(rec['ref'] || '').trim();
    const name = String(rec['name'] || '').trim();
    const dataMap =
      rec['data'] && typeof rec['data'] === 'object'
        ? (rec['data'] as Record<string, string>)
        : undefined;
    const mountMap =
      rec['mount_paths'] && typeof rec['mount_paths'] === 'object'
        ? (rec['mount_paths'] as Record<string, string>)
        : undefined;
    out.push({
      id: nextDraftId('cm'),
      entry,
      mode: ref ? 'ref' : 'inline',
      ref,
      name,
      dataText: formatKeyValueLines(dataMap),
      mountPathsText: formatKeyValueLines(mountMap),
    });
  }
  return out;
}

export function serializeExtraConfigMaps(
  rows: AppConfigMapEntryDraft[],
): K8sAppConfigMapEntry[] {
  const out: K8sAppConfigMapEntry[] = [];
  for (const row of rows) {
    const entry = row.entry.trim();
    if (!entry) {
      continue;
    }
    const mountPaths = parseKeyValueLines(row.mountPathsText);
    const hasMounts = Object.keys(mountPaths).length > 0;
    if (row.mode === 'ref') {
      const ref = row.ref.trim();
      if (!ref) {
        continue;
      }
      out.push({
        entry,
        ref,
        ...(hasMounts ? {mount_paths: mountPaths} : {}),
      });
    } else {
      const data = parseKeyValueLines(row.dataText);
      const name = row.name.trim();
      if (Object.keys(data).length === 0 && !name) {
        continue;
      }
      out.push({
        entry,
        ...(name ? {name} : {}),
        ...(Object.keys(data).length > 0 ? {data} : {}),
        ...(hasMounts ? {mount_paths: mountPaths} : {}),
      });
    }
  }
  return out;
}

export function serializeEnvFrom(
  configMapName: string,
  secretName: string,
): K8sAppEnvFrom[] {
  const out: K8sAppEnvFrom[] = [];
  if (configMapName.trim()) {
    out.push({source: 'configmap', name: configMapName.trim()});
  }
  if (secretName.trim()) {
    out.push({source: 'secret', name: secretName.trim()});
  }
  return out;
}

export function extractEnvFromPair(list: unknown): {
  configMap: string;
  secret: string;
} {
  let configMap = '';
  let secret = '';
  if (!Array.isArray(list)) {
    return {configMap, secret};
  }
  for (const item of list) {
    if (!item || typeof item !== 'object') {
      continue;
    }
    const rec = item as Record<string, unknown>;
    const source = String(rec['source'] || '').trim().toLowerCase();
    const name = String(rec['name'] || '').trim();
    if (!name) {
      continue;
    }
    if (source === 'configmap' && !configMap) {
      configMap = name;
    } else if (source === 'secret' && !secret) {
      secret = name;
    }
  }
  return {configMap, secret};
}

function CollapsibleSubGroup({
  title,
  expanded,
  onToggle,
  toggleTestId,
  panelTestId,
  children,
}: {
  title: string;
  expanded: boolean;
  onToggle: () => void;
  toggleTestId: string;
  panelTestId: string;
  children: React.ReactNode;
}) {
  return (
    <div
      className='rounded-[var(--radius-panel)] border-[0.5px] border-border/80 bg-muted/15'
      data-testid={panelTestId}
    >
      <button
        type='button'
        onClick={onToggle}
        aria-expanded={expanded}
        data-testid={toggleTestId}
        className='flex w-full items-center justify-between gap-2 px-3 py-2 text-left text-xs font-medium text-foreground hover:bg-muted/30'
      >
        <span>{title}</span>
        {expanded ? (
          <ChevronDown className='size-3.5 text-muted-foreground' aria-hidden />
        ) : (
          <ChevronRight className='size-3.5 text-muted-foreground' aria-hidden />
        )}
      </button>
      {expanded ? (
        <div className='space-y-3 border-t-[0.5px] border-border/80 px-3 py-3'>
          {children}
        </div>
      ) : null}
    </div>
  );
}

function TolerationRowsEditor({
  title,
  rows,
  onChange,
  testIdPrefix,
}: {
  title: string;
  rows: AppTolerationDraft[];
  onChange: (next: AppTolerationDraft[]) => void;
  testIdPrefix: string;
}) {
  const t = useTranslations();
  return (
    <div className='space-y-2' data-testid={testIdPrefix}>
      <div className='flex items-center justify-between gap-2'>
        <span className='text-xs font-medium text-muted-foreground'>{title}</span>
        <Button
          type='button'
          size='sm'
          variant='ghost'
          data-testid={`${testIdPrefix}-add`}
          onClick={() =>
            onChange([
              ...rows,
              {
                id: nextDraftId('tol'),
                key: '',
                operator: 'Equal',
                value: '',
                effect: 'NoSchedule',
              },
            ])
          }
        >
          <Plus className='size-3.5' aria-hidden />
          {t('cluster.k8s.appAddToleration')}
        </Button>
      </div>
      {rows.map((row, idx) => (
        <div
          key={row.id}
          className='grid grid-cols-1 gap-2 rounded-md border border-border/60 bg-background/60 p-2 sm:grid-cols-[1fr_110px_1fr_130px_auto] sm:items-center'
        >
          <Input
            aria-label='toleration-key'
            value={row.key}
            placeholder='dedicated'
            data-testid={`${testIdPrefix}-key-${idx}`}
            onChange={(e) =>
              onChange(
                rows.map((r) => (r.id === row.id ? {...r, key: e.target.value} : r)),
              )
            }
          />
          <Select
            aria-label='toleration-operator'
            value={row.operator}
            onValueChange={(v) =>
              onChange(
                rows.map((r) =>
                  r.id === row.id
                    ? {
                        ...r,
                        operator: v === 'Exists' ? 'Exists' : 'Equal',
                        value: v === 'Exists' ? '' : r.value,
                      }
                    : r,
                ),
              )
            }
            options={[
              {value: 'Equal', label: 'Equal'},
              {value: 'Exists', label: 'Exists'},
            ]}
          />
          <Input
            aria-label='toleration-value'
            value={row.value}
            disabled={row.operator === 'Exists'}
            placeholder='seatunnel'
            data-testid={`${testIdPrefix}-value-${idx}`}
            onChange={(e) =>
              onChange(
                rows.map((r) =>
                  r.id === row.id ? {...r, value: e.target.value} : r,
                ),
              )
            }
          />
          <Select
            aria-label='toleration-effect'
            value={row.effect || '__any__'}
            onValueChange={(v) =>
              onChange(
                rows.map((r) =>
                  r.id === row.id
                    ? {
                        ...r,
                        effect:
                          v === '__any__'
                            ? ''
                            : (v as AppTolerationDraft['effect']),
                      }
                    : r,
                ),
              )
            }
            options={[
              {value: '__any__', label: t('cluster.k8s.appTolerationAnyEffect')},
              {value: 'NoSchedule', label: 'NoSchedule'},
              {value: 'PreferNoSchedule', label: 'PreferNoSchedule'},
              {value: 'NoExecute', label: 'NoExecute'},
            ]}
          />
          <Button
            type='button'
            size='md'
            variant='ghost'
            iconOnly
            aria-label={t('common.delete')}
            onClick={() => onChange(rows.filter((r) => r.id !== row.id))}
          >
            <Trash2 className='size-3.5 text-muted-foreground' aria-hidden />
          </Button>
        </div>
      ))}
    </div>
  );
}

export interface K8sAppTemplateAdvancedSectionProps {
  version: string;
  checkpointPvc: string;
  onChangeCheckpointPvc: (v: string) => void;
  checkpointDirectory: string;
  onChangeCheckpointDirectory: (v: string) => void;
  enableHazelcastRestV1: boolean;
  onChangeEnableHazelcastRestV1: (checked: boolean) => void;
  startupTimeoutMillis: string;
  onChangeStartupTimeoutMillis: (v: string) => void;
  activeDeadlineSec: string;
  onChangeActiveDeadlineSec: (v: string) => void;
  retentionSec: string;
  onChangeRetentionSec: (v: string) => void;
  ephemeralRetentionHours: string;
  onChangeEphemeralRetentionHours: (v: string) => void;
  imagePullPolicy: string;
  onChangeImagePullPolicy: (v: string) => void;
  extraPullSecretsText: string;
  onChangeExtraPullSecretsText: (v: string) => void;
  splitNodeSelector: boolean;
  onChangeSplitNodeSelector: (checked: boolean) => void;
  nodeSelectorText: string;
  onChangeNodeSelectorText: (v: string) => void;
  masterNodeSelectorText: string;
  onChangeMasterNodeSelectorText: (v: string) => void;
  workerNodeSelectorText: string;
  onChangeWorkerNodeSelectorText: (v: string) => void;
  masterTolerations: AppTolerationDraft[];
  onChangeMasterTolerations: (next: AppTolerationDraft[]) => void;
  workerTolerations: AppTolerationDraft[];
  onChangeWorkerTolerations: (next: AppTolerationDraft[]) => void;
  masterLabelsText: string;
  onChangeMasterLabelsText: (v: string) => void;
  workerLabelsText: string;
  onChangeWorkerLabelsText: (v: string) => void;
  masterAnnotationsText: string;
  onChangeMasterAnnotationsText: (v: string) => void;
  workerAnnotationsText: string;
  onChangeWorkerAnnotationsText: (v: string) => void;
  envRows: AppEnvVarDraft[];
  onChangeEnvRows: (next: AppEnvVarDraft[]) => void;
  envFromConfigMap: string;
  onChangeEnvFromConfigMap: (v: string) => void;
  envFromSecret: string;
  onChangeEnvFromSecret: (v: string) => void;
  extraConfigMaps: AppConfigMapEntryDraft[];
  onChangeExtraConfigMaps: (next: AppConfigMapEntryDraft[]) => void;
  secretMountMode: AppSecretMountMode;
  onChangeSecretMountMode: (mode: AppSecretMountMode) => void;
  secretRef: string;
  onChangeSecretRef: (v: string) => void;
  extraSecretDataText: string;
  onChangeExtraSecretDataText: (v: string) => void;
  mountOverrides: AppMountOverridesState;
  onChangeMountOverrides: (next: AppMountOverridesState) => void;
  configMapOptions?: string[];
  pullSecretOptions?: string[];
  allSecretOptions?: string[];
  pvcOptions?: string[];
}

export function K8sAppTemplateAdvancedSection(
  props: K8sAppTemplateAdvancedSectionProps,
) {
  const t = useTranslations();
  const checkpointPvcId = useId();
  const extraPullSecretsId = useId();
  const [storageOpen, setStorageOpen] = useState(true);
  const [schedulingOpen, setSchedulingOpen] = useState(false);
  const [mountsOpen, setMountsOpen] = useState(false);

  const showRestV1Toggle =
    (Boolean(props.version.trim()) &&
      !supportsAppMasterHttpV2(props.version)) ||
    props.enableHazelcastRestV1;

  return (
    <div className='space-y-3'>
      <CollapsibleSubGroup
        title={t('cluster.k8s.appAdvGroupStorageEvents')}
        expanded={storageOpen}
        onToggle={() => setStorageOpen((v) => !v)}
        toggleTestId='k8s-app-adv-storage-toggle'
        panelTestId='k8s-app-adv-storage-panel'
      >
        <div className='grid grid-cols-1 gap-3 sm:grid-cols-2'>
          <div className='space-y-1'>
            <div className='mb-2 flex items-center gap-1.5'>
              <label
                htmlFor={checkpointPvcId}
                className='text-sm font-medium leading-[var(--leading-body)] text-foreground'
              >
                {t('cluster.k8s.checkpointPvc')}
              </label>
              <HelpPopover
                label={t('cluster.k8s.checkpointPvc')}
                content={t('cluster.k8s.appCheckpointPvcDetail')}
                data-testid='k8s-app-checkpoint-pvc-help'
              />
            </div>
            <K8sResourceCombobox
              id={checkpointPvcId}
              mode='single'
              aria-label={t('cluster.k8s.checkpointPvc')}
              value={props.checkpointPvc}
              onChange={props.onChangeCheckpointPvc}
              options={props.pvcOptions ?? []}
              placeholder='seatunnel-checkpoints-pvc'
              inputClassName='font-mono text-xs'
              data-testid='k8s-app-checkpoint-pvc-input'
            />
            <p className='text-[11px] leading-relaxed text-muted-foreground'>
              {t('cluster.k8s.appCheckpointPvcHint')}
            </p>
          </div>
          <Input
            label={t('cluster.k8s.appCheckpointDirectory')}
            value={props.checkpointDirectory}
            onChange={(e) => props.onChangeCheckpointDirectory(e.target.value)}
            placeholder='/opt/seatunnel/checkpoints'
            className='font-mono text-xs'
            data-testid='k8s-app-checkpoint-dir-input'
          />
        </div>

        <div className='grid grid-cols-1 items-end gap-3 sm:grid-cols-2'>
          <Input
            label={t('cluster.k8s.appStartupTimeoutLabel')}
            type='number'
            min={1000}
            value={props.startupTimeoutMillis}
            onChange={(e) => props.onChangeStartupTimeoutMillis(e.target.value)}
            placeholder='120000'
            className='font-mono tabular-nums'
            data-testid='k8s-app-startup-timeout-input'
          />
          <Input
            label={t('cluster.k8s.appActiveDeadlineLabel')}
            type='number'
            min={0}
            value={props.activeDeadlineSec}
            onChange={(e) => props.onChangeActiveDeadlineSec(e.target.value)}
            placeholder='0'
            className='font-mono tabular-nums'
          />
          <Input
            label={t('cluster.k8s.appRetentionLabel')}
            type='number'
            min={0}
            value={props.retentionSec}
            onChange={(e) => props.onChangeRetentionSec(e.target.value)}
            placeholder='86400'
            className='font-mono tabular-nums'
            data-testid='k8s-app-retention-input'
          />
          <Input
            label={t('cluster.k8s.appEphemeralRetentionLabel')}
            type='number'
            min={1}
            value={props.ephemeralRetentionHours}
            onChange={(e) =>
              props.onChangeEphemeralRetentionHours(e.target.value)
            }
            placeholder='24'
            className='font-mono tabular-nums'
          />
        </div>

        {showRestV1Toggle ? (
          <div className='space-y-1 border-t-[0.5px] border-border/80 pt-2.5'>
            <div className='flex items-center gap-1.5'>
              <Checkbox
                label={t('cluster.k8s.appEnableRestV1Label')}
                checked={props.enableHazelcastRestV1}
                onCheckedChange={(checked) =>
                  props.onChangeEnableHazelcastRestV1(checked === true)
                }
                data-testid='k8s-app-rest-v1-toggle'
              />
              <HelpPopover
                label={t('cluster.k8s.appEnableRestV1Label')}
                content={t('cluster.k8s.appEnableRestV1Detail')}
                data-testid='k8s-app-rest-v1-help'
              />
            </div>
            <p className='text-[11px] leading-relaxed text-muted-foreground'>
              {t('cluster.k8s.appEnableRestV1Hint')}
            </p>
          </div>
        ) : null}
      </CollapsibleSubGroup>

      <CollapsibleSubGroup
        title={t('cluster.k8s.appAdvGroupSchedulingLabels')}
        expanded={schedulingOpen}
        onToggle={() => setSchedulingOpen((v) => !v)}
        toggleTestId='k8s-app-adv-scheduling-toggle'
        panelTestId='k8s-app-adv-scheduling-panel'
      >
        <div className='grid grid-cols-1 gap-x-3 gap-y-2 sm:grid-cols-2 sm:grid-flow-col sm:grid-rows-[auto_auto] sm:items-center'>
          <span className='block text-sm font-medium leading-[var(--leading-body)] text-foreground'>
            {t('cluster.k8s.imagePullPolicy')}
          </span>
          <div className='mb-1 sm:mb-0'>
            <SegmentedControl
              label={t('cluster.k8s.imagePullPolicy')}
              value={props.imagePullPolicy}
              onValueChange={props.onChangeImagePullPolicy}
              options={[
                {value: 'IfNotPresent', label: 'IfNotPresent'},
                {value: 'Always', label: 'Always'},
                {value: 'Never', label: 'Never'},
              ]}
              data-testid='k8s-app-image-pull-policy'
            />
          </div>
          <label
            htmlFor={extraPullSecretsId}
            className='block text-sm font-medium leading-[var(--leading-body)] text-foreground'
          >
            {t('cluster.k8s.appExtraPullSecretsLabel')}
          </label>
          <K8sResourceCombobox
            id={extraPullSecretsId}
            mode='multiple'
            aria-label={t('cluster.k8s.appExtraPullSecretsLabel')}
            value={parseTagList(props.extraPullSecretsText)}
            onChange={(next) =>
              props.onChangeExtraPullSecretsText(next.join(', '))
            }
            options={props.pullSecretOptions ?? []}
            placeholder={t('cluster.k8s.appExtraPullSecretsPlaceholder')}
            inputClassName='font-mono text-xs'
            data-testid='k8s-app-extra-pull-secrets'
          />
        </div>

        <div className='space-y-2 border-t-[0.5px] border-border/80 pt-2.5'>
          <Checkbox
            label={t('cluster.k8s.appSplitNodeSelectorLabel')}
            checked={props.splitNodeSelector}
            onCheckedChange={(checked) =>
              props.onChangeSplitNodeSelector(checked === true)
            }
            data-testid='k8s-app-split-node-selector-toggle'
          />
          {props.splitNodeSelector ? (
            <div className='grid grid-cols-1 gap-3 sm:grid-cols-2'>
              <div className='space-y-1'>
                <label className='text-xs text-muted-foreground'>
                  {t('cluster.k8s.appMasterNodeSelectorLabel')}
                </label>
                <Textarea
                  value={props.masterNodeSelectorText}
                  onChange={(e) =>
                    props.onChangeMasterNodeSelectorText(e.target.value)
                  }
                  rows={2}
                  className='rounded-[var(--radius-control)] font-mono text-xs'
                  placeholder='workload=seatunnel-master'
                  data-testid='k8s-app-master-node-selector'
                />
              </div>
              <div className='space-y-1'>
                <label className='text-xs text-muted-foreground'>
                  {t('cluster.k8s.appWorkerNodeSelectorLabel')}
                </label>
                <Textarea
                  value={props.workerNodeSelectorText}
                  onChange={(e) =>
                    props.onChangeWorkerNodeSelectorText(e.target.value)
                  }
                  rows={2}
                  className='rounded-[var(--radius-control)] font-mono text-xs'
                  placeholder='workload=seatunnel-worker'
                  data-testid='k8s-app-worker-node-selector'
                />
              </div>
            </div>
          ) : (
            <div className='space-y-1'>
              <label className='text-xs text-muted-foreground'>
                {t('cluster.k8s.appNodeSelector')}
              </label>
              <Textarea
                value={props.nodeSelectorText}
                onChange={(e) => props.onChangeNodeSelectorText(e.target.value)}
                rows={2}
                className='rounded-[var(--radius-control)] font-mono text-xs'
                placeholder='workload=seatunnel'
                data-testid='k8s-app-node-selector-input'
              />
            </div>
          )}
        </div>

        <div className='space-y-3 border-t-[0.5px] border-border/80 pt-2.5'>
          <TolerationRowsEditor
            title={t('cluster.k8s.appMasterTolerationsLabel')}
            rows={props.masterTolerations}
            onChange={props.onChangeMasterTolerations}
            testIdPrefix='k8s-app-master-tolerations'
          />
          <TolerationRowsEditor
            title={t('cluster.k8s.appWorkerTolerationsLabel')}
            rows={props.workerTolerations}
            onChange={props.onChangeWorkerTolerations}
            testIdPrefix='k8s-app-worker-tolerations'
          />
        </div>

        <div className='grid grid-cols-1 gap-3 border-t-[0.5px] border-border/80 pt-2.5 sm:grid-cols-2'>
          <div className='space-y-1'>
            <label className='text-xs text-muted-foreground'>
              {t('cluster.k8s.appMasterLabelsLabel')}
            </label>
            <Textarea
              value={props.masterLabelsText}
              onChange={(e) => props.onChangeMasterLabelsText(e.target.value)}
              rows={2}
              className='rounded-[var(--radius-control)] font-mono text-xs'
              placeholder='team=data'
              data-testid='k8s-app-master-labels'
            />
          </div>
          <div className='space-y-1'>
            <label className='text-xs text-muted-foreground'>
              {t('cluster.k8s.appWorkerLabelsLabel')}
            </label>
            <Textarea
              value={props.workerLabelsText}
              onChange={(e) => props.onChangeWorkerLabelsText(e.target.value)}
              rows={2}
              className='rounded-[var(--radius-control)] font-mono text-xs'
              placeholder='team=data'
              data-testid='k8s-app-worker-labels'
            />
          </div>
          <div className='space-y-1'>
            <label className='text-xs text-muted-foreground'>
              {t('cluster.k8s.appMasterAnnotationsLabel')}
            </label>
            <Textarea
              value={props.masterAnnotationsText}
              onChange={(e) =>
                props.onChangeMasterAnnotationsText(e.target.value)
              }
              rows={2}
              className='rounded-[var(--radius-control)] font-mono text-xs'
              placeholder='prometheus.io/scrape=true'
              data-testid='k8s-app-master-annotations'
            />
          </div>
          <div className='space-y-1'>
            <label className='text-xs text-muted-foreground'>
              {t('cluster.k8s.appWorkerAnnotationsLabel')}
            </label>
            <Textarea
              value={props.workerAnnotationsText}
              onChange={(e) =>
                props.onChangeWorkerAnnotationsText(e.target.value)
              }
              rows={2}
              className='rounded-[var(--radius-control)] font-mono text-xs'
              placeholder='prometheus.io/scrape=true'
              data-testid='k8s-app-worker-annotations'
            />
          </div>
        </div>
      </CollapsibleSubGroup>

      <CollapsibleSubGroup
        title={t('cluster.k8s.appAdvGroupConfigMounts')}
        expanded={mountsOpen}
        onToggle={() => setMountsOpen((v) => !v)}
        toggleTestId='k8s-app-adv-mounts-toggle'
        panelTestId='k8s-app-adv-mounts-panel'
      >
        <div className='space-y-2' data-testid='k8s-app-env-editor'>
          <div className='flex items-center justify-between gap-2'>
            <span className='text-xs font-medium text-muted-foreground'>
              {t('cluster.k8s.appEnvVars')}
            </span>
            <Button
              type='button'
              size='sm'
              variant='ghost'
              data-testid='k8s-app-env-add'
              onClick={() =>
                props.onChangeEnvRows([
                  ...props.envRows,
                  {
                    id: nextDraftId('env'),
                    name: '',
                    sourceType: 'literal',
                    value: '',
                    refName: '',
                    refKey: '',
                  },
                ])
              }
            >
              <Plus className='size-3.5' aria-hidden />
              {t('cluster.k8s.appAddEnvVar')}
            </Button>
          </div>
          {props.envRows.map((row, idx) => (
            <div
              key={row.id}
              className='space-y-2 rounded-md border border-border/60 bg-background/60 p-2'
            >
              <div className='grid grid-cols-1 gap-2 sm:grid-cols-[1fr_auto_auto] sm:items-center'>
                <Input
                  aria-label='env-name'
                  value={row.name}
                  placeholder='TZ'
                  data-testid={`k8s-app-env-name-${idx}`}
                  onChange={(e) =>
                    props.onChangeEnvRows(
                      props.envRows.map((r) =>
                        r.id === row.id ? {...r, name: e.target.value} : r,
                      ),
                    )
                  }
                />
                <SegmentedControl
                  label={t('cluster.k8s.appEnvVars')}
                  value={row.sourceType}
                  onValueChange={(v) =>
                    props.onChangeEnvRows(
                      props.envRows.map((r) =>
                        r.id === row.id
                          ? {...r, sourceType: v as AppEnvVarSourceType}
                          : r,
                      ),
                    )
                  }
                  options={[
                    {value: 'literal', label: t('cluster.k8s.appEnvTypeLiteral')},
                    {value: 'secret', label: t('cluster.k8s.appEnvTypeSecret')},
                    {
                      value: 'configmap',
                      label: t('cluster.k8s.appEnvTypeConfigMap'),
                    },
                  ]}
                  data-testid={`k8s-app-env-type-${idx}`}
                />
                <Button
                  type='button'
                  size='md'
                  variant='ghost'
                  iconOnly
                  aria-label={t('common.delete')}
                  onClick={() =>
                    props.onChangeEnvRows(
                      props.envRows.filter((r) => r.id !== row.id),
                    )
                  }
                >
                  <Trash2 className='size-3.5 text-muted-foreground' aria-hidden />
                </Button>
              </div>
              {row.sourceType === 'literal' ? (
                <Input
                  aria-label='env-value'
                  value={row.value}
                  placeholder='Asia/Shanghai'
                  data-testid={`k8s-app-env-value-${idx}`}
                  onChange={(e) =>
                    props.onChangeEnvRows(
                      props.envRows.map((r) =>
                        r.id === row.id ? {...r, value: e.target.value} : r,
                      ),
                    )
                  }
                />
              ) : (
                <div className='space-y-1'>
                  <div className='grid grid-cols-1 gap-2 sm:grid-cols-2'>
                    <K8sResourceCombobox
                      mode='single'
                      aria-label='env-ref-name'
                      value={row.refName}
                      options={
                        row.sourceType === 'secret'
                          ? (props.allSecretOptions ?? [])
                          : (props.configMapOptions ?? [])
                      }
                      placeholder={
                        row.sourceType === 'secret'
                          ? t('cluster.k8s.appEnvRefSecretPlaceholder')
                          : t('cluster.k8s.appEnvRefConfigMapPlaceholder')
                      }
                      inputClassName='font-mono text-xs'
                      data-testid={`k8s-app-env-ref-${idx}`}
                      onChange={(val) =>
                        props.onChangeEnvRows(
                          props.envRows.map((r) =>
                            r.id === row.id ? {...r, refName: val} : r,
                          ),
                        )
                      }
                    />
                    <Input
                      aria-label='env-ref-key'
                      value={row.refKey}
                      placeholder='key'
                      data-testid={`k8s-app-env-key-${idx}`}
                      onChange={(e) =>
                        props.onChangeEnvRows(
                          props.envRows.map((r) =>
                            r.id === row.id ? {...r, refKey: e.target.value} : r,
                          ),
                        )
                      }
                    />
                  </div>
                  {row.refName.trim() && row.refKey.trim() ? (
                    <NeutralChip className='font-mono text-[11px]'>
                      {`${row.sourceType}:${row.refName.trim()}/${row.refKey.trim()}`}
                    </NeutralChip>
                  ) : null}
                </div>
              )}
            </div>
          ))}
        </div>

        <div className='grid grid-cols-1 gap-3 border-t-[0.5px] border-border/80 pt-2.5 sm:grid-cols-2'>
          <K8sResourceCombobox
            mode='single'
            label={t('cluster.k8s.appEnvFromConfigMapLabel')}
            value={props.envFromConfigMap}
            onChange={props.onChangeEnvFromConfigMap}
            options={props.configMapOptions ?? []}
            placeholder='shared-env-cm'
            inputClassName='font-mono text-xs'
            data-testid='k8s-app-env-from-configmap'
          />
          <K8sResourceCombobox
            mode='single'
            label={t('cluster.k8s.appEnvFromSecretLabel')}
            value={props.envFromSecret}
            onChange={props.onChangeEnvFromSecret}
            options={props.allSecretOptions ?? []}
            placeholder='shared-env-secret'
            inputClassName='font-mono text-xs'
            data-testid='k8s-app-env-from-secret'
          />
        </div>

        <div
          className='space-y-2 border-t-[0.5px] border-border/80 pt-2.5'
          data-testid='k8s-app-extra-configmaps-editor'
        >
          <div className='space-y-1'>
            <div className='flex items-center justify-between gap-2'>
              <div className='flex items-center gap-1.5'>
                <span className='text-xs font-medium text-foreground'>
                  {t('cluster.k8s.appExtraConfigMapsLabel')}
                </span>
                <HelpPopover
                  label={t('cluster.k8s.appExtraConfigMapsLabel')}
                  content={t('cluster.k8s.appExtraConfigMapsDetail')}
                  data-testid='k8s-app-extra-configmaps-help'
                />
              </div>
              <Button
                type='button'
                size='sm'
                variant='ghost'
                data-testid='k8s-app-extra-cm-add'
                onClick={() =>
                  props.onChangeExtraConfigMaps([
                    ...props.extraConfigMaps,
                    {
                      id: nextDraftId('cm'),
                      entry: '',
                      mode: 'ref',
                      ref: '',
                      name: '',
                      dataText: '',
                      mountPathsText: '',
                    },
                  ])
                }
              >
                <Plus className='size-3.5' aria-hidden />
                {t('cluster.k8s.appAddExtraConfigMap')}
              </Button>
            </div>
            <p className='text-[11px] leading-relaxed text-muted-foreground'>
              {t('cluster.k8s.appExtraConfigMapsHint')}
            </p>
          </div>
          {props.extraConfigMaps.map((cm, idx) => {
            const trimmedEntry = cm.entry.trim();
            const isReserved = RESERVED_CONFIGMAP_ENTRIES.has(
              trimmedEntry.toLowerCase(),
            );
            const isInvalidEntry =
              !isReserved &&
              trimmedEntry !== '' &&
              (trimmedEntry.length > 63 ||
                !CONFIGMAP_ENTRY_DNS_LABEL_RE.test(trimmedEntry));
            return (
              <div
                key={cm.id}
                className='space-y-2 rounded-md border border-border/60 bg-background/60 p-2.5'
              >
                <div className='grid grid-cols-1 gap-2 sm:grid-cols-[1fr_180px_auto] sm:items-center'>
                  <Input
                    aria-label='configmap-entry'
                    value={cm.entry}
                    placeholder='custom-conf'
                    data-testid={`k8s-app-extra-cm-entry-${idx}`}
                    onChange={(e) =>
                      props.onChangeExtraConfigMaps(
                        props.extraConfigMaps.map((item) =>
                          item.id === cm.id
                            ? {...item, entry: e.target.value}
                            : item,
                        ),
                      )
                    }
                  />
                  <SegmentedControl
                    label={t('cluster.k8s.appExtraCmModeLabel')}
                    value={cm.mode}
                    onValueChange={(v) =>
                      props.onChangeExtraConfigMaps(
                        props.extraConfigMaps.map((item) =>
                          item.id === cm.id
                            ? {...item, mode: v as AppConfigMapEntryMode}
                            : item,
                        ),
                      )
                    }
                    options={[
                      {value: 'ref', label: t('cluster.k8s.appExtraCmModeRef')},
                      {
                        value: 'inline',
                        label: t('cluster.k8s.appExtraCmModeInline'),
                      },
                    ]}
                    data-testid={`k8s-app-extra-cm-mode-${idx}`}
                  />
                  <Button
                    type='button'
                    size='md'
                    variant='ghost'
                    iconOnly
                    aria-label={t('common.delete')}
                    onClick={() =>
                      props.onChangeExtraConfigMaps(
                        props.extraConfigMaps.filter((item) => item.id !== cm.id),
                      )
                    }
                  >
                    <Trash2 className='size-3.5 text-muted-foreground' aria-hidden />
                  </Button>
                </div>
                {isReserved ? (
                  <p
                    className='text-[11px] text-destructive'
                    data-testid={`k8s-app-extra-cm-reserved-${idx}`}
                  >
                    {t('cluster.k8s.appExtraCmReservedError')}
                  </p>
                ) : isInvalidEntry ? (
                  <p
                    className='text-[11px] text-destructive'
                    data-testid={`k8s-app-extra-cm-invalid-${idx}`}
                  >
                    {t('cluster.k8s.appExtraCmInvalidEntryError')}
                  </p>
                ) : null}
                {cm.mode === 'ref' ? (
                  <K8sResourceCombobox
                    mode='single'
                    label={t('cluster.k8s.appExtraCmRefName')}
                    value={cm.ref}
                    options={props.configMapOptions ?? []}
                    placeholder='existing-configmap'
                    inputClassName='font-mono text-xs'
                    data-testid={`k8s-app-extra-cm-ref-${idx}`}
                    onChange={(val) =>
                      props.onChangeExtraConfigMaps(
                        props.extraConfigMaps.map((item) =>
                          item.id === cm.id ? {...item, ref: val} : item,
                        ),
                      )
                    }
                  />
                ) : (
                  <div className='space-y-2'>
                    <Input
                      label={t('cluster.k8s.appExtraCmCreatedName')}
                      value={cm.name}
                      placeholder={t('common.optional')}
                      data-testid={`k8s-app-extra-cm-name-${idx}`}
                      onChange={(e) =>
                        props.onChangeExtraConfigMaps(
                          props.extraConfigMaps.map((item) =>
                            item.id === cm.id
                              ? {...item, name: e.target.value}
                              : item,
                          ),
                        )
                      }
                    />
                    <div className='space-y-1'>
                      <label className='text-xs text-muted-foreground'>
                        {t('cluster.k8s.appExtraCmDataLabel')}
                      </label>
                      <Textarea
                        value={cm.dataText}
                        onChange={(e) =>
                          props.onChangeExtraConfigMaps(
                            props.extraConfigMaps.map((item) =>
                              item.id === cm.id
                                ? {...item, dataText: e.target.value}
                                : item,
                            ),
                          )
                        }
                        rows={2}
                        className='rounded-[var(--radius-control)] font-mono text-xs'
                        placeholder='custom.properties=foo=bar'
                        data-testid={`k8s-app-extra-cm-data-${idx}`}
                      />
                    </div>
                  </div>
                )}
                <div className='space-y-1'>
                  <label className='text-xs text-muted-foreground'>
                    {t('cluster.k8s.appExtraCmMountPathsLabel')}
                  </label>
                  <Textarea
                    value={cm.mountPathsText}
                    onChange={(e) =>
                      props.onChangeExtraConfigMaps(
                        props.extraConfigMaps.map((item) =>
                          item.id === cm.id
                            ? {...item, mountPathsText: e.target.value}
                            : item,
                        ),
                      )
                    }
                    rows={2}
                    className='rounded-[var(--radius-control)] font-mono text-xs'
                    placeholder='custom.properties=/opt/seatunnel/config/custom.properties'
                    data-testid={`k8s-app-extra-cm-mounts-${idx}`}
                  />
                </div>
              </div>
            );
          })}
        </div>

        <div className='space-y-2 border-t-[0.5px] border-border/80 pt-2.5'>
          <span className='block text-xs font-medium text-muted-foreground'>
            {t('cluster.k8s.appSecretMountsTitle')}
          </span>
          <SegmentedControl
            label={t('cluster.k8s.appSecretMountsTitle')}
            value={props.secretMountMode}
            onValueChange={(v) =>
              props.onChangeSecretMountMode(v as AppSecretMountMode)
            }
            options={[
              {value: 'none', label: t('cluster.k8s.appSecretModeDefault')},
              {value: 'secret_ref', label: t('cluster.k8s.appSecretModeRef')},
              {
                value: 'extra_secret_data',
                label: t('cluster.k8s.appSecretModeExtraData'),
              },
            ]}
            data-testid='k8s-app-secret-mode'
          />
          {props.secretMountMode === 'secret_ref' ? (
            <K8sResourceCombobox
              mode='single'
              label={t('cluster.k8s.appSecretRefLabel')}
              value={props.secretRef}
              onChange={props.onChangeSecretRef}
              options={props.allSecretOptions ?? []}
              placeholder='seatunnel-external-secret'
              inputClassName='font-mono text-xs'
              data-testid='k8s-app-secret-ref-input'
            />
          ) : props.secretMountMode === 'extra_secret_data' ? (
            <div className='space-y-1'>
              <label className='text-xs text-muted-foreground'>
                {t('cluster.k8s.appExtraSecretDataLabel')}
              </label>
              <Textarea
                value={props.extraSecretDataText}
                onChange={(e) =>
                  props.onChangeExtraSecretDataText(e.target.value)
                }
                rows={2}
                className='rounded-[var(--radius-control)] font-mono text-xs'
                placeholder='api.token=replace-me'
                data-testid='k8s-app-extra-secret-data'
              />
            </div>
          ) : null}
        </div>

        <details className='rounded-md border-[0.5px] border-border/80 px-2.5 py-2'>
          <summary className='cursor-pointer text-xs text-muted-foreground hover:text-foreground'>
            {t('cluster.k8s.appPathOverridesSummary')}
          </summary>
          <div className='mt-2.5 grid grid-cols-1 gap-2.5 sm:grid-cols-2'>
            <Input
              label='seatunnel_home'
              value={props.mountOverrides.seatunnelHome}
              onChange={(e) =>
                props.onChangeMountOverrides({
                  ...props.mountOverrides,
                  seatunnelHome: e.target.value,
                })
              }
              placeholder='/opt/seatunnel'
              className='font-mono text-xs'
            />
            <Input
              label='secret_directory'
              value={props.mountOverrides.secretDirectory}
              onChange={(e) =>
                props.onChangeMountOverrides({
                  ...props.mountOverrides,
                  secretDirectory: e.target.value,
                })
              }
              placeholder='/etc/seatunnel-secrets/application'
              className='font-mono text-xs'
            />
            <Input
              label='seatunnel_config_file'
              value={props.mountOverrides.seatunnelConfigFile}
              onChange={(e) =>
                props.onChangeMountOverrides({
                  ...props.mountOverrides,
                  seatunnelConfigFile: e.target.value,
                })
              }
              placeholder='config/seatunnel.yaml'
              className='font-mono text-xs'
            />
            <Input
              label='log4j_config_file'
              value={props.mountOverrides.log4jConfigFile}
              onChange={(e) =>
                props.onChangeMountOverrides({
                  ...props.mountOverrides,
                  log4jConfigFile: e.target.value,
                })
              }
              placeholder='log4j2_client.properties'
              className='font-mono text-xs'
            />
            <Input
              label='master_hazelcast_config'
              value={props.mountOverrides.masterHazelcastConfig}
              onChange={(e) =>
                props.onChangeMountOverrides({
                  ...props.mountOverrides,
                  masterHazelcastConfig: e.target.value,
                })
              }
              placeholder='config/hazelcast-master.yaml'
              className='font-mono text-xs'
            />
            <Input
              label='worker_hazelcast_config'
              value={props.mountOverrides.workerHazelcastConfig}
              onChange={(e) =>
                props.onChangeMountOverrides({
                  ...props.mountOverrides,
                  workerHazelcastConfig: e.target.value,
                })
              }
              placeholder='config/hazelcast-worker.yaml'
              className='font-mono text-xs'
            />
            <Input
              label='jvm_options_file'
              value={props.mountOverrides.jvmOptionsFile}
              onChange={(e) =>
                props.onChangeMountOverrides({
                  ...props.mountOverrides,
                  jvmOptionsFile: e.target.value,
                })
              }
              placeholder='jvm_options'
              className='font-mono text-xs'
            />
            <Input
              label='master_jvm_options_file'
              value={props.mountOverrides.masterJvmOptionsFile}
              onChange={(e) =>
                props.onChangeMountOverrides({
                  ...props.mountOverrides,
                  masterJvmOptionsFile: e.target.value,
                })
              }
              placeholder='jvm_master_options'
              className='font-mono text-xs'
            />
            <Input
              label='worker_jvm_options_file'
              value={props.mountOverrides.workerJvmOptionsFile}
              onChange={(e) =>
                props.onChangeMountOverrides({
                  ...props.mountOverrides,
                  workerJvmOptionsFile: e.target.value,
                })
              }
              placeholder='jvm_worker_options'
              className='font-mono text-xs'
            />
          </div>
        </details>
      </CollapsibleSubGroup>
    </div>
  );
}
