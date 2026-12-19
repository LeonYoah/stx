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

import {useTranslations} from 'next-intl';
import {useEffect, useState} from 'react';
import {Button} from '@/components/arc/button/button';
import {CapabilityService} from '@/lib/services/capability';
import {withAppBasePath} from '@/lib/app-path';
import {
  detectRuntimeVersionIssue,
  isChunkLoadError,
  clearRuntimeCaches,
  type RuntimeVersionIssue,
} from '@/lib/runtime-version';

const bundleVersion = process.env.NEXT_PUBLIC_APP_VERSION || '';

function issueText(
  issue: RuntimeVersionIssue,
  translate: (key: string, values?: Record<string, string>) => string,
): string {
  if (issue.kind === 'frontend') {
    return translate('frontendStale', {
      bundleVersion: issue.bundleVersion,
      frontendVersion: issue.frontendVersion,
    });
  }
  if (issue.kind === 'backend') {
    return translate('backendMismatch', {
      frontendVersion: issue.frontendVersion,
      backendVersion: issue.backendVersion,
    });
  }
  return translate('chunkLoadFailed');
}

export function RuntimeVersionGuard() {
  const t = useTranslations('runtimeVersion');
  const common = useTranslations('common');
  const [issue, setIssue] = useState<RuntimeVersionIssue | null>(null);

  useEffect(() => {
    let latest = 0;
    let pendingChunkFailure = false;
    async function checkVersions(chunkFailed = false) {
      pendingChunkFailure ||= chunkFailed;
      const id = ++latest;
      const [frontendVersion, backendVersion] = await Promise.all([
        CapabilityService.getFrontendVersion().catch(() => undefined),
        CapabilityService.getVersion()
          .then((info) => info?.version)
          .catch(() => undefined),
      ]);
      if (id !== latest) {
        return;
      }
      const showChunkFailure = pendingChunkFailure;
      pendingChunkFailure = false;
      const detected = detectRuntimeVersionIssue({
        bundleVersion,
        frontendVersion,
        backendVersion,
      });
      setIssue((current) => {
        if (
          current?.kind === 'backend' &&
          (!frontendVersion || !backendVersion)
        ) {
          return current;
        }
        if (detected) {
          return detected;
        }
        if (showChunkFailure || current?.kind === 'chunk') {
          return {kind: 'chunk'};
        }
        return frontendVersion ? null : current;
      });
    }
    const handleVisibilityChange = () => {
      if (document.visibilityState === 'visible') {
        void checkVersions();
      }
    };
    const handleError = (event: ErrorEvent) => {
      const script = event.target;
      if (
        isChunkLoadError(event.error) ||
        isChunkLoadError(event.message) ||
        (script instanceof HTMLScriptElement &&
          script.src.startsWith(
            window.location.origin + withAppBasePath('/_next/static/chunks/'),
          ))
      ) {
        void checkVersions(true);
      }
    };
    const handleRejection = (event: PromiseRejectionEvent) => {
      if (isChunkLoadError(event.reason)) {
        void checkVersions(true);
      }
    };
    void checkVersions();
    document.addEventListener('visibilitychange', handleVisibilityChange);
    window.addEventListener('error', handleError, true);
    window.addEventListener('unhandledrejection', handleRejection);
    return () => {
      ++latest;
      document.removeEventListener('visibilitychange', handleVisibilityChange);
      window.removeEventListener('error', handleError, true);
      window.removeEventListener('unhandledrejection', handleRejection);
    };
  }, []);

  if (!issue) {
    return null;
  }

  const refresh = async () => {
    await clearRuntimeCaches();
    const url = new URL(window.location.href);
    url.searchParams.set('__stx_reload', String(Date.now()));
    window.location.replace(url.toString());
  };

  return (
    <div
      role='alert'
      data-testid='runtime-version-warning'
      className='fixed inset-x-3 top-3 z-[10000] mx-auto flex max-w-3xl flex-wrap items-center gap-3 rounded-[var(--radius-panel)] border border-border bg-popover px-4 py-3 text-sm text-popover-foreground shadow-lg'
    >
      <span className='min-w-0 flex-[1_1_20rem] tabular-nums [overflow-wrap:anywhere]'>
        {issueText(issue, t)}
      </span>
      <div className='ml-auto flex flex-wrap gap-2'>
        <Button
          type='button'
          variant='ghost'
          size='sm'
          onClick={() => setIssue(null)}
        >
          {common('close')}
        </Button>
        {issue.kind !== 'backend' && (
          <Button
            type='button'
            variant='secondary'
            size='sm'
            onClick={() => void refresh()}
          >
            {t('refresh')}
          </Button>
        )}
      </div>
    </div>
  );
}
