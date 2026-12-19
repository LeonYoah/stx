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
import {expect, test} from './fixtures/offline-guard';
import {
  addInitScriptClearLocalStorageKeepOnboardingSkipped,
  e2eCredentials,
  loginThroughUI,
} from './helpers/auth';

const task = {
  id: 1,
  name: 'offline-check',
  node_type: 'file',
  content_format: 'hocon',
  content: 'env { parallelism = 1 }',
  can_edit: true,
};

const responses = new Map<string, unknown>([
  ['/api/v1/oauth/providers', {providers: []}],
  ['/api/v1/version', {version: 'offline'}],
  ['/api/v1/dashboard/home/summary', {generated_at: new Date().toISOString(), jobs: null, clusters: {total: 0, healthy: 0, degraded: 0, unhealthy: 0, nodes_online: 0, nodes_total: 0}, alerts: {active: 0, critical: 0}, attention: [], partial_errors: []}],
  ['/api/v1/dashboard/home/volume', {oldest_sample_ms: 0, source: 'none', range: '1h', start_ms: 0, end_ms: 0, split: 'none', totals: null, buckets: [], series: [], groups: {}, partial_errors: []}],
  ['/api/v1/hosts', {items: [], total: 0}],
  ['/api/v1/hosts/k8s/local', {available: false, registered: false}],
  ['/api/v1/clusters', {clusters: [], total: 0}],
  ['/api/v1/clusters/health', {total: 0, clusters: []}],
  ['/api/v1/dashboard/home/clusters', {source: 'none', clusters: [], nodes: []}],
  ['/api/v1/dashboard/overview', {stats: {total_hosts: 0, online_hosts: 0, total_clusters: 0, running_clusters: 0, total_nodes: 0, running_nodes: 0, total_agents: 0, online_agents: 0}, clusters: [], hosts: [], recent_activities: []}],
  ['/api/v1/dashboard/overview/stats', {total_hosts: 0, online_hosts: 0, total_clusters: 0, running_clusters: 0, stopped_clusters: 0, error_clusters: 0, total_nodes: 0, running_nodes: 0, stopped_nodes: 0, error_nodes: 0, total_agents: 0, online_agents: 0}],
  ['/api/v1/dashboard/overview/clusters', []],
  ['/api/v1/dashboard/overview/hosts', []],
  ['/api/v1/dashboard/overview/activities', []],
  ['/api/v1/sync/tree', {items: [task]}],
  ['/api/v1/sync/global-variables', {items: [], total: 0}],
  ['/api/v1/sync/jobs', {items: [], total: 0}],
  ['/api/v1/sync/tasks/1', task],
  ['/api/v1/sync/tasks/1/alert', {items: []}],
  ['/api/v1/sync/tasks/1/versions', {items: [], total: 0}],
  ['/api/v1/packages', {versions: [], recommended_version: '', local_packages: [], version_capabilities: {}}],
  ['/api/v1/packages/downloads', {items: [], total: 0}],
  ['/api/v1/plugins', {plugins: [], total: 0, version: '2.3.13', cache_hit: false}],
  ['/api/v1/plugins/local', []],
  ['/api/v1/self-upgrade/status', {current_version: '1.7.1', overall_status: 'idle', deployment_type: 'host', checked: false, update_available: false, stage: {mode: 'offline', status: 'idle', progress: 0, assets: []}, staging_dir: './data/self-upgrade', staged_candidates: [], agents: [], agents_outdated: 0}],
  ['/api/v1/self-upgrade/history', []],
  ['/api/v1/monitoring/overview', {stats: {active_alerts_1h: 0}, alerts: []}],
  ['/api/v1/monitoring/platform-health', {health_status: 'unknown', total_clusters: 0, healthy_clusters: 0, degraded_clusters: 0, unhealthy_clusters: 0, unknown_clusters: 0, active_alerts: 0, critical_alerts: 0}],
  ['/api/v1/monitoring/notifiable-users', {items: [], total: 0}],
  ['/api/v1/monitoring/notification-channels', {items: [], total: 0}],
  ['/api/v1/monitoring/alert-instances', {items: [], total: 0}],
  ['/api/v1/diagnostics/errors', {items: [], total: 0}],
  ['/api/v1/diagnostics/errors/groups', {items: [], total: 0, page: 1, page_size: 20}],
  ['/api/v1/diagnostics/bootstrap', {generated_at: new Date().toISOString(), default_tab: 'errors', tabs: [{key: 'errors', label: 'Errors', description: 'Errors'}, {key: 'inspections', label: 'Inspections', description: 'Inspections'}, {key: 'memories', label: 'Memories', description: 'Memories'}], cluster_options: [], entry_context: null, boundaries: []}],
  ['/api/v1/diagnostics/inspections', {items: [], total: 0}],
  ['/api/v1/admin/users', {items: [], total: 0}],
  ['/api/v1/clusters/1', {cluster: null}],
  ['/api/v1/clusters/1/upgrade/prepare', {cluster: null, plans: []}],
]);

