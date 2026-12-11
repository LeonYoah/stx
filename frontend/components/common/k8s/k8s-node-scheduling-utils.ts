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

import type {
  K8sNodeSchedulingSummary,
  K8sTolerationSpec,
} from '@/lib/services/host/types';

const LABEL_PREFIX_RE =
  /^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$/;
const LABEL_NAME_RE = /^([A-Za-z0-9][-A-Za-z0-9_.]*)?[A-Za-z0-9]$/;
const LABEL_VALUE_RE = /^(([A-Za-z0-9][-A-Za-z0-9_.]*)?[A-Za-z0-9])?$/;

const TRANSIENT_TAINT_KEYS = new Set([
  'node.kubernetes.io/not-ready',
  'node.kubernetes.io/unreachable',
  'node.kubernetes.io/memory-pressure',
  'node.kubernetes.io/disk-pressure',
  'node.kubernetes.io/pid-pressure',
  'node.kubernetes.io/network-unavailable',
  'node.kubernetes.io/unschedulable',
  'node.cloudprovider.kubernetes.io/uninitialized',
]);

export function isValidK8sLabelKey(key: string): boolean {
  const trimmed = key.trim();
  if (!trimmed) {
    return false;
  }
  const slashIdx = trimmed.indexOf('/');
  if (slashIdx === -1) {
    return trimmed.length <= 63 && LABEL_NAME_RE.test(trimmed);
  }
  if (trimmed.indexOf('/', slashIdx + 1) !== -1) {
    return false;
  }
  const prefix = trimmed.slice(0, slashIdx);
  const name = trimmed.slice(slashIdx + 1);
  if (!prefix || prefix.length > 253 || !LABEL_PREFIX_RE.test(prefix)) {
    return false;
  }
  return name.length > 0 && name.length <= 63 && LABEL_NAME_RE.test(name);
}

export function isValidK8sLabelValue(value: string): boolean {
  const trimmed = value.trim();
  return trimmed.length <= 63 && LABEL_VALUE_RE.test(trimmed);
}

export interface ParsedNodeSelectorResult {
  map: Record<string, string>;
  invalid: string[];
}

export function parseNodeSelectorPairs(
  pairs: readonly string[],
): ParsedNodeSelectorResult {
  const map: Record<string, string> = {};
  const invalid: string[] = [];
  for (const raw of pairs) {
    const trimmed = raw.trim();
    if (!trimmed) {
      continue;
    }
    const eqIdx = trimmed.indexOf('=');
    if (eqIdx <= 0) {
      invalid.push(trimmed);
      continue;
    }
    const key = trimmed.slice(0, eqIdx).trim();
    const value = trimmed.slice(eqIdx + 1).trim();
    if (!isValidK8sLabelKey(key) || !isValidK8sLabelValue(value)) {
      invalid.push(trimmed);
      continue;
    }
    map[key] = value;
  }
  return {map, invalid};
}

export function deduplicateNodeSelectorPairs(pairs: readonly string[]): string[] {
  const keyedOrder: string[] = [];
  const keyedValues = new Map<string, string>();
  const rawTokens: string[] = [];

  for (const raw of pairs) {
    const trimmed = raw.trim();
    if (!trimmed) {
      continue;
    }
    const eqIdx = trimmed.indexOf('=');
    if (eqIdx <= 0) {
      if (!rawTokens.includes(trimmed)) {
        rawTokens.push(trimmed);
      }
      continue;
    }
    const key = trimmed.slice(0, eqIdx).trim();
    const value = trimmed.slice(eqIdx + 1).trim();
    const normalized = `${key}=${value}`;
    if (!keyedValues.has(key)) {
      keyedOrder.push(key);
    }
    keyedValues.set(key, normalized);
  }

  return [
    ...keyedOrder.map((k) => keyedValues.get(k) as string),
    ...rawTokens,
  ];
}

export function normalizeTolerationSpecs(
  list: readonly K8sTolerationSpec[],
): K8sTolerationSpec[] {
  const seen = new Set<string>();
  const out: K8sTolerationSpec[] = [];
  for (const item of list) {
    const key = item.key.trim();
    if (!key) {
      continue;
    }
    const value = (item.value ?? '').trim();
    const operator: 'Equal' | 'Exists' =
      item.operator === 'Exists' || (!item.operator && !value)
        ? 'Exists'
        : 'Equal';
    const finalValue = operator === 'Exists' ? '' : value;
    const effect = (item.effect ?? '') as K8sTolerationSpec['effect'];
    const sig = `${key}\u0000${operator}\u0000${finalValue}\u0000${effect ?? ''}`;
    if (seen.has(sig)) {
      continue;
    }
    seen.add(sig);
    out.push({
      key,
      operator,
      ...(finalValue ? {value: finalValue} : {}),
      ...(effect ? {effect} : {}),
    });
  }
  return out;
}

export function formatTaintLabel(taint: {
  key: string;
  value?: string;
  effect?: string;
}): string {
  const kv = taint.value ? `${taint.key}=${taint.value}` : taint.key;
  return taint.effect ? `${kv}:${taint.effect}` : kv;
}

