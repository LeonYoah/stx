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

import {getAppBasePath, withAppBasePath} from './app-path';

export type RuntimeVersionIssue =
  | {
      kind: 'frontend';
      bundleVersion: string;
      frontendVersion: string;
      backendVersion?: string;
    }
  | {
      kind: 'backend';
      bundleVersion?: string;
      frontendVersion: string;
      backendVersion: string;
    }
  | {
      kind: 'chunk';
      bundleVersion?: string;
      frontendVersion?: string;
      backendVersion?: string;
    };

export function normalizeRuntimeVersion(value: unknown): string {
  const version = typeof value === 'string' ? value.trim() : '';
  if (!version) {
    return '';
  }
  return /^v\d/i.test(version) ? version.slice(1) : version;
}

function isComparableRuntimeVersion(value: unknown): boolean {
  const version = normalizeRuntimeVersion(value);
  return version !== '' && version !== 'dev' && version !== 'unknown';
}

export function detectRuntimeVersionIssue(input: {
  bundleVersion?: string;
  frontendVersion?: string;
  backendVersion?: string;
}): RuntimeVersionIssue | null {
  const bundleVersion = normalizeRuntimeVersion(input.bundleVersion);
  const frontendVersion = normalizeRuntimeVersion(input.frontendVersion);
  const backendVersion = normalizeRuntimeVersion(input.backendVersion);

  if (
    isComparableRuntimeVersion(frontendVersion) &&
    isComparableRuntimeVersion(backendVersion) &&
    frontendVersion !== backendVersion
  ) {
    return {kind: 'backend', bundleVersion, frontendVersion, backendVersion};
  }

  if (
    isComparableRuntimeVersion(bundleVersion) &&
    isComparableRuntimeVersion(frontendVersion) &&
    bundleVersion !== frontendVersion
  ) {
    return {kind: 'frontend', bundleVersion, frontendVersion, backendVersion};
  }

  return null;
}

export function isChunkLoadError(error: unknown): boolean {
  const message =
    error instanceof Error ? `${error.name} ${error.message}` : error;
  return (
    typeof message === 'string' &&
    /ChunkLoadError|Loading (?:CSS )?chunk [^ ]+ failed|Failed to fetch dynamically imported module/i.test(
      message,
    )
  );
}

async function unregisterAppWorkers() {
  if (!navigator.serviceWorker) {
    return;
  }
  const registrations = await navigator.serviceWorker.getRegistrations();
  const scope = new URL(withAppBasePath('/'), window.location.origin).href;
  await Promise.allSettled(
    registrations
      .filter((registration) => registration.scope === scope)
      .map((registration) => registration.unregister()),
  );
}

async function clearAppCacheEntries() {
  if (!window.caches) {
    return;
  }
  const base = getAppBasePath();
  const names = await window.caches.keys();
  await Promise.allSettled(
    names.map(async (name) => {
      const cache = await window.caches.open(name);
      const requests = await cache.keys();
      await Promise.allSettled(
        requests.map(async (request) => {
          const {origin, pathname} = new URL(request.url);
          if (origin !== window.location.origin) {
            return;
          }
          const belongsToApp = base
            ? pathname === base || pathname.startsWith(`${base}/`)
            : pathname === '/' ||
              pathname === window.location.pathname ||
              pathname === '/version.json' ||
              pathname === '/api/v1/version' ||
              pathname.startsWith('/_next/') ||
              pathname.startsWith('/monaco/');
          if (belongsToApp) {
            await cache.delete(request);
          }
        }),
      );
    }),
  );
}

export async function clearRuntimeCaches() {
  await Promise.allSettled([unregisterAppWorkers(), clearAppCacheEntries()]);
}
