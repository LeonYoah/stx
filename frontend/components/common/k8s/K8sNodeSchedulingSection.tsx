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

import {useEffect, useMemo, useRef, useState} from 'react';
import {useTranslations} from 'next-intl';
import {
  Check,
  ChevronDown,
  ChevronRight,
  CircleCheck,
  Plus,
  Trash2,
  TriangleAlert,
} from 'lucide-react';
import {Button} from '@/components/arc/button/button';
import {Checkbox} from '@/components/arc/checkbox/checkbox';
import {Input} from '@/components/arc/input/input';
import {Select} from '@/components/arc/select/select';
import {NeutralChip} from '@/components/common/layout';
import services from '@/lib/services';
import type {
  K8sNodeSchedulingCatalog,
  K8sNodeTaintOption,
  K8sTolerationSpec,
} from '@/lib/services/host/types';
import {
  K8sResourceCombobox,
  type K8sResourceComboboxOption,
} from './K8sResourceCombobox';
import {
  deduplicateNodeSelectorPairs,
  formatTaintLabel,
  hasMatchingToleration,
  matchSchedulingNodes,
  mergeTolerations,
  parseNodeSelectorPairs,
  taintToToleration,
  tolerationMatchesTaint,
} from './k8s-node-scheduling-utils';

export interface K8sNodeSchedulingValue {
  split_node_scheduling: boolean;
  node_selector_pairs: string[];
  master_node_selector_pairs: string[];
  worker_node_selector_pairs: string[];
  tolerations: K8sTolerationSpec[];
  master_tolerations: K8sTolerationSpec[];
  worker_tolerations: K8sTolerationSpec[];
}

interface K8sNodeSchedulingSectionProps {
  hostId: number;
  separated: boolean;
  value: K8sNodeSchedulingValue;
  onChange: (patch: Partial<K8sNodeSchedulingValue>) => void;
}

const ANY_EFFECT_SENTINEL = '__any__';

function NodeMatchFeedback({
  catalog,
  pairs,
  tolerations,
  onAddTolerations,
  testId,
}: {
  catalog: K8sNodeSchedulingCatalog | null;
  pairs: string[];
  tolerations: K8sTolerationSpec[];
  onAddTolerations: (additions: K8sTolerationSpec[]) => void;
  testId: string;
}) {
  const t = useTranslations();

  const parsed = useMemo(() => parseNodeSelectorPairs(pairs), [pairs]);
  const hasSelector = Object.keys(parsed.map).length > 0;

  const summary = useMemo(() => {
    if (!catalog?.available || !hasSelector || parsed.invalid.length > 0) {
      return null;
    }
    return matchSchedulingNodes(catalog.nodes, parsed.map, tolerations);
  }, [catalog, hasSelector, parsed.invalid.length, parsed.map, tolerations]);

  if (!summary) {
    return null;
  }

  if (summary.matchedSchedulable > 0) {
    return (
      <div
        className='flex flex-wrap items-center gap-x-2 gap-y-1 text-xs'
        data-testid={testId}
      >
        <span className='inline-flex items-center gap-1 text-emerald-700 dark:text-emerald-400 tabular-nums'>
          <CircleCheck className='size-3.5 shrink-0' aria-hidden />
          {t('cluster.k8s.nodeMatchReady', {
            matched: summary.matchedSchedulable,
            total: summary.totalSchedulable,
          })}
        </span>
        {summary.matchedBlockedByTaint > 0 && summary.untoleratedTaints.length > 0 ? (
          <Button
            type='button'
            size='sm'
            variant='ghost'
            onClick={() => onAddTolerations(summary.untoleratedTaints)}
            data-testid={`${testId}-add-taints`}
          >
            {t('cluster.k8s.nodeMatchAddBlockedTaints', {
              count: summary.matchedBlockedByTaint,
            })}
          </Button>
        ) : null}
      </div>
    );
  }

  if (summary.matchedBlockedByTaint > 0 && summary.untoleratedTaints.length > 0) {
    const taintPreview = summary.untoleratedTaints
      .slice(0, 2)
      .map((item) => formatTaintLabel(item))
      .join(', ');
    return (
      <div
        className='flex flex-wrap items-center justify-between gap-2 rounded-md bg-amber-500/10 px-2.5 py-1.5 text-xs text-amber-800 dark:text-amber-300'
        data-testid={testId}
      >
        <span className='inline-flex min-w-0 items-center gap-1.5'>
          <TriangleAlert className='size-3.5 shrink-0' aria-hidden />
          <span className='min-w-0'>
            {t('cluster.k8s.nodeMatchBlockedByTaint', {
              count: summary.matchedBlockedByTaint,
              taints: taintPreview,
            })}
          </span>
        </span>
        <Button
          type='button'
          size='sm'
          variant='secondary'
          onClick={() => onAddTolerations(summary.untoleratedTaints)}
          data-testid={`${testId}-add-taints`}
        >
          {t('cluster.k8s.addMatchingTolerations')}
        </Button>
      </div>
    );
  }

  return (
    <div
      className='inline-flex items-center gap-1.5 text-xs text-amber-700 dark:text-amber-400'
      data-testid={testId}
    >
      <TriangleAlert className='size-3.5 shrink-0' aria-hidden />
      <span>{t('cluster.k8s.nodeMatchZeroWarning')}</span>
    </div>
  );
}

