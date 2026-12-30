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

import path from 'node:path';
import {spawn} from 'node:child_process';
import {expect, type APIRequestContext, type Page} from '@playwright/test';
import type {SyncJobSourceMetadata} from '@/lib/services/sync';
import {ConfigType} from '@/lib/services/config';
import {
  ensureClusterRunning,
  waitForEngineRestReady,
  waitForStxJavaProxyHealthy,
} from './install-wizard-real';
import {syncClusterTemplateToAllNodesApi} from './config-real';
import {
  expectSourceTableView,
  getSyncJob,
  cancelSyncJob,
  createSyncTask,
  getJobCheckpointSnapshot,
  publishSyncTask,
  runSyncTask,
  waitForJobStatus,
} from './workbench-real';

export {waitForEngineRestReady};

const backendBaseURL =
  process.env.E2E_BACKEND_BASE_URL ?? 'http://127.0.0.1:18000';
const repoRoot = path.resolve(process.cwd(), '..');
const stxBinary =
  process.env.E2E_STX_CLI_BIN ?? path.join(repoRoot, 'dist', 'stx');

export interface HdfsHaFixture {
  nameServices: string;
  haNamenodes: string;
  rpc1: string;
  rpc2: string;
  failoverProvider: string;
  siteXmlPath: string;
}

export interface MinioFixture {
  endpoint: string;
  accessKey: string;
  secretKey: string;
  checkpointBucket: string;
  imapBucket: string;
}

export interface RuntimeStorageSpecPayload {
  kind?: string;
  enabled?: boolean;
  storage_type?: string;
  namespace?: string;
  endpoint?: string;
  bucket?: string;
  external?: boolean;
  hdfs_ha_enabled?: boolean;
  hdfs_name_services?: string;
  hdfs_ha_namenodes?: string;
  hdfs_namenode_rpc_address_1?: string;
  hdfs_namenode_rpc_address_2?: string;
  hdfs_failover_proxy_provider?: string;
  hdfs_site_path?: string;
  disable_cache?: boolean;
  s3_credentials_provider?: string;
  size_available?: boolean;
  total_size_bytes?: number;
  cleanup_supported?: boolean;
  warning?: string;
}

export interface RuntimeStorageDetailsPayload {
  cluster_id?: number;
  config_source?: string;
  checkpoint?: RuntimeStorageSpecPayload;
  imap?: RuntimeStorageSpecPayload;
  configured_checkpoint?: RuntimeStorageSpecPayload;
  configured_imap?: RuntimeStorageSpecPayload;
}

export interface RuntimeStorageListItemPayload {
  path?: string;
  name?: string;
  directory?: boolean;
  size_bytes?: number;
  modified_at?: string;
}

export interface RuntimeStoragePreviewPayload {
  path?: string;
  file_name?: string;
  size_bytes?: number;
  binary?: boolean;
  encoding?: string;
  text_preview?: string;
  hex_preview?: string;
}

export interface RuntimeStorageImapInspectPayload {
  path?: string;
  file_name?: string;
  size_bytes?: number;
  entry_count?: number;
  entries?: Array<Record<string, unknown>>;
}

export interface CLIResultEnvelope<T = unknown> {
  api_version: string;
  operation_id: string;
  request_id: string;
  data: T;
  result_meta?: {
    complete?: boolean;
    next_command?: string;
  };
}

export interface CLIEventEnvelope {
  event?: string;
  code?: string;
  message?: string;
  operation_id?: string;
}

