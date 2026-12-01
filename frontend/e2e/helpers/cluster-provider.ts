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

import {
  expect,
  type APIRequestContext,
  type APIResponse,
  type Page,
} from '@playwright/test';

import {
  getClusterDeployMode,
  getClusterExecutionMode,
  getRuntimePlatform,
  isApplicationInfra,
  isK8sInfra,
  type ClusterDeployMode,
  type ClusterExecutionMode,
  type RuntimePlatform,
} from '@/lib/infra';

export type ClusterInfraType =
  | 'bare_metal'
  | 'kubernetes_session'
  | 'kubernetes_application_template'
  | 'kubernetes_application_instance'
  | 'yarn_session'
  | 'yarn_application_template'
  | 'yarn_application_instance';

export interface ClusterFixtureContext {
  clusterId: number;
  infraType: ClusterInfraType;
  engineVersion: string;
  clusterName?: string;
  clusterCode?: string;
  namespace?: string;
  hostId?: number;
}

export interface ClusterFixtureTraits {
  platform: RuntimePlatform;
  executionMode: ClusterExecutionMode;
  deployMode: ClusterDeployMode;
  isKubernetes: boolean;
  isApplication: boolean;
}

export interface ClusterFixtureProvider {
  readonly name: string;
  readonly infraType: ClusterInfraType;
  provision(
    request: APIRequestContext,
    page?: Page,
  ): Promise<ClusterFixtureContext>;
  teardown(
    request: APIRequestContext,
    ctx: ClusterFixtureContext,
  ): Promise<void>;
}

export interface APIEnvelope<T> {
  error_msg?: string;
  error_code?: string;
  data?: T;
}

export interface ConfirmationChallengeData {
  confirmation_id?: string;
  risk_level?: string;
  impact?: string;
}

export interface STXJavaProxyStatusData {
  cluster_id?: number;
  running?: boolean;
  healthy?: boolean;
  managed?: boolean;
  endpoint?: string;
  message?: string;
  pod_phase?: string;
  pod_events?: string[];
  service_url?: string;
}

export interface InstalledPluginData {
  plugin_name?: string;
  name?: string;
  category?: string;
  status?: string;
  version?: string;
  readonly?: boolean;
}

export interface SyncPluginFactoryInfo {
  factory_identifier: string;
  class_name?: string;
  origin?: string;
}

export interface SyncPluginFactoryListData {
  plugin_type: string;
  plugins?: SyncPluginFactoryInfo[];
  warnings?: string[];
}

export interface SyncPluginOptionDescriptor {
  key: string;
  type?: string;
  required_mode?: string;
  default_value?: unknown;
  description?: string;
}

export interface SyncPluginOptionSchemaData {
  plugin_type: string;
  factory_identifier: string;
  options?: SyncPluginOptionDescriptor[];
  warnings?: string[];
}

export interface RuntimeStorageSpecData {
  kind?: string;
  enabled?: boolean;
  storage_type?: string;
  namespace?: string;
  size_available?: boolean;
  cleanup_supported?: boolean;
  warning?: string;
}

export interface RuntimeStorageDetailsData {
  cluster_id?: number;
  config_source?: string;
  checkpoint?: RuntimeStorageSpecData;
  imap?: RuntimeStorageSpecData;
}

export interface RuntimeStorageValidationData {
  kind?: string;
  success?: boolean;
  warning?: string;
  hosts?: Array<{
    host_id?: number;
    host_name?: string;
    success?: boolean;
    message?: string;
  }>;
}

export interface ValidateResultData {
  valid?: boolean;
  errors?: string[];
  warnings?: string[];
  summary?: string;
}

export interface SyncTaskData {
  id: number;
  name: string;
  cluster_id?: number;
  mode?: string;
  status?: string;
  current_version?: number;
}

export interface SyncTaskFixture {
  folderId: number;
  taskId: number;
  version: number;
  name: string;
}

