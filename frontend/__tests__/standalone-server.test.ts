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
import {readdirSync} from 'node:fs';
import {
  createServer,
  type IncomingMessage,
  type ServerResponse,
} from 'node:http';
import {join, sep} from 'node:path';
import {describe, expect, it, onTestFinished} from 'vitest';
import {attachGateway, resolveMount} from '../scripts/standalone-server.mjs';

const marker = '/__mount__';

describe('standalone gateway routing', () => {
  it('recognizes the top-level routes of every App Router page', () => {
    const files = readdirSync(join(__dirname, '../app'), {
      recursive: true,
      encoding: 'utf8',
    });
    const roots = new Set<string>();
    for (const file of files) {
      if (!file.endsWith(`${sep}page.tsx`)) {
        continue;
      }
      const root = file
        .split(sep)
        .slice(0, -1)
        .find((part) => !part.startsWith('('));
      if (root) {
        roots.add(root);
      }
    }
    expect(roots.size).toBeGreaterThan(0);
    for (const root of roots) {
      expect(resolveMount(`/stx/${root}`, undefined, marker)?.route).toBe(
        `/${root}`,
      );
      expect(resolveMount(`/${root}/stx`, undefined, marker)?.prefix).toBe('');
    }
  });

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

  async function startGateway(
    requestHandler: (req: IncomingMessage, res: ServerResponse) => void,
  ) {
    const server = createServer();
    attachGateway(server, {requestHandler}, mount, new Set([template]));
    onTestFinished(() => {
      server.close();
      server.closeAllConnections();
    });
    server.listen(0, '127.0.0.1');
    await once(server, 'listening');
    const address = server.address();
    if (!address || typeof address === 'string') {
      throw new Error('Missing HTTP address');
    }
    return `http://127.0.0.1:${address.port}`;
  }

  it('keeps redirects on the public mount and leaves external targets alone', async () => {
    const external = `https://example.org${mount}/other`;
    function requestHandler(req: IncomingMessage, res: ServerResponse) {
      const url = req.url ?? '';
      if (url === `${mount}/api/external`) {
        res.writeHead(302, {Location: external}).end();
        return;
      }
      const destination = url.replace(/\/(?=\?|$)/, '');
      if (destination !== url) {
        res.statusCode = 308;
        res.setHeader('Location', destination);
        res.setHeader('Refresh', `0;url=${destination}`);
        res.end(destination);
        return;
      }
      res.end(url.slice(mount.length));
    }
    const origin = await startGateway(requestHandler);
    const query = '?tag=a%2Bb&lang=en&lang=zh';
    for (const prefix of ['', '/stx', '/platform/data/stx', '/apps/console']) {
      const stripped = prefix === '/apps/console';
      const headers: Record<string, string> = stripped
        ? {'X-Forwarded-Prefix': prefix}
        : {};
      const base = stripped ? origin : origin + prefix;
      for (const path of [
        '/api/v1/clusters/7/webui/sub',
        '/api/v1/clusters',
        '/monaco',
      ]) {
        const response = await fetch(`${base}${path}/${query}`, {
          redirect: 'manual',
          headers,
        });
        const target = prefix + path + query;
        expect(response.status).toBe(308);
        expect(response.headers.get('location')).toBe(target);
        expect(response.headers.get('refresh')).toBe(`0;url=${target}`);
        expect(response.headers.get('vary')).toContain('X-Forwarded-Prefix');
        expect(await response.text()).toBe(target);
        const follow = await fetch(origin + response.headers.get('location'), {
          headers,
          redirect: 'manual',
        });
        expect(follow.status).toBe(200);
        expect(await follow.text()).toBe(path + query);
      }
      const webUI = await fetch(`${base}/api/v1/clusters/7/webui/`, {
        headers,
        redirect: 'manual',
      });
      expect(webUI.status).toBe(200);
      expect(await webUI.text()).toBe('/api/v1/clusters/7/webui');
    }
    const response = await fetch(`${origin}/stx/api/external`, {
      redirect: 'manual',
    });
    expect(response.status).toBe(302);
    expect(response.headers.get('location')).toBe(external);
  });

  it('uses prefix-scoped ETags for successful template resources', async () => {
    let requestCount = 0;
    function requestHandler(req: IncomingMessage, res: ServerResponse) {
      requestCount += 1;
      res.statusCode = 200;
      res.setHeader('Cache-Control', 'public, max-age=31536000, immutable');
      res.setHeader('ETag', '"next"');
      res.end(`template ${req.url}`);
    }
    const origin = await startGateway(requestHandler);

    const first = await fetch(`${origin}/stx${template}`);
    const firstETag = first.headers.get('etag');
    if (!firstETag) {
      throw new Error('Missing template ETag');
    }
    expect(first.status).toBe(200);
    expect(firstETag).toMatch(/^"[a-f0-9]{64}"$/);
    expect(first.headers.get('cache-control')).toBe('private, no-cache');
    expect(first.headers.get('cache-control')).not.toContain('immutable');
    expect(first.headers.get('vary')).toContain('X-Forwarded-Prefix');
    expect(await first.text()).toBe(`template /stx${template}`);

    const cached = await fetch(`${origin}/stx${template}`, {
      headers: {'If-None-Match': `"other", W/${firstETag}`},
    });
    expect(cached.status).toBe(304);
    expect(cached.headers.get('etag')).toBe(firstETag);
    expect(cached.headers.get('cache-control')).toBe('private, no-cache');
    expect(cached.headers.get('vary')).toContain('X-Forwarded-Prefix');
    expect(await cached.text()).toBe('');
    expect(requestCount).toBe(1);

    const cachedHead = await fetch(`${origin}/stx${template}`, {
      method: 'HEAD',
      headers: {'If-None-Match': firstETag},
    });
    expect(cachedHead.status).toBe(304);
    expect(cachedHead.headers.get('etag')).toBe(firstETag);
    expect(requestCount).toBe(1);

    const otherPrefix = '/platform/data/stx';
    const otherPrefixHead = await fetch(`${origin}${otherPrefix}${template}`, {
      method: 'HEAD',
    });
    const otherPrefixETag = otherPrefixHead.headers.get('etag');
    if (!otherPrefixETag) {
      throw new Error('Missing prefixed template HEAD ETag');
    }
    expect(otherPrefixHead.status).toBe(200);
    expect(otherPrefixETag).not.toBe(firstETag);
    expect(await otherPrefixHead.text()).toBe('');

    const otherPrefixCachedGet = await fetch(
      `${origin}${otherPrefix}${template}`,
      {headers: {'If-None-Match': otherPrefixETag}},
    );
    expect(otherPrefixCachedGet.status).toBe(304);
    expect(otherPrefixCachedGet.headers.get('etag')).toBe(otherPrefixETag);
    expect(requestCount).toBe(2);

    const changedPrefix = await fetch(`${origin}${otherPrefix}${template}`, {
      headers: {'If-None-Match': firstETag},
    });
    expect(changedPrefix.status).toBe(200);
    expect(changedPrefix.headers.get('etag')).toBe(otherPrefixETag);
    expect(changedPrefix.headers.get('cache-control')).toBe(
      'private, no-cache',
    );
    expect(await changedPrefix.text()).toBe(
      `template ${otherPrefix}${template}`,
    );
    expect(requestCount).toBe(3);
  });

  it('keeps cold template HEAD ETags consistent with GET responses', async () => {
    let requestCount = 0;
    function requestHandler(req: IncomingMessage, res: ServerResponse) {
      requestCount += 1;
      res.statusCode = 200;
      res.setHeader('Cache-Control', 'public, max-age=31536000, immutable');
      res.end(`template ${req.url}`);
    }
    const origin = await startGateway(requestHandler);

    const head = await fetch(`${origin}/stx${template}`, {method: 'HEAD'});
    const headETag = head.headers.get('etag');
    if (!headETag) {
      throw new Error('Missing template HEAD ETag');
    }
    expect(head.status).toBe(200);
    expect(headETag).toMatch(/^"[a-f0-9]{64}"$/);
    expect(await head.text()).toBe('');

    const cachedGet = await fetch(`${origin}/stx${template}`, {
      headers: {'If-None-Match': headETag},
    });
    expect(cachedGet.status).toBe(304);
    expect(cachedGet.headers.get('etag')).toBe(headETag);
    expect(await cachedGet.text()).toBe('');
    expect(requestCount).toBe(1);

    const get = await fetch(`${origin}/stx${template}`);
    expect(get.status).toBe(200);
    expect(get.headers.get('etag')).toBe(headETag);
    expect(await get.text()).toBe(`template /stx${template}`);
    expect(requestCount).toBe(2);
  });

  it('keeps HTML and version responses uncached without ETags', async () => {
    function requestHandler(req: IncomingMessage, res: ServerResponse) {
      res.statusCode = 200;
      res.setHeader('Cache-Control', 'public, max-age=31536000, immutable');
      res.setHeader('ETag', '"next"');
      res.end(req.url);
    }
    const origin = await startGateway(requestHandler);

    for (const path of [
      '/stx/login',
      '/stx/version.json',
      '/stx/api/v1/version',
    ]) {
      const response = await fetch(origin + path);
      expect(response.status).toBe(200);
      expect(response.headers.get('etag')).toBeNull();
      expect(response.headers.get('cache-control')).toBe(
        'no-store, no-cache, must-revalidate',
      );
    }
  });

  it('does not add template cache headers to non-200 responses', async () => {
    function requestHandler(_req: IncomingMessage, res: ServerResponse) {
      res.statusCode = 404;
      res.setHeader('Cache-Control', 'public, max-age=31536000, immutable');
      res.setHeader('ETag', '"next"');
      res.end('missing');
    }
    const origin = await startGateway(requestHandler);
    const response = await fetch(`${origin}/stx${template}`);

    expect(response.status).toBe(404);
    expect(response.headers.get('etag')).toBeNull();
    expect(response.headers.get('cache-control')).toBeNull();
    expect(await response.text()).toBe('missing');
  });

  it('isolates mounted responses, rewrites headers and streams events', async () => {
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
    const origin = await startGateway(requestHandler);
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
        if (route === template.replace('[id]', '%5Bid%5D')) {
          expect(response.headers.get('etag')).toMatch(/^"[a-f0-9]{64}"$/);
          expect(response.headers.get('cache-control')).toBe(
            'private, no-cache',
          );
        } else {
          expect(response.headers.get('etag')).toBeNull();
        }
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
  });

  it('keeps an already internal image source at the root', () => {
    const url =
      '/_next/image?url=%2F__stx_mount_8f91__%2Fbrand%2Flogo.png&w=64';
    expect(resolveMount(url, undefined, mount)?.internalURL).toBe(mount + url);
  });
});