function TolerationEditorList({
  title,
  rows,
  discoveredTaints,
  onChange,
  testIdPrefix,
}: {
  title?: string;
  rows: K8sTolerationSpec[];
  discoveredTaints: K8sNodeTaintOption[];
  onChange: (next: K8sTolerationSpec[]) => void;
  testIdPrefix: string;
}) {
  const t = useTranslations();

  const effectOptions = useMemo(
    () => [
      {value: 'NoSchedule', label: 'NoSchedule'},
      {value: 'PreferNoSchedule', label: 'PreferNoSchedule'},
      {value: 'NoExecute', label: 'NoExecute'},
      {value: ANY_EFFECT_SENTINEL, label: t('cluster.k8s.tolerationAnyEffect')},
    ],
    [t],
  );

  const operatorOptions = useMemo(
    () => [
      {value: 'Equal', label: 'Equal'},
      {value: 'Exists', label: 'Exists'},
    ],
    [],
  );

  const handleToggleDiscoveredTaint = (taint: K8sNodeTaintOption) => {
    if (hasMatchingToleration(rows, taint)) {
      onChange(rows.filter((item) => !tolerationMatchesTaint(item, taint)));
      return;
    }
    onChange(mergeTolerations(rows, [taintToToleration(taint)]));
  };

  return (
    <div className='space-y-2' data-testid={testIdPrefix}>
      <div className='flex flex-wrap items-center justify-between gap-2'>
        {title ? (
          <span className='text-xs font-medium text-foreground'>{title}</span>
        ) : (
          <span className='text-xs text-muted-foreground'>
            {t('cluster.k8s.tolerationsHint')}
          </span>
        )}
        <Button
          type='button'
          size='sm'
          variant='ghost'
          data-testid={`${testIdPrefix}-add`}
          onClick={() =>
            onChange([
              ...rows,
              {
                key: '',
                operator: 'Equal',
                value: '',
                effect: 'NoSchedule',
              },
            ])
          }
        >
          <Plus className='size-3.5' aria-hidden />
          {t('cluster.k8s.addToleration')}
        </Button>
      </div>

      {discoveredTaints.length > 0 ? (
        <div className='flex flex-wrap items-center gap-1.5'>
          <span className='text-xs text-muted-foreground'>
            {t('cluster.k8s.clusterTaintsQuickPick')}
          </span>
          {discoveredTaints.map((taint) => {
            const label = formatTaintLabel(taint);
            const active = hasMatchingToleration(rows, taint);
            return (
              <button
                key={`${taint.key}|${taint.value ?? ''}|${taint.effect}`}
                type='button'
                aria-pressed={active}
                onClick={() => handleToggleDiscoveredTaint(taint)}
                className={`inline-flex max-w-full items-center gap-1 rounded-full border px-2 py-0.5 font-mono text-xs transition-colors ${
                  active
                    ? 'border-emerald-500/40 bg-emerald-500/10 text-emerald-700 hover:bg-emerald-500/15 dark:text-emerald-400'
                    : 'border-border/80 bg-muted/40 text-foreground hover:border-border hover:bg-muted/70'
                }`}
                data-testid={`${testIdPrefix}-preset-${taint.key}`}
              >
                {active ? (
                  <Check className='size-3 shrink-0' aria-hidden />
                ) : (
                  <Plus className='size-3 shrink-0' aria-hidden />
                )}
                <span className='truncate'>{label}</span>
                <span className='shrink-0 font-sans text-[11px] text-muted-foreground tabular-nums'>
                  ({taint.node_count})
                </span>
              </button>
            );
          })}
        </div>
      ) : null}

      {rows.map((row, idx) => {
        const op = row.operator === 'Exists' ? 'Exists' : 'Equal';
        const effectVal = row.effect || ANY_EFFECT_SENTINEL;
        return (
          <div
            key={`${testIdPrefix}-row-${idx}`}
            className='grid grid-cols-1 gap-2 sm:grid-cols-[minmax(0,1fr)_96px_minmax(0,1fr)_160px_auto] sm:items-center'
          >
            <Input
              aria-label={t('cluster.k8s.tolerationKeyAria')}
              value={row.key}
              placeholder='dedicated'
              className='font-mono text-xs'
              data-testid={`${testIdPrefix}-key-${idx}`}
              onChange={(e) =>
                onChange(
                  rows.map((item, i) =>
                    i === idx ? {...item, key: e.target.value} : item,
                  ),
                )
              }
            />
            <Select
              aria-label={t('cluster.k8s.tolerationOperatorAria')}
              value={op}
              options={operatorOptions}
              data-testid={`${testIdPrefix}-operator-${idx}`}
              onValueChange={(nextOp) =>
                onChange(
                  rows.map((item, i) =>
                    i === idx
                      ? {
                          ...item,
                          operator: nextOp === 'Exists' ? 'Exists' : 'Equal',
                          value: nextOp === 'Exists' ? '' : item.value ?? '',
                        }
                      : item,
                  ),
                )
              }
            />
            <Input
              aria-label={t('cluster.k8s.tolerationValueAria')}
              value={op === 'Exists' ? '' : row.value ?? ''}
              disabled={op === 'Exists'}
              placeholder={op === 'Exists' ? '-' : 'seatunnel'}
              className='font-mono text-xs'
              data-testid={`${testIdPrefix}-value-${idx}`}
              onChange={(e) =>
                onChange(
                  rows.map((item, i) =>
                    i === idx ? {...item, value: e.target.value} : item,
                  ),
                )
              }
            />
            <Select
              aria-label={t('cluster.k8s.tolerationEffectAria')}
              value={effectVal}
              options={effectOptions}
              data-testid={`${testIdPrefix}-effect-${idx}`}
              onValueChange={(nextEffect) =>
                onChange(
                  rows.map((item, i) =>
                    i === idx
                      ? {
                          ...item,
                          effect:
                            nextEffect === ANY_EFFECT_SENTINEL
                              ? ''
                              : (nextEffect as K8sTolerationSpec['effect']),
                        }
                      : item,
                  ),
                )
              }
            />
            <Button
              type='button'
              size='md'
              variant='ghost'
              iconOnly
              aria-label={t('cluster.k8s.removeToleration')}
              data-testid={`${testIdPrefix}-remove-${idx}`}
              onClick={() => onChange(rows.filter((_, i) => i !== idx))}
            >
              <Trash2 className='size-3.5 text-muted-foreground' aria-hidden />
            </Button>
          </div>
        );
      })}
    </div>
  );
}

