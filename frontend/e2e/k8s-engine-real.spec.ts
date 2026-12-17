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

import {execFile} from 'node:child_process';
import fs from 'node:fs/promises';
import {promisify} from 'node:util';
import {expect, test, type APIRequestContext} from './fixtures/offline-guard';

import {
  isEphemeralAppCluster,
  isK8sAppInstanceInfra,
  isK8sAppTemplateInfra,
  isK8sSessionInfra,
} from '@/lib/infra';
import {dismissOnboardingPathChooserIfPresent} from './helpers/auth';
import {
  assertK8sPodLogsHeadTailAndDownload,
  assertOkResponse,
  assertPluginDiscoveryAndOptionRules,
  assertReadOnlyInstalledPlugins,
  assertRuntimeStorageProbe,
  assertStreamingSavepointAndRecover,
  assertSyncJobLogsAndDownload,
  buildFailingEngineErrorHocon,
  buildFakeToConsoleStreamingHocon,
  cancelSyncJob,
  createAndPublishSyncTask,
  deleteClusterWithConfirmation,
  getBackendBaseURL,
  getSyncJob,
  isRunningJobStatus,
  isTerminalJobStatus,
  listSyncJobs,
  normalizeJobStatus,
  readEnvelope,
  runFakeToConsoleBatchJob,
  sendConfirmedRequest,
  submitSyncTaskJob,
  waitForClusterJavaProxyHealthy,
  waitForSyncJobState,
  type APIEnvelope,
  type ClusterFixtureContext,
  type K8sEventsData,
  type K8sPodSummary,
  type SyncPluginFactoryListData,
} from './helpers/cluster-provider';

const execFileAsync = promisify(execFile);

const engineVersion = process.env.E2E_K8S_ENGINE_VERSION ?? '3.1.0';
const primaryImage =
  process.env.E2E_K8S_SEATUNNEL_IMAGE ?? `apache/seatunnel:${engineVersion}`;
const rolloutImage =
  process.env.E2E_K8S_ROLLOUT_IMAGE ?? `${primaryImage}-rollout-ci`;
const deployedNamespace = process.env.E2E_K8S_NS_DEPLOYED ?? 'st-deployed';
const adoptedNamespace = process.env.E2E_K8S_NS_ADOPTED ?? 'st-adopted';
const appsNamespace = process.env.E2E_K8S_NS_APPS ?? 'st-apps';
const kubeconfigPath = process.env.E2E_K8S_KUBECONFIG_PATH ?? '';

interface HostInfoData {
  id: number;
  name: string;
  host_type?: string;
  k8s_access_mode?: string;
}

interface HostTestConnectionData {
  connected?: boolean;
  server_version?: string;
  permission_mode?: string;
  can_list_namespaces?: boolean;
  rbac?: Array<{
    resource?: string;
    verb?: string;
    allowed?: boolean;
  }>;
}

interface ClusterRecord {
  id: number;
  name: string;
  cluster_code?: string;
  version?: string;
  status?: string;
  infra_type?: string;
  auto_registered?: boolean;
  config?: Record<string, unknown>;
}

interface CreateK8sClusterResult {
  cluster?: ClusterRecord;
  proxy_status?: {
    healthy?: boolean;
    message?: string;
  };
}

interface ClusterStatusData {
  status?: string;
  health_status?: string;
  total_nodes?: number;
  online_nodes?: number;
  running_nodes?: number;
}

interface ClusterListData {
  total?: number;
  clusters?: ClusterRecord[];
}

interface WebUIEndpointsData {
  available?: boolean;
  proxy_base_url?: string;
  reason?: string;
}

interface MonitoringIntegrationData {
  components?: Array<{
    name?: string;
    status?: string;
    targets?: Array<{
      cluster_id?: number;
      target?: string;
      state?: string;
      url?: string;
    }>;
  }>;
}

interface DiscoveredK8sCluster {
  base_name?: string;
  namespace?: string;
  deployment_mode?: string;
  hybrid_workload_name?: string;
  hybrid?: {name?: string; ready_replicas?: number};
  master_service_name?: string;
  master_node_port?: number;
  configmap_name?: string;
  label_selector?: string;
  already_adopted?: boolean;
  adopted_cluster_id?: number;
  adopted_cluster_name?: string;
}

interface ErrorGroupListData {
  total?: number;
  items?: Array<{
    id?: number;
    cluster_id?: number;
    occurrence_count?: number;
    fingerprint?: string;
    sample_message?: string;
  }>;
}

interface DiagnosticTaskData {
  id: number;
  status?: string;
  failure_reason?: string;
}

interface DiagnosticStepData {
  code?: string;
  status?: string;
  message?: string;
}

interface DiagnosticArtifactData {
  name?: string;
  path?: string;
  size?: number;
  size_bytes?: number;
  media_type?: string;
}

interface DiagnosticArtifactListData {
  items?: DiagnosticArtifactData[];
  total?: number;
}

interface K8sAppRunSummary {
  cluster_id?: number;
  application_id?: string;
  namespace?: string;
  parent_cluster_id?: number;
  source_job_instance_id?: number;
  status?: string;
  k8s_state?: string;
}

interface CleanupEphemeralData {
  deleted_count?: number;
  skipped_count?: number;
  deleted_ids?: number[];
  warnings?: string[];
}

async function runKubectl(args: string[], stdinText?: string): Promise<string> {
  const env = {...process.env};
  if (kubeconfigPath) {
    env.KUBECONFIG = kubeconfigPath;
  }
  if (stdinText !== undefined) {
    return new Promise<string>((resolve, reject) => {
      const child = execFile(
        'kubectl',
        args,
        {env, maxBuffer: 10 * 1024 * 1024},
        (error, stdout, stderr) => {
          if (error) {
            reject(
              new Error(
                `kubectl ${args.join(' ')} failed: ${stderr.trim() || error.message}`,
              ),
            );
            return;
          }
          resolve(stdout);
        },
      );
      child.stdin?.end(stdinText);
    });
  }
  try {
    const {stdout} = await execFileAsync('kubectl', args, {
      env,
      maxBuffer: 10 * 1024 * 1024,
    });
    return stdout;
  } catch (error) {
    const err = error as {stderr?: string; message?: string};
    throw new Error(
      `kubectl ${args.join(' ')} failed: ${(err.stderr ?? '').trim() || err.message || String(error)}`,
    );
  }
}

