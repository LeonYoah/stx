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

import {createServer} from 'node:http';
import {createRequire} from 'node:module';
import {dirname} from 'node:path';
import {fileURLToPath} from 'node:url';

const passThrough =
  /^\/(api|monaco|brand|favicon|icons|fonts|cursors|_next)(\/|$)|^\/(favicon\.ico|version\.json)$/;
const mountPattern = /^(?:\/(?!\.{1,2}(?:\/|$))[a-zA-Z0-9._~-]+)*$/;
const obsoleteHeaders = new Set([
  'content-length',
  'etag',
  'last-modified',
  'accept-ranges',
]);

export function resolveMount(url, forwarded, marker) {
  const [path] = url.split('?', 1);
  if (!path.startsWith('/') || path.includes('//') || path.includes('\\')) {
    return null;
  }
  const inferred = passThrough.test(path)
    ? ''
    : (path.match(/^.*?\/stx(?=\/|$)/)?.[0] ?? '');
  const prefix =
    forwarded === undefined ? inferred : forwarded.replace(/\/$/, '');
  if (!mountPattern.test(prefix)) {
    return null;
  }
  const retained = path === prefix || path.startsWith(`${prefix}/`);
  const route = (retained ? path.slice(prefix.length) : path) || '/';
  let search = url.slice(path.length);
  if (route === '/_next/image') {
    const params = new URLSearchParams(search);
    const image = params.get('url');
    if (
      image?.startsWith(`${prefix}/`) &&
      !image.startsWith('//') &&
      params.getAll('url').length === 1
    ) {
      params.set('url', marker + image.slice(prefix.length));
      search = `?${params}`;
    }
  }
  return {
    prefix,
    route,
    internalURL: marker + (route === '/' ? '' : route) + search,
  };
}

export async function startServer() {
  const dir = dirname(fileURLToPath(import.meta.url));
  const require = createRequire(import.meta.url);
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
  const {MockedResponse} = require('next/dist/server/lib/mock-request');
  const compress = require('next/dist/compiled/compression')();
  const server = createServer();
  const handlers = await getRequestHandlers({
    dir,
    hostname,
    port,
    isDev: false,
    server,
  });

  function prepareRequest(req) {
    const mount = resolveMount(
      req.url,
      req.headers['x-forwarded-prefix'],
      marker,
    );
    if (mount) {
      req.url = mount.internalURL;
      delete req.headers['x-forwarded-prefix'];
    }
    return mount;
  }

  async function handle(req, res) {
    const mount = prepareRequest(req);
    if (!mount) {
      res.writeHead(400).end();
      return;
    }
    const {prefix, route} = mount;
    if (passThrough.test(route) && !templates.has(route)) {
      return handlers.requestHandler(req, res);
    }
    delete req.headers.range;
    delete req.headers['if-none-match'];
    delete req.headers['if-modified-since'];
    const page = new MockedResponse();
    await handlers.requestHandler(req, page);
    await page.hasStreamed;
    res.statusCode = page.statusCode;
    for (const [key, value] of Object.entries(page.getHeaders())) {
      if (!obsoleteHeaders.has(key)) {
        res.setHeader(
          key,
          typeof value === 'string' ? value.replaceAll(marker, prefix) : value,
        );
      }
    }
    res.appendHeader('Vary', 'X-Forwarded-Prefix');
    const body = Buffer.concat(page.buffers)
      .toString('utf8')
      .replaceAll(marker, prefix);
    res.end(body);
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