export function readHdfsHaFixture(): HdfsHaFixture {
  const nameServices = process.env.E2E_HDFS_HA_NAMESERVICE ?? 'stx-ha';
  const haNamenodes = process.env.E2E_HDFS_HA_NAMENODES ?? 'nn-alpha,nn-beta';
  const rpc1 = process.env.E2E_HDFS_HA_RPC_1 ?? '127.0.0.1:18020';
  const rpc2 = process.env.E2E_HDFS_HA_RPC_2 ?? '127.0.0.1:28020';
  const failoverProvider =
    process.env.E2E_HDFS_HA_FAILOVER_PROVIDER ??
    'org.apache.hadoop.hdfs.server.namenode.ha.ConfiguredFailoverProxyProvider';
  const siteXmlPath = process.env.E2E_HDFS_HA_SITE_XML ?? '';
  expect(
    siteXmlPath,
    'E2E_HDFS_HA_SITE_XML must be exported by run-real-runtime-storage.sh',
  ).toBeTruthy();
  return {
    nameServices,
    haNamenodes,
    rpc1,
    rpc2,
    failoverProvider,
    siteXmlPath,
  };
}

export function readMinioFixture(): MinioFixture {
  return {
    endpoint:
      process.env.E2E_INSTALLER_REAL_MINIO_ENDPOINT ?? 'http://127.0.0.1:19000',
    accessKey: process.env.E2E_INSTALLER_REAL_MINIO_ACCESS_KEY ?? 'minioadmin',
    secretKey: process.env.E2E_INSTALLER_REAL_MINIO_SECRET_KEY ?? 'minioadmin',
    checkpointBucket:
      process.env.E2E_INSTALLER_REAL_CHECKPOINT_BUCKET ??
      's3a://seatunnel-checkpoint',
    imapBucket:
      process.env.E2E_INSTALLER_REAL_IMAP_BUCKET ?? 's3a://seatunnel-imap',
  };
}

export async function openClusterRuntimeStorageView(
  page: Page,
  clusterId: number,
  kind: 'checkpoint' | 'imap',
): Promise<void> {
  await page.goto(`/clusters/${clusterId}?tab=runtime&view=${kind}`);
  const panel = page.getByTestId('cluster-runtime-panel');
  await expect(panel).toBeVisible({timeout: 120000});

  const targetSegment = panel.locator(`button[data-value="${kind}"]`).first();
  if ((await targetSegment.count()) > 0 && (await targetSegment.isVisible())) {
    const pressed = await targetSegment.getAttribute('aria-pressed');
    if (pressed !== 'true') {
      await targetSegment.click();
    }
  }
  await expect(page.getByTestId(`runtime-storage-${kind}-editor`)).toBeVisible({
    timeout: 60000,
  });
}

export function replaceYamlPluginConfigBlock(
  yamlContent: string,
  entries: string[],
): string {
  const lines = yamlContent.split('\n');
  const headerIndex = lines.findIndex((line) =>
    /^\s*plugin-config:\s*$/.test(line),
  );
  if (headerIndex < 0) {
    throw new Error('plugin-config block not found in seatunnel.yaml');
  }
  const baseIndent = lines[headerIndex].match(/^(\s*)/)?.[1].length ?? 0;
  let endIndex = headerIndex + 1;
  while (endIndex < lines.length) {
    const line = lines[endIndex];
    const trimmed = line.trim();
    if (trimmed === '' || trimmed.startsWith('#')) {
      endIndex += 1;
      continue;
    }
    const indent = line.match(/^(\s*)/)?.[1].length ?? 0;
    if (indent <= baseIndent) {
      break;
    }
    endIndex += 1;
  }
  const childIndent = ' '.repeat(baseIndent + 2);
  const replacementLines = [
    lines[headerIndex],
    ...entries.map((entry) => `${childIndent}${entry}`),
  ];
  return [
    ...lines.slice(0, headerIndex),
    ...replacementLines,
    ...lines.slice(endIndex),
  ].join('\n');
}

export async function setCheckboxChecked(
  page: Page,
  testId: string,
  desired: boolean,
): Promise<void> {
  const checkbox = page.getByTestId(testId);
  await expect(checkbox).toBeVisible({timeout: 30000});
  const current =
    (await checkbox.getAttribute('aria-checked')) === 'true' ||
    (await checkbox.getAttribute('data-state')) === 'checked';
  if (current !== desired) {
    await checkbox.click();
  }
}