export interface SyncJobData {
  id: number;
  task_id: number;
  cluster_id?: number;
  platform_job_id?: string;
  engine_job_id?: string;
  run_type?: string;
  status?: string;
  error_message?: string;
  started_at?: string;
  finished_at?: string;
  submit_spec?: Record<string, unknown>;
  result_preview?: Record<string, unknown>;
}

export interface SyncJobListData {
  total?: number;
  items?: SyncJobData[];
}

export interface SyncJobLogsData {
  logs?: string;
  next_offset?: string;
  has_more?: boolean;
  empty_reason?: string;
  source?: string;
  pod_name?: string;
  role?: string;
}

export interface K8sPodSummary {
  name: string;
  role?: string;
  ready?: boolean;
  phase?: string;
  pod_ip?: string;
  restarts?: number;
  waiting_reason?: string;
}

export interface K8sApplicationEvent {
  type?: string;
  reason?: string;
  message?: string;
  involved_kind?: string;
  involved_name?: string;
  count?: number;
}

export interface K8sEventsData {
  application_id?: string;
  namespace?: string;
  events?: K8sApplicationEvent[];
}

const TERMINAL_JOB_STATUSES = new Set([
  'success',
  'finished',
  'failed',
  'canceled',
  'cancelled',
  'savepoint_done',
  'stopped',
]);

const SUCCEEDED_JOB_STATUSES = new Set(['success', 'finished']);
const CANCELED_JOB_STATUSES = new Set([
  'canceled',
  'cancelled',
  'savepoint_done',
  'stopped',
]);
const RUNNING_JOB_STATUSES = new Set(['running']);

export function getBackendBaseURL(): string {
  return process.env.E2E_BACKEND_BASE_URL ?? 'http://127.0.0.1:18000';
}

export function describeClusterFixture(
  ctx: ClusterFixtureContext,
): ClusterFixtureTraits {
  return {
    platform: getRuntimePlatform(ctx.infraType),
    executionMode: getClusterExecutionMode(ctx.infraType),
    deployMode: getClusterDeployMode(ctx.infraType),
    isKubernetes: isK8sInfra(ctx.infraType),
    isApplication: isApplicationInfra(ctx.infraType),
  };
}

export function normalizeJobStatus(status?: string | null): string {
  return (status ?? '').trim().toLowerCase();
}

export function isTerminalJobStatus(status?: string | null): boolean {
  return TERMINAL_JOB_STATUSES.has(normalizeJobStatus(status));
}

export function isSucceededJobStatus(status?: string | null): boolean {
  return SUCCEEDED_JOB_STATUSES.has(normalizeJobStatus(status));
}

export function isCanceledJobStatus(status?: string | null): boolean {
  return CANCELED_JOB_STATUSES.has(normalizeJobStatus(status));
}

export function isRunningJobStatus(status?: string | null): boolean {
  return RUNNING_JOB_STATUSES.has(normalizeJobStatus(status));
}

export async function assertOkResponse(
  response: APIResponse,
  label: string,
): Promise<void> {
  if (response.ok()) {
    return;
  }
  const body = await response.text();
  throw new Error(`${label} failed with HTTP ${response.status()}: ${body}`);
}

export async function readEnvelope<T>(
  response: APIResponse,
  label: string,
): Promise<T> {
  await assertOkResponse(response, label);
  const payload = (await response.json()) as APIEnvelope<T>;
  expect(payload.error_msg ?? '', `${label} error_msg`).toBe('');
  return payload.data as T;
}

