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
import {Loader2} from 'lucide-react';

import {Input} from '@/components/arc/input/input';
import {Select} from '@/components/arc/select/select';
import {HelpPopover, SoftChip} from '@/components/common/layout';
import services from '@/lib/services';
import type {JavaRuntimeCandidate} from '@/lib/services/installer/types';
import {
  pickDefaultJavaCandidate,
  resolveSeatunnelJavaRequirement,
  sortJavaCandidatesForVersion,
  type SeatunnelJavaCapabilitiesHint,
} from '@/lib/seatunnel-version';
import {cn} from '@/lib/utils';

const CUSTOM_VALUE = '__custom__';

export interface JavaHomePickerValue {

  javaHome: string;

  isCustom: boolean;

  isAutoPrefill?: boolean;
}

interface JavaHomePickerProps {
  hostId?: number | null;
  value: string;
  onChange: (next: JavaHomePickerValue) => void;

  preferredJavaHome?: string;
  disabled?: boolean;
  className?: string;
  id?: string;

  hideLabel?: boolean;

  hideAuto?: boolean;

  autoSelectFirst?: boolean;

  seatunnelVersion?: string;

  versionCapabilities?: SeatunnelJavaCapabilitiesHint | null;
}

export function JavaHomePicker({
  hostId,
  value,
  onChange,
  preferredJavaHome,
  disabled,
  className,
  id,
  hideLabel,
  autoSelectFirst = true,
  seatunnelVersion,
  versionCapabilities,
}: JavaHomePickerProps) {
  const t = useTranslations();
  const [candidates, setCandidates] = useState<JavaRuntimeCandidate[]>([]);
  const [loading, setLoading] = useState(false);
  const [customMode, setCustomMode] = useState(false);
  const [appliedInitial, setAppliedInitial] = useState(false);
  const [listLoaded, setListLoaded] = useState(false);
  const [loadError, setLoadError] = useState(false);

  const autoPrefilledValueRef = useRef<string | null>(null);

  const javaRequirement = useMemo(
    () => resolveSeatunnelJavaRequirement(seatunnelVersion, versionCapabilities),
    [seatunnelVersion, versionCapabilities],
  );
  const orderedCandidates = useMemo(
    () => sortJavaCandidatesForVersion(candidates, javaRequirement),
    [candidates, javaRequirement],
  );

  useEffect(() => {
    setAppliedInitial(false);
    setCustomMode(false);
    setCandidates([]);
    setListLoaded(false);
    setLoadError(false);
    autoPrefilledValueRef.current = null;
    if (!hostId) {
      return;
    }
    let cancelled = false;
    setLoading(true);
    void services.installer
      .listJavaRuntimes(hostId)
      .then((list) => {
        if (!cancelled) {
          setCandidates(list || []);
          setLoadError(false);
        }
      })
      .catch(() => {
        if (!cancelled) {
          setCandidates([]);
          setLoadError(true);
        }
      })
      .finally(() => {
        if (!cancelled) {
          setLoading(false);
          setListLoaded(true);
        }
      });
    return () => {
      cancelled = true;
    };
  }, [hostId]);

  useEffect(() => {
    if (appliedInitial || !listLoaded || loading) {
      return;
    }
    const preferred = (preferredJavaHome || '').trim();
    if (preferred) {
      const inList = candidates.some((c) => c.java_home === preferred);
      autoPrefilledValueRef.current = null;
      setCustomMode(!inList);
      if (value.trim() !== preferred) {
        onChange({javaHome: preferred, isCustom: !inList, isAutoPrefill: true});
      }
      setAppliedInitial(true);
      return;
    }
    if (value.trim()) {
      const inList = candidates.some((c) => c.java_home === value.trim());
      autoPrefilledValueRef.current = null;
      setCustomMode(!inList);
      setAppliedInitial(true);
      return;
    }
    if (autoSelectFirst && orderedCandidates.length > 0) {
      const best = pickDefaultJavaCandidate(orderedCandidates, javaRequirement);
      if (best) {
        setCustomMode(false);
        autoPrefilledValueRef.current = best.java_home;
        onChange({
          javaHome: best.java_home,
          isCustom: false,
          isAutoPrefill: true,
        });
      } else {
        autoPrefilledValueRef.current = null;
      }
      setAppliedInitial(true);
      return;
    }
    if (candidates.length === 0) {

      setCustomMode(true);
    }
    setAppliedInitial(true);
    // eslint-disable-next-line react-hooks/exhaustive-deps -- apply initial selection once per host/list load
  }, [appliedInitial, listLoaded, loading, preferredJavaHome, candidates, orderedCandidates, javaRequirement, autoSelectFirst]);

  useEffect(() => {
    if (
      !appliedInitial ||
      !listLoaded ||
      loading ||
      !autoSelectFirst ||
      preferredJavaHome?.trim()
    ) {
      return;
    }
    if (
      autoPrefilledValueRef.current === null ||
      value.trim() !== autoPrefilledValueRef.current
    ) {
      return;
    }
    const best = pickDefaultJavaCandidate(orderedCandidates, javaRequirement);
    const nextHome = best?.java_home ?? '';
    if (nextHome !== value.trim()) {
      autoPrefilledValueRef.current = nextHome || null;
      setCustomMode(false);
      onChange({
        javaHome: nextHome,
        isCustom: false,
        isAutoPrefill: true,
      });
    }
  }, [
    appliedInitial,
    listLoaded,
    loading,
    autoSelectFirst,
    preferredJavaHome,
    orderedCandidates,
    javaRequirement,
    value,
    onChange,
  ]);

  useEffect(() => {
    if (!value || !listLoaded) {
      return;
    }

    const inList = candidates.some((c) => c.java_home === value);
    setCustomMode(!inList);
  }, [value, candidates, listLoaded]);

  const selectValue = useMemo(() => {
    if (customMode) {
      return CUSTOM_VALUE;
    }
    if (!value) {
      return '';
    }
    if (candidates.some((c) => c.java_home === value)) {
      return value;
    }
    return CUSTOM_VALUE;
  }, [customMode, value, candidates]);

  const badgeLabel = customMode
    ? t('javaHome.badgeCustom')
    : value
      ? t('javaHome.badgeDetected')
      : '';

  const selectOptions = useMemo(
    () => [
      ...orderedCandidates.map((c) => ({
        value: c.java_home,
        label: t('javaHome.optionDetected', {
          path: c.java_home,
          version: c.version || t('javaHome.versionUnknown'),
        }),
      })),
      {value: CUSTOM_VALUE, label: t('javaHome.optionCustom')},
    ],
    [orderedCandidates, t],
  );

  const renderBadge = () => {
    if (!badgeLabel) {
      return null;
    }
    if (customMode) {
      return <SoftChip tone='blue'>{badgeLabel}</SoftChip>;
    }
    return <SoftChip tone='emerald'>{badgeLabel}</SoftChip>;
  };

  return (
    <div className={cn('space-y-2', className)}>
      {hideLabel ? (
        badgeLabel || loading ? (
          <div className='flex items-center gap-2'>
            {renderBadge()}
            {loading && (
              <Loader2 className='size-3.5 animate-spin text-muted-foreground' />
            )}
          </div>
        ) : null
      ) : (
        <div className='flex items-center gap-2'>
          <label
            htmlFor={id}
            className='text-xs font-medium text-foreground'
          >
            {t('javaHome.label')}
          </label>
          <HelpPopover label={t('javaHome.label')} content={t('javaHome.help')} />
          {renderBadge()}
          {loading && (
            <Loader2 className='size-3.5 animate-spin text-muted-foreground' />
          )}
        </div>
      )}
      <Select
        id={id}
        aria-label={t('javaHome.label')}
        className='font-mono text-xs'
        disabled={disabled || loading}
        value={selectValue}
        placeholder={t('javaHome.placeholder')}
        options={selectOptions}
        onValueChange={(next) => {
          autoPrefilledValueRef.current = null;
          if (next === CUSTOM_VALUE) {
            setCustomMode(true);
            onChange({javaHome: value || '', isCustom: true});
            return;
          }
          setCustomMode(false);
          onChange({javaHome: next, isCustom: false});
        }}
      />
      {customMode && (
        <Input
          label={t('javaHome.optionCustom')}
          className='font-mono text-xs'
          value={value}
          disabled={disabled}
          placeholder={t('javaHome.customPlaceholder')}
          onChange={(e) => {
            autoPrefilledValueRef.current = null;
            onChange({javaHome: e.target.value.trim(), isCustom: true});
          }}
        />
      )}
      {loadError && (
        <p
          className='text-[11px] text-amber-700 dark:text-amber-300'
          role='status'
        >
          {t('javaHome.loadFailed')}
        </p>
      )}
    </div>
  );
}

export default JavaHomePicker;
