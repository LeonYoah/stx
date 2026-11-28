# Research: SeaTunnel K8s 双模式源码事实与 STX 架构缺口审计

> 调研日期：2026-11-25
> 调研对象：
> - 本地 SeaTunnel 源码（已更新 `dev` 至 `upstream/dev @ f08c722acb`，并核对最新 Master HTTP 发布设计 `LeonYoah/seatunnel#6`）
> - STX 本地代码库（`internal/apps/{host,cluster,sync,monitoring,config,plugin,diagnostics}`、`internal/seatunnel`、`internal/router`）
> - 云端 Devin Minikube 实测环境（`devin-01566d0d871141b9841e24249d7b6701`，Kubernetes v1.37.0，SeaTunnel 3.1.0）

---

## 1. SeaTunnel 两种 K8s 模式的源码级事实

### 1.1 常驻容器模式（Helm / StatefulSet）

来源：`seatunnel/deploy/kubernetes/seatunnel/`、`docs/zh/getting-started/kubernetes/{helm,separated-cluster-mode,operations}.md`

- **拓扑建议**：默认 Helm Chart 渲染为 `Deployment`，但官方文档明确标注**生产推荐 Master 与 Worker 均使用 `StatefulSet` + Headless Service**（云端 Minikube 实际部署的就是 `statefulset.apps/seatunnel-master` 1/1 + `statefulset.apps/seatunnel-worker` 2/2）。
- **Hazelcast 集群发现**：通过 `hazelcast.network.join.kubernetes.enabled: true` + Headless Service DNS（如 `seatunnel.seatunnel.svc.cluster.local:5801`）。
- **REST API 与指标端口（重要变更！）**：
  - `deploy/kubernetes/seatunnel/conf/hazelcast-master.yaml` 与 `hazelcast-worker.yaml` **默认关闭了 5801 端口的 REST API v1**（`rest-api.enabled: false`），因为 v1 无鉴权且已废弃。
  - Master 的 Jetty HTTP 服务监听 **8080**（`seatunnel.engine.http.enable-http: true, port: 8080`），同时承载 REST API v2（`/submit-job`, `/job-info/:id`, `/stop-job`, `/overview`, `/metrics/realtime/jobs`, Web UI）和 Prometheus 指标（`/metrics` 与 `/openmetrics`）。
  - Helm `values.yaml` 的 Pod 注解也已切到 `prometheus.io/port: "8080"`, `prometheus.io/path: "/metrics"`。
- **优雅退出**：容器 `command` 直接执行 `/opt/seatunnel/bin/seatunnel-cluster.sh`（不套 `/bin/sh -c`）让 JVM 作为 PID 1 接收 SIGTERM；推荐 `terminationGracePeriodSeconds: 120`（需大于 `hazelcast.graceful.shutdown.max.wait`）。

### 1.2 App 模式（STIP-41 Native Zeta Application Mode on Kubernetes）

来源：`seatunnel/seatunnel-resource-managers/kubernetes/`、`seatunnel/seatunnel-engine/seatunnel-engine-common/.../ApplicationSpecification.java`、`docs/zh/getting-started/application/kubernetes/`

- **资源创建原子顺序**（`KubernetesApplicationClusterDescriptor.java` & `ApplicationJobFactory.java`）：
  1. 校验用户引用的运行时 ConfigMap/Secret 存在且包含声明的 key；
  2. 创建 `suspend: true, backoffLimit: 0, completions: 1, parallelism: 1, ttlSecondsAfterFinished` 的 owner `batch/v1 Job`；
  3. 取到 Job UID 后，创建带 `OwnerReference -> Job` 的 **Headless Service**、可选的 **Application Secret**（`0400` 挂载到 `/etc/seatunnel-secrets/application`）及可选的自建 **ConfigMap**；
  4. 依赖资源全部被 API Server 确认后，Patch Job `suspend: false` 启动 Master Pod，提交立刻返回；
  5. Master Pod 通过 Kubernetes API 创建固定数量 `workerCount` 个 Worker Pods（带 `OwnerReference -> Job` 及标签 `seatunnel.apache.org/application-id`、`seatunnel.apache.org/role=worker`，Worker Pod 不挂载 ServiceAccount token）；
  6. Worker 通过 Master Pod IP 以 Hazelcast TCP 加入并注册固定 Slot（总容量 = `workerCount × worker.slots`，Master 不提供 Slot）；
  7. 作业进入终态后，Master 清理 Worker Pods 并以对应退出码退出，形成 Job 的 `Complete` 或 `Failed` condition，保留 `finished-job-retention-seconds` 供排障。
- **配置序列化格式（关键发现）**：
  - `SpecificationEnvDecorator.java` 将 `KubernetesApplicationConfig.write(writer)` 输出做 `Base64(UTF-8)` 写入环境变量 `SEATUNNEL_APPLICATION_SPECIFICATION`（上限 96 KiB）。
  - `KubernetesApplicationConfig.write(writer)` 写入的是**标准 `java.util.Properties` 键值对**（`application.*` 和 `kubernetes.*`），不涉及 Java 二进制序列化！
  - 当设置了 `kubernetes.job-config-file`（例如指向挂载的 Secret 文件 `/etc/seatunnel-secrets/application/job.conf`）时，`write()` 会主动剔除内联 `jobConfig`，彻底避免凭据暴露在 Job Spec 中以及突破 96 KiB 限制。
- **状态判定逻辑**（`KubernetesApplicationClient.java`）：
  - `Job.isFailed()` → `FAILED`
  - `Job.isComplete()` → `SUCCEEDED`
  - `Job.isActive()` 且存在 Running Worker Pod → `RUNNING`，否则 → `DEPLOYING`
  - `404 NotFound`（已取消或 TTL 过期）→ `UNKNOWN`
- **取消与恢复契约**：
  - 官方 `cancel` 删除 owner Job，触发 OwnerReference 级联清理，**不做 Savepoint**；引用的外部 ConfigMap/Secret/Checkpoint PVC 不受影响。
  - **恢复强约束**：`ApplicationSpecification` 构造器强制校验 `restoreJobId != jobId`（`IllegalArgumentException`）。因此 App 模式恢复必须生成全新正整数 `application.job-id`，并将历史作业 ID 填入 `application.restore-job-id`。