export async function sendConfirmedRequest(
  request: APIRequestContext,
  method: 'POST' | 'PUT' | 'DELETE',
  url: string,
  options?: {
    data?: unknown;
    params?: Record<string, string>;
    idempotencyKey?: string;
    label?: string;
  },
): Promise<APIResponse> {
  const key =
    options?.idempotencyKey ??
    `k8s-e2e-${Date.now()}-${Math.random().toString(36).slice(2, 10)}`;
  const baseHeaders: Record<string, string> = {
    'X-STX-Client': 'web',
    'Idempotency-Key': key,
    'X-STX-Confirm': 'true',
  };

  const invoke = async (headers: Record<string, string>) => {
    const reqOpts = {
      data: options?.data,
      params: options?.params,
      headers,
    };
    if (method === 'DELETE') {
      return request.delete(url, reqOpts);
    }
    if (method === 'PUT') {
      return request.put(url, reqOpts);
    }
    return request.post(url, reqOpts);
  };

  const first = await invoke(baseHeaders);
  if (first.status() !== 428) {
    return first;
  }

  const challenge = (await first.json()) as APIEnvelope<ConfirmationChallengeData>;
  const confirmationId = challenge.data?.confirmation_id?.trim() ?? '';
  expect(
    confirmationId,
    `${options?.label ?? url} 428 confirmation_id`,
  ).toBeTruthy();

  return invoke({
    ...baseHeaders,
    'X-STX-Confirmation-ID': confirmationId,
  });
}

export async function deleteClusterWithConfirmation(
  request: APIRequestContext,
  clusterId: number,
  options?: {forceDelete?: boolean},
): Promise<void> {
  const baseURL = getBackendBaseURL();
  const params = options?.forceDelete ? {force_delete: 'true'} : undefined;
  const response = await sendConfirmedRequest(
    request,
    'DELETE',
    `${baseURL}/api/v1/clusters/${clusterId}`,
    {
      params,
      label: `delete cluster ${clusterId}`,
    },
  );
  await assertOkResponse(response, `delete cluster ${clusterId}`);
}

export async function waitForClusterJavaProxyHealthy(
  request: APIRequestContext,
  ctx: ClusterFixtureContext,
  timeoutMs = 180000,
): Promise<STXJavaProxyStatusData> {
  const baseURL = getBackendBaseURL();
  const traits = describeClusterFixture(ctx);
  const state: {latest: STXJavaProxyStatusData | null} = {latest: null};
  let attempts = 0;

  await expect
    .poll(
      async () => {
        attempts += 1;
        const response = await request.get(
          `${baseURL}/api/v1/clusters/${ctx.clusterId}/stx-java-proxy/status`,
        );
        if (!response.ok()) {
          return false;
        }
        const payload =
          (await response.json()) as APIEnvelope<STXJavaProxyStatusData>;
        state.latest = payload.data ?? null;
        if (state.latest?.healthy === true) {
          return true;
        }
        if (traits.isKubernetes && attempts % 4 === 0) {
          await request
            .post(
              `${baseURL}/api/v1/clusters/${ctx.clusterId}/k8s/java-proxy/retry`,
            )
            .catch(() => undefined);
        }
        return false;
      },
      {timeout: timeoutMs, intervals: [2000, 3000, 5000]},
    )
    .toBe(true);

  if (!state.latest) {
    throw new Error(`java proxy status missing for cluster ${ctx.clusterId}`);
  }
  return state.latest;
}

export async function assertReadOnlyInstalledPlugins(
  request: APIRequestContext,
  ctx: ClusterFixtureContext,
): Promise<InstalledPluginData[]> {
  const baseURL = getBackendBaseURL();
  const response = await request.get(
    `${baseURL}/api/v1/clusters/${ctx.clusterId}/plugins`,
  );
  const plugins = await readEnvelope<InstalledPluginData[]>(
    response,
    `list installed plugins for cluster ${ctx.clusterId}`,
  );
  expect(Array.isArray(plugins)).toBe(true);
  expect(plugins.length).toBeGreaterThan(0);
  return plugins;
}

