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

import {createHash} from 'node:crypto';
import {createServer} from 'node:http';
import {createRequire} from 'node:module';
import {dirname} from 'node:path';
import {fileURLToPath} from 'node:url';

const require = createRequire(import.meta.url);
const pageRoot =
  /^\/(admin|audit-logs|callback|clusters|commands|dashboard|diagnostics|e2e-lab|hosts|login|monitoring|packages|plugins|sync|system-upgrade|workbench)(?:\/|$)/;
const passThrough =
  /^\/(api|monaco|brand|favicon|icons|fonts|cursors|_next)(\/|$)|^\/(favicon\.ico|version\.json)$/;
const mountPattern = /^(?:\/(?!\.{1,2}(?:\/|$))[a-zA-Z0-9._~-]+)*$/;
const templateCacheControl = 'private, no-cache';
const noStoreCacheControl = 'no-store, no-cache, must-revalidate';
const versionRoutes = new Set(['/version.json', '/api/v1/version']);
const obsoleteHeaders = new Set([
  'content-length',
  'etag',
  'last-modified',
  'accept-ranges',
]);

function createContentDigest(content) {
  return createHash('sha256').update(content).digest('hex');
}

function createTemplateETag(contentDigest, prefix) {
  return `"${createHash('sha256')
    .update(contentDigest)
    .update('\0')
    .update(prefix)
    .digest('hex')}"`;
}

function normalizeEntityTag(value) {
  const tag = value.trim();
  return tag.startsWith('W/') ? tag.slice(2) : tag;
}

function matchesIfNoneMatch(value, etag) {
  if (!value) {
    return false;
  }
  const expected = normalizeEntityTag(etag);
  const values = Array.isArray(value) ? value : [value];
  return values
    .flatMap((entry) => entry.split(','))
    .some((entry) => {
      const candidate = normalizeEntityTag(entry);
      return candidate === '*' || candidate === expected;
    });
}

function inferMount(path) {
  if (passThrough.test(path) || pageRoot.test(path)) {
    return '';
  }
  const candidate = path.match(/^.*?\/stx(?=\/|$)/)?.[0];
  if (!candidate) {
    return '';
  }
  const suffix = path.slice(candidate.length);
  return !suffix ||
    suffix === '/' ||
    pageRoot.test(suffix) ||
    passThrough.test(suffix)
    ? candidate
    : '';
}

export function resolveMount(url, forwarded, marker) {
  const [path] = url.split('?', 1);
  if (!path.startsWith('/') || path.includes('//') || path.includes('\\')) {
    return null;
  }
  const prefix =
    forwarded === undefined ? inferMount(path) : forwarded.replace(/\/$/, '');
  if (!mountPattern.test(prefix)) {
    return null;
  }
  const retained = path === prefix || path.startsWith(`${prefix}/`);
  const route = (retained ? path.slice(prefix.length) : path) || '/';
  let assetPath;
  try {
    assetPath = decodeURI(route);
  } catch {
    return null;
  }
  let search = url.slice(path.length);
  if (route === '/_next/image') {
    const params = new URLSearchParams(search);
    const image = params.get('url');
    if (
      image?.startsWith(`${prefix}/`) &&
      !image.startsWith('//') &&
      !image.startsWith(`${marker}/`) &&
      params.getAll('url').length === 1
    ) {
      params.set('url', marker + image.slice(prefix.length));
      search = `?${params}`;
    }
  }
  const internalPath = route.replace(
    /^(\/api\/v1\/clusters\/\d+\/webui)\/$/,
    '$1',
  );
  return {
    prefix,
    route,
    assetPath,
    redirect:
      internalPath.endsWith('/') && passThrough.test(internalPath)
        ? prefix + internalPath.slice(0, -1) + search
        : null,
    internalURL: marker + (route === '/' ? '' : internalPath) + search,
  };
}

export async function startServer() {
  const dir = dirname(fileURLToPath(import.meta.url));
  process.env.NODE_ENV = 'production';
  process.chdir(dir);
  const {config} = require('./.next/required-server-files.json');
  const marker = config.basePath;
  const templates = new Set(require('./mount-assets.json'));
  process.env.__NEXT_PRIVATE_STANDALONE_CONFIG = JSON.stringify({
    ...config,
    compress: false,
  });
  const hostname = process.env.HOSTNAME || '0.0.0.0';
  const port = Number(process.env.PORT) || 3000;
  process.env.__NEXT_PRIVATE_ORIGIN = `http://${hostname.includes(':') ? `[${hostname}]` : hostname}:${port}`;
  const {getRequestHandlers} = require('next/dist/server/lib/start-server');
  const server = createServer();
  const handlers = await getRequestHandlers({
    dir,
    hostname,
    port,
    isDev: false,
    server,
  });

  attachGateway(server, handlers, marker, templates);
  if (Number(process.env.KEEP_ALIVE_TIMEOUT) > 0) {
    server.keepAliveTimeout = Number(process.env.KEEP_ALIVE_TIMEOUT);
  }
  for (const signal of ['SIGINT', 'SIGTERM']) {
    process.once(signal, () => {
      handlers.closeUpgraded();
      server.close(async () => {
        await handlers.server.close();
        process.exit(0);
      });
    });
  }
  server.listen(port, hostname);
}