- **Master HTTP 发布机制（最新方案：`LeonYoah/seatunnel#6`，替代旧 `apache/seatunnel#13277`）**：
  - **职责彻底解耦**：Master 是否开启 HTTP 及实际绑定端口，**只由 Master Pod 内加载的 `seatunnel.yaml` 决定**（发行包默认 `enable-http: true, port: 8080`；Worker 不提供 HTTP）。**已移除**旧的 `kubernetes.master.enable-http` 与 `kubernetes.master.http-port` 引擎覆盖项，提交端也无需解析 `seatunnel.yaml`（即使来自外部 referenced ConfigMap 也完全成立）。
  - **新配置项 `application.master.http-port`**：位于 `ApplicationSpecification`（整数 `1..65535`，**强制校验不能与 `application.master.port` 默认 `5801` 相同**）。它**只控制 Kubernetes Service 对外发布的 `port`**，绝不修改引擎监听配置；不设置则不发布 HTTP Service 端口。
  - **两阶段 Service 发布（Master 自 Patch）**：
    1. 提交端创建的初始 Headless Service **只包含 Hazelcast 端口（`application.master.port`，默认 `5801`）**，Job Master Pod 也不预先声明 HTTP `containerPort`；
    2. Master 启动且 Jetty 完成绑定后，读取真实绑定监听端口并直接以 `application/json-patch+json` Patch Headless Service（`PATCH /api/v1/namespaces/{ns}/services/{appId}`），追加 `{"name":"http","port":<application.master.http-port>,"targetPort":<boundListenerPort>,"protocol":"TCP"}`（Service `port` 与真实监听 `targetPort` 允许不同，例如 `28080 -> 18080`）；
    3. 若配置了 `application.master.http-port` 但 `seatunnel.yaml` 未开启明文 HTTP，Application 启动直接快速失败。
  - **RBAC 与安全边界（开放讨论点）**：
    - 仅当配置了 `application.master.http-port` 时，**Master ServiceAccount 需要对 `services` 具备 `patch` 权限**（除常规 `pods: create/list/watch/delete/deletecollection`、`jobs: get` 之外）；
    - **⚠️ 待定讨论（Open Discussion）**：让工作负载 Pod（Master）持有 `services: patch` 权限自 Patch Service 在上游社区可能因违背最小权限与职责分离规范而不被接受。但该扩展口子完全可以由**第三方控制面（如 STX）**实现：STX 自身作为控制面已具备 K8s API 权限，既可由 STX 在提交或观察到 Master 启动后按需声明/Patch Service，也可直接复用 `K8sTransport.PodBaseURL`（`pods/http:<masterPod>:<port>/proxy`）直达 Master HTTP 端口，**使 Master Pod ServiceAccount 彻底免除 `services: patch` RBAC**。
    - 注意：即使未设置 `application.master.http-port`，使用发行包默认 `seatunnel.yaml` 时 Master Pod 内 Jetty 仍会监听明文 HTTP，生产环境需结合 `seatunnel.yaml` 鉴权或 NetworkPolicy 管控 Pod IP 直连访问。

---

## 2. STX 现有代码库缺口审计

| 文件位置 | 现状实现 | K8s 接入缺口 / 必须修改点 |
| --- | --- | --- |
| `internal/apps/host/model.go` / `service.go` | 已定义 `HostTypeKubernetes` 及 `K8sAPIURL`/`K8sNamespace`/`K8sKubeconfig`/`K8sToken`/`K8sVersion` | ① 缺少 `in_cluster` 认证模式；② `K8sKubeconfig`/`K8sToken` 明文存储且更新空串会覆盖旧值（违反跨层指南错误九）；③ 缺少真连接测试与 RBAC 预检 |
| `internal/apps/cluster/model.go` | 只有 `DeploymentMode`（`hybrid`/`separated`），隐含全为物理机 | 需正交增加 `InfraType`（`bare_metal` / `kubernetes_session` / `kubernetes_application`）与 `K8sHostID` |
| `internal/apps/cluster/health.go` | `checkMemberAgreement` 与 `checkEngineReadiness` 全部通过 `s.agentSender.SendCommand` | K8s 集群无 Agent，需改为 Pod Ready 判定 + 经 `K8sTransport` 直接探测引擎 `/overview` |
| `internal/apps/cluster/webui_master.go` | `webUIProxyCandidates` 按 `NodeInfo.HostIP:APIPort` 拼接 HTTP 地址直连 | K8s 集群需支持经 `K8sTransport` 代理到各 Master Pod，探测 `/metrics/realtime/jobs` 选出 Active Master |
| `internal/apps/cluster/stx_java_proxy.go` | 由 Agent 在宿主机拉起 `stx-java-proxy` 进程 | K8s 无 Agent，需支持同 Namespace 伴生 Deployment 托管或显式 `java_proxy_url` 配置（及缺失时优雅降级） |
| `internal/apps/sync/engine_client.go` | `DefaultClusterRuntimeResolver.ListEngineEndpoints` 硬检查 `hostObj.AgentID != ""` 和主机心跳 | K8s 集群需分发到 `K8sRuntimeResolver` + 自定义 `http.RoundTripper`（`K8sTransport`） |
| `internal/apps/sync/runtime_support.go` | `GetJobLogs` 走 Agent `sync_job_logs` 读本地文件 | K8s 常驻与 App 模式均改为 K8s `Pods().GetLogs()`（支持按 Pod 切换与增量 cursor；常驻集群支持优先引擎 REST `/logs/:jobId`） |
| `internal/apps/sync/job_reconciler.go` | 仅按 `local` vs `cluster` 分支 | 需增加 `k8s_application` 批量对账分支（按 `cluster_id + namespace` 一次 `ListJobs + ListPods`，再按需拉开启 HTTP 的 Master `/job-info` 并采集 K8s Events） |
| `internal/apps/monitoring/service.go` | `collectManagedMetricsTargets` 硬编码抓取 `HostIP:HazelcastPort (5801)` | SeaTunnel 3.x K8s 默认关闭 5801 v1，需支持按集群配置的 `metrics_port`（默认 8080）与 `metrics_path`（`/metrics`）经 `K8sTransport` 抓取 |
| `internal/apps/monitoring/availability_evaluator.go` | 评估 `agent_offline` / `node_offline` / `master_unavailable` / `worker_insufficient` | K8s 集群必须跳过 `agent_offline`，改为基于 K8s Pod 状态与 API Server 连通性评估 |
| `internal/seatunnel/capabilities.go` | 记录版本能力（动态 slot、JDK 要求等） | 补充 `SupportsK8sApplicationMode`（≥3.1.0）与 Master HTTP 能力判定 |
| `go.mod` | 尚未引入 `k8s.io/client-go` | 需在底座阶段引入 `k8s.io/client-go` 与 `k8s.io/api` / `k8s.io/apimachinery` |