export async function assertPluginDiscoveryAndOptionRules(
  request: APIRequestContext,
  ctx: ClusterFixtureContext,
  factoryIdentifier = 'FakeSource',
  pluginType: 'source' | 'sink' | 'transform' = 'source',
): Promise<{
  list: SyncPluginFactoryListData;
  options: SyncPluginOptionSchemaData;
}> {
  const baseURL = getBackendBaseURL();
  const listResp = await request.post(`${baseURL}/api/v1/sync/plugins/list`, {
    data: {
      cluster_id: ctx.clusterId,
      plugin_type: pluginType,
    },
  });
  const listData = await readEnvelope<SyncPluginFactoryListData>(
    listResp,
    `list sync ${pluginType} plugins`,
  );
  const factories = listData.plugins ?? [];
  expect(factories.length).toBeGreaterThan(0);
  const matched = factories.find(
    (item) =>
      item.factory_identifier.toLowerCase() === factoryIdentifier.toLowerCase(),
  );
  expect(
    matched,
    `expected plugin ${factoryIdentifier} in ${pluginType} list`,
  ).toBeTruthy();

  const optsResp = await request.post(
    `${baseURL}/api/v1/sync/plugins/options`,
    {
      data: {
        cluster_id: ctx.clusterId,
        plugin_type: pluginType,
        factory_identifier: matched?.factory_identifier ?? factoryIdentifier,
      },
    },
  );
  const optionsData = await readEnvelope<SyncPluginOptionSchemaData>(
    optsResp,
    `get option rules for ${factoryIdentifier}`,
  );
  expect((optionsData.options ?? []).length).toBeGreaterThan(0);

  return {list: listData, options: optionsData};
}

export async function assertRuntimeStorageProbe(
  request: APIRequestContext,
  ctx: ClusterFixtureContext,
): Promise<{
  details: RuntimeStorageDetailsData;
  validation: RuntimeStorageValidationData;
}> {
  const baseURL = getBackendBaseURL();
  const traits = describeClusterFixture(ctx);

  const detailsResp = await request.get(
    `${baseURL}/api/v1/clusters/${ctx.clusterId}/runtime-storage`,
  );
  const details = await readEnvelope<RuntimeStorageDetailsData>(
    detailsResp,
    `get runtime storage details for cluster ${ctx.clusterId}`,
  );
  expect(details.checkpoint).toBeTruthy();

  if (
    traits.isKubernetes &&
    (details.checkpoint?.storage_type ?? '').toUpperCase() === 'LOCAL_FILE'
  ) {
    expect(details.checkpoint?.size_available).toBe(false);
    expect(details.checkpoint?.cleanup_supported).toBe(false);
    expect((details.checkpoint?.warning ?? '').trim().length).toBeGreaterThan(
      0,
    );
  }

  const validateResp = await request.post(
    `${baseURL}/api/v1/clusters/${ctx.clusterId}/runtime-storage/checkpoint/validate`,
    {data: {}},
  );
  const validation = await readEnvelope<RuntimeStorageValidationData>(
    validateResp,
    `validate runtime storage checkpoint for cluster ${ctx.clusterId}`,
  );
  expect(validation.success).toBe(true);

  return {details, validation};
}

export function buildFakeToConsoleBatchHocon(options?: {
  rowNum?: number;
  jobName?: string;
}): string {
  const rowNum = options?.rowNum ?? 10;
  const jobName = options?.jobName ?? 'stx-k8s-e2e-batch';
  return [
    'env {',
    '  parallelism = 1',
    '  job.mode = "BATCH"',
    `  job.name = "${jobName}"`,
    '}',
    'source {',
    '  FakeSource {',
    `    row.num = ${rowNum}`,
    '    schema = {',
    '      fields {',
    '        id = "int"',
    '        name = "string"',
    '      }',
    '    }',
    '  }',
    '}',
    'sink {',
    '  Console {}',
    '}',
  ].join('\n');
}