export function K8sNodeSchedulingSection({
  hostId,
  separated,
  value,
  onChange,
}: K8sNodeSchedulingSectionProps) {
  const t = useTranslations();
  const [catalog, setCatalog] = useState<K8sNodeSchedulingCatalog | null>(null);
  const [loading, setLoading] = useState(false);
  const [tolerationsOpen, setTolerationsOpen] = useState(false);
  const reqSeqRef = useRef(0);

  useEffect(() => {
    if (!hostId) {
      setCatalog(null);
      setLoading(false);
      return;
    }
    const seq = ++reqSeqRef.current;
    const controller = new AbortController();
    setLoading(true);
    void services.host
      .getK8sNodeSchedulingSafe(hostId, {signal: controller.signal})
      .then((res) => {
        if (seq !== reqSeqRef.current) {
          return;
        }
        setCatalog(res);
      })
      .finally(() => {
        if (seq === reqSeqRef.current) {
          setLoading(false);
        }
      });
    return () => controller.abort();
  }, [hostId]);

  const labelOptions = useMemo<K8sResourceComboboxOption[]>(() => {
    if (!catalog?.available) {
      return [];
    }
    return catalog.labels.map((item) => ({
      value: item.pair,
      label: `${item.pair} · ${t('cluster.k8s.nodeCountShort', {count: item.node_count})}`,
    }));
  }, [catalog, t]);

  const splitActive = separated && value.split_node_scheduling;

  const unifiedError = useMemo(() => {
    const parsed = parseNodeSelectorPairs(value.node_selector_pairs);
    return parsed.invalid.length > 0
      ? t('cluster.k8s.nodeSelectorInvalidFormat', {
          values: parsed.invalid.join(', '),
        })
      : undefined;
  }, [value.node_selector_pairs, t]);

  const masterError = useMemo(() => {
    const parsed = parseNodeSelectorPairs(value.master_node_selector_pairs);
    return parsed.invalid.length > 0
      ? t('cluster.k8s.nodeSelectorInvalidFormat', {
          values: parsed.invalid.join(', '),
        })
      : undefined;
  }, [value.master_node_selector_pairs, t]);

  const workerError = useMemo(() => {
    const parsed = parseNodeSelectorPairs(value.worker_node_selector_pairs);
    return parsed.invalid.length > 0
      ? t('cluster.k8s.nodeSelectorInvalidFormat', {
          values: parsed.invalid.join(', '),
        })
      : undefined;
  }, [value.worker_node_selector_pairs, t]);

  const activeTolerationCount = splitActive
    ? value.master_tolerations.filter((item) => item.key.trim()).length +
      value.worker_tolerations.filter((item) => item.key.trim()).length
    : value.tolerations.filter((item) => item.key.trim()).length;

  const handleToggleSplit = (nextSplit: boolean) => {
    if (nextSplit) {
      const seedMaster =
        value.master_node_selector_pairs.length > 0
          ? value.master_node_selector_pairs
          : value.node_selector_pairs;
      const seedWorker =
        value.worker_node_selector_pairs.length > 0
          ? value.worker_node_selector_pairs
          : value.node_selector_pairs;
      const seedMasterTols =
        value.master_tolerations.length > 0
          ? value.master_tolerations
          : value.tolerations;
      const seedWorkerTols =
        value.worker_tolerations.length > 0
          ? value.worker_tolerations
          : value.tolerations;
      onChange({
        split_node_scheduling: true,
        master_node_selector_pairs: seedMaster,
        worker_node_selector_pairs: seedWorker,
        master_tolerations: seedMasterTols,
        worker_tolerations: seedWorkerTols,
      });
    } else {
      const fallbackPairs =
        value.node_selector_pairs.length > 0
          ? value.node_selector_pairs
          : value.master_node_selector_pairs;
      const fallbackTols =
        value.tolerations.length > 0
          ? value.tolerations
          : value.master_tolerations;
      onChange({
        split_node_scheduling: false,
        node_selector_pairs: fallbackPairs,
        tolerations: fallbackTols,
      });
    }
  };

  const fallbackDescription =
    !loading && catalog && !catalog.available
      ? t('cluster.k8s.nodeSchedulingNoPermissionHint')
      : undefined;

  const discoveredTaints = catalog?.available ? catalog.taints : [];

  return (
    <div
      className='space-y-3 border-t-[0.5px] border-border/80 pt-4'
      data-testid='k8s-node-scheduling-section'
    >
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <div className='flex flex-wrap items-center gap-2'>
          <span className='text-sm font-medium text-foreground'>
            {t('cluster.k8s.nodeSchedulingTitle')}
          </span>
          {catalog?.available ? (
            <span className='text-xs text-muted-foreground tabular-nums'>
              {t('cluster.k8s.nodeCountShort', {count: catalog.node_count})}
            </span>
          ) : null}
        </div>
        {separated ? (
          <Checkbox
            label={t('cluster.k8s.splitNodeSchedulingLabel')}
            checked={value.split_node_scheduling}
            onCheckedChange={(checked) => handleToggleSplit(checked === true)}
            data-testid='k8s-split-node-scheduling-toggle'
          />
        ) : null}
      </div>

      {splitActive ? (
        <div className='grid grid-cols-1 gap-3 sm:grid-cols-2'>
          <div className='space-y-1.5'>
            <K8sResourceCombobox
              mode='multiple'
              label={t('cluster.k8s.masterNodeSelectorLabel')}
              description={
                fallbackDescription ?? t('cluster.k8s.masterNodeSelectorProxyHint')
              }
              error={masterError}
              loading={loading}
              options={labelOptions}
              value={value.master_node_selector_pairs}
              onChange={(next) =>
                onChange({
                  master_node_selector_pairs: deduplicateNodeSelectorPairs(next),
                })
              }
              placeholder='workload=seatunnel-master'
              inputClassName='font-mono text-xs'
              data-testid='k8s-master-node-selector'
            />
            <NodeMatchFeedback
              catalog={catalog}
              pairs={value.master_node_selector_pairs}
              tolerations={value.master_tolerations}
              onAddTolerations={(additions) => {
                onChange({
                  master_tolerations: mergeTolerations(
                    value.master_tolerations,
                    additions,
                  ),
                });
                setTolerationsOpen(true);
              }}
              testId='k8s-master-node-match'
            />
          </div>

          <div className='space-y-1.5'>
            <K8sResourceCombobox
              mode='multiple'
              label={t('cluster.k8s.workerNodeSelectorLabel')}
              description={fallbackDescription}
              error={workerError}
              loading={loading}
              options={labelOptions}
              value={value.worker_node_selector_pairs}
              onChange={(next) =>
                onChange({
                  worker_node_selector_pairs: deduplicateNodeSelectorPairs(next),
                })
              }
              placeholder='workload=seatunnel-worker'
              inputClassName='font-mono text-xs'
              data-testid='k8s-worker-node-selector'
            />
            <NodeMatchFeedback
              catalog={catalog}
              pairs={value.worker_node_selector_pairs}
              tolerations={value.worker_tolerations}
              onAddTolerations={(additions) => {
                onChange({
                  worker_tolerations: mergeTolerations(
                    value.worker_tolerations,
                    additions,
                  ),
                });
                setTolerationsOpen(true);
              }}
              testId='k8s-worker-node-match'
            />
          </div>
        </div>
      ) : (
        <div className='space-y-1.5'>
          <K8sResourceCombobox
            mode='multiple'
            label={t('cluster.k8s.nodeSelectorLabel')}
            description={
              fallbackDescription ?? t('cluster.k8s.nodeSelectorUnifiedHint')
            }
            error={unifiedError}
            loading={loading}
            options={labelOptions}
            value={value.node_selector_pairs}
            onChange={(next) =>
              onChange({
                node_selector_pairs: deduplicateNodeSelectorPairs(next),
              })
            }
            placeholder='workload=seatunnel'
            inputClassName='font-mono text-xs'
            data-testid='k8s-node-selector'
          />
          <NodeMatchFeedback
            catalog={catalog}
            pairs={value.node_selector_pairs}
            tolerations={value.tolerations}
            onAddTolerations={(additions) => {
              onChange({
                tolerations: mergeTolerations(value.tolerations, additions),
              });
              setTolerationsOpen(true);
            }}
            testId='k8s-node-match'
          />
        </div>
      )}

      <div className='pt-0.5'>
        <button
          type='button'
          aria-expanded={tolerationsOpen}
          className='inline-flex items-center gap-1.5 text-xs text-muted-foreground hover:text-foreground'
          onClick={() => setTolerationsOpen((open) => !open)}
          data-testid='k8s-tolerations-toggle'
        >
          {tolerationsOpen ? (
            <ChevronDown className='size-3.5' aria-hidden />
          ) : (
            <ChevronRight className='size-3.5' aria-hidden />
          )}
          <span>{t('cluster.k8s.tolerationsToggle')}</span>
          {activeTolerationCount > 0 ? (
            <NeutralChip className='tabular-nums'>
              {activeTolerationCount}
            </NeutralChip>
          ) : null}
        </button>

        {tolerationsOpen ? (
          <div
            className='mt-3 space-y-3 border-t-[0.5px] border-border/80 pt-3'
            data-testid='k8s-tolerations-panel'
          >
            {splitActive ? (
              <>
                <TolerationEditorList
                  title={t('cluster.k8s.masterTolerationsLabel')}
                  rows={value.master_tolerations}
                  discoveredTaints={discoveredTaints}
                  onChange={(next) => onChange({master_tolerations: next})}
                  testIdPrefix='k8s-master-tolerations'
                />
                <div className='border-t-[0.5px] border-border/80 pt-3'>
                  <TolerationEditorList
                    title={t('cluster.k8s.workerTolerationsLabel')}
                    rows={value.worker_tolerations}
                    discoveredTaints={discoveredTaints}
                    onChange={(next) => onChange({worker_tolerations: next})}
                    testIdPrefix='k8s-worker-tolerations'
                  />
                </div>
              </>
            ) : (
              <TolerationEditorList
                rows={value.tolerations}
                discoveredTaints={discoveredTaints}
                onChange={(next) => onChange({tolerations: next})}
                testIdPrefix='k8s-tolerations'
              />
            )}
          </div>
        ) : null}
      </div>
    </div>
  );
}
