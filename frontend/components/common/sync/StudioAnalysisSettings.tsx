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

import {AnimatedSettingsIcon as Settings} from '@/components/icons/animated';
import {useTranslations} from 'next-intl';
import {useEffect, useRef, useState} from 'react';

import {Button} from '@/components/ui/button';
import {Input} from '@/components/ui/input';
import {Popover, PopoverContent, PopoverTrigger} from '@/components/ui/popover';
import {cn} from '@/lib/utils';

const DEFAULT_PARALLELISM = 4;
const MIN_PARALLELISM = 1;
const MAX_PARALLELISM = 16;

function normalizeParallelism(value: unknown) {
  const parsed = Number(value);
  if (!Number.isFinite(parsed)) {
    return DEFAULT_PARALLELISM;
  }
  return Math.max(
    MIN_PARALLELISM,
    Math.min(MAX_PARALLELISM, Math.trunc(parsed)),
  );
}

export function StudioAnalysisSettings({
  value,
  disabled = false,
  compact = false,
  open,
  onOpenChange,
  onChange,
}: {
  value?: unknown;
  disabled?: boolean;
  compact?: boolean;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onChange: (value: number | null) => void;
}) {
  const t = useTranslations('workbenchStudio');
  const effectiveValue = normalizeParallelism(value);
  const [draft, setDraft] = useState(String(effectiveValue));
  const wasOpenRef = useRef(false);

  useEffect(() => {
    if (open && !wasOpenRef.current) {
      setDraft(String(effectiveValue));
    }
    wasOpenRef.current = open;
  }, [effectiveValue, open]);

  const updateValue = (raw: string) => {
    setDraft(raw);
    if (raw.trim() === '') {
      return;
    }
    const parsed = Number(raw);
    if (!Number.isFinite(parsed)) {
      return;
    }
    const normalized = normalizeParallelism(parsed);
    onChange(normalized === DEFAULT_PARALLELISM ? null : normalized);
  };

  return (
    <Popover open={open} onOpenChange={onOpenChange}>
      <PopoverTrigger asChild>
        {compact ? (
          <span className='inline-flex size-0 overflow-hidden' />
        ) : (
          <button
            type='button'
            disabled={disabled}
            aria-label={t('analysisSettings')}
            className={cn(
              'inline-flex h-8 items-center gap-1 rounded-md border border-border/60 px-2 text-xs text-muted-foreground transition-colors',
              'hover:bg-accent hover:text-foreground disabled:opacity-50',
            )}
          >
            <Settings className='size-3.5' />
            <span className='font-mono'>{effectiveValue}×</span>
          </button>
        )}
      </PopoverTrigger>
      <PopoverContent align='end' className='w-64 p-3'>
        <div className='space-y-3'>
          <div className='space-y-1'>
            <div className='text-sm font-medium'>{t('analysisSettings')}</div>
            <p className='text-xs leading-5 text-muted-foreground'>
              {t('analysisParallelismDesc')}
            </p>
          </div>
          <label className='block space-y-1.5'>
            <span className='text-xs font-medium text-muted-foreground'>
              {t('analysisParallelism')}
            </span>
            <Input
              type='number'
              min={MIN_PARALLELISM}
              max={MAX_PARALLELISM}
              step={1}
              value={draft}
              disabled={disabled}
              onBlur={() => setDraft(String(effectiveValue))}
              onChange={(event) => updateValue(event.target.value)}
            />
          </label>
          <div className='flex items-center justify-between gap-2'>
            <span className='text-[11px] text-muted-foreground'>
              {t('analysisParallelismRange', {
                min: MIN_PARALLELISM,
                max: MAX_PARALLELISM,
                defaultValue: DEFAULT_PARALLELISM,
              })}
            </span>
            <Button
              type='button'
              size='sm'
              variant='ghost'
              disabled={disabled || effectiveValue === DEFAULT_PARALLELISM}
              onClick={() => {
                setDraft(String(DEFAULT_PARALLELISM));
                onChange(null);
              }}
            >
              {t('analysisParallelismReset')}
            </Button>
          </div>
        </div>
      </PopoverContent>
    </Popover>
  );
}