async function ensureNamespace(namespace: string): Promise<void> {
  const manifest = [
    'apiVersion: v1',
    'kind: Namespace',
    'metadata:',
    `  name: ${namespace}`,
  ].join('\n');
  await runKubectl(['apply', '-f', '-'], manifest);
}

async function deleteNamespaceBestEffort(namespace: string): Promise<void> {
  await runKubectl([
    'delete',
    'namespace',
    namespace,
    '--ignore-not-found=true',
    '--wait=true',
    '--timeout=120s',
  ]).catch(() => undefined);
}

async function waitForClusterPodsReady(
  request: APIRequestContext,
  clusterId: number,
  expectedRoles: string[],
  timeoutMs = 240000,
): Promise<K8sPodSummary[]> {
  const baseURL = getBackendBaseURL();
  let latestPods: K8sPodSummary[] = [];

  await expect
    .poll(
      async () => {
        const resp = await request.get(
          `${baseURL}/api/v1/clusters/${clusterId}/k8s/pods`,
        );
        if (!resp.ok()) {
          return false;
        }
        const payload = (await resp.json()) as APIEnvelope<K8sPodSummary[]>;
        latestPods = payload.data ?? [];
        return expectedRoles.every((role) =>
          latestPods.some(
            (pod) =>
              (pod.role ?? '').toLowerCase() === role.toLowerCase() &&
              pod.ready === true,
          ),
        );
      },
      {timeout: timeoutMs, intervals: [3000, 5000, 5000]},
    )
    .toBe(true);

  return latestPods;
}

async function waitForClusterHealthyStatus(
  request: APIRequestContext,
  clusterId: number,
  timeoutMs = 180000,
): Promise<ClusterStatusData> {
  const baseURL = getBackendBaseURL();
  const state: {latest: ClusterStatusData | null} = {latest: null};

  await expect
    .poll(
      async () => {
        const resp = await request.get(
          `${baseURL}/api/v1/clusters/${clusterId}/status`,
        );
        if (!resp.ok()) {
          return false;
        }
        const payload = (await resp.json()) as APIEnvelope<ClusterStatusData>;
        state.latest = payload.data ?? null;
        return (
          state.latest?.status === 'running' &&
          state.latest?.health_status === 'healthy'
        );
      },
      {timeout: timeoutMs, intervals: [2000, 3000, 5000]},
    )
    .toBe(true);

  if (!state.latest) {
    throw new Error(`cluster ${clusterId} status unavailable after polling`);
  }
  return state.latest;
}

async function waitForClusterWorkersRegistered(
  request: APIRequestContext,
  clusterId: number,
  minWorkers = 1,
  timeoutMs = 120000,
): Promise<void> {
  const baseURL = getBackendBaseURL();
  await expect
    .poll(
      async () => {
        const resp = await request.get(
          `${baseURL}/api/v1/clusters/${clusterId}/webui/overview`,
        );
        if (!resp.ok()) {
          return 0;
        }
        try {
          const payload = (await resp.json()) as {
            workers?: number | string;
          };
          const count = Number(payload?.workers ?? 0);
          return Number.isFinite(count) ? count : 0;
        } catch {
          return 0;
        }
      },
      {timeout: timeoutMs, intervals: [1000, 2000, 3000]},
    )
    .toBeGreaterThanOrEqual(minWorkers);
}

function buildAdoptedHybridManifest(namespace: string, image: string): string {
  return `apiVersion: v1
kind: Namespace
metadata:
  name: ${namespace}
---
apiVersion: v1
kind: ConfigMap
metadata:
  name: adopted-st-config
  namespace: ${namespace}
data:
  seatunnel.yaml: |
    seatunnel:
      engine:
        history-job-expire-minutes: 1440
        backup-count: 1
        queue-type: blockingqueue
        print-execution-info-interval: 60
        print-job-metrics-info-interval: 60
        classloader-cache-mode: true
        slot-service:
          dynamic-slot: true
        http:
          enable-http: true
          port: 8080
          enable-dynamic-port: false
          port-range: 100
        checkpoint:
          interval: 300000
          timeout: 10000
          storage:
            type: hdfs
            max-retained: 3
            plugin-config:
              namespace: /tmp/seatunnel/checkpoint_snapshot/
              storage.type: hdfs
              fs.defaultFS: file:///tmp/
        telemetry:
          metric:
            enabled: true
  hazelcast.yaml: |
    hazelcast:
      cluster-name: adopted-st
      network:
        rest-api:
          enabled: false
        join:
          multicast:
            enabled: false
          tcp-ip:
            enabled: true
            member-list:
              - 127.0.0.1
        port:
          auto-increment: false
          port: 5801
      properties:
        hazelcast.logging.type: log4j2
  hazelcast-client.yaml: |
    hazelcast-client:
      cluster-name: adopted-st
      properties:
        hazelcast.logging.type: log4j2
      network:
        cluster-members:
          - adopted-st-master.${namespace}.svc.cluster.local:5801
  jvm_options: |
    -Xms256m
    -Xmx512m
    -XX:MaxMetaspaceSize=128m
    -XX:+UseG1GC
  log4j2.properties: |
    monitorInterval = 60
    rootLogger.level = INFO
    logger.zeta.name=org.apache.seatunnel.engine
    logger.zeta.level=INFO
    logger.jetty.name=org.eclipse.jetty
    logger.jetty.level=WARN
    logger.hazelcast.name=com.hazelcast
    logger.hazelcast.level=INFO
    appender.console.type = Console
    appender.console.name = LogToConsole
    appender.console.layout.type = PatternLayout
    appender.console.layout.pattern = %d{yyyy-MM-dd HH:mm:ss,SSS} %-5p [%-30c{1}] [%t] - %m%n
    rootLogger.appenderRef.stdout.ref = LogToConsole
---
apiVersion: v1
kind: Service
metadata:
  name: adopted-st-master
  namespace: ${namespace}
  labels:
    app.kubernetes.io/name: seatunnel
    app.kubernetes.io/instance: adopted-st
spec:
  type: NodePort
  selector:
    app.kubernetes.io/instance: adopted-st
  ports:
    - name: http
      port: 8080
      targetPort: 8080
    - name: hazelcast
      port: 5801
      targetPort: 5801
---
apiVersion: apps/v1
kind: StatefulSet
metadata:
  name: adopted-st-hybrid
  namespace: ${namespace}
  labels:
    app.kubernetes.io/name: seatunnel
    app.kubernetes.io/instance: adopted-st
    app.kubernetes.io/component: hybrid
spec:
  serviceName: adopted-st-master
  replicas: 1
  selector:
    matchLabels:
      app.kubernetes.io/instance: adopted-st
      app.kubernetes.io/component: hybrid
  template:
    metadata:
      labels:
        app.kubernetes.io/name: seatunnel
        app.kubernetes.io/instance: adopted-st
        app.kubernetes.io/component: hybrid
    spec:
      containers:
        - name: seatunnel
          image: ${image}
          imagePullPolicy: IfNotPresent
          command:
            - /opt/seatunnel/bin/seatunnel-cluster.sh
          ports:
            - name: http
              containerPort: 8080
            - name: hazelcast-port
              containerPort: 5801
          resources:
            requests:
              memory: 512Mi
            limits:
              memory: 768Mi
          readinessProbe:
            httpGet:
              path: /overview
              port: 8080
            initialDelaySeconds: 10
            periodSeconds: 5
            timeoutSeconds: 5
            failureThreshold: 12
          volumeMounts:
            - name: cfg
              mountPath: /opt/seatunnel/config/seatunnel.yaml
              subPath: seatunnel.yaml
            - name: cfg
              mountPath: /opt/seatunnel/config/hazelcast.yaml
              subPath: hazelcast.yaml
            - name: cfg
              mountPath: /opt/seatunnel/config/hazelcast-client.yaml
              subPath: hazelcast-client.yaml
            - name: cfg
              mountPath: /opt/seatunnel/config/jvm_options
              subPath: jvm_options
            - name: cfg
              mountPath: /opt/seatunnel/config/log4j2.properties
              subPath: log4j2.properties
      volumes:
        - name: cfg
          configMap:
            name: adopted-st-config
`;
}