---

## 3. 云端 Minikube 环境基线实测记录

- **集群概况**：Minikube v1.37.0（Docker driver，节点 IP `192.168.49.2`，API Server `https://192.168.49.2:8443`）。
- **已部署常驻集群**（Namespace `seatunnel`，Chart `seatunnel-helm-3.1.0`，镜像 `apache/seatunnel:3.1.0`）：
  - `statefulset.apps/seatunnel-master`（1/1，`seatunnel-master-0`，挂载 `seatunnel-configs` ConfigMap + `seatunnel-data` PVC）
  - `statefulset.apps/seatunnel-worker`（2/2，`seatunnel-worker-0/1`）
  - Services：`seatunnel`（Headless 5801）、`seatunnel-master`（Headless 8080）、`seatunnel-worker`（Headless 5801）
- **配置确认**：`seatunnel-configs` 中 `hazelcast-master.yaml` 与 `hazelcast-worker.yaml` 均为 `rest-api.enabled: false`；`seatunnel.yaml` 为 `http.enable-http: true, port: 8080`，`telemetry.metric.enabled: true`。
- **实测发现与 `apiserver_proxy` 方案验证结论**：
  - **✅ `apiserver_proxy` 实测打通**：重建 `seatunnel-master-0` 后，通过 K8s API Server 原生代理**零 Ingress / 零 NodePort / 零 port-forward** 直接拿到 REST v2 响应：
    - `GET /api/v1/namespaces/seatunnel/pods/http:seatunnel-master-0:8080/proxy/overview` → `200 OK`（`{"projectVersion":"3.1.0","gitCommitAbbrev":"2d3983a",...}`）
    - `GET /api/v1/namespaces/seatunnel/services/http:seatunnel-master:8080/proxy/overview` → `200 OK`
    - `GET /api/v1/namespaces/seatunnel/pods/http:seatunnel-master-0:8080/proxy/system-monitoring-information` → `200 OK`（含堆内存、GC、CPU、isMaster 等监控字段）
    - `GET /api/v1/namespaces/seatunnel/pods/http:seatunnel-master-0:8080/proxy/metrics` & `/openmetrics` → `200 OK`（注意：单节点未完成选主 / 集群未就绪时 `/openmetrics` 返回 `# EOF`，`/metrics/realtime/jobs` 返回 `404`；与 STX 现有 `ErrEngineNotMaster` 和 `node_state` 缺样本检测完全吻合！）
  - **✅ 印证双层健康探活必要性**：云端容器长时间休眠唤醒后，旧 `seatunnel-master-0` Pod 保持 `Pod.Ready == True` 但 JVM 假死（Worker 心跳失败且 8080 无响应，删除时等待 `terminationGracePeriodSeconds` 长时间 `Terminating`）。说明 STX 对 K8s 集群**不能只看 Pod Ready，必须结合 K8s Pod 状态 + 经 `K8sTransport` 探测引擎 `/overview` 双重判定**！
  - **⚠️ Worker 指标与端口需在开发期进一步核实**：`seatunnel-worker-0` 在 `hazelcast-worker.yaml` 关闭了 5801 REST v1，默认也未启用 8080 Jetty HTTP；K8s 模式下需明确 Master 8080 `/metrics` 与 `/system-monitoring-information` 各自的指标覆盖面，以及是否需要为 Worker 启用指标端口或通过 Master 聚合视图展示。

---

## 4. `stx-java-proxy` 全量能力与 K8s 伴生加载机制调研

### 4.1 `stx-java-proxy` 承载的全部 21 个接口（无它时缺失清单）

来源：`tools/stx-java-proxy/.../StxJavaProxyServer.java`、`agent/internal/installer/stx_java_proxy_launch.go`、`PluginClassLoaderUtils.java`

- **数据同步工作台（11 个接口）**：
  - `POST /api/v1/config/validate`：HOCON/JSON 静态校验、OptionRule 校验、数据源连通性测试（`testConnection`）
  - `POST /api/v1/config/dag`、`/api/v1/config/webui-dag`：编辑器实时 DAG、作业详情「表结构 / 建表计划 DAG（`/jobs/:id/plan-dag`）」
  - `POST /api/v1/config/preview/source`、`/transform`：数据预览配置派生（注入 `HttpSink` 回调）
  - `POST /api/v1/config/preview/sink-savemode`：Sink SaveMode 建表/删表 DDL 预演
  - `POST /api/v1/catalog/probe`：Catalog 探测（库、表、字段 Schema）
  - `POST /api/v1/plugin/list`、`/options`、`/template`、`/enum-values`：扫描集群已装插件、读取 OptionRule 表单结构、渲染模板、拉取枚举值
- **运行时存储与 Checkpoint / IMap 检查（10 个接口）**：
  - `POST /api/v1/storage/{checkpoint,imap}/{probe,stat,list,preview}`：存储连通性、容量统计、文件列表与预览
  - `POST /api/v1/storage/checkpoint/inspect`、`inspect-source-state`：反序列化 Checkpoint 快照与流式 Source 位点（CDC binlog/LSN、Kafka offset）
  - `POST /api/v1/storage/imap/inspect-wal`：检查 IMap WAL 状态
- **无 Proxy 时的降级边界**：文本编辑 HOCON/JSON、保存发布、直接提交运行、对账、日志、引擎指标/背压、停止/Savepoint/恢复、扩缩容、ConfigMap 管理仍可用；上述 21 项智能辅助与存储深度检查不可用。

### 4.2 容器内连接器 JAR 加载原理与「272 KB ConfigMap `binaryData`」伴生方案