export function attachGateway(server, handlers, marker, templates) {
  const {MockedResponse} = require('next/dist/server/lib/mock-request');
  const compression = require('next/dist/compiled/compression');
  const compress = compression({
    filter: (req, res) =>
      !/^text\/event-stream/i.test(res.getHeader('content-type')) &&
      compression.filter(req, res),
  });
  const templateDigests = new Map();
  function prepareRequest(req) {
    const mount = resolveMount(
      req.url,
      req.headers['x-forwarded-prefix'],
      marker,
    );
    if (mount) {
      req.url = mount.internalURL;
      if (mount.prefix && mount.route.startsWith('/api/')) {
        req.headers['x-forwarded-prefix'] = mount.prefix;
      } else {
        delete req.headers['x-forwarded-prefix'];
      }
    }
    return mount;
  }

  async function handle(req, res) {
    const mount = prepareRequest(req);
    if (!mount) {
      res.writeHead(400).end();
      return;
    }
    const {prefix, route, assetPath, redirect} = mount;
    const isTemplate = passThrough.test(route) && templates.has(assetPath);
    const isVersionRoute = versionRoutes.has(route);
    if (redirect) {
      res
        .writeHead(308, {
          Location: redirect,
          Refresh: `0;url=${redirect}`,
          Vary: 'X-Forwarded-Prefix',
          'Content-Type': 'text/plain; charset=utf-8',
        })
        .end(redirect);
      return;
    }
    if (passThrough.test(route) && !isTemplate && !isVersionRoute) {
      return handlers.requestHandler(req, res);
    }
    const contentDigest = isTemplate
      ? templateDigests.get(assetPath)
      : undefined;
    const requestMethod = req.method;
    const shouldReadTemplateBody =
      isTemplate && requestMethod === 'HEAD' && !contentDigest;
    if (shouldReadTemplateBody) {
      req.method = 'GET';
    }
    const methodSupportsConditional =
      requestMethod === 'GET' || requestMethod === 'HEAD';
    if (contentDigest && methodSupportsConditional) {
      const etag = createTemplateETag(contentDigest, prefix);
      if (matchesIfNoneMatch(req.headers['if-none-match'], etag)) {
        res.writeHead(304, {
          'Cache-Control': templateCacheControl,
          ETag: etag,
          Vary: 'X-Forwarded-Prefix',
        });
        res.end();
        return;
      }
    }
    delete req.headers.range;
    delete req.headers['if-none-match'];
    delete req.headers['if-modified-since'];
    const page = new MockedResponse();
    try {
      await handlers.requestHandler(req, page);
      await page.hasStreamed;
    } finally {
      req.method = requestMethod;
    }
    const rewrite = (value) =>
      typeof value === 'string'
        ? value
            .replaceAll(marker, prefix)
            .replaceAll(encodeURIComponent(marker), encodeURIComponent(prefix))
        : value;
    const originalBody = Buffer.concat(page.buffers);
    const isSuccessfulTemplate = isTemplate && page.statusCode === 200;
    const originalContentDigest = isSuccessfulTemplate
      ? requestMethod === 'HEAD' && contentDigest
        ? contentDigest
        : createContentDigest(originalBody)
      : undefined;
    const templateETag = originalContentDigest
      ? createTemplateETag(originalContentDigest, prefix)
      : undefined;
    if (originalContentDigest) {
      templateDigests.set(assetPath, originalContentDigest);
    }
    res.statusCode = page.statusCode;
    for (const [key, value] of Object.entries(page.getHeaders())) {
      if (obsoleteHeaders.has(key) || (isTemplate && key === 'cache-control')) {
        continue;
      }
      res.setHeader(
        key,
        Array.isArray(value) ? value.map(rewrite) : rewrite(value),
      );
    }
    if (originalContentDigest) {
      res.setHeader('Cache-Control', templateCacheControl);
      res.setHeader('ETag', templateETag);
    } else if (isVersionRoute || !passThrough.test(route)) {
      res.setHeader('Cache-Control', noStoreCacheControl);
    }
    res.appendHeader('Vary', 'X-Forwarded-Prefix');
    res.end(rewrite(originalBody.toString('utf8')));
  }

  server.on('request', (req, res) =>
    compress(req, res, () =>
      handle(req, res).catch((error) => {
        console.error(error);
        if (!res.headersSent) {
          res.writeHead(500);
        }
        res.end();
      }),
    ),
  );
  server.on('upgrade', (req, socket, head) => {
    if (!prepareRequest(req)) {
      return socket.destroy();
    }
    handlers.upgradeHandler(req, socket, head).catch(() => socket.destroy());
  });
}