export async function getRuntimeStorageDetailsApi(
  request: APIRequestContext,
  clusterId: number,
): Promise<RuntimeStorageDetailsPayload> {
  const response = await request.get(
    `${backendBaseURL}/api/v1/clusters/${clusterId}/runtime-storage`,
  );
  expect(response.ok(), await response.text()).toBeTruthy();
  const body = (await response.json()) as {
    error_msg?: string;
    data?: RuntimeStorageDetailsPayload;
  };
  expect(body.error_msg ?? '').toBe('');
  expect(body.data).toBeTruthy();
  return body.data!;
}

export async function listRuntimeStorageApi(
  request: APIRequestContext,
  clusterId: number,
  kind: 'checkpoint' | 'imap',
  storagePath: string,
  recursive = true,
  limit = 500,
): Promise<{path: string; items: RuntimeStorageListItemPayload[]}> {
  const response = await request.post(
    `${backendBaseURL}/api/v1/clusters/${clusterId}/runtime-storage/${kind}/list`,
    {
      data: {
        path: storagePath,
        recursive,
        limit,
      },
    },
  );
  const rawText = await response.text();
  expect(response.ok(), `list ${kind} ${storagePath} failed: ${rawText}`).toBeTruthy();
  const body = JSON.parse(rawText) as {
    error_msg?: string;
    data?: {path?: string; items?: RuntimeStorageListItemPayload[]};
  };
  expect(body.error_msg ?? '').toBe('');
  return {
    path: body.data?.path ?? storagePath,
    items: body.data?.items ?? [],
  };
}

export async function waitForRuntimeStorageMatchingFile(
  request: APIRequestContext,
  clusterId: number,
  kind: 'checkpoint' | 'imap',
  rootPath: string,
  predicate: (item: RuntimeStorageListItemPayload) => boolean,
  timeoutMs = 120000,
): Promise<RuntimeStorageListItemPayload> {
  let matched: RuntimeStorageListItemPayload | null = null;
  let lastError = '';
  await expect
    .poll(
      async () => {
        try {
          const response = await request.post(
            `${backendBaseURL}/api/v1/clusters/${clusterId}/runtime-storage/${kind}/list`,
            {
              data: {
                path: rootPath,
                recursive: true,
                limit: 500,
              },
            },
          );
          if (!response.ok()) {
            lastError = await response.text();
            return false;
          }
          const body = (await response.json()) as {
            error_msg?: string;
            data?: {items?: RuntimeStorageListItemPayload[]};
          };
          if (body.error_msg) {
            lastError = body.error_msg;
            return false;
          }
          const found = (body.data?.items ?? []).find(
            (item) => !item.directory && predicate(item),
          );
          if (found) {
            matched = found;
            return true;
          }
          return false;
        } catch (error) {
          lastError = String(error);
          return false;
        }
      },
      {
        message: `waiting for ${kind} file under ${rootPath} (lastError=${lastError})`,
        timeout: timeoutMs,
        intervals: [2000, 3000, 5000],
      },
    )
    .toBeTruthy();
  return matched!;
}

export async function previewRuntimeStorageApi(
  request: APIRequestContext,
  clusterId: number,
  kind: 'checkpoint' | 'imap',
  filePath: string,
): Promise<RuntimeStoragePreviewPayload> {
  const response = await request.post(
    `${backendBaseURL}/api/v1/clusters/${clusterId}/runtime-storage/${kind}/preview`,
    {
      data: {
        path: filePath,
        max_bytes: 65536,
      },
    },
  );
  const rawText = await response.text();
  expect(response.ok(), `preview ${kind} ${filePath} failed: ${rawText}`).toBeTruthy();
  const body = JSON.parse(rawText) as {
    error_msg?: string;
    data?: RuntimeStoragePreviewPayload;
  };
  expect(body.error_msg ?? '').toBe('');
  expect(body.data).toBeTruthy();
  return body.data!;
}