- **实测资产大小与容器环境**：
  - 本地 `lib/stx-java-proxy-v2.jar` = **270 KB**，`lib/stx-java-proxy-v3.jar` = **272 KB**（远小于 K8s `ConfigMap` 1 MiB 上限）。
  - 云端 `apache/seatunnel:3.1.0` 容器实测：内置 Temurin OpenJDK 11（含 `jcmd`/`jstack`、`curl`/`wget`），`/opt/seatunnel/connectors`（~3.1 GB 连接器）与 `/opt/seatunnel/lib`（~425 MB JDBC 驱动及云存储 SDK）均在镜像内。
- **Classpath 加载机制**（`stx_java_proxy_launch.go` + `PluginClassLoaderUtils.java`）：
  - 启动 classpath：`<SEATUNNEL_HOME>/lib/*:<SEATUNNEL_HOME>/starter/seatunnel-starter.jar:<proxy.jar>`。
  - 运行期每次请求动态扫描 `$SEATUNNEL_HOME/{connectors,plugins,lib,starter,seatunnel-dist}` 及 `STX_CONNECTOR_PATHS`，按「路径 + 文件大小 + mtime」指纹缓存 `CachedPluginClassLoader`，共享卷上插件变更自动热加载无需重启。
- **推荐 K8s 伴生部署方案（零定制镜像、零外网依赖、零侵入用户 Master/Worker Pod）**：
  1. STX 用 `client-go` 将对应代际的 `stx-java-proxy-v{2,3}.jar`（~272 KB）写入目标 Namespace 的 `ConfigMap`（`binaryData` + SHA256 annotation，STX 升级时自动滚动更新）；
  2. 创建独立 1 副本轻量 `Deployment`（`stx-java-proxy-<cluster_code>`）+ ClusterIP `Service`：
     - **复用完全相同的 SeaTunnel 镜像、ImagePullSecrets、环境变量**；
     - **智能克隆只读/共享类卷挂载**：自动复制目标 StatefulSet/Deployment 中挂载到 `/opt/seatunnel/{connectors,plugins,lib,config}` 及 Checkpoint 的 `ConfigMap` / `Secret` / `RWX|ROX PVC` / 插件 `initContainers + emptyDir`，**自动跳过 StatefulSet 的 `RWO` 单 Pod 数据 PVC**（避免跨节点挂卷冲突）；
     - 挂载 `ConfigMap` 中的 `stx-java-proxy.jar` 到 `/opt/stx-proxy/stx-java-proxy.jar`，直接用容器内 `java` 覆盖 `command` 启动 `StxJavaProxyApplication`；
  3. STX 经 `K8sTransport`（`apiserver_proxy` / `in_cluster`）直连该 Service，**网络视角与运行中作业完全一致**（可直连 K8s 内网 DB/Kafka/HDFS）。

---

## 5. K8s 无 `stx agent` 全量能力缺口与替代矩阵

来源：`internal/proto/agent/agent.proto`、`agent/internal/{executor,diagnostics,collector,monitor}`

| Agent 职责 | K8s 替代方案 | 结论与真实边界 |
| --- | --- | --- |
| 进程拉活/心跳/自动重启 (`Heartbeat`, `START/STOP/RESTART`, `auto_restart`) | Kubelet + StatefulSet/Deployment Probe + Scale / Rollout Restart | ✅ K8s 原生更强 |
| 集群发现与配置文件读写 (`DISCOVER_CLUSTERS`, `PULL/UPDATE/ROLLBACK_CONFIG`) | `client-go` Label/Workload 发现 + ConfigMap 读写（保留 STX 版本/Diff） | ✅ 完全替代 |
| 成员探测与引擎就绪检查 (`check_cluster_members`, `check_engine_health`) | `K8sTransport` 直连 Master Pod `:8080/overview`、`/system-monitoring-information` | ✅ 完全替代（已实测） |
| 作业日志 & 节点日志 (`sync_job_logs`, `COLLECT_LOGS`) | K8s `Pods().GetLogs()` + 引擎 REST `/logs/{jobId}` | ✅ 基本替代（Pod 彻底销毁且无外部日志系统时历史不可查；App 模式在 TTL 内可读） |
| 诊断中心错误日志巡检聚合 (`diagnostics/error_collector.go` → `LogStream`) | **STX 控制面补轻量 `K8sErrorLogCollector`**：按 `SinceTime` 游标增量拉取受管 Pod Logs，复用同套正则与错误归组入库 | ⚠️ 易遗漏缺口，控制面补轻量拉取即可完全保留诊断中心错误聚合 |
| JVM Thread Dump / Heap Dump (`THREAD_DUMP`, `JVM_DUMP`) | **Thread Dump**：`pods/exec` 调容器内 `jcmd 1 Thread.print` / `jstack 1`（实测 `apache/seatunnel:3.1.0` 自带）；**Heap Dump**：容器内存/磁盘受限极易 OOMKill，一期明确标受限或仅在挂载诊断卷时开放 | ⚠️ Thread Dump 可补齐（需 `pods/exec` 权限与 JDK 镜像）；Heap Dump 受限 |
| 主机细粒度资源指标 (`ReportHostMetrics` → `stx_host_*` CPU/Mem/Disk/Net) | 分级获取：① SeaTunnel `/system-monitoring-information` + `/metrics`（JVM/堆/GC）；② 若 K8s 安装了 `metrics-server`（实测云端 Minikube 默认未开），查 `PodMetrics`/`NodeMetrics` 写 `embedts`；③ 无宿主机磁盘 IOPS / 网卡吞吐 | ⚠️ Pod CPU/Mem 视 `metrics-server` 可选增强；宿主机 IOPS/网卡真实缺失 |
| 安装包/插件分发、JDK 探测、版本升级 (`INSTALL`, `UPGRADE`, `INSTALL_PLUGIN`) | 范式切换：镜像 Tag 滚动升级 + 自定义镜像（二期可选 InitContainer/PVC Overlay） | 🔄 容器不可变范式转换 |
| 工作台 `local` 本地执行模式 (`sync_local_*`) | 由 K8s App 模式（STIP-41）自然承接，K8s 集群隐藏 `local` 模式 | 🔄 由 App 模式替代 |
| `stx-java-proxy` 托管与 Runtime Storage 本地探测 | 伴生 `stx-java-proxy` Deployment 统一承接 HTTP 调用 | ✅ 完全替代 |

---

## 6. K8s RBAC 权限与身份治理评审定稿方案（2026-11-28 Infra 专项审查）

