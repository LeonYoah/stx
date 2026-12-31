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

import {expect, test, type Page} from './fixtures/offline-guard';

import {
  buildMysqlHundredTablesTaskContent,
  buildMysqlMultiSourceMultiSinkContent,
  buildMysqlMultiTransformContent,
  buildMysqlUsersTaskContent,
  buildScheduleDefinition,
  buildStreamingFakeTaskContent,
  cleanupWorkbenchRealMySQLFixture,
  createSyncTask,
  expectSourceTableView,
  getJobCheckpointSnapshot,
  getSyncDAG,
  getSyncJob,
  getSyncJobLogs,
  inspectCheckpointFile,
  listCheckpointFiles,
  listSyncTree,
  nextMinuteCronExpression,
  prepareWorkbenchRealCluster,
  previewSyncTask,
  publishSyncTask,
  recoverSyncJob,
  runSyncTask,
  seedWorkbenchRealMySQLFixture,
  ensureWorkbenchRealMySQLFixture,
  testSyncConnections,
  validateSyncTask,
  waitForJobStatus,
  waitForPreviewCleanup,
  waitForPreviewRows,
  waitForScheduledJob,
  cancelSyncJob,
  type SyncTaskFixture,
} from './helpers/workbench-real';

const seatunnelVersion = process.env.E2E_INSTALLER_REAL_VERSION ?? '2.3.13';

test('creates a root folder from resource actions after clicking empty tree space', async ({page}) => {
  const folder = {id: 1, node_type: 'folder', name: 'e2e-test-tree-A', is_collaborator: true};
  const created = {...folder, id: 2, name: 'e2e-test-tree-root'};
  const items = [folder];
  await page.route(
    (url) => url.pathname === '/api/v1/clusters',
    (route) => {
      if (route.request().method() !== 'GET') {
        return route.fallback();
      }
      return route.fulfill({json: {error_msg: '', data: {clusters: [], total: 0}}});
    },
  );
  await page.route('**/api/v1/sync/tree*', (route) =>
    route.fulfill({json: {error_msg: '', data: {items}}}),
  );
  await page.route('**/api/v1/sync/tasks', (route) => {
    items.push(created);
    return route.fulfill({json: {error_msg: '', data: created}});
  });

  await page.goto('/workbench');
  const row = page.getByRole('treeitem', {name: folder.name});
  await row.click();
  await expect(row).toHaveAttribute('aria-selected', 'true');
  await page.getByTestId('studio-tree-area').click();
  await expect(row).toHaveAttribute('aria-selected', 'false');
  await page.getByRole('button', {name: /资源操作|Resource actions/i}).click();
  await page.getByRole('menuitem', {name: /新建目录|New Folder/i}).click();
  const input = page.getByPlaceholder(/新建目录|New Folder/i);
  await input.fill(created.name);
  const request = page.waitForRequest((req) =>
    req.method() === 'POST' && new URL(req.url()).pathname === '/api/v1/sync/tasks',
  );
  await input.press('Enter');
  const payload = (await request).postDataJSON();
  expect(payload).toMatchObject({name: created.name, node_type: 'folder'});
  expect(payload).not.toHaveProperty('parent_id');
  await expect(page.getByRole('treeitem', {name: created.name})).toHaveAttribute('aria-level', '1');
});

