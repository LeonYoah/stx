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

import {afterEach, describe, expect, it, vi} from 'vitest';
import {
  clearRuntimeCaches,
  detectRuntimeVersionIssue,
  isChunkLoadError,
  normalizeRuntimeVersion,
} from '../runtime-version';

describe('runtime version checks', () => {
  it('normalizes release prefixes and ignores development values', () => {
    expect(normalizeRuntimeVersion(' v1.7.1 ')).toBe('1.7.1');
    expect(
      detectRuntimeVersionIssue({
        bundleVersion: 'dev',
        frontendVersion: '1.7.1',
        backendVersion: '1.7.1',
      }),
    ).toBeNull();
  });

  it('detects a stale frontend bundle when the servers agree', () => {
    expect(
      detectRuntimeVersionIssue({
        bundleVersion: '1.7.0',
        frontendVersion: '1.7.1',
        backendVersion: '1.7.1',
      }),
    ).toEqual({
      kind: 'frontend',
      bundleVersion: '1.7.0',
      frontendVersion: '1.7.1',
      backendVersion: '1.7.1',
    });
  });

  it('prioritizes a deployment mismatch over a stale bundle', () => {
    expect(
      detectRuntimeVersionIssue({
        bundleVersion: '1.6.0',
        frontendVersion: '1.7.1',
        backendVersion: '1.7.0',
      }),
    ).toEqual({
      kind: 'backend',
      bundleVersion: '1.6.0',
      frontendVersion: '1.7.1',
      backendVersion: '1.7.0',
    });
  });

  it('recognizes dynamic chunk failures', () => {
    expect(isChunkLoadError(new Error('Loading chunk 123 failed'))).toBe(true);
    expect(isChunkLoadError('ordinary request failed')).toBe(false);
  });
});

describe('runtime cache cleanup', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    vi.unstubAllEnvs();
    window.history.replaceState({}, '', '/');
  });

  it.each(['', '/stx'])('only clears app entries under %s/', async (base) => {
    vi.stubEnv('NEXT_PUBLIC_BASE_PATH', base);
    window.history.replaceState({}, '', `${base}/workbench?task=1`);
    const origin = window.location.origin;
    const own = [
      '/',
      '/workbench?task=2',
      '/_next/static/old.js',
      '/monaco/vs/loader.js',
      '/version.json',
    ].map((path) => ({url: origin + base + path}));
    const others = [
      {url: `${origin}/stx-other/page`},
      {url: `https://example.org${base}/version.json`},
    ];
    const remove = vi.fn();
    vi.stubGlobal('caches', {
      keys: async () => ['mixed'],
      open: async () => ({
        keys: async () => [...own, ...others],
        delete: remove,
      }),
    });
    const unregister = vi.fn();
    const unregisterOther = vi.fn();
    vi.stubGlobal('navigator', {
      serviceWorker: {
        getRegistrations: async () => [
          {scope: `${origin}${base}/`, unregister},
          {scope: `${origin}/stx-other/`, unregister: unregisterOther},
        ],
      },
    });

    await clearRuntimeCaches();

    expect(remove.mock.calls.map(([request]) => request)).toEqual(own);
    expect(unregister).toHaveBeenCalledOnce();
    expect(unregisterOther).not.toHaveBeenCalled();
  });

  it('allows refresh even when storage access is blocked', async () => {
    vi.stubGlobal('caches', {
      keys: vi.fn().mockRejectedValue(new Error('denied')),
    });
    vi.stubGlobal('navigator', {});
    await expect(clearRuntimeCaches()).resolves.toBeUndefined();
  });
});