基于 Kubernetes 原生控制器（Job Controller / TTL Controller / Garbage Collector）底层机制与 Apache SeaTunnel `seatunnel-resource-managers/kubernetes` 源码级核对，对 STX 管理 Kubernetes 集群的权限与 ServiceAccount 身份模型做如下收敛定稿。

### 6.1 核心身份收敛：从“3 账号”简化为“1 + 1 极简模型”

#### 1. 源码级事实对比：为什么砍掉 Session 模式的 `seatunnel-runner` 引导，而必须保留 App 模式的 `seatunnel-application`？

| 运行模式 | 引擎运行态 SA | 是否需要创建？ | SeaTunnel & STX 源码级依据 |
| --- | --- | --- | --- |
| **常驻集群模式**<br>(`kubernetes_session`) | 原设计 `seatunnel-runner`<br>(`endpoints/pods/services: get/list/watch`) | ❌ **完全不需要，彻底移除引导** | 1. 常驻模式的 Master/Worker Pod 由 `StatefulSet` 控制器拉起，引擎自身不创建或删除任何 Pod。<br>2. STX `internal/pkg/k8s/session_render.go` 固定将 `hazelcast-*.yaml` 渲染为 `join.kubernetes.service-dns: <cluster>.<ns>.svc.cluster.local`。`hazelcast-kubernetes` 插件在 `service-dns` 模式下直接走 `DnsEndpointResolver`（CoreDNS 解析），**0 次调用 Kubernetes API Server**。<br>3. 常驻集群默认使用命名空间 `default` SA 且可关闭 Token 挂载（`automountServiceAccountToken: false`）。 |
| **App 作业模式**<br>(`kubernetes_application`) | `seatunnel-application`<br>(`pods: get/list/watch/create/delete/deletecollection` + `batch/jobs: get`) | ✅ **100% 必须创建** | 1. 提交端（STX 或官方 `seatunnel-application.sh`）在提交时**只创建 1 个跑 Master Pod 的 `batch/v1 Job`、1 个 `Headless Service` 和 1 个 `Secret(job.conf)`，不创建任何 Worker Pod**（`WorkerPodFactory.java`：`Workers are created by the application master, not by the submitter`）。<br>2. Master Pod 启动 `SeatunnelKubernetesApplicationCli` 后，通过 `KubernetesClientFactory.create(..., true)` 读取容器内挂载的 In-Cluster SA Token 连接 K8s API。<br>3. `KubernetesResourceManagerDriver` 在运行期必须执行 5 项 K8s API 调用：<br>① `api.getJob(applicationId)`（`batch/jobs: get`，读取 Owner Job UID 用于给 Worker Pod 挂 `OwnerReference`）；<br>② `api.watchPods(...)`（`pods: list, watch`，启动 `SharedIndexInformer` 监听 Worker 异常退出，`403` 直接判定为 `isNonRetryable` 终止作业）；<br>③ `api.createPod(...)`（`pods: create`，按 `worker-count` 动态拉起 Worker Pod）；<br>④ `api.deletePod(name)`（`pods: delete`，单 Worker 释放或竞态补偿）；<br>⑤ `api.deleteWorkers(job.getName())`（`pods: deletecollection`，作业结束 `finally` 块调 `deleteCollectionNamespacedPod` 批量清理 Worker，若 `403` 会导致已完成作业退出码变 `1` 报错且 Worker 泄漏）。 |

#### 2. 全平台“1 + 1”正交身份与 Token 挂载矩阵（最小攻击面）

```mermaid
flowchart LR
    subgraph ControlPlane["1. 控制面身份 (主机级，配 1 次)"]
        STX["STX Server"] -->|持有 Token / Kubeconfig| ManagerSA["ServiceAccount: stx-manager<br/>负责部署 StatefulSet/Deployment/Job/Service/CM/Secret<br/>以及拉取 Pod 状态、Events 与 Logs"]
    end

    subgraph DataPlaneSession["2A. 常驻集群数据面 (Session 模式)"]
        STS["Master / Worker StatefulSet"] -->|service-dns CoreDNS 组网| NoSA["默认 default SA<br/>automountServiceAccountToken: false<br/>【无需任何 K8s RBAC】"]
        ProxyS["伴生 stx-java-proxy Deployment"] --> NoSA
    end

    subgraph DataPlaneApp["2B. 作业集群数据面 (Application 模式)"]
        AppMaster["App Master Pod (batch/v1 Job)"] -->|In-Cluster Token| AppSA["ServiceAccount: seatunnel-application<br/>【必填】仅限管理 Worker Pod 与读自身 Job"]
        AppWorker["App Worker Pods (由 Master 动态创建)"] --> NoSA2["automountServiceAccountToken: false<br/>【无 Token / 无 K8s RBAC】"]
        ProxyA["模板伴生 stx-java-proxy Deployment"] --> NoSA2
    end

    ManagerSA -->|创建 & 管控| STS & ProxyS & AppMaster & ProxyA
    AppSA -->|动态 create / watch / deletecollection| AppWorker
```

| 组件 / Pod 角色 | 绑定的 ServiceAccount | `automountServiceAccountToken` | K8s API 权限边界 |
| --- | --- | --- | --- |
| **STX Server（控制面）** | `stx-manager`（外部 Token/Kubeconfig） | N/A（集群外或控制面持有） | 单命名空间工作负载部署、配置下发、Job 提交与状态/日志观测 |
| **Session Master / Worker Pod** | 默认 `default`（高级选项可选填） | **`false`**（未显式指定自定义 SA 时） | **0 权限**（走 CoreDNS `service-dns` 发现） |
| **伴生 `stx-java-proxy` Pod** | 默认 `default` | **`false`**（Session 与 App 模板统一关闭） | **0 权限**（仅在容器内运行 JVM 做连接器校验与配置解析） |
| **App Master Job Pod** | `seatunnel-application`（必填，禁止选 `stx-manager`） | **`true`** | 仅限本命名空间 `pods` 管理与 `batch/jobs: get`（碰不到 ConfigMap/Secret/Service/Deployment） |
| **App Worker Pod** | 同 `kubernetes.service-account` | **`false`**（由 `AbstractWorkloadFactory.podSpec(container, false)` 强制关闭） | **0 权限**（仅通过 Hazelcast TCP 连 Master Pod IP） |