export function buildFakeToConsoleStreamingHocon(options?: {
  rowNum?: number;
  splitNum?: number;
  checkpointIntervalMs?: number;
  jobName?: string;
}): string {
  const rowNum = options?.rowNum ?? 2000;
  const splitNum = options?.splitNum ?? 1;
  const checkpointIntervalMs = options?.checkpointIntervalMs ?? 5000;
  const jobName = options?.jobName ?? 'stx-k8s-e2e-streaming';
  return [
    'env {',
    '  parallelism = 1',
    '  job.mode = "STREAMING"',
    `  checkpoint.interval = ${checkpointIntervalMs}`,
    `  job.name = "${jobName}"`,
    '}',
    'source {',
    '  FakeSource {',
    `    row.num = ${rowNum}`,
    `    split.num = ${splitNum}`,
    '    split.read-interval = 2000',
    '    schema = {',
    '      fields {',
    '        id = "int"',
    '        name = "string"',
    '      }',
    '    }',
    '  }',
    '}',
    'sink {',
    '  Console {}',
    '}',
  ].join('\n');
}

export function buildFailingEngineErrorHocon(options?: {
  useAssertSink?: boolean;
  jobName?: string;
}): string {
  const jobName = options?.jobName ?? 'stx-k8s-e2e-error-probe';
  if (options?.useAssertSink !== false) {
    return [
      'env {',
      '  parallelism = 1',
      '  job.mode = "BATCH"',
      `  job.name = "${jobName}"`,
      '}',
      'source {',
      '  FakeSource {',
      '    row.num = 2',
      '    schema = {',
      '      fields {',
      '        id = "int"',
      '        name = "string"',
      '      }',
      '    }',
      '  }',
      '}',
      'sink {',
      '  Assert {',
      '    rules = {',
      '      row_rules = [',
      '        {',
      '          rule_type = MIN_ROW',
      '          rule_value = 9999',
      '        }',
      '      ]',
      '    }',
      '  }',
      '}',
    ].join('\n');
  }
  return [
    'env {',
    '  parallelism = 1',
    '  job.mode = "BATCH"',
    `  job.name = "${jobName}"`,
    '}',
    'source {',
    '  FakeSource {',
    '    row.num = 2',
    '    schema = {',
    '      fields {',
    '        raw_text = "string"',
    '      }',
    '    }',
    '  }',
    '}',
    'transform {',
    '  Sql {',
    '    query = "select cast(raw_text as int) as bad_id from dual"',
    '  }',
    '}',
    'sink {',
    '  Console {}',
    '}',
  ].join('\n');
}

export async function createSyncFolder(
  request: APIRequestContext,
  name: string,
  parentId?: number,
): Promise<number> {
  const baseURL = getBackendBaseURL();
  const response = await request.post(`${baseURL}/api/v1/sync/tasks`, {
    data: {
      parent_id: parentId,
      node_type: 'folder',
      name,
    },
  });
  const data = await readEnvelope<SyncTaskData>(
    response,
    `create sync folder ${name}`,
  );
  expect(data.id).toBeTruthy();
  return Number(data.id);
}

export async function createAndPublishSyncTask(
  request: APIRequestContext,
  ctx: ClusterFixtureContext,
  options: {
    name: string;
    content: string;
    parentId?: number;
    contentFormat?: string;
    jobName?: string;
    definition?: Record<string, unknown>;
    skipConnectionTest?: boolean;
  },
): Promise<SyncTaskFixture> {
  const baseURL = getBackendBaseURL();
  const folderId =
    options.parentId ??
    (await createSyncFolder(request, `e2e-folder-${Date.now()}`));

  const createResp = await request.post(`${baseURL}/api/v1/sync/tasks`, {
    data: {
      parent_id: folderId,
      node_type: 'file',
      name: options.name,
      cluster_id: ctx.clusterId,
      engine_version: ctx.engineVersion,
      content_format: options.contentFormat ?? 'hocon',
      content: options.content,
      job_name: options.jobName ?? options.name,
      definition: options.definition ?? {},
    },
  });
  const task = await readEnvelope<SyncTaskData>(
    createResp,
    `create sync task ${options.name}`,
  );
  expect(task.id).toBeTruthy();

  const validateResp = await request.post(
    `${baseURL}/api/v1/sync/tasks/${task.id}/validate`,
  );
  const validateResult = await readEnvelope<ValidateResultData>(
    validateResp,
    `validate sync task ${options.name}`,
  );
  expect(
    validateResult.valid,
    `validate errors: ${JSON.stringify(validateResult.errors ?? [])}`,
  ).toBe(true);

  if (!options.skipConnectionTest) {
    const connResp = await request.post(
      `${baseURL}/api/v1/sync/tasks/${task.id}/test-connections`,
    );
    const connResult = await readEnvelope<ValidateResultData>(
      connResp,
      `test connections for sync task ${options.name}`,
    );
    expect(
      connResult.valid,
      `connection test errors: ${JSON.stringify(connResult.errors ?? [])}`,
    ).toBe(true);
  }

  const publishResp = await request.post(
    `${baseURL}/api/v1/sync/tasks/${task.id}/publish`,
    {
      data: {comment: 'k8s engine real e2e publish'},
    },
  );
  const versionData = await readEnvelope<{version: number}>(
    publishResp,
    `publish sync task ${options.name}`,
  );
  expect(versionData.version).toBeGreaterThan(0);

  return {
    folderId,
    taskId: Number(task.id),
    version: Number(versionData.version),
    name: options.name,
  };
}

