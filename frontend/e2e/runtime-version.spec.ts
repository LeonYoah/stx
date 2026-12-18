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

import {expect, test} from './fixtures/offline-guard';
import {withAppBasePath} from '../lib/app-path';

test.use({storageState: {cookies: [], origins: []}});

test('version mismatch and chunk recovery keep the current application path', async ({
  page,
}) => {
  let frontendVersion = '1.7.3';
  let backendVersion = '1.7.4';
  await page.route(`**${withAppBasePath('/version.json')}*`, (route) =>
    route.fulfill({json: {version: frontendVersion}}),
  );
  await page.route('**/api/v1/**', (route) => {
    const path = new URL(route.request().url()).pathname;
    const data =
      path === withAppBasePath('/api/v1/version')
        ? {version: backendVersion}
        : null;
    return route.fulfill({json: {data, error_msg: ''}});
  });

  const login = withAppBasePath('/login');
  await page.goto(`${login}?sample=ok#test`);
  const warning = page.getByTestId('runtime-version-warning');
  const actions = warning.getByRole('button');
  await expect(warning).toContainText(frontendVersion);
  await expect(warning).toContainText(backendVersion);
  await expect(actions).toHaveCount(1);

  frontendVersion = backendVersion = 'dev';
  await page.evaluate(() =>
    document.dispatchEvent(new Event('visibilitychange')),
  );
  await expect(warning).toBeHidden();
  await page.evaluate(() => {
    window.dispatchEvent(new ErrorEvent('error', {message: 'ChunkLoadError'}));
    document.dispatchEvent(new Event('visibilitychange'));
  });
  await expect(actions).toHaveCount(2);
  await page.evaluate(async (login) => {
    const cache = await caches.open('mixed');
    await cache.put(login, new Response('old'));
    await cache.put('/elsewhere/app', new Response('other'));
  }, login);
  await actions.last().click();
  await page.waitForURL((url) => url.searchParams.has('__stx_reload'));
  const url = new URL(page.url());
  expect(url.pathname).toBe(login);
  expect(url.searchParams.get('sample')).toBe('ok');
  expect(url.hash).toBe('#test');
  const remaining = await page.evaluate(async () => {
    const requests = await (await caches.open('mixed')).keys();
    return requests.map((request) => new URL(request.url).pathname);
  });
  expect(remaining).toEqual(['/elsewhere/app']);
});