---

### 6.2 Infra 与安全审查发现的机制盲区及修复对策

#### 🔴 P0-1 [K8s 控制器机制缺陷] “零 Delete + `spec.suspend=true`” 不会触发 Job TTL，导致僵尸资源与孤儿 Worker Pod 泄漏

- **问题根因**：
  1. Kubernetes 的 TTL-After-Finished 控制器（`ttlSecondsAfterFinished`）**仅对已进入终态（`status.conditions` 为 `Complete` 或 `Failed`）的 Job 启动倒计时回收**。
  2. 当用户在 STX 页面取消作业（`CancelApplication`）或提交中途第 2/3 步失败触发 `compensate()` 回滚时，若 `stx-manager` 没有 `batch/jobs: delete` 权限，`internal/pkg/k8s/application.go` 原逻辑降级为 Patch `spec.suspend=true`。
  3. 被 `suspend=true` 的 Job 处于 `Suspended` 状态（**既非 `Complete` 也非 `Failed`**），导致 **`ttlSecondsAfterFinished` 永远不会触发**！该 Job 及其通过 `OwnerReference` 关联的 `Secret(job.conf)`、`Headless Service` 将成为永久僵尸对象。
  4. 同时，App 模式的 Worker Pod 是由 Master Pod 直接调 `CoreV1.CreateNamespacedPod` 创建的独立 Pod（虽挂了 `OwnerReference -> Job`，但不归 Job Controller 的 `suspend` 管辖）。当 Job 仅被 `suspend=true`（Job 对象未被删除）且 `stx-manager` 无 `pods: deletecollection` 权限时，Job Controller 只会杀掉 Master Pod；一旦 Master 被杀前未删完 Worker，**Worker Pod 不会触发 OwnerReference GC，将变成孤儿 Pod 持续空跑消耗 CPU/内存**。
- **双层闭环修复方案**：
  1. **RBAC 模板层（推荐标准形态）**：在 `stx-manager-role` 的 Application 可选块中，为 `batch/jobs` 赋予 `delete` 权限，为 `pods` 赋予 `delete`, `deletecollection` 权限。
     - **安全性保持不变**：依然**不授予 `secrets: delete`、不授予 `services: delete`、不授予 `statefulsets/deployments: delete`**。只要删除瞬态 Owner `Job`，K8s Garbage Collector 就会通过 `OwnerReference -> Job` 自动级联删除该作业的 `Secret(job.conf)`、`Headless Service` 与 `Worker Pods`，绝不会误伤常驻集群或用户自有 Secret。
  2. **代码兜底增强（应对严禁任何 `delete` 动词的极端合规环境）**：在 `application.go` 的 `deleteApplicationWithClient` 中，当 `Jobs.Delete` 返回 `403 Forbidden` 时，除先挂起/终止 Pod 外，将降级 Patch 改为设置 **`spec.activeDeadlineSeconds = 1`（并保持 `suspend: false` 或配合终止）**，强制让 K8s Job Controller 将 Job 推入 **`Failed (Reason: DeadlineExceeded)` 终态**——一旦进入 `Failed` 终态，K8s 原生 `ttlSecondsAfterFinished` 即可正常接管并在 TTL 到期后自动级联 GC 全部从属资源。

#### 🔴 P0-2 [安全边界认知] Workload `create/patch` + `pods/log: get` 的命名空间内隐式提权防护

- **威胁模型**：在 Kubernetes RBAC 中，即使 `stx-manager` 没有 `secrets: get/list`，只要拥有 `deployments/statefulsets/jobs: create/patch` + `pods/log: get`，攻击者在拿到 Token 后即可通过下发一个挂载同 Namespace 内任意 Secret 或绑定 `seatunnel-application` SA 的 Pod，并将 Secret 内容打印到 stdout 后经 `pods/log` 读走。
- **生产落地安全基线**：
  1. **专属 Namespace 铁律**：`seatunnel-min` 必须作为 SeaTunnel 专属工作负载命名空间，严禁与存放核心业务网关私钥、主库 Root 凭据或其他高敏微服务的 Namespace 混用。
  2. **可吊销 Token 签发规范**：避免使用无绑定对象的纯无状态 `kubectl create token`（泄露后除非删 SA 否则无法单点吊销，且易被公有云 `--service-account-max-token-expiration` 静默截断）。生产环境推荐绑定锚点 Secret 签发（删除该 Secret 即可秒级吊销 Token）：
     ```bash
     kubectl -n seatunnel-min create secret generic stx-manager-token-anchor
     kubectl -n seatunnel-min create token stx-manager \
       --duration=8760h \
       --bound-object-kind=Secret \
       --bound-object-name=stx-manager-token-anchor
     ```
  3. **准入控制与 PodSecurity**：建议在目标 Namespace 开启 `pod-security.kubernetes.io/enforce: baseline`（禁止 `privileged`、`hostNetwork`、`hostPath` 节点逃逸）及 `ResourceQuota`。

#### 🟠 P1 [细项补齐] 权限动词对齐
- `stx-manager-role` 中 `services`、`configmaps` 补齐 `patch` 动词；`replicasets` 补齐 `get` 动词；
- `seatunnel-application-role` 中 `pods` 补齐 `get` 动词（`["get", "list", "watch", "create", "delete", "deletecollection"]`）。

---

### 6.3 评审定稿的两套标准 RBAC 模板

#### 模板 1：STX 控制面单命名空间权限模板（`stx-manager`）

