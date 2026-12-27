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
  let agentName = 'agent-initial';
  await page.route(/\/api\/v1\/monitoring\/platform(?:\?|$)/, async (route) => {
    await route.fulfill({
      json: {
        error_msg: '',
        data: {
          available: true,
          server: {version: '1.7.0'},
          agents: [{host_id: 1, host_name: agentName, online: true}],
        },
      },
    });
  });
  await page.goto('/dashboard');
  await expect(page.getByTestId('home-node-table')).toBeVisible();
  await page.getByRole('tab', {name: /^平台$|^Platform$/i}).click();
  const panel = page.getByRole('tabpanel', {name: /^平台$|^Platform$/i});
  const agents = page.getByTestId('home-agent-table');
  await expect(agents).toContainText('agent-initial');
  await expect.poll(() => panel.evaluate((el) => el.style.height)).toBe('');
  agentName = 'agent-refreshed';
  await page.evaluate(() =>
    document.dispatchEvent(new Event('visibilitychange')),
  );
  await expect(agents).toContainText('agent-refreshed');
  await page.mouse.move(500, 400);
  await page.mouse.wheel(0, 5000);
  await expect(agents).toBeInViewport({ratio: 0.99});
  await expect
    .poll(() => panel.evaluate((el) => el.clientHeight >= el.scrollHeight - 1))
    .toBe(true);
});

test('clearing an external job search restores the list after reload', async ({
  page,
}) => {
  const external = {
    id: 712,
    task_id: 0,
    source: 'external',
    run_type: 'external',
    engine_job_id: '9302',
    status: 'running',
    submit_spec: {job_name: 'Bank_7022'},
    created_at: '2026-11-14T10:00:00Z',
  };
  await page.route('**/api/v1/sync/jobs?**', async (route) => {
    const params = new URL(route.request().url()).searchParams;
    const keyword = params.get('keyword') ?? '';
    const items = external.submit_spec.job_name
      .toLowerCase()
      .includes(keyword.toLowerCase())
      ? [external]
      : [];
    await route.fulfill({
      json: {
        error_msg: '',
        data: {
          items,
          total: items.length,
          status_counts: {running: items.length},
        },
      },
    });
  });
  await page.goto('/dashboard?tab=list&source=external');
  const row = page.getByTestId('home-job-row-712');
  const search = page.getByTestId('home-job-search');
  await expect(row).toContainText('Bank_7022');
  await search.fill('bank_70');
  await expect(page).toHaveURL(/q=bank_70/);
  await expect(row).toBeVisible();
  await search.fill('no-such-name');
  await expect(page).toHaveURL(/q=no-such-name/);
  await expect(page.locator('td.studio-data-table__empty')).toBeVisible();
  await search.clear();
  await expect(page).not.toHaveURL(/[?&]q=/);
  await expect(row).toBeVisible();
  await page.reload();
  await expect(page).toHaveURL(/source=external/);
  await expect(search).toHaveValue('');
  await expect(row).toBeVisible();
  await page
    .getByRole('button', {name: /按 读取速率 排序|Sort by Read rate/i})
    .click();
  await expect(page).toHaveURL(/sort=read_rate/);
  await page
    .getByRole('button', {name: /按 写入速率 排序|Sort by Write rate/i})
    .click();
  await expect(page).toHaveURL(/sort=write_rate/);
});

test('legacy CDC sort opens the job list and the CDC card opens the jobs dashboard', async ({
  page,
}) => {
  await page.route('**/api/v1/dashboard/home/jobs?**', (route) =>
    route.fulfill({
      json: {
        error_msg: '',
        data: {
          source: 'prometheus',
          top_cdc: [{job_id: 1, name: 'orders-cdc', value: 12.5, viewable: true}],
        },
      },
    }),
  );
  const listing = page.waitForRequest('**/api/v1/sync/jobs?**');
  await page.goto('/dashboard?tab=list&status=running&sort=cdc_delay');
  const params = new URL((await listing).url()).searchParams;
  expect(params.get('sort')).toBe('started_at');
  expect(params.get('status_group')).toBe('running');
  await expect(page.getByTestId('home-job-list')).toBeVisible();
  await page.getByTestId('home-kpi-cdc').click();
  await expect(page).toHaveURL(/\/dashboard\?tab=jobs$/);
  const ranking = page.getByTestId('home-top-cdc').getByRole('region', {
    name: /CDC 延迟 Top 8|Top 8 CDC delay/i,
  });
  await expect(ranking).toBeVisible();
  await expect(ranking).toContainText('orders-cdc');
});
