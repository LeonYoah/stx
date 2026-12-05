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

import type {ReactNode} from 'react';
import {useTranslations} from 'next-intl';
import {Loader2} from 'lucide-react';

import {TruncatedText} from '@/components/common/layout';
import {cn} from '@/lib/utils';

export type NodeJavaRuntimeView =
  | {status: 'loading'}
  | {
      status: 'ok';
      version?: number;
      version_string?: string;
      java_home?: string;
    }
  | {status: 'error'};

interface NodeJavaHomeCellProps {

  configuredJavaHome?: string;
  runtime?: NodeJavaRuntimeView;
  className?: string;
  'data-testid'?: string;
}

export function NodeJavaHomeCell({
  configuredJavaHome,
  runtime,
  className,
  'data-testid': testId,
}: NodeJavaHomeCellProps) {
  const t = useTranslations();
  const resolvedRuntimePath =
    runtime?.status === 'ok' ? runtime.java_home?.trim() || '' : '';
  const effectivePath = configuredJavaHome?.trim() || resolvedRuntimePath;
  const pathLabel = effectivePath || t('javaHome.badgeAuto');

  let versionLine: ReactNode = null;
  if (!runtime || runtime.status === 'loading') {
    versionLine = (
      <span className='inline-flex items-center gap-1 text-muted-foreground'>
        <Loader2 className='size-3.5 animate-spin' />
        {t('javaHome.versionLoading')}
      </span>
    );
  } else if (runtime.status === 'ok') {
    const ver =
      (runtime.version_string && runtime.version_string.trim()) ||
      (runtime.version && runtime.version > 0 ? String(runtime.version) : '');
    if (ver) {
      versionLine = (
        <span className='text-muted-foreground'>
          {t('javaHome.effectiveVersionValue', {version: ver})}
        </span>
      );
    } else {
      versionLine = (
        <span className='text-muted-foreground'>
          {t('javaHome.versionUnavailable')}
        </span>
      );
    }
  } else {
    versionLine = (
      <span className='text-muted-foreground'>
        {t('javaHome.versionUnavailable')}
      </span>
    );
  }

  const runtimeVer =
    runtime?.status === 'ok'
      ? (runtime.version_string && runtime.version_string.trim()) ||
        (runtime.version && runtime.version > 0 ? String(runtime.version) : '')
      : '';
  const tooltipVersionText = runtimeVer
    ? t('javaHome.effectiveVersionValue', {version: runtimeVer})
    : '';
  const hasExplicitPath = Boolean(effectivePath);

  return (
    <div
      className={cn('space-y-0.5 font-mono text-xs max-w-[260px]', className)}
      data-testid={testId}
    >
      <TruncatedText
        text={pathLabel}
        mode={hasExplicitPath ? 'path' : 'end'}
        mono
        copyable={hasExplicitPath}
        alwaysTooltip
        tooltip={
          <div className='space-y-0.5'>
            <div className='font-mono text-xs'>{pathLabel}</div>
            {tooltipVersionText ? (
              <div className='text-[11px] opacity-80'>{tooltipVersionText}</div>
            ) : null}
          </div>
        }
      />
      <div className='truncate text-[10px] leading-tight'>{versionLine}</div>
    </div>
  );
}

export default NodeJavaHomeCell;
