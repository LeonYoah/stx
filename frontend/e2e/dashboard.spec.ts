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

import {expect, test} from '@playwright/test';

test('opens dashboard with a reused authenticated session', async ({page}) => {
  await page.goto('/dashboard');

  await expect(page).toHaveURL(/\/dashboard$/);
  await expect(page.getByRole('heading', {level: 1})).toHaveText(
    /控制台|Console|Dashboard/i,
  );
  await expect(page.getByRole('button', {name: /刷新|Refresh/i})).toBeVisible();
  await expect(page.getByTestId('home-kpi-row')).toBeVisible();
  for (const key of [
    'running',
    'write',
    'cdc',
    'failed',
    'volume',
    'clusters',
    'alerts',
  ]) {
    await expect(page.getByTestId(`home-kpi-${key}`)).toBeVisible();
  }
  await expect(page.getByTestId('home-attention')).toBeVisible();
  for (const name of [
    /^集群$|^Clusters$/i,
    /^作业$|^Jobs$/i,
    /^主机$|^Hosts$/i,
    /^作业列表$|^Job list$/i,
  ]) {
    await expect(page.getByRole('tab', {name})).toBeVisible();
  }
  await expect(page.getByTestId('home-cluster-tab')).toBeVisible();
  await expect(
    page
      .getByTestId('home-trend-empty')
      .or(page.getByTestId('home-availability')),
  ).toBeVisible();

  const nodes = page.getByTestId('cluster-tab-open-cluster-detail');
  await expect(nodes).toHaveAttribute('href', '#cluster-nodes');
  await nodes.click();
  await expect(page.getByTestId('home-node-table')).toBeInViewport();

  await page.getByRole('tab', {name: /^作业$|^Jobs$/i}).click();
  await expect(page.getByTestId('home-jobs-tab')).toBeVisible();
  await expect(
    page.getByTestId('home-trend-empty').or(page.getByTestId('home-volume')),
  ).toBeVisible();
  await expect(page.getByTestId('home-calendar')).toBeVisible();

  await page.getByRole('tab', {name: /^主机$|^Hosts$/i}).click();
  await expect(page.getByTestId('home-hosts')).toBeVisible();

  await page.getByRole('tab', {name: /^作业列表$|^Job list$/i}).click();
  await expect(page.getByTestId('home-job-list')).toBeVisible();
});

test('platform refresh keeps the last agent reachable after switching tabs', async ({
  page,
}) => {
  let revision = 0;
  await page.route('**/api/v1/monitoring/platform', async (route) => {
    revision++;
    await route.fulfill({
      json: {
        error_msg: '',
        data: {
          available: true,
          server: {version: '1.7.0'},
          agents: [
            {host_id: 1, host_name: `agent-refresh-${revision}`, online: true},
          ],
        },
      },
    });
  });
  await page.goto('/dashboard');
  await expect(page.getByTestId('home-node-table')).toBeVisible();
  await page.getByRole('tab', {name: /^平台$|^Platform$/i}).click();
  const panel = page.getByRole('tabpanel', {name: /^平台$|^Platform$/i});
  const agents = page.getByTestId('home-agent-table');
  await expect(agents).toContainText('agent-refresh-1');
  await expect.poll(() => panel.evaluate((el) => el.style.height)).toBe('');
  await page.evaluate(() =>
    document.dispatchEvent(new Event('visibilitychange')),
  );
  await expect(agents).toContainText('agent-refresh-2');
  await page.mouse.move(500, 400);
  await page.mouse.wheel(0, 5000);
  await expect(agents).toBeInViewport({ratio: 0.99});
  await expect
    .poll(() => panel.evaluate((el) => el.clientHeight >= el.scrollHeight - 1))
    .toBe(true);
});