export async function inspectImapWalApi(
  request: APIRequestContext,
  clusterId: number,
  filePath: string,
): Promise<RuntimeStorageImapInspectPayload> {
  const response = await request.post(
    `${backendBaseURL}/api/v1/clusters/${clusterId}/runtime-storage/imap/inspect`,
    {
      data: {path: filePath},
    },
  );
  const rawText = await response.text();
  expect(response.ok(), `imap inspect ${filePath} failed: ${rawText}`).toBeTruthy();
  const body = JSON.parse(rawText) as {
    error_msg?: string;
    data?: RuntimeStorageImapInspectPayload;
  };
  expect(body.error_msg ?? '').toBe('');
  expect(body.data).toBeTruthy();
  return body.data!;
}

export function isImapWalFileName(name?: string): boolean {
  const normalized = String(name || '')
    .trim()
    .toLowerCase();
  return normalized === 'wal.txt' || normalized.endsWith('_wal.txt');
}

export async function syncTemplatesAndRestartCluster(
  page: Page,
  clusterId: number,
  configTypes: ConfigType[],
  engineTarget?: {hostIP: string; httpPort: number; installDir: string},
): Promise<void> {
  const request = page.context().request;
  for (const configType of configTypes) {
    const syncResult = await syncClusterTemplateToAllNodesApi(
      request,
      clusterId,
      configType,
    );
    expect(
      syncResult.push_errors ?? [],
      `sync ${configType} push errors`,
    ).toHaveLength(0);
  }

  const restartResp = await request.post(
    `${backendBaseURL}/api/v1/clusters/${clusterId}/restart`,
  );
  expect(
    restartResp.ok(),
    `restart cluster ${clusterId} failed: ${await restartResp.text()}`,
  ).toBeTruthy();

  await ensureClusterRunning(page, clusterId, 240000);
  await waitForStxJavaProxyHealthy(page, clusterId, 240000);
  if (engineTarget) {
    await waitForEngineRestReady(
      request,
      engineTarget.hostIP,
      engineTarget.httpPort,
      engineTarget.installDir,
    );
  }
}

const storageServers = {HDFS: 32002, S3: 32003, LOCAL_FILE: 32004};
type CheckpointStorage = keyof typeof storageServers;

function cdcTask(storage: CheckpointStorage) {
  const port = Number(process.env.E2E_STORAGE_MYSQL_PORT);
  const password = process.env.E2E_STORAGE_MYSQL_PASSWORD;
  if (!port || !password) {throw new Error('Missing runtime storage MySQL fixture');}
  return `env {
  parallelism = 1
  job.mode = "STREAMING"
  checkpoint.interval = 8000
}
source {
  MySQL-CDC {
    url = "jdbc:mysql://127.0.0.1:${port}/stx_ck?useSSL=false&serverTimezone=UTC"
    username = "stx_reader"
    password = "${password}"
    server-id = "${storageServers[storage]}"
    startup.mode = "latest"
    table-names = ["stx_ck.orders", "stx_ck.items"]
    format = "compatible_debezium_json"
    debezium {
      "key.converter.schemas.enable" = "true"
      "value.converter.schemas.enable" = "true"
    }
  }
}
sink {
  Console {}
}`;
}