test('copies curated templates and inserts the selected script independently', async ({page, request}) => {
  await page.setViewportSize({width: 1440, height: 960});
  const marker = `personal_${Date.now()}`;
  const task = await createSyncTask(request, {
    clusterId: 0,
    engineVersion: seatunnelVersion,
    name: `curated-${marker}`,
    content: 'env { parallelism = 1 }',
  });
  await page.goto(`/workbench?task=${task.taskId}`);
  const editor = page.locator('.monaco-editor .view-lines');
  await expect(editor).toContainText('parallelism');
  const toggle = page.getByRole('button', {name: /右侧高级配置|right advanced sidebar/i});
  await expect(toggle).toBeVisible();
  const expand = page.getByRole('button', {name: /展开右侧高级配置|Expand right advanced sidebar/i});
  if (await expand.isVisible()) {
    await toggle.click();
  }
  const sidebar = page.locator('[data-studio-right-sidebar]');
  await sidebar.getByRole('button', {name: /模板管理|Template Manage/i}).click();
  const library = sidebar.locator('.studio-template-library');
  const origins = library.getByRole('group', {name: /全部来源|All origins/i});
  await expect(origins.getByRole('button')).toHaveCount(3);
  const system = origins.getByRole('button', {name: /^(系统|System)$/});
  const search = library.getByRole('searchbox');
  const types = library.getByRole('group', {name: /筛选模板类型|Filter template types/i});
  const handle = page.getByRole('separator', {name: /调整右侧栏宽度|Resize sidebar/i});
  await handle.press('Home');
  await expect(handle).toHaveAttribute('aria-valuenow', '280');
  const typeLayout = () => types.evaluate((group) => {
    const rect = group.getBoundingClientRect();
    return Array.from(group.querySelectorAll('button'), (button) => {
      const box = button.getBoundingClientRect();
      const range = document.createRange();
      range.selectNodeContents(button);
      const text = range.getBoundingClientRect();
      return {
        x: box.left - rect.left, y: box.top - rect.top, width: box.width,
        fits: text.left >= box.left && text.right <= box.right && box.right <= rect.right + 0.1,
      };
    });
  });
  const sink = types.getByRole('button', {name: 'sink', exact: true});
  const job = types.getByRole('button', {name: 'job', exact: true});
  await system.click();
  await expect(types.getByRole('button')).toHaveText(['env', 'source', 'transform', 'sink', 'job']);
  await page.evaluate(() => document.fonts.ready.then(() => undefined));
  const layout = await typeLayout();
  expect(new Set(layout.map((item) => item.y)).size).toBe(1);
  expect(layout.every((item) => item.fits)).toBe(true);
  expect(await types.evaluate((group) => group.scrollWidth <= group.clientWidth)).toBe(true);
  await job.hover();
  await expect(page.getByRole('tooltip', {name: /完整作业配置，插入将替换全部脚本|Full job config/})).toBeVisible();
  await job.click();
  await sink.click();
  expect(await typeLayout()).toEqual(layout);
  await sink.click();
  await expect(job).toHaveAttribute('aria-pressed', 'true');
  const original = await editor.innerText();
  await library.getByRole('button', {name: /^(插入|Insert)$/i}).first().click();
  const replace = page.getByRole('alertdialog');
  await expect(replace).toContainText(/完整作业（job）会替换编辑器中的全部内容|full job replaces all editor content/);
  await replace.getByRole('button', {name: /^(取消|Cancel)$/i}).click();
  await expect(replace).toBeHidden();
  await expect(editor).toHaveText(original);
  await job.click();
  const selectConsole = async () => {
    await system.click();
    await search.fill('Console');
    await sink.click();
    await expect(library.getByText('Console', {exact: true})).toBeVisible();
  };
  await selectConsole();
  const more = library.getByRole('button', {name: /^(更多|More)$/});
  const createCopy = page.getByRole('menuitem', {name: /创建副本|Create copy/i});
  await more.click();
  await createCopy.click();
  const dialog = page.getByRole('dialog', {name: /创建副本|Create copy/i});
  const section = dialog.locator('#curated-mgmt-section');
  await expect(section).toHaveText(/sink（目标写入）|sink \(Sink\)/);
  await section.click();
  await expect(page.getByRole('option')).toHaveText([
    /env（环境配置）|env \(Environment\)/,
    /source（数据源）|source \(Source\)/,
    /transform（数据转换）|transform \(Transform\)/,
    /sink（目标写入）|sink \(Sink\)/,
    /job（完整作业 · 替换全文）|job \(Full job · replaces all\)/,
  ]);
  await page.keyboard.press('Escape');
  await dialog.locator('#curated-mgmt-name').fill(marker);
  const script = dialog.locator('.monaco-editor .view-lines');
  await expect(script).toContainText('Console');
  await script.getByText(/src/).dblclick();
  await page.keyboard.insertText(marker);
  await expect(script).not.toContainText('"src"');
  await expect(script).toContainText(marker);
  await dialog.getByRole('button', {name: /^(保存|Save)$/i}).click();
  await expect(dialog).toBeHidden();
  const mine = origins.getByRole('button', {name: /^(我的|Mine)$/});
  await expect(mine).toHaveAttribute('aria-pressed', 'true');
  await expect(sink).toHaveAttribute('aria-pressed', 'false');
  await search.fill(marker);
  await expect(library.getByText(marker, {exact: true})).toBeVisible();
  await more.click();
  await createCopy.click();
  await expect(script).toContainText(marker);
  await dialog.getByRole('button', {name: /^(取消|Cancel)$/i}).click();
  await expect(dialog).toBeHidden();

  const insert = library.getByRole('button', {name: /^(插入|Insert)$/i});
  await selectConsole();
  await insert.click();
  await expect(editor).toContainText('"src"');
  await expect(editor).not.toContainText(marker);
  await mine.click();
  await search.fill(marker);
  await insert.click();
  await expect(editor).toContainText(`"${marker}"`);
});

