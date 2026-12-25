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
import {expect, test} from './fixtures/offline-guard';

function backendURL(pathname: string): string {
  const base = process.env.E2E_BACKEND_BASE_URL ?? 'http://localhost:17800';
  return new URL(pathname, base).toString();
}

function requiredEnvironment(name: string): string {
  const value = process.env[name];
  if (!value) {
    throw new Error(`Missing ${name} for the cross-version upgrade`);
  }
  return value;
}

test('uploads an offline upgrade, restores staged state after restart, and executes it', async ({
  page,
}) => {
  test.skip(
    process.env.E2E_UPGRADE_CROSS_VERSION !== '1',
    'Requires an isolated Linux STX installation',
  );
  test.setTimeout(900_000);
  expect(process.env.E2E_API_MODE).toBe('real');
  expect(process.env.E2E_EXTERNAL_SERVERS).toBe('1');
  const bundle = requiredEnvironment('E2E_UPGRADE_OFFLINE_BUNDLE');
  const restartCommand = requiredEnvironment('E2E_UPGRADE_RESTART_COMMAND');
  const targetVersion = requiredEnvironment('E2E_UPGRADE_TARGET_VERSION');
  expect(fs.statSync(bundle).size).toBeGreaterThan(0);

  const statusURL = backendURL('/api/v1/self-upgrade/status');
  const readStatus = async () => {
    const response = await page.request.get(statusURL, {timeout: 5_000});
    expect(response.ok()).toBeTruthy();
    return (await response.json()).data;
  };
  const initial = await readStatus();
  expect(initial.mock_mode).toBe(false);
  expect(initial.current_version).not.toBe(targetVersion);
  expect(initial.stage.status).toBe('idle');

  const openUpgradePage = async () => {
    await expect(async () => {
      const response = await page.request.get('/system-upgrade', {
        timeout: 5_000,
      });
      expect(response.ok()).toBeTruthy();
    }).toPass({timeout: 120_000});
    await page.goto('/system-upgrade', {waitUntil: 'domcontentloaded'});
  };
  await openUpgradePage();
  const offlineTab = page.getByRole('tab', {name: /离线|Offline/i});
  const ready = page.getByTestId('self-upgrade-ready-badge');
  await offlineTab.click();
  const upload = page.waitForResponse('**/self-upgrade/stage/import', {
    timeout: 180_000,
  });
  await page
    .getByTestId('self-upgrade-offline-upload-input')
    .setInputFiles(bundle);
  const imported = await upload;
  expect(imported.ok()).toBeTruthy();
  expect((await imported.json()).data).toMatchObject({
    status: 'staged',
    target_version: targetVersion,
  });
  await expect(ready).toBeVisible();

  execFileSync('bash', ['-lc', restartCommand], {
    stdio: 'inherit',
    timeout: 180_000,
  });
  await expect(async () => {
    expect((await readStatus()).current_version).toBe(initial.current_version);
  }).toPass({timeout: 120_000});
  await openUpgradePage();
  if (initial.current_version === '1.8.0') {
    await offlineTab.click();
    await page.getByRole('button', {name: /^(直接预置|Stage)$/i}).click();
  }
  await expect(ready).toBeVisible({timeout: 120_000});
  await expect(page.getByTestId('confirm-target')).toHaveCount(0);
  await page.getByTestId('self-upgrade-start').click();
  await expect(page.getByTestId('self-upgrade-confirm')).toBeVisible();
  await expect(page.getByTestId('confirm-target')).toHaveText(
    `v${targetVersion}`,
  );
  const execution = page.waitForResponse('**/self-upgrade/execute');
  await page.getByTestId('self-upgrade-confirm-apply').click();
  const started = await execution;
  expect(started.status()).toBe(202);
  const task = (await started.json()).data;
  expect(task.id).toBeTruthy();
  await expect(async () => {
    expect(await readStatus()).toMatchObject({
      current_version: targetVersion,
      active_task: {id: task.id, status: 'succeeded'},
    });
  }).toPass({timeout: 360_000, intervals: [1_000, 3_000, 5_000]});

  await openUpgradePage();
  await expect(
    page.getByText(`v${targetVersion}`, {exact: true}).first(),
  ).toBeVisible();
  await expect(page.locator('body')).not.toContainText(
    /ChunkLoadError|Loading chunk/,
  );
  await expect(page.getByTestId('self-upgrade-deployment-mode')).toHaveText(
    /Bare-metal host|主机/i,
  );
  await page.goto('/workbench', {waitUntil: 'domcontentloaded'});
  await expect(page).toHaveURL(/\/workbench/);
  await expect(page.locator('body')).toBeVisible();
  await expect(page.locator('body')).not.toContainText(
    /ChunkLoadError|Loading chunk|Application error|Unhandled Runtime Error/,
  );
});

test('renders container deployment guidance without host upgrade controls', async ({
  page,
}) => {
  test.skip(
    process.env.E2E_UPGRADE_CONTAINER_MODE !== '1',
    'Requires an isolated Docker Compose or Helm deployment',
  );
  test.setTimeout(120_000);
  expect(process.env.E2E_API_MODE).toBe('real');
  expect(process.env.E2E_EXTERNAL_SERVERS).toBe('1');
  const deployment = requiredEnvironment('E2E_UPGRADE_EXPECTED_DEPLOYMENT');
  expect(['docker', 'kubernetes']).toContain(deployment);

  await page.goto('/system-upgrade', {waitUntil: 'domcontentloaded'});
  await expect(page.getByTestId('self-upgrade-deployment-mode')).toHaveText(
    deployment === 'docker' ? /Docker|容器/i : /Kubernetes/i,
  );
  const guidance = page.getByTestId('container-upgrade-guidance');
  await expect(guidance).toBeVisible();
  if (deployment === 'docker') {
    await expect(guidance).toContainText(
      'docker compose pull && docker compose up -d',
    );
  } else {
    await expect(guidance).toContainText(/helm upgrade/i);
  }
  await expect(
    page.getByTestId('self-upgrade-offline-upload-input'),
  ).toHaveCount(0);
  await expect(page.getByTestId('self-upgrade-start')).toHaveCount(0);
  await expect(page.locator('body')).not.toContainText(
    /ChunkLoadError|Loading chunk|Application error|Unhandled Runtime Error/,
  );
});