async function expectCheckpointTables(
  request: APIRequestContext,
  clusterId: number,
  jobId: number,
  storage: CheckpointStorage,
) {
  const config = (await getRuntimeStorageDetailsApi(request, clusterId)).checkpoint;
  expect(config?.storage_type?.toUpperCase()).toBe(storage);
  expect(config?.namespace).toBeTruthy();
  if (storage === 'HDFS') {expect(config?.hdfs_ha_enabled).toBe(true);}
  const job = await getSyncJob(request, jobId);
  expect(job.engine_job_id).toMatch(/^[1-9]\d*$/);
  expect(job.execution_id).toBeTruthy();
  await expect(async () => {
    const response = await request.get(`${backendBaseURL}/api/v1/sync/jobs/${jobId}/source-metadata`, {timeout: 10000});
    expect(response.status()).toBe(200);
    const body = await response.json() as {data: SyncJobSourceMetadata; error_msg?: string};
    expect(body.error_msg || '').toBe('');
    const data = body.data;
    expect(data.reason).toBeFalsy();
    expect(data.jobId).toBe(String(jobId));
    expect(data.executionId).toBe(job.execution_id);
    expect(data.engineJobId).toBe(job.engine_job_id);
    expect(data.pipelines).toHaveLength(1);
    const [group] = data.pipelines;
    expect(group.reason).toBeFalsy();
    expect(group.pipelineId).toBeGreaterThan(0);
    expect(group.checkpointId).toMatch(/^[1-9]\d*$/);
    expect(group.sources).toHaveLength(1);
    const [source] = group.sources;
    expect(source).toMatchObject({
      origin: 'checkpoint', scope: 'assigned', coverage: 'complete', knownCount: 2, totalCount: 2,
      source: {configIndex: 0, plugin: 'MySQL-CDC', actionName: 'Source[0]-MySQL-CDC'},
      engineJobId: job.engine_job_id, pipelineId: group.pipelineId, checkpointId: group.checkpointId,
    });
    expect(Date.parse(source.completedAt!)).toBe(Date.parse(group.completedAt!));
    const snapshot = await getJobCheckpointSnapshot(request, jobId);
    expect(snapshot.engine_job_id).toBe(job.engine_job_id);
    expect(snapshot.overview?.jobId).toBe(job.engine_job_id);
    const pipeline = snapshot.overview?.pipelines?.find(p => p.pipelineId === group.pipelineId);
    expect(pipeline?.latestCompleted?.status).toBe('COMPLETED');
    expect(String(pipeline?.latestCompleted?.checkpointId)).toBe(group.checkpointId);
    expect(Date.parse(source.completedAt!)).toBe(pipeline?.latestCompleted?.completedTimestamp);
    const {items} = await listRuntimeStorageApi(request, clusterId, 'checkpoint', config!.namespace!);
    const suffix = `-${group.pipelineId}-${group.checkpointId}.ser`;
    const files = items.filter(file => file.path?.split('/').at(-2) === data.engineJobId && file.name?.endsWith(suffix));
    expect(files).toHaveLength(1);
    const paths = ['stx_ck.items', 'stx_ck.orders'];
    expect(source.objects.map(item => item.fullName).sort()).toEqual(paths);
    expect(source.positions?.flatMap(pos => pos.objects ?? []).sort()).toEqual(paths);
    for (const item of source.objects) {
      const orders = item.fullName === 'stx_ck.orders';
      expect(item.kind).toBe('table');
      expect(item.schema.coverage).toBe('complete');
      expect(item.schema.primaryKey).toEqual([orders ? 'order_id' : 'item_id']);
      expect(item.schema.columns.map(col => [col.name, col.nativeType?.toUpperCase(), col.nullable])).toEqual(
        orders ? [['order_id', 'BIGINT', false], ['label', 'VARCHAR', false]] : [['item_id', 'INT', false], ['order_ref', 'BIGINT', true]],
      );
      if (orders) {expect(item.schema.columns[1].length).toBe(36);}
    }
    console.log(`[runtime-storage-real] ${storage} job=${jobId} engine=${data.engineJobId} pipeline=${group.pipelineId} checkpoint=${group.checkpointId} assigned=2 schemas=2 keys=2`);
  }).toPass({timeout: 75000, intervals: [2000, 3000, 5000]});
}