function buildAppRunnerManifest(namespace: string): string {
  return `apiVersion: v1
kind: Namespace
metadata:
  name: ${namespace}
---
apiVersion: v1
kind: ServiceAccount
metadata:
  name: seatunnel-application
  namespace: ${namespace}
---
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata:
  name: seatunnel-application-runner
  namespace: ${namespace}
rules:
  - apiGroups: [""]
    resources: ["pods"]
    verbs: ["get", "list", "watch", "create", "delete", "deletecollection"]
  - apiGroups: ["batch"]
    resources: ["jobs"]
    verbs: ["get"]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata:
  name: seatunnel-application-runner
  namespace: ${namespace}
subjects:
  - kind: ServiceAccount
    name: seatunnel-application
    namespace: ${namespace}
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: Role
  name: seatunnel-application-runner
---
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: st-apps-checkpoints
  namespace: ${namespace}
spec:
  accessModes:
    - ReadWriteOnce
  resources:
    requests:
      storage: 1Gi
`;
}

function patchSeatunnelYamlInterval(
  yamlText: string,
  newInterval: number,
): string {
  if (/print-execution-info-interval:\s*\d+/.test(yamlText)) {
    return yamlText.replace(
      /print-execution-info-interval:\s*\d+/,
      `print-execution-info-interval: ${newInterval}`,
    );
  }
  return yamlText.replace(
    /engine:\n/,
    `engine:\n    print-execution-info-interval: ${newInterval}\n`,
  );
}

function patchAppSeatunnelCheckpointYaml(yamlText: string): string {
  let updated = patchSeatunnelYamlInterval(yamlText, 30);
  if (/namespace:\s*\S+/.test(updated)) {
    updated = updated.replace(
      /namespace:\s*\S+/,
      'namespace: /opt/seatunnel/checkpoints/',
    );
  }
  if (/fs\.defaultFS:\s*\S+/.test(updated)) {
    updated = updated.replace(/fs\.defaultFS:\s*\S+/, 'fs.defaultFS: file:///');
  }
  return updated;
}