export function tolerationMatchesTaint(
  tol: K8sTolerationSpec,
  taint: {key: string; value?: string; effect?: string},
): boolean {
  const tolKey = tol.key.trim();
  if (!tolKey) {
    return false;
  }
  if (tol.effect && tol.effect !== taint.effect) {
    return false;
  }
  if (tolKey !== taint.key) {
    return false;
  }
  const tolVal = (tol.value ?? '').trim();
  if (tol.operator === 'Exists' || (!tol.operator && !tolVal)) {
    return true;
  }
  return tolVal === (taint.value ?? '');
}

export function hasMatchingToleration(
  list: readonly K8sTolerationSpec[],
  taint: {key: string; value?: string; effect?: string},
): boolean {
  return list.some((tol) => tolerationMatchesTaint(tol, taint));
}

export function taintToToleration(taint: {
  key: string;
  value?: string;
  effect?: string;
}): K8sTolerationSpec {
  const value = (taint.value ?? '').trim();
  const effect = (taint.effect ?? '') as K8sTolerationSpec['effect'];
  return {
    key: taint.key.trim(),
    operator: value ? 'Equal' : 'Exists',
    ...(value ? {value} : {}),
    ...(effect ? {effect} : {}),
  };
}

export function mergeTolerations(
  existing: readonly K8sTolerationSpec[],
  additions: readonly K8sTolerationSpec[],
): K8sTolerationSpec[] {
  return normalizeTolerationSpecs([...existing, ...additions]);
}

export interface NodeSchedulingMatchSummary {
  totalSchedulable: number;
  matchedSchedulable: number;
  matchedBlockedByTaint: number;
  untoleratedTaints: K8sTolerationSpec[];
}

export function matchSchedulingNodes(
  nodes: readonly K8sNodeSchedulingSummary[],
  selector: Record<string, string>,
  tolerations: readonly K8sTolerationSpec[],
): NodeSchedulingMatchSummary {
  const selectorEntries = Object.entries(selector);
  const normalizedTols = normalizeTolerationSpecs(tolerations);
  let totalSchedulable = 0;
  let matchedSchedulable = 0;
  let matchedBlockedByTaint = 0;
  const untoleratedTaints: K8sTolerationSpec[] = [];
  const seenTaints = new Set<string>();

  for (const node of nodes) {
    if (!node.ready || node.unschedulable) {
      continue;
    }
    totalSchedulable += 1;

    const matched = selectorEntries.every(([k, v]) => node.labels?.[k] === v);
    if (!matched) {
      continue;
    }

    let blocked = false;
    for (const taint of node.taints || []) {
      if (taint.effect !== 'NoSchedule' && taint.effect !== 'NoExecute') {
        continue;
      }
      if (TRANSIENT_TAINT_KEYS.has(taint.key)) {
        continue;
      }
      if (!normalizedTols.some((tol) => tolerationMatchesTaint(tol, taint))) {
        blocked = true;
        const sig = `${taint.key}\u0000${taint.value ?? ''}\u0000${taint.effect ?? ''}`;
        if (!seenTaints.has(sig)) {
          seenTaints.add(sig);
          untoleratedTaints.push(taintToToleration(taint));
        }
      }
    }

    if (blocked) {
      matchedBlockedByTaint += 1;
    } else {
      matchedSchedulable += 1;
    }
  }

  return {
    totalSchedulable,
    matchedSchedulable,
    matchedBlockedByTaint,
    untoleratedTaints,
  };
}

export function nodeSelectorMapToPairs(
  map?: Record<string, string> | null,
): string[] {
  if (!map) {
    return [];
  }
  return Object.entries(map)
    .filter(([key]) => key.trim().length > 0)
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([key, value]) => `${key.trim()}=${(value ?? '').trim()}`);
}

export function areNodeSelectorMapsEqual(
  a?: Record<string, string> | null,
  b?: Record<string, string> | null,
): boolean {
  const keysA = Object.keys(a ?? {}).filter((k) => k.trim().length > 0);
  const keysB = Object.keys(b ?? {}).filter((k) => k.trim().length > 0);
  if (keysA.length !== keysB.length) {
    return false;
  }
  return keysA.every((k) => (a?.[k] ?? '').trim() === (b?.[k] ?? '').trim());
}

export function areTolerationListsEqual(
  a?: readonly K8sTolerationSpec[] | null,
  b?: readonly K8sTolerationSpec[] | null,
): boolean {
  const normA = normalizeTolerationSpecs(a ?? []);
  const normB = normalizeTolerationSpecs(b ?? []);
  if (normA.length !== normB.length) {
    return false;
  }
  const sig = (item: K8sTolerationSpec) =>
    `${item.key}\u0000${item.operator ?? ''}\u0000${item.value ?? ''}\u0000${item.effect ?? ''}`;
  const setA = new Set(normA.map(sig));
  return normB.every((item) => setA.has(sig(item)));
}