export async function submitSyncTaskJob(
  request: APIRequestContext,
  taskId: number,
): Promise<SyncJobData> {
  const baseURL = getBackendBaseURL();
  const response = await request.post(
    `${baseURL}/api/v1/sync/tasks/${taskId}/submit`,
  );
  const job = await readEnvelope<SyncJobData>(
    response,
    `submit sync task ${taskId}`,
  );
  expect(job.id).toBeTruthy();
  return job;
}

export async function getSyncJob(
  request: APIRequestContext,
  jobId: number,
  fresh = true,
): Promise<SyncJobData> {
  const baseURL = getBackendBaseURL();
  const response = await request.get(`${baseURL}/api/v1/sync/jobs/${jobId}`, {
    params: fresh ? {fresh: '1'} : undefined,
  });
  return readEnvelope<SyncJobData>(response, `get sync job ${jobId}`);
}

export async function listSyncJobs(
  request: APIRequestContext,
  params: Record<string, string>,
): Promise<SyncJobData[]> {
  const baseURL = getBackendBaseURL();
  const response = await request.get(`${baseURL}/api/v1/sync/jobs`, {
    params: {current: '1', size: '100', ...params},
  });
  const list = await readEnvelope<SyncJobListData>(response, 'list sync jobs');
  return list.items ?? [];
}

export async function waitForSyncJobState(
  request: APIRequestContext,
  jobId: number,
  predicate: (job: SyncJobData) => boolean,
  timeoutMs = 180000,
): Promise<SyncJobData> {
  const state: {latest: SyncJobData | null} = {latest: null};
  await expect
    .poll(
      async () => {
        state.latest = await getSyncJob(request, jobId, true);
        return predicate(state.latest);
      },
      {timeout: timeoutMs, intervals: [1500, 2500, 4000]},
    )
    .toBe(true);
  if (!state.latest) {
    throw new Error(`sync job ${jobId} state unavailable after polling`);
  }
  return state.latest;
}

export async function runFakeToConsoleBatchJob(
  request: APIRequestContext,
  ctx: ClusterFixtureContext,
  options?: {
    name?: string;
    parentId?: number;
    rowNum?: number;
    timeoutMs?: number;
  },
): Promise<{task: SyncTaskFixture; job: SyncJobData}> {
  const name = options?.name ?? `fake-batch-${Date.now()}`;
  const content = buildFakeToConsoleBatchHocon({
    rowNum: options?.rowNum ?? 10,
    jobName: name,
  });
  const task = await createAndPublishSyncTask(request, ctx, {
    name,
    content,
    parentId: options?.parentId,
  });
  const submitted = await submitSyncTaskJob(request, task.taskId);
  const finalJob = await waitForSyncJobState(
    request,
    submitted.id,
    (item) => isTerminalJobStatus(item.status),
    options?.timeoutMs ?? 240000,
  );
  expect(
    isSucceededJobStatus(finalJob.status),
    `batch job ${finalJob.id} ended in ${finalJob.status}: ${finalJob.error_message ?? ''}`,
  ).toBe(true);
  return {task, job: finalJob};
}