```yaml
# STX 控制面单命名空间权限模板 / STX single-namespace control-plane RBAC template
# 仅授权 STX 控制面在当前命名空间内部署、更新与读取日志 / Scoped strictly to control-plane deploy, update, and logs in one namespace
apiVersion: v1
kind: ServiceAccount
metadata:
  name: stx-manager
  namespace: seatunnel-min
---
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata:
  name: stx-manager-role
  namespace: seatunnel-min
rules:
  # --- 核心运行时与部署必选权限 / Core runtime & deploy permissions ---
  - apiGroups: [""]
    resources: ["pods"]
    verbs: ["get", "list"]
  - apiGroups: [""]
    resources: ["pods/log"]
    verbs: ["get"]
  - apiGroups: [""]
    resources: ["services", "configmaps"]
    verbs: ["get", "list", "create", "update", "patch"]
  - apiGroups: [""]
    resources: ["serviceaccounts", "persistentvolumeclaims"]
    verbs: ["get", "list"]
  - apiGroups: ["apps"]
    resources: ["statefulsets", "deployments"]
    verbs: ["get", "list", "create", "update", "patch"]
  - apiGroups: ["apps"]
    resources: ["replicasets"]
    verbs: ["get", "list"]
  # --- 可选块：支持提交、观测与回收 Kubernetes Application 作业 ---
  # --- （secrets 仅盲写 create；删除/TTL 回收 Owner Job 时由 K8s GC 按 OwnerReference 级联清理 Secret/Service/Worker）---
  # --- Optional: Submit, observe, and reclaim Kubernetes Application jobs ---
  # --- (blind-create secrets only; OwnerReference -> Job cascades GC for Secret/Service/Worker pods) ---
  - apiGroups: ["batch"]
    resources: ["jobs"]
    verbs: ["get", "list", "create", "patch", "delete"]
  - apiGroups: [""]
    resources: ["pods"]
    verbs: ["delete", "deletecollection"]
  - apiGroups: [""]
    resources: ["events"]
    verbs: ["list"]
  - apiGroups: [""]
    resources: ["secrets"]
    verbs: ["create"]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata:
  name: stx-manager-binding
  namespace: seatunnel-min
subjects:
  - kind: ServiceAccount
    name: stx-manager
    namespace: seatunnel-min
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: Role
  name: stx-manager-role
```

#### 模板 2：SeaTunnel Application 引擎运行账号权限模板（`seatunnel-application`）

```yaml
# SeaTunnel Kubernetes Application 引擎运行账号权限模板（与 STX 控制面账号完全独立）
# Standalone SeaTunnel Kubernetes Application engine RBAC template (isolated from STX control-plane SA)
# Application 模式下 Master Pod 需按需动态创建与回收 Worker Pod，请提前在目标命名空间应用此模板
# Required in Application mode so the Master Pod can dynamically create and reclaim Worker Pods
apiVersion: v1
kind: ServiceAccount
metadata:
  name: seatunnel-application
  namespace: seatunnel-min
---
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata:
  name: seatunnel-application-role
  namespace: seatunnel-min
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
  name: seatunnel-application-binding
  namespace: seatunnel-min
subjects:
  - kind: ServiceAccount
    name: seatunnel-application
    namespace: seatunnel-min
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: Role
  name: seatunnel-application-role
```

---

### 6.4 关于 Kubebuilder 与 SeaTunnel Operator 的选型结论：坚决不造私有 Operator 轮子

1. **为什么不在 STX 内自研私有 Kubebuilder Operator？**
   - **避免与上游官方 Operator 协议分叉**：上游 Apache SeaTunnel 后续将推进官方 `seatunnel-kubernetes-operator`。若 STX 现在自造私有 CRD（如 `stx.seatunnel.apache.org`），未来必然面临与官方 CRD 字段/状态机不一致的迁移成本。
   - **保持“单 Namespace 零 CRD 准入”的核心落地优势**：Kubebuilder Operator 依赖集群级全局资源 `CustomResourceDefinition (CRD)`，要求客户集群授予 `cluster-admin` 权限安装。而大量企业用户仅能提供单 Namespace 的 `Role` 权限，严禁安装全局 CRD。STX 当前的“纯 Go `client-go` 直接编排原生 `StatefulSet` / `batch/v1 Job`”方案恰恰填补了无 Operator 权限的受限租户场景。
2. **未来如何与上游官方 Operator 无缝协同？**
   - STX 已在 `internal/apps/sync/application_backend.go` 抽象出平台无关的 `ApplicationBackend` 接口（当前实现为 `K8sApplicationBackend`）；
   - 待上游官方 SeaTunnel Operator 成熟后，STX 仅需新增一个 `K8sOperatorBackend` 实现（下发官方 CR，由集群内 Operator 代建 Master/Worker Pod，届时引擎 Pod 可实现 100% 零 K8s RBAC、STX 控制面权限也可进一步收敛至仅操作 CRD），工作台、对账、监控与伴生 Proxy 层无需重构。
   - 若团队参与上游官方 Kubebuilder Operator 建设，当前在 `internal/pkg/k8s/` 中沉淀的 `StatefulSet` 探针、PID 1 优雅退出（120s GracePeriod）、Headless Service `PublishNotReadyAddresses` 及 STIP-41 资源组装逻辑可直接平移复用到官方 Operator 的 `Reconcile` 循环中。

---

### 6.5 STX 代码与产品交互改造落地清单

1. **前端交互瘦身（移除 Session `seatunnel-runner` 冗余引导）**：
   - `frontend/components/common/host/K8sConnectGuideContent.tsx` & `HostDetail.tsx`：移除主机接入完成页与详情页中的 `K8sEngineSATemplateSection`（不再引导创建 `seatunnel-runner` 及绑定主机级默认引擎 SA），主机接入仅聚焦 `stx-manager` 控制面权限；
   - `frontend/components/common/cluster/wizard/K8sResourcesStep.tsx`：移除常驻集群创建向导高级选项下的 `K8sEngineSATemplateSection` YAML 引导框，`service_account` 仅保留可选下拉/输入框（默认留空即用 `default`）；
   - `frontend/components/common/cluster/K8sAppTemplateDialog.tsx`：保留 `seatunnel-application` 必填校验与一键复制 `renderSeaTunnelAppRunnerK8sRbacYaml` 模板引导。
2. **后端预检、部署与模板对齐**：
   - `internal/apps/cluster/k8s_precheck.go`：移除最小权限模式下未指定常驻集群 `service_account` 时的 Warning 告警，直接作为 `info` 通过；
   - `internal/pkg/k8s/session_deploy.go` & `java_proxy.go`：常驻集群未显式指定自定义 SA 时停止自动代建无用的 `<cluster_code>` Role/RoleBinding，且常驻引擎 Pod 与伴生 `stx-java-proxy` Pod 统一设置 `AutomountServiceAccountToken: false`；
   - `internal/pkg/k8s/application.go`：`deleteApplicationWithClient` 在 `Jobs.Delete` 遇 `403 Forbidden` 时补充 `activeDeadlineSeconds: 1` 终态推动逻辑，确保零 Delete 极端环境下仍能触发 K8s `ttlSecondsAfterFinished` 级联回收；
   - `internal/pkg/k8s/rbac_templates.go` & `frontend/lib/k8s-rbac-templates.ts`：按 §6.3 定稿模板同步更新 verbs 并通过 `TestRBACTemplatesParityWithFrontendTS` 逐字节一致性校验。