const routes = [
  '/dashboard',
  '/clusters',
  '/hosts',
  '/workbench?task=1',
  '/packages',
  '/plugins',
  '/system-upgrade',
  '/monitoring',
  '/diagnostics',
  '/admin/users',
  '/clusters/1/upgrade/prepare',
];

const renderThresholds = new Map([
  ['/packages', 5000],
  ['/plugins', 5000],
  ['/system-upgrade', 5000],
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

test('standalone core pages render without external requests or console errors', async ({
  context,
  page,
  baseURL,
}) => {
  if (!baseURL) {
    throw new Error('需要配置离线测试地址');
  }
  const consoleErrors: string[] = [];
  const pageErrors: string[] = [];
  page.on('console', (message) => {
    if (message.type() === 'error') {
      consoleErrors.push(message.text());
    }
  });
  page.on('pageerror', (error) => pageErrors.push(error.message));
  await context.route('**/*', async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    if (url.pathname === '/api/v1/auth/user-info' && !request.headers().cookie) {
      await route.fulfill({json: {error_msg: '未登录', data: null}});
      return;
    }
    if (request.method() === 'GET' && responses.has(url.pathname)) {
      await route.fulfill({
        json: {error_msg: '', data: responses.get(url.pathname)},
      });
      return;
    }
    await route.fallback();
  });

  await page.addInitScript(() => {
    window.localStorage.setItem(
      'stx:onboarding:v1:1',
      JSON.stringify({version: 2, path: null, displayMode: 'hidden', targetClusterId: null, finished: false, completedStepIds: []}),
    );
  });
  await loginThroughUI(page);
  await expect(page.getByTestId('home-node-table')).toBeVisible();
  for (const route of routes) {
    const started = performance.now();
    await page.goto(route);
    await page.waitForLoadState('networkidle');
    await expect(page.locator('body')).toBeVisible();
    await expect(page.locator('body')).not.toContainText('Application error: a client-side exception has occurred');
    const elapsed = performance.now() - started;
    const pathname = new URL(route, baseURL).pathname;
    const threshold = renderThresholds.get(pathname);
    if (threshold !== undefined) {
      expect(elapsed, `${pathname} 页面渲染耗时`).toBeLessThan(threshold);
    }
  }
  const editor = page.locator('.monaco-editor .view-lines').first();
  await page.goto('/workbench?task=1');
  await expect(editor).toContainText('parallelism');
  await page.evaluate(() => document.fonts.ready.then(() => undefined));
  expect(consoleErrors, '离线页面控制台错误').toEqual([]);
  expect(pageErrors, '离线页面未捕获异常').toEqual([]);
});

for (const prefix of ['', '/stx', '/platform/data/stx', '/apps/console']) {
  test(`standalone navigation and Monaco under ${prefix || '/'}`, async ({
    page,
  }) => {
    const forwarded = prefix === '/apps/console';
    const base = forwarded ? '' : prefix;
    const headers: Record<string, string> = forwarded ? {'X-Forwarded-Prefix': prefix} : {};
    const login = await page.request.post(`${base}/api/v1/auth/login`, {
      data: e2eCredentials,
      headers,
    });
    expect(login.ok()).toBe(true);
    const webUI = await page.request.get(`${base}/api/v1/clusters/7/webui/`, {
      headers,
      maxRedirects: 0,
    });
    expect(webUI.status()).toBe(200);
    expect(await webUI.json()).toEqual({prefix});
    await addInitScriptClearLocalStorageKeepOnboardingSkipped(page);
    const outside: string[] = [];
    await page.route('**/*', async (route) => {
      const request = route.request();
      const url = new URL(request.url());
      if (!url.pathname.startsWith(`${prefix}/`)) {
        outside.push(url.pathname);
        return route.fallback();
      }
      url.pathname = url.pathname.slice(prefix.length);
      if (responses.has(url.pathname)) {
        return route.fulfill({
          json: {error_msg: '', data: responses.get(url.pathname)},
        });
      }
      if (forwarded) {
        return route.fallback({
          url: url.href,
          headers: {...request.headers(), 'X-Forwarded-Prefix': prefix},
        });
      }
      return route.fallback();
    });
    let loaderReady = false;
    page.on('response', (response) => {
      if (new URL(response.url()).pathname.endsWith('/monaco/vs/loader.js')) {
        loaderReady = response.ok();
      }
    });
    await page.goto(`${prefix}/workbench?task=1`);
    await expect(
      page.locator('.monaco-editor .view-lines').first(),
    ).toContainText('parallelism');
    expect(loaderReady).toBe(true);
    await page.locator(`a[href="${prefix}/dashboard"]:visible`).first().click();
    await expect(page).toHaveURL(`${prefix}/dashboard`);
    await expect(page.getByTestId('home-node-table')).toBeVisible();
    expect(outside).toEqual([]);
  });
}