export async function runStreamingJobForCheckpoint(
  page: Page,
  clusterId: number,
  engineVersion: string,
  namePrefix: string,
  storage: CheckpointStorage,
): Promise<{
  taskId: number;
  jobId: number;
  platformJobId: string;
  content: string;
}> {
  const request = page.context().request;
  const content = cdcTask(storage);
  const task = await createSyncTask(request, {
    clusterId,
    engineVersion,
    name: `${namePrefix}-${Date.now()}`,
    content,
  });
  await publishSyncTask(request, task.taskId);
  const submitted = await runSyncTask(request, task.taskId);
  expect(submitted.id).toBeGreaterThan(0);

  await expect
    .poll(
      async () => {
        const snapshot = await getJobCheckpointSnapshot(request, submitted.id);
        const hasCompletedHistory = (snapshot.history ?? []).some((item) =>
          String(item.checkpoint?.status || '')
            .toUpperCase()
            .includes('COMPLETED'),
        );
        const hasCompletedOverview = Boolean(
          snapshot.overview?.pipelines?.[0]?.latestCompleted?.checkpointId,
        );
        return hasCompletedHistory || hasCompletedOverview;
      },
      {
        message: `waiting for COMPLETED checkpoint on streaming job ${submitted.id}`,
        timeout: 180000,
        intervals: [2000, 3000, 5000],
      },
    )
    .toBeTruthy();

  await expectCheckpointTables(request, clusterId, submitted.id, storage);
  if (storage === 'HDFS') {
    await page.goto(`/dashboard?tab=list&job=${submitted.id}`);
    await expectSourceTableView(page, 2, 'stx_ck.orders', 'order_id', true);
  }
  await cancelSyncJob(request, submitted.id, true);
  const terminalStatuses = new Set([
    'canceled',
    'cancelled',
    'finished',
    'success',
    'stopped',
    'savepoint_done',
    'saved',
  ]);
  const stopped = await waitForJobStatus(
    request,
    submitted.id,
    (job) =>
      Boolean(job.finished_at) ||
      terminalStatuses.has(String(job.status || '').toLowerCase()),
    180000,
  );
  expect(
    String(stopped.status || '').toLowerCase(),
    `streaming job ${submitted.id} should not end in failed status`,
  ).not.toBe('failed');
  expect(stopped.platform_job_id).toBeTruthy();
  return {
    taskId: task.taskId,
    jobId: submitted.id,
    platformJobId: String(stopped.platform_job_id),
    content,
  };
}

export async function runStxCli<T = unknown>(
  cliConfigHome: string,
  args: string[],
  options: {stdin?: string; timeoutMs?: number; expectFailure?: boolean} = {},
): Promise<{
  code: number;
  result: CLIResultEnvelope<T> | null;
  events: CLIEventEnvelope[];
  stdout: string;
  stderr: string;
}> {
  const timeoutMs = options.timeoutMs ?? 120000;
  return new Promise((resolve, reject) => {
    const child = spawn(stxBinary, args, {
      cwd: repoRoot,
      env: {
        ...process.env,
        XDG_CONFIG_HOME: cliConfigHome,
        NO_COLOR: '1',
      },
      stdio: ['pipe', 'pipe', 'pipe'],
    });
    let stdout = '';
    let stderr = '';
    const timer = setTimeout(() => child.kill('SIGKILL'), timeoutMs);

    child.stdout.setEncoding('utf8');
    child.stderr.setEncoding('utf8');
    child.stdout.on('data', (chunk: string) => {
      stdout += chunk;
    });
    child.stderr.on('data', (chunk: string) => {
      stderr += chunk;
    });
    child.on('error', (error) => {
      clearTimeout(timer);
      reject(error);
    });
    child.on('close', (code, signal) => {
      clearTimeout(timer);
      const exitCode = code ?? -1;
      if (!options.expectFailure && exitCode !== 0) {
        reject(
          new Error(
            `stx ${args.join(' ')} failed: code=${exitCode} signal=${signal || '-'} stdout=${stdout.trim()} stderr=${stderr.trim()}`,
          ),
        );
        return;
      }
      try {
        const events = stderr
          .split('\n')
          .map((line) => line.trim())
          .filter(Boolean)
          .map((line) => JSON.parse(line) as CLIEventEnvelope);
        const trimmedStdout = stdout.trim();
        const result = trimmedStdout
          ? (JSON.parse(trimmedStdout) as CLIResultEnvelope<T>)
          : null;
        resolve({code: exitCode, result, events, stdout, stderr});
      } catch (error) {
        reject(
          new Error(
            `stx ${args.join(' ')} returned non-JSON output: ${String(error)} stdout=${stdout.trim()} stderr=${stderr.trim()}`,
          ),
        );
      }
    });

    child.stdin.end(options.stdin ?? '');
  });
}
