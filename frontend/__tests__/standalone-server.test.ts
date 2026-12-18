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

import {once} from 'node:events';
import {
  createServer,
  type IncomingMessage,
  type ServerResponse,
} from 'node:http';
import {describe, expect, it} from 'vitest';
import {attachGateway, resolveMount} from '../scripts/standalone-server.mjs';

const marker = '/__mount__';

describe('standalone gateway routing', () => {
  it.each([
    ['/', undefined, '', '/'],
    ['/stx', undefined, '/stx', '/'],
    ['/stx/', undefined, '/stx', '/'],
    ['/clusters/stx/login', undefined, '', '/clusters/stx/login'],
    ['/notes/stx/readme', undefined, '', '/notes/stx/readme'],
    ['/plugins/stx', undefined, '', '/plugins/stx'],
    [
      '/stx/api/v1/clusters/7/webui/?lang=zh',
      undefined,
      '/stx',
      '/api/v1/clusters/7/webui?lang=zh',
    ],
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

describe('standalone HTTP gateway', () => {
  const mount = '/__stx_mount_8f91__';
  const template = '/_next/static/chunks/app/clusters/[id]/page.js';

  it('isolates mounted responses, rewrites headers and streams events', async () => {
    const server = createServer();
    function requestHandler(req: IncomingMessage, res: ServerResponse) {
      if (req.url === `${mount}/api/events`) {
        res.setHeader('Content-Type', 'text/event-stream');
        res.write(`data: ${req.headers['x-forwarded-prefix']}\n\n`);
        return;
      }
      res.setHeader('Vary', 'RSC');
      res.setHeader('Link', [
        `<${mount}/one>; rel=preload`,
        `<${mount}/two>; rel=preload`,
      ]);
      res.setHeader('Set-Cookie', [
        `a=1; Path=${mount}/`,
        `b=2; Path=${mount}/login`,
      ]);
      res.setHeader('ETag', '"old"');
      res.end(
        `${req.url} ${mount}/_next/image?url=${encodeURIComponent(mount + '/brand/logo.png')}`,
      );
    }
    attachGateway(server, {requestHandler}, mount, new Set([template]));
    server.listen(0, '127.0.0.1');
    try {
      await once(server, 'listening');
      const address = server.address();
      if (!address || typeof address === 'string') {
        throw new Error('Missing HTTP address');
      }
      const origin = `http://127.0.0.1:${address.port}`;
      await Promise.all(
        ['', '/stx', '/platform/data/stx', '/console'].map(async (prefix) => {
          const route =
            prefix === '/stx' ? template.replace('[id]', '%5Bid%5D') : '/login';
          const response =
            prefix === '/console'
              ? await fetch(origin + route, {
                  headers: {'X-Forwarded-Prefix': prefix},
                })
              : await fetch(origin + prefix + route);
          expect(response.status).toBe(200);
          expect(response.headers.get('vary')).toContain('RSC');
          expect(response.headers.get('vary')).toContain('X-Forwarded-Prefix');
          expect(response.headers.get('etag')).toBeNull();
          expect(response.headers.get('link')).toBe(
            `<${prefix}/one>; rel=preload, <${prefix}/two>; rel=preload`,
          );
          expect(response.headers.getSetCookie()).toEqual([
            `a=1; Path=${prefix}/`,
            `b=2; Path=${prefix}/login`,
          ]);
          expect(await response.text()).toBe(
            `${prefix}${route} ${prefix}/_next/image?url=${encodeURIComponent(prefix + '/brand/logo.png')}`,
          );
        }),
      );
      expect((await fetch(`${origin}/stx/_next/%ZZ`)).status).toBe(400);
      expect(
        (
          await fetch(`${origin}/login`, {
            headers: {'X-Forwarded-Prefix': '/../bad'},
          })
        ).status,
      ).toBe(400);
      for (const prefix of ['/stx', '/apps/console']) {
        const stream = await fetch(
          origin + (prefix === '/stx' ? '/stx/api/events' : '/api/events'),
          {
            headers:
              prefix === '/stx' ? {} : {'X-Forwarded-Prefix': prefix + '/'},
            signal: AbortSignal.timeout(3000),
          },
        );
        const reader = stream.body?.getReader();
        expect(new TextDecoder().decode((await reader?.read())?.value)).toBe(
          `data: ${prefix}\n\n`,
        );
        await reader?.cancel();
      }
    } finally {
      server.close();
      server.closeAllConnections();
    }
  });

  it('keeps an already internal image source at the root', () => {
    const url =
      '/_next/image?url=%2F__stx_mount_8f91__%2Fbrand%2Flogo.png&w=64';
    expect(resolveMount(url, undefined, mount)?.internalURL).toBe(mount + url);
  });
});