export async function cancelSyncJob(
  request: APIRequestContext,
  jobId: number,
  stopWithSavepoint: boolean,
): Promise<SyncJobData> {
  const baseURL = getBackendBaseURL();
  const response = await request.post(
    `${baseURL}/api/v1/sync/jobs/${jobId}/cancel`,
    {
      data: {stop_with_savepoint: stopWithSavepoint},
    },
  );
  return readEnvelope<SyncJobData>(
    response,
    `cancel sync job ${jobId} (savepoint=${String(stopWithSavepoint)})`,
  );
}

export async function recoverSyncJob(
  request: APIRequestContext,
  jobId: number,
): Promise<SyncJobData> {
  const baseURL = getBackendBaseURL();
  const response = await request.post(
    `${baseURL}/api/v1/sync/jobs/${jobId}/recover`,
  );
  return readEnvelope<SyncJobData>(response, `recover sync job ${jobId}`);
}

export async function assertSyncJobLogsAndDownload(
  request: APIRequestContext,
  jobId: number,
  options?: {
    role?: string;
    pod?: string;
    tailLines?: number;
    timeoutMs?: number;
  },
): Promise<{page: SyncJobLogsData; downloadedBytes: number}> {
  const baseURL = getBackendBaseURL();
  const baseParams: Record<string, string> = {
    limit_bytes: '65536',
  };
  if (options?.role) {
    baseParams.role = options.role;
  }
  if (options?.pod) {
    baseParams.pod = options.pod;
  }
  if (options?.tailLines && options.tailLines > 0) {
    baseParams.tail_lines = String(options.tailLines);
  }

  const state: {latestPage: SyncJobLogsData | null} = {latestPage: null};
  await expect
    .poll(
      async () => {
        const resp = await request.get(
          `${baseURL}/api/v1/sync/jobs/${jobId}/logs`,
          {params: baseParams},
        );
        if (!resp.ok()) {
          return false;
        }
        const payload = (await resp.json()) as APIEnvelope<SyncJobLogsData>;
        state.latestPage = payload.data ?? null;
        return Boolean((state.latestPage?.logs ?? '').trim().length > 0);
      },
      {timeout: options?.timeoutMs ?? 60000, intervals: [1500, 3000, 5000]},
    )
    .toBe(true);

  if (state.latestPage?.next_offset) {
    const nextOffset = state.latestPage.next_offset;
    const nextResp = await request.get(
      `${baseURL}/api/v1/sync/jobs/${jobId}/logs`,
      {
        params: {
          ...baseParams,
          offset: nextOffset,
        },
      },
    );
    await assertOkResponse(nextResp, `get next job logs page for ${jobId}`);
  }

  const downloadParams: Record<string, string> = {};
  if (options?.role) {
    downloadParams.role = options.role;
  }
  if (options?.pod) {
    downloadParams.pod = options.pod;
  }
  const downloadResp = await request.get(
    `${baseURL}/api/v1/sync/jobs/${jobId}/logs/download`,
    {params: downloadParams},
  );
  await assertOkResponse(downloadResp, `download job logs for ${jobId}`);
  const disposition = downloadResp.headers()['content-disposition'] ?? '';
  expect(disposition).toContain('attachment');
  const bodyText = await downloadResp.text();
  expect(bodyText.trim().length).toBeGreaterThan(0);

  if (!state.latestPage) {
    throw new Error(`job logs payload missing for job ${jobId}`);
  }
  return {
    page: state.latestPage,
    downloadedBytes: Buffer.byteLength(bodyText, 'utf8'),
  };
}

