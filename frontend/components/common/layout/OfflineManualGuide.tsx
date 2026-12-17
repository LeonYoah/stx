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

import {useState} from 'react';
import {ChevronDown, ChevronRight} from 'lucide-react';
import {useTranslations} from 'next-intl';
import {CopyButton} from '@/components/arc/copy-button/copy-button';
import {cn} from '@/lib/utils';

export interface OfflineManualGuideProps {
  serverPath?: string;
  examples: string[];
  cliCommand: string;
  className?: string;
}

export function OfflineManualGuide({
  serverPath,
  examples,
  cliCommand,
  className,
}: OfflineManualGuideProps) {
  const t = useTranslations('common.offlineManualGuide');
  const [open, setOpen] = useState(false);

  return (
    <div className={cn('rounded-lg border border-border/70 bg-muted/20', className)}>
      <button
        type='button'
        className='flex w-full items-center gap-2 px-3 py-2 text-left text-xs font-medium text-foreground'
        aria-expanded={open}
        onClick={() => setOpen((value) => !value)}
      >
        {open ? <ChevronDown className='size-3.5' /> : <ChevronRight className='size-3.5' />}
        {t('title')}
      </button>
      {open ? (
        <div className='space-y-2 border-t border-border/60 px-3 py-3 text-xs text-muted-foreground'>
          {serverPath ? (
            <div className='flex items-center justify-between gap-2'>
              <span className='min-w-0 truncate font-mono'>{serverPath}</span>
              <CopyButton value={serverPath} label={t('copyPath')} />
            </div>
          ) : null}
          <div className='space-y-1'>
            <div>{t('naming')}</div>
            {examples.map((example) => (
              <div key={example} className='truncate font-mono'>{example}</div>
            ))}
          </div>
          <div className='flex items-center justify-between gap-2'>
            <span className='min-w-0 truncate font-mono'>{cliCommand}</span>
            <CopyButton value={cliCommand} label={t('copyCommand')} />
          </div>
        </div>
      ) : null}
    </div>
  );
}