---

### 6.6 `internal/pkg/k8s` Go Client 性能、内存与可靠性专项优化清单

遵循“无状态按需调用、不引入重型 `SharedInformer` 长连接（避免强制要求全资源 `watch` 权限及多集群长连接开销）”的前提，针对现有 `client-go` 适配层存在的连接泄漏、读放大与并发冲突做以下 6 项生产级优化：

| 优先级 | 优化项 | 定位文件与行号 | 现状问题与风险 | 优化实现方案 |
| --- | --- | --- | --- | --- |
| 🔴 **P0** | **1. `Transport` 连接池单例复用（防 FD / Goroutine 泄漏）** | `internal/pkg/k8s/transport.go:100-119` | `RoundTripper()` 每次被 `HTTPClient()` 调用都执行 `http.DefaultTransport.Clone()` 创建全新的 `*http.Transport` 连接池且不调 `CloseIdleConnections()`，导致健康探活（`/overview`）、指标抓取（`/metrics`）与伴生 Proxy 请求无法复用 TCP Keep-Alive，高并发下泄漏空闲连接 goroutine 与 Socket FD。 | 在 `package k8s` 定义包级共享的 `sharedDirectTransport *http.Transport`（`DialTimeout: 5s, KeepAlive: 30s, IdleConnTimeout: 90s, MaxIdleConnsPerHost: 16`），所有 `Transport.RoundTripper` 直接复用该单例。 |
| 🔴 **P0** | **2. 消除 3 处 K8s API 读放大与 N+1 回查** | ① `internal/pkg/k8s/session_ops.go:167-182`<br>② `internal/pkg/k8s/application.go:1728`<br>③ `internal/apps/sync/application_backend.go:649-670` | ① `SessionPods` 已按 `cluster-code` Label 查出 Pod 后，因 `cfg.MasterWorkloadName != ""` 恒成立，仍无条件发起全命名空间无过滤的 `Pods(ns).List({})` + `ReplicaSets(ns).List({})`（哪怕是 `stx_deployed` `StatefulSet` 集群）；<br>② `GetApplicationEvents` 调 `Events(ns).List({})` 无过滤拉取全命名空间近 1h 全部事件（繁忙环境可达上万条）到内存再过滤；<br>③ `ReconcileBatch` 在 `ListApplications` 未命中已 TTL 过期的 Job 时，即便 `ns == tplCfg.Namespace` 仍逐个发起 `GetApplicationStatus`（N+1 次必 404 的 `Jobs.Get`）。 | ① `SessionPods` 仅在 `ManagementSource == ManagementSourceAdopted` 且按 Label 未找齐期望 Workload Pod 时才回退全表扫描，且仅当 `MasterWorkloadKind/WorkerWorkloadKind == "Deployment"` 时才查 `ReplicaSets`；<br>② `GetApplicationEvents` 按目标对象使用 `FieldSelector: "involvedObject.name=..."` 服务端过滤（回退时加 `Limit: 500`）；<br>③ `ReconcileBatch` 当 `ns == tplCfg.Namespace` 且 `ListApplications` 已成功返回时，未命中的 `appID` 直接记为 `ObserveMissing: true`，消除 N+1 单查。 |
| 🟠 **P1** | **3. `GetApplicationLogs` 服务端 `LimitBytes` 限流（防大日志 OOM）** | `internal/pkg/k8s/application.go:1830-1837` | 仅传了 `TailLines: 500` 未传 `LimitBytes`，且直接调 `.Do(ctx).Raw()` 全量缓冲；若单行含巨型 JSON/堆栈（500 行可达数十 MB），会直接冲高 STX 堆内存。 | 与 `session_ops.go:537-542` 对齐：在 `PodLogOptions` 中显式设置服务端 `LimitBytes: int64ptr(2 * 1024 * 1024)`，并改用 `.Stream(ctx)` + `io.LimitReader(stream, 2*1024*1024)` 安全读取。 |
| 🟠 **P1** | **4. `Get + Update` 乐观并发冲突自愈（`RetryOnConflict`）** | `internal/pkg/k8s/session_deploy.go`<br>`internal/pkg/k8s/java_proxy.go`<br>`internal/pkg/k8s/session_ops.go` | `StatefulSet` / `Deployment` 滚动期间 K8s Controller 会高频回写 `.status` 递增 `resourceVersion`；裸调 `Get + Update` 若撞上状态更新窗口会偶发 `409 Conflict` 失败。 | 使用 `k8s.io/client-go/util/retry.RetryOnConflict(retry.DefaultRetry, ...)` 包装 `Get -> 校验归属标签并合并期望字段 -> Update` 流程。 |
| 🟠 **P1** | **5. 零 Delete 模式 `CancelApplication` 推动 `Failed` 终态触发 TTL GC** | `internal/pkg/k8s/application.go:1503-1514` | `Jobs.Delete` 返 `403` 时原逻辑仅 Patch `/spec/suspend=true`，`Suspended` 状态永不触发 `ttlSecondsAfterFinished`，导致 `Job/Secret/Service` 永久残留。 | 降级时 Patch `{"spec":{"activeDeadlineSeconds":1,"suspend":false}}`（或配合挂起后置超时），让 Job Controller 将其标记为 `Failed (DeadlineExceeded)` 终态，从而激活 K8s `ttlSecondsAfterFinished` 自动级联回收。 |
| 🟡 **P2** | **6. `PrecheckRBAC` 54 次 SSAR 预检短时缓存** | `internal/pkg/k8s/client_manager.go:427-546` | 每次主机测试、常驻向导预检、App 模板预检均并发打 50+ 个 `SelfSubjectAccessReview` POST 请求，在开启 Audit Log 的生产 K8s 集群中产生高频审计噪音。 | 在 `clientEntry` 内按 `(credentialFingerprint, namespace)` 增加 30 秒 TTL 内存缓存（调用 `Invalidate(hostID)` 时同步清除），向导内连续预检/部署直接命中缓存。 |