export async function assertK8sPodLogsHeadTailAndDownload(
  request: APIRequestContext,
  clusterId: number,
  podName: string,
  lines = 50,
): Promise<{headLogs: string; tailLogs: string; downloadedBytes: number}> {
  const baseURL = getBackendBaseURL();
  const encodedPod = encodeURIComponent(podName);

  const headResp = await request.get(
    `${baseURL}/api/v1/clusters/${clusterId}/k8s/pods/${encodedPod}/logs`,
    {params: {mode: 'head', lines: String(lines)}},
  );
  const headData = await readEnvelope<{logs?: string}>(
    headResp,
    `read head logs for pod ${podName}`,
  );
  const headLogs = headData.logs ?? '';
  expect(headLogs.trim().length).toBeGreaterThan(0);

  const tailResp = await request.get(
    `${baseURL}/api/v1/clusters/${clusterId}/k8s/pods/${encodedPod}/logs`,
    {params: {mode: 'tail', lines: String(lines)}},
  );
  const tailData = await readEnvelope<{logs?: string}>(
    tailResp,
    `read tail logs for pod ${podName}`,
  );
  const tailLogs = tailData.logs ?? '';
  expect(tailLogs.trim().length).toBeGreaterThan(0);

  const downloadResp = await request.get(
    `${baseURL}/api/v1/clusters/${clusterId}/k8s/pods/${encodedPod}/logs/download`,
  );
  await assertOkResponse(
    downloadResp,
    `download full logs for pod ${podName}`,
  );
  const disposition = downloadResp.headers()['content-disposition'] ?? '';
  expect(disposition).toContain('attachment');
  const fullText = await downloadResp.text();
  expect(fullText.trim().length).toBeGreaterThan(0);

  return {
    headLogs,
    tailLogs,
    downloadedBytes: Buffer.byteLength(fullText, 'utf8'),
  };
}

export async function assertStreamingSavepointAndRecover(
  request: APIRequestContext,
  ctx: ClusterFixtureContext,
  jobId: number,
  timeoutMs = 240000,
): Promise<{stoppedJob: SyncJobData; recoveredJob: SyncJobData}> {
  const runningJob = await waitForSyncJobState(
    request,
    jobId,
    (item) => isRunningJobStatus(item.status) || isTerminalJobStatus(item.status),
    timeoutMs,
  );
  expect(
    isRunningJobStatus(runningJob.status),
    `expected streaming job ${jobId} running before savepoint, got ${runningJob.status}: ${runningJob.error_message ?? ''}`,
  ).toBe(true);

  await cancelSyncJob(request, jobId, true);
  const stoppedJob = await waitForSyncJobState(
    request,
    jobId,
    (item) => isTerminalJobStatus(item.status),
    timeoutMs,
  );
  expect(
    isCanceledJobStatus(stoppedJob.status) ||
      isSucceededJobStatus(stoppedJob.status),
    `expected streaming job ${jobId} stopped cleanly on ${ctx.infraType}, got ${stoppedJob.status}: ${stoppedJob.error_message ?? ''}`,
  ).toBe(true);

  const recoveredInitial = await recoverSyncJob(request, jobId);
  expect(recoveredInitial.id).not.toBe(jobId);

  const recoveredJob = await waitForSyncJobState(
    request,
    recoveredInitial.id,
    (item) =>
      (isRunningJobStatus(item.status) &&
        Boolean((item.engine_job_id ?? '').trim())) ||
      isTerminalJobStatus(item.status),
    timeoutMs,
  );
  expect(
    isRunningJobStatus(recoveredJob.status) ||
      isSucceededJobStatus(recoveredJob.status),
    `expected recovered job ${recoveredJob.id} running/succeeded, got ${recoveredJob.status}: ${recoveredJob.error_message ?? ''}`,
  ).toBe(true);

  const originalEngineId = (
    stoppedJob.engine_job_id ??
    runningJob.engine_job_id ??
    ''
  ).trim();
  const recoveredEngineId = (recoveredJob.engine_job_id ?? '').trim();
  expect(recoveredEngineId.length).toBeGreaterThan(0);
  if (originalEngineId) {
    expect(recoveredEngineId).not.toBe(originalEngineId);
  }

  return {stoppedJob, recoveredJob};
}
