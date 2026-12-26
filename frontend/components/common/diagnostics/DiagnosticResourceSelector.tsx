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
import {ChevronDown, Loader2, ShieldAlert, SlidersHorizontal} from 'lucide-react';
import {useTranslations} from 'next-intl';
import services from '@/lib/services';
import {useAuth} from '@/hooks/use-auth';
import {getClusterCapabilities} from '@/lib/cluster-capabilities';
import {cn} from '@/lib/utils';
import type {
  DiagnosticsClusterOption,
  DiagnosticsResourceCode,
  DiagnosticsResourceDefinition,
  DiagnosticsResourceParams,
} from '@/lib/services/diagnostics';
import {Badge} from '@/components/ui/badge';
import {Checkbox} from '@/components/arc/checkbox/checkbox';
import {DisabledReasonTooltip} from '@/components/common/DisabledReasonTooltip';
import {isProduction} from '@/components/common/sync/environment';
import {
  DiagnosticResourceInlineFields,
  hasCustomResourceParams,
  RESOURCES_WITH_INLINE_PARAMS,
} from './ResourceAdvancedFields';
import {localizeDiagnosticsText} from './text-utils';

const APP_SUPPORTED_DIAGNOSTICS_RESOURCES: DiagnosticsResourceCode[] = [
  'config_snapshot',
  'alert_snapshot',
  'error_context',
  'process_events',
];

export function resolveSupportedDiagnosticsResourceSet(
  clusterOption?: DiagnosticsClusterOption | null,
  supportedResources?: DiagnosticsResourceCode[] | null,
): Set<DiagnosticsResourceCode> | null {
  if (supportedResources && supportedResources.length > 0) {
    return new Set(supportedResources);
  }
  if (
    clusterOption?.supported_resources &&
    clusterOption.supported_resources.length > 0
  ) {
    return new Set(clusterOption.supported_resources);
  }
  if (clusterOption?.infra_type) {
    const caps = getClusterCapabilities(clusterOption.infra_type);
    if (caps.isApplication) {
      return new Set(APP_SUPPORTED_DIAGNOSTICS_RESOURCES);
    }
  }
  return null;
}

type DiagnosticResourceSelectorProps = {
  selectedResources: DiagnosticsResourceCode[];
  onChange: (resources: DiagnosticsResourceCode[]) => void;
  resourceParams?: DiagnosticsResourceParams;
  onResourceParamsChange?: (value: DiagnosticsResourceParams) => void;
  clusterOption?: DiagnosticsClusterOption | null;
  supportedResources?: DiagnosticsResourceCode[] | null;
  disabled?: boolean;
  className?: string;
};

