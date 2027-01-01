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
import {addInitScriptClearLocalStorageKeepOnboardingSkipped} from './helpers/auth';
import zh from '@/lib/i18n/locales/zh.json';

test('工作台独立筛选集群、切换侧栏并定位导入任务', async ({page}) => {
  const t = zh.workbenchStudio;
  const clusters = [
    {id: 1, name: 'source-a', environment: 'test'},
    {id: 2, name: 'target-b', environment: 'prod'},
  ];
  const file = {
    id: 11,
    parent_id: 1,
    name: 'orders',
    node_type: 'file',
    cluster_id: 0,
    created_by: 1,
    can_edit: true,
    is_owner: true,
    status: 'draft',
    content: 'env {}',
    definition: {},
    current_version: 1,
  };
  const files = [file, {...file, id: 12, name: 'sales', cluster_id: 1}];
  const folder = {
    id: 1,
    name: 'etl',
    node_type: 'folder',
    created_by: 1,
    children: files,
  };
  await addInitScriptClearLocalStorageKeepOnboardingSkipped(page);
  await page.addInitScript(() => {
    localStorage.setItem('stx:preferred-cluster-id', '1');
    localStorage.setItem(
      'data-sync-studio:workspace-tabs',
      JSON.stringify({openTabIds: [11], activeTabId: 11}),
    );
  });
  await page.route(
    /\/api\/v1\/(clusters(?:\?|$)|sync\/|monitoring\/notifiable-users)/,
    async (route) => {
      const request = route.request();
      const path = new URL(request.url()).pathname;
      const respond = (data: unknown) =>
        route.fulfill({json: {error_msg: '', data}});
      if (path.endsWith('/clusters')) {
        return respond({clusters, total: 2});
      }
      if (path.endsWith('/sync/tree')) {
        return respond({items: [folder]});
      }
      if (/\/sync\/tasks\/\d+$/.test(path)) {
        return respond(
          files.find((item) => item.id === Number(path.split('/').pop())),
        );
      }
      if (path.includes('/sync/bundles/')) {
        const input = request.postDataJSON();
        const renamed = input.conflict === 'rename';
        const importing = path.endsWith('/import');
        if (importing) {
          files.push({
            ...file,
            id: 13,
            name: 'orders_1',
            cluster_id: input.cluster_id,
          });
        }
        return respond({
          created: renamed ? 1 : 0,
          skipped: renamed ? 0 : 1,
          overwritten: 0,
          conflicts: ['orders'],
          new_tasks: renamed ? ['orders_1'] : [],
          preflight: 'plan',
          first_task_id: importing ? 13 : undefined,
        });
      }
      return respond({items: [], total: 0, users: [], plugins: []});
    },
  );
  await page.setViewportSize({width: 1440, height: 900});
  await page.goto('/workbench');
  const execution = page.getByTestId('studio-execution-cluster');
  await expect(execution).toBeEnabled();
  await expect(execution).toContainText(t.unassignedCluster);
  await page.getByRole('button', {name: t.collapseLeftSidebar}).click();
  await page.getByRole('button', {name: t.expandLeftSidebar}).click();
  const tree = page.getByTestId('studio-tree-area');
  await tree.getByText('etl').click();
  await page.getByTestId('studio-tree-cluster').click();
  await page.getByRole('option', {name: t.unassignedCluster}).click();
  await expect(tree.getByText('sales')).toHaveCount(0);
  const sidebar = page.locator('[data-studio-right-sidebar]');
  await expect(sidebar).toHaveCSS('width', '40px');
  const settings = sidebar.getByRole('button', {name: t.settings, exact: true});
  await settings.click();
  await expect(sidebar).toHaveCSS('width', '360px');
  await page
    .getByRole('separator', {name: t.resizeAdvanced})
    .press('ArrowLeft');
  await expect(sidebar).toHaveCSS('width', '376px');
  const splitter = page.getByRole('separator', {name: t.resizeAdvanced});
  const box = await splitter.boundingBox();
  if (!box) {
    throw new Error('Missing sidebar separator');
  }
  await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
  await page.mouse.down();
  await page.mouse.move(box.x + box.width / 2 + 16, box.y + box.height / 2);
  await page.mouse.up();
  await expect(sidebar).toHaveCSS('width', '360px');
  await execution.click();
  await page.getByRole('option', {name: /target-b/}).click();
  const target = page.getByTestId('sync-target-cluster-combobox');
  await expect(target).toHaveValue(/target-b/);
  await expect(tree.getByText('orders')).toBeVisible();
  await target.click();
  await page.getByRole('option', {name: t.unassignedCluster}).click();
  await expect(execution).toContainText(t.unassignedCluster);
  await settings.click();
  await expect(sidebar).toHaveCSS('width', '40px');
  await tree.getByText('etl').click({button: 'right'});
  await page.getByRole('menuitem', {name: t.bundleImport}).click();
  await page.getByLabel(t.bundleFile, {exact: true}).setInputFiles({
    name: 'orders.json',
    mimeType: 'application/json',
    buffer: Buffer.from('{}'),
  });
  await expect(
    page.getByRole('combobox', {name: t.bundleFolder}),
  ).toContainText('etl');
  await expect(
    page.getByRole('button', {name: t.bundleSummaryNothing}),
  ).toBeDisabled();
  await page.getByRole('combobox', {name: t.bundleCluster}).click();
  await page.getByRole('option', {name: /target-b/}).click();
  await page.getByRole('button', {name: t.bundle_rename, exact: true}).click();
  await page
    .getByRole('button', {name: t.bundleConfirmCount.replace('{count}', '1')})
    .click();
  await page.getByRole('button', {name: t.bundleViewTasks}).click();
  await expect(tree.getByText('orders_1')).toBeVisible();
  await expect(execution).toContainText('target-b');
  await page.setViewportSize({width: 810, height: 800});
  await page.getByRole('button', {name: t.expandRightSidebar}).click();
  await page.getByRole('button', {name: t.collapseRightSidebar}).click();
  await expect(page.getByTestId('studio-drawer-backdrop')).toHaveCount(0);
  await expect(execution).toBeVisible();
});