test.describe.serial('Kubernetes Real SeaTunnel Engine E2E', () => {
  test.setTimeout(25 * 60 * 1000);

  let hostId = 0;

  test.beforeAll(() => {
    expect(
      kubeconfigPath.trim().length,
      'E2E_K8S_KUBECONFIG_PATH must be set by run-real-k8s-engine.sh',
    ).toBeGreaterThan(0);
  });

  test('Stage 1: st-deployed 1M+1W session lifecycle, metrics, logs, configmap, image rollout and uninstall', async ({
    page,
  }) => {
    const request = page.context().request;
    const baseURL = getBackendBaseURL();
    const kubeconfigContent = await fs.readFile(kubeconfigPath, 'utf8');

    await ensureNamespace(deployedNamespace);

    const createHostResp = await request.post(`${baseURL}/api/v1/hosts`, {
      data: {
        name: `e2e-kind-host-${Date.now()}`,
        host_type: 'kubernetes',
        description: 'Kind cluster registered by k8s-engine-real E2E',
        k8s_auth_mode: 'kubeconfig',
        k8s_access_mode: 'external',
        k8s_namespace: deployedNamespace,
        k8s_kubeconfig: kubeconfigContent,
      },
    });
    const hostInfo = await readEnvelope<HostInfoData>(
      createHostResp,
      'create k8s host',
    );
    expect(hostInfo.id).toBeGreaterThan(0);
    hostId = hostInfo.id;

    const testConnResp = await request.post(
      `${baseURL}/api/v1/hosts/${hostId}/test-connection`,
    );
    const connResult = await readEnvelope<HostTestConnectionData>(
      testConnResp,
      'test k8s host connection and RBAC',
    );
    expect(connResult.connected).toBe(true);
    expect((connResult.server_version ?? '').trim().length).toBeGreaterThan(0);
    expect((connResult.rbac ?? []).length).toBeGreaterThan(0);
    expect(connResult.permission_mode).not.toBe('none');

    const clusterCode = 'e2edeploy';
    const createClusterResp = await request.post(
      `${baseURL}/api/v1/clusters/kubernetes`,
      {
        data: {
          name: `e2e-k8s-deployed-${Date.now()}`,
          cluster_code: clusterCode,
          version: engineVersion,
          host_id: hostId,
          management_source: 'stx_deployed',
          deployment_mode: 'separated',
          namespace: deployedNamespace,
          access_mode: 'external',
          image: primaryImage,
          image_pull_policy: 'IfNotPresent',
          master_replicas: 1,
          worker_replicas: 1,
          master_http_port: 8080,
          hazelcast_port: 5801,
          metrics_port: 8080,
          metrics_path: '/metrics',
          master_memory: '768Mi',
          worker_memory: '768Mi',
          jvm: {
            xms: '256m',
            xmx: '512m',
            master_heap_mb: 512,
            worker_heap_mb: 512,
          },
          java_proxy_mode: 'managed',
          java_proxy_jvm_opts: '-Xms64m -Xmx256m',
        },
      },
    );
    const created = await readEnvelope<CreateK8sClusterResult>(
      createClusterResp,
      'deploy 1M+1W k8s session cluster',
    );
    const cluster = created.cluster;
    expect(cluster?.id).toBeTruthy();
    expect(isK8sSessionInfra(cluster?.infra_type)).toBe(true);
    const clusterId = Number(cluster?.id);

    const clusterCtx: ClusterFixtureContext = {
      clusterId,
      infraType: 'kubernetes_session',
      engineVersion,
      clusterName: cluster?.name,
      clusterCode,
      namespace: deployedNamespace,
      hostId,
    };

    const pods = await waitForClusterPodsReady(
      request,
      clusterId,
      ['master', 'worker'],
      300000,
    );
    const masterPod = pods.find(
      (pod) => (pod.role ?? '').toLowerCase() === 'master',
    );
    expect(masterPod?.name).toBeTruthy();

    await waitForClusterHealthyStatus(request, clusterId, 180000);
    await waitForClusterWorkersRegistered(request, clusterId, 1, 120000);
    await waitForClusterJavaProxyHealthy(request, clusterCtx, 240000);

    await assertReadOnlyInstalledPlugins(request, clusterCtx);
    await assertPluginDiscoveryAndOptionRules(
      request,
      clusterCtx,
      'FakeSource',
      'source',
    );
    await assertRuntimeStorageProbe(request, clusterCtx);

    const batchResult = await runFakeToConsoleBatchJob(request, clusterCtx, {
      name: `stage1-batch-${Date.now()}`,
      rowNum: 10,
      timeoutMs: 240000,
    });
    await assertSyncJobLogsAndDownload(request, batchResult.job.id);

    const streamTask = await createAndPublishSyncTask(request, clusterCtx, {
      name: `stage1-stream-${Date.now()}`,
      content: buildFakeToConsoleStreamingHocon({
        jobName: 'stage1-k8s-streaming',
        rowNum: 2000,
        checkpointIntervalMs: 5000,
      }),
    });
    const submittedStream = await submitSyncTaskJob(request, streamTask.taskId);
    const runningStream = await waitForSyncJobState(
      request,
      submittedStream.id,
      (job) => isRunningJobStatus(job.status) || isTerminalJobStatus(job.status),
      180000,
    );
    expect(
      isRunningJobStatus(runningStream.status),
      `expected stage1 streaming job running, got ${runningStream.status}: ${runningStream.error_message ?? ''}`,
    ).toBe(true);

    await expect
      .poll(
        async () => {
          const resp = await request.get(
            `${baseURL}/api/v1/monitoring/integration/status`,
          );
          if (!resp.ok()) {
            return false;
          }
          const payload =
            (await resp.json()) as APIEnvelope<MonitoringIntegrationData>;
          const metricsComp = (payload.data?.components ?? []).find(
            (item) => item.name === 'seatunnel_metrics',
          );
          return Boolean(
            (metricsComp?.targets ?? []).some(
              (target) =>
                target.cluster_id === clusterId && target.state === 'up',
            ),
          );
        },
        {timeout: 60000, intervals: [2000, 3000, 5000]},
      )
      .toBe(true);

    const webuiEndpointsResp = await request.get(
      `${baseURL}/api/v1/clusters/${clusterId}/webui-endpoints`,
    );
    const webuiEndpoints = await readEnvelope<WebUIEndpointsData>(
      webuiEndpointsResp,
      'get webui endpoints',
    );
    expect(webuiEndpoints.available).toBe(true);
    expect(webuiEndpoints.proxy_base_url).toContain(
      `/api/v1/clusters/${clusterId}/webui/`,
    );

    const webuiOverviewResp = await request.get(
      `${baseURL}/api/v1/clusters/${clusterId}/webui/overview`,
    );
    await assertOkResponse(webuiOverviewResp, 'proxy webui /overview');
    const overviewText = await webuiOverviewResp.text();
    expect(overviewText.trim().length).toBeGreaterThan(0);

    const webuiMetricsResp = await request.get(
      `${baseURL}/api/v1/clusters/${clusterId}/webui/metrics`,
    );
    await assertOkResponse(webuiMetricsResp, 'proxy webui /metrics');
    const metricsText = await webuiMetricsResp.text();
    expect(metricsText.trim().length).toBeGreaterThan(0);

    await assertK8sPodLogsHeadTailAndDownload(
      request,
      clusterId,
      masterPod!.name,
      50,
    );

    await cancelSyncJob(request, submittedStream.id, false);
    await waitForSyncJobState(
      request,
      submittedStream.id,
      (job) => isTerminalJobStatus(job.status),
      120000,
    );

    const cmResp = await request.get(
      `${baseURL}/api/v1/clusters/${clusterId}/k8s/configmap`,
    );
    const cmData = await readEnvelope<Record<string, string>>(
      cmResp,
      'read cluster k8s configmap',
    );
    const currentSeatunnelYaml = cmData['seatunnel.yaml'] ?? '';
    expect(currentSeatunnelYaml.trim().length).toBeGreaterThan(0);
    const updatedSeatunnelYaml = patchSeatunnelYamlInterval(
      currentSeatunnelYaml,
      30,
    );

    const updateCmResp = await request.put(
      `${baseURL}/api/v1/clusters/${clusterId}/k8s/configmap/seatunnel.yaml`,
      {
        data: {
          content: updatedSeatunnelYaml,
          restart: false,
        },
      },
    );
    await readEnvelope<{success?: boolean}>(
      updateCmResp,
      'update seatunnel.yaml configmap',
    );

    const k8sConfigMapName =
      ((cluster?.config?.kubernetes as Record<string, unknown> | undefined)
        ?.configmap_name as string | undefined) ?? `${clusterCode}-configs`;
    const liveConfigYaml = await runKubectl([
      'get',
      'configmap',
      k8sConfigMapName,
      '-n',
      deployedNamespace,
      '-o',
      'jsonpath={.data.seatunnel\\.yaml}',
    ]);
    expect(liveConfigYaml).toContain('print-execution-info-interval: 30');

    const upgradeResp = await request.post(
      `${baseURL}/api/v1/clusters/${clusterId}/k8s/upgrade-image`,
      {
        data: {
          image: rolloutImage,
          target_version: engineVersion,
        },
      },
    );
    await readEnvelope<{success?: boolean}>(
      upgradeResp,
      'upgrade k8s cluster image',
    );

    await expect
      .poll(
        async () => {
          const out = await runKubectl([
            'get',
            'pods',
            '-n',
            deployedNamespace,
            '-o',
            'json',
          ]);
          const parsed = JSON.parse(out) as {
            items?: Array<{
              metadata?: {name?: string};
              spec?: {containers?: Array<{image?: string}>};
              status?: {
                conditions?: Array<{type?: string; status?: string}>;
              };
            }>;
          };
          const items = parsed.items ?? [];
          if (items.length < 2) {
            return false;
          }
          return items.every((pod) => {
            const images = (pod.spec?.containers ?? []).map((c) => c.image);
            const isReady = (pod.status?.conditions ?? []).some(
              (cond) => cond.type === 'Ready' && cond.status === 'True',
            );
            return isReady && images.every((img) => img === rolloutImage);
          });
        },
        {timeout: 300000, intervals: [4000, 5000, 6000]},
      )
      .toBe(true);

    await waitForClusterJavaProxyHealthy(request, clusterCtx, 180000);

    await deleteClusterWithConfirmation(request, clusterId, {
      forceDelete: true,
    });

    await expect
      .poll(
        async () => {
          const remaining = await runKubectl([
            'get',
            'sts,svc,deploy',
            '-n',
            deployedNamespace,
            '-l',
            `stx.seatunnel.apache.org/cluster-code=${clusterCode}`,
            '-o',
            'name',
          ]);
          return remaining.trim();
        },
        {timeout: 120000, intervals: [2000, 3000, 5000]},
      )
      .toBe('');

    await deleteNamespaceBestEffort(deployedNamespace);
  });

  test('Stage 2: st-adopted discover, adopt, error collector, diagnostics and unbind without deleting user workload', async ({
    page,
  }) => {
    expect(hostId, 'Stage 1 must register K8s host first').toBeGreaterThan(0);

    const request = page.context().request;
    const baseURL = getBackendBaseURL();

    await runKubectl(
      ['apply', '-f', '-'],
      buildAdoptedHybridManifest(adoptedNamespace, primaryImage),
    );
    await runKubectl([
      'rollout',
      'status',
      'statefulset/adopted-st-hybrid',
      '-n',
      adoptedNamespace,
      '--timeout=240s',
    ]);

    const discoverBeforeResp = await request.get(
      `${baseURL}/api/v1/hosts/${hostId}/k8s/discover`,
      {params: {namespace: adoptedNamespace}},
    );
    const discoveredBefore = await readEnvelope<DiscoveredK8sCluster[]>(
      discoverBeforeResp,
      'discover adoptable clusters before adopt',
    );
    const targetCandidate = discoveredBefore.find(
      (item) =>
        item.hybrid_workload_name === 'adopted-st-hybrid' ||
        item.hybrid?.name === 'adopted-st-hybrid',
    );
    expect(
      targetCandidate,
      `expected adopted-st-hybrid in discover response: ${JSON.stringify(discoveredBefore)}`,
    ).toBeTruthy();
    expect(targetCandidate?.already_adopted).toBe(false);
    expect(targetCandidate?.master_node_port).toBeGreaterThan(0);

    const adoptClusterCode = 'e2eadopt';
    const adoptResp = await request.post(
      `${baseURL}/api/v1/clusters/kubernetes`,
      {
        data: {
          name: `e2e-k8s-adopted-${Date.now()}`,
          cluster_code: adoptClusterCode,
          version: engineVersion,
          host_id: hostId,
          management_source: 'adopted',
          deployment_mode: 'hybrid',
          namespace: adoptedNamespace,
          access_mode: 'external',
          image: primaryImage,
          image_pull_policy: 'IfNotPresent',
          hybrid_workload_name: 'adopted-st-hybrid',
          hybrid_replicas: 1,
          master_service_name:
            targetCandidate?.master_service_name ?? 'adopted-st-master',
          master_http_port: 8080,
          master_node_port: targetCandidate?.master_node_port ?? 0,
          hazelcast_port: 5801,
          configmap_name:
            targetCandidate?.configmap_name ?? 'adopted-st-config',
          label_selector:
            targetCandidate?.label_selector ??
            'app.kubernetes.io/instance=adopted-st',
          java_proxy_mode: 'managed',
          java_proxy_jvm_opts: '-Xms64m -Xmx256m',
        },
      },
    );
    const adoptedResult = await readEnvelope<CreateK8sClusterResult>(
      adoptResp,
      'adopt hybrid k8s cluster',
    );
    const adoptedCluster = adoptedResult.cluster;
    expect(adoptedCluster?.id).toBeTruthy();
    expect(isK8sSessionInfra(adoptedCluster?.infra_type)).toBe(true);
    const adoptedClusterId = Number(adoptedCluster?.id);

    const adoptedCtx: ClusterFixtureContext = {
      clusterId: adoptedClusterId,
      infraType: 'kubernetes_session',
      engineVersion,
      clusterName: adoptedCluster?.name,
      clusterCode: adoptClusterCode,
      namespace: adoptedNamespace,
      hostId,
    };

    const discoverAfterResp = await request.get(
      `${baseURL}/api/v1/hosts/${hostId}/k8s/discover`,
      {params: {namespace: adoptedNamespace}},
    );
    const discoveredAfter = await readEnvelope<DiscoveredK8sCluster[]>(
      discoverAfterResp,
      'discover adoptable clusters after adopt',
    );
    const adoptedCandidate = discoveredAfter.find(
      (item) =>
        item.hybrid_workload_name === 'adopted-st-hybrid' ||
        item.hybrid?.name === 'adopted-st-hybrid',
    );
    expect(adoptedCandidate?.already_adopted).toBe(true);
    expect(adoptedCandidate?.adopted_cluster_id).toBe(adoptedClusterId);

    await waitForClusterJavaProxyHealthy(request, adoptedCtx, 240000);

    const sinkListResp = await request.post(
      `${baseURL}/api/v1/sync/plugins/list`,
      {
        data: {
          cluster_id: adoptedClusterId,
          plugin_type: 'sink',
        },
      },
    );
    const sinkList = await readEnvelope<SyncPluginFactoryListData>(
      sinkListResp,
      'list sink plugins on adopted cluster',
    );
    const hasAssertSink = (sinkList.plugins ?? []).some(
      (item) => item.factory_identifier.toLowerCase() === 'assert',
    );

    const failingTask = await createAndPublishSyncTask(request, adoptedCtx, {
      name: `stage2-error-trigger-${Date.now()}`,
      content: buildFailingEngineErrorHocon({
        useAssertSink: hasAssertSink,
        jobName: 'stage2-error-probe',
      }),
      skipConnectionTest: true,
    });
    const failingJob = await submitSyncTaskJob(request, failingTask.taskId);
    const failedOutcome = await waitForSyncJobState(
      request,
      failingJob.id,
      (job) => isTerminalJobStatus(job.status),
      180000,
    );
    expect(normalizeJobStatus(failedOutcome.status)).toBe('failed');

    await expect
      .poll(
        async () => {
          const errResp = await request.get(
            `${baseURL}/api/v1/diagnostics/errors/groups`,
            {
              params: {
                cluster_id: String(adoptedClusterId),
                page: '1',
                page_size: '20',
              },
            },
          );
          if (!errResp.ok()) {
            return 0;
          }
          const payload =
            (await errResp.json()) as APIEnvelope<ErrorGroupListData>;
          return (payload.data?.items ?? []).length;
        },
        {timeout: 90000, intervals: [3000, 5000, 5000]},
      )
      .toBeGreaterThan(0);

    const diagCreateResp = await sendConfirmedRequest(
      request,
      'POST',
      `${baseURL}/api/v1/diagnostics/tasks`,
      {
        data: {
          cluster_id: adoptedClusterId,
          trigger_source: 'manual',
          node_scope: 'all',
          options: {
            include_thread_dump: true,
            include_jvm_dump: false,
          },
          lookback_minutes: 30,
          auto_start: true,
        },
        label: 'create diagnostic task on adopted k8s cluster',
      },
    );
    const diagTask = await readEnvelope<DiagnosticTaskData>(
      diagCreateResp,
      'create diagnostic task on adopted k8s cluster',
    );
    expect(diagTask.id).toBeGreaterThan(0);

    await expect
      .poll(
        async () => {
          const resp = await request.get(
            `${baseURL}/api/v1/diagnostics/tasks/${diagTask.id}`,
          );
          if (!resp.ok()) {
            return '';
          }
          const payload =
            (await resp.json()) as APIEnvelope<DiagnosticTaskData>;
          const st = (payload.data?.status ?? '').toLowerCase();
          return st === 'succeeded' || st === 'failed' || st === 'cancelled'
            ? st
            : '';
        },
        {timeout: 180000, intervals: [2000, 3000, 5000]},
      )
      .toBe('succeeded');

    const stepsResp = await request.get(
      `${baseURL}/api/v1/diagnostics/tasks/${diagTask.id}/steps`,
    );
    const diagSteps = await readEnvelope<DiagnosticStepData[]>(
      stepsResp,
      'list diagnostic task steps',
    );
    const stepByCode = new Map<string, DiagnosticStepData>();
    for (const step of diagSteps) {
      if (step.code) {
        stepByCode.set(step.code, step);
      }
    }
    expect(stepByCode.get('COLLECT_CONFIG_SNAPSHOT')?.status).toBe('succeeded');
    expect(stepByCode.get('COLLECT_LOG_SAMPLE')?.status).toBe('succeeded');
    expect(stepByCode.get('COLLECT_ERROR_CONTEXT')?.status).toBe('succeeded');
    expect(stepByCode.get('COLLECT_THREAD_DUMP')?.status).toBe('skipped');

    const artifactsResp = await request.get(
      `${baseURL}/api/v1/diagnostics/tasks/${diagTask.id}/artifacts`,
    );
    const artifactsData = await readEnvelope<DiagnosticArtifactListData>(
      artifactsResp,
      'list diagnostic task artifacts',
    );
    const artifacts = artifactsData.items ?? [];
    const artifactPaths = artifacts.map((art) => art.path ?? '');
    expect(artifactPaths).toContain('config-snapshot.json');
    expect(artifactPaths).toContain('error-context.json');
    expect(artifactPaths).toContain('index.html');
    expect(artifactPaths.some((p) => p.startsWith('logs/'))).toBe(true);

    await deleteClusterWithConfirmation(request, adoptedClusterId, {
      forceDelete: false,
    });

    const survivingReplicas = await runKubectl([
      'get',
      'statefulset',
      'adopted-st-hybrid',
      '-n',
      adoptedNamespace,
      '-o',
      'jsonpath={.status.readyReplicas}',
    ]);
    expect(survivingReplicas.trim()).toBe('1');

    await expect
      .poll(
        async () => {
          const proxyDeploys = await runKubectl([
            'get',
            'deploy',
            '-n',
            adoptedNamespace,
            '-l',
            'app.kubernetes.io/component=stx-java-proxy',
            '-o',
            'name',
          ]);
          return proxyDeploys.trim();
        },
        {timeout: 90000, intervals: [2000, 3000, 5000]},
      )
      .toBe('');

    await deleteNamespaceBestEffort(adoptedNamespace);
  });

  test('Stage 3: st-apps template stx_managed config, ephemeral isolation, savepoint restore and cleanup', async ({
    page,
  }) => {
    expect(hostId, 'Stage 1 must register K8s host first').toBeGreaterThan(0);

    const request = page.context().request;
    const baseURL = getBackendBaseURL();

    await runKubectl(['apply', '-f', '-'], buildAppRunnerManifest(appsNamespace));

    const precheckResp = await request.post(
      `${baseURL}/api/v1/clusters/k8s/application-precheck`,
      {
        data: {
          host_id: hostId,
          name: 'e2e-k8s-app-tpl',
          namespace: appsNamespace,
          image: primaryImage,
          service_account: 'seatunnel-application',
          checkpoint_pvc: 'st-apps-checkpoints',
          expose_master_node_port: true,
          config_source: {mode: 'stx_managed'},
        },
      },
    );
    await assertOkResponse(precheckResp, 'application template precheck');

    const tplCode = 'e2eapptpl';
    const createTplResp = await request.post(
      `${baseURL}/api/v1/clusters/kubernetes/application-templates`,
      {
        data: {
          name: `e2e-k8s-app-tpl-${Date.now()}`,
          cluster_code: tplCode,
          version: engineVersion,
          host_id: hostId,
          namespace: appsNamespace,
          access_mode: 'external',
          image: primaryImage,
          image_pull_policy: 'IfNotPresent',
          service_account: 'seatunnel-application',
          checkpoint_pvc: 'st-apps-checkpoints',
          master_memory_mb: 768,
          master_cpu_cores: 1,
          worker_count: 1,
          worker_memory_mb: 768,
          worker_cpu_cores: 1,
          worker_slots: 2,
          enable_hazelcast_rest_v1: true,
          expose_master_node_port: true,
          config_source: {mode: 'stx_managed'},
          java_proxy_mode: 'managed',
          java_proxy_jvm_opts: '-Xms64m -Xmx256m',
        },
      },
    );
    const createdTpl = await readEnvelope<CreateK8sClusterResult>(
      createTplResp,
      'create k8s application template',
    );
    const templateCluster = createdTpl.cluster;
    expect(templateCluster?.id).toBeTruthy();
    expect(isK8sAppTemplateInfra(templateCluster?.infra_type)).toBe(true);
    const templateId = Number(templateCluster?.id);

    const tplCtx: ClusterFixtureContext = {
      clusterId: templateId,
      infraType: 'kubernetes_application_template',
      engineVersion,
      clusterName: templateCluster?.name,
      clusterCode: tplCode,
      namespace: appsNamespace,
      hostId,
    };

    await waitForClusterJavaProxyHealthy(request, tplCtx, 240000);

    const defaultsResp = await request.get(
      `${baseURL}/api/v1/clusters/${templateId}/k8s/config-defaults`,
    );
    const defaultsData = await readEnvelope<{files?: Record<string, string>}>(
      defaultsResp,
      'fetch app template default configs',
    );
    const defaultSeatunnelYaml = defaultsData.files?.['seatunnel.yaml'] ?? '';
    expect(defaultSeatunnelYaml.trim().length).toBeGreaterThan(0);

    const customizedAppYaml = patchAppSeatunnelCheckpointYaml(
      defaultSeatunnelYaml,
    );
    const putAppCmResp = await request.put(
      `${baseURL}/api/v1/clusters/${templateId}/k8s/configmap/seatunnel.yaml`,
      {
        data: {
          content: customizedAppYaml,
          restart: false,
        },
      },
    );
    await readEnvelope<{success?: boolean}>(
      putAppCmResp,
      'write stx_managed seatunnel.yaml for app template',
    );

    const managedCmYaml = await runKubectl([
      'get',
      'configmap',
      `stx-app-cfg-${tplCode}`,
      '-n',
      appsNamespace,
      '-o',
      'jsonpath={.data.seatunnel\\.yaml}',
    ]);
    expect(managedCmYaml).toContain('print-execution-info-interval: 30');
    expect(managedCmYaml).toContain('/opt/seatunnel/checkpoints/');

    const appBatch = await runFakeToConsoleBatchJob(request, tplCtx, {
      name: `stage3-app-batch-${Date.now()}`,
      rowNum: 10,
      timeoutMs: 300000,
    });
    await assertSyncJobLogsAndDownload(request, appBatch.job.id, {
      role: 'master',
    });

    const batchEventsResp = await request.get(
      `${baseURL}/api/v1/sync/jobs/${appBatch.job.id}/k8s-events`,
    );
    const batchEvents = await readEnvelope<K8sEventsData>(
      batchEventsResp,
      'get k8s events for app batch job',
    );
    expect((batchEvents.application_id ?? '').trim().length).toBeGreaterThan(0);
    expect(Array.isArray(batchEvents.events)).toBe(true);

    const appStreamTask = await createAndPublishSyncTask(request, tplCtx, {
      name: `stage3-app-stream-${Date.now()}`,
      content: buildFakeToConsoleStreamingHocon({
        jobName: 'stage3-k8s-app-streaming',
        rowNum: 2000,
        checkpointIntervalMs: 5000,
      }),
    });
    const appStreamSubmitted = await submitSyncTaskJob(
      request,
      appStreamTask.taskId,
    );
    const appStreamRunning = await waitForSyncJobState(
      request,
      appStreamSubmitted.id,
      (job) =>
        (isRunningJobStatus(job.status) &&
          Boolean((job.engine_job_id ?? '').trim())) ||
        isTerminalJobStatus(job.status),
      300000,
    );
    expect(
      isRunningJobStatus(appStreamRunning.status),
      `expected app streaming job running, got ${appStreamRunning.status}: ${appStreamRunning.error_message ?? ''}`,
    ).toBe(true);

    const ephemeralClusterId = Number(
      appStreamRunning.submit_spec?.ephemeral_cluster_id ?? 0,
    );
    expect(ephemeralClusterId).toBeGreaterThan(0);

    const persistentListResp = await request.get(`${baseURL}/api/v1/clusters`, {
      params: {current: '1', size: '100'},
    });
    const persistentList = await readEnvelope<ClusterListData>(
      persistentListResp,
      'list persistent clusters',
    );
    const persistentClusters = persistentList.clusters ?? [];
    expect(persistentClusters.some((c) => c.id === templateId)).toBe(true);
    expect(persistentClusters.some((c) => c.id === ephemeralClusterId)).toBe(
      false,
    );

    const appInstancesListResp = await request.get(
      `${baseURL}/api/v1/clusters`,
      {
        params: {current: '1', size: '100', scope: 'app_instances'},
      },
    );
    const appInstancesList = await readEnvelope<ClusterListData>(
      appInstancesListResp,
      'list app_instances clusters',
    );
    const ephemeralRecord = (appInstancesList.clusters ?? []).find(
      (c) => c.id === ephemeralClusterId,
    );
    expect(ephemeralRecord).toBeTruthy();
    expect(ephemeralRecord?.auto_registered).toBe(true);
    expect(isK8sAppInstanceInfra(ephemeralRecord?.infra_type)).toBe(true);
    expect(isEphemeralAppCluster(ephemeralRecord)).toBe(true);

    const templateRunsResp = await request.get(
      `${baseURL}/api/v1/clusters/${templateId}/k8s/applications`,
    );
    const templateRuns = await readEnvelope<{items?: K8sAppRunSummary[]}>(
      templateRunsResp,
      'list template k8s applications',
    );
    expect(
      (templateRuns.items ?? []).some(
        (run) => run.cluster_id === ephemeralClusterId,
      ),
    ).toBe(true);

    const forbiddenTargetResp = await request.post(
      `${baseURL}/api/v1/sync/tasks`,
      {
        data: {
          parent_id: appStreamTask.folderId,
          node_type: 'file',
          name: `forbidden-ephemeral-target-${Date.now()}`,
          cluster_id: ephemeralClusterId,
          engine_version: engineVersion,
          content_format: 'hocon',
          content: buildFakeToConsoleStreamingHocon({
            jobName: 'forbidden-target',
          }),
        },
      },
    );
    expect(forbiddenTargetResp.status()).toBe(400);

    const persistentPageResp = page.waitForResponse(
      (resp) =>
        resp.url().includes('/api/v1/clusters') &&
        resp.url().includes('scope=persistent') &&
        resp.request().method() === 'GET' &&
        resp.ok(),
    );
    await page.goto('/clusters');
    await persistentPageResp;
    await dismissOnboardingPathChooserIfPresent(page);
    await expect(page.getByTestId('cluster-main-page')).toBeVisible();
    await expect(page.getByTestId(`cluster-row-${templateId}`)).toHaveCount(0);
    await expect(
      page.getByTestId(`cluster-row-${ephemeralClusterId}`),
    ).toHaveCount(0);

    await page.goto('/clusters?scope=app_templates');
    await expect(page.getByTestId(`cluster-row-${templateId}`)).toBeVisible({
      timeout: 20000,
    });
    await expect(
      page.getByTestId(`cluster-row-${ephemeralClusterId}`),
    ).toHaveCount(0);

    await page.goto('/clusters?scope=app_instances');
    await expect(
      page.getByTestId(`cluster-row-${ephemeralClusterId}`),
    ).toBeVisible({timeout: 20000});

    const workbenchClustersRespPromise = page.waitForResponse(
      (resp) =>
        resp.url().includes('/api/v1/clusters') &&
        resp.request().method() === 'GET' &&
        resp.ok(),
    );
    const workbenchTreeRespPromise = page.waitForResponse(
      (resp) =>
        resp.url().includes('/api/v1/sync/tree') &&
        resp.request().method() === 'GET' &&
        resp.ok(),
    );
    await page.goto('/workbench');
    const [workbenchClustersResp] = await Promise.all([
      workbenchClustersRespPromise,
      workbenchTreeRespPromise,
    ]);
    await dismissOnboardingPathChooserIfPresent(page);
    await expect(page.getByTestId('studio-toggle-left-sidebar')).toBeVisible({
      timeout: 20000,
    });
    const workbenchClustersPayload =
      (await workbenchClustersResp.json()) as APIEnvelope<ClusterListData>;
    const workbenchClusters = workbenchClustersPayload.data?.clusters ?? [];
    expect(workbenchClusters.some((c) => c.id === templateId)).toBe(true);
    expect(workbenchClusters.some((c) => c.id === ephemeralClusterId)).toBe(
      false,
    );
    if (ephemeralRecord?.name) {
      await expect(page.getByText(ephemeralRecord.name)).toHaveCount(0);
    }

    const streamEventsResp = await request.get(
      `${baseURL}/api/v1/sync/jobs/${appStreamSubmitted.id}/k8s-events`,
    );
    const streamEvents = await readEnvelope<K8sEventsData>(
      streamEventsResp,
      'get k8s events for app streaming job',
    );
    expect((streamEvents.events ?? []).length).toBeGreaterThan(0);

    const {recoveredJob} = await assertStreamingSavepointAndRecover(
      request,
      tplCtx,
      appStreamSubmitted.id,
      300000,
    );

    await cancelSyncJob(request, recoveredJob.id, false);
    await waitForSyncJobState(
      request,
      recoveredJob.id,
      (job) => isTerminalJobStatus(job.status),
      180000,
    );

    const cleanupResp = await request.post(
      `${baseURL}/api/v1/clusters/k8s/ephemeral/cleanup`,
      {
        data: {
          parent_cluster_id: templateId,
          all: true,
          delete_k8s_jobs: true,
        },
      },
    );
    const cleanupData = await readEnvelope<CleanupEphemeralData>(
      cleanupResp,
      'cleanup terminal ephemeral app clusters',
    );
    expect(cleanupData.deleted_count ?? 0).toBeGreaterThanOrEqual(1);

    const batchHistory = await getSyncJob(request, appBatch.job.id, false);
    expect(batchHistory.id).toBe(appBatch.job.id);
    const streamHistory = await getSyncJob(
      request,
      appStreamSubmitted.id,
      false,
    );
    expect(streamHistory.id).toBe(appStreamSubmitted.id);
    const recoveredHistory = await getSyncJob(request, recoveredJob.id, false);
    expect(recoveredHistory.id).toBe(recoveredJob.id);

    const streamTaskHistory = await listSyncJobs(request, {
      task_id: String(appStreamTask.taskId),
    });
    expect(streamTaskHistory.length).toBeGreaterThanOrEqual(2);

    await deleteClusterWithConfirmation(request, templateId, {
      forceDelete: true,
    });
    await deleteNamespaceBestEffort(appsNamespace);
  });
});
