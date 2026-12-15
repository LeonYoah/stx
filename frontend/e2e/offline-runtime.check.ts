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

import {readFileSync, readdirSync} from 'node:fs';
import {join} from 'node:path';
import {expect, test} from '@playwright/test';
import {loginThroughUI} from './helpers/auth';

const task = {
  id: 1,
  name: 'offline-check',
  node_type: 'file',
  content_format: 'hocon',
  content: 'env { parallelism = 1 }',
  can_edit: true,
};

const responses = new Map<string, unknown>([
  ['/api/v1/clusters', {clusters: [], total: 0}],
  [
    '/api/v1/dashboard/home/clusters',
    {source: 'none', clusters: [], nodes: []},
  ],
  ['/api/v1/sync/tree', {items: [task]}],
  ['/api/v1/sync/tasks/1', task],
]);

test('standalone styles use local assets', () => {
  const root = 'dist-standalone/.next/static';
  const styles = readdirSync(root, {recursive: true, encoding: 'utf8'}).filter(
    (file) => file.endsWith('.css'),
  );
  expect(styles.length).toBeGreaterThan(0);
  for (const file of styles) {
    const css = readFileSync(join(root, file), 'utf8');
    const remote = css.match(
      /(?:@import\s+|url\(\s*)["']?(?:https?:)?\/\/[^/\s"')]+/i,
    );
    expect(remote?.[0], `外部样式资源 ${file}`).toBeUndefined();
  }
});

test('standalone core pages work without third-party requests', async ({
  context,
  page,
  baseURL,
}) => {
  if (!baseURL) {
    throw new Error('需要配置离线测试地址');
  }
  const origin = new URL(baseURL).origin;
  const blocked = new Set<string>();
  context.on('request', (request) => {
    const url = new URL(request.url());
    if (url.origin !== origin && ['http:', 'https:'].includes(url.protocol)) {
      blocked.add(`${request.resourceType()} ${url.origin}`);
    }
  });
  await context.route('**/*', async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    if (url.origin !== origin) {
      return route.abort('blockedbyclient');
    }
    if (request.method() === 'GET' && responses.has(url.pathname)) {
      return route.fulfill({
        json: {error_msg: '', data: responses.get(url.pathname)},
      });
    }
    return route.continue();
  });
  await context.routeWebSocket('**/*', (socket) => {
    const url = new URL(socket.url());
    if (url.origin === origin.replace(/^http/, 'ws')) {
      socket.connectToServer();
      return;
    }
    blocked.add(`websocket ${url.origin}`);
    return socket.close();
  });

  try {
    await loginThroughUI(page);
    await expect(page.getByTestId('home-node-table')).toBeVisible();
    await page.goto('/clusters');
    await expect(page.getByTestId('cluster-main-page')).toBeVisible();
    await page.goto('/hosts');
    await expect(page.getByRole('heading', {level: 1})).toBeVisible();
    await page.goto('/workbench?task=1');
    const editor = page.locator('.monaco-editor .view-lines').first();
    await expect(editor).toContainText('parallelism');
    await page.evaluate(() => document.fonts.ready.then(() => undefined));
  } finally {
    expect([...blocked], '离线页面尝试访问外部资源').toEqual([]);
  }
});
