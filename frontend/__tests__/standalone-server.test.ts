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

import {describe, expect, it} from 'vitest';
import {resolveMount} from '../scripts/standalone-server.mjs';

const marker = '/__mount__';

describe('standalone gateway routing', () => {
  it.each([
    ['/', undefined, '', '/'],
    ['/stx', undefined, '/stx', '/'],
    ['/stx/', undefined, '/stx', '/'],
    ['/stx2/login', undefined, '', '/stx2/login'],
    [
      '/platform/data/stx/clusters/4',
      undefined,
      '/platform/data/stx',
      '/clusters/4',
    ],
    ['/dashboard?_rsc=a%2Bb', '/stx', '/stx', '/dashboard?_rsc=a%2Bb'],
    ['/stx/login?redirect=%2Fsync', '/stx/', '/stx', '/login?redirect=%2Fsync'],
    [
      '/monaco/vs/loader.js',
      '/apps/console',
      '/apps/console',
      '/monaco/vs/loader.js',
    ],
    [
      '/api/v1/plugins/stx/download',
      undefined,
      '',
      '/api/v1/plugins/stx/download',
    ],
    [
      '/stx/api/v1/diagnostics/tasks/278/events/stream?lang=zh',
      undefined,
      '/stx',
      '/api/v1/diagnostics/tasks/278/events/stream?lang=zh',
    ],
    [
      '/login?redirect=/stx/dashboard',
      undefined,
      '',
      '/login?redirect=/stx/dashboard',
    ],
  ] as const)('maps %s with prefix %s', (url, forwarded, prefix, internal) => {
    expect(resolveMount(url, forwarded, marker)).toMatchObject({
      prefix,
      internalURL: marker + (internal === '/' ? '' : internal),
    });
  });

  it.each([
    '//bad.host',
    '/a/../b',
    '/./app',
    '/x%2fy',
    '/x\\y',
    '/x"',
    '/x, /y',
    '/x?y',
    'https://bad.host',
  ])('rejects invalid forwarded prefix %s', (value) => {
    expect(resolveMount('/login', value, marker)).toBeNull();
  });

  it.each(['', '/stx', '/platform/data/stx'])(
    'maps the image source under %s to the internal path',
    (prefix) => {
      const query = new URLSearchParams({
        url: `${prefix}/brand/stx-mark.png`,
        w: '64',
        q: '75',
      });
      const result = resolveMount(`/_next/image?${query}`, prefix, marker);
      expect(result?.internalURL).toBe(
        `${marker}/_next/image?url=%2F__mount__%2Fbrand%2Fstx-mark.png&w=64&q=75`,
      );
    },
  );

  it('does not rewrite unrelated or repeated image URLs', () => {
    for (const query of [
      'url=%2Fother%2Fbrand%2Flogo.png',
      'url=%2Fstx%2Fbrand%2Fa.png&url=b',
      'url=%2F%2Fexample.org',
    ]) {
      const url = `/_next/image?${query}`;
      expect(resolveMount(url, '/stx', marker)?.internalURL).toBe(marker + url);
    }
  });
});