test.describe.serial('workbench real flows', () => {
  test.setTimeout(30 * 60 * 1000);

  let clusterId = 0;
  let clusterHttpPort = 0;
  let preparedPage: Page | null = null;
  let usersTask: SyncTaskFixture;
  let hundredTask: SyncTaskFixture;
  let multiSourceTask: SyncTaskFixture;
  let multiTransformTask: SyncTaskFixture;
  let streamingTask: SyncTaskFixture;
  let scheduledTask: SyncTaskFixture;

  test.beforeAll(async ({browser}) => {
    preparedPage = await browser.newPage();
    await preparedPage.goto('/dashboard');
    const cluster = await prepareWorkbenchRealCluster(preparedPage);
    clusterId = cluster.clusterId;
    clusterHttpPort = cluster.httpPort;
    await ensureWorkbenchRealMySQLFixture();
    await seedWorkbenchRealMySQLFixture();
  });

  test.afterAll(async () => {
    if (preparedPage) {
      await preparedPage.close();
    }
    await cleanupWorkbenchRealMySQLFixture();
  });

  test('covers workbench batch, preview, dag, metrics, heavy graph and preview ttl cleanup', async ({page}) => {
    const request = page.context().request;

    await page.goto('/workbench');
    await expect(
      page.getByRole('button', {name: /资源操作|Resource actions/i}),
    ).toBeVisible({timeout: 120000});
    await expect(page.getByRole('button', {name: /^(任务|Jobs)$/i})).toBeVisible();

    usersTask = await createSyncTask(request, {
      clusterId,
      engineVersion: seatunnelVersion,
      name: `real-ci-users-${Date.now()}`,
      content: buildMysqlUsersTaskContent(),
    });
    hundredTask = await createSyncTask(request, {
      parentId: usersTask.folderId,
      clusterId,
      engineVersion: seatunnelVersion,
      name: `real-ci-hundred-${Date.now()}`,
      content: buildMysqlHundredTablesTaskContent(),
    });
    multiSourceTask = await createSyncTask(request, {
      parentId: usersTask.folderId,
      clusterId,
      engineVersion: seatunnelVersion,
      name: `real-ci-multi-source-${Date.now()}`,
      content: buildMysqlMultiSourceMultiSinkContent(),
    });
    multiTransformTask = await createSyncTask(request, {
      parentId: usersTask.folderId,
      clusterId,
      engineVersion: seatunnelVersion,
      name: `real-ci-multi-transform-${Date.now()}`,
      content: buildMysqlMultiTransformContent(),
    });

    await publishSyncTask(request, usersTask.taskId);
    await publishSyncTask(request, hundredTask.taskId);
    await publishSyncTask(request, multiSourceTask.taskId);
    await publishSyncTask(request, multiTransformTask.taskId);

    const tree = await listSyncTree(request);
    const treeText = JSON.stringify(tree);
    expect(treeText).toContain(usersTask.name);
    expect(treeText).toContain(hundredTask.name);
    expect(treeText).toContain(multiSourceTask.name);
    expect(treeText).toContain(multiTransformTask.name);

    const validation = await validateSyncTask(request, usersTask.taskId);
    expect(validation.valid).toBe(true);

    const connections = await testSyncConnections(request, usersTask.taskId);
    expect(connections.valid).toBe(true);

    const hundredDag = await getSyncDAG(request, hundredTask.taskId);
    const hundredDagText = JSON.stringify(hundredDag);
    expect(hundredDagText).toContain('seatunnel_demo.bulk_001');
    expect(hundredDagText).toContain('seatunnel_demo.bulk_100');
    const source = Object.values(hundredDag.webui_job?.jobDag?.vertexInfoMap ?? {}).find(
      (node) => (node as {type?: string}).type === 'source',
    );
    expect(source).toMatchObject({
      sourceMetadata: {origin: 'catalog', scope: 'selected', knownCount: 100},
    });

    const multiSourceDag = await getSyncDAG(request, multiSourceTask.taskId);
    expect((multiSourceDag.nodes ?? []).length).toBeGreaterThanOrEqual(6);
    expect((multiSourceDag.edges ?? []).length).toBeGreaterThanOrEqual(4);

    const multiTransformDag = await getSyncDAG(request, multiTransformTask.taskId);
    expect((multiTransformDag.nodes ?? []).length).toBeGreaterThanOrEqual(4);
    expect(JSON.stringify(multiTransformDag)).toContain('copied_name_2');

    const usersDag = await getSyncDAG(request, usersTask.taskId);
    const vertexInfoMap = usersDag.webui_job?.jobDag?.vertexInfoMap ?? {};
    const schemaJson = JSON.stringify(vertexInfoMap);
    expect(schemaJson).toContain('tableSchemas');
    expect(schemaJson).toContain('seatunnel_demo.users');
    expect(schemaJson).toContain('INT');
    expect(schemaJson).toContain('PRIMARY');

    const previewJob = await previewSyncTask(request, usersTask.taskId, 10);
    const previewSnapshot = await waitForPreviewRows(request, previewJob.id);
    expect((previewSnapshot.tables ?? []).length).toBeGreaterThanOrEqual(1);
    expect(JSON.stringify(previewSnapshot.tables)).toContain('seatunnel_demo.users');
    await waitForPreviewCleanup(request, previewJob.id, 240000);

    const batchJob = await runSyncTask(request, usersTask.taskId);
    const finishedBatchJob = await waitForJobStatus(
      request,
      batchJob.id,
      (job) => ['success', 'failed', 'canceled'].includes((job.status ?? '').toLowerCase()),
      240000,
    );
    expect((finishedBatchJob.status ?? '').toLowerCase()).toBe('success');

    const batchJobDetails = await getSyncJob(request, batchJob.id);
    expect(JSON.stringify(batchJobDetails.result_preview ?? {})).toContain('metrics');
    const jobLogs = await getSyncJobLogs(request, batchJob.id);
    expect(typeof (jobLogs.logs ?? '')).toBe('string');

    const hundredJob = await runSyncTask(request, hundredTask.taskId);
    const finishedHundredJob = await waitForJobStatus(
      request,
      hundredJob.id,
      (job) => ['success', 'failed', 'canceled'].includes((job.status ?? '').toLowerCase()),
      300000,
    );
    expect((finishedHundredJob.status ?? '').toLowerCase()).toBe('success');
    await page.setViewportSize({width: 1600, height: 960});
    await page.goto(`/workbench?task=${hundredTask.taskId}`);
    await page.getByRole('button', {name: 'DAG', exact: true}).click({timeout: 60000});
    await expectSourceTableView(page, 100, 'seatunnel_demo.bulk_100', 'id');
    await page.goto(`/dashboard?tab=list&job=${hundredJob.id}`);
    await expectSourceTableView(page, 100, 'seatunnel_demo.bulk_100', 'id');
  });

  test('covers streaming savepoint, recover, checkpoint details and schedule trigger', async ({page}) => {
    const request = page.context().request;

    streamingTask = await createSyncTask(request, {
      clusterId,
      engineVersion: seatunnelVersion,
      parentId: usersTask.folderId,
      name: `real-ci-stream-${Date.now()}`,
      content: buildStreamingFakeTaskContent(),
    });
    await publishSyncTask(request, streamingTask.taskId);

    const streamingJob = await runSyncTask(request, streamingTask.taskId);
    const runningJob = await waitForJobStatus(
      request,
      streamingJob.id,
      (job) => (job.status ?? '').toLowerCase() === 'running',
      240000,
    );
    expect((runningJob.status ?? '').toLowerCase()).toBe('running');

    await expect
      .poll(async () => {
        const snapshot = await getJobCheckpointSnapshot(request, streamingJob.id);
        return (snapshot.history?.length ?? 0) > 0 || Boolean(snapshot.overview?.pipelines?.[0]?.latestCompleted?.checkpointId);
      }, {timeout: 240000, intervals: [2000, 5000, 10000]})
      .toBeTruthy();

    const checkpointSnapshot = await getJobCheckpointSnapshot(request, streamingJob.id);
    expect(JSON.stringify(checkpointSnapshot)).toContain('COMPLETED');

    const base = process.env.E2E_BACKEND_BASE_URL ?? 'http://127.0.0.1:18000';
    const metadata = await request.get(`${base}/api/v1/sync/jobs/${streamingJob.id}/source-metadata`, {timeout: 10000});
    expect(metadata.status()).toBe(200);
    const body = await metadata.json();
    expect(body.data.jobId).toBe(String(streamingJob.id));
    expect(JSON.stringify(body.data)).not.toContain('submitted_content');
    await cancelSyncJob(request, streamingJob.id, true);
    const stoppedJob = await waitForJobStatus(
      request,
      streamingJob.id,
      (job) => Boolean(job.finished_at),
      240000,
    );
    expect(stoppedJob.platform_job_id).toBeTruthy();

    const checkpointFiles = await listCheckpointFiles(request, clusterId, stoppedJob.platform_job_id as string);
    expect(checkpointFiles.length).toBeGreaterThan(0);
    const ckFile = checkpointFiles.find((item) => item.name?.endsWith('.ser')) ?? checkpointFiles[0];
    expect(ckFile?.path).toBeTruthy();

    const ckInspect = await inspectCheckpointFile(
      request,
      clusterId,
      ckFile.path as string,
      buildStreamingFakeTaskContent(),
    );
    expect(ckInspect.completed_checkpoint).toBeTruthy();
    expect(Array.isArray(ckInspect.action_states ?? [])).toBe(true);
    expect(Array.isArray(ckInspect.task_statistics ?? [])).toBe(true);

    const recoveredJob = await recoverSyncJob(request, streamingJob.id);
    const recoveredRunningJob = await waitForJobStatus(
      request,
      recoveredJob.id,
      (job) => (job.status ?? '').toLowerCase() === 'running',
      240000,
    );
    expect((recoveredRunningJob.status ?? '').toLowerCase()).toBe('running');

    await cancelSyncJob(request, recoveredJob.id, false);
    await waitForJobStatus(request, recoveredJob.id, (job) => Boolean(job.finished_at), 240000);

    scheduledTask = await createSyncTask(request, {
      clusterId,
      engineVersion: seatunnelVersion,
      parentId: usersTask.folderId,
      name: `real-ci-schedule-${Date.now()}`,
      content: buildMysqlUsersTaskContent(),
      definition: buildScheduleDefinition(nextMinuteCronExpression()),
    });
    await publishSyncTask(request, scheduledTask.taskId);

    const scheduledJob = await waitForScheduledJob(request, scheduledTask.taskId, 240000);
    expect(scheduledJob.run_type).toBe('schedule');
    const finishedScheduledJob = await waitForJobStatus(
      request,
      scheduledJob.id,
      (job) => ['success', 'failed', 'canceled'].includes((job.status ?? '').toLowerCase()),
      240000,
    );
    expect((finishedScheduledJob.status ?? '').toLowerCase()).toBe('success');

    await page.goto('/workbench');
    await expect(page.getByRole('button', {name: /^(任务|Jobs)$/i})).toBeVisible({timeout: 120000});
    expect(clusterHttpPort).toBeGreaterThan(0);
  });
});