export function DiagnosticResourceSelector({
  selectedResources,
  onChange,
  resourceParams,
  onResourceParamsChange,
  clusterOption,
  supportedResources,
  disabled = false,
  className,
}: DiagnosticResourceSelectorProps) {
  const t = useTranslations('diagnosticsCenter.resourceSelector');
  const tp = useTranslations('diagnosticsCenter.resourceParams');
  const liveT = useTranslations('diagnosticsCenter.live');
  const {user} = useAuth();
  const [resources, setResources] = useState<DiagnosticsResourceDefinition[]>(
    [],
  );
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState('');
  const [expandedAdvanced, setExpandedAdvanced] = useState<
    Record<string, boolean>
  >({});
  const defaultsAppliedRef = useRef(false);

  const allowedSet = useMemo(
    () =>
      resolveSupportedDiagnosticsResourceSet(clusterOption, supportedResources),
    [clusterOption, supportedResources],
  );

  useEffect(() => {
    let active = true;
    const loadResources = async () => {
      setLoading(true);
      const result = await services.diagnostics.listResourcesSafe();
      if (!active) {
        return;
      }
      if (!result.success || !result.data) {
        setLoadError(result.error || t('loadError'));
        setResources([]);
      } else {
        setLoadError('');
        setResources(result.data.filter((resource) => resource.bundle_allowed));
      }
      setLoading(false);
    };
    void loadResources();
    return () => {
      active = false;
    };
  }, [t]);

  useEffect(() => {
    if (
      defaultsAppliedRef.current ||
      resources.length === 0 ||
      selectedResources.length > 0
    ) {
      return;
    }
    defaultsAppliedRef.current = true;
    onChange(
      resources
        .filter(
          (resource) =>
            resource.default_selected &&
            (!allowedSet || allowedSet.has(resource.code)),
        )
        .map((resource) => resource.code),
    );
  }, [allowedSet, onChange, resources, selectedResources.length]);

  useEffect(() => {
    if (!allowedSet || selectedResources.length === 0) {
      return;
    }
    const next = selectedResources.filter((code) => allowedSet.has(code));
    if (next.length !== selectedResources.length) {
      onChange(next);
    }
  }, [allowedSet, onChange, selectedResources]);

  const toggleResource = useCallback(
    (resource: DiagnosticsResourceDefinition, checked: boolean) => {
      const clusterUnsupported = Boolean(
        allowedSet && !allowedSet.has(resource.code),
      );
      if (
        disabled ||
        clusterUnsupported ||
        (resource.admin_only && !user?.is_admin)
      ) {
        return;
      }
      if (checked) {
        onChange([...new Set([...selectedResources, resource.code])]);
        return;
      }
      onChange(selectedResources.filter((code) => code !== resource.code));
    },
    [allowedSet, disabled, onChange, selectedResources, user?.is_admin],
  );

  if (loading) {
    return (
      <div className='flex min-h-24 items-center justify-center rounded-lg border bg-muted/10 text-xs text-muted-foreground'>
        <Loader2 className='mr-2 h-4 w-4 animate-spin' />
        {t('loading')}
      </div>
    );
  }

  if (loadError) {
    return (
      <div className='rounded-lg border border-destructive/30 bg-destructive/5 p-3 text-xs text-destructive'>
        {loadError}
      </div>
    );
  }

  const isProdTarget = isProduction(clusterOption);

  return (
    <div className={cn('space-y-2', className)}>
      <div className='flex justify-end text-xs text-muted-foreground'>
        <span className='whitespace-nowrap tabular-nums'>
          {t('selectedCount', {count: selectedResources.length})}
        </span>
      </div>
      <div className='grid gap-2 sm:grid-cols-2'>
        {resources.map((resource) => {
          const checked = selectedResources.includes(resource.code);
          const adminLocked = resource.admin_only && !user?.is_admin;
          const clusterUnsupported = Boolean(
            allowedSet && !allowedSet.has(resource.code),
          );
          const itemDisabled = disabled || adminLocked || clusterUnsupported;
          const disabledReason = clusterUnsupported
            ? t('unsupportedClusterTooltip')
            : adminLocked
              ? t('adminOnlyTooltip')
              : undefined;
          const isChecked = checked && !clusterUnsupported;
          const showInlineParams =
            isChecked &&
            Boolean(onResourceParamsChange) &&
            RESOURCES_WITH_INLINE_PARAMS.has(resource.code);
          const threadDumpCorrelated =
            resource.code === 'thread_cpu' &&
            Boolean(resourceParams?.with_thread_dump);
          const effectiveRisk = threadDumpCorrelated ? 'R1' : resource.risk;
          const showRiskImpact =
            resource.code === 'thread_dump' ||
            resource.code === 'jvm_dump' ||
            threadDumpCorrelated;
          const effectiveImpact = threadDumpCorrelated
            ? liveT('withThreadDumpHint')
            : localizeDiagnosticsText(resource.impact);
          const isAdvancedExpanded = Boolean(expandedAdvanced[resource.code]);
          const isCustomized = hasCustomResourceParams(
            resource.code,
            resourceParams,
          );
          const checkboxId = `diagnostic-resource-${resource.code}`;
          const cardContent = (
            <div
              key={resource.code}
              className={cn(
                'rounded-lg border p-3 transition-colors',
                isChecked && 'border-primary/50 bg-primary/5',
                isChecked &&
                  isProdTarget &&
                  showRiskImpact &&
                  'border-rose-300/80 bg-rose-50/40 dark:border-rose-800/70 dark:bg-rose-950/20',
                showInlineParams && 'sm:col-span-2',
                itemDisabled && 'opacity-60',
                !itemDisabled && 'hover:bg-muted/30',
              )}
            >
              <div className='flex items-start gap-2.5'>
                <Checkbox
                  id={checkboxId}
                  checked={isChecked}
                  disabled={itemDisabled}
                  onCheckedChange={(value) =>
                    toggleResource(resource, value === true)
                  }
                  aria-label={localizeDiagnosticsText(resource.title)}
                  className='mt-0.5'
                />
                <label
                  htmlFor={checkboxId}
                  className={cn(
                    'min-w-0 flex-1 space-y-1',
                    !itemDisabled && 'cursor-pointer',
                  )}
                >
                  <span className='flex flex-wrap items-center gap-1.5'>
                    <span className='text-xs font-medium text-foreground'>
                      {localizeDiagnosticsText(resource.title)}
                    </span>
                    {resource.code === 'thread_dump' || threadDumpCorrelated ? (
                      <Badge
                        variant='secondary'
                        className='h-5 px-1.5 text-[10px]'
                        data-testid={`diagnostic-resource-risk-${resource.code}`}
                      >
                        {effectiveRisk === 'R1'
                          ? t('briefPause')
                          : effectiveRisk}
                      </Badge>
                    ) : null}
                    {resource.code === 'jvm_dump' ? (
                      <Badge
                        variant='destructive'
                        className='h-5 px-1.5 text-[10px]'
                      >
                        {t('highRiskFullGC')}
                      </Badge>
                    ) : null}
                    {resource.admin_only && resource.code !== 'jvm_dump' ? (
                      <Badge
                        variant='destructive'
                        className='h-5 px-1.5 text-[10px]'
                      >
                        <ShieldAlert className='mr-1 size-3.5' />
                        {t('adminOnly')}
                      </Badge>
                    ) : null}
                    {clusterUnsupported ? (
                      <Badge
                        variant='secondary'
                        className='h-5 px-1.5 text-[10px]'
                        data-testid={`diagnostic-resource-unsupported-${resource.code}`}
                      >
                        {t('unsupportedForCluster')}
                      </Badge>
                    ) : null}
                  </span>
                  <span className='block text-[11px] leading-4 text-muted-foreground'>
                    {localizeDiagnosticsText(resource.description)}
                  </span>
                  {showRiskImpact ? (
                    <span
                      className={cn(
                        'block text-[11px] leading-4',
                        resource.code === 'jvm_dump' || isProdTarget
                          ? 'text-destructive'
                          : 'text-amber-700 dark:text-amber-300',
                      )}
                    >
                      {isProdTarget
                        ? t('prodStwWarning')
                        : effectiveImpact}
                    </span>
                  ) : null}
                </label>
              </div>
              {showInlineParams && onResourceParamsChange ? (
                <div className='mt-2.5 border-t border-border/40 pt-2.5 pl-6'>
                  <button
                    type='button'
                    data-testid={`diagnostics-resource-advanced-toggle-${resource.code}`}
                    onClick={() =>
                      setExpandedAdvanced((prev) => ({
                        ...prev,
                        [resource.code]: !prev[resource.code],
                      }))
                    }
                    className='inline-flex items-center gap-1.5 text-xs text-muted-foreground hover:text-foreground'
                  >
                    <SlidersHorizontal className='size-3.5' />
                    <span>{tp('title')}</span>
                    <span className='text-[11px] text-muted-foreground/80'>
                      · {isCustomized ? tp('customized') : tp('summary')}
                    </span>
                    <ChevronDown
                      className={cn(
                        'size-3.5 transition-transform',
                        isAdvancedExpanded && 'rotate-180',
                      )}
                    />
                  </button>
                  {isAdvancedExpanded ? (
                    <div className='mt-2.5'>
                      <DiagnosticResourceInlineFields
                        code={resource.code}
                        value={resourceParams}
                        onChange={onResourceParamsChange}
                        disabled={itemDisabled}
                      />
                    </div>
                  ) : null}
                </div>
              ) : null}
            </div>
          );
          if (disabledReason) {
            return (
              <DisabledReasonTooltip key={resource.code} reason={disabledReason}>
                {cardContent}
              </DisabledReasonTooltip>
            );
          }
          return cardContent;
        })}
      </div>
    </div>
  );
}
