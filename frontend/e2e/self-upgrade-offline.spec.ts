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

import {execFileSync} from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import {expect, test} from './fixtures/offline-guard';

function backendURL(pathname: string): string {
  const base = process.env.E2E_BACKEND_BASE_URL ?? 'http://localhost:17800';
  return new URL(pathname, base).toString();
}

test('imports an offline upgrade when update check fails', async ({page}, testInfo) => {
  test.skip(
    process.env.E2E_API_MODE === 'mock',
    'Offline self-upgrade requires the real backend APIs',
  );
  const failedCheck = await page.request.post(backendURL('/api/v1/self-upgrade/check'), {
    data: {simulate_failure: 'check_fail'},
    headers: {'X-STX-Confirm': 'true'},
  });
  expect([400, 502, 503]).toContain(failedCheck.status());

  const workdir = testInfo.outputPath('offline-upgrade');
  const root = path.join(workdir, 'bundle');
  fs.mkdirSync(root, {recursive: true});
  fs.writeFileSync(path.join(root, 'VERSION'), '99.99.99');
  const archive = path.join(workdir, 'stx-upgrade-v99.99.99-linux.tar.gz');
  execFileSync('tar', ['-czf', archive, '-C', workdir, 'bundle']);

  const response = await page.request.post(backendURL('/api/v1/self-upgrade/stage/import'), {
    multipart: {file: {name: path.basename(archive), mimeType: 'application/gzip', buffer: fs.readFileSync(archive)}},
    headers: {'X-STX-Confirm': 'true'},
  });
  expect(response.ok()).toBeTruthy();
  const payload = await response.json();
  expect(payload.data.status).toBe('staged');
  expect(payload.data.target_version).toBe('99.99.99');

  await page.goto('/system-upgrade');
  await expect(page.getByRole('tab', {name: /离线|Offline/i})).toBeVisible();
  await page.getByRole('tab', {name: /离线|Offline/i}).click();
  await expect(page.getByTestId('self-upgrade-offline-upload')).toBeVisible();
});

test('scans a staged offline upgrade candidate', async ({page}, testInfo) => {
  test.skip(
    process.env.E2E_API_MODE === 'mock',
    'Offline self-upgrade requires the real backend APIs',
  );
  const workdir = testInfo.outputPath('offline-upgrade-scan');
  fs.mkdirSync(workdir, {recursive: true});
  const bundle = path.join(workdir, 'stx-upgrade-v99.99.98-linux.tar.gz');
  const root = path.join(workdir, 'bundle');
  fs.mkdirSync(root, {recursive: true});
  fs.writeFileSync(path.join(root, 'VERSION'), '99.99.98');
  execFileSync('tar', ['-czf', bundle, '-C', workdir, 'bundle']);

  const imported = await page.request.post(backendURL('/api/v1/self-upgrade/stage/import'), {
    multipart: {file: {name: path.basename(bundle), mimeType: 'application/gzip', buffer: fs.readFileSync(bundle)}},
    headers: {'X-STX-Confirm': 'true'},
  });
  expect(imported.ok()).toBeTruthy();

  const status = await page.request.get(backendURL('/api/v1/self-upgrade/status'));
  expect(status.ok()).toBeTruthy();
  const payload = await status.json();
  expect(payload.data.staging_dir).toBeTruthy();
  expect(payload.data.staged_candidates).toEqual(expect.any(Array));

  await page.goto('/system-upgrade');
  await page.getByRole('tab', {name: /离线|Offline/i}).click();
  await expect(page.getByText(/服务器候选包|Server candidates/i)).toBeVisible();
});
