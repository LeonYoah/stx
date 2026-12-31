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

import {Fragment} from 'react';
import * as ToggleGroup from '@radix-ui/react-toggle-group';
import {useTranslations} from 'next-intl';
import {Button} from '@/components/arc/button/button';
import {Tooltip} from '@/components/arc/tooltip/tooltip';
import {SelectItem} from '@/components/ui/select';
import type {SyncCuratedSection} from '@/lib/services/sync';

export const CURATED_SECTIONS = [
  'env',
  'source',
  'transform',
  'sink',
  'combo',
] as const satisfies readonly SyncCuratedSection[];

export function curatedSectionLabel(section: SyncCuratedSection) {
  return section === 'combo' ? 'job' : section;
}

function useCuratedSectionDescriptions() {
  const t = useTranslations('workbenchStudio');
  return {
    env: t('curatedEnv'),
    source: t('curatedSource'),
    transform: t('curatedTransform'),
    sink: t('curatedSink'),
    combo: t('curatedJob'),
  } satisfies Record<SyncCuratedSection, string>;
}

export function CuratedSectionOptions({compact = false}: {compact?: boolean}) {
  const t = useTranslations('workbenchStudio');
  const descriptions = useCuratedSectionDescriptions();
  return CURATED_SECTIONS.map((section) => (
    <SelectItem key={section} value={section}>
      {compact
        ? curatedSectionLabel(section)
        : t('curatedSectionOption', {
            term: curatedSectionLabel(section),
            description: descriptions[section],
          })}
    </SelectItem>
  ));
}

export function CuratedSectionFilter({
  value,
  onValueChange,
}: {
  value: string[];
  onValueChange: (value: string[]) => void;
}) {
  const t = useTranslations('workbenchStudio');
  const descriptions = useCuratedSectionDescriptions();
  return (
    <ToggleGroup.Root
      type='multiple'
      orientation='horizontal'
      aria-label={t('curatedSectionFilter')}
      value={value}
      onValueChange={onValueChange}
      className='@container flex min-w-0 items-center gap-0.5'
    >
      {CURATED_SECTIONS.map((section) => (
        <Fragment key={section}>
          {section === 'combo' && (
            <span
              aria-hidden='true'
              className='mx-0.5 h-3.5 w-px shrink-0 bg-border'
            />
          )}
          <Tooltip
            side='bottom'
            content={
              section === 'combo'
                ? t('curatedJobHint')
                : `${section} · ${descriptions[section]}`
            }
          >
            <ToggleGroup.Item value={section} asChild>
              <Button
                type='button'
                size='sm'
                variant='ghost'
                className='flex-auto rounded-md! px-0! text-[11px]! text-muted-foreground! aria-pressed:border-border! aria-pressed:bg-muted! aria-pressed:text-foreground! @[250px]:text-xs!'
              >
                {curatedSectionLabel(section)}
              </Button>
            </ToggleGroup.Item>
          </Tooltip>
        </Fragment>
      ))}
    </ToggleGroup.Root>
  );
}
